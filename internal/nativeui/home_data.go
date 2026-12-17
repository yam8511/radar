package nativeui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/server"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	"github.com/skyhook-io/radar/pkg/opencost"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// homeView is the Home page. Its cards read their own sources, each at its
// own pace, so a slow or denied one leaves the rest alone.
type homeView struct {
	scope  string // the context and namespaces the answers belong to
	scroll ui.ScrollState
	issues ui.ScrollState
	width  float32
	at     time.Time
	due    map[string]time.Time
	help   bool // "Why is this shown?" is open

	dash      loaded[Dashboard]
	caps      loaded[Capabilities]
	issueList loaded[issuesapi.Response]
	apps      loaded[appsResponse]
	helmSum   loaded[server.DashboardHelmSummary]
	helm      loaded[HelmInventory]
	capacity  loaded[capacityapi.OverviewResponse]
	cost      loaded[opencost.CostSummary]
	prom      loaded[homePrometheus]
	vulns     loaded[*vulnResponse]
	rollouts  loaded[ResourceList]
	cnpg      loaded[cnpgWorkspace]
	velero    loaded[velerosvc.WorkspaceResponse]
	sandbox   loaded[sandboxWorkspace]
	kagent    loaded[kagentWorkspace]
	substrate loaded[substrateWorkspace]
	changes   homeChanges

	unread []unreadArea // the areas this frame's cards could read nothing of
}

type unreadArea struct{ title, why string }

// homePrometheus is the part of the metrics status that decides whether the
// charts, and so rightsizing, have anything to read.
type homePrometheus struct {
	Connected        bool   `json:"connected"`
	GKESystemMetrics bool   `json:"gkeSystemMetrics"`
	BackendKind      string `json:"backendKind"`
}

// homeChanges is the last day's changes: one bounded read, then only what was
// recorded since.
type homeChanges struct {
	events    []TimelineEvent
	cursor    string
	truncated bool
	ok        bool
	err       error
	loading   bool
	gen       int
}

const (
	homeChangesLimit = 2000
	homeDay          = 24 * time.Hour
	homeStep         = 5 * time.Second
)

func (a *App) homeScope() string {
	return a.context + "|" + strings.Join(a.selectedNamespaces(), ",")
}

// loadHome reads the summary again, and every other source whose turn has
// come.
func (a *App) loadHome() {
	a.homeView()
	delete(a.home.due, "dashboard")
	a.readHome()
}

// refreshHome reads everything now.
func (a *App) refreshHome() {
	a.homeView()
	a.home.due = map[string]time.Time{}
	a.readHome()
}

// homeView starts over when the answers belong to another cluster or other
// namespaces.
func (a *App) homeView() *homeView {
	if scope := a.homeScope(); a.home.due == nil || a.home.scope != scope {
		width := a.home.width
		a.home = &homeView{scope: scope, width: width, due: map[string]time.Time{}}
	}
	return a.home
}

func every[T any](a *App, h *homeView, name string, l *loaded[T], interval time.Duration, read func(context.Context) (T, error)) {
	now := time.Now()
	if l.loading || now.Before(h.due[name]) {
		return
	}
	h.due[name] = now.Add(interval)
	load(a, l, read)
}

// readHome starts the reads whose turn has come.
func (a *App) readHome() {
	h := a.homeView()
	nss := a.selectedNamespaces()
	pace := 30 * time.Second
	if d := &h.dash; d.ok && (d.data.DeferredLoading || len(d.data.PartialData) > 0) {
		pace = 5 * time.Second
	}
	every(a, h, "dashboard", &h.dash, pace, func(ctx context.Context) (Dashboard, error) {
		d, err := a.client.Dashboard(ctx, nss)
		if IsContextChanged(err) {
			a.post(a.refreshCluster)
		}
		if err == nil {
			a.post(func() { h.at = time.Now() })
		}
		return d, err
	})
	if h.dash.ok && h.dash.data.AccessRestricted {
		return
	}
	every(a, h, "caps", &h.caps, time.Minute, func(ctx context.Context) (Capabilities, error) { return a.client.Capabilities(ctx, "") })
	every(a, h, "issues", &h.issueList, 30*time.Second, func(ctx context.Context) (issuesapi.Response, error) { return a.client.Issues(ctx, nss) })
	every(a, h, "apps", &h.apps, time.Minute, func(ctx context.Context) (appsResponse, error) { return a.client.Applications(ctx, nss) })
	every(a, h, "helmSummary", &h.helmSum, time.Minute, func(ctx context.Context) (server.DashboardHelmSummary, error) {
		return a.client.DashboardHelm(ctx, nss)
	})
	every(a, h, "helm", &h.helm, 30*time.Second, func(ctx context.Context) (HelmInventory, error) { return a.client.HelmInventory(ctx, nss) })
	every(a, h, "cost", &h.cost, time.Minute, func(ctx context.Context) (opencost.CostSummary, error) { return a.client.CostSummary(ctx, nss) })
	every(a, h, "prometheus", &h.prom, time.Minute, a.client.homePrometheus)
	if a.homeCapacityOn() && !slices.Contains(h.dash.data.ResourceCounts.Restricted, "nodes") {
		every(a, h, "capacity", &h.capacity, 30*time.Second, a.client.CapacityOverview)
	}
	if a.served("argoproj.io", "rollouts") {
		every(a, h, "rollouts", &h.rollouts, 30*time.Second, func(ctx context.Context) (ResourceList, error) {
			return a.client.ListResources(ctx, "rollouts", "argoproj.io", nss)
		})
	}
	if served, _ := a.vulnReportsServed(); served {
		every(a, h, "vulnerabilities", &h.vulns, time.Minute, func(ctx context.Context) (*vulnResponse, error) {
			return a.client.Vulnerabilities(ctx, vulnQuery{view: vulnerabilities.ViewSummary, namespaces: nss})
		})
	}
	if a.cnpgInstalled() {
		every(a, h, "cnpg", &h.cnpg, 30*time.Second, func(ctx context.Context) (cnpgWorkspace, error) { return a.client.CNPGWorkspace(ctx, nss) })
	}
	if a.veleroInstalled() {
		every(a, h, "velero", &h.velero, 30*time.Second, a.client.VeleroWorkspace)
	}
	if a.sandboxInstalled() {
		every(a, h, "sandbox", &h.sandbox, 30*time.Second, func(ctx context.Context) (sandboxWorkspace, error) { return a.client.AgentSandboxWorkspace(ctx, nss) })
	}
	if a.kagentInstalled() {
		every(a, h, "kagent", &h.kagent, 30*time.Second, func(ctx context.Context) (kagentWorkspace, error) { return a.client.KagentWorkspace(ctx, nss) })
	}
	if a.substrateInstalled() {
		every(a, h, "substrate", &h.substrate, time.Minute, a.client.SubstrateWorkspace)
	}
	a.readHomeChanges(h, nss)
	if now := time.Now(); now.After(h.due["counts"]) {
		h.due["counts"] = now.Add(time.Minute)
		a.loadCounts()
	}
}

