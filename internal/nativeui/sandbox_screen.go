package nativeui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The Agent Sandbox workspace: the server's summary, and the three kinds as
// the resource list endpoint read them, all with the namespace filter applied
// (web/src/components/agentsandbox/data.ts, lists.ts).

// sbScreenWideAt is the width the Agent Sandbox tables show every column at.
// Below it each folds its secondary columns into the cell they qualify.
const (
	sbScreenWideAt = 980
	// Below this, a drawer is open beside a small window: cells stack.
	sbScreenStackedAt = 560
	sbScreenPage      = 100
)

type sbScreenKind struct {
	key, kind, group string
	noun, nouns      string
}

// sbScreenKinds are the kinds that have a list here, by tab.
var sbScreenKinds = map[int]sbScreenKind{
	sandboxTabSandboxes: {"sandboxes", "Sandbox", sandboxGroup, "sandbox", "sandboxes"},
	sandboxTabClaims:    {"claims", "SandboxClaim", sandboxExtGroup, "claim", "claims"},
	sandboxTabWarmPools: {"warmPools", "SandboxWarmPool", sandboxExtGroup, "warm pool", "warm pools"},
}

func sbScreenTabOf(it KindItem) (int, bool) {
	for tab, k := range sbScreenKinds {
		if it.Kind == k.kind && it.Group == k.group {
			return tab, true
		}
	}
	return 0, false
}

type sbScreenAnswer struct {
	items []*unstructured.Unstructured
	cov   resourceapi.Coverage
}

type sbScreenList struct {
	pgScreenRead[sbScreenAnswer]
	served bool
	step   time.Duration // between reads while parts of the kind still load
}

// sbScreenItem is an object with what every frame would otherwise work out
// again.
type sbScreenItem struct {
	u         *unstructured.Unstructured
	key       string // namespace/name
	status    sandboxReading
	level     health.Level // of its Needs attention row, else its own
	attention bool
	expired   bool
	owner     *agentsandbox.Ref // the claim or warm pool a Sandbox belongs to
	pool      string            // the warm pool a claim names
	bound     string            // the Sandbox a claim names
}

type sbScreenClaims struct{ total, bound, expired int }

// sbScreenData joins the three kinds and the server's summary.
type sbScreenData struct {
	rows   map[int][]*sbScreenItem
	claims map[string]sbScreenClaims // by the pool they name
	pools  map[string]bool
	picks  map[int][]string // the pools a list can be narrowed to
}

// sbScreenFilter is what one list is narrowed to.
type sbScreenFilter struct {
	segment int
	pool    string // namespace/name
	state   string
	query   string
	limit   int
}

const (
	sbScreenNotReady        = "notReady"
	sbScreenRecentlyExpired = "recentlyExpired"
)

type sandboxView struct {
	tab     int
	width   float32
	scope   string
	due     map[string]time.Time
	ws      pgScreenRead[sandboxWorkspace]
	lists   map[int]*sbScreenList
	server  *sandboxServer
	joined  *sbScreenData
	filters map[int]*sbScreenFilter
	pods    map[string]*loaded[[]agentsandbox.Ref]
	open    map[string]bool
	showAll bool
	side    sbScreenSidebar
}

func newSandboxView() *sandboxView {
	v := &sandboxView{filters: map[int]*sbScreenFilter{}, open: map[string]bool{}}
	for tab := range sbScreenKinds {
		v.filters[tab] = &sbScreenFilter{limit: sbScreenPage}
	}
	v.reset("")
	return v
}

// reset drops what another scope answered, never shown while this one's loads.
func (v *sandboxView) reset(scope string) {
	// A read still on its way must not land on this scope.
	gen := v.ws.gen + 1
	v.scope, v.due, v.ws, v.server, v.joined = scope, map[string]time.Time{}, pgScreenRead[sandboxWorkspace]{}, nil, nil
	v.ws.gen = gen
	v.lists, v.pods = map[int]*sbScreenList{}, map[string]*loaded[[]agentsandbox.Ref]{}
	for tab := range sbScreenKinds {
		v.lists[tab] = &sbScreenList{served: true}
	}
}

