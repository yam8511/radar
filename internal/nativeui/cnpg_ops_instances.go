package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// The confirmations about instances: restart, fencing and node maintenance.

var pgOpRestartEffects = map[string]string{
	"recreate":              "Will recreate the standby Pod",
	"skipped_fenced":        "Will skip this fenced instance",
	"switchover":            "Will switch over to an updated standby, then recreate the former primary Pod",
	"restart":               "Will restart the primary in place",
	"wait_for_user":         "Will wait for you to promote or restart the primary",
	"restart_only_instance": "Will restart the only instance (service stops during restart)",
}

// pgOpRestartNotes is what a rolling restart meets: what holds it up, and what
// stops serving.
func pgOpRestartNotes(caps *cnpgsvc.CNPGClusterCapabilitiesResponse) (blocked string, notes []string) {
	var waiting []string
	var others []cnpgsvc.CNPGInstanceFact
	for _, i := range caps.Facts.Instances {
		if i.PodReadable && (!i.PodExists || !i.Ready) {
			waiting = append(waiting, i.Pod)
		}
		if i.Pod != caps.Facts.CurrentPrimary {
			others = append(others, i)
		}
	}
	if len(waiting) > 0 {
		blocked = "The rolling restart waits for every instance to be ready. Currently blocked by " + strings.Join(waiting, ", ") + "."
	}
	effect := ""
	for _, st := range caps.RestartPlan.Steps {
		if st.Role == "primary" {
			effect = st.Effect
		}
	}
	noneReady := !slices.ContainsFunc(others, func(i cnpgsvc.CNPGInstanceFact) bool { return !i.PodReadable || i.Ready })
	anyReady := slices.ContainsFunc(others, func(i cnpgsvc.CNPGInstanceFact) bool { return i.Ready })
	switch effect {
	case "restart", "restart_only_instance", "switchover":
		n := "Restarting the primary interrupts its connections."
		switch {
		case effect == "restart_only_instance":
			n += " There is no other instance: the cluster stops serving until the primary is back."
		case noneReady:
			n += " No other instance is ready now. If the primary restarts without another ready instance, the cluster stops serving until it is back."
		case !anyReady:
			n += " Other instances’ readiness could not be read; service continuity is unknown."
		}
		notes = append(notes, n)
	case "wait_for_user":
		notes = append(notes, "The primary waits for your manual promotion or restart. Restarting it later interrupts its connections.")
	case "skipped_fenced":
		notes = append(notes, "The fenced primary is skipped.")
	}
	switch effect {
	case "switchover":
		notes = append(notes, "The operator updates the primary automatically after the standbys: it promotes an updated standby, then recreates the former primary Pod.")
	case "restart":
		notes = append(notes, "The operator updates the primary automatically after the standbys: it restarts the primary in place.")
	}
	return blocked, notes
}

func (a *App) pgOpRestartReview(c *ui.Context, p *palette, dl *pgOpDialog) {
	caps := dl.caps
	blocked, notes := pgOpRestartNotes(caps)
	if blocked != "" {
		setWarn(c, p, blocked)
	}
	for _, n := range notes {
		setSmall(c, p, n)
	}
	plan := caps.RestartPlan
	if len(plan.Steps) == 0 {
		return
	}
	var problems []cnpgProblem
	for _, r := range dl.workspace.fleet.Rows {
		if r.Namespace == dl.t.Namespace && r.Name == dl.t.Name {
			problems = r.Problems
		}
	}
	setSmall(c, p, "Planned order:")
	for i, st := range plan.Steps {
		now := "readiness not read"
		for _, inst := range caps.Facts.Instances {
			if inst.Pod == st.Instance && inst.PodReadable {
				now = cond(!inst.PodExists, "absent", cond(inst.Ready, "ready", "not ready"))
			}
		}
		ui.Column(c.Key("step:" + st.Instance)).Gap(2).PaddingLeft(12).MinWidth(0).Children(func() {
			setSmall(c, p, fmt.Sprintf("%d. %s: %s (currently %s)", i+1, st.Instance, orDefault(pgOpRestartEffects[st.Effect], st.Effect), now))
			for _, pr := range problems {
				if pr.Instance == st.Instance || pr.Subject.Kind == "Pod" && pr.Subject.Name == st.Instance {
					setWarn(c, p, pr.Title+cond(pr.Detail != "", " · "+pr.Detail, ""))
				}
			}
		})
	}
	if plan.PrimaryUpdateStrategy != "" || plan.PrimaryUpdateMethod != "" {
		ui.Column(c.Key("update-settings")).Gap(4).MinWidth(0).Children(func() {
			setFold(c, p, "fold", "Operator update settings", &dl.showPlan, func() {
				setSmall(c, p, "primaryUpdateStrategy: "+plan.PrimaryUpdateStrategy)
				setSmall(c, p, "primaryUpdateMethod: "+plan.PrimaryUpdateMethod)
			})
		})
	}
}

