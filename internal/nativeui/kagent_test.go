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
		write(map[string]any{"apiTier": substrateFixture("on").APITier, "rows": rows, "total": len(rows), "lowerBound": false, "limit": 1000, "offset": 0})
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
	h.api.substrate = cond(sessions == "", "notConfigured", "on")
	h.api.mu.Unlock()
	h.app.post(h.app.refreshCluster)
	h.settle()
	h.app.showPage(pageKagent)
	h.settle()
	h.settle() // the sessions are asked for once the connection answered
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

func TestKagentDeniedAgentsReadUnknown(t *testing.T) {
	h := kagentHarness(t, "denied", "")
	h.wantTexts("denied", "Radar could not read every kagent object. Counts are lower bounds in what Radar can read.",
		"agents: no access in kagent. Needs list agents (api.kagent.dev) in namespace kagent", "No access to Agents.")
	if h.tt.HasText("2 prepared") {
		t.Errorf("Agent counts shown without access; texts %q", h.tt.Texts())
	}
}

func TestKagentNotInstalled(t *testing.T) {
	h := kagentHarness(t, "", "")
	h.wantTexts("not installed", "kagent is not installed", "This cluster serves no api.kagent.dev resources.")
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
	if got := kaRevisionText("2bc5b5bda8ce826e84031e6d"); got != "2bc5b5bda8ce" {
		t.Errorf("revision %q", got)
	}
}
