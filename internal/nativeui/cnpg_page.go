package nativeui

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// One CloudNativePG object's page, and the reads every CloudNativePG screen
// shares. The workspace is read for the object's own namespace, so an object
// the user opened shows its facts whatever the namespace filter is.

// The Cluster page's own tabs; tabOverview, tabLogs, tabSpec (Configuration)
// and tabYAML are the others.
const (
	tabPGReplication = "pg-replication"
	tabPGStorage     = "pg-storage"
	tabPGPerformance = "pg-performance"
	tabPGBackups     = "pg-backups"
	tabPGActivity    = "pg-activity"
)

var cnpgClusterTabs = []string{tabOverview, tabPGReplication, tabPGStorage, tabPGPerformance, tabPGBackups, tabPGActivity, tabLogs, tabSpec, tabYAML}

var cnpgTabLabels = map[string]string{
	tabPGReplication: "Replication", tabPGStorage: "Storage", tabPGPerformance: "Performance",
	tabPGBackups: "Backups", tabPGActivity: "Activity", tabSpec: "Configuration",
}

// cnpgSource reads the workspace for some namespaces and joins what
// Prometheus knows of its clusters.
type cnpgSource struct {
	data    cnpgWorkspace
	err     error
	loaded  bool
	loading bool
	gen     int
	at      time.Time // of the last good read
	fleet   cnpgFleet

	scope   string
	disk    loaded[cnpgsvc.CNPGFleetDiskResponse]
	metrics loaded[cnpgsvc.CNPGFleetMetricsResponse]
	op      loaded[cnpgsvc.CNPGOperatorStatusResponse]
	due     map[string]time.Time
}

func (s *cnpgSource) rebuild() {
	if s.loaded {
		s.fleet = cnpgNewFleet(s.data, &s.disk, &s.metrics, time.Now())
	}
}

// pollRead starts a read whose turn has come; done follows its answer, good or
// not, on the UI thread.
func pollRead[T any](a *App, due map[string]time.Time, name string, l *loaded[T], interval time.Duration, read func(context.Context) (T, error), done func()) {
	now := time.Now()
	if l.loading || now.Before(due[name]) {
		return
	}
	due[name] = now.Add(interval)
	l.gen++
	gen := l.gen
	l.loading = true
	go func() {
		v, err := read(context.Background())
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = v, true
			}
			if done != nil {
				done()
			}
		})
	}()
}

