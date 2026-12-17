package nativeui

import (
	"context"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const gatewayGroup = "gateway.networking.k8s.io"

var gatewayKinds = map[string]kindView{
	gatewayGroup + "/gatewayclasses": {status: gatewayClassStatus, cells: gatewayClassCells, sections: gatewayClassSections},
	gatewayGroup + "/gateways":       {status: gatewayStatus, cells: gatewayCells, sections: gatewaySections},
	gatewayGroup + "/httproutes":     {status: gatewayRouteStatus, cells: gatewayRouteCells, sections: gatewayRouteSections("HTTPRoute"), live: gatewayRouteLive},
	gatewayGroup + "/grpcroutes":     {status: gatewayRouteStatus, cells: gatewayRouteCells, sections: gatewayRouteSections("GRPCRoute")},
	gatewayGroup + "/tlsroutes":      {status: gatewayRouteStatus, cells: gatewayRouteCells, sections: gatewayRouteSections("TLSRoute")},
	gatewayGroup + "/tcproutes":      {status: gatewayRouteStatus, cells: gatewayRouteCells, sections: gatewayRouteSections("TCPRoute")},
	gatewayGroup + "/udproutes":      {status: gatewayRouteStatus, cells: gatewayRouteCells, sections: gatewayRouteSections("UDPRoute")},
}

// Every implementation's policies share one status shape, so they are known by
// it rather than by name.
func init() {
	shapeViews = append(shapeViews, func(obj map[string]any) (kindView, bool) {
		if _, ok := gatewayPolicy(obj); !ok {
			return kindView{}, false
		}
		return kindView{status: gatewayPolicyStatus, cells: gatewayPolicyCells, sections: gatewayPolicySections}, true
	})
}

// --- GatewayClass ---

func gatewayClassStatus(obj map[string]any) (string, Tone) {
	c := conditionOf(obj, "Accepted")
	switch str(c, "status") {
	case "True":
		return "Accepted", ToneHealthy
	case "False":
		return firstNonEmpty(str(c, "reason"), "Not Accepted"), ToneUnhealthy
	}
	return "Pending", ToneDegraded
}

func gatewayClassCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(gatewayClassStatus(obj))
	r.cells["controller"] = plainCell(str(obj, "spec", "controllerName"))
	r.cells["description"] = plainCell(str(obj, "spec", "description")).tipped(str(obj, "spec", "description"))
}

func gatewayClassSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	accepted := conditionOf(obj, "Accepted")
	if str(accepted, "status") == "False" {
		out = append(out, issueAlert(ToneUnhealthy, "GatewayClass Not Accepted", reasonAnd(accepted, "The gateway class has not been accepted by the controller.")))
	}
	ref := netMap(obj, "spec", "parametersRef")
	params := factSection("Parameters Reference", kv("Group", str(ref, "group")), kv("Kind", str(ref, "kind")),
		kv("Name", str(ref, "name")), kv("Namespace", str(ref, "namespace")))
	return append(out, factSection("Gateway Class",
		kv("Controller", str(obj, "spec", "controllerName")), kv("Description", str(obj, "spec", "description")),
		netTrueFalse("Accepted", str(accepted, "status"))), params)
}

// --- Gateway ---

func gatewayStatus(obj map[string]any) (string, Tone) {
	accepted := condition(obj, "Accepted")
	switch {
	case condition(obj, "Programmed") == "True":
		return "Programmed", ToneHealthy
	case accepted == "True":
		return "Accepted", ToneDegraded
	case accepted == "False":
		return "Not Accepted", ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func gatewayAddresses(obj map[string]any) []map[string]any {
	if a := list(obj, "status", "addresses"); len(a) > 0 {
		return a
	}
	return list(obj, "spec", "addresses")
}

func gatewayCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(gatewayStatus(obj))
	r.cells["class"] = plainCell(str(obj, "spec", "gatewayClassName"))
	var listeners, addrs []string
	for _, l := range list(obj, "spec", "listeners") {
		listeners = append(listeners, str(l, "protocol")+":"+val(l, "port"))
	}
	attached := int64(0)
	for _, l := range list(obj, "status", "listeners") {
		attached += n64(l, "attachedRoutes")
	}
	for _, a := range gatewayAddresses(obj) {
		addrs = append(addrs, str(a, "value"))
	}
	ls, as := strings.Join(listeners, ", "), strings.Join(addrs, ", ")
	r.cells["listeners"] = plainCell(ls).tipped(ls)
	r.cells["routes"] = numCell(attached)
	r.cells["addresses"] = plainCell(as).tipped(as)
}

func gatewaySections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	accepted, programmed := conditionOf(obj, "Accepted"), conditionOf(obj, "Programmed")
	if str(accepted, "status") == "False" {
		out = append(out, alertSection(ToneUnhealthy, "Gateway Not Accepted", reasonAnd(accepted, "The gateway has not been accepted by the controller.")))
	}
	if str(programmed, "status") == "False" {
		out = append(out, alertSection(ToneDegraded, "Gateway Not Programmed", reasonAnd(programmed, "The gateway configuration has not been programmed into the data plane.")))
	}
	addrs := Section{Title: "Addresses"}
	for _, a := range gatewayAddresses(obj) {
		addrs.Fields = append(addrs.Fields, kv(firstNonEmpty(str(a, "type"), "Unknown"), str(a, "value")))
	}
	var cards []Card
	for _, l := range list(obj, "spec", "listeners") {
		cards = append(cards, gatewayListener(obj, l))
	}
	return append(out, factSection("Gateway",
		refFact("Gateway Class", "GatewayClass", gatewayGroup, "", str(obj, "spec", "gatewayClassName")),
		netTrueFalse("Accepted", str(accepted, "status")), netTrueFalse("Programmed", str(programmed, "status"))),
		addrs, netCards(fmt.Sprintf("Listeners (%d)", len(cards)), cards, "No listeners"))
}

