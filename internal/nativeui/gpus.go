package nativeui

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/gpus"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/accelerators"
)

const pageGPUs = "page:gpus"

// The GPUs workspace's wire shapes (internal/server/gpus_workspace.go), kept
// here because the window does not link the server package.
type gpuPromStatus struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
}

type gpuHolderUnit struct {
	Unit      accelerators.Unit `json:"unit"`
	UnitLabel string            `json:"unitLabel"`
	Quantity  int64             `json:"quantity"`
}

type gpuRef struct {
	Kind      string `json:"kind"`
	Group     string `json:"group,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

type gpuHolderRow struct {
	Ref          gpuRef          `json:"ref"`
	Pods         int             `json:"pods"`
	GPUs         int64           `json:"gpus"`
	Product      string          `json:"product,omitempty"`
	OtherUnits   []gpuHolderUnit `json:"otherUnits,omitempty"`
	RunningSince *time.Time      `json:"runningSince,omitempty"`
}

type gpuNamespaceHolderRow struct {
	Namespace    string          `json:"namespace"`
	Workloads    int             `json:"workloads"`
	Pods         int             `json:"pods"`
	GPUs         int64           `json:"gpus"`
	Product      string          `json:"product,omitempty"`
	OtherUnits   []gpuHolderUnit `json:"otherUnits,omitempty"`
	RunningSince *time.Time      `json:"runningSince,omitempty"`
}

type gpuHolders struct {
	ByWorkload                    []gpuHolderRow          `json:"byWorkload"`
	TotalWorkloads                int                     `json:"totalWorkloads"`
	ByNamespace                   []gpuNamespaceHolderRow `json:"byNamespace"`
	TotalNamespaces               int                     `json:"totalNamespaces"`
	LowerBound                    bool                    `json:"lowerBound"`
	WorkloadMixedUnitFallback     bool                    `json:"workloadMixedUnitFallback,omitempty"`
	NamespaceMixedUnitFallback    bool                    `json:"namespaceMixedUnitFallback,omitempty"`
	OmittedNonExclusiveWorkloads  int                     `json:"omittedNonExclusiveWorkloads,omitempty"`
	OmittedNonExclusiveNamespaces int                     `json:"omittedNonExclusiveNamespaces,omitempty"`
}

type gpuScope struct {
	Total          int  `json:"total"`
	AttentionCount int  `json:"attentionCount"`
	LowerBound     bool `json:"lowerBound"`
}

type gpuWorkspace struct {
	Discovered               bool                                `json:"discovered"`
	DiscoverySources         []gpus.DiscoverySource              `json:"discoverySources"`
	ForcedNamespace          string                              `json:"forcedNamespace,omitempty"`
	Coverage                 map[string]integration.KindCoverage `json:"coverage"`
	PhysicalInventory        gpus.PhysicalGPUInventory           `json:"physicalInventory"`
	Classes                  []gpus.AcceleratorClass             `json:"classes"`
	Attention                []gpus.AttentionItem                `json:"attention"`
	AttentionTotal           int                                 `json:"attentionTotal"`
	AttentionLowerBound      bool                                `json:"attentionLowerBound"`
	DeviceAttentionCount     int                                 `json:"deviceAttentionCount"`
	WorkloadAttentionCount   int                                 `json:"workloadAttentionCount"`
	Waiting                  gpus.WaitingSummary                 `json:"waiting"`
	Prometheus               *gpuPromStatus                      `json:"prometheus,omitempty"`
	Stack                    *[]gpus.StackComponent              `json:"stack,omitempty"`
	WorkloadsInScope         *gpuScope                           `json:"workloadsInScope,omitempty"`
	Holders                  *gpuHolders                         `json:"holders,omitempty"`
	NodeReadOnly             bool                                `json:"nodeReadOnly,omitempty"`
	CapacityDemandAccessible bool                                `json:"capacityDemandAccessible"`
	UnresolvedDemand         bool                                `json:"unresolvedDemand,omitempty"`
}

type gpuDevices struct {
	Discovered       bool                                `json:"discovered"`
	Items            []gpus.DeviceRow                    `json:"items"`
	Total            int                                 `json:"total"`
	Offset           int                                 `json:"offset"`
	HasMore          bool                                `json:"hasMore"`
	Classes          []gpus.AcceleratorClass             `json:"classes"`
	Coverage         map[string]integration.KindCoverage `json:"coverage"`
	UnresolvedDemand bool                                `json:"unresolvedDemand,omitempty"`
	NodeReadOnly     bool                                `json:"nodeReadOnly,omitempty"`
	SliceReadOnly    bool                                `json:"sliceReadOnly,omitempty"`
}

type gpuWorkloadRequest struct {
	ID        string `json:"id"`
	Product   string `json:"product,omitempty"`
	UnitLabel string `json:"unitLabel"`
	Quantity  int64  `json:"quantity"`
}

type gpuWorkloadRow struct {
	ID               string               `json:"id"`
	Ref              gpuRef               `json:"ref"`
	PodCount         int                  `json:"podCount"`
	RunningPods      int                  `json:"runningPods"`
	PendingPods      int                  `json:"pendingPods"`
	UnknownPods      int                  `json:"unknownPods"`
	Status           string               `json:"status"`
	Requests         []gpuWorkloadRequest `json:"requests"`
	Nodes            []string             `json:"nodes"`
	NodeCount        int                  `json:"nodeCount"`
	Issues           []gpus.AttentionItem `json:"issues"`
	UID              string               `json:"uid,omitempty"`
	KueueWorkload    string               `json:"kueueWorkload,omitempty"`
	KueueWorkloadUID string               `json:"kueueWorkloadUid,omitempty"`
}

type gpuWorkloads struct {
	Discovered       bool                                `json:"discovered"`
	Items            []gpuWorkloadRow                    `json:"items"`
	Total            int                                 `json:"total"`
	VisibleTotal     int                                 `json:"visibleTotal"`
	Offset           int                                 `json:"offset"`
	HasMore          bool                                `json:"hasMore"`
	Classes          []gpus.AcceleratorClass             `json:"classes"`
	UnresolvedDemand bool                                `json:"unresolvedDemand,omitempty"`
	Coverage         map[string]integration.KindCoverage `json:"coverage"`
}

const gpuPageSize = 50

func (c *Client) GPUDiscovered(ctx context.Context) (bool, error) {
	var out struct {
		Discovered bool `json:"discovered"`
	}
	err := c.do(ctx, http.MethodGet, "/gpus/workspace", url.Values{"view": {"sidebar"}}, &out)
	return out.Discovered, err
}

func (c *Client) GPUWorkspace(ctx context.Context, namespaces []string) (gpuWorkspace, error) {
	var out gpuWorkspace
	err := c.do(ctx, http.MethodGet, "/gpus/workspace", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) GPUDevices(ctx context.Context, class, q string, offset int) (gpuDevices, error) {
	var out gpuDevices
	err := c.do(ctx, http.MethodGet, "/gpus/devices", gpuListQuery(nil, class, q, offset), &out)
	return out, err
}

func (c *Client) GPUWorkloads(ctx context.Context, namespaces []string, class, q string, offset int) (gpuWorkloads, error) {
	var out gpuWorkloads
	err := c.do(ctx, http.MethodGet, "/gpus/workloads", gpuListQuery(namespaces, class, q, offset), &out)
	return out, err
}

func gpuListQuery(namespaces []string, class, q string, offset int) url.Values {
	v := nsQuery(namespaces)
	if v == nil {
		v = url.Values{}
	}
	if class != "" {
		v.Set("class", class)
	}
	if q != "" {
		v.Set("q", q)
	}
	v.Set("limit", strconv.Itoa(gpuPageSize))
	v.Set("offset", strconv.Itoa(offset))
	return v
}

// gpusView is the GPUs workspace: Overview, Devices and Workloads each read
// their own endpoint, so a tab never waits on another's fleet-wide work.
type gpusView struct {
	tab int

	ws        *gpuWorkspace
	wsErr     error
	wsLoading bool
	wsGen     int
	wsAt      time.Time

	dev        *gpuDevices
	devErr     error
	devLoading bool
	devGen     int
	devAt      time.Time
	devClass   string
	devSearch  string
	devOffset  int
	devLoaded  string // the filter the shown page answers

	wl         *gpuWorkloads
	wlErr      error
	wlLoading  bool
	wlGen      int
	wlAt       time.Time
	wlClass    string
	wlSearch   string
	wlNS       string // a namespace chosen from the Overview, over the picker
	wlScopeAll bool   // all readable namespaces, leaving the picker alone
	wlOffset   int
	wlLoaded   string

	holderView        string
	classesExpanded   bool
	attentionExpanded bool
	rowMenu           map[string]bool
	rowTargets        map[string]*gpuRowTarget
	actionErr         string

	hami *hamiClusterState
}

func newGPUsView() *gpusView {
	return &gpusView{holderView: "workload", rowMenu: map[string]bool{}}
}

// loadGPUDiscovery decides whether the rail shows GPUs, as the web sidebar
// does from the same summary.
func (a *App) loadGPUDiscovery() {
	go func() {
		ok, err := a.client.GPUDiscovered(context.Background())
		if err != nil && !IsUnavailable(err) {
			log.Printf("[nativeui] Failed to read GPU discovery: %v", err)
		}
		a.post(func() {
			if err == nil {
				a.gpuDiscovered = ok
			}
		})
	}()
}

func (a *App) loadGPUs() {
	switch a.gpu.tab {
	case 1:
		a.loadGPUDevices()
	case 2:
		a.loadGPUWorkloads()
	default:
		a.loadGPUWorkspace()
	}
}

func (a *App) loadGPUWorkspace() {
	v := a.gpu
	v.wsGen++
	gen, nss := v.wsGen, a.selectedNamespaces()
	v.wsLoading = true
	go func() {
		d, err := a.client.GPUWorkspace(context.Background(), nss)
		a.post(func() {
			if gen != v.wsGen {
				return
			}
			v.wsLoading = false
			if err != nil {
				v.wsErr = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			v.ws, v.wsErr, v.wsAt = &d, nil, time.Now()
			a.gpuDiscovered = d.Discovered
		})
	}()
}

func (v *gpusView) devKey() string {
	return v.devClass + "\x00" + v.devSearch + "\x00" + strconv.Itoa(v.devOffset)
}

func (a *App) loadGPUDevices() {
	v := a.gpu
	v.devGen++
	gen, key := v.devGen, v.devKey()
	class, q, offset := v.devClass, strings.TrimSpace(v.devSearch), v.devOffset
	v.devLoading = true
	go func() {
		d, err := a.client.GPUDevices(context.Background(), class, q, offset)
		a.post(func() {
			if gen != v.devGen {
				return
			}
			v.devLoading = false
			if err != nil {
				v.devErr = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			v.dev, v.devErr, v.devAt, v.devLoaded = &d, nil, time.Now(), key
		})
	}()
}

// wlNamespaces is the namespaces the Workloads list reads: one chosen from
// the Overview, all of them, or the picker's.
func (a *App) wlNamespaces() []string {
	v := a.gpu
	switch {
	case v.wlNS != "":
		return []string{v.wlNS}
	case v.wlScopeAll:
		return nil
	}
	return a.selectedNamespaces()
}

func (a *App) wlKey() string {
	v := a.gpu
	return strings.Join(a.wlNamespaces(), ",") + "\x00" + v.wlClass + "\x00" + v.wlSearch + "\x00" + strconv.Itoa(v.wlOffset)
}

func (a *App) loadGPUWorkloads() {
	v := a.gpu
	v.wlGen++
	gen, key, nss := v.wlGen, a.wlKey(), a.wlNamespaces()
	class, q, offset := v.wlClass, strings.TrimSpace(v.wlSearch), v.wlOffset
	v.wlLoading = true
	go func() {
		d, err := a.client.GPUWorkloads(context.Background(), nss, class, q, offset)
		a.post(func() {
			if gen != v.wlGen {
				return
			}
			v.wlLoading = false
			if err != nil {
				v.wlErr = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			v.wl, v.wlErr, v.wlAt, v.wlLoaded = &d, nil, time.Now(), key
		})
	}()
}

// gpuShowTab opens one of the workspace's tabs, as its links in the web UI do.
func (a *App) gpuShowTab(tab int) {
	a.gpu.tab = tab
	a.gpu.rowMenu, a.gpu.rowTargets = map[string]bool{}, nil
	a.loadGPUs()
}

func (a *App) gpuOpenDevices(class string) {
	v := a.gpu
	v.devClass, v.devSearch, v.devOffset = class, "", 0
	a.gpuShowTab(1)
}

func (a *App) gpuOpenWorkloads(class, ns string, scopeAll bool) {
	v := a.gpu
	v.wlClass, v.wlNS, v.wlScopeAll, v.wlSearch, v.wlOffset = class, ns, scopeAll && ns == "", "", 0
	a.gpuShowTab(2)
}

// gpuOpenClass follows a class row where its units can be seen: DRA classes
// and multi-node classes on Devices, a single-node class on its Node, and a
// class seen only in pending Pods on Workloads.
func (a *App) gpuOpenClass(ws *gpuWorkspace, row gpus.AcceleratorClass) {
	nodesUnreadable := coverageUnreadable(ws.Coverage["nodes"])
	if row.Sharing == accelerators.SharingDRA {
		a.gpuOpenDevices(row.ID)
		return
	}
	if row.Nodes.Value != nil && *row.Nodes.Value == 1 && row.SingleNodeName != "" && !nodesUnreadable {
		a.openRef("Node", "", "", row.SingleNodeName)
		return
	}
	if nodesUnreadable && (row.Nodes.Value == nil || *row.Nodes.Value == 0) {
		a.gpuOpenWorkloads(row.ID, "", len(a.selectedNamespaces()) > 0)
		return
	}
	a.gpuOpenDevices(row.ID)
}

// gpuOpenIssue opens the Issues page on the row's issue when it is listed
// there; a folded or redacted row opens the queue.
func (a *App) gpuOpenIssue(item *gpus.AttentionItem) {
	if item != nil && item.ID != "" && !strings.HasPrefix(item.ID, "redacted:") {
		a.issues.focusID = item.ID
	}
	a.setKind(pageIssues)
}

// coverageUnreadable is a kind read neither fully nor in part.
func coverageUnreadable(cov integration.KindCoverage) bool {
	return cov.State != "" && cov.State != integration.KindCoverageFull && cov.State != integration.KindCoveragePartial
}

// coverageIncomplete is the web UI's INCOMPLETE_COVERAGE_STATES.
func coverageIncomplete(state string) bool {
	switch state {
	case integration.KindCoveragePartial, integration.KindCoverageDenied, integration.KindCoverageSyncing,
		integration.KindCoverageError, integration.KindCoverageUncached:
		return true
	}
	return false
}

// coverageLabel says how much of a kind was read, in a few words
// (web/src/components/workspace/coverage.ts).
func coverageLabel(cov *integration.KindCoverage) string {
	if cov == nil {
		return "not read by this Radar"
	}
	var named []string
	if len(cov.DeniedNamespaces) > 0 {
		named = append(named, "no access in "+strings.Join(cov.DeniedNamespaces, ", "))
	}
	if len(cov.UncachedNamespaces) > 0 {
		named = append(named, "not cached by Radar in "+strings.Join(cov.UncachedNamespaces, ", "))
	}
	if len(named) > 0 {
		return strings.Join(named, "; ")
	}
	switch cov.State {
	case integration.KindCoverageDenied:
		return "no access"
	case integration.KindCoveragePartial:
		return "not read in some namespaces"
	case integration.KindCoverageUncached:
		return "not cached by Radar"
	case integration.KindCoverageSyncing:
		return "still loading"
	case integration.KindCoverageError:
		return "could not be read"
	case "":
		return "unknown"
	}
	return cov.State
}

func covOf(m map[string]integration.KindCoverage, key string) *integration.KindCoverage {
	if c, ok := m[key]; ok {
		return &c
	}
	return nil
}

func covState(m map[string]integration.KindCoverage, key string) string {
	return m[key].State
}

// gpuUndiscovered is the web UI's GPUUndiscoveredState: why no GPUs show.
func gpuUndiscovered(cov map[string]integration.KindCoverage, unresolved bool) (title, detail string) {
	syncing, incomplete := false, false
	for _, k := range []string{"nodes", "pods", "resourceSlices", "resourceClaims", "kueueWorkloads"} {
		s := cov[k].State
		syncing = syncing || s == integration.KindCoverageSyncing
		incomplete = incomplete || coverageIncomplete(s)
	}
	switch {
	case syncing:
		return "Loading GPU inventory", "Cluster GPU caches are still syncing. GPU classes will appear automatically once inventory is ready."
	case incomplete:
		return "Could not verify GPU inventory", "No GPUs were found in what Radar can read, but visibility into one or more GPU sources (Nodes, Pods, DRA, or Kueue) is limited with your current permissions or scope."
	case unresolved:
		return "Could not verify GPU inventory", "No confirmed GPU nodes or allocations were found yet, but active Pods or waiting Kueue Workloads reference unresolved DRA claims or DeviceClasses whose device type is pending classification."
	}
	return "No GPUs detected", "Radar shows the GPUs view when a cluster has GPU nodes, active GPU Pods, active Kueue GPU Workloads, or populated GPU DRA devices/claims visible to you."
}

var gpuDiscoveryLabels = map[gpus.DiscoverySource]string{
	gpus.DiscoveryNodes:          "GPU Nodes",
	gpus.DiscoveryPods:           "GPU Pods",
	gpus.DiscoveryKueueWorkloads: "Kueue GPU Workloads",
	gpus.DiscoveryResourceSlices: "DRA ResourceSlices",
	gpus.DiscoveryResourceClaims: "DRA ResourceClaims",
}

// factValue is a count's value, or false when it is unknown.
func factValue(f accelerators.CountFact) (int64, bool) {
	if f.Certainty == accelerators.CertaintyUnknown || f.Value == nil {
		return 0, false
	}
	return *f.Value, true
}

func boundPrefix(f accelerators.CountFact) string {
	return cond(f.Certainty != accelerators.CertaintyExact, "≥", "")
}

// num formats a count with thousands separators, as toLocaleString does.
func gpuNum(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return cond(neg, "-"+s, s)
}

// gpuSummary totals the classes the headline counts: confirmed exclusive
// whole GPUs, or unconfirmed-sharing */gpu units of one resource key, never
// a mix (GPUAllocationCard's summarizePrimaryGPUs).
type gpuSummary struct {
	allocatable            *int64
	allocLowerBound        bool
	requested              *int64
	reqLowerBound          bool
	unallocated            *int64
	unavailableUnallocated int64
	excessRequested        int64
	excessLowerBound       bool
	allExclusive           bool
}

func gpuPrimaryClasses(classes []gpus.AcceleratorClass) (primary, own []gpus.AcceleratorClass) {
	var gpuClasses, others, exclusive, unconfirmed []gpus.AcceleratorClass
	keys := map[string]bool{}
	for _, c := range classes {
		switch c.Family {
		case accelerators.FamilyGPU:
			gpuClasses = append(gpuClasses, c)
			if c.Unit == accelerators.UnitGPU && c.Sharing == accelerators.SharingExclusive {
				exclusive = append(exclusive, c)
			}
			if c.Unit == accelerators.UnitGPU && c.Sharing == accelerators.SharingUnknown {
				unconfirmed = append(unconfirmed, c)
				keys[c.ResourceKey] = true
			}
		case accelerators.FamilyAccelerator:
			others = append(others, c)
		}
	}
	switch {
	case len(exclusive) > 0:
		primary = exclusive
	case len(keys) == 1:
		primary = unconfirmed
	}
	ids := map[string]bool{}
	for _, c := range primary {
		ids[c.ID] = true
	}
	for _, c := range gpuClasses {
		if !ids[c.ID] {
			own = append(own, c)
		}
	}
	return primary, append(own, others...)
}

func summarizeGPUs(classes []gpus.AcceleratorClass) gpuSummary {
	var s gpuSummary
	if len(classes) == 0 {
		return s
	}
	var alloc, req, unalloc, unavail, excess int64
	allocKnown, reqKnown, unallocExact := true, true, true
	s.allExclusive = true
	for _, c := range classes {
		if c.Sharing != accelerators.SharingExclusive {
			s.allExclusive = false
		}
		if v, ok := factValue(c.Allocatable); ok {
			alloc += v
			s.allocLowerBound = s.allocLowerBound || c.Allocatable.Certainty != accelerators.CertaintyExact
		} else {
			allocKnown = false
		}
		if v, ok := factValue(c.Requested); ok {
			req += v
			s.reqLowerBound = s.reqLowerBound || c.Requested.Certainty != accelerators.CertaintyExact
		} else {
			reqKnown = false
		}
		if c.Unallocated.Certainty == accelerators.CertaintyExact && c.Unallocated.Value != nil {
			unalloc += *c.Unallocated.Value
			unavail += max(c.UnavailableUnallocated, 0)
		} else {
			unallocExact = false
		}
		if e := c.ExcessRequested; e != nil {
			if v, ok := factValue(*e); ok && v > 0 {
				excess += v
				s.excessLowerBound = s.excessLowerBound || e.Certainty != accelerators.CertaintyExact
			}
		}
	}
	if !unallocExact && excess > 0 {
		s.excessLowerBound = true
	}
	if allocKnown {
		s.allocatable = &alloc
	}
	if reqKnown {
		s.requested = &req
	}
	if unallocExact {
		s.unallocated = &unalloc
		s.unavailableUnallocated = unavail
	}
	s.excessRequested = excess
	return s
}

// gpuClassRow is one class row's numbers, derived as ClassAllocationRow does:
// occupancy comes from per-node unallocated counts, never from requests, so
// an over-requested faulted node cannot hide healthy headroom.
type gpuClassRow struct {
	alloc, req, unalloc      *int64
	occupied, unavailable    int64
	hasBar, knownZero        bool
	pct, unavailablePct      float64
	fragmentedMax            int64
	excess                   int64
	excessLowerBound         bool
	unitLabel, notAllocLabel string
	reqDisplay, allocDisplay string
	numerator                string
	verified                 bool
	nodesText                string
	title                    string
}

func gpuUnitLabel(c gpus.AcceleratorClass, n int64) string {
	if c.Unit == accelerators.UnitGPU && c.Sharing != accelerators.SharingExclusive {
		return cond(n == 1, "GPU unit", "GPU units")
	}
	return c.UnitLabel
}

func deriveClassRow(c gpus.AcceleratorClass, nodesDenied, podsIncomplete bool, podsCoverage string) gpuClassRow {
	var r gpuClassRow
	if v, ok := factValue(c.Allocatable); ok {
		r.alloc = &v
	}
	if v, ok := factValue(c.Requested); ok {
		r.req = &v
	}
	if v, ok := factValue(c.Unallocated); ok {
		r.unalloc = &v
	}
	occKnown := false
	if r.alloc != nil && r.unalloc != nil {
		occ := max(0, *r.alloc-*r.unalloc-c.UnavailableUnallocated)
		r.occupied = min(*r.alloc, occ)
		occKnown = true
		if *r.alloc > 0 && c.UnavailableUnallocated > 0 {
			r.unavailable = min(*r.alloc-r.occupied, max(0, c.UnavailableUnallocated))
		}
		if *r.alloc > 0 {
			r.pct = float64(r.occupied) / float64(*r.alloc)
			r.unavailablePct = float64(r.unavailable) / float64(*r.alloc)
		}
	}
	r.hasBar = r.alloc != nil && *r.alloc > 0 && occKnown
	if c.Unallocated.Certainty == accelerators.CertaintyExact && r.unalloc != nil && c.Nodes.Value != nil && *c.Nodes.Value > 1 &&
		c.MaxNodeUnallocated > 0 && c.MaxNodeUnallocated < *r.unalloc {
		r.fragmentedMax = c.MaxNodeUnallocated
	}
	r.knownZero = r.alloc != nil && *r.alloc == 0 && c.Allocatable.Certainty == accelerators.CertaintyExact
	if e := c.ExcessRequested; e != nil {
		if v, ok := factValue(*e); ok && v > 0 {
			r.excess = v
			r.excessLowerBound = e.Certainty != accelerators.CertaintyExact
		}
	}
	var allocN int64
	if r.alloc != nil {
		allocN = *r.alloc
	} else {
		allocN = 2
	}
	r.unitLabel = gpuUnitLabel(c, allocN)
	r.notAllocLabel = gpuUnitLabel(c, c.NotAllocatable)
	r.reqDisplay = "—"
	if r.req != nil {
		r.reqDisplay = boundPrefix(c.Requested) + gpuNum(*r.req)
	}
	r.allocDisplay = "—"
	if r.alloc != nil {
		r.allocDisplay = boundPrefix(c.Allocatable) + gpuNum(*r.alloc)
	}
	r.verified = r.hasBar || (r.knownZero && r.req != nil)
	switch {
	case r.excess > 0 && occKnown:
		r.numerator = gpuNum(r.occupied)
	case r.knownZero && r.req != nil:
		r.numerator = "0"
	default:
		r.numerator = r.reqDisplay
	}
	r.nodesText = "—"
	if v, ok := factValue(c.Nodes); ok {
		r.nodesText = boundPrefix(c.Nodes) + gpuNum(v) + " " + pluralWordN(int(v), "node", "nodes")
	}
	r.title = describeClassBar(c, r, nodesDenied, podsIncomplete, podsCoverage)
	return r
}

func describeClassBar(c gpus.AcceleratorClass, r gpuClassRow, nodesDenied, podsIncomplete bool, podsCoverage string) string {
	if c.Sharing == accelerators.SharingDRA {
		return "DRA supply counts advertised devices in published DRA ResourceSlices (claim eligibility depends on device taints and tolerations). DRA allocation is tracked via ResourceClaims rather than Pod extended resource requests."
	}
	if nodesDenied {
		return "Node supply is unknown because list nodes is denied."
	}
	if podsIncomplete {
		if r.excess > 0 {
			return fmt.Sprintf("Per-node occupancy unavailable (Pod requests coverage is %s); at least %s bound %s exceed their nodes' current allocatable.", podsCoverage, gpuNum(r.excess), r.unitLabel)
		}
		return fmt.Sprintf("Occupancy unavailable: Pod requests coverage is %s.", podsCoverage)
	}
	if r.knownZero {
		if r.excess > 0 {
			return fmt.Sprintf("0 allocatable %s; %s%s requested by bound Pods above current node allocatable.", r.unitLabel, cond(r.excessLowerBound, "at least ", ""), gpuNum(r.excess))
		}
		return fmt.Sprintf("0 allocatable %s.", r.unitLabel)
	}
	if !r.hasBar {
		return "Per-node occupancy unavailable with current cluster coverage."
	}
	var base string
	if r.unavailable > 0 {
		var free int64
		if r.unalloc != nil {
			free = *r.unalloc
		}
		base = fmt.Sprintf("%s occupied, %s on cordoned/NotReady nodes, %s free of %s allocatable %s", gpuNum(r.occupied), gpuNum(r.unavailable), gpuNum(free), r.allocDisplay, r.unitLabel)
	} else {
		base = fmt.Sprintf("%s occupied of %s allocatable %s", gpuNum(r.occupied), r.allocDisplay, r.unitLabel)
	}
	suffix := fmt.Sprintf(" (%s requested across bound Pods).", r.reqDisplay)
	if r.excess > 0 {
		suffix = fmt.Sprintf("; %s more requested beyond what their nodes currently advertise (%s requested total).", gpuNum(r.excess), r.reqDisplay)
	}
	if r.fragmentedMax > 0 {
		suffix += fmt.Sprintf(" Most free on any single node: %s.", gpuNum(r.fragmentedMax))
	}
	return base + suffix
}

// sharingBadge is the web UI's SharingBadge: its label and what it means.
func sharingBadge(mode accelerators.SharingMode, factor int, mig string) (label, tip string, structural bool) {
	switch mode {
	case accelerators.SharingExclusive:
		return "", "", false
	case accelerators.SharingMIG:
		return cond(mig != "", "MIG "+mig, "MIG"), "Hardware-isolated NVIDIA MIG partition; slices are counted in their own unit, never added to whole GPUs.", true
	case accelerators.SharingTimeSliced:
		return cond(factor > 1, fmt.Sprintf("Time-sliced %d×", factor), "Time-sliced"), "Time-sliced virtual shares over physical GPUs; shares are not dedicated physical cards.", false
	case accelerators.SharingMPS:
		return cond(factor > 1, fmt.Sprintf("MPS %d×", factor), "MPS"), "NVIDIA MPS shared slots over physical GPUs; shares are not dedicated physical cards.", false
	case accelerators.SharingHAMi:
		return "HAMi vGPU", "HAMi virtual GPU units; counted in vGPUs, not physical cards.", false
	case accelerators.SharingDRA:
		return "DRA", "Advertised through Kubernetes Dynamic Resource Allocation (ResourceSlice).", true
	}
	return "Sharing unknown", "Node labels do not confirm whether these GPUs are exclusive or shared (time-slicing / single-mode MIG).", false
}

var gpuProductTrim = regexp.MustCompile(`(?i)\s+(SXM\d|PCIe|NVL)\b`)

// compactProductName shortens "NVIDIA H100 80GB HBM3 SXM5" for the holder
// rows, as GPUHoldersCard does.
func compactProductName(product string) string {
	for _, v := range []string{"NVIDIA ", "AMD ", "Intel "} {
		if len(product) >= len(v) && strings.EqualFold(product[:len(v)], v) {
			product = product[len(v):]
			break
		}
	}
	product = gpuProductTrim.ReplaceAllString(product, "")
	return strings.Join(strings.Fields(product), " ")
}

func formatHolderCount(gpusN int64, product string, other []gpuHolderUnit) string {
	var parts []string
	for _, u := range other {
		parts = append(parts, gpuNum(u.Quantity)+" "+u.UnitLabel)
	}
	otherText := strings.Join(parts, " · ")
	if gpusN > 0 {
		base := gpuNum(gpusN) + " " + cond(gpusN == 1, "GPU", "GPUs")
		if short := compactProductName(product); short != "" {
			base = gpuNum(gpusN) + " × " + short
		}
		if otherText != "" {
			return base + " + " + otherText
		}
		return base
	}
	return cond(otherText != "", otherText, "0 GPUs")
}

// waitingFragmentationNote says when a waiting multi-GPU Pod fits nowhere
// although enough GPUs are free across nodes (GPUNeedsAttentionCard).
func waitingFragmentationNote(row gpus.AttentionItem, classes []gpus.AcceleratorClass) string {
	if row.Category != gpus.AttentionWorkload || row.WaitingSince == nil ||
		(row.Reason != "Unschedulable" && row.Reason != "PodUnschedulable") || len(row.RequestedByKey) != 1 {
		return ""
	}
	key := row.RequestedByKey[0].ResourceKey
	multi := row.AffectedCount > 1
	perPod := row.RequestedByKey[0].Quantity
	if multi {
		perPod = row.PerPodRequestedGPUs
	}
	if perPod <= 1 {
		return ""
	}
	var total, maxOne int64
	found := false
	for _, c := range classes {
		if c.ResourceKey != key {
			continue
		}
		found = true
		if c.Family != accelerators.FamilyGPU || c.Unit != accelerators.UnitGPU || c.Sharing != accelerators.SharingExclusive ||
			c.Unallocated.Certainty != accelerators.CertaintyExact || c.Unallocated.Value == nil {
			return ""
		}
		free := *c.Unallocated.Value
		total += free
		if free == 0 {
			continue
		}
		switch {
		case c.MaxNodeUnallocated > 0:
			maxOne = max(maxOne, c.MaxNodeUnallocated)
		case c.Nodes.Certainty == accelerators.CertaintyExact && c.Nodes.Value != nil && *c.Nodes.Value == 1:
			maxOne = max(maxOne, free)
		default:
			return ""
		}
	}
	if !found || total < perPod || maxOne <= 0 || maxOne >= perPod {
		return ""
	}
	phrase := "Pod requests " + gpuNum(perPod)
	if multi {
		phrase = "each Pod requests " + gpuNum(perPod)
	}
	return fmt.Sprintf("%s free across nodes, max %s on one schedulable node (%s)", gpuNum(total), gpuNum(maxOne), phrase)
}

func pageRangeText(offset, count, total int) string {
	if count == 0 {
		return fmt.Sprintf("No rows on this page · %d in total", total)
	}
	return fmt.Sprintf("Showing %d–%d of %d", offset+1, offset+count, total)
}

func formatDeviceGroupCount(rows []gpus.DeviceRow) string {
	nodes := map[string]bool{}
	pools := 0
	for _, r := range rows {
		if r.NodeName != "" {
			nodes[r.NodeName] = true
		} else if r.PoolName != "" {
			pools++
		}
	}
	var parts []string
	if len(nodes) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", len(nodes), pluralWordN(len(nodes), "node", "nodes")))
	}
	if pools > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", pools, pluralWordN(pools, "pool", "pools")))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d %s", len(rows), pluralWordN(len(rows), "entry", "entries"))
	}
	return strings.Join(parts, " · ")
}

// deviceStatus is the web UI's DeviceHealthDot: its tone and label.
func deviceStatus(r gpus.DeviceRow) (Tone, string) {
	hasIssues := len(r.Issues) > 0 || r.TaintedCount > 0
	if r.NodeName == "" && r.PoolName != "" {
		switch {
		case hasIssues:
			return ToneDegraded, "Attention"
		case r.PoolDuplicate:
			return ToneDegraded, "Duplicate device names"
		case r.PoolIncomplete:
			return ToneDegraded, "Publishing"
		}
		return ToneNeutral, "DRA pool"
	}
	switch {
	case !r.NodeAccessible:
		return ToneNeutral, "Node unreadable"
	case r.NodeReady != nil && !*r.NodeReady:
		return ToneUnhealthy, "NotReady"
	case hasIssues:
		return ToneDegraded, "Attention"
	case r.Unschedulable != nil && *r.Unschedulable:
		return ToneDegraded, "Cordoned"
	case r.NodeReady != nil && *r.NodeReady:
		return ToneHealthy, "Ready"
	}
	return ToneNeutral, "Unknown"
}
