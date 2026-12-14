package nativeui

import (
	"strings"
	"testing"
)

func TestTogglePickKeepsTwo(t *testing.T) {
	a, b, c := compareRef{"default", "a"}, compareRef{"default", "b"}, compareRef{"prod", "c"}
	picks := togglePick(nil, a)
	picks = togglePick(picks, b)
	picks = togglePick(picks, c)
	if len(picks) != 2 || picks[0] != b || picks[1] != c {
		t.Errorf("at the cap the oldest goes: %v", picks)
	}
	if picks = togglePick(picks, b); len(picks) != 1 || picks[0] != c {
		t.Errorf("a second click removes the pick: %v", picks)
	}
}

func TestSortCandidatesPutsTheSourceNamespaceFirst(t *testing.T) {
	src := compareRef{"default", "web"}
	got := sortCandidates([]compareRef{{"prod", "api"}, {"default", "web"}, {"default", "worker"}, {"default", "api"}}, src)
	want := []compareRef{{"default", "api"}, {"default", "worker"}, {"prod", "api"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if f := filterCandidates(got, "PROD"); len(f) != 1 || f[0].Name != "api" {
		t.Errorf("filter %v", f)
	}
}

func TestNormalizeForCompareDropsServerNoise(t *testing.T) {
	obj := map[string]any{
		"metadata": map[string]any{
			"name": "web", "uid": "u1", "resourceVersion": "7", "managedFields": []any{},
			"annotations": map[string]any{"deployment.kubernetes.io/revision": "3"},
			"labels":      map[string]any{"pod-template-hash": "abc", "app": "web"},
		},
		"spec":   map[string]any{"replicas": 2.0},
		"status": map[string]any{"ready": 2.0},
	}
	got := normalizeForCompare(obj, true, false)
	meta := got["metadata"].(map[string]any)
	if _, ok := meta["uid"]; ok || meta["annotations"] != nil || got["status"] != nil {
		t.Errorf("noise kept: %v", got)
	}
	if meta["labels"].(map[string]any)["app"] != "web" {
		t.Errorf("a real label was dropped: %v", meta)
	}
	if obj["metadata"].(map[string]any)["uid"] != "u1" {
		t.Error("normalizing changed the cached object")
	}
	if raw := normalizeForCompare(obj, false, true); raw["metadata"].(map[string]any)["uid"] != "u1" {
		t.Error("raw metadata dropped the uid")
	}
}

func TestSecretComparisonSaysWhichValuesDiffer(t *testing.T) {
	a := map[string]any{"data": map[string]any{"user": "YQ==", "pass": "cDE="}}
	b := map[string]any{"data": map[string]any{"user": "YQ==", "pass": "cDI=", "extra": "eA=="}}
	redactSecretPair(a, b)
	ad, bd := a["data"].(map[string]any), b["data"].(map[string]any)
	if ad["user"] != "<redacted>" || ad["pass"] != "<redacted, differs>" || bd["pass"] != "<redacted, differs>" || bd["extra"] != "<redacted>" {
		t.Errorf("a %v b %v", ad, bd)
	}
}

func deploymentFixture(ns, name string, replicas float64, image string) map[string]any {
	return map[string]any{"resource": map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": name, "namespace": ns, "uid": ns + "-" + name, "resourceVersion": "1"},
		"spec": map[string]any{"replicas": replicas, "template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "app", "image": image}}}}},
	}}
}

func compareHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.routes = map[string]any{
		"/api/resources/deployments": map[string]any{"kind": "deployments", "coverage": map[string]any{"status": "complete", "gaps": []any{}},
			"items": []any{
				map[string]any{"metadata": map[string]any{"name": "web", "namespace": "default", "uid": "1"}},
				map[string]any{"metadata": map[string]any{"name": "api", "namespace": "default", "uid": "2"}},
				map[string]any{"metadata": map[string]any{"name": "web", "namespace": "prod", "uid": "3"}},
			}},
		"/api/resources/deployments/default/api":  deploymentFixture("default", "api", 2, "api:1"),
		"/api/resources/deployments/prod/web":     deploymentFixture("prod", "web", 2, "web:1"),
		"/api/resources/deployments/default/web2": deploymentFixture("default", "web2", 2, "web:1"),
	}
	h.api.mu.Unlock()
	h.app.setKind("deployments.apps")
	h.settle()
	return h
}

func TestCompareModePicksTwoRowsAndCompares(t *testing.T) {
	h := compareHarness(t)
	if h.app.item.Kind != "Deployment" {
		t.Fatalf("list shows %q", h.app.item.Kind)
	}
	if err := h.tt.Click("Compare two resources side-by-side"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("the tray", "COMPARE DEPLOYMENT", "0/2", "Pick a resource from the table…", "Pick a second resource from the table…")
	rows := FilterRows(BuildRows(h.app.list, "Deployment"), "")
	SortRows(rows, h.app.sort.Column, h.app.sort.Descending, VisibleColumnNames(h.app.list.Columns))
	for _, want := range []compareRef{{"prod", "web"}, {"default", "api"}} {
		for i, r := range rows {
			if r.Namespace == want.Namespace && r.Name == want.Name {
				h.app.selected = i
			}
		}
		h.settle()
	}
	if h.app.detail != nil {
		t.Error("a pick in compare mode opened the object")
	}
	if len(h.app.cmpPicks) != 2 || h.app.cmpPicks[0] != (compareRef{"prod", "web"}) {
		t.Fatalf("picks %v", h.app.cmpPicks)
	}
	h.wantTexts("the full tray", "2/2")
	if err := h.tt.Click("Compare"); err != nil {
		t.Fatal(err)
	}
	h.until("both sides", func() bool { v := h.app.rcmp; return v != nil && v.aDone && v.bDone })
	h.settle()
	v := h.app.rcmp
	if h.app.page != pageCompare || v.a.Name != "web" || v.b.Name != "api" {
		t.Fatalf("page %q compare %+v", h.app.page, v)
	}
	if strings.Contains(v.aYAML, "uid") || !strings.Contains(v.aYAML, "image: web:1") || !strings.Contains(v.bYAML, "image: api:1") {
		t.Errorf("sides\n%s\n%s", v.aYAML, v.bYAML)
	}
	h.wantTexts("the comparison", "Compare", "Deployment", "Raw metadata", "Spec only", "Diff only", "Unified")
	if err := h.tt.Click("Swap A and B"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if v.a.Name != "api" || !strings.Contains(v.aYAML, "api:1") {
		t.Errorf("swap left A as %v", v.a)
	}
	if err := h.tt.Click("Raw metadata"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !strings.Contains(v.aYAML, "uid") {
		t.Error("raw metadata kept the uid out")
	}
	if err := h.tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.page != "" || h.app.item.Kind != "Deployment" {
		t.Errorf("close went to page %q kind %q", h.app.page, h.app.item.Kind)
	}
}

func TestCompareFromTheDetailPane(t *testing.T) {
	h := compareHarness(t)
	h.app.openDetail(h.app.item, "default", "web")
	h.until("the object", func() bool { return h.app.detail != nil && h.app.detail.loaded })
	h.settle()
	if err := h.tt.Click("Compare to another deployment"); err != nil {
		t.Fatal(err)
	}
	h.until("the candidates", func() bool { return h.app.cmpPicker != nil && !h.app.cmpPicker.loading })
	h.settle()
	h.wantTexts("the picker", "Compare to another Deployment", "api", "prod")
	if h.tt.HasText("No other deployments available to compare against.") {
		t.Error("the picker found nothing")
	}
	h.app.pickCompare(h.app.cmpPicker, compareRef{"prod", "web"})
	h.until("both sides", func() bool { v := h.app.rcmp; return v != nil && v.aDone && v.bDone })
	h.settle()
	v := h.app.rcmp
	if v.a != (compareRef{"default", "web"}) || v.b != (compareRef{"prod", "web"}) {
		t.Fatalf("compared %v with %v", v.a, v.b)
	}
	// The detail's web and prod/web differ only in what the server assigns
	// and the fixture's own fields.
	if v.aErr != nil || v.bErr != nil {
		t.Fatalf("errors %v %v", v.aErr, v.bErr)
	}

	// Replacing side B through its pill.
	h.app.openComparePicker(v.item, v.b, 'b', false)
	h.until("the candidates", func() bool { return !h.app.cmpPicker.loading })
	h.settle()
	h.wantTexts("the replace picker", "Replace side B with another Deployment")
	h.app.pickCompare(h.app.cmpPicker, compareRef{"default", "api"})
	h.until("side B", func() bool { return v.bDone })
	h.settle()
	if v.a.Name != "web" || v.b != (compareRef{"default", "api"}) {
		t.Errorf("after replacing B: %v / %v", v.a, v.b)
	}
}

func TestIdenticalObjectsSaySo(t *testing.T) {
	h := compareHarness(t)
	h.app.openResourceCompare(h.app.item, compareRef{"prod", "web"}, compareRef{"default", "web2"})
	h.until("both sides", func() bool { v := h.app.rcmp; return v.aDone && v.bDone })
	h.settle()
	if h.tt.HasText("These resources are identical.") {
		t.Error("different names reported as identical")
	}
	v := h.app.rcmp
	v.bObj = deepCopyJSON(v.aObj).(map[string]any)
	v.refresh()
	h.settle()
	h.wantTexts("the identical banner", "These resources are identical.")
}
