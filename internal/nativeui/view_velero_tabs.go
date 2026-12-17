package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
)

// The tabs only a Velero object's page has: the runs, restores or backups it
// relates to, and a run's contents, log and volumes.

// vlObjWide is the width the web UI's tables show every column at, less its
// sidebar. Below it they fold the secondary columns into the cell they qualify.
const vlObjWide = 1040

// vlObjFlow is a tab as one virtual list: its notices, and the rows of its
// tables, of which a run can have thousands.
type vlObjFlow struct {
	p     *palette
	items []vlObjItem
}

type vlObjItem struct {
	key  string
	top  float32 // space above
	draw func(c *ui.Context)
}

func (f *vlObjFlow) add(key string, draw func(c *ui.Context)) {
	f.items = append(f.items, vlObjItem{key: key, top: 12, draw: draw})
}

func (f *vlObjFlow) text(key, s string) {
	f.add(key, func(c *ui.Context) { pgHASmall(c, s, f.p.Text2).FontSize(14).Selectable() })
}

func (f *vlObjFlow) note(key, s string) {
	f.add(key, func(c *ui.Context) { pgHASmall(c, s, f.p.Text2).Selectable() })
}

func (f *vlObjFlow) notice(key string, lines ...string) {
	if len(lines) == 0 {
		return
	}
	f.add(key, func(c *ui.Context) {
		pgScreenNotice(c, f.p, func() {
			for i, l := range lines {
				ui.Text(c.Key(i), l).FontSize(14).TextColor(f.p.Text2).Wrap().MinWidth(0).Selectable()
			}
		})
	})
}

type vlObjTable struct {
	key, title, sub string
	empty, foot     string
	cols            []pgScreenCol
	rows            int
	rowKey          func(i int) string
	open            func(i int) // nil for rows that lead nowhere
	cells           func(c *ui.Context, i int) []func()
}

func (f *vlObjFlow) table(t vlObjTable) {
	p := f.p
	if t.title != "" || t.sub != "" {
		f.add(t.key+"/title", func(c *ui.Context) {
			ui.Column(c).Gap(2).MinWidth(0).PaddingTop(4).Children(func() {
				if t.title != "" {
					ui.Text(c, t.title).FontSize(14).FontWeight(600).TextColor(p.Text).Wrap().MinWidth(0)
				}
				if t.sub != "" {
					pgScreenSub(c, p, t.sub)
				}
			})
		})
	}
	first := float32(cond(t.title != "" || t.sub != "", 8, 12))
	if t.rows == 0 {
		f.items = append(f.items, vlObjItem{t.key + "/empty", first, func(c *ui.Context) {
			ui.Box(c).Padding(18, 16).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
				ui.Text(c, t.empty).FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0).Selectable()
			})
		}})
	} else {
		f.items = append(f.items, vlObjItem{t.key + "/head", first, func(c *ui.Context) {
			ui.Row(c).BorderWidth(1).BorderColor(p.Border).Radius(12, 12, 0, 0).Background(p.Elevated).Children(func() {
				for i, k := range t.cols {
					k.size(ui.Box(c.Key(i))).Padding(9, 12).Children(func() {
						ui.Text(c, strings.ToUpper(k.title)).FontSize(11).FontWeight(500).LetterSpacing(0.3).TextColor(p.Text3).Wrap()
					})
				}
			})
		}})
		for i := range t.rows {
			f.items = append(f.items, vlObjItem{t.key + "/" + t.rowKey(i), 0, func(c *ui.Context) { t.row(c, p, i) }})
		}
	}
	if t.foot != "" {
		f.items = append(f.items, vlObjItem{t.key + "/foot", 8, func(c *ui.Context) { pgScreenSub(c, p, t.foot) }})
	}
}

func (t vlObjTable) row(c *ui.Context, p *palette, i int) {
	var e ui.Element
	if t.open != nil {
		e = ui.ButtonBase(c).Label("Open " + t.rowKey(i)).Row().Justify(ui.Start).Cursor(ui.CursorPointer)
	} else {
		e = ui.Row(c)
	}
	e.AlignItems(ui.Start).BorderWidth(0, 1, 1, 1).BorderColor(p.Border).Background(cond(t.open != nil && e.Hovered(), p.Elevated, p.Surface))
	if i == t.rows-1 {
		e.Radius(0, 0, 12, 12)
	}
	e.Children(func() {
		cells := t.cells(c, i)
		for j, k := range t.cols {
			k.size(ui.Column(c.Key(j))).Padding(10, 12).Gap(2).AlignItems(ui.Start).Children(cells[j])
		}
	})
	if t.open != nil && e.Clicked() {
		t.open(i)
	}
}