func (c *Client) CNPGFleetDisk(ctx context.Context, namespaces []string) (cnpgsvc.CNPGFleetDiskResponse, error) {
	var out cnpgsvc.CNPGFleetDiskResponse
	err := c.do(ctx, http.MethodGet, "/cnpg/disk", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) CNPGFleetMetrics(ctx context.Context, namespaces []string) (cnpgsvc.CNPGFleetMetricsResponse, error) {
	var out cnpgsvc.CNPGFleetMetricsResponse
	err := c.do(ctx, http.MethodGet, "/cnpg/fleet-metrics", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) CNPGOperatorStatus(ctx context.Context, namespaces []string) (cnpgsvc.CNPGOperatorStatusResponse, error) {
	var out cnpgsvc.CNPGOperatorStatusResponse
	err := c.do(ctx, http.MethodGet, "/cnpg/operator/status", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) CNPGClusterRuntime(ctx context.Context, namespace, name string) (cnpgsvc.CNPGClusterRuntimeResponse, error) {
	var out cnpgsvc.CNPGClusterRuntimeResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/runtime", nil, &out)
	return out, err
}

func (c *Client) CNPGClusterHA(ctx context.Context, namespace, name string) (cnpgsvc.CNPGClusterHAResponse, error) {
	var out cnpgsvc.CNPGClusterHAResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/ha", nil, &out)
	return out, err
}

func (a *App) readCNPGWorkspace(s *cnpgSource, namespaces []string, then func()) {
	s.gen++
	gen := s.gen
	s.loading = true
	go func() {
		d, err := a.client.CNPGWorkspace(context.Background(), namespaces)
		a.post(func() {
			if gen != s.gen {
				return
			}
			s.loading, s.err = false, err
			if err == nil {
				s.data, s.loaded, s.at = d, true, time.Now()
				s.rebuild()
			}
			then()
		})
	}()
}

// loadCNPG reads the workspace page's own scope now.
func (a *App) loadCNPG() {
	v := a.cnpg
	ns := a.selectedNamespaces()
	if scope := a.homeScope(); v.scope != scope {
		v.cnpgSource = cnpgSource{scope: scope, gen: v.gen}
	}
	if v.due == nil {
		v.due = map[string]time.Time{}
	}
	v.due["workspace"] = time.Now().Add(30 * time.Second)
	a.readCNPGWorkspace(&v.cnpgSource, ns, func() { a.joinCNPGMetrics(&v.cnpgSource, ns) })
}

// joinCNPGMetrics reads disk use and replication lag: a Prometheus fan-out
// per namespace, so only the CloudNativePG screens ask for it.
func (a *App) joinCNPGMetrics(s *cnpgSource, namespaces []string) {
	if !s.loaded {
		return
	}
	pollRead(a, s.due, "disk", &s.disk, time.Minute, func(ctx context.Context) (cnpgsvc.CNPGFleetDiskResponse, error) {
		return a.client.CNPGFleetDisk(ctx, namespaces)
	}, s.rebuild)
	pollRead(a, s.due, "metrics", &s.metrics, time.Minute, func(ctx context.Context) (cnpgsvc.CNPGFleetMetricsResponse, error) {
		return a.client.CNPGFleetMetrics(ctx, namespaces)
	}, s.rebuild)
}

// pollCNPG keeps the workspace page current while it is drawn.
func (a *App) pollCNPG(c *ui.Context) {
	v := a.cnpg
	if a.switching() {
		return
	}
	c.After(homeStep)
	if v.due == nil || v.scope != a.homeScope() || !v.loading && time.Now().After(v.due["workspace"]) {
		a.loadCNPG()
		return
	}
	a.joinCNPGMetrics(&v.cnpgSource, a.selectedNamespaces())
	a.pollCNPGOperator(&v.cnpgSource, v.fleet.namespaces())
}

func (a *App) pollCNPGOperator(s *cnpgSource, namespaces []string) {
	if len(namespaces) == 0 {
		return
	}
	pollRead(a, s.due, "operator", &s.op, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGOperatorStatusResponse, error) {
		return a.client.CNPGOperatorStatus(ctx, namespaces)
	}, nil)
}

// namespaces are those with a Cluster, in order.
func (f *cnpgFleet) namespaces() []string {
	var out []string
	for _, r := range f.Rows {
		if !slices.Contains(out, r.Namespace) {
			out = append(out, r.Namespace)
		}
	}
	slices.Sort(out)
	return out
}

// cnpgObject is what the page of one CloudNativePG object knows. Each tab
// keeps its own state in the type named after it.
type cnpgObject struct {
	cnpgSource
	runtime loaded[cnpgsvc.CNPGClusterRuntimeResponse]
	ha      loaded[cnpgsvc.CNPGClusterHAResponse]
	caps    loaded[cnpgsvc.CNPGClusterCapabilitiesResponse]

	// row is the Cluster's fleet row with what its instance managers report;
	// nil for other kinds and until the workspace was read.
	row  *cnpgFleetRow
	dims []cnpgDimension

	overview    cnpgOverviewState
	replication cnpgReplicationState
	storage     cnpgStorageState
	performance cnpgPerformanceState
	backups     cnpgBackupsState
	activity    cnpgActivityState
	config      cnpgConfigState
	logs        cnpgLogsState
}

type cnpgDimensionID string

const (
	cnpgServing     cnpgDimensionID = "serving"
	cnpgReplicating cnpgDimensionID = "replication"
	cnpgStoring     cnpgDimensionID = "storage"
	cnpgProtecting  cnpgDimensionID = "protection"
)

// cnpgDimension is one of a cluster's four health readings; the Overview
// explains them and the tabs carry their marks.
type cnpgDimension struct {
	ID    cnpgDimensionID
	Label string
	fact
}

// marked says the dimension needs a look, or could not be assessed.
func (d cnpgDimension) marked() bool {
	return d.Unknown || d.Tone != ToneHealthy && d.Tone != ToneNeutral
}

// cnpgDimensionTab is the tab that explains a dimension.
func cnpgDimensionTab(id cnpgDimensionID) string {
	switch id {
	case cnpgProtecting:
		return tabPGBackups
	case cnpgStoring:
		return tabPGStorage
	}
	return tabPGReplication
}

func (o *cnpgObject) dimension(id cnpgDimensionID) (cnpgDimension, bool) {
	for _, d := range o.dims {
		if d.ID == id {
			return d, true
		}
	}
	return cnpgDimension{}, false
}

func isCNPG(item KindItem) bool {
	return item.Group == cnpgGroup || item.Group == cnpgStoreGroup && item.Kind == "ObjectStore"
}

func isCNPGCluster(item KindItem) bool { return item.Group == cnpgGroup && item.Kind == "Cluster" }

// cnpgHome is the workspace screen an object lives under.
func cnpgHome(item KindItem) string {
	switch item.Kind {
	case "Cluster":
		return cnpgTabClusters
	case "Backup", "ScheduledBackup", "ObjectStore":
		return cnpgTabBackups
	case "Pooler":
		return cnpgTabPooling
	case "ImageCatalog", "ClusterImageCatalog":
		return cnpgTabOperator
	}
	return cnpgTabDeclarations
}

// cnpgNamesake says the object's home screen is named after its kind, so the
// crumb already says what it is.
func cnpgNamesake(item KindItem) bool {
	return isCNPG(item) && (item.Kind == "Cluster" || item.Kind == "Backup" || item.Kind == "Pooler")
}

func (d *detailState) pg() *cnpgObject {
	if d.cnpg == nil {
		d.cnpg = &cnpgObject{cnpgSource: cnpgSource{due: map[string]time.Time{}}}
	}
	return d.cnpg
}

// pollCNPGObject keeps what one object's page shows current while it is
// drawn.
func (a *App) pollCNPGObject(c *ui.Context, d *detailState) {
	if !isCNPG(d.item) || !d.loaded || a.switching() {
		return
	}
	o := d.pg()
	c.After(homeStep)
	var ns []string
	if d.namespace != "" {
		ns = []string{d.namespace}
	}
	assess := func() { o.assess(d) }
	if now := time.Now(); !o.loading && now.After(o.due["workspace"]) {
		o.due["workspace"] = now.Add(30 * time.Second)
		a.readCNPGWorkspace(&o.cnpgSource, ns, assess)
	}
	if o.loaded {
		rebuild := func() { o.rebuild(); assess() }
		pollRead(a, o.due, "disk", &o.disk, time.Minute, func(ctx context.Context) (cnpgsvc.CNPGFleetDiskResponse, error) {
			return a.client.CNPGFleetDisk(ctx, ns)
		}, rebuild)
		pollRead(a, o.due, "metrics", &o.metrics, time.Minute, func(ctx context.Context) (cnpgsvc.CNPGFleetMetricsResponse, error) {
			return a.client.CNPGFleetMetrics(ctx, ns)
		}, rebuild)
	}
	if !isCNPGCluster(d.item) {
		return
	}
	a.pollCNPGOperator(&o.cnpgSource, ns)
	// A denial stays one until the caller's access changes.
	if !o.runtime.ok || o.runtime.data.Permission.Proxy != "denied" {
		pollRead(a, o.due, "runtime", &o.runtime, 5*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterRuntimeResponse, error) {
			return a.client.CNPGClusterRuntime(ctx, d.namespace, d.name)
		}, assess)
	}
	pollRead(a, o.due, "ha", &o.ha, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterHAResponse, error) {
		return a.client.CNPGClusterHA(ctx, d.namespace, d.name)
	}, assess)
	pollRead(a, o.due, "caps", &o.caps, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterCapabilitiesResponse, error) {
		return a.client.CNPGClusterCapabilities(ctx, d.namespace, d.name)
	}, nil)
}

