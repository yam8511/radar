package nativeui

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"k8s.io/apimachinery/pkg/api/resource"
)

// Capacity is cluster-wide on purpose: supply (NodePools, Nodes, NodeClaims)
// cannot be narrowed to a namespace, so the namespace picker does not apply,
// and scoping only the pod-derived numbers would set one namespace's demand
// against everyone's supply.
//
// The web UI's Capacity is a hub and spokes, not tabs: Overview is the hub;
// Demand, Activity and a NodePool's page are reached from what references
// them, and each leads back.
const (
	pageCapacity = "page:capacity"

	capTabOverview = "Overview"
	capTabDemand   = "Demand"
	capTabActivity = "Activity"

	// The web UI's CAPACITY_REFRESH_INTERVAL_MS, and how fast it polls while
	// the server still syncs.
	capRefresh     = 30 * time.Second
	capSyncRefresh = 2500 * time.Millisecond
)

func (c *Client) CapacityOverview(ctx context.Context) (capacityapi.OverviewResponse, error) {
	var out capacityapi.OverviewResponse
	err := c.do(ctx, http.MethodGet, "/capacity", nil, &out)
	return out, err
}

func (c *Client) CapacityPool(ctx context.Context, name string) (capacityapi.PoolDetailResponse, error) {
	var out capacityapi.PoolDetailResponse
	err := c.do(ctx, http.MethodGet, "/capacity/pools/"+url.PathEscape(name), nil, &out)
	return out, err
}

// CapacityPools is one page of the NodePool list.
func (c *Client) CapacityPools(ctx context.Context, limit int, cursor string) (capacityapi.PoolListResponse, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out capacityapi.PoolListResponse
	err := c.do(ctx, http.MethodGet, "/capacity/pools", q, &out)
	return out, err
}

// CapacityPoolMembers is one page of a pool's nodes, claims or workloads.
func (c *Client) CapacityPoolMembers(ctx context.Context, name string, typ capacityapi.MemberType, limit int, cursor string) (capacityapi.MemberListResponse, error) {
	q := url.Values{}
	if typ != "" {
		q.Set("type", string(typ))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out capacityapi.MemberListResponse
	err := c.do(ctx, http.MethodGet, "/capacity/pools/"+url.PathEscape(name)+"/members", q, &out)
	return out, err
}

func (c *Client) CapacityDemand(ctx context.Context, state string) (capacityapi.DemandResponse, error) {
	q := url.Values{"limit": {"200"}}
	if state != "" {
		q.Set("state", state)
	}
	return c.CapacityDemandQuery(ctx, q)
}

// CapacityDemandQuery reads Demand with the query the caller builds (state,
// pool, owner, pod, limit, cursor).
func (c *Client) CapacityDemandQuery(ctx context.Context, q url.Values) (capacityapi.DemandResponse, error) {
	var out capacityapi.DemandResponse
	err := c.do(ctx, http.MethodGet, "/capacity/demand", q, &out)
	return out, err
}

// CapacityActivity reads one page of Activity: the web UI's
// useCapacityActivity parameters.
func (c *Client) CapacityActivity(ctx context.Context, f capActivityQuery) (capacityapi.ActivityResponse, error) {
	q := url.Values{}
	if f.limit > 0 {
		q.Set("limit", strconv.Itoa(f.limit))
	}
	for k, v := range map[string]string{"cursor": f.cursor, "since": f.since, "pool": f.pool, "claim": f.claim, "node": f.node, "type": f.typ} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var out capacityapi.ActivityResponse
	err := c.do(ctx, http.MethodGet, "/capacity/activity", q, &out)
	return out, err
}

// capCursorInvalid: the server no longer knows a held page cursor.
func capCursorInvalid(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == "capacity_cursor_invalid"
}

// loaded is one read: its answer, or why there is none.
type loaded[T any] struct {
	data    T
	ok      bool
	err     error
	loading bool
	gen     int
}

type capacityView struct {
	// screen is Overview, Demand or Activity; a pool's page opens over it.
	screen string
	due    map[string]time.Time

	overview loaded[capacityapi.OverviewResponse]
	// overviewAt is when the overview last answered, good or not.
	overviewAt time.Time
	scroll     ui.ScrollState
	explain    bool
	groupOpen  map[string]bool
	schedOpen  bool
	kueue      capKueueUI

	// The Pool page and Demand (view_capacity_pool*.go, *_demand*.go).
	pool, poolSection string
	poolData          loaded[capacityapi.PoolDetailResponse]
	poolSel           int
	poolScroll        ui.ScrollState
	// demandState and demandPool are the filters a link opened Demand with.
	demandState string
	demandPool  string
	demandSel   int
	// pd is whatever else the Pool page and Demand keep.
	pd any

	act capActivity
}

func newCapacityView() *capacityView {
	return &capacityView{screen: capTabOverview, due: map[string]time.Time{}, groupOpen: map[string]bool{},
		demandSel: -1, poolSel: -1, act: newCapActivity()}
}

// loadCapacity refreshes what the open screen shows, now.
func (a *App) loadCapacity() {
	v := a.capacity
	clear(v.due)
	v.act.due = time.Time{}
	if v.pool != "" {
		a.loadCapacityPool()
	}
}

// capPollOverview reads the overview while it is drawn, as often as the web
// UI's capacityRefetchInterval.
func (a *App) capPollOverview(c *ui.Context) {
	if a.switching() {
		return
	}
	v := a.capacity
	every := capRefresh
	if v.overview.ok && v.overview.data.State == capacityapi.IntegrationSyncing {
		every = capSyncRefresh
	}
	c.After(min(every, homeStep))
	pollRead(a, v.due, "overview", &v.overview, every, a.client.CapacityOverview, func() { v.overviewAt = time.Now() })
}

func (a *App) loadCapacityPool() {
	v := a.capacity
	name := v.pool
	load(a, &v.poolData, func(ctx context.Context) (capacityapi.PoolDetailResponse, error) {
		return a.client.CapacityPool(ctx, name)
	})
}

func load[T any](a *App, l *loaded[T], read func(context.Context) (T, error)) {
	l.gen++
	gen := l.gen
	l.loading = true
	go func() {
		d, err := read(context.Background())
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = d, true
			}
		})
	}()
}

