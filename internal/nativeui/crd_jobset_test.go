package nativeui

import "testing"

func TestJobSetKinds(t *testing.T) {
	head := `"apiVersion":"jobset.x-k8s.io/v1alpha2","kind":"JobSet"`
	const key = "jobset.x-k8s.io/jobsets"
	bkRun(t, []bkCase{
		{name: "held by kueue", key: key, obj: `{` + head + `,"metadata":{"name":"a","labels":{"kueue.x-k8s.io/queue-name":"q"}},"spec":{"suspend":true},"status":{"conditions":[{"type":"Suspended","status":"True"}]}}`, status: "Held by Kueue"},
		{name: "suspended", key: key, obj: `{` + head + `,"metadata":{"name":"a"},"spec":{"suspend":true},"status":{"conditions":[{"type":"Suspended","status":"True"}]}}`, status: "Suspended"},
		{name: "failed, counts over the jobs", key: key, obj: `{` + head + `,"metadata":{"name":"a"},"status":{"restarts":2,"terminalState":"Failed","conditions":[{"type":"Failed","status":"True","reason":"FailedJobs"}],"replicatedJobsStatus":[{"name":"a","failed":1},{"name":"b","failed":2}]}}`,
			status: "FailedJobs", tone: ToneUnhealthy, cells: map[string]string{"failed": "3", "restarts": "2"}},
		{name: "lws updating", key: "leaderworkerset.x-k8s.io/leaderworkersets", obj: `{"status":{"readyReplicas":0,"conditions":[{"type":"Available","status":"False","reason":"x"},{"type":"UpdateInProgress","status":"True"}]}}`,
			status: "Updating", tone: ToneDegraded, cells: map[string]string{"ready": "0/1", "size": "1"}},
	})
}
