package nativeui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// The Overview's rules (web/src/components/capacity/CapacityOverview.tsx and
// ClusterSchedulingCard.tsx), kept apart from drawing so they can be tested.

type capExplainCard struct{ term, body string }

var capExplainCards = []capExplainCard{
	{"Capacity managers", `The controllers that add and remove nodes — Karpenter, the GKE or AKS cluster autoscaler, or the standalone Cluster Autoscaler. Detection is coverage-gated: whenever the autoscaler status cannot be read — permissions, watch scope, or an unparseable payload — Radar says detection is unavailable rather than reporting none. "None detected" means the status ConfigMap was looked for in kube-system and is not there.`},
	{"Node groups", "Logical groups an operator recognizes — a Karpenter NodePool, a GKE node pool, an EKS managed node group, an AKS agent pool. Identity comes from node labels or CRD evidence, never from parsing provider group names. Nodes with no group identity are counted apart — never called static."},
	{"Cluster scheduling capacity", "Scheduled requests against node allocatable across every observed node, not just Karpenter's. Requests are what the scheduler consumes, never live usage, and the bar never takes a health color. In-flight capacity stays Karpenter-only — no other manager reports claims before they register."},
	{"Configured limit", "A ceiling declared on the NodePool. Says nothing about what exists right now. A missing limit is not unlimited capacity — provider quota still applies."},
	{"Provisioned / allocatable", "Capacity of nodes that exist. Allocatable is what the kubelet offers to the scheduler after reservations."},
	{"Scheduled requests", "What the scheduler has placed. This is what consumes scheduling capacity — not live usage."},
	{"Negative-priority requests", "The subset of scheduled requests coming from pods with a priority below zero — potential preemption victims. Default-priority workloads can reclaim their capacity, subject to preemption policy, placement, and disruption constraints. A measured priority fact, never added to scheduled requests: Radar does not claim these are an overprovisioning buffer."},
	{"Actual usage", "Point-in-time consumption from metrics. An efficiency signal. Never scheduler headroom."},
	{"Unallocated", "Allocatable minus requests, summed across nodes. Not bin-packed: it does not prove another pod can schedule."},
	{"In flight", "Capacity of NodeClaims Karpenter has requested that have not registered as nodes yet. Drawn beyond the allocatable edge — the scheduler cannot use it until registration."},
	{"Pending demand", "Requests of unscheduled pods. Shown as a count, never to scale — demand can exceed the whole fleet. Demand is what Karpenter still has to answer for, not usage."},
}

var capKueueExplainCard = capExplainCard{"Kueue admission demand", "Workloads waiting for Kueue admission remain suspended (Jobs, JobSets, etc.) or scheduling-gated (Pod-based integrations) until admitted, so they do not appear in Pending pods on Overview. Radar keeps declared demand (unreserved Workloads), reserved quota (Workloads awaiting checks or topology), and current Pending Pod requests (admitted Workloads) separate so nothing is double-counted. AdmissionCheck-rejected and deactivated Workloads are separated from actively waiting Workloads."}

const (
	capMinSizeExplanation      = "Every observed autoscaler group has its target at its published minimum. Lowering the pool's minimum is required for it to shrink below this size. Unattributed groups are separate; current registered nodes may still exceed the target."
	capScaleDownExplanation    = "Scale-down candidates are observations, not guaranteed removals. PodDisruptionBudgets, local storage, kube-system pods, or safe-to-evict annotations can block removal. Radar can't tell which nodes the autoscaler picked, but a node's drain plan shows what would block removing it."
	capNoCandidatesExplanation = "The autoscaler found no node it can remove. Usually every node is above its utilization threshold, or pods on emptier nodes can't move (PodDisruptionBudgets, local storage, kube-system pods, safe-to-evict annotations). A node's drain plan shows what would block it."
)

var capScaleDownStatusLabels = map[string]string{
	"NoCandidates":      "No scale-down candidates",
	"CandidatesPresent": "Scale-down candidates present",
	"InProgress":        "Scale-down in progress",
	"NoActivity":        "No scale-down activity",
}

