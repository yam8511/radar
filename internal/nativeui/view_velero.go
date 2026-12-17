package nativeui

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

// vlScreenWideAt is the width the Velero tables show every column at. Below
// it each folds its secondary columns into the cell they qualify.
const vlScreenWideAt = 980

func (v *veleroView) wide() bool { return v.width == 0 || v.width >= vlScreenWideAt }

// veleroTab shows one of the workspace's screens.
func (a *App) veleroTab(tab int) {
	v := a.velero
	if v.tab != tab {
		v.tab = tab
		if r := v.runList(); r != nil {
			r.query, r.failedOnly, r.limit, r.due = "", false, veleroRunPage, time.Time{}
		}
	}
	if a.page == pageVelero {
		a.closeDetail()
		return
	}
	a.showPage(pageVelero)
}

func (a *App) veleroPage(c *ui.Context, _ *theme.Tokens) {
	a.pollVelero(c)
	a.pollVeleroRuns()
	v := a.velero
	p := a.pal()
	root := ui.Column(c).Fill()
	v.width = root.LayoutBounds().W
	was := v.wide()
	root.Draw(func(_ *ui.Painter, r ui.Rect) {
		if was != (r.W >= vlScreenWideAt) {
			c.Invalidate()
		}
	})
	root.Children(func() {
		ready := v.loaded && v.data.Installed
		sub := ""
		if ready && v.data.ForcedNamespace != "" {
			sub = "Radar is limited to namespace " + v.data.ForcedNamespace + ", so only a Velero installation there is shown."
		}
		ui.Box(c.Key("head")).Padding(16, 16, 10, 16).Shrink(0).Children(func() {
			a.workspaceHeader(c, lucide.Archive(), "Velero", veleroTabs[v.tab], sub, v.loading && v.loaded, nil)
		})
		switch {
		case !v.loaded && v.err == nil:
			pgScreenLoading(c, p, "Loading Velero…")
			return
		case !v.loaded:
			vlScreenEmpty(c, p, "Velero data unavailable", v.err.Error(), func() {
				if a.settingsButton(c, cond(v.loading, "Retrying…", "Retry"), setSecondary, v.loading) {
					a.loadVelero()
				}
			})
			return
		case !v.data.Installed:
			vlScreenEmpty(c, p, "Velero is not installed", "No velero.io resources are served in "+orDefault(a.context, "this cluster")+".", nil)
			return
		}
		if len(v.data.Installations) > 1 {
			ui.Box(c.Key("installations")).Padding(0, 16, 10, 16).Shrink(0).AlignItems(ui.Start).Children(func() {
				labels, sel := []string{"All installations"}, 0
				for i, in := range v.data.Installations {
					labels = append(labels, in.Namespace)
					if in.Namespace == v.installation {
						sel = i + 1
					}
				}
				if a.segments(c, labels, nil, &sel) {
					v.installation = cond(sel == 0, "", labels[sel])
				}
			})
		}
		if v.err != nil {
			ui.Box(c.Key("stale-box")).Padding(0, 16, 10, 16).Shrink(0).Children(func() { pgScreenStale(c, p, v.err, true, v.at) })
		}
		ui.Column(c.Key(v.tab)).Grow(1).Basis(0).MinHeight(0).Children(func() {
			pgScreenBody(c, func() {
				switch v.tab {
				case veleroTabOverview:
					a.vlScreenOverview(c, p)
				case veleroTabBackups, veleroTabRestores:
					a.vlScreenRuns(c, p, v.runList())
				case veleroTabSchedules:
					a.vlScreenSchedules(c, p)
				case veleroTabLocations:
					a.vlScreenLocations(c, p)
				}
			})
		})
	})
}

// vlScreenEmpty is a whole screen with nothing to show.
func vlScreenEmpty(c *ui.Context, p *palette, title, detail string, action func()) {
	ui.Column(c).Grow(1).Center().Padding(24).Children(func() {
		ui.Column(c).MaxWidth(448).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, lucide.Archive()).FontSize(36).TextColor(p.Text3.Alpha(0.5))
			ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text).MarginTop(8).TextAlign(ui.Center).Wrap()
			ui.Text(c, detail).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).Selectable()
			if action != nil {
				ui.Row(c).MarginTop(12).Children(action)
			}
		})
	})
}

