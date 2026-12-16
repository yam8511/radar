package nativeui

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/opencost"
)

const costDescription = "Understand current allocation and find CPU and memory requests worth tuning."

var (
	costIndigo = rgbHex(0x6366f1)
	costAmber  = rgbHex(0xf59e0b)
	costTeal   = rgbHex(0x14b8a6)
	costSeries = []ui.Color{rgbHex(0x3b82f6), rgbHex(0x10b981), rgbHex(0xf97316), rgbHex(0xa855f7), rgbHex(0xec4899),
		rgbHex(0xeab308), rgbHex(0x06b6d4), rgbHex(0x84cc16), rgbHex(0xef4444)}
)

// costPage is the web UI's Cost view: the Overview and the Rightsizing scan.
func (a *App) costPage(c *ui.Context, tk *theme.Tokens) {
	v := a.cost
	ui.Scroll(c.Key("cost-scroll")).Fill().TrackScroll(&v.scroll).Children(func() {
		ui.Column(c).Padding(24).Gap(24).Children(func() {
			if a.costTab == 1 {
				a.rightsizingPage(c, tk)
				return
			}
			s := v.summary
			if s == nil || !s.Available {
				a.costUnavailable(c, tk)
				return
			}
			a.costOverview(c, tk, s)
		})
	})
	if v.help && v.summary != nil {
		a.costHelp(c, tk)
	}
}

func (a *App) costTabs(c *ui.Context) {
	if a.webTabs(c, []webTab{{label: "Overview"}, {label: "Rightsizing"}}, &a.costTab) {
		a.loadPage()
	}
}

