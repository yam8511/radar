package nativeui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// Pages are the views of the whole cluster, beside the lists of one kind.
const (
	pageHome     = "page:home"
	pageTopology = "page:topology"
	pageTimeline = "page:timeline"
	pageHelm     = "page:helm"
	pageAudit    = "page:audit"
	pageUpgrade  = "page:upgrade"
)

type pageItem struct {
	ID, Label string
	Icon      func() *ui.SVG
}

var pageItems = []pageItem{
	{pageHome, "Home", lucide.LayoutDashboard},
	{pageIssues, "Issues", lucide.TriangleAlert},
	{pageApplications, "Applications", lucide.Boxes},
	{pageTraffic, "Live Traffic", lucide.Activity},
	{pageCost, "Cost", lucide.Coins},
	{pageTopology, "Topology", lucide.Network},
	{pageTimeline, "Timeline", lucide.ChartGantt},
	{pageHelm, "Helm", lucide.Ship},
	{pageAudit, "Audit", lucide.ShieldCheck},
	{pageUpgrade, "Upgrade impact", lucide.CircleArrowUp},
	{pageVulns, "Vulnerabilities", lucide.ShieldAlert},
	{pageCapacity, "Capacity", lucide.Gauge},
	{pageGPUs, "GPUs", lucide.Cpu},
	{pageCNPG, "Databases", lucide.Database},
	{pageVelero, "Backup & restore", lucide.ArchiveRestore},
	{pageKagent, "kagent", lucide.Bot},
	{pageSandbox, "Agent Sandbox", lucide.Boxes},
	{pageSubstrate, "Agent Substrate", lucide.Bot},
	{pageGitea, "Gitea Actions", lucide.Workflow},
	{pageAI, "AI investigations", lucide.Sparkles},
}

func isPage(id string) bool { return strings.HasPrefix(id, "page:") }

func (a *App) showPage(id string) {
	if a.page == id {
		return
	}
	a.page = id
	a.closeDetail()
	a.loadPage()
}

// loadPage reads what the open page shows. Each page keeps its own state, so
// returning to one shows what it had while it reloads.
func (a *App) loadPage() {
	switch a.page {
	case pageHome:
		a.loadHome()
	case pageIssues:
		a.loadIssues()
	case pageApplications:
		a.loadApplications()
	case pageTraffic:
		a.loadTraffic()
	case pageCost:
		if a.costTab == 1 {
			a.loadRightsizing()
		} else {
			a.loadCost()
		}
	case pageTopology:
		a.loadTopology()
	case pageTimeline:
		a.loadTimeline()
	case pageHelm:
		a.loadHelm()
	case pageAudit:
		a.loadAudit()
	case pageUpgrade:
		a.loadUpgrade(false)
	case pageVulns:
		a.loadVulns()
	case pageCapacity:
		a.loadCapacity()
	case pageGPUs:
		a.loadGPUs()
	case pageCompare:
		a.loadResourceCompare()
	case pageCNPG:
		a.loadCNPG()
	case pageVelero:
		a.loadVelero()
	case pageKagent:
		a.loadKagent()
	case pageSandbox:
		a.loadSandbox()
	case pageSubstrate:
		a.loadSubstrate()
	case pageGitea:
		a.loadGitea()
	case pageAI:
		a.loadAI()
	}
}

// pageChanged reloads the open page after a change in the cluster, at most
// once every few seconds: a rollout sends dozens of changes, and each page
// reads a summary of everything, not the one object that changed.
func (a *App) pageChanged() {
	// A scan changes hourly and its table can run to megabytes, so that page
	// reads on its own clock.
	if a.page == "" || a.page == pageVulns || a.pageReloadPending {
		return
	}
	a.pageReloadPending = true
	page := a.page
	time.AfterFunc(pageReloadDelay, func() {
		a.post(func() {
			a.pageReloadPending = false
			if a.page == page {
				a.loadPage()
			}
		})
	})
}

var pageReloadDelay = 3 * time.Second

// openRef opens an object named by kind, group, namespace and name, as the
// pages name them.
func (a *App) openRef(kind, group, namespace, name string) {
	item, ok := a.catalog.ForRef(kind, group)
	if !ok {
		a.toast = "Radar cannot open " + kind + " objects here yet"
		return
	}
	a.openDetail(item, namespace, name)
}

// homeView is the Home page: the cluster at a glance.
type homeView struct {
	scroll  ui.ScrollState
	data    Dashboard
	err     error
	loaded  bool
	loading bool
	gen     int
	at      time.Time
}

func (a *App) loadHome() {
	h := a.home
	h.gen++
	gen, nss := h.gen, a.selectedNamespaces()
	h.loading = true
	go func() {
		d, err := a.client.Dashboard(context.Background(), nss)
		a.post(func() {
			if gen != h.gen {
				return
			}
			h.loading, h.loaded = false, true
			if err != nil {
				h.err = err
				return
			}
			h.data, h.err, h.at = d, nil, time.Now()
		})
	}()
}
