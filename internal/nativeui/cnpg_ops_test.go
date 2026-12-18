package nativeui

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/topology"
)

const (
	pgOpsCluster  = "/api/cnpg/clusters/pg/pg-healthy"
	pgOpsSchedule = "/api/cnpg/scheduledbackups/pg/nightly"
	pgOpsPooler   = "/api/cnpg/poolers/pg/rw"
)

var (
	pgOpsYes    = integration.ActionCapability{Allowed: true}
	pgOpsTarget = cnpgTarget{"Cluster", "pg", "pg-healthy"}
)

func pgOpsInstance(pod, role string) cnpgsvc.CNPGInstanceFact {
	return cnpgsvc.CNPGInstanceFact{Pod: pod, PodUID: pod + "-uid", Role: role, Ready: true, Healthy: true, PodReadable: true, PodExists: true}
}

func pgOpsFacts() cnpgsvc.CNPGClusterFacts {
	return cnpgsvc.CNPGClusterFacts{Generation: 7, CurrentPrimary: "pg-healthy-1", TargetPrimary: "pg-healthy-1", Phase: pgOpHealthy,
		Maintenance: cnpgsvc.CNPGMaintenanceFacts{ReusePVC: true},
		Instances: []cnpgsvc.CNPGInstanceFact{pgOpsInstance("pg-healthy-1", "primary"), pgOpsInstance("pg-healthy-2", "replica"),
			pgOpsInstance("pg-healthy-3", "replica")},
		BackupMethods: []cnpgsvc.CNPGBackupMethodFact{{Method: "barmanObjectStore", Capability: "backup", Deprecated: true},
			{Method: "plugin", PluginName: "barman-cloud.cloudnative-pg.io", Capability: "backup"}}}
}

func pgOpsCaps() cnpgsvc.CNPGClusterCapabilitiesResponse {
	per := cnpgsvc.CNPGInstanceActions{Restart: pgOpsYes, SwitchoverTarget: pgOpsYes, Fence: pgOpsYes, Unfence: pgOpsYes, Psql: pgOpsYes, Destroy: pgOpsYes}
	out := cnpgsvc.CNPGClusterCapabilitiesResponse{UID: "pg-healthy-uid", Context: "kind-demo", Facts: pgOpsFacts(),
		Actions: cnpgsvc.CNPGClusterActions{Backup: pgOpsYes, Switchover: pgOpsYes, Restart: pgOpsYes, RestartInstance: pgOpsYes, Reload: pgOpsYes,
			Fence: pgOpsYes, Unfence: pgOpsYes, Hibernate: pgOpsYes, Rehydrate: pgOpsYes, Psql: pgOpsYes, DestroyInstance: pgOpsYes, Restore: pgOpsYes},
		InstanceActions: map[string]cnpgsvc.CNPGInstanceActions{"pg-healthy-1": per, "pg-healthy-2": per, "pg-healthy-3": per},
		RestartPlan: cnpgsvc.CNPGRestartPlan{PrimaryUpdateStrategy: "unsupervised", PrimaryUpdateMethod: "restart",
			Steps: []cnpgsvc.CNPGRestartStep{{Instance: "pg-healthy-2", Role: "replica", Effect: "recreate"}, {Instance: "pg-healthy-1", Role: "primary", Effect: "restart"}}}}
	out.Actions.SetMaintenance, out.Actions.UnsetMaintenance = pgOpsYes, pgOpsYes
	return out
}

func pgOpsHA() map[string]any {
	inst := func(pod, role string) map[string]any {
		return map[string]any{"pod": pod, "podUID": pod + "-uid", "role": role, "ready": true}
	}
	return map[string]any{"cluster": map[string]any{"uid": "pg-healthy-uid"}, "pods": map[string]any{"state": "ok"},
		"instances":   []any{inst("pg-healthy-1", "primary"), inst("pg-healthy-2", "replica"), inst("pg-healthy-3", "replica")},
		"rwEndpoints": map[string]any{"state": "ok", "pods": []string{"pg-healthy-1"}},
		"quorum":      map[string]any{"enabled": false},
		"pdbs":        map[string]any{"state": "ok", "enabled": true, "items": []any{map[string]any{"name": "pg-healthy-primary"}}}}
}

func pgOpsRuntime() map[string]any {
	return map[string]any{"cluster": map[string]any{"uid": "pg-healthy-uid"}, "permission": map[string]any{"proxy": "allowed"},
		"instances": []any{
			map[string]any{"pod": "pg-healthy-1", "role": "primary", "status": map[string]any{"state": "ok", "timeline": 1, "currentLsn": "0/5000000",
				"replication": []any{
					map[string]any{"applicationName": "pg-healthy-2", "state": "streaming", "replayLsn": "0/4000000"},
					map[string]any{"applicationName": "pg-healthy-3", "state": "streaming", "replayLsn": "0/5000000"}}}},
			map[string]any{"pod": "pg-healthy-2", "role": "replica", "status": map[string]any{"state": "ok", "timeline": 1, "roleDetail": "streaming", "isWalReceiverActive": true}},
			map[string]any{"pod": "pg-healthy-3", "role": "replica", "status": map[string]any{"state": "ok", "timeline": 1, "roleDetail": "streaming", "isWalReceiverActive": true}}}}
}