// capNodeGroupsCertainty: a group with no nodes is only visible through its
// NodePool, so unreadable NodePools make the count a lower bound even when
// every node was observed.
func capNodeGroupsCertainty(cov capacityapi.CoverageBySource, state capacityapi.IntegrationState) (capacityapi.Certainty, string) {
	nodes := capCov(cov, capacityapi.CoverageNodes)
	fromNodes := capCoverageCertainty(nodes)
	np := capCov(cov, capacityapi.CoverageNodePools)
	hidden := state != capacityapi.IntegrationNotDetected && np != nil && !capCovObserved(np)
	if fromNodes == capacityapi.CertaintyUnknown || !hidden {
		return fromNodes, capCoverageMessage(nodes, "Node groups")
	}
	return capacityapi.CertaintyLowerBound, capCoverageMessage(np, "NodePool inventory") + " — NodePool groups holding no nodes are invisible, so this count is a lower bound."
}

// capAutoscalerDetectionFailure is why the autoscaler status could not be
// read, "" when it was observed — including the one reading that may say
// "None detected".
func capAutoscalerDetectionFailure(cov *capacityapi.SourceCoverage) string {
	if cov == nil {
		return ""
	}
	if cov.Status == capacityapi.CoverageDenied {
		return "Autoscaler status is hidden by permissions, so managers could not be detected."
	}
	if cov.Status != capacityapi.CoverageUnavailable && cov.Status != capacityapi.CoverageError {
		return ""
	}
	switch cov.ReasonCode {
	case "autoscaler_status_not_published":
		return ""
	case "autoscaler_status_cache_scope":
		return "The autoscaler status ConfigMap is outside the namespaces Radar watches."
	case "autoscaler_status_cache_unavailable":
		return "The autoscaler status ConfigMap could not be read."
	case "autoscaler_status_read_failed":
		return "Reading the autoscaler status ConfigMap failed."
	case "autoscaler_status_parse_failed":
		return "The autoscaler status ConfigMap could not be parsed."
	}
	return orDefault(cov.Reason, "The autoscaler status could not be observed.")
}

// capAutoscalerNotPublished scopes "None detected" to the one namespace the
// status ConfigMap can live in.
func capAutoscalerNotPublished(cov *capacityapi.SourceCoverage) string {
	if cov == nil || cov.ReasonCode != "autoscaler_status_not_published" {
		return ""
	}
	ns := "kube-system"
	if len(cov.Namespaces) > 0 {
		ns = strings.Join(cov.Namespaces, ", ")
	}
	return "No cluster-autoscaler-status ConfigMap in " + ns + "."
}

// capManagerLabel is the web UI's capacityManagerLabel.
func capManagerLabel(m capacityapi.CapacityManager) string {
	switch m {
	case "karpenter":
		return "Karpenter"
	case "gke_autoscaler":
		return "GKE autoscaler"
	case "cluster_autoscaler":
		return "Cluster Autoscaler"
	case "aks_autoscaler":
		return "AKS autoscaler"
	}
	return string(m)
}

var capGroupPlatforms = map[string]string{
	"karpenter": "Karpenter NodePool", "gke": "GKE node pool", "eks": "EKS managed node group", "aks": "AKS agent pool",
	"kops": "kOps instance group", "doks": "DOKS node pool", "ack": "ACK node pool", "lke": "LKE node pool", "scaleway": "Scaleway pool",
}

func capGroupPlatformLabel(p string) string {
	if l, ok := capGroupPlatforms[p]; ok {
		return l
	}
	return humanizeCode(p)
}

func capManagerRank(s capacityapi.ManagerRollupStatus) int {
	switch s {
	case capacityapi.ManagerDegraded:
		return 0
	case capacityapi.ManagerHealthy:
		return 2
	}
	return 1
}

// capWorstManager is "" with no managers.
func capWorstManager(ms []capacityapi.ManagerSummary) capacityapi.ManagerRollupStatus {
	if len(ms) == 0 {
		return ""
	}
	worst := ms[0].Status
	for _, m := range ms[1:] {
		if capManagerRank(m.Status) < capManagerRank(worst) {
			worst = m.Status
		}
	}
	return worst
}

