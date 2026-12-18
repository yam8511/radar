package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// hintHarness offers Radar Cloud through the wizard lane, so nothing here can
// reach the in-product install routes.
func hintHarness(t *testing.T, hintsOff bool) (*harness, *[]string) {
	h := newHarness(t)
	opened := new([]string)
	h.app.OpenURL = func(u string) error { *opened = append(*opened, u); return nil }
	h.route("/api/capabilities", map[string]any{"cloudConnect": map[string]any{"lane": "wizard", "appUrl": testHub, "hintsOff": hintsOff}})
	h.app.refreshCluster()
	h.settle()
	return h, opened
}

func agentsAnswer(v map[string]any) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(v) }
}

func noInstallCalls(t *testing.T, h *harness) {
	t.Helper()
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	for p := range h.api.gets {
		if strings.Contains(p, "/api/cloud/install/") {
			t.Errorf("asked the install lane: %s", p)
		}
	}
	for _, w := range h.api.writes {
		if strings.Contains(w.path, "/api/cloud/install/") {
			t.Errorf("wrote to the install lane: %s", w.path)
		}
	}
}

func TestAgentSetupOffersRadarCloud(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.route("/api/agents", agentsAnswer(map[string]any{"agents": []any{}, "enabled": true, "eligible": true}))
	h.app.loadAIAgents(false)
	h.app.showPage(pageAI)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.settle()
	h.wantTexts("the setup", "Set up AI investigations", "Radar Cloud", "Learn more",
		"Runs investigations for you, with no agent CLI or API key on this machine. It can also start one when an alert fires.")
	h.click("Learn more")
	h.settle()
	if !h.app.cloud.open || h.app.cloud.entry != hintAISetup {
		t.Errorf("dialog open %v from %q", h.app.cloud.open, h.app.cloud.entry)
	}
	noInstallCalls(t, h)
}

func TestCloudHintsOffHidesTheSetupRow(t *testing.T) {
	h, _ := hintHarness(t, true)
	h.route("/api/agents", agentsAnswer(map[string]any{"agents": []any{}, "enabled": true, "eligible": true}))
	h.app.loadAIAgents(false)
	h.app.showPage(pageAI)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.settle()
	h.wantNoTexts("the setup", "Learn more")
}

func TestSharedInstallLineOnIssuesHidesForGood(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.route("/api/agents", agentsAnswer(map[string]any{"agents": []any{}, "enabled": false, "eligible": false, "unavailableReason": "shared"}))
	var saved []NudgeState
	h.app.SaveNudgeState = func(s NudgeState) error { saved = append(saved, s); return nil }
	h.app.showPage(pageIssues)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.settle()
	h.wantTexts("the line", "AI investigations aren't available in this shared installation. Run Radar locally with an agent CLI, or use ")
	h.click("Don't show again")
	h.settle()
	h.wantNoTexts("the line", "AI investigations aren't available in this shared installation. Run Radar locally with an agent CLI, or use ")
	if len(saved) == 0 || !saved[len(saved)-1].CloudHintsHidden[hintAIShared] {
		t.Errorf("not kept: %+v", saved)
	}
}

func TestSharedInstallLineNeedsTheSharedReason(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.route("/api/agents", agentsAnswer(map[string]any{"agents": []any{}, "enabled": false, "eligible": false, "unavailableReason": "no-mcp"}))
	h.app.showPage(pageIssues)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.settle()
	h.wantNoTexts("the line", "AI investigations aren't available in this shared installation. Run Radar locally with an agent CLI, or use ")
}

func TestMCPDialogSaysWhatRadarCloudCovers(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.app.openMCPDialog()
	h.settle()
	h.wantTexts("the line", "This endpoint covers this cluster while Radar runs on this machine. ",
		" gives one endpoint for every connected cluster, reachable from anywhere.")
	h.click("Radar Cloud")
	h.settle()
	if h.app.ai.mcp.open || !h.app.cloud.open || h.app.cloud.entry != hintMCP {
		t.Errorf("mcp open %v, cloud open %v from %q", h.app.ai.mcp.open, h.app.cloud.open, h.app.cloud.entry)
	}
	noInstallCalls(t, h)
}

func TestMCPCloudLineHides(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.app.openMCPDialog()
	h.settle()
	h.click("Hide this line")
	h.settle()
	h.wantNoTexts("the line", "This endpoint covers this cluster while Radar runs on this machine. ")
}

func TestOperatorManagedSettingsPointAtRadarCloud(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.app.configManaged = true
	h.app.openSettings(settingsAI)
	h.settle()
	h.wantTexts("the section", "AI investigations are available in local Radar and Radar Cloud.",
		"Local AI investigations are unavailable in a shared installation. Use local Radar with an agent CLI, or ")
	h.click("Radar Cloud")
	h.settle()
	if h.app.settings.open || !h.app.cloud.open || h.app.cloud.entry != hintSettings {
		t.Errorf("settings open %v, cloud open %v from %q", h.app.settings.open, h.app.cloud.open, h.app.cloud.entry)
	}
}

func TestShareOffersRadarCloudOnlyAFewTimes(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.app.webServed = true
	h.app.openDetail(h.app.item, "default", "web-1")
	h.settle()
	for i := 0; i < cloudShareShows; i++ {
		h.click("Copy link")
		h.settle()
		h.wantTexts("the popup", "Local link copied", "Get a team link")
		h.click("Copy link")
		h.settle()
	}
	h.click("Copy link")
	h.settle()
	h.wantNoTexts("the popup", "Local link copied")
	h.wantTexts("the toast", "Link copied. It works on this computer only, while Radar runs.")
}

func TestShareCloudItemHidesForGood(t *testing.T) {
	h, _ := hintHarness(t, false)
	h.app.webServed = true
	h.app.openDetail(h.app.item, "default", "web-1")
	h.settle()
	h.click("Copy link")
	h.settle()
	h.click("Don't show Radar Cloud here again")
	h.settle()
	h.wantNoTexts("the popup", "Get a team link")
	if !h.app.cloudHintHidden(hintShare) {
		t.Error("not kept")
	}
}

func TestCloudViewURLKeepsTheClusterPage(t *testing.T) {
	for in, want := range map[string]string{
		"/resources/pods?resource=web&ctx=local": testHub + "/c/abc/resources/pods?resource=web&utm_source=x",
		"/":                                      testHub + "/c/abc?utm_source=x",
	} {
		if got := cloudViewURL(testHub+"/c/abc/overview?utm_source=x", in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
	if got := cloudViewURL(testHub+"/settings", "/x"); got != "" {
		t.Errorf("not a cluster page: %s", got)
	}
}
