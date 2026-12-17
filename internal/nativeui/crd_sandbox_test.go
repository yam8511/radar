package nativeui

import "testing"

func TestAgentRuntimeKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "a suspended sandbox is not failing", key: "agents.x-k8s.io/sandboxes",
			obj:    `{"apiVersion":"agents.x-k8s.io/v1beta1","kind":"Sandbox","metadata":{"name":"a","generation":2},"spec":{"operatingMode":"Suspended","shutdownTime":"2026-12-01T14:00:00Z"},"status":{"conditions":[{"type":"Ready","status":"False","reason":"SandboxSuspended","observedGeneration":2},{"type":"Suspended","status":"True","observedGeneration":2}]}}`,
			status: "Suspended", cells: map[string]string{"operatingMode": "Suspended", "expires": "in 2h"}, shows: []string{"| Suspended | True |  |  | 0", "| Ready | False | SandboxSuspended |  | 0"}},
		{name: "a warm pool leaves a zero out", key: "extensions.agents.x-k8s.io/sandboxwarmpools", obj: `{"metadata":{"generation":1},"spec":{"replicas":3},"status":{"observedGeneration":1}}`,
			status: "Warming", tone: ToneDegraded, cells: map[string]string{"warmReady": "0/3"}},
		{name: "unresolved worker class", key: "ate.dev/workerpools",
			obj:    `{"metadata":{"generation":2},"spec":{"replicas":2,"sandboxClasses":[{"name":"gvisor"}]},"status":{"sandboxClasses":[{"name":"gvisor","configRef":{"name":"old"},"pendingConfigRef":{"name":"new"},"conditions":[{"type":"Resolved","status":"False","reason":"NotFound","message":"no such config","observedGeneration":1}]}]}}`,
			status: "NotFound", tone: ToneDegraded, cells: map[string]string{"workers": "0/2", "sandboxClass": "gvisor", "sandboxConfig": "old → new"}, shows: []string{"Reported for generation 1; the pool is now at generation 2. no such config"}},
		{name: "workers on their way", key: "ate.dev/workerpools", obj: `{"metadata":{"generation":1},"spec":{"replicas":2},"status":{"readyReplicas":1,"replicas":2,"selector":"a=b","sandboxClasses":[{"name":"g","conditions":[{"type":"Resolved","status":"True","observedGeneration":1}]}]}}`,
			status: "Scaling", tone: ToneDegraded, cells: map[string]string{"workers": "1/2"}, shows: []string{"1 of 2 workers ready."}},
	})
}
