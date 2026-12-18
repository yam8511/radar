package nativeui

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/server"
)

// batchView is the page of a kind that runs things: its runs, and what the
// chosen one did.
type batchView struct {
	runs     loaded[server.WorkloadRunsResponse]
	selected string
	filter   int // of runFilters
	search   string
	role     string // of a JobSet's members

	run     loaded[map[string]any] // the chosen run's object, when the page is its parent's
	runFor  string
	pods    loaded[runPods]
	podsFor string

	usage    loaded[jobSetUsage]
	template loaded[map[string]any] // what a CronWorkflow references
	tplFor   string

	logs    *logView
	logsFor string
	// logScope is a JobSet's log scope: "" for the chosen Job, "role" or
	// "all" for a snapshot across its members, read into agg.
	logScope string
	logRole  string
	agg      *logView
	aggFor   string
	waiting  bool
	stale    bool
	searches int
}

var runFilters = []string{"all", "active", "failed"}

type runPods struct {
	Pods []struct {
		podInfo
		NodeName string `json:"nodeName"`
	} `json:"pods"`
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

// jobSetUsage is GET /jobsets/…/resources.
type jobSetUsage struct {
	UID         string                  `json:"uid"`
	Total       memberUsage             `json:"total"`
	Members     map[string]*memberUsage `json:"members"`
	Unavailable string                  `json:"unavailable"`
}

type memberUsage struct {
	RunningPods      int               `json:"runningPods"`
	ReportingPods    int               `json:"reportingPods"`
	StalePods        int               `json:"stalePods"`
	CPU              *int64            `json:"cpu"`
	Memory           *int64            `json:"memory"`
	CPURequest       int64             `json:"cpuRequest"`
	MemoryRequest    int64             `json:"memoryRequest"`
	ObservedAt       string            `json:"observedAt"`
	ExtendedRequests map[string]string `json:"extendedRequests"`
}

func (v *batchView) members() bool {
	return v.runs.data.Collection == server.WorkloadRunCollectionMembers
}

// missing is a member Job that was chosen and is not there now. The choice
// stays: a JobSet retry creates the Job again under the same name.
func (v *batchView) missing() bool {
	return v.runs.ok && v.members() && v.selected != "" && v.find(v.selected) == nil
}

func (v *batchView) find(key string) *batchRun {
	for i := range v.runs.data.Runs {
		if r := &v.runs.data.Runs[i]; runKey(r) == key {
			return r
		}
	}
	if s := v.runs.data.Selected; s != nil && runKey(s) == key {
		return s
	}
	return nil
}

func (v *batchView) current() *batchRun {
	if r := v.find(v.selected); r != nil || v.missing() {
		return r
	}
	return v.first()
}

func (v *batchView) first() *batchRun {
	runs := v.runs.data.Runs
	if v.members() && len(runs) > 0 {
		return &runs[0]
	}
	return defaultRun(runs)
}

// shown are the runs the filters leave. The server filters a JobSet's
// members itself.
func (v *batchView) shown() []batchRun {
	if v.members() {
		return v.runs.data.Runs
	}
	return slices.DeleteFunc(slices.Clone(v.runs.data.Runs), func(r batchRun) bool {
		return v.filter == 1 && !r.Active || v.filter == 2 && !failedPhase(r.Phase) ||
			v.search != "" && !strings.Contains(strings.ToLower(r.Name), strings.ToLower(v.search))
	})
}

// loadThen is load with what follows a fresh answer, on the UI thread.
func loadThen[T any](a *App, l *loaded[T], read func(context.Context) (T, error), then func()) {
	l.gen++
	gen := l.gen
	l.loading = true
	go func() {
		v, err := read(context.Background())
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = v, true
			}
			then()
		})
	}()
}

func (a *App) batchOf(d *detailState) *batchView {
	if d.batch == nil {
		d.batch = &batchView{}
	}
	return d.batch
}

