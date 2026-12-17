package nativeui

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

const (
	testHub  = "https://app.test.example"
	testUTM  = "utm_source=radar-oss&utm_medium=app&utm_campaign=cloud-modal"
	testCard = "driver-blocked-card-browser-link"
)

func attempted(edit func(*cloudAttempted)) *cloudAttempted {
	a := &cloudAttempted{Mode: "fresh", Namespace: "radar", Release: "radar", Stage: "preflight"}
	if edit != nil {
		edit(a)
	}
	return a
}

func TestCloudSignupURLCarriesOnlyPlainOutcomes(t *testing.T) {
	base := testHub + "/signup?" + testUTM + "&utm_content=link"
	if got := cloudSignupURL(testHub, "link", nil); got != base {
		t.Errorf("got %s", got)
	}
	if got := cloudSignupURL(testHub, "link", &cloudHandoff{outcome: "hub_connect_request_failed"}); got != base+"&radar_outcome=hub_connect_request_failed" {
		t.Errorf("got %s", got)
	}
	for _, bad := range []string{"connect failed: dial tcp 10.0.0.1", "Prod-East", "", strings.Repeat("a", 41), "x&y=1"} {
		if got := cloudSignupURL(testHub, "link", &cloudHandoff{outcome: bad}); got != base {
			t.Errorf("%q was forwarded: %s", bad, got)
		}
	}
}

