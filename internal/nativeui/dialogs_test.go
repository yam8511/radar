package nativeui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/errorlog"
	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/internal/timeline"
	"github.com/skyhook-io/radar/pkg/k8score"
	"github.com/skyhook-io/radar/pkg/perfstats"
)

func diagnosticsFixture(edit func(*server.DiagnosticsSnapshot)) *server.DiagnosticsSnapshot {
	exec := true
	s := &server.DiagnosticsSnapshot{
		Timestamp: "2026-12-17T08:00:00Z", RadarVersion: "1.23.0", GoVersion: "go1.27", GOOS: "windows", GOARCH: "amd64", Uptime: "5m0s",
		Connection: &server.DiagConnection{State: "connected", Context: "kind-demo"},
		Kubeconfig: &server.DiagKubeconfig{Mode: "single", FileCount: 1, ContextCount: 3, CurrentContextUsesExec: &exec, ExecPluginsMissing: []string{"gke-gcloud-auth-plugin"}},
		Perf:       &perfstats.Snapshot{Topology: perfstats.TopologyStats{TotalBuilds: 1200, DurationUs: perfstats.SampleWindow{Count: 3, Last: 900, P50: 1500, P95: 20000, Max: 20000}}},
		Config:     &server.DiagConfig{Port: 9280, TimelineStorage: "sqlite", HistoryLimit: 10000, MCPEnabled: true},
		Errors:     []string{"cache: panic"},
	}
	s.Cache = &server.DiagCache{WatchedKinds: []string{"pods"}, TotalResources: 12345}
	s.EventPipeline = &server.DiagEventPipeline{Received: map[string]int64{"a": 1000, "b": 1}, Dropped: map[string]int64{"a": 2}, Uptime: "5m",
		RecentDrops: []timeline.DropRecord{{Kind: "Pod", Name: "web-1", Reason: "noisy"}}}
	s.Informers = &server.DiagInformers{TypedCount: 20, SyncStatus: &k8score.CacheSyncStatus{
		Phase: k8score.SyncPhaseDeferred, ElapsedSec: 75, CriticalTotal: 3, CriticalSynced: 2, DeferredTotal: 4, DeferredSynced: 3,
		PendingCritical: []string{"Pod"}, PendingDeferred: []string{"Event"},
		Informers: []k8score.InformerSyncStatus{{Kind: "Event", Deferred: true, Items: 5000}, {Kind: "Pod", Items: 7}, {Kind: "Node", Synced: true, LastError: "forbidden", ForbiddenSeen: true}},
	}}
	for i := range 12 {
		s.RecentErrors = append(s.RecentErrors, errorlog.ErrorEntry{Time: time.Date(2026, 12, 17, 8, i, 0, 0, time.UTC), Source: "cache", Message: "watch failed " + string(rune('a'+i)), Level: "error"})
	}
	s.TotalErrorsRecorded = 40
	if edit != nil {
		edit(s)
	}
	return s
}

func TestDiagnosticsShowsWhatRadarKnows(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1280, 4000)
	h.app.OpenURL = func(string) error { return nil }
	h.route("/api/diagnostics", diagnosticsFixture(nil))
	h.click("Report a bug / Diagnostics")
	h.settle()
	h.wantTexts("the dialog", "v1.23.0 · up 5m0s", "RECENT ERRORS (12 OF 40 TOTAL)", "CONNECTION", "KUBECONFIG", "Exec Plugins MISSING from PATH", "12,345",
		"syncing deferred (1m 15s)", "PENDING INFORMERS (2)", "Pod (critical)", "5,000 items so far", "Unavailable",
		"last 0.90ms · p50 1.5 · p95 20.0 · max 20.0ms (n=3)", "COLLECTION ERRORS", "Ask in Slack")
	h.wantNoTexts("only the last ten errors", "watch failed a", "watch failed b")

	h.click("Copy as Markdown")
	h.tt.Frame()
	md := h.tt.Clipboard()
	for _, want := range []string{"## Radar Diagnostics", "- Context: `kind-demo`", "- **Pending:** Pod(critical, 7 items), Event(deferred, 5,000 items)",
		"- **Informer errors:** Node(forbidden, err: forbidden)", "- Recent drops: Pod/web-1 (noisy)", "```json"} {
		if !strings.Contains(md, want) {
			t.Errorf("the copied text lacks %q:\n%s", want, md)
		}
	}
	h.wantTexts("after copying", "Copied!")
	h.click("Copy Raw JSON")
	var back server.DiagnosticsSnapshot
	if err := json.Unmarshal([]byte(h.tt.Clipboard()), &back); err != nil || back.Cache.TotalResources != 12345 {
		t.Errorf("raw JSON: %v", err)
	}
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	h.tt.Frame()
	if h.app.diag.open {
		t.Error("its own shortcut did not close it")
	}
}

