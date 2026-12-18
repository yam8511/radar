package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/subject"
)

// capTestTall makes room for a whole page, so its links can be clicked.
func capTestTall(h *harness) {
	h.tt.SetSize(1280, 2400)
	h.settle()
}

// --- Rules, from the web's demandSummary, podDemandGate and CapacityView tests.

func capTestGroup(compatible, incompatible, unknown int, explanations ...string) capacityapi.DemandGroup {
	g := capacityapi.NewDemandGroup(time.Now())
	g.PoolEvaluationCounts = capacityapi.PoolEvaluationCounts{DeclaredCompatible: compatible, Incompatible: incompatible, Unknown: unknown}
	for i := 0; i < incompatible; i++ {
		expl := "pool requires arm64"
		pred := "requirements"
		if i < len(explanations) {
			expl, pred = explanations[i], "p"+explanations[i]
		}
		g.PoolEvaluations = append(g.PoolEvaluations, capacityapi.PoolEvaluation{Pool: subject.Ref{Kind: "NodePool", Name: "p"},
			Result: capacityapi.PoolIncompatible, Evidence: []capacityapi.EvaluationEvidence{{Predicate: pred, Explanation: expl}}})
	}
	return g
}

func TestCapDemandVerdict(t *testing.T) {
	for _, tc := range []struct {
		name              string
		g                 capacityapi.DemandGroup
		want              string
		predicates, pools int
	}{
		{"every evaluated pool is incompatible", capTestGroup(0, 2, 0), "pool requires arm64", 2, 2},
		{"a pool Radar could not evaluate", capTestGroup(0, 5, 1), "", 0, 0},
		{"a declared-compatible pool", capTestGroup(1, 2, 0), "", 0, 0},
		{"no evaluation at all", capTestGroup(0, 0, 0), "", 0, 0},
		{"the dominant leading reason headlines", capTestGroup(0, 3, 0, "a", "b", "b"), "b", 2, 3},
	} {
		expl, preds, pools, ok := capDemandVerdict(tc.g)
		if expl != tc.want || ok != (tc.want != "") || preds != tc.predicates || pools != tc.pools {
			t.Errorf("%s: got %q %d/%d %v", tc.name, expl, preds, pools, ok)
		}
	}
}

func TestCapPodAwaitsScheduling(t *testing.T) {
	for _, tc := range []struct {
		phase, node string
		want        bool
	}{
		{"Pending", "", true},
		{"Pending", "ip-10-0-1-1", false},
		{"Running", "ip-10-0-1-1", false},
		{"Succeeded", "", false},
		{"", "", false},
	} {
		if got := capPodAwaitsScheduling(tc.phase, tc.node); got != tc.want {
			t.Errorf("%q on %q: %v", tc.phase, tc.node, got)
		}
	}
}

