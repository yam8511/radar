package nativeui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestImageProblemReadsTheServersReason(t *testing.T) {
	body := func(v map[string]any) []byte { b, _ := json.Marshal(v); return b }
	for _, tc := range []struct {
		name string
		err  error
		want imageProblem
	}{
		{"registry auth", &APIError{Status: 401, Message: "Authentication required for this image", Body: body(map[string]any{"error": "x", "registryType": "aws"})},
			imageProblem{kind: "auth", message: "Authentication required for this image", registryType: "aws"}},
		{"secrets off", &APIError{Status: 401, Message: "Radar couldn't use the Pod's image pull Secrets", Body: body(map[string]any{"reason": "radar_kind_not_collected", "registryType": "generic"})},
			imageProblem{kind: "secretsUncollected", message: "Radar couldn't use the Pod's image pull Secrets"}},
		{"node only", &APIError{Status: 404, Message: "m", Body: body(map[string]any{"reason": "node_only", "registry": "docker.io"})},
			imageProblem{kind: "nodeOnly", message: "m", registry: "docker.io"}},
		{"unreachable", &APIError{Status: 502, Message: "m", Body: body(map[string]any{"reason": "registry_unreachable", "registry": "r.example"})},
			imageProblem{kind: "unreachable", message: "m", registry: "r.example"}},
		{"other", &APIError{Status: 500, Message: "boom", Body: []byte("not json")}, imageProblem{kind: "other", message: "boom"}},
		{"wrong types", &APIError{Status: 502, Message: "m", Body: body(map[string]any{"reason": 7, "registry": true})}, imageProblem{kind: "other", message: "m"}},
	} {
		if got := imageProblemOf(tc.err); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestImageAuthCommandAndRegistry(t *testing.T) {
	for _, tc := range []struct{ method, image, want string }{
		{"google", "us-docker.pkg.dev/p/r/app:1", "gcloud auth configure-docker us-docker.pkg.dev --quiet"},
		{"aws", "1234.dkr.ecr.eu-west-1.amazonaws.com/app", "aws ecr get-login-password --region eu-west-1 | docker login --username AWS --password-stdin 1234.dkr.ecr.eu-west-1.amazonaws.com"},
		{"azure", "acme.azurecr.io/app", "az acr login --name acme"},
		{"docker", "nginx", "docker login"},
		{"generic", "nginx:1.27", "docker login docker.io"},
		{"credentials", "library/nginx", "docker login docker.io"},
		{"anything", "localhost:5000/app", "docker login docker.io"},
		{"anything", "registry.example.com/app", "docker login registry.example.com"},
	} {
		if got := imageAuthCommand(tc.method, tc.image); got != tc.want {
			t.Errorf("%s %s: got %q, want %q", tc.method, tc.image, got, tc.want)
		}
	}
	for n, want := range map[int64]string{0: "0 B", 512: "512 B", 1024: "1 KB", 1536: "1.5 KB", 13107200: "12.5 MB"} {
		if got := imageBytes(n); got != want {
			t.Errorf("imageBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func imageTree() *imageNode {
	return &imageNode{Name: "/", Path: "/", Type: "dir", Children: []*imageNode{
		{Name: "bin", Path: "/bin", Type: "dir", Children: []*imageNode{
			{Name: "busybox", Path: "/bin/busybox", Type: "file", Size: 1536, Permissions: "-rwxr-xr-x"},
			{Name: "sh", Path: "/bin/sh", Type: "symlink", LinkTarget: "/bin/busybox"},
		}},
		{Name: "usr", Path: "/usr", Type: "dir", Children: []*imageNode{
			{Name: "lib", Path: "/usr/lib", Type: "dir", Children: []*imageNode{
				{Name: "libc.so", Path: "/usr/lib/libc.so", Type: "file", Size: 2048},
			}},
		}},
		{Name: "empty", Path: "/empty", Type: "file"},
	}}
}

func rowPaths(rows []imageRow) (out []string) {
	for _, r := range rows {
		out = append(out, r.node.Path)
	}
	return out
}

func TestImageTreeOpensTwoLevelsAndFilters(t *testing.T) {
	root := imageTree()
	got := rowPaths(imageRows(root, false, map[string]bool{}))
	want := []string{"/bin", "/bin/busybox", "/bin/sh", "/usr", "/usr/lib", "/usr/lib/libc.so", "/empty"}
	if !slices.Equal(got, want) {
		t.Errorf("rows: %v, want %v", got, want)
	}
	got = rowPaths(imageRows(root, false, map[string]bool{"/usr/lib": false, "/bin": false}))
	if want := []string{"/bin", "/usr", "/usr/lib", "/empty"}; !slices.Equal(got, want) {
		t.Errorf("rows with folders closed: %v, want %v", got, want)
	}

	shown := imageFilter(root, "libc")
	if got := rowPaths(imageRows(shown, true, map[string]bool{})); !slices.Equal(got, []string{"/usr"}) {
		t.Errorf("a search starts with its folders closed: %v", got)
	}
	if got := rowPaths(imageRows(shown, true, map[string]bool{"/usr": true, "/usr/lib": true})); !slices.Equal(got, []string{"/usr", "/usr/lib", "/usr/lib/libc.so"}) {
		t.Errorf("opened search rows: %v", got)
	}
	if len(root.Children[1].Children[0].Children) != 1 || len(root.Children) != 3 {
		t.Error("filtering changed the tree")
	}
	if f := imageFilter(root, "bin"); f != root.Children[0] && (f == nil || len(f.Children) != 1 || f.Children[0] != root.Children[0]) {
		t.Errorf("a matching folder keeps all it holds: %+v", f)
	}
	if imageFilter(root, "zzz") != nil {
		t.Error("nothing matches zzz")
	}
	if imageFilter(nil, "x") != nil || imageRows(nil, false, nil) != nil {
		t.Error("no tree has no rows")
	}
}

func imagePod() map[string]any {
	pod := dockPod()
	spec := pod["spec"].(map[string]any)
	spec["containers"] = []any{map[string]any{"name": "app", "image": "registry.example.com/team/app:1.0"}}
	spec["imagePullSecrets"] = []any{map[string]any{"name": "regcred"}, "junk", map[string]any{"name": 3}}
	return pod
}

const imagePinned = "registry.example.com/team/app:1.0@sha256:feedface"

func imageFSHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.route("/api/images/metadata", map[string]any{
		"image": imagePinned, "digest": "sha256:feedface", "platform": "linux/amd64",
		"totalSize": 13107200, "layerCount": 3, "cached": false, "authMethod": "credentials",
	})
	return h
}

func TestImageFilesystemAsksBeforeDownloadingThenShowsTheTree(t *testing.T) {
	h := imageFSHarness(t)
	var inspected, downloaded []string
	h.route("/api/images/inspect", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		inspected = append(inspected, q.Get("image")+" "+q.Get("namespace")+" "+q.Get("pod")+" "+q.Get("pullSecrets"))
		_ = json.NewEncoder(w).Encode(imageFilesystem{Image: imagePinned, Digest: "sha256:0123456789abcdef0123456789", Platform: "linux/amd64",
			Root: imageTree(), TotalFiles: 1234, TotalSize: 3584, Layers: []imageLayer{{}, {}, {}}})
	})
	h.route("/api/images/file", func(w http.ResponseWriter, r *http.Request) {
		downloaded = append(downloaded, r.URL.Query().Get("image")+" "+r.URL.Query().Get("path"))
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte{0, 1, 2, 0xff})
	})
	var saved []string
	h.app.SaveText = func(name, text string) (string, error) {
		saved = append(saved, name+"="+text)
		return "/tmp/" + name, nil
	}
	h.app.openImageFS(imagePod(), "registry.example.com/team/app:1.0")
	h.settle()
	h.wantTexts("the question", "Image Filesystem", "registry.example.com/team/app:1.0", "Pulled digest:", "sha256:feedface",
		"Platform: linux/amd64", "Download Image Layers?", "Download Size:", "12.5 MB", "Layers:", "3", "Access:", "Authenticated",
		"Authentication Command", "docker login registry.example.com", "Cancel", "Download & View")
	if len(inspected) != 0 {
		t.Fatal("layers were downloaded before the user agreed")
	}
	if got := h.api.hits("/api/images/metadata"); got != 1 {
		t.Errorf("metadata read %d times", got)
	}

	h.click("Download & View")
	h.until("the tree", func() bool { return h.app.imageFS != nil && h.app.imageFS.fs != nil })
	h.tt.Frame()
	if want := []string{imagePinned + " default web-1 regcred"}; !slices.Equal(inspected, want) {
		t.Errorf("inspected %v, want %v", inspected, want)
	}
	h.wantTexts("the tree", "bin", "busybox", "1.5 KB", "-rwxr-xr-x", "-> /bin/busybox", "libc.so", "empty",
		"1,234 files", "3.5 KB", "3 layers", "Digest: sha256:0123456789abc...")
	h.wantNoTexts("no download question", "Download Image Layers?")
	h.wantNoTexts("a 0-byte file shows no size", "0 B")

	h.click("Download file")
	h.until("the download", func() bool { return len(saved) > 0 })
	if !slices.Equal(downloaded, []string{imagePinned + " /bin/busybox"}) || saved[0] != "busybox=\x00\x01\x02\xff" {
		t.Errorf("downloaded %v, saved %q", downloaded, saved)
	}

	h.app.imageFS.query = "libc"
	h.tt.Frame()
	h.wantTexts("the search", "usr")
	h.wantNoTexts("a search starts closed", "libc.so", "bin")
	h.click("usr")
	h.click("lib")
	h.wantTexts("opened", "libc.so")
	h.app.imageFS.query = "zzz"
	h.tt.Frame()
	h.wantTexts("nothing", "No files match your search")

	h.click("Close")
	if h.app.imageFS != nil {
		t.Error("the dialog stayed open")
	}
}

func TestImageFilesystemCachedOpensAtOnce(t *testing.T) {
	h := newHarness(t)
	h.route("/api/images/metadata", map[string]any{"image": "nginx:1.27", "cached": true, "authMethod": "anonymous",
		"filesystem": map[string]any{"image": "nginx:1.27", "root": imageTree(), "totalFiles": 4, "totalSize": 10}})
	h.app.openImageFS(imagePod(), "nginx:1.27")
	h.settle()
	h.wantTexts("the cached tree", "busybox", "4 files", "10 B")
	h.wantNoTexts("no question, no digest line", "Download Image Layers?", "Pulled digest:", "layers")
	if h.api.hits("/api/images/inspect") != 0 {
		t.Error("a cached image was inspected again")
	}
}

func TestImageFilesystemExplainsWhyItCannotOpen(t *testing.T) {
	fail := func(h *harness, status int, v map[string]any) {
		h.route("/api/images/metadata", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	for _, tc := range []struct {
		name   string
		status int
		body   map[string]any
		want   []string
	}{
		{"auth", 401, map[string]any{"error": "Authentication required for this image", "registryType": "aws"},
			[]string{"Authentication Required", "This image is hosted on a private registry that requires authentication.",
				"Registry: registry.example.com (AWS ECR)", "Run this command to authenticate", "Retry",
				"aws ecr get-login-password --region <region> | docker login --username AWS --password-stdin registry.example.com"}},
		{"secrets", 401, map[string]any{"error": "Authentication required for this image. Radar couldn't use the Pod's image pull Secrets", "reason": "radar_kind_not_collected"},
			[]string{"Secrets aren't collected on this cluster", "Authentication required for this image. Radar couldn't use the Pod's image pull Secrets"}},
		{"node only", 404, map[string]any{"error": "x", "reason": "node_only", "registry": "registry.example.com"},
			[]string{"This image was added to the node, not pulled", "To browse it here, push the image to a registry Radar can reach and run the Pod from there."}},
		{"unreachable", 502, map[string]any{"error": "x", "reason": "registry_unreachable", "registry": "registry.example.com"},
			[]string{"Radar can't reach this image's registry", "If registry.example.com should be reachable from where Radar runs, check the connection and retry.", "Retry"}},
		{"other", 500, map[string]any{"error": "manifest unknown"}, []string{"Failed to inspect image", "manifest unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			fail(h, tc.status, tc.body)
			h.app.openImageFS(imagePod(), "registry.example.com/team/app:1.0")
			h.settle()
			h.wantTexts(tc.name, tc.want...)
			if strings.Contains(h.allText(), "Download Image Layers?") {
				t.Error("a failure asked to download")
			}
			if tc.name == "unreachable" {
				before := h.api.hits("/api/images/metadata")
				h.click("Retry")
				if h.api.hits("/api/images/metadata") != before+1 {
					t.Error("Retry did not read the image again")
				}
			}
		})
	}
}

func TestPodConfigOpensTheImageFilesystem(t *testing.T) {
	h := imageFSHarness(t)
	pod := imagePod()
	h.route("/api/resources/pods/default/web-1", map[string]any{"resource": pod})
	h.app.openDetail(KindItem{Kind: "Pod", Resource: "pods"}, "default", "web-1")
	h.settle()
	h.page(tabConfig)
	h.click("Browse image filesystem from registry")
	if h.app.imageFS == nil || h.app.imageFS.image != "registry.example.com/team/app:1.0" || !slices.Equal(h.app.imageFS.secrets, []string{"regcred"}) {
		t.Fatalf("opened %+v", h.app.imageFS)
	}
	h.wantTexts("the dialog", "Download Image Layers?", "Browse live files from running pod →")
	h.route("/api/pods/default/web-1/files", map[string]any{"root": map[string]any{"path": "/", "type": "dir"}})
	h.click("Browse live files from running pod →")
	if h.app.imageFS != nil || h.app.files == nil || h.app.files.container != "app" {
		t.Errorf("switch to live files: image %v, files %+v", h.app.imageFS != nil, h.app.files)
	}
}

func TestPodFilesSwitchToTheImage(t *testing.T) {
	h := imageFSHarness(t)
	h.route("/api/pods/default/web-1/files", map[string]any{"root": map[string]any{"path": "/", "type": "dir"}})
	h.app.openFiles(imagePod())
	h.settle()
	h.click("Browse static image from registry →")
	if h.app.files != nil || h.app.imageFS == nil || h.app.imageFS.image != "registry.example.com/team/app:1.0" {
		t.Fatalf("files %v, image %+v", h.app.files != nil, h.app.imageFS)
	}
	h.wantTexts("the image", "Download Image Layers?")
}
