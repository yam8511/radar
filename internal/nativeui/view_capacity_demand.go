package nativeui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// capDemandSubjectLive marks a Demand the subject link just opened. The
// frame's own links set demandSel to -1 and know nothing of the owner and
// pod filters, so -1 on arrival means a link without a subject.
const capDemandSubjectLive = -2

// capDemandOpen is the web's /capacity/demand?state=&pool=&owner=&pod= link.
func (a *App) capDemandOpen(state capacityapi.DemandState, pool, owner, pod string) {
	a.capacityShowDemandIn(state, pool)
	s := a.capB()
	s.owner, s.pod = owner, pod
	a.capacity.demandSel = capDemandSubjectLive
}

// capDemandSet replaces one filter in place, as the web's replace-navigation
// of the search parameters does.
func (a *App) capDemandSet(state capacityapi.DemandState, pool, owner, pod string) {
	v, s := a.capacity, a.capB()
	v.demandState, v.demandPool, s.owner, s.pod = string(state), pool, owner, pod
}

func capDemandStateBadge(c *ui.Context, st capacityapi.DemandState) ui.Element {
	sev := "neutral"
	switch st {
	case capacityapi.DemandBlocked:
		sev = "error"
	case capacityapi.DemandHeld:
		sev = "info"
	case capacityapi.DemandAwaitingCapacity:
		sev = "warning"
	}
	return capBadge(c, demandStateLabel(st), sev)
}

func capDemandEvalBadge(c *ui.Context, r capacityapi.PoolEvaluationResult) ui.Element {
	switch r {
	case capacityapi.PoolDeclaredCompatible:
		return capBadge(c, "Declared compatible", "neutral")
	case capacityapi.PoolIncompatible:
		return capBadge(c, "Declared incompatible", "warning")
	}
	return capBadge(c, "Unknown", "neutral")
}

// capDemandPill is the web's FilterPill.
func capDemandPill(c *ui.Context, p *palette, label string, on bool) bool {
	b := ui.ButtonBase(c).Label(label).Padding(3, 10).Radius(999).Shrink(0).Cursor(ui.CursorPointer).Border(1, cond(on, p.Accent, p.Border))
	switch {
	case on:
		b.Background(p.AccentMuted)
	case b.Hovered():
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(cond(on, p.AccentText, p.Text2)).SingleLine()
	})
	return b.Clicked()
}

// capDemandHeading is the web's small upper-case section label.
func capDemandHeading(c *ui.Context, p *palette, text string) ui.Element {
	return ui.Text(c, strings.ToUpper(text)).FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).SingleLine()
}

