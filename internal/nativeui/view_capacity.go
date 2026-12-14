package nativeui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
)

func (a *App) capacityPage(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	ov := v.overview
	sub := "cluster capacity posture · read-only diagnosis"
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		if v.pool != "" {
			a.capacityPoolPage(c, tk)
			return
		}
		pageHeader(c, tk, "Capacity overview", sub, ov.loading || v.demand.loading || v.activity.loading, func() {
			p := a.pal()
			ui.Text(c, "Cluster-wide").FontSize(14).TextColor(p.Text).Padding(4, 10).Radius(6).Background(p.Elevated).Border(1, p.Border).
				Tooltip("The namespace filter does not apply here")
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(p.Success)
				ui.Text(c, "Auto-updating").FontSize(14).TextColor(p.Text2)
			})
		})
		if msg, denied := capacityDenied(ov.err); denied {
			ui.Box(c).Grow(1).Center().Children(func() {
				display.Empty(c, display.EmptyProps{Icon: lucide.Gauge(), Title: "Capacity is not available to you", Description: msg})
			})
			return
		}
		if ov.err != nil {
			feedback.Alert(c, "Could not read capacity", feedback.AlertProps{Type: feedback.Error, Description: ov.err.Error(), Selectable: true})
		}
		if !ov.ok {
			if ov.err == nil {
				ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			}
			return
		}
		karpenter := ov.data.State == capacityapi.IntegrationAvailable
		tabs := []string{capTabOverview}
		if karpenter {
			tabs = append(tabs, capTabDemand, capTabActivity)
		} else {
			v.tab = capTabOverview
		}
		if len(tabs) > 1 {
			items := make([]nav.TabItem, len(tabs))
			sel := 0
			for i, t := range tabs {
				items[i] = nav.TabItem{Label: t}
				if t == v.tab {
					sel = i
				}
			}
			nav.Tabs(c.Key("capacity-tab"), &sel, nav.TabsProps{Items: items}, nil)
			if tabs[sel] != v.tab {
				a.capacityTab(tabs[sel])
			}
		}
		switch v.tab {
		case capTabDemand:
			a.capacityDemand(c, tk)
		case capTabActivity:
			a.capacityActivity(c, tk)
		default:
			a.capacityOverview(c, tk)
		}
	})
}

func (a *App) capacityTab(tab string) {
	v := a.capacity
	v.tab = tab
	switch tab {
	case capTabDemand:
		if !v.demand.ok {
			a.loadCapacityDemand()
		}
	case capTabActivity:
		if !v.activity.ok {
			a.loadCapacityActivity("")
		}
	}
}

// capacityShowDemand opens Demand narrowed to one state.
func (a *App) capacityShowDemand(state capacityapi.DemandState) {
	v := a.capacity
	v.tab, v.demandState, v.demandSel = capTabDemand, string(state), -1
	a.loadCapacityDemand()
}

func (a *App) capacityOpenPool(name string) {
	v := a.capacity
	v.pool, v.poolData = name, loaded[capacityapi.PoolDetailResponse]{gen: v.poolData.gen}
	a.loadCapacityPool()
}

func (a *App) capacityOverview(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	d := v.overview.data
	karpenter := d.State == capacityapi.IntegrationAvailable
	ui.Scroll(c.Key("capacity-overview")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			switch d.State {
			case capacityapi.IntegrationDenied:
				feedback.Alert(c, "Karpenter view unavailable", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined,
					Description: "NodePools exist but you cannot list them, so this shows only what every cluster has: nodes, requests and autoscaler groups."})
			case capacityapi.IntegrationSyncing:
				feedback.Alert(c, "Radar is still reading Karpenter's objects", feedback.AlertProps{Type: feedback.Info, Variant: feedback.Outlined})
			}
			if gaps := coverageGaps(d.ResponseMeta, karpenter); len(gaps) > 0 {
				feedback.Alert(c, sentence(strings.Join(gaps, "; ")), feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined,
					Description: "Numbers built on these sources are lower bounds or read unknown, never zero."})
			}
			a.capacityKPIs(c, tk, d, karpenter)
			capacitySchedulingCard(c, tk, d)
			if sigs := capacitySignals(d.Summary); len(sigs) > 0 {
				card(c, tk, "Operational signals", func() {
					for i, s := range sigs {
						a.capacitySignalRow(c.Key(fmt.Sprint("sig", i)), tk, s)
					}
				})
			}
			if karpenter {
				card(c, tk, "NodePools", func() { a.capacityPools(c, tk, d) })
			}
			webCard(c, tk, "Node groups", "logical groups across every capacity manager", func() { capacityGroups(c, tk, d) })
		})
	})
}

