package nativeui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// A restored Cluster: where its restore stands, what Radar reads inside it,
// and the note of what a person checked.

func pgRecDescribeRecovery(r *cnpgsvc.CNPGRecoverySpec) string {
	target := "latest archived WAL"
	if len(r.Target) > 0 {
		keys := make([]string, 0, len(r.Target))
		for k := range r.Target {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			keys[i] = k + " " + fmt.Sprint(r.Target[k])
		}
		target = strings.Join(keys, ", ")
	}
	switch r.SourceKind {
	case "objectStore":
		return "ObjectStore " + orDefault(r.ObjectStore, "?") + " · server " + orDefault(r.ServerName, "?") + " · to " + target
	case "barmanObjectStore":
		return "Barman object store · server " + orDefault(r.ServerName, "?") + " · to " + target
	case "backup":
		// Without a target, an in-tree Backup replays its archive's WAL but a
		// volume snapshot stops at its own end; the method is not read here.
		return "Backup " + orDefault(r.Backup, "?") + cond(len(r.Target) > 0, " · to "+target, "")
	case "volumeSnapshots":
		return "Volume snapshots"
	}
	return "an external source"
}

// cnpgRestoreProgress follows the restore a Cluster was created for. Once it
// is complete it takes one line, with what is left to do.
func (a *App) cnpgRestoreProgress(c *ui.Context, p *palette, d *detailState) {
	a.pollPGRecovery(d)
	l := &d.pg().backups.recovery
	if !l.ok || l.data.Recovery == nil {
		return
	}
	r := l.data
	o := pgRecObserve(r)
	source := "from " + pgRecDescribeRecovery(r.Recovery)
	logs := func(key, label, pod string) {
		if pgHALink(c.Key(key), p, label) {
			a.pgScreenOpenPage("Pod", "", d.namespace, pod, tabLogs)
		}
	}
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Padding(10, 16).Gap(10).Children(func() {
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if o.state == pgRecCompleted {
				webBadge(c, "Restored", ToneHealthy)
				ui.Text(c, source).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0)
				ui.Text(c, "· "+o.detail).FontSize(13).TextColor(p.Text3).Wrap().MinWidth(0)
				return
			}
			switch o.state {
			case pgRecFailed:
				webBadge(c, "Restore failed", ToneUnhealthy)
			case pgRecUnobservable:
				webBadge(c, "Restore", ToneNeutral)
			default:
				webBadge(c, "Restore in progress", ToneNeutral)
			}
			ui.Text(c, o.title).FontSize(13).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
			ui.Text(c, source).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		})
		if o.state == pgRecCompleted {
			a.pgRecStepsView(c, p, d, r.Validation != nil)
			return
		}
		if o.detail != "" {
			ui.Text(c, o.detail).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		}
		shown := false
		for _, pod := range o.pods {
			shown = shown || pod.Name == o.pod
			ui.Row(c.Key("pod:" + pod.UID)).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				monoLines(c, pod.Name, p.Text)
				text := pod.Phase + cond(pod.Job != "", " · Job "+pod.Job, "") + cond(!pod.OwnerVerified, " · Job ownership not verified", "")
				if t := parseTime(pod.StartedAt); !t.IsZero() {
					text += " · started " + ago(t)
				}
				smallLines(c, text, p.Text3)
				for _, ct := range pod.InitContainers {
					pgRecContainerChip(c.Key("i:"+ct.Name), p, ct, true)
				}
				for _, ct := range pod.Containers {
					pgRecContainerChip(c.Key("c:"+ct.Name), p, ct, false)
				}
				logs("logs", "Logs", pod.Name)
			})
		}
		if o.pod != "" && !shown {
			logs("logs", "Logs of "+o.pod, o.pod)
		}
		if pods := r.Coverage["pods"]; pods.State != "ok" {
			why := pods.Reason
			if g := grantText(pods.Grant); g != "" {
				why = "needs " + g
			}
			setHint(c, p, "Recovery Pods not visible: "+why)
		}
		warnings := slices.DeleteFunc(slices.Clone(r.Events), func(e cnpgsvc.CNPGRecoveryEvent) bool { return e.Type != "Warning" })
		if len(warnings) > 0 {
			setSubHeading(c, p, "Warning events")
			for i, e := range warnings[:min(5, len(warnings))] {
				text := e.Reason + " on " + e.Kind + " " + e.Name
				if t := parseTime(e.LastSeen); !t.IsZero() {
					text += " · " + ago(t)
				}
				text += cond(e.Count > 1, fmt.Sprintf(" · ×%d", e.Count), "") + ": " + e.Message
				ui.Text(c.Key(fmt.Sprint("event", i)), text).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			}
		}
		setHint(c, p, "Complete once a full recovery Job completes or a restored instance is ready. Sampled "+ago(parseTime(r.CapturedAt))+".")
	})
}

