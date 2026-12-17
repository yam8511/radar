package nativeui

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

type recordedWrite struct {
	method, path string
	query        url.Values
	body         string
}

func (f *fakeAPI) lastWrite(path string) (recordedWrite, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.writes) - 1; i >= 0; i-- {
		if f.writes[i].path == path {
			return f.writes[i], true
		}
	}
	return recordedWrite{}, false
}

var deploymentItem = KindItem{Resource: "deployments", Kind: "Deployment", Group: "apps", Version: "v1", Label: "Deployments"}

func openDeployment(t *testing.T, h *harness) {
	t.Helper()
	h.app.openDetail(deploymentItem, "default", "web")
	h.settle()
	if h.app.detail == nil || !h.app.detail.loaded {
		t.Fatal("deployment did not open")
	}
}

func TestEditReviewApplyIsBoundToTheReview(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.app.chooseAction(actEdit)
	h.settle()
	ed := h.app.detail.edit
	text := ed.code.Buffer.String()
	for _, want := range []string{"apiVersion: v1", "kind: Pod", "name: web-1"} {
		if !strings.Contains(text, want) {
			t.Errorf("editable YAML lacks %q:\n%s", want, text)
		}
	}
	for _, gone := range []string{"uid:", "creationTimestamp", "status:"} {
		if strings.Contains(text, gone) {
			t.Errorf("editable YAML keeps %q:\n%s", gone, text)
		}
	}
	edited := text + "# edited\n"
	ed.code.Buffer.Set(edited)
	if err := h.tt.Click("Review changes"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if ed.review == nil || !h.tt.HasText("accepted") {
		t.Fatalf("no review; err %v texts %q", ed.err, h.tt.Texts())
	}

	// A change after the review needs another review.
	ed.code.Buffer.Set(edited + "# more\n")
	h.app.applyEdit()
	if ed.err == nil {
		t.Fatal("applied text that was not reviewed")
	}
	ed.code.Buffer.Set(edited)
	ed.err = nil

	if err := h.tt.Click("Apply"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	w, ok := h.api.lastWrite("/api/resources/apply")
	if !ok {
		t.Fatal("apply never sent")
	}
	if w.body != edited || w.query.Get("reviewedContext") != "kind-demo" {
		t.Fatalf("apply %q %v", w.body, w.query)
	}
	var versions map[string]string
	_ = json.Unmarshal([]byte(w.query.Get("reviewedVersions")), &versions)
	if versions["0"] != "42" {
		t.Fatalf("reviewedVersions %v", versions)
	}
	if h.app.detail.edit != nil {
		t.Error("edit stayed open after apply")
	}
}

func TestDeleteSendsPreconditionsAndClosesTheObject(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.app.detail.read.Resource["metadata"].(map[string]any)["resourceVersion"] = "9"
	h.app.chooseAction(actDelete)
	h.settle()
	if !h.tt.HasText("Delete Pod default/web-1?") {
		t.Fatalf("no confirmation; texts %q", h.tt.Texts())
	}
	if err := h.tt.Click("Delete"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	w, ok := h.api.lastWrite("/api/resources/pods/default/web-1")
	if !ok || w.method != "DELETE" || w.query.Get("uid") != "default/web-1" || w.query.Get("resourceVersion") != "9" {
		t.Fatalf("delete %+v", w)
	}
	if h.app.detail != nil || h.app.dlg != nil {
		t.Error("the deleted object or its dialog stayed open")
	}
}

func TestScaleRestartAndRollback(t *testing.T) {
	h := newHarness(t)
	openDeployment(t, h)

	h.app.chooseAction(actScale)
	if h.app.dlg.replicas != 2 {
		t.Fatalf("scale starts at %v", h.app.dlg.replicas)
	}
	h.app.dlg.replicasText = "5"
	h.tt.Frame()
	if err := h.tt.Click("Scale to 5"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if w, _ := h.api.lastWrite("/api/workloads/deployments/default/web/scale"); w.body != `{"replicas":5}` {
		t.Fatalf("scale body %q", w.body)
	}

	h.app.chooseAction(actRestart)
	h.app.runAction(h.app.dlg)
	h.settle()
	if w, _ := h.api.lastWrite("/api/workloads/deployments/default/web/restart"); w.body != `{"uid":"dep-uid"}` {
		t.Fatalf("restart body %q", w.body)
	}

	h.api.mu.Lock()
	h.api.restartCode = "workload_paused"
	h.api.mu.Unlock()
	h.app.chooseAction(actRestart)
	dl := h.app.dlg
	h.app.runAction(dl)
	h.settle()
	if dl.err == nil || !strings.Contains(dl.err.Error(), "resume it first") || h.app.dlg != dl {
		t.Fatalf("paused refusal %v", dl.err)
	}
	dl.open = false
	h.tt.Frame()

	h.app.chooseAction(actRollback)
	h.settle()
	if h.app.dialogReady(h.app.dlg) {
		t.Fatal("rollback ready before a revision was chosen")
	}
	if err := h.tt.Click("Revision 1"); err != nil {
		t.Fatalf("%v; texts %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	h.wantTexts("the comparison", "#2 (current) vs #1")
	h.answer("POST /api/resource-actions/apps/Deployment/rollback/preview", func(string) (int, any) {
		return 200, map[string]any{"summary": "Roll back to revision 1", "fromPreview": map[string]any{"digest": "d1"},
			"target": map[string]any{"namespace": "default", "name": "web", "uid": "dep-uid"}}
	})
	h.answer("POST /api/resource-actions/apps/Deployment/rollback/execute", func(string) (int, any) {
		return 200, map[string]any{"outcome": "applied"}
	})
	h.click("Roll back to 1")
	if h.app.dlg == nil || h.app.dlg.reviewed == nil {
		t.Fatalf("no review; texts %q", h.tt.Texts())
	}
	h.app.runAction(h.app.dlg)
	h.settle()
	if w, _ := h.api.lastWrite("/api/resource-actions/apps/Deployment/rollback/execute"); !strings.Contains(w.body, `"revision":1`) {
		t.Fatalf("rollback body %q", w.body)
	}
}

func TestDrainShowsThePlanFirst(t *testing.T) {
	h := newHarness(t)
	h.app.openDetail(KindItem{Resource: "nodes", Kind: "Node", Label: "Nodes", Cluster: true}, "", "n1")
	h.settle()
	h.app.chooseAction(actDrain)
	h.settle()
	if !h.tt.HasText("Estimate: 1 evicted, 1 skipped, 0 may block") || !h.tt.HasText("DaemonSet") {
		t.Fatalf("plan not shown; texts %q", h.tt.Texts())
	}
	if err := h.tt.Click("Drain"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	w, ok := h.api.lastWrite("/api/nodes/n1/drain")
	if !ok || !strings.Contains(w.body, `"deleteEmptyDirData":true`) {
		t.Fatalf("drain %+v", w)
	}
}

func TestActionsFollowKindAndState(t *testing.T) {
	verbs := func(kind string, obj map[string]any) string {
		d := &detailState{item: KindItem{Kind: kind}, loaded: true, read: ResourceRead{Resource: obj}}
		var out []string
		for _, a := range actionsFor(d) {
			out = append(out, a.Verb)
		}
		return strings.Join(out, ",")
	}
	cases := map[string]struct {
		kind string
		obj  map[string]any
		want string
	}{
		"deployment": {"Deployment", map[string]any{}, "edit,scale,restart,rollback,pause,delete"},
		"paused":     {"Deployment", map[string]any{"spec": map[string]any{"paused": true}}, "edit,scale,restart,rollback,resume,delete"},
		"node":       {"Node", map[string]any{}, "edit,cordon,drain,delete"},
		"cordoned":   {"Node", map[string]any{"spec": map[string]any{"unschedulable": true}}, "edit,uncordon,drain,delete"},
		"secret":     {"Secret", map[string]any{}, "delete"},
		"configmap":  {"ConfigMap", map[string]any{}, "edit,delete"},
	}
	for name, c := range cases {
		if got := verbs(c.kind, c.obj); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestEditableYAMLForACRDUsesItsVersion(t *testing.T) {
	item := KindItem{Resource: "certificates", Kind: "Certificate", Group: "cert-manager.io", Version: "v1", CRD: true}
	text, err := EditableYAML(map[string]any{"metadata": map[string]any{"name": "c", "resourceVersion": "1", "managedFields": []any{}}}, item)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "apiVersion: cert-manager.io/v1") || strings.Contains(text, "resourceVersion") || strings.Contains(text, "managedFields") {
		t.Fatalf("%s", text)
	}
}

// deploymentVersion is called with f.mu held, from the handler.
func (f *fakeAPI) deploymentVersion() string {
	if f.depRV == "" {
		return "7"
	}
	return f.depRV
}

func TestRefusedDeleteRebindsToTheCurrentVersion(t *testing.T) {
	h := newHarness(t)
	openDeployment(t, h)
	h.app.chooseAction(actDelete)
	dl := h.app.dlg
	h.api.mu.Lock()
	h.api.depRV = "8"
	h.api.mu.Unlock()

	h.app.runAction(dl)
	h.settle()
	if dl.err == nil || !strings.Contains(dl.err.Error(), "now version 8") || dl.version != "8" {
		t.Fatalf("after a refusal: err %v version %q", dl.err, dl.version)
	}
	if h.app.detail == nil {
		t.Fatal("the object closed although it was not deleted")
	}

	h.app.runAction(dl)
	h.settle()
	if h.app.dlg != nil || h.app.detail != nil {
		t.Fatalf("second delete did not go through: %v", dl.err)
	}
}
