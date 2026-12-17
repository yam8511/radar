package nativeui

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

func TestExtraActionsFollowKindAndState(t *testing.T) {
	verbs := func(item KindItem, obj map[string]any) string {
		var out []string
		for _, a := range extraActions(&detailState{item: item, read: ResourceRead{Resource: obj}}) {
			out = append(out, a.Verb)
		}
		return strings.Join(out, ",")
	}
	cron := KindItem{Kind: "CronJob", Group: "batch"}
	for name, c := range map[string]struct {
		item KindItem
		obj  map[string]any
		want string
	}{
		"deployment":     {KindItem{Kind: "Deployment", Group: "apps"}, map[string]any{}, "set-images"},
		"rollout":        {KindItem{Kind: "Rollout", Group: "argoproj.io"}, map[string]any{}, "set-images,restart,rollback"},
		"cronjob":        {cron, map[string]any{}, "trigger,cron-suspend"},
		"suspended":      {cron, map[string]any{"spec": map[string]any{"suspend": true}}, "trigger,cron-resume"},
		"deleting":       {cron, map[string]any{"metadata": map[string]any{"deletionTimestamp": "2026-01-01T00:00:00Z"}}, ""},
		"another's kind": {KindItem{Kind: "CronJob", Group: "example.com"}, map[string]any{}, ""},
	} {
		if got := verbs(c.item, c.obj); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestDeleteShowsWhatGoesTooAndForceNeedsTheSameObject(t *testing.T) {
	h := webDeployment(t)
	h.route("/api/resources/deployments/default/web/cascade-preview", map[string]any{
		"basis": "ownerReferences", "dependents": []any{
			map[string]any{"kind": "ReplicaSet", "namespace": "default", "name": "web-abc"},
			map[string]any{"kind": "Pod", "namespace": "default", "name": "web-1"}},
		"coverage": map[string]any{"complete": false},
	})
	h.app.chooseAction(actDelete)
	if h.app.dialogReady(h.app.dlg) {
		t.Error("delete was ready before the preview answered")
	}
	h.settle()
	h.wantTexts("the preview", "Garbage collection is expected to delete 2 dependent resources",
		"This preview is partial: Radar may not collect or you may not be allowed to read all dependents. Additional resources may be deleted.")
	h.click("Garbage collection is expected to delete 2 dependent resources")
	h.wantTexts("the open list", "ReplicaSet (1)", "Pod (1)")

	h.app.dlg.force = true
	h.tt.Frame()
	h.wantTexts("the forced button", "Force Delete")
	h.app.dlg.uid = "another"
	h.app.runAction(h.app.dlg)
	h.settle()
	if n := len(h.deletesOf("/api/resources/deployments/default/web")); n != 0 {
		t.Fatalf("a replaced object was force deleted (%d)", n)
	}
	if h.app.dlg == nil || h.app.dlg.err == nil {
		t.Fatal("the refusal was not shown")
	}
}

func TestSetImageSendsOnlyWhatChangedAndKeepsDraftsWhenRefused(t *testing.T) {
	h := webDeployment(t)
	images := map[string]any{
		"target": map[string]any{"kind": "Deployment", "resource": "deployments", "namespace": "default", "name": "web"},
		"containers": []any{
			map[string]any{"name": "app", "type": "container", "image": "nginx:1.27"},
			map[string]any{"name": "log", "type": "container", "image": "fluent:1"}},
		"behavior": map[string]any{"type": "RollingUpdate"},
	}
	h.route("/api/workloads/deployments/default/web/images", images)
	h.app.chooseAction(actImages)
	h.settle()
	h.wantTexts("the dialog", "Update container images", "app", "nginx:1.27", "No changes")
	dl := h.app.setImage
	if dl.ready() {
		t.Error("ready with nothing changed")
	}
	*dl.drafts[dl.have.Containers[1].key()] = ""
	h.tt.Frame()
	h.wantTexts("an empty image", "Enter an image for every container")
	*dl.drafts[dl.have.Containers[1].key()] = "fluent:1"
	*dl.drafts[dl.have.Containers[0].key()] = "nginx:1.28"
	h.tt.Frame()

	status := http.StatusConflict
	for _, m := range []string{"PATCH", "POST", "PUT"} {
		h.answer(m+" /api/workloads/deployments/default/web/images", func(string) (int, any) {
			if status != 200 {
				return status, map[string]any{"error": "the images changed"}
			}
			return 200, map[string]any{}
		})
	}
	h.click("Update 1 image")
	if h.app.setImage != dl || dl.sendErr == nil || *dl.drafts[dl.have.Containers[0].key()] != "nginx:1.28" {
		t.Fatalf("after the refusal: open %v, err %v", h.app.setImage == dl, dl.sendErr)
	}
	status = 200
	h.click("Update 1 image")
	w, _ := h.api.lastWrite("/api/workloads/deployments/default/web/images")
	if !strings.Contains(w.body, "nginx:1.28") || strings.Contains(w.body, `"fluent`) {
		t.Errorf("sent %s", w.body)
	}
	if h.app.setImage != nil {
		t.Error("the dialog stayed open")
	}
	h.wantTexts("the result", "Updated 1 image of Deployment default/web")
}

func secretHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	soon := time.Now().Add(3 * 24 * time.Hour).UTC().Format(time.RFC3339)
	h.route("/api/resources/secrets/default/login", map[string]any{
		"resource": map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
			"metadata": map[string]any{"name": "login", "namespace": "default", "uid": "s1", "resourceVersion": "4"},
			"data":     map[string]any{"user": base64.StdEncoding.EncodeToString([]byte("demo-user")), "blob": "//4="},
		},
		"certificateInfo": map[string]any{"certificates": []any{map[string]any{"subject": "web.example.com", "notAfter": soon}}},
	})
	h.app.openDetail(KindItem{Resource: "secrets", Kind: "Secret", Label: "Secrets", Version: "v1"}, "default", "login")
	h.settle()
	return h
}

