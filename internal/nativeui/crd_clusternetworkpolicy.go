package nativeui

import (
	"fmt"
	"strings"
	"time"
)

var clusterPolicyKinds = map[string]kindView{
	"policy.networking.k8s.io/clusternetworkpolicies": {sections: clusterPolicySections},
}

func clusterPolicySelector(sel map[string]any) string {
	return firstNonEmpty(netSelector(sel), "All")
}

// clusterPolicyPods is a selector of Pods in the namespaces another one picks.
func clusterPolicyPods(pods map[string]any) string {
	var out []string
	if s := netMap(pods, "namespaceSelector"); s != nil {
		out = append(out, "namespaces: "+clusterPolicySelector(s))
	}
	if s := netMap(pods, "podSelector"); s != nil {
		out = append(out, "pods: "+clusterPolicySelector(s))
	}
	return strings.Join(out, "  ")
}

func clusterPolicySections(obj map[string]any, _ time.Time) []Section {
	subject := factSection("Subject", kv("Priority", val(obj, "spec", "priority")))
	if s := netMap(obj, "spec", "subject", "namespaces"); s != nil {
		subject.Fields = append(subject.Fields, kv("Namespace Selector", clusterPolicySelector(s)))
	}
	if s := netMap(obj, "spec", "subject", "pods"); s != nil {
		subject.Fields = append(subject.Fields, kv("Pod Selector", clusterPolicyPods(s)))
	}
	ingress, egress := list(obj, "spec", "ingress"), list(obj, "spec", "egress")
	return []Section{subject,
		{Title: fmt.Sprintf("Ingress Rules (%d)", len(ingress)), Cards: clusterPolicyRules(ingress, "from")},
		{Title: fmt.Sprintf("Egress Rules (%d)", len(egress)), Cards: clusterPolicyRules(egress, "to")}}
}

func clusterPolicyRules(rules []map[string]any, direction string) []Card {
	var out []Card
	for i, r := range rules {
		action := firstNonEmpty(str(r, "action"), "Allow")
		card := Card{Title: firstNonEmpty(str(r, "name"), fmt.Sprintf("Rule %d", i+1)), Badge: action,
			Tone: cond(action == "Deny", ToneUnhealthy, cond(action == "Pass", ToneDegraded, ToneHealthy))}
		var peers, ports []string
		for _, p := range list(r, direction) {
			peers = append(peers, clusterPolicyPeer(p))
		}
		for _, p := range list(r, "ports") {
			ports = append(ports, clusterPolicyPort(p))
		}
		ports = append(ports, clusterPolicyProtocols(list(r, "protocols"))...)
		card.Fields = nonEmpty(kv(cond(direction == "from", "From", "To"), strings.Join(peers, "\n")), kv("Ports", strings.Join(ports, ", ")))
		out = append(out, card)
	}
	return out
}

func clusterPolicyPeer(p map[string]any) string {
	if s := netMap(p, "namespaces"); s != nil {
		return "namespaces: " + clusterPolicySelector(s)
	}
	if s := netMap(p, "pods"); s != nil {
		return clusterPolicyPods(s)
	}
	for _, key := range []string{"networks", "nodes", "domainNames"} {
		if names := texts(p, key); len(names) > 0 {
			return key + ": " + strings.Join(names, ", ")
		}
		if s := netMap(p, key); s != nil {
			return key + ": " + clusterPolicySelector(s)
		}
	}
	return "-"
}

func clusterPolicyPort(p map[string]any) string {
	protocol := firstNonEmpty(str(p, "portNumber", "protocol"), str(p, "portRange", "protocol"), "TCP")
	if name := str(p, "namedPort"); name != "" {
		return name
	}
	text := protocol + "/" + firstNonEmpty(val(p, "portNumber", "port"), val(p, "portRange", "start"), "*")
	if netMap(p, "portRange") != nil {
		text += "-" + val(p, "portRange", "end")
	}
	return text
}

// clusterPolicyProtocols is how the API's second version writes ports: under
// the protocol they belong to.
func clusterPolicyProtocols(protocols []map[string]any) []string {
	var out []string
	for _, p := range protocols {
		if name := str(p, "destinationNamedPort"); name != "" {
			out = append(out, name)
		}
		for _, name := range []string{"tcp", "udp", "sctp"} {
			m := netMap(p, name)
			if m == nil {
				continue
			}
			to := netMap(m, "destinationPort")
			text := strings.ToUpper(name) + "/" + firstNonEmpty(val(to, "number"), val(to, "range", "start"), "*")
			if end := val(to, "range", "end"); end != "" {
				text += "-" + end
			}
			out = append(out, text)
		}
	}
	return out
}
