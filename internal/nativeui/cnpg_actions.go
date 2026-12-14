package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// CloudNativePG's own operations, through Radar's action routes: each one
// re-reads the object and refuses (409) when anything the confirmation showed
// has changed since, and never retries a disruptive write by itself.
const (
	actCNPGBackup    = "cnpg-backup"
	actCNPGRestart   = "cnpg-restart"
	actCNPGReload    = "cnpg-reload"
	actCNPGHibernate = "cnpg-hibernate"
	actCNPGRehydrate = "cnpg-rehydrate"
	actCNPGRun       = "cnpg-run"
	actCNPGSuspend   = "cnpg-suspend"
	actCNPGResume    = "cnpg-resume"
)

// cnpgVerbs maps each verb to the route's action name.
var cnpgVerbs = map[string]string{
	actCNPGBackup: "backup", actCNPGRestart: "restart", actCNPGReload: "reload",
	actCNPGHibernate: "hibernate", actCNPGRehydrate: "rehydrate",
	actCNPGRun: "run", actCNPGSuspend: "suspend", actCNPGResume: "resume",
}

func cnpgPath(plural, namespace, name string) string {
	return "/cnpg/" + plural + "/" + url.PathEscape(namespace) + "/" + url.PathEscape(name)
}

func (c *Client) CNPGClusterCapabilities(ctx context.Context, namespace, name string) (cnpgsvc.CNPGClusterCapabilitiesResponse, error) {
	var out cnpgsvc.CNPGClusterCapabilitiesResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/capabilities", nil, &out)
	return out, err
}

func (c *Client) CNPGScheduleCapabilities(ctx context.Context, namespace, name string) (cnpgsvc.CNPGScheduleCapabilitiesResponse, error) {
	var out cnpgsvc.CNPGScheduleCapabilitiesResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("scheduledbackups", namespace, name)+"/capabilities", nil, &out)
	return out, err
}

// CNPGAction posts one reviewed action: the facts the dialog showed are
// echoed whole, and the server compares the ones the action binds.
func (c *Client) CNPGAction(ctx context.Context, plural, namespace, name, action, reviewedContext, uid string, facts, params any) (cnpgsvc.CNPGActionResult, error) {
	body := integration.ActionRequest{ReviewedContext: reviewedContext, UID: uid}
	var err error
	if body.Facts, err = json.Marshal(facts); err != nil {
		return cnpgsvc.CNPGActionResult{}, err
	}
	if params != nil {
		if body.Params, err = json.Marshal(params); err != nil {
			return cnpgsvc.CNPGActionResult{}, err
		}
	}
	var out cnpgsvc.CNPGActionResult
	err = c.send(ctx, http.MethodPost, cnpgPath(plural, namespace, name)+"/actions/"+action, nil, body, &out)
	return out, err
}

func cnpgActions(d *detailState) []actionItem {
	if d.item.Group != cnpgGroup {
		return nil
	}
	switch d.item.Kind {
	case "Cluster":
		out := []actionItem{
			{Verb: actCNPGBackup, Label: "Back up now"},
			{Verb: actCNPGRestart, Label: "Restart (rolling)"},
			{Verb: actCNPGReload, Label: "Reload configuration"},
		}
		if d.read.Resource != nil && str(d.read.Resource, "metadata", "annotations", "cnpg.io/hibernation") == "on" {
			return append(out, actionItem{Verb: actCNPGRehydrate, Label: "Rehydrate"})
		}
		return append(out, actionItem{Verb: actCNPGHibernate, Label: "Hibernate", Danger: true})
	case "ScheduledBackup":
		out := []actionItem{{Verb: actCNPGRun, Label: "Run now"}}
		if suspended, _ := dig(d.read.Resource, "spec", "suspend").(bool); suspended {
			return append(out, actionItem{Verb: actCNPGResume, Label: "Resume schedule"})
		}
		return append(out, actionItem{Verb: actCNPGSuspend, Label: "Suspend schedule"})
	}
	return nil
}

