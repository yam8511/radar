package nativeui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The Timeline page, as the web UI shows it (web/src/components/timeline/
// TimelineView.tsx): the strip that loads a range of history and zooms into it,
// the filters, and the lanes or a list.

func (a *App) timelinePage(c *ui.Context, tk *theme.Tokens) {
	tv := a.tl
	p := a.pal()
	tv.deriveRows()
	tv.deriveStrip()
	a.timelineKeys(c)
	ui.Column(c).Fill().Background(p.Base).Children(func() {
		a.timelineScopeBar(c, p)
		if tv.truncated {
			timelineNote(c.Key("truncated"), p, fmt.Sprintf("History is truncated: showing the newest %s events of the retention window — the oldest activity is not loaded.", groupedInt(timelineLimit)), nil)
		}
		if tv.err != nil && tv.loaded {
			timelineNote(c.Key("stale"), p, "Live updates are failing, so the timeline may be stale.", func() {
				if inlineLink(c.Key("retry"), p, "Retry now") {
					a.readTimeline(true)
				}
			})
		}
		if tv.err != nil && !tv.loaded {
			a.timelineLoadError(c, p)
			return
		}
		a.timelineStrip(c.Key("strip"), p)
		a.timelineToolbar(c.Key("toolbar"), p)
		switch {
		case !tv.loaded:
			ui.Column(c.Key("loading")).Grow(1).Center().Gap(10).Children(func() {
				feedback.Spin(c, feedback.SpinProps{}, nil)
				ui.Text(c, "Loading timeline...").FontSize(14).TextColor(p.Text3)
			})
		case tv.list:
			a.timelineList(c.Key("list"), a.tl, p)
		case tv.needsNamespace():
			a.timelineLargeCluster(c, p)
		default:
			a.timelineLanes(c.Key("lanes"), a.tl, p)
		}
		a.timelineDetail(c.Key("detail"), a.tl, p)
	})
}

func (a *App) timelineKeys(c *ui.Context) {
	tv := a.tl
	if tv.selected != "" {
		switch {
		case c.Shortcut(0, ui.KeyEscape):
			tv.closeEvent()
		case len(tv.members) > 1 && c.Shortcut(0, ui.KeyDown):
			tv.cycle(1)
		case len(tv.members) > 1 && c.Shortcut(0, ui.KeyUp):
			tv.cycle(-1)
		}
	}
	if !tv.list && c.Shortcut(0, ui.KeyE) {
		tv.expandAll(!tv.mostlyExpanded())
	}
}

func timelineNote(c *ui.Context, p *palette, text string, action func()) {
	ui.Row(c).Shrink(0).Padding(6, 16).Gap(8).AlignItems(ui.Center).Background(p.Warning.Alpha(0.10)).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Warning.Alpha(0.3)).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning).Shrink(0)
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Shrink(1).MinWidth(0)
		if action != nil {
			action()
		}
	})
}

func (a *App) timelineScopeBar(c *ui.Context, p *palette) {
	s := a.tl.scope
	if s == nil {
		return
	}
	ui.Row(c.Key("scope")).Shrink(0).Padding(6, 16).Gap(8).AlignItems(ui.Center).Background(p.AccentMuted).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Icon(c, lucide.Layers()).FontSize(14).TextColor(p.Accent)
		ui.Text(c, "Application").FontSize(12).TextColor(p.Text2)
		ui.Text(c, s.name).FontSize(13).FontWeight(600).TextColor(p.Text).SingleLine().Shrink(1).MinWidth(0)
		ui.Box(c).Grow(1)
		if quietButton(c.Key("clear"), "Clear scope", 12, p.Text2, p.Text) {
			a.clearTimelineScope()
		}
	})
}

