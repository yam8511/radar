package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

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
		ui.Row(c).Grow(1).Basis(0).MinHeight(0).MarginTop(12).AlignItems(ui.Stretch).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			a.appsFilterRail(c, all, systemCount)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Row(c).Shrink(0).Padding(10, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
					ui.Box(c.Key("apps-search")).Width(450).Children(func() {
						field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Search..."})
					})
				})
				switch {
				case v.err != nil && !v.loaded:
					ui.Box(c).Padding(16).Children(func() {
						feedback.Alert(c, "Could not read applications", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
					})
				case !v.loaded:
					ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
				case len(shown) == 0:
					total := len(v.data.Applications)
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
					a.appsTable(c, tk, shown)
				}
			})
		})
	})
}

func (a *App) appsHeaderRight(c *ui.Context, all []appEntry) {
	v := a.apps
	p := a.pal()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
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
		summaryTile(c.Key("tile-all"), p, fmt.Sprint(len(all)), cond(len(all) == 1, "application", "applications"), p.Text, false)
		counts := map[string]int{}
		for _, e := range all {
			counts[e.health]++
		}
		for _, h := range appHealthOrder {
			if counts[h] == 0 {
				continue
			}
			sel := v.filters["health"][h]
			if summaryTile(c.Key("tile-"+h), p, fmt.Sprint(counts[h]), appHealthLabels[h], appHealthColor(p, h), sel) {
				a.toggleAppFilter("health", h)
			}
		}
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
				ui.Box(c.Key("dist-" + h)).Height(4).Grow(float32(n)).Basis(0).Radius(2).Background(appHealthColor(p, h))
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
	value, label string
	count        int
	tone         ui.Color
}

