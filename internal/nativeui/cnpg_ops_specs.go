package nativeui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// The confirmation of each Cluster operation
// (web/src/components/cnpg/actions/CNPGClusterActions.tsx).

// pgOpTitle names a dialog until its facts are read.
func pgOpTitle(dl *pgOpDialog) string {
	who := orDefault(dl.params["instance"], dl.t.Name)
	switch dl.verb {
	case "backup":
		return "Back up " + who + " now?"
	case "switchover":
		return "Switch over " + dl.t.Name + "?"
	case "restart", "restartInstance":
		return "Restart " + who + "?"
	case "reload":
		return "Reload " + who + "’s configuration?"
	case "fence":
		return "Fence " + cond(dl.params["instance"] == "", "instances", who) + "?"
	case "unfence":
		return "Lift fencing on " + dl.t.Name + "?"
	case "hibernate":
		return "Hibernate " + who + "?"
	case "rehydrate":
		return "Resume " + who + " from hibernation?"
	case "setMaintenance":
		return "Put " + who + " in node maintenance?"
	case "unsetMaintenance":
		return "Lift node maintenance on " + who + "?"
	case "destroyInstance":
		return "Destroy instance " + who + "?"
	case "cancelBackend":
		return "Cancel the query of backend " + dl.params["pid"] + "?"
	case "terminateBackend":
		return "Terminate backend " + dl.params["pid"] + "?"
	case "resize":
		return "Edit the declared volume size of " + who + "?"
	case "run":
		return "Create a backup using " + who + "'s settings?"
	case "suspend":
		return "Suspend " + who + "?"
	case "resume":
		return "Resume " + who + "?"
	case "setSchedule":
		return "Edit " + who + "'s schedule"
	case "pause":
		return "Pause " + who + "?"
	}
	return dl.verb
}

func (a *App) pgOpSpec(dl *pgOpDialog) pgOpSpec {
	var s pgOpSpec
	var op cnpgsvc.CNPGOperatorVerdict
	switch {
	case dl.plan != nil:
		s = a.pgOpDestroySpec(dl)
	case dl.schedule != nil:
		s, op = a.pgOpScheduleSpec(dl), dl.schedule.Operator
	case dl.pooler != nil:
		s = pgOpPoolerSpec(dl)
	case dl.caps != nil:
		switch dl.verb {
		case "cancelBackend", "terminateBackend":
			s = pgOpSignalSpec(dl)
		case "resize":
			s = a.pgOpResizeSpec(dl)
		default:
			s, op = a.pgOpClusterSpec(dl), dl.caps.Operator
		}
	default:
		return pgOpSpec{title: pgOpTitle(dl)}
	}
	if note, warn := pgOpOperatorNote(op); note != "" {
		if warn {
			s.warnings = append([]string{note}, s.warnings...)
		} else {
			s.notes = append(s.notes, note)
		}
	}
	return s
}

func pgOpCapability(a cnpgsvc.CNPGClusterActions, verb string) integration.ActionCapability {
	switch verb {
	case "backup":
		return a.Backup
	case "switchover":
		return a.Switchover
	case "restart":
		return a.Restart
	case "restartInstance":
		return a.RestartInstance
	case "reload":
		return a.Reload
	case "fence":
		return a.Fence
	case "unfence":
		return a.Unfence
	case "hibernate":
		return a.Hibernate
	case "rehydrate":
		return a.Rehydrate
	case "setMaintenance":
		return a.SetMaintenance
	case "unsetMaintenance":
		return a.UnsetMaintenance
	}
	return integration.ActionCapability{Reason: "Radar does not know this operation"}
}

const pgOpMalformedFence = "The cnpg.io/fencedInstances annotation is not valid JSON; fix it in YAML first."

var pgOpObjectName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// pgOpQuoted is a JSON list as the annotation's string value.
func pgOpQuoted(list []string) string {
	if list == nil {
		list = []string{}
	}
	inner, _ := json.Marshal(list)
	outer, _ := json.Marshal(string(inner))
	return string(outer)
}

