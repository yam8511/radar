package nativeui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

func (a *App) subOverviewScreen(c *ui.Context, tk *theme.Tokens, p *palette, w *substrateWorkspace) {
	v, t := a.substrate, w.APITier
	a.subHeader(c.Key("head"), p, "Overview", "Cluster-wide", nil)
	pgScreenBody(c, func() {
		a.subTierBanner(c.Key("banner"), tk, p, t)
		if subAway(t) {
			a.subConnectNotice(c.Key("connect"), p, t)
		}
		subCoverageNotice(c.Key("coverage"), p, w.Coverage, subActors, subTemplates, subWorkers, "atespaces")
		subRefreshFailureNotice(c.Key("failure"), p, t)
		vlScreenCard(c.Key("attention"), p, "Needs attention", func() {
			summary, ran, lists := subChecks(w)
			if len(w.NeedsAttention) > 0 {
				smallLines(c.Key("about"), "Findings can group several actors. Each inventory counts individual objects in its Needs attention filter.", p.Text3)
				a.subAttentionRows(c, tk, "overview", w.NeedsAttention)
			} else {
				ui.Text(c.Key("none"), cond(ran > 0, "No problems found by the checks that ran.", "No check could run on this read.")).FontSize(14).TextColor(p.Text).Wrap()
			}
			ui.Divider(c.Key("line")).Background(p.Border.Alpha(0.6))
			subFold(c.Key("checks"), p, "What was checked", summary, v.open, func() {
				for i, l := range lists {
					ui.Column(c.Key(i)).Gap(2).MinWidth(0).Children(func() {
						ui.Text(c, l.title).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
						for j, it := range l.items {
							ui.Text(c.Key(j), "•  "+it).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
						}
					})
				}
			})
		})
		vlScreenCard(c.Key("glance"), p, "At a glance", func() { a.subGlance(c, p, w) })
		ui.Column(c.Key("sources")).Padding(12, 16).Gap(8).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Shrink(0).Children(func() {
			what := cond(w.Atespaces != nil, "Atespaces, data sources and connection settings", "Data sources and connection settings")
			subFold(c, p, "Coverage and connection", what, v.open, func() {
				a.subSources(c.Key("line"), p, t, false)
				a.subSettingsLink(c.Key("settings"), p)
				a.subAtespacesTable(c.Key("atespaces"), p, w)
			})
		})
	})
}

// subFold is the web UI's FoldSection: what it holds in a few words while
// closed.
func subFold(c *ui.Context, p *palette, title, summary string, open map[string]bool, body func()) {
	key := "fold:" + title
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c.Key("head")).Label(title).Row().Gap(8).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
		b.Children(func() {
			ui.Icon(c, cond(open[key], lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3).Shrink(0)
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(cond(b.Hovered(), p.Text2, p.Text3)).SingleLine().Shrink(0)
			if !open[key] {
				ui.Text(c, summary).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Shrink(1)
			}
		})
		if b.Clicked() {
			open[key] = !open[key]
		}
		if open[key] {
			ui.Column(c.Key("body")).Gap(10).PaddingLeft(20).MinWidth(0).Children(body)
		}
	})
}

// subGlance is the fleet by what it can do: each reading in its tone, where it
// comes from, and the screen that lists it.
func (a *App) subGlance(c *ui.Context, p *palette, w *substrateWorkspace) {
	f := subFleetFacts(w)
	to := func(screen string) func() { return func() { a.subGo(screen, nil) } }
	a.subFactRow(c.Key("actors"), p, "Actors", f.actors.level, []subFact{f.actors}, subActorsSource(w), "Actors", to(subActors))
	a.subFactRow(c.Key("capacity"), p, "Worker capacity", subWorseLevel(f.pools.level, f.workers.level), []subFact{f.pools, f.workers}, "Kubernetes WorkerPools and Substrate API", "Pools", to(subPools), f.slots)
	a.subFactRow(c.Key("templates"), p, "Template startup", f.templates.level, []subFact{f.templates}, "Template records from Substrate", "Templates", to(subTemplates))
	uploads, source, row := subUploads(w)
	var open func()
	if row != nil {
		open = func() { a.subOpenSubject(row.Subject) }
	}
	a.subFactRow(c.Key("uploads"), p, "Snapshot uploads", uploads.level, []subFact{uploads}, source, "View all suspended actors", open)
	delivery := subDeliveryFacts(w)
	level := delivery[0].level
	for i := range delivery {
		level = subWorseLevel(level, delivery[i].level)
		if len(delivery) > 1 {
			delivery[i].value, delivery[i].lower = delivery[i].label+": "+delivery[i].text(), false
		}
	}
	a.subFactRow(c.Key("delivery"), p, "Delivery metrics", level, delivery,
		orDefault(w.Service.Why, "Substrate Prometheus series · last "+orDefault(w.Service.Window, "1h")), "", nil)
}

