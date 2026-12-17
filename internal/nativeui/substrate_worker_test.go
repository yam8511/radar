package nativeui

import (
	"slices"
	"testing"

	"github.com/skyhook-io/radar/pkg/substrate"
)

const subTestWorkers = `[
 {"namespace":"agents","pool":"general","pod":"general-0","name":"general-0","node":"node-a","state":"active","hasFreeSlot":true,"podReady":true,"capacity":{"actors":4,"cpuMillicores":4000,"memoryBytes":8589934592},"allocated":{"actors":2,"cpuMillicores":1000,"memoryBytes":1073741824},
  "actors":[{"atespace":"team-a","name":"chat-1","state":"running","template":{"atespace":"team-a","name":"coder"}},{"atespace":"team-a","name":"chat-2","state":"crashed","template":{"atespace":"team-a","name":"coder"}}]},
 {"namespace":"agents","pool":"general","pod":"general-1","name":"general-1","node":"node-b","state":"active","hasFreeSlot":false,"podReady":true,"capacity":{"actors":1,"cpuMillicores":4000,"memoryBytes":8589934592},"allocated":{"actors":1},"actors":[{"atespace":"team-a","name":"chat-3","state":"running","template":{"atespace":"team-a","name":"coder"}}]},
 {"namespace":"agents","pool":"general","pod":"general-2","name":"general-2","node":"node-b","state":"unavailable","heldForSeconds":700,"attentionSeverity":"alert","podReady":true,"capacity":{"actors":2},"actors":[{"atespace":"team-a","name":"chat-4","state":"running","template":{"atespace":"team-a","name":"coder"},"workerImpact":{"kind":"restarted","reading":"Its sandbox is gone."}}]},
 {"namespace":"agents","pool":"general","pod":"general-3","name":"general-3","state":"draining","podTerminating":true,"actors":[]}]`

func TestSubWorkerRules(t *testing.T) {
	ws := subTestJSON[[]subWorkerRow](t, subTestWorkers)
	var order []string
	for _, w := range subWorkerSort(ws) {
		order = append(order, w.Pod)
	}
	if want := []string{"general-2", "general-3", "general-1", "general-0"}; !slices.Equal(order, want) {
		t.Errorf("order %q, want %q", order, want)
	}
	for i, want := range []string{"2 of 4 actor slots used · 2 free", "1 of 1 actor slots used · 0 free", "1 of 2 actor slots used · 1 unused · takes no new actors", "0 actors · slot capacity unknown"} {
		if got := subWorkerSlotsText(ws[i]); got != want {
			t.Errorf("%s: %q, want %q", ws[i].Pod, got, want)
		}
	}
	if got := subWorkerUsage(ws[2], "cpu"); got != "0 of 0" {
		t.Errorf("idle reservations %q", got)
	}
	if got := subWorkerUsage(ws[3], "cpu"); got != "" {
		t.Errorf("unreported capacity %q", got)
	}
	if got := subWorkerHeld(ws[2]); got != "for at least 11m" {
		t.Error(got)
	}
	row := subTestJSON[substrate.PoolRow](t, `{"kubernetes":{"desired":5},"placement":{"workers":{"total":2,"active":0},"complete":false}}`)
	if got := subWorkerPoolText(&row, nil); got != "at least 2 of 5 desired workers registered, active worker count unknown" {
		t.Error(got)
	}
	if got := subWorkerActorsLabel(subWorkerRow{Actors: []subWorkerActor{}}, true); got != "View assigned actors" {
		t.Errorf("an empty partial read counted: %q", got)
	}
}

func TestSubWorkersScreen(t *testing.T) {
	pools := `{"namespace":"agents","name":"general","kubernetes":{"desired":4,"health":"healthy"},"capacity":"free","placement":{"workers":{"total":4,"active":2,"draining":1,"unavailable":1},"slots":{"used":3,"total":5},"complete":true}},
		{"namespace":"agents","name":"microvm","kubernetes":{"desired":1},"capacity":"short"}`
	h := subTestHarness(t, "", pools)
	h.route("/api/substrate/workers", subTestJSON[map[string]any](t, `{"apiTier":`+subTestTier+`,"coverage":`+subTestFull+`,"workers":`+subTestWorkers+`}`))
	h.app.subShowWorkers(nil)
	h.tt.Frame()
	h.settle()
	h.wantTexts("workers", "Cluster-wide", "general →", "agents · 4 of 4 desired workers registered, 2 active · 3 of 5 actor slots used on active workers", "Full", "2 of 4", "for at least 11m", "Show 2 assigned actors",
		"Pools with no registered workers", "agents/microvm →", "Pod terminating")
	h.click("Show assigned actors for general-0")
	h.wantTexts("the worker's actors", "chat-1", "chat-2", "In the Actors list →", "Hide assigned actors")
	h.click("In the Actors list →")
	if r := h.app.substrate.route; r.screen != subActors || r.filter["worker"] != "general-0" || r.filter["pool"] != "agents/general" {
		t.Errorf("route %+v", r)
	}
	h.app.subShowWorkers(map[string]string{"state": "attention", "pool": "agents/general"})
	h.tt.Frame()
	h.settle()
	h.wantTexts("filtered", "general-2")
	h.wantNoTexts("filtered", "general-0", "general-3")
}

func TestSubWorkerPodCard(t *testing.T) {
	h := subTestHarness(t, "", "")
	h.route("/api/resources/pods/agents/general-0", map[string]any{"resource": map[string]any{"kind": "Pod", "apiVersion": "v1",
		"metadata": map[string]any{"name": "general-0", "namespace": "agents", "labels": map[string]any{subWorkerPoolLabel: "general"}},
		"status":   map[string]any{"phase": "Running", "conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}}})
	h.route("/api/substrate/workers", subTestJSON[map[string]any](t, `{"apiTier":`+subTestTier+`,"coverage":{"workers":{"state":"full"},"actors":{"state":"partial"}},"workers":`+subTestWorkers+`}`))
	h.app.openDetail(KindItem{Resource: "pods", Kind: "Pod"}, "agents", "general-0")
	h.settle()
	h.wantTexts("the worker's Pod", "Substrate worker", "Active", "· Kubernetes Pod ready", "general →", "· 2 of 4 actor slots used · 2 free", "Show ≥2 assigned actors →", "Pod logs, metrics and restarts cover the shared worker process.")
	h.click("Show ≥2 assigned actors →")
	if r := h.app.substrate.route; h.app.page != pageSubstrate || r.filter["worker"] != "general-0" || r.filter["pool"] != "agents/general" {
		t.Errorf("route %+v on %q", r, h.app.page)
	}
}
