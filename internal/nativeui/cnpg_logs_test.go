package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/podlogs"
)

func TestPgDetectLevel(t *testing.T) {
	for _, tc := range []struct {
		line string
		want pgLevel
	}{
		{`{"level":"warn","msg":"x"}`, pgLevelWarn},
		{`{"level":50}`, pgLevelError},
		{`{"msg":"count","error":null}`, pgLevelOther},
		{`W1218 10:00:00.123456 1 main.go:1] slow`, pgLevelWarn},
		{`ts=1 msg="the level=error text" level=info`, pgLevelInfo},
		{`2026-12-18 10:00:00 ERROR could not open`, pgLevelError},
		{`[notice] started`, pgLevelInfo},
		{`errors=0 done`, pgLevelOther},
		{`an exception was raised`, pgLevelError},
		{`java.lang.IllegalStateException: no`, pgLevelError},
		{`server started`, pgLevelOther},
	} {
		if got := pgDetectLevel(podlogs.Entry{Content: tc.line}); got != tc.want {
			t.Errorf("%q is %s, want %s", tc.line, pgLevels[got].label, pgLevels[tc.want].label)
		}
	}
	if got := pgDetectLevel(podlogs.Entry{Level: "FATAL", Content: `{"level":"info"}`}); got != pgLevelError {
		t.Error("PostgreSQL's severity does not outrank the instance manager's record")
	}
}

func TestPgInitNotice(t *testing.T) {
	pod := func(name string, init podlogs.ContainerInfo) podlogs.PodInfo {
		init.Init = true
		return podlogs.PodInfo{Name: name, ContainerStatuses: []podlogs.ContainerInfo{init, {Name: "postgres", State: "waiting", Reason: "PodInitializing"}}}
	}
	crash := podlogs.ContainerInfo{Name: "bootstrap", State: "waiting", Reason: "CrashLoopBackOff"}
	running := podlogs.ContainerInfo{Name: "bootstrap", State: "running"}
	label := func(s string) string { return s }
	for _, tc := range []struct {
		name       string
		pods       []podlogs.PodInfo
		container  string
		seen       map[string]bool
		want, show string
	}{
		{"one Pod", []podlogs.PodInfo{pod("pg-1", crash)}, "", nil, "postgres hasn't started: init container bootstrap is in CrashLoopBackOff.", "bootstrap"},
		{"its lines are shown", []podlogs.PodInfo{pod("pg-1", crash)}, "", map[string]bool{"pg-1/bootstrap": true}, "postgres hasn't started: init container bootstrap is in CrashLoopBackOff.", ""},
		{"a container is chosen", []podlogs.PodInfo{pod("pg-1", crash)}, "postgres", nil, "postgres hasn't started: init container bootstrap is in CrashLoopBackOff.", ""},
		{"one of two", []podlogs.PodInfo{pod("pg-1", running), {Name: "pg-2"}}, "", nil, "Pod pg-1: postgres hasn't started: init container bootstrap is still running.", "bootstrap"},
		{"two alike", []podlogs.PodInfo{pod("pg-1", running), pod("pg-2", running)}, "", nil, "2 of 2 Pods: postgres hasn't started: init container bootstrap is still running.", "bootstrap"},
		{"two that differ", []podlogs.PodInfo{pod("pg-1", running), pod("pg-2", crash)}, "", nil, "2 of 2 Pods have app containers waiting on init containers.", "bootstrap"},
		{"it wrote a line since", []podlogs.PodInfo{pod("pg-1", running)}, "", map[string]bool{"pg-1/postgres": true}, "", ""},
	} {
		if text, show := pgInitNotice(tc.pods, tc.container, tc.seen, label); text != tc.want || show != tc.show {
			t.Errorf("%s: %q %q, want %q %q", tc.name, text, show, tc.want, tc.show)
		}
	}
}

func TestPgLogsAskForEveryContainer(t *testing.T) {
	since := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		l    *cnpgLogsState
		want url.Values
	}{
		{"lines", &cnpgLogsState{span: 1}, url.Values{"container": {"all"}, "tailLines": {"100"}}},
		{"a time range", &cnpgLogsState{span: 5, container: "postgres"}, url.Values{"container": {"postgres"}, "sinceSeconds": {"300"}}},
		{"an interval has no line count", &cnpgLogsState{span: 1, interval: pgInterval{since, since.Add(time.Minute)}},
			url.Values{"container": {"all"}, "sinceTime": {"2026-12-18T01:00:00Z"}, "untilTime": {"2026-12-18T01:01:00Z"}}},
	} {
		if got := tc.l.params(); got.Encode() != tc.want.Encode() {
			t.Errorf("%s: %s", tc.name, got.Encode())
		}
	}
}

