package nativeui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

// veleroCrumb is where the object lives: Velero / <its kind's list> /.
func (a *App) veleroCrumb(c *ui.Context, p *palette, d *detailState) {
	tab := veleroDetailKinds[d.item.Kind]
	open := func(tab int) {
		a.setKind(pageVelero)
		a.veleroTab(tab)
	}
	link := func(key, label string) bool {
		l := ui.Text(c.Key(key), label).FontSize(13).TextColor(p.Text3).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).SingleLine()
		if l.Hovered() {
			l.TextColor(p.Text).Underline()
		}
		return l.Clicked()
	}
	ui.Row(c.Key("velero-crumb")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Icon(c, lucide.CalendarClock()).FontSize(14).TextColor(p.Text3)
		if link("home", "Velero") {
			open(veleroTabOverview)
		}
		small(c, "/", p.Text3).FontSize(13)
		if link("list", veleroTabs[tab]) {
			open(tab)
		}
		small(c, "/", p.Text3).FontSize(13)
	})
}

// veleroTabMark is what a tab's label carries: a count of restores, or a red
// dot for failed runs.
func (a *App) veleroTabMark(d *detailState, tab string) func(*ui.Context) {
	o := d.velero
	if o == nil {
		return nil
	}
	p := a.pal()
	failed := func(n int, among string) func(*ui.Context) {
		if n == 0 {
			return nil
		}
		label := fmt.Sprintf("%d failed%s", n, among)
		return func(c *ui.Context) { cnpgDot(c, p, fact{Tone: ToneUnhealthy}).Label(label).Tooltip(label) }
	}
	switch tab {
	case tabVeleroRestores:
		if n := len(o.runs.data.Runs); n > 0 {
			return func(c *ui.Context) { countPill(c, p, strconv.Itoa(n), false, false) }
		}
	case tabVeleroRuns:
		return failed(len(vlObjFailed(o.runs.data.Runs)), "")
	case tabVeleroBackups:
		s := o.stored.data
		return failed(vlObjStoredFailed(s), cond(s.Truncated, fmt.Sprintf(" among the newest %d", len(s.Backups)), ""))
	}
	return nil
}

// veleroObjectOverview is the composed Overview, led by what Radar has for the
// object: its own reading when that needs attention, and Velero's issues.
func (a *App) veleroObjectOverview(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	cnpgScroll(c, func() {
		problems := a.veleroPageProblems(d)
		for i, x := range problems {
			a.veleroCallout(c.Key(fmt.Sprint("problem", i)), p, d, x)
		}
		switch {
		case len(problems) == 0:
			a.objectFactsStart(c, tk, d)
		case d.facts != nil:
			for i, g := range d.read.RelatedFindings {
				a.relatedFindings(c.Key(fmt.Sprint("related", i)), tk, p, d.facts, g)
			}
		}
		a.veleroStaleNotes(c, p, d)
		a.pgHABlocks(c, p, d.full, a.veleroSummary(d, time.Now()))
		a.objectFactsEnd(c, d)
	})
}

func (a *App) veleroStaleNotes(c *ui.Context, p *palette, d *detailState) {
	v := a.velero
	switch d.item.Kind {
	case "Backup", "BackupStorageLocation":
		pgScreenStale(c, p, v.err, v.loaded, v.at)
	case "Schedule":
		act, runs := a.scheduleActivity(d), &a.veleroObj(d).runs
		if act.err != nil && act.ok {
			pgScreenStale(c, p, act.err, true, act.data.ObservedAt)
		} else {
			pgScreenStale(c, p, runs.err, runs.ok, runs.data.ObservedAt)
		}
		if act.err != nil && !act.ok {
			pgHASmall(c.Key("no-activity"), infraLookupNote("this schedule’s activity", false, act.err), p.Text2).Selectable()
		}
	}
}

// veleroPageProblems is what leads the page. Velero won't act on a deletion
// request for a backup it never stored, so that one's next step names the
// delete that works.
func (a *App) veleroPageProblems(d *detailState) []veleroProblem {
	if !a.velero.loaded {
		return nil
	}
	out := veleroObjectProblems(a.velero.data, d.item.Kind, d.namespace, d.name)
	if !a.vlOpDeletesObject(d) {
		return out
	}
	for i := range out {
		if x := &out[i]; x.Subject.Kind == "Backup" && x.Subject.Name == d.name && x.NextStep != "" {
			x.NextStep = strings.TrimSuffix(x.NextStep, ".") + "; to remove this backup, use Delete object (nothing of it is in storage)"
		}
	}
	return out
}