func gatewayListener(obj, l map[string]any) Card {
	card := Card{Title: str(l, "name"), Sub: str(l, "protocol") + ":" + val(l, "port")}
	var status map[string]any
	for _, s := range list(obj, "status", "listeners") {
		if str(s, "name") == str(l, "name") {
			status = s
			break
		}
	}
	conds := list(status, "conditions")
	var fields []Field
	if str(netCond(conds, "Conflicted"), "status") == "True" {
		fields = append(fields, toned("Conflicts", "Conflicted", ToneUnhealthy))
	}
	if str(netCond(conds, "ResolvedRefs"), "status") == "False" {
		fields = append(fields, toned("References", "Unresolved Refs", ToneDegraded))
	}
	if c := netCond(conds, "Accepted"); c != nil {
		switch str(c, "status") {
		case "True":
			card.Badge, card.Tone = "Accepted", ToneHealthy
		case "False":
			card.Badge, card.Tone = "Not Accepted", ToneUnhealthy
		default:
			card.Badge = "Acceptance unknown"
		}
	}
	fields = append(fields, kv("Hostname", str(l, "hostname")))
	if tls := netMap(l, "tls"); tls != nil && (str(l, "protocol") == "HTTPS" || str(l, "protocol") == "TLS") {
		fields = append(fields, kv("TLS Mode", firstNonEmpty(str(tls, "mode"), "Terminate")))
		for _, ref := range list(tls, "certificateRefs") {
			fields = append(fields, refFact("Certs", "Secret", "", firstNonEmpty(str(ref, "namespace"), netNS(obj)), str(ref, "name")))
		}
	}
	if allowed := netMap(l, "allowedRoutes"); allowed != nil {
		fields = append(fields, kv("Allowed Routes", firstNonEmpty(str(allowed, "namespaces", "from"), "Same")))
	}
	if status != nil {
		fields = append(fields, kv("Attached Routes", fmt.Sprint(n64(status, "attachedRoutes"))))
	}
	card.Fields = nonEmpty(fields...)
	return card
}

// --- Routes ---

// gatewayParent is a parent reference with the defaults the API gives what it
// leaves out.
type gatewayParent struct {
	group, kind, namespace, name string
}

func gatewayParentOf(ref map[string]any, routeNS string) gatewayParent {
	p := gatewayParent{gatewayGroup, "Gateway", routeNS, str(ref, "name")}
	if v, ok := ref["group"].(string); ok {
		p.group = v
	}
	if v, ok := ref["kind"].(string); ok {
		p.kind = v
	}
	if v, ok := ref["namespace"].(string); ok {
		p.namespace = v
	}
	return p
}

func gatewayListenerScoped(ref map[string]any) bool {
	return str(ref, "sectionName") != "" || ref["port"] != nil
}

// gatewayReport is one controller's word about a parent: the conditions of it
// that speak of the route as it is now.
type gatewayReport struct {
	parent             string
	accepted, resolved map[string]any
}

// gatewayEvidence are the reports about parents a route is attached to now.
// The badge and its reason both read it, so they cannot disagree about which
// parents counted.
type gatewayEvidence struct {
	considered int
	current    []gatewayReport
	confirmed  bool // every parentRef has a report about this spec
}

