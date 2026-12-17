package nativeui

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

var metricSeries = []ui.Color{
	ui.Hex("#3b82f6"), ui.Hex("#10b981"), ui.Hex("#f97316"), ui.Hex("#a855f7"), ui.Hex("#ec4899"),
	ui.Hex("#eab308"), ui.Hex("#06b6d4"), ui.Hex("#84cc16"), ui.Hex("#ef4444"), ui.Hex("#6366f1"),
}

const legendMax = 12

type chartLine struct {
	name   string
	color  ui.Color
	points []promPoint
	dashed bool
}

type refLine struct {
	label string
	value float64
	color ui.Color
}

type promChart struct {
	label      string
	unit       string
	lines      []chartLine
	refs       []refLine
	start, end int64
	height     float32
	integers   bool // the axis counts whole things
	restarts   []restartBucket
	format     func(float64) string // how a value is written; by its unit when nil
}

func (ch promChart) text(v float64) string {
	if ch.format != nil {
		return ch.format(v)
	}
	return formatMetric(v, ch.unit)
}

func chartLines(series []promSeries, color *ui.Color) []chartLine {
	names := seriesNames(series)
	out := make([]chartLine, len(series))
	for i, s := range series {
		col := metricSeries[i%len(metricSeries)]
		if color != nil && len(series) == 1 {
			col = *color
		}
		out[i] = chartLine{name: names[i], color: col, points: s.DataPoints}
	}
	return out
}

// drawPromChart draws lines over time. A missing sample breaks its line.
func (a *App) drawPromChart(c *ui.Context, hover map[string]int, ch promChart) {
	p := a.pal()
	from, to, hi := ch.start, ch.end, 0.0
	at := map[int64]bool{}
	for _, l := range ch.lines {
		for _, pt := range l.points {
			if pt.Value == nil {
				continue
			}
			at[pt.Timestamp] = true
			hi = max(hi, *pt.Value)
		}
	}
	times := make([]int64, 0, len(at))
	for t := range at {
		times = append(times, t)
	}
	slices.Sort(times)
	if len(times) == 0 {
		return
	}
	if from == 0 || from > times[0] {
		from = times[0]
	}
	to = max(to, times[len(times)-1])
	if to <= from {
		to = from + 60
	}
	for _, r := range ch.refs {
		hi = max(hi, r.value)
	}
	if hi <= 0 {
		hi = 1
	}
	top := hi * 1.1
	ticks := 4
	if ch.integers {
		top = math.Ceil(top)
		ticks = int(min(4, top))
		top = math.Ceil(top/float64(ticks)) * float64(ticks)
	}
	const ml, mr, mt, mb = 64, 12, 8, 24
	height := ch.height
	span := float64(to - from)
	sel, ok := hover[ch.label]
	if !ok {
		sel = -1
	}
	box := ui.Box(c).Height(height).Label(ch.label + " chart")
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		pw, ph := r.W-ml-mr, height-mt-mb
		toX := func(t int64) float32 { return r.X + ml + float32(float64(t-from)/span)*pw }
		toY := func(v float64) float32 { return r.Y + mt + ph - float32(v/top)*ph }
		for i := 0; i <= ticks; i++ {
			y := toY(top / float64(ticks) * float64(i))
			line := new(ui.Path).MoveTo(r.X+ml, y).LineTo(r.X+r.W-mr, y)
			if i > 0 {
				line.Dash(0, 4, 4)
			}
			pt.StrokePath(line, 1, p.Border.Alpha(0.5))
		}
		for _, l := range ch.lines {
			a.drawLine(pt, l, toX, toY, toY(0), len(ch.lines) == 1)
		}
		for _, ref := range ch.refs {
			y := toY(ref.value)
			pt.StrokePath(new(ui.Path).MoveTo(r.X+ml, y).LineTo(r.X+r.W-mr, y).Dash(0, 5, 4), 1.2, ref.color)
		}
		for _, b := range ch.restarts {
			x := toX(b.at)
			pt.StrokePath(new(ui.Path).MoveTo(x, r.Y+mt).LineTo(x, r.Y+mt+ph).Dash(0, 2, 3), 1, p.Warning)
		}
		if sel >= 0 && sel < len(times) {
			x := toX(times[sel])
			pt.StrokePath(new(ui.Path).MoveTo(x, r.Y+mt).LineTo(x, r.Y+mt+ph).Dash(0, 4, 4), 1, p.Text3)
		}
	}).Children(func() {
		for i := 0; i <= ticks; i++ {
			v := top / float64(ticks) * float64(i)
			ui.Text(c.Key(fmt.Sprint("y", i)), ch.text(v)).Font(fontMono).FontSize(10).TextColor(p.Text3).SingleLine().
				Absolute().Left(0).Width(ml - 6).TextAlign(ui.End).Top(mt + (height-mt-mb)*(1-float32(i)/float32(ticks)) - 7)
		}
		ui.Row(c.Key("x")).Absolute().Left(ml).Right(mr).Bottom(0).Justify(ui.SpaceBetween).Children(func() {
			for i := range 5 {
				ui.Text(c.Key(i), costTickLabel(from+int64(span/4*float64(i)), to-from)).Font(fontMono).FontSize(10).TextColor(p.Text3)
			}
		})
	})
	px, _, over := box.PointerPosition()
	if !over {
		hover[ch.label] = -1
		return
	}
	w := box.Bounds().W - ml - mr
	want := float64(from) + math.Max(0, math.Min(1, float64((px-ml)/w)))*span
	best := 0
	for i, t := range times {
		if math.Abs(float64(t)-want) < math.Abs(float64(times[best])-want) {
			best = i
		}
	}
	hover[ch.label] = best
	box.Tooltip(chartTip(ch, times[best]))
}