func (a *App) capacityKPIs(c *ui.Context, tk *theme.Tokens, d capacityapi.OverviewResponse, karpenter bool) {
	s := d.Summary
	cov := d.Coverage
	type kpi struct {
		label, value, detail string
		tone                 Tone
		open                 func()
	}
	var kpis []kpi
	managers := kpi{label: "Capacity managers", value: "None detected", detail: "Nodes are added and removed by hand or by tooling Radar cannot see.", tone: ToneNeutral}
	if len(s.Managers) > 0 {
		var names []string
		for _, m := range s.Managers {
			names = append(names, capacityManagerLabel(m.Manager))
		}
		managers.value, managers.detail = strings.Join(names, ", "), ""
	}
	kpis = append(kpis, managers)
	groupsDetail := ""
	if !karpenter {
		groupsDetail = "Karpenter not detected"
	}
	kpis = append(kpis, kpi{"Node groups", fmt.Sprint(len(d.Groups)), groupsDetail, ToneNeutral, nil})
	if karpenter {
		ready, total := 0, 0
		for _, p := range d.Pools {
			total++
			if p.Ready != nil && *p.Ready {
				ready++
			}
		}
		detail := fmt.Sprintf("%d ready", ready)
		tone := ToneNeutral
		if ready < total {
			tone, detail = ToneDegraded, fmt.Sprintf("%d of %d ready", ready, total)
		}
		kpis = append(kpis, kpi{"NodePools", countText(s.PoolCount, cov[capacityapi.CoverageNodePools], true), detail, tone, nil})
	}
	nodeDetail := ""
	if n := s.UnattributedNodeCount; n != nil && *n > 0 {
		nodeDetail = fmt.Sprintf("%d unattributed", *n)
	}
	if karpenter && s.UnpooledNodeCount != nil && *s.UnpooledNodeCount > 0 {
		nodeDetail = fmt.Sprintf("+%d outside Karpenter pools", *s.UnpooledNodeCount)
	}
	kpis = append(kpis, kpi{"Nodes", countText(s.NodeCount, cov[capacityapi.CoverageNodes], true), nodeDetail, ToneNeutral, nil})
	if karpenter {
		tone := ToneNeutral
		if s.ClaimStages != nil && s.ClaimStages.Failed > 0 {
			tone = ToneUnhealthy
		}
		kpis = append(kpis, kpi{"NodeClaims", countText(s.ClaimCount, cov[capacityapi.CoverageNodeClaims], true), claimRollup(s.ClaimStages, s.OrphanedClaimCount), tone, nil})
	}
	pending := kpi{label: "Pending pods", value: countText(s.PendingPodCount, cov[capacityapi.CoveragePods], true), detail: "scheduling demand, not usage", tone: ToneNeutral}
	if s.PendingPodCount != nil && *s.PendingPodCount > 0 {
		pending.tone = ToneDegraded
		if karpenter {
			pending.detail = "scheduling demand, not usage · open Demand"
			pending.open = func() { a.capacityShowDemand("") }
		}
	}
	kpis = append(kpis, pending)
	p := paletteFor(tk.Dark)
	ui.Grid(c).Columns(3).Gap(16).AlignItems(ui.Stretch).Children(func() {
		for i, k := range kpis {
			el := ui.ButtonBase(c.Key(fmt.Sprint("kpi", i))).Label(k.label).Column().Gap(6).Padding(18, 24).Radius(14).
				AlignItems(ui.Start).Justify(ui.Start).Background(p.Surface).Border(1, p.Border)
			if k.open != nil {
				el.Cursor(ui.CursorPointer)
			}
			el.Children(func() {
				ui.Text(c, strings.ToUpper(k.label)).FontSize(13).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text2)
				color := p.Text
				if k.tone != ToneNeutral {
					color = toneText(tk, k.tone)
				}
				if _, err := strconv.Atoi(strings.TrimPrefix(k.value, "≥")); err != nil {
					ui.Text(c, k.value).FontSize(17).TextColor(color)
				} else {
					ui.Text(c, k.value).Font(fontMono).FontSize(28).FontWeight(500).TextColor(color)
				}
				if k.detail != "" {
					ui.Text(c, k.detail).FontSize(14).TextColor(p.Text)
				}
				if k.open != nil {
					ui.Text(c, "View →").FontSize(14).TextColor(p.AccentText)
				}
			})
			if el.Clicked() && k.open != nil {
				k.open()
			}
		}
	})
}

// capacitySchedulingCard is the scheduling ledger: requests against
// allocatable per resource. Claims in flight are capacity that will exist,
// not capacity the scheduler can use today; pending demand can exceed the
// whole fleet, so it is a count beside the bar, never drawn inside it. The
// bar has no health colour: a full fleet is a bin-packing goal.
func capacitySchedulingCard(c *ui.Context, tk *theme.Tokens, d capacityapi.OverviewResponse) {
	sc, sub := d.Summary.ClusterScheduling, "scheduled requests vs node allocatable, all observed nodes · not usage, not a health score"
	if sc == nil {
		sc, sub = d.Summary.Scheduling, "scheduled requests vs node allocatable, Karpenter nodes · not usage, not a health score"
	}
	p := paletteFor(tk.Dark)
	webCard(c, tk, "Cluster scheduling capacity", sub, func() {
		rows := schedulingRows(sc, d.Summary.AggregateDemand)
		if len(rows) == 0 {
			ui.Text(c, coverageSentence(d.Coverage[capacityapi.CoverageNodes], "Node allocatable")+".").TextColor(tk.TextSecondary)
			return
		}
		for _, r := range rows {
			ui.Grid(c.Key(r.Resource)).ColumnTracks(ui.Fixed(260), ui.Fr(1)).GapX(16).GapY(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, resourceLabel(r.Resource)).Font(fontMono).FontSize(14).TextColor(p.Text).SingleLine().Tooltip(r.Resource)
				ui.Box(c).Height(10).Radius(3).Background(p.Elevated).Border(1, p.Border).Children(func() {
					if r.Percent != nil {
						ui.Box(c).Height(8).Radius(3).Background(p.Accent).WidthPercent(float32(min(*r.Percent, 100)))
					}
				})
				ui.Box(c)
				ui.Row(c).Gap(16).AlignItems(ui.Center).MinWidth(0).Children(func() {
					line := quantityCell(sc.ScheduledRequests, r.Resource, r.Requested) + " requested of " + quantityCell(sc.Allocatable, r.Resource, r.Allocatable)
					if r.Percent != nil {
						line += fmt.Sprintf(" (%.0f%%)", *r.Percent)
					}
					ui.Text(c, line).Font(fontMono).FontSize(14).TextColor(p.Text).SingleLine().Tooltip("Requested: " + certaintyWords(certaintyOf(sc.ScheduledRequests)) + ". Allocatable: " + certaintyWords(certaintyOf(sc.Allocatable)) + ".")
					extra := ""
					if r.InFlight != "" {
						extra = "+" + formatQuantity(r.Resource, r.InFlight) + " in flight"
					}
					if r.Pending != "" {
						if extra != "" {
							extra += " · "
						}
						extra += "// " + quantityCell(d.Summary.AggregateDemand, r.Resource, r.Pending) + " pending"
					}
					ui.Text(c, extra).SingleLine().TextColor(p.Text2)
				})
			})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingTop(10).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Box(c).Size(22, 8).Radius(4).Background(p.Accent)
			ui.Text(c, "scheduled requests").FontSize(14).TextColor(p.Text2)
		})
		if np := sc.NegativePriorityRequests; np != nil && len(np.Resources) > 0 {
			ui.Text(c, "Of the requests, "+quantityText(np, 3)+" come from pods with negative priority, which default-priority pods can preempt.").
				FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
	})
}

