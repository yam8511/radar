package nativeui

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The rules of packages/k8s-ui/src/utils/applications.ts.

// appEntry is one row with what the list derives from it (buildSingleAppEntry).
type appEntry struct {
	row           *appRow
	health        string
	namespace     string
	namespaces    []string
	env           string
	envInferred   bool
	kinds         []kindCount
	class         string
	classes       []string // the facet-matching set, in class order
	composition   []kindCount
	category      string
	source        string
	ready         int
	desired       int
	versions      []string
	runtimeHealth string
}

type kindCount struct {
	kind string
	n    int
}

var (
	appHealthOrder   = []string{"unhealthy", "degraded", "unknown", "healthy", "neutral"}
	appHealthRank    = map[string]int{"unhealthy": 4, "degraded": 3, "unknown": 2, "healthy": 1, "neutral": 0}
	appHealthLabels  = map[string]string{"unhealthy": "Unhealthy", "degraded": "Degraded", "unknown": "Unknown", "healthy": "Healthy", "neutral": "Idle"}
	appClassOrder    = []string{"service", "worker", "job", "unknown"}
	appClassLabels   = map[string]string{"service": "Service", "worker": "Worker", "job": "Job", "mixed": "Mixed", "unknown": "Unknown"}
	appCategoryOrder = []string{"app", "addon", "mixed"}
	appCategoryLabel = map[string]string{"app": "App", "addon": "Add-on", "mixed": "Mixed"}
	appSourceOrder   = []string{"argocd", "flux", "helm", "label", "ungrouped"}
	appSourceLabels  = map[string]string{"argocd": "Argo CD", "flux": "Flux", "helm": "Helm", "label": "Label", "ungrouped": "Ungrouped"}
	appEnvTokens     = map[string]string{"dev": "dev", "devel": "dev", "develop": "dev", "development": "dev", "stg": "staging", "stage": "staging", "staging": "staging", "prd": "prod", "prod": "prod", "production": "prod", "live": "prod"}
	appSystemNS      = map[string]bool{"kube-system": true, "kube-public": true, "kube-node-lease": true, "kube-flannel": true, "local-path-storage": true}

	appClassTips = map[string]string{
		"service": "Long-running, request-serving (a Deployment/StatefulSet behind a Service/Ingress/route). Inferred from the workload shape + routing.",
		"worker":  "Long-running background processor (no serving edge). Inferred from the workload shape.",
		"job":     "Finite or scheduled work (Job/CronJob/Workflow/CronWorkflow/WorkflowTemplate/ClusterWorkflowTemplate/ScaledJob/JobSet).",
		"mixed":   "Contains workloads of more than one class (e.g. a service plus its scheduled jobs).",
		"unknown": "Couldn't infer a runtime class from the workload.",
	}
	appCategoryTips = map[string]string{
		"app":   "Software you deploy and run — services, workers, jobs.",
		"addon": "Platform machinery (controllers, operators, system charts), classified by chart/label evidence. Shown for completeness.",
		"mixed": "Has both app and add-on evidence. Kept visible — classification is informational, not identity.",
	}
)

// appHealthOf is healthOf: anything else on the wire reads as unknown.
func appHealthOf(s string) string {
	if _, ok := appHealthRank[s]; ok {
		return s
	}
	return "unknown"
}

// worstAppHealth is worstHealth: it starts from the most benign tier, and a
// value outside the vocabulary ranks with it.
func worstAppHealth(hs ...string) string {
	w := "neutral"
	for _, h := range hs {
		if appHealthRank[h] > appHealthRank[w] {
			w = h
		}
	}
	return w
}

func appSourceOf(tier int) string {
	switch {
	case tier <= 0:
		return "ungrouped"
	case tier <= 2:
		return "flux"
	case tier <= 4:
		return "argocd"
	case tier == 5:
		return "helm"
	}
	return "label"
}

// appClassOf is workloadClassOf.
func appClassOf(v string) string {
	switch v {
	case "service", "worker", "job", "mixed":
		return v
	}
	return "unknown"
}

// appClassFold is appClassOf: an unknown workload is long-running with
// undecided exposure, so the app takes the class both readings agree on.
func appClassFold(classes []string) string {
	fold := func(service, worker, job bool) string {
		switch {
		case job && (service || worker):
			return "mixed"
		case job:
			return "job"
		case service:
			return "service"
		case worker:
			return "worker"
		}
		return "unknown"
	}
	service, worker, job := slices.Contains(classes, "service"), slices.Contains(classes, "worker"), slices.Contains(classes, "job")
	if !slices.Contains(classes, "unknown") {
		return fold(service, worker, job)
	}
	if s := fold(true, worker, job); s == fold(service, true, job) {
		return s
	}
	return "unknown"
}

// appComposition is classCompositionOf.
func appComposition(r *appRow) []kindCount {
	counts := map[string]int{}
	for _, w := range r.Workloads {
		counts[appClassOf(w.WorkloadClass)]++
	}
	var out []kindCount
	for _, c := range []string{"service", "worker", "job", "mixed", "unknown"} {
		if counts[c] > 0 {
			out = append(out, kindCount{c, counts[c]})
		}
	}
	return out
}

