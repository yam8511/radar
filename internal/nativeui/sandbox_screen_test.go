package nativeui

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/substrate"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func sbScreenAnswerOf(objects []*unstructured.Unstructured, cov resourceapi.Coverage) map[string]any {
	items := make([]any, len(objects))
	for i, o := range objects {
		items[i] = o.Object
	}
	return map[string]any{"items": items, "coverage": cov}
}

var sbScreenWhole = resourceapi.Coverage{Status: resourceapi.CoverageComplete, Scope: resourceapi.Scope{Type: "cluster"}}

// sbScreenHarness serves the fixture's objects as the kinds' lists too, and
// opens one of them.
func sbScreenHarness(t *testing.T, tab int, change func(*agentsandbox.Input, map[string]any)) *harness {
	t.Helper()
	in, _ := sandboxFixtureInput("on")
	routes := map[string]any{}
	h := newHarness(t)
	if change != nil {
		change(&in, routes)
	}
	answers := map[string]any{
		"/api/resources/sandboxes":        sbScreenAnswerOf(in.Sandboxes.Items, sbScreenWhole),
		"/api/resources/sandboxclaims":    sbScreenAnswerOf(in.Claims.Items, sbScreenWhole),
		"/api/resources/sandboxwarmpools": sbScreenAnswerOf(in.WarmPools.Items, sbScreenWhole),
		"/api/resources/sandboxes/" + sbNS + "/failed": map[string]any{"resource": map[string]any{}, "relationships": map[string]any{
			"children": []any{map[string]any{"kind": "Pod", "namespace": sbNS, "name": "failed"}}}},
	}
	maps.Copy(answers, routes)
	h.api.mu.Lock()
	h.api.sandbox = "on"
	h.api.mu.Unlock()
	for path, v := range answers {
		h.route(path, v)
	}
	h.app.post(h.app.refreshCluster)
	h.settle()
	h.app.sandboxTab(tab)
	h.settle()
	h.settle()
	return h
}

func (h *harness) sbSays(what string, texts ...string) {
	h.t.Helper()
	all := h.allText()
	for _, s := range texts {
		if !strings.Contains(all, s) {
			h.t.Errorf("%s: missing %q in %q", what, s, h.tt.Texts())
		}
	}
}

func TestSandboxListSandboxes(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabSandboxes, func(in *agentsandbox.Input, _ map[string]any) {
		now := time.Now()
		claim := sbFixtureObject(now, agentsandbox.ExtensionsGroup, "SandboxClaim", "mine", time.Hour, nil)
		claim.Object["status"] = map[string]any{"sandbox": map[string]any{"name": "suspended"}}
		in.Claims.Items = append(in.Claims.Items, claim)
	})
	h.sbSays("header", "7 sandboxes · 5 need attention · in namespace "+sbNS, "Create sandbox")
	h.sbSays("states", "Pod failed", "Image can’t be pulled", "Can’t schedule", "Suspension blocked", `Conflicting Pod "foreign" is not owned by this Sandbox`,
		"Pod exited with failure.", `Container "agent" is waiting: ImagePullBackOff`, "expired 2h ago", "standalone", "mine", "none of its own")
	rows := h.app.sandbox.data().rows[sandboxTabSandboxes]
	if rows[0].level != health.LevelUnhealthy || rows[len(rows)-1].attention {
		t.Errorf("what needs attention does not lead: %+v", rows[0])
	}

	h.click("Settled 2")
	h.sbSays("settled", "suspended", "expired")
	if strings.Contains(h.allText(), "bad-image") {
		t.Errorf("settled lists a failing sandbox: %q", h.tt.Texts())
	}

	h.app.sbScreenShow(sandboxTabSandboxes, sbScreenFilter{pool: sbNS + "/warm", state: sbScreenNotReady})
	h.settle()
	h.sbSays("not ready", "Warm pool: warm", "Not ready", "warm-4xmkm", "warm-nd2zw")
	if strings.Contains(h.allText(), "bad-image") {
		t.Errorf("the pool filter keeps others: %q", h.tt.Texts())
	}
	h.app.sandbox.filters[sandboxTabSandboxes].query = "nothing-like-it"
	h.settle()
	h.sbSays("no match", "No Sandboxes match these filters.")
	h.click("Remove Warm pool: warm")
	if f := h.app.sandbox.filters[sandboxTabSandboxes]; f.pool != "" || f.state != sbScreenNotReady {
		t.Errorf("filter %+v", f)
	}
}

