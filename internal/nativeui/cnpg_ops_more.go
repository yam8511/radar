package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"sigs.k8s.io/yaml"
)

// The confirmations beside the Cluster's own: destroying an instance, signals
// to a session, the declared volume size, ScheduledBackups and Poolers.

// ---- Destroy an instance

func (a *App) pgOpDestroySpec(dl *pgOpDialog) pgOpSpec {
	pl, pod, keep := dl.plan, dl.params["instance"], dl.keep == "keep"
	ns, cluster := dl.t.Namespace, dl.t.Name
	fenced := pl.Facts.FencedInstances.All || slices.Contains(pl.Facts.FencedInstances.Instances, pod)
	offer := false
	if dl.caps != nil && !fenced {
		per, ok := dl.caps.InstanceActions[pod]
		offer = ok && per.Fence.Allowed
	}
	names := make([]string, len(pl.PVCs))
	pvcs := make([]map[string]any, len(pl.PVCs))
	for i, v := range pl.PVCs {
		names[i] = v.Name
		pvcs[i] = map[string]any{"name": v.Name, "uid": v.UID}
	}
	jobs := pl.Jobs
	if jobs == nil {
		jobs = []cnpgsvc.CNPGReviewedObject{}
	}
	s := pgOpSpec{title: "Destroy instance " + pod + "?", confirm: cond(keep, "Destroy, keep volumes", "Destroy instance"),
		typed: pod, danger: true, scope: pgOpScope{kind: "none"},
		params: map[string]any{"pod": pod, "podUID": pl.PodUID, "keepPVC": keep, "pvcs": pvcs, "jobs": jobs}}
	after := " The operator then creates a new instance with a new name and fresh volumes, which joins as a standby."
	if keep {
		s.effect = "Deletes the Pod " + pod + " and detaches its volumes from the cluster, keeping their data." + after
	} else {
		s.effect = "Deletes the Pod " + pod + " and its volumes" + cond(len(names) > 0, " ("+strings.Join(names, ", ")+")", "") + "; their data is gone." + after
	}
	for _, v := range pl.PVCs {
		claim := "PersistentVolumeClaim " + ns + "/" + v.Name
		switch {
		case keep && v.Owned:
			s.writes = append(s.writes, pgOpWrite{"update " + claim, "ownerReferences: Cluster " + cluster + " removed\nmetadata.annotations[\"cnpg.io/pvcStatus\"] = \"detached\""})
		case keep:
			s.writes = append(s.writes, pgOpWrite{"leave " + claim, "already detached"})
		default:
			s.writes = append(s.writes, pgOpWrite{"delete " + claim, "preconditions.uid = " + string(v.UID)})
		}
	}
	jobText := "none now"
	if !pl.JobsReadable {
		jobText = "not readable; review is unavailable"
	} else if len(pl.Jobs) > 0 {
		lines := make([]string, len(pl.Jobs))
		for i, j := range pl.Jobs {
			lines[i] = j.Name + " · preconditions.uid = " + string(j.UID)
		}
		jobText = strings.Join(lines, "\n")
	}
	s.writes = append(s.writes,
		pgOpWrite{"delete Pod " + ns + "/" + pod, cond(pl.PodUID != "", "preconditions.uid = "+pl.PodUID, "the Pod no longer exists")},
		pgOpWrite{"delete reviewed Jobs of " + pod, jobText},
		pgOpWrite{"patch Cluster " + ns + "/" + cluster, `metadata.annotations["cnpg.io/fencedInstances"]: ` + pod + ` removed (unless fenced with ["*"])`})
	s.notes = []string{
		"The volumes are handled before the Pod, as kubectl cnpg destroy does, so the operator never recreates this Pod on them.",
		cond(offer, "Once "+pod+` is destroyed its name is removed from the fence (a fence on every instance, ["*"], stays).`,
			pod+` must be fenced first; its name is removed from the fence once it is destroyed (a fence on every instance, ["*"], stays).`),
		"Use this for a standby that cannot rejoin (for example after a failed pg_rewind or a corrupted volume). A plain restart deletes only the Pod and keeps the volumes attached.",
		"Only volumes owned by this Cluster or detached by Radar from this Cluster are included.",
	}
	if keep {
		s.notes = append(s.notes, "Kept volumes stay in the namespace, no longer owned by the cluster; delete them yourself once you no longer need them.")
	}
	why := pgOpReason(cond(keep, pl.Actions.Keep, pl.Actions.Delete))
	if why != "" && offer {
		// The form says what to do instead, with the way to do it.
		s.incomplete = "Fence " + pod + " first."
	} else {
		s.invalid = why
	}
	s.body = func(c *ui.Context, p *palette) {
		if offer {
			ui.Row(c.Key("fence-first")).Gap(12).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, pod+" must be fenced before it is destroyed: the operator never promotes a fenced instance, so a failover cannot make it primary meanwhile.").
					FontSize(13).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
				if a.settingsButton(c.Key("go"), "Fence "+pod+" first", setBrand, false) {
					a.openCNPGAction(dl.t, "fence", map[string]string{"instance": pod})
				}
			})
		}
		setSmall(c, p, "Volumes of "+pod)
		switch {
		case !pl.PVCsReadable:
			setHint(c, p, "Not readable: "+pl.PVCReason)
		case len(pl.PVCs) == 0:
			setHint(c, p, "None found for this instance.")
		}
		for _, v := range pl.PVCs {
			about := slices.DeleteFunc([]string{v.Role, v.Tablespace, v.Capacity, v.StorageClass, cond(v.Detached, "detached earlier", "")}, func(x string) bool { return x == "" })
			ui.Column(c.Key("pvc:" + v.Name)).Gap(1).PaddingLeft(12).MinWidth(0).Children(func() {
				ui.Text(c, v.Name).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
				setHint(c, p, strings.Join(about, " · "))
			})
		}
		ui.Column(c.Key("fate")).Gap(6).MinWidth(0).Children(func() {
			choice.Radio(c.Key("delete"), &dl.keep, "delete", "Delete them", choice.RadioProps{})
			pgOpUnder(c, p, "The data on this standby is lost; the primary and the other standbys are unaffected.")
			choice.Radio(c.Key("keep"), &dl.keep, "keep", "Keep them, detached (--keep-pvc)", choice.RadioProps{})
			pgOpUnder(c, p, "For inspecting the old data; they still use storage.")
		})
	}
	s.track = func(cnpgsvc.CNPGActionResult) *pgOp {
		before := make([]string, len(pl.Facts.Instances))
		for i, x := range pl.Facts.Instances {
			before[i] = x.Pod
		}
		return &pgOp{kind: "destroyInstance", label: "Destroy " + pod, target: pod, targetUID: pl.PodUID, base: pgOpBaseline{instances: before}}
	}
	return s
}

