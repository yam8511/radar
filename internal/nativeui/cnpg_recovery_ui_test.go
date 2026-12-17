package nativeui

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

const (
	pgRecTestPath     = "/api/cnpg/clusters/pg/pg-healthy"
	pgRecTestSchedule = "/api/cnpg/scheduledbackups/pg/nightly"
)

func pgRecTestObjectStore(name string) map[string]any {
	return map[string]any{"apiVersion": cnpgStoreGroup + "/v1", "kind": "ObjectStore", "metadata": map[string]any{"name": name, "namespace": "pg", "uid": name + "-uid"},
		"spec": map[string]any{"configuration": map[string]any{"destinationPath": "s3://backups/pg", "endpointURL": "http://192.0.2.1:9000",
			"s3Credentials": map[string]any{"accessKeyId": map[string]any{"name": "s3-creds", "key": "ID"}, "secretAccessKey": map[string]any{"name": "s3-creds", "key": "SECRET"}}}},
		"status": map[string]any{"serverRecoveryWindow": map[string]any{"pg-healthy": map[string]any{
			"firstRecoverabilityPoint": "2026-12-01T00:00:00Z", "lastSuccessfulBackupTime": "2026-12-13T00:05:00Z"}}}}
}

func pgRecTestCompleted() map[string]any {
	return map[string]any{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Backup", "metadata": map[string]any{"name": "nightly-1", "namespace": "pg", "creationTimestamp": "2026-12-13T00:00:00Z"},
		"spec":   map[string]any{"cluster": map[string]any{"name": "pg-healthy"}, "method": "plugin", "pluginConfiguration": map[string]any{"name": cnpgrules.BarmanPluginName}},
		"status": map[string]any{"phase": "completed", "backupId": "20261213T000000", "startedAt": "2026-12-13T00:00:00Z", "stoppedAt": "2026-12-13T00:05:00Z", "majorVersion": float64(17)}}
}

// pgRecHarness serves pg-healthy with an ObjectStore beside it. With attached,
// the Cluster archives there and has a completed Backup.
func pgRecHarness(t *testing.T, attached bool, edit func(*cnpgWorkspace)) *harness {
	t.Helper()
	h := cnpgHarness(t)
	w := cnpgFixture()
	w.Objects["objectStores"] = []map[string]any{pgRecTestObjectStore("minio")}
	if attached {
		spec := w.Objects["clusters"][0]["spec"].(map[string]any)
		spec["plugins"] = []any{map[string]any{"name": cnpgrules.BarmanPluginName, "isWALArchiver": true, "parameters": map[string]any{"barmanObjectName": "minio"}}}
		spec["imageName"] = "ghcr.io/cloudnative-pg/postgresql:17.2"
		spec["storage"] = map[string]any{"size": "10Gi", "storageClass": "fast"}
		w.Objects["backups"] = append(w.Objects["backups"], pgRecTestCompleted())
	}
	if edit != nil {
		edit(&w)
	}
	pgRecServe(h, w)
	h.route("/api/cnpg/restore/capability", integration.ActionCapability{Allowed: true})
	h.route("/api/resources/storageclasses", map[string]any{"items": []any{map[string]any{"metadata": map[string]any{"name": "fast"}}, map[string]any{"metadata": map[string]any{"name": "slow"}}}})
	h.route("/api/cnpg/operator", cnpgsvc.CNPGOperatorResponse{Coverage: map[string]integration.KindCoverage{"services": {State: "partial"}}})
	h.answer("POST /api/gitops/write-evidence", func(string) (int, any) {
		return http.StatusOK, map[string]any{"manager": map[string]any{"state": "none"}, "paths": []any{}}
	})
	return h
}

func pgRecServe(h *harness, w cnpgWorkspace) {
	h.route("/api/cnpg/workspace", w)
	h.route("/api/resources/clusters/pg/pg-healthy", map[string]any{"resource": w.Objects["clusters"][0]})
}