func (a *App) veleroCallout(c *ui.Context, p *palette, d *detailState, x veleroProblem) {
	ink := cond(x.Tone == ToneNeutral, p.Text2, toneInk(p, x.Tone))
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Shrink(0).Children(func() {
		ui.Icon(c, cond(x.Tone == ToneNeutral, lucide.Info(), lucide.TriangleAlert())).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, x.Title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0).Selectable()
			if x.Detail != "" {
				pgHASmall(c.Key("detail"), x.Detail, p.Text2).Selectable()
			}
			if len(x.Related) > 0 {
				a.pgHADrawLine(c.Key("related"), p, vlObjRelated(x))
			}
			if x.NextStep != "" {
				ui.RichText(c.Key("next"), ui.Span{Text: "Next step: ", Weight: 500}, ui.Span{Text: x.NextStep}).FontSize(12).LineHeight(1.45).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			}
			if x.Raw != "" {
				a.veleroRaw(c.Key("raw"), p, d, "vl-raw/problem/"+x.ID, x.Raw)
			}
			ui.Row(c.Key("meta")).Gap(12).Wrap().AlignItems(ui.Center).MinWidth(0).MarginTop(2).Children(func() {
				if s := x.Subject; s.Name != "" && (s.Kind != d.item.Kind || s.Name != d.name) {
					l := pgLine(pgFaint(s.Kind+" "), pgTo(s.Kind, s.Group, s.Namespace, s.Name, s.Name))
					l.Small = true
					ui.Box(c.Key("subject")).Children(func() { a.pgHADrawLine(c, p, l) })
				}
				small(c.Key("origin"), "Detected by Radar", p.Text3)
				if slices.ContainsFunc(a.velero.data.Issues, func(is velerosvc.Issue) bool { return is.ID == x.ID }) && pgHALink(c.Key("issue"), p, "See in Issues →") {
					a.openIssue(x.ID)
				}
			})
		})
	})
}

func vlObjRelated(x veleroProblem) pgHALine {
	l := pgHALine{Small: true, Runs: []pgHARun{pgDim(x.Lead + " ")}}
	shown := x.Related[:min(3, len(x.Related))]
	more := len(x.Related) - len(shown)
	for i, r := range shown {
		if i > 0 {
			l.Runs = append(l.Runs, pgDim(cond(i == len(shown)-1 && more == 0, " and ", ", ")))
		}
		l.Runs = append(l.Runs, pgTo(r.Kind, r.Group, r.Namespace, r.Name, r.Name))
	}
	return pgHALine{Small: true, Runs: append(l.Runs, pgDim(cond(more > 0, fmt.Sprintf(" and %d more", more), "")+"."))}
}

// veleroRaw is Velero's own text, folded under Radar's plain reading of it.
func (a *App) veleroRaw(c *ui.Context, p *palette, d *detailState, path, raw string) {
	ui.Column(c).Gap(4).AlignItems(ui.Start).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c.Key("fold")).Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Velero’s message")
		b.Children(func() {
			ui.Icon(c, cond(d.open[path], lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3)
			small(c, "Velero’s message", cond(b.Hovered(), p.Text2, p.Text3))
		})
		if b.Clicked() {
			d.flip(path)
		}
		if d.open[path] {
			pgHACode(c.Key("text"), raw, p.Text2).AlignSelf(ui.Stretch).Selectable()
		}
	})
}

func (a *App) vlObjTabLink(label, tab string) pgHARun {
	return pgDo(label+" →", func() { a.openFull(tab) })
}

// veleroSummary is the facts of the Overview.
func (a *App) veleroSummary(d *detailState, now time.Time) []pgHABlock {
	var rows []pgHARow
	switch d.item.Kind {
	case "Backup":
		rows = a.veleroBackupFacts(d, now)
	case "Restore":
		rows = a.veleroRestoreFacts(d, now)
	case "Schedule":
		rows = a.veleroScheduleFacts(d, now)
	case "BackupStorageLocation":
		rows = a.veleroLocationFacts(d, now)
	}
	return []pgHABlock{{Title: "At a glance", Rows: rows}}
}

func vlObjErrors(n int64) pgHARun {
	return pgHARun{Text: plural(int(n), "error", "errors"), Shade: cond(n > 0, shadeBad, shadeFaint)}
}

func vlObjWarnings(n int64) pgHARun {
	return pgHARun{Text: plural(int(n), "warning", "warnings"), Shade: cond(n > 0, shadeWarn, shadeFaint)}
}

