package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/subject"
)

func obs(c capacityapi.Certainty, kv ...string) *capacityapi.QuantityObservation {
	o := capacityapi.NewQuantityObservation(time.Now())
	o.Certainty = c
	for i := 0; i+1 < len(kv); i += 2 {
		o.Resources[kv[i]] = kv[i+1]
	}
	return &o
}

func pool(name string) capacityapi.ResourceIdentity {
	return capacityapi.ResourceIdentity{Ref: subject.Ref{Group: "karpenter.sh", Kind: "NodePool", Name: name}}
}

func intp(n int) *int { return &n }

// capacityFixture is a Karpenter fleet whose pods are read only in the
// namespaces the caller can see, so pod-built numbers are lower bounds.
func capacityFixture(state capacityapi.IntegrationState) capacityapi.OverviewResponse {
	o := capacityapi.NewOverviewResponse(time.Now())
	o.State = state
	full := capacityapi.NewSourceCoverage(capacityapi.CoverageAvailable, capacityapi.CoverageScopeCluster)
	o.Coverage = capacityapi.CoverageBySource{
		capacityapi.CoverageNodes:            full,
		capacityapi.CoveragePods:             capacityapi.NewSourceCoverage(capacityapi.CoverageAvailable, capacityapi.CoverageScopeAllAuthorizedNamespaces),
		capacityapi.CoverageAutoscalerStatus: capacityapi.NewSourceCoverage(capacityapi.CoverageUnavailable, capacityapi.CoverageScopeCluster),
	}
	o.Summary.NodeCount = intp(5)
	o.Summary.PendingPodCount = intp(7)
	o.Summary.ClusterScheduling = &capacityapi.SchedulingCapacity{
		ScheduledRequests: obs(capacityapi.CertaintyLowerBound, "cpu", "3500m", "memory", "8Gi"),
		Allocatable:       obs(capacityapi.CertaintyExact, "cpu", "10", "memory", "32Gi"),
	}
	o.Summary.AggregateDemand = obs(capacityapi.CertaintyLowerBound, "cpu", "14", "nvidia.com/gpu", "2")
	o.Groups = []capacityapi.CapacityGroupSummary{{ID: "g", Name: "on-prem", NodeCount: 5, ReadyNodeCount: 4,
		Scaling: []capacityapi.ScalingFact{{Code: "no_manager_detected", Summary: "no capacity manager detected"}}}}
	if state != capacityapi.IntegrationAvailable {
		return o
	}
	o.Coverage[capacityapi.CoverageNodePools] = full
	o.Coverage[capacityapi.CoverageNodeClaims] = full
	o.Summary.PoolCount = intp(2)
	o.Summary.ClaimCount = intp(4)
	o.Summary.UnpooledNodeCount = intp(1)
	o.Summary.OrphanedClaimCount = intp(1)
	o.Summary.ClaimStages = &capacityapi.ClaimLifecycleSummary{Total: 4, Ready: 2, Launched: 1, Failed: 1}
	o.Summary.Actions = []capacityapi.ActionSummary{
		{Code: "pending_demand_blocked", Count: 1, HighestSeverity: "warning", Pools: []capacityapi.ResourceIdentity{}},
		{Code: "pool_launches_failing", Count: 1, HighestSeverity: "critical", Pools: []capacityapi.ResourceIdentity{pool("gpu")},
			Reasons: []capacityapi.ActionReasonCount{{Reason: "InsufficientInstanceCapacity", Count: 3}}},
	}
	yes, no, pct := true, false, 95.0
	o.Pools = []capacityapi.PoolSummary{
		{Resource: pool("general"), Mode: capacityapi.PoolModeDynamic, Ready: &yes, Nodes: &capacityapi.NodeLifecycleSummary{Total: 3, Ready: 3},
			Claims: &capacityapi.ClaimLifecycleSummary{Total: 3, Ready: 2, Launched: 1},
			Ledger: capacityapi.CapacityLedger{ScheduledRequests: obs(capacityapi.CertaintyLowerBound, "cpu", "3"),
				LimitPressure: []capacityapi.LimitPressure{{Resource: "cpu", Provisioned: "95", Limit: "100", Percent: &pct}}}},
		{Resource: pool("gpu"), Mode: capacityapi.PoolModeDynamic, Ready: &no, Nodes: &capacityapi.NodeLifecycleSummary{Total: 1, Ready: 1},
			Claims: &capacityapi.ClaimLifecycleSummary{Total: 1, Failed: 1}, Ledger: capacityapi.NewCapacityLedger()},
	}
	return o
}

