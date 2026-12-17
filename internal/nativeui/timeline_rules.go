package nativeui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// The Timeline's rules that need no screen: what an event is, the filters, the
// lanes' order, the markers and the arithmetic of the time strip. They follow
// packages/k8s-ui/src/components/timeline.

func (e *TimelineEvent) ms() int64 { return e.Timestamp.UnixMilli() }

// change reports a change of the object itself, against a Kubernetes Event.
func (e *TimelineEvent) change() bool { return e.Source == "informer" || e.Source == "historical" }

// historical reports an event read off the object's metadata, not watched.
func (e *TimelineEvent) historical() bool { return e.Source == "historical" }

var problemReasons = func() map[string]bool {
	m := map[string]bool{}
	for _, r := range strings.Fields(`
		BackOff CrashLoopBackOff Failed Error OOMKilling OOMKilled
		CreateContainerConfigError CreateContainerError RunContainerError
		InvalidImageName ErrImagePull ImagePullBackOff ContainerStatusUnknown
		FailedScheduling FailedMount FailedAttachVolume FailedCreate FailedDelete
		Unhealthy Killing Evicted FailedSync FailedValidation
		FailedPreStopHook FailedPostStartHook
		HostPortConflict InsufficientMemory InsufficientCPU
		NodeNotReady NetworkNotReady KubeletNotReady
		MemoryPressure DiskPressure PIDPressure NodeStatusUnknown
		ProgressDeadlineExceeded ReplicaFailure MinimumReplicasUnavailable
		FailedGetScale FailedRescale FailedUpdateScale
		FailedGetResourceMetric FailedComputeMetricsReplicas
		ProvisioningFailed FailedBinding VolumeFailedDelete
		DeadlineExceeded BackoffLimitExceeded`) {
		m[r] = true
	}
	return m
}()

// critical reports a reason that names a failure, whatever the event's type.
func (e *TimelineEvent) critical() bool { return problemReasons[e.Reason] }

func (e *TimelineEvent) problematic() bool { return e.EventType == "Warning" || e.critical() }

// eventSource is which events the Timeline shows.
type eventSource string

const (
	sourceAll     eventSource = ""
	sourceChanges eventSource = "changes"
	sourceEvents  eventSource = "k8s_events"
)

type timelineFilter struct {
	source      eventSource
	problems    bool
	kinds       []string
	hideDeleted bool
}

func (e *TimelineEvent) unhealthyChange() bool {
	return e.change() && (e.HealthState == "unhealthy" || e.HealthState == "degraded")
}

func (f timelineFilter) admits(e *TimelineEvent) bool {
	if f.hideDeleted && e.EventType == "delete" {
		return false
	}
	if len(f.kinds) > 0 && !slices.Contains(f.kinds, e.Kind) {
		return false
	}
	warning := e.EventType == "Warning"
	switch {
	case f.problems && f.source == sourceChanges:
		return e.unhealthyChange()
	case f.problems && f.source == sourceEvents:
		return warning
	case f.problems:
		return warning || e.unhealthyChange()
	case f.source == sourceChanges:
		return e.change()
	case f.source == sourceEvents:
		return e.Source == "k8s_event"
	}
	return true
}

func (f timelineFilter) active() bool { return f.source != sourceAll || f.problems || len(f.kinds) > 0 }

// describe says what is filtered, for the empty states.
func (f timelineFilter) describe(search string) string {
	var parts []string
	if s := strings.TrimSpace(search); s != "" {
		parts = append(parts, fmt.Sprintf("search %q", s))
	}
	n := 0
	if f.source != sourceAll {
		n++
	}
	if f.problems {
		n++
	}
	if n > 0 {
		parts = append(parts, plural(n, "activity filter", "activity filters"))
	}
	if len(f.kinds) > 0 {
		parts = append(parts, plural(len(f.kinds), "kind", "kinds"))
	}
	if f.hideDeleted {
		parts = append(parts, "deleted hidden")
	}
	return strings.Join(parts, " · ")
}

func (e *TimelineEvent) mentions(lower string) bool {
	if lower == "" {
		return true
	}
	for _, s := range []string{e.Name, e.Kind, e.Namespace, e.Reason, e.Message} {
		if strings.Contains(strings.ToLower(s), lower) {
			return true
		}
	}
	return e.Diff != nil && strings.Contains(strings.ToLower(e.Diff.Summary), lower)
}

