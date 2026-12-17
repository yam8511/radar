package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

var (
	vlObjRestoreItem  = KindItem{Resource: "restores", Kind: "Restore", Group: veleroGroup, CRD: true}
	vlObjLocationItem = KindItem{Resource: "backupstoragelocations", Kind: "BackupStorageLocation", Group: veleroGroup, CRD: true}
)

func vlObjAt(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }

func vlObjObject(t *testing.T, kind, name, rest string) map[string]any {
	t.Helper()
	obj := map[string]any{}
	if err := json.Unmarshal([]byte(rest), &obj); err != nil {
		t.Fatal(err)
	}
	meta, _ := obj["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		obj["metadata"] = meta
	}
	obj["apiVersion"], obj["kind"] = "velero.io/v1", kind
	meta["name"], meta["namespace"], meta["uid"], meta["resourceVersion"] = name, "velero", name+"-uid", "7"
	return obj
}

func vlObjRuns() []velerosvc.RunRow {
	n := func(v int64) *int64 { return &v }
	return []velerosvc.RunRow{
		{Namespace: "velero", Name: "nightly-20261218010000", UID: "1", Phase: "PartiallyFailed", Reason: `rpc error: code = Unknown desc = NoSuchBucket: the bucket does not exist`,
			Errors: 2, Warnings: 1, Started: vlObjAt(-3 * time.Hour), Completed: vlObjAt(-3*time.Hour + 95*time.Second), Expiration: vlObjAt(700 * time.Hour), ItemsDone: n(40), ItemsTotal: n(44)},
		{Namespace: "velero", Name: "nightly-manual", UID: "2", Phase: "Completed", Manual: true, Started: vlObjAt(-27 * time.Hour), Completed: vlObjAt(-27*time.Hour + time.Minute), Expiration: vlObjAt(-time.Hour)},
		{Namespace: "velero", Name: "nightly-rejected", UID: "3", Phase: "FailedValidation"},
	}
}

// vlObjHarness serves a running Velero with a backup, its restore, the
// schedule that made it and the locations.
func vlObjHarness(t *testing.T) *harness {
	t.Helper()
	h := vlOpsHarness(t)
	h.api.mu.Lock()
	h.api.velero = true
	h.api.mu.Unlock()
	h.app.refreshCluster()
	h.settle()
	at := func(d time.Duration) *time.Time { t := time.Now().Add(d); return &t }
	run := func(name, phase string, d time.Duration) vel.ScheduleRun {
		return vel.ScheduleRun{Name: name, Phase: phase, RanAt: *at(d), Completed: at(d)}
	}
	newest, good := run("nightly-20261218010000", "PartiallyFailed", -3*time.Hour), run("nightly-manual", "Completed", -27*time.Hour)
	good.Manual = true
	h.route("/api/velero/schedules/velero/nightly/activity", velerosvc.ScheduleActivityResponse{ObservedAt: time.Now(), Reading: vel.ScheduleReading{
		Namespace: "velero", Name: "nightly", Cron: "0 1 * * *", Zone: vel.Zone{Name: "UTC", Source: "serverDefault"}, State: vel.StateOnSchedule,
		LastSubmitted: at(-3 * time.Hour), NextRun: at(21 * time.Hour), Location: vel.ScheduleLocation{Name: "default"},
		Runs: vel.ScheduleRuns{Read: vel.RunsReadFull, Kept: 3, Newest: &newest, NewestCompleted: &good, Recent: []vel.ScheduleRun{newest, good}}}})
	h.route("/api/resources/backups/velero/b1", map[string]any{"resource": vlObjObject(t, "Backup", "b1", fmt.Sprintf(`{
		"metadata":{"labels":{"velero.io/schedule-name":"nightly"}},
		"spec":{"storageLocation":"default","ttl":"720h0m0s","includedNamespaces":["app","db"],"excludedResources":["events"]},
		"status":{"phase":"PartiallyFailed","errors":2,"warnings":1,"startTimestamp":%q,"completionTimestamp":%q,"expiration":%q,
			"progress":{"itemsBackedUp":40,"totalItems":44},"csiVolumeSnapshotsAttempted":3,"csiVolumeSnapshotsCompleted":2}}`,
		vlObjAt(-3*time.Hour), vlObjAt(-3*time.Hour+95*time.Second), vlObjAt(700*time.Hour)))})
	h.route("/api/resources/backupstoragelocations/velero/dr", map[string]any{"resource": vlObjObject(t, "BackupStorageLocation", "dr", `{
		"spec":{"provider":"aws","accessMode":"ReadOnly","objectStorage":{"bucket":"dr-bucket","prefix":"radar"}},
		"status":{"phase":"Unavailable","message":"rpc error: NoSuchBucket: the bucket does not exist"}}`)})
	h.route("/api/resources/restores/velero/r1", map[string]any{"resource": vlObjObject(t, "Restore", "r1", fmt.Sprintf(`{
		"spec":{"backupName":"b1","includedNamespaces":["app","db"],"namespaceMapping":{"app":"app-copy"}},
		"status":{"phase":"Completed","warnings":4,"startTimestamp":%q,"completionTimestamp":%q,"progress":{"itemsRestored":12,"totalItems":12}}}`,
		vlObjAt(-2*time.Hour), vlObjAt(-2*time.Hour+30*time.Second)))})
	inc := []string{"app"}
	h.route("/api/velero/runs/restores", velerosvc.RunsResponse{Coverage: integration.KindCoverage{State: "full"}, Total: 1, Runs: []velerosvc.RunRow{
		{Namespace: "velero", Name: "r1", UID: "r1", Phase: "Completed", BackupName: "b1", IncludedNamespaces: &inc, Warnings: 4,
			NamespaceMapping: map[string]string{"app": "app-copy"}, Started: vlObjAt(-2 * time.Hour), Completed: vlObjAt(-2*time.Hour + 30*time.Second)}}})
	h.route("/api/velero/runs/backups", velerosvc.RunsResponse{Coverage: integration.KindCoverage{State: "full"}, Total: 3, Runs: vlObjRuns()})
	h.route("/api/velero/backupstoragelocations/velero/dr/backups", map[string]any{"stored": 900, "restorable": 2, "expired": 1, "truncated": true, "backups": []any{
		map[string]any{"namespace": "velero", "name": "to-dr-2", "phase": "Completed", "manual": true, "completed": vlObjAt(-time.Hour), "expiration": vlObjAt(50 * time.Hour)},
		map[string]any{"namespace": "velero", "name": "to-dr-1", "phase": "Failed"}}})
	return h
}

