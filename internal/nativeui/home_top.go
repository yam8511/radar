package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/server"
)

// The Home page (web/src/components/home/HomeView.tsx): the cluster and its
// capacity, then Active issues beside the Explore, Delivery, Platform and
// Posture cards.

func (a *App) homePage(c *ui.Context, tk *theme.Tokens) {
	h := a.homeView()
	p := a.pal()
	if a.context != "" && !a.switching() {
		c.After(homeStep)
		a.readHome()
	}
	h.unread = nil
	ui.Scroll(c.Key("home-scroll")).TrackScroll(&h.scroll).Fill().Children(func() {
		page := ui.Column(c.Key("home")).Padding(16).Gap(16).MinWidth(0)
		last := page.LayoutBounds().W
		page.Draw(func(_ *ui.Painter, r ui.Rect) {
			if r.W != last {
				c.Invalidate()
			}
		})
		if last > 0 {
			h.width = last - 32
		}
		width := h.width
		if width <= 0 {
			width = 1000
		}
		page.Children(func() {
			d := &h.dash.data
			switch {
			case !h.dash.ok && h.dash.err != nil:
				ui.Column(c).Height(320).Center().Gap(12).Children(func() {
					ui.Text(c, "Failed to load dashboard data: "+h.dash.err.Error()).FontSize(14).TextColor(p.Text2).Wrap().Selectable()
					if a.settingsButton(c, "Retry", setSecondary, h.dash.loading) {
						a.refreshHome()
					}
				})
				return
			case !h.dash.ok:
				ui.Column(c).Height(320).Center().Gap(8).Children(func() {
					feedback.Spin(c, feedback.SpinProps{}, nil)
					ui.Text(c, "Loading dashboard…").FontSize(14).TextColor(p.Text2)
				})
				return
			case d.AccessRestricted:
				ui.Column(c).Height(320).Center().Gap(12).Children(func() {
					ui.Icon(c, lucide.Shield()).FontSize(40).TextColor(p.Warning)
					ui.Text(c, "No Namespace Access").FontSize(18).FontWeight(600).TextColor(p.Text)
					ui.Text(c, "Your account does not have access to any namespaces in this cluster. Contact your administrator to add a Kubernetes RoleBinding or ClusterRoleBinding for your user.").
						FontSize(14).TextColor(p.Text2).Wrap().MaxWidth(480).TextAlign(ui.Center)
				})
				return
			}
			a.homeTop(c, d, width)
			a.homeBelow(c, d, width)
		})
	})
}

func (a *App) homeBelow(c *ui.Context, d *Dashboard, width float32) {
	gap := cond[float32](width >= 1200, 24, 16)
	one := width < 760
	issuesW := cond[float32](width >= 1100, 420, 360)
	cardsW := width
	if !one {
		cardsW = width - issuesW - gap
	}
	var box ui.Element
	if one {
		box = ui.Column(c)
	} else {
		box = ui.Row(c).AlignItems(ui.Start)
	}
	box.Gap(gap).Children(func() {
		issues := ui.Column(c.Key("home-issues")).MinWidth(0).Shrink(0)
		if !one {
			issues.Width(issuesW)
		}
		issues.Children(func() { a.homeIssues(c, d) })
		ui.Column(c.Key("home-cards")).Width(cardsW).Shrink(0).Gap(20).Children(func() {
			a.homeSection(c, "Explore", cardsW, a.allResourcesCard(), a.applicationsCard(), a.topologyCard(d), a.trafficCard(d))
			a.homeSection(c, "Delivery", cardsW, a.recentChangesCard(), a.helmCard(), a.rolloutsCard())
			a.homeSection(c, "Platform services", cardsW, a.postgresCard(), a.backupsCard(), a.agentsCard())
			a.homeSection(c, "Posture", cardsW, a.bestPracticesCard(d), a.vulnerabilitiesCard(), a.certificatesCard(d), a.costCard(), a.rightsizingCard(d), a.alsoInRadarCard(d))
			a.homeUnread(c)
		})
	})
}