type activityStats struct{ total, changes, events, warnings, unhealthy int }

func statsOf(events []*TimelineEvent) activityStats {
	s := activityStats{total: len(events)}
	for _, e := range events {
		if e.change() {
			s.changes++
		}
		if e.Source == "k8s_event" {
			s.events++
		}
		if e.EventType == "Warning" {
			s.warnings++
		}
		if e.unhealthyChange() {
			s.unhealthy++
		}
	}
	return s
}

func (s activityStats) problems(source eventSource) int {
	switch source {
	case sourceChanges:
		return s.unhealthy
	case sourceEvents:
		return s.warnings
	}
	return s.warnings + s.unhealthy
}

var timelineKinds = []string{"Deployment", "Pod", "Service", "ConfigMap", "Ingress", "Gateway", "HTTPRoute", "GRPCRoute",
	"TCPRoute", "UDPRoute", "TLSRoute", "ReplicaSet", "DaemonSet", "StatefulSet"}

func kindOptions(events []*TimelineEvent) []string {
	seen := map[string]bool{}
	for _, k := range timelineKinds {
		seen[k] = true
	}
	var extra []string
	for _, e := range events {
		if e.Kind != "" && !seen[e.Kind] {
			seen[e.Kind] = true
			extra = append(extra, e.Kind)
		}
	}
	slices.Sort(extra)
	return append(slices.Clone(timelineKinds), extra...)
}

// msRange is a stretch of time, in Unix milliseconds.
type msRange struct{ from, to int64 }

func (r msRange) width() int64       { return r.to - r.from }
func (r msRange) holds(t int64) bool { return t >= r.from && t <= r.to }

// x is where t falls in the range, in percent.
func (r msRange) x(t int64) float32 {
	if r.width() <= 0 {
		return 0
	}
	return float32(float64(t-r.from) / float64(r.width()) * 100)
}

const (
	minuteMs int64 = 60_000
	hourMs         = 60 * minuteMs
	dayMs          = 24 * hourMs

	// minWindowMs is as far as the lanes zoom in.
	minWindowMs = 15 * minuteMs
	// latchMs is how near to now a window's end follows it.
	latchMs = minuteMs
)

func laneKindScore(kind string) int {
	switch kind {
	case "Application", "Kustomization", "HelmRelease":
		return 55
	case "GitRepository", "OCIRepository", "HelmRepository":
		return 52
	case "Deployment", "Rollout", "StatefulSet", "DaemonSet":
		return 50
	case "Service", "Ingress", "Gateway":
		return 45
	case "HTTPRoute", "GRPCRoute", "TCPRoute", "TLSRoute", "UDPRoute":
		return 42
	case "Job", "CronJob", "Workflow", "CronWorkflow":
		return 40
	case "Pod":
		return 30
	case "HorizontalPodAutoscaler":
		return 25
	case "ReplicaSet":
		return 20
	case "ConfigMap", "Secret", "PersistentVolumeClaim":
		return 10
	}
	return 15
}

// laneScore is how much a lane deserves the top: what it is, and how much went
// on and went wrong lately in it and right below it. An application scores as
// its best member.
func laneScore(l *timelineLane, now int64) int {
	if l.app {
		best := 0
		for i, c := range l.children {
			if s := laneScore(c, now); i == 0 || s > best {
				best = s
			}
		}
		return best
	}
	var last5, last30, problems, adds, deletes, updates int
	count := func(events []*TimelineEvent) {
		for _, e := range events {
			switch age := now - e.ms(); {
			case age < 5*minuteMs:
				last5++
			case age < 30*minuteMs:
				last30++
			}
			if e.problematic() {
				problems++
			}
			switch e.EventType {
			case "add":
				adds++
			case "delete":
				deletes++
			case "update":
				updates++
			}
		}
	}
	count(l.events)
	for _, c := range l.children {
		count(c.events)
	}
	operations := min(adds, 1) + min(deletes, 1) + min(updates, 1)
	s := laneKindScore(l.kind) + min(last5*30, 150) + min(last30*10, 50) + min(problems*40, 200) +
		operations*10 + min(adds*3, 30) + min(deletes*5, 30)
	if len(l.children) > 0 {
		s += 10
	}
	if len(l.events) == 0 {
		s -= 30
	}
	switch l.namespace {
	case "kube-system", "kube-public", "kube-node-lease", "gke-managed-system":
		s -= 30
	}
	if updates > 10 && operations == 1 {
		s -= min(updates, 40)
	}
	return s
}