func pgOpsPlan() cnpgsvc.CNPGDestroyPlan {
	out := cnpgsvc.CNPGDestroyPlan{UID: "pg-healthy-uid", Context: "kind-demo", Facts: pgOpsFacts(), Pod: "pg-healthy-3", PodUID: "pg-healthy-3-uid", Role: "replica",
		PVCsReadable: true, PVCs: []cnpgsvc.CNPGDestroyPVC{{Name: "pg-healthy-3", UID: "pvc-uid", Role: "PG_DATA", Capacity: "10Gi", Owned: true}},
		JobsReadable: true, Jobs: []cnpgsvc.CNPGReviewedObject{{Name: "pg-healthy-3-join", UID: "job-uid"}}}
	out.Facts.FencedInstances.Instances = []string{"pg-healthy-3"}
	out.Actions.Delete, out.Actions.Keep = pgOpsYes, pgOpsYes
	return out
}

// pgOpsHarness serves a Cluster whose every operation is allowed, and no
// GitOps tool.
func pgOpsHarness(t *testing.T) *harness {
	t.Helper()
	h := cnpgHarness(t)
	h.route(pgOpsCluster+"/capabilities", pgOpsCaps())
	h.route(pgOpsCluster+"/ha", pgOpsHA())
	h.route(pgOpsCluster+"/runtime", pgOpsRuntime())
	h.route(pgOpsCluster+"/instances/pg-healthy-3/destroy-plan", pgOpsPlan())
	h.route(pgOpsSchedule+"/capabilities", cnpgsvc.CNPGScheduleCapabilitiesResponse{UID: "sb-uid", Context: "kind-demo",
		Facts:   cnpgsvc.CNPGScheduleFacts{Generation: 2, Cluster: "pg-healthy", ClusterUID: "pg-healthy-uid", Schedule: "0 0 0 * * *"},
		Actions: cnpgsvc.CNPGScheduleActions{Suspend: pgOpsYes, Resume: pgOpsYes, Run: pgOpsYes, SetSchedule: pgOpsYes}})
	h.route(pgOpsPooler+"/capabilities", cnpgsvc.CNPGPoolerCapabilitiesResponse{UID: "pooler-uid", Context: "kind-demo",
		Facts: cnpgsvc.CNPGPoolerFacts{Generation: 4, Cluster: "pg-healthy"}, Actions: cnpgsvc.CNPGPoolerActions{Pause: pgOpsYes, Resume: pgOpsYes}})
	h.answer("POST /api/gitops/write-evidence", func(string) (int, any) {
		return http.StatusOK, map[string]any{"manager": map[string]any{"state": "none"}, "paths": []any{}}
	})
	return h
}

func pgOpsOpen(h *harness, t cnpgTarget, verb string, params map[string]string) *pgOpDialog {
	h.t.Helper()
	h.app.openCNPGAction(t, verb, params)
	h.settle()
	dl := h.app.cnpgOps.dl
	if dl == nil || !dl.loaded() {
		h.t.Fatalf("%s: no dialog; texts %q", verb, h.tt.Texts())
	}
	return dl
}

