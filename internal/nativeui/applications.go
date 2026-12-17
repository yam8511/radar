package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const pageApplications = "page:applications"

// The wire shapes of GET /api/applications (internal/server/applications.go).
type appsResponse struct {
	Applications []appRow `json:"applications"`
	Access       *struct {
		Restricted bool `json:"restricted"`
	} `json:"access,omitempty"`
}

type appRow struct {
	Key            string            `json:"key"`
	Name           string            `json:"name"`
	Namespace      string            `json:"namespace,omitempty"`
	Namespaces     []string          `json:"namespaces,omitempty"`
	Tier           int               `json:"tier,omitempty"`
	Confidence     string            `json:"confidence,omitempty"`
	Category       string            `json:"category,omitempty"`
	AddonReason    string            `json:"addonReason,omitempty"`
	WorkloadClass  string            `json:"workload_class,omitempty"`
	Health         string            `json:"health"`
	RuntimeHealth  string            `json:"runtimeHealth"`
	Versions       []string          `json:"versions,omitempty"`
	VersionSkew    bool              `json:"versionSkew,omitempty"`
	AppVersion     string            `json:"appVersion,omitempty"`
	Identity       *appIdentity      `json:"identity,omitempty"`
	SourceRef      *appSourceRef     `json:"sourceRef,omitempty"`
	SourceStatus   *appSourceStatus  `json:"sourceStatus,omitempty"`
	SourceConflict bool              `json:"sourceConflict,omitempty"`
	Workloads      []appWorkload     `json:"workloads"`
	Events         []appEvent        `json:"events,omitempty"`
	Relationships  *appRelationships `json:"relationships,omitempty"`
	MatchKeys      []string          `json:"matchKeys,omitempty"`
}

type appIdentity struct {
	Key        string `json:"key"`
	Env        string `json:"env"`
	Confidence string `json:"confidence"`
	Evidence   string `json:"evidence"`
	Source     string `json:"source,omitempty"`
}

