package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

func veleroFixture() velerosvc.WorkspaceResponse {
	zero := int32(0)
	ago := func(d time.Duration) *time.Time { t := time.Now().Add(-d); return &t }
	full := integration.KindCoverage{State: "full"}
	return velerosvc.WorkspaceResponse{
		ObservedAt: time.Now(), Installed: true, Context: "kind-demo",
		Coverage: map[string]integration.KindCoverage{"schedules": full, "backups": full, "restores": full,
			"backupStorageLocations": full, "backupRepositories": full},
		Installations: []velerosvc.Installation{{Namespace: "velero",
			Server: vel.ServerConfig{Source: vel.ServerFromDeployment, Deployment: "velero", Replicas: &zero, ReadyReplicas: &zero}}},
		Schedules: []vel.ScheduleReading{
			{Namespace: "velero", Name: "nightly", Cron: "0 1 * * *", Zone: vel.Zone{Name: "UTC", Source: "serverDefault"},
				State: vel.StateLate, Reason: vel.ReasonServerDown, Attention: true, LastSubmitted: ago(30 * time.Hour), MissedRuns: 2,
				Runs:     vel.ScheduleRuns{Read: vel.RunsReadFull, Kept: 1, NewestCompleted: &vel.ScheduleRun{Name: "nightly-1", Completed: ago(30 * time.Hour)}},
				Location: vel.ScheduleLocation{Name: "default"}, TTL: "720h0m0s"},
			{Namespace: "velero", Name: "too-long", Cron: "@every 2m", State: vel.StateCannotRun, Reason: vel.ReasonNameTooLong, Attention: true,
				Runs: vel.ScheduleRuns{Read: vel.RunsReadFull}, Location: vel.ScheduleLocation{Name: "default"}},
			{Namespace: "velero", Name: "paused", Cron: "@daily", State: vel.StatePaused, Runs: vel.ScheduleRuns{Read: vel.RunsReadFull}},
		},
		Locations: []vel.LocationReading{
			{Namespace: "velero", Name: "default", Phase: "Available", Provider: "aws", Bucket: "radar", Default: true,
				LastValidation: ago(2 * time.Hour), Frequency: &vel.ValidationFrequency{Seconds: 60, Source: "server"},
				ValidationOverdue: true, Attention: true, Reason: vel.ReasonServerDown, Backups: &vel.LocationBackups{Targeting: 3, CompletedNotExpired: 1}},
			{Namespace: "velero", Name: "dr", Phase: "Unavailable", Message: `rpc error: NoSuchBucket: the bucket does not exist`},
		},
		Issues: []velerosvc.Issue{
			{ID: "i1", Severity: issuesapi.SeverityCritical, Category: "backup_target_unavailable", Kind: "BackupStorageLocation", Group: "velero.io",
				Namespace: "velero", Name: "dr", Reason: "BackupStorageLocationUnavailable", Message: `rpc error: NoSuchBucket: the bucket does not exist`,
				Affected: []issuesapi.Ref{{Kind: "Backup", Group: "velero.io", Name: "to-dr"}}},
			{ID: "i2", Severity: issuesapi.SeverityCritical, Category: "backup_failed", Kind: "Backup", Group: "velero.io",
				Namespace: "velero", Name: "b-failed", Reason: "BackupFailed", Message: "found a backup with status \"InProgress\" during the server starting"},
		},
		IssueTotals: map[string]int{"velero": 52},
	}
}

