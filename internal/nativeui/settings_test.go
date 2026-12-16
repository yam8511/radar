package nativeui

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/connections"
	"github.com/skyhook-io/radar/pkg/opencost"
)

func profileFixture(state, url string, headers ...string) map[string]any {
	return map[string]any{
		"target":   map[string]any{"binding": "b1", "context": "kind-demo", "source": "~/.kube/config", "inFileName": "kind-demo", "identity": map[string]any{"server": "https://new"}, "fingerprint": "fp"},
		"revision": "r1", "state": state, "mode": "auto", "url": url, "headerKeys": headers, "envHeaderKeys": []string{},
	}
}

func connectionsFixture(metrics, cost map[string]any, stored ...map[string]any) map[string]any {
	if stored == nil {
		stored = []map[string]any{}
	}
	return map[string]any{"profiles": map[string]any{"metrics": metrics, "cost": cost}, "connections": stored}
}

// openSettingsFixture opens Settings on section against a small configuration.
func openSettingsFixture(t *testing.T, section string, routes map[string]any) *harness {
	t.Helper()
	h := newHarness(t)
	all := map[string]any{
		"/api/config": map[string]any{
			"file":      map[string]any{"port": 9280, "browser": "firefox", "timelineStorage": "sqlite"},
			"effective": map[string]any{"port": 9280, "timelineStorage": "sqlite"},
		},
		"/api/integrations/connections": connectionsFixture(profileFixture("auto", ""), profileFixture("auto", "")),
		"/api/integrations/openobserve": map[string]any{"cluster": map[string]any{"uid": "cluster-uid"}},
		"/api/prometheus/status":        map[string]any{"connected": true, "address": "http://prom:9090"},
		"/api/cluster-info":             map[string]any{"context": "kind-demo", "kubernetesVersion": "v1.34.0", "nodeCount": 3},
		"/api/capabilities":             map[string]any{"mcpEnabled": true, "substrateLocalConnection": true},
		"/api/usage-data":               map[string]any{"state": "off", "source": "default", "canChange": true, "preview": map[string]any{}},
		"/api/rbac/whoami": map[string]any{
			"resourceRules":    []any{map[string]any{"verbs": []string{"get", "delete"}, "apiGroups": []string{"apps"}, "resources": []string{"deployments"}}},
			"nonResourceRules": []any{map[string]any{"verbs": []string{"get"}, "nonResourceURLs": []string{"/healthz"}}},
		},
		"/api/auth/me": map[string]any{"username": "demo-user"},
	}
	for k, v := range routes {
		all[k] = v
	}
	h.api.mu.Lock()
	h.api.routes = all
	h.api.answers = map[string]func(string) (int, any){}
	h.api.costSummary = &opencost.CostSummary{Available: false, Reason: opencost.ReasonNoPrometheus}
	h.api.mu.Unlock()
	h.app.openSettings(section)
	h.settle()
	return h
}

func (h *harness) click(label string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatalf("clicking %q: %v\n%s", label, err, h.allText())
	}
	h.settle()
}

func (h *harness) written(path string) map[string]any {
	h.t.Helper()
	w, ok := h.api.lastWrite(path)
	if !ok {
		h.t.Fatalf("nothing was sent to %s", path)
	}
	var out map[string]any
	if w.body != "" {
		if err := json.Unmarshal([]byte(w.body), &out); err != nil {
			h.t.Fatal(err)
		}
	}
	return out
}

func TestSettingsOverviewSaysWhatRadarIsConnectedTo(t *testing.T) {
	h := openSettingsFixture(t, settingsOverview, nil)
	h.wantTexts("the overview", "kind-demo", "Kubernetes v1.34.0 · 3 nodes", "Connected", "http://prom:9090", "No cost data",
		"Connect OpenCost metrics in Metrics.", "http://127.0.0.1:9280/mcp", "Configuration files")
	// Without OpenCost metrics the fix is the metrics connection.
	h.click("Open Metrics for Cost")
	if h.app.settings.section != settingsMetrics {
		t.Fatalf("the Cost row opened %q", h.app.settings.section)
	}
}