func (v *sandboxView) stacked() bool { return v.width > 0 && v.width < sbScreenStackedAt }

func (v *sandboxView) wide() bool { return v.width == 0 || v.width >= sbScreenWideAt }

// sandboxTab shows one of the workspace's screens, not narrowed.
func (a *App) sandboxTab(tab int) { a.sbScreenShow(tab, sbScreenFilter{}) }

func (a *App) sbScreenShow(tab int, f sbScreenFilter) {
	v := a.sandbox
	v.tab = tab
	if v.filters[tab] != nil {
		f.limit = sbScreenPage
		*v.filters[tab] = f
	}
	if a.page == pageSandbox {
		a.closeDetail()
		return
	}
	a.showPage(pageSandbox)
}

// loadSandbox reads everything again as the next frame polls it.
func (a *App) loadSandbox() { clear(a.sandbox.due) }

func (a *App) sbScreenRescope() *sandboxView {
	v := a.sandbox
	if scope := a.homeScope(); v.scope != scope {
		v.reset(scope)
	}
	return v
}

// pollSandbox keeps the summary current, for the screens and the sidebar.
func (a *App) pollSandbox(c *ui.Context) {
	if a.switching() || !a.sandboxInstalled() {
		return
	}
	c.After(homeStep)
	v := a.sbScreenRescope()
	ns := a.selectedNamespaces()
	ws := &v.ws
	pollRead(a, v.due, "summary", &ws.loaded, sandboxInterval, func(ctx context.Context) (sandboxWorkspace, error) {
		return a.client.AgentSandboxWorkspace(ctx, ns)
	}, func() {
		if ws.err == nil {
			ws.at, v.joined, v.server = time.Now(), nil, nil
			if ws.data.Installed {
				v.server = sandboxServerReadings(&ws.data)
			}
		}
	})
}

func (a *App) sbScreenPollLists(c *ui.Context) {
	if a.switching() {
		return
	}
	v := a.sbScreenRescope()
	ns := a.selectedNamespaces()
	due := v.due
	for tab, k := range sbScreenKinds {
		item, ok := a.catalog.ForRef(k.kind, k.group)
		r := v.lists[tab]
		if r.served != ok {
			r.served, v.joined = ok, nil
		}
		if !ok {
			continue
		}
		pollRead(a, due, k.key, &r.loaded, sandboxInterval, func(ctx context.Context) (sbScreenAnswer, error) {
			l, err := a.client.ListResources(ctx, item.Resource, item.Group, ns)
			out := sbScreenAnswer{cov: l.Coverage}
			for _, o := range l.Items {
				out.items = append(out.items, bkUnstructured(o))
			}
			return out, err
		}, func() {
			v.joined = nil
			wait := time.Duration(0)
			switch {
			case sbScreenStillLoading(r.err):
				wait = 2 * time.Second
			case r.err == nil && slices.ContainsFunc(r.data.cov.Gaps, func(g resourceapi.Gap) bool { return g.Code == "kind_sync_pending" }):
				r.step = min(max(r.step*2, 5*time.Second), sandboxInterval)
				wait = r.step
			default:
				r.step = 0
			}
			if r.err == nil {
				r.at = time.Now()
			}
			if wait > 0 {
				due[k.key] = time.Now().Add(wait)
				time.AfterFunc(wait, func() { a.post(func() {}) })
			}
		})
	}
}

func sbScreenStillLoading(err error) bool { return errorCode(err) == "kind_sync_pending" }

func sbScreenDenied(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Code == "user_forbidden")
}

type sbScreenState int

const (
	sbScreenLoading sbScreenState = iota
	sbScreenRead
	sbScreenFailed
	sbScreenNotServed
)

func (r *sbScreenList) state() sbScreenState {
	switch {
	case !r.served:
		return sbScreenNotServed
	case r.ok:
		return sbScreenRead
	case r.err != nil && !sbScreenStillLoading(r.err):
		return sbScreenFailed
	}
	return sbScreenLoading
}

