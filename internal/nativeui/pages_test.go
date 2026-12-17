package nativeui

import (
	"strings"
	"testing"
)

func TestHomePageShowsTheSummaryAndOpensProblems(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHome)
	h.settle()
	for _, want := range []string{"Kubernetes v1.31", "nodes, all ready", "2/3", "CrashLoopBackOff", "25%  1 / 4 cpu", "ACTIVE ISSUES"} {
		if !h.tt.HasText(want) {
			t.Errorf("Home lacks %q; texts %q", want, h.tt.Texts())
		}
	}
	if !h.tt.HasText("Not counted for lack of access: secrets") {
		t.Error("a count left out for lack of access is not said")
	}
	if err := h.tt.Click("Pod web-1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.key() != "pods/default/web-1" {
		t.Fatalf("the problem did not open its Pod: %+v", h.app.detail)
	}
	if h.app.page != pageHome {
		t.Error("opening an object left the page")
	}
}

func TestPodOverviewChartsItsMetrics(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.settle()
	mv := h.app.detail.metrics
	if mv == nil || !mv.loaded || len(mv.points) != 2 {
		t.Fatalf("metrics %+v", mv)
	}
	if mv.points[0].CPU != 3e6 || mv.points[1].Memory != 2<<20 {
		t.Errorf("containers not summed per sample: %+v", mv.points)
	}
	if !h.tt.HasText("now 4m") {
		t.Errorf("texts %q", h.tt.Texts())
	}
	h.app.closeDetail()
	if !mv.stopped {
		t.Error("metrics keep refreshing after the object closed")
	}
}

func TestParseTimelineReportsTruncationAndErrors(t *testing.T) {
	b, err := parseTimeline([]byte(`{"id":"1","kind":"Pod","name":"a"}` + "\n" + `{"type":"end","truncated":true}` + "\n"))
	if err != nil || len(b.Events) != 1 || !b.Truncated {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := parseTimeline([]byte(`{"type":"error","error":"store gone"}`)); err == nil || !strings.Contains(err.Error(), "store gone") {
		t.Fatalf("error record: %v", err)
	}
}

func TestLimitsOf(t *testing.T) {
	pod := map[string]any{"spec": map[string]any{"containers": []any{
		map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "500m", "memory": "128Mi"}, "requests": map[string]any{"cpu": "100m"}}},
		map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "1"}}},
	}}}
	l := limitsOf(pod, "Pod")
	if l.CPULimit != 1500 || l.CPURequest != 100 || l.MemLimit != 128<<20 {
		t.Fatalf("%+v", l)
	}
	node := map[string]any{"status": map[string]any{"allocatable": map[string]any{"cpu": "4", "memory": "8Gi"}}}
	if l := limitsOf(node, "Node"); l.CPULimit != 4000 || l.MemLimit != 8<<30 {
		t.Fatalf("%+v", l)
	}
}