// rt is the last runtime answer, nil before there is one.
func (o *cnpgObject) rt() *cnpgsvc.CNPGClusterRuntimeResponse {
	if !o.runtime.ok {
		return nil
	}
	return &o.runtime.data
}

func (o *cnpgObject) haFacts() *cnpgsvc.CNPGClusterHAResponse {
	if !o.ha.ok {
		return nil
	}
	return &o.ha.data
}

func (o *cnpgObject) assess(d *detailState) {
	o.row, o.dims = nil, nil
	if !isCNPGCluster(d.item) {
		return
	}
	for _, r := range o.fleet.Rows {
		if r.Namespace == d.namespace && r.Name == d.name {
			live := r.withLive(o.rt())
			o.row = &live
			o.dims = cnpgDimensions(&live, o.haFacts(), o.rt(), o.runtime.err)
		}
	}
}

// refreshCNPG reads everything CloudNativePG shows again, after a write.
func (a *App) refreshCNPG() {
	a.cnpg.due = map[string]time.Time{}
	if a.page == pageCNPG {
		a.loadCNPG()
	}
	if d := a.detail; d != nil && d.cnpg != nil {
		d.cnpg.due = map[string]time.Time{}
	}
}

// cnpgScreen opens one of the workspace's screens.
func (a *App) cnpgScreen(tab string) {
	a.cnpg.openTab(tab, "")
	a.showPage(pageCNPG)
}