// veleroTab draws one of the page's own tabs, and says whether the open tab is
// one.
func (a *App) veleroTabBody(c *ui.Context, p *palette, d *detailState) bool {
	if _, ok := veleroTabLabels[d.tab]; !ok || !isVeleroDetail(d.item) {
		return false
	}
	o := a.veleroObj(d)
	f := &vlObjFlow{p: p}
	box := ui.Column(c.Key("velero-tab")).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch)
	o.width = box.LayoutBounds().W
	last := o.width
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != last {
			c.Invalidate()
		}
	})
	switch d.tab {
	case tabVeleroRuns:
		a.veleroRunsTab(f, d, o)
	case tabVeleroRestores:
		a.veleroRestoresTab(f, d, o)
	case tabVeleroBackups:
		a.veleroBackupsTab(f, d, o)
	case tabVeleroContents:
		a.veleroContentsTab(f, d, o)
	case tabVeleroLog:
		a.veleroLogTab(f, d, o)
	case tabVeleroVolumes:
		a.veleroVolumesTab(f, d, o)
	}
	o.rows.Key = func(i int) any { return f.items[i].key }
	box.Children(func() {
		ui.List(c.Key(d.tab), &o.rows, len(f.items), func(i int) {
			it := f.items[i]
			ui.Column(c).Padding(it.top, 16, cond[float32](i == len(f.items)-1, 16, 0), 16).MinWidth(0).AlignItems(ui.Stretch).Children(func() { it.draw(c) })
		}).Grow(1).Basis(0).MinHeight(0)
	})
	return true
}

func (o *vlObject) wide() bool { return o.width == 0 || o.width >= vlObjWide }

// --- Cells ---

func vlObjName(c *ui.Context, p *palette, name string, manual bool) {
	ui.Text(c, name).Font(fontMono).FontSize(13).TextColor(p.Text).SingleLine().TruncateMiddle().MinWidth(0).MaxWidthPercent(100).Tooltip(name)
	if manual {
		pgScreenSub(c.Key("manual"), p, "manual").TextColor(p.Text2).Tooltip(vlObjManualTip)
	}
}

// vlObjOutcome is a run's outcome and why; a narrow table also says its errors
// and warnings, when there are some.
func vlObjOutcome(c *ui.Context, p *palette, r velerosvc.RunRow, counts bool) {
	webBadge(c, veleroLabel(r.Phase), runPhaseTone(r.Phase))
	if r.Reason != "" && veleroFailedPhases[r.Phase] {
		outright := r.Phase == "Failed" || r.Phase == "FailedValidation"
		pgHASmall(c.Key("why"), orDefault(veleroPlainReason(r.Reason), r.Reason), cond(outright, p.Error, p.Warning)).MaxLines(2).Tooltip(r.Reason)
	}
	if counts && r.Errors+r.Warnings > 0 {
		var spans []ui.Span
		if r.Errors > 0 {
			spans = append(spans, ui.Span{Text: plural(int(r.Errors), "error", "errors") + cond(r.Warnings > 0, " · ", ""), Color: p.Error})
		}
		if r.Warnings > 0 {
			spans = append(spans, ui.Span{Text: plural(int(r.Warnings), "warning", "warnings"), Color: p.Warning})
		}
		ui.RichText(c.Key("counts"), spans...).FontSize(12)
	}
}

func vlObjCounts(c *ui.Context, p *palette, r velerosvc.RunRow) {
	ui.RichText(c, ui.Span{Text: fmt.Sprint(r.Errors), Color: cond(r.Errors > 0, p.Error, p.Text3)}, ui.Span{Text: " · ", Color: p.Text3},
		ui.Span{Text: fmt.Sprint(r.Warnings), Color: cond(r.Warnings > 0, p.Warning, p.Text3)}).FontSize(14)
}

func vlObjSince(c *ui.Context, p *palette, iso, missing string, now time.Time) {
	if iso == "" {
		pgScreenText(c, missing, p.Text3)
		return
	}
	pgScreenText(c, agoText(iso, now), p.Text).Tooltip(vlObjLocal(iso))
}

func vlObjExpires(iso string, now time.Time) (text, tip string) {
	switch {
	case iso == "":
		return "—", ""
	case vlObjExpired(iso, now):
		return "expired", vlObjLocal(iso) + " · eligible for garbage collection"
	}
	return vlObjMoment(iso, now), vlObjLocal(iso)
}

func vlObjItems(r velerosvc.RunRow) string {
	if r.ItemsTotal == nil || *r.ItemsTotal == 0 {
		return ""
	}
	done := int64(0)
	if r.ItemsDone != nil {
		done = *r.ItemsDone
	}
	return fmt.Sprintf("%d / %d", done, *r.ItemsTotal)
}

