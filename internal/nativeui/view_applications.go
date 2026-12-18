package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// applicationsPage is the web UI's Applications surface
// (packages/k8s-ui/src/components/applications).
func (a *App) applicationsPage(c *ui.Context, tk *theme.Tokens) {
	v := a.apps
	if v.open != "" {
		if r := v.openRow(); r != nil {
			a.applicationDetail(c, tk, r)
			return
		}
		if v.loaded {
			v.open = ""
		}
	}
	p := a.pal()
	all, shown, systemCount := v.entries()
	ui.Column(c).Fill().Children(func() {
		ui.Column(c).Shrink(0).Padding(16, 24, 0, 24).Gap(12).Children(func() {
			pageHeader(c, tk, "Applications", "Deployable software in this cluster — your services, workers, and jobs, grouped by app/release evidence.", false, func() {
				a.appsHeaderRight(c, all)
			})
			appsDistribution(c, p, all)
		})
		// Below 61rem the 13rem rail would leave the table less than its
		// 48rem, so the web stacks the filters above it, folded.
		stack := v.bodyW > 0 && v.bodyW < 976
		body := ui.Row(c)
		if stack {
			body = ui.Column(c)
		}
		body.Grow(1).Basis(0).MinHeight(0).MarginTop(12).AlignItems(ui.Stretch).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
		defer func() {
			if w := body.LayoutBounds().W; w != v.bodyW {
				v.bodyW = w
				c.Invalidate()
			}
		}()
		body.Children(func() {
			a.appsFilterRail(c, all, systemCount, stack)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Row(c).Shrink(0).Padding(10, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
					ui.Box(c.Key("apps-search")).Grow(1).MaxWidth(448).Children(func() {
						field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Search..."})
					})
				})
				switch {
				case v.err != nil && !v.loaded:
					ui.Box(c).Padding(16).Children(func() {
						feedback.Alert(c, "Failed to load applications", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
					})
				case !v.loaded:
					ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
				case len(shown) == 0:
					total := len(all)
					ui.Box(c).Padding(16).Children(func() {
						ui.Column(c).Padding(32, 24).Gap(6).AlignItems(ui.Center).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
							ui.Text(c, cond(total == 0, "No applications detected yet", "No applications match the filters")).FontSize(14).FontWeight(500).TextColor(p.Text)
							ui.Text(c, cond(total == 0, "Deploy services, workers, or jobs to this cluster to see them grouped by app.", "Clear the filters above.")).FontSize(12).TextColor(p.Text2)
						})
					})
				default:
					if v.data.Access != nil && v.data.Access.Restricted {
						ui.Box(c).Padding(8, 16).Children(func() {
							feedback.Alert(c, "Some namespaces are hidden by your access, so applications there are not shown.", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
						})
					}
					a.appsTable(c, appFoldGroups(shown, v.expanded, strings.TrimSpace(v.query) != ""))
				}
			})
		})
	})
}

// appTileOrder is the order of the header's health tiles.
var appTileOrder = []string{"unhealthy", "degraded", "healthy", "neutral", "unknown"}

func (a *App) appsHeaderRight(c *ui.Context, all []appEntry) {
	v := a.apps
	p := a.pal()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(cond(v.err == nil, p.Success, p.Warning))
			label := "Auto-updating"
			if !v.at.IsZero() {
				label += " · updated " + updatedAgo(v.at)
			}
			ui.Text(c, label).FontSize(12).TextColor(p.Text2)
			if v.loading {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			} else if a.iconButton(c.Key("apps-refresh"), lucide.RefreshCw(), "Refresh", p.Text3) {
				a.loadApplications()
			}
		})
		if !v.loaded {
			return
		}
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			summaryTile(c.Key("tile-all"), p, fmt.Sprint(len(all)), cond(len(all) == 1, "application", "applications"), p.Text, false)
			counts := map[string]int{}
			for _, e := range all {
				counts[e.health]++
			}
			for _, h := range appTileOrder {
				sel := v.filters["health"][h]
				if counts[h] == 0 && !sel {
					continue
				}
				if summaryTile(c.Key("tile-"+h), p, fmt.Sprint(counts[h]), appHealthLabels[h], appHealthColor(p, h), sel) {
					a.toggleAppFilter("health", h)
				}
			}
		})
	})
}