type cnpgDialog struct {
	cluster  *cnpgsvc.CNPGClusterCapabilitiesResponse
	schedule *cnpgsvc.CNPGScheduleCapabilitiesResponse
	loaded   bool
	err      error
	method   int
	typed    string
	// offlineSnapshots: the Cluster declares volume-snapshot backups offline,
	// which stop the instance being snapshotted.
	offlineSnapshots bool
}

func (dl *actionDialog) cnpgPlural() string {
	if dl.item.Kind == "ScheduledBackup" {
		return "scheduledbackups"
	}
	return "clusters"
}

func (a *App) startCNPGAction(dl *actionDialog) {
	dl.cnpg = &cnpgDialog{}
	if d := a.detail; d != nil && d.read.Resource != nil {
		online, set := dig(d.read.Resource, "spec", "backup", "volumeSnapshot", "online").(bool)
		dl.cnpg.offlineSnapshots = set && !online
	}
	go func() {
		ctx := context.Background()
		var cl *cnpgsvc.CNPGClusterCapabilitiesResponse
		var sc *cnpgsvc.CNPGScheduleCapabilitiesResponse
		var err error
		if dl.cnpgPlural() == "clusters" {
			var r cnpgsvc.CNPGClusterCapabilitiesResponse
			r, err = a.client.CNPGClusterCapabilities(ctx, dl.namespace, dl.name)
			cl = &r
		} else {
			var r cnpgsvc.CNPGScheduleCapabilitiesResponse
			r, err = a.client.CNPGScheduleCapabilities(ctx, dl.namespace, dl.name)
			sc = &r
		}
		a.post(func() {
			dl.cnpg.loaded, dl.cnpg.err = true, err
			if err == nil {
				dl.cnpg.cluster, dl.cnpg.schedule = cl, sc
				dl.cnpg.method = firstUsableMethod(cl)
			}
		})
	}()
}

// usableMethods are the backup methods a Back up now can take: a plugin that
// reports no backup capability cannot.
func usableMethods(cl *cnpgsvc.CNPGClusterCapabilitiesResponse) []cnpgsvc.CNPGBackupMethodFact {
	if cl == nil {
		return nil
	}
	var out []cnpgsvc.CNPGBackupMethodFact
	for _, m := range cl.Facts.BackupMethods {
		if m.Capability != "none" {
			out = append(out, m)
		}
	}
	return out
}

func firstUsableMethod(cl *cnpgsvc.CNPGClusterCapabilitiesResponse) int {
	for i, m := range usableMethods(cl) {
		if !m.Deprecated {
			return i
		}
	}
	return 0
}

// capability is the verdict for the dialog's action.
func (cd *cnpgDialog) capability(verb string) (integration.ActionCapability, bool) {
	if cl := cd.cluster; cl != nil {
		switch verb {
		case actCNPGBackup:
			return cl.Actions.Backup, true
		case actCNPGRestart:
			return cl.Actions.Restart, true
		case actCNPGReload:
			return cl.Actions.Reload, true
		case actCNPGHibernate:
			return cl.Actions.Hibernate, true
		case actCNPGRehydrate:
			return cl.Actions.Rehydrate, true
		}
	}
	if sc := cd.schedule; sc != nil {
		switch verb {
		case actCNPGRun:
			return sc.Actions.Run, true
		case actCNPGSuspend:
			return sc.Actions.Suspend, true
		case actCNPGResume:
			return sc.Actions.Resume, true
		}
	}
	return integration.ActionCapability{}, false
}

// cnpgColdBackup: a volume-snapshot backup the Cluster declares offline
// stops the instance it snapshots.
func (cd *cnpgDialog) coldBackup(verb string) bool {
	ms := usableMethods(cd.cluster)
	if verb != actCNPGBackup || cd.method >= len(ms) || ms[cd.method].Method != "volumeSnapshot" {
		return false
	}
	return cd.offlineSnapshots
}

// needsName: disruptive actions are confirmed by typing the object's name.
func (cd *cnpgDialog) needsName(verb string) bool {
	return verb == actCNPGRestart || verb == actCNPGHibernate || cd.coldBackup(verb)
}

