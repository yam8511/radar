package nativeui

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/auth"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// pgRecObj reads an object from JSON, as the API gives it.
func pgRecObj(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return out
}

func pgRecTestCluster(t *testing.T, plugin string) map[string]any {
	return pgRecObj(t, `{"apiVersion":"postgresql.cnpg.io/v1","kind":"Cluster","metadata":{"name":"pg-a","namespace":"db","uid":"a-uid"},
		"spec":{"instances":3,"imageCatalogRef":{"kind":"ClusterImageCatalog","name":"std","major":17},"storage":{"size":"10Gi","storageClass":"fast"},
		"walStorage":{"size":"2Gi"},"postgresql":{"parameters":{"max_connections":"200","shared_buffers":"256MB","hot_standby_feedback":"on"}},
		"plugins":[{"name":"barman-cloud.cloudnative-pg.io",`+plugin+`}]},
		"status":{"conditions":[{"type":"ContinuousArchiving","status":"True"}]}}`)
}

const pgRecArchiving = `"isWALArchiver":true,"parameters":{"barmanObjectName":"store","serverName":"pg-a-v2"}`

func pgRecTestBackup(t *testing.T, name, cluster, method, status string) map[string]any {
	plugin := ""
	if method == "plugin" {
		plugin = `,"pluginConfiguration":{"name":"barman-cloud.cloudnative-pg.io"}`
	}
	return pgRecObj(t, `{"apiVersion":"postgresql.cnpg.io/v1","kind":"Backup","metadata":{"name":"`+name+`","namespace":"db"},
		"spec":{"cluster":{"name":"`+cluster+`"},"method":"`+method+`"`+plugin+`},"status":{`+status+`}}`)
}

func TestPGRecArchiveDestinationNamesSecretsOnly(t *testing.T) {
	d := pgRecDestinationOf(pgRecObj(t, `{"destinationPath":"s3://demo/","endpointURL":"http://192.0.2.1:9000",
		"s3Credentials":{"accessKeyId":{"name":"creds","key":"ID"},"secretAccessKey":{"name":"creds","key":"SECRET"}},"endpointCA":{"name":"ca","key":"ca.crt"}}`), "ObjectStore s")
	want := []pgRecSecret{{"creds", "ID", "S3 access key ID"}, {"creds", "SECRET", "S3 secret access key"}, {"ca", "ca.crt", "endpoint CA bundle"}}
	if !reflect.DeepEqual(d.secrets, want) || d.path != "s3://demo/" || d.identity != "" {
		t.Errorf("destination %+v", d)
	}
	if d := pgRecDestinationOf(pgRecObj(t, `{"s3Credentials":{"inheritFromIAMRole":true}}`), ""); !strings.Contains(d.identity, "IAM role") {
		t.Errorf("identity %q", d.identity)
	}
}

