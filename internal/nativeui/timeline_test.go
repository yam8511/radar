package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// tlEvent makes an event: "Kind/name", minutes before now.
func tlEvent(id, object string, minutes int, more func(*TimelineEvent)) *TimelineEvent {
	kind, name, _ := strings.Cut(object, "/")
	e := &TimelineEvent{ID: id, Kind: kind, Namespace: "default", Name: name, Source: "informer", EventType: "update",
		Timestamp: time.Now().Add(-time.Duration(minutes) * time.Minute)}
	if more != nil {
		more(e)
	}
	return e
}

func ownedBy(kind, name string) func(*TimelineEvent) {
	return func(e *TimelineEvent) {
		e.Owner = &struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		}{kind, name}
	}
}

// laneTree writes lanes as "a(b(c) d)".
func laneTree(lanes []*timelineLane) string {
	var parts []string
	for _, l := range lanes {
		s := l.kind + "/" + l.name
		if len(l.children) > 0 {
			s += "(" + laneTree(l.children) + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

func TestLanesNestByOwnerThenRelationsThenNames(t *testing.T) {
	events := []*TimelineEvent{
		tlEvent("1", "Pod/web-6d4cf56db6-abcde", 1, ownedBy("ReplicaSet", "web-6d4cf56db6")),
		tlEvent("2", "Deployment/web", 2, nil),
		tlEvent("3", "Service/web", 3, nil),
		tlEvent("4", "ConfigMap/settings", 4, nil),
		tlEvent("5", "Job/nightly-29300000", 5, nil),
		tlEvent("6", "CronJob/nightly", 6, nil),
	}
	node := func(id, kind, name string) TopoNode {
		return TopoNode{ID: id, Kind: kind, Name: name, Data: map[string]any{"namespace": "default"}}
	}
	topo := &Topology{
		Nodes: []TopoNode{node("d", "Deployment", "web"), node("s", "Service", "web"), node("c", "ConfigMap", "settings"), node("r", "ReplicaSet", "web-6d4cf56db6")},
		Edges: []TopoEdge{
			{Source: "s", Target: "d", Type: "exposes"},
			{Source: "c", Target: "d", Type: "configures"},
			// Management alone is not ownership.
			{Source: "d", Target: "c", Type: "manages"},
		},
	}
	// The ReplicaSet had no event; its name links it to the Deployment.
	want := "Service/web(Deployment/web(ReplicaSet/web-6d4cf56db6(Pod/web-6d4cf56db6-abcde) ConfigMap/settings)) CronJob/nightly(Job/nightly-29300000)"
	if got := laneTree(buildLanes(events, topo, nil, groupByOwner)); got != want {
		t.Errorf("tree\n got %s\nwant %s", got, want)
	}
	if got := buildLanes(events, topo, nil, groupFlat); len(got) != 6 || len(got[0].children) != 0 {
		t.Errorf("flat tree %s", laneTree(got))
	}
}

func TestLanesOfTwoGroupsStayApart(t *testing.T) {
	version := func(v string) func(*TimelineEvent) { return func(e *TimelineEvent) { e.APIVersion = v } }
	lanes := buildLanes([]*TimelineEvent{
		tlEvent("1", "Service/web", 1, version("v1")),
		tlEvent("2", "Service/web", 2, version("serving.knative.dev/v1")),
		tlEvent("3", "Service/web", 3, nil), // recorded without its group
	}, nil, nil, groupByOwner)
	if len(lanes) != 3 || lanes[0].group != "" || lanes[1].group != "serving.knative.dev" || !lanes[2].ambiguous {
		t.Fatalf("lanes %+v", lanes)
	}
	if c := collidingLanes(lanes); !c[lanes[0].collisionKey()] {
		t.Error("the shared name is not marked")
	}
	if i, ok := parseLaneID(lanes[1].id); !ok || i.group != "serving.knative.dev" || i.name != "web" {
		t.Errorf("parsed %+v", i)
	}
}

func TestLanesOfACycleAreKept(t *testing.T) {
	lanes := buildLanes([]*TimelineEvent{
		tlEvent("1", "A/x", 1, ownedBy("B", "y")),
		tlEvent("2", "B/y", 1, ownedBy("A", "x")),
	}, nil, nil, groupByOwner)
	n := 0
	walkLanes(lanes, func(*timelineLane) { n++ })
	if n != 2 {
		t.Errorf("%d lanes of 2: %s", n, laneTree(lanes))
	}
}

func TestLanesGroupByApplication(t *testing.T) {
	apps := buildAppIndex([]appRow{
		{Key: "shop", Name: "shop", Workloads: []appWorkload{{Kind: "Deployment", Namespace: "default", Name: "web"}, {Kind: "Deployment", Namespace: "default", Name: "api"}},
			MatchKeys: []string{"instance:default:shop", "name-stem:default:shop"}},
		{Key: "solo", Name: "solo", Workloads: []appWorkload{{Kind: "Deployment", Namespace: "default", Name: "solo"}}},
	})
	lanes := buildLanes([]*TimelineEvent{
		tlEvent("1", "Deployment/web", 1, nil),
		tlEvent("2", "Deployment/solo", 1, nil),
		tlEvent("3", "Deployment/other", 1, nil),
		tlEvent("4", "Pod/api-7f9c8d7b6-x2x4z", 1, nil),
		tlEvent("5", "Secret/token", 1, func(e *TimelineEvent) { e.Labels = map[string]string{"app.kubernetes.io/instance": "shop"} }),
	}, nil, apps, groupByApp)
	if got := laneTree(lanes); got != "AppGroup/shop(Deployment/web Pod/api-7f9c8d7b6-x2x4z Secret/token) Deployment/solo Deployment/other" {
		t.Fatalf("tree %s", got)
	}
	kids := lanes[0].children
	if !kids[0].structural || !kids[1].matchedByName || kids[2].structural || kids[2].matchedByName {
		t.Errorf("how the members joined: %+v %+v %+v", kids[0], kids[1], kids[2])
	}
	if lanes[0].namespace != "default" {
		t.Errorf("namespace %q", lanes[0].namespace)
	}
	for name, want := range map[string]bool{"web-canary": false, "web-29300000": true, "web-6d4cf56db6-ab1de": true, "web": false, "web-1-2-3": false} {
		if got := generatedFrom(name, "web"); got != want {
			t.Errorf("generatedFrom(%q) = %v", name, got)
		}
	}
}

func TestPinsComeFirstAndLeaveTheRest(t *testing.T) {
	lanes := buildLanes([]*TimelineEvent{
		tlEvent("1", "Pod/a", 1, ownedBy("ReplicaSet", "rs")),
		tlEvent("2", "Pod/b", 1, ownedBy("ReplicaSet", "rs")),
		tlEvent("3", "Deployment/web", 1, nil),
	}, nil, nil, groupByOwner)
	gone := PinnedLane{ID: "Service/default/gone", Kind: "Service", Namespace: "default", Name: "gone"}
	pins := togglePin([]PinnedLane{gone}, pinOf(lanes[1].children[0]))
	rows, rest, pinned := splitPinned(lanes, pins)
	if laneTree(rows) != "Service/gone Pod/a" || laneTree(rest) != "Deployment/web ReplicaSet/rs(Pod/b)" {
		t.Fatalf("rows %s; rest %s", laneTree(rows), laneTree(rest))
	}
	if !pinned["Pod/default/a"] || len(rest[1].everything()) != 1 || len(lanes[1].children) != 2 {
		t.Errorf("pinned %v, parent still has %d events", pinned, len(rest[1].everything()))
	}
	if left := togglePin(pins, pins[1]); len(left) != 1 || left[0] != gone {
		t.Errorf("after unpinning %+v", left)
	}
}

func TestHealthBars(t *testing.T) {
	now := time.Now()
	at := func(min int) int64 { return now.Add(-time.Duration(min) * time.Minute).UnixMilli() }
	created := now.Add(-2 * time.Hour)
	health := func(h string) func(*TimelineEvent) {
		return func(e *TimelineEvent) { e.HealthState, e.CreatedAt = h, &created }
	}
	a := &timelineLane{kind: "Pod", namespace: "default", name: "a", events: []*TimelineEvent{
		tlEvent("1", "Pod/a", 90, health("healthy")), tlEvent("2", "Pod/a", 30, health("unhealthy")),
	}}
	b := &timelineLane{kind: "Pod", namespace: "default", name: "b", events: []*TimelineEvent{tlEvent("3", "Pod/b", 90, health("healthy"))}}
	h := healthOf(a, a.events, at(60), at(0))
	if len(h.spans) != 2 || h.spans[0].health != "healthy" || h.spans[0].from != at(60) || h.spans[1].health != "unhealthy" || h.spans[1].to != at(0) {
		t.Fatalf("spans %+v", h.spans)
	}
	segs := memberHealth(&timelineLane{children: []*timelineLane{a, b}}, msRange{at(60), at(0)}, at(0))
	if len(segs) != 2 || segs[0].tooltip() != "healthy · 2/2" || segs[1].tooltip() != "mixed · 1/2 unhealthy: a · 1 healthy/idle" {
		t.Fatalf("segments %+v", segs)
	}
	roll := tlEvent("4", "Deployment/w", 1, health("degraded"))
	if err := json.Unmarshal([]byte(`{"diff":{"fields":[{"path":"status.updatedReplicas","oldValue":1,"newValue":2}]}}`), roll); err != nil {
		t.Fatal(err)
	}
	if got := roll.effectiveHealth(); got != "rolling" {
		t.Errorf("a rollout reads %q", got)
	}
}

func TestClustersLookLikeTheirWorstEvent(t *testing.T) {
	w := msRange{0, 100_000}
	ev := func(ms int64, kind, reason string) *TimelineEvent {
		return &TimelineEvent{ID: fmt.Sprint(ms), Source: "informer", EventType: kind, Reason: reason, Timestamp: time.UnixMilli(ms)}
	}
	got := clusterEvents([]*TimelineEvent{ev(10_000, "update", ""), ev(11_000, "Warning", "BackOff"), ev(50_000, "add", ""), ev(200_000, "add", "")}, w)
	if len(got) != 2 || len(got[0].events) != 2 || got[0].top.Reason != "BackOff" || got[0].x != 10.5 {
		t.Fatalf("clusters %+v", got)
	}
	if tip := got[0].tooltip(time.Now()); tip != "2 events\n1× BackOff\n1× Modified\nclick to browse" {
		t.Errorf("tooltip %q", tip)
	}
}

func TestTimelineWindowMath(t *testing.T) {
	q := msRange{0, 6 * hourMs}
	if got := nextWindow(hourMs, true, q.width()); got != 2*hourMs {
		t.Errorf("wider %s", formatWindow(got))
	}
	if got := nextWindow(hourMs, false, q.width()); got != 30*minuteMs {
		t.Errorf("narrower %s", formatWindow(got))
	}
	if got := resizeWindow(msRange{0, hourMs}, 2*hourMs, q); got != (msRange{0, 2 * hourMs}) {
		t.Errorf("resized at the start %+v", got)
	}
	if got := clampWindow(msRange{5 * hourMs, 7 * hourMs}, q); got != (msRange{4 * hourMs, 6 * hourMs}) {
		t.Errorf("clamped %+v", got)
	}
	if got := zoomWindow(msRange{hourMs, 2 * hourMs}, 0.01, q); got.width() != minWindowMs || got.to != 2*hourMs {
		t.Errorf("zoomed %+v", got)
	}
	for ms, want := range map[int64]string{15 * minuteMs: "15m", hourMs: "1h", 90 * minuteMs: "1.5h", dayMs: "1d", 7 * dayMs: "7d"} {
		if got := formatWindow(ms); got != want {
			t.Errorf("formatWindow = %q, want %q", got, want)
		}
	}
	if n := len(axisTicks(msRange{0, hourMs})); n != 7 {
		t.Errorf("%d ticks an hour", n)
	}
	if got := mergeOrder([]string{"a", "b", "c"}, []string{"n", "c", "m", "a"}); !slices.Equal(got, []string{"n", "a", "c", "m"}) {
		t.Errorf("order %v", got)
	}
}

func TestFoldedListJoinsRepeats(t *testing.T) {
	warn := func(reason string) func(*TimelineEvent) {
		return func(e *TimelineEvent) { e.Source, e.EventType, e.Reason = "k8s_event", "Warning", reason }
	}
	events := []*TimelineEvent{
		tlEvent("1", "Pod/a", 1, warn("BackOff")), tlEvent("2", "Pod/a", 2, warn("Unhealthy")), tlEvent("3", "Pod/a", 3, warn("BackOff")),
		tlEvent("4", "Deployment/web", 4, warn("FailedCreate")), tlEvent("5", "Deployment/web", 5, warn("FailedCreate")), tlEvent("6", "Service/web", 6, nil),
	}
	items := foldEvents(events, true)
	if len(items) != 3 || len(items[0].others) != 2 || items[1].count != 2 || items[1].first.ID != "5" || items[2].count != 1 {
		t.Fatalf("items %+v", items)
	}
	if got := describeFolded(items[0].others); got != "Unhealthy, BackOff" {
		t.Errorf("rest reads %q", got)
	}
	if got := foldEvents(events, false); len(got) != 4 || got[0].count != 2 {
		t.Errorf("unfolded %+v", got)
	}
}

func TestDiffRows(t *testing.T) {
	var d eventDiff
	if err := json.Unmarshal([]byte(`{"fields":[
		{"path":"spec.replicas","oldValue":1,"newValue":1000000},
		{"path":"data (added keys)","newValue":["b"]},
		{"path":"data (removed keys)","oldValue":["a"]},
		{"path":"env.TOKEN","oldValue":"(value hidden)","newValue":"(value hidden)"}]}`), &d); err != nil {
		t.Fatal(err)
	}
	rows := diffRows(&d)
	if len(rows) != 3 || diffValue(rows[0].new) != "1000000" || rows[1].keyChanges() != "added: b · removed: a" || rows[2].hiddenValue() != "Changed" {
		t.Fatalf("rows %+v", rows)
	}
}

func timelineHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.tt.SetSize(1700, 900)
	h.app.setKind(pageTimeline)
	h.settle()
	return h
}

func TestTimelinePageShowsLanesAndEvents(t *testing.T) {
	h := timelineHarness(t)
	// The Pod sits under the Deployment that the topology says owns it only by
	// name or owner; here neither says so.
	h.wantTexts("RESOURCE", "web-1", "web", "Last 1h", "Live", "K8s Events", "Showing 2 resources · 2 events")
	if err := h.tt.Click("BackOff web-1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("back-off restarting", "WITHIN ±15 MIN", "1 of 2")
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	h.wantNoTexts("back-off restarting")
	h.click("Problems")
	if n := len(h.app.tl.model.filtered); n != 1 {
		t.Errorf("%d problems", n)
	}
	h.wantNoTexts("Showing 2 resources · 2 events")
	h.app.tl.query = "nothing like this"
	h.settle()
	h.wantTexts("No matching events", `search "nothing like this" · 1 activity filter`)
	h.click("Clear filters")
	h.wantTexts("Showing 2 resources · 2 events")
}

func TestTimelineListFoldsAndHidesRoutine(t *testing.T) {
	h := timelineHarness(t)
	h.click("List view")
	h.wantTexts("Last 5 minutes", "(2 items)", "back-off restarting", "Show routine activity", "· none hidden")
	h.wantNoTexts("RESOURCE")
}

func TestTimelineReadsOnlyWhatIsNew(t *testing.T) {
	h := newHarness(t)
	asked := make(chan string, 16)
	stale := false
	h.route("/api/timeline/events", func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.Query().Get("since")
		at := time.Now().UTC().Format(time.RFC3339)
		switch {
		case r.URL.Query().Get("since") == "":
			fmt.Fprintf(w, `{"id":"1","seq":1,"timestamp":"%s","kind":"Pod","namespace":"default","name":"old","eventType":"add","source":"informer"}`+"\n", at)
			fmt.Fprint(w, `{"type":"end","cursor":"e:1"}`+"\n")
		case stale:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"unknown cursor"}`)
		default:
			fmt.Fprintf(w, `{"id":"2","seq":2,"timestamp":"%s","kind":"Pod","namespace":"default","name":"new","eventType":"add","source":"informer"}`+"\n", at)
			fmt.Fprint(w, `{"type":"end","cursor":"e:2"}`+"\n")
		}
	})
	h.app.setKind(pageTimeline)
	h.settle()
	h.app.loadTimeline()
	h.settle()
	if a, b := <-asked, <-asked; a != "" || b != "e:1" {
		t.Fatalf("asked since %q then %q", a, b)
	}
	tv := h.app.tl
	if len(tv.ring) != 2 || tv.cursor != "e:2" {
		t.Fatalf("ring %d, cursor %q", len(tv.ring), tv.cursor)
	}
	stale = true
	h.app.loadTimeline()
	h.settle()
	if a, b := <-asked, <-asked; a != "e:2" || b != "" || len(tv.ring) != 1 || tv.err != nil {
		t.Fatalf("after a lost cursor: %q %q, ring %d, err %v", a, b, len(tv.ring), tv.err)
	}
}

func TestTimelineZoomPanAndLive(t *testing.T) {
	h := timelineHarness(t)
	tv := h.app.tl
	if w := tv.window(); w.width() != hourMs {
		t.Fatalf("window %s", formatWindow(w.width()))
	}
	h.click("Zoom in")
	if w := tv.window(); w.width() != 30*minuteMs || !tv.latched() {
		t.Fatalf("after zooming %s, latched %v", formatWindow(w.width()), tv.latched())
	}
	before := tv.window()
	h.tt.Wheel(700, 420, -200, 0)
	h.settle()
	if w := tv.window(); w.from >= before.from || w.width() != before.width() {
		t.Fatalf("sideways wheel moved %+v to %+v", before, w)
	}
	h.click("Live")
	if !tv.latched() {
		t.Error("not back at the live edge")
	}
	tv.showRange(msRange{tv.now - 40*minuteMs, tv.now - 10*minuteMs})
	h.settle()
	h.wantTexts("Go live · 2 new")
	h.click("Go live · 2 new")
	if tv.mode.frozen {
		t.Error("still frozen")
	}
}

func TestTimelinePinsAreKept(t *testing.T) {
	h := timelineHarness(t)
	var saved []PinnedLane
	h.app.SavePinnedLanes = func(p []PinnedLane) error { saved = p; return nil }
	for _, l := range h.app.tl.model.lanes {
		if l.name == "web" {
			h.app.togglePin(l)
		}
	}
	h.settle()
	h.wantTexts("PINNED", "1 pinned")
	if len(saved) != 1 || saved[0].Kind != "Deployment" || saved[0].Group != "apps" {
		t.Fatalf("saved %+v", saved)
	}
	h.app.newPageViews()
	if len(h.app.tl.pins) != 1 {
		t.Error("pins lost with the cluster's pages")
	}
}

func TestTimelineLoadFailure(t *testing.T) {
	h := newHarness(t)
	h.route("/api/timeline/events", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":"disk is full"}`)
	})
	h.app.setKind(pageTimeline)
	h.settle()
	h.wantTexts("Failed to load timeline data", "Try again")
}

func TestApplicationOpensOnTheTimeline(t *testing.T) {
	h := newHarness(t)
	h.route("/api/applications", map[string]any{"applications": []any{map[string]any{"key": "shop", "name": "shop", "namespaces": []any{"default"},
		"workloads": []any{map[string]any{"kind": "Deployment", "group": "apps", "namespace": "default", "name": "web"}}}}})
	h.app.openAppOnTimeline(&appRow{Key: "shop", Name: "shop", Namespaces: []string{"default"}})
	h.settle()
	// The other Pod's event is not the application's.
	h.wantTexts("Application", "shop", "Clear scope", "Last 1d")
	if got := h.app.tl.model.events; len(got) != 1 || got[0].Name != "web" {
		t.Fatalf("events %+v", got)
	}
	h.click("Clear scope")
	if n := len(h.app.tl.model.events); n != 2 {
		t.Errorf("%d events after clearing", n)
	}
}

// manyEvents answers the timeline with n updates of as many Deployments, a
// minute apart.
func manyEvents(n int) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("since") == "" {
			for i := range n {
				fmt.Fprintf(w, `{"id":"%d","timestamp":"%s","kind":"Deployment","apiVersion":"apps/v1","namespace":"default","name":"app-%02d","eventType":"update","source":"informer"}`+"\n",
					i, time.Now().Add(-time.Duration(i)*time.Minute).UTC().Format(time.RFC3339), i)
			}
		}
		fmt.Fprint(w, `{"type":"end","cursor":"e:1"}`+"\n")
	}
}