// Every write sends back the context, object and facts the dialog showed.
func TestCNPGOperationsSendWhatWasReviewed(t *testing.T) {
	schedule, pooler := cnpgTarget{"ScheduledBackup", "pg", "nightly"}, cnpgTarget{"Pooler", "pg", "rw"}
	signal := map[string]string{"pod": "pg-healthy-1", "podUID": "pg-healthy-1-uid", "pid": "4242", "backendStart": "2026-12-14 10:00:00.123+00", "user": "app", "state": "active"}
	signalled := map[string]any{"pod": "pg-healthy-1", "podUID": "pg-healthy-1-uid", "pid": float64(4242), "backendStart": "2026-12-14 10:00:00.123+00"}
	cases := []struct {
		name    string
		t       cnpgTarget
		verb    string // as sent, when it differs from the name
		params  map[string]string
		typed   string
		edit    func(*pgOpDialog)
		confirm string
		want    map[string]any
	}{
		{name: "backup", t: pgOpsTarget, params: map[string]string{"target": "primary"}, confirm: "Create Backup", edit: func(dl *pgOpDialog) { dl.backupName = "before-upgrade" },
			want: map[string]any{"method": "plugin", "pluginName": "barman-cloud.cloudnative-pg.io", "name": "before-upgrade", "target": "primary"}},
		{name: "switchover", t: pgOpsTarget, typed: "pg-healthy", confirm: "Switch over", want: map[string]any{"target": "pg-healthy-3", "targetPodUID": "pg-healthy-3-uid"}},
		{name: "switchover", t: pgOpsTarget, params: map[string]string{"instance": "pg-healthy-2"}, typed: "pg-healthy", confirm: "Switch over",
			want: map[string]any{"target": "pg-healthy-2", "targetPodUID": "pg-healthy-2-uid"}},
		{name: "restart", t: pgOpsTarget, typed: "pg-healthy", confirm: "Restart instances"},
		{name: "reload", t: pgOpsTarget, confirm: "Reload"},
		{name: "hibernate", t: pgOpsTarget, typed: "pg-healthy", confirm: "Hibernate"},
		{name: "rehydrate", t: pgOpsTarget, confirm: "Resume"},
		{name: "setMaintenance", t: pgOpsTarget, typed: "pg-healthy", confirm: "Set maintenance", want: map[string]any{"reusePVC": true}},
		{name: "unsetMaintenance", t: pgOpsTarget, confirm: "Lift maintenance", want: map[string]any{"reusePVC": true}},
		{name: "fence", t: pgOpsTarget, params: map[string]string{"instance": "pg-healthy-2"}, confirm: "Fence", want: map[string]any{"instances": []any{"pg-healthy-2"}}},
		{name: "fence", t: pgOpsTarget, typed: "pg-healthy", edit: func(dl *pgOpDialog) { dl.sel = "*" }, confirm: "Fence", want: map[string]any{"instances": "*"}},
		{name: "restartInstance", t: pgOpsTarget, params: map[string]string{"instance": "pg-healthy-2"}, confirm: "Restart instance",
			want: map[string]any{"pod": "pg-healthy-2", "podUID": "pg-healthy-2-uid"}},
		{name: "restartInstance", t: pgOpsTarget, params: map[string]string{"instance": "pg-healthy-1"}, typed: "pg-healthy", confirm: "Restart instance",
			want: map[string]any{"pod": "pg-healthy-1", "podUID": "pg-healthy-1-uid"}},
		{name: "destroy", verb: "destroyInstance", t: pgOpsTarget, params: map[string]string{"instance": "pg-healthy-3"}, typed: "pg-healthy-3", confirm: "Destroy, keep volumes",
			edit: func(dl *pgOpDialog) { dl.keep = "keep" },
			want: map[string]any{"pod": "pg-healthy-3", "podUID": "pg-healthy-3-uid", "keepPVC": true,
				"pvcs": []any{map[string]any{"name": "pg-healthy-3", "uid": "pvc-uid"}}, "jobs": []any{map[string]any{"name": "pg-healthy-3-join", "uid": "job-uid"}}}},
		{name: "cancelBackend", t: pgOpsTarget, params: signal, confirm: "Stop query", want: signalled},
		{name: "terminateBackend", t: pgOpsTarget, params: signal, typed: "4242", confirm: "Terminate backend", want: signalled},
		{name: "run", t: schedule, confirm: "Create Backup"},
		{name: "suspend", t: schedule, confirm: "Suspend"},
		{name: "resume", t: schedule, confirm: "Resume"},
		{name: "pause", t: pooler, typed: "rw", confirm: "Pause"},
		{name: "resume", t: pooler, confirm: "Resume"},
	}
	facts := map[string]string{"Cluster": `"generation":7`, "ScheduledBackup": `"schedule":"0 0 0 * * *"`, "Pooler": `"generation":4`}
	uids := map[string]string{"Cluster": "pg-healthy-uid", "ScheduledBackup": "sb-uid", "Pooler": "pooler-uid"}
	for _, tc := range cases {
		t.Run(tc.t.Kind+" "+tc.name+" "+tc.params["instance"], func(t *testing.T) {
			h := pgOpsHarness(t)
			path := "/api/cnpg/" + pgOpPlural(tc.t.Kind) + "/pg/" + tc.t.Name + "/actions/" + orDefault(tc.verb, tc.name)
			dl := pgOpsOpen(h, tc.t, tc.name, tc.params)
			if tc.edit != nil {
				tc.edit(dl)
				h.settle()
			}
			if tc.typed != "" {
				h.click(tc.confirm)
				if len(h.postsOf(path)) != 0 {
					t.Fatal("sent before the name was typed")
				}
				dl.typed = tc.typed
				h.settle()
			}
			h.click(tc.confirm)
			sent := h.postsOf(path)
			if len(sent) != 1 {
				t.Fatalf("sent %d times; texts %q", len(sent), h.tt.Texts())
			}
			body := h.written(path)
			if body["reviewedContext"] != "kind-demo" || body["uid"] != uids[tc.t.Kind] {
				t.Errorf("bound to %v %v", body["reviewedContext"], body["uid"])
			}
			switch tc.name {
			case "cancelBackend", "terminateBackend":
				// The session itself is what these bind, in the params.
			default:
				if !strings.Contains(sent[0].body, facts[tc.t.Kind]) {
					t.Errorf("facts missing from %s", sent[0].body)
				}
			}
			got, _ := body["params"].(map[string]any)
			if tc.want != nil && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("params %v, want %v", got, tc.want)
			}
			if h.app.cnpgOps.dl != nil {
				t.Error("the dialog is still open")
			}
		})
	}
}

func TestCNPGUnfenceListsWhatIsFenced(t *testing.T) {
	h := pgOpsHarness(t)
	caps := pgOpsCaps()
	caps.Facts.FencedInstances.Instances = []string{"pg-healthy-2", "pg-healthy-3"}
	h.route(pgOpsCluster+"/capabilities", caps)
	dl := pgOpsOpen(h, pgOpsTarget, "unfence", map[string]string{"instance": "pg-healthy-2"})
	dl.typed = "pg-healthy"
	h.settle()
	if s := h.app.pgOpSpec(dl); s.writes[0].detail != `metadata.annotations["cnpg.io/fencedInstances"] = "[\"pg-healthy-3\"]"` {
		t.Errorf("write %q", s.writes[0].detail)
	}
	h.click("Lift fencing")
	body := h.written(pgOpsCluster + "/actions/unfence")
	params, _ := body["params"].(map[string]any)
	facts, _ := body["facts"].(map[string]any)
	if !reflect.DeepEqual(params["instances"], []any{"pg-healthy-2"}) || facts["fencedInstances"] == nil {
		t.Errorf("body %v", body)
	}
}