func (r *sbScreenList) partial() bool {
	return r.state() == sbScreenRead && r.data.cov.Status == resourceapi.CoveragePartial
}

// readIn says the kind was read in full in one namespace, so an object missing
// from it there is absent rather than unread.
func (r *sbScreenList) readIn(namespace string) bool {
	switch r.state() {
	case sbScreenNotServed:
		return true
	case sbScreenRead:
	default:
		return false
	}
	has := func(s *resourceapi.Scope) bool {
		return s != nil && s.Namespaces != nil && slices.Contains(s.Namespaces.Names, namespace)
	}
	c := r.data.cov
	switch {
	case c.Status == resourceapi.CoveragePartial:
		return has(c.Read)
	case c.Status != resourceapi.CoverageComplete:
		return false
	case c.Scope.Type == resourceapi.ScopeNamespaces || collectedInPart(c):
		return has(&c.Scope)
	}
	return true
}

// gap is why the kind was not read in full, empty when it was.
func (r *sbScreenList) gap(key string) string {
	switch r.state() {
	case sbScreenLoading:
		return "still loading"
	case sbScreenFailed:
		if sbScreenDenied(r.err) {
			return "no access — missing " + sandboxKindPermission[key]
		}
		return "couldn’t be read: " + r.err.Error()
	case sbScreenRead:
		text := strings.TrimPrefix(coverageNote(r.data.cov, "objects"), "Partial results. ")
		return strings.TrimSuffix(firstNonEmpty(text, narrowedNote(r.data.cov)), ".")
	}
	return ""
}

// emptyText is what was read, so an unread kind never reads as none.
func (r *sbScreenList) emptyText(key string) string {
	kind := sandboxKindLabel[key]
	switch r.state() {
	case sbScreenLoading:
		return kind + " are still loading."
	case sbScreenFailed:
		if sbScreenDenied(r.err) {
			return "Unknown: no access to " + kind + " (missing " + sandboxKindPermission[key] + ")."
		}
		return "Unknown: " + kind + " couldn’t be read (" + r.err.Error() + ")."
	case sbScreenNotServed:
		return kind + " aren’t served in this cluster: their CRD isn’t installed."
	}
	return emptyListText(kind, r.data.cov, false) + "."
}

// sbScreenGaps names the kinds a screen reads that were not read in full.
func (v *sandboxView) sbScreenGaps(tabs ...int) string {
	var gaps []string
	for _, tab := range tabs {
		key := sbScreenKinds[tab].key
		if g := v.lists[tab].gap(key); g != "" {
			gaps = append(gaps, sandboxKindLabel[key]+" ("+g+")")
		}
	}
	if len(gaps) == 0 {
		return ""
	}
	return "Radar couldn’t read all of the Agent Sandbox objects on this screen: " + strings.Join(gaps, "; ") + ". What it couldn’t read shows as unknown."
}

// sbScreenOwner is the object that controls a Sandbox: a warm pool or a claim.
// other is what else owns it.
func sbScreenOwner(u *unstructured.Unstructured) (owner, other *agentsandbox.Ref) {
	refs := list(u.Object, "metadata", "ownerReferences")
	if len(refs) == 0 {
		return nil, nil
	}
	pick := refs[0]
	for _, r := range refs {
		if on, _ := r["controller"].(bool); on {
			pick = r
			break
		}
	}
	kind, name := str(pick, "kind"), str(pick, "name")
	if kind == "" || name == "" {
		return nil, nil
	}
	ref := &agentsandbox.Ref{Kind: kind, Group: sandboxExtGroup, Namespace: u.GetNamespace(), Name: name}
	if kind == "SandboxWarmPool" || kind == "SandboxClaim" {
		return ref, nil
	}
	return nil, ref
}

var sbScreenRank = map[health.Level]int{
	health.LevelUnhealthy: 0, sandboxAlert: 1, health.LevelDegraded: 2, health.LevelUnknown: 3, health.LevelHealthy: 4, health.LevelNeutral: 5,
}

func sbScreenCalm(l health.Level) bool { return l == health.LevelHealthy || l == health.LevelNeutral }

