package nativeui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	corev1 "k8s.io/api/core/v1"
)

func kindFixture(resource, kind, group string) KindItem {
	return KindItem{Resource: resource, Kind: kind, Group: group, Label: kind + "s"}
}

func object(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

const busyPod = `{"metadata":{"name":"web-0","namespace":"shop","uid":"u0","creationTimestamp":"2026-12-01T00:00:00Z","labels":{"app":"web"},
  "ownerReferences":[{"kind":"ReplicaSet","name":"web-5d9"}]},
 "spec":{"nodeName":"n1","initContainers":[{"name":"init"}],"containers":[{"name":"app","resources":{"limits":{"cpu":"1"}}},{"name":"sidecar"}]},
 "status":{"phase":"Running",
  "initContainerStatuses":[{"name":"init","ready":true,"restartCount":0,"state":{"terminated":{"exitCode":0,"reason":"Completed"}}}],
  "containerStatuses":[{"name":"app","ready":true,"restartCount":3,"state":{"running":{}}},
   {"name":"sidecar","ready":false,"restartCount":0,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}`

func TestPodRowReadsContainersAndProblems(t *testing.T) {
	item := kindFixture("pods", "Pod", "")
	rows := buildListRows(item, ResourceList{Items: []map[string]any{object(t, busyPod)}}, time.Now())
	r := rows[0]
	var states []string
	for _, s := range r.squares {
		states = append(states, fmt.Sprintf("%s:%s:%t", s.name, s.state, s.init))
	}
	if got := strings.Join(states, " "); got != "init:completed:true app:ready:false sidecar:waiting:false" {
		t.Errorf("squares %s", got)
	}
	if l := r.cells[colStatus]; l.text != "CrashLoopBackOff" || l.tone != ToneUnhealthy {
		t.Errorf("status %+v", l)
	}
	if len(r.problems) == 0 {
		t.Error("a pod whose container is crash looping has no problem")
	}
	if !r.ownedBy("Deployment", "web") || r.ownedBy("Deployment", "web-5d9") {
		t.Error("a Deployment owns the pods of its ReplicaSets")
	}
}

func TestUncuratedKindShowsItsOwnColumns(t *testing.T) {
	item := KindItem{Resource: "widgets", Kind: "Widget", Group: "example.com", Label: "Widgets", CRD: true}
	list := ResourceList{
		Items: []map[string]any{{"metadata": map[string]any{"name": "a", "namespace": "x", "uid": "1"}}},
		Columns: []PrinterColumn{
			{Name: "Name"}, {Name: "Ready", Type: "string"}, {Name: "Node", Priority: 1}, {Name: "Count", Type: "integer"},
		},
		Cells: map[string][]any{"1": {"a", "False", "n1", float64(2)}},
	}
	cols := listColumns(item, list.Columns)
	var shown, hidden []string
	for _, c := range cols {
		if c.hidden {
			hidden = append(hidden, c.label)
		} else {
			shown = append(shown, c.label)
		}
	}
	if got := strings.Join(shown, ","); got != "Name,Namespace,Ready,Count,Age" {
		t.Errorf("shown %s", got)
	}
	if got := strings.Join(hidden, ","); got != "Node" {
		t.Errorf("hidden %s", got)
	}
	r := buildListRows(item, list, time.Now())[0]
	if l := r.cells["printer:Ready"]; !l.badge || l.tone != ToneUnhealthy {
		t.Errorf("Ready=False is bad news: %+v", l)
	}
	if l := r.cells["printer:Count"]; l.text != "2" || l.num != 2 {
		t.Errorf("count %+v", l)
	}
}

func rowNames(rows []Row) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Namespace+"/"+r.Name)
	}
	return strings.Join(out, " ")
}

func threeRows() []Row {
	mk := func(ns, name, status string, n float64) Row {
		return Row{UID: ns + name, Namespace: ns, Name: name, labels: map[string]string{"team": ns},
			cells: map[string]listCell{colStatus: plainCell(status), "restarts": numCell(int64(n))}}
	}
	return []Row{mk("ns2", "b", "Running", 10), mk("ns2", "a", "Running", 9), mk("ns1", "a", "Failed", 0)}
}