// capPoolReadiness is the web UI's poolReadinessDetail.
func capPoolReadiness(pools []capacityapi.PoolSummary, truncated bool) string {
	var ready, notReady, unknown int
	for _, p := range pools {
		switch {
		case p.Ready == nil:
			unknown++
		case *p.Ready:
			ready++
		default:
			notReady++
		}
	}
	var parts []string
	if ready > 0 {
		parts = append(parts, fmt.Sprintf("%d ready", ready))
	}
	if notReady > 0 {
		parts = append(parts, fmt.Sprintf("%d unready", notReady))
	}
	if unknown > 0 {
		parts = append(parts, fmt.Sprintf("%d unknown", unknown))
	}
	if len(parts) == 0 {
		return cond(len(pools) == 0, "No pools visible", "Readiness unknown")
	}
	if truncated {
		return strings.Join(parts, " · ") + " (first page)"
	}
	return strings.Join(parts, " · ")
}

func capNodeGroupsSubline(d capacityapi.OverviewResponse) string {
	s := d.Summary
	if s.PoolCount != nil && *s.PoolCount > 0 {
		return fmt.Sprintf("%d Karpenter · %s", *s.PoolCount, capPoolReadiness(d.Pools, d.PoolsTruncated))
	}
	if len(d.Groups) == 0 {
		nodes := capCov(d.Coverage, capacityapi.CoverageNodes)
		switch {
		case !capCovObserved(nodes):
			return capCoverageMessage(nodes, "Node inventory")
		case d.State == capacityapi.IntegrationNotDetected:
			return "Karpenter not detected"
		case s.PoolCount == nil:
			return capCoverageMessage(capCov(d.Coverage, capacityapi.CoverageNodePools), "NodePool inventory")
		}
		return "none identified"
	}
	switch len(s.Managers) {
	case 0:
		return "logical groups across managers"
	case 1:
		return fmt.Sprintf("%d %s", s.Managers[0].GroupCount, capManagerLabel(s.Managers[0].Manager))
	}
	return fmt.Sprintf("across %d managers", len(s.Managers))
}

func capNodesSubline(s capacityapi.OverviewSummary, cov capacityapi.CoverageBySource) string {
	nodes := capCov(cov, capacityapi.CoverageNodes)
	if s.NodeCount == nil {
		return capCoverageMessage(nodes, "Node inventory")
	}
	var parts []string
	if s.PoolCount != nil && *s.PoolCount > 0 {
		parts = append(parts, fmt.Sprintf("%d in Karpenter pools", *s.NodeCount-capIntOr(s.UnpooledNodeCount)))
	}
	if n := capIntOr(s.UnattributedNodeCount); n > 0 {
		parts = append(parts, fmt.Sprintf("%d unattributed", n))
	}
	if len(parts) == 0 {
		return capCoverageMessage(nodes, "Node inventory")
	}
	return strings.Join(parts, " · ")
}

func capIntOr(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// capIntText is a count or "—" when it was not reported.
func capIntText(n *int) string {
	if n == nil {
		return "—"
	}
	return strconv.Itoa(*n)
}

// capClaimStages is the web UI's claimStagesDetail: nonzero stages in
// lifecycle order; "" when there is no rollup, so the tile falls back to its
// coverage message.
func capClaimStages(st *capacityapi.ClaimLifecycleSummary, orphaned *int) string {
	if st == nil {
		return ""
	}
	var parts []string
	for _, s := range []struct {
		n     int
		label string
	}{{st.Ready, "ready"}, {st.Initialized, "initialized"}, {st.Registered, "registered"}, {st.Launched, "launched"},
		{st.Pending, "pending"}, {st.Failed, "failed"}, {st.Terminating, "terminating"}} {
		if s.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", s.n, s.label))
		}
	}
	if o := capIntOr(orphaned); o > 0 {
		parts = append(parts, fmt.Sprintf("+%d orphaned", o))
	}
	if len(parts) == 0 {
		return cond(st.Total == 0, "none yet", "")
	}
	return strings.Join(parts, " · ")
}

// capSignal is one row of Operational signals.
type capSignal struct {
	key, severity, title, detail string
	subjects                     []string
	// Where its link goes: Demand in a state, Activity for a pool ("" for
	// all), or a pool's page.
	actionLabel string
	demand      capacityapi.DemandState
	activity    *string
	pool        string
}

func capActionSeverity(s string) string {
	switch s {
	case "critical", "error":
		return "error"
	case "warning", "alert":
		return "warning"
	case "info":
		return "info"
	}
	return "neutral"
}

func capSignalSeverityLabel(s string) string {
	switch s {
	case "error":
		return "Alert"
	case "warning":
		return "Warn"
	case "info":
		return "Info"
	}
	return "Note"
}

