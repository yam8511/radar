package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// capActivityScreen is the web UI's CapacityActivity.
func (a *App) capActivityScreen(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	s := &v.act
	p := a.pal()
	a.capActivityPoll()
	c.After(homeStep)
	var resp *capacityapi.ActivityResponse
	switch {
	case s.page.ok:
		resp = &s.page.data
	case s.recovered && s.retained != nil:
		resp = s.retained
	}
	var state capacityapi.IntegrationState
	var cov capacityapi.CoverageBySource
	if resp != nil {
		state, cov = resp.State, resp.Coverage
	}
	if capBlock(c, p, resp != nil, state, cov, s.page.err, "Loading capacity activity…") {
		return
	}
	r := *resp
	since, sinceOK := s.f.validSince()
	window := capWindowPreset(since, time.Now())
	term := strings.ToLower(strings.TrimSpace(s.search))
	var items []capacityapi.ActivityEpisode
	for _, e := range r.Items {
		if term == "" || capEpisodeMatches(e, term) {
			items = append(items, e)
		}
	}
	lowerAgg := capCovLowerBound(capCov(r.Coverage, capacityapi.CoverageTimeline)) || capCovLowerBound(capCov(r.Coverage, capacityapi.CoverageKarpenterObjectEvents))
	agg := func(n int) string { return cond(lowerAgg, "≥", "") + fmt.Sprint(n) }
	timeline := capCov(r.Coverage, capacityapi.CoverageTimeline)
	events := capCov(r.Coverage, capacityapi.CoverageKarpenterObjectEvents)
	capScrollable(c, &v.scroll, func() {
		ui.Row(c.Key("header")).GapX(16).GapY(8).Wrap().AlignItems(ui.Start).Justify(ui.SpaceBetween).Children(func() {
			ui.Column(c).Gap(4).MinWidth(0).Shrink(1).Children(func() {
				ui.Row(c).GapX(12).GapY(4).Wrap().AlignItems(ui.Baseline).Children(func() {
					a.capCrumb(c, p)
					ui.Text(c, "Activity").FontSize(18).FontWeight(600).TextColor(p.Text)
					ui.Text(c, "Recent Karpenter capacity events, retained for a bounded window.").FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				})
				capScopeBadges(c, events)
				if capCovObserved(timeline) {
					o := r.Observation
					tip := ""
					if len(o.Sources) > 0 {
						var src []string
						for _, x := range o.Sources {
							src = append(src, string(x))
						}
						tip = "Sources: " + strings.Join(src, ", ") + " · "
					}
					tip += capRetentionLabel(o.Retention) + ". An observation window, not a durable audit log. " + capCoverageMessage(timeline, "Retained activity")
					ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
						ui.Text(c, "Window "+capTimestamp(o.StartedAt)+" → "+capTimestamp(o.EndedAt)).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
						ui.Text(c, "ⓘ").FontSize(12).TextColor(p.Text3).Cursor(ui.CursorHelp).Label("About the observation window").Tooltip(tip)
					})
				}
			})
			ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
				if s.cursor != "" && capLink(c.Key("newest"), p, "↑ Jump to newest", "") {
					s.toNewest()
				}
				if capLink(c.Key("demand"), p, "Pending demand →", "") {
					a.capacityShowDemandIn("", s.f.pool)
				}
				a.capFreshness(c, p, r.GeneratedAt, s.page.loading, func() {
					s.refresh()
					c.Invalidate()
				})
			})
		})
		if s.recovered {
			capNotice(c, p, "Capacity data changed; showing the latest results.")
		}
		if s.page.err != nil && !capCursorInvalid(s.page.err) {
			capRefreshError(c, p, s.page.err)
		}
		if !sinceOK {
			pgScreenNotice(c.Key("bad-since"), p, func() {
				ui.Row(c).GapX(6).Wrap().AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, "The activity window timestamp is invalid, so the retained window is shown instead.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
					if capLink(c.Key("clear-since"), p, "Clear invalid filter", "") {
						f := s.f
						f.since = ""
						s.reset(f)
					}
				})
			})
		}
		if r.CursorStatus != "" && r.CursorStatus != capacityapi.CursorValid {
			why := string(r.CursorStatus)
			if r.CursorGap != nil && r.CursorGap.Reason != "" {
				why = r.CursorGap.Reason
			}
			pgScreenNotice(c.Key("gap"), p, func() {
				ui.Row(c).GapX(6).Wrap().AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, "The retained activity boundary changed ("+why+"). The previous cursor can no longer produce a continuous history.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
					if capLink(c.Key("newest2"), p, "Return to newest activity", "") {
						s.toNewest()
					}
				})
			})
		}
		if capCovLowerBound(events) {
			capNotice(c, p, "≥ "+capCoverageMessage(events, "Activity evidence")+". Episodes may omit events outside this user’s authorized namespaces.")
		}
		a.capActivityFilters(c, p, window, since)
		if r.Aggregate != nil || s.f.typ != "" {
			ui.Row(c.Key("types")).Gap(8).Wrap().AlignItems(ui.Center).Label("Filter activity by type").Children(func() {
				all := "All"
				if r.Aggregate != nil {
					all = "All · " + agg(r.Aggregate.Total)
				}
				if capPill(c.Key("all"), p, all, s.f.typ == "") {
					f := s.f
					f.typ = ""
					s.reset(f)
				}
				for _, t := range capActivityTypeOrder {
					var counts *capacityapi.ActivityTypeCounts
					if r.Aggregate != nil {
						if tc, ok := r.Aggregate.ByType[t]; ok {
							counts = &tc
						}
					}
					if (counts == nil || counts.Total == 0) && string(t) != s.f.typ {
						continue
					}
					label := activityTypeLabel(t)
					if counts != nil {
						label += " · " + agg(counts.Total)
						if failed := counts.ByState[capacityapi.ActivityFailed]; failed > 0 {
							label += " · " + agg(failed) + " failed"
						}
					}
					if capPill(c.Key(string(t)), p, label, s.f.typ == string(t)) {
						f := s.f
						f.typ = cond(s.f.typ == string(t), "", string(t))
						s.reset(f)
					}
				}
			})
		}
		switch {
		case len(items) > 0:
			ui.Column(c.Key("episodes")).Gap(8).MinWidth(0).Children(func() {
				for i, e := range items {
					open, set := s.open[e.ID]
					if !set {
						open = i == 0 && term == ""
					}
					a.capEpisodeCard(c.Key(e.ID), tk, p, e, open)
				}
			})
		case len(r.Items) > 0:
			capInlineEmpty(c, p, "No loaded episodes match this search", "The search narrows the episodes loaded on this page. Matches may exist on other pages — page through, or clear the search.")
		case capCovObserved(timeline):
			capInlineEmpty(c, p, "No episodes match these filters", cond(s.cursor != "", "No activity episodes were retained on this page.",
				"Within the retained window, nothing matches. Evidence outside the window is not retained — absence here is not proof nothing happened earlier."))
		default:
			capInlineEmpty(c, p, "Activity unavailable", capCoverageMessage(timeline, "Retained activity"))
		}
		if len(s.history) > 0 || r.Page.HasMore {
			prev, next := capPageControls(c, p, len(s.history)+1, len(s.history) > 0, r.Page.HasMore && r.Page.NextCursor != "", s.page.loading)
			switch {
			case prev:
				s.goBack()
			case next:
				s.goNext(r.Page.NextCursor)
			}
		}
	})
}

