package nativeui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

const vlScreenViaDefault = "The schedule names no location, so its backups go to the installation’s default."

// ---- Schedules

func (a *App) vlScreenSchedules(c *ui.Context, p *palette) {
	v := a.velero
	scheds, wide, now := v.schedules(), v.wide(), time.Now()
	zone := vlScreenZone(scheds)
	a.vlScreenUnreadNotice(c, p, "schedules", "backups")

	cols := []pgScreenCol{{title: "Schedule", share: 24}, {title: "State", share: 17}, {title: "Next run", share: 16}, {title: "Last run", share: 23}, {title: "Stored in", share: 20}}
	if wide {
		cols = []pgScreenCol{{title: "Schedule", share: 18}, {title: "Runs" + cond(zone != "", " ("+zone+")", ""), share: 15}, {title: "State", share: 12},
			{title: "Next run", share: 12}, {title: "Last run", share: 17}, {title: "Stored in", share: 15}, vlScreenKeptCol(pgScreenCol{share: 11})}
	}
	rows := make([]pgScreenRow, len(scheds))
	for i, s := range scheds {
		rows[i] = a.vlScreenRow("Schedule", s.Namespace, s.Name)
		cells := []func(){func() {
			a.vlScreenNameCell(c, p, s.Name, s.Namespace)
			if !wide {
				vlScreenCadence(c, p, s, zone, true)
			}
		}}
		if wide {
			cells = append(cells, func() { vlScreenCadence(c, p, s, zone, false) })
		}
		cells = append(cells,
			func() { vlScreenStateBadge(c, s, true) },
			func() { vlScreenNextCell(c, p, s, now) },
			func() { a.vlScreenLastRun(c, p, s) },
			func() {
				if s.Location.Name == "" {
					pgScreenText(c, cond(s.Location.ViaDefault, "Unresolved", ""), p.Text3)
				} else {
					vlScreenName(c, p, s.Location.Name)
				}
				if s.Location.ViaDefault {
					pgScreenSub(c, p, "the default; not set on the schedule").Tooltip(vlScreenViaDefault)
				}
				if !wide {
					vlScreenKeptLine(c, p, s)
				}
			})
		if wide {
			cells = append(cells, func() { vlScreenKept(c, p, s) })
		}
		rows[i].cells = cells
	}
	vlScreenSubtitle(c, p, plural(len(scheds), "schedule", "schedules"))
	pgScreenSection(c.Key("table"), p, "", pgCoverageEmpty(covOf(v.data.Coverage, "schedules"), "Velero schedules"), "", cond[float32](wide, 940, 600), cols, rows)
}

func vlScreenSubtitle(c *ui.Context, p *palette, text string) {
	ui.Text(c.Key("subtitle"), text).FontSize(12).TextColor(p.Text3).Shrink(0).MarginBottom(-6)
}

// vlScreenCadence is when a schedule runs: in words over its cron, or the
// cron alone where Radar has no words for it. The zone is said per schedule
// only where they don't share a certain one.
func vlScreenCadence(c *ui.Context, p *palette, s vel.ScheduleReading, zone string, under bool) {
	words := cadenceText(s.Cron)
	switch {
	case under:
		t := pgScreenSub(c, p, orDefault(words, s.Cron)+cond(zone != "", " ("+zone+")", ""))
		if words == "" {
			t.Font(fontMono)
		}
	case words != "":
		pgScreenText(c, words, p.Text)
	default:
		pgScreenText(c, s.Cron, p.Text).Font(fontMono)
	}
	if words != "" {
		pgScreenSub(c, p, s.Cron).Font(fontMono)
	}
	if zone == "" {
		src := vlScreenZoneSources[string(s.Zone.Source)]
		ui.Text(c, s.Zone.Name+" — "+orDefault(src[0], string(s.Zone.Source))).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Tooltip(src[1])
	}
}

