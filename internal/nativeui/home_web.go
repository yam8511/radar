package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The Home, laid out as the web UI's (web/src/components/home): the cluster
// card with Capacity and Workloads, then Active issues beside the Explore and
// Delivery cards.

// panel is the web UI's card: the surface color, a border, 14px corners.
func (a *App) panel(c *ui.Context) ui.Element {
	p := a.pal()
	return ui.Column(c).MinWidth(0).Radius(14).Background(p.Surface).Border(1, p.Border).Clip()
}

func (a *App) homePage(c *ui.Context, tk *theme.Tokens) {
	h := a.home
	d := h.data
	ui.Scroll(c.Key("home-scroll")).TrackScroll(&h.scroll).Fill().Children(func() {
		ui.Column(c).Padding(16).Gap(16).Children(func() {
			if h.err != nil {
				feedback.Alert(c, "Could not read the cluster summary", feedback.AlertProps{Type: feedback.Error, Description: h.err.Error(), Selectable: true})
			}
			if !h.loaded {
				ui.Box(c).Height(320).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
				return
			}
			if note := homeCoverage(d); note != "" {
				feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
			}
			a.homeTop(c, tk, d)
			ui.Grid(c).ColumnTracks(ui.Fr(1).Min(300), ui.Fr(2).Min(560)).Gap(16).AlignItems(ui.Start).Children(func() {
				a.homeIssues(c, d)
				ui.Column(c).Gap(16).MinWidth(0).Children(func() {
					a.homeSection(c, "Explore", func() {
						a.homeResourcesCard(c)
						a.homeTopologyCard(c, d)
					})
					a.homeSection(c, "Delivery", func() {
						a.homeChangesCard(c, tk, d)
						a.homeHelmCard(c)
					})
				})
			})
		})
	})
}

// homeTop is the cluster card: who it is, then Capacity and Workloads.
func (a *App) homeTop(c *ui.Context, tk *theme.Tokens, d Dashboard) {
	p := a.pal()
	a.panel(c.Key("home-top")).Children(func() {
		ui.Row(c).Padding(16, 20).Gap(12).AlignItems(ui.Start).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Column(c).Gap(8).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Server()).FontSize(16).TextColor(p.Text2)
					name := d.Cluster.Name
					if name == "" {
						name = a.context
					}
					ui.Text(c, name).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine()
					if d.Cluster.Platform != "" {
						ui.Text(c, platformLabel(d.Cluster.Platform)).FontSize(13).TextColor(p.Text3)
					}
				})
				ui.Row(c).Gap(10).AlignItems(ui.Center).PaddingLeft(2).Children(func() {
					if d.Cluster.Version != "" {
						ui.Text(c, "Kubernetes "+d.Cluster.Version).FontSize(13).TextColor(p.Text2)
					}
					if a.home.loading {
						feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					} else if a.iconButton(c.Key("home-refresh"), lucide.RefreshCw(), "Refresh", p.Text3) {
						a.loadHome()
					}
				})
			})
			ask := ui.ButtonBase(c.Key("ask")).Label("Ask about this cluster").Row().Gap(8).Padding(8, 14).Radius(10).
				AlignItems(ui.Center).Border(1, p.Border).Background(p.Raised).Cursor(ui.CursorPointer)
			if ask.Hovered() {
				ask.Background(p.Hover)
			}
			ask.Children(func() {
				ui.Icon(c, lucide.Sparkles()).FontSize(16).TextColor(p.AccentText)
				ui.Text(c, "Ask your agent about this cluster…").FontSize(14).TextColor(p.Text)
				ui.Icon(c, lucide.ArrowRight()).FontSize(14).TextColor(p.AccentText)
			})
			if ask.Clicked() {
				a.setKind(pageAI)
			}
			violet := ui.RGB(0xA7, 0x8B, 0xFA)
			if !a.shell.dark {
				violet = ui.RGB(0x7C, 0x3A, 0xED)
			}
			mcp := ui.ButtonBase(c.Key("mcp")).Label("MCP Connect").Row().Gap(6).Padding(8, 12).Radius(10).
				AlignItems(ui.Center).Border(1, violet.Alpha(0.4)).Background(violet.Alpha(0.08)).Cursor(ui.CursorPointer)
			mcp.Children(func() {
				ui.Icon(c, lucide.Radio()).FontSize(14).TextColor(violet)
				ui.Text(c, "MCP").FontSize(13).TextColor(violet)
				ui.Text(c, "Connect").FontSize(13).FontWeight(500).TextColor(violet)
			})
			if mcp.Clicked() {
				a.openMCPDialog()
			}
		})
		ui.Grid(c).ColumnTracks(ui.Fr(2).Min(480), ui.Fr(1).Min(280)).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(8).MinWidth(0).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
				a.homeCapacity(c, d)
			})
			ui.Column(c).Padding(16, 20).Gap(14).MinWidth(0).Children(func() {
				ui.Text(c, "Workloads").FontSize(15).FontWeight(600).TextColor(p.Text)
				a.homeWorkloads(c, d)
			})
		})
	})
}

