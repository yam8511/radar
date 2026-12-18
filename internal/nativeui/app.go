// Package nativeui is Radar Desktop's native window, drawn by MyGo's ui
// package with lobe-mygo components. It reads the same REST routes as the web
// UI, through the server's handler in this process (Client).
package nativeui

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// App is the window's state. Everything here is read and written on the UI
// thread; background loads hand their results back through post.
type App struct {
	client  *Client
	post    func(func())
	version string

	// Navigation.
	catalog           Catalog
	item              KindItem
	sectionsOpen      map[string]*bool
	sidebarWidth      float32
	detailWidth       float32
	page              string // a page of the whole cluster, or "" for the list of item
	pageReloadPending bool
	overviewOpen      bool
	home              *homeView
	topo              *topoView
	tl                *timelineView
	helm              *helmView
	install           *installWizard
	images            remoteImages
	audit             *auditView
	upgrade           *upgradeView
	vulns             *vulnView
	velero            *veleroView
	veleroOps         vlOps
	cnpg              *cnpgView
	cnpgOps           cnpgOpsState
	cnpgRestore       cnpgRestoreState
	capacity          *capacityView
	kagent            *kagentView
	sandbox           *sandboxView
	substrate         *substrateView
	issues            *issuesView
	apps              *appsView
	traffic           *trafficView
	cost              *costView
	rs                *rightsizingView
	gpu               *gpusView
	gpuDiscovered     bool
	// The resource comparison, the list's compare mode and its picks, and
	// the picker that chooses the other side.
	rcmp      *compareView
	cmpMode   bool
	cmpPicks  []compareRef
	cmpPicker *comparePicker
	costTab   int

	// Cluster.
	conn       ConnectionStatus
	connErr    error
	caps       map[string]*capsEntry // by namespace; see capsFor
	contexts   []ContextInfo
	context    string
	namespaces []string // nil until read
	// namespacesErr is why the last read of them failed.
	namespacesErr error
	ns            namespacePick
	live          bool // the event stream is open
	sw            contextSwitcher
	retry         retrier
	// Reads of the connection are numbered as they start; connApplied is the
	// latest one whose answer was taken.
	connSeq, connApplied, pollGen int
	clusterGen                    int
	configManaged                 bool // by an operator: contexts are not the user's to switch

	// Resource list.
	list       ResourceList
	lst        resourceRows
	listErr    error
	loading    bool
	listGen    int
	query      string
	table      ui.ListState
	selected   int
	lastSelKey string
	sort       ui.SortOrder

	detail *detailState
	// trail is what the full page of one object showed before, oldest first.
	trail       []objectAt
	dlg         *actionDialog
	bulk        *bulkAction
	creating    *createDialog
	setImage    *imagesDialog
	stopping    *workflowStop
	submitting  *templateSubmit
	files       *filesDialog
	imageFS     *imageFSDialog
	debug       *debugDialog
	forwardMenu bool
	actionsOpen bool
	forwards    []PortForward
	diag        diagnosticsDialog
	about       aboutDialog
	whatsNew    whatsNewDialog
	nudge       nudges
	cloud       cloudDialog
	helpOpen    bool
	fwd         forwardsPanel
	fwdSeq      int

	shell shellState

	gitea *giteaState
	ai    *aiView
	// settings is the Settings dialog, nil until it is first opened.
	settings *settingsDialog
	rerun    *rerunState
	omni     omnibar
	// chordAt is when g was pressed, the first key of "g h" and the rest.
	chordAt time.Time

	// vulnCols are the Vulnerabilities tables' optional columns turned on.
	vulnCols []string

	toast  string
	notice string

	// Set by the program that shows the window; nil in tests.
	OpenURL func(url string) error
	// CheckForUpdates asks the updater for a new version, nil without one.
	CheckForUpdates func()
	// Platform is what the About dialog says this build runs on.
	Platform string
	SaveText func(name, text string) (string, error)

	// PickFile asks for a local file to upload. The path is empty when the
	// user closed the dialog.
	PickFile func() (path string, err error)
	// PinPort saves the port the server listens on, so the MCP address stays
	// the same across launches; PinnedPort is the one saved when it started.
	PinPort    func(port int) error
	PinnedPort int
	// SaveAIChoice keeps how investigations run for the next start.
	SaveAIChoice func(AIChoice) error
	// SaveRecents keeps the objects opened from the search box, by context.
	SaveRecents func(map[string][]RecentResource) error

	// SaveRailCollapsed keeps whether the left rail shows icons only.
	SaveRailCollapsed func(bool) error
	// SaveNudgeState keeps which notices were closed and what the poll knows.
	SaveNudgeState func(NudgeState) error
	// SavePinnedLanes keeps the Timeline's pinned rows for the next start.
	SavePinnedLanes func([]PinnedLane) error
	// SaveListPrefs keeps how the user arranged each kind's table, by kind.
	SaveListPrefs func(map[string]ListPrefs) error
	// OpenText asks for a file and reads it; name is empty when none was
	// chosen.
	OpenText func() (name, text string, err error)
	// SaveVulnColumns keeps which optional columns the Vulnerabilities tables
	// show for the next start.
	SaveVulnColumns func([]string) error
	// FetchURL reads a page of the internet: the star count, the pictures of
	// the chart catalog and of chart READMEs, and the Radar
	// Cloud dialog's current terms. Without it neither is asked for.
	FetchURL func(ctx context.Context, url string) ([]byte, error)
	// SelfUpdateReady is whether the updater has a newer version to install.
	SelfUpdateReady func() bool

	// SaveCopyOnSelect keeps the terminals' "Copy on select" for the next start.
	SaveCopyOnSelect func(bool) error

	nsMenu  namespaceMenu
	ctxMenu contextMenu

	dock dock
	// localShell is whether Radar opens shells on this machine.
	localShell bool
	// webServed is whether the server also serves the web UI, which a copied
	// link opens.
	webServed   bool
	powershell  bool // the local shell is Windows PowerShell
	mcpReadOnly bool // the MCP server offers only its read-only tools

	newTerminal func(terminal.Options) (*terminal.Terminal, error)
}

