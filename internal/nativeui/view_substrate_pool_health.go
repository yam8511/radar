package nativeui

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

func subPoolMuted(c *ui.Context, p *palette, text string, warn bool) ui.Element {
	return pgHASmall(c, text, cond(warn, p.Warning, p.Text3)).Selectable()
}

// subPoolMetricsTab is a WorkerPool's Metrics tab, which has nothing else.
func (a *App) subPoolMetricsTab(c *ui.Context, p *palette, d *detailState) {
	v, h := a.subPoolHealthOf(c, d)
	cnpgScroll(c, func() {
		cnpgCard(c.Key("substrate"), p, "Agent Substrate · last 1h", nil, func() {
			switch {
			case v.connecting:
				subPoolMuted(c, p, "Discovering Prometheus…", false)
			case v.status == nil && v.statusErr != nil:
				subPoolMuted(c, p, "Couldn’t read Prometheus connection status: "+v.statusErr.Error(), false)
			case v.status == nil:
				subPoolMuted(c, p, "Checking Prometheus connection…", false)
			case !v.status.Connected && v.status.Discovering:
				subPoolMuted(c, p, "Discovering Prometheus…", false)
			case !v.status.Connected:
				subPoolMuted(c.Key("why"), p, orDefault(v.status.Error, "Connect Prometheus to chart this pool's workers, resumes and crashes."), false)
				ui.Row(c.Key("connect")).Children(func() {
					if a.settingsButton(c, "Discover Prometheus", setBrand, false) {
						a.connectProm(d)
					}
				})
			case statusCode(h.err) == http.StatusForbidden:
				subPoolNoAccess(c, p, "Requires get on workerpools.ate.dev in namespace "+d.namespace+".")
			case h.err != nil:
				subPoolMuted(c, p, "Agent Substrate metrics could not be read: "+h.err.Error(), true)
			case !h.ok:
				subPoolMuted(c, p, "Reading Agent Substrate metrics…", false)
			case h.data.Status == "notFound":
				n, ok := num(d.read.Resource, "status", "replicas")
				subPoolMuted(c, p, cond(ok && n == 0, subPoolNoWorkers, subPoolNoSeries), false)
			case h.data.Status == "notOnNode":
				subPoolMuted(c, p, "No Agent Substrate series were found.", false)
			case h.data.Status == "notAttributable", h.data.Status == "error":
				subPoolMuted(c, p, h.data.Reason, h.data.Status == "error")
			default:
				a.subPoolCharts(c, p, v, &h.data)
			}
		})
	})
}

func subPoolNoAccess(c *ui.Context, p *palette, why string) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Icon(c, lucide.Lock()).FontSize(14).TextColor(p.Text3).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, "You don't have access to these metrics").FontSize(13).FontWeight(500).TextColor(p.Text).Wrap()
			pgHASmall(c, why, p.Text2).Selectable()
		})
	})
}

// subPoolNodeCharts are the charts under a Node's own; a Node that runs no
// Substrate has none.
func (a *App) subPoolNodeCharts(c *ui.Context, p *palette, d *detailState) {
	v, h := a.subPoolHealthOf(c, d)
	if v.status == nil || !v.status.Connected || !h.ok && h.err == nil {
		return
	}
	body := func() { a.subPoolCharts(c, p, v, &h.data) }
	switch {
	case statusCode(h.err) == http.StatusForbidden:
		body = func() {
			subPoolNoAccess(c, p, "Agent Substrate charts for a node are available to users who can read Nodes.")
		}
	case h.err != nil:
		body = func() {
			subPoolMuted(c, p, "Agent Substrate metrics could not be read: "+h.err.Error(), true)
		}
	case h.data.Status == "notOnNode", h.data.Status == "notFound":
		return
	case h.data.Status == "notAttributable", h.data.Status == "error":
		body = func() { subPoolMuted(c, p, h.data.Reason, h.data.Status == "error") }
	}
	cnpgCard(c, p, "Agent Substrate · last 1h", nil, body)
}

func (a *App) subPoolCharts(c *ui.Context, p *palette, v *promView, h *subPoolHealth) {
	subPoolMuted(c.Key("aggregates"), p, "Aggregates: Substrate keeps actor names out of its metrics.", false)
	for _, g := range subPoolChartGroups(h.Charts) {
		ui.Column(c.Key(g[0].ID)).Gap(6).Padding(12).Radius(8).Border(1, p.Border).Background(p.Base.Alpha(0.4)).MinWidth(0).Children(func() {
			if g[0].State == "ok" {
				a.subPoolChartCard(c, p, v, h, g[0])
				return
			}
			if len(g) == 1 {
				subPoolChartTitle(c.Key("title"), p, g[0], "")
			} else {
				title := g[0].Title
				for _, ch := range g[1:] {
					title += " · " + ch.Title
				}
				ui.Text(c.Key("title"), title).FontSize(12).FontWeight(500).TextColor(p.Text2).Wrap().MinWidth(0)
			}
			subPoolMuted(c.Key("why"), p, subPoolChartReason(g[0]), g[0].State != "empty" && g[0].State != "noSeries")
		})
	}
	if note := subPoolUnverified(h.Charts); note != "" {
		subPoolMuted(c.Key("unverified"), p, note+".", false)
	}
}

