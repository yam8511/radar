package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/traffic"
)

const pageTraffic = "page:traffic"

// The flows response of GET /api/traffic/flows (trafficFlowsPayload).
type trafficFlows struct {
	Source      string                   `json:"source"`
	Timestamp   time.Time                `json:"timestamp"`
	Flows       []traffic.Flow           `json:"flows"`
	FlowsTotal  int                      `json:"flowsTotal"`
	Aggregated  []traffic.AggregatedFlow `json:"aggregated"`
	Warning     string                   `json:"warning,omitempty"`
	WarningKind string                   `json:"warningKind,omitempty"`
}

type trafficConnection struct {
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
}

func (c *Client) TrafficSources(ctx context.Context) (traffic.SourcesResponse, error) {
	var out traffic.SourcesResponse
	err := c.do(ctx, http.MethodGet, "/traffic/sources", nil, &out)
	return out, err
}

func (c *Client) TrafficConnect(ctx context.Context) (trafficConnection, error) {
	var out trafficConnection
	err := c.do(ctx, http.MethodPost, "/traffic/connect", nil, &out)
	return out, err
}

func (c *Client) SetTrafficSource(ctx context.Context, source string) error {
	return c.send(ctx, http.MethodPost, "/traffic/source", nil, map[string]string{"source": source}, nil)
}

type trafficQuery struct {
	namespaces []string
	since      string
	hideSystem bool
	byPod      bool
}

func (c *Client) TrafficFlows(ctx context.Context, q trafficQuery) (trafficFlows, error) {
	v := nsQuery(q.namespaces)
	if v == nil {
		v = url.Values{}
	}
	v.Set("since", q.since)
	if q.hideSystem {
		v.Set("excludeNamespaces", strings.Join(trafficSystemNamespaces, ","))
		v.Set("excludeHost", "true")
	}
	if q.byPod {
		v.Set("groupBy", "pod")
	}
	var out trafficFlows
	err := c.do(ctx, http.MethodGet, "/traffic/flows", v, &out)
	return out, err
}

var (
	trafficRanges      = []string{"1m", "5m", "15m", "1h"}
	trafficRangeLabels = []string{"1 minute", "5 minutes", "15 minutes", "1 hour"}
	connThresholds     = []float64{0, 100, 1000, 10000, 100000}
	connThresholdLabel = []string{"All traffic", "100+ connections", "1K+ connections", "10K+ connections", "100K+ connections"}
	rateThresholds     = []float64{0, 1, 10, 100, 1000}
	rateThresholdLabel = []string{"All traffic", "1+ req/s", "10+ req/s", "100+ req/s", "1K+ req/s"}
)

// trafficView is the Live Traffic page.
type trafficView struct {
	sources    *traffic.SourcesResponse
	sourcesErr error
	detecting  bool
	// awaiting is set after a traffic source was installed, until it answers.
	awaiting   bool
	checkedAt  time.Time
	connecting bool
	connected  bool
	connErr    string

	data    trafficFlows
	err     error
	loaded  bool
	loading bool
	gen     int
	at      time.Time

	rangeIdx         int
	minIdx           int
	hideSystem       bool
	hideExternal     bool
	addonMode        int // 0 show, 1 group, 2 hide
	nsColors         bool
	collapseInternet bool
	groupByWorkload  bool
	aggregate        bool
	detectServices   bool
	l7               int // 0 all, 1 HTTP, 2 DNS, 3 TCP
	verdicts         map[string]bool
	statuses         map[string]bool
	hiddenNS         map[string]bool

	zoom       float32
	selected   string // a node or an edge ("src->dst")
	flowQuery  string
	legendOpen bool
	list       ui.ListState
	sortBy     string
	sortDesc   bool
	openFlow   string // the record shown in full
	policy     *flowPolicy
	flowsShown bool // the records' tab opened by itself on this visit
	focus      string

	graph *trafficGraph
	key   string // what graph was built from
}

func newTrafficView() *trafficView {
	v := &trafficView{rangeIdx: 1, hideSystem: true, nsColors: true, collapseInternet: true, groupByWorkload: true,
		aggregate: true, detectServices: true, zoom: 1, legendOpen: true,
		verdicts: map[string]bool{}, statuses: map[string]bool{}, hiddenNS: map[string]bool{},
		sortBy: "time", sortDesc: true}
	return v
}