func pgRecContainerText(ct cnpgsvc.CNPGContainerState) (string, fact) {
	waiting := ct.Reason != "" && ct.Reason != "PodInitializing" && ct.Reason != "ContainerCreating"
	switch {
	case ct.State == "running":
		return orDefault(ct.Reason, ct.State), fact{Tone: ToneHealthy}
	case ct.State == "terminated" && ct.ExitCode == nil:
		return "terminated", fact{Unknown: true}
	case ct.State == "terminated" && *ct.ExitCode == 0:
		return "done", fact{Tone: ToneNeutral}
	case ct.State == "terminated":
		return fmt.Sprintf("exit %d", *ct.ExitCode), fact{Tone: ToneUnhealthy}
	case waiting:
		return ct.Reason, fact{Tone: ToneDegraded}
	}
	return orDefault(ct.Reason, ct.State), fact{Unknown: true}
}

func pgRecContainerChip(c *ui.Context, p *palette, ct cnpgsvc.CNPGContainerState, init bool) {
	text, tone := pgRecContainerText(ct)
	ui.Row(c).Gap(5).Padding(2, 6).Radius(4).Border(1, p.Border).AlignItems(ui.Center).MinWidth(0).Children(func() {
		cnpgDot(c, p, tone)
		if init {
			small(c, "init", p.Text3)
		}
		mono(c, ct.Name, p.Text2)
		small(c, text, p.Text2)
		if ct.Restarts > 0 {
			small(c, fmt.Sprintf("· %d restarts", ct.Restarts), p.Text3)
		}
	})
}

func (a *App) pgRecStepsView(c *ui.Context, p *palette, d *detailState, validated bool) {
	ui.Column(c.Key("next")).Gap(6).PaddingTop(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
		setSubHeading(c, p, "Next steps")
		for _, s := range pgRecNextSteps(validated, d.read.Resource) {
			text, f := "", fact{Unknown: true}
			switch s.state {
			case "done":
				text, f = "done", fact{Tone: ToneHealthy}
			case "partial":
				text, f = "partly done", fact{Tone: ToneDegraded}
			case "todo":
				text, f = "to do", fact{Tone: ToneDegraded}
			}
			ui.Row(c.Key(s.id)).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				cnpgDot(c, p, f)
				if pgHALink(c.Key("go"), p, s.label) {
					a.pgRecStep(d, s.id)
				}
				if text != "" {
					small(c, text, cnpgInk(p, f))
				}
				if s.note != "" {
					smallLines(c, "· "+s.note, p.Text3)
				}
			})
		}
	})
}

func (a *App) pgRecStep(d *detailState, id string) {
	switch id {
	case "connect":
		a.openCNPGAction(cnpgTarget{Kind: "Cluster", Namespace: d.namespace, Name: d.name}, "connect", nil)
	case "validate":
		a.openFull(tabPGBackups)
		a.openPGRecRecord(d)
	case "backup":
		a.openFull(tabPGBackups)
		a.openPGRecGuide(d.namespace, d.name)
	}
}

// ---- What a person checked

var pgRecChecklist = []string{
	"Confirm the databases and roles Radar lists are the ones you expect",
	"Compare row counts of the tables you care about with the source",
	"Check where recovery stopped, as Radar reads it, against the point you needed",
	"Run the application’s own smoke query or health check against it",
}

