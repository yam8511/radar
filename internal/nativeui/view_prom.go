package nativeui

import (
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/skyhook-io/radar/internal/prometheus"
)

const partialDataNote = "Partial data: the metrics store answered only in part, so some samples may be missing."

var categoryInk = map[string]ui.Color{
	"cpu": ui.Hex("#60a5fa"), "memory": ui.Hex("#c084fc"), "network_rx": ui.Hex("#34d399"), "network_tx": ui.Hex("#fb923c"), "filesystem": ui.Hex("#fbbf24"),
}

// ensureProm reads the object's metrics when they are on screen and due.
func (a *App) ensureProm(c *ui.Context, d *detailState) *promView {
	if d.prom == nil {
		d.prom = newPromView()
	}
	v := d.prom
	switch now := time.Now(); {
	case v.busy:
	case !now.Before(v.due):
		a.loadProm(d)
	default:
		c.After(v.due.Sub(now))
	}
	return v
}

func (a *App) metricsTab(c *ui.Context, _ *theme.Tokens, p *palette, d *detailState) {
	if isSubPool(d.item) {
		a.subPoolMetricsTab(c, p, d)
		return
	}
	v := a.ensureProm(c, d)
	a.objectScroll(c, func() {
		a.subWorkerPodScope(c.Key("pod-scope"), p, d, "metrics")
		if !a.promReady(c, p, d, v) {
			return
		}
		ui.Row(c.Key("bar")).Gap(8).AlignItems(ui.Center).Children(func() {
			gke := v.status.GKESystemMetrics && !v.status.Connected
			small(c, cond(gke, "GKE system metrics", "Prometheus"), p.Text3).Grow(1)
			if v.busy {
				spinner(c, lucide.LoaderCircle(), 12, p.Text3, false)
			}
			a.promRangePicker(c, p, d, v)
		})
		if v.workload.data != nil || v.workload.err != nil {
			a.workloadMetricsSection(c.Key("workload"), p, d, v)
			a.rightsizingStrip(c.Key("rightsizing"), p, d, v)
			heading(c.Key("net"), p, "Network and storage")
			a.chartGrid(c.Key("net-grid"), p, d, v, []string{"network_rx", "network_tx", "filesystem"})
		} else if charts, _, _ := d.promReads(); len(charts) > 0 {
			a.chartGrid(c.Key("grid"), p, d, v, charts)
		}
		a.restartLane(c.Key("restarts"), p, d, v)
		a.gpuStrip(c.Key("gpu"), p, d, v)
		a.hamiWorkloadPanel(c.Key("hami"), p, d)
		if d.item.Kind == "Node" && !d.item.CRD {
			a.subPoolNodeCharts(c.Key("substrate"), p, d)
		}
	})
}

func heading(c *ui.Context, p *palette, text string) {
	ui.Text(c, text).FontSize(14).FontWeight(600).TextColor(p.Text)
}

// promReady draws why there are no charts, or reports that there are.
func (a *App) promReady(c *ui.Context, p *palette, d *detailState, v *promView) bool {
	waiting := func(text string) {
		ui.Row(c.Key("waiting")).Padding(40, 0).Gap(10).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			spinner(c, lucide.LoaderCircle(), 16, p.Text3, false)
			ui.Text(c, text).FontSize(13).TextColor(p.Text3)
		})
	}
	switch {
	case v.connecting:
		waiting("Discovering Prometheus…")
		return false
	case v.statusErr != nil && v.status == nil:
		a.centeredNote(c, p, lucide.CircleAlert(), "Could not check the metrics connection", v.statusErr.Error())
		return false
	case v.status == nil:
		waiting("Checking metrics availability…")
		return false
	case v.chartable():
		return true
	case v.status.Discovering:
		waiting("Discovering Prometheus…")
		return false
	}
	ui.Column(c.Key("none")).Padding(40, 24).Gap(10).AlignItems(ui.Center).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Icon(c, lucide.ChartLine()).FontSize(30).TextColor(p.Text3)
		ui.Text(c, "Prometheus not connected").FontSize(16).FontWeight(500).TextColor(p.Text)
		ui.Text(c, firstNonEmpty(v.status.Error, "Connect to view historical CPU, memory, and network metrics")).FontSize(13).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MaxWidth(560).Selectable()
		ui.Row(c).Gap(8).Children(func() {
			if a.settingsButton(c.Key("discover"), "Discover Prometheus", setBrand, false) {
				a.connectProm(d)
			}
			if a.settingsButton(c.Key("configure"), "Configure metrics", setSecondary, false) {
				a.openSettings(settingsMetrics)
			}
		})
	})
	return false
}