func pgOpFenceSpec(dl *pgOpDialog, patch string, pods []string) pgOpSpec {
	caps, facts := dl.caps, dl.caps.Facts
	fenced, all := facts.FencedInstances.Instances, facts.FencedInstances.All
	const key = `metadata.annotations["cnpg.io/fencedInstances"]`
	s := pgOpSpec{scope: pgOpScope{kind: "metadata", paths: []string{key}}}
	params := func() map[string]any {
		if dl.sel == "*" {
			return map[string]any{"instances": "*"}
		}
		return map[string]any{"instances": []string{dl.sel}}
	}
	picker := func(opts []field.SelectOption) func(*ui.Context, *palette) {
		return func(c *ui.Context, p *palette) {
			pgOpLabelled(c.Key("instance"), p, "Instance", func() {
				field.Select(c, &dl.sel, field.SelectProps{Options: opts, Placeholder: "Choose an instance"}).Label("Instance").FillWidth()
			})
		}
	}
	if dl.verb == "unfence" {
		opts := []field.SelectOption{{Value: "*", Label: "All fenced instances"}}
		if all {
			s.notes = []string{`The whole cluster is fenced ("*"); fencing can only be lifted for every instance at once here.`}
			dl.sel = "*"
		} else {
			for _, f := range fenced {
				opts = append(opts, field.SelectOption{Value: f, Label: f})
			}
		}
		s.title, s.confirm = pgOpTitle(dl), "Lift fencing"
		s.effect = "Starts PostgreSQL again on the selected fenced instances. An instance fenced on purpose (for example during an investigation) rejoins the cluster."
		s.body, s.typed, s.danger, s.params = picker(opts), dl.t.Name, true, params()
		s.writes = []pgOpWrite{{patch, key + " removed"}}
		lifted := fenced
		if all {
			lifted = pods
		}
		if dl.sel != "*" {
			if rest := slices.DeleteFunc(slices.Clone(fenced), func(f string) bool { return f == dl.sel }); len(rest) > 0 {
				s.writes[0].detail = key + " = " + pgOpQuoted(rest)
			}
			lifted = []string{dl.sel}
		}
		switch {
		case facts.FencedInstances.Malformed:
			s.invalid = pgOpMalformedFence
		case len(fenced) == 0 && !all:
			s.invalid = "No instance is fenced."
		case dl.sel != "*" && !slices.Contains(fenced, dl.sel):
			s.incomplete = dl.sel + " is not fenced any more."
		}
		label := cond(dl.sel == "*", "Lift all fencing", "Lift fence on "+dl.sel)
		s.success = func(cnpgsvc.CNPGActionResult) string { return "Fencing lifted." }
		s.track = func(cnpgsvc.CNPGActionResult) *pgOp {
			return &pgOp{kind: "unfence", label: label, base: pgOpBaseline{instances: lifted}}
		}
		return s
	}

	refusal := func(pod string) string {
		if per, ok := caps.InstanceActions[pod]; ok && pod != "*" {
			return pgOpReason(per.Fence)
		}
		return ""
	}
	var opts []field.SelectOption
	var refused []string
	for _, pod := range pods {
		if slices.Contains(fenced, pod) {
			continue
		}
		if why := refusal(pod); why != "" {
			if caps.Actions.Fence.Allowed {
				refused = append(refused, pod+" cannot be fenced: "+why)
			}
			continue
		}
		opts = append(opts, field.SelectOption{Value: pod, Label: pod + cond(pod == facts.CurrentPrimary, " (primary)", "")})
	}
	opts = append(opts, field.SelectOption{Value: "*", Label: "All instances — stops service"})
	pick := picker(opts)
	s.body = func(c *ui.Context, p *palette) {
		pick(c, p)
		for i, r := range refused {
			ui.Column(c.Key(i)).MinWidth(0).Children(func() { setSmall(c, p, r) })
		}
	}
	s.confirm, s.params = "Fence", params()
	switch dl.sel {
	case "":
		s.title, s.effect, s.incomplete = "Fence instances?", "Choose which instance to stop.", "Choose an instance to fence."
		return s
	case "*":
		s.title = "Fence every instance of " + dl.t.Name + "?"
	default:
		s.title = "Fence " + dl.sel + "?"
	}
	next := []string{"*"}
	if dl.sel != "*" {
		next = append(slices.DeleteFunc(slices.Clone(fenced), func(f string) bool { return f == "*" }), dl.sel)
	}
	s.writes = []pgOpWrite{{patch, key + " = " + pgOpQuoted(next)}}
	if dl.sel == "*" || dl.sel == facts.CurrentPrimary {
		s.effect = "Stops PostgreSQL on the fenced instances while keeping their Pods and volumes. Writes stop and no failover happens while the primary is fenced."
		s.typed, s.danger = dl.t.Name, true
	} else {
		s.effect = "Stops PostgreSQL on this standby while keeping its Pod and volume for investigation."
	}
	switch {
	case facts.FencedInstances.Malformed:
		s.invalid = pgOpMalformedFence
	case all:
		s.invalid = "Every instance is fenced already."
	case slices.Contains(fenced, dl.sel):
		s.invalid = dl.sel + " is fenced already."
	case dl.sel != "*" && !slices.Contains(pods, dl.sel):
		s.invalid = dl.sel + " is not an instance of this Cluster any more."
	case refusal(dl.sel) != "":
		s.invalid = dl.sel + " cannot be fenced: " + refusal(dl.sel)
	}
	target, stopped := dl.sel, []string{dl.sel}
	if target == "*" {
		stopped = pods
	}
	s.success = func(cnpgsvc.CNPGActionResult) string { return "Fencing requested." }
	s.track = func(cnpgsvc.CNPGActionResult) *pgOp {
		return &pgOp{kind: "fence", label: cond(target == "*", "Fence all instances", "Fence "+target), base: pgOpBaseline{instances: stopped}}
	}
	return s
}

