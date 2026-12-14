package nativeui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/prometheus"
	"github.com/skyhook-io/radar/pkg/rightsizing"
)

type promStatus struct {
	Available   bool   `json:"available"`
	Connected   bool   `json:"connected"`
	Discovering bool   `json:"discovering"`
	Error       string `json:"error,omitempty"`
}

func (c *Client) PrometheusStatus(ctx context.Context) (promStatus, error) {
	var out promStatus
	err := c.do(ctx, http.MethodGet, "/prometheus/status", nil, &out)
	return out, err
}

// RightsizingScan reads the scope's latest scan (nil when there is none),
// starts a new one, or stops one by id.
func (c *Client) RightsizingScan(ctx context.Context, method string, nss []string, id string) (*prometheus.RightsizingScanResponse, error) {
	path := "/prometheus/rightsizing/scan"
	var v url.Values
	if id != "" {
		path += "/" + url.PathEscape(id)
	} else if len(nss) > 0 {
		v = url.Values{"namespaces": {strings.Join(nss, ",")}}
	}
	var out *prometheus.RightsizingScanResponse
	err := c.do(ctx, method, path, v, &out)
	return out, err
}

// rightsizingView is the Cost page's Rightsizing tab.
type rightsizingView struct {
	status    *promStatus
	statusErr error
	scan      *prometheus.RightsizingScanResponse
	previous  *prometheus.RightsizingScanResponse // the last scan with results, shown while a new one starts
	loaded    bool
	loading   bool
	readErr   error // reading the scan's status failed
	actErr    error // starting or stopping it failed
	starting  bool
	stopping  bool
	scope     string
	gen       int
	polling   bool
	class     string
	search    string
	kind      string
	namespace string
	allSystem bool
	open      string
	limit     int
	notesOpen bool
}

const rightsizingPage = 50

func newRightsizingView() *rightsizingView {
	return &rightsizingView{class: "actions", limit: rightsizingPage}
}

func (a *App) loadRightsizing() {
	v := a.rs
	nss := a.selectedNamespaces()
	scope := a.context + "\x00" + strings.Join(slices.Sorted(slices.Values(nss)), ",")
	if scope != v.scope {
		*v = rightsizingView{class: v.class, limit: rightsizingPage, status: v.status, scope: scope}
	}
	v.gen++
	gen := v.gen
	v.loading = true
	go func() {
		ctx := context.Background()
		st, serr := a.client.PrometheusStatus(ctx)
		var scan *prometheus.RightsizingScanResponse
		var err error
		if serr == nil && st.Connected {
			scan, err = a.client.RightsizingScan(ctx, http.MethodGet, nss, "")
		}
		a.post(func() {
			if gen != v.gen {
				return
			}
			v.loading = false
			v.status, v.statusErr = &st, serr
			if serr != nil {
				if IsContextChanged(serr) {
					a.refreshCluster()
				}
				return
			}
			if !st.Connected {
				if st.Discovering {
					a.pollRightsizing(2 * time.Second)
				}
				return
			}
			if err != nil {
				var ae *APIError
				if errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusNotFound || ae.Status == http.StatusConflict) {
					// No scan this user can see in this scope: start fresh.
					v.scan, v.previous, v.readErr, v.loaded = nil, nil, nil, true
					return
				}
				v.readErr = err
				return
			}
			v.readErr, v.loaded = nil, true
			a.setScan(scan)
		})
	}()
}

func (a *App) setScan(scan *prometheus.RightsizingScanResponse) {
	v := a.rs
	v.scan = scan
	if scan == nil {
		v.previous = nil
	} else if scan.Coverage.WorkloadsEvaluated > 0 {
		v.previous = scan
	}
	if scan != nil && scan.ScanStatus == "running" {
		a.pollRightsizing(time.Duration(max(scan.PollAfterSeconds, 5)) * time.Second)
	}
}

func (a *App) pollRightsizing(after time.Duration) {
	v := a.rs
	if v.polling {
		return
	}
	v.polling = true
	time.AfterFunc(after, func() {
		a.post(func() {
			v.polling = false
			if a.page == pageCost && a.costTab == 1 {
				a.loadRightsizing()
			}
		})
	})
}

