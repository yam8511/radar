package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/gpus"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/accelerators"
)

// gpusPage is the GPUs workspace (web/src/components/gpus/GPUView.tsx): its
// three tabs over one scrolling body.
func (a *App) gpusPage(c *ui.Context, tk *theme.Tokens) {
	v := a.gpu
	p := a.pal()
	ui.Column(c).Fill().Children(func() {
		ui.Box(c).Shrink(0).PaddingX(20).Background(p.Surface.Alpha(0.6)).Children(func() {
			if a.webTabs(c.Key("gpu-tabs"), a.gpuTabs(), &v.tab) {
				a.gpuShowTab(v.tab)
			}
		})
		ui.Scroll(c.Key(fmt.Sprintf("gpu-scroll-%d", v.tab))).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Padding(12, 20, 24, 20).Gap(20).Children(func() {
				switch v.tab {
				case 1:
					a.gpuDevicesTab(c, tk)
				case 2:
					a.gpuWorkloadsTab(c, tk)
				default:
					a.gpuOverviewTab(c, tk)
				}
			})
		})
	})
}

// gpuTabs badges Devices and Workloads with their open problems, scoped as
// each tab lists them, so a badge never opens onto an empty list.
func (a *App) gpuTabs() []webTab {
	tabs := []webTab{{label: "Overview"}, {label: "Devices"}, {label: "Workloads"}}
	ws := a.gpu.ws
	if a.gpu.tab != 0 || ws == nil || !ws.Discovered {
		return tabs
	}
	prefix := cond(ws.AttentionLowerBound, "≥", "")
	if ws.DeviceAttentionCount > 0 {
		tabs[1].count = prefix + fmt.Sprint(ws.DeviceAttentionCount)
	}
	n := ws.WorkloadAttentionCount
	if len(a.selectedNamespaces()) > 0 {
		n = 0
		if ws.WorkloadsInScope != nil {
			n = ws.WorkloadsInScope.AttentionCount
		}
	}
	if n > 0 {
		tabs[2].count = prefix + fmt.Sprint(n)
	}
	return tabs
}

func gpuHeading(c *ui.Context, p *palette, title string, at time.Time, sub func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(p.Text)
			sub()
		})
		if !at.IsZero() {
			ui.Text(c, "Updated "+updatedAgo(at)).FontSize(12).TextColor(p.Text3).Shrink(0)
		}
	})
}

func gpuNotice(c *ui.Context, p *palette, text string) {
	ui.Row(c).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Text3).MarginTop(2)
		ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0)
	})
}

// gpuRefreshFailed says a refresh failed while older data stays on screen.
func gpuRefreshFailed(c *ui.Context, p *palette, err error) {
	if err == nil {
		return
	}
	ui.Row(c).Gap(6).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning)
		ui.Text(c, "Couldn't refresh: "+err.Error()+". Showing the last successful result.").FontSize(12).TextColor(p.Text2).Wrap()
	})
}

func gpuEmptyState(c *ui.Context, p *palette, loading bool, title, detail string, action func()) {
	ui.Column(c).MinHeight(320).Center().Padding(24).Children(func() {
		ui.Column(c).MaxWidth(448).AlignItems(ui.Center).Gap(4).Children(func() {
			if loading {
				feedback.Spin(c, feedback.SpinProps{}, nil)
			} else {
				ui.Icon(c, lucide.Cpu()).FontSize(36).TextColor(p.Text3.Alpha(0.5))
			}
			ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text).MarginTop(8)
			ui.Text(c, detail).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).Selectable()
			if action != nil {
				ui.Row(c).MarginTop(12).Children(action)
			}
		})
	})
}

// gpuLoadError is the web UI's LoadErrorState, with its retry.
func (a *App) gpuLoadError(c *ui.Context, title string, err error, retry func()) {
	gpuEmptyState(c, a.pal(), false, title, err.Error(), func() {
		if a.brandButton(c.Key("gpu-retry"), "Retry") {
			retry()
		}
	})
}

func gpuSkeleton(c *ui.Context, p *palette) {
	ui.Column(c).Gap(12).Children(func() {
		for i := range 3 {
			ui.Box(c.Key(i)).Height(56).Radius(12).Border(1, p.Border).Background(p.Surface)
		}
	})
}

// gpuBadge is a badge with an optional leading icon, in the status colors.
func gpuBadge(c *ui.Context, icon *ui.SVG, label string, tone Tone) ui.Element {
	if icon == nil {
		return webBadge(c, label, tone)
	}
	dark := theme.TokensOf(c).Dark
	p := paletteFor(dark)
	colors := badgeColors{p.Elevated, p.Text2, p.Border}
	if b, ok := statusBadges[tone]; ok {
		colors = b[cond(dark, 1, 0)]
	}
	return ui.Row(c).Gap(4).AlignItems(ui.Center).Padding(2, 8).Radius(6).Background(colors.bg).Border(0.5, colors.border).Shrink(0).Children(func() {
		ui.Icon(c, icon).FontSize(12).TextColor(colors.fg)
		ui.Text(c, label).FontSize(12).FontWeight(500).LineHeight(20.0 / 12).TextColor(colors.fg).SingleLine()
	})
}

func gpuSharingBadge(c *ui.Context, mode accelerators.SharingMode, factor int, mig string) {
	label, tip, _ := sharingBadge(mode, factor, mig)
	if label == "" {
		return
	}
	webBadge(c, label, ToneNeutral).Tooltip(tip)
}

func gpuLink(c *ui.Context, p *palette, key, label string, strong bool, arrow bool) bool {
	b := ui.ButtonBase(c.Key(key)).Label(label).Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0)
	b.Children(func() {
		color := cond(strong, p.AccentText, p.Text2)
		if b.Hovered() {
			color = p.Accent
		}
		ui.Text(c, label).FontSize(12).FontWeight(cond(strong, 500, 400)).TextColor(color)
		if arrow {
			ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(color)
		}
	})
	return b.Clicked()
}

type gpuPart struct {
	share float64
	color ui.Color
}

func gpuBar(c *ui.Context, p *palette, height float32, parts []gpuPart, dashed bool) {
	if dashed {
		ui.Box(c).Height(height).Grow(1).Radius(height/2).Border(1, p.Border)
		return
	}
	ui.Row(c).Height(height).Grow(1).Radius(height/2).Clip().Background(p.Elevated).Border(1, p.BorderSubtle).Children(func() {
		rest := 1.0
		for i, part := range parts {
			if part.share <= 0 {
				continue
			}
			ui.Box(c.Key(i)).Grow(float32(part.share)).Basis(0).Height(height).Background(part.color)
			rest -= part.share
		}
		if rest > 0.0001 {
			ui.Box(c.Key("rest")).Grow(float32(rest)).Basis(0)
		}
	})
}

// ---- Overview ------------------------------------------------------------

func (a *App) gpuOverviewTab(c *ui.Context, tk *theme.Tokens) {
	v := a.gpu
	p := a.pal()
	ws := v.ws
	switch {
	case ws == nil && v.wsErr != nil:
		a.gpuLoadError(c, "Could not load GPUs workspace", v.wsErr, a.loadGPUWorkspace)
		return
	case ws == nil:
		gpuSkeleton(c, p)
		return
	case !ws.Discovered:
		gpuRefreshFailed(c, p, v.wsErr)
		unresolved := ws.UnresolvedDemand || ws.Waiting.UnscheduledGPUPods.Certainty == accelerators.CertaintyLowerBound ||
			(ws.Waiting.KueueAwaitingWorkloads != nil && ws.Waiting.KueueAwaitingWorkloads.Certainty == accelerators.CertaintyLowerBound)
		title, detail := gpuUndiscovered(ws.Coverage, unresolved)
		gpuEmptyState(c, p, title == "Loading GPU inventory", title, detail, nil)
		return
	}
	nodesState := covState(ws.Coverage, "nodes")
	podsState := covState(ws.Coverage, "pods")
	slicesState := covState(ws.Coverage, "resourceSlices")
	nodesDenied := nodesState == integration.KindCoverageDenied
	nodesIncomplete := nodesState != "" && nodesState != integration.KindCoverageFull
	podsIncomplete := podsState != "" && podsState != integration.KindCoverageFull
	slicesIncomplete := slicesState != "" && slicesState != integration.KindCoverageFull && slicesState != integration.KindCoverageNotInstalled
	hasGPUClasses := false
	for _, cl := range ws.Classes {
		hasGPUClasses = hasGPUClasses || cl.Family == accelerators.FamilyGPU
	}
	scope := "all namespaces"
	if nss := a.selectedNamespaces(); len(nss) > 0 {
		scope = strings.Join(nss, ", ")
	}
	gpuHeading(c, p, "GPUs", v.wsAt, func() {
		ui.Row(c).Gap(8).Wrap().Children(func() {
			supply := cond(nodesIncomplete || podsIncomplete || slicesIncomplete || ws.AttentionLowerBound, "readable cluster scope", "whole cluster")
			ui.Row(c).Gap(4).Children(func() {
				ui.Text(c, "Supply & Attention: "+supply+" · Holders & Workloads:").FontSize(12).TextColor(p.Text3)
				ui.Text(c, scope).FontSize(12).TextColor(p.Text2)
			})
			if ws.ForcedNamespace != "" {
				ui.Text(c, "· Pinned to namespace "+ws.ForcedNamespace).FontSize(12).TextColor(p.Text3)
			}
		})
	})
	gpuRefreshFailed(c, p, v.wsErr)
	podsCov := coverageLabel(covOf(ws.Coverage, "pods"))
	switch {
	case nodesDenied:
		gpuNotice(c, p, "You don't have access to list Nodes, so cluster GPU supply is unknown. Shown below are accelerator requests from Pods you can read.")
	case podsIncomplete:
		gpuNotice(c, p, fmt.Sprintf("Pod visibility is limited (%s), so Requested counts are lower bounds or unavailable.", podsCov))
	}
	if !nodesDenied && slicesIncomplete && hasGPUClasses {
		gpuNotice(c, p, fmt.Sprintf("DRA ResourceSlices visibility is limited (%s), so DRA GPU supply may be incomplete.", coverageLabel(covOf(ws.Coverage, "resourceSlices"))))
	}
	pending := a.gpuPendingDemand(ws, podsCov)
	if !hasGPUClasses {
		a.gpuDemandOnlyNotice(c, ws, slicesIncomplete, pending)
	}
	if len(ws.Classes) == 0 {
		a.gpuStackStrip(c, ws, true)
	} else {
		a.gpuAllocationCard(c, ws, pending)
	}
	ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { a.gpuAttentionCard(c, ws) })
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { a.gpuHoldersCard(c, ws) })
	})
	a.gpuHAMiCard(c, ws)
}

