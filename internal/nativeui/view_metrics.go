package nativeui

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// metricsSection is the Metrics part of a Pod's or Node's overview.
func (a *App) metricsSection(c *ui.Context, tk *theme.Tokens, d *detailState) {
	a.ensureMetrics(d)
	mv := d.metrics
	if mv == nil {
		return
	}
	ui.Column(c.Key("metrics")).Gap(8).Children(func() {
		ui.Text(c, "Metrics").Bold().TextColor(tk.TextSecondary).FontSize(tk.FontSizeSM)
		note := func(s string) { ui.Text(c, s).TextColor(tk.TextSecondary) }
		switch {
		case !mv.loaded:
			note("Loading…")
			return
		case mv.err != nil:
			note("Could not read metrics: " + mv.err.Error())
			return
		case mv.reachable != nil && !*mv.reachable:
			note("metrics-server is not reachable, so there is no usage to show.")
			return
		case len(mv.points) == 0:
			note("No samples yet. Radar samples metrics-server about once a minute while it runs.")
			return
		}
		lim := limitsOf(d.read.Resource, d.item.Kind)
		limitWord := "limit"
		if d.item.Kind == "Node" {
			limitWord = "allocatable"
		}
		cpu := make([]float64, len(mv.points))
		mem := make([]float64, len(mv.points))
		for i, p := range mv.points {
			cpu[i] = float64(p.CPU) / 1e6
			mem[i] = float64(p.Memory)
		}
		metricChart(c, tk, "CPU", mv.points, cpu, lim.CPULimit, lim.CPURequest, limitWord, &mv.cpuSel,
			func(v float64) string { return formatMillicores(int64(math.Round(v))) })
		metricChart(c, tk, "Memory", mv.points, mem, lim.MemLimit, lim.MemRequest, limitWord, &mv.memSel, formatBytes)
		metricLegend(c, tk, limitWord, d.item.Kind == "Pod")
		if len(mv.points) < 2 {
			note("One sample so far; the line grows as Radar samples again.")
		}
	})
}

func metricChart(c *ui.Context, tk *theme.Tokens, title string, pts []MetricPoint, values []float64, limit, request float64, limitWord string, sel *int, format func(float64) string) {
	_, hi := chart.Extent(values...)
	hi = max(hi, limit, request)
	if hi <= 0 {
		hi = 1
	}
	y := chart.NewLinear(0, hi*1.1).Nice(3)
	from, to := pts[0].Timestamp, pts[len(pts)-1].Timestamp
	if !to.After(from) {
		to = from.Add(time.Minute)
	}
	x := chart.NewTime(from, to)
	xs := make([]float32, len(pts))
	ys := make([]float32, len(pts))
	for i, p := range pts {
		xs[i] = x.At(p.Timestamp)
		ys[i] = y.At(values[i])
	}
	yTicks := y.Ticks(3)
	for i := range yTicks {
		yTicks[i].Label = format(yTicks[i].Value)
	}
	ui.Column(c.Key(title)).Gap(4).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, title)
			ui.Box(c).Grow(1)
			last := values[len(values)-1]
			s := "now " + format(last)
			if limit > 0 {
				s += fmt.Sprintf(" of %s %s (%.0f%%)", format(limit), limitWord, 100*last/limit)
			}
			ui.Text(c, s).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		})
		chart.Plot(c, chart.Axes{
			Left: yTicks, Bottom: x.Ticks(4),
			Label: func(_ chart.Side, t chart.Tick) {
				ui.Text(c, t.Label).NoWrap().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			},
		}, func(area ui.Element) {
			area.Draw(func(p *ui.Painter, r ui.Rect) {
				for _, t := range yTicks {
					p.Line(r.X, chart.Y(r, t.At), r.X+r.W, chart.Y(r, t.At), 1, tk.BorderSecondary)
				}
				ref := func(v float64, color ui.Color) {
					if v <= 0 {
						return
					}
					yy := chart.Y(r, y.At(v))
					p.StrokePath(new(ui.Path).MoveTo(r.X, yy).LineTo(r.X+r.W, yy).Dash(0, 4, 4), 1, color)
				}
				ref(limit, tk.Error)
				ref(request, tk.Warning)
				if len(xs) > 1 {
					p.FillPath(chart.Area(r, xs, nil, ys, chart.CurveMonotone), tk.Info.Alpha(0.12))
					p.StrokePath(chart.Line(r, xs, ys, chart.CurveMonotone), 1.5, tk.Info)
				}
			})
			describe := func(i int) string {
				return pts[i].Timestamp.Local().Format("15:04") + ": " + format(values[i])
			}
			chart.Select(c, area, sel, xs, describe)
			if len(xs) == 1 {
				chart.Point(c, xs[0], ys[0], 6, 6).Radius(3).Background(tk.Info)
			}
			if i := *sel; i >= 0 && i < len(xs) {
				chart.RuleX(c, xs[i], 1).Background(tk.TextQuaternary)
				chart.Point(c, xs[i], ys[i], 8, 8).Radius(4).Background(tk.Info)
				chart.Anchor(c, xs[i], 1, ui.Center, ui.Start, func() {
					ui.Text(c, describe(i)).NoWrap().FontSize(tk.FontSizeSM).Padding(2, 6).Radius(4).Background(tk.BgElevated).Border(1, tk.BorderSecondary)
				})
			}
		}).Label(title + " usage").Height(110).Gap(6)
	})
}

func metricLegend(c *ui.Context, tk *theme.Tokens, limitWord string, withRequest bool) {
	ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
		item := func(label string, color ui.Color) {
			ui.Row(c.Key(label)).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(16, 2).Background(color)
				ui.Text(c, label).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			})
		}
		item("usage", tk.Info)
		if withRequest {
			item("request (dashed)", tk.Warning)
		}
		item(limitWord+" (dashed)", tk.Error)
	})
}