// vlObjNothing is the row of a run that left nothing, with the reason and
// Velero's own words for it.
func (a *App) vlObjNothing(d *detailState, label, how, raw string) pgHARow {
	reason := orDefault(veleroPlainReason(raw), raw)
	r := pgRow(label, pgLine(pgHARun{Text: "Nothing", Shade: shadeBad}, pgTxt(" — "+how+cond(reason != "", ": "+reason, ""))))
	if raw != reason {
		r.Draw = func(c *ui.Context) { a.veleroRaw(c, a.pal(), d, "vl-raw/nothing", raw) }
	}
	return r
}

func (a *App) veleroBackupFacts(d *detailState, now time.Time) []pgHARow {
	obj, ns, v, o := d.read.Resource, d.namespace, a.velero, a.veleroObj(d)
	phase := str(obj, "status", "phase")
	// Rejected, or failed before it started: there is nothing to keep or restore.
	rejected := phase == "FailedValidation"
	nothing := rejected || phase == "Failed" && str(obj, "status", "startTimestamp") == ""

	label, tone := veleroRunStatus(obj)
	outcome := pgRow("Outcome", pgHALine{Badge: &fact{Text: label, Tone: tone}, Runs: []pgHARun{pgDim(vlObjWhen(obj, now))}})
	if !nothing {
		items := ""
		if total := n64(obj, "status", "progress", "totalItems"); total > 0 {
			items = fmt.Sprintf("%d of %d items backed up · ", n64(obj, "status", "progress", "itemsBackedUp"), total)
		}
		outcome.Lines = append(outcome.Lines, pgHALine{Small: true, Runs: []pgHARun{pgDim(items),
			vlObjErrors(n64(obj, "status", "errors")), pgFaint(" · "), vlObjWarnings(n64(obj, "status", "warnings"))}})
	}
	outcome.Draw = func(c *ui.Context) { a.veleroRunMessages(c, a.pal(), d, "outcome") }
	rows := []pgHARow{outcome}
	if r, ok := a.vlOpDeletionRow(d); ok {
		rows = append(rows, r)
	}
	if nothing {
		raw, how := str(obj, "status", "failureReason"), "it failed before it started"
		if rejected {
			raw, how = strings.Join(texts(obj, "status", "validationErrors"), "; "), "Velero rejected it"
		}
		rows = append(rows, a.vlObjNothing(d, "Backed up", how, raw))
	}
	spec, _ := obj["spec"].(map[string]any)
	covers, narrowed := vlOpSelects(spec)
	rows = append(rows, pgRow("Namespaces", pgLine(pgTxt(covers)), pgNote(vlObjDeclared(narrowed))))
	if s := vlObjSnapshots(obj); s != "" {
		rows = append(rows, pgRow("Volumes", pgLine(pgTxt(s))))
	}

	var at *vlObjLocation
	where := pgLine(pgDim("Not assigned yet"))
	if name := str(obj, "spec", "storageLocation"); name != "" {
		s := vlObjLocationState(v, ns, name)
		at, where = &s, s.line(ns, name)
	}
	rows = append(rows, pgRow("Stored in", where))
	if !nothing {
		server, _ := a.veleroServer(ns)
		rows = append(rows, vlObjKeptUntil(obj, server, now))
	}

	made := pgLine(pgTxt("On demand, not by a schedule"))
	if name := strMap(obj, "metadata", "labels")["velero.io/schedule-name"]; name != "" {
		_, manual := strMap(obj, "metadata", "annotations")[vel.SubmissionAnnotation]
		made = pgLine(pgTxt(cond(manual, "Back up now, from ", "")), pgTo("Schedule", veleroGroup, ns, name, cond(manual, "schedule ", "Schedule ")+name))
		if s, ok := v.schedule(ns, name); ok {
			badge, _, _ := scheduleBadge(s)
			made.Runs = append(made.Runs, pgDim("  "+badge))
		}
	}
	rows = append(rows, pgRow("Made by", made))
	if r, ok := a.vlObjRestoreRow(obj, at, &o.runs, nothing, now); ok {
		rows = append(rows, r)
	}
	return rows
}