// capacityDemand is the web's CapacityDemand: pending pods grouped by
// scheduling signature, each group's evidence and its pools' verdicts.
func (a *App) capacityDemand(c *ui.Context, tk *theme.Tokens) {
	v, s, p := a.capacity, a.capB(), a.pal()
	switch v.demandSel {
	case -1:
		s.owner, s.pod = "", ""
		v.demandSel = 0
	case capDemandSubjectLive:
		v.demandSel = 0
	}
	state := capDemandValidState(v.demandState)
	q := capDemandQuery{State: string(state), Pool: v.demandPool, Owner: s.owner, Pod: s.pod}
	if s.demand.key != q.key() || s.demand.key == "" {
		s.demand.reset(q.key())
		s.expanded, s.evalOpen = nil, nil
	}
	if !a.switching() {
		c.After(min(capRefresh, homeStep))
		capPagedPoll(a, &s.demand, func(r capacityapi.DemandResponse) bool { return r.State == capacityapi.IntegrationSyncing },
			func(ctx context.Context, cursor string) (capacityapi.DemandResponse, error) {
				q.Cursor = cursor
				return a.client.CapacityDemandPage(ctx, q)
			})
	}
	subjectScoped := s.owner != "" || s.pod != ""
	resp, have := s.demand.page()
	err := s.demand.read.err
	if q.Pool != "" && !have && capNotFound(err) {
		capEmptyScreen(c, p, lucide.TriangleAlert(), "NodePool not found",
			"This link evaluates demand against NodePool “"+q.Pool+"”, which no longer exists. It may have been removed or belongs to another cluster context.", func() {
				ui.Row(c).Justify(ui.Center).Children(func() {
					if a.settingsButton(c.Key("all"), "Show all pending demand", setBrand, false) {
						a.capDemandSet(state, "", s.owner, s.pod)
					}
				})
			})
		return
	}
	var kueue func()
	if have {
		if text, link := capDemandKueueNotice(resp.KueueAdmission, subjectScoped); text != "" {
			kueue = func() { a.capDemandKueue(c.Key("kueue"), p, text, link) }
		}
	}
	blockErr := err
	if have {
		blockErr = nil
	}
	if !have || resp.State != capacityapi.IntegrationAvailable {
		if have && resp.State == capacityapi.IntegrationNotDetected && kueue != nil {
			ui.Column(c.Key("blocked")).Grow(1).Basis(0).MinHeight(0).Padding(12, 20).Gap(12).Children(func() {
				kueue()
				capBlock(c, p, have, resp.State, resp.Coverage, blockErr, "Loading pending capacity demand…")
			})
			return
		}
		if capBlock(c, p, have, resp.State, resp.Coverage, blockErr, "Loading pending capacity demand…") {
			return
		}
	}
	sc := ui.Scroll(c.Key("capacity-demand")).Grow(1).Basis(0).MinHeight(0)
	width := sc.LayoutBounds().W
	sc.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != width {
			c.Invalidate()
		}
	})
	wide := width >= capPoolWideAt
	sc.Children(func() {
		ui.Column(c).Padding(12, 20, 20, 20).Gap(16).MinWidth(0).Children(func() {
			a.capDemandHead(c, p, resp, state, subjectScoped)
			if kueue != nil {
				kueue()
			}
			a.capDemandNotices(c, p, resp, state, subjectScoped)
			a.capDemandFilters(c, p, resp, state)
			a.capDemandBody(c, tk, p, resp, state, subjectScoped, wide)
		})
	})
}

func (a *App) capDemandHead(c *ui.Context, p *palette, resp capacityapi.DemandResponse, state capacityapi.DemandState, subjectScoped bool) {
	v, s := a.capacity, a.capB()
	ui.Row(c.Key("head")).GapX(16).GapY(8).Wrap().AlignItems(ui.Start).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
		ui.Column(c).Gap(6).Grow(1).Basis(0).MinWidth(240).Children(func() {
			ui.Row(c).GapX(12).GapY(4).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(func() {
				if capLink(c.Key("back"), p, "← Capacity", "") {
					a.capacityGo(capTabOverview)
				}
				ui.Text(c, "Demand").FontSize(18).FontWeight(600).TextColor(p.Text).Shrink(0)
				sub := "Pending pods grouped by scheduling signature"
				if h := capDemandHeader(resp, state, subjectScoped); h != "" {
					sub += " · " + h
				}
				ui.Text(c, sub).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
			})
			capScopeBadges(c, capCov(resp.Coverage, capacityapi.CoveragePods))
			ui.Text(c, "Evaluations cover Karpenter NodePools only — “blocked” means no NodePool can take it, not that no node can.").
				FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		})
		ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
			if capLink(c.Key("activity"), p, "Activity timeline →", "") {
				a.capacityShowActivity(v.demandPool)
			}
			a.capFreshness(c, p, resp.GeneratedAt, s.demand.read.loading, func() { s.demand.due = nil })
		})
	})
}

// capDemandKueue is the Kueue notice, with its way to the Overview's card.
func (a *App) capDemandKueue(c *ui.Context, p *palette, text string, link bool) {
	pgScreenNotice(c, p, func() {
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			if link && capLink(c.Key("kueue-link"), p, "Inspect Kueue admission on Capacity overview →", "") {
				a.capacityGo(capTabOverview)
			}
		})
	})
}

