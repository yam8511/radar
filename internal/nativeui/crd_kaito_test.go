package nativeui

import "testing"

func TestKaitoKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "nodes", key: "kaito.sh/workspaces", obj: `{"resource":{"count":2,"instanceType":"gpu"},"inference":{"preset":{"name":"phi"}},"status":{"workerNodes":["a"],"conditions":[{"type":"ResourceReady","status":"True"},{"type":"InferenceReady","status":"False"}]}}`,
			status: "InferenceNotReady", tone: ToneDegraded, cells: map[string]string{"nodes": "1/2", "preset": "phi", "instanceType": "gpu"}},
		{name: "the state outranks the conditions", key: "kaito.sh/workspaces", obj: `{"status":{"state":"Ready","conditions":[{"type":"InferenceReady","status":"False"}]}}`, status: "Ready", tone: ToneHealthy},
		{name: "half ready", key: "kaito.sh/ragengines", obj: `{"spec":{"embedding":{"remote":{}}},"status":{"conditions":[{"type":"ResourceReady","status":"True"}]}}`, status: "Progressing", tone: ToneDegraded, cells: map[string]string{"embedding": "remote"}},
	})
}
