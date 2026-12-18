package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var coreNetworkKinds = map[string]kindView{
	"/services":                         {status: coreServiceStatus, sections: coreServiceSections, live: coreServiceLive},
	"discovery.k8s.io/endpointslices":   {status: coreSliceStatus, sections: coreSliceSections},
	"networking.k8s.io/ingresses":       {sections: coreIngressSections},
	"extensions/ingresses":              {sections: coreIngressSections},
	"networking.k8s.io/ingressclasses":  {sections: coreIngressClassSections},
	"networking.k8s.io/networkpolicies": {sections: coreNetworkPolicySections},
}

func coreServiceStatus(obj map[string]any) (string, Tone) {
	return firstNonEmpty(str(obj, "spec", "type"), "ClusterIP"), ToneNeutral
}

func coreServiceSections(obj map[string]any, _ time.Time) []Section {
	typ := firstNonEmpty(str(obj, "spec", "type"), "ClusterIP")
	ingress, selector := list(obj, "status", "loadBalancer", "ingress"), strMap(obj, "spec", "selector")
	var out []Section
	if typ == "LoadBalancer" && len(ingress) == 0 {
		out = append(out, alertSection(ToneDegraded, "Load Balancer Pending",
			"External IP/hostname has not been assigned yet. This may take a few minutes. Check Events below if provisioning is stuck."))
	}
	if len(selector) == 0 && typ != "ExternalName" {
		out = append(out, alertSection(ToneNeutral, "No Pod Selector",
			"This service has no selector — endpoints must be managed manually or by an external controller."))
	}
	fields := []Field{kv("Type", typ)}
	if typ == "ExternalName" {
		fields = append(fields, kv("External Name", str(obj, "spec", "externalName")))
	} else {
		fields = append(fields, kv("Cluster IP", firstNonEmpty(strings.Join(texts(obj, "spec", "clusterIPs"), ", "), str(obj, "spec", "clusterIP"))))
	}
	fields = append(fields, kv("External IPs", strings.Join(texts(obj, "spec", "externalIPs"), ", ")))
	for i, in := range ingress {
		fields = append(fields, kv(cond(len(ingress) > 1, fmt.Sprintf("Load Balancer %d", i+1), "Load Balancer"), firstNonEmpty(str(in, "ip"), str(in, "hostname"))))
	}
	fields = append(fields,
		kv("Session Affinity", str(obj, "spec", "sessionAffinity")),
		kv("External Traffic", str(obj, "spec", "externalTrafficPolicy")),
		kv("Internal Traffic", str(obj, "spec", "internalTrafficPolicy")),
		kv("IP Family Policy", str(obj, "spec", "ipFamilyPolicy")),
		kv("IP Families", strings.Join(texts(obj, "spec", "ipFamilies"), ", ")))
	out = append(out, factSection("Service", fields...))

	ports := Section{Title: "Ports"}
	for i, p := range list(obj, "spec", "ports") {
		line := val(p, "port")
		if target := val(p, "targetPort"); target != "" && target != line {
			line += " → " + target
		}
		if n := n64(p, "nodePort"); n != 0 {
			line += fmt.Sprintf(" (NodePort: %d)", n)
		}
		ports.Cards = append(ports.Cards, Card{
			Title: firstNonEmpty(str(p, "name"), fmt.Sprintf("port-%d", i+1)),
			Sub:   firstNonEmpty(str(p, "protocol"), "TCP") + " · " + line,
		})
	}
	return append(out, ports, Section{Title: "Selector", Tags: pairs(selector)})
}

type coreSliceList struct {
	Items     []map[string]any `json:"items"`
	Truncated bool             `json:"truncated"`
}

type coreServiceState struct {
	slices loaded[coreSliceList]
	clock  coreClock
}

func coreServiceLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	if str(d.read.Resource, "spec", "type") == "ExternalName" {
		return
	}
	v, _ := coreLive[coreServiceState](d)
	if v.clock.due(time.Now()) {
		path := "/services/" + url.PathEscape(d.namespace) + "/" + url.PathEscape(d.name) + "/endpointslices"
		load(a, &v.slices, func(ctx context.Context) (coreSliceList, error) {
			var out coreSliceList
			err := a.client.do(ctx, http.MethodGet, path, nil, &out)
			return out, err
		})
	}
	a.coreDraw(c, d, coreServiceSlices(v.slices)...)
}

