package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) topologyPage(c *ui.Context, tk *theme.Tokens) {
	tv := a.topo
	p := a.pal()
	large := tv.data.RequiresNamespaceFilter
	a.topoShortcuts(c)
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		if tv.loaded && !large && tv.err == nil {
			if tv.filtersOpen {
				a.topoFilters(c, p)
			} else {
				a.topoFilterRail(c, p)
			}
		}
		ui.Box(c.Key("topo-pane")).Grow(1).Basis(0).MinWidth(0).Clip().Background(p.Base).Children(func() {
			middle := func(fn func()) {
				ui.Column(c.Key("topo-middle")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Padding(64, 24).Justify(ui.Center).AlignItems(ui.Center).Children(fn)
			}
			switch {
			case !tv.loaded:
				middle(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
				return
			case tv.err != nil && len(tv.data.Nodes) == 0:
				middle(func() {
					feedback.Alert(c, "Could not read the topology", feedback.AlertProps{Type: feedback.Error, Description: tv.err.Error(), Selectable: true})
				})
			case large:
				middle(func() { a.topoLargeCluster(c, p) })
				return
			case len(tv.nodes) == 0:
				middle(func() {
					ui.Column(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "No resources found").FontSize(18).TextColor(p.Text2)
						ui.Text(c, "Select a namespace or check your cluster connection").FontSize(14).TextColor(p.Text3)
					})
				})
			default:
				a.topoCanvas(c, a.topo, p)
			}
			a.topoTopLeft(c, p)
			a.topoTopRight(c, p)
			a.topoBanners(c, p)
			if len(tv.nodes) > 0 {
				a.topoControls(c, p)
			}
			if tv.search.open {
				a.topoSearchPanel(c, p)
			}
		})
	})
	a.topoExportDialog(c, p)
	a.topoPromoteDialog(c, tv, p)
}

func (a *App) topoShortcuts(c *ui.Context) {
	tv := a.topo
	if c.FocusTakesText() || a.dock.shellFocused(c) || !tv.loaded || tv.data.RequiresNamespaceFilter || a.helpOpen || tv.export.open {
		return
	}
	zoom := func(f float32) { tv.cam = tv.cam.zoomAt(f, tv.paneW/2, tv.paneH/2) }
	switch {
	case c.Shortcut(0, ui.KeyF), c.Shortcut(0, ui.Key0):
		tv.fit = true
	case c.Shortcut(0, ui.KeyEqual), c.Shortcut(ui.Shift, ui.KeyEqual):
		zoom(1.2)
	case c.Shortcut(0, ui.KeyMinus):
		zoom(1 / 1.2)
	case c.Shortcut(0, ui.KeySlash):
		tv.openSearch()
	}
}

// segmented is the web UI's two-way switch: the chosen side filled with the
// accent.
func (a *App) segmented(c *ui.Context, labels []string, sel *int, changed func(int)) {
	a.segmentedTips(c, labels, nil, sel, changed)
}

func (a *App) segmentedTips(c *ui.Context, labels, tips []string, sel *int, changed func(int)) {
	p := a.pal()
	ui.Row(c).Gap(2).Padding(3).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		for i, l := range labels {
			b := ui.ButtonBase(c.Key(l)).Label(l).Row().Padding(5, 14).Radius(6).Cursor(ui.CursorPointer)
			if i < len(tips) && tips[i] != "" {
				b.Tooltip(tips[i])
			}
			color := p.Text2
			switch {
			case i == *sel:
				b.Background(p.Accent)
				color = ui.RGB(0xFF, 0xFF, 0xFF)
			case b.Hovered():
				b.Background(p.Hover)
			}
			b.Children(func() { ui.Text(c, l).FontSize(14).FontWeight(500).TextColor(color) })
			if b.Clicked() && i != *sel {
				*sel = i
				changed(i)
			}
		}
	})
}

// topoBars is where the search goes and how much the bars along the top take:
// a pane an open object leaves narrow has the search under the other controls.
func (a *App) topoBars() (searchTop, height float32) {
	tv := a.topo
	controls := float32(720) + cond[float32](tv.view == topoFleet || hasFleet(tv.data.Nodes), 65, 0)
	search := float32(140)
	if len(a.selectedNamespaces()) == 1 {
		search = 300
	}
	switch {
	case tv.paneW >= controls+search:
		return 16, 56
	case tv.paneW >= controls:
		return 60, 100
	}
	return 104, 144
}

