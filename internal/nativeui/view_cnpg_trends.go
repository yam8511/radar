package nativeui

import (
	"context"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/prometheus"
)

var pgHistoryRanges = []struct{ id, label string }{{"15m", "15 min"}, {"1h", "1 h"}, {"6h", "6 h"}, {"24h", "24 h"}}

const pgHistoryDefault = 1

// pgHistoryChart reads its samples as points that can be missing: the
// server's own type turns a null sample into a zero.
type pgHistoryChart struct {
	prometheus.CNPGHistoryChart
	Series []promSeries `json:"series"`
}

type pgHistory struct {
	cnpgsvc.CNPGClusterHistoryResponse
	Charts []pgHistoryChart `json:"charts"`
}

func (h *pgHistory) ok() bool { return h.Source == "prometheus" && h.State == "ok" }

func (c *Client) CNPGHistory(ctx context.Context, namespace, name, span string) (pgHistory, error) {
	var out pgHistory
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/history", url.Values{"range": {span}}, &out)
	return out, err
}

func (a *App) pgReadHistory(d *detailState, span int) *loaded[pgHistory] {
	o := d.pg()
	l := &o.performance.history[span]
	id := pgHistoryRanges[span].id
	pollRead(a, o.due, "history/"+id, l, cond(span == 0, 30*time.Second, time.Minute), func(ctx context.Context) (pgHistory, error) {
		return a.client.CNPGHistory(ctx, d.namespace, d.name, id)
	}, nil)
	return l
}

var pgChartGroups = []struct {
	id, label string
	charts    []string // Prometheus chart ids, as the server names them
}{
	{"", "All", nil},
	{"replication", "Replication", []string{"replicationLag"}},
	{"sessions", "Sessions", []string{"sessions", "waiting"}},
	{"throughput", "Throughput", []string{"tps", "deadlocks", "tempBytes", "checkpoints"}},
	{"storage", "Storage & WAL", []string{"walArchive", "walSize", "pvcUsed", "databaseSize"}},
}

// openCNPGHistory opens Performance on its history charts; group is
// "replication", "sessions", "throughput" or "storage".
func (a *App) openCNPGHistory(d *detailState, group string) {
	st := &d.pg().performance
	st.section, st.group = pgPerfHistory, 0
	for i, g := range pgChartGroups {
		if g.id == group {
			st.group = i
		}
	}
	a.setTab(tabPGPerformance)
}

// pgTrendCard is one chart with what it was drawn from.
type pgTrendCard struct {
	title, unit, meta, metaTip string
	lines                      []chartLine
	refs                       []refLine
	gaps                       []pgGap
	start, end                 int64
	step                       int64  // of the source; 0 when a click selects nothing
	missing                    string // instances without a line, and why
	empty                      string // stands in for the chart
	foot                       string
	control                    func()
}