func (a *App) runRightsizingScan() {
	v := a.rs
	nss := a.selectedNamespaces()
	v.starting, v.actErr = true, nil
	v.open = ""
	gen := v.gen
	go func() {
		scan, err := a.client.RightsizingScan(context.Background(), http.MethodPost, nss, "")
		a.post(func() {
			v.starting = false
			if err != nil {
				v.actErr = err
				// A lost answer may still have started a scan: read it again.
				a.loadRightsizing()
				return
			}
			if gen == v.gen {
				v.loaded = true
				a.setScan(scan)
			}
		})
	}()
}

func (a *App) stopRightsizingScan() {
	v := a.rs
	if v.scan == nil || v.scan.ScanStatus != "running" || v.starting {
		return
	}
	id := v.scan.ScanID
	v.stopping, v.actErr = true, nil
	go func() {
		scan, err := a.client.RightsizingScan(context.Background(), http.MethodDelete, nil, id)
		a.post(func() {
			v.stopping = false
			if err != nil {
				v.actErr = err
				return
			}
			a.setScan(scan)
		})
	}()
}

// shown is the scan the page draws: the previous results while a new scan
// has evaluated nothing yet.
func (v *rightsizingView) shown() *prometheus.RightsizingScanResponse {
	if v.scan != nil && v.scan.ScanStatus == "running" && v.scan.Coverage.WorkloadsEvaluated == 0 && v.previous != nil {
		return v.previous
	}
	return v.scan
}

func (v *rightsizingView) pending() bool {
	return v.starting || (v.scan != nil && v.scan.ScanStatus == "running")
}

// rsRow is one container of a scanned workload: the web UI's
// RightsizingResultRow (packages/k8s-ui/src/components/rightsizing).
type rsRow struct {
	id, kind, namespace, name, container string
	replicas                             int
	scaledToZero, system                 bool
	cpu, memory                          *rightsizing.Row
	class                                string
	impact                               rsImpact
	review                               map[string]string
}

type rsImpact struct {
	replicas             int
	cpuChange, memChange float64
}

var rsClassRank = map[string]int{"increase": 1, "reduction": 2, "review": 3, "need_data": 4, "in_range": 5}

const (
	minCPUReductionMilli = 50
	minMemoryReduction   = 64 * 1024 * 1024
)

func materialReduction(i rsImpact) bool {
	return math.Round(-i.cpuChange*1000) >= minCPUReductionMilli || -i.memChange >= minMemoryReduction
}

func isSizingSystemNamespace(ns string) bool {
	return ns == "kube-system" || ns == "kube-public" || ns == "kube-node-lease" || strings.HasPrefix(ns, "gke-managed-")
}

func flattenScan(scan *prometheus.RightsizingScanResponse) []rsRow {
	var out []rsRow
	if scan == nil {
		return nil
	}
	for _, w := range scan.Workloads {
		var order []string
		by := map[string][]rightsizing.Row{}
		for _, r := range w.Rows {
			if _, ok := by[r.Container]; !ok {
				order = append(order, r.Container)
			}
			by[r.Container] = append(by[r.Container], r)
		}
		for _, container := range order {
			rows := by[container]
			row := rsRow{id: strings.Join([]string{w.Kind, w.Namespace, w.Name, container}, "/"), kind: w.Kind, namespace: w.Namespace, name: w.Name,
				container: container, replicas: w.Replicas, scaledToZero: w.ScaledToZero, system: isSizingSystemNamespace(w.Namespace), review: map[string]string{}}
			for i := range rows {
				r := &rows[i]
				switch r.Resource {
				case "cpu":
					row.cpu = r
				case "memory":
					row.memory = r
				}
				if r.Decision.Status == rightsizing.DecisionReview {
					row.review[r.Resource] = explainReasons(rowReviewReasons(r, r.Decision.Reasons), r.Resource)
				}
			}
			row.class = classifyRows(rows, w.Replicas, w.ScaledToZero)
			row.impact = calculateImpact(rows, w.Replicas)
			out = append(out, row)
		}
	}
	slices.SortStableFunc(out, func(a, b rsRow) int {
		return cmp.Or(cmp.Compare(scanPriority(a), scanPriority(b)), cmp.Compare(impactScore(b), impactScore(a)),
			strings.Compare(a.namespace, b.namespace), strings.Compare(a.name, b.name), strings.Compare(a.container, b.container))
	})
	return out
}