func TestSandboxListRowsOpenTheirObject(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabSandboxes, nil)
	h.click("Sandbox bad-image")
	if d := h.app.detail; d == nil || d.name != "bad-image" || h.app.page != pageSandbox {
		t.Fatalf("detail %+v on %q", d, h.app.page)
	}
	h.app.closeDetail()
	h.settle()
	h.click("warm")
	if d := h.app.detail; d == nil || d.item.Kind != "SandboxWarmPool" {
		t.Fatalf("the pool link opened %+v", d)
	}
}

func TestSandboxListClaims(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabClaims, nil)
	h.sbSays("claims", "1 claim · 1 need attention", "Create claim", "Warm pool not found", "no-such-pool", "not found", "not bound", "no expiry")

	h = sbScreenHarness(t, sandboxTabClaims, func(_ *agentsandbox.Input, routes map[string]any) {
		routes["/api/resources/sandboxwarmpools"] = sbScreenAnswerOf(nil, resourceapi.Coverage{Status: resourceapi.CoveragePartial, Scope: resourceapi.Scope{Type: "cluster"}})
	})
	h.sbSays("unread pools", "not read", "SandboxWarmPools (Radar could not read the whole requested scope)", "What it couldn’t read shows as unknown.")
}

func TestSandboxListWarmPools(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabWarmPools, func(in *agentsandbox.Input, _ map[string]any) {
		c := sbFixtureObject(time.Now(), agentsandbox.ExtensionsGroup, "SandboxClaim", "waits", time.Hour, map[string]any{"warmPoolRef": map[string]any{"name": "warm"}})
		in.Claims.Items = append(in.Claims.Items, c)
	})
	h.sbSays("pools", "1 warm pool", "Reserve below target", "Can’t schedule · ", "0/2 ready", "1d old", "tmpl", "1 referencing", "0 currently bound")
	h.tt.SetSize(1600, 900)
	h.tt.Frame()
	h.tt.Frame()
	h.sbSays("wide", "0/2", "of desired", "READY", "AGE")
	h.tt.SetSize(780, 900)
	h.tt.Frame()
	h.tt.Frame()
	h.sbSays("stacked", "Reserve below target", "Claims referencing", "1 referencing")
	if strings.Contains(h.allText(), "TEMPLATE") {
		t.Error("a narrow pane keeps the columns")
	}
	h.click("Show all members that aren’t ready")
	if v := h.app.sandbox; v.tab != sandboxTabSandboxes || v.filters[sandboxTabSandboxes].pool != sbNS+"/warm" {
		t.Errorf("tab %d, filter %+v", v.tab, v.filters[sandboxTabSandboxes])
	}
}

// What a kind's own answer could not say is never shown as none.
func TestSandboxListUnread(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabSandboxes, nil)
	v := h.app.sandbox
	r := v.lists[sandboxTabSandboxes]
	r.ok, r.data, v.joined = false, sbScreenAnswer{}, nil
	r.err = &APIError{Status: 403, Message: "forbidden"}
	h.tt.Frame()
	h.sbSays("denied", "No access to Agent Sandbox objects", "Missing permission to list sandboxes.agents.x-k8s.io in this scope.")
	r.err = &APIError{Status: 503, Code: "kind_sync_pending", Message: "loading"}
	h.tt.Frame()
	h.sbSays("syncing", "Loading Agent Sandbox…")
	r.err = &APIError{Status: 500, Message: "boom"}
	h.tt.Frame()
	h.sbSays("failed", "Agent Sandbox data unavailable", "boom", "Retry")
	r.served = false
	if got := r.emptyText("sandboxes"); got != "Sandboxes aren’t served in this cluster: their CRD isn’t installed." {
		t.Error(got)
	}
	c := v.lists[sandboxTabClaims]
	c.ok, c.err = false, &APIError{Status: 403}
	r.served, r.ok, v.joined = true, true, nil
	r.data.items = []*unstructured.Unstructured{sbFixtureObject(time.Now(), agentsandbox.Group, "Sandbox", "lone", time.Hour, nil)}
	h.tt.Frame()
	h.sbSays("claims unread", "no warm pool; claims not read", "SandboxClaims (no access — missing list sandboxclaims.extensions.agents.x-k8s.io)")
}

func TestSandboxOverviewRow(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabOverview, func(_ *agentsandbox.Input, routes map[string]any) {
		routes["/api/capabilities"] = map[string]any{"exec": true, "logs": true}
	})
	h.until("the Pod to be read", func() bool { return len(h.app.sandbox.pods[sbNS+"/failed"].data) == 1 })
	h.settle()
	h.sbSays("row", "Pod logs →", "Conflicting Pod ", "no unbound claim in progress uses it", "Show all members that aren’t ready →", "Scheduler: ")
	h.click("Recently expired claims →")
	if f := h.app.sandbox.filters[sandboxTabClaims]; h.app.sandbox.tab != sandboxTabClaims || f.segment != 3 || f.state != sbScreenRecentlyExpired {
		t.Errorf("filter %+v", f)
	}
}