func platformLabel(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

const (
	poolNameCol  = 300
	poolNodesCol = 96
)

// homeCapacity is the Capacity table: one row per pool, then all nodes with
// what the Pods request.
func (a *App) homeCapacity(c *ui.Context, d Dashboard) {
	p := a.pal()
	rc := d.ResourceCounts
	ui.Row(c).Gap(12).AlignItems(ui.Baseline).Children(func() {
		ui.Text(c, "Capacity").FontSize(15).FontWeight(600).TextColor(p.Text)
		ui.Text(c, fmt.Sprint(rc.Nodes.Total)).FontSize(24).FontWeight(600).TextColor(p.Text)
		sub := "nodes"
		switch {
		case d.NodesUncollected:
			sub = "Nodes can’t be listed here"
		case d.NodesFailed:
			sub = "Radar couldn’t load nodes"
		case rc.Nodes.Total > 0 && rc.Nodes.Ready == rc.Nodes.Total:
			sub = "nodes, all ready"
		case rc.Nodes.Total > 0:
			sub = fmt.Sprintf("nodes, %d ready", rc.Nodes.Ready)
		}
		ui.Text(c, sub).FontSize(14).TextColor(p.Text2)
	})
	head := func(s string) { ui.Text(c, s).FontSize(12).TextColor(p.Text3).SingleLine() }
	grid := func() ui.Element {
		return ui.Grid(c).ColumnTracks(ui.Fixed(poolNameCol), ui.Fixed(poolNodesCol), ui.Fr(1), ui.Fr(1)).GapX(16).AlignItems(ui.Center)
	}
	grid().Children(func() { head("Pool"); head("Nodes"); head("CPU in use"); head("Memory in use") })
	if np := d.NodePools; np != nil {
		for i, pool := range np.Pools {
			grid().Key(fmt.Sprint("pool", i)).PaddingY(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, pool.Name).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine().Shrink(1).MinWidth(0)
					if pool.Source != "" && pool.Source != "none" && pool.Source != "label" {
						ui.Text(c, poolSourceWord(pool.Source)).FontSize(11).TextColor(p.Text3).Background(p.Elevated).Radius(4).Padding(1, 6)
					}
					if meta := strings.Join(append(append([]string{}, pool.InstanceTypes...), versionsLabel(pool.Versions)...), " · "); meta != "" {
						ui.Text(c, meta).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(1).MinWidth(0)
					}
				})
				ui.Row(c).Gap(4).Wrap().Children(func() {
					for j, n := range pool.Nodes {
						if j >= 12 {
							break
						}
						a.nodeTile(c.Key(n.Name), n.Name, n.Bucket)
					}
				})
				a.usageBar(c.Key("cpu"), pool.CPUUsagePercent, formatCPUAmount(pool.CPUAllocatableMillis))
				a.usageBar(c.Key("mem"), pool.MemoryUsagePercent, formatBytes(float64(pool.MemoryAllocatableMiB)*1024*1024))
			})
		}
	}
	m := d.Metrics
	if m == nil {
		return
	}
	grid().PaddingY(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
			all := ui.ButtonBase(c.Key("all-nodes")).Label("All nodes").Cursor(ui.CursorPointer)
			all.Children(func() { ui.Text(c, "All nodes →").FontSize(14).FontWeight(600).TextColor(p.Text) })
			if all.Clicked() {
				a.setKind("nodes")
			}
			ui.Text(c, requestsScope(a.namespace)).FontSize(12).TextColor(p.Text3).SingleLine()
		})
		ui.Box(c)
		a.requestBar(c.Key("all-cpu"), m.CPU, m.UsageAvailable, m.RequestsUnavailable || m.RequestsLoading, func(v int64) string { return trimFloat(float64(v) / 1000) }, func(v int64) string { return formatCPUAmount(v) })
		a.requestBar(c.Key("all-mem"), m.Memory, m.UsageAvailable, m.RequestsUnavailable || m.RequestsLoading, func(v int64) string { return trimFloat(float64(v) / 1024) }, func(v int64) string { return trimFloat(float64(v)/1024) + " GiB" })
	})
	ui.Row(c).Gap(16).AlignItems(ui.Center).Justify(ui.End).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(14, 10).Radius(3).Background(p.Info)
			ui.Text(c, "requested").FontSize(12).TextColor(p.Text2)
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(2, 12).Background(p.Text)
			ui.Text(c, "in use").FontSize(12).TextColor(p.Text2)
		})
	})
}