func (a *App) pgRecValidationPanel(c *ui.Context, p *palette, d *detailState) {
	l := &d.pg().backups.recovery
	if !l.ok || l.data.Recovery == nil {
		if l.err != nil {
			setWarn(c, p, "Could not read the restore of this cluster: "+l.err.Error())
		}
		return
	}
	r := l.data
	note := r.Validation
	ui.Column(c.Key("validation")).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).Padding(10, 16).Wrap().AlignItems(ui.Center).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Restore validation").FontSize(13).FontWeight(600).TextColor(p.Text)
			webBadge(c, cond(note != nil, "Recorded", "Not recorded"), ToneNeutral)
			smallLines(c, "This cluster was restored from "+pgRecDescribeRecovery(r.Recovery), p.Text3)
			if a.settingsButton(c.Key("record"), cond(note != nil, "Record a new note…", "Record validation…"), setBrand, false) {
				a.openPGRecRecord(d)
			}
		})
		if pgRecObserve(r).state == pgRecCompleted || pgRecPrimaryUp(r) {
			a.pgRecChecksView(c.Key("checks"), p, d)
		}
		ui.Column(c.Key("note")).Padding(12, 16).Gap(8).MinWidth(0).Children(func() {
			switch {
			case note != nil:
				pgRecNoteView(c, p, note)
			case r.ValidationError != "":
				pgRecValue(c, "The recorded note cannot be read: "+sentence(r.ValidationError), p.Text2)
			default:
				pgRecValue(c, "Nobody has recorded checking this restore. A restore that came up is one piece of evidence; what someone verified inside it is another.", p.Text2)
			}
			setHint(c, p, "Stored on this Cluster as the "+pgRecValidationAnnotation+" annotation. It is a note, not a test Radar ran, so it never shows as passed.")
		})
	})
}

func pgRecNoteView(c *ui.Context, p *palette, n *cnpgsvc.CNPGRestoreValidation) {
	when := pgRecFormatUTC(n.RecordedAt)
	if t := parseTime(n.RecordedAt); !t.IsZero() {
		when += " (" + ago(t) + ")"
	}
	pgRecRow(c, p, "Recorded", func() {
		pgRecValue(c, "by "+orDefault(n.RecordedBy, "a user Radar could not identify (authentication is off)")+" · "+when, p.Text)
	})
	pgRecRow(c, p, "What was checked", func() { pgRecValue(c, n.Checked, p.Text) })
	if n.TargetTime != "" {
		pgRecRow(c, p, "Recovery target", func() { pgRecValue(c, pgRecFormatUTC(n.TargetTime), p.Text) })
	}
	pgRecRow(c, p, "Source cluster", func() {
		if n.Source == nil {
			pgRecValue(c, "Not named", p.Text3)
			return
		}
		pgRecValue(c, n.Source.Namespace+"/"+n.Source.Name, p.Text)
		monoLines(c, cond(n.Source.UID != "", "uid "+n.Source.UID, "UID not read"), p.Text3)
	})
	pgRecRow(c, p, "Restored cluster", func() { monoLines(c, "uid "+n.Target.UID, p.Text3) })
}

type pgRecRecord struct {
	ns, name, context string
	// reviewed and uid are the Cluster the note is about.
	reviewed, uid string
	denied        bool
	checked       string
	target        string
	source        *veleroRef
	done          bool
	guard         pgOpGuard
	err           error
	open          bool
}

const pgRecNoteMax = 2000 // what the server takes

func (a *App) openPGRecRecord(d *detailState) {
	l := &d.pg().backups.recovery
	r := &pgRecRecord{ns: d.namespace, name: d.name, context: a.context}
	if l.ok && l.data.Recovery != nil {
		r.done = pgRecObserve(l.data).state == pgRecCompleted
		if t, ok := l.data.Recovery.Target["targetTime"].(string); ok {
			if at := parseTime(t); !at.IsZero() {
				r.target = at.UTC().Format("2006-01-02 15:04:05")
			}
		}
		r.source = pgRecLiveSource(d, l.data.Cluster.UID)
	}
	a.cnpgRestore.record = r
}

// pgRecLiveSource is the live Cluster the restored one recovered from, nil
// when none can be attributed.
func pgRecLiveSource(d *detailState, uid string) *veleroRef {
	w := d.pg().data
	restored := pgRecFind(w.Objects["clusters"], d.namespace, d.name)
	if restored == nil || str(restored, "metadata", "uid") != uid {
		return nil
	}
	for _, cl := range w.Objects["clusters"] {
		if pgRecIs(cl, cnpgGroup) && pgRecRestoredFrom(restored, cl, w.Objects["backups"]) {
			return &veleroRef{Kind: "Cluster", Group: cnpgGroup, Namespace: d.namespace, Name: str(cl, "metadata", "name")}
		}
	}
	return nil
}