func pgRecOpenTab(h *harness) {
	h.t.Helper()
	h.app.openDetail(KindItem{Resource: "clusters", Kind: "Cluster", Group: cnpgGroup, Version: "v1", Label: "Clusters", CRD: true}, "pg", "pg-healthy")
	h.settle()
	h.page(tabPGBackups)
	h.until("the workspace", func() bool { return h.app.detail.pg().row != nil })
	h.settle()
}

// pgRecSent is what one write carried.
func pgRecSent(h *harness, path, context, uid string, facts any) map[string]any {
	h.t.Helper()
	body := h.written(path)
	if body["reviewedContext"] != context || body["uid"] != uid {
		h.t.Errorf("%s sent context %v uid %v", path, body["reviewedContext"], body["uid"])
	}
	if facts != nil {
		raw, _ := json.Marshal(facts)
		var want any
		_ = json.Unmarshal(raw, &want)
		if !reflect.DeepEqual(body["facts"], want) {
			h.t.Errorf("%s sent facts %v, reviewed %v", path, body["facts"], want)
		}
	}
	params, _ := body["params"].(map[string]any)
	return params
}

var pgRecAttachment = cnpgsvc.ArchivingPreview{Context: "kind-demo", UID: "pg-healthy-uid", Destination: "s3://backups/pg", Plugin: map[string]any{"name": cnpgrules.BarmanPluginName},
	Facts:    cnpgsvc.ArchivingFacts{ClusterConfig: "digest-a", ObjectStoreUID: "minio-uid", ObjectStoreConfig: "digest-b", ObjectStore: "minio", ServerName: "pg-healthy-x"},
	Warnings: []string{"The operator may restart instances."}}

func pgRecAttaching(t *testing.T) *harness {
	h := pgRecHarness(t, false, nil)
	h.answer("POST "+pgRecTestPath+"/protection/preview", func(string) (int, any) { return http.StatusOK, pgRecAttachment })
	pgRecOpenTab(h)
	h.click("Set up backups…")
	h.wantTexts("the guide", "1. Archive storage", "Not attached", "2. Backup schedule", "nightly cannot use the declared destination.", "3. Verify protection")
	h.click("Choose existing ObjectStore…")
	h.wantNoTexts("the dialog over the guide", "1. Archive storage")
	return h
}

func TestPGRecAttachSendsWhatWasReviewed(t *testing.T) {
	h := pgRecAttaching(t)
	at := h.app.cnpgRestore.attach
	if at.store != "minio" || !strings.HasPrefix(at.server, "pg-healthy-") {
		t.Errorf("suggests %q %q", at.store, at.server)
	}
	h.click("Review attachment")
	asked := h.written(pgRecTestPath + "/protection/preview")
	if asked["objectStore"] != "minio" || asked["serverName"] != at.server || asked["reviewedContext"] != "kind-demo" {
		t.Errorf("reviewed %v", asked)
	}
	h.wantTexts("the review", "The operator may restart instances.", "pg-healthy-x", "s3://backups/pg", "Confirm this archive identity is reserved for this Cluster")
	h.click("Enable archiving")
	path := pgRecTestPath + "/actions/configureArchiving"
	if len(h.postsOf(path)) != 0 {
		t.Fatal("written without the confirmation")
	}
	h.click("I confirm this archive identity is reserved for pg-healthy.")
	h.click("Enable archiving")
	params := pgRecSent(h, path, "kind-demo", "pg-healthy-uid", pgRecAttachment.Facts)
	if want := map[string]any{"objectStore": "minio", "serverName": "pg-healthy-x", "acknowledgeArchive": true}; !reflect.DeepEqual(params, want) {
		t.Errorf("sent %v", params)
	}
	if h.app.cnpgRestore.attach != nil {
		t.Error("the dialog is still open")
	}
	h.wantTexts("back in the guide", "1. Archive storage")
}