// appsFilterRail is the web UI's FilterRailPanel with the Status, Class, Type,
// Environment and Source facets.
func (a *App) appsFilterRail(c *ui.Context, all []appEntry, systemCount int) {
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
	opts := func(facet string, order []string, labels map[string]string, tone func(string) ui.Color) []facetOption {
		var out []facetOption
		for _, val := range order {
			if n := counts[facet][val]; n > 0 || v.filters[facet][val] {
				o := facetOption{value: val, label: orDefault(labels[val], val), count: n, tone: p.Text3}
				if tone != nil {
					o.tone = tone(val)
				}
				out = append(out, o)
			}
		}
		return out
	}
	var envs []string
	for env := range counts["env"] {
		envs = append(envs, env)
	}
	slices.SortFunc(envs, func(x, y string) int {
		rx, ry := envOrder(x), envOrder(y)
		if rx != ry {
			return rx - ry
		}
		return strings.Compare(x, y)
	})
	active := 0
	for _, sel := range v.filters {
		active += len(sel)
	}
	if v.showSystem {
		active++
	}
	ui.Column(c.Key("apps-filters")).Width(208).Shrink(0).Background(p.Surface).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Padding(10, 12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Filters").FontSize(14).FontWeight(500).TextColor(p.Text).Grow(1)
			if active > 0 {
				b := ui.ButtonBase(c.Key("clear-filters")).Label("Clear").Cursor(ui.CursorPointer)
				b.Children(func() { ui.Text(c, "Clear").FontSize(11).FontWeight(500).TextColor(p.AccentText) })
				if b.Clicked() {
					clear(v.filters)
					v.showSystem = false
				}
			}
		})
		ui.Scroll(c.Key("apps-filter-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Children(func() {
				a.facet(c.Key("f-health"), lucide.HeartPulse(), "Status", "health", opts("health", appHealthOrder, appHealthLabels, func(h string) ui.Color { return appHealthColor(p, h) }))
				a.facet(c.Key("f-class"), lucide.Layers(), "Class", "class", opts("class", appClassOrder, appClassLabels, nil))
				a.facet(c.Key("f-type"), lucide.Shapes(), "Type", "type", opts("type", appCategoryOrder, appCategoryLabel, nil))
				a.facet(c.Key("f-env"), lucide.Globe(), "Environment", "env", opts("env", envs, nil, nil))
				a.facet(c.Key("f-source"), lucide.Tag(), "Source", "source", opts("source", appSourceOrder, appSourceLabels, nil))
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

func envOrder(env string) int {
	switch env {
	case "dev":
		return 0
	case "staging":
		return 1
	case "prod":
		return 2
	case "unlabeled":
		return 9
	}
	return 3
}

func (a *App) facet(c *ui.Context, icon *ui.SVG, title, facet string, opts []facetOption) {
	if len(opts) == 0 {
		return
	}
	p := a.pal()
	sel := a.apps.filters[facet]
	ui.Column(c).PaddingBottom(6).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Gap(6).Padding(10, 12, 6, 12).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(12).TextColor(p.Text3)
			ui.Text(c, strings.ToUpper(title)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text2)
		})
		for _, o := range opts {
			on := sel[o.value]
			b := ui.ButtonBase(c.Key("opt-"+o.value)).Label(o.label).Row().Gap(8).Padding(5, 12, 5, 20).AlignItems(ui.Center).Cursor(ui.CursorPointer)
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

func (a *App) appsTable(c *ui.Context, tk *theme.Tokens, rows []appEntry) {
	v := a.apps
	p := a.pal()
	cols := []ui.TableColumn{
		{Title: "Application", ID: "name", MinWidth: 220, Sortable: true},
		{Title: "Namespace", Width: 150},
		{Title: "Env", Width: 90},
		{Title: "Class", Width: 90},
		{Title: "Runtime", ID: "ready", Width: 150, Sortable: true},
		{Title: "Version", ID: "version", Width: 150, Sortable: true},
		{Title: "Workloads", MinWidth: 200},
		{Title: "", ID: "open", Width: 32, Fixed: true},
	}
	v.table.Key = func(i int) any { return rows[i].row.Key }
	before := v.selected
	ui.Table(c, webTable(c, &v.table), webCols(cols), len(rows), func(row, col int) {
		e := rows[row]
		switch col {
		case 0:
			ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Box(c).Size(4, 28).Radius(2).Shrink(0).Background(appHealthColor(p, e.health))
				ui.Text(c, e.row.Name).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0)
				appChip(c, p, appSourceLabels[e.source], p.AccentText)
				if e.category != "app" {
					appChip(c, p, appCategoryLabel[e.category], p.Text2)
				}
			})
		case 1:
			switch {
			case e.namespace != "":
				ui.Text(c, e.namespace).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine()
			case len(e.namespaces) > 1:
				ui.Text(c, fmt.Sprintf("%d namespaces", len(e.namespaces))).FontSize(12).TextColor(p.Text2).Tooltip(strings.Join(e.namespaces, ", "))
			default:
				ui.Text(c, "—").TextColor(p.Text3)
			}
		case 2:
			if e.env == "" {
				ui.Text(c, "—").TextColor(p.Text3)
			} else if e.envInferred {
				appChip(c, p, "~"+e.env, p.Text3)
			} else {
				appChip(c, p, e.env, p.Text2)
			}
		case 3:
			appChip(c, p, appClassLabels[e.class], appClassColor(p, e.class))
		case 4:
			appRuntimeCell(c, p, e)
		case 5:
			switch len(e.versions) {
			case 0:
				ui.Text(c, "—").TextColor(p.Text3)
			case 1:
				ui.Text(c, e.versions[0]).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine()
			default:
				appChip(c, p, fmt.Sprintf("%d versions", len(e.versions)), cond(e.row.VersionSkew, p.Warning, p.Text2)).Tooltip(strings.Join(e.versions, ", "))
			}
		case 6:
			ui.Text(c, orDefault(kindsText(e.kinds, " · "), "—")).FontSize(12).TextColor(p.Text2).SingleLine()
		case 7:
			ui.Icon(c, lucide.ChevronRight()).FontSize(16).TextColor(p.Text3)
		}
	}).Grow(1).Basis(0).MinHeight(0).Label("Applications")
	if v.selected != before && v.selected >= 0 && v.selected < len(rows) {
		a.openApplication(rows[v.selected].row.Key)
		v.selected = -1
	}
}

func appChip(c *ui.Context, p *palette, label string, color ui.Color) ui.Element {
	return ui.Text(c, label).FontSize(10).FontWeight(500).TextColor(color).Padding(1, 6).Radius(4).
		Background(color.Alpha(0.12)).Shrink(0).SingleLine()
}

func appClassColor(p *palette, class string) ui.Color {
	switch class {
	case "service":
		return p.Info
	case "worker":
		return ui.RGB(0xA7, 0x8B, 0xFA)
	case "job":
		return p.Warning
	}
	return p.Text2
}

func appRuntimeCell(c *ui.Context, p *palette, e appEntry) {
	if e.class == "job" {
		rt := batchRuntime(e.row)
		statusDotLabel(c, p, rt.label, rt.health).Tooltip(rt.detail)
		return
	}
	if label, detail, _, ok := rolloutSummary(e.row); ok {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			readyBar(c, p, e.ready, e.desired, 48)
			statusDotLabel(c, p, label, e.runtimeHealth).Tooltip(detail)
		})
		return
	}
	readyBar(c, p, e.ready, e.desired, 48)
}

func statusDotLabel(c *ui.Context, p *palette, label, health string) ui.Element {
	return ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(appHealthColor(p, health))
		ui.Text(c, label).FontSize(12).TextColor(p.Text2).SingleLine()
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
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(width, 6).Radius(3).Background(p.Hover).Children(func() {
			ui.Box(c).Size(width*float32(shown)/float32(desired), 6).Radius(3).Background(tone)
		})
		ui.Text(c, fmt.Sprintf("%d/%d", shown, desired)).Font(fontMono).FontSize(12).TextColor(cond(ok, p.Text2, tone))
	})
}

