package nativeui

import (
	"strings"
	"testing"
	"time"
)

func pod(name, ns, phase string, waiting string) map[string]any {
	// No kind, as the typed informer caches serve pods.
	p := map[string]any{
		"metadata": map[string]any{"name": name, "namespace": ns, "uid": ns + "/" + name, "creationTimestamp": "2026-12-01T00:00:00Z"},
		"status":   map[string]any{"phase": phase},
	}
	if waiting != "" {
		p["status"].(map[string]any)["containerStatuses"] = []any{
			map[string]any{"state": map[string]any{"waiting": map[string]any{"reason": waiting}}},
		}
	}
	return p
}

func TestStatusOf(t *testing.T) {
	cases := []struct {
		name string
		obj  map[string]any
		want string
		tone Tone
	}{
		{"running pod", pod("a", "x", "Running", ""), "Running", ToneHealthy},
		{"crashloop beats phase", pod("a", "x", "Running", "CrashLoopBackOff"), "CrashLoopBackOff", ToneUnhealthy},
		{"creating is not a failure", pod("a", "x", "Pending", "ContainerCreating"), "Pending", ToneDegraded},
		{"deployment partly ready", map[string]any{"kind": "Deployment", "spec": map[string]any{"replicas": float64(3)}, "status": map[string]any{"readyReplicas": float64(1)}}, "1/3", ToneDegraded},
		{"deployment scaled to zero", map[string]any{"kind": "Deployment", "spec": map[string]any{"replicas": float64(0)}}, "0/0", ToneNeutral},
		{"cordoned node", map[string]any{"kind": "Node", "spec": map[string]any{"unschedulable": true}, "status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}}, "Ready,SchedulingDisabled", ToneDegraded},
		{"warning event", map[string]any{"kind": "Event", "type": "Warning", "reason": "BackOff"}, "BackOff", ToneDegraded},
	}
	for _, c := range cases {
		hint := ""
		if _, has := c.obj["kind"]; !has {
			hint = "Pod"
		}
		got, tone := statusOf(c.obj, hint)
		if got != c.want || tone != c.tone {
			t.Errorf("%s: got %q/%v, want %q/%v", c.name, got, tone, c.want, c.tone)
		}
	}
}

func TestAge(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{
		30 * time.Second: "30s", 5 * time.Minute: "5m", 30 * time.Hour: "30h", 72 * time.Hour: "3d",
	} {
		if got := Age(now.Add(-d), now); got != want {
			t.Errorf("Age(%v) = %q, want %q", d, got, want)
		}
	}
	if Age(time.Time{}, now) != "" {
		t.Error("zero time should print nothing")
	}
}

func TestToYAMLRedactsSecretValues(t *testing.T) {
	obj := map[string]any{
		"kind":       "Secret",
		"metadata":   map[string]any{"name": "db"},
		"data":       map[string]any{"password": "aHVudGVyMg=="},
		"stringData": map[string]any{"token": "plain"},
	}
	out := ToYAML(obj, "")
	if strings.Contains(out, "aHVudGVyMg==") || strings.Contains(out, "plain") {
		t.Fatalf("secret value leaked:\n%s", out)
	}
	if !strings.Contains(out, "password: <redacted>") {
		t.Fatalf("key missing:\n%s", out)
	}
	if obj["data"].(map[string]any)["password"] != "aHVudGVyMg==" {
		t.Fatal("redaction changed the caller's object")
	}
}

// A Secret read from the typed cache has no kind field; the list it was opened
// from still marks it as a Secret.
func TestToYAMLRedactsAKindlessSecretByItsList(t *testing.T) {
	obj := map[string]any{"metadata": map[string]any{"name": "db"}, "data": map[string]any{"password": "aHVudGVyMg=="}}
	if out := ToYAML(obj, "Secret"); strings.Contains(out, "aHVudGVyMg==") {
		t.Fatalf("secret value leaked:\n%s", out)
	}
}