func gatewayRouteEvidence(obj map[string]any) gatewayEvidence {
	refs, reports := list(obj, "spec", "parentRefs"), list(obj, "status", "parents")
	ns := netNS(obj)
	generation, hasGeneration := num(obj, "metadata", "generation")
	written := func(c map[string]any) bool {
		seen, ok := num(c, "observedGeneration")
		return hasGeneration && ok && seen == generation
	}
	matches := func(ref, report map[string]any) bool {
		p := netMap(report, "parentRef")
		return gatewayParentOf(ref, ns) == gatewayParentOf(p, ns) && val(ref, "sectionName") == val(p, "sectionName") && val(ref, "port") == val(p, "port")
	}
	// Some controllers report a single listener for a parentRef that names
	// none. A parentRef widened from a listener leaves the same shape behind, so
	// only what was written about the present spec speaks for it.
	inferred := func(ref, report map[string]any) bool {
		p := netMap(report, "parentRef")
		to := gatewayParentOf(p, ns)
		return !gatewayListenerScoped(ref) && gatewayListenerScoped(p) && to.group == gatewayGroup && to.kind == "Gateway" &&
			gatewayParentOf(ref, ns) == to && slices.ContainsFunc(list(report, "conditions"), written)
	}

	perRef := make([][]int, len(refs))
	claimed := map[int]bool{}
	var counted []int
	for i, ref := range refs {
		for j, report := range reports {
			if matches(ref, report) || inferred(ref, report) {
				perRef[i] = append(perRef[i], j)
				counted = append(counted, j)
				claimed[j] = true
			}
		}
	}
	defaults := dig(obj, "spec", "useDefaultGateways")
	byDefault := defaults != nil && defaults != "None"
	strict := map[int]bool{}
	for j, report := range reports {
		if byDefault {
			// Only a Gateway can be a default parent.
			if to := gatewayParentOf(netMap(report, "parentRef"), ns); !claimed[j] && to.group == gatewayGroup && to.kind == "Gateway" {
				counted = append(counted, j)
			}
			continue
		}
		strict[j] = claimed[j] && !slices.ContainsFunc(refs, func(ref map[string]any) bool { return matches(ref, report) })
	}

	read := func(j int, typ string) map[string]any {
		var last map[string]any
		for _, c := range list(reports[j], "conditions") {
			_, dated := num(c, "observedGeneration")
			if str(c, "type") == typ && (written(c) || !strict[j] && (!dated || !hasGeneration)) {
				last = c
			}
		}
		return last
	}
	speaks := func(j int) bool { return read(j, "Accepted") != nil || read(j, "ResolvedRefs") != nil }

	e := gatewayEvidence{considered: len(counted), confirmed: true}
	for _, js := range perRef {
		e.confirmed = e.confirmed && slices.ContainsFunc(js, speaks)
	}
	for _, j := range counted {
		if speaks(j) {
			e.current = append(e.current, gatewayReport{str(reports[j], "parentRef", "name"), read(j, "Accepted"), read(j, "ResolvedRefs")})
		}
	}
	return e
}

func gatewayRouteStatus(obj map[string]any) (string, Tone) {
	e := gatewayRouteEvidence(obj)
	if e.considered == 0 {
		return "Unknown", ToneNeutral
	}
	if len(e.current) == 0 {
		return "Pending", ToneDegraded
	}
	rejected, failed, good := 0, false, 0
	for _, r := range e.current {
		accepted, resolved := str(r.accepted, "status"), str(r.resolved, "status")
		if accepted == "False" {
			rejected++
		}
		failed = failed || accepted == "False" || resolved == "False"
		if accepted == "True" && resolved == "True" {
			good++
		}
	}
	switch {
	case e.confirmed && rejected == len(e.current):
		return "Not Accepted", ToneUnhealthy
	case failed:
		return "Degraded", ToneDegraded
	case e.confirmed && good == len(e.current):
		return "Accepted", ToneHealthy
	}
	return "Pending", ToneDegraded
}

// gatewayRouteReason is which parent is unhappy, in the controller's words.
func gatewayRouteReason(obj map[string]any) string {
	var parts []string
	for _, r := range gatewayRouteEvidence(obj).current {
		for _, c := range []map[string]any{r.accepted, r.resolved} {
			if str(c, "status") == "False" {
				parts = append(parts, firstNonEmpty(r.parent, "parent")+": "+
					firstNonEmpty(netJoin(": ", str(c, "reason"), str(c, "message")), str(c, "type")+" is false"))
			}
		}
	}
	return strings.Join(parts, " · ")
}

// gatewayRouteCells fills the columns of every route kind; those without
// hostnames have no such column.
func gatewayRouteCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(gatewayRouteStatus(obj)).tipped(gatewayRouteReason(obj))
	hosts := firstNonEmpty(strings.Join(texts(obj, "spec", "hostnames"), ", "), "Any")
	var parents, backends []string
	for _, p := range list(obj, "spec", "parentRefs") {
		parents = append(parents, str(p, "name"))
	}
	rules := list(obj, "spec", "rules")
	for _, rule := range rules {
		for _, b := range list(rule, "backendRefs") {
			backends = append(backends, netJoin(":", str(b, "name"), val(b, "port")))
		}
	}
	ps, bs := strings.Join(parents, ", "), strings.Join(netUnique(backends), ", ")
	r.cells["hostnames"] = plainCell(hosts).tipped(hosts)
	r.cells["parents"] = plainCell(ps).tipped(ps)
	r.cells["backends"] = plainCell(bs).tipped(bs)
	r.cells["rules"] = numCell(int64(len(rules)))
}