func coreServiceSlices(l loaded[coreSliceList]) []Section {
	s := Section{Title: "EndpointSlices"}
	switch {
	case l.err != nil:
		return []Section{alertSection(ToneDegraded, "EndpointSlice inventory unavailable", l.err.Error())}
	case !l.ok:
		s.Note = "Loading EndpointSlices…"
	case len(l.data.Items) == 0:
		s.Note = "No EndpointSlices found for this Service."
	case l.data.Truncated:
		s.Note = fmt.Sprintf("Showing the first %d EndpointSlices.", len(l.data.Items))
	}
	for _, slice := range l.data.Items {
		ready, total, addrs := coreSliceCounts(slice)
		name := str(slice, "metadata", "name")
		s.Cards = append(s.Cards, Card{
			Title: name, Ref: &Ref{Kind: "EndpointSlice", Group: "discovery.k8s.io", Namespace: coreNS(slice), Name: name},
			Sub:   fmt.Sprintf("%s address type · %d addresses", firstNonEmpty(str(slice, "addressType"), "Unknown"), addrs),
			Badge: fmt.Sprintf("%d/%d ready", ready, total), Tone: coreReadyTone(ready, total),
		})
	}
	return []Section{s}
}

// coreSliceCounts takes an endpoint for ready unless the slice says it is not,
// as consumers of EndpointSlices must.
func coreSliceCounts(slice map[string]any) (ready, total, addrs int) {
	for _, e := range list(slice, "endpoints") {
		total++
		if dig(e, "conditions", "ready") != false {
			ready++
		}
		addrs += len(texts(e, "addresses"))
	}
	return ready, total, addrs
}

func coreReadyTone(ready, total int) Tone {
	switch {
	case total == 0:
		return ToneNeutral
	case ready == total:
		return ToneHealthy
	case ready > 0:
		return ToneDegraded
	}
	return ToneUnhealthy
}

func coreSliceStatus(obj map[string]any) (string, Tone) {
	ready, total, _ := coreSliceCounts(obj)
	return cond(total == 0, "No endpoints", fmt.Sprintf("%d/%d ready", ready, total)), coreReadyTone(ready, total)
}

func coreSliceSections(obj map[string]any, _ time.Time) []Section {
	ready, total, addrs := coreSliceCounts(obj)
	ns, ports := coreNS(obj), list(obj, "ports")
	out := []Section{factSection("EndpointSlice",
		kv("Address Type", str(obj, "addressType")),
		kv("Endpoints", fmt.Sprintf("%d/%d ready", ready, total)),
		kv("Addresses", fmt.Sprint(addrs)),
		kv("Ports", fmt.Sprint(len(ports))),
		refFact("Service", "Service", "", ns, strMap(obj, "metadata", "labels")["kubernetes.io/service-name"]),
	)}
	ps := Section{Title: "Ports"}
	for i, p := range ports {
		ps.Cards = append(ps.Cards, Card{
			Title: firstNonEmpty(str(p, "name"), fmt.Sprintf("port-%d", i+1)), Sub: str(p, "appProtocol"),
			Badge: firstNonEmpty(str(p, "protocol"), "TCP") + " " + firstNonEmpty(val(p, "port"), "-"),
		})
	}
	es := Section{Title: "Endpoints"}
	for _, e := range list(obj, "endpoints") {
		up := dig(e, "conditions", "ready") != false
		x := Card{Title: firstNonEmpty(strings.Join(texts(e, "addresses"), ", "), "-"), Badge: cond(up, "Ready", "Not Ready"), Tone: cond(up, ToneHealthy, ToneUnhealthy)}
		if dig(e, "conditions", "serving") == false {
			x.Marks = append(x.Marks, Mark{Text: "Not Serving", Tone: ToneDegraded})
		}
		if dig(e, "conditions", "terminating") == true {
			x.Marks = append(x.Marks, Mark{Text: "Terminating", Tone: ToneAlert})
		}
		target := coreNamed("Target", str(e, "targetRef", "kind"), coreGroup(str(e, "targetRef", "apiVersion")),
			firstNonEmpty(str(e, "targetRef", "namespace"), ns), str(e, "targetRef", "name"))
		if target.Ref != nil {
			target.Value = target.Ref.Kind + " " + target.Ref.Namespace + "/" + target.Ref.Name
		}
		x.Fields = nonEmpty(target, refFact("Node", "Node", "", "", str(e, "nodeName")), kv("Zone", str(e, "zone")))
		es.Cards = append(es.Cards, x)
	}
	return append(out, ps, es)
}

