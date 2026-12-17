package nativeui

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// The Recent changes card: the objects changed last, each on its own lane of
// a short time track.

// homeQuietKinds change on their own, or as part of another object's change.
var homeQuietKinds = map[string]bool{
	"Pod": true, "ReplicaSet": true, "Event": true, "Endpoints": true, "EndpointSlice": true,
	"Lease": true, "Node": true, "ControllerRevision": true,
}

const (
	homeLanes      = 4
	homeLaneHeight = 32
	homeLaneSlots  = 120
)

var homeSpans = []struct {
	d     time.Duration
	label string
}{{5 * time.Minute, "5m ago"}, {15 * time.Minute, "15m ago"}, {time.Hour, "1h ago"}, {6 * time.Hour, "6h ago"}, {homeDay, "24h ago"}}

type changeLane struct {
	kind, namespace, name string
	events                []*TimelineEvent // newest first
}

func relevantChanges(events []TimelineEvent, now time.Time) []*TimelineEvent {
	var out []*TimelineEvent
	for i := range events {
		e := &events[i]
		if e.Source == "k8s_event" || e.Owner != nil || homeQuietKinds[e.Kind] || now.Sub(e.Timestamp) > homeDay {
			continue
		}
		out = append(out, e)
	}
	return out
}

// changeLanes groups changes by object, the one changed last first.
func changeLanes(events []*TimelineEvent) []*changeLane {
	byKey := map[string]*changeLane{}
	var out []*changeLane
	for _, e := range events {
		key := e.APIVersion + "|" + e.Kind + "|" + e.Namespace + "|" + e.Name
		l := byKey[key]
		if l == nil {
			l = &changeLane{kind: e.Kind, namespace: e.Namespace, name: e.Name}
			byKey[key] = l
			out = append(out, l)
		}
		l.events = append(l.events, e)
	}
	return out
}

// laneSpan is the shortest track that holds every lane shown.
func laneSpan(lanes []*changeLane, now time.Time) int {
	for i, s := range homeSpans {
		if !slices.ContainsFunc(lanes[:min(homeLanes, len(lanes))], func(l *changeLane) bool { return now.Sub(l.events[0].Timestamp) > s.d }) {
			return i
		}
	}
	return len(homeSpans) - 1
}

type laneMark struct {
	event *TimelineEvent
	at    float32 // 0 is the track's start, 1 is now
}

// laneMarks puts one mark in each slot of the track: what was created or
// deleted outranks updates, and then the newest wins.
func laneMarks(events []*TimelineEvent, now time.Time, span time.Duration) []laneMark {
	slots := map[int]*TimelineEvent{}
	var order []int
	for _, e := range events {
		age := max(now.Sub(e.Timestamp), 0)
		if age > span {
			continue
		}
		slot := int(float64(age) / float64(span) * (homeLaneSlots - 1))
		held := slots[slot]
		if held == nil {
			order = append(order, slot)
		}
		if held == nil || held.EventType == "update" && e.EventType != "update" {
			slots[slot] = e
		}
	}
	slices.Sort(order)
	var out []laneMark
	for _, slot := range slices.Backward(order) {
		e := slots[slot]
		out = append(out, laneMark{e, 1 - float32(max(now.Sub(e.Timestamp), 0))/float32(span)})
	}
	return out
}

func changeText(e *TimelineEvent) string {
	switch e.EventType {
	case "add":
		return "created"
	case "delete":
		return "deleted"
	}
	if e.Diff != nil && e.Diff.Summary != "" {
		return e.Diff.Summary
	}
	return "updated"
}