// ---- The page's frame

// cnpgCrumb says where the object lives in the workspace.
func (a *App) cnpgCrumb(c *ui.Context, p *palette, d *detailState) {
	ui.Row(c.Key("cnpg-crumb")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Icon(c, lucide.Database()).FontSize(14).TextColor(p.Text3)
		small(c, "CloudNativePG /", p.Text3).FontSize(13)
		home := cnpgHome(d.item)
		if inlineLink(c.Key("home"), p, home) {
			a.cnpgScreen(home)
		}
		small(c, "/", p.Text3).FontSize(13)
	})
}

// cnpgHeaderFacts follow the name on a Cluster's title line: the operator's
// phase as it reports it, and whether the cluster serves.
func (a *App) cnpgHeaderFacts(c *ui.Context, p *palette, d *detailState) {
	phase := str(d.read.Resource, "status", "phase")
	tip := "CloudNativePG has not reported status.phase"
	if phase != "" {
		tip = "status.phase, reported by CloudNativePG: " + phase
	}
	ui.Row(c.Key("phase")).Gap(4).Padding(2, 8).Radius(6).Background(p.Elevated).Border(0.5, p.Border).AlignItems(ui.Center).Shrink(0).Tooltip(tip).Children(func() {
		ui.Text(c, "Phase").FontSize(12).TextColor(p.Text3)
		ui.Text(c, orDefault(phase, "Not reported")).FontSize(12).FontWeight(500).TextColor(p.Text2).SingleLine()
	})
	serving, ok := d.pg().dimension(cnpgServing)
	if !ok {
		return
	}
	b := ui.ButtonBase(c.Key("serving")).Label(serving.Label + ": " + serving.Text + ". Open its details").Row().Gap(6).AlignItems(ui.Center).Shrink(0).
		Cursor(ui.CursorPointer).Tooltip(serving.Source)
	b.Children(func() {
		cnpgDot(c, p, serving.fact)
		ui.Text(c, serving.Label).FontSize(13).TextColor(p.Text2)
		ui.Text(c, serving.Text).FontSize(13).TextColor(cnpgInk(p, serving.fact)).SingleLine()
	})
	if b.Clicked() {
		a.setTab(cnpgDimensionTab(cnpgServing))
	}
}

func (a *App) cnpgOutsideFilter(c *ui.Context, p *palette, d *detailState) {
	if ns := a.ns.picks; isCNPG(d.item) && d.namespace != "" && len(ns) > 0 && !slices.Contains(ns, d.namespace) {
		small(c, "· outside your namespace filter", p.Text3).Tooltip("Your namespace filter leaves this namespace out; an object you open stays open.")
	}
}

// cnpgDot is a filled dot, or a hollow ring for what could not be assessed:
// never a calm color.
func cnpgDot(c *ui.Context, p *palette, f fact) ui.Element {
	b := ui.Box(c).Size(8, 8).Radius(4).Shrink(0)
	if f.Unknown {
		return b.Border(1, p.Text3)
	}
	if f.Tone == ToneNeutral {
		return b.Background(p.Text3)
	}
	return b.Background(toneInk(p, f.Tone))
}

// cnpgInk is the color a fact's text reads in.
func cnpgInk(p *palette, f fact) ui.Color {
	switch {
	case f.Unknown:
		return p.Text3
	case f.Tone == ToneNeutral:
		return p.Text
	}
	return toneInk(p, f.Tone)
}