// detailState is the open object. It names its own kind, so a reference
// followed from Related opens even when the list shows another kind.
type detailState struct {
	item      KindItem
	namespace string
	name      string
	tab       string
	full      bool // it has the whole window, with the web UI's tabs

	read    ResourceRead
	err     error
	loaded  bool
	gen     int
	code    *editor.State
	related []RefGroup

	events       []EventRow
	eventsErr    error
	eventsLoaded bool
	eventsGen    int

	logs    *logView
	ports   *portsView
	metrics *metricsView
	edit    *editState
	access  *accessView
	source  *sourceView
	vulns   *vulnSection
	vulnsAt time.Time

	facts   *objectFacts
	prom    *promView
	reach   *reachView
	cost    *objectCost
	graph   *topoView
	history *objectHistory
	secret  *secretView
	// open are the nested values unfolded, and live what a kind loads itself.
	open map[string]bool
	live any
	// own is what an overview section that reads its own data keeps, by
	// section, beside the kind's live view.
	own map[string]any
	// batch is what the object ran, and kueue what admits it.
	batch   *batchView
	kueue   *kueueView
	rollout *rolloutControl
	cnpg    *cnpgObject
	velero  *vlObject
	// plain shows a Secret in the YAML tab with its values.
	plain bool
}

func (d *detailState) key() string {
	return d.item.ID() + "/" + d.namespace + "/" + d.name
}

// New builds the state. post must run fn on the UI thread and redraw.
func New(client *Client, version string, post func(func())) *App {
	a := &App{
		client:       client,
		post:         post,
		version:      version,
		catalog:      NewCatalog(nil),
		sectionsOpen: map[string]*bool{},
		sidebarWidth: 240,
		detailWidth:  560,
		selected:     -1,
		newTerminal:  terminal.New,
		dock:         dock{height: dockDefaultHeight},
		overviewOpen: true,
		ai:           newAIView(),
	}
	a.newPageViews()
	a.item, _ = a.catalog.ByID("pods")
	a.table.Selected = &a.selected
	a.table.Sort = &a.sort
	return a
}