func (a *App) pgRecRecordView(c *ui.Context) {
	r := a.cnpgRestore.record
	if r == nil {
		return
	}
	d := a.detail
	if a.pgRecForeign(r.context) || d == nil || !isCNPGCluster(d.item) || d.namespace != r.ns || d.name != r.name {
		a.cnpgRestore.record = nil
		return
	}
	p := a.pal()
	if caps := &d.pg().caps; r.uid == "" && caps.ok {
		r.reviewed, r.uid = caps.data.Context, caps.data.UID
		// Reload needs the same grant (patch clusters), so its permission
		// answers for this write.
		r.denied = caps.data.Actions.Reload.Permission == "denied"
	}
	target := cnpgTarget{Kind: "Cluster", Namespace: r.ns, Name: r.name}
	path := `metadata.annotations["` + pgRecValidationAnnotation + `"]`
	scope := pgOpScope{kind: "metadata", paths: []string{path}}
	a.readGuard(&r.guard, target, scope)
	at, valid := pgRecParseTarget(r.target, false)
	incomplete := ""
	switch {
	case r.uid == "":
		incomplete = "Loading…"
	case strings.TrimSpace(r.checked) == "":
		incomplete = "Describe what you checked."
	case strings.TrimSpace(r.target) != "" && !valid:
		incomplete = "The recovery target is not a valid time."
	}
	// The note does not act on the database, so a write to the Cluster whose
	// outcome is unknown does not hold it back.
	lock := "validation\x00" + a.cnpgOps.key(target, r.context)
	a.pgRecDialog(c, p, pgRecForm{
		key: "cnpg-record", title: "Record restore validation", target: target, context: r.reviewed,
		effect:     "Writes your note, your user name and the time onto this Cluster as an annotation. It records that you checked; it does not claim the restore passed.",
		confirm:    "Record note",
		warnings:   cond(r.done, nil, []string{"The restore has not completed yet; record what you checked once it has."}),
		disabled:   cond(r.denied, "Recording needs patch clusters in "+r.ns, ""),
		incomplete: incomplete, err: r.err, guard: &r.guard, scope: scope, lock: lock, open: &r.open,
		writes: []pgOpWrite{{"patch Cluster " + r.ns + "/" + r.name + " metadata",
			path + ` = {"checked": …, "recordedBy": <you>, "recordedAt": <now>, "source": …, "target": …}`}},
		review: func() { r.uid, r.err = "", nil },
		closed: func() { a.cnpgRestore.record = nil },
		submit: func() {
			r.err = nil
			params := map[string]any{"checked": strings.TrimSpace(r.checked)}
			if valid {
				params["targetTime"] = at.UTC().Format(time.RFC3339)
			}
			if r.source != nil {
				params["source"] = map[string]any{"namespace": r.source.Namespace, "name": r.source.Name}
			}
			body := map[string]any{"reviewedContext": r.reviewed, "uid": r.uid, "params": params}
			a.pgRecWrite(lock, func(ctx context.Context) error {
				_, err := a.client.CNPGRestoreNote(ctx, r.ns, r.name, body)
				return err
			}, func() {
				a.notice = "Validation note recorded"
				if a.cnpgRestore.record == r {
					a.cnpgRestore.record = nil
				}
			}, func(err error) { r.err = err })
		},
		body: func() {
			ui.Column(c.Key("things")).Gap(2).MinWidth(0).Children(func() {
				setSmall(c, p, "Things worth checking")
				for i, t := range pgRecChecklist {
					ui.Text(c.Key(i), "• "+t).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				}
			})
			ui.Column(c.Key("checked")).Gap(4).MinWidth(0).Children(func() {
				label := "What you checked, and what you found"
				setSmall(c, p, label)
				t := field.TextArea(c.Key("in"), &r.checked, field.TextAreaProps{MinRows: 5,
					Placeholder: "e.g. orders: 1,204,332 rows (source 1,204,340 at target); newest order 09:59:58 UTC"}).Label(label).FillWidth()
				if t.Changed() {
					if runes := []rune(r.checked); len(runes) > pgRecNoteMax {
						r.checked = string(runes[:pgRecNoteMax])
					}
				}
			})
			ui.Column(c.Key("target")).Gap(4).MinWidth(0).Children(func() {
				label := "Recovery target (UTC, optional)"
				setSmall(c, p, label)
				field.Input(c.Key("in"), &r.target, field.InputProps{Placeholder: "YYYY-MM-DD HH:MM:SS"}).Label(label).Width(220).AlignSelf(ui.Start)
				if valid {
					setHint(c, p, "Your time: "+pgRecLocal(at))
				}
			})
			text := "no live source Cluster could be attributed to this recovery; the note records none"
			if r.source != nil {
				text = r.source.Namespace + "/" + r.source.Name + " (its UID is read and recorded by the server)"
			}
			setHint(c, p, "Source cluster: "+text)
		},
	})
}