func cnpgDialogText(dl *actionDialog) (string, string, bool) {
	t := dl.target()
	switch dl.verb {
	case actCNPGBackup:
		return "Back up " + dl.name + " now?", "Back up now", false
	case actCNPGRestart:
		return "Restart " + t + "?", "Restart", true
	case actCNPGReload:
		return "Reload the configuration of " + dl.name + "?", "Reload", false
	case actCNPGHibernate:
		return "Hibernate " + dl.name + "?", "Hibernate", true
	case actCNPGRehydrate:
		return "Rehydrate " + dl.name + "?", "Rehydrate", false
	case actCNPGRun:
		return "Run " + dl.name + " now?", "Run now", false
	case actCNPGSuspend:
		return "Suspend schedule " + dl.name + "?", "Suspend", false
	case actCNPGResume:
		return "Resume schedule " + dl.name + "?", "Resume", false
	}
	return dl.verb, "OK", false
}

func cnpgDialogReady(dl *actionDialog) bool {
	cd := dl.cnpg
	capab, ok := cd.capability(dl.verb)
	if !cd.loaded || cd.err != nil || !ok || !capab.Allowed {
		return false
	}
	if dl.verb == actCNPGBackup && len(usableMethods(cd.cluster)) == 0 {
		return false
	}
	return !cd.needsName(dl.verb) || strings.TrimSpace(cd.typed) == dl.name
}

func (a *App) performCNPG(ctx context.Context, dl *actionDialog) (string, error) {
	cd := dl.cnpg
	var params any
	var facts any
	var reviewed, uid string
	if cl := cd.cluster; cl != nil {
		facts, reviewed, uid = cl.Facts, cl.Context, cl.UID
		if dl.verb == actCNPGBackup {
			ms := usableMethods(cl)
			if cd.method >= len(ms) {
				return "", fmt.Errorf("choose a backup method")
			}
			m := ms[cd.method]
			params = map[string]string{"method": m.Method, "pluginName": m.PluginName}
		}
	} else if sc := cd.schedule; sc != nil {
		facts, reviewed, uid = sc.Facts, sc.Context, sc.UID
	}
	res, err := a.client.CNPGAction(ctx, dl.cnpgPlural(), dl.namespace, dl.name, cnpgVerbs[dl.verb], reviewed, uid, facts, params)
	if err != nil {
		return "", err
	}
	msg := orDefault(res.Message, "Requested")
	if res.Backup != "" {
		msg = "Created backup " + res.Backup
	}
	if res.CatchUp {
		msg += "; the operator runs one backup right away, since its next run is already due"
	}
	return msg + " on " + dl.target(), nil
}

