package nativeui

import "testing"

func TestVelero(t *testing.T) {
	const backups, schedules = "velero.io/backups", "velero.io/schedules"
	runInfraCases(t, []infraCase{
		{name: "partly failed keeps the exact phase", kind: backups, status: "Partially failed", tone: ToneDegraded, alerts: "Backup Partially Failed",
			obj: `{"kind":"Backup","spec":{"includedNamespaces":["a","b"]},"status":{"phase":"FinalizingPartiallyFailed","errors":2,"warnings":1,"startTimestamp":"2026-11-30T23:58:00Z","expiration":"2026-12-06T00:00:00Z",
				"progress":{"itemsBackedUp":1,"totalItems":4}}}`,
			cells: map[string]string{"errors": "2E / 1W", "namespaces": "2", "duration": "2m 0s", "expiry": "5d remaining", "storageLocation": "Not assigned"},
			shows: []string{"FinalizingPartiallyFailed", "1/4 · 25%"}},
		{name: "expired", kind: backups, status: "Completed", tone: ToneHealthy, alerts: "1 Warning(s)",
			obj:   `{"kind":"Backup","status":{"phase":"Completed","warnings":1,"expiration":"2026-11-30T00:00:00Z"}}`,
			cells: map[string]string{"errors": "1W", "namespaces": "*", "expiry": "Expired", "duration": "-"}},
		{name: "rejected", kind: "velero.io/restores", status: "Rejected", tone: ToneUnhealthy, alerts: "Restore Validation Failed", shows: []string{"no backup", "a → b"},
			obj: `{"kind":"Restore","spec":{"namespaceMapping":{"a":"b"}},"status":{"phase":"FailedValidation","validationErrors":["no backup"]}}`},
		{name: "plugin work", kind: "velero.io/restores", status: "Plugin work", obj: `{"kind":"Restore","status":{"phase":"WaitingForPluginOperations"}}`},
		{name: "errors without a phase, and paused", kind: schedules, status: "Rejected", tone: ToneUnhealthy, alerts: "Schedule Paused | Validation Failed",
			obj: `{"kind":"Schedule","spec":{"paused":true,"schedule":"0 3 * *"},"status":{"validationErrors":["bad cron"]}}`, cells: map[string]string{"lastBackup": "Never"}},
		{name: "enabled", kind: schedules, status: "Enabled", tone: ToneHealthy, hides: []string{"Velero's phase"},
			obj: `{"kind":"Schedule","spec":{"schedule":"0 3 * * *"},"status":{"phase":"Enabled","lastBackup":"2026-11-30T00:00:00Z"}}`, cells: map[string]string{"lastBackup": "24h"}},
		{name: "location", kind: "velero.io/backupstoragelocations", status: "Unavailable", tone: ToneUnhealthy, alerts: "Storage Location Unavailable",
			obj:   `{"kind":"BackupStorageLocation","spec":{"provider":"aws","default":true,"objectStorage":{"bucket":"b"}},"status":{"phase":"Unavailable"}}`,
			cells: map[string]string{"default": "Yes", "bucket": "b", "lastValidation": "-"}},
		{name: "repository", kind: "velero.io/backuprepositories", status: "Not ready", tone: ToneUnhealthy, alerts: "Repository Not Ready",
			obj: `{"kind":"BackupRepository","spec":{"volumeNamespace":"shop"},"status":{"phase":"NotReady"}}`, shows: []string{"Volume backups for shop"}},
	})
}

func TestVeleroCron(t *testing.T) {
	for cron, want := range map[string]struct{ readable, malformed bool }{
		"0 3 * * *": {true, false}, "0 3 * *": {false, true}, "@daily": {true, false},
		"CRON_TZ=Asia/Taipei 0 3 * * *": {false, false}, "TZ=UTC 0 3 *": {false, true}, "": {},
	} {
		_, readable, malformed := veleroCron(map[string]any{"spec": map[string]any{"schedule": cron}})
		if (readable != "") != want.readable || malformed != want.malformed {
			t.Errorf("%q = %q, malformed %v", cron, readable, malformed)
		}
	}
}

func TestVeleroStorage(t *testing.T) {
	backup := infraJSON(t, `{"metadata":{"namespace":"velero"},"spec":{"storageLocation":"main"}}`)
	for name, c := range map[string]struct {
		loc  *veleroLocationRead
		want string
	}{
		"gone": {&veleroLocationRead{missing: true}, "no longer exists"}, "down": {&veleroLocationRead{phase: "Unavailable"}, "reports as Unavailable"},
		"well": {&veleroLocationRead{phase: "Available"}, ""}, "unread": {nil, ""},
	} {
		s := veleroStorage(backup, c.loc)
		if c.want == "" && s.Note != "" {
			t.Errorf("%s: note = %q", name, s.Note)
		}
		_, text := infraText(t, []Section{s})
		infraContains(t, text, []string{c.want}, nil)
	}
}

func TestVeleroStored(t *testing.T) {
	var st veleroStored
	st.Backups = append(st.Backups, struct {
		Namespace  string `json:"namespace"`
		Name       string `json:"name"`
		Phase      string `json:"phase"`
		Expiration string `json:"expiration"`
		Completed  string `json:"completed"`
	}{"velero", "nightly", "Completed", "2027-01-01T00:00:00Z", "2026-11-30T00:00:00Z"})
	st.Stored, st.Restorable, st.Expired = 3, 1, 2
	for phase, want := range map[string][]string{
		"Available":   {"1 of 3 backups stored here is completed and inside its retention.", "2 stored backups have passed their retention.", "Newest completed backup inside its retention"},
		"Unavailable": {"While this location is Unavailable, it is not something you can restore from.", "while the location is unavailable"},
		"":            {"has not reported a phase", "Newest completed backup held here"},
	} {
		_, text := infraText(t, []Section{veleroStoredSection(map[string]any{"status": map[string]any{"phase": phase}}, st, infraNow)})
		infraContains(t, text, want, nil)
	}
}
