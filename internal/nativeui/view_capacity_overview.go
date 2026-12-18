package nativeui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// capOverviewScreen is the web UI's CapacityOverview.
func (a *App) capOverviewScreen(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	p := a.pal()
	a.capPollOverview(c)
	ov := v.overview
	d := ov.data
	surface := ov.ok && (capCovObserved(capCov(d.Coverage, capacityapi.CoverageNodes)) || len(d.Groups) > 0 ||
		len(d.OrphanAutoscalerGroups) > 0 || len(d.Summary.Managers) > 0)
	withSurface := ov.ok && (d.State == capacityapi.IntegrationNotDetected || d.State == capacityapi.IntegrationDenied) && surface
	if !withSurface && capBlock(c, p, ov.ok, d.State, d.Coverage, ov.err, "Loading capacity overview…") {
		return
	}
	karpenter := d.State == capacityapi.IntegrationAvailable
	if karpenter && !capCovObserved(capCov(d.Coverage, capacityapi.CoverageNodePools)) {
		capEmptyScreen(c, p, lucide.Layers3(), "NodePool inventory unavailable", capCoverageMessage(capCov(d.Coverage, capacityapi.CoverageNodePools), "NodePool inventory"), nil)
		return
	}
	s := d.Summary
	cov := d.Coverage
	podsDenied := capCovDenied(capCov(cov, capacityapi.CoveragePods))
	kueue := d.KueueAdmission
	sched := s.ClusterScheduling
	scope := capSchedCluster
	if sched == nil {
		scope = capSchedKarpenter
		if karpenter {
			sched = s.Scheduling
		}
	}
	var pending *capacityapi.QuantityObservation
	if !podsDenied {
		pending = s.AggregateDemand
	}
	scroll := &v.scroll
	scrollTo := func(y float32) { scroll.ScrollTo(0, max(0, y), ui.Smooth) }
	var inventoryY, kueueY float32
	box := capScrollable(c, scroll, func() {
		a.capOverviewHeader(c, tk, p, d)
		if v.explain {
			a.capExplainDialog(c, p, kueue != nil)
		}
		if ov.err != nil {
			capRefreshError(c, p, ov.err)
		}
		if capCovDenied(capCov(cov, capacityapi.CoverageNodePools)) {
			capNotice(c, p, "Karpenter view unavailable — your identity cannot list NodePools. The cluster capacity below is derived from nodes and pods only; the NodePool detail, Demand, and Activity screens stay unavailable.")
		}
		a.capKpis(c, tk, p, d, karpenter, podsDenied, func() { scrollTo(inventoryY) }, func() { scrollTo(kueueY) })
		if sched != nil {
			a.capSchedulingCard(c, tk, p, sched, pending, scope)
		}
		capPendingChips(c, tk, p, s, podsDenied, capCov(cov, capacityapi.CoveragePods))
		if kueue != nil {
			k := ui.Column(c.Key("kueue")).MinWidth(0)
			k.Children(func() { a.capKueueAdmissionCard(c, tk, kueue) })
			kueueY = k.LayoutBounds().Y
		}
		if karpenter {
			a.capSignals(c, tk, p, s, podsDenied)
		}
		inv := ui.Column(c.Key("inventory")).MinWidth(0)
		showScaleDown := capShowScaleDown(d)
		inv.Children(func() { a.capNodeGroups(c, tk, p, d, showScaleDown) })
		inventoryY = inv.LayoutBounds().Y
		if len(d.OrphanAutoscalerGroups) > 0 {
			capOrphans(c, tk, p, d.OrphanAutoscalerGroups, d.OrphanAutoscalerGroupsMeta, showScaleDown)
		}
	})
	// Anchors are where the sections sit in the content, so that the tiles'
	// links scroll to them whatever is scrolled now.
	top := box.LayoutBounds().Y - scroll.Y + 8
	inventoryY -= top
	kueueY -= top
}

func capShowScaleDown(d capacityapi.OverviewResponse) bool {
	for _, g := range d.Groups {
		for _, ch := range g.Children {
			if ch.ScaleDown != nil {
				return true
			}
		}
	}
	for _, ch := range d.OrphanAutoscalerGroups {
		if ch.ScaleDown != nil {
			return true
		}
	}
	return false
}

func (a *App) capOverviewHeader(c *ui.Context, tk *theme.Tokens, p *palette, d capacityapi.OverviewResponse) {
	v := a.capacity
	ui.Row(c.Key("header")).GapX(16).GapY(8).Wrap().AlignItems(ui.Start).Justify(ui.SpaceBetween).Children(func() {
		ui.Column(c).Gap(4).MinWidth(0).Shrink(1).Children(func() {
			ui.Row(c).GapX(12).GapY(4).Wrap().AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, "Capacity overview").FontSize(18).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "cluster capacity posture · read-only diagnosis").FontSize(12).TextColor(p.Text3)
			})
			if capLink(c.Key("explain"), p, "Scheduling capacity ≠ actual usage — how to read these numbers", "") {
				v.explain = true
			}
		})
		ui.Row(c).GapX(8).GapY(4).Wrap().AlignItems(ui.Center).Children(func() {
			capScopeBadges(c, capCov(d.Coverage, capacityapi.CoverageNodes))
			a.capFreshness(c, p, d.GeneratedAt, v.overview.loading, func() {
				clear(v.due)
				c.Invalidate()
			})
		})
	})
}

