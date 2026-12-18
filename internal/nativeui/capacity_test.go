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
	if state == capacityapi.IntegrationDenied {
		o.Coverage[capacityapi.CoverageNodePools] = capacityapi.NewSourceCoverage(capacityapi.CoverageDenied, capacityapi.CoverageScopeCluster)
	}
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
	case "/api/capacity/pools":
		l := capacityapi.NewPoolListResponse(time.Now())
		l.State = capacityapi.IntegrationAvailable
		for _, n := range []string{"general", "gpu"} {
			ps := capacityapi.NewPoolSummary()
			ps.Resource = pool(n)
			l.Items = append(l.Items, ps)
		}
		write(l)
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
	h.until("capacity overview", func() bool { ov := h.app.capacity.overview; return ov.ok || ov.err != nil })
	h.settle()
	return h
}

func TestCapacityOverviewKeepsEachNumbersCertainty(t *testing.T) {
	h := capacityHarness(t, "")
	h.wantTexts("overview",
		"Capacity overview", "Scheduling capacity ≠ actual usage — how to read these numbers",
		"CAPACITY MANAGERS", "Detection unavailable", "The autoscaler status could not be observed.",
		"2 Karpenter · 1 ready · 1 unready", "4 in Karpenter pools", "2 ready · 1 launched · 1 failed · +1 orphaned",
		"scheduling demand, not usage", "Open Demand →",
		// Requests are a floor; allocatable is exact; pending demand beyond
		// the fleet is a count beside the bar, never part of it.
		"Cluster scheduling capacity", "3.5 cores", "requested", "10 cores", "allocatable", "+14 cores pending", "14 cores", "pending demand",
		"8.00 GiB", "32.0 GiB",
		// A GPU the fleet does not have reads as zero allocatable with its
		// demand beside it.
		"nvidia.com/gpu", "+2 pending",
		"CPU 14 cores", "GPU 2", "Pod slots 7",
		"Operational signals", "Alert", "Pool launches failing", "InsufficientInstanceCapacity ×3", "View activity →",
		"Pending demand blocked", "View demand →", "Inventory outside live pools",
		"1 claim references a deleted NodePool; 1 node is outside Karpenter pools. Both may be intentional.",
		"Node groups", "on-prem", "4/5", "no capacity manager detected", "detection unavailable",
	)
	// Pods are read only where the caller can, so pending is a floor.
	if !h.tt.HasText("≥") {
		t.Errorf("no lower-bound glyph; texts %q", h.tt.Texts())
	}
}

func TestCapacityWithoutKarpenterShowsTheClusterOnly(t *testing.T) {
	h := capacityHarness(t, string(capacityapi.IntegrationDenied))
	h.wantTexts("denied Karpenter",
		"Karpenter view unavailable — your identity cannot list NodePools. The cluster capacity below is derived from nodes and pods only; the NodePool detail, Demand, and Activity screens stay unavailable.",
		"NODES", "Cluster scheduling capacity", "View issues →")
	for _, absent := range []string{"NODECLAIMS", "Operational signals", "Open Demand →"} {
		if h.tt.HasText(absent) {
			t.Errorf("%q shown without Karpenter access", absent)
		}
	}
}

func TestCapacityDeniedSaysWhy(t *testing.T) {
	h := capacityHarness(t, "forbidden")
	h.wantTexts("denied", "Capacity access denied", "Capacity requires cluster-level node visibility (list nodes)", "PERMISSIONS TO REQUEST")
}

func TestCapacityActivityKeepsEndedApartFromFailed(t *testing.T) {
	h := capacityHarness(t, "")
	h.app.capacityShowActivity("")
	h.settle()
	h.until("activity", func() bool { return h.app.capacity.act.page.ok })
	h.settle()
	// The newest episode opens with its evidence; the ended one stays shut
	// and toneless.
	h.wantTexts("activity", "← Capacity", "Activity", "All · 2", "Provision · 2 · 1 failed", "failed", "ended",
		"gpu-x7 failed to launch", "general-a1 deleted before ready", "nodepool/gpu", "inferred",
		"InsufficientInstanceCapacity: no p4d capacity in us-east-1a", "Show provenance ▾")
	h.click("Show provenance ▾")
	h.wantTexts("provenance", "launch_failed", "high")
	h.click("general-a1 deleted before ready")
	h.wantTexts("second episode", "No evidence records were retained for this episode.")
	h.app.capacity.act.search = "p4d"
	h.settle()
	if h.tt.HasText("general-a1 deleted before ready") {
		t.Errorf("search kept an episode that does not match")
	}
}

func TestCapacityPoolLedger(t *testing.T) {
	// The general fixture reports no NodePool coverage, which the page reads
	// as unavailable; the covered pool is capacity_pool_test.go's.
	h := capTestPoolHarness(t, capTestPool(func(p *capacityapi.PoolObservation) {
		p.Ledger.Provisioned = obs(capacityapi.CertaintyExact, "cpu", "95", "memory", "380Gi")
		p.Ledger.ScheduledRequests = obs(capacityapi.CertaintyLowerBound, "cpu", "3", "memory", "6Gi")
	}))
	// The pool declares no memory limit: that is "No limit", not zero.
	h.wantTexts("pool page", "Capacity ledger", "100 cores", "95 cores", "3 cores", "380.0 GiB", "No limit")
	h.click("Configuration")
	h.wantTexts("configuration", "karpenter.sh/capacity-type", "spot, on-demand", "WhenEmptyOrUnderutilized", "1m", "10% · Drifted")
}

func TestCapacityDemandFromASignal(t *testing.T) {
	h := capacityHarness(t, "")
	capTestTall(h)
	h.app.capacityShowDemand(capacityapi.DemandBlocked)
	h.tt.Frame() // the Demand screen starts its own read when first drawn
	h.settle()
	h.wantTexts("demand", "trainer", "Deployment", "Blocked · 2", "0 compatible · 2 incompatible · 0 unknown", "No pool can take this group",
		"— The pool never declares nvidia.com/gpu, so Karpenter cannot launch a node with it (1 of 2 incompatible pools)")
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