func coreIngressSections(obj map[string]any, _ time.Time) []Section {
	ns := coreNS(obj)
	class, legacy := str(obj, "spec", "ingressClassName"), strMap(obj, "metadata", "annotations")["kubernetes.io/ingress.class"]
	rules, tls, lb := list(obj, "spec", "rules"), list(obj, "spec", "tls"), list(obj, "status", "loadBalancer", "ingress")
	var out []Section
	if len(lb) == 0 {
		out = append(out, alertSection(ToneDegraded, "Address Not Assigned", cond(class == "" && legacy == "",
			"No ingress class specified — an ingress controller may not pick up this resource.",
			"Waiting for ingress controller to provision address. Check Events if this persists.")))
	}
	if len(rules) == 0 && dig(obj, "spec", "defaultBackend") == nil {
		out = append(out, alertSection(ToneNeutral, "No Routing Rules", "This ingress has no rules defined. Traffic will not be routed."))
	}
	classFact := kv("Class", legacy)
	if class != "" {
		classFact = refFact("Class", "IngressClass", "networking.k8s.io", "", class)
	}
	address := ""
	if len(lb) > 0 {
		address = firstNonEmpty(str(lb[0], "ip"), str(lb[0], "hostname"))
	}
	def, _ := dig(obj, "spec", "defaultBackend").(map[string]any)
	out = append(out, factSection("Ingress", classFact, kv("Address", address),
		coreBackend("Default Backend", ns, def),
		coreNamed("Default Backend", str(def, "resource", "kind"), str(def, "resource", "apiGroup"), ns, str(def, "resource", "name")),
		kv("TLS", cond(len(tls) > 0, fmt.Sprintf("%d certificate(s)", len(tls)), "None"))))

	rs := Section{Title: "Rules"}
	for _, r := range rules {
		host := str(r, "host")
		x := Card{Title: firstNonEmpty(host, "*")}
		if coreHostTLS(host, tls) {
			x.Badge, x.Tone = "TLS", ToneHealthy
		}
		for _, p := range list(r, "http", "paths") {
			backend, _ := p["backend"].(map[string]any)
			f := coreBackend(firstNonEmpty(str(p, "pathType"), "Prefix")+": "+firstNonEmpty(str(p, "path"), "/"), ns, backend)
			f.Value = firstNonEmpty(f.Value, "-")
			x.Fields = append(x.Fields, f)
		}
		rs.Cards = append(rs.Cards, x)
	}
	ts := Section{Title: "TLS"}
	for _, t := range tls {
		f := refFact("Secret", "Secret", "", ns, str(t, "secretName"))
		f.Value = firstNonEmpty(f.Value, "-")
		ts.Fields = append(ts.Fields, f, kv("Hosts", firstNonEmpty(strings.Join(texts(t, "hosts"), ", "), "*")))
	}
	return append(out, rs, ts)
}

// coreHostTLS is whether a certificate is named for a rule's host. A wildcard
// covers one label.
func coreHostTLS(host string, tls []map[string]any) bool {
	_, parent, _ := strings.Cut(host, ".")
	for _, t := range tls {
		hosts := texts(t, "hosts")
		if host != "" && (slices.Contains(hosts, host) || parent != "" && slices.Contains(hosts, "*."+parent)) {
			return true
		}
	}
	return false
}

func coreBackend(label, ns string, backend map[string]any) Field {
	f := refFact(label, "Service", "", ns, str(backend, "service", "name"))
	if f.Ref != nil {
		if port := firstNonEmpty(val(backend, "service", "port", "number"), str(backend, "service", "port", "name")); port != "" {
			f.Value += ":" + port
		}
	}
	return f
}

func coreIngressClassSections(obj map[string]any, _ time.Time) []Section {
	isDefault := strMap(obj, "metadata", "annotations")["ingressclass.kubernetes.io/is-default-class"] == "true"
	kind, group, name := str(obj, "spec", "parameters", "kind"), str(obj, "spec", "parameters", "apiGroup"), str(obj, "spec", "parameters", "name")
	ns := str(obj, "spec", "parameters", "namespace")
	return []Section{
		factSection("Ingress Class", kv("Controller", str(obj, "spec", "controller")),
			inkFact("Default", coreYesNo(isDefault), cond(isDefault, ToneHealthy, ToneNeutral))),
		factSection("Parameters Reference", kv("API Group", group), kv("Kind", kind), refFact("Name", kind, group, ns, name),
			kv("Namespace", ns), kv("Scope", str(obj, "spec", "parameters", "scope"))),
	}
}