func pgTabsLogs() cnpgsvc.ClusterLogsResponse {
	pod := func(n string) podlogs.PodInfo {
		return podlogs.PodInfo{Name: n, Containers: []string{"bootstrap-controller", "postgres"}, Ready: true, Phase: "Running",
			ContainerStatuses: []podlogs.ContainerInfo{{Name: "bootstrap-controller", Init: true, State: "terminated", Reason: "Completed"}, {Name: "postgres", State: "running", Ready: true}}}
	}
	line := func(i int, pod, level, logger, message string) podlogs.Entry {
		content, _ := json.Marshal(map[string]any{"level": strings.ToLower(level), "logger": logger, "msg": message})
		return podlogs.Entry{Pod: pod, Container: "postgres", Timestamp: pgTabsTime(time.Duration(60-i) * time.Second), Content: string(content), Level: level, Logger: logger, Message: message}
	}
	return cnpgsvc.ClusterLogsResponse{UID: "pg-healthy-uid", CapturedAt: pgTabsTime(0), Pods: []podlogs.PodInfo{pod("pg-healthy-1"), pod("pg-healthy-2")},
		Logs: []podlogs.Entry{
			line(1, "pg-healthy-1", "INFO", "instance-manager", "Starting PostgreSQL"),
			line(2, "pg-healthy-1", "LOG", "postgres", "checkpoint starting: time"),
			line(3, "pg-healthy-2", "LOG", "postgres", "started streaming WAL from primary at 0/5000000 on timeline 1"),
			line(4, "pg-healthy-1", "ERROR", "postgres", `duplicate key value violates unique constraint "orders_pkey"`),
			line(5, "pg-healthy-2", "WARNING", "postgres", "archive command took longer than expected to finish, so the WAL directory keeps growing until it catches up with what the primary has written in the meantime"),
			{Pod: "pg-healthy-1", Container: "postgres", Timestamp: pgTabsTime(time.Second), Content: "a plain line"},
		}}
}

func pgLogText(h *harness) string { return h.app.detail.pg().logs.code.Buffer.String() }

func TestCNPGLogsTab(t *testing.T) {
	var asked []string
	h := pgTabsHarness(t, tabLogs, func(h *harness) {
		h.route(pgTabsPath+"logs", func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, r.URL.Query().Encode())
			_ = json.NewEncoder(w).Encode(pgTabsLogs())
		})
	})
	if !slices.Equal(asked, []string{"container=all&tailLines=100"}) {
		t.Errorf("read %q", asked)
	}
	h.wantTexts("logs", "2/2 pods", "ERR 1", "WARN 1", "INFO 3", "OTHER 1", "6 lines")
	if text := pgLogText(h); !strings.Contains(text, `ERR  [pg-healthy-1] postgres: duplicate key value`) || strings.Contains(text, `"msg"`) {
		t.Errorf("lines %q", text)
	}
	h.click("INFO 3")
	if text := pgLogText(h); strings.Contains(text, "checkpoint starting") || !strings.Contains(text, "duplicate key") {
		t.Errorf("with info hidden %q", text)
	}
	h.wantTexts("with info hidden", "3 of 6 lines", "INFO 3")
	h.click("2/2 pods")
	h.click("pg-healthy-2")
	h.settle()
	if text := pgLogText(h); strings.Contains(text, "archive command") {
		t.Errorf("with one Pod cleared %q", text)
	}
	h.wantTexts("with one Pod cleared", "1/2 pods", "WARN")
	if got := &h.app.detail.pg().logs; got.counts[pgLevelWarn] != 0 {
		t.Errorf("counts are of hidden Pods too: %v", got.counts)
	}
}

func TestCNPGLogsSearch(t *testing.T) {
	h := pgTabsHarness(t, tabLogs, func(h *harness) { h.route(pgTabsPath+"logs", pgTabsLogs()) })
	h.wantNoTexts("before a search", "Find")
	fields := h.tt.AccessAll()
	i := slices.IndexFunc(fields, func(x ui.AccessInfo) bool { return x.Placeholder == "Search logs..." })
	if i < 0 {
		t.Fatal("no search field")
	}
	h.tt.ClickAt(fields[i].Bounds.X+fields[i].Bounds.W/2, fields[i].Bounds.Y+fields[i].Bounds.H/2)
	h.tt.Type("checkpoint")
	h.settle()
	h.click("Only")
	if text := pgLogText(h); !strings.Contains(text, "checkpoint starting") || strings.Contains(text, "duplicate key") {
		t.Errorf("only the matches %q", text)
	}
	h.click("Hide")
	if text := pgLogText(h); strings.Contains(text, "checkpoint starting") || !strings.Contains(text, "duplicate key") {
		t.Errorf("without the matches %q", text)
	}
}

