package nativeui

import (
	"errors"
	"testing"
	"time"
)

func TestCNPGObjects(t *testing.T) {
	const clusters, poolers, schedules = "postgresql.cnpg.io/clusters", "postgresql.cnpg.io/poolers", "postgresql.cnpg.io/scheduledbackups"
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	runInfraCases(t, []infraCase{
		{name: "down cluster leaves its count out", kind: clusters, status: "Not Ready", tone: ToneUnhealthy, alerts: "Cluster Down",
			obj:   `{"kind":"Cluster","metadata":{"name":"pg","namespace":"n"},"spec":{"instances":3,"imageName":"ghcr.io:5000/pg:17.2@sha256:ab"},"status":{"currentPrimary":"pg-1","phase":"Cluster in healthy state"}}`,
			cells: map[string]string{"instances": "0/3", "primary": "pg-1", "image": "17.2"}},
		{name: "new cluster is unknown, not zero", kind: clusters, status: "Unknown", obj: `{"kind":"Cluster","spec":{"instances":3}}`, cells: map[string]string{"instances": "-/3"}},
		{name: "silent archiving failure", kind: clusters, status: "WAL Archiving Failing", tone: ToneUnhealthy, alerts: "WAL archiving is failing | Certificate Expiring Soon",
			shows: []string{"otherwise serving normally", "pg-ca expires in 3 days"},
			obj: `{"kind":"Cluster","spec":{"instances":1},"status":{"readyInstances":1,"phase":"Cluster in healthy state","certificates":{"expirations":{"pg-ca":"2026-12-04 12:00:00 +0000 UTC"}},
				"conditions":[{"type":"ContinuousArchiving","status":"False","message":"denied"}]}}`},
		{name: "a switchover explains the shortfall", kind: clusters, status: "Switchover", tone: ToneDegraded, alerts: "Switchover in Progress",
			obj: `{"kind":"Cluster","spec":{"instances":3},"status":{"readyInstances":2,"phase":"Switchover in progress"}}`},
		{name: "plugin recovery point", kind: clusters, status: "Healthy", tone: ToneHealthy, shows: []string{`The recovery window is tracked on the ObjectStore \"store\", under server \"pg\".`},
			obj: `{"kind":"Cluster","metadata":{"name":"pg"},"spec":{"instances":1,"plugins":[{"name":"barman-cloud.cloudnative-pg.io","parameters":{"barmanObjectName":"store"}}]},"status":{"readyInstances":1,"phase":"Cluster in healthy state"}}`},
		{name: "backup", kind: "postgresql.cnpg.io/backups", status: "Failed", tone: ToneUnhealthy, alerts: "Backup Failed",
			obj:   `{"kind":"Backup","spec":{"method":"plugin","pluginConfiguration":{"name":"barman-cloud.cloudnative-pg.io"},"cluster":{"name":"pg"}},"status":{"phase":"failed","error":"boom","startedAt":"2026-11-30T23:00:00Z","stoppedAt":"2026-11-30T23:01:30Z"}}`,
			cells: map[string]string{"cluster": "pg", "method": "plugin", "started": "1h", "duration": "1m 30s"}, shows: []string{"From the Cluster's barman-cloud plugin"}},
		{name: "overdue", kind: schedules, status: "Overdue", tone: ToneDegraded, obj: `{"kind":"ScheduledBackup","status":{"nextScheduleTime":"` + past + `","lastScheduleTime":"` + past + `"}}`},
		{name: "suspended keeps a stale time", kind: schedules, status: "Suspended", alerts: "Schedule Suspended", shows: []string{`"suspended"`}, cells: map[string]string{"suspended": "Yes"},
			obj: `{"kind":"ScheduledBackup","spec":{"suspend":true},"status":{"nextScheduleTime":"` + past + `"}}`},
		{name: "pooler is never healthy", kind: poolers, status: "2 instances requested", obj: `{"kind":"Pooler","spec":{"instances":2,"type":"rw"},"status":{"instances":2}}`,
			cells: map[string]string{"type": "rw", "poolMode": "session", "instances": "2/2"}},
		{name: "pooler not scheduled", kind: poolers, status: "Not Scheduled", tone: ToneUnhealthy, alerts: "Pooler Degraded", obj: `{"kind":"Pooler","spec":{"instances":2},"status":{"instances":0}}`},
		{name: "pooler not reported", kind: poolers, status: "Unknown", obj: `{"kind":"Pooler","spec":{"instances":2}}`},
		{name: "not applied", kind: "postgresql.cnpg.io/databases", status: "Not Applied", tone: ToneUnhealthy, alerts: "Not applied to PostgreSQL",
			obj:   `{"kind":"Database","spec":{"name":"app","databaseReclaimPolicy":"delete"},"status":{"applied":false,"message":"no owner"}}`,
			cells: map[string]string{"target": "app", "message": "no owner"}, shows: []string{"drops it from PostgreSQL"}},
		{name: "not looked at", kind: "postgresql.cnpg.io/publications", status: "Pending", shows: []string{"It has not failed", "All tables"},
			obj: `{"kind":"Publication","spec":{"target":{"allTables":true}}}`},
		{name: "store with nothing in it", kind: "barmancloud.cnpg.io/objectstores", status: "No backup recorded",
			obj: `{"kind":"ObjectStore","spec":{"configuration":{"s3Credentials":{"accessKeyId":{"name":"s3","key":"id"}}}}}`, cells: map[string]string{"servers": "none"}, shows: []string{`"S3"`}},
	})
}