func TestCapDemandHeader(t *testing.T) {
	page := capacityapi.NewDemandResponse(time.Now())
	g := capacityapi.NewDemandGroup(time.Now())
	g.PodCount = 3
	page.Items = []capacityapi.DemandGroup{g}
	sum := capacityapi.NewDemandSummary()
	sum.Total = capacityapi.DemandCounts{PodCount: 27, GroupCount: 9}
	sum.ByState[capacityapi.DemandBlocked] = capacityapi.DemandCounts{PodCount: 3, GroupCount: 1}
	withSum := page
	withSum.Summary = &sum
	sparseSum := capacityapi.NewDemandSummary()
	sparseSum.Total = sum.Total
	delete(sparseSum.ByState, capacityapi.DemandHeld)
	sparse := page
	sparse.Summary = &sparseSum
	more := page
	more.Page.HasMore = true
	for _, tc := range []struct {
		name    string
		d       capacityapi.DemandResponse
		state   capacityapi.DemandState
		subject bool
		want    string
	}{
		{"the server's rollup is the denominator", withSum, "", false, "showing 3 of 27 pending pods in 1 of 9 groups"},
		{"a page that is the whole state", withSum, capacityapi.DemandBlocked, false, "3 blocked pods in 1 group"},
		{"no rollup, no total", page, "", false, ""},
		{"a state the rollup does not carry", sparse, capacityapi.DemandHeld, false, ""},
		{"a workload's own counts, never the fleet's", withSum, "", true, "3 pending pods in 1 group for this workload"},
		{"more pages for a workload", more, "", true, "3+ pending pods in 1+ group for this workload"},
	} {
		if got := capDemandHeader(tc.d, tc.state, tc.subject); got != tc.want {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

func TestCapDemandKueueNotice(t *testing.T) {
	n := func(v int) *int { return &v }
	complete := &resourceapi.Coverage{Status: "complete", Scope: resourceapi.Scope{Type: "all_namespaces"}}
	partial := &resourceapi.Coverage{Status: "partial", Scope: resourceapi.Scope{Type: "all_namespaces"}}
	for _, tc := range []struct {
		name    string
		k       *capacityapi.KueueAdmissionDemandSummary
		subject bool
		want    string
		link    bool
	}{
		{"none", nil, false, "", false},
		{"exact awaiting", &capacityapi.KueueAdmissionDemandSummary{AwaitingCount: n(4), WorkloadsCoverage: complete}, false, "4 Workloads are awaiting Kueue admission", true},
		{"a floor", &capacityapi.KueueAdmissionDemandSummary{AwaitingCount: n(1), WorkloadsCoverage: partial}, true, "Cluster-wide: at least 1 Workload is awaiting", true},
		{"a partial zero", &capacityapi.KueueAdmissionDemandSummary{AwaitingCount: n(0), WorkloadsCoverage: partial}, false, "No Kueue Workloads awaiting admission observed in readable namespaces", true},
		{"an exact zero says nothing", &capacityapi.KueueAdmissionDemandSummary{AwaitingCount: n(0), WorkloadsCoverage: complete}, false, "", false},
		{"unreadable", &capacityapi.KueueAdmissionDemandSummary{WorkloadsError: &resourceapi.ReadError{Error: "forbidden"}}, false, "could not be read (forbidden)", false},
	} {
		text, link := capDemandKueueNotice(tc.k, tc.subject)
		if (tc.want == "") != (text == "") || !strings.Contains(text, tc.want) || link != tc.link {
			t.Errorf("%s: %q link=%v", tc.name, text, link)
		}
	}
}

func TestCapPoolCascadeEcho(t *testing.T) {
	root := issuesapi.Issue{Reason: "NodeClassNotReady", Message: "ValidationSucceeded=False"}
	echo := issuesapi.Issue{Reason: "NodePoolNotReady", Message: "NodeClassReady=False"}
	if got := capPoolVisibleIssues([]issuesapi.Issue{root, echo}); len(got) != 1 || got[0].Reason != "NodeClassNotReady" {
		t.Errorf("cascade kept its echo: %v", got)
	}
	if got := capPoolVisibleIssues([]issuesapi.Issue{echo}); len(got) != 1 {
		t.Errorf("a pool unready on its own lost its row: %v", got)
	}
}

func TestCapPoolLedgerStandIns(t *testing.T) {
	l := capacityapi.CapacityLedger{ScheduledRequests: obs(capacityapi.CertaintyLowerBound, "cpu", "3")}
	cov := capacityapi.CoverageBySource{
		capacityapi.CoveragePods:        capacityapi.NewSourceCoverage(capacityapi.CoverageAvailable, capacityapi.CoverageScopeCluster),
		capacityapi.CoverageNodes:       capacityapi.NewSourceCoverage(capacityapi.CoverageAvailable, capacityapi.CoverageScopeCluster),
		capacityapi.CoverageNodeMetrics: capacityapi.NewSourceCoverage(capacityapi.CoverageDenied, capacityapi.CoverageScopeCluster),
	}
	for _, tc := range []struct {
		key    string
		denied bool
		want   string
	}{
		{"configuredLimit", false, "No limit"},
		{"scheduledRequests", false, "3 cores"},
		{"scheduledRequests", true, "Unavailable"},
		{"inFlightCapacity", false, "Unknown"},
		{"usage", false, "Unavailable"},
	} {
		if got := capPoolLedgerCell(tc.key, l, "cpu", tc.denied, cov); got.text != tc.want {
			t.Errorf("%s denied=%v: %q", tc.key, tc.denied, got.text)
		}
	}
	if got := capPoolLedgerCell("scheduledRequests", l, "cpu", false, cov); got.cert != capacityapi.CertaintyLowerBound {
		t.Errorf("a floor lost its mark: %+v", got)
	}
}

// --- Screens

func capTestCov(status capacityapi.CoverageStatus, scope capacityapi.CoverageScope) capacityapi.SourceCoverage {
	c := capacityapi.NewSourceCoverage(status, scope)
	if scope != capacityapi.CoverageScopeCluster {
		c.Namespaces = []string{"shop"}
	}
	return c
}

func capTestPool(mutate func(*capacityapi.PoolObservation)) capacityapi.PoolDetailResponse {
	ok := true
	p := capacityapi.NewPoolObservation()
	p.Resource = pool("default")
	p.Mode = capacityapi.PoolModeDynamic
	p.Ready = &ok
	p.Generation = 4
	p.ObservedGeneration = func() *int64 { v := int64(3); return &v }()
	p.Coverage = capacityapi.CoverageBySource{}
	for _, src := range []capacityapi.CoverageSource{capacityapi.CoverageNodePools, capacityapi.CoverageNodes, capacityapi.CoverageNodeClaims,
		capacityapi.CoveragePods, capacityapi.CoverageWorkloads, capacityapi.CoverageNodeMetrics} {
		p.Coverage[src] = capTestCov(capacityapi.CoverageAvailable, capacityapi.CoverageScopeCluster)
	}
	p.Nodes = &capacityapi.NodeLifecycleSummary{Total: 2, Ready: 2}
	p.Claims = &capacityapi.ClaimLifecycleSummary{Total: 2, Ready: 2}
	p.Ledger = capacityapi.CapacityLedger{
		ConfiguredLimit:   obs(capacityapi.CertaintyExact, "cpu", "100"),
		Provisioned:       obs(capacityapi.CertaintyExact, "cpu", "8", "memory", "32Gi"),
		Allocatable:       obs(capacityapi.CertaintyExact, "cpu", "7", "memory", "30Gi"),
		ScheduledRequests: obs(capacityapi.CertaintyExact, "cpu", "3", "memory", "6Gi"),
	}
	p.Ledger.AggregateUnallocatedRequests = obs(capacityapi.CertaintyExact, "cpu", "4", "memory", "24Gi")
	usage := capacityapi.NewUsageObservation(time.Now())
	usage.Quantity.Certainty, usage.CoveredNodes, usage.TotalNodes = capacityapi.CertaintyExact, 2, 2
	usage.Utilization = []capacityapi.ResourceUtilization{{Resource: "cpu", Usage: "2", Allocatable: "7", Percent: 28.6},
		{Resource: "memory", Usage: "28Gi", Allocatable: "30Gi", Percent: 93.3}}
	p.Ledger.ActualUsage = &usage
	comp := capacityapi.NewPoolComposition()
	comp.CapacityTypes = []capacityapi.CompositionBucket{{Value: "spot", Count: 2}}
	comp.Zones = []capacityapi.CompositionBucket{{Value: "us-east-1a", Count: 2}}
	comp.InstanceTypes = []capacityapi.CompositionBucket{{Value: "m6i.large", Count: 2}}
	p.Composition = &comp
	p.Workloads = &capacityapi.WorkloadSummary{ScheduledPodCount: 12, WorkloadCount: 1, PendingEligibleGroupCount: 2,
		TopScheduled: []capacityapi.WorkloadAttribution{{Owner: subject.Ref{Group: "apps", Kind: "Deployment", Namespace: "shop", Name: "checkout"},
			PodCount: 4, Requests: obs(capacityapi.CertaintyExact, "cpu", "2")}}}
	p.Configuration.Requirements = []capacityapi.Requirement{{Key: "karpenter.sh/capacity-type", Operator: "In", Values: []string{"spot", "on-demand"}}}
	p.Configuration.Taints = []capacityapi.Taint{{Key: "gpu", Value: "true", Effect: "NoSchedule"}}
	p.Disruption = capacityapi.DisruptionPolicy{ConsolidationPolicy: "WhenEmptyOrUnderutilized", ConsolidateAfter: "1m",
		Budgets: []capacityapi.DisruptionBudget{{Nodes: "10%", Reasons: []string{"Drifted"}}}}
	if mutate != nil {
		mutate(&p)
	}
	resp := capacityapi.NewPoolDetailResponse(time.Now())
	resp.State, resp.Pool, resp.Coverage = capacityapi.IntegrationAvailable, &p, p.Coverage
	return resp
}

func capTestPoolHarness(t *testing.T, resp capacityapi.PoolDetailResponse) *harness {
	t.Helper()
	h := capacityHarness(t, "")
	capTestTall(h)
	h.route("/api/capacity/pools/default", resp)
	h.app.capacityOpenPool("default")
	h.settle()
	return h
}

func TestCapPoolSummary(t *testing.T) {
	h := capTestPoolHarness(t, capTestPool(nil))
	h.wantTexts("pool summary", "← Overview", "NodePool", "default", "Ready", "dynamic", "generation 4 · observed 3", "Stale generation",
		"Pool activity →", "Resource drawer →", "Summary", "Workloads", "Nodes & claims", "Configuration",
		"Capacity ledger", "every column is a different concept — they are never combined into one number",
		"CONFIGURED LIMIT", "NODE ALLOCATABLE", "UNALLOCATED ⚠", "100 cores", "No limit", "Certainty glyphs: = exact · ≥ lower bound · ≤ upper bound (a difference computed from a lower-bound input) · ? unknown. Hover any value for its definition, certainty and source.",
		"Composition", "spot · 2", "m6i.large", "Coverage: 2 of 2 nodes · sampled ", "Lifecycle", "Readiness counts only; removal status is unavailable from this Radar.", "Scheduled pods on this pool", "12",
		"Workload attribution", "Deployment/checkout", "4 pods", "2 groups awaiting capacity are declared eligible for this pool.", "Evaluate in Demand →",
		"Issues & conditions", "No capacity-specific posture facts or controller conditions were reported.")
	if h.tt.HasText("No nodes exist in this pool right now — the observed columns are true zeros, and Configured limit is the ceiling provisioning would run against.") {
		t.Error("a populated pool narrated as empty")
	}
	h.click("Evaluate in Demand →")
	if v := h.app.capacity; v.screen != capTabDemand || v.demandPool != "default" || v.pool != "" {
		t.Errorf("demand link: screen %q pool %q page %q", v.screen, v.demandPool, v.pool)
	}
}

func TestCapPoolDeniedPodsAreUnavailableNotZero(t *testing.T) {
	h := capTestPoolHarness(t, capTestPool(func(p *capacityapi.PoolObservation) {
		p.Coverage[capacityapi.CoveragePods] = capTestCov(capacityapi.CoverageDenied, capacityapi.CoverageScopeCluster)
		p.Coverage[capacityapi.CoverageWorkloads] = capTestCov(capacityapi.CoverageDenied, capacityapi.CoverageScopeCluster)
	}))
	h.wantTexts("denied pods", "Unavailable", "Unknown — Pod access denied", "Unavailable — Pod access denied")
}

func TestCapPoolLowerBoundPods(t *testing.T) {
	h := capTestPoolHarness(t, capTestPool(func(p *capacityapi.PoolObservation) {
		p.Coverage[capacityapi.CoveragePods] = capTestCov(capacityapi.CoverageAvailable, capacityapi.CoverageScopeExplicitNamespaces)
	}))
	h.wantTexts("namespaced pods", "≥ 12", "≥ Namespaced data is a lower bound")
}

func TestCapPoolIssuesLeadAndFoldConditions(t *testing.T) {
	issue := func(reason, message string) issuesapi.Issue {
		return issuesapi.Issue{ID: reason, Severity: issuesapi.SeverityWarning, Group: "karpenter.sh", Kind: "NodePool", Name: "default", Reason: reason, Message: message}
	}
	h := capTestPoolHarness(t, capTestPool(func(p *capacityapi.PoolObservation) {
		reg := issue("NodePoolNodeRegistrationUnhealthy", "2 claims failed to register")
		reg.Cause, reg.Action, reg.Count = "The NodePool Ready condition is false.", "Inspect the Ready condition", 3
		reg.Members = []issuesapi.Ref{{Kind: "NodeClaim", Group: "karpenter.sh", Name: "default-a"}, {Kind: "Node", Name: "ip-1"}}
		reg.MembersTruncated = true
		p.Issues = []issuesapi.Issue{issue("NodeClassNotReady", "ValidationSucceeded=False"), issue("NodePoolNotReady", "NodeClassReady=False"), reg}
		p.Conditions = []capacityapi.Condition{{Type: "Ready", Status: capacityapi.ConditionFalse, Reason: "UnhealthyDependents"}, {Type: "ValidationSucceeded", Status: capacityapi.ConditionTrue}}
	}))
	h.wantTexts("posture", "NodeClass Not Ready", "— ValidationSucceeded=False", "Show controller conditions (2)", "View provisioning episodes →",
		"Cause: The NodePool Ready condition is false.", "Next: Inspect the Ready condition", "3 affected resources", "Showing 2 of 3 affected resources.",
		"Inspect nodes & claims →", "NodeClaim/default-a")
	if h.tt.HasText("NodeClassReady=False") || h.tt.HasText("NodePool Not Ready") {
		t.Error("the cascade echo is shown")
	}
	if h.tt.HasText("UnhealthyDependents") {
		t.Error("conditions not folded behind issues")
	}
	texts := h.tt.Texts()
	at := func(s string) int {
		for i, x := range texts {
			if x == s {
				return i
			}
		}
		return -1
	}
	if at("Issues & conditions") > at("Capacity ledger") {
		t.Error("a pool with issues does not lead with them")
	}
	h.click("Show controller conditions (2)")
	h.wantTexts("conditions", "UnhealthyDependents", "Hide controller conditions (2)")
	h.click("View provisioning episodes →")
	if v := h.app.capacity; v.screen != capTabActivity || v.act.f.pool != "default" || v.act.f.typ != "provision" {
		t.Errorf("episodes link: %q %+v", v.screen, v.act.f)
	}
}

func TestCapPoolNotFoundAndMissing(t *testing.T) {
	h := capacityHarness(t, "")
	capTestTall(h)
	h.route("/api/capacity/pools/gone", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "nodepool not found"})
	})
	h.app.capacityOpenPool("gone")
	h.settle()
	h.wantTexts("gone", "NodePool “gone” no longer exists. It may have been deleted since this link was created. Claims it owned appear as orphans in the Overview until they drain.",
		"← Back to Capacity overview")
	h.click("← Back to Capacity overview")
	if h.app.capacity.pool != "" {
		t.Error("back link kept the pool open")
	}

	resp := capTestPool(nil)
	resp.Pool = nil
	h.route("/api/capacity/pools/default", resp)
	h.app.capacityOpenPool("default")
	h.settle()
	h.wantTexts("no observation", "NodePool unavailable", "The Capacity API did not return an observation for this NodePool.")
}