// ---- Signals to a session

func pgOpSignalSpec(dl *pgOpDialog) pgOpSpec {
	pod, start, terminate := dl.params["pod"], dl.params["backendStart"], dl.verb == "terminateBackend"
	s := pgOpSpec{title: pgOpTitle(dl), confirm: cond(terminate, "Terminate backend", "Stop query"), danger: terminate, scope: pgOpScope{kind: "none"}}
	pid, err := strconv.Atoi(dl.params["pid"])
	if err != nil || pod == "" || start == "" {
		s.invalid = "The session was not read completely; read the sessions again."
		return s
	}
	fn := cond(terminate, "pg_terminate_backend", "pg_cancel_backend")
	if terminate {
		s.typed = strconv.Itoa(pid)
		s.effect = "Ends the session of " + orDefault(dl.params["user"], "this user") + " on " + pod + ". Its open transaction is rolled back — work it did since the transaction began is lost — and its locks are released. The client sees its connection close."
		if age := dl.params["xactAge"]; age != "" {
			s.warnings = append(s.warnings, "The transaction has been open for "+age+".")
		}
	} else {
		s.effect = fmt.Sprintf("Stops the statement backend %d is running on %s. The client gets an error for that statement; the session and its transaction stay open.", pid, pod)
		if strings.HasPrefix(dl.params["state"], "idle in transaction") {
			s.warnings = append(s.warnings, "This session is idle in a transaction: it is running no statement, so cancelling does nothing and it keeps its locks. Terminate it to release them.")
		}
	}
	s.notes = []string{fmt.Sprintf("Sent only if backend %d still has the start time you reviewed (%s); a reused pid is a different session and is left alone.", pid, start)}
	s.writes = []pgOpWrite{{"exec psql in Pod " + dl.t.Namespace + "/" + pod + " (container postgres)",
		fmt.Sprintf("SELECT %s(pid) FROM pg_stat_activity\nWHERE pid = %d AND backend_start = '%s'\n  AND backend_type = 'client backend'", fn, pid, start)}}
	s.params = map[string]any{"pod": pod, "podUID": dl.params["podUID"], "pid": pid, "backendStart": start}
	about := slices.DeleteFunc([]string{dl.params["user"], dl.params["database"], dl.params["state"]}, func(x string) bool { return x == "" })
	if len(about) > 0 || dl.params["query"] != "" {
		s.body = func(c *ui.Context, p *palette) {
			if len(about) > 0 {
				setSmall(c, p, strings.Join(about, " · "))
			}
			if q := dl.params["query"]; q != "" {
				previewBlock(c, p, q)
			}
		}
	}
	return s
}