// gpuPendingDemand is the pending-demand badge, or nil when there is none
// to show.
func (a *App) gpuPendingDemand(ws *gpuWorkspace, podsCov string) func(c *ui.Context) {
	p := a.pal()
	pods := ws.Waiting.UnscheduledGPUPods
	n, known := factValue(pods)
	switch {
	case known && n > 0:
		var parts []string
		pre := boundPrefix(pods)
		byKey := ws.Waiting.UnscheduledRequestsByKey
		for i, r := range byKey {
			if i == 2 {
				break
			}
			parts = append(parts, pre+gpuNum(r.Quantity)+" "+r.ResourceKey)
		}
		summary := strings.Join(parts, ", ")
		if len(byKey) > 2 {
			summary += fmt.Sprintf(" +%d more", len(byKey)-2)
		}
		return func(c *ui.Context) {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(p.Accent)
				ui.Text(c, pre+gpuNum(n)+" "+cond(n == 1, "GPU pod", "GPU pods")+" pending").FontSize(14).FontWeight(500).TextColor(p.AccentText)
				if summary != "" {
					ui.Text(c, "("+summary+")").FontSize(12).TextColor(p.Text3)
				}
			}).Tooltip("Unscheduled, ungated, non-DaemonSet GPU Pods. Requested quantities are grouped by Kubernetes resource key so distinct scheduler units (e.g. nvidia.com/gpu, MIG, amd.com/gpu, Intel) are never combined; Kueue pre-Pod queues live in Capacity.")
		}
	case pods.Certainty == accelerators.CertaintyLowerBound && known && n == 0:
		return func(c *ui.Context) {
			ui.Text(c, "No pending GPU pods seen ≥").FontSize(12).TextColor(p.Text3).
				Tooltip("No pending GPU Pods confirmed; Pod, DRA ResourceClaim, or unallocated DRA claim visibility is incomplete.")
		}
	case pods.Certainty == accelerators.CertaintyUnknown:
		return func(c *ui.Context) {
			ui.Text(c, "Pending demand unavailable ?").FontSize(12).TextColor(p.Text3).
				Tooltip(fmt.Sprintf("Unscheduled GPU Pod count unavailable (%s).", cond(podsCov != "", podsCov, "limited Pod access")))
		}
	}
	return nil
}

func (a *App) gpuDemandOnlyNotice(c *ui.Context, ws *gpuWorkspace, slicesIncomplete bool, pending func(*ui.Context)) {
	p := a.pal()
	var srcs []string
	for _, s := range ws.DiscoverySources {
		srcs = append(srcs, cond(gpuDiscoveryLabels[s] != "", gpuDiscoveryLabels[s], string(s)))
	}
	nodes := covOf(ws.Coverage, "nodes")
	var why string
	switch {
	case nodes != nil && nodes.State != "" && nodes.State != integration.KindCoverageFull:
		why = fmt.Sprintf("but node inventory is %s so allocatable GPU supply cannot be verified.", coverageLabel(nodes))
	case slicesIncomplete:
		why = fmt.Sprintf("but no nodes advertise extended GPU resources and DRA ResourceSlices visibility is %s, so DRA supply cannot be verified.", coverageLabel(covOf(ws.Coverage, "resourceSlices")))
	case ws.PhysicalInventory.Total.Certainty != accelerators.CertaintyExact:
		why = "but allocatable GPU supply cannot be verified with current cluster coverage."
	default:
		why = "but no nodes currently advertise allocatable GPU inventory."
	}
	ui.Row(c).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Text3).MarginTop(2)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, "GPU demand was detected ("+strings.Join(srcs, ", ")+"), "+why).FontSize(14).TextColor(p.Text2).Wrap()
			if len(ws.Classes) == 0 {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					if pending != nil {
						pending(c)
					}
					ui.Box(c).Grow(1)
					a.gpuPrometheus(c, ws)
				})
			}
		})
	})
}

func (a *App) gpuPrometheus(c *ui.Context, ws *gpuWorkspace) {
	pr := ws.Prometheus
	if pr == nil {
		return
	}
	p := a.pal()
	state := "not connected"
	switch pr.State {
	case "connected":
		state = "connected"
	case "configured_failed":
		state = "unreachable"
	case "unknown":
		state = "unverified"
	}
	tip := pr.Detail
	if tip == "" {
		tip = "Radar shows Kubernetes allocation here; live DCGM Exporter GPU utilization is not queried in this view yet."
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Prometheus: ").FontSize(12).TextColor(p.Text3)
			ui.Text(c, state).FontSize(12).TextColor(p.Text2)
			ui.Icon(c, lucide.Info()).FontSize(12).TextColor(p.Text3)
		}).Tooltip(tip)
		if pr.State == "configured_failed" && gpuLink(c, p, "gpu-prom-settings", "Settings", true, false) {
			a.openSettings(settingsMetrics)
		}
	})
}

func (a *App) gpuAllocationCard(c *ui.Context, ws *gpuWorkspace, pending func(*ui.Context)) {
	v := a.gpu
	p := a.pal()
	nodesState := covState(ws.Coverage, "nodes")
	nodesDenied := nodesState == integration.KindCoverageDenied
	nodesIncomplete := nodesState != "" && nodesState != integration.KindCoverageFull
	podsIncomplete := covState(ws.Coverage, "pods") != "" && covState(ws.Coverage, "pods") != integration.KindCoverageFull
	podsCov := coverageLabel(covOf(ws.Coverage, "pods"))
	critical := false
	for _, it := range ws.Attention {
		critical = critical || it.Severity == "critical"
	}
	primary, own := gpuPrimaryClasses(ws.Classes)
	s := summarizeGPUs(primary)
	dot := func(color ui.Color) { ui.Box(c).Size(8, 8).Radius(4).Background(color) }
	sep := func() { ui.Text(c, "·").FontSize(14).TextColor(p.Text3) }
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
		ui.Row(c).Padding(12, 16).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
				if s.allocatable == nil {
					ui.Text(c, "Accelerator inventory").FontSize(14).FontWeight(600).TextColor(p.Text)
				} else {
					n := *s.allocatable
					noun := cond(s.allExclusive, cond(n == 1, "whole GPU", "whole GPUs"), cond(n == 1, "GPU unit", "GPU units"))
					ui.Text(c, cond(s.allocLowerBound, "≥", "")+gpuNum(n)+" "+noun).FontSize(14).FontWeight(600).TextColor(p.Text).
						Tooltip(cond(s.allExclusive, "Confirmed exclusive whole GPUs advertised across readable GPU nodes.",
							"Scheduler-visible GPU units (*/gpu); sharing mode is unconfirmed on one or more nodes."))
					sep()
					if s.requested != nil {
						tip := "Requested counts come from bound Pod resource requests, not measured GPU utilization."
						if s.excessRequested > 0 {
							tip = fmt.Sprintf("Requested counts come from bound Pod requests, not measured GPU utilization. Includes %s%s requested beyond what their nodes currently advertise.", cond(s.excessLowerBound, "at least ", ""), gpuNum(s.excessRequested))
						}
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							dot(p.Accent)
							ui.Text(c, cond(s.reqLowerBound, "≥", "")+gpuNum(*s.requested)+" requested").FontSize(14).TextColor(p.Text)
							if s.excessRequested > 0 {
								ui.Text(c, "("+cond(s.excessLowerBound, "≥", "")+gpuNum(s.excessRequested)+" above node allocatable)").FontSize(12).TextColor(p.Text3)
							}
						}).Tooltip(tip)
					} else {
						ui.Text(c, "requests unavailable ?").FontSize(12).TextColor(p.Text3).Tooltip(cond(podsIncomplete,
							"Bound Pod request totals unavailable (Pod visibility is "+podsCov+").",
							"Bound Pod request totals unavailable with current cluster coverage."))
					}
					switch {
					case s.unallocated != nil:
						sep()
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							dot(p.Border)
							ui.Text(c, gpuNum(*s.unallocated)+" unallocated").FontSize(14).TextColor(p.Text2)
						}).Tooltip("Advertised allocatable GPUs minus bound requests on Ready, schedulable nodes. Free GPUs may be spread across nodes (largest single-node block may be smaller), and placement still depends on taints and selectors.")
						if s.unavailableUnallocated > 0 {
							sep()
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Box(c).Size(8, 8).Radius(4).Background(p.Warning.Alpha(0.3)).Border(1, p.Warning.Alpha(0.6))
								ui.Text(c, gpuNum(s.unavailableUnallocated)+" on cordoned/NotReady nodes").FontSize(12).TextColor(p.Text3)
							}).Tooltip("Unrequested GPUs on cordoned or NotReady nodes; excluded from schedulable unallocated headroom.")
						}
					case s.requested != nil:
						sep()
						ui.Text(c, "unallocated unavailable ?").FontSize(12).TextColor(p.Text3).Tooltip(cond(podsIncomplete,
							"Unallocated count unavailable because Pod visibility is limited ("+podsCov+").",
							"Unallocated count unavailable with current cluster coverage."))
					}
				}
				if pending != nil {
					sep()
					pending(c)
				}
			})
			if ws.AttentionTotal > 0 {
				gpuBadge(c, lucide.TriangleAlert(), cond(ws.AttentionLowerBound, "≥", "")+fmt.Sprint(ws.AttentionTotal)+" "+pluralWordN(ws.AttentionTotal, "issue", "issues"), cond(critical, ToneUnhealthy, ToneDegraded))
			}
			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "Kubernetes allocation").FontSize(12).TextColor(p.Text3)
				ui.Icon(c, lucide.Info()).FontSize(14).TextColor(p.Text3)
			}).Tooltip(cond(nodesIncomplete,
				"Supply covers readable cluster nodes. Requested counts are from bound Pod requests, not measured GPU utilization. Click any class to inspect its devices.",
				"Supply is cluster-wide. Requested counts are from bound Pod requests, not measured GPU utilization. Click any class to inspect its devices."))
		})
		const preview = 6
		total := len(primary) + len(own)
		showSeparate := len(primary) > 0 && s.allocatable != nil
		separate := func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(0, 10, 4, 10).Children(func() {
				ui.Text(c, "SEPARATE UNITS · EXCLUDED FROM HEADLINE").FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
				ui.Icon(c, lucide.Info()).FontSize(12).TextColor(p.Text3)
			}).Tooltip("MIG slices, shared virtual GPUs, DRA devices, unconfirmed-sharing classes alongside exclusive GPUs, and non-GPU accelerators (Neuron, TPU, Gaudi) stay in their own units and never feed whole-GPU totals.")
		}
		row := func(cl gpus.AcceleratorClass, whole bool) {
			a.gpuClassRow(c, ws, cl, whole, nodesDenied, podsIncomplete, podsCov)
		}
		ui.Column(c).Padding(6, 8).Children(func() {
			shown := 0
			for _, cl := range primary {
				if shown >= preview && !v.classesExpanded {
					break
				}
				row(cl, true)
				shown++
			}
			headerDone := false
			for _, cl := range own {
				if shown >= preview && !v.classesExpanded {
					break
				}
				if !headerDone && showSeparate {
					ui.Box(c).Height(8)
					separate()
				}
				headerDone = true
				row(cl, false)
				shown++
			}
			if total > preview {
				label := fmt.Sprintf("Show all %d accelerator classes (%d more)", total, total-preview)
				if v.classesExpanded {
					label = fmt.Sprintf("Show top %d", preview)
				}
				b := ui.ButtonBase(c.Key("gpu-classes-more")).Label(label).Row().Gap(6).Padding(6, 10).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				b.Children(func() {
					ui.Icon(c, cond(v.classesExpanded, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.AccentText)
					ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText)
				})
				if b.Clicked() {
					v.classesExpanded = !v.classesExpanded
				}
			}
		})
		a.gpuStackStrip(c, ws, false)
		ui.Row(c).Padding(8, 16).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			gpuPhysicalInventory(c, p, ws.PhysicalInventory)
			ui.Box(c).Grow(1)
			a.gpuPrometheus(c, ws)
		})
	})
}