var appDetailTabs = []string{"overview", "timeline", "cost"}

// applicationDetail is the web UI's ApplicationDetail: the header with its
// facts, then the Overview or the application's history.
func (a *App) applicationDetail(c *ui.Context, tk *theme.Tokens, r *appRow) {
	v := a.apps
	p := a.pal()
	e := newAppEntry(r)
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Shrink(0).Padding(12, 24).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			back := ui.ButtonBase(c.Key("apps-back")).Label("Applications").Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			back.Children(func() {
				ui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(cond(back.Hovered(), p.Text, p.Text2))
				ui.Text(c, "Applications").FontSize(12).TextColor(cond(back.Hovered(), p.Text, p.Text2))
			})
			if back.Clicked() {
				v.open = ""
			}
			ui.Box(c).Size(1, 20).Background(p.Border)
			ui.Box(c).Size(32, 32).Radius(8).Center().Border(1, p.Success.Alpha(0.35)).Background(p.Success.Alpha(0.1)).Children(func() {
				ui.Icon(c, lucide.Boxes()).FontSize(16).TextColor(p.Success)
			})
			ui.Text(c, r.Name).FontSize(22).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0)
			ui.Text(c, "/").FontSize(18).TextColor(p.Text3)
			ui.Row(c).Gap(6).Padding(4, 10).Radius(6).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Boxes()).FontSize(14).TextColor(p.Text)
				ui.Text(c, "Application").FontSize(14).FontWeight(500).TextColor(p.Text)
			})
			ui.Box(c).Grow(1)
			ui.Row(c).Gap(6).Padding(4, 10).Radius(6).AlignItems(ui.Center).Border(1, appHealthColor(p, e.health).Alpha(0.4)).
				Background(appHealthColor(p, e.health).Alpha(0.1)).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(appHealthColor(p, e.health))
				ui.Text(c, appHealthLabels[e.health]).FontSize(14).FontWeight(500).TextColor(appHealthColor(p, e.health))
			})
		})
		ui.Row(c).Shrink(0).Padding(8, 24).Gap(16).AlignItems(ui.Center).Wrap().BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).Gap(6).Children(func() {
				appChip(c, p, appSourceLabels[e.source], p.AccentText)
				appChip(c, p, appClassLabels[e.class], appClassColor(p, e.class))
			})
			contextFact := func(label string, body func()) {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, strings.ToUpper(label)).FontSize(10).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3)
					body()
				})
			}
			if e.env != "" {
				contextFact("Environment", func() { ui.Text(c, e.env).Font(fontMono).FontSize(12).TextColor(p.Text) })
			}
			if e.namespace != "" {
				contextFact("Namespace", func() { ui.Text(c, e.namespace).Font(fontMono).FontSize(12).TextColor(p.Text) })
			} else if len(e.namespaces) > 1 {
				contextFact("Namespaces", func() { ui.Text(c, fmt.Sprint(len(e.namespaces))).Font(fontMono).FontSize(12).TextColor(p.Text) })
			}
			if e.class == "job" {
				contextFact("Runtime", func() { ui.Text(c, batchRuntime(r).label).FontSize(12).TextColor(p.Text) })
			} else {
				contextFact("Ready", func() { readyBar(c, p, e.ready, e.desired, 64) })
			}
			if len(e.versions) > 0 || r.AppVersion != "" {
				contextFact("Version", func() { ui.Text(c, appVersionLabel(r, e.versions)).Font(fontMono).FontSize(12).TextColor(p.Text) })
			}
		})
		tabs := []webTab{{label: "Overview"}, {label: "Timeline"}}
		// Cost is offered only when a workload of the app is cost-attributed, as the web UI does.
		if len(appCostRefs(r)) > 0 {
			tabs = append(tabs, webTab{label: "Cost"})
		}
		tab := max(slices.Index(appDetailTabs, v.tab), 0)
		if tab >= len(tabs) {
			tab = 0
		}
		ui.Box(c).Shrink(0).PaddingX(24).Children(func() {
			if a.webTabs(c, tabs, &tab) {
				v.tab = appDetailTabs[tab]
				switch v.tab {
				case "timeline":
					a.loadAppHistory()
				case "cost":
					a.loadAppCost(r)
				}
			}
		})
		ui.Scroll(c.Key("app-detail-scroll")).TrackScroll(&v.detail).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Box(c).Padding(16, 24).Children(func() {
				switch tab {
				case 1:
					a.appTimeline(c, tk, r)
				case 2:
					a.appCostTab(c, tk, r)
				default:
					a.appOverview(c, tk, r, e)
				}
			})
		})
	})
}

