package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var traefikKinds = traefikGroups("traefik.io", "traefik.containo.us")

func traefikGroups(groups ...string) map[string]kindView {
	out := map[string]kindView{}
	for _, g := range groups {
		out[g+"/ingressroutes"] = kindView{status: traefikNoStatus, cells: traefikRouteCells, sections: traefikRouteSections("IngressRoute"), live: traefikPathLive, liveFirst: true}
		out[g+"/ingressroutetcps"] = kindView{status: traefikNoStatus, cells: traefikRouteCells, sections: traefikRouteSections("IngressRouteTCP")}
		out[g+"/ingressrouteudps"] = kindView{status: traefikNoStatus, cells: traefikRouteCells, sections: traefikRouteSections("IngressRouteUDP")}
		out[g+"/middlewares"] = kindView{status: traefikNoStatus, cells: traefikMiddlewareCells, sections: traefikMiddlewareSections("Middleware"), live: traefikUsersLive, liveFirst: true}
		out[g+"/middlewaretcps"] = kindView{status: traefikNoStatus, cells: traefikMiddlewareCells, sections: traefikMiddlewareSections("MiddlewareTCP")}
		out[g+"/traefikservices"] = kindView{status: traefikNoStatus, cells: traefikServiceCells, sections: traefikServiceSections}
		out[g+"/serverstransports"] = kindView{status: traefikNoStatus, cells: traefikTransportCells, sections: traefikTransportSections("ServersTransport")}
		out[g+"/serverstransporttcps"] = kindView{status: traefikNoStatus, cells: traefikTransportCells, sections: traefikTransportSections("ServersTransportTCP")}
		out[g+"/tlsoptions"] = kindView{status: traefikNoStatus, cells: traefikTLSOptionCells, sections: traefikTLSOptionSections}
	}
	return out
}

// traefikNoStatus: Traefik writes no status on its resources.
func traefikNoStatus(map[string]any) (string, Tone) { return "", ToneNeutral }

func traefikGroup(obj map[string]any) string {
	group, _, _ := strings.Cut(str(obj, "apiVersion"), "/")
	return firstNonEmpty(group, "traefik.io")
}

// --- IngressRoute, IngressRouteTCP, IngressRouteUDP ---

var (
	traefikHost    = regexp.MustCompile("(?i)Host\\(`([^`]+)`\\)")
	traefikHostSNI = regexp.MustCompile("(?i)HostSNI\\(`([^`]+)`\\)")
)

func traefikHosts(obj map[string]any) []string {
	var out []string
	add := func(re *regexp.Regexp, match string, any bool) {
		for _, m := range re.FindAllStringSubmatch(match, -1) {
			for _, h := range strings.Split(m[1], ",") {
				if h = strings.TrimSpace(h); any || h != "*" {
					out = append(out, h)
				}
			}
		}
	}
	for _, r := range list(obj, "spec", "routes") {
		add(traefikHost, str(r, "match"), true)
		add(traefikHostSNI, str(r, "match"), false)
	}
	return netUnique(out)
}

func traefikMoreText(names []string, shown int, sep string) string {
	if len(names) <= shown {
		return strings.Join(names, sep)
	}
	return fmt.Sprintf("%s +%d more", strings.Join(names[:shown], sep), len(names)-shown)
}

func traefikRouteSummary(obj map[string]any) string {
	routes := list(obj, "spec", "routes")
	if len(routes) == 0 {
		return "No routes"
	}
	var out []string
	for _, r := range routes {
		var names []string
		for _, s := range list(r, "services") {
			kind := str(s, "kind")
			names = append(names, netJoin(":", netJoin("/", cond(kind == "Service", "", kind), str(s, "name")), val(s, "port")))
		}
		if len(names) > 0 {
			out = append(out, strings.Join(names, ", "))
		}
	}
	switch len(out) {
	case 0:
		return fmt.Sprintf("%d route(s)", len(routes))
	case 1:
		return out[0]
	}
	return fmt.Sprintf("%s; +%d more", out[0], len(out)-1)
}

