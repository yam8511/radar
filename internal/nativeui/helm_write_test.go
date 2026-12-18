package nativeui

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/skyhook-io/radar/internal/helm"
)

func openWebRelease(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.app.setKind(pageHelm)
	h.settle()
	for _, r := range h.app.helm.rows {
		if r.Name == "web" {
			h.app.openHelmRelease(r)
		}
	}
	h.settle()
	h.until("the release", func() bool { return h.app.helm.open != nil && h.app.helm.open.loaded })
	h.settle()
	return h
}

func writtenValues(t *testing.T, body string) map[string]any {
	t.Helper()
	var b struct {
		Values map[string]any `json:"values"`
	}
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return b.Values
}

func TestHelmValuesEditIsReviewedThenApplied(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	r.tab = helmTabValues
	h.settle()
	if err := h.tt.Click("Edit values"); err != nil {
		t.Fatal(err)
	}
	h.until("the editor", func() bool { return r.edit != nil && r.edit.code != nil })
	h.settle()
	r.edit.code.Buffer.Set("replicaCount: 3\n")
	if err := h.tt.Click("Review changes"); err != nil {
		t.Fatal(err)
	}
	h.until("the review", func() bool { return r.edit != nil && r.edit.review != nil })
	h.settle()
	h.wantTexts("the review", "Review the new values")
	if _, ok := h.api.lastWrite("/api/helm/releases/default/web/values"); ok {
		t.Fatal("values were applied before the review was confirmed")
	}
	if err := h.tt.Click("Apply values"); err != nil {
		t.Fatal(err)
	}
	h.until("the apply", func() bool { return r.edit == nil })
	w, ok := h.api.lastWrite("/api/helm/releases/default/web/values")
	if !ok || w.method != http.MethodPut {
		t.Fatalf("apply sent %+v", w)
	}
	if got := writtenValues(t, w.body); got["replicaCount"] != float64(3) {
		t.Errorf("applied %v, want the reviewed values", got)
	}
}

func TestHelmValuesEditRefusesInvalidYAML(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	h.app.startValuesEdit(r)
	h.until("the editor", func() bool { return r.edit.code != nil })
	r.edit.code.Buffer.Set("a: [unclosed\n")
	h.app.previewValuesEdit(r)
	if r.edit.err == nil || r.edit.busy {
		t.Fatal("invalid YAML was sent for a preview")
	}
}

