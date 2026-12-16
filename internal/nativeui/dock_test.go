package nativeui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/gorilla/websocket"
	"github.com/skyhook-io/radar/pkg/traffic"
)

// shellServer plays the server's side of terminals. first answers each
// connection by its query; input is echoed and recorded.
type shellServer struct {
	mu    sync.Mutex
	opens []string // path?query of each shell
	input strings.Builder
	open  int
	first func(r *http.Request) []terminalMessage
}

func (s *shellServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.opens = append(s.opens, r.URL.Path+"?"+r.URL.RawQuery)
	first := []terminalMessage{{Type: "output", Data: "$ "}}
	if s.first != nil {
		first = s.first(r)
	}
	s.mu.Unlock()
	ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	s.mu.Lock()
	s.open++
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.open--; s.mu.Unlock() }()
	for _, m := range first {
		data, _ := json.Marshal(m)
		_ = ws.WriteMessage(websocket.TextMessage, data)
		if m.Type == "error" {
			return
		}
	}
	for {
		_, frame, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var m terminalMessage
		_ = json.Unmarshal(frame, &m)
		if m.Type != "input" {
			continue
		}
		s.mu.Lock()
		s.input.WriteString(m.Data)
		s.mu.Unlock()
		data, _ := json.Marshal(terminalMessage{Type: "output", Data: m.Data})
		_ = ws.WriteMessage(websocket.TextMessage, data)
	}
}

func (s *shellServer) typed() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.input.String()
}

func (s *shellServer) running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

func (s *shellServer) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.opens)
}

func dockHarness(t *testing.T) (*harness, *shellServer) {
	t.Helper()
	if err := terminal.Load(); err != nil {
		t.Skipf("the terminal's library is not available: %v", err)
	}
	h := newHarness(t)
	s := &shellServer{}
	srv := httptest.NewServer(s)
	h.app.client.host = strings.TrimPrefix(srv.URL, "http://")
	t.Cleanup(func() { h.app.closeAllDockTabs(); srv.Close() })
	return h, s
}

func dockPod() map[string]any {
	running := map[string]any{"running": map[string]any{}}
	return map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "web-1", "namespace": "default", "uid": "uid-1"},
		"spec": map[string]any{
			"initContainers": []any{map[string]any{"name": "setup"}},
			"containers":     []any{map[string]any{"name": "app"}, map[string]any{"name": "proxy"}},
		},
		"status": map[string]any{
			"phase":                 "Running",
			"conditions":            []any{map[string]any{"type": "Initialized", "status": "True"}},
			"initContainerStatuses": []any{map[string]any{"name": "setup", "state": map[string]any{"terminated": map[string]any{"exitCode": float64(0)}}}},
			"containerStatuses":     []any{map[string]any{"name": "app", "state": running}, map[string]any{"name": "proxy", "state": running}},
		},
	}
}

func (h *harness) route(path string, v any) {
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	if h.api.routes == nil {
		h.api.routes = map[string]any{}
	}
	h.api.routes[path] = v
}

func openPodShell(t *testing.T, h *harness) *dockTab {
	t.Helper()
	h.route("/api/resources/pods/default/web-1", map[string]any{"resource": dockPod()})
	openWeb1(t, h)
	h.click("Terminal")
	tab := h.app.dock.tab(h.app.dock.active)
	h.until("the shell", func() bool { return tab.shell != nil && !tab.shell.connecting })
	h.settle()
	return tab
}

func screen(t *dockTab) string {
	if t.shell == nil || t.shell.term == nil {
		return ""
	}
	return t.shell.term.Text()
}