func (a *App) costUnavailable(c *ui.Context, tk *theme.Tokens) {
	v := a.cost
	p := a.pal()
	pageHeader(c, tk, "Cost", costDescription, false, nil)
	a.costTabs(c)
	ui.Column(c).MinHeight(256).Center().Gap(12).Children(func() {
		switch {
		case v.summary == nil && v.err == nil:
			feedback.Spin(c, feedback.SpinProps{}, nil)
			ui.Text(c, "Loading cost data…").FontSize(14).TextColor(p.Text2)
			return
		case v.err != nil:
			ui.Box(c).Width(520).Children(func() {
				feedback.Alert(c, "Could not read cost data", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
			})
		case isCostDiscoveryPending(v.summary.Reason) && !v.since.IsZero() && time.Since(v.since) < costDiscoveryGrace:
			feedback.Spin(c, feedback.SpinProps{}, nil)
			ui.Text(c, "Looking for cost data…").FontSize(14).FontWeight(500).TextColor(p.Text)
			ui.Text(c, "Radar is checking OpenCost metrics in a PromQL-compatible backend and a local Kubecost 3 Aggregator. First discovery can take a few seconds.").
				FontSize(12).TextColor(p.Text3).MaxWidth(448).Wrap().TextAlign(ui.Center)
		default:
			ui.Icon(c, lucide.Coins()).FontSize(32).TextColor(p.Text3.Alpha(0.4))
			ui.Text(c, costUnavailableMessage(v.summary.Reason, len(v.summary.NamespaceScope) > 0)).FontSize(14).TextColor(p.Text2).
				MaxWidth(560).Wrap().TextAlign(ui.Center)
		}
		reason := ""
		if v.summary != nil {
			reason = v.summary.Reason
		}
		if v.err != nil || reason == opencost.ReasonNoPrometheus || reason == opencost.ReasonNoCostSource || reason == opencost.ReasonSourceUnavailable {
			if a.secondaryButton(c.Key("check-again"), cond(v.loading, "Checking…", "Check again")) && !v.loading {
				a.loadCost()
			}
		}
		switch reason {
		case opencost.ReasonNoPrometheus, opencost.ReasonNoCostSource, opencost.ReasonSourceUnavailable:
			section, label := costSettingsAction(reason)
			if a.secondaryButton(c.Key("cost-settings"), label) {
				a.openSettings(section)
			}
		}
		back := ui.ButtonBase(c.Key("back-home")).Label("Back to Dashboard").Cursor(ui.CursorPointer)
		back.Children(func() {
			ui.Text(c, "Back to Dashboard").FontSize(12).TextColor(cond(back.Hovered(), p.Text, p.AccentText))
		})
		if back.Clicked() {
			a.setKind(pageHome)
		}
	})
}

func (a *App) costOverview(c *ui.Context, tk *theme.Tokens, s *opencost.CostSummary) {
	v := a.cost
	p := a.pal()
	cur := orDefault(s.Currency, opencost.DefaultCurrency)
	nss := s.Namespaces
	var cpu, mem float64
	hasStorage, hasSystem := false, false
	for _, ns := range nss {
		cpu += ns.CPUCost
		mem += ns.MemoryCost
		hasStorage = hasStorage || (ns.StorageCost != nil && *ns.StorageCost > 0)
		hasSystem = hasSystem || systemCostNamespaces[ns.Name]
	}
	storageUnknown := s.TotalStorageCost == nil
	storage := 0.0
	if s.TotalStorageCost != nil {
		storage = *s.TotalStorageCost
	}
	scoped := len(s.NamespaceScope)
	rate := costRate(cond(s.Source == "kubecost", s.Window, ""))

	// The header.
	ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).Children(func() {
			ui.Icon(c, lucide.Coins()).FontSize(20).TextColor(costIndigo)
			ui.Text(c, "Cost Insights").FontSize(18).FontWeight(600).TextColor(p.Text)
			ui.Text(c, "·").TextColor(p.Text3)
			help := ui.ButtonBase(c.Key("cost-help")).Label("How this works").Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			help.Children(func() {
				col := cond(help.Hovered(), costIndigo, p.Text3)
				ui.Icon(c, lucide.CircleQuestionMark()).FontSize(14).TextColor(col)
				ui.Text(c, "How this works").FontSize(12).TextColor(col)
			})
			if help.Clicked() {
				v.help = true
			}
			if l := clusterConsoleLink(a.context); l != nil && a.OpenURL != nil {
				link := ui.ButtonBase(c.Key("cloud-console")).Label("Cloud console").Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(l.label)
				link.Children(func() {
					col := cond(link.Hovered(), p.AccentText, p.Text3)
					ui.Icon(c, lucide.ExternalLink()).FontSize(14).TextColor(col)
					ui.Text(c, "Cloud console").FontSize(12).TextColor(col)
				})
				if link.Clicked() {
					a.openExternal(l.url)
				}
			}
		})
		ui.Row(c).Gap(8).Padding(4, 10).Radius(6).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Updated "+updatedAgo(v.at)).FontSize(13).TextColor(p.Text2)
			if v.loading {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			} else if a.iconButton(c.Key("cost-refresh"), lucide.RefreshCw(), "Refresh", p.Text2) {
				a.loadCost()
			}
		})
		ui.Column(c).AlignItems(ui.End).Children(func() {
			ui.Text(c, "ALLOCATED WORKLOAD COST").FontSize(10).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
			ui.Row(c).Gap(4).AlignItems(ui.End).Children(func() {
				ui.Text(c, costMonthly(s.TotalHourlyCost, cur)).FontSize(24).FontWeight(700).TextColor(p.Text)
				ui.Text(c, "/mo").FontSize(12).TextColor(p.Text3).PaddingBottom(4)
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, costDaily(s.TotalHourlyCost, cur)).FontSize(14).FontWeight(500).TextColor(p.Text2)
				ui.Text(c, "·").FontSize(10).TextColor(p.Text3)
				ui.Text(c, costPerHour(s.TotalHourlyCost, cur)).FontSize(14).FontWeight(500).TextColor(p.Text2)
			})
			ui.Text(c, cond(s.Source == "kubecost", costFreshness(s.Source, s.Window, s.DataThrough), "projected from "+costFreshness(s.Source, s.Window, ""))).
				FontSize(10).TextColor(p.Text3)
		})
	})
	a.costTabs(c)
	nodes := []opencost.NodeCost{}
	nodeCur := cur
	if v.nodes != nil && v.nodes.Available {
		nodes = v.nodes.Nodes
		nodeCur = orDefault(v.nodes.Currency, cur)
	}
	if scoped > 0 {
		costNote(c, p, fmt.Sprintf("Allocated workload cost, trend, and namespace breakdown are scoped to %s.%s", plural(scoped, "namespace", "namespaces"),
			cond(len(nodes) > 0, " Node costs below remain cluster-wide.", "")))
	}

	// The CPU / memory / storage split.
	costCard(c, p, func() {
		ui.Column(c).Padding(16).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, cond(scoped > 0, "Scoped allocated workload cost", "Allocated workload cost")).FontSize(12).FontWeight(500).TextColor(p.Text2).Grow(1)
				ui.Row(c).Gap(16).Children(func() {
					costLegend(c, p, a.costAccent(), "CPU "+costMonthly(cpu, cur)+"/mo", "")
					costLegend(c, p, costAmber, "Memory "+costMonthly(mem, cur)+"/mo", "")
					switch {
					case storageUnknown:
						costLegend(c, p, costTeal, "Storage unknown", storageUnknownHint)
					case hasStorage:
						costLegend(c, p, costTeal, "Storage "+costMonthly(storage, cur)+"/mo", "")
					}
				})
			})
			total := cpu + mem + storage
			parts := []costPart{{cpu, a.costAccent()}, {mem, costAmber}}
			if hasStorage && !storageUnknown {
				parts = append(parts, costPart{storage, costTeal})
			}
			if total <= 0 {
				parts = []costPart{{1, a.costAccent()}, {1, costAmber}}
			}
			costBar(c, p, 12, 1, parts)
		})
	})

	a.costTrend(c, tk, scoped > 0)

	// The namespace breakdown.
	costCard(c, p, func() {
		ui.Row(c).Padding(12, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.End).Grow(1).Children(func() {
				ui.Text(c, "Namespace Breakdown").FontSize(14).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "projected monthly from "+rate).FontSize(10).TextColor(p.Text3)
			})
			ui.Text(c, fmt.Sprintf("%d namespaces", len(nss))).FontSize(12).TextColor(p.Text3)
		})
		if hasSystem {
			ui.Box(c).Padding(8, 16).Background(p.Elevated.Alpha(0.3)).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, "Rows marked system are usually baseline Kubernetes, cloud-provider, or add-on overhead. Optimize by reviewing enabled add-ons, telemetry, or node count before treating them as application optimization targets.").
					FontSize(12).TextColor(p.Text3).Wrap()
			})
		}
		costGridHeader(c, p, []string{"NAMESPACE", "PROJECTED/MO*", "HOURLY", "CPU / MEMORY", "CPU / MEMORY/MO*"},
			[]string{"", "Projected from " + rate + " — not historical spend", "", "", "Projected monthly CPU and memory allocation from the " + rate})
		maxCost := 0.0
		if len(nss) > 0 {
			maxCost = nss[0].HourlyCost
		}
		for _, ns := range nss {
			a.costNamespaceRow(c, ns, maxCost, hasStorage, cur)
		}
	})

	if len(nodes) > 0 {
		a.costNodeTable(c, nodes, nodeCur)
	}

	ui.Row(c).PaddingBottom(16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("%s · %s · *monthly projections assume %d hrs/mo%s", cur, costFreshness(s.Source, s.Window, s.DataThrough), costHoursPerMonth,
			cond(cur != opencost.DefaultCurrency, " · no conversion", ""))).FontSize(12).TextColor(p.Text3).Grow(1)
		ui.Text(c, costSourceLabel(s.Source)).FontSize(12).FontWeight(500).TextColor(costIndigo)
	})
}