func TestSettingsRailButtonOpensTheDialog(t *testing.T) {
	h := newHarness(t)
	h.click("Settings")
	if h.app.settings == nil || !h.app.settings.open {
		t.Fatal("Settings did not open")
	}
	h.click("Close settings")
	if h.app.settings.open {
		t.Fatal("Settings did not close")
	}
}

func TestStartupSaveKeepsWhatItDoesNotShow(t *testing.T) {
	h := openSettingsFixture(t, settingsConnection, nil)
	h.api.answers["PUT /api/config"] = func(string) (int, any) { return 200, map[string]any{} }
	d := h.app.settings
	d.draft.namespace, d.draft.storage, d.draft.mcp, d.draft.dirs = " shop ", "memory", false, "/a, ,/b"
	h.settle()
	h.click("Save startup settings")
	got := h.written("/api/config")
	want := map[string]any{"port": 9280.0, "browser": "firefox", "namespace": "shop", "mcp": false, "kubeconfigDirs": []any{"/a", "/b"}}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Fatalf("saved %s, want %s", a, b)
	}
	h.wantTexts("after the save", "Saved. Restart Radar to apply.")
	if d.startDirty() {
		t.Fatal("the saved settings still count as edited")
	}
}

func TestStartupSaveRefusesABadPort(t *testing.T) {
	h := openSettingsFixture(t, settingsConnection, nil)
	h.app.settings.draft.port = "70000"
	h.settle()
	h.click("Save startup settings")
	h.wantTexts("the refusal", "Error: Port must be a number from 1 to 65535.")
	if _, ok := h.api.lastWrite("/api/config"); ok {
		t.Fatal("a bad port was sent")
	}
}

func TestSettingsAsksBeforeLosingEdits(t *testing.T) {
	h := openSettingsFixture(t, settingsConnection, nil)
	d := h.app.settings
	d.draft.namespace = "shop"
	h.settle()
	h.click("Close settings")
	h.wantTexts("the question", "Unsaved changes.", "Keep editing")
	if !d.open {
		t.Fatal("closing dropped the edits without asking")
	}
	h.click("Keep editing")
	h.click("Close settings")
	h.click("Discard")
	if d.open {
		t.Fatal("Discard left Settings open")
	}
}

func TestCurrencySavesAloneWithoutTheStartupDraft(t *testing.T) {
	h := openSettingsFixture(t, settingsCost, nil)
	h.api.answers["PUT /api/config"] = func(string) (int, any) { return 200, map[string]any{} }
	d := h.app.settings
	d.draft.namespace = "unsaved"
	h.app.saveCurrency(d, "EUR")
	h.settle()
	got := h.written("/api/config")
	if got["opencostCurrency"] != "EUR" || got["namespace"] != nil || got["browser"] != "firefox" {
		t.Fatalf("sent %v", got)
	}
	if d.draft.namespace != "unsaved" || !d.startDirty() {
		t.Fatal("the startup draft was lost")
	}
}

func TestMetricsConnectionSave(t *testing.T) {
	h := openSettingsFixture(t, settingsMetrics, nil)
	h.api.answers["PUT /api/integrations/connections"] = func(string) (int, any) {
		saved := profileFixture("saved", "http://vm:8428", "Authorization")
		saved["revision"] = "r2"
		out := connectionsFixture(saved, profileFixture("auto", ""))
		out["checked"], out["connected"] = true, true
		return 200, out
	}
	h.wantTexts("the metrics form", "Prometheus-compatible", "Metrics backend URL", "Discovered: http://prom:9090")
	f := h.app.settings.forms[config.IntegrationMetrics]
	f.url = "http://vm:8428"
	f.headers = []headerRow{{key: "Authorization", value: "Bearer x"}, {}}
	h.settle()
	h.wantTexts("the warning about plain HTTP", "Headers will travel over unencrypted HTTP.")
	h.click("Save changes")
	got := h.written("/api/integrations/connections")
	if got["action"] != "save" || got["kind"] != "metrics" || got["revision"] != "r1" || got["url"] != "http://vm:8428" {
		t.Fatalf("sent %v", got)
	}
	if hs, _ := json.Marshal(got["headers"]); string(hs) != `[{"action":"set","key":"Authorization","value":"Bearer x"}]` {
		t.Fatalf("sent headers %s", hs)
	}
	h.wantTexts("after the save", "Saved · Connected")
	if f.dirty() || f.headers[0].value != "" {
		t.Fatal("the credential stayed in the form after it was saved")
	}
}

