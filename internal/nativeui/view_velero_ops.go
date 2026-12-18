package nativeui

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

const vlOpDeleteObject = "Delete object"

// veleroActionStrip holds a Velero object's own operations under the title of
// the drawer. On the page they sit at the right of the tabs (veleroTabActions),
// apart from the page's own controls.
func (a *App) veleroActionStrip(c *ui.Context, p *palette, d *detailState) {
	if d.full {
		return
	}
	row := a.veleroActions(c, p, d)
	if row == nil {
		return
	}
	ui.Row(c.Key("velero-strip")).Shrink(0).Gap(6).AlignItems(ui.Center).MinWidth(0).Padding(8, 16, 0, 16).Children(row)
}

// veleroTabActions draws the tab bar of a Velero object's page: the tabs, and
// the object's operations at their right, which move to a line of their own
// when both don't fit. It reports whether it drew the bar.
func (a *App) veleroTabActions(c *ui.Context, p *palette, d *detailState, tabs func()) bool {
	if !isVeleroDetail(d.item) || !d.full {
		return false
	}
	row := a.veleroActions(c, p, d)
	ui.Row(c.Key("object-tabs-row")).Shrink(0).Wrap().GapX(12).AlignItems(ui.End).Background(p.Surface).Padding(0, 16, 0, 12).Children(func() {
		ui.ScrollHorizontal(c.Key("object-tabs")).Shrink(0).MaxWidthPercent(100).Children(tabs)
		if row != nil {
			ui.Row(c.Key("velero-actions")).Grow(1).Shrink(0).Justify(ui.End).Gap(6).AlignItems(ui.Center).PaddingY(6).Children(row)
		}
	})
	return true
}

// veleroActions is what draws an object's operations, or nil when it has none.
func (a *App) veleroActions(c *ui.Context, p *palette, d *detailState) func() {
	if !isVeleroSchedule(d.item) && !isVeleroBackup(d.item) || !d.loaded || d.err != nil || d.read.Resource == nil {
		return nil
	}
	o := a.pollVeleroOps(c, d)
	if isVeleroSchedule(d.item) {
		return func() { a.veleroScheduleButtons(c, o) }
	}
	v := a.veleroDeleteView(o)
	if v.nothing {
		return nil
	}
	return func() { a.veleroDeleteButton(c, p, d, v) }
}

// vlOpButton is a button that says on hover why it is not available. A danger
// one turns red under the pointer, as the generic Delete does; busy spins in
// place of its icon.
func (a *App) vlOpButton(c *ui.Context, icon *ui.SVG, label, blocked string, danger, busy bool) bool {
	p := a.pal()
	clicked := false
	disabled := blocked != "" || busy
	ui.Box(c).Shrink(0).Tooltip(blocked).Children(func() {
		b := ui.ButtonBase(c).Label(label).Row().Gap(6).Padding(6, 12).Radius(6).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).Disabled(disabled)
		hot := b.Hovered() && !disabled
		fg := p.Text
		switch {
		case disabled:
			fg = p.Text3
		case hot && danger:
			fg = p.Error
		}
		b.Background(cond(hot, cond(danger, p.Error.Alpha(0.1), p.Hover), p.Surface))
		if !disabled {
			b.Cursor(ui.CursorPointer)
		}
		b.Children(func() {
			if busy {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			} else {
				ui.Icon(c, icon).FontSize(14).TextColor(fg)
			}
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
		})
		clicked = b.Clicked()
	})
	return clicked
}

func (a *App) veleroScheduleButtons(c *ui.Context, o *vlOpObject) {
	obj := o.d.read.Resource
	if a.vlOpButton(c.Key("backup"), lucide.Play(), "Back up now", a.veleroBackupBlocked(o), false, false) {
		a.openVeleroOp(o.d, vlOpBackup)
	}
	paused, _ := dig(obj, "spec", "paused").(bool)
	blocked := cond(str(obj, "metadata", "resourceVersion") == "", "The schedule hasn’t loaded yet.", "")
	if a.vlOpButton(c.Key("pause"), cond(paused, lucide.CirclePlay(), lucide.CirclePause()), cond(paused, "Resume", "Pause"), blocked, false, false) {
		a.openVeleroOp(o.d, cond(paused, vlOpResume, vlOpPause))
	}
}

