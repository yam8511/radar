package nativeui

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/kagent"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// kagentScenarios are pkg/kagent's own vectors: real kagent objects, which
// the workspace composes as the server does.
var kagentScenarios = []string{
	"a blocked edit keeps the revision new sessions start on, and two Agents name one missing ModelConfig",
	"one missing Secret breaks two ModelConfigs",
	"an MCP server whose discovery fails, bound by a Ready Agent and by one still preparing",
	"a tool an Agent asks for that the server's discovery didn't publish",
}

var kagentCoverageKeys = []string{"agents", "agentTemplates", "harnesses", "models", "mcpServers", "egressPolicies", "modelProviders", "sandboxTemplates"}

func kagentFixture(t testing.TB, agentsDenied bool) kagentWorkspace {
	t.Helper()
	raw, err := os.ReadFile("../../pkg/kagent/testdata/impact.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Name    string                      `json:"name"`
		Now     time.Time                   `json:"now"`
		Objects []unstructured.Unstructured `json:"objects"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	inv := kagent.Inventory{Kinds: map[string]kagent.Objects{}}
	for _, k := range kagent.Kinds {
		inv.Kinds[k] = kagent.Objects{Read: func(string) bool { return true }, Complete: true, State: "full"}
	}
	seen := map[string]bool{}
	for _, v := range vectors {
		if !strings.Contains(strings.Join(kagentScenarios, "\n"), v.Name) {
			continue
		}
		if v.Now.After(inv.Now) {
			inv.Now = v.Now
		}
		for i := range v.Objects {
			u := &v.Objects[i]
			key := u.GetKind() + "/" + u.GetNamespace() + "/" + u.GetName()
			if seen[key] {
				continue
			}
			seen[key] = true
			objs := inv.Kinds[u.GetKind()]
			objs.Items = append(objs.Items, u)
			inv.Kinds[u.GetKind()] = objs
		}
	}
	cov := map[string]integration.KindCoverage{}
	for _, k := range kagentCoverageKeys {
		cov[k] = integration.KindCoverage{State: integration.KindCoverageFull}
	}
	if agentsDenied {
		inv.Kinds[kagent.KindAgent] = kagent.Objects{Read: func(string) bool { return false }, State: integration.KindCoverageDenied}
		cov["agents"] = integration.KindCoverage{State: integration.KindCoverageDenied, DeniedNamespaces: []string{"kagent"}}
	}
	w := kagentWorkspace{Context: "test", Installed: true, Namespaces: []string{}, Coverage: cov, ReferenceCoverage: cov}
	w.Workspace = *kagent.Compose(inv)
	w.Groups = kagent.Fold(w.Findings)
	w.Counts = kagent.CountsOf(&w.Workspace, w.Groups, func(kind string) bool { return !(agentsDenied && kind == kagent.KindAgent) })
	return w
}

func (f *fakeAPI) serveKagent(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/api/kagent/workspace":
		if f.kagent == "" {
			write(kagentWorkspace{Installed: false, Coverage: map[string]integration.KindCoverage{}})
			return
		}
		write(kagentFixture(testingTB{}, f.kagent == "denied"))
	case "/api/substrate/kagent/summary":
		if f.kagentSessions == "" {
			w.WriteHeader(http.StatusConflict)
			write(map[string]string{"error": "Agent Substrate is not configured; connect it in Settings", "code": "notConfigured"})
			return
		}
		ws := kagentFixture(testingTB{}, false)
		var rows []map[string]any
		for i, a := range ws.Agents {
			rows = append(rows, map[string]any{
				"agent":    map[string]any{"namespace": a.Ref.Namespace, "name": a.Ref.Name},
				"sessions": map[string]any{"total": 2 + i, "byState": map[string]int{}},
				"complete": true, "crashed": map[bool]int{true: 1, false: 0}[i == 0],
			})
		}
		write(map[string]any{"rows": rows, "total": len(rows), "lowerBound": false, "limit": 1000, "offset": 0})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// testingTB lets the fake server compose the fixture outside a test's
// goroutine; the fixture file is part of the repo, so failing to read it
// is a broken checkout.
type testingTB struct{ testing.TB }

func (testingTB) Helper()           {}
func (testingTB) Fatal(args ...any) { panic(args) }

func kagentHarness(t *testing.T, state, sessions string) *harness {
	t.Helper()
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.kagent, h.api.kagentSessions = state, sessions
	h.api.mu.Unlock()
	h.app.post(h.app.refreshCluster)
	h.settle()
	h.app.showPage(pageKagent)
	h.settle()
	return h
}

func (h *harness) wantTexts(what string, texts ...string) {
	h.t.Helper()
	for _, want := range texts {
		if !h.tt.HasText(want) {
			h.t.Errorf("%s missing %q; texts %q", what, want, h.tt.Texts())
		}
	}
}

func TestKagentOverviewSaysWhatNeedsAttention(t *testing.T) {
	h := kagentHarness(t, "on", "")
	if !h.app.kagentInstalled() {
		t.Error("the sidebar hides kagent on a cluster that serves it")
	}
	h.wantTexts("overview",
		"6", "2 prepared", "3 blocked", "1 processing",
		"1 of 2", "2 of 3",
		"Needs attention · 7 configuration findings in 3 groups",
		// The Agent with no prepared revision is critical: no session can start.
		"Declared dependency missing", "ModelConfig kagent/no-such-model",
		"kagent · blocked (first reported cause) · no session can start",
		"Tool discovery failed", "Shared API key Secret:", "kagent/spike-no-such-secret",
		"No revision prepared",
	)
	// Without Agent Substrate the session count is unknown, with the reason,
	// never zero.
	h.wantTexts("sessions", "Unknown", "Agent Substrate is not configured; connect it in Settings.")
	if h.tt.HasText("0 crashed") {
		t.Errorf("sessions read as zero without Substrate; texts %q", h.tt.Texts())
	}
}

func TestKagentSessionsFromSubstrate(t *testing.T) {
	h := kagentHarness(t, "on", "on")
	// 2+3+…+7 sessions across six Agents, one crashed in the first.
	h.wantTexts("sessions", "27", "1 crashed", "2 sessions")
}

func TestKagentAgentsProblemsFilter(t *testing.T) {
	h := kagentHarness(t, "on", "")
	h.app.kagent.tab = kagentTabAgents
	h.settle()
	h.wantTexts("all agents", "All 6", "Problems 5", "spike-agent", "broken-model")
	h.app.kagent.problems[kagentTabAgents] = true
	h.settle()
	if h.tt.HasText("spike-agent") {
		t.Errorf("an Agent without problems shown under Problems; texts %q", h.tt.Texts())
	}
	h.wantTexts("problem agents", "broken-model", "preparing-agent")
}

func TestKagentFirstRowOpensItsPage(t *testing.T) {
	h := kagentHarness(t, "on", "")
	h.app.kagent.tab = kagentTabAgents
	h.settle()
	if err := h.tt.Click("broken-model"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if o := h.app.kagent.open; o == nil || o.Name != "broken-model" {
		t.Fatalf("clicking the first row opened %v", o)
	}
	h.wantTexts("agent page", "At a glance", "No revision prepared", "Configuration of the latest change",
		"no-such-model", "Absent",
		"Latest change blocked: resolve ModelConfig \"kagent/no-such-model\": not found; no session can start")
	if h.app.kagent.agentSel != -1 {
		t.Errorf("row stays selected (%d), so it cannot be opened again", h.app.kagent.agentSel)
	}
}

func TestKagentPagesOfServerAndModel(t *testing.T) {
	h := kagentHarness(t, "on", "")
	h.app.kagentOpen(kagent.ObjectRef{Group: kagent.Group, Kind: kagent.KindAgent, Namespace: "kagent", Name: "spike-agent"})
	h.settle()
	h.wantTexts("agent asking for a tool", "Not offered: k8s_no_such_tool", "Tools asked but not offered")

	h.app.kagentOpen(kagent.ObjectRef{Group: kagent.Group, Kind: kagent.KindRemoteMCPServer, Namespace: "kagent", Name: "kagent-tool-server"})
	h.settle()
	h.wantTexts("server", "Discovery OK", "Asked but not offered:", "k8s_no_such_tool · by spike-agent", "Used by")

	h.app.kagentOpen(kagent.ObjectRef{Group: kagent.Group, Kind: kagent.KindModelConfig, Namespace: "kagent", Name: "spike-missing-secret"})
	h.settle()
	h.wantTexts("model", "API key Secret missing", "kagent/spike-no-such-secret · key OPENAI_API_KEY",
		"API key Secret or key missing", "Radar names the Secret and key; it never reads their values.")
	if err := h.tt.Click("Back to kagent"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.kagent.open != nil {
		t.Error("Back did not return to the workspace")
	}
}

func TestKagentDeniedAgentsReadUnknown(t *testing.T) {
	h := kagentHarness(t, "denied", "")
	h.wantTexts("denied", "Radar could not read every kagent object. Counts are lower bounds in what Radar can read.")
	if !strings.Contains(strings.Join(h.tt.Texts(), "\n"), "needs list agents.api.kagent.dev in kagent") {
		t.Errorf("no grant named; texts %q", h.tt.Texts())
	}
	if h.tt.HasText("2 prepared") {
		t.Errorf("Agent counts shown without access; texts %q", h.tt.Texts())
	}
}

func TestKagentNotInstalled(t *testing.T) {
	h := kagentHarness(t, "", "")
	h.wantTexts("not installed", "kagent is not installed")
	if h.app.kagentInstalled() {
		t.Error("the sidebar would show kagent on a cluster without it")
	}
}

func TestKagentWords(t *testing.T) {
	for _, c := range []struct {
		im   kagent.Impact
		want string
	}{
		{kagent.Impact{Count: 1, Consumers: "seen"}, "1 Agent"},
		{kagent.Impact{Count: 3, Consumers: "seen"}, "3 Agents"},
		{kagent.Impact{Count: 1, LowerBound: true, Consumers: "seen"}, "≥1 Agents"},
		{kagent.Impact{Consumers: "none"}, "No Agent uses it — may be staged"},
		{kagent.Impact{Consumers: "noneSeen"}, "No Agent consumers seen in what Radar can read"},
	} {
		if got := kagentConsumers(c.im); got != c.want {
			t.Errorf("%+v: %q, want %q", c.im, got, c.want)
		}
	}
	if got := kagentRevision("2bc5b5bda8ce826e84031e6d"); got != "2bc5b5bda8ce" {
		t.Errorf("revision %q", got)
	}
}