// appsDistribution is the web UI's DistributionBar: the share of each health.
func appsDistribution(c *ui.Context, p *palette, all []appEntry) {
	if len(all) == 0 {
		return
	}
	counts := map[string]int{}
	for _, e := range all {
		counts[e.health]++
	}
	ui.Row(c).Height(4).Shrink(0).Gap(2).Children(func() {
		for _, h := range appHealthOrder {
			if n := counts[h]; n > 0 {
				ui.Box(c.Key("dist-" + h)).Height(4).Grow(float32(n)).Basis(0).Radius(2).Background(appHealthColor(p, h)).
					Tooltip(fmt.Sprintf("%s: %d", appHealthLabels[h], n))
			}
		}
	})
}

func appHealthColor(p *palette, h string) ui.Color {
	switch h {
	case "unhealthy":
		return p.Error
	case "degraded":
		return p.Warning
	case "healthy":
		return p.Success
	case "neutral":
		return p.Info
	}
	return p.Text3
}

// appTone is a CHIP_TONE of the Applications chip dialect.
func appChipTone(p *palette, tone string) ui.Color {
	switch tone {
	case "emerald":
		return p.Success
	case "amber":
		return p.Warning
	case "rose":
		return p.Error
	case "sky", "blue":
		return p.Info
	case "violet":
		return ui.RGB(0xA7, 0x8B, 0xFA)
	case "muted":
		return p.Text3
	}
	return p.Text2
}

func (a *App) toggleAppFilter(facet, value string) {
	v := a.apps
	sel := v.filters[facet]
	if sel == nil {
		sel = map[string]bool{}
		v.filters[facet] = sel
	}
	if sel[value] {
		delete(sel, value)
	} else {
		sel[value] = true
	}
}

type facetOption struct {
	value, label, tip string
	count             int
	tone              ui.Color
}

