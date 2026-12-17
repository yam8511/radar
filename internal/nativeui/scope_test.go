package nativeui

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// scopeHarness is a window that has read what namespaces may be picked.
func scopeHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.app.loadScope(false)
	h.settle()
	return h
}

func (h *harness) setConnection(v map[string]any) {
	out := map[string]any{"state": "connected", "context": "kind-demo", "connectionId": "conn-1"}
	maps.Copy(out, v)
	h.route("/api/connection", out)
}

func (h *harness) connect(v map[string]any) {
	h.setConnection(v)
	h.app.refreshConnection()
	h.settle()
}

func (h *harness) postsOf(path string) []recordedWrite {
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	var out []recordedWrite
	for _, w := range h.api.writes {
		if w.method == http.MethodPost && w.path == path {
			out = append(out, w)
		}
	}
	return out
}

func (h *harness) wantNoTexts(what string, texts ...string) {
	h.t.Helper()
	for _, s := range texts {
		if h.tt.HasText(s) {
			h.t.Errorf("%s shows %q", what, s)
		}
	}
}

func TestNamespaceMenuPicksSeveralAndOne(t *testing.T) {
	h := scopeHarness(t)
	h.tt.Key(0, ui.KeyN)
	h.settle()
	h.wantTexts("the menu", "default", "kube-system", "Clear all", "Select all", "Done")
	h.click("kube-system")
	h.wantTexts("the footer", "1 selected")
	h.click("Select all")
	h.wantTexts("the footer", "2 selected", "Clear 2 visible")
	if len(h.postsOf("/api/cluster/namespace")) != 0 {
		t.Fatal("the choice was sent before the menu closed")
	}
	h.click("Done")
	if got := h.app.ns.picks; !slices.Equal(got, []string{"default", "kube-system"}) {
		t.Fatalf("picks %v", got)
	}
	h.wantTexts("the header", "2 namespaces")

	h.click("Switch active namespaces")
	h.click("Show only kube-system")
	if got := h.app.ns.picks; !slices.Equal(got, []string{"kube-system"}) {
		t.Fatalf("picks %v after Only", got)
	}
	h.click("Switch active namespaces")
	h.click("Clear namespace selection")
	if len(h.app.ns.picks) != 0 {
		t.Fatalf("picks %v after clearing", h.app.ns.picks)
	}
	if n := len(h.postsOf("/api/cluster/namespace")); n != 3 {
		t.Errorf("%d saves, want 3", n)
	}
	h.click("Switch active namespaces")
	h.click("Done")
	if n := len(h.postsOf("/api/cluster/namespace")); n != 3 {
		t.Error("closing without a change saved again")
	}
}

func TestNamespaceMenuIsOffWhereTheFilterDoesNotReach(t *testing.T) {
	h := scopeHarness(t)
	for _, page := range []string{pageUpgrade, pageCapacity, pageVelero, pageSubstrate, pageCost} {
		h.app.page = page
		h.tt.Frame()
		h.app.openNamespaceMenu()
		if h.app.nsMenu.open || h.app.namespaceTip() == "" {
			t.Errorf("%s lets namespaces be picked", page)
		}
	}
}

func TestAnotherClientsPickDoesNotMoveTheWindow(t *testing.T) {
	h := scopeHarness(t)
	h.app.setNamespaces([]string{"default"})
	h.settle()
	h.api.mu.Lock()
	h.api.nsPicks = []string{"kube-system"}
	h.api.mu.Unlock()
	h.app.loadScope(false)
	h.settle()
	if got := h.app.ns.picks; !slices.Equal(got, []string{"default"}) {
		t.Errorf("picks %v", got)
	}
}

func TestScopedCacheOffersOneNamespace(t *testing.T) {
	h := newHarness(t)
	h.route("/api/cluster/namespace-scope", map[string]any{"actives": []string{"default"}, "context": "kind-demo", "cacheScoped": true,
		"namespaceRescope": true, "cacheScopeNamespace": "default", "accessibleNamespaces": []string{"default", "kube-system"}, "authoritative": true})
	h.app.loadScope(false)
	h.settle()
	h.click("Switch active namespaces")
	h.wantNoTexts("a one-namespace menu", "Clear all", "Select all")
	h.click("kube-system")
	if got := h.app.nsMenu.picked(); !slices.Equal(got, []string{"kube-system"}) {
		t.Errorf("draft %v", got)
	}
}