func classifyRows(rows []rightsizing.Row, replicas int, scaledToZero bool) string {
	var evidenced []rightsizing.Row
	for _, r := range rows {
		if r.QueryError == "" && r.Fit != rightsizing.FitInsufficientHistory {
			evidenced = append(evidenced, r)
		}
	}
	switch {
	case len(evidenced) == 0:
		return "need_data"
	case scaledToZero:
		return "review"
	}
	for _, r := range evidenced {
		if (r.Fit == rightsizing.FitUnderRequested || r.Fit == rightsizing.FitMissingRequest) && r.RecommendedReq != nil &&
			(r.Decision.Status == "" || r.Decision.Status == rightsizing.DecisionActionable) {
			return "increase"
		}
	}
	for i := range evidenced {
		if needsManualReview(&evidenced[i]) {
			return "review"
		}
	}
	if materialReduction(calculateImpact(evidenced, replicas)) {
		return "reduction"
	}
	if len(evidenced) == len(rows) {
		return "in_range"
	}
	return "need_data"
}

func isReductionRow(r *rightsizing.Row) bool {
	return r.RecommendedRequestValue != nil && r.CurrentRequestValue != nil && *r.RecommendedRequestValue < *r.CurrentRequestValue
}

func needsManualReview(r *rightsizing.Row) bool {
	if r.Decision.Status != "" {
		return r.Decision.Status == rightsizing.DecisionReview
	}
	return r.HPAManaged || needsSafetyReview(r) || (isReductionRow(r) && r.Bursty) ||
		r.RecommendationReason == "hpa_evidence_unavailable" || r.RecommendationReason == "oom_evidence_unavailable" ||
		r.Fit == rightsizing.FitPodLevelRequest
}

func needsSafetyReview(r *rightsizing.Row) bool {
	if r.Decision.Status != "" {
		return slices.ContainsFunc(r.Decision.Reasons, func(s string) bool {
			return s == "current_pod_oom" || s == "oom_in_window" || s == "limit_conflict" || s == "throttled_reduction"
		})
	}
	return r.CurrentPodOOM || r.WindowOOMEvidence || r.LimitConflict || (isReductionRow(r) && r.ThrottleRatio != nil && *r.ThrottleRatio >= 0.1)
}

func isReviewedIncrease(r *rightsizing.Row) bool {
	return r != nil && r.Decision.Status == rightsizing.DecisionReview && r.RecommendedReq != nil &&
		(r.Fit == rightsizing.FitUnderRequested || r.Fit == rightsizing.FitMissingRequest)
}

func scanPriority(row rsRow) int {
	if !row.scaledToZero {
		for _, r := range []*rightsizing.Row{row.cpu, row.memory} {
			if r != nil && r.QueryError == "" && r.Fit != rightsizing.FitInsufficientHistory && needsSafetyReview(r) {
				return 0
			}
		}
		if isReviewedIncrease(row.cpu) || isReviewedIncrease(row.memory) {
			return rsClassRank["increase"]
		}
	}
	return rsClassRank[row.class]
}

func calculateImpact(rows []rightsizing.Row, replicas int) rsImpact {
	n := max(replicas, 0)
	out := rsImpact{replicas: n}
	for i := range rows {
		r := &rows[i]
		if r.RecommendedRequestValue == nil {
			continue
		}
		if r.Decision.Status != "" && r.Decision.Status != rightsizing.DecisionActionable || r.Decision.Status == "" && needsManualReview(r) {
			continue
		}
		cur := 0.0
		if r.CurrentRequestValue != nil {
			cur = *r.CurrentRequestValue
		}
		change := (*r.RecommendedRequestValue - cur) * float64(n)
		if r.Resource == "cpu" {
			out.cpuChange += change
		} else {
			out.memChange += change
		}
	}
	return out
}

func impactScore(row rsRow) float64 {
	return math.Max(math.Abs(row.impact.cpuChange*1000)/minCPUReductionMilli, math.Abs(row.impact.memChange)/minMemoryReduction)
}