func (a *App) vlScreenUnreadNotice(c *ui.Context, p *palette, keys ...string) {
	if text := vlScreenUnread(a.velero.data, keys...); text != "" {
		pgScreenNotice(c.Key("coverage"), p, func() { ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0) })
	}
}

// vlScreenLink is a link in a line of text.
func vlScreenLink(c *ui.Context, p *palette, label string, size float32) ui.Element {
	l := ui.Text(c, label).FontSize(size).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).
		SingleLine().MinWidth(0)
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	return l
}

func vlScreenName(c *ui.Context, p *palette, name string) ui.Element {
	return ui.Text(c, name).Font(fontMono).FontSize(14).TextColor(p.Text).SingleLine().MinWidth(0).MaxWidthPercent(100).Tooltip(name)
}

func vlScreenHeading(c *ui.Context, p *palette, title string) {
	ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
}

func vlScreenCard(c *ui.Context, p *palette, title string, body func()) {
	ui.Column(c).Gap(8).Shrink(0).MinWidth(0).Children(func() {
		vlScreenHeading(c, p, title)
		ui.Column(c).Padding(12, 16).Gap(8).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(body)
	})
}

// ---- Overview

func (a *App) vlScreenOverview(c *ui.Context, p *palette) {
	v := a.velero
	scheds, locs := v.schedules(), v.locations()
	a.vlScreenUnreadNotice(c, p, "schedules", "backups", "backupStorageLocations", "restores", "backupRepositories")
	a.vlScreenSummary(c.Key("summary"), p, scheds, locs)
	vlScreenCard(c.Key("attention"), p, "Needs attention", func() {
		groups := vlScreenGroups(veleroAttention(v.data, v.installation))
		if len(groups) == 0 {
			ui.Text(c, cond(vlScreenAttentionPartial(v.data, v.installation), "Nothing in what Radar can read needs attention.", "Nothing needs attention.")).
				FontSize(14).TextColor(p.Text3).Wrap()
		}
		for i, g := range groups {
			a.vlScreenAttentionGroup(c.Key(g.id), p, g, i == 0)
		}
		for _, n := range vlScreenCappedNotes(v.data, v.installation) {
			ui.Text(c.Key(n), n).FontSize(12).TextColor(p.Text3).Wrap()
		}
	})
	a.vlScreenCoverage(c, p, scheds)
	a.vlScreenProtection(c.Key("protection"), p, scheds, locs)
}

// vlScreenSummary is one line answering "is Velero working?".
func (a *App) vlScreenSummary(c *ui.Context, p *palette, scheds []vel.ScheduleReading, locs []vel.LocationReading) {
	v := a.velero
	partial := v.readInPart("schedules")
	figure := func(key, label, tip string, f fact, tab int, ref *veleroRef) {
		ui.Row(c.Key(key)).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			cnpgDot(c, p, f)
			if tab != 0 {
				ui.Row(c).Shrink(0).Children(func() {
					if vlScreenLink(c, p, label, 14).Tooltip(tip).Clicked() {
						a.veleroTab(tab)
					}
					ui.Text(c, ":").FontSize(14).TextColor(p.Text3)
				})
			} else {
				ui.Text(c, label+":").FontSize(14).TextColor(p.Text3).Shrink(0)
			}
			if ref != nil {
				if vlScreenLink(c, p, f.Text, 14).FontWeight(500).Tooltip(f.Detail).Clicked() {
					a.openRef(ref.Kind, ref.Group, ref.Namespace, ref.Name)
				}
				return
			}
			t := ui.Text(c, f.Text).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
			if tab == 0 {
				return
			}
			t.Cursor(ui.CursorPointer)
			if t.Hovered() {
				t.Underline().UnderlineOffset(2)
			}
			if t.Clicked() {
				a.veleroTab(tab)
			}
		})
	}
	newest, ref := vlScreenNewestFact(scheds, partial)
	ui.Row(c).GapX(28).GapY(8).Wrap().Shrink(0).AlignItems(ui.Center).Children(func() {
		figure("server", "Velero server", "", vlScreenServerFact(vlScreenInstallations(v.data, v.installation)), 0, nil)
		figure("schedules", "Schedules", "Every schedule, its next run and its newest runs", vlScreenSchedulesFact(scheds, partial), veleroTabSchedules, nil)
		figure("newest", "Newest successful scheduled backup", "", newest, 0, ref)
		figure("storage", "Storage", "Every storage location, the backups in it and the schedules writing to it",
			vlScreenStorageFact(locs, v.readInPart("backupStorageLocations")), veleroTabLocations, nil)
	})
}