// traefikUnique are what the rules name under a key, each once.
func traefikUnique(obj map[string]any, key string) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	for _, r := range list(obj, "spec", "routes") {
		for _, x := range list(r, key) {
			kind := ""
			if key == "services" {
				kind = firstNonEmpty(str(x, "kind"), "Service")
			}
			if id := kind + "/" + str(x, "namespace") + "/" + str(x, "name"); !seen[id] {
				seen[id] = true
				out = append(out, x)
			}
		}
	}
	return out
}

func traefikRouteCells(obj map[string]any, r *Row, _ time.Time) {
	eps, hosts := texts(obj, "spec", "entryPoints"), traefikHosts(obj)
	r.cells["entrypoints"] = plainCell(cond(len(eps) <= 3, strings.Join(eps, ", "), traefikMoreText(eps, 2, ", "))).tipped(strings.Join(eps, ", "))
	shown := firstNonEmpty(cond(len(hosts) <= 2, strings.Join(hosts, ", "), traefikMoreText(hosts, 1, ", ")), "*")
	r.cells["hosts"] = plainCell(shown).tipped(strings.Join(hosts, ", "))
	summary := traefikRouteSummary(obj)
	r.cells["routes"] = plainCell(summary).tipped(summary)
	r.cells["tls"] = plainCell("")
	if netMap(obj, "spec", "tls") != nil {
		r.cells["tls"] = listCell{tls: true, tip: "TLS Enabled", filter: "Yes"}
	}
	n := len(traefikUnique(obj, "middlewares"))
	r.cells["middlewares"] = cond(n > 0, numCell(int64(n)), plainCell(""))
}

// traefikBackend links to a service a Traefik resource names.
func traefikBackend(label string, s map[string]any, ns, group string) Field {
	at := firstNonEmpty(str(s, "namespace"), ns)
	f := refFact(label, "Service", "", at, str(s, "name"))
	if str(s, "kind") == "TraefikService" {
		f = refFact(label, "TraefikService", group, at, str(s, "name"))
		f.Value = "TraefikService " + f.Value
	}
	f.Value = netJoin(":", f.Value, val(s, "port"))
	return f
}

func traefikMiddleware(m map[string]any, ns, kind, group string) Field {
	f := refFact("Middlewares", kind, group, firstNonEmpty(str(m, "namespace"), ns), str(m, "name"))
	if at := str(m, "namespace"); at != "" && at != ns {
		f.Value = at + "/" + f.Value
	}
	return f
}