// vlObjStarted is when a run started; a narrow table also says what its other
// columns would.
func vlObjStarted(c *ui.Context, p *palette, r velerosvc.RunRow, folded, backup bool, now time.Time) {
	vlObjSince(c, p, r.Started, "not started", now)
	if !folded {
		return
	}
	var extra []string
	if took := vlObjTook(r.Started, r.Completed); took != "" {
		extra = append(extra, "took "+took)
	}
	if items := vlObjItems(r); backup && items != "" {
		extra = append(extra, items+" items")
	}
	if len(extra) > 0 {
		pgScreenSub(c.Key("took"), p, strings.Join(extra, " · "))
	}
	if backup && r.Expiration != "" {
		text, tip := vlObjExpires(r.Expiration, now)
		pgScreenSub(c.Key("expires"), p, cond(text == "expired", "", "expires ")+text).Tooltip(tip)
	}
}

// --- Lists ---

func (a *App) vlObjSegments(f *vlObjFlow, o *vlObject, all, failed string, any bool) {
	f.add("segments", func(c *ui.Context) {
		only := o.view == 1
		ui.Row(c).Children(func() { veleroFailedFilter(c, f.p, all, failed, any, &only) })
		o.view = cond(only, 1, 0)
	})
}

func (a *App) veleroRunsTab(f *vlObjFlow, d *detailState, o *vlObject) {
	p, q, now := f.p, &o.runs, time.Now()
	failed := vlObjFailed(q.data.Runs)
	a.vlObjSegments(f, o, vlObjBounded(len(q.data.Runs), q), vlObjBounded(len(failed), q), len(failed) > 0)
	f.notice("notes", vlObjRunsNotes(q, "backups")...)
	rows := cond(o.view == 1, failed, q.data.Runs)
	wide := o.wide()
	cols := []pgScreenCol{{title: "Run", share: 1}, {title: "Outcome", width: 190}, {title: "Started", width: cond[float32](wide, 120, 190)}}
	if wide {
		cols = append(cols, pgScreenCol{title: "Took", width: 90}, pgScreenCol{title: "Items", width: 110}, pgScreenCol{title: "Errors · warnings", width: 150}, pgScreenCol{title: "Expires", width: 100})
	}
	f.table(vlObjTable{key: "runs", cols: cols, rows: len(rows),
		empty:  vlObjRunsEmpty(q, "backups", cond(o.view == 1, "No failed runs among those Velero keeps", "No runs kept")),
		foot:   "This schedule’s backups that Velero still keeps (by the velero.io/schedule-name label).",
		rowKey: func(i int) string { return "Backup " + rows[i].Name },
		open:   func(i int) { a.openRef("Backup", veleroGroup, rows[i].Namespace, rows[i].Name) },
		cells: func(c *ui.Context, i int) []func() {
			r := rows[i]
			cells := []func(){
				func() { vlObjName(c, p, r.Name, r.Manual) },
				func() { vlObjOutcome(c, p, r, !wide) },
				func() { vlObjStarted(c, p, r, !wide, true, now) },
			}
			if !wide {
				return cells
			}
			return append(cells,
				func() { pgScreenText(c, orDefault(vlObjTook(r.Started, r.Completed), "—"), p.Text) },
				func() { pgScreenText(c, orDefault(vlObjItems(r), "—"), p.Text) },
				func() { vlObjCounts(c, p, r) },
				func() {
					text, tip := vlObjExpires(r.Expiration, now)
					pgScreenText(c, text, cond(text == "expired" || text == "—", p.Text3, p.Text)).Tooltip(tip)
				})
		},
	})
}

func (a *App) veleroRestoresTab(f *vlObjFlow, d *detailState, o *vlObject) {
	p, q, now := f.p, &o.runs, time.Now()
	f.notice("notes", vlObjRunsNotes(q, "restores")...)
	rows, wide := q.data.Runs, o.wide()
	cols := []pgScreenCol{{title: "Restore", share: 1}, {title: "Outcome", width: 190}, {title: "Into", width: cond[float32](wide, 220, 160)}, {title: "Started", width: 120}}
	if wide {
		cols = append(cols, pgScreenCol{title: "Took", width: 90}, pgScreenCol{title: "Errors · warnings", width: 150})
	}
	f.table(vlObjTable{key: "restores", title: "Restores from this backup", sub: "Restores made from this backup that Velero still keeps", cols: cols, rows: len(rows),
		empty:  vlObjRunsEmpty(q, "restores", "No restores from this backup"),
		rowKey: func(i int) string { return "Restore " + rows[i].Name },
		open:   func(i int) { a.openRef("Restore", veleroGroup, rows[i].Namespace, rows[i].Name) },
		cells: func(c *ui.Context, i int) []func() {
			r := rows[i]
			cells := []func(){
				func() { vlObjName(c, p, r.Name, false) },
				func() { vlObjOutcome(c, p, r, !wide) },
				func() {
					if r.Phase == "FailedValidation" {
						pgScreenText(c, "Nothing — rejected", p.Text2)
						return
					}
					into := vlObjInto(r)
					pgScreenText(c, into, p.Text).MaxLines(2).Tooltip(into)
				},
				func() { vlObjStarted(c, p, r, !wide, false, now) },
			}
			if !wide {
				return cells
			}
			return append(cells,
				func() { pgScreenText(c, orDefault(vlObjTook(r.Started, r.Completed), "—"), p.Text) },
				func() { vlObjCounts(c, p, r) })
		},
	})
}