func (a *App) gpuClassRow(c *ui.Context, ws *gpuWorkspace, cl gpus.AcceleratorClass, whole, nodesDenied, podsIncomplete bool, podsCov string) {
	p := a.pal()
	r := deriveClassRow(cl, nodesDenied, podsIncomplete, podsCov)
	b := ui.ButtonBase(c.Key("gpu-class-"+cl.ID)).Label(cl.Product).Column().AlignItems(ui.Stretch).Gap(6).Padding(8, 10).Radius(6).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, cl.Product).FontSize(14).FontWeight(500).TextColor(cond(b.Hovered(), p.Accent, p.Text)).SingleLine().
						Tooltip("Resource key: " + cl.ResourceKey)
					gpuSharingBadge(c, cl.Sharing, cl.SharingFactor, cl.MIGProfile)
				})
				ui.Row(c).Gap(6).MarginTop(2).Children(func() {
					ui.Text(c, cl.ResourceKey).Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine()
					if cl.Sharing != accelerators.SharingDRA && cl.Nodes.Value != nil && *cl.Nodes.Value == 1 && cl.SingleNodeName != "" && !nodesDenied {
						ui.Text(c, "· "+cl.SingleNodeName).FontSize(11).TextColor(p.Text3).SingleLine().
							Tooltip("Single-node class on " + cl.SingleNodeName + " — click to open Node")
					}
				})
			})
			ui.Row(c).Grow(1.4).Basis(0).MinWidth(170).AlignItems(ui.Center).Children(func() {
				switch {
				case r.hasBar:
					gpuBar(c, p, 10, []gpuPart{
						{share: r.pct, color: cond(whole, p.Accent, p.Text3.Alpha(0.65))},
						{share: r.unavailablePct, color: p.Warning.Alpha(0.35)},
					}, false)
				case r.knownZero:
					gpuBar(c, p, 10, nil, false)
				default:
					gpuBar(c, p, 10, nil, true)
				}
			}).Tooltip(r.title)
			ui.Row(c).Width(240).Shrink(0).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
					mono := func(s string, bold bool) {
						ui.Text(c, s).Font(fontMono).FontSize(12).FontWeight(cond(bold, 600, 400)).TextColor(p.Text)
					}
					small := func(s string) { ui.Text(c, s).FontSize(11).TextColor(p.Text3) }
					switch {
					case r.verified:
						mono(r.numerator, true)
						ui.Text(c, "/").Font(fontMono).FontSize(12).TextColor(p.Text3)
						mono(r.allocDisplay, false)
						small(r.unitLabel)
					case r.req != nil && r.alloc != nil:
						mono(r.reqDisplay, true)
						small("req ·")
						mono(r.allocDisplay, false)
						small("alloc " + r.unitLabel)
					case r.req != nil:
						mono(r.reqDisplay, true)
						small("req " + r.unitLabel)
					case r.alloc != nil:
						mono(r.allocDisplay, false)
						small(cond(cl.Sharing == accelerators.SharingDRA, "adv ", "alloc ") + r.unitLabel)
					default:
						mono("—", false)
					}
					if cl.Allocatable.Certainty != accelerators.CertaintyExact || cl.Requested.Certainty != accelerators.CertaintyExact {
						glyph := cond(cl.Allocatable.Certainty == accelerators.CertaintyUnknown || cl.Requested.Certainty == accelerators.CertaintyUnknown, "?", "≥")
						ui.Text(c, glyph).FontSize(11).TextColor(p.Text3).Tooltip(r.title)
					}
				})
				ui.Text(c, r.nodesText).FontSize(12).TextColor(p.Text3).MinWidth(54).TextAlign(ui.End)
			})
		})
		a.gpuClassBadges(c, ws, cl, r)
	})
	if b.Clicked() {
		a.gpuOpenClass(ws, cl)
	}
}

func (a *App) gpuClassBadges(c *ui.Context, ws *gpuWorkspace, cl gpus.AcceleratorClass, r gpuClassRow) {
	if cl.AttentionCount == 0 && r.excess == 0 && r.fragmentedMax == 0 && cl.UnavailableUnallocated == 0 &&
		cl.NotAllocatable == 0 && cl.TaintedCount == 0 && !cl.PoolIncomplete && !cl.PoolDuplicate {
		return
	}
	ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
		if cl.AttentionCount > 0 {
			label := fmt.Sprint(cl.AttentionCount) + " " + pluralWordN(cl.AttentionCount, "issue", "issues")
			el := gpuBadge(c, lucide.TriangleAlert(), cond(ws.AttentionLowerBound, "≥", "")+label, ToneDegraded)
			if ws.AttentionLowerBound {
				el.Tooltip("At least this many GPU issues observed for this class; cluster visibility is partial.")
			}
		}
		if r.excess > 0 {
			webBadge(c, cond(r.excessLowerBound, "≥", "")+gpuNum(r.excess)+" above node allocatable", ToneDegraded).
				Tooltip(fmt.Sprintf("%s%s bound %s requested beyond what their nodes currently advertise (%s requested total).", cond(r.excessLowerBound, "At least ", ""), gpuNum(r.excess), r.unitLabel, r.reqDisplay))
		}
		if cl.UnavailableUnallocated > 0 {
			webBadge(c, gpuNum(cl.UnavailableUnallocated)+" cordoned/NotReady", ToneDegraded).
				Tooltip("Unrequested units on cordoned, NotReady, or unknown-readiness nodes; excluded from schedulable unallocated headroom.")
		}
		if cl.PoolDuplicate {
			webBadge(c, "Duplicate device names", ToneDegraded).
				Tooltip("DRA pool declares duplicate device names in its winning generation — Kubernetes rejects allocation from that pool until the duplicate names are resolved.")
		}
		if cl.NotAllocatable > 0 {
			webBadge(c, fmt.Sprintf("%d %s not allocatable", cl.NotAllocatable, r.notAllocLabel), ToneNeutral).
				Tooltip("Node capacity minus allocatable for this class. May reflect device-plugin reserve, unready plugin, or reconfiguration — not by itself a hardware fault.")
		}
		if r.fragmentedMax > 0 {
			webBadge(c, "up to "+gpuNum(r.fragmentedMax)+" free/node", ToneNeutral).
				Tooltip(fmt.Sprintf("Free %s are split across nodes; the most free on any single Ready, schedulable node is %s. Placement still depends on taints and selectors.", r.unitLabel, gpuNum(r.fragmentedMax)))
		}
		if cl.TaintedCount > 0 {
			if cl.Unquantified {
				tip := "Advertised dynamic DRA partition placements carrying NoSchedule or NoExecute device taints (dynamic placements can overlap on one physical GPU, so total allocatable devices stays unknown). Claims with matching tolerations may still schedule."
				if cl.Unit == accelerators.UnitMIGSlice {
					tip = "Advertised dynamic DRA MIG placements carrying NoSchedule or NoExecute device taints (dynamic placements can overlap on one physical GPU, so total allocatable MIG slices stays unknown). Claims with matching tolerations may still schedule."
				}
				webBadge(c, fmt.Sprintf("%d tainted advertised %s", cl.TaintedCount, pluralWordN(int(cl.TaintedCount), "placement", "placements")), ToneNeutral).Tooltip(tip)
			} else {
				webBadge(c, fmt.Sprintf("%d with blocking slice %s", cl.TaintedCount, pluralWordN(int(cl.TaintedCount), "taint", "taints")), ToneNeutral).
					Tooltip("Advertised DRA devices carrying NoSchedule or NoExecute device taints. Claims with matching tolerations may still schedule.")
			}
		}
		if !cl.PoolDuplicate && cl.PoolIncomplete {
			webBadge(c, "Pool publishing", ToneNeutral).
				Tooltip("DRA pool publication is incomplete — Kubernetes withholds allocation from that pool until all ResourceSlices in the pool publish.")
		}
	})
}

