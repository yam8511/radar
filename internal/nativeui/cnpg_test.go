package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func cnpgCluster(name string, status map[string]any, spec map[string]any, annotations map[string]any) map[string]any {
	if spec == nil {
		spec = map[string]any{}
	}
	spec["instances"] = int64(2)
	meta := map[string]any{"name": name, "namespace": "pg", "uid": name + "-uid", "creationTimestamp": "2026-12-01T00:00:00Z", "resourceVersion": "5"}
	if annotations != nil {
		meta["annotations"] = annotations
	}
	return map[string]any{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Cluster", "metadata": meta, "spec": spec, "status": status}
}

func cnpgPod(name, cluster, role string, ready bool) map[string]any {
	st := map[bool]string{true: "True", false: "False"}[ready]
	return map[string]any{"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": name, "namespace": "pg", "labels": map[string]any{"cnpg.io/cluster": cluster, "cnpg.io/instanceRole": role}},
		"status":   map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": st}}}}
}

func cnpgFixture() cnpgWorkspace {
	full := integration.KindCoverage{State: "full"}
	healthy := map[string]any{"phase": "Cluster in healthy state", "readyInstances": int64(2), "currentPrimary": "pg-healthy-1",
		"conditions": []any{map[string]any{"type": "Ready", "status": "True"}, map[string]any{"type": "ContinuousArchiving", "status": "True"}}}
	walFailing := map[string]any{"phase": "Cluster in healthy state", "readyInstances": int64(2), "currentPrimary": "pg-wal-1",
		"conditions": []any{map[string]any{"type": "ContinuousArchiving", "status": "False", "message": "unexpected failure invoking barman-cloud-wal-archive", "lastTransitionTime": "2026-12-10T00:00:00Z"}}}
	stale := map[string]any{"phase": "Cluster in healthy state", "readyInstances": int64(2), "currentPrimary": "pg-stale-1"}
	return cnpgWorkspace{
		Coverage: map[string]integration.KindCoverage{"clusters": full, "pods": full, "backups": full, "scheduledBackups": full, "poolers": full,
			"databases": full, "publications": full, "subscriptions": full, "databaseRoles": {State: "notInstalled"}, "objectStores": full,
			"imageCatalogs": full, "clusterImageCatalogs": full},
		Objects: map[string][]map[string]any{
			"clusters": {
				cnpgCluster("pg-healthy", healthy, nil, nil),
				cnpgCluster("pg-wal", walFailing, map[string]any{"backup": map[string]any{"barmanObjectStore": map[string]any{"destinationPath": "s3://broken"}}}, nil),
				cnpgCluster("pg-stale", stale, nil, nil),
			},
			"pods": {
				cnpgPod("pg-healthy-1", "pg-healthy", "primary", true), cnpgPod("pg-healthy-2", "pg-healthy", "replica", true),
				cnpgPod("pg-wal-1", "pg-wal", "primary", true), cnpgPod("pg-wal-2", "pg-wal", "replica", true),
				cnpgPod("pg-stale-1", "pg-stale", "primary", true), cnpgPod("pg-stale-2", "pg-stale", "replica", false),
			},
			"backups": {
				{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Backup", "metadata": map[string]any{"name": "pg-wal-a", "namespace": "pg", "creationTimestamp": "2026-12-11T00:00:00Z"},
					"spec": map[string]any{"cluster": map[string]any{"name": "pg-wal"}}, "status": map[string]any{"phase": "failed", "error": "no space", "startedAt": "2026-12-11T00:00:00Z"}},
				{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Backup", "metadata": map[string]any{"name": "pg-wal-b", "namespace": "pg", "creationTimestamp": "2026-12-12T00:00:00Z"},
					"spec": map[string]any{"cluster": map[string]any{"name": "pg-wal"}}, "status": map[string]any{"phase": "failed", "error": "no space", "startedAt": "2026-12-12T00:00:00Z"}},
			},
			"scheduledBackups": {
				{"apiVersion": "postgresql.cnpg.io/v1", "kind": "ScheduledBackup", "metadata": map[string]any{"name": "nightly", "namespace": "pg", "uid": "sb-uid"},
					"spec": map[string]any{"cluster": map[string]any{"name": "pg-healthy"}, "schedule": "0 0 0 * * *", "method": "barmanObjectStore"}},
			},
		},
		ScheduleReadings: map[string]string{"pg/nightly": "Daily at 00:00"},
		Issues: []cnpgsvc.CNPGWorkspaceIssue{
			{ID: "w", Severity: "critical", Kind: "Cluster", Group: cnpgGroup, Namespace: "pg", Name: "pg-wal", Reason: "CNPGWALArchivingFailing", Message: "WAL archiving failing: unexpected failure"},
			{ID: "b1", Severity: "warning", Kind: "Backup", Group: cnpgGroup, Namespace: "pg", Name: "pg-wal-a", Reason: "CNPGBackupFailed", Message: "Backup failed: no space"},
			{ID: "b2", Severity: "warning", Kind: "Backup", Group: cnpgGroup, Namespace: "pg", Name: "pg-wal-b", Reason: "CNPGBackupFailed", Message: "Backup failed: no space"},
			{ID: "d", Severity: "warning", Kind: "Database", Group: cnpgGroup, Namespace: "pg", Name: "app", Reason: "CNPGDeclarativeNotApplied",
				Message: `Database is declared in Kubernetes but was not applied to PostgreSQL: role "nobody" does not exist`},
		},
		Audit: []cnpgsvc.CNPGWorkspaceAuditFinding{
			{CheckID: "cnpgNoBackupDestination", Kind: "Cluster", Namespace: "pg", Name: "pg-healthy", Message: "no destination"},
			{CheckID: "cnpgInTreeBackupDeprecated", Kind: "Cluster", Namespace: "pg", Name: "pg-wal", Message: "in-tree"},
		},
	}
}

func (f *fakeAPI) serveCNPG(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	ws := cnpgFixture()
	ws.Objects["databases"] = []map[string]any{{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Database",
		"metadata": map[string]any{"name": "app", "namespace": "pg"}, "spec": map[string]any{"cluster": map[string]any{"name": "pg-healthy"}},
		"status": map[string]any{"applied": false}}}
	clusterFacts := cnpgsvc.CNPGClusterFacts{Generation: 3, CurrentPrimary: "pg-healthy-1", TargetPrimary: "pg-healthy-1",
		BackupMethods: []cnpgsvc.CNPGBackupMethodFact{{Method: "barmanObjectStore", Capability: "full", Deprecated: true}, {Method: "plugin", PluginName: "barman-cloud.cloudnative-pg.io", Capability: "full"}}}
	allowed := integration.ActionCapability{Allowed: true}
	switch {
	case r.URL.Path == "/api/cnpg/workspace":
		write(ws)
	case r.URL.Path == "/api/resources/clusters/pg/pg-healthy":
		write(map[string]any{"resource": ws.Objects["clusters"][0]})
	case r.URL.Path == "/api/resources/scheduledbackups/pg/nightly":
		s := ws.Objects["scheduledBackups"][0]
		s["spec"].(map[string]any)["suspend"] = f.cnpgSuspended
		write(map[string]any{"resource": s})
	case r.URL.Path == "/api/cnpg/clusters/pg/pg-healthy/capabilities":
		write(cnpgsvc.CNPGClusterCapabilitiesResponse{UID: "pg-healthy-uid", Context: "kind-demo", Facts: clusterFacts,
			Actions: cnpgsvc.CNPGClusterActions{Backup: allowed, Restart: allowed, Reload: allowed, Hibernate: allowed,
				Rehydrate: integration.ActionCapability{Reason: "The cluster is not hibernated"}},
			RestartPlan: cnpgsvc.CNPGRestartPlan{Steps: []cnpgsvc.CNPGRestartStep{{Instance: "pg-healthy-2", Role: "replica", Effect: "restarted first"}, {Instance: "pg-healthy-1", Role: "primary", Effect: "restarted in place"}}}})
	case r.URL.Path == "/api/cnpg/scheduledbackups/pg/nightly/capabilities":
		write(cnpgsvc.CNPGScheduleCapabilitiesResponse{UID: "sb-uid", Context: "kind-demo",
			Facts:   cnpgsvc.CNPGScheduleFacts{Generation: 2, Suspended: f.cnpgSuspended, Cluster: "pg-healthy", CatchUp: true},
			Actions: cnpgsvc.CNPGScheduleActions{Suspend: allowed, Resume: allowed, Run: integration.ActionCapability{Reason: "The Cluster has no backup destination"}}})
	case strings.HasPrefix(r.URL.Path, "/api/cnpg/") && strings.Contains(r.URL.Path, "/actions/"):
		action := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		res := cnpgsvc.CNPGActionResult{Action: action, Message: map[string]string{"restart": "Rolling restart requested", "suspend": "Schedule suspended", "resume": "Schedule resumed"}[action]}
		if action == "backup" {
			res.Backup = "pg-healthy-20261214"
		}
		if action == "suspend" || action == "resume" {
			f.cnpgSuspended = action == "suspend"
			res.CatchUp = action == "resume"
		}
		write(res)
	default:
		http.NotFound(w, r)
	}
}

func problemTitles(ps []cnpgProblem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Title)
	}
	return out
}