// vlScreenLastRun is the newest run Velero keeps, with the newest success
// when that run wasn't one; when the runs are not kept or not read, when
// Velero last submitted one.
func (a *App) vlScreenLastRun(c *ui.Context, p *palette, s vel.ScheduleReading) {
	unread := s.Runs.Read == vel.RunsReadUnknown
	run := s.Runs.Newest
	if unread || run == nil {
		switch {
		case s.LastSubmitted != nil:
			pgScreenText(c, "submitted "+vlScreenAgo(*s.LastSubmitted), p.Text).Tooltip(localTime(*s.LastSubmitted))
			if unread {
				pgScreenSub(c, p, vlScreenRunsUnknown)
			} else {
				pgScreenSub(c, p, "None kept").Tooltip(vlScreenNoneKept)
			}
		case unread:
			pgScreenText(c, vlScreenRunsUnknown, p.Text3)
		default:
			pgScreenText(c, "Never", p.Text3)
		}
		return
	}
	b := ui.ButtonBase(c.Key("run")).Label("Open backup " + run.Name).Row().GapX(8).GapY(2).Wrap().Justify(ui.Start).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
	b.Children(func() {
		webBadge(c, runPhaseLabel(run.Phase), runPhaseTone(run.Phase))
		t := small(c, vlScreenAgo(run.RanAt), p.Text3).Tooltip(localTime(run.RanAt))
		if b.Hovered() {
			t.Underline().UnderlineOffset(2)
		}
		if run.Manual {
			small(c, vlScreenManual, p.Text2).Tooltip(vlScreenManualTitle)
		}
	})
	if b.Clicked() {
		a.openRef("Backup", veleroGroup, s.Namespace, run.Name)
	}
	switch ok := s.Runs.NewestCompleted; {
	case ok == nil:
		pgScreenSub(c, p, "no success kept")
	case ok.Name != run.Name:
		pgScreenSub(c, p, "last success "+vlScreenAgo(runTime(*ok))+cond(ok.Manual, ", "+vlScreenManual, "")).Tooltip(localTime(runTime(*ok)))
	}
}

// ---- Storage locations

func (a *App) vlScreenLocations(c *ui.Context, p *palette) {
	v := a.velero
	locs, wide := v.locations(), v.wide()
	a.vlScreenUnreadNotice(c, p, "backupStorageLocations", "backups", "schedules")

	cols := []pgScreenCol{{title: "Location", share: 22}, {title: "Availability", share: 17}, {title: "Last validation", share: 18}, {title: "Backups", share: 20}, {title: "Schedules", share: 23}}
	if wide {
		cols = []pgScreenCol{{title: "Location", share: 18}, {title: "Availability", share: 14}, {title: "Last validation", share: 15}, {title: "Backups", share: 10},
			{title: "Completed", tip: "Completed and not yet expired. Velero restores only from an available location.", share: 11}, {title: "Expired", share: 9}, {title: "Schedules writing here", share: 23}}
	}
	rows := make([]pgScreenRow, len(locs))
	for i, l := range locs {
		rows[i] = a.vlScreenRow("BackupStorageLocation", l.Namespace, l.Name)
		count := func(n func(*vel.LocationBackups) int) {
			if l.Backups == nil {
				pgScreenText(c, vlScreenRunsUnknown, p.Text3)
				return
			}
			pgScreenText(c, fmt.Sprint(n(l.Backups)), p.Text)
		}
		notRestorable := func() {
			if l.Phase == "Unavailable" && l.Backups != nil && l.Backups.CompletedNotExpired > 0 {
				small(c, "not restorable", p.Error).Tooltip("Velero refuses a restore from an unavailable location, so none of these can be restored until it is available again.")
			}
		}
		cells := []func(){
			func() { a.vlScreenLocationCell(c, p, l) },
			func() { vlScreenAvailability(c, p, l) },
			func() { vlScreenValidation(c, p, l) },
		}
		if wide {
			cells = append(cells,
				func() { count(func(b *vel.LocationBackups) int { return b.Targeting }) },
				func() { count(func(b *vel.LocationBackups) int { return b.CompletedNotExpired }); notRestorable() },
				func() { count(func(b *vel.LocationBackups) int { return b.Expired }) })
		} else {
			cells = append(cells, func() {
				if l.Backups == nil {
					pgScreenText(c, vlScreenRunsUnknown, p.Text3)
					return
				}
				pgScreenText(c, plural(l.Backups.Targeting, "backup", "backups"), p.Text)
				pgScreenSub(c, p, fmt.Sprintf("%d completed · %d expired", l.Backups.CompletedNotExpired, l.Backups.Expired))
				notRestorable()
			})
		}
		rows[i].cells = append(cells, func() { a.vlScreenWriters(c, p, l) })
	}
	vlScreenSubtitle(c, p, plural(len(locs), "location", "locations"))
	pgScreenSection(c.Key("table"), p, "", pgCoverageEmpty(covOf(v.data.Coverage, "backupStorageLocations"), "Velero storage locations"), "", cond[float32](wide, 940, 600), cols, rows)
}