func poolSourceWord(s string) string {
	if s == "machineType" {
		return "machine type"
	}
	return s
}

func versionsLabel(vs []string) []string {
	if len(vs) == 0 {
		return nil
	}
	return []string{strings.Join(vs, ", ")}
}

func requestsScope(ns string) string {
	if ns == "" || ns == allNamespaces {
		return "requests in all namespaces"
	}
	return "requests in " + ns
}

func formatCPUAmount(millis int64) string {
	return trimFloat(float64(millis)/1000) + " cpu"
}

// nodeTile is one node in a pool, colored by where it stands.
func (a *App) nodeTile(c *ui.Context, name, bucket string) {
	p := a.pal()
	color := p.Success
	switch bucket {
	case "notReady":
		color = p.Error
	case "cordoned", "removing":
		color = p.Warning
	}
	ui.Box(c).Size(18, 22).Radius(4).Background(color.Alpha(0.25)).Border(1, color.Alpha(0.6)).Tooltip(name + " · " + bucket)
}

// usageBar is a pool's in-use share as a tick on a track, its size beside.
func (a *App) usageBar(c *ui.Context, pct *float64, total string) {
	p := a.pal()
	ui.Row(c).Gap(10).AlignItems(ui.Center).MinWidth(0).Children(func() {
		track := ui.Box(c).Height(6).Grow(1).MinWidth(40).Radius(3).Background(p.Elevated)
		if pct != nil {
			v := float32(*pct / 100)
			track.Draw(func(pt *ui.Painter, r ui.Rect) {
				x := r.X + r.W*min(max(v, 0), 1)
				pt.Fill(ui.Rect{X: x - 1, Y: r.Y - 4, W: 2, H: r.H + 8}, p.Text, 0)
			})
		}
		ui.Text(c, total).FontSize(13).TextColor(p.Text2).SingleLine().Shrink(0)
	})
}