const storageUnknownHint = "Storage cost couldn't be calculated, so totals here leave it out. It needs volume sizes in Prometheus: kube_persistentvolume_capacity_bytes from kube-state-metrics."

func (a *App) costAccent() ui.Color { return a.pal().Accent }

type costPart struct {
	value float64
	color ui.Color
}

// costBar is a rounded bar split by value, as wide as share of its row.
func costBar(c *ui.Context, p *palette, height float32, share float64, parts []costPart) {
	ui.Row(c).Grow(1).Children(func() {
		total := 0.0
		for _, pt := range parts {
			total += pt.value
		}
		ui.Row(c).Height(height).Radius(height / 2).Clip().Background(p.Hover).Grow(float32(math.Max(share, 0.03))).Basis(0).Children(func() {
			for i, pt := range parts {
				if pt.value <= 0 || total <= 0 {
					continue
				}
				ui.Box(c.Key(i)).Height(height).Grow(float32(pt.value / total)).Basis(0).Background(pt.color)
			}
		})
		if share < 1 {
			ui.Box(c).Grow(float32(1 - math.Max(share, 0.03))).Basis(0)
		}
	})
}

func costLegend(c *ui.Context, p *palette, color ui.Color, label, tip string) {
	r := ui.Row(c.Key(label)).Gap(6).AlignItems(ui.Center)
	if tip != "" {
		r.Tooltip(tip)
	}
	r.Children(func() {
		ui.Box(c).Size(10, 10).Radius(2).Background(color)
		ui.Text(c, label).FontSize(12).TextColor(p.Text3)
	})
}

func costCard(c *ui.Context, p *palette, body func()) {
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Surface.Alpha(0.5)).Clip().Children(body)
}

func costNote(c *ui.Context, p *palette, text string) {
	ui.Box(c).Padding(12, 16).Radius(8).Border(1, p.Border).Background(p.Surface.Alpha(0.5)).Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap()
	})
}

// The column widths of the namespace and node grids, as the web UI's
// grid-cols templates: flexible columns grow, fixed ones keep their width.
var (
	costCols = []costCol{{grow: 1, min: 180}, {width: 110, right: true}, {width: 90, right: true}, {grow: 1, min: 160}, {width: 150, right: true}}
	nodeCols = []costCol{{grow: 1, min: 200}, {grow: 1, min: 120}, {width: 110, right: true}, {width: 90, right: true}, {width: 150, right: true}}
)