func TestCNPGLogsStreamKeepsLinesAndReportsTheBreak(t *testing.T) {
	h := pgTabsHarness(t, tabLogs, func(h *harness) {
		h.route(pgTabsPath+"logs", pgTabsLogs())
		h.route(pgTabsPath+"logs/stream", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(event string, v any) {
				data, _ := json.Marshal(v)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
			}
			all := pgTabsLogs()
			send("connected", map[string]any{"pods": all.Pods})
			send("log", all.Logs[3])
			send("log", all.Logs[4])
			send("notice", map[string]any{"notice": "The connection to the cluster changed"})
			send("end", map[string]any{"reason": "connection_closed"})
		})
	})
	h.click("Stream")
	h.until("the stream's end", func() bool {
		l := &h.app.detail.pg().logs
		return len(l.lines) == 2 && !l.streaming && !l.connecting
	})
	h.settle()
	l := &h.app.detail.pg().logs
	if l.notice != "The connection to the cluster changed" || len(l.pods) != 2 || l.err != nil {
		t.Errorf("after the connection closed: notice %q, %d Pods, error %v", l.notice, len(l.pods), l.err)
	}
	if text := pgLogText(h); !strings.Contains(text, "duplicate key") || strings.Contains(text, "Starting PostgreSQL") {
		t.Errorf("lines %q", text)
	}
}

func TestCNPGLogsWithoutASource(t *testing.T) {
	h := pgTabsHarness(t, tabLogs, func(h *harness) {
		h.route(pgTabsPath+"logs", cnpgsvc.ClusterLogsResponse{})
	})
	h.wantTexts("no Pods", "No instance log source yet.", "Open Overview →")
	h.click("Open Overview →")
	if h.app.detail.tab != tabOverview {
		t.Errorf("tab %q", h.app.detail.tab)
	}
}

func TestCNPGActivityTab(t *testing.T) {
	var asked []url.Values
	h := pgTabsHarness(t, tabPGActivity, func(h *harness) {
		h.route(pgTabsPath+"activity", func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, r.URL.Query())
			_ = json.NewEncoder(w).Encode(map[string]any{"truncated": true, "attributionSince": pgTabsTime(50 * time.Hour), "events": []any{
				map[string]any{"id": "e1", "seq": 2, "timestamp": pgTabsTime(10 * time.Minute), "kind": "Pod", "name": "pg-healthy-2", "namespace": "pg", "source": "k8s_event", "eventType": "Warning", "reason": "Unhealthy", "message": "Readiness probe failed"},
				map[string]any{"id": "e2", "seq": 1, "timestamp": pgTabsTime(2 * time.Hour), "kind": "Cluster", "apiVersion": "postgresql.cnpg.io/v1", "name": "pg-healthy", "namespace": "pg", "source": "informer", "eventType": "update"}}})
		})
	})
	text := h.allText()
	for _, want := range []string{"Readiness probe failed", "is 2d old. Deleted child objects", "Events for kinds you cannot list are omitted.", "Showing the most recent events only"} {
		if !strings.Contains(text, want) {
			t.Errorf("activity missing %q; texts %q", want, h.tt.Texts())
		}
	}
	h.click("7 d")
	h.settle()
	h.settle()
	span := func(q url.Values) time.Duration { return time.Since(parseTime(q.Get("since"))).Round(time.Hour) }
	if n := len(asked); n < 2 || span(asked[0]) != 24*time.Hour || span(asked[n-1]) != 168*time.Hour || asked[n-1].Get("limit") != "500" {
		t.Errorf("read %v", asked)
	}
	since := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	h.app.openCNPGActivity(h.app.detail, since, since.Add(time.Minute))
	h.settle()
	h.settle()
	if q := asked[len(asked)-1]; q.Get("since") != "2026-12-18T01:00:00Z" || q.Get("until") != "2026-12-18T01:01:00Z" {
		t.Errorf("an interval read %v", q)
	}
	h.click("Show all")
	h.settle()
	if h.app.detail.pg().activity.interval.set() {
		t.Error("Show all kept the interval")
	}
}
