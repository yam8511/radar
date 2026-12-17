package nativeui

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

var (
	subActorLit  = substrate.Ref{Atespace: "research", Name: "lit-review-0193"}
	subActorFull = substrateapi.Coverage{State: "full"}
)

func subActorAgo(m int) time.Time {
	return time.Now().Add(-time.Duration(m)*time.Minute - 5*time.Second)
}

func subActorFixtureRow() substrate.ActorRow {
	r := substrate.ActorRow{Atespace: "research", Name: "lit-review-0193", State: "crashed", Reason: "container agent: OOMKilled (limit 2Gi)",
		Template: substrate.Ref{Atespace: "research", Name: "langgraph-research"}, Node: "ip-10-0-4-57",
		NewestSnapshot:   &substrate.Snapshot{Generation: 14, Fidelity: "memory", Owner: "actor", Durable: "completed", SandboxClass: "gvisor"},
		ResumeGeneration: 14, CreateTime: subActorAgo(2 * 24 * 60), UpdateTime: subActorAgo(4)}
	r.Resume.With = "memory"
	return r
}

func subActorFixtureList() subActorList {
	ticket, pr := subActorFixtureRow(), subActorFixtureRow()
	ticket.Atespace, ticket.Name, ticket.State, ticket.Reason = "support-bots", "ticket-41207", "suspended", "Upload pending for 12m"
	ticket.NewestSnapshot, ticket.ResumeGeneration = &substrate.Snapshot{Generation: 7, Fidelity: "memory", Durable: "pending", Locality: "ip-10-0-4-57"}, 7
	pr.Atespace, pr.Name, pr.State, pr.Reason, pr.NewestSnapshot, pr.ResumeGeneration = "code-review", "pr-8790-reviewer", "running", "", nil, 0
	pr.Resume.With, pr.Worker = "cold", &substrate.WorkerPodRef{Worker: "w-1", Namespace: "batch", Pool: "batch-pool", Pod: "batch-pool-5d2b-r8t"}
	total := 1284
	return subActorList{APITier: substrateapi.APITier{State: "connected", ReadAt: time.Now()}, Coverage: subActorFull, WorkerCoverage: subActorFull, Sources: []string{"snapshot"}, Total: &total, Limit: 50,
		Counts: &substrate.StateCounts{Total: 1284, ByState: map[string]int{"running": 212, "suspended": 1041, "resuming": 6, "suspending": 9, "reverting": 2, "crashed": 14}},
		Rows:   []substrate.ActorRow{subActorFixtureRow(), ticket, pr}}
}

func subActorFixtureDetail() subActorDetail {
	tpl := substrate.Ref{Atespace: "research", Name: "langgraph-research"}
	crashed := subActorAgo(4)
	d := subActorDetail{APITier: substrateapi.APITier{State: "connected", ReadAt: time.Now()}, Row: subActorFixtureRow(),
		Actor: substrate.Actor{Atespace: "research", Name: "lit-review-0193", UID: "a-1", Template: tpl, State: "crashed", AssignedNode: "ip-10-0-4-57",
			Crash: &substrate.Crash{Message: "container agent: OOMKilled (limit 2Gi)", Time: crashed},
			Snapshots: []substrate.Snapshot{
				{Generation: 13, Fidelity: "memory", Owner: "tag", Durable: "pending", Locality: "ip-10-0-4-57", SandboxClass: "gvisor"},
				{Generation: 14, Fidelity: "memory", Owner: "actor", Durable: "completed", SandboxClass: "gvisor"},
			}, CreateTime: subActorAgo(2 * 24 * 60), UpdateTime: crashed},
		Template: &substrate.TemplateRow{Atespace: "research", Name: "langgraph-research", Golden: substrate.Golden{State: "ready"},
			Actors:        &substrate.StateCounts{Total: 171, ByState: map[string]int{"suspended": 150, "running": 10, "crashed": 11}},
			CPUMillicores: 2000, MemoryBytes: 2 << 30, PreferredFidelity: "memory", Containers: []string{"agent", "sidecar"}},
		Egress: substrateapi.EgressSummary{State: "set", Rules: 2, Destinations: []string{"api.openai.com", "*.arxiv.org"}},
		Attention: []substrate.Attention{{ID: "crashedActors", Rule: substrate.RuleCrashedActors, Severity: "critical", Title: "14 actors are crashed", Count: 14,
			NextStep: "Fix the cause Substrate's crash message names, then revert each actor to its newest stored generation.", Command: "kubectl ate revert actor lit-review-0193 -a research"}},
		Recovery:      &substrate.Recovery{Generation: 14, Fidelity: "memory", Resume: substrate.Resume{With: "memory"}},
		MatchingPools: []substrate.PoolRef{{Namespace: "ate-system", Name: "batch"}}, MatchingPoolsComplete: true}
	d.Coverage.Actors, d.Coverage.Templates, d.Coverage.Workers = subActorFull, subActorFull, subActorFull
	return d
}