func traefikRouteSections(kind string) func(map[string]any, time.Time) []Section {
	middleware := cond(kind == "IngressRouteTCP", "MiddlewareTCP", "Middleware")
	transport := cond(kind == "IngressRouteTCP", "ServersTransportTCP", "ServersTransport")
	return func(obj map[string]any, _ time.Time) []Section {
		var out []Section
		ns, group := netNS(obj), traefikGroup(obj)
		routes, services, middlewares := list(obj, "spec", "routes"), traefikUnique(obj, "services"), traefikUnique(obj, "middlewares")
		tls := netMap(obj, "spec", "tls")
		switch {
		case len(routes) == 0:
			out = append(out, alertSection(ToneDegraded, "No Routes Defined", "This "+kind+" has no routes configured. No traffic will be routed."))
		case len(services) == 0:
			out = append(out, alertSection(ToneNeutral, "No Backend Services", "Routes are defined but none reference backend services."))
		}
		var cards []Card
		for _, r := range routes {
			card := Card{Title: firstNonEmpty(str(r, "match"), "No match rule")}
			var subs []string
			if p := val(r, "priority"); p != "" && p != "0" {
				subs = append(subs, "priority: "+p)
			}
			if k := str(r, "kind"); k != "Rule" {
				subs = append(subs, k)
			}
			card.Sub = netJoin(" · ", subs...)
			for _, s := range list(r, "services") {
				f := traefikBackend("Services", s, ns, group)
				if w := val(s, "weight"); w != "" {
					f.Value += " (" + w + "%)"
				}
				card.Fields = append(card.Fields, f, refFact("Transport", transport, group, ns, str(s, "serversTransport")))
			}
			for _, m := range list(r, "middlewares") {
				card.Fields = append(card.Fields, traefikMiddleware(m, ns, middleware, group))
			}
			card.Fields = nonEmpty(card.Fields...)
			cards = append(cards, card)
		}
		out = append(out, Section{Title: kind, Fields: []Field{
			kv("Entry Points", firstNonEmpty(strings.Join(texts(obj, "spec", "entryPoints"), ", "), "-")),
			kv("Routes", fmt.Sprint(len(routes))), kv("Services", fmt.Sprint(len(services))),
			kv("Middlewares", cond(len(middlewares) > 0, fmt.Sprint(len(middlewares)), "None")),
			kv("TLS", cond(tls != nil, "Enabled", "None"))}},
			Section{Title: fmt.Sprintf("Routes (%d)", len(routes)), Cards: cards})
		if tls != nil {
			var domains []string
			for _, d := range list(tls, "domains") {
				s := str(d, "main")
				if n := netLen(d, "sans"); n > 0 {
					s += fmt.Sprintf(" + %d SAN(s)", n)
				}
				domains = append(domains, strings.TrimSpace(s))
			}
			named := func(key, kind string) Field {
				ref := netMap(tls, key)
				return refFact(cond(key == "options", "TLS Option", "TLS Store"), kind, group, firstNonEmpty(str(ref, "namespace"), ns), str(ref, "name"))
			}
			auto := str(tls, "secretName") == "" && str(tls, "certResolver") == ""
			out = append(out, factSection("TLS", refFact("Secret", "Secret", "", ns, str(tls, "secretName")),
				named("options", "TLSOption"), named("store", "TLSStore"), kv("Cert Resolver", str(tls, "certResolver")),
				kv("Domains", strings.Join(domains, ", ")), kv("Mode", cond(auto, "TLS termination (no explicit secret or resolver)", ""))))
		}
		chain := Section{Title: fmt.Sprintf("Middleware Chain (%d)", len(middlewares))}
		for i, m := range middlewares {
			f := traefikMiddleware(m, ns, middleware, group)
			f.Label = fmt.Sprintf("%d.", i+1)
			chain.Fields = append(chain.Fields, f)
		}
		return append(out, chain)
	}
}

// --- Middleware, MiddlewareTCP ---

var traefikMiddlewareTypes = []string{
	"addPrefix", "basicAuth", "buffering", "chain", "circuitBreaker", "compress", "contentType", "digestAuth", "errors", "forwardAuth",
	"grpcWeb", "headers", "inFlightReq", "ipAllowList", "ipWhiteList", "passTLSClientCert", "plugin", "rateLimit", "redirectRegex",
	"redirectScheme", "replacePath", "replacePathRegex", "retry", "stripPrefix", "stripPrefixRegex",
}

func traefikMiddlewareType(obj map[string]any) string {
	spec := netMap(obj, "spec")
	for _, t := range traefikMiddlewareTypes {
		if v := spec[t]; v != nil && v != false && v != "" {
			return t
		}
	}
	return "unknown"
}

func traefikMiddlewareCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["type"] = plainCell(traefikMiddlewareType(obj))
}

// traefikSecretKeys hold credentials themselves, unlike secret and secretName,
// which only name a Secret.
var traefikSecretKeys = []string{
	"password", "passwd", "passphrase", "token", "clientsecret", "privatekey", "apikey", "apitoken", "accesstoken", "sessiontoken",
	"secretaccesskey", "secretkey", "authtoken", "bearertoken", "users", "akeylessaccesskey",
}

// traefikRedacted hides credentials at every depth: a plugin's configuration
// can have them anywhere.
func traefikRedacted(v any) any {
	switch t := v.(type) {
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = traefikRedacted(x)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			if slices.Contains(traefikSecretKeys, strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(k))) {
				out[k] = "(hidden)"
				continue
			}
			out[k] = traefikRedacted(x)
		}
		return out
	}
	return v
}

func traefikScalar(v any) string {
	switch t := v.(type) {
	case []any:
		if len(t) == 0 {
			return "[]"
		}
		var out []string
		for _, x := range t {
			out = append(out, traefikScalar(x))
		}
		return strings.Join(out, ", ")
	case map[string]any:
		b, err := json.Marshal(t)
		if err != nil {
			return "{…}"
		}
		return string(b)
	}
	return jsonText(v)
}