func capSeverityRank(s string) int {
	switch s {
	case "error":
		return 0
	case "warning":
		return 1
	case "info":
		return 2
	}
	return 3
}

// capActionReasons is the web UI's formatActionReasons.
func capActionReasons(rs []capacityapi.ActionReasonCount, max int) string {
	if len(rs) == 0 {
		return ""
	}
	shown := rs
	if max > 0 && len(rs) > max {
		shown = rs[:max]
	}
	var parts []string
	for _, r := range shown {
		if r.Count > 1 {
			parts = append(parts, fmt.Sprintf("%s ×%d", r.Reason, r.Count))
		} else {
			parts = append(parts, r.Reason)
		}
	}
	if len(rs) > len(shown) {
		parts = append(parts, fmt.Sprintf("+%d more", len(rs)-len(shown)))
	}
	return strings.Join(parts, " · ")
}

// capBuildSignals is the web UI's buildSignals.
func capBuildSignals(s capacityapi.OverviewSummary) []capSignal {
	var out []capSignal
	for _, act := range s.Actions {
		sig := capSignal{key: "action:" + act.Code, severity: capActionSeverity(act.HighestSeverity), title: humanizeCode(act.Code)}
		switch act.Code {
		case "pending_demand_blocked":
			sig.demand = capacityapi.DemandBlocked
		case "pending_demand_resource_pressure":
			sig.demand = capacityapi.DemandAwaitingCapacity
		case "pending_demand_unclassified":
			sig.demand = capacityapi.DemandUnknown
		}
		for i, p := range act.Pools {
			if i == 3 {
				break
			}
			sig.subjects = append(sig.subjects, p.Ref.Name)
		}
		var detail []string
		reasons := capActionReasons(act.Reasons, 2)
		if reasons != "" {
			detail = append(detail, reasons)
		}
		if rest := len(act.Pools) - len(sig.subjects); rest > 0 {
			detail = append(detail, fmt.Sprintf("+%d%s more", rest, cond(act.Truncated, "+", "")))
		}
		if reasons == "" && act.Count > 0 {
			detail = append(detail, fmt.Sprintf("%d %s", act.Count, cond(act.Count == 1, "occurrence", "occurrences")))
		}
		sig.detail = strings.Join(detail, " · ")
		if sig.detail == "" && len(sig.subjects) == 0 {
			sig.detail = "Reported by the Capacity API for this cluster."
		}
		switch {
		case sig.demand != "":
			sig.actionLabel = "View demand"
		case act.Code == "pool_launches_failing":
			sig.actionLabel = "View activity"
			pool := ""
			if len(act.Pools) == 1 {
				pool = act.Pools[0].Ref.Name
			}
			sig.activity = &pool
		case len(act.Pools) > 0:
			sig.actionLabel, sig.pool = "Diagnose pool", act.Pools[0].Ref.Name
		}
		out = append(out, sig)
	}
	orphaned, unpooled := capIntOr(s.OrphanedClaimCount), capIntOr(s.UnpooledNodeCount)
	if orphaned > 0 || unpooled > 0 {
		var parts []string
		if orphaned > 0 {
			parts = append(parts, fmt.Sprintf("%d %s a deleted NodePool", orphaned, cond(orphaned == 1, "claim references", "claims reference")))
		}
		if unpooled > 0 {
			parts = append(parts, fmt.Sprintf("%d %s outside Karpenter pools", unpooled, cond(unpooled == 1, "node is", "nodes are")))
		}
		out = append(out, capSignal{key: "inventory:outside-pools", severity: "neutral", title: "Inventory outside live pools",
			detail: strings.Join(parts, "; ") + ". " + cond(len(parts) > 1, "Both may be intentional.", "This may be intentional.")})
	}
	sort.SliceStable(out, func(i, j int) bool { return capSeverityRank(out[i].severity) < capSeverityRank(out[j].severity) })
	return out
}