func TestPodTerminalOpensInTheDock(t *testing.T) {
	h, s := dockHarness(t)
	tab := openPodShell(t, h)
	h.until("the prompt", func() bool { return strings.Contains(screen(tab), "$") })
	if q := s.asked()[0]; !strings.HasPrefix(q, "/api/pods/default/web-1/exec?") || !strings.Contains(q, "container=app") || !strings.Contains(q, "uid=uid-1") || !strings.Contains(q, "connection=conn-1") {
		t.Errorf("asked %q", q)
	}
	h.wantTexts("the terminal", "web-1/app", "Container", "Search")

	// The shell has the keyboard: its keys are no shortcuts.
	h.tt.Type("ls")
	h.tt.Key(ui.Ctrl, ui.KeyK)
	h.until("the keys to arrive", func() bool { return s.typed() == "ls\x0b" })
	if h.app.omni.open {
		t.Error("Ctrl+K in a shell opened the search box")
	}

	// The page changes; the shell stays.
	h.app.showPage(pageAudit)
	h.settle()
	if s.running() != 1 || !h.tt.HasText("web-1/app") {
		t.Errorf("the shell did not outlive the page: %d running", s.running())
	}
	// The same target is the same tab.
	h.app.openPodTerminal(dockPod(), "")
	if len(h.app.dock.tabs) != 1 {
		t.Errorf("%d tabs, want the open one reused", len(h.app.dock.tabs))
	}

	h.app.setShellContainer(tab, "proxy")
	h.until("the other container", func() bool { return len(s.asked()) == 2 && !tab.shell.connecting })
	h.settle()
	if !strings.Contains(s.asked()[1], "container=proxy") || tab.title != "web-1/proxy" {
		t.Errorf("asked %q, title %q", s.asked()[1], tab.title)
	}
	h.click("Close web-1/proxy")
	h.until("the shell to close", func() bool { return s.running() == 0 })
	if h.app.dock.expanded || h.tt.HasText("web-1/proxy") {
		t.Error("the dock should go with its last tab")
	}
}

func TestTerminalEndsWithItsConnection(t *testing.T) {
	h, s := dockHarness(t)
	tab := openPodShell(t, h)
	h.until("the prompt", func() bool { return strings.Contains(screen(tab), "$") })
	h.app.client.connID.Store("conn-2")
	h.tt.Frame()
	h.until("the shell to close", func() bool { return s.running() == 0 })
	h.settle()
	if !strings.Contains(h.allText(), "This terminal ended because the cluster connection it ran on closed") || !strings.Contains(screen(tab), "$") {
		t.Errorf("want the notice under the output kept; texts %q", h.tt.Texts())
	}
	h.app.startShell(tab)
	h.settle()
	if len(s.asked()) != 1 {
		t.Error("an ended terminal connected again")
	}
	h.click("Terminal")
	h.settle()
	if len(h.app.dock.tabs) != 2 {
		t.Errorf("%d tabs, want a new one on the new connection", len(h.app.dock.tabs))
	}
}

func TestTerminalSaysWhyItCouldNotStart(t *testing.T) {
	h, s := dockHarness(t)
	s.first = func(*http.Request) []terminalMessage {
		return []terminalMessage{{Type: "error", Data: "no shell", ErrorType: "shell_not_found", Executable: "/bin/sh"}}
	}
	tab := openPodShell(t, h)
	h.until("the error", func() bool { return tab.shell.err != "" })
	h.wantTexts("no shell", "Couldn't start a shell in container app", "This image may not include /bin/sh.", "Retry terminal")
	s.mu.Lock()
	s.first = func(*http.Request) []terminalMessage {
		return []terminalMessage{{Type: "error", Data: "replaced", ErrorType: "pod_replaced"}}
	}
	s.mu.Unlock()
	h.click("Retry terminal")
	h.until("the second error", func() bool { return tab.shell.errType == "pod_replaced" })
	h.wantTexts("replaced", "The original Pod was replaced", "Open current Pod details")
	if h.tt.HasText("Reconnect") || h.tt.HasText("Retry") {
		t.Error("a replaced Pod's terminal can not be opened again")
	}
	// After output, an error belongs to the screen instead.
	s.mu.Lock()
	s.first = func(*http.Request) []terminalMessage {
		return []terminalMessage{{Type: "output", Data: "$ "}, {Type: "error", Data: "exit code 137"}}
	}
	s.mu.Unlock()
	h.app.startShell(tab)
	h.until("the error on the screen", func() bool { return strings.Contains(screen(tab), "exit code 137") })
	h.until("it to end", func() bool { return tab.shell.closed })
	h.wantTexts("ended", "Reconnect")
	if tab.shell.err != "" {
		t.Errorf("err %q", tab.shell.err)
	}
}