func TestPGRecWriteWithoutAnAnswerIsNotRepeated(t *testing.T) {
	h := pgRecAttaching(t)
	path := pgRecTestPath + "/actions/configureArchiving"
	h.answer("POST "+path, func(string) (int, any) {
		return http.StatusGatewayTimeout, map[string]any{"error": "no answer from the API server", "code": "outcome_unknown"}
	})
	h.click("Review attachment")
	h.click("I confirm this archive identity is reserved for pg-healthy.")
	h.click("Enable archiving")
	h.wantTexts("the lock", "An earlier write to this Cluster may have taken effect")
	h.click("Enable archiving")
	// The lock outlives the dialog, and holds for the next one.
	h.click("Cancel")
	h.click("Choose existing ObjectStore…")
	h.wantTexts("the lock after reopening", "An earlier write to this Cluster may have taken effect")
	if n := len(h.postsOf(path)); n != 1 {
		t.Fatalf("written %d times", n)
	}
	h.click("I checked the current state: review again")
	h.wantNoTexts("after checking", "An earlier write to this Cluster may have taken effect")
	h.click("Review attachment")
	if at := h.app.cnpgRestore.attach; at.acked || !at.preview.ok {
		t.Error("the earlier confirmation carries over")
	}
}

func TestPGRecRefusedWriteSaysNothingChanged(t *testing.T) {
	h := pgRecAttaching(t)
	h.answer("POST "+pgRecTestPath+"/actions/configureArchiving", func(string) (int, any) {
		return http.StatusConflict, map[string]any{"error": "the Cluster changed since it was reviewed", "code": "changed"}
	})
	h.click("Review attachment")
	h.click("I confirm this archive identity is reserved for pg-healthy.")
	h.click("Enable archiving")
	h.wantTexts("the refusal", "Nothing was changed", "the Cluster changed since it was reviewed")
}

func TestPGRecScheduleRepairSendsWhatWasReviewed(t *testing.T) {
	h := pgRecHarness(t, true, nil)
	facts := cnpgsvc.ScheduleMethodFacts{ClusterUID: "pg-healthy-uid", ClusterConfig: "a", ScheduleConfig: "b"}
	h.route(pgRecTestSchedule+"/method-preview", cnpgsvc.ScheduleMethodPreview{Context: "kind-demo", UID: "sb-uid", Cluster: "pg-healthy", PreviousMethod: "barmanObjectStore", Facts: facts})
	pgRecOpenTab(h)
	h.click("Set up backups…")
	h.click("Review method repair…")
	h.wantTexts("the review", "barmanObjectStore", "plugin · "+cnpgrules.BarmanPluginName)
	h.click("Repair method")
	body := h.written(pgRecTestSchedule + "/actions/repairMethod")
	pgRecSent(h, pgRecTestSchedule+"/actions/repairMethod", "kind-demo", "sb-uid", facts)
	if body["params"] != nil {
		t.Errorf("sent params %v", body["params"])
	}
	if h.app.cnpgRestore.repair != nil {
		t.Error("the dialog is still open")
	}
}

// pgRecCreates answers the create dialog, and keeps the manifests it applied.
func pgRecCreates(h *harness, kind string) *[]string {
	var sent []string
	h.answer("POST /api/resources/preview", func(string) (int, any) {
		return 200, map[string]any{"context": "kind-demo", "documents": []any{map[string]any{"index": 0, "status": "accepted", "kind": kind, "name": "made", "namespace": "pg", "action": "create", "predictedYaml": "kind: " + kind + "\n"}}}
	})
	h.answer("POST /api/resources/apply", func(body string) (int, any) {
		sent = append(sent, body)
		name := "made"
		if i := strings.Index(body, "\n  name: "); i >= 0 {
			name, _, _ = strings.Cut(body[i+len("\n  name: "):], "\n")
		}
		return 200, []any{map[string]any{"kind": kind, "name": name, "namespace": "pg", "apiVersion": "postgresql.cnpg.io/v1", "created": true}}
	})
	return &sent
}