func (a *App) pgTrends(c *ui.Context, p *palette, d *detailState, inst *cnpgsvc.CNPGInstanceRuntime, denied string) {
	st := &d.pg().performance
	h := a.pgReadHistory(d, st.span)
	loading := !h.ok && h.err == nil
	fromProm := h.ok && h.data.ok()
	fallback := cond(denied != "", "In-page samples need "+denied+" too.", "Below: samples since this page opened.")

	ui.Row(c.Key("range")).Wrap().Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
		if h.ok && h.data.Source == "prometheus" || loading && slices.ContainsFunc(st.history[:], func(l loaded[pgHistory]) bool { return l.ok && l.data.Source == "prometheus" }) {
			var labels []string
			for _, r := range pgHistoryRanges {
				labels = append(labels, r.label)
			}
			if a.segments(c, labels, nil, &st.span) {
				st.interval = nil
			}
		}
		t := "Sampled every 5 s since this page opened · gaps are hatched, never zero"
		switch {
		case fromProm:
			t = "From Prometheus · one point every " + pgSpan(float64(cond(h.data.StepSeconds > 0, h.data.StepSeconds, 60)))
			if h.data.Isolation != nil {
				t += " · " + h.data.Isolation.Note
			}
		case loading:
			t = "Checking for Prometheus…"
		case denied != "":
			t = "No trend source readable"
		}
		setHint(c, p, t)
		if fromProm || !loading && denied == "" && len(st.samples) >= 2 {
			setHint(c, p, "Drag across a chart, or click a point, to select an interval.")
		}
	})

	notice := ""
	switch {
	case fromProm:
		notice = h.data.Reason
	case h.ok && h.data.Source == "none":
		notice = "History needs Prometheus. " + orDefault(h.data.Reason, "Radar is not connected to one") + ". " + cond(denied != "", fallback, "These trends cover only the time since this page opened.")
	case h.ok && h.data.Source == "prometheus":
		notice = "Prometheus history is not shown: " + h.data.Reason + ". " + fallback
	case h.err != nil:
		notice = "History could not be loaded: " + h.err.Error() + ". " + fallback
	}
	if notice != "" {
		pgConfNotice(c.Key("notice"), p, func() { setSmall(c, p, notice) })
	}

	var groups []string
	for _, g := range pgChartGroups {
		groups = append(groups, g.label)
	}
	ui.Row(c.Key("groups")).Children(func() { a.segments(c, groups, nil, &st.group) })
	if st.interval != nil {
		a.pgIntervalChip(c.Key("interval"), p, d, *st.interval)
	}

	var standbys, pods []string
	for _, i := range d.pg().rt().Instances {
		pods = append(pods, i.Pod)
		if i.Role == "replica" {
			standbys = append(standbys, i.Pod)
		}
	}
	var cards []pgTrendCard
	switch {
	case fromProm:
		for _, ch := range h.data.Charts {
			if st.group == 0 || slices.Contains(pgChartGroups[st.group].charts, ch.ID) {
				cards = append(cards, pgHistoryCard(p, &h.data, ch, standbys, pods))
			}
		}
	case loading || denied != "":
		return
	case len(st.samples) < 2:
		pgConfNote(c.Key("collecting"), p, "Collecting samples… These trends start when this page opens and cover up to the last hour it stays open.")
		return
	default:
		cards = a.pgSampledCards(c, p, d, inst, standbys, pods)
	}
	ui.Row(c.Key("charts")).Wrap().Gap(16).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
		for _, card := range cards {
			a.pgTrendCard(c.Key(card.title), p, st, card)
		}
		if len(cards)%2 == 1 {
			ui.Box(c.Key("filler")).Grow(1).Basis(pgChartBasis)
		}
	})
}

// pgChartBasis puts two charts side by side from 820 points on.
const pgChartBasis = 402

func pgSeriesColor(i, n int) ui.Color {
	if n == 1 {
		return ui.Hex("#60a5fa")
	}
	return metricSeries[i%len(metricSeries)]
}

func pgNoLine(pods []string, why func(them string) string) string {
	if len(pods) == 0 {
		return ""
	}
	return "No line for " + strings.Join(pods, ", ") + ": " + why(cond(len(pods) == 1, "it", "them")) + "."
}

func pgHistoryCard(p *palette, h *pgHistory, ch pgHistoryChart, standbys, pods []string) pgTrendCard {
	card := pgTrendCard{title: ch.Title, unit: ch.Unit, start: parseTime(h.Start).Unix(), end: parseTime(h.End).Unix(), step: int64(cond(h.StepSeconds > 0, h.StepSeconds, 60))}
	if ch.Unit == "per second" || ch.Unit == "per minute" {
		card.unit = ""
	}
	var names []string
	for i, s := range ch.Series {
		name := orDefault(s.Labels[ch.SeriesBy], ch.Title)
		names = append(names, name)
		card.lines = append(card.lines, chartLine{name: name, color: pgSeriesColor(i, len(ch.Series)), points: s.DataPoints})
	}
	for i, t := range ch.Thresholds {
		card.refs = append(card.refs, refLine{t.Label, t.Value, cond(i == len(ch.Thresholds)-1, p.Error, p.Warning)})
	}
	// Omitted lines may include the ones that look missing, so nothing is
	// claimed then.
	if (ch.State == "ok" || ch.State == "empty") && ch.Omitted == 0 {
		var expected []string
		switch {
		case ch.ID == "replicationLag":
			expected = standbys
		case ch.SeriesBy == "pod":
			expected = pods
		}
		card.missing = pgNoLine(pgUncharted(expected, names), func(them string) string { return "Prometheus has no samples from " + them + " in this range" })
	}
	card.foot = "Source: " + ch.Source
	if ch.ID == "pvcUsed" && h.PVCIsolation != nil {
		card.foot += " · " + h.PVCIsolation.Note
	}
	if ch.Omitted > 0 {
		card.foot += fmt.Sprintf(" · %d more series not shown", ch.Omitted)
	}
	if ch.State == "ok" {
		card.meta, card.metaTip = fmt.Sprintf("%d/%d samples", ch.Covered, ch.Steps), "Evaluation steps in this range with at least one sample"
		card.gaps = pgHistoryGaps(card.lines, card.start, card.end, card.step)
		if len(card.gaps) > 0 {
			card.foot += " · hatched: no sample"
		}
		return card
	}
	card.empty = pgChartState(ch)
	return card
}