func TestCNPGEditScheduleSavesOnlyWhatTheServerChecked(t *testing.T) {
	h := pgOpsHarness(t)
	h.route(pgOpsSchedule+"/schedule-preview", cnpgsvc.CNPGSchedulePreview{Schedule: "0 30 3 * * *", Valid: true, Description: "Daily at 03:30", NextRuns: []string{"2026-12-20T03:30:00Z"}})
	dl := pgOpsOpen(h, cnpgTarget{"ScheduledBackup", "pg", "nightly"}, "setSchedule", nil)
	h.wantTexts("unchanged", "The schedule is unchanged")
	dl.form.time, dl.draft = "03:30", "0 30 3 * * *"
	h.click("Save schedule")
	if len(h.postsOf(pgOpsSchedule+"/actions/setSchedule")) != 0 {
		t.Fatal("saved before the server read the schedule")
	}
	h.until("the preview", func() bool {
		h.tt.Frame()
		return dl.checked == "0 30 3 * * *" && dl.preview.ok && !dl.preview.loading
	})
	h.settle()
	h.wantTexts("the preview", "Daily at 03:30 · UTC estimate", "Estimated upcoming times")
	h.click("Save schedule")
	body := h.written(pgOpsSchedule + "/actions/setSchedule")
	params, _ := body["params"].(map[string]any)
	facts, _ := body["facts"].(map[string]any)
	if params["schedule"] != "0 30 3 * * *" || facts["schedule"] != "0 0 0 * * *" || body["uid"] != "sb-uid" {
		t.Errorf("body %v", body)
	}
}

func TestCNPGRefusedOperationsSayWhyAndSendNothing(t *testing.T) {
	h := pgOpsHarness(t)
	caps := pgOpsCaps()
	caps.Actions.Hibernate = integration.ActionCapability{Reason: "The cluster is a replica"}
	caps.Actions.Switchover = integration.ActionCapability{Permission: "denied"}
	h.route(pgOpsCluster+"/capabilities", caps)
	for verb, want := range map[string][2]string{"hibernate": {"Hibernate", "The cluster is a replica"}, "switchover": {"Switch over", "Your account may not do this (permission denied)"}} {
		dl := pgOpsOpen(h, pgOpsTarget, verb, nil)
		dl.typed = "pg-healthy"
		h.settle()
		h.wantTexts(verb, "This action is not available", want[1])
		h.click(want[0])
		if len(h.postsOf(pgOpsCluster+"/actions/"+verb)) != 0 {
			t.Errorf("%s was sent", verb)
		}
	}
}

func TestCNPGDestroyOffersTheFenceFirst(t *testing.T) {
	h := pgOpsHarness(t)
	plan := pgOpsPlan()
	plan.Facts.FencedInstances.Instances = nil
	plan.Actions.Delete = integration.ActionCapability{Reason: "Fence it first"}
	h.route(pgOpsCluster+"/instances/pg-healthy-3/destroy-plan", plan)
	pgOpsOpen(h, pgOpsTarget, "destroy", map[string]string{"instance": "pg-healthy-3"})
	h.click("Fence pg-healthy-3 first")
	if dl := h.app.cnpgOps.dl; dl == nil || dl.verb != "fence" || dl.sel != "pg-healthy-3" {
		t.Fatalf("opened %+v", dl)
	}
	h.click("Fence")
	if len(h.postsOf(pgOpsCluster+"/actions/fence")) != 1 {
		t.Fatal("the fence was not sent")
	}
}

// An answer that leaves open whether the write happened locks the object, for
// every operation and after the dialog closes, until the user says they looked.
func TestCNPGUncertainWriteIsNeverRepeated(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   map[string]any
		title  string
	}{
		"no word from the server": {http.StatusInternalServerError, map[string]any{"error": "etcd timed out"}, "An earlier write to this Cluster may have taken effect"},
		"partly done": {http.StatusBadGateway, map[string]any{"error": "the Pod was not deleted", "code": "partial", "completed": []string{"PersistentVolumeClaim pg/pg-healthy-3 deleted"}},
			"Earlier writes to this Cluster partially completed"},
	} {
		t.Run(name, func(t *testing.T) {
			h := pgOpsHarness(t)
			h.answer("POST "+pgOpsCluster+"/actions/reload", func(string) (int, any) { return answer.status, answer.body })
			pgOpsOpen(h, pgOpsTarget, "reload", nil)
			h.click("Reload")
			h.wantTexts("the answer", answer.title)
			h.click("Reload")
			h.click("Cancel")
			pgOpsOpen(h, pgOpsTarget, "rehydrate", nil)
			h.wantTexts("another operation", answer.title)
			h.click("Resume")
			if n := len(h.postsOf(pgOpsCluster+"/actions/reload")) + len(h.postsOf(pgOpsCluster+"/actions/rehydrate")); n != 1 {
				t.Fatalf("%d writes", n)
			}
			h.click("I checked the current state: review again")
			h.wantNoTexts("after looking", answer.title)
			h.click("Resume")
			if len(h.postsOf(pgOpsCluster+"/actions/rehydrate")) != 1 {
				t.Fatal("still locked")
			}
		})
	}
}