func (a *App) timelineLoadError(c *ui.Context, p *palette) {
	tv := a.tl
	title := "Failed to load timeline data"
	if apiErr := (*APIError)(nil); errors.As(tv.err, &apiErr) && strings.Contains(strings.ToLower(apiErr.Message), "timeline storage") {
		title = "Timeline history is unavailable"
	}
	ui.Column(c.Key("failed")).Grow(1).Center().Gap(8).Padding(24).Children(func() {
		ui.Icon(c, lucide.CircleAlert()).FontSize(32).TextColor(p.Error)
		ui.Text(c, title).FontSize(16).FontWeight(500).TextColor(p.Text)
		ui.Text(c, tv.err.Error()).FontSize(13).TextColor(p.Text2).Wrap().MaxWidth(560).Selectable()
		if a.settingsButton(c.Key("again"), cond(tv.loading, "Retrying…", "Try again"), setSecondary, tv.loading) {
			a.readTimeline(true)
		}
	})
}

func (a *App) timelineLargeCluster(c *ui.Context, p *palette) {
	ui.Column(c.Key("large")).Grow(1).Center().Gap(8).Padding(24).Children(func() {
		ui.Icon(c, lucide.ChartGantt()).FontSize(36).TextColor(p.Text3)
		ui.Text(c, "Large Cluster Detected").FontSize(16).FontWeight(500).TextColor(p.Text)
		ui.Text(c, "Swimlane view requires a namespace filter on large clusters. Select a namespace or switch to list view.").
			FontSize(13).TextColor(p.Text2).Wrap().MaxWidth(440).TextAlign(ui.Center)
		a.timelineNamespacePicker(c.Key("ns"), p)
		if a.settingsButton(c.Key("to-list"), "Switch to list view", setSecondary, false) {
			a.tl.showList(true)
		}
	})
}

// toolbarPill is one of the Timeline's round filters.
type toolbarPill struct {
	label, tooltip string
	icon           *ui.SVG
	count          int // −1 for none
	on, warn       bool
	// empty fades a filter that would leave nothing.
	empty, dashed, caret bool
}

func (a *App) pill(c *ui.Context, s toolbarPill) ui.Element {
	p := a.pal()
	b := ui.ButtonBase(c).Label(s.label).Row().Gap(6).Padding(5, 10).Radius(999).AlignItems(ui.Center).Shrink(0).Border(1, p.Border)
	if s.tooltip != "" {
		b.Tooltip(s.tooltip)
	}
	fg := p.Text2
	accent := cond(s.warn, p.Warning, p.Accent)
	switch {
	case s.on:
		fg = cond(s.warn, p.Warning, p.AccentText)
		b.Background(accent.Alpha(0.12)).Border(1, accent.Alpha(0.35)).Cursor(ui.CursorPointer)
	case s.empty:
		b.Opacity(0.45).Disabled(true)
	default:
		b.Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
	}
	if s.dashed && !s.on {
		b.BorderStyle(ui.BorderDashed)
	}
	b.Children(func() {
		if s.icon != nil {
			ui.Icon(c, s.icon).FontSize(14).TextColor(fg)
		}
		ui.Text(c, s.label).FontSize(14).FontWeight(500).TextColor(fg).SingleLine()
		if s.count >= 0 {
			ui.Text(c, groupedInt(s.count)).FontSize(12).TextColor(cond(s.on, fg, p.Text3)).FontFeatures("tnum").SingleLine()
		}
		if s.caret {
			ui.Icon(c, lucide.ChevronDown()).FontSize(13).TextColor(p.Text3)
		}
	})
	return b
}

// timelineRoomy is how wide the window is when the toolbar has room for a count
// of what it shows on the same line.
const timelineRoomy = 1600

