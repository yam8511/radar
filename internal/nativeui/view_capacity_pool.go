package nativeui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// capPoolWideAt is the content width from which the page's cards pair up,
// as the web's lg breakpoint does beside the sidebar.
const capPoolWideAt = 800

// capPoolPoll keeps the pool's detail current while its page is drawn. A
// pool that no longer exists is not asked for again.
func (a *App) capPoolPoll(c *ui.Context, s *capPoolState) {
	v := a.capacity
	if a.switching() || capNotFound(v.poolData.err) {
		return
	}
	if s.detailDue == nil {
		s.detailDue = map[string]time.Time{}
		if v.poolData.loading {
			// The frame's own read of this pool is under way.
			s.detailDue["detail"] = time.Now().Add(capRefresh)
		}
	}
	every := capRefresh
	if v.poolData.ok && v.poolData.data.State == capacityapi.IntegrationSyncing {
		every = capSyncRefresh
	}
	c.After(min(every, homeStep))
	name := v.pool
	pollRead(a, s.detailDue, "detail", &v.poolData, every, func(ctx context.Context) (capacityapi.PoolDetailResponse, error) {
		return a.client.CapacityPool(ctx, name)
	}, func() { s.detailAt = time.Now() })
}

// capacityPoolPage is the web's CapacityPoolDetail: one NodePool's ledger,
// workloads, members and configuration.
func (a *App) capacityPoolPage(c *ui.Context, tk *theme.Tokens) {
	v, s, p := a.capacity, a.capB(), a.pal()
	name := v.pool
	if s.pool != name {
		s.pool, s.members, s.detailDue, s.conditions = name, nil, nil, false
	}
	a.capPoolPoll(c, s)
	pd := &v.poolData
	if capNotFound(pd.err) {
		a.capPoolNotFound(c, p, name)
		return
	}
	if capBlock(c, p, pd.ok, pd.data.State, pd.data.Coverage, pd.err, "Loading "+name+"…") {
		return
	}
	resp := pd.data
	if np := capCov(resp.Coverage, capacityapi.CoverageNodePools); !capCovObserved(np) {
		capEmptyScreen(c, p, lucide.Layers3(), "NodePool inventory unavailable", capCoverageMessage(np, "NodePool inventory"), nil)
		return
	}
	pool := resp.Pool
	if pool == nil {
		capEmptyScreen(c, p, lucide.CircleHelp(), "NodePool unavailable", "The Capacity API did not return an observation for this NodePool.", nil)
		return
	}
	sc := ui.Scroll(c.Key("capacity-pool")).TrackScroll(&v.poolScroll).Grow(1).Basis(0).MinHeight(0)
	width := sc.LayoutBounds().W
	sc.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != width {
			c.Invalidate()
		}
	})
	wide := width >= capPoolWideAt
	sc.Children(func() {
		ui.Column(c).Padding(12, 20, 20, 20).Gap(20).MinWidth(0).Children(func() {
			a.capPoolHeader(c, tk, p, resp, pool)
			if pd.err != nil {
				capRefreshError(c, p, pd.err)
			}
			a.capPoolTabs(c, p, name)
			switch v.poolSection {
			case capPoolWorkloads:
				a.capPoolWorkloads(c, tk, p, name)
			case capPoolMembers:
				a.capPoolMembersTab(c, tk, p, name)
			case capPoolConfiguration:
				a.capPoolConfiguration(c, p, pool, wide)
			default:
				a.capPoolSummaryTab(c, tk, p, pool, wide)
			}
		})
	})
}

func (a *App) capPoolNotFound(c *ui.Context, p *palette, name string) {
	ui.Scroll(c.Key("pool-gone")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Row(c).Padding(12, 20, 20, 20).Justify(ui.Center).Children(func() {
			ui.Column(c).MaxWidth(576).Grow(1).MinWidth(0).Children(func() {
				capSection(c, p, "Not found", "", nil, true, func() {
					ui.Text(c, "NodePool “"+name+"” no longer exists. It may have been deleted since this link was created. Claims it owned appear as orphans in the Overview until they drain.").
						FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
					if capLink(c.Key("back"), p, "← Back to Capacity overview", "") {
						a.capacityGo(capTabOverview)
					}
				})
			})
		})
	})
}