func TestCloudExitLinksAnInstallOnlyForAnEstablishedTarget(t *testing.T) {
	exit := func(reason, cluster string, a *cloudAttempted) cloudExit {
		return cloudExitFor(testHub, testCard, handoffForBlocked(&cloudBlocked{Reason: reason, Attempted: a}), cluster)
	}
	adopt := exit("preflight", "prod-east", attempted(func(a *cloudAttempted) { a.Mode, a.Namespace, a.Release = "adopt", "monitoring", "radar-prod" }))
	want := testHub + "/install?name=prod-east&existing=1&ns=monitoring&release=radar-prod&method=helm&" + testUTM + "&utm_content=" + testCard + "&radar_outcome=blocked_preflight_checks_failed"
	if adopt.href != want || adopt.label != "Get the install command" {
		t.Errorf("adopt: %+v", adopt)
	}
	if e := exit("preflight", "", attempted(nil)); !e.install || !strings.Contains(e.href, "/install?method=helm&") {
		t.Errorf("fresh: %+v", e)
	}
	for method, label := range map[string]string{"argocd": "Get the Argo CD values patch", "flux": "Get the Flux values patch"} {
		if e := exit("gitops", "", attempted(func(a *cloudAttempted) { a.Mode, a.Method = "gitops", method })); e.label != label || !strings.Contains(e.href, "&method="+method+"&") {
			t.Errorf("%s: %+v", method, e)
		}
	}
	for name, e := range map[string]cloudExit{
		"a partial scan":        exit("preflight", "", attempted(func(a *cloudAttempted) { a.PartialScan = true })),
		"no target":             exit("preflight", "", nil),
		"an unknown controller": exit("gitops", "", attempted(func(a *cloudAttempted) { a.Mode = "gitops" })),
		"an unsupported plan":   exit("unsupported", "", attempted(func(a *cloudAttempted) { a.Mode = "adopt" })),
	} {
		if e.install || e.label != "Open Radar Cloud" || !strings.Contains(e.href, "/signup?") {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func TestHandoffForPrepareError(t *testing.T) {
	for want, err := range map[string]error{
		"radar_not_connected_to_cluster": &APIError{Status: 503, Message: "down"},
		"cluster_inspect_failed":         &APIError{Status: 500, Message: "nope"},
		"cluster_inspect_request_error":  errors.New("unexpected token"),
	} {
		if h := handoffForPrepareError(err); h.outcome != want || !h.retryable || h.detail != err.Error() {
			t.Errorf("%v: %+v", err, h)
		}
	}
}

func TestCloudAdminNote(t *testing.T) {
	const refusal = `inspect Helm release "radar" in namespace "radar": failed to inspect existing release: query: secrets is forbidden: User "u" cannot list resource "secrets"`
	b := &cloudBlocked{Reason: "preflight", Cause: "permissions", Identity: "sa:limited", Blocking: []string{refusal},
		Attempted: attempted(func(a *cloudAttempted) { a.Stage, a.ReleaseUnread = "inspect", true })}
	note := cloudAdminNote(b, cloudExitFor(testHub, testCard, handoffForBlocked(b), "prod-east"), "prod-east")
	for _, want := range []string{
		"Request to connect cluster prod-east to Radar Cloud\n",
		"the identity in use (sa:limited) doesn't have the permissions to install it. Nothing in the cluster was changed. Could someone with cluster access connect it?",
		"pick Helm / Argo CD / Flux):\n" + testHub + "/install?name=prod-east&method=helm&via=admin_handoff\n",
		"Details: No Radar install was found in the cluster; the check stopped while reading Helm's release records.",
		`inspect Helm release "radar" in namespace "radar" — User "u" cannot list resource "secrets".`,
		"Please confirm nothing is already installed before a fresh install.",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("no %q in\n%s", want, note)
		}
	}
	if strings.Contains(note, "utm_") || strings.Contains(note, "radar_outcome") {
		t.Errorf("the note's link carries attribution:\n%s", note)
	}
	b = &cloudBlocked{Reason: "unsupported", Message: "Multiple Radar installations were found.  Pick one."}
	note = cloudAdminNote(b, cloudExitFor(testHub, testCard, handoffForBlocked(b), ""), "")
	for _, want := range []string{"cluster this cluster to", "Radar reported: Multiple Radar installations were found. Pick one. Nothing", "Open Radar Cloud:\n" + testHub + "/signup?via=admin_handoff\n"} {
		if !strings.Contains(note, want) {
			t.Errorf("no %q in\n%s", want, note)
		}
	}
}

func TestCloudFailureNote(t *testing.T) {
	note := cloudFailureNote(&cloudFailure{Kind: "helm_provision_failed", Message: "helm install failed: timed out", Guidance: &cloudGuidance{
		Summary: "The Hub cluster exists.", Lines: []string{"No rollback to verify."}, Inspect: []string{"helm status radar"}, ClusterURL: testHub + "/c/abc?utm_source=x",
	}}, "prod-east")
	for _, want := range []string{
		"the Helm install of Radar failed. helm install failed: timed out Could someone",
		":\n" + testHub + "/c/abc?via=admin_handoff\n",
		"Details: The Hub cluster exists. No rollback to verify.",
		"To inspect:\n  helm status radar",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("no %q in\n%s", want, note)
		}
	}
	if (&cloudFailure{Kind: "approval_rejected_in_browser"}).needsAdmin() {
		t.Error("a rejected approval was handed to an admin")
	}
}

// cloudHarness is a window that can connect its cluster. Links that would
// open are in *opened.
func cloudHarness(t *testing.T) (h *harness, opened *[]string) {
	h = newHarness(t)
	opened = new([]string)
	h.app.OpenURL = func(u string) error { *opened = append(*opened, u); return nil }
	h.route("/api/cloud/install/status", map[string]any{"state": "idle"})
	h.route("/api/cloud/install/discover", map[string]any{"connected": []any{}})
	h.route("/api/capabilities", map[string]any{"cloudConnect": map[string]any{"lane": "driver", "appUrl": testHub, "apiUrl": "https://api.test.example"}})
	h.api.answers = map[string]func(string) (int, any){}
	h.app.refreshCluster()
	h.settle()
	return h, opened
}

func TestCloudButtonNeedsAnOffer(t *testing.T) {
	h := newHarness(t)
	h.app.OpenURL = func(string) error { return nil }
	h.settle()
	if _, ok := h.tt.Find("Radar Cloud"); ok {
		t.Error("offered where the server offers nothing")
	}
}

func TestCloudDialogStatesTheHubsTermsAndTagsItsLinks(t *testing.T) {
	h, opened := cloudHarness(t)
	var asked []string
	h.app.FetchURL = func(_ context.Context, u string) ([]byte, error) {
		asked = append(asked, u)
		return []byte(`{"assurances":["Five clusters free"],"freeTier":"free for 5 clusters"}`), nil
	}
	if len(asked) != 0 {
		t.Fatal("the Hub was asked before the dialog opened")
	}
	h.click("Radar Cloud")
	h.settle()
	h.wantTexts("the pitch", "Close the laptop. Radar keeps watching.", "Connect this cluster…", "Five clusters free", "Maybe later")
	h.wantNoTexts("the pitch", "3 clusters free, no card required")
	if len(asked) != 1 || asked[0] != "https://api.test.example/api/connect/info?lane=driver&mode=local" {
		t.Errorf("asked %v", asked)
	}
	if !h.app.nudge.saved.CloudSeen {
		t.Error("the dot stays")
	}
	h.click("Run Radar Cloud yourself")
	h.tt.Frame()
	h.wantTexts("the steps", "Generate your install command")
	// The first step has the same words.
	b, ok := h.tt.AccessByRole(ui.RoleButton, "Create your Radar Cloud account")
	if !ok {
		t.Fatal("no way to sign up")
	}
	h.tt.ClickAt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
	h.tt.Frame()
	if len(*opened) != 1 || (*opened)[0] != testHub+"/signup?"+testUTM+"&utm_content=self-managed-signup&intent=self-hosting" {
		t.Errorf("opened %v", *opened)
	}
	h.app.cloud.open = false
	h.app.openCloud("oss-poll", cloudPitch)
	u, err := url.Parse(h.app.cloud.tag(testHub + "/signup?" + testUTM))
	if err != nil || u.Query().Get("utm_term") != "oss-poll" || u.Query().Get("utm_campaign") != "oss-poll" {
		t.Errorf("the poll's link: %v %v", u, err)
	}
}

func TestCloudDialogRefusesNothingItAlreadyFound(t *testing.T) {
	h, opened := cloudHarness(t)
	h.route("/api/cloud/install/discover", map[string]any{"connected": []any{map[string]any{"namespace": "radar", "deployment": "radar", "release": "radar", "clusterUrl": testHub + "/c/1"}}})
	h.click("Radar Cloud")
	h.settle()
	h.wantNoTexts("the footer", "Connect this cluster…", "Run Radar Cloud yourself")
	h.click("Open in Radar Cloud")
	h.tt.Frame()
	if len(*opened) != 1 || (*opened)[0] != testHub+"/c/1" {
		t.Errorf("opened %v", *opened)
	}
}

func TestCloudFlowFromPlanToConnected(t *testing.T) {
	h, opened := cloudHarness(t)
	plan := map[string]any{"mode": "adopt", "contextName": "kind-demo", "namespace": "radar", "release": "radar", "defaultClusterName": "demo",
		"targetChartVersion": "1.9.0", "targetAppVersion": "1.9.0", "currentChartVersion": "1.8.0", "currentRevision": 4, "uncertainty": "Only one namespace was read."}
	ready := map[string]any{"flowId": "f1", "state": "ready", "plan": plan}
	h.api.answers["POST /api/cloud/install/prepare"] = func(string) (int, any) { return 200, ready }
	waiting := map[string]any{"flowId": "f1", "state": "awaiting_approval", "plan": plan, "clusterName": "demo", "connectUrl": testHub + "/connect?code=1"}
	h.api.answers["POST /api/cloud/install/start"] = func(string) (int, any) { return 200, waiting }
	h.click("Radar Cloud")
	h.settle()
	h.click("Connect this cluster…")
	h.settle()
	h.route("/api/cloud/install/status", ready)
	h.wantTexts("the plan", "Adopt and connect this cluster", "1.8.0 → 1.9.0")
	h.click("Continue in browser")
	h.settle()
	if n := len(h.postsOf("/api/cloud/install/start")); n != 0 {
		t.Fatal("started without both consents")
	}
	h.click("Upgrade and connect the existing Radar installation. Sign-in and final approval happen in the browser before anything changes.")
	h.click("Only one namespace was read. Continue with this target anyway.")
	h.tt.Frame()
	h.route("/api/cloud/install/status", waiting)
	h.app.cloud.statusGen++ // a read on its way must not bring this state early
	h.click("Continue in browser")
	h.settle()
	w := h.postsOf("/api/cloud/install/start")
	if len(w) != 1 {
		t.Fatalf("%d starts", len(w))
	}
	for _, want := range []string{`"flowId":"f1"`, `"clusterName":"demo"`, `"acceptAdoption":true`, `"acknowledgeIncompleteDiscovery":true`, `"acknowledgeSharedListener":false`} {
		if !strings.Contains(w[0].body, want) {
			t.Errorf("no %s in %s", want, w[0].body)
		}
	}
	if len(*opened) != 1 || (*opened)[0] != testHub+"/connect?code=1" {
		t.Errorf("opened %v", *opened)
	}
	h.wantTexts("the wait", "Waiting for browser approval", "Open again", "Cancel connection")

	h.route("/api/cloud/install/status", map[string]any{"flowId": "f1", "state": "connected", "clusterName": "demo",
		"connected": map[string]any{"clusterUrl": testHub + "/c/1", "trackCommand": "kubectl rollout status"}})
	h.until("the connection", func() bool { return h.app.cloud.status.State == "connected" })
	h.tt.Frame()
	h.wantTexts("the end", "demo is connected to Radar Cloud")
	h.api.answers["POST /api/cloud/install/dismiss"] = func(string) (int, any) { return 410, map[string]any{"error": "gone"} }
	h.click("Done")
	h.settle()
	h.wantTexts("back at the pitch", "Close the laptop. Radar keeps watching.")
}

func TestCloudBlockedAndFailedPrepare(t *testing.T) {
	h, opened := cloudHarness(t)
	h.api.answers["POST /api/cloud/install/prepare"] = func(string) (int, any) {
		return 200, map[string]any{"state": "blocked", "blocked": map[string]any{"reason": "preflight", "cause": "permissions", "blocking": []string{"create Namespace: forbidden"},
			"attempted": map[string]any{"mode": "fresh", "namespace": "radar", "release": "radar", "stage": "preflight"}}}
	}
	h.click("Radar Cloud")
	h.settle()
	h.click("Connect this cluster…")
	h.settle()
	h.wantTexts("the refusal", "Your Kubernetes identity can’t do this install", "create Namespace: forbidden.", "WHAT TO DO")
	h.click("Copy for a cluster admin")
	h.tt.Frame()
	if !strings.HasPrefix(h.tt.Clipboard(), "Request to connect cluster kind-demo to Radar Cloud") {
		t.Errorf("copied %q", h.tt.Clipboard())
	}
	h.click("Get the install command")
	if len(*opened) != 1 || !strings.Contains((*opened)[0], "/install?name=kind-demo&method=helm&") {
		t.Errorf("opened %v", *opened)
	}
	h.click("Back")
	h.tt.Frame()
	h.wantTexts("the pitch", "Connect this cluster…")

	h.api.answers["POST /api/cloud/install/prepare"] = func(string) (int, any) { return 500, map[string]any{"error": "no helm"} }
	h.click("Connect this cluster…")
	h.settle()
	h.wantTexts("the failure", "Try again", "Radar couldn’t inspect this cluster: no helm")

	// What happened is about that cluster only.
	h.app.context = "other"
	h.tt.Frame()
	h.wantNoTexts("another cluster", "Try again")
}