func (a *App) capDemandNotices(c *ui.Context, p *palette, resp capacityapi.DemandResponse, state capacityapi.DemandState, subjectScoped bool) {
	v, s := a.capacity, a.capB()
	err := s.demand.read.err
	if s.demand.recovered {
		capNotice(c.Key("recovered"), p, "Capacity data changed; showing the latest results.")
	}
	if err != nil && !capCursorInvalid(err) {
		capRefreshError(c.Key("refresh"), p, err)
	}
	pods := capCov(resp.Coverage, capacityapi.CoveragePods)
	if capCovLowerBound(pods) {
		capNotice(c.Key("lower"), p, "≥ "+capCoverageMessage(pods, "Pending pod demand")+". Groups outside "+capNamespaceCoverage(pods)+
			" are invisible — every count on this page is a lower bound, not a total.")
	}
	filter := func(key, lead, name, tail, action string, clear func()) {
		pgScreenNotice(c.Key(key), p, func() {
			ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Row(c).GapX(4).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(func() {
					ui.Text(c, lead).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
					ui.Text(c, name).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
					ui.Text(c, tail).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
				})
				if capLink(c.Key("clear"), p, action, "") {
					clear()
				}
			})
		})
	}
	const allDemand = "only — the state counts below describe all observed demand, not just this workload."
	if s.owner != "" {
		filter("owner", "Showing pending demand for", capDemandOwnerName(s.owner), allDemand, "Show all demand",
			func() { a.capDemandSet(state, v.demandPool, "", s.pod) })
	}
	if s.pod != "" {
		filter("pod", "Showing pending demand for", capDemandPodLabel(s.pod), allDemand, "Show all demand",
			func() { a.capDemandSet(state, v.demandPool, s.owner, "") })
	}
	if v.demandPool != "" {
		filter("pool", "Evaluated against NodePool", v.demandPool,
			"— each group's evaluation shows this pool's perspective; states and counts stay fleet-wide.", "Evaluate against all NodePools",
			func() { a.capDemandSet(state, "", s.owner, s.pod) })
	}
}

func (a *App) capDemandFilters(c *ui.Context, p *palette, resp capacityapi.DemandResponse, state capacityapi.DemandState) {
	v, s := a.capacity, a.capB()
	lower := capCovLowerBound(capCov(resp.Coverage, capacityapi.CoveragePods))
	ui.Row(c.Key("filters")).GapX(12).GapY(8).Wrap().AlignItems(ui.End).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
		ui.Row(c).Gap(6).Wrap().MinWidth(0).Shrink(1).Label("Filter demand by state").Children(func() {
			for _, pill := range capDemandStatePills {
				label := pill.label
				// Pills count from the server's rollup, which holds still as the
				// filter changes; without one they carry no number at all.
				if sum := resp.Summary; sum != nil {
					counts, ok := sum.Total, true
					if pill.state != "" {
						counts, ok = sum.ByState[pill.state]
					}
					if ok {
						label += " · " + cond(lower, "≥", "") + fmt.Sprint(counts.PodCount)
					}
				}
				if capDemandPill(c.Key(string(pill.state)+"pill"), p, label, state == pill.state) {
					a.capDemandSet(pill.state, v.demandPool, s.owner, s.pod)
				}
			}
		})
		if s.poolSel == nil || s.poolSelFor != a.context {
			s.poolSel, s.poolSelFor = &capPoolSelector{}, a.context
		}
		if pool, changed := a.capPoolSelect(c.Key("pool"), p, s.poolSel, v.demandPool, "Evaluate against", "All NodePools",
			"NodePool options unavailable; demand remains available."); changed {
			a.capDemandSet(state, pool, s.owner, s.pod)
		}
	})
}