func (a *App) topoTopLeft(c *ui.Context, p *palette) {
	tv := a.topo
	top, _ := a.topoBars()
	ui.Column(c.Key("topo-top-left")).Absolute().Left(16).Top(top).Gap(8).AlignItems(ui.Start).Children(func() {
		if picks := a.selectedNamespaces(); len(picks) == 1 {
			ui.Row(c.Key("crumb")).Gap(8).AlignItems(ui.Center).Children(func() {
				if inlineLink(c.Key("all"), p, "All Namespaces") {
					a.setNamespaces(nil)
				}
				ui.Text(c, "/").FontSize(14).TextColor(p.Text3)
				ui.Text(c, picks[0]).FontSize(14).FontWeight(500).TextColor(p.Text).NoWrap().Padding(4, 8).Radius(8).Background(p.Surface.Alpha(0.9)).Border(1, p.Border)
			})
		}
		b := ui.ButtonBase(c.Key("search")).Label("Search topology").Row().Gap(8).Padding(6, 12).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Background(p.Surface.Alpha(0.9)).Border(1, p.Border)
		if b.Hovered() {
			b.Background(p.Elevated)
		}
		b.Children(func() {
			ui.Icon(c, lucide.Search()).FontSize(14).TextColor(p.Text3)
			ui.Text(c, "Search").FontSize(14).TextColor(p.Text2)
			ui.Text(c, "/").Font(fontMono).FontSize(11).TextColor(p.Text3).Padding(1, 6).Radius(4).Background(p.Elevated).Border(1, p.Border)
		})
		if b.Clicked() {
			tv.openSearch()
		}
	})
}

func (a *App) topoTopRight(c *ui.Context, p *palette) {
	tv := a.topo
	bar := ui.Row(c.Key("topo-top-right")).Absolute().Right(16).Top(16).Gap(8).AlignItems(ui.Center)
	if top, _ := a.topoBars(); top > 60 {
		bar.Left(16).Wrap().Justify(ui.End)
	}
	bar.Children(func() {
		if tv.loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
		ui.Row(c.Key("fresh")).Gap(6).AlignItems(ui.Center).Padding(7, 12).Radius(8).Border(1, p.Border).Background(p.Surface.Alpha(0.9)).Children(func() {
			color := cond(tv.paused, p.Warning, p.Success)
			text := cond(tv.paused, cond(tv.missed, "Paused · changes waiting", "Paused"), "Auto-updating")
			if tv.err != nil {
				color, text = p.Error, "Could not update"
			}
			ui.Box(c).Size(7, 7).Radius(4).Background(color)
			ui.Text(c, text).FontSize(13).TextColor(p.Text2).NoWrap()
		}).Tooltip(cond(tv.err != nil, errText(tv.err), ""))

		pol := ui.ButtonBase(c.Key("policies")).Label("Policies").Row().Gap(6).Padding(7, 12).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			AccessSelected(tv.policies).Tooltip("Show NetworkPolicy effects on edges").Border(1, cond(tv.policies, rgbHex(0x4F46E5), p.Border)).
			Background(cond(tv.policies, rgbHex(0x4F46E5), p.Surface.Alpha(0.9)))
		fg := cond(tv.policies, rsWhite, p.Text2)
		pol.Children(func() {
			ui.Icon(c, lucide.ShieldCheck()).FontSize(14).TextColor(fg)
			ui.Text(c, "Policies").FontSize(13).FontWeight(500).TextColor(fg)
		})
		if pol.Clicked() {
			tv.policies = !tv.policies
			a.fetchTopology()
		}

		if tv.view != topoFleet {
			a.topoGroupMenu(c, p)
		}

		views := []string{topoResources, topoTraffic}
		labels := []string{"Resources", "Network Flow (config)"}
		tips := []string{"", "How requests should route, derived from Ingress, Services and routing CRDs (Traefik, Gateway API, Istio…) — not observed packets. Looking for observed, measured traffic? Open Live Traffic."}
		if tv.view == topoFleet || hasFleet(tv.data.Nodes) {
			views, labels = append(views, topoFleet), append(labels, "Fleet")
			tips = append(tips, "Cluster API fleet view — shows only CAPI resources and nodes")
		}
		sel := slices.Index(views, tv.view)
		a.segmentedTips(c.Key("topo-view"), labels, tips, &sel, func(i int) { a.setTopoView(views[i]) })
	})
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *App) topoGroupMenu(c *ui.Context, p *palette) {
	tv := a.topo
	choices := []struct{ mode, label string }{{groupNamespace, "By Namespace"}, {groupApp, "By App Label"}}
	if len(a.selectedNamespaces()) > 0 {
		choices = append([]struct{ mode, label string }{{groupNone, "No Grouping"}}, choices...)
	}
	label := "No Grouping"
	for _, ch := range choices {
		if ch.mode == tv.mode {
			label = ch.label
		}
	}
	b := ui.ButtonBase(c.Key("grouping")).Label("Grouping: "+label).Row().Gap(6).Padding(7, 12).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Background(p.Surface.Alpha(0.9)).Border(1, p.Border)
	if b.Hovered() {
		b.Background(p.Elevated)
	}
	b.Children(func() {
		ui.Icon(c, lucide.FolderTree()).FontSize(14).TextColor(p.Text2)
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(p.Text2)
		ui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(p.Text3)
	})
	if b.Clicked() {
		tv.groupOpen = !tv.groupOpen
	}
	if !tv.groupOpen {
		return
	}
	ui.PopoverBase(c.Key("grouping-menu"), b, &tv.groupOpen, func(panel ui.Element) {
		popupPanel(panel, p, 190, "Grouping").Children(func() {
			ui.Column(c).Padding(4).Children(func() {
				for _, ch := range choices {
					if menuRow(c.Key(ch.mode), p, ch.label, ch.mode == tv.mode) {
						tv.groupOpen = false
						a.setTopoGrouping(ch.mode)
					}
				}
			})
		})
	})
}