func (a *App) veleroBackupBlocked(o *vlOpObject) string {
	server, _ := a.veleroServer(o.d.namespace)
	return vlOpBackupBlocked(o.d.read.Resource, o.act(), server.BackupsDisabled)
}

func (o *vlOpObject) act() *velerosvc.ScheduleActivityResponse {
	if !o.activity.ok {
		return nil
	}
	return &o.activity.data
}

func (a *App) veleroDeleteButton(c *ui.Context, p *palette, d *detailState, v vlOpView) {
	if v.chip != "" {
		ui.Row(c.Key("deletion")).Gap(6).AlignItems(ui.Center).Tooltip(v.chipTip).Children(func() {
			if v.spin {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
			webBadge(c, v.chip, v.chipTone)
		})
		return
	}
	if v.path.object() {
		busy := a.dlg != nil && a.dlg.velero != nil && a.dlg.busy && a.dlg.name == d.name && a.dlg.namespace == d.namespace
		if a.vlOpButton(c.Key("object"), lucide.Trash2(), vlOpDeleteObject, "", true, busy) {
			a.deleteVeleroObject(d, v.path)
		}
		return
	}
	if a.vlOpButton(c.Key("delete"), lucide.Trash2(), "Delete backup", v.blocked, true, false) {
		a.openVeleroOp(d, vlOpDelete)
	}
}

// ---- Confirmations

type vlOpVerb int

const (
	vlOpBackup vlOpVerb = iota
	vlOpPause
	vlOpResume
	vlOpDelete
)

// vlOpDialog is one confirmation. What it reviewed is frozen when it opens: a
// refresh while it is open must not swap in an object the user did not review.
type vlOpDialog struct {
	verb               vlOpVerb
	d                  *detailState
	context, ns, name  string
	version, uid       string
	template           map[string]any
	backup, submission string

	skip       bool
	guard      pgOpGuard
	typed      string
	showWrites bool
	restores   loaded[velerosvc.RunsResponse]
	due        map[string]time.Time

	busy bool
	err  error
}

func (a *App) openVeleroOp(d *detailState, verb vlOpVerb) {
	obj := d.read.Resource
	dl := &vlOpDialog{verb: verb, d: d, context: a.context, ns: d.namespace, name: d.name, due: map[string]time.Time{},
		version: str(obj, "metadata", "resourceVersion"), uid: str(obj, "metadata", "uid")}
	if verb == vlOpBackup {
		// The name Velero's CLI gives a backup from a schedule. Chosen once with
		// the submission, so sending this confirmation again is the same request.
		dl.template, _ = dig(obj, "spec", "template").(map[string]any)
		dl.backup = d.name + "-" + time.Now().UTC().Format("20060102150405")
		dl.submission = newSubmission()
	}
	a.veleroOps.dl = dl
}

// vlOpSay is what a confirmation shows now.
type vlOpSay struct {
	title, sub, effect, confirm string
	width                       float32
	danger                      bool
	body                        func(c *ui.Context, p *palette)
	notes, warnings             []string
	write, detail               string
	scope                       pgOpScope
	typed                       string
	invalid, incomplete         string
	// hold keeps the button off for a reason the body already gives.
	hold bool
}

var vlOpPauseScope = pgOpScope{kind: "spec", paths: []string{"spec.paused", "spec.skipImmediately"}}

func (dl *vlOpDialog) ready(s vlOpSay) bool {
	return !dl.busy && !s.hold && s.invalid == "" && s.incomplete == "" &&
		(s.typed == "" || strings.TrimSpace(dl.typed) == s.typed) &&
		dl.guard.satisfied(s.scope) && !(dl.verb == vlOpDelete && pgOpLocks(dl.err))
}

func (a *App) vlOpSays(dl *vlOpDialog) vlOpSay {
	o := a.veleroOps.of(dl.d, dl.context)
	changed := str(dl.d.read.Resource, "metadata", "resourceVersion") != dl.version
	const changedText = "This schedule changed while this was open. Close it and review the schedule again."
	switch dl.verb {
	case vlOpBackup:
		return a.vlOpBackupSays(dl, o, changed, changedText)
	case vlOpDelete:
		return a.vlOpDeleteSays(dl, o)
	}
	pause := dl.verb == vlOpPause
	s := vlOpSay{title: cond(pause, "Pause ", "Resume ") + dl.name + "?", sub: "Schedule " + dl.ns + "/" + dl.name, width: 576,
		confirm: cond(pause, "Pause schedule", "Resume schedule"), scope: vlOpPauseScope, write: "patch Schedule " + dl.ns + "/" + dl.name}
	act := o.act()
	if act != nil && act.ServerStopped {
		s.warnings = append(s.warnings, "The Velero server isn’t running, so nothing happens until it starts.")
	}
	if changed {
		s.warnings = append(s.warnings, changedText)
		s.incomplete = "The schedule changed"
	}
	if pause {
		s.detail = "spec.paused = true\nspec.skipImmediately = null (the Velero server decides)"
		s.effect = "Velero stops submitting this schedule’s runs until it is resumed."
		s.notes = []string{"A run already started continues to the end.",
			cond(act != nil && act.BackupsDisabled != nil && *act.BackupsDisabled, "Back up now stays unavailable while Velero runs restore-only.",
				"Back up now still creates a backup from this schedule while it is paused.")}
		return s
	}
	pending := !o.activity.ok && o.activity.err == nil || a.vlOpOutlookExpired(o)
	var resume *velerosvc.ResumeChoices
	if act != nil {
		resume = act.Resume
	}
	switch {
	case resume != nil:
		out := resume.Default
		if dl.skips(resume) {
			out = *resume.Skipping
		}
		s.effect = vlOpResumeText(out, time.Now())
	case pending:
		s.effect = "Reading what Velero does when this schedule resumes…"
	default:
		s.effect = "Velero submits this schedule’s runs again. Radar could not read what it does first: a run that’s due may be submitted at once."
	}
	if pending && s.incomplete == "" {
		s.incomplete = "Reading what resuming does"
	}
	s.detail = "spec.paused = false\nspec.skipImmediately = " + cond(dl.skips(resume), "true", "null (the Velero server decides)")
	if resume != nil && resume.Skipping != nil {
		s.body = func(c *ui.Context, p *palette) {
			choice.Checkbox(c.Key("skip"), &dl.skip, "Skip the run that’s due now", choice.CheckboxProps{}).Disabled(dl.busy)
		}
	}
	return s
}

func (dl *vlOpDialog) skips(r *velerosvc.ResumeChoices) bool {
	return dl.verb == vlOpResume && dl.skip && r != nil && r.Skipping != nil
}

// vlOpOutlookExpired is whether the run the shown outlook waits for has come:
// a dialog left open past it would still say nothing is due and offer no skip,
// so the outlook is read again and the confirmation waits for the answer.
func (a *App) vlOpOutlookExpired(o *vlOpObject) bool {
	act := o.act()
	if act == nil || act.Resume == nil || act.Resume.Default.Outcome != vel.ResumeWaits || act.Resume.Default.NextRun == nil {
		return false
	}
	now, next := time.Now(), *act.Resume.Default.NextRun
	if next.After(now) {
		return false
	}
	// Answered after the time came, but by a server a moment behind.
	if !o.activity.loading && o.activity.err == nil && o.asked.After(next) && now.Sub(o.asked) < time.Second {
		return false
	}
	if !o.activity.loading && (o.asked.Before(next) || now.Sub(o.asked) >= vlOpFollow) {
		delete(o.due, "activity")
		a.readVeleroActivity(o)
	}
	return true
}

func (a *App) vlOpBackupSays(dl *vlOpDialog, o *vlOpObject, changed bool, changedText string) vlOpSay {
	blocked := a.veleroBackupBlocked(o)
	s := vlOpSay{title: "Back up now", sub: "Schedule " + dl.ns + "/" + dl.name, effect: "Create a backup now with schedule " + dl.name + "'s settings.",
		confirm: "Back up now", width: 520, scope: pgOpScope{kind: "none"}, hold: changed || blocked != ""}
	text, narrowed := vlOpSelects(dl.template)
	location := str(dl.template, "storageLocation")
	readOnly := false
	if act := o.act(); act != nil {
		location = orDefault(location, act.Reading.Location.Name)
		readOnly = act.Reading.Location.ReadOnly && location == act.Reading.Location.Name
	}
	facts := []pgHARow{pgRow("Backs up", pgLine(pgTxt(text))), pgRow("Stored in", pgLine(pgTxt(orDefault(location, "The default storage location")))),
		pgRow("Kept for", pgLine(pgTxt(vlOpRetention(str(dl.template, "ttl")))))}
	if narrowed {
		facts[0].Lines = append(facts[0].Lines, pgNote("narrowed by resource or label filters"))
	}
	warn := ""
	switch {
	case changed:
		warn = changedText
	case blocked != "":
		warn = blocked
	case readOnly:
		// Velero rejects it; the user may still want the attempt on record.
		warn = "Storage location " + location + " is read-only, so Velero will reject this backup."
	}
	s.body = func(c *ui.Context, p *palette) {
		a.pgHARows(c, p, facts)
		setSmall(c, p, "The schedule's next run waits while this backup is queued or running.")
		if warn != "" {
			setWarn(c, p, warn)
		}
	}
	return s
}

func (a *App) vlOpDeleteSays(dl *vlOpDialog, o *vlOpObject) vlOpSay {
	b := dl.d.read.Resource
	pollRead(a, dl.due, "restores", &dl.restores, vlOpPoll, func(ctx context.Context) (velerosvc.RunsResponse, error) {
		return a.client.veleroRestoresOf(ctx, dl.ns, dl.name)
	}, nil)
	location := str(b, "spec", "storageLocation")
	s := vlOpSay{title: "Delete backup " + dl.name + "?", sub: "Backup " + dl.ns + "/" + dl.name, width: 576, danger: true,
		effect: "Velero deletes this backup: its files in " + cond(location != "", "storage location "+location, "its storage location") +
			", its volume snapshots and uploaded volume data, and the restores made from it. Then the Backup itself is removed. This can’t be undone.",
		confirm: "Delete backup", typed: dl.name, scope: pgOpScope{kind: "none"},
		write: "create DeleteBackupRequest in namespace " + dl.ns, detail: "spec.backupName: " + dl.name,
		notes: []string{"Deleting only the Backup object would leave all of this in place, and Velero would bring the object back from storage. Velero does the deletion here, as velero backup delete does."},
	}
	if str(b, "status", "phase") == "Deleting" {
		s.notes = append(s.notes, "Velero has marked this backup Deleting: a deletion is under way, or an earlier one failed.")
	}
	if names := vlOpRestoring(dl.restores.data.Runs); len(names) > 0 {
		s.notes = append(s.notes, vlOpRestoresNote(names))
	}
	// The warning must not arrive after the confirmation, nor its absence read
	// as "none".
	switch r := dl.restores; {
	case !r.ok && r.err == nil:
		s.incomplete = "Checking restores of this backup…"
	case !r.ok:
		s.notes = append(s.notes, "Radar couldn’t check the restores of this backup ("+r.err.Error()+"), so one may still be reading from it.")
	case r.data.Coverage.State != "full" || r.data.Truncated:
		s.notes = append(s.notes, "Radar couldn’t check every restore of this backup, so one may still be reading from it.")
	}
	if str(b, "metadata", "uid") != dl.uid {
		s.invalid = "This backup was recreated under the same name while this was open. Close it and review the backup again."
	} else {
		s.invalid = a.veleroDeleteView(o).blocked
	}
	return s
}

// veleroActionDialogs draws the open confirmation, and the toast an operation
// left.
func (a *App) veleroActionDialogs(c *ui.Context) {
	if t := a.veleroOps.toast; t != nil {
		a.veleroOps.toast = nil
		feedback.ShowToast(c, *t)
	}
	dl := a.veleroOps.dl
	if dl == nil {
		return
	}
	// What was reviewed belongs to the object and cluster it was read from.
	if dl.context != a.context || a.switching() || a.detail != dl.d {
		a.veleroOps.dl = nil
		return
	}
	if dl.verb == vlOpDelete && !dl.busy {
		// Another deletion began, or only Delete object applies now: the header
		// says so.
		if v := a.veleroDeleteView(a.veleroOps.of(dl.d, dl.context)); v.chip != "" || v.nothing || v.path.object() {
			a.veleroOps.dl = nil
			return
		}
	}
	if dl.verb == vlOpResume {
		c.After(time.Second)
	}
	p := a.pal()
	s := a.vlOpSays(dl)
	a.readGuardOf(&dl.guard, cnpgTarget{"Schedule", dl.ns, dl.name}, veleroGroup, s.scope)
	open := overlayDialog(c.Key("velero-op"), p, s.title, s.width, func(_ ui.Element, close func()) {
		dialogHead(c, p, s.title, s.sub, func() {
			if !dl.busy {
				close()
			}
		})
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(14).MinWidth(0).Children(func() { a.vlOpBody(c, p, dl, s, close) })
		})
		dialogFoot(c, p, func() {
			ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				if dl.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if s.incomplete != "" && s.invalid == "" {
					setHint(c, p, s.incomplete)
				}
			})
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, dl.busy) {
				close()
			}
			if a.settingsButton(c.Key("confirm"), s.confirm, cond(s.danger, setDanger, setBrand), !dl.ready(s)) {
				a.sendVeleroOp(dl, s)
			}
		})
	})
	if !open && !dl.busy && a.veleroOps.dl == dl {
		a.veleroOps.dl = nil
	}
}

