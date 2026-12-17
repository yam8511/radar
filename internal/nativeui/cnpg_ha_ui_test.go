package nativeui

import (
	"slices"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

func pgHAItem(kind, resource, group string) KindItem {
	return KindItem{Resource: resource, Kind: kind, Group: group, Version: "v1", Label: kind, CRD: true}
}

// pgHAHarness serves one namespace with every kind the summaries read: a
// publisher, a subscriber and what belongs to them.
func pgHAHarness(t *testing.T) *harness {
	t.Helper()
	h := cnpgHarness(t)
	since := time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)
	obj := func(s string) map[string]any { return pgHAObject(t, strings.ReplaceAll(s, "SINCE", since)) }
	main := obj(`{"kind":"Cluster","metadata":{"name":"main","namespace":"pg","uid":"main-uid","creationTimestamp":"SINCE"},
		"spec":{"instances":3,"imageName":"pg:17","plugins":[{"name":"barman-cloud.cloudnative-pg.io","enabled":true,"isWALArchiver":true,"parameters":{"barmanObjectName":"store"}}],
			"storage":{"size":"10Gi"},"managed":{"roles":[{"name":"reporting"}]}},
		"status":{"phase":"Cluster in healthy state","readyInstances":2,"currentPrimary":"main-1","instanceNames":["main-1","main-2","main-3"],"pgDataImageInfo":{"majorVersion":17},
			"conditions":[{"type":"Ready","status":"True","reason":"ClusterIsReady","message":"Cluster is Ready","lastTransitionTime":"SINCE"},{"type":"ContinuousArchiving","status":"True","reason":"ContinuousArchivingSuccess","message":"Continuous archiving is working","lastTransitionTime":"SINCE"}]}}`)
	dst := obj(`{"kind":"Cluster","metadata":{"name":"dst","namespace":"pg","uid":"dst-uid","creationTimestamp":"SINCE"},"spec":{"instances":1,"externalClusters":[{"name":"up","connectionParameters":{"host":"main-rw.pg.svc","dbname":"app"}}]},
		"status":{"phase":"Cluster in healthy state","readyInstances":1,"currentPrimary":"dst-1"}}`)
	objects := map[string]map[string]any{
		"clusters/main":            main,
		"clusters/dst":             dst,
		"poolers/main-rw-pool":     obj(`{"kind":"Pooler","metadata":{"name":"main-rw-pool","namespace":"pg","creationTimestamp":"SINCE"},"spec":{"cluster":{"name":"main"},"type":"rw","instances":2,"pgbouncer":{"poolMode":"transaction","paused":true,"parameters":{"max_client_conn":"500","default_pool_size":"25"}}},"status":{"instances":1}}`),
		"databases/app-db":         obj(`{"kind":"Database","metadata":{"name":"app-db","namespace":"pg","generation":3,"creationTimestamp":"SINCE"},"spec":{"cluster":{"name":"main"},"name":"app","owner":"nobody","databaseReclaimPolicy":"delete","extensions":[{"name":"vector","ensure":"present"}]},"status":{"applied":false,"observedGeneration":3,"message":"role \"nobody\" does not exist"}}`),
		"publications/orders-pub":  obj(`{"kind":"Publication","metadata":{"name":"orders-pub","namespace":"pg","creationTimestamp":"SINCE"},"spec":{"cluster":{"name":"main"},"name":"orders_pub","dbname":"app","target":{"allTables":true}},"status":{"applied":true}}`),
		"subscriptions/orders-sub": obj(`{"kind":"Subscription","metadata":{"name":"orders-sub","namespace":"pg","creationTimestamp":"SINCE"},"spec":{"cluster":{"name":"dst"},"name":"orders_sub","dbname":"app","publicationName":"orders_pub","externalClusterName":"up"},"status":{"applied":true}}`),
		"databaseroles/reporting":  obj(`{"kind":"DatabaseRole","metadata":{"name":"reporting","namespace":"pg","creationTimestamp":"SINCE"},"spec":{"cluster":{"name":"main"},"login":true,"passwordSecret":{"name":"rep-pw"}}}`),
		"scheduledbackups/nightly": obj(`{"kind":"ScheduledBackup","metadata":{"name":"nightly","namespace":"pg","creationTimestamp":"SINCE"},"spec":{"cluster":{"name":"main"},"schedule":"0 30 2 * * *","method":"plugin","pluginConfiguration":{"name":"barman-cloud.cloudnative-pg.io"}}}`),
		"backups/main-1":           obj(`{"kind":"Backup","metadata":{"name":"main-1","namespace":"pg","creationTimestamp":"SINCE","labels":{"cnpg.io/scheduled-backup":"nightly"}},"spec":{"cluster":{"name":"main"},"method":"plugin","pluginConfiguration":{"name":"barman-cloud.cloudnative-pg.io"}},"status":{"phase":"completed","startedAt":"SINCE","stoppedAt":"SINCE","instanceID":{"podName":"main-2"}}}`),
		"objectstores/store":       obj(`{"kind":"ObjectStore","metadata":{"name":"store","namespace":"pg","creationTimestamp":"SINCE"},"spec":{"retentionPolicy":"30d","configuration":{"destinationPath":"s3://bucket/pg","s3Credentials":{"accessKeyId":{"name":"s3-creds","key":"ACCESS_KEY_ID"}}}},"status":{"serverRecoveryWindow":{"main":{"firstRecoverabilityPoint":"SINCE","lastSuccessfulBackupTime":"SINCE"}}}}`),
		"imagecatalogs/images":     obj(`{"kind":"ImageCatalog","metadata":{"name":"images","namespace":"pg","creationTimestamp":"SINCE"},"spec":{"images":[{"major":16,"image":"img:16"},{"major":17,"image":"img:17"}]}}`),
	}
	objects["objectstores/store"]["apiVersion"] = "barmancloud.cnpg.io/v1"
	kinds := map[string]string{"clusters": "clusters", "poolers": "poolers", "databases": "databases", "publications": "publications", "subscriptions": "subscriptions", "databaseroles": "databaseRoles",
		"scheduledbackups": "scheduledBackups", "backups": "backups", "objectstores": "objectStores", "imagecatalogs": "imageCatalogs"}
	w := pgHAWorkspace(map[string][]map[string]any{})
	for path, o := range objects {
		resource, _, _ := strings.Cut(path, "/")
		w.Objects[kinds[resource]] = append(w.Objects[kinds[resource]], o)
		h.route("/api/resources/"+resource+"/pg/"+strings.SplitN(path, "/", 2)[1], map[string]any{"resource": o})
	}
	for pod, role := range map[string]string{"main-1": "primary", "main-2": "replica"} {
		w.Objects["pods"] = append(w.Objects["pods"], cnpgPod(pod, "main", role, true))
	}
	w.ScheduleReadings = map[string]string{"pg/nightly": "Daily at 02:30"}
	h.route("/api/cnpg/workspace", w)
	h.route("/api/cnpg/clusters/pg/main/runtime", pgHAJSON[map[string]any](t, strings.ReplaceAll(`{"sampledAt":"SINCE","permission":{"proxy":"allowed"},"instances":[
		{"pod":"main-1","role":"primary","status":{"state":"ok","capturedAt":"SINCE","isPrimary":true,"roleDetail":"primary","currentLsn":"0/5000000","timeline":1,
			"replication":[{"applicationName":"main-2","state":"streaming","syncState":"async","writeLag":0.1,"flushLag":0.2,"replayLag":8,"sentLsn":"0/5000000","replayLsn":"0/4000000"}],
			"slots":[{"name":"_cnpg_main_2","type":"physical","active":true,"retainedBytes":16777216,"walStatus":"reserved"},{"name":"_cnpg_main_3","type":"physical","active":false,"retainedBytes":33554432,"walStatus":"extended"},
				{"name":"orders_sub","type":"logical","active":true,"retainedBytes":2048,"walStatus":"reserved","database":"app"}],"baseBackups":[]},"metrics":{"state":"ok"}},
		{"pod":"main-2","role":"replica","status":{"state":"ok","capturedAt":"SINCE","roleDetail":"streaming","receivedLsn":"0/5000000","replayLsn":"0/4000000","timeline":1,"isWalReceiverActive":true,"replication":[],"slots":[],"baseBackups":[]},"metrics":{"state":"ok"}}]}`, "SINCE", since)))
	ha := pgHAFacts(t, `{"declaredInstances":3,"expectedInstances":["main-1","main-2","main-3"],"rwEndpoints":{"state":"ok","service":"main-rw","pods":["main-1"]},
		"instances":[{"pod":"main-1","role":"primary","ready":true,"node":"n1","zone":"z1","image":"pg:17","imageMatches":true},{"pod":"main-2","role":"replica","ready":true,"node":"n2","zone":"z1","image":"pg:17","imageMatches":true}]}`)
	h.route("/api/cnpg/clusters/pg/main/ha", ha)
	h.route("/api/cnpg/poolers/pg/main-rw-pool/capabilities", pgHAJSON[map[string]any](t, `{"context":"kind-demo","facts":{"cluster":"main","paused":true,"deployment":{"name":"main-rw-pool","state":"ok","replicas":2,"readyReplicas":2},"service":{"name":"main-rw-pool","state":"ok","type":"ClusterIP","port":5432}},
		"actions":{"pause":{},"resume":{"allowed":true},"observeState":{"allowed":true}}}`))
	h.route("/api/cnpg/poolers/pg/main-rw-pool/pgbouncer-state", pgHAJSON[map[string]any](t, `{"permission":{"exec":"allowed"},"pods":[{"pod":"pool-a","state":"ok","paused":true},{"pod":"pool-b","state":"ok","paused":false}]}`))
	h.route("/api/cnpg/poolers/pg/main-rw-pool/runtime", pgHAJSON[map[string]any](t, `{"permission":{"proxy":"allowed"},"pods":[
		{"pod":"pool-a","state":"ok","pools":[{"database":"app","user":"app","clActive":12,"clWaiting":3,"svActive":10,"svIdle":2,"maxwaitSeconds":1.5}]},{"pod":"pool-b","state":"error","error":"timeout"}]}`))
	h.route("/api/cnpg/scheduledbackups/pg/nightly/capabilities", pgHAJSON[map[string]any](t, `{"facts":{"preview":{"schedule":"0 30 2 * * *","valid":true,"description":"every day at 02:30:00 UTC","nextRuns":["2027-10-01T02:30:00Z","2027-10-02T02:30:00Z"],"basis":"lastCheckTime"}}}`))
	return h
}