func appVersionLabel(r *appRow, versions []string) string {
	switch {
	case r.AppVersion != "":
		return r.AppVersion
	case len(versions) == 1:
		return versions[0]
	case len(versions) == 0:
		return "Unknown"
	}
	return fmt.Sprintf("%d versions", len(versions))
}

func (a *App) appOverview(c *ui.Context, tk *theme.Tokens, r *appRow, e appEntry) {
	p := a.pal()
	v := a.apps
	rel := r.Relationships
	if rel == nil {
		rel = &appRelationships{}
	}
	ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(16).Children(func() {
			if h := v.history; h != nil && v.historyFor == r.Key && h.Summary != nil && h.Summary.State == "incident" {
				appPanel(c, p, "", func() {
					ui.Row(c).Gap(12).Children(func() {
						ui.Box(c).Size(32, 32).Radius(6).Center().Background(p.Warning.Alpha(0.15)).Children(func() {
							ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
						})
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, h.Summary.Title).FontSize(14).FontWeight(600).TextColor(p.Text)
								appChip(c, p, "Latest incident", p.Warning)
							})
							if h.Summary.Detail != "" {
								ui.Text(c, h.Summary.Detail).FontSize(14).TextColor(p.Text2).Wrap()
							}
						})
						vt := ui.ButtonBase(c.Key("view-timeline")).Label("View timeline").Cursor(ui.CursorPointer)
						vt.Children(func() { ui.Text(c, "View timeline").FontSize(14).FontWeight(500).TextColor(p.AccentText) })
						if vt.Clicked() {
							v.tab = "timeline"
						}
					})
				})
			}
			ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
				pureBatch := e.class == "job"
				fact := func(label, value, detail string) {
					appPanel(c.Key("fact-"+label), p, "", func() {
						ui.Text(c, strings.ToUpper(label)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
						ui.Text(c, value).FontSize(14).FontWeight(600).TextColor(p.Text)
						if detail != "" {
							ui.Text(c, detail).FontSize(12).TextColor(p.Text2).Wrap()
						}
					}).Grow(1).Basis(0)
				}
				composition := kindsText(e.kinds, " / ")
				if pureBatch {
					rt := batchRuntime(r)
					active, retained, ok, failed := 0, 0, 0, 0
					for _, w := range r.Workloads {
						if w.Batch != nil {
							active += w.Batch.ActiveRuns
							retained += w.Batch.RetainedRuns
							ok += w.Batch.SucceededRuns
							failed += w.Batch.FailedRuns
						}
					}
					fact("Runtime", rt.label, rt.detail)
					fact("Batch resources", fmt.Sprint(len(r.Workloads)), orDefault(composition, "No workloads"))
					fact("Active runs", cond(active > 0, fmt.Sprintf("%d running", active), "None"), "")
					fact("Retained runs", cond(retained > 0, fmt.Sprintf("%d succeeded / %d failed", ok, failed), "0 retained"), "Kubernetes-retained history")
					return
				}
				value := appHealthLabels[e.runtimeHealth]
				detail := cond(e.desired > 0, fmt.Sprintf("%d/%d ready", e.ready, e.desired), "No desired replicas")
				if label, _, n, ok := rolloutSummary(r); ok {
					value = cond(e.runtimeHealth == "healthy" || e.runtimeHealth == "neutral", label, appHealthLabels[e.runtimeHealth]+" · "+label)
					detail = fmt.Sprintf("%s affected · %d/%d ready", plural(n, "workload", "workloads"), e.ready, e.desired)
				}
				fact("Runtime", value, detail)
				if s := r.SourceStatus; s != nil && (s.Sync != "" || s.Health != "") {
					fact("Delivery", strings.Trim(s.Sync+" · "+s.Health, " ·"), "")
				}
				classes := map[string]int{}
				for _, w := range r.Workloads {
					classes[appClassOf(w.WorkloadClass)]++
				}
				var parts []string
				for _, cl := range appClassOrder {
					if classes[cl] > 0 {
						parts = append(parts, fmt.Sprintf("%d %s", classes[cl], cl))
					}
				}
				fact("Workloads", fmt.Sprint(len(r.Workloads)), orDefault(strings.Join(parts, " / "), "No workloads"))
				fact("Version", appVersionLabel(r, e.versions), "")
			})
			if len(rel.ServiceRefs)+len(rel.IngressRefs)+len(rel.RouteRefs) > 0 {
				a.appEntrypoints(c, p, rel)
			}
			appPanel(c, p, "Workloads", func() { a.appWorkloads(c, p, r) })
			if len(r.Events) > 0 {
				appPanel(c, p, "Recent warnings", func() {
					for i, ev := range r.Events {
						ui.Row(c.Key(fmt.Sprint("ev", i))).Gap(8).AlignItems(ui.Baseline).Children(func() {
							ui.Text(c, ev.Reason).FontSize(12).FontWeight(600).TextColor(p.Warning).Shrink(0)
							ui.Text(c, ev.Object).Font(fontMono).FontSize(12).TextColor(p.Text2).Shrink(0)
							ui.Text(c, ev.Message).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0)
							if ev.Count > 1 {
								ui.Text(c, fmt.Sprintf("×%d", ev.Count)).FontSize(12).TextColor(p.Text3)
							}
						})
					}
				})
			}
		})
		ui.Column(c).Width(380).Shrink(0).Gap(16).Children(func() {
			a.appProvenance(c, p, r)
			a.appDependencies(c, p, rel)
		})
	})
}