// capChildHealth is the worst of the autoscaler's own per-child health:
// backoff, then unhealthy, then healthy; ok false when no child reports any.
func capChildHealth(children []capacityapi.AutoscalerChildObservation) (label, tone, tip string, ok bool) {
	for _, ch := range children {
		if ch.Backoff != nil {
			tip = ch.ID
			if ch.Backoff.ErrorMessage != "" {
				tip += ": " + ch.Backoff.ErrorMessage
			}
			return "Backoff", "alert", tip, true
		}
	}
	for _, ch := range children {
		if ch.Health != "" && strings.ToLower(ch.Health) != "healthy" {
			return ch.Health, "alert", ch.ID, true
		}
	}
	for _, ch := range children {
		if ch.Health != "" {
			return "Healthy", "healthy", "", true
		}
	}
	return "", "", "", false
}

// capNoScaleDownCandidates: every child published zero candidates while some
// sit above their minimum, so nothing can be removed right now.
func capNoScaleDownCandidates(g capacityapi.CapacityGroupSummary) bool {
	if len(g.Children) == 0 || g.ChildrenMeta.Truncated {
		return false
	}
	for _, f := range g.Scaling {
		if f.Code == "at_min_size" {
			return false
		}
	}
	above := false
	for _, ch := range g.Children {
		if ch.MinSize == nil || ch.Target == nil || *ch.Target < *ch.MinSize || ch.ScaleDown == nil ||
			ch.ScaleDown.Status != "NoCandidates" || ch.ScaleDown.Candidates == nil || *ch.ScaleDown.Candidates != 0 {
			return false
		}
		if *ch.Target > *ch.MinSize {
			above = true
		}
	}
	return above
}

func capChildMinMax(ch capacityapi.AutoscalerChildObservation) string {
	if ch.MinSize == nil && ch.MaxSize == nil {
		return "—"
	}
	return capIntOrQ(ch.MinSize) + "–" + capIntOrQ(ch.MaxSize)
}

func capChildReadyTotal(ch capacityapi.AutoscalerChildObservation) string {
	if ch.ReadyNodes == nil && ch.TotalNodes == nil {
		return "—"
	}
	return capIntOrQ(ch.ReadyNodes) + "/" + capIntOrQ(ch.TotalNodes)
}

func capIntOrQ(n *int) string {
	if n == nil {
		return "?"
	}
	return strconv.Itoa(*n)
}

// capScaleDownWords are a child's scale-down lines: the headline, its
// certainty glyph's text, a second line ("" for none) with its glyph, and
// the line saying since when.
type capScaleDownWords struct {
	headline, headlineTip, headlineGlyphTip string
	headlineGlyph                           bool
	second, secondGlyphTip                  string
	secondCert                              capacityapi.Certainty
	since                                   string
}

func capScaleDown(sd *capacityapi.AutoscalerScaleDown, now time.Time) capScaleDownWords {
	candidates := "Candidates: not published"
	if sd.Candidates != nil {
		candidates = fmt.Sprintf("%d scale-down %s", *sd.Candidates, cond(*sd.Candidates == 1, "candidate", "candidates"))
	}
	status := "Status not published"
	if sd.Status != "" {
		status = orDefault(capScaleDownStatusLabels[sd.Status], sd.Status)
	}
	countIsStatus := sd.Status == "CandidatesPresent" && sd.Candidates != nil
	none := sd.Status == "NoCandidates" && sd.Candidates != nil && *sd.Candidates == 0
	explanation := cond(sd.Status == "NoCandidates", capNoCandidatesExplanation, capScaleDownExplanation)
	w := capScaleDownWords{headline: cond(countIsStatus, candidates, status), headlineTip: status + ". " + explanation}
	if countIsStatus || none {
		w.headlineGlyph = true
		w.headlineGlyphTip = fmt.Sprintf("Candidate count published by the autoscaler: %d.", *sd.Candidates)
	} else {
		w.second = candidates
		if sd.Candidates == nil {
			w.secondCert, w.secondGlyphTip = capacityapi.CertaintyUnknown, "Candidate count not published by the autoscaler."
		} else {
			w.secondCert, w.secondGlyphTip = capacityapi.CertaintyExact, "Candidate count published by the autoscaler."
		}
	}
	if sd.LastTransitionTime != nil {
		w.since = "Status since " + capTimestamp(*sd.LastTransitionTime) + " (for " + capFormatDuration(max(0, now.Sub(*sd.LastTransitionTime)), false) + ")"
	}
	return w
}

// --- Cluster scheduling capacity (ClusterSchedulingCard.tsx)