func pgOpLabelled(c *ui.Context, p *palette, label string, control func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, label).FontSize(12).Width(88).Shrink(0).TextColor(p.Text2)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(control)
	})
}

// pgOpUnder says what the radio or checkbox above it means.
func pgOpUnder(c *ui.Context, p *palette, hint string) {
	ui.Text(c, hint).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).PaddingLeft(24)
}

func (a *App) pgOpClusterSpec(dl *pgOpDialog) pgOpSpec {
	caps, facts, t := dl.caps, dl.caps.Facts, dl.t
	ns, name, title := t.Namespace, t.Name, pgOpTitle(dl)
	patch := "patch Cluster " + ns + "/" + name
	pods := make([]string, 0, len(facts.Instances))
	uids := map[string]string{}
	for _, i := range facts.Instances {
		pods = append(pods, i.Pod)
		if i.PodUID != "" {
			uids[i.Pod] = i.PodUID
		}
	}
	fenced := facts.FencedInstances.Instances
	if facts.FencedInstances.All {
		fenced = pods
	}
	annotation := func(key string) pgOpScope {
		return pgOpScope{kind: "metadata", paths: []string{`metadata.annotations["` + key + `"]`}}
	}
	say := func(text string) func(cnpgsvc.CNPGActionResult) string {
		return func(cnpgsvc.CNPGActionResult) string { return text }
	}
	follow := func(op pgOp) func(cnpgsvc.CNPGActionResult) *pgOp {
		return func(cnpgsvc.CNPGActionResult) *pgOp { op.kind = dl.verb; return &op }
	}
	s := pgOpSpec{title: title}
	switch dl.verb {
	case "backup":
		s = a.pgOpBackupSpec(dl)
	case "switchover":
		s = a.pgOpSwitchoverSpec(dl)
	case "restart":
		s = pgOpSpec{title: title, confirm: "Restart instances",
			effect: "Restarts every instance with a rolling update: standbys first, then the primary.",
			body:   func(c *ui.Context, p *palette) { a.pgOpRestartReview(c, p, dl) },
			writes: []pgOpWrite{{patch, `metadata.annotations["kubectl.kubernetes.io/restartedAt"] = <now, RFC 3339>`}},
			scope:  annotation("kubectl.kubernetes.io/restartedAt"), typed: name, danger: true,
			success: say("Restart requested. Instances restart one at a time."),
			track:   follow(pgOp{label: "Rolling restart", base: pgOpBaseline{instances: pods, podUIDs: uids, fenced: fenced}})}
	case "reload":
		s = pgOpSpec{title: title, confirm: "Reload",
			effect: "Asks every instance to reload its PostgreSQL configuration and certificates without restarting.",
			notes:  []string{"Nothing reports when a reload completes."},
			writes: []pgOpWrite{{patch, `metadata.annotations["cnpg.io/reloadedAt"] = <now>`}},
			scope:  annotation("cnpg.io/reloadedAt"), success: say("Reload requested."), track: follow(pgOp{label: "Configuration reload"})}
	case "fence", "unfence":
		s = pgOpFenceSpec(dl, patch, pods)
	case "hibernate":
		s = pgOpSpec{title: title, confirm: "Hibernate",
			effect: "Shuts down every instance and deletes their Pods, primary first. Volumes are kept so the cluster can resume where it stopped.",
			body:   func(c *ui.Context, p *palette) { pgOpHibernateEffects(c, p, caps.HibernateEffects) },
			writes: []pgOpWrite{{patch, `metadata.annotations["cnpg.io/hibernation"] = "on"`}},
			scope:  annotation("cnpg.io/hibernation"), typed: name, danger: true,
			success: say("Hibernation requested. Pods shut down in order."), track: follow(pgOp{label: "Hibernate"})}
	case "rehydrate":
		s = pgOpSpec{title: title, confirm: "Resume",
			effect: "Recreates the instance Pods on the kept volumes, primary first.",
			writes: []pgOpWrite{{patch, `metadata.annotations["cnpg.io/hibernation"] = "off"`}},
			scope:  annotation("cnpg.io/hibernation"), success: say("Resume requested."), track: follow(pgOp{label: "Resume from hibernation"})}
	case "setMaintenance", "unsetMaintenance":
		s = pgOpMaintenanceSpec(dl, patch)
		s.track = follow(pgOp{label: cond(dl.verb == "setMaintenance", "Set node maintenance", "Lift node maintenance")})
	case "restartInstance":
		return pgOpRestartInstanceSpec(dl)
	}
	if why := pgOpReason(pgOpCapability(caps.Actions, dl.verb)); why != "" {
		s.invalid = why
	}
	return s
}

