package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// subTplWideAt is the screen's width from which every column gets its own
// place: the web UI's 1400 px window without its sidebar.
const subTplWideAt = 1160

// subTables is what the Templates and Workers screens keep.
type subTables struct {
	context string
	seq     int // of the route the Workers filters came from

	templates subWorkerRead[subTplList]
	segment   int
	query     string
	atespace  string
	one       *subTplOpen

	workers   subWorkerRead[subWorkerList]
	state     int
	pod, pool string
	open      map[string]bool // the workers whose actors show
}

type subTplOpen struct {
	ref  substrate.Ref
	read subWorkerRead[subTplDetail]
	open map[string]bool
}

// subTablesState is the screens' state, started over for another cluster.
func (a *App) subTablesState() *subTables {
	s := a.substrate
	if s.tables == nil || s.tables.context != a.context {
		s.tables = &subTables{context: a.context, seq: -1, open: map[string]bool{}}
	}
	return s.tables
}

func (a *App) subTplWide() bool { return a.substrate.width == 0 || a.substrate.width >= subTplWideAt }

// subTplTierNow is the connection as the workspace last read it, nil before it
// did.
func (a *App) subTplTierNow() *substrateapi.APITier {
	if !a.substrate.ws.ok {
		return nil
	}
	return &a.substrate.ws.data.APITier
}

// subTplListPage is the frame both lists share: the connection first, then the
// read, then what it found.
func subTplListPage[T any](a *App, c *ui.Context, title, intro, noun string, r *subWorkerRead[T], body func(p *palette, data *T)) {
	p, tier := a.pal(), a.subTplTierNow()
	a.subHeader(c.Key("head"), p, title, intro, nil)
	if data, ok := r.shown(); !ok && r.err == nil && (tier == nil || subConnected(*tier)) && data == nil {
		pgScreenLoading(c.Key("loading"), p, "Loading "+noun+"…")
		return
	}
	pgScreenBody(c.Key(noun), func() {
		data, ok := r.shown()
		switch {
		case tier != nil && !subConnected(*tier):
			a.subTierBanner(c.Key("banner"), theme.TokensOf(c), p, *tier)
			a.subConnectNotice(c.Key("away"), p, *tier)
		case !ok:
			pgScreenNotice(c.Key("failed"), p, func() {
				ui.Text(c, "Radar couldn’t read the "+noun+": "+strings.TrimSuffix(r.err.Error(), ".")+".").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			})
		default:
			pgScreenStale(c, p, r.err, r.ok, r.at)
			body(p, data)
		}
		if tier != nil {
			a.subSourceLine(c.Key("source"), p, *tier)
		}
	})
}

type subTplPart struct {
	noun string
	cov  *substrateapi.Coverage
}

// subTplCoverageText says which kinds the screen reads were not read in full,
// and why. An absent kind was not read because the connection is down, which
// is said elsewhere.
func subTplCoverageText(pools *integration.KindCoverage, parts ...subTplPart) string {
	var out []string
	for _, x := range parts {
		if x.cov != nil && subCoverageInPart(x.cov) {
			out = append(out, x.noun+": "+subCoverageReason(x.cov, x.noun))
		}
	}
	if pools != nil && coverageIncomplete(pools.State) {
		out = append(out, "WorkerPools: "+coverageLabel(pools))
	}
	if len(out) == 0 {
		return ""
	}
	return "Radar couldn’t read all of what this screen shows — " + strings.Join(out, "; ") + ". Counts over it are lower bounds, and what it couldn’t read shows as unknown."
}

func subTplNotice(c *ui.Context, p *palette, text string) {
	if text != "" {
		pgScreenNotice(c, p, func() { ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable() })
	}
}

func subTplSelect(c *ui.Context, label string, width float32, v *string, opts []field.SelectOption) {
	ui.Box(c).Width(width).Children(func() {
		field.Select(c, v, field.SelectProps{Options: opts, Size: theme.Small}).Label(label).FillWidth()
	})
}