func certaintyOf(o *capacityapi.QuantityObservation) capacityapi.Certainty {
	if o == nil {
		return capacityapi.CertaintyUnknown
	}
	return o.Certainty
}

func (a *App) capacitySignalRow(c *ui.Context, tk *theme.Tokens, s capacitySignal) {
	ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Width(8).Height(8).Radius(4).MarginTop(6).Shrink(0).Background(cnpgToneColor(tk, s.Tone))
		ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, s.Title).Bold()
			if s.Detail != "" {
				ui.Text(c, s.Detail).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
			}
			if len(s.Pools) > 0 {
				ui.Row(c).Gap(8).Wrap().Children(func() {
					for _, p := range s.Pools {
						if action.Button(c.Key("pool-"+p), p, action.ButtonProps{Size: theme.Small, Variant: action.Link}).Clicked() {
							a.capacityOpenPool(p)
						}
					}
				})
			}
		})
		switch {
		case s.Demand != "" || strings.HasPrefix(s.Title, "Pending demand"):
			if action.Button(c.Key("go"), "View demand", action.ButtonProps{Size: theme.Small}).Clicked() {
				a.capacityShowDemand(s.Demand)
			}
		case s.Activity:
			if action.Button(c.Key("go"), "View activity", action.ButtonProps{Size: theme.Small}).Clicked() {
				a.capacityTab(capTabActivity)
			}
		}
	})
}

func cnpgToneColor(tk *theme.Tokens, t Tone) ui.Color {
	switch t {
	case ToneUnhealthy:
		return tk.Error
	case ToneDegraded:
		return tk.Warning
	case ToneHealthy:
		return tk.Success
	}
	return tk.TextTertiary
}