// vlObjRestoreRow is whether the backup can be restored, as far as that is
// known, and the newest restore from it that Velero finished.
func (a *App) vlObjRestoreRow(obj map[string]any, at *vlObjLocation, q *loaded[velerosvc.RunsResponse], nothing bool, now time.Time) (pgHARow, bool) {
	var before *velerosvc.RunRow
	// Runs are newest first.
	if i := slices.IndexFunc(q.data.Runs, func(r velerosvc.RunRow) bool { return vlObjFinished[r.Phase] }); i >= 0 {
		before = &q.data.Runs[i]
	}
	if nothing && before == nil {
		return pgHARow{}, false
	}
	l := pgLine()
	if !nothing {
		answer, uncertain := vlObjRestoreAnswer(obj, at)
		switch {
		case answer != "":
			l.Runs = append(l.Runs, pgHARun{Text: answer, Shade: cond(uncertain, shadeDim, shadeText)}, pgTxt("  "))
		case before == nil:
			l.Runs = append(l.Runs, pgDim("Not verified — Velero never tests a restore"), pgTxt("  "))
		}
	}
	l.Runs = append(l.Runs, a.vlObjTabLink("Restores", tabVeleroRestores))
	r := pgRow("Restore", l)
	if before != nil {
		when := pgDim("time unknown")
		if iso := orDefault(before.Completed, before.Started); iso != "" {
			when = pgHARun{Text: agoText(iso, now), Shade: shadeDim, Tip: vlObjLocal(iso)}
		}
		r.Lines = append(r.Lines, pgLine(pgTxt("Previous restore from this backup name: "), pgTo("Restore", veleroGroup, before.Namespace, before.Name, before.Name),
			pgDim(" · "+strings.ToLower(veleroLabel(before.Phase))+" · "), when))
	}
	return r, true
}

func vlObjSnapshots(obj map[string]any) string {
	var out []string
	for _, k := range [][3]string{{"volumeSnapshotsCompleted", "volumeSnapshotsAttempted", "volume snapshots"},
		{"csiVolumeSnapshotsCompleted", "csiVolumeSnapshotsAttempted", "CSI snapshots"}} {
		if n := n64(obj, "status", k[1]); n > 0 {
			out = append(out, fmt.Sprintf("%d of %d %s", n64(obj, "status", k[0]), n, k[2]))
		}
	}
	if n := n64(obj, "status", "backupItemOperationsAttempted"); n > 0 {
		failed := n64(obj, "status", "backupItemOperationsFailed")
		out = append(out, fmt.Sprintf("%d of %d plugin operations%s", n64(obj, "status", "backupItemOperationsCompleted"), n, cond(failed > 0, fmt.Sprintf(", %d failed", failed), "")))
	}
	return strings.Join(out, " · ")
}

func vlObjKeptUntil(obj map[string]any, server vel.ServerConfig, now time.Time) pgHARow {
	at := str(obj, "status", "expiration")
	if at == "" {
		return pgRow("Kept until", pgLine(pgDim("Not reported yet")))
	}
	past := vlObjExpired(at, now)
	note := cond(past, "Past its retention", vlObjMoment(at, now))
	switch {
	case server.GCDisabled:
		note += ", but Velero’s garbage collection is disabled (--restore-only or --disable-controllers=gc), so it is not deleted then"
	case server.DeletionDisabled:
		note += ". The backup-deletion controller is disabled, so deletion requests remain pending."
	case past:
		note += " and eligible for garbage collection"
	}
	if ttl := str(obj, "spec", "ttl"); vel.DeclaredTTL(ttl) != "" {
		note += " · retention " + retentionText(ttl)
	}
	return pgRow("Kept until", pgLine(pgTxt(vlObjLocal(at))), pgNote(note))
}

func (a *App) veleroRestoreFacts(d *detailState, now time.Time) []pgHARow {
	obj := d.read.Resource
	errors, warnings := n64(obj, "status", "errors"), n64(obj, "status", "warnings")
	var rows []pgHARow
	if str(obj, "status", "phase") == "FailedValidation" {
		rows = append(rows, a.vlObjNothing(d, "Restored", "Velero rejected it", strings.Join(texts(obj, "status", "validationErrors"), "; ")))
	} else {
		rows = append(rows, vlObjRestoredInto(obj))
	}

	label, tone := veleroRunStatus(obj)
	first := pgHALine{Badge: &fact{Text: label, Tone: tone}}
	if warnings > 0 {
		first.Runs = append(first.Runs, vlObjWarnings(warnings), pgTxt("  "))
	}
	first.Runs = append(first.Runs, pgDim(vlObjWhen(obj, now)))
	outcome := pgRow("Outcome", first)
	// Velero counts every item it went through, including those it skipped or failed.
	progress := ""
	if total := n64(obj, "status", "progress", "totalItems"); total > 0 {
		progress = fmt.Sprintf("%d of %d items processed", n64(obj, "status", "progress", "itemsRestored"), total)
	}
	if progress != "" || errors > 0 {
		l := pgHALine{Small: true, Runs: []pgHARun{pgDim(progress + cond(progress != "" && errors > 0, " · ", ""))}}
		if errors > 0 {
			l.Runs = append(l.Runs, vlObjErrors(errors))
		}
		outcome.Lines = append(outcome.Lines, l)
	}
	outcome.Draw = func(c *ui.Context) { a.veleroRunMessages(c, a.pal(), d, "outcome") }

	from := pgLine(pgTxt("—"))
	if name := str(obj, "spec", "backupName"); name != "" {
		from = pgLine(pgTo("Backup", veleroGroup, d.namespace, name, name))
	} else if name := str(obj, "spec", "scheduleName"); name != "" {
		from = pgLine(pgTxt("The newest backup of schedule " + name))
	}
	existing := pgRow("Existing objects", pgLine(pgTxt("Left as they are (Velero’s default)")))
	if str(obj, "spec", "existingResourcePolicy") == "update" {
		existing = pgRow("Existing objects", pgLine(pgTxt("Update requested")), pgNote("Velero updates an existing object where it can, and reports a warning where it can’t."))
	}
	return append(rows, outcome, pgRow("From backup", from), existing)
}