func capTestMembers(typ capacityapi.MemberType, items []capacityapi.PoolMember, more bool) capacityapi.MemberListResponse {
	r := capacityapi.NewMemberListResponse(time.Now())
	r.State, r.Type, r.Items = capacityapi.IntegrationAvailable, typ, items
	r.Coverage = capacityapi.CoverageBySource{}
	for _, src := range []capacityapi.CoverageSource{capacityapi.CoverageNodes, capacityapi.CoverageNodeClaims, capacityapi.CoveragePods,
		capacityapi.CoverageWorkloads, capacityapi.CoverageNodeMetrics} {
		r.Coverage[src] = capTestCov(capacityapi.CoverageAvailable, capacityapi.CoverageScopeCluster)
	}
	r.Coverage[capacityapi.CoveragePods] = capTestCov(capacityapi.CoverageDenied, capacityapi.CoverageScopeCluster)
	if more {
		r.Page = capacityapi.PageInfo{HasMore: true, NextCursor: "c2"}
	}
	return r
}

func TestCapPoolMembersPageAndRecover(t *testing.T) {
	h := capTestPoolHarness(t, capTestPool(nil))
	yes := true
	node := capacityapi.PoolMember{Resource: capacityapi.ResourceIdentity{Ref: subject.Ref{Kind: "Node", Name: "ip-10-0-1-1"}},
		Node: &capacityapi.NodeMember{Ready: &yes, InstanceType: "m6i.large", Zone: "us-east-1a", PodCount: intp(5)}}
	var stale atomic.Bool
	h.route("/api/capacity/pools/default/members", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch {
		case q.Get("type") == "claim":
			write(capTestMembers(capacityapi.MemberClaim, nil, false))
		case q.Get("cursor") == "c2" && stale.Load():
			w.WriteHeader(http.StatusBadRequest)
			write(map[string]string{"error": "cursor expired", "code": "capacity_cursor_invalid"})
		case q.Get("cursor") == "c2":
			second := node
			second.Resource.Ref.Name = "ip-10-0-2-2"
			write(capTestMembers(capacityapi.MemberNode, []capacityapi.PoolMember{second}, false))
		default:
			write(capTestMembers(capacityapi.MemberNode, []capacityapi.PoolMember{node}, true))
		}
	})
	h.click("Nodes & claims")
	h.wantTexts("members", "Nodes", "NodeClaims", "Page 1", "ip-10-0-1-1", "Ready (condition)", "m6i.large", "Unknown",
		"No NodeClaims", "No claims. For a dynamic pool at zero this is a valid state.")
	for _, x := range h.tt.Texts() {
		if x == "5" {
			t.Error("a pod count shown while pods are denied")
		}
	}
	h.click("Next")
	h.wantTexts("page 2", "Page 2", "ip-10-0-2-2")
	stale.Store(true)
	h.click("Previous")
	h.click("Next")
	h.wantTexts("recovered", "Capacity data changed; showing the latest results.", "Page 1", "ip-10-0-1-1")
}

