package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/kagent"
	"github.com/skyhook-io/radar/pkg/substrate"
)

func TestKagentOverview(t *testing.T) {
	h := kagentHarness(t, "on", "on")
	h.wantTexts("cards", "6", "2 prepared", "3 blocked", "1 processing", "1 of 2", "Failing MCP servers", "2 of 3", "Models with credential problems",
		// 2+3+…+7 sessions across six Agents, one crashed in the first.
		"27", "Attributed sessions →", "Crashed attributed sessions in Agent Substrate", "All kagent sessions →")
	h.sbSays("attention", "· 7 configuration findings in 3 groups",
		"Declared dependency missing", "kagent · blocked (first reported cause) · no session can start",
		"Tool discovery failed", "Shared API key Secret: kagent/spike-no-such-secret", "Next step: ",
		"kagent's controller can't discover this server's tools; sessions may run without them.")
	h.sbSays("agents", "The latest change and the revision new sessions run are separate facts.", "No revision prepared", "2 sessions", "1 declared")

	h.click("Failing MCP servers")
	if v := h.app.kagent; v.tab != kagentTabServers || !v.problems {
		t.Fatalf("the card opened %q, problems %v", v.tab, v.problems)
	}
	h.wantTexts("servers with problems", "Showing servers with discovery problems.")
	h.app.kaShow(kagentTabOverview, false)
	h.settle()
	h.click("2 prepared")
	if v := h.app.kagent; v.tab != kagentTabAgents || v.problems {
		t.Fatalf("the Agents card opened %q, problems %v", v.tab, v.problems)
	}
}

// Without Substrate the sessions are unknown, with the reason, never zero.
func TestKagentSessionsUnknownWithoutSubstrate(t *testing.T) {
	h := kagentHarness(t, "on", "")
	h.wantTexts("sessions", "Unknown", "All kagent sessions →")
	if text := h.allText(); strings.Contains(text, "0 crashed") || strings.Contains(text, "Reading sessions") {
		t.Errorf("sessions without Substrate: %q", h.tt.Texts())
	}
	h.app.kaShow(kagentTabModels, false)
	h.settle()
	if h.app.kagent.showsSessions() {
		t.Error("the Models screen reads sessions it does not show")
	}
}

func TestKagentSessionLinks(t *testing.T) {
	h := kagentHarness(t, "on", "on")
	h.click("Crashed attributed sessions in Agent Substrate")
	if f := h.app.substrate.route.filter; h.app.page != pageSubstrate || f["kagent"] != "agentSession" || f["state"] != "crashed" || f["atespaces"] != "" {
		t.Fatalf("page %q, filter %v", h.app.page, f)
	}
	h.app.ns.picks = []string{"kagent", "team-b"}
	h.app.kaShowSessions("sessions", "")
	if f := h.app.substrate.route.filter; f["kagent"] != "sessions" || f["atespaces"] != "kagent,team-b" || f["state"] != "" {
		t.Errorf("filter %v", f)
	}
}

func TestKagentLists(t *testing.T) {
	h := kagentHarness(t, "on", "on")
	h.app.kaShow(kagentTabAgents, false)
	h.settle()
	h.wantTexts("all agents", "spike-agent", "broken-model")
	h.click("Problems 5")
	if h.tt.HasText("spike-agent") {
		t.Errorf("an Agent without problems shown under Problems; texts %q", h.tt.Texts())
	}
	h.app.kagent.query = "preparing"
	h.settle()
	h.sbSays("search counts the matches", "Problems\n1", "preparing-agent")
	if h.tt.HasText("broken-model") {
		t.Errorf("the search keeps others: %q", h.tt.Texts())
	}
	h.app.kagent.query = "nothing-like-it"
	h.settle()
	h.wantTexts("no match", "No Agents match your search.")

	h.app.kaShow(kagentTabServers, false)
	h.settle()
	if h.app.kagent.query != "" {
		t.Error("the search of one list narrows another")
	}
	h.wantTexts("servers", "Controller discovery is separate from what a running session can reach.", "Discovery OK", "Discovery failed", "Unknown", "k8s_no_such_tool")

	h.app.kaShow(kagentTabModels, false)
	h.settle()
	h.wantTexts("models", "Credential references name Secrets and keys; Radar never reads their values.", "API key Secret missing",
		"kagent/spike-no-such-secret", "key OPENAI_API_KEY", "Model providers", "kagent 1.0.1 does not report ModelProviderConfig status.", "No ModelProviderConfigs in this scope.")
}

