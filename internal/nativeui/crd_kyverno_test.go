package nativeui

import (
	"strings"
	"testing"
)

func TestKyvernoEnforcement(t *testing.T) {
	validate := func(action string) map[string]any {
		v := map[string]any{}
		if action != "" {
			v["failureAction"] = action
		}
		return map[string]any{"name": "r", "validate": v}
	}
	for _, x := range []struct {
		name  string
		spec  map[string]any
		want  string
		block bool
	}{
		{"default", map[string]any{"rules": []any{validate("")}}, "Audit", false},
		{"lowercase", map[string]any{"validationFailureAction": "enforce", "rules": []any{validate("")}}, "Enforce", true},
		{"the rule overrides", map[string]any{"validationFailureAction": "Enforce", "rules": []any{validate("Audit")}}, "Audit", false},
		{"one rule enforces", map[string]any{"rules": []any{validate(""), validate("Enforce")}}, "Enforce", true},
		{"nothing that rejects", map[string]any{"validationFailureAction": "Enforce", "rules": []any{map[string]any{"mutate": map[string]any{}}}}, "Audit", false},
		{"admission off", map[string]any{"admission": false, "rules": []any{validate("Enforce")}}, "Background only", false},
		{"all off", map[string]any{"admission": false, "background": false, "rules": []any{validate("Enforce")}}, "Inactive", false},
	} {
		if e := kyvernoEnforcementOf(map[string]any{"spec": x.spec}); e.label != x.want || e.blocks != x.block {
			t.Errorf("%s = %+v, want %q %v", x.name, e, x.want, x.block)
		}
	}
}

func TestKyvernoPosture(t *testing.T) {
	off := map[string]any{"enabled": false}
	on := map[string]any{"enabled": true}
	for _, x := range []struct {
		name   string
		family kyvernoFamily
		spec   map[string]any
		want   string
		tone   Tone
	}{
		{"denies by default", kyvernoValidating, nil, "Deny", ToneUnhealthy},
		{"warns", kyvernoImages, map[string]any{"validationActions": []any{"Warn", "Audit"}}, "Warn + Audit", ToneDegraded},
		{"audits", kyvernoValidating, map[string]any{"validationActions": []any{"Audit"}}, "Audit", ToneNeutral},
		{"Deny without admission", kyvernoValidating, map[string]any{"evaluation": map[string]any{"admission": off}}, "Background only", ToneDegraded},
		{"mutates what exists", kyvernoMutating, map[string]any{"evaluation": map[string]any{"admission": off, "mutateExisting": on}}, "Mutates existing", ToneDegraded},
		{"mutates nothing", kyvernoMutating, map[string]any{"evaluation": map[string]any{"admission": off}}, "Inactive", ToneDegraded},
		{"deletes", kyvernoDeleting, map[string]any{"schedule": "0 1 * * *"}, "Deletes on schedule (0 1 * * *)", ToneDegraded},
		{"generates", kyvernoGenerating, nil, "Generates resources", ToneNeutral},
	} {
		if p := kyvernoPostureOf(map[string]any{"spec": x.spec}, x.family); p.label != x.want || p.tone != x.tone {
			t.Errorf("%s = %q %v, want %q %v", x.name, p.label, p.tone, x.want, x.tone)
		}
	}
	broken := map[string]any{"status": map[string]any{"conditionStatus": map[string]any{"ready": false}}}
	if text, _, tone := kyvernoCELStatus(broken, kyvernoValidating); text != "Not Ready" || tone != ToneUnhealthy {
		t.Errorf("a policy that does not compile = %q %v", text, tone)
	}
}

func TestKyvernoConsequence(t *testing.T) {
	for _, x := range []struct {
		failing              int
		blocks, updates, off bool
		want                 string
	}{
		{1, true, true, false, "1 resource already exists, so this policy does not affect it today. The next update to it will be rejected."},
		{3, true, false, false, "3 resources already exist and stay as they are — this policy only checks creation, so they are rejected only if recreated."},
		{2, false, true, false, "Nothing is rejected today. Switching this policy to block would reject the next update to any of these 2."},
		{1, false, false, true, "Nothing is rejected today because admission is disabled for this policy. Enabling admission would leave this resource as it is — only newly created resources would be rejected."},
	} {
		if got := kyvernoConsequence(x.failing, x.blocks, x.updates, x.off); got != x.want {
			t.Errorf("got  %s\nwant %s", got, x.want)
		}
	}
}

var kyvernoClusterPolicyItem = KindItem{Resource: "clusterpolicies", Kind: "ClusterPolicy", Group: kyvernoGroup, Version: "v1", CRD: true}

func TestKyvernoPolicyPage(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/clusterpolicies/_/labels", map[string]any{"resource": map[string]any{
		"apiVersion": "kyverno.io/v1", "kind": "ClusterPolicy", "metadata": map[string]any{"name": "labels"},
		"spec": map[string]any{"rules": []any{map[string]any{"name": "team", "validate": map[string]any{"failureAction": "Enforce"}}}}}})
	h.route("/api/policy/policies/labels", map[string]any{
		"evaluated": true, "status": "ok", "liveUpdates": true, "counts": map[string]any{"pass": 4, "fail": 1}, "scopeNamespaces": 2,
		"examined": 5, "subjects": 5, "subjectsFailing": 1, "withheldNamespaces": 1,
		"rules": []any{map[string]any{"rule": "team", "counts": map[string]any{"pass": 4, "fail": 1},
			"subjects": []any{map[string]any{"kind": "Pod", "namespace": "shop", "name": "web-1", "result": "fail", "message": "no team label"}}}}})
	h.route("/api/policy/policies/labels/queued", map[string]any{"requests": 0})
	h.app.openDetail(kyvernoClusterPolicyItem, "", "labels")
	h.settle()
	h.wantTexts("a policy's results", "Across 2 namespaces, 5 resources examined — 1 failing, 4 passing.", "web-1",
		"1 namespace is not shown because you can’t read policy results there.")
	if !strings.Contains(strings.Join(h.tt.Texts(), "\n"), "The next update to it will be rejected.") {
		t.Error("the page does not say what enforcing does")
	}
}