func (a *App) capExplainDialog(c *ui.Context, p *palette, kueue bool) {
	v := a.capacity
	cards := capExplainCards
	if kueue {
		cards = append(append([]capExplainCard{}, capExplainCards...), capKueueExplainCard)
	}
	w, _ := c.Size()
	if !overlayDialog(c.Key("explain-dialog"), p, "How to read capacity numbers", 768, func(panel ui.Element, close func()) {
		ui.Row(c).Padding(16, 24).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
			ui.Icon(c, lucide.Layers3()).FontSize(20).TextColor(p.AccentText)
			ui.Text(c, "How to read these numbers").FontSize(18).FontWeight(600).TextColor(p.Text).Grow(1)
			if dialogClose(c) {
				close()
			}
		})
		ui.Scroll(c.Key("explain-body")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Padding(20, 24).Gap(16).Children(func() {
				ui.Text(c, "Scheduling capacity ≠ actual usage. Requests are what the scheduler consumes; usage is an efficiency signal — the two never mix, and no bar here is a health score.").
					FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
				cols := cond(w >= 640, 2, 1)
				for i := 0; i < len(cards); i += cols {
					ui.Row(c.Key(i)).Gap(12).AlignItems(ui.Start).Children(func() {
						for j := i; j < i+cols; j++ {
							ui.Column(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
								if j < len(cards) {
									ui.Text(c, cards[j].term).FontSize(12).FontWeight(600).TextColor(p.Text).Wrap()
									ui.Text(c, cards[j].body).FontSize(12).LineHeight(1.6).TextColor(p.Text3).Wrap().MinWidth(0)
								}
							})
						}
					})
				}
				ui.Text(c, "Certainty on each value — = exact · ≥ lower bound · ≤ upper bound (a difference computed from a lower-bound input) · ? unknown. Hover a glyph for its coverage detail.").
					FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0).PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
			})
		})
	}) {
		v.explain = false
	}
}

// capKpis is the KPI grid: managers, node groups, nodes, claims, pending
// pods and, with Kueue, Workloads awaiting admission.
func (a *App) capKpis(c *ui.Context, tk *theme.Tokens, p *palette, d capacityapi.OverviewResponse, karpenter, podsDenied bool, toInventory, toKueue func()) {
	s := d.Summary
	cov := d.Coverage
	groupsCert, groupsTip := capNodeGroupsCertainty(cov, d.State)
	attention := false
	for _, pool := range d.Pools {
		if pool.Ready != nil && !*pool.Ready {
			attention = true
		}
	}
	tiles := []func(){func() { a.capManagersTile(c, tk, p, d) }}
	add := func(k capKpi) { tiles = append(tiles, func() { capKpiTile(c, tk, k).Grow(1) }) }
	add(capKpi{label: "Node groups", value: strconv.Itoa(len(d.Groups)), sub: capNodeGroupsSubline(d), certainty: groupsCert, certaintyTitle: groupsTip,
		attention: attention, link: "View inventory ↓", open: toInventory})
	nodes := capCov(cov, capacityapi.CoverageNodes)
	add(capKpi{label: "Nodes", value: capIntText(s.NodeCount), sub: capNodesSubline(s, cov), certainty: capCoverageCertainty(nodes), certaintyTitle: capCoverageMessage(nodes, "Node inventory")})
	if karpenter {
		claims := capCov(cov, capacityapi.CoverageNodeClaims)
		failed := s.ClaimStages != nil && s.ClaimStages.Failed > 0
		add(capKpi{label: "NodeClaims", value: capIntText(s.ClaimCount),
			sub:       orDefault(capClaimStages(s.ClaimStages, s.OrphanedClaimCount), capCoverageMessage(claims, "Claim inventory")),
			certainty: capCoverageCertainty(claims), certaintyTitle: capCoverageMessage(claims, "Claim inventory"), attention: failed})
	}
	if podsDenied {
		add(capKpi{label: "Pending pods", value: "Unavailable", sub: "Pod access denied — not zero", certainty: capacityapi.CertaintyUnknown,
			certaintyTitle: "Unknown — the current identity cannot list Pods. Absence of data is not zero."})
	} else {
		pods := capCov(cov, capacityapi.CoveragePods)
		k := capKpi{label: "Pending pods", value: capIntText(s.PendingPodCount), sub: "scheduling demand, not usage", certainty: capCoverageCertainty(pods),
			certaintyTitle: capCoverageMessage(pods, "Pending demand"), attention: capIntOr(s.PendingPodCount) > 0}
		if karpenter {
			k.link, k.open = "Open Demand →", func() { a.capacityShowDemand("") }
		} else {
			k.link, k.open = "View issues →", func() { a.setKind(pageIssues) }
		}
		add(k)
	}
	if d.KueueAdmission != nil {
		k := capKueueTile(d.KueueAdmission)
		k.open = toKueue
		add(k)
	}
	w, _ := c.Size()
	cols := 2
	switch {
	case w >= 1280:
		cols = len(tiles)
	case w >= 1024:
		cols = 3
	}
	phone := w < 640
	ui.Column(c.Key("kpis")).Gap(12).MinWidth(0).Children(func() {
		i := 0
		row := 0
		for i < len(tiles) {
			n := cols
			if phone && i == 0 {
				n = 1
			}
			end := min(i+n, len(tiles))
			ui.Row(c.Key(row)).Gap(12).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
				for j := i; j < i+n; j++ {
					if j < end {
						ui.Column(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Children(tiles[j])
					} else if !phone {
						ui.Box(c.Key(j)).Grow(1).Basis(0)
					}
				}
			})
			i = end
			row++
		}
	})
}