// appPanel is the web UI's ApplicationPanel.
func appPanel(c *ui.Context, p *palette, title string, body func()) ui.Element {
	return ui.Column(c).Padding(14, 16).Gap(8).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		if title != "" {
			ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).PaddingBottom(4)
		}
		body()
	})
}

func (a *App) appEntrypoints(c *ui.Context, p *palette, rel *appRelationships) {
	external := len(rel.IngressRefs)+len(rel.RouteRefs) > 0
	appPanel(c, p, "Entrypoints", func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, cond(external, "External entrypoints configured", "Internal services configured")).FontSize(14).FontWeight(600).TextColor(p.Text)
			appChip(c, p, cond(external, "External", "Internal"), cond(external, p.Info, p.Text3))
		})
		ui.Text(c, cond(external, "Traffic can enter this application through ingress or route resources.",
			"Services target this application, but no ingress or route was detected.")).FontSize(14).TextColor(p.Text2).Wrap()
		ui.Row(c).Gap(12).PaddingY(4).Children(func() {
			for _, f := range []struct {
				label string
				n     int
			}{{"Services", len(rel.ServiceRefs)}, {"Ingresses", len(rel.IngressRefs)}, {"Routes", len(rel.RouteRefs)}} {
				ui.Column(c.Key("ep-" + f.label)).Gap(4).Grow(1).Basis(0).Children(func() {
					ui.Text(c, strings.ToUpper(f.label)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
					ui.Text(c, fmt.Sprint(f.n)).FontSize(14).FontWeight(600).TextColor(p.Text)
				})
			}
		})
		ui.Column(c).Gap(10).PaddingTop(10).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			a.appRefGroup(c.Key("svc"), p, fmt.Sprintf("Services (%d)", len(rel.ServiceRefs)), rel.ServiceRefs, p.Info)
			a.appRefGroup(c.Key("ing"), p, "Ingresses", rel.IngressRefs, p.Info)
			a.appRefGroup(c.Key("route"), p, "Routes", rel.RouteRefs, ui.RGB(0xC0, 0x84, 0xFC))
		})
	})
}

var appRefPrefix = map[string]string{"Service": "svc/", "Ingress": "ing/", "HTTPRoute": "hr/", "GRPCRoute": "gr/", "ConfigMap": "cm/", "Secret": "secret/",
	"HorizontalPodAutoscaler": "hpa/", "PodDisruptionBudget": "pdb/", "NetworkPolicy": "netpol/"}

func (a *App) appRefGroup(c *ui.Context, p *palette, label string, refs []appResourceRef, tone ui.Color) {
	if len(refs) == 0 {
		return
	}
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(p.Text2)
		ui.Row(c).Gap(6).Wrap().Children(func() {
			for i, r := range refs {
				a.appRefChip(c.Key(fmt.Sprint("ref", i)), p, r, tone)
			}
		})
	})
}

func (a *App) appRefChip(c *ui.Context, p *palette, r appResourceRef, tone ui.Color) {
	prefix := appRefPrefix[r.Kind]
	if prefix == "" {
		prefix = strings.ToLower(r.Kind) + "/"
	}
	b := ui.ButtonBase(c).Label(prefix+r.Name).Row().Padding(3, 8).Radius(4).Border(1, tone.Alpha(0.3)).
		Background(tone.Alpha(cond[float32](false, 0, 0.1))).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(tone.Alpha(0.2))
	}
	b.Children(func() {
		ui.Text(c, prefix).FontSize(12).TextColor(tone.Alpha(0.7))
		ui.Text(c, r.Name).FontSize(12).FontWeight(500).TextColor(tone)
	})
	if b.Clicked() {
		a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	}
}