func gpuPhysicalInventory(c *ui.Context, p *palette, inv gpus.PhysicalGPUInventory) {
	if inv.ObservedGPUNodes == nil || *inv.ObservedGPUNodes == 0 {
		return
	}
	observed := *inv.ObservedGPUNodes
	provable := 0
	if inv.ProvableNodes != nil {
		provable = *inv.ProvableNodes
	}
	nodes := fmt.Sprintf("%d %s", observed, pluralWordN(observed, "node", "nodes"))
	n, ok := factValue(inv.Total)
	if !ok {
		ui.Text(c, "Physical GPU count unconfirmed across "+nodes+" ?").FontSize(12).TextColor(p.Text3).
			Tooltip("Node labels do not declare physical card counts (e.g. nvidia.com/gpu.count), so scheduler units are shown per class without assuming physical cards.")
		return
	}
	lower := inv.Total.Certainty != accelerators.CertaintyExact
	row := ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
		ui.Text(c, cond(lower, "≥", "")+gpuNum(n)).Font(fontMono).FontSize(12).TextColor(p.Text)
		ui.Text(c, cond(n == 1, "physical GPU", "physical GPUs")+" on "+nodes).FontSize(12).TextColor(p.Text2)
	})
	if lower {
		row.Tooltip(fmt.Sprintf("Provable on %d of %d GPU nodes; %d lack physical card count labels.", provable, observed, max(0, observed-provable)))
	}
}

// gpuStackStrip is the GPU software DaemonSets (GPUStackStrip).
func (a *App) gpuStackStrip(c *ui.Context, ws *gpuWorkspace, standalone bool) {
	cov := covOf(ws.Coverage, "daemonSets")
	if ws.Stack == nil && cov == nil {
		return
	}
	p := a.pal()
	box := ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).Padding(8, 16)
	if standalone {
		box.Radius(12).Border(1, p.Border).Background(p.Surface)
	} else {
		box.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
	}
	state := ""
	if cov != nil {
		state = cov.State
	}
	box.Children(func() {
		ui.Text(c, "GPU software").FontSize(12).FontWeight(500).TextColor(p.Text3)
		switch {
		case state == integration.KindCoverageDenied:
			ui.Text(c, "unavailable (list DaemonSets denied)").FontSize(12).TextColor(p.Text3)
			return
		case state != "" && state != integration.KindCoverageFull && state != integration.KindCoveragePartial:
			ui.Text(c, coverageLabel(cov)).FontSize(12).TextColor(p.Text3)
			return
		case ws.Stack == nil:
			return
		case len(*ws.Stack) == 0:
			if state == integration.KindCoveragePartial {
				ui.Text(c, "none recognized in readable namespaces").FontSize(12).TextColor(p.Text3)
			} else {
				ui.Text(c, "none recognized").FontSize(12).TextColor(p.Text3).
					Tooltip("No recognized NVIDIA, AMD, AWS Neuron, or Intel Gaudi DaemonSets found. The node image or cloud provider may manage them.")
			}
			return
		}
		for _, s := range *ws.Stack {
			a.gpuStackItem(c, p, s)
		}
		if state == integration.KindCoveragePartial {
			ui.Text(c, "≥").FontSize(12).TextColor(p.Text3).
				Tooltip("DaemonSet visibility is limited (" + coverageLabel(cov) + "); some GPU software components may be hidden.")
		}
	})
}

func (a *App) gpuStackItem(c *ui.Context, p *palette, s gpus.StackComponent) {
	var ds *gpus.StackComponentRef
	for i := range s.DaemonSets {
		if !s.DaemonSets[i].ReadOnly {
			ds = &s.DaemonSets[i]
			break
		}
	}
	if ds == nil && len(s.DaemonSets) > 0 {
		ds = &s.DaemonSets[0]
	}
	degraded := s.Ready < s.Desired
	var list []string
	for _, d := range s.DaemonSets {
		list = append(list, d.Namespace+"/"+d.Name)
	}
	tip := fmt.Sprintf("%s: %d of %d Pods ready", s.Label, s.Ready, s.Desired)
	if len(list) > 0 {
		tip += " · " + strings.Join(list, ", ")
	}
	if ds != nil && ds.ReadOnly {
		tip += " (get DaemonSet permission required to inspect)"
	}
	dotColor := p.Text3
	if s.Desired > 0 {
		dotColor = cond(s.Ready >= s.Desired, p.Success, p.Warning)
	}
	b := ui.ButtonBase(c.Key("gpu-stack-" + s.Key)).Label(s.Label).Row().Gap(6).AlignItems(ui.Center)
	inspectable := ds != nil && !ds.ReadOnly
	if inspectable {
		b.Cursor(ui.CursorPointer)
	}
	b.Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(dotColor)
		color := cond(degraded, p.Warning, cond(inspectable && b.Hovered(), p.Text, p.Text2))
		ui.Text(c, s.Label).FontSize(12).FontWeight(cond(degraded, 500, 400)).TextColor(color)
		if degraded {
			ui.Text(c, fmt.Sprintf("%d/%d", s.Ready, s.Desired)).FontSize(12).TextColor(color)
		}
	})
	b.Tooltip(tip)
	if b.Clicked() && inspectable {
		a.openRef("DaemonSet", "apps", ds.Namespace, ds.Name)
	}
}

// gpuAttentionCard is the web UI's GPUNeedsAttentionCard.
func (a *App) gpuAttentionCard(c *ui.Context, ws *gpuWorkspace) {
	v := a.gpu
	p := a.pal()
	nss := a.selectedNamespaces()
	critical := false
	for _, it := range ws.Attention {
		critical = critical || it.Severity == "critical"
	}
	nodesDenied := covState(ws.Coverage, "nodes") == integration.KindCoverageDenied
	kueueState := covState(ws.Coverage, "kueueWorkloads")
	kueueInstalled := kueueState != "" && kueueState != integration.KindCoverageNotInstalled && kueueState != integration.KindCoverageSyncing
	pendingN, pendingKnown := factValue(ws.Waiting.UnscheduledGPUPods)
	hasPending := pendingKnown && pendingN > 0
	kq := ws.Waiting.KueueAwaitingWorkloads
	var kqN int64
	hasKueue, kueueUnknown, kueueZero := false, false, false
	kqPrefix := ""
	if kq != nil {
		n, ok := factValue(*kq)
		kqN = n
		kqPrefix = boundPrefix(*kq)
		hasKueue = ok && n > 0
		kueueUnknown = kq.Certainty == accelerators.CertaintyUnknown
		kueueZero = kq.Certainty == accelerators.CertaintyLowerBound && ok && n == 0
	}
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
		ui.Row(c).Padding(10, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Text(c, "Needs attention").FontSize(14).FontWeight(600).TextColor(p.Text)
			if ws.AttentionTotal > 0 {
				webBadge(c, cond(ws.AttentionLowerBound, "≥", "")+fmt.Sprint(ws.AttentionTotal), cond(critical, ToneUnhealthy, ToneDegraded))
			}
			ui.Box(c).Grow(1)
			if kueueUnknown {
				ui.Text(c, "?").FontSize(12).TextColor(p.Text3).
					Tooltip("Kueue GPU workload count unavailable (" + coverageLabel(covOf(ws.Coverage, "kueueWorkloads")) + ").")
			}
			awaiting := fmt.Sprintf("%s%d GPU %s awaiting Kueue", kqPrefix, kqN, pluralWordN(int(kqN), "workload", "workloads"))
			switch {
			case !nodesDenied && (kueueInstalled || hasKueue || hasPending):
				kueueCTA := hasKueue || kueueZero || kueueInstalled
				label := "Capacity"
				switch {
				case hasKueue:
					label = awaiting
				case kueueZero:
					label = "No Kueue GPU workloads seen"
				case kueueInstalled:
					label = "Queues in Capacity"
				}
				if gpuLink(c, p, "gpu-capacity", label, true, true) {
					a.setKind(pageCapacity)
					if !kueueCTA && ws.CapacityDemandAccessible {
						a.capacityTab(capTabDemand)
					}
				}
			case hasKueue:
				ui.Text(c, awaiting).FontSize(12).TextColor(p.Text3)
			case kueueZero:
				ui.Text(c, "No Kueue GPU workloads seen ≥").FontSize(12).TextColor(p.Text3)
			}
		})
		if len(ws.Attention) == 0 {
			ui.Column(c).Padding(24, 16).Gap(6).Children(func() {
				ui.Text(c, cond(ws.AttentionLowerBound, "No active GPU Pod or Node issues observed in readable scope.", "No active GPU Pod or Node issues.")).FontSize(12).TextColor(p.Text3)
				if kueueInstalled || containsSource(ws.DiscoverySources, gpus.DiscoveryKueueWorkloads) {
					ui.Row(c).Gap(4).Wrap().Children(func() {
						ui.Text(c, "Pre-Pod Kueue queue or AdmissionCheck issues appear in").FontSize(12).TextColor(p.Text3)
						if !nodesDenied && gpuLink(c, p, "gpu-kq-cap", "Capacity", true, false) {
							a.setKind(pageCapacity)
						}
						ui.Text(c, "and").FontSize(12).TextColor(p.Text3)
						if gpuLink(c, p, "gpu-kq-issues", "Issues", true, false) {
							a.gpuOpenIssue(nil)
						}
					})
				}
			})
		}
		limit := cond(v.attentionExpanded, len(ws.Attention), min(5, len(ws.Attention)))
		for i := 0; i < limit; i++ {
			a.gpuAttentionRow(c, ws, ws.Attention[i], i > 0)
		}
		if len(ws.Attention) > 5 {
			label := "Show top 5"
			if !v.attentionExpanded {
				label = fmt.Sprintf("Show %d GPU issues", len(ws.Attention))
				if ws.AttentionTotal <= len(ws.Attention) {
					label = fmt.Sprintf("Show all %s%d GPU issues", cond(ws.AttentionLowerBound, "≥", ""), ws.AttentionTotal)
				}
			}
			b := ui.ButtonBase(c.Key("gpu-attention-more")).Label(label).Row().Gap(6).Padding(8, 16).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
			b.Children(func() {
				ui.Icon(c, cond(v.attentionExpanded, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.AccentText)
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText)
			})
			if b.Clicked() {
				v.attentionExpanded = !v.attentionExpanded
			}
		}
		if ws.AttentionTotal > limit || (v.attentionExpanded && len(ws.Attention) > 5) {
			ui.Row(c).Padding(8, 16).Gap(12).Wrap().AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
				ui.Text(c, fmt.Sprintf("Showing %d of %s%d GPU issues", limit, cond(ws.AttentionLowerBound, "≥", ""), ws.AttentionTotal)).FontSize(12).TextColor(p.Text3)
				ui.Box(c).Grow(1)
				if ws.DeviceAttentionCount > 0 && !nodesDenied && gpuLink(c, p, "gpu-att-devices", "Devices", false, true) {
					a.gpuOpenDevices("")
				}
				if ws.WorkloadAttentionCount > 0 && gpuLink(c, p, "gpu-att-workloads", cond(len(nss) > 0, "All workloads", "Workloads"), false, true) {
					a.gpuOpenWorkloads("", "", len(nss) > 0)
				}
				if gpuLink(c, p, "gpu-att-issues", "Open all Issues", true, true) {
					a.gpuOpenIssue(nil)
				}
			})
		}
	})
}