func TestPartialCollectionIsNamed(t *testing.T) {
	h := newHarness(t)
	h.route("/api/cluster/namespace-scope", map[string]any{"context": "kind-demo", "accessibleNamespaces": []string{"default", "kube-system"}, "authoritative": true,
		"collection": map[string]any{"groups": []any{map[string]any{
			"kinds":      []any{map[string]any{"kind": "Secret"}},
			"namespaces": map[string]any{"count": 1, "names": []string{"default"}}}}}})
	h.app.loadScope(false)
	h.settle()
	h.click("Partial: where Radar collects some kinds")
	h.wantTexts("the panel", "Secrets in default")
	h.app.ns.picks = []string{"default"}
	h.tt.Frame()
	h.wantNoTexts("a view the limit does not reach", "Partial")
}

func TestContextMenuSearchesAndSwitches(t *testing.T) {
	h := scopeHarness(t)
	h.route("/api/contexts", []map[string]any{
		{"name": "kind-demo", "isCurrent": true, "source": "a.yaml"},
		{"name": "gke_proj_europe-west1-b_blue", "source": "b.yaml"},
		{"name": "arn:aws:eks:eu-west-1:123456789012:cluster/green", "source": "b.yaml"},
	})
	h.app.refreshCluster()
	h.settle()
	h.tt.Key(0, ui.KeyC)
	h.settle()
	h.wantTexts("the menu", "GKE · proj", "EKS · 123456789012", "Other", "blue", "green", "b.yaml")
	h.tt.Type("gree")
	h.settle()
	h.wantTexts("the search", "1 of 3 clusters")
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if len(h.api.switched) != 1 || !strings.HasSuffix(h.api.switched[0], "green") {
		t.Errorf("switched %v", h.api.switched)
	}
}

func TestSwitchAsksBeforeEndingSessions(t *testing.T) {
	h := scopeHarness(t)
	h.route("/api/sessions", map[string]any{"portForwards": 1, "execSessions": 2})
	h.app.switchContext("prod")
	h.settle()
	h.wantTexts("the dialog", "Active Sessions", "1 port forward", "2 terminal sessions")
	h.click("Cancel")
	if len(h.api.switched) != 0 || h.app.sw.confirm != "" {
		t.Fatal("cancelling still switched")
	}
	h.app.switchContext("prod")
	h.settle()
	h.click("Switch Anyway")
	if len(h.api.switched) != 1 {
		t.Fatalf("switched %v", h.api.switched)
	}
}

func switchOp(phase string, more map[string]any) map[string]any {
	op := map[string]any{"id": "op-1", "target": "prod", "phase": phase, "startedAt": time.Now().Format(time.RFC3339)}
	maps.Copy(op, more)
	return op
}

func TestTrackedSwitchMovesTheWindowWhenDone(t *testing.T) {
	h := scopeHarness(t)
	h.app.setNamespaces([]string{"default"})
	h.settle()
	openWeb1(t, h)
	h.api.answers = map[string]func(string) (int, any){"POST /api/contexts/prod": func(string) (int, any) {
		return http.StatusAccepted, switchOp("preflight", nil)
	}}
	h.setConnection(map[string]any{"contextSwitch": switchOp("preflight", map[string]any{"preflightTimeoutSeconds": 7.5})})
	h.app.switchContext("prod")
	h.settle()
	h.wantTexts("the progress", "Switching context", "Cancel switch")
	if h.app.context != "kind-demo" || h.app.detail == nil {
		t.Error("the window left the cluster before the switch did")
	}

	h.connect(map[string]any{"state": "connecting", "context": "prod", "contextSwitch": switchOp("switching", map[string]any{"canStop": true})})
	h.wantTexts("the second phase", "Stop switch", "Hide progress")
	h.click("Hide progress")
	h.wantTexts("the hidden progress", "Switching to prod…")

	// The new cluster answers before the operation ends.
	h.connect(map[string]any{"context": "prod", "connectionId": "conn-2", "contextSwitch": switchOp("switching", nil)})
	before := h.api.listHits[""]
	h.route("/api/cluster/namespace-scope", map[string]any{"context": "prod", "accessibleNamespaces": []string{"shop"}, "authoritative": true})
	h.connect(map[string]any{"context": "prod", "connectionId": "conn-2", "contextSwitch": switchOp("completed", nil)})
	if h.app.switching() || h.app.context != "prod" || h.app.detail != nil || len(h.app.ns.picks) != 0 {
		t.Errorf("switching %v context %q detail %v picks %v", h.app.switching(), h.app.context, h.app.detail != nil, h.app.ns.picks)
	}
	if h.api.listHits[""] == before {
		t.Error("the list was not read on the new cluster")
	}
}