// subFactRow is a labelled reading; below are readings under it, in their own
// tone.
func (a *App) subFactRow(c *ui.Context, p *palette, label string, level health.Level, facts []subFact, source, link string, open func(), below ...subFact) {
	fact := func(key any, f subFact, ink ui.Color) {
		t := ui.Text(c.Key(key), f.text()).FontSize(14).TextColor(ink).Wrap().MinWidth(0)
		if tip := f.hint(); tip != "" {
			t.Tooltip(tip)
		}
	}
	body := func() {
		ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Grow(1).Basis(0).Children(func() {
			subDot(c, p, level).MarginTop(6)
			ui.Column(c).Gap(1).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Row(c).GapX(6).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					for i, f := range facts {
						if i > 0 {
							ui.Text(c.Key(fmt.Sprint("dot", i)), "·").FontSize(14).TextColor(p.Text3)
						}
						fact(i, f, subTone(p, level))
					}
					if open != nil && vlScreenLink(c.Key("open"), p, link+" →", 12).Clicked() {
						open()
					}
				})
				for i, f := range below {
					fact(fmt.Sprint("below", i), f, subTone(p, f.level))
				}
				ui.Text(c.Key("source"), source).FontSize(11.5).TextColor(p.Text3).Wrap().MinWidth(0)
			})
		})
	}
	name := func() ui.Element { return ui.Text(c.Key("label"), label).FontSize(14).TextColor(p.Text3) }
	if a.substrate.narrow() {
		ui.Column(c).Gap(2).MinWidth(0).Children(func() {
			name()
			ui.Row(c.Key("value")).MinWidth(0).Children(body)
		})
		return
	}
	ui.Row(c).Gap(16).AlignItems(ui.Start).MinWidth(0).Children(func() {
		name().Width(152).Shrink(0)
		body()
	})
}

func (a *App) subAtespacesTable(c *ui.Context, p *palette, w *substrateWorkspace) {
	if w.Atespaces == nil {
		return
	}
	empty := "No atespaces."
	if w.Coverage.SnapshotCoverage == nil || subCoverageInPart(&w.Coverage.SnapshotCoverage.Atespaces) {
		empty = "Atespaces could not be read."
	}
	var rows []pgScreenRow
	for _, x := range subAtespaces(w) {
		count := func(read string, n *int, noun string) func() {
			text, tip, known := subAtespaceCount(read, n, noun)
			return func() {
				t := pgScreenText(c, text, cond(known, p.Text, p.Text3))
				if tip != "" {
					t.Tooltip(tip)
				}
			}
		}
		var total *int
		if x.Actors != nil {
			total = &x.Actors.Total
		}
		partial := x.ActorsRead == "partial"
		rows = append(rows, pgScreenRow{key: x.Name, label: "Open the actors of atespace " + x.Name, open: func() { a.subShowActors(map[string]string{"atespace": x.Name}) }, cells: []func(){
			func() { vlScreenName(c, p, x.Name) },
			count(x.ActorsRead, total, "actors"),
			func() {
				switch {
				case x.Actors == nil:
					pgScreenText(c, "—", p.Text3)
				case x.Actors.Total == 0:
					pgScreenText(c, "none", p.Text3)
				default:
					ui.Box(c).PaddingTop(7).AlignSelf(ui.Stretch).Children(func() { subBar(c, p, x.Actors, partial, true) })
				}
			},
			count(x.TemplatesRead, x.Templates, "templates"),
			func() {
				if x.Actors == nil {
					pgScreenText(c, "—", p.Text3)
					return
				}
				n := x.Actors.ByState[substrate.StateCrashed]
				if partial && n == 0 {
					pgScreenText(c, "Unknown", p.Text3)
					return
				}
				t := pgScreenText(c, cond(partial, "≥", "")+fmt.Sprint(n), cond(n > 0, p.Error, p.Text3))
				if partial {
					t.Tooltip("At least: Radar read only part of this atespace’s actors")
				}
			},
		}})
	}
	ui.Column(c).Gap(2).MinWidth(0).Children(func() {
		ui.Text(c, "Atespaces").FontSize(14).FontWeight(600).TextColor(p.Text).Tooltip(subTerms["atespace"])
		pgScreenSub(c, p, "Open one to see its actors.")
		ui.Box(c.Key("table")).MarginTop(6).MinWidth(0).Children(func() {
			pgScreenSection(c, p, "", empty, "", 640, []pgScreenCol{{title: "Atespace", share: 1}, {title: "Actors", width: 100}, {title: "States", width: 200}, {title: "Templates", width: 100}, {title: "Crashed", width: 90}}, rows)
		})
	})
}