func TestCNPGChangedFactsAreReadAgainAndConfirmedAgain(t *testing.T) {
	h := pgOpsHarness(t)
	h.answer("POST "+pgOpsCluster+"/actions/restart", func(string) (int, any) {
		return http.StatusConflict, map[string]any{"error": "The primary changed since you reviewed this", "code": "changed"}
	})
	dl := pgOpsOpen(h, pgOpsTarget, "restart", nil)
	dl.typed = "pg-healthy"
	h.settle()
	caps := pgOpsCaps()
	caps.Facts.CurrentPrimary, caps.Facts.Generation = "pg-healthy-2", 8
	h.route(pgOpsCluster+"/capabilities", caps)
	h.click("Restart instances")
	h.wantTexts("the refusal", "Nothing was changed", "The primary changed since you reviewed this")
	if dl.typed != "" || dl.caps.Facts.Generation != 8 {
		t.Fatalf("typed %q, generation %d", dl.typed, dl.caps.Facts.Generation)
	}
	h.click("Restart instances")
	if n := len(h.postsOf(pgOpsCluster + "/actions/restart")); n != 1 {
		t.Fatalf("%d writes", n)
	}
	dl.typed = "pg-healthy"
	h.settle()
	h.click("Restart instances")
	if f, _ := h.written(pgOpsCluster + "/actions/restart")["facts"].(map[string]any); f["generation"] != float64(8) || f["currentPrimary"] != "pg-healthy-2" {
		t.Errorf("facts %v", f)
	}
}

func TestCNPGGuardAsksBeforeAWriteGitOpsReverts(t *testing.T) {
	h := pgOpsHarness(t)
	h.answer("POST /api/gitops/write-evidence", func(body string) (int, any) {
		if !strings.Contains(body, `"spec.nodeMaintenanceWindow.inProgress"`) {
			t.Errorf("asked about %s", body)
		}
		app := map[string]any{"kind": "Application", "group": "argoproj.io", "namespace": "argocd", "name": "db"}
		return http.StatusOK, map[string]any{
			"manager": map[string]any{"state": "agree", "lead": app, "direct": map[string]any{"recorders": []any{app}}},
			"policy":  map[string]any{"tool": "argocd", "auto": true, "selfHeal": true},
			"paths":   []any{map[string]any{"path": "spec.nodeMaintenanceWindow.inProgress", "lastApplied": "present"}}}
	})
	dl := pgOpsOpen(h, pgOpsTarget, "unsetMaintenance", nil)
	h.wantTexts("the guard", "Argo CD Application argocd/db will revert this change.")
	h.click("Lift maintenance")
	if len(h.postsOf(pgOpsCluster+"/actions/unsetMaintenance")) != 0 {
		t.Fatal("sent without the acknowledgement")
	}
	dl.guard.acked = true
	h.settle()
	h.click("Lift maintenance")
	if len(h.postsOf(pgOpsCluster+"/actions/unsetMaintenance")) != 1 {
		t.Fatal("not sent after the acknowledgement")
	}
}

func TestCNPGGuardVerdicts(t *testing.T) {
	yes := true
	app := topology.ResourceRef{Kind: "Application", Group: "argoproj.io", Namespace: "argocd", Name: "db"}
	managed := func(p pgOpPolicy, path pgOpPath) *pgOpEvidence {
		path.Path = "spec.suspend"
		return &pgOpEvidence{Manager: &topology.ManagerAnswer{State: "agree", Lead: &app, Direct: topology.ManagerEvidence{Recorders: []topology.ResourceRef{app}}},
			Policy: &p, Paths: []pgOpPath{path}}
	}
	spec := pgOpScope{kind: "spec", paths: []string{"spec.suspend"}}
	for _, tc := range []struct {
		name  string
		scope pgOpScope
		ev    *pgOpEvidence
		err   error
		want  pgOpLevel
	}{
		{"a status write", pgOpScope{kind: "status"}, nil, errors.New("down"), pgOpNone},
		{"nothing manages it", spec, &pgOpEvidence{Manager: &topology.ManagerAnswer{State: "none"}}, nil, pgOpNone},
		{"evidence could not be read", spec, nil, errors.New("down"), pgOpMayRevert},
		{"a new object", pgOpScope{kind: "create-child"}, managed(pgOpPolicy{}, pgOpPath{}), nil, pgOpInfo},
		{"self-heal sets the field", spec, managed(pgOpPolicy{SelfHeal: &yes}, pgOpPath{LastApplied: "present"}), nil, pgOpWillRevert},
		{"no self-heal", spec, managed(pgOpPolicy{Auto: &yes}, pgOpPath{LastApplied: "present"}), nil, pgOpMayRevert},
		{"not known to be declared", spec, managed(pgOpPolicy{SelfHeal: &yes}, pgOpPath{LastApplied: "absent"}), nil, pgOpMayRevert},
		{"the field is ignored", spec, managed(pgOpPolicy{SelfHeal: &yes}, pgOpPath{LastApplied: "present", Ignored: "effective"}), nil, pgOpInfo},
	} {
		if got := pgOpGuardVerdict(tc.scope, tc.ev, tc.err); got.level != tc.want {
			t.Errorf("%s: %+v, want level %d", tc.name, got, tc.want)
		}
	}
}

// ---- Following

func pgOpsSeen(at time.Time, f *cnpgsvc.CNPGClusterFacts, ha *cnpgsvc.CNPGClusterHAResponse, rt *cnpgsvc.CNPGClusterRuntimeResponse) pgOpSeen {
	r := pgOpRead{at: at, uid: "u1"}
	return pgOpSeen{now: at, identity: r, facts: f, ha: ha, runtime: rt, factsRead: r, haRead: r, runtimeRead: r, clusterRead: r, backupsRead: r}
}

