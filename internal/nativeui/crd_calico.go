package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

var calicoKinds = mergeKinds(calicoGroup("projectcalico.org"), calicoGroup("crd.projectcalico.org"))

// calicoPolicy is what the five policy kinds differ in.
type calicoPolicy struct {
	kind, group string
	staged      bool
	kubernetes  bool
}

func calicoGroup(group string) map[string]kindView {
	out := map[string]kindView{
		group + "/hostendpoints": {cells: calicoHostCells, sections: calicoHostSections},
		group + "/ippools":       {cells: calicoPoolCells, sections: calicoPoolSections},
		group + "/tiers":         {cells: calicoTierCells, sections: calicoTierSections},
	}
	for plural, p := range map[string]calicoPolicy{
		"networkpolicies":                 {kind: "CalicoNetworkPolicy"},
		"globalnetworkpolicies":           {kind: "CalicoGlobalNetworkPolicy"},
		"stagednetworkpolicies":           {kind: "CalicoStagedNetworkPolicy", staged: true},
		"stagedglobalnetworkpolicies":     {kind: "CalicoStagedGlobalNetworkPolicy", staged: true},
		"stagedkubernetesnetworkpolicies": {kind: "CalicoStagedKubernetesNetworkPolicy", staged: true, kubernetes: true},
	} {
		p.group = group
		out[group+"/"+plural] = kindView{cells: p.cells, sections: p.sections}
	}
	return out
}

func calicoMono(s string) listCell { return plainCell(s).tipped(s).inMono() }

// --- Policies ---

// types are the directions a policy is about. Left unset, Calico takes them
// from the rules, and a policy without any is about ingress.
func (p calicoPolicy) types(spec map[string]any) []string {
	for _, key := range []string{"types", "policyTypes"} {
		if s := str(spec, key); s != "" {
			return []string{s}
		}
		if got := texts(spec, key); len(got) > 0 {
			return got
		}
		if spec[key] != nil {
			break
		}
	}
	if spec == nil {
		return nil
	}
	in, out := netLen(spec, "ingress") > 0, netLen(spec, "egress") > 0
	switch {
	case !out:
		return []string{"Ingress"}
	case !in && !p.kubernetes:
		return []string{"Egress"}
	}
	return []string{"Ingress", "Egress"}
}

func calicoAction(spec map[string]any) string { return strings.ToLower(str(spec, "stagedAction")) }

// selector is "-" for a staged deletion, which selects a policy by name and no
// workload at all.
func (p calicoPolicy) selector(spec map[string]any) string {
	if calicoAction(spec) == "delete" {
		return "-"
	}
	if p.kubernetes {
		return firstNonEmpty(selectorText(netMap(spec, "podSelector")), "all workloads")
	}
	return firstNonEmpty(str(spec, "selector"), "all workloads")
}

func (p calicoPolicy) cells(obj map[string]any, r *Row, _ time.Time) {
	spec := netMap(obj, "spec")
	r.cells["selector"] = calicoMono(p.selector(spec))
	r.cells["namespaceSelector"] = calicoMono(str(spec, "namespaceSelector"))
	r.cells["serviceAccountSelector"] = calicoMono(str(spec, "serviceAccountSelector"))
	r.cells["tier"] = plainCell(firstNonEmpty(str(spec, "tier"), "default"))
	calicoOrderCell(spec, r)
	r.cells["types"] = plainCell(strings.Join(p.types(spec), ", "))
	r.cells["stagedAction"] = plainCell("")
	if action := str(spec, "stagedAction"); action != "" {
		r.cells["stagedAction"] = badgeCell(action, ToneNeutral)
	}
	in, out := netLen(spec, "ingress"), netLen(spec, "egress")
	r.cells["rules"] = plainCell(fmt.Sprintf("%di / %de", in, out)).sortNum(float64(in + out))
}

// calicoOrderCell sorts an unset order last, which is where Calico puts it.
func calicoOrderCell(spec map[string]any, r *Row) {
	order, ok := spec["order"].(float64)
	if n, whole := num(spec, "order"); !ok && whole {
		order, ok = float64(n), true
	}
	r.cells["order"] = plainCell(val(spec, "order")).sortNum(cond(ok, order, 1e300))
}