// requestBar is the whole cluster's requests over its capacity, with what
// is in use as a tick.
func (a *App) requestBar(c *ui.Context, s *MetricSummary, usage, requestsUnknown bool, amount, total func(int64) string) {
	p := a.pal()
	ui.Row(c).Gap(10).AlignItems(ui.Center).MinWidth(0).Children(func() {
		if s == nil || s.CapacityMillis <= 0 {
			ui.Text(c, "–").TextColor(p.TextDisabled)
			return
		}
		capacity := float32(s.CapacityMillis)
		ui.Box(c).Height(6).Grow(1).MinWidth(40).Radius(3).Background(p.Elevated).Draw(func(pt *ui.Painter, r ui.Rect) {
			if !requestsUnknown {
				w := r.W * min(float32(s.RequestsMillis)/capacity, 1)
				pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(w, 2), H: r.H}, p.Info, 3)
			}
			if usage {
				x := r.X + r.W*min(float32(s.UsageMillis)/capacity, 1)
				pt.Fill(ui.Rect{X: x - 1, Y: r.Y - 4, W: 2, H: r.H + 8}, p.Text, 0)
			}
		})
		label := "requests unknown"
		if !requestsUnknown {
			label = fmt.Sprintf("%d%%  %s / %s", s.RequestPercent, amount(s.RequestsMillis), total(s.CapacityMillis))
		}
		ui.Text(c, label).FontSize(13).TextColor(p.Text2).SingleLine().Shrink(0)
	})
}

// homeWorkloads is the Workloads column: each family's healthy share.
func (a *App) homeWorkloads(c *ui.Context, d Dashboard) {
	p := a.pal()
	rc := d.ResourceCounts
	type row struct {
		label, open   string
		ok, warn, bad int
		total         int
	}
	rows := []row{
		{"Deployments", "deployments.apps", rc.Deployments.Available, 0, rc.Deployments.Unavailable, rc.Deployments.Total},
		{"StatefulSets", "statefulsets.apps", rc.StatefulSets.Ready, 0, rc.StatefulSets.Unready, rc.StatefulSets.Total},
		{"DaemonSets", "daemonsets.apps", rc.DaemonSets.Ready, 0, rc.DaemonSets.Unready, rc.DaemonSets.Total},
		{"Pods", "pods", rc.Pods.Running + rc.Pods.Succeeded, rc.Pods.Pending, rc.Pods.Failed, rc.Pods.Total},
		{"Volume claims", "persistentvolumeclaims", rc.PVCs.Bound, rc.PVCs.Pending, 0, rc.PVCs.Total},
	}
	ui.Grid(c).ColumnTracks(ui.Fixed(140), ui.Fr(1), ui.Fixed(64)).GapX(16).GapY(14).AlignItems(ui.Center).Children(func() {
		for _, r := range rows {
			if r.total == 0 {
				continue
			}
			b := ui.ButtonBase(c.Key(r.label)).Label(r.label).Row().Justify(ui.Start).Cursor(ui.CursorPointer)
			b.Children(func() { ui.Text(c, r.label).FontSize(15).TextColor(p.Text) })
			if b.Clicked() {
				a.setKind(r.open)
			}
			total := float32(r.total)
			ui.Box(c.Key(r.label + ":bar")).Height(8).Radius(4).Background(p.Elevated).Draw(func(pt *ui.Painter, rect ui.Rect) {
				x := rect.X
				for _, seg := range []struct {
					n     int
					color ui.Color
				}{{r.ok, p.Success}, {r.warn, p.Warning}, {r.bad, p.Error}} {
					if seg.n == 0 {
						continue
					}
					w := rect.W * float32(seg.n) / total
					pt.Fill(ui.Rect{X: x, Y: rect.Y, W: w, H: rect.H}, seg.color, 4)
					x += w
				}
			})
			color := p.Text
			if r.bad > 0 {
				color = p.Error
			} else if r.warn > 0 {
				color = p.Warning
			}
			ui.Text(c, fmt.Sprintf("%d/%d", r.ok, r.total)).FontSize(15).FontWeight(600).TextColor(color).TextAlign(ui.End)
		}
	})
}