// homeUnread names the areas nothing could be read of, each with its reason.
func (a *App) homeUnread(c *ui.Context) {
	areas := a.home.unread
	if len(areas) == 0 {
		return
	}
	p := a.pal()
	slices.SortFunc(areas, func(x, y unreadArea) int { return strings.Compare(x.title, y.title) })
	ui.Row(c).GapX(4).Wrap().Children(func() {
		ui.Text(c, "Not readable here:").FontSize(12).TextColor(p.Text3)
		for i, x := range areas {
			ui.Text(c.Key(x.title), x.title+cond(i < len(areas)-1, ",", ".")).FontSize(12).TextColor(p.Text2).Underline().UnderlineOffset(2).Tooltip(x.why)
		}
	})
}

var platformNames = map[string]string{
	"gke": "Google Kubernetes Engine", "google": "Google Kubernetes Engine",
	"eks": "Amazon EKS", "amazon": "Amazon EKS", "aws": "Amazon EKS",
	"aks": "Azure Kubernetes Service", "azure": "Azure Kubernetes Service",
	"openshift": "OpenShift", "rke2": "RKE2", "rancher": "Rancher", "k3s": "K3s", "kind": "kind",
	"minikube": "Minikube", "docker": "Docker Desktop", "nkp": "Nutanix Kubernetes Platform", "nutanix": "Nutanix",
	"": "Kubernetes", "generic": "Kubernetes",
}

func platformName(s string) string {
	if n, ok := platformNames[strings.ToLower(s)]; ok {
		return n
	}
	return s
}

func platformLogo(s string) string {
	switch platformName(s) {
	case "Google Kubernetes Engine":
		return "GKE"
	case "Amazon EKS":
		return "EKS"
	case "Azure Kubernetes Service":
		return "AKS"
	}
	return ""
}

// upgradeDue: Radar's upgrade checks cover a minor the cluster isn't on yet.
func upgradeDue(d *Dashboard) bool {
	major, minor, ok := minorOf(d.Cluster.Version)
	toMajor, toMinor, known := minorOf(d.Cluster.UpgradeReviewedThrough)
	return ok && known && major == toMajor && minor < toMinor
}

func (a *App) homeTop(c *ui.Context, d *Dashboard, width float32) {
	p := a.pal()
	noNodes := slices.Contains(d.ResourceCounts.Restricted, "nodes") || d.NodesUncollected
	border := p.Border
	if n := d.ResourceCounts.Nodes; !noNodes {
		if n.NotReady+n.RemovingUnhealthy > 0 {
			border = p.Error.Alpha(0.45)
		} else if d.NodePools != nil && d.NodePools.Unhealthy > 0 {
			border = p.Warning.Alpha(0.4)
		}
	}
	ui.Column(c.Key("home-top")).MinWidth(0).Radius(12).Background(p.Surface).Border(1, border).Clip().Children(func() {
		a.clusterStrip(c, d, width)
		ui.Box(c).Height(1).Background(p.Border.Alpha(0.6))
		if noNodes {
			ui.Column(c).Padding(14, 20).Gap(14).MinWidth(0).Children(func() {
				a.workloadsPanel(c, d)
				a.namespaceRequests(c, d)
			})
			return
		}
		wide := width >= 760
		var box ui.Element
		if wide {
			box = ui.Row(c).AlignItems(ui.Stretch)
		} else {
			box = ui.Column(c)
		}
		ratio := cond[float32](width >= 1150, 1.9, 1.7)
		box.MinWidth(0).Children(func() {
			left := ui.Column(c).Padding(14, 20).Gap(8).MinWidth(0)
			right := ui.Column(c).Padding(14, 20).Gap(8).MinWidth(0)
			panel := width - 40
			if wide {
				left.Grow(ratio).Basis(0).BorderWidth(0, 1, 0, 0).BorderColor(p.Border.Alpha(0.6))
				right.Grow(1).Basis(0)
				panel = width*ratio/(ratio+1) - 40
			} else {
				left.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6))
			}
			left.Children(func() { a.capacityPanel(c, d, width, panel) })
			right.Children(func() { a.workloadsPanel(c, d) })
		})
	})
}