// homeCapacityOn says whether the Capacity page covers this cluster.
func (a *App) homeCapacityOn() bool {
	switch a.home.caps.data.Karpenter.State {
	case capacityapi.IntegrationAvailable, capacityapi.IntegrationDenied, capacityapi.IntegrationNotDetected:
		return true
	}
	return false
}

func (a *App) served(group, resource string) bool {
	return slices.ContainsFunc(a.catalog.all, func(r APIResource) bool { return r.Group == group && r.Name == resource })
}

func (c *Client) DashboardHelm(ctx context.Context, nss []string) (server.DashboardHelmSummary, error) {
	var out server.DashboardHelmSummary
	err := c.do(ctx, http.MethodGet, "/dashboard/helm", nsQuery(nss), &out)
	return out, err
}

func (c *Client) homePrometheus(ctx context.Context) (homePrometheus, error) {
	var out homePrometheus
	err := c.do(ctx, http.MethodGet, "/prometheus/status", nil, &out)
	return out, err
}

func (a *App) readHomeChanges(h *homeView, nss []string) {
	ch := &h.changes
	now := time.Now()
	if ch.loading || now.Before(h.due["changes"]) {
		return
	}
	h.due["changes"] = now.Add(homeStep)
	ch.gen++
	gen, cursor := ch.gen, ch.cursor
	ch.loading = true
	go func() {
		var b timelineBatch
		var err error
		if cursor != "" {
			b, err = a.client.TimelineSince(context.Background(), cursor, nss)
		} else {
			b, err = a.client.Timeline(context.Background(), now.Add(-homeDay), now, nss, homeChangesLimit)
		}
		a.post(func() {
			if gen != ch.gen {
				return
			}
			ch.loading, ch.err = false, err
			if err != nil {
				ch.cursor = ""
				h.due["changes"] = time.Now().Add(30 * time.Second)
				return
			}
			if cursor == "" {
				ch.events, ch.truncated = b.Events, b.Truncated
			} else if len(b.Events) > 0 {
				ch.add(b.Events)
			}
			ch.ok = true
			if b.Cursor != "" {
				ch.cursor = b.Cursor
			}
			if b.More {
				h.due["changes"] = time.Time{}
			}
		})
	}()
}

func (ch *homeChanges) add(events []TimelineEvent) {
	seen := map[string]bool{}
	out := make([]TimelineEvent, 0, len(events)+len(ch.events))
	cut := time.Now().Add(-homeDay)
	for _, list := range [][]TimelineEvent{events, ch.events} {
		for _, e := range list {
			if !seen[e.ID] && e.Timestamp.After(cut) {
				seen[e.ID] = true
				out = append(out, e)
			}
		}
	}
	slices.SortStableFunc(out, func(x, y TimelineEvent) int { return y.Timestamp.Compare(x.Timestamp) })
	if len(out) > homeChangesLimit {
		out, ch.truncated = out[:homeChangesLimit], true
	}
	ch.events = out
}

// floorOf is the web UI's isLowerBound: the read left some of the scope out.
func floorOf(cov resourceapi.Coverage) bool {
	return cov.Status == resourceapi.CoveragePartial ||
		cov.Status == resourceapi.CoverageComplete && slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByNamespaceCollection)
}

func isForbidden(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusForbidden
}
