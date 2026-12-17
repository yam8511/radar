package nativeui

import (
	"fmt"
	"strings"
	"time"
)

var volcanoKinds = map[string]kindView{
	"batch.volcano.sh/jobs":           {status: volcanoJobStatus, cells: volcanoJobCells},
	"scheduling.volcano.sh/queues":    {status: volcanoQueueStatus, cells: volcanoQueueCells},
	"scheduling.volcano.sh/podgroups": {status: volcanoPodGroupStatus, cells: volcanoPodGroupCells},
	"flow.volcano.sh/jobflows":        {status: volcanoFlowStatus, cells: volcanoFlowCells},
	"flow.volcano.sh/jobtemplates":    {status: volcanoTemplateStatus, cells: volcanoTemplateCells},
}

// volcanoPhase reads a phase against the tones a kind gives its phases.
func volcanoPhase(phase string, tones map[string]Tone) (string, Tone) {
	return firstNonEmpty(phase, "Unknown"), tones[phase]
}

func volcanoJobStatus(obj map[string]any) (string, Tone) {
	return volcanoPhase(str(obj, "status", "state", "phase"), map[string]Tone{
		"Running": ToneHealthy, "Failed": ToneUnhealthy, "Aborted": ToneUnhealthy, "Terminated": ToneUnhealthy,
		"Aborting": ToneDegraded, "Restarting": ToneDegraded, "Terminating": ToneDegraded,
	})
}

func volcanoQueueStatus(obj map[string]any) (string, Tone) {
	return volcanoPhase(str(obj, "status", "state"), map[string]Tone{"Open": ToneHealthy, "Closing": ToneDegraded})
}

func volcanoPodGroupStatus(obj map[string]any) (string, Tone) {
	phase := str(obj, "status", "phase")
	if phase != "Running" && bkTrue(obj, "Unschedulable") {
		return "Unschedulable", ToneDegraded
	}
	return volcanoPhase(phase, map[string]Tone{"Running": ToneHealthy})
}

func volcanoFlowStatus(obj map[string]any) (string, Tone) {
	return volcanoPhase(str(obj, "status", "state", "phase"), map[string]Tone{"Running": ToneHealthy, "Failed": ToneUnhealthy, "Terminating": ToneDegraded})
}

func volcanoTemplateStatus(map[string]any) (string, Tone) { return "Template", ToneNeutral }

func volcanoCounts(obj map[string]any, keys ...string) listCell {
	var parts []string
	for _, k := range keys {
		if n := n64(obj, "status", k); n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, k))
		}
	}
	return plainCell(strings.Join(parts, ", "))
}

func volcanoJobCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(volcanoJobStatus(obj))
	r.cells["queue"] = plainCell(firstNonEmpty(str(obj, "spec", "queue"), "default"))
	r.cells["minAvailable"] = plainCell("")
	for _, at := range []string{"spec", "status"} {
		if n, ok := num(obj, at, "minAvailable"); ok {
			r.cells["minAvailable"] = numCell(n)
			break
		}
	}
	r.cells["pods"] = volcanoCounts(obj, "running", "succeeded", "failed")
}

func volcanoQueueCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(volcanoQueueStatus(obj))
	r.cells["weight"] = numCell(bkOr(obj, 1, "spec", "weight"))
	r.cells["capability"] = plainCell(bkResourceList(bkMap(obj, "spec", "capability")))
	r.cells["allocated"] = plainCell(bkResourceList(bkMap(obj, "status", "allocated")))
	r.cells["podGroups"] = volcanoCounts(obj, "running", "inqueue", "pending", "completed", "unknown")
}

func volcanoPodGroupCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(volcanoPodGroupStatus(obj))
	r.cells["queue"] = plainCell(firstNonEmpty(str(obj, "spec", "queue"), "default"))
	r.cells["minMember"] = bkNumber(obj, "spec", "minMember")
}

func volcanoFlowCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(volcanoFlowStatus(obj))
	r.cells["flows"] = bkCount(bkLen(obj, "spec", "flows"))
}

func volcanoTemplateCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["tasks"] = bkCount(bkLen(obj, "spec", "tasks"))
}
