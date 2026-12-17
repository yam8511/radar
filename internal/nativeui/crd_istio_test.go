package nativeui

import "testing"

func TestIstioKinds(t *testing.T) {
	const net, sec = "networking.istio.io/", "security.istio.io/"
	runNetCases(t, []netCase{
		{name: "no routes", key: net + "virtualservices", obj: `{"spec":{"hosts":["a"]}}`, status: "No Routes", tone: ToneUnhealthy},
		{name: "fault injection", key: net + "virtualservices", obj: `{"spec":{"hosts":["a"],"http":[{"fault":{"abort":{}}}]}}`, status: "Fault Injection", tone: ToneDegraded},
		{name: "strict", key: sec + "peerauthentications", obj: `{"spec":{"mtls":{"mode":"STRICT"}}}`, status: "Strict mTLS", tone: ToneHealthy},
		{name: "an allow policy that allows nothing", key: sec + "authorizationpolicies", obj: `{"spec":{}}`, status: "No allow rules", tone: ToneDegraded, shows: []string{"! No allow rules"}},
		{name: "a deny policy with no rules", key: sec + "authorizationpolicies", obj: `{"spec":{"action":"DENY"}}`, status: "Deny (0 rules)", shows: []string{"! No deny rules"}},
		{name: "a deny policy that denies all", key: sec + "authorizationpolicies", obj: `{"spec":{"action":"DENY","rules":[{}]}}`, status: "Deny (1 rule)", shows: []string{"! Matches all requests"}},
		{name: "a deny policy with a condition", key: sec + "authorizationpolicies", obj: `{"spec":{"action":"DENY","rules":[{"to":[{"operation":{"paths":["/x"]}}]}]}}`,
			status: "Deny (1 rule)", shows: []string{"/x"}, hides: []string{"Matches all requests"}},
	})
}