func matchesClass(row rsRow, filter string) bool {
	switch {
	case filter == "all" || row.class == filter:
		return true
	case filter == "actions":
		return row.class == "increase" || row.class == "reduction" || row.class == "review"
	case filter == "increase":
		return !row.scaledToZero && (isReviewedIncrease(row.cpu) || isReviewedIncrease(row.memory))
	case filter == "reduction":
		return materialReduction(row.impact)
	case filter == "review":
		if row.review["cpu"] != "" || row.review["memory"] != "" {
			return true
		}
		for _, r := range []*rightsizing.Row{row.cpu, row.memory} {
			if r != nil && r.QueryError == "" && r.Fit != rightsizing.FitInsufficientHistory && needsManualReview(r) {
				return true
			}
		}
	}
	return false
}

func (v *rightsizingView) matchesIdentity(row rsRow) bool {
	if v.kind != "" && row.kind != v.kind || v.namespace != "" && row.namespace != v.namespace {
		return false
	}
	q := strings.ToLower(strings.TrimSpace(v.search))
	if q == "" {
		return true
	}
	fields := []string{strings.ToLower(row.namespace), strings.ToLower(row.name), strings.ToLower(row.container), strings.ToLower(row.kind)}
	for _, word := range strings.FieldsFunc(q, func(r rune) bool { return r == ' ' || r == '/' || r == '\t' }) {
		if !slices.ContainsFunc(fields, func(f string) bool { return strings.Contains(f, word) }) {
			return false
		}
	}
	return true
}

type rsCounts map[string]int

func classCounts(rows []rsRow) rsCounts {
	out := rsCounts{}
	for _, r := range rows {
		for _, k := range []string{"increase", "reduction", "review", "in_range", "need_data"} {
			if matchesClass(r, k) {
				out[k]++
			}
		}
	}
	return out
}

var rsReasonText = map[string]string{
	"request_within_fit_range":          "Keep the current request. Radar suggests a reduction only when the demand-based target is at least 30% below the current request and the rounded recommendation is lower.",
	"current_replicas_unverified":       "Radar could not verify every current replica. Check that the Pods are Ready and match the workload template, then scan again.",
	"current_pod_samples_missing":       "No interval matched all current replicas by Pod UID. Check that cAdvisor retains Pod UIDs in its id label, or configure the Prometheus cluster scope to use workload history.",
	"insufficient_history":              "At least six hours of samples are required before suggesting a request.",
	"hpa_managed":                       "This request affects the horizontal autoscaler.",
	"hpa_evidence_unavailable":          "Radar could not verify HPA ownership. Check permission to list HorizontalPodAutoscalers in this namespace.",
	"oom_evidence":                      "A lower memory request is withheld because OOM evidence exists.",
	"oom_evidence_unavailable":          "Radar could not verify recent OOM history, so it withheld a lower memory request.",
	"recommended_request_exceeds_limit": "The evidence-based request would exceed the current limit; review the limit first.",
	"requests_exceed_pod_limit":         "Together with the other containers' requests and suggested increases, this request would take the pod above its pod-level limit (spec.resources), which Kubernetes rejects. Decide how to split the limit between containers, or raise the pod limit.",
	"scaled_to_zero":                    "This workload currently has no replicas.",
	"cpu_peak_unavailable":              "CPU peak usage is unavailable. Review bursts before lowering the request.",
	"qos_unavailable":                   "Radar could not verify the QoS class of the current pods.",
	"guaranteed_qos":                    "At least one current Pod has Guaranteed QoS. Review requests and limits together to preserve that class.",
	"low_confidence_reduction":          "Too few measurements cover this window to recommend reducing the request.",
	"bursty_reduction":                  "CPU usage has short peaks.",
	"throttled_reduction":               "The container is CPU throttled.",
	"current_pod_oom":                   "A current pod reported an out-of-memory termination.",
	"oom_in_window":                     "There is evidence of an out-of-memory termination during the window.",
	"limit_conflict":                    "The suggestion conflicts with the resource limit.",
	"recommendation_withheld":           "Safety evidence is incomplete.",
	"pod_level_request":                 "The pod sets a shared resource request.",
}

