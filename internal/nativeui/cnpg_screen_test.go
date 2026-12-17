package nativeui

import (
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

func pgScreenObj(kind, name string, spec, status map[string]any) map[string]any {
	return map[string]any{"apiVersion": "postgresql.cnpg.io/v1", "kind": kind,
		"metadata": map[string]any{"name": name, "namespace": "pg", "generation": float64(2)}, "spec": spec, "status": status}
}

func pgScreenOn(cluster string, more map[string]any) map[string]any {
	out := map[string]any{"cluster": map[string]any{"name": cluster}}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func pgScreenPtr[T any](v T) *T { return &v }

// pgScreenWS is the fixture with declarations, a logical path, poolers and
// catalogs.
func pgScreenWS() cnpgWorkspace {
	ws := cnpgFixture()
	cluster := ws.Objects["clusters"][0]
	cluster["spec"] = map[string]any{"instances": float64(2), "imageCatalogRef": map[string]any{"kind": "ImageCatalog", "name": "pg-images", "major": float64(17)},
		"managed":          map[string]any{"roles": []any{map[string]any{"name": "app"}, map[string]any{"name": "old", "ensure": "absent"}}},
		"externalClusters": []any{map[string]any{"name": "source", "connectionParameters": map[string]any{"host": "pg-wal-rw.pg.svc", "dbname": "shop"}}}}
	cluster["status"].(map[string]any)["managedRolesStatus"] = map[string]any{"byStatus": map[string]any{"reconciled": []any{"app"}},
		"cannotReconcile": map[string]any{"old": []any{"role owns objects"}}}
	ws.Objects["databases"] = []map[string]any{
		pgScreenObj("Database", "shop-db", pgScreenOn("pg-wal", map[string]any{"name": "shop", "owner": "app"}), map[string]any{"applied": true, "observedGeneration": float64(2)}),
		pgScreenObj("Database", "billing", pgScreenOn("pg-healthy", map[string]any{"name": "billing"}), map[string]any{"applied": true, "observedGeneration": float64(1)}),
	}
	ws.Objects["publications"] = []map[string]any{pgScreenObj("Publication", "orders", pgScreenOn("pg-wal", map[string]any{"name": "orders_pub", "dbname": "shop"}), map[string]any{"applied": true})}
	ws.Objects["subscriptions"] = []map[string]any{pgScreenObj("Subscription", "orders-sub",
		pgScreenOn("pg-healthy", map[string]any{"name": "orders_sub", "dbname": "app", "publicationName": "orders_pub", "externalClusterName": "source"}),
		map[string]any{"applied": false, "message": "could not connect to the publisher"})}
	ws.Objects["poolers"] = []map[string]any{pgScreenObj("Pooler", "shop-rw", pgScreenOn("pg-wal", map[string]any{"type": "rw", "instances": float64(2), "pgbouncer": map[string]any{"poolMode": "transaction"}}), nil)}
	ws.Objects["imageCatalogs"] = []map[string]any{pgScreenObj("ImageCatalog", "pg-images",
		map[string]any{"images": []any{map[string]any{"major": float64(17), "image": "ghcr.io/cloudnative-pg/postgresql:17.5"}}}, nil)}
	return ws
}

func TestPgScreenRowStatusLeadsWithTheWorstProblem(t *testing.T) {
	warn, crit := cnpgProblem{Title: "disk", Severity: cnpgWarning}, cnpgProblem{Title: "WAL", Severity: cnpgCritical}
	for _, tc := range []struct {
		name string
		row  cnpgFleetRow
		want string
		tone Tone
		unk  bool
	}{
		{"critical wins over an earlier warning", cnpgFleetRow{Attention: true, Problems: []cnpgProblem{warn, crit}}, "Critical: WAL (+1 more)", ToneUnhealthy, false},
		{"warning", cnpgFleetRow{Attention: true, Problems: []cnpgProblem{warn}}, "Needs attention: disk", ToneDegraded, false},
		{"unknown phase is not healthy", cnpgFleetRow{Status: fact{Text: "Odd", Unknown: true}}, "Status unknown · CNPG phase: Odd", ToneNeutral, true},
		{"a posture finding alone is no concern", cnpgFleetRow{Status: fact{Text: "Healthy", Tone: ToneHealthy}, Problems: []cnpgProblem{{Title: "x", Severity: cnpgPosture}}},
			"No concerns detected in what Radar read · CNPG phase: Healthy", ToneHealthy, false},
		{"unhealthy phase", cnpgFleetRow{Status: fact{Text: "Upgrading", Tone: ToneDegraded}}, "No concerns detected, but the cluster is not healthy · CNPG phase: Upgrading", ToneDegraded, false},
	} {
		if f := pgScreenRowStatus(&tc.row); f.Text != tc.want || !tc.unk && f.Tone != tc.tone || f.Unknown != tc.unk {
			t.Errorf("%s: %+v", tc.name, f)
		}
	}
}

func TestPgScreenCountsOverPartialReadsAreFloors(t *testing.T) {
	f := cnpgFleet{Rows: make([]cnpgFleetRow, 2)}
	if got := pgScreenClustersSub(&f, "kiri"); got != "2 PostgreSQL clusters · 0 need attention · kiri" {
		t.Errorf("complete: %q", got)
	}
	f.Incomplete = []string{"clusters"}
	if got := pgScreenClustersSub(&f, ""); got != "≥2 PostgreSQL clusters · Needs attention: unknown" {
		t.Errorf("partial: %q", got)
	}
	f.Attention, f.Counts = 1, map[string]int{"pooling": 2}
	for _, tc := range []struct {
		tab        string
		measured   bool
		incomplete []string
		label      string
		title      string
	}{
		{cnpgTabClusters, true, nil, "1", "1 clusters need attention."},
		{cnpgTabClusters, false, nil, "≥1", "At least 1 clusters need attention." + pgScreenUnmeasured},
		{cnpgTabPooling, false, nil, "2", "2 clusters with Pooler problems."},
		{cnpgTabPooling, false, []string{"poolers"}, "≥2", "At least 2 clusters with Pooler problems. Some CloudNativePG data is not readable, so this is a lower bound."},
		{cnpgTabBackups, true, nil, "", ""},
		{cnpgTabBackups, true, []string{"backups"}, "–", "Unknown: some CloudNativePG data could not be read."},
		{cnpgTabOperator, true, []string{"backups"}, "", ""},
	} {
		f.Incomplete = tc.incomplete
		if got := pgScreenAttention(&f, tc.tab, tc.measured); got.label != tc.label || got.title != tc.title {
			t.Errorf("%s: %+v", tc.tab, got)
		}
	}
	f.Attention, f.Incomplete = 0, nil
	if got := pgScreenAttention(&f, cnpgTabClusters, false); got.label != "–" || !strings.HasPrefix(got.title, "None found in the workspace read.") {
		t.Errorf("unmeasured zero: %+v", got)
	}
}

func TestPgScreenPoolerFacts(t *testing.T) {
	dep := func(state string, ready, want int32) *cnpgsvc.CNPGPoolerDeploymentFact {
		return &cnpgsvc.CNPGPoolerDeploymentFact{Name: "d", State: state, ReadyReplicas: &ready, Replicas: &want}
	}
	for _, tc := range []struct {
		d    *cnpgsvc.CNPGPoolerDeploymentFact
		text string
		tone Tone
		unk  bool
	}{
		{nil, "Unknown", ToneNeutral, true}, {dep("unreadable", 0, 0), "Unknown", ToneNeutral, true}, {dep("missing", 0, 0), "No Deployment", ToneUnhealthy, false},
		{dep("ok", 0, 2), "0/2 ready", ToneUnhealthy, false}, {dep("ok", 1, 2), "1/2 ready", ToneDegraded, false}, {dep("ok", 2, 2), "2/2 ready", ToneHealthy, false},
		{dep("ok", 0, 0), "Scaled to zero", ToneNeutral, false},
	} {
		if f := pgScreenPoolerReadiness(tc.d); f.Text != tc.text || f.Unknown != tc.unk || !tc.unk && f.Tone != tc.tone {
			t.Errorf("%+v: %+v", tc.d, f)
		}
	}
	pod := func(state string, waiting *float64) cnpgsvc.CNPGPoolerPodRuntime {
		return cnpgsvc.CNPGPoolerPodRuntime{Pod: "p", CNPGRuntimeSource: cnpgsvc.CNPGRuntimeSource{State: state},
			CNPGPoolerPodFacts: &cnpgsvc.CNPGPoolerPodFacts{Pools: []cnpgsvc.CNPGPoolerPool{{ClWaiting: waiting}}}}
	}
	gone := cnpgsvc.CNPGPoolerPodRuntime{Pod: "q", CNPGRuntimeSource: cnpgsvc.CNPGRuntimeSource{State: "unavailable"}}
	for _, tc := range []struct {
		name string
		pods []cnpgsvc.CNPGPoolerPodRuntime
		want string
	}{
		{"all read", []cnpgsvc.CNPGPoolerPodRuntime{pod("ok", pgScreenPtr(3.0))}, "3"},
		{"a Pod missing", []cnpgsvc.CNPGPoolerPodRuntime{pod("ok", pgScreenPtr(3.0)), gone}, "≥3"},
		{"a floor of zero", []cnpgsvc.CNPGPoolerPodRuntime{pod("ok", pgScreenPtr(0.0)), gone}, "Unknown"},
		{"not reported", []cnpgsvc.CNPGPoolerPodRuntime{pod("ok", nil)}, "Unknown"},
		{"zero", []cnpgsvc.CNPGPoolerPodRuntime{pod("ok", pgScreenPtr(0.0))}, "0"},
	} {
		if f := pgScreenPoolerPressure(pgScreenPoolerCoverage(tc.pods), pgScreenPoolerWaiting); f.Text != tc.want {
			t.Errorf("%s: %+v", tc.name, f)
		}
	}
}

func TestPgScreenSchedulerCause(t *testing.T) {
	for in, want := range map[string]string{
		"0/3 nodes are available: 1 node(s) had untolerated taint {a: b, c}, 2 Insufficient cpu. preemption: none": "1 node has taints the Pod does not tolerate; 2 nodes do not have enough CPU",
		"0/2 nodes are available: 2 Insufficient memory.":                                                          "both nodes do not have enough memory",
		"0/3 nodes are available: 3 Too many pods.":                                                                "all nodes have reached their Pod limit",
		"pod has unbound immediate PersistentVolumeClaims":                                                         "a required volume claim is not bound",
		"0/1 nodes are available: 1 node(s) were unschedulable, a [b, c].":                                         "1 node(s) were unschedulable; a [b, c]",
	} {
		if got := pgScreenSchedulerCause(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestPgScreenOperatorState(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	full := map[string]integration.KindCoverage{"deployments": {State: "full"}, "services": {State: "full"}}
	ok := integration.ReadSource{State: "ok"}
	base := func() *cnpgsvc.CNPGOperatorResponse {
		d := cnpgsvc.CNPGOperatorDiagnosis{Namespace: "cnpg-system"}
		d.Leader.ReadSource = ok
		d.Webhooks = []cnpgsvc.CNPGOperatorWebhookConfig{{Name: "cnpg-validating", ReadSource: ok, Webhooks: []cnpgsvc.CNPGOperatorWebhook{{FailurePolicy: "Fail", Service: "cnpg-system/hook"}}}}
		d.Services = []cnpgsvc.CNPGOperatorWebhookService{{Namespace: "cnpg-system", Name: "hook", ReadSource: ok, ReadyEndpoints: pgScreenPtr(1)}}
		return &cnpgsvc.CNPGOperatorResponse{Coverage: full, Diagnosis: []cnpgsvc.CNPGOperatorDiagnosis{d},
			Components: []cnpgsvc.CNPGOperatorComponent{{Role: "operator", ReadyReplicas: pgScreenPtr(int32(1)), Replicas: pgScreenPtr(int32(1)), Pods: []cnpgsvc.CNPGOperatorComponentPod{{Name: "op"}}}}}
	}
	text := func(s pgScreenOperatorState) string {
		var parts []string
		for _, c := range s.concerns {
			parts = append(parts, "!"+c.Text)
		}
		return strings.Join(parts, "|") + " // " + strings.Join(s.confirmed, ", ") + " // " + strings.Join(s.unread, "|")
	}
	for _, tc := range []struct {
		name string
		edit func(*cnpgsvc.CNPGOperatorResponse)
		has  []string
		not  []string
	}{
		{"all well", func(*cnpgsvc.CNPGOperatorResponse) {}, []string{" // every component is ready, the operator is leading, its webhooks have ready endpoints // "}, []string{"!"}},
		{"scaled to zero", func(r *cnpgsvc.CNPGOperatorResponse) { r.Components[0].Replicas = pgScreenPtr(int32(0)) }, []string{"The operator is scaled to 0: nothing reconciles."}, []string{"every component"}},
		{"stale lease", func(r *cnpgsvc.CNPGOperatorResponse) { r.Diagnosis[0].Leader.Stale = true }, []string{"No operator instance is leading in cnpg-system"}, []string{"the operator is leading"}},
		{"no endpoint", func(r *cnpgsvc.CNPGOperatorResponse) { r.Diagnosis[0].Services[0].ReadyEndpoints = pgScreenPtr(0) }, []string{"every CloudNativePG write is rejected"}, []string{"ready endpoints //"}},
		{"unread webhooks prove nothing", func(r *cnpgsvc.CNPGOperatorResponse) { r.Diagnosis[0].Webhooks[0].State = "denied" },
			[]string{"Admission webhook configurations not read (cnpg-validating)."}, []string{"its webhooks have"}},
		{"denied", func(r *cnpgsvc.CNPGOperatorResponse) {
			*r = cnpgsvc.CNPGOperatorResponse{Coverage: map[string]integration.KindCoverage{"deployments": {State: "denied"}, "services": {State: "full"}}}
		}, []string{"Operator health cannot be assessed with your access: Deployments "}, []string{"every component"}},
		{"recent restart", func(r *cnpgsvc.CNPGOperatorResponse) {
			r.Components[0].Pods[0] = cnpgsvc.CNPGOperatorComponentPod{Restarts: 4, LastTermination: &cnpgsvc.CNPGContainerTermination{Reason: "OOMKilled", ExitCode: 137, FinishedAt: "2026-12-14T11:50:00Z"}}
		}, []string{"4 restarts since the Pod was created · last ended 10m ago (OOMKilled, exit 137).", "reports ready right now"}, []string{"every component is ready"}},
	} {
		r := base()
		tc.edit(r)
		got := text(pgScreenOperatorSummary(r, nil, now))
		for _, w := range tc.has {
			if !strings.Contains(got, w) {
				t.Errorf("%s: missing %q in %q", tc.name, w, got)
			}
		}
		for _, w := range tc.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: unexpected %q in %q", tc.name, w, got)
			}
		}
	}
	r := base()
	r.Components = append(r.Components, cnpgsvc.CNPGOperatorComponent{Role: "plugin", PluginName: "barman", ReadyReplicas: pgScreenPtr(int32(0)), Replicas: pgScreenPtr(int32(1))})
	cl := cnpgCluster("pg", map[string]any{"phase": "Cluster cannot proceed to reconciliation due to an error while interacting with plugins"},
		map[string]any{"plugins": []any{map[string]any{"name": "barman"}, map[string]any{"name": "other"}}}, nil)
	s := pgScreenOperatorSummary(r, []cnpgFleetRow{{Namespace: "pg", Name: "pg", Cluster: toUnstructured(cl)}}, now)
	if want := "Cluster pg/pg hit an error talking to a plugin — barman: 0/1 ready; other: no Deployment serving it was found."; s.concerns[0].Text != want {
		t.Errorf("plugin: %q", s.concerns[0].Text)
	}
}

func TestPgScreenDeclarationsGroupByDatabase(t *testing.T) {
	ws := pgScreenWS()
	groups := pgScreenDeclGroups(ws, buildCNPGFleet(ws, time.Now()).Rows, "")
	describe := func(show string) string {
		var out []string
		for _, g := range pgScreenDeclShown(groups, show) {
			out = append(out, "#"+g.cluster)
			for _, b := range pgScreenDeclBlocks(g.items, show) {
				line := cond(b.roles, "roles", b.database) + cond(b.head != nil, "*", "") + ":"
				for _, i := range b.children {
					line += " " + i.pgName + "=" + i.state
				}
				out = append(out, line)
			}
		}
		return strings.Join(out, " ; ")
	}
	// A current spec the operator has not observed is pending though applied.
	if got, want := describe(""), "#pg-healthy ; billing*: ; app: orders_sub=failed ; roles: app=applied old=failed ; #pg-wal ; shop*: orders_pub=applied"; got != want {
		t.Errorf("all\n got %s\nwant %s", got, want)
	}
	if got, want := describe("failed"), "#pg-healthy ; app: orders_sub=failed ; roles: old=failed"; got != want {
		t.Errorf("failed %s", got)
	}
	if got, want := describe("pending"), "#pg-healthy ; billing*:"; got != want {
		t.Errorf("pending %s", got)
	}
	if got := pgScreenDeclGroups(ws, nil, "pg/pg-wal"); len(got) != 1 || got[0].visible {
		t.Errorf("filtered and not visible: %+v", got)
	}
}

func TestPgScreenLogicalPathNeverGuesses(t *testing.T) {
	ws := pgScreenWS()
	clusters, poolers := ws.list("clusters"), ws.list("poolers")
	for host, want := range map[string]string{
		"pg-wal-rw": "pg-wal", "pg-wal-ro.pg": "pg-wal", "pg-wal-r.pg.svc.cluster.local.": "pg-wal", "shop-rw.pg.svc": "pg-wal",
		"pg-wal": "", "pg-wal-rw.other": "", "pg-wal-rw.pg.example.com": "", "": "",
	} {
		if got := pgHAResolvePublisher(host, "pg", clusters, poolers).name; got != want {
			t.Errorf("%q resolves to %q, want %q", host, got, want)
		}
	}
	l := pgHALogicalPathOf(ws.list("subscriptions")[0], clusters, ws.list("publications"), poolers, nil)
	if l.pub == nil || l.pub.GetName() != "orders" || l.pubDB != "shop" || l.slot != "orders_sub" || !strings.HasPrefix(l.failover.Text, "Lost on failover: the publisher does not synchronize") {
		t.Errorf("path %+v", l)
	}
	l.subApplied = at(true)
	read := func(state string, slots ...cnpgsvc.CNPGSlotStatus) loaded[cnpgsvc.CNPGClusterRuntimeResponse] {
		r := loaded[cnpgsvc.CNPGClusterRuntimeResponse]{}
		r.ok = true
		in := cnpgsvc.CNPGInstanceRuntime{Role: "primary"}
		in.Status.State, in.Status.CNPGInstanceStatusFacts = state, &cnpgsvc.CNPGInstanceStatusFacts{Slots: append([]cnpgsvc.CNPGSlotStatus{}, slots...)}
		r.data.Instances = []cnpgsvc.CNPGInstanceRuntime{in}
		return r
	}
	denied := read("ok")
	denied.data.Permission.Proxy = "denied"
	for _, tc := range []struct {
		name string
		r    loaded[cnpgsvc.CNPGClusterRuntimeResponse]
		want string
		tone Tone
		unk  bool
	}{
		{"unread", loaded[cnpgsvc.CNPGClusterRuntimeResponse]{}, "Slot orders_sub: not read", ToneNeutral, true},
		{"denied", denied, "Slot orders_sub: no access (needs get pods/proxy on the publisher)", ToneNeutral, true},
		{"missing", read("ok"), "Slot orders_sub not found on the publisher primary", ToneDegraded, false},
		{"missing in a partial report", read("partial"), "Slot orders_sub: not in the reported slots (report incomplete)", ToneNeutral, true},
		{"inactive", read("ok", cnpgsvc.CNPGSlotStatus{Name: "orders_sub", Type: "logical"}), "Slot orders_sub · logical · inactive", ToneDegraded, false},
		{"lost", read("ok", cnpgsvc.CNPGSlotStatus{Name: "orders_sub", Type: "logical", Active: true, WalStatus: "lost"}), "Slot orders_sub · logical · active · WAL lost", ToneUnhealthy, false},
	} {
		if f := pgHASlotFact(l, pgHASlotsOf(tc.r)); f.Text != tc.want || f.Unknown != tc.unk || !tc.unk && f.Tone != tc.tone {
			t.Errorf("%s: %+v", tc.name, f)
		}
	}
}

// pgScreenHarness shows one screen of the workspace over ws.
func pgScreenHarness(t *testing.T, ws cnpgWorkspace, tab string) *harness {
	t.Helper()
	h := cnpgHarness(t)
	h.route("/api/cnpg/workspace", ws)
	h.route("/api/cnpg/operator", pgScreenOperatorAnswer())
	h.route("/api/cnpg/clusters/pg/pg-wal/runtime", map[string]any{"permission": map[string]any{"proxy": "allowed"}, "instances": []any{map[string]any{"pod": "pg-wal-1", "role": "primary",
		"status": map[string]any{"state": "ok", "isPrimary": true, "slots": []any{map[string]any{"name": "orders_sub", "type": "logical", "active": false, "retainedBytes": 5368709120}}}, "metrics": map[string]any{"state": "ok"}}}})
	h.route("/api/cnpg/poolers/pg/shop-rw/capabilities", map[string]any{"uid": "x", "facts": map[string]any{"deployment": map[string]any{"name": "shop-rw", "state": "ok", "replicas": 2, "readyReplicas": 1}}})
	h.route("/api/cnpg/poolers/pg/shop-rw/runtime", map[string]any{"permission": map[string]any{"proxy": "allowed"}, "pods": []any{
		map[string]any{"pod": "shop-rw-1", "state": "ok", "pools": []any{map[string]any{"database": "shop", "user": "app", "clWaiting": 3, "svActive": 4, "maxwaitSeconds": 1.5}}},
		map[string]any{"pod": "shop-rw-2", "state": "unavailable", "schedulingReason": "0/2 nodes are available: 2 Insufficient cpu."}}})
	h.app.cnpg.openTab(tab, "")
	h.app.showPage(pageCNPG)
	h.settle()
	h.app.loadCNPG()
	h.settle()
	return h
}

func pgScreenOperatorAnswer() map[string]any {
	full, ok := map[string]any{"state": "full"}, func(m map[string]any) map[string]any { m["state"] = "ok"; return m }
	return map[string]any{"coverage": map[string]any{"deployments": full, "services": full},
		"components": []any{
			map[string]any{"role": "operator", "namespace": "cnpg-system", "deployment": "cnpg-controller-manager", "image": "ghcr.io/cloudnative-pg/cloudnative-pg:1.26.0", "version": "1.26.0", "readyReplicas": 1, "replicas": 1,
				"pods": []any{map[string]any{"name": "cnpg-controller-manager-6b9", "ready": true, "restarts": 0}}},
			map[string]any{"role": "plugin", "pluginName": "barman-cloud.cloudnative-pg.io", "namespace": "cnpg-system", "deployment": "barman-cloud", "readyReplicas": 0, "replicas": 1}},
		"config": []any{
			map[string]any{"kind": "ConfigMap", "namespace": "cnpg-system", "name": "cnpg-controller-manager-config", "purpose": "configuration", "exists": true, "readable": true, "data": map[string]any{"INHERITED_LABELS": "team"}},
			map[string]any{"kind": "Secret", "namespace": "cnpg-system", "name": "cnpg-controller-manager-config", "purpose": "configuration"},
			map[string]any{"kind": "ConfigMap", "namespace": "cnpg-system", "name": "cnpg-default-monitoring", "purpose": "monitoring", "exists": true, "readable": true, "data": map[string]any{"queries": "backends:\n  query: SELECT 1\npg_lag:\n  query: SELECT 2\n"}}},
		"diagnosis": []any{map[string]any{"namespace": "cnpg-system", "deployment": "cnpg-controller-manager", "podCoverage": ok(map[string]any{}),
			"leader":          ok(map[string]any{"lease": "db9c8771.cnpg.io", "holderPod": "cnpg-controller-manager-6b9", "holderIsCurrentPod": true, "renewTime": "2026-12-14T00:00:00Z", "leaseDurationSeconds": 15, "transitions": 1}),
			"watch":           map[string]any{"namespaces": []any{"other"}, "source": "WATCH_NAMESPACE on the Deployment"},
			"webhooks":        []any{ok(map[string]any{"kind": "ValidatingWebhookConfiguration", "name": "cnpg-validating", "webhooks": []any{map[string]any{"name": "v", "failurePolicy": "Fail", "caBundleSet": true, "service": "cnpg-system/cnpg-webhook-service"}}})},
			"webhookServices": []any{ok(map[string]any{"namespace": "cnpg-system", "name": "cnpg-webhook-service", "readyEndpoints": 1})},
			"reconcile":       []any{ok(map[string]any{"pod": "cnpg-controller-manager-6b9", "leader": true, "controllers": []any{map[string]any{"controller": "cluster", "errors": 12, "total": 12345}}})},
			"events":          ok(map[string]any{"items": []any{map[string]any{"type": "Warning", "reason": "Unhealthy", "message": "probe failed", "kind": "Pod", "name": "cnpg-controller-manager-6b9", "count": 3}}})}}}
}

func TestPgScreenDeclarationsPage(t *testing.T) {
	h := pgScreenHarness(t, pgScreenWS(), cnpgTabDeclarations)
	h.wantTexts("all declarations", "pg-healthy", "no Database declaration", "Controller error: could not connect to the publisher", "Controller error: role owns objects",
		"awaiting the operator for the current spec", "field of the Cluster", "no GitOps source recorded on any of them", "owner app", "ensure absent",
		"Logical replication", "Slot orders_sub · logical · inactive · retains 5.0 GiB of WAL")
	h.click("Not applied 2")
	h.wantTexts("not applied", "orders_sub")
	h.wantNoTexts("not applied", "· Publication orders", "Logical replication")
	h.click("All declarations")
	h.click("Managed role app")
	if d := h.app.detail; d == nil || d.item.Kind != "Cluster" || d.name != "pg-healthy" {
		t.Errorf("a managed role opens %+v", d)
	}
}

func TestPgScreenDeclarationsDenied(t *testing.T) {
	ws := pgScreenWS()
	for _, k := range []string{"databases", "publications", "subscriptions", "databaseRoles"} {
		ws.Coverage[k] = integration.KindCoverage{State: "denied"}
		delete(ws.Objects, k)
	}
	ws.Objects["clusters"] = ws.Objects["clusters"][1:]
	h := pgScreenHarness(t, ws, cnpgTabDeclarations)
	h.wantNoTexts("denied", "No declarations")
	h.click("Not applied Unknown")
	h.wantTexts("denied", "No declaration in this scope is reported as not applied. Some declarations are not readable with your access.")
}

func TestPgScreenPoolingPage(t *testing.T) {
	h := pgScreenHarness(t, pgScreenWS(), cnpgTabPooling)
	h.wantTexts("pooling", "shop-rw", "1/2 ready", "≥3", "both nodes do not have enough CPU")
}

func TestPgScreenOperatorPage(t *testing.T) {
	h := pgScreenHarness(t, pgScreenWS(), cnpgTabOperator)
	h.wantTexts("operator", "Current state", "Plugin barman-cloud.cloudnative-pg.io has 0 of 1 replicas ready.", "Otherwise: the operator is leading, its webhooks have ready endpoints.",
		"cnpg-controller-manager", "no restarts", "Not reconciled by this operator: pg/pg-wal, pg/pg-healthy, pg/pg-stale", "12,345", "INHERITED_LABELS",
		"Referenced by the operator. Secret contents are not shown here.", "2 queries · ConfigMap cnpg-default-monitoring", "pg-healthy (17)",
		"Used-by lists only clusters you can see; the catalog detail asks the server for every user. Not using a catalog (direct imageName): pg-wal, pg-stale.")
	h.wantNoTexts("folded", "backends:")
	h.app.pgScreens().open["queries:cnpg-system/cnpg-default-monitoring"] = true
	h.tt.Frame()
	h.wantTexts("unfolded", "Inspect ConfigMap cnpg-default-monitoring →")
	h.app.pgScreenOpenPage("Deployment", "apps", "cnpg-system", "cnpg-controller-manager", tabLogs)
	h.settle()
	if d := h.app.detail; d == nil || d.item.Kind != "Deployment" || d.tab != tabLogs {
		t.Errorf("operator logs open %+v", d)
	}
}

func TestPgScreenOperatorFailure(t *testing.T) {
	h := cnpgHarness(t)
	h.route("/api/cnpg/workspace", pgScreenWS())
	h.app.cnpg.openTab(cnpgTabOperator, "")
	h.app.showPage(pageCNPG)
	h.settle()
	h.wantTexts("failed", "Image catalogs")
	if !strings.Contains(h.allText(), "Operator details could not be loaded: ") {
		t.Errorf("texts %q", h.tt.Texts())
	}
}

func TestPgScreenNotInstalledAndUnreadable(t *testing.T) {
	ws := cnpgWorkspace{Installed: true, Coverage: map[string]integration.KindCoverage{"clusters": {State: "denied"}}}
	h := pgScreenHarness(t, ws, cnpgTabClusters)
	h.wantTexts("denied", "No access to PostgreSQL clusters")
	h.wantNoTexts("denied", "All clusters 0")
}

func TestPgScreenSidebar(t *testing.T) {
	h := cnpgHarness(t)
	h.route("/api/cnpg/workspace", pgScreenWS())
	h.app.setKind("pods")
	h.settle()
	h.wantTexts("another kind", "Databases", "CloudNativePG", "≥2")
	h.wantNoTexts("another kind", "Declarations")
	h.click("Databases CloudNativePG")
	if h.app.page != pageCNPG || h.app.cnpg.tab != cnpgTabClusters {
		t.Fatalf("page %q tab %q", h.app.page, h.app.cnpg.tab)
	}
	h.wantTexts("the workspace", "Declarations", "Pooling", "Operator")
	h.click("Pooling")
	if h.app.cnpg.tab != cnpgTabPooling {
		t.Errorf("tab %q", h.app.cnpg.tab)
	}
}

func TestPgScreenClustersRowActions(t *testing.T) {
	ws := pgScreenWS()
	ws.Issues = append(ws.Issues, cnpgsvc.CNPGWorkspaceIssue{ID: "p", Severity: "warning", Kind: "Pod", Namespace: "pg", Name: "pg-wal-2", Reason: "CrashLoopBackOff", Message: "crash looping"})
	h := pgScreenHarness(t, ws, cnpgTabClusters)
	h.app.trackPGOp(&pgOp{kind: "restart", label: "Restart another incarnation", context: h.app.context, namespace: "pg", cluster: "pg-wal", clusterUID: "old-uid"})
	h.app.trackPGOp(&pgOp{kind: "restart", label: "Restart pg-wal", context: h.app.context, namespace: "pg", cluster: "pg-wal", clusterUID: "pg-wal-uid"})
	h.tt.Frame()
	h.wantTexts("followed", "Restart pg-wal", "· requested", "This window · not yet checked")
	h.wantNoTexts("followed", "Restart another incarnation")
	h.click("No backup destination 1")
	h.wantTexts("posture", "pg-healthy")
	h.wantNoTexts("posture", "Open pg-wal")
	h.click("No backup destination 1")
	h.click("Needs attention 1")
	h.wantNoTexts("attention", "Open pg-healthy")
	var row *cnpgFleetRow
	for i := range h.app.cnpg.fleet.Rows {
		if h.app.cnpg.fleet.Rows[i].Name == "pg-wal" {
			row = &h.app.cnpg.fleet.Rows[i]
		}
	}
	h.app.pgScreenOpenProblems(row)
	if d := h.app.detail; d == nil || !d.full || !d.open["cnpg-problems/pg-wal/overview"] {
		t.Errorf("the problems open %+v", d)
	}
	h.app.pgScreenOpenLogs(row)
	if d := h.app.detail; d == nil || d.tab != tabLogs || d.pg().logs.wantPod != "pg-wal-2" {
		t.Errorf("the logs are not on the Pod in trouble")
	}
	h.settle()
}

func TestPgScreenSidebarFilter(t *testing.T) {
	h := cnpgHarness(t)
	for filter, want := range map[string]string{
		"databases": "Clusters,Backups,Declarations,Pooling,Operator|", "pool": "Pooling|Pooler", "operator": "Operator|", "deploy": "|",
		"": "Clusters,Backups,Declarations,Pooling,Operator|Backup,Pooler,ScheduledBackup",
	} {
		screens, kinds := h.app.pgScreenNavShown(filter)
		var names []string
		for _, k := range kinds {
			names = append(names, k.Kind)
		}
		if got := strings.Join(screens, ",") + "|" + strings.Join(names, ","); got != want {
			t.Errorf("%q shows %q, want %q", filter, got, want)
		}
	}
}
