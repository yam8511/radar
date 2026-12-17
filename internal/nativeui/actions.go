package nativeui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/editor"
	"sigs.k8s.io/yaml"
)

// Actions on the open object. Each changes the cluster, so each is reviewed
// first: a confirmation that names what changes, a dry run, or a plan.
const (
	actEdit     = "edit"
	actDelete   = "delete"
	actScale    = "scale"
	actRestart  = "restart"
	actRollback = "rollback"
	actPause    = "pause"
	actResume   = "resume"
	actCordon   = "cordon"
	actUncordon = "uncordon"
	actDrain    = "drain"
)

type actionItem struct {
	Verb, Label string
	Danger      bool
	Disabled    bool
}

var (
	scalableKinds     = map[string]bool{"Deployment": true, "StatefulSet": true, "ReplicaSet": true}
	restartableKinds  = map[string]bool{"Deployment": true, "StatefulSet": true, "DaemonSet": true}
	rollbackableKinds = restartableKinds
)

// actionsFor lists what can be done to the open object, as far as its kind
// and state tell. The server still decides: RBAC and admission answer there.
func actionsFor(d *detailState) []actionItem {
	if d == nil || !d.loaded || d.err != nil {
		return nil
	}
	obj, kind := d.read.Resource, d.item.Kind
	var out []actionItem
	if kind != "Secret" && kind != "Event" {
		out = append(out, actionItem{Verb: actEdit, Label: "Edit YAML"})
	}
	if scalableKinds[kind] {
		out = append(out, actionItem{Verb: actScale, Label: "Scale"})
	}
	if restartableKinds[kind] {
		out = append(out, actionItem{Verb: actRestart, Label: "Restart"})
	}
	if rollbackableKinds[kind] {
		out = append(out, actionItem{Verb: actRollback, Label: "Roll back"})
	}
	if kind == "Deployment" {
		if paused, _ := dig(obj, "spec", "paused").(bool); paused {
			out = append(out, actionItem{Verb: actResume, Label: "Resume rollout"})
		} else {
			out = append(out, actionItem{Verb: actPause, Label: "Pause rollout"})
		}
	}
	if kind == "Node" {
		if cordoned, _ := dig(obj, "spec", "unschedulable").(bool); cordoned {
			out = append(out, actionItem{Verb: actUncordon, Label: "Uncordon"})
		} else {
			out = append(out, actionItem{Verb: actCordon, Label: "Cordon"})
		}
		out = append(out, actionItem{Verb: actDrain, Label: "Drain", Danger: true})
	}
	out = append(out, extraActions(d)...)
	out = append(out, veleroActions(d)...)
	out = append(out, cnpgActions(d)...)
	del := actionItem{Verb: actDelete, Label: "Delete", Danger: true}
	if d.item.Kind == "Backup" && d.item.Group == veleroGroup {
		del.Label = "Delete object"
	}
	return append(out, del)
}

// actionDialog is the review of one action. It names its object as it was
// when the user chose the action, and the write is bound to that version.
type actionDialog struct {
	verb      string
	item      KindItem
	namespace string
	name      string
	uid       string
	version   string

	open bool
	busy bool
	err  error

	replicas     float64
	replicasText string

	revisions []Revision
	revLoaded bool
	revErr    error
	revision  int64
	revBase   int64
	revDiff   *editor.DiffState
	revSame   bool

	force          bool
	cascade        *CascadePreview
	cascadeErr     error
	cascadeLoading bool
	cascadeOpen    map[string]bool

	reviewed *reviewedDialog
	velero   *veleroDialog
	cnpg     *cnpgDialog

	drainOpts   DrainOptions
	plan        *DrainPlan
	planErr     error
	planLoading bool
}

func (dl *actionDialog) target() string {
	if dl.namespace == "" {
		return dl.item.Kind + " " + dl.name
	}
	return dl.item.Kind + " " + dl.namespace + "/" + dl.name
}

