package nativeui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

const (
	vlOpsSchedule = "/api/velero/schedules/velero/nightly"
	vlOpsBackup   = "/api/velero/backups/velero/b1"
)

func vlOpsScheduleObject(version string, spec map[string]any) map[string]any {
	if spec == nil {
		spec = map[string]any{}
	}
	spec["schedule"] = "0 1 * * *"
	return map[string]any{"resource": map[string]any{"apiVersion": "velero.io/v1", "kind": "Schedule",
		"metadata": map[string]any{"name": "nightly", "namespace": "velero", "uid": "s-uid", "resourceVersion": version}, "spec": spec}}
}

func vlOpsBackupObject(uid, phase, location string) map[string]any {
	o := map[string]any{"apiVersion": "velero.io/v1", "kind": "Backup",
		"metadata": map[string]any{"name": "b1", "namespace": "velero", "uid": uid, "resourceVersion": "9"},
		"spec":     map[string]any{}, "status": map[string]any{"phase": phase}}
	if location != "" {
		o["spec"] = map[string]any{"storageLocation": location}
	}
	return map[string]any{"resource": o}
}

func vlOpsActivity() velerosvc.ScheduleActivityResponse {
	return velerosvc.ScheduleActivityResponse{Reading: vel.ScheduleReading{Namespace: "velero", Name: "nightly", State: vel.StateOnSchedule,
		Runs: vel.ScheduleRuns{Read: vel.RunsReadFull}, Location: vel.ScheduleLocation{Name: "default"}}}
}

// vlOpsHarness serves a running Velero server with nothing being deleted.
func vlOpsHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	w, one := veleroFixture(), int32(1)
	w.Installations[0].Server.Replicas, w.Installations[0].Server.ReadyReplicas = &one, &one
	h.route("/api/velero/workspace", w)
	h.route(vlOpsSchedule+"/activity", vlOpsActivity())
	h.route("/api/resources/schedules/velero/nightly", vlOpsScheduleObject("7", nil))
	h.route("/api/resources/backups/velero/b1", vlOpsBackupObject("b-uid", "Completed", "default"))
	h.route(vlOpsBackup+"/deletion", map[string]any{"state": "unknown"})
	h.route("/api/velero/runs/restores", map[string]any{"coverage": map[string]any{"state": "full"}, "runs": []any{}})
	h.answer("POST /api/gitops/write-evidence", func(string) (int, any) {
		return http.StatusOK, map[string]any{"manager": map[string]any{"state": "none"}, "paths": []any{}}
	})
	return h
}

func (h *harness) vlOpen(item KindItem, name string) {
	h.t.Helper()
	h.app.openDetail(item, "velero", name)
	h.settle()
}

