package nativeui

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/pkg/configrefs"
)

const istioNetworking = "networking.istio.io"

var istioKinds = map[string]kindView{
	istioNetworking + "/virtualservices":      {status: istioVSStatus, cells: istioVSCells, sections: istioVSSections, live: istioServicesLive},
	istioNetworking + "/destinationrules":     {status: istioDRStatus, cells: istioDRCells, sections: istioDRSections, live: istioServicesLive},
	istioNetworking + "/gateways":             {status: istioGatewayStatus, cells: istioGatewayCells, sections: istioGatewaySections},
	istioNetworking + "/serviceentries":       {status: istioSEStatus, cells: istioSECells, sections: istioSESections},
	"security.istio.io/peerauthentications":   {status: istioPeerStatus, cells: istioPeerCells, sections: istioPeerSections},
	"security.istio.io/authorizationpolicies": {status: istioAuthzStatus, cells: istioAuthzCells, sections: istioAuthzSections},
}

func istioHosts(obj map[string]any) listCell {
	hosts := texts(obj, "spec", "hosts")
	return plainCell(netMore(hosts, 3)).tipped(strings.Join(hosts, ", "))
}

// istioLabels is a selector as chips.
func istioLabels(title string, obj map[string]any, path ...string) Section {
	return Section{Title: title, Tags: pairs(strMap(obj, path...))}
}

// --- VirtualService ---

func istioVSStatus(obj map[string]any) (string, Tone) {
	http := list(obj, "spec", "http")
	has := func(key string) bool {
		return slices.ContainsFunc(http, func(r map[string]any) bool { return r[key] != nil })
	}
	switch {
	case len(http)+netLen(obj, "spec", "tcp")+netLen(obj, "spec", "tls") == 0:
		return "No Routes", ToneUnhealthy
	case netLen(obj, "spec", "hosts") == 0:
		return "No Hosts", ToneNeutral
	case has("fault"):
		return "Fault Injection", ToneDegraded
	case has("mirror"):
		return "Mirroring", ToneDegraded
	}
	return "Defined", ToneNeutral
}

func istioVSCells(obj map[string]any, r *Row, _ time.Time) {
	gateways := strings.Join(texts(obj, "spec", "gateways"), ", ")
	r.cells[colStatus] = badgeCell(istioVSStatus(obj))
	r.cells["hosts"] = istioHosts(obj)
	r.cells["gateways"] = plainCell(gateways).tipped(gateways)
	r.cells["routes"] = numCell(int64(netLen(obj, "spec", "http") + netLen(obj, "spec", "tcp") + netLen(obj, "spec", "tls")))
}

func istioVSSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	ns := netNS(obj)
	status, tone := istioVSStatus(obj)
	http, tcp, tls := list(obj, "spec", "http"), list(obj, "spec", "tcp"), list(obj, "spec", "tls")
	if status == "No Routes" {
		out = append(out, alertSection(ToneUnhealthy, "No Routes Configured", "This VirtualService has no HTTP, TCP, or TLS routes defined."))
	}
	if slices.ContainsFunc(http, func(r map[string]any) bool { return r["fault"] != nil }) {
		out = append(out, alertSection(ToneDegraded, "Fault Injection Active", "One or more routes have fault injection configured (delay or abort)."))
	}
	routing := Section{Title: "Routing", Fields: []Field{toned("Status", status, tone),
		kv("Hosts", firstNonEmpty(strings.Join(texts(obj, "spec", "hosts"), ", "), "-"))}}
	gateways := texts(obj, "spec", "gateways")
	for _, gw := range gateways {
		if gw == "mesh" {
			routing.Fields = append(routing.Fields, toned("Gateways", gw, ToneNeutral))
			continue
		}
		at, name, ok := strings.Cut(gw, "/")
		if !ok {
			at, name = ns, gw
		}
		routing.Fields = append(routing.Fields, refFact("Gateways", "Gateway", istioNetworking, at, name))
	}
	if len(gateways) == 0 {
		routing.Fields = append(routing.Fields, kv("Gateways", "-"))
	}

	var hc, tc, sc []Card
	for i, r := range http {
		hc = append(hc, istioHTTPRoute(r, i, ns))
	}
	for _, r := range tcp {
		card := Card{}
		if m, ok := r["match"]; ok && m != nil {
			if b, err := json.Marshal(m); err == nil {
				card.Fields = append(card.Fields, Field{Label: "Match", Value: string(b), Mono: true})
			}
		}
		card.Lines = istioPlainDestinations(r)
		tc = append(tc, card)
	}
	for _, r := range tls {
		card := Card{Lines: istioPlainDestinations(r)}
		var sni []string
		for _, m := range list(r, "match") {
			sni = append(sni, strings.Join(texts(m, "sniHosts"), ", "))
		}
		card.Fields = nonEmpty(kv("SNI", strings.Join(sni, "; ")))
		sc = append(sc, card)
	}
	return append(out, routing,
		Section{Title: fmt.Sprintf("HTTP Routes (%d)", len(http)), Cards: hc},
		Section{Title: fmt.Sprintf("TCP Routes (%d)", len(tcp)), Cards: tc},
		Section{Title: fmt.Sprintf("TLS Routes (%d)", len(tls)), Cards: sc})
}