func (a *App) chooseAction(verb string) {
	d := a.detail
	if d == nil {
		return
	}
	if verb == actEdit {
		a.startEdit()
		return
	}
	switch verb {
	case actImages:
		a.openImages(d)
		return
	case actStopWorkflow:
		a.openStop(d.read.Resource)
		return
	case actSubmitTemplate:
		a.openSubmit(d.read.Resource)
		return
	}
	if a.chooseReviewed(d, verb) {
		return
	}
	dl := &actionDialog{
		verb: verb, item: d.item, namespace: d.namespace, name: d.name, open: true,
		uid:     str(d.read.Resource, "metadata", "uid"),
		version: str(d.read.Resource, "metadata", "resourceVersion"),
	}
	switch verb {
	case actScale:
		n, _ := num(d.read.Resource, "spec", "replicas")
		dl.replicas = float64(n)
		dl.replicasText = strconv.FormatInt(n, 10)
	case actDelete:
		a.loadCascade(dl)
	case actRollback:
		a.loadRevisions(dl)
	case actDrain:
		dl.drainOpts = DrainOptions{DeleteEmptyDirData: true}
		a.loadDrainPlan(dl)
	case actVeleroBackup, actVeleroPause, actVeleroResume, actVeleroDelete:
		a.startVeleroAction(dl)
	case actCNPGBackup, actCNPGRestart, actCNPGReload, actCNPGHibernate, actCNPGRehydrate, actCNPGRun, actCNPGSuspend, actCNPGResume:
		a.startCNPGAction(dl)
	}
	a.dlg = dl
}

func (a *App) loadRevisions(dl *actionDialog) {
	go func() {
		revs, err := a.client.Revisions(context.Background(), dl.item, dl.namespace, dl.name)
		a.post(func() {
			dl.revLoaded, dl.revisions, dl.revErr = true, revs, err
		})
	}()
}

func (a *App) loadDrainPlan(dl *actionDialog) {
	dl.planLoading = true
	opts := dl.drainOpts
	go func() {
		plan, err := a.client.DrainPlan(context.Background(), dl.name, opts)
		a.post(func() {
			if dl.drainOpts != opts {
				return
			}
			dl.planLoading = false
			dl.plan, dl.planErr = &plan, err
			if err != nil {
				dl.plan = nil
			}
		})
	}()
}

// runAction performs the reviewed action. Its result is reported once; the
// list and the open object then reload from what the cluster now says.
func (a *App) runAction(dl *actionDialog) {
	if dl.busy {
		return
	}
	dl.busy, dl.err = true, nil
	go func() {
		ctx := context.Background()
		msg, err := a.perform(ctx, dl)
		a.post(func() {
			dl.busy = false
			if err != nil {
				dl.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				if dl.verb == actDelete && !dl.force && errorStatus(err) == http.StatusConflict {
					a.rebindDelete(dl)
				}
				log.Printf("[nativeui] %s %s failed: %v", dl.verb, dl.target(), err)
				return
			}
			if a.dlg == dl {
				a.dlg = nil
			}
			a.notice = msg
			a.reloadList()
			if dl.velero != nil && a.velero.loaded {
				a.loadVelero()
			}
			if dl.cnpg != nil && a.cnpg.loaded {
				a.loadCNPG()
			}
			if dl.reviewed != nil && a.page == pageGPUs {
				a.loadGPUs()
			}
			if d := a.detail; d != nil && d.item.ID() == dl.item.ID() && d.namespace == dl.namespace && d.name == dl.name {
				if dl.verb == actDelete && !strings.Contains(msg, "finalizers") {
					a.closeDetail()
				} else {
					a.loadDetail()
				}
			}
		})
	}()
}