func (a *App) capManagersTile(c *ui.Context, tk *theme.Tokens, p *palette, d capacityapi.OverviewResponse) {
	s := d.Summary
	status := capCov(d.Coverage, capacityapi.CoverageAutoscalerStatus)
	failure := capAutoscalerDetectionFailure(status)
	notPublished := capAutoscalerNotPublished(status)
	unvalidated := map[capacityapi.CapacityManager]bool{}
	for _, g := range d.Groups {
		if g.Manager != "" && !g.ManagerValidated {
			unvalidated[g.Manager] = true
		}
	}
	ui.Column(c).Grow(1).Padding(12, 16).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "CAPACITY MANAGERS").FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).SingleLine()
			if capWorstManager(s.Managers) == capacityapi.ManagerDegraded {
				capBadge(c, "Attention", "warning")
			}
		})
		ui.Column(c).MarginTop(6).Gap(4).MinWidth(0).Children(func() {
			switch {
			case len(s.Managers) == 0 && failure != "":
				ui.Text(c, "Detection unavailable").FontSize(14).FontWeight(500).TextColor(p.Text)
				ui.Text(c, failure).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
			case len(s.Managers) == 0 && capCovObserved(capCov(d.Coverage, capacityapi.CoverageNodes)):
				ui.Text(c, "None detected").FontSize(14).TextColor(p.Text2)
				if notPublished != "" {
					ui.Text(c, notPublished).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				}
			case len(s.Managers) == 0:
				ui.Text(c, "Not yet observed").FontSize(12).TextColor(p.Text3)
			default:
				for i, m := range s.Managers {
					ui.Column(c.Key(i)).Gap(2).MinWidth(0).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Shrink(1).Children(func() {
								capDot(c, p, cond(m.Status == capacityapi.ManagerHealthy, "healthy", cond(m.Status == capacityapi.ManagerDegraded, "degraded", "neutral")))
								label := capManagerLabel(m.Manager)
								if m.Manager == "karpenter" && d.Provider.ControllerMode == capacityapi.ControllerEKSAuto {
									label += " · EKS Auto Mode"
								}
								ui.Text(c, label).FontSize(14).TextColor(p.Text).SingleLine().MinWidth(0)
								if unvalidated[m.Manager] {
									capUnvalidated(c, p)
								}
							})
							ui.Text(c, fmt.Sprintf("%d %s", m.GroupCount, cond(m.GroupCount == 1, "group", "groups"))).Font(fontMono).FontSize(12).TextColor(p.Text3).Shrink(0)
						})
						if m.Status == capacityapi.ManagerDegraded && m.Detail != "" {
							ui.Text(c, m.Detail).FontSize(11).TextColor(p.Text3).PaddingLeft(12).Wrap().MinWidth(0)
						}
					})
				}
				if failure != "" {
					ui.Text(c, "Autoscaler detection is partially unavailable. "+failure).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
				}
				if capCovObserved(status) && status.ObservedAt != nil {
					ui.Text(c, "as of "+capRelativeTime(status.ObservedAt, time.Now())).FontSize(11).TextColor(p.Text3).
						Tooltip("The autoscaler publishes its own timestamp; a quiet cluster republishes rarely, so an old reading is context, not breakage. Published " + capTimestamp(*status.ObservedAt) + ".")
				}
			}
		})
	})
}

func capUnvalidated(c *ui.Context, p *palette) {
	ui.Text(c, "unvalidated").FontSize(10).TextColor(p.Text3).Underline().UnderlineOffset(2).Cursor(ui.CursorHelp).Shrink(0).
		Tooltip("Attribution for this platform is not yet validated on live clusters — group membership here is best effort.")
}

// capSchedulingCard is the web UI's ClusterSchedulingCard.
func (a *App) capSchedulingCard(c *ui.Context, tk *theme.Tokens, p *palette, s *capacityapi.SchedulingCapacity, pending *capacityapi.QuantityObservation, scope capSchedScope) {
	v := a.capacity
	rows := capSchedulingRows(s, pending)
	actions := func() {
		if capLink(c.Key("how"), p, "How to read →", "") {
			v.explain = true
		}
	}
	if len(rows) == 0 {
		capSection(c.Key("sched"), p, scope.title, scope.subtitle, actions, true, func() {
			ui.Text(c, scope.empty).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		})
		return
	}
	shown, folded := capSchedFold(rows)
	negBand := false
	for _, r := range rows {
		if r.hasNegativeFraction {
			negBand = true
		}
	}
	capSection(c.Key("sched"), p, scope.title, scope.subtitle, actions, true, func() {
		for _, r := range shown {
			capSchedRowView(c.Key(r.resource), tk, p, r)
		}
		if len(folded) > 0 {
			label := cond(v.schedOpen, fmt.Sprintf("Hide %d resources", len(folded)), fmt.Sprintf("+%d more resources", len(folded)))
			capDisclosure(c.Key("fold"), p, &v.schedOpen, label, true).AlignSelf(ui.Start)
			if v.schedOpen {
				for _, r := range folded {
					capSchedRowView(c.Key("f:"+r.resource), tk, p, r)
				}
			}
		}
		ui.Row(c.Key("legend")).GapX(16).GapY(4).Wrap().AlignItems(ui.Center).PaddingTop(8).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			legend := func(swatch func(), label string) {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					swatch()
					ui.Text(c, label).FontSize(11).TextColor(p.Text3)
				})
			}
			legend(func() { ui.Box(c).Size(16, 8).Radius(2).Background(capBarBlue.Alpha(0.7)) }, "scheduled requests")
			legend(func() { capHatch(c, p, 16, 8, p.Text3).Radius(2).Border(1, p.Border) }, scope.inFlightLegend)
			legend(func() { ui.Box(c).Size(16, 8).Radius(2).Border(1, capOrange400) }, "pending demand — count, not to scale")
			if negBand {
				legend(func() { capHatch(c, p, 16, 8, p.Text).Radius(2).Background(capBarBlue.Alpha(0.7)) }, "negative-priority (potential preemption victims)")
			}
		})
	})
}