func traefikConfig(config map[string]any) []Field {
	safe, _ := traefikRedacted(config).(map[string]any)
	if len(safe) == 0 {
		return []Field{kv("Config", "(empty)")}
	}
	var out []Field
	for _, k := range slices.Sorted(maps.Keys(safe)) {
		text := traefikScalar(safe[k])
		if m, ok := safe[k].(map[string]any); ok {
			var parts []string
			for _, in := range slices.Sorted(maps.Keys(m)) {
				parts = append(parts, in+": "+traefikScalar(m[in]))
			}
			text = firstNonEmpty(strings.Join(parts, "  ·  "), "{}")
		}
		out = append(out, kv(k, text))
	}
	return out
}

func traefikMiddlewareSections(kind string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		var out []Section
		ns, spec, typ := netNS(obj), netMap(obj, "spec"), traefikMiddlewareType(obj)
		key := typ
		if typ == "unknown" {
			out = append(out, alertSection(ToneNeutral, "Unrecognized middleware type", "This middleware uses a type Radar doesn't render specially (e.g. a plugin or a newer/commercial middleware). The raw configuration is shown below."))
			if keys := slices.Sorted(maps.Keys(spec)); len(keys) > 0 {
				key = keys[0]
			}
		}
		config := netMap(spec, key)
		out = append(out, factSection(kind, kv("Type", key)))
		switch typ {
		case "chain":
			chain := Section{Title: "Chain"}
			for i, m := range list(config, "middlewares") {
				f := traefikMiddleware(m, ns, kind, traefikGroup(obj))
				f.Label = fmt.Sprintf("%d.", i+1)
				chain.Fields = append(chain.Fields, f)
			}
			if len(chain.Fields) == 0 {
				chain.Note = "No middlewares in chain"
			}
			return append(out, chain)
		case "basicAuth", "digestAuth":
			inline := ""
			if users, ok := config["users"].([]any); ok {
				inline = fmt.Sprintf("%d — hidden", len(users))
			}
			return append(out, factSection("Authentication", refFact("Secret", "Secret", "", ns, str(config, "secret")),
				kv("Inline users", inline), kv("Users file", str(config, "usersFile")), kv("Realm", str(config, "realm")),
				kv("Remove header", val(config, "removeHeader"))))
		case "forwardAuth":
			return append(out, factSection("Forward Auth", kv("Address", str(config, "address")),
				kv("Trust forward header", val(config, "trustForwardHeader")),
				kv("Auth response headers", strings.Join(texts(config, "authResponseHeaders"), ", ")),
				kv("Headers regex", str(config, "authResponseHeadersRegex")),
				refFact("CA secret", "Secret", "", ns, str(config, "tls", "caSecret"))))
		case "errors":
			status := ""
			if config["status"] != nil {
				status = traefikScalar(config["status"])
			}
			service := Field{Label: "Service"}
			if s := netMap(config, "service"); s != nil {
				service = refFact("Service", "Service", "", firstNonEmpty(str(s, "namespace"), ns), str(s, "name"))
			}
			return append(out, factSection("Errors", kv("Status", status), service, kv("Query", str(config, "query"))))
		}
		return append(out, Section{Title: "Configuration", Fields: traefikConfig(config)})
	}
}

// --- TraefikService ---

func traefikServiceType(obj map[string]any) string {
	spec := netMap(obj, "spec")
	switch {
	case spec["weighted"] != nil:
		return "Weighted Round Robin"
	case spec["mirroring"] != nil:
		return "Mirroring"
	case spec["highestRandomWeight"] != nil:
		return "Highest Random Weight"
	}
	return "Unknown"
}

func traefikServiceTargets(obj map[string]any) string {
	var names []string
	switch traefikServiceType(obj) {
	case "Weighted Round Robin":
		for _, s := range list(obj, "spec", "weighted", "services") {
			w := val(s, "weight")
			names = append(names, str(s, "name")+cond(w != "", " ("+w+"%)", ""))
		}
	case "Mirroring":
		primary := firstNonEmpty(str(obj, "spec", "mirroring", "name"), "-")
		if n := netLen(obj, "spec", "mirroring", "mirrors"); n > 0 {
			return fmt.Sprintf("%s + %d mirror(s)", primary, n)
		}
		return primary
	case "Highest Random Weight":
		for _, s := range list(obj, "spec", "highestRandomWeight", "services") {
			names = append(names, str(s, "name"))
		}
	}
	return strings.Join(names, ", ")
}