func (h *harness) vlObjPage(item KindItem, name, tab string) {
	h.t.Helper()
	h.vlOpen(item, name)
	h.page(tab)
}

func TestVeleroBackupOverview(t *testing.T) {
	h := vlObjHarness(t)
	h.vlObjPage(veleroBackupItem, "b1", tabOverview)
	want := []string{tabOverview, tabVeleroRestores, tabVeleroContents, tabVeleroLog, tabVeleroVolumes, tabSpec, tabTopology, tabHistory, tabYAML}
	if got := h.app.objectTabs(h.app.detail); !slices.Equal(got, want) {
		t.Errorf("tabs %q, want %q", got, want)
	}
	h.wantTexts("the page", "Velero", "At a glance", "Partially failed", "40 of 44 items backed up · ", "2 errors", "1 warning", "2 of 3 CSI snapshots",
		"app, db", "Previous restore from this backup name: ", "r1", "Schedule nightly", "Restores →", "Show 2 errors and 1 warning")
	if n := len(h.postsOf("/api/velero/backups/velero/b1/messages")); n != 0 {
		t.Fatalf("opening the page asked Velero for messages %d times", n)
	}
	h.answer("POST /api/velero/backups/velero/b1/messages", func(string) (int, any) {
		return http.StatusOK, map[string]any{"errors": []any{map[string]any{"scope": "app", "message": "pod app/web-1 not ready"}, map[string]any{"scope": "app", "message": "pod app/web-2 not ready"}},
			"warnings": []any{map[string]any{"scope": "velero", "message": "slow"}}}
	})
	h.click("Show 2 errors and 1 warning")
	h.settle()
	h.wantTexts("the messages", "pod app/web-… not ready", "slow")
	if n := len(h.postsOf("/api/velero/backups/velero/b1/messages")); n != 1 {
		t.Errorf("%d requests for one click", n)
	}
	// The drawer draws the same facts.
	h.app.setFull(false)
	h.settle()
	h.wantTexts("the drawer", "At a glance", "2 of 3 CSI snapshots", "pod app/web-… not ready")
	h.app.setTab(tabSpec)
	h.settle()
	h.wantTexts("Spec & status", "Errors", "Warnings", "Storage Location", "default", "30 days")
}