func subActorFixtureLogs() subActorLogs {
	return subActorLogs{Origin: "lastNode", Node: "ip-10-0-4-57", ReasonCode: "noMatch", Lines: []subActorLogLine{},
		Searched: []subActorSearchedPod{{Namespace: "agents", Pod: "agent-pool-worker-2", Outcome: "read"}}}
}

// subActorKilled is the log of a crash the worker's own record explains.
func subActorKilled(d *subActorDetail, minutesBefore int) subActorLogs {
	at := d.Actor.Crash.Time.Add(-time.Duration(minutesBefore) * time.Minute)
	limit, used := int64(2<<30), int64(2<<30)
	l := subActorFixtureLogs()
	l.ReasonCode, l.Searched = "candidates", nil
	line := func(kind, message string, at time.Time) subActorLogLine {
		return subActorLogLine{LogLine: substrate.LogLine{Kind: kind, Container: "agent", Message: message, Text: message, Time: at}, Namespace: "agents", Pod: "agent-pool-worker-1"}
	}
	kill := line(substrate.LogKindWorker, "Killing a sandbox over its memory limit", at)
	kill.MemoryLimitBytes = &limit
	l.Lines = []subActorLogLine{line(substrate.LogKindContainer, "reading papers", at.Add(-time.Minute)), kill}
	l.MemoryKill = &subActorKill{Time: at, Namespace: "agents", Pod: "agent-pool-worker-1", LimitBytes: limit, UsageBytes: &used, Current: true,
		NextStep: "Revert the actor, update its template once suspended, then resume.", Command: "kubectl ate revert actor lit-review-0193 -a research",
		ThenCommand: "kubectl ate update actor lit-review-0193 -a research --template <new-template>"}
	return l
}

func subActorJSON(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

type subActorHarness struct {
	*harness
	mu     sync.Mutex
	asked  []url.Values // of the list
	logged []url.Values
}

func subActorOpenHarness(t *testing.T) *subActorHarness {
	h := &subActorHarness{harness: substrateHarness(t, "on")}
	h.list(subActorFixtureList())
	h.detail(subActorFixtureDetail())
	h.logs(subActorFixtureLogs())
	h.route("/api/substrate/connection", map[string]any{"view": "local", "target": map[string]any{"context": "kind-demo", "source": "/home/user/.kube/demo", "inFileName": "kind-demo"},
		"settings": map[string]any{"identity": "shared"}})
	h.app.loadSubstrate()
	clear(h.app.substrate.due)
	h.settle()
	return h
}

func (h *subActorHarness) serve(path string, v any, log *[]url.Values) {
	h.route(path, func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		*log = append(*log, r.URL.Query())
		h.mu.Unlock()
		subActorJSON(w, v)
	})
}