func (h *harness) pgHAOpen(kind, resource, group, name string) {
	h.t.Helper()
	h.app.openDetail(pgHAItem(kind, resource, group), "pg", name)
	h.settle()
}

func TestPGHAClusterOverviewAndReplication(t *testing.T) {
	h := pgHAHarness(t)
	h.pgHAOpen("Cluster", "clusters", cnpgGroup, "main")
	h.wantTexts("the drawer", "At a glance", "primary ready", "main-2", "Controller phase", "Cluster in healthy state", "Spec & status", "None running")
	h.page(tabOverview)
	h.wantTexts("the page", "At a glance", "Operator conditions")
	if tabs := h.app.objectTabs(h.app.detail); !slices.Contains(tabs, tabSpec) || tabs[0] != tabOverview {
		t.Errorf("tabs %q", tabs)
	}
	h.click("Replication →")
	if h.app.detail.tab != tabPGReplication {
		t.Fatalf("the dimension opened %q", h.app.detail.tab)
	}
	h.settle()
	for _, want := range []string{"main-2", "streaming · async", "main-3 — no instance Pod observed", "orders_sub", "every instance in one zone"} {
		if !strings.Contains(h.allText(), want) {
			t.Errorf("replication: no %q in\n%s", want, h.allText())
		}
	}
}