func TestCNPGStoreWindows(t *testing.T) {
	store := infraJSON(t, `{"metadata":{"name":"store","namespace":"n"},"status":{"serverRecoveryWindow":{
		"archive":{"lastSuccessfulBackupTime":"2026-11-30T00:00:00Z"},
		"old":{"lastSuccessfulBackupTime":"2026-11-01T00:00:00Z","lastFailedBackupTime":"2026-11-02T00:00:00Z"}}}}`)
	cluster := infraJSON(t, `{"metadata":{"name":"pg"},"spec":{"plugins":[{"name":"barman-cloud.cloudnative-pg.io","parameters":{"barmanObjectName":"store","serverName":"archive"}}]},
		"status":{"conditions":[{"type":"ContinuousArchiving","status":"False"}]}}`)
	users := pgStoreUsers(store, []map[string]any{cluster, {"metadata": map[string]any{"name": "other"}}})
	if len(users) != 1 || users[0] != (pgStoreUser{"pg", "archive", true}) {
		t.Fatalf("users = %+v", users)
	}
	sections := pgStoreWindows(store, users, infraNow)
	cards := sections[len(sections)-1].Cards
	if cards[0].Badge != "Not advancing" || cards[0].Ref == nil || cards[0].Ref.Name != "pg" || cards[1].Badge != "Backups failing" || cards[1].Ref != nil {
		t.Errorf("cards = %+v", cards)
	}
	if got := pgStoreWindows(store, nil, infraNow); got[len(got)-1].Cards[0].Badge != "Recoverable" {
		t.Error("without the clusters a window reads as the store reports it")
	}
	_, text := infraText(t, []Section{pgStoreUsedBy(store, users)})
	infraContains(t, text, []string{"old has data here but is not listed above"}, []string{"archive has data"})
}

func TestCNPGLookups(t *testing.T) {
	db := infraJSON(t, `{"spec":{"name":"app","cluster":{"name":"pg"}}}`)
	pub := infraJSON(t, `{"metadata":{"name":"p1"},"spec":{"dbname":"app","cluster":{"name":"pg"}},"status":{"applied":false}}`)
	elsewhere := infraJSON(t, `{"metadata":{"name":"p2"},"spec":{"dbname":"app","cluster":{"name":"other"}}}`)
	found := pgLists{items: [][]map[string]any{{pub, elsewhere}, nil}, errs: []error{nil, errors.New("boom")}}
	_, text := infraText(t, []Section{pgDatabaseReplication(db, found)})
	infraContains(t, text, []string{"p1", "Declared, but not replicating", "This may be incomplete"}, []string{"p2"})
	_, text = infraText(t, []Section{pgDatabaseReplication(db, pgLists{})})
	infraContains(t, text, []string{"Nothing publishes from"}, nil)

	catalog := infraJSON(t, `{"metadata":{"name":"c","namespace":"n"},"spec":{"images":[{"major":17,"image":"b"},{"major":16,"image":"a"}]}}`)
	if i := pgCatalogImages(catalog); i[0].major != 16 {
		t.Errorf("images = %+v", i)
	}
	var users pgCatalogUsers
	major := int64(15)
	users.Clusters = append(users.Clusters, struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Major     *int64 `json:"major"`
		Image     string `json:"image"`
	}{"n", "pg", &major, "x"})
	_, text = infraText(t, []Section{pgCatalogUsedBy(catalog, users)})
	infraContains(t, text, []string{"pg asks for PostgreSQL 15"}, nil)
}