func TestCNPGFleetReadsEachClusterHonestly(t *testing.T) {
	ws := cnpgFixture()
	ws.Objects["databases"] = []map[string]any{{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Database",
		"metadata": map[string]any{"name": "app", "namespace": "pg"}, "spec": map[string]any{"cluster": map[string]any{"name": "pg-healthy"}},
		"status": map[string]any{"applied": false}}}
	f := buildCNPGFleet(ws, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC))
	if len(f.Rows) != 3 {
		t.Fatalf("rows %d", len(f.Rows))
	}
	// The critical WAL failure comes first, with every instance ready.
	wal := f.Rows[0]
	if wal.Name != "pg-wal" || wal.Status.Text != "WAL Archiving Failing" || wal.WAL.Text != "Failing" || wal.Protection.Text != "WAL archiving failing" {
		t.Errorf("pg-wal %+v", wal)
	}
	// Two Backups failing for the same reason are one problem naming both.
	if got := strings.Join(problemTitles(wal.Problems), " | "); got != "WAL archiving failing | 2 backups failed: no space | Deprecated in-tree Barman backup" {
		t.Errorf("pg-wal problems %q", got)
	}
	if wal.Problems[1].Subject.Name != "pg-wal-b" || len(wal.Problems[1].Also) != 1 {
		t.Errorf("collapsed failure %+v", wal.Problems[1])
	}

	h, _ := (&cnpgView{fleet: f}).row("pg", "pg-healthy")
	if h.WAL.Text != cnpgNoWALDestination || h.Window.Text != "None: no backup destination" {
		t.Errorf("no destination reads %q / %q", h.WAL.Text, h.Window.Text)
	}
	if h.Schedule.Text != "Enabled · Daily at 00:00 · blocked: no backup destination" || h.Schedule.Tone != ToneDegraded {
		t.Errorf("schedule %q", h.Schedule.Text)
	}
	if h.Replication.Text != "1/1 Pods ready · lag unknown" || !h.Replication.Unknown {
		t.Errorf("replication %+v", h.Replication)
	}
	if h.Declarations.Text != "1 of 1 not reconciled" {
		t.Errorf("declarations %q", h.Declarations.Text)
	}
	// The posture finding stays, but needs no attention; the declaration does.
	if got := strings.Join(problemTitles(h.Problems), " | "); got != `Database is declared in Kubernetes but was not applied to PostgreSQL | No backup destination` || !h.Attention {
		t.Errorf("pg-healthy problems %q attention %v", got, h.Attention)
	}

	// The operator says 2 ready; the Pods say 1.
	s, _ := (&cnpgView{fleet: f}).row("pg", "pg-stale")
	if text, tone, note := s.readyText(); text != "1/2" || tone != ToneDegraded || !strings.Contains(note, "reports 2 ready") {
		t.Errorf("stale readiness %q %v %q", text, tone, note)
	}
	if s.Attention {
		t.Error("a cluster with no problem needs attention")
	}
	if f.Attention != 2 || f.Posture["none"] != 1 || f.Posture["intree"] != 1 || f.Posture["single"] != 0 {
		t.Errorf("attention %d posture %v", f.Attention, f.Posture)
	}
}