func TestSecretValuesStayHiddenUntilAsked(t *testing.T) {
	h := secretHarness(t)
	h.wantTexts("the secret", "user", "blob", "Certificate · tls.crt", "web.example.com")
	h.wantNoTexts("the hidden value", "demo-user")
	if !strings.Contains(h.allText(), "Certificate expires in") {
		t.Error("no warning about the certificate")
	}
	h.app.detail.secret.shown["user"] = true
	h.app.detail.secret.shown["blob"] = true
	h.tt.Frame()
	h.wantTexts("the shown values", "demo-user", "[binary data]")

	if text := h.app.detail.code.Buffer.String(); strings.Contains(text, base64.StdEncoding.EncodeToString([]byte("demo-user"))) {
		t.Error("the YAML shows a value nobody asked for")
	}

	status := http.StatusConflict
	h.answer("PUT /api/resources/secrets/default/login", func(string) (int, any) {
		return status, map[string]any{"error": "conflict"}
	})
	v := h.app.detail.secret
	v.editing, v.text, v.confirm = "user", "new-user", true
	h.tt.Frame()
	h.wantTexts("the confirmation", `Update key "user" in secret "login"?`)
	h.click("Update")
	if !strings.HasPrefix(v.err, "This Secret changed after it loaded") || v.editing != "user" || v.text != "new-user" {
		t.Fatalf("after the conflict: %q, editing %q", v.err, v.editing)
	}
	status = 200
	h.app.saveSecretValue(h.app.detail)
	h.settle()
	w, _ := h.api.lastWrite("/api/resources/secrets/default/login")
	if !strings.Contains(w.body, base64.StdEncoding.EncodeToString([]byte("new-user"))) || !strings.Contains(w.body, "//4=") {
		t.Error("the save lost a value")
	}
	if v.editing != "" {
		t.Error("still editing after the save")
	}
}

func filesHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.app.PickFile = func() (string, error) { return "", nil }
	h.route("/api/pods/default/web-1/files", map[string]any{"root": map[string]any{"path": "/", "type": "dir", "children": []any{
		map[string]any{"name": "notes.txt", "path": "/notes.txt", "type": "file", "size": 5},
		map[string]any{"name": "etc", "path": "/etc", "type": "dir"},
		map[string]any{"name": "link", "path": "/link", "type": "symlink", "linkTarget": "/etc"},
	}}})
	h.app.openFiles(dockPod())
	h.settle()
	return h
}

func TestPodFilesListPreviewAndUpload(t *testing.T) {
	h := filesHarness(t)
	f := h.app.files
	h.wantTexts("the files", "Pod Files", "etc", "notes.txt", "link → /etc", "3 items · Container: app")
	if f.root.Children[0].Name != "etc" {
		t.Error("folders don't come first")
	}
	f.filter = "zzz"
	h.tt.Frame()
	h.wantTexts("no match", "No files match your filter")
	f.filter = ""
	h.tt.Frame()

	h.route("/api/pods/default/web-1/file", map[string]any{"content": "hello", "size": 5})
	h.click("notes.txt")
	h.wantTexts("the preview", "hello")
	h.click("Back to files")

	local := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(local, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.answer("POST /api/pods/default/web-1/files/upload", func(string) (int, any) {
		return 200, map[string]any{"path": "/notes.txt", "size": 7, "replaced": true}
	})
	h.app.startUpload(f, local)
	h.settle()
	if _, sent := h.api.lastWrite("/api/pods/default/web-1/files/upload"); sent {
		t.Fatal("replaced a file without asking")
	}
	h.wantTexts("the question", "Replace notes.txt?")
	h.click("Replace file")
	if w, _ := h.api.lastWrite("/api/pods/default/web-1/files/upload"); w.body != "changed" {
		t.Errorf("sent %q", w.body)
	}
	if !strings.HasPrefix(f.said, "Replaced /notes.txt") {
		t.Errorf("said %q", f.said)
	}

	link := filepath.Join(filepath.Dir(local), "link")
	if err := os.WriteFile(link, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.startUpload(f, link)
	if f.failed != "link is a symlink here; uploads never follow symlinks." {
		t.Errorf("a symlink: %q", f.failed)
	}
}

func TestUploadBlockedReadsTheMounts(t *testing.T) {
	pod := map[string]any{"spec": map[string]any{
		"containers": []any{map[string]any{"name": "app", "securityContext": map[string]any{"readOnlyRootFilesystem": true},
			"volumeMounts": []any{
				map[string]any{"name": "data", "mountPath": "/data/"},
				map[string]any{"name": "conf", "mountPath": "/data/conf"},
				map[string]any{"name": "data", "mountPath": "/ro", "readOnly": true},
				map[string]any{"name": "conf", "mountPath": "/data/one.yaml", "subPath": "one.yaml"},
			}}},
		"volumes": []any{map[string]any{"name": "data", "emptyDir": map[string]any{}}, map[string]any{"name": "conf", "configMap": map[string]any{"name": "c"}}},
	}}
	for dir, want := range map[string]string{
		"/": "root filesystem is read-only", "/data": "", "/data/sub": "", "/data/conf/x": "/data/conf is a ConfigMap volume",
		"/ro": "/ro is mounted read-only", "/database": "root filesystem is read-only",
	} {
		if got := uploadBlocked(pod, "app", dir); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
	if got := fileMountReason(pod, "app", "/data/one.yaml"); !strings.HasSuffix(got, "Change the ConfigMap instead.") {
		t.Errorf("a file mount: %q", got)
	}
}

func TestPodDebugStartsAContainerAndOpensItsTerminal(t *testing.T) {
	h, _ := dockHarness(t)
	h.route("/api/pods/default/web-1/debug-access", map[string]any{"state": "allowed", "image": "busybox:1"})
	h.answer("POST /api/pods/default/web-1/debug", func(string) (int, any) {
		return 200, map[string]any{"containerName": "debug-1", "image": "busybox:1", "status": "running"}
	})
	h.app.openPodDebug(dockPod(), "")
	h.settle()
	h.wantTexts("the dialog", "Debug Pod", "Target container", "Debug image")
	h.click("Start debug container")
	w := h.written("/api/pods/default/web-1/debug")
	if w["targetContainer"] != "app" || w["uid"] != "uid-1" || w["image"] != nil {
		t.Errorf("sent %v", w)
	}
	if h.app.debug != nil {
		t.Error("the dialog stayed open")
	}
	tab := h.app.dock.tab(h.app.dock.active)
	if tab == nil || tab.container != "debug-1" {
		t.Fatalf("terminal %+v", tab)
	}

	h.route("/api/pods/default/web-1/debug-access", map[string]any{"state": "denied"})
	h.app.openPodDebug(dockPod(), "")
	h.settle()
	h.wantTexts("the refusal", "You can't add debug containers to this Pod")
	if h.app.debug.ready() {
		t.Error("ready although it is denied")
	}
}

func TestPortForwardMenu(t *testing.T) {
	h, _ := dockHarness(t)
	h.route("/api/resources/pods/default/web-1", map[string]any{"resource": dockPod()})
	h.route("/api/portforwards/available/pod/default/web-1", map[string]any{"ports": []any{map[string]any{"port": 8080, "protocol": "TCP", "name": "http"}}})
	openWeb1(t, h)
	h.click("Port Forward")
	h.settle()
	h.wantTexts("the menu", "8080/TCP · http", "All forwarding options")
}

// The schema of a small object, in the shape the server answers.
var testSchemas = map[string]any{
	"documents": []any{map[string]any{"index": 0, "status": "available", "bundleKey": "b", "schemaRef": "#/definitions/Thing"}},
	"bundles": map[string]any{"b": map[string]any{"definitions": map[string]any{
		"Thing": map[string]any{"type": "object", "required": []any{"spec"}, "properties": map[string]any{
			"apiVersion": map[string]any{"type": "string"}, "kind": map[string]any{"type": "string"},
			"metadata": map[string]any{"type": "object"},
			"spec":     map[string]any{"allOf": []any{map[string]any{"$ref": "#/definitions/Spec"}}, "description": "What is wanted."},
		}},
		"Spec": map[string]any{"type": "object", "required": []any{"size"}, "properties": map[string]any{
			"size":   map[string]any{"type": "integer"},
			"port":   map[string]any{"x-kubernetes-int-or-string": true},
			"policy": map[string]any{"type": "string", "enum": []any{"Always", "Never"}},
			"paused": map[string]any{"type": "boolean"},
			"items":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/definitions/Item"}},
			"labels": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
		}},
		"Item": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}}},
	}}},
}

