package nativeui

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/prometheus"
	"github.com/skyhook-io/radar/pkg/prom"
)

var (
	promRefresh       = 30 * time.Second
	promDetectRefresh = 3 * time.Second
	promRanges        = []string{"10m", "30m", "1h", "3h", "6h", "12h", "24h", "7d"}
)

const promDefaultRange = 2

// promPoint is one sample. A nil value is a gap in the series, never a zero.
type promPoint struct {
	Timestamp int64    `json:"timestamp"`
	Value     *float64 `json:"value"`
}

type promSeries struct {
	Labels     map[string]string `json:"labels"`
	DataPoints []promPoint       `json:"dataPoints"`
}

type promResult struct {
	Series []promSeries `json:"series"`
}

// resourceChart is one category of one object's metrics.
type resourceChart struct {
	Source       string                   `json:"source"`
	Result       *promResult              `json:"result"`
	ClusterScope *prometheus.ClusterScope `json:"clusterScope"`
	Partial      bool                     `json:"partial"`
	Hint         string                   `json:"hint"`
	Start        int64                    `json:"start"`
	End          int64                    `json:"end"`
	StepSeconds  float64                  `json:"stepSeconds"`
	Unit         string                   `json:"unit"`
	Pods         *int                     `json:"pods"`
	PodsTotal    int                      `json:"podsTotal"`
}

func (r *resourceChart) series() []promSeries {
	if r == nil || r.Result == nil {
		return nil
	}
	return r.Result.Series
}

type workloadPanel struct {
	Source string       `json:"source"`
	State  string       `json:"state"`
	Reason string       `json:"reason"`
	Unit   string       `json:"unit"`
	Series []promSeries `json:"series"`
}

type workloadScope struct {
	Mode   string `json:"mode"`
	Reason string `json:"reason"`
}

// workloadMetrics is a workload's requests and resource pressure, as
// GET /prometheus/workload/… answers (docs/workload-metrics.md).
type workloadMetrics struct {
	ResourceSource string `json:"resourceSource"`
	ScopeNotice    string `json:"scopeNotice"`
	State          string `json:"state"`
	Reason         string `json:"reason"`
	Source         string `json:"source"`
	Sources        []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		State string `json:"state"`
	} `json:"sources"`
	Pods              int                      `json:"pods"`
	PodsTotal         int                      `json:"podsTotal"`
	Start             int64                    `json:"start"`
	End               int64                    `json:"end"`
	RateWindowSeconds float64                  `json:"rateWindowSeconds"`
	Panels            map[string]workloadPanel `json:"panels"`
	History           map[string]workloadScope `json:"history"`
	Comparison        map[string]workloadPanel `json:"comparison"`
}

type hpaReplicas struct {
	Current      *promResult              `json:"current"`
	Desired      *promResult              `json:"desired"`
	ClusterScope *prometheus.ClusterScope `json:"clusterScope"`
	Partial      bool                     `json:"partial"`
}

// answer is what one read of the metrics store came back with.
type answer[T any] struct {
	data *T
	err  error
}

// promView is what the metrics store says about the open object. It reads
// only while something of it is on screen.
type promView struct {
	status     *prom.Status
	statusErr  error
	connecting bool
	asked      bool // the first discovery was asked for

	rangeIdx int
	source   string // the request source picked, "" for Radar's choice
	basics   bool   // the plain CPU and memory charts are unfolded
	sortBy   string

	charts      map[string]answer[resourceChart]
	workload    answer[workloadMetrics]
	rightsizing answer[prometheus.RightsizingResponse]
	gpu         answer[prometheus.GPUTelemetryResponse]
	hpa         answer[hpaReplicas]
	pvc         answer[prometheus.PVCUsageResponse]
	substrate   subPoolHealthState

	busy  bool
	gen   int
	due   time.Time
	hover map[string]int
}

func newPromView() *promView {
	return &promView{rangeIdx: promDefaultRange, charts: map[string]answer[resourceChart]{}, hover: map[string]int{}, sortBy: "name"}
}

// chartable is whether the store answers the curated charts.
func (v *promView) chartable() bool {
	s := v.status
	if s == nil || s.Source != nil && s.Source.Kind == "openobserve" && s.Source.Unavailable {
		return false
	}
	return s.Connected || s.GKESystemMetrics
}

func (c *Client) promRead(ctx context.Context, path string, q url.Values, out any) error {
	return c.do(ctx, http.MethodGet, path, q, out)
}

func isWorkloadMetricsKind(item KindItem) bool {
	return summaryKind(item)
}

var chartCategories = []struct{ key, label string }{
	{"cpu", "CPU"}, {"memory", "Memory"}, {"network_rx", "Net RX"}, {"network_tx", "Net TX"}, {"filesystem", "Disk I/O"},
}