func TestPGRecBaseBackupAfterTheResume(t *testing.T) {
	at := func(s string) time.Time { return parseTime("2026-10-04T" + s + "Z") }
	cluster := func(since string) map[string]any {
		return pgRecObj(t, `{"status":{"conditions":[{"type":"ContinuousArchiving","status":"True","lastTransitionTime":"`+since+`"}]}}`)
	}
	if got := pgRecResumed(cluster("2026-10-04T10:10:00Z"), at("10:00:00")); !got.Equal(at("10:10:00")) {
		t.Errorf("resumed at %v", got)
	}
	// A transition from before the failure says nothing about the resume.
	if got := pgRecResumed(cluster("2026-10-01T00:00:00Z"), at("10:00:00")); !got.Equal(at("10:00:00")) {
		t.Errorf("an old transition moved the boundary to %v", got)
	}

	const failed, plugin = "000000010000000000000004", "barman-cloud.cloudnative-pg.io"
	run := func(name, started, begin, method string) map[string]any {
		return pgRecTestBackup(t, name, "pg-a", method, `"phase":"completed","startedAt":"2026-10-04T`+started+`Z","beginWal":"`+begin+`"`)
	}
	lagging, after := run("lagging", "11:00:00", "000000010000000000000003", "plugin"), run("after", "10:30:00", "000000020000000000000006", "plugin")
	running := pgRecTestBackup(t, "running", "pg-a", "plugin", `"phase":"running","startedAt":"2026-10-04T11:00:00Z"`)
	other := pgRecTestBackup(t, "other", "pg-b", "plugin", `"phase":"completed","startedAt":"2026-10-04T11:00:00Z"`)
	cases := []struct {
		name    string
		backups []map[string]any
		read    bool
		plugin  string
		failed  string
		want    pgRecBaseState
		backup  string
	}{
		{"unread is not none", nil, false, plugin, failed, pgRecBaseUnread, ""},
		{"before the resume, unfinished and other clusters do not count", []map[string]any{run("gap", "09:05:00", failed, "plugin"), running, other}, true, plugin, failed, pgRecBaseNone, ""},
		{"a lagging standby begins too early", []map[string]any{lagging}, true, plugin, failed, pgRecBaseBefore, "lagging"},
		{"any later beginning verifies", []map[string]any{lagging, after}, true, plugin, failed, pgRecBaseVerified, "after"},
		{"the failed WAL was forgotten", []map[string]any{after}, true, plugin, "", pgRecBaseUnverifiable, "after"},
		{"the backup does not say", []map[string]any{run("x", "11:30:00", "n/a", "plugin"), lagging}, true, plugin, failed, pgRecBaseUnverifiable, "x"},
		{"another archiver's backup needs the other archive", []map[string]any{run("tree", "11:00:00", "000000010000000000000006", "barmanObjectStore")}, true, plugin, failed, pgRecBaseNone, ""},
		{"the same one counts in-tree", []map[string]any{run("tree", "11:00:00", "000000010000000000000006", "barmanObjectStore")}, true, "", failed, pgRecBaseVerified, "tree"},
		{"a snapshot counts for either", []map[string]any{run("snap", "11:00:00", "000000010000000000000006", "volumeSnapshot")}, true, plugin, failed, pgRecBaseVerified, "snap"},
	}
	for _, x := range cases {
		got := pgRecBaseAfter("db", "pg-a", x.backups, x.read, at("10:00:00"), x.plugin, x.failed)
		if got.state != x.want || str(got.backup, "metadata", "name") != x.backup {
			t.Errorf("%s: %v %q", x.name, got.state, str(got.backup, "metadata", "name"))
		}
	}
	if !strings.Contains(pgRecBaseText(pgRecBaseAfter("db", "pg-a", []map[string]any{after}, true, at("10:00:00"), plugin, "")), "last failed WAL") {
		t.Error("the text does not say which side of the comparison is missing")
	}
}

func TestPGRecArchiveState(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	row := func(tone Tone) *cnpgFleetRow {
		return &cnpgFleetRow{WAL: fact{Tone: tone}, Cluster: pgCluster(pgRecTestCluster(t, pgRecArchiving))}
	}
	rt := func(state, failed, archived string) *cnpgsvc.CNPGClusterRuntimeResponse {
		i := cnpgsvc.CNPGInstanceRuntime{Pod: "pg-a-1", Role: "primary"}
		i.Status.State = state
		i.Status.CNPGInstanceStatusFacts = &cnpgsvc.CNPGInstanceStatusFacts{Archiving: &cnpgsvc.CNPGArchivingStatus{LastFailedAt: failed, LastArchivedAt: archived}}
		return &cnpgsvc.CNPGClusterRuntimeResponse{Instances: []cnpgsvc.CNPGInstanceRuntime{i}}
	}
	cases := []struct {
		name             string
		tone             Tone
		rt               *cnpgsvc.CNPGClusterRuntimeResponse
		failing, resumed bool
	}{
		{"the condition says failing", ToneUnhealthy, nil, true, false},
		{"healthy with nothing seen shows nothing", ToneHealthy, nil, false, false},
		{"the instance manager saw a newer failure", ToneHealthy, rt("ok", "2026-12-14T11:00:00Z", "2026-12-14T10:00:00Z"), true, false},
		{"a partial answer counts", ToneHealthy, rt("partial", "2026-12-14T11:00:00Z", ""), true, false},
		{"an unreachable one does not", ToneHealthy, rt("unreachable", "2026-12-14T11:00:00Z", ""), false, false},
		{"archived after the failure", ToneHealthy, rt("ok", "2026-12-14T09:00:00Z", "2026-12-14T10:00:00Z"), false, true},
		{"a day later the panel goes", ToneHealthy, rt("ok", "2026-12-12T09:00:00Z", "2026-12-14T10:00:00Z"), false, false},
		{"an unknown condition is no resume", ToneNeutral, rt("ok", "2026-12-14T09:00:00Z", "2026-12-14T10:00:00Z"), false, false},
	}
	for _, x := range cases {
		if s := pgRecArchiveStateOf(row(x.tone), x.rt, now); s.failing != x.failing || s.resumed != x.resumed {
			t.Errorf("%s: failing %v resumed %v", x.name, s.failing, s.resumed)
		}
	}
}