// ---- The list

func (a *App) subTemplatesScreen(c *ui.Context, _ *theme.Tokens) {
	v, tier := a.subTablesState(), a.subTplTierNow()
	if tier != nil && subConnected(*tier) {
		subWorkerPoll(a, a.substrate.due, "templates-list", &v.templates, "/substrate/templates", nil)
	}
	subTplListPage(a, c, "Templates", "Cluster-wide · all atespaces", "templates", &v.templates, func(p *palette, l *subTplList) {
		subTplNotice(c.Key("coverage"), p, subTplCoverageText(l.Coverage.Pools, subTplPart{"templates", l.Coverage.Templates}, subTplPart{"actors", l.Coverage.Actors}, subTplPart{"workers", l.Coverage.Workers}))
		shown := subTplShow(l, v.atespace, v.query, []string{"", "attention", "ready"}[v.segment])
		ui.Row(c.Key("bar")).GapX(8).GapY(8).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
			a.segments(c.Key("segments"), []string{"All", "Needs attention", "Ready"}, shown.counts, &v.segment)
			ui.Box(c.Key("search")).Width(208).Children(func() {
				field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Search templates…", Size: theme.Small})
			})
			var names []string
			for _, t := range l.Templates {
				names = append(names, t.Atespace)
			}
			if v.atespace != "" {
				names = append(names, v.atespace)
			}
			slices.Sort(names)
			opts := []field.SelectOption{{Value: "", Label: "Every atespace"}}
			for _, n := range slices.Compact(names) {
				opts = append(opts, field.SelectOption{Value: n, Label: n})
			}
			subTplSelect(c.Key("atespace"), "Atespace", 192, &v.atespace, opts)
		})
		wide := a.subTplWide()
		cols := []pgScreenCol{{title: "Template", share: 18}, {title: "Startup snapshot", tip: subTerms["golden"], share: cond[float32](wide, 25, 29)}, {title: "Actors needing attention", share: 15},
			{title: "Label-matched pools", share: cond[float32](wide, 16, 14)}, {title: "Per-actor resources", share: 22}, {width: 76}}
		rows := make([]pgScreenRow, len(shown.rows))
		for i, t := range shown.rows {
			rows[i] = pgScreenRow{key: subTemplateFilter(subTplRef(t)), label: "Open template " + t.Name, open: func() { a.subOpenTemplate(subTplRef(t)) }, cells: a.subTplCells(c, p, t, l.Coverage.actorsPartial())}
		}
		pgScreenSection(c.Key("table"), p, "", subTplEmpty(l), "", cond[float32](wide, 900, 720), cols, rows)
	})
}

func (a *App) subTplCells(c *ui.Context, p *palette, t substrate.TemplateRow, partial bool) []func() {
	return []func(){
		func() {
			vlScreenName(c.Key("name"), p, t.Name).TruncateMiddle()
			pgScreenSub(c.Key("atespace"), p, t.Atespace)
			if s := subTplAgentText(t.Kagent); s != "" {
				pgScreenSub(c.Key("kagent"), p, s).Tooltip(subKagentTemplate(t.Kagent))
			}
		},
		func() {
			subTplGolden(t, false).draw(c.Key("golden"))
			switch {
			case t.Golden.Error != "":
				pgScreenSub(c.Key("error"), p, subWithoutCode(t.Golden.Error)).MaxLines(3).Tooltip(t.Golden.Error)
			case !t.Golden.Time.IsZero():
				pgScreenSub(c.Key("time"), p, subRelativeTime(t.Golden.Time, time.Now())).Tooltip(subLocalTime(t.Golden.Time))
			}
		},
		func() {
			n, known := subTplAttention(t, partial)
			switch {
			case !known:
				pgScreenText(c, "Unknown", p.Text3)
			case n == 0:
				pgScreenText(c, "0", p.Text)
			default:
				l := vlScreenLink(c.Key("actors"), p, fmt.Sprintf("%s%d →", cond(partial, "≥", ""), n), 14)
				if partial {
					l.Tooltip("Some actors or workers were not read")
				}
				if l.Clicked() {
					a.subShowActors(map[string]string{"template": subTemplateFilter(subTplRef(t)), "attention": "1"})
				}
			}
		},
		func() {
			text, tip, known := subTplPools(t)
			pgScreenText(c, text, cond(known, p.Text, p.Text3)).Tooltip(tip)
		},
		func() { pgScreenText(c, subTplResources(t), p.Text) },
		func() {
			ui.Text(c, "Open →").FontSize(12).FontWeight(500).TextColor(p.AccentText).SingleLine()
		},
	}
}