// appsFilterRail is the web UI's FilterRailPanel with the Status, Class, Type,
// Environment and Source facets.
func (a *App) appsFilterRail(c *ui.Context, all []appEntry, systemCount int, stack bool) {
	v := a.apps
	p := a.pal()
	counts := map[string]map[string]int{}
	for _, f := range appFacets {
		counts[f] = map[string]int{}
	}
	for _, e := range all {
		for _, f := range appFacets {
			for _, val := range e.facetValues(f) {
				counts[f][val]++
			}
		}
	}
	opts := func(facet string, order []string, labels, tips map[string]string, tone func(string) ui.Color) []facetOption {
		var out []facetOption
		for _, val := range order {
			if n := counts[facet][val]; n > 0 || v.filters[facet][val] {
				o := facetOption{value: val, label: orDefault(labels[val], val), tip: tips[val], count: n, tone: p.Text3}
				if tone != nil {
					o.tone = tone(val)
				}
				out = append(out, o)
			}
		}
		return out
	}
	active := 0
	for _, sel := range v.filters {
		active += len(sel)
	}
	if v.showSystem {
		active++
	}
	rail := ui.Column(c.Key("apps-filters")).Shrink(0).Background(p.Surface).BorderColor(p.Border)
	if stack {
		rail.BorderWidth(0, 0, 1, 0)
	} else {
		rail.Width(208).BorderWidth(0, 1, 0, 0)
	}
	rail.Children(func() {
		head := ui.Row(c).AlignItems(ui.Center).Gap(8)
		if stack {
			head.Padding(6, 12)
		} else {
			head.Padding(10, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.Border)
		}
		head.Children(func() {
			if stack {
				t := ui.ButtonBase(c.Key("filters-toggle")).Label("Filters").Row().Gap(8).AlignItems(ui.Center).MinHeight(36).Cursor(ui.CursorPointer).Grow(1).Justify(ui.Start)
				t.Children(func() {
					ui.Icon(c, lucide.SlidersHorizontal()).FontSize(16).TextColor(p.Text2)
					ui.Text(c, "Filters").FontSize(14).FontWeight(500).TextColor(p.Text)
					if active > 0 {
						ui.Box(c).MinWidth(16).Height(16).Padding(0, 4).Radius(8).Background(brand500).Center().Children(func() {
							ui.Text(c, fmt.Sprint(active)).FontSize(10).FontWeight(600).TextColor(ui.RGB(0xFF, 0xFF, 0xFF))
						})
					}
					ui.Icon(c, cond(v.filtersOpen, lucide.ChevronUp, lucide.ChevronDown)()).FontSize(14).TextColor(p.Text3)
				})
				if t.Clicked() {
					v.filtersOpen = !v.filtersOpen
				}
			} else {
				ui.Text(c, "Filters").FontSize(14).FontWeight(500).TextColor(p.Text).Grow(1)
			}
			if active > 0 {
				b := ui.ButtonBase(c.Key("clear-filters")).Label("Clear").Cursor(ui.CursorPointer)
				b.Children(func() { ui.Text(c, "Clear").FontSize(11).FontWeight(500).TextColor(p.AccentText) })
				if b.Clicked() {
					clear(v.filters)
					v.showSystem = false
				}
			}
		})
		if stack && !v.filtersOpen {
			return
		}
		list := ui.Scroll(c.Key("apps-filter-scroll"))
		if stack {
			list.MaxHeight(224).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
		} else {
			list.Grow(1).Basis(0).MinHeight(0)
		}
		list.Children(func() {
			ui.Column(c).Children(func() {
				a.facet(c.Key("f-health"), lucide.HeartPulse(), "Status", "", "health", opts("health", appHealthOrder, appHealthLabels, nil, func(h string) ui.Color { return appHealthColor(p, h) }))
				a.facet(c.Key("f-class"), lucide.Layers(), "Class", "", "class", opts("class", appClassOrder, appClassLabels, nil, nil))
				a.facet(c.Key("f-type"), lucide.Shapes(), "Type", "", "type", opts("type", appCategoryOrder, appCategoryLabel, appCategoryTips, nil))
				a.facet(c.Key("f-env"), lucide.Globe(), "Environment", appEnvHint, "env", opts("env", appEnvFacetOrder(counts["env"], v.filters["env"]), map[string]string{"none": "unlabeled"}, nil, nil))
				a.facet(c.Key("f-source"), lucide.Tag(), "Source", "", "source", opts("source", appSourceOrder, appSourceLabels, nil, nil))
				if systemCount > 0 || v.showSystem {
					b := ui.ButtonBase(c.Key("show-system")).Label("Show system namespaces").Row().Gap(8).Padding(8, 12).AlignItems(ui.Center).
						BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Cursor(ui.CursorPointer)
					if b.Hovered() {
						b.Background(p.Hover)
					}
					b.Children(func() {
						ui.Icon(c, cond(v.showSystem, lucide.SquareCheck(), lucide.Square())).FontSize(14).TextColor(cond(v.showSystem, p.AccentText, p.Text3))
						ui.Text(c, "Show system namespaces").FontSize(11).TextColor(p.Text2).Grow(1)
						ui.Text(c, fmt.Sprint(systemCount)).FontSize(11).TextColor(p.Text3)
					})
					if b.Clicked() {
						v.showSystem = !v.showSystem
					}
				}
			})
		})
	})
}

// appEnvFacetOrder lists the environments most promoted first, as the web
// UI's rail does; the rest keep the order they were first seen in.
func appEnvFacetOrder(counts map[string]int, selected map[string]bool) []string {
	var envs []string
	for env := range counts {
		envs = append(envs, env)
	}
	for env := range selected {
		if !slices.Contains(envs, env) {
			envs = append(envs, env)
		}
	}
	slices.Sort(envs)
	rank := func(env string) int {
		if r, ok := appEnvRank(env); ok && env != "none" {
			return r
		}
		return -1
	}
	slices.SortStableFunc(envs, func(x, y string) int { return rank(y) - rank(x) })
	return envs
}