func traefikServiceCells(obj map[string]any, r *Row, _ time.Time) {
	targets := traefikServiceTargets(obj)
	r.cells["type"] = plainCell(traefikServiceType(obj))
	r.cells["targets"] = plainCell(targets).tipped(targets)
}

func traefikServiceSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	ns, group := netNS(obj), traefikGroup(obj)
	weighted, hrw := list(obj, "spec", "weighted", "services"), list(obj, "spec", "highestRandomWeight", "services")
	mirroring := netMap(obj, "spec", "mirroring")
	if len(weighted) == 0 && mirroring == nil && len(hrw) == 0 {
		out = append(out, alertSection(ToneDegraded, "No backend services", "This TraefikService defines no weighted, mirroring, or HRW backends."))
	}
	total := int64(0)
	for _, s := range weighted {
		total += n64(s, "weight")
	}
	w := Section{Title: fmt.Sprintf("Weighted Services (%d)", len(weighted))}
	for _, s := range weighted {
		f := traefikBackend("Service", s, ns, group)
		if n, ok := num(s, "weight"); ok && total > 0 {
			f.Value += fmt.Sprintf(" (%.0f%%)", float64(n)/float64(total)*100)
		}
		w.Fields = append(w.Fields, f)
	}
	m := Section{Title: "Mirroring"}
	if mirroring != nil {
		m.Fields = append(m.Fields, traefikBackend("Primary", mirroring, ns, group))
		for _, s := range list(mirroring, "mirrors") {
			f := traefikBackend("Mirrors", s, ns, group)
			if p := val(s, "percent"); p != "" {
				f.Value += " (" + p + "%)"
			}
			m.Fields = append(m.Fields, f)
		}
		m.Fields = nonEmpty(m.Fields...)
	}
	h := Section{Title: fmt.Sprintf("Highest Random Weight (%d)", len(hrw))}
	for _, s := range hrw {
		h.Fields = append(h.Fields, traefikBackend("Service", s, ns, group))
	}
	return append(out, factSection("TraefikService", kv("Type", traefikServiceType(obj))), w, m, h)
}

// --- ServersTransport, TLSOption ---

func traefikTransportCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["serverName"] = plainCell(str(obj, "spec", "serverName"))
	r.cells["insecure"] = yesNoCell(dig(obj, "spec", "insecureSkipVerify") == true, inkWarn, inkPlain)
}

func traefikTransportSections(kind string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		var out []Section
		ns, spec := netNS(obj), netMap(obj, "spec")
		insecure := spec["insecureSkipVerify"] == true
		if insecure {
			out = append(out, alertSection(ToneDegraded, "TLS verification disabled", "insecureSkipVerify is enabled — Traefik will not validate the upstream's certificate. Connections to the backend are vulnerable to interception."))
		}
		certs := Section{Title: "Certificates"}
		for _, at := range [][2]string{{"rootCAsSecrets", "Root CA Secrets"}, {"certificatesSecrets", "Client Cert Secrets"}} {
			raw, _ := spec[at[0]].([]any)
			for _, x := range raw {
				name, _ := x.(string)
				if m, ok := x.(map[string]any); ok {
					name = firstNonEmpty(str(m, "secret"), str(m, "name"))
				}
				certs.Fields = append(certs.Fields, refFact(at[1], "Secret", "", ns, name))
			}
		}
		certs.Fields = nonEmpty(certs.Fields...)
		t := netMap(spec, "forwardingTimeouts")
		return append(out, factSection(kind, kv("Server Name (SNI)", str(spec, "serverName")),
			inkFact("Insecure Skip Verify", fmt.Sprint(insecure), cond(insecure, ToneDegraded, ToneNeutral)),
			kv("Peer Cert URI", str(spec, "peerCertURI")), kv("Max Idle Conns / Host", val(spec, "maxIdleConnsPerHost")),
			kv("Disable HTTP/2", val(spec, "disableHTTP2")), kv("Termination Delay", val(spec, "terminationDelay"))),
			certs, factSection("Forwarding Timeouts", kv("Dial", val(t, "dialTimeout")), kv("Response Header", val(t, "responseHeaderTimeout")),
				kv("Idle Conn", val(t, "idleConnTimeout")), kv("Read Idle", val(t, "readIdleTimeout")), kv("Ping", val(t, "pingTimeout"))))
	}
}

func traefikTLSOptionCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["minVersion"] = plainCell(str(obj, "spec", "minVersion"))
}

func traefikTLSOptionSections(obj map[string]any, _ time.Time) []Section {
	spec := netMap(obj, "spec")
	ciphers, curves := texts(spec, "cipherSuites"), texts(spec, "curvePreferences")
	return []Section{
		factSection("TLS Option", kv("Min Version", firstNonEmpty(str(spec, "minVersion"), "default (VersionTLS12)")),
			kv("Max Version", str(spec, "maxVersion")), kv("SNI Strict", val(spec, "sniStrict")),
			kv("Prefer Server Ciphers", val(spec, "preferServerCipherSuites")), kv("ALPN Protocols", strings.Join(texts(spec, "alpnProtocols"), ", "))),
		{Title: fmt.Sprintf("Cipher Suites (%d)", len(ciphers)), Tags: ciphers},
		{Title: fmt.Sprintf("Curve Preferences (%d)", len(curves)), Tags: curves},
		factSection("Client Authentication", kv("Type", str(spec, "clientAuth", "clientAuthType")),
			kv("CA Secrets", strings.Join(texts(spec, "clientAuth", "secretNames"), ", "))),
	}
}

// --- What GET /api/traefik/routes adds ---

type traefikRouteRef struct {
	Group     string `json:"group"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// A nil Exists is a reference Radar can't confirm, which is not one that is
// missing.
type traefikMiddlewareFact struct {
	Namespace     string `json:"namespace"`
	Name          string `json:"name"`
	Exists        *bool  `json:"exists"`
	MissingTarget string `json:"missingTarget"`
}

type traefikServiceFact struct {
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Port        string `json:"port"`
	Kind        string `json:"kind"`
	Exists      *bool  `json:"exists"`
	PortMissing bool   `json:"portMissing"`
	ReadyPods   *int   `json:"readyPods"`
	TotalPods   *int   `json:"totalPods"`
}

type traefikTLSFact struct {
	Mode        string     `json:"mode"`
	Secret      string     `json:"secret"`
	Resolver    string     `json:"resolver"`
	Certificate string     `json:"certificate"`
	NotAfter    *time.Time `json:"notAfter"`
}

type traefikRule struct {
	Ref         traefikRouteRef         `json:"ref"`
	Match       string                  `json:"match"`
	EntryPoints []string                `json:"entryPoints"`
	Parents     []traefikRouteRef       `json:"parents"`
	Middlewares []traefikMiddlewareFact `json:"middlewares"`
	Services    []traefikServiceFact    `json:"services"`
	TLS         traefikTLSFact          `json:"tls"`
}

type traefikRoutes struct {
	Coverage map[string]struct {
		State string `json:"state"`
	} `json:"coverage"`
	Routes      []traefikRule `json:"routes"`
	Middlewares []struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		UsedBy    int    `json:"usedBy"`
	} `json:"middlewares"`
	Truncated bool `json:"truncated"`
}

func (t traefikRoutes) routesRead() string { return t.Coverage["ingressroutes"].State }

type traefikView struct {
	answer  loaded[traefikRoutes]
	version string
	asked   time.Time
}

// traefikAsk keeps the answer at most half a minute old: it speaks of other
// objects, which change without this one changing.
func traefikAsk(a *App, d *detailState, query url.Values) *traefikView {
	v, ok := d.live.(*traefikView)
	if !ok {
		v = &traefikView{}
		d.live = v
	}
	age := 30 * time.Second
	if v.answer.ok && v.answer.data.routesRead() == "syncing" {
		age = 3 * time.Second
	}
	at := str(d.read.Resource, "metadata", "resourceVersion")
	if !v.answer.loading && (v.version != at || time.Since(v.asked) > age) {
		v.version, v.asked = at, time.Now()
		client := a.client
		load(a, &v.answer, func(ctx context.Context) (traefikRoutes, error) {
			var out traefikRoutes
			err := client.do(ctx, http.MethodGet, "/traefik/routes", query, &out)
			return out, err
		})
	}
	return v
}

func traefikPathLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	v := traefikAsk(a, d, url.Values{"namespace": {d.namespace}, "name": {d.name}, "group": {d.item.Group}})
	switch {
	case v.answer.err != nil && statusCode(v.answer.err) == http.StatusNotFound:
		// A Radar from before this request existed.
	case v.answer.err != nil:
		a.overviewSection(c.Key("failed"), d, alertSection(ToneDegraded, "Route facts could not be loaded", ""))
	case v.answer.ok && len(v.answer.data.Routes) > 0:
		a.overviewSection(c.Key("path"), d, traefikPath(v.answer.data, d.item.Group, time.Now()))
	}
}

// traefikPath is how a request gets through each rule, in order.
func traefikPath(t traefikRoutes, group string, now time.Time) Section {
	s := Section{Title: "Request path", Note: "Middlewares an entry point adds in Traefik's static configuration aren't shown."}
	group = firstNonEmpty(t.Routes[0].Ref.Group, group)
	use := map[string]int{}
	for _, m := range t.Middlewares {
		use[m.Namespace+"/"+m.Name] = m.UsedBy
	}
	lower := cond(t.routesRead() == "full", "", "≥ ")
	for _, r := range t.Routes {
		card := Card{Title: r.Match}
		for _, p := range r.Parents {
			card.Fields = append(card.Fields, refFact("After", "IngressRoute", firstNonEmpty(p.Group, group), p.Namespace, p.Name))
		}
		if len(r.Parents) == 0 {
			card.Fields = append(card.Fields, kv("Entry points", firstNonEmpty(strings.Join(r.EntryPoints, ", "), "default entry points")))
		}
		worst := func(text string, tone Tone) {
			if tone > card.Tone && tone != ToneHealthy {
				card.Badge, card.Tone = text, tone
			}
		}
		for _, m := range r.Middlewares {
			f := refFact("Middleware", "Middleware", group, m.Namespace, m.Name)
			says := []string{f.Value, traefikPresence(m.Exists)}
			if m.MissingTarget != "" {
				says = append(says, "references missing "+m.MissingTarget)
				worst("references missing "+m.MissingTarget, ToneUnhealthy)
			}
			if m.Exists != nil && !*m.Exists {
				worst(m.Name+" missing", ToneUnhealthy)
			}
			if n := use[m.Namespace+"/"+m.Name]; n > 1 {
				says = append(says, fmt.Sprintf("used by %s%d routes", lower, n))
			}
			f.Value = netJoin(" · ", says...)
			card.Fields = append(card.Fields, f)
		}
		for _, b := range r.Services {
			kind := firstNonEmpty(b.Kind, "Service")
			f := refFact("Service", kind, cond(kind == "TraefikService", group, ""), b.Namespace, b.Name)
			says := []string{netJoin(":", f.Value, b.Port), traefikPresence(b.Exists)}
			if b.PortMissing {
				says = append(says, "no port "+b.Port+" on this Service")
			}
			if kind == "Service" {
				text, tone := traefikPods(b)
				says = append(says, text)
				worst(text, tone)
			}
			if b.PortMissing || b.Exists != nil && !*b.Exists {
				worst(cond(b.PortMissing, "no port "+b.Port+" on "+b.Name, b.Name+" missing"), ToneUnhealthy)
			}
			f.Value = netJoin(" · ", says...)
			card.Fields = append(card.Fields, f)
		}
		card.Fields = nonEmpty(card.Fields...)
		s.Cards = append(s.Cards, card)
	}
	text, tone := traefikTLSLine(t.Routes[0].TLS, now)
	s.Fields = nonEmpty(inkFact("TLS", text, tone))
	return s
}

func traefikPresence(exists *bool) string {
	switch {
	case exists == nil:
		return "Radar can't confirm this reference"
	case !*exists:
		return "missing"
	}
	return ""
}

func traefikPods(s traefikServiceFact) (string, Tone) {
	if s.ReadyPods == nil || s.TotalPods == nil {
		return "pods unknown", ToneNeutral
	}
	ready, total := *s.ReadyPods, *s.TotalPods
	tone := ToneDegraded
	switch {
	case total > 0 && ready == total:
		tone = ToneHealthy
	case ready == 0:
		tone = ToneUnhealthy
	}
	return fmt.Sprintf("%d of %d pods ready", ready, total), tone
}

// traefikTLSLine has the certificate's expiry only when it was read.
func traefikTLSLine(t traefikTLSFact, now time.Time) (string, Tone) {
	switch t.Mode {
	case "none":
		return "No TLS declared on this route; its entry point may still add it", ToneNeutral
	case "resolver":
		return "Certificate requested from ACME resolver " + t.Resolver, ToneNeutral
	case "default":
		return "TLS, no Secret named: Traefik picks the certificate from its TLS store by SNI", ToneNeutral
	}
	secret := "Secret " + t.Secret + ": "
	switch t.Certificate {
	case "read":
		if t.NotAfter == nil {
			return secret + "certificate read, no expiry", ToneNeutral
		}
		left := t.NotAfter.Sub(now)
		days := int(math.Floor(math.Abs(left.Hours()) / 24))
		if left < 0 {
			return secret + "certificate expired " + cond(days == 0, "today", fmt.Sprintf("%dd ago", days)), ToneUnhealthy
		}
		return fmt.Sprintf("%scertificate expires in %dd", secret, days), cond(left <= 14*24*time.Hour, ToneDegraded, ToneNeutral)
	case "denied":
		return secret + "no access to Secrets in this namespace", ToneNeutral
	case "notFound":
		return secret + "not found; Traefik serves another certificate from its TLS store", ToneDegraded
	case "notTLS":
		return secret + "no TLS certificate in it", ToneNeutral
	case "loading":
		return secret + "Secrets are still loading", ToneNeutral
	case "notCollected":
		return secret + "Radar does not collect Secrets in this namespace", ToneNeutral
	case "failed":
		return secret + "Radar could not load Secrets", ToneNeutral
	case "notLoaded":
		return secret + "not loaded yet", ToneNeutral
	}
	return "", ToneNeutral
}

func traefikUsersLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	v := traefikAsk(a, d, url.Values{"middleware": {d.namespace + "/" + d.name}})
	for i, s := range traefikUsers(v.answer.data, v.answer.ok, v.answer.err, traefikGroup(d.read.Resource)) {
		a.overviewSection(c.Key(i), d, s)
	}
}

// traefikUsers is which routes use a Middleware. What was not read never shows
// as no route.
func traefikUsers(t traefikRoutes, ok bool, err error, group string) []Section {
	if err != nil && statusCode(err) == http.StatusNotFound {
		return nil
	}
	state := t.routesRead()
	switch {
	case err == nil && (!ok || state == "syncing"):
		return nil
	case err != nil || state != "full" && state != "partial":
		return []Section{alertSection(ToneDegraded, "Could not read which routes use this Middleware", "")}
	}
	s := Section{Title: "Used by"}
	seen := map[traefikRouteRef]bool{}
	for _, r := range t.Routes {
		at := traefikRouteRef{Namespace: r.Ref.Namespace, Name: r.Ref.Name}
		if seen[at] {
			continue
		}
		seen[at] = true
		f := refFact("IngressRoute", "IngressRoute", firstNonEmpty(r.Ref.Group, group), at.Namespace, at.Name)
		f.Value = at.Namespace + "/" + at.Name
		s.Fields = append(s.Fields, f)
	}
	scope := cond(state == "partial", " in namespaces you can view", "")
	headline := "No IngressRoute references this Middleware directly"
	if n := len(s.Fields); n > 0 {
		headline = fmt.Sprintf("Used by %s%s%s", cond(t.Truncated, "at least ", ""), plural(n, "route", "routes"), scope)
	} else if scope != "" {
		headline = "No route found" + scope
	}
	s.Note = headline + ". Routes that reach it through chain Middlewares, a provider-qualified name (name@provider) or an entry point's Middlewares aren't counted. A legacy traefik.containo.us route counts toward a traefik.io Middleware of the same name."
	return []Section{s}
}