func (a *App) promRangePicker(c *ui.Context, p *palette, d *detailState, v *promView) {
	ui.Row(c.Key("range")).Gap(2).Padding(2).Radius(6).Background(p.Elevated).Children(func() {
		for i, r := range promRanges {
			b := ui.ButtonBase(c.Key(r)).Label("Last "+r).Padding(3, 8).Radius(4).Cursor(ui.CursorPointer)
			if i == v.rangeIdx {
				b.Background(p.Surface)
			}
			b.Children(func() {
				ui.Text(c, r).FontSize(11).FontWeight(500).TextColor(cond(i == v.rangeIdx, p.Text, p.Text3))
			})
			if b.Clicked() && i != v.rangeIdx {
				v.rangeIdx = i
				a.loadProm(d)
			}
		}
	})
}

func (a *App) chartGrid(c *ui.Context, p *palette, d *detailState, v *promView, cats []string) {
	cats = slices.DeleteFunc(slices.Clone(cats), func(k string) bool {
		return k == "restarts" || k == "filesystem" && d.item.Kind != "Node" && v.status.GKESystemMetrics && !v.status.Connected
	})
	ui.Column(c).Gap(16).Children(func() {
		for i := 0; i < len(cats); i += 2 {
			ui.Row(c.Key(i)).Gap(16).AlignItems(ui.Start).Children(func() {
				for _, k := range cats[i:min(i+2, len(cats))] {
					a.categoryChart(c.Key(k), p, d, v, k)
				}
			})
		}
	})
}

func categoryLabel(key, kind string) string {
	if key == "filesystem" && kind == "Node" {
		return "Disk"
	}
	for _, k := range chartCategories {
		if k.key == key {
			return k.label
		}
	}
	return key
}

func (a *App) limitLines(p *palette, d *detailState, cat, prefix string) []refLine {
	l := templateLimits(d.read.Resource, d.item.Kind)
	req, lim, unit := l.CPURequest/1000, l.CPULimit/1000, "cores"
	switch cat {
	case "cpu":
	case "memory":
		req, lim, unit = l.MemRequest, l.MemLimit, "bytes"
	default:
		return nil
	}
	if d.item.Kind == "Node" {
		return nil
	}
	var out []refLine
	if req > 0 {
		out = append(out, refLine{prefix + "request " + formatMetric(req, unit), req, p.Warning})
	}
	if lim > 0 {
		out = append(out, refLine{prefix + "limit " + formatMetric(lim, unit), lim, p.Error})
	}
	return out
}

// saturation is how near the peak came to the limit, or to the request where
// there is none.
func saturation(p *palette, refs []refLine, peak float64) (string, ui.Color) {
	if len(refs) == 0 {
		return "", p.Text3
	}
	last := refs[len(refs)-1]
	pct := int(math.Round(100 * peak / last.value))
	ink := p.Success
	switch {
	case pct >= 90:
		ink = p.Error
	case pct >= 75:
		ink = p.Warning
	case pct < 5:
		ink = p.Info
	}
	return fmt.Sprintf("%d%% of %s", pct, cond(strings.Contains(last.label, "limit"), "limit", "request")), ink
}