// vlScreenFold is a small disclosure, whose label may change as it opens.
func (a *App) vlScreenFold(c *ui.Context, p *palette, key, closed, opened string) bool {
	open := a.velero.open[key]
	label := cond(open, opened, closed)
	b := ui.ButtonBase(c.Key("fold")).Label(label).Row().Gap(4).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
	b.Children(func() {
		ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3)
		t := ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText)
		if b.Hovered() {
			t.Underline().UnderlineOffset(2)
		}
	})
	if b.Clicked() {
		a.velero.open[key] = !open
	}
	return open
}

func (a *App) vlScreenAttentionGroup(c *ui.Context, p *palette, g vlScreenGroup, first bool) {
	ui.Column(c).Gap(8).MinWidth(0).MarginTop(cond[float32](first, 0, 8)).Children(func() {
		ui.Row(c).Gap(4).Children(func() {
			ui.Text(c, strings.ToUpper(g.title)).FontSize(12).FontWeight(600).LetterSpacing(0.3).TextColor(p.Text3)
			ui.Text(c, fmt.Sprintf("· %d", len(g.rows))).FontSize(12).TextColor(p.Text3)
		})
		for _, x := range g.rows[:g.visible] {
			a.vlScreenProblem(c.Key(x.ID), p, x)
		}
		if rest := g.rows[g.visible:]; len(rest) > 0 {
			if a.velero.open["more:"+g.id] {
				for _, x := range rest {
					a.vlScreenProblem(c.Key(x.ID), p, x)
				}
			}
			a.vlScreenFold(c, p, "more:"+g.id, fmt.Sprintf("Show %d more", len(rest)), "Show fewer")
		}
	})
}

// vlScreenProblem is a row of Needs attention: its subject leads, then what
// is wrong and what to do about it.
func (a *App) vlScreenProblem(c *ui.Context, p *palette, x veleroProblem) {
	to := func(r veleroRef) pgHARun { return pgTo(r.Kind, r.Group, r.Namespace, r.Name, "") }
	ui.Column(c).Gap(2).MinWidth(0).Children(func() {
		ink := toneInk(p, x.Tone)
		if x.Tone == ToneNeutral {
			ink = p.Text2
		}
		ui.Text(c, x.Title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0)
		subject := []pgHARun{pgFaint(x.Subject.Kind + " "), to(x.Subject)}
		if x.IsIssue {
			subject = append(subject, pgTxt("   "), pgDo("See in Issues →", func() { a.openIssue(x.ID) }))
		}
		a.pgHADrawLine(c.Key("subject"), p, pgHALine{Small: true, Runs: subject})
		if x.Detail != "" {
			smallLines(c, x.Detail, p.Text2).Selectable()
		}
		if len(x.Related) > 0 {
			shown := x.Related[:min(len(x.Related), 3)]
			rest := len(x.Related) - len(shown)
			runs := []pgHARun{pgDim(x.Lead + " ")}
			for i, r := range shown {
				if i > 0 {
					runs = append(runs, pgDim(cond(i == len(shown)-1 && rest == 0, " and ", ", ")))
				}
				runs = append(runs, to(r))
			}
			runs = append(runs, pgDim(cond(rest > 0, fmt.Sprintf(" and %d more.", rest), ".")))
			a.pgHADrawLine(c.Key("related"), p, pgHALine{Small: true, Runs: runs})
		}
		if x.NextStep != "" {
			ui.RichText(c, ui.Span{Text: "Next step: ", Weight: 500}, ui.Span{Text: x.NextStep}).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
		}
		if x.Raw != "" && a.vlScreenFold(c, p, "raw:"+x.ID, "Velero’s message", "Velero’s message") {
			smallLines(c.Key("raw"), x.Raw, p.Text2).PaddingLeft(16).Selectable()
		}
	})
}