func currentPodEvidenceLabel(reason string) string {
	switch reason {
	case "scaled_to_zero":
		return "No current replicas"
	case "current_replicas_unverified":
		return "Current replicas unverified"
	case "current_pod_samples_missing":
		return "Current Pod samples missing"
	}
	return ""
}

func rowReviewReasons(r *rightsizing.Row, reasons []string) []string {
	lim := r.RecommendationReason
	if lim != "requests_exceed_pod_limit" && lim != "recommended_request_exceeds_limit" {
		return reasons
	}
	out := slices.Clone(reasons)
	for i, s := range out {
		if s == "limit_conflict" {
			out[i] = lim
		}
	}
	return out
}

func explainReasons(reasons []string, resource string) string {
	seen := map[string]bool{}
	hasUnavailable := slices.ContainsFunc(reasons, func(s string) bool { return s == "hpa_evidence_unavailable" || s == "oom_evidence_unavailable" })
	var parts []string
	for _, s := range reasons {
		if seen[s] || s == "recommendation_withheld" && hasUnavailable {
			continue
		}
		seen[s] = true
		switch {
		case resource != "" && s == "hpa_managed":
			parts = append(parts, "The HPA manages "+resource+"; review its target before changing this request.")
		case rsReasonText[s] != "":
			parts = append(parts, rsReasonText[s])
		default:
			parts = append(parts, strings.ReplaceAll(s, "_", " "))
		}
	}
	return strings.Join(parts, " ")
}

// rsCell is the web UI's getResourceRequestPresentation: the request as it
// stands or would change, and what to do about it.
type rsCell struct {
	primary, secondary string
	signals            []string
	tone               string // reduction, increase, review, neutral
}

func requestCell(r *rightsizing.Row, scaledToZero bool, review string) rsCell {
	if r == nil {
		return rsCell{"—", "No result returned", nil, "neutral"}
	}
	current := "Unset"
	if r.CurrentRequest != nil {
		current = *r.CurrentRequest
	}
	currentOnly := current
	switch {
	case r.PodLevelRequest != nil:
		currentOnly = *r.PodLevelRequest + " for the pod"
	case current != "Unset":
		currentOnly = current + " current"
	}
	sig := rowSignals(r)
	reason := r.RecommendationReason
	cell := func(primary, secondary, tone string) rsCell { return rsCell{primary, secondary, sig, tone} }
	comparison := currentOnly
	if r.RecommendedReq != nil {
		comparison = current + " → " + *r.RecommendedReq
	}
	proposed := func() rsCell {
		if current == "Unset" {
			return cell(comparison, "Add request", "increase")
		}
		rec, cur := 0.0, 0.0
		if r.RecommendedRequestValue != nil {
			rec = *r.RecommendedRequestValue
		}
		if r.CurrentRequestValue != nil {
			cur = *r.CurrentRequestValue
		}
		if rec > cur {
			return cell(comparison, "Increase request", "increase")
		}
		return cell(comparison, "Reduce request", "reduction")
	}
	switch {
	case r.QueryError != "":
		return cell(currentOnly, "Metrics query failed", "neutral")
	case currentPodEvidenceLabel(reason) != "":
		return cell(currentOnly, currentPodEvidenceLabel(reason), "neutral")
	case r.Decision.Status == rightsizing.DecisionNone:
		return cell(currentOnly, cond(r.Fit == rightsizing.FitInsufficientHistory, "Not enough history", "No meaningful change"), "neutral")
	case r.Decision.Status == rightsizing.DecisionReview || review != "":
		p := currentOnly
		if r.Decision.Status == rightsizing.DecisionReview && r.RecommendedReq != nil {
			p = current + " → " + *r.RecommendedReq
		}
		return cell(p, "Review before changing", "review")
	case r.Decision.Status == rightsizing.DecisionActionable:
		return proposed()
	case r.Fit == rightsizing.FitPodLevelRequest:
		return cell(currentOnly, "Review the pod-level request", "review")
	case r.Fit == rightsizing.FitInsufficientHistory:
		return cell(currentOnly, "Not enough history", "neutral")
	case scaledToZero:
		return cell(currentOnly, "Review before workload runs again", "review")
	case r.HPAManaged:
		return cell(currentOnly, "Review with autoscaling", "review")
	case reason == "hpa_evidence_unavailable":
		return cell(currentOnly, "Review — autoscaling status unavailable", "review")
	case reason == "oom_evidence":
		return cell(currentOnly, "Keep current request", "review")
	case reason == "oom_evidence_unavailable":
		return cell(currentOnly, "Review — restart history incomplete", "review")
	case r.LimitConflict:
		return cell(comparison, cond(reason == "requests_exceed_pod_limit", "Review against the pod limit", "Raise the limit before changing"), "review")
	case r.Resource == "cpu" && isReductionRow(r) && (r.Bursty || r.ThrottleRatio != nil && *r.ThrottleRatio >= 0.1):
		return cell(currentOnly, "Review before reducing", "review")
	case r.RecommendedReq != nil:
		return proposed()
	}
	return cell(currentOnly, "No meaningful change", "neutral")
}