func TestKagentRowOpensItsPage(t *testing.T) {
	h := kagentHarness(t, "on", "")
	h.app.kaShow(kagentTabAgents, false)
	h.settle()
	h.click("Open Agent kagent/broken-model")
	if d := h.app.detail; d == nil || d.name != "broken-model" || !d.full || h.app.page != pageKagent {
		t.Fatalf("detail %+v on %q", d, h.app.page)
	}
	h.app.closeDetail()
	h.settle()
	h.click("spike-missing-secret")
	if d := h.app.detail; d == nil || d.item.Kind != kagent.KindModelConfig {
		t.Fatalf("the model link opened %+v", d)
	}
}

// The three kinds' own lists are the workspace's screens.
func TestKagentKindsListInTheWorkspace(t *testing.T) {
	h := kagentHarness(t, "on", "")
	for kind, tab := range kaKindTab {
		h.app.setKind(pageHome)
		it, ok := h.app.catalog.ForRef(kind, kagent.Group)
		if !ok {
			t.Fatalf("no %s", kind)
		}
		h.app.setKind(it.ID())
		h.settle()
		if h.app.page != pageKagent || h.app.kagent.tab != tab || !h.app.sbScreenListed(it) {
			t.Errorf("%s lists on %q %q", kind, h.app.page, h.app.kagent.tab)
		}
	}
}

func TestKagentNarrowFoldsColumns(t *testing.T) {
	h := kagentHarness(t, "on", "on")
	h.tt.SetSize(1600, 900)
	h.app.kaShow(kagentTabAgents, false)
	h.settle()
	h.sbSays("wide", "NEW SESSIONS RUN")
	h.tt.SetSize(900, 900)
	h.tt.Frame()
	h.tt.Frame()
	h.tt.Frame()
	h.sbSays("narrow", "New sessions: No revision prepared", "2 sessions")
	if strings.Contains(h.allText(), "NEW SESSIONS RUN") {
		t.Errorf("a narrow pane keeps the columns: %q", h.tt.Texts())
	}
	h.app.kaShow(kagentTabModels, false)
	h.settle()
	h.sbSays("narrow models", "Used by: ")
}

func TestKagentLegacy(t *testing.T) {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.kagent = "legacy"
	h.api.mu.Unlock()
	h.app.post(h.app.refreshCluster)
	h.settle()
	h.app.setKind(pageKagent)
	h.settle()
	h.wantTexts("legacy", "kagent workspace requires kagent 1.x",
		"Radar detected the older kagent.dev API. The workspace supports api.kagent.dev, used by kagent 1.x. You can browse the installed resources from the sidebar.")
	h.click("Open Agents")
	if h.app.page != "" || h.app.item.Group != kagentLegacyGroup {
		t.Errorf("opened %q %+v", h.app.page, h.app.item)
	}
}

func TestKagentErrors(t *testing.T) {
	h := kagentHarness(t, "on", "")
	v := h.app.kagent
	v.ws.ok, v.ws.err = false, &APIError{Status: 503, Code: "kind_sync_pending", Message: "loading"}
	h.tt.Frame()
	h.wantTexts("syncing", "Reading kagent configuration…")
	v.ws.err = &APIError{Status: 500, Message: "boom"}
	h.tt.Frame()
	h.wantTexts("failed", "Could not read kagent", "boom")
	v.ws.ok, v.wsAt = true, time.Now().Add(-3*time.Minute)
	h.tt.Frame()
	h.wantTexts("stale", "Last refresh failed: boom · showing data from 3m ago")
}