// ---- One template

func (a *App) subTemplatePage(c *ui.Context, _ *theme.Tokens, ref substrate.Ref) {
	p, v := a.pal(), a.subTablesState()
	if v.one == nil || v.one.ref != ref {
		v.one = &subTplOpen{ref: ref, open: map[string]bool{}}
		delete(a.substrate.due, "template")
	}
	o := v.one
	subWorkerPoll(a, a.substrate.due, "template", &o.read, objectPath("/substrate/templates", ref.Atespace, ref.Name), nil)
	data, ok := o.read.shown()
	switch {
	case !ok && o.read.err == nil:
		pgScreenLoading(c.Key("loading"), p, "Loading "+ref.Name+"…")
		return
	case !ok:
		title, detail := subTplFailure(ref, o.read.err)
		subEmpty(c, p, title, detail, func() {
			if a.settingsButton(c, "Go to Templates", setSecondary, false) {
				a.subGo(subTemplates, nil)
			}
		})
		return
	}
	t := data.Template
	ui.Column(c.Key("head")).Padding(16, 16, 0, 16).Gap(8).Shrink(0).MinWidth(0).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Row(c).GapX(10).GapY(4).Wrap().AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
				a.subTplCrumb(c.Key("crumb"), p, "Templates", func() { a.subGo(subTemplates, nil) })
				ui.Text(c, t.Name).Font(fontMono).FontSize(18).FontWeight(600).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			})
			b := ui.ButtonBase(c.Key("refresh")).Label("Refresh").Tooltip("Refresh").Padding(6).Radius(6).Shrink(0).Disabled(o.read.loading).Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(p.Elevated)
			}
			b.Children(func() { ui.Icon(c, lucide.RefreshCw()).FontSize(18).TextColor(cond(o.read.loading, p.Text3, p.Text2)) })
			if b.Clicked() {
				delete(a.substrate.due, "template")
				c.Invalidate()
			}
		})
		ui.Row(c.Key("sub")).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).Children(func() {
			subTplGolden(t, true).draw(c.Key("golden"))
			ui.Row(c.Key("atespace")).Tooltip(subTerms["atespace"]).Children(func() {
				ui.RichText(c, ui.Span{Text: "Atespace: ", Color: p.Text2}, ui.Span{Text: t.Atespace, Color: p.Text}).FontSize(14)
			})
		})
		sel := cond(a.substrate.route.tab == "spec", 1, 0)
		if a.webTabs(c.Key("tabs"), []webTab{{label: "Overview", icon: lucide.LayoutDashboard}, {label: "Spec", icon: lucide.FileCode}}, &sel) {
			a.substrate.route.tab = cond(sel == 1, "spec", "")
		}
	})
	cnpgScroll(c.Key("body-"+a.substrate.route.tab), func() {
		pgScreenStale(c, p, o.read.err, o.read.ok, o.read.at)
		if a.substrate.route.tab == "spec" {
			cnpgCard(c.Key("spec"), p, "Template configuration", nil, func() { a.subTplSpec(c, p, data) })
			return
		}
		a.subTplOverview(c, p, o, data)
	})
}

