package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (tv *timelineView) shown() []TimelineEvent {
	q := strings.ToLower(strings.TrimSpace(tv.query))
	out := make([]TimelineEvent, 0, len(tv.events))
	for _, e := range tv.events {
		if tv.onlyProblems && !e.isProblem() {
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

func (a *App) timelinePage(c *ui.Context, tk *theme.Tokens) {
	tv := a.tl
	events := tv.shown()
	sub := ""
	if tv.loaded && tv.err == nil {
		sub = fmt.Sprintf("%d events in the last %s", len(tv.events), timelineRanges[tv.rangeIdx].Label)
		if tv.truncated {
			sub += fmt.Sprintf(" (the newest %d; the range holds more)", timelineLimit)
		}
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Timeline", sub, tv.loading, func() {
			choice.Checkbox(c.Key("only-problems"), &tv.onlyProblems, "Problems only", choice.CheckboxProps{})
			ui.Box(c.Key("tl-search")).Width(220).Children(func() {
				field.SearchBar(c, &tv.query, field.SearchBarProps{Placeholder: "Filter events", Size: theme.Small})
			})
			items := make([]nav.TabItem, len(timelineRanges))
			for i, r := range timelineRanges {
				items[i] = nav.TabItem{Label: r.Label}
			}
			sel := tv.rangeIdx
			nav.Tabs(c.Key("tl-range"), &sel, nav.TabsProps{Items: items, Variant: nav.TabsSquare, Size: theme.Small}, nil)
			if sel != tv.rangeIdx {
				tv.rangeIdx = sel
				a.loadTimeline()
			}
		})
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
	ui.Table(c, &tv.table, cols, len(events), func(row, col int) {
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
