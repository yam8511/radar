package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// serveAI answers the agent, investigation and MCP routes; f.mu is held.
func (f *fakeAPI) serveAI(w http.ResponseWriter, r *http.Request, p string) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if f.aiConsented == nil {
		f.aiConsented = map[string]bool{}
	}
	run := func(status string) map[string]any {
		return map[string]any{
			"id": "run-1", "kind": "Pod", "group": "", "namespace": "default", "name": "web-1",
			"context": "kind-demo", "agent": "claude", "profile": "safeguarded", "status": status,
			"preview": "The image tag does not exist", "createdAt": "2026-12-14T08:00:00Z",
		}
	}
	switch {
	case p == "/mcp":
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message\ndata: "+`{"jsonrpc":"2.0","id":1,"result":{"tools":[`+
			`{"name":"restart_workload","description":"Restart a workload.\nMore.","annotations":{"destructiveHint":true}},`+
			`{"name":"diagnose","description":"Diagnose one resource.","annotations":{"readOnlyHint":true}}]}}`+"\n\n")
	case p == "/api/agents" && f.routes[p] == nil:
		write(map[string]any{
			"agents": []map[string]any{
				{"name": "claude", "label": "Claude Code", "version": "2.1.0", "present": true, "supported": true, "questions": true,
					"profiles":        []string{"safeguarded", "full-local"},
					"consentSurfaces": map[string]string{"safeguarded": "claude-safe", "full-local": "claude-full"}},
				{"name": "gemini", "label": "Gemini", "present": true, "supported": false},
			},
			"enabled": true, "eligible": true, "consented": f.aiConsented,
		})
	case p == "/api/diagnose/consent":
		var b struct{ Surface string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.aiConsented[b.Surface] = true
		write(map[string]any{"ok": true, "consented": f.aiConsented})
	case p == "/api/diagnose/runs" && r.Method == http.MethodPost:
		var b aiStart
		_ = json.NewDecoder(r.Body).Decode(&b)
		if !f.aiConsented[b.Agent+map[string]string{"safeguarded": "-safe", "full-local": "-full"}[b.Profile]] {
			w.WriteHeader(http.StatusForbidden)
			write(map[string]any{"error": "AI disclosure not acknowledged for this execution profile"})
			return
		}
		write(run("running"))
	case p == "/api/diagnose/runs":
		write(map[string]any{"runs": []map[string]any{run(orDefault(f.aiStatus, "done"))}})
	case p == "/api/diagnose/runs/run-1":
		write(run(orDefault(f.aiStatus, "running")))
	case p == "/api/diagnose/runs/run-1/turns":
		write(map[string]any{"ok": true})
	case f.routes[p] != nil:
		f.routes[p].(func(http.ResponseWriter, *http.Request))(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
		write(map[string]any{"error": "not found"})
	}
}

// aiStream replays one finished turn, as the server replays a run, then
// stays open for more.
func (f *fakeAPI) aiStream(w http.ResponseWriter, r *http.Request) {
	fl := w.(http.Flusher)
	events := []string{
		`{"type":"turn"}`,
		`{"type":"phase","phase":"ready","model":"claude-opus-5-5","toolCount":25}`,
		`{"type":"thinking","token":"I'll start with Radar's diagnose bundle."}`,
		`{"type":"step","step":{"id":"t1","tool":"mcp__radar__get_pod_logs","status":"running","summary":"{\"namespace\":\"default\",\"name\":\"web-1\"}"}}`,
		`{"type":"step","step":{"id":"t1","tool":"","status":"done","ms":1500}}`,
		`{"type":"done","diagnosis":{"summary":"The image tag does not exist","rootCause":"ImagePullBackOff on web:v99","certainty":"established",` +
			`"steps":[{"text":"Set the image back to web:v1","kind":"mitigate"}],"ruledOut":[{"hypothesis":"Node pressure"}],"report":"## Report\nThe tag is missing.","remediation":["Set the image back to web:v1"]}}`,
	}
	after := r.URL.Query().Get("after")
	for i, e := range events {
		if after != "" {
			continue
		}
		var probe struct{ Type string }
		_ = json.Unmarshal([]byte(e), &probe)
		fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", i+1, probe.Type, e)
	}
	fmt.Fprint(w, "event: replay_complete\ndata: {\"type\":\"replay_complete\"}\n\n")
	fl.Flush()
	f.mu.Lock()
	f.aiStatus = "done"
	f.mu.Unlock()
	<-r.Context().Done()
}

func openAI(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.app.setKind(pageAI)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.settle()
	return h
}