func TestConnectionConflictKeepsTheDraft(t *testing.T) {
	h := openSettingsFixture(t, settingsMetrics, nil)
	h.api.answers["PUT /api/integrations/connections"] = func(string) (int, any) {
		return 409, map[string]any{"error": "The settings changed elsewhere"}
	}
	f := h.app.settings.forms[config.IntegrationMetrics]
	f.url = "http://vm:8428"
	h.settle()
	h.click("Save changes")
	h.wantTexts("the conflict", "The settings changed elsewhere", "Discard draft & reload")
	if f.url != "http://vm:8428" {
		t.Fatal("the draft was lost")
	}
	h.click("Discard draft & reload")
	if f.url != "" || f.conflict != "" {
		t.Fatalf("the reload left %q, %q", f.url, f.conflict)
	}
}

func formOf(t *testing.T, kind config.Integration, profile map[string]any) *connForm {
	t.Helper()
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	var p connections.ProfileView
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	f := &connForm{kind: kind}
	f.reset(p)
	return f
}

func TestConnectionUpdates(t *testing.T) {
	metrics := func() *connForm {
		return formOf(t, config.IntegrationMetrics, profileFixture("saved", "https://a", "X-Key"))
	}
	cost := func() *connForm {
		p := profileFixture("saved", "https://kc")
		p["secretSet"], p["mode"] = true, "kubecost"
		return formOf(t, config.IntegrationCost, p)
	}
	for _, tc := range []struct {
		name    string
		form    *connForm
		edit    func(*connForm)
		action  string
		confirm bool
		err     string
	}{
		{"edit", metrics(), func(f *connForm) { f.url = "https://b" }, "save", false, ""},
		{"clearing a URL with saved headers", metrics(), func(f *connForm) { f.url = "" }, "", false, "Remove or replace the saved credentials"},
		{"clearing everything", metrics(), func(f *connForm) { f.url = ""; f.headers[0].removed = true }, "save", true, ""},
		{"auto-discovery", metrics(), (*connForm).stageDiscovery, "auto", false, ""},
		{"typing after choosing auto-discovery", metrics(), func(f *connForm) { f.stageDiscovery(); f.url = "https://b" }, "replace", true, ""},
		{"copy over saved settings", metrics(), func(f *connForm) {
			f.copyFrom(connections.StoredSettingsView{Binding: "b2", Revision: "s2", URL: "https://c"})
		}, "copy", true, ""},
		{"duplicate header", metrics(), func(f *connForm) { f.headers = append(f.headers, headerRow{key: "x-key", value: "1"}) }, "", false, "Header names must be unique: x-key."},
		{"header without a value", metrics(), func(f *connForm) { f.headers = append(f.headers, headerRow{key: "Y"}) }, "", false, "Enter a value for Y."},
		{"OpenCost over Kubecost", cost(), func(f *connForm) { f.mode = "prometheus" }, "auto", true, ""},
	} {
		tc.edit(tc.form)
		u, confirm, err := tc.form.update()
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: error %v, want %q", tc.name, err, tc.err)
			}
			continue
		}
		if err != nil || u.Action != tc.action || confirm != tc.confirm {
			t.Errorf("%s: action %q confirm %v err %v, want %q %v", tc.name, u.Action, confirm, err, tc.action, tc.confirm)
		}
	}
	// Saved settings dropped for auto-discovery carry the word that says so.
	f := metrics()
	f.stageDiscovery()
	if u, _, _ := f.update(); !u.ConfirmRemoval {
		t.Error("auto-discovery over saved settings was not marked as a removal")
	}
	if got, want := f.discoveryNotice(), "removes its saved Metrics endpoint and headers."; !strings.Contains(got, want) {
		t.Errorf("notice %q lacks %q", got, want)
	}
}