func (a *App) capacityPools(c *ui.Context, tk *theme.Tokens, d capacityapi.OverviewResponse) {
	v := a.capacity
	pools := d.Pools
	if len(pools) == 0 {
		ui.Text(c, coverageSentence(d.Coverage[capacityapi.CoverageNodePools], "NodePools")+": none to show.").TextColor(tk.TextSecondary)
		return
	}
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 160},
		{Title: "Ready", Width: 90},
		{Title: "Mode", Width: 80},
		{Title: "NodeClass", Width: 170},
		{Title: "Nodes", Width: 80},
		{Title: "Claims", Width: 180},
		{Title: "Requested", MinWidth: 180},
		{Title: "Limit", Width: 150},
	}
	v.poolTable.Selected = &v.poolSel
	v.poolTable.Key = func(i int) any { return pools[i].Resource.Ref.Name }
	before := v.poolSel
	ui.Box(c).Height(float32(min(48+36*len(pools), 420))).Children(func() {
		ui.Table(c, webTable(c, &v.poolTable), webCols(cols), len(pools), func(row, col int) {
			p := pools[row]
			switch col {
			case 0:
				ui.Text(c, p.Resource.Ref.Name).SingleLine().TruncateMiddle()
			case 1:
				switch {
				case p.Ready == nil:
					statusTag(c, "Unknown", ToneNeutral)
				case *p.Ready:
					statusTag(c, "Ready", ToneHealthy)
				default:
					statusTag(c, "Not ready", ToneUnhealthy)
				}
			case 2:
				ui.Text(c, string(p.Mode)).TextColor(tk.TextSecondary)
			case 3:
				if p.NodeClass != nil {
					ui.Text(c, p.NodeClass.Kind+"/"+p.NodeClass.Name).SingleLine().TextColor(tk.TextSecondary).Tooltip(p.NodeClass.Group)
				}
			case 4:
				if p.Nodes != nil {
					ui.Text(c, fmt.Sprintf("%d/%d", p.Nodes.Ready, p.Nodes.Total)).Tooltip("ready of total")
				} else {
					ui.Text(c, "–").TextColor(tk.TextTertiary)
				}
			case 5:
				ui.Text(c, orDefault(claimRollup(p.Claims, nil), "–")).SingleLine().TextColor(tk.TextSecondary)
			case 6:
				ui.Text(c, orDefault(quantityText(p.Ledger.ScheduledRequests, 2), "Not observed")).SingleLine().TextColor(tk.TextSecondary)
			case 7:
				lp := worstPressure(p.Ledger.LimitPressure)
				switch {
				case lp == nil:
					ui.Text(c, "No limit").TextColor(tk.TextTertiary)
				case lp.OverLimit:
					ui.Text(c, resourceLabel(lp.Resource)+" over limit").TextColor(tk.Error)
				case lp.Percent != nil:
					color := tk.TextSecondary
					if *lp.Percent >= 90 {
						color = tk.Warning
					}
					ui.Text(c, fmt.Sprintf("%s %.0f%%", resourceLabel(lp.Resource), *lp.Percent)).TextColor(color).
						Tooltip(formatQuantity(lp.Resource, lp.Provisioned) + " provisioned of " + formatQuantity(lp.Resource, lp.Limit))
				}
			}
		}).Fill()
	})
	if v.poolSel != before && v.poolSel >= 0 && v.poolSel < len(pools) {
		a.capacityOpenPool(pools[v.poolSel].Resource.Ref.Name)
		v.poolSel = -1
	}
	if d.PoolsTruncated {
		ui.Text(c, "Radar sends the first NodePools only; more exist.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
}

func worstPressure(ps []capacityapi.LimitPressure) *capacityapi.LimitPressure {
	var worst *capacityapi.LimitPressure
	for i := range ps {
		p := &ps[i]
		switch {
		case worst == nil:
			worst = p
		case p.OverLimit && !worst.OverLimit:
			worst = p
		case p.OverLimit == worst.OverLimit && p.Percent != nil && (worst.Percent == nil || *p.Percent > *worst.Percent):
			worst = p
		}
	}
	return worst
}

// capacityGroups: the node groups every capacity manager knows, Karpenter
// pools included. Identity comes only from node labels; nodes with none are
// "unattributed", never "static".
func capacityGroups(c *ui.Context, tk *theme.Tokens, d capacityapi.OverviewResponse) {
	cov := d.Coverage[capacityapi.CoverageNodes]
	if !observed(cov) {
		ui.Text(c, coverageSentence(cov, "Nodes")+".").TextColor(tk.TextSecondary)
		return
	}
	if len(d.Summary.Managers) > 0 {
		ui.Row(c).Gap(8).Wrap().Children(func() {
			for _, m := range d.Summary.Managers {
				tone := ToneNeutral
				switch m.Status {
				case capacityapi.ManagerHealthy:
					tone = ToneHealthy
				case capacityapi.ManagerDegraded:
					tone = ToneDegraded
				}
				label := fmt.Sprintf("%s · %s", capacityManagerLabel(m.Manager), plural(m.GroupCount, "group", "groups"))
				ui.Box(c).Tooltip(m.Detail).Children(func() { statusTag(c, label, tone) })
			}
		})
	} else {
		ui.Text(c, "No capacity manager detected: nodes are added and removed by hand or by tooling Radar cannot see.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	}
	for i, g := range d.Groups {
		ui.Row(c.Key(fmt.Sprint("group", i))).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, g.Name).Width(200).SingleLine().TruncateMiddle()
			who := capacityManagerLabel(g.Manager)
			if g.Manager == "" {
				who = groupPlatformLabel(g.Platform)
			}
			if g.Manager != "" && !g.ManagerValidated {
				who += " (unvalidated)"
			}
			ui.Text(c, who).Width(190).SingleLine().TextColor(tk.TextSecondary)
			ui.Text(c, fmt.Sprintf("%d/%d nodes ready", g.ReadyNodeCount, g.NodeCount)).Width(130)
			var facts []string
			for _, f := range g.Scaling {
				facts = append(facts, f.Summary)
			}
			ui.Text(c, strings.Join(facts, " · ")).Grow(1).MinWidth(0).SingleLine().TextColor(tk.TextSecondary).Tooltip(strings.Join(facts, "\n"))
		})
	}
	if n := d.Summary.UnattributedNodeCount; n != nil && *n > 0 {
		ui.Text(c, plural(*n, "node carries", "nodes carry")+" no group label, so Radar cannot say which group or manager it belongs to.").
			FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
	if len(d.OrphanAutoscalerGroups) > 0 {
		var names []string
		for _, o := range d.OrphanAutoscalerGroups {
			names = append(names, o.Name)
		}
		ui.Text(c, "Known to the autoscaler with no nodes Radar can join to them: "+namesAndMore(names, 5)).
			FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
}

func groupPlatformLabel(p string) string {
	switch p {
	case "gke":
		return "GKE node pool"
	case "eks":
		return "EKS managed node group"
	case "aks":
		return "AKS agent pool"
	case "":
		return "No manager"
	}
	return strings.ToUpper(p)
}

// capacityPoolPage is one NodePool's capacity ledger and configuration.
func (a *App) capacityPoolPage(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	pd := v.poolData
	pageHeader(c, tk, v.pool, "NodePool · Capacity", pd.loading, func() {
		if action.Button(c.Key("pool-yaml"), "Open NodePool", action.ButtonProps{Size: theme.Small}).Clicked() {
			a.openRef("NodePool", "karpenter.sh", "", v.pool)
		}
		if action.Button(c.Key("pool-back"), "Back to Capacity", action.ButtonProps{Size: theme.Small}).Clicked() {
			v.pool = ""
		}
	})
	if pd.err != nil {
		feedback.Alert(c, "Could not read this NodePool", feedback.AlertProps{Type: feedback.Error, Description: pd.err.Error(), Selectable: true})
	}
	if !pd.ok || pd.data.Pool == nil {
		if pd.err == nil && pd.loading {
			ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		}
		return
	}
	p := pd.data.Pool
	ui.Scroll(c.Key("capacity-pool")).TrackScroll(&v.poolScroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				switch {
				case p.Ready == nil:
					statusTag(c, "Readiness unknown", ToneNeutral)
				case *p.Ready:
					statusTag(c, "Ready", ToneHealthy)
				default:
					statusTag(c, "Not ready", ToneUnhealthy)
				}
				display.Tag(c, string(p.Mode), display.TagProps{Size: theme.Small})
				if nc := p.NodeClass; nc != nil {
					ready := "readiness unknown"
					if nc.Ready != nil {
						ready = map[bool]string{true: "ready", false: "not ready"}[*nc.Ready]
					}
					ui.Text(c, fmt.Sprintf("%s %s · %s", nc.Reference.Kind, nc.Reference.Name, ready)).TextColor(tk.TextSecondary)
				}
				if p.ObservedGeneration != nil && *p.ObservedGeneration < p.Generation {
					ui.Text(c, "Karpenter has not yet acted on the latest change").FontSize(tk.FontSizeSM).TextColor(tk.Warning)
				}
			})
			if len(p.Issues) > 0 {
				card(c, tk, "Issues", func() {
					for i, is := range p.Issues {
						ui.Row(c.Key(fmt.Sprint("issue", i))).Gap(10).AlignItems(ui.Start).Children(func() {
							ui.Box(c).Width(8).Height(8).Radius(4).MarginTop(6).Shrink(0).Background(cnpgToneColor(tk, actionTone(string(is.Severity))))
							ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
								ui.Text(c, orDefault(is.Message, humanizeCode(is.Reason))).Selectable()
								if is.Action != "" {
									ui.Text(c, is.Action).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
								}
							})
						})
					}
				})
			}
			card(c, tk, "Capacity ledger", func() { capacityLedger(c, tk, p) })
			if len(p.Facts) > 0 {
				card(c, tk, "Posture", func() {
					for _, f := range p.Facts {
						ui.Column(c).Gap(2).Children(func() {
							ui.Text(c, f.Summary)
							if f.Detail != "" {
								ui.Text(c, f.Detail).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
							}
						})
					}
				})
			}
			ui.Grid(c).Columns(2).Gap(12).Children(func() {
				card(c, tk, "Members", func() { capacityMembers(c, tk, p) })
				card(c, tk, "Fleet composition", func() { capacityComposition(c, tk, p.Composition) })
			})
			card(c, tk, "Configuration", func() { capacityConfiguration(c, tk, p) })
		})
	})
}