// subTplCrumb is where a template's or a pool's page is: Agent Substrate /
// <its list> /.
func (a *App) subTplCrumb(c *ui.Context, p *palette, list string, open func()) {
	link := func(key, label string) bool {
		l := ui.Text(c.Key(key), label).FontSize(13).TextColor(p.Text3).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).SingleLine()
		if l.Hovered() {
			l.TextColor(p.Text).Underline()
		}
		return l.Clicked()
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Icon(c, lucide.Bot()).FontSize(14).TextColor(p.Text3)
		if link("home", "Agent Substrate") {
			a.subGo(subOverview, nil)
		}
		small(c, "/", p.Text3).FontSize(13)
		if link("list", list) {
			open()
		}
		small(c, "/", p.Text3).FontSize(13)
	})
}

// subTplFact is the web UI's DimensionValue: a value in its tone, where it goes
// next, and its source.
func subTplFact(c *ui.Context, p *palette, f subPoolFact, link string, open func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		subDot(c, p, f.level).MarginTop(5)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).GapX(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				ink := sandboxInk(p, f.level)
				if f.level == health.LevelNeutral || f.level == health.LevelHealthy {
					ink = p.Text
				}
				text := ui.Text(c, f.text).FontSize(13).LineHeight(1.45).TextColor(ink).Wrap().MinWidth(0).Selectable()
				if f.mono {
					text.Font(fontMono).FontSize(12)
				}
				if link != "" && pgHALink(c.Key("link"), p, link+" →") {
					open()
				}
			})
			if f.source != "" {
				pgHASmall(c.Key("source"), f.source, p.Text3).Selectable()
			}
		})
	})
}

func subTplRow(label string, draw func(c *ui.Context)) pgHARow {
	return pgHARow{Label: label, Draw: draw}
}

// subTplFold is a fold whose state the caller keeps.
func subTplFold(c *ui.Context, p *palette, open map[string]bool, key, title, summary string, body func()) {
	on := open[key]
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c).Row().Gap(6).Justify(ui.Start).AlignItems(ui.Start).MinWidth(0).Cursor(ui.CursorPointer).Label(title)
		b.Children(func() {
			ui.Icon(c, cond(on, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3).Shrink(0).MarginTop(2)
			ui.RichText(c, ui.Span{Text: title, Weight: 500, Color: p.Text2}, ui.Span{Text: cond(summary != "" && !on, "   "+summary, ""), Color: p.Text3}).
				FontSize(12).LineHeight(1.45).Wrap().Grow(1).Basis(0).MinWidth(0)
		})
		if b.Clicked() {
			open[key] = !on
		}
		if on {
			ui.Column(c.Key("body")).Gap(4).MinWidth(0).PaddingLeft(20).Children(body)
		}
	})
}

// subTplCallout is the one problem a template's or a pool's page leads with.
func subTplCallout(c *ui.Context, p *palette, level health.Level, title, detail, next string, more func()) {
	ink := sandboxInk(p, level)
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Shrink(0).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0).Selectable()
			if detail != "" {
				pgHASmall(c.Key("detail"), detail, p.Text2).Selectable()
			}
			if next != "" {
				ui.RichText(c.Key("next"), ui.Span{Text: "Next step: ", Weight: 500}, ui.Span{Text: next}).FontSize(12).LineHeight(1.45).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			}
			more()
		})
	})
}

