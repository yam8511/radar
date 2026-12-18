package nativeui

import (
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/resourcecontext"
)

// capKueueFixture is the web test's sampleOverview: two reasons awaiting,
// one rejection, two deactivated, admitted Workloads still Pending.
func capKueueFixture() *capacityapi.KueueAdmissionOverview {
	ex := capacityapi.CertaintyExact
	bucket := func(state, attention string, count int, queue string) capacityapi.KueueReasonBucket {
		return capacityapi.KueueReasonBucket{State: resourcecontext.KueueAdmissionCode(state), Attention: resourcecontext.KueueAttention(attention), Count: count,
			Queues: []capacityapi.ResourceIdentity{kueueID("ClusterQueue", queue, "")}, QueuesMeta: capacityapi.BoundedResultMeta{Total: 1, Returned: 1}}
	}
	quota := bucket("insufficient_quota", "waiting", 2, "demo-gpu-training")
	quota.SampleMessage = "insufficient unused quota for nvidia.com/gpu"
	quota.DeclaredDemand = obs(ex, "nvidia.com/gpu", "16", "cpu", "8")
	checks := bucket("admission_checks_pending", "waiting", 1, "gpu-night-819-busy")
	checks.ReservedQuota = obs(ex, "nvidia.com/gpu", "4", "cpu", "2")
	created := time.Now().Add(-2 * time.Hour)
	lq := kueueID("LocalQueue", "gpu-training", "ml-research")
	cq := kueueID("ClusterQueue", "demo-gpu-training", "")
	return &capacityapi.KueueAdmissionOverview{
		WorkloadsCoverage: &resourceapi.Coverage{Status: resourceapi.CoverageComplete, Scope: resourceapi.Scope{Type: resourceapi.ScopeAllNamespaces}},
		Awaiting: &capacityapi.KueueAwaitingSummary{Certainty: ex, Count: 3, QuotaReservedCount: 1,
			DeclaredDemand: obs(ex, "nvidia.com/gpu", "16", "cpu", "8"), ReservedQuota: obs(ex, "nvidia.com/gpu", "4", "cpu", "2"),
			ByReason: []capacityapi.KueueReasonBucket{quota, checks},
			Workloads: []capacityapi.KueueAdmissionWorkload{{Workload: kueueID("Workload", "job-eval-1", "ml-research"),
				Admission: resourcecontext.KueueAdmissionState{State: "insufficient_quota", Attention: "waiting",
					Blocker: &resourcecontext.KueueAdmissionFact{Code: "insufficient_quota", Source: "condition", Name: "QuotaReserved", Reason: "Pending", Message: "insufficient unused quota for nvidia.com/gpu"}},
				LocalQueue: &lq, ClusterQueue: &cq, DeclaredDemand: obs(ex, "nvidia.com/gpu", "8"), CreatedAt: &created}},
			WorkloadsMeta: capacityapi.BoundedResultMeta{Total: 3, Returned: 1, Truncated: true}},
		Rejected: &capacityapi.KueueSeparatedWorkloadsSummary{Certainty: ex, Count: 1,
			ByReason: []capacityapi.KueueReasonBucket{bucket("admission_check_rejected", "action_needed", 1, "gpu-night-819-busy")},
			Workloads: []capacityapi.KueueAdmissionWorkload{{Workload: kueueID("Workload", "job-rejected-1", "gpu-night-819-busy"),
				Admission: resourcecontext.KueueAdmissionState{State: "admission_check_rejected", Attention: "action_needed",
					Blocker: &resourcecontext.KueueAdmissionFact{Code: "admission_check_rejected", Source: "admission_check", Name: "prov-check", Reason: "Rejected", Message: "provisioning request failed"}}}},
			WorkloadsMeta: capacityapi.BoundedResultMeta{Total: 1, Returned: 1}},
		Deactivated: &capacityapi.KueueSeparatedWorkloadsSummary{Certainty: ex, Count: 2,
			ByReason:  []capacityapi.KueueReasonBucket{bucket("deactivated", "paused", 1, "gpu-night-819-lifecycle"), bucket("deactivated_by_kueue", "action_needed", 1, "gpu-night-819-busy")},
			Workloads: []capacityapi.KueueAdmissionWorkload{}},
		AdmittedWithPendingPods: &capacityapi.KueueAdmittedPendingPodsSummary{Certainty: ex, WorkloadCount: 1, PendingPodCount: 2,
			PendingPodRequests: obs(ex, "nvidia.com/gpu", "2"),
			Workloads:          []capacityapi.KueueAdmittedPendingWorkload{{Workload: kueueID("Workload", "job-admitted-1", "ml-research"), PendingPodCount: 2, PodsReadyStatus: "False"}},
			WorkloadsMeta:      capacityapi.BoundedResultMeta{Total: 1, Returned: 1}},
	}
}