// vlObjRestoredInto is where a restore puts things, each destination a link.
func vlObjRestoredInto(obj map[string]any) pgHARow {
	spec, _ := obj["spec"].(map[string]any)
	mapping := strMap(obj, "spec", "namespaceMapping")
	excluded := texts(obj, "spec", "excludedNamespaces")
	every, targets := vlObjTargets(texts(obj, "spec", "includedNamespaces"), excluded, mapping)
	l := pgLine()
	if every {
		l.Runs = append(l.Runs, pgTxt("Every namespace in the backup"+cond(len(targets) > 0, ", with ", "")))
	}
	for i, t := range targets {
		to := orDefault(t.To, t.From)
		l.Runs = append(l.Runs, pgTxt(cond(i > 0, ", ", "")+cond(t.To != "", t.From+" → ", "")), pgTo("Namespace", "", "", to, to))
	}
	if len(excluded) > 0 {
		l.Runs = append(l.Runs, pgTxt(", except "+strings.Join(excluded, ", ")))
	}
	return pgRow("Restored into", l, pgNote(vlObjDeclared(vlObjRestoreNarrowed(spec))+cond(len(mapping) > 0, " · unmapped namespaces keep their names", "")))
}

const vlObjRunsUnknown = "Unknown — backups were not read"

func (a *App) veleroScheduleFacts(d *detailState, now time.Time) []pgHARow {
	obj, ns, o := d.read.Resource, d.namespace, a.veleroObj(d)
	var s *vel.ScheduleReading
	if act := a.scheduleActivity(d); act.ok {
		s = &act.data.Reading
	}
	cron := str(obj, "spec", "schedule")
	if s != nil {
		cron = orDefault(s.Cron, cron)
	}
	runs := pgLine()
	cadence := cadenceText(cron)
	if cadence != "" {
		runs.Runs = append(runs.Runs, pgTxt(cadence))
	} else {
		runs.Runs = append(runs.Runs, pgMono(orDefault(cron, "—")))
	}
	if s != nil {
		label, detail := vlObjZone(s.Zone)
		runs.Runs = append(runs.Runs, pgFaint(" · "), pgHARun{Text: s.Zone.Name + " — " + label, Shade: shadeDim, Tip: detail})
	}
	row := pgRow("Runs", runs)
	if cadence != "" {
		row.Lines = append(row.Lines, pgHALine{Small: true, Runs: []pgHARun{{Text: cron, Shade: shadeFaint, Mono: true}}})
	}
	rows := []pgHARow{row}
	if s != nil {
		// The banner already says why it needs attention.
		r, ok := a.velero.schedule(ns, d.name)
		rows = append(rows, pgRow("Last success", vlObjLastSuccess(*s, now)), vlObjNextRun(*s, ok && r.Attention, now), a.vlObjRecentRuns(d, *s, now))
	}

	template, _ := dig(obj, "spec", "template").(map[string]any)
	covers, narrowed := vlOpSelects(template)
	rows = append(rows, pgRow("Covers", pgLine(pgTxt(covers)), pgNote(vlObjDeclared(narrowed))))
	declared := str(template, "storageLocation")
	name := declared
	if name == "" && s != nil {
		name = s.Location.Name
	}
	stored := pgRow("Stored in", pgLine(pgDim("The default storage location, which could not be read")))
	if name != "" {
		stored = pgRow("Stored in", vlObjLocationState(a.velero, ns, name).line(ns, name))
		if declared == "" {
			stored.Lines = append(stored.Lines, pgNote("The installation’s default; the schedule names none"))
		}
	}
	return append(rows, stored, pgRow("Each run kept for", pgLine(pgTxt(vlOpRetention(str(template, "ttl"))))), vlObjKept(&o.runs, s))
}