func (a *App) topoBanners(c *ui.Context, p *palette) {
	tv := a.topo
	t := tv.data
	if len(t.Warnings) == 0 && !t.SummaryMode {
		return
	}
	_, top := a.topoBars()
	ui.Column(c.Key("topo-banners")).Absolute().Left(0).Right(0).Top(top + 8).Gap(8).AlignItems(ui.Center).Children(func() {
		if len(t.Warnings) > 0 {
			a.topoWarnings(c.Key("warnings"), tv, p, t.Warnings)
		}
		if t.SummaryMode {
			ui.Row(c.Key("summary")).Gap(8).Padding(6, 14).Radius(16).AlignItems(ui.Center).Background(p.Surface).Border(1, p.Info.Alpha(0.4)).Children(func() {
				ui.Icon(c, lucide.Info()).FontSize(13).TextColor(p.Info)
				ui.Text(c, "Summary view — pods collapsed to counts. Filter to a smaller namespace to see individual pods.").FontSize(12).TextColor(p.Text2)
			})
		}
	})
}

// topoWarningGroups sorts what the server could not read or left out.
func topoWarningGroups(warnings []string) (rbac, limits, other []string) {
	for _, w := range warnings {
		switch {
		case strings.Contains(w, "RBAC not granted"):
			rbac = append(rbac, w)
		case strings.HasPrefix(w, "Topology view:"):
			limits = append(limits, strings.TrimSpace(strings.TrimPrefix(w, "Topology view:")))
		default:
			other = append(other, w)
		}
	}
	return rbac, limits, other
}

func (a *App) topoWarnings(c *ui.Context, tv *topoView, p *palette, warnings []string) {
	rbac, limits, other := topoWarningGroups(warnings)
	title, text := "Warning:", "Some resources failed to load. Data may be incomplete."
	switch {
	case len(rbac) == len(warnings):
		title, text = "Limited Access:", plural(len(rbac), "resource type", "resource types")+" not accessible due to RBAC restrictions."
	case len(limits) == len(warnings):
		title, text = "View limited:", "Large retained run history is summarized to keep the graph readable."
	}
	bg := p.Warning.Alpha(0.12).Over(p.Surface)
	ui.Column(c).MaxWidth(620).Gap(6).Padding(8, 14).Radius(8).Background(bg).Border(1, p.Warning.Alpha(0.4)).Children(func() {
		ui.Row(c.Key("line")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning).Shrink(0)
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text).NoWrap().Shrink(0)
			ui.Text(c, text).FontSize(13).TextColor(p.Text2).Shrink(1).MinWidth(0)
			if inlineLink(c.Key("details"), p, cond(tv.warnOpen, "Hide details", fmt.Sprintf("Show details (%d)", len(warnings)))) {
				tv.warnOpen = !tv.warnOpen
			}
		})
		if !tv.warnOpen {
			return
		}
		ui.Scroll(c.Key("all")).MaxHeight(220).Children(func() {
			ui.Column(c).Gap(6).Children(func() {
				for _, g := range []struct {
					title string
					items []string
				}{{"RBAC restrictions:", rbac}, {"View limits:", limits}, {"Other warnings:", other}} {
					if len(g.items) == 0 {
						continue
					}
					ui.Column(c.Key(g.title)).Gap(2).Children(func() {
						ui.Text(c, g.title).FontSize(12).FontWeight(600).TextColor(p.Text2)
						for i, w := range g.items {
							ui.Text(c.Key(i), w).FontSize(12).TextColor(p.Text2).Selectable().PaddingLeft(12)
						}
					})
				}
			})
		})
	})
}

