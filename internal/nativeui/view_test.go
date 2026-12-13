package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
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
	gets     map[string]int
	push     chan string // frames written to open event streams
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{listHits: map[string]int{}, gets: map[string]int{}, push: make(chan string, 8)}
}

func (f *fakeAPI) hits(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[path]
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	// As the server's host guard on a loopback-only listener does.
	if host, _, _ := strings.Cut(r.Host, ":"); host != "127.0.0.1" && host != "localhost" {
		w.WriteHeader(http.StatusForbidden)
		write(map[string]any{"error": "loopback-only Radar requires a loopback request Host"})
		return
	}
	p := r.URL.Path
	if p == "/api/events/stream" {
		f.stream(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets[p]++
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
	case p == "/api/api-resources":
		write([]map[string]any{
			{"group": "cert-manager.io", "version": "v1", "kind": "Certificate", "name": "certificates", "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}},
		})
	case p == "/api/resources/pods":
		f.listHits[r.URL.Query().Get("namespaces")]++
		write(map[string]any{
			"kind": "pods",
			"items": []any{
				pod("web-1", "default", "Running", ""),
				pod("api-1", "default", "Running", "CrashLoopBackOff"),
			},
			"coverage": map[string]any{"status": "complete", "scope": map[string]any{"type": "cluster"}, "gaps": []any{}},
		})
	case p == "/api/resources/certificates":
		if r.URL.Query().Get("group") != "cert-manager.io" {
			w.WriteHeader(http.StatusBadRequest)
			write(map[string]any{"error": "group missing"})
			return
		}
		write(map[string]any{"kind": "certificates", "items": []any{
			map[string]any{"metadata": map[string]any{"name": "tls-web", "namespace": "default", "uid": "c1"},
				"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}},
		}, "coverage": map[string]any{"status": "complete", "gaps": []any{}}})
	case p == "/api/resources/nodes":
		w.WriteHeader(http.StatusForbidden)
		write(map[string]any{"error": "nodes is forbidden"})
	case p == "/api/resources/pods/default/web-1":
		write(map[string]any{
			"resource": pod("web-1", "default", "Running", ""),
			"relationships": map[string]any{
				"owner":          map[string]any{"kind": "ReplicaSet", "namespace": "default", "name": "web-7d9f"},
				"services":       []any{map[string]any{"kind": "Service", "namespace": "default", "name": "web"}},
				"serviceAccount": map[string]any{"kind": "ServiceAccount", "namespace": "default", "name": "web", "state": "denied"},
				"ownership":      map[string]any{"complete": true},
			},
		})
	case p == "/api/resources/services/default/web":
		write(map[string]any{"resource": map[string]any{
			"metadata": map[string]any{"name": "web", "namespace": "default"},
			"spec":     map[string]any{"type": "ClusterIP", "clusterIP": "10.0.0.7"},
		}})
	case p == "/api/resources/services":
		write(map[string]any{"kind": "services", "items": []any{}, "coverage": map[string]any{"status": "complete", "gaps": []any{}}})
	case p == "/api/events":
		write([]any{
			map[string]any{"type": "Warning", "reason": "BackOff", "message": "Back-off restarting failed container", "count": float64(4),
				"involvedObject": map[string]any{"kind": "Pod", "namespace": "default", "name": "web-1"},
				"lastTimestamp":  "2026-12-13T10:00:00Z"},
			map[string]any{"type": "Normal", "reason": "Pulled", "message": "elsewhere",
				"involvedObject": map[string]any{"kind": "Pod", "namespace": "default", "name": "api-1"}},
		})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAPI) stream(w http.ResponseWriter, r *http.Request) {
	fl := w.(http.Flusher)
	fmt.Fprint(w, "event: connection_state\ndata: {\"state\":\"connected\"}\n\n")
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame := <-f.push:
			fmt.Fprint(w, frame)
			fl.Flush()
		}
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
	h := &harness{t: t, queue: make(chan func(), 256), api: newFakeAPI()}
	h.app = New(NewClient(h.api, "127.0.0.1:9280"), "test", func(fn func()) { h.queue <- fn })
	h.tt = ui.NewTester(h.app.View, 1280, 900)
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

// until runs callbacks until cond holds, or fails after a while.
func (h *harness) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.After(3 * time.Second)
	for !cond() {
		select {
		case fn := <-h.queue:
			fn()
			h.tt.Frame()
		case <-time.After(50 * time.Millisecond):
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s", what)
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

func openWeb1(t *testing.T, h *harness) {
	t.Helper()
	if err := h.tt.Click("web-1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.key() != "pods/default/web-1" {
		t.Fatalf("detail not open: %+v", h.app.detail)
	}
}

func TestClickingARowOpensItsOverview(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	for _, want := range []string{"Overview", "Metadata", "Pod · default", "Related 3"} {
		if !h.tt.HasText(want) {
			t.Errorf("missing %q; texts %q", want, h.tt.Texts())
		}
	}
	if err := h.tt.Click("YAML"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !strings.Contains(h.app.detail.code.Buffer.String(), "phase: Running") {
		t.Fatalf("yaml not loaded")
	}
	if err := h.tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail != nil {
		t.Fatal("detail stayed open after Close")
	}
}

func TestRelatedOpensTheReferencedObject(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	if err := h.tt.Click("Related 3"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("no access") {
		t.Errorf("a denied reference should say so; texts %q", h.tt.Texts())
	}
	if err := h.tt.Click("Service default/web"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.key() != "services/default/web" {
		t.Fatalf("followed to %+v", h.app.detail)
	}
	if h.app.item.Resource != "services" {
		t.Fatalf("list shows %s, want services", h.app.item.Resource)
	}
}

func TestEventsTabShowsOnlyThisObjectsEvents(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	// "Events" also names a sidebar item; the tab click itself is covered by Related.
	h.app.setTab(tabEvents)
	h.settle()
	if !h.tt.HasText("BackOff") || h.tt.HasText("Pulled") {
		t.Fatalf("events tab; texts %q", h.tt.Texts())
	}
	if !h.tt.HasText("×4") {
		t.Errorf("count missing; texts %q", h.tt.Texts())
	}
}

func TestCRDsAreListedWithTheirGroup(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1280, 1600)
	h.tt.Frame()
	if err := h.tt.Click("cert-manager.io"); err != nil { // opens the closed section
		t.Fatal(err)
	}
	h.settle()
	if err := h.tt.Click("Certificates"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("tls-web") {
		t.Fatalf("CRD list; err %v texts %q", h.app.listErr, h.tt.Texts())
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
	h.tt.SetSize(1280, 1400)
	h.tt.Frame()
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

func TestStreamedChangeReloadsTheListAndOpenObject(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.app.watch(ctx); close(done) }()
	defer func() {
		cancel()
		<-done
	}()
	h.until("the stream to open", func() bool { return h.app.live })

	lists, gets := h.api.hits("/api/resources/pods"), h.api.hits("/api/resources/pods/default/web-1")
	h.api.push <- "event: k8s_event\ndata: {\"kind\":\"Service\",\"namespace\":\"default\",\"name\":\"other\"}\n\n"
	h.api.push <- "event: k8s_event\ndata: {\"kind\":\"Pod\",\"namespace\":\"default\",\"name\":\"web-1\",\"operation\":\"update\"}\n\n"
	h.until("the list to reload", func() bool { return h.api.hits("/api/resources/pods") > lists })
	h.until("the object to reload", func() bool { return h.api.hits("/api/resources/pods/default/web-1") > gets })
	if !h.tt.HasText("Live updates") {
		t.Errorf("status bar should say updates are live; texts %q", h.tt.Texts())
	}
}