func TestPGRecScheduleIsCreatedStrictly(t *testing.T) {
	h := pgRecHarness(t, true, nil)
	h.route(pgRecTestPath+"/schedule-preview", cnpgsvc.CNPGSchedulePreview{Schedule: "0 0 2 * * *", Valid: true, Description: "Daily at 02:00", Basis: "now", NextRuns: []string{"2026-12-15T02:00:00Z"}})
	sent := pgRecCreates(h, "ScheduledBackup")
	pgRecOpenTab(h)
	h.click("Set up backups…")
	h.click("Create matching schedule…")
	pl := h.app.cnpgRestore.plan
	h.until("the timing check", func() bool { h.tt.Frame(); return pl.preview.ok })
	h.settle()
	h.click("Also request a backup when the schedule is created.")
	h.click("Review manifest")
	d := h.app.creating
	if d == nil {
		t.Fatalf("no create dialog\n%s", h.allText())
	}
	if text := d.code.Buffer.String(); !strings.Contains(text, "name: pg-healthy-backup") || !strings.Contains(text, "method: plugin") || !strings.Contains(text, "immediate: true") {
		t.Errorf("manifest\n%s", text)
	}
	// Going back keeps the manifest as edited; rebuilding it asks first.
	d.code.Buffer.Set(strings.Replace(d.code.Buffer.String(), "immediate: true", "immediate: true\n  suspend: true", 1))
	h.click("Back to schedule setup")
	h.wantTexts("the setup", "The current YAML is retained. Returning to review keeps it; rebuilding from these fields requires confirmation.")
	h.click("Review manifest")
	h.wantTexts("the question", "Replace the current schedule YAML?")
	h.click("Cancel")
	h.click("Continue editing current YAML")
	if text := h.app.creating.code.Buffer.String(); !strings.Contains(text, "suspend: true") {
		t.Errorf("the edit is gone\n%s", text)
	}
	h.click("Review")
	h.click("Create reviewed resources")
	w, ok := h.api.lastWrite("/api/resources/apply")
	if !ok || w.query.Get("mode") != "create" || len(*sent) != 1 || !strings.Contains((*sent)[0], "suspend: true") {
		t.Errorf("applied %v %v", w.query, *sent)
	}
}

func TestPGRecRestoreToANewCluster(t *testing.T) {
	h := pgRecHarness(t, true, nil)
	sent := pgRecCreates(h, "Cluster")
	pgRecOpenTab(h)
	h.click("Restore to a new cluster")
	h.wantTexts("the first step", "WHAT THE SOURCE HOLDS", "First recoverability point", "The latest archived WAL", "2026-12-01 00:00:00 UTC")
	r := h.app.cnpgRestore.restore
	h.click("A point in time")
	h.wantTexts("no time yet", "Enter the point in time to recover to.")
	h.click("Continue to new Cluster")
	if r.second {
		t.Fatal("went on without a target")
	}
	r.at = "2026-11-20 10:00:00"
	h.tt.Frame()
	h.wantTexts("a target before the window", "Target: 2026-11-20T10:00:00Z")
	if !strings.Contains(h.allText(), "before the first recoverability point") {
		t.Errorf("no warning\n%s", h.allText())
	}
	r.at = "2026-12-10 10:00:00"
	h.tt.Frame()
	h.click("Continue to new Cluster")
	h.wantTexts("the second step", "Recover to 2026-12-10 10:00:00 UTC", "The new cluster has no WAL archiving or backups until you configure them.", "ghcr.io/cloudnative-pg/postgresql:17.2")

	// An existing Cluster is never the target.
	name := "pg-wal"
	r.name = &name
	h.tt.Frame()
	h.wantTexts("a taken name", "A Cluster named pg-wal already exists in pg.")
	name = "pg-restored"
	h.tt.Frame()
	h.click("Review manifest")
	d := h.app.creating
	if d == nil {
		t.Fatalf("no create dialog\n%s", h.allText())
	}
	got := pgRecDraft(d.code.Buffer.String())
	if str(got, "metadata", "name") != "pg-restored" || str(got, "spec", "bootstrap", "recovery", "recoveryTarget", "targetTime") != "2026-12-10T10:00:00Z" || dig(got, "spec", "plugins") != nil {
		t.Errorf("manifest\n%s", d.code.Buffer.String())
	}

	// Edits survive a change of the new Cluster's fields, but not silently a
	// change of what is recovered.
	d.code.Buffer.Set(strings.Replace(d.code.Buffer.String(), "spec:\n", "spec:\n  logLevel: debug\n", 1))
	h.click("Back to restore setup")
	if r.custom || *r.name != "pg-restored" {
		t.Errorf("read back custom %v name %q", r.custom, *r.name)
	}
	fields := *r.fields
	fields.size = "20Gi"
	r.fields = &fields
	h.tt.Frame()
	h.click("Review manifest")
	if text := h.app.creating.code.Buffer.String(); !strings.Contains(text, "logLevel: debug") || !strings.Contains(text, "size: 20Gi") {
		t.Errorf("the edit or the field is gone\n%s", text)
	}
	h.click("Back to restore setup")
	h.click("Back to recovery point")
	h.click("The latest archived WAL")
	h.click("Continue to new Cluster")
	h.click("Review manifest")
	h.wantTexts("the question", "Replace edited restore manifest?")
	h.click("Keep editing setup")
	h.click("Continue editing current YAML")
	h.click("Review")
	h.click("Create reviewed resources")
	w, ok := h.api.lastWrite("/api/resources/apply")
	if !ok || w.query.Get("mode") != "create" || len(*sent) != 1 || !strings.Contains((*sent)[0], "logLevel: debug") || !strings.Contains((*sent)[0], "2026-12-10T10:00:00Z") {
		t.Errorf("applied %v %v", w.query, *sent)
	}
	if h.app.cnpgRestore.restore != nil || h.app.detail == nil || h.app.detail.name != "pg-restored" {
		t.Error("the new Cluster's page did not open")
	}
}