var (
	capBarBlue   = ui.Hex("#3b82f6")
	capOrange400 = ui.Hex("#fb923c")
)

// capHatch is a box striped as the web UI's in-flight hatch.
func capHatch(c *ui.Context, p *palette, w, h float32, ink ui.Color) ui.Element {
	b := ui.Box(c).Size(w, h).Clip()
	b.Draw(func(pt *ui.Painter, r ui.Rect) {
		for x := r.X - r.H; x < r.X+r.W; x += 5 {
			pt.Line(x, r.Y+r.H, x+r.H, r.Y, 1, ink.Alpha(0.6))
		}
	})
	return b
}

func capSchedRowView(c *ui.Context, tk *theme.Tokens, p *palette, r capSchedRow) {
	pendN := capQuantityNumber(r.pending)
	pendingChip := pendN != nil && *pendN > 0
	negN := capQuantityNumber(r.negativePriority)
	negNote := !r.hasNegativeFraction && negN != nil && *negN > 0
	w, _ := c.Size()
	phone := w < 640
	fq := func(q *string) string { return capFormatQuantity(r.resource, *q) }
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		line := ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0)
		if phone {
			line.Wrap().GapY(4)
		}
		line.Children(func() {
			name := cond(r.resource == "cpu" || r.resource == "memory", resourceLabel(r.resource), r.resource)
			lab := ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0)
			if phone {
				lab.FillWidth()
			} else {
				lab.Width(176)
			}
			lab.Children(func() {
				ui.Text(c, name).Font(fontMono).FontSize(12).TextColor(p.Text).SingleLine().MinWidth(0)
				if r.certainty != capacityapi.CertaintyExact {
					capCertaintyGlyph(c, tk, r.certainty, capSchedRowGlyphTip(r))
				}
			})
			if r.allocatable == nil {
				ui.Text(c, "Node inventory not observed — capacity unknown, not zero.").FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				return
			}
			allocN := capQuantityNumber(r.allocatable)
			alloc := float32(0)
			if allocN != nil {
				alloc = float32(max(*allocN, 0))
			}
			ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Children(func() {
				// The bar and the in-flight hatch share the row by their
				// quantities, so in flight reads as reaching past the edge.
				bar := ui.Row(c).Height(10).MinWidth(12).Grow(max(alloc, 1e-9)).Basis(12).Clip().Border(1, p.Border).Background(p.Elevated)
				if r.hasInFlightFraction {
					bar.Radius(5, 0, 0, 5)
				} else {
					bar.Radius(5)
				}
				bar.Children(func() {
					if !r.hasRequestedFraction {
						return
					}
					ui.Row(c).FillHeight().Grow(float32(r.requestedFraction)).Basis(0).Justify(ui.End).Background(capBarBlue.Alpha(0.7)).Children(func() {
						if r.hasNegativeFraction {
							share := min(1, r.negativeFraction/max(r.requestedFraction, 1e-9))
							ui.Row(c).FillHeight().Grow(float32(share)).Basis(0).BorderWidth(0, 0, 0, 1).BorderColor(p.Base).Children(func() {
								capHatch(c, p, 0, 10, p.Text).Grow(1).FillHeight()
							})
							ui.Box(c).Grow(float32(1 - share)).Basis(0)
						}
					})
					ui.Box(c).Grow(float32(1 - r.requestedFraction)).Basis(0)
				})
				if r.hasInFlightFraction {
					capHatch(c, p, 0, 10, p.Text3).Grow(alloc*float32(r.inFlightFraction)).Basis(8).Radius(0, 5, 5, 0).
						Border(1, p.Border).BorderWidth(1, 1, 1, 2).BorderColor(p.Border)
				}
				if pendingChip {
					ui.Text(c, "//").Font(fontMono).FontSize(12).TextColor(p.Text3).Padding(0, 6).Shrink(0)
					capBadge(c, "+"+fq(r.pending)+" pending", "alert").Font(fontMono)
				}
			})
		})
		parts := ui.Row(c).GapX(12).GapY(2).Wrap().AlignItems(ui.Baseline)
		if !phone {
			parts.MarginLeft(188)
		}
		parts.Children(func() {
			number := func(value *string, label, prefix, missing string) {
				if value == nil {
					if missing != "" {
						ui.Text(c, missing).FontSize(12).TextColor(p.Text3)
					}
					return
				}
				ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
					if prefix != "" {
						ui.Text(c, prefix).FontSize(12).TextColor(p.Text2)
					}
					ui.Text(c, *value).Font(fontMono).FontSize(12).TextColor(p.Text)
					ui.Text(c, label).FontSize(12).TextColor(p.Text3)
				})
			}
			str := func(q *string) *string {
				if q == nil {
					return nil
				}
				s := fq(q)
				return &s
			}
			number(str(r.requested), "requested", "", "requested unavailable — not zero")
			number(str(r.allocatable), "allocatable", "of", "allocatable unavailable — not zero")
			if r.inFlight != nil {
				s := "+" + fq(r.inFlight)
				number(&s, "in flight", "", "")
			}
			if pendingChip {
				ink := cond(tk.Dark, capOrange400, ui.Hex("#c2410c"))
				ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, fq(r.pending)).Font(fontMono).FontSize(12).TextColor(ink)
					ui.Text(c, "pending demand").FontSize(12).TextColor(ink)
				})
			}
			if negNote {
				ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, glyph(cond(r.negativeCertainty == "", capacityapi.CertaintyUnknown, r.negativeCertainty))+fq(r.negativePriority)).Font(fontMono).FontSize(12).TextColor(p.Text2)
					ui.Text(c, "negative-priority").FontSize(12).TextColor(p.Text3)
				})
			}
		})
	})
}