func (a *App) topoLargeCluster(c *ui.Context, p *palette) {
	tv := a.topo
	q := strings.ToLower(strings.TrimSpace(tv.nsQuery))
	var shown []string
	for _, n := range a.namespaces {
		if strings.Contains(strings.ToLower(n), q) {
			shown = append(shown, n)
		}
	}
	ui.Column(c).Width(440).MaxHeight(520).Gap(12).Padding(24).Radius(12).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Text(c, "Large Cluster Detected").FontSize(18).FontWeight(600).TextColor(p.Text)
		ui.Text(c, "This cluster has too many resources to render the full topology. Select a namespace to explore.").FontSize(14).TextColor(p.Text2)
		field.SearchBar(c.Key("ns-search"), &tv.nsQuery, field.SearchBarProps{Placeholder: "Search namespaces..."})
		ui.Scroll(c.Key("ns-list")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Children(func() {
				for _, n := range shown {
					b := ui.ButtonBase(c.Key(n)).Label(n).Row().FillWidth().Gap(8).Padding(7, 10).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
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
		ui.Text(c, count).FontSize(12).TextColor(p.Text3)
	})
}

// topoKindRow is one kind of the Filters sidebar.
type topoKindRow struct {
	topoKindInfo
	count int
}

// kindRows are the kinds that can be drawn, by category. The Fleet view picks
// its kinds itself, so it lists only those.
func (tv *topoView) kindRows() []topoKindRow {
	count := map[string]int{}
	for _, n := range tv.data.Nodes {
		if n.Kind != "Internet" && (tv.view != topoFleet || topoFleetKinds[n.Kind]) {
			count[n.Kind]++
		}
	}
	var out []topoKindRow
	for k, n := range count {
		out = append(out, topoKindRow{topoKindOf(k), n})
	}
	rank := func(r topoKindRow) int {
		i := slices.IndexFunc(topoKinds, func(k topoKindInfo) bool { return k.kind == r.kind })
		if i < 0 {
			i = len(topoKinds)
		}
		cat := slices.IndexFunc(topoFilterCategories, func(x struct{ id, label string }) bool { return x.id == r.category })
		return cat*1000 + i
	}
	slices.SortFunc(out, func(x, y topoKindRow) int {
		return cmp.Or(rank(x)-rank(y), strings.Compare(x.label, y.label))
	})
	return out
}

func (tv *topoView) kindOn(kind string) bool {
	if kind == "ReplicaSet" {
		return tv.replicaSetsShown(tv.data.Nodes)
	}
	return tv.view == topoFleet || !tv.hidden[kind]
}

func (a *App) topoFilterRail(c *ui.Context, p *palette) {
	tv := a.topo
	rows := tv.kindRows()
	ui.Column(c.Key("topo-filters")).Width(44).Shrink(0).Padding(8, 6).Gap(4).AlignItems(ui.Center).Background(p.Surface).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		if a.iconButton(c.Key("expand"), lucide.ChevronRight(), "Show filters", p.Text2) {
			tv.filtersOpen = true
		}
		for _, r := range rows[:min(6, len(rows))] {
			on := tv.kindOn(r.kind)
			if a.iconButton(c.Key(r.kind), kindIcon(r.kind, ""), cond(on, "Hide ", "Show ")+r.label, cond(on, p.AccentText, p.TextDisabled)) && tv.view != topoFleet {
				a.toggleTopoKind(r.kind, on)
			}
		}
		if more := len(rows) - 6; more > 0 {
			ui.Text(c, fmt.Sprintf("+%d", more)).FontSize(11).TextColor(p.Text3)
		}
	})
}