func TestCapPoolConfiguration(t *testing.T) {
	h := capTestPoolHarness(t, capTestPool(nil))
	h.click("Configuration")
	h.wantTexts("configuration", "Effective configuration", "Static replicas", "— (dynamic pool)", "Requirements", "karpenter.sh/capacity-type",
		"spot, on-demand", "Disruption", "WhenEmptyOrUnderutilized", "Budgets", "10% · Drifted", "Labels & taints", "gpu=true:NoSchedule", "Startup taints")
}

// --- Demand

func capTestDemand(mutate func(*capacityapi.DemandResponse)) capacityapi.DemandResponse {
	d := capacityapi.NewDemandResponse(time.Now())
	d.State = capacityapi.IntegrationAvailable
	d.Coverage = capacityapi.CoverageBySource{capacityapi.CoveragePods: capTestCov(capacityapi.CoverageAvailable, capacityapi.CoverageScopeCluster)}
	sum := capacityapi.NewDemandSummary()
	sum.Total = capacityapi.DemandCounts{PodCount: 27, GroupCount: 9}
	sum.ByState[capacityapi.DemandBlocked] = capacityapi.DemandCounts{PodCount: 10, GroupCount: 4}
	sum.ByState[capacityapi.DemandAwaitingCapacity] = capacityapi.DemandCounts{PodCount: 12, GroupCount: 3}
	d.Summary = &sum
	g := capTestGroup(0, 2, 0, "requires label gpu=true", "requires label gpu=true")
	g.ID, g.PodCount, g.State, g.Namespace = "g1", 3, capacityapi.DemandBlocked, "shop"
	g.Fingerprint = "sched-fp:abc123"
	g.FirstSeen, g.LastSeen = time.Now().Add(-time.Hour), time.Now()
	g.PerPodRequests = *obs(capacityapi.CertaintyExact, "cpu", "500m", "memory", "1Gi")
	for i := range g.PoolEvaluations {
		g.PoolEvaluations[i].Evidence[0].Confidence = capacityapi.ConfidenceHigh
	}
	g.Owner = &subject.Ref{Group: "apps", Kind: "Deployment", Namespace: "shop", Name: "checkout"}
	g.SchedulingSignature.Constraints = []capacityapi.SchedulingConstraint{{Predicate: "nodeSelector", Key: "gpu", Operator: "In", Values: []string{"true"}}}
	g.SchedulingSignature.ConstraintsMeta = capacityapi.BoundedResultMeta{Total: 1, Returned: 1}
	g.SchedulerReasons = []capacityapi.SchedulerReason{{Code: "FailedScheduling", Source: "event", Count: 4, Message: "0/5 nodes are available"}}
	g.Pods = []capacityapi.ResourceIdentity{{Ref: subject.Ref{Kind: "Pod", Namespace: "shop", Name: "checkout-abc12"}}}
	g.PoolEvaluations[0].Pool.Name = "spot"
	g.PoolEvaluations[1].Pool.Name = "general"
	d.Items = []capacityapi.DemandGroup{g}
	if mutate != nil {
		mutate(&d)
	}
	return d
}

