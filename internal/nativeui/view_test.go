package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// fakeAPI answers the routes the window reads, as Radar's server would.
type fakeAPI struct {
	mu       sync.Mutex
	switched []string
	listHits map[string]int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	p := r.URL.Path
	// As the server's host guard on a loopback-only listener does.
	if host, _, _ := strings.Cut(r.Host, ":"); host != "127.0.0.1" && host != "localhost" {
		w.WriteHeader(http.StatusForbidden)
		write(map[string]any{"error": "loopback-only Radar requires a loopback request Host"})
		return
	}
	switch {
	case p == "/api/connection":
		write(map[string]any{"state": "connected", "context": "kind-demo"})
	case p == "/api/contexts":
		write([]map[string]any{{"name": "kind-demo", "isCurrent": true}, {"name": "prod"}})
	case strings.HasPrefix(p, "/api/contexts/") && r.Method == http.MethodPost:
		f.switched = append(f.switched, strings.TrimPrefix(p, "/api/contexts/"))
		write(map[string]any{"status": "ok"})
	case p == "/api/namespaces":
		write([]map[string]any{{"name": "default"}, {"name": "kube-system"}})
	case p == "/api/resources/pods":
		if f.listHits == nil {
			f.listHits = map[string]int{}
		}
		f.listHits[r.URL.Query().Get("namespaces")]++
		write(map[string]any{
			"kind": "pods",
			"items": []any{
				pod("web-1", "default", "Running", ""),
				pod("api-1", "default", "Running", "CrashLoopBackOff"),
			},
			"coverage": map[string]any{"status": "complete", "scope": map[string]any{"type": "cluster"}, "gaps": []any{}},
		})
	case p == "/api/resources/nodes":
		w.WriteHeader(http.StatusForbidden)
		write(map[string]any{"error": "nodes is forbidden"})
	case p == "/api/resources/pods/default/web-1":
		write(map[string]any{"resource": pod("web-1", "default", "Running", "")})
	default:
		http.NotFound(w, r)
	}
}

// harness runs posted callbacks on the test goroutine, the tester's UI thread.
type harness struct {
	t     *testing.T
	queue chan func()
	tt    *ui.Tester
	app   *App
	api   *fakeAPI
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, queue: make(chan func(), 64), api: &fakeAPI{}}
	h.app = New(NewClient(h.api, "127.0.0.1:9280"), "test", func(fn func()) { h.queue <- fn })
	h.tt = ui.NewTester(h.app.View, 1280, 800)
	h.app.post(func() {
		h.app.refreshCluster()
		h.app.reloadList()
	})
	h.settle()
	return h
}

// settle runs callbacks until none arrive for a short while.
func (h *harness) settle() {
	h.t.Helper()
	for {
		select {
		case fn := <-h.queue:
			fn()
			h.tt.Frame()
		case <-time.After(150 * time.Millisecond):
			h.tt.Frame()
			return
		}
	}
}

func TestWindowListsPodsWithStatus(t *testing.T) {
	h := newHarness(t)
	for _, want := range []string{"Pods", "web-1", "api-1", "CrashLoopBackOff", "Connected", "kind-demo"} {
		if !h.tt.HasText(want) {
			t.Errorf("missing %q; texts %q", want, h.tt.Texts())
		}
	}
}

func TestClickingARowOpensItsYAML(t *testing.T) {
	h := newHarness(t)
	if err := h.tt.Click("web-1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detailKey != "pods/default/web-1" {
		t.Fatalf("detail key %q", h.app.detailKey)
	}
	if h.app.detailCode == nil || !strings.Contains(h.app.detailCode.Buffer.String(), "phase: Running") {
		t.Fatalf("yaml not loaded: %v", h.app.detailErr)
	}
	if err := h.tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detailKey != "" {
		t.Fatal("detail stayed open after Close")
	}
}

func TestFilterNarrowsTheTable(t *testing.T) {
	h := newHarness(t)
	h.app.query = "api"
	h.tt.Frame()
	if h.tt.HasText("web-1") || !h.tt.HasText("api-1") {
		t.Fatalf("filter did not apply; texts %q", h.tt.Texts())
	}
}

func TestNamespaceFilterIsSentToTheList(t *testing.T) {
	h := newHarness(t)
	h.app.setNamespace("kube-system")
	h.settle()
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	if h.api.listHits["kube-system"] == 0 {
		t.Fatalf("list never asked for the namespace: %v", h.api.listHits)
	}
}

func TestDeniedListShowsTheServerError(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1280, 1200)
	if err := h.tt.Click("Nodes"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("nodes is forbidden") {
		t.Fatalf("error not shown; texts %q", h.tt.Texts())
	}
}

func TestSwitchContextCallsTheRoute(t *testing.T) {
	h := newHarness(t)
	h.app.switchContext("prod")
	h.settle()
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	if len(h.api.switched) != 1 || h.api.switched[0] != "prod" {
		t.Fatalf("switched %v", h.api.switched)
	}
}