func appNamespaces(r *appRow) []string {
	if len(r.Namespaces) > 0 {
		return r.Namespaces
	}
	var out []string
	for _, w := range r.Workloads {
		if w.Namespace != "" && !slices.Contains(out, w.Namespace) {
			out = append(out, w.Namespace)
		}
	}
	slices.Sort(out)
	if len(out) == 0 && r.Namespace != "" {
		out = []string{r.Namespace}
	}
	return out
}

func envFromNamespace(ns string, extra map[string]bool) string {
	l := strings.ToLower(ns)
	hit := func(t string) string {
		if e, ok := appEnvTokens[t]; ok {
			return e
		}
		if extra[t] {
			return t
		}
		return ""
	}
	if e := hit(l); e != "" {
		return e
	}
	for _, seg := range strings.FieldsFunc(l, func(r rune) bool { return r == '-' || r == '_' }) {
		if e := hit(seg); e != "" {
			return e
		}
	}
	return ""
}

func isSystemNamespace(ns string) bool {
	l := strings.ToLower(ns)
	return appSystemNS[l] || strings.HasSuffix(l, "-system") || strings.HasPrefix(l, "gke-managed-")
}

// appDiscoveredEnvs are the env tokens the server's identities prove.
func appDiscoveredEnvs(rows []appRow) map[string]bool {
	out := map[string]bool{}
	for _, r := range rows {
		if r.Identity != nil && r.Identity.Env != "" {
			out[r.Identity.Env] = true
		}
	}
	return out
}

func newAppEntry(r *appRow, discovered map[string]bool) appEntry {
	e := appEntry{row: r, namespaces: appNamespaces(r), class: appClassOf(r.WorkloadClass), source: appSourceOf(r.Tier), category: "app", composition: appComposition(r)}
	if r.Category == "addon" || r.Category == "mixed" {
		e.category = r.Category
	}
	if len(e.namespaces) == 1 {
		e.namespace = e.namespaces[0]
	}
	if r.Identity != nil {
		e.env = r.Identity.Env
		e.envInferred = strings.HasPrefix(r.Identity.Evidence, "namespace stem ")
	} else if env := envFromNamespace(e.namespace, discovered); env != "" {
		e.env, e.envInferred = env, true
	}
	counts := map[string]int{}
	for _, w := range r.Workloads {
		if counts[w.Kind] == 0 {
			e.kinds = append(e.kinds, kindCount{kind: w.Kind})
		}
		counts[w.Kind]++
	}
	for i := range e.kinds {
		e.kinds[i].n = counts[e.kinds[i].kind]
	}
	e.ready, e.desired = appServingReadiness(r.Workloads)
	for _, c := range e.composition {
		e.classes = append(e.classes, c.kind)
	}
	if len(e.classes) == 0 {
		e.classes = []string{e.class}
	}
	for _, v := range r.Versions {
		if v != "" && !slices.Contains(e.versions, v) {
			e.versions = append(e.versions, v)
		}
	}
	e.runtimeHealth = appRuntimeHealth(r)
	e.health = worstAppHealth(e.runtimeHealth, appDeliveryHealth(r.SourceStatus))
	return e
}

// appServingReadiness is servingReadiness: batch work has no replicas to be ready.
func appServingReadiness(ws []appWorkload) (ready, desired int) {
	for _, w := range ws {
		if appClassOf(w.WorkloadClass) == "job" || w.Batch != nil {
			continue
		}
		ready += w.Ready
		desired += w.Desired
	}
	return ready, desired
}

func appRuntimeHealth(r *appRow) string {
	if appClassOf(r.WorkloadClass) == "job" {
		return batchRuntime(r).health
	}
	var hs []string
	for _, w := range r.Workloads {
		if w.Batch == nil {
			hs = append(hs, w.Health)
		}
	}
	if len(hs) == 0 {
		return appHealthOf(r.Health)
	}
	return worstAppHealth(hs...)
}

func appSyncHealth(s string) string {
	switch strings.ToLower(s) {
	case "synced":
		return "healthy"
	case "outofsync":
		return "degraded"
	}
	return "unknown"
}

func appReportedHealth(s string) string {
	switch strings.ToLower(s) {
	case "healthy":
		return "healthy"
	case "progressing", "suspended":
		return "neutral"
	case "degraded":
		return "degraded"
	case "missing":
		return "unhealthy"
	}
	return "unknown"
}

func appDeliveryHealth(s *appSourceStatus) string {
	if s == nil {
		return "neutral"
	}
	var hs []string
	if s.Sync != "" {
		if h := appSyncHealth(s.Sync); h != "unknown" {
			hs = append(hs, h)
		}
	}
	if s.Health != "" {
		if h := appReportedHealth(s.Health); h != "unknown" {
			hs = append(hs, h)
		}
	}
	return worstAppHealth(hs...)
}

type runtimeState struct{ label, health, detail string }