func (a *App) capActivityFilters(c *ui.Context, p *palette, window int, since string) {
	s := &a.capacity.act
	ui.Row(c.Key("filters")).GapX(12).GapY(8).Wrap().AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Window").FontSize(12).FontWeight(500).TextColor(p.Text2)
			for _, w := range capActivityWindows {
				if capPill(c.Key(w.label), p, w.label, window == w.hours) {
					f := s.f
					f.since = ""
					if w.hours > 0 {
						f.since = time.Now().Add(-time.Duration(w.hours) * time.Hour).UTC().Format(time.RFC3339)
					}
					s.reset(f)
				}
			}
			if s.f.since != "" {
				label := s.f.since
				if t, err := time.Parse(time.RFC3339, s.f.since); err == nil {
					label = capTimestamp(t)
				}
				ui.Text(c, "Since "+label).FontSize(12).TextColor(p.Text3)
			}
		})
		if pool, ok := a.capPoolSelect(c.Key("pool"), p, &s.pools, s.f.pool, "NodePool", "Any pool", "NodePool options unavailable; activity remains available."); ok {
			f := s.f
			f.pool = pool
			s.reset(f)
		}
		ui.Box(c.Key("search")).Width(256).Children(func() {
			field.SearchBar(c, &s.search, field.SearchBarProps{Placeholder: "LaunchFailed, node name…"})
		})
		if s.f.claim != "" || s.f.node != "" {
			ui.Row(c.Key("resource-filters")).Gap(6).Wrap().AlignItems(ui.Center).Label("Active resource filters").Children(func() {
				ui.Text(c, "RESOURCE FILTERS").FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3)
				if s.f.claim != "" && capFilterChip(c.Key("claim"), p, "NodeClaim: "+s.f.claim) {
					f := s.f
					f.claim = ""
					s.reset(f)
				}
				if s.f.node != "" && capFilterChip(c.Key("node"), p, "Node: "+s.f.node) {
					f := s.f
					f.node = ""
					s.reset(f)
				}
			})
		}
		if s.f.any(s.search) {
			b := ui.ButtonBase(c.Key("clear")).Label("Clear filters").Padding(4, 10).Radius(8).Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(p.Hover)
			}
			b.Children(func() { ui.Text(c, "Clear filters").FontSize(12).FontWeight(500).TextColor(p.Text2) })
			if b.Clicked() {
				s.search = ""
				s.reset(capActivityFilters{})
			}
		}
	})
}