type timelineSort string

const (
	sortImportance timelineSort = "importance"
	sortRecent     timelineSort = "recent"
	sortName       timelineSort = "name"
)

func sortLanes(lanes []*timelineLane, by timelineSort, window msRange) []*timelineLane {
	out := slices.Clone(lanes)
	switch by {
	case sortRecent:
		recency := make(map[*timelineLane]int64, len(out))
		for _, l := range out {
			in, overall := int64(math.MinInt64), int64(math.MinInt64)
			for _, e := range l.everything() {
				overall = max(overall, e.ms())
				if window.holds(e.ms()) {
					in = max(in, e.ms())
				}
			}
			recency[l] = cond(in != math.MinInt64, in, overall)
		}
		slices.SortStableFunc(out, func(a, b *timelineLane) int {
			return cmp.Or(cmp.Compare(recency[b], recency[a]), cmp.Compare(b.score, a.score))
		})
	case sortName:
		slices.SortStableFunc(out, func(a, b *timelineLane) int {
			return cmp.Or(cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)), cmp.Compare(a.namespace, b.namespace))
		})
	default:
		slices.SortStableFunc(out, func(a, b *timelineLane) int { return cmp.Compare(b.score, a.score) })
	}
	return out
}

// mergeOrder keeps the lanes where they are while the Timeline is live, and
// puts a new one after the lane it ranks below: rows that swap places under the
// pointer cannot be read.
func mergeOrder(prev, fresh []string) []string {
	had, has := map[string]bool{}, map[string]bool{}
	for _, id := range prev {
		had[id] = true
	}
	for _, id := range fresh {
		has[id] = true
	}
	after := map[string][]string{}
	var out []string
	last := ""
	for _, id := range fresh {
		switch {
		case had[id]:
			last = id
		case last == "":
			out = append(out, id)
		default:
			after[last] = append(after[last], id)
		}
	}
	for _, id := range prev {
		if has[id] {
			out = append(append(out, id), after[id]...)
		}
	}
	return out
}

const (
	clusterGap  = 1.4
	clusterSpan = 2 * clusterGap
)

// eventCluster is one marker: an event, or several too close to tell apart.
type eventCluster struct {
	x      float32
	events []*TimelineEvent
	// top is the event the marker looks like.
	top *TimelineEvent
}

func eventRank(e *TimelineEvent) int {
	switch {
	case e.problematic():
		return 3
	case e.change() && e.EventType == "delete":
		return 2
	case e.change() && e.EventType == "add":
		return 1
	}
	return 0
}

func clusterEvents(events []*TimelineEvent, window msRange) []eventCluster {
	in := make([]*TimelineEvent, 0, len(events))
	for _, e := range events {
		if window.holds(e.ms()) {
			in = append(in, e)
		}
	}
	slices.SortStableFunc(in, func(a, b *TimelineEvent) int { return cmp.Compare(a.ms(), b.ms()) })
	var out []eventCluster
	var sum, start, last float32
	for _, e := range in {
		x := window.x(e.ms())
		if n := len(out); n > 0 && x-last < clusterGap && x-start <= clusterSpan {
			c := &out[n-1]
			c.events = append(c.events, e)
			sum += x
			c.x = sum / float32(len(c.events))
			if eventRank(e) > eventRank(c.top) {
				c.top = e
			}
		} else {
			out = append(out, eventCluster{x: x, events: []*TimelineEvent{e}, top: e})
			sum, start = x, x
		}
		last = x
	}
	return out
}

func (e *TimelineEvent) breakdownLabel() string {
	switch {
	case e.problematic():
		return firstNonEmpty(e.Reason, "Warning")
	case e.change():
		switch e.EventType {
		case "add":
			return "Created"
		case "delete":
			return "Deleted"
		case "update":
			return "Modified"
		}
		return "Changed"
	}
	return firstNonEmpty(e.Reason, "Event")
}

