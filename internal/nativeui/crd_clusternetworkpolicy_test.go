package nativeui

import "testing"

func TestClusterNetworkPolicy(t *testing.T) {
	runNetCases(t, []netCase{{name: "rules", key: "policy.networking.k8s.io/clusternetworkpolicies",
		obj: `{"spec":{"priority":0,"subject":{"namespaces":{}},"ingress":[{"name":"mon","action":"Pass","from":[{"pods":{"namespaceSelector":{"matchLabels":{"a":"1"}},"podSelector":{}}}],"ports":[{"portRange":{"start":80,"end":90}}]}],
			"egress":[{"action":"Deny","to":[{"networks":["0.0.0.0/0"]}],"protocols":[{"udp":{"destinationPort":{"number":53}}}]}]}}`,
		shows: []string{"Priority=0", "Namespace Selector=All", "- mon [Pass]", "From=namespaces: a=1  pods: All", "Ports=TCP/80-90", "[Deny]", "To=networks: 0.0.0.0/0", "Ports=UDP/53"}}})
}
