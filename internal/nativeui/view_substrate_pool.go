package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

func (a *App) subPoolCrumb(c *ui.Context, p *palette) {
	a.subTplCrumb(c.Key("pool-crumb"), p, "Pools", func() { a.subGo(subPools, nil) })
}

// subPoolOpen goes to one of the pool's tabs, on its page.
func (a *App) subPoolOpen(d *detailState, tab string) {
	if d.full {
		a.setTab(tab)
		return
	}
	a.openFull(tab)
}

// subPoolActionStrip is the drawer's way to the pool's workers.
func (a *App) subPoolActionStrip(c *ui.Context, d *detailState) {
	if !isSubPool(d.item) || d.full || !d.loaded || d.err != nil {
		return
	}
	ui.Row(c.Key("pool-strip")).Shrink(0).Padding(8, 16, 0, 16).Children(func() {
		if a.settingsButton(c, "Workers", setSecondary, false) {
			a.openFull(tabPoolWorkers)
		}
	})
}

// ---- Overview

func (a *App) subPoolOverview(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	o, obj := a.subPool(d), d.read.Resource
	data, ok := o.shown()
	loading := !ok && o.read.err == nil
	unread := subPoolUnread(o, d.namespace)
	// The drawer says once, above the facts, what every row would repeat.
	once := !d.full && !loading && (!ok || !subConnected(data.APITier))
	row := cond(once, "", unread)
	cnpgScroll(c, func() {
		if ok {
			pgScreenStale(c, p, o.read.err, true, o.read.at)
		}
		if ok && data.Attention != nil {
			x := subPoolProblemOf(data)
			subTplCallout(c.Key("problem"), p, x.level, x.title, x.detail, x.next, func() {
				if x.more != "" {
					a.pgHAFold(c.Key("raw"), p, d, "pool-raw", "Details", "", false, func() { pgHASmall(c, x.more, p.Text2).Selectable() })
				}
				small(c.Key("origin"), x.origin, p.Text3)
			})
		} else {
			a.objectFactsStart(c, tk, d)
		}
		if once {
			subPoolInfo(c.Key("unread"), p, cond(ok, "Substrate’s API wasn’t read", "This pool wasn’t read"), unread)
		}
		v, h := a.subPoolHealthOf(c, d)
		fact := func(label, link string, f subPoolFact, open func(), more func(c *ui.Context)) pgHARow {
			return subTplRow(label, func(c *ui.Context) {
				ui.Column(c).Gap(6).MinWidth(0).Children(func() {
					subTplFact(c, p, f, link, open)
					if more != nil {
						more(c.Key("more"))
					}
				})
			})
		}
		workers := func() { a.subPoolOpen(d, tabPoolWorkers) }
		delivery := subPoolFact{source: "Substrate Prometheus series · last hour", level: health.LevelUnknown}
		var known bool
		if delivery.text, known = subPoolDelivery(v, h, d.namespace); known {
			delivery.level = health.LevelNeutral
		}
		var chips func(c *ui.Context)
		if ok && len(data.Templates) > 0 {
			chips = func(c *ui.Context) { a.subPoolTemplateChips(c, p, data.Templates) }
		}
		blocks := []pgHABlock{{Title: "At a glance", Rows: []pgHARow{
			fact("Provisioning", "", subPoolProvisioning(obj, data, loading, row, d.namespace), nil, nil),
			fact("Registration", "Workers", subPoolRegistration(data, row), workers, nil),
			fact("Placement capacity", "Workers", subPoolPlaceable(data, row), workers, nil),
			fact("Template matches", "All templates", subPoolTemplates(data, row), func() { a.subGo(subTemplates, nil) }, chips),
			fact("Delivery metrics", "Metrics", delivery, func() { a.subPoolOpen(d, tabMetrics) }, nil),
		}}}
		if ok {
			if s := subPoolCoverageLine(data); s != "" {
				blocks[0].Draw = func(c *ui.Context) { pgHASmall(c, s, p.Text3).Selectable() }
			}
			if len(data.Workers) > 0 && !subCoverageUnread(data.Coverage.Workers) {
				blocks = append(blocks, pgHABlock{Title: "Placement", Draw: func(c *ui.Context) { a.subPoolPlacement(c, p, d, data) }})
			}
		}
		a.pgHABlocks(c, p, d.full, append(blocks, pgHABlock{Title: "About", Rows: subPoolAbout(obj, false)}))
		a.subPoolConditionsCard(c.Key("conditions"), p, d)
		a.objectFactsEnd(c, d)
	})
}

