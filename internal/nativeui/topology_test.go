package nativeui

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func topoNodeOf(kind, ns, name, status string, data map[string]any) TopoNode {
	if data == nil {
		data = map[string]any{}
	}
	if ns != "" {
		data["namespace"] = ns
	}
	return TopoNode{ID: strings.ToLower(kind) + "/" + ns + "/" + name, Kind: kind, Name: name, Status: status, Data: data}
}

// sampleTopology is two namespaces with a request path, a workload that
// fails, a group of Pods and a Rollout that waits for approval.
func sampleTopology() Topology {
	pods := []any{}
	for i := range 3 {
		pods = append(pods, map[string]any{"name": fmt.Sprintf("web-%d", i), "namespace": "shop", "phase": "Running"})
	}
	ing := topoNodeOf("Ingress", "shop", "front", "healthy", nil)
	svc := topoNodeOf("Service", "shop", "web", "healthy", nil)
	dep := topoNodeOf("Deployment", "shop", "web", "healthy", nil)
	rs := topoNodeOf("ReplicaSet", "shop", "web-abc", "healthy", nil)
	pg := topoNodeOf("PodGroup", "shop", "web-pods", "healthy", map[string]any{"pods": pods, "podCount": 3.0})
	cm := topoNodeOf("ConfigMap", "shop", "web-config", "unknown", nil)
	db := topoNodeOf("StatefulSet", "data", "db", "unhealthy", nil)
	ro := topoNodeOf("Rollout", "data", "api", "degraded", map[string]any{"awaiting": map[string]any{"label": "Waiting for approval", "detail": "Step 2 of 4", "gate": "step-1"}})
	net := TopoNode{ID: "internet", Kind: "Internet", Name: "Internet", Status: "healthy", Data: map[string]any{}}
	return Topology{
		Nodes: []TopoNode{net, ing, svc, dep, rs, pg, cm, db, ro},
		Edges: []TopoEdge{
			{Source: net.ID, Target: ing.ID, Type: "routes-to"},
			{Source: ing.ID, Target: svc.ID, Type: "routes-to"},
			{Source: svc.ID, Target: dep.ID, Type: "exposes"},
			{Source: dep.ID, Target: rs.ID, Type: "manages"},
			{Source: rs.ID, Target: pg.ID, Type: "manages"},
			{Source: dep.ID, Target: pg.ID, Type: "manages", SkipIfKindVisible: "ReplicaSet"},
			{Source: cm.ID, Target: dep.ID, Type: "configures", Label: "env"},
			{Source: dep.ID, Target: db.ID, Type: "references"},
		},
	}
}

func topoHarness(t *testing.T, topo any) *harness {
	h := newHarness(t)
	h.tt.SetSize(1500, 900)
	h.route("/api/topology", topo)
	h.app.setKind(pageTopology)
	h.settle()
	return h
}

func TestTopologyDrawsItsObjectsAndOpensOne(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageTopology)
	h.settle()
	h.wantTexts("topology", "Showing 2 of 2 resources", "Auto-updating")
	h.click("Network Flow (config)")
	h.api.mu.Lock()
	views := strings.Join(h.api.topoViews, ",")
	h.api.mu.Unlock()
	if views != "resources,traffic" {
		t.Fatalf("views read: %s", views)
	}
	h.click("Deployment default/web")
	if h.app.detail == nil || h.app.detail.item.Kind != "Deployment" {
		t.Fatalf("node did not open: %+v", h.app.detail)
	}
	if h.app.topoSelected() == "" {
		t.Error("the open object is not marked in the drawing")
	}
}

func TestTopologyFilters(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	// ReplicaSets start hidden, and the edge past them shows instead.
	h.wantTexts("topology", "Showing 7 of 8 resources · 1 filtered")
	edge := func(src, dst string) bool {
		for _, e := range h.app.topo.scene.edges {
			if e.Source == src && e.Target == dst {
				return true
			}
		}
		return false
	}
	dep, pods := "deployment/shop/web", "podgroup/shop/web-pods"
	if !edge(dep, pods) {
		t.Error("the shortcut past the hidden ReplicaSet is missing")
	}
	h.click("ReplicaSet")
	h.wantTexts("topology", "Showing 8 of 8 resources")
	if edge(dep, pods) || !edge(dep, "replicaset/shop/web-abc") {
		t.Error("the shortcut is drawn beside the path it stands for")
	}
	h.click("Hide All")
	h.wantTexts("topology", "Showing 0 of 8 resources · 8 filtered")
	h.click("Show All")
	h.wantTexts("topology", "Showing 8 of 8 resources")
	h.click("Hide filters")
	h.wantNoTexts("topology", "Show All")
	h.click("Hide Service")
	if !h.app.topo.hidden["Service"] {
		t.Error("the rail did not hide the kind")
	}
}

