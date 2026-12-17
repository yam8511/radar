package nativeui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

const pgRecDone = `"phase":"completed","backupId":"20260929T220000","stoppedAt":"2026-09-29T22:00:09Z","majorVersion":17`

func pgRecTestStore(t *testing.T) map[string]any {
	return pgRecObj(t, `{"metadata":{"name":"store","namespace":"db"},"status":{"serverRecoveryWindow":{"pg-a-v2":{"firstRecoverabilityPoint":"2026-09-20T00:00:00Z","lastSuccessfulBackupTime":"2026-09-29T22:00:09Z"}}}}`)
}

func TestPGRecBackupSources(t *testing.T) {
	cluster := pgRecTestCluster(t, pgRecArchiving)
	backup := pgRecTestBackup(t, "b", "pg-a", "plugin", pgRecDone)
	s, ok := pgRecSourceOfBackup(backup, cluster)
	if !ok || s.kind != pgRecFromStore || s.store != "store" || s.server != "pg-a-v2" || s.backupID != "20260929T220000" || s.major != 17 {
		t.Fatalf("a plugin Backup restores from %+v %v", s, ok)
	}
	if !reflect.DeepEqual(s.targets(), []pgRecTargetKind{pgRecBackupEnd, pgRecLatest, pgRecTime}) {
		t.Errorf("targets %v", s.targets())
	}
	// Without the Cluster's plugin nothing says which archive holds it.
	for name, cl := range map[string]map[string]any{"no cluster": nil, "disabled plugin": pgRecTestCluster(t, `"enabled":false,`+pgRecArchiving)} {
		if s, ok := pgRecSourceOfBackup(backup, cl); ok {
			t.Errorf("%s: %+v", name, s)
		}
	}
	if _, ok := pgRecSourceOfBackup(pgRecTestBackup(t, "b", "pg-a", "plugin", `"phase":"running"`), cluster); ok {
		t.Error("a running Backup can be restored")
	}
	snap, ok := pgRecSourceOfBackup(pgRecTestBackup(t, "snap", "pg-a", "volumeSnapshot", `"phase":"completed","method":"volumeSnapshot"`), cluster)
	if !ok || !snap.snapshot || !reflect.DeepEqual(snap.targets(), []pgRecTargetKind{pgRecBackupEnd}) {
		t.Errorf("a snapshot offers %+v %v", snap, snap.targets())
	}
	other := pgRecTestBackup(t, "x", "pg-b", "plugin", pgRecDone)
	if got := pgRecSourcesOf(cluster, []map[string]any{backup, other}); len(got) != 2 || got[0].backup != "" || got[1].backup != "b" {
		t.Errorf("sources %+v", got)
	}
}

func TestPGRecManifest(t *testing.T) {
	cluster := pgRecTestCluster(t, pgRecArchiving)
	store := pgRecSource{kind: pgRecFromStore, store: "store", server: "pg-a-v2"}
	at := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	m := pgRecManifest(cluster, store, "db", "r", pgRecTarget{kind: pgRecTime, at: at})
	if got := dig(m, "spec", "bootstrap", "recovery"); !reflect.DeepEqual(got, map[string]any{"source": "origin", "recoveryTarget": map[string]any{"targetTime": "2026-09-28T12:00:00Z"}}) {
		t.Errorf("recovery %v", got)
	}
	// The new Cluster must not write to the archive it restores from.
	if dig(m, "spec", "plugins") != nil || dig(m, "spec", "backup") != nil {
		t.Errorf("the restored cluster archives: %v", m["spec"])
	}
	if str(m, "spec", "walStorage", "size") != "2Gi" || str(m, "spec", "postgresql", "parameters", "max_connections") != "200" {
		t.Errorf("settings %v", m["spec"])
	}
	// The API server reads YAML 1.1, where a bare on is a boolean.
	if y := pgRecYAML(m); !strings.Contains(y, `hot_standby_feedback: "on"`) {
		t.Errorf("a string parameter becomes a boolean:\n%s", y)
	}
	pinned := store
	pinned.backup, pinned.backupID = "b", "ID"
	for kind, want := range map[pgRecTargetKind]map[string]any{pgRecBackupEnd: {"backupID": "ID", "targetImmediate": true}, pgRecLatest: {"backupID": "ID"}} {
		if got := dig(pgRecManifest(cluster, pinned, "db", "r", pgRecTarget{kind: kind}), "spec", "bootstrap", "recovery", "recoveryTarget"); !reflect.DeepEqual(got, want) {
			t.Errorf("target %v: %v", kind, got)
		}
	}
	snap := pgRecSource{kind: pgRecFromBackup, backup: "snap", snapshot: true}
	for _, kind := range []pgRecTargetKind{pgRecBackupEnd, pgRecLatest, pgRecTime} {
		m := pgRecManifest(cluster, snap, "db", "r", pgRecTarget{kind: kind, at: at})
		if got := dig(m, "spec", "bootstrap", "recovery"); !reflect.DeepEqual(got, map[string]any{"backup": map[string]any{"name": "snap"}}) || dig(m, "spec", "externalClusters") != nil {
			t.Errorf("snapshot with target %v: %v", kind, got)
		}
	}
}