func TestPGRecRestoreOfANamedPluginBackupAsksAboutItsArchive(t *testing.T) {
	h := pgRecHarness(t, true, nil)
	h.app.openCNPGRestore("Backup", "pg", "nightly-1")
	h.tt.Frame()
	h.settle()
	h.wantTexts("the question", "Confirm that the selected archive still contains this named backup.")
	h.click("Continue to new Cluster")
	r := h.app.cnpgRestore.restore
	if r.second {
		t.Fatal("went on without the confirmation")
	}
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, "I confirm ObjectStore minio") {
			h.click(s)
			break
		}
	}
	h.click("Continue to new Cluster")
	if !r.second {
		t.Fatalf("the confirmation did not take\n%s", h.allText())
	}
	// The confirmation is about one archive: another destination asks again.
	for _, cl := range r.src.data.Objects["clusters"] {
		if str(cl, "metadata", "name") == "pg-healthy" {
			dig(cl, "spec", "plugins").([]any)[0].(map[string]any)["parameters"].(map[string]any)["serverName"] = "elsewhere"
		}
	}
	h.click("Back to recovery point")
	h.wantTexts("after the archive changed", "Confirm that the selected archive still contains this named backup.")
}

func TestPGRecRestoreSaysWhyItCannot(t *testing.T) {
	h := pgRecHarness(t, true, nil)
	h.route("/api/cnpg/restore/capability", integration.ActionCapability{Permission: "denied", Reason: "needs create clusters"})
	pgRecOpenTab(h)
	h.wantTexts("the tab", "needs create clusters")
	h.click("Restore to a new cluster")
	if h.app.cnpgRestore.restore != nil {
		t.Error("the restore opens without access")
	}
	h.app.openCNPGRestore("Backup", "pg", "pg-wal-a")
	h.tt.Frame()
	h.settle()
	h.wantTexts("a failed Backup", "This action is not available")
	h.click("Continue to new Cluster")
	if h.app.cnpgRestore.restore.second {
		t.Error("a failed Backup can be restored")
	}
}

