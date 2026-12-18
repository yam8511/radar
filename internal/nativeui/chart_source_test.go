package nativeui

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/skyhook-io/radar/internal/helm"
)

const webSource = "/api/helm/releases/default/web/source"

func openWebSource(t *testing.T) (*harness, *helmRelease) {
	t.Helper()
	h := openWebRelease(t)
	r := h.app.helm.open
	h.until("the release", func() bool { return r.loaded })
	h.app.openChartSource(r, "")
	h.until("the sources", func() bool { return r.source != nil && !r.source.loading })
	h.settle()
	return h, r
}

func (h *harness) answer(key string, fn func(body string) (int, any)) {
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	if h.api.answers == nil {
		h.api.answers = map[string]func(string) (int, any){}
	}
	h.api.answers[key] = fn
}

func TestSourceUpgradeSendsWhatWasReviewed(t *testing.T) {
	h, r := openWebSource(t)
	h.route(webSource+"/versions", []string{"1.4.0", "1.3.0"})
	h.answer("POST "+webSource+"/preview", func(string) (int, any) {
		return http.StatusOK, map[string]any{"manifestDiff": "@@ -1 +1 @@\n-a\n+b\n", "previewDigest": "sha-1", "baselineRevision": 3}
	})
	status := http.StatusConflict
	h.answer("POST "+webSource+"/upgrade-stream", func(string) (int, any) {
		if status != http.StatusOK {
			return http.StatusOK, sseEvents{`{"type":"error","message":"the release changed","errorCode":"chart_source_changed"}`}
		}
		return status, sseEvents{`{"type":"complete"}`}
	})

	h.click("Choose configured source: https://charts.example.com")
	h.settle()
	h.click("Select for upgrade")
	h.until("the versions", func() bool { return r.upgrade != nil && !r.upgrade.loading && r.upgrade.code != nil })
	u := r.upgrade
	if u.version != "1.4.0" || !u.editValues {
		t.Fatalf("version %q, editing %v", u.version, u.editValues)
	}
	u.code.Buffer.Set("replicaCount: 5\n")
	h.app.previewUpgrade(r)
	h.until("the preview", func() bool { return u.review != nil })
	h.settle()
	h.wantTexts("the review", "Selected source: https://charts.example.com. Baseline revision: 3, recorded source: not recorded.")
	h.app.applyReview(r, u.review)
	h.until("the refusal", func() bool { return r.source != nil })
	h.until("the sources", func() bool { return !r.source.loading })
	h.settle()
	h.wantTexts("the refusal", "The upgrade was not applied", "the release changed")

	status = http.StatusOK
	h.click("Choose configured source: https://charts.example.com")
	h.settle()
	h.click("Select for upgrade")
	h.until("the versions", func() bool { return r.upgrade != nil && !r.upgrade.loading && r.upgrade.code != nil })
	if got := r.upgrade.code.Buffer.String(); got != "replicaCount: 5\n" {
		t.Errorf("the edited values became %q", got)
	}
	h.app.previewUpgrade(r)
	h.until("the preview", func() bool { return r.upgrade.review != nil })
	h.app.applyReview(r, r.upgrade.review)
	h.until("the upgrade", func() bool { return len(h.postsOf(webSource+"/upgrade-stream")) == 2 })
	last := h.postsOf(webSource + "/upgrade-stream")[1]
	var body struct {
		Values        map[string]any              `json:"values"`
		SourceUpgrade helm.SourceUpgradeSelection `json:"sourceUpgrade"`
	}
	if err := json.Unmarshal([]byte(last.body), &body); err != nil {
		t.Fatal(err)
	}
	want := helm.SourceUpgradeSelection{Source: helm.ChartSourceCandidate{Type: "repository", Reference: "charts", URL: "https://charts.example.com"}, ExpectedRevision: 3, PreviewDigest: "sha-1"}
	if !reflect.DeepEqual(body.SourceUpgrade, want) || body.Values["replicaCount"] != 5.0 || last.query.Get("version") != "1.4.0" {
		t.Errorf("sent %+v %v %v", body.SourceUpgrade, body.Values, last.query)
	}
}

func TestChartSourceAddsAMissingRepository(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	h.until("the release", func() bool { return r.loaded })
	h.route(webSource, map[string]any{"revision": 3, "confirmed": true, "configured": false,
		"recorded": map[string]any{"type": "repository", "reference": "charts", "url": "https://other.example.com"}})
	h.answer("POST /api/helm/repositories", func(string) (int, any) { return http.StatusOK, map[string]any{"status": "success", "name": "charts-2"} })
	h.app.openChartSource(r, "")
	h.until("the sources", func() bool { return !r.source.loading })
	h.settle()
	h.wantTexts("the dialog", "Not configured here", "Current source")
	h.click("Choose configured source: https://other.example.com")
	h.settle()
	h.wantTexts("the name", "Saved in Helm as charts-2. The name charts is already taken or needs normalization.")
	h.click("Add repository and use it")
	h.until("the upgrade", func() bool { return r.source == nil && r.upgrade != nil })
	got := h.written("/api/helm/repositories")
	want := map[string]any{"name": "charts-2", "url": "https://other.example.com", "namespace": "default", "releaseName": "web"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sent %v", got)
	}
}