func (f *fakeAPI) serveCapacity(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if f.capacity == "forbidden" {
		w.WriteHeader(http.StatusForbidden)
		write(map[string]string{"error": "Capacity requires cluster-level node visibility (list nodes)"})
		return
	}
	state := capacityapi.IntegrationState(f.capacity)
	if state == "" {
		state = capacityapi.IntegrationAvailable
	}
	switch r.URL.Path {
	case "/api/capacity":
		write(capacityFixture(state))
	case "/api/capacity/pools/general":
		p := capacityapi.NewPoolObservation()
		p.Resource = pool("general")
		p.Mode = capacityapi.PoolModeDynamic
		p.Ledger = capacityapi.CapacityLedger{
			ConfiguredLimit:   obs(capacityapi.CertaintyExact, "cpu", "100"),
			Provisioned:       obs(capacityapi.CertaintyExact, "cpu", "95", "memory", "380Gi"),
			ScheduledRequests: obs(capacityapi.CertaintyLowerBound, "cpu", "3", "memory", "6Gi"),
		}
		p.Configuration.Requirements = []capacityapi.Requirement{{Key: "karpenter.sh/capacity-type", Operator: "In", Values: []string{"spot", "on-demand"}}}
		p.Disruption = capacityapi.DisruptionPolicy{ConsolidationPolicy: "WhenEmptyOrUnderutilized", ConsolidateAfter: "1m",
			Budgets: []capacityapi.DisruptionBudget{{Nodes: "10%"}}}
		resp := capacityapi.NewPoolDetailResponse(time.Now())
		resp.State, resp.Pool = capacityapi.IntegrationAvailable, &p
		write(resp)
	case "/api/capacity/demand":
		d := capacityapi.NewDemandResponse(time.Now())
		d.State = capacityapi.IntegrationAvailable
		d.Coverage = capacityapi.CoverageBySource{capacityapi.CoveragePods: capacityapi.NewSourceCoverage(capacityapi.CoverageAvailable, capacityapi.CoverageScopeCluster)}
		sum := capacityapi.NewDemandSummary()
		sum.Total = capacityapi.DemandCounts{PodCount: 7, GroupCount: 2}
		sum.ByState[capacityapi.DemandBlocked] = capacityapi.DemandCounts{PodCount: 2, GroupCount: 1}
		sum.ByState[capacityapi.DemandAwaitingCapacity] = capacityapi.DemandCounts{PodCount: 5, GroupCount: 1}
		d.Summary = &sum
		g := capacityapi.NewDemandGroup(time.Now())
		g.ID, g.PodCount, g.State, g.Namespace = "g1", 2, capacityapi.DemandBlocked, "ml"
		g.Owner = &subject.Ref{Group: "apps", Kind: "Deployment", Namespace: "ml", Name: "trainer"}
		g.PerPodRequests = *obs(capacityapi.CertaintyExact, "cpu", "7", "nvidia.com/gpu", "1")
		g.PoolEvaluationCounts = capacityapi.PoolEvaluationCounts{Incompatible: 2}
		g.PoolEvaluations = []capacityapi.PoolEvaluation{{Pool: subject.Ref{Kind: "NodePool", Name: "general"}, Result: capacityapi.PoolIncompatible,
			Evidence: []capacityapi.EvaluationEvidence{{Explanation: "The pool never declares nvidia.com/gpu, so Karpenter cannot launch a node with it"}}}}
		g.SchedulerReasons = []capacityapi.SchedulerReason{{Code: "FailedScheduling", Count: 4, Message: "0/5 nodes are available: 5 Insufficient nvidia.com/gpu."}}
		if s := r.URL.Query().Get("state"); s == "" || s == string(capacityapi.DemandBlocked) {
			d.Items = []capacityapi.DemandGroup{g}
		}
		write(d)
	case "/api/capacity/activity":
		a := capacityapi.NewActivityResponse(time.Now())
		a.State = capacityapi.IntegrationAvailable
		agg := capacityapi.NewActivityAggregate()
		agg.Total = 2
		agg.ByType[capacityapi.ActivityProvision] = capacityapi.ActivityTypeCounts{Total: 2, ByState: map[capacityapi.ActivityState]int{capacityapi.ActivityFailed: 1}}
		a.Aggregate = &agg
		gp := pool("gpu")
		failed := capacityapi.NewActivityEpisode()
		failed.ID, failed.Type, failed.State, failed.Summary, failed.Pool = "e1", capacityapi.ActivityProvision, capacityapi.ActivityFailed, "gpu-x7 failed to launch", &gp
		failed.StartedAt = time.Now().Add(-5 * time.Minute)
		failed.Evidence = []capacityapi.ActivityEvidence{{At: failed.StartedAt, Source: capacityapi.EvidenceCondition, ReasonCode: "launch_failed",
			RawReason: "InsufficientInstanceCapacity", RawMessage: "no p4d capacity in us-east-1a", Confidence: capacityapi.ConfidenceHigh}}
		ended := capacityapi.NewActivityEpisode()
		ended.ID, ended.Type, ended.State, ended.Summary = "e2", capacityapi.ActivityProvision, capacityapi.ActivityEnded, "general-a1 deleted before ready"
		ended.StartedAt = time.Now().Add(-20 * time.Minute)
		a.Items = []capacityapi.ActivityEpisode{failed, ended}
		write(a)
	default:
		http.NotFound(w, r)
	}
}

