package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"
	ra "github.com/skyhook-io/radar/pkg/resourceactions"
)

// The actions of the web UI's ResourceActionsBar beyond the first ones:
// images, CronJob runs, eviction, and the roll back that is reviewed.
const (
	actImages      = "set-images"
	actTrigger     = "trigger"
	actCronSuspend = "cron-suspend"
	actCronResume  = "cron-resume"
	actEvict       = "evict"
)

const argoRolloutGroup = "argoproj.io"

func isRollout(item KindItem) bool {
	return item.Kind == "Rollout" && item.Group == argoRolloutGroup
}

func appsKind(item KindItem) bool { return item.Group == "apps" && restartableKinds[item.Kind] }

var rollbackActions = map[string]ra.ActionID{
	"Deployment": ra.ActionDeploymentRollback, "StatefulSet": ra.ActionStatefulSetRollback,
	"DaemonSet": ra.ActionDaemonSetRollback, "Rollout": ra.ActionRolloutRollback,
}

// extraActions are offered before the ones every object has.
func extraActions(d *detailState) []actionItem {
	obj, item := d.read.Resource, d.item
	var out []actionItem
	deleting := dig(obj, "metadata", "deletionTimestamp") != nil
	if (appsKind(item) || isRollout(item)) && !deleting {
		out = append(out, actionItem{Verb: actImages, Label: "Set image"})
	}
	if isRollout(item) {
		out = append(out, actionItem{Verb: actRestart, Label: "Restart"}, actionItem{Verb: actRollback, Label: "Roll back"})
	}
	if item.Kind == "CronJob" && item.Group == "batch" && !deleting {
		out = append(out, actionItem{Verb: actTrigger, Label: "Trigger"})
		if suspended, _ := dig(obj, "spec", "suspend").(bool); suspended {
			out = append(out, actionItem{Verb: actCronResume, Label: "Resume"})
		} else {
			out = append(out, actionItem{Verb: actCronSuspend, Label: "Suspend"})
		}
	}
	if item.Kind == "Pod" && item.Group == "" && evictable(obj) {
		out = append(out, actionItem{Verb: actEvict, Label: "Evict Pod", Danger: true})
	}
	return out
}

// evictable is whether a controller replaces the Pod once it is evicted and
// nothing on it is lost (PodEvictAction).
func evictable(pod map[string]any) bool {
	meta, _ := pod["metadata"].(map[string]any)
	if str(meta, "uid") == "" || meta["deletionTimestamp"] != nil {
		return false
	}
	if phase := str(pod, "status", "phase"); phase == "Succeeded" || phase == "Failed" {
		return false
	}
	if notes, _ := meta["annotations"].(map[string]any); notes["kubernetes.io/config.mirror"] != nil {
		return false
	}
	if slices.ContainsFunc(list(pod, "spec", "volumes"), func(v map[string]any) bool { return v["emptyDir"] != nil }) {
		return false
	}
	return slices.ContainsFunc(list(pod, "metadata", "ownerReferences"), func(o map[string]any) bool {
		is, _ := o["controller"].(bool)
		return is
	})
}

// chooseReviewed opens the actions whose preview the server answers. It
// reports whether verb is one of them.
func (a *App) chooseReviewed(d *detailState, verb string) bool {
	r := &reviewedDialog{target: ra.TargetRef{Namespace: d.namespace, Name: d.name}}
	switch {
	case verb == actTrigger:
		r.id, r.title, r.confirm = ra.ActionCronJobTrigger, "Trigger CronJob", "Trigger"
		r.effect = "Creates a Job from the CronJob's template now, outside its schedule."
		r.report = func(res ra.ExecuteResponse) string {
			for _, e := range res.Effects {
				if e.Object.Kind == "Job" && e.Object.Name != "" {
					return "Created Job " + e.Object.Namespace + "/" + e.Object.Name
				}
			}
			return "Triggered " + d.name
		}
	case verb == actCronSuspend:
		r.id, r.title, r.confirm = ra.ActionCronJobSuspend, "Suspend CronJob", "Suspend"
		r.effect = "Suspends future scheduled runs for this CronJob until resumed."
		r.success = "Suspended CronJob " + d.namespace + "/" + d.name
	case verb == actCronResume:
		r.id, r.title, r.confirm = ra.ActionCronJobResume, "Resume CronJob", "Resume"
		r.effect = "Resumes scheduled runs for this CronJob."
		r.success = "Resumed CronJob " + d.namespace + "/" + d.name
	case verb == actEvict:
		r.id, r.title, r.confirm, r.danger = ra.ActionPodEvict, "Evict Pod", "Evict", true
		r.effect = "Asks Kubernetes to evict this Pod, respecting its disruption budgets."
		r.note = "API acceptance only confirms Kubernetes accepted the eviction request; termination and controller follow-up happen separately."
		r.success = "Eviction of " + d.namespace + "/" + d.name + " accepted"
	case verb == actRestart && isRollout(d.item):
		r.id, r.title, r.confirm = ra.ActionRolloutRestart, "Restart Rollout", "Restart"
		r.effect = "Replaces the Rollout's Pods with new ones of the same revision."
		r.success = "Restarted Rollout " + d.namespace + "/" + d.name
	default:
		return false
	}
	a.openReviewed(r, d.item.Kind, d.item.Group)
	a.dlg.item = d.item
	return true
}