func (a *App) timelineToolbar(c *ui.Context, p *palette) {
	tv := a.tl
	m := &tv.model
	st := m.queryStats
	width, _ := c.Size()
	roomy := width >= timelineRoomy
	ui.Row(c).Shrink(0).Padding(8, 16).Gap(8).AlignItems(ui.Center).Wrap().Background(p.Surface).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c.Key("search")).Width(176).Height(32).Padding(0, 10).Gap(6).AlignItems(ui.Center).Radius(6).Border(1, p.Border).
			Background(p.Elevated).Shrink(0).Children(func() {
			ui.Icon(c, lucide.Search()).FontSize(14).TextColor(p.Text3)
			ui.TextInputBase(c, &tv.query).Label("Search timeline").Placeholder("Search...").PlaceholderColor(p.Text3).
				Grow(1).Basis(0).MinWidth(0).FontSize(14).TextColor(p.Text)
			if tv.query != "" {
				x := ui.ButtonBase(c.Key("clear")).Label("Clear search").Cursor(ui.CursorPointer)
				x.Children(func() { ui.Icon(c, lucide.X()).FontSize(13).TextColor(p.Text3) })
				if x.Clicked() {
					tv.query = ""
				}
			}
		})
		for _, s := range []struct {
			src        eventSource
			label, tip string
			n          int
		}{
			{sourceAll, "All", "Everything — resource changes and K8s Events", st.total},
			{sourceChanges, "Changes", "Spec & status changes to the resource itself — creates, updates, deletes", st.changes},
			{sourceEvents, "K8s Events", "Native Kubernetes Event objects — what the cluster reported: scheduling, image pulls, restarts (Normal + Warning)", st.events},
		} {
			if a.pill(c.Key("src:"+s.label), toolbarPill{label: s.label, tooltip: s.tip, count: s.n, on: tv.filter.source == s.src, empty: s.n == 0}).Clicked() {
				tv.filter.source = s.src
			}
		}
		problems := st.problems(tv.filter.source)
		if a.pill(c.Key("problems"), toolbarPill{label: "Problems", icon: lucide.TriangleAlert(), count: problems, warn: true,
			on: tv.filter.problems, empty: problems == 0, tooltip: problemsTip(tv.filter.source)}).Clicked() {
			tv.filter.problems = !tv.filter.problems
		}
		a.timelineKinds(c.Key("kinds"), p)
		ui.Box(c).Size(1, 20).Background(p.Border).Shrink(0)
		hide := tv.filter.hideDeleted
		if a.pill(c.Key("deleted"), toolbarPill{label: cond(hide, "Deleted hidden", "Deleted"), icon: lucide.Trash2(), count: -1, on: hide,
			tooltip: cond(hide, "Delete events are hidden (resources with only deletions are not listed). Click to show them.",
				"Delete events are shown. Click to hide them — resources whose only events are deletions will disappear from the list.")}).Clicked() {
			tv.filter.hideDeleted = !hide
		}
		if n := len(tv.pins); n > 0 && !tv.list {
			if a.pill(c.Key("pinned-only"), toolbarPill{label: fmt.Sprint(n, cond(tv.pinnedOnly, " only", " pinned")), icon: lucide.Pin(), count: -1, on: tv.pinnedOnly,
				tooltip: cond(tv.pinnedOnly, "Showing pinned rows only. Click to show all rows again.",
					fmt.Sprintf("Show only the %s (resources and apps).", plural(n, "pinned row", "pinned rows")))}).Clicked() {
				tv.pinnedOnly = !tv.pinnedOnly
			}
		}
		ui.Row(c.Key("right")).Grow(1).Shrink(0).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
			if !tv.list {
				if roomy {
					ui.Text(c, fmt.Sprintf("Showing %s · %s%s", plural(len(m.pinned)+len(m.visible), "resource", "resources"),
						plural(m.inWindow, "event", "events"), cond(tv.filtering(), " (filtered)", ""))).
						FontSize(12).TextColor(p.Text3).SingleLine()
				}
				a.timelineViewMenu(c.Key("view"), p)
				a.timelineLegend(c.Key("legend"), p)
			}
			a.listOrLanes(c.Key("mode"), p)
			if a.iconButton(c.Key("refresh"), lucide.RefreshCw(), "Refresh", p.Text3) {
				a.readTimeline(true)
			}
		})
	})
}

// listOrLanes switches between the two ways to show the Timeline.
func (a *App) listOrLanes(c *ui.Context, p *palette) {
	tv := a.tl
	ui.Row(c).Padding(2).Gap(2).Radius(8).Background(p.Elevated).Border(1, p.Border).Shrink(0).Children(func() {
		for _, m := range []struct {
			label string
			icon  *ui.SVG
			list  bool
		}{{"List", lucide.List(), true}, {"Timeline", lucide.ChartGantt(), false}} {
			on := tv.list == m.list
			b := ui.ButtonBase(c.Key(m.label)).Label(m.label+" view").Row().Gap(6).Padding(4, 10).Radius(6).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).AccessSelected(on)
			fg := cond(on || b.Hovered(), p.Text, p.Text2)
			if on {
				b.Background(p.Raised)
			}
			b.Children(func() {
				ui.Icon(c, m.icon).FontSize(14).TextColor(fg)
				ui.Text(c, m.label).FontSize(13).FontWeight(500).TextColor(fg)
			})
			if b.Clicked() {
				tv.showList(m.list)
			}
		}
	})
}