func TestVeleroBackupNowSendsTheReviewedSchedule(t *testing.T) {
	h := vlOpsHarness(t)
	h.route("/api/resources/schedules/velero/nightly", vlOpsScheduleObject("7", map[string]any{"template": map[string]any{
		"includedNamespaces": []any{"app", "db"}, "excludedNamespaces": []any{"tmp"}, "ttl": "0s", "labelSelector": map[string]any{"matchLabels": map[string]any{"a": "b"}}}}))
	h.answer("POST "+vlOpsSchedule+"/backup", func(string) (int, any) {
		return http.StatusInternalServerError, map[string]any{"error": "could not create the backup"}
	})
	h.vlOpen(veleroScheduleItem, "nightly")
	h.click("Back up now")
	h.wantTexts("the confirmation", "Create a backup now with schedule nightly's settings.", "app, db, except tmp", "narrowed by resource or label filters",
		"default", "The Velero server’s default (30 days unless it was changed)", "The schedule's next run waits while this backup is queued or running.")
	dl := h.app.veleroOps.dl
	h.app.sendVeleroOp(dl, h.vlSays(dl))
	h.app.sendVeleroOp(dl, h.vlSays(dl))
	h.settle()
	h.wantTexts("no word from the server", "Radar could not tell whether the backup was created")
	if n := len(h.postsOf(vlOpsSchedule + "/backup")); n != 1 {
		t.Fatalf("%d writes before the user asked again", n)
	}
	h.answer("POST "+vlOpsSchedule+"/backup", func(string) (int, any) {
		return http.StatusOK, map[string]any{"namespace": "velero", "name": dl.backup}
	})
	h.app.sendVeleroOp(dl, h.vlSays(dl))
	h.settle()
	posts := h.postsOf(vlOpsSchedule + "/backup")
	if len(posts) != 2 || posts[0].body != posts[1].body {
		t.Fatalf("a retry is another request: %+v", posts)
	}
	b := h.written(vlOpsSchedule + "/backup")
	if name, _ := b["name"].(string); b["resourceVersion"] != "7" || len(name) != len("nightly-")+14 || len(b["submission"].(string)) < 8 {
		t.Errorf("body %v", b)
	}
	h.wantTexts("the result", "Backup "+dl.backup+" created", "Open")
	if h.app.veleroOps.dl != nil {
		t.Error("the confirmation is still open")
	}
	h.app.catalog = NewCatalog([]APIResource{{Group: veleroGroup, Version: "v1", Kind: "Backup", Name: "backups", Namespaced: true, IsCRD: true, Verbs: []string{"list"}}})
	h.tt.Advance(time.Second) // the toast slides in
	h.click("Open")
	if d := h.app.detail; d == nil || d.item.Kind != "Backup" || d.name != dl.backup {
		t.Errorf("Open did not open the backup: %+v", d)
	}
}

func (h *harness) vlSays(dl *vlOpDialog) vlOpSay { return h.app.vlOpSays(dl) }

func TestVeleroBackupNowRefusesAScheduleThatChangedWhileOpen(t *testing.T) {
	h := vlOpsHarness(t)
	h.vlOpen(veleroScheduleItem, "nightly")
	h.app.openVeleroOp(h.app.detail, vlOpBackup)
	h.settle()
	h.route("/api/resources/schedules/velero/nightly", vlOpsScheduleObject("8", map[string]any{"template": map[string]any{"includedNamespaces": []any{"other"}}}))
	h.app.loadDetail()
	h.settle()
	h.wantTexts("the open confirmation", "All namespaces", "This schedule changed while this was open. Close it and review the schedule again.")
	dl := h.app.veleroOps.dl
	h.app.sendVeleroOp(dl, h.vlSays(dl))
	h.settle()
	if len(h.postsOf(vlOpsSchedule+"/backup")) != 0 {
		t.Error("the changed schedule was backed up")
	}
}

