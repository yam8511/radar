package nativeui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestExampleInvestigationIsTheWebs(t *testing.T) {
	web, err := os.ReadFile("../../web/src/components/diagnose/exampleInvestigation.events.json")
	if err != nil {
		t.Skip("the web sources are not here")
	}
	lf := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	if !bytes.Equal(lf(web), lf(exampleInvestigation)) {
		t.Error("example_investigation.json is no longer the web's example; copy it again")
	}
}

func exampleView() *aiRunView {
	r := newAIRunView(exampleRun())
	a := &App{ai: newAIView()}
	for i, e := range exampleEvents() {
		a.applyAIEvent(r, e, i+1)
	}
	a.applyAIEvent(r, AIStreamEvent{Type: "replay_complete"}, 0)
	return r
}

func TestExampleEvidenceBacksEveryClaim(t *testing.T) {
	r := exampleView()
	cur := r.assessment()
	if cur < 0 {
		t.Fatal("the example has no assessment")
	}
	ev := r.evidenceOf()
	d := r.turns[cur].diagnosis
	items := ev.resolve(d, cur)
	want := []struct{ role, kind string }{{"cause", "changes"}, {"symptom", "events"}, {"cause", "resource"}, {"context", "logs"}}
	if len(items) != len(want) {
		t.Fatalf("%d items, want %d", len(items), len(want))
	}
	for i, w := range want {
		it := items[i]
		if it.obs == nil {
			t.Errorf("item %d (%s) names no card: %s", i, it.Claim, it.lost)
			continue
		}
		if it.Role != w.role || it.obs.group.kind != w.kind {
			t.Errorf("item %d is %s on %s, want %s on %s", i, it.Role, it.obs.group.kind, w.role, w.kind)
		}
	}
	parts, placed := placeStory(splitStory(d.Report, func(string) int { return -1 }), items)
	if len(placed) != 3 {
		t.Errorf("%d cards in the story, want 3", len(placed))
	}
	for _, p := range parts {
		if strings.Contains(p.prose, "[[radar") {
			t.Errorf("a marker is left in %q", p.prose)
		}
	}
	text := r.assessmentText(d, "sample-cluster", items, []*evObservation{items[0].obs}, nil, nil)
	for _, s := range []string{"**Deployment guestbook/guestbook-ui**", "via Claude Code", "Evidence (Radar):", " · Cause", "Next step: "} {
		if !strings.Contains(text, s) {
			t.Errorf("the copied assessment lacks %q:\n%s", s, text)
		}
	}
}

func TestExampleShowsBothPanes(t *testing.T) {
	h := openAI(t)
	h.tt.SetSize(1500, 1000)
	h.app.openAIRun(exampleRun())
	h.settle()
	h.settle()
	h.wantTexts("the example", "A sample investigation from a test cluster, not from yours. It is read-only.", "Activity", "Assessment", "Why · Agent analysis", "Next steps", "Cause")
	h.wantNoTexts("a read-only run", "Apply…", "Send", "Explain simply")
	if n := h.api.hits("/api/diagnose/runs/example/stream"); n != 0 {
		t.Errorf("the example asked the server %d times", n)
	}
	h.app.ai.open.payload = h.app.ai.open.evidenceOf().source[0].step
	h.settle()
	h.wantTexts("the payload", "  \"resource\": {")
}

func TestNarrowRunHasTabs(t *testing.T) {
	h := openAI(t)
	h.tt.SetSize(900, 800)
	h.app.openAIRun(exampleRun())
	h.settle()
	h.settle()
	r := h.app.ai.open
	if r.pane != paneFindings {
		t.Fatalf("a finished run opens on %s", r.pane)
	}
	h.wantNoTexts("Findings", "Jump to latest")
	h.click("Activity")
	h.settle()
	h.wantTexts("Activity", "View Findings →")
	h.click("View Findings →")
	if r.pane != paneFindings {
		t.Error("the completion card does not lead to Findings")
	}
}