func (a *App) topoFilters(c *ui.Context, p *palette) {
	tv := a.topo
	rows := tv.kindRows()
	kinds := make([]string, len(rows))
	allOn, allOff := true, true
	for i, r := range rows {
		kinds[i] = r.kind
		if tv.kindOn(r.kind) {
			allOff = false
		} else {
			allOn = false
		}
	}
	ui.Column(c.Key("topo-filters")).Width(224).Shrink(0).Background(p.Surface).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c.Key("head")).Padding(10, 12).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Filters").FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1)
			if a.iconButton(c.Key("collapse"), lucide.ChevronLeft(), "Hide filters", p.Text2) {
				tv.filtersOpen = false
			}
		})
		if tv.view != topoFleet {
			ui.Row(c.Key("all")).Gap(6).Padding(8, 12).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				if a.settingsButton(c.Key("show"), "Show All", setSecondary, allOn) {
					a.showAllKinds(kinds, true)
				}
				if a.settingsButton(c.Key("hide"), "Hide All", setSecondary, allOff) {
					a.showAllKinds(kinds, false)
				}
			})
		}
		ui.Scroll(c.Key("kinds")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Padding(8).Children(func() {
				last := ""
				for _, r := range rows {
					if r.category != last {
						last = r.category
						for _, cat := range topoFilterCategories {
							if cat.id == last {
								menuCaption(c.Key("cat:"+last), p, strings.ToUpper(cat.label))
							}
						}
					}
					a.topoFilterRow(c.Key(r.kind), p, r)
				}
				a.topoHeavyKinds(c, p)
			})
		})
		shown := 0
		hidden := map[string]int{}
		drawn := map[string]bool{}
		for _, n := range tv.nodes {
			drawn[n.ID] = true
		}
		total := 0
		for _, n := range tv.data.Nodes {
			if n.Kind == "Internet" {
				continue
			}
			total++
			if drawn[n.ID] {
				shown++
			} else {
				hidden[n.Kind]++
			}
		}
		text := fmt.Sprintf("Showing %d of %s", shown, plural(total, "resource", "resources"))
		if total > shown {
			text += fmt.Sprintf(" · %d filtered", total-shown)
		}
		foot := ui.Text(c.Key("foot"), text).FontSize(11).TextColor(p.Text3).Padding(8, 12).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
		if tip := hiddenKindsTip(hidden); tip != "" {
			foot.Tooltip(tip)
		}
	})
}

func hiddenKindsTip(hidden map[string]int) string {
	if len(hidden) == 0 {
		return ""
	}
	var rows []topoKindCount
	for k, n := range hidden {
		rows = append(rows, topoKindCount{k, n})
	}
	slices.SortFunc(rows, func(x, y topoKindCount) int { return cmp.Or(y.n-x.n, strings.Compare(x.kind, y.kind)) })
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = fmt.Sprintf("%d %s", r.n, r.kind)
	}
	return "Hidden by kind filter: " + strings.Join(parts, ", ")
}

func (a *App) topoFilterRow(c *ui.Context, p *palette, r topoKindRow) {
	tv := a.topo
	on := tv.kindOn(r.kind)
	b := ui.ButtonBase(c).Label(r.label).Row().FillWidth().Gap(8).Padding(5, 8).Radius(6).AlignItems(ui.Center).AccessSelected(on)
	if tv.view != topoFleet {
		b.Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
	}
	b.Children(func() {
		ui.Icon(c, kindIcon(r.kind, "")).FontSize(14).TextColor(cond(on, p.AccentText, p.TextDisabled)).Shrink(0)
		ui.Text(c, r.label).FontSize(13).TextColor(cond(on, p.Text, p.TextDisabled)).SingleLine().Grow(1).Basis(0).MinWidth(0)
		countPill(c, p, fmt.Sprint(r.count), false, !on)
	})
	if b.Clicked() && tv.view != topoFleet {
		a.toggleTopoKind(r.kind, on)
	}
}

// topoHeavyKinds are the kinds the server left out of a large cluster's graph.
func (a *App) topoHeavyKinds(c *ui.Context, p *palette) {
	tv := a.topo
	var kinds []string
	for _, k := range tv.data.HiddenKinds {
		if slices.ContainsFunc(topoKinds, func(x topoKindInfo) bool { return x.kind == k }) && !tv.confirmed[k] {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		return
	}
	ui.Column(c.Key("heavy")).MarginTop(10).Gap(4).Padding(8).Radius(8).Background(p.Warning.Alpha(0.08)).Border(1, p.Warning.Alpha(0.3)).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Zap()).FontSize(12).TextColor(p.Warning)
			ui.Text(c, "Hidden for Performance").FontSize(12).FontWeight(600).TextColor(p.Warning)
		})
		for _, k := range kinds {
			label := topoKindOf(k).label
			b := ui.ButtonBase(c.Key(k)).Label("Show "+label).Row().FillWidth().Gap(8).Padding(4, 6).Radius(4).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(p.Hover)
			}
			b.Children(func() {
				ui.Icon(c, kindIcon(k, "")).FontSize(14).TextColor(p.Text3)
				ui.Text(c, label).FontSize(13).TextColor(p.Text2).SingleLine().MinWidth(0)
			})
			if b.Clicked() {
				tv.asking = k
			}
			if tv.asking != k {
				continue
			}
			ui.Column(c.Key("ask:" + k)).Gap(6).Padding(8).Radius(6).Background(p.Elevated).Children(func() {
				ui.Text(c, "Performance Warning").FontSize(12).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "Showing "+label+"s may slow down the topology view in large clusters.").FontSize(12).TextColor(p.Text2)
				ui.Row(c).Gap(6).Children(func() {
					if a.settingsButton(c.Key("yes"), "Show Anyway", setBrand, false) {
						tv.asking = ""
						tv.confirmed[k] = true
						a.toggleTopoKind(k, false)
					}
					if a.settingsButton(c.Key("no"), "Cancel", setSecondary, false) {
						tv.asking = ""
					}
				})
			})
		}
	})
}