// appBatchActivity is one batch workload's state (batchActivityForWorkload).
type appBatchActivity struct {
	w      appWorkload
	tone   string // rose, amber, sky, muted
	rank   int
	label  string
	detail string
}

func appJobSet(w appWorkload) bool { return w.Kind == "JobSet" && w.Group == "jobset.x-k8s.io" }

func jobSetRuntime(w appWorkload) runtimeState {
	b := w.Batch
	label, detail := "Unknown", "JobSet/"+w.Name+" root lifecycle."
	if b != nil {
		label, detail = orDefault(b.LatestRunPhase, label), orDefault(b.Message, detail)
	}
	return runtimeState{label, appHealthOf(w.Health), detail}
}

func appActivityOf(w appWorkload) (appBatchActivity, bool) {
	b := w.Batch
	if b == nil {
		return appBatchActivity{}, false
	}
	phase, name := b.LatestRunPhase, w.Kind+"/"+w.Name
	act := appBatchActivity{w: w}
	switch {
	case appJobSet(w):
		rt := jobSetRuntime(w)
		act.tone, act.rank = "sky", 10
		switch rt.health {
		case "unhealthy":
			act.tone, act.rank = "rose", 50
		case "degraded":
			act.tone, act.rank = "amber", 40
		}
		act.label, act.detail = rt.label, rt.detail
	case phase == "Failed" || phase == "Error":
		act.tone, act.rank, act.label = "rose", 50, "Latest run failed"
		act.detail = orDefault(b.Message, name+" latest run "+b.LatestRunName+" ended "+phase+".")
	case b.FailedRuns > 0:
		act.tone, act.rank = "amber", 40
		act.label = fmt.Sprintf("%d retained failed %s", b.FailedRuns, cond(b.FailedRuns == 1, "run", "runs"))
		act.detail = name + " has retained failed executions in Kubernetes."
	case b.ActiveRuns > 0:
		act.tone, act.rank = "sky", 35
		act.label = fmt.Sprintf("%d active %s", b.ActiveRuns, cond(b.ActiveRuns == 1, "run", "runs"))
		act.detail = name + " is executing now."
	case b.Suspended:
		act.tone, act.rank, act.label = "sky", 30, "Schedule suspended"
		act.detail = name + " will not create new runs until resumed."
	default:
		act.tone, act.rank = "muted", cond(phase == "Succeeded", 20, 10)
		act.label = cond(phase == "Succeeded", "Latest run succeeded", "No active runs")
		act.detail = fmt.Sprintf("%s has %d retained %s.", name, b.RetainedRuns, cond(b.RetainedRuns == 1, "run", "runs"))
	}
	return act, true
}

// appBatchActivities is batchActivityForApp: the most pressing first.
func appBatchActivities(ws []appWorkload) []appBatchActivity {
	var out []appBatchActivity
	for _, w := range ws {
		if a, ok := appActivityOf(w); ok {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(x, y appBatchActivity) int {
		return cmp.Or(y.rank-x.rank, strings.Compare(x.w.Name, y.w.Name))
	})
	return out
}

// appBatchSignal is batchSignalForApp: the chip a list row shows beside a
// non-batch app's name.
type appBatchSignal struct{ tone, label, detail string }

func appBatchSignalOf(r *appRow) (appBatchSignal, bool) {
	rank := map[string]int{"rose": 5, "amber": 4, "sky": 3, "emerald": 2}
	var best appBatchSignal
	found := false
	for _, w := range r.Workloads {
		b := w.Batch
		if b == nil {
			continue
		}
		var s appBatchSignal
		name := w.Kind + "/" + w.Name
		switch {
		case appJobSet(w):
			rt := jobSetRuntime(w)
			s = appBatchSignal{cond(rt.health == "unhealthy", "rose", cond(rt.health == "degraded", "amber", "sky")), "JobSet " + rt.label, rt.detail}
		case b.LatestRunPhase == "Failed" || b.LatestRunPhase == "Error":
			s = appBatchSignal{"rose", "batch failed", orDefault(b.Message, name+" latest run "+b.LatestRunName+" ended "+b.LatestRunPhase+".")}
		case b.Suspended:
			s = appBatchSignal{"sky", "schedule suspended", name + " will not create new runs until resumed."}
		case b.ActiveRuns > 0:
			s = appBatchSignal{"sky", fmt.Sprintf("%d running", b.ActiveRuns), fmt.Sprintf("%s currently has %d active run%s.", name, b.ActiveRuns, cond(b.ActiveRuns == 1, "", "s"))}
		default:
			continue
		}
		if !found || rank[s.tone] > rank[best.tone] {
			best, found = s, true
		}
	}
	return best, found
}

func appBatchTime(b *appBatch) time.Time {
	for _, s := range []string{b.LatestStartedAt, b.LatestFinishedAt, b.LastScheduledAt, b.LastSuccessfulAt} {
		if s == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}
		}
		return t
	}
	return time.Time{}
}

