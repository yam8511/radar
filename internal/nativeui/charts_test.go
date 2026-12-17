package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/helm"
)

const installPath = "/api/helm/releases/install-stream"

func openCatalog(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.app.setKind(pageHelm)
	h.settle()
	h.click("Catalog")
	h.until("the charts", func() bool { return h.app.helm.catalog.loaded })
	h.settle()
	return h
}

func (h *harness) installStream(events ...string) {
	h.api.mu.Lock()
	h.api.installEvents = events
	h.api.mu.Unlock()
}

func (h *harness) openWebChart() *installWizard {
	h.t.Helper()
	h.click("Install web 1.3.0")
	h.until("the chart", func() bool { return h.app.install != nil && !h.app.install.loading })
	h.settle()
	return h.app.install
}

func TestHelmListMarksNewerCharts(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHelm)
	h.until("the check", func() bool { return len(h.app.helm.upgrades) > 0 })
	for _, r := range h.app.helm.rows {
		want := map[string]string{"web": "1.3.0"}[r.Name]
		if got := h.app.helm.newerChart(r); got != want {
			t.Errorf("newer chart of %s = %q, want %q", r.Name, got, want)
		}
	}
}

func TestChartCatalog(t *testing.T) {
	h := openCatalog(t)
	h.wantTexts("the catalog", "charts", "(2)", "extra", "(1)", "web", "1.3.0  |  App: 2.1", "A web server", "deprecated", "cache")

	h.app.helm.catalog.repo = "extra"
	h.settle()
	h.wantTexts("one repository", "cache")
	h.wantNoTexts("one repository", "A web server")

	h.click("Update all repositories")
	h.until("the updates", func() bool { return !h.app.helm.catalog.updatingAll })
	for _, name := range []string{"charts", "extra"} {
		if len(h.postsOf("/api/helm/repositories/"+name+"/update")) != 1 {
			t.Errorf("%s was not updated once", name)
		}
	}
	h.settle()
	h.wantTexts("the notice", "Updated 2 repositories")
}

func TestChartCatalogReportsAFailedSearch(t *testing.T) {
	h := newHarness(t)
	h.route("/api/helm/charts", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":"no index"}`)
	})
	h.app.setKind(pageHelm)
	h.settle()
	h.click("Catalog")
	h.until("the answer", func() bool { return h.app.helm.catalog.loaded })
	h.settle()
	h.wantTexts("the failure", "Could not read the charts")
	h.wantNoTexts("the failure", "No charts found")
}

func TestInstallSendsOnlyChangedValues(t *testing.T) {
	for name, tc := range map[string]struct {
		edit string
		want map[string]any
	}{
		"defaults": {},
		"edited":   {edit: "image:\n  tag: \"2.1\"\nreplicaCount: 3\n", want: map[string]any{"image": map[string]any{"tag": "2.1"}, "replicaCount": 3.0}},
	} {
		t.Run(name, func(t *testing.T) {
			old := installShownFor
			installShownFor = time.Millisecond
			t.Cleanup(func() { installShownFor = old })
			h := openCatalog(t)
			h.installStream(`{"type":"progress","phase":"downloading","message":"Fetching web"}`, `{"type":"complete","release":{"name":"web"}}`)
			h.app.OpenURL = func(string) error { return nil }
			w := h.openWebChart()
			h.wantTexts("the details", "Install web", "charts / 1.3.0", "A web server", "Homepage", "Sam", "Show Chart README")
			w.release, w.namespace = "web", "default"
			h.settle()
			h.click("Next")
			h.settle()
			h.wantTexts("the values", "Ready to install with defaults", "Default values loaded")
			if tc.edit != "" {
				w.setValues(tc.edit)
			}
			h.click("Next")
			h.settle()
			h.wantTexts("the review", "Installation Summary", cond(tc.edit == "", "Using defaults", "Modified"))
			h.click("Install")
			h.until("the release", func() bool { return h.app.install == nil && h.app.helm.open != nil })
			if got := h.app.helm.open.row.Name; got != "web" || h.app.helm.charts {
				t.Errorf("opened %q, catalog still shown: %v", got, h.app.helm.charts)
			}
			posts := h.postsOf(installPath)
			if len(posts) != 1 {
				t.Fatalf("%d installs", len(posts))
			}
			var req helm.InstallRequest
			if err := json.Unmarshal([]byte(posts[0].body), &req); err != nil {
				t.Fatal(err)
			}
			want := helm.InstallRequest{ReleaseName: "web", Namespace: "default", ChartName: "web", Version: "1.3.0", Repository: "charts", CreateNamespace: true, Values: tc.want}
			if !reflect.DeepEqual(req, want) {
				t.Errorf("sent %+v\nwant %+v", req, want)
			}
		})
	}
}