func pgRecLocal(t time.Time) string { return t.Local().Format("Jan 2, 2006, 15:04:05 (UTC-07:00)") }

// ---- What Radar reads in the restored databases

func (a *App) readPGRestoreChecks(d *detailState) {
	b := &d.pg().backups
	b.checked = true
	l := &b.checks
	l.gen++
	gen := l.gen
	l.loading = true
	go func() {
		v, err := a.client.CNPGRestoreChecks(context.Background(), d.namespace, d.name)
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = v, true
			}
		})
	}()
}

func (a *App) pgRecChecksView(c *ui.Context, p *palette, d *detailState) {
	b := &d.pg().backups
	if !b.checked {
		a.readPGRestoreChecks(d)
	}
	l := &b.checks
	r := l.data
	ui.Column(c).Padding(12, 16).Gap(8).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			setSubHeading(c, p, "What Radar reads in it")
			if l.ok && r.Pod != "" && r.State == "ok" {
				smallLines(c, r.Pod+" · "+orDefault(ago(parseTime(r.CapturedAt)), "just now")+" · fixed read-only SQL over your pods/exec", p.Text3)
			}
			if setLink(c, p, "again", cond(l.loading, "Reading…", "Read again"), l.loading) {
				a.readPGRestoreChecks(d)
			}
		})
		if l.ok && l.err != nil {
			setWarn(c, p, "Could not read it again: "+l.err.Error())
		}
		switch {
		case !l.ok && l.err != nil:
			setWarn(c, p, "Could not read it: "+l.err.Error())
		case !l.ok:
			setHint(c, p, "Reading the restored primary…")
		case r.State == "denied":
			pgRecValue(c, "Reading inside the restored databases needs "+orDefault(grantText(r.Permission.Grant), "create pods/exec in namespace "+d.namespace)+".", p.Text2)
		case r.State != "ok" || r.CNPGRestoreFacts == nil:
			pgRecValue(c, "Could not read the primary"+cond(r.Pod != "", " "+r.Pod, "")+": "+sentence(orDefault(r.Error, r.State)), p.Text3)
		default:
			pgRecChecksFacts(c, p, r)
		}
	})
}

func pgRecCountList(names []string, total int) string {
	const shown = 6
	out := strings.Join(names[:min(shown, len(names))], ", ")
	if total > shown {
		out += fmt.Sprintf(" and %d more", total-shown)
	}
	return out
}

func pgRecRows(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("about %.1f M rows", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("about %d k rows", (n+500)/1000)
	}
	return fmt.Sprintf("about %d rows", n)
}

func pgRecContents(t *cnpgsvc.CNPGDatabaseContents) (text, largest, note string) {
	rows := pgRecRows(t.EstimatedRows) + cond(t.NoEstimate > 0, " (partial estimate)", "")
	if t.NoEstimate > 0 && t.EstimatedRows == 0 {
		rows = "Row estimate unavailable"
	}
	var top []string
	for _, x := range t.Largest[:min(3, len(t.Largest))] {
		s := x.Name + " " + cnpgBytes(float64(x.Bytes))
		if x.EstimatedRows != nil {
			s += " (" + strings.Replace(pgRecRows(*x.EstimatedRows), "about ", "~", 1) + ")"
		}
		top = append(top, s)
	}
	note = "Row counts are the planner’s estimates, which can be stale"
	if t.NoEstimate > 0 {
		note += fmt.Sprintf("; %d without an estimate, so not counted", t.NoEstimate)
	}
	return plural(t.Tables, "table", "tables") + " · " + rows, strings.Join(top, " · "), note + "."
}