func TestDockFrame(t *testing.T) {
	h := newHarness(t)
	a := h.app
	a.openWorkloadLogs("Deployment", "default", "one")
	a.openWorkloadLogs("Deployment", "default", "two")
	a.openWorkloadLogs("Deployment", "default", "three")
	a.openWorkloadLogs("StatefulSet", "default", "three")
	h.settle()
	if len(a.dock.tabs) != 4 {
		t.Fatalf("%d tabs", len(a.dock.tabs))
	}
	h.click("one logs")
	if a.dock.tab(a.dock.active).pod != "one" {
		t.Error("a click on a tab should show it")
	}
	a.closeDockTab(a.dock.active)
	if got := a.dock.tab(a.dock.active); got == nil || got.logs.kind != "StatefulSet" {
		t.Errorf("closing the open tab should show the last one, got %+v", got)
	}

	dockTop := func() float32 {
		r, ok := h.tt.Find("Dock")
		if !ok {
			t.Fatal("no dock")
		}
		return r.Y
	}
	h.tt.Frame()
	if y := dockTop(); y != 900-dockDefaultHeight {
		t.Errorf("dock at %v", y)
	}
	toggle := func(mods ui.Modifiers, key ui.Key) { h.tt.Key(mods, key); h.tt.Advance(time.Second); h.tt.Frame() }
	toggle(ui.Ctrl, ui.KeyBackquote)
	if y := dockTop(); y != 900-dockCollapsedHeight {
		t.Errorf("collapsed at %v", y)
	}
	toggle(ui.Cmd, ui.KeyJ)
	h.click("Maximize")
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if y := dockTop(); y != headerRows {
		t.Errorf("maximized at %v", y)
	}
	toggle(0, ui.KeyEscape)
	if y := dockTop(); a.dock.maximized || y != 900-dockDefaultHeight {
		t.Errorf("restored at %v", y)
	}

	h.tt.Press(640, dockTop()+2)
	h.tt.Move(640, 450)
	h.tt.Move(640, 400)
	h.tt.Release(640, 400)
	h.tt.Frame()
	if y := dockTop(); y < 396 || y > 404 {
		t.Errorf("dragged to %v, want about 400", y)
	}
	h.tt.Press(640, dockTop()+2)
	h.tt.Move(640, 100)
	h.tt.Release(640, 100)
	h.tt.Frame()
	if y := dockTop(); y < 269 || y > 271 {
		t.Errorf("dragged to %v, want the limit of 70%%", y)
	}

	h.click("Close all")
	if len(a.dock.tabs) != 0 || a.dock.expanded {
		t.Error("Close all left tabs")
	}
}

func TestLogsOpenInTheDock(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/pods/default/web-1", map[string]any{"resource": dockPod()})
	openWeb1(t, h)
	h.click("Open logs")
	h.wantTexts("the containers", "setup", "app", "proxy", "init")
	h.click("setup")
	h.settle()
	tab := h.app.dock.tab(h.app.dock.active)
	if tab == nil || tab.title != "web-1/setup" || tab.logs.container != "setup" {
		t.Fatalf("tab %+v", tab)
	}
	h.until("the lines", func() bool { return len(tab.logs.entries) == 2 })
	h.app.closeDetail()
	h.settle()
	if tab.logs.closed {
		t.Error("closing the detail ended the dock's logs")
	}
	h.app.client.connID.Store("conn-2")
	h.settle()
	h.wantTexts("the ended logs", logsEndedNotice)
	n := h.api.hits("/api/pods/default/web-1/logs/stream")
	h.app.startLogs(tab.logs)
	h.settle()
	if h.api.hits("/api/pods/default/web-1/logs/stream") != n {
		t.Error("logs of a closed connection were read from the new one")
	}
}

