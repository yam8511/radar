package nativeui

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/trace"
)

// inClusterTimeout is past what the server allows a run of probe Jobs.
const inClusterTimeout = 3 * time.Minute

var reachRefresh = 5 * time.Second

// tracedKinds are what the network trace starts from.
var tracedKinds = map[string]string{
	"Service": "", "Ingress": "networking.k8s.io",
	"HTTPRoute": "gateway.networking.k8s.io", "GRPCRoute": "gateway.networking.k8s.io", "Gateway": "gateway.networking.k8s.io",
}

// reachTargets are the objects whose network path leads to this one: itself,
// or the Services in front of a workload.
func (d *detailState) reachTargets() []Ref {
	if group, ok := tracedKinds[d.item.Kind]; ok && group == d.item.Group {
		return []Ref{{Kind: d.item.Kind, Group: group, Namespace: d.namespace, Name: d.name}}
	}
	return d.relation("services")
}

type probeCapability struct {
	Allowed   bool   `json:"allowed"`
	Reason    string `json:"reason"`
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	MaxProbes int    `json:"maxProbes"`
}

type inClusterTest struct {
	Status          string `json:"status"`
	FallbackCommand string `json:"fallbackCommand"`
	Results         []any  `json:"results"`
}

// reachView is one object's network path: what is configured, read again
// every few seconds, and the last live test of it.
type reachView struct {
	targets []Ref
	target  int

	static    *trace.Trace
	staticErr error
	loading   bool
	due       time.Time

	tested    *trace.Trace // the last test's answer, with what it was run against
	testErr   error
	testing   bool
	testedAt  time.Time
	stale     bool // the cluster changed since the test
	inCluster bool // tested includes traffic from inside the cluster

	path       string
	selected   string // the route whose details show
	cap        *probeCapability
	consent    bool
	inRunning  bool
	noteTitle  string
	note       string
	noteRemedy string
	gen        int
}

func (v *reachView) ref() Ref { return v.targets[min(v.target, len(v.targets)-1)] }

// shown is the trace on screen: the test's while it still holds.
func (v *reachView) shown() *trace.Trace {
	if v.tested != nil && !v.stale {
		return v.tested
	}
	return v.static
}

func tracePath(r Ref) string { return objectPath("/trace", r.Kind, r.Namespace, r.Name) }

// pickReach changes which Service a workload's path is traced from.
func (a *App) pickReach(d *detailState, i int) {
	old := d.reach
	d.reach = &reachView{targets: old.targets, target: i, path: "/", gen: old.gen + 1}
	a.startReach(d)
}

func (a *App) startReach(d *detailState) {
	a.loadTrace(d)
	a.runReach(d)
	v, r := d.reach, d.reach.ref()
	gen := v.gen
	go func() {
		var out probeCapability
		err := a.client.do(context.Background(), http.MethodGet, tracePath(r)+"/probe-in-cluster/capability", nil, &out)
		a.post(func() {
			if a.detail != d || d.reach.gen != gen {
				return
			}
			if err != nil {
				log.Printf("[nativeui] Failed to check the in-cluster test of %s %s/%s: %v", r.Kind, r.Namespace, r.Name, err)
				return
			}
			v.cap = &out
		})
	}()
}

func (a *App) loadTrace(d *detailState) {
	v, r := d.reach, d.reach.ref()
	if v.loading {
		return
	}
	v.loading = true
	go func() {
		var out trace.Trace
		err := a.client.do(context.Background(), http.MethodGet, tracePath(r), nil, &out)
		a.post(func() {
			v.loading, v.due = false, time.Now().Add(reachRefresh)
			if a.detail != d || d.reach != v {
				return
			}
			v.staticErr = err
			if err != nil {
				log.Printf("[nativeui] Failed to trace %s %s/%s: %v", r.Kind, r.Namespace, r.Name, err)
				return
			}
			v.static = &out
			v.checkStale()
		})
	}()
}

// checkStale drops the test once the configuration it ran against changed. A
// trace Radar could not fully build proves no change.
func (v *reachView) checkStale() {
	if v.tested == nil || v.static == nil || v.stale || traceUnsure(v.static) {
		return
	}
	v.stale = traceState(v.static) != traceState(v.tested)
}

// runReach tests the path from where Radar runs and through the API server.
func (a *App) runReach(d *detailState) {
	v, r := d.reach, d.reach.ref()
	if v.testing || v.inRunning {
		return
	}
	v.testing = true
	q := url.Values{"probe": {"true"}}
	if v.path != "" && v.path != "/" {
		q.Set("path", v.path)
	}
	go func() {
		var out trace.Trace
		err := a.client.do(context.Background(), http.MethodGet, tracePath(r), q, &out)
		a.post(func() {
			v.testing = false
			if a.detail != d || d.reach != v {
				return
			}
			v.testErr = err
			if err != nil {
				log.Printf("[nativeui] Failed to test the path of %s %s/%s: %v", r.Kind, r.Namespace, r.Name, err)
				return
			}
			v.adopt(&out, false)
		})
	}()
}