// vlObjLastSuccess is the newest successful run. Velero deletes expired
// backups, so none kept is not "never".
func vlObjLastSuccess(s vel.ScheduleReading, now time.Time) pgHALine {
	r := s.Runs.NewestCompleted
	switch {
	case s.Runs.Read == vel.RunsReadUnknown:
		return pgLine(pgFaint(vlObjRunsUnknown))
	case r == nil && s.LastSubmitted == nil && s.Runs.Newest == nil:
		return pgLine(pgDim("Never"))
	case r == nil:
		return pgHALine{Dot: &fact{Unknown: true}, Runs: []pgHARun{pgDim("None kept")}}
	}
	at := runTime(*r)
	newest := s.Runs.Newest
	failed := newest != nil && newest.Name != r.Name && veleroFailedPhases[newest.Phase]
	l := pgHALine{Dot: &fact{Tone: cond(failed, ToneDegraded, ToneHealthy)},
		Runs: []pgHARun{{Text: agoText(at.Format(time.RFC3339), now), Tip: r.Name + " · " + localTime(at)}}}
	if r.Manual {
		l.Runs = append(l.Runs, pgHARun{Text: "  manual, not by the schedule", Shade: shadeDim, Tip: vlObjManualTip})
	}
	if failed {
		l.Runs = append(l.Runs, pgWarn("  the newest run since then failed"))
	}
	return l
}

const vlObjManualTip = "Created with Back up now, not by the schedule"

func vlObjNextRun(s vel.ScheduleReading, inBanner bool, now time.Time) pgHARow {
	dueNow := s.State == vel.StateDue && s.Reason != vel.ReasonServerDown
	r := pgRow("Next run", pgLine(pgFaint("None")))
	if s.NextRun != nil {
		r.Lines[0] = pgLine(pgHARun{Text: cond(dueNow, "due now", nextRunText(s, now)), Tip: vlObjNextRunTip(s)}, pgFaint("  "+localTime(*s.NextRun)))
	}
	if !dueNow && s.State != vel.StateOnSchedule && !inBanner {
		if why := scheduleReasonText(s, false); why != "" {
			r.Lines = append(r.Lines, pgNote(why))
		}
	}
	return r
}

const vlObjRecentDots = 10

func (a *App) vlObjRecentRuns(d *detailState, s vel.ScheduleReading, now time.Time) pgHARow {
	recent := s.Runs.Recent
	switch {
	case s.Runs.Read == vel.RunsReadUnknown:
		return pgRow("Recent runs", pgLine(pgFaint(vlObjRunsUnknown)))
	case len(recent) == 0:
		return pgRow("Recent runs", pgLine(pgDim(cond(s.LastSubmitted == nil && s.Runs.Newest == nil, "None", "None kept"))))
	}
	r := pgRow("Recent runs")
	r.Draw = func(c *ui.Context) {
		p := a.pal()
		ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("dots")).Gap(2).AlignItems(ui.Center).Children(func() {
				for _, run := range recent[:min(len(recent), vlObjRecentDots)] {
					b := ui.ButtonBase(c.Key(run.Name)).Label("Open backup " + run.Name).Padding(4).Radius(8).Cursor(ui.CursorPointer)
					if b.Hovered() {
						b.Background(p.Hover)
					}
					b.Tooltip(run.Name + " · " + veleroLabel(run.Phase) + " · " + agoText(run.RanAt.Format(time.RFC3339), now))
					b.Children(func() { cnpgDot(c, p, fact{Tone: runPhaseTone(run.Phase)}) })
					if b.Clicked() {
						a.openRef("Backup", veleroGroup, d.namespace, run.Name)
					}
				}
			})
			if pgHALink(c.Key("all"), p, fmt.Sprintf("All %d runs →", s.Runs.Kept)) {
				a.openFull(tabVeleroRuns)
			}
		})
	}
	return r
}