func (a *App) vlScreenLocationCell(c *ui.Context, p *palette, l vel.LocationReading) {
	vlScreenName(c, p, l.Name)
	if text, tip := vlScreenDefault(l); text != "" {
		pgScreenSub(c, p, text).Tooltip(tip)
	}
	if len(a.velero.data.Installations) > 1 {
		pgScreenSub(c, p, l.Namespace)
	}
	if b := bucketText(l); b != "" {
		pgScreenSub(c, p, b)
	}
	if l.AccessMode == "ReadOnly" {
		pgScreenSub(c, p, "read-only").Tooltip("Velero restores from this location but writes no new backups to it.")
	}
}

func bucketText(l vel.LocationReading) string {
	if l.Provider == "" || l.Bucket == "" {
		return l.Provider + l.Bucket
	}
	return l.Provider + " · " + l.Bucket
}

// vlScreenAvailability is whether a location can be used, and under it why
// not in plain words; Velero's own text on hover.
func vlScreenAvailability(c *ui.Context, p *palette, l vel.LocationReading) {
	tone := cond(l.Phase == "Available", ToneHealthy, cond(l.Phase == "Unavailable", ToneUnhealthy, ToneNeutral))
	b := webBadge(c, veleroLabel(l.Phase), tone)
	if l.Message != "" {
		b.Tooltip(l.Message)
	}
	if plain := veleroPlainReason(l.Message); plain != "" && l.Phase == "Unavailable" {
		smallLines(c, plain, p.Error).Tooltip(l.Message)
	}
}

// vlScreenValidation is when Velero last tried the location, whether or not
// it passed.
func vlScreenValidation(c *ui.Context, p *palette, l vel.LocationReading) {
	switch {
	case l.LastValidation == nil:
		pgScreenText(c, "Not validated yet", p.Text3)
	case l.Phase == "Unavailable":
		ui.RichText(c, ui.Span{Text: "Last checked " + vlScreenAgo(*l.LastValidation) + " — "}, ui.Span{Text: "failed", Color: p.Error}).
			FontSize(14).TextColor(p.Text).Wrap().MinWidth(0).Tooltip(localTime(*l.LastValidation))
	default:
		pgScreenText(c, vlScreenAgo(*l.LastValidation), p.Text).Tooltip(localTime(*l.LastValidation))
	}
	if l.ValidationOverdue {
		b := webBadge(c, "overdue", ToneDegraded)
		if why := locationReasonText(l); why != "" {
			b.Tooltip(why)
		}
	}
	// The usual frequency is in the overdue badge's tooltip; only an unusual
	// one is worth a line.
	if l.Frequency == nil {
		pgScreenSub(c, p, "frequency unknown")
	} else if l.Frequency.Disabled {
		pgScreenSub(c, p, "validation disabled")
	}
}

// vlScreenWriters are the schedules writing to a location. A row grows with
// every one listed, so long lists fold.
func (a *App) vlScreenWriters(c *ui.Context, p *palette, l vel.LocationReading) {
	const few = 3
	switch {
	case l.Schedules == nil:
		pgScreenText(c, "Unknown — no access to schedules", p.Text3)
		return
	case len(l.Schedules) == 0:
		pgScreenText(c, "None", p.Text3)
		return
	}
	key := "writers:" + l.Namespace + "/" + l.Name
	all := a.velero.open[key]
	shown := l.Schedules
	if !all {
		shown = shown[:min(len(shown), few)]
	}
	for _, s := range shown {
		ui.Row(c.Key(s.Name)).GapX(6).Wrap().AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Children(func() {
			if vlScreenLink(c, p, s.Name, 14).Font(fontMono).MaxWidthPercent(100).Tooltip(s.Name).Clicked() {
				a.openRef("Schedule", veleroGroup, l.Namespace, s.Name)
			}
			if s.ViaDefault {
				small(c, "(as the default)", p.Text3).Tooltip(vlScreenViaDefault)
			}
		})
	}
	if len(l.Schedules) > few {
		label := cond(all, "Show fewer", fmt.Sprintf("and %d more", len(l.Schedules)-len(shown)))
		if vlScreenLink(c.Key("fold"), p, label, 12).FontWeight(500).Clicked() {
			a.velero.open[key] = !all
		}
	}
}