func (a *App) subPoolConditionsCard(c *ui.Context, p *palette, d *detailState) {
	conds := subPoolConditions(d.read.Resource)
	fold := func(c *ui.Context) {
		summary := "No conditions reported"
		if len(conds) > 0 {
			summary = fmt.Sprintf("%d reported · status.sandboxClasses[].conditions", len(conds))
		}
		a.pgHAFold(c, p, d, "pool-conditions", "Sandbox class conditions", summary, false, func() {
			if len(conds) == 0 {
				small(c, "No status.sandboxClasses[].conditions reported.", p.Text3)
				return
			}
			a.pgHAConditionRows(c, p, conds)
		})
	}
	if d.full {
		cnpgCard(c, p, "", nil, func() { fold(c) })
		return
	}
	fold(c)
}

func subPoolInfo(c *ui.Context, p *palette, title, text string) {
	ink := p.Info
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Shrink(0).Children(func() {
		ui.Icon(c, lucide.Info()).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0)
			pgHASmall(c, text, p.Text2).Selectable()
		})
	})
}

func (a *App) subPoolTemplateChips(c *ui.Context, p *palette, refs []substrate.Ref) {
	ui.Row(c).Gap(6).Wrap().MinWidth(0).Children(func() {
		for _, r := range refs {
			if label := subTemplateFilter(r); subTplChip(c.Key(label), p, label, "Template "+label, nil) {
				a.subOpenTemplate(r)
			}
		}
	})
}

// ---- Placement

func (a *App) subPoolPlacement(c *ui.Context, p *palette, d *detailState, data *subPoolDetail) {
	workers := subPoolByPod(data.Workers)
	col := ui.Column(c).Gap(10).MinWidth(0)
	two := d.full && col.LayoutBounds().W >= 760
	col.Draw(func(_ *ui.Painter, r ui.Rect) {
		if d.full && two != (r.W >= 760) {
			c.Invalidate()
		}
	})
	col.Children(func() {
		if subCoverageInPart(data.Coverage.Workers) {
			pgHASmall(c.Key("partial"), "Observed workers only · "+subCoverageReason(data.Coverage.Workers, "workers")+".", p.Text2).Selectable()
		}
		switch {
		case len(workers) > subPoolCardLimit:
			a.subPoolWorkerRows(c.Key("rows"), p, workers)
		case two:
			for i := 0; i < len(workers); i += 2 {
				ui.Row(c.Key(workers[i].Name)).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
					for j := i; j < i+2; j++ {
						ui.Box(c.Key(j - i)).Grow(1).Basis(0).MinWidth(0).Children(func() {
							if j < len(workers) {
								a.subPoolWorkerCard(c, p, workers[j])
							}
						})
					}
				})
			}
		default:
			for _, w := range workers {
				a.subPoolWorkerCard(c.Key(w.Name), p, w)
			}
		}
		subPoolLegend(c.Key("legend"), p)
		ui.Box(c.Key("slot")).Tooltip(subTerms["slot"]).Children(func() {
			pgHASmall(c, "A slot holds one actor. Placement also uses CPU and memory.", p.Text3)
		})
		if nodes := subPoolNodes(workers); len(nodes) > 0 {
			ui.Row(c.Key("nodes")).GapX(24).GapY(8).Wrap().PaddingTop(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
				for _, n := range nodes {
					a.subPoolNodeLinks(c.Key(n), p, n)
				}
			})
		}
	})
}

// subPoolNodeLinks are what a node's loss stops, and what state it alone holds.
func (a *App) subPoolNodeLinks(c *ui.Context, p *palette, node string) {
	ui.Column(c).Gap(2).MinWidth(0).Children(func() {
		ui.Text(c, node).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		ui.Row(c).GapX(12).Wrap().Children(func() {
			if pgHALink(c.Key("running"), p, "Actors running on this node →") {
				a.subShowActors(map[string]string{"node": node, "nodeHas": "running"})
			}
			ui.Box(c.Key("snapshots")).Tooltip("Actors whose newest snapshot is stored only on this node: losing the node, not just this worker Pod, loses that state.").Children(func() {
				if pgHALink(c, p, "Snapshots only on this node →") {
					a.subShowActors(map[string]string{"node": node, "nodeHas": "localSnapshot"})
				}
			})
		})
	})
}

func subPoolWorkerState(c *ui.Context, p *palette, w subWorkerRow) {
	ui.Row(c).GapX(6).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		subWorkerChip(w).draw(c.Key("badge"))
		if s := subWorkerHeld(w); s != "" && w.State != substrate.WorkerActive {
			small(c.Key("held"), s, p.Text3)
		}
		if s := subWorkerLost(w); s != "" {
			small(c.Key("lost"), s, p.Text2)
		}
	})
}