// data joins what was read, once per answer.
func (v *sandboxView) data() *sbScreenData {
	if v.joined != nil {
		return v.joined
	}
	d := &sbScreenData{rows: map[int][]*sbScreenItem{}, claims: map[string]sbScreenClaims{}, pools: map[string]bool{}, picks: map[int][]string{}}
	v.joined = d
	for tab, k := range sbScreenKinds {
		for _, u := range v.lists[tab].data.items {
			it := &sbScreenItem{u: u, key: u.GetNamespace() + "/" + u.GetName(), status: sandboxReadingOf(u)}
			object := sandboxObjectKey(k.kind, u.GetNamespace(), u.GetName())
			it.level = it.status.Level
			if t := v.server.tone(object); t != "" {
				it.level = t
			}
			it.expired = it.status.Text == "Expired"
			switch {
			case v.server != nil:
				it.attention = v.server.attention[object]
			case tab == sandboxTabClaims:
				it.attention = !sbScreenCalm(it.level) && it.level != health.LevelUnknown
			default:
				it.attention = !sbScreenCalm(it.level)
			}
			switch tab {
			case sandboxTabClaims:
				it.pool, it.bound = agentsandbox.ClaimWarmPool(u), agentsandbox.ClaimSandbox(u)
				if it.pool != "" {
					key := u.GetNamespace() + "/" + it.pool
					n := d.claims[key]
					n.total++
					if it.expired {
						n.expired++
					} else if it.bound != "" {
						n.bound++
					}
					d.claims[key] = n
				}
			case sandboxTabSandboxes:
				it.owner, _ = sbScreenOwner(u)
			case sandboxTabWarmPools:
				d.pools[it.key] = true
			}
			d.rows[tab] = append(d.rows[tab], it)
		}
	}
	pools := map[int]map[string]bool{sandboxTabSandboxes: {}, sandboxTabClaims: {}}
	for key := range d.pools {
		pools[sandboxTabSandboxes][key], pools[sandboxTabClaims][key] = true, true
	}
	// A Sandbox a claim names but doesn't own, adopted from a warm pool, still
	// belongs to that claim.
	claimed := map[string]*agentsandbox.Ref{}
	for _, it := range d.rows[sandboxTabClaims] {
		ns := it.u.GetNamespace()
		if it.bound != "" {
			claimed[ns+"/"+it.bound] = &agentsandbox.Ref{Kind: "SandboxClaim", Group: sandboxExtGroup, Namespace: ns, Name: it.u.GetName()}
		}
		if it.pool != "" {
			pools[sandboxTabClaims][ns+"/"+it.pool] = true
		}
	}
	for _, it := range d.rows[sandboxTabSandboxes] {
		if it.owner != nil && it.owner.Kind == "SandboxWarmPool" {
			it.pool = it.owner.Name
			pools[sandboxTabSandboxes][it.owner.Namespace+"/"+it.owner.Name] = true
		}
		if c := claimed[it.key]; c != nil {
			it.owner = c
		}
	}
	for tab, set := range pools {
		for key := range set {
			d.picks[tab] = append(d.picks[tab], key)
		}
		slices.Sort(d.picks[tab])
	}
	for _, rows := range d.rows {
		slices.SortStableFunc(rows, func(a, b *sbScreenItem) int {
			return cmp.Or(cmp.Compare(sbScreenRank[a.level], sbScreenRank[b.level]), cmp.Compare(a.key, b.key))
		})
	}
	return d
}

var sbScreenSegments = map[int][]string{
	sandboxTabSandboxes: {"All", "Needs attention", "Ready", "Settled"},
	sandboxTabClaims:    {"All", "Needs attention", "Bound", "Expired"},
	sandboxTabWarmPools: {"All", "Needs attention", "Ready"},
}

const sbScreenAttention = 1 // every list's second segment