func TestDiagnosticsFailureCanBeRetried(t *testing.T) {
	h := newHarness(t)
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	h.settle()
	if !h.app.diag.open {
		t.Fatal("the shortcut did not open it")
	}
	h.wantTexts("a failed read", "Retry diagnostics")
	h.route("/api/diagnostics", diagnosticsFixture(nil))
	h.click("Retry diagnostics")
	h.settle()
	h.wantTexts("after the retry", "CONNECTION")
	h.wantNoTexts("after the retry", "Retry diagnostics")
}

func TestReportBugFitsALink(t *testing.T) {
	h := newHarness(t)
	var opened []string
	h.app.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	h.route("/api/diagnostics", diagnosticsFixture(func(s *server.DiagnosticsSnapshot) { s.RecentErrors = nil }))
	h.app.openDiagnostics()
	h.settle()
	h.click("Report Bug")
	h.settle()
	if len(opened) != 1 || !strings.Contains(opened[0], "&body=%23%23%20Describe%20the%20bug") || len(opened[0]) > maxIssueURL {
		t.Fatalf("opened %v", opened)
	}
	h.tt.Advance(3 * time.Second)
	h.app.diag.snap.data.Errors = []string{strings.Repeat("long ", 2000)}
	h.tt.Frame()
	h.click("Report Bug")
	h.settle()
	if len(opened) != 2 || opened[1] != newIssueURL+"&template=bug_report.md" || !strings.Contains(h.tt.Clipboard(), "## Describe the bug") {
		t.Fatalf("a long report opened %q, clipboard %d bytes", opened[1], len(h.tt.Clipboard()))
	}
}

func TestShortcutHelpListsTheKeysAndToggles(t *testing.T) {
	h := newHarness(t)
	h.tt.Key(ui.Shift, ui.KeySlash)
	h.tt.Frame()
	h.wantTexts("the help", "Keyboard Shortcuts", "Go to Home", "Switch namespace", "Open diagnostics")
	h.wantNoTexts("without a dock", "Toggle dock", "Go to GPUs")
	h.tt.Key(ui.Shift, ui.KeySlash)
	h.tt.Frame()
	if h.app.helpOpen {
		t.Fatal("the same key did not close it")
	}
	// In a field it is a character.
	h.tt.Key(ui.Cmd, ui.KeyK)
	h.tt.Frame()
	h.tt.TypeKey(ui.Shift, ui.KeySlash, "?")
	h.tt.Frame()
	if h.app.helpOpen {
		t.Fatal("opened while typing")
	}
}

func TestAboutSaysTheVersionAndLeadsOn(t *testing.T) {
	h := newHarness(t)
	checked := 0
	h.app.version, h.app.Platform = "v1.22.0", "Windows · amd64"
	h.app.CheckForUpdates = func() { checked++ }
	h.app.OpenURL = func(string) error { return nil }
	h.route("/api/version-check", map[string]any{"currentVersion": "1.22.0", "buildChannel": "stable", "latestVersion": "v1.23.0", "updateAvailable": true})
	h.app.OpenAbout()
	h.settle()
	h.wantTexts("About", "The open-source Kubernetes UI", "by Skyhook", "1.22.0", "Radar 1.23.0 is available", "Windows · amd64", "Apache 2.0", "Documentation")
	h.click("Check for updates")
	h.tt.Frame()
	if checked != 1 || h.app.about.open {
		t.Fatalf("checked %d, open %v", checked, h.app.about.open)
	}
	h.app.OpenAbout()
	h.settle()
	h.click("Report an issue")
	h.settle()
	if h.app.about.open || !h.app.diag.open {
		t.Fatal("did not lead to Diagnostics")
	}
}

func TestPaletteOffersDiagnostics(t *testing.T) {
	h := newHarness(t)
	for _, cmd := range h.app.omniCommands() {
		if cmd.id == "action-whats-new" {
			t.Error("What's new is offered without notes")
		}
		if cmd.id == "action-diagnostics" {
			cmd.run()
		}
	}
	if !h.app.diag.open {
		t.Fatal("no Diagnostics command")
	}
}
