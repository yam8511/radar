package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/substrate"
)

func i64(n int64) *int64 { return &n }

// substrateFixture is one read of a fleet with a memory-limit crash, a
// template no pool can run and a worker draining, shaped as
// /api/substrate/workspace answers.
func substrateFixture(state string) substrateWorkspace {
	now := time.Now()
	full := substrateapi.Coverage{State: "full"}
	pools := []substrate.PoolRow{
		{Namespace: "ate-system", Name: "batch", Kubernetes: &substrate.Pool{Namespace: "ate-system", Name: "batch", Desired: i64(2), Pods: &substrate.PoolPods{Created: 2, Ready: 1}}},
		{Namespace: "ate-system", Name: "gpu", Kubernetes: &substrate.Pool{Namespace: "ate-system", Name: "gpu", Desired: i64(1), Pods: &substrate.PoolPods{Created: 1, Ready: 1}}},
	}
	w := substrateWorkspace{
		Coverage: substrateCoverage{Pools: integration.KindCoverage{State: integration.KindCoverageFull}},
		Pools:    pools,
		Checks: []substrate.Check{
			{Rule: "crashedActors", Label: "Crashed actors", Ran: true},
			{Rule: "noMatchingPool", Label: "Templates no pool can run", Ran: true},
			{Rule: "nodeUploadsOverdue", Label: "Node snapshot uploads", Why: "Prometheus is not connected"},
		},
		NotAssessed: []string{"request routing and egress"},
		Service:     substrate.ServiceSummary{Why: "Prometheus is not connected"},
	}
	if state == "notConfigured" {
		w.Checks[0].Ran, w.Checks[0].Why = false, "Substrate's API was not read"
		w.Checks[1].Ran, w.Checks[1].Why = false, "Substrate's API was not read"
		w.Summary.Pools = &struct {
			Total  int `json:"total"`
			Short  int `json:"short"`
			Full   int `json:"full"`
			NoRoom int `json:"noRoom"`
		}{Total: 2}
		w.APITier = substrateapi.APITier{State: "notConfigured", Code: "notConfigured", Reason: "No Substrate connection is saved for this context."}
		w.NeedsAttention = []substrate.Attention{}
		return w
	}
	w.APITier = substrateapi.APITier{State: "connected", ReadAt: now}
	w.Coverage.SnapshotCoverage = &substrateapi.SnapshotCoverage{Actors: full, Templates: full, Workers: full, Atespaces: full}
	w.Summary.Pools = &struct {
		Total  int `json:"total"`
		Short  int `json:"short"`
		Full   int `json:"full"`
		NoRoom int `json:"noRoom"`
	}{Total: 2, Short: 1}
	w.Summary.Workers = &substrate.WorkerCounts{Total: 3, Active: 2, Draining: 1}
	w.Summary.Slots = &substrate.Usage{Used: 5, Total: 20}
	w.Summary.Actors = &struct {
		Total          int `json:"total"`
		Crashed        int `json:"crashed"`
		AttentionCount int `json:"attentionCount"`
	}{Total: 12, Crashed: 3, AttentionCount: 3}
	noPool := 1
	w.Summary.Templates = &struct {
		Total          int  `json:"total"`
		GoldenFailed   int  `json:"goldenFailed"`
		AttentionCount int  `json:"attentionCount"`
		NoMatchingPool *int `json:"noMatchingPool,omitempty"`
	}{Total: 4, GoldenFailed: 1, AttentionCount: 2, NoMatchingPool: &noPool}
	tmpl := substrate.Subject{Kind: substrate.SubjectActorTemplate, Atespace: "team-a", Name: "coder"}
	w.NeedsAttention = []substrate.Attention{
		{ID: "crashed", Rule: "crashedActors", Severity: "critical", Title: "3 actors crashed",
			Reading:  "Their worker killed them for exceeding the memory limit. Substrate keeps them crashed until reverted.",
			NextStep: "Revert each actor, then move it to a template with more memory.",
			Command:  "kubectl ate revert actor <name> -a <atespace>", ThenCommand: "kubectl ate update actor <name> -a <atespace> --template <new-template>",
			Subject: substrate.Subject{Kind: substrate.SubjectActors, Filter: map[string]string{"state": "crashed"}},
			Count:   3, Since: now.Add(-12 * time.Minute),
			Groups: []substrate.Tally{{Subject: &tmpl, Count: 3, Cause: "memoryLimit"}}},
		{ID: "nopool", Rule: "noMatchingPool", Severity: "alert", Title: "No pool can run template gpu-coder",
			Reading: "Its worker selector matches no WorkerPool.", NextStep: "Add a pool with the selector's labels.",
			Subject: substrate.Subject{Kind: substrate.SubjectActorTemplate, Atespace: "team-a", Name: "gpu-coder"}, Count: 1},
		{ID: "drain", Rule: "workerDraining", Severity: "info", Title: "Worker batch-7c9 is draining",
			Reading: "It still holds 2 actors.", NextStep: "Suspend them synchronously before the Pod is gone.",
			Subject: substrate.Subject{Kind: substrate.SubjectWorker, Name: "batch-7c9"},
			Related: []substrate.Subject{{Kind: substrate.SubjectWorkerPool, Namespace: "ate-system", Name: "batch"}}, Count: 1},
	}
	w.Atespaces = []substrateAtespace{{Name: "team-a", ActorsRead: "full", Actors: &substrate.StateCounts{Total: 12}, TemplatesRead: "full", Templates: intp(4)}}
	return w
}