// promReads are the curated reads the object has a use for.
func (d *detailState) promReads() (charts []string, workload, gpu bool) {
	if !hasCharts(d.item) {
		return nil, false, false
	}
	gpu = usesDcgmGPU(d.read.Resource, d.item.Kind)
	if d.item.Kind == "Node" {
		// A node's GPU activity is on its Overview (nodeGPUSection), as in the web UI.
		return []string{"cpu", "memory", "filesystem"}, false, false
	}
	for _, k := range chartCategories {
		charts = append(charts, k.key)
	}
	return append(charts, "restarts"), isWorkloadMetricsKind(d.item), gpu
}

// loadProm reads the object's metrics, asking Radar to look for a store the
// first time there is none.
func (a *App) loadProm(d *detailState) {
	v := d.prom
	v.gen++
	gen := v.gen
	v.busy = true
	item, ns, name := d.item, d.namespace, d.name
	charts, workload, gpu := d.promReads()
	if d.tab == tabCost {
		charts, gpu = nil, false
	}
	rng := url.Values{"range": {promRanges[v.rangeIdx]}}
	source, asked := v.source, v.asked
	v.asked = true
	go func() {
		ctx := context.Background()
		var st prom.Status
		serr := a.client.promRead(ctx, "/prometheus/status", nil, &st)
		if serr == nil && !asked && !st.Connected && !st.GKESystemMetrics && !st.Discovering {
			a.post(func() { v.connecting = true })
			var found prom.Status
			if err := a.client.send(ctx, http.MethodPost, "/prometheus/connect", url.Values{"optional": {"true"}}, nil, &found); err != nil {
				log.Printf("[nativeui] Failed to look for a metrics store: %v", err)
			} else {
				st = found
			}
		}
		next := *newPromView()
		next.status, next.statusErr = &st, serr
		if serr == nil && next.chartable() {
			a.readProm(ctx, &next, item, ns, name, charts, workload, gpu, rng, source)
		}
		a.post(func() {
			if gen != v.gen || a.detail != d {
				return
			}
			v.busy, v.connecting = false, false
			v.statusErr = serr
			if serr == nil {
				v.status = &st
			}
			v.charts, v.workload, v.gpu, v.hpa, v.pvc = next.charts, next.workload, next.gpu, next.hpa, next.pvc
			if next.rightsizing.data != nil || next.rightsizing.err != nil {
				v.rightsizing = next.rightsizing
			}
			wait := promRefresh
			if st.Discovering || v.workload.data != nil && v.workload.data.State == "detecting" {
				wait = promDetectRefresh
			}
			v.due = time.Now().Add(wait)
		})
	}()
}

func (a *App) readProm(ctx context.Context, v *promView, item KindItem, ns, name string, charts []string, workload, gpu bool, rng url.Values, source string) {
	fail := func(what string, err error) {
		if err != nil && statusCode(err) != http.StatusForbidden {
			log.Printf("[nativeui] Failed to read %s of %s %s/%s: %v", what, item.Kind, ns, name, err)
		}
	}
	type done func()
	results := make(chan done)
	n := 0
	spawn := func(f func() done) {
		n++
		go func() { results <- f() }()
	}
	for _, cat := range charts {
		path := objectPath("/prometheus/resources", item.Kind, ns, name)
		if item.Kind == "Node" {
			path = objectPath("/prometheus/resources", item.Kind, name)
		}
		q := url.Values{"category": {cat}, "range": rng["range"]}
		spawn(func() done {
			var out resourceChart
			err := a.client.promRead(ctx, path, q, &out)
			fail(cat+" metrics", err)
			return func() { v.charts[cat] = answer[resourceChart]{&out, err} }
		})
	}
	if workload {
		spawn(func() done {
			q := url.Values{"range": rng["range"]}
			if source != "" {
				q.Set("source", source)
			}
			var out workloadMetrics
			err := a.client.promRead(ctx, objectPath("/prometheus/workload", item.Kind, ns, name), q, &out)
			fail("workload metrics", err)
			return func() { v.workload = answer[workloadMetrics]{&out, err} }
		})
		spawn(func() done {
			var out prometheus.RightsizingResponse
			err := a.client.promRead(ctx, objectPath("/prometheus/rightsizing", item.Kind, ns, name), nil, &out)
			fail("rightsizing", err)
			return func() { v.rightsizing = answer[prometheus.RightsizingResponse]{&out, err} }
		})
	}
	if gpu {
		path := objectPath("/prometheus/gpu/workloads", item.Kind, ns, name)
		if item.Kind == "Node" {
			path = objectPath("/prometheus/gpu/nodes", name)
		}
		spawn(func() done {
			var out prometheus.GPUTelemetryResponse
			err := a.client.promRead(ctx, path, nil, &out)
			fail("GPU activity", err)
			return func() { v.gpu = answer[prometheus.GPUTelemetryResponse]{&out, err} }
		})
	}
	switch {
	case item.Kind == "HorizontalPodAutoscaler":
		spawn(func() done {
			var out hpaReplicas
			err := a.client.promRead(ctx, objectPath("/prometheus/hpa", ns, name), url.Values{"range": {"1h"}}, &out)
			fail("replica history", err)
			return func() { v.hpa = answer[hpaReplicas]{&out, err} }
		})
	case item.Kind == "PersistentVolumeClaim":
		spawn(func() done {
			var out prometheus.PVCUsageResponse
			err := a.client.promRead(ctx, objectPath("/prometheus/pvc", ns, name), nil, &out)
			fail("volume usage", err)
			return func() { v.pvc = answer[prometheus.PVCUsageResponse]{&out, err} }
		})
	}
	for range n {
		(<-results)()
	}
}

