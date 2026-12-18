package nativeui

import (
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"
)

func TestJobSetRoles(t *testing.T) {
	obj := map[string]any{"spec": map[string]any{"replicatedJobs": []any{map[string]any{"name": "leader"}, "bad", map[string]any{"name": "worker"}, map[string]any{"name": "leader"}}}}
	if got := jobSetRoles(obj, ""); !slices.Equal(got, []string{"leader", "worker"}) {
		t.Errorf("roles %v", got)
	}
	if got := jobSetRoles(obj, "gone"); !slices.Equal(got, []string{"leader", "worker", "gone"}) {
		t.Errorf("a chosen role no longer declared dropped: %v", got)
	}
	if got := jobSetRoles(map[string]any{"spec": "broken"}, ""); len(got) != 0 {
		t.Errorf("malformed spec %v", got)
	}
}

func TestAJobSetReadsLogsAcrossItsMembers(t *testing.T) {
	h := jobSetHarness(t)
	var mu sync.Mutex
	var queries []string
	h.route("/api/jobsets/default/llm/logs", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"uid": "js", "capturedAt": "2026-12-01T10:00:00Z",
			"notice": "Showing 2 of 3 container sources.",
			"logs":   []any{map[string]any{"pod": "llm-leader-0-abc", "container": "main", "content": "loss 0.42", "sourceLabel": "leader/0 · main"}}})
	})
	h.app.setTab(tabLogs)
	h.settle()
	h.wantTexts("member logs", "Log scope")

	h.app.detail.batch.logScope = jobSetScopeAll
	h.settle()
	h.tt.Frame()
	h.settle()
	h.wantNoTexts("all members", "Follow")
	h.wantTexts("all members", jobSetSnapshotBounds, "Showing 2 of 3 container sources.", "Refresh")
	lv := h.app.detail.batch.agg
	if lv == nil || len(lv.entries) != 1 || lv.entries[0].Pod != "leader/0 · main" || lv.snapshot == "" {
		t.Fatalf("snapshot %+v", lv)
	}

	h.app.detail.batch.logScope = jobSetScopeRole
	h.app.detail.batch.logRole = "worker"
	h.settle()
	h.tt.Frame()
	h.settle()
	mu.Lock()
	got := slices.Clone(queries)
	mu.Unlock()
	if !slices.Contains(got, "tailLines=500") || !slices.Contains(got, "role=worker&tailLines=500") {
		t.Errorf("queries %q", got)
	}

	h.app.detail.batch.logScope = ""
	h.settle()
	h.tt.Frame()
	h.settle()
	if h.app.detail.batch.agg != nil || !lv.closed {
		t.Error("the snapshot stayed after going back to the selected Job")
	}
}
