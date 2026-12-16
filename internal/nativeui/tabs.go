package nativeui

import (
	"context"
	"log"
	"slices"
	"strconv"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// Detail tabs, by the order they show in.
const (
	tabOverview = "overview"
	tabRelated  = "related"
	tabEvents   = "events"
	tabLogs     = "logs"
	tabTerminal = "terminal"
	tabPorts    = "ports"
	tabYAML     = "yaml"
)

// tabsFor lists the tabs an object of this kind has.
func tabsFor(item KindItem) []string {
	kind := item.Kind
	tabs := []string{tabOverview, tabRelated, tabEvents}
	if hasLogs(kind) {
		tabs = append(tabs, tabLogs)
	}
	if kind == "Pod" {
		tabs = append(tabs, tabTerminal)
	}
	if kind == "Pod" || kind == "Service" {
		tabs = append(tabs, tabPorts)
	}
	if hasAccess(item) {
		tabs = append(tabs, tabAccess)
	}
	return append(tabs, tabYAML)
}

// tabs are the tabs an object in namespace shows: tabsFor, less what Radar
// does not allow there.
func (a *App) tabs(item KindItem, namespace string) []string {
	tabs := tabsFor(item)
	if !a.execAllowed(namespace) {
		tabs = slices.DeleteFunc(tabs, func(t string) bool { return t == tabTerminal })
	}
	return tabs
}

func (a *App) setTab(tab string) {
	d := a.detail
	if d == nil || d.tab == tab || !slices.Contains(a.tabs(d.item, d.namespace), tab) {
		return
	}
	d.tab = tab
	a.enterTab()
}

// enterTab starts what the open tab shows, the first time it shows.
func (a *App) enterTab() {
	d := a.detail
	switch d.tab {
	case tabEvents:
		if !d.eventsLoaded {
			a.loadEvents()
		}
	case tabLogs:
		if d.logs == nil {
			d.logs = newLogView()
			a.startLogs()
		}
	case tabTerminal:
		if d.shell == nil {
			a.openShell("")
		}
	case tabPorts:
		a.loadPorts()
	case tabAccess:
		if d.access == nil {
			a.loadAccess()
		}
	}
}

// releaseDetail ends what an object's tabs hold open. Port forwards are not
// among them: they belong to the server and outlive the pane.
func (d *detailState) release() {
	if d == nil {
		return
	}
	if d.metrics != nil {
		d.metrics.stopped = true
	}
	if d.logs != nil {
		d.logs.stop()
	}
	if d.shell != nil {
		d.shell.close()
	}
}

// shellSession is a terminal in a container.
type shellSession struct {
	container  string
	term       *terminal.Terminal
	conn       *ExecConn
	err        error
	connecting bool
	gen        int
	input      ui.Handle
}

func (s *shellSession) close() {
	if s.term != nil {
		_ = s.term.Close()
	} else if s.conn != nil {
		_ = s.conn.Close()
	}
}

// openShell starts a shell in the open pod's container ("" = the one the
// server picks, as kubectl does: the default-container annotation first).
func (a *App) openShell(container string) {
	d := a.detail
	if d == nil || d.item.Kind != "Pod" {
		return
	}
	gen := 1
	if d.shell != nil {
		gen = d.shell.gen + 1
		d.shell.close()
	}
	s := &shellSession{container: container, connecting: true, gen: gen}
	d.shell = s
	uid := str(d.read.Resource, "metadata", "uid")
	go func() {
		conn, err := a.client.DialExec(context.Background(), d.namespace, d.name, container, uid)
		var term *terminal.Terminal
		if err == nil {
			term, err = a.newTerminal(conn)
			if err != nil {
				_ = conn.Close()
				log.Printf("[nativeui] Failed to start the terminal view: %v", err)
			}
		}
		a.post(func() {
			if a.detail != d || d.shell != s {
				if term != nil {
					_ = term.Close()
				} else if conn != nil {
					_ = conn.Close()
				}
				return
			}
			s.connecting = false
			s.conn, s.term, s.err = conn, term, err
		})
	}()
}

func defaultNewTerminal(conn *ExecConn) (*terminal.Terminal, error) {
	return terminal.New(terminal.Options{Conn: conn, Scrollback: 2 << 20})
}

// portsView is the Ports tab: the ports the object declares.
type portsView struct {
	ports  []AvailablePort
	err    error
	loaded bool
	busy   map[int]bool
}

func (a *App) loadPorts() {
	d := a.detail
	if d == nil {
		return
	}
	if d.ports == nil {
		d.ports = &portsView{busy: map[int]bool{}}
	}
	pv := d.ports
	typ := "pod"
	if d.item.Kind == "Service" {
		typ = "service"
	}
	a.refreshForwards()
	go func() {
		ports, err := a.client.AvailablePorts(context.Background(), typ, d.namespace, d.name)
		a.post(func() {
			if a.detail != d || d.ports != pv {
				return
			}
			pv.loaded, pv.ports, pv.err = true, ports, err
		})
	}()
}

func (a *App) refreshForwards() {
	go func() {
		fwds, err := a.client.PortForwards(context.Background())
		if err != nil && !IsUnavailable(err) {
			log.Printf("[nativeui] Failed to list port forwards: %v", err)
		}
		a.post(func() {
			if err == nil {
				a.forwards = fwds
			}
		})
	}()
}

// forwardFor is the running forward of this object's port, if any.
func (a *App) forwardFor(d *detailState, port int) (PortForward, bool) {
	for _, f := range a.forwards {
		if f.Namespace != d.namespace || f.Status == "stopped" {
			continue
		}
		if d.item.Kind == "Service" && f.ServiceName == d.name && (f.ServicePort == port || f.ServicePort == 0 && f.PodPort == port) {
			return f, true
		}
		if d.item.Kind == "Pod" && f.ServiceName == "" && f.PodName == d.name && f.PodPort == port {
			return f, true
		}
	}
	return PortForward{}, false
}

func (a *App) startForward(port int) {
	d := a.detail
	if d == nil || d.ports == nil || d.ports.busy[port] {
		return
	}
	pv := d.ports
	pv.busy[port] = true
	pod, svc := d.name, ""
	if d.item.Kind == "Service" {
		pod, svc = "", d.name
	}
	go func() {
		fwd, err := a.client.StartPortForward(context.Background(), d.namespace, pod, svc, port)
		a.post(func() {
			delete(pv.busy, port)
			if err != nil {
				a.toast = "Could not forward port " + strconv.Itoa(port) + ": " + err.Error()
				return
			}
			a.notice = "Forwarding " + fwd.URL()
			a.refreshForwards()
		})
	}()
}

func (a *App) stopForward(id string) {
	go func() {
		err := a.client.StopPortForward(context.Background(), id)
		a.post(func() {
			if err != nil {
				a.toast = "Could not stop the port forward: " + err.Error()
			}
			a.refreshForwards()
		})
	}()
}
