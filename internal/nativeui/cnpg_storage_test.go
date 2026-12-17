package nativeui

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

const pgTabsPath = "/api/cnpg/clusters/pg/pg-healthy/"

func pgTabsTime(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }

func pgTabsCluster() map[string]any {
	o := cnpgFixture().Objects["clusters"][0]
	o["spec"] = map[string]any{
		"instances": float64(2), "imageName": "ghcr.io/cloudnative-pg/postgresql:17.5",
		"storage":               map[string]any{"size": "10Gi", "storageClass": "fast"},
		"walStorage":            map[string]any{"size": "2Gi"},
		"bootstrap":             map[string]any{"initdb": map[string]any{"database": "shop", "owner": "shop"}},
		"enableSuperuserAccess": false,
		"resources":             map[string]any{"requests": map[string]any{"cpu": "500m", "memory": "1Gi"}, "limits": map[string]any{"memory": "2Gi"}},
		"affinity":              map[string]any{"enablePodAntiAffinity": true, "topologyKey": "kubernetes.io/hostname", "podAntiAffinityType": "preferred"},
		"monitoring":            map[string]any{"enablePodMonitor": true},
		"postgresql":            map[string]any{"parameters": map[string]any{"shared_buffers": "256MB", "work_mem": "8MB", "jit": "off"}},
		"managed":               map[string]any{"roles": []any{map[string]any{"name": "app", "ensure": "present", "login": true}}},
	}
	return o
}

func pgTabsRuntime() cnpgsvc.CNPGClusterRuntimeResponse {
	ok := cnpgsvc.CNPGRuntimeSource{State: "ok", CapturedAt: pgTabsTime(time.Second)}
	pt := pgScreenPtr[float64]
	facts := func(primary bool) *cnpgsvc.CNPGInstanceMetricFacts {
		return &cnpgsvc.CNPGInstanceMetricFacts{MaxConnections: pt(100), SessionsTotal: pt(12), WaitingBackends: pt(1), OldestXactSeconds: pt(95),
			Sessions:        []cnpgsvc.CNPGSessionGroup{{State: "active", Database: "shop", User: "shop", Application: "api", Count: 4}, {State: "idle", Database: "shop", User: "shop", Application: "api", Count: 8}},
			SessionsByState: map[string]float64{"active": 4, "idle": 8},
			XidAge:          []cnpgsvc.CNPGDatabaseValue{{Database: "shop", Age: 12_000_000}}, MxidAge: []cnpgsvc.CNPGDatabaseValue{{Database: "shop", Age: 1}},
			DatabaseSizes:    []cnpgsvc.CNPGDatabaseBytes{{Database: "shop", Bytes: 3 << 30}, {Database: "postgres", Bytes: 8 << 20}},
			ExtensionUpdates: []cnpgsvc.CNPGExtensionUpdate{{Database: "shop", Extension: "pgvector", InstalledVersion: "0.7.0", DefaultVersion: "0.8.0"}},
			Databases:        []cnpgsvc.CNPGDatabaseStats{{Database: "shop", XactCommit: pt(900), XactRollback: pt(100), TempFiles: pt(3), TempBytes: pt(1 << 20), Deadlocks: pt(0)}},
			Checkpoints:      &cnpgsvc.CNPGCheckpointCounters{Source: "pg_stat_checkpointer", Timed: pt(10), Requested: pt(2), RestartpointsTimed: pt(0), RestartpointsRequested: pt(0), RestartpointsDone: pt(0), BuffersWritten: pt(4000)},
			XactCommitTotal:  pt(900), XactRollbackTotal: pt(100), BlksHit: pt(99), BlksRead: pt(1), DeadlocksTotal: pt(0), TempBytesTotal: pt(1 << 20), WalBytes: pt(512 << 20), WalSegments: pt(32),
			LastUpdateTimestamp: pt(float64(time.Now().Unix()))}
	}
	return cnpgsvc.CNPGClusterRuntimeResponse{SampledAt: pgTabsTime(0), Permission: cnpgsvc.CNPGRuntimePermission{Proxy: "allowed"}, Instances: []cnpgsvc.CNPGInstanceRuntime{
		{Pod: "pg-healthy-1", PodUID: "uid-1", Role: "primary", Status: cnpgsvc.CNPGInstanceStatus{CNPGRuntimeSource: ok, CNPGInstanceStatusFacts: &cnpgsvc.CNPGInstanceStatusFacts{IsPrimary: true,
			Replication: []cnpgsvc.CNPGReplicationStatus{{ApplicationName: "pg-healthy-2", State: "streaming", ReplayLag: pt(0.4)}}}},
			Metrics: cnpgsvc.CNPGInstanceMetrics{CNPGRuntimeSource: ok, CNPGInstanceMetricFacts: facts(true)}},
		{Pod: "pg-healthy-2", PodUID: "uid-2", Role: "replica", Status: cnpgsvc.CNPGInstanceStatus{CNPGRuntimeSource: ok, CNPGInstanceStatusFacts: &cnpgsvc.CNPGInstanceStatusFacts{}},
			Metrics: cnpgsvc.CNPGInstanceMetrics{CNPGRuntimeSource: ok, CNPGInstanceMetricFacts: facts(false)}},
	}}
}