func TestStoryGrammar(t *testing.T) {
	ref := func(s string) int { return map[string]int{"ev_a": 1}[s] }
	parts := splitStory("First [[radar:evidence=0]] here.\n\n[[radar:evidence=2|compact]]\n\nCode `[[radar:evidence=3]]` stays.\n\n```\n[[radar:evidence=4]]\n```\n\n> [[radar:evidence=5]]\n\n[[radar:evidence-ref=ev_a]]", ref)
	var cards, mentions []int
	for _, p := range parts {
		if p.card {
			cards = append(cards, p.item)
		}
		for _, m := range p.mentions {
			mentions = append(mentions, m.item)
		}
	}
	if !reflect.DeepEqual(cards, []int{2, 1}) || !reflect.DeepEqual(mentions, []int{0}) {
		t.Errorf("cards %v, mentions %v", cards, mentions)
	}
	if !parts[1].compact {
		t.Error("|compact was not read")
	}
}

func TestStoryPlacesAMentionUnderItsParagraph(t *testing.T) {
	o := &evObservation{title: "Kubernetes events"}
	items := []evItem{{obs: o}, {obs: o, index: 1}, {lost: "unlinked"}}
	parts, _ := placeStory(splitStory("The pull fails [[radar:evidence=0]].\n\nAgain [[radar:evidence=1]] and [[radar:evidence=2]] and [[radar:evidence=9]].", nil), items)
	if len(parts) != 3 || parts[0].prose != "The pull fails." || !parts[1].card {
		t.Fatalf("parts %+v", parts)
	}
	want := "Again [↗ Kubernetes events](#radar-evidence-1) and *(unverified)* and *(unknown citation)*."
	if parts[2].prose != want {
		t.Errorf("got %q\nwant %q", parts[2].prose, want)
	}
}

func evidenceStep(id, tool, args, result string) *aiActivity {
	ok := false
	return &aiActivity{step: &AIStep{ID: id, Tool: "mcp__radar__" + tool, Status: "done", Summary: args, Result: result, IsError: &ok, RadarEvidence: true, EvidenceRef: "ev_" + id}}
}

func TestCitationOfTwoResultsIsNotGuessed(t *testing.T) {
	pin := aiPin{"Deployment", "apps", "shop", "api"}
	logs := `{"workload":"deployments/shop/api","pods":2,"logs":[` +
		`{"pod":"api-1","container":"api","logs":{"lines":["ERROR dial tcp"],"totalLines":9,"matchedLines":1}},` +
		`{"pod":"api-2","container":"api","logs":{"lines":["ok"],"totalLines":9,"matchedLines":1}}]}`
	turns := []*aiTurn{{done: true, activity: []*aiActivity{evidenceStep("a", "get_workload_logs", `{"kind":"deployment","namespace":"shop","name":"api"}`, logs)}}}
	ev := projectEvidence(pin, turns)
	if len(ev.groups) != 2 {
		t.Fatalf("%d cards, want one per container", len(ev.groups))
	}
	if o := ev.groups[0].latest; o.tone != evWarning || o.tier != tierSupporting || ev.groups[1].latest.tone != evNone {
		t.Error("only the stream with an error line should stand out")
	}
	ns, api1 := "shop", "api-1"
	item := func(s *AIEvidenceSubject) AIEvidenceItem {
		return AIEvidenceItem{Status: "linked", Ref: "ev_a", Role: "symptom", Claim: "x", Subject: s}
	}
	d := &AIDiagnosis{Evidence: []AIEvidenceItem{item(nil), item(&AIEvidenceSubject{Kind: "Pod", Namespace: &ns, Name: &api1}), {Status: "linked", Ref: "ev_none", Role: "cause"}}}
	got := ev.resolve(d, 0)
	if got[0].obs != nil || got[0].lost != "unplaced" {
		t.Errorf("an ambiguous citation became %+v", got[0])
	}
	if got[1].obs == nil || got[1].obs.subject.name != "api-1" {
		t.Errorf("a named Pod became %+v", got[1])
	}
	if got[2].lost != "unlinked" {
		t.Errorf("an unknown result became %q", got[2].lost)
	}
}