func TestHelmUpgradePreviewsTheChosenVersionAndAppliesWhatWasPreviewed(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	if err := h.tt.Click("Upgrade"); err != nil {
		t.Fatal(err)
	}
	h.until("the versions", func() bool { return r.upgrade != nil && !r.upgrade.loading })
	h.settle()
	if r.upgrade.version != "1.3.0" {
		t.Errorf("version %q, want the latest", r.upgrade.version)
	}
	h.wantTexts("the dialog", "Upgrade web", "The values the release has now are kept.")
	if err := h.tt.Click("Review changes"); err != nil {
		t.Fatal(err)
	}
	h.until("the review", func() bool { return r.upgrade != nil && r.upgrade.review != nil })
	h.settle()
	pw, _ := h.api.lastWrite("/api/helm/releases/default/web/values/preview")
	var preview struct {
		Values     map[string]any `json:"values"`
		Version    string         `json:"version"`
		Repository string         `json:"repository"`
	}
	if err := json.Unmarshal([]byte(pw.body), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Version != "1.3.0" || preview.Repository != "charts" || preview.Values["replicaCount"] != float64(2) {
		t.Errorf("preview sent %+v", preview)
	}
	if err := h.tt.Click("Upgrade to 1.3.0"); err != nil {
		t.Fatal(err)
	}
	h.until("the upgrade", func() bool { return r.upgrade == nil })
	w, ok := h.api.lastWrite("/api/helm/releases/default/web/upgrade-stream")
	if !ok || w.query.Get("version") != "1.3.0" || w.query.Get("repository") != "charts" {
		t.Fatalf("upgrade sent %+v", w)
	}
	if got := writtenValues(t, w.body); got["replicaCount"] != float64(2) {
		t.Errorf("upgrade applied %v, want the previewed values", got)
	}
}

func TestHelmUpgradeWithAnUnknownSourceIsNotOffered(t *testing.T) {
	u := &helmUpgrade{info: HelmUpgradeInfo{SourceIssue: "untracked"}}
	if got := u.blocked(); got != "Radar cannot tell where this chart was installed from." {
		t.Errorf("blocked %q", got)
	}
	if !downgrade([]string{"1.3.0", "1.2.0", "1.1.0"}, "1.2.0", "1.1.0") || downgrade([]string{"1.3.0", "1.2.0"}, "1.2.0", "1.3.0") {
		t.Error("downgrade misjudged")
	}
}

func TestHelmUninstallNeedsTheNameTyped(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	if err := h.tt.Click("Uninstall"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.app.runUninstall(r)
	if r.uninstall.busy {
		t.Fatal("uninstall ran without the name typed")
	}
	r.uninstall.typed = "web"
	h.settle()
	h.app.runUninstall(r)
	h.until("the uninstall", func() bool { return h.app.helm.open == nil })
	if w, ok := h.api.lastWrite("/api/helm/releases/default/web"); !ok || w.method != http.MethodDelete {
		t.Fatalf("uninstall sent %+v", w)
	}
}

func TestHelmCompareShowsTheRevisionsDiff(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	r.tab = helmTabHistory
	h.settle()
	if err := h.tt.Click("Compare revisions"); err != nil {
		t.Fatal(err)
	}
	h.until("the diffs", func() bool {
		cs := r.compare
		return cs != nil && !cs.manifest.loading && !cs.effective.loading && !cs.overrides.loading && !cs.notes.loading && !cs.hooksLoading && !cs.resLoading
	})
	h.settle()
	if r.compare.from != 2 || r.compare.to != 3 {
		t.Errorf("compared %d → %d, want the previous revision with the current one", r.compare.from, r.compare.to)
	}
	if got := string(r.compare.manifest.view.kinds); got != "@-+" {
		t.Errorf("line kinds %q", got)
	}
	h.wantTexts("the compare page", "Back to release", "Revision 2 -> 3", "EVIDENCE",
		"Manifest", "1 add / 1 remove", "Resources", "2 changed", "Hooks", "1 changed", "Notes", "same",
		"RELEASE METADATA", "Rev 2", "Rev 3",
		"Rendered manifest diff", "1 hunks", "+1", "-1",
		"Rendered resources", "1 modified", "1 added", "0 removed", "Modified in place",
		"spec / template / spec / containers / image", "web:1.1", "web:1.2", "web-extra",
		"No effective value changes found.", "No user override changes found.",
		"Hooks diff", "Modified hooks", "web-migrate", "pre-upgrade", "weight 5", "manifest changed",
		"No release notes changes found.")
	if err := h.tt.Click("Back to release"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if r.compare != nil {
		t.Error("Back to release left the comparison open")
	}
}

func TestHelmWritesAreNotOfferedForAControllersRelease(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHelm)
	h.settle()
	for _, r := range h.app.helm.rows {
		if r.Name == "traefik" {
			h.app.openHelmRelease(r)
		}
	}
	r := h.app.helm.open
	r.loaded = true
	r.tab = helmTabValues
	h.settle()
	for _, s := range []string{"Upgrade", "Uninstall", "Edit values"} {
		if slices.Contains(h.tt.Texts(), s) {
			t.Errorf("%q is offered for a release its controller would reinstall", s)
		}
	}
}

func TestHelmUpgradeRecordsAConfiguredSourceFirst(t *testing.T) {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.helmUntracked = true
	h.api.mu.Unlock()
	h.app.setKind(pageHelm)
	h.settle()
	for _, r := range h.app.helm.rows {
		if r.Name == "web" {
			h.app.openHelmRelease(r)
		}
	}
	r := h.app.helm.open
	h.until("the release", func() bool { return r.loaded })
	h.app.openUpgrade(r)
	h.until("the source", func() bool { return r.upgrade != nil && !r.upgrade.loading })
	h.settle()
	h.wantTexts("the blocked dialog", "Radar cannot tell where this chart was installed from.", "Choose chart source")
	h.click("Choose chart source")
	h.until("the sources", func() bool { return r.source != nil && !r.source.loading })
	h.settle()
	h.wantTexts("the source dialog", "Not recorded", "Configured repository", "https://charts.example.com")
	h.click("Choose configured source: https://charts.example.com")
	h.settle()
	h.click("Check and record source")
	h.until("the versions", func() bool { return r.upgrade != nil && !r.upgrade.loading && len(r.upgrade.versions) > 0 })
	w, ok := h.api.lastWrite("/api/helm/releases/default/web/source")
	if !ok || w.method != http.MethodPut || w.body == "" {
		t.Fatalf("record sent %+v", w)
	}
	var src helm.ChartSourceCandidate
	if err := json.Unmarshal([]byte(w.body), &src); err != nil || src.Reference != "charts" || src.URL != "https://charts.example.com" {
		t.Errorf("recorded %+v (%v)", src, err)
	}
	if r.upgrade.blocked() != "" {
		t.Errorf("still blocked after recording: %q", r.upgrade.blocked())
	}
}