func (h *subActorHarness) list(l subActorList) { h.serve("/api/substrate/actors", l, &h.asked) }
func (h *subActorHarness) logs(l subActorLogs) {
	h.serve("/api/substrate/actors/research/lit-review-0193/logs", l, &h.logged)
}
func (h *subActorHarness) detail(d subActorDetail) {
	h.route("/api/substrate/actors/research/lit-review-0193", d)
}

func (h *subActorHarness) last(log *[]url.Values) url.Values {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(*log) == 0 {
		h.t.Fatal("nothing was read")
	}
	return (*log)[len(*log)-1]
}

func (h *subActorHarness) show(filter map[string]string) {
	h.app.subShowActors(filter)
	h.tt.Frame()
	h.settle()
}

func (h *subActorHarness) page(tab string) {
	h.app.subOpenActor(subActorLit, tab)
	h.tt.Frame()
	h.settle()
}

func (h *subActorHarness) has(what string, texts ...string) {
	h.t.Helper()
	all := h.allText()
	for _, s := range texts {
		if !strings.Contains(all, s) {
			_, screen, _ := strings.Cut(all, "Agent Substrate overview\n")
			h.t.Errorf("%s: missing %q in %q", what, s, screen)
		}
	}
}

func (h *subActorHarness) hasNot(what string, texts ...string) {
	h.t.Helper()
	all := h.allText()
	for _, s := range texts {
		if strings.Contains(all, s) {
			h.t.Errorf("%s: shows %q", what, s)
		}
	}
}

func TestSubActorListReadsTheFleet(t *testing.T) {
	h := subActorOpenHarness(t)
	h.show(nil)
	h.has("the list", "Cluster-wide · all atespaces", "Reported phases", "1,284", "1,041", "17", "lit-review-0193", "OOMKilled (limit 2Gi)", "gen 14 · memory", "upload pending",
		"ip-10-0-4-57", "Last known node", "Assigned worker", "batch-pool-5d2b-r8t", "none yet · boots fresh", "1–3 of 1,284 · needs attention first", "Next")
	if q := h.last(&h.asked); q.Get("sort") != "attention" || q.Get("limit") != "50" || q.Get("offset") != "0" || q.Has("state") {
		t.Errorf("query %v", q)
	}
	h.click("Next")
	if q := h.last(&h.asked); q.Get("offset") != "50" {
		t.Errorf("the second page asked for %v", q)
	}
	h.click("In progress")
	if q := h.last(&h.asked); q.Get("state") != "resuming,suspending,reverting,deleting" || q.Get("offset") != "0" {
		t.Errorf("In progress asked for %v", q)
	}
	h.click("Open actor lit-review-0193")
	if r := h.app.substrate.drawer; r == nil || *r != subActorLit {
		t.Errorf("the drawer is %v", r)
	}
	h.has("the drawer", "Open actor", "Actor crashed 4m ago", "At a glance", "Recovery steps")
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.substrate.drawer != nil {
		t.Error("Esc did not close the drawer")
	}
	h.click("Open actor lit-review-0193")
	h.click("Open actor")
	if r := h.app.substrate.route.actor; r == nil || *r != subActorLit {
		t.Errorf("the page is %v", r)
	}
}