func (a *App) facet(c *ui.Context, icon *ui.SVG, title, info, facet string, opts []facetOption) {
	if len(opts) == 0 {
		return
	}
	p := a.pal()
	sel := a.apps.filters[facet]
	ui.Column(c).PaddingBottom(6).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Gap(6).Padding(10, 12, 6, 12).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(12).TextColor(p.Text3)
			ui.Text(c, strings.ToUpper(title)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text2)
			if info != "" {
				ui.Icon(c, lucide.Info()).FontSize(12).TextColor(p.Text3).Tooltip(info)
			}
		})
		for _, o := range opts {
			on := sel[o.value]
			b := ui.ButtonBase(c.Key("opt-"+o.value)).Label(o.label).Row().Gap(8).Padding(5, 12, 5, 20).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			if o.tip != "" {
				b.Tooltip(o.tip)
			}
			switch {
			case on:
				b.Background(p.SelectionStrong)
			case b.Hovered():
				b.Background(p.Hover)
			}
			b.Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(o.tone)
				ui.Text(c, o.label).FontSize(11).FontWeight(500).TextColor(cond(on, p.Text, p.Text2)).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, fmt.Sprint(o.count)).FontSize(11).TextColor(p.Text3)
			})
			if b.Clicked() {
				a.toggleAppFilter(facet, o.value)
			}
		}
	})
}

func (a *App) appsTable(c *ui.Context, rows []appFoldRow) {
	v := a.apps
	p := a.pal()
	cols := []ui.TableColumn{
		{Title: "Application", ID: "name", MinWidth: 220, Sortable: true},
		{Title: "Namespace", Width: 140},
		{Title: "Env", Width: 120},
		{Title: "Class", Width: 90},
		{Title: "Runtime", ID: "ready", Width: 160, Sortable: true},
		{Title: "Version", ID: "version", Width: 130, Sortable: true},
		{Title: "Workloads", MinWidth: 160},
		{Title: "", ID: "open", Width: 32, Fixed: true},
	}
	// Below 1200 the web fixes the columns to shares of the table, never
	// narrower than 48rem, so every column stays in view.
	if w := v.tableW; w > 0 && w < 1200 {
		w = max(w, 768) - 32
		for i, share := range []float32{21, 14, 12, 11, 15, 11, 12} {
			cols[i].Width, cols[i].MinWidth = w*share/96, 0
		}
	}
	v.table.Key = func(i int) any {
		if rows[i].group {
			return "group:" + rows[i].key
		}
		return "app:" + rows[i].entry.row.Key
	}
	before := v.selected
	table := ui.Table(c, webTable(c, &v.table), webCols(cols), len(rows), func(row, col int) {
		if r := rows[row]; r.group {
			a.appGroupCell(c, p, r, col)
		} else {
			a.appInstanceCell(c, p, r, col)
		}
	}).Grow(1).Basis(0).MinHeight(0).Label("Applications")
	if w := table.LayoutBounds().W; w != v.tableW {
		v.tableW = w
		c.Invalidate()
	}
	if v.selected != before && v.selected >= 0 && v.selected < len(rows) {
		if r := rows[v.selected]; r.group {
			v.expanded[r.key] = !v.expanded[r.key]
		} else {
			a.openApplication(r.entry.row.Key)
		}
		v.selected = -1
	}
}

func appStripe(c *ui.Context, p *palette, health, tip string) {
	ui.Box(c).Size(4, 28).Radius(2).Shrink(0).Background(appHealthColor(p, health)).Tooltip(tip)
}