// subPoolsScreen is the WorkerPool kind's list: Kubernetes' objects joined
// with the workers Substrate registered, across namespaces.
func (a *App) subPoolsScreen(c *ui.Context, p *palette, w *substrateWorkspace) {
	v := a.substrate
	a.subHeader(c.Key("head"), p, "Pools", "Cluster-wide", nil)
	pgScreenBody(c, func() {
		subCoverageNotice(c.Key("coverage"), p, w.Coverage, subWorkers, subActors)
		rows, counts := subPoolRows(w, v.poolQuery, v.poolFilter)
		partial := subPoolsPartial(w)
		said := make([]string, len(counts))
		for i, n := range counts {
			said[i] = fmt.Sprint(n)
			if partial {
				said[i] = cond(n > 0, fmt.Sprintf("≥%d", n), "")
			}
		}
		ui.Row(c.Key("bar")).Gap(8).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
			a.segments(c, []string{"All", "Needs attention", "Free slots"}, said, &v.poolFilter)
			ui.Box(c.Key("search")).Width(208).Children(func() {
				field.SearchBar(c, &v.poolQuery, field.SearchBarProps{Placeholder: "Search pools…", Size: theme.Small})
			})
		})
		a.subPoolsTable(c.Key("table"), p, w, rows)
		a.subSourceLine(c.Key("source"), p, w.APITier)
	})
}

func (a *App) subPoolsTable(c *ui.Context, p *palette, w *substrateWorkspace, pools []substrate.PoolRow) {
	one := ""
	for i, r := range w.Pools {
		if i == 0 {
			one = r.Namespace
		} else if r.Namespace != one {
			one = ""
			break
		}
	}
	connected := subConnected(w.APITier)
	actorsPartial := w.Coverage.SnapshotCoverage == nil || subCoverageInPart(&w.Coverage.SnapshotCoverage.Actors)
	var rows []pgScreenRow
	for _, r := range pools {
		finding := subPoolFinding(w, r.Namespace, r.Name)
		open := func() { a.openRef("WorkerPool", substrateGroup, r.Namespace, r.Name) }
		label := "Open pool " + r.Name
		if r.Kubernetes == nil {
			label, open = "Open workers for "+r.Name, func() { a.subShowWorkers(map[string]string{"pool": r.Namespace + "/" + r.Name}) }
		}
		rows = append(rows, pgScreenRow{key: r.Namespace + "/" + r.Name, label: label, open: open, active: a.pgScreenInspected("WorkerPool", substrateGroup, r.Namespace, r.Name), cells: []func(){
			func() {
				ui.Text(c, r.Name).Font(fontMono).FontSize(14).TextColor(p.Text).Wrap().MinWidth(0)
				if one == "" {
					pgScreenSub(c, p, r.Namespace)
				}
				if r.Kubernetes == nil {
					pgScreenSub(c, p, "Named by Substrate workers")
				}
			},
			func() {
				text, sub, known := subPoolWorkers(&r)
				pgScreenText(c, text, cond(known, p.Text, p.Text3))
				if sub != "" {
					pgScreenSub(c, p, sub)
				}
			},
			func() {
				text, sub, tip, known := subPoolSlotCell(&r, connected, actorsPartial)
				t := pgScreenText(c, text, cond(known, p.Text, p.Text3))
				if tip != "" {
					t.Tooltip(tip)
				}
				if sub != "" {
					pgScreenSub(c, p, sub)
				}
			},
			func() {
				text, sub := subPoolReady(r.Kubernetes)
				if text == "" {
					pgScreenText(c, "WorkerPool not read", p.Text3)
					return
				}
				pgScreenText(c, text, p.Text)
				if sub != "" {
					pgScreenSub(c, p, sub)
				}
			},
			func() {
				x := subPoolReading(&r, finding)
				if x.Kubernetes != "" {
					x.Meaning += " Kubernetes: " + x.Kubernetes + "."
				}
				x.draw(c).Wrap().Shrink(1).MinWidth(0).MaxWidthPercent(100)
				if why := subPoolWhy(&r, finding); why != "" {
					pgScreenSub(c, p, why)
				}
			},
			func() { ui.Text(c, "Open →").FontSize(12).TextColor(p.AccentText).SingleLine() },
		}})
	}
	empty := pgCoverageEmpty(&w.Coverage.Pools, "WorkerPools")
	switch {
	case len(w.Pools) > 0:
		empty = "No pools match these filters."
	case w.Coverage.Pools.State == "notInstalled":
		empty = "The WorkerPool kind is not installed."
	}
	footer := ""
	if coverageIncomplete(w.Coverage.Pools.State) {
		footer = "WorkerPools Radar couldn’t read are not listed: " + coverageLabel(&w.Coverage.Pools) + "."
	}
	ui.Column(c).Gap(8).MinWidth(0).Shrink(0).Children(func() {
		if one != "" {
			pgScreenSub(c, p, "Namespace: "+one)
		}
		pgScreenSection(c.Key("rows"), p, "", empty, footer, 780, []pgScreenCol{{title: "Pool", share: 19}, {title: "Workers accepting actors", share: 17},
			{title: "Slots on active workers", share: 16}, {title: "Kubernetes readiness", share: 19}, {title: "Needs attention", share: 29}, {width: 80}}, rows)
	})
}
