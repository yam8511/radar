package nativeui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// The web's capacity refetch cadence: every 30 s, every 2.5 s while the
// server says it is still syncing, and never on a page the user paged to,
// where polling would race membership changes and yank them back to page 1.
const (
	capPoolRefresh = 30 * time.Second
	capPoolSyncing = 2500 * time.Millisecond
	capPoolNever   = 1000 * time.Hour

	capPoolMembersLimit = 50
	capDemandLimit      = 25
)

// Pool sections, as the web names them in its routes.
const (
	capPoolSummary       = "summary"
	capPoolWorkloads     = "workloads"
	capPoolMembers       = "members"
	capPoolConfiguration = "configuration"
)

var capPoolSections = []struct{ id, label string }{
	{capPoolSummary, "Summary"},
	{capPoolWorkloads, "Workloads"},
	{capPoolMembers, "Nodes & claims"},
	{capPoolConfiguration, "Configuration"},
}

// capDemandQuery is what Demand asks for: the web keeps it in the URL.
type capDemandQuery struct {
	State, Pool, Owner, Pod, Cursor string
}

func (q capDemandQuery) key() string {
	return strings.Join([]string{q.State, q.Pool, q.Owner, q.Pod}, "\x00")
}

func (c *Client) CapacityDemandPage(ctx context.Context, q capDemandQuery) (capacityapi.DemandResponse, error) {
	v := url.Values{"limit": {fmt.Sprint(capDemandLimit)}}
	for k, s := range map[string]string{"cursor": q.Cursor, "state": q.State, "pool": q.Pool, "owner": q.Owner, "pod": q.Pod} {
		if s != "" {
			v.Set(k, s)
		}
	}
	return c.CapacityDemandQuery(ctx, v)
}

// capPaged is one keyset-paged read: the page shown, the cursors behind it,
// and the page kept on screen while a stale cursor is replaced by page 1.
type capPaged[T any] struct {
	key       string
	cursor    string
	history   []string
	read      loaded[T]
	at        time.Time
	due       map[string]time.Time
	retained  *T
	recovered bool
}

// reset starts over at page 1 for another key, dropping any read in flight.
func (p *capPaged[T]) reset(key string) {
	p.key, p.cursor, p.history, p.retained, p.recovered = key, "", nil, nil, false
	p.read = loaded[T]{gen: p.read.gen + 1}
	p.due = nil
}

// moveTo shows another page; the current one stays visible until it comes.
func (p *capPaged[T]) moveTo(cursor string, history []string) {
	if p.read.ok {
		d := p.read.data
		p.retained = &d
	}
	p.cursor, p.history, p.recovered = cursor, history, false
	p.read.gen++
	p.read.loading, p.read.err = false, nil
	p.due = nil
}

func (p *capPaged[T]) next(cursor string) {
	p.moveTo(cursor, append(append([]string{}, p.history...), p.cursor))
}

func (p *capPaged[T]) back() {
	if len(p.history) == 0 {
		return
	}
	p.moveTo(p.history[len(p.history)-1], p.history[:len(p.history)-1])
}

// page is the response to draw: the read's, or the retained one while a
// recovery or a page change is under way.
func (p *capPaged[T]) page() (T, bool) {
	if p.read.ok {
		return p.read.data, true
	}
	if p.retained != nil {
		return *p.retained, true
	}
	var zero T
	return zero, false
}

func capNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// poll reads the page when its turn comes. A cursor the server no longer
// knows sends the reader back to page 1 with the old page kept on screen.
func capPagedPoll[T any](a *App, p *capPaged[T], syncing func(T) bool, read func(context.Context, string) (T, error)) {
	if p.due == nil {
		p.due = map[string]time.Time{}
	}
	interval := capPoolRefresh
	switch {
	case p.cursor != "":
		interval = capPoolNever
	case p.read.ok && syncing(p.read.data):
		interval = capPoolSyncing
	}
	cursor := p.cursor
	pollRead(a, p.due, "page", &p.read, interval, func(ctx context.Context) (T, error) { return read(ctx, cursor) }, func() {
		if p.read.err == nil {
			p.at = time.Now()
			if cursor == p.cursor && p.cursor == "" {
				p.retained = nil
			}
			return
		}
		if cursor != "" && capCursorInvalid(p.read.err) {
			if p.read.ok {
				d := p.read.data
				p.retained = &d
			}
			p.cursor, p.history, p.recovered = "", nil, true
			p.read.ok, p.read.err = false, nil
			p.due = nil
		}
	})
}