func pgOpMaintenanceSpec(dl *pgOpDialog, patch string) pgOpSpec {
	facts, set, reuse := dl.caps.Facts, dl.verb == "setMaintenance", dl.reuse
	s := pgOpSpec{title: pgOpTitle(dl), confirm: cond(set, "Set maintenance", "Lift maintenance"),
		effect: "Tells the operator maintenance is over: self-healing, rolling updates and disruption budgets return to normal.",
		notes:  []string{"CloudNativePG recommends managing drains with PodDisruptionBudgets (spec.enablePDB) instead; this mode is kept for local-storage setups."},
		writes: []pgOpWrite{{patch, fmt.Sprintf(`spec.nodeMaintenanceWindow = {"inProgress": %v, "reusePVC": %v}`, set, reuse)}},
		scope:  pgOpScope{kind: "spec", paths: []string{"spec.nodeMaintenanceWindow.inProgress", "spec.nodeMaintenanceWindow.reusePVC"}},
		params: map[string]any{"reusePVC": reuse},
	}
	s.success = func(cnpgsvc.CNPGActionResult) string {
		return cond(set, "Maintenance mode set. Lift it as soon as the node work is done.", "Maintenance mode lifted.")
	}
	hint := fmt.Sprintf("Currently %s; kubectl cnpg maintenance unset writes this value too.", cond(facts.Maintenance.ReusePVC, "on", "off"))
	if set {
		hint = "On: wait for the node and keep the data volume. Off: rebuild the instance elsewhere (slow for large databases)."
		s.effect = "Tells the operator that node maintenance is under way. While it lasts, self-healing, rolling updates and the PodDisruptionBudgets are limited: " +
			cond(reuse, "an instance on a drained node waits for that node to return and restarts on the same volume, and the disruption budget is removed so the drain can proceed.",
				"an instance on a drained node is recreated on another node with a new volume cloned from the primary, and the old volume is deleted.") +
			" Keep the window as short as possible."
		s.typed, s.danger = dl.t.Name, true
		if b := dl.ha.data.PDBs; dl.ha.ok && b.State == "ok" && len(b.Items) > 0 && reuse {
			s.warnings = []string{"The Cluster’s PodDisruptionBudgets are removed while maintenance is in progress, so drains are no longer held back."}
		}
		if len(facts.Instances) <= 1 && !reuse {
			s.notes = append(s.notes, "With one instance and volume reuse off, the operator still refuses to drain its node: deleting the only instance would lose the data.")
		}
	}
	s.body = func(c *ui.Context, p *palette) {
		ui.Column(c.Key("reuse")).Gap(2).MinWidth(0).Children(func() {
			choice.Checkbox(c, &dl.reuse, "Reuse volumes (reusePVC)", choice.CheckboxProps{})
			pgOpUnder(c, p, hint)
		})
	}
	return s
}