func pgOpHibernateEffects(c *ui.Context, p *palette, fx cnpgsvc.CNPGHibernateEffects) {
	line := func(label string, l cnpgsvc.CNPGEffectList) {
		switch {
		case !l.Available:
			setSmall(c, p, "• "+label+": not known"+cond(l.Reason != "", " ("+l.Reason+")", ""))
		case len(l.Names) > 0:
			setSmall(c, p, "• "+label+": "+strings.Join(l.Names, ", "))
		}
	}
	vols := cnpgsvc.CNPGEffectList{Available: fx.Volumes.Available, Reason: fx.Volumes.Reason}
	for _, v := range fx.Volumes.Items {
		vols.Names = append(vols.Names, v.Name+" ("+cond(v.Capacity != "", "capacity "+v.Capacity, "capacity not reported")+cond(v.Requested != "", "; requested "+v.Requested, "")+")")
	}
	line("Kept PVCs", vols)
	line("Poolers that lose their backend", fx.Poolers)
	line("Schedules still active (each run will fail until it resumes)", fx.UnsuspendedScheduledBackups)
	line("Declarations that stop reconciling", cnpgsvc.CNPGEffectList{
		Available: fx.Databases.Available && fx.Publications.Available && fx.Subscriptions.Available,
		Names:     slices.Concat(fx.Databases.Names, fx.Publications.Names, fx.Subscriptions.Names),
	})
}