var topoEdgeLegend = []struct{ label, typ string }{
	{"routes to", "routes-to"}, {"exposes", "exposes"}, {"manages", "manages"}, {"configures", "configures"},
	{"uses", "uses"}, {"protects", "protects"}, {"references", "references"},
}

func (a *App) topoControls(c *ui.Context, p *palette) {
	tv := a.topo
	button := func(label string, icon *ui.SVG, color ui.Color) bool {
		b := ui.ButtonBase(c.Key(label)).Label(label).Row().Size(28, 28).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(label)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() { ui.Icon(c, icon).FontSize(14).TextColor(color) })
		return b.Clicked()
	}
	group := func(key string, fn func()) {
		ui.Column(c.Key(key)).Radius(6).Clip().Background(p.Surface).Border(1, p.Border).Children(fn)
	}
	zoom := func(f float32) { tv.cam = tv.cam.zoomAt(f, tv.paneW/2, tv.paneH/2) }
	ui.Column(c.Key("topo-controls")).Absolute().Left(16).Bottom(16).Gap(8).AlignItems(ui.Start).Children(func() {
		if tv.mode != groupNone && tv.view != topoFleet {
			group("levels", func() {
				if len(a.selectedNamespaces()) != 1 || tv.mode == groupApp {
					if button("Collapse all groups", lucide.ChevronsDownUp(), p.Text2) {
						a.setAllLevels(levelChip)
					}
				}
				if button("All workload cards", lucide.LayoutGrid(), p.Text2) {
					a.setAllLevels(levelCards)
				}
				if button("Expand all groups", lucide.ChevronsUpDown(), p.Text2) {
					a.setAllLevels(levelFull)
				}
			})
		}
		group("view", func() {
			if button("Zoom in", lucide.Plus(), p.Text2) {
				zoom(1.2)
			}
			if button("Zoom out", lucide.Minus(), p.Text2) {
				zoom(1 / 1.2)
			}
			if button("Fit view", lucide.Maximize(), p.Text2) {
				tv.fit = true
			}
			if a.SaveText != nil && button("Export graph", lucide.Download(), p.Text2) {
				tv.openExport(c.Now())
			}
			label, icon := "Pause live updates", lucide.Pause()
			if tv.paused {
				label, icon = "Resume live updates", lucide.Play()
			}
			if button(label, icon, cond(tv.paused, p.Warning, p.Text2)) {
				a.setTopoPaused(!tv.paused)
			}
		})
		if tv.view == topoTraffic {
			return
		}
		if tv.legendOpen {
			refs := slices.ContainsFunc(tv.scene.edges, func(e sceneEdge) bool { return e.Type == "references" })
			ui.Column(c.Key("legend")).Gap(4).Padding(8, 12).Radius(6).Background(p.Raised.Alpha(0.95)).Border(1, p.Border).Children(func() {
				ui.Text(c, "EDGE COLORS").FontSize(10).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3)
				for _, e := range topoEdgeLegend {
					if e.typ == "references" && !refs {
						continue
					}
					ui.Row(c.Key(e.typ)).Gap(8).AlignItems(ui.Center).Children(func() {
						color := topoEdgeColor(tv.view, e.typ)
						ui.Box(c).Size(20, 2).Draw(func(pt *ui.Painter, r ui.Rect) {
							if e.typ != "references" {
								pt.Fill(r, color, 1)
								return
							}
							for x := float32(0); x < r.W; x += 5 {
								pt.Fill(ui.Rect{X: r.X + x, Y: r.Y, W: 2, H: r.H}, color, 0)
							}
						})
						ui.Text(c, e.label).FontSize(11).TextColor(p.Text2)
					})
				}
			})
		}
		group("legend-toggle", func() {
			if button("Edge color legend", lucide.Info(), p.Text2) {
				tv.legendOpen = !tv.legendOpen
			}
		})
	})
}