func (f *fakeAPI) serveVelero(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/api/resources/schedules/velero/nightly":
		write(map[string]any{"resource": map[string]any{"apiVersion": "velero.io/v1", "kind": "Schedule",
			"metadata": map[string]any{"name": "nightly", "namespace": "velero", "uid": "s-uid", "resourceVersion": "7"},
			"spec":     map[string]any{"schedule": "0 1 * * *", "paused": f.veleroPaused}}})
	case "/api/resources/backups/velero/b-failed":
		write(map[string]any{"resource": map[string]any{"apiVersion": "velero.io/v1", "kind": "Backup",
			"metadata": map[string]any{"name": "b-failed", "namespace": "velero", "uid": "b-uid", "resourceVersion": "9"},
			"status":   map[string]any{"phase": "Failed"}}})
	case "/api/velero/schedules/velero/nightly/activity":
		act := velerosvc.ScheduleActivityResponse{Reading: veleroFixture().Schedules[0]}
		if f.veleroPaused {
			act.Resume = &velerosvc.ResumeChoices{
				Default:  vel.ResumeOutlook{Outcome: vel.ResumeRunsNow, Due: true, Summary: "A run is due, and Velero submits it at once."},
				Skipping: &vel.ResumeOutlook{Outcome: vel.ResumeSkips, Due: true, Summary: "Velero skips the run due now and waits for the next one."},
			}
		}
		write(act)
	case "/api/velero/schedules/velero/nightly/backup":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		write(map[string]string{"namespace": "velero", "name": body["name"]})
	case "/api/velero/schedules/velero/nightly/pause", "/api/velero/schedules/velero/nightly/resume":
		f.veleroPaused = strings.HasSuffix(r.URL.Path, "/pause")
		write(map[string]any{"paused": f.veleroPaused, "changed": true})
	case "/api/velero/backups/velero/b-failed/delete":
		write(map[string]string{"request": "b-failed-x7k2p"})
	case "/api/velero/workspace":
		write(veleroFixture())
	case "/api/velero/runs/backups":
		write(velerosvc.RunsResponse{Coverage: integration.KindCoverage{State: "full"}, Total: 2, Runs: []velerosvc.RunRow{
			{Namespace: "velero", Name: "b-failed", UID: "u1", Phase: "Failed", Reason: "found a backup with status \"InProgress\" during the server starting", Created: "2026-12-13T01:00:00Z"},
			{Namespace: "velero", Name: "nightly-1", UID: "u2", Phase: "Completed", Schedule: "nightly", Created: "2026-12-13T01:00:00Z", Errors: 0, Warnings: 2},
		}})
	case "/api/velero/runs/restores":
		inc := []string{"app"}
		write(velerosvc.RunsResponse{Coverage: integration.KindCoverage{State: "full"}, Total: 1, Runs: []velerosvc.RunRow{
			{Namespace: "velero", Name: "r1", UID: "r1", Phase: "Completed", BackupName: "nightly-1", IncludedNamespaces: &inc,
				NamespaceMapping: map[string]string{"app": "app-restored"}},
		}})
	default:
		http.NotFound(w, r)
	}
}

func TestVeleroAttentionFoldsIntoTheStoppedServer(t *testing.T) {
	d := veleroFixture()
	got := veleroAttention(d, "velero")
	var titles []string
	for _, p := range got {
		titles = append(titles, p.Title)
	}
	want := []string{"Velero server not running", "Cannot run", "Backup target unavailable", "Backup failed"}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Fatalf("rows %q, want %q", titles, want)
	}
	if !strings.Contains(got[0].Detail, "1 schedule has missed runs: nightly") {
		t.Errorf("the stopped server does not name the schedule it leaves late: %q", got[0].Detail)
	}
	if got[2].Detail != "The bucket doesn’t exist." || got[2].Raw == "" || got[2].NextStep != "" {
		t.Errorf("unavailable location read as %+v", got[2])
	}
	if len(got[2].Related) != 1 || got[2].Related[0].Namespace != "velero" || got[2].Related[0].Name != "to-dr" {
		t.Errorf("the runs the location rejected: %+v", got[2].Related)
	}
	if !strings.HasPrefix(got[3].Detail, "Velero restarted while this backup ran") {
		t.Errorf("restart reason: %q", got[3].Detail)
	}
	if n := veleroCapped(d, "velero"); n != 50 {
		t.Errorf("capped = %d, want 50", n)
	}
}