func (p calicoPolicy) sections(obj map[string]any, now time.Time) []Section {
	spec := netMap(obj, "spec")
	action := calicoAction(spec)
	tier := firstNonEmpty(str(spec, "tier"), "default")
	var flow []Section
	switch {
	case p.staged && action == "delete":
		flow = []Section{alertSection(ToneDegraded, "Staged deletion", "Nothing is previewed as protected. Promoting this removes "+
			firstNonEmpty(str(obj, "metadata", "name"), "the policy")+" from the "+tier+" tier. Any workload protected only by that policy loses its coverage.")}
	case p.staged && action == "ignore":
		flow = []Section{alertSection(ToneDegraded, "Staged, ignored", "Nothing is previewed as protected. Calico skips a staged policy whose action is Ignore, so promoting the staged set changes nothing here.")}
	case p.staged:
		flow = []Section{alertSection(ToneDegraded, "Staged preview", "Evaluated but not enforced")}
	}
	skipped := action == "delete" || action == "ignore"
	if p.kubernetes && !skipped {
		return append(flow, coreNetworkPolicySections(obj, now)...)
	}
	selector := cond(action == "delete", "not applicable", p.selector(spec))
	optional := func(label, key, all string) Field {
		if _, ok := spec[key]; !ok {
			return Field{Label: label}
		}
		return Field{Label: label, Value: firstNonEmpty(str(spec, key), all), Mono: str(spec, key) != ""}
	}
	yes := func(label, key string) Field {
		if _, ok := spec[key]; !ok {
			return Field{Label: label}
		}
		return kv(label, netYesNo(spec[key]))
	}
	types := p.types(spec)
	facts := factSection("Policy", kv("Kind", p.kind), Field{Label: "Selector", Value: selector, Mono: true},
		optional("Namespace Selector", "namespaceSelector", "all namespaces"),
		optional("Service Account Selector", "serviceAccountSelector", "all service accounts"),
		refFact("Tier", "Tier", p.group, "", tier), kv("Order", val(spec, "order")), kv("Types", strings.Join(types, ", ")),
		kv("Staged Action", cond(p.staged, str(spec, "stagedAction"), "")), yes("Pre-DNAT", "preDNAT"), yes("Apply On Forward", "applyOnForward"),
		yes("Do Not Track", "doNotTrack"), kv("Performance Hints", strings.Join(texts(spec, "performanceHints"), ", ")))
	out := append(flow, facts)
	for _, dir := range []string{"Ingress", "Egress"} {
		key := strings.ToLower(dir)
		rules, listed := spec[key].([]any)
		about := !skipped && slices.ContainsFunc(types, func(t string) bool { return strings.EqualFold(t, dir) })
		if !listed && !about {
			continue
		}
		var cards []Card
		for i, r := range list(spec, key) {
			cards = append(cards, calicoRule(i, r, key == "ingress"))
		}
		out = append(out, netCards(fmt.Sprintf("%s Rules (%d)", dir, len(rules)), cards, cond(listed, "No rules", "No explicit "+key+" rules")))
	}
	return out
}

func calicoRule(i int, rule map[string]any, ingress bool) Card {
	action := firstNonEmpty(str(rule, "action"), "Allow")
	card := Card{Title: fmt.Sprintf("Rule %d", i+1), Badge: action}
	switch strings.ToLower(action) {
	case "allow":
		card.Tone = ToneHealthy
	case "deny":
		card.Tone = ToneUnhealthy
	case "log":
		card.Tone = ToneDegraded
	}
	protocol := calicoText(rule["protocol"])
	ports := func(side string) string {
		var out []string
		for _, v := range calicoEach(dig(rule, side, "ports")) {
			out = append(out, calicoPort(v, protocol))
		}
		for _, v := range calicoEach(dig(rule, side, "notPorts")) {
			out = append(out, "not "+calicoPort(v, protocol))
		}
		return strings.Join(out, ", ")
	}
	from, to := ports("source"), ports("destination")
	if from == "" && to == "" {
		card.Fields = append(card.Fields, kv("Protocol", protocol))
	}
	card.Fields = append(card.Fields, kv("Not Protocol", calicoText(rule["notProtocol"])))
	source, destination := calicoPeers("Source", rule["source"]), calicoPeers("Destination", rule["destination"])
	if ingress {
		card.Fields = append(card.Fields, kv("Source", cond(len(source) == 0, "Any source", "")))
		card.Fields = append(append(card.Fields, source...), destination...)
	} else {
		card.Fields = append(card.Fields, kv("Destination", cond(len(destination) == 0, "Any destination", "")))
		card.Fields = append(append(card.Fields, destination...), source...)
	}
	card.Fields = append(card.Fields, kv("Source Ports", from), kv("Ports", to))
	if http := netMap(rule, "http"); http != nil {
		var match []Field
		for _, m := range [][2]string{{"Methods", "methods"}, {"Not Methods", "notMethods"}, {"Paths", "paths"}, {"Not Paths", "notPaths"}} {
			var vals []string
			for _, v := range calicoEach(http[m[1]]) {
				vals = append(vals, calicoPath(v))
			}
			match = append(match, kv("HTTP "+m[0], strings.Join(vals, ", ")))
		}
		if match = nonEmpty(match...); len(match) == 0 {
			match = []Field{kv("HTTP", "Any HTTP request")}
		}
		card.Fields = append(card.Fields, match...)
	}
	card.Fields = append(card.Fields, kv("ICMP", calicoICMP(rule["icmp"])), kv("Not ICMP", calicoICMP(rule["notICMP"])))
	card.Fields = nonEmpty(card.Fields...)
	return card
}