// ---- The declared volume size

// resizeTarget is the declaration the dialog was opened on.
func (dl *pgOpDialog) resizeTarget() *cnpgsvc.CNPGStorageTarget {
	if dl.storage == nil {
		return nil
	}
	role := map[string]string{"data": "PG_DATA", "wal": "PG_WAL", "tablespace": "PG_TABLESPACE"}[dl.params["role"]]
	space := dl.params["tablespace"]
	if claim := dl.params["claim"]; claim != "" {
		for _, i := range dl.storage.Instances {
			for _, v := range i.Volumes {
				if v.Claim == claim {
					role, space = v.Role, v.Tablespace
				}
			}
		}
	}
	for i := range dl.storage.Expansion.Targets {
		if t := &dl.storage.Expansion.Targets[i]; t.Role == role && (role != "PG_TABLESPACE" || t.Tablespace == space) {
			return t
		}
	}
	return nil
}

func (a *App) pgOpResizeSpec(dl *pgOpDialog) pgOpSpec {
	s := pgOpSpec{title: pgOpTitle(dl), confirm: "Review manifest", scope: pgOpScope{kind: "spec"}}
	t := dl.resizeTarget()
	if t == nil {
		s.invalid = "The Cluster does not declare this volume’s size."
		return s
	}
	var vols []cnpgsvc.CNPGStorageVolume
	for _, i := range dl.storage.Instances {
		vols = append(vols, i.Volumes...)
	}
	restore := "unknown"
	if d := a.detail; d != nil && isCNPGCluster(d.item) && d.namespace == dl.t.Namespace && d.name == dl.t.Name {
		restore = a.pgRestoreState(d)
	}
	verdict := pgExpansionOf(pgTargetVolumes(*t, vols), restore, false)
	s.title = "Edit declared " + cnpgVolumeRole(t.Role, t.Tablespace) + " size of " + dl.t.Name + "?"
	s.scope.paths = []string{t.Field}
	s.effect = "Changes " + t.Field + " from " + orDefault(t.Declared, "unset") + " to the size you enter. " + verdict.text
	s.body = func(c *ui.Context, p *palette) {
		pgOpLabelled(c.Key("size"), p, "New size", func() {
			field.Input(c, &dl.size, field.InputProps{Placeholder: "20Gi"}).Label("New size").Width(160).Font(fontMono)
		})
	}
	cur, _ := quantityValue(t.Declared)
	next, ok := quantityValue(strings.TrimSpace(dl.size))
	switch patch := dl.caps.Actions.Reload; {
	case patch.Permission == "denied":
		s.invalid = "Needs " + orDefault(grantText(patch.Grant), "patch clusters")
	case patch.Permission == "unknown":
		s.invalid = "Patch permission could not be checked."
	case dl.caps.Facts.Terminating:
		s.invalid = "The Cluster is being deleted."
	case dl.caps.Operator.WebhookRejects != nil && *dl.caps.Operator.WebhookRejects:
		s.invalid = "The API server would reject it: " + dl.caps.Operator.WebhookReason
	case !ok || next <= 0:
		s.incomplete = "Enter a size such as 20Gi."
	case cur > 0 && next <= cur:
		s.incomplete = "CloudNativePG only grows volumes; enter more than " + t.Declared + "."
	}
	s.proceed = func() {
		text, err := yaml.Marshal(pgOpResizeManifest(dl.object, *t, strings.TrimSpace(dl.size)))
		if err != nil {
			dl.err = &APIError{Code: "invalid", Message: "The manifest could not be written: " + err.Error()}
			return
		}
		a.cnpgOps.dl = nil
		a.startCreateWith(a.cnpgKindItem("Cluster"), "# Sets "+t.Field+" on "+dl.t.Name+". Server-side apply changes only the fields below;\n"+
			"# the operator then resizes each instance's claim if its StorageClass allows expansion.\n"+string(text))
	}
	return s
}