func (v *reachView) adopt(t *trace.Trace, inCluster bool) {
	v.tested, v.testedAt, v.stale, v.inCluster = t, time.Now(), false, inCluster
	v.note, v.noteTitle, v.noteRemedy = "", "", ""
}

// runInCluster sends the requests from Pods inside the cluster. It creates
// Jobs, so it runs only once the user agreed to what it will send.
func (a *App) runInCluster(d *detailState) {
	v, r := d.reach, d.reach.ref()
	if v.testing || v.inRunning {
		return
	}
	v.inRunning = true
	body := map[string]string{"path": firstNonEmpty(v.path, "/")}
	go func() {
		var out struct {
			Trace *trace.Trace    `json:"trace"`
			Tests []inClusterTest `json:"inClusterTests"`
		}
		err := a.client.sendTimeout(context.Background(), inClusterTimeout, http.MethodPost, tracePath(r)+"/in-cluster", nil, body, &out)
		a.post(func() {
			v.inRunning = false
			if a.detail != d || d.reach != v {
				return
			}
			if err != nil {
				log.Printf("[nativeui] Failed to test %s %s/%s in the cluster: %v", r.Kind, r.Namespace, r.Name, err)
				v.noteTitle, v.note, v.noteRemedy = "In-cluster test couldn't run", err.Error(), ""
				return
			}
			if out.Trace != nil {
				v.adopt(out.Trace, true)
			}
			v.noteTitle, v.note, v.noteRemedy = inClusterNote(out.Tests)
		})
	}()
}

// inClusterNote says what an in-cluster run did not settle: a route that
// could not run, or one whose answer is kept as evidence only.
func inClusterNote(tests []inClusterTest) (title, text, command string) {
	folded := slices.ContainsFunc(tests, func(t inClusterTest) bool { return len(t.Results) > 0 && t.Status == "" })
	for _, t := range tests {
		if len(t.Results) == 0 && (t.Status != "" || t.FallbackCommand != "") {
			return cond(folded, "In-cluster test partially completed", "In-cluster test couldn't run"),
				firstNonEmpty(t.Status, "the in-cluster test could not run"), t.FallbackCommand
		}
	}
	for _, t := range tests {
		if len(t.Results) > 0 && t.Status != "" {
			return cond(folded, "In-cluster test: some routes updated — others kept informational", "In-cluster test ran as evidence only - route outcomes unchanged"),
				t.Status, t.FallbackCommand
		}
	}
	return "", "", ""
}

// consentLines are what the user agrees to before Pods are created.
func consentLines(t *trace.Trace, c *probeCapability, path string) (lines []string, sends bool) {
	var reqs []string
	derived, declared := map[string]bool{}, map[string]bool{}
	for _, r := range t.Routes {
		declared[r.Route] = true
		q := r.InClusterRequest
		if q == nil {
			continue
		}
		derived[r.Route] = true
		if r.Benign {
			continue
		}
		if q.Protocol == "tcp" {
			reqs = append(reqs, "TCP connection to "+firstNonEmpty(r.Target, q.Host))
			continue
		}
		at := firstNonEmpty(q.Path, "/")
		if path != "" && path != "/" {
			at = path
		}
		s := "GET " + firstNonEmpty(q.Scheme, "http") + "://" + firstNonEmpty(r.Target, q.Host) + at
		if q.Host != "" && r.Target != "" {
			s += " (Host: " + q.Host + ")"
		}
		reqs = append(reqs, s)
	}
	for _, s := range t.NotTested {
		if s.Route != "" {
			declared[s.Route] = true
		}
	}
	untested := 0
	for r := range declared {
		if !derived[r] {
			untested++
		}
	}
	if c.Cluster != "" {
		lines = append(lines, "Cluster:   "+c.Cluster)
	}
	lines = append(lines, "Namespace: "+c.Namespace)
	run := len(reqs)
	if c.MaxProbes > 0 {
		run = min(run, c.MaxProbes)
	}
	if total := len(reqs) + untested; total > 0 {
		lines = append(lines, "Declared:  "+plural(total, "path", "paths")+" on this resource")
		lines = append(lines, cond(run == 0, "Will run:  nothing — no request could be derived from these paths", "Will run:  "+plural(run, "request", "requests")+", one Pod each"))
	}
	for i, r := range reqs {
		if i == 6 {
			lines = append(lines, fmt.Sprintf("  → …and %d more", len(reqs)-i))
			break
		}
		lines = append(lines, "  → "+r)
	}
	if untested > 0 {
		lines = append(lines, "  → "+plural(untested, "path", "paths")+" with no derivable request")
	}
	if n := len(reqs) - run; n > 0 {
		lines = append(lines, fmt.Sprintf("  → %d beyond the %d-Pod limit — not tested, and re-running starts from the same first %d", n, c.MaxProbes, c.MaxProbes))
	}
	return lines, len(reqs) > 0
}