func (a *App) capPoolHeader(c *ui.Context, tk *theme.Tokens, p *palette, resp capacityapi.PoolDetailResponse, pool *capacityapi.PoolObservation) {
	v, s := a.capacity, a.capB()
	ui.Row(c.Key("head")).GapX(16).GapY(8).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
		ui.Row(c.Key("who")).GapX(12).GapY(8).Wrap().AlignItems(ui.Center).MinWidth(0).Shrink(1).Children(func() { a.capPoolIdentity(c, p, pool) })
		ui.Row(c.Key("tools")).GapX(12).GapY(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			capScopeBadges(c, capCov(resp.Coverage, capacityapi.CoveragePods))
			if capLink(c.Key("activity"), p, "Pool activity →", "") {
				a.capacityShowActivity(v.pool)
			}
			if capLink(c.Key("drawer"), p, "Resource drawer →", "Raw resource, YAML, events") {
				r := pool.Resource.Ref
				a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
			}
			a.capFreshness(c, p, resp.GeneratedAt, v.poolData.loading, func() { delete(s.detailDue, "detail") })
		})
	})
	if nc := pool.NodeClass; nc != nil {
		ui.Row(c.Key("nodeclass")).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			small(c, "NodeClass", p.Text2)
			if capMonoLink(c.Key("nc"), p, nc.Reference.Kind+"/"+nc.Reference.Name, "") {
				a.openRef(nc.Reference.Kind, nc.Reference.Group, "", nc.Reference.Name)
			}
			capPoolReadyBadge(c, nc.Ready)
		})
	}
}

func (a *App) capPoolIdentity(c *ui.Context, p *palette, pool *capacityapi.PoolObservation) {
	if capLink(c.Key("overview"), p, "← Overview", "") {
		a.capacityGo(capTabOverview)
	}
	capBadge(c, "NodePool", "structural")
	ui.Text(c, pool.Resource.Ref.Name).Font(fontMono).FontSize(16).FontWeight(600).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
	capPoolReadyBadge(c, pool.Ready)
	if pool.Mode != capacityapi.PoolModeUnknown && pool.Mode != "" {
		capBadge(c, string(pool.Mode), "structural")
	}
	gen := fmt.Sprintf("generation %d", pool.Generation)
	if pool.ObservedGeneration != nil {
		gen += fmt.Sprintf(" · observed %d", *pool.ObservedGeneration)
	}
	mono(c, gen, p.Text3).Tooltip("metadata.generation vs status.observedGeneration")
	if pool.ObservedGeneration != nil && *pool.ObservedGeneration != pool.Generation {
		capBadge(c, "Stale generation", "warning").Tooltip("The controller has not yet observed the latest spec. Status below may describe the previous generation.")
	}
}

func (a *App) capPoolTabs(c *ui.Context, p *palette, name string) {
	v := a.capacity
	tabs := make([]webTab, len(capPoolSections))
	sel := 0
	for i, t := range capPoolSections {
		tabs[i] = webTab{label: t.label}
		if t.id == v.poolSection {
			sel = i
		}
	}
	ui.ScrollHorizontal(c.Key("tabs")).Shrink(0).Children(func() {
		if a.webTabs(c, tabs, &sel) {
			a.capacityOpenPoolSection(name, capPoolSections[sel].id)
		}
	})
}

// --- Summary

func (a *App) capPoolSummaryTab(c *ui.Context, tk *theme.Tokens, p *palette, pool *capacityapi.PoolObservation, wide bool) {
	denied := capCovDenied(capCov(pool.Coverage, capacityapi.CoveragePods))
	// The Overview's signals link here as "Diagnose pool", so a pool with
	// issues leads with them; a healthy pool's posture keeps its place below,
	// as reordering a normal state reads as unstable.
	first := len(pool.Issues) > 0
	issues := func() {
		capSection(c.Key("issues"), p, "Issues & conditions", "", nil, true, func() { a.capPoolPosture(c, tk, p, pool) })
	}
	if first {
		issues()
	}
	a.capPoolLedger(c.Key("ledger"), tk, p, pool, denied, wide)
	capPoolTwo(c.Key("cards"), wide,
		func() {
			capSection(c, p, "Lifecycle", "", nil, true, func() { capPoolLifecycle(c, p, pool, denied, wide) })
		},
		func() {
			capSection(c, p, "Composition", "", nil, true, func() { capPoolComposition(c, p, pool) })
		},
		func() {
			capSection(c, p, "Workload attribution", "", nil, true, func() { a.capPoolAttribution(c, tk, p, pool, denied) })
		},
		func() {
			capSection(c, p, "Actual usage", "", nil, true, func() {
				capPoolUsageDetail(c, p, pool.Ledger.ActualUsage, capCov(pool.Coverage, capacityapi.CoverageNodeMetrics))
			})
		},
	)
	if !first {
		issues()
	}
}