func istioPlainDestinations(route map[string]any) []string {
	var out []string
	for _, d := range list(route, "route") {
		s := netJoin(":", str(d, "destination", "host"), val(d, "destination", "port", "number"))
		if w := val(d, "weight"); w != "" {
			s += " (" + w + "%)"
		}
		out = append(out, s)
	}
	return out
}

// istioMatch is a string match, {exact: x}, as its way of matching and its
// value.
func istioMatch(v any) (how, what string) {
	m, ok := v.(map[string]any)
	if !ok {
		return "", jsonText(v)
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		return k, jsonText(m[k])
	}
	return "", ""
}

func istioHTTPRoute(r map[string]any, i int, ns string) Card {
	card := Card{Title: firstNonEmpty(str(r, "name"), fmt.Sprintf("Route %d", i+1))}
	var subs []string
	if t := str(r, "timeout"); t != "" {
		subs = append(subs, "timeout: "+t)
	}
	if r["mirror"] != nil {
		subs = append(subs, "mirroring")
	}
	card.Sub = strings.Join(subs, " · ")
	if r["fault"] != nil {
		card.Badge, card.Tone = "fault injection", ToneDegraded
	}
	var fields []Field
	for _, m := range list(r, "match") {
		var parts []string
		if m["uri"] != nil {
			how, what := istioMatch(m["uri"])
			parts = append(parts, netJoin(" ", "URI", how)+": "+what)
		}
		if m["method"] != nil {
			_, what := istioMatch(m["method"])
			parts = append(parts, "Method: "+what)
		}
		headers := netMap(m, "headers")
		for _, k := range slices.Sorted(maps.Keys(headers)) {
			_, what := istioMatch(headers[k])
			parts = append(parts, "Header "+k+": "+what)
		}
		fields = append(fields, kv("Match", strings.Join(parts, " · ")))
	}
	dests := list(r, "route")
	for _, d := range dests {
		host := str(d, "destination", "host")
		f := kv("Destination", netJoin(":", host, val(d, "destination", "port", "number")))
		if name, at := configrefs.IstioHostService(host, ns, ""); name != "" {
			f.Ref = &Ref{Kind: "Service", Namespace: at, Name: name}
		}
		if s := str(d, "destination", "subset"); s != "" {
			f.Value += " · subset: " + s
		}
		if w := firstNonEmpty(val(d, "weight"), cond(len(dests) == 1, "100", "")); w != "" {
			f.Value += " (" + w + "%)"
		}
		fields = append(fields, f)
	}
	if re := netMap(r, "retries"); re != nil {
		s := val(re, "attempts") + " attempts"
		if t := str(re, "perTryTimeout"); t != "" {
			s += ", " + t + " per try"
		}
		if on := str(re, "retryOn"); on != "" {
			s += " on " + on
		}
		fields = append(fields, kv("Retries", s))
	}
	share := func(m map[string]any) string {
		p := val(m, "percentage", "value")
		return cond(p == "" || p == "0", "", " ("+p+"%)")
	}
	if d := netMap(r, "fault", "delay"); d != nil {
		fields = append(fields, toned("Delay", str(d, "fixedDelay")+share(d), ToneDegraded))
	}
	if ab := netMap(r, "fault", "abort"); ab != nil {
		fields = append(fields, toned("Abort", "HTTP "+val(ab, "httpStatus")+share(ab), ToneUnhealthy))
	}
	if m := netMap(r, "mirror"); m != nil {
		s := netJoin(":", str(m, "host"), val(m, "port", "number"))
		if p := val(r, "mirrorPercentage", "value"); p != "" {
			s += " (" + p + "%)"
		}
		fields = append(fields, kv("Mirror", s))
	}
	card.Fields = nonEmpty(fields...)
	return card
}