func nodeFixture() map[string]any {
	return map[string]any{"kind": "Node", "metadata": map[string]any{"name": "n1"},
		"status": map[string]any{"capacity": map[string]any{"nvidia.com/gpu": "2"}}}
}

func TestNodeShellOwnsItsPod(t *testing.T) {
	h, s := dockHarness(t)
	fail := true
	h.api.answers = map[string]func(string) (int, any){
		"POST /api/nodes/n1/debug": func(string) (int, any) {
			if fail {
				return 500, map[string]any{"error": "pods is forbidden"}
			}
			return 200, map[string]any{"podName": "dbg", "namespace": "default", "uid": "dbg-uid", "containerName": "debug", "status": "running"}
		},
		"DELETE /api/nodes/n1/debug": func(string) (int, any) { return 200, map[string]any{"status": "ok"} },
	}
	h.app.openNodeShell(nodeFixture())
	h.tt.Frame()
	h.wantTexts("creating", "Creating debug pod on n1...")
	h.settle()
	h.wantTexts("the failure", "Failed to create debug shell", "pods is forbidden")
	fail = false
	h.click("Retry")
	tab := h.app.dock.tab(h.app.dock.active)
	h.until("the shell", func() bool { return strings.Contains(screen(tab), "$") })
	if q := s.asked()[0]; !strings.Contains(q, "/pods/default/dbg/exec") || !strings.Contains(q, "container=debug") {
		t.Errorf("asked %q", q)
	}
	h.click("NVIDIA GPU debug commands")
	h.wantTexts("the GPU commands", "chroot /host nvidia-smi", "chroot /host nvidia-smi pmon -c 5", "dmesg | grep -i xid")
	deletes := func() int { return len(h.deletesOf("/api/nodes/n1/debug")) }
	h.app.closeDockTab(tab.id)
	h.until("the pod to be deleted", func() bool { return deletes() == 1 })

	// Closed while the pod was being made: it must not be left running.
	h.app.openNodeShell(nodeFixture())
	h.app.closeDockTab(h.app.dock.active)
	h.until("the late pod to be deleted", func() bool { return deletes() == 2 })

	// So must not quitting.
	h.app.openNodeShell(nodeFixture())
	tab = h.app.dock.tab(h.app.dock.active)
	h.until("the next shell", func() bool { return tab.debugPod != nil })
	h.app.Shutdown(3 * time.Second)
	if deletes() != 3 {
		t.Errorf("%d deletes after the shutdown, want 3", deletes())
	}
}

// deletesOf are the DELETEs of a path.
func (h *harness) deletesOf(path string) []recordedWrite {
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	var out []recordedWrite
	for _, w := range h.api.writes {
		if w.method == http.MethodDelete && strings.HasPrefix(w.path, path) {
			out = append(out, w)
		}
	}
	return out
}

func TestLocalTerminalNamesItsContext(t *testing.T) {
	h, s := dockHarness(t)
	if h.tt.HasText("Open local terminal") {
		t.Error("offered where Radar opens none")
	}
	h.api.mu.Lock()
	h.api.localShell = true
	h.api.mu.Unlock()
	h.app.refreshCluster()
	h.settle()
	s.first = func(r *http.Request) []terminalMessage {
		return []terminalMessage{{Type: "session", Context: r.URL.Query().Get("expectedContext"), KubeconfigIsolated: true}, {Type: "output", Data: "$ "}}
	}
	h.click("Open local terminal")
	tab := h.app.dock.tab(h.app.dock.active)
	h.until("the session", func() bool { return tab.reported })
	h.settle()
	if s.asked()[0] != "/api/local-terminal?expectedContext=kind-demo" {
		t.Errorf("asked %q", s.asked()[0])
	}
	h.wantTexts("the terminal", "Terminal · kind-demo", "Local Terminal", "Opened for:")

	// It keeps running beside another cluster, and says so.
	h.app.client.connID.Store("conn-2")
	h.app.context = "prod"
	h.tt.Frame()
	h.wantTexts("the other context", "Different context", "New terminal")
	if s.running() != 1 || h.app.localShellAllowed(tab) {
		t.Error("the shell should run on, and not reconnect for another context")
	}
	h.click("New terminal")
	h.until("a second shell", func() bool { return len(s.asked()) == 2 })
	if !strings.HasSuffix(s.asked()[1], "expectedContext=prod") || len(h.app.dock.tabs) != 2 {
		t.Errorf("asked %q with %d tabs", s.asked()[1], len(h.app.dock.tabs))
	}
}

