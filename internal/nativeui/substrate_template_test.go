package nativeui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

const (
	subTestTier = `{"state":"connected","endpoint":"api.ate-system.svc:443","readAt":"2026-12-01T00:00:00Z"}`
	subTestFull = `{"templates":{"state":"full"},"actors":{"state":"full"},"workers":{"state":"full"},"atespaces":{"state":"full"},"pools":{"state":"full"}}`
)

func subTestJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func subTestWorkspace(t *testing.T, findings, pools string) map[string]any {
	return subTestJSON[map[string]any](t, `{"apiTier":`+subTestTier+`,"coverage":`+subTestFull+`,"summary":{},"needsAttention":[`+findings+`],"pools":[`+pools+`],"checks":[],"notAssessed":[],"service":{}}`)
}

// subTestHarness is Agent Substrate with these findings and pools.
func subTestHarness(t *testing.T, findings, pools string) *harness {
	t.Helper()
	h := substrateHarness(t, "on")
	h.route("/api/substrate/workspace", subTestWorkspace(t, findings, pools))
	h.app.loadSubstrate()
	h.tt.Frame()
	h.settle()
	return h
}

func (h *harness) subTestFail(path string, status int, message, code string) {
	h.route(path, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": message, "error_code": code})
	})
}

const subTestTemplates = `[
 {"atespace":"team-a","name":"coder","golden":{"state":"ready","time":"2026-12-01T00:00:00Z"},"actors":{"total":12,"byState":{"running":12}},"attentionCount":0,"matchingPools":[{"namespace":"agents","name":"general"}],"matchingPoolsComplete":true,"cpuMillicores":500,"memoryBytes":536870912,"preferredFidelity":"memory"},
 {"atespace":"team-a","name":"crashy","golden":{"state":"ready"},"actors":{"total":4,"byState":{"crashed":2}},"attentionCount":2,"matchingPools":[{"namespace":"agents","name":"general"}],"matchingPoolsComplete":true},
 {"atespace":"team-b","name":"broken","golden":{"state":"failed","error":"GoldenActorCrashed: the worker killed it","cause":"memoryLimit","time":"2026-12-01T00:00:00Z"},"attentionCount":0,"matchingPools":[{"namespace":"agents","name":"general"}],"matchingPoolsComplete":true,"memoryBytes":268435456},
 {"atespace":"team-b","name":"gpu","golden":{"state":"building","blocked":"noMatchingPool"},"attentionCount":0,"matchingPools":[],"matchingPoolsComplete":true,"workerSelector":{"gpu":"true"}}]`

func TestSubTplShow(t *testing.T) {
	names := func(rows []substrate.TemplateRow) (out []string) {
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return out
	}
	full := subTestJSON[subTplList](t, `{"coverage":`+subTestFull+`,"templates":`+subTestTemplates+`}`)
	got := subTplShow(&full, "", "", "")
	if want := []string{"gpu", "broken", "crashy", "coder"}; !slices.Equal(names(got.rows), want) || !slices.Equal(got.counts, []string{"4", "3", "1"}) {
		t.Errorf("all: %q %q", names(got.rows), got.counts)
	}
	if got := subTplShow(&full, "team-a", "CRASH", "attention"); !slices.Equal(names(got.rows), []string{"crashy"}) || got.counts[0] != "1" {
		t.Errorf("filtered: %q %q", names(got.rows), got.counts)
	}
	part := subTestJSON[subTplList](t, `{"coverage":{"templates":{"state":"full"},"actors":{"state":"partial"},"workers":{"state":"full"},"pools":{"state":"full"}},"templates":`+subTestTemplates+`}`)
	if got := subTplShow(&part, "", "", ""); !slices.Equal(got.counts, []string{"4", "≥3", ""}) {
		t.Errorf("a template can look ready only because its actors were not read: %q", got.counts)
	}
	if _, known := subTplAttention(part.Templates[0], true); known {
		t.Error("0 over a partial read shown as a fact")
	}
	if s := subTplEmpty(&subTplList{}); s != "No templates: templates were not read." {
		t.Error(s)
	}
}