// ---- Backups and Restores

func (a *App) vlScreenRuns(c *ui.Context, p *palette, r *veleroRunList) {
	backups := r.plural == "backups"
	rows, all, failed := r.shown()
	a.vlScreenRunsBar(c, p, r, all, failed)
	if notes := vlScreenRunsNotes(r); len(notes) > 0 {
		pgScreenNotice(c.Key("notes"), p, func() {
			for _, n := range notes {
				ui.Text(c, n).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
			}
		})
	}
	footer, filtered := "", cond(r.failedOnly, "No failed "+r.plural, "No "+r.plural+" match")
	cols, cells := a.vlScreenRestoreTable(c, p)
	minWidth := cond[float32](a.velero.wide(), 940, 560)
	if backups {
		cols, cells = a.vlScreenBackupTable(c, p)
		footer = "Failed counts runs that failed, partially failed or were rejected. Expired backups are eligible for garbage collection."
	}
	table := make([]pgScreenRow, min(len(rows), r.limit))
	for i, run := range rows[:len(table)] {
		table[i] = a.vlScreenRow(cond(backups, "Backup", "Restore"), run.Namespace, run.Name)
		table[i].key = orDefault(run.UID, table[i].key)
		table[i].cells = cells(run)
	}
	pgScreenSection(c.Key("table"), p, "", vlScreenRunsEmpty(r, filtered), "", minWidth, cols, table)
	ui.Row(c.Key("foot")).GapX(12).GapY(4).Wrap().MinWidth(0).MarginTop(-8).Children(func() {
		if rest := len(rows) - len(table); rest > 0 {
			if vlScreenLink(c, p, fmt.Sprintf("Show %d more of %d", min(veleroRunPage, rest), rest), 12).Clicked() {
				r.limit += veleroRunPage
			}
		}
		if footer != "" {
			smallLines(c, footer, p.Text3)
		}
	})
}

func (a *App) vlScreenRunsBar(c *ui.Context, p *palette, r *veleroRunList, all, failed int) {
	ui.Row(c.Key("bar")).GapX(12).GapY(8).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
		veleroFailedFilter(c.Key("segments"), p, vlScreenBounded(all, r), vlScreenBounded(failed, r), failed > 0, &r.failedOnly)
		ui.Box(c.Key("search")).Width(240).Children(func() {
			field.SearchBar(c, &r.query, field.SearchBarProps{Placeholder: "Search " + r.plural, Size: theme.Small})
		})
		ui.Box(c.Key("space")).Grow(1)
		kind := cond(r.plural == "backups", "Backup", "Restore")
		item, ok := a.catalog.ForRef(kind, veleroGroup)
		if !ok {
			return
		}
		label := "Create " + strings.ToLower(kind)
		b := ui.ButtonBase(c.Key("create")).Label(label).Row().Gap(6).Padding(6, 10).Radius(6).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).Cursor(ui.CursorPointer)
		b.Background(cond(b.Hovered(), p.Hover, p.Surface))
		b.Children(func() {
			ui.Icon(c, lucide.Plus()).FontSize(14).TextColor(p.Text)
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
		})
		if b.Clicked() {
			a.startCreateWith(item, vlScreenDraft(item, a.velero))
		}
	})
}

var vlScreenDraftNS = regexp.MustCompile(`(?m)^  namespace: .*$`)

// vlScreenDraft starts a run in the installation the screen shows; with
// several in view, the user has to say which.
func vlScreenDraft(item KindItem, v *veleroView) string {
	ns := v.installation
	if ns == "" && len(v.data.Installations) == 1 {
		ns = v.data.Installations[0].Namespace
	}
	return vlScreenDraftNS.ReplaceAllLiteralString(skeletonYAML(item), "  namespace: "+orDefault(ns, "<velero-installation-namespace>"))
}