func TestCNPGStatusFollowsTheBadgeOrder(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	read := func(status map[string]any, ann map[string]any) string {
		return cnpgClusterStatus(toUnstructured(cnpgCluster("c", status, nil, ann)), now).Text
	}
	cases := []struct {
		name   string
		status map[string]any
		ann    map[string]any
		want   string
	}{
		{"terminal outranks ready counts", map[string]any{"phase": "Cluster is unrecoverable and needs manual intervention", "readyInstances": int64(2)}, nil, "Unrecoverable"},
		{"hibernated is not an outage", map[string]any{"phase": "x", "currentPrimary": "c-1"}, map[string]any{"cnpg.io/hibernation": "on"}, "Hibernated"},
		{"was up, now zero ready", map[string]any{"phase": "Cluster in healthy state", "currentPrimary": "c-1"}, nil, "Not Ready"},
		{"never had a primary is still starting", map[string]any{"phase": "Setting up primary"}, nil, "Setting Up Primary"},
		{"healthy phase with a shortfall", map[string]any{"phase": "Cluster in healthy state", "readyInstances": int64(1)}, nil, "Degraded"},
		{"backup started is not a failure", map[string]any{"phase": "Cluster in healthy state", "readyInstances": int64(2),
			"conditions": []any{map[string]any{"type": "LastBackupSucceeded", "status": "False", "reason": "BackupStarted"}}}, nil, "Healthy"},
		{"an unknown phase passes through", map[string]any{"phase": "Doing something new", "readyInstances": int64(2)}, nil, "Doing something new"},
		{"no status at all", map[string]any{}, nil, "Unknown"},
	}
	for _, c := range cases {
		if got := read(c.status, c.ann); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCNPGUnreadKindsReadUnknown(t *testing.T) {
	ws := cnpgFixture()
	ws.Coverage["backups"] = integration.KindCoverage{State: "denied"}
	ws.Coverage["scheduledBackups"] = integration.KindCoverage{State: "partial", DeniedNamespaces: []string{"pg"}}
	ws.Coverage["pods"] = integration.KindCoverage{State: "uncached"}
	f := buildCNPGFleet(ws, time.Now())
	h, _ := (&cnpgView{fleet: f}).row("pg", "pg-healthy")
	if h.LastBackup.Text != "No access to Backups" || !h.LastBackup.Unknown {
		t.Errorf("last backup %+v", h.LastBackup)
	}
	if h.Schedule.Text != "No access to ScheduledBackups" || !h.Schedule.Unknown {
		t.Errorf("schedule %+v", h.Schedule)
	}
	if h.Replication.Text != "Radar does not cache Pods" || h.PodReady != nil {
		t.Errorf("replication %+v", h.Replication)
	}
	if len(f.Incomplete) != 3 {
		t.Errorf("incomplete %v", f.Incomplete)
	}
}

func TestCNPGPageAndClusterOverview(t *testing.T) {
	h := cnpgHarness(t)
	if !h.app.cnpgInstalled() {
		t.Fatal("CNPG kinds not in the catalog")
	}
	h.app.showPage(pageCNPG)
	h.settle()
	for _, want := range []string{"CloudNativePG", "Needs attention 2", "No backup destination 1", "pg-wal", "WAL Archiving Failing", "WAL archiving failing"} {
		if !h.tt.HasText(want) {
			t.Errorf("fleet missing %q; texts %q", want, h.tt.Texts())
		}
	}
	h.app.openDetail(KindItem{Resource: "clusters", Kind: "Cluster", Group: cnpgGroup, Version: "v1", Label: "Clusters", CRD: true}, "pg", "pg-healthy")
	h.settle()
	for _, want := range []string{"CloudNativePG", "Database is declared in Kubernetes but was not applied to PostgreSQL", `role "nobody" does not exist`,
		"Not archived: no destination configured", "Enabled · Daily at 00:00 · blocked: no backup destination"} {
		if !h.tt.HasText(want) {
			t.Errorf("cluster overview missing %q; texts %q", want, h.tt.Texts())
		}
	}
}

func TestCNPGBackupNowSendsTheReviewedFactsAndMethod(t *testing.T) {
	h := cnpgHarness(t)
	h.app.openDetail(KindItem{Resource: "clusters", Kind: "Cluster", Group: cnpgGroup, Version: "v1", Label: "Clusters", CRD: true}, "pg", "pg-healthy")
	h.settle()
	if got := strings.Join(actionVerbs(h.app.detail), ","); got != "Edit YAML,Back up now,Restart (rolling),Reload configuration,Hibernate,Delete" {
		t.Fatalf("cluster actions %q", got)
	}
	h.app.chooseAction(actCNPGBackup)
	h.settle()
	// The deprecated in-tree method is not the default.
	if !h.tt.HasText("plugin · barman-cloud.cloudnative-pg.io") || h.app.dlg.cnpg.method != 1 {
		t.Fatalf("method %d; texts %q", h.app.dlg.cnpg.method, h.tt.Texts())
	}
	h.app.runAction(h.app.dlg)
	h.settle()
	w, ok := h.api.lastWrite("/api/cnpg/clusters/pg/pg-healthy/actions/backup")
	if !ok {
		t.Fatal("backup never sent")
	}
	var body struct {
		ReviewedContext string            `json:"reviewedContext"`
		UID             string            `json:"uid"`
		Facts           map[string]any    `json:"facts"`
		Params          map[string]string `json:"params"`
	}
	_ = json.Unmarshal([]byte(w.body), &body)
	if body.ReviewedContext != "kind-demo" || body.UID != "pg-healthy-uid" || body.Facts["currentPrimary"] != "pg-healthy-1" || body.Facts["generation"] != float64(3) ||
		body.Params["method"] != "plugin" || body.Params["pluginName"] != "barman-cloud.cloudnative-pg.io" {
		t.Errorf("request %s", w.body)
	}
	if !h.tt.HasText("Created backup pg-healthy-20261214 on Cluster pg/pg-healthy") {
		t.Errorf("no notice; texts %q", h.tt.Texts())
	}
}

func TestCNPGRestartAsksForTheName(t *testing.T) {
	h := cnpgHarness(t)
	h.app.openDetail(KindItem{Resource: "clusters", Kind: "Cluster", Group: cnpgGroup, Version: "v1", Label: "Clusters", CRD: true}, "pg", "pg-healthy")
	h.settle()
	h.app.chooseAction(actCNPGRestart)
	h.settle()
	dl := h.app.dlg
	if !h.tt.HasText("restarted first") || cnpgDialogReady(dl) {
		t.Fatalf("restart plan or name gate; texts %q", h.tt.Texts())
	}
	dl.cnpg.typed = "pg-healthy"
	if !cnpgDialogReady(dl) {
		t.Fatal("not ready after typing the name")
	}
	h.app.runAction(dl)
	h.settle()
	if _, ok := h.api.lastWrite("/api/cnpg/clusters/pg/pg-healthy/actions/restart"); !ok {
		t.Fatal("restart never sent")
	}
}

func TestCNPGScheduleActionsFollowCapabilities(t *testing.T) {
	h := cnpgHarness(t)
	item := KindItem{Resource: "scheduledbackups", Kind: "ScheduledBackup", Group: cnpgGroup, Version: "v1", Label: "ScheduledBackups", CRD: true}
	h.app.openDetail(item, "pg", "nightly")
	h.settle()
	h.app.chooseAction(actCNPGRun)
	h.settle()
	if cnpgDialogReady(h.app.dlg) || !h.tt.HasText("The Cluster has no backup destination") {
		t.Fatalf("Run now is offered against its capability; texts %q", h.tt.Texts())
	}
	h.app.dlg = nil
	h.app.chooseAction(actCNPGSuspend)
	h.settle()
	h.app.runAction(h.app.dlg)
	h.settle()
	if w, ok := h.api.lastWrite("/api/cnpg/scheduledbackups/pg/nightly/actions/suspend"); !ok || !strings.Contains(w.body, `"suspended":false`) || !strings.Contains(w.body, `"generation":2`) {
		t.Fatalf("suspend %+v %v", w, ok)
	}
	if got := strings.Join(actionVerbs(h.app.detail), ","); !strings.Contains(got, "Resume schedule") {
		t.Fatalf("after suspending, actions %q", got)
	}
	h.app.chooseAction(actCNPGResume)
	h.settle()
	if !h.tt.HasText("Its next run is already due, so the operator creates one backup as soon as it is resumed.") {
		t.Errorf("resume does not say it catches up; texts %q", h.tt.Texts())
	}
}

func cnpgHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.cnpg = true
	h.api.mu.Unlock()
	h.app.refreshCluster()
	h.settle()
	return h
}

func toUnstructured(o map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: o}
}

func TestCNPGFirstRowOpensOnFirstClick(t *testing.T) {
	v := newCNPGView()
	for name, sel := range map[string]int{"clusters": v.clusterSel, "backups": v.backupSel, "schedules": v.scheduleSel, "poolers": v.poolerSel} {
		if sel != -1 {
			t.Errorf("%s start with row %d selected, so clicking it opens nothing", name, sel)
		}
	}
}