// pgOpResizeManifest applies the size alone. Tablespaces are a list the CRD
// does not merge by key, so the whole list is sent with one size changed.
func pgOpResizeManifest(cluster map[string]any, t cnpgsvc.CNPGStorageTarget, size string) map[string]any {
	path := []string{"size"}
	if strings.HasSuffix(t.Field, ".pvcTemplate.resources.requests.storage") {
		path = []string{"pvcTemplate", "resources", "requests", "storage"}
	}
	spec := map[string]any{}
	if t.Role == "PG_TABLESPACE" {
		spaces := []any{}
		for _, ts := range list(cluster, "spec", "tablespaces") {
			if str(ts, "name") == t.Tablespace {
				next := map[string]any{}
				for k, v := range ts {
					next[k] = v
				}
				storage, _ := dig(ts, "storage").(map[string]any)
				next["storage"] = pgOpWith(storage, path, size)
				ts = next
			}
			spaces = append(spaces, ts)
		}
		spec["tablespaces"] = spaces
	} else {
		spec[cond(t.Role == "PG_WAL", "walStorage", "storage")] = pgOpWith(nil, path, size)
	}
	return map[string]any{"apiVersion": cnpgGroup + "/v1", "kind": "Cluster",
		"metadata": map[string]any{"name": str(cluster, "metadata", "name"), "namespace": str(cluster, "metadata", "namespace")}, "spec": spec}
}

// pgOpWith is m with the value at path, sharing nothing it changes.
func pgOpWith(m map[string]any, path []string, v any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for k, x := range m {
		out[k] = x
	}
	if len(path) == 1 {
		out[path[0]] = v
		return out
	}
	inner, _ := out[path[0]].(map[string]any)
	out[path[0]] = pgOpWith(inner, path[1:], v)
	return out
}

// ---- ScheduledBackups