func (a *App) categoryChart(c *ui.Context, p *palette, d *detailState, v *promView, cat string) {
	ans := v.charts[cat]
	label := categoryLabel(cat, d.item.Kind)
	ink := categoryInk[cat]
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(12, 14).Gap(8).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		r := ans.data
		note := func(title, text string) {
			ui.Column(c).Height(190).Center().Gap(4).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Text2)
				if text != "" {
					ui.Text(c, text).FontSize(12).TextColor(p.Text3).Wrap().TextAlign(ui.Center).MaxWidth(420).Selectable()
				}
			})
		}
		refs := a.limitLines(p, d, cat, "")
		sum := summarize(r.series())
		ui.Row(c.Key("title")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Background(ink)
			ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(p.Text).Grow(1)
			if text, col := saturation(p, refs, sum.peak); sum.ok && text != "" && ans.err == nil {
				appChip(c, p, text, col)
			}
		})
		switch {
		case r == nil:
			note("Loading…", "")
			return
		case ans.err != nil:
			note("Query failed", ans.err.Error())
			return
		case r.ClusterScope != nil && clusterScopeWithheld(r.ClusterScope.State):
			note("Metrics withheld for this cluster", r.ClusterScope.Note)
			return
		case !hasSamples(r.series()):
			switch {
			case r.Pods != nil && *r.Pods == 0:
				note("No current pods", "This workload has no pods running, so there is nothing to chart.")
			case r.Partial:
				note("No samples in a partial answer", partialDataNote)
			default:
				note("No data", r.Hint)
			}
			return
		}
		ui.Row(c.Key("summary")).Gap(14).Children(func() {
			for _, x := range []struct {
				label string
				v     float64
			}{{"Current", sum.current}, {"Avg", sum.avg}, {"Max", sum.peak}} {
				ui.Row(c.Key(x.label)).Gap(4).Children(func() {
					small(c, x.label, p.Text3)
					small(c, formatMetric(x.v, r.Unit), p.Text).FontWeight(500)
				})
			}
		})
		ch := promChart{label: label, unit: r.Unit, lines: chartLines(r.series(), &ink), refs: refs, start: r.Start, end: r.End, height: 190}
		if d.item.Kind == "Pod" && (cat == "cpu" || cat == "memory") {
			if rs := v.charts["restarts"].data; rs != nil && rs.StepSeconds > 0 && rs.StepSeconds <= 120 {
				if b := restartBuckets(rs.series()); len(b) <= 8 {
					ch.restarts = slices.DeleteFunc(b, func(x restartBucket) bool { return x.at-x.from <= 1 || x.at-x.from > 120 })
				}
			}
		}
		a.drawPromChart(c.Key("chart"), v.hover, ch)
		chartLegend(c, p, ch)
		if r.Pods != nil && !summaryKind(d.item) {
			small(c.Key("pods"), podCoverage(*r.Pods, r.PodsTotal), p.Text3)
		}
		if r.Partial {
			ui.Text(c.Key("partial"), partialDataNote).FontSize(12).TextColor(p.Warning).Wrap()
		}
	})
}

func podCoverage(pods, total int) string {
	if total > pods {
		return fmt.Sprintf("first %d of %d current pods; pods replaced during the window are not included", pods, total)
	}
	return plural(pods, "current pod", "current pods") + "; pods replaced during the window are not included"
}

