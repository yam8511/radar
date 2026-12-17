package nativeui

import "testing"

func TestKAIKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "quota", key: "scheduling.run.ai/queues", obj: `{"spec":{"resources":{"gpu":{"quota":-1},"cpu":{"quota":500},"memory":{"quota":1000}}},"status":{"conditions":[{"type":"OverQuota","status":"True"}]}}`,
			status: "Over quota", tone: ToneDegraded, cells: map[string]string{"priority": "100", "quota": "GPU: unlimited, CPU: 500m, Mem: 1000MB"}},
		{name: "group without a phase", key: "scheduling.run.ai/podgroups", obj: `{"status":{"running":2}}`, status: "Running", tone: ToneHealthy, cells: map[string]string{"queue": "-"}},
		{name: "node pool", key: "scheduling.run.ai/podgroups", obj: `{"status":{"schedulingConditions":[{"type":"UnschedulableOnNodePool","status":"True"}]}}`, status: "Unschedulable", tone: ToneDegraded},
	})
}