// homeIssues is the Active issues card.
func (a *App) homeIssues(c *ui.Context, d Dashboard) {
	p := a.pal()
	a.panel(c.Key("issues")).Children(func() {
		ui.Row(c).Padding(14, 20).Gap(10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Text2)
			ui.Text(c, "ACTIVE ISSUES").FontSize(13).FontWeight(600).LetterSpacing(0.6).TextColor(p.Text).Grow(1)
			view := ui.ButtonBase(c.Key("view-all")).Label("View all").Cursor(ui.CursorPointer)
			view.Children(func() { ui.Text(c, "View all").FontSize(14).TextColor(p.AccentText) })
			if view.Clicked() {
				a.tl.filter = filterProblems
				a.setKind(pageTimeline)
			}
			n := len(d.Problems)
			color := p.Success
			if n > 0 {
				color = p.Error
			}
			ui.Text(c, fmt.Sprint(n)).FontSize(13).FontWeight(600).TextColor(color).TextAlign(ui.Center).
				MinWidth(28).Height(28).Radius(14).Padding(5, 8).Background(color.Alpha(0.15))
		})
		if len(d.Problems) == 0 {
			ui.Column(c).Padding(56, 24).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(40, 40).Radius(20).Background(p.Success.Alpha(0.12)).Center().Children(func() {
					ui.Icon(c, lucide.CircleCheck()).FontSize(22).TextColor(p.Success)
				})
				ui.Text(c, "No active issues").FontSize(16).FontWeight(500).TextColor(p.Text)
				ui.Text(c, "No critical or warning issues across the selected scope.").FontSize(14).TextColor(p.Text2).TextAlign(ui.Center)
			})
			return
		}
		ui.Column(c).Padding(8).Children(func() { a.problemList(c, theme.TokensOf(c), d.Problems) })
	})
}

// homeSection is a titled group of cards, two to a row.
func (a *App) homeSection(c *ui.Context, title string, cards func()) {
	p := a.pal()
	ui.Column(c.Key("section:" + title)).Gap(10).Children(func() {
		ui.Text(c, strings.ToUpper(title)).FontSize(13).FontWeight(600).LetterSpacing(0.6).TextColor(p.Text2)
		ui.Grid(c).ColumnTracks(ui.Fr(1).Min(280), ui.Fr(1).Min(280)).Gap(16).AlignItems(ui.Stretch).Children(cards)
	})
}

// homeCard is one Explore or Delivery card: an icon, a title and what it
// says under it, then its body; a click opens where it leads.
func (a *App) homeCard(c *ui.Context, icon *ui.SVG, title, sub string, open func(), body func()) {
	p := a.pal()
	el := ui.ButtonBase(c).Label(title).Column().Gap(12).Padding(16, 20).Radius(14).MinWidth(0).
		Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer).AlignItems(ui.Stretch).Justify(ui.Start)
	if el.Hovered() {
		el.Border(1, p.BorderLight)
	}
	el.Children(func() {
		ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).FontSize(30).TextColor(p.AccentText)
			}
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, title).FontSize(17).FontWeight(600).TextColor(p.Text)
				if sub != "" {
					ui.Text(c, sub).FontSize(14).TextColor(p.Text2)
				}
			})
			ui.Icon(c, lucide.ChevronRight()).FontSize(16).TextColor(p.Text3).AlignSelf(ui.Start)
		})
		body()
	})
	if el.Clicked() {
		open()
	}
}

