package nativeui

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

var timelineRanges = []struct {
	Label string
	Span  time.Duration
}{
	{"15m", 15 * time.Minute},
	{"1h", time.Hour},
	{"6h", 6 * time.Hour},
	{"24h", 24 * time.Hour},
}

const (
	timelineLimit    = 5000
	timelineMaxLanes = 12
)

// timelineView is the Timeline page.
type timelineView struct {
	rangeIdx     int
	onlyProblems bool
	query        string

	events    []TimelineEvent
	truncated bool
	from, to  time.Time
	err       error
	loaded    bool
	loading   bool
	gen       int

	table    ui.ListState
	selected int
	sort     ui.SortOrder
}

func newTimelineView() *timelineView {
	tv := &timelineView{rangeIdx: 1, selected: -1, sort: ui.SortOrder{Column: "Time", Descending: true}}
	tv.table.Selected = &tv.selected
	tv.table.Sort = &tv.sort
	return tv
}

func (a *App) loadTimeline() {
	tv := a.tl
	tv.gen++
	gen, nss := tv.gen, a.selectedNamespaces()
	to := time.Now()
	from := to.Add(-timelineRanges[tv.rangeIdx].Span)
	tv.loading = true
	go func() {
		evs, truncated, err := a.client.Timeline(context.Background(), from, to, nss, timelineLimit)
		a.post(func() {
			if gen != tv.gen {
				return
			}
			tv.loading, tv.loaded = false, true
			if err != nil {
				tv.err = err
				return
			}
			tv.events, tv.truncated, tv.from, tv.to, tv.err = evs, truncated, from, to, nil
			tv.selected = -1
		})
	}()
}

// isProblem reports whether an event is one a user looks for first: a
// Warning Event, a deletion, or an object turning unhealthy.
func (e TimelineEvent) isProblem() bool {
	return e.EventType == "Warning" || e.EventType == "delete" || e.HealthState == "unhealthy" || e.HealthState == "degraded"
}

func (e TimelineEvent) objectKey() string { return e.Kind + "/" + e.Namespace + "/" + e.Name }

// timelineLane is one object's events on the chart.
type timelineLane struct {
	Kind, Namespace, Name, APIVersion string
	Events                            []TimelineEvent
	Problems                          int
	Last                              time.Time
}

// timelineLanes groups events by object, the objects with problems first,
// then the most recently active, up to max lanes. The rest is counted.
func timelineLanes(events []TimelineEvent, maxLanes int) ([]timelineLane, int) {
	byKey := map[string]*timelineLane{}
	var keys []string
	for _, e := range events {
		k := e.objectKey()
		l, ok := byKey[k]
		if !ok {
			l = &timelineLane{Kind: e.Kind, Namespace: e.Namespace, Name: e.Name, APIVersion: e.APIVersion}
			byKey[k] = l
			keys = append(keys, k)
		}
		l.Events = append(l.Events, e)
		if e.isProblem() {
			l.Problems++
		}
		if e.Timestamp.After(l.Last) {
			l.Last = e.Timestamp
		}
	}
	lanes := make([]timelineLane, 0, len(keys))
	for _, k := range keys {
		lanes = append(lanes, *byKey[k])
	}
	slices.SortFunc(lanes, func(a, b timelineLane) int {
		if c := cmp.Compare(min(b.Problems, 1), min(a.Problems, 1)); c != 0 {
			return c
		}
		if c := b.Last.Compare(a.Last); c != 0 {
			return c
		}
		return cmp.Compare(a.Kind+a.Namespace+a.Name, b.Kind+b.Namespace+b.Name)
	})
	if len(lanes) > maxLanes {
		return lanes[:maxLanes], len(lanes) - maxLanes
	}
	return lanes, 0
}