func (a *App) timelineKinds(c *ui.Context, p *palette) {
	tv := a.tl
	n := len(tv.filter.kinds)
	b := a.pill(c, toolbarPill{label: "Kinds", icon: lucide.ListFilter(), count: cond(n > 0, n, -1), on: n > 0, dashed: true, caret: true, tooltip: "Filter by resource kind"})
	if b.Clicked() {
		tv.kindsOpen, tv.kindQuery = !tv.kindsOpen, ""
	}
	if !tv.kindsOpen {
		return
	}
	ui.PopoverBase(c.Key("panel"), b, &tv.kindsOpen, func(panel ui.Element) {
		popupPanel(panel, p, 256, "Filter kinds").Children(func() {
			all := tv.model.kinds
			ui.Row(c).Padding(4, 12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, "Filter kinds").FontSize(13).FontWeight(600).TextColor(p.Text).Grow(1)
				if quietButton(c.Key("bulk"), cond(n > 0, "Clear all", "Select all"), 12, p.AccentText, p.Text) {
					tv.filter.kinds = cond(n > 0, nil, slices.Clone(all))
				}
			})
			ui.Row(c).Padding(6, 12).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Icon(c, lucide.Search()).FontSize(13).TextColor(p.Text3)
				ui.TextInputBase(c, &tv.kindQuery).Label("Filter kinds").Placeholder("Filter kinds").PlaceholderColor(p.Text3).
					Grow(1).Basis(0).MinWidth(0).FontSize(13).TextColor(p.Text)
			})
			ui.Scroll(c.Key("rows")).MaxHeight(320).Children(func() {
				ui.Column(c).Padding(4).Children(func() {
					q := strings.ToLower(strings.TrimSpace(tv.kindQuery))
					if len(all) == 0 {
						ui.Text(c, "No kinds available.").FontSize(13).TextColor(p.Text3).Padding(8)
					}
					for _, k := range all {
						if q != "" && !strings.Contains(strings.ToLower(k), q) {
							continue
						}
						if menuRow(c.Key(k), p, k, slices.Contains(tv.filter.kinds, k)) {
							kinds := slices.Clone(tv.filter.kinds)
							if i := slices.Index(kinds, k); i >= 0 {
								tv.filter.kinds = slices.Delete(kinds, i, i+1)
							} else {
								tv.filter.kinds = append(kinds, k)
							}
						}
					}
				})
			})
			ui.Row(c).Padding(4, 12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, cond(n == 0, "All kinds", fmt.Sprintf("%d selected", n))).FontSize(12).TextColor(p.Text3).Grow(1)
				if quietButton(c.Key("done"), "Done", 12, p.Text2, p.Text) {
					tv.kindsOpen = false
				}
			})
		})
	})
}

// menuRow is an entry of a menu that can be ticked.
func menuRow(c *ui.Context, p *palette, label string, on bool) bool {
	b := ui.ButtonBase(c).Label(label).Row().FillWidth().Gap(8).Padding(6, 8).Radius(4).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).AccessSelected(on)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Box(c).Size(14, 14).Center().Shrink(0).Children(func() {
			if on {
				ui.Icon(c, lucide.Check()).FontSize(14).TextColor(p.Accent)
			}
		})
		ui.Text(c, label).FontSize(13).TextColor(p.Text).SingleLine().Shrink(1).MinWidth(0)
	})
	return b.Clicked()
}

func menuCaption(c *ui.Context, p *palette, text string) {
	ui.Text(c, text).FontSize(10).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3).Padding(6, 8)
}

