package nativeui

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const (
	dockDefaultHeight   = 400
	dockCollapsedHeight = 36
	dockMinHeight       = 200
	dockMaxRatio        = 0.7
	dockFlowsHeight     = 300
)

type dockKind string

const (
	dockTerminal     dockKind = "terminal"
	dockLogs         dockKind = "logs"
	dockWorkloadLogs dockKind = "workload-logs"
	dockNode         dockKind = "node-terminal"
	dockLocal        dockKind = "local-terminal"
	dockFlows        dockKind = "traffic-flows"
)

const (
	terminalEndedNotice = "This terminal ended because the cluster connection it ran on closed (a cluster switch, a retry or a sign-in refresh)."
	logsEndedNotice     = "These logs ended because the cluster connection they came from closed. Open the object again for its current logs."
)

// dockTab is one tab of the dock, with what it keeps open.
type dockTab struct {
	id             int
	kind           dockKind
	title, tooltip string
	// connection is the cluster connection the tab was opened on.
	connection string

	namespace, pod, uid, container string
	// containers are those that can take a shell.
	containers []string

	node      string
	nvidia    bool // the node has NVIDIA GPUs
	hintsOpen bool
	debugPod  *NodeDebugPod
	creating  bool
	debugErr  error
	debugGen  int

	// wanted is the context a local shell was asked for, context the one the
	// server reports.
	wanted, context     string
	reported, confirmed bool

	logs *logView

	// program runs in place of the container's shell, as psql does.
	program string
	// command is typed into the shell once, when it first connects.
	command string

	shell *shellSession
	// ended is set once the tab's connection closed.
	ended bool
}

func (t *dockTab) isShell() bool {
	return t.kind == dockTerminal || t.kind == dockNode || t.kind == dockLocal
}

// shellSession is one run of a shell in a tab.
type shellSession struct {
	term       *terminal.Terminal
	conn       *ExecConn
	connecting bool
	err        string
	errType    string
	executable string
	closed     bool // the far side ended it
	gen        int
	input      ui.Handle

	searching   bool
	query       string
	searchInput ui.Handle
	focusSearch bool
	focusInput  bool
}

func (s *shellSession) close() {
	if s == nil {
		return
	}
	if s.term != nil {
		_ = s.term.Close()
	} else if s.conn != nil {
		_ = s.conn.Close()
	}
}

func (s *shellSession) openSearch() { s.searching, s.focusSearch = true, true }

func (s *shellSession) closeSearch() {
	s.searching, s.query, s.focusInput = false, "", true
	if s.term != nil {
		s.term.EndSearch()
	}
}

// dock is the panel under the page: terminals, logs and traffic flows that
// stay open while the page above changes.
type dock struct {
	tabs                []*dockTab
	active              int // a tab's id
	nextID, nextGen     int
	expanded, maximized bool
	height              float32
	resizing            bool
	dragTo              float32 // where the pointer dragging the edge asks for

	copyOnSelect bool
	optionsOpen  bool
	paste        *pendingPaste
	pasteQuiet   bool // "Don't ask again this session"
	logsMenuOpen bool
	// cleanups are the node debug pods being deleted.
	cleanups sync.WaitGroup
}

type pendingPaste struct {
	shell *shellSession
	text  string
	lines int
	quiet bool
}

