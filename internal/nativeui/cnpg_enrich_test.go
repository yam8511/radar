package nativeui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/prometheus"
)

func at[T any](v T) *T { return &v }

func rowNamed(t *testing.T, f cnpgFleet, name string) cnpgFleetRow {
	t.Helper()
	for _, r := range f.Rows {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no row %s", name)
	return cnpgFleetRow{}
}

func TestCNPGDiskJoinsTheFleet(t *testing.T) {
	usage := func(ratio float64) *cnpgsvc.CNPGDiskUsage {
		return &cnpgsvc.CNPGDiskUsage{Instance: "pg-healthy-1", Role: "PG_WAL", UsedBytes: int64(ratio * 10 * (1 << 30)), CapacityBytes: 10 << 30, Ratio: ratio}
	}
	for _, c := range []struct {
		name    string
		disk    cnpgsvc.CNPGClusterDisk
		text    string
		problem string
	}{
		{"calm", cnpgsvc.CNPGClusterDisk{State: "ok", Max: usage(0.5)}, "50% used", ""},
		{"full", cnpgsvc.CNPGClusterDisk{State: "ok", Max: usage(0.92)}, "92% used", "The WAL volume of pg-healthy-1 is 92% full"},
		{"denied never reads fine", cnpgsvc.CNPGClusterDisk{State: "denied", Reason: "no"}, "No access", ""},
		{"stale measurement raises nothing", cnpgsvc.CNPGClusterDisk{State: "error", Max: usage(0.99)}, "Unavailable", ""},
	} {
		f := buildCNPGFleet(cnpgFixture(), time.Now())
		c.disk.Namespace, c.disk.Name = "pg", "pg-healthy"
		f.joinDisk([]cnpgsvc.CNPGClusterDisk{c.disk})
		r := rowNamed(t, f, "pg-healthy")
		if r.Disk == nil || r.Disk.Text != c.text {
			t.Errorf("%s: disk %+v", c.name, r.Disk)
		}
		got := slices.ContainsFunc(r.Problems, func(p cnpgProblem) bool { return c.problem != "" && p.Title == c.problem })
		if got != (c.problem != "") {
			t.Errorf("%s: problems %q", c.name, problemTitles(r.Problems))
		}
		if other := rowNamed(t, f, "pg-stale"); other.Disk.Text != "Not read" || !other.Disk.Unknown {
			t.Errorf("%s: an unanswered cluster reads %+v", c.name, other.Disk)
		}
	}
	f := buildCNPGFleet(cnpgFixture(), time.Now())
	f.joinDisk(cnpgDiskFailed(&f, errors.New("boom")))
	if d := rowNamed(t, f, "pg-healthy").Disk; !d.Unknown || !strings.Contains(d.Source, "boom") {
		t.Errorf("a failed read reads %+v", d)
	}
}

func TestCNPGFleetLag(t *testing.T) {
	prom := func(lag cnpgsvc.CNPGFleetLag) cnpgsvc.CNPGFleetMetricsResponse {
		return cnpgsvc.CNPGFleetMetricsResponse{Source: "prometheus", LagSource: "Prometheus", Clusters: []cnpgsvc.CNPGClusterFleetMetrics{{Namespace: "pg", Name: "pg-healthy", Lag: lag}}}
	}
	for _, c := range []struct {
		name    string
		m       cnpgsvc.CNPGFleetMetricsResponse
		text    string
		tone    Tone
		unknown bool
		problem string
	}{
		{"no Prometheus", cnpgsvc.CNPGFleetMetricsResponse{Source: "none"}, "lag unknown", ToneNeutral, true, ""},
		{"low lag", prom(cnpgsvc.CNPGFleetLag{State: "ok", Seconds: at(0.2), LagStandbys: at(1)}), "lag 200 ms", ToneHealthy, false, ""},
		{"a standby that does not report is not caught up", prom(cnpgsvc.CNPGFleetLag{State: "ok", Seconds: at(0.2), LagStandbys: at(0)}), "(0 of 1 standbys reporting)", ToneNeutral, true, ""},
		{"receiver unknown", prom(cnpgsvc.CNPGFleetLag{State: "ok", Seconds: at(0.0), LagStandbys: at(1), ReceiverUnknown: true}), "streaming unverified", ToneNeutral, true, ""},
		{"a spike is shown, not judged", prom(cnpgsvc.CNPGFleetLag{State: "ok", Seconds: at(90.0), LagStandbys: at(1), SustainedSeconds: at(2.0)}), "lag 90 s", ToneUnhealthy, false, ""},
		{"sustained", prom(cnpgsvc.CNPGFleetLag{State: "ok", Seconds: at(400.0), LagStandbys: at(1), SustainedSeconds: at(330.0), SustainedPod: "pg-healthy-2", SustainedWindow: "10m0s"}),
			"lag 6 min", ToneUnhealthy, false, "pg-healthy-2 ≥ 5 min behind in every sample for 10 min"},
		{"receiver down", prom(cnpgsvc.CNPGFleetLag{State: "ok", Seconds: at(0.0), Standbys: at(1), Receiving: at(0), ReceiverDown: []string{"pg-healthy-2"}, ReceiverDownSustained: []string{"pg-healthy-2"}, ReceiverDownWindow: "5m0s"}),
			"pg-healthy-2 not receiving WAL", ToneUnhealthy, false, "pg-healthy-2 is not receiving WAL from the primary"},
	} {
		f := buildCNPGFleet(cnpgFixture(), time.Now())
		f.joinMetrics(c.m)
		r := rowNamed(t, f, "pg-healthy")
		if !strings.Contains(r.Replication.Text, c.text) || r.Replication.Tone != c.tone || r.Replication.Unknown != c.unknown {
			t.Errorf("%s: %+v", c.name, r.Replication)
		}
		titles := problemTitles(r.Problems)
		if c.problem != "" && !slices.Contains(titles, c.problem) {
			t.Errorf("%s: missing problem in %q", c.name, titles)
		}
		if c.problem == "" && slices.ContainsFunc(titles, func(s string) bool { return strings.Contains(s, "behind") || strings.Contains(s, "receiving") }) {
			t.Errorf("%s: raised %q", c.name, titles)
		}
	}
}

func TestCNPGUnverifiedSeriesSaySo(t *testing.T) {
	f := buildCNPGFleet(cnpgFixture(), time.Now())
	f.joinDisk([]cnpgsvc.CNPGClusterDisk{{Namespace: "pg", Name: "pg-healthy", State: "ok", Max: &cnpgsvc.CNPGDiskUsage{Instance: "pg-healthy-1", Role: "PG_DATA", Ratio: 0.95},
		Isolation: &prometheus.SeriesIsolation{Mode: "unverified", Note: "matched by name"}}})
	for _, p := range rowNamed(t, f, "pg-healthy").Problems {
		if strings.HasPrefix(p.ID, "disk:") && p.Unverified && strings.Contains(p.Detail, "matched by name") {
			return
		}
	}
	t.Error("a match by name alone reads as this cluster's own")
}

func cnpgLive(reps []cnpgsvc.CNPGReplicationStatus, slots []cnpgsvc.CNPGSlotStatus) *cnpgsvc.CNPGClusterRuntimeResponse {
	ok := cnpgsvc.CNPGRuntimeSource{State: "ok", CapturedAt: "2026-12-18T00:00:00Z"}
	return &cnpgsvc.CNPGClusterRuntimeResponse{Instances: []cnpgsvc.CNPGInstanceRuntime{
		{Pod: "pg-healthy-1", Role: "primary", Status: cnpgsvc.CNPGInstanceStatus{CNPGRuntimeSource: ok, CNPGInstanceStatusFacts: &cnpgsvc.CNPGInstanceStatusFacts{Replication: reps, Slots: slots, Timeline: at(2)}}},
		{Pod: "pg-healthy-2", Role: "replica", Status: cnpgsvc.CNPGInstanceStatus{CNPGRuntimeSource: ok, CNPGInstanceStatusFacts: &cnpgsvc.CNPGInstanceStatusFacts{Timeline: at(1)}}},
	}}
}

func TestCNPGLiveReplicationReplacesTheFleets(t *testing.T) {
	fleet := func() cnpgFleetRow {
		f := buildCNPGFleet(cnpgFixture(), time.Now())
		f.joinMetrics(cnpgsvc.CNPGFleetMetricsResponse{Source: "prometheus", Clusters: []cnpgsvc.CNPGClusterFleetMetrics{{Namespace: "pg", Name: "pg-healthy",
			Lag:   cnpgsvc.CNPGFleetLag{State: "ok", Standbys: at(1), Receiving: at(0), ReceiverDown: []string{"pg-healthy-2"}, ReceiverDownSustained: []string{"pg-healthy-2"}},
			Slots: cnpgsvc.CNPGFleetSlots{State: "ok", Inactive: []cnpgsvc.CNPGFleetSlot{{Slot: "_cnpg_pg_healthy_2", Pod: "pg-healthy-1", Role: "primary", Bytes: at(float64(2 << 30))}}}}}})
		return rowNamed(t, f, "pg-healthy")
	}
	base := fleet()
	reasons := func(r cnpgFleetRow) (standby, slot int) {
		for _, p := range r.Problems {
			standby += cond(p.Reason == cnpgReasonStandby, 1, 0)
			slot += cond(p.Reason == cnpgReasonSlot, 1, 0)
		}
		return
	}
	if a, b := reasons(base); a != 1 || b != 1 {
		t.Fatalf("the fleet raised %d standby and %d slot problems", a, b)
	}
	up := base.withLive(cnpgLive([]cnpgsvc.CNPGReplicationStatus{{ApplicationName: "pg-healthy-2", State: "streaming", ReplayLag: at(0.01)}},
		[]cnpgsvc.CNPGSlotStatus{{Name: "_cnpg_pg_healthy_2", Type: "physical", Active: true}}))
	if a, b := reasons(up); a != 0 || b != 0 {
		t.Errorf("a streaming standby still has %q", problemTitles(up.Problems))
	}
	if up.Replication.Text != "1/1 streaming · max replay delay 10 ms" || up.Replication.Tone != ToneHealthy {
		t.Errorf("live replication reads %+v", up.Replication)
	}
	if a, b := reasons(base); a != 1 || b != 1 {
		t.Error("the live reading changed the fleet's row")
	}
	down := base.withLive(cnpgLive([]cnpgsvc.CNPGReplicationStatus{}, []cnpgsvc.CNPGSlotStatus{{Name: "_cnpg_pg_healthy_2", Type: "physical"}}))
	if a, b := reasons(down); a != 1 || b != 1 {
		t.Errorf("an unmeasured slot cleared the warning: %q", problemTitles(down.Problems))
	}
	if !strings.Contains(down.Replication.Text, "0 of 1 expected standbys streaming · pg-healthy-2 not connected") {
		t.Errorf("a missing standby reads %+v", down.Replication)
	}
	for _, p := range down.Problems {
		if p.Reason == cnpgReasonStandby && (p.Severity != cnpgCritical || !strings.Contains(p.Detail, "timeline 1 while the primary is on 2")) {
			t.Errorf("the standby problem reads %+v", p)
		}
	}
}

func TestCNPGLagText(t *testing.T) {
	for s, want := range map[float64]string{0: "0 s", 0.25: "250 ms", 5.19: "5.1 s", 99.9: "99 s", 150: "2 min", 3600: "1 h", 3900: "1 h 5 min"} {
		if got := cnpgLag(s); got != want {
			t.Errorf("%v reads %q, want %q", s, got, want)
		}
	}
}