func TestPGRecSimpleSchedules(t *testing.T) {
	for cron, want := range map[string]pgRecSimple{
		"0 0 2 * * *": {"Daily", "02:00", "1"}, "0 30 3 * * 0": {"Weekly", "03:30", "0"}, "0 0 4 31 * *": {"Monthly", "04:00", "31"}} {
		got, ok := pgRecSimpleOf(cron)
		if !ok || got.frequency != want.frequency || got.time != want.time || want.frequency != "Daily" && got.day != want.day {
			t.Errorf("%s reads %+v %v", cron, got, ok)
		}
		if back, ok := got.cron(); !ok || back != cron {
			t.Errorf("%s writes back %q", cron, back)
		}
	}
	for _, cron := range []string{"@daily", "0 2 * * *", "0 0 */2 * * *", "30 0 2 * * *", "0 0 2 * 1 *", ""} {
		if s, ok := pgRecSimpleOf(cron); ok {
			t.Errorf("%q reads as the simple schedule %+v", cron, s)
		}
	}
	if _, ok := (pgRecSimple{"Daily", "25:00", "1"}).cron(); ok {
		t.Error("25:00 makes a schedule")
	}
}

func TestPGRecSetup(t *testing.T) {
	w := cnpgFixture()
	schedule := func(name, method, plugin string) map[string]any {
		return pgRecObj(t, `{"metadata":{"name":"`+name+`","namespace":"db"},"spec":{"cluster":{"name":"pg-a"},"method":"`+method+`","pluginConfiguration":{"name":"`+plugin+`"}}}`)
	}
	const barman = "barman-cloud.cloudnative-pg.io"
	w.Objects["scheduledBackups"] = []map[string]any{schedule("good", "plugin", barman), schedule("old", "barmanObjectStore", ""), schedule("snap", "volumeSnapshot", "")}
	w.Objects["objectStores"] = []map[string]any{pgRecObj(t, `{"metadata":{"name":"store","namespace":"db"}}`), pgRecObj(t, `{"metadata":{"name":"far","namespace":"else"}}`)}
	names := func(l []map[string]any) string {
		var out []string
		for _, o := range l {
			out = append(out, str(o, "metadata", "name"))
		}
		return strings.Join(out, ",")
	}
	s := pgRecSetupOf(w, pgRecTestCluster(t, pgRecArchiving), nil)
	if !s.attached || s.foreign || names(s.matching) != "good" || names(s.repairs) != "old" || !reflect.DeepEqual(s.stores, []string{"store"}) || s.pluginKnownMissing {
		t.Errorf("setup %+v", s)
	}
	if s := pgRecSetupOf(w, pgRecTestCluster(t, `"isWALArchiver":false,"parameters":{"barmanObjectName":"store"}`), nil); s.attached {
		t.Error("a plugin that does not archive WAL counts as attached")
	}
	for _, spec := range []string{`{"backup":{"volumeSnapshot":{"className":"x"}}}`, `{"backup":{"barmanObjectStore":{"destinationPath":"s3://b"}}}`, `{"plugins":[{"name":"other.example","isWALArchiver":true}]}`} {
		if s := pgRecSetupOf(w, pgRecObj(t, `{"metadata":{"name":"pg-a","namespace":"db"},"spec":`+spec+`}`), nil); !s.foreign {
			t.Errorf("%s is offered an archive", spec)
		}
	}
	// A Service list that could not be read in full proves no absence.
	op := &cnpgsvc.CNPGOperatorResponse{Coverage: map[string]integration.KindCoverage{"services": {State: "partial"}}}
	if pgRecSetupOf(w, pgRecTestCluster(t, pgRecArchiving), op).pluginKnownMissing {
		t.Error("the plugin is said to be missing from a partial list")
	}
	op.Coverage["services"] = integration.KindCoverage{State: "full"}
	if !pgRecSetupOf(w, pgRecTestCluster(t, pgRecArchiving), op).pluginKnownMissing {
		t.Error("a missing plugin goes unsaid")
	}
}