func (d *dock) tab(id int) *dockTab {
	for _, t := range d.tabs {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (d *dock) flows() *dockTab {
	for _, t := range d.tabs {
		if t.kind == dockFlows {
			return t
		}
	}
	return nil
}

// shellFocused is whether a terminal has the keyboard.
func (d *dock) shellFocused(c *ui.Context) bool {
	t := d.tab(d.active)
	return d.expanded && t != nil && t.shell != nil && t.shell.input.Focused(c)
}

func (t *dockTab) same(o *dockTab) bool {
	if t.kind != o.kind {
		return false
	}
	switch t.kind {
	case dockFlows:
		return true
	case dockLocal:
		return false
	case dockNode:
		return t.node == o.node && t.connection == o.connection
	case dockWorkloadLogs:
		return t.connection == o.connection && t.logs.kind == o.logs.kind && t.namespace == o.namespace && t.pod == o.pod
	}
	return t.connection == o.connection && t.namespace == o.namespace && t.pod == o.pod && t.uid == o.uid && t.container == o.container && t.program == o.program
}

// openDockTab shows the tab for a target: the one already open for it, or t.
func (a *App) openDockTab(t *dockTab) (tab *dockTab, opened bool) {
	d := &a.dock
	t.connection = a.client.ConnectionID()
	for _, o := range d.tabs {
		if o.same(t) {
			d.active, d.expanded = o.id, true
			return o, false
		}
	}
	d.nextID++
	t.id = d.nextID
	d.tabs = append(d.tabs, t)
	d.active, d.expanded = t.id, true
	return t, true
}

func (a *App) closeDockTab(id int) {
	d := &a.dock
	i := slices.IndexFunc(d.tabs, func(t *dockTab) bool { return t.id == id })
	if i < 0 {
		return
	}
	a.releaseDockTab(d.tabs[i])
	d.tabs = slices.Delete(d.tabs, i, i+1)
	switch {
	case len(d.tabs) == 0:
		d.active, d.expanded, d.maximized = 0, false, false
	case d.active == id:
		d.active = d.tabs[len(d.tabs)-1].id
	}
}

func (a *App) closeAllDockTabs() {
	for _, t := range a.dock.tabs {
		a.releaseDockTab(t)
	}
	a.dock.tabs = nil
	a.dock.active, a.dock.expanded, a.dock.maximized = 0, false, false
}

func (a *App) releaseDockTab(t *dockTab) {
	if p := a.dock.paste; p != nil && p.shell == t.shell {
		a.dock.paste = nil
	}
	if t.kind == dockFlows && a.traffic != nil {
		a.traffic.flowQuery = ""
	}
	t.shell.close()
	t.shell = nil
	if t.logs != nil {
		t.logs.close()
	}
	t.debugGen++
	a.deleteDebugPod(t)
}

func (a *App) toggleDock() {
	if len(a.dock.tabs) > 0 {
		a.dock.expanded, a.dock.maximized = !a.dock.expanded, false
	}
}

func (a *App) openPodTerminal(pod map[string]any, container string) {
	ns, name := str(pod, "metadata", "namespace"), str(pod, "metadata", "name")
	if container == "" {
		container = defaultContainer(pod)
	}
	t, opened := a.openDockTab(&dockTab{
		kind: dockTerminal, title: name + "/" + container, namespace: ns, pod: name,
		uid: str(pod, "metadata", "uid"), container: container, containers: runningContainers(pod),
	})
	if opened {
		a.startShell(t)
	} else {
		t.containers = runningContainers(pod)
	}
}

// setShellContainer moves a terminal to another container of its pod, or to
// the tab that container already has.
func (a *App) setShellContainer(t *dockTab, container string) {
	if t.container == container || t.ended {
		return
	}
	want := *t
	want.container = container
	for _, o := range a.dock.tabs {
		if o != t && o.same(&want) {
			a.dock.active = o.id
			return
		}
	}
	t.container, t.title = container, t.pod+"/"+container
	a.startShell(t)
}

func (a *App) openPodLogs(pod map[string]any, container string) {
	ns, name := str(pod, "metadata", "namespace"), str(pod, "metadata", "name")
	if container == "" {
		container = defaultLogContainer(pod)
	}
	title := name
	if container != "" {
		title += "/" + container
	}
	lv := newLogView("Pod", ns, name)
	lv.container = container
	lv.setPod(pod)
	if t, opened := a.openDockTab(&dockTab{
		kind: dockLogs, title: title, namespace: ns, pod: name, uid: str(pod, "metadata", "uid"), container: container, logs: lv,
	}); opened {
		a.startLogs(t.logs)
	}
}

func (a *App) openWorkloadLogs(kind, namespace, name string) {
	if t, opened := a.openDockTab(&dockTab{
		kind: dockWorkloadLogs, title: name + " logs", namespace: namespace, pod: name, logs: newLogView(kind, namespace, name),
	}); opened {
		a.startLogs(t.logs)
	}
}

func (a *App) openNodeShell(node map[string]any) {
	name := str(node, "metadata", "name")
	if t, opened := a.openDockTab(&dockTab{kind: dockNode, title: "node: " + name, node: name, nvidia: hasNvidiaGPU(node)}); opened {
		a.createDebugPod(t)
	}
}

func (a *App) openLocalTerminal() {
	t, _ := a.openDockTab(&dockTab{kind: dockLocal, title: "Terminal", wanted: a.context})
	a.startShell(t)
}

// runLocalCommand opens a terminal of its own and runs command in it.
func (a *App) runLocalCommand(title, command string) {
	t, opened := a.openDockTab(&dockTab{kind: dockLocal, title: title, wanted: a.context, command: command})
	if opened {
		a.startShell(t)
	}
}

// shellSettles is how long a shell gets to draw its prompt before a command
// is typed into it.
const shellSettles = 300 * time.Millisecond

func (a *App) typeCommand(t *dockTab, s *shellSession) {
	if t.command == "" {
		return
	}
	command := t.command
	t.command = ""
	time.AfterFunc(shellSettles, func() {
		if _, err := s.conn.Write([]byte(command + "\r")); err != nil {
			log.Printf("[nativeui] Failed to run a command in the terminal: %v", err)
		}
	})
}

func (a *App) openTrafficFlows() {
	if _, opened := a.openDockTab(&dockTab{kind: dockFlows, title: "Traffic Flows"}); opened {
		a.dock.height = dockFlowsHeight
	}
}

func (a *App) createDebugPod(t *dockTab) {
	a.deleteDebugPod(t)
	t.shell.close()
	t.shell = nil
	t.debugGen++
	gen := t.debugGen
	t.creating, t.debugErr = true, nil
	client := a.client.on(t.connection)
	go func() {
		pod, err := client.CreateNodeDebugPod(context.Background(), t.node)
		a.post(func() {
			if t.debugGen != gen || t.ended {
				// Closed while the pod was being made: nobody else knows of it.
				if err == nil {
					a.deletePod(client, t.node, pod)
				}
				return
			}
			t.creating, t.debugErr = false, err
			if err != nil {
				return
			}
			t.debugPod = &pod
			t.namespace, t.pod, t.container = pod.Namespace, pod.PodName, pod.ContainerName
			a.startShell(t)
		})
	}()
}

func (a *App) deleteDebugPod(t *dockTab) {
	if t.debugPod == nil {
		return
	}
	pod := *t.debugPod
	t.debugPod = nil
	a.deletePod(a.client.on(t.connection), t.node, pod)
}

func (a *App) deletePod(client *Client, node string, pod NodeDebugPod) {
	a.dock.cleanups.Add(1)
	go func() {
		defer a.dock.cleanups.Done()
		if err := client.DeleteNodeDebugPod(context.Background(), node, pod); err != nil {
			log.Printf("[nativeui] Failed to delete node debug pod %s/%s: %v", pod.Namespace, pod.PodName, err)
		}
	}()
}

// Shutdown closes the dock and waits a moment for its node debug pods to be
// deleted: each is privileged, and would otherwise run for an hour.
func (a *App) Shutdown(wait time.Duration) {
	a.closeAllDockTabs()
	done := make(chan struct{})
	go func() { a.dock.cleanups.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(wait):
		log.Printf("[nativeui] Gave up waiting for node debug pods to be deleted")
	}
}

// startShell (re)connects a tab's shell with a fresh screen.
func (a *App) startShell(t *dockTab) {
	if t.ended {
		return
	}
	if p := a.dock.paste; p != nil && p.shell == t.shell {
		a.dock.paste = nil
	}
	t.shell.close()
	a.dock.nextGen++
	s := &shellSession{connecting: true, gen: a.dock.nextGen}
	t.shell = s
	t.reported, t.context, t.confirmed = false, "", false
	client := a.client.on(t.connection)
	kind, ns, pod, container, uid, wanted, program := t.kind, t.namespace, t.pod, t.container, t.uid, t.wanted, t.program
	copyMode := copyOnSelectMode(a.dock.copyOnSelect)
	go func() {
		var conn *ExecConn
		var err error
		if kind == dockLocal {
			conn, err = client.DialLocal(context.Background(), wanted)
		} else {
			conn, err = client.DialProgram(context.Background(), ns, pod, container, uid, program)
		}
		var term *terminal.Terminal
		if err == nil {
			conn.notify = func(m terminalMessage) { a.post(func() { a.shellMessage(t, s, m) }) }
			term, err = a.newTerminal(terminal.Options{
				Conn: conn, Scrollback: 2 << 20, Theme: dockTerminalTheme, DarkTheme: dockTerminalTheme,
				Font: terminal.Font{Family: "JetBrains Mono, Menlo, Consolas, monospace", Size: 13, LineHeight: 1.2},
				// The connection writes the web UI's own lines as it ends.
				NoExitMessage: true, CopyOnSelect: copyMode,
				OnKey: func(mods ui.Modifiers, key ui.Key) bool {
					if key == ui.KeyF && (mods == ui.Ctrl|ui.Shift || mods == ui.Cmd && ui.Cmd != ui.Ctrl) {
						s.openSearch()
						return true
					}
					return false
				},
				OnPaste: func(d transfer.Data) bool { return a.askPaste(s, d) },
			})
			if err != nil {
				_ = conn.Close()
				log.Printf("[nativeui] Failed to start the terminal view: %v", err)
			}
		}
		a.post(func() {
			if t.shell != s {
				if term != nil {
					_ = term.Close()
				} else if conn != nil {
					_ = conn.Close()
				}
				return
			}
			s.connecting, s.conn, s.term = false, conn, term
			if err != nil {
				s.err, s.closed = err.Error(), true
				return
			}
			a.typeCommand(t, s)
			go func() {
				<-term.Done()
				a.post(func() { s.closed = true })
			}()
		})
	}()
}

func copyOnSelectMode(on bool) terminal.CopyOnSelect {
	return cond(on, terminal.CopyOnSelectClipboard, terminal.CopyOnSelectNone)
}

// SetCopyOnSelect restores the saved choice.
func (a *App) SetCopyOnSelect(on bool) { a.dock.copyOnSelect = on }

func (a *App) setCopyOnSelect(on bool) {
	a.dock.copyOnSelect = on
	for _, t := range a.dock.tabs {
		if t.shell != nil && t.shell.term != nil {
			t.shell.term.SetCopyOnSelect(copyOnSelectMode(on))
		}
	}
	if a.SaveCopyOnSelect == nil {
		return
	}
	if err := a.SaveCopyOnSelect(on); err != nil {
		a.toast = "Could not save the terminal option: " + err.Error()
	}
}

// shellMessage takes what the server says about a session beside its output.
func (a *App) shellMessage(t *dockTab, s *shellSession, m terminalMessage) {
	if t.shell != s {
		return
	}
	switch m.Type {
	case "error":
		s.err, s.errType, s.executable, s.closed = orDefault(m.Data, "The terminal ended."), m.ErrorType, m.Executable, true
	case "session":
		if t.kind != dockLocal {
			return
		}
		t.reported, t.context, t.confirmed = true, m.Context, m.KubeconfigIsolated
		if t.confirmed {
			t.title, t.tooltip = "Terminal · "+parseContextName(m.Context).cluster, m.Context
		} else {
			t.title, t.tooltip = "Terminal · context not confirmed", ""
		}
	}
}

// askPaste holds back a paste of several lines to a shell that would run each
// as it lands.
func (a *App) askPaste(s *shellSession, d transfer.Data) bool {
	raw, err := d.Read(transfer.Text)
	if err != nil || a.dock.pasteQuiet || s.conn == nil || s.conn.bracketed.Load() {
		return false
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n")
	lines := strings.Count(strings.TrimSpace(text), "\n") + 1
	if lines < 2 {
		return false
	}
	a.dock.paste = &pendingPaste{shell: s, text: string(raw), lines: lines}
	return true
}

func (a *App) answerPaste(ok bool) {
	p := a.dock.paste
	a.dock.paste = nil
	if p == nil {
		return
	}
	p.shell.focusInput = true
	if !ok {
		return
	}
	// Only going ahead turns the question off: a cancel must not.
	a.dock.pasteQuiet = a.dock.pasteQuiet || p.quiet
	if p.shell.term != nil {
		p.shell.term.Paste(p.text)
	}
}

// retireDockTabs ends what ran on a connection that is no longer the one
// serving: a shell must not keep typing into the cluster before.
func (a *App) retireDockTabs() {
	now := a.client.ConnectionID()
	if now == "" {
		return
	}
	for _, t := range a.dock.tabs {
		if t.connection == "" {
			t.connection = now
		}
		if t.ended || t.connection == now || t.kind == dockLocal || t.kind == dockFlows {
			continue
		}
		t.ended = true
		if t.logs != nil {
			t.logs.stop()
			t.logs.gone = logsEndedNotice
		}
		if t.shell != nil && t.shell.conn != nil {
			_ = t.shell.conn.Close()
		}
		a.deleteDebugPod(t)
	}
}

// localShellAllowed is whether a local shell can (re)connect: the server
// refuses one for a context Radar no longer shows.
func (a *App) localShellAllowed(t *dockTab) bool { return t.wanted == a.context }

func podRunning(pod map[string]any) bool { return str(pod, "status", "phase") == "Running" }

func defaultContainer(pod map[string]any) string {
	regular := containerNames(pod, "containers")
	annotations, _ := dig(pod, "metadata", "annotations").(map[string]any)
	if want, _ := annotations["kubectl.kubernetes.io/default-container"].(string); slices.Contains(regular, want) {
		return want
	}
	if len(regular) == 0 {
		return ""
	}
	return regular[0]
}

// sidecars are the init containers that keep running beside the others.
func sidecars(pod map[string]any) []string {
	var out []string
	for _, c := range list(pod, "spec", "initContainers") {
		if str(c, "restartPolicy") == "Always" {
			out = append(out, str(c, "name"))
		}
	}
	return out
}

func runningContainers(pod map[string]any) []string {
	running := map[string]bool{}
	for _, key := range []string{"containerStatuses", "initContainerStatuses"} {
		for _, st := range list(pod, "status", key) {
			running[str(st, "name")] = dig(st, "state", "running") != nil
		}
	}
	return slices.DeleteFunc(append(containerNames(pod, "containers"), sidecars(pod)...), func(n string) bool { return !running[n] })
}

// defaultLogContainer is the container to open logs on: while a pod is stuck
// initializing its regular containers have none, so the init container it
// waits for.
func defaultLogContainer(pod map[string]any) string {
	phase := str(pod, "status", "phase")
	initializing := phase != "Succeeded" && phase != "Failed"
	for _, cond := range list(pod, "status", "conditions") {
		if str(cond, "type") == "Initialized" && str(cond, "status") == "True" {
			initializing = false
		}
	}
	side := sidecars(pod)
	for _, st := range list(pod, "status", "initContainerStatuses") {
		name := str(st, "name")
		if slices.Contains(side, name) {
			started, known := dig(st, "started").(bool)
			if !known {
				started = dig(st, "state", "running") != nil
			}
			if initializing && !started {
				return name
			}
			continue
		}
		if code, ended := num(st, "state", "terminated", "exitCode"); !ended || code != 0 {
			return name
		}
	}
	return defaultContainer(pod)
}

func hasNvidiaGPU(node map[string]any) bool {
	for _, key := range []string{"capacity", "allocatable"} {
		res, _ := dig(node, "status", key).(map[string]any)
		for k, v := range res {
			gpu := k == "nvidia.com/gpu" || k == "nvidia.com/gpu.shared" || k == "nvidia.com/vgpu" || strings.HasPrefix(k, "nvidia.com/mig-")
			if n := fmt.Sprint(v); gpu && n != "0" && n != "" {
				return true
			}
		}
	}
	labels, _ := dig(node, "metadata", "labels").(map[string]any)
	label := func(k string) string { v, _ := labels[k].(string); return strings.TrimSpace(v) }
	count := strings.TrimLeft(label("nvidia.com/gpu.count"), "+0")
	return strings.EqualFold(label("nvidia.com/gpu.present"), "true") || label("nvidia.com/gpu.product") != "" ||
		count != "" && strings.Trim(count, "0123456789") == "" ||
		strings.HasPrefix(strings.ToLower(label("cloud.google.com/gke-accelerator")), "nvidia-")
}
