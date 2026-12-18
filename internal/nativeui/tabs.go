package nativeui

import (
	"context"

	"slices"
	"strconv"
)

// Detail tabs, by the order they show in.
const (
	tabOverview = "overview"
	tabRelated  = "related"
	tabEvents   = "events"
	tabLogs     = "logs"
	tabPorts    = "ports"
	tabYAML     = "yaml"
)

// tabsFor lists the tabs an object of this kind has.
func tabsFor(item KindItem) []string {
	kind := item.Kind
	tabs := []string{tabOverview, tabRelated, tabEvents}
	if isCNPG(item) || isVeleroDetail(item) || isSandboxObject(item) || isSubPool(item) || isKagentObject(item) {
		tabs = slices.Insert(tabs, 1, tabSpec)
	}
	if hasLogs(kind) || runsParent(item) {
		tabs = append(tabs, tabLogs)
	}
	if kind == "Pod" || kind == "Service" {
		tabs = append(tabs, tabPorts)
	}
	if hasAccess(item) {
		tabs = append(tabs, tabAccess)
	}
	return append(tabs, tabYAML)
}

func (a *App) setTab(tab string) {
	d := a.detail
	if d == nil || d.tab == tab || !slices.Contains(a.objectTabs(d), tab) {
		return
	}
	d.tab = tab
	a.enterTab()
}

// enterTab starts what the open tab shows, the first time it shows.
func (a *App) enterTab() {
	d := a.detail
	a.enterBatch(d)
	a.enterVeleroTab(d)
	switch d.tab {
	case tabEvents:
		if !d.eventsLoaded {
			a.loadEvents()
		}
	case tabLogs:
		if d.logs == nil && !runsParent(d.item) && !isCNPGCluster(d.item) {
			d.logs = newLogView(d.item.Kind, d.namespace, d.name)
			a.startLogs(d.logs)
		}
	case tabAppDeploys:
		a.enterAppDeploys()
	case tabPorts:
		a.loadPorts()
	case tabAccess:
		if d.access == nil {
			a.loadAccess()
		}
	case tabTopology:
		if d.graph == nil {
			a.loadDetailGraph()
		}
	case tabHistory:
		if d.history == nil {
			a.loadHistory(false)
		}
	case tabOverview:
		if d.full && summaryKind(d.item) && d.history == nil {
			a.loadHistory(false)
		}
	}
}

// refreshTab reads the open tab's own data again once the object changed.
func (a *App) refreshTab() {
	d := a.detail
	if runsKind(d.item) && a.batchShown(d) {
		a.loadBatch(d)
	}
	if d.graph != nil && d.tab == tabTopology {
		a.loadDetailGraph()
	}
	if d.history != nil && (d.tab == tabHistory || d.tab == tabOverview) {
		a.loadHistory(false)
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
		d.logs.close()
	}
	d.cnpg.release()
	if d.batch != nil && d.batch.logs != nil {
		d.batch.logs.close()
	}
	if d.batch != nil && d.batch.agg != nil {
		d.batch.agg.close()
	}
}

// portsView is the Ports tab: the ports the object declares.
type portsView struct {
	ports  []AvailablePort
	err    error
	loaded bool
	busy   map[int]bool
	// network starts forwards that other machines can reach.
	network bool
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
	req := PortForwardRequest{Namespace: d.namespace, PodName: d.name, PodPort: port, ListenAddress: cond(pv.network, listenNetwork, listenLocal)}
	if d.item.Kind == "Service" {
		req.PodName, req.ServiceName = "", d.name
	}
	go func() {
		_, err := a.client.StartPortForward(context.Background(), req)
		a.post(func() {
			delete(pv.busy, port)
			if err != nil {
				a.toast = "Could not forward port " + strconv.Itoa(port) + ": " + err.Error()
				return
			}
			a.refreshForwards()
		})
	}()
}