func (a *App) clusterStrip(c *ui.Context, d *Dashboard, width float32) {
	p := a.pal()
	h := a.home
	raw := firstNonEmpty(d.Cluster.Name, a.context)
	name := parseContextName(raw)
	place := name
	if place.account == "" && place.region == "" {
		place = parseContextName(d.Cluster.KubeconfigCluster)
	}
	ui.Row(c).Padding(10, 20).GapX(16).GapY(10).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
				if logo := platformLogo(d.Cluster.Platform); logo != "" {
					a.providerLogo(c, logo, 16)
				} else {
					ui.Icon(c, lucide.Server()).FontSize(16).TextColor(p.Text2).Shrink(0)
				}
				ui.Text(c, orDefault(name.cluster, raw)).FontSize(16).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0).Tooltip(raw)
				ui.Text(c, platformName(d.Cluster.Platform)).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
			})
			ui.Row(c).GapX(10).GapY(2).AlignItems(ui.Center).Wrap().Children(func() {
				if v := d.Cluster.Version; v != "" {
					label, tip := "Kubernetes "+v, "Assess the next minor Kubernetes upgrade."
					if upgradeDue(d) {
						label += " · Upgrade impact"
						tip = "Radar's upgrade checks cover Kubernetes through " + d.Cluster.UpgradeReviewedThrough + ". Click to assess the next minor upgrade."
					}
					b := homeLink(c, label, 12, p.Text2)
					b.Tooltip(tip)
					if b.Clicked() {
						a.setKind(pageUpgrade)
					}
				}
				if where := joinParts(" · ", place.account, place.region); where != "" {
					ui.Text(c, where).Font(fontMono).FontSize(12).TextColor(p.Text3).SingleLine()
				}
				a.homeFreshness(c, p, h)
			})
		})
		if !h.caps.data.MCPEnabled {
			return
		}
		ui.Row(c).Gap(8).Width(cond[float32](width >= 1400, 560, 440)).MaxWidth(width - 40).AlignItems(ui.Center).Children(func() {
			a.askBar(c, p)
			a.mcpChip(c, p, width >= 1400)
		})
	})
}

func homeLink(c *ui.Context, label string, size float32, color ui.Color) ui.Element {
	b := ui.ButtonBase(c.Key("link:" + label)).Label(label).Row().Cursor(ui.CursorPointer)
	return b.Children(func() {
		t := ui.Text(c, label).FontSize(size).TextColor(color).SingleLine()
		if b.Hovered() {
			t.Underline().UnderlineOffset(2)
		}
	})
}

func (a *App) homeFreshness(c *ui.Context, p *palette, h *homeView) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		if h.dash.err != nil {
			ui.Text(c, "Couldn’t refresh · showing data from "+updatedAgo(h.at)).FontSize(12).TextColor(homeToneText(p, a.shell.dark, toneWarn)).Tooltip(h.dash.err.Error())
		} else if !h.at.IsZero() {
			ui.Text(c, "Updated "+updatedAgo(h.at)).FontSize(12).TextColor(p.Text3)
		}
		if h.dash.loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		} else if a.iconButton(c.Key("home-refresh"), lucide.RefreshCw(), "Refresh", p.Text3) {
			a.refreshHome()
		}
	})
}

// askBar opens AI investigations, or the setup an agent still needs.
func (a *App) askBar(c *ui.Context, p *palette) {
	ag, _, ready := a.ai.chosen()
	label, tip := "", ""
	switch {
	case ready:
		name := orDefault(ag.Label, ag.Name)
		label = cond(ag.Questions, "Ask "+name+" about this cluster…", "Investigate with "+name)
		tip = "Start an AI investigation — runs your own " + name + " locally"
	case !a.ai.agents.Enabled || !a.ai.agents.Eligible:
		ui.Box(c).Grow(1)
		return
	case len(a.ai.agents.Agents) > 0:
		label = "Check agent setup"
	default:
		label = "Set up an agent"
	}
	b := ui.ButtonBase(c.Key("ask")).Label(label).Row().Justify(ui.Start).Gap(8).Height(34).Padding(0, 12).Radius(8).Grow(1).Basis(0).MinWidth(0).
		AlignItems(ui.Center).Border(1, p.Border).Background(p.Raised).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Border(1, p.Accent.Alpha(0.45))
	}
	if tip != "" {
		b.Tooltip(tip)
	}
	b.Children(func() {
		ui.Icon(c, lucide.Sparkles()).FontSize(14).TextColor(p.AccentText).Shrink(0)
		ui.Text(c, label).FontSize(12).TextColor(p.Text2).SingleLine().Grow(1).Basis(0).MinWidth(0)
		ui.Icon(c, lucide.ArrowRight()).FontSize(14).TextColor(p.AccentText).Shrink(0)
	})
	if b.Clicked() {
		a.setKind(pageAI)
	}
}