// reviewRollback turns the choice of a revision into the review of going
// back to it.
func (a *App) reviewRollback(dl *actionDialog) {
	id, ok := rollbackActions[dl.item.Kind]
	if !ok || dl.revision <= 0 {
		return
	}
	a.openReviewed(&reviewedDialog{
		id: id, target: ra.TargetRef{Namespace: dl.namespace, Name: dl.name},
		title: fmt.Sprintf("Roll back %s to revision #%d?", dl.name, dl.revision), confirm: "Roll back",
		effect:  "Restores the Pod template of that revision and rolls it out.",
		success: fmt.Sprintf("Rolling %s back to revision %d", dl.target(), dl.revision),
		fixed:   json.RawMessage(fmt.Sprintf(`{"revision":%d}`, dl.revision)),
	}, dl.item.Kind, dl.item.Group)
	a.dlg.item = dl.item
}

func stripTemplateHash(text string) string {
	lines := strings.Split(text, "\n")
	lines = slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "pod-template-hash:") })
	return strings.Join(lines, "\n")
}

// chooseRevision shows what going back to revision changes in the Pod
// template running now.
func (dl *actionDialog) chooseRevision(n int64) {
	dl.revision, dl.revDiff, dl.revSame = n, nil, false
	var now, then *Revision
	for i := range dl.revisions {
		r := &dl.revisions[i]
		if r.IsCurrent {
			now = r
		}
		if r.Number == n {
			then = r
		}
	}
	if now == nil || then == nil || now.Template == "" || then.Template == "" {
		return
	}
	dl.revBase = now.Number
	before, after := stripTemplateHash(now.Template), stripTemplateHash(then.Template)
	dl.revSame = before == after
	dl.revDiff = &editor.DiffState{Old: yamlBuffer(before), New: yamlBuffer(after), Inline: editor.DiffInlineWord, Layout: editor.DiffUnified}
}

// WorkloadImages is what GET /workloads/{kind}/{ns}/{name}/images answers.
type WorkloadImages struct {
	Target struct {
		Resource, Kind, Namespace, Name string
	} `json:"target"`
	Containers []containerImage `json:"containers"`
	Behavior   updateBehavior   `json:"behavior"`
}

type containerImage struct {
	Type  string `json:"type"` // container or initContainer
	Name  string `json:"name"`
	Image string `json:"image"`
}

func (c containerImage) key() string { return c.Type + "\x00" + c.Name }

type updateBehavior struct {
	Type        string `json:"type"`
	Partition   *int64 `json:"partition"`
	AutoPromote *bool  `json:"autoPromote"`
	Gated       *bool  `json:"gated"`
}

type imageUpdate struct {
	Type          string `json:"type"`
	Name          string `json:"name"`
	PreviousImage string `json:"previousImage"`
	Image         string `json:"image"`
}

func (c *Client) WorkloadImages(ctx context.Context, item KindItem, namespace, name string) (WorkloadImages, error) {
	var out WorkloadImages
	err := c.do(ctx, http.MethodGet, workloadPath(item, namespace, name, "images"), nil, &out)
	return out, err
}

func (c *Client) SetWorkloadImages(ctx context.Context, item KindItem, namespace, name string, updates []imageUpdate) error {
	return c.send(ctx, http.MethodPost, workloadPath(item, namespace, name, "images"), nil, map[string]any{"updates": updates}, nil)
}