func TestPGHAReplicationWithoutAccess(t *testing.T) {
	h := pgHAHarness(t)
	h.route("/api/cnpg/clusters/pg/main/runtime", map[string]any{"permission": map[string]any{"proxy": "denied"}, "instances": []any{}})
	h.pgHAOpen("Cluster", "clusters", cnpgGroup, "main")
	h.page(tabPGReplication)
	got := h.allText()
	if !strings.Contains(got, "pods/proxy") || strings.Contains(got, "No standby is running") || strings.Contains(got, "streaming · async") {
		t.Errorf("a denied read: %s", got)
	}
}

func TestPGHAObjectOverviews(t *testing.T) {
	h := pgHAHarness(t)
	for _, tc := range []struct {
		kind, resource, group, name string
		want                        []string
	}{
		{"Pooler", "poolers", cnpgGroup, "main-rw-pool", []string{"Observed: Paused on 1 of 2 PgBouncers", "Pause requested", "transaction", "500", "pool-b"}},
		{"Database", "databases", cnpgGroup, "app-db", []string{"Not applied", "main", "drops it from PostgreSQL", "is not among main's managed roles"}},
		{"Publication", "publications", cnpgGroup, "orders-pub", []string{"orders_pub", "orders_sub on dst/app"}},
		{"Subscription", "subscriptions", cnpgGroup, "orders-sub", []string{"orders_pub", "Slot orders_sub · logical · active"}},
		{"DatabaseRole", "databaseroles", cnpgGroup, "reporting", []string{"From Secret rep-pw", "this DatabaseRole is not reconciled"}},
		{"ScheduledBackup", "scheduledbackups", cnpgGroup, "nightly", []string{"every day at 02:30:00 UTC", "Estimated upcoming times", "main-1"}},
		{"Backup", "backups", cnpgGroup, "main-1", []string{"Completed", "nightly", "main-2"}},
		{"ObjectStore", "objectstores", "barmancloud.cnpg.io", "store", []string{"s3://bucket/pg", "s3-creds", "main"}},
		{"ImageCatalog", "imagecatalogs", cnpgGroup, "images", []string{"PostgreSQL 16", "img:17"}},
	} {
		h.pgHAOpen(tc.kind, tc.resource, tc.group, tc.name)
		for _, where := range []string{"drawer", "page"} {
			if where == "page" {
				h.page(tabOverview)
			}
			h.settle()
			got := h.allText()
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("%s in the %s: no %q in\n%s", tc.kind, where, want, got[strings.Index(got, tc.name)+1:])
				}
			}
			if strings.Contains(got, "ACCESS_KEY_ID") {
				t.Errorf("%s: a credential key name is shown", tc.kind)
			}
		}
	}
}

func TestPGHAProblemListExpands(t *testing.T) {
	h := pgHAHarness(t)
	w := *h.api.routes["/api/cnpg/workspace"].(*cnpgWorkspace)
	for _, name := range []string{"first", "second", "third"} {
		w.Issues = append(w.Issues, cnpgsvc.CNPGWorkspaceIssue{ID: name, Severity: "warning", Kind: "Cluster", Group: cnpgGroup, Namespace: "pg", Name: "main", Reason: "Reason" + name, Message: "The " + name + " finding"})
	}
	h.route("/api/cnpg/workspace", w)
	h.pgHAOpen("Cluster", "clusters", cnpgGroup, "main")
	h.wantTexts("the first problem", "+2 more", "See in Issues →")
	h.wantNoTexts("folded problems", "Hide")
	h.click("+2 more")
	h.settle()
	h.wantTexts("every problem", "Hide", "The second finding", "The third finding")
}