func pgTabsStorage() cnpgsvc.CNPGClusterStorageResponse {
	read := cnpgsvc.CNPGStorageCoverage{ReadSource: integration.ReadSource{State: "ok"}}
	no, yes := false, true
	vol := func(claim, role, size string, capacity int64, grows *bool, ratio float64) cnpgsvc.CNPGStorageVolume {
		used := int64(ratio * float64(capacity))
		return cnpgsvc.CNPGStorageVolume{Claim: claim, Role: role, Phase: "Bound", Requested: size, Capacity: size, CapacityBytes: &capacity, ClusterState: "healthy",
			StorageClass: cnpgsvc.CNPGStorageClassFact{Name: cond(role == "PG_DATA", "fast", "standard"), AllowVolumeExpansion: grows},
			Usage:        cnpgsvc.CNPGStorageVolumeUsage{State: "ok", UsedBytes: &used, CapacityBytes: &capacity, Ratio: &ratio}}
	}
	wal := func(claim string) *cnpgsvc.CNPGStorageWAL {
		return &cnpgsvc.CNPGStorageWAL{Status: cnpgsvc.CNPGRuntimeSource{State: "ok"}, Metrics: cnpgsvc.CNPGRuntimeSource{State: "ok"}, Volume: claim, SizeBytes: pgScreenPtr[float64](512 << 20), Segments: pgScreenPtr[float64](32),
			ReadyToArchive: pgScreenPtr(0), LastArchivedAt: pgTabsTime(time.Minute),
			SlotInventory: []cnpgsvc.CNPGSlotStatus{{Name: "_cnpg_pg_healthy_2", Type: "physical", Active: true, RetainedBytes: pgScreenPtr[float64](16 << 20)}}}
	}
	return cnpgsvc.CNPGClusterStorageResponse{SampledAt: pgTabsTime(time.Second), Volumes: read, Usage: read, UsageFrom: "Prometheus", WAL: read,
		Expansion: cnpgsvc.CNPGStorageExpansion{Targets: []cnpgsvc.CNPGStorageTarget{
			{Role: "PG_DATA", Field: "spec.storage.size", Declared: "10Gi", StorageClass: "fast"},
			{Role: "PG_WAL", Field: "spec.walStorage.size", Declared: "2Gi"}}},
		Instances: []cnpgsvc.CNPGStorageInstance{
			{Name: "pg-healthy-1", Role: "primary", Volumes: []cnpgsvc.CNPGStorageVolume{vol("pg-healthy-1", "PG_DATA", "10Gi", 10<<30, &yes, 0.42), vol("pg-healthy-1-wal", "PG_WAL", "2Gi", 2<<30, &no, 0.86)}, WAL: wal("pg-healthy-1-wal")},
			{Name: "pg-healthy-2", Role: "replica", Volumes: []cnpgsvc.CNPGStorageVolume{vol("pg-healthy-2", "PG_DATA", "10Gi", 10<<30, &yes, 0.41), vol("pg-healthy-2-wal", "PG_WAL", "2Gi", 2<<30, &no, 0.3)}, WAL: wal("pg-healthy-2-wal")}},
		Findings: []cnpgsvc.CNPGStorageFinding{},
	}
}