func TestPGRecTabSaysWhatItCannotRead(t *testing.T) {
	h := pgRecHarness(t, false, func(w *cnpgWorkspace) {
		w.Objects["backups"], w.Objects["objectStores"] = nil, nil
		w.Coverage["backups"], w.Coverage["objectStores"] = integration.KindCoverage{State: "denied"}, integration.KindCoverage{State: "denied"}
	})
	pgRecOpenTab(h)
	h.wantNoTexts("denied backups", "No backups in the last 7 days.", "No failed backups in the last 7 days.")
}

func pgRecRestoredHarness(t *testing.T, recovery cnpgsvc.CNPGRecoveryResponse) *harness {
	h := pgRecHarness(t, false, func(w *cnpgWorkspace) {
		w.Objects["clusters"][0]["spec"].(map[string]any)["bootstrap"] = map[string]any{"recovery": map[string]any{"source": "origin"}}
	})
	h.route(pgRecTestPath+"/recovery", recovery)
	return h
}

func pgRecRecovery(ready int64) cnpgsvc.CNPGRecoveryResponse {
	one := int64(1)
	ok := integration.ReadSource{State: "ok"}
	return cnpgsvc.CNPGRecoveryResponse{Cluster: cnpgsvc.CNPGRecoveryCluster{UID: "pg-healthy-uid", Phase: cond(ready > 0, cnpgPhaseHealthy, "Setting up primary"), Instances: &one, ReadyInstances: &ready},
		Recovery:   &cnpgsvc.CNPGRecoverySpec{SourceKind: "objectStore", ObjectStore: "minio", ServerName: "pg-old", Target: map[string]any{"targetTime": "2026-12-10T10:00:00Z"}},
		Coverage:   map[string]integration.ReadSource{"pods": ok, "jobs": ok, "events": ok},
		CapturedAt: time.Now().UTC().Format(time.RFC3339)}
}

func TestPGRecValidationNoteSendsWhatWasReviewed(t *testing.T) {
	rec := pgRecRecovery(1)
	rec.Pods = []cnpgsvc.CNPGRecoveryPod{{Name: "pg-healthy-1", UID: "i", Kind: "instance", OwnerVerified: true, Phase: "Running", Ready: true}}
	h := pgRecRestoredHarness(t, rec)
	checks := cnpgsvc.CNPGRestoreChecksResponse{Pod: "pg-healthy-1", Database: "app", Target: map[string]any{"targetTime": "2026-12-10T10:00:00Z"},
		CNPGRestoreFacts: &cnpgsvc.CNPGRestoreFacts{Timeline: 2, History: []cnpgsvc.CNPGTimelineSwitch{{From: 1, To: 2, SwitchLSN: "0/5000000", Reason: "before 2026-12-10 10:00:01+00"}},
			DatabaseCount: 1, Databases: []cnpgsvc.CNPGDatabaseSize{{Name: "app", Bytes: 1 << 20}}, RoleCount: 1, Roles: []cnpgsvc.CNPGRoleFact{{Name: "app"}}}}
	checks.State = "ok"
	h.route(pgRecTestPath+"/restore-checks", checks)
	h.answer("POST "+pgRecTestPath+"/restore-validation", func(string) (int, any) { return http.StatusOK, cnpgsvc.CNPGRestoreValidation{} })
	pgRecOpenTab(h)
	h.wantTexts("the panel", "Restore validation", "Not recorded", "Out of recovery, on timeline 2", "stopped before the transaction that committed at 2026-12-10 10:00:01+00")
	h.click("Record validation…")
	h.click("Record note")
	path := pgRecTestPath + "/restore-validation"
	if len(h.postsOf(path)) != 0 {
		t.Fatal("recorded without saying what was checked")
	}
	h.app.cnpgRestore.record.checked = "  orders: 12 rows  "
	h.tt.Frame()
	h.click("Record note")
	params := pgRecSent(h, path, "kind-demo", "pg-healthy-uid", nil)
	if want := map[string]any{"checked": "orders: 12 rows", "targetTime": "2026-12-10T10:00:00Z"}; !reflect.DeepEqual(params, want) {
		t.Errorf("sent %v", params)
	}
	if h.app.cnpgRestore.record != nil {
		t.Error("the dialog is still open")
	}
}