func (a *App) pgOpScheduleSpec(dl *pgOpDialog) pgOpSpec {
	if dl.verb == "setSchedule" {
		return a.pgOpEditScheduleSpec(dl)
	}
	f, acts := dl.schedule.Facts, dl.schedule.Actions
	ns, name := dl.t.Namespace, dl.t.Name
	patch := "patch ScheduledBackup " + ns + "/" + name
	s := pgOpSpec{title: pgOpTitle(dl), scope: pgOpScope{kind: "spec", paths: []string{"spec.suspend"}}}
	switch dl.verb {
	case "run":
		s.confirm, s.scope, s.invalid = "Create Backup", pgOpScope{kind: "create-child"}, pgOpReason(acts.Run)
		s.effect = "Creates one Backup of " + f.Cluster + " with this schedule's method, plugin, online and target settings. The schedule itself is not changed and its next run still happens on time."
		s.writes = []pgOpWrite{{"create Backup " + ns + "/" + name + "-manual-<timestamp>", "spec copied from the ScheduledBackup (method, pluginConfiguration, online, onlineConfiguration, target)"}}
		s.notes = []string{"This Backup is not owned by the schedule, so it outlives it."}
		s.success = func(r cnpgsvc.CNPGActionResult) string { return "Backup " + r.Backup + " requested." }
		s.track = func(r cnpgsvc.CNPGActionResult) *pgOp {
			if r.Backup == "" {
				return nil
			}
			return &pgOp{kind: "run", label: "Backup " + r.Backup + " (from " + name + ")", cluster: f.Cluster, clusterUID: f.ClusterUID, target: r.Backup}
		}
	case "suspend":
		s.confirm, s.invalid = "Suspend", pgOpReason(acts.Suspend)
		s.effect = "No new backups of " + f.Cluster + " are taken on this schedule until it is resumed."
		s.writes = []pgOpWrite{{patch, "spec.suspend = true"}}
		s.success = func(cnpgsvc.CNPGActionResult) string { return name + " suspended." }
	default:
		s.confirm, s.invalid = "Resume", pgOpReason(acts.Resume)
		s.effect = "Backups of " + f.Cluster + " are taken on this schedule again."
		s.writes = []pgOpWrite{{patch, "spec.suspend = false"}}
		if at := parseTime(f.NextScheduleTime); f.CatchUp || !at.IsZero() && at.Before(time.Now()) {
			s.notes = []string{"The next run is overdue, so the operator takes one catch-up backup right away. Missed runs are not replayed."}
		}
		s.success = func(cnpgsvc.CNPGActionResult) string { return name + " resumed." }
	}
	return s
}

func (c *Client) pgOpSchedulePreview(ctx context.Context, namespace, name, schedule string) (cnpgsvc.CNPGSchedulePreview, error) {
	var out cnpgsvc.CNPGSchedulePreview
	err := c.do(ctx, http.MethodGet, cnpgPath("scheduledbackups", namespace, name)+"/schedule-preview", url.Values{"schedule": {schedule}}, &out)
	return out, err
}

const pgOpAdvanced = "Advanced cron"

func (a *App) pgOpEditScheduleSpec(dl *pgOpDialog) pgOpSpec {
	f := dl.schedule.Facts
	next := strings.TrimSpace(dl.draft)
	settled := dl.checked == next && dl.preview.ok && dl.preview.data.Schedule == next && !dl.preview.loading
	pv := dl.preview.data
	s := pgOpSpec{title: pgOpTitle(dl), confirm: "Save schedule", scope: pgOpScope{kind: "spec", paths: []string{"spec.schedule"}},
		effect: "Backups of " + f.Cluster + " are taken on the new schedule. Method, target and other settings are unchanged.",
		writes: []pgOpWrite{{"patch ScheduledBackup " + dl.t.Namespace + "/" + dl.t.Name, fmt.Sprintf("spec.schedule = %q (was %q)", next, f.Schedule)}},
		params: map[string]any{"schedule": next}}
	s.success = func(cnpgsvc.CNPGActionResult) string { return dl.t.Name + " now runs on " + next + "." }
	s.invalid = pgOpReason(dl.schedule.Actions.SetSchedule)
	failed := dl.checked == next && dl.preview.err != nil
	switch {
	case dl.badTime:
		s.incomplete = "Enter the time as HH:MM"
	case next == "":
		s.incomplete = "Enter a schedule"
	case next == f.Schedule:
		s.incomplete = "The schedule is unchanged"
	case failed:
		s.incomplete = "The schedule could not be checked"
	case !settled:
		s.incomplete = "Checking the schedule…"
	case !pv.Valid:
		s.incomplete = "The operator cannot run this schedule"
	}
	declared := pv.Clock != nil && pv.Clock.Declared
	if settled && pv.Valid && pv.RunsImmediately {
		s.warnings = []string{cond(declared, "The declared operator clock indicates a due run: saving can create one backup right away.",
			"The UTC estimate indicates a due run. The operator clock is not verified, so saving may create one backup right away.")}
	}
	s.body = func(c *ui.Context, p *palette) {
		a.pgOpScheduleInput(c, p, dl)
		a.pgOpCheckSchedule(c, dl, next)
		switch {
		case next == "":
		case failed:
			ui.Row(c.Key("check-failed")).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
				setHint(c, p, "The schedule could not be checked: "+dl.preview.err.Error())
				if setLink(c, p, "recheck", "Check again", false) {
					dl.checked = ""
				}
			})
		case dl.preview.ok:
			box := ui.Column(c.Key("preview")).Gap(4).Padding(8, 10).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0)
			if !settled {
				box.Opacity(0.6)
			}
			box.Children(func() { pgOpPreviewFacts(c, p, pv) })
		default:
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
		setHint(c, p, "Checked by Radar with the parser CloudNativePG uses; the operator's admission webhook checks it again on save.")
	}
	return s
}

