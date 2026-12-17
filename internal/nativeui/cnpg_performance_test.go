package nativeui

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/auth"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

func pgTestBackend(pid int, blockedBy ...int) cnpgsvc.CNPGBackend {
	return cnpgsvc.CNPGBackend{PID: pid, BlockedBy: blockedBy}
}

func pgTestValues(points []promPoint) []float64 {
	var out []float64
	for _, p := range points {
		if p.Value == nil {
			out = append(out, -1)
		} else {
			out = append(out, *p.Value)
		}
	}
	return out
}

func TestPgBlockingTree(t *testing.T) {
	chain := pgBlockingTree([]cnpgsvc.CNPGBackend{pgTestBackend(1), pgTestBackend(2, 1), pgTestBackend(3, 2)})
	if len(chain) != 1 || chain[0].session.PID != 1 || chain[0].children[0].children[0].session.PID != 3 || chain[0].victims() != 2 {
		t.Errorf("chain %+v", chain)
	}
	two := pgBlockingTree([]cnpgsvc.CNPGBackend{pgTestBackend(1), pgTestBackend(2), pgTestBackend(3, 1, 2)})
	if len(two) != 2 || !slices.Equal(two[0].children[0].alsoWaits, []int{2}) || !slices.Equal(two[1].children[0].alsoWaits, []int{1}) {
		t.Errorf("a victim of two blockers %+v", two)
	}
	if lone := pgBlockingTree([]cnpgsvc.CNPGBackend{pgTestBackend(5, 99)}); len(lone) != 1 || lone[0].cycle {
		t.Errorf("a victim whose blocker is not listed %+v", lone)
	}
	cycle := pgBlockingTree([]cnpgsvc.CNPGBackend{pgTestBackend(1, 2), pgTestBackend(2, 1)})
	if len(cycle) == 0 || slices.ContainsFunc(cycle, func(n *pgWaiter) bool { return !n.cycle }) {
		t.Errorf("a deadlock %+v", cycle)
	}
}

func TestPgConnectionFigureSaysWhatItCannotAccountFor(t *testing.T) {
	m := &cnpgsvc.CNPGInstanceMetricFacts{SessionsTotal: pgScreenPtr[float64](90), MaxConnections: pgScreenPtr[float64](100)}
	exec := &cnpgsvc.CNPGSessionsResponse{CNPGSessionFacts: &cnpgsvc.CNPGSessionFacts{MaxConnections: 100, SuperuserReservedConnections: 3, ClientBackends: 6}}
	if f := pgConnectionFigure(exec, m); f.value != "6 in use" || f.limit != "of 97 usable (max_connections 100, 3 reserved)" {
		t.Errorf("exec %+v", f)
	}
	if f := pgConnectionFigure(nil, m); f.value != "90 in use" || f.limit != "of max_connections 100 (superuser reserve not read)" || f.tone != ToneDegraded {
		t.Errorf("exporter %+v", f)
	}
	if f := pgConnectionFigure(nil, &cnpgsvc.CNPGInstanceMetricFacts{}); f != nil {
		t.Errorf("nothing read %+v", f)
	}
}

func TestPgRatesSpanOneSourceAndOneGeneration(t *testing.T) {
	at := func(t int64, gen float64, source, key string, v float64) pgSample {
		return pgSample{at: t, metricsAt: gen, source: source, counters: map[string]*float64{key: &v}}
	}
	const one, two = "pg-1/a", "pg-2/b"
	for _, tc := range []struct {
		name string
		got  []float64
		want []float64
	}{
		{"a cached reading counts once", pgTestValues(pgRate([]pgSample{at(1, 1, one, "k", 100), at(26, 1, one, "k", 100), at(51, 51, one, "k", 150)}, "k", 60)), []float64{60}},
		{"a change of primary is a gap", pgTestValues(pgRate([]pgSample{at(1, 1, one, "k", 10), at(31, 31, two, "k", 1000), at(61, 61, two, "k", 1002)}, "k", 60)), []float64{-1, 4}},
		{"a reset is a gap", pgTestValues(pgRate([]pgSample{at(1, 1, one, "k", 5), at(31, 31, one, "k", 2)}, "k", 60)), []float64{-1}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, tc.got, tc.want)
		}
	}
	hit := func(t int64, hit, read float64) pgSample {
		return pgSample{at: t, metricsAt: float64(t), source: one, counters: map[string]*float64{"blksHit": &hit, "blksRead": &read}}
	}
	if got := pgTestValues(pgCacheHit([]pgSample{hit(1, 100, 10), hit(31, 190, 20), hit(61, 190, 20)})); !slices.Equal(got, []float64{90, -1}) {
		t.Errorf("cache hit without reads is not 100%%: %v", got)
	}
}