func rowSignals(r *rightsizing.Row) []string {
	var s []string
	if r.HPAManaged {
		s = append(s, "HPA")
	}
	if r.Resource == "memory" && (r.CurrentPodOOM || r.WindowOOMEvidence) {
		s = append(s, "OOM restart")
	}
	if r.Resource == "cpu" && r.Bursty {
		s = append(s, "Bursty usage")
	}
	if r.Resource == "cpu" && r.ThrottleRatio != nil && *r.ThrottleRatio >= 0.1 {
		s = append(s, "Throttling")
	}
	if r.QueryError != "" {
		s = append(s, "Metrics unavailable")
	}
	return s
}

func requestChanges(cpu, mem float64) []string {
	var out []string
	if cpu != 0 {
		sign := cond(cpu > 0, "+", "−")
		a := math.Abs(cpu)
		if a >= 1 {
			out = append(out, fmt.Sprintf("%s%.1f CPU requested", sign, a))
		} else {
			out = append(out, fmt.Sprintf("%s%dm CPU requested", sign, int(math.Round(a*1000))))
		}
	}
	if mem != 0 {
		sign := cond(mem > 0, "+", "−")
		mib := math.Abs(mem) / (1024 * 1024)
		if mib >= 1024 {
			out = append(out, fmt.Sprintf("%s%.1fGi memory requested", sign, mib/1024))
		} else {
			out = append(out, fmt.Sprintf("%s%dMi memory requested", sign, int(math.Round(mib))))
		}
	}
	return out
}

// whyText is the web UI's FitWhy paragraph for one resource.
func whyText(label string, r *rightsizing.Row) string {
	if r.QueryError != "" {
		return "Metrics could not be queried, so usable history could not be determined. Retry the scan, or select fewer namespaces in the top bar."
	}
	history := fmt.Sprintf("%.1f days of usable history.", math.Max(r.Coverage*7, 0))
	if r.Coverage >= 0.95 {
		history = "Full 7-day history."
	}
	obs := ""
	if r.Observed != nil {
		if r.Observed.Name == "Max" {
			obs = fmt.Sprintf("%s peaked at %s during the measured period. ", label, r.Observed.Formatted)
		} else {
			obs = fmt.Sprintf("%s stayed below %s for %s of the measured period. ", label, r.Observed.Formatted, cond(r.Observed.Name == "P95", "95%", "99%"))
		}
	}
	return obs + history
}

// evidenceNote is the web UI's EvidenceNote under a resource's why.
func evidenceNote(r *rightsizing.Row, review string) string {
	if r.QueryError != "" {
		return ""
	}
	guidance := review
	if guidance == "" {
		guidance = requestChangeNote(r)
	}
	if guidance == "" {
		return rightsizingExplanation(r)
	}
	if r.LiveInventoryUnavailable && r.Resource == "memory" {
		guidance += " Radar could not read this workload's pods, so it could not check them for out-of-memory restarts."
	}
	return guidance
}