func (a *App) mcpChip(c *ui.Context, p *palette, address bool) {
	violet := rgbHex(cond[uint32](a.shell.dark, 0xC084FC, 0x9333EA))
	live := cond(a.home.caps.data.MCPReadOnly, "MCP live (read-only)", "MCP live")
	b := ui.ButtonBase(c.Key("mcp")).Label("MCP Connect").Row().Gap(6).Height(34).Padding(0, 10).Radius(8).Shrink(0).
		AlignItems(ui.Center).Border(1, violet.Alpha(0.3)).Background(violet.Alpha(cond[float32](a.shell.dark, 0.14, 0.07))).Cursor(ui.CursorPointer).
		Tooltip("Radar's MCP server is live at " + a.mcpURL() + ": connect Claude Code, Cursor or any MCP client")
	b.Children(func() {
		ui.Icon(c, lucide.Radio()).FontSize(14).TextColor(violet)
		ui.Text(c, live).FontSize(12).FontWeight(500).TextColor(violet)
		if address {
			ui.Text(c, strings.TrimPrefix(a.mcpURL(), "http://")).Font(fontMono).FontSize(11).TextColor(p.Text3)
		}
		ui.Text(c, "Connect").FontSize(12).FontWeight(600).TextColor(violet)
	})
	if b.Clicked() {
		a.openMCPDialog()
	}
}

// --- Workloads ---

type healthRow struct {
	label  string
	kind   string
	ok     int
	total  int
	parts  []splitPart
	note   string
	tone   homeTone
	plain  bool // no share of healthy: the total alone
	floor  bool
	absent string // why there are no counts
}

