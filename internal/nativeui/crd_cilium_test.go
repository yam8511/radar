package nativeui

import "testing"

func TestCiliumPolicies(t *testing.T) {
	runNetCases(t, []netCase{
		{name: "rules", key: "cilium.io/ciliumnetworkpolicies", obj: `{"spec":{"endpointSelector":{},"enableDefaultDeny":{"egress":false},
			"ingress":[{"fromEndpoints":[{"matchLabels":{"app":"a"}}],"toPorts":[{"ports":[{"port":"80","protocol":"TCP"}],"rules":{"http":[{"method":"GET","path":"/x"}]}}]},{}],
			"egress":[{"toFQDNs":[{"matchPattern":"*.example"}],"toGroups":[{"aws":{"region":"eu"}}],"icmps":[{"fields":[{"type":8}]}]}]}}`,
			shows: []string{"Endpoint Selector=All endpoints in namespace", "Default Deny=Egress: No", "From Endpoints=app=a", "Ports=TCP/80", "HTTP (TCP/80)=GET /x", "[Allow all]",
				"To FQDNs=*.example", "To Groups=AWS: eu", "ICMP=IPv4 type 8"}},
		{name: "several rules", key: "cilium.io/ciliumclusterwidenetworkpolicies", obj: `{"specs":[{"endpointSelector":{"matchLabels":{"a":"1"}}},{"nodeSelector":{}}]}`,
			shows: []string{"Target (rule 1)", "a=1", "Target (rule 2)", "Node Selector=All nodes"}},
	})
}