func (f *fakeAPI) serveSubstrate(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	p := r.URL.Path
	if p == "/api/substrate/workspace" {
		write(substrateFixture(f.substrate))
		return
	}
	switch p {
	case "/api/substrate/status":
		write(map[string]any{"installed": true, "canConfigure": true, "apiTier": substrateFixture(f.substrate).APITier,
			"apiService": map[string]any{"namespace": "ate-system", "name": "api", "port": 443, "found": true}})
		return
	case "/api/substrate/connection":
		write(map[string]any{"view": "local", "saved": true, "settings": map[string]any{"identity": "shared"},
			"target": map[string]any{"context": "kind-demo", "inFileName": "dev", "source": "/home/me/kube configs/dev"}})
		return
	}
	if f.substrate == "notConfigured" {
		w.WriteHeader(http.StatusConflict)
		write(map[string]string{"error": "No Substrate connection is saved for this context.", "code": "notConfigured"})
		return
	}
	full := substrateapi.Coverage{State: "full"}
	now := time.Now()
	switch p {
	case "/api/substrate/actors":
		f.substrateQuery = r.URL.RawQuery
		rows := []substrate.ActorRow{
			{Atespace: "team-a", Name: "build-1", State: "crashed", Cause: "memoryLimit", Reason: "killed for exceeding its memory limit",
				Template: substrate.Ref{Atespace: "team-a", Name: "coder"}, UpdateTime: now.Add(-12 * time.Minute)},
			{Atespace: "team-a", Name: "chat-2", State: "running", Template: substrate.Ref{Atespace: "team-a", Name: "coder"},
				Worker: &substrate.WorkerPodRef{Worker: "w1", Namespace: "ate-system", Pool: "batch", Pod: "batch-5d2"}, UpdateTime: now.Add(-time.Hour)},
		}
		if r.URL.Query().Get("state") == "crashed" {
			rows = rows[:1]
		}
		total, attention := len(rows), 1
		write(substrateActors{Coverage: full, Total: &total, AttentionCount: &attention,
			Counts: &substrate.StateCounts{Total: 12, ByState: map[string]int{"running": 9, "crashed": 3}}, Rows: rows})
	case "/api/substrate/workers":
		var out substrateWorkers
		out.Coverage.Workers, out.Coverage.Actors = full, full
		out.Counts = &substrate.WorkerCounts{Total: 2, Active: 1, Draining: 1}
		ready, held := true, int64(600)
		out.Workers = []substrateWorkerRow{
			{Worker: substrate.Worker{Name: "w1", Namespace: "ate-system", Pool: "batch", Pod: "batch-5d2", Node: "node-a", State: "active",
				Capacity: &substrate.Resources{Actors: 10, CPUMillicores: 4000, MemoryBytes: 8 << 30}, Allocated: &substrate.Resources{Actors: 4}}, HasFreeSlot: true, PodReady: &ready},
			{Worker: substrate.Worker{Name: "batch-7c9", Namespace: "ate-system", Pool: "batch", Pod: "batch-7c9", Node: "node-b", State: "draining"},
				PodReady: &ready, PodTerminating: true, HeldForSeconds: &held, AttentionSeverity: "info"},
		}
		write(out)
	case "/api/substrate/templates":
		var out substrateTemplates
		out.Coverage.Templates, out.Coverage.Actors = full, full
		n := 2
		out.Templates = []substrate.TemplateRow{
			{Atespace: "team-a", Name: "coder", Golden: substrate.Golden{State: "ready"}, Actors: &substrate.StateCounts{Total: 12, ByState: map[string]int{"running": 9, "crashed": 3}},
				AttentionCount: &n, MatchingPools: []substrate.PoolRef{{Namespace: "ate-system", Name: "batch"}}, MatchingPoolsComplete: true, CPUMillicores: 500, MemoryBytes: 512 << 20},
			{Atespace: "team-a", Name: "gpu-coder", Golden: substrate.Golden{State: "building", Blocked: "noMatchingPool"}, MatchingPools: []substrate.PoolRef{}, MatchingPoolsComplete: true},
		}
		write(out)
	default:
		http.NotFound(w, r)
	}
}

func substrateHarness(t *testing.T, state string) *harness {
	t.Helper()
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.substrate = state
	h.api.mu.Unlock()
	h.app.post(h.app.refreshCluster)
	h.settle()
	h.app.showPage(pageSubstrate)
	h.settle()
	h.settle() // the page's reads start with its first frame
	return h
}

func (h *harness) allText() string { return strings.Join(h.tt.Texts(), "\n") }