// capPendingChips is the web UI's PendingDemandChips.
func capPendingChips(c *ui.Context, tk *theme.Tokens, p *palette, s capacityapi.OverviewSummary, denied bool, pods *capacityapi.SourceCoverage) {
	var keys []string
	if s.AggregateDemand != nil {
		for _, k := range capSortedKeys(s.AggregateDemand.Resources) {
			if k != "pods" {
				keys = append(keys, k)
			}
		}
	}
	ui.Row(c.Key("pending-chips")).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Active pending requests (scheduling demand, not usage):").FontSize(12).TextColor(p.Text3)
		switch {
		case denied:
			capDeniedBadge(c, "Unavailable")
		case !capCovObserved(pods):
			ui.Text(c, "Not observed").FontSize(12).TextColor(p.Text3)
		case len(keys) == 0:
			ui.Text(c, cond(capCovLowerBound(pods), "None observed in scope", "None pending")).FontSize(12).TextColor(p.Text3)
		default:
			for _, k := range keys {
				capBadge(c.Key(k), capShortResourceLabel(k)+" "+capFormatQuantity(k, s.AggregateDemand.Resources[k]), "structural").Font(fontMono)
			}
			if s.PendingPodCount != nil {
				capBadge(c.Key("slots"), fmt.Sprintf("Pod slots %d", *s.PendingPodCount), "structural").Font(fontMono)
			}
			if cert := s.AggregateDemand.Certainty; cert != "" && cert != capacityapi.CertaintyExact {
				capCertaintyGlyph(c, tk, cert, "")
			}
		}
	})
}

// capDeniedBadge is the web UI's DeniedBadge.
func capDeniedBadge(c *ui.Context, label string) ui.Element {
	return capBadge(c, label+" — Pod access denied", "warning").Tooltip("Pod access is denied. This value cannot be computed — it is unavailable, not zero.")
}

func (a *App) capSignals(c *ui.Context, tk *theme.Tokens, p *palette, s capacityapi.OverviewSummary, podsDenied bool) {
	signals := capBuildSignals(s)
	all := "All demand →"
	if s.PendingPodCount != nil && !podsDenied {
		all = fmt.Sprintf("All demand · %d →", *s.PendingPodCount)
	}
	capSection(c.Key("signals"), p, "Operational signals", "prioritized · each links to its diagnosis", func() {
		if capLink(c.Key("all-demand"), p, all, "") {
			a.capacityShowDemand("")
		}
		if capLink(c.Key("timeline"), p, "Activity timeline →", "") {
			a.capacityShowActivity("")
		}
	}, false, func() {
		if len(signals) == 0 {
			capInlineEmpty(c, p, "No operational signals", "Radar reported no capacity-affecting actions for this cluster.")
			return
		}
		for i, sig := range signals {
			row := ui.Row(c.Key(sig.key)).Gap(12).Padding(10, 16).AlignItems(ui.Start).MinWidth(0)
			if i > 0 {
				row.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
			}
			if row.Hovered() {
				row.Background(p.Hover.Alpha(0.4))
			}
			row.Children(func() {
				capBadge(c, capSignalSeverityLabel(sig.severity), sig.severity).MinWidth(48).TextAlign(ui.Center)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, sig.title).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
					ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(func() {
						for _, name := range sig.subjects {
							if capMonoLink(c.Key("s:"+name), p, name, "") {
								a.capacityOpenPool(name)
							}
						}
						if sig.detail != "" {
							ui.Text(c, sig.detail).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
						}
					})
				})
				if sig.actionLabel != "" && capLink(c.Key("act"), p, sig.actionLabel+" →", "") {
					switch {
					case sig.demand != "":
						a.capacityShowDemand(sig.demand)
					case sig.activity != nil:
						a.capacityShowActivity(*sig.activity)
					case sig.pool != "":
						a.capacityOpenPool(sig.pool)
					}
				}
			})
		}
	})
}

// capNodeGroups is the web UI's NodeGroupsSection.
func (a *App) capNodeGroups(c *ui.Context, tk *theme.Tokens, p *palette, d capacityapi.OverviewResponse, showScaleDown bool) {
	v := a.capacity
	nodes := capCov(d.Coverage, capacityapi.CoverageNodes)
	failure := capAutoscalerDetectionFailure(capCov(d.Coverage, capacityapi.CoverageAutoscalerStatus))
	pools := map[string]capacityapi.PoolSummary{}
	for _, pool := range d.Pools {
		pools[pool.Resource.Ref.Name] = pool
	}
	unattributed := capIntOr(d.Summary.UnattributedNodeCount)
	capSection(c.Key("groups"), p, "Node groups", "logical groups across every capacity manager", nil, false, func() {
		if len(d.Groups) == 0 {
			if capCovObserved(nodes) {
				capInlineEmpty(c, p, "No node groups identified", cond(capIntOr(d.Summary.PoolCount) > 0,
					"Nodes carry no group-identity labels and no Karpenter NodePool owns them yet.", "Nodes carry no group-identity labels."))
			} else {
				capInlineEmpty(c, p, "Node groups unavailable", capCoverageMessage(nodes, "Node inventory"))
			}
			return
		}
		cols := []capCol{{title: "Group", width: 180}, {title: "Status", share: 2}, {title: "Manager", width: 150}, {title: "Nodes", width: 64},
			{title: "Allocatable", tip: "Allocatable the kubelet offers the scheduler across this group's nodes", width: 170},
			{title: "Scheduled requests", tip: "Sum of scheduled pod requests on this group's nodes", width: 170}, {title: "Scaling", share: 3}}
		groups := d.Groups
		capGroupTable(c, p, 980, cols, len(groups), func(i int) (bool, *bool) {
			g := groups[i]
			if len(g.Children) == 0 {
				return false, nil
			}
			open := v.groupOpen[g.ID]
			return true, &open
		}, func(i int, open bool) { v.groupOpen[groups[i].ID] = open }, func(i, col int) {
			g := groups[i]
			var pool *capacityapi.PoolSummary
			if g.Manager == "karpenter" {
				if ps, ok := pools[g.Name]; ok {
					pool = &ps
				}
			}
			a.capGroupCell(c, tk, p, g, pool, failure, col)
		}, func(i int) {
			capChildTable(c, tk, p, groups[i], showScaleDown)
		})
		if unattributed > 0 {
			ui.Row(c.Key("unattributed")).Padding(10, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
				ui.Text(c, fmt.Sprintf("%d %s without group identity", unattributed, cond(unattributed == 1, "node", "nodes"))).FontSize(12).TextColor(p.Text3).
					Tooltip("No group-identity label and no Karpenter ownership — Radar does not guess group membership from node names.")
			})
		}
	})
}