func pgOpsDecode[T any](t *testing.T, v any) *T {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

func TestCNPGSwitchoverIsFollowedToTheEnd(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	o := &pgOp{kind: "switchover", label: "Switchover to b", clusterUID: "u1", target: "b", base: pgOpBaseline{primary: "a"}, started: start, progressed: start, state: pgOpRequested}
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	ha := func(rw string) *cnpgsvc.CNPGClusterHAResponse {
		return pgOpsDecode[cnpgsvc.CNPGClusterHAResponse](t, map[string]any{"pods": map[string]any{"state": "ok"}, "rwEndpoints": map[string]any{"state": "ok", "pods": []string{rw}}})
	}
	rt := func(role string) *cnpgsvc.CNPGClusterRuntimeResponse {
		return pgOpsDecode[cnpgsvc.CNPGClusterRuntimeResponse](t, map[string]any{"permission": map[string]any{"proxy": "allowed"},
			"instances": []any{map[string]any{"pod": "a", "role": "replica", "status": map[string]any{"state": "ok", "roleDetail": role}}}})
	}
	facts := func(primary, target, phase string) *cnpgsvc.CNPGClusterFacts {
		return &cnpgsvc.CNPGClusterFacts{CurrentPrimary: primary, TargetPrimary: target, Phase: phase}
	}
	for _, step := range []struct {
		seen pgOpSeen
		want pgOpState
	}{
		{pgOpsSeen(at(-2), facts("b", "b", pgOpHealthy), ha("b"), rt("streaming")), pgOpRequested}, // read before the request
		{pgOpsSeen(at(5), facts("a", "b", "Switchover in progress"), ha("a"), rt("")), pgOpObserved},
		{pgOpsSeen(at(20), facts("b", "b", "Switchover in progress"), ha("a"), rt("stopped")), pgOpProgressing},
		{pgOpsSeen(at(700), facts("b", "b", "Switchover in progress"), ha("a"), rt("stopped")), pgOpStalled},
		{pgOpsSeen(at(720), facts("b", "b", pgOpHealthy), ha("b"), rt("streaming")), pgOpCompleted},
	} {
		o.advance(step.seen)
		if o.state != step.want {
			t.Fatalf("at %s: %s (%s), want %s; steps %v", step.seen.now.Sub(start), o.state, o.detail, step.want, o.steps)
		}
	}
	if o.followed() || !strings.Contains(o.handoff(), "[observed] b is the primary") {
		t.Errorf("handoff %s", o.handoff())
	}
}

func TestCNPGOperationVerdicts(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	later := start.Add(time.Minute + time.Second)
	fenced := &cnpgsvc.CNPGClusterFacts{}
	fenced.FencedInstances.Instances = []string{"a"}
	recreated := pgOpsSeen(later, &cnpgsvc.CNPGClusterFacts{}, nil, nil)
	recreated.identity.uid = "u2"
	backup := func(phase string) pgOpSeen {
		s := pgOpsSeen(later, nil, nil, nil)
		s.backupsOK = true
		s.backups = []map[string]any{{"metadata": map[string]any{"name": "b1", "namespace": "pg"}, "status": map[string]any{"phase": phase, "error": "no space"}}}
		return s
	}
	denied := backup("completed")
	denied.backupsOK = false
	for _, tc := range []struct {
		name string
		op   pgOp
		seen pgOpSeen
		want pgOpState
		ends bool
	}{
		{"another standby won", pgOp{kind: "switchover", target: "b", base: pgOpBaseline{primary: "a"}},
			pgOpsSeen(later, &cnpgsvc.CNPGClusterFacts{CurrentPrimary: "c"}, nil, nil), pgOpFailed, true},
		{"the Cluster was recreated", pgOp{kind: "restart"}, recreated, pgOpSuperseded, true},
		{"a recorded fence is all there is", pgOp{kind: "fence", base: pgOpBaseline{instances: []string{"a"}}}, pgOpsSeen(later, fenced, nil, nil), pgOpUnobservable, true},
		{"a reload is never reported", pgOp{kind: "reload"}, pgOpsSeen(later, fenced, nil, nil), pgOpUnobservable, true},
		{"maintenance recorded", pgOp{kind: "setMaintenance"},
			pgOpsSeen(later, &cnpgsvc.CNPGClusterFacts{Maintenance: cnpgsvc.CNPGMaintenanceFacts{InProgress: true}}, nil, nil), pgOpCompleted, true},
		{"a failed backup", pgOp{kind: "backup", target: "b1"}, backup("failed"), pgOpFailed, true},
		{"a running backup", pgOp{kind: "backup", target: "b1"}, backup("running"), pgOpProgressing, false},
		{"backups not readable", pgOp{kind: "backup", target: "b1"}, denied, pgOpUnobservable, false},
	} {
		o := tc.op
		o.namespace, o.clusterUID, o.started, o.progressed, o.state = "pg", "u1", start, start, pgOpRequested
		o.advance(tc.seen)
		if o.state != tc.want || o.followed() == tc.ends {
			t.Errorf("%s: %s (%s), followed %v", tc.name, o.state, o.detail, o.followed())
		}
	}
}

func TestCNPGNewerOperationSupersedesTheOlder(t *testing.T) {
	s := &cnpgOpsState{}
	at := time.Now()
	mk := func(kind, cluster string) *pgOp { return &pgOp{kind: kind, label: kind, cluster: cluster, started: at} }
	s.ops = []*pgOp{mk("hibernate", "a"), mk("hibernate", "b"), mk("backup", "a")}
	pgOpSupersede(s.ops, mk("rehydrate", "a"))
	if s.ops[0].state != pgOpSuperseded || s.ops[1].state == pgOpSuperseded || s.ops[2].state == pgOpSuperseded {
		t.Errorf("states %s %s %s", s.ops[0].state, s.ops[1].state, s.ops[2].state)
	}
	s.ops[2].finished = at.Add(-time.Hour)
	if s.prune(at); len(s.ops) != 2 {
		t.Errorf("%d kept", len(s.ops))
	}
}

func pgOpsPage(t *testing.T) *harness {
	t.Helper()
	h := pgOpsHarness(t)
	h.app.openDetail(h.app.cnpgKindItem("Cluster"), "pg", "pg-healthy")
	h.settle()
	h.app.openFull(tabOverview)
	h.settle()
	return h
}

func TestCNPGTrackerFollowsOnTheClusterPage(t *testing.T) {
	h := pgOpsPage(t)
	dl := pgOpsOpen(h, pgOpsTarget, "setMaintenance", nil)
	dl.typed = "pg-healthy"
	h.settle()
	caps := pgOpsCaps()
	caps.Facts.Maintenance.InProgress = true
	h.route(pgOpsCluster+"/capabilities", caps)
	h.click("Set maintenance")
	ops := h.app.cnpgOps.ops
	if len(ops) != 1 || ops[0].clusterUID != "pg-healthy-uid" || ops[0].context != "kind-demo" {
		t.Fatalf("followed %+v", ops)
	}
	h.until("the window", func() bool { return ops[0].state == pgOpCompleted })
	h.settle()
	h.click("Operations on this cluster")
	h.wantTexts("the list", "Operations in this window", "Set node maintenance", "Maintenance window is in progress", "completed")
	h.click("Dismiss Set node maintenance")
	if len(h.app.cnpgOps.ops) != 0 {
		t.Error("not dismissed")
	}
}

// ---- Beside the writes

func TestCNPGDefaultStandbyIsTheClosest(t *testing.T) {
	caps, rt := pgOpsCaps(), pgOpsDecode[cnpgsvc.CNPGClusterRuntimeResponse](t, pgOpsRuntime())
	if got := pgOpDefaultStandby(pgOpStandbys(&caps, rt)); got != "pg-healthy-3" {
		t.Errorf("picked %q", got)
	}
	caps.InstanceActions["pg-healthy-3"] = cnpgsvc.CNPGInstanceActions{SwitchoverTarget: integration.ActionCapability{Reason: "fenced"}}
	if got := pgOpDefaultStandby(pgOpStandbys(&caps, rt)); got != "pg-healthy-2" {
		t.Errorf("picked %q past a refused one", got)
	}
}

func TestCNPGResizeManifestKeepsTheOtherTablespaces(t *testing.T) {
	cluster := map[string]any{"metadata": map[string]any{"name": "db", "namespace": "pg"}, "spec": map[string]any{"instances": 3,
		"tablespaces": []any{map[string]any{"name": "a", "owner": map[string]any{"name": "app"}, "storage": map[string]any{"size": "1Gi", "storageClass": "fast"}},
			map[string]any{"name": "b", "storage": map[string]any{"size": "2Gi"}}}}}
	got := pgOpResizeManifest(cluster, cnpgsvc.CNPGStorageTarget{Role: "PG_TABLESPACE", Tablespace: "a", Field: "spec.tablespaces[a].storage.size"}, "5Gi")
	spaces := list(got, "spec", "tablespaces")
	if len(spaces) != 2 || str(spaces[0], "storage", "size") != "5Gi" || str(spaces[0], "storage", "storageClass") != "fast" ||
		str(spaces[0], "owner", "name") != "app" || str(spaces[1], "storage", "size") != "2Gi" {
		t.Errorf("tablespaces %v", spaces)
	}
	if str(list(cluster, "spec", "tablespaces")[0], "storage", "size") != "1Gi" {
		t.Error("the object read was changed")
	}
	got = pgOpResizeManifest(cluster, cnpgsvc.CNPGStorageTarget{Role: "PG_WAL", Field: "spec.walStorage.pvcTemplate.resources.requests.storage"}, "5Gi")
	if spec, _ := got["spec"].(map[string]any); str(got, "spec", "walStorage", "pvcTemplate", "resources", "requests", "storage") != "5Gi" || len(spec) != 1 {
		t.Errorf("manifest %v", got)
	}
}

func TestCNPGResizeLeadsToTheManifest(t *testing.T) {
	h := pgOpsHarness(t)
	h.route(pgOpsCluster+"/storage", map[string]any{"expansion": map[string]any{"targets": []any{map[string]any{"role": "PG_DATA", "field": "spec.storage.size", "declared": "10Gi"}}}})
	dl := pgOpsOpen(h, pgOpsTarget, "resize", map[string]string{"role": "data"})
	dl.size = "5Gi"
	h.settle()
	h.wantTexts("a smaller size", "CloudNativePG only grows volumes; enter more than 10Gi.")
	h.click("Review manifest")
	if h.app.creating != nil {
		t.Fatal("took a smaller size")
	}
	dl.size = "20Gi"
	h.settle()
	h.click("Review manifest")
	if d := h.app.creating; d == nil || d.opts.create || !strings.Contains(d.code.Buffer.String(), "size: 20Gi") {
		t.Fatalf("dialog %+v", d)
	}
}

func TestCNPGReportAsksForWhatWasChosen(t *testing.T) {
	h := pgOpsHarness(t)
	h.route(pgOpsCluster+"/report", "zip")
	var name, text string
	h.app.SaveText = func(n, s string) (string, error) { name, text = n, s; return "C:/reports/" + n, nil }
	h.app.openCNPGAction(pgOpsTarget, "report", nil)
	h.settle()
	h.wantTexts("the dialog", "Include Pod logs", "The bundle is capped at 32 MiB; anything past that is listed as skipped.")
	h.wantNoTexts("without logs", "Keep query text")
	h.app.cnpgOps.report.logs = true
	h.settle()
	h.wantTexts("with logs", "Keep query text")
	h.click("Download")
	h.until("the file", func() bool { return h.app.cnpgOps.report == nil })
	if !strings.HasPrefix(name, "cnpg-report-pg-pg-healthy-") || !strings.HasSuffix(name, ".zip") || !strings.Contains(text, "zip") {
		t.Errorf("saved %q %q", name, text)
	}
}

func TestCNPGCreateReviewsTheManifestAndOnlyCreates(t *testing.T) {
	h := pgOpsHarness(t)
	h.app.openCNPGCreate()
	h.settle()
	h.wantTexts("the form", "Cluster name must not be empty.", "An existing Cluster will not be updated. This does not change the namespace filter.")
	h.click("Review manifest")
	if h.app.creating != nil {
		t.Fatal("went on without a name")
	}
	cr := h.app.cnpgOps.create
	want := pgRecFields{name: "orders", namespace: "pg", instances: "3", size: "20Gi"}
	cr.fields = want
	h.settle()
	h.click("Review manifest")
	d := h.app.creating
	if d == nil || !d.opts.create || !d.locked {
		t.Fatalf("dialog %+v", d)
	}
	if f := pgRecFieldsOf(pgRecDraft(d.code.Buffer.String())); f != want {
		t.Errorf("manifest fields %+v", f)
	}
	// Edits made in the YAML survive the way back.
	d.code.Buffer.Set(strings.Replace(d.code.Buffer.String(), "20Gi", "40Gi", 1) + "# mine\n")
	h.click("Back to cluster setup")
	if h.app.cnpgOps.create != cr || cr.fields.size != "40Gi" {
		t.Fatalf("back with %+v", cr.fields)
	}
	cr.fields.name = "invoices"
	h.settle()
	h.click("Review manifest")
	if text := h.app.creating.code.Buffer.String(); !strings.Contains(text, "# mine") || !strings.Contains(text, "name: invoices") {
		t.Errorf("manifest %s", text)
	}
}

func TestCNPGPSQLOpensOnTheReviewedPod(t *testing.T) {
	h := pgOpsHarness(t)
	caps := pgOpsCaps()
	caps.InstanceActions["pg-healthy-2"] = cnpgsvc.CNPGInstanceActions{Psql: integration.ActionCapability{Reason: "The instance is fenced"}}
	h.route(pgOpsCluster+"/capabilities", caps)
	h.app.openCNPGAction(pgOpsTarget, "psql", map[string]string{"instance": "pg-healthy-2"})
	h.settle()
	h.wantTexts("a refusal", "psql was not opened: The instance is fenced")
	if len(h.app.dock.tabs) != 0 {
		t.Fatalf("%d tabs", len(h.app.dock.tabs))
	}
	h.app.openCNPGAction(pgOpsTarget, "psql", nil)
	h.until("the tab", func() bool { return len(h.app.dock.tabs) == 1 })
	if tab := h.app.dock.tabs[0]; tab.pod != "pg-healthy-1" || tab.uid != "pg-healthy-1-uid" || tab.container != "postgres" || tab.program != "psql" {
		t.Fatalf("tab %+v", tab)
	}
}

func TestCNPGRestoreBlockers(t *testing.T) {
	b := func(phase, method, id string) map[string]any {
		return map[string]any{"spec": map[string]any{"method": method}, "status": map[string]any{"phase": phase, "backupId": id}}
	}
	got := []string{pgOpRestoreBlocker(b("running", "", "")), pgOpRestoreBlocker(b("completed", "plugin", "")),
		pgOpRestoreBlocker(b("completed", "plugin", "1")), pgOpRestoreBlocker(b("completed", "volumeSnapshot", ""))}
	if !slices.Equal(got, []string{"Only a completed Backup can be restored", "The Backup records no backup ID, which a plugin restore needs", "", ""}) {
		t.Errorf("%q", got)
	}
}

func TestCNPGInstanceMenuOpensTheOperationOnThatPod(t *testing.T) {
	h := pgOpsPage(t)
	h.page(tabPGReplication)
	h.until("the instances", func() bool { return h.tt.HasText("Promote") })
	for _, absent := range []string{"Promote pg-healthy-1", "Destroy pg-healthy-1"} {
		if h.tt.HasText(absent) {
			t.Errorf("the primary offers %q", absent)
		}
	}
	h.click("Restart pg-healthy-1")
	if dl := h.app.cnpgOps.dl; dl == nil || dl.verb != "restartInstance" || dl.params["instance"] != "pg-healthy-1" {
		t.Fatalf("opened %+v", dl)
	}
	h.app.cnpgOps.dl = nil
	h.settle()
	h.click("Promote pg-healthy-3")
	if dl := h.app.cnpgOps.dl; dl == nil || dl.verb != "switchover" || dl.pick != "pg-healthy-3" {
		t.Fatalf("opened %+v", dl)
	}
}