func (a *App) capDemandBody(c *ui.Context, tk *theme.Tokens, p *palette, resp capacityapi.DemandResponse, state capacityapi.DemandState, subjectScoped, wide bool) {
	s := a.capB()
	pods := capCov(resp.Coverage, capacityapi.CoveragePods)
	if len(resp.Items) > 0 {
		ui.Column(c.Key("groups")).Gap(12).MinWidth(0).Children(func() {
			if s.expanded == nil {
				s.expanded = map[string]bool{}
			}
			for i, g := range resp.Items {
				open, set := s.expanded[g.ID]
				if !set {
					open = i == 0
				}
				if a.capDemandGroup(c.Key(g.ID), tk, p, g, open, wide) {
					s.expanded[g.ID] = !open
				}
			}
		})
	} else {
		box := func(title, detail string) {
			ui.Column(c.Key("empty")).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
				capInlineEmpty(c, p, title, detail)
			})
		}
		switch {
		case !capCovObserved(pods):
			box("Demand unavailable", capCoverageMessage(pods, "Pending pod demand"))
		case subjectScoped:
			label := capDemandOwnerName(s.owner)
			if s.owner == "" {
				label = capDemandPodLabel(s.pod)
			}
			box("No pending demand for "+label, "Its pods may have scheduled since this link was created — this is a true zero across all pending demand, not a paging artifact.")
		case state != "":
			box("No groups in “"+demandStateLabel(state)+"”", "Pending demand, if any, is in other states — the pills above carry the counts. A true zero, not a paging artifact.")
		case capCovLowerBound(pods):
			box("No pending demand observed", "Nothing is pending in the namespaces you can read — pods outside them are not visible here.")
		default:
			box("Nothing is pending", "Every pod the scheduler knows about is placed — a true zero, not a paging artifact.")
		}
	}
	pg := &s.demand
	if len(pg.history) > 0 || resp.Page.HasMore {
		prev, next := capPageControls(c.Key("pages"), p, len(pg.history)+1, len(pg.history) > 0,
			resp.Page.HasMore && resp.Page.NextCursor != "", pg.read.loading)
		switch {
		case prev:
			pg.back()
		case next:
			pg.next(resp.Page.NextCursor)
		}
	}
}

// capDemandGroup is the web's DemandGroupCard; it reports a click on its
// header, which opens or closes it.
func (a *App) capDemandGroup(c *ui.Context, tk *theme.Tokens, p *palette, g capacityapi.DemandGroup, open, wide bool) bool {
	toggled := false
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().MinWidth(0).Shrink(0).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(cond(open, "Collapse ", "Expand ")+orDefault(ownerLabel(g), "group")).Row().Justify(ui.Start).
			Gap(8).Padding(12, 16).AlignItems(ui.Start).Cursor(ui.CursorPointer).MinWidth(0)
		if head.Hovered() {
			head.Background(p.Hover.Alpha(0.5))
		}
		head.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(16).TextColor(p.Text3).MarginTop(2).Shrink(0)
			ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Row(c).MinWidth(90).Children(func() { capDemandStateBadge(c, g.State) })
					if o := g.Owner; o != nil {
						capBadge(c, o.Kind, "structural")
						if capMonoLink(c.Key("owner"), p, o.Name, "") {
							a.openRef(o.Kind, o.Group, o.Namespace, o.Name)
						}
					} else {
						ui.Text(c, "Pod without a workload owner").FontSize(14).FontWeight(500).TextColor(p.Text)
					}
					mono(c, "ns/"+g.Namespace, p.Text3)
					capBadge(c, fmt.Sprintf("%d %s", g.PodCount, cond(g.PodCount == 1, "pod", "pods")), "structural")
					if n := g.NominatedPodCount; n != nil && *n > 0 {
						capBadge(c, fmt.Sprintf("%d nominated", *n), "info").Tooltip(fmt.Sprintf("%d %s a scheduler node nomination — preemption in progress. Nomination is best-effort and can go stale; it does not change the group's state.",
							*n, cond(*n == 1, "pod holds", "pods hold")))
					}
					mono(c, orDefault(capQuantityText(&g.AggregateRequests, 4), "No requests reported"), p.Text2)
				})
				ui.Row(c).GapX(8).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(func() {
					small(c, "first "+capTimestamp(g.FirstSeen)+" · last "+capTimestamp(g.LastSeen), p.Text3)
					if len(g.SchedulerReasons) > 0 {
						ui.Text(c, "e.g. "+g.SchedulerReasons[0].Message).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Shrink(1)
					}
				})
			})
		})
		if head.Clicked() {
			toggled = true
		}
		if open {
			ui.Column(c.Key("body")).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
				a.capDemandGroupBody(c, tk, p, g, wide)
			})
		}
	})
	return toggled
}

func ownerLabel(g capacityapi.DemandGroup) string {
	if g.Owner == nil {
		return ""
	}
	return g.Owner.Kind + " " + g.Owner.Name
}