func (it *sbScreenItem) in(tab, segment int) bool {
	switch {
	case segment == 0:
		return true
	case segment == sbScreenAttention:
		return it.attention
	case tab == sandboxTabClaims && segment == 2:
		return !it.expired && it.bound != ""
	case tab == sandboxTabClaims:
		return it.expired
	case it.attention:
		return false
	case tab == sandboxTabWarmPools:
		return it.status.Level == health.LevelHealthy
	case segment == 2:
		return it.level == health.LevelHealthy
	}
	return it.level == health.LevelNeutral
}

func (f *sbScreenFilter) narrowed() bool { return f.pool != "" || f.state != "" || f.segment != 0 }

func (f *sbScreenFilter) keeps(tab int, it *sbScreenItem, now time.Time) bool {
	if !it.in(tab, f.segment) || f.pool != "" && (it.pool == "" || it.u.GetNamespace()+"/"+it.pool != f.pool) {
		return false
	}
	switch f.state {
	case sbScreenNotReady:
		if it.status.Level == health.LevelHealthy {
			return false
		}
	case sbScreenRecentlyExpired:
		at, ok := agentsandbox.ExpiryTime(it.u)
		if age := now.Sub(at); !it.expired || !ok || age < 0 || age > 7*24*time.Hour {
			return false
		}
	}
	q := strings.ToLower(strings.TrimSpace(f.query))
	return q == "" || strings.Contains(strings.ToLower(it.u.GetName()), q)
}

// attentionPending says the summary, which decides what needs attention, has
// not answered yet.
func (v *sandboxView) attentionPending() bool { return !v.ws.ok && v.ws.err == nil }

func (v *sandboxView) attentionPartial(tab int) bool {
	if v.lists[tab].partial() {
		return true
	}
	if v.server == nil {
		return false
	}
	s := v.server.sidebar
	return map[int]bool{sandboxTabSandboxes: s.Sandboxes.LowerBound, sandboxTabClaims: s.Claims.LowerBound, sandboxTabWarmPools: s.WarmPools.LowerBound}[tab]
}

// subtitle is how many there are, how many need attention and where.
func (v *sandboxView) subtitle(tab int, namespaces []string) string {
	r := v.lists[tab]
	if r.state() != sbScreenRead {
		return ""
	}
	rows, k := v.data().rows[tab], sbScreenKinds[tab]
	attention := 0
	in := map[string]bool{}
	for _, it := range rows {
		in[it.u.GetNamespace()] = true
		if it.attention {
			attention++
		}
	}
	parts := []string{bounded(r.partial(), len(rows)) + " " + cond(len(rows) == 1, k.noun, k.nouns)}
	if attention > 0 && !v.attentionPending() {
		parts = append(parts, bounded(v.attentionPartial(tab), attention)+" need attention")
	}
	if len(namespaces) > 0 {
		parts = append(parts, "in "+strings.Join(namespaces, ", "))
	} else if len(in) == 1 {
		parts = append(parts, "in namespace "+rows[0].u.GetNamespace())
	}
	return strings.Join(parts, " · ")
}

// sbScreenOwnedPod is the one Pod a Sandbox owns, from its relationships, nil
// until they say so: a Pod that only carries its name may be another's.
func (a *App) sbScreenOwnedPod(namespace, name string) *agentsandbox.Ref {
	v := a.sandbox
	key := namespace + "/" + name
	r := v.pods[key]
	if r == nil {
		r = &loaded[[]agentsandbox.Ref]{}
		v.pods[key] = r
	}
	if !a.switching() {
		pollRead(a, v.due, "pod:"+key, r, sandboxInterval, func(ctx context.Context) ([]agentsandbox.Ref, error) {
			o, err := a.client.GetResource(ctx, "sandboxes", sandboxGroup, namespace, name)
			if err != nil || len(o.Relationships["children"]) == 0 {
				return nil, err
			}
			var children, pods []agentsandbox.Ref
			err = json.Unmarshal(o.Relationships["children"], &children)
			for _, c := range children {
				if c.Kind == "Pod" && c.Group == "" {
					pods = append(pods, c)
				}
			}
			return pods, err
		}, nil)
	}
	if len(r.data) != 1 {
		return nil
	}
	return &r.data[0]
}
