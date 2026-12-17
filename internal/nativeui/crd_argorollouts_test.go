package nativeui

import "testing"

func TestArgoKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "aborted rollout says so once", key: "argoproj.io/rollouts",
			obj:    `{"apiVersion":"argoproj.io/v1alpha1","kind":"Rollout","metadata":{"name":"web"},"spec":{"replicas":3,"strategy":{"canary":{"steps":[{"setWeight":20},{"pause":{}}]}}},"status":{"phase":"Degraded","message":"aborted by analysis","abort":true,"availableReplicas":3,"readyReplicas":3,"currentStepIndex":0}}`,
			status: "Rollout stalled", tone: ToneUnhealthy,
			cells: map[string]string{"ready": "3/3", "strategy": "Canary"}, shows: []string{"aborted by analysis"}},
		{name: "a dry run does not count", key: "argoproj.io/analysisruns",
			obj:    `{"metadata":{"labels":{"rollout-type":"Step","step-index":"2"}},"status":{"phase":"Successful","metricResults":[{"name":"a","phase":"Successful"},{"name":"b","phase":"Failed","dryRun":true}]}}`,
			status: "Successful", tone: ToneHealthy,
			cells: map[string]string{"metrics": "1/1 passing", "trigger": "Step (step 2)"}},
		{name: "inconclusive metric", key: "argoproj.io/analysisruns",
			obj:    `{"status":{"phase":"Failed","metricResults":[{"name":"a","phase":"Successful"},{"name":"b","phase":"Inconclusive"}]}}`,
			status: "Failed", tone: ToneUnhealthy, cells: map[string]string{"metrics": "1/2 not passing"}},
		{name: "workflow counts Pods only", key: "argoproj.io/workflows",
			obj:    `{"status":{"phase":"Failed","message":"child failed","startedAt":"2026-12-01T11:00:00Z","finishedAt":"2026-12-01T11:05:00Z","nodes":{"w":{"id":"w","type":"DAG","phase":"Failed"},"a":{"id":"a","type":"Pod","phase":"Succeeded"},"b":{"id":"b","type":"Pod","phase":"Failed","displayName":"build","message":"exit code 1"}}}}`,
			status: "Failed", tone: ToneUnhealthy, cells: map[string]string{"progress": "1/2", "duration": "5m"}, shows: []string{"child failed", "exit code 1"}},
		{name: "suspended cron workflow", key: "argoproj.io/cronworkflows", obj: `{"spec":{"suspend":true,"schedules":["0 1 * * *","0 2 * * *"]},"status":{"active":[{}]}}`,
			status: "Suspended", tone: ToneDegraded, cells: map[string]string{"schedule": "0 1 * * *, 0 2 * * *", "lastRun": "Never"}},
	})
}