// pgTabsHarness opens a Cluster's page on one tab, with every read answered.
func pgTabsHarness(t *testing.T, tab string, change func(h *harness)) *harness {
	t.Helper()
	h := cnpgHarness(t)
	h.route("/api/resources/clusters/pg/pg-healthy", map[string]any{"resource": pgTabsCluster()})
	h.route(pgTabsPath+"runtime", pgTabsRuntime())
	h.route(pgTabsPath+"ha", cnpgsvc.CNPGClusterHAResponse{DeclaredInstances: pgScreenPtr[int64](2), ExpectedInstances: []string{"pg-healthy-1", "pg-healthy-2"},
		Pods: integration.ReadSource{State: "ok"}, RWEndpoints: cnpgsvc.CNPGHAEndpoints{ReadSource: integration.ReadSource{State: "ok"}, Service: "pg-healthy-rw", Pods: []string{"pg-healthy-1"}},
		Instances:    []cnpgsvc.CNPGHAInstance{{Pod: "pg-healthy-1", Role: "primary", Ready: true}, {Pod: "pg-healthy-2", Role: "replica", Ready: true}},
		Certificates: []cnpgsvc.CNPGHACertificate{{Secret: "pg-healthy-server", Purposes: []string{"server"}, Raw: "x", ExpiresAt: pgTabsTime(-60 * 24 * time.Hour), Renewal: "operator"}}})
	h.route(pgTabsPath+"storage", pgTabsStorage())
	if change != nil {
		change(h)
	}
	h.app.openDetail(KindItem{Resource: "clusters", Kind: "Cluster", Group: cnpgGroup, Version: "v1", Label: "Clusters", CRD: true}, "pg", "pg-healthy")
	h.settle()
	h.app.openFull(tab)
	h.settle()
	h.settle()
	return h
}