// newPageViews starts every page over, as for another cluster. An answer
// still on its way lands in the view it was asked for, which nobody shows.
func (a *App) newPageViews() {
	a.home = &homeView{}
	a.topo = newTopoView()
	pins := []PinnedLane(nil)
	if a.tl != nil {
		pins = a.tl.pins
	}
	a.tl = newTimelineView()
	a.tl.pins = pins
	a.helm = newHelmView()
	// What it would install was chosen for the cluster just left.
	if a.install != nil {
		a.install.closed, a.install = true, nil
	}
	a.audit = newAuditView()
	a.upgrade = newUpgradeView()
	a.vulns.release()
	a.vulns = newVulnView()
	a.velero = newVeleroView()
	a.cnpg = newCNPGView()
	a.capacity = newCapacityView()
	a.kagent = newKagentView()
	a.sandbox = newSandboxView()
	a.substrate = newSubstrateView()
	a.issues = newIssuesView()
	a.apps = newAppsView()
	a.traffic = newTrafficView()
	a.cost = newCostView()
	a.rs = newRightsizingView()
	a.gpu = newGPUsView()
}

func (a *App) sectionOpen(s KindSection) *bool {
	if p, ok := a.sectionsOpen[s.Title]; ok {
		return p
	}
	open := !s.CRD
	a.sectionsOpen[s.Title] = &open
	return &open
}

// Start loads the first data, then follows the server's event stream until
// ctx ends. A slow poll stays as a fallback: a change the stream drops
// becomes a delay, not a stale screen.
func (a *App) Start(ctx context.Context) {
	a.post(func() {
		a.loadSettings()
		a.loadGitea()
		a.loadAIAgents(false)
		a.refreshCluster()
		if a.page == "" {
			a.page = pageHome
		}
		a.loadScope(true)
		a.loadWhatsNew()
		a.loadNudges()
	})
	go func() {
		served := a.client.ServesWeb(ctx)
		a.post(func() { a.webServed = served })
	}()
	go a.watch(ctx)
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.post(func() {
					a.refreshConnection()
					a.refreshForwards()
					a.checkUpdate()
					if a.conn.State == "connected" && !a.switching() {
						a.reloadList()
					}
				})
			}
		}
	}()
}

func (a *App) selectedNamespaces() []string {
	if len(a.ns.picks) == 0 || (a.item.Cluster && a.page == "") {
		return nil
	}
	return a.ns.picks
}

// refreshCluster reloads the connection, contexts, namespaces and the kinds
// the API serves.
func (a *App) refreshCluster() {
	a.refreshConnection()
	a.refreshForwards()
	a.clusterGen++
	gen := a.clusterGen
	go func() {
		ctx := context.Background()
		ctxs, ctxErr := a.client.Contexts(ctx)
		if ctxErr != nil {
			log.Printf("[nativeui] Failed to list contexts: %v", ctxErr)
		}
		nss, nsErr := a.client.Namespaces(ctx)
		if nsErr != nil && !IsUnavailable(nsErr) {
			log.Printf("[nativeui] Failed to list namespaces: %v", nsErr)
		}
		// Only the cluster's own grants need a connection to be known.
		caps, capsErr := a.client.Capabilities(ctx, "")
		if capsErr != nil {
			log.Printf("[nativeui] Failed to read capabilities: %v", capsErr)
		}
		resources, resErr := a.client.APIResources(ctx)
		if resErr != nil && !IsUnavailable(resErr) {
			log.Printf("[nativeui] Failed to list API resources: %v", resErr)
		}
		a.post(func() {
			if gen != a.clusterGen {
				return
			}
			if ctxErr == nil {
				a.contexts = ctxs
			}
			if capsErr == nil {
				a.localShell = caps.LocalTerminal
				a.powershell = caps.LocalShell == "powershell"
				a.mcpReadOnly = caps.MCPReadOnly
				a.configManaged = caps.ConfigManagement == "operator"
				a.setCloudConnect(caps.CloudConnect)
			}
			a.caps = nil // another cluster, or access that changed while away
			for _, c := range ctxs {
				if c.IsCurrent && a.context == "" {
					a.context = c.Name
				}
			}
			a.namespacesErr = nsErr
			if nsErr == nil {
				a.namespaces = []string{}
				for _, n := range nss {
					a.namespaces = append(a.namespaces, n.Name)
				}
			}
			// Keep the CRDs already shown while discovery is not ready.
			if resErr == nil {
				a.catalog = NewCatalog(resources)
			}
			a.loadCounts()
			a.loadGPUDiscovery()
		})
	}()
}