func TestRefusedSwitchKeepsTheClusterAndSaysWhy(t *testing.T) {
	h := scopeHarness(t)
	h.api.answers = map[string]func(string) (int, any){"POST /api/contexts/prod": func(string) (int, any) {
		return http.StatusAccepted, switchOp("preflight", nil)
	}}
	h.setConnection(map[string]any{"contextSwitch": switchOp("failed", map[string]any{"error": "no route to host", "errorType": "network"})})
	h.app.switchContext("prod")
	h.settle()
	h.wantTexts("the screen", "Couldn't switch to", "Network Unreachable", "· You're still on kind-demo", "Retry Connection")
	h.click("Back to kind-demo")
	h.wantTexts("the list", "web-1")
}

func TestDisconnectedScreenHelpsAndReconnects(t *testing.T) {
	h := scopeHarness(t)
	h.api.localShell = true
	h.app.refreshCluster()
	h.settle()
	h.connect(map[string]any{"state": "disconnected", "error": "token expired", "errorType": "auth", "context": "arn:aws:eks:eu-west-1:1:cluster/green"})
	h.wantTexts("the screen", "EKS Authentication Failed", "aws sso login", "aws eks update-kubeconfig --name green --region eu-west-1", "Authenticate in terminal", "Disconnected", "Back to kind-demo")
	h.wantNoTexts("a lost connection", "web-1")
	if h.app.retry.armed {
		t.Error("credentials are retried from here too")
	}

	h.connect(map[string]any{"state": "disconnected", "error": "dial tcp: no route", "errorType": "network", "connectionId": ""})
	if !h.app.retry.armed {
		t.Error("a lost network is not retried")
	}
	before := h.api.listHits[""]
	h.setConnection(map[string]any{"connectionId": "conn-2"})
	h.click("Retry Connection")
	h.wantTexts("the list", "web-1")
	if n := len(h.postsOf("/api/connection/retry")); n != 1 || h.api.listHits[""] == before {
		t.Errorf("%d retries, %d list reads before and after", n, before)
	}
	if h.app.retry.armed {
		t.Error("a retry is still planned once connected")
	}
}

func TestFailedRetryKeepsTheErrorAndBacksOff(t *testing.T) {
	h := scopeHarness(t)
	h.connect(map[string]any{"state": "disconnected", "error": "no route", "errorType": "network"})
	h.api.answers = map[string]func(string) (int, any){"POST /api/connection/retry": func(string) (int, any) {
		return http.StatusServiceUnavailable, map[string]any{"error": "still no route", "errorType": "network"}
	}}
	h.app.stopRetrying()
	h.app.autoRetry()
	h.tt.Frame()
	h.wantTexts("an automatic attempt", "Network Unreachable", "Connecting...")
	h.settle()
	if h.app.retry.delay != 2*retryFirst || !h.app.retry.armed {
		t.Errorf("delay %v armed %v", h.app.retry.delay, h.app.retry.armed)
	}
}

func TestFirstSyncOpensKindsAsTheyArrive(t *testing.T) {
	h := scopeHarness(t)
	h.app.page = pageHome
	h.connect(map[string]any{"state": "connecting", "syncStatus": map[string]any{"criticalTotal": 2, "criticalSynced": 1, "deferredTotal": 1,
		"kinds": []any{map[string]any{"kind": "Pod", "key": "pods", "synced": true}, map[string]any{"kind": "Secret", "key": "secrets"}, map[string]any{"kind": "Event", "key": "events", "failed": true}}}})
	h.wantTexts("the panel", "Loading cluster data", "Event — failed", "Loading cluster data — 1 of 3 ready")
	h.click("Open Pod")
	h.wantTexts("the list", "web-1")
}