func TestPgStoreRetentionIsNeverASumNorAnAbsence(t *testing.T) {
	slot := func(name string, active bool, bytes *float64) cnpgsvc.CNPGSlotStatus {
		return cnpgsvc.CNPGSlotStatus{Name: name, Active: active, RetainedBytes: bytes}
	}
	b := pgScreenPtr[float64]
	none := []cnpgsvc.CNPGSlotStatus{}
	for _, tc := range []struct {
		name string
		wal  cnpgsvc.CNPGStorageWAL
		want string
	}{
		{"read and empty", cnpgsvc.CNPGStorageWAL{SlotInventory: none}, "No slots"},
		{"partly read and empty", cnpgsvc.CNPGStorageWAL{SlotInventory: none, SlotInventoryTruncated: true}, "Slot inventory partly read"},
		{"not read", cnpgsvc.CNPGStorageWAL{}, "Slot inventory not read"},
		{"not read but measured", cnpgsvc.CNPGStorageWAL{Slots: []cnpgsvc.CNPGSlotBytes{{Slot: "a", Bytes: 2048}}}, "≥2.0 KiB retained WAL reported; slot inventory not read"},
		{"the largest of two", cnpgsvc.CNPGStorageWAL{SlotInventory: []cnpgsvc.CNPGSlotStatus{slot("a", true, b(10<<20)), slot("b", true, b(2<<20))}}, "10 MiB (largest slot)"},
		{"unmeasured", cnpgsvc.CNPGStorageWAL{SlotInventory: []cnpgsvc.CNPGSlotStatus{slot("a", false, nil)}}, "1 inactive slot"},
		{"unmeasured and partly read", cnpgsvc.CNPGStorageWAL{SlotInventoryTruncated: true, SlotInventory: []cnpgsvc.CNPGSlotStatus{slot("a", false, nil)}}, "≥1 inactive slot"},
	} {
		if got := pgSlotRetention(&tc.wal); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPgStoreLowerBoundIsNeverHealthy(t *testing.T) {
	gib := int64(1 << 30)
	vol := func(claim string, ratio *float64) cnpgsvc.CNPGStorageVolume {
		return cnpgsvc.CNPGStorageVolume{Claim: claim, CapacityBytes: &gib, Usage: cnpgsvc.CNPGStorageVolumeUsage{State: cond(ratio == nil, "noSeries", "ok"), Ratio: ratio}}
	}
	wal := func(of float64) *cnpgsvc.CNPGStorageWAL {
		size := of * float64(gib)
		return &cnpgsvc.CNPGStorageWAL{Metrics: cnpgsvc.CNPGRuntimeSource{State: "ok"}, Volume: "pg-1-wal", SizeBytes: &size}
	}
	calm := pgScreenPtr(0.2)
	for _, tc := range []struct {
		name string
		got  fact
		want fact
	}{
		{"a full WAL bound outranks a calm measurement", pgInstanceDisk([]cnpgsvc.CNPGStorageVolume{vol("pg-1", calm), vol("pg-1-wal", nil)}, wal(0.95)), fact{Tone: ToneUnhealthy}},
		{"one unmeasured volume", pgInstanceDisk([]cnpgsvc.CNPGStorageVolume{vol("pg-1", calm), vol("pg-1-wal", nil)}, wal(0.1)), fact{Unknown: true}},
		{"all measured", pgInstanceDisk([]cnpgsvc.CNPGStorageVolume{vol("pg-1", calm)}, nil), fact{Tone: ToneHealthy}},
		{"nothing to measure", pgInstanceDisk(nil, nil), fact{Unknown: true}},
	} {
		if tc.got.Unknown != tc.want.Unknown || !tc.want.Unknown && tc.got.Tone != tc.want.Tone {
			t.Errorf("%s: %+v", tc.name, tc.got)
		}
	}
	if _, _, ok := pgWALFloor(vol("pg-1", nil), wal(0.5)); ok {
		t.Error("WAL on another claim bounds this one")
	}
}

func TestPgStoreExpansionPrescribesRestoreOnlyWithASource(t *testing.T) {
	no, yes := false, true
	with := func(grows ...*bool) (out []cnpgsvc.CNPGStorageVolume) {
		for _, g := range grows {
			out = append(out, cnpgsvc.CNPGStorageVolume{StorageClass: cnpgsvc.CNPGStorageClassFact{Name: "s", AllowVolumeExpansion: g}})
		}
		return out
	}
	for _, tc := range []struct {
		name, restore, has string
		vols               []cnpgsvc.CNPGStorageVolume
		notStarted         bool
	}{
		{"restorable", "available", "Restore into a new Cluster", with(&no), false},
		{"no backups", "none", "Set up backups before moving", with(&no), false},
		{"unread", "unknown", "A restore source has not been verified.", with(&no), false},
		{"not started", "none", "The first instance has not started.", with(&no), true},
		{"some", "available", "Some StorageClasses do not allow expansion", with(&no, &yes), false},
		{"unknown for one", "available", "unknown for some claims", with(&yes, nil), false},
		{"no claims", "available", "No claims read", nil, false},
		{"expandable", "none", "The StorageClass allows expansion", with(&yes), false},
	} {
		if got := pgExpansionOf(tc.vols, tc.restore, tc.notStarted).text; !strings.Contains(got, tc.has) {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

func TestCNPGStorageTab(t *testing.T) {
	h := pgTabsHarness(t, tabPGStorage, nil)
	h.wantTexts("storage", "pg-healthy-1", "pg-healthy-2-wal", "Declared volume sizes", "spec.walStorage.size", "Logical database sizes (primary)", "shop")
	if !strings.Contains(h.allText(), "a larger size will not resize the existing claims") {
		t.Errorf("the WAL class refuses expansion and the page does not say so; texts %q", h.tt.Texts())
	}
	h.tt.Scroll(700, 600, 0, 2000)
	h.settle()
	h.click("Edit declared size — existing volumes unchanged")
	h.settle()
	if op := h.app.cnpgOps.dl; op == nil || op.verb != "resize" || op.params["role"] != "wal" || op.t.Name != "pg-healthy" {
		t.Fatalf("editing the WAL size opened %+v", op)
	}
}

func TestCNPGStorageNamesWhatItCouldNotRead(t *testing.T) {
	h := pgTabsHarness(t, tabPGStorage, func(h *harness) {
		s := pgTabsStorage()
		s.Usage = cnpgsvc.CNPGStorageCoverage{ReadSource: integration.ReadSource{State: "noPrometheus", Reason: "Radar found no Prometheus. Candidate http://prom:9090 refused"}}
		for i := range s.Instances {
			for j := range s.Instances[i].Volumes {
				s.Instances[i].Volumes[j].Usage = cnpgsvc.CNPGStorageVolumeUsage{State: "noPrometheus"}
			}
		}
		h.route(pgTabsPath+"storage", s)
	})
	if text := h.allText(); !strings.Contains(text, "Radar found no Prometheus.") || strings.Contains(text, "0 %") || strings.Contains(text, "0% used") {
		t.Errorf("unmeasured volumes: %q", h.tt.Texts())
	}
}

func TestCNPGStorageDeniedIsNotEmpty(t *testing.T) {
	h := pgTabsHarness(t, tabPGStorage, func(h *harness) {
		h.route(pgTabsPath+"storage", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"cannot list persistentvolumeclaims"}`))
		})
	})
	if !strings.Contains(h.allText(), "cannot list persistentvolumeclaims") {
		t.Errorf("the refusal is not shown: %q", h.tt.Texts())
	}
	if slices.Contains(h.tt.Texts(), "Declared volume sizes") {
		t.Error("sizes are offered from a read that failed")
	}
}