func (a *App) vlOpBody(c *ui.Context, p *palette, dl *vlOpDialog, s vlOpSay, close func()) {
	ui.Text(c, s.effect).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
	if s.invalid != "" {
		overviewAlert(c, p, &Alert{Title: "This action is not available", Text: s.invalid})
	}
	if s.body != nil {
		ui.Column(c.Key("form")).Gap(10).MinWidth(0).Children(func() { s.body(c, p) })
	}
	pgOpLines(c, p, "warning", s.warnings, true)
	pgOpLines(c, p, "note", s.notes, false)
	if !s.scope.unguarded() {
		ui.Column(c.Key("guard")).MinWidth(0).Children(func() { a.guardView(c, p, &dl.guard, s.scope, dl.busy, close) })
	}
	if s.write != "" {
		ui.Column(c.Key("writes")).Gap(8).MinWidth(0).Children(func() {
			setFold(c, p, "writes", "The API write", &dl.showWrites, func() {
				ui.Column(c).Gap(4).MinWidth(0).PaddingLeft(18).Children(func() {
					setSmall(c, p, s.write)
					previewBlock(c, p, s.detail)
				})
			})
		})
	}
	if s.typed != "" {
		ui.Column(c.Key("confirm-name")).Gap(4).MinWidth(0).Children(func() {
			setSmall(c, p, "Type "+s.typed+" to confirm")
			field.Input(c.Key("typed"), &dl.typed, field.InputProps{Placeholder: s.typed}).Label("Type " + s.typed + " to confirm").FillWidth().Font(fontMono).Disabled(dl.busy)
		})
	}
	if dl.err != nil {
		ui.Column(c.Key("result")).MinWidth(0).Children(func() { overviewAlert(c, p, vlOpFailure(dl)) })
	}
}