func gatewayRef(label string, ref map[string]any, ns, kind, group string) Field {
	if v, ok := ref["namespace"].(string); ok {
		ns = v
	}
	if v, ok := ref["kind"].(string); ok {
		kind = v
	}
	if v, ok := ref["group"].(string); ok {
		group = v
	}
	return refFact(label, kind, group, ns, str(ref, "name"))
}

// gatewayBackends are links to a rule's backends, each with its port and its
// share of the traffic.
func gatewayBackends(rule map[string]any, ns string) []Field {
	refs := list(rule, "backendRefs")
	var out []Field
	for i, share := range netShares(refs) {
		f := gatewayRef("Backend", refs[i], ns, "Service", "")
		f.Value = netJoin(" ", netJoin(":", f.Value, val(refs[i], "port")), cond(share != "", "("+share+")", ""))
		out = append(out, f)
	}
	return out
}

func gatewayRouteSections(kind string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		ns, reports := netNS(obj), list(obj, "status", "parents")
		out := gatewayRouteAlerts(reports)

		status := Section{Title: "Status"}
		if label := map[string]string{"HTTPRoute": "Hostnames", "GRPCRoute": "Hostnames", "TLSRoute": "SNI Hostnames"}[kind]; label != "" {
			status.Fields = append(status.Fields, kv(label, firstNonEmpty(strings.Join(texts(obj, "spec", "hostnames"), ", "), "Any")))
		}
		parents := list(obj, "spec", "parentRefs")
		for _, p := range parents {
			status.Fields = append(status.Fields, gatewayRef("Parents", p, ns, "Gateway", gatewayGroup))
		}
		if len(parents) == 0 {
			status.Fields = append(status.Fields, kv("Parents", "None"))
		}

		rules := list(obj, "spec", "rules")
		var cards []Card
		for i, rule := range rules {
			card := Card{Title: fmt.Sprintf("Rule %d", i+1)}
			if kind == "HTTPRoute" || kind == "GRPCRoute" {
				card.Fields = nonEmpty(slices.Concat(gatewayMatches(rule, kind), gatewayBackends(rule, ns), gatewayFilters(rule, kind, ns))...)
			} else {
				card.Title = cond(len(rules) > 1, card.Title, "")
				card.Fields = gatewayBackends(rule, ns)
				if len(card.Fields) == 0 {
					card.Lines = []string{"No backends"}
				}
			}
			cards = append(cards, card)
		}

		out = append(out, status, netCards(fmt.Sprintf("Rules (%d)", len(cards)), cards, "No rules"),
			Section{Title: fmt.Sprintf("Parent Status (%d)", len(reports)), Cards: gatewayParentCards(reports)})
		if len(reports) > 0 {
			out = append(out, netConditions(list(reports[0], "conditions"))...)
		}
		return out
	}
}

func gatewayRouteAlerts(reports []map[string]any) []Section {
	var out []Section
	var rejected []string
	unresolved := false
	for _, p := range reports {
		failed := func(typ string) map[string]any {
			for _, c := range list(p, "conditions") {
				if str(c, "type") == typ && str(c, "status") == "False" {
					return c
				}
			}
			return nil
		}
		unresolved = unresolved || failed("ResolvedRefs") != nil
		if c := failed("Accepted"); c != nil {
			name := `Parent "` + firstNonEmpty(str(p, "parentRef", "name"), "unknown") + `"`
			if why := str(c, "reason"); why != "" {
				rejected = append(rejected, name+": "+netJoin(" — ", why, str(c, "message")))
			} else {
				rejected = append(rejected, name+" has not accepted this route.")
			}
		}
	}
	if len(rejected) > 0 {
		out = append(out, issueAlert(ToneUnhealthy, "Route Not Accepted", strings.Join(rejected, "; ")))
	}
	if unresolved {
		out = append(out, issueAlert(ToneDegraded, "Unresolved References", "Some backend references could not be resolved. Check that the target services exist and are accessible."))
	}
	return out
}