// istioServicesLive links the fully qualified hosts. Which of them are Services
// of this cluster depends on the mesh's domain, which comes with the object's
// relationships and not in the object.
func istioServicesLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	var domain string
	if raw := d.read.Relationships["istioServiceDomain"]; raw == nil || json.Unmarshal(raw, &domain) != nil || domain == "" {
		return
	}
	s := Section{Title: "Services"}
	for _, host := range istioQualifiedHosts(d.read.Resource) {
		if name, ns := configrefs.IstioHostService(host, netNS(d.read.Resource), domain); name != "" {
			f := refFact(host, "Service", "", ns, name)
			f.Value = ns + "/" + name
			s.Fields = append(s.Fields, f)
		}
	}
	a.overviewSection(c, d, s)
}

func istioQualifiedHosts(obj map[string]any) []string {
	hosts := []string{str(obj, "spec", "host")}
	for _, r := range list(obj, "spec", "http") {
		for _, d := range list(r, "route") {
			hosts = append(hosts, str(d, "destination", "host"))
		}
	}
	return netUnique(slices.DeleteFunc(hosts, func(h string) bool { return !strings.Contains(h, ".") }))
}

// --- DestinationRule ---

// istioDRStatus has one verdict to give: a rule without a host applies to
// nothing. Whether the host is reachable is not in the object.
func istioDRStatus(obj map[string]any) (string, Tone) {
	if str(obj, "spec", "host") == "" {
		return "No Host", ToneUnhealthy
	}
	return "Not assessed", ToneNeutral
}

func istioLoadBalancer(obj map[string]any) string {
	lb := netMap(obj, "spec", "trafficPolicy", "loadBalancer")
	return firstNonEmpty(str(lb, "simple"), cond(lb["consistentHash"] != nil, "ConsistentHash", ""))
}

func istioDRCells(obj map[string]any, r *Row, _ time.Time) {
	host, n := str(obj, "spec", "host"), netLen(obj, "spec", "subsets")
	r.cells[colStatus] = badgeCell(istioDRStatus(obj))
	r.cells["host"] = plainCell(host).tipped(host)
	r.cells["subsets"] = cond(n > 0, numCell(int64(n)), plainCell(""))
	r.cells["loadBalancer"] = plainCell(istioLoadBalancer(obj))
	r.cells["tlsMode"] = plainCell(str(obj, "spec", "trafficPolicy", "tls", "mode"))
}