func changeMark(pt *ui.Painter, e *TimelineEvent, x, y float32) {
	color := rgbHex(0x3B82F6)
	if e.problematic() {
		color = rgbHex(0xF59E0B)
	}
	if e.EventType != "add" && e.EventType != "delete" {
		pt.Fill(ui.Rect{X: x - 3, Y: y - 3, W: 6, H: 6}, color, 3)
		return
	}
	for i := range 8 {
		half := float32(i+1) / 2
		row := y - 4 + float32(i)
		if e.EventType == "delete" {
			row = y + 3 - float32(i)
		}
		pt.Fill(ui.Rect{X: x - half, Y: row, W: 2 * half, H: 1}, color, 0)
	}
}

func (a *App) recentChangesCard() *homeCard {
	ch := &a.home.changes
	if !ch.ok && ch.err == nil {
		return nil
	}
	now := time.Now()
	relevant := relevantChanges(ch.events, now)
	card := &homeCard{title: "Recent changes", art: "changes", tone: toneInfo, open: func() { a.setKind(pageTimeline) }}
	if !ch.ok {
		card.tone, card.status = toneQuiet, "Couldn't check"
		card.body = func(c *ui.Context, p *palette) {
			cardNote(c, "Radar couldn’t read its change history, so this isn’t a quiet-day verdict.", p.Text2)
		}
		return card
	}
	if ch.err != nil {
		card.partial = "the timeline didn’t refresh"
	}
	if len(relevant) == 0 {
		card.calm = true
		card.calmText = cond(ch.truncated, "No changes among the newest events Radar read. Open the timeline for the full day.", "Radar recorded no changes in the last 24 hours.")
		card.body = func(c *ui.Context, p *palette) {
			cardNote(c, "Pods, nodes and objects another object owns aren’t shown, and Radar records only while it runs.", p.Text3)
		}
		return card
	}
	card.status = cond(ch.truncated, "newest ", "") + plural(len(relevant), "change", "changes") + " in 24h"
	lanes := changeLanes(relevant)
	card.body = func(c *ui.Context, p *palette) {
		span := homeSpans[laneSpan(lanes, now)]
		cols := func(left, mid, right func()) ui.Element {
			return ui.Row(c).Gap(10).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Column(c).Grow(56).Basis(0).MinWidth(0).Children(left)
				ui.Row(c).Grow(44).Basis(0).MinWidth(0).Children(mid)
				ui.Row(c).Width(28).Justify(ui.End).Shrink(0).Children(right)
			})
		}
		for _, l := range lanes[:min(homeLanes, len(lanes))] {
			marks := laneMarks(l.events, now, span.d)
			latest := l.events[0]
			cols(func() {
				ui.Text(c, l.name).FontSize(11).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle()
				ui.Text(c, l.kind).FontSize(10).TextColor(p.Text3).SingleLine()
			}, func() {
				ui.Box(c).Grow(1).Height(14).Draw(func(pt *ui.Painter, r ui.Rect) {
					pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H/2, W: r.W, H: 1}, p.Border.Alpha(0.7), 0)
					for _, m := range marks {
						changeMark(pt, m.event, min(max(r.X+m.at*r.W, r.X+5), r.X+r.W-5), r.Y+r.H/2)
					}
				})
			}, func() {
				ui.Text(c, compactAge(latest.Timestamp)).FontSize(11).TextColor(p.Text3)
			}).Height(homeLaneHeight).Tooltip(fmt.Sprintf("%s %s · %s · %s ago", l.kind, l.name, changeText(latest), compactAge(latest.Timestamp)))
		}
		cols(func() {
			if shown := min(homeLanes, len(lanes)); len(lanes) > shown {
				ui.Text(c, fmt.Sprintf("Newest %d of the %s objects that changed", shown, groupedInt(len(lanes)))).FontSize(10).TextColor(p.Text3).SingleLine()
			}
		}, func() {
			ui.Text(c, span.label).FontSize(10).TextColor(p.Text3)
			ui.Box(c).Grow(1)
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(toneFill(p, toneOK))
				ui.Text(c, "now").FontSize(10).TextColor(p.Text3)
			})
		}, func() {})
	}
	return card
}