func gatewayParentCards(reports []map[string]any) []Card {
	var out []Card
	for _, p := range reports {
		ref, conds := netMap(p, "parentRef"), list(p, "conditions")
		card := Card{Title: netJoin("/", str(ref, "namespace"), firstNonEmpty(str(ref, "name"), "unknown"))}
		if s := str(ref, "sectionName"); s != "" {
			card.Title += " (" + s + ")"
		}
		if c := netCond(conds, "Accepted"); c != nil {
			ok := str(c, "status") == "True"
			card.Badge, card.Tone = cond(ok, "Accepted", "Not Accepted"), cond(ok, ToneHealthy, ToneUnhealthy)
			if m := str(c, "message"); m != "" && str(c, "status") == "False" {
				card.Lines = []string{m}
			}
		}
		if c := netCond(conds, "ResolvedRefs"); c != nil {
			ok := str(c, "status") == "True"
			card.Fields = []Field{toned("References", cond(ok, "Refs Resolved", "Unresolved Refs"), cond(ok, ToneHealthy, ToneDegraded))}
		}
		out = append(out, card)
	}
	return out
}

func gatewayPairs(items []map[string]any) string {
	var out []string
	for _, h := range items {
		out = append(out, str(h, "name")+"="+str(h, "value"))
	}
	return strings.Join(out, ", ")
}

func gatewayMatches(rule map[string]any, kind string) []Field {
	matches := list(rule, "matches")
	if len(matches) == 0 {
		return []Field{kv("Match", cond(netLen(rule, "backendRefs") == 0, "Match all", "all"))}
	}
	var out []Field
	for _, m := range matches {
		var parts []string
		if kind == "GRPCRoute" {
			service, method := str(m, "method", "service"), str(m, "method", "method")
			if t := str(m, "method", "type"); t != "Exact" {
				parts = append(parts, t)
			}
			switch {
			case service != "":
				parts = append(parts, netJoin("/", service, method))
			case method != "":
				parts = append(parts, "*/"+method)
			}
		} else {
			parts = append(parts, str(m, "method"))
			if p := netMap(m, "path"); p != nil {
				parts = append(parts, firstNonEmpty(str(p, "type"), "PathPrefix")+": "+str(p, "value"))
			}
		}
		if h := list(m, "headers"); len(h) > 0 {
			parts = append(parts, "headers: ["+gatewayPairs(h)+"]")
		}
		if q := list(m, "queryParams"); len(q) > 0 {
			parts = append(parts, "query: ["+gatewayPairs(q)+"]")
		}
		out = append(out, kv("Match", firstNonEmpty(netJoin(" ", parts...), "all")))
	}
	return out
}

func gatewayHeaderChanges(m map[string]any) string {
	var parts []string
	for _, op := range []string{"set", "add"} {
		var names []string
		for _, h := range list(m, op) {
			names = append(names, str(h, "name"))
		}
		if len(names) > 0 {
			parts = append(parts, op+": "+strings.Join(names, ", "))
		}
	}
	if names := texts(m, "remove"); len(names) > 0 {
		parts = append(parts, "remove: "+strings.Join(names, ", "))
	}
	return strings.Join(parts, "; ")
}

func gatewayFilters(rule map[string]any, kind, ns string) []Field {
	var out []Field
	for _, f := range list(rule, "filters") {
		typ, detail := str(f, "type"), ""
		if kind != "HTTPRoute" {
			out = append(out, kv("Filter", typ))
			continue
		}
		switch typ {
		case "RequestHeaderModifier":
			detail = gatewayHeaderChanges(netMap(f, "requestHeaderModifier"))
		case "ResponseHeaderModifier":
			detail = gatewayHeaderChanges(netMap(f, "responseHeaderModifier"))
		case "RequestRedirect":
			to := netMap(f, "requestRedirect")
			if s := str(to, "scheme"); s != "" {
				detail = s + "://"
			}
			detail += str(to, "hostname")
			if p := val(to, "port"); p != "" {
				detail += ":" + p
			}
			if code := val(to, "statusCode"); code != "" {
				detail += " (" + code + ")"
			}
		case "URLRewrite":
			if h := str(f, "urlRewrite", "hostname"); h != "" {
				detail = "host: " + h
			}
			if p := str(f, "urlRewrite", "path", "replacePrefixMatch"); p != "" {
				detail = netJoin(" ", detail, "path: "+p)
			}
		case "RequestMirror":
			if ref := netMap(f, "requestMirror", "backendRef"); ref != nil {
				to := gatewayRef("Filter", ref, ns, "Service", "")
				to.Value = typ + " " + netJoin(":", to.Value, val(ref, "port"))
				out = append(out, to)
				continue
			}
		}
		out = append(out, kv("Filter", netJoin(" ", typ, strings.TrimSpace(detail))))
	}
	return out
}

// --- Opening a route's hostnames ---

// gatewayRouteView is the Gateways a route attaches to: only their listeners
// tell with which scheme its hostnames open.
type gatewayRouteView struct {
	gateways loaded[map[string]map[string]any]
	of       string
}

