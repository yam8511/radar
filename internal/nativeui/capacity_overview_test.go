package nativeui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/resourcecontext"
	"github.com/skyhook-io/radar/pkg/subject"
)

func capRow(t *testing.T, rows []capSchedRow, r string) capSchedRow {
	t.Helper()
	for _, row := range rows {
		if row.resource == r {
			return row
		}
	}
	t.Fatalf("no %s row in %v", r, rows)
	return capSchedRow{}
}

func strOrNil(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// The cases of schedulingBar.test.ts.
func TestCapSchedulingRows(t *testing.T) {
	ex := capacityapi.CertaintyExact
	lb := capacityapi.CertaintyLowerBound
	t.Run("proportional rows, pod slots left out", func(t *testing.T) {
		rows := capSchedulingRows(&capacityapi.SchedulingCapacity{
			ScheduledRequests: obs(ex, "cpu", "21900m", "memory", "79Gi", "pods", "27"),
			Allocatable:       obs(ex, "cpu", "31200m", "memory", "102Gi", "pods", "220"),
			InFlightCapacity:  obs(ex, "cpu", "4"),
		}, obs(ex, "cpu", "48750m", "memory", "193Gi", "nvidia.com/gpu", "8"))
		var names []string
		for _, r := range rows {
			names = append(names, r.resource)
		}
		if got := strings.Join(names, ","); got != "cpu,memory,nvidia.com/gpu" {
			t.Fatalf("rows %s", got)
		}
		cpu := rows[0]
		if strOrNil(cpu.requested) != "21900m" || strOrNil(cpu.allocatable) != "31200m" || strOrNil(cpu.inFlight) != "4" || strOrNil(cpu.pending) != "48750m" {
			t.Errorf("cpu %+v", cpu)
		}
		if math.Abs(cpu.requestedFraction-21.9/31.2) > 1e-6 || math.Abs(cpu.inFlightFraction-4/31.2) > 1e-6 || cpu.certainty != ex {
			t.Errorf("cpu fractions %+v", cpu)
		}
		gpu := rows[2]
		if strOrNil(gpu.allocatable) != "0" || strOrNil(gpu.requested) != "0" || strOrNil(gpu.pending) != "8" || gpu.hasRequestedFraction || gpu.inFlight != nil {
			t.Errorf("gpu %+v", gpu)
		}
	})
	t.Run("worst present component", func(t *testing.T) {
		rows := capSchedulingRows(&capacityapi.SchedulingCapacity{ScheduledRequests: obs(ex, "cpu", "1"), Allocatable: obs(lb, "cpu", "4")}, obs(ex, "cpu", "0"))
		if rows[0].certainty != lb {
			t.Errorf("certainty %s", rows[0].certainty)
		}
	})
	t.Run("unobserved is unknown, never zero", func(t *testing.T) {
		cpu := capRow(t, capSchedulingRows(&capacityapi.SchedulingCapacity{ScheduledRequests: obs(ex, "cpu", "1")}, nil), "cpu")
		if cpu.allocatable != nil || cpu.pending != nil || cpu.certainty != capacityapi.CertaintyUnknown || cpu.hasRequestedFraction {
			t.Errorf("cpu %+v", cpu)
		}
	})
	t.Run("absent in flight does not degrade", func(t *testing.T) {
		rows := capSchedulingRows(&capacityapi.SchedulingCapacity{ScheduledRequests: obs(ex, "cpu", "1"), Allocatable: obs(ex, "cpu", "4")}, obs(ex))
		if rows[0].inFlight != nil || rows[0].certainty != ex {
			t.Errorf("cpu %+v", rows[0])
		}
	})
	t.Run("rows with no signal are dropped", func(t *testing.T) {
		rows := capSchedulingRows(&capacityapi.SchedulingCapacity{ScheduledRequests: obs(ex, "cpu", "1", "example.com/fpga", "0"), Allocatable: obs(ex, "cpu", "4")}, obs(ex))
		if len(rows) != 1 || rows[0].resource != "cpu" {
			t.Errorf("rows %+v", rows)
		}
	})
	t.Run("empty fleet, no demand", func(t *testing.T) {
		if rows := capSchedulingRows(&capacityapi.SchedulingCapacity{ScheduledRequests: obs(ex), Allocatable: obs(ex)}, obs(ex)); len(rows) != 0 {
			t.Errorf("rows %+v", rows)
		}
	})
	t.Run("negative priority splits only under exact coverage", func(t *testing.T) {
		rows := capSchedulingRows(&capacityapi.SchedulingCapacity{ScheduledRequests: obs(ex, "cpu", "6", "memory", "24Gi"), Allocatable: obs(ex, "cpu", "12", "memory", "48Gi"),
			NegativePriorityRequests: obs(ex, "cpu", "3")}, nil)
		cpu, mem := capRow(t, rows, "cpu"), capRow(t, rows, "memory")
		if strOrNil(cpu.negativePriority) != "3" || cpu.negativeCertainty != ex || math.Abs(cpu.negativeFraction-0.25) > 1e-6 || !cpu.hasNegativeFraction {
			t.Errorf("cpu %+v", cpu)
		}
		if strOrNil(mem.negativePriority) != "0" || mem.hasNegativeFraction {
			t.Errorf("memory %+v", mem)
		}
		for _, s := range []*capacityapi.SchedulingCapacity{
			{ScheduledRequests: obs(lb, "cpu", "6"), Allocatable: obs(ex, "cpu", "12"), NegativePriorityRequests: obs(lb, "cpu", "3")},
			{ScheduledRequests: obs(ex, "cpu", "6"), Allocatable: obs(lb, "cpu", "12"), NegativePriorityRequests: obs(ex, "cpu", "3")},
		} {
			if cpu := capRow(t, capSchedulingRows(s, nil), "cpu"); strOrNil(cpu.negativePriority) != "3" || cpu.hasNegativeFraction {
				t.Errorf("split drawn from a bound: %+v", cpu)
			}
		}
		if cpu := capRow(t, capSchedulingRows(&capacityapi.SchedulingCapacity{ScheduledRequests: obs(ex, "cpu", "6"), Allocatable: obs(ex, "cpu", "12")}, nil), "cpu"); cpu.negativePriority != nil {
			t.Errorf("negative priority without the field: %+v", cpu)
		}
	})
	t.Run("an unparseable quantity is not zero", func(t *testing.T) {
		bad := "not-a-number"
		if capQuantityNumber(&bad) != nil {
			t.Error("parsed a non-quantity")
		}
		for q, want := range map[string]float64{"1Gi": 1 << 30, "3000m": 3, "1k": 1000, "1e3": 1000, "0Gi": 0} {
			if n := capQuantityNumber(&q); n == nil || *n != want {
				t.Errorf("%s: %v", q, n)
			}
		}
	})
	t.Run("rows past the fifth fold only when two or more have no demand", func(t *testing.T) {
		alloc := obs(ex, "cpu", "1", "memory", "1Gi", "a/x", "1", "b/x", "1", "c/x", "1", "d/x", "1", "e/x", "1")
		shown, folded := capSchedFold(capSchedulingRows(&capacityapi.SchedulingCapacity{Allocatable: alloc}, obs(ex, "e/x", "1")))
		if len(shown) != 7 || len(folded) != 0 {
			t.Errorf("shown %d folded %d", len(shown), len(folded))
		}
		shown, folded = capSchedFold(capSchedulingRows(&capacityapi.SchedulingCapacity{Allocatable: alloc}, obs(ex)))
		if len(shown) != 5 || len(folded) != 2 {
			t.Errorf("shown %d folded %d", len(shown), len(folded))
		}
	})
}

func TestCapClaimStages(t *testing.T) {
	if got := capClaimStages(&capacityapi.ClaimLifecycleSummary{Total: 10, Launched: 1, Ready: 8, Failed: 1}, intp(1)); got != "8 ready · 1 launched · 1 failed · +1 orphaned" {
		t.Errorf("stages %q", got)
	}
	if got := capClaimStages(&capacityapi.ClaimLifecycleSummary{}, intp(0)); got != "none yet" {
		t.Errorf("empty %q", got)
	}
	if got := capClaimStages(nil, intp(3)); got != "" {
		t.Errorf("absent %q", got)
	}
}

func capSrc(status capacityapi.CoverageStatus, scope capacityapi.CoverageScope) capacityapi.SourceCoverage {
	return capacityapi.NewSourceCoverage(status, scope)
}

// The cases of coverageCertainty.test.ts.
func TestCapCoverageCertainty(t *testing.T) {
	cl := capacityapi.CoverageScopeCluster
	ptr := func(c capacityapi.SourceCoverage) *capacityapi.SourceCoverage { return &c }
	if got := capCoverageCertainty(ptr(capSrc(capacityapi.CoverageAvailable, cl))); got != capacityapi.CertaintyExact {
		t.Errorf("observed cluster-wide: %s", got)
	}
	for _, c := range []capacityapi.SourceCoverage{capSrc(capacityapi.CoverageAvailable, capacityapi.CoverageScopeExplicitNamespaces), capSrc(capacityapi.CoveragePartial, cl)} {
		if got := capCoverageCertainty(&c); got != capacityapi.CertaintyLowerBound {
			t.Errorf("%+v: %s", c, got)
		}
	}
	for _, st := range []capacityapi.CoverageStatus{capacityapi.CoverageDenied, capacityapi.CoverageSyncing, capacityapi.CoverageUnavailable, capacityapi.CoverageError} {
		if got := capCoverageCertainty(ptr(capSrc(st, cl))); got != capacityapi.CertaintyUnknown {
			t.Errorf("%s: %s", st, got)
		}
	}
	if capCoverageCertainty(nil) != capacityapi.CertaintyUnknown {
		t.Error("unreported coverage is not unknown")
	}

	avail := capSrc(capacityapi.CoverageAvailable, cl)
	if c, _ := capNodeGroupsCertainty(capacityapi.CoverageBySource{"nodes": avail, "nodePools": avail}, capacityapi.IntegrationAvailable); c != capacityapi.CertaintyExact {
		t.Errorf("both observed: %s", c)
	}
	for _, st := range []capacityapi.CoverageStatus{capacityapi.CoverageDenied, capacityapi.CoverageUnavailable, capacityapi.CoverageError, capacityapi.CoverageSyncing} {
		c, tip := capNodeGroupsCertainty(capacityapi.CoverageBySource{"nodes": avail, "nodePools": capSrc(st, cl)}, capacityapi.IntegrationDenied)
		if c != capacityapi.CertaintyLowerBound || !strings.Contains(tip, "lower bound") {
			t.Errorf("hidden NodePools %s: %s %q", st, c, tip)
		}
	}
	if c, _ := capNodeGroupsCertainty(capacityapi.CoverageBySource{"nodes": capSrc(capacityapi.CoverageDenied, cl), "nodePools": capSrc(capacityapi.CoverageDenied, cl)}, capacityapi.IntegrationDenied); c != capacityapi.CertaintyUnknown {
		t.Errorf("nodes unobserved: %s", c)
	}
	if c, _ := capNodeGroupsCertainty(capacityapi.CoverageBySource{"nodes": avail}, capacityapi.IntegrationNotDetected); c != capacityapi.CertaintyExact {
		t.Errorf("no NodePool source: %s", c)
	}
	if c, tip := capNodeGroupsCertainty(capacityapi.CoverageBySource{"nodes": avail, "nodePools": capSrc(capacityapi.CoverageUnavailable, cl)}, capacityapi.IntegrationNotDetected); c != capacityapi.CertaintyExact || strings.Contains(tip, "lower bound") {
		t.Errorf("Karpenter absent: %s %q", c, tip)
	}

	reasoned := func(st capacityapi.CoverageStatus, code string) *capacityapi.SourceCoverage {
		c := capSrc(st, cl)
		c.ReasonCode = code
		return &c
	}
	if got := capAutoscalerDetectionFailure(ptr(capSrc(capacityapi.CoverageDenied, cl))); !strings.Contains(got, "permissions") {
		t.Errorf("denied %q", got)
	}
	for _, code := range []string{"autoscaler_status_cache_scope", "autoscaler_status_cache_unavailable", "autoscaler_status_read_failed", "autoscaler_status_parse_failed"} {
		if capAutoscalerDetectionFailure(reasoned(capacityapi.CoverageUnavailable, code)) == "" {
			t.Errorf("%s reads as observed", code)
		}
	}
	if capAutoscalerDetectionFailure(ptr(capSrc(capacityapi.CoverageError, cl))) == "" {
		t.Error("error reads as observed")
	}
	for _, c := range []*capacityapi.SourceCoverage{reasoned(capacityapi.CoverageUnavailable, "autoscaler_status_not_published"), ptr(avail), nil} {
		if got := capAutoscalerDetectionFailure(c); got != "" {
			t.Errorf("observation read as failure: %q", got)
		}
	}
	np := reasoned(capacityapi.CoverageUnavailable, "autoscaler_status_not_published")
	if got := capAutoscalerNotPublished(np); got != "No cluster-autoscaler-status ConfigMap in kube-system." {
		t.Errorf("not published %q", got)
	}
	np.Namespaces = []string{"autoscaling"}
	if got := capAutoscalerNotPublished(np); got != "No cluster-autoscaler-status ConfigMap in autoscaling." {
		t.Errorf("probed namespace %q", got)
	}
	for _, c := range []*capacityapi.SourceCoverage{reasoned(capacityapi.CoverageUnavailable, "autoscaler_status_read_failed"), ptr(avail), nil} {
		if got := capAutoscalerNotPublished(c); got != "" {
			t.Errorf("other reading %q", got)
		}
	}
}

func TestCapSignalsLinkToTheirDiagnosis(t *testing.T) {
	s := capacityFixture(capacityapi.IntegrationAvailable).Summary
	sigs := capBuildSignals(s)
	if len(sigs) != 3 || sigs[0].title != "Pool launches failing" || sigs[1].title != "Pending demand blocked" || sigs[2].title != "Inventory outside live pools" {
		t.Fatalf("order %+v", sigs)
	}
	if sigs[0].actionLabel != "View activity" || sigs[0].activity == nil || *sigs[0].activity != "gpu" || sigs[0].detail != "InsufficientInstanceCapacity ×3" {
		t.Errorf("launch failures %+v", sigs[0])
	}
	if sigs[1].actionLabel != "View demand" || sigs[1].demand != capacityapi.DemandBlocked || sigs[1].detail != "1 occurrence" {
		t.Errorf("blocked demand %+v", sigs[1])
	}
	s.Actions = []capacityapi.ActionSummary{{Code: "pool_misconfigured", HighestSeverity: "info", Pools: []capacityapi.ResourceIdentity{pool("a"), pool("b"), pool("c"), pool("d")}, Truncated: true}}
	s.OrphanedClaimCount, s.UnpooledNodeCount = nil, nil
	sigs = capBuildSignals(s)
	if len(sigs) != 1 || sigs[0].actionLabel != "Diagnose pool" || sigs[0].pool != "a" || len(sigs[0].subjects) != 3 || sigs[0].detail != "+1+ more" {
		t.Errorf("pool action %+v", sigs)
	}
}

func TestCapScaleDownWords(t *testing.T) {
	zero, two := 0, 2
	w := capScaleDown(&capacityapi.AutoscalerScaleDown{Status: "NoCandidates", Candidates: &zero}, time.Now())
	if w.headline != "No scale-down candidates" || !w.headlineGlyph || w.second != "" {
		t.Errorf("no candidates %+v", w)
	}
	w = capScaleDown(&capacityapi.AutoscalerScaleDown{Status: "CandidatesPresent", Candidates: &two}, time.Now())
	if w.headline != "2 scale-down candidates" || !w.headlineGlyph {
		t.Errorf("present %+v", w)
	}
	w = capScaleDown(&capacityapi.AutoscalerScaleDown{Status: "InProgress"}, time.Now())
	if w.headline != "Scale-down in progress" || w.second != "Candidates: not published" || w.secondCert != capacityapi.CertaintyUnknown {
		t.Errorf("in progress %+v", w)
	}
	g := capacityapi.CapacityGroupSummary{Children: []capacityapi.AutoscalerChildObservation{
		{ID: "a", MinSize: intp(1), Target: intp(3), ScaleDown: &capacityapi.AutoscalerScaleDown{Status: "NoCandidates", Candidates: &zero}},
	}}
	if !capNoScaleDownCandidates(g) {
		t.Error("above minimum with no candidates")
	}
	g.Scaling = []capacityapi.ScalingFact{{Code: "at_min_size"}}
	if capNoScaleDownCandidates(g) {
		t.Error("at minimum says nothing can be removed")
	}
}

func kueueID(kind, name, ns string) capacityapi.ResourceIdentity {
	return capacityapi.ResourceIdentity{Ref: subject.Ref{Group: "kueue.x-k8s.io", Kind: kind, Namespace: ns, Name: name}, APIVersion: "kueue.x-k8s.io/v1beta2"}
}

func TestCapKueueRules(t *testing.T) {
	ex := capacityapi.CertaintyExact
	for o, want := range map[*capacityapi.QuantityObservation]string{
		obs(ex, "nvidia.com/gpu", "64"):               "64 GPUs",
		obs(ex, "nvidia.com/gpu", "1"):                "1 GPU",
		obs(ex, "nvidia.com/mig-3g.40gb", "32"):       "32 MIG 3g.40gb",
		obs(ex, "nvidia.com/gpu", "1600", "cpu", "8"): "1,600 GPUs",
	} {
		if got := capKueueGPU(o); got != want {
			t.Errorf("gpu %v: %q, want %q", o.Resources, got, want)
		}
	}
	if text, gpu := capKueueDemand(obs(ex, "cpu", "2", "memory", "4Gi")); gpu || text == "" {
		t.Errorf("non-GPU demand %q %v", text, gpu)
	}
	complete := &resourceapi.Coverage{Status: resourceapi.CoverageComplete, Scope: resourceapi.Scope{Type: resourceapi.ScopeAllNamespaces}}
	if capKueueCoverageCertainty(complete) != ex {
		t.Error("complete coverage is not exact")
	}
	partial := &resourceapi.Coverage{Status: resourceapi.CoveragePartial, Scope: resourceapi.Scope{Type: resourceapi.ScopeAllNamespaces}}
	if capKueueCoverageCertainty(partial) != capacityapi.CertaintyLowerBound || capKueueCoverageCertainty(nil) != capacityapi.CertaintyUnknown {
		t.Error("partial or absent coverage")
	}
	narrowed := &resourceapi.Coverage{Status: resourceapi.CoverageComplete, Scope: resourceapi.Scope{Type: resourceapi.ScopeAllNamespaces}, NarrowedBy: []resourceapi.Narrowing{resourceapi.NarrowedByUserAccess}}
	if capKueueCoverageCertainty(narrowed) != capacityapi.CertaintyLowerBound {
		t.Error("narrowed coverage is exact")
	}

	k := &capacityapi.KueueAdmissionOverview{}
	if capKueueQueueMissing(kueueID("LocalQueue", "seen", "ml"), k, "local_queue_missing") {
		t.Error("a LocalQueue Radar observed reads as missing")
	}
	if capKueueQueueMissing(kueueID("ClusterQueue", "cq", ""), k, "") {
		t.Error("a ClusterQueue is never missing")
	}
	bare := capacityapi.ResourceIdentity{Ref: subject.Ref{Kind: "LocalQueue", Namespace: "ml", Name: "q"}}
	if !capKueueQueueMissing(bare, k, "") {
		t.Error("an unresolved LocalQueue with every namespace read")
	}
	k.SubmissionUnresolved = &resourceapi.NameSet{Count: 1, Names: []string{"ml"}}
	if capKueueQueueMissing(bare, k, "") {
		t.Error("missing in a namespace whose LocalQueues were not read")
	}
	k.SubmissionUnresolved = &resourceapi.NameSet{Count: 2, Names: []string{"other"}}
	if capKueueQueueMissing(bare, k, "") {
		t.Error("missing while the unread set is not fully named")
	}
	k.LocalQueuesError = &resourceapi.ReadError{Error: "forbidden"}
	if capKueueQueueMissing(bare, k, "") {
		t.Error("missing while LocalQueues could not be read")
	}
	if !strings.HasPrefix(capKueueUnresolvedQueues(k), "LocalQueues could not be read (forbidden)") {
		t.Errorf("notice %q", capKueueUnresolvedQueues(k))
	}

	w := capacityapi.KueueAdmissionWorkload{Admission: resourcecontext.KueueAdmissionState{State: "admission_check_rejected",
		Blocker: &resourcecontext.KueueAdmissionFact{Code: "admission_check_rejected", Source: "admission_check", Name: "prov-check", Message: "provisioning request failed"}}}
	if got := capKueueFactDetail(w, true); got != "prov-check: provisioning request failed" {
		t.Errorf("rejection detail %q", got)
	}
}