func TestTimelineBandAndListFollowEachOther(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1700, 900)
	h.route("/api/timeline/events", manyEvents(50))
	h.app.setKind(pageTimeline)
	h.settle()
	tv := h.app.tl
	lanes := tv.window()
	h.click("List view")
	h.settle()
	top := tv.window()
	if top.width() >= lanes.width() || tv.now-top.to > 2*minuteMs {
		t.Fatalf("the band shows %s of a list at its top, ending %s ago", formatWindow(top.width()), formatWindow(tv.now-top.to))
	}
	tv.lens = msRange{top.from - 20*minuteMs, top.to - 20*minuteMs}
	h.settle()
	h.settle()
	if first, _ := tv.listView.rows.Visible(); first < 10 {
		t.Errorf("the list still starts at row %d", first)
	}
	h.click("Timeline view")
	if got := tv.window(); got.width() != lanes.width() || !tv.latched() {
		t.Errorf("the lanes came back with %+v, had %+v", got, lanes)
	}
}

func TestTimelineBandDrags(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1700, 900)
	h.route("/api/timeline/events", manyEvents(50))
	h.app.setKind(pageTimeline)
	h.settle()
	tv := h.app.tl
	h.click("Zoom in")
	was := tv.window()
	band, ok := h.tt.Access("Visible window")
	if !ok {
		t.Fatal("no band")
	}
	r := band.Bounds
	y := r.Y + r.H/2
	drag := func(x, dx float32) {
		h.tt.Move(x, y)
		h.tt.Frame()
		h.tt.Press(x, y)
		h.tt.Frame()
		for range 4 {
			h.tt.Move(x+dx/4, y)
			x += dx / 4
			h.tt.Frame()
		}
		h.tt.Release(x, y)
		h.tt.Frame()
	}
	drag(r.X+r.W/2, -200)
	moved := tv.window()
	if moved.width() != was.width() || moved.to >= was.to {
		t.Fatalf("dragging the band made %+v of %+v", moved, was)
	}
	drag(r.X+r.W-40, -190)
	if got := tv.window(); got == moved {
		t.Error("drawing over the empty part did nothing")
	}
	moved = tv.window()
	drag(r.X+r.W-10, -60)
	if got := tv.window(); got == moved || got.width() < minWindowMs {
		t.Errorf("drawing a new band left %+v", got)
	}
}
