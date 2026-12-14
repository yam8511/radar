package nativeui

import (
	"slices"
	"testing"
)

// --disable-exec, or RBAC in the pod's namespace, takes the Terminal tab away.
func TestTerminalFollowsExecInThePodsNamespace(t *testing.T) {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.denied = map[string]bool{"exec/default": true}
	h.api.mu.Unlock()
	openWeb1(t, h)
	h.settle()
	if slices.Contains(h.tt.Texts(), "Terminal") {
		t.Errorf("Terminal offered where exec is not allowed; texts %q", h.tt.Texts())
	}
	h.api.mu.Lock()
	asked := slices.Clone(h.api.capsAsked)
	h.api.mu.Unlock()
	if !slices.Contains(asked, "default") {
		t.Errorf("capabilities asked for %q, want the pod's namespace", asked)
	}
	if h.app.setTab(tabTerminal); h.app.detail.tab == tabTerminal {
		t.Error("the Terminal tab could still be chosen")
	}
}

func TestTerminalIsOfferedWhereExecIsAllowed(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.settle()
	if !slices.Contains(h.tt.Texts(), "Terminal") {
		t.Errorf("Terminal missing; texts %q", h.tt.Texts())
	}
}

// --disable-helm-write, or RBAC in the release's namespace, takes the writes
// away; the release itself still reads.
func TestHelmWritesFollowTheReleasesNamespace(t *testing.T) {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.denied = map[string]bool{"helmWrite/default": true}
	h.api.mu.Unlock()
	h.app.setKind(pageHelm)
	h.settle()
	for _, r := range h.app.helm.rows {
		if r.Name == "web" {
			h.app.openHelmRelease(r)
		}
	}
	h.until("the release", func() bool { return h.app.helm.open != nil && h.app.helm.open.loaded })
	h.settle()
	if ns := h.app.helm.open.row.Namespace; ns != "default" {
		t.Fatalf("fixture release is in %q; the test denies default", ns)
	}
	for _, s := range []string{"Upgrade", "Uninstall"} {
		if slices.Contains(h.tt.Texts(), s) {
			t.Errorf("%q offered where Helm writes are not allowed", s)
		}
	}
}

// A new connection or context asks again: access differs per cluster.
func TestCapabilitiesAreForgottenWithTheCluster(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.settle()
	if h.app.caps["default"] == nil {
		t.Fatal("capabilities not read")
	}
	h.app.refreshCluster()
	h.settle()
	h.api.mu.Lock()
	n := len(h.api.capsAsked)
	h.api.mu.Unlock()
	if n < 2 {
		t.Errorf("capabilities read %d time(s), want again after the cluster refresh", n)
	}
}