func TestKagentUnusedFindingsFoldApart(t *testing.T) {
	w := kagentFixture(t, false)
	ref := kagent.ObjectRef{Group: kagent.Group, Kind: kagent.KindRemoteMCPServer, Namespace: "staged", Name: "later"}
	w.Findings = append(w.Findings, kagent.ObjectFinding{ID: "later", Subject: ref, Severity: kagent.SeverityWarning, Reason: kagent.ReasonToolDiscoveryFailed, Affects: &kagent.Impact{Consumers: "none"}})
	w.Groups = append([]kagent.AttentionGroup{{ID: "later", Severity: kagent.SeverityWarning, Findings: []string{"later"}}}, w.Groups...)
	att := w.attention(nil)
	if len(att.unused) != 1 || att.unusedLabel != "1 MCP server" || att.unusedBound || len(att.active) != len(w.Groups)-1 {
		t.Fatalf("%+v", att)
	}
	if att.active[0].Severity != kagent.SeverityCritical {
		t.Errorf("%+v leads", att.active[0])
	}
	if own := w.attention(&ref); len(own.active) != 1 || len(own.unused) != 0 {
		t.Errorf("on its own page it folds: %+v", own)
	}
	if got := kagentFindingDetail(w.Findings[len(w.Findings)-1]); !strings.HasSuffix(got, "No Agent uses it — may be staged.") {
		t.Error(got)
	}

	h := kagentHarness(t, "on", "")
	h.tt.SetSize(1280, 1300)
	h.app.kagent.ws.data = w
	h.settle()
	h.wantTexts("folded", "1 MCP server", "no Agent uses — may be staged")
	if h.tt.HasText("later") {
		t.Error("the fold starts open")
	}
	h.click("1 MCP server")
	h.wantTexts("unfolded", "later")
}

func TestKagentMessagePreview(t *testing.T) {
	short := "connection refused"
	if got := kaPreview(short); got != short {
		t.Error(got)
	}
	long := "failed to discover tools from the server at its address: dial tcp " + strings.Repeat("x", 200) + " lookup: no such host"
	got := kaPreview(long)
	if !strings.HasPrefix(got, "failed to discover tools from the server at its address … ") || !strings.HasSuffix(got, "no such host") || len([]rune(got)) > 160 {
		t.Errorf("%q", got)
	}
	f := kagent.ObjectFinding{Reason: kagent.ReasonToolDiscoveryFailed, Message: "one\ntwo"}
	if p, whole := kaMessages(f, nil, nil); p != "one" || whole != "one\ntwo" {
		t.Errorf("%q %q", p, whole)
	}
	f.Message = "one"
	if p, whole := kaMessages(f, []kagent.ObjectFinding{{}}, map[string]kagent.ReadingView{kagent.ObjectRef{}.Key(): {Message: "one"}}); p != "one" || whole != "" {
		t.Errorf("the same words twice: %q %q", p, whole)
	}
}

func TestKagentStatusWords(t *testing.T) {
	yes, no := true, false
	view := func(s kagent.State) kagent.ReadingView { return kagent.ReadingView{State: s, Text: "own words"} }
	for _, c := range []struct {
		r       kagent.ReadingView
		failing *bool
		want    string
	}{
		{view(kagent.StateStale), &yes, "Not processed · last discovery failed"},
		{view(kagent.StateStale), &no, "Latest change not processed"},
		{view(kagent.StateNotReady), nil, "Not accepted"},
		{view(kagent.StateFailed), nil, "Discovery failed"},
		{view(kagent.StateReady), nil, "Discovery OK"},
		{view(kagent.StateDiscoveryOff), &no, "Discovery disabled"},
		{view(kagent.StateNotReported), &no, "Discovery not reported"},
		{view("other"), &no, "own words"},
	} {
		if got := kaMCPStatus(c.r, c.failing); got != c.want {
			t.Errorf("%s: %q, want %q", c.r.State, got, c.want)
		}
	}
	if got := kaMCPReading(kagent.Reading{State: kagent.StateStale, Previous: &kagent.Reading{State: kagent.StateFailed}}); got != "Not processed · last discovery failed" {
		t.Error(got)
	}
	if got := kaModelStatus(kagent.ReadingView{State: kagent.StateFailed, Condition: "Accepted"}); got != "Not accepted" {
		t.Error(got)
	}
}