func (a *App) timelineViewMenu(c *ui.Context, p *palette) {
	tv := a.tl
	b := a.pill(c, toolbarPill{label: "View", icon: lucide.SlidersHorizontal(), count: -1, caret: true, tooltip: "Sort and group the rows"})
	if b.Clicked() {
		tv.viewOpen = !tv.viewOpen
	}
	if !tv.viewOpen {
		return
	}
	ui.PopoverBase(c.Key("panel"), b, &tv.viewOpen, func(panel ui.Element) {
		popupPanel(panel, p, 208, "View options").Children(func() {
			ui.Column(c).Padding(4).Children(func() {
				menuCaption(c, p, "SORT")
				for _, s := range []struct {
					by         timelineSort
					label, tip string
				}{
					{sortImportance, "Importance", "Rank lanes by interestingness — health problems, activity, and variety float to the top."},
					{sortRecent, "Recent activity", "Order lanes by their most recent event in view — what just moved bubbles to the top."},
					{sortName, "Name (A→Z)", "Alphabetical by lane name (app groups by their title), case-insensitive."},
				} {
					if menuRowTip(c.Key("sort:"+s.label), p, s.label, s.tip, tv.sort == s.by) {
						tv.sort = s.by
						tv.viewOpen = false
					}
				}
				menuCaption(c, p, "GROUP BY")
				for _, g := range []struct {
					by         timelineGrouping
					label, tip string
				}{
					{groupByApp, "Application", "Group lanes into the applications defined by the server (workload grouping + evidence)."},
					{groupByOwner, "Workload", "Group by owning workload (Deployment→ReplicaSet→Pod, Service→Deployment)."},
					{groupFlat, "None", "No grouping — every resource is its own lane (K8s Events still attach to their owner)."},
				} {
					if menuRowTip(c.Key("group:"+g.label), p, g.label, g.tip, tv.grouping == g.by) {
						tv.grouping = g.by
						tv.viewOpen = false
					}
				}
			})
		})
	})
}

func (a *App) timelineLegend(c *ui.Context, p *palette) {
	tv := a.tl
	b := a.pill(c, toolbarPill{label: "Legend", icon: lucide.CircleQuestionMark(), count: -1})
	if b.Clicked() {
		tv.legendOpen = !tv.legendOpen
	}
	if !tv.legendOpen {
		return
	}
	dark := a.shell.dark
	ui.PopoverBase(c.Key("panel"), b, &tv.legendOpen, func(panel ui.Element) {
		popupPanel(panel, p, 280, "Legend").Children(func() {
			ui.Column(c).Padding(8, 12, 12, 12).Gap(6).Children(func() {
				line := func(label string, mark func()) {
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Width(40).Center().Shrink(0).Children(mark)
						ui.Text(c, label).FontSize(12).TextColor(p.Text2)
					})
				}
				menuCaption(c, p, "EVENTS")
				for _, l := range []struct {
					label string
					e     TimelineEvent
				}{
					{"Created", TimelineEvent{Source: "informer", EventType: "add"}},
					{"Modified", TimelineEvent{Source: "informer", EventType: "update"}},
					{"Deleted", TimelineEvent{Source: "informer", EventType: "delete"}},
					{"Warning or problem", TimelineEvent{Source: "k8s_event", EventType: "Warning"}},
					{"Historical (from metadata)", TimelineEvent{Source: "historical", EventType: "add"}},
				} {
					line(l.label, func() { eventGlyph(ui.Box(c), dark, p, &l.e, 13) })
				}
				line("Several events close together", func() {
					ui.Text(c, "×3").FontSize(11).FontWeight(600).TextColor(p.Text).Padding(2, 6).Radius(999).Background(p.Surface).Border(1, p.Border)
				})
				menuCaption(c, p, "HEALTH")
				for _, h := range []struct{ label, health string }{
					{"Healthy", "healthy"}, {"Degraded or rolling out", "degraded"}, {"Unhealthy", "unhealthy"},
					{"Mixed — some members unwell", "mixed"}, {"No signal", ""},
				} {
					line(h.label, func() { healthFill(ui.Box(c).Size(36, 7).Radius(2), dark, h.health) })
				}
			})
		})
	})
}