func TestVeleroBackupBlocked(t *testing.T) {
	sched := func(name string) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": name, "resourceVersion": "1"}}
	}
	act := func(f func(*velerosvc.ScheduleActivityResponse)) *velerosvc.ScheduleActivityResponse {
		a := vlOpsActivity()
		f(&a)
		return &a
	}
	for name, tc := range map[string]struct {
		schedule map[string]any
		act      *velerosvc.ScheduleActivityResponse
		disabled bool
		want     string
	}{
		"fine":              {sched("a"), act(func(*velerosvc.ScheduleActivityResponse) {}), false, ""},
		"activity unread":   {sched("a"), nil, false, ""},
		"long name":         {sched(strings.Repeat("a", 64)), nil, false, "longer than 63 characters"},
		"restore only":      {sched("a"), nil, true, "backup controller disabled"},
		"server stopped":    {sched("a"), act(func(a *velerosvc.ScheduleActivityResponse) { a.ServerStopped = true }), false, "isn’t running"},
		"late, server down": {sched("a"), act(func(a *velerosvc.ScheduleActivityResponse) { a.Reading.Reason = vel.ReasonServerDown }), false, "isn’t running"},
		"read-only is a note": {sched("a"), act(func(a *velerosvc.ScheduleActivityResponse) {
			a.Reading.State, a.Reading.Reason = vel.StateCannotRun, vel.ReasonLocationReadOnly
		}), false, ""},
		"not loaded": {map[string]any{}, nil, false, "hasn’t loaded"},
	} {
		if got := vlOpBackupBlocked(tc.schedule, tc.act, tc.disabled); (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestVeleroTemplateSelection(t *testing.T) {
	for _, tc := range []struct {
		template map[string]any
		text     string
		narrowed bool
	}{
		{nil, "All namespaces", false},
		{map[string]any{"includedNamespaces": []any{"*"}, "includedResources": []any{"*"}}, "All namespaces", false},
		{map[string]any{"includedNamespaces": "wrong"}, "All namespaces", false},
		{map[string]any{"excludedResources": []any{"volumesnapshots.snapshot.storage.k8s.io"}}, "All namespaces", false},
		{map[string]any{"excludedResources": []any{"*"}}, "All namespaces", true},
		{map[string]any{"excludedClusterScopedResources": []any{"volumesnapshots.snapshot.storage.k8s.io"}}, "All namespaces", true},
		{map[string]any{"includedNamespaces": []any{"a"}, "orLabelSelectors": []any{map[string]any{"matchLabels": map[string]any{"a": "b"}}, map[string]any{}}}, "a", false},
	} {
		if text, narrowed := vlOpSelects(tc.template); text != tc.text || narrowed != tc.narrowed {
			t.Errorf("%v: %q %v", tc.template, text, narrowed)
		}
	}
}

func TestVeleroPauseIsBoundAndSaysWhatStops(t *testing.T) {
	h := vlOpsHarness(t)
	refuse := true
	h.answer("POST "+vlOpsSchedule+"/pause", func(string) (int, any) {
		if refuse {
			return http.StatusConflict, map[string]any{"error": "the schedule changed since you opened it; review it again"}
		}
		return http.StatusOK, map[string]any{"paused": true, "changed": true}
	})
	h.vlOpen(veleroScheduleItem, "nightly")
	h.click("Pause")
	h.wantTexts("the confirmation", "Pause nightly?", "Velero stops submitting this schedule’s runs until it is resumed.", "A run already started continues to the end.",
		"Back up now still creates a backup from this schedule while it is paused.")
	h.click("The API write")
	h.wantTexts("the write", "patch Schedule velero/nightly")
	h.click("Pause schedule")
	h.wantTexts("the refusal", "The action could not be completed", "the schedule changed since you opened it; review it again")
	refuse = false
	h.click("Pause schedule")
	b := h.written(vlOpsSchedule + "/pause")
	if skip, set := b["skipImmediately"]; b["resourceVersion"] != "7" || !set || skip != nil {
		t.Errorf("body %v", b)
	}
	h.wantTexts("the result", "Schedule nightly paused")
}

func TestVeleroResumeOffersToSkipTheDueRun(t *testing.T) {
	h := vlOpsHarness(t)
	h.route("/api/resources/schedules/velero/nightly", vlOpsScheduleObject("7", map[string]any{"paused": true}))
	act := vlOpsActivity()
	next := time.Now().Add(3*time.Hour + time.Minute)
	act.Resume = &velerosvc.ResumeChoices{Default: vel.ResumeOutlook{Outcome: vel.ResumeRunsNow, Due: true, Summary: "A run is due, and Velero submits it at once."},
		Skipping: &vel.ResumeOutlook{Outcome: vel.ResumeSkips, Summary: "Velero skips the run due now.", NextRun: &next, NextRunCertain: true}}
	h.route(vlOpsSchedule+"/activity", act)
	h.answer("POST "+vlOpsSchedule+"/resume", func(string) (int, any) {
		return http.StatusOK, map[string]any{"paused": false, "changed": false}
	})
	h.vlOpen(veleroScheduleItem, "nightly")
	h.click("Resume")
	h.wantTexts("the outlook", "A run is due, and Velero submits it at once.")
	h.click("Skip the run that’s due now")
	h.wantTexts("the skip", "Velero skips the run due now. Next run in 3h.")
	h.click("Resume schedule")
	if b := h.written(vlOpsSchedule + "/resume"); b["skipImmediately"] != true || b["resourceVersion"] != "7" {
		t.Errorf("body %v", b)
	}
	h.wantTexts("the result", "Schedule nightly was already running")
}

// A confirmation left open past the next run reads the outlook again before it
// can be confirmed.
func TestVeleroResumeReadsThePassedOutlookAgain(t *testing.T) {
	h := vlOpsHarness(t)
	h.route("/api/resources/schedules/velero/nightly", vlOpsScheduleObject("7", map[string]any{"paused": true}))
	act, next := vlOpsActivity(), time.Now().Add(1500*time.Millisecond)
	act.Resume = &velerosvc.ResumeChoices{Default: vel.ResumeOutlook{Outcome: vel.ResumeWaits, Summary: "No run is due.", NextRun: &next, NextRunCertain: true}}
	h.route(vlOpsSchedule+"/activity", act)
	h.vlOpen(veleroScheduleItem, "nightly")
	h.app.openVeleroOp(h.app.detail, vlOpResume)
	h.settle()
	dl := h.app.veleroOps.dl
	h.wantTexts("the outlook", "No run is due. Next run in 1s.")
	h.api.mu.Lock()
	delete(h.api.routes, vlOpsSchedule+"/activity")
	h.api.mu.Unlock()
	act.Resume = &velerosvc.ResumeChoices{Default: vel.ResumeOutlook{Outcome: vel.ResumeRunsNow, Due: true, Summary: "A run is due."}}
	h.route(vlOpsSchedule+"/activity", act)
	time.Sleep(time.Until(next) + 50*time.Millisecond)
	h.tt.Frame()
	if dl.ready(h.vlSays(dl)) {
		t.Error("the passed outlook can be confirmed")
	}
	h.settle()
	h.wantTexts("the new outlook", "A run is due.")
	if !dl.ready(h.vlSays(dl)) {
		t.Error("the new outlook cannot be confirmed")
	}
}

func TestVeleroPauseAsksBeforeAWriteGitOpsReverts(t *testing.T) {
	h := vlOpsHarness(t)
	app := map[string]any{"kind": "Application", "group": "argoproj.io", "namespace": "argocd", "name": "velero"}
	h.answer("POST /api/gitops/write-evidence", func(string) (int, any) {
		return http.StatusOK, map[string]any{
			"manager": map[string]any{"state": "agree", "lead": app, "direct": map[string]any{"recorders": []any{app}}},
			"policy":  map[string]any{"tool": "argocd", "auto": true, "selfHeal": true},
			"paths":   []any{map[string]any{"path": "spec.paused", "lastApplied": "present"}, map[string]any{"path": "spec.skipImmediately", "lastApplied": "absent"}}}
	})
	h.vlOpen(veleroScheduleItem, "nightly")
	h.click("Pause")
	h.wantTexts("the warning", "Argo CD Application argocd/velero will revert this change.")
	h.click("Pause schedule")
	if len(h.postsOf(vlOpsSchedule+"/pause")) != 0 {
		t.Fatal("sent before it was acknowledged")
	}
	h.click("I understand Argo CD will revert this.")
	h.click("Pause schedule")
	if len(h.postsOf(vlOpsSchedule+"/pause")) != 1 {
		t.Fatal("not sent after it was acknowledged")
	}
	if b := h.written("/api/gitops/write-evidence"); b["group"] != veleroGroup || b["kind"] != "Schedule" {
		t.Errorf("evidence asked for %v", b)
	}
}

func TestVeleroBackupDeletePath(t *testing.T) {
	obj := func(phase, location string, meta map[string]any) map[string]any {
		m := map[string]any{"name": "b1"}
		for k, v := range meta {
			m[k] = v
		}
		return map[string]any{"metadata": m, "spec": map[string]any{"storageLocation": location}, "status": map[string]any{"phase": phase}}
	}
	gone := func(string) bool { return true }
	there := func(string) bool { return false }
	for name, tc := range map[string]struct {
		backup   map[string]any
		requests vlOpRequests
		missing  func(string) bool
		want     vlOpDeletePath
	}{
		"never started":            {obj("", "", nil), vlOpRequestNone, there, vlOpPathUnstored},
		"new":                      {obj("New", "", nil), vlOpRequestNone, there, vlOpPathUnstored},
		"new with a location":      {obj("New", "default", nil), vlOpRequestNone, there, vlOpPathRequest},
		"queued":                   {obj("Queued", "", nil), vlOpRequestNone, there, vlOpPathRequest},
		"rejected, location gone":  {obj("FailedValidation", "gone", nil), vlOpRequestNone, gone, vlOpPathRejected},
		"rejected, location there": {obj("FailedValidation", "default", nil), vlOpRequestNone, there, vlOpPathRequest},
		"completed":                {obj("Completed", "default", nil), vlOpRequestUnknown, gone, vlOpPathRequest},
		"requests unread":          {obj("New", "", nil), vlOpRequestUnknown, there, vlOpPathPending},
		"request open":             {obj("New", "", nil), vlOpRequestOpen, there, vlOpPathRequest},
		"held by a finalizer":      {obj("New", "", map[string]any{"finalizers": []any{"x"}}), vlOpRequestNone, there, vlOpPathRequest},
		"being deleted":            {obj("New", "", map[string]any{"deletionTimestamp": "2026-11-19T00:00:00Z"}), vlOpRequestNone, there, vlOpPathRequest},
		"not loaded":               {nil, vlOpRequestNone, there, vlOpPathPending},
	} {
		if got := vlOpPathOf(tc.backup, tc.requests, tc.missing); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestVeleroDeleteRefusals(t *testing.T) {
	ok := &vel.LocationReading{Phase: "Available"}
	for _, tc := range []struct {
		phase, location   string
		loc               *vel.LocationReading
		stopped, disabled bool
		want              string
	}{
		{"Completed", "default", ok, false, false, ""},
		{"Completed", "default", nil, false, false, ""},
		{"InProgress", "default", ok, false, false, "still running (InProgress)"},
		{"Completed", "default", ok, true, false, "isn’t running"},
		{"Completed", "default", ok, false, true, "backup-deletion controller disabled"},
		{"Completed", "", nil, false, false, "no storage location yet"},
		{"Completed", "default", &vel.LocationReading{Phase: "Available", AccessMode: "ReadOnly"}, false, false, "is read-only"},
		{"Completed", "default", &vel.LocationReading{}, false, false, "is not available"},
	} {
		b, _ := vlOpsBackupObject("u", tc.phase, tc.location)["resource"].(map[string]any)
		if got := vlOpDeleteRefusal(b, tc.loc, tc.stopped, tc.disabled); (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}

func TestVeleroDeleteBackupIsTypedBoundAndFollowed(t *testing.T) {
	h := vlOpsHarness(t)
	h.route("/api/velero/runs/restores", velerosvc.RunsResponse{Runs: []velerosvc.RunRow{{Name: "r1", Phase: "InProgress"}, {Name: "r2", Phase: "Completed"}}})
	h.answer("POST "+vlOpsBackup+"/delete", func(string) (int, any) { return http.StatusOK, map[string]any{"request": "b1-x7k2p"} })
	h.vlOpen(veleroBackupItem, "b1")
	if got := strings.Join(actionVerbs(h.app.detail), ","); got != "Edit YAML" {
		t.Errorf("the menu offers %q", got)
	}
	h.click("Delete backup")
	h.wantTexts("the confirmation", "Delete backup b1?", "Type b1 to confirm",
		"Velero deletes this backup: its files in storage location default, its volume snapshots and uploaded volume data, and the restores made from it. Then the Backup itself is removed. This can’t be undone.",
		"Restore r1 is still restoring from this backup. Deleting it removes the data it reads, so it may fail.",
		"Radar couldn’t check every restore of this backup, so one may still be reading from it.")
	dl := h.app.veleroOps.dl
	if dl.ready(h.vlSays(dl)) {
		t.Fatal("ready before the name is typed")
	}
	dl.typed = "b1"
	h.route(vlOpsBackup+"/deletion", map[string]any{"state": "inProgress", "request": "b1-x7k2p"})
	h.app.sendVeleroOp(dl, h.vlSays(dl))
	h.settle()
	if b := h.written(vlOpsBackup + "/delete"); b["uid"] != "b-uid" {
		t.Errorf("body %v", b)
	}
	h.wantTexts("the header", "Deleting…")
	h.wantNoTexts("the header", "Delete backup")
	refused := map[string]any{"state": "refused", "request": "b1-x7k2p", "created": time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
		"errors": []string{`cannot delete backup because backup storage location default is currently in read-only mode`}}
	h.route(vlOpsBackup+"/deletion", refused)
	time.Sleep(vlOpFollow)
	h.tt.Frame()
	h.settle()
	h.wantTexts("the outcome", "Velero refused to delete backup b1", "Delete backup")
	row, ok := h.app.vlOpDeletionRow(h.app.detail)
	if text := pgHAText([]pgHABlock{{Rows: []pgHARow{row}}}); !ok || !strings.Contains(text, "Deletion: Refused 2m ago — at the time, storage location default was read-only; nothing was deleted") {
		t.Errorf("row %q", text)
	}
	h.vlOpen(veleroScheduleItem, "nightly")
	h.vlOpen(veleroBackupItem, "b1")
	if n := len(h.postsOf(vlOpsBackup + "/delete")); n != 1 || h.app.veleroOps.toast != nil {
		t.Errorf("%d requests, announced again %v", n, h.app.veleroOps.toast)
	}
}

func TestVeleroDeleteWithoutAnAnswerIsNotSentAgain(t *testing.T) {
	h := vlOpsHarness(t)
	h.answer("POST "+vlOpsBackup+"/delete", func(string) (int, any) {
		return http.StatusServiceUnavailable, map[string]any{"error": "upstream reset"}
	})
	h.vlOpen(veleroBackupItem, "b1")
	h.click("Delete backup")
	dl := h.app.veleroOps.dl
	dl.typed = "b1"
	for range 3 {
		h.app.sendVeleroOp(dl, h.vlSays(dl))
		h.settle()
	}
	if n := len(h.postsOf(vlOpsBackup + "/delete")); n != 1 {
		t.Fatalf("%d requests", n)
	}
	h.wantTexts("the answer", "upstream reset", "Velero may already have been asked to delete this backup. Open Delete backup again to retry: it sends the same request, never a second one.")
}

func TestVeleroDeleteRefusesARecreatedBackup(t *testing.T) {
	h := vlOpsHarness(t)
	h.vlOpen(veleroBackupItem, "b1")
	h.click("Delete backup")
	dl := h.app.veleroOps.dl
	dl.typed = "b1"
	h.route("/api/resources/backups/velero/b1", vlOpsBackupObject("other", "Completed", "default"))
	h.app.loadDetail()
	h.settle()
	h.wantTexts("the confirmation", "This backup was recreated under the same name while this was open. Close it and review the backup again.")
	h.app.sendVeleroOp(dl, h.vlSays(dl))
	h.settle()
	if len(h.postsOf(vlOpsBackup+"/delete")) != 0 {
		t.Error("sent")
	}
}

func TestVeleroDeletionFoundOnOpening(t *testing.T) {
	for name, tc := range map[string]struct {
		phase    string
		deletion map[string]any
		want, no []string
	}{
		"waiting for a stopped server": {"Completed", map[string]any{"state": "waiting", "request": "r", "serverStopped": true}, []string{"Waiting for Velero"}, []string{"Delete backup"}},
		"settled":                      {"Completed", map[string]any{"state": "failed", "request": "r", "errors": []string{"boom"}}, []string{"Delete backup"}, []string{"Deleting backup b1 failed"}},
		"marked Deleting, no request":  {"Deleting", map[string]any{"state": "unknown"}, []string{"Delete backup"}, []string{"Deleting…"}},
		"never stored":                 {"New", map[string]any{"state": "unknown"}, []string{"Delete object"}, []string{"Delete backup"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := vlOpsHarness(t)
			h.route("/api/resources/backups/velero/b1", vlOpsBackupObject("b-uid", tc.phase, cond(tc.phase == "New", "", "default")))
			h.route(vlOpsBackup+"/deletion", tc.deletion)
			h.vlOpen(veleroBackupItem, "b1")
			h.wantTexts("the header", tc.want...)
			h.wantNoTexts("the header", tc.no...)
		})
	}
}

func TestVeleroUnreadableDeletionOffersNoDelete(t *testing.T) {
	h := vlOpsHarness(t)
	h.api.mu.Lock()
	delete(h.api.routes, vlOpsBackup+"/deletion")
	h.api.mu.Unlock()
	h.vlOpen(veleroBackupItem, "b1")
	h.wantTexts("the header", "Deletion status unreadable")
	h.wantNoTexts("the header", "Delete backup", "Delete object")
	h.app.chooseAction(actDelete)
	h.settle()
	if h.app.dlg != nil || h.app.veleroOps.dl != nil {
		t.Error("a delete was offered")
	}
}

func TestVeleroDeleteObjectIsBoundAndNeverRebound(t *testing.T) {
	h := vlOpsHarness(t)
	h.route("/api/resources/backups/velero/b1", vlOpsBackupObject("b-uid", "New", ""))
	h.answer("DELETE /api/resources/backups/velero/b1", func(string) (int, any) {
		return http.StatusConflict, map[string]any{"error": "the object changed since you reviewed it"}
	})
	h.vlOpen(veleroBackupItem, "b1")
	h.click("Delete object")
	h.wantTexts("the confirmation", "Deletes the Backup object. Nothing of it is in storage.", "Nothing of this backup is in storage",
		"Velero never started this backup and gave it no storage location, so it won’t act on a deletion request for it.")
	h.wantNoTexts("the confirmation", "Force delete (strips finalizers and bypasses grace period)")
	dl := h.app.dlg
	if dl.uid != "b-uid" || dl.version != "9" || dl.force {
		t.Fatalf("bound to %+v", dl)
	}
	h.route("/api/resources/backups/velero/b1", vlOpsBackupObject("b-uid", "InProgress", "default"))
	h.app.runAction(dl)
	h.settle()
	sent := h.deletesOf("/api/resources/backups/velero/b1")
	if len(sent) != 1 || sent[0].query.Get("uid") != "b-uid" || sent[0].query.Get("resourceVersion") != "9" || sent[0].query.Get("force") == "true" {
		t.Fatalf("sent %+v", sent)
	}
	h.wantTexts("the refusal", "the object changed since you reviewed it")
	if h.app.dialogReady(dl) || dl.version != "9" {
		t.Error("a refused delete can be sent again")
	}
}

func TestVeleroBackupListHasNoBulkDelete(t *testing.T) {
	if bulkOffers(veleroBackupItem, bulkDelete) {
		t.Error("backups can be deleted in bulk")
	}
}
