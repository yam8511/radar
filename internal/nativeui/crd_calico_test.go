package nativeui

import "testing"

func TestCalicoKinds(t *testing.T) {
	const g = "projectcalico.org/"
	runNetCases(t, []netCase{
		{name: "types from the rules", key: g + "networkpolicies", obj: `{"spec":{"egress":[{"action":"Deny","protocol":"TCP","destination":{"notNets":["10.0.0.0/8"],"ports":[80,"8000:8010",{"port":1,"endPort":9}]}}]}}`,
			cells: map[string]string{"selector": "all workloads", "tier": "default", "order": "-", "types": "Egress", "rules": "0i / 1e"},
			shows: []string{"Egress Rules (1)", "[Deny]", "Destination Not Nets=10.0.0.0/8", "Ports=TCP/80, TCP/8000:8010, TCP/1-9", "-> Tier.projectcalico.org /default"}, hides: []string{"Ingress Rules"}},
		{name: "no rules", key: "crd." + g + "globalnetworkpolicies", obj: `{"spec":{"selector":"a == 'b'","order":10.5}}`,
			cells: map[string]string{"selector": "a == 'b'", "order": "10.5", "types": "Ingress"}, shows: []string{"No explicit ingress rules", "-> Tier.crd.projectcalico.org"}},
		{name: "a staged deletion", key: g + "stagednetworkpolicies", obj: `{"metadata":{"name":"p"},"spec":{"stagedAction":"Delete","tier":"sec"}}`,
			cells: map[string]string{"selector": "-", "stagedAction": "Delete"}, shows: []string{"Promoting this removes p from the sec tier", "Selector=not applicable"}, hides: []string{"Staged preview"}},
		{name: "a staged policy", key: g + "stagedglobalnetworkpolicies", obj: `{"spec":{"stagedAction":"Set","ingress":[{"action":"Allow","http":{"methods":["GET"],"paths":[{"prefix":"/a"}]},"icmp":{"type":8}}]}}`,
			shows: []string{"! Staged preview", "HTTP Methods=GET", "HTTP Paths=prefix: /a", "ICMP=type 8", "Source=Any source"}},
		{name: "a staged Kubernetes policy", key: g + "stagedkubernetesnetworkpolicies", obj: `{"metadata":{"namespace":"shop"},"spec":{"podSelector":{"matchLabels":{"a":"b"}},"egress":[{}]}}`,
			cells: map[string]string{"selector": "a=b", "types": "Ingress, Egress", "rules": "0i / 1e"}, shows: []string{"! Staged preview", "No inbound traffic allowed by this policy"}},
		{name: "a pool", key: g + "ippools", obj: `{"spec":{"cidr":"fd00::/48","ipipMode":"Never","vxlanMode":"Always","disabled":true}}`,
			cells: map[string]string{"blockSize": "122", "encapsulation": "VXLAN Always", "disabled": "Disabled", "allowedUses": "Workload, Tunnel", "nodeSelector": "all()"}},
		{name: "a tier", key: g + "tiers", obj: `{"spec":{}}`, cells: map[string]string{"order": "-", "defaultAction": "Deny"}, shows: []string{"Last (lowest precedence)"}},
	})
}