func requestChangeNote(r *rightsizing.Row) string {
	switch {
	case currentPodEvidenceLabel(r.RecommendationReason) != "":
		return rightsizingExplanation(r)
	case r.Fit == rightsizing.FitPodLevelRequest:
		return ""
	case r.HPAManaged:
		return explainReasons([]string{"hpa_managed"}, r.Resource)
	case r.LimitConflict:
		return explainReasons([]string{orDefault(r.RecommendationReason, "recommended_request_exceeds_limit")}, "")
	case r.Fit == rightsizing.FitInsufficientHistory:
		return "Wait for more runtime history before changing this request."
	}
	cpuReduction := r.Resource == "cpu" && isReductionRow(r)
	switch {
	case cpuReduction && r.ThrottleRatio != nil && *r.ThrottleRatio >= 0.1:
		return "CPU limit throttling was observed. Review the limit and burst behavior before reducing this request."
	case cpuReduction && r.Bursty:
		return "CPU usage was bursty during the measured period. Review the peak before reducing this request."
	case !r.CalculatedAtMinimum && r.RecommendationReason == "" && !r.ReductionLimited && r.RecommendedReq != nil:
		return "The target includes 15% headroom and is rounded to a practical request size."
	}
	return ""
}

// rightsizingExplanation is the web UI's getRightsizingExplanation.
func rightsizingExplanation(r *rightsizing.Row) string {
	var notes []string
	if r.LiveInventoryUnavailable && r.Resource == "memory" {
		notes = append(notes, "Radar could not read this workload's pods, so it could not check them for out-of-memory restarts.")
	}
	if r.Resource == "cpu" && !r.ThrottleAvailable {
		notes = append(notes, "CPU throttling metrics are unavailable; no throttling conclusion was drawn.")
	}
	qualified := func(base string) string {
		parts := []string{}
		if base != "" {
			parts = append(parts, base)
		}
		return strings.Join(append(parts, notes...), " ")
	}
	if r.Fit == rightsizing.FitPodLevelRequest && r.PodLevelRequest != nil && r.QueryError == "" {
		return qualified(podLevelExplanation(r))
	}
	if r.ReductionLimited && r.CalculatedReq != nil && r.RecommendedReq != nil {
		burst := ""
		if r.Bursty && r.Peak != nil {
			burst = " CPU P99 reached " + r.Peak.Formatted + "."
		}
		return qualified(fmt.Sprintf("Demand-based target: %s. Radar suggests %s as a conservative next step; observe another full window before reducing further.%s",
			*r.CalculatedReq, *r.RecommendedReq, burst))
	}
	msg := ""
	switch {
	case r.QueryError != "":
		msg = "Partial result: " + r.QueryError + "."
	case r.RecommendationReason != "":
		msg = explainReasons([]string{r.RecommendationReason}, r.Resource)
	}
	if msg == "" && r.CalculatedAtMinimum && !r.ReductionLimited && r.RecommendedReq != nil {
		return qualified("Radar’s minimum suggested request is " + *r.RecommendedReq + ".")
	}
	return qualified(msg)
}

func podLevelExplanation(r *rightsizing.Row) string {
	res := cond(r.Resource == "cpu", "CPU", "memory")
	if r.SampleCount >= 72 && r.Observed != nil && r.PodLevelRequestValue != nil && r.Observed.Value > *r.PodLevelRequestValue {
		finding := fmt.Sprintf("This container alone used %s (%s), more than the pod's whole %s %s request. Radar can't size pod-level requests yet.",
			r.Observed.Formatted, r.Observed.Name, *r.PodLevelRequest, res)
		switch {
		case r.HPAManaged:
			return finding + " The HPA scales on this request, so review its target before raising spec.resources.requests." + r.Resource + "."
		case !r.HPAEvidenceAvailable:
			return finding + " Radar couldn't check for an HPA on this resource, so check autoscaling before raising spec.resources.requests." + r.Resource + "."
		}
		return finding + " Consider raising spec.resources.requests." + r.Resource + "."
	}
	own := ""
	if r.CurrentRequest != nil {
		own = " This container's own request (" + *r.CurrentRequest + ") no longer decides what is reserved."
	}
	return fmt.Sprintf("This pod sets one %s request for all its containers: %s in spec.resources. The scheduler reserves that instead of container requests, so Radar doesn't suggest a request per container; check the pod-level request against the usage of its containers.%s",
		res, *r.PodLevelRequest, own)
}