type capSchedRow struct {
	resource                                  string
	requested, allocatable, inFlight, pending *string
	certainty                                 capacityapi.Certainty
	// components are the observations the row draws from, for its glyph.
	components           []capSchedComponent
	requestedFraction    float64
	hasRequestedFraction bool
	inFlightFraction     float64
	hasInFlightFraction  bool
	negativePriority     *string
	negativeCertainty    capacityapi.Certainty
	negativeFraction     float64
	hasNegativeFraction  bool
}

type capSchedComponent struct {
	label     string
	certainty capacityapi.Certainty
}

// capQuantityNumber is the web UI's quantityToNumber: nil when the value is
// not a quantity, so an unparseable string is never read as zero.
func capQuantityNumber(raw *string) *float64 {
	if raw == nil {
		return nil
	}
	v, ok := capParseQuantity(*raw)
	if !ok {
		return nil
	}
	return &v
}

func capCertaintyBadness(c capacityapi.Certainty) int {
	switch c {
	case capacityapi.CertaintyExact:
		return 0
	case capacityapi.CertaintyLowerBound:
		return 1
	case capacityapi.CertaintyUpperBound:
		return 2
	}
	return 3
}

// capSchedulingRows is the web UI's deriveSchedulingRows: one row per
// resource any side reports (CPU and memory always), pods left out, rows
// with no signal dropped.
func capSchedulingRows(s *capacityapi.SchedulingCapacity, pending *capacityapi.QuantityObservation) []capSchedRow {
	var req, alloc, inflight, neg *capacityapi.QuantityObservation
	if s != nil {
		req, alloc, inflight, neg = s.ScheduledRequests, s.Allocatable, s.InFlightCapacity, s.NegativePriorityRequests
	}
	comps := []struct {
		label string
		obs   *capacityapi.QuantityObservation
	}{{"requested", req}, {"allocatable", alloc}, {"in flight", inflight}, {"pending demand", pending}}
	names := map[string]bool{"cpu": true, "memory": true}
	for _, c := range comps {
		if c.obs != nil {
			for k := range c.obs.Resources {
				names[k] = true
			}
		}
	}
	delete(names, "pods")
	value := func(o *capacityapi.QuantityObservation, r string) *string {
		if o == nil {
			return nil
		}
		v, ok := o.Resources[r]
		if !ok {
			v = "0"
		}
		return &v
	}
	certOf := func(o *capacityapi.QuantityObservation) capacityapi.Certainty {
		if o == nil {
			return capacityapi.CertaintyUnknown
		}
		return o.Certainty
	}
	var rows []capSchedRow
	for r := range names {
		row := capSchedRow{resource: r, requested: value(req, r), allocatable: value(alloc, r), pending: value(pending, r), inFlight: value(inflight, r)}
		inN := capQuantityNumber(row.inFlight)
		if inN != nil && *inN <= 0 {
			row.inFlight = nil
		}
		allocN, reqN, pendN := capQuantityNumber(row.allocatable), capQuantityNumber(row.requested), capQuantityNumber(row.pending)
		if neg != nil {
			row.negativePriority = value(neg, r)
			row.negativeCertainty = neg.Certainty
		}
		negN := capQuantityNumber(row.negativePriority)
		pos := func(n *float64) bool { return n != nil && *n > 0 }
		if !(row.allocatable == nil || pos(allocN) || pos(reqN) || pos(pendN) || row.inFlight != nil) {
			continue
		}
		for _, c := range comps {
			if c.obs != nil {
				row.components = append(row.components, capSchedComponent{c.label, c.obs.Certainty})
			}
		}
		worst := capacityapi.CertaintyExact
		parts := []capacityapi.Certainty{certOf(req), certOf(alloc), certOf(pending), capacityapi.CertaintyExact}
		if row.inFlight != nil {
			parts[3] = certOf(inflight)
		}
		for _, c := range parts {
			if capCertaintyBadness(c) > capCertaintyBadness(worst) {
				worst = c
			}
		}
		row.certainty = worst
		if reqN != nil && pos(allocN) {
			row.requestedFraction, row.hasRequestedFraction = min(1, *reqN / *allocN), true
		}
		if pos(inN) && pos(allocN) {
			row.inFlightFraction, row.hasInFlightFraction = *inN / *allocN, true
		}
		splittable := neg != nil && neg.Certainty == capacityapi.CertaintyExact && alloc != nil && alloc.Certainty == capacityapi.CertaintyExact
		if splittable && pos(negN) && pos(allocN) {
			row.negativeFraction, row.hasNegativeFraction = min(1, *negN / *allocN), true
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		ri, rj := resourceRank(rows[i].resource), resourceRank(rows[j].resource)
		if ri != rj {
			return ri < rj
		}
		return rows[i].resource < rows[j].resource
	})
	return rows
}