// batchRuntime is batchRuntimeForApp.
func batchRuntime(r *appRow) runtimeState {
	var jobSets, others []appWorkload
	for _, w := range r.Workloads {
		if appJobSet(w) {
			jobSets = append(jobSets, w)
		} else {
			others = append(others, w)
		}
	}
	if len(jobSets) > 0 {
		var all []runtimeState
		for _, w := range jobSets {
			all = append(all, jobSetRuntime(w))
		}
		if len(others) > 0 {
			rest := *r
			rest.Workloads = others
			all = append(all, batchRuntime(&rest))
		}
		worst := all[0]
		for _, s := range all[1:] {
			if appHealthRank[s.health] > appHealthRank[worst.health] {
				worst = s
			}
		}
		return worst
	}
	acts := appBatchActivities(r.Workloads)
	active, running := 0, false
	for _, a := range acts {
		active += a.w.Batch.ActiveRuns
		running = running || a.w.Batch.ActiveRuns > 0 || a.w.Batch.LatestRunPhase == "Running"
	}
	if running {
		return runtimeState{cond(active > 0, fmt.Sprintf("%d running", active), "Running"), "neutral", "Batch work is executing now."}
	}
	var failed []appBatchActivity
	for _, a := range acts {
		if p := a.w.Batch.LatestRunPhase; p == "Failed" || p == "Error" {
			failed = append(failed, a)
		}
	}
	if len(failed) > 0 {
		d := fmt.Sprintf("%d batch workloads have failed latest runs.", len(failed))
		if len(failed) == 1 {
			w := failed[0].w
			d = w.Kind + "/" + w.Name + " latest retained run" + cond(w.Batch.LatestRunName != "", " "+w.Batch.LatestRunName, "") + " failed."
		}
		return runtimeState{"Failed", "unhealthy", d}
	}
	var latest *appBatchActivity
	for i := range acts {
		if latest == nil || appBatchTime(acts[i].w.Batch).After(appBatchTime(latest.w.Batch)) {
			latest = &acts[i]
		}
	}
	if latest != nil && latest.w.Batch.LatestRunPhase == "Succeeded" {
		return runtimeState{"Succeeded", "healthy", cond(latest.w.Batch.LatestRunName != "", "Latest retained run: "+latest.w.Batch.LatestRunName, "The latest retained run succeeded.")}
	}
	if len(acts) > 0 && !slices.ContainsFunc(acts, func(a appBatchActivity) bool { return !a.w.Batch.Suspended }) {
		return runtimeState{"Suspended", "neutral", "All batch launchers are suspended."}
	}
	if slices.ContainsFunc(acts, func(a appBatchActivity) bool { return a.w.Batch.RetainedRuns > 0 }) {
		return runtimeState{orDefault(latest.w.Batch.LatestRunPhase, "Idle"), "neutral", "No batch work is currently active."}
	}
	return runtimeState{"Idle", "neutral", "No retained runs are present in Kubernetes."}
}

// rolloutLevel is rolloutActivityLevel.
func rolloutLevel(r *appRolloutActivity) string {
	switch r.Phase {
	case "stalled":
		return "unhealthy"
	case "paused":
		return "degraded"
	case "waiting":
		return cond(r.Manual, "degraded", "neutral")
	case "applying", "progressing", "partition-reached":
		return "neutral"
	}
	return cond(r.Label == "Stable", "healthy", "neutral")
}

// rolloutDisplayHealth: a rollout on a workload already serving badly shows
// the worse of the two.
func rolloutDisplayHealth(r *appRolloutActivity, workloadHealth string) string {
	h := appHealthOf(workloadHealth)
	if h == "healthy" || h == "neutral" {
		return rolloutLevel(r)
	}
	return worstAppHealth(rolloutLevel(r), h)
}

type appRollout struct {
	count   int
	label   string
	detail  string
	details []string
	health  string
}

// appRolloutSummary is rolloutSummaryForApps.
func appRolloutSummary(rows ...*appRow) (appRollout, bool) {
	type entry struct {
		app *appRow
		w   appWorkload
	}
	var es []entry
	for _, r := range rows {
		for _, w := range r.Workloads {
			if w.Rollout != nil && (w.Rollout.Active || w.Rollout.Phase == "stalled") {
				es = append(es, entry{r, w})
			}
		}
	}
	if len(es) == 0 {
		return appRollout{}, false
	}
	rank := func(p string) int {
		switch p {
		case "stalled":
			return 3
		case "paused":
			return 2
		}
		return 1
	}
	worst := es[0]
	out := appRollout{count: len(es), health: "neutral"}
	stalled := 0
	for _, e := range es {
		if rank(e.w.Rollout.Phase) > rank(worst.w.Rollout.Phase) {
			worst = e
		}
		out.health = worstAppHealth(out.health, rolloutDisplayHealth(e.w.Rollout, e.w.Health))
		if e.w.Rollout.Phase == "stalled" {
			stalled++
		}
		prefix := cond(len(rows) > 1, e.app.Name+" / ", "")
		out.details = append(out.details, prefix+e.w.Name+": "+e.w.Rollout.Label+cond(e.w.Rollout.Detail != "", " — "+e.w.Rollout.Detail, ""))
	}
	switch {
	case len(es) == 1:
		out.label = worst.w.Rollout.Label
	case stalled == len(es):
		out.label = fmt.Sprintf("%d stalled", stalled)
	case stalled > 0:
		out.label = fmt.Sprintf("%d stalled · %d waiting", stalled, len(es)-stalled)
	default:
		out.label = fmt.Sprintf("%d updating", len(es))
	}
	shown := out.details[:min(8, len(out.details))]
	out.detail = strings.Join(shown, " · ")
	if more := len(out.details) - len(shown); more > 0 {
		out.detail += fmt.Sprintf(" · +%d more", more)
	}
	return out, true
}