func subPoolChartTitle(c *ui.Context, p *palette, ch subPoolChart, latest string) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, ch.Title).FontSize(12).FontWeight(500).TextColor(p.Text2).SingleLine().MinWidth(0)
		ui.Icon(c, lucide.Info()).FontSize(12).TextColor(p.Text3).Label("About " + ch.Title).Tooltip(ch.Population + " Source: " + ch.Source + ".")
		ui.Box(c).Grow(1)
		if latest != "" {
			ui.Text(c, latest).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine().Shrink(0)
		}
	})
}

func (a *App) subPoolChartCard(c *ui.Context, p *palette, v *promView, h *subPoolHealth, ch subPoolChart) {
	// Only a sample of the last two steps is "now".
	since := h.End - 2*h.StepSeconds
	lines := make([]chartLine, len(ch.Series))
	latest := ""
	for i, s := range ch.Series {
		name := orDefault(s.Labels["series"], ch.Title)
		if x, ok := subPoolLatest(s.DataPoints, since); ok && len(ch.Series) == 1 {
			latest = subPoolMetric(x, ch.Unit)
		}
		lines[i] = chartLine{name: name, color: metricSeries[i%len(metricSeries)], points: s.DataPoints}
	}
	subPoolChartTitle(c.Key("title"), p, ch, latest)
	pc := promChart{label: ch.Title, unit: ch.Unit, lines: lines, start: h.Start, end: h.End, height: 140, integers: ch.Unit == "workers",
		format: func(x float64) string { return subPoolMetric(x, ch.Unit) }}
	a.drawPromChart(c.Key("plot"), v.hover, pc)
	// Lines that share a value hide one another on the plot.
	pc.lines = slices.Clone(lines)
	for i, s := range ch.Series {
		if x, ok := subPoolLatest(s.DataPoints, since); ok {
			pc.lines[i].name += " " + subPoolMetric(x, ch.Unit)
		}
	}
	chartLegend(c, p, pc)
	if at, late := subPoolLateStart(ch.Series, h); late {
		subPoolMuted(c.Key("late"), p, "No samples before "+time.Unix(at, 0).Local().Format("15:04")+".", false)
	}
	if ch.Omitted > 0 {
		subPoolMuted(c.Key("omitted"), p, fmt.Sprintf("%d more series not shown.", ch.Omitted), false)
	}
	if ch.Reason != "" {
		subPoolMuted(c.Key("reason"), p, subPoolSentence(strings.ToUpper(ch.Reason[:1])+ch.Reason[1:]), false)
	}
}

// subPoolNodeSection judges a Node's snapshot uploads at the top of its
// Overview. The Node's readers may never have heard of Agent Substrate, so it
// names itself and says what its state means.
func (a *App) subPoolNodeSection(c *ui.Context, d *detailState) {
	if d.item.Kind != "Node" || !a.subPoolCharted(d.item) || !d.loaded || d.err != nil {
		return
	}
	v, h := a.subPoolHealthOf(c, d)
	verdict := subPoolNodeVerdict(v, h)
	if verdict == nil {
		return
	}
	p := a.pal()
	chip, tone, meaning := subPoolVerdictText(verdict)
	ui.Column(c.Key("substrate-verdict")).Gap(10).MinWidth(0).Children(func() {
		ui.Text(c, "Agent Substrate snapshots").FontSize(13).FontWeight(600).TextColor(p.Text)
		ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
			webBadge(c, chip, tone)
			e := ui.Text(c, meaning).FontSize(13).LineHeight(1.45).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
			if note := subPoolUnverified(h.data.Charts); note != "" && h.err == nil {
				e.Tooltip(subPoolSentence(note))
			}
		})
		var rows []pgHARow
		for _, f := range verdict.Facts {
			rows = append(rows, pgRow(f.Label, pgLine(subPoolFactText(f))))
		}
		a.pgHARows(c.Key("facts"), p, rows)
		ui.Row(c.Key("go")).Children(func() {
			if pgHALink(c, p, "View metrics") {
				a.openFull(tabMetrics)
			}
		})
	})
}