// capPoolState is what the Pool page and Demand keep beyond the frame's
// fields: the frame holds it as capacityView.pd.
type capPoolState struct {
	context string

	pool       string
	detailDue  map[string]time.Time
	detailAt   time.Time
	members    map[capacityapi.MemberType]*capPaged[capacityapi.MemberListResponse]
	conditions bool

	demand   capPaged[capacityapi.DemandResponse]
	owner    string
	pod      string
	expanded map[string]bool
	evalOpen map[string]bool

	poolSel    *capPoolSelector
	poolSelFor string
}

// capB is this window's Pool and Demand state, started over for another
// cluster.
func (a *App) capB() *capPoolState {
	v := a.capacity
	s, _ := v.pd.(*capPoolState)
	if s == nil || s.context != a.context {
		s = &capPoolState{context: a.context}
		v.pd = s
	}
	return s
}

// --- Coverage, in the web's words

func capPoolStale(c *capacityapi.SourceCoverage) bool {
	return c != nil && c.ReasonCode == "node_metrics_stale"
}

func capPoolMissingUsage(c *capacityapi.SourceCoverage) string {
	switch {
	case capPoolStale(c):
		return "The retained node metrics are stale and this pool has no sample"
	case c != nil && c.Status == capacityapi.CoverageAvailable:
		return "No live node samples were reported for this pool"
	case c != nil && c.Status == capacityapi.CoveragePartial && c.Reason == "":
		return "No live sample was present in the partially observed nodes"
	}
	return capCoverageMessage(c, "Live usage")
}

// capPoolTitle is the web's observationTitle: what a value is, how sure,
// from where and when.
func capPoolTitle(o *capacityapi.QuantityObservation, definition string) string {
	var parts []string
	if definition != "" {
		parts = append(parts, definition)
	}
	parts = append(parts, capCertaintyValueLabel(o.Certainty)+".")
	if len(o.Sources) > 0 {
		parts = append(parts, "Source: "+strings.Join(o.Sources, " + ")+".")
	}
	parts = append(parts, "Observed "+capTimestamp(o.AsOf)+".")
	return strings.Join(parts, " ")
}

// --- The ledger

type capPoolColumn struct {
	key, header, tip string
}

var capPoolLedgerColumns = []capPoolColumn{
	{"configuredLimit", "Configured limit", "Declared ceiling on total provisioned capacity (spec.limits)"},
	{"provisioned", "Provisioned", "Capacity Karpenter has committed for this pool (status.resources) — includes claims still launching"},
	{"inFlightCapacity", "In flight", "Capacity of claims launched but not yet registered. Already counted inside Provisioned — shown separately to expose the launching share, not to be added on top"},
	{"limitHeadroom", "Limit headroom", "Configured limit minus provisioned — Karpenter's actual provisioning gate (in-flight claims are already inside provisioned)"},
	{"allocatable", "Node allocatable", "What kubelets offer the scheduler after reservations"},
	{"scheduledRequests", "Scheduled requests", "Sum of scheduled pod requests on this pool's nodes"},
	{"aggregateUnallocatedRequests", "Unallocated ⚠", "Allocatable minus requests, summed across nodes. NOT bin-packed."},
	{"usage", "Actual usage", "Point-in-time usage from metrics — efficiency signal, never scheduler headroom"},
}

func capPoolLedgerObservation(l capacityapi.CapacityLedger, key string) *capacityapi.QuantityObservation {
	switch key {
	case "configuredLimit":
		return l.ConfiguredLimit
	case "provisioned":
		return l.Provisioned
	case "inFlightCapacity":
		return l.InFlightCapacity
	case "limitHeadroom":
		return l.LimitHeadroom
	case "allocatable":
		return l.Allocatable
	case "scheduledRequests":
		return l.ScheduledRequests
	case "aggregateUnallocatedRequests":
		return l.AggregateUnallocatedRequests
	}
	return nil
}

