package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

const metallbGroup = "metallb.io"

var metallbKinds = map[string]kindView{
	metallbGroup + "/ipaddresspools":      {status: metallbPoolStatus, cells: metallbPoolCells, sections: metallbPoolSections},
	metallbGroup + "/l2advertisements":    {status: metallbNoStatus, cells: metallbAdvertisementCells, sections: metallbL2Sections},
	metallbGroup + "/bgpadvertisements":   {status: metallbNoStatus, cells: metallbAdvertisementCells, sections: metallbBGPSections},
	metallbGroup + "/bgppeers":            {status: metallbNoStatus, cells: metallbPeerCells, sections: metallbPeerSections},
	metallbGroup + "/configurationstates": {status: metallbConfigStatus, cells: metallbConfigCells, sections: metallbConfigSections},
}

const metallbNoSession = "Configuration only. It does not show which node announces a Service, whether a BGP session is established, or whether the address is reachable."

// metallbNoStatus: MetalLB reports nothing on what is configuration alone.
func metallbNoStatus(map[string]any) (string, Tone) { return "", ToneNeutral }

func metallbTexts(obj map[string]any, path ...string) []string {
	raw, _ := dig(obj, path...).([]any)
	var out []string
	for _, v := range raw {
		if s, _ := v.(string); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// --- IPAddressPool ---

// metallbCounters are floats: the sizes of IPv6 pools go past what an integer
// holds exactly.
type metallbCounters struct {
	assigned4, available4, assigned6, available6 float64
}

func (c metallbCounters) total4() float64 { return c.assigned4 + c.available4 }
func (c metallbCounters) total6() float64 { return c.assigned6 + c.available6 }

func metallbPool(obj map[string]any) (c metallbCounters, ok bool) {
	for key, at := range map[string]*float64{"assignedIPv4": &c.assigned4, "availableIPv4": &c.available4, "assignedIPv6": &c.assigned6, "availableIPv6": &c.available6} {
		switch n := dig(obj, "status", key).(type) {
		case float64:
			*at = max(0, n)
		case int64:
			*at = max(0, float64(n))
		default:
			return metallbCounters{}, false
		}
	}
	return c, true
}

func metallbCount(n float64) string {
	const exact = 1<<53 - 1
	if n > exact {
		return "Unlimited"
	}
	digits := fmt.Sprintf("%.0f", n)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func metallbPoolStatus(obj map[string]any) (string, Tone) {
	if str(obj, "metadata", "deletionTimestamp") != "" {
		return "Terminating", ToneNeutral
	}
	c, ok := metallbPool(obj)
	if !ok {
		return "Not reported", ToneNeutral
	}
	has4, has6 := c.total4() > 0, c.total6() > 0
	out4, out6 := has4 && c.available4 == 0, has6 && c.available6 == 0
	switch {
	case !has4 && !has6:
		return "No addresses", ToneDegraded
	case (out4 || !has4) && (out6 || !has6):
		return "Exhausted", ToneDegraded
	case out4:
		return "IPv4 exhausted", ToneDegraded
	case out6:
		return "IPv6 exhausted", ToneDegraded
	}
	return "Available", ToneHealthy
}

func metallbPoolCells(obj map[string]any, r *Row, _ time.Time) {
	addrs := strings.Join(metallbTexts(obj, "spec", "addresses"), ", ")
	c, _ := metallbPool(obj)
	var usage []string
	if c.total4() > 0 {
		usage = append(usage, "IPv4 "+metallbCount(c.assigned4)+" / "+metallbCount(c.total4()))
	}
	if c.total6() > 0 {
		usage = append(usage, "IPv6 "+metallbCount(c.assigned6)+" / "+metallbCount(c.total6()))
	}
	share := -1.0
	if total := c.total4() + c.total6(); total > 0 {
		share = (c.assigned4 + c.assigned6) / total
	}
	r.cells[colStatus] = badgeCell(metallbPoolStatus(obj))
	r.cells["poolAddresses"] = plainCell(addrs).tipped(addrs)
	r.cells["poolAssigned"] = plainCell(strings.Join(usage, " · ")).sortNum(share)
	r.cells["poolAutoAssign"] = plainCell(cond(dig(obj, "spec", "autoAssign") != false, "Yes", "No"))
	r.cells["poolAvoidBuggyIPs"] = plainCell(netYesNo(dig(obj, "spec", "avoidBuggyIPs")))
}

func metallbPoolSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	status, tone := metallbPoolStatus(obj)
	switch status {
	case "No addresses":
		out = append(out, alertSection(ToneDegraded, "MetalLB reports no addresses in this pool", "The controller is not allocating from it. It reports zero addresses for a pool it has not loaded, for example when it rejected the configuration; check the MetalLB ConfigurationStates."))
	case "Exhausted", "IPv4 exhausted", "IPv6 exhausted":
		family := cond(status == "Exhausted", "", status[:4])
		out = append(out, alertSection(ToneDegraded, netJoin(" ", "Every", family, "address in this pool is assigned"), "A new LoadBalancer Service that can only use this pool stays pending until an address is released. Services can share an address, so this does not count Services."))
	case "Not reported":
		out = append(out, alertSection(ToneNeutral, "No address counters reported", "MetalLB 0.15 and later report assigned and available addresses here, once the controller has reconciled the pool. Older versions do not."))
	}
	c, _ := metallbPool(obj)
	assigned := func(label string, used, free float64) Field {
		if used+free == 0 {
			return Field{Label: label}
		}
		return kv(label, fmt.Sprintf("%s of %s (%s available)", metallbCount(used), metallbCount(used+free), metallbCount(free)))
	}
	pool := factSection("IP Address Pool", toned("Status", status, tone),
		kv("Addresses", firstNonEmpty(strings.Join(metallbTexts(obj, "spec", "addresses"), ", "), "Not specified")),
		kv("Auto assign", cond(dig(obj, "spec", "autoAssign") != false, "Yes", "No, only to Services that request this pool")),
		kv("Avoid buggy IPs", cond(dig(obj, "spec", "avoidBuggyIPs") == true, "Yes, skips .0 and .255 addresses", "No")),
		assigned("IPv4 assigned", c.assigned4, c.available4), assigned("IPv6 assigned", c.assigned6, c.available6))
	pool.Note = "Counts are addresses the controller assigned, not Services: Services can share an address. A Service records the pool it got its address from in the metallb.io/ip-allocated-from-pool annotation."
	out = append(out, pool)
	if a := netMap(obj, "spec", "serviceAllocation"); a != nil {
		priority := "Not set (lowest)"
		if p := val(a, "priority"); p != "" {
			priority = p + " (lower is preferred)"
		}
		s := factSection("Service Allocation", kv("Priority", priority), kv("Namespaces", strings.Join(metallbTexts(a, "namespaces"), ", ")),
			kv("Namespace selectors", metallbSelectors(list(a, "namespaceSelectors"), "", "Any")),
			kv("Service selectors", metallbSelectors(list(a, "serviceSelectors"), "", "Any")))
		s.Note = "Services that match are given addresses from this pool before pools with a lower priority or no allocation rules."
		out = append(out, s)
	}
	return out
}

// --- Advertisements ---

// metallbSelectors are alternatives: an object any of them matches is
// selected. none is for no selectors, every for one that names nothing.
func metallbSelectors(selectors []map[string]any, none, every string) string {
	if len(selectors) == 0 {
		return none
	}
	var out []string
	for _, s := range selectors {
		out = append(out, firstNonEmpty(selectorText(s), every))
	}
	return strings.Join(out, " or ")
}

func metallbAdvertisementCells(obj map[string]any, r *Row, _ time.Time) {
	pools := metallbTexts(obj, "spec", "ipAddressPools")
	if s := metallbSelectors(list(obj, "spec", "ipAddressPoolSelectors"), "", "everything"); s != "" {
		pools = append(pools, "pools matching "+s)
	}
	text := func(s string) listCell { return plainCell(s).tipped(s) }
	r.cells["advertisedPools"] = text(firstNonEmpty(strings.Join(pools, ", "), "All pools"))
	r.cells["advertisedNodes"] = text(metallbSelectors(list(obj, "spec", "nodeSelectors"), "All nodes", "everything"))
	r.cells["l2Interfaces"] = text(firstNonEmpty(strings.Join(metallbTexts(obj, "spec", "interfaces"), ", "), "All"))
	r.cells["bgpPeers"] = text(firstNonEmpty(strings.Join(metallbTexts(obj, "spec", "peers"), ", "), "All peers"))
	r.cells["bgpCommunities"] = text(strings.Join(metallbTexts(obj, "spec", "communities"), ", "))
}

func metallbPools(obj map[string]any) []Field {
	const label = "IP address pools"
	var out []Field
	for _, name := range metallbTexts(obj, "spec", "ipAddressPools") {
		out = append(out, refFact(label, "IPAddressPool", metallbGroup, netNS(obj), name))
	}
	if s := metallbSelectors(list(obj, "spec", "ipAddressPoolSelectors"), "", "Every pool"); s != "" {
		out = append(out, kv(label, cond(len(out) > 0, "and pools matching ", "Pools matching ")+s))
	}
	if len(out) == 0 {
		return []Field{kv(label, "All pools")}
	}
	return out
}

func metallbNodes(obj map[string]any) Field {
	return kv("Nodes", metallbSelectors(list(obj, "spec", "nodeSelectors"), "All nodes", "Everything"))
}

func metallbL2Sections(obj map[string]any, _ time.Time) []Section {
	fields := append(metallbPools(obj), metallbNodes(obj),
		kv("Interfaces", firstNonEmpty(strings.Join(metallbTexts(obj, "spec", "interfaces"), ", "), "All")),
		kv("Services", metallbSelectors(list(obj, "spec", "serviceSelectors"), "", "Everything")))
	for _, p := range list(obj, "spec", "preferredNodeSelectors") {
		fields = append(fields, kv("Preferred nodes", "weight "+firstNonEmpty(val(p, "weight"), "?")+"  "+firstNonEmpty(selectorText(netMap(p, "preference")), "Everything")))
	}
	s := factSection("L2 Advertisement", fields...)
	s.Note = "One node at a time answers ARP or NDP for each Service address. " + metallbNoSession
	return []Section{s}
}

// metallbPositive is a number the API reads as unset when it is zero.
func metallbPositive(obj map[string]any, path ...string) string {
	if n, _ := num(obj, path...); n > 0 {
		return fmt.Sprint(n)
	}
	return ""
}

func metallbBGPSections(obj map[string]any, _ time.Time) []Section {
	spec := netMap(obj, "spec")
	fields := metallbPools(obj)
	peers := metallbTexts(spec, "peers")
	for _, name := range peers {
		fields = append(fields, refFact("Peers", "BGPPeer", metallbGroup, netNS(obj), name))
	}
	if len(peers) == 0 {
		fields = append(fields, kv("Peers", "All peers"))
	}
	prepend := metallbPositive(spec, "asPathPrepend")
	length := func(key, family, none string) string {
		n := val(spec, key)
		return cond(n == "", none, "/"+n+" ("+family+")")
	}
	s := factSection("BGP Advertisement", append(fields, metallbNodes(obj),
		kv("Communities", strings.Join(metallbTexts(spec, "communities"), ", ")),
		kv("Local preference", metallbPositive(spec, "localPref")), kv("AS path prepend", cond(prepend != "", prepend+" times", "")),
		kv("Aggregation length", length("aggregationLength", "IPv4", "/32 (IPv4, default)")),
		kv("Aggregation length v6", length("aggregationLengthV6", "IPv6", "/128 (IPv6, default)")),
		kv("Services", metallbSelectors(list(spec, "serviceSelectors"), "", "Everything")))...)
	s.Note = metallbNoSession
	return []Section{s}
}

// --- BGPPeer ---

func metallbPeerCells(obj map[string]any, r *Row, _ time.Time) {
	spec := netMap(obj, "spec")
	iface, dynamic := str(spec, "interface"), str(spec, "dynamicASN")
	asn := func(key, other string) listCell {
		n, _ := num(spec, key)
		return plainCell(firstNonEmpty(metallbPositive(spec, key), other)).sortNum(cond(n > 0, float64(n), -1))
	}
	r.cells["peerAddress"] = plainCell(firstNonEmpty(str(spec, "peerAddress"), cond(iface != "", "Interface "+iface, "")))
	r.cells["peerASN"] = asn("peerASN", cond(dynamic != "", "Detected ("+dynamic+")", ""))
	r.cells["myASN"] = asn("myASN", "")
	r.cells["bfdProfile"] = plainCell(str(spec, "bfdProfile"))
	r.cells["ebgpMultiHop"] = plainCell(netYesNo(spec["ebgpMultiHop"]))
}

func metallbPeerSections(obj map[string]any, _ time.Time) []Section {
	spec := netMap(obj, "spec")
	iface, dynamic := str(spec, "interface"), str(spec, "dynamicASN")
	peer := factSection("BGP Peer",
		kv("Peer address", firstNonEmpty(str(spec, "peerAddress"), cond(iface == "", "Not specified", ""))),
		kv("Interface", cond(iface != "", iface+" (unnumbered)", "")),
		kv("Peer port", firstNonEmpty(metallbPositive(spec, "peerPort"), "179 (default)")),
		kv("Peer ASN", firstNonEmpty(metallbPositive(spec, "peerASN"), cond(dynamic != "", "Detected from the session ("+dynamic+")", "Not specified"))),
		kv("My ASN", firstNonEmpty(val(spec, "myASN"), "Not specified")), kv("Local ASN", metallbPositive(spec, "localASN")),
		kv("Source address", str(spec, "sourceAddress")), kv("Router ID", str(spec, "routerID")), kv("VRF", str(spec, "vrf")),
		kv("BFD profile", str(spec, "bfdProfile")), kv("eBGP multi-hop", netYesNo(spec["ebgpMultiHop"])),
		kv("Graceful restart", cond(spec["enableGracefulRestart"] == true, "Enabled", "")),
		kv("Hold time", str(spec, "holdTime")), kv("Keepalive time", str(spec, "keepaliveTime")), kv("Connect time", str(spec, "connectTime")),
		metallbNodes(obj))
	peer.Note = "Configuration only. MetalLB does not report on this object whether the session is established."
	password := cond(str(spec, "password") != "", "Set inline (not shown)", "")
	if secret := str(spec, "passwordSecret", "name"); secret != "" {
		password = "From Secret " + secret
	}
	return []Section{peer, factSection("Authentication", kv("Password", password))}
}

// --- ConfigurationState ---

func metallbConfigStatus(obj map[string]any) (string, Tone) {
	if str(obj, "metadata", "deletionTimestamp") != "" {
		return "Terminating", ToneNeutral
	}
	switch result := str(obj, "status", "result"); result {
	case "Valid":
		return result, ToneHealthy
	case "Invalid":
		return result, ToneDegraded
	case "Unknown":
		return result, ToneNeutral
	}
	return "Not reported", ToneNeutral
}

func metallbErrors(obj map[string]any) []string {
	var out []string
	for line := range strings.Lines(str(obj, "status", "errorSummary")) {
		out = append(out, strings.TrimSpace(line))
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

func metallbComponent(obj map[string]any) (component, node string) {
	labels := strMap(obj, "metadata", "labels")
	name := map[string]string{"controller": "Controller", "speaker": "Speaker"}[labels["metallb.io/component-type"]]
	return name, labels["metallb.io/node-name"]
}

func metallbConfigCells(obj map[string]any, r *Row, _ time.Time) {
	component, node := metallbComponent(obj)
	if component == "Speaker" && node != "" {
		component += " on " + node
	}
	errs := strings.Join(metallbErrors(obj), "; ")
	r.cells[colStatus] = badgeCell(metallbConfigStatus(obj))
	r.cells["configComponent"] = plainCell(component)
	r.cells["configErrors"] = plainCell(errs).tipped(errs)
}

func metallbConfigSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	status, tone := metallbConfigStatus(obj)
	errs := metallbErrors(obj)
	if status == "Invalid" {
		a := issueAlert(ToneDegraded, "MetalLB rejected its configuration", "This component keeps running the last configuration it accepted, if any, until the errors are fixed.")
		a.Alert.Items = errs
		out = append(out, a)
	}
	component, node := metallbComponent(obj)
	s := factSection("Configuration State", toned("Result", status, tone), kv("Component", firstNonEmpty(component, "Not labelled")),
		refFact("Node", "Node", "", "", node), kv("Errors", strings.Join(errs, "\n")))
	s.Note = "Invalid means a reconciler could not parse the configuration. Other failures leave the result Valid, so Valid does not prove addresses are announced."
	return append(out, s)
}