func TestChartSourceManualAndPublic(t *testing.T) {
	h, r := openWebSource(t)
	h.route("/api/helm/artifacthub/search", map[string]any{"charts": []any{
		map[string]any{"name": "web", "packageId": "1", "repository": map[string]any{"name": "pub", "url": "oci://ghcr.io/pub/web"}},
		map[string]any{"name": "web-extra", "packageId": "2", "repository": map[string]any{"name": "no", "url": "https://no.example.com"}}}})
	h.answer("POST /api/helm/oci-sources", func(string) (int, any) { return http.StatusOK, []string{"oci://ghcr.io/pub"} })

	h.click("Add manually")
	h.settle()
	h.wantTexts("the form", "Add chart source", "Repository name", "Repository address")
	h.click("OCI registry")
	h.settle()
	h.wantTexts("the OCI form", "Registered OCI prefixes", "oci://registry.example.com/charts")
	h.click("Back to sources")
	h.settle()
	h.click("ArtifactHub")
	h.settle()
	if h.api.hits("/api/helm/artifacthub/search") != 0 {
		t.Error("ArtifactHub was asked before the user said so")
	}
	h.click("Search ArtifactHub")
	h.until("the results", func() bool { return r.source.foundOK })
	h.settle()
	h.wantTexts("the results", "pub", "oci://ghcr.io/pub/web", "Search page 1")
	h.wantNoTexts("the results", "https://no.example.com")
	h.click("Choose source: oci://ghcr.io/pub/web")
	h.settle()
	h.click("Register OCI source")
	h.until("the sources again", func() bool { return r.source.view == sourcesAdded && !r.source.loading })
	if got := h.written("/api/helm/oci-sources"); got["source"] != "oci://ghcr.io/pub" {
		t.Errorf("registered %v", got)
	}
}

func TestFreeRepositoryName(t *testing.T) {
	repos := []helm.HelmRepository{{Name: "charts"}, {Name: "charts-2"}, {Name: strings.Repeat("a", 40)}}
	for in, want := range map[string]string{"charts": "charts-3", "My Charts!": "my-charts", "new": "new", "": "", "///": "", strings.Repeat("a", 60): strings.Repeat("a", 38) + "-2"} {
		if got := freeRepositoryName(in, repos); got != want {
			t.Errorf("freeRepositoryName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPublicListings(t *testing.T) {
	ch := func(name, id, address string, verified bool) helm.ArtifactHubChart {
		return helm.ArtifactHubChart{Name: name, PackageID: id, Repository: helm.ArtifactHubRepository{URL: address, VerifiedPublisher: verified}}
	}
	got := publicListings([]helm.ArtifactHubChart{
		ch("web", "a", "https://X.example.com/", false), ch("web", "b", "https://x.example.com", true),
		ch("web", "c", "https://user:pass@x.example.com", true), ch("web", "d", "oci://r.example.com/other", true),
		ch("web", "e", "oci://r.example.com/web", false), ch("webs", "f", "https://y.example.com", true)}, "web")
	if len(got) != 2 || got[0].chart.PackageID != "b" || got[0].address != "https://x.example.com" || got[1].prefix != "oci://r.example.com" {
		t.Errorf("listings = %+v", got)
	}
}

func TestHelmHooksReadmeAndDependencies(t *testing.T) {
	h := newHarness(t)
	h.route("/api/helm/releases/default/web", map[string]any{"name": "web", "namespace": "default", "chart": "web", "chartVersion": "1.2.0", "status": "failed", "revision": 3,
		"readme": "# Web\n\nServes pages.", "dependencies": []any{map[string]any{"name": "redis", "version": "20.0.0", "condition": "redis.enabled", "enabled": false}},
		"hooks": []any{map[string]any{"name": "web-migrate", "namespace": "default", "kind": "Job", "weight": 5, "events": []string{"pre-upgrade"}, "status": "Failed", "deletePolicies": []string{"hook-succeeded"}}},
		"hookDiagnostics": []any{map[string]any{"name": "web-migrate", "namespace": "default", "kind": "Job", "phase": "Failed", "message": "job failed",
			"evidence": map[string]any{"logs": []any{map[string]any{"pod": "web-migrate-x", "container": "migrate", "lines": []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}}}}}}})
	h.app.setKind(pageHelm)
	h.settle()
	for _, r := range h.app.helm.rows {
		if r.Name == "web" {
			h.app.openHelmRelease(r)
		}
	}
	r := h.app.helm.open
	h.until("the release", func() bool { return r.loaded })
	h.settle()
	h.wantTexts("the overview", "Chart Dependencies", "redis.enabled", "disabled", "Chart README", "Hooks (1)")
	r.tab = helmTabHooks
	h.settle()
	h.wantTexts("the hooks", "web-migrate", "Namespace: default   Weight: 5", "pre-upgrade", "Delete policies: hook-succeeded", "Diagnostic evidence", "job failed", "+1 more lines")
}