// apiGroup is the group of an apiVersion: "apps" of "apps/v1", "" for core.
func apiGroup(apiVersion string) string {
	if g, _, ok := strings.Cut(apiVersion, "/"); ok {
		return g
	}
	return ""
}

func problemsTip(src eventSource) string {
	switch src {
	case sourceChanges:
		return "Only changes that left the resource unhealthy or degraded."
	case sourceEvents:
		return "Only Warning-type events (e.g. ImagePullBackOff, FailedScheduling)."
	}
	return "Only problem activity: Warning events and changes that left a resource unhealthy or degraded. Combines with the source pick."
}

func menuRowTip(c *ui.Context, p *palette, label, tip string, on bool) bool {
	clicked := false
	ui.Box(c).Tooltip(tip).Children(func() { clicked = menuRow(c.Key("row"), p, label, on) })
	return clicked
}

// optionalKinds are CRDs Radar watches when installed, so their absence is no
// restriction (OPTIONAL_RESOURCE_KINDS).
var optionalKinds = map[string]bool{"gateways": true, "httpRoutes": true, "verticalPodAutoscalers": true}

// limitedAccess is useHasLimitedAccess: some kind Radar cannot list.
func (a *App) limitedAccess() bool {
	caps := a.capsFor("")
	if caps == nil {
		return false
	}
	for kind, ok := range caps.Resources {
		if !ok && !optionalKinds[kind] {
			return true
		}
	}
	return false
}

func rbacNote(c *ui.Context, p *palette) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.Shield()).FontSize(13).TextColor(p.Warning.Alpha(0.8))
		ui.Text(c, "Some resource types are not monitored due to RBAC restrictions").FontSize(13).TextColor(p.Warning.Alpha(0.8)).Wrap()
	})
}

// namespacesText names one namespace, or counts several.
func namespacesText(nss []string) string {
	if len(nss) == 1 {
		return nss[0]
	}
	return fmt.Sprintf("%d namespaces", len(nss))
}

func namespaceNote(c *ui.Context, p *palette, lead string, nss []string) {
	ui.RichText(c, ui.Span{Text: lead}, ui.Span{Text: namespacesText(nss), Weight: 500, Color: p.Text}).FontSize(13).TextColor(p.Text2).Wrap()
}

// timelineNamespacePicker is LargeClusterNamespacePicker: the lanes need one
// namespace on a large cluster.
func (a *App) timelineNamespacePicker(c *ui.Context, p *palette) {
	tv := a.tl
	q := strings.ToLower(strings.TrimSpace(tv.nsQuery))
	var shown []string
	for _, n := range a.namespaces {
		if strings.Contains(strings.ToLower(n), q) {
			shown = append(shown, n)
		}
	}
	ui.Column(c).Width(400).MaxHeight(360).Gap(8).AlignItems(ui.Stretch).Children(func() {
		field.SearchBar(c.Key("ns-search"), &tv.nsQuery, field.SearchBarProps{Placeholder: "Search namespaces..."})
		ui.Scroll(c.Key("ns-list")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).AlignItems(ui.Stretch).Children(func() {
				for _, n := range shown {
					b := ui.ButtonBase(c.Key(n)).Label(n).Row().FillWidth().Justify(ui.Start).Gap(8).Padding(7, 10).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if b.Hovered() {
						b.Background(p.Hover)
					}
					b.Children(func() {
						ui.Icon(c, lucide.Box()).FontSize(14).TextColor(p.Text3)
						ui.Text(c, n).FontSize(14).TextColor(p.Text).SingleLine().MinWidth(0)
					})
					if b.Clicked() {
						a.setNamespaces([]string{n})
					}
				}
			})
		})
		count := plural(len(a.namespaces), "namespace", "namespaces")
		switch {
		case len(shown) == 0 && q != "":
			count = "No namespaces match “" + strings.TrimSpace(tv.nsQuery) + "”"
		case q != "":
			count = fmt.Sprintf("%d of %s", len(shown), count)
		}
		ui.Text(c, count).FontSize(12).TextColor(p.Text3).TextAlign(ui.Center)
	})
}