var ledgerLines = []struct {
	label, tip string
	pick       func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation
}{
	{"Configured limit", "spec.limits: Karpenter launches nothing past it", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation { return l.ConfiguredLimit }},
	{"Provisioned", "status.resources, the figure Karpenter checks against the limit; claims in flight are already in it", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation { return l.Provisioned }},
	{"Limit headroom", "What can still be launched before the limit", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation { return l.LimitHeadroom }},
	{"Allocatable", "What the pool's registered nodes offer the scheduler", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation { return l.Allocatable }},
	{"Scheduled requests", "Requests of the pods scheduled on its nodes", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation { return l.ScheduledRequests }},
	{"In flight", "Capacity of claims not yet registered: it will exist, the scheduler cannot use it yet", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation { return l.InFlightCapacity }},
	{"Unallocated", "Allocatable minus requests, summed over nodes: not one place a pod would fit", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation {
		return l.AggregateUnallocatedRequests
	}},
	{"Actual usage", "Sampled from node metrics: an efficiency signal, not what the scheduler counts", func(l capacityapi.CapacityLedger) *capacityapi.QuantityObservation {
		if l.ActualUsage == nil {
			return nil
		}
		return &l.ActualUsage.Quantity
	}},
}

func capacityLedger(c *ui.Context, tk *theme.Tokens, p *capacityapi.PoolObservation) {
	l := p.Ledger
	seen := map[string]bool{}
	var names []string
	for _, line := range ledgerLines {
		if o := line.pick(l); o != nil {
			for r := range o.Resources {
				if !seen[r] {
					seen[r] = true
					names = append(names, r)
				}
			}
		}
	}
	names = sortedResources(names)
	if len(names) > 5 {
		names = names[:5]
	}
	ui.Row(c).Gap(12).Children(func() {
		ui.Box(c).Width(170)
		for _, r := range names {
			ui.Text(c, resourceLabel(r)).Width(150).Bold().SingleLine().Tooltip(r)
		}
	})
	for i, line := range ledgerLines {
		o := line.pick(l)
		ui.Row(c.Key(fmt.Sprint("ledger", i))).Gap(12).Children(func() {
			ui.Text(c, line.label).Width(170).TextColor(tk.TextSecondary).Tooltip(line.tip)
			for _, r := range names {
				text := quantityCell(o, r, "")
				if o != nil {
					text = quantityCell(o, r, o.Resources[r])
				}
				if line.label == "Configured limit" && o != nil && o.Resources[r] == "" {
					text = "No limit"
				}
				color := tk.Text
				if o == nil {
					color = tk.TextTertiary
				}
				ui.Text(c, text).Width(150).SingleLine().TextColor(color).Tooltip(certaintyWords(certaintyOf(o)))
			}
		})
	}
	if u := l.ActualUsage; u != nil && u.TotalNodes > 0 && u.CoveredNodes < u.TotalNodes {
		ui.Text(c, fmt.Sprintf("Usage sampled on %d of %d nodes.", u.CoveredNodes, u.TotalNodes)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
	for _, lp := range l.LimitPressure {
		if lp.OverLimit {
			ui.Text(c, fmt.Sprintf("%s is over its limit: %s provisioned of %s. Karpenter launches no more nodes from this pool.",
				resourceLabel(lp.Resource), formatQuantity(lp.Resource, lp.Provisioned), formatQuantity(lp.Resource, lp.Limit))).TextColor(tk.Error)
		}
	}
}

func capacityMembers(c *ui.Context, tk *theme.Tokens, p *capacityapi.PoolObservation) {
	if n := p.Nodes; n != nil {
		line := fmt.Sprintf("Nodes: %d ready of %d", n.Ready, n.Total)
		var more []string
		if n.NotReady > 0 {
			more = append(more, fmt.Sprintf("%d not ready", n.NotReady))
		}
		if n.Cordoned > 0 {
			more = append(more, fmt.Sprintf("%d cordoned", n.Cordoned))
		}
		if n.Terminating > 0 {
			more = append(more, fmt.Sprintf("%d terminating", n.Terminating))
		}
		if len(more) > 0 {
			line += " · " + strings.Join(more, " · ")
		}
		ui.Text(c, line)
	} else {
		ui.Text(c, coverageSentence(p.Coverage[capacityapi.CoverageNodes], "Nodes")).TextColor(tk.TextTertiary)
	}
	if cl := p.Claims; cl != nil {
		ui.Text(c, fmt.Sprintf("NodeClaims: %d · %s", cl.Total, claimRollup(cl, nil)))
	} else {
		ui.Text(c, coverageSentence(p.Coverage[capacityapi.CoverageNodeClaims], "NodeClaims")).TextColor(tk.TextTertiary)
	}
	if w := p.Workloads; w != nil {
		ui.Text(c, fmt.Sprintf("%s from %s", plural(w.ScheduledPodCount, "pod scheduled", "pods scheduled"), plural(w.WorkloadCount, "workload", "workloads")))
		for i, t := range w.TopScheduled {
			if i == 5 {
				break
			}
			ui.Text(c, fmt.Sprintf("%s %s · %d pods · %s", t.Owner.Kind, nsName(t.Owner.Namespace, t.Owner.Name), t.PodCount, quantityText(t.Requests, 2))).
				FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine()
		}
		if w.PendingEligibleGroupCount > 0 {
			ui.Text(c, plural(w.PendingEligibleGroupCount, "pending group declares", "pending groups declare")+" compatibility with this pool.").FontSize(tk.FontSizeSM).TextColor(tk.Warning)
		}
	}
}

func capacityComposition(c *ui.Context, tk *theme.Tokens, comp *capacityapi.PoolComposition) {
	if comp == nil {
		ui.Text(c, "Not observed").TextColor(tk.TextTertiary)
		return
	}
	line := func(label string, buckets []capacityapi.CompositionBucket, meta capacityapi.BoundedResultMeta) {
		if len(buckets) == 0 {
			return
		}
		var parts []string
		for _, b := range buckets {
			parts = append(parts, fmt.Sprintf("%s ×%d", b.Value, b.Count))
		}
		text := strings.Join(parts, " · ")
		if meta.Truncated {
			text += fmt.Sprintf(" · +%d more", meta.Total-meta.Returned)
		}
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, label).Width(110).TextColor(tk.TextSecondary)
			ui.Text(c, text).Grow(1).MinWidth(0).Selectable()
		})
	}
	line("Capacity type", comp.CapacityTypes, comp.CapacityTypesMeta)
	line("Instance type", comp.InstanceTypes, comp.InstanceTypesMeta)
	line("Zone", comp.Zones, comp.ZonesMeta)
	line("Architecture", comp.Architectures, comp.ArchitecturesMeta)
}

