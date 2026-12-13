package nativeui

import (
	"strings"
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
	w, ok := h.api.lastWrite("/api/helm/releases/default/web/rollback")
	if !ok || w.query.Get("revision") != "2" {
		t.Fatalf("rollback sent %+v", w)
	}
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

func TestAuditPageGroupsFindingsByCheck(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageAudit)
	h.settle()
	checks := h.app.audit.checks
	if len(checks) != 2 || checks[0].ID != "privileged" {
		t.Fatalf("checks %+v", checks)
	}
	if err := h.tt.Click("Privileged containers"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("Remove securityContext.privileged.") {
		t.Fatalf("expanded check lacks its fix; texts %q", h.tt.Texts())
	}
	if err := h.tt.Click("Deployment default/web"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.item.Kind != "Deployment" {
		t.Fatalf("finding did not open its object: %+v", h.app.detail)
	}
	h.app.audit.category = 2
	if got := h.app.audit.shown(); len(got) != 1 || got[0].ID != "probes" {
		t.Errorf("Reliability shows %+v", got)
	}
}

func TestUpgradePageShowsBlockersAndChangesTarget(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageUpgrade)
	h.settle()
	if !h.tt.HasText("Something blocks this upgrade") || !h.tt.HasText("flowcontrol v1beta3 is removed") {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	if h.app.upgrade.expanded["path"] {
		t.Error("a passing check opened expanded")
	}
	if err := h.tt.Click("1.33"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.api.mu.Lock()
	targets := strings.Join(h.api.upgradeTargets, ",")
	h.api.mu.Unlock()
	if targets != "1.32,1.33" {
		t.Fatalf("targets read: %s", targets)
	}
	if !h.tt.HasText("Radar's rules cover changes up to Kubernetes 1.32: what changes after that is not checked.") {
		t.Errorf("a target past the reviewed rules is not flagged; texts %q", h.tt.Texts())
	}
}

func TestUpgradeTargets(t *testing.T) {
	if got := strings.Join(upgradeTargets("1.37", 3), ","); got != "1.38,1.39,1.40" {
		t.Errorf("got %s", got)
	}
	if upgradeTargets("v1", 3) != nil {
		t.Error("an unreadable version gives targets")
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