// gatewayRouteParents are the Gateway parents of a route. One without any is
// attached by its controller, and only its status names them.
func gatewayRouteParents(obj map[string]any) []map[string]any {
	refs := list(obj, "spec", "parentRefs")
	if len(refs) == 0 {
		for _, p := range list(obj, "status", "parents") {
			refs = append(refs, netMap(p, "parentRef"))
		}
	}
	return slices.DeleteFunc(refs, func(ref map[string]any) bool {
		p := gatewayParentOf(ref, "")
		return p.name == "" || p.group != gatewayGroup || p.kind != "Gateway"
	})
}

func gatewayRouteLive(a *App, c *ui.Context, p *palette, d *detailState) {
	obj := d.read.Resource
	hosts := slices.DeleteFunc(texts(obj, "spec", "hostnames"), func(h string) bool { return strings.TrimSpace(h) == "" || strings.Contains(h, "*") })
	parents := gatewayRouteParents(obj)
	if len(hosts) == 0 || len(parents) == 0 || a.OpenURL == nil {
		return
	}
	v, ok := d.live.(*gatewayRouteView)
	if !ok {
		v = &gatewayRouteView{}
		d.live = v
	}
	if at := str(obj, "metadata", "uid") + "/" + val(obj, "metadata", "generation"); !v.gateways.loading && v.of != at {
		v.of = at
		ns, client := netNS(obj), a.client
		load(a, &v.gateways, func(ctx context.Context) (map[string]map[string]any, error) {
			out := map[string]map[string]any{}
			for _, ref := range parents {
				to := gatewayParentOf(ref, ns)
				// A Gateway that can't be read leaves the scheme unknown, and
				// that is all this is for.
				if read, err := client.GetResource(ctx, "gateways", gatewayGroup, to.namespace, to.name); err == nil {
					out[to.namespace+"/"+to.name] = read.Resource
				}
			}
			return out, nil
		})
	}
	var urls []string
	for _, h := range hosts {
		if u := gatewayHostURL(h, obj, v.gateways.data); u != "" {
			urls = append(urls, u)
		}
	}
	if !v.gateways.ok || len(urls) == 0 {
		return
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Text(c, "Open in the browser").Bold().TextColor(p.Text2).FontSize(13)
		for i, u := range urls {
			if inlineLink(c.Key(i), p, u) {
				if err := a.OpenURL(u); err != nil {
					a.toast = "Could not open the browser: " + err.Error()
				}
			}
		}
	})
}

// gatewayHostMatch is how exactly a listener's hostname names a host: -1 for
// not at all.
func gatewayHostMatch(pattern, host string) int {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	switch {
	case pattern == "":
		return 0
	case pattern == host:
		return math.MaxInt
	case strings.HasPrefix(pattern, "*.") && strings.HasSuffix(host, pattern[1:]) && len(host) > len(pattern)-1:
		return len(pattern)
	}
	return -1
}

// gatewayHostURL is where a browser reaches a hostname of an HTTPRoute, ""
// when the listeners don't settle the scheme: a Gateway was not read, or a
// listener admits the route only by labels of its namespace.
func gatewayHostURL(host string, route map[string]any, gateways map[string]map[string]any) string {
	host = strings.ToLower(strings.TrimSpace(host))
	ns := netNS(route)
	ports := map[string][]int64{} // of the listeners sure to take the route, by protocol
	unsure := false
	for _, ref := range gatewayRouteParents(route) {
		to := gatewayParentOf(ref, ns)
		gw := gateways[to.namespace+"/"+to.name]
		if gw == nil {
			unsure = true
			continue
		}
		all, sections, refused := gatewayRejections(route, to, ns)
		if all {
			continue
		}
		var serving []map[string]any
		for _, l := range list(gw, "spec", "listeners") {
			proto := str(l, "protocol")
			if (proto == "HTTP" || proto == "HTTPS") && !gatewayListenerFailed(gw, str(l, "name")) && gatewayHostMatch(str(l, "hostname"), host) >= 0 {
				serving = append(serving, l)
			}
		}
		for _, l := range serving {
			mine, port := gatewayHostMatch(str(l, "hostname"), host), n64(l, "port")
			// A request goes to the most specific listener on its port, whether
			// or not that one takes this route.
			if slices.ContainsFunc(serving, func(o map[string]any) bool {
				return n64(o, "port") == port && gatewayHostMatch(str(o, "hostname"), host) > mine
			}) {
				continue
			}
			name, section := str(l, "name"), str(ref, "sectionName")
			want, byPort := num(ref, "port")
			if section != "" && section != name || byPort && want != port || sections[name] || refused[port] {
				continue
			}
			switch gatewayAdmits(l, to.namespace, ns) {
			case "yes":
				ports[str(l, "protocol")] = append(ports[str(l, "protocol")], port)
			case "maybe":
				unsure = unsure || str(l, "protocol") == "HTTPS"
			}
		}
	}
	origin := func(scheme string, usual int64, ports []int64) string {
		port := usual
		if !slices.Contains(ports, usual) {
			port = ports[0]
		}
		return scheme + "://" + host + cond(port == usual || port <= 0, "", fmt.Sprintf(":%d", port))
	}
	path, reachable := gatewayBrowserPath(route)
	switch {
	case !reachable:
		return ""
	case len(ports["HTTPS"]) > 0:
		return origin("https", 443, ports["HTTPS"]) + path
	case !unsure && len(ports["HTTP"]) > 0:
		return origin("http", 80, ports["HTTP"]) + path
	}
	return ""
}