func (a *App) subPoolWorkerCard(c *ui.Context, p *palette, w subWorkerRow) {
	_, free, _, _ := subWorkerSlots(w)
	ui.Column(c).Padding(12).Gap(6).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).GapX(8).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if vlScreenLink(c.Key("pod"), p, w.Pod, 14).Font(fontMono).TruncateMiddle().Tooltip(w.Pod).Grow(1).Clicked() {
				a.openRef("Pod", "", w.Namespace, w.Pod)
			}
			subPoolWorkerState(c.Key("state"), p, w)
		})
		switch {
		case w.Actors == nil:
			pgHASmall(c.Key("unread"), "Actors were not read, so which actor holds each slot is unknown.", p.Text3)
		case len(w.Actors)+free == 0 && w.Capacity != nil && w.Capacity.Actors == 0:
			pgHASmall(c.Key("zero"), "0 slots: the worker reports no actor capacity, so Substrate places nothing here.", p.Text3)
		default:
			if len(w.Actors) > 0 {
				ui.Row(c.Key("cells")).Gap(4).Wrap().MinWidth(0).Children(func() {
					for _, x := range w.Actors {
						a.subPoolActorCell(c.Key(subRefText(x.ref())), p, x)
					}
				})
			}
			pgHASmall(c.Key("slots"), subWorkerSlotsText(w), p.Text2)
		}
		ui.Row(c.Key("where")).GapX(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if w.Node == "" {
				ui.Text(c.Key("node"), "node unknown").Font(fontMono).FontSize(12).TextColor(p.Text3)
			} else if vlScreenLink(c.Key("node"), p, w.Node, 12).Font(fontMono).TruncateMiddle().Clicked() {
				a.openRef("Node", "", "", w.Node)
			}
			if w.Capacity != nil && w.Allocated != nil {
				small(c.Key("reserved"), "· "+subWorkerUsage(w, "cpu")+" CPU · "+subWorkerUsage(w, "memory")+" reserved", p.Text3).Tooltip(subWorkerReserved)
			}
		})
		if w.PodReady != nil && *w.PodReady && w.State == substrate.WorkerUnavailable {
			pgHASmall(c.Key("mismatch"), "Its Pod is Ready, so the worker, not Kubernetes, is refusing work.", p.Text2)
		}
		if w.PodTerminating {
			pgHASmall(c.Key("terminating"), "Its Pod is terminating, so Kubernetes doesn’t count it as ready.", p.Text2)
		}
	})
}

// subPoolActorCell is one filled slot. A lost sandbox is told apart by a mark
// too, not only by its color.
func (a *App) subPoolActorCell(c *ui.Context, p *palette, x subWorkerActor) {
	label, agent := subCompactActor(x.Name, x.Kagent)
	lost := x.impact() == substrate.ImpactRestarted
	b := ui.ButtonBase(c).Label(x.Name+", "+subPoolActorState(x)).Tooltip(subPoolActorTip(x)).Row().Justify(ui.Start).Width(152).Gap(6).Padding(4, 6).Radius(6).AlignItems(ui.Center).
		Border(1, p.Border).Cursor(ui.CursorPointer).MinWidth(0)
	b.Background(cond(b.Hovered(), p.Hover, p.Base))
	b.Children(func() {
		ui.Box(c).Size(4, 12).Radius(2).Shrink(0).Background(subFill(p, subWorkerTone(x)))
		ui.Text(c, label).Font(fontMono).FontSize(11).TextColor(cond(lost, p.Error, p.Text)).SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
		if agent != "" {
			ui.Text(c, agent).FontSize(11).TextColor(p.Text3).SingleLine().MinWidth(0).Shrink(2)
		}
		if lost {
			ui.Box(c).Grow(1)
			ui.Icon(c, lucide.Unlink()).FontSize(12).TextColor(p.Error).Shrink(0)
		}
	})
	if b.Clicked() {
		a.subOpenSubject(substrate.Subject{Kind: substrate.SubjectActor, Atespace: x.Atespace, Name: x.Name})
	}
}

// subPoolWorkerRows is a pool with more workers than fit as cards.
func (a *App) subPoolWorkerRows(c *ui.Context, p *palette, workers []subWorkerRow) {
	wideTable(c, p, 620, func() {
		for i, w := range workers {
			ui.Row(c.Key(w.Name)).Gap(12).Padding(8, 12).AlignItems(ui.Center).BorderWidth(cond[float32](i > 0, 1, 0), 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
				ui.Box(c.Key("pod")).Grow(14).Basis(0).MinWidth(0).Children(func() {
					if vlScreenLink(c, p, w.Pod, 13).Font(fontMono).TruncateMiddle().Tooltip(w.Pod).Clicked() {
						a.openRef("Pod", "", w.Namespace, w.Pod)
					}
				})
				ui.Box(c.Key("state")).Width(150).Shrink(0).MinWidth(0).Children(func() { subPoolWorkerState(c, p, w) })
				subPoolSlotBar(c.Key("bar"), p, w)
				ui.Box(c.Key("slots")).Width(210).Shrink(0).MinWidth(0).Children(func() {
					l := ui.Text(c, subWorkerSlotsText(w)).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Wrap().MinWidth(0)
					if l.Hovered() {
						l.Underline()
					}
					if l.Clicked() {
						a.subShowActors(map[string]string{"worker": w.Pod, "pool": w.poolKey()})
					}
				})
			})
		}
	}).Background(p.Surface)
}