type costCol struct {
	grow, min, width float32
	right            bool
}

func costCell(c *ui.Context, col costCol, key int, body func()) {
	b := ui.Row(c.Key(key)).AlignItems(ui.Center).MinWidth(0)
	if col.width > 0 {
		b.Width(col.width).Shrink(0)
	} else {
		b.Grow(col.grow).Basis(0).MinWidth(col.min)
	}
	if col.right {
		b.Justify(ui.End)
	}
	b.Children(body)
}

func costGridHeader(c *ui.Context, p *palette, titles, tips []string) {
	cols := costCols
	if titles[0] == "NODE" {
		cols = nodeCols
	}
	ui.Row(c).Padding(8, 16).Gap(8).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		for i, t := range titles {
			costCell(c, cols[i], i, func() {
				txt := ui.Text(c, t).FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
				if tips[i] != "" {
					txt.Tooltip(tips[i])
				}
			})
		}
	})
}

func (a *App) costNamespaceRow(c *ui.Context, ns opencost.NamespaceCost, maxCost float64, hasStorage bool, cur string) {
	v := a.cost
	p := a.pal()
	open := v.open[ns.Name]
	storage := 0.0
	if ns.StorageCost != nil {
		storage = *ns.StorageCost
	}
	row := ui.ButtonBase(c.Key("ns:"+ns.Name)).Label(ns.Name).Row().Padding(10, 16).Gap(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5))
	if row.Hovered() {
		row.Background(p.Hover.Alpha(0.5))
	}
	row.Children(func() {
		costCell(c, costCols[0], 0, func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
				ui.Text(c, ns.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0).Tooltip("Namespace " + ns.Name)
				if systemCostNamespaces[ns.Name] {
					ui.Text(c, "system").FontSize(10).FontWeight(500).TextColor(p.Text3).Padding(2, 6).Radius(4).Background(p.Elevated).
						Tooltip("Usually platform overhead from Kubernetes and cluster add-ons. Review enabled add-ons before treating this as an application optimization target.")
				}
			})
		})
		costCell(c, costCols[1], 1, func() { ui.Text(c, costMonthly(ns.HourlyCost, cur)).FontSize(14).FontWeight(500).TextColor(p.Text) })
		costCell(c, costCols[2], 2, func() { ui.Text(c, costPerHour(ns.HourlyCost, cur)).FontSize(14).TextColor(p.Text2) })
		costCell(c, costCols[3], 3, func() {
			parts := []costPart{{ns.CPUCost, a.costAccent()}, {ns.MemoryCost, costAmber}}
			if hasStorage && storage > 0 {
				parts = append(parts, costPart{storage, costTeal})
			}
			if ns.CPUCost+ns.MemoryCost+storage <= 0 {
				parts = []costPart{{1, a.costAccent()}, {1, costAmber}}
			}
			costBar(c, p, 8, costShare(ns.HourlyCost, maxCost), parts)
		})
		costCell(c, costCols[4], 4, func() {
			text := costMonthly(ns.CPUCost, cur) + " / " + costMonthly(ns.MemoryCost, cur)
			tip := ""
			switch {
			case ns.StorageCost == nil:
				text += " / storage unknown"
				tip = storageUnknownHint
			case hasStorage && storage > 0:
				text += " / " + costMonthly(storage, cur)
			}
			t := ui.Text(c, text).FontSize(11).TextColor(p.Text3)
			if tip != "" {
				t.Tooltip(tip)
			}
		})
	})
	if row.Clicked() {
		v.open[ns.Name] = !open
		if !open {
			a.loadCostWorkloads(ns.Name)
		}
	}
	if !open {
		return
	}
	ui.Column(c.Key("wl:"+ns.Name)).Background(p.Elevated.Alpha(0.3)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.3)).Children(func() {
		if systemCostNamespaces[ns.Name] {
			ui.Box(c).Padding(8, 40).Children(func() {
				ui.Text(c, ns.Name+" is usually baseline cluster overhead: Kubernetes components, cloud-provider agents, and installed add-ons. Optimize by reviewing add-ons, logging, monitoring, or node count rather than deleting system workloads directly.").
					FontSize(12).TextColor(p.Text3).Wrap()
			})
		}
		w, ok := v.workloads[ns.Name]
		switch {
		case v.wlErr[ns.Name] != nil:
			ui.Text(c, "Could not read workload costs: "+v.wlErr[ns.Name].Error()).FontSize(12).TextColor(p.Error).Padding(12, 40)
		case !ok:
			ui.Row(c).Padding(12, 16).Gap(8).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				ui.Text(c, "Loading workloads…").FontSize(12).TextColor(p.Text3)
			})
		case len(w.Workloads) == 0:
			ui.Text(c, "No workload cost data available").FontSize(12).TextColor(p.Text3).Padding(12, 40)
		default:
			wcur := orDefault(w.Currency, cur)
			for _, wl := range w.Workloads {
				a.costWorkloadRow(c, wl, ns.Name, w.Workloads[0].HourlyCost, wcur)
			}
		}
	})
}

