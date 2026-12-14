package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (tv *timelineView) shown() []TimelineEvent {
	q := strings.ToLower(strings.TrimSpace(tv.query))
	out := make([]TimelineEvent, 0, len(tv.events))
	for _, e := range tv.events {
		if !tv.filter.admits(e) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Kind+" "+e.Namespace+" "+e.Name+" "+e.Reason+" "+e.Message), q) {
			continue
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b TimelineEvent) int { return b.Timestamp.Compare(a.Timestamp) })
	return out
}

// eventFilter is the web timeline's chip row: everything, Radar's recorded
// changes, Kubernetes Events, or problems only.
type eventFilter int

const (
	filterAll eventFilter = iota
	filterChanges
	filterK8sEvents
	filterProblems
)

func (f eventFilter) admits(e TimelineEvent) bool {
	switch f {
	case filterChanges:
		return e.Source != "k8s_event"
	case filterK8sEvents:
		return e.Source == "k8s_event"
	case filterProblems:
		return e.isProblem()
	}
	return true
}

func (a *App) timelinePage(c *ui.Context, tk *theme.Tokens) {
	tv := a.tl
	events := tv.shown()
	p := a.pal()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Shrink(0).Padding(12, 16).Gap(12).AlignItems(ui.Center).Background(p.Well).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			opts := make([]field.SelectOption, len(timelineRanges))
			for i, r := range timelineRanges {
				opts[i] = field.SelectOption{Value: r.Label, Label: "Last " + r.Label}
			}
			sel := timelineRanges[tv.rangeIdx].Label
			ui.Box(c.Key("tl-range")).Width(130).Children(func() {
				if field.Select(c, &sel, field.SelectProps{Options: opts}).Changed() {
					for i, r := range timelineRanges {
						if r.Label == sel && i != tv.rangeIdx {
							tv.rangeIdx = i
							a.loadTimeline()
						}
					}
				}
			})
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "Timeline").FontSize(15).FontWeight(600).TextColor(p.Text)
				sub := "Loading…"
				if tv.loaded && tv.err == nil {
					sub = fmt.Sprintf("%d events in the last %s", len(tv.events), timelineRanges[tv.rangeIdx].Label)
					if tv.truncated {
						sub += fmt.Sprintf(" (the newest %d; the range holds more)", timelineLimit)
					}
				}
				ui.Text(c, sub).FontSize(13).TextColor(p.Text2).SingleLine()
			})
			if tv.loading {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			} else if a.iconButton(c.Key("tl-refresh"), lucide.RefreshCw(), "Refresh", p.Text3) {
				a.loadTimeline()
			}
		})
		ui.Row(c).Shrink(0).Padding(10, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Box(c.Key("tl-search")).Width(260).Children(func() {
				field.SearchBar(c, &tv.query, field.SearchBarProps{Placeholder: "Search..."})
			})
			counts := [4]int{}
			for _, e := range tv.events {
				for f := filterAll; f <= filterProblems; f++ {
					if f.admits(e) {
						counts[f]++
					}
				}
			}
			for f, label := range []string{"All", "Changes", "K8s Events", "Problems"} {
				a.filterChip(c.Key("tl-chip:"+label), label, counts[f], eventFilter(f) == filterProblems, &tv.filter, eventFilter(f))
			}
			ui.Box(c).Grow(1)
			if tv.loaded {
				ui.Text(c, fmt.Sprintf("Showing %s", plural(len(events), "event", "events"))).FontSize(13).TextColor(p.Text2)
			}
		})
		ui.Column(c).Grow(1).Basis(0).MinHeight(0).Padding(12, 16).Gap(12).Children(func() {
			if tv.err != nil {
				feedback.Alert(c, "Could not read the timeline", feedback.AlertProps{Type: feedback.Error, Description: tv.err.Error(), Selectable: true})
			}
			if !tv.loaded {
				ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
				return
			}
			if len(events) == 0 {
				ui.Column(c).Grow(1).Center().Children(func() {
					display.Empty(c, display.EmptyProps{Icon: lucide.ChartGantt(), Title: "No events in this range",
						Description: "Radar records changes from the moment it starts watching the cluster."})
				})
				return
			}
			a.timelineChart(c, tk, events)
			a.timelineTable(c, tk, events)
		})
	})
}

// filterChip is one of the web timeline's pill filters, with its count.
func (a *App) filterChip(c *ui.Context, label string, n int, problem bool, cur *eventFilter, f eventFilter) {
	p := a.pal()
	on := *cur == f
	b := ui.ButtonBase(c).Label(label).Row().Gap(8).Padding(6, 14).Radius(999).AlignItems(ui.Center).
		Border(1, p.Border).Cursor(ui.CursorPointer)
	switch {
	case on:
		b.Background(p.Selection).Border(1, p.SelectionBorder)
	case b.Hovered():
		b.Background(p.Hover)
	}
	b.Children(func() {
		if problem {
			ui.Box(c).Size(6, 6).Radius(3).Background(p.Warning)
		}
		color := p.Text2
		if on {
			color = p.Text
		}
		ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(color)
		ui.Text(c, fmt.Sprint(n)).FontSize(13).TextColor(p.Text3)
	})
	if b.Clicked() {
		*cur = f
	}
}