func TestSubActorListFilters(t *testing.T) {
	h := subActorOpenHarness(t)
	h.show(map[string]string{"state": "crashed", "atespace": "research", "template": "research/langgraph-research"})
	if q := h.last(&h.asked); q.Get("state") != "crashed" || q.Get("atespace") != "research" || q.Get("template") != "research/langgraph-research" {
		t.Errorf("query %v", q)
	}
	h.has("the filters", "Atespace: research", "Filters · 2")
	h.show(map[string]string{"node": "ip-10-0-4-57", "nodeHas": "localSnapshot"})
	if q := h.last(&h.asked); q.Get("node") != "ip-10-0-4-57" || q.Get("nodeHas") != "localSnapshot" {
		t.Errorf("query %v", q)
	}
	h.has("a node", "Snapshots only on this node", "losing the node loses that state", "Node: ip-10-0-4-57")
	h.show(map[string]string{"kagent": "sessions", "atespaces": "research"})
	if q := h.last(&h.asked); q.Get("kagent") != "sessions" || q.Get("namespaces") != "research" {
		t.Errorf("query %v", q)
	}
	h.has("sessions", "Atespaces: research", "kagent: kagent sessions")
	h.show(map[string]string{"impact": "restarted"})
	h.has("impact", "Sandbox lost")
	if q := h.last(&h.asked); q.Get("impact") != "restarted" {
		t.Errorf("query %v", q)
	}
	h.show(map[string]string{"attention": "1"})
	h.has("attention", "Includes reported crashes, lost sandboxes, unavailable workers and stuck transitions.")
	if q := h.last(&h.asked); q.Get("attention") != "1" {
		t.Errorf("query %v", q)
	}
}

func TestSubActorListPartialReads(t *testing.T) {
	h := subActorOpenHarness(t)
	l := subActorFixtureList()
	n := 24
	l.AttentionCount, l.Coverage = &n, substrateapi.Coverage{State: "partial", DeniedAtespaces: []string{"restricted"}}
	l.Sources = []string{"snapshot", "atespace"}
	h.list(l)
	h.show(nil)
	h.has("a partial list", "of at least 1,284", "≥24", "Read directly from this atespace")
	zero := 0
	l.AttentionCount, l.Total, l.Rows = &zero, &zero, nil
	h.list(l)
	h.show(map[string]string{"q": "nothing"})
	h.has("an empty partial list", "No actors match in what Radar could read (Substrate denied atespace restricted).")
	h.hasNot("an empty partial list", "≥0")

	l = subActorFixtureList()
	l.Rows, l.Total, l.WorkerCoverage = nil, &zero, substrateapi.Coverage{State: "partial"}
	h.list(l)
	h.show(map[string]string{"impact": "restarted"})
	h.has("an unproven impact", "No matching actors observed. Some worker disruptions could not be assessed.")
}

func TestSubActorListRefused(t *testing.T) {
	h := subActorOpenHarness(t)
	h.route("/api/substrate/actors", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		subActorJSON(w, map[string]any{"error": "turned off", "error_code": "apiDisabled", "code": "apiDisabled"})
	})
	h.show(nil)
	h.has("a refused list", "Turned off for this Radar")
	h.hasNot("a refused list", "couldn’t read the actors", "lit-review-0193", "Reported phases")
}

func TestSubActorKagentColumn(t *testing.T) {
	h := subActorOpenHarness(t)
	l := subActorFixtureList()
	l.KagentAgents = &integration.KindCoverage{State: integration.KindCoverageFull}
	session := func(i int, at substrate.KagentAttribution) {
		l.Rows[i].Kagent = &substrate.KagentActor{SessionID: "01a23b38-7a02-7365-be44-f36204342710", KagentAttribution: at}
	}
	session(0, substrate.KagentAttribution{Kind: substrate.KagentAgentSession, Agent: &substrate.AgentRef{Namespace: "agents", Name: "helper"}, Revision: "abcdef0123456789"})
	session(1, substrate.KagentAttribution{Kind: substrate.KagentSandbox})
	h.list(l)
	h.show(nil)
	h.has("the Agent column", "KAGENT AGENT", "session …04342710", "Sessions of Agent agents/helper", "abcdef012345", "—")
	h.click("Sessions of Agent agents/helper")
	if q := h.last(&h.asked); q.Get("agent") != "agents/helper" {
		t.Errorf("query %v", q)
	}
	h.has("its chip", "kagent Agent: agents/helper")
}