func testDocSchema(t *testing.T) *docSchema {
	t.Helper()
	h := newHarness(t)
	h.answer("POST /api/resources/schemas", func(string) (int, any) { return 200, testSchemas })
	got, err := h.app.client.YAMLSchemas(t.Context(), []yamlIdentity{{APIVersion: "v1", Kind: "Thing"}})
	if err != nil {
		t.Fatal(err)
	}
	return got.doc(0)
}

func TestSchemaCheck(t *testing.T) {
	s := testDocSchema(t)
	check := func(text string) []string {
		docs, bad := parseYAMLText(text)
		if len(bad) > 0 {
			t.Fatalf("%q does not parse: %v", text, bad)
		}
		var out []string
		for _, p := range s.check(docs[0]) {
			out = append(out, p.Text)
		}
		return out
	}
	if got := check("apiVersion: v1\nkind: Thing\nmetadata:\n  anything: 1\nspec:\n  size: 3\n  port: http\n  labels:\n    a: b\n"); len(got) != 0 {
		t.Errorf("a right object: %q", got)
	}
	got := check("kind: Thing\nspec:\n  size: big\n  policy: Maybe\n  siez: 1\n  items:\n  - name: a\n    valu: b\n")
	want := []string{`Incorrect type. Expected "integer".`, "Value is not accepted. Valid values: Always, Never.",
		"Property siez is not in the cluster's schema.", "Property valu is not in the cluster's schema."}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := check("kind: Thing\n"); !slices.Equal(got, []string{`Missing property "spec".`}) {
		t.Errorf("missing: %q", got)
	}
	if _, bad := parseYAMLText("a: 1\nb: [1\nc: 2\n"); len(bad) != 1 || !bad[0].Blocking {
		t.Errorf("broken YAML: %v", bad)
	}
}