func (a *App) perform(ctx context.Context, dl *actionDialog) (string, error) {
	c := a.client
	if dl.reviewed != nil {
		return a.performReviewed(ctx, dl)
	}
	if dl.velero != nil {
		return a.performVelero(ctx, dl)
	}
	if dl.cnpg != nil {
		return a.performCNPG(ctx, dl)
	}
	switch dl.verb {
	case actDelete:
		var res DeleteResult
		var err error
		if dl.force {
			res, err = a.forceDelete(ctx, dl)
		} else {
			res, err = c.Delete(ctx, dl.item, dl.namespace, dl.name, dl.uid, dl.version)
		}
		if err != nil {
			return "", err
		}
		if len(res.PendingFinalizers) > 0 {
			return fmt.Sprintf("Deleting %s: waiting for finalizers (%s)", dl.target(), strings.Join(res.PendingFinalizers, ", ")), nil
		}
		return "Deleted " + dl.target(), nil
	case actScale:
		n := int(dl.replicas)
		return fmt.Sprintf("Scaled %s to %d", dl.target(), n), c.Scale(ctx, dl.item, dl.namespace, dl.name, n)
	case actRestart:
		res, err := c.Restart(ctx, dl.item, dl.namespace, dl.name, dl.uid)
		if err != nil {
			return "", restartError(err)
		}
		if !res.Changed {
			return dl.target() + " was already restarting", nil
		}
		return "Restarted " + dl.target(), nil
	case actPause, actResume:
		paused := dl.verb == actPause
		word := map[bool]string{true: "Paused", false: "Resumed"}[paused]
		return word + " the rollout of " + dl.target(), c.SetPaused(ctx, dl.item, dl.namespace, dl.name, paused)
	case actCordon, actUncordon:
		cordon := dl.verb == actCordon
		word := map[bool]string{true: "Cordoned", false: "Uncordoned"}[cordon]
		return word + " " + dl.target(), c.SetCordoned(ctx, dl.name, cordon)
	case actDrain:
		res, err := c.Drain(ctx, dl.name, dl.drainOpts)
		if err != nil {
			return "", err
		}
		return drainSummary(dl.target(), res), nil
	}
	return "", fmt.Errorf("unknown action %q", dl.verb)
}

// restartError says what a refused restart means for the user.
func restartError(err error) error {
	msg := map[string]string{
		"workload_changed":       "It changed since you opened it: review it again.",
		"workload_paused":        "Its rollout is paused: resume it first.",
		"restart_not_applicable": "Its update strategy does not restart pods on a template change (OnDelete, or a StatefulSet partition).",
		"workload_terminating":   "It is being deleted.",
		"restart_not_stored":     "An admission policy changed or dropped the restart marker, so nothing restarts.",
	}[errorCode(err)]
	if msg == "" {
		return err
	}
	return fmt.Errorf("%s (%v)", msg, err)
}

func drainSummary(target string, r DrainResult) string {
	switch r.Outcome {
	case "complete":
		return fmt.Sprintf("Drained %s: %d pods evicted", target, len(r.EvictedPods))
	case "started":
		return fmt.Sprintf("Draining %s: %d evictions accepted", target, len(r.EvictedPods))
	case "unconfirmed":
		return fmt.Sprintf("Drained %s, but %d pods could not be confirmed gone", target, len(r.UnconfirmedPods))
	}
	n := len(r.PendingPods) + len(r.Errors)
	return fmt.Sprintf("Drain of %s is incomplete: %d pods still there or refused", target, n)
}

// editState is an object's YAML being edited, then reviewed by dry run.
type editState struct {
	code *editor.State
	base string
	// force takes over fields other managers own. On at first: the whole live
	// object is sent back, so any field Helm or a controller owns would clash.
	force  bool
	assist *yamlAssist

	busy    bool
	err     error
	details bool

	review        *Preview
	reviewed      string // the text the review is of
	reviewedForce bool
	reviewCode    *editor.State
	moved         bool // the object changed after the review that was refused
}

// EditableYAML is the object as the user edits it: with its apiVersion and
// kind, which typed caches leave out, and without what the server owns
// (status, uid, resourceVersion, timestamps).
func EditableYAML(obj map[string]any, item KindItem) (string, error) {
	out := maps.Clone(obj)
	if str(out, "apiVersion") == "" {
		out["apiVersion"] = item.APIVersion()
	}
	if str(out, "kind") == "" {
		out["kind"] = item.Kind
	}
	delete(out, "status")
	if meta, ok := out["metadata"].(map[string]any); ok {
		meta = maps.Clone(meta)
		for _, k := range []string{"uid", "resourceVersion", "creationTimestamp", "generation", "managedFields", "selfLink"} {
			delete(meta, k)
		}
		out["metadata"] = meta
	}
	b, err := yaml.Marshal(out)
	return string(b), err
}

