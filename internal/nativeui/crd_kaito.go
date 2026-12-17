package nativeui

import (
	"fmt"
	"time"

	"github.com/skyhook-io/radar/pkg/kagent"
)

var kaitoKinds = map[string]kindView{
	"kaito.sh/workspaces": {status: kaitoStatus, cells: kaitoCells},
	"kaito.sh/ragengines": {status: kaitoRAGStatus, cells: kaitoRAGCells},
}

func kaitoStatus(obj map[string]any) (string, Tone) {
	switch state := str(obj, "status", "state"); state {
	case "Failed":
		return state, ToneUnhealthy
	case "NotReady":
		return state, ToneDegraded
	case "Ready", "Running":
		return state, ToneHealthy
	case "Succeeded", "Pending":
		return state, ToneNeutral
	}
	switch {
	case bkTrue(obj, "WorkspaceSucceeded"):
		return "Succeeded", ToneNeutral
	case condition(obj, "ResourceReady") == "False":
		return firstNonEmpty(str(conditionOf(obj, "ResourceReady"), "reason"), "ResourcesNotReady"), ToneDegraded
	case condition(obj, "InferenceReady") == "False":
		return firstNonEmpty(str(conditionOf(obj, "InferenceReady"), "reason"), "InferenceNotReady"), ToneDegraded
	case condition(obj, "WorkspaceSucceeded") == "False":
		return firstNonEmpty(str(conditionOf(obj, "WorkspaceSucceeded"), "reason"), "NotReady"), ToneDegraded
	case bkTrue(obj, "ResourceReady", "InferenceReady", "JobStarted"):
		return "Progressing", ToneDegraded
	}
	return "Unknown", ToneNeutral
}

// kaitoCells reads a Workspace, which keeps its fields beside the metadata
// rather than under spec.
func kaitoCells(obj map[string]any, r *Row, _ time.Time) {
	have := bkLen(obj, "status", "workerNodes")
	nodes := plainCell(fmt.Sprint(have)).sortNum(float64(have))
	for _, want := range []string{val(obj, "status", "targetNodeCount"), val(obj, "resource", "count")} {
		if want != "" {
			nodes = plainCell(fmt.Sprintf("%d/%s", have, want)).sortNum(float64(have))
			break
		}
	}
	r.cells[colStatus] = badgeCell(kaitoStatus(obj))
	r.cells["instanceType"] = plainCell(str(obj, "resource", "instanceType"))
	r.cells["preset"] = plainCell(firstNonEmpty(str(obj, "inference", "preset", "name"), str(obj, "tuning", "preset", "name")))
	r.cells["nodes"] = nodes
}

func kaitoRAGStatus(obj map[string]any) (string, Tone) {
	nodes, service := conditionOf(obj, "ResourceReady"), conditionOf(obj, "ServiceReady")
	switch {
	case str(nodes, "status") == "False":
		return firstNonEmpty(str(nodes, "reason"), "ResourcesNotReady"), ToneDegraded
	case str(service, "status") == "False":
		return firstNonEmpty(str(service, "reason"), "ServiceNotReady"), ToneDegraded
	case str(nodes, "status") == "True" && str(service, "status") == "True":
		return "Ready", ToneHealthy
	case str(nodes, "status") == "True" || str(service, "status") == "True":
		return "Progressing", ToneDegraded
	}
	return "Unknown", ToneNeutral
}

func kaitoRAGCells(obj map[string]any, r *Row, _ time.Time) {
	embedding := ""
	switch at := bkMap(obj, "spec", "embedding"); {
	case at["local"] != nil:
		embedding = firstNonEmpty(str(at, "local", "modelID"), str(at, "local", "image"))
	case at["remote"] != nil:
		embedding = firstNonEmpty(kagent.StripURLCredentials(str(at, "remote", "url")), "remote")
	}
	r.cells[colStatus] = badgeCell(kaitoRAGStatus(obj))
	r.cells["embedding"] = plainCell(embedding)
	r.cells["instanceType"] = plainCell(str(obj, "spec", "compute", "instanceType"))
}