func (a *App) subTplOverview(c *ui.Context, p *palette, o *subTplOpen, data *subTplDetail) {
	t := data.Template
	var findings []substrate.Attention
	var ws *substrateWorkspace
	if a.substrate.ws.ok {
		ws = &a.substrate.ws.data
		findings = ws.NeedsAttention
	}
	if x := subTplProblemOf(t, findings); x != nil {
		subTplCallout(c.Key("problem"), p, x.level, x.title, x.detail, x.next, func() {
			if x.more != "" {
				subTplFold(c.Key("raw"), p, o.open, "raw", "Details", "", func() { pgHASmall(c, x.more, p.Text2).Selectable() })
			}
			small(c.Key("origin"), "Substrate API and WorkerPool labels", p.Text3)
			if x.command == "" && len(x.others) == 0 {
				return
			}
			subTplFold(c.Key("steps"), p, o.open, "steps", cond(len(x.others) > 0, fmt.Sprintf("Details · +%d more", len(x.others)), "Recovery steps"), "", func() {
				if x.command != "" {
					a.subCommand(c, theme.TokensOf(c), "command", x.command)
				}
				for i, r := range x.others {
					pgHASmall(c.Key(i), r.Title+". "+r.Reading, p.Text2).Selectable()
				}
			})
		})
	}
	a.pgHABlocks(c, p, true, []pgHABlock{{Title: "At a glance", Rows: a.subTplGlance(p, o, data, ws)}, {Title: "About", Rows: []pgHARow{
		pgRow("Per-actor resources", pgLine(pgTxt(subTplResources(t)))),
		pgRow("Worker selector", pgLine(cond(len(t.WorkerSelector) > 0, pgMono(subTplSelector(t.WorkerSelector)), pgTxt("No label constraints")))),
		pgRow("Snapshot fidelity", pgLine(pgTxt(subFidelityLabel(t.PreferredFidelity)))),
	}}})
}

func (a *App) subTplGlance(p *palette, o *subTplOpen, data *subTplDetail, ws *substrateWorkspace) []pgHARow {
	t, noPool := data.Template, subTplNoPool(data.Template)
	var rows []pgHARow
	if text := subKagentTemplate(t.Kagent); text != "" {
		if agent := subTplAgent(t); agent != nil {
			also := pgLine(pgDim(text + ". kagent creates one template per revision and owns it."))
			also.Small = true
			rows = append(rows, pgRow("kagent", pgLine(pgTxt("Agent "), pgDo(agent.Key(), func() {
				a.subOpenSubject(substrate.Subject{Kind: subSubjectAgent, Namespace: agent.Namespace, Name: agent.Name})
			})), also))
		} else {
			rows = append(rows, pgRow("kagent", pgLine(pgTxt(text))))
		}
	}
	g := subGoldenReading(t.Golden, t.Kagent)
	golden := subPoolFact{text: g.Label, level: health.LevelNeutral, source: "Substrate template"}
	switch {
	case noPool:
		golden.level = sandboxAlert
	case g.Level == health.LevelHealthy, g.Level == health.LevelDegraded:
		golden.level = g.Level
	}
	if t.Golden.State == substrate.GoldenFailed {
		golden.text = "Failed · cold startup"
	}
	if !t.Golden.Time.IsZero() {
		golden.source += " · updated " + subRelativeTime(t.Golden.Time, time.Now())
	}
	if t.Golden.State == substrate.GoldenReady {
		golden.source += " · New actors start from the golden snapshot"
	}
	rows = append(rows, subTplRow("Startup snapshot", func(c *ui.Context) { subTplFact(c, p, golden, "", nil) }))

	pools, _, known := subTplPools(t)
	place := subPoolFact{text: pools, level: cond(known, health.LevelNeutral, health.LevelUnknown), source: "WorkerPool labels and template selector · placement also requires capacity and a compatible runtime"}
	if noPool {
		place.level = sandboxAlert
	}
	rows = append(rows, subTplRow("Placement", func(c *ui.Context) {
		ui.Column(c).Gap(6).MinWidth(0).Children(func() {
			subTplFact(c, p, place, "", nil)
			a.subTplPoolChips(c.Key("chips"), p, t.MatchingPools, ws)
		})
	}))
	return append(rows, subTplRow("Actors", func(c *ui.Context) { a.subTplActors(c, p, o, data, ws) }))
}

