package nativeui

import "testing"

func TestRayKinds(t *testing.T) {
	head := `"conditions":[{"type":"HeadPodReady","status":"True"}]`
	bkRun(t, []bkCase{
		{name: "workers missing", key: "ray.io/rayclusters", obj: `{"apiVersion":"ray.io/v1","status":{"readyWorkerReplicas":1,"desiredWorkerReplicas":3,` + head + `}}`, status: "Workers 1/3 ready", tone: ToneDegraded, cells: map[string]string{"workers": "1/3"}},
		{name: "stale", key: "ray.io/rayclusters", obj: `{"apiVersion":"ray.io/v1","metadata":{"generation":2},"status":{"observedGeneration":1,"state":"failed"}}`, status: "Status stale"},
		{name: "a job's deployment failure wins", key: "ray.io/rayjobs", obj: `{"status":{"jobStatus":"RUNNING","jobDeploymentStatus":"Failed"}}`, status: "Failed", tone: ToneUnhealthy},
		{name: "service rolls back", key: "ray.io/rayservices", obj: `{"status":{"activeServiceStatus":{"rayClusterName":"a"},"pendingServiceStatus":{"rayClusterName":"b"},"conditions":[{"type":"Ready","status":"True"},{"type":"RollbackInProgress","status":"True"}]}}`,
			status: "RollingBack", tone: ToneDegraded, cells: map[string]string{"clusters": "a pending: b"}},
		{name: "cron in the operator's zone", key: "ray.io/raycronjobs", obj: `{"spec":{"schedule":"0 * * * *"}}`, status: "Active", cells: map[string]string{"timeZone": "Operator local"}},
	})
}