// capPoolLedgerKeys are the resources any ledger column names, in the web's
// resource order.
func capPoolLedgerKeys(l capacityapi.CapacityLedger) []string {
	seen := map[string]bool{}
	for _, o := range []*capacityapi.QuantityObservation{l.Allocatable, l.Provisioned, l.ConfiguredLimit, l.ScheduledRequests, l.AggregateUnallocatedRequests, l.InFlightCapacity} {
		if o != nil {
			for r := range o.Resources {
				seen[r] = true
			}
		}
	}
	if l.ActualUsage != nil {
		for _, u := range l.ActualUsage.Utilization {
			seen[u.Resource] = true
		}
	}
	keys := make([]string, 0, len(seen))
	for r := range seen {
		keys = append(keys, r)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, rj := resourceRank(keys[i]), resourceRank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	return keys
}

// capPoolCell is one ledger cell: the value, its certainty when it is not
// exact, and what it means on hover. A muted cell is a stand-in, never a
// number.
type capPoolCell struct {
	text, tip, after string
	cert             capacityapi.Certainty
	muted            bool
}

func capPoolValue(o *capacityapi.QuantityObservation, r, prefix string) capPoolCell {
	if o == nil {
		return capPoolCell{text: "—", muted: true}
	}
	raw, ok := o.Resources[r]
	if !ok {
		return capPoolCell{text: "—", muted: true}
	}
	cell := capPoolCell{text: prefix + capFormatQuantity(r, raw), tip: capPoolTitle(o, "")}
	if o.Certainty != capacityapi.CertaintyExact {
		cell.cert = o.Certainty
	}
	return cell
}

// capPoolLedgerCell is the web's LedgerCell: each stand-in says why the value
// is missing, so nothing unobserved reads as zero.
func capPoolLedgerCell(key string, l capacityapi.CapacityLedger, r string, denied bool, cov capacityapi.CoverageBySource) capPoolCell {
	muted := func(text, tip string) capPoolCell { return capPoolCell{text: text, tip: tip, muted: true} }
	switch key {
	case "usage":
		u := l.ActualUsage
		var entry *capacityapi.ResourceUtilization
		if u != nil {
			for i := range u.Utilization {
				if u.Utilization[i].Resource == r {
					entry = &u.Utilization[i]
					break
				}
			}
		}
		if u == nil || entry == nil {
			metrics := capCov(cov, capacityapi.CoverageNodeMetrics)
			switch {
			case capCovDenied(metrics):
				return muted("Unavailable", "Metrics access denied — usage cannot be computed. This is not zero.")
			case !capCovObserved(metrics):
				return muted("Not observed", "")
			}
			return muted("No samples", "")
		}
		subset := u.CoveredNodes < u.TotalNodes
		cell := capPoolCell{text: capFormatQuantity(r, entry.Usage), tip: capPoolTitle(&u.Quantity, "")}
		if subset {
			cell.tip = fmt.Sprintf("%s — only %d of %d nodes had samples; the percentage covers the sampled nodes' allocatable, not the whole pool.",
				cell.tip, u.CoveredNodes, u.TotalNodes)
		}
		if u.Quantity.Certainty != capacityapi.CertaintyExact {
			cell.cert = u.Quantity.Certainty
		}
		cell.after = fmt.Sprintf("(%d%%", int(math.Round(entry.Percent)))
		if subset {
			cell.after += fmt.Sprintf(" of %d/%d sampled", u.CoveredNodes, u.TotalNodes)
		}
		cell.after += ")"
		return cell
	case "configuredLimit":
		o := l.ConfiguredLimit
		if o == nil || !capPoolHasResource(o, r) {
			return muted("No limit", "No configured ceiling on this dimension. Not unlimited — provider quota and availability remain external constraints.")
		}
		return capPoolValue(o, r, "")
	case "inFlightCapacity":
		o := l.InFlightCapacity
		if o == nil || !capPoolHasResource(o, r) {
			if !capCovObserved(capCov(cov, capacityapi.CoverageNodeClaims)) {
				return muted("Unknown", "NodeClaims were not observed — in-flight capacity is unknown, not zero.")
			}
			if o != nil && o.Certainty == capacityapi.CertaintyUnknown {
				return muted("In flight — unknown", "Claims are launching but none report capacity yet — the in-flight quantity is unknown, not zero.")
			}
			return muted("—", "No capacity currently in flight")
		}
		return capPoolValue(o, r, "+")
	case "limitHeadroom":
		o := l.LimitHeadroom
		if o == nil || !capPoolHasResource(o, r) {
			return muted("—", "Headroom is undefined without a configured limit")
		}
		return capPoolValue(o, r, "")
	}
	podDerived := key == "scheduledRequests" || key == "aggregateUnallocatedRequests"
	if podDerived && denied {
		return muted("Unavailable", "Pod access denied — cannot be computed. This is not zero.")
	}
	if podDerived && !capCovObserved(capCov(cov, capacityapi.CoveragePods)) {
		return muted("Not observed", "Pods were not observed — this value cannot be computed. This is not zero.")
	}
	if (key == "allocatable" || key == "aggregateUnallocatedRequests") && !capCovObserved(capCov(cov, capacityapi.CoverageNodes)) {
		return muted("Unavailable", "Nodes were not observed — this value cannot be computed. This is not zero.")
	}
	return capPoolValue(capPoolLedgerObservation(l, key), r, "")
}

func capPoolHasResource(o *capacityapi.QuantityObservation, r string) bool {
	_, ok := o.Resources[r]
	return ok
}

// capPoolScheduledPods is the web's ScheduledPodCount: a pod-derived count
// under namespace-scoped coverage is a floor, so it never shows bare.
func capPoolScheduledPods(count *int, denied bool, cov *capacityapi.SourceCoverage) (text, tip string) {
	switch {
	case denied:
		return "Unknown — Pod access denied", ""
	case count == nil:
		return "—", ""
	case !capCovLowerBound(cov):
		return fmt.Sprint(*count), ""
	}
	return fmt.Sprintf("≥ %d", *count), capCoverageMessage(cov, "Scheduled pod count")
}

// capPoolCascadeEcho: a NodePool-not-ready row whose stated reason is the
// NodeClass issue shown beside it adds nothing, so the cascade collapses to
// its root. A pool unready for any other reason keeps its row.
func capPoolCascadeEcho(issue issuesapi.Issue, all []issuesapi.Issue) bool {
	if issue.Reason != "NodePoolNotReady" || !strings.Contains(issue.Message, "NodeClassReady") {
		return false
	}
	for _, o := range all {
		if o.Reason == "NodeClassNotReady" {
			return true
		}
	}
	return false
}

func capPoolVisibleIssues(all []issuesapi.Issue) []issuesapi.Issue {
	var out []issuesapi.Issue
	for _, is := range all {
		if !capPoolCascadeEcho(is, all) {
			out = append(out, is)
		}
	}
	return out
}

// Issue reasons whose durable evidence is the pool's provision episodes.
var capPoolProvisionReasons = map[string]bool{
	"NodePoolNodeRegistrationUnhealthy": true,
	"NodeClaimProvisioningFailed":       true,
}

// capPoolConditionSummary is the web's conditionSummary: the first failing
// condition, else the first unknown, else the first true one.
func capPoolConditionSummary(cs []capacityapi.Condition) string {
	if len(cs) == 0 {
		return "No conditions reported"
	}
	pick := func(s capacityapi.ConditionStatus) *capacityapi.Condition {
		for i := range cs {
			if cs[i].Status == s {
				return &cs[i]
			}
		}
		return nil
	}
	sel := pick(capacityapi.ConditionFalse)
	if sel == nil {
		sel = pick(capacityapi.ConditionUnknown)
	}
	if sel == nil {
		sel = pick(capacityapi.ConditionTrue)
	}
	if sel == nil {
		sel = &cs[0]
	}
	return sel.Type + ": " + orDefault(sel.Reason, string(sel.Status))
}

func capPoolTaint(t capacityapi.Taint) string {
	if t.Value != "" {
		return t.Key + "=" + t.Value + ":" + t.Effect
	}
	return t.Key + ":" + t.Effect
}

func capPoolMemberSource(t capacityapi.MemberType) capacityapi.CoverageSource {
	switch t {
	case capacityapi.MemberNode:
		return capacityapi.CoverageNodes
	case capacityapi.MemberClaim:
		return capacityapi.CoverageNodeClaims
	}
	return capacityapi.CoverageWorkloads
}

// --- Demand

// capDemandVerdict is the web's demandGroupVerdict: one line for the case
// where every evaluated pool ruled the group out, headlined by the leading
// reason most of them share. Anything short of that, a pool Radar could not
// evaluate included, keeps the neutral counts: declared compatibility is no
// scheduling guarantee, and a verdict must not claim past its evidence.
func capDemandVerdict(g capacityapi.DemandGroup) (explanation string, predicateCount, poolCount int, ok bool) {
	counts := g.PoolEvaluationCounts
	if counts.DeclaredCompatible > 0 || counts.Incompatible == 0 || counts.Unknown > 0 {
		return "", 0, 0, false
	}
	type entry struct {
		count       int
		explanation string
	}
	var order []string
	by := map[string]*entry{}
	for _, e := range g.PoolEvaluations {
		if e.Result != capacityapi.PoolIncompatible || len(e.Evidence) == 0 {
			continue
		}
		lead := e.Evidence[0]
		if x := by[lead.Predicate]; x != nil {
			x.count++
			continue
		}
		by[lead.Predicate] = &entry{1, lead.Explanation}
		order = append(order, lead.Predicate)
	}
	var best *entry
	for _, p := range order {
		if best == nil || by[p].count > best.count {
			best = by[p]
		}
	}
	if best == nil || best.explanation == "" {
		return "", 0, 0, false
	}
	return best.explanation, best.count, counts.Incompatible, true
}

// capDemandSignature says what binds a group's pods together; the
// fingerprint identifies the group but tells an operator nothing.
func capDemandSignature(s capacityapi.SchedulingSignature) string {
	parts := []string{"identical per-pod requests"}
	cons, tols := s.ConstraintsMeta.Total, s.TolerationsMeta.Total
	if cons > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", cons, cond(cons == 1, "selector", "selectors")))
	}
	if tols > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", tols, cond(tols == 1, "toleration", "tolerations")))
	}
	if cons == 0 && tols == 0 {
		parts = append(parts, "no selectors or tolerations")
	}
	return "Grouped by " + strings.Join(parts, " · ")
}