func (a *App) appDependencies(c *ui.Context, p *palette, rel *appRelationships) {
	groups := []struct {
		label, detail string
		refs          []appResourceRef
		total         int
		tone          ui.Color
	}{
		{"Configuration", "ConfigMaps and Secrets referenced by app workloads.", rel.ConfigRefs, rel.Configs, p.Warning},
		{"Autoscaling", "Autoscalers controlling app workloads.", rel.ScalerRefs, rel.Scalers, p.Info},
		{"Storage", "PersistentVolumeClaims mounted by app workloads.", rel.StorageRefs, rel.Storage, ui.RGB(0x22, 0xD3, 0xEE)},
		{"Availability policy", "PodDisruptionBudgets protecting app workloads.", rel.PDBRefs, rel.PDBs, p.Success},
		{"Network policy", "Network policies selecting app workloads.", rel.NetworkPolicyRefs, rel.NetworkPolicies, p.Text2},
	}
	if !slices.ContainsFunc(groups, func(g struct {
		label, detail string
		refs          []appResourceRef
		total         int
		tone          ui.Color
	}) bool {
		return len(g.refs) > 0
	}) {
		return
	}
	appPanel(c, p, "Dependencies", func() {
		shown := 0
		for _, g := range groups {
			if len(g.refs) == 0 {
				continue
			}
			ui.Column(c.Key("dep-"+g.label)).Gap(6).PaddingTop(cond[float32](shown > 0, 10, 0)).BorderWidth(cond[float32](shown > 0, 1, 0), 0, 0, 0).BorderColor(p.Border).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, g.label).FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1)
					appChip(c, p, plural(max(g.total, len(g.refs)), "resource", "resources"), p.Text2)
				})
				ui.Text(c, g.detail).FontSize(12).TextColor(p.Text2).Wrap()
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for i, r := range g.refs {
						a.appRefChip(c.Key(fmt.Sprint("ref", i)), p, r, g.tone)
					}
				})
			})
			shown++
		}
	})
}

func (a *App) appProvenance(c *ui.Context, p *palette, r *appRow) {
	switch {
	case r.SourceRef != nil:
		s := r.SourceRef
		appPanel(c, p, "Deployment source", func() {
			ui.Text(c, strings.ToUpper(sourceObjectLabel(s))).FontSize(11).FontWeight(600).TextColor(p.Text3)
			ui.Text(c, s.Namespace+"/"+s.Name).Font(fontMono).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
			if st := r.SourceStatus; st != nil {
				ui.Text(c, strings.Trim(st.Sync+" · "+st.Health, " ·")).FontSize(12).TextColor(p.Text2)
			}
			if s.Type == "helm" {
				b := ui.ButtonBase(c.Key("open-source")).Label("Open Helm release").Row().Gap(6).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
				b.Children(func() {
					ui.Icon(c, lucide.ExternalLink()).FontSize(14).TextColor(p.AccentText)
					ui.Text(c, "Open Helm release").FontSize(14).FontWeight(500).TextColor(p.AccentText)
				})
				if b.Clicked() {
					a.openHelmByName(s.Namespace, s.Name)
				}
			}
		})
	case r.SourceConflict:
		appPanel(c, p, "Deployment source", func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
				ui.Text(c, "Multiple deployment sources detected").FontSize(14).FontWeight(600).TextColor(p.Text)
			})
			ui.Text(c, "Workloads in this application do not share one deployment manager.").FontSize(14).TextColor(p.Text2).Wrap()
		})
	default:
		appPanel(c, p, "Application identity", func() {
			id := r.Identity
			inferred := id != nil && id.Confidence == "medium"
			title := "Grouped from Kubernetes ownership"
			switch {
			case id != nil && id.Source != "" && inferred:
				title = "Inferred application boundary"
			case id != nil && id.Source != "":
				title = "Identified by " + appSourceLabel(id.Source)
			case id == nil && r.Tier > 0:
				title = "Grouped by " + appSourceLabels[appSourceOf(r.Tier)] + " metadata"
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if inferred {
					ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
				}
				ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Wrap()
			})
			if inferred && id.Source != "" {
				ui.Text(c, "Matched using "+appSourceLabel(id.Source)+".").FontSize(14).TextColor(p.Text2)
			}
			if id != nil && id.Evidence != "" {
				ui.Text(c, id.Evidence).Font(fontMono).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(id.Evidence)
			}
		})
	}
}

func sourceObjectLabel(s *appSourceRef) string {
	switch {
	case s.Type == "helm":
		return "Helm release"
	case s.Kind == "Application":
		return "Argo CD Application"
	case s.Kind == "HelmRelease":
		return "Flux HelmRelease"
	case s.Kind == "Kustomization":
		return "Flux Kustomization"
	}
	return s.Kind
}

func appSourceLabel(source string) string {
	switch source {
	case "explicit":
		return "the app.skyhook.io/app annotation"
	case "argo-path":
		return "its Argo CD source path"
	case "argo-appset":
		return "its ApplicationSet (env fan-out)"
	case "flux-source":
		return "its Flux source"
	case "addon":
		return "a shared add-on name + chart/image"
	case "label":
		return "the app.kubernetes.io/name label"
	case "name-stem":
		return "a shared workload name stem"
	case "namespace":
		return "its namespace name"
	}
	return source
}