// homeResourcesCard sums the sidebar's counts by category.
func (a *App) homeResourcesCard(c *ui.Context) {
	p := a.pal()
	type line struct {
		label string
		n     int
	}
	var lines []line
	kinds, crdKinds, crdN := 0, 0, 0
	for _, s := range a.catalog.Sections() {
		n := 0
		for _, it := range s.Items {
			v, ok := a.kindCount(it)
			if !ok || v == 0 {
				continue
			}
			kinds++
			n += v
			if s.CRD {
				crdKinds++
			}
		}
		if s.CRD {
			crdN += n
		} else if n > 0 {
			lines = append(lines, line{s.Title, n})
		}
	}
	if crdKinds > 0 {
		lines = append(lines, line{fmt.Sprintf("Custom resources · %d kinds", crdKinds), crdN})
	}
	sub := fmt.Sprintf("%d kinds installed", kinds)
	if a.shell.counts == nil {
		sub = "Counting…"
	}
	a.homeCard(c.Key("all-resources"), lucide.Boxes(), "All resources", sub, func() { a.openView(viewResources) }, func() {
		ui.Column(c).Gap(6).Children(func() {
			for _, l := range lines {
				ui.Row(c.Key(l.label)).Gap(8).AlignItems(ui.End).Children(func() {
					ui.Text(c, l.label).FontSize(14).TextColor(p.Text).SingleLine()
					ui.Box(c).Grow(1).Height(1).MarginBottom(5).Background(p.Border)
					ui.Text(c, fmt.Sprint(l.n)).FontSize(14).TextColor(p.Text)
				})
			}
			if len(a.shell.countsUnavailable) > 0 {
				ui.Text(c, "Kinds Radar hasn’t loaded yet, or can’t read everywhere, aren’t fully counted.").FontSize(13).TextColor(p.Text3).PaddingTop(4)
			}
		})
	})
}

func (a *App) homeTopologyCard(c *ui.Context, d Dashboard) {
	p := a.pal()
	rc := d.ResourceCounts
	workloads := rc.Deployments.Total + rc.StatefulSets.Total + rc.DaemonSets.Total
	a.homeCard(c.Key("topology"), nil, "Topology", "How the cluster connects", func() { a.setKind(pageTopology) }, func() {
		ui.Row(c).Gap(24).AlignItems(ui.Center).PaddingTop(8).Children(func() {
			stat := func(n int, label string) {
				ui.Column(c).Gap(2).MinWidth(90).Grow(1).Children(func() {
					ui.Text(c, fmt.Sprint(n)).FontSize(26).FontWeight(600).TextColor(p.Text)
					ui.Text(c, label).FontSize(13).TextColor(p.Text2)
				})
			}
			stat(rc.Services, "services")
			stat(workloads, "workloads")
			ui.Box(c).Size(56, 56).Shrink(0).Children(func() { ui.Icon(c, lucide.Network()).FontSize(52).TextColor(p.Info.Alpha(0.8)) })
		})
		if rc.Ingresses > 0 {
			ui.Text(c, fmt.Sprintf("Traffic enters through %s.", plural(rc.Ingresses, "ingress", "ingresses"))).FontSize(14).TextColor(p.Text)
		}
	})
}

func (a *App) homeChangesCard(c *ui.Context, tk *theme.Tokens, d Dashboard) {
	p := a.pal()
	day := 0
	for _, ch := range d.RecentChanges {
		if time.Since(ch.Timestamp) < 24*time.Hour {
			day++
		}
	}
	a.homeCard(c.Key("changes"), lucide.History(), "Recent changes", fmt.Sprintf("%d changes in 24h", day), func() { a.setKind(pageTimeline) }, func() {
		if len(d.RecentChanges) == 0 {
			ui.Text(c, "Radar recorded no changes yet.").FontSize(14).TextColor(p.Text)
			return
		}
		changes := d.RecentChanges
		if len(changes) > 4 {
			changes = changes[:4]
		}
		a.changeList(c, tk, changes)
	})
}

func (a *App) homeHelmCard(c *ui.Context) {
	p := a.pal()
	a.homeCard(c.Key("helm"), lucide.Package(), "Helm", "Releases in this cluster", func() { a.setKind(pageHelm) }, func() {
		ui.Text(c, "See each release’s chart, revision and status, and upgrade or roll it back.").FontSize(14).TextColor(p.Text)
	})
}