func TestVeleroBackupsDisabledFoldsHeldSchedules(t *testing.T) {
	d := veleroFixture()
	one := int32(1)
	d.Installations[0].Server.Replicas, d.Installations[0].Server.ReadyReplicas = &one, &one
	d.Installations[0].Server.BackupsDisabled = true
	d.Schedules[0].State, d.Schedules[0].Reason = vel.StateHeld, ""
	got := veleroAttention(d, "")
	if got[0].Title != "Velero backups disabled" || !strings.Contains(got[0].Detail, "2 schedules, nightly and too-long back up nothing.") {
		t.Fatalf("first row %+v", got[0])
	}
	for _, p := range got {
		if p.Subject.Name == "nightly" {
			t.Errorf("a schedule held by disabled backups has its own row: %+v", p)
		}
	}
}

func TestCadenceText(t *testing.T) {
	for cron, want := range map[string]string{
		"@daily":              "Daily at midnight",
		"@every 2m":           "Every 2m",
		"*/15 * * * *":        "Every 15 minutes",
		"5 * * * *":           "Every hour at :05",
		"0 */6 * * *":         "Every 6 hours",
		"0 1 * * *":           "Daily at 1:00",
		"30 2 * * 0":          "Weekly on Sunday at 2:30",
		"0 3 1 * *":           "",
		"CRON_TZ=UTC 0 1 * *": "",
		"0 1 * * 1-5":         "Weekdays at 1:00",
		"0 0 31 2 *":          "",
	} {
		if got := cadenceText(cron); got != want {
			t.Errorf("cadenceText(%q) = %q, want %q", cron, got, want)
		}
	}
	if got := cadenceText("TZ=Asia/Taipei 0 1 * * *"); got != "Daily at 1:00" {
		t.Errorf("a cron naming its zone: %q", got)
	}
}

func TestVeleroSmallReadings(t *testing.T) {
	for ttl, want := range map[string]string{"": "Server default", "720h0m0s": "30 days", "36h0m0s": "36 hours", "90m": "90m"} {
		if got := retentionText(ttl); got != want {
			t.Errorf("retentionText(%q) = %q, want %q", ttl, got, want)
		}
	}
	inc := []string{"app", "db"}
	r := velerosvc.RunRow{IncludedNamespaces: &inc, NamespaceMapping: map[string]string{"app": "app-2"}}
	if got := restoredInto(r); got != "app → app-2, db" {
		t.Errorf("restoredInto = %q", got)
	}
	if got := restoredInto(velerosvc.RunRow{Phase: "FailedValidation"}); got != "Nothing — rejected" {
		t.Errorf("a rejected restore: %q", got)
	}
	if got := restoredInto(velerosvc.RunRow{}); got != "Every namespace in the backup" {
		t.Errorf("an unselective restore: %q", got)
	}
	s := vel.ScheduleReading{State: vel.StateOnSchedule, Zone: vel.Zone{Source: "serverDefault"},
		Runs: vel.ScheduleRuns{Newest: &vel.ScheduleRun{Name: "n-1", Phase: "PartiallyFailed"}}}
	if label, tone, _ := scheduleBadge(s); label != "Last run failed" || tone != ToneDegraded {
		t.Errorf("badge %q %v", label, tone)
	}
	s.Runs.Newest.Phase, s.Zone.Source = "Completed", "inferred"
	if label, tone, _ := scheduleBadge(s); label != "On schedule" || tone != ToneNeutral {
		t.Errorf("an unconfirmed zone reads %q %v", label, tone)
	}
	if got := newestSuccessText(vel.ScheduleReading{Runs: vel.ScheduleRuns{Read: vel.RunsReadFull}}); got != "Never" {
		t.Errorf("a schedule that never ran: %q", got)
	}
	last := time.Now()
	if got := newestSuccessText(vel.ScheduleReading{LastSubmitted: &last, Runs: vel.ScheduleRuns{Read: vel.RunsReadFull}}); got != "None kept" {
		t.Errorf("a schedule whose runs expired: %q", got)
	}
	if got := newestSuccessText(vel.ScheduleReading{Runs: vel.ScheduleRuns{Read: vel.RunsReadUnknown}}); !strings.HasPrefix(got, "Unknown") {
		t.Errorf("unread backups: %q", got)
	}
}