func TestAIInvestigationAsksForConsentThenFollowsTheRun(t *testing.T) {
	h := openAI(t)
	h.wantTexts("the agent card", "via Claude Code · Radar safeguards")
	h.app.ai.ask.text = "Why is web-1 failing?"
	h.settle()
	if err := h.tt.Click("Investigate"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.ai.consent == nil {
		t.Fatal("a run started without the disclosure being acknowledged")
	}
	if _, ok := h.api.lastWrite("/api/diagnose/runs"); ok {
		t.Fatal("the run was requested before consent")
	}
	h.wantTexts("the consent dialog", "Run an AI investigation with Radar safeguards?")
	if err := h.tt.Click("Approve & investigate"); err != nil {
		t.Fatal(err)
	}
	h.until("the run", func() bool { return h.app.ai.open != nil })
	w, _ := h.api.lastWrite("/api/diagnose/runs")
	var body aiStart
	if err := json.Unmarshal([]byte(w.body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Question != "Why is web-1 failing?" || body.Agent != "claude" || body.Profile != "safeguarded" {
		t.Errorf("started %+v", body)
	}
	r := h.app.ai.open
	h.until("the diagnosis", func() bool { return len(r.turns) == 1 && r.turns[0].diagnosis != nil })
	h.until("the run's status", func() bool { return r.run.Status == "done" })
	h.settle()
	h.wantTexts("the transcript", "Reading logs for pod default/web-1", "The image tag does not exist",
		"Established", "Set the image back to web:v1", "Why · Agent analysis", "AI-generated — review before applying")
	act := r.turns[0].activity
	if len(act) != 2 || act[0].step != nil || act[1].step == nil || act[1].step.Tool != "mcp__radar__get_pod_logs" {
		t.Errorf("activity %+v: want the text, then the tool call it led to, keeping the tool its start named", act)
	}
	if !h.tt.HasText("Send") {
		t.Error("a finished run offers no follow-up")
	}
}

func TestAIFollowUpIsSentToTheRun(t *testing.T) {
	h := openAI(t)
	h.api.mu.Lock()
	h.api.aiConsented["claude-safe"] = true
	h.api.mu.Unlock()
	h.app.loadAIAgents(false)
	h.settle()
	h.app.openAIRun(AIRun{ID: "run-1", Status: "running"})
	r := h.app.ai.open
	h.until("the run's status", func() bool { return r.run.Status == "done" })
	h.settle()
	r.followUp = "What changed the image?"
	h.settle()
	if err := h.tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	h.until("the question", func() bool { return r.sending == "" })
	w, ok := h.api.lastWrite("/api/diagnose/runs/run-1/turns")
	if !ok || !strings.Contains(w.body, "What changed the image?") {
		t.Fatalf("follow-up sent %+v", w)
	}
	h.api.mu.Lock()
	conn := h.api.writeConn[len(h.api.writeConn)-1]
	h.api.mu.Unlock()
	if w.method != http.MethodPost || conn != "conn-1" {
		t.Errorf("follow-up %s named connection %q", w.method, conn)
	}
}

func TestAIInvestigateFromAResource(t *testing.T) {
	h := newHarness(t)
	h.app.loadAIAgents(false)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.api.mu.Lock()
	h.api.aiConsented["claude-safe"] = true
	h.api.mu.Unlock()
	h.app.ai.agents.Consented = map[string]bool{"claude-safe": true}
	h.app.openDetail(h.app.item, "default", "web-1")
	h.settle()
	if err := h.tt.Click("Ask AI about this resource"); err != nil {
		t.Fatal(err)
	}
	h.until("the run", func() bool { return h.app.ai.open != nil })
	if h.app.page != pageAI {
		t.Errorf("page %q, want the investigation shown", h.app.page)
	}
	w, _ := h.api.lastWrite("/api/diagnose/runs")
	var body aiStart
	_ = json.Unmarshal([]byte(w.body), &body)
	if body.Kind != "Pod" || body.Namespace != "default" || body.Name != "web-1" || body.Question != "" {
		t.Errorf("started %+v", body)
	}
}

func TestMCPDialogListsTheServedTools(t *testing.T) {
	h := openAI(t)
	pinned := 0
	h.app.PinPort = func(port int) error { pinned = port; return nil }
	if err := h.tt.Click("Connect an AI tool (MCP)"); err != nil {
		t.Fatal(err)
	}
	h.until("the tools", func() bool { return h.app.ai.mcp != nil && h.app.ai.mcp.loaded })
	h.settle()
	m := h.app.ai.mcp
	if m.toolsErr != nil || len(m.tools) != 2 || m.tools[0].Name != "diagnose" || m.tools[0].write() || !m.tools[1].write() {
		t.Fatalf("tools %+v, err %v", m.tools, m.toolsErr)
	}
	h.wantTexts("the dialog", "http://127.0.0.1:9280/mcp", "Restart a workload.", "2 tools")
	if err := h.tt.Click("Keep port 9280"); err != nil {
		t.Fatal(err)
	}
	h.until("the pin", func() bool { return m.pinned })
	if pinned != 9280 {
		t.Errorf("pinned %d", pinned)
	}
}

func TestDescribeToolCall(t *testing.T) {
	for _, c := range []struct{ tool, args, want string }{
		{"diagnose", `{"kind":"Deployment","namespace":"shop","name":"api"}`, "Diagnosing Deployment shop/api"},
		{"mcp__radar__list_resources", `{"kind":"pods","namespace":"shop"}`, "Listing Pods in shop"},
		{"search", `{"query":"oom"}`, "Searching for “oom”"},
		{"something_new", ``, "Something New"},
	} {
		if got := describeToolCall(c.tool, c.args); got != c.want {
			t.Errorf("%s(%s) = %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}

func TestAIInvestigateButtonFollowsHealthAndLiveRuns(t *testing.T) {
	if !investigateProblem(ToneUnhealthy) || !investigateProblem(ToneAlert) || !investigateProblem(ToneDegraded) || investigateProblem(ToneHealthy) || investigateProblem(ToneNeutral) {
		t.Error("only degraded or worse should make the button prominent")
	}
	h := newHarness(t)
	h.app.loadAIAgents(false)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.app.openDetail(h.app.item, "default", "web-1")
	h.settle()
	h.wantNoTexts("a healthy pod", "Investigate", "Investigating…")
	h.app.ai.runs = []AIRun{{ID: "r1", Kind: "Pod", Namespace: "default", Name: "web-1", Context: h.app.context, Status: "running"}}
	h.settle()
	h.wantTexts("a live run", "Investigating…")
}