func capacityHarness(t *testing.T, state string) *harness {
	t.Helper()
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.capacity = state
	h.api.mu.Unlock()
	h.app.showPage(pageCapacity)
	h.settle()
	return h
}

func TestCapacityOverviewKeepsEachNumbersCertainty(t *testing.T) {
	h := capacityHarness(t, "")
	for _, want := range []string{
		"NodePools", "1 of 2 ready", "+1 outside Karpenter pools", "2 ready · 1 launched · 1 failed · +1 orphaned",
		// Pods are read only where the caller can, so pending is a floor.
		"≥7",
		// Requests are a floor; allocatable is exact; pending demand beyond the fleet is a count, not a bar.
		"≥ 3.5 cores requested of 10 cores", "// ≥ 14 cores pending",
		"Pool launches failing", "InsufficientInstanceCapacity ×3", "Inventory outside live pools",
		"CPU 95%", "No limit", "on-prem",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("overview missing %q; texts %q", want, h.tt.Texts())
		}
	}
	// A GPU the fleet does not have reads as zero allocatable with demand beside it.
	if !h.tt.HasText("GPU") {
		t.Errorf("no GPU row; texts %q", h.tt.Texts())
	}
}

func TestCapacityWithoutKarpenterShowsTheClusterOnly(t *testing.T) {
	h := capacityHarness(t, string(capacityapi.IntegrationDenied))
	if !h.tt.HasText("Karpenter view unavailable") || !h.tt.HasText("Nodes") {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	for _, absent := range []string{"NodeClaims", "Demand", "Activity", "1 of 2 ready"} {
		if h.tt.HasText(absent) {
			t.Errorf("%q shown without Karpenter access", absent)
		}
	}
}

func TestCapacityDeniedSaysWhy(t *testing.T) {
	h := capacityHarness(t, "forbidden")
	if !h.tt.HasText("Capacity is not available to you") || !h.tt.HasText("Capacity requires cluster-level node visibility (list nodes)") {
		t.Fatalf("texts %q", h.tt.Texts())
	}
}

func TestCapacityPoolLedger(t *testing.T) {
	h := capacityHarness(t, "")
	h.app.capacityOpenPool("general")
	h.settle()
	for _, want := range []string{"Capacity ledger", "100 cores", "95 cores", "≥ 3 cores", "380 GiB",
		"karpenter.sh/capacity-type In spot, on-demand", "WhenEmptyOrUnderutilized after 1m", "nodes 10%"} {
		if !h.tt.HasText(want) {
			t.Errorf("pool page missing %q; texts %q", want, h.tt.Texts())
		}
	}
	// The pool declares no memory limit: that is "No limit", not zero.
	if !h.tt.HasText("No limit") {
		t.Errorf("memory limit; texts %q", h.tt.Texts())
	}
}

func TestCapacityDemandFromASignal(t *testing.T) {
	h := capacityHarness(t, "")
	h.app.capacityShowDemand(capacityapi.DemandBlocked)
	h.settle()
	if !h.tt.HasText("Deployment ml/trainer") || !h.tt.HasText("0 fit · 2 no · 0 unknown") || !h.tt.HasText("Blocked 2") {
		t.Fatalf("demand; texts %q", h.tt.Texts())
	}
	h.app.capacity.demandSel = 0
	h.settle()
	if !h.tt.HasText("The pool never declares nvidia.com/gpu, so Karpenter cannot launch a node with it") || !h.tt.HasText("Cannot take these pods") {
		t.Errorf("evaluation; texts %q", h.tt.Texts())
	}
}

func TestCapacityActivityKeepsEndedApartFromFailed(t *testing.T) {
	h := capacityHarness(t, "")
	h.app.capacityTab(capTabActivity)
	h.settle()
	for _, want := range []string{"Provision 2 · 1 failed", "Failed", "Ended (cause not recorded)", "gpu-x7 failed to launch"} {
		if !h.tt.HasText(want) {
			t.Errorf("activity missing %q; texts %q", want, h.tt.Texts())
		}
	}
	h.app.capacity.activitySel = 0
	h.settle()
	if !h.tt.HasText("InsufficientInstanceCapacity: no p4d capacity in us-east-1a") {
		t.Errorf("evidence; texts %q", h.tt.Texts())
	}
}

func TestCapacityFormatting(t *testing.T) {
	for _, c := range []struct{ r, q, want string }{
		{"cpu", "3500m", "3.5 cores"}, {"cpu", "64", "64 cores"}, {"memory", "8Gi", "8 GiB"}, {"memory", "16012Mi", "15.6 GiB"}, {"nvidia.com/gpu", "2", "2"},
	} {
		if got := formatQuantity(c.r, c.q); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.r, c.q, got, c.want)
		}
	}
	if got := humanizeCode("configured_limit_pressure"); got != "Configured limit pressure" {
		t.Errorf("humanize %q", got)
	}
	if got := strings.Join(sortedResources([]string{"pods", "memory", "nvidia.com/gpu", "cpu"}), ","); got != "cpu,memory,nvidia.com/gpu,pods" {
		t.Errorf("order %q", got)
	}
}