func (a *App) restartLane(c *ui.Context, p *palette, d *detailState, v *promView) {
	ans := v.charts["restarts"]
	r := ans.data
	if r == nil || ans.err != nil {
		return
	}
	box := func(ink ui.Color, body func()) {
		ui.Column(c).Padding(8, 12).Gap(6).Radius(6).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.04)).Children(body)
	}
	if r.ClusterScope != nil && clusterScopeWithheld(r.ClusterScope.State) {
		box(p.Text3, func() {
			small(c, "Restart history withheld for this cluster", p.Text2)
			ui.Text(c, r.ClusterScope.Note).FontSize(12).TextColor(p.Text3).Wrap()
		})
		return
	}
	workload := d.item.Kind != "Pod"
	capped := workload && r.Pods != nil && r.PodsTotal > *r.Pods
	buckets := restartBuckets(r.series())
	if len(buckets) == 0 {
		if !r.Partial && !capped {
			return
		}
		text := "No restarts seen in a partial answer"
		if !r.Partial {
			text = fmt.Sprintf("No restarts seen in %d of %d current pods", *r.Pods, r.PodsTotal)
		}
		box(p.Text3, func() { small(c, text, p.Text2) })
		return
	}
	from, to := r.Start, r.End
	if to <= from {
		from, to = buckets[0].from, max(buckets[len(buckets)-1].at, buckets[0].from+60)
	}
	total, most := 0, 1
	pods := map[string]bool{}
	for _, b := range buckets {
		total += b.total
		most = max(most, b.total)
		for k := range b.pods {
			name, _, _ := strings.Cut(k, " / ")
			pods[name] = true
		}
	}
	box(p.Warning, func() {
		ui.Row(c.Key("head")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Icon(c, lucide.CircleAlert()).FontSize(14).TextColor(p.Warning)
			small(c, "Restarts in last "+promRanges[v.rangeIdx], p.Text2).FontWeight(500)
			atLeast := cond(r.Partial || capped, "at least ", "")
			small(c, fmt.Sprintf("%s%d total", atLeast, total), p.Text3)
			if workload && r.Pods != nil {
				of := fmt.Sprintf("of %d", *r.Pods)
				if capped {
					of = fmt.Sprintf("of %d checked", *r.Pods)
				}
				small(c, fmt.Sprintf("· %s%d %s pods restarted", atLeast, len(pods), of), p.Text3)
			}
			small(c, "· Last seen "+ago(time.Unix(buckets[len(buckets)-1].at, 0)), p.Text3)
		})
		lane := ui.Box(c.Key("lane")).Height(24).Label("Restarts over time")
		dense := len(buckets) > 20
		x := func(r ui.Rect, t int64) float32 {
			return r.X + float32(math.Max(0, math.Min(1, float64(t-from)/float64(to-from))))*r.W
		}
		lane.Draw(func(pt *ui.Painter, rc ui.Rect) {
			pt.Fill(ui.Rect{X: rc.X, Y: rc.Y + rc.H - 1, W: rc.W, H: 1}, p.Border, 0)
			for _, b := range buckets {
				at := x(rc, b.at)
				if dense {
					h := rc.H * (0.35 + 0.65*float32(b.total)/float32(most))
					pt.Fill(ui.Rect{X: min(at, rc.X+rc.W-4), Y: rc.Y + rc.H - h, W: 4, H: h}, p.Warning.Alpha(0.75), 1.5)
					continue
				}
				pt.Fill(ui.Rect{X: at - 0.5, Y: rc.Y, W: 1.5, H: rc.H}, p.Warning.Alpha(0.8), 0)
				pt.Fill(ui.Rect{X: at - 3, Y: rc.Y, W: 6, H: 6}, p.Warning, 3)
			}
		})
		if px, _, over := lane.PointerPosition(); over {
			rc := lane.Bounds()
			rc.X = 0
			best := slices.MinFunc(buckets, func(a, b restartBucket) int {
				return int(math.Abs(float64(x(rc, a.at)-px))*100) - int(math.Abs(float64(x(rc, b.at)-px))*100)
			})
			lines := []string{time.Unix(best.at, 0).Local().Format("Jan 2 15:04") + " · " + plural(best.total, "restart", "restarts")}
			for _, k := range slices.Sorted(maps.Keys(best.pods)) {
				n := best.pods[k]
				if len(lines) == 6 {
					lines = append(lines, fmt.Sprintf("+%d more", len(best.pods)-5))
					break
				}
				lines = append(lines, fmt.Sprintf("%s ×%d", k, n))
			}
			lane.Tooltip(joinLines(lines))
		}
		if r.Partial {
			ui.Text(c, partialDataNote).FontSize(12).TextColor(p.Text3).Wrap()
		}
	})
}

func (a *App) workloadMetricsSection(c *ui.Context, p *palette, d *detailState, v *promView) {
	m, err := v.workload.data, v.workload.err
	if err != nil {
		ui.Column(c).Gap(12).Children(func() {
			ui.Text(c, "Workload metrics could not be loaded: "+err.Error()).FontSize(13).TextColor(p.Error).Wrap()
			a.basicCharts(c, p, d, v, true)
		})
		return
	}
	ui.Column(c).Gap(12).Children(func() {
		if m.ScopeNotice != "" {
			ui.Text(c.Key("scope"), m.ScopeNotice).FontSize(12).TextColor(p.Warning).Wrap()
		}
		if m.State == "detecting" || m.State == "unavailable" {
			ui.Text(c.Key("reason"), firstNonEmpty(m.Reason, "Checking request metrics and resource pressure…")).FontSize(13).TextColor(p.Text2).Wrap()
		} else if m.Reason != "" {
			ui.Text(c.Key("reason"), m.Reason).FontSize(12).TextColor(p.Warning).Wrap()
		}
		if _, ok := m.Panels["requests"]; ok {
			a.requestPanels(c.Key("requests"), p, d, v, m)
		}
		a.resourcePanels(c.Key("resources"), p, d, v, m)
		a.podComparison(c.Key("compare"), p, d, v, m)
	})
}

