package nativeui

import (
	"fmt"
	"testing"
)

const gatewayTestAPI = "gateway.networking.k8s.io/"

func TestGatewayKinds(t *testing.T) {
	route := func(gen int, accepted, resolved string) string {
		return fmt.Sprintf(`{"kind":"HTTPRoute","metadata":{"name":"r","namespace":"shop","generation":2},
			"spec":{"parentRefs":[{"name":"gw"}],"hostnames":["a.example"],"rules":[{"backendRefs":[{"name":"web","port":80}]}]},
			"status":{"parents":[{"parentRef":{"name":"gw"},"controllerName":"x/y","conditions":[
			{"type":"Accepted","status":%q,"reason":"NotAllowedByListeners","observedGeneration":%d},
			{"type":"ResolvedRefs","status":%q,"reason":"BackendNotFound","observedGeneration":%d}]}]}}`, accepted, gen, resolved, gen)
	}
	runNetCases(t, []netCase{
		{name: "accepted", key: gatewayTestAPI + "httproutes", obj: route(2, "True", "True"), status: "Accepted", tone: ToneHealthy},
		{name: "refused", key: gatewayTestAPI + "httproutes", obj: route(2, "False", "True"), status: "Not Accepted", tone: ToneUnhealthy},
		{name: "a missing backend", key: gatewayTestAPI + "httproutes", obj: route(2, "True", "False"), status: "Degraded", tone: ToneDegraded},
		{name: "a verdict on an older version", key: gatewayTestAPI + "httproutes", obj: route(1, "False", "False"), status: "Pending", tone: ToneDegraded},
		{name: "accepted but not programmed", key: gatewayTestAPI + "gateways", status: "Accepted", tone: ToneDegraded,
			obj: `{"status":{"conditions":[{"type":"Accepted","status":"True"},{"type":"Programmed","status":"False"}]}}`},
	})
}

func TestGatewayPolicyVerdict(t *testing.T) {
	ancestor := func(typ, status, reason string) string {
		return fmt.Sprintf(`{"ancestorRef":{"name":"gw"},"conditions":[{"type":%q,"status":%q,"reason":%q}]}`, typ, status, reason)
	}
	ok := ancestor("Accepted", "True", "Accepted")
	for _, c := range []struct {
		ancestors, text string
		tone            Tone
	}{
		{ok + "," + ok, "Accepted", ToneHealthy},
		{ok + "," + ancestor("Accepted", "False", "Conflicted"), "Conflicted (1/2)", ToneUnhealthy},
		{ancestor("Accepted", "False", "Conflicted") + "," + ancestor("Accepted", "False", "Invalid"), "2/2 failed", ToneUnhealthy},
		{ancestor("Accepted", "False", "Pending"), "Pending", ToneDegraded},
	} {
		cell, found := gatewayPolicy(netObj(t, `{"status":{"ancestors":[`+c.ancestors+`]}}`))
		if !found || cell.text != c.text || cell.tone != c.tone {
			t.Errorf("%s: %q %v, want %q %v", c.ancestors, cell.text, cell.tone, c.text, c.tone)
		}
	}
	if _, found := gatewayPolicy(map[string]any{}); found {
		t.Error("an object without ancestors read as a policy")
	}
}

func TestGatewayHostURL(t *testing.T) {
	route := netObj(t, `{"metadata":{"name":"r","namespace":"shop"},"spec":{"parentRefs":[{"name":"gw","namespace":"infra"}],
		"rules":[{"matches":[{"path":{"type":"PathPrefix","value":"/"}}]}]}}`)
	listener := func(name, proto, host string, port int, from string) string {
		return fmt.Sprintf(`{"name":%q,"protocol":%q,"hostname":%q,"port":%d,"allowedRoutes":{"namespaces":{"from":%q}}}`, name, proto, host, port, from)
	}
	for _, c := range []struct{ name, listeners, want string }{
		{"https before http", listener("a", "HTTP", "", 80, "All") + "," + listener("b", "HTTPS", "*.example", 443, "All"), "https://a.example"},
		{"an unusual port", listener("a", "HTTP", "", 8080, "All"), "http://a.example:8080"},
		{"routes of other namespaces refused", listener("a", "HTTP", "", 80, "Same"), ""},
		{"a more specific listener takes the host", listener("a", "HTTP", "", 80, "All") + "," + listener("b", "HTTP", "a.example", 80, "Same"), ""},
	} {
		gw := netObj(t, `{"metadata":{"name":"gw","namespace":"infra"},"spec":{"listeners":[`+c.listeners+`]}}`)
		if got := gatewayHostURL("a.example", route, map[string]map[string]any{"infra/gw": gw}); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := gatewayHostURL("a.example", route, nil); got != "" {
		t.Errorf("an unread Gateway gave %q", got)
	}
}
