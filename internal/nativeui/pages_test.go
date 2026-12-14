package nativeui

import (
	"strings"
	"testing"
	"time"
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

func TestTopologyPageDrawsAndSwitchesView(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageTopology)
	h.settle()
	if !h.tt.HasText("2 objects · 1 links") {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	h.app.topo.viewTab = 0
	if err := h.tt.Click("Traffic"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.api.mu.Lock()
	views := strings.Join(h.api.topoViews, ",")
	h.api.mu.Unlock()
	if views != "resources,traffic" {
		t.Fatalf("views read: %s", views)
	}
	if err := h.tt.Click("Deployment default/web"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.item.Kind != "Deployment" {
		t.Fatalf("node did not open: %+v", h.app.detail)
	}
}

func TestTimelinePageListsAndFiltersEvents(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageTimeline)
	h.settle()
	if !h.tt.HasText("2 events in the last 1h") || !h.tt.HasText("back-off restarting") {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	h.app.tl.filter = filterProblems
	if got := len(h.app.tl.shown()); got != 1 {
		t.Fatalf("problems only shows %d events", got)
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

func TestLayoutTopology(t *testing.T) {
	n := func(id, kind, name string) TopoNode {
		return TopoNode{ID: id, Kind: kind, Name: name, Data: map[string]any{"namespace": "default"}}
	}
	topo := Topology{
		Nodes: []TopoNode{
			n("svc", "Service", "web"), n("dep", "Deployment", "web"), n("rs", "ReplicaSet", "web-1"),
			n("pod", "Pod", "web-1-a"), n("cm", "ConfigMap", "lonely"),
		},
		Edges: []TopoEdge{
			{Source: "dep", Target: "rs", Type: "manages"},
			{Source: "rs", Target: "pod", Type: "manages"},
			{Source: "svc", Target: "pod", Type: "exposes"},
			{Source: "dep", Target: "pod", Type: "manages", SkipIfKindVisible: "ReplicaSet"},
			{Source: "pod", Target: "dep", Type: "uses"}, // a cycle
			{Source: "dep", Target: "gone", Type: "uses"},
		},
	}
	l := LayoutTopology(topo)
	if len(l.Edges) != 4 {
		t.Fatalf("edges drawn %d: %+v", len(l.Edges), l.Edges)
	}
	col := func(id string) int { return int(l.Pos[id].X / (topoNodeW + topoColGap)) }
	if col("dep") != 0 || col("rs") != 1 || col("pod") != 2 {
		t.Errorf("columns dep %d rs %d pod %d", col("dep"), col("rs"), col("pod"))
	}
	if l.Pos["cm"].Y <= l.Pos["pod"].Y {
		t.Error("an unrelated object is not stacked below the group")
	}
	if l.W <= 0 || l.H <= 0 {
		t.Errorf("size %vx%v", l.W, l.H)
	}
}

func TestTimelineLanesPutProblemsFirst(t *testing.T) {
	now := time.Now()
	evs := []TimelineEvent{
		{Kind: "Pod", Name: "a", EventType: "update", Timestamp: now},
		{Kind: "Pod", Name: "b", EventType: "Warning", Timestamp: now.Add(-time.Hour)},
		{Kind: "Pod", Name: "c", EventType: "add", Timestamp: now.Add(-time.Minute)},
	}
	lanes, more := timelineLanes(evs, 2)
	if more != 1 || lanes[0].Name != "b" || lanes[1].Name != "a" {
		t.Fatalf("lanes %+v more %d", lanes, more)
	}
}

func TestParseTimelineReportsTruncationAndErrors(t *testing.T) {
	evs, trunc, err := parseTimeline([]byte(`{"id":"1","kind":"Pod","name":"a"}` + "\n" + `{"type":"end","truncated":true}` + "\n"))
	if err != nil || len(evs) != 1 || !trunc {
		t.Fatalf("%v %v %v", evs, trunc, err)
	}
	if _, _, err := parseTimeline([]byte(`{"type":"error","error":"store gone"}`)); err == nil || !strings.Contains(err.Error(), "store gone") {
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

func TestLayoutTopologyKeepsNamespacesApart(t *testing.T) {
	n := func(id, ns string) TopoNode {
		return TopoNode{ID: id, Kind: "Service", Name: id, Data: map[string]any{"namespace": ns}}
	}
	topo := Topology{
		Nodes: []TopoNode{n("gw", ""), n("a", "alpha"), n("b", "beta")},
		Edges: []TopoEdge{{Source: "gw", Target: "a", Type: "routes-to"}, {Source: "gw", Target: "b", Type: "routes-to"}},
	}
	l := LayoutTopology(topo)
	var titles []string
	for _, b := range l.Blocks {
		titles = append(titles, b.Title)
	}
	if strings.Join(titles, ",") != "alpha,beta,Cluster-scoped" {
		t.Fatalf("blocks %v", titles)
	}
	if !(l.Pos["a"].Y < l.Pos["b"].Y && l.Pos["b"].Y < l.Pos["gw"].Y) {
		t.Fatalf("positions %+v", l.Pos)
	}
	if len(l.Edges) != 2 {
		t.Fatalf("links across namespaces are not drawn: %d", len(l.Edges))
	}
}

func TestTopologyFiltersHideKinds(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageTopology)
	h.settle()
	if err := h.tt.Click("Hide All"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if len(h.app.topo.layout.Pos) != 0 || !h.tt.HasText("Showing 0 of 2 resources") {
		t.Fatalf("hide all left %d drawn; texts %q", len(h.app.topo.layout.Pos), h.tt.Texts())
	}
	if err := h.tt.Click("Show All"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if len(h.app.topo.layout.Pos) != 2 {
		t.Fatalf("show all drew %d", len(h.app.topo.layout.Pos))
	}
}