func (a *App) veleroBackupsTab(f *vlObjFlow, d *detailState, o *vlObject) {
	p, q, s, now := f.p, &o.stored, o.stored.data, time.Now()
	failed := vlObjStoredFailed(s)
	a.vlObjSegments(f, o, fmt.Sprint(vlObjStoredTotal(s)), fmt.Sprintf("%d%s", failed, cond(s.Truncated, " shown", "")), failed > 0)
	if q.err != nil && q.ok {
		f.notice("stale", "The last refresh failed ("+q.err.Error()+"); what is shown is from before it.")
	}
	rows := s.Backups
	if o.view == 1 {
		rows = nil
		for _, b := range s.Backups {
			if veleroFailedPhases[b.Phase] {
				rows = append(rows, b)
			}
		}
	}
	t := vlObjTable{key: "backups", title: "Backups targeting this location", rows: len(rows),
		cols:   []pgScreenCol{{title: "Backup", share: 1}, {title: "Outcome", width: 180}, {title: "Finished", width: 150}, {title: "Expires", width: 140}},
		foot:   "Counted from the Backup objects that name this location, not from what is in the bucket.",
		rowKey: func(i int) string { return "Backup " + rows[i].Name },
		open:   func(i int) { a.openRef("Backup", veleroGroup, rows[i].Namespace, rows[i].Name) },
		cells: func(c *ui.Context, i int) []func() {
			b := rows[i]
			return []func(){
				func() { vlObjName(c, p, b.Name, b.Manual) },
				func() { webBadge(c, veleroLabel(b.Phase), runPhaseTone(b.Phase)) },
				func() { vlObjSince(c, p, b.Completed, "—", now) },
				func() {
					text, tip := vlObjExpires(b.Expiration, now)
					pgScreenText(c, text, cond(text == "expired" || text == "—", p.Text3, p.Text)).Tooltip(tip)
				},
			}
		},
	}
	if q.ok {
		t.sub = fmt.Sprintf("%d · %d completed · %d expired · %d failed%s", vlObjStoredTotal(s), s.Restorable, s.Expired, failed,
			cond(s.Truncated, fmt.Sprintf(" among the newest %d", len(s.Backups)), ""))
	}
	if s.Truncated {
		t.foot = fmt.Sprintf("The newest %d of %d.", len(s.Backups), s.Stored)
	}
	switch {
	case !q.ok && q.err != nil:
		t.empty = "Backups could not be read: " + q.err.Error()
	case !q.ok:
		t.empty = "Loading backups…"
	case o.view == 0:
		t.empty = "No backups name this location."
	case s.Truncated:
		t.empty = fmt.Sprintf("No failed backups among the newest %d at this location.", len(s.Backups))
	default:
		t.empty = "No failed backups name this location."
	}
	f.table(t)
}

// vlObjArtifactError is a read of a run's files that failed, with the way to
// try again: a file Velero has not written yet may be there later.
func (a *App) vlObjArtifactError(f *vlObjFlow, key string, err error, hasData bool, retry func()) {
	if err == nil {
		return
	}
	p := f.p
	f.add(key, func(c *ui.Context) {
		pgScreenNotice(c, p, func() {
			if hasData {
				ui.Text(c.Key("stale"), "The last refresh failed; the previous result is shown below.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, err.Error()).FontSize(14).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
				if a.settingsButton(c.Key("retry"), "Retry", setSecondary, false) {
					retry()
				}
			})
		})
	})
}

func vlObjTabHeading(c *ui.Context, a *App, p *palette, title, button string, busy bool, press func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingTop(4).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1).MinWidth(0)
		if a.settingsButton(c.Key("refresh"), button, setSecondary, busy) {
			press()
		}
	})
}