// capGroupTable is capTable whose rows may expand to show more beneath.
func capGroupTable(c *ui.Context, p *palette, minWidth float32, cols []capCol, rows int, expandable func(int) (bool, *bool), setOpen func(int, bool), cell func(row, col int), below func(row int)) {
	box := ui.ScrollHorizontal(c.Key("table")).MinWidth(0)
	last := box.LayoutBounds().W
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != last {
			c.Invalidate()
		}
	})
	box.Children(func() {
		ui.Column(c).Shrink(0).Width(max(minWidth, last)).Children(func() {
			ui.Row(c.Key("head")).AlignItems(ui.Center).Background(p.Base.Alpha(0.6)).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				for i, col := range cols {
					capColBox(c.Key(i), col).Padding(10, 12).Children(func() {
						t := ui.Text(c, strings.ToUpper(col.title)).FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).SingleLine()
						if col.tip != "" {
							t.Tooltip(col.tip).Cursor(ui.CursorHelp)
						}
					})
				}
			})
			for r := 0; r < rows; r++ {
				can, open := expandable(r)
				ui.Column(c.Key(r)).Children(func() {
					row := ui.Row(c.Key("row")).AlignItems(ui.Start)
					if r > 0 {
						row.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
					}
					if row.Hovered() {
						row.Background(p.Hover.Alpha(0.5))
					}
					if can {
						row.Cursor(ui.CursorPointer)
					}
					row.Children(func() {
						for i, col := range cols {
							capColBox(c.Key(i), col).Padding(10, 12).Column().Gap(2).MinWidth(0).Children(func() {
								if i == 0 {
									ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
										if can {
											b := ui.ButtonBase(c.Key("chev")).Padding(2).Radius(4).Label(cond(*open, "Collapse children", "Expand children")).Expanded(*open)
											if b.Hovered() {
												b.Background(p.Hover)
											}
											b.Children(func() {
												ui.Icon(c, cond(*open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text2)
											})
											if b.Clicked() {
												setOpen(r, !*open)
											}
										} else {
											ui.Box(c).Width(23).Shrink(0)
										}
										ui.Column(c).MinWidth(0).Shrink(1).Children(func() { cell(r, i) })
									})
									return
								}
								cell(r, i)
							})
						}
					})
					if can && row.Clicked() {
						setOpen(r, !*open)
					}
					if can && *open {
						ui.Column(c.Key("below")).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Background(p.Base.Alpha(0.4)).Padding(12, 16).Children(func() { below(r) })
					}
				})
			}
		})
	})
}