func TestKagentUnknownIsNeverZero(t *testing.T) {
	w := kagentFixture(t, true)
	if n, lines := kaAgentCard(&w); n != "Unknown" || lines != nil {
		t.Errorf("denied Agents read %q %v", n, lines)
	}
	if got := kaOf(kagent.Count{N: 1, LowerBound: true}, kagent.Count{N: 4, LowerBound: true}); got != "≥1" {
		t.Errorf("a partial total is shown: %q", got)
	}
	w.Coverage["models"] = integration.KindCoverage{State: integration.KindCoveragePartial, DeniedNamespaces: []string{"x"}}
	if got := kaEmpty(&w, "models", "models", "gpt"); got != "No models match in what Radar could read." {
		t.Error(got)
	}
	if got := kaEmpty(&w, "models", "models", ""); got != "No models visible: no access in x." {
		t.Error(got)
	}
	delete(w.Coverage, "modelProviders")
	if got := kaEmpty(&w, "modelProviders", "ModelProviderConfigs", ""); got != "This kind is not installed." {
		t.Error(got)
	}
	text, grant := kaModelState(&kagent.DependencyState{State: "unread", Unread: "denied", Ref: kagent.ObjectRef{Group: kagent.Group, Namespace: "ml"}})
	if text != "Unread · needs " || grantText(grant) != "list modelconfigs (api.kagent.dev) in namespace ml" {
		t.Errorf("%q %q", text, grantText(grant))
	}
	head, subs := kaServersText(kagent.AgentView{Incomplete: true, MCPServers: kagent.MCPSummary{Declared: 2, Failing: 1, Absent: 1, NotPermitted: 3}})
	if head != "≥2 declared · 1 failing" || strings.Join(subs, "|") != "1 absent|3 not permitted" {
		t.Error(head, subs)
	}
}

func TestKagentRuntime(t *testing.T) {
	connected := subStatus{substrateStatus: substrateStatus{APITier: substrateapi.APITier{State: "connected"}}}
	row := func(name string, n int, complete bool) kaSessionRow {
		r := kaSessionRow{Crashed: 1}
		r.Agent = substrate.KagentAgent{Namespace: "a", Name: name}
		r.Sessions.Total, r.Complete = n, complete
		return r
	}
	r := &kaRuntime{}
	if _, _, known := r.totals(); known || r.unavailable(nil) != "Reading sessions from Substrate…" {
		t.Errorf("before any read: %q", r.unavailable(nil))
	}
	r.status = loaded[subStatus]{ok: true, data: connected}
	r.summary = loaded[kaSummary]{ok: true, data: kaSummary{APITier: connected.APITier, Rows: []kaSessionRow{row("x", 2, true), row("y", 3, true)}}}
	if n, crashed, known := r.totals(); !known || kaCount(n) != "5" || kaCount(crashed) != "2" {
		t.Errorf("%v %v %v", n, crashed, known)
	}
	r.summary.data.Rows[1].Complete = false
	if n, _, _ := r.totals(); kaCount(n) != "≥5" {
		t.Errorf("an Agent read in part counts exactly: %v", n)
	}
	r.summary.data.Rows[1].Complete, r.summary.data.cut = true, true
	if n, _, _ := r.totals(); kaCount(n) != "≥5" || r.complete() {
		t.Errorf("missing pages count exactly: %v", n)
	}
	r.status.data.APITier = substrateapi.APITier{State: "notConfigured"}
	if r.rows() != nil || strings.Contains(r.unavailable(nil), "Reading") {
		t.Errorf("rows of a connection that is gone: %q", r.unavailable(nil))
	}
	r = &kaRuntime{status: loaded[subStatus]{err: &APIError{Status: http.StatusForbidden, Message: "no"}}}
	if got := r.unavailable(nil); got != "You can’t list kagent Agents in namespace this scope, so Radar can’t say which actors are this Agent’s sessions." {
		t.Error(got)
	}
}

func TestKagentSummaryReadsEveryPage(t *testing.T) {
	fail := false
	c := NewClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset := r.URL.Query().Get("offset")
		if offset != "0" && fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"rows": []any{map[string]any{"agent": map[string]any{"namespace": "a", "name": "n" + offset}, "complete": true}},
			"total": 3, "offset": json.Number(offset), "lowerBound": offset == "2"})
	}), "x")
	s, err := c.kaSummary(t.Context(), []string{"a"})
	if err != nil || len(s.Rows) != 3 || s.Rows[2].Agent.Name != "n2" || !s.LowerBound || s.cut {
		t.Errorf("%+v %v", s, err)
	}
	fail = true
	if s, err = c.kaSummary(t.Context(), []string{"a"}); err != nil || len(s.Rows) != 1 || !s.cut {
		t.Errorf("a failed later page: %+v %v", s, err)
	}
}