func TestVeleroPageOnlyWhereVeleroIsServed(t *testing.T) {
	h := newHarness(t)
	if h.tt.HasText("Velero") {
		t.Fatal("the Velero page is offered on a cluster without Velero")
	}
	h.api.mu.Lock()
	h.api.velero = true
	h.api.mu.Unlock()
	h.app.refreshCluster()
	h.settle()
	if !h.tt.HasText("Velero") {
		t.Fatalf("no Velero page; texts %q", h.tt.Texts())
	}
}

func TestVeleroOverviewAndRunLists(t *testing.T) {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.velero = true
	h.api.mu.Unlock()
	h.app.refreshCluster()
	h.settle()
	if err := h.tt.Click("Backup & restore Velero"); err != nil {
		t.Fatal(err)
	}
	h.until("the workspace", func() bool { return h.app.velero.loaded })
	h.settle()
	for _, want := range []string{"Needs attention", "Velero server not running", "not running", "1 of 2 locations available",
		"Backup target unavailable", "The bucket doesn’t exist.", "Showing 2 of 52 issues in velero, the newest.",
		"nightly", "30 days"} {
		if !h.tt.HasText(want) {
			t.Errorf("Overview missing %q; texts %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("Validation overdue") {
		t.Error("a location the stopped server left unvalidated has its own row")
	}

	if err := h.tt.Click("Backups"); err != nil {
		t.Fatal(err)
	}
	h.until("the backups", func() bool { return h.app.velero.runs[0].loaded })
	h.settle()
	for _, want := range []string{"b-failed", "Velero restarted while this backup ran, so it was marked Failed", "On demand", "nightly-1", "schedule nightly", "Failed"} {
		if !h.tt.HasText(want) {
			t.Errorf("Backups missing %q; texts %q", want, h.tt.Texts())
		}
	}
	if err := h.tt.Click("Failed 1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.tt.HasText("nightly-1") {
		t.Error("the Failed segment still lists a completed backup")
	}
	if err := h.tt.Click("b-failed"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.item.Kind != "Backup" || h.app.detail.item.Group != "velero.io" || h.app.detail.name != "b-failed" {
		t.Fatalf("the backup did not open: %+v", h.app.detail)
	}

	h.app.closeDetail()
	h.settle()
	if err := h.tt.Click("Restores"); err != nil {
		t.Fatal(err)
	}
	h.until("the restores", func() bool { return h.app.velero.runs[1].loaded })
	h.settle()
	for _, want := range []string{"r1", "nightly-1", "app → app-restored"} {
		if !h.tt.HasText(want) {
			t.Errorf("Restores missing %q; texts %q", want, h.tt.Texts())
		}
	}
	// The open backup read its own restores as well.
	if got := h.api.hits("/api/velero/runs/restores"); got != 2 {
		t.Errorf("restores read %d times", got)
	}
}

var (
	veleroScheduleItem = KindItem{Resource: "schedules", Kind: "Schedule", Group: "velero.io", Version: "v1", Label: "Schedules", CRD: true}
	veleroBackupItem   = KindItem{Resource: "backups", Kind: "Backup", Group: "velero.io", Version: "v1", Label: "Backups", CRD: true}
)

func actionVerbs(d *detailState) []string {
	var out []string
	for _, a := range actionsFor(d) {
		out = append(out, a.Label)
	}
	return out
}