func TestPGRecEvidence(t *testing.T) {
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	store := pgRecSource{kind: pgRecFromStore, store: "store", server: "pg-a-v2"}
	backups := []map[string]any{pgRecTestBackup(t, "b", "pg-a", "plugin", pgRecDone)}
	stores := []map[string]any{pgRecTestStore(t)}
	i := cnpgsvc.CNPGInstanceRuntime{Pod: "pg-a-1", Role: "primary"}
	i.Status.State = "ok"
	i.Status.CNPGInstanceStatusFacts = &cnpgsvc.CNPGInstanceStatusFacts{Archiving: &cnpgsvc.CNPGArchivingStatus{LastArchivedAt: "2026-09-30T08:00:00Z", LastArchivedWal: "wal"}}
	rt := &cnpgsvc.CNPGClusterRuntimeResponse{Instances: []cnpgsvc.CNPGInstanceRuntime{i}}
	at := func(s string) time.Time { return parseTime(s) }

	e := pgRecEvidenceOf(store, pgRecTestCluster(t, pgRecArchiving), stores, backups, rt, "db")
	if e.archiving.Tone != ToneHealthy || e.lastArchived == nil || e.lastArchived.source != "instance manager on pg-a-1" || e.firstPoint == nil {
		t.Errorf("evidence %+v", e)
	}
	if w := pgRecTargetWarnings(at("2026-09-30T06:00:00Z"), e, now); len(w) != 0 {
		t.Errorf("a target inside the evidence warns %v", w)
	}
	for target, want := range map[string]string{"2026-09-01T00:00:00Z": "before the first recoverability point", "2026-09-30T10:00:00Z": "after the newest evidence", "2026-10-01T00:00:00Z": "in the future"} {
		if w := pgRecTargetWarnings(at(target), e, now); len(w) == 0 || !strings.Contains(w[0], want) {
			t.Errorf("%s warns %v", target, w)
		}
	}
	// A cluster that archives elsewhere says nothing about this source's WAL.
	for _, plugin := range []string{`"isWALArchiver":false,"parameters":{"barmanObjectName":"store","serverName":"pg-a-v2"}`, `"enabled":false,` + pgRecArchiving,
		`"isWALArchiver":true,"parameters":{"barmanObjectName":"other","serverName":"pg-a-v2"}`, `"isWALArchiver":true,"parameters":{"barmanObjectName":"store","serverName":"other"}`} {
		e := pgRecEvidenceOf(store, pgRecTestCluster(t, plugin), stores, backups, rt, "db")
		if !e.archiving.Unknown || e.lastArchived != nil || !strings.Contains(strings.Join(e.gaps, "\n"), "No live cluster archives into this source") {
			t.Errorf("%s: %+v", plugin, e)
		}
	}
	i.Status.State, i.Status.Error, i.Status.CNPGInstanceStatusFacts = "unreachable", "no answer", nil
	e = pgRecEvidenceOf(store, pgRecTestCluster(t, pgRecArchiving), stores, backups, &cnpgsvc.CNPGClusterRuntimeResponse{Instances: []cnpgsvc.CNPGInstanceRuntime{i}}, "db")
	if !strings.Contains(strings.Join(e.gaps, "\n"), "could not be read (no answer)") {
		t.Errorf("an unreachable primary reads %v", e.gaps)
	}
}

func TestPGRecParseTarget(t *testing.T) {
	for in, want := range map[string]string{"2026-09-28T12:00": "2026-09-28T12:00:00Z", "2026-09-28 12:00:30": "2026-09-28T12:00:30Z"} {
		if got, ok := pgRecParseTarget(in, false); !ok || got.Format(time.RFC3339) != want {
			t.Errorf("%q reads %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "nope", "2026-02-31 10:00:00", "2026-09-28"} {
		if got, ok := pgRecParseTarget(in, false); ok {
			t.Errorf("%q reads %v", in, got)
		}
	}
}

func TestPGRecAssessSaysWhatItCouldNotRead(t *testing.T) {
	w := cnpgFixture()
	bare := pgRecObj(t, `{"metadata":{"name":"pg-a","namespace":"db"},"spec":{}}`)
	w.Objects["backups"] = nil
	if a := pgRecAssess(w, true, "db", bare); a.state != pgRecNone || a.disabled == "" || a.unread != "" {
		t.Errorf("nothing to restore: %+v", a)
	}
	w.Coverage["backups"] = integration.KindCoverage{State: "denied"}
	if a := pgRecAssess(w, true, "db", bare); a.state != pgRecUnknown || a.unread == "" {
		t.Errorf("unread backups read as none: %+v", a)
	}
}

func TestPGRecDraftKeepsEdits(t *testing.T) {
	cluster := pgRecTestCluster(t, pgRecArchiving)
	base := pgRecManifest(cluster, pgRecSource{kind: pgRecFromStore, store: "store", server: "pg-a-v2"}, "db", "r", pgRecTarget{})
	text := strings.Replace(pgRecYAML(base), "name: r\n", "name: r # kept\n", 1)
	f := pgRecFieldsOf(base)
	f.name, f.instances, f.size = "other", "1", "40Gi"
	out, ok := pgRecUpdateYAML(text, f)
	if !ok {
		t.Fatal("the manifest could not be updated")
	}
	got := pgRecDraft(out)
	if str(got, "metadata", "name") != "other" || str(got, "spec", "storage", "size") != "40Gi" || str(got, "spec", "storage", "storageClass") != "fast" || str(got, "spec", "walStorage", "size") != "2Gi" {
		t.Errorf("updated to\n%s", out)
	}
	if !pgRecSameRecovery(got, base) {
		t.Error("changing the new cluster's fields changed the recovery")
	}
	moved := pgRecManifest(cluster, pgRecSource{kind: pgRecFromStore, store: "other", server: "pg-a-v2"}, "db", "r", pgRecTarget{})
	if pgRecSameRecovery(moved, base) {
		t.Error("another store reads as the same recovery")
	}
	if pgRecOnlyFieldsChanged(base, moved, pgRecFieldsOf(moved)) {
		t.Error("another store counts as a field change, so edits would hide it")
	}
}
