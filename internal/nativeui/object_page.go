package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/issuesapi"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// The full page of one object, with the web UI's tabs. The drawer beside a
// list keeps its own, shorter row of them.
const (
	tabSpec     = "spec"
	tabConfig   = "config"
	tabTopology = "topology"
	tabHistory  = "timeline"
	tabMetrics  = "metrics"
	tabReach    = "reachability"
	tabCost     = "cost"
)

// objectAt is an object the full page showed before the one it shows now.
type objectAt struct {
	item                 KindItem
	namespace, name, tab string
}

const historyPageSize = 2000

type historyPage struct {
	Events          []TimelineEvent            `json:"events"`
	Truncated       bool                       `json:"truncated"`
	NextBeforeSeq   int64                      `json:"nextBeforeSeq"`
	Incomplete      bool                       `json:"incomplete"`
	HistoryCoverage *issuesapi.HistoryCoverage `json:"historyCoverage"`
	Gaps            []resourceapi.Gap          `json:"gaps"`
}

// objectHistory is what happened to one object and what belongs to it.
type objectHistory struct {
	tv      *timelineView
	page    historyPage // the newest, without its events
	before  int64       // where the next older page starts; 0 when there is none
	older   bool        // the user read further back than the newest page
	err     error
	loaded  bool
	loading bool
	paging  bool
	at      time.Time
}

// summaryKinds are the workloads whose page opens on a summary; what the
// drawer shows of them is their Spec & status tab.
func summaryKind(item KindItem) bool {
	return item.Group == "apps" && (item.Kind == "Deployment" || item.Kind == "StatefulSet" || item.Kind == "DaemonSet")
}

func (a *App) objectTabs(d *detailState) []string {
	if !d.full {
		return tabsFor(d.item)
	}
	if isCNPGCluster(d.item) {
		return cnpgClusterTabs
	}
	kind := d.item.Kind
	has := map[string]bool{
		tabOverview: true, tabYAML: true, tabHistory: true, tabTopology: true,
		tabSpec:    summaryKind(d.item) || isCNPG(d.item) || isVeleroDetail(d.item) || isSandboxObject(d.item) || isSubPool(d.item) || isKagentObject(d.item),
		tabConfig:  kind == "Pod",
		tabLogs:    hasLogs(kind) || runsParent(d.item),
		tabMetrics: hasCharts(d.item) || isSubPool(d.item),
		tabReach:   len(d.reachTargets()) > 0,
		tabCost:    !d.item.CRD && isOpenCostWorkloadKind(kind),
		tabPorts:   kind == "Pod" || kind == "Service",
		tabAccess:  hasAccess(d.item),
	}
	order := []string{tabOverview, tabSpec, tabConfig, tabTopology, tabHistory, tabLogs, tabMetrics, tabReach, tabCost, tabPorts, tabAccess, tabYAML}
	if kind == "Pod" {
		order = []string{tabOverview, tabLogs, tabMetrics, tabHistory, tabConfig, tabTopology, tabReach, tabCost, tabPorts, tabAccess, tabYAML}
	}
	order = slices.DeleteFunc(order, func(t string) bool { return !has[t] })
	order = slices.Insert(order, 1, slices.Concat(a.appExtraTabs(d), veleroExtraTabs(d.item), subPoolExtraTabs(d.item), a.kaObjExtraTabs(d.item), crdSchemaExtraTabs(d.item))...)
	if isKagentObject(d.item) {
		order = kaObjSortTabs(order)
	}
	return order
}

// setFull opens the object's own page, or goes back to the drawer.
func (a *App) setFull(full bool) {
	d := a.detail
	if d == nil || d.full == full {
		return
	}
	d.full = full
	a.trail = nil
	switch {
	case full && d.tab == tabEvents && !isCNPGCluster(d.item):
		d.tab = tabHistory
	case !slices.Contains(a.objectTabs(d), d.tab):
		d.tab = tabOverview
	}
	a.enterTab()
}

// listPodsOf lists the Pods a workload owns.
func (a *App) listPodsOf(d *detailState) {
	item, ok := a.catalog.ByID("pods")
	if !ok {
		return
	}
	a.openKind(item)
	a.query = ""
	f := a.lst.filter(item)
	*f = listFilters{inactive: f.inactive, ownerKind: d.item.Kind, ownerName: d.name}
}

