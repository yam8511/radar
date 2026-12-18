package nativeui

import (
	"testing"
)

func TestHelmPageListsReleasesAndRollsOneBack(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHelm)
	h.settle()
	if len(h.app.helm.rows) != 3 {
		t.Fatalf("rows %+v", h.app.helm.rows)
	}
	if !h.tt.HasText("You cannot read Helm's records in team-b. Releases there are shown from the objects they deployed: status, revision and history are unknown.") {
		t.Errorf("unread storage is not said; texts %q", h.tt.Texts())
	}
	var web helmRow
	for _, r := range h.app.helm.rows {
		if r.Name == "web" {
			web = r
		}
	}
	h.app.openHelmRelease(web)
	h.settle()
	if !h.tt.HasText("Upgrade complete") {
		t.Fatalf("release detail not shown; texts %q", h.tt.Texts())
	}

	h.app.helm.open.tab = helmTabValues
	h.settle()
	h.until("the values", func() bool { return h.app.helm.open.values != nil && h.app.helm.open.values.Buffer.Len() > 0 })
	if got := h.app.helm.open.values.Buffer.String(); got != "replicaCount: 2\n" {
		t.Errorf("values %q", got)
	}

	h.app.helm.open.tab = helmTabHistory
	h.settle()
	if err := h.tt.Click("Roll back to this"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if err := h.tt.Click("Roll back to 2"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	w, ok := h.api.lastWrite("/api/helm/releases/default/web/rollback-stream")
	if !ok || w.query.Get("revision") != "2" {
		t.Fatalf("rollback sent %+v", w)
	}
	h.until("the rollback closing", func() bool { return h.app.helm.open.rollback == nil })
	if h.app.helm.open.rollback != nil || h.api.hits("/api/helm/releases/default/web") < 2 {
		t.Error("the release was not reread after the rollback")
	}
}

func TestHelmReleaseManagedByAControllerCannotBeRolledBack(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHelm)
	h.settle()
	for _, r := range h.app.helm.rows {
		if r.Name == "traefik" {
			h.app.openHelmRelease(r)
		}
	}
	h.app.helm.open.loaded = true
	h.app.helm.open.data = HelmReleaseDetail{History: []HelmRevision{{Revision: 1}, {Revision: 2}}}
	h.app.helm.open.data.Revision = 2
	h.app.helm.open.tab = helmTabHistory
	h.settle()
	if !h.tt.HasText("Managed by HelmChart kube-system/traefik") {
		t.Errorf("the controller is not named; texts %q", h.tt.Texts())
	}
	if h.tt.HasText("Roll back to this") {
		t.Error("a release a controller installs offers a rollback it would undo")
	}
}

func TestValuesYAML(t *testing.T) {
	got, err := valuesYAML(map[string]any{"userSupplied": map[string]any{"a": map[string]any{"b": 1}}})
	if err != nil || got != "a:\n  b: 1\n" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, _ := valuesYAML(map[string]any{"userSupplied": map[string]any{}}); got != "" {
		t.Errorf("empty values give %q", got)
	}
}

func TestShownFindings(t *testing.T) {
	if shownFindings(42, false) != findingsShown || shownFindings(42, true) != 42 || shownFindings(3, false) != 3 {
		t.Error("findings are not capped until asked for")
	}
}