func TestPGRecObserve(t *testing.T) {
	type pod = cnpgsvc.CNPGRecoveryPod
	type job = cnpgsvc.CNPGRecoveryJob
	ok := integration.ReadSource{State: "ok"}
	denied := integration.ReadSource{State: "denied", Grant: &auth.Grant{Verb: "list", Resource: "pods", Namespace: "db"}}
	snap := func(phase string, ready, instances int64, pods []pod, jobs []job) cnpgsvc.CNPGRecoveryResponse {
		return cnpgsvc.CNPGRecoveryResponse{Cluster: cnpgsvc.CNPGRecoveryCluster{Phase: phase, Instances: &instances, ReadyInstances: &ready},
			Recovery: &cnpgsvc.CNPGRecoverySpec{SourceKind: "objectStore"}, Pods: pods, Jobs: jobs,
			Coverage: map[string]integration.ReadSource{"pods": ok, "jobs": ok, "events": ok}}
	}
	recovery := pod{Name: "r-1-full-recovery-x", UID: "p", Kind: "job", Job: "r-1-full-recovery", OwnerVerified: true, Phase: "Running",
		Containers: []cnpgsvc.CNPGContainerState{{Name: "full-recovery", State: "running"}}}
	crashing := recovery
	crashing.InitContainers = []cnpgsvc.CNPGContainerState{{Name: "bootstrap-controller", State: "waiting", Reason: "CrashLoopBackOff", Restarts: 3}}
	instance := pod{Name: "r-1", UID: "i", Kind: "instance", OwnerVerified: true, Phase: "Running", Ready: true}
	down := instance
	down.Ready, down.Phase = false, "Pending"
	recovered := job{Name: "r-1-full-recovery", Role: "full-recovery", Succeeded: 1, Complete: true}
	failed := job{Name: "r-1-full-recovery", Failed: 6, FailedWith: "BackoffLimitExceeded"}
	join := job{Name: "r-4-join", Role: "join", Failed: 6, FailedWith: "BackoffLimitExceeded"}
	cases := []struct {
		name  string
		in    cnpgsvc.CNPGRecoveryResponse
		state pgRecRestoreState
		c     string
	}{
		{"follows the recovery Pod", snap("Setting up primary", 0, 1, []pod{recovery}, nil), pgRecProgressing, "full-recovery"},
		{"points at the crashing init container", snap("Setting up primary", 0, 1, []pod{crashing}, nil), pgRecProgressing, "bootstrap-controller"},
		{"fails with the recovery Job", snap("", 0, 1, nil, []job{failed}), pgRecFailed, ""},
		{"a ready instance ends it", snap("Creating a new replica", 0, 3, []pod{instance}, nil), pgRecCompleted, ""},
		{"a failed join is no failed restore", snap("Creating a new replica", 3, 4, []pod{instance}, []job{recovered, join}), pgRecCompleted, ""},
		{"stays restored in hibernation", snap("Cluster in hibernation", 0, 3, nil, []job{recovered}), pgRecCompleted, ""},
		{"a snapshot Job only prepares the primary", snap("Setting up primary", 0, 1, []pod{down}, []job{{Name: "r-1-snapshot-recovery", Role: "snapshot-recovery", Succeeded: 1, Complete: true}}), pgRecProgressing, ""},
	}
	for _, x := range cases {
		got := pgRecObserve(x.in)
		if got.state != x.state || x.c != "" && got.container != x.c {
			t.Errorf("%s: %+v", x.name, got)
		}
	}
	blind := snap("", 0, 1, nil, nil)
	blind.Coverage = map[string]integration.ReadSource{"pods": denied, "jobs": {State: "denied"}, "events": {State: "denied"}}
	if got := pgRecObserve(blind); got.state != pgRecUnobservable || !strings.Contains(got.detail, "list pods") {
		t.Errorf("missing access reads %+v", got)
	}
}