func (v *trafficView) rateBased() bool {
	return v.data.Source == "istio" || v.data.Source == "beyla" || (v.sources != nil && (v.sources.Active == "istio" || v.sources.Active == "beyla"))
}

// loadTraffic detects the sources once, connects to the active one once, and
// then reads the flows, as the web UI's TrafficView does.
func (a *App) loadTraffic() {
	v := a.traffic
	if v.sources == nil || v.sourcesErr != nil {
		a.detectTraffic()
		return
	}
	if !trafficAvailable(v.sources) {
		return
	}
	if !v.connected {
		a.connectTraffic()
		return
	}
	a.loadTrafficFlows()
}

func trafficAvailable(s *traffic.SourcesResponse) bool {
	return s != nil && slices.ContainsFunc(s.Detected, func(d traffic.SourceStatus) bool { return d.Status == "available" })
}

func (a *App) detectTraffic() {
	v := a.traffic
	v.detecting = true
	go func() {
		s, err := a.client.TrafficSources(context.Background())
		a.post(func() {
			v.detecting, v.checkedAt = false, time.Now()
			if err != nil {
				v.sourcesErr = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			v.sources, v.sourcesErr = &s, nil
			if trafficAvailable(&s) {
				v.awaiting = false
				a.connectTraffic()
			}
		})
	}()
}

const trafficSourcePoll = 30 * time.Second

// awaitTraffic looks for the source just installed until it answers or the
// user goes back.
func (a *App) awaitTraffic() {
	v := a.traffic
	if !v.awaiting {
		return
	}
	a.detectTraffic()
	time.AfterFunc(trafficSourcePoll, func() {
		a.post(func() {
			if a.traffic == v {
				a.awaitTraffic()
			}
		})
	})
}

func (a *App) connectTraffic() {
	v := a.traffic
	v.connecting, v.connErr = true, ""
	go func() {
		res, err := a.client.TrafficConnect(context.Background())
		a.post(func() {
			v.connecting = false
			switch {
			case err != nil:
				v.connErr = err.Error()
			case !res.Connected && res.Error != "":
				v.connErr = res.Error
			default:
				v.connected = true
				a.loadTrafficFlows()
			}
		})
	}()
}

func (a *App) loadTrafficFlows() {
	v := a.traffic
	v.gen++
	gen := v.gen
	q := trafficQuery{namespaces: a.selectedNamespaces(), since: trafficRanges[v.rangeIdx], hideSystem: v.hideSystem, byPod: !v.groupByWorkload}
	v.loading = true
	go func() {
		d, err := a.client.TrafficFlows(context.Background(), q)
		a.post(func() {
			if gen != v.gen {
				return
			}
			v.loading = false
			if err != nil {
				v.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			v.data, v.err, v.loaded, v.at = d, nil, true, time.Now()
			v.graph = nil
			if len(d.Flows) > 0 && !v.flowsShown && a.page == pageTraffic {
				v.flowsShown = true
				a.openTrafficFlows()
			}
		})
	}()
}

func (a *App) setTrafficSource(name string) {
	v := a.traffic
	go func() {
		err := a.client.SetTrafficSource(context.Background(), name)
		a.post(func() {
			if err != nil {
				a.toast = "Could not switch the traffic source: " + err.Error()
				return
			}
			v.sources, v.connected, v.loaded = nil, false, false
			a.detectTraffic()
		})
	}()
}

// The namespaces the web UI hides as system traffic.
var trafficSystemNamespaces = []string{"kube-system", "kube-public", "kube-node-lease", "cert-manager", "caretta", "cilium", "calico-system",
	"tigera-operator", "gatekeeper-system", "argo-rollouts", "argocd", "flux-system", "monitoring", "observability", "istio-system", "linkerd",
	"node", "gmp-system", "gmp-public", "datadog", "opencost", "external-dns", "ingress-nginx", "traefik", "velero", "vault", "external-secrets"}

var (
	addonNamespaces = setOf("cert-manager", "external-secrets", "sealed-secrets", "vault", "velero", "gmp-system", "gmp-public", "datadog",
		"monitoring", "observability", "opencost", "prometheus", "grafana", "kube-state-metrics", "loki", "logging", "fluentd", "fluentbit",
		"external-dns", "cluster-autoscaler", "karpenter", "keda", "argocd", "argo-rollouts", "argo-workflows", "flux-system",
		"gatekeeper-system", "reloader", "cloud-native-pg", "cnpg-system", "postgres-operator", "mysql-operator", "redis-operator")
	addonNames         = setOf("coredns", "metrics-server", "cluster-autoscaler", "kube-dns", "kube-state-metrics", "reloader")
	trafficFlowNS      = setOf("ingress-nginx", "nginx-ingress", "traefik", "contour", "kong", "ambassador", "emissary", "haproxy-ingress", "istio-system", "istio-ingress", "linkerd", "consul", "envoy-gateway-system", "gateway-system")
	trafficFlowNames   = setOf("ingress-nginx-controller", "nginx-ingress-controller", "traefik", "contour", "envoy", "kong", "ambassador", "istio-ingressgateway", "istio-proxy", "linkerd-proxy")
	trafficSystemNSSet = setOf(trafficSystemNamespaces...)
)

func setOf(s ...string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, x := range s {
		m[x] = true
	}
	return m
}

func isClusterAddon(name, ns string) bool {
	if trafficFlowNS[ns] || trafficFlowNames[name] {
		return false
	}
	if addonNamespaces[ns] || addonNames[name] {
		return true
	}
	for _, s := range []string{"prometheus", "grafana", "datadog", "fluentd", "metrics-server", "coredns"} {
		if strings.Contains(name, s) {
			return true
		}
	}
	return false
}

func isExternalKind(kind string) bool {
	k := strings.ToLower(kind)
	return k == "external" || k == "host" || k == "unknown"
}

func isSystemEndpoint(e traffic.Endpoint) bool {
	switch {
	case e.Namespace != "" && trafficSystemNSSet[e.Namespace]:
		return true
	case e.Kind == "Host", e.Kind == "node", e.Kind == "Node":
		return true
	case (e.Kind == "External" || e.Kind == "Unknown") && (e.Name == "host" || e.Name == "health" || e.Name == "init" || e.Name == "unmanaged"):
		return true
	}
	n := strings.ToLower(e.Name)
	return strings.HasPrefix(n, "fe80:") || strings.HasPrefix(n, "ff0") || alwaysFiltered(e.Name)
}

// alwaysFiltered names what is never real traffic: cloud metadata services
// and loopback or bind addresses.
func alwaysFiltered(name string) bool {
	return name == "metadata.google.internal" || name == "metadata.google.internal." || strings.HasPrefix(name, "169.254.") ||
		name == "instance-data.ec2.internal" || name == "localhost" || strings.HasPrefix(name, "127.") || name == "0.0.0.0"
}

var externalServices = []struct {
	re      *regexp.Regexp
	display string
}{
	{regexp.MustCompile(`.*\.mongodb\.net\.?$`), "MongoDB Atlas"},
	{regexp.MustCompile(`.*\.mongodb\.com\.?$`), "MongoDB Atlas"},
	{regexp.MustCompile(`.*\.redis\.cloud\.?$`), "Redis Cloud"},
	{regexp.MustCompile(`.*\.rds\.amazonaws\.com\.?$`), "AWS RDS"},
	{regexp.MustCompile(`.*\.amazonaws\.com\.?$`), "AWS Services"},
	{regexp.MustCompile(`.*\.googleapis\.com\.?$`), "Google APIs"},
	{regexp.MustCompile(`(?i)[\d.-]+\.bc\.googleusercontent\.com\.?$`), "GCE VMs"},
	{regexp.MustCompile(`(?i).*\.googleusercontent\.com\.?$`), "Google Cloud"},
	{regexp.MustCompile(`.*\.azure\.com\.?$`), "Azure Services"},
	{regexp.MustCompile(`.*\.blob\.core\.windows\.net\.?$`), "Azure Blob"},
	{regexp.MustCompile(`.*\.sentry\.io\.?$`), "Sentry"},
	{regexp.MustCompile(`.*\.datadoghq\.com\.?$`), "Datadog"},
	{regexp.MustCompile(`.*\.stripe\.com\.?$`), "Stripe"},
	{regexp.MustCompile(`.*\.auth0\.com\.?$`), "Auth0"},
	{regexp.MustCompile(`.*\.okta\.com\.?$`), "Okta"},
	{regexp.MustCompile(`.*\.sendgrid\.net\.?$`), "SendGrid"},
	{regexp.MustCompile(`.*\.mailgun\.org\.?$`), "Mailgun"},
	{regexp.MustCompile(`.*\.slack\.com\.?$`), "Slack"},
	{regexp.MustCompile(`.*\.twilio\.com\.?$`), "Twilio"},
}

var portServices = map[int]string{27017: "MongoDB", 27018: "MongoDB", 5432: "PostgreSQL", 3306: "MySQL", 6379: "Redis", 9042: "Cassandra",
	9200: "Elasticsearch", 9300: "Elasticsearch", 443: "HTTPS", 80: "HTTP", 8080: "HTTP", 8443: "HTTPS", 5672: "RabbitMQ", 9092: "Kafka",
	4222: "NATS", 11211: "Memcached", 25: "SMTP", 587: "SMTP", 53: "DNS", 22: "SSH"}

// externalServiceName is the web UI's getExternalServiceName: the service an
// outside address belongs to, by host name and, for a destination, its port.
func externalServiceName(name string, port int) (string, bool) {
	ps := portServices[port]
	for _, s := range externalServices {
		if s.re.MatchString(name) {
			if ps != "" && s.display != ps {
				return ps + " (" + s.display + ")", true
			}
			return s.display, true
		}
	}
	if ps != "" {
		return ps, true
	}
	return name, false
}

// shownFlows applies the sidebar's filters to the aggregated edges.
func (v *trafficView) shownFlows() []traffic.AggregatedFlow {
	min := connThresholds[v.minIdx]
	if v.rateBased() {
		min = rateThresholds[v.minIdx]
	}
	var out []traffic.AggregatedFlow
	for _, f := range v.data.Aggregated {
		switch {
		case v.hideSystem && (isSystemEndpoint(f.Source) || isSystemEndpoint(f.Destination)):
			continue
		case alwaysFiltered(f.Source.Name) || alwaysFiltered(f.Destination.Name):
			continue
		case v.hideExternal && (isExternalKind(f.Source.Kind) || isExternalKind(f.Destination.Kind)):
			continue
		case v.addonMode == 2 && (isClusterAddon(f.Source.Name, f.Source.Namespace) || isClusterAddon(f.Destination.Name, f.Destination.Namespace)):
			continue
		case flowVolume(f, v.rateBased()) < min:
			continue
		case v.focus != "":
			// A neighbour in a hidden namespace is still a neighbour.
		case f.Source.Namespace != "" && v.hiddenNS[f.Source.Namespace], f.Destination.Namespace != "" && v.hiddenNS[f.Destination.Namespace]:
			continue
		}
		switch v.l7 {
		case 1:
			if f.L7Protocol != "HTTP" {
				continue
			}
		case 2:
			if f.L7Protocol != "DNS" {
				continue
			}
		case 3:
			if f.L7Protocol != "" {
				continue
			}
		}
		if len(v.verdicts) > 0 && !slices.ContainsFunc(mapKeys(v.verdicts), func(k string) bool { return f.VerdictCounts[k] > 0 }) {
			continue
		}
		if len(v.statuses) > 0 && !slices.ContainsFunc(mapKeys(v.statuses), func(k string) bool {
			return f.HTTPStatusCounts[k] > 0 || (k == "5xx" && f.ErrorCount > 0)
		}) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func mapKeys(m map[string]bool) []string {
	var out []string
	for k, on := range m {
		if on {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// flowVolume is what the volume filter and the edge widths count: requests
// per second for a source that measures rates, connections otherwise.
func flowVolume(f traffic.AggregatedFlow, rate bool) float64 {
	if rate {
		if f.RequestRate > 0 {
			return f.RequestRate
		}
		return float64(f.RequestCount)
	}
	return float64(f.Connections)
}

// graphFlows merges outside addresses into the services they belong to, the
// inbound internet into one node and, when asked, the cluster add-ons.
func (v *trafficView) graphFlows(flows []traffic.AggregatedFlow, groupAddons bool) []traffic.AggregatedFlow {
	type key struct{ src, dst, dir string }
	merged := map[key]int{}
	var out []traffic.AggregatedFlow
	add := func(f traffic.AggregatedFlow) {
		k := key{endpointID(f.Source), endpointID(f.Destination), cond(f.DirectionUnknown, "u", "o")}
		if i, ok := merged[k]; ok {
			mergeAggregated(&out[i], f)
			return
		}
		merged[k] = len(out)
		out = append(out, f)
	}
	for _, f := range flows {
		if v.aggregate {
			if isExternalKind(f.Source.Kind) {
				if n, ok := externalServiceName(f.Source.Name, 0); ok {
					f.Source.Name = n
				}
			}
			if isExternalKind(f.Destination.Kind) {
				if n, ok := externalServiceName(f.Destination.Name, cond(v.detectServices, f.Port, 0)); ok {
					f.Destination.Name = n
				}
			}
		}
		if v.collapseInternet && isExternalKind(f.Source.Kind) && f.Source.Network != traffic.EndpointNetworkPrivate && !isExternalKind(f.Destination.Kind) {
			f.Source = traffic.Endpoint{Name: "Internet", Kind: "Internet"}
		}
		if groupAddons {
			if isClusterAddon(f.Source.Name, f.Source.Namespace) {
				f.Source = traffic.Endpoint{Name: "Cluster Addons", Kind: "AddonGroup"}
			}
			if isClusterAddon(f.Destination.Name, f.Destination.Namespace) {
				f.Destination = traffic.Endpoint{Name: "Cluster Addons", Kind: "AddonGroup"}
			}
			if f.Source.Kind == "AddonGroup" && f.Destination.Kind == "AddonGroup" {
				continue
			}
		}
		add(f)
	}
	return out
}

func endpointID(e traffic.Endpoint) string {
	if e.Namespace != "" {
		return e.Namespace + "/" + e.Name
	}
	return e.Name
}

func mergeAggregated(into *traffic.AggregatedFlow, f traffic.AggregatedFlow) {
	into.FlowCount += f.FlowCount
	into.BytesSent += f.BytesSent
	into.BytesRecv += f.BytesRecv
	into.Connections += f.Connections
	into.RequestCount += f.RequestCount
	into.ErrorCount += f.ErrorCount
	into.RequestRate += f.RequestRate
	into.ErrorRate += f.ErrorRate
	if f.LastSeen.After(into.LastSeen) {
		into.LastSeen = f.LastSeen
	}
	if into.L7Protocol != f.L7Protocol {
		into.L7Protocol = cond(into.L7Protocol == "", f.L7Protocol, into.L7Protocol)
	}
	for k, n := range f.VerdictCounts {
		if into.VerdictCounts == nil {
			into.VerdictCounts = map[string]int64{}
		}
		into.VerdictCounts[k] += n
	}
	for k, n := range f.HTTPStatusCounts {
		if into.HTTPStatusCounts == nil {
			into.HTTPStatusCounts = map[string]int64{}
		}
		into.HTTPStatusCounts[k] += n
	}
}

// trafficGraph is the drawing: nodes placed in layers, edges between them.
type trafficGraph struct {
	nodes map[string]*trafficNode
	order []string
	edges []trafficEdge
	pos   map[string]topoPos
	w, h  float32
}

type trafficNode struct {
	id, name, namespace, kind, workloadKind string
	volume                                  float64
}

type trafficEdge struct {
	src, dst string
	flow     traffic.AggregatedFlow
}

const (
	trafficNodeW   = 170
	trafficNodeH   = 46
	trafficColGap  = 120
	trafficRowGap  = 18
	trafficGroupGp = 40
)

func buildTrafficGraph(flows []traffic.AggregatedFlow, rate bool) *trafficGraph {
	g := &trafficGraph{nodes: map[string]*trafficNode{}, pos: map[string]topoPos{}}
	node := func(e traffic.Endpoint) string {
		id := endpointID(e)
		if _, ok := g.nodes[id]; !ok {
			g.nodes[id] = &trafficNode{id: id, name: e.Name, namespace: e.Namespace, kind: e.Kind, workloadKind: e.WorkloadKind}
			g.order = append(g.order, id)
		}
		return id
	}
	for _, f := range flows {
		s, d := node(f.Source), node(f.Destination)
		if s == d {
			continue
		}
		g.edges = append(g.edges, trafficEdge{src: s, dst: d, flow: f})
		g.nodes[s].volume += flowVolume(f, rate)
		g.nodes[d].volume += flowVolume(f, rate)
	}
	succ, pred := map[string][]string{}, map[string][]string{}
	for _, e := range g.edges {
		succ[e.src] = append(succ[e.src], e.dst)
		pred[e.dst] = append(pred[e.dst], e.src)
	}
	topo := make([]TopoNode, 0, len(g.order))
	byID := map[string]TopoNode{}
	for _, id := range g.order {
		n := g.nodes[id]
		t := TopoNode{ID: id, Kind: n.kind, Name: n.name, Data: map[string]any{"namespace": n.namespace}}
		topo = append(topo, t)
		byID[id] = t
	}
	var y float32
	for _, group := range topoGroups(topo, succ, pred) {
		layers := topoOrder(group, topoRanks(group, succ), succ, pred, byID)
		var groupH float32
		for col, layer := range layers {
			for row, id := range layer {
				g.pos[id] = topoPos{X: float32(col) * (trafficNodeW + trafficColGap), Y: y + float32(row)*(trafficNodeH+trafficRowGap)}
			}
			groupH = max(groupH, float32(len(layer))*(trafficNodeH+trafficRowGap)-trafficRowGap)
			g.w = max(g.w, float32(col)*(trafficNodeW+trafficColGap)+trafficNodeW)
		}
		y += groupH + trafficGroupGp
	}
	g.h = max(y-trafficGroupGp, 0)
	return g
}

// Namespace colors as the web UI's traffic-colors.ts assigns them.
var (
	nsPalette = []ui.Color{rgbHex(0xdc2626), rgbHex(0x2563eb), rgbHex(0x16a34a), rgbHex(0x9333ea), rgbHex(0xea580c), rgbHex(0x0891b2),
		rgbHex(0xc026d3), rgbHex(0x65a30d), rgbHex(0x0d9488), rgbHex(0xe11d48), rgbHex(0x7c3aed), rgbHex(0xca8a04), rgbHex(0x4f46e5),
		rgbHex(0xdb2777), rgbHex(0x059669), rgbHex(0xd97706)}
	nsNamed = map[string]ui.Color{"production": rgbHex(0x991b1b), "prod": rgbHex(0x991b1b), "staging": rgbHex(0x854d0e), "stg": rgbHex(0x854d0e),
		"dev": rgbHex(0x1e40af), "development": rgbHex(0x1e40af), "default": rgbHex(0x374151)}
)

func rgbHex(h uint32) ui.Color { return ui.RGB(uint8(h>>16), uint8(h>>8), uint8(h)) }

// nsColors gives each namespace in view its color, in the order the sidebar
// lists them, so the sidebar and the graph agree.
func nsColors(names []string) map[string]ui.Color {
	out := map[string]ui.Color{}
	i := 0
	for _, n := range names {
		if c, ok := nsNamed[strings.ToLower(n)]; ok {
			out[n] = c
			continue
		}
		out[n] = nsPalette[i%len(nsPalette)]
		i++
	}
	return out
}

// trafficNamespaces lists the namespaces of the edges in the order they first
// appear, with how many nodes each holds: the order the colors are dealt in.
func trafficNamespaces(flows []traffic.AggregatedFlow) []nsCount {
	nodes := map[string]map[string]bool{}
	var order []string
	for _, f := range flows {
		for _, e := range []traffic.Endpoint{f.Source, f.Destination} {
			if e.Namespace == "" || isExternalKind(e.Kind) {
				continue
			}
			if nodes[e.Namespace] == nil {
				order = append(order, e.Namespace)
				nodes[e.Namespace] = map[string]bool{}
			}
			nodes[e.Namespace][e.Name] = true
		}
	}
	out := make([]nsCount, len(order))
	for i, ns := range order {
		out[i] = nsCount{ns, len(nodes[ns])}
	}
	return out
}

type nsCount struct {
	name string
	n    int
}

func formatRate(r float64) string {
	switch {
	case r >= 1000:
		return fmt.Sprintf("%.1fK", r/1000)
	case r >= 10:
		return fmt.Sprintf("%.0f", r)
	case r >= 1:
		return fmt.Sprintf("%.1f", r)
	}
	return fmt.Sprintf("%.2f", r)
}

func formatCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fK", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

func trafficBytes(b float64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", b/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", b/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", b/(1<<10))
	}
	return fmt.Sprintf("%.0f B", b)
}

func formatLatency(ms float64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.1fs", ms/1000)
	}
	if ms >= 10 {
		return fmt.Sprintf("%.0fms", ms)
	}
	return fmt.Sprintf("%.1fms", ms)
}

// edgeLabel is the web graph's edge label: the protocol and volume, the
// latency and the errors; throughput where the source counts only bytes.
func edgeLabel(f traffic.AggregatedFlow, rate bool, window time.Duration) string {
	var parts []string
	if f.Connections == 0 && (rate || f.RequestCount == 0) && f.RequestRate == 0 {
		parts = append(parts, strings.ToUpper(orDefault(f.Protocol, "tcp"))+" · "+trafficBytes(float64(f.BytesSent+f.BytesRecv)/max(window.Seconds(), 1))+"/s")
	} else {
		count := formatCount(f.Connections) + " conn"
		if rate {
			count = formatRate(flowVolume(f, true)) + "/s"
		}
		parts = append(parts, strings.TrimPrefix(orDefault(f.L7Protocol, "")+" · "+count, " · "))
	}
	if l := orDefaultF(f.LatencyP50Ms, f.AvgLatencyMs); l > 0 {
		parts = append(parts, formatLatency(l))
	}
	if f.ErrorCount > 0 {
		parts = append(parts, cond(rate, formatRate(orDefaultF(f.ErrorRate, float64(f.ErrorCount)))+" err/s", formatCount(f.ErrorCount)+" err"))
	}
	return strings.Join(parts, " · ")
}

func orDefaultF(a, b float64) float64 {
	if a != 0 {
		return a
	}
	return b
}

func trafficWindow(idx int) time.Duration {
	d, _ := time.ParseDuration(trafficRanges[idx])
	return d
}

// namespaceList is the sidebar's namespace list: the edges through every
// filter but the namespace one, so hiding a namespace keeps it listed.
func (v *trafficView) namespaceList() []nsCount {
	min := connThresholds[v.minIdx]
	if v.rateBased() {
		min = rateThresholds[v.minIdx]
	}
	var flows []traffic.AggregatedFlow
	for _, f := range v.data.Aggregated {
		switch {
		case v.hideSystem && (isSystemEndpoint(f.Source) || isSystemEndpoint(f.Destination)):
		case v.hideExternal && (isExternalKind(f.Source.Kind) || isExternalKind(f.Destination.Kind)):
		case flowVolume(f, v.rateBased()) < min:
		default:
			flows = append(flows, f)
		}
	}
	return trafficNamespaces(flows)
}

// focusOptions are the endpoints a focus can be put on, busiest first.
func focusOptions(flows []traffic.AggregatedFlow, rate bool) []traffic.Endpoint {
	vol := map[string]float64{}
	byID := map[string]traffic.Endpoint{}
	for _, f := range flows {
		for _, e := range []traffic.Endpoint{f.Source, f.Destination} {
			id := endpointID(e)
			byID[id] = e
			vol[id] += flowVolume(f, rate) + float64(f.BytesSent+f.BytesRecv)/1e9
		}
	}
	out := make([]traffic.Endpoint, 0, len(byID))
	for _, e := range byID {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b traffic.Endpoint) int {
		if d := vol[endpointID(b)] - vol[endpointID(a)]; d != 0 {
			return cond(d > 0, 1, -1)
		}
		return strings.Compare(endpointID(a), endpointID(b))
	})
	return out
}

// focusNeighborhood keeps the edges with an end on the focus.
func focusNeighborhood(flows []traffic.AggregatedFlow, focus string) []traffic.AggregatedFlow {
	var out []traffic.AggregatedFlow
	for _, f := range flows {
		if endpointID(f.Source) == focus || endpointID(f.Destination) == focus {
			out = append(out, f)
		}
	}
	return out
}

// trafficHotThreshold is the web's hot-path cut (TrafficView's
// hotPathThreshold): the volume of the edge at the top tenth, counted down
// from the busiest, so even a small graph has its busiest edge hot.
func trafficHotThreshold(vols []float64) float64 {
	if len(vols) == 0 {
		return 0
	}
	desc := slices.Clone(vols)
	slices.SortFunc(desc, func(a, b float64) int { return cmp.Compare(b, a) })
	return desc[max(0, len(desc)/10-1)]
}