// capDemandOwnerName is the owner filter's name: everything after the
// namespace, "ns/Kind/name" read as "Kind name".
func capDemandOwnerName(owner string) string {
	parts := strings.Split(owner, "/")
	if len(parts) < 2 {
		return ""
	}
	return strings.Join(parts[1:], " ")
}

func capDemandPodLabel(pod string) string {
	name := pod
	if parts := strings.Split(pod, "/"); len(parts) > 1 {
		name = parts[1]
	}
	return "pod " + name + "'s workload"
}

// capDemandHeader is the count after "Pending pods grouped by scheduling
// signature". Under a workload filter the fleet-wide rollup would imply that
// many pods exist for it, so the counts stay page-local there.
func capDemandHeader(d capacityapi.DemandResponse, state capacityapi.DemandState, subjectScoped bool) string {
	pagePods := 0
	for _, g := range d.Items {
		pagePods += g.PodCount
	}
	pageGroups := len(d.Items)
	noun := "pending pods"
	if state != "" {
		noun = strings.ToLower(demandStateLabel(state)) + " pods"
	}
	nounFor := func(n int) string {
		if n == 1 {
			return strings.TrimSuffix(noun, "pods") + "pod"
		}
		return noun
	}
	if subjectScoped {
		if pagePods == 0 && pageGroups == 0 {
			return ""
		}
		more := cond(d.Page.HasMore, "+", "")
		return fmt.Sprintf("%d%s %s in %d%s %s for this workload", pagePods, more, nounFor(pagePods), pageGroups, more, cond(pageGroups == 1, "group", "groups"))
	}
	if d.Summary == nil {
		return ""
	}
	denom, ok := d.Summary.Total, true
	if state != "" {
		denom, ok = d.Summary.ByState[state]
	}
	if !ok {
		return ""
	}
	if denom.PodCount == pagePods && denom.GroupCount == pageGroups {
		return fmt.Sprintf("%d %s in %d %s", denom.PodCount, nounFor(denom.PodCount), denom.GroupCount, cond(denom.GroupCount == 1, "group", "groups"))
	}
	return fmt.Sprintf("showing %d of %d %s in %d of %d groups", pagePods, denom.PodCount, nounFor(denom.PodCount), pageGroups, denom.GroupCount)
}