func TestTopologyGroupLevels(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	tv := h.app.topo
	if len(tv.scene.groups) < 2 {
		t.Fatalf("groups %+v", tv.scene.groups)
	}
	h.click("Collapse all groups")
	for _, g := range tv.scene.groups {
		if !g.bare && g.level != levelChip {
			t.Errorf("group %s stayed at %s", g.key, g.level)
		}
	}
	h.click("Full topology shop")
	if tv.level("shop") != levelFull || tv.level("data") != levelChip {
		t.Errorf("levels shop %s data %s", tv.level("shop"), tv.level("data"))
	}
	h.click("All workload cards")
	h.wantTexts("topology", "DEPLOYMENT", "STATEFULSET")
	h.click("StatefulSet data/db")
	if h.app.detail == nil || h.app.detail.name != "db" {
		t.Fatalf("a workload card did not open its object: %+v", h.app.detail)
	}
}

func TestTopologyStartsCollapsedWithManyNamespaces(t *testing.T) {
	var topo Topology
	for i := range topoChipsAbove + 1 {
		topo.Nodes = append(topo.Nodes, topoNodeOf("Service", fmt.Sprintf("ns-%d", i), "svc", "healthy", nil))
	}
	h := topoHarness(t, topo)
	for _, g := range h.app.topo.scene.groups {
		if g.level != levelChip {
			t.Fatalf("group %s starts at %s", g.key, g.level)
		}
	}
	h.click("Search topology")
	h.app.topo.search.query = "ns-3"
	h.settle()
	h.click("Service ns-3/svc")
	if got := h.app.topo.level("ns-3"); got != levelFull {
		t.Errorf("the group of the object found is %s", got)
	}
}

func TestTopologyPodGroupExpandsAndCollapses(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	tv := h.app.topo
	tv.focusNode = "podgroup/shop/web-pods"
	h.settle()
	count := func() (n int) {
		for _, x := range tv.scene.nodes {
			if x.Kind == "Pod" {
				n++
			}
		}
		return n
	}
	h.click("Expand to show individual pods")
	if count() != 3 {
		t.Fatalf("%d Pods drawn", count())
	}
	if h.app.detail != nil {
		t.Error("the button in the card also opened the card")
	}
	h.app.togglePodGroup(h.app.topo, "podgroup/shop/web-pods")
	if count() != 0 {
		t.Errorf("%d Pods left", count())
	}
}

func TestTopologyPauseHoldsTheDrawing(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	h.click("Pause live updates")
	h.route("/api/topology", Topology{Nodes: []TopoNode{topoNodeOf("Service", "shop", "only", "healthy", nil)}})
	h.app.loadTopology()
	h.settle()
	h.wantTexts("topology", "Paused · changes waiting", "Showing 7 of 8 resources · 1 filtered")
	h.click("Resume live updates")
	h.wantTexts("topology", "Auto-updating", "Showing 1 of 1 resource")
}

func TestTopologySearchSaysWhatTheViewHides(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	h.app.topo.openSearch()
	h.app.topo.search.query = "web-abc"
	h.settle()
	h.wantTexts("topology", `No resources found for "web-abc" in Resources`, "1 match is hidden by the current view (Resources). Switch view to see them.")
}

func TestTopologyPromotesTheGateShown(t *testing.T) {
	topo := sampleTopology()
	h := newHarness(t)
	h.tt.SetSize(1500, 900)
	h.route("/api/topology", topo)
	h.route("/api/rollouts/data/api/capabilities", map[string]any{"promote": true})
	h.api.mu.Lock()
	h.api.answers = map[string]func(string) (int, any){
		"POST /api/rollouts/data/api/promote": func(string) (int, any) { return http.StatusOK, map[string]any{} },
	}
	h.api.mu.Unlock()
	h.app.setKind(pageTopology)
	h.settle()
	h.app.topo.focusNode = "rollout/data/api"
	h.settle()
	h.click("Promote api")
	h.wantTexts("topology", "Promote api?", "Waiting for approval · Step 2 of 4")
	h.click("Promote")
	posts := h.postsOf("/api/rollouts/data/api/promote")
	if len(posts) != 1 || !strings.Contains(fmt.Sprint(posts[0]), "step-1") {
		t.Fatalf("posts %v", posts)
	}
	h.until("the dialog to close", func() bool { return !h.app.topo.promote.open })
	h.settle()
	h.wantNoTexts("topology", "Promote api?")
}