func (a *App) capPoolLedger(c *ui.Context, tk *theme.Tokens, p *palette, pool *capacityapi.PoolObservation, denied, wide bool) {
	capSection(c, p, "Capacity ledger", "every column is a different concept — they are never combined into one number", nil, false, func() {
		if pool.Nodes != nil && pool.Nodes.Total == 0 {
			ui.Text(c.Key("zero"), "No nodes exist in this pool right now — the observed columns are true zeros, and Configured limit is the ceiling provisioning would run against.").
				FontSize(12).TextColor(p.Text2).Padding(12, 16, 0, 16).Wrap().MinWidth(0)
		}
		cols := []pgScreenCol{{title: "Resource", width: 150}}
		for _, col := range capPoolLedgerColumns {
			cols = append(cols, pgScreenCol{title: col.header, tip: col.tip, share: 1})
		}
		keys := capPoolLedgerKeys(pool.Ledger)
		var rows []pgScreenRow
		for _, r := range keys {
			cells := []func(){func() { ui.Text(c, resourceLabel(r)).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine() }}
			for _, col := range capPoolLedgerColumns {
				cell := capPoolLedgerCell(col.key, pool.Ledger, r, denied, pool.Coverage)
				cells = append(cells, func() { capPoolLedgerValue(c, tk, p, cell) })
			}
			rows = append(rows, pgScreenRow{key: r, label: resourceLabel(r), cells: cells})
		}
		if len(rows) == 0 {
			capPoolTable(c.Key("table"), p, 980, cols, nil)
			ui.Text(c.Key("none"), "No ledger dimensions were reported for this pool.").FontSize(14).TextColor(p.Text3).Padding(10, 12)
		} else {
			capPoolTable(c.Key("table"), p, 980, cols, rows)
		}
		if lp := pool.Ledger.LimitPressure; len(lp) > 0 {
			per := cond(wide, 3, 1)
			ui.Column(c.Key("pressure")).Padding(12, 16).Gap(16).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
				for i := 0; i < len(lp); i += per {
					ui.Row(c.Key(i)).Gap(16).MinWidth(0).Children(func() {
						for j := i; j < i+per; j++ {
							ui.Column(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Children(func() {
								if j < len(lp) {
									capPoolPressure(c, p, lp[j])
								}
							})
						}
					})
				}
			})
		}
		ui.Text(c.Key("sources"), "Sources: nodepool spec/status · node allocatable · pod list requests · metrics API. Granularity: aggregate per pool; unallocated is aggregate subtraction, not bin-packed, and does not prove another pod can schedule. Certainty glyphs: = exact · ≥ lower bound · ≤ upper bound (a difference computed from a lower-bound input) · ? unknown. Hover any value for its definition, certainty and source.").
			FontSize(11).LineHeight(1.6).TextColor(p.Text3).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Wrap().MinWidth(0)
	})
}

// capPoolLedgerValue draws one cell: a value with its certainty, or the
// muted words that stand in for one.
func capPoolLedgerValue(c *ui.Context, tk *theme.Tokens, p *palette, cell capPoolCell) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		var t ui.Element
		if cell.muted {
			t = ui.Text(c, cell.text).FontSize(12).TextColor(p.Text3).SingleLine()
		} else {
			t = mono(c, cell.text, p.Text)
		}
		if cell.tip != "" {
			t.Tooltip(cell.tip)
		}
		if cell.cert != "" {
			capCertaintyGlyph(c, tk, cell.cert, "")
		}
		if cell.after != "" {
			mono(c, cell.after, p.Text3)
		}
	})
}

// capPoolTable is the web's workspace table inside a section card: the head
// on a tinted band, rows divided, wider than the card scrolls sideways.
func capPoolTable(c *ui.Context, p *palette, minWidth float32, cols []pgScreenCol, rows []pgScreenRow) {
	box := ui.ScrollHorizontal(c).MinWidth(0)
	last := box.LayoutBounds().W
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != last {
			c.Invalidate()
		}
	})
	box.Children(func() {
		ui.Column(c).Shrink(0).Width(max(minWidth, last)).Children(func() {
			ui.Row(c.Key("head")).Background(p.Base.Alpha(0.6)).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				for i, k := range cols {
					k.size(ui.Box(c.Key(i))).Padding(10, 12).Children(func() {
						t := ui.Text(c, strings.ToUpper(k.title)).FontSize(11).FontWeight(500).LetterSpacing(0.3).TextColor(p.Text3).Wrap().MinWidth(0)
						if k.tip != "" {
							t.Tooltip(k.tip)
						}
					})
				}
			})
			for i, r := range rows {
				e := ui.Row(c.Key(r.key)).AlignItems(ui.Start)
				if i > 0 {
					e.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
				}
				if e.Hovered() {
					e.Background(p.Hover.Alpha(0.5))
				}
				e.Children(func() {
					for j := 0; j < len(cols); j++ {
						// A nil cell after a cell is covered by it, as a colSpan:
						// the cell takes the columns' basis and shares together.
						k, end := cols[j], j+1
						for end < len(cols) && end < len(r.cells) && r.cells[end] == nil {
							k.width, k.share = k.width+cols[end].width, k.share+cols[end].share
							end++
						}
						cell := ui.Column(c.Key(j))
						if end-j > 1 {
							cell.Grow(k.share).Basis(k.width).MinWidth(0)
						} else {
							k.size(cell)
						}
						cell.Padding(10, 12).Gap(2).AlignItems(ui.Start).MinWidth(0).Children(r.cells[j])
						j = end - 1
					}
				})
			}
		})
	})
}