func (a *App) capDemandGroupBody(c *ui.Context, tk *theme.Tokens, p *palette, g capacityapi.DemandGroup, wide bool) {
	counts := g.PoolEvaluationCounts
	ui.Row(c.Key("pools")).GapX(4).Wrap().AlignItems(ui.Baseline).Padding(12, 16, 0, 16).MinWidth(0).Children(func() {
		small(c, "Pools:", p.Text3)
		small(c, fmt.Sprintf("%d compatible · %d incompatible · %d unknown", counts.DeclaredCompatible, counts.Incompatible, counts.Unknown), p.Text2)
		small(c, "— declared compatibility, not a scheduling guarantee", p.Text3).
			Tooltip("Declared-compatible means the pool's declared requirements, taints and resources do not rule out these pods. It is not a scheduling, capacity or availability guarantee.")
	})
	if expl, preds, pools, ok := capDemandVerdict(g); ok {
		tail := "— " + expl
		if pools > 1 {
			tail += fmt.Sprintf(" (%d of %d incompatible pools)", preds, pools)
		}
		ui.Row(c.Key("verdict")).GapX(4).Wrap().AlignItems(ui.Baseline).Padding(8, 16, 0, 16).MinWidth(0).Children(func() {
			ui.Text(c, "No pool can take this group").FontSize(14).FontWeight(500).TextColor(p.Warning)
			ui.Text(c, tail).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		})
	}
	if len(g.Issues) > 0 {
		ui.Column(c.Key("issues")).Padding(12, 16, 0, 16).MinWidth(0).Children(func() {
			ui.Column(c).Padding(12).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.5)).Gap(8).MinWidth(0).Children(func() {
				capDemandHeading(c, p, "Capacity diagnosis")
				for _, is := range g.Issues {
					ui.Row(c.Key(is.ID)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
						capPoolSeverityBadge(c, is.Severity)
						ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
							ui.Row(c).GapX(4).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(func() {
								ui.Text(c, humanizeCode(is.Reason)).FontSize(12).FontWeight(500).TextColor(p.Text)
								if is.Message != "" {
									ui.Text(c, "— "+is.Message).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
								}
							})
							if is.Cause != "" {
								ui.Text(c, "Cause: "+is.Cause).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
							}
							if is.Action != "" {
								ui.Text(c, "Next: "+is.Action).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
							}
							a.capPoolIssueEvidence(c, p, is, nil)
						})
					})
				}
			})
		})
	}
	ui.Column(c.Key("detail")).Padding(16).Gap(16).MinWidth(0).Children(func() {
		capPoolTwo(c, wide, func() { capDemandSignatureView(c, tk, p, g) }, func() { a.capDemandEvidence(c, p, g) })
	})
	ui.Column(c.Key("evals")).Padding(16).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Children(func() {
			capDemandHeading(c, p, "Pool evaluations")
			ui.Text(c, "— declared compatibility, with evidence").FontSize(11).TextColor(p.Text3)
		})
		if len(g.PoolEvaluations) == 0 {
			ui.Text(c, "No NodePools were available for evaluation.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
			return
		}
		s := a.capB()
		if s.evalOpen == nil {
			s.evalOpen = map[string]bool{}
		}
		for _, e := range g.PoolEvaluations {
			key := g.ID + "\x00" + e.Pool.Group + "/" + e.Pool.Name
			if a.capDemandEvaluation(c.Key(key), p, e, s.evalOpen[key]) {
				s.evalOpen[key] = !s.evalOpen[key]
			}
		}
		if m := g.PoolEvaluationsMeta; m.Truncated {
			ui.Text(c, fmt.Sprintf("Showing %d of %d evaluations.", m.Returned, m.Total)).FontSize(11).TextColor(p.Text3)
		}
	})
}