func pgOpRestartInstanceSpec(dl *pgOpDialog) pgOpSpec {
	caps, facts, pod := dl.caps, dl.caps.Facts, dl.params["instance"]
	i := slices.IndexFunc(facts.Instances, func(x cnpgsvc.CNPGInstanceFact) bool { return x.Pod == pod })
	s := pgOpSpec{title: pgOpTitle(dl), confirm: "Restart instance", scope: pgOpScope{kind: "status"}, danger: true}
	if pod == "" || i < 0 {
		s.invalid = cond(pod == "", "Restart a single instance from its row in the Replication tab.", pod+" is not an instance of this Cluster any more.")
		return s
	}
	inst := facts.Instances[i]
	s.params = map[string]any{"pod": inst.Pod, "podUID": inst.PodUID}
	if pod == facts.CurrentPrimary {
		s.effect = "Restarts PostgreSQL on the primary in place. Writes stop until it is back; no switchover happens."
		s.typed = dl.t.Name
		s.writes = []pgOpWrite{{"patch Cluster " + dl.t.Namespace + "/" + dl.t.Name + " status (subresource)",
			"status.phase = \"Primary instance is being restarted in-place\"\nstatus.phaseReason = \"Requested by the user\""}}
	} else {
		s.effect = "Deletes this standby’s Pod; the operator recreates it on the same volume and it catches up from the primary."
		s.scope = pgOpScope{kind: "delete", owner: "Cluster " + dl.t.Name}
		s.writes = []pgOpWrite{{"delete Pod " + dl.t.Namespace + "/" + pod, "preconditions.uid = " + inst.PodUID}}
		standbys := 0
		for _, x := range facts.Instances {
			if x.Pod != facts.CurrentPrimary {
				standbys++
			}
		}
		if standbys <= 1 {
			s.warnings = append(s.warnings, "This is the only standby: while it restarts there is no failover target, and a synchronous quorum may block writes.")
		}
	}
	// The instance's own verdict decides: the Cluster's is about any instance.
	capab := caps.Actions.RestartInstance
	if per, ok := caps.InstanceActions[pod]; ok {
		capab = per.Restart
	}
	s.invalid = pgOpReason(capab)
	s.success = func(cnpgsvc.CNPGActionResult) string { return "Restart of " + pod + " requested." }
	s.track = func(cnpgsvc.CNPGActionResult) *pgOp {
		return &pgOp{kind: "restartInstance", label: "Restart " + pod, target: pod, targetUID: inst.PodUID, base: pgOpBaseline{podUIDs: map[string]string{pod: inst.PodUID}}}
	}
	return s
}
