package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/readreason"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const sbNS = "radar-agents-live"

// sbFixtureObject builds an Agent Sandbox object as the controller writes it:
// conditions with their transition times, aged from now.
func sbFixtureObject(now time.Time, group, kind, name string, age time.Duration, spec map[string]any, conds ...map[string]any) *unstructured.Unstructured {
	o := map[string]any{
		"apiVersion": group + "/v1beta1", "kind": kind,
		"metadata": map[string]any{"name": name, "namespace": sbNS, "generation": int64(1), "creationTimestamp": now.Add(-age).Format(time.RFC3339)},
	}
	if spec != nil {
		o["spec"] = spec
	}
	if len(conds) > 0 {
		list := make([]any, len(conds))
		for i := range conds {
			list[i] = conds[i]
		}
		o["status"] = map[string]any{"conditions": list}
	}
	return &unstructured.Unstructured{Object: o}
}

func sbCond(now time.Time, typ, status, reason, message string, age time.Duration) map[string]any {
	return map[string]any{"type": typ, "status": status, "reason": reason, "message": message,
		"lastTransitionTime": now.Add(-age).Format(time.RFC3339), "observedGeneration": int64(1)}
}

func sbObjects(items ...*unstructured.Unstructured) agentsandbox.Objects {
	return agentsandbox.Objects{Items: items, Read: func(string) bool { return true }, Usable: true, Complete: true}
}

// sandboxFixture is pkg/agentsandbox's live namespace: a bad image, a failed
// Pod, a refused suspension, a claim naming a missing pool, and a warm pool
// whose members cannot schedule. state "controllerDown" scales the
// controller to zero; "sandboxesDenied" leaves Sandboxes unread.
func sandboxFixture(state string) sandboxWorkspace {
	in, cov := sandboxFixtureInput(state)
	return sandboxWorkspace{Context: "test", Installed: true, Namespaces: []string{}, Coverage: cov, Summary: agentsandbox.Summarize(in)}
}