func TestSubActorStateText(t *testing.T) {
	r := subActorFixtureRow()
	r.Reason, r.Cause = "killed for exceeding its memory limit: signal: killed", substrate.CauseMemoryLimit
	if text, hover := subActorStateText(&r); text != "Memory-limit kill" || hover != "Substrate’s message: "+r.Reason+"." {
		t.Errorf("%q, %q", text, hover)
	}
	r.State, r.Cause, r.Reason = "resuming", "", "Resuming for 36m"
	if text, _ := subActorStateText(&r); text != "for 36m" {
		t.Errorf("a transition reads %q", text)
	}
	r.State, r.Reason = "suspended", "Upload pending for 12m"
	if text, _ := subActorStateText(&r); text != "" {
		t.Errorf("a pending upload repeats as %q", text)
	}
}

func TestSubActorCrashOverview(t *testing.T) {
	h := subActorOpenHarness(t)
	h.page("")
	h.has("a crash", "Actor crashed 4m ago", "Substrate’s message: container agent: OOMKilled (limit 2Gi)", "11 reported crashed on this template →",
		"Resumes from snapshot generation 14 (with memory)", "Unassigned while crashed", "No worker assignment in Substrate · Last known node ip-10-0-4-57",
		"No matches in the recent log window", "2 rules · api.openai.com, *.arxiv.org", "2 CPU · 2Gi per actor", "gvisor", "2d ago")
	h.hasNot("a crash", "14 actors are crashed", "A revert returns it")
	h.click("Recovery steps")
	h.has("the steps", "Target actor research / lit-review-0193.", "A revert returns it to suspended at generation 14, its newest stored snapshot.",
		"kubectl ate revert actor lit-review-0193 -a research --kubeconfig /home/user/.kube/demo --context kind-demo")
	if n := strings.Count(h.allText(), "Resumes where it left off: the snapshot holds its memory."); n > 1 {
		t.Errorf("the resume sentence shows %d times", n)
	}
	if q := h.last(&h.logged); q.Get("tailLines") != "8" || q.Has("source") {
		t.Errorf("the preview asked for %v", q)
	}
	h.click("11 reported crashed on this template →")
	if f := h.app.substrate.route.filter; f["state"] != "crashed" || f["template"] != "research/langgraph-research" {
		t.Errorf("the link filters by %v", f)
	}
}

func TestSubActorMemoryKill(t *testing.T) {
	h := subActorOpenHarness(t)
	d := subActorFixtureDetail()
	h.detail(d)
	h.logs(subActorKilled(&d, 2))
	h.page("")
	h.has("the cause", "Cause, from its worker’s log: the worker killed its sandbox over its memory limit of 2Gi (it used 2Gi), 2m before this crash.",
		"Next step: Revert the actor, update its template once suspended, then resume.", "Worker Pod logs")
	h.hasNot("the cause", "Radar ties it to this crash")
	h.click("Details")
	h.has("its evidence", "Read from the worker’s log in agents/agent-pool-worker-1. Radar ties it to this crash by timing: the record names this actor, came 2m before this crash, and the lines read show no restart between them.")
	h.click("Recovery steps")
	h.has("both commands", "kubectl ate revert actor lit-review-0193", "kubectl ate update actor lit-review-0193 -a research --template <new-template>", "fill in <new-template>")
	h.click("Recent lines")
	h.has("the lines", "memory-limit kill · 2m before this crash")

	h.page("logs")
	h.has("the Logs tab", "Marked below: the worker’s memory-limit kill, 2m before this crash.", "Jump to line", "Candidates from agents/agent-pool-worker-1 on ip-10-0-4-57, the node it last ran on, before it crashed 4m ago")
	h.click("Jump to line")
	h.click("Container output")
	if q := h.last(&h.logged); q.Get("source") != "containers" || q.Get("tailLines") != "500" {
		t.Errorf("the tab asked for %v", q)
	}
	h.has("a hidden kill", "This view hides the worker’s record of a memory-limit kill, 2m before this crash.")
	h.hasNot("a hidden kill", "Marked below", "Jump to line")
	h.click("Show all sources")
	h.has("all sources", "Marked below")
}