func costShare(v, max float64) float64 {
	if max <= 0 {
		return 0
	}
	return math.Min(v/max, 1)
}

func (a *App) costWorkloadRow(c *ui.Context, wl opencost.WorkloadCost, namespace string, maxCost float64, cur string) {
	p := a.pal()
	label := displayCostKind(wl.Kind)
	kind, group, canOpen := costWorkloadRef(wl.Kind)
	canOpen = canOpen && wl.Name != ""
	row := ui.ButtonBase(c.Key("wl:"+wl.Kind+"/"+wl.Name)).Label(wl.Name).Row().Padding(8, 16).Gap(8).AlignItems(ui.Center)
	if canOpen {
		row.Cursor(ui.CursorPointer)
		if row.Hovered() {
			row.Background(p.Hover.Alpha(0.6))
		}
	}
	row.Children(func() {
		costCell(c, costCols[0], 0, func() {
			ui.Row(c).Gap(6).PaddingLeft(20).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, label).FontSize(10).TextColor(p.Text3).Padding(1, 4).Radius(4).Background(p.Surface)
				ui.Text(c, wl.Name).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Tooltip(label + " " + namespace + "/" + wl.Name)
				if wl.Replicas > 1 {
					ui.Text(c, fmt.Sprintf("%dx", wl.Replicas)).FontSize(10).TextColor(p.Text3)
				}
			})
		})
		costCell(c, costCols[1], 1, func() { ui.Text(c, costMonthly(wl.HourlyCost, cur)).FontSize(12).FontWeight(500).TextColor(p.Text2) })
		costCell(c, costCols[2], 2, func() { ui.Text(c, costPerHour(wl.HourlyCost, cur)).FontSize(12).TextColor(p.Text3) })
		costCell(c, costCols[3], 3, func() {
			cpu := 0.5
			if wl.HourlyCost > 0 {
				cpu = wl.CPUCost / wl.HourlyCost
			}
			costBar(c, p, 6, costShare(wl.HourlyCost, maxCost), []costPart{{cpu, a.costAccent()}, {1 - cpu, costAmber}})
		})
		costCell(c, costCols[4], 4, func() {
			ui.Text(c, costMonthly(wl.CPUCost, cur)+" / "+costMonthly(wl.MemoryCost, cur)).FontSize(10).TextColor(p.Text3)
		})
	})
	if canOpen && row.Clicked() {
		a.openRef(kind, group, namespace, wl.Name)
	}
}