// capPill is the web UI's FilterPill.
func capPill(c *ui.Context, p *palette, label string, on bool) bool {
	b := ui.ButtonBase(c).Label(label).Padding(4, 10).Radius(999).Cursor(ui.CursorPointer).Selected(on)
	switch {
	case on:
		b.Background(p.Selection).Border(1, p.Accent.Alpha(0.4))
	case b.Hovered():
		b.Background(p.Hover).Border(1, p.Border)
	default:
		b.Border(1, p.Border)
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(cond(on, p.AccentText, p.Text2)).SingleLine()
	})
	return b.Clicked()
}

func capFilterChip(c *ui.Context, p *palette, label string) bool {
	b := ui.ButtonBase(c).Label("Remove "+label+" filter").Row().Gap(4).AlignItems(ui.Center).Padding(2, 8).Radius(999).
		Border(1, p.Border).Background(p.Elevated).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Text(c, label).Font(fontMono).FontSize(12).TextColor(p.Text2)
		ui.Text(c, "×").FontSize(12).TextColor(p.Text3)
	})
	return b.Clicked()
}

// capSubjectBadge is a "kind/name" badge that opens the resource, a
// NodePool on its Capacity page.
func (a *App) capSubjectBadge(c *ui.Context, p *palette, id capacityapi.ResourceIdentity) {
	label := strings.ToLower(id.Ref.Kind) + "/" + id.Ref.Name
	b := ui.ButtonBase(c).Label(label).Role(ui.RoleLink).Cursor(ui.CursorPointer).Children(func() {
		capBadge(c, label, "structural").Font(fontMono)
	})
	if b.Clicked() {
		if id.Ref.Kind == "NodePool" {
			a.capacityOpenPool(id.Ref.Name)
		} else {
			a.capOpenIdentity(id)
		}
	}
}