func (a *App) appGroupCell(c *ui.Context, p *palette, r appFoldRow, col int) {
	v := a.apps
	rowsOf := func() []*appRow {
		out := make([]*appRow, 0, len(r.members))
		for _, m := range r.members {
			out = append(out, m.row)
		}
		return out
	}
	switch col {
	case 0:
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			appStripe(c, p, r.health, appRuntimeLabel(rowsOf(), r.class, r.health))
			ui.Icon(c, cond(r.expanded, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3).Shrink(0)
			ui.Text(c, r.label).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0).Tooltip(r.label)
			if r.class != "job" {
				var best appBatchSignal
				found := false
				rank := map[string]int{"rose": 5, "amber": 4, "sky": 3, "emerald": 2}
				for _, m := range r.members {
					if s, ok := appBatchSignalOf(m.row); ok && rank[s.tone] > rank[best.tone] {
						best, found = s, true
					}
				}
				if found {
					appChip(c, p, best.label, appChipTone(p, best.tone)).Tooltip(best.detail)
				}
			}
			tone := appChipTone(p, cond(r.confidence == "high", "emerald", "neutral"))
			source := ""
			if id := r.members[0].row.Identity; id != nil {
				source = id.Source
			}
			ui.Row(c).Gap(3).Padding(1, 6).Radius(4).Background(tone.Alpha(0.12)).AlignItems(ui.Center).Shrink(0).Tooltip(appIdentityTip(source, r.members)).Children(func() {
				ui.Icon(c, lucide.Layers()).FontSize(11).TextColor(tone)
				ui.Text(c, fmt.Sprintf("%d envs", len(r.cells))).FontSize(10).FontWeight(500).TextColor(tone).SingleLine()
			})
		})
	case 1:
		ui.Text(c, plural(len(r.members), "instance", "instances")).FontSize(12).TextColor(p.Text3)
	case 2:
		ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			for _, cell := range r.cells[:min(4, len(r.cells))] {
				tip := cell.env + cond(cell.version != "", " · "+cell.version, "") + cond(cell.count > 1, fmt.Sprintf(" · %d instances — expand to choose", cell.count), " — open")
				b := ui.ButtonBase(c.Key("cell-"+cell.env)).Label(cell.env).Row().Gap(4).Padding(1, 6).Radius(4).AlignItems(ui.Center).
					Background(cond(false, p.Hover, p.Text2.Alpha(0.12))).Cursor(ui.CursorPointer).Tooltip(tip)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(appHealthColor(p, cell.health))
					ui.Text(c, cell.env).FontSize(10).FontWeight(500).TextColor(p.Text2).SingleLine()
				})
				if b.Clicked() {
					if cell.count > 1 {
						v.expanded[r.key] = !v.expanded[r.key]
					} else {
						a.openApplication(cell.firstKey)
					}
				}
			}
			if more := len(r.cells) - 4; more > 0 {
				b := ui.ButtonBase(c.Key("cells-more")).Label(fmt.Sprintf("+%d", more)).Padding(1, 6).Radius(4).Background(p.Text3.Alpha(0.12)).
					Cursor(ui.CursorPointer).Tooltip(fmt.Sprintf("%d more environments — expand to see all instances", more))
				b.Children(func() { ui.Text(c, fmt.Sprintf("+%d", more)).FontSize(10).FontWeight(500).TextColor(p.Text3) })
				if b.Clicked() {
					v.expanded[r.key] = !v.expanded[r.key]
				}
			}
		})
	case 3:
		appClassBadge(c, p, r.class, r.composition)
	case 4:
		appRuntimeCell(c, p, rowsOf(), r.class, r.ready, r.desired)
	case 5:
		if r.lag == "" {
			ui.Text(c, "—").TextColor(p.Text3)
			return
		}
		var parts []string
		for _, cell := range r.cells {
			if cell.version != "" {
				parts = append(parts, cell.env+"="+cell.version)
			}
		}
		appChip(c, p, r.lag, p.Warning).Tooltip("Promotion lag: " + r.lag + " (" + strings.Join(parts, ", ") + ")")
	case 6:
		ui.Text(c, kindsText(r.kinds, " · ")).FontSize(12).TextColor(p.Text2).SingleLine()
	}
}