// vlOpFailure says how the last attempt ended. A lost answer may hide a write
// that happened. Back up now and Pause/Resume can be confirmed again: the
// first carries the same name and submission, the others find the schedule
// already in that state. Delete backup is opened again instead.
func vlOpFailure(dl *vlOpDialog) *Alert {
	al := &Alert{Tone: ToneUnhealthy, Title: "The action could not be completed", Text: dl.err.Error()}
	if dl.verb == vlOpBackup {
		al.Title = "Could not start the backup"
	}
	if !pgOpLocks(dl.err) {
		return al
	}
	al.Tone = ToneDegraded
	switch dl.verb {
	case vlOpBackup:
		al.Title = "Radar could not tell whether the backup was created"
		al.Text = sentence(al.Text) + " Back up now sends the same request again: if the backup exists, it is not created twice."
	case vlOpDelete:
		al.Title = "Velero may already have been asked to delete this backup. Open Delete backup again to retry: it sends the same request, never a second one."
	default:
		al.Title = "Radar could not tell whether this took effect"
	}
	return al
}

// sendVeleroOp sends what dl reviewed, once.
func (a *App) sendVeleroOp(dl *vlOpDialog, s vlOpSay) {
	if !dl.ready(s) {
		return
	}
	dl.busy, dl.err = true, nil
	o := a.veleroOps.of(dl.d, dl.context)
	var skip *bool
	if act := o.act(); act != nil && dl.skips(act.Resume) {
		yes := true
		skip = &yes
	}
	go func() {
		ctx := context.Background()
		var made string
		var changed bool
		var err error
		switch dl.verb {
		case vlOpBackup:
			made, err = a.client.VeleroBackupNow(ctx, dl.ns, dl.name, dl.version, dl.backup, dl.submission)
		case vlOpDelete:
			made, err = a.client.VeleroDeleteBackup(ctx, dl.ns, dl.name, dl.uid)
		default:
			changed, err = a.client.VeleroSetSchedulePaused(ctx, dl.ns, dl.name, dl.version, dl.verb == vlOpPause, skip)
		}
		a.post(func() {
			dl.busy, dl.err = false, err
			if err != nil {
				log.Printf("[nativeui] Velero operation on %s %s/%s failed: %v", dl.d.item.Kind, dl.ns, dl.name, err)
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				a.veleroChanged()
				return
			}
			if a.veleroOps.dl == dl {
				a.veleroOps.dl = nil
			}
			a.doneVeleroOp(dl, o, made, changed)
			a.veleroChanged()
		})
	}()
}

func (a *App) doneVeleroOp(dl *vlOpDialog, o *vlOpObject, made string, changed bool) {
	t := &feedback.ToastProps{Type: feedback.ToastSuccess}
	switch dl.verb {
	case vlOpDelete:
		// The header follows it from here; an earlier deletion's outcome says
		// nothing of this one.
		o.request = made
		o.deletion = loaded[vlOpDeletion]{gen: o.deletion.gen + 1}
		if a.veleroOps.told == nil {
			a.veleroOps.told = map[string]bool{}
		}
		a.veleroOps.told[dl.context+"\x00"+dl.ns+"\x00"+made] = false
		return
	case vlOpBackup:
		t.Title = "Backup " + made + " created"
		t.Action = "Open"
		t.OnAction = func() {
			if a.context == dl.context {
				a.openRef("Backup", veleroGroup, dl.ns, made)
			}
		}
	default:
		pause := dl.verb == vlOpPause
		t.Title = "Schedule " + dl.name + " " + cond(changed, cond(pause, "paused", "resumed"), "was already "+cond(pause, "paused", "running"))
	}
	a.veleroOps.toast = t
}