func TestSubActorEarlierKillIsNotTheCause(t *testing.T) {
	h := subActorOpenHarness(t)
	d := subActorFixtureDetail()
	l := subActorKilled(&d, 60)
	l.MemoryKill.Current = false
	h.logs(l)
	h.page("")
	h.has("another cause", "Substrate’s message: container agent: OOMKilled")
	h.hasNot("another cause", "Cause, from its worker’s log")
	h.page("logs")
	h.has("the lines", "A memory-limit kill attempt was recorded 1h ago in agents/agent-pool-worker-1. Substrate’s crash cause is reported separately.")
}

func TestSubActorKagentRecovery(t *testing.T) {
	h := subActorOpenHarness(t)
	d := subActorFixtureDetail()
	step := "This actor looks like a kagent session. Recover it through kagent (its RevertSession API, or Recover on the chat where offered)."
	d.Actor.Kagent = &substrate.KagentSession{SessionID: "01a1faa2-b3e3-7dd3-ae2d-3114122d4291"}
	d.Attention[0].NextStep, d.Attention[0].Command = step, ""
	d.Row.Kagent = &substrate.KagentActor{SessionID: d.Actor.Kagent.SessionID, KagentAttribution: substrate.KagentAttribution{Kind: substrate.KagentAgentSession, Agent: &substrate.AgentRef{Namespace: "agents", Name: "helper"}, Revision: "r1", EarlierRevision: true}}
	h.detail(d)
	h.page("")
	h.has("a session", step, "Looks like a kagent session", "Inferred from the actor name", "session …122d4291", "Agent agents/helper", "on an earlier revision (r1) than the one new sessions start on")
	h.hasNot("a session", "Recovery steps", "kubectl ate revert")
}

func TestSubActorLostWorker(t *testing.T) {
	h := subActorOpenHarness(t)
	d := subActorFixtureDetail()
	d.Actor.State, d.Actor.Crash, d.Attention = "running", nil, nil
	d.Actor.Assignment = &substrate.Assignment{Worker: "w-1", Namespace: "agents", Pool: "agent-pool", Pod: "agent-pool-worker-1", SandboxClass: "gvisor"}
	d.Row.State = "running"
	d.Row.WorkerImpact = &substrate.WorkerImpact{Kind: "unavailable", Reading: "Substrate reports its worker unavailable. The rest.", NextStep: "Check the worker Pod.", Command: "kubectl get pod agent-pool-worker-1 -n agents"}
	d.Coverage.Workers = substrateapi.Coverage{State: "denied"}
	h.detail(d)
	h.logs(subActorLogs{Origin: "worker", Worker: &substrate.WorkerPodRef{Namespace: "agents", Pod: "agent-pool-worker-1"}})
	h.page("")
	h.has("a lost worker", "Worker unavailable", "Recorded as running; Radar found no output from it in the worker’s log, so it may not be serving.", "Next step: Check the worker Pod.",
		"agent-pool-worker-1", "worker state unknown · Substrate denied permission to read this worker", "Pool agent-pool")
	h.click("Recovery steps")
	h.has("its command", "kubectl get pod agent-pool-worker-1 -n agents")
}

func TestSubActorTabs(t *testing.T) {
	h := subActorOpenHarness(t)
	h.page("snapshots")
	h.has("Snapshots", "Resume source", "Generation 14 · memory · Durable copy", "Newest recorded generation first.", "12 earlier generations are not listed.", "Only on its node", "Upload pending. Recorded locality:", "a tag", "this actor")
	if all := h.allText(); strings.Index(all, "\n14\n") > strings.Index(all, "\n13\n") {
		t.Error("the newest generation is not first")
	}
	h.click("Egress")
	h.has("Egress", "Outbound policy", "2 rules", "Destinations from policy", "*.arxiv.org")
	h.click("Spec")
	h.has("Spec", "Template configuration", "agent, sidecar", "the API server’s default location", "Pools matching both", "batch", "Matching labels, not a promise it fits")
	h.hasNot("Spec", `"atespace": "research"`)
	h.click("Raw actor JSON")
	h.has("the record", `"atespace": "research"`)
	h.click("Logs")
	h.has("Logs", "No matching log lines.", "Radar searched worker Pods on ip-10-0-4-57, the node where the actor last ran.", "agents/agent-pool-worker-2: read, 0 matching lines",
		"To find its lines in your log backend, search for its attributes", `ate.actor.name="lit-review-0193" ate.atespace="research"`)
}