func TestSubTplProblem(t *testing.T) {
	rows := subTestJSON[[]substrate.TemplateRow](t, subTestTemplates)
	if x := subTplProblemOf(rows[0], nil); x != nil {
		t.Errorf("a healthy template has a problem: %+v", x)
	}
	if x := subTplProblemOf(rows[3], nil); x == nil || x.title != "No worker pool matches" || x.level != sandboxAlert {
		t.Errorf("no pool: %+v", x)
	}
	if x := subTplProblemOf(rows[2], nil); x == nil || x.title != "Startup snapshot failed" || x.level != health.LevelDegraded || x.more != "the worker killed it" {
		t.Errorf("failed build: %+v", x)
	}
	findings := subTestJSON[[]substrate.Attention](t, `[
	 {"id":"g","rule":"goldenSnapshotFailed","severity":"warning","title":"Golden failed","reading":"The build ran out of memory. It is not retried.","nextStep":"Recreate it.","subject":{"kind":"ActorTemplate","atespace":"team-b","name":"broken"}},
	 {"id":"c","rule":"crashedActors","severity":"critical","title":"3 crashed","reading":"r","groups":[{"subject":{"kind":"ActorTemplate","atespace":"team-b","name":"broken"},"text":"x","count":3,"cause":"memoryLimit","nextStep":"Move them."}]}]`)
	x := subTplProblemOf(rows[2], findings)
	if x.detail != "The build ran out of memory." || x.more != "It is not retried." || x.next != subMemoryRebuildStep(3) {
		t.Errorf("one plan for the build and its actors: %+v", x)
	}
	findings[1].Groups[0].Kagent = true
	if x := subTplProblemOf(rows[2], findings); x.next != "Recreate it." {
		t.Errorf("kagent owns some of the actors: %q", x.next)
	}
}

func TestSubTemplatesScreen(t *testing.T) {
	h := subTestHarness(t, "", "")
	h.route("/api/substrate/templates", subTestJSON[map[string]any](t, `{"apiTier":`+subTestTier+`,"coverage":`+subTestFull+`,"templates":`+subTestTemplates+`}`))
	h.app.subGo(subTemplates, nil)
	h.tt.Frame()
	h.settle()
	h.wantTexts("templates", "Cluster-wide · all atespaces", "coder", "Can’t build: no pool can run it", "the worker killed it", "2 →", "0 pools", "500m CPU · 512Mi", "CPU unreported · memory unreported", "Every atespace")
	h.wantNoTexts("templates", "GoldenActorCrashed: the worker killed it")
	h.click("2 →")
	if r := h.app.substrate.route; r.screen != subActors || r.filter["template"] != "team-a/crashy" || r.filter["attention"] != "1" {
		t.Errorf("route %+v", r)
	}
}