func pgChartState(ch pgHistoryChart) string {
	switch ch.State {
	case "empty":
		return "Nothing to plot: " + orDefault(ch.Reason, "no values in this range") + "."
	case "noSeries":
		if ch.Reason == "" {
			return "Not scraped."
		}
		return strings.ToUpper(ch.Reason[:1]) + ch.Reason[1:] + "."
	case "denied":
		return "No access: needs " + orDefault(grantText(ch.Grant), "more permissions") + "."
	case "notRead":
		return "Not read: " + orDefault(ch.Reason, "no source") + "."
	}
	return orDefault(ch.Reason, "Could not be read.")
}

// pgSampledCards are the charts of what this page read since it opened.
func (a *App) pgSampledCards(c *ui.Context, p *palette, d *detailState, inst *cnpgsvc.CNPGInstanceRuntime, standbys, pods []string) []pgTrendCard {
	st := &d.pg().performance
	samples := st.samples
	group := pgChartGroups[st.group].id
	approximate, capped := false, false
	lagging, reporting := map[string]bool{}, map[string]bool{}
	for _, s := range samples {
		approximate = approximate || s.approximate
		capped = capped || len(s.databases) >= 200
		for k := range s.lag {
			lagging[k] = true
		}
		for k := range s.pods {
			reporting[k] = true
		}
	}
	rateNote := "rates between the exporter's query runs (cnpg_last_update_timestamp); a change of primary or a counter reset is a gap"
	if approximate {
		rateNote = "approximate: the exporter publishes no cnpg_last_update_timestamp, so rates use the time Radar fetched each reading"
	}
	type line struct {
		name   string
		points []promPoint
	}
	var out []pgTrendCard
	add := func(in, title, unit, source, empty string, rate bool, lines ...line) *pgTrendCard {
		if group != "" && group != in {
			return &pgTrendCard{}
		}
		card := pgTrendCard{title: title, unit: unit, start: samples[0].at, end: samples[len(samples)-1].at,
			foot: "Source: " + source + ", sampled by this page · " + cond(rate, rateNote, "gaps break the line, never zero")}
		drawn := false
		for i, l := range lines {
			card.lines = append(card.lines, chartLine{name: l.name, color: pgSeriesColor(i, len(lines)), points: l.points})
			drawn = drawn || slices.ContainsFunc(l.points, func(p promPoint) bool { return p.Value != nil })
		}
		card.gaps = pgSampleGaps(card.lines)
		if rate && approximate {
			card.meta = "approximate"
		}
		if !drawn {
			card.empty = empty
		}
		out = append(out, card)
		return &out[len(out)-1]
	}
	perKey := func(keys []string, pick func(s *pgSample, key string) *float64) []line {
		var lines []line
		for _, k := range keys {
			lines = append(lines, line{k, pgGauge(samples, func(s *pgSample) *float64 { return pick(s, k) })})
		}
		return lines
	}
	rate := func(name, key string, per float64) line { return line{name, pgRate(samples, key, per)} }
	const noSample = "No sample since this page opened."
	const noRate = "Needs two exporter readings from the same primary since this page opened."

	lag := slices.Sorted(maps.Keys(lagging))
	x := add("replication", "Replay lag per standby", "seconds", "the primary's pg_stat_replication", "No standby reported by the primary since this page opened.", false,
		perKey(lag, func(s *pgSample, k string) *float64 { return s.lag[k] })...)
	x.refs = []refLine{{"5 s", 5, p.Warning}, {"30 s", 30, p.Error}}
	x.missing = pgNoLine(pgUncharted(standbys, lag), func(them string) string {
		return "the primary has not listed " + them + " as a connected standby since this page opened"
	})
	from := slices.Sorted(maps.Keys(reporting))
	x = add("sessions", "Client sessions per instance", "count", "cnpg_backends_total on each instance, platform sessions excluded", noSample, false,
		perKey(from, func(s *pgSample, k string) *float64 { return s.pods[k].total })...)
	x.missing = pgNoLine(pgUncharted(pods, from), func(them string) string { return "no reading from " + them + " since this page opened" })

	of := ""
	if inst != nil {
		of = inst.Pod
	} else if len(from) > 0 {
		of = from[0]
	}
	states := perKey(pgStateGroups, func(s *pgSample, g string) *float64 {
		if s.pods[of].byState == nil {
			return nil
		}
		n := 0.0
		for state, v := range s.pods[of].byState {
			if pgStateGroup(state) == g {
				n += v
			}
		}
		return &n
	})
	x = add("sessions", "Sessions by state"+cond(of != "", " ("+of+")", ""), "count", "cnpg_backends_total by state on the instance picked above", noSample, false, states...)
	if len(pods) > 1 && inst != nil {
		x.control = func() { a.pgPicker(c, p, d, inst) }
	}
	add("sessions", "Sessions waiting on locks", "count", "cnpg_backends_waiting_total on each instance", noSample, false,
		perKey(from, func(s *pgSample, k string) *float64 { return s.pods[k].waiting })...)
	add("throughput", "Transactions per second (primary)", "", "xact_commit / xact_rollback", noRate, true, rate("commits", "commits", 1), rate("rollbacks", "rollbacks", 1))
	add("throughput", "Cache hit ratio (primary)", "percent", "blks_hit / (blks_hit + blks_read)", noRate, true, line{"hit ratio", pgCacheHit(samples)})
	add("storage", "WAL archived / failed per minute", "", "pg_stat_archiver archived_count / failed_count on the primary", noRate, true, rate("archived", "archived", 60), rate("failed", "failed", 60))
	add("storage", "WAL on disk (primary)", "bytes", `cnpg_collector_pg_wal{value="size"} on the primary`, noSample, false,
		line{"WAL", pgGauge(samples, func(s *pgSample) *float64 { return s.walBytes })})
	all, shown := pgChartedDatabases(samples, st.databases, st.allDatabases)
	x = add("storage", "Database size (primary)", "bytes", "pg_database size_bytes on the primary, "+cond(st.allDatabases, "every database", cond(len(st.databases) > 0, "the databases picked", "the five largest")), noSample, false,
		perKey(shown, func(s *pgSample, k string) *float64 {
			if v, ok := s.databases[k]; ok {
				return &v
			}
			return nil
		})...)
	if len(all) > 5 {
		x.control = func() { pgDatabasePicker(c, p, st, all, shown) }
	}
	if capped {
		x.foot += " · The exporter reports the 200 largest databases; smaller ones are not sampled."
	}
	add("throughput", "Checkpoints per minute (primary)", "", "pg_stat_checkpointer (17+) or pg_stat_bgwriter checkpoints_timed / _req", noRate, true, rate("timed", "timed", 60), rate("requested", "requested", 60))
	add("throughput", "Deadlocks per minute (primary)", "", "pg_stat_database deadlocks, all databases", noRate, true, rate("deadlocks", "deadlocks", 60))
	add("throughput", "Temporary file writes (primary)", "bytes", "pg_stat_database temp_bytes per second, all databases", noRate, true, rate("bytes/s", "tempBytes", 1))
	return out
}