// noRequestsTitle names why there are no request charts, "" when there are.
func noRequestsTitle(m *workloadMetrics) string {
	for _, s := range m.Panels["requests"].Series {
		if slices.ContainsFunc(s.DataPoints, func(p promPoint) bool { return p.Value != nil }) {
			return ""
		}
	}
	switch m.Panels["requests"].State {
	case "error":
		return "Request metrics query failed"
	case "partial":
		return "Request metrics withheld"
	case "detecting":
		return "Checking request metrics…"
	}
	return "No usable HTTP metrics in this window"
}

func (a *App) requestPanels(c *ui.Context, p *palette, d *detailState, v *promView, m *workloadMetrics) {
	none := noRequestsTitle(m)
	sources := m.Sources[:0:0]
	for _, s := range m.Sources {
		if s.State == "available" || s.State == "stale" || s.ID == m.Source {
			sources = append(sources, s)
		}
	}
	ui.Column(c).Gap(10).Children(func() {
		ui.Row(c.Key("head")).Gap(10).AlignItems(ui.Center).Children(func() {
			heading(c, p, "Requests")
			if m.RateWindowSeconds > 0 {
				small(c, fmt.Sprintf("%d-minute rates", int(math.Round(m.RateWindowSeconds/60))), p.Text3)
			}
			ui.Box(c).Grow(1)
			if len(sources) > 1 {
				opts := []field.SelectOption{}
				for _, s := range sources {
					opts = append(opts, field.SelectOption{Value: s.ID, Label: s.Label + cond(s.State == "available", "", " (unavailable)")})
				}
				chosen := firstNonEmpty(v.source, m.Source)
				if field.Select(c.Key("source"), &chosen, field.SelectProps{Options: opts, Size: theme.Small}).Changed() {
					v.source = chosen
					a.loadProm(d)
				}
			}
		})
		if none != "" {
			ui.Column(c.Key("none")).Gap(4).Padding(12, 14).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
				ui.Text(c, none).FontSize(13).TextColor(p.Text2)
				if why := m.Panels["requests"].Reason; why != "" {
					ui.Text(c, why).FontSize(12).TextColor(p.Text3).Wrap()
				}
			})
			return
		}
		ui.Row(c.Key("row1")).Gap(16).AlignItems(ui.Stretch).Children(func() {
			a.panelChart(c.Key("rps"), p, v, m, "Requests / sec", []string{"requests"}, nil, "Ports combined · includes health checks and admin traffic.")
			a.panelChart(c.Key("errors"), p, v, m, "HTTP 5xx", []string{"errors"}, nil, "Not a gRPC error rate · excludes connection failures.")
		})
		ui.Row(c.Key("row2")).Gap(16).AlignItems(ui.Start).Children(func() {
			a.panelChart(c.Key("latency"), p, v, m, "Latency · p50 / p95", []string{"p50", "p95"}, nil, "At the selected observer · not end-to-end latency.")
			ui.Box(c).Grow(1).Basis(0).MinWidth(0).Padding(12, 14)
		})
	})
}