func containsSource(srcs []gpus.DiscoverySource, s gpus.DiscoverySource) bool {
	for _, x := range srcs {
		if x == s {
			return true
		}
	}
	return false
}

func (a *App) gpuAttentionRow(c *ui.Context, ws *gpuWorkspace, row gpus.AttentionItem, divider bool) {
	p := a.pal()
	primary := row.Title
	if primary == "" {
		primary = cond(row.Message != "", row.Message, row.Reason)
	}
	secondary := cond(row.Message != "" && row.Message != primary, row.Message, "")
	nodeReadOnly := ws.NodeReadOnly && row.Kind == "Node" && row.Group == "" && row.Namespace == ""
	redacted := strings.HasPrefix(row.ID, "redacted:")
	key := row.ID + "/" + row.Group + "/" + row.Kind + "/" + row.Namespace + "/" + row.Name
	ui.Row(c.Key("gpu-att-"+key)).Gap(12).Padding(10, 16).AlignItems(ui.Start).
		BorderWidth(cond(divider, float32(1), 0), 0, 0, 0).BorderColor(p.BorderSubtle.Alpha(0.6)).Children(func() {
		b := ui.ButtonBase(c.Key("open")).Label(row.Name).Column().AlignItems(ui.Stretch).Grow(1).MinWidth(0).Gap(4).Cursor(ui.CursorPointer)
		b.Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(cond(row.Severity == "critical", p.Error, p.Warning)).
					Tooltip(cond(row.Severity == "critical", "Critical", "Warning"))
				ui.Text(c, row.Kind).FontSize(10).FontWeight(500).TextColor(p.Text3).Padding(1, 6).Radius(4).Background(p.Elevated).Shrink(0)
				ui.Text(c, row.Name).FontSize(14).FontWeight(500).TextColor(cond(b.Hovered(), p.Accent, p.Text)).SingleLine()
				if row.Namespace != "" {
					ui.Text(c, row.Namespace).FontSize(12).TextColor(p.Text3).SingleLine()
				}
			})
			ui.Text(c, primary).FontSize(12).TextColor(p.Text2).Wrap().MaxLines(2).Tooltip(primary + cond(secondary != "", " — "+secondary, ""))
			if secondary != "" {
				ui.Text(c, secondary).FontSize(11).TextColor(p.Text3).SingleLine()
			}
			if note := waitingFragmentationNote(row, ws.Classes); note != "" {
				ui.Text(c, note).FontSize(11).TextColor(p.Warning).Wrap()
			}
			var meta []string
			if row.AffectedCount > 1 {
				meta = append(meta, fmt.Sprintf("%d pods", row.AffectedCount))
			}
			if len(row.RequestedByKey) > 0 {
				var parts []string
				for i, r := range row.RequestedByKey {
					if i == 2 {
						break
					}
					parts = append(parts, gpuNum(r.Quantity)+" "+r.ResourceKey)
				}
				s := strings.Join(parts, ", ")
				if len(row.RequestedByKey) > 2 {
					s += fmt.Sprintf(" +%d more", len(row.RequestedByKey)-2)
				}
				meta = append(meta, s)
			}
			if row.WaitingSince != nil {
				meta = append(meta, "waiting "+compactAge(*row.WaitingSince))
			}
			if len(meta) > 0 {
				ui.Text(c, strings.Join(meta, " · ")).FontSize(11).TextColor(p.Text3)
			}
		})
		if b.Clicked() {
			if nodeReadOnly {
				a.gpuOpenIssue(&row)
			} else {
				a.openRef(row.Kind, row.Group, row.Namespace, row.Name)
			}
		}
		label := cond(nodeReadOnly, "See in Issues", cond(redacted, "Pod issues", "Issues"))
		tip := cond(nodeReadOnly, "Open this Node issue in Issues (Node details require get Nodes permission).",
			cond(redacted, "See issues for representative Pod", "See in Issues"))
		link := ui.ButtonBase(c.Key("issues")).Label(label).Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0).MarginTop(2)
		link.Children(func() {
			color := cond(link.Hovered(), p.Accent, p.Text3)
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(color)
			ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(color)
		})
		link.Tooltip(tip)
		if link.Clicked() {
			a.gpuOpenIssue(&row)
		}
	})
}

// gpuHoldersCard is the web UI's GPUHoldersCard: who holds the GPUs, by
// workload or namespace.
func (a *App) gpuHoldersCard(c *ui.Context, ws *gpuWorkspace) {
	v := a.gpu
	p := a.pal()
	h := gpuHolders{}
	if ws.Holders != nil {
		h = *ws.Holders
	}
	scope := "all namespaces"
	if nss := a.selectedNamespaces(); len(nss) > 0 {
		scope = strings.Join(nss, ", ")
	}
	var maxW, maxN int64
	for _, r := range h.ByWorkload {
		maxW = max(maxW, r.GPUs)
	}
	for _, r := range h.ByNamespace {
		maxN = max(maxN, r.GPUs)
	}
	byWorkload := v.holderView != "namespace"
	podsState := covState(ws.Coverage, "pods")
	claimsState := covState(ws.Coverage, "resourceClaims")
	var reasons []string
	if podsState != "" && podsState != integration.KindCoverageFull {
		reasons = append(reasons, "Pod visibility is limited ("+coverageLabel(covOf(ws.Coverage, "pods"))+")")
	}
	if claimsState != "" && claimsState != integration.KindCoverageFull && claimsState != integration.KindCoverageNotInstalled {
		reasons = append(reasons, "DRA ResourceClaims coverage is incomplete")
	}
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
		ui.Row(c).Padding(10, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Who holds GPUs").FontSize(14).FontWeight(600).TextColor(p.Text)
					if h.LowerBound {
						tip := "Visibility is partial; rankings reflect only readable bound Pods."
						if len(reasons) > 0 {
							tip = strings.Join(reasons, "; ") + "; rankings reflect only readable bound Pods."
						}
						ui.Text(c, "≥").FontSize(12).TextColor(p.Text3).Tooltip(tip)
					}
				})
				if cond(byWorkload, maxW, maxN) > 0 {
					ui.Text(c, "Ranked by confirmed whole GPUs · bars scaled to largest").FontSize(11).TextColor(p.Text3)
				}
			})
			sel := cond(byWorkload, 0, 1)
			ui.Row(c).Gap(2).Padding(2).Radius(6).Border(1, p.Border).Background(p.Elevated).Children(func() {
				for i, label := range []string{"Workload", "Namespace"} {
					b := ui.ButtonBase(c.Key("gpu-holder-"+label)).Label(label).Padding(2, 8).Radius(4).Cursor(ui.CursorPointer)
					if sel == i {
						b.Background(p.Surface)
					}
					b.Children(func() {
						ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(cond(sel == i, p.Text, p.Text3))
					})
					if b.Clicked() {
						v.holderView = cond(i == 0, "workload", "namespace")
					}
				}
			})
		})
		ui.Column(c).Padding(6, 8).Children(func() {
			if byWorkload {
				if len(h.ByWorkload) == 0 {
					ui.Text(c, cond(h.LowerBound, "No bound GPU workloads observed in readable scope ("+scope+").", "No bound GPU workloads in "+scope+".")).
						FontSize(12).TextColor(p.Text3).Padding(20, 10)
				}
				for i, r := range h.ByWorkload {
					sub := r.Ref.Kind + " · " + cond(r.Ref.Namespace != "", r.Ref.Namespace+" · ", "") + fmt.Sprintf("%d %s", r.Pods, pluralWordN(r.Pods, "pod", "pods"))
					if a.gpuHolderRow(c, fmt.Sprintf("w%d", i), r.Ref.Name, sub, "", r.GPUs, maxW, r.Product, r.OtherUnits, r.RunningSince, cond(r.Pods > 1, "Oldest hold", "Holding")) {
						a.openRef(r.Ref.Kind, r.Ref.Group, r.Ref.Namespace, r.Ref.Name)
					}
				}
			} else {
				if len(h.ByNamespace) == 0 {
					ui.Text(c, cond(h.LowerBound, "No bound GPU namespaces observed in readable scope ("+scope+").", "No bound GPU namespaces in "+scope+".")).
						FontSize(12).TextColor(p.Text3).Padding(20, 10)
				}
				for i, r := range h.ByNamespace {
					sub := fmt.Sprintf("%d %s · %d %s", r.Workloads, pluralWordN(r.Workloads, "workload", "workloads"), r.Pods, pluralWordN(r.Pods, "pod", "pods"))
					if a.gpuHolderRow(c, fmt.Sprintf("n%d", i), r.Namespace, sub, "View GPU workloads in namespace "+r.Namespace, r.GPUs, maxN, r.Product, r.OtherUnits, r.RunningSince, "Oldest hold") {
						a.gpuOpenWorkloads("", r.Namespace, false)
					}
				}
			}
		})
		ui.Row(c).Padding(8, 16).Gap(12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Text(c, holdersFooter(h, byWorkload)).FontSize(12).TextColor(p.Text3).Grow(1).Wrap()
			if covState(ws.Coverage, "nodes") != integration.KindCoverageDenied && gpuLink(c, p, "gpu-h-devices", "Devices", false, true) {
				a.gpuOpenDevices("")
			}
			label := "All workloads"
			if s := ws.WorkloadsInScope; s != nil {
				label = fmt.Sprintf("Workloads (%s%d)", cond(s.LowerBound, "≥", ""), s.Total)
			}
			if gpuLink(c, p, "gpu-h-workloads", label, true, true) {
				a.gpuOpenWorkloads("", "", false)
			}
		})
	})
}