func istioDRSections(obj map[string]any, _ time.Time) []Section {
	host := kv("Host", firstNonEmpty(str(obj, "spec", "host"), "-"))
	if name, ns := configrefs.IstioHostService(str(obj, "spec", "host"), netNS(obj), ""); name != "" {
		host.Ref = &Ref{Kind: "Service", Namespace: ns, Name: name}
	}
	out := []Section{{Title: "Destination", Fields: []Field{host, kv("Load Balancer", firstNonEmpty(istioLoadBalancer(obj), "-"))}}}

	tp := netMap(obj, "spec", "trafficPolicy")
	var cards []Card
	group := func(title, key string, fields ...Field) {
		if fields = nonEmpty(fields...); tp[key] != nil && len(fields) > 0 {
			cards = append(cards, Card{Title: title, Fields: fields})
		}
	}
	tcp, http := netMap(tp, "connectionPool", "tcp"), netMap(tp, "connectionPool", "http")
	group("Connection Pool", "connectionPool",
		kv("Max TCP Connections", val(tcp, "maxConnections")), kv("Connect Timeout", str(tcp, "connectTimeout")),
		kv("H2 Upgrade", str(http, "h2UpgradePolicy")), kv("Max Pending Requests", val(http, "http1MaxPendingRequests")),
		kv("Max Requests (H2)", val(http, "http2MaxRequests")), kv("Max Req/Connection", val(http, "maxRequestsPerConnection")),
		kv("Max Retries", val(http, "maxRetries")))
	hash := ""
	if h := netMap(tp, "loadBalancer", "consistentHash"); h != nil {
		switch {
		case str(h, "httpHeaderName") != "":
			hash = "Header: " + str(h, "httpHeaderName")
		case h["httpCookie"] != nil:
			hash = "Cookie: " + str(h, "httpCookie", "name")
		case h["useSourceIp"] == true:
			hash = "Source IP"
		default:
			hash = "Configured"
		}
	}
	group("Load Balancer", "loadBalancer", kv("Algorithm", str(tp, "loadBalancer", "simple")), kv("Consistent Hash", hash))
	od := netMap(tp, "outlierDetection")
	ejected := val(od, "maxEjectionPercent")
	group("Outlier Detection", "outlierDetection",
		kv("Consecutive Errors", val(od, "consecutiveErrors")), kv("Consecutive 5xx", val(od, "consecutive5xxErrors")),
		kv("Interval", str(od, "interval")), kv("Ejection Time", str(od, "baseEjectionTime")),
		kv("Max Ejection %", cond(ejected != "", ejected+"%", "")))
	group("TLS", "tls", kv("Mode", firstNonEmpty(str(tp, "tls", "mode"), "-")))
	out = append(out, Section{Title: "Traffic Policy", Cards: cards})

	var subsets []Card
	for _, s := range list(obj, "spec", "subsets") {
		card := Card{Title: str(s, "name"), Tags: pairs(strMap(s, "labels"))}
		if s["trafficPolicy"] != nil {
			card.Lines = []string{"Has traffic policy override"}
		}
		subsets = append(subsets, card)
	}
	return append(out, Section{Title: fmt.Sprintf("Subsets (%d)", len(subsets)), Cards: subsets})
}

// --- Gateway ---

// istioGatewayStatus says no more than the servers do: a Gateway fails when its
// selector matches no ingress gateway pod, which is not in the object.
func istioGatewayStatus(obj map[string]any) (string, Tone) {
	if netLen(obj, "spec", "servers") == 0 {
		return "No Servers", ToneUnhealthy
	}
	return "Defined", ToneNeutral
}

func istioGatewayCells(obj map[string]any, r *Row, _ time.Time) {
	sel := strings.Join(pairs(strMap(obj, "spec", "selector")), ", ")
	r.cells[colStatus] = badgeCell(istioGatewayStatus(obj))
	r.cells["servers"] = numCell(int64(netLen(obj, "spec", "servers")))
	r.cells["selector"] = plainCell(sel).tipped(sel)
}