// connectProm looks for a metrics store because the user asked.
func (a *App) connectProm(d *detailState) {
	v := d.prom
	v.connecting = true
	go func() {
		err := a.client.send(context.Background(), http.MethodPost, "/prometheus/connect", nil, nil, nil)
		a.post(func() {
			v.connecting = false
			if err != nil {
				log.Printf("[nativeui] Failed to look for a metrics store: %v", err)
				v.statusErr = err
			}
			if a.detail == d {
				a.loadProm(d)
			}
		})
	}()
}

// usesDcgmGPU is whether DCGM Exporter could measure a GPU of the object: what
// a Node offers, or what a workload's containers ask for.
func usesDcgmGPU(obj map[string]any, kind string) bool {
	gpuKey := func(k string) bool {
		return slices.Contains([]string{"nvidia.com/gpu", "nvidia.com/gpu.shared", "nvidia.com/gpumem", "nvidia.com/gpucores", "nvidia.com/vgpu"}, k) ||
			strings.HasPrefix(k, "nvidia.com/mig-")
	}
	var spec any
	switch kind {
	case "Node":
		for k, v := range strMap(obj, "status", "capacity") {
			if gpuKey(k) && v != "0" {
				return true
			}
		}
		for k := range strMap(obj, "metadata", "labels") {
			if strings.HasPrefix(k, "nvidia.com/gpu.") || strings.HasPrefix(k, "nvidia.com/mig.") || strings.HasPrefix(k, "hami.io/") {
				return true
			}
		}
		return false
	case "Pod":
		spec = dig(obj, "spec")
	case "CronJob":
		spec = dig(obj, "spec", "jobTemplate", "spec", "template", "spec")
	default:
		spec = dig(obj, "spec", "template", "spec")
	}
	m, _ := spec.(map[string]any)
	for _, ct := range slices.Concat(list(m, "containers"), list(m, "initContainers")) {
		for _, side := range []string{"limits", "requests"} {
			for k, v := range strMap(ct, "resources", side) {
				if gpuKey(k) && v != "0" {
					return true
				}
			}
		}
	}
	return false
}

// templateLimits sum what the containers of a Pod, or of a workload's Pods,
// ask for. Sidecars run beside the containers and count; a limit counts only
// when every container has one.
func templateLimits(obj map[string]any, kind string) metricLimits {
	if kind == "Node" {
		return limitsOf(obj, kind)
	}
	path := []string{"spec", "template", "spec"}
	switch kind {
	case "Pod":
		path = []string{"spec"}
	case "CronJob":
		path = []string{"spec", "jobTemplate", "spec", "template", "spec"}
	}
	at := func(k string) []string { return append(slices.Clone(path), k) }
	cts := slices.Clone(list(obj, at("containers")...))
	for _, ct := range list(obj, at("initContainers")...) {
		if str(ct, "restartPolicy") == "Always" {
			cts = append(cts, ct)
		}
	}
	var l metricLimits
	cpuAll, memAll := true, true
	for _, ct := range cts {
		cpu, mem := quantity(dig(ct, "resources", "limits", "cpu"), true), quantity(dig(ct, "resources", "limits", "memory"), false)
		cpuAll, memAll = cpuAll && cpu > 0, memAll && mem > 0
		l.CPULimit, l.MemLimit = l.CPULimit+cpu, l.MemLimit+mem
		l.CPURequest += quantity(dig(ct, "resources", "requests", "cpu"), true)
		l.MemRequest += quantity(dig(ct, "resources", "requests", "memory"), false)
	}
	if !cpuAll {
		l.CPULimit = 0
	}
	if !memAll {
		l.MemLimit = 0
	}
	return l
}

