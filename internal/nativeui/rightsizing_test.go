package nativeui

import (
	"net/http"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/prometheus"
	"github.com/skyhook-io/radar/pkg/rightsizing"
)

func rsResource(resource string, status rightsizing.DecisionStatus, fit rightsizing.RightsizingFit, cur, rec string, curV, recV float64, reasons ...string) rightsizing.Row {
	r := rightsizing.Row{Resource: resource, Fit: fit, Decision: rightsizing.Decision{Status: status, Reasons: reasons},
		SampleCount: 2016, ExpectedSamples: 2016, Coverage: 1, HPAEvidenceAvailable: true, OOMEvidenceAvailable: true, ThrottleAvailable: true,
		Observed: &rightsizing.ObservedStatistic{Name: map[string]string{"cpu": "P95", "memory": "Max"}[resource], Formatted: "120m"}}
	if cur != "" {
		r.CurrentRequest, r.CurrentRequestValue = ptr(cur), ptr(curV)
	}
	if rec != "" {
		r.RecommendedReq, r.RecommendedRequestValue = ptr(rec), ptr(recV)
	}
	return r
}

func rightsizingFixture() prometheus.RightsizingScanResponse {
	const mi = 1024 * 1024
	none := rightsizing.DecisionNone
	wl := func(kind, ns, name string, replicas int, rows ...rightsizing.Row) prometheus.RightsizingScanWorkload {
		for i := range rows {
			rows[i].Container = name
		}
		return prometheus.RightsizingScanWorkload{Kind: kind, Namespace: ns, Name: name, Replicas: replicas, Rows: rows}
	}
	insufficient := func(resource string) rightsizing.Row {
		r := rsResource(resource, none, rightsizing.FitInsufficientHistory, "", "", 0, 0)
		r.Coverage, r.SampleCount, r.Observed = 0.1, 20, nil
		return r
	}
	scan := prometheus.RightsizingScanResponse{
		State: "complete", ScannedAt: time.Now().Add(-time.Minute), Window: "7d", Source: "radar",
		Coverage: prometheus.RightsizingScanCoverage{WorkloadsDiscovered: 5, WorkloadsEvaluated: 5, WorkloadsWithData: 4},
		Workloads: []prometheus.RightsizingScanWorkload{
			wl("Deployment", "shop", "web", 3,
				rsResource("cpu", rightsizing.DecisionActionable, rightsizing.FitOversized, "500m", "200m", 0.5, 0.2),
				rsResource("memory", none, rightsizing.FitBalanced, "256Mi", "", 256*mi, 0)),
			wl("Deployment", "shop", "api", 2,
				rsResource("cpu", rightsizing.DecisionActionable, rightsizing.FitMissingRequest, "", "100m", 0, 0.1),
				rsResource("memory", rightsizing.DecisionActionable, rightsizing.FitUnderRequested, "128Mi", "256Mi", 128*mi, 256*mi)),
			wl("StatefulSet", "db", "postgres", 1,
				rsResource("cpu", none, rightsizing.FitBalanced, "1", "", 1, 0),
				rsResource("memory", rightsizing.DecisionReview, rightsizing.FitOversized, "4Gi", "2Gi", 4096*mi, 2048*mi, "oom_in_window")),
			wl("Deployment", "shop", "worker", 1, insufficient("cpu"), insufficient("memory")),
			wl("Deployment", "kube-system", "coredns", 2,
				rsResource("cpu", none, rightsizing.FitBalanced, "100m", "", 0.1, 0),
				rsResource("memory", none, rightsizing.FitBalanced, "70Mi", "", 70*mi, 0)),
		},
	}
	scan.ScanID, scan.ScanStatus = "rs_test", "finished"
	scan.Workloads[2].Rows[1].WindowOOMEvidence = true
	return scan
}

func TestRightsizingModel(t *testing.T) {
	scan := rightsizingFixture()
	rows := flattenScan(&scan)
	got := map[string]string{}
	var order []string
	for _, r := range rows {
		got[r.name] = r.class
		order = append(order, r.name)
	}
	want := map[string]string{"web": "reduction", "api": "increase", "postgres": "review", "worker": "need_data", "coredns": "in_range"}
	for name, class := range want {
		if got[name] != class {
			t.Errorf("%s classified %q, want %q", name, got[name], class)
		}
	}
	// Safety review ranks first, then increases, reductions, missing evidence and the rest.
	if want := []string{"postgres", "api", "web", "worker", "coredns"}; !equalStrings(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	for _, r := range rows {
		if r.name == "web" {
			if ch := requestChanges(r.impact.cpuChange, r.impact.memChange); len(ch) != 1 || ch[0] != "−900m CPU requested" {
				t.Errorf("web impact = %v", ch)
			}
			if cell := requestCell(r.cpu, false, ""); cell.primary != "500m → 200m" || cell.secondary != "Reduce request" {
				t.Errorf("web cpu cell = %+v", cell)
			}
		}
		if r.name == "api" {
			if cell := requestCell(r.cpu, false, ""); cell.primary != "Unset → 100m" || cell.secondary != "Add request" {
				t.Errorf("api cpu cell = %+v", cell)
			}
		}
		if r.name == "postgres" && r.review["memory"] != rsReasonText["oom_in_window"] {
			t.Errorf("postgres review = %q", r.review["memory"])
		}
		if r.name == "coredns" && !r.system {
			t.Error("coredns is a system workload")
		}
	}
	counts := classCounts(rows)
	if counts["increase"] != 1 || counts["reduction"] != 1 || counts["review"] != 1 || counts["in_range"] != 1 || counts["need_data"] != 1 {
		t.Errorf("counts = %v", counts)
	}
	if got := rsWarningMessage("cpu_usage_query_failed"); got != "Some CPU usage data could not be queried." {
		t.Errorf("warning = %q", got)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRightsizingScan(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1600, 1200)
	h.app.costTab = 1
	h.app.showPage(pageCost)
	h.settle()
	h.wantTexts("Rightsizing", "Review CPU and memory requests", "Scan visible workloads")

	h.tt.Click("Scan visible workloads")
	h.settle()
	posted := false
	for _, w := range h.api.writes {
		posted = posted || w.method == http.MethodPost && w.path == "/api/prometheus/rightsizing/scan"
	}
	if !posted {
		t.Fatal("the scan was not started")
	}
	h.wantTexts("Increase or add", "Review first", "Reduce requests", "postgres", "api", "web",
		"Unset → 100m", "500m → 200m", "−900m CPU requested", "3 of 4 containers match", "Run again")
	if h.tt.HasText("worker") || h.tt.HasText("coredns") {
		t.Error("the default view lists only recommended actions")
	}

	h.tt.Click("1 container · needs evidence")
	h.settle()
	h.wantTexts("worker", "Not enough history")

	h.app.rsClear()
	h.app.rs.allSystem = true
	h.app.rs.class = "in_range"
	h.settle()
	h.wantTexts("coredns", "No suggested change")

	h.app.rsClear()
	h.settle()
	h.tt.Click("web web")
	h.settle()
	h.wantTexts("WHY THIS CPU GUIDANCE", "Full 7-day history.", "Open workload")
}

func TestRightsizingNeedsMetrics(t *testing.T) {
	h := newHarness(t)
	h.api.promMissing = true
	h.app.costTab = 1
	h.app.showPage(pageCost)
	h.settle()
	h.wantTexts("Metrics history is required", "Check again")
}