// vlObjKept is how many runs Velero keeps. A read that returned no inventory
// at all says nothing, so no count is drawn from it; a partial one still
// bounds the count from below.
func vlObjKept(q *loaded[velerosvc.RunsResponse], s *vel.ScheduleReading) pgHARow {
	const label = "Runs Velero keeps"
	if !q.ok {
		if q.err == nil {
			return pgRow(label, pgLine(pgTxt("Loading…")))
		}
		return pgRow(label, pgLine(pgDim("Not read: "+q.err.Error())))
	}
	cov := q.data.Coverage
	if cov.State != "full" && cov.State != "partial" {
		return pgRow(label, pgLine(pgFaint("Unknown — "+coverageLabel(&cov))))
	}
	runs, partial := q.data.Runs, vlObjPartial(q)
	kept := len(runs)
	if s != nil && s.Runs.Read != vel.RunsReadUnknown {
		kept = s.Runs.Kept
	}
	if kept == 0 && len(runs) == 0 && !partial {
		return pgRow(label, pgLine(pgTxt("None")))
	}
	text := fmt.Sprintf("%d kept · %s", kept, vlObjOutcomes(runs))
	if partial {
		text = fmt.Sprintf("At least %d kept · %s among the %d Radar read", max(kept, len(runs)), vlObjOutcomes(runs), len(runs))
	}
	return pgRow(label, pgLine(pgTxt(text)), pgNote("Expired runs are eligible for garbage collection, so this history can have gaps."))
}

func (a *App) veleroLocationFacts(d *detailState, now time.Time) []pgHARow {
	obj, ns := d.read.Resource, d.namespace
	l, known := a.velero.location(ns, d.name)
	phase, message := orDefault(l.Phase, str(obj, "status", "phase")), orDefault(l.Message, str(obj, "status", "message"))
	dot, shade := fact{Unknown: true}, shadeFaint
	switch phase {
	case "Available":
		dot, shade = fact{Tone: ToneHealthy}, shadeGood
	case "Unavailable":
		dot, shade = fact{Tone: ToneUnhealthy}, shadeBad
	}
	available := pgRow("Availability", pgHALine{Dot: &dot, Runs: []pgHARun{{Text: orDefault(phase, "Not validated yet"), Shade: shade}}})
	plain := cond(phase == "Unavailable", veleroPlainReason(message), "")
	switch {
	case plain != "":
		available.Lines = append(available.Lines, pgLine(pgHARun{Text: plain, Shade: shadeBad}))
		available.Draw = func(c *ui.Context) { a.veleroRaw(c, a.pal(), d, "vl-raw/location", message) }
	case message != "":
		available.Lines = append(available.Lines, pgNote(message))
	}
	rows := []pgHARow{available}

	if !known {
		rows = append(rows, pgRow("Validation", pgLine(pgDim("Not read"))), pgRow("Default", pgLine(pgDim("Not read"))))
	} else {
		rows = append(rows, vlObjValidation(l, phase, str(obj, "status", "lastSyncedTime"), now), a.vlObjDefaultRow(l))
	}
	provider := str(obj, "spec", "provider")
	bucket := vlObjBucket(provider, str(obj, "spec", "objectStorage", "bucket"), str(obj, "spec", "objectStorage", "prefix"))
	where := provider + cond(provider != "" && bucket != "", " · ", "") + bucket
	rows = append(rows,
		pgRow("Access", pgLine(pgTxt(cond(str(obj, "spec", "accessMode") == "ReadOnly", "Read-only: Velero writes no backups here and deletes none", "Read-write")))),
		pgRow("Bucket", pgLine(pgTxt(orDefault(where, "—")))),
		a.vlObjTargeting(&a.veleroObj(d).stored, l.Backups, phase == "Unavailable"))

	writers := pgLine(pgDim("Schedules not read"))
	if known && l.Schedules != nil {
		writers = pgLine(pgTxt("No schedule"))
		if len(l.Schedules) > 0 {
			writers = pgLine()
			for i, s := range l.Schedules {
				writers.Runs = append(writers.Runs, pgTxt(cond(i > 0, "   ", "")), pgTo("Schedule", veleroGroup, ns, s.Name, s.Name+cond(s.ViaDefault, " (as the default)", "")))
			}
		}
	}
	return append(rows, pgRow("Written to by", writers))
}

// vlObjValidation: Velero stamps the time of each attempt, whether or not the
// location passed.
func vlObjValidation(l vel.LocationReading, phase, synced string, now time.Time) pgHARow {
	first := pgLine(pgTxt("Never validated"))
	if l.LastValidation != nil {
		at := vlObjMoment(l.LastValidation.Format(time.RFC3339), now)
		first = pgLine(pgTxt("Last validated " + at))
		if phase == "Unavailable" {
			first = pgLine(pgTxt("Last checked "+at+" — "), pgHARun{Text: "failed", Shade: shadeBad})
		}
	}
	every := "Validation interval not known"
	if f := l.Frequency; f != nil {
		every = cond(f.Disabled, "Recurring validation is off", "Every "+shortSpan(time.Duration(f.Seconds)*time.Second))
	}
	note := pgHALine{Small: true, Runs: []pgHARun{pgFaint(every)}}
	if synced != "" {
		note.Runs = append(note.Runs, pgFaint(" · "), pgHARun{Text: "last sync attempt " + agoText(synced, now), Shade: shadeFaint,
			Tip: vlObjLocal(synced) + " · when Velero last tried to sync the backups in the bucket into the cluster"})
	}
	if l.ValidationOverdue || l.NeverValidated {
		if why := locationReasonText(l); why != "" {
			note.Runs = append(note.Runs, pgFaint(" · "+why))
		}
	}
	return pgRow("Validation", first, note)
}