func (a *App) appWorkloads(c *ui.Context, p *palette, r *appRow) {
	widths := []float32{0, 110, 80, 110, 170, 150}
	head := []string{"Workload", "Kind", "Class", "Status", "Runtime", "Version"}
	cell := func(i int, body func()) {
		el := ui.Row(c.Key(fmt.Sprint("c", i))).PaddingX(8).AlignItems(ui.Center).MinWidth(0)
		if widths[i] == 0 {
			el.Grow(1).Basis(0)
		} else {
			el.Width(widths[i]).Shrink(0)
		}
		el.Children(body)
	}
	ui.Row(c).PaddingY(6).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		for i, h := range head {
			cell(i, func() {
				ui.Text(c, strings.ToUpper(h)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
			})
		}
	})
	for i, w := range r.Workloads {
		st, health := workloadStatus(w)
		row := ui.Row(c.Key(fmt.Sprint("w", i))).PaddingY(10).AlignItems(ui.Center).BorderWidth(0, 0, cond[float32](i < len(r.Workloads)-1, 1, 0), 0).BorderColor(p.Border)
		row.Children(func() {
			cell(0, func() {
				ui.Column(c).Gap(2).MinWidth(0).AlignItems(ui.Start).Children(func() {
					b := ui.ButtonBase(c.Key("open")).Label(w.Name).Cursor(ui.CursorPointer)
					b.Children(func() {
						ui.Text(c, w.Name).FontSize(14).FontWeight(500).TextColor(cond(b.Hovered(), p.AccentText, p.Text)).SingleLine()
					})
					if b.Clicked() {
						a.openRef(w.Kind, w.Group, w.Namespace, w.Name)
					}
					if w.Reason != "" && !(w.Reason == "Completed" && w.Kind != "Job") {
						ui.Text(c, w.Reason).FontSize(12).TextColor(p.Text3).SingleLine()
					}
				})
			})
			cell(1, func() { ui.Text(c, w.Kind).FontSize(14).TextColor(p.Text2).SingleLine() })
			cell(2, func() { ui.Text(c, appClassOf(w.WorkloadClass)).FontSize(14).TextColor(p.Text2) })
			cell(3, func() { statusDotLabel(c, p, st, health) })
			cell(4, func() { ui.Text(c, workloadRuntimeDetail(w)).FontSize(12).TextColor(p.Text2).Wrap() })
			cell(5, func() {
				ui.Text(c, orDefault(w.Version, orDefault(w.AppVersion, "-"))).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().Tooltip(w.Image)
			})
		})
	}
}

func workloadStatus(w appWorkload) (string, string) {
	if w.Rollout != nil && (w.Rollout.Active || w.Rollout.Phase == "stalled") {
		lvl := "neutral"
		switch w.Rollout.Phase {
		case "stalled":
			lvl = "unhealthy"
		case "paused":
			lvl = "degraded"
		case "waiting":
			lvl = cond(w.Rollout.Manual, "degraded", "neutral")
		}
		if h := appHealthOf(w.Health); h != "healthy" && h != "neutral" {
			lvl = worstAppHealth(lvl, h)
		}
		return w.Rollout.Label, lvl
	}
	b := w.Batch
	switch {
	case b == nil:
		h := appHealthOf(w.Health)
		return appHealthLabels[h], h
	case b.ActiveRuns > 0 || b.LatestRunPhase == "Running":
		return "Running", "neutral"
	case b.LatestRunPhase == "Failed" || b.LatestRunPhase == "Error":
		return "Failed", "unhealthy"
	case b.LatestRunPhase == "Succeeded":
		return "Succeeded", "healthy"
	case b.Suspended:
		return "Suspended", "neutral"
	}
	return "Idle", "neutral"
}

func workloadRuntimeDetail(w appWorkload) string {
	if w.Rollout != nil && (w.Rollout.Active || w.Rollout.Phase == "stalled") {
		return orDefault(w.Rollout.Detail, fmt.Sprintf("%d/%d ready", w.Ready, w.Desired))
	}
	b := w.Batch
	if b == nil {
		return fmt.Sprintf("%d/%d ready", w.Ready, w.Desired)
	}
	if b.ActiveRuns > 0 {
		return plural(b.ActiveRuns, "active run", "active runs")
	}
	if b.LatestRunName != "" {
		s := b.LatestRunName
		if t := batchTime(b); !t.IsZero() {
			s += " · " + ago(t)
		}
		return s
	}
	if b.Schedule != "" {
		return "Schedule " + b.Schedule
	}
	return "No retained runs"
}

