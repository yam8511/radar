package nativeui

import "testing"

func TestKedaKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "paused wins over fallback", key: "keda.sh/scaledobjects",
			obj:    `{"metadata":{"annotations":{"autoscaling.keda.sh/paused":"true"}},"status":{"conditions":[{"type":"Fallback","status":"True"}]}}`,
			status: "Paused"},
		{name: "fallback", key: "keda.sh/scaledobjects", obj: `{"status":{"conditions":[{"type":"Ready","status":"True"},{"type":"Fallback","status":"True"}]}}`,
			status: "Fallback", tone: ToneUnhealthy, shows: []string{"| Fallback | True |"}},
		{name: "no fallback is good", key: "keda.sh/scaledobjects", obj: `{"status":{"conditions":[{"type":"Ready","status":"True"},{"type":"Active","status":"True"},{"type":"Fallback","status":"False"}]}}`,
			status: "Active", tone: ToneHealthy},
		{name: "strategy default", key: "keda.sh/scaledjobs", obj: `{"spec":{"triggers":[{"type":"kafka"},{"type":"cron"}]},"status":{"conditions":[{"type":"Ready","status":"True"}]}}`,
			status: "Ready", tone: ToneHealthy, cells: map[string]string{"strategy": "default"}},
	})
}