func TestMultilinePasteAsksFirst(t *testing.T) {
	h, s := dockHarness(t)
	tab := openPodShell(t, h)
	h.until("the prompt", func() bool { return strings.Contains(screen(tab), "$") })
	paste := func() { h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyV); h.tt.Frame() }

	h.tt.SetClipboard("one line\n")
	paste()
	h.until("one line to paste at once", func() bool { return strings.Contains(s.typed(), "one line") })

	h.tt.SetClipboard("rm a\nrm b")
	paste()
	h.wantTexts("the question", "Paste multiple lines?", "This pastes 2 lines into the shell — they run immediately.")
	if err := h.tt.Click("Don't ask again this session"); err != nil {
		t.Fatal(err)
	}
	h.click("Cancel")
	if strings.Contains(s.typed(), "rm a") || h.app.dock.pasteQuiet {
		t.Error("a canceled paste went through, or turned the question off")
	}
	paste()
	h.click("Paste")
	h.until("the paste", func() bool { return strings.Contains(s.typed(), "rm b") })

	// A shell with bracketed paste runs nothing by itself.
	tab.shell.conn.bracketed.Store(true)
	h.tt.SetClipboard("x\ny")
	if paste(); h.app.dock.paste != nil {
		t.Error("asked although the shell brackets pastes")
	}
}

func TestTerminalSearchAndCopyOnSelect(t *testing.T) {
	h, s := dockHarness(t)
	tab := openPodShell(t, h)
	h.until("the prompt", func() bool { return strings.Contains(screen(tab), "$") })
	h.tt.Type("needle needle")
	h.until("the text", func() bool { return strings.Contains(screen(tab), "needle needle") })
	h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyF)
	h.tt.Frame()
	h.tt.Type("needle")
	h.until("the matches", func() bool { h.tt.Frame(); return h.tt.HasText("1 / 2") })
	h.tt.Key(0, ui.KeyEnter)
	h.until("the older match", func() bool { h.tt.Frame(); return h.tt.HasText("2 / 2") })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if tab.shell.searching {
		t.Error("Escape should close the search")
	}
	h.tt.Type("!")
	h.until("the keys to go to the shell again", func() bool { return strings.HasSuffix(s.typed(), "!") })

	var saved []bool
	h.app.SaveCopyOnSelect = func(on bool) error { saved = append(saved, on); return errors.New("disk full") }
	h.click("Terminal options")
	h.click("Copy on select")
	if !h.app.dock.copyOnSelect || len(saved) != 1 || !saved[0] {
		t.Errorf("copy on select %v, saved %v", h.app.dock.copyOnSelect, saved)
	}
}