func holdersFooter(h gpuHolders, byWorkload bool) string {
	pre := cond(h.LowerBound, "≥", "")
	total, shown, omittedNon := h.TotalNamespaces, len(h.ByNamespace), h.OmittedNonExclusiveNamespaces
	noun := pluralWordN(total, "namespace", "namespaces")
	mixed := h.NamespaceMixedUnitFallback
	if byWorkload {
		total, shown, omittedNon = h.TotalWorkloads, len(h.ByWorkload), h.OmittedNonExclusiveWorkloads
		noun = "bound " + pluralWordN(total, "workload", "workloads")
		mixed = h.WorkloadMixedUnitFallback
	}
	if total == 0 {
		return cond(h.LowerBound, "None seen in readable scope", cond(byWorkload, "No bound workloads", "No bound namespaces"))
	}
	mixedNote := cond(mixed, " · non-exclusive rows ranked by pod count", "")
	if shown == total {
		return fmt.Sprintf("%s%d %s%s", pre, total, noun, mixedNote)
	}
	omitted := ""
	if omittedNon > 0 {
		omitted = fmt.Sprintf(" · %d more (incl. %d with other units)", total-shown, omittedNon)
	}
	return fmt.Sprintf("Top %d of %s%d %s%s%s", shown, pre, total, noun, omitted, mixedNote)
}

func (a *App) gpuHolderRow(c *ui.Context, key, title, sub, tip string, gpusN, maxN int64, product string, other []gpuHolderUnit, since *time.Time, sincePrefix string) bool {
	p := a.pal()
	b := ui.ButtonBase(c.Key("gpu-holder-"+key)).Label(title).Row().Gap(12).Padding(6, 10).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		titleBlock := ui.Column(c).Grow(1).Basis(0).MinWidth(120).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(cond(b.Hovered(), p.Accent, p.Text)).SingleLine()
			ui.Text(c, sub).FontSize(11).TextColor(p.Text3).SingleLine()
		})
		if tip != "" {
			titleBlock.Tooltip(tip)
		}
		if maxN > 0 {
			ui.Row(c).Grow(1).Basis(0).MinWidth(72).Children(func() {
				if gpusN > 0 {
					gpuBar(c, p, 8, []gpuPart{{share: min(1, float64(gpusN)/float64(maxN)), color: p.Accent.Alpha(0.85)}}, false)
				} else {
					ui.Box(c).Grow(1).Tooltip("Measured in non-GPU units; not plotted on the GPU bar scale.").Children(func() {
						gpuBar(c, p, 8, nil, true)
					})
				}
			})
		}
		ui.Row(c).Width(cond(maxN > 0, float32(176), float32(250))).Shrink(0).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			ui.Text(c, formatHolderCount(gpusN, product, other)).Font(fontMono).FontSize(12).TextColor(p.Text).TextAlign(ui.End).Wrap()
			if since != nil && !since.IsZero() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(40).Justify(ui.End).Children(func() {
					ui.Icon(c, lucide.Clock()).FontSize(12).TextColor(p.Text3)
					ui.Text(c, compactAge(*since)).FontSize(11).TextColor(p.Text3)
				}).Tooltip(sincePrefix + " since " + since.Local().Format("2006-01-02 15:04:05"))
			}
		})
	})
	return b.Clicked()
}

// ---- Devices and Workloads ----------------------------------------------

type gpuCol struct {
	title string
	grow  float32
	width float32
	right bool
}

func gpuCell(c *ui.Context, col gpuCol, key int, body func()) {
	b := ui.Column(c.Key(key)).MinWidth(0)
	if col.width > 0 {
		b.Width(col.width).Shrink(0)
	} else {
		b.Grow(col.grow).Basis(0)
	}
	if col.right {
		b.AlignItems(ui.End)
	}
	b.Children(body)
}

// gpuTable is the web UI's SectionTable: a framed table whose rows open
// what they name.
func gpuTable(c *ui.Context, p *palette, key string, cols []gpuCol, n int, empty string, cell func(row, col int), open func(row int) bool, clicked func(row int)) {
	ui.Column(c.Key(key)).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
		if n == 0 {
			ui.Text(c, empty).FontSize(14).TextColor(p.Text3).Padding(20, 16).Wrap()
			return
		}
		ui.Row(c).Padding(8, 16).Gap(12).Background(p.Base.Alpha(0.5)).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			for i, col := range cols {
				gpuCell(c, col, i, func() {
					ui.Text(c, strings.ToUpper(col.title)).FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3).SingleLine()
				})
			}
		})
		for r := range n {
			opens := open(r)
			b := ui.ButtonBase(c.Key(fmt.Sprintf("row-%d", r))).Row().Gap(12).Padding(10, 16).AlignItems(ui.Center)
			if r > 0 {
				b.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
			}
			if opens {
				b.Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover.Alpha(0.5))
				}
			}
			b.Children(func() {
				for i, col := range cols {
					gpuCell(c, col, i, func() { cell(r, i) })
				}
			})
			if opens && b.Clicked() {
				clicked(r)
			}
		}
	})
}

type gpuChip struct {
	label string
	clear func()
}

func gpuChips(c *ui.Context, p *palette, chips []gpuChip) {
	for _, ch := range chips {
		ui.Row(c.Key("chip-"+ch.label)).Gap(4).AlignItems(ui.Center).Padding(2, 4, 2, 10).Radius(999).Background(p.Elevated).Children(func() {
			ui.Text(c, ch.label).FontSize(12).TextColor(p.Text2).SingleLine()
			x := ui.ButtonBase(c.Key("clear")).Label("Remove " + ch.label).Padding(2).Radius(999).Cursor(ui.CursorPointer)
			if x.Hovered() {
				x.Background(p.Hover)
			}
			x.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(p.Text2) })
			if x.Clicked() {
				ch.clear()
			}
		})
	}
}

func (a *App) gpuPager(c *ui.Context, offset, count, total int, hasMore bool, setOffset func(int)) {
	if offset == 0 && !hasMore {
		return
	}
	p := a.pal()
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, pageRangeText(offset, count, total)).FontSize(12).TextColor(p.Text3).Grow(1)
		prev := max(0, offset-gpuPageSize)
		if count == 0 && total > 0 {
			prev = max(0, min(offset-gpuPageSize, (max(total-1, 0)/gpuPageSize)*gpuPageSize))
		}
		if a.pagerButton(c, "Previous", offset == 0) {
			setOffset(prev)
		}
		if a.pagerButton(c, "Next", !hasMore) {
			setOffset(offset + gpuPageSize)
		}
	})
}

func (a *App) pagerButton(c *ui.Context, label string, disabled bool) bool {
	p := a.pal()
	b := ui.ButtonBase(c.Key("pager-"+label)).Label(label).Padding(4, 12).Radius(6).Border(1, p.Border).Background(p.Elevated)
	if disabled {
		b.Opacity(0.4)
	} else {
		b.Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
	}
	b.Children(func() { ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text) })
	return b.Clicked() && !disabled
}

// gpuSearch is a search box that reloads its list a moment after typing
// stops, so a word is one request rather than one per key.
func (a *App) gpuSearch(c *ui.Context, value *string, placeholder string, reload func()) {
	ui.Box(c).Width(320).Children(func() {
		before := *value
		field.SearchBar(c, value, field.SearchBarProps{Placeholder: placeholder})
		if *value != before {
			typed := *value
			go func() {
				time.Sleep(250 * time.Millisecond)
				a.post(func() {
					if *value == typed {
						reload()
					}
				})
			}()
		}
	})
}