func istioGatewaySections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	status, tone := istioGatewayStatus(obj)
	servers := list(obj, "spec", "servers")
	if len(servers) == 0 {
		out = append(out, alertSection(ToneUnhealthy, "No Servers Configured", "This Istio Gateway has no server definitions."))
	}
	var cards []Card
	for _, s := range servers {
		port := val(s, "port", "number")
		card := Card{Title: firstNonEmpty(str(s, "port", "name"), "Port "+firstNonEmpty(port, "0")),
			Sub: firstNonEmpty(str(s, "port", "protocol"), "TCP") + ":" + firstNonEmpty(port, "0")}
		fields := []Field{kv("Hosts", strings.Join(texts(s, "hosts"), ", "))}
		if tls := netMap(s, "tls"); tls != nil {
			fields = append(fields, toned("TLS Mode", firstNonEmpty(str(tls, "mode"), "SIMPLE"), ToneNeutral), kv("Credential", str(tls, "credentialName")))
		}
		card.Fields = nonEmpty(fields...)
		cards = append(cards, card)
	}
	return append(out, Section{Title: "Gateway", Fields: []Field{toned("Status", status, tone),
		kv("Workload Selector", firstNonEmpty(strings.Join(pairs(strMap(obj, "spec", "selector")), ", "), "-"))}},
		Section{Title: fmt.Sprintf("Servers (%d)", len(cards)), Cards: cards})
}

// --- ServiceEntry ---

func istioExternal(obj map[string]any) bool {
	return firstNonEmpty(str(obj, "spec", "location"), "MESH_EXTERNAL") == "MESH_EXTERNAL"
}

func istioSEStatus(obj map[string]any) (string, Tone) {
	if netLen(obj, "spec", "hosts") == 0 {
		return "No Hosts", ToneUnhealthy
	}
	return cond(istioExternal(obj), "External", "Internal"), ToneNeutral
}

func istioPort(p map[string]any) string {
	return firstNonEmpty(val(p, "number"), "0") + "/" + firstNonEmpty(str(p, "protocol"), "TCP")
}

func istioSECells(obj map[string]any, r *Row, _ time.Time) {
	var ports []string
	for _, p := range list(obj, "spec", "ports") {
		ports = append(ports, istioPort(p))
	}
	r.cells["hosts"] = istioHosts(obj)
	r.cells["location"] = cond(istioExternal(obj), hueBadge("External", "violet"), hueBadge("Internal", "blue"))
	r.cells["ports"] = plainCell(strings.Join(ports, ", "))
}

func istioSESections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	status, tone := istioSEStatus(obj)
	if status == "No Hosts" {
		out = append(out, alertSection(ToneUnhealthy, "No Hosts Configured", "This ServiceEntry has no hosts defined."))
	}
	var ports []string
	for _, p := range list(obj, "spec", "ports") {
		ports = append(ports, netJoin("  ", istioPort(p), str(p, "name")))
	}
	var ends []Card
	for _, e := range list(obj, "spec", "endpoints") {
		card := Card{Title: str(e, "address"), Tags: pairs(strMap(e, "labels"))}
		var ps []string
		at := netMap(e, "ports")
		for _, k := range slices.Sorted(maps.Keys(at)) {
			ps = append(ps, k+": "+jsonText(at[k]))
		}
		card.Fields = nonEmpty(kv("Ports", strings.Join(ps, ", ")))
		ends = append(ends, card)
	}
	return append(out, Section{Title: "Service Entry", Fields: []Field{toned("Status", status, tone),
		kv("Hosts", firstNonEmpty(strings.Join(texts(obj, "spec", "hosts"), ", "), "-")),
		toned("Location", firstNonEmpty(str(obj, "spec", "location"), "MESH_EXTERNAL"), ToneNeutral),
		kv("Resolution", firstNonEmpty(str(obj, "spec", "resolution"), "NONE"))}},
		Section{Title: fmt.Sprintf("Ports (%d)", len(ports)), Lines: ports},
		Section{Title: fmt.Sprintf("Endpoints (%d)", len(ends)), Cards: ends})
}

// --- PeerAuthentication ---

func istioPeerMode(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "mtls", "mode"), "UNSET")
}

func istioModeTone(mode string) Tone {
	switch mode {
	case "STRICT":
		return ToneHealthy
	case "PERMISSIVE":
		return ToneDegraded
	case "DISABLE":
		return ToneUnhealthy
	}
	return ToneNeutral
}

