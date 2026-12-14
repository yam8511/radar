package nativeui

import (
	"context"
	"errors"
	"fmt"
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
const (
	pageCapacity = "page:capacity"

	capTabOverview = "Overview"
	capTabDemand   = "Demand"
	capTabActivity = "Activity"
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

func (c *Client) CapacityDemand(ctx context.Context, state string) (capacityapi.DemandResponse, error) {
	q := url.Values{"limit": {"200"}}
	if state != "" {
		q.Set("state", state)
	}
	var out capacityapi.DemandResponse
	err := c.do(ctx, http.MethodGet, "/capacity/demand", q, &out)
	return out, err
}

func (c *Client) CapacityActivity(ctx context.Context, typ, cursor string) (capacityapi.ActivityResponse, error) {
	q := url.Values{"limit": {"100"}}
	if typ != "" {
		q.Set("type", typ)
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out capacityapi.ActivityResponse
	err := c.do(ctx, http.MethodGet, "/capacity/activity", q, &out)
	return out, err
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
	tab      string
	overview loaded[capacityapi.OverviewResponse]

	pool     string
	poolData loaded[capacityapi.PoolDetailResponse]

	demand      loaded[capacityapi.DemandResponse]
	demandState string
	demandSel   int
	demandTable ui.ListState

	activity      loaded[capacityapi.ActivityResponse]
	activityType  string
	activityMore  bool
	activitySel   int
	activityTable ui.ListState

	poolSel   int
	poolTable ui.ListState

	scroll, poolScroll ui.ScrollState
}

func newCapacityView() *capacityView {
	return &capacityView{tab: capTabOverview, demandSel: -1, activitySel: -1, poolSel: -1}
}

func (a *App) loadCapacity() {
	v := a.capacity
	load(a, &v.overview, func(ctx context.Context) (capacityapi.OverviewResponse, error) { return a.client.CapacityOverview(ctx) })
	switch {
	case v.pool != "":
		a.loadCapacityPool()
	case v.tab == capTabDemand:
		a.loadCapacityDemand()
	case v.tab == capTabActivity:
		a.loadCapacityActivity("")
	}
}

func (a *App) loadCapacityPool() {
	v := a.capacity
	name := v.pool
	load(a, &v.poolData, func(ctx context.Context) (capacityapi.PoolDetailResponse, error) {
		return a.client.CapacityPool(ctx, name)
	})
}

func (a *App) loadCapacityDemand() {
	v := a.capacity
	state := v.demandState
	load(a, &v.demand, func(ctx context.Context) (capacityapi.DemandResponse, error) {
		return a.client.CapacityDemand(ctx, state)
	})
}

// loadCapacityActivity reads the first page, or with a cursor appends the
// next one.
func (a *App) loadCapacityActivity(cursor string) {
	v := a.capacity
	typ := v.activityType
	if cursor == "" {
		load(a, &v.activity, func(ctx context.Context) (capacityapi.ActivityResponse, error) {
			return a.client.CapacityActivity(ctx, typ, "")
		})
		return
	}
	v.activityMore = true
	gen := v.activity.gen
	go func() {
		page, err := a.client.CapacityActivity(context.Background(), typ, cursor)
		a.post(func() {
			v.activityMore = false
			if gen != v.activity.gen {
				return
			}
			if err != nil {
				v.activity.err = err
				return
			}
			page.Items = append(v.activity.data.Items, page.Items...)
			page.Aggregate = v.activity.data.Aggregate
			v.activity.data = page
		})
	}()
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

func certaintyWords(c capacityapi.Certainty) string {
	switch c {
	case capacityapi.CertaintyExact:
		return "Exact: the source was fully observed"
	case capacityapi.CertaintyLowerBound:
		return "Lower bound: the source was only partly observed"
	case capacityapi.CertaintyUpperBound:
		return "Upper bound: computed from a lower-bound input"
	}
	return "Unknown: the source was not observed"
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

// quantityText is one observation on one line: "4 cores · 15.6 GiB · 3 pods".
func quantityText(o *capacityapi.QuantityObservation, max int) string {
	if o == nil || len(o.Resources) == 0 {
		return ""
	}
	names := make([]string, 0, len(o.Resources))
	for r := range o.Resources {
		names = append(names, r)
	}
	names = sortedResources(names)
	var parts []string
	for i, r := range names {
		if max > 0 && i == max {
			parts = append(parts, fmt.Sprintf("+%d", len(names)-max))
			break
		}
		q := formatQuantity(r, o.Resources[r])
		switch {
		case r == "cpu" || r == "memory":
		case r == "pods":
			q += " pods"
		default:
			q = r + " " + q
		}
		parts = append(parts, q)
	}
	return strings.Join(parts, " · ")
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

func capacityManagerLabel(m capacityapi.CapacityManager) string {
	switch m {
	case capacityapi.ManagerKarpenter:
		return "Karpenter"
	case capacityapi.ManagerGKEAutoscaler:
		return "GKE autoscaler"
	case capacityapi.ManagerClusterAutoscaler:
		return "Cluster Autoscaler"
	case capacityapi.ManagerAKSAutoscaler:
		return "AKS autoscaler"
	}
	return string(m)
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

func demandStateTone(s capacityapi.DemandState) Tone {
	switch s {
	case capacityapi.DemandBlocked:
		return ToneUnhealthy
	case capacityapi.DemandAwaitingCapacity:
		return ToneDegraded
	}
	return ToneNeutral
}

var demandStates = []capacityapi.DemandState{
	capacityapi.DemandBlocked, capacityapi.DemandAwaitingCapacity, capacityapi.DemandWaitingForScheduler,
	capacityapi.DemandHeld, capacityapi.DemandUnknown,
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

var activityTypes = []capacityapi.ActivityType{
	capacityapi.ActivityProvision, capacityapi.ActivityLaunchFailure, capacityapi.ActivityRegistrationFailure,
	capacityapi.ActivityInitializationFailure, capacityapi.ActivityDisruption, capacityapi.ActivityInterruption,
	capacityapi.ActivityTermination, capacityapi.ActivityConfigChange,
}

func activityStateTone(s capacityapi.ActivityState) Tone {
	switch s {
	case capacityapi.ActivityFailed:
		return ToneUnhealthy
	case capacityapi.ActivityBlocked:
		return ToneDegraded
	case capacityapi.ActivityCompleted:
		return ToneHealthy
	}
	return ToneNeutral
}

// activityStateLabel: "ended" is a claim gone before Ready with no recorded
// cause, deliberately not a failure.
func activityStateLabel(s capacityapi.ActivityState) string {
	if s == capacityapi.ActivityEnded {
		return "Ended (cause not recorded)"
	}
	str := string(s)
	if str == "" {
		return "Unknown"
	}
	return strings.ToUpper(str[:1]) + str[1:]
}

// countText is a count from a source the coverage says was fully, partly or
// not observed: absent is never zero.
func countText(n *int, cov capacityapi.SourceCoverage, have bool) string {
	if n == nil || !have || cov.Status == "" {
		return "–"
	}
	if lowerBound(cov) {
		return fmt.Sprintf("≥%d", *n)
	}
	return strconv.Itoa(*n)
}

func observed(cov capacityapi.SourceCoverage) bool {
	return cov.Status == capacityapi.CoverageAvailable || cov.Status == capacityapi.CoveragePartial
}

// lowerBound mirrors the web: partial coverage, or anything narrower than the
// cluster, is a floor. Stale node metrics are reported but are not partial.
func lowerBound(cov capacityapi.SourceCoverage) bool {
	if !observed(cov) {
		return false
	}
	stale := cov.ReasonCode == "node_metrics_stale"
	return (cov.Status == capacityapi.CoveragePartial && !stale) || cov.Scope != capacityapi.CoverageScopeCluster
}

func coverageSentence(cov capacityapi.SourceCoverage, subject string) string {
	if cov.Reason != "" {
		return cov.Reason
	}
	switch cov.Status {
	case "":
		return subject + " coverage was not reported"
	case capacityapi.CoverageAvailable:
		if cov.Scope != capacityapi.CoverageScopeCluster {
			return subject + " is a lower bound: only the namespaces you can read"
		}
		return subject + " observed"
	case capacityapi.CoveragePartial:
		return subject + " has partial coverage"
	case capacityapi.CoverageDenied:
		return subject + " is hidden by permissions"
	case capacityapi.CoverageSyncing:
		return subject + " is still syncing"
	case capacityapi.CoverageError:
		return subject + " could not be observed"
	}
	return subject + " is unavailable"
}

var coverageLabels = map[capacityapi.CoverageSource]string{
	capacityapi.CoverageNodePools: "NodePools", capacityapi.CoverageNodeClaims: "NodeClaims", capacityapi.CoverageNodeClasses: "NodeClasses",
	capacityapi.CoverageNodes: "Nodes", capacityapi.CoveragePods: "Pods", capacityapi.CoverageWorkloads: "Workloads",
	capacityapi.CoverageKarpenterObjectEvents: "Karpenter events", capacityapi.CoverageNodeMetrics: "Node metrics",
	capacityapi.CoverageTimeline: "Timeline", capacityapi.CoverageAutoscalerStatus: "Autoscaler status",
}

// coverageGaps names each source that was not fully observed, skipping the
// Karpenter sources on a cluster without it and a merely unpublished
// autoscaler status, which says nothing about the fleet.
func coverageGaps(meta capacityapi.ResponseMeta, karpenter bool) []string {
	var out []string
	for _, src := range capacityapi.CoverageSources {
		cov, ok := meta.Coverage[src]
		if !ok {
			continue
		}
		switch src {
		case capacityapi.CoverageNodePools, capacityapi.CoverageNodeClaims, capacityapi.CoverageNodeClasses, capacityapi.CoverageKarpenterObjectEvents:
			if !karpenter {
				continue
			}
		case capacityapi.CoverageTimeline:
			// Only Activity reads the timeline; it says so there.
			continue
		}
		if cov.Status == capacityapi.CoverageAvailable && cov.Scope == capacityapi.CoverageScopeCluster {
			continue
		}
		if cov.Status == capacityapi.CoverageUnavailable && (src == capacityapi.CoverageAutoscalerStatus || src == capacityapi.CoverageNodeMetrics) {
			continue
		}
		out = append(out, coverageSentence(cov, coverageLabels[src]))
	}
	return out
}

func claimRollup(s *capacityapi.ClaimLifecycleSummary, orphaned *int) string {
	if s == nil {
		return ""
	}
	var parts []string
	push := func(n int, label string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, label))
		}
	}
	push(s.Ready, "ready")
	push(s.Initialized, "initialized")
	push(s.Registered, "registered")
	push(s.Launched, "launched")
	push(s.Pending, "pending")
	push(s.Failed, "failed")
	push(s.Terminating, "terminating")
	if orphaned != nil && *orphaned > 0 {
		parts = append(parts, fmt.Sprintf("+%d orphaned", *orphaned))
	}
	if len(parts) == 0 && s.Total == 0 {
		return "none yet"
	}
	return strings.Join(parts, " · ")
}

// capacitySignal is one Operational signal: a server action, or the
// inventory that sits outside live pools.
type capacitySignal struct {
	Tone   Tone
	Title  string
	Detail string
	Pools  []string
	// Demand / Activity: where the signal's evidence is.
	Demand   capacityapi.DemandState
	Activity bool
}

func actionTone(sev string) Tone {
	switch sev {
	case "critical", "error":
		return ToneUnhealthy
	case "warning", "alert":
		return ToneDegraded
	}
	return ToneNeutral
}

func capacitySignals(s capacityapi.OverviewSummary) []capacitySignal {
	var out []capacitySignal
	for _, a := range s.Actions {
		sig := capacitySignal{Tone: actionTone(a.HighestSeverity), Title: humanizeCode(a.Code)}
		switch a.Code {
		case "pending_demand_blocked":
			sig.Demand = capacityapi.DemandBlocked
		case "pending_demand_resource_pressure":
			sig.Demand = capacityapi.DemandAwaitingCapacity
		case "pending_demand_unclassified":
			sig.Demand = capacityapi.DemandUnknown
		case "pool_launches_failing":
			sig.Activity = true
		}
		var detail []string
		for i, r := range a.Reasons {
			if i == 2 {
				detail = append(detail, fmt.Sprintf("+%d more", len(a.Reasons)-2))
				break
			}
			if r.Count > 1 {
				detail = append(detail, fmt.Sprintf("%s ×%d", r.Reason, r.Count))
			} else {
				detail = append(detail, r.Reason)
			}
		}
		for i, p := range a.Pools {
			if i == 3 {
				more := fmt.Sprintf("+%d more", len(a.Pools)-3)
				if a.Truncated {
					more = fmt.Sprintf("+%d+ more", len(a.Pools)-3)
				}
				detail = append(detail, more)
				break
			}
			sig.Pools = append(sig.Pools, p.Ref.Name)
		}
		if len(a.Reasons) == 0 && a.Count > 0 {
			detail = append(detail, plural(a.Count, "occurrence", "occurrences"))
		}
		sig.Detail = strings.Join(detail, " · ")
		out = append(out, sig)
	}
	var parts []string
	if n := s.OrphanedClaimCount; n != nil && *n > 0 {
		parts = append(parts, fmt.Sprintf("%d %s a deleted NodePool", *n, map[bool]string{true: "claim references", false: "claims reference"}[*n == 1]))
	}
	if n := s.UnpooledNodeCount; n != nil && *n > 0 {
		parts = append(parts, fmt.Sprintf("%d %s outside Karpenter pools", *n, map[bool]string{true: "node is", false: "nodes are"}[*n == 1]))
	}
	if len(parts) > 0 {
		tail := "This may be intentional."
		if len(parts) > 1 {
			tail = "Both may be intentional."
		}
		out = append(out, capacitySignal{Tone: ToneNeutral, Title: "Inventory outside live pools", Detail: strings.Join(parts, "; ") + ". " + tail})
	}
	rank := map[Tone]int{ToneUnhealthy: 0, ToneDegraded: 1, ToneNeutral: 2, ToneHealthy: 3}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Tone] < rank[out[j].Tone] })
	return out
}

// ledgerRow is one resource of the scheduling bar, as numbers that keep
// their certainty: requests, allocatable, in-flight claims, pending demand.
type ledgerRow struct {
	Resource                                  string
	Requested, Allocatable, InFlight, Pending string
	Percent                                   *float64
}

func schedulingRows(sc *capacityapi.SchedulingCapacity, demand *capacityapi.QuantityObservation) []ledgerRow {
	if sc == nil {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	add := func(o *capacityapi.QuantityObservation) {
		if o == nil {
			return
		}
		for r := range o.Resources {
			if !seen[r] && r != "pods" {
				seen[r] = true
				names = append(names, r)
			}
		}
	}
	add(sc.Allocatable)
	add(demand)
	if sc.Allocatable == nil {
		add(sc.ScheduledRequests)
	}
	val := func(o *capacityapi.QuantityObservation, r string) string {
		if o == nil {
			return ""
		}
		return o.Resources[r]
	}
	var rows []ledgerRow
	for _, r := range sortedResources(names) {
		if !schedulingResourceShown(r, val(sc.Allocatable, r), val(demand, r)) {
			continue
		}
		row := ledgerRow{Resource: r, Requested: val(sc.ScheduledRequests, r), Allocatable: val(sc.Allocatable, r),
			InFlight: val(sc.InFlightCapacity, r), Pending: val(demand, r)}
		if req, ok := quantityValue(row.Requested); ok {
			if alloc, ok := quantityValue(row.Allocatable); ok && alloc > 0 {
				p := req / alloc * 100
				row.Percent = &p
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// quantityCell: an absent observation is "not observed", a resource the
// observation lacks is a true zero only when the observation is exact.
func quantityCell(o *capacityapi.QuantityObservation, r, q string) string {
	if o == nil {
		return "Not observed"
	}
	if q == "" {
		if o.Certainty == capacityapi.CertaintyExact {
			return "0"
		}
		return glyph(o.Certainty) + " 0"
	}
	g := glyph(o.Certainty)
	if g == "=" {
		return formatQuantity(r, q)
	}
	return g + " " + formatQuantity(r, q)
}

func durationText(seconds *float64) string {
	if seconds == nil {
		return ""
	}
	return shortDuration(time.Duration(*seconds * float64(time.Second)))
}

func nsName(ns, name string) string {
	if ns == "" {
		return name
	}
	return ns + "/" + name
}

// schedulingResourceShown: CPU and memory always; any other resource only
// when the fleet offers some or pods are waiting for it, so a GPU the fleet
// lacks still shows ("0 of 0 · 2 pending") and empty hugepages do not.
func schedulingResourceShown(r, allocatable, pending string) bool {
	if r == "cpu" || r == "memory" {
		return true
	}
	if v, ok := quantityValue(pending); ok && v > 0 {
		return true
	}
	if r == "ephemeral-storage" || strings.HasPrefix(r, "hugepages-") {
		return false
	}
	v, ok := quantityValue(allocatable)
	return ok && v > 0
}