func (a *App) costNodeTable(c *ui.Context, nodes []opencost.NodeCost, cur string) {
	p := a.pal()
	total := 0.0
	for _, n := range nodes {
		total += n.HourlyCost
	}
	costCard(c, p, func() {
		ui.Row(c).Padding(12, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Server()).FontSize(16).TextColor(p.Text3)
					ui.Text(c, "Cluster-wide node capacity cost").FontSize(14).FontWeight(600).TextColor(p.Text)
					ui.Text(c, "current pricing").FontSize(10).TextColor(p.Text3)
				})
				ui.Text(c, "Per-machine cloud pricing — namespace costs above show how this capacity is allocated").FontSize(11).TextColor(p.Text3).PaddingLeft(24)
			})
			ui.Column(c).AlignItems(ui.End).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.End).Children(func() {
					ui.Text(c, costMonthly(total, cur)).FontSize(14).FontWeight(600).TextColor(p.Text)
					ui.Text(c, "/mo").FontSize(10).TextColor(p.Text3)
				})
				ui.Text(c, plural(len(nodes), "node", "nodes")+" · current capacity").FontSize(12).TextColor(p.Text3)
			})
		})
		costGridHeader(c, p, []string{"NODE", "INSTANCE TYPE", "PROJECTED/MO*", "HOURLY", "CPU / MEMORY/MO*"},
			[]string{"", "", "Projected from current hourly rate — not historical spend", "", "Projected monthly CPU and memory portions of this node's current price"})
		for _, n := range nodes {
			ui.Row(c.Key("node:"+n.Name)).Padding(10, 16).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
				costCell(c, nodeCols[0], 0, func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
						name := ui.ButtonBase(c.Key("open")).Label(n.Name).Cursor(ui.CursorPointer).MinWidth(0).Tooltip("Open Node " + n.Name)
						name.Children(func() {
							ui.Text(c, n.Name).FontSize(14).FontWeight(500).SingleLine().TextColor(cond(name.Hovered(), p.AccentText, p.Text))
						})
						if name.Clicked() {
							a.openRef("Node", "", "", n.Name)
						}
						if l := nodeConsoleLink(n.ProviderID); l != nil && a.OpenURL != nil && a.iconButton(c.Key("console"), lucide.ExternalLink(), l.label, p.Text3) {
							a.openExternal(l.url)
						}
					})
				})
				costCell(c, nodeCols[1], 1, func() {
					ui.Row(c).Gap(6).MinWidth(0).Children(func() {
						ui.Text(c, orDefault(n.InstanceType, "-")).FontSize(12).TextColor(p.Text2).SingleLine()
						if n.Region != "" {
							ui.Text(c, "("+n.Region+")").FontSize(12).TextColor(p.Text3).SingleLine()
						}
					})
				})
				costCell(c, nodeCols[2], 2, func() { ui.Text(c, costMonthly(n.HourlyCost, cur)).FontSize(14).FontWeight(500).TextColor(p.Text) })
				costCell(c, nodeCols[3], 3, func() { ui.Text(c, costPerHour(n.HourlyCost, cur)).FontSize(14).TextColor(p.Text2) })
				costCell(c, nodeCols[4], 4, func() {
					ui.Text(c, costMonthly(n.CPUCost, cur)+" / "+costMonthly(n.MemoryCost, cur)).FontSize(11).TextColor(p.Text3)
				})
			})
		}
	})
}

// costTrend is the web UI's CostTrendChart: the allocation rate by
// namespace, stacked, over the chosen range.
func (a *App) costTrend(c *ui.Context, tk *theme.Tokens, scoped bool) {
	v := a.cost
	p := a.pal()
	t := v.trend
	if t == nil {
		if v.trendBusy {
			costCard(c, p, func() {
				ui.Row(c).Height(200).Center().Gap(8).Children(func() {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					ui.Text(c, "Loading cost trend…").FontSize(14).TextColor(p.Text3)
				})
			})
		}
		return
	}
	kubecostDown := t.Source == "kubecost" && !t.Available
	withheld := !kubecostDown && !t.Available && (t.Reason == opencost.ReasonPartialData || t.Reason == opencost.ReasonClusterScope)
	if (!t.Available || len(t.Series) == 0) && !kubecostDown && !withheld {
		return
	}
	cur := orDefault(t.Currency, opencost.DefaultCurrency)
	costCard(c, p, func() {
		ui.Row(c).Padding(10, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Children(func() {
				ui.Icon(c, lucide.TrendingUp()).FontSize(16).TextColor(p.Text3)
				ui.Column(c).Children(func() {
					ui.Text(c, "Cost rate trend").FontSize(12).FontWeight(500).TextColor(p.Text2)
					sub := "Historical OpenCost CPU and memory allocation (" + cur + "/hr)"
					if t.Source == "kubecost" {
						sub = "Retained Kubecost namespace cost (" + cur + "/hr)"
					}
					ui.Text(c, sub).FontSize(10).TextColor(p.Text3)
				})
			})
			ui.Row(c).Gap(2).Padding(2).Radius(6).Background(p.Elevated).Children(func() {
				for i, r := range costRanges {
					b := ui.ButtonBase(c.Key(r)).Label(r).Padding(3, 10).Radius(4).Cursor(ui.CursorPointer)
					if i == v.rangeIdx {
						b.Background(p.Surface)
					}
					b.Children(func() {
						ui.Text(c, r).FontSize(11).FontWeight(500).TextColor(cond(i == v.rangeIdx, p.Text, p.Text3))
					})
					if b.Clicked() && i != v.rangeIdx {
						v.rangeIdx = i
						a.loadCostTrend()
					}
				}
			})
		})
		ui.Column(c).Padding(16).MinHeight(300).Children(func() {
			switch {
			case kubecostDown:
				ui.Box(c).MinHeight(268).Center().Children(func() {
					ui.Text(c, kubecostTrendUnavailable(t.Reason, scoped)).FontSize(12).TextColor(p.Text3)
				})
			case withheld:
				ui.Box(c).MinHeight(268).Center().Children(func() {
					ui.Text(c, cond(t.Reason == opencost.ReasonPartialData,
						"The metrics store answered only in part for this range, so cost history is withheld rather than shown too low.",
						"Cost history withheld for this cluster")).FontSize(14).TextColor(p.Text3).MaxWidth(448).Wrap()
				})
			default:
				a.stackedCostChart(c, &v.hover, t.Series, cur, t.WindowStart, t.WindowEnd)
				ui.Row(c).Gap(12).Wrap().PaddingTop(8).Children(func() {
					for i, s := range t.Series {
						costLegend(c, p, costSeries[i%len(costSeries)], s.Namespace, "")
					}
				})
			}
		})
	})
}