type appSourceRef struct {
	Type      string `json:"type"`
	Tool      string `json:"tool,omitempty"`
	Group     string `json:"group,omitempty"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type appSourceStatus struct {
	Sync   string `json:"sync,omitempty"`
	Health string `json:"health,omitempty"`
}

type appRolloutActivity struct {
	Phase   string `json:"phase"`
	Active  bool   `json:"active"`
	Manual  bool   `json:"manual"`
	Label   string `json:"label"`
	Detail  string `json:"detail,omitempty"`
	Desired int    `json:"desired"`
	Ready   int    `json:"ready"`
}

type appBatch struct {
	Schedule         string `json:"schedule,omitempty"`
	Suspended        bool   `json:"suspended,omitempty"`
	ActiveRuns       int    `json:"activeRuns,omitempty"`
	RetainedRuns     int    `json:"retainedRuns,omitempty"`
	FailedRuns       int    `json:"failedRuns,omitempty"`
	SucceededRuns    int    `json:"succeededRuns,omitempty"`
	LatestRunName    string `json:"latestRunName,omitempty"`
	LatestRunPhase   string `json:"latestRunPhase,omitempty"`
	LatestStartedAt  string `json:"latestStartedAt,omitempty"`
	LatestFinishedAt string `json:"latestFinishedAt,omitempty"`
	LastScheduledAt  string `json:"lastScheduledAt,omitempty"`
	LastSuccessfulAt string `json:"lastSuccessfulAt,omitempty"`
	Message          string `json:"message,omitempty"`
}

type appWorkload struct {
	Kind             string              `json:"kind"`
	Group            string              `json:"group,omitempty"`
	Namespace        string              `json:"namespace"`
	Name             string              `json:"name"`
	WorkloadClass    string              `json:"workload_class,omitempty"`
	Image            string              `json:"image,omitempty"`
	Version          string              `json:"version,omitempty"`
	AppVersion       string              `json:"appVersion,omitempty"`
	Health           string              `json:"health"`
	Ready            int                 `json:"ready"`
	Desired          int                 `json:"desired"`
	Restarts         int                 `json:"restarts"`
	Reason           string              `json:"reason,omitempty"`
	Rollout          *appRolloutActivity `json:"rollout,omitempty"`
	Batch            *appBatch           `json:"batch,omitempty"`
	LatestRevisionAt string              `json:"latestRevisionAt,omitempty"`
}

type appEvent struct {
	Type     string `json:"type"`
	Reason   string `json:"reason"`
	Message  string `json:"message,omitempty"`
	Count    int    `json:"count"`
	Object   string `json:"object"`
	LastSeen string `json:"lastSeen,omitempty"`
}

type appResourceRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Group     string `json:"group,omitempty"`
}

type appRelationships struct {
	Configs           int              `json:"configs,omitempty"`
	Scalers           int              `json:"scalers,omitempty"`
	Storage           int              `json:"storage,omitempty"`
	PDBs              int              `json:"pdbs,omitempty"`
	NetworkPolicies   int              `json:"networkPolicies,omitempty"`
	ServiceRefs       []appResourceRef `json:"serviceRefs,omitempty"`
	IngressRefs       []appResourceRef `json:"ingressRefs,omitempty"`
	RouteRefs         []appResourceRef `json:"routeRefs,omitempty"`
	ConfigRefs        []appResourceRef `json:"configRefs,omitempty"`
	ScalerRefs        []appResourceRef `json:"scalerRefs,omitempty"`
	StorageRefs       []appResourceRef `json:"storageRefs,omitempty"`
	PDBRefs           []appResourceRef `json:"pdbRefs,omitempty"`
	NetworkPolicyRefs []appResourceRef `json:"networkPolicyRefs,omitempty"`
}

// GET /api/applications/history.
type appHistory struct {
	Summary *struct {
		State     string `json:"state"`
		Title     string `json:"title"`
		Detail    string `json:"detail,omitempty"`
		Timestamp string `json:"timestamp,omitempty"`
	} `json:"summary,omitempty"`
	Anchors []struct {
		Type        string `json:"type"`
		Title       string `json:"title"`
		Status      string `json:"status,omitempty"`
		Revision    string `json:"revision,omitempty"`
		Message     string `json:"message,omitempty"`
		Source      string `json:"source,omitempty"`
		InitiatedBy string `json:"initiatedBy,omitempty"`
		Timestamp   string `json:"timestamp,omitempty"`
	} `json:"anchors,omitempty"`
	Incidents []struct {
		Severity string `json:"severity"`
		Title    string `json:"title"`
		Object   string `json:"object"`
		Message  string `json:"message,omitempty"`
		Count    int    `json:"count,omitempty"`
		LastSeen string `json:"lastSeen,omitempty"`
	} `json:"incidents,omitempty"`
	PartialSources []string `json:"partialSources,omitempty"`
}

func (c *Client) Applications(ctx context.Context, namespaces []string) (appsResponse, error) {
	var out appsResponse
	err := c.do(ctx, http.MethodGet, "/applications", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) ApplicationHistory(ctx context.Context, key string, namespaces []string) (appHistory, error) {
	q := nsQuery(namespaces)
	if q == nil {
		q = url.Values{}
	}
	q.Set("app", key)
	var out appHistory
	err := c.do(ctx, http.MethodGet, "/applications/history", q, &out)
	return out, err
}

// appsView holds the Applications list and the open application.
type appsView struct {
	data    appsResponse
	err     error
	loaded  bool
	loading bool
	gen     int
	at      time.Time

	query      string
	filters    map[string]map[string]bool // facet → values
	showSystem bool
	table      ui.ListState
	sort       ui.SortOrder
	selected   int
	scroll     ui.ScrollState

	open       string // the open application's key
	tab        string
	cost       *appCostView // the open application's Cost tab
	detail     ui.ScrollState
	history    *appHistory
	historyErr error
	historyFor string
	histGen    int
}

func newAppsView() *appsView {
	v := &appsView{filters: map[string]map[string]bool{}, selected: -1}
	v.table.Selected, v.table.Sort = &v.selected, &v.sort
	return v
}

func (a *App) loadApplications() {
	v := a.apps
	v.gen++
	gen, nss := v.gen, a.selectedNamespaces()
	v.loading = true
	go func() {
		d, err := a.client.Applications(context.Background(), nss)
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
			if v.open != "" && v.tab == "timeline" {
				a.loadAppHistory()
			}
		})
	}()
}

func (a *App) openApplication(key string) {
	v := a.apps
	v.open, v.tab, v.detail = key, "overview", ui.ScrollState{}
	v.history, v.historyErr, v.historyFor = nil, nil, ""
	a.loadAppHistory()
}

func (a *App) loadAppHistory() {
	v := a.apps
	v.histGen++
	gen, key, nss := v.histGen, v.open, a.selectedNamespaces()
	go func() {
		h, err := a.client.ApplicationHistory(context.Background(), key, nss)
		a.post(func() {
			if gen != v.histGen {
				return
			}
			if err != nil {
				v.historyErr = err
				return
			}
			v.history, v.historyErr, v.historyFor = &h, nil, key
		})
	}()
}

func (v *appsView) openRow() *appRow {
	for i := range v.data.Applications {
		if v.data.Applications[i].Key == v.open {
			return &v.data.Applications[i]
		}
	}
	return nil
}

// appEntry is one row with what the list derives from it, as the web UI's
// buildSingleAppEntry does.
type appEntry struct {
	row           *appRow
	health        string
	namespace     string
	namespaces    []string
	env           string
	envInferred   bool
	kinds         []kindCount
	class         string
	classes       []string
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
)

func appHealthOf(s string) string {
	if _, ok := appHealthRank[s]; ok {
		return s
	}
	return "unknown"
}

func worstAppHealth(hs ...string) string {
	if len(hs) == 0 {
		return "unknown"
	}
	w := appHealthOf(hs[0])
	for _, h := range hs[1:] {
		if h = appHealthOf(h); appHealthRank[h] > appHealthRank[w] {
			w = h
		}
	}
	return w
}

func appSourceOf(tier int) string {
	switch {
	case tier == 0:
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

func appClassOf(v string) string {
	switch v {
	case "service", "worker", "job", "mixed":
		return v
	}
	return "unknown"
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

func envFromNamespace(ns string) string {
	l := strings.ToLower(ns)
	if e, ok := appEnvTokens[l]; ok {
		return e
	}
	for _, seg := range strings.FieldsFunc(l, func(r rune) bool { return r == '-' || r == '_' }) {
		if e, ok := appEnvTokens[seg]; ok {
			return e
		}
	}
	return ""
}

func isSystemNamespace(ns string) bool {
	l := strings.ToLower(ns)
	return appSystemNS[l] || strings.HasSuffix(l, "-system") || strings.HasPrefix(l, "gke-managed-")
}

func newAppEntry(r *appRow) appEntry {
	e := appEntry{row: r, namespaces: appNamespaces(r), class: appClassOf(r.WorkloadClass), source: appSourceOf(r.Tier), category: "app"}
	if r.Category == "addon" || r.Category == "mixed" {
		e.category = r.Category
	}
	if len(e.namespaces) == 1 {
		e.namespace = e.namespaces[0]
	}
	if r.Identity != nil {
		e.env = r.Identity.Env
		e.envInferred = strings.HasPrefix(r.Identity.Evidence, "namespace stem ")
	} else if env := envFromNamespace(e.namespace); env != "" {
		e.env, e.envInferred = env, true
	}
	counts := map[string]int{}
	for _, w := range r.Workloads {
		if counts[w.Kind] == 0 {
			e.kinds = append(e.kinds, kindCount{kind: w.Kind})
		}
		counts[w.Kind]++
		c := appClassOf(w.WorkloadClass)
		if !slices.Contains(e.classes, c) {
			e.classes = append(e.classes, c)
		}
		if c != "job" && w.Batch == nil {
			e.ready += w.Ready
			e.desired += w.Desired
		}
	}
	for i := range e.kinds {
		e.kinds[i].n = counts[e.kinds[i].kind]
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

func appDeliveryHealth(s *appSourceStatus) string {
	if s == nil {
		return "neutral"
	}
	var hs []string
	switch strings.ToLower(s.Sync) {
	case "synced":
		hs = append(hs, "healthy")
	case "outofsync":
		hs = append(hs, "degraded")
	}
	switch strings.ToLower(s.Health) {
	case "healthy":
		hs = append(hs, "healthy")
	case "progressing", "suspended":
		hs = append(hs, "neutral")
	case "degraded":
		hs = append(hs, "degraded")
	case "missing":
		hs = append(hs, "unhealthy")
	}
	if len(hs) == 0 {
		return "neutral"
	}
	return worstAppHealth(hs...)
}

type runtimeState struct{ label, health, detail string }

// batchRuntime is the web UI's batchRuntimeForApp.
func batchRuntime(r *appRow) runtimeState {
	var batches []appWorkload
	for _, w := range r.Workloads {
		if w.Batch != nil {
			batches = append(batches, w)
		}
	}
	active, running := 0, false
	for _, w := range batches {
		active += w.Batch.ActiveRuns
		running = running || w.Batch.ActiveRuns > 0 || w.Batch.LatestRunPhase == "Running"
	}
	if running {
		return runtimeState{cond(active > 0, fmt.Sprintf("%d running", active), "Running"), "neutral", "Batch work is executing now."}
	}
	var failed []appWorkload
	for _, w := range batches {
		if p := w.Batch.LatestRunPhase; p == "Failed" || p == "Error" {
			failed = append(failed, w)
		}
	}
	if len(failed) > 0 {
		d := fmt.Sprintf("%d batch workloads have failed latest runs.", len(failed))
		if len(failed) == 1 {
			w := failed[0]
			d = w.Kind + "/" + w.Name + " latest retained run" + cond(w.Batch.LatestRunName != "", " "+w.Batch.LatestRunName, "") + " failed."
		}
		return runtimeState{"Failed", "unhealthy", d}
	}
	var latest *appWorkload
	for i := range batches {
		if latest == nil || batchTime(batches[i].Batch).After(batchTime(latest.Batch)) {
			latest = &batches[i]
		}
	}
	if latest != nil && latest.Batch.LatestRunPhase == "Succeeded" {
		return runtimeState{"Succeeded", "healthy", cond(latest.Batch.LatestRunName != "", "Latest retained run: "+latest.Batch.LatestRunName, "The latest retained run succeeded.")}
	}
	if len(batches) > 0 && !slices.ContainsFunc(batches, func(w appWorkload) bool { return !w.Batch.Suspended }) {
		return runtimeState{"Suspended", "neutral", "All batch launchers are suspended."}
	}
	if slices.ContainsFunc(batches, func(w appWorkload) bool { return w.Batch.RetainedRuns > 0 }) {
		return runtimeState{orDefault(latest.Batch.LatestRunPhase, "Idle"), "neutral", "No batch work is currently active."}
	}
	return runtimeState{"Idle", "neutral", "No retained runs are present in Kubernetes."}
}

func batchTime(b *appBatch) time.Time {
	for _, s := range []string{b.LatestStartedAt, b.LatestFinishedAt, b.LastScheduledAt, b.LastSuccessfulAt} {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// rolloutSummary is the web UI's rolloutSummaryForApps for one app.
func rolloutSummary(r *appRow) (label, detail string, count int, ok bool) {
	var ws []appWorkload
	for _, w := range r.Workloads {
		if w.Rollout != nil && (w.Rollout.Active || w.Rollout.Phase == "stalled") {
			ws = append(ws, w)
		}
	}
	if len(ws) == 0 {
		return "", "", 0, false
	}
	stalled := 0
	var details []string
	for _, w := range ws {
		if w.Rollout.Phase == "stalled" {
			stalled++
		}
		details = append(details, w.Name+": "+w.Rollout.Label+cond(w.Rollout.Detail != "", " — "+w.Rollout.Detail, ""))
	}
	switch {
	case len(ws) == 1:
		label = ws[0].Rollout.Label
	case stalled == len(ws):
		label = fmt.Sprintf("%d stalled", stalled)
	case stalled > 0:
		label = fmt.Sprintf("%d stalled · %d waiting", stalled, len(ws)-stalled)
	default:
		label = fmt.Sprintf("%d updating", len(ws))
	}
	return label, strings.Join(details, " · "), len(ws), true
}

func (e appEntry) searchText() string {
	parts := []string{e.row.Name, e.row.Key, e.namespace, appSourceLabels[e.source], appClassLabels[e.class], appCategoryLabel[e.category], orDefault(e.env, "unlabeled")}
	parts = append(parts, e.versions...)
	for _, w := range e.row.Workloads {
		parts = append(parts, w.Kind, w.Namespace, w.Name, w.Version)
	}
	if e.row.Identity != nil {
		parts = append(parts, e.row.Identity.Key)
	}
	return strings.ToLower(strings.Join(parts, " "))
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
		return []string{orDefault(e.env, "unlabeled")}
	case "source":
		return []string{e.source}
	}
	return nil
}

var appFacets = []string{"health", "class", "type", "env", "source"}

func (v *appsView) entries() (all, shown []appEntry, systemCount int) {
	q := strings.ToLower(strings.TrimSpace(v.query))
	for i := range v.data.Applications {
		e := newAppEntry(&v.data.Applications[i])
		system := len(e.namespaces) > 0 && !slices.ContainsFunc(e.namespaces, func(ns string) bool { return !isSystemNamespace(ns) })
		if system {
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
		var c int
		switch v.sort.Column {
		case "name":
			c = strings.Compare(x.row.Name, y.row.Name)
		case "ready":
			c = cmpFloat(readyRatio(x), readyRatio(y))
		case "version":
			if c = len(x.versions) - len(y.versions); c == 0 {
				c = strings.Compare(first(x.versions), first(y.versions))
			}
		default:
			if c = appHealthRank[y.health] - appHealthRank[x.health]; c == 0 {
				c = strings.Compare(x.row.Name, y.row.Name)
			}
			return c
		}
		return cond(v.sort.Descending, -c, c)
	})
	return all, shown, systemCount
}

func readyRatio(e appEntry) float64 {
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