func (a *App) pgOpBackupSpec(dl *pgOpDialog) pgOpSpec {
	facts, t := dl.caps.Facts, dl.t
	methods := usableMethods(dl.caps)
	var m *cnpgsvc.CNPGBackupMethodFact
	opts := make([]field.SelectOption, 0, len(methods))
	for i := range methods {
		key := pgOpMethodKey(methods[i])
		opts = append(opts, field.SelectOption{Value: key, Label: pgOpMethodLabel(methods[i])})
		if key == dl.method {
			m = &methods[i]
		}
	}
	backup := strings.TrimSpace(dl.backupName)
	s := pgOpSpec{title: "Back up " + t.Name + " now?", confirm: "Create Backup", scope: pgOpScope{kind: "create-child"},
		effect: "Creates Backup " + backup + ". The operator runs it on an eligible instance; a backup that is already running makes this one wait."}
	s.body = func(c *ui.Context, p *palette) {
		if len(methods) > 0 {
			pgOpLabelled(c.Key("method"), p, "Method", func() {
				field.Select(c, &dl.method, field.SelectProps{Options: opts}).Label("Method").FillWidth()
			})
		}
		pgOpLabelled(c.Key("target"), p, "Target", func() {
			def := "Cluster default"
			if facts.BackupTarget != "" {
				def += " (" + facts.BackupTarget + ")"
			}
			field.Select(c, &dl.backupFrom, field.SelectProps{Options: []field.SelectOption{{Value: "", Label: def},
				{Value: "prefer-standby", Label: "Prefer a standby"}, {Value: "primary", Label: "Primary"}}}).Label("Target").FillWidth()
		})
		pgOpLabelled(c.Key("name"), p, "Name", func() {
			field.Input(c, &dl.backupName, field.InputProps{}).Label("Backup name").FillWidth().Font(fontMono)
		})
	}
	if m == nil {
		s.invalid = "This cluster declares no backup method."
		return s
	}
	if !pgOpObjectName.MatchString(backup) {
		s.incomplete = "The name must be a valid Kubernetes object name."
	}
	if facts.ArchivingFailing {
		switch m.Method {
		case "barmanObjectStore":
			s.warnings = append(s.warnings, "WAL archiving is failing. The operator checks archiving before a Barman backup and marks this Backup walArchivingFailing instead of taking it: fix archiving first.")
		case "plugin":
			s.warnings = append(s.warnings, "WAL archiving is failing. A base backup in the object store can only be restored once the WAL written during it reaches the archive, so fix archiving first.")
		}
	}
	if m.Capability == "unknown" {
		s.notes = append(s.notes, "The plugin "+m.PluginName+" does not report whether it can take backups; the operator will reject the Backup if it cannot.")
	}
	if d := a.detail; m.Method == "volumeSnapshot" && d != nil && isCNPGCluster(d.item) && d.namespace == t.Namespace && d.name == t.Name {
		if online, set := dig(d.read.Resource, "spec", "backup", "volumeSnapshot", "online").(bool); set && !online {
			s.warnings = append(s.warnings, "This Cluster takes offline snapshots: PostgreSQL stops on the instance being copied until the snapshot is cut.")
		}
	}
	if m.Method == "barmanObjectStore" {
		s.notes = append(s.notes, "The in-tree Barman object store is deprecated in favour of the barman-cloud plugin.")
	}
	s.notes = append(s.notes, "A Backup’s spec cannot be edited once it is created.")
	spec := map[string]any{"cluster": map[string]any{"name": t.Name}, "method": m.Method}
	params := map[string]any{"method": m.Method, "name": backup}
	if m.PluginName != "" {
		spec["pluginConfiguration"] = map[string]any{"name": m.PluginName}
		params["pluginName"] = m.PluginName
	}
	if dl.backupFrom != "" {
		spec["target"], params["target"] = dl.backupFrom, dl.backupFrom
	}
	detail, _ := json.MarshalIndent(map[string]any{"spec": spec}, "", "  ")
	s.writes = []pgOpWrite{{"create Backup " + t.Namespace + "/" + backup, string(detail)}}
	s.params = params
	s.success = func(r cnpgsvc.CNPGActionResult) string {
		return "Backup " + orDefault(r.Backup, backup) + " requested. The operator does the rest."
	}
	s.track = func(r cnpgsvc.CNPGActionResult) *pgOp {
		if r.Backup == "" {
			return nil
		}
		return &pgOp{kind: "backup", label: "Backup " + r.Backup, target: r.Backup}
	}
	return s
}

