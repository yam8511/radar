package nativeui

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/internal/prometheus"
)

// What Prometheus says about a WorkerPool's delivery and a Node's snapshot
// uploads, from the server's curated Agent Substrate series.

const subPoolHealthEvery = time.Minute

// subPoolChart repeats prometheus.SubstrateChart with samples that may be
// missing: decoded into its plain numbers, a gap would read as 0.
type subPoolChart struct {
	ID         string                     `json:"id"`
	Title      string                     `json:"title"`
	Unit       string                     `json:"unit"`
	Population string                     `json:"population"`
	Source     string                     `json:"source"`
	State      string                     `json:"state"`
	Reason     string                     `json:"reason"`
	Isolation  prometheus.SeriesIsolation `json:"isolation"`
	Series     []promSeries               `json:"series"`
	Omitted    int                        `json:"omitted"`
}

type subPoolHealth struct {
	Status      string                       `json:"status"`
	Reason      string                       `json:"reason"`
	Start       int64                        `json:"start"`
	End         int64                        `json:"end"`
	StepSeconds int64                        `json:"stepSeconds"`
	Charts      []subPoolChart               `json:"charts"`
	Verdict     *prometheus.SubstrateVerdict `json:"verdict"`
}

type subPoolHealthState struct {
	loaded[subPoolHealth]
	due map[string]time.Time
}

// subPoolCharted is whether Agent Substrate has charts of the object.
func (a *App) subPoolCharted(item KindItem) bool {
	return isSubPool(item) || item.Kind == "Node" && !item.CRD && a.substrateInstalled()
}

// subPoolHealthOf reads the object's Substrate series while something of them
// is on screen, once a metrics store is connected.
func (a *App) subPoolHealthOf(c *ui.Context, d *detailState) (*promView, *subPoolHealthState) {
	v := a.ensureProm(c, d)
	h := &v.substrate
	if h.due == nil {
		h.due = map[string]time.Time{}
	}
	if a.switching() || d.name == "" || v.status == nil || !v.status.Connected {
		return v, h
	}
	path := objectPath("/prometheus/substrate/nodes", d.name)
	if isSubPool(d.item) {
		path = objectPath("/prometheus/substrate/workerpools", d.namespace, d.name)
	}
	pollRead(a, h.due, "health", &h.loaded, subPoolHealthEvery, func(ctx context.Context) (subPoolHealth, error) {
		var out subPoolHealth
		err := a.client.do(ctx, http.MethodGet, path, url.Values{"range": {"1h"}}, &out)
		return out, err
	}, nil)
	c.After(homeStep)
	return v, h
}

// subPoolMetric writes a value as the web UI's charts do.
func subPoolMetric(v float64, unit string) string {
	fix := func(v float64, n int) string { return strconv.FormatFloat(v, 'f', n, 64) }
	large := func(v float64) string {
		switch {
		case v < 1e6:
			return fix(v/1e3, 1) + "k"
		case v < 1e9:
			return fix(v/1e6, 1) + "M"
		}
		return fix(v/1e9, 2) + "G"
	}
	switch {
	case v == 0:
		return "0"
	case v < 0:
		return "-" + subPoolMetric(-v, unit)
	}
	switch unit {
	case "percent":
		return fix(v, cond(v < 1, 2, 1)) + "%"
	case "workers":
		// Averaged across replicas: 1.5 workers is not 2.
		if v < 10000 {
			return fix(v, cond(v == math.Trunc(v), 0, 1))
		}
		return large(v)
	case "count":
		if v < 10000 {
			return fix(v, 0)
		}
		return large(v)
	case "seconds":
		switch {
		case v < 0.001:
			return fix(v*1e6, 0) + "µs"
		case v < 1:
			return fix(v*1000, cond(v < 0.01, 2, 0)) + "ms"
		case v < 60:
			return fix(v, cond(v < 10, 2, 1)) + "s"
		case v < 3600:
			return fix(v/60, 1) + "m"
		}
		return fix(v/3600, 1) + "h"
	}
	switch {
	case v < 0.01:
		return strconv.FormatFloat(v, 'e', 1, 64)
	case v < 1:
		return fix(v, 3)
	case v < 100:
		return fix(v, 2)
	case v < 10000:
		return fix(v, 0)
	}
	return large(v)
}

// subPoolCount keeps an averaged count approximate rather than rounding it to
// a whole one.
func subPoolCount(v float64) string {
	if v == math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return "≈" + strconv.FormatFloat(v, 'f', cond(math.Abs(v) < 10, 1, 0), 64)
}

// subPoolDelivery is the pool's Delivery metrics row: what the last hour
// says, or why there is nothing to say.
func subPoolDelivery(v *promView, h *subPoolHealthState, namespace string) (text string, known bool) {
	switch {
	case statusCode(h.err) == http.StatusForbidden:
		return "Requires get on workerpools.ate.dev in " + namespace, false
	case v.status == nil && v.statusErr != nil:
		return "Prometheus connection status could not be read", false
	case v.status == nil:
		return "Checking Prometheus…", false
	case !v.status.Connected:
		return "Prometheus is not connected", false
	case h.err != nil:
		return h.err.Error(), false
	case !h.ok:
		return "Reading Prometheus…", false
	case h.data.Status == "notFound":
		return "No Substrate series for this pool", false
	case h.data.Status != "available":
		return orDefault(h.data.Reason, "Reading Prometheus…"), false
	}
	var parts []string
	if h.data.Verdict != nil {
		for _, f := range h.data.Verdict.Facts {
			if f.ID != "resumeP95" && f.ID != "resumeFailures" && f.ID != "crashes" {
				continue
			}
			val := "unavailable"
			switch {
			case f.State == "ok" && f.Value != nil:
				val = subPoolMetric(*f.Value, f.Unit)
			case f.State == "empty":
				val = "none recorded"
			}
			parts = append(parts, f.Label+" "+val)
		}
	}
	if len(parts) == 0 {
		return "Resume and crash readings unavailable", false
	}
	return strings.Join(parts, " · "), true
}