func TestCapacityKueueKeepsDemandApart(t *testing.T) {
	h := newHarness(t)
	o := capacityFixture(capacityapi.IntegrationAvailable)
	o.KueueAdmission = capKueueFixture()
	h.route("/api/capacity", o)
	h.app.showPage(pageCapacity)
	h.settle()
	h.until("overview", func() bool { return h.app.capacity.overview.ok })
	h.settle()
	h.wantTexts("kueue tile", "AWAITING ADMISSION", "Kueue · 16 GPUs declared", "Inspect queues ↓")
	h.wantTexts("kueue card", "Kueue admission", "3 awaiting", "16 GPUs", "4 GPUs", "Waiting for quota", "Waiting for admission checks",
		"demo-gpu-training", "Not waiting (doesn't add demand)", "1 AdmissionCheck rejected", "2 deactivated / on hold",
		"Admitted, Pods pending: 1 Workload · 2 Pending Pods", "Already counted in Pending pods above — not added to Kueue awaiting demand",
		"Inspect awaiting Workloads (1 of 3)")
	h.click("Not waiting (doesn't add demand)")
	h.wantTexts("not waiting", "AdmissionCheck rejected (1)", "job-rejected-1", "prov-check: provisioning request failed", "Admission check rejected")
	h.click("Inspect awaiting Workloads (1 of 3)")
	h.wantTexts("awaiting workloads", "job-eval-1", "ml-research", "gpu-training", "8 GPUs", "2h ago")
	// The footer sits below the fold of the test window.
	h.app.capacity.kueue.admitted = true
	h.settle()
	h.wantTexts("admitted", "job-admitted-1", "PodsReady=False", "Pending Pod requests (subset of Pending pods):")

	// Unreadable Workloads say so; they never read as none.
	o.KueueAdmission = &capacityapi.KueueAdmissionOverview{WorkloadsError: &resourceapi.ReadError{Error: "insufficient permissions to list workloads"}}
	h.route("/api/capacity", o)
	h.click("Refresh now")
	h.until("refetch", func() bool { return h.app.capacity.overview.data.KueueAdmission.WorkloadsError != nil })
	h.settle()
	h.wantTexts("kueue unavailable", "Kueue Workloads unavailable — insufficient permissions to list workloads Absence of data is not zero.",
		"Workloads unavailable — not zero", "Unavailable")
}

func TestCapacityOverviewLinksAndExplain(t *testing.T) {
	h := capacityHarness(t, "")
	h.click("Scheduling capacity ≠ actual usage — how to read these numbers")
	h.wantTexts("explain", "How to read these numbers", "Configured limit", "Negative-priority requests", "In flight")
	h.click("Close")
	if h.tt.HasText("How to read these numbers") {
		t.Fatal("dialog stayed open")
	}
	// Launch failures in one pool open Activity filtered to it.
	h.click("View activity →")
	if v := h.app.capacity; v.screen != capTabActivity || v.act.f.pool != "gpu" {
		t.Fatalf("activity link: screen %q pool %q", v.screen, v.act.f.pool)
	}
	h.click("← Capacity")
	h.click("View demand →")
	if v := h.app.capacity; v.screen != capTabDemand || v.demandState != string(capacityapi.DemandBlocked) {
		t.Fatalf("demand link: screen %q state %q", v.screen, v.demandState)
	}
	if got := h.app.capacityTitle(); got != "Capacity Demand" {
		t.Errorf("title %q", got)
	}
}

func TestCapacityNotDetectedStillShowsTheCluster(t *testing.T) {
	h := capacityHarness(t, string(capacityapi.IntegrationNotDetected))
	h.wantTexts("not detected", "Capacity overview", "Cluster scheduling capacity", "on-prem", "View issues →")
	if h.tt.HasText("Operational signals") || h.tt.HasText("Karpenter not detected") {
		t.Errorf("Karpenter screens on a cluster without it; texts %q", h.tt.Texts())
	}
}