func capacityConfiguration(c *ui.Context, tk *theme.Tokens, p *capacityapi.PoolObservation) {
	cfg := p.Configuration
	row := func(label, value string) {
		if value == "" {
			return
		}
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, label).Width(170).TextColor(tk.TextSecondary)
			ui.Text(c, value).Grow(1).MinWidth(0).Selectable()
		})
	}
	if cfg.Weight != nil {
		row("Weight", fmt.Sprint(*cfg.Weight))
	}
	if cfg.Replicas != nil {
		row("Replicas", fmt.Sprint(*cfg.Replicas))
	}
	var reqs []string
	for _, r := range cfg.Requirements {
		s := r.Key + " " + r.Operator
		if len(r.Values) > 0 {
			s += " " + strings.Join(r.Values, ", ")
		}
		if r.MinValues != nil {
			s += fmt.Sprintf(" (at least %d)", *r.MinValues)
		}
		reqs = append(reqs, s)
	}
	row("Requirements", strings.Join(reqs, "\n"))
	taints := func(ts []capacityapi.Taint) string {
		var out []string
		for _, t := range ts {
			s := t.Key
			if t.Value != "" {
				s += "=" + t.Value
			}
			out = append(out, s+":"+t.Effect)
		}
		return strings.Join(out, "\n")
	}
	row("Taints", taints(cfg.Taints))
	row("Startup taints", taints(cfg.StartupTaints))
	if len(cfg.Labels) > 0 {
		keys := make([]string, 0, len(cfg.Labels))
		for k := range cfg.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var ls []string
		for _, k := range keys {
			ls = append(ls, k+"="+cfg.Labels[k])
		}
		row("Node labels", strings.Join(ls, "\n"))
	}
	row("Expire after", cfg.ExpireAfter)
	row("Termination grace", cfg.TerminationGracePeriod)
	dis := p.Disruption
	if dis.ConsolidationPolicy != "" {
		s := dis.ConsolidationPolicy
		if dis.ConsolidateAfter != "" {
			s += " after " + dis.ConsolidateAfter
		}
		row("Consolidation", s)
	}
	var budgets []string
	for _, b := range dis.Budgets {
		s := "nodes " + b.Nodes
		if len(b.Reasons) > 0 {
			s += " for " + strings.Join(b.Reasons, ", ")
		}
		if b.Schedule != "" {
			s += fmt.Sprintf(" during %s for %s", b.Schedule, b.Duration)
		}
		budgets = append(budgets, s)
	}
	row("Disruption budgets", strings.Join(budgets, "\n"))
}