func (a *App) vlScreenBackupTable(c *ui.Context, p *palette) ([]pgScreenCol, func(velerosvc.RunRow) []func()) {
	wide, locs := a.velero.wide(), a.velero.data.Locations
	cols := []pgScreenCol{{title: "Backup", share: 1}, {title: "Outcome", width: 180}, {title: "Started", width: 190}}
	if wide {
		cols = []pgScreenCol{{title: "Backup", share: 1}, {title: "Outcome", width: 160}, {title: "Started", width: 100}, {title: "Took", width: 80}, {title: "Items", width: 90},
			{title: "Errors · warnings", width: 100}, {title: "Stored in", width: 140}, {title: "Expires", width: 85}}
	}
	return cols, func(r velerosvc.RunRow) []func() {
		stored, state := vlScreenStoredIn(r, locs)
		cells := []func(){
			func() {
				vlScreenName(c, p, r.Name).TruncateMiddle()
				runs := []pgHARun{pgFaint(cond(r.Schedule != "", "schedule "+r.Schedule, "On demand"))}
				if r.Manual {
					runs = append(runs, pgHARun{Text: " · " + vlScreenManual, Shade: shadeFaint, Tip: vlScreenManualTitle})
				}
				a.pgHADrawLine(c.Key("from"), p, pgHALine{Small: true, Runs: runs})
			},
			func() { vlScreenOutcome(c, p, r, !wide) },
		}
		if !wide {
			return append(cells, func() {
				vlScreenWhen(c, p, r)
				var extra []string
				if took := vlScreenTook(r); took != "" {
					extra = append(extra, "took "+took)
				}
				if n := vlScreenItems(r); n != "" {
					extra = append(extra, n+" items")
				}
				if len(extra) > 0 {
					pgScreenSub(c, p, strings.Join(extra, " · "))
				}
				pgScreenSub(c, p, cond(stored == "", state, "in "+stored+cond(state != "", " · "+state, "")))
				if r.Expiration != "" {
					vlScreenExpires(c, p, r.Expiration, true)
				}
			})
		}
		return append(cells,
			func() { vlScreenWhen(c, p, r) },
			func() { pgScreenText(c, orDefault(vlScreenTook(r), "—"), p.Text) },
			func() { pgScreenText(c, orDefault(vlScreenItems(r), "—"), p.Text) },
			func() { vlScreenCounts(c, p, r) },
			func() {
				if stored == "" {
					pgScreenText(c, state, p.Text3)
					return
				}
				vlScreenName(c, p, stored)
				if state != "" {
					pgScreenSub(c, p, state)
				}
			},
			func() { vlScreenExpires(c, p, r.Expiration, false) })
	}
}

func (a *App) vlScreenRestoreTable(c *ui.Context, p *palette) ([]pgScreenCol, func(velerosvc.RunRow) []func()) {
	wide := a.velero.wide()
	cols := []pgScreenCol{{title: "Restore", share: 1}, {title: "Outcome", width: 170}, {title: "Into", width: 150}, {title: "Started", width: 120}}
	if wide {
		cols = []pgScreenCol{{title: "Restore", share: 1}, {title: "Outcome", width: 170}, {title: "From backup", share: 1}, {title: "Into", width: 170}, {title: "Started", width: 100},
			{title: "Took", width: 80}, {title: "Errors · warnings", width: 100}}
	}
	return cols, func(r velerosvc.RunRow) []func() {
		from := func(size float32) {
			switch {
			case r.BackupName != "":
				if vlScreenLink(c.Key("backup"), p, r.BackupName, size).Font(fontMono).TruncateMiddle().MaxWidthPercent(100).Tooltip(r.BackupName).Clicked() {
					a.openRef("Backup", veleroGroup, r.Namespace, r.BackupName)
				}
			case r.ScheduleName != "":
				ui.Text(c, "newest of "+r.ScheduleName).FontSize(size).TextColor(cond(size < 14, p.Text3, p.Text)).Wrap().MinWidth(0)
			default:
				ui.Text(c, "—").FontSize(size).TextColor(p.Text)
			}
		}
		cells := []func(){
			func() {
				vlScreenName(c, p, r.Name).TruncateMiddle()
				if !wide {
					ui.Row(c.Key("from")).Gap(4).AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Children(func() {
						small(c, "from", p.Text3).Shrink(0)
						from(12)
					})
				}
			},
			func() { vlScreenOutcome(c, p, r, !wide) },
		}
		if wide {
			cells = append(cells, func() { from(14) })
		}
		cells = append(cells, func() {
			text := restoredInto(r)
			t := pgScreenText(c, text, cond(r.Phase == "FailedValidation", p.Text2, p.Text))
			if r.Phase != "FailedValidation" {
				t.MaxLines(2).Tooltip(text)
			}
		})
		if !wide {
			return append(cells, func() {
				vlScreenWhen(c, p, r)
				if took := vlScreenTook(r); took != "" {
					pgScreenSub(c, p, "took "+took)
				}
			})
		}
		return append(cells,
			func() { vlScreenWhen(c, p, r) },
			func() { pgScreenText(c, orDefault(vlScreenTook(r), "—"), p.Text) },
			func() { vlScreenCounts(c, p, r) })
	}
}

