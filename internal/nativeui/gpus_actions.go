package nativeui

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	ra "github.com/skyhook-io/radar/pkg/resourceactions"
)

func (c *Client) ActionAccess(ctx context.Context, id ra.ActionID, target ra.TargetRef) (ra.AccessVerdict, error) {
	var out ra.AccessResponse
	err := c.send(ctx, http.MethodPost, reviewedPath(id, "access"), nil, ra.AccessRequest{Target: target}, &out)
	return out.Access, err
}

var gpuScaleActions = map[string]struct {
	id       ra.ActionID
	resource string
}{
	"Deployment":  {ra.ActionDeploymentScale, "deployments"},
	"StatefulSet": {ra.ActionStatefulSetScale, "statefulsets"},
}

// gpuRowTarget is what a row's menu offers, read when the menu first opens
// rather than for every row on the page (GPUWorkloadRowActions).
type gpuRowTarget struct {
	loading bool

	scaleObj    map[string]any
	scaleBlock  string
	scaleAccess ra.AccessVerdict
	scaleErr    error

	kueueObj    map[string]any
	kueueAccess ra.AccessVerdict
	kueueErr    error
}

func gpuScaleSupported(row gpuWorkloadRow) bool {
	_, ok := gpuScaleActions[row.Ref.Kind]
	return ok && row.Ref.Group == "apps"
}

// kueueStopping is whether the Workload is active, so the action stops it.
func kueueStopping(obj map[string]any) bool {
	active, ok := dig(obj, "spec", "active").(bool)
	return !ok || active
}

func kueueEligible(obj map[string]any) bool {
	if obj == nil || str(obj, "metadata", "uid") == "" || dig(obj, "metadata", "deletionTimestamp") != nil {
		return false
	}
	conds, _ := dig(obj, "status", "conditions").([]any)
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m["type"] == "Finished" && m["status"] == "True" {
			return false
		}
	}
	return true
}

func (a *App) loadGPURowTarget(row gpuWorkloadRow) {
	v := a.gpu
	if v.rowTargets == nil {
		v.rowTargets = map[string]*gpuRowTarget{}
	}
	if t := v.rowTargets[row.ID]; t != nil && (t.loading || (t.scaleErr == nil && t.kueueErr == nil)) {
		return
	}
	t := &gpuRowTarget{loading: true}
	v.rowTargets[row.ID] = t
	ns := row.Ref.Namespace
	go func() {
		ctx := context.Background()
		var res gpuRowTarget
		if spec, ok := gpuScaleActions[row.Ref.Kind]; ok && gpuScaleSupported(row) {
			read, err := a.client.GetResource(ctx, spec.resource, "apps", ns, row.Ref.Name)
			res.scaleObj, res.scaleErr = read.Resource, err
			if err == nil {
				res.scaleBlock = manualScaleBlocked(read.Relationships)
				res.scaleAccess, res.scaleErr = a.client.ActionAccess(ctx, spec.id, ra.TargetRef{Namespace: ns, Name: row.Ref.Name})
			}
		}
		if row.KueueWorkload != "" {
			read, err := a.client.GetResource(ctx, "workloads", "kueue.x-k8s.io", ns, row.KueueWorkload)
			res.kueueObj, res.kueueErr = read.Resource, err
			if err == nil && kueueEligible(read.Resource) {
				id := cond(kueueStopping(read.Resource), ra.ActionKueueWorkloadStop, ra.ActionKueueWorkloadResume)
				res.kueueAccess, res.kueueErr = a.client.ActionAccess(ctx, id, ra.TargetRef{Namespace: ns, Name: row.KueueWorkload})
			}
		}
		for _, err := range []error{res.scaleErr, res.kueueErr} {
			if err != nil {
				log.Printf("[nativeui] Failed to read the actions of %s/%s: %v", ns, row.Ref.Name, err)
			}
		}
		a.post(func() {
			if v.rowTargets[row.ID] == t {
				*t = res
			}
		})
	}()
}

// manualScaleBlocked is the web UI's manualScaleBlockedReason: replicas an
// autoscaler owns are not scaled by hand.
func manualScaleBlocked(rel map[string]json.RawMessage) string {
	var refs []struct{ Kind, Namespace, Name string }
	if raw, ok := rel["scalers"]; ok {
		if err := json.Unmarshal(raw, &refs); err != nil {
			log.Printf("[nativeui] Failed to read scalers: %v", err)
		}
	}
	var names []string
	for _, r := range refs {
		k := strings.ToLower(r.Kind)
		if k != "horizontalpodautoscaler" && k != "scaledobject" {
			continue
		}
		names = append(names, r.Kind+" "+strings.TrimPrefix(r.Namespace+"/", "/")+r.Name)
	}
	if len(names) == 0 {
		return ""
	}
	return "Manual scaling is disabled because replicas are controlled by " + strings.Join(names, ", ") + ". Manage scaling there instead."
}

