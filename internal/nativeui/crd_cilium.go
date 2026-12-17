package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

var ciliumKinds = map[string]kindView{
	"cilium.io/ciliumnetworkpolicies":            {sections: ciliumSections("All endpoints in namespace")},
	"cilium.io/ciliumclusterwidenetworkpolicies": {sections: ciliumSections("All endpoints")},
}

// ciliumSections reads the one rule of spec, and those of specs, which a
// policy may hold instead or as well.
func ciliumSections(all string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		specs := list(obj, "specs")
		if spec := netMap(obj, "spec"); spec != nil || len(specs) == 0 {
			specs = append([]map[string]any{spec}, specs...)
		}
		var out []Section
		for i, spec := range specs {
			suffix := cond(len(specs) > 1, fmt.Sprintf(" (rule %d)", i+1), "")
			out = append(out, ciliumRules(spec, all, suffix)...)
		}
		return out
	}
}

func ciliumRules(spec map[string]any, all, suffix string) []Section {
	var deny []string
	for _, dir := range [][2]string{{"ingress", "Ingress"}, {"egress", "Egress"}} {
		if v := dig(spec, "enableDefaultDeny", dir[0]); v != nil {
			deny = append(deny, dir[1]+": "+netYesNo(v))
		}
	}
	target := factSection("Target"+suffix, kv("Description", str(spec, "description")))
	nodes := netMap(spec, "nodeSelector")
	if nodes == nil || spec["endpointSelector"] != nil {
		target.Fields = append(target.Fields, kv("Endpoint Selector", firstNonEmpty(netSelector(netMap(spec, "endpointSelector")), all)))
	}
	if nodes != nil {
		target.Fields = append(target.Fields, kv("Node Selector", firstNonEmpty(netSelector(nodes), "All nodes")))
	}
	if len(deny) > 0 {
		target.Fields = append(target.Fields, kv("Default Deny", strings.Join(deny, "  ")))
	}
	out := []Section{target}
	for _, s := range [][2]string{{"ingress", "Ingress Allow"}, {"ingressDeny", "Ingress Deny"}, {"egress", "Egress Allow"}, {"egressDeny", "Egress Deny"}} {
		var cards []Card
		for i, rule := range list(spec, s[0]) {
			cards = append(cards, ciliumRule(fmt.Sprintf("Rule %d", i+1), rule))
		}
		out = append(out, Section{Title: s[1] + suffix, Cards: cards})
	}
	return out
}

func ciliumJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func ciliumEach(rule map[string]any, key string, text func(map[string]any) string) []string {
	var out []string
	for _, v := range list(rule, key) {
		out = append(out, text(v))
	}
	return out
}

func ciliumName(m map[string]any) string {
	return firstNonEmpty(str(m, "matchName"), str(m, "matchPattern"), ciliumJSON(m))
}

func ciliumService(m map[string]any) string {
	if k8s := netMap(m, "k8sService"); k8s != nil {
		return netJoin("/", str(k8s, "namespace"), str(k8s, "serviceName"))
	}
	if sel := netMap(m, "k8sServiceSelector"); sel != nil {
		if inner := netMap(sel, "selector"); inner != nil {
			sel = inner
		}
		return firstNonEmpty(netSelector(sel), "All")
	}
	return ciliumJSON(m)
}

func ciliumGroup(m map[string]any) string {
	aws := netMap(m, "aws")
	if aws == nil {
		return ciliumJSON(m)
	}
	parts := append([]string{str(aws, "region")}, append(texts(aws, "securityGroupsIds"), texts(aws, "securityGroupsNames")...)...)
	return "AWS: " + firstNonEmpty(netJoin(", ", parts...), ciliumJSON(aws))
}

func ciliumPorts(p map[string]any) []string {
	return ciliumEach(p, "ports", func(m map[string]any) string {
		port := firstNonEmpty(str(m, "protocol"), "TCP") + "/" + val(m, "port")
		if end := val(m, "endPort"); end != "" && end != "0" {
			port += "-" + end
		}
		return port
	})
}

func ciliumRule(title string, rule map[string]any) Card {
	card := Card{Title: title}
	endpoint := func(m map[string]any) string { return firstNonEmpty(netSelector(m), "all endpoints") }
	node := func(m map[string]any) string { return firstNonEmpty(netSelector(m), "All") }
	cidr := func(m map[string]any) string {
		text := firstNonEmpty(str(m, "cidr"), ciliumJSON(m))
		if except := texts(m, "except"); len(except) > 0 {
			text += " except " + strings.Join(except, ", ")
		}
		return text
	}
	add := func(label string, values []string) {
		if len(values) > 0 {
			card.Fields = append(card.Fields, kv(label, strings.Join(values, "\n")))
		}
	}
	for _, d := range [][2]string{{"from", "From "}, {"to", "To "}} {
		add(d[1]+"Endpoints", ciliumEach(rule, d[0]+"Endpoints", endpoint))
		add(d[1]+"Entities", texts(rule, d[0]+"Entities"))
		add(d[1]+"CIDR", append(texts(rule, d[0]+"CIDR"), ciliumEach(rule, d[0]+"CIDRSet", cidr)...))
		add(d[1]+"FQDNs", ciliumEach(rule, d[0]+"FQDNs", ciliumName))
		add(d[1]+"Services", ciliumEach(rule, d[0]+"Services", ciliumService))
		add(d[1]+"Nodes", ciliumEach(rule, d[0]+"Nodes", node))
		add(d[1]+"Groups", ciliumEach(rule, d[0]+"Groups", ciliumGroup))
	}
	var ports []string
	for _, p := range list(rule, "toPorts") {
		ports = append(ports, ciliumPorts(p)...)
	}
	add("Ports", ports)
	var icmp []string
	for _, m := range list(rule, "icmps") {
		icmp = append(icmp, ciliumEach(m, "fields", func(f map[string]any) string {
			return firstNonEmpty(str(f, "family"), "IPv4") + " type " + val(f, "type")
		})...)
	}
	add("ICMP", icmp)
	if len(card.Fields) == 0 && netLen(rule, "toPorts") == 0 && netLen(rule, "icmps") == 0 {
		card.Lines = []string{"Allow all"}
	}
	for _, p := range list(rule, "toPorts") {
		for _, l7 := range []struct {
			key, label string
			text       func(map[string]any) string
		}{{"http", "HTTP", ciliumHTTP}, {"dns", "DNS", ciliumName}, {"kafka", "Kafka", ciliumKafka}} {
			on := strings.Join(ciliumPorts(p), ", ")
			add(l7.label+cond(on != "", " ("+on+")", ""), ciliumEach(netMap(p, "rules"), l7.key, l7.text))
		}
	}
	if auth := netMap(rule, "authentication"); auth != nil {
		card.Badge = "Authentication: " + firstNonEmpty(str(auth, "mode"), "required")
	}
	return card
}

func ciliumHTTP(r map[string]any) string {
	headers := texts(r, "headers")
	for _, h := range list(r, "headers") {
		var kvs []string
		for _, p := range pairs(strMap(h)) {
			kvs = append(kvs, strings.Replace(p, "=", ": ", 1))
		}
		headers = append(headers, strings.Join(kvs, ", "))
	}
	return firstNonEmpty(netJoin(" ", str(r, "method"), str(r, "path"), strings.Join(headers, ", ")), "Any HTTP request")
}

func ciliumKafka(r map[string]any) string {
	topic, role := str(r, "topic"), str(r, "role")
	return firstNonEmpty(netJoin(" ", str(r, "apiKey"), cond(topic != "", "topic: "+topic, ""), cond(role != "", "role: "+role, "")), "Any")
}