func TestListFilters(t *testing.T) {
	item := kindFixture("pods", "Pod", "")
	for name, c := range map[string]struct {
		query string
		regex bool
		f     listFilters
		want  string
	}{
		"nothing":                  {want: "ns2/b ns2/a ns1/a"},
		"name or namespace":        {query: "NS1", want: "ns1/a"},
		"regex":                    {query: "^b$", regex: true, want: "ns2/b"},
		"a broken regex keeps all": {query: "(", regex: true, want: "ns2/b ns2/a ns1/a"},
		"include":                  {f: listFilters{columns: map[string]columnFilter{colStatus: {values: []string{"Failed"}}}}, want: "ns1/a"},
		"exclude":                  {f: listFilters{columns: map[string]columnFilter{colStatus: {values: []string{"Failed"}, exclude: true}}}, want: "ns2/b ns2/a"},
		"label":                    {f: listFilters{labels: []string{"team=ns1"}}, want: "ns1/a"},
		"both must hold":           {query: "b", f: listFilters{labels: []string{"team=ns1"}}, want: ""},
	} {
		if got := rowNames(filterRows(threeRows(), item, c.query, c.regex, &c.f)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestListSortsNumbersAsNumbersAndTiesByName(t *testing.T) {
	rows := threeRows()
	sortRows(rows, "restarts", true)
	if got := rowNames(rows); got != "ns2/b ns2/a ns1/a" {
		t.Errorf("by restarts: %s", got)
	}
	sortRows(rows, colStatus, false)
	if got := rowNames(rows); got != "ns1/a ns2/a ns2/b" {
		t.Errorf("by status: %s", got)
	}
}

func TestColumnsFitTheRoom(t *testing.T) {
	cols := []listColumn{{key: colName}, {key: "a", width: 200, drop: 2}, {key: "b", width: 200, drop: 1}, {key: "c", width: 100}}
	never := func(string) bool { return false }
	w, dropped := fitColumns(cols, 1200, 100, nil, never)
	if len(dropped) != 0 || w[colName]+w["a"]+w["b"]+w["c"] != 1200 {
		t.Errorf("wide: %v %v", w, dropped)
	}
	_, dropped = fitColumns(cols, 520, 100, nil, never)
	if strings.Join(dropped, ",") != "b" {
		t.Errorf("narrow drops %v", dropped)
	}
	_, dropped = fitColumns(cols, 520, 100, nil, func(k string) bool { return k == "b" })
	if strings.Join(dropped, ",") != "a" {
		t.Errorf("a column in use left the table: %v", dropped)
	}
	w, _ = fitColumns(cols, 1200, 100, map[string]float32{"a": 77}, never)
	if w["a"] != 77 {
		t.Errorf("the user's width became %v", w["a"])
	}
}

func TestColumnArrangement(t *testing.T) {
	cols := []listColumn{{key: colName}, {key: "a"}, {key: "b"}, {key: colAge}}
	keys := func(p ListPrefs) string {
		var out []string
		for _, c := range p.arranged(cols) {
			out = append(out, c.key)
		}
		return strings.Join(out, " ")
	}
	for want, p := range map[string]ListPrefs{
		"name a b age":           {},
		"b name a age":           {Pinned: []string{"b"}},
		"name b a age":           {Order: []string{colName, "b", "a", colAge}},
		"name b age a":           {Order: []string{colName, "b", colAge, "a"}},
		"name a b label:app age": {Custom: []customColumn{{Key: "app"}}},
	} {
		if got := keys(p); got != want {
			t.Errorf("%+v: %q, want %q", p, got, want)
		}
	}
	if got := strings.Join(placeShown([]string{"a", "x", "b", "c"}, []string{"c", "a", "b"}), ""); got != "cxab" {
		t.Errorf("placed %s", got)
	}
}

func TestCoverageNotesNeverCallAPartWhole(t *testing.T) {
	cov := func(text string) resourceapi.Coverage {
		var c resourceapi.Coverage
		if err := json.Unmarshal([]byte(text), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	part := cov(`{"status":"partial","scope":{"type":"namespaces","namespaces":{"count":2,"names":["a","b"]}},
	  "read":{"type":"namespaces","namespaces":{"count":1,"names":["a"]}},
	  "gaps":[{"code":"user_forbidden","namespaces":{"count":1,"names":["b"]}}]}`)
	if got := coverageNote(part, "pods"); got != "Partial results. Radar read a; your permissions exclude pods in b." {
		t.Errorf("note %q", got)
	}
	if got := emptyListText("pods", part, false); got != "No pods found in the namespaces Radar could read" {
		t.Errorf("empty %q", got)
	}
	if got := coverageNote(cov(`{"status":"complete"}`), "pods"); got != "" {
		t.Errorf("a whole answer has a note: %q", got)
	}
}

func (h *harness) list(item string, objects ...map[string]any) {
	h.t.Helper()
	items := make([]any, len(objects))
	for i, o := range objects {
		items[i] = o
	}
	h.route("/api/resources/"+strings.SplitN(item, ".", 2)[0], map[string]any{
		"items": items, "coverage": map[string]any{"status": "complete", "gaps": []any{}},
	})
	if h.app.page == "" && h.app.item.ID() == item {
		h.app.reloadList()
	} else {
		h.app.setKind(item)
	}
	h.settle()
}

func deployments() []map[string]any {
	var out []map[string]any
	for _, d := range []struct {
		name string
		n    float64
	}{{"api", 2}, {"web", 2}, {"job", 1}} {
		out = append(out, deploymentFixture("default", d.name, d.n, "app:1")["resource"].(map[string]any))
	}
	return out
}

func TestListFiltersFromTheToolbar(t *testing.T) {
	h := newHarness(t)
	h.list("deployments.apps", deployments()...)
	h.wantTexts("the table", "api", "web", "job")
	h.app.lst.filter(h.app.item).setColumn(colName, columnFilter{values: []string{"web"}})
	h.settle()
	h.wantNoTexts("filtered", "api", "job")
	h.wantTexts("filtered", "web", "Clear filters (1)")
	h.click("Clear filters")
	h.wantTexts("cleared", "api", "web", "job")

	h.app.query = "zzz"
	h.settle()
	h.wantTexts("no match", "No deployments match the current filters")
	h.app.query, h.app.lst.regex = "(", true
	h.settle()
	h.wantTexts("a broken pattern", "Invalid regex pattern", "api")
}

func TestHeaderFilterIncludesAndExcludes(t *testing.T) {
	h := newHarness(t)
	objs := deployments()
	objs[0]["metadata"].(map[string]any)["namespace"] = "prod"
	h.list("deployments.apps", objs...)
	sort := h.app.sort
	h.click("Filter by Namespace")
	h.click("Exclude")
	h.click("prod (1)")
	h.wantNoTexts("without prod", "api")
	if h.app.sort != sort {
		t.Errorf("opening a filter sorted the table: %+v", h.app.sort)
	}
	if f := h.app.lst.filter(h.app.item).columns[colNamespace]; !f.exclude || !slices.Equal(f.values, []string{"prod"}) {
		t.Errorf("filter %+v", f)
	}
}

func TestThirdClickOnAHeadingRestoresTheOrder(t *testing.T) {
	h := newHarness(t)
	var saved map[string]ListPrefs
	h.app.SaveListPrefs = func(p map[string]ListPrefs) error { saved = p; return nil }
	h.list("deployments.apps", deployments()...)
	for i, want := range []ui.SortOrder{{Column: colName}, {Column: colName, Descending: true}, {}} {
		h.click("NAME")
		if h.app.sort != want {
			t.Fatalf("click %d: %+v, want %+v", i+1, h.app.sort, want)
		}
		if p := saved["deployments.apps"]; p.Sort != want.Column || p.Desc != want.Descending {
			t.Errorf("click %d saved %+v", i+1, p)
		}
	}
}

func TestColumnPickerAddsAndPins(t *testing.T) {
	h := newHarness(t)
	var saved map[string]ListPrefs
	h.app.SaveListPrefs = func(p map[string]ListPrefs) error { saved = p; return nil }
	objs := deployments()
	objs[0]["metadata"].(map[string]any)["labels"] = map[string]any{"team": "blue-team"}
	h.list("deployments.apps", objs...)
	h.click("Configure columns")
	h.wantTexts("the picker", "COLUMNS", "Pinned columns stay visible as you scroll.")
	h.click("Pin Namespace")
	h.click("Add label/annotation key…")
	h.click("team (1)")
	h.wantTexts("the new column", "team", "blue-team")
	p := saved["deployments.apps"]
	if !slices.Equal(p.Pinned, []string{colNamespace}) || len(p.Custom) != 1 || p.Custom[0].Key != "team" {
		t.Errorf("saved %+v", p)
	}
	h.click("Reset")
	h.wantNoTexts("after the reset", "blue-team")
}

func TestMetricsJoinThePods(t *testing.T) {
	h := newHarness(t)
	h.route("/api/metrics/top/pods", []any{map[string]any{"namespace": "shop", "name": "web-0", "cpu": 250e6, "memory": 256 << 20,
		"cpuLimit": 500e6, "memoryLimit": 512 << 20,
		"containers": []any{map[string]any{"name": "app", "cpu": 250e6, "cpuLimit": 500e6, "memory": 256 << 20, "memoryLimit": 512 << 20}}}})
	h.route("/api/metrics/top/nodes", []any{})
	h.app.lst.extraKey = "" // read before the routes were there
	h.list("pods", object(t, busyPod))
	h.wantTexts("usage", "250m / 500m", "256Mi / 512Mi", "50%")
}

func TestTooManyObjectsSayHowToNarrow(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/deployments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"too many","error_code":"list_too_large"}`))
	})
	h.app.setKind("deployments.apps")
	h.settle()
	h.wantTexts("the limit", "Too many deployments to show")
}

func TestKeysMoveThroughTheList(t *testing.T) {
	h := newHarness(t)
	h.list("deployments.apps", deployments()...)
	press := func(mods ui.Modifiers, k ui.Key) {
		h.tt.Key(mods, k)
		h.settle()
	}
	press(0, ui.KeyJ)
	if h.app.detail == nil || h.app.detail.name != "api" {
		t.Fatalf("j opened %+v", h.app.detail)
	}
	press(ui.Shift, ui.KeyG)
	if h.app.detail.name != "web" {
		t.Errorf("G went to %s", h.app.detail.name)
	}
	press(0, ui.KeyY)
	if h.app.detail.tab != tabYAML {
		t.Errorf("y shows %s", h.app.detail.tab)
	}
	press(0, ui.KeyB)
	if !h.app.lst.picking {
		t.Error("b shows no checkboxes")
	}
}

func TestFavoriteIsSharedWithTheWebUI(t *testing.T) {
	h := newHarness(t)
	h.list("deployments.apps", deployments()...)
	h.click("Pin Pod")
	if h.app.item.Kind != "Deployment" {
		t.Error("the star opened the kind")
	}
	body := h.written("/api/settings")
	if got := fmt.Sprint(body["pinnedKinds"]); !strings.Contains(got, "Pod") {
		t.Errorf("saved %s", got)
	}
}

// bulkHarness lists the Deployments with the ones named picked.
func bulkHarness(t *testing.T, names ...string) *harness {
	h := newHarness(t)
	h.list("deployments.apps", deployments()...)
	h.app.togglePicking()
	for _, n := range names {
		h.app.lst.pick("default-"+n, true)
	}
	h.settle()
	return h
}

func (h *harness) previews(verb string, uid func(name string) string) {
	h.answer("POST /api/resource-actions/apps/Deployment/"+verb+"/preview", func(body string) (int, any) {
		var req struct {
			Target struct{ Namespace, Name string } `json:"target"`
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			h.t.Error(err)
		}
		return 200, map[string]any{"summary": verb + " " + req.Target.Name, "fromPreview": map[string]any{"digest": "d-" + req.Target.Name},
			"target": map[string]any{"namespace": req.Target.Namespace, "name": req.Target.Name, "uid": uid(req.Target.Name)}}
	})
}

func sameUID(name string) string { return "default-" + name }

func TestBulkRestartSkipsAReplacedTarget(t *testing.T) {
	h := bulkHarness(t, "api", "web")
	h.wantTexts("the bar", "2 selected", "Restart", "Scale", "Delete", "Clear selection")
	h.previews("restart", func(name string) string { return cond(name == "web", "other", "default-"+name) })
	h.answer("POST /api/resource-actions/apps/Deployment/restart/execute", func(string) (int, any) { return 200, map[string]any{"outcome": "applied"} })
	h.app.startBulk(bulkRestart)
	h.tt.Frame()
	h.settle()
	h.wantTexts("the review", "Restart 2 Deployments?", "Selected targets (2)", "Failed", errTargetReplaced.Error())
	h.click("Restart 1 workload")
	writes := h.deletesOf("/api/resource-actions/apps/Deployment/restart/execute")
	if len(writes) != 0 {
		t.Error("a restart deleted something")
	}
	w, ok := h.api.lastWrite("/api/resource-actions/apps/Deployment/restart/execute")
	if !ok || !strings.Contains(w.body, `"api"`) || !strings.Contains(w.body, "d-api") {
		t.Errorf("executed %+v", w)
	}
	if h.app.bulk == nil {
		t.Error("the dialog closed over a target that did not run")
	}
	if h.app.lst.picked["default-api"] || !h.app.lst.picked["default-web"] {
		t.Errorf("picked %v", h.app.lst.picked)
	}
}

func TestBulkScaleReviewsTheNumberTyped(t *testing.T) {
	h := bulkHarness(t, "api", "web")
	h.previews("scale", sameUID)
	h.app.startBulk(bulkScale)
	h.tt.Frame()
	h.settle()
	b := h.app.bulk
	if b.current != 2 || !b.ready() {
		t.Fatalf("current %d, ready %t: %+v %+v", b.current, b.ready(), b, b.targets[0])
	}
	b.replicasText = "0"
	if b.ready() {
		t.Error("ready with previews of another number")
	}
	h.tt.Frame()
	h.settle()
	h.wantTexts("zero", "Scaling to 0 stops every Pod", "Scale to 0")
	w, _ := h.api.lastWrite("/api/resource-actions/apps/Deployment/scale/preview")
	if !strings.Contains(w.body, `"replicas":0`) {
		t.Errorf("previewed %s", w.body)
	}
	b.replicasText = "-1"
	h.settle()
	if b.ready() {
		t.Error("-1 replicas is ready")
	}
}

func TestBulkDeleteBindsToTheObjectsPicked(t *testing.T) {
	h := bulkHarness(t, "api", "job")
	h.answer("DELETE /api/resources/deployments/default/api", func(string) (int, any) { return 200, map[string]any{} })
	h.answer("DELETE /api/resources/deployments/default/job", func(string) (int, any) {
		return http.StatusForbidden, map[string]any{"error": "not allowed"}
	})
	h.app.startBulk(bulkDelete)
	h.tt.Frame()
	h.settle()
	h.click("Delete 2 resources")
	w, ok := h.api.lastWrite("/api/resources/deployments/default/api")
	if !ok || w.query.Get("uid") != "default-api" || w.query.Has("force") {
		t.Errorf("deleted with %+v", w)
	}
	h.wantTexts("what failed", "Failed to delete 1 of 2 resources", "Done", "1 resource deleted")
}

func TestBulkNeverRepeatsAWriteWithoutAnAnswer(t *testing.T) {
	h := bulkHarness(t, "api")
	b := &bulkAction{verb: bulkDelete, item: h.app.item, targets: []*bulkTarget{{namespace: "default", name: "api", uid: "default-api"}}}
	h.app.bulk = b
	h.app.finishBulk(b, b.targets, []error{errors.New("timed out")}, []DeleteResult{{}}, []bool{false})
	if b.title != "Radar could not tell whether every change took effect" || b.ready() {
		t.Errorf("title %q, ready %t", b.title, b.ready())
	}
}

func TestVeleroBackupsAreNotBulkDeleted(t *testing.T) {
	if bulkOffers(KindItem{Resource: "backups", Kind: "Backup", Group: veleroGroup}, bulkDelete) {
		t.Error("a Backup object deleted alone leaves its data")
	}
}

func TestCreateReviewsThenApplies(t *testing.T) {
	h := newHarness(t)
	h.list("deployments.apps", deployments()...)
	h.answer("POST /api/resources/preview", func(string) (int, any) {
		return 200, map[string]any{"context": "kind-demo", "documents": []any{map[string]any{"index": 0, "status": "accepted", "kind": "Deployment",
			"name": "my-deployment", "namespace": "default", "action": "create", "predictedYaml": "kind: Deployment\n"}}}
	})
	h.answer("POST /api/resources/apply", func(string) (int, any) {
		return 200, []any{map[string]any{"kind": "Deployment", "name": "my-deployment", "namespace": "default", "apiVersion": "apps/v1", "created": true}}
	})
	h.click("Create Deployment")
	d := h.app.creating
	if d == nil || !strings.Contains(d.code.Buffer.String(), "name: my-deployment") {
		t.Fatal("no skeleton to start from")
	}
	h.click("Create")
	h.click("Review")
	w, _ := h.api.lastWrite("/api/resources/preview")
	if !strings.Contains(w.body, `"mode":"create"`) {
		t.Errorf("previewed %s", w.body)
	}
	if _, wrote := h.api.lastWrite("/api/resources/apply"); wrote {
		t.Fatal("applied before the review")
	}
	h.click("Create reviewed resources")
	w, _ = h.api.lastWrite("/api/resources/apply")
	if w.query.Get("mode") != "create" || !w.query.Has("reviewedVersions") {
		t.Errorf("applied with %v", w.query)
	}
	if h.app.creating != nil || h.app.detail == nil || h.app.detail.name != "my-deployment" {
		t.Error("the new object is not open")
	}
}

func TestCreateKeepsWhatWasMadeBeforeAFailure(t *testing.T) {
	h := newHarness(t)
	h.list("deployments.apps", deployments()...)
	doc := func(i int, name string) map[string]any {
		return map[string]any{"index": i, "status": "accepted", "kind": "ConfigMap", "name": name, "action": "create"}
	}
	h.answer("POST /api/resources/preview", func(string) (int, any) {
		return 200, map[string]any{"documents": []any{doc(0, "one"), doc(1, "two")}}
	})
	h.answer("POST /api/resources/apply", func(string) (int, any) {
		return http.StatusForbidden, map[string]any{"error": "document 2: forbidden", "results": []any{map[string]any{"kind": "ConfigMap", "name": "one", "created": true}}}
	})
	h.app.startCreate(h.app.item)
	h.app.creating.opts.create = true
	h.app.reviewCreate(h.app.creating)
	h.settle()
	h.app.applyCreate(h.app.creating)
	h.settle()
	h.wantTexts("the failure", "Not everything was written", "Already created: ConfigMap one")
	if h.app.creating.opts.create {
		t.Error("creating again would fail on the object that exists")
	}
}

func TestImportAsksBeforeReplacingWhatWasTyped(t *testing.T) {
	h := newHarness(t)
	name, text := "a.yaml", "kind: Secret\n"
	h.app.OpenText = func() (string, string, error) { return name, text, nil }
	h.app.startCreate(h.app.item)
	d := h.app.creating
	h.app.importYAML(d)
	h.settle()
	if d.code.Buffer.String() != text || d.file != name {
		t.Fatalf("imported %q", d.code.Buffer.String())
	}
	d.code.Buffer.Set("mine")
	h.app.importYAML(d)
	h.settle()
	if d.pending == nil || d.code.Buffer.String() != "mine" {
		t.Fatal("the file replaced what was typed")
	}
	h.click("Replace")
	if d.code.Buffer.String() != text {
		t.Error("the file was not taken")
	}
	name = "a.txt"
	h.app.importYAML(d)
	h.settle()
	if d.err == nil {
		t.Error("a .txt file was taken")
	}
}

func TestAFinishedPodIsNoProblem(t *testing.T) {
	p := typed[corev1.Pod](object(t, `{"metadata":{"name":"migrate"},"status":{"phase":"Succeeded","conditions":[
		{"type":"PodReadyToStartContainers","status":"False","message":"pod sandbox is not ready"}]}}`))
	if got := podProblems(p, time.Now()); len(got) != 0 {
		t.Errorf("a finished pod has problems %q", got)
	}
	p.Status.Phase = corev1.PodPending
	if got := podProblems(p, time.Now()); !slices.Contains(got, "Sandbox Startup Stalled") {
		t.Errorf("a pod that can't start has problems %q", got)
	}
}

func TestFilterChipsLiftAFilter(t *testing.T) {
	h := bulkHarness(t, "api")
	f := h.app.lst.filter(h.app.item)
	f.setColumn("status", columnFilter{values: []string{"nothing"}})
	h.tt.Frame()
	h.settle()
	h.wantTexts("the chips", "Status: nothing")
	h.click("Remove Status: nothing")
	h.settle()
	if len(f.columns) != 0 {
		t.Errorf("columns still filter: %v", f.columns)
	}
}
