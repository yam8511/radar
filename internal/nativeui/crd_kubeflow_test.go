package nativeui

import "testing"

func TestKubeflowKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "counts each role", key: "kubeflow.org/pytorchjobs",
			obj:    `{"spec":{"pytorchReplicaSpecs":{"Master":{"replicas":1},"Worker":{}}},"status":{"startTime":"2026-12-01T10:00:00Z","completionTime":"2026-12-01T11:30:00Z","replicaStatuses":{"Master":{"succeeded":1},"Worker":{"active":2,"failed":1}},"conditions":[{"type":"Running","status":"False"},{"type":"Succeeded","status":"True"}]}}`,
			status: "Succeeded", cells: map[string]string{"replicas": "Master 1/1, Worker 2 (1 failed)", "elapsed": "1h"}},
		{name: "failed wins", key: "kubeflow.org/mpijobs", obj: `{"status":{"startTime":"2026-12-01T11:00:00Z","conditions":[{"type":"Running","status":"True"},{"type":"Failed","status":"True"}]}}`,
			status: "Failed", tone: ToneUnhealthy, cells: map[string]string{"elapsed": "1h", "replicas": "-"}},
		{name: "train job runs", key: "trainer.kubeflow.org/trainjobs", obj: `{"status":{"jobsStatus":[{"active":0},{"active":1}]}}`, status: "Running", tone: ToneHealthy, cells: map[string]string{"suspended": "-"}},
		{name: "train job to be suspended", key: "trainer.kubeflow.org/trainjobs", obj: `{"spec":{"suspend":true},"status":{"jobsStatus":[{"active":1}]}}`, status: "Suspended", tone: ToneDegraded, cells: map[string]string{"suspended": "Yes"}},
	})
}