func capTestDemandHarness(t *testing.T, d capacityapi.DemandResponse) (*harness, *atomic.Value) {
	t.Helper()
	h := capacityHarness(t, "")
	capTestTall(h)
	var last atomic.Value
	last.Store("")
	h.route("/api/capacity/demand", func(w http.ResponseWriter, r *http.Request) {
		last.Store(r.URL.RawQuery)
		_ = json.NewEncoder(w).Encode(d)
	})
	h.app.capacityShowDemand("")
	h.tt.Frame() // the Demand screen starts its own read when first drawn
	h.settle()
	return h, &last
}

func TestCapDemandGroups(t *testing.T) {
	h, last := capTestDemandHarness(t, capTestDemand(nil))
	h.wantTexts("demand", "← Capacity", "Demand", "Pending pods grouped by scheduling signature · showing 3 of 27 pending pods in 1 of 9 groups",
		"Evaluations cover Karpenter NodePools only — “blocked” means no NodePool can take it, not that no node can.",
		"All states · 27", "Awaiting capacity · 12", "Blocked · 10", "Held by scheduling gate", "Evaluate against",
		"Blocked", "checkout", "ns/shop", "3 pods", "No requests reported", "e.g. 0/5 nodes are available",
		"Pools:", "0 compatible · 2 incompatible · 0 unknown", "No pool can take this group", "— requires label gpu=true (2 of 2 incompatible pools)",
		"SCHEDULING SIGNATURE", "Grouped by identical per-pod requests · 1 selector", "gpu In true", "None",
		"EVIDENCE", "FailedScheduling", "4 events", "checkout-abc12", "POOL EVALUATIONS", "spot", "Declared incompatible")
	if h.tt.HasText("sched-fp:abc123") {
		t.Error("the raw fingerprint is shown")
	}
	if q := last.Load().(string); !strings.Contains(q, "limit=25") {
		t.Errorf("query %q", q)
	}
	h.click("Expand spot")
	h.wantTexts("evaluation", "PREDICATE", "EXPLANATION", "requires label gpu=true")
	h.click("Blocked · 10")
	if q := last.Load().(string); !strings.Contains(q, "state=blocked") {
		t.Errorf("state pill query %q", q)
	}
}