func pgDatabasePicker(c *ui.Context, p *palette, st *cnpgPerformanceState, all, shown []string) {
	ui.Row(c).Wrap().Gap(4).MinWidth(0).Children(func() {
		chip := func(key, label string, on bool) bool {
			b := ui.ButtonBase(c.Key(key)).Label(label).Padding(2, 6).Radius(6).Cursor(ui.CursorPointer).Border(1, cond(on, p.Accent, p.Border))
			if on {
				b.Background(p.Accent.Alpha(0.12))
			}
			b.Children(func() { ui.Text(c, label).Font(fontMono).FontSize(11).TextColor(cond(on, p.Text, p.Text2)) })
			return b.Clicked()
		}
		picking := !st.allDatabases && len(st.databases) > 0
		if chip("five", "five largest", !st.allDatabases && !picking) {
			st.databases, st.allDatabases = nil, false
		}
		if chip("all", fmt.Sprint("all ", len(all)), st.allDatabases) {
			st.databases, st.allDatabases = nil, true
		}
		for _, d := range all {
			if !chip("db/"+d, d, picking && slices.Contains(shown, d)) {
				continue
			}
			next := slices.Clone(shown)
			if i := slices.Index(next, d); i >= 0 {
				next = slices.Delete(next, i, i+1)
			} else {
				next = append(next, d)
			}
			st.databases, st.allDatabases = next, false
		}
	})
}