// vlScreenCoverage is what the schedules leave out, as information: none of
// it counts as needing attention.
func (a *App) vlScreenCoverage(c *ui.Context, p *palette, scheds []vel.ScheduleReading) {
	v := a.velero
	const label = "Namespaces not in any schedule"
	tip := "Namespaces you can see that no schedule's template selects. A schedule counts even when it is paused or failing, or selects only some resources by label or kind."
	var names []string
	f, said := fact{Unknown: true}, true
	switch {
	case v.data.ForcedNamespace != "" || v.readInPart("schedules"):
		f.Text = "unknown, Radar can’t read every schedule"
	case a.namespacesErr != nil:
		f.Text = "unknown, Radar couldn’t list namespaces"
	case a.namespaces == nil:
		said = false
	case len(a.namespaces) == 0:
		f.Text = "unknown, Radar listed no namespaces"
	default:
		// Every schedule Radar can see counts, whichever installation is
		// picked: any of them backs a namespace up.
		var leftOut int
		names, leftOut = vlScreenUncovered(a.namespaces, v.data.Schedules, v.data.Installations)
		tip += cond(leftOut > 0, " Kubernetes’ own namespaces and Velero’s are not listed.", "")
		f = fact{Text: "none", Tone: ToneHealthy}
		if len(names) > 0 {
			f = fact{Text: namesAndMore(names, 8), Tone: ToneDegraded}
		}
	}
	var paused, invalid []vel.ScheduleReading
	for _, s := range scheds {
		if s.State == vel.StatePaused {
			paused = append(paused, s)
		}
	}
	for _, s := range v.data.Schedules {
		if vlScreenSelectionProblem(s) != "" {
			invalid = append(invalid, s)
		}
	}
	if !said && len(paused) == 0 && len(invalid) == 0 {
		return
	}
	row := func(key string, f fact, label, tip string, runs ...pgHARun) {
		runs = append([]pgHARun{{Text: label + ":", Shade: shadeFaint, Tip: tip}, pgTxt(" ")}, runs...)
		a.pgHADrawLine(c.Key(key), p, pgHALine{Dot: &f, Runs: runs})
	}
	to := func(s vel.ScheduleReading) pgHARun { return pgTo("Schedule", veleroGroup, s.Namespace, s.Name, "") }
	vlScreenCard(c.Key("namespaces"), p, "Coverage", func() {
		if said {
			row("uncovered", f, label, tip, pgHARun{Text: f.Text, Tip: cond(len(names) > 8, strings.Join(names, ", "), "")})
		}
		if n := len(invalid); n > 0 {
			var runs []pgHARun
			for i, s := range invalid {
				runs = append(runs, pgTxt(cond(i > 0, "; ", "")), to(s), pgTxt(": "+vlScreenSelectionProblem(s)))
			}
			runs = append(runs, pgTxt(cond(n == 1, " — Velero refuses this namespace selection, so it backs up nothing", " — Velero refuses these namespace selections, so they back up nothing")))
			row("invalid", fact{Tone: ToneDegraded}, "Selects nothing", "", runs...)
		}
		if n := len(paused); n > 0 {
			var runs []pgHARun
			for i, s := range paused {
				runs = append(runs, pgTxt(cond(i > 0, ", ", "")), to(s))
			}
			row("paused", fact{}, "Paused", "", append(runs, pgTxt(" — no backups until "+cond(n == 1, "it is", "they are")+" resumed"))...)
		}
	})
}

// vlScreenProtection is each schedule's protection in one row, so a healthy
// installation shows its evidence rather than only the absence of problems.
func (a *App) vlScreenProtection(c *ui.Context, p *palette, scheds []vel.ScheduleReading, locs []vel.LocationReading) {
	v := a.velero
	wide, now := v.wide(), time.Now()
	w := func(wideW, narrow float32) float32 { return cond(wide, wideW, narrow) }
	cols := []pgScreenCol{{title: "Schedule", share: 1}, {title: "State", width: w(140, 130)}, {title: "Last success", width: w(130, 110)},
		{title: "Next run", width: w(130, 120)}, {title: "Stored in", width: w(170, 150)}}
	if wide {
		cols = append(cols, vlScreenKeptCol(pgScreenCol{width: 120}))
	}
	rows := make([]pgScreenRow, len(scheds))
	for i, s := range scheds {
		rows[i] = a.vlScreenRow("Schedule", s.Namespace, s.Name)
		rows[i].cells = []func(){
			func() { a.vlScreenNameCell(c, p, s.Name, s.Namespace) },
			func() { vlScreenStateBadge(c, s, false) },
			func() { vlScreenSuccess(c, p, s) },
			func() { vlScreenNextCell(c, p, s, now) },
			func() {
				vlScreenStored(c, p, s, locs)
				if !wide {
					vlScreenKeptLine(c, p, s)
				}
			},
		}
		if wide {
			rows[i].cells = append(rows[i].cells, func() { vlScreenKept(c, p, s) })
		}
	}
	pgScreenSection(c, p, "Schedules", pgCoverageEmpty(covOf(v.data.Coverage, "schedules"), "Velero schedules"), "", w(880, 640), cols, rows)
}