// calicoEach reads a value the API lets be one or many.
func calicoEach(v any) []any {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		return t
	case string:
		if t == "" {
			return nil
		}
	}
	return []any{v}
}

// calicoPath is an HTTP path match: {exact: x} or {prefix: x}.
func calicoPath(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return jsonText(v)
	}
	for _, how := range []string{"exact", "prefix"} {
		if s := str(m, how); s != "" {
			return how + ": " + s
		}
	}
	return ciliumJSON(v)
}

// calicoText writes a protocol or a port in any of the forms Calico stores:
// plain, a range, or a typed int-or-string.
func calicoText(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return jsonText(v)
	}
	end := ""
	if e := val(m, "endPort"); e != "" {
		end = "-" + e
	}
	for _, f := range []struct {
		key  string
		text func() string
	}{
		{"port", func() string { return val(m, "port") + end }},
		{"start", func() string { return val(m, "start") + "-" + val(m, "end") }},
		{"end", func() string { return "-" + val(m, "end") }},
		{"strVal", func() string { return val(m, "strVal") }},
		{"intVal", func() string { return val(m, "intVal") }},
	} {
		if _, ok := m[f.key]; ok {
			return f.text()
		}
	}
	return ciliumJSON(v)
}

func calicoPort(v any, protocol string) string {
	if m, ok := v.(map[string]any); ok && m["protocol"] != nil {
		protocol = calicoText(m["protocol"])
	}
	return strings.ToUpper(firstNonEmpty(protocol, "TCP")) + "/" + calicoText(v)
}

func calicoICMP(v any) string {
	var out []string
	for _, f := range calicoEach(v) {
		m, ok := f.(map[string]any)
		if !ok {
			out = append(out, jsonText(f))
			continue
		}
		var parts []string
		for _, key := range []string{"family", "type", "code"} {
			if s := val(m, key); s != "" {
				parts = append(parts, key+" "+s)
			}
		}
		out = append(out, cond(len(parts) > 0, strings.Join(parts, ", "), ciliumJSON(m)))
	}
	return strings.Join(out, "; ")
}

func calicoPeers(side string, v any) []Field {
	var out []Field
	for _, e := range calicoEach(v) {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		selector := func(key string) string {
			if sel, ok := m[key].(map[string]any); ok {
				return firstNonEmpty(selectorText(sel), "all workloads")
			}
			return str(m, key)
		}
		for _, f := range []struct{ label, value string }{
			{"Pod Selector", selector("podSelector")}, {"Selector", str(m, "selector")}, {"Not Selector", str(m, "notSelector")},
			{"Namespace Selector", selector("namespaceSelector")}, {"IP Block", calicoBlock(netMap(m, "ipBlock"))},
			{"Not Namespace Selector", str(m, "notNamespaceSelector")},
			{"Nets", strings.Join(texts(m, "nets"), ", ")}, {"Not Nets", strings.Join(texts(m, "notNets"), ", ")},
			{"Service Accounts", calicoAccounts(netMap(m, "serviceAccounts"))}, {"Not Service Accounts", calicoAccounts(netMap(m, "notServiceAccounts"))},
			{"Services", netJoin("/", str(m, "services", "namespace"), str(m, "services", "name"))},
		} {
			if f.value != "" {
				out = append(out, kv(side+" "+f.label, f.value))
			}
		}
	}
	return out
}

func calicoBlock(b map[string]any) string {
	if except := texts(b, "except"); len(except) > 0 {
		return str(b, "cidr") + " except " + strings.Join(except, ", ")
	}
	return str(b, "cidr")
}

func calicoAccounts(a map[string]any) string {
	if a == nil {
		return ""
	}
	names := texts(a, "names")
	if s := str(a, "selector"); s != "" {
		names = append([]string{"selector: " + s}, names...)
	}
	return firstNonEmpty(strings.Join(names, ", "), ciliumJSON(a))
}

// --- HostEndpoint, IPPool and Tier ---

func calicoHostCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["node"] = plainCell(str(obj, "spec", "node"))
	r.cells["interfaceName"] = calicoMono(str(obj, "spec", "interfaceName"))
	r.cells["expectedIPs"] = calicoMono(strings.Join(texts(obj, "spec", "expectedIPs"), ", "))
	r.cells["profiles"] = plainCell(strings.Join(texts(obj, "spec", "profiles"), ", "))
}

func calicoHostSections(obj map[string]any, _ time.Time) []Section {
	node := refFact("Node", "Node", "", "", str(obj, "spec", "node"))
	if node.Ref == nil {
		node = kv("Node", "Not specified")
	}
	var ports []string
	for _, p := range list(obj, "spec", "ports") {
		ports = append(ports, netJoin(": ", str(p, "name"), calicoText(p["protocol"])+"/"+val(p, "port")))
	}
	return []Section{factSection("Host Endpoint", node, Field{Label: "Interface Name", Value: str(obj, "spec", "interfaceName"), Mono: true},
		kv("Expected IPs", strings.Join(texts(obj, "spec", "expectedIPs"), ", ")), kv("Profiles", strings.Join(texts(obj, "spec", "profiles"), ", ")),
		kv("Named Ports", strings.Join(ports, ", ")))}
}

func calicoBlockSize(obj map[string]any) string {
	cidr := str(obj, "spec", "cidr")
	return firstNonEmpty(val(obj, "spec", "blockSize"), cond(cidr == "", "", cond(strings.Contains(cidr, ":"), "122", "26")))
}

func calicoEncapsulation(obj map[string]any) string {
	if mode := str(obj, "spec", "ipipMode"); mode != "" && mode != "Never" {
		return "IPIP " + mode
	}
	if mode := str(obj, "spec", "vxlanMode"); mode != "" && mode != "Never" {
		return "VXLAN " + mode
	}
	return "None"
}

func calicoUses(obj map[string]any) string {
	return firstNonEmpty(strings.Join(texts(obj, "spec", "allowedUses"), ", "), "Workload, Tunnel")
}

func calicoPoolCells(obj map[string]any, r *Row, _ time.Time) {
	size, _ := num(obj, "spec", "blockSize")
	r.cells["cidr"] = calicoMono(str(obj, "spec", "cidr"))
	r.cells["blockSize"] = plainCell(calicoBlockSize(obj)).sortNum(float64(size))
	r.cells["encapsulation"] = plainCell(calicoEncapsulation(obj))
	r.cells["natOutgoing"] = plainCell(netYesNo(dig(obj, "spec", "natOutgoing")))
	r.cells["disabled"] = cond(dig(obj, "spec", "disabled") == true, badgeCell("Disabled", ToneDegraded), plainCell("No"))
	r.cells["allowedUses"] = plainCell(calicoUses(obj))
	r.cells["nodeSelector"] = calicoMono(firstNonEmpty(str(obj, "spec", "nodeSelector"), "all()"))
}

func calicoPoolSections(obj map[string]any, _ time.Time) []Section {
	spec := netMap(obj, "spec")
	return []Section{factSection("IP Pool", kv("Allowed Uses", calicoUses(obj)), kv("Assignment Mode", firstNonEmpty(str(spec, "assignmentMode"), "Automatic")),
		kv("Block Size", calicoBlockSize(obj)), Field{Label: "CIDR", Value: str(spec, "cidr"), Mono: true},
		kv("IP-in-IP Mode", firstNonEmpty(str(spec, "ipipMode"), "Never")), kv("VXLAN Mode", firstNonEmpty(str(spec, "vxlanMode"), "Never")),
		kv("NAT Outgoing", netYesNo(spec["natOutgoing"])), kv("Disabled", netYesNo(spec["disabled"])),
		kv("BGP Export Disabled", netYesNo(spec["disableBGPExport"])), kv("Node Selector", firstNonEmpty(str(spec, "nodeSelector"), "all()")),
		kv("Namespace Selector", str(spec, "namespaceSelector")))}
}

func calicoTierCells(obj map[string]any, r *Row, _ time.Time) {
	calicoOrderCell(netMap(obj, "spec"), r)
	r.cells["defaultAction"] = plainCell(firstNonEmpty(str(obj, "spec", "defaultAction"), "Deny"))
}

func calicoTierSections(obj map[string]any, _ time.Time) []Section {
	return []Section{factSection("Tier", kv("Default Action", firstNonEmpty(str(obj, "spec", "defaultAction"), "Deny")),
		kv("Order", firstNonEmpty(val(obj, "spec", "order"), "Last (lowest precedence)")))}
}
