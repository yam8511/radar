package nativeui

import (
	"net/http"
	"testing"

	"github.com/skyhook-io/radar/internal/server"
)

func TestWhatARolloutCanBeTold(t *testing.T) {
	all := server.RolloutCapabilities{Abort: true, Retry: true, Promote: true, PromoteFull: true, SkipStep: true}
	ro := func(status map[string]any) map[string]any {
		return map[string]any{"metadata": map[string]any{"generation": 4}, "status": status,
			"spec": map[string]any{"strategy": map[string]any{"canary": map[string]any{"steps": []any{map[string]any{"setWeight": 20}, map[string]any{"pause": map[string]any{}}}}}}}
	}
	blocked := func(obj map[string]any) map[string]string {
		out := map[string]string{}
		for _, v := range rolloutVerbs(obj, all) {
			out[v.action] = v.blocked
		}
		return out
	}
	paused := blocked(ro(map[string]any{"phase": "Paused", "currentStepIndex": 1, "observedGeneration": "4"}))
	for _, a := range []string{"promote", "promote-full", "skip-step", "abort"} {
		if why, ok := paused[a]; !ok || why != "" {
			t.Errorf("paused: %s offered %v, blocked %q", a, ok, why)
		}
	}
	aborted := blocked(ro(map[string]any{"phase": "Degraded", "abort": true, "currentStepIndex": 0}))
	if _, ok := aborted["abort"]; ok || aborted["promote"] != "Retry the rollout first" {
		t.Errorf("aborted: %v", aborted)
	}
	done := blocked(ro(map[string]any{"phase": "Healthy", "currentStepIndex": 2, "observedGeneration": "4"}))
	if done["promote-full"] != "Nothing left to promote" || done["abort"] == "" || done["skip-step"] == "" {
		t.Errorf("settled: %v", done)
	}
	// Argo has not read the new spec yet: promoting in full is what lands it.
	if stale := blocked(ro(map[string]any{"phase": "Healthy", "currentStepIndex": 2, "observedGeneration": "3"})); stale["promote-full"] != "" {
		t.Errorf("stale status blocks promote-full: %v", stale)
	}
	if got := rolloutVerbs(ro(nil), server.RolloutCapabilities{}); len(got) != 0 {
		t.Errorf("offered without permission: %v", got)
	}
}

func TestPromotingFullyAsksFirst(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/rollouts/default/web", map[string]any{"resource": map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Rollout",
		"metadata": map[string]any{"name": "web", "namespace": "default", "uid": "r1", "resourceVersion": "9"}, "spec": map[string]any{}, "status": map[string]any{"phase": "Paused"}}})
	h.route("/api/rollouts/default/web/capabilities", map[string]any{"promote": true, "promoteFull": true})
	const path = "/api/rollouts/default/web/promote-full"
	h.answer("POST "+path, func(string) (int, any) { return http.StatusOK, map[string]any{"message": "Rollout fully promoted"} })
	h.app.openDetail(KindItem{Kind: "Rollout", Group: "argoproj.io", Resource: "rollouts", CRD: true}, "default", "web")
	h.settle()
	h.tt.Frame()
	h.settle()
	h.click("Promote full")
	h.wantTexts("confirmation", "Promote fully?")
	if n := len(h.postsOf(path)); n != 0 {
		t.Fatalf("sent %d before it was confirmed", n)
	}
	v := h.app.detail.rollout
	h.app.sendRollout(h.app.detail, v.asking.action)
	v.asking = nil
	h.settle()
	if n := len(h.postsOf(path)); n != 1 {
		t.Fatalf("sent %d", n)
	}
	h.wantTexts("after", "Rollout fully promoted")
}