func TestPausedSettingsAreReviewed(t *testing.T) {
	paused := profileFixture("target_changed", "https://a")
	paused["previousIdentity"] = map[string]any{"server": "https://old", "trust": "x"}
	h := openSettingsFixture(t, settingsMetrics, map[string]any{
		"/api/integrations/connections": connectionsFixture(paused, profileFixture("auto", "")),
	})
	h.api.answers["PUT /api/integrations/connections"] = func(string) (int, any) {
		return 200, connectionsFixture(profileFixture("saved", "https://a"), profileFixture("auto", ""))
	}
	h.wantTexts("the paused state", "Cluster changed", "Use auto-discovery instead")
	h.click("Review changes")
	h.wantTexts("the comparison", "https://old", "https://new", "CA trust changed", "Metrics · https://a")
	h.click("Keep selected settings for this cluster")
	got := h.written("/api/integrations/connections")
	revs, _ := got["revisions"].(map[string]any)
	if got["action"] != "reconfirm" || revs["metrics"] != "r1" {
		t.Fatalf("sent %v", got)
	}
	h.wantTexts("the form again", "Metrics backend URL")
}

func TestForgettingSettingsOfAGoneCluster(t *testing.T) {
	gone := map[string]any{"binding": "b9", "integration": "metrics", "context": "old-cluster", "source": "~/.kube/config", "inFileName": "old-cluster",
		"availability": "removed", "revision": "s9", "url": "https://old", "headerKeys": []string{}, "envHeaderKeys": []string{}}
	h := openSettingsFixture(t, settingsConnection, map[string]any{
		"/api/integrations/connections": connectionsFixture(profileFixture("auto", ""), profileFixture("auto", ""), gone),
	})
	h.api.answers["PUT /api/integrations/connections"] = func(string) (int, any) {
		return 200, connectionsFixture(profileFixture("auto", ""), profileFixture("auto", ""))
	}
	h.tt.Scroll(740, 500, 0, 2000)
	h.settle()
	h.click("Remove Metrics")
	if _, ok := h.api.lastWrite("/api/integrations/connections"); ok {
		t.Fatal("removed without asking")
	}
	h.click("Remove settings")
	got := h.written("/api/integrations/connections")
	if got["action"] != "forget" || got["binding"] != "b9" || got["sourceRevision"] != "s9" || got["confirmRemoval"] != true {
		t.Fatalf("sent %v", got)
	}
	if h.app.settings.confirm != nil {
		t.Fatal("the question stayed open")
	}
	h.wantTexts("after the removal", "Removed the saved Metrics settings for old-cluster.")
}

func TestOpenObserveConfirmsANameMatch(t *testing.T) {
	h := openSettingsFixture(t, settingsMetrics, nil)
	h.api.answers["POST /api/integrations/openobserve/setup"] = func(body string) (int, any) {
		if strings.Contains(body, `"confirm"`) {
			return 200, map[string]any{"outcome": "saved", "notes": map[string]any{"collector": true, "missing": []string{"hpa"}}}
		}
		return 200, map[string]any{"outcome": "confirm", "suggestion": map[string]any{"label": "k8s_cluster", "value": "demo"}}
	}
	h.click("OpenObserve")
	f := h.app.settings.oo
	f.url, f.user, f.token = "https://oo", "bot@example.com", "t"
	h.settle()
	h.click("Save changes")
	h.wantTexts("the name match", "k8s_cluster=demo, matched only by name.")
	h.click("Confirm 'demo' and save")
	got := h.written("/api/integrations/openobserve/setup")
	if got["token"] != "t" || got["clusterUid"] != "cluster-uid" || got["confirm"] == nil {
		t.Fatalf("sent %v", got)
	}
	h.wantTexts("the saved note", "Data comes from the OpenObserve collector.", "No data in OpenObserve for: HPA.")
}