func (a *App) appInstanceCell(c *ui.Context, p *palette, r appFoldRow, col int) {
	e := r.entry
	switch col {
	case 0:
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).PaddingLeft(cond[float32](r.child, 28, 0)).Children(func() {
			appStripe(c, p, e.health, appRuntimeLabel([]*appRow{e.row}, e.class, e.health))
			ui.Text(c, e.row.Name).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0).Tooltip(e.row.Name)
			if e.class != "job" {
				if s, ok := appBatchSignalOf(e.row); ok {
					appChip(c, p, s.label, appChipTone(p, s.tone)).Tooltip(s.detail)
				}
			}
			appProvenanceBadge(c, p, e.row)
			appCategoryChip(c, p, e.row)
		})
	case 1:
		switch {
		case e.namespace != "":
			ui.Text(c, e.namespace).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().Tooltip(e.namespace)
		case len(e.namespaces) > 1:
			ui.Text(c, fmt.Sprintf("%d namespaces", len(e.namespaces))).FontSize(12).TextColor(p.Text2).Tooltip(strings.Join(e.namespaces, ", "))
		default:
			ui.Text(c, "—").TextColor(p.Text3)
		}
	case 2:
		switch {
		case e.env == "":
			ui.Text(c, "—").TextColor(p.Text3).Tooltip(appEnvHintUnlabeled)
		case e.envInferred:
			appChip(c, p, "~"+e.env, p.Text3).Italic().Tooltip(fmt.Sprintf("Inferred from namespace %q — confirm with an environment label.", orDefault(e.namespace, e.env)))
		default:
			appChip(c, p, e.env, p.Text2)
		}
	case 3:
		appClassBadge(c, p, e.class, e.composition)
	case 4:
		appRuntimeCell(c, p, []*appRow{e.row}, e.class, e.ready, e.desired)
	case 5:
		appVersionCell(c, p, e.row, false)
	case 6:
		ui.Text(c, orDefault(kindsText(e.kinds, " · "), "—")).FontSize(12).TextColor(cond(len(e.kinds) == 0, p.Text3, p.Text2)).SingleLine()
	case 7:
		ui.Icon(c, lucide.ChevronRight()).FontSize(16).TextColor(p.Text3)
	}
}

func appChip(c *ui.Context, p *palette, label string, color ui.Color) ui.Element {
	return ui.Text(c, label).FontSize(10).FontWeight(500).TextColor(color).Padding(1, 6).Radius(4).
		Background(color.Alpha(0.12)).Shrink(0).SingleLine()
}

// appProvenanceBadge is ProvenanceBadge: which tool grouped the app, toned
// by how sure the grouping is.
func appProvenanceBadge(c *ui.Context, p *palette, r *appRow) {
	if r.Tier <= 0 {
		appChip(c, p, "ungrouped", p.Text3).Tooltip("No GitOps, Helm, or app-label grouping signal — shown as the raw workload.")
		return
	}
	conf := orDefault(r.Confidence, "low")
	tone := cond(conf == "high", "emerald", cond(conf == "medium", "neutral", "amber"))
	appChip(c, p, appSourceLabels[appSourceOf(r.Tier)], appChipTone(p, tone)).Tooltip(appProvenanceTip(r.Tier, r.Key, conf))
}

// appCategoryChip is CategoryChip: nothing for a plain app.
func appCategoryChip(c *ui.Context, p *palette, r *appRow) {
	if r.Category != "addon" && r.Category != "mixed" {
		return
	}
	appChip(c, p, cond(r.Category == "addon", "add-on", "mixed"), cond(r.Category == "mixed", p.Warning, p.Text3)).Tooltip(appCategoryTip(r.Category, r.AddonReason))
}