func capPoolLifecycle(c *ui.Context, p *palette, pool *capacityapi.PoolObservation, denied, wide bool) {
	per := cond(wide, 4, 2)
	label := func(text string) { ui.Text(c, text).FontSize(12).FontWeight(500).TextColor(p.Text3) }
	ui.Column(c.Key("nodes")).Gap(8).MinWidth(0).Children(func() {
		label("Nodes")
		n := pool.Nodes
		if n == nil {
			ui.Text(c, capCoverageMessage(capCov(pool.Coverage, capacityapi.CoverageNodes), "Node lifecycle")).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
			return
		}
		if op := n.Operational; op != nil {
			capPoolMiniGrid(c, per, []func(){
				func() { capPoolMiniCount(c, p, "Ready", op.Ready) },
				func() { capPoolMiniCount(c, p, "Not ready", op.NotReady) },
				func() { capPoolMiniCount(c, p, "Cordoned", op.Cordoned) },
				func() { capPoolMiniCount(c, p, "Removing", op.Removing) },
			})
			if op.RemovingUnhealthy > 0 {
				ui.Text(c, fmt.Sprintf("%d removing %s critical pressure or prolonged removal.", op.RemovingUnhealthy, cond(op.RemovingUnhealthy == 1, "node has", "nodes have"))).
					FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
			}
			return
		}
		capPoolMiniGrid(c, per, []func(){
			func() { capPoolMiniCount(c, p, "Ready", n.Ready) },
			func() { capPoolMiniCount(c, p, "Not ready", n.NotReady) },
			func() { capPoolMiniCount(c, p, "Cordoned", n.Cordoned) },
			func() { capPoolMiniCount(c, p, "Terminating", n.Terminating) },
		})
		ui.Text(c, "Readiness counts only; removal status is unavailable from this Radar.").FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
	})
	ui.Column(c.Key("claims")).Gap(8).MinWidth(0).Children(func() {
		label("Claims")
		cl := pool.Claims
		if cl == nil {
			ui.Text(c, capCoverageMessage(capCov(pool.Coverage, capacityapi.CoverageNodeClaims), "Claim lifecycle")).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
			return
		}
		var cells []func()
		for _, x := range []struct {
			label string
			n     int
		}{{"Pending", cl.Pending}, {"Launched", cl.Launched}, {"Registered", cl.Registered}, {"Initialized", cl.Initialized},
			{"Ready", cl.Ready}, {"Failed", cl.Failed}, {"Terminating", cl.Terminating}} {
			cells = append(cells, func() { capPoolMiniCount(c, p, x.label, x.n) })
		}
		capPoolMiniGrid(c, per, cells)
	})
	ui.Column(c.Key("pods")).Gap(4).MinWidth(0).Children(func() {
		label("Scheduled pods on this pool")
		var count *int
		if pool.Workloads != nil {
			count = &pool.Workloads.ScheduledPodCount
		}
		text, tip := capPoolScheduledPods(count, denied, capCov(pool.Coverage, capacityapi.CoveragePods))
		t := ui.Text(c, text).Font(fontMono).FontSize(14).TextColor(p.Text).Wrap().MinWidth(0)
		if tip != "" {
			t.Tooltip(tip)
		}
	})
}

func capPoolComposition(c *ui.Context, p *palette, pool *capacityapi.PoolObservation) {
	comp := pool.Composition
	if pool.Nodes == nil || comp == nil {
		ui.Text(c, capCoverageMessage(capCov(pool.Coverage, capacityapi.CoverageNodes), "Fleet composition")).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		return
	}
	values := func(bs []capacityapi.CompositionBucket, count bool) []string {
		out := make([]string, 0, len(bs))
		for _, b := range bs {
			if count {
				out = append(out, fmt.Sprintf("%s · %d", b.Value, b.Count))
			} else {
				out = append(out, b.Value)
			}
		}
		return out
	}
	capPoolTokens(c, p, "Capacity type", values(comp.CapacityTypes, true), "None reported")
	capPoolTokens(c, p, "Zones", values(comp.Zones, false), "None reported")
	capPoolTokens(c, p, "Instance types", values(comp.InstanceTypes, false), "None — scaled to zero")
	capPoolTokens(c, p, "Architectures", values(comp.Architectures, false), "None reported")
	capPoolTokens(c, p, "Images", values(comp.Images, false), "None reported")
}