func (a *App) capGroupCell(c *ui.Context, tk *theme.Tokens, p *palette, g capacityapi.CapacityGroupSummary, pool *capacityapi.PoolSummary, failure string, col int) {
	switch col {
	case 0:
		if g.Manager == "karpenter" {
			if capMonoLink(c.Key("name"), p, g.Name, "") {
				a.capacityOpenPool(g.Name)
			}
		} else {
			ui.Text(c, g.Name).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0)
		}
	case 1:
		var worst *capacityapi.LimitPressure
		if pool != nil {
			worst = capWorstPressure(pool.Ledger.LimitPressure)
		}
		label, tone, tip, hasHealth := capChildHealth(g.Children)
		ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if pool != nil {
				capReadyBadge(c, pool.Ready)
			}
			if worst != nil && worst.OverLimit {
				capBadge(c, "Over limit", "warning")
			}
			if hasHealth {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip(orDefault(tip, "Worst of the autoscaler's own per-group health reports.")).Children(func() {
					capDot(c, p, tone)
					ui.Text(c, label).FontSize(12).TextColor(p.Text2)
				})
			}
			if pool != nil && pool.IssueCount > 0 {
				capBadge(c, fmt.Sprintf("%d %s", pool.IssueCount, cond(pool.IssueCount == 1, "issue", "issues")), "warning")
			}
			if pool != nil && g.Manager == "karpenter" {
				l := ui.Text(c.Key("inspect"), "Inspect").FontSize(12).FontWeight(500).TextColor(p.Text3).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().
					Label("Inspect").Tooltip("Open the raw NodePool in the resource drawer")
				if l.Hovered() {
					l.Underline().UnderlineOffset(2)
				}
				if l.Clicked() {
					a.capOpenIdentity(pool.Resource)
				}
			}
			if pool == nil && !hasHealth && (worst == nil || !worst.OverLimit) {
				capMuted(c, p, "—")
			}
		})
	case 2:
		switch {
		case g.Manager != "":
			ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
				capBadge(c, capManagerLabel(g.Manager), "structural")
				if !g.ManagerValidated {
					capUnvalidated(c, p)
				}
			})
		case failure != "":
			capMuted(c, p, "detection unavailable").Tooltip(failure)
		default:
			capMuted(c, p, capGroupPlatformLabel(g.Platform)).Tooltip("No autoscaler was observed for this group — the platform identity comes from its node labels.")
		}
	case 3:
		ui.Text(c, fmt.Sprintf("%d/%d", g.ReadyNodeCount, g.NodeCount)).Font(fontMono).FontSize(12).TextColor(p.Text2)
	case 4:
		capInventoryCell(c, tk, p, g.Allocatable, "Not observed")
	case 5:
		capInventoryCell(c, tk, p, g.ScheduledRequests, "Not observed")
	case 6:
		none := capNoScaleDownCandidates(g)
		ui.Row(c).GapX(4).GapY(2).Wrap().AlignItems(ui.Baseline).MinWidth(160).Children(func() {
			for i, f := range g.Scaling {
				if i > 0 {
					ui.Text(c.Key(fmt.Sprintf("sep%d", i)), "·").FontSize(12).TextColor(p.Text2)
				}
				t := ui.Text(c.Key(f.Code), f.Summary).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
				switch f.Code {
				case "at_min_size":
					t.Tooltip(capMinSizeExplanation).Cursor(ui.CursorHelp).Label(f.Summary + ". " + capMinSizeExplanation)
				case "scale_down_candidates":
					t.Tooltip(capScaleDownExplanation).Cursor(ui.CursorHelp).Label(f.Summary + ". " + capScaleDownExplanation)
				}
			}
			if none {
				if len(g.Scaling) > 0 {
					ui.Text(c.Key("sep-none"), "·").FontSize(12).TextColor(p.Text2)
				}
				ui.Text(c.Key("none"), "No node can be removed right now").FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).
					Tooltip(capNoCandidatesExplanation).Cursor(ui.CursorHelp).Label("No node can be removed right now. " + capNoCandidatesExplanation)
			}
			if len(g.Scaling) == 0 && !none {
				capMuted(c, p, "—")
			}
		})
	}
}

// capReadyBadge is the web UI's PoolReadyBadge.
func capReadyBadge(c *ui.Context, ready *bool) ui.Element {
	switch {
	case ready == nil:
		return capBadge(c, "Status unknown", "neutral")
	case *ready:
		return capBadge(c, "Ready", "success")
	}
	return capBadge(c, "Unready", "error")
}

// capInventoryCell is the web UI's InventoryQuantityCell: CPU, memory and
// GPUs shown, the rest behind "+N more".
func capInventoryCell(c *ui.Context, tk *theme.Tokens, p *palette, o *capacityapi.QuantityObservation, empty string) {
	keys := []string{}
	if o != nil {
		keys = capSortedKeys(o.Resources)
	}
	if len(keys) == 0 {
		capEmptyQuantity(c, tk, p, o, empty)
		return
	}
	var shown, hidden []string
	if v, ok := o.Resources["cpu"]; ok {
		shown = append(shown, capFormatQuantity("cpu", v))
	}
	if v, ok := o.Resources["memory"]; ok {
		shown = append(shown, capFormatQuantity("memory", v))
	}
	for _, k := range keys {
		switch {
		case k == "cpu" || k == "memory":
		case capHasGPU(k):
			shown = append(shown, "gpu "+capFormatQuantity(k, o.Resources[k]))
		default:
			hidden = append(hidden, k+" "+capFormatQuantity(k, o.Resources[k]))
		}
	}
	ui.Row(c).GapX(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, joinDot(shown)).Font(fontMono).FontSize(12).TextColor(p.Text2).Tooltip(capObservationTitle(o)).Wrap().MinWidth(0)
		if len(hidden) > 0 {
			if len(shown) > 0 {
				ui.Text(c, "·").Font(fontMono).FontSize(12).TextColor(p.Text2)
			}
			ui.Text(c, fmt.Sprintf("+%d more", len(hidden))).Font(fontMono).FontSize(12).TextColor(p.Text3).Underline().UnderlineOffset(2).
				Cursor(ui.CursorHelp).Tooltip(joinDot(hidden))
		}
		if o.Certainty != capacityapi.CertaintyExact {
			capCertaintyGlyph(c, tk, o.Certainty, "")
		}
	})
}

func capHasGPU(k string) bool {
	for i := 0; i+3 <= len(k); i++ {
		if (k[i]|0x20) == 'g' && (k[i+1]|0x20) == 'p' && (k[i+2]|0x20) == 'u' {
			return true
		}
	}
	return false
}

func joinDot(parts []string) string {
	out := ""
	for i, s := range parts {
		if i > 0 {
			out += " · "
		}
		out += s
	}
	return out
}

// capEmptyQuantity is the web UI's EmptyQuantity: absent, unknown, an exact
// zero, or empty but bounded.
func capEmptyQuantity(c *ui.Context, tk *theme.Tokens, p *palette, o *capacityapi.QuantityObservation, empty string) {
	switch {
	case o == nil:
		capMuted(c, p, empty)
	case o.Certainty == capacityapi.CertaintyUnknown:
		capMuted(c, p, "Unknown").Tooltip(capObservationTitle(o))
	case o.Certainty == capacityapi.CertaintyExact:
		ui.Text(c, "0").Font(fontMono).FontSize(12).TextColor(p.Text2).Tooltip(capObservationTitle(o))
	default:
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			capMuted(c, p, empty)
			capCertaintyGlyph(c, tk, o.Certainty, "")
		})
	}
}