// capEpisodeCard is the web UI's ActivityEpisodeCard.
func (a *App) capEpisodeCard(c *ui.Context, tk *theme.Tokens, p *palette, e capacityapi.ActivityEpisode, open bool) {
	s := &a.capacity.act
	var subjects []capacityapi.ResourceIdentity
	for _, id := range []*capacityapi.ResourceIdentity{e.Pool, e.Claim, e.Node} {
		if id != nil {
			subjects = append(subjects, *id)
		}
	}
	direct := false
	for _, ev := range e.Evidence {
		if ev.Relationship == "direct" {
			direct = true
		}
	}
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().MinWidth(0).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Row().Gap(8).Padding(12, 16).AlignItems(ui.Start).Justify(ui.Start).Cursor(ui.CursorPointer).
			Label(e.Summary).Expanded(open)
		if head.Hovered() {
			head.Background(p.Hover.Alpha(0.5))
		}
		head.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(16).TextColor(p.Text3).Shrink(0).MarginTop(2)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(6).Children(func() {
				ui.Row(c).GapX(8).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					capBadge(c, activityTypeLabel(e.Type), "structural")
					sb := capBadge(c, string(e.State), capActivityStateSeverity(e.State))
					if tip := capActivityStateTip(e.State); tip != "" {
						sb.Tooltip(tip)
					}
					if !direct {
						capBadge(c, "inferred", "neutral").Tooltip("No controller-recorded cause — this episode was inferred by correlating event text. Expand for the raw evidence.")
					}
					ui.Text(c, e.Summary).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0).Shrink(1)
					ui.Text(c, capRelativeTime(&e.StartedAt, time.Now())).FontSize(12).TextColor(p.Text3).Shrink(0)
					capBadge(c, capEpisodeDuration(e), "structural").Tooltip("Duration is shown only when start and end were both observed.")
				})
				if len(subjects) > 0 || e.PrimaryReasonCode != "" {
					ui.Row(c).GapX(6).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
						for i, id := range subjects {
							a.capSubjectBadge(c.Key(i), p, id)
						}
						if e.PrimaryReasonCode != "" {
							ui.Text(c, "reason: "+e.PrimaryReasonCode).Font(fontMono).FontSize(12).TextColor(p.Text3)
						}
					})
				}
			})
		})
		if head.Clicked() {
			s.open[e.ID] = !open
		}
		if !open {
			return
		}
		ui.Column(c.Key("body")).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
			if len(e.Evidence) == 0 {
				ui.Text(c, "No evidence records were retained for this episode.").FontSize(12).TextColor(p.Text3).Padding(12, 16)
			} else {
				prov := s.provenance[e.ID]
				ui.Row(c.Key("prov")).Padding(8, 16).Justify(ui.End).Children(func() {
					if capLink(c, p, cond(prov, "Hide provenance ▴", "Show provenance ▾"), "") {
						s.provenance[e.ID] = !prov
					}
				})
				cols := []capCol{{title: "When", width: 90}, {title: "Source", width: 130}}
				if prov {
					cols = append(cols, capCol{title: "Normalized", share: 2})
				}
				cols = append(cols, capCol{title: "Raw", share: 4})
				if prov {
					cols = append(cols, capCol{title: "Relationship", width: 110}, capCol{title: "Confidence", width: 100})
				}
				cols = append(cols, capCol{title: "References", share: 3})
				capTable(c, p, cond(prov, float32(980), 720), cols, len(e.Evidence), false, func(r, col int) {
					ev := e.Evidence[r]
					switch cols[col].title {
					case "When":
						ui.Text(c, capRelativeTime(&ev.At, time.Now())).Font(fontMono).FontSize(12).TextColor(p.Text3).SingleLine()
					case "Source":
						capBadge(c, strings.Replace(string(ev.Source), "_", " ", 1), "structural")
					case "Normalized":
						ui.Text(c, ev.ReasonCode).Font(fontMono).FontSize(14).TextColor(p.Text).Wrap().MinWidth(0)
					case "Raw":
						raw := "—"
						if ev.RawReason != "" || ev.RawMessage != "" {
							raw = ev.RawMessage
							if ev.RawReason != "" {
								raw = ev.RawReason + ": " + ev.RawMessage
							}
						}
						ui.Text(c, raw).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
					case "Relationship":
						ui.Text(c, string(ev.Relationship)).FontSize(14).TextColor(p.Text2)
					case "Confidence":
						capBadge(c, string(ev.Confidence), "structural")
					case "References":
						if len(ev.Refs) == 0 {
							ui.Text(c, "—").FontSize(14).TextColor(p.Text)
							return
						}
						ui.Row(c).Gap(4).Wrap().MinWidth(0).Children(func() {
							for i, id := range ev.Refs {
								a.capSubjectBadge(c.Key(i), p, id)
							}
						})
					}
				})
			}
			if e.EvidenceMeta.Truncated {
				ui.Text(c.Key("more"), fmt.Sprintf("Showing %d of %d evidence records.", e.EvidenceMeta.Returned, e.EvidenceMeta.Total)).FontSize(12).TextColor(p.Text3).Padding(8, 16)
			}
		})
	})
}