func (a *App) subTplActors(c *ui.Context, p *palette, o *subTplOpen, data *subTplDetail, ws *substrateWorkspace) {
	t := data.Template
	filter := subTemplateFilter(subTplRef(t))
	inPart := subCoverageInPart(data.Coverage.Actors)
	f := subPoolFact{text: "Unknown", level: health.LevelUnknown, source: subCoverageReason(data.Coverage.Actors, "actors")}
	if n, known := subTplAttention(t, data.Coverage.actorsPartial()); known {
		f.text = fmt.Sprintf("%s%d need attention", cond(data.Coverage.actorsPartial(), "≥", ""), n)
		f.level = cond(n > 0, sandboxAlert, health.LevelNeutral)
	}
	crashed := 0
	if t.Actors != nil {
		crashed = t.Actors.ByState[substrate.StateCrashed]
		if !inPart || t.Actors.Total > 0 {
			f.source = fmt.Sprintf("Reported by Substrate · %s%d actors", cond(inPart, "≥", ""), t.Actors.Total)
		}
	}
	if crashed > 0 {
		f.level = health.LevelUnhealthy
	}
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		subTplFact(c, p, f, "Actors needing attention", func() { a.subShowActors(map[string]string{"template": filter, "attention": "1"}) })
		if crashed > 0 && pgHALink(c.Key("crashed"), p, fmt.Sprintf("%s%d reported crashed →", cond(inPart, "≥", ""), crashed)) {
			a.subShowActors(map[string]string{"template": filter, "state": substrate.StateCrashed})
		}
		if ws == nil {
			return
		}
		group := subTplCrashes(ws.NeedsAttention, subTplRef(t))
		step, rebuild := subTplCrashStep(t, group)
		if step == "" {
			return
		}
		subTplFold(c.Key("recovery"), p, o.open, "recovery", "Crash recovery steps", subTplCrashSummary(t, group), func() {
			if !rebuild {
				pgHASmall(c.Key("step"), step, p.Text2).Selectable()
			}
			if group.Kagent || group.Command == "" {
				return
			}
			a.subCommand(c, theme.TokensOf(c), "command", group.Command)
			if group.ThenCommand != "" {
				a.subCommand(c, theme.TokensOf(c), "then", group.ThenCommand)
			}
		})
	})
}

// subTplPoolChips are the pools whose labels match, each with its capacity
// reading. A pool Kubernetes has no object for has no page, only workers.
func (a *App) subTplPoolChips(c *ui.Context, p *palette, pools []substrate.PoolRef, ws *substrateWorkspace) {
	if len(pools) == 0 {
		return
	}
	ui.Row(c).Gap(6).Wrap().MinWidth(0).Children(func() {
		for _, ref := range pools {
			verdict, level, orphan := "Capacity unknown", health.LevelUnknown, false
			if ws != nil {
				if i := slices.IndexFunc(ws.Pools, func(r substrate.PoolRow) bool { return r.Namespace == ref.Namespace && r.Name == ref.Name }); i >= 0 {
					r := subPoolReading(&ws.Pools[i], subTplPoolFinding(ws, ref.Namespace, ref.Name))
					verdict, level, orphan = r.Label, r.Level, ws.Pools[i].Kubernetes == nil
				}
			}
			if level == health.LevelNeutral {
				level = health.LevelUnknown
			}
			if subTplChip(c.Key(ref.Key()), p, ref.Name, ref.Key()+" · "+verdict, func() { subDot(c, p, level) }) {
				if orphan {
					a.subShowWorkers(map[string]string{"pool": ref.Key()})
				} else {
					a.subOpenPool(ref.Namespace, ref.Name)
				}
			}
		}
	})
}

func subTplChip(c *ui.Context, p *palette, label, tip string, before func()) bool {
	b := ui.ButtonBase(c).Label(tip).Tooltip(tip).Row().Gap(6).Padding(3, 8).Radius(6).AlignItems(ui.Center).Border(1, p.Border).Cursor(ui.CursorPointer).MinWidth(0)
	b.Background(cond(b.Hovered(), p.Hover, p.Surface))
	b.Children(func() {
		if before != nil {
			before()
		}
		ui.Text(c, label).Font(fontMono).FontSize(12).TextColor(p.Text).SingleLine().MinWidth(0)
	})
	return b.Clicked()
}