func (a *App) startEdit() {
	d := a.detail
	if d == nil {
		return
	}
	if isSecret(d.item) && !d.plain {
		a.showPlain(d, true)
	}
	text, err := EditableYAML(d.read.Resource, d.item)
	if err != nil {
		a.toast = "Could not prepare the YAML: " + err.Error()
		return
	}
	buf := editor.NewBuffer(text)
	buf.SetLanguage(editor.LanguageFor("resource.yaml"))
	d.edit = &editState{
		code: &editor.State{Buffer: buf, DiffBase: editor.NewBuffer(text)},
		base: text, force: true,
	}
	d.edit.assist = a.assistYAML(d.edit.code)
	d.tab = tabYAML
}

func (a *App) cancelEdit() {
	if d := a.detail; d != nil {
		d.edit = nil
	}
}

// reviewEdit asks the server for a dry run of the edited text.
func (a *App) reviewEdit() {
	d := a.detail
	if d == nil || d.edit == nil || d.edit.busy {
		return
	}
	ed := d.edit
	text, opts := ed.code.Buffer.String(), applyOptions{force: ed.force}
	ed.busy, ed.err = true, nil
	go func() {
		p, err := a.client.PreviewYAML(context.Background(), text, opts)
		a.post(func() {
			if d.edit != ed {
				return
			}
			ed.busy = false
			if err != nil {
				ed.err = err
				return
			}
			ed.takeReview(p, text, opts.force)
		})
	}()
}

// reviewAccepted reports whether every document of the review would apply.
func reviewAccepted(p *Preview) bool {
	if p == nil || len(p.Documents) == 0 {
		return false
	}
	for _, d := range p.Documents {
		if d.Status != "accepted" {
			return false
		}
	}
	return true
}

// applyEdit applies the text that was reviewed, bound to the review.
func (a *App) applyEdit() {
	d := a.detail
	if d == nil || d.edit == nil || d.edit.busy || !reviewAccepted(d.edit.review) {
		return
	}
	ed := d.edit
	if ed.code.Buffer.String() != ed.reviewed {
		ed.err = fmt.Errorf("the YAML changed since the review: review it again")
		return
	}
	ed.busy, ed.err = true, nil
	text, review, opts := ed.reviewed, *ed.review, applyOptions{force: ed.reviewedForce}
	go func() {
		res, err := a.client.ApplyYAML(context.Background(), text, review, opts)
		a.post(func() {
			if d.edit != ed {
				return
			}
			ed.busy = false
			if err != nil {
				ed.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
					return
				}
				a.refreshEditReview(d, ed, err)
				return
			}
			d.edit = nil
			msg := "Applied"
			if len(res) == 1 {
				msg = "Applied " + res[0].Kind + " " + res[0].Name
			}
			for _, r := range res {
				if len(r.Warnings) > 0 {
					msg += " (warnings: " + strings.Join(r.Warnings, "; ") + ")"
				}
			}
			a.notice = msg
			a.loadDetail()
			a.reloadList()
		})
	}()
}

// parseReplicas reads the replica field as it shows now. It runs every
// frame, not on Enter or blur, so the confirm button never acts on a number
// the field no longer shows. -1 marks a value that cannot be sent.
func (dl *actionDialog) parseReplicas() {
	n, err := strconv.Atoi(strings.TrimSpace(dl.replicasText))
	if err != nil || n < 0 || n > 10000 {
		dl.replicas = -1
		return
	}
	dl.replicas = float64(n)
}

// rebindDelete re-reads an object whose delete was refused because it
// changed, and binds the dialog to what it is now. Workloads mid-rollout
// change every few seconds, so without this every retry would be refused.
// The dialog says what happened; the user deletes again knowingly.
func (a *App) rebindDelete(dl *actionDialog) {
	go func() {
		read, err := a.client.GetResource(context.Background(), dl.item.Resource, dl.item.groupParam(), dl.namespace, dl.name)
		a.post(func() {
			if a.dlg != dl || err != nil {
				return
			}
			uid := str(read.Resource, "metadata", "uid")
			if uid != dl.uid {
				dl.err = fmt.Errorf("it was replaced by another object of the same name; close this and review that one")
				dl.open = true
				return
			}
			dl.version = str(read.Resource, "metadata", "resourceVersion")
			dl.err = fmt.Errorf("it changed since you opened it (now version %s). Delete again to delete it as it is now", dl.version)
		})
	}()
}

func errorStatus(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}