func capDemandSignatureView(c *ui.Context, tk *theme.Tokens, p *palette, g capacityapi.DemandGroup) {
	sig := g.SchedulingSignature
	label := func(text string) { ui.Text(c, text).FontSize(12).FontWeight(500).TextColor(p.Text3).MarginTop(8) }
	tokens := func(values []string) {
		if len(values) == 0 {
			ui.Text(c, "None").FontSize(14).TextColor(p.Text2)
			return
		}
		ui.Row(c).GapX(4).GapY(4).Wrap().MinWidth(0).Children(func() {
			for i, v := range values {
				capBadge(c.Key(i), v, "structural").Shrink(1).MinWidth(0)
			}
		})
	}
	more := func(m capacityapi.BoundedResultMeta, noun string) {
		if m.Truncated {
			ui.Text(c, fmt.Sprintf("Showing %d of %d %s.", m.Returned, m.Total, noun)).FontSize(11).TextColor(p.Text3)
		}
	}
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		capDemandHeading(c, p, "Scheduling signature")
		ui.Text(c, capDemandSignature(sig)).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0).Tooltip("Grouping fingerprint: " + g.Fingerprint)
		label("Per pod")
		capPoolQuantity(c, tk, p, &g.PerPodRequests, "No requests reported")
		label("Selectors")
		var cons []string
		for _, k := range sig.Constraints {
			t := orDefault(k.Key, k.Predicate)
			if k.Operator != "" {
				t += " " + k.Operator
			}
			if len(k.Values) > 0 {
				t += " " + strings.Join(k.Values, ", ")
			}
			cons = append(cons, t)
		}
		tokens(cons)
		more(sig.ConstraintsMeta, "constraints")
		label("Tolerations")
		var tols []string
		for _, t := range sig.Tolerations {
			text := orDefault(t.Key, "*")
			if t.Value != "" {
				text += "=" + t.Value
			}
			if t.Effect != "" {
				text += " · " + t.Effect
			}
			tols = append(tols, text)
		}
		tokens(tols)
		more(sig.TolerationsMeta, "tolerations")
	})
}

func (a *App) capDemandEvidence(c *ui.Context, p *palette, g capacityapi.DemandGroup) {
	ui.Column(c).Gap(16).MinWidth(0).Children(func() {
		ui.Column(c.Key("reasons")).Gap(8).MinWidth(0).Children(func() {
			capDemandHeading(c, p, "Evidence")
			if len(g.SchedulerReasons) == 0 {
				ui.Text(c, "No scheduler reason was observed for this group.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
			}
			for _, r := range g.SchedulerReasons {
				ui.Column(c.Key(r.Source+"-"+r.Code)).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.5)).Gap(4).MinWidth(0).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
						ui.Text(c, r.Code).Font(fontMono).FontSize(12).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
						capBadge(c, fmt.Sprintf("%d %s", r.Count, cond(r.Count == 1, "event", "events")), "structural")
					})
					if r.Message != "" {
						ui.Text(c, r.Message).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
					}
					ui.Text(c, r.Source+" · latest "+capTimestamp(r.LastSeen)).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
				})
			}
			if m := g.SchedulerReasonsMeta; m.Truncated {
				ui.Text(c, fmt.Sprintf("Showing %d of %d scheduler reasons.", m.Returned, m.Total)).FontSize(11).TextColor(p.Text3)
			}
		})
		if len(g.Pods) == 0 && !g.PodsMeta.Truncated {
			return
		}
		ui.Column(c.Key("pods")).Gap(8).MinWidth(0).Children(func() {
			capDemandHeading(c, p, "Pods")
			ui.Row(c).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				for _, pod := range g.Pods {
					r := pod.Ref
					if capMonoLink(c.Key(r.Namespace+"/"+r.Name), p, r.Name, r.Namespace+"/"+r.Name) {
						a.openRef(orDefault(r.Kind, "Pod"), r.Group, r.Namespace, r.Name)
					}
				}
				if m := g.PodsMeta; m.Truncated {
					ui.Text(c, fmt.Sprintf("showing %d of %d", m.Returned, m.Total)).FontSize(11).TextColor(p.Text3)
				}
			})
		})
	})
}