func (a *App) stackedCostChart(c *ui.Context, hover *int, series []opencost.CostTrendSeries, cur string, winStart, winEnd int64) {
	p := a.pal()
	tsSet := map[int64]bool{}
	for _, s := range series {
		for _, d := range s.DataPoints {
			tsSet[d.Timestamp] = true
		}
	}
	ts := make([]int64, 0, len(tsSet))
	for t := range tsSet {
		ts = append(ts, t)
	}
	slices.Sort(ts)
	if len(ts) < 2 {
		return
	}
	minTs, maxTs := ts[0], ts[len(ts)-1]
	if winStart > 0 && winStart < minTs {
		minTs = winStart
	}
	if winEnd > maxTs {
		maxTs = winEnd
	}
	lookups := make([]map[int64]float64, len(series))
	stacked := make([][]float64, len(series))
	maxVal := 0.0
	for si, s := range series {
		lookups[si] = map[int64]float64{}
		for _, d := range s.DataPoints {
			lookups[si][d.Timestamp] = d.Value
		}
		stacked[si] = make([]float64, len(ts))
		for ti, t := range ts {
			prev := 0.0
			if si > 0 {
				prev = stacked[si-1][ti]
			}
			stacked[si][ti] = prev + lookups[si][t]
			maxVal = math.Max(maxVal, stacked[si][ti])
		}
	}
	if maxVal == 0 {
		maxVal = 1
	}
	yMax := maxVal * 1.1
	const (
		height = 240
		ml     = 55
		mr     = 15
		mt     = 8
		mb     = 28
	)
	span := float64(maxTs - minTs)
	chart := ui.Box(c.Key("cost-chart")).Height(height).Grow(1)
	chart.Draw(func(pt *ui.Painter, r ui.Rect) {
		pw, ph := r.W-ml-mr, float32(height-mt-mb)
		toX := func(t int64) float32 { return r.X + ml + float32(float64(t-minTs)/span)*pw }
		toY := func(val float64) float32 { return r.Y + mt + ph - float32(val/yMax)*ph }
		for i := 0; i <= 4; i++ {
			y := toY(yMax / 4 * float64(i))
			line := new(ui.Path).MoveTo(r.X+ml, y).LineTo(r.X+r.W-mr, y)
			if i > 0 {
				line.Dash(0, 4, 4)
			}
			pt.StrokePath(line, 1, p.Border.Alpha(0.5))
		}
		for si := range series {
			col := costSeries[si%len(costSeries)]
			area := new(ui.Path)
			top := new(ui.Path)
			for ti, t := range ts {
				x, y := toX(t), toY(stacked[si][ti])
				if ti == 0 {
					area.MoveTo(x, y)
					top.MoveTo(x, y)
				} else {
					area.LineTo(x, y)
					top.LineTo(x, y)
				}
			}
			for ti := len(ts) - 1; ti >= 0; ti-- {
				base := 0.0
				if si > 0 {
					base = stacked[si-1][ti]
				}
				area.LineTo(toX(ts[ti]), toY(base))
			}
			area.Close()
			pt.FillPath(area, col.Alpha(0.2))
			pt.StrokePath(top, 1.5, col)
		}
		if (*hover) >= 0 && (*hover) < len(ts) {
			x := toX(ts[(*hover)])
			pt.StrokePath(new(ui.Path).MoveTo(x, r.Y+mt).LineTo(x, r.Y+mt+ph).Dash(0, 4, 4), 1, p.Text3)
		}
	}).Children(func() {
		for i := 0; i <= 4; i++ {
			val := yMax / 4 * float64(i)
			ui.Text(c.Key(fmt.Sprint("y", i)), formatCostAxis(val, cur)).Font(fontMono).FontSize(10).TextColor(p.Text2).
				Absolute().Left(0).Width(ml - 6).TextAlign(ui.End).Top(mt + (height-mt-mb)*(1-float32(i)/4) - 7)
		}
		for i := 0; i <= 6; i++ {
			t := minTs + int64(span/6*float64(i))
			lbl := ui.Text(c.Key(fmt.Sprint("x", i)), costTickLabel(t, maxTs-minTs)).Font(fontMono).FontSize(10).TextColor(p.Text2).Absolute().Bottom(0)
			switch i {
			case 0:
				lbl.Left(ml)
			case 6:
				lbl.Right(mr)
			default:
				lbl.LeftPercent(float32(i) / 6 * 100).MarginLeft(ml*(1-float32(i)/6*(1+float32(mr)/ml)) - 18)
			}
		}
	})
	if px, _, over := chart.PointerPosition(); over {
		w := chart.Bounds().W - ml - mr
		frac := float64((px - ml) / w)
		at := float64(minTs) + math.Max(0, math.Min(1, frac))*span
		best, bestD := 0, math.Inf(1)
		for i, t := range ts {
			if d := math.Abs(float64(t) - at); d < bestD {
				best, bestD = i, d
			}
		}
		(*hover) = best
	} else {
		(*hover) = -1
	}
	if (*hover) >= 0 {
		t := ts[(*hover)]
		total := 0.0
		lines := []string{time.Unix(t, 0).Local().Format("Jan 2 15:04")}
		for si, s := range series {
			val := lookups[si][t]
			total += val
			lines = append(lines, s.Namespace+": "+costPerHour(val, cur))
		}
		lines = append(lines, "Total: "+costPerHour(total, cur))
		chart.Tooltip(joinLines(lines))
	}
}