// appTimeline is the application's change narrative from
// /api/applications/history: the delivery anchors and the incidents.
func (a *App) appTimeline(c *ui.Context, tk *theme.Tokens, r *appRow) {
	v := a.apps
	p := a.pal()
	h := v.history
	ui.Column(c).Gap(16).Children(func() {
		ui.Row(c.Key("timeline-link")).Justify(ui.End).Children(func() {
			b := ui.ButtonBase(c.Key("open")).Label("Open full Timeline").Row().Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			b.Children(func() {
				t := ui.Text(c, "Open full Timeline").FontSize(12).FontWeight(500).TextColor(p.AccentText)
				if b.Hovered() {
					t.Underline()
				}
				ui.Icon(c, lucide.ExternalLink()).FontSize(14).TextColor(p.AccentText)
			})
			if b.Clicked() {
				a.openAppOnTimeline(r)
			}
		})
		if v.historyErr != nil {
			feedback.Alert(c, "Could not read this application's history", feedback.AlertProps{Type: feedback.Error, Description: v.historyErr.Error(), Selectable: true})
		}
		if h == nil || v.historyFor != r.Key {
			if v.historyErr == nil {
				ui.Box(c).Height(160).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			}
			return
		}
		if len(h.PartialSources) > 0 {
			feedback.Alert(c, "Delivery records could not be read in full", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Description: strings.Join(h.PartialSources, "\n")})
		}
		if s := h.Summary; s != nil && s.Title != "" {
			appPanel(c, p, "", func() {
				ui.Text(c, s.Title).FontSize(14).FontWeight(600).TextColor(p.Text)
				if s.Detail != "" {
					ui.Text(c, s.Detail).FontSize(14).TextColor(p.Text2).Wrap()
				}
				if t, err := time.Parse(time.RFC3339, s.Timestamp); err == nil {
					ui.Text(c, ago(t)).FontSize(12).TextColor(p.Text3)
				}
			})
		}
		if len(h.Anchors) == 0 && len(h.Incidents) == 0 {
			ui.Column(c).Padding(32).Gap(6).AlignItems(ui.Center).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
				ui.Text(c, "No recorded changes or incidents").FontSize(14).FontWeight(500).TextColor(p.Text)
				ui.Text(c, "Radar keeps what it observed since it started; nothing changed for this application in that time.").FontSize(12).TextColor(p.Text2)
			})
			return
		}
		if len(h.Anchors) > 0 {
			appPanel(c, p, "Deliveries", func() {
				for i, an := range h.Anchors {
					ui.Row(c.Key(fmt.Sprint("an", i))).Gap(12).PaddingY(6).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, cond(an.Type == "helm", lucide.Package(), lucide.GitBranch())).FontSize(16).TextColor(p.Text2)
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, an.Title).FontSize(14).FontWeight(500).TextColor(p.Text)
								if an.Status != "" {
									appChip(c, p, an.Status, cond(strings.Contains(strings.ToLower(an.Status), "fail"), p.Error, p.Text2))
								}
								if an.Revision != "" {
									ui.Text(c, an.Revision).Font(fontMono).FontSize(12).TextColor(p.Text3)
								}
							})
							if an.Message != "" {
								ui.Text(c, an.Message).FontSize(12).TextColor(p.Text2).Wrap()
							}
							if an.InitiatedBy != "" {
								ui.Text(c, "by "+an.InitiatedBy).FontSize(12).TextColor(p.Text3)
							}
						})
						if t, err := time.Parse(time.RFC3339, an.Timestamp); err == nil {
							ui.Text(c, ago(t)).FontSize(12).TextColor(p.Text3).Shrink(0).Tooltip(t.Local().Format("2006-01-02 15:04:05"))
						}
					})
				}
			})
		}
		if len(h.Incidents) > 0 {
			appPanel(c, p, "Incidents", func() {
				for i, in := range h.Incidents {
					tone := cond(in.Severity == "critical" || in.Severity == "error", p.Error, p.Warning)
					ui.Row(c.Key(fmt.Sprint("in", i))).Gap(12).PaddingY(6).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(tone)
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, in.Title).FontSize(14).FontWeight(500).TextColor(p.Text)
								ui.Text(c, in.Object).Font(fontMono).FontSize(12).TextColor(p.Text2)
								if in.Count > 1 {
									ui.Text(c, fmt.Sprintf("×%d", in.Count)).FontSize(12).TextColor(p.Text3)
								}
							})
							if in.Message != "" {
								ui.Text(c, in.Message).FontSize(12).TextColor(p.Text2).Wrap()
							}
						})
						if t, err := time.Parse(time.RFC3339, in.LastSeen); err == nil {
							ui.Text(c, ago(t)).FontSize(12).TextColor(p.Text3).Shrink(0)
						}
					})
				}
			})
		}
	})
}