// workloadRows are the Workloads panel's rows: kinds with objects, and kinds
// that couldn't be counted, with the reason.
func workloadRows(d *Dashboard) []healthRow {
	rc := &d.ResourceCounts
	gap := func(resource string, kinds ...string) string {
		switch {
		case slices.Contains(rc.AccessUnchecked, resource):
			return "couldn’t check access"
		case slices.Contains(rc.Restricted, resource):
			return "can’t list"
		}
		for _, k := range kinds {
			if slices.Contains(d.PartialData, k) {
				return "reading…"
			}
		}
		return ""
	}
	var out []healthRow
	add := func(r healthRow) {
		if r.total > 0 || r.absent != "" {
			out = append(out, r)
		}
	}
	say := func(n int, word string) string { return tally(n, word) }
	dep := rc.Deployments
	add(healthRow{label: "Deployments", kind: "deployments.apps", ok: dep.Available, total: dep.Total, tone: toneCrit, absent: gap("deployments", "Deployment"),
		parts: []splitPart{{dep.Unavailable, toneCrit}, {dep.Available, toneOK}, {dep.ScaledToZero, toneQuiet}},
		note:  joinParts(" · ", say(dep.Unavailable, "unavailable"), cond(dep.ScaledToZero > 0, fmt.Sprintf("%d scaled to 0", dep.ScaledToZero), ""))})
	sts := rc.StatefulSets
	add(healthRow{label: "StatefulSets", kind: "statefulsets.apps", ok: sts.Ready, total: sts.Total, tone: toneCrit, absent: gap("statefulsets", "StatefulSet"),
		parts: []splitPart{{sts.Unready, toneCrit}, {sts.Ready, toneOK}}, note: say(sts.Unready, "not ready")})
	ds := rc.DaemonSets
	add(healthRow{label: "DaemonSets", kind: "daemonsets.apps", ok: ds.Ready, total: ds.Total, tone: toneWarn, absent: gap("daemonsets", "DaemonSet"),
		parts: []splitPart{{ds.Unready, toneWarn}, {ds.Ready, toneOK}}, note: say(ds.Unready, "unavailable")})
	if jobs, why := rc.Jobs, gap("jobs", "Job"); jobs.Failed > 0 || why != "" {
		add(healthRow{label: "Jobs", kind: "jobs.batch", total: jobs.Total, tone: toneQuiet, plain: true, absent: why,
			parts: []splitPart{{jobs.Total, toneQuiet}}, note: joinParts(" · ", say(jobs.Active, "running"), say(jobs.Failed, cond(jobs.Failed == 1, "failed pod run", "failed pod runs")))})
	}
	h := d.Health
	pods := healthRow{label: "Pods", kind: "pods", ok: h.Healthy, total: h.Healthy + h.Warning + h.Error, tone: cond(h.Error > 0, toneCrit, toneWarn), floor: rc.PodsPartial, absent: gap("pods", "Pod", "Pods"),
		parts: []splitPart{{h.Error, toneCrit}, {h.Warning, toneWarn}, {h.Healthy, toneOK}}, note: joinParts(" · ", say(h.Error, "failing"), say(h.Warning, "degraded"))}
	switch {
	case rc.PodsFailed:
		pods.absent = "couldn’t load pods"
	case pods.absent == "reading…":
		pods.absent = "reading pods…"
	case rc.PodsPartial:
		if pods.total > 0 {
			pods.absent = ""
		}
		pods.note = joinParts(" · ", pods.note, "some namespaces’ pods weren’t counted")
	}
	add(pods)
	pvc := rc.PVCs
	add(healthRow{label: "Volume claims", kind: "persistentvolumeclaims", ok: pvc.Bound, total: pvc.Total, tone: cond(pvc.Unbound > 0, toneCrit, toneWarn), absent: gap("persistentvolumeclaims", "PersistentVolumeClaim"),
		parts: []splitPart{{pvc.Unbound, toneCrit}, {pvc.Pending, toneWarn}, {pvc.Bound, toneOK}},
		note:  joinParts(" · ", say(pvc.Unbound, "lost or unknown"), say(pvc.Pending, "pending"))})
	return out
}

func (a *App) workloadsPanel(c *ui.Context, d *Dashboard) {
	p := a.pal()
	title := homeLink(c, "Workloads", 14, p.Text).AlignSelf(ui.Start)
	if title.Clicked() {
		a.openView(viewResources)
	}
	rows := workloadRows(d)
	if len(rows) == 0 {
		cardNote(c, "No workloads in this scope.", p.Text3)
		return
	}
	every := func(why string) bool {
		return !slices.ContainsFunc(rows, func(r healthRow) bool { return r.absent != why })
	}
	if every("can’t list") {
		cardNote(c, "Workloads and pods can’t be listed here, so their health isn’t shown.", p.Text3)
		return
	}
	if every("couldn’t check access") {
		cardNote(c, "Access to workloads and pods couldn’t be checked here, so their health isn’t shown.", p.Text3)
		return
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		for _, r := range rows {
			b := ui.ButtonBase(c.Key(r.label)).Label(r.label).Column().AlignItems(ui.Stretch).Gap(2).MinWidth(0).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, r.label).FontSize(13).TextColor(cond(b.Hovered(), p.AccentText, p.Text2)).Width(96).Shrink(0).SingleLine()
					bar := ui.Box(c).Grow(1).Basis(0).MinWidth(0)
					if r.absent == "" {
						bar.Children(func() { splitBar(c, p, 10, r.parts...) })
					}
					count := ui.Row(c).Width(88).Shrink(0).Justify(ui.End).AlignItems(ui.Baseline)
					count.Children(func() {
						floor := cond(r.floor, "≥", "")
						switch {
						case r.absent != "":
							ui.Text(c, "—").FontSize(14).TextColor(p.Text3)
						case r.plain:
							ui.Text(c, floor+groupedInt(r.total)).FontSize(14).FontWeight(600).TextColor(p.Text)
						default:
							ui.Text(c, floor+groupedInt(r.ok)).FontSize(14).FontWeight(600).TextColor(p.Text)
							ui.Text(c, "/"+groupedInt(r.total)).FontSize(13).TextColor(p.Text3)
						}
					})
				})
				if note := orDefault(r.absent, r.note); note != "" {
					color := p.Text3
					if r.absent == "" && r.ok < r.total && !r.plain {
						color = homeToneText(p, a.shell.dark, r.tone)
					}
					ui.Text(c, note).FontSize(12).TextColor(color).PaddingLeft(108).SingleLine()
				}
			})
			if b.Clicked() {
				a.setKind(r.kind)
			}
		}
	})
}