func gatewayAdmits(listener map[string]any, gatewayNS, routeNS string) string {
	kinds := list(listener, "allowedRoutes", "kinds")
	if len(kinds) > 0 && !slices.ContainsFunc(kinds, func(k map[string]any) bool {
		group, named := k["group"].(string)
		return (!named || group == gatewayGroup) && str(k, "kind") == "HTTPRoute"
	}) {
		return "no"
	}
	switch firstNonEmpty(str(listener, "allowedRoutes", "namespaces", "from"), "Same") {
	case "All":
		return "yes"
	case "Same":
		return cond(gatewayNS == routeNS, "yes", "no")
	}
	return "maybe"
}

// gatewayRejections is where a Gateway refused the route: altogether, at
// listeners, or at ports.
func gatewayRejections(route map[string]any, to gatewayParent, ns string) (all bool, sections map[string]bool, ports map[int64]bool) {
	sections, ports = map[string]bool{}, map[int64]bool{}
	for _, p := range list(route, "status", "parents") {
		ref := netMap(p, "parentRef")
		if gatewayParentOf(ref, ns) != to || !slices.ContainsFunc(list(p, "conditions"), func(c map[string]any) bool {
			return str(c, "type") == "Accepted" && str(c, "status") == "False"
		}) {
			continue
		}
		port, byPort := num(ref, "port")
		switch {
		case str(ref, "sectionName") != "":
			sections[str(ref, "sectionName")] = true
		case byPort:
			ports[port] = true
		default:
			all = true
		}
	}
	return all, sections, ports
}

func gatewayListenerFailed(gw map[string]any, name string) bool {
	for _, l := range list(gw, "status", "listeners") {
		if str(l, "name") == name {
			return slices.ContainsFunc(list(l, "conditions"), func(c map[string]any) bool {
				return str(c, "status") == "False" && slices.Contains([]string{"Accepted", "Programmed", "ResolvedRefs"}, str(c, "type"))
			})
		}
	}
	return false
}

// gatewayPlainPath is a path without a query or a fragment.
var gatewayPlainPath = regexp.MustCompile(`^/[!"$->@-~]*$`)

// gatewayBrowserPath is a path a plain visit reaches. It reaches none when
// every rule needs another method, a header or a query parameter.
func gatewayBrowserPath(route map[string]any) (string, bool) {
	rules := list(route, "spec", "rules")
	first, root := "", len(rules) == 0
	for _, rule := range rules {
		matches := list(rule, "matches")
		root = root || len(matches) == 0
		for _, m := range matches {
			if method := str(m, "method"); method != "" && method != "GET" || netLen(m, "headers") > 0 || netLen(m, "queryParams") > 0 {
				continue
			}
			path := netMap(m, "path")
			if path == nil {
				root = true
				continue
			}
			value := firstNonEmpty(str(path, "value"), "/")
			if t := firstNonEmpty(str(path, "type"), "PathPrefix"); (t == "PathPrefix" || t == "Exact") && gatewayPlainPath.MatchString(value) {
				root = root || value == "/"
				first = firstNonEmpty(first, value)
			}
		}
	}
	if root {
		return "", true
	}
	return first, first != ""
}

// --- Policies ---