func (a *App) drawLine(pt *ui.Painter, l chartLine, toX func(int64) float32, toY func(float64) float32, base float32, fill bool) {
	var run []promPoint
	flush := func() {
		if len(run) == 0 {
			return
		}
		if len(run) == 1 {
			x, y := toX(run[0].Timestamp), toY(*run[0].Value)
			pt.Fill(ui.Rect{X: x - 2, Y: y - 2, W: 4, H: 4}, l.color, 2)
			run = run[:0]
			return
		}
		path, area := new(ui.Path), new(ui.Path)
		for i, q := range run {
			x, y := toX(q.Timestamp), toY(*q.Value)
			if i == 0 {
				path.MoveTo(x, y)
				area.MoveTo(x, base)
			} else {
				path.LineTo(x, y)
			}
			area.LineTo(x, y)
		}
		if fill && !l.dashed {
			area.LineTo(toX(run[len(run)-1].Timestamp), base)
			area.Close()
			pt.FillPath(area, l.color.Alpha(0.14))
		}
		if l.dashed {
			path.Dash(0, 5, 4)
		}
		pt.StrokePath(path, 1.6, l.color)
		run = run[:0]
	}
	for _, q := range l.points {
		if q.Value == nil {
			flush()
			continue
		}
		run = append(run, q)
	}
	flush()
}

func chartTip(ch promChart, t int64) string {
	lines := []string{time.Unix(t, 0).Local().Format("Jan 2 15:04:05")}
	type reading struct {
		name string
		v    float64
	}
	var at []reading
	for _, l := range ch.lines {
		for _, q := range l.points {
			if q.Timestamp == t && q.Value != nil {
				at = append(at, reading{l.name, *q.Value})
			}
		}
	}
	slices.SortStableFunc(at, func(a, b reading) int {
		if a.v == b.v {
			return 0
		}
		return cond(a.v > b.v, -1, 1)
	})
	for i, r := range at {
		if i == legendMax {
			lines = append(lines, fmt.Sprintf("+%d more", len(at)-i))
			break
		}
		lines = append(lines, r.name+": "+ch.text(r.v))
	}
	for _, b := range ch.restarts {
		if b.at == t {
			lines = append(lines, plural(b.total, "restart", "restarts"))
		}
	}
	return joinLines(lines)
}

func chartLegend(c *ui.Context, p *palette, ch promChart) {
	if len(ch.lines) < 2 && len(ch.refs) == 0 {
		return
	}
	ui.Row(c.Key("legend")).Gap(12).Wrap().Children(func() {
		item := func(key, label string, color ui.Color, dashed bool) {
			ui.Row(c.Key(key)).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Box(c).Size(14, 2).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
					line := new(ui.Path).MoveTo(r.X, r.Y+1).LineTo(r.X+r.W, r.Y+1)
					if dashed {
						line.Dash(0, 4, 3)
					}
					pt.StrokePath(line, 2, color)
				})
				small(c, label, p.Text3).TruncateMiddle().Shrink(1).MinWidth(0)
			})
		}
		if len(ch.lines) > 1 {
			for i, l := range ch.lines {
				if i == legendMax {
					small(c.Key("more"), fmt.Sprintf("+%d more", len(ch.lines)-i), p.Text3)
					break
				}
				item(fmt.Sprint("s", i), l.name, l.color, l.dashed)
			}
		}
		for i, r := range ch.refs {
			item(fmt.Sprint("r", i), r.label, r.color, true)
		}
	})
}