func TestSubActorFailedRead(t *testing.T) {
	h := subActorOpenHarness(t)
	h.route("/api/substrate/actors/research/lit-review-0193", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		subActorJSON(w, map[string]any{"error": "gone", "error_code": "notFound", "code": "notFound"})
	})
	h.page("")
	h.has("a gone actor", "Substrate has no actor lit-review-0193", "It may have been deleted since this link was made.")
	h.click("Go to Actors")
	if r := h.app.substrate.route; r.actor != nil || r.screen != subActors {
		t.Errorf("went to %+v", r)
	}
}

func TestSubActorRecoverySaysWhatARevertDrops(t *testing.T) {
	h := subActorOpenHarness(t)
	d := subActorFixtureDetail()
	d.Row.NewestSnapshot = &substrate.Snapshot{Generation: 15, Fidelity: "memory", Durable: "pending"}
	d.Recovery.Discarded = []substrate.Discarded{{Generation: 15, Fidelity: "memory", Why: substrate.DiscardUploadPending}}
	h.detail(d)
	h.page("")
	h.click("Recovery steps")
	h.has("what is dropped", "To keep generation 15, wait for its upload to finish before reverting.", "A revert drops generation 15 (memory): ",
		"A revert returns it to suspended at generation 14, its newest stored snapshot. Resumes where it left off")
}

func TestSubActorEgressText(t *testing.T) {
	d := &subActorDetail{}
	for _, x := range []struct {
		egress substrateapi.EgressSummary
		text   string
		level  health.Level
	}{
		{substrateapi.EgressSummary{State: "none"}, "No egress policy, so Substrate denies all outbound traffic", health.LevelNeutral},
		{substrateapi.EgressSummary{State: "set"}, "A policy with no rules, so Substrate denies all outbound traffic", health.LevelNeutral},
		{substrateapi.EgressSummary{State: "denied"}, "Substrate denied permission to read this actor’s egress policy", health.LevelUnknown},
		{substrateapi.EgressSummary{State: "failed", Message: "timeout"}, "Couldn’t be read: timeout", health.LevelUnknown},
	} {
		d.Egress = x.egress
		if text, level := subActorEgressText(d); text != x.text || level != x.level {
			t.Errorf("%+v reads %q, %v", x.egress, text, level)
		}
	}
}

func TestSubActorLogGaps(t *testing.T) {
	for code, want := range map[string]string{
		"podsDenied":    "requires list on pods",
		"logsDenied":    "requires get on pods/log",
		"workerPodGone": "The worker Pod w-1 is gone",
		"nodeGone":      "is gone from the cluster",
	} {
		l := &subActorLogs{ReasonCode: code, Node: "n1", Worker: &substrate.WorkerPodRef{Pod: "w-1"}}
		if got := subActorLogGap(l, "running"); !strings.Contains(got, want) {
			t.Errorf("%s reads %q", code, got)
		}
	}
	denied := &subActorSearchedPod{Namespace: "agents", Pod: "w", Outcome: "denied"}
	if got := subActorSearched(denied); got != "requires get pods/log in agents" {
		t.Errorf("a denied Pod reads %q", got)
	}
	if slices.Contains([]bool{subActorHidesWorker("worker", ""), subActorHidesWorker("all", "")}, true) || !subActorHidesWorker("all", "agent") {
		t.Error("the views that hide the worker's record are wrong")
	}
}