func TestInstallFailureKeepsTheWizard(t *testing.T) {
	for name, tc := range map[string]struct {
		events []string
		want   string
	}{
		"refused": {[]string{`{"type":"error","message":"name already in use"}`}, "name already in use"},
		"cut off": {[]string{`{"type":"progress","phase":"installing","message":"Creating"}`}, "before the install finished"},
	} {
		t.Run(name, func(t *testing.T) {
			h := openCatalog(t)
			h.installStream(tc.events...)
			w := h.openWebChart()
			w.goTo(installReview)
			h.settle()
			h.click("Install")
			h.until("the failure", func() bool { return w.installErr != nil })
			h.settle()
			h.wantTexts("the failure", "Installation Failed", "Error Details")
			if !strings.Contains(w.installErr.Error(), tc.want) {
				t.Errorf("error = %v", w.installErr)
			}
			h.click("Back to Review")
			h.settle()
			if h.app.install != w || w.step != installReview {
				t.Error("the wizard did not go back to the review")
			}
		})
	}
}

func TestInstallIsRefusedWithoutAccess(t *testing.T) {
	h := openCatalog(t)
	h.api.mu.Lock()
	h.api.denied = map[string]bool{"helmWrite/web": true}
	h.api.mu.Unlock()
	w := h.openWebChart()
	h.until("the check", func() bool { return h.app.installRefused() != "" })
	w.goTo(installReview)
	h.settle()
	h.wantTexts("the review", helmWriteRefused("web"))
	h.app.runInstall()
	if w.installing || len(h.postsOf(installPath)) != 0 {
		t.Error("installed without access")
	}
}

func TestInstallFromArtifactHub(t *testing.T) {
	h := openCatalog(t)
	h.route("/api/helm/artifacthub/search", map[string]any{"total": 1, "charts": []any{map[string]any{"name": "redis", "version": "20.0.0", "stars": 12, "signed": true, "description": "A cache",
		"repository": map[string]any{"name": "bitnami", "url": "https://charts.bitnami.com/bitnami", "organizationDisplayName": "Bitnami", "verifiedPublisher": true}}}})
	h.route("/api/helm/artifacthub/charts/bitnami/redis/20.0.0", map[string]any{"name": "redis", "version": "20.0.0", "license": "Apache-2.0", "stars": 1200,
		"repository": map[string]any{"name": "bitnami", "url": "https://charts.bitnami.com/bitnami"}, "values": "# How many\nreplicas: 1\n"})
	h.click("ArtifactHub")
	h.settle()
	h.wantTexts("no search yet", "Search ArtifactHub", "Enter a search term to find charts from the community")
	h.app.helm.catalog.query = "redis"
	h.app.searchCharts(0)
	h.until("the charts", func() bool { return len(h.app.helm.catalog.found) == 1 })
	h.settle()
	h.wantTexts("the charts", "redis", "Bitnami", "bitnami", "Version 20.0.0", "A cache")
	h.click("Install redis from bitnami")
	h.until("the chart", func() bool { return h.app.install != nil && !h.app.install.loading })
	w := h.app.install
	h.settle()
	h.wantTexts("the details", "1.2k", "Apache-2.0")
	if !strings.Contains(w.values(), "# How many") {
		t.Errorf("the values lost their comments: %q", w.values())
	}
	w.goTo(installReview)
	h.settle()
	h.wantTexts("the review", "This chart will be installed from: https://charts.bitnami.com/bitnami")
}