func accessExtra(loading bool, verdict ra.AccessVerdict, err error) (string, bool) {
	switch {
	case loading:
		return "Checking…", true
	case err != nil:
		return "Couldn't check", true
	case verdict == ra.AccessDenied:
		return "No permission", true
	case verdict != ra.AccessAllowed:
		return "Couldn't check", true
	}
	return "", false
}

func (a *App) gpuRowMenuItems(row gpuWorkloadRow) []overlay.MenuItem {
	t := a.gpu.rowTargets[row.ID]
	loading := t == nil || t.loading
	var items []overlay.MenuItem
	if gpuScaleSupported(row) {
		it := overlay.MenuItem{Key: "scale", Label: "Scale", Icon: lucide.Scale()}
		switch {
		case !loading && t.scaleErr == nil && row.UID != "" && str(t.scaleObj, "metadata", "uid") != row.UID:
			it.Extra, it.Disabled = "Replaced", true
		case !loading && t.scaleBlock != "":
			it.Extra, it.Disabled = "Autoscaled", true
		default:
			var err error
			var verdict ra.AccessVerdict
			if t != nil {
				err, verdict = t.scaleErr, t.scaleAccess
			}
			it.Extra, it.Disabled = accessExtra(loading, verdict, err)
		}
		items = append(items, it)
	}
	if row.KueueWorkload != "" {
		it := overlay.MenuItem{Key: "kueue", Label: "Stop in Kueue", Icon: lucide.Square()}
		if !loading && t.kueueObj != nil && !kueueStopping(t.kueueObj) {
			it.Label, it.Icon = "Resume in Kueue", lucide.Play()
		}
		switch {
		case !loading && t.kueueErr == nil && row.KueueWorkloadUID != "" && str(t.kueueObj, "metadata", "uid") != row.KueueWorkloadUID:
			it.Extra, it.Disabled = "Replaced", true
		case !loading && t.kueueErr == nil && !kueueEligible(t.kueueObj):
			it.Extra, it.Disabled = "Finished", true
		default:
			var err error
			var verdict ra.AccessVerdict
			if t != nil {
				err, verdict = t.kueueErr, t.kueueAccess
			}
			it.Extra, it.Disabled = accessExtra(loading, verdict, err)
		}
		items = append(items, it)
	}
	return items
}

func (a *App) startGPURowAction(row gpuWorkloadRow, key string) {
	t := a.gpu.rowTargets[row.ID]
	if t == nil || t.loading {
		return
	}
	ns := row.Ref.Namespace
	switch key {
	case "scale":
		spec := gpuScaleActions[row.Ref.Kind]
		n, _ := num(t.scaleObj, "spec", "replicas")
		if dig(t.scaleObj, "spec", "replicas") == nil {
			n = 1
		}
		a.openReviewed(&reviewedDialog{
			id: spec.id, target: ra.TargetRef{Namespace: ns, Name: row.Ref.Name},
			title: "Scale " + row.Ref.Name, confirm: "Apply", scale: true, baseline: n,
			replicasText: strconv.FormatInt(n, 10), blocked: t.scaleBlock,
			effect:  "Set desired replicas.",
			success: "Scaled to 0. It leaves this list once its Pods stop.",
		}, row.Ref.Kind, "apps")
	case "kueue":
		name := row.KueueWorkload
		if kueueStopping(t.kueueObj) {
			a.openReviewed(&reviewedDialog{
				id: ra.ActionKueueWorkloadStop, target: ra.TargetRef{Namespace: ns, Name: name},
				title: "Stop Workload " + name, confirm: "Stop", danger: true,
				effect:  "Deactivates this Kueue Workload. If it is admitted, Kueue evicts it and its pods stop; it stays out of the queue until resumed.",
				success: "Stopped in Kueue. It leaves this list once its Pods stop.",
			}, "Workload", "kueue.x-k8s.io")
			return
		}
		a.openReviewed(&reviewedDialog{
			id: ra.ActionKueueWorkloadResume, target: ra.TargetRef{Namespace: ns, Name: name},
			title: "Resume Workload " + name, confirm: "Resume",
			effect:  "Reactivates this Kueue Workload so Kueue can queue and admit it again. Admission can start its pods right away and, under its ClusterQueue preemption rules, evict other Workloads.",
			success: "Resumed in Kueue.",
		}, "Workload", "kueue.x-k8s.io")
	}
	// The next open reads the target again: it may have changed while the dialog was up.
	delete(a.gpu.rowTargets, row.ID)
}
