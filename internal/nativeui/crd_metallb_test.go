package nativeui

import (
	"fmt"
	"testing"
)

func TestMetalLBKinds(t *testing.T) {
	const pool = metallbGroup + "/ipaddresspools"
	count := func(a4, f4, a6, f6 string) string {
		return fmt.Sprintf(`{"status":{"assignedIPv4":%s,"availableIPv4":%s,"assignedIPv6":%s,"availableIPv6":%s}}`, a4, f4, a6, f6)
	}
	runNetCases(t, []netCase{
		{name: "counters of an older version", key: pool, obj: `{"status":{"assignedIPv4":1}}`, status: "Not reported", cells: map[string]string{"poolAssigned": "-", "poolAutoAssign": "Yes"}},
		{name: "not loaded", key: pool, obj: count("0", "0", "0", "0"), status: "No addresses", tone: ToneDegraded, shows: []string{"! MetalLB reports no addresses"}},
		{name: "used up", key: pool, obj: count("8", "0", "0", "0"), status: "Exhausted", tone: ToneDegraded, shows: []string{"! Every address in this pool"}},
		{name: "one family used up", key: pool, obj: count("8", "0", "0", "9e18"), status: "IPv4 exhausted", tone: ToneDegraded,
			cells: map[string]string{"poolAssigned": "IPv4 8 / 8 · IPv6 0 / Unlimited"}, shows: []string{"! Every IPv4 address in this pool"}},
		{name: "free", key: pool, obj: count("1200", "34567", "0", "0"), status: "Available", tone: ToneHealthy, shows: []string{"1,200 of 35,767 (34,567 available)"}},
		{name: "every pool", key: metallbGroup + "/l2advertisements", obj: `{}`, cells: map[string]string{"advertisedPools": "All pools", "advertisedNodes": "All nodes", "l2Interfaces": "All"}},
		{name: "pools by name and label", key: metallbGroup + "/bgpadvertisements", obj: `{"metadata":{"namespace":"m"},"spec":{"ipAddressPools":["a"],"ipAddressPoolSelectors":[{"matchLabels":{"x":"1"}},{"matchLabels":{"x":"2"}}]}}`,
			cells: map[string]string{"advertisedPools": "a, pools matching x=1 or x=2", "bgpPeers": "All peers"}, shows: []string{"-> IPAddressPool.metallb.io m/a", "and pools matching x=1 or x=2"}},
		{name: "a password", key: metallbGroup + "/bgppeers", obj: `{"spec":{"password":"s3cret","dynamicASN":"external","interface":"eth0"}}`,
			cells: map[string]string{"peerAddress": "Interface eth0", "peerASN": "Detected (external)", "myASN": "-"}, shows: []string{"Set inline (not shown)"}, hides: []string{"s3cret"}},
		{name: "rejected", key: metallbGroup + "/configurationstates", status: "Invalid", tone: ToneDegraded,
			obj:   `{"metadata":{"labels":{"metallb.io/component-type":"speaker","metallb.io/node-name":"n1"}},"status":{"result":"Invalid","errorSummary":"one\n\n two "}}`,
			cells: map[string]string{"configComponent": "Speaker on n1", "configErrors": "one; two"}, shows: []string{"[one two]", "-> Node. /n1"}},
	})
}