// capChildTable is the web UI's ChildSubTable: the groups as the autoscaler
// reports them.
func capChildTable(c *ui.Context, tk *theme.Tokens, p *palette, g capacityapi.CapacityGroupSummary, showScaleDown bool) {
	ui.Text(c, "AS THE AUTOSCALER REPORTS IT").FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).MarginBottom(6)
	cols := capChildCols(showScaleDown, true)
	capTable(c, p, 720, cols, len(g.Children), true, func(r, col int) {
		capChildCell(c, tk, p, g.Children[r], cols[col].title)
	})
	if g.ChildrenMeta.Truncated {
		ui.Text(c, fmt.Sprintf("Showing %d of %d child groups.", g.ChildrenMeta.Returned, g.ChildrenMeta.Total)).FontSize(11).TextColor(p.Text3).MarginTop(8)
	}
}

func capChildCols(showScaleDown, readyTotal bool) []capCol {
	cols := []capCol{{title: "Group", width: 180}, {title: "Min–max", width: 90}, {title: "Target", width: 70}}
	if readyTotal {
		cols = append(cols, capCol{title: "Ready / total", width: 110})
	}
	cols = append(cols, capCol{title: "Health", share: 1})
	if readyTotal {
		cols = append(cols, capCol{title: "Backoff", share: 1})
	}
	if showScaleDown {
		cols = append(cols, capCol{title: "Scale-down", share: 2})
	}
	return append(cols, capCol{title: "Health observed", width: 130})
}

func capChildCell(c *ui.Context, tk *theme.Tokens, p *palette, ch capacityapi.AutoscalerChildObservation, col string) {
	switch col {
	case "Group":
		ui.Text(c, ch.ID).Font(fontMono).FontSize(12).TextColor(p.Text).Tooltip(ch.Name).Wrap().MinWidth(0)
	case "Min–max":
		ui.Text(c, capChildMinMax(ch)).Font(fontMono).FontSize(12).TextColor(p.Text2)
	case "Target":
		if ch.Target == nil {
			capMuted(c, p, "—")
		} else {
			ui.Text(c, strconv.Itoa(*ch.Target)).Font(fontMono).FontSize(12).TextColor(p.Text)
		}
	case "Ready / total":
		ui.Text(c, capChildReadyTotal(ch)).Font(fontMono).FontSize(12).TextColor(p.Text2)
	case "Health":
		if ch.Health == "" {
			capMuted(c, p, "—")
			return
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			capDot(c, p, capHealthTone(ch.Health))
			ui.Text(c, ch.Health).FontSize(12).TextColor(p.Text2)
		})
	case "Backoff":
		if ch.Backoff == nil {
			capMuted(c, p, "—")
			return
		}
		label := orDefault(ch.Backoff.ErrorCode, ch.Backoff.ErrorClass)
		tip := orDefault(ch.Backoff.ErrorMessage, orDefault(label, "The autoscaler reports this group in backoff without a reason."))
		capBadge(c, orDefault(label, "Backoff"), "alert").Tooltip(tip)
	case "Scale-down":
		if ch.ScaleDown == nil {
			capMuted(c, p, "Not published")
			return
		}
		w := capScaleDown(ch.ScaleDown, time.Now())
		ui.Column(c).Gap(4).MinWidth(0).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, w.headline).FontSize(12).TextColor(p.Text2).Tooltip(w.headlineTip).Cursor(ui.CursorHelp).Label(w.headline + ". " + w.headlineTip).Wrap().MinWidth(0)
				if w.headlineGlyph {
					capCertaintyGlyph(c, tk, capacityapi.CertaintyExact, w.headlineGlyphTip)
				}
			})
			if w.second != "" {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, w.second).FontSize(12).TextColor(p.Text3)
					capCertaintyGlyph(c, tk, w.secondCert, w.secondGlyphTip)
				})
			}
			ui.Row(c).Gap(4).Children(func() {
				ui.Text(c, "Probe:").FontSize(12).TextColor(p.Text3)
				capObserved(c, p, ch.ScaleDown.AsOf)
			})
			if w.since != "" {
				ui.Text(c, w.since).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
			}
		})
	case "Health observed":
		capObserved(c, p, ch.AsOf)
	}
}

// capObserved is the web UI's ChildObserved: an absent time is "not
// probed", never now.
func capObserved(c *ui.Context, p *palette, at *time.Time) {
	if at == nil {
		capMuted(c, p, "not probed")
		return
	}
	ui.Text(c, capRelativeTime(at, time.Now())).FontSize(12).TextColor(p.Text2)
}

// capOrphans is the web UI's OrphanAutoscalerSection.
func capOrphans(c *ui.Context, tk *theme.Tokens, p *palette, orphans []capacityapi.AutoscalerChildObservation, meta capacityapi.BoundedResultMeta, showScaleDown bool) {
	capSection(c.Key("orphans"), p, "Known to the autoscaler, unattributed",
		"Groups the autoscaler reports that no observed node joins — scale-to-zero groups live here until nodes appear.", nil, false, func() {
			cols := capChildCols(showScaleDown, false)
			capTable(c, p, 720, cols, len(orphans), false, func(r, col int) {
				capChildCell(c, tk, p, orphans[r], cols[col].title)
			})
			if meta.Truncated {
				ui.Text(c.Key("more"), fmt.Sprintf("Showing %d of %d groups.", meta.Returned, meta.Total)).FontSize(11).TextColor(p.Text3).
					Padding(10, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
			}
		})
}