// reloadList fetches the current kind. A newer request supersedes an older
// one still in flight, so a slow answer never overwrites a later choice.
func (a *App) reloadList() {
	a.listGen++
	gen, item, nss := a.listGen, a.item, a.selectedNamespaces()
	a.loading = true
	go func() {
		list, err := a.client.ListRows(context.Background(), item, nss)
		rows := buildListRows(item, list, time.Now())
		a.post(func() {
			if gen != a.listGen {
				return
			}
			a.loading = false
			a.listErr = err
			if err == nil {
				a.setRows(item, list, rows)
			} else if a.list.Items == nil || errorCode(err) == "list_too_large" {
				a.clearList()
				a.listErr = err
				a.list.Coverage = list.Coverage
			}
		})
	}()
}

func (a *App) setKind(id string) {
	if id == pageVelero {
		a.veleroTab(veleroTabOverview)
		return
	}
	if id == pageSandbox {
		a.sandboxTab(sandboxTabOverview)
		return
	}
	if id == pageKagent {
		a.kaShow(kagentTabOverview, false)
		return
	}
	if isPage(id) {
		a.showPage(id)
		return
	}
	item, ok := a.catalog.ByID(id)
	if !ok || (a.page == "" && item.ID() == a.item.ID()) {
		return
	}
	if isCNPGCluster(item) {
		a.cnpgScreen(cnpgTabClusters)
		return
	}
	if tab, ok := vlScreenTabOf(item); ok {
		a.veleroTab(tab)
		return
	}
	if tab, ok := sbScreenTabOf(item); ok {
		a.sandboxTab(tab)
		return
	}
	if tab, ok := kaTabOf(item); ok {
		a.kaShow(tab, false)
		return
	}
	if subPoolKind(item) {
		a.subGo(subPools, nil)
		return
	}
	a.page = ""
	a.showKind(item)
	a.closeDetail()
}

// openKind lists a kind, one the sidebar leaves out too.
func (a *App) openKind(item KindItem) {
	if isCNPGCluster(item) {
		a.cnpgScreen(cnpgTabClusters)
		return
	}
	if tab, ok := vlScreenTabOf(item); ok {
		a.veleroTab(tab)
		return
	}
	if tab, ok := sbScreenTabOf(item); ok {
		a.sandboxTab(tab)
		return
	}
	if tab, ok := kaTabOf(item); ok {
		a.kaShow(tab, false)
		return
	}
	if subPoolKind(item) {
		a.subGo(subPools, nil)
		return
	}
	if a.page != "" || item.ID() != a.item.ID() {
		a.page = ""
		a.showKind(item)
	}
	a.closeDetail()
}

func (a *App) showKind(item KindItem) {
	a.item = item
	a.clearList()
	a.selected = -1
	a.lastSelKey = ""
	a.query = ""
	a.cmpMode, a.cmpPicks = false, nil
	a.lst.picking = false
	a.layColumns(item)
	a.reloadList()
}

// selectRow opens the row the table chose, once per new choice.
func (a *App) selectRow(r Row) {
	key := a.item.ID() + "/" + r.Namespace + "/" + r.Name
	if key == a.lastSelKey {
		return
	}
	a.lastSelKey = key
	a.openDetail(a.item, r.Namespace, r.Name)
}

// followRef opens a related object, and lists its kind beside it when the
// sidebar has that kind.
func (a *App) followRef(r Ref) {
	item, ok := a.catalog.ForRef(r.Kind, r.Group)
	if !ok {
		a.toast = "Radar can't open " + r.Kind + " objects here"
		return
	}
	if tab, ok := vlScreenTabOf(item); ok && a.page == "" && (a.detail == nil || !a.detail.full) {
		a.veleroTab(tab)
	} else if tab, ok := sbScreenTabOf(item); ok && a.page == "" && (a.detail == nil || !a.detail.full) {
		a.sandboxTab(tab)
	} else if tab, ok := kaTabOf(item); ok && a.page == "" && (a.detail == nil || !a.detail.full) {
		a.kaShow(tab, false)
	} else if subPoolKind(item) && a.page == "" && (a.detail == nil || !a.detail.full) {
		a.subGo(subPools, nil)
	} else if _, listed := a.catalog.ByID(item.ID()); listed && item.ID() != a.item.ID() {
		a.showKind(item)
	}
	ns := r.Namespace
	if item.Cluster {
		ns = ""
	}
	a.openDetail(item, ns, r.Name)
}

