package nativeui

import (
	"slices"
	"strings"
	"time"
)

var kaiKinds = map[string]kindView{
	"scheduling.run.ai/queues":    {status: kaiQueueStatus, cells: kaiQueueCells},
	"scheduling.run.ai/podgroups": {status: kaiPodGroupStatus, cells: kaiPodGroupCells},
}

func kaiQueueStatus(obj map[string]any) (string, Tone) {
	if bkTrue(obj, "Orphan") {
		return firstNonEmpty(str(conditionOf(obj, "Orphan"), "reason"), "Orphan"), ToneUnhealthy
	}
	if bkTrue(obj, "OverQuota") {
		return firstNonEmpty(str(conditionOf(obj, "OverQuota"), "reason"), "Over quota"), ToneDegraded
	}
	return "Configured", ToneNeutral
}

// kaiQuota writes the quotas in KAI's units: GPUs, millicpus and megabytes,
// -1 for no limit.
func kaiQuota(obj map[string]any) string {
	var parts []string
	for _, q := range [][3]string{{"gpu", "GPU: ", ""}, {"cpu", "CPU: ", "m"}, {"memory", "Mem: ", "MB"}} {
		switch v := val(obj, "spec", "resources", q[0], "quota"); v {
		case "":
		case "-1":
			parts = append(parts, q[1]+"unlimited")
		default:
			parts = append(parts, q[1]+v+q[2])
		}
	}
	return strings.Join(parts, ", ")
}

func kaiQueueCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kaiQueueStatus(obj))
	r.cells["parentQueue"] = plainCell(str(obj, "spec", "parentQueue"))
	r.cells["priority"] = numCell(bkOr(obj, 100, "spec", "priority"))
	r.cells["quota"] = plainCell(kaiQuota(obj))
	r.cells["allocated"] = plainCell(bkResourceList(bkMap(obj, "status", "allocated")))
}

func kaiPodGroupStatus(obj map[string]any) (string, Tone) {
	phase := str(obj, "status", "phase")
	blocked := bkTrue(obj, "Unschedulable") || slices.ContainsFunc(list(obj, "status", "schedulingConditions"), func(c map[string]any) bool {
		return str(c, "type") == "UnschedulableOnNodePool" && str(c, "status") == "True"
	})
	switch {
	case phase == "Running":
		return phase, ToneHealthy
	case blocked:
		return "Unschedulable", ToneDegraded
	case phase == "Failed":
		return phase, ToneUnhealthy
	case phase == "" && n64(obj, "status", "running") > 0:
		// Only the Run:ai platform writes a phase; KAI itself counts Pods.
		return "Running", ToneHealthy
	}
	return firstNonEmpty(phase, "Unknown"), ToneNeutral
}

func kaiPodGroupCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kaiPodGroupStatus(obj))
	r.cells["queue"] = plainCell(str(obj, "spec", "queue"))
	r.cells["minMember"] = bkNumber(obj, "spec", "minMember")
}