// openFull opens the object's page on one of its tabs.
func (a *App) openFull(tab string) {
	a.setFull(true)
	a.setTab(tab)
}

// objectBack returns to the object the page showed before, or to the drawer.
func (a *App) objectBack() {
	if a.appObjectBack() {
		return
	}
	if len(a.trail) == 0 {
		a.setFull(false)
		return
	}
	last := a.trail[len(a.trail)-1]
	rest := a.trail[:len(a.trail)-1]
	a.detail.tab = last.tab
	a.openDetail(last.item, last.namespace, last.name)
	a.trail = rest
}

func (a *App) loadDetailGraph() {
	d := a.detail
	if d == nil {
		return
	}
	if d.graph == nil {
		d.graph = newTopoView()
		d.graph.object, d.graph.mode = true, groupNone
	}
	tv := d.graph
	tv.gen++
	gen := tv.gen
	var nss []string
	if d.namespace != "" {
		nss = []string{d.namespace}
	}
	tv.loading = true
	go func() {
		t, err := a.client.Topology(context.Background(), topoResources, nss, tv.policies)
		a.post(func() {
			if a.detail != d || gen != tv.gen {
				return
			}
			tv.loading, tv.loaded, tv.err = false, true, err
			if err != nil {
				log.Printf("[nativeui] Failed to read the topology of %s %s/%s: %v", d.item.Kind, d.namespace, d.name, err)
				return
			}
			tv.data = neighborhoodOf(t, d.item.Kind, d.item.Group, d.namespace, d.name)
			a.arrangeTopology(tv)
			a.askPromotable(tv)
		})
	}()
}

func (c *Client) ObjectHistory(ctx context.Context, item KindItem, namespace, name string, before int64) (historyPage, error) {
	var out historyPage
	if namespace == "" {
		q := url.Values{"kind": {item.Kind}, "name": {name}, "include_managed": {"true"}, "limit": {strconv.Itoa(historyPageSize)}, "group": {item.Group},
			"since": {time.Unix(0, 0).UTC().Format(time.RFC3339)}}
		err := c.do(ctx, http.MethodGet, "/changes", q, &out.Events)
		return out, err
	}
	q := url.Values{"limit": {strconv.Itoa(historyPageSize)}}
	if item.Group != "" {
		q.Set("group", item.Group)
	}
	if before > 0 {
		q.Set("before_seq", strconv.FormatInt(before, 10))
	}
	err := c.do(ctx, http.MethodGet, objectPath("/workloads", item.Resource, namespace, name)+"/history", q, &out)
	return out, err
}

// objectPath joins the parts of a route that names an object. A cluster-scoped
// one has "_" for its namespace.
func objectPath(prefix string, parts ...string) string {
	var b strings.Builder
	b.WriteString(prefix)
	for _, p := range parts {
		b.WriteString("/" + url.PathEscape(cmp.Or(p, "_")))
	}
	return b.String()
}

func (a *App) loadHistory(older bool) {
	d := a.detail
	if d == nil {
		return
	}
	if d.history == nil {
		tv := newTimelineView()
		tv.scope = &timelineScope{object: true, key: d.key(), name: d.name}
		tv.grouping, tv.detailH = groupByOwner, 220
		tv.mode = timelineMode{all: true}
		d.history = &objectHistory{tv: tv}
	}
	h := d.history
	if h.loading || h.paging || older && h.before == 0 {
		return
	}
	before := int64(0)
	if older {
		before, h.paging = h.before, true
	} else {
		h.loading = true
	}
	go func() {
		page, err := a.client.ObjectHistory(context.Background(), d.item, d.namespace, d.name, before)
		a.post(func() {
			if a.detail != d {
				return
			}
			h.loading, h.paging = false, false
			h.err, h.loaded, h.at = err, h.loaded || err == nil, time.Now()
			if err != nil {
				log.Printf("[nativeui] Failed to read the history of %s %s/%s: %v", d.item.Kind, d.namespace, d.name, err)
				return
			}
			h.tv.loaded = true
			h.tv.merge(page.Events)
			if older || !h.older {
				h.before = cond(page.Truncated, page.NextBeforeSeq, 0)
			}
			h.older = h.older || older
			page.Events = nil
			h.page = page
			h.tv.rev++
			a.putRunsOnTimeline(d)
			h.tv.fitAll()
		})
	}()
}

