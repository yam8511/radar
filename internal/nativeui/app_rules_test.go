package nativeui

import (
	"testing"
	"time"
)

func TestAppCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"1.2.0", "1.10.0", -1, true},
		{"v2.0.0", "v2.0.0", 0, true},
		{"main_2026-03-26_05", "main_2026-06-02_03", -1, true},
		{"main_2026-06-02_03", "main_2026-06-02_01", 1, true},
		{"main_2026-06-02_03", "main_2026-06-02_03", 0, true},
		{"main_2026-06-02_03", "hotfix_2026-06-02_03", 0, false},
		{"billing_main_2026-05-18_00", "project-infra_main_2026-06-05_01", 0, false},
		{"main_2026-06-02_03", "1.2.0", 0, false},
		{"latest", "abc123", 0, false},
		{"", "1.0.0", 0, false},
		{"billing_main_2026-05-18_00", "billing_main_2026-06-05_01", -1, true},
	} {
		got, ok := appCompareVersions(c.a, c.b)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("appCompareVersions(%q, %q) = %d, %v; want %d, %v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}

func TestAppGroupLag(t *testing.T) {
	cell := func(env, version string) appGroupCell { return appGroupCell{env: env, version: version} }
	for _, c := range []struct {
		cells []appGroupCell
		want  string
	}{
		{[]appGroupCell{cell("dev", "2.0.0"), cell("staging", "1.0.0")}, "staging is behind dev"},
		{[]appGroupCell{cell("dev", "1.0.0"), cell("staging", "2.0.0")}, ""},
		{[]appGroupCell{cell("qa", "9.0.0"), cell("prod", "1.0.0")}, ""},
		{[]appGroupCell{cell("prod", "2.0.0"), cell("prod", "1.0.0")}, ""},
		{[]appGroupCell{cell("dev", ""), cell("prod", "1.0.0")}, ""},
		{[]appGroupCell{cell("dev", "latest"), cell("prod", "1.0.0")}, ""},
		{[]appGroupCell{cell("dev", "main_2026-06-07_02"), cell("staging", "main_2026-03-26_05")}, "staging is behind dev"},
	} {
		if got := appGroupLag(c.cells); got != c.want {
			t.Errorf("appGroupLag(%v) = %q; want %q", c.cells, got, c.want)
		}
	}
}

func TestAppWorstHealth(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"healthy", "healthy"}, "healthy"},
		{[]string{"neutral", "neutral"}, "neutral"},
		{[]string{"healthy", "neutral"}, "healthy"},
		{[]string{"neutral", "healthy"}, "healthy"},
		{[]string{"unknown", "healthy"}, "unknown"},
		{[]string{"unhealthy", "degraded", "unknown", "healthy", "neutral"}, "unhealthy"},
	} {
		if got := worstAppHealth(c.in...); got != c.want {
			t.Errorf("worstAppHealth(%v) = %q; want %q", c.in, got, c.want)
		}
	}
}

func TestAppFoldGroups(t *testing.T) {
	entry := func(key, name, env string, versions []string, health string) appEntry {
		r := &appRow{Key: key, Name: name}
		if env != "" {
			r.Identity = &appIdentity{Key: "billing", Env: env, Confidence: "medium", Evidence: "e"}
		}
		return appEntry{row: r, health: health, versions: versions, ready: 1, desired: 1, class: "service"}
	}
	rows := appFoldGroups([]appEntry{entry("a", "billing", "dev", nil, "healthy"), entry("b", "billing-staging", "staging", nil, "healthy"), entry("c", "lonely", "", nil, "healthy")}, map[string]bool{}, false)
	if len(rows) != 2 || !rows[0].group || rows[1].group {
		t.Fatalf("want a group and an instance, got %+v", rows)
	}
	if rows[0].label != "billing" || rows[0].ready != 2 || len(rows[0].cells) != 2 || rows[0].cells[0].env != "dev" || rows[0].cells[1].env != "staging" {
		t.Errorf("group row = %+v", rows[0])
	}
	if rows := appFoldGroups([]appEntry{entry("a", "billing", "dev", nil, "healthy")}, map[string]bool{}, false); len(rows) != 1 || rows[0].group {
		t.Errorf("a filter-orphaned member is a plain instance, got %+v", rows)
	}
	rows = appFoldGroups([]appEntry{entry("a", "billing", "dev", nil, "healthy"), entry("b", "billing-staging", "staging", nil, "healthy")}, map[string]bool{}, true)
	if len(rows) != 3 || !rows[1].child || !rows[2].child {
		t.Errorf("search expands the members as children, got %+v", rows)
	}
	rows = appFoldGroups([]appEntry{
		entry("a", "billing", "staging", []string{"1.0.0"}, "healthy"),
		entry("b", "billing-2", "staging", []string{"2.0.0"}, "unhealthy"),
		entry("c", "billing-dev", "dev", nil, "healthy"),
	}, map[string]bool{}, false)
	for _, c := range rows[0].cells {
		if c.env == "staging" && (c.count != 2 || c.health != "unhealthy" || c.version != "2.0.0") {
			t.Errorf("staging cell = %+v; want two instances, the worst health and the newest version", c)
		}
	}
}