// traceUnsure is whether Radar failed to read part of what it traced.
func traceUnsure(t *trace.Trace) bool {
	if t.Verdict == trace.VerdictUnknown && t.UnknownClass == "investigate" {
		return true
	}
	return slices.ContainsFunc(slices.Concat(t.Downstream, t.Upstreams), func(h trace.Hop) bool { return h.Meta["endpointSource"] == "unknown" })
}

// traceState is the configuration behind a trace, without anything a test
// itself changes: a tested trace and an untested one of the same cluster state
// give the same text.
func traceState(t *trace.Trace) string {
	var b strings.Builder
	for _, hops := range [][]trace.Hop{t.Downstream, t.Upstreams} {
		for _, h := range hops {
			fmt.Fprintf(&b, "%s/%s/%s %s %v %v", h.Resource.Kind, h.Resource.Namespace, h.Resource.Name, h.Edge, h.Meta["ready"], h.Meta["selected"])
			var codes []string
			for _, f := range h.Findings {
				switch {
				case strings.HasPrefix(f.Code, "probe:") || f.Code == "netpol:would-deny":
				case f.Code == "svc:targetport-no-listener":
					codes = append(codes, f.Code)
				default:
					codes = append(codes, f.Code+":"+f.Severity)
				}
			}
			slices.Sort(codes)
			fmt.Fprint(&b, codes)
			if c := h.Config; c != nil {
				fmt.Fprint(&b, c.ServiceType, c.ClusterIP, c.Ports, pairs(c.Selector), c.Hostnames, c.TLSHosts, c.Rules, c.Listeners, c.Addresses)
			}
			b.WriteString("\n")
		}
		b.WriteString("#\n")
	}
	return b.String()
}

type reachProblem struct {
	tag, title, next, command string
	severity                  string
	resource                  *trace.ResourceRef
}

// reachProblems are what is wrong along the path, the deciding one first.
func reachProblems(t *trace.Trace) []reachProblem {
	var out []reachProblem
	if g := t.Diagnosis; g != nil && g.Class != trace.DiagnosisClassCoverage {
		out = append(out, reachProblem{title: g.Summary, next: g.NextAction, command: g.Command, severity: g.Severity, resource: g.CulpritResource})
	} else if g == nil {
		for _, h := range t.Downstream {
			for _, f := range h.Findings {
				if f.Severity == "critical" || f.Severity == "warning" {
					out = append(out, reachProblem{title: f.Message, next: f.Action, command: f.Command, severity: f.Severity, resource: f.Resource})
				}
			}
		}
	}
	for _, e := range t.EntryProblems {
		r := e.Resource
		out = append(out, reachProblem{tag: "ENTRY", title: r.Kind + " " + r.Name + ": " + e.Summary, next: e.Action, command: e.Command, severity: e.Severity, resource: &r})
	}
	return out
}

func outcomeText(r *trace.RouteResult) (string, Tone) {
	switch r.Outcome {
	case trace.OutcomeVerified:
		return "Verified", ToneHealthy
	case trace.OutcomeReached:
		return "Reached", ToneHealthy
	case trace.OutcomeServerError:
		return "Server error", ToneDegraded
	case trace.OutcomeUnreachable:
		if r.Benign {
			return "Not running", ToneNeutral
		}
		if r.Confidence == trace.ConfidenceIndirect {
			return "Not confirmed", ToneDegraded
		}
		return "Unreachable", ToneUnhealthy
	}
	return "Not tested", ToneNeutral
}

func vantageText(v trace.VantageResult) string {
	switch {
	case v.Path == "apiserver":
		return "via API server"
	case v.Source == "probe-job":
		return "from a Pod in the cluster"
	case v.Vantage == "in-cluster":
		return "from Radar, in the cluster"
	}
	return "from this machine"
}

// reachTone is the colour of the whole verdict.
func reachTone(t *trace.Trace) Tone {
	switch t.Verdict {
	case trace.VerdictHealthy:
		return ToneHealthy
	case trace.VerdictDegraded:
		return ToneDegraded
	case trace.VerdictBroken:
		return ToneUnhealthy
	}
	return ToneNeutral
}

// reachTested counts the live checks by how they ended.
func reachTested(t *trace.Trace) string {
	cov := t.Coverage
	if cov == nil || cov.Tested+cov.Skipped+cov.Derived == 0 {
		return "nothing tested yet"
	}
	parts := []string{fmt.Sprintf("%d got through", cov.Passed)}
	if cov.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", cov.Failed))
	}
	if cov.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d couldn't be tried", cov.Skipped))
	}
	if cov.Derived > 0 {
		parts = append(parts, fmt.Sprintf("%d broken without testing", cov.Derived))
	}
	return strings.Join(parts, " · ")
}