func TestSubTemplatePage(t *testing.T) {
	findings := `{"id":"c","rule":"crashedActors","severity":"critical","title":"2 crashed","reading":"r","subject":{"kind":"Actors"},"groups":[{"subject":{"kind":"ActorTemplate","atespace":"team-a","name":"crashy"},"text":"x","count":2,"cause":"memoryLimit","nextStep":"Revert each one."}]}`
	pools := `{"namespace":"agents","name":"general","kubernetes":{"desired":2,"health":"healthy"},"capacity":"full"}`
	h := subTestHarness(t, findings, pools)
	rows := subTestJSON[[]map[string]any](t, subTestTemplates)
	rows[1]["memoryBytes"] = 268435456
	h.route("/api/substrate/templates/team-a/crashy", map[string]any{"apiTier": map[string]any{"state": "connected"}, "coverage": subTestJSON[map[string]any](t, subTestFull), "template": rows[1],
		"spec": subTestJSON[map[string]any](t, `{"containers":[{"name":"agent","image":"registry/agent:1","args":["--serve"],"env":[{"name":"TOKEN","value":"","redacted":true},{"name":"MODE","value":"fast"}],"volumeMounts":[{"name":"work","mountPath":"/work"}]}],"volumes":[{"name":"work","kind":"durableDir"}],"snapshot":{"preferredFidelity":"memory","golden":"enabled"},"goldenEgressRules":1}`)})
	h.app.subOpenTemplate(substrate.Ref{Atespace: "team-a", Name: "crashy"})
	h.tt.Frame()
	h.settle()
	h.wantTexts("overview", "Templates", "Golden snapshot ready", "Atespace: team-a", "At a glance", "1 pool", "general", "2 need attention", "Actors needing attention →", "2 reported crashed →", "Crash recovery steps", "No label constraints")
	h.wantTexts("the closed fold says why", "Killed over the 256Mi memory limit per actor")
	h.click("Crash recovery steps")
	h.wantTexts("recovery", "Revert each one.")
	h.click("Spec")
	h.wantTexts("spec", "Template configuration", "registry/agent:1", "TOKEN=(redacted)", "MODE=fast", "work → /work", "work (durableDir)", "1 rule while the golden actor warms up", "The template as Substrate stores it:")
	h.wantNoTexts("spec", "At a glance")

	// A passing failure keeps the page; one that ends the read does not.
	h.subTestFail("/api/substrate/templates/team-a/crashy", http.StatusBadGateway, "timed out", "unreachable")
	h.app.loadSubstrate()
	h.tt.Frame()
	h.settle()
	if !strings.Contains(h.allText(), "Last refresh failed: timed out") || !h.tt.HasText("Template configuration") {
		t.Errorf("a stale page: %q", h.tt.Texts())
	}
	h.subTestFail("/api/substrate/templates/team-a/crashy", http.StatusNotFound, "gone", "notFound")
	h.app.loadSubstrate()
	h.tt.Frame()
	h.settle()
	h.wantTexts("gone", "Substrate has no template crashy", "Go to Templates")
	h.wantNoTexts("gone", "Template configuration")
}

func TestSubTemplatesRefusedAndKagent(t *testing.T) {
	h := substrateHarness(t, "on")
	ws := subTestWorkspace(t, "", "")
	ws["apiTier"] = map[string]any{"state": "failed", "code": "apiDisabled"}
	h.route("/api/substrate/workspace", ws)
	for _, p := range []string{"templates", "workers", "templates/team/x"} {
		h.subTestFail("/api/substrate/"+p, http.StatusForbidden, "off", "apiDisabled")
	}
	h.app.loadSubstrate()
	h.settle()
	for when, open := range map[string]func(){
		"templates": func() { h.app.subGo(subTemplates, nil) },
		"workers":   func() { h.app.subShowWorkers(nil) },
		"template":  func() { h.app.subOpenTemplate(substrate.Ref{Atespace: "team", Name: "x"}) },
	} {
		open()
		h.tt.Frame()
		h.settle()
		h.wantTexts(when, "Turned off for this Radar")
		if s := h.allText(); strings.Contains(s, "couldn’t read") || strings.Contains(s, "At a glance") {
			t.Errorf("%s: a switched-off API reads as a failure", when)
		}
	}

	h = subTestHarness(t, "", "")
	h.route("/api/substrate/templates/kagent/k8s-helper-aa5e9426eb2e", subTestJSON[map[string]any](t, `{"apiTier":`+subTestTier+`,"coverage":`+subTestFull+`,"template":{"atespace":"kagent","name":"k8s-helper-aa5e9426eb2e",
	 "golden":{"state":"failed","error":"GoldenActorCrashed: exit 1"},"matchingPools":[{"namespace":"a","name":"p"}],"matchingPoolsComplete":true,
	 "kagent":{"kind":"agentSession","agent":{"namespace":"kagent","name":"k8s-helper"},"newSessions":true,"desired":true}}}`))
	h.app.subOpenTemplate(substrate.Ref{Atespace: "kagent", Name: "k8s-helper-aa5e9426eb2e"})
	h.tt.Frame()
	h.settle()
	s := h.allText()
	for _, want := range []string{"kagent/k8s-helper", "template for the revision new sessions start on", "Fix the cause on Agent kagent/k8s-helper: kagent owns this template and rebuilds it itself."} {
		if !strings.Contains(s, want) {
			t.Errorf("kagent's template: missing %q", want)
		}
	}
	if strings.Contains(s, "ecreate the template") {
		t.Error("told to recreate a template kagent owns")
	}
}