// formatMetric writes a sample in its unit.
func formatMetric(v float64, unit string) string {
	switch unit {
	case "cores":
		switch {
		case v == 0:
			return "0"
		case v < 0.0001:
			return "<0.1m"
		case v < 0.01:
			return strconv.FormatFloat(v*1000, 'f', 1, 64) + "m"
		case v < 1:
			return strconv.FormatFloat(v*1000, 'f', 0, 64) + "m"
		}
		return strconv.FormatFloat(v, 'f', 2, 64)
	case "bytes", "bytes/s":
		rate := strings.TrimPrefix(unit, "bytes")
		units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
		i := 0
		for math.Abs(v) >= 1024 && i < len(units)-1 {
			v /= 1024
			i++
		}
		return strconv.FormatFloat(v, 'f', cond(i == 0, 0, 1), 64) + " " + units[i] + rate
	case "percent":
		return strconv.FormatFloat(v, 'f', cond(v < 10, 1, 0), 64) + "%"
	case "seconds":
		if v < 1 {
			return strconv.FormatFloat(v*1000, 'f', cond(v < 0.01, 1, 0), 64) + " ms"
		}
		return strconv.FormatFloat(v, 'f', 2, 64) + " s"
	case "requests/s":
		return strconv.FormatFloat(v, 'f', cond(v < 10, 2, 0), 64) + "/s"
	}
	return strconv.FormatFloat(v, 'f', cond(v == math.Trunc(v), 0, 2), 64)
}

// seriesNames name each series by what tells them apart.
func seriesNames(series []promSeries) []string {
	for _, key := range []string{"pod", "instance", "node"} {
		names := make([]string, len(series))
		seen := map[string]bool{}
		for i, s := range series {
			names[i] = s.Labels[key]
			seen[names[i]] = true
		}
		if !seen[""] && len(seen) == len(series) {
			return names
		}
	}
	names := make([]string, len(series))
	for i, s := range series {
		names[i] = strings.Join(pairs(s.Labels), ", ")
		if names[i] == "" {
			names[i] = cond(len(series) == 1, "usage", fmt.Sprint("series ", i+1))
		}
	}
	return names
}

// metricSummary is what a chart's samples come to.
type metricSummary struct {
	current, avg, peak float64
	ok                 bool
}

// summarize adds the series up at each moment. A moment none of them has a
// sample for is left out.
func summarize(series []promSeries) metricSummary {
	var out metricSummary
	sums := map[int64]float64{}
	for _, s := range series {
		var last *float64
		for _, p := range s.DataPoints {
			if p.Value != nil {
				sums[p.Timestamp] += *p.Value
				last = p.Value
			}
		}
		if last != nil {
			out.current += *last
			out.ok = true
		}
	}
	total := 0.0
	for _, v := range sums {
		total += v
		out.peak = max(out.peak, v)
	}
	if len(sums) > 0 {
		out.avg = total / float64(len(sums))
	}
	return out
}

func lastValue(s promSeries) (float64, bool) {
	for _, p := range slices.Backward(s.DataPoints) {
		if p.Value != nil {
			return *p.Value, true
		}
	}
	return 0, false
}

func hasSamples(series []promSeries) bool {
	return slices.ContainsFunc(series, func(s promSeries) bool { _, ok := lastValue(s); return ok })
}

// restartBucket is the restarts first seen at one sample.
type restartBucket struct {
	at, from int64
	total    int
	pods     map[string]int // "pod" or "pod / container"
}

// restartBuckets read restarts off counters that only grow within the window.
func restartBuckets(series []promSeries) []restartBucket {
	containers := map[string]bool{}
	for _, s := range series {
		containers[s.Labels["container"]] = true
	}
	by := map[int64]*restartBucket{}
	for _, s := range series {
		name := firstNonEmpty(s.Labels["pod"], "pod")
		if len(containers) > 1 && s.Labels["container"] != "" {
			name += " / " + s.Labels["container"]
		}
		var prev *promPoint
		for i := range s.DataPoints {
			p := &s.DataPoints[i]
			if p.Value == nil {
				prev = nil
				continue
			}
			if prev != nil {
				if n := int(math.Round(*p.Value - *prev.Value)); n > 0 {
					b := by[p.Timestamp]
					if b == nil {
						b = &restartBucket{at: p.Timestamp, from: prev.Timestamp, pods: map[string]int{}}
						by[p.Timestamp] = b
					}
					b.from = min(b.from, prev.Timestamp)
					b.total += n
					b.pods[name] += n
				}
			}
			prev = p
		}
	}
	out := make([]restartBucket, 0, len(by))
	for _, b := range by {
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b restartBucket) int { return int(a.at - b.at) })
	return out
}