func coreNetworkPolicySections(obj map[string]any, _ time.Time) []Section {
	spec, _ := obj["spec"].(map[string]any)
	ns := firstNonEmpty(coreNS(obj), "this namespace")
	types := texts(spec, "policyTypes")
	explicit := len(types) > 0
	if !explicit {
		types = []string{"Ingress"}
		if len(list(spec, "egress")) > 0 {
			types = append(types, "Egress")
		}
	}
	target := selectorText(coreMapAt(spec, "podSelector"))
	flow := Section{Title: "Policy Flow", Fields: []Field{kv("Applies to", firstNonEmpty(target, "All pods in "+ns))}}
	rules := []Section{}
	for _, dir := range []struct{ name, key, peers, word string }{{"Ingress", "ingress", "from", "inbound"}, {"Egress", "egress", "to", "outbound"}} {
		on := slices.Contains(types, dir.name)
		flow.Fields = append(flow.Fields, kv(dir.name, cond(on, "restricted", "not restricted")+cond(explicit, "", " by default — policyTypes not set")))
		if on {
			rules = append(rules, coreDirection(list(spec, dir.key), dir.peers, dir.word, ns))
		}
	}
	if len(rules) == 0 {
		flow.Note = "No policy types specified"
	}
	return append([]Section{flow}, rules...)
}

func coreMapAt(obj map[string]any, path ...string) map[string]any {
	m, _ := dig(obj, path...).(map[string]any)
	return m
}

func coreDirection(rules []map[string]any, peerKey, word, ns string) Section {
	if len(rules) == 0 {
		return Section{Title: "Allowed " + word, Note: "No " + word + " traffic allowed by this policy"}
	}
	s := Section{Title: "Allowed " + word + cond(len(rules) == 1, " · 1 rule", fmt.Sprintf(" · %d rules, any one matches", len(rules)))}
	all := false
	for i, r := range rules {
		peers, ports := list(r, peerKey), list(r, "ports")
		all = all || len(peers) == 0 && len(ports) == 0
		x := Card{Title: fmt.Sprintf("Rule %d", i+1)}
		for _, p := range ports {
			x.Tags = append(x.Tags, corePolicyPort(p))
		}
		if len(ports) == 0 {
			x.Tags = []string{"any port"}
		}
		for _, g := range corePeers(peers, peerKey, ns) {
			if len(g.items) == 0 {
				x.Lines = append(x.Lines, g.title)
				continue
			}
			x.Fields = append(x.Fields, kv(g.title, strings.Join(g.items, "\n")))
		}
		s.Cards = append(s.Cards, x)
	}
	if !all {
		s.Note = "Other " + word + " traffic is denied unless another policy allows it"
	}
	return s
}

func corePolicyPort(p map[string]any) string {
	port := firstNonEmpty(val(p, "port"), "*")
	if _, numeric := num(p, "port"); numeric && val(p, "endPort") != "" {
		port += "-" + val(p, "endPort")
	}
	return firstNonEmpty(str(p, "protocol"), "TCP") + "/" + port
}

type corePeerGroup struct {
	title string
	items []string
}

// corePeers gathers the peers of one rule by what they select. Which peers
// cover which others is the point: "any namespace" makes a named one moot.
func corePeers(peers []map[string]any, peerKey, ns string) []corePeerGroup {
	if len(peers) == 0 {
		return []corePeerGroup{{title: cond(peerKey == "from", "Any source", "Any destination")}}
	}
	var allPods, anyNamespace bool
	var pods, names, spaces, both, cidrs, excepts []string
	for _, peer := range peers {
		pod, ps := peer["podSelector"], coreMapAt(peer, "podSelector")
		space, nss := peer["namespaceSelector"], coreMapAt(peer, "namespaceSelector")
		podText, spaceText := selectorText(ps), selectorText(nss)
		switch {
		case peer["ipBlock"] != nil:
			cidr := firstNonEmpty(str(peer, "ipBlock", "cidr"), "?")
			if ex := texts(peer, "ipBlock", "except"); len(ex) > 0 {
				excepts = append(excepts, cidr+" except "+strings.Join(ex, ", "))
			} else {
				cidrs = append(cidrs, cidr)
			}
		case space != nil && podText == "":
			picked := coreSelectedNames(nss)
			switch {
			case spaceText == "":
				anyNamespace = true
			case len(picked) > 0:
				names = append(names, picked...)
			default:
				spaces = append(spaces, spaceText)
			}
		case space != nil:
			both = append(both, podText+" in "+firstNonEmpty(spaceText, "any namespace"))
		case pod != nil && podText == "":
			allPods = true
		default:
			pods = append(pods, firstNonEmpty(podText, "?"))
		}
	}
	var out []corePeerGroup
	if allPods {
		out = append(out, corePeerGroup{title: "Any pod in " + ns})
	} else if len(pods) > 0 {
		out = append(out, corePeerGroup{"Pods in " + ns + " matching any of", coreUnique(pods)})
	}
	if anyNamespace {
		out = append(out, corePeerGroup{title: "Any pod in any namespace"})
	} else {
		if names = coreUnique(names); len(names) == 1 {
			out = append(out, corePeerGroup{title: "Any pod in " + names[0]})
		} else if len(names) > 1 {
			out = append(out, corePeerGroup{fmt.Sprintf("Any pod in %d namespaces", len(names)), names})
		}
		if len(spaces) > 0 {
			out = append(out, corePeerGroup{"Any pod in namespaces matching any of", coreUnique(spaces)})
		}
	}
	if len(both) > 0 {
		out = append(out, corePeerGroup{"Pods in selected namespaces", both})
	}
	cidrs, excepts = coreUnique(cidrs), coreUnique(excepts)
	if n := len(cidrs) + len(excepts); n > 0 {
		out = append(out, corePeerGroup{plural(n, "IP range", "IP ranges"), append(coreCollapse(cidrs), excepts...)})
	}
	return out
}