func (a *App) capPoolAttribution(c *ui.Context, tk *theme.Tokens, p *palette, pool *capacityapi.PoolObservation, denied bool) {
	if denied {
		ui.Row(c).Children(func() { capPoolDeniedBadge(c) })
		return
	}
	w := pool.Workloads
	if !capCovObserved(capCov(pool.Coverage, capacityapi.CoverageWorkloads)) || w == nil {
		ui.Text(c, capCoverageMessage(capCov(pool.Coverage, capacityapi.CoverageWorkloads), "Workload attribution")).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		return
	}
	name := pool.Resource.Ref.Name
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		if len(w.TopScheduled) == 0 {
			ui.Text(c, "No workloads were attributed to this pool.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		}
		ui.Column(c.Key("top")).MinWidth(0).Children(func() {
			for i, t := range w.TopScheduled {
				o := t.Owner
				b := ui.ButtonBase(c.Key(fmt.Sprint(i, o.Kind, o.Namespace, o.Name))).Label(o.Kind+"/"+o.Name).Row().Justify(ui.Start).
					GapX(8).GapY(2).Wrap().AlignItems(ui.Baseline).Padding(6, 0).Cursor(ui.CursorPointer).MinWidth(0)
				if i < len(w.TopScheduled)-1 {
					b.BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle)
				}
				hover := b.Hovered()
				b.Children(func() {
					ui.Text(c, o.Kind+"/"+o.Name).Font(fontMono).FontSize(12).TextColor(cond(hover, p.AccentText, p.Text)).Grow(1).Basis(0).MinWidth(120).Wrap()
					small(c, o.Namespace, p.Text3)
					mono(c, fmt.Sprintf("%d pods", t.PodCount), p.Text2)
					capPoolQuantity(c, tk, p, t.Requests, "—")
				})
				if b.Clicked() {
					a.openRef(o.Kind, o.Group, o.Namespace, o.Name)
				}
			}
		})
		if w.WorkloadCount > len(w.TopScheduled) && capLink(c.Key("all"), p, fmt.Sprintf("All %d workloads →", w.WorkloadCount), "") {
			a.capacityOpenPoolSection(name, capPoolWorkloads)
		}
		ui.Column(c.Key("pending")).MarginTop(8).PaddingTop(8).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
			small(c, "Pending demand", p.Text3)
			if n := w.PendingEligibleGroupCount; n > 0 {
				ui.Text(c, fmt.Sprintf("%d %s declared eligible for this pool.", n, cond(n == 1, "group awaiting capacity is", "groups awaiting capacity are"))).
					FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
				if capLink(c.Key("demand"), p, "Evaluate in Demand →", "") {
					a.capDemandOpen("", name, "", "")
				}
				return
			}
			ui.Text(c, "No pending pods are declared eligible for this pool.").FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
		})
	})
}

// capPoolPosture is the web's PostureView: the pool's issues and facts, and
// the controller conditions behind them, folded while issues cover them.
func (a *App) capPoolPosture(c *ui.Context, tk *theme.Tokens, p *palette, pool *capacityapi.PoolObservation) {
	s := a.capB()
	visible := capPoolVisibleIssues(pool.Issues)
	if len(pool.Facts) == 0 && len(visible) == 0 && len(pool.Conditions) == 0 {
		ui.Text(c, "No capacity-specific posture facts or controller conditions were reported.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		return
	}
	name := pool.Resource.Ref.Name
	if len(pool.Facts) > 0 || len(visible) > 0 {
		ui.Column(c.Key("signals")).Gap(6).MinWidth(0).Children(func() {
			for _, is := range visible {
				ui.Row(c.Key(is.ID)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
					capPoolSeverityBadge(c, is.Severity)
					ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
						text := humanizeCode(is.Reason)
						if is.Message != "" {
							text += " — " + is.Message
						}
						ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
						r := pool.Resource.Ref
						if !(is.Group == r.Group && is.Kind == r.Kind && is.Namespace == r.Namespace && is.Name == r.Name) {
							if capLink(c.Key("inspect"), p, "Inspect "+is.Kind+"/"+is.Name+" →", "") {
								a.openRef(is.Kind, is.Group, is.Namespace, is.Name)
							}
						}
						if capPoolProvisionReasons[is.Reason] && capLink(c.Key("episodes"), p, "View provisioning episodes →", "") {
							a.capacity.act.reset(capActivityFilters{pool: name, typ: string(capacityapi.ActivityProvision)})
							a.capacityGo(capTabActivity)
						}
						if is.Cause != "" {
							ui.Text(c, "Cause: "+is.Cause).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
						}
						if is.Action != "" {
							ui.Text(c, "Next: "+is.Action).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
						}
						a.capPoolIssueEvidence(c, p, is, func() { a.capacityOpenPoolSection(name, capPoolMembers) })
					})
				})
			}
			for i, f := range pool.Facts {
				ui.Row(c.Key(fmt.Sprint("fact", i))).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
					ui.Text(c, "·").FontSize(14).TextColor(p.Text3)
					text := f.Summary
					if f.Detail != "" {
						text += " — " + f.Detail
					}
					ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
				})
			}
		})
	}
	if len(pool.Conditions) == 0 {
		return
	}
	folded := len(visible) > 0
	ui.Column(c.Key("conditions")).Gap(6).MinWidth(0).Children(func() {
		if folded {
			if capLink(c.Key("toggle"), p, fmt.Sprintf("%s controller conditions (%d)", cond(s.conditions, "Hide", "Show"), len(pool.Conditions)), "") {
				s.conditions = !s.conditions
			}
		} else {
			ui.Text(c, "Controller conditions").FontSize(12).FontWeight(500).TextColor(p.Text3)
		}
		if folded && !s.conditions {
			return
		}
		for _, cd := range pool.Conditions {
			ui.Row(c.Key(cd.Type)).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				capPoolConditionBadge(c, cd.Status)
				ui.Text(c, cd.Type).FontSize(12).FontWeight(500).TextColor(p.Text)
				if cd.Reason != "" {
					small(c, cd.Reason, p.Text2)
				}
			})
		}
	})
}