func (a *App) topoSearchPanel(c *ui.Context, p *palette) {
	tv := a.topo
	s := &tv.search
	found, hiddenCount := tv.topoMatches()
	s.index = min(max(s.index, 0), max(len(found)-1, 0))
	back := ui.Box(c.Key("topo-search-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.4))
	if back.Clicked() {
		tv.closeSearch()
		return
	}
	ui.Row(c.Key("topo-search")).Absolute().Left(0).Right(0).Top(72).Justify(ui.Center).Children(func() {
		panel := ui.Column(c.Key("panel")).Width(512).Radius(12).Clip().Background(p.Surface).Border(1, p.BorderLight).Shadow(0, 20, 50, 0, ui.RGBA(0, 0, 0, 0.35)).Label("Search topology")
		// A click on the panel's own ground must not reach the backdrop.
		_ = panel.Clicked()
		panel.Children(func() {
			ui.Row(c.Key("in")).Gap(10).Padding(12, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Icon(c, lucide.Search()).FontSize(18).TextColor(p.Text3)
				in := ui.TextInputBase(c.Key("query"), &s.query).Label("Search resources").Placeholder("Search resources by name, kind, or namespace...").PlaceholderColor(p.Text3).
					Grow(1).Basis(0).MinWidth(0).FontSize(15).TextColor(p.Text).Bind(&s.input).
					OnTextKey(func(k ui.TextKey) bool {
						switch k.Key {
						case ui.KeyDown:
							s.index = min(s.index+1, max(len(found)-1, 0))
						case ui.KeyUp:
							s.index = max(s.index-1, 0)
						case ui.KeyEnter:
							if s.index < len(found) {
								a.goToNode(found[s.index])
							}
						case ui.KeyEscape:
							tv.closeSearch()
						default:
							return false
						}
						return true
					})
				if s.focus {
					s.focus = false
					s.input.Focus(c)
				}
				if in.Changed() {
					s.index = 0
				}
				ui.Text(c, "ESC").Font(fontMono).FontSize(11).TextColor(p.Text3).Padding(2, 6).Radius(4).Background(p.Elevated).Border(1, p.Border)
			})
			switch {
			case strings.TrimSpace(s.query) == "":
				ui.Column(c.Key("empty")).Padding(28, 16).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Search for resources in the topology").FontSize(14).TextColor(p.Text2)
					ui.Row(c).Gap(8).Children(func() {
						for _, q := range []string{"nginx", "service/api", "production"} {
							ui.Text(c.Key(q), q).Font(fontMono).FontSize(12).TextColor(p.Text3).Padding(3, 8).Radius(4).Background(p.Elevated)
						}
					})
				})
			case len(found) == 0:
				name := map[string]string{topoFleet: "Fleet", topoTraffic: "Network Flow"}[tv.view]
				name = firstNonEmpty(name, "Resources")
				ui.Column(c.Key("none")).Padding(28, 16).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("No resources found for %q in %s", strings.TrimSpace(s.query), name)).FontSize(14).TextColor(p.Text2)
					if hiddenCount > 0 {
						ui.Text(c, fmt.Sprintf("%s hidden by the current view (%s). Switch view to see them.", plural(hiddenCount, "match is", "matches are"), name)).FontSize(12).TextColor(p.Text3).TextAlign(ui.Center)
					}
				})
			default:
				ui.Scroll(c.Key("rows")).MaxHeight(360).Children(func() {
					ui.Column(c).Padding(6).Children(func() {
						for i, n := range found {
							b := ui.ButtonBase(c.Key(n.ID)).Label(refLabel(n.Kind, n.namespace(), n.Name)).Row().FillWidth().Gap(10).Padding(8, 10).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).AccessSelected(i == s.index)
							if b.Hovered() && s.hover != n.ID {
								s.hover = n.ID
								s.index = i
							}
							if i == s.index {
								b.Background(p.Selection)
							}
							b.Children(func() {
								ui.Icon(c, kindIcon(topoResourceKind(n), topoNodeGroup(n))).FontSize(16).TextColor(p.Text3).Shrink(0)
								ui.Text(c, n.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
								ui.Text(c, topoShortKind(n.Kind)).FontSize(11).TextColor(p.Text2).NoWrap().Shrink(0).Padding(2, 6).Radius(4).Background(p.Elevated)
								ui.Box(c).Grow(1)
								ui.Text(c, n.namespace()).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(1).MinWidth(0)
							})
							if b.Clicked() {
								a.goToNode(n)
							}
						}
					})
				})
			}
			ui.Row(c.Key("foot")).Gap(14).Padding(8, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				for _, h := range [][2]string{{"↑↓", "Navigate"}, {"↵", "Zoom to resource"}} {
					ui.Row(c.Key(h[1])).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, h[0]).Font(fontMono).FontSize(11).TextColor(p.Text3)
						ui.Text(c, h[1]).FontSize(11).TextColor(p.Text3)
					})
				}
			})
		})
	})
}