func TestFailedAndOddResultsAreGapsNotCards(t *testing.T) {
	yes := true
	failed := evidenceStep("a", "get_events", `{}`, `{"error":"events is forbidden"}`)
	failed.step.IsError = &yes
	turns := []*aiTurn{{done: true, activity: []*aiActivity{
		failed,
		evidenceStep("b", "get_changes", `{"namespace":"shop"}`, `{"changes":"many"}`),
		evidenceStep("c", "issues", `{"namespace":"shop"}`, `not json`),
		evidenceStep("d", "a_new_tool", `{}`, `{"anything":1}`),
	}}}
	ev := projectEvidence(aiPin{}, turns)
	if len(ev.groups) != 0 {
		t.Errorf("%d cards from unreadable results", len(ev.groups))
	}
	open, _ := ev.limitLines()
	text := strings.Join(open, "\n")
	for _, s := range []string{"Kubernetes events: events is forbidden", "Recent changes: Radar couldn't summarize", "Issue scan: Radar couldn't summarize"} {
		if !strings.Contains(text, s) {
			t.Errorf("gaps lack %q:\n%s", s, text)
		}
	}
}

const diagnoseHealthy = `{"resource":{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"api","namespace":"shop"}},"relatedIssues":[],"startupBlockers":[],"events":[],"recentChanges":[],"podNames":["api-1"]}`

func TestACheckAfterAChangeRetiresWhatItDidNotFind(t *testing.T) {
	pin := aiPin{"Deployment", "apps", "shop", "api"}
	args := `{"kind":"Deployment","group":"apps","namespace":"shop","name":"api"}`
	before := strings.Replace(diagnoseHealthy, `"relatedIssues":[]`, `"relatedIssues":[{"id":"i1","kind":"Deployment","group":"apps","namespace":"shop","name":"api","severity":"critical","reason":"ImagePullBackOff","message":"no such tag"}]`, 1)
	turns := []*aiTurn{
		{done: true, activity: []*aiActivity{evidenceStep("a", "diagnose", args, before)}},
		{done: true, activity: []*aiActivity{evidenceStep("b", "diagnose", args, diagnoseHealthy)}},
	}
	find := func(ev *aiEvidence) *evGroup {
		for _, g := range ev.groups {
			if g.kind == "issue" {
				return g
			}
		}
		t.Fatal("no issue card")
		return nil
	}
	if find(projectEvidence(pin, turns)).past() {
		t.Error("a follow-up that only looked again retired the issue")
	}
	turns[1].verify = true
	ev := projectEvidence(pin, turns)
	if !find(ev).past() {
		t.Error("a check that found no issue left it as current")
	}
	if n := len(ev.signals(nil)); n != 0 {
		t.Errorf("%d signals from an issue that is over", n)
	}
	if len(projectEvidence(pin, turns[:1]).signals(nil)) == 0 {
		t.Error("a healthy verdict would hide a critical issue")
	}
}