// --- Workloads, nodes and claims

// capPoolMemberPage is the web's MemberPage: one paged member list with the
// states the inventory can be in.
func (a *App) capPoolMemberPage(c *ui.Context, p *palette, name string, typ capacityapi.MemberType, title, empty string, minWidth float32,
	cols []pgScreenCol, row func(capacityapi.PoolMember, capacityapi.CoverageBySource) []func()) {
	s := a.capB()
	if s.members == nil {
		s.members = map[capacityapi.MemberType]*capPaged[capacityapi.MemberListResponse]{}
	}
	pg := s.members[typ]
	if pg == nil {
		pg = &capPaged[capacityapi.MemberListResponse]{}
		pg.reset(name + "\x00" + string(typ))
		s.members[typ] = pg
	}
	if !a.switching() {
		c.After(min(capRefresh, homeStep))
		capPagedPoll(a, pg, func(r capacityapi.MemberListResponse) bool { return r.State == capacityapi.IntegrationSyncing },
			func(ctx context.Context, cursor string) (capacityapi.MemberListResponse, error) {
				return a.client.CapacityPoolMembers(ctx, name, typ, capPoolMembersLimit, cursor)
			})
	}
	resp, have := pg.page()
	paging := have && (len(pg.history) > 0 || resp.Page.HasMore)
	sub := ""
	if paging {
		sub = fmt.Sprintf("Page %d", len(pg.history)+1)
	}
	var cov *capacityapi.SourceCoverage
	if have {
		cov = capCov(resp.Coverage, capPoolMemberSource(typ))
	}
	band := func(key string, body func()) {
		ui.Column(c.Key(key)).Padding(8, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(body)
	}
	capSection(c.Key(string(typ)), p, title, sub, nil, false, func() {
		if pg.recovered {
			band("recovered", func() { capNotice(c, p, "Capacity data changed; showing the latest results.") })
		}
		if err := pg.read.err; err != nil && have && !capCursorInvalid(err) {
			band("refresh", func() { capRefreshError(c, p, err) })
		}
		if have && capCovLowerBound(cov) && len(resp.Items) > 0 {
			band("lower", func() { capNotice(c, p, capCoverageMessage(cov, title)+".") })
		}
		switch {
		case !have && pg.read.err != nil:
			capInlineEmpty(c, p, title+" unavailable", pg.read.err.Error())
			return
		case !have:
			ui.Text(c.Key("loading"), "Loading "+title+"…").FontSize(14).TextColor(p.Text3).Padding(24, 16)
			return
		}
		switch resp.State {
		case capacityapi.IntegrationSyncing:
			capInlineEmpty(c, p, "Inventory is syncing", "Counts below will fill in as the watch catches up.")
		case capacityapi.IntegrationDenied:
			capInlineEmpty(c, p, "Inventory denied", capCoverageMessage(cov, title))
		case capacityapi.IntegrationAvailable, capacityapi.IntegrationNotDetected:
			if len(resp.Items) == 0 {
				if capCovObserved(cov) {
					capInlineEmpty(c, p, "No "+title, empty)
				} else {
					capInlineEmpty(c, p, title+" unavailable", capCoverageMessage(cov, title))
				}
				return
			}
			var rows []pgScreenRow
			for _, it := range resp.Items {
				cells := row(it, resp.Coverage)
				if cells == nil {
					continue
				}
				r := it.Resource.Ref
				rows = append(rows, pgScreenRow{key: r.Group + "/" + r.Kind + "/" + r.Namespace + "/" + r.Name, cells: cells})
			}
			capPoolTable(c.Key("table"), p, minWidth, cols, rows)
			if paging {
				ui.Row(c.Key("pager")).Padding(10, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Justify(ui.End).Children(func() {
					busy := pg.read.loading
					prev, next := capPoolPager(c, p, len(pg.history) > 0 && !busy, resp.Page.HasMore && resp.Page.NextCursor != "" && !busy)
					switch {
					case prev:
						pg.back()
					case next:
						pg.next(resp.Page.NextCursor)
					}
				})
			}
		}
	})
}

// capPoolPager is MemberPage's Previous and Next, without a page label.
func capPoolPager(c *ui.Context, p *palette, prevOn, nextOn bool) (prev, next bool) {
	btn := func(key, label string, on bool) bool {
		b := ui.ButtonBase(c.Key(key)).Label(label).Padding(6, 12).Radius(8).Border(1, p.Border).Disabled(!on)
		if on {
			b.Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(p.Hover)
			}
		}
		b.Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(cond(on, p.Text2, p.Text2.Alpha(0.5)))
		})
		return on && b.Clicked()
	}
	ui.Row(c).Gap(8).Children(func() {
		prev = btn("prev", "Previous", prevOn)
		next = btn("next", "Next", nextOn)
	})
	return prev, next
}