// Each text has the caret at the bar.
func TestSuggestionsFollowTheCaret(t *testing.T) {
	s := testDocSchema(t)
	for text, want := range map[string]string{
		"kind: Thing\n|": "spec,apiVersion,metadata",
		"spec:\n  |":     "size,items,labels,paused,policy,port",
		"spec:\n  size: 1\n  p|\n  paused: true\n":                "items,labels,policy,port",
		"spec:\n  policy: |":                                      "Always,Never",
		"spec:\n  paused: t|":                                     "true,false",
		"spec:\n  items:\n  - name: a\n    |":                     "value",
		"spec:\n  items:\n  - |":                                  "name,value",
		"spec:\n  items:\n    - name: a\n    - name: b\n      v|": "value",
		"spec:\n  items:\n  - name: a\n  |":                       "size,labels,paused,policy,port",
		"spec:\n  labels:\n    a: b\n  po|":                       "size,items,paused,policy,port",
		"metadata:\n  |":                                          "",
	} {
		before, after, _ := strings.Cut(text, "|")
		line := strings.Count(before, "\n")
		col := len(before) - strings.LastIndex(before, "\n") - 1
		var got []string
		for _, g := range s.suggest(placeAt(strings.Split(before+after, "\n"), line, col)) {
			got = append(got, g.Label)
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%q: %q, want %q", text, strings.Join(got, ","), want)
		}
	}
}

func TestBrokenYAMLCannotBeReviewed(t *testing.T) {
	h := webDeployment(t)
	h.answer("POST /api/resources/schemas", func(string) (int, any) { return 200, testSchemas })
	h.app.startEdit()
	h.tt.Frame()
	h.settle()
	ed := h.app.detail.edit
	if ed == nil || !ed.force {
		t.Fatal("not editing, or Force starts off")
	}
	ed.code.Buffer.Set("a: 1\nb: [1\nc: 2\n")
	h.tt.Frame()
	h.settle()
	if len(ed.assist.errors) != 1 || !strings.Contains(h.allText(), ed.assist.errors[0]) {
		t.Errorf("errors %q not shown", ed.assist.errors)
	}
	ds := ed.code.Diagnostics()
	if len(ds) != 1 || ds[0].Severity != editor.SeverityError {
		t.Errorf("diagnostics %+v", ds)
	}
}

func TestDuplicateAndShareLink(t *testing.T) {
	h := webDeployment(t)
	h.app.duplicate(h.app.detail)
	h.tt.Frame()
	h.settle()
	h.wantTexts("the copy", "Duplicate Deployment web")
	if text := h.app.creating.code.Buffer.String(); !strings.Contains(text, "name: web") || strings.Contains(text, "uid:") {
		t.Errorf("the copy reads\n%s", text)
	}
	u, err := url.Parse(h.app.objectLink(h.app.detail))
	if err != nil || u.Path != "/resources/deployments" || u.Query().Get("resource") != "default/web" || u.Query().Get("apiGroup") != "apps" {
		t.Errorf("link %v, %v", u, err)
	}
}

func TestSaveErrorText(t *testing.T) {
	got, more := saveErrorText(`Pod "web" is invalid: spec: Forbidden: pod updates may not change fields other than images{...}`)
	if got != "Cannot update spec: pod updates may not change fields other than images" || !more {
		t.Errorf("%q, %v", got, more)
	}
	if got, more := saveErrorText("no"); got != "no" || more {
		t.Errorf("%q, %v", got, more)
	}
}