func TestCapDemandWithoutSummary(t *testing.T) {
	h, _ := capTestDemandHarness(t, capTestDemand(func(d *capacityapi.DemandResponse) { d.Summary = nil }))
	h.wantTexts("no rollup", "All states", "Pending pods grouped by scheduling signature")
	for _, absent := range []string{"All states · 0", "Blocked · 0", "showing"} {
		for _, x := range h.tt.Texts() {
			if strings.HasPrefix(x, absent) || strings.Contains(x, " · showing") {
				t.Errorf("%q without a rollup: %q", absent, x)
			}
		}
	}
}

func TestCapDemandLowerBound(t *testing.T) {
	h, _ := capTestDemandHarness(t, capTestDemand(func(d *capacityapi.DemandResponse) {
		d.Coverage[capacityapi.CoveragePods] = capTestCov(capacityapi.CoverageAvailable, capacityapi.CoverageScopeExplicitNamespaces)
		d.Items = nil
	}))
	h.wantTexts("namespaced", "All states · ≥27", "Blocked · ≥10", "No pending demand observed",
		"Nothing is pending in the namespaces you can read — pods outside them are not visible here.")
	if h.tt.HasText("Every pod the scheduler knows about is placed — a true zero, not a paging artifact.") {
		t.Error("claims a cluster-wide zero")
	}
}