// --- Navigation: the web UI's /capacity routes.

// capacityGo opens a screen: Overview, Demand or Activity.
func (a *App) capacityGo(screen string) {
	v := a.capacity
	v.screen, v.pool, v.poolSection = screen, "", ""
	a.capacityShow()
}

// capacityTab is capacityGo, by the name the GPUs page calls it.
func (a *App) capacityTab(tab string) { a.capacityGo(tab) }

// capacityShow brings the page forward, or on it closes a drawer over it.
func (a *App) capacityShow() {
	if a.page == pageCapacity {
		a.closeDetail()
		return
	}
	a.showPage(pageCapacity)
}

// capacityShowDemand opens Demand narrowed to one state ("" for all).
func (a *App) capacityShowDemand(state capacityapi.DemandState) {
	a.capacityShowDemandIn(state, "")
}

// capacityShowDemandIn opens Demand narrowed to a state and a pool.
func (a *App) capacityShowDemandIn(state capacityapi.DemandState, pool string) {
	v := a.capacity
	v.demandState, v.demandPool, v.demandSel = string(state), pool, -1
	a.capacityGo(capTabDemand)
}

// capacityShowActivity opens Activity with only a pool's filter ("" for
// none), as the web UI's /capacity/activity?pool= link does.
func (a *App) capacityShowActivity(pool string) {
	v := a.capacity
	v.act.reset(capActivityFilters{pool: pool})
	a.capacityGo(capTabActivity)
}

func (a *App) capacityOpenPool(name string) { a.capacityOpenPoolSection(name, "summary") }

// capacityOpenPoolSection opens a pool's page on summary, workloads, members
// or configuration.
func (a *App) capacityOpenPoolSection(name, section string) {
	v := a.capacity
	switch section {
	case "workloads", "members", "configuration":
	default:
		section = "summary"
	}
	if v.pool != name {
		v.poolData = loaded[capacityapi.PoolDetailResponse]{gen: v.poolData.gen}
		v.pool = name
		a.loadCapacityPool()
	}
	v.poolSection = section
	a.capacityShow()
}

// capacityTitle is the web UI's capacityWorkspaceRoute.pageTitle.
func (a *App) capacityTitle() string {
	v := a.capacity
	switch {
	case v.pool != "":
		return v.pool
	case v.screen == capTabDemand:
		return "Capacity Demand"
	case v.screen == capTabActivity:
		return "Capacity Activity"
	}
	return "Capacity"
}