func pgClock(t float64) string { return time.Unix(int64(t), 0).Local().Format("15:04:05") }

func (a *App) pgIntervalChip(c *ui.Context, p *palette, d *detailState, g pgGap) {
	ui.Row(c).Wrap().Gap(10).Padding(6, 12).AlignItems(ui.Center).Radius(8).Border(1, p.Accent.Alpha(0.4)).Background(p.Accent.Alpha(0.1)).Children(func() {
		ui.Text(c, pgClock(g.start)+" – "+pgClock(g.end)).FontSize(13).FontWeight(500).TextColor(p.Text)
		small(c, pgSpan(g.end-g.start)+" selected", p.Text3)
		since, until := time.Unix(int64(g.start), 0), time.Unix(int64(g.end), 0)
		if pgConfLink(c, p, "Logs in this interval") {
			a.openCNPGLogs(d, "", "", since, until)
		}
		if pgConfLink(c, p, "Activity in this interval") {
			a.openCNPGActivity(d, since, until)
		}
		ui.Box(c).Grow(1)
		if a.iconButton(c, lucide.X(), "Clear the selected interval", p.Text3) {
			d.pg().performance.interval = nil
		}
	})
}

func (a *App) pgTrendCard(c *ui.Context, p *palette, st *cnpgPerformanceState, card pgTrendCard) {
	ui.Column(c).Grow(1).Basis(pgChartBasis).MinWidth(0).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Row(c).Padding(10, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
			ui.Text(c, card.title).FontSize(13).FontWeight(600).TextColor(p.Text).Grow(1).Basis(0).MinWidth(0).SingleLine()
			if card.meta != "" {
				mono(c, card.meta, p.Text3).Shrink(0).Tooltip(card.metaTip)
			}
		})
		ui.Column(c).Padding(12).Gap(8).Grow(1).MinWidth(0).Children(func() {
			if card.control != nil {
				ui.Column(c.Key("control")).MinWidth(0).Children(card.control)
			}
			if card.empty != "" {
				ui.Column(c.Key("empty")).Height(96).Center().Padding(0, 16).Radius(8).Border(1, p.Border).BorderStyle(ui.BorderDashed).Children(func() {
					ui.Text(c, orDefault(card.missing, card.empty)).FontSize(13).TextColor(cond(card.missing != "", toneInk(p, ToneDegraded), p.Text3)).Wrap().TextAlign(ui.Center)
				})
				return
			}
			if card.missing != "" {
				setWarn(c.Key("missing"), p, card.missing)
			}
			a.pgTrendChart(c.Key("chart"), p, st, card)
			chartLegend(c, p, promChart{lines: card.lines, refs: card.refs})
		})
		ui.Column(c).Padding(8, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() { setHint(c, p, card.foot) })
	})
}

