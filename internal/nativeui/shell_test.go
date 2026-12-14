package nativeui

import (
	"slices"
	"testing"
)

func TestSavedThemeIsUsedAndTheToggleSavesIt(t *testing.T) {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.theme = "light"
	h.api.mu.Unlock()
	h.app.loadSettings()
	h.until("the saved theme", func() bool { return h.app.shell.themePref == "light" })
	h.tt.Frame()
	if h.app.shell.dark {
		t.Fatal("the saved light theme was not applied")
	}
	if err := h.tt.Click("Switch to dark theme"); err != nil {
		t.Fatal(err)
	}
	h.until("the theme to be saved", func() bool {
		h.api.mu.Lock()
		defer h.api.mu.Unlock()
		return slices.Equal(h.api.themePuts, []string{"dark"})
	})
	if !h.app.shell.dark || !h.tt.HasText("Switch to light theme") {
		t.Fatalf("toggle did not switch; texts %q", h.tt.Texts())
	}
}

func TestSidebarCountsHideEmptyKindsAndMarkUnknownOnes(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1280, 2400)
	h.until("the counts", func() bool { return h.app.shell.counts != nil })
	h.tt.Frame()
	texts := h.tt.Texts()
	if slices.Contains(texts, "Service") {
		t.Errorf("an empty kind is listed; texts %q", texts)
	}
	if !slices.Contains(texts, "Lease") {
		t.Errorf("a kind with an unknown count is hidden; texts %q", texts)
	}
	if err := h.tt.Click("Show empty kinds"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.tt.Texts(), "Service") {
		t.Errorf("Show empty kinds did not list Service; texts %q", h.tt.Texts())
	}
}

func TestFavoritesListThePinnedKinds(t *testing.T) {
	h := newHarness(t)
	h.app.loadSettings()
	h.until("the pinned kinds", func() bool { return len(h.app.shell.pinned) == 1 })
	if err := h.tt.Click("Favorites"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.Click("Deployment"); err != nil {
		t.Fatal(err)
	}
	if h.app.item.ID() != "deployments.apps" {
		t.Fatalf("opened %q", h.app.item.ID())
	}
}

func TestChecksHoldBestPracticesAndUpgradeImpactInTabs(t *testing.T) {
	h := newHarness(t)
	if err := h.tt.Click("Checks"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.page != pageAudit || !slices.Contains(h.tt.Texts(), "Upgrade impact") {
		t.Fatalf("Checks did not open on Best practices; page %q texts %q", h.app.page, h.tt.Texts())
	}
	if err := h.tt.Click("Upgrade impact"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.page != pageUpgrade || h.app.railView() != viewChecks {
		t.Fatalf("page %q rail %q", h.app.page, h.app.railView())
	}
}