// capacityDenied: the caller cannot list Nodes cluster-wide (every route), or
// NodePools exist and cannot be listed (the Karpenter routes).
func capacityDenied(err error) (string, bool) {
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
		return ae.Message, true
	}
	return "", false
}

// glyph is the certainty mark every quantity carries: = exact, ≥ a lower
// bound, ≤ an upper bound, ? not observed.
func glyph(c capacityapi.Certainty) string {
	switch c {
	case capacityapi.CertaintyExact:
		return "="
	case capacityapi.CertaintyLowerBound:
		return "≥"
	case capacityapi.CertaintyUpperBound:
		return "≤"
	}
	return "?"
}

func resourceRank(r string) int {
	switch {
	case r == "cpu":
		return 0
	case r == "memory":
		return 1
	case strings.Contains(r, "gpu") || strings.Contains(r, "accelerator"):
		return 2
	case strings.Contains(r, "/"):
		return 3
	case r == "pods" || r == "nodes":
		return 4
	case r == "ephemeral-storage":
		return 5
	case strings.HasPrefix(r, "hugepages-"):
		return 7
	}
	return 6
}

func sortedResources(names []string) []string {
	sort.Slice(names, func(i, j int) bool {
		ri, rj := resourceRank(names[i]), resourceRank(names[j])
		if ri != rj {
			return ri < rj
		}
		return names[i] < names[j]
	})
	return names
}

func resourceLabel(r string) string {
	switch r {
	case "cpu":
		return "CPU"
	case "memory":
		return "Memory"
	case "ephemeral-storage":
		return "Ephemeral storage"
	case "nvidia.com/gpu":
		return "GPU"
	case "pods":
		return "Pods"
	case "nodes":
		return "Nodes"
	}
	return r
}

// formatQuantity reads a resource.Quantity the way the web Capacity does:
// CPU in cores, memory and disk in binary units, the rest as written.
func formatQuantity(r, q string) string {
	parsed, err := resource.ParseQuantity(q)
	if err != nil {
		return q
	}
	switch r {
	case "cpu":
		milli := parsed.MilliValue()
		if milli%1000 != 0 && milli < 10000 {
			return trimFloat(float64(milli)/1000) + " cores"
		}
		return strconv.FormatInt(int64(math.Round(float64(milli)/1000)), 10) + " cores"
	case "memory", "ephemeral-storage":
		return formatBytes(float64(parsed.Value()))
	}
	return q
}

func quantityValue(q string) (float64, bool) {
	parsed, err := resource.ParseQuantity(q)
	if err != nil {
		return 0, false
	}
	return parsed.AsApproximateFloat64(), true
}

func humanizeCode(code string) string {
	words := strings.ReplaceAll(code, "_", " ")
	var b strings.Builder
	for i, r := range words {
		if i > 0 && r >= 'A' && r <= 'Z' {
			prev := words[i-1]
			if prev >= 'a' && prev <= 'z' || prev >= '0' && prev <= '9' {
				b.WriteByte(' ')
			}
		}
		b.WriteRune(r)
	}
	s := b.String()
	if s == "" {
		return "Capacity signal"
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	for _, f := range [][2]string{{"Nodeclass", "NodeClass"}, {"Node Class", "NodeClass"}, {"Node Pool", "NodePool"}} {
		s = strings.ReplaceAll(s, f[0], f[1])
	}
	return s
}

func demandStateLabel(s capacityapi.DemandState) string {
	switch s {
	case capacityapi.DemandWaitingForScheduler:
		return "Waiting for scheduler"
	case capacityapi.DemandHeld:
		return "Held by scheduling gate"
	case capacityapi.DemandAwaitingCapacity:
		return "Awaiting capacity"
	case capacityapi.DemandBlocked:
		return "Blocked"
	}
	return "Unknown"
}

func activityTypeLabel(t capacityapi.ActivityType) string {
	switch t {
	case capacityapi.ActivityLaunchFailure:
		return "Launch failure"
	case capacityapi.ActivityRegistrationFailure:
		return "Registration failure"
	case capacityapi.ActivityInitializationFailure:
		return "Initialization failure"
	case capacityapi.ActivityConfigChange:
		return "Configuration change"
	}
	s := string(t)
	if s == "" {
		return "Unknown"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