func TestPgHistoryGapsAndLatest(t *testing.T) {
	line := func(pts ...promPoint) chartLine { return chartLine{points: pts} }
	pt := func(at int64, v float64) promPoint { return promPoint{Timestamp: at, Value: &v} }
	gaps := pgHistoryGaps([]chartLine{line(pt(120, 1), pt(150, 2)), line(pt(240, 1))}, 60, 240, 30)
	if len(gaps) != 2 || gaps[0].start != 60 || gaps[0].end != 105 || !strings.Contains(gaps[0].label, "before this series existed") ||
		gaps[1].start != 165 || gaps[1].end != 225 || !strings.Contains(gaps[1].label, "not scraped") {
		t.Errorf("gaps %+v", gaps)
	}
	if g := pgHistoryGaps([]chartLine{line(pt(0, 1), pt(30, 0), pt(60, 3))}, 0, 60, 30); g != nil {
		t.Errorf("a zero is a sample: %+v", g)
	}
	if g := pgSampleGaps([]chartLine{line(pt(0, 1), promPoint{Timestamp: 5}, promPoint{Timestamp: 10}, pt(15, 4))}); len(g) != 1 || g[0].start != 0 || g[0].end != 15 {
		t.Errorf("sample gaps %+v", g)
	}

	h := &pgHistory{CNPGClusterHistoryResponse: cnpgsvc.CNPGClusterHistoryResponse{Source: "prometheus", State: "ok", End: time.Unix(600, 0).UTC().Format(time.RFC3339), StepSeconds: 60}}
	ch := pgHistoryChart{Series: []promSeries{{Labels: map[string]string{"series": "commits"}, DataPoints: []promPoint{pt(1, 4), pt(2, 7.5), {Timestamp: 3}}}}}
	ch.ID, ch.State, ch.SeriesBy = "tps", "ok", "series"
	h.Charts = []pgHistoryChart{ch}
	if l := pgHistoryLatest(h, "tps", "commits"); l == nil || l.value != 7.5 || !l.stale {
		t.Errorf("a series that stopped reads as current: %+v", l)
	}
	if pgHistoryLatest(h, "tps", "rollbacks") != nil || pgHistoryLatest(nil, "tps", "commits") != nil {
		t.Error("a missing series has a value")
	}
	if got := pgUncharted([]string{"pg-1", "pg-2"}, []string{"pg-2"}); !slices.Equal(got, []string{"pg-1"}) {
		t.Errorf("uncharted %v", got)
	}
}

func pgTabsSessions() cnpgsvc.CNPGSessionsResponse {
	age := pgScreenPtr[float64]
	return cnpgsvc.CNPGSessionsResponse{Pod: "pg-healthy-1", PodUID: "uid-1", Role: "primary", SampledAt: pgTabsTime(time.Second), Permission: cnpgsvc.CNPGExecPermission{Exec: "allowed"},
		CNPGRuntimeSource: cnpgsvc.CNPGRuntimeSource{State: "ok"},
		CNPGSessionFacts: &cnpgsvc.CNPGSessionFacts{MaxConnections: 100, SuperuserReservedConnections: 3, ClientBackends: 12, InvolvedTotal: 2, Sessions: []cnpgsvc.CNPGBackend{
			{PID: 101, BackendStart: "2026-12-18 01:02:03.456789+00", State: "idle in transaction", User: "shop", Database: "shop", Application: "api", ClientAddr: "10.0.0.9", XactAgeSeconds: age(340), QueryAgeSeconds: age(320), BackendAgeSeconds: age(4000), Query: "UPDATE orders SET state = 'paid' WHERE id = 42"},
			{PID: 102, BlockedBy: []int{101}, BackendStart: "2026-12-18 02:00:00.000001+00", State: "active", WaitEventType: "Lock", WaitEvent: "transactionid", User: "shop", Database: "shop", XactAgeSeconds: age(40), QueryAgeSeconds: age(40), BackendAgeSeconds: age(90), Query: "UPDATE orders SET state = 'sent' WHERE id = 42"},
		}},
		Instances: []cnpgsvc.CNPGSessionInstance{{Pod: "pg-healthy-1", Role: "primary", CPURequest: "500m", MemoryRequest: "1Gi", MemoryLimit: "2Gi"}, {Pod: "pg-healthy-2", Role: "replica", CPURequest: "500m", MemoryRequest: "1Gi", MemoryLimit: "2Gi"}}}
}

func pgTabsHistory() map[string]any {
	end := time.Now().Unix() / 60 * 60
	var points, lag []any
	for i := int64(60); i >= 0; i-- {
		v := any(40 + float64(i%7)*3)
		if i > 20 && i < 30 {
			v = nil
		}
		points = append(points, map[string]any{"timestamp": end - i*60, "value": v})
		lag = append(lag, map[string]any{"timestamp": end - i*60, "value": float64(i%5) / 10})
	}
	chart := func(id, title, unit, by, label string, pts []any) map[string]any {
		return map[string]any{"id": id, "title": title, "unit": unit, "seriesBy": by, "state": "ok", "source": "rate of pg_stat_database", "steps": 61, "covered": 52,
			"series": []any{map[string]any{"labels": map[string]any{by: label}, "dataPoints": pts}}}
	}
	return map[string]any{"source": "prometheus", "state": "ok", "range": "1h", "start": time.Unix(end-3600, 0).UTC().Format(time.RFC3339), "end": time.Unix(end, 0).UTC().Format(time.RFC3339), "stepSeconds": 60, "sampledAt": pgTabsTime(0),
		"charts": []any{chart("tps", "Transactions per second", "tps", "series", "commits", points), chart("replicationLag", "Replication lag", "seconds", "pod", "pg-healthy-2", lag)}}
}