func (c *Client) Runs(ctx context.Context, item KindItem, namespace, name string, q url.Values) (server.WorkloadRunsResponse, error) {
	var out server.WorkloadRunsResponse
	err := c.do(ctx, http.MethodGet, objectPath("/workloads", item.Resource, namespace, name)+"/runs", q, &out)
	return out, err
}

func (v *batchView) memberQuery() url.Values {
	q := url.Values{}
	for k, x := range map[string]string{"role": v.role, "search": v.search, "selected": v.selected} {
		if x != "" {
			q.Set(k, x)
		}
	}
	if v.filter > 0 {
		q.Set("state", runFilters[v.filter])
	}
	return q
}

// loadBatch reads the runs again, then what the chosen one did.
func (a *App) loadBatch(d *detailState) {
	v := a.batchOf(d)
	v.stale = false
	q := url.Values{}
	if d.item.Kind == "JobSet" {
		q = v.memberQuery()
		uq := v.memberQuery()
		uq.Del("selected")
		load(a, &v.usage, func(ctx context.Context) (jobSetUsage, error) {
			var out jobSetUsage
			err := a.client.do(ctx, http.MethodGet, objectPath("/jobsets", d.namespace, d.name)+"/resources", uq, &out)
			return out, err
		})
	}
	if d.item.Kind == "ClusterWorkflowTemplate" {
		q.Set("clusterScoped", "true")
		if len(a.ns.picks) > 0 {
			q.Set("namespaces", strings.Join(a.ns.picks, ","))
		}
	}
	a.loadTemplate(d, v)
	loadThen(a, &v.runs, func(ctx context.Context) (server.WorkloadRunsResponse, error) {
		return a.client.Runs(ctx, d.item, d.namespace, d.name, q)
	}, func() {
		if a.detail != d {
			return
		}
		if v.runs.err != nil {
			log.Printf("[nativeui] Failed to read the runs of %s %s/%s: %v", d.item.Kind, d.namespace, d.name, v.runs.err)
		} else if !v.missing() {
			v.selected = runKey(v.current())
		}
		a.loadSelectedRun(d, v)
		a.putRunsOnTimeline(d)
		a.followBatch(d, v)
	})
}

// runsEvery is how often the page reads its runs again: often while one of
// them still changes.
var runsEvery = [2]time.Duration{30 * time.Second, 5 * time.Second}

func (a *App) followBatch(d *detailState, v *batchView) {
	if v.waiting {
		return
	}
	v.waiting = true
	active := slices.ContainsFunc(v.runs.data.Runs, func(r batchRun) bool { return r.Active })
	time.AfterFunc(runsEvery[cond(active, 1, 0)], func() {
		a.post(func() {
			v.waiting = false
			if a.detail != d || a.conn.State != "connected" {
				return
			}
			if !a.batchShown(d) {
				v.stale = true
				return
			}
			a.loadBatch(d)
		})
	})
}

func (a *App) batchShown(d *detailState) bool {
	return d.full && (d.tab == tabOverview || d.tab == tabHistory) || d.tab == tabLogs && parentKind(d.item.Kind)
}

// enterBatch reads the runs the first time a tab shows them, and when they
// went unread while it was hidden.
func (a *App) enterBatch(d *detailState) {
	if runsKind(d.item) && a.batchShown(d) && (d.batch == nil || d.batch.stale) {
		a.loadBatch(d)
	}
}

func (a *App) selectRun(d *detailState, key string) {
	v := a.batchOf(d)
	if v.selected == key {
		return
	}
	v.selected = key
	if r := v.find(key); r != nil && v.role != "" && (r.JobSet == nil || r.JobSet.ReplicatedJob != v.role) {
		v.role = ""
	}
	if v.members() {
		a.loadBatch(d)
	}
	a.loadSelectedRun(d, v)
}