func eventColor(tk *theme.Tokens, e TimelineEvent) ui.Color {
	switch {
	case e.EventType == "Warning" || e.HealthState == "unhealthy":
		return tk.Error
	case e.EventType == "delete":
		return tk.Error
	case e.HealthState == "degraded":
		return tk.Warning
	case e.EventType == "add":
		return tk.Success
	case e.EventType == "update":
		return tk.Info
	}
	return tk.TextQuaternary
}

// timelineChart draws one lane per object along the time range: the
// object's name, which opens it, then a marker for each event.
func (a *App) timelineChart(c *ui.Context, tk *theme.Tokens, events []TimelineEvent) {
	tv := a.tl
	lanes, more := timelineLanes(events, timelineMaxLanes)
	x := chart.NewTime(tv.from, tv.to)
	ticks := x.Ticks(6)
	const labelW = 280
	grid := func(p *ui.Painter, r ui.Rect) {
		for _, t := range ticks {
			p.Line(chart.X(r, t.At), r.Y, chart.X(r, t.At), r.Y+r.H, 1, tk.BorderSecondary)
		}
	}
	card(c, tk, "", func() {
		ui.Column(c).Gap(0).Children(func() {
			for i, l := range lanes {
				ui.Row(c.Key(laneLabel(l))).Height(24).Gap(12).AlignItems(ui.Center).Children(func() {
					name := ui.ButtonBase(c).Label(laneLabel(l)).Row().Width(labelW).Shrink(0).Children(func() {
						ui.Text(c, laneLabel(l)).Grow(1).MinWidth(0).FontSize(tk.FontSizeSM).SingleLine().TruncateMiddle().TextColor(tk.TextSecondary)
					})
					if name.Clicked() {
						a.openRef(l.Kind, apiGroup(l.APIVersion), l.Namespace, l.Name)
					}
					chart.Plot(c.Key(i), chart.Axes{}, func(area ui.Element) {
						area.Draw(func(p *ui.Painter, r ui.Rect) {
							grid(p, r)
							p.Line(r.X, r.Y+r.H/2, r.X+r.W, r.Y+r.H/2, 1, tk.FillQuaternary)
						})
						for j, e := range l.Events {
							size := float32(8)
							if e.isProblem() {
								size = 10
							}
							chart.Point(c.Key(j), x.At(e.Timestamp), 0.5, size, size).Radius(size / 2).
								Background(eventColor(tk, e)).Tooltip(eventTooltip(e))
						}
					}).Grow(1).Height(24)
				})
			}
			ui.Row(c).Gap(12).Children(func() {
				ui.Box(c).Width(labelW).Shrink(0)
				chart.Plot(c.Key("axis"), chart.Axes{Bottom: ticks, Label: func(_ chart.Side, t chart.Tick) {
					ui.Text(c, t.Label).NoWrap().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}}, func(area ui.Element) {}).Grow(1).Height(22).Gap(4)
			})
		})
		if more > 0 {
			ui.Text(c, fmt.Sprintf("%d more objects have events in this range; the table below lists every event.", more)).
				FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		}
	}).Shrink(0)
}

func apiGroup(apiVersion string) string {
	if g, _, ok := strings.Cut(apiVersion, "/"); ok {
		return g
	}
	return ""
}

func laneLabel(l timelineLane) string {
	if l.Namespace == "" {
		return l.Kind + " " + l.Name
	}
	return l.Kind + " " + l.Namespace + "/" + l.Name
}

func eventTooltip(e TimelineEvent) string {
	lines := []string{e.Timestamp.Local().Format("15:04:05") + " · " + refLabel(e.Kind, e.Namespace, e.Name)}
	what := e.EventType
	if e.Reason != "" {
		what += " · " + e.Reason
	}
	lines = append(lines, what)
	if e.Message != "" {
		lines = append(lines, e.Message)
	}
	return strings.Join(lines, "\n")
}

func (a *App) timelineTable(c *ui.Context, tk *theme.Tokens, events []TimelineEvent) {
	tv := a.tl
	cols := []ui.TableColumn{
		{Title: "Time", Width: 90},
		{Title: "Type", Width: 90},
		{Title: "Object", MinWidth: 220},
		{Title: "Reason", Width: 150},
		{Title: "Message", MinWidth: 200},
	}
	tv.table.Key = func(i int) any { return events[i].ID }
	before := tv.selected
	ui.Table(c, webTable(c, &tv.table), webCols(cols), len(events), func(row, col int) {
		e := events[row]
		switch col {
		case 0:
			ui.Text(c, e.Timestamp.Local().Format("15:04:05")).SingleLine().TextColor(tk.TextSecondary).Tooltip(e.Timestamp.Local().Format("2006-01-02 15:04:05"))
		case 1:
			ui.Text(c, e.EventType).SingleLine().TextColor(eventColor(tk, e))
		case 2:
			ui.Text(c, refLabel(e.Kind, e.Namespace, e.Name)).SingleLine().TruncateMiddle()
		case 3:
			ui.Text(c, e.Reason).SingleLine()
		case 4:
			ui.Text(c, e.Message).SingleLine().TextColor(tk.TextSecondary).Tooltip(e.Message)
		}
	}).Grow(1).Basis(0).MinHeight(160)
	if tv.selected != before && tv.selected >= 0 && tv.selected < len(events) {
		e := events[tv.selected]
		if e.EventType != "delete" {
			a.openRef(e.Kind, apiGroup(e.APIVersion), e.Namespace, e.Name)
		}
	}
}