func TestTrafficFlowsTab(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1440, 1000)
	now := time.Now()
	web := traffic.Endpoint{Name: "web", Namespace: "shop", Kind: "Pod"}
	db := traffic.Endpoint{Name: "db", Namespace: "shop", Kind: "Pod"}
	h.app.showPage(pageTraffic)
	h.settle()
	h.settle()
	tab := h.app.dock.flows()
	if tab == nil || h.app.dock.height != dockFlowsHeight {
		t.Fatal("the records' tab should open by itself")
	}
	h.app.traffic.hideSystem = false
	h.app.traffic.data.Flows = []traffic.Flow{
		{Source: web, Destination: db, Protocol: "tcp", Port: 80, L7Protocol: "HTTP", L7Type: "REQUEST", HTTPMethod: "GET", HTTPPath: "/a", LastSeen: now},
		{Source: web, Destination: db, Protocol: "tcp", Port: 80, L7Protocol: "HTTP", L7Type: "RESPONSE", HTTPMethod: "GET", HTTPPath: "/a", HTTPStatus: 503, LatencyNs: 2500000, Verdict: "forwarded", LastSeen: now},
		{Source: db, Destination: web, Protocol: "tcp", Port: 5432, Verdict: "dropped", DropReasonDesc: "POLICY_DENIED", TrafficDirection: "ingress", LastSeen: now.Add(-time.Second)},
	}
	h.route("/api/network-policies/evaluate", map[string]any{"verdict": "denied",
		"selectingPolicies": []any{map[string]any{"name": "lock", "kind": "NetworkPolicy", "effect": "does_not_admit", "reason": "no rule matches"}}})
	h.tt.Frame()
	h.wantTexts("the records", "/a", "503", "2.5ms", "2 flows", "STATUS")
	h.click("Flow from db to web")
	h.settle()
	h.wantTexts("the dropped record", "Dropped: blocked by network policy — no rule allowed it",
		"No current NetworkPolicy allows this traffic into shop/web", "lock (NetworkPolicy) — no matching allow rule", "no rule matches")
	h.app.traffic.flowQuery = "5432"
	h.tt.Frame()
	h.wantTexts("the search", "1 flow (filtered from 3)")
	if h.tt.HasText("STATUS") {
		t.Error("Status has nothing to show without HTTP or DNS records")
	}
	h.app.showPage(pageAudit)
	h.settle()
	if h.app.dock.flows() != nil {
		t.Error("the records' tab should close with the page")
	}
}

func TestDefaultLogContainer(t *testing.T) {
	pod := dockPod()
	if got := defaultLogContainer(pod); got != "app" {
		t.Errorf("initialized: %q", got)
	}
	pod["metadata"].(map[string]any)["annotations"] = map[string]any{"kubectl.kubernetes.io/default-container": "proxy"}
	if got := defaultLogContainer(pod); got != "proxy" {
		t.Errorf("annotated: %q", got)
	}
	st := pod["status"].(map[string]any)
	st["phase"], st["conditions"] = "Pending", nil
	st["initContainerStatuses"] = []any{map[string]any{"name": "setup", "state": map[string]any{"running": map[string]any{}}}}
	if got := defaultLogContainer(pod); got != "setup" {
		t.Errorf("initializing: %q", got)
	}
	if got := runningContainers(pod); !slices.Equal(got, []string{"app", "proxy"}) {
		t.Errorf("running %q", got)
	}
}

func TestHasNvidiaGPU(t *testing.T) {
	label := func(k, v string) map[string]any {
		return map[string]any{"metadata": map[string]any{"labels": map[string]any{k: v}}}
	}
	capacity := func(k, v string) map[string]any {
		return map[string]any{"status": map[string]any{"capacity": map[string]any{k: v}}}
	}
	for _, c := range []struct {
		node map[string]any
		want bool
	}{
		{capacity("nvidia.com/gpu", "2"), true}, {capacity("nvidia.com/gpu", "0"), false}, {capacity("nvidia.com/mig-1g.5gb", "1"), true},
		{capacity("amd.com/gpu", "1"), false}, {label("nvidia.com/gpu.present", "true"), true}, {label("nvidia.com/gpu.count", "0"), false},
		{label("nvidia.com/gpu.count", "10"), true}, {label("cloud.google.com/gke-accelerator", "nvidia-l4"), true}, {map[string]any{}, false},
	} {
		if got := hasNvidiaGPU(c.node); got != c.want {
			t.Errorf("%v: %v", c.node, got)
		}
	}
}

func TestPasteModeIsSeenAcrossFrames(t *testing.T) {
	e := &ExecConn{}
	e.watchPasteMode("hello \x1b[?20")
	e.watchPasteMode("04h$ ")
	if !e.bracketed.Load() {
		t.Error("a split sequence was missed")
	}
	e.watchPasteMode("\x1b[?2004l\r\n")
	if e.bracketed.Load() {
		t.Error("still bracketed after the shell turned it off")
	}
}