func (c eventCluster) tooltip(now time.Time) string {
	if len(c.events) == 1 {
		return c.top.markerTooltip(now)
	}
	type group struct {
		label       string
		count, rank int
	}
	var groups []*group
	byLabel := map[string]*group{}
	for _, e := range c.events {
		label := e.breakdownLabel()
		g := byLabel[label]
		if g == nil {
			g = &group{label: label}
			byLabel[label] = g
			groups = append(groups, g)
		}
		g.count++
		g.rank = max(g.rank, eventRank(e))
	}
	slices.SortFunc(groups, func(a, b *group) int {
		return cmp.Or(cmp.Compare(b.rank, a.rank), cmp.Compare(b.count, a.count), cmp.Compare(a.label, b.label))
	})
	lines := []string{fmt.Sprintf("%d events", len(c.events))}
	more := 0
	for i, g := range groups {
		if i < 5 {
			lines = append(lines, fmt.Sprintf("%d× %s", g.count, g.label))
		} else {
			more += g.count
		}
	}
	if more > 0 {
		lines = append(lines, fmt.Sprintf("…and %d more", more))
	}
	return strings.Join(append(lines, "click to browse"), "\n")
}

func (e *TimelineEvent) markerTooltip(now time.Time) string {
	parts := []string{cond(e.problematic(), "⚠ ", "● ") + e.breakdownLabel()}
	if e.Message != "" {
		msg := []rune(e.Message)
		parts = append(parts, cond(len(msg) > 110, string(msg[:min(len(msg), 110)])+"…", e.Message))
	}
	parts = append(parts, ago(e.Timestamp))
	if e.historical() {
		parts = append(parts, "(from metadata)")
	}
	return strings.Join(parts, " · ")
}

// bySeverity is how a cluster's events are listed, the first one chosen.
func bySeverity(events []*TimelineEvent) []*TimelineEvent {
	return slices.SortedStableFunc(slices.Values(events), func(a, b *TimelineEvent) int { return eventRank(b) - eventRank(a) })
}

// axisTicks are round times across the window, ten at most.
func axisTicks(window msRange) []int64 {
	if window.width() <= 0 {
		return nil
	}
	target := float64(window.width()) / 10
	step := int64(math.Ceil(target/float64(365*dayMs))) * 365 * dayMs
	for _, n := range []int64{minuteMs, 2 * minuteMs, 5 * minuteMs, 10 * minuteMs, 15 * minuteMs, 30 * minuteMs,
		hourMs, 2 * hourMs, 3 * hourMs, 6 * hourMs, 12 * hourMs,
		dayMs, 2 * dayMs, 7 * dayMs, 14 * dayMs, 30 * dayMs, 90 * dayMs, 180 * dayMs, 365 * dayMs} {
		if float64(n) >= target {
			step = n
			break
		}
	}
	var out []int64
	for t := (window.from + step - 1) / step * step; t <= window.to; t += step {
		out = append(out, t)
	}
	return out
}