// fitAll shows the span of everything loaded, as one object's lanes do.
func (tv *timelineView) fitAll() {
	tv.now = time.Now().UnixMilli()
	tv.mode = timelineMode{all: true, width: tv.domain().width()}
	tv.lens = tv.selection()
	tv.deriveRows()
}

// gapClause says why a kind is missing from what Radar answered.
func gapClause(g resourceapi.Gap) string {
	switch g.Code {
	case readreason.RadarForbidden:
		return "Radar's Kubernetes identity may not list them"
	case readreason.RadarCredentialsRejected:
		return "Kubernetes rejected Radar's credentials"
	case readreason.RadarKindNotCollected, readreason.RadarNamespaceNotCollected:
		return "Radar doesn't collect them here"
	}
	action, _ := readreason.ActionFor(g.Code)
	switch action {
	case readreason.ActionUserAccess:
		return "you don't have access to list them in this namespace"
	case readreason.ActionRadarConfig:
		return "Radar's connection or collection settings need attention"
	case readreason.ActionRetry:
		return "retry the read"
	case readreason.ActionWait:
		return "wait and retry the read"
	}
	return string(g.Code)
}

func joinWords(w []string) string {
	if len(w) <= 1 {
		return strings.Join(w, "")
	}
	return strings.Join(w[:len(w)-1], ", ") + " and " + w[len(w)-1]
}

// historyNotes say what may be missing from an object's history.
func historyNotes(p historyPage) []string {
	var out []string
	if cov := p.HistoryCoverage; cov != nil && cov.Incomplete && cov.CompleteSince.IsZero() {
		var why []string
		for _, r := range cov.Reasons {
			switch string(r) {
			case "observation_started_late":
				why = append(why, "recording started later")
			case "events_evicted":
				why = append(why, "older history was deleted")
			}
		}
		out = append(out, "Earlier changes may be missing"+cond(len(why) > 0, ": "+joinWords(why), "")+".")
	}
	if p.Incomplete {
		out = append(out, "Some related changes may be missing: this object has more related resources than the history follows.")
	}
	for _, g := range p.Gaps {
		what := "Some related changes"
		if g.Kinds != nil && len(g.Kinds.Names) > 0 {
			var names []string
			for _, k := range g.Kinds.Names {
				switch k.Group + "/" + k.Kind {
				case "kueue.x-k8s.io/Workload":
					names = append(names, "Kueue Workloads")
				case "autoscaling.x-k8s.io/ProvisioningRequest":
					names = append(names, "ProvisioningRequests")
				default:
					names = append(names, k.Kind+" resources")
				}
			}
			what = "Changes to " + joinWords(names)
		}
		out = append(out, fmt.Sprintf("%s aren't shown: %s.", what, gapClause(g)))
	}
	return out
}

// historyBoundary says where the recorded history begins, when it is known.
func historyBoundary(p historyPage, now time.Time) (label, tip string) {
	cov := p.HistoryCoverage
	if cov == nil || !cov.Incomplete || cov.CompleteSince.IsZero() {
		return "", ""
	}
	at := cov.CompleteSince.Local()
	when := at.Format("15:04")
	if y, m, d := at.Date(); func() bool { ny, nm, nd := now.Date(); return y != ny || m != nm || d != nd }() {
		when = at.Format("Jan 2, 15:04")
	}
	late, evicted := false, false
	for _, r := range cov.Reasons {
		late = late || string(r) == "observation_started_late"
		evicted = evicted || string(r) == "events_evicted"
	}
	switch {
	case late:
		label = "Recording started at " + when
	case evicted:
		label = "History before " + when + " was deleted"
	default:
		label = "History is complete from " + when
	}
	var why []string
	if late {
		why = append(why, "Radar keeps history in memory by default; configure SQLite or Postgres timeline storage to keep it across restarts.")
	}
	if evicted {
		why = append(why, "Radar deleted older events to stay within its history size or retention limit.")
	}
	return label + " · earlier changes may be missing", strings.Join(why, " ")
}

// relation reads one family of the object's related resources.
func (d *detailState) relation(key string) []Ref {
	raw, ok := d.read.Relationships[key]
	if !ok {
		return nil
	}
	return decodeRefs(raw)
}
