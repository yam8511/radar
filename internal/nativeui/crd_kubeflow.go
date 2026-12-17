package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

var kubeflowKinds = map[string]kindView{
	"kubeflow.org/pytorchjobs":       {status: kubeflowJobStatus, cells: kubeflowJobCells},
	"kubeflow.org/tfjobs":            {status: kubeflowJobStatus, cells: kubeflowJobCells},
	"kubeflow.org/mpijobs":           {status: kubeflowJobStatus, cells: kubeflowJobCells},
	"trainer.kubeflow.org/trainjobs": {status: kubeflowTrainStatus, cells: kubeflowTrainCells},
}

func kubeflowJobStatus(obj map[string]any) (string, Tone) {
	for _, t := range []struct {
		typ  string
		tone Tone
	}{{"Failed", ToneUnhealthy}, {"Succeeded", ToneNeutral}, {"Suspended", ToneDegraded}, {"Restarting", ToneDegraded}, {"Running", ToneHealthy}} {
		if bkTrue(obj, t.typ) {
			return t.typ, t.tone
		}
	}
	return "Pending", ToneNeutral
}

// kubeflowReplicas counts each role. A role without a declared size has one
// its operator picks, which is left out rather than guessed.
func kubeflowReplicas(obj map[string]any) string {
	var specs map[string]any
	for _, k := range []string{"pytorchReplicaSpecs", "tfReplicaSpecs", "mpiReplicaSpecs"} {
		if specs = bkMap(obj, "spec", k); specs != nil {
			break
		}
	}
	statuses := bkMap(obj, "status", "replicaStatuses")
	roles := slices.Sorted(maps.Keys(specs))
	for _, role := range slices.Sorted(maps.Keys(statuses)) {
		if !slices.Contains(roles, role) {
			roles = append(roles, role)
		}
	}
	var out []string
	for _, role := range roles {
		text := fmt.Sprintf("%s %d", role, n64(statuses, role, "active")+n64(statuses, role, "succeeded"))
		if want := val(specs, role, "replicas"); want != "" {
			text += "/" + want
		}
		if failed := n64(statuses, role, "failed"); failed > 0 {
			text += fmt.Sprintf(" (%d failed)", failed)
		}
		out = append(out, text)
	}
	return strings.Join(out, ", ")
}

func kubeflowJobCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(kubeflowJobStatus(obj))
	r.cells["replicas"] = plainCell(kubeflowReplicas(obj))
	r.cells["elapsed"] = plainCell("")
	if start := stamp(obj, "status", "startTime"); !start.IsZero() {
		end := stamp(obj, "status", "completionTime")
		if end.IsZero() {
			end = now
		}
		r.cells["elapsed"] = plainCell(shortSpan(end.Sub(start))).sortNum(end.Sub(start).Seconds())
	}
}

func kubeflowTrainStatus(obj map[string]any) (string, Tone) {
	switch {
	case bkTrue(obj, "Failed"):
		return "Failed", ToneUnhealthy
	case bkTrue(obj, "Complete"):
		return "Complete", ToneNeutral
	case bkTrue(obj, "Suspended") || dig(obj, "spec", "suspend") == true:
		return "Suspended", ToneDegraded
	case slices.ContainsFunc(list(obj, "status", "jobsStatus"), func(j map[string]any) bool { return n64(j, "active") > 0 }):
		return "Running", ToneHealthy
	}
	return "Pending", ToneNeutral
}

func kubeflowTrainCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kubeflowTrainStatus(obj))
	r.cells["runtime"] = plainCell(str(obj, "spec", "runtimeRef", "name"))
	r.cells["suspended"] = plainCell(cond(dig(obj, "spec", "suspend") == true, "Yes", ""))
}