func (a *App) vlObjDefaultRow(l vel.LocationReading) pgHARow {
	text, detail := vlObjDefault(l)
	other := ""
	for _, in := range a.velero.data.Installations {
		if in.Namespace == l.Namespace && in.DefaultLocation != l.Name {
			other = in.DefaultLocation
		}
	}
	switch {
	case text == "Yes":
		return pgRow("Default", pgLine(pgHARun{Text: "Yes · " + cond(string(l.DefaultSource) == "spec", "set on this location", "named by the Velero server"), Tip: detail}))
	case text == "No" && other != "":
		return pgRow("Default", pgLine(pgTxt("No — "), pgTo("BackupStorageLocation", veleroGroup, l.Namespace, other, other), pgHARun{Text: " is the default location", Tip: detail}))
	}
	r := pgRow("Default", pgLine(pgTxt(text)))
	if detail != "" {
		r.Lines = append(r.Lines, pgNote(detail))
	}
	return r
}

// vlObjTargeting counts the backups naming a location: from their own list
// when that was read, else from the workspace's totals.
func (a *App) vlObjTargeting(q *loaded[veleroStored], reading *vel.LocationBackups, unavailable bool) pgHARow {
	const label = "Backups targeting it"
	total, usable, expired, failed, exact := 0, 0, 0, 0, false
	switch {
	case q.ok:
		total, usable, expired, exact = vlObjStoredTotal(q.data), q.data.Restorable, q.data.Expired, !q.data.Truncated
		failed = vlObjStoredFailed(q.data)
	case reading != nil:
		total, usable, expired = reading.Targeting, reading.CompletedNotExpired, reading.Expired
	default:
		return pgRow(label, pgLine(pgDim("Backups not read")))
	}
	l := pgLine(pgTxt(fmt.Sprintf("%s · %d completed · %d expired", plural(total, "backup", "backups"), usable, expired)))
	rest := max(0, total-usable-expired)
	switch {
	case !exact && rest > 0:
		l.Runs = append(l.Runs, pgTxt(fmt.Sprintf(" · %d failed or not finished", rest)))
	case exact:
		if failed > 0 {
			l.Runs = append(l.Runs, pgTxt(" · "), pgHARun{Text: fmt.Sprintf("%d failed", failed), Shade: shadeBad})
		}
		if rest > failed {
			l.Runs = append(l.Runs, pgTxt(fmt.Sprintf(" · %d not finished", rest-failed)))
		}
	}
	if total > 0 {
		l.Runs = append(l.Runs, pgTxt("  "), a.vlObjTabLink("Backups", tabVeleroBackups))
	}
	r := pgRow(label, l)
	if unavailable && usable > 0 {
		r.Lines = append(r.Lines, pgHALine{Small: true, Runs: []pgHARun{{Text: "None of them can be restored while the location is unavailable: Velero refuses a restore from it.", Shade: shadeBad}}})
	}
	r.Lines = append(r.Lines, pgNote("Counted from the Backup objects that name this location, not from what is in the bucket. Completed: completed and inside their retention."))
	return r
}

// veleroTitle is a Velero page's title: where the object lives and its name,
// then on the line below what it is (its status, then its namespace), apart
// from the page's controls at the right. It reports whether it drew it.
func (a *App) veleroTitle(c *ui.Context, p *palette, d *detailState) bool {
	if !isVeleroDetail(d.item) {
		return false
	}
	ui.Row(c.Key("velero-title")).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
		a.veleroCrumb(c, p, d)
		ui.Text(c, d.name).FontSize(17).FontWeight(600).TextColor(p.Text).SingleLine().TruncateMiddle().MinWidth(0).Selectable()
	})
	ui.Row(c.Key("velero-status")).GapX(8).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).MarginTop(2).Children(func() {
		if d.loaded && d.err == nil {
			a.statusBadge(c, d)
		}
		if d.namespace != "" {
			ui.Text(c, d.namespace).FontSize(12).TextColor(p.Text3).SingleLine()
		}
	})
	return true
}