func TestSandboxSeeInIssuesFindsTheSubject(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabOverview, nil)
	h.route("/api/issues", map[string]any{"issues": []any{
		map[string]any{"id": "other", "kind": "Pod", "namespace": sbNS, "name": "failed", "severity": "critical"},
		map[string]any{"id": "mine", "kind": "Sandbox", "group": sandboxGroup, "namespace": sbNS, "name": "failed", "severity": "critical"}}})
	h.app.openIssue(issueSubjectKey("Sandbox", sandboxGroup, sbNS, "failed"))
	h.settle()
	if is := h.app.issues.openIssue(); is == nil || is.ID != "mine" {
		t.Errorf("opened %+v", is)
	}
}

func TestSandboxKindsOpenTheirScreens(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabOverview, nil)
	for tab, k := range sbScreenKinds {
		item, ok := h.app.catalog.ForRef(k.kind, k.group)
		if !ok {
			t.Fatal(k.kind)
		}
		h.app.setKind(item.ID())
		if h.app.page != pageSandbox || h.app.sandbox.tab != tab {
			t.Errorf("%s: page %q tab %d", k.kind, h.app.page, h.app.sandbox.tab)
		}
		h.app.setKind(pageHome)
		h.app.openKind(item)
		if h.app.page != pageSandbox || h.app.sandbox.tab != tab {
			t.Errorf("%s opened: page %q tab %d", k.kind, h.app.page, h.app.sandbox.tab)
		}
	}
}

func TestSandboxLabels(t *testing.T) {
	now := time.Now()
	s := sandboxServerReadings(&sandboxWorkspace{Summary: agentsandbox.Summary{Attention: []agentsandbox.Attention{{
		Rule: agentsandbox.RuleReserveBelowTarget, Severity: agentsandbox.SeverityAlert, RawDetailSource: agentsandbox.DetailScheduler,
		RawDetail: "0/4 nodes are available: 4 Insufficient cpu.", Subject: agentsandbox.Ref{Kind: "SandboxWarmPool", Namespace: sbNS, Name: "warm"}}}}})
	pool := sbFixtureObject(now, agentsandbox.ExtensionsGroup, "SandboxWarmPool", "warm", time.Hour, map[string]any{"replicas": int64(2)})
	if b := sandboxWarmPoolBadge(pool, s); b.Label != "Reserve below target" || b.Level != sandboxAlert || !strings.Contains(b.Tip, "scheduler can’t place") {
		t.Errorf("%+v", b)
	}
	if b := sandboxWarmPoolBadge(pool, nil); b.Label != "Pending" || b.Level != health.LevelDegraded {
		t.Errorf("without the summary: %+v", b)
	}
	if l, r := sandboxReadingLabel("CrashLoopBackOff"); l != "Container keeps crashing" || r != "CrashLoopBackOff" {
		t.Error(l, r)
	}
	if l, r := sandboxReadingLabel("Suspended"); l != "Suspended" || r != "" {
		t.Error(l, r)
	}
	for ttl, want := range map[int64]string{30: "30s after it finishes", 90: "2m after it finishes", 7200: "2h after it finishes", 172800: "2d after it finishes"} {
		claim := sbFixtureObject(now, agentsandbox.ExtensionsGroup, "SandboxClaim", "c", time.Hour, map[string]any{"lifecycle": map[string]any{"ttlSecondsAfterFinished": ttl}})
		if got := sandboxTTLWords(claim); got != want {
			t.Errorf("%d: %q", ttl, got)
		}
	}
	sb := sbFixtureObject(now, agentsandbox.Group, "Sandbox", "s", time.Hour, map[string]any{"operatingMode": "Suspended"})
	if got := sandboxRequestedMode(sb, sandboxReading{Text: "Ready"}); got != "suspended" {
		t.Error(got)
	}
	if got := sandboxRequestedMode(sb, sandboxReading{Text: "Suspending"}); got != "" {
		t.Error(got)
	}
}