func joinLines(l []string) string {
	out := ""
	for i, s := range l {
		if i > 0 {
			out += "\n"
		}
		out += s
	}
	return out
}

func costTickLabel(t, span int64) string {
	d := time.Unix(t, 0).Local()
	if span > 2*86400 {
		return d.Format("Jan 2")
	}
	return d.Format("15:04")
}

func (a *App) costHelp(c *ui.Context, tk *theme.Tokens) {
	v := a.cost
	p := a.pal()
	s := v.summary
	cur := orDefault(s.Currency, opencost.DefaultCurrency)
	rate := costRate(cond(s.Source == "kubecost", s.Window, ""))
	ui.Modal(c.Key("cost-help-dialog"), &v.help, func() {
		ui.Column(c).Width(640).MaxHeight(640).Gap(16).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.CircleQuestionMark()).FontSize(20).TextColor(costIndigo)
				ui.Text(c, "Understanding Cost Data").FontSize(16).FontWeight(600).TextColor(p.Text).Grow(1)
				if a.iconButton(c.Key("close"), lucide.X(), "Close", p.Text2) {
					v.help = false
				}
			})
			ui.Scroll(c.Key("help-body")).Grow(1).MinHeight(0).Children(func() {
				ui.Column(c).Gap(18).Children(func() {
					section := func(title string, paras ...string) {
						ui.Column(c.Key(title)).Gap(6).Children(func() {
							ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
							for _, para := range paras {
								ui.Text(c, para).FontSize(14).TextColor(p.Text2).Wrap()
							}
						})
					}
					section("Where do these costs come from?",
						"Radar reads either OpenCost-compatible metrics from Prometheus or allocation and asset data from a Kubecost 3 Aggregator. This view is currently using "+costSourceLabel(s.Source)+".")
					section("Which currency is shown?",
						"Radar labels these values "+cur+" and does not convert them. Automatic reads currencyCode or DISPLAY_CURRENCY from a cluster-discovered OpenCost installation or any active Kubecost installation, then falls back to USD. A manually configured Prometheus URL disables OpenCost currency detection. Override it in Settings → Cost or, for automation, with --opencost-currency (Helm: cost.currency).")
					section("What do monthly, daily, and hourly cost mean?",
						"OpenCost assigns CPU and memory allocation using the greater of a workload's request or observed use, then applies the node's cloud pricing. Allocation cost is therefore useful for attribution, but it is not a direct measurement of request headroom.",
						"Projected monthly and daily numbers multiply the "+rate+". They are useful for budget impact, but they are not a historical invoice total. Historical spend on application and workload tabs uses the selected range.")
					fresh := "Cost rates and breakdowns are snapshots based on the last 1 hour of data. They update automatically every minute. The trend chart shows historical hourly allocation rate over the selected time range."
					if s.Source == "kubecost" {
						fresh = "Allocation rates use the latest completed Kubecost ETL window and show its data-through time. The cluster trend shows the allocation history Kubecost retained for the selected range; workload and application history are not available through this integration."
					}
					section("How fresh is this data?", fresh,
						"Short-lived spikes or dips may not be reflected in the "+rate+". Projected daily and monthly values are estimates, not invoice totals.")
					section("What are node costs?",
						"Node costs show the hourly price of each machine in your cluster, based on instance type and cloud pricing. This is the total capacity cost — the namespace and workload breakdowns above show how that capacity is allocated across your workloads.")
				})
			})
		})
	})
}
