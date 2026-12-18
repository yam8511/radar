package nativeui

import "testing"

func TestMenuOpensSettingsOnTheOverview(t *testing.T) {
	h := newHarness(t)
	h.app.OpenSettings()
	h.settle()
	if h.app.settings == nil || !h.app.settings.open || h.app.settings.section != settingsOverview {
		t.Fatalf("settings %+v", h.app.settings)
	}
	h.app.settings.show(h.app, "ai")
	h.app.OpenSettings()
	if h.app.settings.section != settingsOverview {
		t.Errorf("an open dialog stayed on %q", h.app.settings.section)
	}
}