func (a *App) gpuDevicesTab(c *ui.Context, tk *theme.Tokens) {
	v := a.gpu
	p := a.pal()
	d := v.dev
	if d != nil && !d.Discovered {
		gpuRefreshFailed(c, p, v.devErr)
		title, detail := gpuUndiscovered(d.Coverage, d.UnresolvedDemand)
		gpuEmptyState(c, p, title == "Loading GPU inventory", title, detail, nil)
		return
	}
	gpuHeading(c, p, "GPU devices", v.devAt, func() {
		ui.Text(c, "Cluster-wide node inventory grouped by accelerator class, ordered problems first.").FontSize(12).TextColor(p.Text3)
	})
	if d != nil {
		gpuRefreshFailed(c, p, v.devErr)
	}
	var nodesState, slicesState, podsState string
	if d != nil {
		nodesState, slicesState, podsState = covState(d.Coverage, "nodes"), covState(d.Coverage, "resourceSlices"), covState(d.Coverage, "pods")
	}
	nodesDenied := nodesState == integration.KindCoverageDenied
	slicesReadable := slicesState == integration.KindCoverageFull || slicesState == integration.KindCoveragePartial
	nodesIncomplete, slicesIncomplete, podsIncomplete := coverageIncomplete(nodesState), coverageIncomplete(slicesState), coverageIncomplete(podsState)
	if d != nil {
		switch {
		case nodesDenied:
			gpuNotice(c, p, cond(slicesReadable,
				"You can't list Nodes, so Node extended-resource supply is unknown. Showing readable DRA ResourceSlices and nodes your readable GPU Pods run on.",
				"You can't list Nodes, so supply is unknown. Showing nodes your readable GPU Pods run on from Pod placement."))
		case nodesIncomplete:
			gpuNotice(c, p, "Node visibility is limited ("+coverageLabel(covOf(d.Coverage, "nodes"))+"); some GPU devices may not appear.")
		}
		if slicesIncomplete {
			gpuNotice(c, p, "DRA ResourceSlice visibility is limited ("+coverageLabel(covOf(d.Coverage, "resourceSlices"))+"); some DRA devices may not appear.")
		}
		if nodesDenied && podsIncomplete {
			gpuNotice(c, p, "Pod visibility is limited ("+coverageLabel(covOf(d.Coverage, "pods"))+"); nodes inferred from unread GPU Pods may not appear.")
		}
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		a.gpuSearch(c, &v.devSearch, "Filter nodes, product, or key…", func() {
			v.devOffset = 0
			a.loadGPUDevices()
		})
		if v.devClass != "" {
			label := v.devClass
			if d != nil {
				for _, cl := range d.Classes {
					if cl.ID == v.devClass {
						label = cl.Product
					}
				}
			}
			gpuChips(c, p, []gpuChip{{"Class: " + label, func() {
				v.devClass, v.devOffset = "", 0
				a.loadGPUDevices()
			}}})
		}
		ui.Box(c).Grow(1)
		if d != nil && d.Total > 0 && len(d.Items) > 0 {
			ui.Text(c, pageRangeText(d.Offset, len(d.Items), d.Total)).FontSize(12).TextColor(p.Text3)
		}
	})
	switch {
	case d == nil && v.devErr != nil:
		a.gpuLoadError(c, "Could not load GPU devices", v.devErr, a.loadGPUDevices)
		return
	case d == nil:
		gpuSkeleton(c, p)
		return
	}
	type group struct {
		cl   gpus.DeviceRow
		rows []gpus.DeviceRow
	}
	var groups []*group
	index := map[string]*group{}
	for _, r := range d.Items {
		g := index[r.ClassID]
		if g == nil {
			g = &group{cl: r}
			index[r.ClassID] = g
			groups = append(groups, g)
		}
		g.rows = append(g.rows, r)
	}
	if len(groups) == 0 {
		hasFilters := v.devClass != "" || strings.TrimSpace(v.devSearch) != ""
		msg := "No GPU devices detected in this cluster."
		switch {
		case d.Offset > 0 && d.Total > 0:
			msg = "No GPU devices on this page."
		case nodesState == integration.KindCoverageSyncing || slicesState == integration.KindCoverageSyncing || (nodesDenied && podsState == integration.KindCoverageSyncing):
			msg = "GPU device inventory is still syncing — Nodes or DRA ResourceSlices are still being loaded or published."
		case nodesIncomplete || slicesIncomplete || (nodesDenied && podsIncomplete):
			msg = cond(hasFilters, "No visible GPU devices match this filter; device inventory is incomplete with your current access.",
				"GPU device inventory is unavailable or incomplete with your current access.")
		case hasFilters:
			msg = "No GPU devices match this filter."
		}
		rsEmptyCard(c, p, "", msg)
	}
	cols := []gpuCol{{title: "Node / Pool", grow: 30}, {title: "Allocatable / Advertised", grow: 18}, {title: "Requested", grow: 18}, {title: "Pods", grow: 12}, {title: "Status", grow: 22}}
	for gi, g := range groups {
		ui.Column(c.Key("gpu-dev-group-" + g.cl.ClassID)).Gap(8).Children(func() {
			ui.Row(c).Gap(10).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, g.cl.Product).FontSize(14).FontWeight(600).TextColor(p.Text)
				gpuSharingBadge(c, g.cl.Sharing, g.cl.SharingFactor, g.cl.MIGProfile)
				ui.Text(c, g.cl.ResourceKey+" · "+formatDeviceGroupCount(g.rows)).Font(fontMono).FontSize(11).TextColor(p.Text3)
			})
			rows := g.rows
			target := func(r gpus.DeviceRow) (kind, group, name string) {
				switch {
				case !d.NodeReadOnly && r.NodeAccessible && r.NodeName != "":
					return "Node", "", r.NodeName
				case !d.SliceReadOnly && r.SliceName != "":
					return "ResourceSlice", "resource.k8s.io", r.SliceName
				}
				return "", "", ""
			}
			gpuTable(c, p, fmt.Sprintf("gpu-dev-%d", gi), cols, len(rows), "No devices in this class.", func(i, col int) {
				a.gpuDeviceCell(c, p, d, rows[i], col)
			}, func(i int) bool {
				k, _, _ := target(rows[i])
				return k != ""
			}, func(i int) {
				k, g, n := target(rows[i])
				a.openRef(k, g, "", n)
			})
		})
	}
	a.gpuPager(c, d.Offset, len(d.Items), d.Total, d.HasMore, func(o int) {
		v.devOffset = o
		a.loadGPUDevices()
	})
}

func gpuQuantity(c *ui.Context, p *palette, f accelerators.CountFact, unit, title string) {
	n, ok := factValue(f)
	if !ok {
		ui.Text(c, "— ?").Font(fontMono).FontSize(12).TextColor(p.Text3).Tooltip(cond(title != "", title, "Unavailable with current access"))
		return
	}
	el := ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
		ui.Text(c, gpuNum(n)).Font(fontMono).FontSize(12).TextColor(p.Text)
		if unit != "" {
			ui.Text(c, unit).FontSize(12).TextColor(p.Text3).SingleLine()
		}
		if f.Certainty != accelerators.CertaintyExact {
			ui.Text(c, cond(f.Certainty == accelerators.CertaintyLowerBound, "≥", "~")).FontSize(12).TextColor(p.Text3)
		}
	})
	if f.Certainty != accelerators.CertaintyExact {
		el.Tooltip(cond(title != "", title, cond(f.Certainty == accelerators.CertaintyLowerBound,
			"Lower bound: some namespaces or nodes were not readable.", "Approximate bound.")))
	} else if title != "" {
		el.Tooltip(title)
	}
}

func (a *App) gpuDeviceCell(c *ui.Context, p *palette, d *gpuDevices, r gpus.DeviceRow, col int) {
	switch col {
	case 0:
		name := r.NodeName
		if name == "" {
			name = cond(r.PoolName != "", "Pool: "+r.PoolName, r.ID)
		}
		ui.Text(c, name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Tooltip(name)
		ui.Row(c).Gap(4).MarginTop(2).Children(func() {
			ui.Text(c, r.ResourceKey).Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine()
			if r.SliceName == "" {
				return
			}
			ui.Text(c, "·").FontSize(11).TextColor(p.Text3)
			if !d.NodeReadOnly && r.NodeAccessible && r.NodeName != "" && !d.SliceReadOnly {
				if gpuLink(c, p, "slice-"+r.ID, r.SliceName, true, false) {
					a.openRef("ResourceSlice", "resource.k8s.io", "", r.SliceName)
				}
				return
			}
			ui.Text(c, r.SliceName).Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine()
		})
	case 1:
		title := ""
		switch {
		case r.PoolDuplicate:
			title = "DRA pool declares duplicate device names in its winning generation — Kubernetes rejects allocation from that pool."
		case r.PoolIncomplete:
			title = "DRA pool publication is incomplete — Kubernetes withholds allocation until every slice in the pool publishes."
		case r.Unquantified && r.Unit == accelerators.UnitMIGSlice:
			title = "Dynamic DRA MIG placements can overlap on one physical GPU, so total allocatable MIG slices is not fixed."
		case r.Unquantified:
			title = "Dynamic DRA partition placements can overlap on one physical GPU, so total allocatable devices is not fixed."
		case r.Sharing == accelerators.SharingDRA:
			title = "Total advertised DRA devices in this published ResourceSlice; claim eligibility depends on device taints and tolerations."
		}
		gpuQuantity(c, p, r.Allocatable, r.UnitLabel, title)
	case 2:
		gpuQuantity(c, p, r.Requested, r.UnitLabel, "")
	case 3:
		gpuQuantity(c, p, r.Pods, "", "")
	case 4:
		tone, label := deviceStatus(r)
		isPool := r.NodeName == "" && r.PoolName != ""
		dotShowsPool := isPool && !(len(r.Issues) > 0 || r.TaintedCount > 0)
		ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(gpuToneColor(p, tone))
				ui.Text(c, label).FontSize(12).TextColor(cond(tone == ToneUnhealthy || tone == ToneDegraded && label == "Attention", p.Text, p.Text2))
			})
			if r.TaintedCount > 0 {
				webBadge(c, cond(r.Unquantified, fmt.Sprintf("%d tainted %s", r.TaintedCount, pluralWordN(int(r.TaintedCount), "placement", "placements")), fmt.Sprintf("%d tainted", r.TaintedCount)), ToneDegraded)
			}
			if r.NotAllocatable > 0 {
				webBadge(c, fmt.Sprintf("%d not allocatable", r.NotAllocatable), ToneNeutral).
					Tooltip("Node capacity minus allocatable for this class. May reflect device-plugin reserve, unready plugin, or reconfiguration — not by itself a Node readiness failure.")
			}
			if r.PoolDuplicate && !dotShowsPool {
				webBadge(c, "Duplicate device names", ToneDegraded)
			}
			if r.PoolIncomplete && !r.PoolDuplicate && !dotShowsPool {
				webBadge(c, "Pool publishing", ToneNeutral)
			}
			if len(r.Issues) > 0 {
				webBadge(c, fmt.Sprintf("%d %s", len(r.Issues), pluralWordN(len(r.Issues), "issue", "issues")), ToneDegraded)
			}
		})
	}
}

func gpuToneColor(p *palette, t Tone) ui.Color {
	switch t {
	case ToneHealthy:
		return p.Success
	case ToneDegraded:
		return p.Warning
	case ToneAlert:
		return p.Alert
	case ToneUnhealthy:
		return p.Error
	}
	return p.Text3
}