func (a *App) openDetail(item KindItem, namespace, name string) {
	tab := tabOverview
	d := &detailState{item: item, namespace: namespace, name: name, tab: tab}
	if was := a.detail; was != nil {
		if was.key() == d.key() {
			return
		}
		if was.full {
			d.full = true
			a.trail = append(a.trail, objectAt{was.item, was.namespace, was.name, was.tab})
		}
		if slices.Contains(a.objectTabs(d), was.tab) {
			d.tab = was.tab
		}
	}
	a.detail.release()
	d.code = &editor.State{Buffer: editor.NewBuffer(""), ReadOnly: true}
	d.code.Buffer.SetLanguage(editor.LanguageFor("resource.yaml"))
	a.detail = d
	a.loadDetail()
	a.enterTab()
}

// loadDetail reads the open object. A reload keeps what is shown until the
// new answer comes, so a live update does not blank the pane.
func (a *App) loadDetail() {
	d := a.detail
	if d == nil {
		return
	}
	d.gen++
	gen := d.gen
	go func() {
		read, err := a.client.GetResource(context.Background(), d.item.Resource, d.item.groupParam(), d.namespace, d.name)
		a.post(func() {
			if a.detail != d || gen != d.gen {
				return
			}
			d.loaded = true
			d.err = err
			if err != nil {
				return
			}
			d.read = read
			d.related = RelatedGroups(read.Relationships)
			a.loadFacts(d)
			a.loadKueue(d)
			if !slices.Contains(a.objectTabs(d), d.tab) {
				d.tab = tabOverview
			}
			a.refreshTab()
			if text := d.yamlText(); text != d.code.Buffer.String() {
				d.code.Buffer.Set(text)
			}
			if d.tab == tabAccess {
				a.loadAccess()
			}
			if hasSource(d.item) {
				a.loadSource()
			}
			a.loadVulnSection(d)
			if d.item.Group == veleroGroup && !a.velero.loaded && !a.velero.loading {
				a.loadVelero()
			}
		})
	}()
}

// loadEvents reads the events about the open object. Cluster-scoped objects
// record theirs in whichever namespace the reporter chose, so all are read.
func (a *App) loadEvents() {
	d := a.detail
	if d == nil {
		return
	}
	d.eventsGen++
	gen := d.eventsGen
	var nss []string
	if d.namespace != "" {
		nss = []string{d.namespace}
	}
	uid := str(d.read.Resource, "metadata", "uid")
	go func() {
		events, err := a.client.Events(context.Background(), nss)
		a.post(func() {
			if a.detail != d || gen != d.eventsGen {
				return
			}
			d.eventsLoaded = true
			d.eventsErr = err
			if err == nil {
				if uid == "" {
					uid = str(d.read.Resource, "metadata", "uid")
				}
				d.events = EventsFor(events, d.item.Kind, d.namespace, d.name, uid)
			}
		})
	}()
}

func (a *App) closeDetail() {
	a.detail.release()
	a.detail, a.trail = nil, nil
	a.selected = -1
	a.lastSelKey = ""
}

// Refresh reloads what the window shows, as the header's refresh button does.
func (a *App) Refresh() {
	a.refreshCluster()
	a.loadScope(false)
	a.reloadList()
	if a.page != "" {
		a.loadPage()
	}
	if a.detail != nil {
		a.loadDetail()
	}
}

// Pages the desktop's menu can open.
const (
	PageHome     = pageHome
	PageTopology = pageTopology
	PageTimeline = pageTimeline
)

// ShowPage opens one of the overview pages.
func (a *App) ShowPage(id string) { a.showPage(id) }

// OpenSettings opens the Settings dialog, as the menu's Settings... does.
func (a *App) OpenSettings() { a.openSettings(settingsOverview) }