func TestInstallNames(t *testing.T) {
	for in, want := range map[string]string{"web-1": "", "": "empty", "Web": "lowercase", "-web": "start/end", "a_b": "only lowercase", strings.Repeat("a", 54): "at most 53"} {
		got := releaseNameError(in)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("releaseNameError(%q) = %q, want %q", in, got, want)
		}
	}
	if labelError(strings.Repeat("a", 63)) != "" || labelError(strings.Repeat("a", 64)) == "" {
		t.Error("a namespace may have 63 characters")
	}
}

func TestPresetsAreSetOverTheChartsValues(t *testing.T) {
	text, base := withPresets("# note\na: 1\nb:\n  c: 2\n  d: 3\n", map[string]any{"b": map[string]any{"c": 9}})
	if text != "a: 1\nb:\n  c: 9\n  d: 3\n" || base != "a: 1\nb:\n  c: 2\n  d: 3\n" {
		t.Errorf("text %q base %q", text, base)
	}
}

func TestCatalogRows(t *testing.T) {
	charts := []helm.ChartInfo{{Name: "a", Repository: "x"}, {Name: "b", Repository: "y"}, {Name: "c", Repository: "x"}, {Name: "d", Repository: "x"}}
	rows, sorted := catalogRows(charts, 2, true)
	want := []catalogRow{{title: "x", count: 3}, {from: 0, to: 2}, {from: 2, to: 3}, {title: "y", count: 1}, {from: 3, to: 4}}
	if !reflect.DeepEqual(rows, want) || sorted[1].Name != "c" || sorted[3].Name != "b" {
		t.Errorf("rows %+v of %+v", rows, sorted)
	}
}

func TestRemoteImagesAreOnlyReadFromTheWeb(t *testing.T) {
	for in, want := range map[string]bool{"https://a.example/x.png": true, "http://a.example/x.png": true, "file:///etc/passwd": false, "data:image/png;base64,AA": false, "/x.png": false, "": false} {
		if webAddress(in) != want {
			t.Errorf("webAddress(%q) = %v", in, !want)
		}
	}
}

func TestTrafficSourceInstallsWithHelm(t *testing.T) {
	old := installShownFor
	installShownFor = time.Millisecond
	t.Cleanup(func() { installShownFor = old })
	h := newHarness(t)
	h.route("/api/traffic/sources", map[string]any{"cluster": map[string]any{"platform": "gke"}, "detected": []any{},
		"recommended": map[string]any{"name": "caretta", "reason": "Light", "alternativeName": "hubble", "alternativeReason": "If you run Cilium",
			"helmChart": map[string]any{"repo": "groundcover", "repoUrl": "https://helm.groundcover.com", "chartName": "caretta", "defaultValues": map[string]any{"grafana": map[string]any{"enabled": false}}}}})
	h.route("/api/helm/artifacthub/charts/groundcover/caretta", map[string]any{"name": "caretta", "version": "1.0.0", "values": "grafana:\n  enabled: true\n"})
	h.installStream(`{"type":"complete"}`)
	h.app.setKind(pageTraffic)
	h.settle()
	h.wantTexts("the wizard", "Alternative", "If you run Cilium")
	h.click("Install Caretta with Helm")
	h.until("the chart", func() bool { return h.app.install != nil && !h.app.install.loading })
	w := h.app.install
	w.goTo(installReview)
	h.settle()
	h.wantTexts("the review", "Modified", "Values Changes")
	h.click("Install")
	h.until("the wait", func() bool { return h.app.install == nil && h.app.traffic.awaiting })
	h.settle()
	h.wantTexts("the wait", "Waiting for traffic source…", "Polls every 30 seconds automatically")
	var req helm.InstallRequest
	if err := json.Unmarshal([]byte(h.postsOf(installPath)[0].body), &req); err != nil {
		t.Fatal(err)
	}
	if req.Repository != "https://helm.groundcover.com" || req.Version != "latest" || !reflect.DeepEqual(req.Values, map[string]any{"grafana": map[string]any{"enabled": false}}) {
		t.Errorf("sent %+v", req)
	}
}

func TestReadmeComments(t *testing.T) {
	in := "<!--- app -->\n# Web\n<!-- a\nb -->after\n```\n<!-- kept -->\n```\n"
	if got, want := withoutComments(in), "\n# Web\nafter\n```\n<!-- kept -->\n```\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