func (a *App) gpuWorkloadsTab(c *ui.Context, tk *theme.Tokens) {
	v := a.gpu
	p := a.pal()
	d := v.wl
	nss := a.wlNamespaces()
	if d != nil && !d.Discovered {
		gpuRefreshFailed(c, p, v.wlErr)
		title, detail := gpuUndiscovered(d.Coverage, d.UnresolvedDemand)
		gpuEmptyState(c, p, title == "Loading GPU inventory", title, detail, nil)
		return
	}
	reload := func() {
		v.wlOffset = 0
		a.loadGPUWorkloads()
	}
	showAll := func() {
		if v.wlNS != "" {
			v.wlNS, v.wlScopeAll = "", len(a.selectedNamespaces()) > 0
		} else {
			v.wlScopeAll = true
		}
		reload()
	}
	if d != nil && d.Total == 0 && len(nss) > 0 && a.wlSelectionReadable(d, nss) && !d.UnresolvedDemand &&
		strings.TrimSpace(v.wlSearch) == "" && v.wlClass == "" {
		gpuRefreshFailed(c, p, v.wlErr)
		nsText := cond(len(nss) == 1, "namespace "+strings.Join(nss, ""), "namespaces "+strings.Join(nss, ", "))
		detail := "No active Pods are currently requesting GPUs in this namespace, and none were observed in other readable namespaces."
		if d.VisibleTotal > 0 {
			detail = fmt.Sprintf("There %s %d active GPU %s observed in other readable namespaces. Hardware supply on the Overview stays cluster-wide.",
				cond(d.VisibleTotal == 1, "is", "are"), d.VisibleTotal, pluralWordN(d.VisibleTotal, "workload", "workloads"))
		}
		gpuEmptyState(c, p, false, "No GPU workloads in "+nsText, detail, func() {
			if a.brandButton(c.Key("gpu-show-all"), "Show all namespaces") {
				showAll()
			}
		})
		return
	}
	gpuHeading(c, p, "GPU workloads", v.wlAt, func() {
		ui.Text(c, "Non-terminal Pods requesting accelerators, grouped by highest readable controller root.").FontSize(12).TextColor(p.Text3)
	})
	var podsCov, claimsCov *integration.KindCoverage
	if d != nil {
		gpuRefreshFailed(c, p, v.wlErr)
		podsCov, claimsCov = covOf(d.Coverage, "pods"), covOf(d.Coverage, "resourceClaims")
	}
	podsIncomplete := podsCov != nil && coverageIncomplete(podsCov.State)
	claimsIncomplete := claimsCov != nil && coverageIncomplete(claimsCov.State)
	if podsIncomplete {
		gpuNotice(c, p, "Pod visibility is limited ("+coverageLabel(podsCov)+"); workloads in unread namespaces are not shown.")
	}
	if claimsIncomplete {
		gpuNotice(c, p, "DRA ResourceClaim visibility is limited ("+coverageLabel(claimsCov)+"); DRA-only GPU workloads in unread namespaces may not be shown.")
	}
	if d != nil && d.UnresolvedDemand {
		gpuNotice(c, p, "One or more active Pods in this scope reference unresolved DRA claims or DeviceClasses whose GPU device type is not yet resolved, so workload counts are lower bounds.")
	}
	ui.Row(c).Gap(10).Wrap().AlignItems(ui.Center).Children(func() {
		a.gpuSearch(c, &v.wlSearch, "Filter workloads…", reload)
		var chips []gpuChip
		picked := a.selectedNamespaces()
		switch {
		case v.wlNS != "":
			chips = append(chips, gpuChip{"Namespace: " + v.wlNS, func() { v.wlNS, v.wlScopeAll = "", false; reload() }})
		case v.wlScopeAll && len(picked) > 0:
			chips = append(chips, gpuChip{"Scope: All namespaces", func() { v.wlScopeAll = false; reload() }})
		case len(picked) > 0:
			chips = append(chips, gpuChip{cond(len(picked) == 1, "Namespace: "+strings.Join(picked, ""), fmt.Sprintf("Namespaces: %d", len(picked))), func() {
				a.setNamespaces(nil)
			}})
		}
		if v.wlClass != "" {
			label := v.wlClass
			if d != nil {
				for _, cl := range d.Classes {
					if cl.ID == v.wlClass {
						label = cl.Product
					}
				}
			}
			chips = append(chips, gpuChip{"Class: " + label, func() { v.wlClass = ""; reload() }})
		}
		gpuChips(c, p, chips)
		ui.Box(c).Grow(1)
		if d != nil && d.Total > 0 && len(d.Items) > 0 {
			ui.Text(c, pageRangeText(d.Offset, len(d.Items), d.Total)).FontSize(12).TextColor(p.Text3)
		}
	})
	switch {
	case d == nil && v.wlErr != nil:
		a.gpuLoadError(c, "Could not load GPU workloads", v.wlErr, a.loadGPUWorkloads)
		return
	case d == nil:
		gpuSkeleton(c, p)
		return
	}
	if v.actionErr != "" {
		feedback.Alert(c, v.actionErr, feedback.AlertProps{Type: feedback.Error})
	}
	single := len(nss) == 1
	cols := []gpuCol{{title: "Workload", grow: cond(single, float32(34), 26)}}
	if !single {
		cols = append(cols, gpuCol{title: "Namespace", grow: 14})
	}
	cols = append(cols, gpuCol{title: "Requested", grow: 24}, gpuCol{title: "Pods", grow: 16}, gpuCol{title: "Nodes", grow: 20}, gpuCol{title: "", width: 32, right: true})
	hasFilters := strings.TrimSpace(v.wlSearch) != "" || v.wlClass != ""
	empty := "No active GPU workloads."
	switch {
	case d.Offset > 0 && d.Total > 0:
		empty = "No GPU workloads on this page."
	case podsCov != nil && podsCov.State == integration.KindCoverageSyncing || claimsCov != nil && claimsCov.State == integration.KindCoverageSyncing:
		empty = "GPU workloads are still syncing — Pods or DRA ResourceClaims are still loading."
	case podsIncomplete || claimsIncomplete:
		empty = cond(hasFilters, "No visible GPU workloads match this filter; workload visibility is limited with your current access or cache scope.",
			"GPU workload visibility is unavailable or incomplete with your current access or cache scope.")
	case d.UnresolvedDemand:
		empty = "No resolved GPU workloads match this filter yet; active Pods with unresolved DRA claims are present in this scope."
	case hasFilters:
		empty = "No active GPU workloads match this filter."
	}
	rows := d.Items
	gpuTable(c, p, "gpu-workloads", cols, len(rows), empty, func(i, col int) {
		if single && col >= 1 {
			col++
		}
		a.gpuWorkloadCell(c, p, rows[i], col)
	}, func(int) bool { return true }, func(i int) {
		r := rows[i].Ref
		a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	})
	a.gpuPager(c, d.Offset, len(d.Items), d.Total, d.HasMore, func(o int) {
		v.wlOffset = o
		a.loadGPUWorkloads()
	})
}

// wlSelectionReadable is whether every chosen namespace was read for Pods
// and DRA claims, so an empty list there is proven, not unread.
func (a *App) wlSelectionReadable(d *gpuWorkloads, nss []string) bool {
	readableIn := func(cov *integration.KindCoverage, ns string) bool {
		return containsString(cov.AllowedNamespaces, ns) && !containsString(cov.DeniedNamespaces, ns) && !containsString(cov.UncachedNamespaces, ns)
	}
	claims := covOf(d.Coverage, "resourceClaims")
	claimsOK := claims == nil || claims.State == integration.KindCoverageNotInstalled || claims.State == integration.KindCoverageFull
	if !claimsOK && claims.State == integration.KindCoveragePartial {
		claimsOK = true
		for _, ns := range nss {
			claimsOK = claimsOK && readableIn(claims, ns)
		}
	}
	pods := covOf(d.Coverage, "pods")
	if !claimsOK || pods == nil {
		return false
	}
	if pods.State == integration.KindCoverageFull {
		return true
	}
	if pods.State != integration.KindCoveragePartial {
		return false
	}
	for _, ns := range nss {
		if !readableIn(pods, ns) {
			return false
		}
	}
	return true
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (a *App) gpuWorkloadCell(c *ui.Context, p *palette, r gpuWorkloadRow, col int) {
	switch col {
	case 0:
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			kindBadge(c, r.Ref.Kind)
			ui.Text(c, r.Ref.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Tooltip(r.Ref.Name)
		})
		if len(r.Issues) > 0 {
			ui.Text(c, r.Issues[0].Title).FontSize(12).TextColor(p.Text3).MarginTop(2).Wrap()
		}
	case 1:
		ui.Text(c, cond(r.Ref.Namespace != "", r.Ref.Namespace, "—")).FontSize(14).TextColor(p.Text2).SingleLine()
	case 2:
		for i, q := range r.Requests {
			ui.Row(c.Key(i)).Gap(4).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, gpuNum(q.Quantity)).Font(fontMono).FontSize(12).TextColor(p.Text)
				ui.Text(c, q.UnitLabel).FontSize(12).TextColor(p.Text2)
				if q.Product != "" {
					ui.Text(c, "· "+q.Product).FontSize(12).TextColor(p.Text3).SingleLine()
				}
			})
		}
	case 3:
		tone := cond(r.Status == "running", ToneHealthy, ToneDegraded)
		state := "running"
		switch {
		case r.PendingPods > 0:
			state = fmt.Sprintf("%d pending", r.PendingPods)
		case r.UnknownPods > 0:
			state = fmt.Sprintf("%d unknown", r.UnknownPods)
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(gpuToneColor(p, tone))
			ui.Text(c, fmt.Sprintf("%d/%d", r.RunningPods, r.PodCount)).Font(fontMono).FontSize(12).TextColor(p.Text)
			ui.Text(c, state).FontSize(12).TextColor(p.Text3)
		})
	case 4:
		if r.NodeCount == 0 {
			ui.Text(c, "Unscheduled").FontSize(12).TextColor(p.Text3)
			return
		}
		ui.Text(c, strings.Join(r.Nodes, ", ")).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().Tooltip(strings.Join(r.Nodes, ", "))
		if r.NodeCount > len(r.Nodes) {
			ui.Text(c, fmt.Sprintf("+%d more nodes", r.NodeCount-len(r.Nodes))).FontSize(12).TextColor(p.Text3)
		}
	case 5:
		a.gpuRowActions(c, r)
	}
}

func (a *App) gpuRowActions(c *ui.Context, r gpuWorkloadRow) {
	if !gpuScaleSupported(r) && r.KueueWorkload == "" {
		return
	}
	v := a.gpu
	open := v.rowMenu[r.ID]
	was := open
	chosen := overlay.DropdownMenu(c.Key("gpu-act-"+r.ID), &open, overlay.DropdownMenuProps{Items: a.gpuRowMenuItems(r)}, func(t ui.Element) {
		t.Label("Actions for " + r.Ref.Name).Padding(4).Radius(6).Cursor(ui.CursorPointer).Children(func() {
			ui.Icon(c, lucide.EllipsisVertical()).FontSize(16).TextColor(a.pal().Text3)
		})
	})
	v.rowMenu[r.ID] = open
	if open && !was {
		a.loadGPURowTarget(r)
	}
	if chosen != "" {
		a.startGPURowAction(r, chosen)
	}
}