func pgRecChecksFacts(c *ui.Context, p *palette, r cnpgsvc.CNPGRestoreChecksResponse) {
	pgRecRow(c, p, "State", func() {
		if r.InRecovery {
			pgRecValue(c, "Still in recovery: it does not accept writes yet", p.Warning)
			return
		}
		pgRecValue(c, fmt.Sprintf("Out of recovery, on timeline %d", r.Timeline), p.Text)
	})
	pgRecRow(c, p, "Where recovery stopped", func() {
		switch {
		case r.HistoryMissing:
			pgRecValue(c, fmt.Sprintf("No timeline history: timeline %d never switched", r.Timeline), p.Text3)
		case len(r.History) == 0:
			pgRecValue(c, "The history file lists no switches", p.Text3)
		}
		history := slices.Clone(r.History)
		slices.Reverse(history)
		for i, sw := range history[:min(4, len(history))] {
			ui.Column(c.Key(i)).MinWidth(0).Children(func() {
				monoLines(c, fmt.Sprintf("timeline %d → %d at %s", sw.From, sw.To, sw.SwitchLSN), p.Text3)
				pgRecValue(c, pgRecStopText(sw.Reason), p.Text)
			})
		}
		pgRecNoteText(c, p, "Declared target: "+pgRecDeclaredTarget(r.Target)+". From the current timeline’s history file, newest first; later switches are failovers or switchovers since the restore.")
	})
	pgRecRow(c, p, "Databases", func() {
		var names []string
		for _, x := range r.Databases {
			names = append(names, x.Name+" "+cnpgBytes(float64(x.Bytes)))
		}
		if len(names) == 0 {
			pgRecValue(c, "None besides the templates", p.Text3)
			return
		}
		pgRecValue(c, pgRecCountList(names, max(r.DatabaseCount, len(names))), p.Text)
	})
	pgRecRow(c, p, "Roles", func() {
		var names []string
		for _, x := range r.Roles {
			names = append(names, x.Name)
		}
		if len(names) == 0 {
			pgRecValue(c, "None", p.Text3)
			return
		}
		pgRecValue(c, pgRecCountList(names, max(r.RoleCount, len(names))), p.Text)
	})
	pgRecRow(c, p, orDefault(r.Database, "Contents"), func() {
		if r.Contents == nil {
			why := "unknown reason"
			if r.ContentsSource != nil {
				why = orDefault(r.ContentsSource.Error, why)
			}
			pgRecValue(c, "Not read: "+why, p.Text3)
			return
		}
		text, largest, note := pgRecContents(r.Contents)
		pgRecValue(c, text, p.Text)
		if largest != "" {
			pgRecNoteText(c, p, "Largest: "+largest).TextColor(p.Text2)
		}
		pgRecNoteText(c, p, note)
	})
	setHint(c, p, "This describes what is there, not whether it is what you expected. The bootstrap database and owner exist whether or not the backup held them: CloudNativePG creates them when missing.")
}

var pgRecStops = []struct {
	re   *regexp.Regexp
	text string
}{
	{regexp.MustCompile(`^(before|after) transaction (\d+)$`), "stopped $1 transaction $2"},
	{regexp.MustCompile(`^(before|after) LSN ([0-9A-Fa-f]+/[0-9A-Fa-f]+)$`), "stopped $1 LSN $2"},
	{regexp.MustCompile(`^at restore point "(.*)"$`), "stopped at restore point “$1”"},
	{regexp.MustCompile(`^(before|after) (\d{4}-\d{2}-\d{2} .+)$`), "stopped $1 the transaction that committed at $2"},
}

// pgRecStopText is a timeline switch's reason in words. PostgreSQL writes it
// when it promotes; "no recovery target specified" is also what a failover or
// switchover writes.
func pgRecStopText(reason string) string {
	r := strings.TrimSpace(reason)
	for _, s := range pgRecStops {
		if s.re.MatchString(r) {
			return s.re.ReplaceAllString(r, s.text)
		}
	}
	switch r {
	case "reached consistency":
		return "stopped as soon as it was consistent (immediate target)"
	case "no recovery target specified":
		return "promoted without a recovery target: it replayed all the WAL it had (a failover or switchover reads the same)"
	}
	return orDefault(r, "no reason recorded")
}

// pgRecDeclaredTarget is spec.bootstrap.recovery.recoveryTarget in words.
func pgRecDeclaredTarget(t map[string]any) string {
	if t == nil {
		return "None: replay all the WAL the archive holds"
	}
	var parts []string
	for _, f := range [][3]string{{"targetTime", "time ", ""}, {"targetLSN", "LSN ", ""}, {"targetXID", "transaction ", ""}, {"targetName", "restore point “", "”"},
		{"targetImmediate", "as soon as consistent", ""}, {"targetTLI", "timeline ", ""}, {"backupID", "from backup ", ""}, {"exclusive", "exclusive", ""}} {
		switch v := t[f[0]].(type) {
		case string:
			parts = append(parts, f[1]+v+f[2])
		case bool:
			if v {
				parts = append(parts, f[1])
			}
		}
	}
	return orDefault(strings.Join(parts, " · "), "Declared without a target field")
}