func TestCapDemandEmptyStates(t *testing.T) {
	h, _ := capTestDemandHarness(t, capTestDemand(func(d *capacityapi.DemandResponse) { d.Items = nil }))
	h.wantTexts("empty", "Nothing is pending", "Every pod the scheduler knows about is placed — a true zero, not a paging artifact.")
	h.click("Blocked · 10")
	h.wantTexts("state empty", "No groups in “Blocked”", "Pending demand, if any, is in other states — the pills above carry the counts. A true zero, not a paging artifact.")
}

func TestCapDemandForAPodsWorkload(t *testing.T) {
	h, last := capTestDemandHarness(t, capTestDemand(nil))
	h.app.capDemandOpen("", "", "", "shop/checkout-abc12")
	h.tt.Frame() // the Demand screen starts its own read when first drawn
	h.settle()
	h.wantTexts("pod bridge", "pod checkout-abc12's workload", "Show all demand", "3 pending pods in 1 group for this workload")
	if q := last.Load().(string); !strings.Contains(q, "pod=shop%2Fcheckout-abc12") {
		t.Errorf("query %q", q)
	}
	h.click("Show all demand")
	if q := last.Load().(string); strings.Contains(q, "pod=") {
		t.Errorf("filter kept: %q", q)
	}
	// A frame link without a subject drops it.
	h.app.capDemandOpen("", "", "shop/Deployment/checkout", "")
	h.tt.Frame() // the Demand screen starts its own read when first drawn
	h.settle()
	h.app.capacityShowDemand(capacityapi.DemandBlocked)
	h.tt.Frame() // the Demand screen starts its own read when first drawn
	h.settle()
	if q := last.Load().(string); strings.Contains(q, "owner=") {
		t.Errorf("owner kept across a plain link: %q", q)
	}
}