func TestVeleroBackupNothing(t *testing.T) {
	a := New(nil, "test", func(func()) {})
	for name, c := range map[string]struct{ status, want, not string }{
		"rejected": {`{"phase":"FailedValidation","validationErrors":["no such location"]}`, "Nothing — Velero rejected it: no such location", "Kept until"},
		"restart":  {`{"phase":"Failed","failureReason":"boom"}`, "Nothing — it failed before it started: boom", "Kept until"},
		"started":  {`{"phase":"Failed","startTimestamp":"2026-12-01T00:00:00Z"}`, "Kept until", "Nothing"},
		"new":      {`{}`, "Not assigned yet", "Nothing"},
	} {
		d := &detailState{item: veleroBackupItem, namespace: "velero", name: "b", open: map[string]bool{}}
		d.read.Resource = vlObjObject(t, "Backup", "b", `{"spec":{},"status":`+c.status+`}`)
		got := pgHAText(a.veleroSummary(d, time.Now()))
		if !strings.Contains(got, c.want) || strings.Contains(got, c.not) {
			t.Errorf("%s: %s", name, got)
		}
		if strings.Contains(got, "restorable") {
			t.Errorf("%s promises a restore: %s", name, got)
		}
	}
}

func TestVeleroKeptUntil(t *testing.T) {
	now := time.Now()
	obj := vlObjObject(t, "Backup", "b", `{"spec":{"ttl":"720h0m0s"},"status":{"expiration":"2020-01-01T00:00:00Z"}}`)
	for want, s := range map[string]vel.ServerConfig{
		"Past its retention and eligible for garbage collection · retention 30 days":                                               {},
		"garbage collection is disabled (--restore-only or --disable-controllers=gc), so it is not deleted then":                   {GCDisabled: true},
		"Past its retention. The backup-deletion controller is disabled, so deletion requests remain pending. · retention 30 days": {DeletionDisabled: true},
	} {
		if got := pgHAText([]pgHABlock{{Rows: []pgHARow{vlObjKeptUntil(obj, s, now)}}}); !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
}

func TestVeleroRestoreOverview(t *testing.T) {
	h := vlObjHarness(t)
	h.vlObjPage(vlObjRestoreItem, "r1", tabOverview)
	h.wantTexts("the page", "app → ", "app-copy", "db", "as declared · unmapped namespaces keep their names", "4 warnings", "12 of 12 items processed",
		"b1", "Left as they are (Velero’s default)")
}

func TestVeleroScheduleOverviewAndRuns(t *testing.T) {
	h := vlObjHarness(t)
	h.vlObjPage(veleroScheduleItem, "nightly", tabOverview)
	h.wantTexts("the page", "Daily at 1:00", "Runs Velero keeps", "Each run kept for", "Recent runs")
	h.page(tabVeleroRuns)
	h.wantTexts("the runs", "nightly-20261218010000", "manual", "The bucket doesn’t exist", "expired", "not started", "40 / 44",
		"This schedule’s backups that Velero still keeps (by the velero.io/schedule-name label).")
	h.click("Failed 2")
	h.settle()
	h.wantNoTexts("the failed ones", "nightly-manual")
	h.click("Open Backup nightly-rejected")
	h.settle()
	if d := h.app.detail; d.name != "nightly-rejected" || d.item.Kind != "Backup" || !d.full {
		t.Errorf("the row opened %+v", d.name)
	}
}

func TestVeleroScheduleReadings(t *testing.T) {
	now := time.Now()
	ran := now.Add(-2 * time.Hour)
	line := func(s vel.ScheduleReading) string {
		return pgHAText([]pgHABlock{{Rows: []pgHARow{pgRow("", vlObjLastSuccess(s, now))}}})
	}
	ok := &vel.ScheduleRun{Name: "n-1", Phase: "Completed", Completed: &ran}
	for want, s := range map[string]vel.ScheduleReading{
		"Unknown — backups were not read": {Runs: vel.ScheduleRuns{Read: vel.RunsReadUnknown, NewestCompleted: ok}},
		"Never":                           {Runs: vel.ScheduleRuns{Read: vel.RunsReadFull}},
		"None kept":                       {LastSubmitted: &ran, Runs: vel.ScheduleRuns{Read: vel.RunsReadFull}},
		"the newest run since then failed": {Runs: vel.ScheduleRuns{Read: vel.RunsReadFull, NewestCompleted: ok,
			Newest: &vel.ScheduleRun{Name: "n-2", Phase: "PartiallyFailed"}}},
	} {
		if got := line(s); !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	for want, q := range map[string]loaded[velerosvc.RunsResponse]{
		"Loading…":        {},
		"Unknown":         {ok: true, data: velerosvc.RunsResponse{Coverage: integration.KindCoverage{State: "denied"}}},
		"None":            {ok: true, data: velerosvc.RunsResponse{Coverage: integration.KindCoverage{State: "full"}}},
		"At least 3 kept": {ok: true, data: velerosvc.RunsResponse{Coverage: integration.KindCoverage{State: "partial"}, Runs: vlObjRuns()}},
	} {
		if got := pgHAText([]pgHABlock{{Rows: []pgHARow{vlObjKept(&q, nil)}}}); !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
}

func TestVeleroLocationPage(t *testing.T) {
	h := vlObjHarness(t)
	h.vlObjPage(vlObjLocationItem, "dr", tabOverview)
	h.wantTexts("the page", "Unavailable", "The bucket doesn’t exist", "Read-only: Velero writes no backups here and deletes none",
		"900 backups · 2 completed · 1 expired", " · 897 failed or not finished", "None of them can be restored while the location is unavailable: Velero refuses a restore from it.")
	h.page(tabVeleroBackups)
	h.wantTexts("the backups", "to-dr-2", "manual", "900 · 2 completed · 1 expired · 1 failed among the newest 2", "The newest 2 of 900.")
	h.click("Failed 1 shown")
	h.settle()
	h.wantNoTexts("the failed ones", "to-dr-2")
	h.page(tabSpec)
	h.wantTexts("Spec & status", "Stored Here", "Last Validation", "Access Mode", "dr-bucket")
	if n := h.api.hits("/api/velero/backupstoragelocations/velero/dr/backups"); n != 1 {
		t.Errorf("the stored backups were read %d times", n)
	}
}

func TestVeleroContentsReadOnOpenAndOnRequest(t *testing.T) {
	h := vlObjHarness(t)
	const path = "/api/velero/restores/velero/r1/contents"
	h.answer("POST "+path, func(string) (int, any) {
		return http.StatusOK, map[string]any{"total": 3, "matched": 3, "namespaces": []any{"app", "db"}, "actions": map[string]any{"warned": 1, "created": 2}, "groups": []any{
			map[string]any{"kind": "v1/Pod", "count": 2, "matched": 2, "items": []any{map[string]any{"namespace": "app", "name": "web-1", "action": "warned"}, map[string]any{"namespace": "app", "name": "web-2", "action": "created"}}},
			map[string]any{"kind": "v1/Node", "count": 1, "matched": 1, "items": []any{map[string]any{"name": "n1"}}}}}
	})
	h.vlObjPage(vlObjRestoreItem, "r1", tabOverview)
	if n := len(h.postsOf(path)); n != 0 {
		t.Fatalf("read before its tab opened: %d", n)
	}
	h.page(tabVeleroContents)
	h.wantTexts("the contents", "3 items · 2 namespaces · 3 matching items", "v1/Pod", "web-1", "With warnings", "Created", "Cluster-scoped", "Not recorded", "2 total · 2 matching",
		"Velero records an item as failed when any warning or error was reported for it. This restore finished with no errors, so those items read With warnings. These counts are items; the restore’s warning count is Velero’s messages, and the Log counts log lines, so the three can differ.")
	for range 5 {
		h.tt.Frame()
		h.settle()
	}
	if n := len(h.postsOf(path)); n != 1 {
		t.Fatalf("%d requests, want the one of opening the tab", n)
	}
	h.click("Failed 0")
	h.settle()
	if n := len(h.postsOf(path)); n != 2 || h.app.detail.velero.contents.action != "failed" {
		t.Errorf("%d requests after a filter, action %q", n, h.app.detail.velero.contents.action)
	}
}

func TestVeleroLogTab(t *testing.T) {
	h := vlObjHarness(t)
	const path = "/api/velero/backups/velero/b1/log"
	h.answer("POST "+path, func(string) (int, any) {
		return http.StatusOK, map[string]any{"levels": []any{"error", "warning"}, "counts": map[string]any{"error": 2, "warning": 0, "info": 100, "debug": 0, "other": 0}, "matched": 2,
			"partial": true, "decodedBytes": 33554432, "limit": "32 MiB", "lines": []any{map[string]any{"number": 7, "level": "error", "text": "level=error msg=\"could not upload " + strings.Repeat("x", 300) + "\""},
				map[string]any{"number": 9, "level": "error", "text": "second"}}}
	})
	h.vlObjPage(veleroBackupItem, "b1", tabVeleroLog)
	h.wantTexts("the log", "Run log", "2 matching lines", "second", "Counts and search cover the first 32.00 MiB of decoded log (32 MiB). Later lines were not read.")
	v := &h.app.detail.velero.log
	if v.levels() != "auto" || v.selected() != "problems" {
		t.Errorf("first levels %q, shown as %q", v.levels(), v.selected())
	}
	h.click("Show all levels")
	h.settle()
	if n := len(h.postsOf(path)); n != 2 || v.levels() != "error,warning,info,debug,other" {
		t.Errorf("%d requests, levels %q", n, v.levels())
	}
	h.answer("POST "+path, func(string) (int, any) {
		return http.StatusNotFound, map[string]any{"error": "Velero has not stored a log for this run"}
	})
	h.click("Info ≥100")
	h.settle()
	h.wantTexts("the failure", "Velero has not stored a log for this run", "Retry")
	h.wantNoTexts("another filter's lines", "second")
}

func vlObjVolumeRoutes(h *harness, phase string) {
	h.answer("POST /api/velero/backups/velero/b1/volumes", func(string) (int, any) {
		return http.StatusOK, map[string]any{"total": 2, "finishedAtRead": true, "volumes": []any{
			map[string]any{"pvcName": "data", "pvcNamespace": "app", "pvName": "pv-1", "method": "CSISnapshot", "snapshotDataMoved": true, "preserveLocalSnapshot": false, "result": "succeeded",
				"csiSnapshotInfo": map[string]any{"snapshotHandle": "snap-1", "driver": "ebs.csi.aws.com", "size": 1073741824, "readyToUse": true}},
			map[string]any{"pvcName": "cache", "pvcNamespace": "app", "skipped": true, "skippedReason": "excluded by a policy"}}}
	})
	ops := []any{}
	for i := range 12 {
		ops = append(ops, map[string]any{"kind": "DataUpload", "name": fmt.Sprintf("b1-%02d", i), "pvc": "data", "pvcNamespace": "app", "phase": phase, "node": "node-a",
			"bytesDone": 1048576, "bytesTotal": 4194304, "longRunning": true, "nodeAgent": "notRunning", "started": vlObjAt(-20 * time.Minute)})
	}
	h.route("/api/velero/backups/velero/b1/volume-operations", map[string]any{"observedAt": vlObjAt(0), "runPhase": "PartiallyFailed",
		"coverage": map[string]any{"podVolumeBackups": map[string]any{"state": "denied"}, "dataUploads": map[string]any{"state": "full"}}, "operations": ops})
}

func TestVeleroVolumesTab(t *testing.T) {
	h := vlObjHarness(t)
	vlObjVolumeRoutes(h, "Completed")
	h.vlObjPage(veleroBackupItem, "b1", tabVeleroVolumes)
	h.wantTexts("the record", "2 recorded volumes", "PVC app/data", "CSI snapshot · Copy to the bucket (data mover)", "Local snapshot retained: No", "Succeeded", "Skipped", "excluded by a policy")
	h.wantTexts("the operations", "Current volume operations",
		"Pod volume backups: Access denied. No conclusion about this run’s volume method can be drawn from missing operations.")
	if !strings.Contains(h.allText(), "1 MB / 4 MB") {
		t.Errorf("no progress: %s", h.allText())
	}
	live := "/api/velero/backups/velero/b1/volume-operations"
	before := h.api.hits(live)
	h.app.detail.velero.due["volumes"] = time.Now().Add(-time.Second)
	h.tt.Frame()
	h.settle()
	if n := h.api.hits(live); n != before {
		t.Errorf("a settled run's operations were read again: %d, then %d", before, n)
	}
	if n := len(h.postsOf("/api/velero/backups/velero/b1/volumes")); n != 1 {
		t.Errorf("the record was read %d times", n)
	}
	h.click("Refresh operations")
	h.settle()
	if n := h.api.hits(live); n != before+1 {
		t.Errorf("refresh read the operations %d times", n-before)
	}
}

func TestVeleroVolumeNotes(t *testing.T) {
	full, denied := integration.KindCoverage{State: "full"}, integration.KindCoverage{State: "denied"}
	v := func(phase string, cov integration.KindCoverage, total int, final bool) *vlObjVolumesView {
		return &vlObjVolumesView{record: loaded[vlObjVolumes]{ok: true, data: vlObjVolumes{Total: total, FinishedAtRead: final}},
			live: loaded[velerosvc.VolumeOperationsResponse]{ok: true, data: velerosvc.VolumeOperationsResponse{ObservedAt: time.Now(), RunPhase: phase, Coverage: map[string]integration.KindCoverage{"dataUploads": cov}}}}
	}
	for name, c := range map[string]struct {
		v            *vlObjVolumesView
		record, none string
		unsettled    bool
	}{
		"in progress":        {v("InProgress", full, 1, false), "still in progress", "found yet for this run", true},
		"finished since":     {v("Completed", full, 1, false), "read before this run finished", "They may have been removed", false},
		"final":              {v("Completed", full, 1, true), "", "They may have been removed", false},
		"no volumes at all":  {v("Completed", full, 0, true), "", "", false},
		"unreadable objects": {v("Completed", denied, 0, true), "", "do not mean this run used none", false},
	} {
		record := vlObjRecordNotes(c.v)
		_, none := vlObjOpNotes(c.v)
		if !strings.Contains(record, c.record) || (c.record == "") != (record == "") {
			t.Errorf("%s: record note %q", name, record)
		}
		if !strings.Contains(none, c.none) || (c.none == "") != (none == "") {
			t.Errorf("%s: operations note %q", name, none)
		}
		if got := vlObjUnsettled(c.v.live.data); got != c.unsettled {
			t.Errorf("%s: unsettled = %v", name, got)
		}
	}
	groups := vlObjOpGroups([]velerosvc.VolumeOperation{{Phase: "Completed"}, {}, {Phase: "New"}, {Phase: "Failed"}, {Phase: "New"}})
	var got []string
	for _, g := range groups {
		got = append(got, fmt.Sprintf("%s %d", g.phase, len(g.rows)))
	}
	if strings.Join(got, "|") != "Failed 1|New 2|Completed 1|Not recorded 1" {
		t.Errorf("groups %q", got)
	}
}

func TestVeleroMessageFold(t *testing.T) {
	m := vlObjMessages{Errors: []vlObjMessage{{Scope: "app", Message: "pod app/a-1 is gone"}, {Scope: "app", Message: "pod app/a-2 is gone"}, {Scope: "app", Message: "quota reached"}, {Scope: "app", Message: "quota exceeded"}},
		Warnings: []vlObjMessage{{Scope: "app", Message: "pod app/a-3 is gone"}}}
	rows, _ := vlObjMessageFold(m)
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprintf("%s×%d", r.text, len(r.variants)))
	}
	// Different reasons stay apart, and a warning never joins errors.
	if strings.Join(got, "|") != "pod app/a-… is gone×2|quota reached×0|quota exceeded×0|pod app/a-3 is gone×0" {
		t.Errorf("rows %q", got)
	}
}

// Without a reading of Velero's own for the run, the page leads with Radar's
// issue, and the run's messages are what is wrong.
func TestVeleroMessagesInTheIssue(t *testing.T) {
	h := vlObjHarness(t)
	h.route("/api/issues/resource/Backup/velero/b1", []any{map[string]any{"id": "x1", "kind": "Backup", "group": veleroGroup, "namespace": "velero", "name": "b1",
		"severity": "warning", "reason": "BackupPartiallyFailed", "message": "2 errors"}})
	h.vlObjPage(veleroBackupItem, "b1", tabOverview)
	v := h.app.detail.facts.issues
	if len(v.data.Issues) != 1 || !h.app.veleroIssueMessages(v, v.data.Issues[0]) {
		t.Fatalf("the run's issue does not ask for its messages: %+v", v.data.Issues)
	}
	other := v.data.Issues[0]
	other.Reason = "RestoreFailed"
	if h.app.veleroIssueMessages(v, other) || h.app.veleroIssueMessages(newIssuesView(), v.data.Issues[0]) {
		t.Error("another issue, or another list of issues, offers this run's messages")
	}
}