func (a *App) resourcePanels(c *ui.Context, p *palette, d *detailState, v *promView, m *workloadMetrics) {
	gke := m.ResourceSource == "gke"
	missing := false
	for _, k := range []string{"cpu", "memory"} {
		pn, ok := m.Panels[k]
		missing = missing || !ok || pn.State == "detecting" || pn.State == "error" || pn.State == "unavailable"
	}
	ui.Column(c).Gap(10).Children(func() {
		heading(c, p, cond(gke, "GKE system metrics", "Resources"))
		scope := m.History["resources"]
		if h, ok := m.History["cpu"]; ok {
			scope = h
		}
		if scope.Reason != "" {
			ui.Text(c.Key("history"), scope.Reason).FontSize(12).TextColor(p.Text3).Wrap()
		}
		per := func(key string) string { return cond(len(m.Panels[key].Series) > 1, " · per Pod", " · workload") }
		cpuRefs, memRefs := a.limitLines(p, d, "cpu", "Template "), a.limitLines(p, d, "memory", "Template ")
		ui.Row(c.Key("row1")).Gap(16).AlignItems(ui.Stretch).Children(func() {
			a.panelChart(c.Key("cpu"), p, v, m, "CPU usage"+per("cpu"), []string{"cpu"}, cpuRefs, "")
			a.panelChart(c.Key("memory"), p, v, m, cond(gke, "Non-evictable memory", "Memory working set")+per("memory"), []string{"memory"}, memRefs, "")
		})
		if _, ok := m.Panels["throttling"]; ok {
			ui.Row(c.Key("row2")).Gap(16).AlignItems(ui.Start).Children(func() {
				a.panelChart(c.Key("throttling"), p, v, m, "CPU throttled periods", []string{"throttling"}, nil, "% of CFS periods throttled, not CPU time lost.")
				ui.Box(c).Grow(1).Basis(0)
			})
		}
		if len(cpuRefs)+len(memRefs) > 0 {
			small(c.Key("template"), "Template lines: current values per Pod, not historical.", p.Text3)
		}
		small(c.Key("sidecars"), "Resource totals include reporting containers and sidecars.", p.Text3)
		if missing {
			a.basicCharts(c.Key("basic"), p, d, v, false)
		}
	})
}

// basicCharts are the charts matched by Pod name alone, for when the
// workload's own measurements are not there.
func (a *App) basicCharts(c *ui.Context, p *palette, d *detailState, v *promView, open bool) {
	ui.Column(c).Gap(10).Children(func() {
		if !open {
			b := ui.ButtonBase(c.Key("toggle")).Label("Basic CPU / memory").Row().Gap(6).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Icon(c, cond(v.basics, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
				small(c, "Basic CPU / memory · current Pods matched by name", p.Text2)
			})
			if b.Clicked() {
				v.basics = !v.basics
			}
		}
		if open || v.basics {
			a.chartGrid(c.Key("charts"), p, d, v, []string{"cpu", "memory"})
		}
	})
}

func (a *App) panelChart(c *ui.Context, p *palette, v *promView, m *workloadMetrics, title string, keys []string, refs []refLine, foot string) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(12, 14).Gap(8).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		var lines []chartLine
		unit, reason, state := "", "", ""
		for i, k := range keys {
			pn := m.Panels[k]
			unit, state = pn.Unit, firstNonEmpty(state, pn.State)
			reason = firstNonEmpty(reason, pn.Reason)
			more := chartLines(pn.Series, nil)
			if len(keys) > 1 && len(more) == 1 {
				more[0].name, more[0].color = k, metricSeries[i]
			}
			lines = append(lines, more...)
		}
		ui.Row(c.Key("title")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text).Grow(1)
			for i, k := range keys {
				now, n := 0.0, 0
				for _, s := range m.Panels[k].Series {
					if x, ok := lastValue(s); ok {
						now += x
						n++
					}
				}
				if n > 0 && (n == 1 || unit != "percent") {
					small(c.Key(i), cond(len(keys) > 1, k+" ", "")+formatMetric(now, unit), p.Text2)
				}
			}
		})
		ch := promChart{label: title, unit: unit, lines: lines, refs: refs, start: m.Start, end: m.End, height: 180}
		if !slices.ContainsFunc(lines, func(l chartLine) bool {
			return slices.ContainsFunc(l.points, func(q promPoint) bool { return q.Value != nil })
		}) {
			ui.Column(c).Height(180).Center().Children(func() {
				ui.Text(c, firstNonEmpty(reason, "No usable samples in this window.")).FontSize(12).TextColor(cond(state == "error", p.Error, p.Text3)).Wrap().TextAlign(ui.Center).MaxWidth(440)
			})
			return
		}
		a.drawPromChart(c.Key("chart"), v.hover, ch)
		chartLegend(c, p, ch)
		if reason != "" {
			ui.Text(c.Key("reason"), reason).FontSize(12).TextColor(p.Warning).Wrap()
		}
		if foot != "" {
			small(c.Key("foot"), foot, p.Text3)
		}
	})
}