func axisTime(ms int64, now time.Time) string {
	t := time.UnixMilli(ms)
	y, m, d := t.Date()
	if ny, nm, nd := now.Date(); y == ny && m == nm && d == nd {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

func stampTime(ms int64) string { return time.UnixMilli(ms).Format("Jan 2, 15:04") }
func hhmm(ms int64) string      { return time.UnixMilli(ms).Format("15:04") }
func pillTime(ms int64) string  { return time.UnixMilli(ms).Format("Jan 2 15:04") }

// clampSelection keeps the loaded range at least a minute wide and inside what
// is recorded, its end fixed.
func clampSelection(sel, domain msRange) msRange {
	if sel.from > sel.to {
		sel.from, sel.to = sel.to, sel.from
	}
	width := max(min(minuteMs, domain.width()), min(sel.width(), domain.width()))
	sel.from = sel.to - width
	return clampWindow(sel, domain)
}

// clampWindow moves a window inside bounds, and narrows it only when it is
// wider than them.
func clampWindow(w, bounds msRange) msRange {
	if w.width() >= bounds.width() {
		return bounds
	}
	if d := bounds.from - w.from; d > 0 {
		w.from, w.to = w.from+d, w.to+d
	}
	if d := w.to - bounds.to; d > 0 {
		w.from, w.to = w.from-d, w.to-d
	}
	return w
}

// extendSelection widens the loaded range by half toward the past or now.
func extendSelection(sel, domain msRange, past bool) msRange {
	by := sel.width() / 2
	if past {
		sel.from = max(domain.from, sel.from-by)
	} else {
		sel.to = min(domain.to, sel.to+by)
	}
	return sel
}

func zoomWindow(w msRange, factor float64, bounds msRange) msRange {
	width := max(minWindowMs, min(int64(float64(w.width())*factor), bounds.width()))
	return clampWindow(msRange{w.to - width, w.to}, bounds)
}

func wheelZoomFactor(dy float32) float64 {
	return math.Exp(float64(min(max(dy, -100), 100)) * 0.0025)
}

var windowRungs = []int64{minWindowMs, 30 * minuteMs, hourMs, 2 * hourMs, 6 * hourMs, 12 * hourMs,
	dayMs, 2 * dayMs, 7 * dayMs, 14 * dayMs, 30 * dayMs}

// nextWindow is the next round window size up or down, up to limit.
func nextWindow(width int64, wider bool, limit int64) int64 {
	if limit < windowRungs[0] {
		return min(width, limit)
	}
	if wider {
		for _, r := range windowRungs {
			if r <= limit && float64(r) > float64(width)*1.05 {
				return r
			}
		}
		return limit
	}
	for _, r := range slices.Backward(windowRungs) {
		if r <= limit && float64(r) < float64(width)*0.95 {
			return r
		}
	}
	return windowRungs[0]
}

// resizeWindow gives the window a width, its end fixed until its start reaches
// the query's.
func resizeWindow(w msRange, width int64, query msRange) msRange {
	width = min(width, query.width())
	from := w.to - width
	if from < query.from {
		return msRange{query.from, min(query.to, query.from+width)}
	}
	return msRange{from, w.to}
}

func formatWindow(ms int64) string {
	if m := (ms + minuteMs/2) / minuteMs; m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	n, unit := float64(ms)/float64(hourMs), "h"
	if n >= 24 {
		n, unit = float64(ms)/float64(dayMs), "d"
	}
	if n == math.Trunc(n) {
		return fmt.Sprintf("%.0f%s", n, unit)
	}
	return fmt.Sprintf("%.1f%s", n, unit)
}

type timeBucket struct {
	from, to        int64
	total, warnings int
}

// bucketSize is how much time one bar of the strip stands for: fine enough for
// the window the lanes show, without more bars than fit.
func bucketSize(window, query int64) int64 {
	size := dayMs
	for _, r := range []int64{minuteMs, 5 * minuteMs, 10 * minuteMs, 30 * minuteMs, hourMs, 2 * hourMs, 3 * hourMs, 6 * hourMs, 12 * hourMs} {
		if window/r <= 256 {
			size = r
			break
		}
	}
	const maxBars = 512
	return max(size, (query+maxBars*minuteMs-1)/(maxBars*minuteMs)*minuteMs)
}

func bucketEvents(events []*TimelineEvent, size int64, r msRange) []timeBucket {
	byStart := map[int64]*timeBucket{}
	for _, e := range events {
		at := e.ms() / size * size
		if at+size <= r.from || at >= r.to {
			continue
		}
		b := byStart[at]
		if b == nil {
			b = &timeBucket{from: at, to: at + size}
			byStart[at] = b
		}
		b.total++
		if e.EventType == "Warning" {
			b.warnings++
		}
	}
	out := make([]timeBucket, 0, len(byStart))
	for _, b := range byStart {
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b timeBucket) int { return cmp.Compare(a.from, b.from) })
	return out
}

func barHeight(total, most int, track float32) float32 {
	if total <= 0 || most <= 0 {
		return 0
	}
	h := float32(math.Sqrt(float64(total)/float64(most))) * track
	return max(max(2, track*0.08), min(track, h))
}

type timePreset struct {
	label string
	ms    int64
}

func timePresets(domain int64) []timePreset {
	var out []timePreset
	for _, p := range []timePreset{{"1h", hourMs}, {"6h", 6 * hourMs}, {"24h", dayMs}, {"7d", 7 * dayMs}, {"30d", 30 * dayMs}} {
		if p.ms <= domain || len(out) == 0 {
			out = append(out, p)
		}
	}
	return append(out, timePreset{"All", domain})
}