// pgDrag is a press across one chart, in points along its plot.
type pgDrag struct {
	chart    string
	from, to float32
}

// pgSelected is the interval a press picked: what it was dragged across, or
// the one step under a click.
func pgSelected(card pgTrendCard, from, to, width float32) *pgGap {
	at := func(x float32) float64 {
		return float64(card.start) + float64(x/width)*float64(card.end-card.start)
	}
	lo, hi := min(from, to), max(from, to)
	if hi-lo >= 6 {
		return &pgGap{start: math.Floor(at(lo)), end: math.Ceil(at(hi))}
	}
	if card.step <= 0 {
		return nil
	}
	half := float64(card.step) / 2
	return &pgGap{start: math.Floor(max(float64(card.start), at(lo)-half)), end: math.Ceil(min(float64(card.end), at(lo)+half))}
}

// pgTrendChart draws lines over time with the stretches nothing was read in
// hatched, and selects an interval by dragging or a click.
func (a *App) pgTrendChart(c *ui.Context, p *palette, st *cnpgPerformanceState, card pgTrendCard) {
	if st.hover == nil {
		st.hover, st.keyed = map[string]float32{}, map[string]float32{}
	}
	const ml, mr, mt, mb, height, ticks = 64, 12, 8, 24, 200, 4
	from, to := card.start, max(card.end, card.start+1)
	hi := 0.0
	_, times := pgPresent(card.lines)
	for _, l := range card.lines {
		for _, q := range l.points {
			if q.Value != nil {
				hi = max(hi, *q.Value)
			}
		}
	}
	for _, r := range card.refs {
		hi = max(hi, r.value)
	}
	top := cond(hi > 0, hi*1.1, 1)
	if card.unit == "count" {
		top = max(ticks, math.Ceil(top/ticks)*ticks)
	}
	if hi == 0 && strings.HasPrefix(card.unit, "bytes") {
		top = ticks
	}
	if card.unit == "percent" {
		top = min(top, max(hi, 100))
	}
	span := float64(to - from)
	hover, over := st.hover[card.title]
	over = over && hover >= 0
	if at, ok := st.keyed[card.title]; ok {
		hover, over = at, true
	}

	box := ui.Box(c).Height(height).Label(card.title + " chart").Cursor(ui.CursorResizeColumn)
	plot := box.Bounds().W - ml - mr
	toX := func(r ui.Rect, t float64) float32 { return r.X + ml + float32((t-float64(from))/span)*(r.W-ml-mr) }
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		pw, ph := r.W-ml-mr, float32(height-mt-mb)
		toY := func(v float64) float32 { return r.Y + mt + ph - float32(v/top)*ph }
		vertical := func(x float32, color ui.Color, w float32) {
			pt.StrokePath(new(ui.Path).MoveTo(x, r.Y+mt).LineTo(x, r.Y+mt+ph).Dash(0, 4, 4), w, color)
		}
		for i := range ticks + 1 {
			y := toY(top / ticks * float64(i))
			line := new(ui.Path).MoveTo(r.X+ml, y).LineTo(r.X+r.W-mr, y)
			if i > 0 {
				line.Dash(0, 4, 4)
			}
			pt.StrokePath(line, 1, p.Border.Alpha(0.5))
		}
		for _, g := range card.gaps {
			x1, x2 := max(r.X+ml, toX(r, g.start)), min(r.X+ml+pw, toX(r, g.end))
			if x2 > x1 {
				pgHatch(pt, ui.Rect{X: x1, Y: r.Y + mt, W: x2 - x1, H: ph}, p.Text3.Alpha(0.22))
			}
		}
		for _, l := range card.lines {
			a.drawLine(pt, l, func(t int64) float32 { return toX(r, float64(t)) }, toY, toY(0), len(card.lines) == 1)
		}
		for _, ref := range card.refs {
			y := toY(ref.value)
			pt.StrokePath(new(ui.Path).MoveTo(r.X+ml, y).LineTo(r.X+r.W-mr, y).Dash(0, 5, 4), 1.2, ref.color)
		}
		band := func(x1, x2 float32) {
			x1, x2 = max(x1, r.X+ml), min(x2, r.X+ml+pw)
			if x2 >= x1 {
				pt.Fill(ui.Rect{X: x1, Y: r.Y + mt, W: max(2, x2-x1), H: ph}, p.Accent.Alpha(0.15), 0)
			}
		}
		if st.drag != nil && st.drag.chart == card.title {
			band(r.X+ml+min(st.drag.from, st.drag.to), r.X+ml+max(st.drag.from, st.drag.to))
		} else if st.interval != nil {
			band(toX(r, st.interval.start), toX(r, st.interval.end))
		}
		if over {
			vertical(r.X+ml+hover, p.Text3, 1)
		}
	}).Children(func() {
		for i := range ticks + 1 {
			ui.Text(c.Key(fmt.Sprint("y", i)), formatMetric(top/ticks*float64(i), card.unit)).Font(fontMono).FontSize(10).TextColor(p.Text3).SingleLine().
				Absolute().Left(0).Width(ml - 6).TextAlign(ui.End).Top(mt + (height-mt-mb)*(1-float32(i)/ticks) - 7)
		}
		ui.Row(c.Key("x")).Absolute().Left(ml).Right(mr).Bottom(0).Justify(ui.SpaceBetween).Children(func() {
			for i := range 5 {
				at := from + int64(span/4*float64(i))
				label := costTickLabel(at, to-from)
				if to-from < 300 {
					label = pgClock(float64(at))
				}
				ui.Text(c.Key(i), label).Font(fontMono).FontSize(10).TextColor(p.Text3)
			}
		})
	})

	if card.step > 0 && plot > 0 {
		move := func(by float64) func() {
			return func() {
				at := max(0, hover) + float32(by*float64(card.step)/span)*plot
				st.keyed[card.title] = max(0, min(plot, at))
				c.Invalidate()
			}
		}
		pick := func() {
			at := max(0, hover)
			st.interval = pgSelected(card, at, at, plot)
			c.Invalidate()
		}
		box.Focusable().OnShortcut(0, ui.KeyLeft, move(-1)).OnShortcut(0, ui.KeyRight, move(1)).OnShortcut(0, ui.KeyEnter, pick).OnShortcut(0, ui.KeySpace, pick)
	}

	x, _, inside := box.PointerPosition()
	x = max(0, min(plot, x-ml))
	pressed := box.Pressed()
	dragging := st.drag != nil && st.drag.chart == card.title
	switch {
	case pressed && !dragging && plot > 0:
		st.drag = &pgDrag{card.title, x, x}
	case pressed && dragging:
		st.drag.to = x
	case dragging:
		if inside {
			st.drag.to = x
		}
		picked := pgSelected(card, st.drag.from, st.drag.to, plot)
		st.drag = nil
		if picked != nil && !box.PressCanceled() {
			st.interval = picked
			c.Invalidate()
		}
	}
	if !inside || plot <= 0 {
		st.hover[card.title] = -1
		return
	}
	if st.hover[card.title] != x {
		delete(st.keyed, card.title)
	}
	st.hover[card.title] = x
	at := float64(from) + float64(x/plot)*span
	for _, g := range card.gaps {
		if at >= g.start && at <= g.end {
			box.Tooltip(time.Unix(int64(at), 0).Local().Format("Jan 2 15:04:05") + "\n" + g.label)
			return
		}
	}
	if len(times) == 0 {
		return
	}
	best := times[0]
	for _, t := range times {
		if math.Abs(float64(t)-at) < math.Abs(float64(best)-at) {
			best = t
		}
	}
	box.Tooltip(chartTip(promChart{lines: card.lines, unit: card.unit}, best))
}

// pgHatch fills a rectangle with diagonal lines, cut at its edges.
func pgHatch(pt *ui.Painter, r ui.Rect, color ui.Color) {
	for x := r.X - r.H; x < r.X+r.W; x += 8 {
		x1, x2 := max(x, r.X), min(x+r.H, r.X+r.W)
		if x2 > x1 {
			pt.StrokePath(new(ui.Path).MoveTo(x1, r.Y+r.H-(x1-x)).LineTo(x2, r.Y+r.H-(x2-x)), 1, color)
		}
	}
}