func istioPeerStatus(obj map[string]any) (string, Tone) {
	mode := istioPeerMode(obj)
	text := map[string]string{"STRICT": "Strict mTLS", "PERMISSIVE": "Permissive", "DISABLE": "Disabled"}[mode]
	return firstNonEmpty(text, "Unset"), istioModeTone(mode)
}

func istioPeerCells(obj map[string]any, r *Row, _ time.Time) {
	mode := istioPeerMode(obj)
	sel := firstNonEmpty(strings.Join(pairs(strMap(obj, "spec", "selector", "matchLabels")), ", "), "Namespace-wide")
	r.cells["mode"] = badgeCell(mode, istioModeTone(mode))
	r.cells["selector"] = plainCell(sel).tipped(sel)
}

func istioScope(obj map[string]any) string {
	return cond(len(strMap(obj, "spec", "selector", "matchLabels")) > 0, "Workload-scoped", "Namespace-wide")
}

func istioPeerSections(obj map[string]any, _ time.Time) []Section {
	mode := istioPeerMode(obj)
	meaning := map[string]string{
		"STRICT":     "All connections must use mTLS. Plaintext connections will be rejected.",
		"PERMISSIVE": "Accepts both plaintext and mTLS connections. Useful during migration.",
		"DISABLE":    "mTLS is disabled. All connections will be plaintext.",
		"UNSET":      "Inherits mTLS mode from parent (mesh or namespace).",
	}[mode]
	ports := netMap(obj, "spec", "portLevelMtls")
	byPort := Section{Title: fmt.Sprintf("Port-Level mTLS (%d)", len(ports))}
	for _, p := range slices.Sorted(maps.Keys(ports)) {
		m := str(ports, p, "mode")
		byPort.Fields = append(byPort.Fields, toned("Port "+p, firstNonEmpty(m, "UNSET"), istioModeTone(m)))
	}
	return []Section{
		{Title: "Peer Authentication", Note: meaning, Fields: []Field{toned("mTLS Mode", mode, istioModeTone(mode)), kv("Scope", istioScope(obj))}},
		istioLabels("Workload Selector", obj, "spec", "selector", "matchLabels"), byPort,
	}
}

// --- AuthorizationPolicy ---

func istioAction(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "action"), "ALLOW")
}

// istioAuthzStatus is what the policy declares, not a verdict: a DENY doing its
// job is not unhealthy, and the decision is taken over every policy that
// selects the workload. Only an ALLOW that can match nothing is marked.
func istioAuthzStatus(obj map[string]any) (string, Tone) {
	action, n := istioAction(obj), netLen(obj, "spec", "rules")
	if action == "ALLOW" && n == 0 {
		return "No allow rules", ToneDegraded
	}
	label := map[string]string{"ALLOW": "Allow", "DENY": "Deny", "CUSTOM": "Custom", "AUDIT": "Audit"}[action]
	if label == "" {
		return action, ToneNeutral
	}
	return fmt.Sprintf("%s (%s)", label, plural(n, "rule", "rules")), ToneNeutral
}

func istioAuthzTargets(obj map[string]any) string {
	targets := list(obj, "spec", "targetRefs")
	if t := netMap(obj, "spec", "targetRef"); t != nil {
		targets = append(targets, t)
	}
	var out []string
	for _, t := range targets {
		name := firstNonEmpty(netJoin("/", str(t, "kind"), str(t, "name")), "target")
		if ns := str(t, "namespace"); ns != "" && ns != netNS(obj) {
			name = ns + "/" + name
		}
		out = append(out, name)
	}
	if len(out) > 0 {
		return strings.Join(out, ", ")
	}
	return firstNonEmpty(strings.Join(pairs(strMap(obj, "spec", "selector", "matchLabels")), ", "), "Namespace / mesh scope")
}

