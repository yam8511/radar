package nativeui

import (
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/internal/k8s"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

func (h *harness) subSays(what string, texts ...string) {
	h.t.Helper()
	all := h.allText()
	for _, s := range texts {
		if !strings.Contains(all, s) {
			h.t.Errorf("%s lacks %q; texts %q", what, s, h.tt.Texts())
		}
	}
}

func (h *harness) subLacks(what string, texts ...string) {
	h.t.Helper()
	all := h.allText()
	for _, s := range texts {
		if strings.Contains(all, s) {
			h.t.Errorf("%s shows %q", what, s)
		}
	}
}

func TestSubOverview(t *testing.T) {
	h := substrateHarness(t, "on")
	if !h.app.substrateInstalled() {
		t.Error("the sidebar hides Agent Substrate on a cluster that serves WorkerPools")
	}
	h.subSays("overview", "Findings can group several actors.", "3 actors crashed", "No pool can run template gpu-coder", "Worker batch-7c9 is draining",
		"View all crashed actors →", "2 of 3 checks ran · 1 could not",
		"2 pools · 1 short of workers", "2 active · 1 draining", "5 of 20 actor slots used", "12 total, 3 crashed",
		"4 templates · 1 golden snapshot failed · 1 with no pool", "Unavailable · no Substrate series", "Prometheus is not connected",
		"Atespaces, data sources and connection settings")
	h.subLacks("a closed row", "kubectl ate revert", "Substrate keeps them crashed")
	if strings.Index(h.allText(), "Needs attention") > strings.Index(h.allText(), "At a glance") {
		t.Error("Needs attention does not lead")
	}
	h.click("Details")
	h.subSays("an open row", "Their worker killed them for exceeding the memory limit. Substrate keeps them crashed until reverted.", "for at least 12m",
		"Next step: ", "fill in <name>, <atespace>", "fill in <name>, <atespace>, <new-template>")
	h.click("What was checked")
	h.subSays("the checks", "Checks that ran", "Not checked on this read", "Node snapshot uploads: Prometheus is not connected", "Not assessed by any check", "request routing and egress")
	h.app.substrate.open = map[string]bool{"fold:Coverage and connection": true}
	h.settle()
	h.subSays("the sources", "read just now", "WorkerPools and worker Pods", "Change connection", "Open one to see its actors.", "team-a")
}

func TestSubFindingOpensFilteredActors(t *testing.T) {
	h := substrateHarness(t, "on")
	h.click("View all crashed actors →")
	r := h.app.substrate.route
	if r.screen != subActors || r.filter["state"] != "crashed" {
		t.Fatalf("route %+v", r)
	}
	h.api.mu.Lock()
	q := h.api.substrateQuery
	h.api.mu.Unlock()
	if !strings.Contains(q, "state=crashed") {
		t.Errorf("actors query %q", q)
	}
}

func TestSubNavigation(t *testing.T) {
	h := substrateHarness(t, "on")
	a := h.app
	ref := substrate.Ref{Atespace: "team-a", Name: "build-1"}
	a.post(func() {
		a.subOpenSubject(substrate.Subject{Kind: substrate.SubjectActor, Atespace: ref.Atespace, Name: ref.Name})
	})
	h.settle()
	if d := a.substrate.drawer; d == nil || *d != ref || a.substrate.route.actor != nil {
		t.Fatalf("an actor opens no drawer: %+v", a.substrate)
	}
	a.post(func() {
		a.subOpenSubject(substrate.Subject{Kind: substrate.SubjectWorkerPool, Namespace: "ate-system", Name: "batch"})
	})
	h.settle()
	if a.detail == nil || a.substrate.drawer != nil {
		t.Error("two drawers at a time")
	}
	a.post(func() { a.subActorDrawer(&ref) })
	h.settle()
	if a.detail != nil || a.substrate.drawer == nil {
		t.Error("the actor's drawer does not replace the object's")
	}
	a.post(func() { a.subOpenActor(ref, "logs") })
	h.settle()
	if r := a.substrate.route; r.actor == nil || r.tab != "logs" || a.subBackLabel() != "Back to Overview" {
		t.Fatalf("route %+v, %q", r, a.subBackLabel())
	}
	a.post(func() {
		a.subOpenSubject(substrate.Subject{Kind: substrate.SubjectActorTemplate, Atespace: "team-a", Name: "coder"})
	})
	h.settle()
	if a.substrate.route.template == nil || a.subBackLabel() != "Back to build-1" {
		t.Fatalf("route %+v, %q", a.substrate.route, a.subBackLabel())
	}
	a.post(a.subBack)
	h.settle()
	if r := a.substrate.route; r.actor == nil || r.tab != "logs" {
		t.Errorf("back to %+v", r)
	}
	a.post(a.subBack)
	h.settle()
	if r := a.substrate.route; r.screen != subOverview || r.actor != nil {
		t.Errorf("back to %+v", r)
	}
}

func TestSubPools(t *testing.T) {
	h := substrateHarness(t, "on")
	it, ok := h.app.catalog.ForRef("WorkerPool", substrateGroup)
	if !ok {
		t.Fatal("no WorkerPool kind")
	}
	h.app.post(func() { h.app.setKind(it.ID()) })
	h.settle()
	if h.app.page != pageSubstrate || h.app.substrate.route.screen != subPools || !h.app.sbScreenListed(it) {
		t.Fatalf("the WorkerPool kind lists on %q %+v", h.app.page, h.app.substrate.route)
	}
	h.subSays("pools", "Cluster-wide", "Namespace: ate-system", "batch", "gpu", "Ready replicas unreported", "1 of 2 observed Pods ready", "1 of 1 observed Pod ready", "Open →")
	h.click("Free slots 0")
	h.subSays("no free pools", "No pools match these filters.")
}

func TestSubNotConfigured(t *testing.T) {
	h := substrateHarness(t, "notConfigured")
	h.subSays("not configured", "Connect to Substrate’s API", "Open Substrate settings", "Not connected", "2 Pods ready of 3 desired", "2 pools", "No check could run on this read.", "0 of 3 checks ran · 3 could not")
	h.subLacks("not configured", "Substrate API: ", "Radar couldn’t read all")
	h.click("Open Substrate settings")
	if d := h.app.settings; d == nil || !d.open || d.section != settingsSubstrate {
		t.Error("the notice does not lead to Settings → Agent Substrate")
	}
}

func TestSubNotInstalled(t *testing.T) {
	h := newHarness(t)
	if h.app.substrateInstalled() {
		t.Error("the sidebar would show Agent Substrate on a cluster without WorkerPools")
	}
	h.app.showPage(pageSubstrate)
	h.settle()
	h.subSays("not installed", "Agent Substrate is not installed", "No ate.dev resources are served in kind-demo.")
}

func TestSubFacts(t *testing.T) {
	w := substrateFixture("on")
	levels := func() map[string]health.Level {
		f := subFleetFacts(&w)
		return map[string]health.Level{"pools": f.pools.level, "workers": f.workers.level, "slots": f.slots.level, "actors": f.actors.level, "templates": f.templates.level}
	}
	for k, want := range map[string]health.Level{"pools": health.LevelDegraded, "workers": health.LevelHealthy, "slots": health.LevelHealthy, "actors": health.LevelUnhealthy, "templates": sandboxAlert} {
		if got := levels()[k]; got != want {
			t.Errorf("%s: %s, want %s", k, got, want)
		}
	}
	w.NeedsAttention = append(w.NeedsAttention, substrate.Attention{ID: "x", Rule: substrate.RuleWorkerRestarting, Severity: substrate.SeverityCritical})
	if got := levels()["workers"]; got != health.LevelUnhealthy {
		t.Errorf("workers with a critical row: %s", got)
	}

	// A partial read: counts are lower bounds, and zero is unknown.
	part := substrateapi.Coverage{State: "partial"}
	w = substrateFixture("on")
	w.NeedsAttention = nil
	w.Coverage.SnapshotCoverage = &substrateapi.SnapshotCoverage{Actors: part, Templates: part, Workers: part, Atespaces: part}
	f := subFleetFacts(&w)
	if f.actors.text() != "≥12 total, 3 crashed" || f.workers.text() != "≥2 active · ≥1 draining" || f.slots.text() != "≥5 actor slots used · ≥20 actor slots" {
		t.Errorf("%+v", f)
	}
	w.Summary.Actors.Total, w.Summary.Actors.Crashed, w.Summary.Templates.Total, w.Summary.Slots.Used, w.Summary.Workers.Active = 0, 0, 0, 0, 0
	f = subFleetFacts(&w)
	if f.actors.text() != "Actor count unknown" || f.templates.text() != "Template count unknown" || f.actors.level != health.LevelUnknown ||
		f.slots.text() != "Slot usage unknown · ≥20 actor slots" || f.workers.text() != "Active worker count unknown · ≥1 draining" {
		t.Errorf("%+v", f)
	}
	w.Coverage.Pools.State = integration.KindCoverageDenied
	w.Summary.Pools = nil
	if f = subFleetFacts(&w); f.pools.value != "unknown" || f.pools.level != health.LevelUnknown {
		t.Errorf("%+v", f.pools)
	}
}

func TestSubSlotsLacking(t *testing.T) {
	w := substrateFixture("on")
	w.Summary.FreeSlots = []struct {
		Pool    substrate.PoolRef `json:"pool"`
		Free    int64             `json:"free"`
		Lacking string            `json:"lacking,omitempty"`
	}{{Pool: substrate.PoolRef{Name: "batch"}, Free: 10, Lacking: substrate.LackingMemory}}
	if f := subSlotsFact(&w, false); f.value != "5 of 20 actor slots used · batch’s workers have no memory left for an actor" || f.level != health.LevelHealthy {
		t.Errorf("%+v", f)
	}
	w.Summary.FreeSlots[0].Free = 15
	if f := subSlotsFact(&w, false); f.level != health.LevelDegraded {
		t.Errorf("no free slot can take an actor: %+v", f)
	}
}

func TestSubDelivery(t *testing.T) {
	w := substrateFixture("on")
	w.Summary.Actors.Crashed = 15
	w.Service = substrate.ServiceSummary{Read: true, SlowestResume: &substrate.PoolFact{Pool: substrate.PoolRef{Name: "agent-pool"}, Value: 4.8}, PoolsUnknown: 2}
	f := subDeliveryFacts(&w)
	if f[0].text() != "≥slowest p95 4.8s on agent-pool" || f[0].level != health.LevelHealthy || f[1].text() != "unknown" || f[1].level != health.LevelUnhealthy {
		t.Errorf("%+v", f)
	}
	w.Summary.Actors.Crashed = 0
	for _, x := range []struct {
		crashes float64
		unknown int
		text    string
		level   health.Level
	}{{0, 1, "unknown", health.LevelUnknown}, {2, 1, "≥2", health.LevelUnhealthy}, {0, 0, "0", health.LevelHealthy}} {
		w.Service = substrate.ServiceSummary{Read: true, Crashes: &x.crashes, PoolsUnknown: x.unknown}
		if f := subDeliveryFacts(&w)[1]; f.text() != x.text || f.level != x.level {
			t.Errorf("%+v: %+v", x, f)
		}
	}
	w.NeedsAttention = []substrate.Attention{{Rule: substrate.RuleUploadOverdue, Severity: substrate.SeverityCritical, Count: 24}}
	if f, _, row := subUploads(&w); f.text() != "24 snapshots not stored yet" || f.level != health.LevelUnhealthy || row == nil {
		t.Errorf("%+v", f)
	}
	w.NeedsAttention = nil
	if f, _, _ := subUploads(&w); f.value != "Unknown" {
		t.Errorf("uploads no check read: %+v", f)
	}
	w.Checks = append(w.Checks, substrate.Check{Rule: substrate.RuleUploadOverdue, Ran: true})
	if f, _, _ := subUploads(&w); f.value != "No overdue uploads found" {
		t.Errorf("%+v", f)
	}
}

func TestSubChecks(t *testing.T) {
	w := substrateFixture("on")
	w.Checks = append(w.Checks, substrate.Check{Label: "Pool verdicts", Why: "collecting", Collecting: true})
	if summary, _, lists := subChecks(&w); summary != "2 of 4 checks ran · 1 still running, 1 could not" || lists[1].title != "Still running: collecting" {
		t.Errorf("%q %+v", summary, lists)
	}
}

func TestSubAtespaceCount(t *testing.T) {
	zero, three := 0, 3
	for _, x := range []struct {
		read string
		n    *int
		want string
	}{{"denied", nil, "No access"}, {"partial", &zero, "Unknown"}, {"partial", &three, "≥3"}, {"unread", nil, "not read"}, {"full", nil, "not read"}, {"full", &zero, "0"}} {
		if got, _, _ := subAtespaceCount(x.read, x.n, "actors"); got != x.want {
			t.Errorf("%s: %q, want %q", x.read, got, x.want)
		}
	}
}

func TestSubAttentionFold(t *testing.T) {
	rows := make([]substrate.Attention, 7)
	for i := range rows {
		rows[i].Severity = substrate.SeverityWarning
	}
	if subAttentionShown(rows) != 3 || subAttentionShown(rows[:2]) != 2 {
		t.Error("the budget")
	}
	for i := range 5 {
		rows[i].Severity = substrate.SeverityCritical
	}
	if subAttentionShown(rows) != 5 {
		t.Error("a critical row folds away")
	}
	rows[6].Severity = substrate.SeverityInfo
	if got := subAttentionMore(rows[5:]); got != "Show 2 more (1 warning, 1 info)" {
		t.Error(got)
	}
}

func TestSubRemedies(t *testing.T) {
	tmpl := func(name string, n int, step string) substrate.Tally {
		g := substrate.Tally{Subject: &substrate.Subject{Kind: substrate.SubjectActorTemplate, Atespace: "a", Name: name}, Count: n, NextStep: step}
		if step != "" {
			g.Cause = substrate.CauseMemoryLimit
		}
		return g
	}
	r := substrate.Attention{Rule: substrate.RuleCrashedActors, Count: 15, Subject: substrate.Subject{Kind: substrate.SubjectActors, Filter: map[string]string{"state": "crashed"}},
		Groups: []substrate.Tally{tmpl("x", 11, "more memory"), tmpl("y", 1, "more memory"), tmpl("z", 1, ""), tmpl("q", 2, "")}}
	remedies, rest := subRemedies(&r)
	if len(remedies) != 1 || remedies[0].count() != 12 || len(rest) != 2 || !subSplits(&r) {
		t.Fatalf("%+v %+v", remedies, rest)
	}
	if got := subOthersLead(&r, remedies, rest); got != "The other 3 include crashes for other reasons" {
		t.Error(got)
	}
	r.Groups[3].Count, r.Count = 1, 14
	remedies, rest = subRemedies(&r)
	if got := subOthersLead(&r, remedies, rest); got != "The other 2 crashed for another reason" {
		t.Error(got)
	}
	if f := subGroupFilter(&r, r.Groups[0]); f["state"] != "crashed" || f["template"] != "a/x" || r.Subject.Filter["template"] != "" {
		t.Errorf("%v %v", f, r.Subject.Filter)
	}
}

func TestSubKubectlTarget(t *testing.T) {
	local := func(s *substrateapi.Settings, source string) *subConnection {
		x := &subConnection{}
		x.View, x.Saved, x.Settings = "local", true, s
		x.Target = k8s.ProfileTarget{Context: "ctx", InFileName: "dev", Source: source}
		return x
	}
	shared := func() *substrateapi.Settings { return &substrateapi.Settings{Identity: "shared"} }
	if got := subKubectlFor(local(shared(), "/home/me/kube configs/staging"), "ctx"); got.flags != " --kubeconfig '/home/me/kube configs/staging' --context dev" {
		t.Errorf("%+v", got)
	}
	if got := subKubectlFor(local(shared(), "/x"), "another"); got != (subKubectl{}) {
		t.Errorf("another context's command: %+v", got)
	}
	for _, src := range []string{"CAPI", "relative/kubeconfig", "C:relative"} {
		if got := subKubectlFor(local(shared(), src), "ctx"); got.flags != "" || !strings.Contains(got.guidance, "a kubeconfig and context for the cluster shown here") {
			t.Errorf("%s: %+v", src, got)
		}
	}
	for _, src := range []string{`C:\Users\me\config`, "D:/kube/config", `\\server\share\config`} {
		if got := subKubectlFor(local(shared(), src), "ctx"); got.flags == "" {
			t.Errorf("%s: %+v", src, got)
		}
	}
	s := &substrateapi.Settings{Identity: "tokenFile", TokenFile: "/home/me/substrate auth/ate.token", Endpoint: "127.0.0.1:18443"}
	if got := subKubectlFor(local(s, "/x"), "ctx"); !strings.HasSuffix(got.flags, " --endpoint 127.0.0.1:18443 --token-file '/home/me/substrate auth/ate.token'") {
		t.Errorf("%+v", got)
	}
	s.CAFile = "/ca.pem"
	if got := subKubectlFor(local(s, "/x"), "ctx"); !strings.Contains(got.guidance, "127.0.0.1:18443 with the CA and server name") {
		t.Errorf("%+v", got)
	}
	s.CAFile, s.Endpoint = "", "api.ate-system.svc:443"
	if got := subKubectlFor(local(s, "/x"), "ctx"); !strings.Contains(got.guidance, "resolve and reach api.ate-system.svc:443") {
		t.Errorf("%+v", got)
	}
	m := &subConnection{}
	m.View, m.Managed.Endpoint, m.Managed.ServerName = "managed", "api.ate-system.svc:443", "api.ate-system.svc"
	if got := subKubectlFor(m, "ctx"); !strings.Contains(got.guidance, "port-forwards to the ate-system/api Service") {
		t.Errorf("%+v", got)
	}
	m.Managed.Endpoint = "other.ate-system.svc:443"
	if got := subKubectlFor(m, "ctx"); !strings.Contains(got.guidance, "configured for other.ate-system.svc:443") {
		t.Errorf("%+v", got)
	}
}

func TestSubPoolRows(t *testing.T) {
	w := substrateFixture("on")
	w.Pools[1].Capacity, w.Pools[0].Capacity = substrate.CapacityFree, substrate.CapacityShort
	w.NeedsAttention = []substrate.Attention{{Rule: substrate.RulePoolShort, Severity: substrate.SeverityAlert, Reading: "One. Two.", Subject: substrate.Subject{Kind: substrate.SubjectWorkerPool, Namespace: "ate-system", Name: "batch"}}}
	rows, counts := subPoolRows(&w, "", subPoolsAll)
	if counts != [3]int{2, 1, 1} || rows[0].Name != "batch" {
		t.Errorf("%v %+v", counts, rows)
	}
	if rows, _ = subPoolRows(&w, " GPU ", subPoolsAll); len(rows) != 1 || rows[0].Name != "gpu" {
		t.Errorf("%+v", rows)
	}
	actors := 9
	r := substrate.PoolRow{Actors: &actors, Placement: &substrate.Placement{Complete: true, Workers: substrate.WorkerCounts{Active: 1, Draining: 1}, Slots: substrate.Usage{Used: 6, Total: 10}}}
	if text, sub, _, _ := subPoolSlotCell(&r, true, false); text != "6 of 10 used" || sub != "+3 on non-active workers" {
		t.Error(text, sub)
	}
	r.Placement.Complete = false
	if text, sub, _, _ := subPoolSlotCell(&r, true, false); text != "≥6 used · ≥10 slots" || sub != "" {
		t.Error(text, sub)
	}
	r.Placement.Workers.Active = 0
	if text, _, known := subPoolWorkers(&r); text != "Unknown" || known {
		t.Error(text)
	}
}

func TestSubIdentity(t *testing.T) {
	text := func(x substrateapi.APITier) string {
		var b strings.Builder
		for _, r := range subIdentityRuns(x, subStatus{}, time.Now()) {
			b.WriteString(r.Text)
		}
		return b.String()
	}
	for want, x := range map[string]substrateapi.APITier{
		"api:443 as a token file": {Endpoint: "api:443", Identity: &substrateapi.Identity{Mode: "tokenFile"}},
		"api:443 as system:serviceaccount:ate-system:ate-client · read just now":                            {Endpoint: "api:443", ReadAt: time.Now(), Identity: &substrateapi.Identity{Mode: "shared", Principal: "system:serviceaccount:ate-system:ate-client"}},
		"as Substrate’s shared client identity (ate-system/ate-client), minted with your Kubernetes access": {Identity: &substrateapi.Identity{Mode: "sharedAsCaller"}},
	} {
		if got := text(x); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