// pgOpCheckSchedule asks the server how the operator would read the draft,
// once typing has paused.
func (a *App) pgOpCheckSchedule(c *ui.Context, dl *pgOpDialog, next string) {
	if next == "" || next == dl.checked {
		return
	}
	if next != dl.drafted {
		dl.drafted, dl.draftedAt = next, time.Now()
	}
	if wait := chartDebounce - time.Since(dl.draftedAt); wait > 0 {
		c.After(wait)
		return
	}
	dl.checked = next
	l := &dl.preview
	l.gen++
	gen := l.gen
	l.loading, l.err = true, nil
	go func() {
		v, err := a.client.pgOpSchedulePreview(context.Background(), dl.t.Namespace, dl.t.Name, next)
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

func pgOpPreviewFacts(c *ui.Context, p *palette, pv cnpgsvc.CNPGSchedulePreview) {
	if !pv.Valid {
		setWarn(c, p, "Not a schedule the operator can run: "+pv.Error)
		return
	}
	declared := pv.Clock != nil && pv.Clock.Declared
	if pv.Description != "" {
		ui.Text(c, pv.Description+cond(declared, "", " · UTC estimate")).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0)
	}
	setSmall(c, p, cond(declared, "Calculated upcoming times", "Estimated upcoming times"))
	for i, r := range pv.NextRuns {
		text := r
		if t := parseTime(r); !t.IsZero() {
			text = t.UTC().Format("2006-01-02 15:04:05") + " UTC · your time " + t.Local().Format("2006-01-02 15:04:05")
		}
		ui.Text(c.Key("run:"+r), cond(i == 0 && pv.RunsImmediately, "due ("+text+")", text)).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0)
	}
	setHint(c, p, pgRecBasis(pv))
}

var pgOpWeekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// pgOpScheduleInput edits the draft as Daily, Weekly or Monthly while it has
// that form, and as a cron expression otherwise.
func (a *App) pgOpScheduleInput(c *ui.Context, p *palette, dl *pgOpDialog) {
	if dl.form.frequency == "" {
		form, simple := pgRecSimpleOf(dl.draft)
		if !simple {
			form = pgRecSimple{pgOpAdvanced, "02:00", "1"}
		}
		dl.form = form
	}
	f, changed := &dl.form, false
	opts := func(values []string, labels []string) []field.SelectOption {
		out := make([]field.SelectOption, len(values))
		for i, v := range values {
			out[i] = field.SelectOption{Value: v, Label: labels[i]}
		}
		return out
	}
	cell := func(label string, body func()) {
		ui.Column(c.Key(label)).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			setSmall(c, p, label)
			body()
		})
	}
	ui.Row(c.Key("schedule")).Gap(10).MinWidth(0).Children(func() {
		cell("Frequency", func() {
			kinds := []string{"Daily", "Weekly", "Monthly", pgOpAdvanced}
			if field.Select(c, &f.frequency, field.SelectProps{Options: opts(kinds, kinds)}).Label("Backup frequency").FillWidth().Changed() {
				f.day, changed = "1", true
			}
		})
		if f.frequency == pgOpAdvanced {
			return
		}
		cell("Time · operator clock", func() {
			if field.Input(c, &f.time, field.InputProps{Placeholder: "02:00", Invalid: dl.badTime}).Label("Backup time").FillWidth().Font(fontMono).Changed() {
				changed = true
			}
		})
		switch f.frequency {
		case "Weekly":
			cell("Day", func() {
				if field.Select(c, &f.day, field.SelectProps{Options: opts([]string{"0", "1", "2", "3", "4", "5", "6"}, pgOpWeekdays)}).Label("Backup weekday").FillWidth().Changed() {
					changed = true
				}
			})
		case "Monthly":
			cell("Day of month", func() {
				days := make([]string, 31)
				for i := range days {
					days[i] = strconv.Itoa(i + 1)
				}
				if field.Select(c, &f.day, field.SelectProps{Options: opts(days, days)}).Label("Backup day of month").FillWidth().Changed() {
					changed = true
				}
			})
		}
	})
	if f.frequency == pgOpAdvanced {
		dl.badTime = false
		setSmall(c, p, "Schedule · seconds first, or a descriptor such as @daily")
		field.Input(c.Key("cron"), &dl.draft, field.InputProps{}).Label("Schedule").FillWidth().Font(fontMono)
	} else {
		if changed {
			cron, ok := f.cron()
			dl.badTime = !ok
			if ok {
				dl.draft = cron
			}
		}
		ui.Text(c, dl.draft).Font(fontMono).FontSize(12).TextColor(p.Text3)
	}
	if day, _ := strconv.Atoi(f.day); f.frequency == "Monthly" && day > 28 {
		setSmall(c, p, "Months without day "+f.day+" are skipped; no backup is scheduled for that month.")
	}
	setHint(c, p, "Times use the operator’s clock, not this computer’s. The server preview below states which clock is known or assumed.")
}

// ---- Poolers

func pgOpPoolerSpec(dl *pgOpDialog) pgOpSpec {
	f, pause := dl.pooler.Facts, dl.verb == "pause"
	s := pgOpSpec{title: pgOpTitle(dl), confirm: cond(pause, "Pause", "Resume"), danger: pause, typed: cond(pause, dl.t.Name, ""),
		scope:  pgOpScope{kind: "spec", paths: []string{"spec.pgbouncer.paused"}},
		writes: []pgOpWrite{{"patch Pooler " + dl.t.Namespace + "/" + dl.t.Name, fmt.Sprintf("spec.pgbouncer.paused = %v", pause)}},
		notes:  []string{"The operator applies this with PgBouncer’s PAUSE / RESUME on each Pod. Radar shows each PgBouncer’s own state (SHOW STATE) once it has applied it, when you can exec into the Pods."},
		effect: "Every PgBouncer of this Pooler reconnects to " + f.Cluster + " and serves the client queries it was holding."}
	if pause {
		ready := ""
		if f.Deployment.ReadyReplicas != nil {
			ready = fmt.Sprintf(" (%d ready)", *f.Deployment.ReadyReplicas)
		}
		s.effect = "Every PgBouncer of this Pooler" + ready + " waits for running queries to complete, disconnects from " + f.Cluster + ", and then holds new client queries until it is resumed. Clients stay connected but their queries wait."
		s.notes = append(s.notes, "Clients whose queries wait longer than their own timeouts see errors; a long-running transaction delays the pause.")
	}
	s.invalid = pgOpReason(cond(pause, dl.pooler.Actions.Pause, dl.pooler.Actions.Resume))
	return s
}