// ---- A Node's verdict

// subPoolNodeVerdict is the judgement on a Node's snapshot uploads, nil while
// there is none to read. A failed refresh must not keep asserting the last one.
func subPoolNodeVerdict(v *promView, h *subPoolHealthState) *prometheus.SubstrateVerdict {
	switch {
	case v.status == nil || !v.status.Connected || statusCode(h.err) == http.StatusForbidden:
		return nil
	case h.err != nil:
		return &prometheus.SubstrateVerdict{State: "unknown", Reason: "Radar could not read Prometheus: " + h.err.Error()}
	case h.ok && h.data.Status == "available":
		return h.data.Verdict
	}
	return nil
}

func subPoolVerdictText(v *prometheus.SubstrateVerdict) (chip string, tone Tone, meaning string) {
	switch v.State {
	case "uploadsOverdue":
		return "Uploads overdue", ToneDegraded, "Some actor snapshots on this node are overdue for upload to object storage. Until Substrate confirms them stored, losing this node could lose that snapshot state."
	case "noUploadsOverdue":
		return "No overdue uploads", ToneNeutral, "No snapshot upload is overdue on this node. Snapshots with no storage destination are not counted."
	}
	if v.Reason != "" {
		return "Unknown", ToneNeutral, subPoolSentence(v.Reason)
	}
	return "Unknown", ToneNeutral, "Radar could not read this node's snapshot uploads from Prometheus."
}

func subPoolSentence(s string) string {
	if strings.HasSuffix(s, ".") {
		return s
	}
	return s + "."
}

var subPoolOverdueBands = map[string]string{"under_1m": "under 1m", "1m_to_5m": "1–5m", "5m_to_15m": "5–15m", "over_15m": "over 15m"}

func subPoolFactText(f prometheus.SubstrateFact) pgHARun {
	switch {
	case f.State == "unavailable" || f.State != "empty" && f.Value == nil:
		return pgHARun{Text: "Unavailable", Shade: shadeFaint, Tip: orDefault(f.Reason, "Radar could not read this from Prometheus")}
	case f.State == "empty":
		return pgHARun{Text: "None", Tip: f.Reason}
	}
	if f.ID != "overdueUploads" {
		return pgTxt(subPoolMetric(*f.Value, f.Unit))
	}
	var parts []string
	for _, p := range f.Parts {
		parts = append(parts, orDefault(subPoolOverdueBands[p.Label], p.Label)+": "+subPoolCount(p.Value))
	}
	return pgTxt(subPoolCount(*f.Value) + cond(len(parts) > 0, " ("+strings.Join(parts, ", ")+")", ""))
}

// ---- Charts

// subPoolUnverified is what keeps a chart's series from being tied to this
// cluster, empty when they all are.
func subPoolUnverified(charts []subPoolChart) string {
	for _, ch := range charts {
		if ch.State == "ok" && ch.Isolation.Mode == "unverified" {
			return ch.Isolation.Note
		}
	}
	return ""
}

// subPoolChartGroups joins the charts that cannot be drawn for the same
// reason, so it is said once.
func subPoolChartGroups(charts []subPoolChart) [][]subPoolChart {
	var out [][]subPoolChart
	at := map[string]int{}
	for _, ch := range charts {
		key := ch.State + "\x00" + ch.Reason
		if i, ok := at[key]; ok && ch.State != "ok" {
			out[i] = append(out[i], ch)
			continue
		}
		at[key] = len(out)
		out = append(out, []subPoolChart{ch})
	}
	return out
}

func subPoolChartReason(ch subPoolChart) string {
	switch ch.State {
	case "empty":
		return "No data: " + ch.Reason + "."
	case "noSeries":
		return "Not reported: " + ch.Reason + "."
	}
	return "Not shown: " + ch.Reason + "."
}

// subPoolLatest is a series' newest sample at or after since.
func subPoolLatest(points []promPoint, since int64) (float64, bool) {
	for _, p := range slices.Backward(points) {
		if p.Timestamp < since {
			break
		}
		if p.Value != nil {
			return *p.Value, true
		}
	}
	return 0, false
}

// subPoolLateStart is when samples begin, where that is well into the range:
// a mostly empty plot otherwise reads as broken.
func subPoolLateStart(series []promSeries, h *subPoolHealth) (int64, bool) {
	first := int64(0)
	for _, s := range series {
		for _, p := range s.DataPoints {
			if p.Value != nil {
				if first == 0 || p.Timestamp < first {
					first = p.Timestamp
				}
				break
			}
		}
	}
	gap := max(2*h.StepSeconds, (h.End-h.Start)/10)
	return first, first != 0 && first-h.Start > gap
}

const (
	subPoolNoWorkers = "The controller reports 0 worker Pods for this pool, and Prometheus has no Agent Substrate metrics for it."
	subPoolNoSeries  = "Prometheus has no Agent Substrate metrics for this pool. Radar reads them under the underscore names Substrate's exporter gives them by default (ate_workerpool_workers) or the dotted ones Google Managed Prometheus keeps (ate.workerpool.workers); native histograms are not read."
)