func rsUnavailableMessage(reason string) string {
	switch reason {
	case "workload_kinds_unavailable":
		return "No supported workload kinds are available with your current Kubernetes access."
	case "owner_metrics_missing":
		return "kube-state-metrics ownership metrics were not found. Rightsizing needs kube_pod_owner to map samples to workloads."
	case "deployment_owner_metrics_missing":
		return "Deployment history cannot be mapped because kube_replicaset_owner is unavailable from kube-state-metrics."
	case "owner_metrics_query_failed":
		return "Radar found Prometheus, but could not query kube-state-metrics ownership data."
	case "scan_capacity_exceeded":
		return "This scope is too large for one scan. Select fewer namespaces in the top bar and run again."
	case "scan_cancelled":
		return "The scan was stopped before any workloads were evaluated. Run again to start a new scan."
	case "scan_deadline_exceeded":
		return "The scan reached its three-minute time limit. Select fewer namespaces in the top bar and run again."
	case "scan_incomplete":
		return "The scan could not evaluate any workloads in the current scope."
	}
	return "Prometheus or kube-state-metrics does not expose the metrics required for this scan."
}

func rsWarningMessage(code string) string {
	switch {
	case code == "owner_metrics_query_failed":
		return "Workload ownership data could not be queried."
	case code == "oom_evidence_unavailable":
		return "Radar could not verify restart history for some containers, so it withheld their memory reductions."
	case strings.HasSuffix(code, "_query_failed"):
		what := strings.ReplaceAll(strings.TrimSuffix(code, "_query_failed"), "_", " ")
		what = strings.Join(slices.Collect(func(yield func(string) bool) {
			for _, w := range strings.Fields(what) {
				if !yield(cond(w == "cpu", "CPU", w)) {
					return
				}
			}
		}), " ")
		return "Some " + what + " data could not be queried."
	}
	return "Some rightsizing data was unavailable."
}

// scanNotes is the web UI's ScanNotices: what limited the scan.
func scanNotes(scan *prometheus.RightsizingScanResponse) (title, summary string, details []string, show bool) {
	var notes []string
	cv := scan.Coverage
	if len(cv.RestrictedKinds) > 0 {
		notes = append(notes, "Some workload kinds or namespaces were excluded by your Kubernetes access.")
	}
	if len(cv.UnavailableKinds) > 0 {
		notes = append(notes, "Some workload kinds could not be evaluated with the available ownership data.")
	}
	if len(cv.PartiallyCachedKinds) > 0 {
		notes = append(notes, "Radar is caching only some namespaces, so this scan covered a narrower scope than the whole cluster.")
	}
	if n := cv.DaemonSetsWithoutNodes; n > 0 && scan.Reason != "only_daemonsets_without_nodes" {
		notes = append(notes, fmt.Sprintf("%s %s on no node right now and %s not listed. Open one from Resources to see recommendations from its retained history.",
			plural(n, "DaemonSet", "DaemonSets"), cond(n == 1, "runs", "run"), cond(n == 1, "is", "are")))
	}
	deadline := scan.ScanStatus == "timed_out"
	for _, w := range scan.Warnings {
		if w.Code == "scan_deadline_exceeded" {
			deadline = true
			continue
		}
		notes = append(notes, rsWarningMessage(w.Code))
	}
	partial := scan.State == "partial"
	if !partial && len(notes) == 0 && !deadline {
		return "", "", nil, false
	}
	var uniq []string
	for _, n := range notes {
		if !slices.Contains(uniq, n) {
			uniq = append(uniq, n)
		}
	}
	single := len(uniq) == 1 && !deadline
	switch {
	case scan.ScanStatus == "cancelled":
		summary = "Scan stopped. Available recommendations are shown. Run again to start a new scan."
	case single:
		summary = uniq[0]
	case deadline:
		summary = "The scan reached its time limit. Available recommendations are shown. For a narrower scan, select namespaces in the top bar and run again."
	case partial:
		summary = "Some workloads or metrics could not be fully evaluated. Available recommendations are shown."
	default:
		summary = "Some workloads were excluded from this scan."
	}
	if single {
		uniq = nil
	}
	return cond(partial, "Partial results", "Scan notes"), summary, uniq, true
}