// appRolloutTip is RolloutSummaryTooltip.
func appRolloutTip(s appRollout) string {
	shown := s.details[:min(8, len(s.details))]
	tip := strings.Join(shown, "\n")
	if more := len(s.details) - len(shown); more > 0 {
		tip += fmt.Sprintf("\n+%d more", more)
	}
	return tip
}

// appRuntimeLabel is applicationRuntimeLabel, the tooltip of a row's stripe.
func appRuntimeLabel(rows []*appRow, class, health string) string {
	if class != "job" {
		if s, ok := appRolloutSummary(rows...); ok && s.detail != "" {
			return s.detail
		}
		return appHealthLabels[appHealthOf(health)]
	}
	var labels []string
	for _, r := range rows {
		if l := batchRuntime(r).label; !slices.Contains(labels, l) {
			labels = append(labels, l)
		}
	}
	if len(labels) == 1 {
		return labels[0]
	}
	return "Multiple batch states"
}

func (e appEntry) searchText() string {
	parts := []string{e.row.Name, e.row.Key, e.namespace, appSourceLabels[e.source], appClassLabels[e.class]}
	for _, c := range e.classes {
		parts = append(parts, appClassLabels[c])
	}
	parts = append(parts, appCategoryLabel[e.category])
	parts = append(parts, e.versions...)
	parts = append(parts, orDefault(e.env, "unlabeled"))
	for _, k := range e.kinds {
		parts = append(parts, k.kind)
	}
	for _, w := range e.row.Workloads {
		parts = append(parts, w.Kind, w.Namespace, w.Name, w.Version)
	}
	return strings.ToLower(strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " "))
}

// facetValues is what an entry counts under in each filter facet.
func (e appEntry) facetValues(facet string) []string {
	switch facet {
	case "health":
		return []string{e.health}
	case "class":
		return e.classes
	case "type":
		return []string{e.category}
	case "env":
		return []string{orDefault(e.env, "none")}
	case "source":
		return []string{e.source}
	}
	return nil
}

var appFacets = []string{"health", "class", "type", "env", "source"}

func (e appEntry) system() bool {
	return len(e.namespaces) > 0 && !slices.ContainsFunc(e.namespaces, func(ns string) bool { return !isSystemNamespace(ns) })
}

// entries are the list's rows: all is what the filters count over (system
// apps only when shown), shown what the filters and the search leave, sorted.
func (v *appsView) entries() (all, shown []appEntry, systemCount int) {
	q := strings.ToLower(strings.TrimSpace(v.query))
	discovered := appDiscoveredEnvs(v.data.Applications)
	for i := range v.data.Applications {
		e := newAppEntry(&v.data.Applications[i], discovered)
		if e.system() {
			systemCount++
			if !v.showSystem {
				continue
			}
		}
		all = append(all, e)
		if q != "" && !strings.Contains(e.searchText(), q) {
			continue
		}
		match := true
		for _, f := range appFacets {
			if sel := v.filters[f]; len(sel) > 0 && !slices.ContainsFunc(e.facetValues(f), func(s string) bool { return sel[s] }) {
				match = false
				break
			}
		}
		if match {
			shown = append(shown, e)
		}
	}
	slices.SortStableFunc(shown, func(x, y appEntry) int {
		if v.sort.Column == "" {
			return cmp.Or(appHealthRank[y.health]-appHealthRank[x.health], strings.Compare(x.row.Name, y.row.Name))
		}
		var c int
		switch v.sort.Column {
		case "name":
			c = strings.Compare(x.row.Name, y.row.Name)
		case "ready":
			c = cmpFloat(appRuntimeSort(x), appRuntimeSort(y))
		case "version":
			if c = len(x.versions) - len(y.versions); c == 0 {
				c = strings.Compare(first(x.versions), first(y.versions))
			}
		}
		return cmp.Or(cond(v.sort.Descending, -c, c), strings.Compare(x.row.Name, y.row.Name))
	})
	return all, shown, systemCount
}