// capDemandKueueCertainty is the web's kueueCoverageCertainty.
func capDemandKueueCertainty(k *capacityapi.KueueAdmissionDemandSummary) capacityapi.Certainty {
	if k.Certainty != "" {
		return k.Certainty
	}
	c := k.WorkloadsCoverage
	if c == nil {
		return capacityapi.CertaintyUnknown
	}
	if c.Status == "complete" && c.Scope.Type == "all_namespaces" && len(c.NarrowedBy) == 0 {
		return capacityapi.CertaintyExact
	}
	return capacityapi.CertaintyLowerBound
}

// capDemandKueueNotice is the web's Kueue notice on Demand: the sentence, and
// whether it links to the Overview's Kueue card. Empty means no notice.
func capDemandKueueNotice(k *capacityapi.KueueAdmissionDemandSummary, subjectScoped bool) (text string, link bool) {
	if k == nil {
		return "", false
	}
	if k.WorkloadsError != nil {
		return "Kueue Workloads awaiting admission could not be read (" + k.WorkloadsError.Error + "). Suspended Kueue Workloads (Jobs, JobSets, etc.) create no Pods until admitted and do not appear in Pending pods; Pod-based Kueue Workloads appear under “Held by scheduling gate”.", false
	}
	cert := capDemandKueueCertainty(k)
	lead := cond(subjectScoped, "Cluster-wide: ", "")
	if k.AwaitingCount != nil && *k.AwaitingCount > 0 {
		n := *k.AwaitingCount
		atLeast := ""
		if cert == capacityapi.CertaintyLowerBound {
			atLeast = cond(subjectScoped, "at least ", "At least ")
		}
		return fmt.Sprintf("%s%s%d %s awaiting Kueue admission (suspended Workloads create no Pods until admitted; Pod-based Kueue Workloads appear here under “Held by scheduling gate”).",
			lead, atLeast, n, cond(n == 1, "Workload is", "Workloads are")), true
	}
	if k.AwaitingCount != nil && *k.AwaitingCount == 0 && cert == capacityapi.CertaintyLowerBound {
		return lead + "No Kueue Workloads awaiting admission observed in readable namespaces — Workloads in unread namespaces are not visible here and do not appear in Pending pods.", true
	}
	return "", false
}

var capDemandStatePills = []struct {
	state capacityapi.DemandState
	label string
}{
	{"", "All states"},
	{capacityapi.DemandWaitingForScheduler, "Waiting for scheduler"},
	{capacityapi.DemandHeld, "Held by scheduling gate"},
	{capacityapi.DemandAwaitingCapacity, "Awaiting capacity"},
	{capacityapi.DemandBlocked, "Blocked"},
	{capacityapi.DemandUnknown, "Unknown"},
}

// capDemandValidState is the web's reading of ?state=: anything else is no
// filter.
func capDemandValidState(s string) capacityapi.DemandState {
	for _, p := range capDemandStatePills[1:] {
		if string(p.state) == s {
			return p.state
		}
	}
	return ""
}

// capPodAwaitsScheduling is the web's podDemandGate: Demand admits only pods
// the scheduler has not placed, so a Pending pod that already holds a node
// (ContainerCreating, ImagePullBackOff) must not be offered a link to it.
func capPodAwaitsScheduling(phase, nodeName string) bool {
	return phase == "Pending" && nodeName == ""
}