func TestPGRecProgressOnTheOverview(t *testing.T) {
	rec := pgRecRecovery(0)
	rec.Pods = []cnpgsvc.CNPGRecoveryPod{{Name: "pg-healthy-1-full-recovery-x", UID: "p", Kind: "job", Job: "pg-healthy-1-full-recovery", OwnerVerified: true, Phase: "Running",
		InitContainers: []cnpgsvc.CNPGContainerState{{Name: "bootstrap-controller", State: "waiting", Reason: "CrashLoopBackOff", Restarts: 3}}}}
	rec.Events = []cnpgsvc.CNPGRecoveryEvent{{Type: "Warning", Reason: "BackOff", Kind: "Pod", Name: "x", Message: "restarting failed container", Count: 4}}
	h := pgRecRestoredHarness(t, rec)
	pgRecOpenTab(h)
	h.page(tabOverview)
	h.wantTexts("a restore that fails", "Restore in progress", "bootstrap-controller", "CrashLoopBackOff", "· 3 restarts", "WARNING EVENTS")
	done := pgRecRecovery(1)
	done.Pods = []cnpgsvc.CNPGRecoveryPod{{Name: "pg-healthy-1", UID: "i", Kind: "instance", OwnerVerified: true, Phase: "Running", Ready: true}}
	h.route(pgRecTestPath+"/recovery", done)
	delete(h.app.detail.pg().due, "recovery")
	h.app.refreshCNPG()
	h.tt.Frame()
	h.settle()
	h.wantTexts("the finished restore", "Restored", "NEXT STEPS")
	h.wantNoTexts("the finished restore", "WARNING EVENTS", "Restore in progress")
}

func TestPGRecArchivingRepairPanel(t *testing.T) {
	h := pgRecHarness(t, true, func(w *cnpgWorkspace) {
		st := w.Objects["clusters"][0]["status"].(map[string]any)
		st["conditions"] = []any{map[string]any{"type": "ContinuousArchiving", "status": "False", "message": "403 Forbidden", "lastTransitionTime": "2026-12-14T00:00:00Z"}}
	})
	pgRecOpenTab(h)
	h.wantTexts("the panel", "WAL archiving is failing", "The operator reports: 403 Forbidden", "s3://backups/pg", "ObjectStore minio", "s3-creds/ID", "s3-creds/SECRET",
		"plugin-barman-cloud logs of pg-healthy-1 →")
	h.click("Set up backups…")
	h.wantTexts("the guide", "Repair WAL archiving first", "Uploads failing")
	h.click("Open archiving repair →")
	if h.app.cnpgRestore.guide != nil {
		t.Error("the guide covers the repair")
	}
}

func TestPGRecScreenNarrowsToACluster(t *testing.T) {
	h := pgRecHarness(t, true, nil)
	h.app.cnpgScreen(cnpgTabBackups)
	h.settle()
	h.wantTexts("the screen", "Recovery evidence by cluster", "Backup runs", "Destinations", "Schedules", "s3://backups/pg", "Daily at 00:00",
		"Recovery evidence, backup runs, schedules and destinations for every cluster. Configured, backed up and restore-tested are separate facts.")
	h.app.pgScreens().cluster = "pg/pg-wal"
	h.tt.Frame()
	h.wantNoTexts("narrowed", "nightly")
	h.app.pgScreens().cluster = ""
	h.tt.Frame()
	h.click("Details…")
	h.wantTexts("the evidence", "Recovery evidence", "Restore validation", "Open Cluster Backups →")
}

func TestPGRecDialogsCloseWithTheContext(t *testing.T) {
	h := pgRecAttaching(t)
	h.app.context = "other"
	h.tt.Frame()
	if s := h.app.cnpgRestore; s.attach != nil || s.guide != nil {
		t.Error("a dialog outlives its context")
	}
}