// appRuntimeSort is runtimeSortValue: batch apps sort by how bad they are,
// the rest by how ready.
func appRuntimeSort(e appEntry) float64 {
	if e.class == "job" {
		return float64(appHealthRank[e.health])
	}
	if e.desired <= 0 {
		return -1
	}
	return float64(e.ready) / float64(e.desired)
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func kindsText(kinds []kindCount, sep string) string {
	var parts []string
	for _, k := range kinds {
		parts = append(parts, plural(k.n, k.kind, k.kind+"s"))
	}
	return strings.Join(parts, sep)
}

// Environments.

func appEnvRank(env string) (int, bool) {
	switch strings.ToLower(env) {
	case "dev":
		return 0, true
	case "staging":
		return 1, true
	case "prod":
		return 2, true
	}
	return 0, false
}

// appOrderEnvs is orderEnvs: the ladder, then the others by name.
func appOrderEnvs(envs []string) []string {
	out := slices.Clone(envs)
	slices.SortStableFunc(out, func(a, b string) int {
		ra, oka := appEnvRank(a)
		rb, okb := appEnvRank(b)
		switch {
		case oka && okb:
			return ra - rb
		case oka:
			return -1
		case okb:
			return 1
		}
		return strings.Compare(a, b)
	})
	return out
}

// Versions.

var (
	appDateTag   = regexp.MustCompile(`^(.*?)[-_](\d{4})[-_.](\d{2})[-_.](\d{2})(?:[-_.](\d+))?$`)
	appSemverish = regexp.MustCompile(`^\d+(\.\d+)*$`)
)

func appParseDateTag(v string) (string, int64, bool) {
	m := appDateTag.FindStringSubmatch(v)
	if m == nil {
		return "", 0, false
	}
	n := func(s string) int64 { x, _ := strconv.ParseInt(s, 10, 64); return x }
	return m[1], n(m[2])*1e8 + n(m[3])*1e6 + n(m[4])*1e4 + n(m[5]), true
}

func appParseVersion(v string) []int {
	t := strings.TrimSpace(v)
	if len(t) > 0 && (t[0] == 'v' || t[0] == 'V') {
		t = t[1:]
	}
	if !appSemverish.MatchString(t) {
		return nil
	}
	var out []int
	for _, p := range strings.Split(t, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// appCompareVersions is compareVersions; ok is false when the two can't be
// ordered, which callers read as "no lag" rather than a guess.
func appCompareVersions(a, b string) (int, bool) {
	if a != "" && b != "" {
		pa, da, oka := appParseDateTag(a)
		pb, db, okb := appParseDateTag(b)
		switch {
		case oka && okb:
			if pa != pb {
				return 0, false
			}
			return cmp.Compare(da, db), true
		case oka || okb:
			return 0, false
		}
	}
	va, vb := appParseVersion(a), appParseVersion(b)
	if va == nil || vb == nil {
		return 0, false
	}
	for i := range max(len(va), len(vb)) {
		x, y := 0, 0
		if i < len(va) {
			x = va[i]
		}
		if i < len(vb) {
			y = vb[i]
		}
		if x != y {
			return cmp.Compare(x, y), true
		}
	}
	return 0, true
}

func appNewer(v, than string) bool {
	c, ok := appCompareVersions(v, than)
	return ok && c == 1
}

// appNewestVersion is the newest of an app's image tags, or its app version.
func appNewestVersion(r *appRow) string {
	best := ""
	for _, v := range r.Versions {
		if best == "" || appNewer(v, best) {
			best = v
		}
	}
	return orDefault(best, r.AppVersion)
}

type appGroupCell struct {
	env, health, version string
	count                int
	firstKey             string
}

// appGroupLag is appGroupLagMessage: a lower env running a newer version.
func appGroupLag(cells []appGroupCell) string {
	type ranked struct {
		appGroupCell
		rank int
	}
	var rs []ranked
	for _, c := range cells {
		if r, ok := appEnvRank(c.env); ok && c.version != "" {
			rs = append(rs, ranked{c, r})
		}
	}
	slices.SortStableFunc(rs, func(a, b ranked) int { return a.rank - b.rank })
	for i := range rs {
		for j := i + 1; j < len(rs); j++ {
			if rs[i].rank < rs[j].rank && appNewer(rs[i].version, rs[j].version) {
				return rs[j].env + " is behind " + rs[i].env
			}
		}
	}
	return ""
}

// appFoldRow is a row of the list: an instance, or an app group folded over
// its instances (foldAppGroups).
type appFoldRow struct {
	group       bool
	entry       appEntry
	child       bool
	key, label  string
	members     []appEntry
	expanded    bool
	cells       []appGroupCell
	lag         string
	health      string
	ready       int
	desired     int
	kinds       []kindCount
	composition []kindCount
	class       string
	confidence  string
}

func appFoldGroups(entries []appEntry, expanded map[string]bool, autoExpand bool) []appFoldRow {
	byGroup := map[string][]appEntry{}
	for _, e := range entries {
		if id := e.row.Identity; id != nil {
			byGroup[id.Key] = append(byGroup[id.Key], e)
		}
	}
	emitted := map[string]bool{}
	var out []appFoldRow
	for _, e := range entries {
		id := e.row.Identity
		if id == nil || len(byGroup[id.Key]) < 2 {
			out = append(out, appFoldRow{entry: e})
			continue
		}
		if emitted[id.Key] {
			continue
		}
		emitted[id.Key] = true
		members := byGroup[id.Key]
		g := appFoldRow{group: true, key: id.Key, label: id.Key, members: members, health: "neutral", confidence: "medium"}
		cells := map[string]*appGroupCell{}
		kinds := map[string]int{}
		classes := map[string]int{}
		for _, m := range members {
			v := ""
			for _, x := range m.versions {
				if v == "" || appNewer(x, v) {
					v = x
				}
			}
			v = orDefault(v, m.row.AppVersion)
			env := m.row.Identity.Env
			if cur := cells[env]; cur == nil {
				cells[env] = &appGroupCell{env: env, health: m.health, version: v, count: 1, firstKey: m.row.Key}
			} else {
				cur.count++
				if appHealthRank[m.health] > appHealthRank[cur.health] {
					cur.health = m.health
				}
				if v != "" && (cur.version == "" || appNewer(v, cur.version)) {
					cur.version = v
				}
			}
			if appHealthRank[m.health] > appHealthRank[g.health] {
				g.health = m.health
			}
			g.ready += m.ready
			g.desired += m.desired
			for _, k := range m.kinds {
				if kinds[k.kind] == 0 {
					g.kinds = append(g.kinds, kindCount{kind: k.kind})
				}
				kinds[k.kind] += k.n
			}
			for _, c := range m.composition {
				classes[c.kind] += c.n
			}
			if m.row.Identity.Confidence == "high" {
				g.confidence = "high"
			}
		}
		for i := range g.kinds {
			g.kinds[i].n = kinds[g.kinds[i].kind]
		}
		envs := make([]string, 0, len(cells))
		for env := range cells {
			envs = append(envs, env)
		}
		slices.Sort(envs)
		for _, env := range appOrderEnvs(envs) {
			g.cells = append(g.cells, *cells[env])
		}
		var present []string
		for _, c := range []string{"service", "worker", "job", "unknown"} {
			if classes[c] > 0 {
				g.composition = append(g.composition, kindCount{c, classes[c]})
				present = append(present, c)
			}
		}
		g.class = appClassFold(present)
		g.lag = appGroupLag(g.cells)
		g.expanded = autoExpand || expanded[id.Key]
		out = append(out, g)
		if g.expanded {
			for _, m := range members {
				out = append(out, appFoldRow{entry: m, child: true})
			}
		}
	}
	return out
}

// appInstance is one environment instance of the open application's group.
type appInstance struct {
	key, name, env, health, version string
}

// appIdentityInstances are the open app's siblings that share its identity,
// in ladder order; nil when it has none.
func appIdentityInstances(r *appRow, rows []appRow) []appInstance {
	if r.Identity == nil {
		return nil
	}
	var sibs []*appRow
	for i := range rows {
		if rows[i].Identity != nil && rows[i].Identity.Key == r.Identity.Key {
			sibs = append(sibs, &rows[i])
		}
	}
	if len(sibs) < 2 {
		return nil
	}
	var envs []string
	for _, s := range sibs {
		envs = append(envs, s.Identity.Env)
	}
	order := appOrderEnvs(envs)
	slices.SortStableFunc(sibs, func(a, b *appRow) int {
		return cmp.Or(slices.Index(order, a.Identity.Env)-slices.Index(order, b.Identity.Env), strings.Compare(a.Name, b.Name))
	})
	out := make([]appInstance, 0, len(sibs))
	for _, s := range sibs {
		out = append(out, appInstance{key: s.Key, name: s.Name, env: s.Identity.Env, health: appHealthOf(s.Health), version: appNewestVersion(s)})
	}
	return out
}

// Provenance.

type appTierMeta struct{ lead, code, trail string }

// appProvenance is provenanceSource: "Grouped by {lead} {code} {trail}".
func appProvenance(tier int, key string) appTierMeta {
	name := key
	if i := strings.LastIndex(key, "/"); i >= 0 && i < len(key)-1 {
		name = key[i+1:]
	}
	switch tier {
	case 1:
		return appTierMeta{"its Flux HelmRelease", name, ""}
	case 2:
		return appTierMeta{"its Flux Kustomization", name, ""}
	case 3, 4:
		return appTierMeta{"its Argo CD Application", name, ""}
	case 5:
		return appTierMeta{"its Helm release", name, ""}
	case 6:
		return appTierMeta{"the", "app.kubernetes.io/instance", "label"}
	case 7:
		return appTierMeta{"the", "app.kubernetes.io/part-of", "label"}
	case 8:
		return appTierMeta{"the", "app.kubernetes.io/name", "label"}
	case 9:
		return appTierMeta{"the", "app", "label"}
	}
	return appTierMeta{"cluster-native evidence", "", ""}
}

func appProvenanceTip(tier int, key, confidence string) string {
	m := appProvenance(tier, key)
	s := "Grouped by " + m.lead
	if m.code != "" {
		s += " " + m.code
	}
	if m.trail != "" {
		s += " " + m.trail
	}
	if orDefault(confidence, "low") == "low" {
		s += "\nLOW CONFIDENCE"
	}
	return s
}

func appSourceLabel(source string) string {
	switch source {
	case "explicit":
		return "the app.skyhook.io/app annotation"
	case "argo-path":
		return "its Argo CD source path"
	case "argo-appset":
		return "its ApplicationSet (env fan-out)"
	case "flux-source":
		return "its Flux source"
	case "addon":
		return "a shared add-on name + chart/image"
	case "label":
		return "the app.kubernetes.io/name label"
	case "name-stem":
		return "a shared name + image"
	case "namespace":
		return "a shared namespace + image"
	}
	return "its workload grouping"
}

// appEvidenceLine is EvidenceLine in words.
func appEvidenceLine(ev string) string {
	if v, rest, ok := appQuoted(ev, `name stem "`, `" + shared image repo `); ok {
		return "Same name " + v + " + image " + appMidTruncate(rest, 32)
	}
	if v, _, ok := appQuoted(ev, `environment label "`, `" + name/repo evidence`); ok {
		return "Environment label " + v + " + name/repo evidence"
	}
	if lead, paren, ok := appTrailingParen(ev); ok && strings.HasPrefix(lead, "Argo CD source path ") && strings.HasPrefix(paren, "env overlay ") {
		return lead
	}
	return ev
}

func appQuoted(v, prefix, sep string) (string, string, bool) {
	rest, ok := strings.CutPrefix(v, prefix)
	if !ok {
		return "", "", false
	}
	val, after, ok := strings.Cut(rest, sep)
	return val, after, ok
}

func appTrailingParen(v string) (string, string, bool) {
	if !strings.HasSuffix(v, ")") {
		return "", "", false
	}
	i := strings.LastIndex(v, " (")
	if i < 0 {
		return "", "", false
	}
	return v[:i], v[i+2 : len(v)-1], true
}

// appIdentityTip is AppIdentityTooltip for one cluster.
func appIdentityTip(source string, members []appEntry) string {
	var lines []string
	if source != "" {
		lines = append(lines, "Grouped by "+appSourceLabel(source)+".")
	}
	high, medium := false, false
	for _, m := range members {
		id := m.row.Identity
		if id == nil {
			continue
		}
		if l := appEvidenceLine(id.Evidence); id.Evidence != "" && !slices.Contains(lines, l) {
			lines = append(lines, l)
		}
		high = high || id.Confidence == "high"
		medium = medium || id.Confidence == "medium"
	}
	if medium && !high {
		lines = append(lines, "HEURISTIC · MEDIUM CONFIDENCE")
	}
	return strings.Join(lines, "\n")
}

// appCategoryTip is CategoryTooltip.
func appCategoryTip(category, reason string) string {
	lines := []string{cond(category == "mixed", "Mixed app / add-on", "Platform add-on"),
		cond(category == "mixed", "Has both application and add-on evidence. Kept visible — classification is informational, not identity.",
			"Classified as a platform add-on, shown here for completeness.")}
	var items []string
	for _, it := range regexp.MustCompile(`;\s*`).Split(reason, -1) {
		if it = strings.TrimSpace(it); it != "" {
			items = append(items, it)
		}
	}
	if len(items) > 0 {
		lines = append(lines, "EVIDENCE")
		lines = append(lines, items...)
	}
	return strings.Join(lines, "\n")
}

// appClassTip is ClassBadge's tooltip.
func appClassTip(class string, comp []kindCount) string {
	if class == "mixed" && len(comp) > 0 {
		var parts []string
		for _, c := range comp {
			parts = append(parts, fmt.Sprintf("%d %s%s", c.n, appClassLabels[c.kind], cond(c.n > 1, "s", "")))
		}
		return "Contains " + strings.Join(parts, " · ") + "\nClass filters match any of the contained classes."
	}
	return appClassTips[class]
}

// appVersionTip is VersionTooltip.
func appVersionTip(ws []appWorkload) string {
	lines := []string{"IMAGE TAG BY WORKLOAD"}
	for _, w := range ws {
		if w.Version != "" {
			lines = append(lines, w.Name+"  "+w.Version)
		}
	}
	if len(lines) == 1 {
		return ""
	}
	return strings.Join(lines, "\n")
}

// appVersionList is versionListLabel: a few short tags read better listed.
func appVersionList(vs []string) string {
	if len(vs) == 1 {
		return vs[0]
	}
	if len(vs) <= 3 && !slices.ContainsFunc(vs, func(v string) bool { return len(v) > 16 }) {
		return strings.Join(vs, " · ")
	}
	return fmt.Sprintf("%d versions", len(vs))
}

func appMidTruncate(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(r[:max(0, maxLen-1)]) + "…"
	}
	tail := min(10, maxLen/2-1)
	head := maxLen - tail - 1
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

const appEnvHint = "Detected from labels, GitOps overlay paths, or name patterns (shown ~inferred).\nSet it explicitly — label the namespace or workload:\nenvironment=staging\nalso recognized: app.kubernetes.io/environment · env · tags.datadoghq.com/env"
const appEnvHintUnlabeled = "No environment detected for this app.\nSet it explicitly — label the namespace or workload:\nenvironment=staging\nalso recognized: app.kubernetes.io/environment · env · tags.datadoghq.com/env"