func (a *App) loadSelectedRun(d *detailState, v *batchView) {
	r := v.current()
	key := runKey(r)
	if r == nil {
		v.run, v.runFor, v.pods, v.podsFor = loaded[map[string]any]{gen: v.run.gen + 1}, "", loaded[runPods]{gen: v.pods.gen + 1}, ""
		return
	}
	run := *r
	if parentKind(d.item.Kind) && (v.runFor != key || run.Active || v.run.err != nil || phaseLags(v.run.data, &run)) {
		if v.runFor != key {
			v.run = loaded[map[string]any]{gen: v.run.gen}
			v.runFor = key
		}
		load(a, &v.run, func(ctx context.Context) (map[string]any, error) {
			read, err := a.client.GetResource(ctx, run.Kind, run.Group, run.Namespace, run.Name)
			return read.Resource, err
		})
	}
	failed := failedPhase(run.Phase) && run.PodFailed+run.PodSucceeded+run.PodRunning > 0
	if !v.members() && !failed {
		v.pods, v.podsFor = loaded[runPods]{gen: v.pods.gen + 1}, ""
		return
	}
	if v.podsFor == key && !(v.members() && run.Active) {
		return
	}
	if v.podsFor != key {
		v.pods = loaded[runPods]{gen: v.pods.gen}
		v.podsFor = key
	}
	limit := cond(v.members(), "20", "1")
	load(a, &v.pods, func(ctx context.Context) (runPods, error) {
		var out runPods
		err := a.client.do(ctx, http.MethodGet, objectPath("/workloads", run.Kind, run.Namespace, run.Name)+"/pods", url.Values{"limit": {limit}}, &out)
		return out, err
	})
}

// phaseLags is whether the object read before says less than its run does now.
func phaseLags(obj map[string]any, r *batchRun) bool {
	if obj == nil {
		return false
	}
	if r.Kind == "workflows" {
		return cmp.Or(str(obj, "status", "phase"), "Pending") != r.Phase
	}
	return jobPhaseOf(obj) != r.Phase
}

func (a *App) loadTemplate(d *detailState, v *batchView) {
	ref := definitionTarget(d.item.Kind, d.read.Resource)
	if ref == nil {
		v.template, v.tplFor = loaded[map[string]any]{gen: v.template.gen + 1}, ""
		return
	}
	link := ref.link()
	if key := refKey(link); v.tplFor != key {
		v.template, v.tplFor = loaded[map[string]any]{gen: v.template.gen}, key
	} else if v.template.loading {
		return
	}
	load(a, &v.template, func(ctx context.Context) (map[string]any, error) {
		read, err := a.client.GetResource(ctx, cond(ref.cluster, "clusterworkflowtemplates", "workflowtemplates"), link.Group, link.Namespace, link.Name)
		return read.Resource, err
	})
}

// searchMembers asks the server once typing pauses.
func (a *App) searchMembers(d *detailState, v *batchView) {
	v.searches++
	n := v.searches
	time.AfterFunc(250*time.Millisecond, func() {
		a.post(func() {
			if n == v.searches && a.detail == d {
				a.loadBatch(d)
			}
		})
	})
}

func (a *App) putRunsOnTimeline(d *detailState) {
	h := d.history
	if h == nil || !h.loaded || d.batch == nil || len(d.batch.runs.data.Runs) == 0 {
		return
	}
	h.tv.merge(runEvents(d.batch.runs.data.Runs))
	h.tv.rev++
}

// runLogs is the log stream of the chosen run, on its parent's Logs tab.
func (a *App) runLogs(d *detailState) *logView {
	v := d.batch
	if v == nil {
		return nil
	}
	r := v.current()
	key := ""
	if r != nil {
		// A JobSet retry puts a new Job at the same address.
		key = runKey(r)
		if j := r.JobSet; j != nil {
			key += "/" + j.RestartAttempt + "/" + j.JobRestartAttempt
		}
	}
	if v.logsFor == key {
		return v.logs
	}
	if v.logs != nil {
		v.logs.close()
	}
	v.logs, v.logsFor = nil, key
	if r != nil {
		v.logs = newLogView(cond(r.Kind == "workflows", "Workflow", "Job"), r.Namespace, r.Name)
		a.startLogs(v.logs)
	}
	return v.logs
}