func istioAuthzCells(obj map[string]any, r *Row, _ time.Time) {
	n, scope := netLen(obj, "spec", "rules"), istioAuthzTargets(obj)
	r.cells[colStatus] = badgeCell(istioAuthzStatus(obj))
	r.cells["action"] = badgeCell(istioAction(obj), ToneNeutral)
	r.cells["rules"] = numCell(int64(n))
	if n == 0 && istioAction(obj) == "ALLOW" {
		r.cells["rules"] = badgeCell("0", ToneDegraded).sortNum(0).tipped("Rules are alternatives, so this ALLOW policy matches nothing and permits no traffic on its own. Other ALLOW policies selecting the same workload may still permit requests.")
	}
	r.cells["selector"] = plainCell(scope).tipped(scope)
}

func istioAuthzNotice(obj map[string]any) []Section {
	action := istioAction(obj)
	if netLen(obj, "spec", "rules") > 0 {
		everything := slices.ContainsFunc(list(obj, "spec", "rules"), func(r map[string]any) bool {
			for k := range r {
				if k != "from" && k != "to" && k != "when" {
					return false
				}
			}
			return netLen(r, "from")+netLen(r, "to")+netLen(r, "when") == 0
		})
		if action == "DENY" && everything {
			return []Section{alertSection(ToneNeutral, "Matches all requests", "A rule with no conditions matches every request, so this policy denies all traffic to the workloads it selects. DENY is evaluated before ALLOW, so no ALLOW policy can permit an exception.")}
		}
		return nil
	}
	switch action {
	case "ALLOW":
		return []Section{alertSection(ToneDegraded, "No allow rules", "Rules are alternatives, so an ALLOW policy with none of them matches nothing and contributes no permitted traffic. Other ALLOW policies selecting the same workload may still permit requests — a default-deny-plus-exceptions setup looks exactly like this.")}
	case "DENY":
		return []Section{alertSection(ToneNeutral, "No deny rules", "This DENY policy has no rules, so it matches no requests and denies no traffic. Other policies may still deny requests.")}
	}
	return nil
}

func istioAuthzSections(obj map[string]any, _ time.Time) []Section {
	rules := list(obj, "spec", "rules")
	var cards []Card
	for i, r := range rules {
		card := Card{Title: fmt.Sprintf("Rule %d", i+1)}
		each := func(label, key, inner string, names ...[2]string) {
			for _, x := range list(r, key) {
				var parts []string
				for _, n := range names {
					for _, v := range texts(x, inner, n[0]) {
						parts = append(parts, n[1]+": "+v)
					}
				}
				card.Fields = append(card.Fields, kv(label, strings.Join(parts, " · ")))
			}
		}
		each("From (Sources)", "from", "source", [2]string{"principals", "principal"}, [2]string{"namespaces", "namespace"},
			[2]string{"ipBlocks", "IP"}, [2]string{"requestPrincipals", "reqPrincipal"})
		each("To (Operations)", "to", "operation", [2]string{"hosts", "host"}, [2]string{"ports", "port"},
			[2]string{"methods", "method"}, [2]string{"paths", "path"})
		for _, w := range list(r, "when") {
			s := str(w, "key")
			if w["values"] != nil {
				s += " = [" + strings.Join(texts(w, "values"), ", ") + "]"
			}
			if w["notValues"] != nil {
				s += " != [" + strings.Join(texts(w, "notValues"), ", ") + "]"
			}
			card.Fields = append(card.Fields, kv("When (Conditions)", s))
		}
		card.Fields = nonEmpty(card.Fields...)
		cards = append(cards, card)
	}
	return append(istioAuthzNotice(obj), factSection("Authorization Policy",
		toned("Action", istioAction(obj), ToneNeutral), kv("Scope", istioScope(obj)), kv("Rules", fmt.Sprint(len(rules))),
		kv("Provider", str(obj, "spec", "provider", "name"))),
		istioLabels("Workload Selector", obj, "spec", "selector", "matchLabels"),
		Section{Title: fmt.Sprintf("Rules (%d)", len(cards)), Cards: cards})
}