func (a *App) capPoolWorkloads(c *ui.Context, tk *theme.Tokens, p *palette, name string) {
	cols := []pgScreenCol{
		{title: "Kind", width: 130}, {title: "Workload", share: 2}, {title: "Namespace", share: 1}, {title: "Pods", width: 70},
		{title: "Aggregate requests", share: 2}, {title: "Nodes used", tip: "Distinct nodes this workload's scheduled pods run on", width: 110},
	}
	a.capPoolMemberPage(c, p, name, capacityapi.MemberWorkload, "Workloads on this pool", "No workloads were observed on this NodePool.", 860, cols,
		func(it capacityapi.PoolMember, _ capacityapi.CoverageBySource) []func() {
			w := it.Workload
			if w == nil {
				return nil
			}
			o := w.Owner
			ns := orDefault(o.Namespace, orDefault(it.Resource.Ref.Namespace, "—"))
			return []func(){
				func() {
					if o.Kind != "" {
						capBadge(c, o.Kind, "structural")
					} else {
						capBadge(c, "Unowned", "neutral")
					}
				},
				func() {
					if capMonoLink(c, p, o.Name, o.Name) {
						a.openRef(o.Kind, o.Group, o.Namespace, o.Name)
					}
				},
				func() { mono(c, ns, p.Text) },
				func() { mono(c, fmt.Sprint(w.PodCount), p.Text) },
				func() { capPoolQuantity(c, tk, p, w.Requests, "—") },
				func() {
					mono(c, fmt.Sprint(w.NodesMeta.Total), p.Text).Tooltip("Count of distinct nodes running this workload's scheduled pods")
				},
			}
		})
}

func (a *App) capPoolMembersTab(c *ui.Context, tk *theme.Tokens, p *palette, name string) {
	nodeCols := []pgScreenCol{
		{title: "Node", share: 2}, {title: "Readiness", width: 150}, {title: "Instance", share: 1}, {title: "Type", width: 100},
		{title: "Zone", share: 1}, {title: "Arch", width: 80}, {title: "Allocatable", share: 2}, {title: "Requests", share: 2},
		{title: "Usage", share: 2}, {title: "Pods", tip: "Shown only when Pods were actually observed", width: 80},
	}
	a.capPoolMemberPage(c.Key("nodes"), p, name, capacityapi.MemberNode, "Nodes",
		"No nodes — this pool may be scaled to zero. For a dynamic pool this is a valid state.", 1240, nodeCols,
		func(it capacityapi.PoolMember, cov capacityapi.CoverageBySource) []func() {
			n := it.Node
			if n == nil {
				return nil
			}
			pods := capCov(cov, capacityapi.CoveragePods)
			podsDenied, podsLower := capCovDenied(pods), capCovLowerBound(pods)
			dash := func(s string) string { return orDefault(s, "—") }
			return []func(){
				func() {
					r := it.Resource.Ref
					if capMonoLink(c, p, r.Name, r.Name) {
						a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
					}
				},
				func() { capPoolNodeBadge(c, n) },
				func() { mono(c, dash(n.InstanceType), p.Text) },
				func() { mono(c, dash(n.CapacityType), p.Text) },
				func() { mono(c, dash(n.Zone), p.Text) },
				func() { mono(c, dash(n.Architecture), p.Text) },
				func() { capPoolQuantity(c, tk, p, n.Allocatable, "—") },
				func() {
					if podsDenied {
						small(c, "Unavailable", p.Text3).Tooltip("Pod access denied — not zero")
						return
					}
					capPoolQuantity(c, tk, p, n.ScheduledRequests, "—")
				},
				func() { capPoolUsageInline(c, p, n.ActualUsage, capCov(cov, capacityapi.CoverageNodeMetrics)) },
				func() {
					text := "—"
					switch {
					case podsDenied:
						text = "Unknown"
					case n.PodCount != nil:
						text = cond(podsLower, "≥ ", "") + fmt.Sprint(*n.PodCount)
					}
					mono(c, text, p.Text).Tooltip(cond(podsDenied, "Pod access denied — the count is unknown, not zero", "Observed via pod list"))
				},
			}
		})
	claimCols := []pgScreenCol{
		{title: "Claim", share: 2}, {title: "Lifecycle", width: 130},
		{title: "Node", tip: "The controller-reported node name is preserved even when the Node object is not readable", share: 2},
		{title: "Status capacity", share: 2}, {title: "Conditions", share: 2},
	}
	a.capPoolMemberPage(c.Key("claims"), p, name, capacityapi.MemberClaim, "NodeClaims",
		"No claims. For a dynamic pool at zero this is a valid state.", 1080, claimCols,
		func(it capacityapi.PoolMember, cov capacityapi.CoverageBySource) []func() {
			cl := it.Claim
			if cl == nil {
				return nil
			}
			return []func(){
				func() {
					r := it.Resource.Ref
					if capMonoLink(c, p, r.Name, r.Name) {
						a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
					}
				},
				func() { capPoolClaimBadge(c, cl.Stage) },
				func() {
					switch {
					case cl.Node != nil:
						r := cl.Node.Ref
						if capMonoLink(c, p, r.Name, r.Name) {
							a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
						}
					case cl.NodeName != "":
						mono(c, cl.NodeName, p.Text2).Tooltip(capCoverageMessage(capCov(cov, capacityapi.CoverageNodes), "Node details"))
					default:
						small(c, "—", p.Text3)
					}
				},
				func() { capPoolQuantity(c, tk, p, cl.Capacity, "—") },
				func() {
					ui.Text(c, capPoolConditionSummary(cl.Conditions)).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
				},
			}
		})
}