// capDemandEvaluation is the web's PoolEvaluationCard; it reports a click
// on its header.
func (a *App) capDemandEvaluation(c *ui.Context, p *palette, e capacityapi.PoolEvaluation, open bool) bool {
	toggled := false
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.4)).Clip().MinWidth(0).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(cond(open, "Collapse ", "Expand ")+e.Pool.Name).Row().Justify(ui.Start).
			GapX(8).GapY(4).Wrap().Padding(10, 12).AlignItems(ui.Center).Cursor(ui.CursorPointer).MinWidth(0)
		if head.Hovered() {
			head.Background(p.Hover.Alpha(0.5))
		}
		head.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(16).TextColor(p.Text3).Shrink(0)
			l := ui.Text(c.Key("pool"), e.Pool.Name).Font(fontMono).FontSize(14).FontWeight(500).TextColor(p.AccentText).Cursor(ui.CursorPointer).
				Role(ui.RoleLink).Focusable().Label(e.Pool.Name).Wrap().MinWidth(0).Shrink(1)
			if l.Hovered() {
				l.Underline().UnderlineOffset(2)
			}
			if l.Clicked() {
				a.capacityOpenPool(e.Pool.Name)
			}
			capDemandEvalBadge(c, e.Result)
			ui.Box(c).Grow(1)
			n := len(e.Evidence) + len(e.UnknownPredicates)
			ui.Text(c, fmt.Sprintf("%d %s%s", n, cond(n == 1, "predicate", "predicates"), cond(e.EvidenceMeta.Truncated, " · truncated", ""))).
				FontSize(11).TextColor(p.Text3).SingleLine()
		})
		if head.Clicked() {
			toggled = true
		}
		if !open {
			return
		}
		ui.Column(c.Key("body")).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
			if len(e.Evidence) == 0 && len(e.UnknownPredicates) == 0 {
				ui.Text(c, "No incompatibility evidence was recorded.").FontSize(14).TextColor(p.Text2).Padding(10, 12).Wrap().MinWidth(0)
			} else {
				capDemandEvidenceTable(c, p, e)
			}
			if m := e.EvidenceMeta; m.Truncated {
				ui.Text(c, fmt.Sprintf("Showing %d of %d incompatibility checks.", m.Returned, m.Total)).FontSize(11).TextColor(p.Text3).Padding(8, 12)
			}
			if m := e.UnknownPredicatesMeta; m.Truncated {
				ui.Text(c, fmt.Sprintf("Showing %d of %d unknown predicates.", m.Returned, m.Total)).FontSize(11).TextColor(p.Text3).Padding(0, 12, 8, 12)
			}
		})
	})
	return toggled
}

func capDemandEvidenceTable(c *ui.Context, p *palette, e capacityapi.PoolEvaluation) {
	cols := []pgScreenCol{{title: "Predicate", share: 2}, {title: "Observed", share: 2}, {title: "Expected", share: 2},
		{title: "Confidence", width: 110}, {title: "Explanation", share: 3}, {title: "Source", share: 2}}
	joined := func(vs []string) string { return orDefault(strings.Join(vs, ", "), "—") }
	text := func(s string, mono bool, ink ui.Color) {
		t := ui.Text(c, s).FontSize(cond(mono, float32(12), 14)).TextColor(ink).Wrap().MinWidth(0).Selectable()
		if mono {
			t.Font(fontMono)
		}
	}
	var rows []pgScreenRow
	for i, ev := range e.Evidence {
		rows = append(rows, pgScreenRow{key: fmt.Sprint(ev.Predicate, "-", i), cells: []func(){
			func() { text(ev.Predicate, true, p.Text) },
			func() { text(joined(ev.ObservedValues), true, p.Text2) },
			func() { text(joined(ev.ExpectedValues), true, p.Text2) },
			func() { capBadge(c, string(ev.Confidence), "structural") },
			func() { text(ev.Explanation, false, p.Text2) },
			func() { text(orDefault(ev.SourcePath, "—"), true, p.Text3) },
		}})
	}
	for _, pred := range e.UnknownPredicates {
		// The web spans "? unknown" across four columns; it sits in the first
		// of them here, the rest left empty.
		rows = append(rows, pgScreenRow{key: "unknown-" + pred, cells: []func(){
			func() { text(pred, true, p.Text) },
			func() { text("? unknown — not evaluated", true, p.Text3) },
			func() {}, func() {}, func() {},
			func() { text("—", false, p.Text3) },
		}})
	}
	capPoolTable(c, p, 900, cols, rows)
}