func (a *App) pgOpSwitchoverSpec(dl *pgOpDialog) pgOpSpec {
	facts, t := dl.caps.Facts, dl.t
	var rt *cnpgsvc.CNPGClusterRuntimeResponse
	if dl.runtime.ok {
		rt = &dl.runtime.data
	}
	all := pgOpStandbys(dl.caps, rt)
	// Lag arrives after the dialog opened: follow the default until the user
	// chose, unless the dialog was opened on an instance.
	if !dl.touched && dl.params["instance"] == "" {
		dl.pick = pgOpDefaultStandby(all)
	}
	var chosen *pgOpStandby
	for i := range all {
		if all[i].pod == dl.pick {
			chosen = &all[i]
		}
	}
	s := pgOpSpec{title: "Switch over " + t.Name + "?", confirm: "Switch over", scope: pgOpScope{kind: "status"}, typed: t.Name, danger: true,
		effect: "Promotes " + orDefault(dl.pick, "—") + " to primary. The current primary " + orDefault(facts.CurrentPrimary, "(not reported)") +
			" shuts down and returns as a standby; applications lose their connection while the primary changes.",
		notes: []string{"The operator performs a controlled shutdown of the old primary; its duration depends on spec.switchoverDelay and open transactions."}}
	s.body = func(c *ui.Context, p *palette) {
		setSmall(c, p, "New primary")
		if len(all) == 0 {
			setHint(c, p, "No standby instances.")
		}
		for _, sb := range all {
			ui.Column(c.Key("pick:" + sb.pod)).Gap(2).MinWidth(0).Children(func() {
				if choice.Radio(c, &dl.pick, sb.pod, sb.pod, choice.RadioProps{Disabled: sb.ineligible != ""}).Changed() {
					dl.touched = true
				}
				warn := sb.ineligible == "" && len(sb.concerns) > 0
				ui.Text(c, sb.describe(dl.runtime.loading && !dl.runtime.ok)).FontSize(12).TextColor(cond(warn, p.Warning, p.Text3)).Wrap().MinWidth(0).PaddingLeft(24)
				if b := sb.behind(); b != "" && sb.pod == dl.pick {
					ui.Text(c, b).FontSize(12).TextColor(p.Warning).Wrap().MinWidth(0).PaddingLeft(24)
				}
			})
		}
		pgOpSwitchoverContext(c, p, &dl.ha, dl.pick)
	}
	if dl.ha.ok {
		q := dl.ha.data.Quorum
		if q.Enabled && q.Holds != nil && !*q.Holds {
			s.warnings = append(s.warnings, "The failover quorum does not hold right now (R + W ≤ N): an automatic failover would wait. A switchover you request still proceeds.")
		}
		if q.Enabled && dl.pick != "" && q.Status != nil && len(q.Status.StandbyNames) > 0 && !slices.Contains(q.Status.StandbyNames, dl.pick) {
			s.warnings = append(s.warnings, dl.pick+" is not among the recorded potentially synchronous standbys ("+strings.Join(q.Status.StandbyNames, ", ")+").")
		}
	}
	if chosen == nil || chosen.ineligible != "" {
		s.incomplete = "Pick an eligible standby."
		return s
	}
	if w := chosen.warning(&dl.runtime); w != "" {
		s.warnings = append(s.warnings, w)
	}
	s.writes = []pgOpWrite{{"patch Cluster " + t.Namespace + "/" + t.Name + " status (subresource)",
		"status.targetPrimary = " + chosen.pod + "\nstatus.phase = \"Switchover in progress\"\nstatus.phaseReason = \"Switching over to " + chosen.pod + "\""}}
	s.params = map[string]any{"target": chosen.pod, "targetPodUID": chosen.podUID}
	target, uid := chosen.pod, chosen.podUID
	s.success = func(cnpgsvc.CNPGActionResult) string { return "Switchover to " + target + " requested." }
	s.track = func(cnpgsvc.CNPGActionResult) *pgOp {
		return &pgOp{kind: "switchover", label: "Switchover to " + target, target: target, targetUID: uid, base: pgOpBaseline{primary: facts.CurrentPrimary}}
	}
	return s
}

// pgOpSwitchoverContext is what synchronous replication and the disruption
// budgets say as they stand.
func pgOpSwitchoverContext(c *ui.Context, p *palette, ha *loaded[cnpgsvc.CNPGClusterHAResponse], target string) {
	if !ha.ok {
		setHint(c, p, cond(ha.err == nil, "Reading quorum and disruption budgets…", "Quorum and disruption budgets could not be read."))
		return
	}
	q := ha.data.Quorum
	sync := "not configured (asynchronous)"
	if q.Method != "" || q.Number != nil {
		n := ""
		if q.Number != nil {
			n = fmt.Sprint(*q.Number)
		}
		sync = strings.Join(strings.Fields(strings.ToUpper(q.Method)+" "+n), " ") + cond(q.DataDurability != "", " · dataDurability "+q.DataDurability, "")
	}
	quorum := pgOpQuorumText(q)
	if q.Enabled && q.Promotable != nil && target != "" {
		quorum += " · " + target + cond(slices.Contains(q.Promotable, target), " is promotable", " is not counted as promotable")
	}
	ui.Column(c.Key("ha-context")).Gap(4).Padding(8, 10).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0).Children(func() {
		setSmall(c, p, "Synchronous replication: "+sync)
		setSmall(c, p, "Failover quorum: "+quorum)
		setSmall(c, p, "Disruption budgets: "+pgOpPDBText(ha.data.PDBs))
		setHint(c, p, "The operator restarts the old primary itself rather than evicting it, so disruption budgets do not gate the switchover; the primary’s budget follows the new primary for later node drains.")
	})
}