func (a *App) capacityDemand(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	dm := v.demand
	if msg, denied := capacityDenied(dm.err); denied {
		feedback.Alert(c, "Demand is not available to you", feedback.AlertProps{Type: feedback.Warning, Description: msg})
		return
	}
	if dm.err != nil {
		feedback.Alert(c, "Could not read demand", feedback.AlertProps{Type: feedback.Error, Description: dm.err.Error(), Selectable: true})
	}
	if !dm.ok {
		return
	}
	d := dm.data
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		chip := func(key, label string, on bool, pick func()) {
			if ui.ButtonBase(c.Key(key)).Padding(4, 10).Radius(tk.BorderRadiusSM).
				Background(map[bool]ui.Color{true: tk.FillSecondary, false: tk.FillQuaternary}[on]).Children(func() {
				ui.Text(c, label).FontSize(tk.FontSizeSM)
			}).Clicked() {
				pick()
			}
		}
		total := ""
		if d.Summary != nil {
			total = fmt.Sprintf(" %d", d.Summary.Total.PodCount)
		}
		chip("all", "All pods"+total, v.demandState == "", func() { a.capacityShowDemand("") })
		for _, s := range demandStates {
			n := ""
			if d.Summary != nil {
				n = fmt.Sprintf(" %d", d.Summary.ByState[s].PodCount)
			}
			chip(string(s), demandStateLabel(s)+n, v.demandState == string(s), func() { a.capacityShowDemand(s) })
		}
	})
	if pods := d.Coverage[capacityapi.CoveragePods]; lowerBound(pods) || !observed(pods) {
		feedback.Alert(c, coverageSentence(pods, "Pending pods"), feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
	}
	if k := d.KueueAdmission; k != nil && k.AwaitingCount != nil && *k.AwaitingCount > 0 {
		ui.Text(c, plural(*k.AwaitingCount, "Kueue Workload is", "Kueue Workloads are")+" awaiting admission and create no pods until admitted, so they are not counted here.").
			FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	}
	groups := d.Items
	if len(groups) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Title: "No pending pods", Description: "No pod in this state is waiting to be scheduled."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Workload", MinWidth: 200},
		{Title: "Pods", Width: 60},
		{Title: "State", Width: 190},
		{Title: "Each pod requests", MinWidth: 170},
		{Title: "NodePools", Width: 190},
		{Title: "Scheduler says", MinWidth: 220},
	}
	v.demandTable.Selected = &v.demandSel
	v.demandTable.Key = func(i int) any { return groups[i].ID }
	ui.Box(c).Height(float32(min(48+36*len(groups), 320))).Shrink(0).Children(func() {
		ui.Table(c, webTable(c, &v.demandTable), webCols(cols), len(groups), func(row, col int) {
			g := groups[row]
			switch col {
			case 0:
				ui.Text(c, demandOwner(g)).SingleLine().TruncateMiddle()
			case 1:
				ui.Text(c, fmt.Sprint(g.PodCount))
			case 2:
				statusTag(c, demandStateLabel(g.State), demandStateTone(g.State))
			case 3:
				ui.Text(c, orDefault(quantityText(&g.PerPodRequests, 3), "No requests")).SingleLine().TextColor(tk.TextSecondary)
			case 4:
				ec := g.PoolEvaluationCounts
				ui.Text(c, fmt.Sprintf("%d fit · %d no · %d unknown", ec.DeclaredCompatible, ec.Incompatible, ec.Unknown)).SingleLine().TextColor(tk.TextSecondary).
					Tooltip("Declared compatibility: whether the pods' scheduling rules and each NodePool's agree. Not a promise the pods will schedule.")
			case 5:
				if len(g.SchedulerReasons) > 0 {
					r := g.SchedulerReasons[0]
					ui.Text(c, orDefault(r.Message, r.Code)).SingleLine().TextColor(tk.TextSecondary).Tooltip(r.Message)
				}
			}
		}).Fill()
	})
	if d.Page.HasMore {
		ui.Text(c, "Radar sends the first 200 groups; narrow by state to see the rest.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
	if v.demandSel >= 0 && v.demandSel < len(groups) {
		a.demandGroupDetail(c, tk, groups[v.demandSel])
	} else {
		ui.Text(c, "Choose a group to see how each NodePool evaluates it.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
}

func demandOwner(g capacityapi.DemandGroup) string {
	if g.Owner != nil {
		return g.Owner.Kind + " " + nsName(g.Owner.Namespace, g.Owner.Name)
	}
	if len(g.Pods) == 1 {
		return "Pod " + nsName(g.Pods[0].Ref.Namespace, g.Pods[0].Ref.Name)
	}
	return g.Namespace + " · " + plural(g.PodCount, "pod", "pods")
}

func (a *App) demandGroupDetail(c *ui.Context, tk *theme.Tokens, g capacityapi.DemandGroup) {
	ui.Scroll(c.Key("demand-detail")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			card(c, tk, demandOwner(g), func() {
				ui.Text(c, fmt.Sprintf("%s pending since %s · %s", plural(g.PodCount, "pod", "pods"), ago(g.FirstSeen), demandStateLabel(g.State))).TextColor(tk.TextSecondary)
				if g.NominatedPodCount != nil && *g.NominatedPodCount > 0 {
					ui.Text(c, plural(*g.NominatedPodCount, "pod holds", "pods hold")+" a node nomination: the scheduler is preempting to make room. Nominations can go stale.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				}
				ui.Text(c, "All together: "+orDefault(quantityText(&g.AggregateRequests, 4), "no requests")).FontSize(tk.FontSizeSM)
				for i, r := range g.SchedulerReasons {
					ui.Text(c.Key(fmt.Sprint("reason", i)), fmt.Sprintf("%s ×%d: %s", r.Code, r.Count, r.Message)).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
				}
				for i, cs := range g.SchedulingSignature.Constraints {
					ui.Text(c.Key(fmt.Sprint("cons", i)), fmt.Sprintf("Needs %s %s %s", cs.Key, cs.Operator, strings.Join(cs.Values, ", "))).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			})
			card(c, tk, "NodePool evaluations", func() {
				if len(g.PoolEvaluations) == 0 {
					ui.Text(c, "No NodePool was evaluated.").TextColor(tk.TextSecondary)
				}
				for i, e := range g.PoolEvaluations {
					ui.Column(c.Key(fmt.Sprint("eval", i))).Gap(4).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							if action.Button(c.Key("p"), e.Pool.Name, action.ButtonProps{Size: theme.Small, Variant: action.Link}).Clicked() {
								a.capacityOpenPool(e.Pool.Name)
							}
							switch e.Result {
							case capacityapi.PoolDeclaredCompatible:
								statusTag(c, "Declarations agree", ToneHealthy)
							case capacityapi.PoolIncompatible:
								statusTag(c, "Cannot take these pods", ToneUnhealthy)
							default:
								statusTag(c, "Cannot tell", ToneNeutral)
							}
						})
						for j, ev := range e.Evidence {
							ui.Text(c.Key(fmt.Sprint("ev", j)), ev.Explanation).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
						}
						if len(e.UnknownPredicates) > 0 {
							ui.Text(c, "Not evaluated: "+strings.Join(e.UnknownPredicates, ", ")).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
						}
					})
				}
				ui.Text(c, "These compare declared rules only. Radar does not simulate the cloud's offerings or bin-packing.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			})
		})
	})
}

func (a *App) capacityActivity(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	ac := v.activity
	if msg, denied := capacityDenied(ac.err); denied {
		feedback.Alert(c, "Activity is not available to you", feedback.AlertProps{Type: feedback.Warning, Description: msg})
		return
	}
	if ac.err != nil {
		feedback.Alert(c, "Could not read activity", feedback.AlertProps{Type: feedback.Error, Description: ac.err.Error(), Selectable: true})
	}
	if !ac.ok {
		return
	}
	d := ac.data
	bounded := len(d.Observation.Gaps) > 0 || d.Coverage[capacityapi.CoverageTimeline].Status == capacityapi.CoveragePartial
	if tl, ok := d.Coverage[capacityapi.CoverageTimeline]; ok && !observed(tl) {
		feedback.Alert(c, coverageSentence(tl, "Radar's timeline"), feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined,
			Description: "Episodes are built from the changes Radar recorded, so what is listed may be incomplete."})
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		chip := func(key, label string, on bool, pick func()) {
			if ui.ButtonBase(c.Key(key)).Padding(4, 10).Radius(tk.BorderRadiusSM).
				Background(map[bool]ui.Color{true: tk.FillSecondary, false: tk.FillQuaternary}[on]).Children(func() {
				ui.Text(c, label).FontSize(tk.FontSizeSM)
			}).Clicked() {
				pick()
			}
		}
		pick := func(t string) func() {
			return func() {
				v.activityType, v.activitySel = t, -1
				a.loadCapacityActivity("")
			}
		}
		n := func(k int) string {
			if bounded {
				return fmt.Sprintf("≥%d", k)
			}
			return fmt.Sprint(k)
		}
		total := ""
		if d.Aggregate != nil {
			total = " " + n(d.Aggregate.Total)
		}
		chip("all", "All"+total, v.activityType == "", pick(""))
		for _, t := range activityTypes {
			label := activityTypeLabel(t)
			if d.Aggregate != nil {
				tc, ok := d.Aggregate.ByType[t]
				if !ok || tc.Total == 0 {
					if v.activityType != string(t) {
						continue
					}
				}
				label += " " + n(tc.Total)
				if f := tc.ByState[capacityapi.ActivityFailed]; f > 0 {
					label += fmt.Sprintf(" · %d failed", f)
				}
			}
			chip(string(t), label, v.activityType == string(t), pick(string(t)))
		}
	})
	window := fmt.Sprintf("Observed from %s", localTime(d.Observation.StartedAt))
	if bounded {
		window += " · Radar's history has gaps, so counts are lower bounds"
	}
	ui.Text(c, window).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	eps := d.Items
	if len(eps) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Title: "No activity", Description: "Radar observed no provisioning, disruption or termination in this window."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Started", Width: 110},
		{Title: "Type", Width: 160},
		{Title: "State", Width: 190},
		{Title: "Summary", MinWidth: 260},
		{Title: "NodePool", Width: 140},
		{Title: "Took", Width: 70},
	}
	v.activityTable.Selected = &v.activitySel
	v.activityTable.Key = func(i int) any { return eps[i].ID }
	ui.Box(c).Height(float32(min(48+36*len(eps), 340))).Shrink(0).Children(func() {
		ui.Table(c, webTable(c, &v.activityTable), webCols(cols), len(eps), func(row, col int) {
			e := eps[row]
			switch col {
			case 0:
				ui.Text(c, ago(e.StartedAt)).TextColor(tk.TextSecondary).Tooltip(localTime(e.StartedAt))
			case 1:
				ui.Text(c, activityTypeLabel(e.Type)).SingleLine()
			case 2:
				statusTag(c, activityStateLabel(e.State), activityStateTone(e.State))
			case 3:
				ui.Text(c, e.Summary).SingleLine().Tooltip(e.Summary)
			case 4:
				if e.Pool != nil {
					ui.Text(c, e.Pool.Ref.Name).SingleLine().TextColor(tk.TextSecondary)
				}
			case 5:
				ui.Text(c, durationText(e.DurationSeconds)).TextColor(tk.TextSecondary)
			}
		}).Fill()
	})
	if d.Page.HasMore {
		if action.Button(c.Key("more"), map[bool]string{true: "Loading…", false: "Load more"}[v.activityMore], action.ButtonProps{Size: theme.Small}).Clicked() && !v.activityMore {
			a.loadCapacityActivity(d.Page.NextCursor)
		}
	}
	if v.activitySel >= 0 && v.activitySel < len(eps) {
		e := eps[v.activitySel]
		ui.Scroll(c.Key("episode")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			card(c, tk, e.Summary, func() {
				refs := func(label string, r *capacityapi.ResourceIdentity) {
					if r == nil {
						return
					}
					if action.Button(c.Key(label), label+" "+r.Ref.Name, action.ButtonProps{Size: theme.Small, Variant: action.Link}).Clicked() {
						if r.Ref.Kind == "NodePool" {
							a.capacityOpenPool(r.Ref.Name)
						} else {
							a.openRef(r.Ref.Kind, r.Ref.Group, r.Ref.Namespace, r.Ref.Name)
						}
					}
				}
				ui.Row(c).Gap(8).Wrap().Children(func() {
					refs("NodePool", e.Pool)
					refs("NodeClaim", e.Claim)
					refs("Node", e.Node)
				})
				for i, ev := range e.Evidence {
					ui.Row(c.Key(fmt.Sprint("ev", i))).Gap(10).Children(func() {
						ui.Text(c, localTime(ev.At)).Width(150).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
						msg := orDefault(ev.RawReason, ev.ReasonCode)
						if ev.RawMessage != "" {
							msg += ": " + ev.RawMessage
						}
						if ev.Confidence != capacityapi.ConfidenceHigh {
							msg += " (inferred)"
						}
						ui.Text(c, msg).Grow(1).MinWidth(0).FontSize(tk.FontSizeSM).Selectable()
					})
				}
				if e.EvidenceMeta.Truncated {
					ui.Text(c, fmt.Sprintf("+%d more pieces of evidence", e.EvidenceMeta.Total-e.EvidenceMeta.Returned)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			})
		})
	}
}