func pgPerformanceHarness(t *testing.T, change func(h *harness)) *harness {
	return pgTabsHarness(t, tabPGPerformance, func(h *harness) {
		h.route(pgTabsPath+"sessions", pgTabsSessions())
		h.route(pgTabsPath+"history", pgTabsHistory())
		for _, pod := range []string{"pg-healthy-1", "pg-healthy-2"} {
			h.route("/api/metrics/pods/pg/"+pod, map[string]any{"containers": []any{map[string]any{"name": "postgres", "usage": map[string]any{"cpu": "230m", "memory": "900Mi"}}}})
		}
		if change != nil {
			change(h)
		}
	})
}

func TestCNPGSessionsBindTheReviewedBackend(t *testing.T) {
	h := pgPerformanceHarness(t, nil)
	h.wantTexts("sessions", "pid 101", "blocks 1", "waiting on transactionid", "12 in use")
	if err := h.tt.Click("Terminate… pid 101"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	dl := h.app.cnpgOps.dl
	if dl == nil || dl.verb != "terminateBackend" {
		t.Fatalf("terminate opened %+v", dl)
	}
	for k, want := range map[string]string{"pod": "pg-healthy-1", "podUID": "uid-1", "pid": "101", "backendStart": "2026-12-18 01:02:03.456789+00"} {
		if dl.params[k] != want {
			t.Errorf("%s is %q, want %q", k, dl.params[k], want)
		}
	}
}

func TestCNPGSessionsDeniedNamesTheGrant(t *testing.T) {
	h := pgPerformanceHarness(t, func(h *harness) {
		s := pgTabsSessions()
		s.CNPGSessionFacts, s.Permission = nil, cnpgsvc.CNPGExecPermission{Exec: "denied", Grant: &auth.Grant{Verb: "create", Resource: "pods/exec", Namespace: "pg"}}
		s.State = "denied"
		h.route(pgTabsPath+"sessions", s)
	})
	if text := h.allText(); !strings.Contains(text, "pods/exec") || strings.Contains(text, "No session is blocking") {
		t.Errorf("a refused read is not an absence of blocking: %q", h.tt.Texts())
	}
}

func TestCNPGDatabaseHealth(t *testing.T) {
	h := pgPerformanceHarness(t, nil)
	h.click("Database health")
	h.settle()
	h.wantTexts("database health", "shop", "pgvector", "0.7.0", "0.8.0")
}

func TestCNPGHistoryIntervalOpensLogsAndActivity(t *testing.T) {
	h := pgPerformanceHarness(t, nil)
	h.route(pgTabsPath+"logs", cnpgsvc.ClusterLogsResponse{})
	h.click("History")
	h.settle()
	h.settle()
	h.wantTexts("history", "Transactions per second", "Replication lag", "From Prometheus · one point every 60 s")
	r, ok := h.tt.Find("Replication lag chart")
	if !ok {
		t.Fatalf("no chart; texts %q", h.tt.Texts())
	}
	y := r.Y + r.H/2
	h.tt.Move(r.X+120, y)
	h.tt.Press(r.X+120, y)
	h.tt.Move(r.X+220, y)
	h.tt.Release(r.X+220, y)
	h.settle()
	got := h.app.detail.pg().performance.interval
	if got == nil || got.end-got.start < 600 {
		t.Fatalf("a drag selected %+v", got)
	}
	h.tt.Key(0, ui.KeyRight)
	h.tt.Key(0, ui.KeyRight)
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if again := h.app.detail.pg().performance.interval; again == nil || again.end-again.start < 59 || again.end-again.start > 62 {
		t.Errorf("the keys selected %+v, want one step", again)
	}
	h.app.detail.pg().performance.interval = got
	h.settle()
	h.click("Logs in this interval")
	h.settle()
	l := &h.app.detail.pg().logs
	if h.app.detail.tab != tabLogs || l.interval.since.Unix() != int64(got.start) || l.interval.until.Unix() != int64(got.end) {
		t.Errorf("tab %q, interval %+v, want %+v", h.app.detail.tab, l.interval, got)
	}
	h.app.setTab(tabPGStorage)
	h.settle()
	if l.interval.set() {
		t.Error("leaving the tab kept the interval")
	}
}

func TestCNPGHistoryWithoutPrometheusSamples(t *testing.T) {
	h := pgPerformanceHarness(t, func(h *harness) {
		h.route(pgTabsPath+"history", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"source":"none","reason":"Radar is not connected to one","charts":[]}`))
		})
	})
	h.click("History")
	h.settle()
	h.settle()
	if text := h.allText(); !strings.Contains(text, "History needs Prometheus.") || !strings.Contains(text, "Collecting samples…") {
		t.Errorf("texts %q", h.tt.Texts())
	}
}