func sandboxFixtureInput(state string) (agentsandbox.Input, map[string]integration.KindCoverage) {
	now := time.Now()
	h := time.Hour
	notSuspended := sbCond(now, "Suspended", "False", "NotSuspended", "Sandbox is not suspended", 42*h)
	unschedulable := "0/4 nodes are available: 4 Too many pods. no new claims to deallocate, preemption: 0/4 nodes are available: 4 No preemption victims found for incoming pod."
	sb := func(name string, age time.Duration, spec map[string]any, conds ...map[string]any) *unstructured.Unstructured {
		return sbFixtureObject(now, agentsandbox.Group, "Sandbox", name, age, spec, conds...)
	}
	member := func(name string, age time.Duration) *unstructured.Unstructured {
		u := sb(name, age, nil, sbCond(now, "PodScheduled", "False", "Unschedulable", unschedulable, age),
			sbCond(now, "Ready", "False", "DependenciesNotReady", "Pod exists with phase: Pending", age))
		u.Object["metadata"].(map[string]any)["ownerReferences"] = []any{map[string]any{
			"apiVersion": agentsandbox.ExtensionsGroup + "/v1beta1", "kind": "SandboxWarmPool", "name": "warm", "controller": true}}
		return u
	}
	sandboxes := sbObjects(
		sb("bad-image", 42*h, nil, notSuspended, sbCond(now, "PodScheduled", "True", "PodScheduled", "", 41*h),
			sbCond(now, "Ready", "False", "DependenciesNotReady", `Pod exists with phase: Pending; container "agent" is waiting: ImagePullBackOff`, 42*h)),
		sb("failed", 42*h, nil, notSuspended, sbCond(now, "Ready", "False", "PodFailed", "Pod failed", 42*h),
			sbCond(now, "Finished", "True", "PodFailed", "Pod failed", 39*h)),
		sb("foreign", 42*h, map[string]any{"operatingMode": "Suspended"},
			sbCond(now, "Suspended", "False", "PodNotOwned", "Refused to delete pod because it is not owned by this sandbox", 42*h),
			sbCond(now, "Ready", "False", "SandboxSuspended", "Sandbox is suspending", 42*h)),
		sb("suspended", 42*h, map[string]any{"operatingMode": "Suspended"},
			sbCond(now, "Suspended", "True", "PodTerminated", "Pod has been terminated. Sandbox is suspended", 42*h),
			sbCond(now, "Ready", "False", "SandboxSuspended", "Sandbox is suspended", 42*h)),
		sb("expired", 42*h, map[string]any{"shutdownTime": now.Add(-2 * h).Format(time.RFC3339)},
			sbCond(now, "Ready", "False", "SandboxExpired", "Sandbox has expired", 2*h)),
		member("warm-4xmkm", 23*h),
		member("warm-nd2zw", 17*h),
	)
	claims := sbObjects(
		sbFixtureObject(now, agentsandbox.ExtensionsGroup, "SandboxClaim", "claim-missing-pool", 42*h, map[string]any{"warmPoolRef": map[string]any{"name": "no-such-pool"}},
			sbCond(now, "Ready", "False", "WarmPoolNotFound", `SandboxWarmPool "no-such-pool" not found`, 42*h)),
	)
	pool := sbFixtureObject(now, agentsandbox.ExtensionsGroup, "SandboxWarmPool", "warm", 42*h, map[string]any{"replicas": int64(2), "sandboxTemplateRef": map[string]any{"name": "tmpl"}})
	pool.Object["status"] = map[string]any{"observedGeneration": int64(1), "replicas": int64(2)}
	one := int32(1)
	ctrl := agentsandbox.ReadController(&appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: &one}, Status: appsv1.DeploymentStatus{ReadyReplicas: 1}})
	cov := map[string]integration.KindCoverage{}
	for _, k := range []string{"sandboxes", "claims", "warmPools", "templates"} {
		cov[k] = integration.KindCoverage{State: integration.KindCoverageFull}
	}
	in := agentsandbox.Input{Now: now, Sandboxes: sandboxes, Claims: claims, WarmPools: sbObjects(pool),
		Templates: sbObjects(sbFixtureObject(now, agentsandbox.ExtensionsGroup, "SandboxTemplate", "tmpl", 48*h, nil)), Controller: ctrl}
	switch state {
	case "controllerDown":
		zero := int32(0)
		in.Controller = agentsandbox.ReadController(&appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: &zero}})
	case "sandboxesDenied":
		in.Sandboxes = agentsandbox.Objects{Read: func(string) bool { return false }}
		in.Controller = agentsandbox.ControllerNotRead(readreason.UserForbidden)
		cov["sandboxes"] = integration.KindCoverage{State: integration.KindCoverageDenied}
	}
	in.Controller.Namespace, in.Controller.Name = "agent-sandbox-system", "agent-sandbox-controller"
	return in, cov
}

func (f *fakeAPI) serveSandbox(w http.ResponseWriter, r *http.Request) {
	if f.sandbox == "" {
		_ = json.NewEncoder(w).Encode(sandboxWorkspace{Coverage: map[string]integration.KindCoverage{}})
		return
	}
	_ = json.NewEncoder(w).Encode(sandboxFixture(f.sandbox))
}

func sandboxHarness(t *testing.T, state string) *harness {
	t.Helper()
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.sandbox = state
	h.api.mu.Unlock()
	h.app.post(h.app.refreshCluster)
	h.settle()
	h.app.showPage(pageSandbox)
	h.settle()
	return h
}

