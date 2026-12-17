package nativeui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// The health bars of the Timeline's lanes, as the web UI derives them
// (packages/k8s-ui/src/components/timeline/shared.tsx).

type healthSpan struct {
	from, to int64
	health   string
}

// laneHealth is one object's health over the window.
type laneHealth struct {
	spans []healthSpan
	// created is when the object was created, 0 when no event says so.
	created int64
}

// rollout reports a workload replacing its Pods: the updated count moved and
// the ready one did not. Being short of replicas is then expected.
func (e *TimelineEvent) rollout() bool {
	switch e.Kind {
	case "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet", "Rollout":
	default:
		return false
	}
	if e.Diff == nil {
		return false
	}
	updated, ready := false, false
	for _, f := range e.Diff.Fields {
		switch f.Path {
		case "status.updatedReplicas", "status.updatedNumberScheduled":
			updated = true
		case "status.readyReplicas", "status.numberReady":
			ready = true
		}
	}
	return updated && !ready
}

func (e *TimelineEvent) effectiveHealth() string {
	h := e.HealthState
	if h == "" {
		h = cond(e.problematic(), "unhealthy", "healthy")
	}
	if h == "degraded" && e.rollout() {
		return "rolling"
	}
	return h
}

// healthOf is the health of one object from its own lane's events. start and
// now bound what is known.
func healthOf(l *timelineLane, events []*TimelineEvent, start, now int64) laneHealth {
	if len(events) == 0 {
		return laneHealth{}
	}
	byTime := func(a, b *TimelineEvent) int { return cmp.Compare(a.ms(), b.ms()) }
	all := slices.SortedStableFunc(slices.Values(events), byTime)
	var changes []*TimelineEvent
	var out laneHealth
	for _, e := range all {
		if out.created == 0 && e.CreatedAt != nil {
			out.created = e.CreatedAt.UnixMilli()
		}
		if e.change() {
			changes = append(changes, e)
		}
	}
	// A child's deletion is not the lane's own end.
	own := func(e *TimelineEvent) bool {
		return e.Kind == l.kind && e.Namespace == l.namespace && e.Name == l.name
	}
	from, until, deleted := start, now, false
	switch {
	case out.created != 0:
		from = out.created
	case len(changes) > 0 && (changes[0].EventType == "add" || changes[0].Reason == "created"):
		from = changes[0].ms()
	}
	for _, e := range changes {
		if e.EventType == "delete" && own(e) {
			until, deleted = e.ms(), true
			break
		}
	}
	current := ""
	spanStart := max(from, start)
	for _, e := range changes {
		t := e.ms()
		if t < from || t > until || (e.EventType == "delete" && !own(e)) {
			continue
		}
		h := e.effectiveHealth()
		if t >= start && current != "" && h != current {
			out.spans = append(out.spans, healthSpan{spanStart, t, current})
			spanStart = t
		}
		current = h
	}
	switch {
	case current != "":
		out.spans = append(out.spans, healthSpan{spanStart, min(until, now), current})
	case out.created != 0 && !deleted && spanStart < now:
		out.spans = append(out.spans, healthSpan{spanStart, now, "healthy"})
	}
	return out
}

// healthSegment is a stretch of a collapsed lane's bar: how many of its members
// were in which state. health is "mixed" when some are well and some are not.
type healthSegment struct {
	from, to int64
	health   string
	total    int
	byState  map[string][]string
}

func healthFamily(state string) string {
	switch state {
	case "degraded", "unhealthy":
		return "bad"
	case "rolling":
		return "rolling"
	}
	return "ok"
}

// memberHealth sweeps the health of the objects at the bottom of a lane's tree
// into segments: an object in between is only as healthy as what it runs.
func memberHealth(l *timelineLane, r msRange, now int64) []healthSegment {
	type member struct {
		name  string
		spans []healthSpan
	}
	var members []member
	walkLanes([]*timelineLane{l}, func(l *timelineLane) {
		if len(l.children) > 0 {
			return
		}
		if h := healthOf(l, l.events, r.from, now); len(h.spans) > 0 {
			members = append(members, member{l.name, h.spans})
		}
	})
	edges := []int64{r.from, r.to}
	for _, m := range members {
		for _, s := range m.spans {
			for _, t := range []int64{s.from, s.to} {
				if t > r.from && t < r.to {
					edges = append(edges, t)
				}
			}
		}
	}
	slices.Sort(edges)
	edges = slices.Compact(edges)
	var out []healthSegment
	for i := 0; i+1 < len(edges); i++ {
		seg := healthSegment{from: edges[i], to: edges[i+1], byState: map[string][]string{}}
		for _, m := range members {
			for _, s := range m.spans {
				if s.from <= seg.from && seg.from < s.to {
					seg.total++
					seg.byState[s.health] = append(seg.byState[s.health], m.name)
					break
				}
			}
		}
		if seg.total == 0 {
			continue
		}
		seg.health = segmentHealth(seg.byState)
		if n := len(out); n > 0 && out[n-1].to == seg.from && out[n-1].health == seg.health &&
			maps.EqualFunc(out[n-1].byState, seg.byState, slices.Equal) {
			out[n-1].to = seg.to
			continue
		}
		out = append(out, seg)
	}
	return out
}

func segmentHealth(byState map[string][]string) string {
	family := ""
	for s := range byState {
		f := healthFamily(s)
		if family != "" && f != family {
			return "mixed"
		}
		family = f
	}
	switch family {
	case "bad":
		return cond(len(byState["unhealthy"]) > 0, "unhealthy", "degraded")
	case "rolling":
		return "rolling"
	}
	// The state most members are in; a tie reads as healthy.
	best, n, tie := "", 0, false
	for s, names := range byState {
		switch {
		case len(names) > n:
			best, n, tie = s, len(names), false
		case len(names) == n:
			tie = true
		}
	}
	if tie {
		return "healthy"
	}
	return best
}

func (s healthSegment) tooltip() string {
	if s.health != "mixed" {
		parts := []string{fmt.Sprintf("%s · %d/%d", s.health, len(s.byState[s.health]), s.total)}
		for _, state := range slices.Sorted(maps.Keys(s.byState)) {
			if state != s.health {
				parts = append(parts, fmt.Sprintf("%d %s", len(s.byState[state]), state))
			}
		}
		return strings.Join(parts, " · ")
	}
	names := map[string][]string{}
	for _, state := range slices.Sorted(maps.Keys(s.byState)) {
		f := healthFamily(state)
		names[f] = append(names[f], s.byState[state]...)
	}
	parts := []string{"mixed"}
	if bad := names["bad"]; len(bad) > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d %s: %s", len(bad), s.total,
			cond(len(s.byState["unhealthy"]) > 0, "unhealthy", "degraded"), firstNames(bad)))
	}
	if r := names["rolling"]; len(r) > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d rolling: %s", len(r), s.total, firstNames(r)))
	}
	if ok := names["ok"]; len(ok) > 0 {
		parts = append(parts, fmt.Sprintf("%d healthy/idle", len(ok)))
	}
	return strings.Join(parts, " · ")
}

func firstNames(names []string) string {
	if len(names) <= 3 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s, +%d more", strings.Join(names[:3], ", "), len(names)-3)
}

// createdBefore is how long ago an object from before the window was made.
func createdBefore(created int64, now time.Time) string {
	t := time.UnixMilli(created)
	h := now.Sub(t).Hours()
	switch {
	case h < 24:
		return fmt.Sprintf("%.0fh ago", h)
	case h < 24*7:
		return fmt.Sprintf("%.0fd ago", h/24)
	}
	return t.Format("Jan 2")
}