func (b updateBehavior) describe() string {
	yes := func(v *bool) bool { return v != nil && *v }
	switch b.Type {
	case "paused":
		return "This controller is paused. Radar will save the template change, but no rollout starts until it is resumed."
	case "recreate":
		return "This Deployment uses Recreate. Existing Pods are stopped before replacement Pods start."
	case "onDelete":
		return "This controller uses OnDelete. Existing Pods keep running until they are deleted."
	case "partitioned":
		var n int64
		if b.Partition != nil {
			n = *b.Partition
		}
		return fmt.Sprintf("Only StatefulSet Pods with ordinal %d or higher update automatically.", n)
	case "canary":
		if yes(b.Gated) {
			return "Saving starts a new Argo canary using the Rollout’s configured steps."
		}
		return "This Rollout has no canary steps. Saving rolls the new revision out to 100% without a pause."
	case "blueGreen":
		if yes(b.AutoPromote) {
			return "Saving creates a new Argo preview revision, which Argo promotes to the active Service automatically once it is ready."
		}
		return "Saving creates a new Argo preview revision. Promotion remains a separate action."
	}
	return "Saving changes the Pod template and starts the controller’s rolling update."
}

// imagesDialog changes the images of a workload's containers.
type imagesDialog struct {
	item            KindItem
	namespace, name string
	managers        []Ref

	have    *WorkloadImages
	drafts  map[string]*string
	changed map[string]bool // the image changed in the cluster since it was shown
	acked   bool

	loading, busy    bool
	loadErr, sendErr error
	kept             string // what became of the drafts after a refusal
}

func (a *App) openImages(d *detailState) {
	dl := &imagesDialog{item: d.item, namespace: d.namespace, name: d.name, managers: d.relation("managers")}
	a.setImage = dl
	a.loadImages(dl, nil)
}

// loadImages reads the images. After a refused write, refused is its error,
// and what the user typed stays.
func (a *App) loadImages(dl *imagesDialog, refused error) {
	dl.loading, dl.loadErr = true, nil
	go func() {
		got, err := a.client.WorkloadImages(context.Background(), dl.item, dl.namespace, dl.name)
		a.post(func() {
			dl.loading, dl.busy, dl.loadErr = false, false, err
			dl.sendErr = refused
			if err != nil {
				dl.kept = cond(refused != nil, "Reload the current images before trying again.", "")
				return
			}
			dl.take(got)
			dl.kept = cond(refused != nil, "Current images were refreshed; your proposed images were preserved.", "")
		})
	}()
}

func (dl *imagesDialog) take(got WorkloadImages) {
	before := map[string]string{}
	if dl.have != nil {
		for _, c := range dl.have.Containers {
			before[c.key()] = c.Image
		}
	}
	drafts, changed := map[string]*string{}, map[string]bool{}
	for _, c := range got.Containers {
		text := c.Image
		old, known := before[c.key()]
		if was := dl.drafts[c.key()]; known && was != nil && strings.TrimSpace(*was) != old {
			text = *was
		}
		drafts[c.key()] = &text
		changed[c.key()] = known && old != c.Image
	}
	dl.have, dl.drafts, dl.changed = &got, drafts, changed
}

func (dl *imagesDialog) updates() (out []imageUpdate, empty bool) {
	if dl.have == nil {
		return nil, false
	}
	for _, c := range dl.have.Containers {
		image := strings.TrimSpace(*dl.drafts[c.key()])
		if image == "" {
			empty = true
		} else if image != c.Image {
			out = append(out, imageUpdate{Type: c.Type, Name: c.Name, PreviousImage: c.Image, Image: image})
		}
	}
	return out, empty
}

func (dl *imagesDialog) ready() bool {
	ups, empty := dl.updates()
	return len(ups) > 0 && !empty && !dl.busy && !dl.loading && dl.loadErr == nil && (len(dl.managers) == 0 || dl.acked)
}