// --- Without Nodes ---

// namespaceRequests stands in for Capacity where Nodes can't be read: what
// the Pods in the readable namespaces request, and what caps them.
func (a *App) namespaceRequests(c *ui.Context, d *Dashboard) {
	p := a.pal()
	r := d.NamespaceRequests
	why := "you don’t have permission to list Nodes."
	gap := "Node capacity needs permission to list Nodes."
	if d.NodesUncollected {
		why, gap = "Radar doesn’t collect Nodes here.", "Radar doesn’t collect Nodes here, so node capacity isn’t shown."
	}
	if r == nil {
		cardNote(c, "CPU and memory by node pool aren’t shown: "+why, p.Text3)
		return
	}
	ui.Column(c).Gap(4).PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
		if r.Pods == 0 {
			cardNote(c, "No running Pods in your namespaces.", p.Text2)
			cardNote(c, gap, p.Text3)
			return
		}
		floor := cond(r.Partial, "≥", "")
		where := cond(r.Namespaces == 1, "your namespace", fmt.Sprintf("your %d namespaces", r.Namespaces))
		ui.RichText(c, ui.Span{Text: floor + cpuText(r.CPURequestMillis) + " cpu · " + floor + formatBytes(float64(r.MemoryRequestBytes)), Weight: 600, Color: p.Text},
			ui.Span{Text: " requested by " + floor + plural(r.Pods, "Pod", "Pods") + " in " + where}).FontSize(13).TextColor(p.Text2).Wrap()
		limits := "limits " + floorIf(r.PodsWithoutLimits > 0 || r.Partial) + cpuText(r.CPULimitMillis) + " cpu · " + floorIf(r.PodsWithoutLimits > 0 || r.Partial) + formatBytes(float64(r.MemoryLimitBytes))
		if n := r.PodsWithoutLimits; n > 0 {
			limits += " · " + plural(n, "Pod has", "Pods have") + " no limit"
		}
		cardNote(c, limits, p.Text3)
		if n := r.PodsWithoutRequests; n > 0 {
			cardNote(c, plural(n, "Pod requests", "Pods request")+" nothing", homeToneText(p, a.shell.dark, toneWarn))
		}
		if q := r.Quota; q != nil {
			cardNote(c, quotaText(q, r.Namespaces), p.Text3)
		}
		cardNote(c, gap, p.Text3)
	})
}

func floorIf(on bool) string { return cond(on, "≥", "") }

// cpuText is millicores as cores.
func cpuText(millis int64) string {
	v := float64(millis) / 1000
	if v < 10 {
		return trimFloat(float64(int64(v*10+0.5)) / 10)
	}
	return groupedInt(int(v + 0.5))
}

func quotaText(q *server.DashboardQuotaUse, namespaces int) string {
	if q.Namespaces == 0 {
		return "No ResourceQuota caps them"
	}
	var parts []string
	if q.CPUHardMillis > 0 {
		parts = append(parts, cpuText(q.CPUUsedMillis)+" of "+cpuText(q.CPUHardMillis)+" cpu")
	}
	if q.MemoryHardBytes > 0 {
		parts = append(parts, formatBytes(float64(q.MemoryUsedBytes))+" of "+formatBytes(float64(q.MemoryHardBytes)))
	}
	out := "Quota: " + strings.Join(parts, " · ") + " used"
	if q.Namespaces < namespaces {
		out += fmt.Sprintf(" in %d of %d namespaces", q.Namespaces, namespaces)
	}
	return out
}