func appClassBadge(c *ui.Context, p *palette, class string, comp []kindCount) {
	tone := map[string]string{"service": "blue", "worker": "violet", "job": "amber", "mixed": "neutral", "unknown": "muted"}[class]
	appChip(c, p, appClassLabels[class], appChipTone(p, tone)).Tooltip(appClassTip(class, comp))
}

// appVersionCell is VersionInfo: fact is the detail strip's variant.
func appVersionCell(c *ui.Context, p *palette, r *appRow, fact bool) {
	var versions []string
	for _, v := range r.Versions {
		if v != "" && !slices.Contains(versions, v) {
			versions = append(versions, v)
		}
	}
	most := cond(fact, 32, 24)
	text := func(s string) ui.Element {
		return ui.Text(c, s).Font(fontMono).FontSize(12).TextColor(cond(fact, p.Text, p.Text2)).SingleLine()
	}
	switch {
	case r.AppVersion != "":
		el := text(appMidTruncate(r.AppVersion, most))
		if tip := appVersionTip(r.Workloads); tip != "" {
			el.Tooltip(tip)
		}
	case len(versions) == 0:
		if !fact {
			ui.Text(c, "—").TextColor(p.Text3)
		}
	case len(versions) == 1:
		el := text(appMidTruncate(versions[0], most))
		if len([]rune(versions[0])) > most {
			el.Tooltip(versions[0])
		}
	default:
		var el ui.Element
		if fact {
			el = text(appVersionList(versions))
		} else {
			el = appChip(c, p, fmt.Sprintf("%d versions", len(versions)), cond(r.VersionSkew, p.Warning, p.Text2))
		}
		if tip := appVersionTip(r.Workloads); tip != "" {
			el.Tooltip(tip)
		}
	}
}

// appRuntimeCell is ApplicationRuntimeCell.
func appRuntimeCell(c *ui.Context, p *palette, rows []*appRow, class string, ready, desired int) {
	if class != "job" {
		s, ok := appRolloutSummary(rows...)
		if !ok {
			readyBar(c, p, ready, desired, 48)
			return
		}
		ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
			readyBar(c, p, ready, desired, 48)
			statusDotLabel(c, p, s.label, s.health).Tooltip(appRolloutTip(s))
		})
		return
	}
	if len(rows) == 0 {
		ui.Text(c, "Idle").FontSize(12).TextColor(p.Text3)
		return
	}
	var tips []string
	worst := batchRuntime(rows[0])
	same := true
	for i, r := range rows {
		rt := batchRuntime(r)
		tips = append(tips, r.Name+": "+rt.label+" — "+rt.detail)
		if i > 0 && appHealthRank[rt.health] > appHealthRank[worst.health] {
			worst = rt
		}
	}
	for _, r := range rows {
		same = same && batchRuntime(r).label == worst.label
	}
	statusDotLabel(c, p, cond(same, worst.label, fmt.Sprintf("%d states", len(rows))), worst.health).Tooltip(strings.Join(tips, "\n"))
}

func statusDotLabel(c *ui.Context, p *palette, label, health string) ui.Element {
	return ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(appHealthColor(p, health))
		ui.Text(c, label).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0)
	})
}

// readyBar is the web UI's ReadyBar: ready over desired, amber when partial
// and red only when nothing is ready.
func readyBar(c *ui.Context, p *palette, ready, desired int, width float32) {
	if desired <= 0 {
		ui.Text(c, "—").Font(fontMono).FontSize(12).TextColor(p.Text3)
		return
	}
	shown := min(ready, desired)
	ok := ready >= desired
	tone := cond(ok, p.Success, cond(ready == 0, p.Error, p.Warning))
	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Box(c).Size(width, 6).Radius(3).Background(p.Hover).Children(func() {
			ui.Box(c).Size(width*float32(shown)/float32(desired), 6).Radius(3).Background(tone)
		})
		ui.Text(c, fmt.Sprintf("%d/%d", shown, desired)).Font(fontMono).FontSize(12).TextColor(cond(ok, p.Text2, tone))
	})
}