func TestSandboxOverviewNeedsAttention(t *testing.T) {
	h := sandboxHarness(t, "on")
	if !h.app.sandboxInstalled() {
		t.Error("the sidebar hides Agent Sandbox on a cluster that serves it")
	}
	w := h.app.sandbox.ws.data
	rules := map[string]agentsandbox.Rule{}
	for _, a := range w.Attention {
		rules[a.Subject.Kind+"/"+a.Subject.Name] = a.Rule
	}
	for k, want := range map[string]agentsandbox.Rule{
		"Sandbox/failed": agentsandbox.RuleFailed, "Sandbox/foreign": agentsandbox.RuleSuspensionBlocked,
		"SandboxClaim/claim-missing-pool": agentsandbox.RuleCannotBind, "SandboxWarmPool/warm": agentsandbox.RuleReserveBelowTarget,
	} {
		if rules[k] != want {
			t.Errorf("%s: rule %q, want %q (fixture drifted from pkg/agentsandbox)", k, rules[k], want)
		}
	}
	for _, a := range w.Attention {
		if !h.tt.HasText(a.Title) {
			t.Errorf("row %q not shown; texts %q", a.Title, h.tt.Texts())
		}
	}
	if !strings.Contains(h.allText(), "See in Issues →") || strings.Contains(h.allText(), "kubectl get pod foreign") {
		t.Errorf("texts %q", h.tt.Texts())
	}
	for _, a := range w.Attention {
		h.app.sandbox.open["details:"+a.ID] = true
	}
	h.settle()
	h.wantTexts("command", "kubectl get pod foreign -n radar-agents-live -o jsonpath='{.metadata.ownerReferences}'")
	h.wantTexts("overview", "Pod failed", "Running (1/1 ready)",
		"At a glance", "Controller", "Warm reserve", "claim-missing-pool", "no-such-pool", "tmpl")
	// A condition keeps its time when only its reason changes: an upper bound.
	if !strings.Contains(strings.Join(h.tt.Texts(), "\n"), "up to 1d 18h") {
		t.Errorf("no upper-bound age; texts %q", h.tt.Texts())
	}
	// Recent expiries show under Sandboxes.
	if !strings.Contains(strings.Join(h.tt.Texts(), "\n"), "1 sandboxes and claims expired in the last 7 days") {
		t.Errorf("no recent expiry; texts %q", h.tt.Texts())
	}
}

func TestSandboxControllerDownLeadsTheList(t *testing.T) {
	h := sandboxHarness(t, "controllerDown")
	w := h.app.sandbox.ws.data
	if len(w.Attention) == 0 || w.Attention[0].Rule != agentsandbox.RuleControllerNotRunning {
		t.Fatalf("first row %+v", w.Attention)
	}
	h.wantTexts("controller down", w.Attention[0].Title, "Scaled to zero")
}

func TestSandboxDeniedReadsUnknown(t *testing.T) {
	h := sandboxHarness(t, "sandboxesDenied")
	all := strings.Join(h.tt.Texts(), "\n")
	for _, want := range []string{
		"Unknown — no access (missing list sandboxes.agents.x-k8s.io)",
		"Radar couldn’t read all of Agent Sandbox here: Sandboxes (no access — missing list sandboxes.agents.x-k8s.io)",
		"the controller Deployment (no access (missing get deployments in namespace agent-sandbox-system))",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q; texts %q", want, h.tt.Texts())
		}
	}
	if strings.Contains(all, "Nothing needs attention.") {
		t.Errorf("a partial read claims nothing needs attention; texts %q", h.tt.Texts())
	}
}

func TestSandboxNotInstalled(t *testing.T) {
	h := sandboxHarness(t, "")
	h.wantTexts("not installed", "Agent Sandbox is not installed")
	if h.app.sandboxInstalled() {
		t.Error("the sidebar would show Agent Sandbox on a cluster without it")
	}
}

func TestCeilingDuration(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{90 * time.Minute, "1h 30m"}, {61*time.Minute + 10*time.Second, "1h 2m"}, {25*time.Hour + time.Minute, "1d 2h"},
		{40 * time.Second, "40s"}, {2 * time.Hour, "2h"},
	} {
		if got := ceilingDuration(c.d); got != c.want {
			t.Errorf("%v: %q, want %q", c.d, got, c.want)
		}
	}
}