// capSchedRowGlyphTip says which side made the row's certainty what it is.
func capSchedRowGlyphTip(r capSchedRow) string {
	var parts []string
	for _, c := range r.components {
		parts = append(parts, c.label+" "+glyph(c.certainty)+" "+strings.ToLower(capCertaintyValueLabel(c.certainty)))
	}
	return "Worst-case certainty across this row. " + strings.Join(parts, " · ") + "."
}

// capSchedFold splits the rows: past the fifth, rows with no pending demand
// fold away once there are at least two of them.
func capSchedFold(rows []capSchedRow) (shown, folded []capSchedRow) {
	const visible = 5
	if len(rows) <= visible {
		return rows, nil
	}
	var cand []capSchedRow
	for _, r := range rows[visible:] {
		if n := capQuantityNumber(r.pending); n == nil || *n <= 0 {
			cand = append(cand, r)
		}
	}
	if len(cand) < 2 {
		return rows, nil
	}
	fold := map[string]bool{}
	for _, r := range cand {
		fold[r.resource] = true
	}
	for _, r := range rows {
		if !fold[r.resource] {
			shown = append(shown, r)
		}
	}
	return shown, cand
}

type capSchedScope struct{ title, subtitle, inFlightLegend, empty string }

var (
	capSchedCluster = capSchedScope{
		"Cluster scheduling capacity",
		"scheduled requests vs node allocatable, all observed nodes · not usage, not a health score",
		"in flight (Karpenter, beyond the edge)",
		"No scheduling capacity observed yet — no node reports allocatable, and nothing is pending. Bars appear as soon as either side of the ledger exists.",
	}
	capSchedKarpenter = capSchedScope{
		"Karpenter scheduling capacity",
		"scheduled requests vs node allocatable, Karpenter-pooled nodes only · not usage, not a health score",
		"in flight (beyond the edge)",
		"No Karpenter-provisioned capacity yet — the fleet has no pooled nodes or in-flight claims, and no pending demand. Bars appear as soon as either side of the ledger exists.",
	}
)

// capShortResourceLabel is the web UI's shortResourceLabel.
func capShortResourceLabel(r string) string {
	switch r {
	case "memory":
		return "MEM"
	case "ephemeral-storage":
		return "DISK"
	case "nvidia.com/gpu":
		return "GPU"
	}
	if i := strings.LastIndex(r, "/"); i >= 0 {
		suffix := r[i+1:]
		if suffix == "" {
			return "EXT"
		}
		suffix = strings.TrimPrefix(suffix, "pod-")
		if len(suffix) > 4 {
			suffix = suffix[:4]
		}
		return strings.ToUpper(suffix)
	}
	if len(r) > 4 {
		r = r[:4]
	}
	return strings.ToUpper(r)
}

// capObservationTitle is the web UI's observationTitle.
func capObservationTitle(o *capacityapi.QuantityObservation) string {
	src := "source not reported"
	if len(o.Sources) > 0 {
		src = strings.Join(o.Sources, " + ")
	}
	parts := []string{capCertaintyValueLabel(o.Certainty) + "."}
	if len(o.Sources) > 0 {
		parts = append(parts, "Source: "+src+".")
	}
	return strings.Join(append(parts, "Observed "+capTimestamp(o.AsOf)+"."), " ")
}

// capWorstPressure is the web UI's pickWorstPressure: over limit first, then
// the highest percent; nil when there is none.
func capWorstPressure(ps []capacityapi.LimitPressure) *capacityapi.LimitPressure {
	var worst *capacityapi.LimitPressure
	pct := func(p *capacityapi.LimitPressure) float64 {
		if p.Percent == nil {
			return -1
		}
		return *p.Percent
	}
	for i := range ps {
		p := &ps[i]
		if worst == nil || (p.OverLimit && !worst.OverLimit) || (p.OverLimit == worst.OverLimit && pct(p) > pct(worst)) {
			worst = p
		}
	}
	return worst
}