// --- Configuration

func (a *App) capPoolConfiguration(c *ui.Context, p *palette, pool *capacityapi.PoolObservation, wide bool) {
	cfg, dis := pool.Configuration, pool.Disruption
	dash := func(s string) string { return orDefault(s, "—") }
	capPoolTwo(c.Key("config"), wide,
		func() {
			capSection(c, p, "Effective configuration", "", nil, true, func() {
				weight, replicas := "—", "— (dynamic pool)"
				if cfg.Weight != nil {
					weight = fmt.Sprint(*cfg.Weight)
				}
				if cfg.Replicas != nil {
					replicas = fmt.Sprint(*cfg.Replicas)
				}
				capPoolRows(c, p, [][2]string{{"Mode", string(pool.Mode)}, {"Weight", weight}, {"Static replicas", replicas},
					{"Expiry", dash(cfg.ExpireAfter)}, {"Termination grace", dash(cfg.TerminationGracePeriod)}})
				if nc := pool.NodeClass; nc != nil {
					ui.Column(c.Key("nodeclass")).PaddingTop(12).Gap(4).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
						ui.Text(c, "NodeClass").FontSize(12).FontWeight(500).TextColor(p.Text3)
						ui.Row(c).GapX(8).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
							if capMonoLink(c.Key("nc"), p, nc.Reference.Kind+"/"+nc.Reference.Name, "") {
								a.openRef(nc.Reference.Kind, nc.Reference.Group, "", nc.Reference.Name)
							}
							capPoolReadyBadge(c, nc.Ready)
							if nc.Ready == nil {
								ui.Text(c, capCoverageMessage(capCov(pool.Coverage, capacityapi.CoverageNodeClasses), "NodeClass readiness")).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
							}
						})
					})
				}
			})
		},
		func() {
			capSection(c, p, "Requirements", "", nil, false, func() {
				if len(cfg.Requirements) == 0 {
					capInlineEmpty(c, p, "No requirements", "This NodePool declares no scheduling requirements.")
					return
				}
				cols := []pgScreenCol{{title: "Key", share: 2}, {title: "Op", width: 100}, {title: "Values", share: 2}, {title: "minValues", width: 100}}
				var rows []pgScreenRow
				for _, r := range cfg.Requirements {
					values := dash(strings.Join(r.Values, ", "))
					minValues := "—"
					if r.MinValues != nil {
						minValues = fmt.Sprint(*r.MinValues)
					}
					rows = append(rows, pgScreenRow{key: r.Key + "-" + r.Operator, cells: []func(){
						func() {
							ui.Text(c, r.Key).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
						},
						func() { small(c, r.Operator, p.Text) },
						func() {
							ui.Text(c, values).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
						},
						func() { mono(c, minValues, p.Text) },
					}})
				}
				capPoolTable(c, p, 520, cols, rows)
			})
		},
		func() {
			capSection(c, p, "Disruption", "", nil, true, func() {
				capPoolRows(c, p, [][2]string{{"Consolidation policy", dash(dis.ConsolidationPolicy)}, {"Consolidate after", dash(dis.ConsolidateAfter)}})
				if len(dis.Budgets) == 0 {
					return
				}
				ui.Column(c.Key("budgets")).PaddingTop(12).Gap(4).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
					ui.Text(c, "Budgets").FontSize(12).FontWeight(500).TextColor(p.Text3).MarginBottom(2)
					for i, b := range dis.Budgets {
						text := b.Nodes
						if len(b.Reasons) > 0 {
							text += " · " + strings.Join(b.Reasons, ", ")
						}
						if b.Schedule != "" {
							text += " · " + b.Schedule
						}
						if b.Duration != "" {
							text += " · " + b.Duration
						}
						ui.Text(c.Key(i), text).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
					}
				})
			})
		},
		func() {
			capSection(c, p, "Labels & taints", "", nil, true, func() {
				keys := make([]string, 0, len(cfg.Labels))
				for k := range cfg.Labels {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				labels := make([]string, 0, len(keys))
				for _, k := range keys {
					labels = append(labels, k+"="+cfg.Labels[k])
				}
				taints := func(ts []capacityapi.Taint) []string {
					out := make([]string, 0, len(ts))
					for _, t := range ts {
						out = append(out, capPoolTaint(t))
					}
					return out
				}
				capPoolTokens(c, p, "Labels", labels, "None")
				capPoolTokens(c, p, "Taints", taints(cfg.Taints), "None")
				capPoolTokens(c, p, "Startup taints", taints(cfg.StartupTaints), "None")
			})
		},
	)
}