func TestUnreachableServerIsSaid(t *testing.T) {
	h := scopeHarness(t)
	h.connect(map[string]any{"apiUnreachableSince": time.Now().Format(time.RFC3339)})
	h.wantTexts("the window", "API server unreachable", "web-1")
	before := h.api.listHits[""]
	h.connect(nil)
	if h.api.listHits[""] == before {
		t.Error("nothing was read again once the server answered")
	}
}

func TestLateConnectionAnswersAreDropped(t *testing.T) {
	h := scopeHarness(t)
	h.app.connSeq += 2
	h.app.connApplied = h.app.connSeq + 5
	h.connect(map[string]any{"state": "disconnected"})
	if h.app.conn.State != "connected" {
		t.Error("an older answer replaced a newer one")
	}
}

func TestConnectionHelpNeverBuildsUnsafeCommands(t *testing.T) {
	for _, name := range []string{"evil; rm -rf ~", "$(touch x)", "gke_proj_us-east1-b_`id`", "arn:aws:eks:us-east-1:1:cluster/a;b", "-flag"} {
		for _, typ := range []string{"auth", "auth-rejected", "auth-plugin-stuck", "timeout", "network", "tls", "rbac", "config", ""} {
			h := helpFor(typ, name, "prof; x", true, true)
			if h.title == "" || len(h.hints) == 0 {
				t.Errorf("%s has no help", typ)
			}
			for _, f := range []*commandHint{h.fix, h.fallback} {
				if f != nil && strings.ContainsAny(f.command, ";`$") {
					t.Errorf("%s for %q offers %q", typ, name, f.command)
				}
			}
		}
	}
	if f := helpFor("auth", "gke_proj_us-east1-b_blue", "", true, true).fallback; f == nil || !strings.Contains(f.command, "--zone us-east1-b --project proj") {
		t.Errorf("GKE credentials %+v", f)
	}
}

func TestSmallTexts(t *testing.T) {
	now := time.Date(2026, 10, 30, 15, 0, 0, 0, time.Local)
	for at, want := range map[time.Time]string{now.Add(-58 * time.Minute): "14:02", now.Add(-24*time.Hour - 58*time.Minute): "Oct 29, 14:02"} {
		if got := outageSince(at.Format(time.RFC3339), now); got != want {
			t.Errorf("since %q, want %q", got, want)
		}
	}
	if got := elapsedText(130 * time.Second); got != "2m 10s" {
		t.Errorf("elapsed %q", got)
	}
	if got := listNames([]string{"a", "b", "c", "d", "e"}, "kind"); got != "a, b, c and 2 more kinds" {
		t.Errorf("names %q", got)
	}
}

func TestSignInRunsInATerminal(t *testing.T) {
	h, s := dockHarness(t)
	h.api.localShell = true
	h.app.refreshCluster()
	h.settle()
	s.first = func(*http.Request) []terminalMessage { return []terminalMessage{{Type: "output", Data: "$ "}} }
	h.connect(map[string]any{"state": "disconnected", "error": "expired", "errorType": "auth", "context": "gke_proj_us-east1-b_blue"})
	h.click("Authenticate in terminal")
	h.until("the command", func() bool { return strings.Contains(s.typed(), "gcloud auth login\r") })
	h.wantTexts("the screen above the terminal", "GKE Authentication Failed")
}

func TestScopeAnswerDecodes(t *testing.T) {
	var s NamespaceScope
	if err := json.Unmarshal([]byte(`{"accessChecked":true,"accessibleNamespaces":["a"]}`), &s); err != nil {
		t.Fatal(err)
	}
	if got := s.prune([]string{"a", "gone"}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("pruned to %v", got)
	}
	s = NamespaceScope{AccessibleNamespaces: []string{"a"}}
	if got := s.prune([]string{"b"}); !slices.Equal(got, []string{"b"}) {
		t.Errorf("a best-effort list dropped a pick: %v", got)
	}
}