func subTplPoolFinding(ws *substrateWorkspace, namespace, name string) *substrate.Attention {
	for i, f := range ws.NeedsAttention {
		if f.Subject.Kind == substrate.SubjectWorkerPool && f.Subject.Namespace == namespace && f.Subject.Name == name {
			return &ws.NeedsAttention[i]
		}
	}
	return nil
}

// ---- The spec

func (a *App) subTplSpec(c *ui.Context, p *palette, data *subTplDetail) {
	if s := data.Spec; s == nil {
		pgHASmall(c.Key("unread"), "Radar couldn’t read the spec"+cond(data.SpecUnavailable != "", ": "+data.SpecUnavailable, "")+".", p.Text3).FontSize(13).Selectable()
	} else {
		var rows []pgHARow
		if !s.CreateTime.IsZero() {
			at := pgTxt(subRelativeTime(s.CreateTime, time.Now()))
			at.Tip = subLocalTime(s.CreateTime)
			rows = append(rows, pgRow("Created", pgLine(at)))
		}
		where := pgTxt("the API server’s default location")
		if s.Snapshot.StorageLocation != "" {
			where = pgMono(s.Snapshot.StorageLocation)
		}
		note := pgLine(pgFaint("The most a snapshot of its actors holds: a ceiling, not a guarantee. An actor’s own snapshot can hold less; its Snapshots tab says what each holds."))
		note.Small = true
		rows = append(rows, pgRow("Snapshots", pgLine(pgTxt(subFidelityLabel(s.Snapshot.PreferredFidelity)+" · stored in "), where, pgTxt(" · golden snapshot "+s.Snapshot.Golden)), note))
		if s.GoldenEgressRules > 0 {
			rows = append(rows, pgRow("Warm-up egress", pgLine(pgTxt(plural(s.GoldenEgressRules, "rule", "rules")+" while the golden actor warms up"))))
		}
		rows = append(rows, pgRow("Volumes", pgLine(cond(len(s.Volumes) > 0, pgTxt(subTplVolumes(s.Volumes)), pgDim("none")))))
		ui.Box(c.Key("facts")).MinWidth(0).Children(func() { a.pgHARows(c, p, rows) })
		for _, k := range s.Containers {
			subTplContainer(c.Key("container/"+k.Name), p, k)
		}
	}
	small(c.Key("as"), "The template as Substrate stores it:", p.Text3)
	a.subCommand(c, theme.TokensOf(c), "yaml", subTemplateYAMLCommand(subTplRef(data.Template)))
}

func subTplContainer(c *ui.Context, p *palette, k substrateapi.ContainerSpec) {
	ui.Column(c).Padding(10, 12).Gap(4).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
		ui.Row(c).GapX(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, k.Name).Font(fontMono).FontSize(14).FontWeight(500).TextColor(p.Text).Selectable()
			ui.Text(c, k.Image).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		})
		for _, r := range subTplContainerRows(k) {
			ui.Row(c.Key(r.Label)).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
				ui.Text(c, r.Label).FontSize(12).TextColor(p.Text3).Width(112).Shrink(0)
				ui.Text(c, r.Value).Font(fontMono).FontSize(12).LineHeight(1.4).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
			})
		}
	})
}

// subTplContainerRows are the fields the container sets. A value the server
// held back says so.
func subTplContainerRows(k substrateapi.ContainerSpec) []Field {
	var out []Field
	add := func(label, value string) {
		if value != "" {
			out = append(out, Field{Label: label, Value: value})
		}
	}
	add("Command", strings.Join(k.Command, " "))
	add("Args", strings.Join(k.Args, " "))
	var env, mounts []string
	for _, e := range k.Env {
		env = append(env, e.Name+"="+cond(e.Redacted, "(redacted)", e.Value))
	}
	for _, m := range k.VolumeMounts {
		mounts = append(mounts, m.Name+" → "+m.MountPath)
	}
	add("Env", strings.Join(env, "\n"))
	add("Mounts", strings.Join(mounts, ", "))
	add("Wake-up probe", k.WakeupProbe)
	return out
}