func vlScreenSuccess(c *ui.Context, p *palette, s vel.ScheduleReading) {
	r := s.Runs.NewestCompleted
	if r == nil || s.Runs.Read == vel.RunsReadUnknown {
		pgScreenText(c, newestSuccessText(s), p.Text3)
		return
	}
	tip := r.Name + " · " + localTime(runTime(*r)) + cond(r.Manual, " · "+vlScreenManualTitle, "")
	ui.Row(c).GapX(6).Wrap().AlignItems(ui.Center).MinWidth(0).Tooltip(tip).Children(func() {
		pgScreenText(c, newestSuccessText(s), p.Text)
		if r.Manual {
			small(c, vlScreenManual, p.Text2)
		}
	})
}

func vlScreenStored(c *ui.Context, p *palette, s vel.ScheduleReading, locs []vel.LocationReading) {
	if s.Location.Name == "" {
		pgScreenText(c, "Unresolved", p.Text3)
		return
	}
	f, state := fact{Unknown: true}, ""
	for _, l := range locs {
		if l.Namespace != s.Namespace || l.Name != s.Location.Name {
			continue
		}
		switch l.Phase {
		case "Available":
			f = fact{Tone: ToneHealthy}
		case "Unavailable":
			f = fact{Tone: ToneUnhealthy}
		}
		if l.Phase != "Available" {
			state = vlScreenPhase(l.Phase)
		}
	}
	ui.Row(c).GapX(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			cnpgDot(c, p, f)
			vlScreenName(c, p, s.Location.Name)
		})
		if state != "" {
			small(c, state, p.Text3)
		}
	})
}

// ---- What the tables' cells share

func (a *App) vlScreenRow(kind, ns, name string) pgScreenRow {
	return pgScreenRow{key: ns + "/" + name, label: name, active: a.pgScreenInspected(kind, veleroGroup, ns, name),
		open: func() { a.openRef(kind, veleroGroup, ns, name) }}
}

// vlScreenNameCell is an object's name, with its namespace where several
// installations are read.
func (a *App) vlScreenNameCell(c *ui.Context, p *palette, name, ns string) {
	vlScreenName(c, p, name)
	if len(a.velero.data.Installations) > 1 {
		pgScreenSub(c, p, ns)
	}
}

func vlScreenStateBadge(c *ui.Context, s vel.ScheduleReading, why bool) {
	label, tone, detail := scheduleBadge(s)
	b := webBadge(c, label, tone)
	if why {
		detail = cmp.Or(detail, scheduleReasonText(s, false))
	}
	if detail != "" {
		b.Tooltip(detail)
	}
}

func vlScreenNextCell(c *ui.Context, p *palette, s vel.ScheduleReading, now time.Time) {
	if s.NextRun == nil {
		pgScreenText(c, "—", p.Text3)
		return
	}
	pgScreenText(c, vlScreenNextRun(s, now), p.Text).Tooltip(vlScreenNextTip(s))
	pgScreenSub(c, p, localTime(*s.NextRun))
}

const vlScreenDefaultTTL = "The schedule sets no retention, so the Velero server’s default applies (30 days unless it was changed)."

func vlScreenKeptCol(k pgScreenCol) pgScreenCol {
	k.title, k.tip = "Kept for", "The schedule’s setting: how long Velero keeps each run (spec.template.ttl)."
	return k
}

func vlScreenKept(c *ui.Context, p *palette, s vel.ScheduleReading) {
	if s.TTL == "" {
		pgScreenText(c, "server default", p.Text2).Tooltip(vlScreenDefaultTTL)
		return
	}
	pgScreenText(c, retentionText(s.TTL), p.Text)
}

// vlScreenKeptLine is vlScreenKept as a line under where the runs are stored,
// for a narrow table.
func vlScreenKeptLine(c *ui.Context, p *palette, s vel.ScheduleReading) {
	if s.TTL == "" {
		pgScreenSub(c, p, "kept for the server’s default").Tooltip(vlScreenDefaultTTL)
		return
	}
	pgScreenSub(c, p, "kept for "+retentionText(s.TTL))
}