func TestSubstrateConnectionAsksBeforeANewDestination(t *testing.T) {
	conn := map[string]any{"view": "local", "saved": true, "revision": "v1", "target": map[string]any{"binding": "b1", "context": "kind-demo"},
		"access": map[string]any{"state": "connected"}, "settings": map[string]any{"identity": "tokenFile", "tokenFile": "~/ate.token"}}
	h := openSettingsFixture(t, settingsSubstrate, map[string]any{
		"/api/substrate/connection": conn,
		"/api/substrate/status":     map[string]any{"installed": true, "apiService": map[string]any{"namespace": "ate-system", "name": "api", "port": 443, "found": true}, "apiTier": map[string]any{"state": "connected"}},
	})
	h.api.answers["PUT /api/substrate/connection"] = func(body string) (int, any) {
		if !strings.Contains(body, `"confirmDestination":true`) {
			return 409, map[string]any{"error": "The address changed.", "error_code": "confirmDestination"}
		}
		next := map[string]any{}
		for k, v := range conn {
			next[k] = v
		}
		next["revision"], next["settings"] = "v2", map[string]any{"identity": "tokenFile", "tokenFile": "~/ate.token", "endpoint": "api:443"}
		return 200, next
	}
	f := h.app.settings.sub
	if f == nil {
		t.Fatalf("no form\n%s", h.allText())
	}
	f.endpoint = "api:443"
	h.settle()
	h.click("Save changes")
	h.wantTexts("the question", "Send the saved credential to a new address?")
	h.click("Send and save")
	if got := h.written("/api/substrate/connection"); got["revision"] != "v1" || got["confirmDestination"] != true {
		t.Fatalf("sent %v", got)
	}
	h.wantTexts("after the save", "Saved. Connection checked;")
	if f.dirty() {
		t.Fatal("the saved connection still counts as edited")
	}
}

func TestAClusterSwitchDoesNotCarryAConnectionDraft(t *testing.T) {
	h := openSettingsFixture(t, settingsMetrics, nil)
	old := h.app.settings
	old.forms[config.IntegrationMetrics].url = "https://draft"
	old.draft.namespace = "shop"
	h.app.context = "prod"
	h.settle()
	h.wantTexts("the notice", "The cluster changed while you had unsaved edits.")
	h.click("Discard draft and load current cluster")
	d := h.app.settings
	if d == old || d.context != "prod" || d.forms[config.IntegrationMetrics].url != "" {
		t.Fatal("the draft followed the window to another cluster")
	}
	if d.draft.namespace != "shop" {
		t.Fatal("the startup edits, which belong to no cluster, were lost")
	}
}

func TestPermissionsSection(t *testing.T) {
	h := openSettingsFixture(t, settingsPerms, map[string]any{
		"/api/resource-counts": map[string]any{"counts": map[string]int{}, "forbidden": []string{"Secret"}, "reasons": map[string]string{"Secret": "rbac_denied"}},
	})
	h.wantTexts("my permissions", "demo-user", "RESOURCE PERMISSIONS (1)", "deployments", "NON-RESOURCE PERMISSIONS (1)", "/healthz", "RESTRICTED RESOURCES (1)", "Secret")
}

func TestUsageStatsSwitch(t *testing.T) {
	h := openSettingsFixture(t, settingsPrivacy, nil)
	h.api.answers["PUT /api/usage-data"] = func(string) (int, any) {
		return 200, map[string]any{"state": "on", "source": "user", "canChange": true, "preview": map[string]any{}}
	}
	sw, ok := h.tt.AccessByRole(ui.RoleSwitch, "Send anonymous usage stats")
	if !ok {
		t.Fatal("no switch")
	}
	h.tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	h.settle()
	if got := h.written("/api/usage-data"); got["enabled"] != true {
		t.Fatalf("sent %v", got)
	}
	h.wantTexts("after the change", "See the next report")
}

func TestAIPreferencesAreKeptAndUsed(t *testing.T) {
	h := openSettingsFixture(t, settingsAI, nil)
	h.until("the agents", func() bool { return h.app.ai.agentsLoaded })
	h.settle()
	var kept []AIChoice
	h.app.SaveAIChoice = func(c AIChoice) error { kept = append(kept, c); return nil }
	h.wantTexts("the AI settings", "MODEL", "Aliases always resolve to the latest of that tier.", "Clear history…")
	d := h.app.settings
	d.ai = AIChoice{Agent: "claude", Profile: "safeguarded", Model: "opus"}
	h.settle()
	h.click("Save changes")
	want := []AIChoice{{Agent: "claude", Profile: "safeguarded", Model: "opus"}}
	if !slices.Equal(kept, want) || h.app.ai.model != "opus" {
		t.Fatalf("kept %v, model %q", kept, h.app.ai.model)
	}
	h.app.SaveAIChoice = func(AIChoice) error { return errors.New("disk full") }
	d.ai.Model = "haiku"
	h.settle()
	h.click("Save changes")
	h.wantTexts("the failure", "In use now, but not kept for the next start: disk full")
}
