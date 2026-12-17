package nativeui

import "testing"

func TestKarpenter(t *testing.T) {
	claim := func(conds string) string {
		return `{"apiVersion":"karpenter.sh/v1","kind":"NodeClaim","metadata":{"name":"n","labels":{"karpenter.sh/capacity-type":"spot","karpenter.sh/nodepool":"general"}},
			"spec":{"nodeClassRef":{"group":"karpenter.k8s.aws","kind":"EC2NodeClass","name":"default"},"requirements":[{"key":"node.kubernetes.io/instance-type","operator":"In","values":["m5.large"]}]},
			"status":{"conditions":[` + conds + `]}}`
	}
	const notReady = `{"type":"Ready","status":"False","reason":"UnhealthyDependents"}`
	runInfraCases(t, []infraCase{
		{name: "launched is progress, not failure", kind: "karpenter.sh/nodeclaims", obj: claim(`{"type":"Launched","status":"True"},` + notReady), status: "Launched", tone: ToneDegraded,
			cells: map[string]string{"instanceType": "m5.large", "capacityType": "spot", "nodePool": "general", "zone": "-"}, shows: []string{"EC2NodeClass/default"}},
		{name: "never launched", kind: "karpenter.sh/nodeclaims", obj: claim(notReady), status: "UnhealthyDependents", tone: ToneUnhealthy, alerts: "NodeClaim Not Ready"},
		{name: "new claim", kind: "karpenter.sh/nodeclaims", obj: claim(""), status: "Pending"},
		{name: "pool", kind: "karpenter.sh/nodepools", status: "Ready", tone: ToneHealthy,
			obj: `{"apiVersion":"karpenter.sh/v1","kind":"NodePool","metadata":{"name":"p"},"spec":{"limits":{"cpu":"100"},"template":{"spec":{"nodeClassRef":{"name":"default"}}}},
				"status":{"resources":{"cpu":"8"},"conditions":[{"type":"Ready","status":"True"}]}}`,
			cells: map[string]string{"nodeClass": "default", "limits": "CPU: 100", "disruption": "WhenEmptyOrUnderutilized"},
			shows: []string{"8 cores provisioned / 100 cores limit"}},
	})
}