// podReading is a Pod's latest sample of each resource.
type podReading struct {
	name   string
	values map[string]float64
}

func podReadings(m *workloadMetrics, sortBy string) []podReading {
	by := map[string]map[string]float64{}
	for _, k := range []string{"cpu", "memory", "throttling"} {
		for _, s := range m.Comparison[k].Series {
			pod := s.Labels["pod"]
			if x, ok := lastValue(s); ok && pod != "" {
				if by[pod] == nil {
					by[pod] = map[string]float64{}
				}
				by[pod][k] = x
			}
		}
	}
	out := make([]podReading, 0, len(by))
	for k, v := range by {
		out = append(out, podReading{k, v})
	}
	slices.SortFunc(out, func(a, b podReading) int {
		x, xok := a.values[sortBy]
		y, yok := b.values[sortBy]
		switch {
		case xok != yok:
			return cond(xok, -1, 1)
		case x != y:
			return cond(x > y, -1, 1)
		}
		return strings.Compare(a.name, b.name)
	})
	return out
}

func (a *App) podComparison(c *ui.Context, p *palette, d *detailState, v *promView, m *workloadMetrics) {
	if len(m.Comparison) == 0 {
		return
	}
	rows := podReadings(m, v.sortBy)
	summaryCard(c, p, lucide.Boxes(), "Compare current Pods · latest samples", "", nil, func() {
		if len(rows) == 0 {
			small(c, "No Pod samples available.", p.Text3)
			return
		}
		if m.PodsTotal > len(rows) {
			small(c, fmt.Sprintf("Comparing %d of %d current Pods", len(rows), m.PodsTotal), p.Text3)
		}
		cols := []struct{ key, label, unit string }{{"cpu", "CPU", "cores"}, {"memory", "Memory", "bytes"}, {"throttling", "Throttled", "percent"}}
		ui.Row(c.Key("head")).Gap(12).Children(func() {
			head := func(key, label string) ui.Element {
				b := ui.ButtonBase(c.Key(key)).Label("Sort by " + label).Row().Justify(cond(key == "name", ui.Start, ui.End)).Cursor(ui.CursorPointer)
				b.Children(func() { small(c, label+cond(v.sortBy == key, cond(key == "name", " ↑", " ↓"), ""), p.Text3) })
				if b.Clicked() {
					v.sortBy = key
				}
				return b
			}
			head("name", "Pod").Grow(1).Basis(0)
			for _, k := range cols {
				head(k.key, k.label).Width(110)
			}
		})
		for _, r := range rows {
			ui.Row(c.Key(r.name)).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					if inlineLink(c, p, r.name) {
						a.openRef("Pod", "", d.namespace, r.name)
					}
				})
				for _, k := range cols {
					x, ok := r.values[k.key]
					mono(c.Key(k.key), cond(ok, formatMetric(x, k.unit), "—"), p.Text2).Width(110).TextAlign(ui.End)
				}
			})
		}
	})
}