// subPoolSlotBar is a worker's filled slots, one segment per color of the
// cards.
func subPoolSlotBar(c *ui.Context, p *palette, w subWorkerRow) {
	_, free, _, _ := subWorkerSlots(w)
	var levels []health.Level
	n := map[health.Level]int{}
	for _, x := range w.Actors {
		l := subWorkerTone(x)
		if n[l]++; n[l] == 1 {
			levels = append(levels, l)
		}
	}
	ui.Row(c).Grow(10).Basis(0).Height(8).Radius(4).Background(p.Elevated).ClipX().MinWidth(60).Children(func() {
		for _, l := range levels {
			ui.Box(c.Key(string(l))).Grow(float32(n[l])).Basis(0).Height(8).Background(subFill(p, l))
		}
		ui.Box(c.Key("free")).Grow(float32(free)).Basis(0)
	})
}

func subPoolLegend(c *ui.Context, p *palette) {
	ui.Row(c).GapX(16).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		for _, x := range []struct{ label, state, impact string }{
			{"running", substrate.StateRunning, ""},
			{"its worker is unavailable", substrate.StateRunning, substrate.ImpactUnavailable},
			{"its worker is draining", substrate.StateRunning, substrate.ImpactDraining},
			{"resuming, suspending or reverting", substrate.StateResuming, ""},
			{"crashed, still assigned", substrate.StateCrashed, ""},
			{"sandbox lost: its worker restarted under it", substrate.StateRunning, substrate.ImpactRestarted},
		} {
			ui.Row(c.Key(x.label)).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(4, 12).Radius(2).Background(subFill(p, subPlacementLevel(x.state, x.impact)))
				if x.impact == substrate.ImpactRestarted {
					ui.Icon(c, lucide.Unlink()).FontSize(12).TextColor(p.Error)
				}
				small(c, x.label, p.Text3)
			})
		}
	})
}

// ---- The page's own tabs

func (a *App) subPoolWorkersTab(c *ui.Context, p *palette, d *detailState) {
	o := a.subPool(d)
	data, ok := o.shown()
	if !ok && o.read.err == nil {
		pgScreenLoading(c, p, "Loading workers…")
		return
	}
	cnpgScroll(c, func() {
		if !ok || !subConnected(data.APITier) {
			subNotice(c.Key("unread"), p, subPoolUnread(o, d.namespace))
			return
		}
		pgScreenStale(c, p, o.read.err, true, o.read.at)
		a.subWorkerTable(c.Key("table"), p, o.open, data.Workers, data.Coverage, nil, false, func() {
			title := "No workers registered"
			if k := data.Pool.Kubernetes; k != nil && k.Desired != nil {
				title += fmt.Sprintf(" · %d desired", *k.Desired)
			}
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
			if s := subPoolNoWorkersLink(data); s != "" && vlScreenLink(c.Key("why"), p, s, 14).Clicked() {
				a.setTab(tabOverview)
			}
		})
	})
}

// subPoolSpecTab is what the spec asks and what the controller reports, each
// with its path.
func (a *App) subPoolSpecTab(c *ui.Context, p *palette, d *detailState) {
	obj := d.read.Resource
	count := func(label string, path ...string) pgHARow {
		value := pgFaint("Unreported")
		if n, ok := num(obj, path...); ok {
			value = pgTxt(fmt.Sprint(n))
		}
		src := pgLine(pgFaint(strings.Join(path, ".")))
		src.Small = true
		return pgRow(label, pgLine(value), src)
	}
	selector := pgFaint("Unreported")
	if s := str(obj, "status", "selector"); s != "" {
		selector = pgTxt(s)
	}
	cnpgScroll(c, func() {
		a.pgHABlocks(c, p, true, []pgHABlock{
			{Title: "Desired by spec", Rows: append([]pgHARow{count("Workers", "spec", "replicas")}, subPoolAbout(obj, true)...)},
			{Title: "Reported by controller", Rows: []pgHARow{count("Worker replicas", "status", "replicas"), count("Ready replicas", "status", "readyReplicas"), pgRow("Worker selector", pgLine(selector))}},
		})
		a.subPoolConditionsCard(c.Key("conditions"), p, d)
		for i, s := range sectionsFor(d.item, obj, time.Now()) {
			if s.Title == "Metadata" {
				a.overviewSection(c.Key(i), d, s)
			}
		}
	})
}