func TestTopologyLargeClusterAsksForANamespace(t *testing.T) {
	h := topoHarness(t, Topology{RequiresNamespaceFilter: true})
	h.wantTexts("topology", "Large Cluster Detected")
	h.wantNoTexts("topology", "Network Flow (config)")
}

func TestTopologyWarnings(t *testing.T) {
	topo := sampleTopology()
	topo.Warnings = []string{"Secrets: RBAC not granted", "Nodes: RBAC not granted"}
	h := topoHarness(t, topo)
	h.wantTexts("topology", "Limited Access:", "2 resource types not accessible due to RBAC restrictions.")
	h.click("Show details (2)")
	h.wantTexts("topology", "RBAC restrictions:", "Nodes: RBAC not granted")
}

func TestTopologyReadFailureKeepsTheDrawing(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	h.route("/api/topology", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"cache is gone"}`)
	})
	h.app.loadTopology()
	h.settle()
	h.wantTexts("topology", "Could not update")
	if len(h.app.topo.scene.nodes) == 0 {
		t.Error("a failed update took the drawing away")
	}
}

func TestLayLayersPutsSuccessorsToTheRight(t *testing.T) {
	size := topoPoint{100, 40}
	l := layLayers([]topoPoint{size, size, size, size, size}, [][2]int{{0, 1}, {1, 2}, {0, 2}, {2, 0}}, 20, 60)
	if !(l.pos[0].X < l.pos[1].X && l.pos[1].X < l.pos[2].X) {
		t.Errorf("positions %+v", l.pos)
	}
	for i := range l.pos {
		for j := range i {
			a := ui.Rect{X: l.pos[i].X, Y: l.pos[i].Y, W: size.X, H: size.Y}
			b := ui.Rect{X: l.pos[j].X, Y: l.pos[j].Y, W: size.X, H: size.Y}
			if overlaps(a, b) {
				t.Errorf("%d and %d overlap: %+v %+v", i, j, a, b)
			}
		}
	}
}

func TestEdgesBetweenGroupsStayClearOfOtherCards(t *testing.T) {
	topo := sampleTopology()
	s := buildScene(topo.Nodes, topo.Edges, sceneOptions{view: topoResources, mode: groupNamespace, level: func(string) topoLevel { return levelFull }})
	for _, e := range s.edges {
		for i := 1; i < len(e.pts); i++ {
			a, b := e.pts[i-1], e.pts[i]
			seg := ui.Rect{X: min(a.X, b.X), Y: min(a.Y, b.Y), W: max(a.X, b.X) - min(a.X, b.X), H: max(a.Y, b.Y) - min(a.Y, b.Y)}
			for _, n := range s.nodes {
				if n.ID != e.Source && n.ID != e.Target && overlaps(seg, n.rect) {
					t.Errorf("the edge %s to %s runs behind %s", e.Source, e.Target, n.ID)
				}
			}
		}
	}
}

func TestSceneKeepsCardsApart(t *testing.T) {
	topo := sampleTopology()
	for _, view := range []string{topoResources, topoTraffic} {
		for _, level := range []topoLevel{levelChip, levelCards, levelFull} {
			s := buildScene(topo.Nodes, topo.Edges, sceneOptions{view: view, mode: groupNamespace, level: func(string) topoLevel { return level }})
			var rects []ui.Rect
			for _, n := range s.nodes {
				rects = append(rects, n.rect)
			}
			for i := range rects {
				for j := range i {
					if overlaps(rects[i], rects[j]) {
						t.Errorf("%s %s: %s overlaps %s", view, level, s.nodes[i].ID, s.nodes[j].ID)
					}
				}
			}
			for i := range s.groups {
				for j := range i {
					if overlaps(s.groups[i].rect, s.groups[j].rect) {
						t.Errorf("%s %s: groups %s and %s overlap", view, level, s.groups[i].key, s.groups[j].key)
					}
				}
			}
			for _, e := range s.edges {
				if len(e.pts) < 2 {
					t.Errorf("%s %s: edge %s to %s has no line", view, level, e.Source, e.Target)
				}
			}
		}
	}
}

func TestTopologyExports(t *testing.T) {
	topo := sampleTopology()
	topo.Nodes[3].Name = `web <"&'> é`
	h := topoHarness(t, topo)
	var name, text string
	h.app.SaveText = func(n, s string) (string, error) { name, text = n, s; return "C:/out/" + n, nil }
	h.settle()
	export := func(format string) {
		t.Helper()
		h.click("Export graph")
		h.app.topo.export.name = "graph"
		h.click(format)
		h.click("Export")
		h.until("the export", func() bool { return !h.app.topo.export.open })
		if h.app.topo.export.err != nil {
			t.Fatal(h.app.topo.export.err)
		}
	}
	wellFormed := func() {
		t.Helper()
		for d := xml.NewDecoder(strings.NewReader(text)); ; {
			if _, err := d.Token(); errors.Is(err, io.EOF) {
				return
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}

	export("SVG")
	wellFormed()
	if name != "graph.svg" || !strings.Contains(text, "web &lt;&quot;&amp;&apos;&gt; é") || !strings.Contains(text, "marker-end") {
		t.Errorf("%s: %.400s", name, text)
	}
	export("draw.io")
	wellFormed()
	if name != "graph.drawio" || !strings.Contains(text, "prIcon=deploy;") || !strings.Contains(text, `edge="1"`) {
		t.Errorf("%s: %.400s", name, text)
	}
	export("PNG")
	img, err := png.Decode(bytes.NewReader([]byte(text)))
	if err != nil {
		t.Fatal(err)
	}
	if w, ht := h.app.topo.exportSize(); img.Bounds().Dx() != w || img.Bounds().Dy() != ht {
		t.Errorf("picture is %v, said %dx%d", img.Bounds(), w, ht)
	}
}

func TestTopologyExportFailureIsShown(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	h.app.SaveText = func(string, string) (string, error) { return "", errors.New("disk is full") }
	h.settle()
	h.click("Export graph")
	h.click("Export")
	h.until("the failure", func() bool { return h.app.topo.export.err != nil })
	h.settle()
	h.wantTexts("topology", "Could not export the graph", "disk is full")
}

func TestTopologyActivity(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	for _, tc := range []struct {
		name string
		data string
		want activityKind
	}{
		{"none", `{}`, activityNone},
		{"awaiting", `{"awaiting":{"label":"Waiting","gate":"g"}}`, activityAwaiting},
		{"in flight", `{"inFlight":{"since":"` + at(-time.Minute) + `"}}`, activityWorking},
		{"asked just now", `{"inFlight":{"requested":true,"requestedAt":"` + at(-time.Minute) + `"}}`, activityWorking},
		{"asked long ago", `{"inFlight":{"requested":true,"requestedAt":"` + at(-time.Hour) + `"}}`, activityUnanswered},
		{"stalled", `{"rollout":{"label":"x","phase":"stalled"}}`, activityBlocked},
		{"paused", `{"rollout":{"label":"x","phase":"paused","active":true}}`, activityHolding},
		{"settled", `{"rollout":{"label":"x","phase":"paused"}}`, activityNone},
	} {
		var data map[string]any
		if err := json.Unmarshal([]byte(tc.data), &data); err != nil {
			t.Fatal(err)
		}
		if got := topoActivity(TopoNode{Data: data}, now).kind; got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTopologyPansAndZooms(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	tv := h.app.topo
	was := tv.cam
	h.tt.Wheel(900, 600, 0, 120)
	h.settle()
	if tv.cam.Z == was.Z {
		t.Error("the wheel did not zoom")
	}
	h.tt.Key(0, ui.KeyF)
	h.settle()
	if tv.cam != was {
		t.Errorf("fit gave %+v, want %+v", tv.cam, was)
	}
	// A drag moves the drawing, wherever it starts, and opens nothing.
	card, ok := h.tt.Access("Deployment shop/web")
	if !ok {
		t.Fatal("the card is not drawn")
	}
	b := card.Bounds
	for _, at := range []topoPoint{{b.X + b.W/2, b.Y + b.H/2}, {620, 780}} {
		from := tv.cam
		h.tt.Press(at.X, at.Y)
		h.tt.Move(at.X-30, at.Y-20)
		h.tt.Move(at.X-60, at.Y-40)
		h.tt.Release(at.X-60, at.Y-40)
		h.settle()
		if dx, dy := tv.cam.X-from.X, tv.cam.Y-from.Y; dx > -50 || dy > -30 {
			t.Errorf("a drag from %+v moved the drawing by %v, %v", at, dx, dy)
		}
	}
	if h.app.detail != nil {
		t.Error("a drag opened the card it started on")
	}
}

func TestTopologyBarsStayApartInANarrowPane(t *testing.T) {
	h := topoHarness(t, sampleTopology())
	h.tt.SetSize(1300, 900)
	h.settle()
	h.click("Deployment shop/web")
	pane := h.app.topo.paneW
	search, ok := h.tt.Access("Search topology")
	if !ok {
		t.Fatal("no search")
	}
	for _, label := range []string{"Policies", "Grouping: By Namespace", "Resources", "Network Flow (config)"} {
		x, ok := h.tt.Access(label)
		if !ok {
			t.Fatalf("no %s", label)
		}
		if overlaps(x.Bounds, search.Bounds) {
			t.Errorf("%s lies over the search in a pane %v wide", label, pane)
		}
	}
}