// hpaChart is an autoscaler's replicas over the last hour.
func (a *App) hpaChart(c *ui.Context, p *palette, d *detailState) {
	v := a.ensureProm(c, d)
	r := v.hpa.data
	if !v.chartable() || r == nil {
		return
	}
	title := "Activity (last 1h)"
	if v.hpa.err != nil {
		if statusCode(v.hpa.err) != http.StatusForbidden {
			return
		}
		appPanel(c, p, title, func() {
			ui.Text(c, "You don't have access to metrics for this resource").FontSize(13).TextColor(p.Text2)
			ui.Text(c, "Replica history is available to users who can read this HorizontalPodAutoscaler.").FontSize(12).TextColor(p.Text3).Wrap()
		})
		return
	}
	if r.ClusterScope != nil && clusterScopeWithheld(r.ClusterScope.State) {
		appPanel(c, p, title, func() {
			ui.Text(c, "Metrics withheld for this cluster").FontSize(13).TextColor(p.Text2)
			ui.Text(c, r.ClusterScope.Note).FontSize(12).TextColor(p.Text3).Wrap()
		})
		return
	}
	var lines []chartLine
	add := func(res *promResult, name string, color ui.Color, dashed bool) {
		if res != nil && len(res.Series) > 0 && hasSamples(res.Series[:1]) {
			lines = append(lines, chartLine{name, color, res.Series[0].DataPoints, dashed})
		}
	}
	add(r.Current, "current", metricSeries[0], false)
	add(r.Desired, "desired", metricSeries[3], true)
	if len(lines) == 0 {
		if r.Partial {
			appPanel(c, p, title, func() { ui.Text(c, "No replica history in a partial answer").FontSize(13).TextColor(p.Text3) })
		}
		return
	}
	slate := ui.Hex("#94a3b8")
	lo := 1.0
	if dig(d.read.Resource, "spec", "minReplicas") != nil {
		lo = float64(n64(d.read.Resource, "spec", "minReplicas"))
	}
	hi := float64(n64(d.read.Resource, "spec", "maxReplicas"))
	ch := promChart{label: "Replicas", lines: lines, height: 180, integers: true, refs: []refLine{{fmt.Sprintf("min %g", lo), lo, slate}, {fmt.Sprintf("max %g", hi), hi, slate}}}
	appPanel(c, p, title, func() {
		small(c, "Replicas", p.Text2)
		a.drawPromChart(c.Key("chart"), v.hover, ch)
		chartLegend(c, p, ch)
		if r.Partial {
			ui.Text(c, partialDataNote).FontSize(12).TextColor(p.Warning).Wrap()
		}
	})
}

// pvcNote is why a claim's use is not known, or "" when it is.
func pvcNote(v *promView) string {
	ans := v.pvc
	switch {
	case v.connecting || v.status != nil && v.status.Discovering:
		return "Discovering Prometheus…"
	case v.statusErr != nil && v.status == nil:
		return cond(statusCode(v.statusErr) == http.StatusForbidden, "Metrics access denied.", "Could not check the metrics connection.")
	case v.status == nil:
		return "Checking metrics availability…"
	case !v.chartable():
		return "Prometheus is not connected. Used space is unknown."
	case statusCode(ans.err) == http.StatusForbidden:
		return "You don't have access to usage metrics for this PVC."
	case ans.err != nil:
		return "The usage query failed. Used space is unknown."
	case ans.data == nil:
		return "Loading usage measurements…"
	}
	switch ans.data.Status {
	case prometheus.PVCUsageAvailable:
		return cond(ans.data.Capacity > 0, "", "Volume usage measurements are invalid. Used space is unknown.")
	case "no_series":
		return "No usage measurements reported for this volume."
	case "invalid_data":
		return "Volume usage measurements are invalid. Used space is unknown."
	case prometheus.PVCUsageQueryFailed:
		return "The usage query failed. Used space is unknown."
	case prometheus.PVCUsageNoPrometheus:
		return "Prometheus is not connected. Used space is unknown."
	case prometheus.PVCUsageAmbiguous:
		return "The metrics store holds several clusters, and Radar could not tell which series belong to this volume. Used space is unknown."
	case prometheus.PVCUsageScopeMismatch:
		return "The measurements found belong to another cluster. Used space is unknown."
	}
	return "Usage measurements are unavailable."
}

func (a *App) pvcUsage(c *ui.Context, p *palette, d *detailState) {
	v := a.ensureProm(c, d)
	appPanel(c, p, "Usage", func() {
		if note := pvcNote(v); note != "" {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, note).FontSize(13).TextColor(p.Text3).Wrap().Grow(1)
				if v.status != nil && !v.chartable() && !v.status.Discovering && !v.connecting {
					if a.settingsButton(c.Key("configure"), "Configure metrics", setSecondary, false) {
						a.openSettings(settingsMetrics)
					}
				}
			})
			return
		}
		u := v.pvc.data
		pct := 100 * float64(u.Used) / float64(u.Capacity)
		ink := p.Success
		switch {
		case pct >= 90:
			ink = p.Error
		case pct >= 75:
			ink = p.Warning
		}
		ui.Text(c, fmt.Sprintf("%s / %s (%.0f%%)", formatBytes(float64(u.Used)), formatBytes(float64(u.Capacity)), pct)).FontSize(13).TextColor(p.Text)
		ui.Box(c).Height(8).Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, p.Elevated, 4)
			r.W *= float32(math.Min(1, pct/100))
			pt.Fill(r, ink, 4)
		})
	})
}