func coreUnique(vals []string) []string {
	var out []string
	for _, v := range vals {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// coreSelectedNames are the namespaces a selector picks when it constrains
// nothing but the name label. Its requirements are ANDed, so they intersect.
func coreSelectedNames(sel map[string]any) []string {
	const nameKey = "kubernetes.io/metadata.name"
	var sets [][]string
	for k, v := range strMap(sel, "matchLabels") {
		if k != nameKey {
			return nil
		}
		sets = append(sets, []string{v})
	}
	for _, e := range list(sel, "matchExpressions") {
		if str(e, "key") != nameKey || str(e, "operator") != "In" {
			return nil
		}
		sets = append(sets, texts(e, "values"))
	}
	if len(sets) == 0 {
		return nil
	}
	var out []string
	for _, name := range sets[0] {
		if !slices.ContainsFunc(sets[1:], func(s []string) bool { return !slices.Contains(s, name) }) {
			out = append(out, name)
		}
	}
	return out
}

type coreCIDR struct {
	text   string
	octets [4]int
	prefix int
}

func (c coreCIDR) compare(o coreCIDR) int { return slices.Compare(c.octets[:], o.octets[:]) }

func coreParseCIDR(text string) (coreCIDR, bool) {
	out := coreCIDR{text: text}
	addr, prefix, ok := strings.Cut(text, "/")
	parts := strings.Split(addr, ".")
	n, err := strconv.ParseUint(prefix, 10, 8)
	if !ok || len(parts) != 4 || err != nil || n > 32 {
		return out, false
	}
	out.prefix = int(n)
	for i, p := range parts {
		o, err := strconv.ParseUint(p, 10, 8)
		if err != nil {
			return out, false
		}
		out.octets[i] = int(o)
	}
	return out, true
}

// coreStep is the one octet in which b follows a, -1 when they differ
// otherwise.
func coreStep(a, b coreCIDR) int {
	at := -1
	for k := range a.octets {
		if a.octets[k] == b.octets[k] {
			continue
		}
		if at != -1 || b.octets[k] != a.octets[k]+1 {
			return -1
		}
		at = k
	}
	return at
}

// coreCollapse sorts IPv4 ranges and writes three or more that step by one in
// a single octet as one entry. The rest follows as it came.
func coreCollapse(cidrs []string) []string {
	byPrefix := map[int][]coreCIDR{}
	var rest []string
	for _, text := range cidrs {
		if c, ok := coreParseCIDR(text); ok {
			byPrefix[c.prefix] = append(byPrefix[c.prefix], c)
		} else {
			rest = append(rest, text)
		}
	}
	var out []coreCIDR
	for _, run := range byPrefix {
		slices.SortFunc(run, coreCIDR.compare)
		for i := 0; i < len(run); {
			end, k := i, -1
			if i+1 < len(run) {
				k = coreStep(run[i], run[i+1])
			}
			for k != -1 && end+1 < len(run) && coreStep(run[end], run[end+1]) == k {
				end++
			}
			if end-i < 2 {
				out = append(out, run[i])
				i++
				continue
			}
			first := run[i]
			var parts []string
			for j, o := range first.octets {
				parts = append(parts, cond(j == k, fmt.Sprintf("%d–%d", o, run[end].octets[j]), fmt.Sprint(o)))
			}
			first.text = fmt.Sprintf("%s/%d × %d", strings.Join(parts, "."), first.prefix, end-i+1)
			out = append(out, first)
			i = end + 1
		}
	}
	slices.SortFunc(out, func(a, b coreCIDR) int { return cmp.Or(a.compare(b), cmp.Compare(a.prefix, b.prefix)) })
	var lines []string
	for _, c := range out {
		lines = append(lines, c.text)
	}
	return append(lines, rest...)
}