// cnpgCard is a titled panel; right draws what its title line ends with.
func cnpgCard(c *ui.Context, p *palette, title string, right, body func()) {
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		if title != "" || right != nil {
			ui.Row(c).Padding(10, 16).Gap(8).AlignItems(ui.Center).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text).Grow(1).Basis(0).MinWidth(0).SingleLine()
				if right != nil {
					right()
				}
			})
		}
		ui.Column(c).Padding(12, 16).Gap(10).MinWidth(0).Children(body)
	})
}

// cnpgScroll is a tab's scrolling body.
func cnpgScroll(c *ui.Context, body func()) {
	ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(16).Gap(16).MinWidth(0).Children(body)
	})
}

// cnpgOperatorBanner warns while the operator that watches these namespaces
// was seen not leading, or its webhook rejects writes: what is below is then
// what the operator last wrote. An unknown state stays quiet here; the
// Operator screen explains it.
func (a *App) cnpgOperatorBanner(c *ui.Context, p *palette, s *cnpgSource, namespaces []string) {
	if !s.op.ok {
		return
	}
	var stale, reasons []string
	rejects := ""
	names := slices.Compact(slices.Sorted(slices.Values(namespaces)))
	for _, ns := range names {
		v, ok := s.op.data.Namespaces[ns]
		if !ok {
			continue
		}
		if v.State == "notReconciling" {
			stale = append(stale, ns)
			for _, r := range v.Reasons {
				if r = capSentence(r); !slices.Contains(reasons, r) {
					reasons = append(reasons, r)
				}
			}
		}
		if v.WebhookRejects != nil && *v.WebhookRejects && v.WebhookReason != "" {
			rejects = capSentence(v.WebhookReason)
		}
	}
	if len(stale) == 0 && rejects == "" {
		return
	}
	title := "CloudNativePG writes are being rejected"
	var parts []string
	if len(stale) > 0 {
		title = "The CloudNativePG operator is not reconciling: status below may be stale"
		if len(stale) < len(names) {
			parts = append(parts, "Clusters in "+strings.Join(stale, ", ")+".")
		}
		parts = append(parts, reasons...)
	}
	if rejects != "" {
		parts = append(parts, rejects)
	}
	ui.Column(c.Key("cnpg-operator-banner")).Shrink(0).Gap(6).Children(func() {
		overviewAlert(c, p, &Alert{Tone: ToneDegraded, Title: title, Text: strings.Join(parts, " ")})
		if inlineLink(c, p, "Open Operator →") {
			a.cnpgScreen(cnpgTabOperator)
		}
	})
}

// cnpgTab draws one of the Cluster page's tabs, and reports whether t is one.
func (a *App) cnpgTab(c *ui.Context, p *palette, d *detailState) bool {
	if !isCNPGCluster(d.item) {
		return false
	}
	d.pg().leaveTabs(d.tab)
	switch d.tab {
	case tabOverview:
		a.cnpgClusterOverview(c, p, d)
	case tabPGReplication:
		a.cnpgReplicationTab(c, p, d)
	case tabPGStorage:
		a.cnpgStorageTab(c, p, d)
	case tabPGPerformance:
		a.cnpgPerformanceTab(c, p, d)
	case tabPGBackups:
		a.cnpgBackupsTab(c, p, d)
	case tabPGActivity:
		a.cnpgActivityTab(c, p, d)
	case tabLogs:
		a.cnpgLogsTab(c, p, d)
	case tabSpec:
		a.cnpgConfigTab(c, p, d)
	default:
		return false
	}
	return true
}

func capSentence(s string) string {
	s = sentence(s)
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (o *cnpgObject) release() {
	if o != nil {
		o.logs.close()
	}
}

// cnpgTabMark is the health mark beside a Cluster's tab: nothing when the
// dimension it holds is fine.
func (a *App) cnpgTabMark(d *detailState, tab string) func(*ui.Context) {
	if d.cnpg == nil {
		return nil
	}
	id, ok := map[string]cnpgDimensionID{tabPGReplication: cnpgReplicating, tabPGStorage: cnpgStoring, tabPGBackups: cnpgProtecting}[tab]
	if !ok {
		return nil
	}
	dim, ok := d.cnpg.dimension(id)
	if !ok || !dim.marked() {
		return nil
	}
	return func(c *ui.Context) {
		cnpgDot(c, a.pal(), dim.fact).Tooltip(dim.Label + ": " + dim.Text + "\n" + dim.Source)
	}
}
