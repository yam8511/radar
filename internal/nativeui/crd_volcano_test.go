package nativeui

import "testing"

func TestVolcanoKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "job", key: "batch.volcano.sh/jobs", obj: `{"spec":{"minAvailable":2},"status":{"state":{"phase":"Restarting"},"running":1,"failed":2}}`,
			status: "Restarting", tone: ToneDegraded, cells: map[string]string{"queue": "default", "minAvailable": "2", "pods": "1 running, 2 failed"}},
		{name: "queue", key: "scheduling.volcano.sh/queues", obj: `{"spec":{"capability":{"cpu":"4","memory":"8Gi","nvidia.com/gpu":"2","pods":"9"}},"status":{"state":"Open","pending":1}}`,
			status: "Open", tone: ToneHealthy, cells: map[string]string{"weight": "1", "capability": "CPU: 4, Mem: 8Gi, GPU: 2, +1 more", "podGroups": "1 pending", "allocated": "-"}},
		{name: "unschedulable group", key: "scheduling.volcano.sh/podgroups", obj: `{"status":{"phase":"Inqueue","conditions":[{"type":"Unschedulable","status":"True"}]}}`, status: "Unschedulable", tone: ToneDegraded},
		{name: "a running group was unschedulable once", key: "scheduling.volcano.sh/podgroups", obj: `{"status":{"phase":"Running","conditions":[{"type":"Unschedulable","status":"True"}]}}`, status: "Running", tone: ToneHealthy},
	})
}