func TestAppKindLabel(t *testing.T) {
	for in, want := range map[string]string{
		"Deployment": "Deployment", "HorizontalPodAutoscaler": "Horizontal Pod Autoscaler", "HTTPRoute": "HTTP Route",
		"PVCs": "PVCs", "CronJob": "Cron Job", "ConfigMap": "Config Map",
	} {
		if got := appKindLabel(in); got != want {
			t.Errorf("appKindLabel(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestAppHistoryItems(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	h := &appHistory{
		SourceRef: &appSourceRef{Type: "helm", Kind: "HelmRelease", Namespace: "shop", Name: "shop"},
		Anchors: []appHistoryAnchor{
			{Type: "helm", Title: "Helm revision 7", Status: "deployed", Revision: "7", Timestamp: at(-time.Hour)},
			{Type: "helm", Title: "Helm revision 7", Status: "deployed", Revision: "7", Timestamp: at(-time.Hour)},
			{Type: "helm", Title: "Helm revision 6", Revision: "6", Timestamp: at(-48 * time.Hour)},
			{Type: "helm", Title: "no time", Revision: "5"},
		},
	}
	if got := appDeliveryRecords(h); len(got) != 2 || got[0].Revision != "7" || got[1].Revision != "6" {
		t.Errorf("delivery records = %+v; want 7 then 6, the repeat folded and the untimed dropped", got)
	}
	ev := func(id, kind, eventType, reason string, d time.Duration) *TimelineEvent {
		return &TimelineEvent{ID: id, Kind: kind, Namespace: "shop", Name: "shop-web", EventType: eventType, Reason: reason, Timestamp: now.Add(d), Source: "informer"}
	}
	spec := ev("e1", "Deployment", "update", "", -3*time.Hour)
	spec.Diff = &eventDiff{}
	spec.Diff.Fields = append(spec.Diff.Fields, struct {
		Path     string `json:"path"`
		OldValue any    `json:"oldValue"`
		NewValue any    `json:"newValue"`
	}{Path: "spec.replicas"})
	statusOnly := ev("e2", "Deployment", "update", "", -4*time.Hour)
	burst := ev("e3", "Deployment", "update", "", -time.Hour+time.Minute)
	burst.Diff = spec.Diff
	crash := ev("e4", "Pod", "Warning", "BackOff", -2*time.Hour)
	crash.Source = "k8s_event"
	crash.Count = 3
	crash2 := ev("e5", "Pod", "Warning", "BackOff", -90*time.Minute)
	crash2.Source = "k8s_event"
	items := appHistoryItems(h, []*TimelineEvent{spec, statusOnly, burst, crash, crash2})
	var titles []string
	for _, it := range items {
		titles = append(titles, it.category+":"+it.title)
	}
	want := []string{"deployment:Helm revision 7", "problem:BackOff", "change:Deployment updated", "deployment:Helm revision 6"}
	if len(titles) != len(want) {
		t.Fatalf("items = %q; want %q", titles, want)
	}
	for i := range want {
		if titles[i] != want[i] {
			t.Errorf("items = %q; want %q", titles, want)
			break
		}
	}
	if items[1].count != 3 || items[1].id != "event:e5" {
		t.Errorf("repeated problems fold into the newest with the highest count, got %+v", items[1])
	}
	if items[0].delivery == nil {
		t.Error("an identified release of the delivery source is a delivery record")
	}
}

func TestAppCodeChanges(t *testing.T) {
	e := &TimelineEvent{ID: "c1", Kind: "Deployment", Reason: appRunningCodeChanged, EventType: "update", Diff: &eventDiff{}}
	e.Diff.Fields = append(e.Diff.Fields, struct {
		Path     string `json:"path"`
		OldValue any    `json:"oldValue"`
		NewValue any    `json:"newValue"`
	}{
		Path:     "running.app",
		OldValue: map[string]any{"image": "repo/app:1.0", "revision": map[string]any{"value": "ABCDEF1234567"}},
		NewValue: map[string]any{"image": "repo/app:1.1", "revisionCandidate": map[string]any{"value": "1234567abcdef"}, "transition": "rolled_back"},
	})
	got := appCodeChangesOf(e)
	if len(got) != 1 || got[0].container != "app" || !got[0].rolledBack {
		t.Fatalf("code changes = %+v", got)
	}
	if s := appCodeChangeSpoken(got[0]); s != "Code rolled back from abcdef1 to tag 1234567" {
		t.Errorf("spoken = %q", s)
	}
	if title := appEventTitle(e, false); title != "Running code rolled back" {
		t.Errorf("title = %q", title)
	}
	if got := appCodeChangesOf(&TimelineEvent{Reason: appRunningCodeChanged, Diff: &eventDiff{}}); got != nil {
		t.Errorf("no running fields, no changes: %+v", got)
	}
}