func TestSandboxReadInNamespace(t *testing.T) {
	names := func(n ...string) *resourceapi.NameSet { return &resourceapi.NameSet{Count: len(n), Names: n} }
	ns := func(n ...string) resourceapi.Scope {
		return resourceapi.Scope{Type: resourceapi.ScopeNamespaces, Namespaces: names(n...)}
	}
	part := ns("a")
	for name, c := range map[string]struct {
		cov  resourceapi.Coverage
		want bool
	}{
		"whole": {sbScreenWhole, true}, "older Radar": {resourceapi.Coverage{}, false},
		"partial, read":     {resourceapi.Coverage{Status: resourceapi.CoveragePartial, Read: &part}, true},
		"partial, not read": {resourceapi.Coverage{Status: resourceapi.CoveragePartial, Read: new(resourceapi.Scope)}, false},
		"named":             {resourceapi.Coverage{Status: resourceapi.CoverageComplete, Scope: ns("a")}, true},
		"other named":       {resourceapi.Coverage{Status: resourceapi.CoverageComplete, Scope: ns("b")}, false},
	} {
		r := &sbScreenList{served: true}
		r.ok, r.data.cov = true, c.cov
		if got := r.readIn("a"); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestAgentsSidebarMerge(t *testing.T) {
	n := func(v int) *int { return &v }
	count, note := sbScreenMerge([]sbScreenRuntime{
		{tool: "Agent Substrate", scope: "cluster-wide", count: &sbScreenCount{n: n(3)}},
		{tool: "Agent Sandbox", scope: "namespace payments", note: "Counts for namespace payments", count: &sbScreenCount{n: n(7), lower: true}},
	})
	if p := count.pill(); p.label != "≥10" || p.title != "Attention items — Substrate: 3 · cluster-wide · Sandbox: ≥7 · namespace payments" {
		t.Errorf("%+v", p)
	}
	if note != "Agent Sandbox: Counts for namespace payments · Agent Substrate: cluster-wide" {
		t.Error(note)
	}
	count, _ = sbScreenMerge([]sbScreenRuntime{{tool: "Agent Sandbox", count: &sbScreenCount{n: n(0)}}, {tool: "kagent"}})
	if p := count.pill(); p.label != "–" {
		t.Errorf("an unread runtime counts as none: %+v", p)
	}
}

func TestAgentsSidebarSubstrateCounts(t *testing.T) {
	total, screens := sbScreenSubstrateCounts(substrateWorkspace{Coverage: substrateCoverage{Pools: integration.KindCoverage{State: integration.KindCoverageFull}}})
	if total.pill().label != "–" || !strings.Contains(screens["actors"].title, "not connected to Substrate’s API") {
		t.Errorf("%+v %+v", total, screens["actors"])
	}
	full := substrateapi.Coverage{State: "full"}
	w := substrateWorkspace{APITier: substrateapi.APITier{State: "connected"}, Coverage: substrateCoverage{
		SnapshotCoverage: &substrateapi.SnapshotCoverage{Actors: full, Templates: full, Workers: full}, Pools: integration.KindCoverage{State: integration.KindCoverageFull}}}
	w.Summary.Templates = &struct {
		Total          int  `json:"total"`
		GoldenFailed   int  `json:"goldenFailed"`
		AttentionCount int  `json:"attentionCount"`
		NoMatchingPool *int `json:"noMatchingPool,omitempty"`
	}{NoMatchingPool: new(int)}
	w.NeedsAttention = []substrate.Attention{{ID: "a", Rule: "poolShort", Severity: "alert", Subject: substrate.Subject{Kind: "WorkerPool", Namespace: "x", Name: "p"}},
		{ID: "b", Rule: "poolFull", Severity: "warning", Subject: substrate.Subject{Kind: "WorkerPool", Namespace: "x", Name: "p"}}, {ID: "c", Rule: "workerDraining", Severity: "info"}}
	total, screens = sbScreenSubstrateCounts(w)
	if total.pill().label != "2" || screens["pools"].pill().label != "1" || screens["workers"].pill().label != "" {
		t.Errorf("%+v %+v", total, screens["pools"])
	}
}

func TestAgentsSidebarRow(t *testing.T) {
	h := sbScreenHarness(t, sandboxTabSandboxes, nil)
	h.sbSays("sidebar", "Agents", "Overview", "Claims", "Warm pools", "OTHER KINDS (1)")
	count, _ := sbScreenMerge(h.app.sbScreenRuntimes())
	if p := count.pill(); p.label == "" || !strings.Contains(p.title, "need attention. Scope: all namespaces.") {
		t.Errorf("count %+v", p)
	}
	h.click("Sandbox Warm pools")
	if h.app.sandbox.tab != sandboxTabWarmPools {
		t.Errorf("tab %d", h.app.sandbox.tab)
	}
	h.app.setKind(pageHome)
	h.settle()
	if _, kinds := h.app.sbScreenFiltered(h.app.sbScreenRuntimes(), "template"); len(kinds) != 1 || kinds[0].Kind != "SandboxTemplate" {
		t.Errorf("filtered %+v", kinds)
	}
	if h.app.sbScreenAgentsShown("postgres") {
		t.Error("an unrelated filter keeps the Agents row")
	}
}