func (a *App) sendImages(dl *imagesDialog) {
	if !dl.ready() {
		return
	}
	ups, _ := dl.updates()
	dl.busy, dl.sendErr, dl.kept = true, nil, ""
	go func() {
		err := a.client.SetWorkloadImages(context.Background(), dl.item, dl.namespace, dl.name, ups)
		a.post(func() {
			if err != nil {
				log.Printf("[nativeui] Failed to set the images of %s %s/%s: %v", dl.item.Kind, dl.namespace, dl.name, err)
				switch {
				case IsContextChanged(err):
					a.refreshCluster()
				case errorStatus(err) == http.StatusConflict:
					a.loadImages(dl, err)
					return
				}
				dl.busy, dl.sendErr = false, err
				return
			}
			dl.busy = false
			if a.setImage == dl {
				a.setImage = nil
			}
			a.notice = fmt.Sprintf("Updated %s of %s %s/%s", plural(len(ups), "image", "images"), dl.item.Kind, dl.namespace, dl.name)
			a.reloadList()
			a.reloadIfOpen(dl.item, dl.namespace, dl.name)
		})
	}()
}

func (a *App) reloadIfOpen(item KindItem, namespace, name string) {
	if d := a.detail; d != nil && d.item.ID() == item.ID() && d.namespace == namespace && d.name == name {
		a.loadDetail()
	}
}

// CascadePreview is what deleting an object also deletes, as far as Radar
// can tell (topology.CascadeDeletePreview).
type CascadePreview struct {
	Propagation        string             `json:"propagation"`
	RootResolved       *bool              `json:"rootResolved"`
	Dependents         []cascadeRef       `json:"dependents"`
	Basis              string             `json:"basis"`
	PossibleDependents []cascadeRef       `json:"possibleDependents"`
	Coverage           *cascadeCoverage   `json:"coverage"`
	NotEnumerated      []string           `json:"notEnumerated"`
	ControllerTeardown *cascadeController `json:"controllerTeardown"`
}

type cascadeRef struct {
	Kind      string `json:"kind"`
	Group     string `json:"group"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type cascadeCoverage struct {
	Complete bool `json:"complete"`
	Narrowed bool `json:"narrowed"`
}

type cascadeController struct {
	Controller  string       `json:"controller"`
	Action      string       `json:"action"`
	Destination string       `json:"destination"`
	Resources   []cascadeRef `json:"resources"`
	Terminating bool         `json:"terminating"`
}

func (c *Client) CascadePreview(ctx context.Context, item KindItem, namespace, name string) (CascadePreview, error) {
	var out CascadePreview
	err := c.do(ctx, http.MethodGet, objectPath("/resources", item.Resource, orDefault(namespace, "_"), name, "cascade-preview"), groupQuery(item.groupParam()), &out)
	return out, err
}

func (a *App) loadCascade(dl *actionDialog) {
	dl.cascadeLoading = true
	go func() {
		got, err := a.client.CascadePreview(context.Background(), dl.item, dl.namespace, dl.name)
		if err != nil {
			log.Printf("[nativeui] Failed to preview the deletion of %s: %v", dl.target(), err)
		}
		a.post(func() {
			dl.cascadeLoading, dl.cascade, dl.cascadeErr = false, &got, err
		})
	}()
}

// forceDelete deletes dl's object after reading it again: without
// preconditions a new object of the same name would go instead.
func (a *App) forceDelete(ctx context.Context, dl *actionDialog) (DeleteResult, error) {
	read, err := a.client.GetResource(ctx, dl.item.Resource, dl.item.groupParam(), dl.namespace, dl.name)
	if err != nil {
		return DeleteResult{}, err
	}
	if uid := str(read.Resource, "metadata", "uid"); uid != dl.uid {
		return DeleteResult{}, fmt.Errorf("it was replaced by another object of the same name; close this and review that one")
	}
	return a.client.ForceDelete(ctx, dl.item, dl.namespace, dl.name)
}

// cascadeGroup is the objects of one kind that go with a deletion.
type cascadeGroup struct {
	kind  string
	names []string
}

func groupCascade(refs []cascadeRef) []cascadeGroup {
	by := map[string][]string{}
	for _, r := range refs {
		kind := r.Kind
		if r.Group != "" {
			kind += " (" + r.Group + ")"
		}
		by[kind] = append(by[kind], strings.TrimPrefix(r.Namespace+"/"+r.Name, "/"))
	}
	out := make([]cascadeGroup, 0, len(by))
	for k, names := range by {
		out = append(out, cascadeGroup{k, names})
	}
	slices.SortFunc(out, func(x, y cascadeGroup) int { return strings.Compare(x.kind, y.kind) })
	return out
}