// vlScreenOutcome is a run's phase and why it failed: Radar's plain reading
// when it has one, Velero's text on hover. counts adds its errors and
// warnings, where they have no column.
func vlScreenOutcome(c *ui.Context, p *palette, r velerosvc.RunRow, counts bool) {
	webBadge(c, runPhaseLabel(r.Phase), runPhaseTone(r.Phase))
	if r.Reason != "" && veleroFailedPhases[r.Phase] {
		ink := cond(runPhaseTone(r.Phase) == ToneUnhealthy, p.Error, p.Warning)
		smallLines(c, orDefault(veleroPlainReason(r.Reason), r.Reason), ink).MaxLines(2).Tooltip(r.Reason)
	}
	if counts && (r.Errors > 0 || r.Warnings > 0) {
		var spans []ui.Span
		if r.Errors > 0 {
			spans = append(spans, ui.Span{Text: plural(int(r.Errors), "error", "errors"), Color: p.Error})
		}
		if r.Errors > 0 && r.Warnings > 0 {
			spans = append(spans, ui.Span{Text: " · "})
		}
		if r.Warnings > 0 {
			spans = append(spans, ui.Span{Text: plural(int(r.Warnings), "warning", "warnings"), Color: p.Warning})
		}
		ui.RichText(c, spans...).FontSize(12).TextColor(p.Text3)
	}
}

func vlScreenWhen(c *ui.Context, p *palette, r velerosvc.RunRow) {
	at := parseTime(r.Started)
	if at.IsZero() {
		pgScreenText(c, "not started", p.Text3)
		return
	}
	pgScreenText(c, vlScreenAgo(at), p.Text).Tooltip(localTime(at))
}

// vlScreenExpires is when a backup's retention ends; as a line under another
// value it says what the time is.
func vlScreenExpires(c *ui.Context, p *palette, at string, line bool) {
	say := func(text string) ui.Element {
		if line {
			return pgScreenSub(c, p, text)
		}
		return pgScreenText(c, text, p.Text)
	}
	t := parseTime(at)
	switch {
	case t.IsZero():
		pgScreenText(c, "—", p.Text3)
	case t.Before(time.Now()):
		say("expired").TextColor(p.Text3).Tooltip(localTime(t) + " · eligible for garbage collection")
	default:
		say(cond(line, "expires ", "") + "in " + vlScreenSpan(time.Until(t))).Tooltip(localTime(t))
	}
}

// vlScreenCounts is "0 · 2": errors and warnings, each coloured only when
// there are some.
func vlScreenCounts(c *ui.Context, p *palette, r velerosvc.RunRow) {
	ui.RichText(c, ui.Span{Text: fmt.Sprint(r.Errors), Color: cond(r.Errors > 0, p.Error, p.Text3)}, ui.Span{Text: " · "},
		ui.Span{Text: fmt.Sprint(r.Warnings), Color: cond(r.Warnings > 0, p.Warning, p.Text3)}).FontSize(14).TextColor(p.Text3)
}

// veleroFailedFilter chooses between all runs and the failed ones, whose count
// is red once there are any.
func veleroFailedFilter(c *ui.Context, p *palette, all, failed string, any bool, only *bool) {
	ui.Row(c).Shrink(0).Gap(2).Padding(2).Radius(8).Background(p.Elevated).Children(func() {
		segment := func(label, n string, on bool, ink ui.Color) bool {
			b := ui.ButtonBase(c.Key(label)).Label(label+" "+n).Row().Gap(6).Padding(4, 12).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			if on {
				b.Background(p.Surface)
			}
			b.Children(func() {
				ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(cond(on, p.Text, p.Text2))
				ui.Text(c, n).Font(fontMono).FontSize(12).TextColor(ink)
			})
			return b.Clicked()
		}
		if segment("All", all, !*only, p.Text3) {
			*only = false
		}
		if segment("Failed", failed, *only, cond(any, p.Error, p.Text3)) {
			*only = true
		}
	})
}