// gatewayPolicy sums up what every ancestor of a policy says of it. Failures
// come before acceptance: a policy is routinely Accepted and yet not
// Programmed, which is a controller that took it on and could not apply it.
func gatewayPolicy(obj map[string]any) (listCell, bool) {
	ancestors, _ := dig(obj, "status", "ancestors").([]any)
	if len(ancestors) == 0 {
		return listCell{}, false
	}
	effects, verdicts := []string{"Accepted", "Attached", "Programmed", "ResolvedRefs"}, []string{"Accepted", "Attached", "Programmed"}
	find := func(conds []map[string]any, status string, types []string, reasons ...string) map[string]any {
		for _, c := range conds {
			if str(c, "status") == status && slices.Contains(types, str(c, "type")) && (len(reasons) == 0 || slices.Contains(reasons, strings.TrimSpace(str(c, "reason")))) {
				return c
			}
		}
		return nil
	}
	type failure struct{ label, controller, problem string }
	var failures []failure
	var failText, failTip, warnText, warnTip, acceptedAs string
	labels, problems := map[string]int{}, map[string]bool{}
	degraded, accepted := 0, 0
	warn := func(text, tip string) {
		if degraded++; warnText == "" {
			warnText, warnTip = text, tip
		}
	}
	for _, raw := range ancestors {
		anc, _ := raw.(map[string]any)
		label := gatewayAncestor(anc)
		labels[label]++
		conds := list(anc, "conditions")
		if c := find(conds, "False", effects); c != nil {
			reason := strings.TrimSpace(str(c, "reason"))
			if reason == "Reconciling" || reason == "Pending" {
				warn(reason, str(c, "message"))
				continue
			}
			problem := firstNonEmpty(reason, "Not "+str(c, "type"))
			if len(failures) == 0 {
				failText, failTip = problem, str(c, "message")
			}
			problems[problem] = true
			failures = append(failures, failure{label, str(anc, "controllerName"), problem})
			continue
		}
		if c := find(conds, "True", []string{"Degraded", "Warning"}); c != nil {
			warn(firstNonEmpty(strings.TrimSpace(str(c, "reason")), str(c, "type")), str(c, "message"))
			continue
		}
		if c := find(conds, "True", effects, "PartiallyProgrammed"); c != nil {
			warn("PartiallyProgrammed", str(c, "message"))
			continue
		}
		if c := find(conds, "True", verdicts); c != nil {
			accepted++
			acceptedAs = firstNonEmpty(acceptedAs, str(c, "type"))
		}
	}
	total := len(ancestors)
	scope := func(n int) string { return cond(total > 1, fmt.Sprintf(" (%d/%d)", n, total), "") }
	switch {
	case len(problems) > 1:
		var details []string
		for _, f := range failures {
			if f.label != "" && labels[f.label] > 1 && f.controller != "" {
				f.label += " (" + f.controller + ")"
			}
			details = append(details, netJoin(": ", f.label, f.problem))
		}
		// A reason may run to a kilobyte.
		if more := len(details) - 4; more > 0 {
			details = append(details[:4], fmt.Sprintf("+%d more", more))
		}
		return badgeCell(fmt.Sprintf("%d/%d failed", len(failures), total), ToneUnhealthy).tipped(strings.Join(details, "; ")), true
	case len(failures) > 0:
		return badgeCell(failText+scope(len(failures)), ToneUnhealthy).tipped(failTip), true
	case degraded > 0:
		return badgeCell(warnText+scope(degraded), ToneDegraded).tipped(warnTip), true
	case accepted == total:
		return badgeCell(acceptedAs, ToneHealthy), true
	}
	return badgeCell("Pending"+scope(total-accepted), ToneDegraded), true
}

// gatewayAncestor names what a policy applies to, without what is the default.
func gatewayAncestor(anc map[string]any) string {
	ref := netMap(anc, "ancestorRef")
	name := str(ref, "name")
	if name == "" {
		return ""
	}
	kind, group := str(ref, "kind"), str(ref, "group")
	label := netJoin(" ", netJoin(".", cond(kind == "Gateway", "", kind), cond(group == gatewayGroup, "", group)), netJoin("/", str(ref, "namespace"), name))
	return netJoin(":", label, str(ref, "sectionName"), val(ref, "port"))
}

func gatewayPolicyStatus(obj map[string]any) (string, Tone) {
	s, _ := gatewayPolicy(obj)
	return s.text, s.tone
}

func gatewayPolicyCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus], _ = gatewayPolicy(obj)
}

func gatewayPolicySections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	if s, _ := gatewayPolicy(obj); s.tone != ToneHealthy {
		out = append(out, alertSection(s.tone, s.text, s.tip))
	}
	var cards []Card
	for _, anc := range list(obj, "status", "ancestors") {
		card := Card{Title: firstNonEmpty(gatewayAncestor(anc), "unknown"), Sub: str(anc, "controllerName")}
		for _, c := range list(anc, "conditions") {
			text := netJoin(" · ", str(c, "status"), netJoin(": ", str(c, "reason"), str(c, "message")))
			card.Fields = append(card.Fields, inkFact(str(c, "type"), text, conditionTone(str(c, "type"), str(c, "status"))))
		}
		cards = append(cards, card)
	}
	out = append(out, Section{Title: "Ancestors", Cards: cards})
	// The generic view would repeat the ancestors as raw values.
	rest := maps.Clone(obj)
	status := maps.Clone(netMap(obj, "status"))
	delete(status, "ancestors")
	rest["status"] = status
	for _, s := range genericSections(rest) {
		if s.Title != "Custom Resource" {
			out = append(out, s)
		}
	}
	return out
}