func TestCapDemandPoolPerspective(t *testing.T) {
	h, last := capTestDemandHarness(t, capTestDemand(nil))
	h.app.capacityShowDemandIn(capacityapi.DemandBlocked, "spot")
	h.tt.Frame() // the Demand screen starts its own read when first drawn
	h.settle()
	h.wantTexts("pool", "Evaluated against NodePool", "spot", "Evaluate against all NodePools")
	if q := last.Load().(string); !strings.Contains(q, "pool=spot") || !strings.Contains(q, "state=blocked") {
		t.Errorf("query %q", q)
	}
	h.click("Evaluate against all NodePools")
	if q := last.Load().(string); strings.Contains(q, "pool=") || !strings.Contains(q, "state=blocked") {
		t.Errorf("clearing the pool: %q", q)
	}

	h.route("/api/capacity/demand", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "nodepool not found"})
	})
	h.app.capacityShowDemandIn("", "gone")
	h.tt.Frame() // the Demand screen starts its own read when first drawn
	h.settle()
	h.wantTexts("pool gone", "NodePool not found", "Show all pending demand")
}

func TestCapDemandKueueWithoutKarpenter(t *testing.T) {
	d := capTestDemand(func(d *capacityapi.DemandResponse) {
		d.State = capacityapi.IntegrationNotDetected
		four := 4
		d.KueueAdmission = &capacityapi.KueueAdmissionDemandSummary{AwaitingCount: &four,
			WorkloadsCoverage: &resourceapi.Coverage{Status: "complete", Scope: resourceapi.Scope{Type: "all_namespaces"}}}
	})
	h, _ := capTestDemandHarness(t, d)
	h.wantTexts("kueue", "Karpenter not detected", "Inspect Kueue admission on Capacity overview →")
	found := false
	for _, x := range h.tt.Texts() {
		found = found || strings.Contains(x, "4 Workloads are awaiting Kueue admission")
	}
	if !found {
		t.Errorf("kueue notice; texts %q", h.tt.Texts())
	}
}
