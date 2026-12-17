package nativeui

import "testing"

func TestInferenceKinds(t *testing.T) {
	const pool = "inference.networking.k8s.io/inferencepools"
	parent := func(name, conds string) string {
		return `{"parentRef":{"kind":"` + map[bool]string{true: "Status", false: "Gateway"}[name == "default"] + `","name":"` + name + `"},"conditions":[` + conds + `]}`
	}
	yes, no := `{"type":"Accepted","status":"True"}`, `{"type":"Accepted","status":"False","reason":"NotSupportedByParent"}`
	status := func(parents string) string { return `{"status":{"parents":[` + parents + `]}}` }
	runNetCases(t, []netCase{
		{name: "the placeholder parent", key: pool, obj: status(parent("default", yes)), status: "Not referenced"},
		{name: "accepted", key: pool, obj: status(parent("gw", yes)), status: "Accepted", tone: ToneHealthy},
		{name: "by some", key: pool, obj: status(parent("gw", yes) + "," + parent("gw2", no)), status: "Partially accepted", tone: ToneDegraded},
		{name: "refused", key: pool, obj: status(parent("gw", no)), status: "NotSupportedByParent", tone: ToneUnhealthy},
		{name: "a missing reference comes first", key: pool, obj: status(parent("gw", yes+`,{"type":"ResolvedRefs","status":"False"}`)), status: "RefsNotResolved", tone: ToneDegraded},
		{name: "columns", key: pool, obj: `{"spec":{"selector":{"matchLabels":{"a":"1","b":"2","c":"3"}},"targetPorts":[{"number":8000},{"number":8001}],"endpointPickerRef":{"name":"epp"}}}`,
			cells: map[string]string{"selector": "a=1, b=2 +1", "targetPorts": "8000, 8001", "extensionRef": "epp"}},
		{name: "an alpha pool", key: "inference.networking.x-k8s.io/inferencepools", obj: `{"spec":{"selector":{"a":"1"},"targetPortNumber":8000,"extensionRef":{"name":"epp"}}}`,
			cells: map[string]string{"selector": "a=1", "targetPorts": "8000", "extensionRef": "epp"}},
		{name: "an objective", key: "llm-d.ai/inferenceobjectives", obj: `{"spec":{"poolRef":{"name":"p"},"priority":-5}}`, status: "Unknown", cells: map[string]string{"poolRef": "p", "priority": "-5"}},
	})
}