func (a *App) topoPromoteDialog(c *ui.Context, tv *topoView, p *palette) {
	pr := tv.promote
	if pr == nil || !pr.open {
		return
	}
	open := overlayDialog(c.Key("topo-promote"), p, "Promote "+pr.name, 440, func(panel ui.Element, close func()) {
		ui.Column(c).Padding(20).Gap(12).Children(func() {
			ui.Text(c, "Promote "+pr.name+"?").FontSize(16).FontWeight(600).TextColor(p.Text)
			if s := strings.Trim(pr.act.label+" · "+pr.act.note, " ·"); s != "" {
				ui.Text(c, s).FontSize(14).TextColor(p.Text)
			}
			ui.Text(c, "Promoting lifts this pause and the rollout continues to its next step. If it has moved on since this card was drawn, nothing is changed.").FontSize(13).TextColor(p.Text2)
			if pr.err != nil {
				feedback.Alert(c, "Could not promote the rollout", feedback.AlertProps{Type: feedback.Error, Description: pr.err.Error(), Selectable: true})
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, pr.busy) {
					close()
				}
				if a.settingsButton(c.Key("go"), cond(pr.busy, "Promoting…", "Promote"), setBrand, pr.busy) {
					a.runPromote(tv)
				}
			})
		})
	})
	if !open && !pr.busy {
		pr.open = false
	}
}

func (a *App) topoExportDialog(c *ui.Context, p *palette) {
	tv := a.topo
	x := &tv.export
	if !x.open {
		return
	}
	open := overlayDialog(c.Key("topo-export"), p, "Export topology", 360, func(panel ui.Element, close func()) {
		pick := func(key, label string, labels []string, sel int, set func(int)) {
			ui.Column(c.Key(key)).Gap(4).AlignItems(ui.Start).Children(func() {
				setLabel(c, p, label)
				a.segmented(c.Key("choices"), labels, &sel, set)
			})
		}
		format := exportFormats[x.format]
		ui.Column(c).Padding(20).Gap(14).Children(func() {
			ui.Text(c, "Export topology").FontSize(16).FontWeight(600).TextColor(p.Text)
			setField(c, p, "Filename", "", &x.name, "topology")
			if format.ext != "drawio" {
				pick("capture", "Capture", []string{"Entire graph", "Visible area"}, cond(x.visible, 1, 0), func(i int) { x.visible = i == 1 })
			}
			labels := make([]string, len(exportFormats))
			for i, f := range exportFormats {
				labels[i] = f.label
			}
			pick("format", "Format", labels, x.format, func(i int) { x.format = i })
			if format.ext == "png" {
				if x.visible {
					pick("quality", "Quality", []string{"Standard", "High (2x)", "Ultra (3x)"}, x.scale-1, func(i int) { x.scale = i + 1 })
				}
				w, h := tv.exportSize()
				ui.Text(c, fmt.Sprintf("Output: %d × %d px", w, h)).FontSize(12).TextColor(p.Text3)
			}
			if format.ext != "drawio" {
				choice.Checkbox(c.Key("transparent"), &x.transparent, "Transparent background", choice.CheckboxProps{})
			}
			if x.err != nil {
				feedback.Alert(c, "Could not export the graph", feedback.AlertProps{Type: feedback.Error, Description: x.err.Error(), Selectable: true})
			}
			ui.Row(c.Key("buttons")).Gap(8).Justify(ui.End).Children(func() {
				if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, x.busy) {
					close()
				}
				if a.settingsButton(c.Key("go"), cond(x.busy, "Exporting…", "Export"), setBrand, x.busy) {
					a.runTopoExport()
				}
			})
		})
	})
	if !open && !x.busy {
		x.open = false
	}
}