func TestPGRecPermission(t *testing.T) {
	l := loaded[integration.ActionCapability]{ok: true, data: integration.ActionCapability{Permission: "denied", Grant: &auth.Grant{Verb: "create", Group: cnpgGroup, Resource: "clusters", Namespace: "db"}}}
	if blocked, _, _ := pgRecPermission("db", l); !strings.Contains(blocked, "create clusters") {
		t.Errorf("denied reads %q", blocked)
	}
	if blocked, pending, unchecked := pgRecPermission("db", loaded[integration.ActionCapability]{err: errors.New("boom")}); blocked != "" || pending != "" || !strings.Contains(unchecked, "boom") {
		t.Errorf("a failed check reads %q %q %q", blocked, pending, unchecked)
	}
	if _, pending, _ := pgRecPermission("db", loaded[integration.ActionCapability]{}); pending == "" {
		t.Error("an unfinished check is not pending")
	}
}

func TestPGRecNextSteps(t *testing.T) {
	states := func(validated bool, cluster map[string]any) string {
		var out []string
		for _, s := range pgRecNextSteps(validated, cluster) {
			out = append(out, s.state)
		}
		return strings.Join(out, " ")
	}
	if got := states(false, pgRecObj(t, `{"spec":{}}`)); got != "unknown todo todo" {
		t.Errorf("a fresh restore: %s", got)
	}
	// Configuration is never protection, so the step is never done.
	if got := states(true, pgRecTestCluster(t, pgRecArchiving)); got != "unknown done partial" {
		t.Errorf("configured: %s", got)
	}
	if got := states(false, nil); got != "unknown todo unknown" {
		t.Errorf("unread: %s", got)
	}
}

func TestPGRecStopAndTargetTexts(t *testing.T) {
	for in, want := range map[string]string{
		"before 2026-10-01 09:00:00+00": "stopped before the transaction that committed at 2026-10-01 09:00:00+00",
		"after transaction 42":          "stopped after transaction 42",
		"before LSN 0/3000000":          "stopped before LSN 0/3000000",
		`at restore point "pre $1"`:     "stopped at restore point “pre $1”",
		"reached consistency":           "stopped as soon as it was consistent (immediate target)",
		"":                              "no reason recorded",
		"something new":                 "something new",
	} {
		if got := pgRecStopText(in); got != want {
			t.Errorf("%q reads %q", in, got)
		}
	}
	if got := pgRecDeclaredTarget(map[string]any{"targetTime": "T", "exclusive": true, "targetImmediate": false, "backupID": "B"}); got != "time T · from backup B · exclusive" {
		t.Errorf("target %q", got)
	}
	if got := pgRecDeclaredTarget(nil); !strings.HasPrefix(got, "None") {
		t.Errorf("no target reads %q", got)
	}
	if text, _, _ := pgRecContents(&cnpgsvc.CNPGDatabaseContents{Tables: 2, NoEstimate: 2}); text != "2 tables · Row estimate unavailable" {
		t.Errorf("tables without an estimate read %q", text)
	}
}