func (a *App) cnpgDialogBody(c *ui.Context, tk *theme.Tokens, dl *actionDialog) {
	cd := dl.cnpg
	say := func(s string) { ui.Text(c, s).TextColor(tk.TextSecondary).Selectable() }
	if cd.err != nil {
		feedback.Alert(c, "Could not read what this action would do", feedback.AlertProps{Type: feedback.Error, Description: cd.err.Error(), Selectable: true})
		return
	}
	if !cd.loaded {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			say("Reading the current state…")
		})
		return
	}
	switch dl.verb {
	case actCNPGBackup:
		a.cnpgBackupBody(c, tk, dl)
	case actCNPGRestart:
		say("The operator restarts every instance, standbys first and then the primary, as its update strategy says. Connections to each instance drop while it restarts.")
		if plan := cd.cluster.RestartPlan; len(plan.Steps) > 0 {
			ui.Column(c).Gap(4).Children(func() {
				for _, s := range plan.Steps {
					ui.Row(c).Gap(10).Children(func() {
						ui.Text(c, s.Instance).Width(150).SingleLine()
						ui.Text(c, s.Role).Width(70).TextColor(tk.TextSecondary)
						ui.Text(c, s.Effect).Grow(1).MinWidth(0).TextColor(tk.TextSecondary)
					})
				}
			})
		}
	case actCNPGReload:
		say("Instances re-read the configuration the operator renders. Parameters that need a restart are applied only at the next restart.")
	case actCNPGHibernate:
		say("The operator stops every instance and removes their Pods; the volumes are kept, so rehydrating brings the data back. Nothing can connect while it sleeps.")
		e := cd.cluster.HibernateEffects
		effect := func(label string, l cnpgsvc.CNPGEffectList) {
			if !l.Available {
				if l.Reason != "" {
					say(label + ": " + l.Reason)
				}
				return
			}
			if len(l.Names) > 0 {
				say(label + ": " + namesAndMore(l.Names, 4))
			}
		}
		effect("Poolers left with nothing to connect to", e.Poolers)
		effect("Schedules that keep firing and fail", e.UnsuspendedScheduledBackups)
	case actCNPGRehydrate:
		say("The operator recreates the instances from their kept volumes. The primary comes back first.")
	case actCNPGRun:
		say("Creates one Backup with this schedule's settings, as if it had fired now.")
		if r := cd.schedule.Facts.BackupBlockedReason; r != "" {
			feedback.Alert(c, r, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
	case actCNPGSuspend:
		say("The operator creates no more backups from this schedule until it is resumed. A backup already running continues.")
	case actCNPGResume:
		if cd.schedule.Facts.CatchUp {
			say("Its next run is already due, so the operator creates one backup as soon as it is resumed.")
		} else {
			say("The operator runs it again from its next scheduled time.")
		}
	}
	if capab, ok := cd.capability(dl.verb); ok && !capab.Allowed {
		feedback.Alert(c, orDefault(capab.Reason, "Not allowed"), feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
	}
	if op := cnpgOperatorNote(cd); op != "" {
		feedback.Alert(c, op, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
	}
	if cd.needsName(dl.verb) {
		ui.Text(c, "Type the name to confirm").FontSize(tk.FontSizeSM)
		field.Input(c.Key("typed"), &cd.typed, field.InputProps{Placeholder: dl.name}).Label("Name")
	}
}

// cnpgOperatorNote warns when the operator is not acting on the namespace:
// the write is accepted, and nothing happens until it is.
func cnpgOperatorNote(cd *cnpgDialog) string {
	var v cnpgsvc.CNPGOperatorVerdict
	switch {
	case cd.cluster != nil:
		v = cd.cluster.Operator
	case cd.schedule != nil:
		v = cd.schedule.Operator
	}
	if v.State != "notReconciling" {
		return ""
	}
	if len(v.Reasons) == 0 {
		return "The CloudNativePG operator is not reconciling this namespace. Nothing happens until it does."
	}
	return "The CloudNativePG operator is not reconciling this namespace: " + sentence(strings.Join(v.Reasons, "; ")) + " Nothing happens until it does."
}

func (a *App) cnpgBackupBody(c *ui.Context, tk *theme.Tokens, dl *actionDialog) {
	cd := dl.cnpg
	ms := usableMethods(cd.cluster)
	ui.Text(c, "Creates a Backup of "+dl.name+" with the method you choose. It is a request: the operator takes the backup, and only a completed Backup is evidence that it worked.").
		TextColor(tk.TextSecondary)
	if len(ms) == 0 {
		feedback.Alert(c, "This cluster declares no backup method a backup can use.", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		return
	}
	ui.Column(c).Gap(6).Children(func() {
		for i, m := range ms {
			label := m.Method
			if m.PluginName != "" {
				label += " · " + m.PluginName
			}
			if m.Deprecated {
				label += " (deprecated)"
			}
			chosen := i == cd.method
			if ui.ButtonBase(c.Key(fmt.Sprint("method", i))).Padding(8, 10).Radius(tk.BorderRadiusSM).
				Border(1, map[bool]ui.Color{true: tk.Primary, false: tk.BorderSecondary}[chosen]).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, label)
					if m.Reason != "" {
						ui.Text(c, m.Reason).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
					}
				})
			}).Clicked() {
				cd.method = i
			}
		}
	})
	if t := cd.cluster.Facts.BackupTarget; t != "" {
		ui.Text(c, "Taken from: "+t+" (the cluster's backup target)").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	}
}