func TestPrometheusQueryIsTheTargetsOnlyWhenEverySelectorSaysSo(t *testing.T) {
	ev := &aiEvidence{target: aiPin{"Deployment", "apps", "shop", "api"}, pods: map[string]bool{"api-1": true}}
	sel := func(pairs ...string) payload {
		var m []any
		for i := 0; i < len(pairs); i += 3 {
			m = append(m, payload{"label": pairs[i], "op": pairs[i+1], "value": pairs[i+2]})
		}
		return payload{"matchers": m}
	}
	for _, c := range []struct {
		name string
		in   []payload
		want evRelevance
	}{
		{"its Pods", []payload{sel("namespace", "=", "shop", "pod", "=~", "api-1")}, onTarget},
		{"a pattern that could match a neighbour", []payload{sel("namespace", "=", "shop", "pod", "=~", "api-.*")}, nearIt},
		{"the namespace alone", []payload{sel("namespace", "=", "shop")}, elsewhere},
		{"one selector elsewhere", []payload{sel("namespace", "=", "shop", "deployment", "=", "api"), sel("namespace", "=", "other", "deployment", "=", "api")}, elsewhere},
	} {
		if got := ev.queryRelevance(c.in, false); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func applyRun(t *testing.T, managed string) (*harness, *aiRunView) {
	h := openAI(t)
	h.tt.SetSize(1500, 1200)
	h.app.ai.agents.Agents[0].Apply = true
	run := AIRun{ID: "run-1", Kind: "Pod", Namespace: "default", Name: "web-1", Agent: "claude", Status: "done", ManagedBy: managed, Context: "kind-demo"}
	r := newAIRunView(run)
	h.app.ai.open = r
	for i, e := range []AIStreamEvent{
		{Type: "turn"},
		{Type: "done", Diagnosis: &AIDiagnosis{Summary: "The tag is missing", RootCause: "Bad tag", Certainty: "likely", RecommendedIndex: 1,
			Steps: []AIDiagnosisStep{{Text: "Set the image back to web:v1", Kind: "mitigate", Precondition: "If the old tag still exists"}}}},
		{Type: "replay_complete"},
	} {
		h.app.applyAIEvent(r, e, i+1)
	}
	h.until("the run's summary", func() bool { return h.api.hits("/api/diagnose/runs/run-1") > 0 })
	h.settle()
	r.run = run
	r.run.Status = "done"
	h.settle()
	return h, r
}

func TestApplyIsConfirmedAndSpendsTheAssessment(t *testing.T) {
	h, r := applyRun(t, "")
	h.click("Apply…")
	h.settle()
	h.wantTexts("the confirmation", "Apply this fix?", "Cluster: ", "The agent said this applies only if: the old tag still exists. Radar has not checked that condition.")
	if _, ok := h.api.lastWrite("/api/diagnose/runs/run-1/turns"); ok {
		t.Fatal("the fix was sent before it was confirmed")
	}
	h.click("Apply fix")
	h.until("the turn", func() bool { return r.sending == "" })
	w, _ := h.api.lastWrite("/api/diagnose/runs/run-1/turns")
	var body aiTurnBody
	_ = json.Unmarshal([]byte(w.body), &body)
	if !body.Apply || body.Fix != "Set the image back to web:v1" || body.Question != "" {
		t.Errorf("sent %s", w.body)
	}
	if ok, _ := r.applyOffer(true); ok {
		t.Error("the same fix is still on offer")
	}
}

func TestApplyToAManagedObjectNeedsAnAcknowledgment(t *testing.T) {
	h, r := applyRun(t, "Argo CD")
	h.click("Apply…")
	h.settle()
	h.wantTexts("the warning", "Argo CD manages this object. It may revert a change made here; a lasting fix belongs in its source.")
	_ = h.tt.Click("Apply fix")
	h.settle()
	if r.sending != "" || r.applying == nil {
		t.Fatal("applied without the acknowledgment")
	}
	h.click("Apply it here anyway")
	h.settle()
	h.click("Apply fix")
	h.until("the turn", func() bool { _, ok := h.api.lastWrite("/api/diagnose/runs/run-1/turns"); return ok })
}

func TestApplyIsNotOfferedOnceTheIssueIsUnconfirmed(t *testing.T) {
	h, r := applyRun(t, "")
	if ok, _ := r.applyOffer(true); !ok {
		t.Fatal("a plain recommended fix is not offered")
	}
	if ok, _ := r.applyOffer(false); ok {
		t.Error("offered for an agent that cannot apply")
	}
	r.run.IssueID = "i1"
	for _, c := range []struct {
		s    *aiOriginalIssue
		want bool
	}{{nil, false}, {&aiOriginalIssue{Status: "active", Reason: "detected"}, true}, {&aiOriginalIssue{Status: "unknown", Reason: "incomplete_read"}, false},
		{&aiOriginalIssue{Status: "unknown", Reason: "recently_stable"}, true}, {&aiOriginalIssue{Status: "cleared"}, false}} {
		r.originalIssue = c.s
		if ok, why := r.applyOffer(true); ok != c.want {
			t.Errorf("issue %+v: offered %v (%s)", c.s, ok, why)
		}
	}
	r.run.IssueID, r.originalIssue = "", nil
	h.app.applyAIEvent(r, AIStreamEvent{Type: "turn", Question: "and now?"}, 10)
	h.app.applyAIEvent(r, AIStreamEvent{Type: "step", Step: evidenceStep("z", "get_events", `{}`, `{"events":[]}`).step}, 11)
	if ok, _ := r.applyOffer(true); ok {
		t.Error("offered while newer evidence arrives")
	}
}

func TestOriginalIssueIsShown(t *testing.T) {
	h, r := applyRun(t, "")
	h.route("/api/diagnose/runs/run-1/original-issue", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"cleared","reason":"healthy_target","category":"image_pull_failed","checkedAt":"2026-12-17T08:00:00Z"}`))
	})
	r.run.IssueID = "i1"
	h.app.checkOriginalIssue(r)
	h.until("the issue", func() bool { return r.originalIssue != nil })
	h.settle()
	h.wantTexts("the original issue", "Original issue · Image pull failed", "Cleared", "Earlier assessment")
	h.wantNoTexts("a cleared issue", "Apply…")
}

func TestClosedRunKeepsWhatWasRead(t *testing.T) {
	h, r := applyRun(t, "")
	h.app.applyAIEvent(r, AIStreamEvent{Type: "turn", Apply: true}, 10)
	r.lost()
	h.settle()
	h.settle()
	h.wantTexts("a closed run", "This investigation is closed and read-only.", "The tag is missing", "Outcome unknown")
	h.wantNoTexts("a closed run", "Send", "Apply…")
}

func TestQuestionOnlyRunOffersItsFocus(t *testing.T) {
	h := openAI(t)
	h.tt.SetSize(1500, 1200)
	r := newAIRunView(AIRun{ID: "run-1", Question: "why is checkout slow?", Agent: "claude", Status: "done"})
	h.app.ai.open = r
	ns, name := "shop", "api"
	args := `{"kind":"Deployment","group":"apps","namespace":"shop","name":"api"}`
	run := r.run
	for i, e := range []AIStreamEvent{
		{Type: "turn"},
		{Type: "step", Step: evidenceStep("a", "diagnose", args, diagnoseHealthy).step},
		{Type: "done", Diagnosis: &AIDiagnosis{Summary: "api is short of CPU", RootCause: "Throttled",
			Evidence: []AIEvidenceItem{{Status: "linked", Ref: "ev_a", Role: "cause", Claim: "limits", Subject: &AIEvidenceSubject{Kind: "Deployment", Namespace: &ns, Name: &name, Observation: &[]string{"resource"}[0]}}}}},
		{Type: "replay_complete"},
	} {
		h.app.applyAIEvent(r, e, i+1)
	}
	h.until("the run's summary", func() bool { return r.run.Name != "" })
	h.settle()
	r.run = run
	h.settle()
	h.settle()
	h.wantTexts("the focus", "Focused on", "Deployment shop/api", "Choose another resource…")
	h.app.askAgain(r, &aiPin{"Deployment", "apps", "shop", "api"})
	if q := h.app.ai.ask; h.app.ai.open != nil || q.text != "why is checkout slow?" || q.pin == nil || q.pin.Name != "api" {
		t.Errorf("the composer holds %+v", q)
	}
}

func TestEveryToolResultReads(t *testing.T) {
	pin := aiPin{"Deployment", "apps", "shop", "api"}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, c := range []struct{ tool, args, result, kind, title string }{
		{"list_resources", `{"kind":"pods","namespace":"shop"}`, `[{"kind":"Pod","name":"a","namespace":"shop","status":"Running"}]`, "inventory", "Pods in shop"},
		{"get_events", `{"namespace":"shop"}`, `{"events":[{"type":"Warning","reason":"BackOff","message":"m","count":3,"lastTimestamp":"` + now + `"}]}`, "events", "Kubernetes events"},
		{"get_pod_logs", `{"namespace":"shop","name":"a"}`, `{"lines":["x"],"totalLines":1,"matchedLines":1,"container":"c"}`, "logs", "Current logs · a / c"},
		{"get_changes", `{"namespace":"shop"}`, `{"changes":[{"kind":"ConfigMap","namespace":"shop","name":"cm","changeType":"update","timestamp":"` + now + `"}]}`, "changes", "Recent changes"},
		{"top_resources", `{"kind":"pods"}`, `{"kind":"pods","items":[{"kind":"Pod","name":"a","namespace":"shop","cpuMilli":12}]}`, "ranking", "Top pods by cpu"},
		{"get_helm_release", `{"namespace":"shop","name":"api"}`, `{"name":"api","namespace":"shop","status":"failed","chart":"api","chartVersion":"1.0.0","revision":3}`, "helm", "Helm release shop/api"},
		{"get_subject_permissions", `{}`, `{"subject":{"kind":"ServiceAccount","namespace":"shop","name":"x"},"accessCheck":{"verb":"list","resource":"pods","allowed":false}}`, "permissions", "ServiceAccount shop/x cannot list pods"},
		{"get_cluster_audit", `{}`, `{"findings":[{"resource":"Deployment/shop/api","check":"runAsRoot","severity":"warning","message":"m"}]}`, "posture", "Posture findings"},
		{"get_neighborhood", `{}`, `{"root":{"kind":"Deployment","group":"apps","namespace":"shop","name":"api"},"subgraph":{"nodes":[{"id":"1","kind":"Pod","name":"a"}],"edges":[]}}`, "relationships", "Relationships around Deployment api"},
		{"get_topology", `{}`, `{"stats":{"nodes":4,"edges":2},"namespaces":[{"namespace":"shop","chains":["a → b"]}]}`, "topology", "Resource topology"},
		{"query_prometheus", `{}`, `{"query":"up","type":"instant","selectors":[{"metric":"up"}],"series":[{"labels":{"job":"x"},"dataPoints":[{"timestamp":1,"value":1}]}]}`, "metrics", "Scrape target up"},
		{"get_prometheus_rules", `{}`, `{"rules":[{"name":"Down","group":"g","type":"alerting","state":"firing","health":"ok","query":"up==0","alerts":[{"state":"firing","labels":{"namespace":"shop","deployment":"api"}}]}]}`, "alerts", "Down firing"},
		{"search", `{"query":"api"}`, `{"hits":[{"kind":"Service","name":"api","namespace":"shop"}]}`, "inventory", "Search results for “api”"},
	} {
		ev := projectEvidence(pin, []*aiTurn{{done: true, activity: []*aiActivity{evidenceStep("a", c.tool, c.args, c.result)}}})
		if len(ev.groups) != 1 || ev.groups[0].kind != c.kind || ev.groups[0].latest.title != c.title {
			t.Errorf("%s: %d cards, limits %+v", c.tool, len(ev.groups), ev.limits)
			for _, g := range ev.groups {
				t.Logf("  %s %q", g.kind, g.latest.title)
			}
		}
	}
}

func TestACompleteEmptyListIsAnAnswerNotAGap(t *testing.T) {
	read := func(status string) *aiEvidence {
		return projectEvidence(aiPin{}, []*aiTurn{{done: true, activity: []*aiActivity{evidenceStep("a", "list_resources", `{"kind":"daemonsets","namespace":"shop"}`,
			`{"summary":"no daemonsets in namespace shop","coverage":{"status":"`+status+`"},"items":[]}`)}}})
	}
	if ev := read("complete"); len(ev.limits) != 0 || len(ev.groups) != 1 || ev.groups[0].latest.title != "No DaemonSets in shop" {
		t.Errorf("complete: %d gaps, %d cards", len(ev.limits), len(ev.groups))
	}
	if ev := read("partial"); len(ev.limits) != 1 || len(ev.groups) != 0 {
		t.Errorf("partial: %d gaps, %d cards", len(ev.limits), len(ev.groups))
	}
}
