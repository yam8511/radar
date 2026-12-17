package nativeui

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

func coreObj(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return out
}

func coreAlertTitles(sections []Section) []string {
	var out []string
	for _, s := range sections {
		if s.Alert != nil {
			out = append(out, s.Alert.Title)
		}
	}
	return out
}

func coreFind(sections []Section, title string) Section {
	for _, s := range sections {
		if s.Title == title {
			return s
		}
	}
	return Section{}
}

func coreValue(s Section, label string) string {
	for _, f := range s.Fields {
		if f.Label == label {
			return f.Value
		}
	}
	return ""
}

var coreNow = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

func TestCoreAlerts(t *testing.T) {
	for _, tt := range []struct {
		name, key, obj string
		want           []string
	}{
		{"job out of retries", "batch/jobs", `{"spec":{"backoffLimit":2},"status":{"failed":2}}`, []string{"Job Issues"}},
		{"job done", "batch/jobs", `{"status":{"conditions":[{"type":"Complete","status":"True"}],"failed":1}}`, []string{"Job Completed Successfully"}},
		{"job suspended", "batch/jobs", `{"spec":{"suspend":true}}`, []string{"Job Suspended"}},
		{"job held by Kueue", "batch/jobs", `{"metadata":{"labels":{"kueue.x-k8s.io/queue-name":"q"}},"spec":{"suspend":true}}`, []string{"Held by Kueue until admitted"}},
		{"cronjob suspended", "batch/cronjobs", `{"spec":{"suspend":true,"schedule":"* * * * *"}}`, []string{"CronJob Suspended"}},
		{"budget short of Pods", "policy/poddisruptionbudgets", `{"status":{"currentHealthy":1,"desiredHealthy":2,"disruptionsAllowed":0,"expectedPods":2}}`, []string{"Issues Detected"}},
		{"budget of no Pods", "policy/poddisruptionbudgets", `{"status":{"currentHealthy":0,"desiredHealthy":0,"disruptionsAllowed":0,"expectedPods":0}}`, nil},
		{"role of names", coreRBACGroup + "/roles", `{"rules":[{"verbs":["get"],"apiGroups":[""],"resources":["pods"]}]}`, nil},
		{"role of any verb", coreRBACGroup + "/roles", `{"rules":[{"verbs":["*"]}]}`, []string{"Wildcard Permissions"}},
		{"wide binding", coreRBACGroup + "/rolebindings", `{"roleRef":{"kind":"Role","name":"r"},"subjects":[{"kind":"User","name":"system:masters"},{"kind":"Group","name":"system:masters"}]}`, []string{"Wide grant: system:masters"}},
		{"binding of nobody", coreRBACGroup + "/rolebindings", `{}`, []string{"No Subjects"}},
		{"lease kept", "coordination.k8s.io/leases", `{"spec":{"leaseDurationSeconds":15,"renewTime":"2026-05-01T11:59:50.123456Z"}}`, nil},
		{"lease lapsed", "coordination.k8s.io/leases", `{"spec":{"leaseDurationSeconds":15,"renewTime":"2026-05-01T11:59:40.123456Z"}}`, []string{"Lease May Be Expired"}},
		{"webhook that ignores", coreAdmissionGroup + "/validatingwebhookconfigurations", `{"webhooks":[{"failurePolicy":"Ignore"}]}`, nil},
		{"webhook that blocks", coreAdmissionGroup + "/validatingwebhookconfigurations", `{"webhooks":[{"failurePolicy":"Ignore"},{"failurePolicy":"Fail"}]}`, []string{"Blocking Webhook"}},
		{"claim nobody holds", coreDRAGroup + "/resourceclaims", `{"status":{"allocation":{"devices":{"results":[{"device":"gpu-0"}]}}}}`, []string{"Allocated but unreserved"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v, ok := coreKindViews[tt.key]
			if !ok {
				t.Fatalf("%s is not registered", tt.key)
			}
			if got := coreAlertTitles(v.sections(coreObj(t, tt.obj), coreNow)); !slices.Equal(got, tt.want) {
				t.Errorf("alerts %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCoreStatuses(t *testing.T) {
	for _, tt := range []struct {
		name, key, obj, want string
		tone                 Tone
	}{
		{"claim", coreDRAGroup + "/resourceclaims", `{}`, "Pending", ToneNeutral},
		{"claim held", coreDRAGroup + "/resourceclaims", `{"status":{"reservedFor":[{"name":"p"}],"allocation":{"devices":{"results":[{}]}}}}`, "Allocated", ToneHealthy},
		{"snapshot ready with a late error", coreSnapshotGroup + "/volumesnapshots", `{"status":{"readyToUse":true,"error":{"message":"x"}}}`, "Ready", ToneHealthy},
		{"snapshot failed", coreSnapshotGroup + "/volumesnapshots", `{"status":{"readyToUse":false,"error":{}}}`, "Error", ToneDegraded},
		{"content with no readiness", coreSnapshotGroup + "/volumesnapshotcontents", `{"spec":{"volumeSnapshotRef":{}},"status":{}}`, "Readiness unknown", ToneNeutral},
		{"request approved, not signed", coreCSRKey, `{"status":{"conditions":[{"type":"Approved","status":"True"}]}}`, "Approved, not issued", ToneNeutral},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, tone := coreKindViews[tt.key].status(coreObj(t, tt.obj))
			if got != tt.want || tone != tt.tone {
				t.Errorf("got %q %v, want %q %v", got, tone, tt.want, tt.tone)
			}
		})
	}
}

func TestCoreRequestAlerts(t *testing.T) {
	for _, tt := range []struct {
		name, status string
		want         []string
	}{
		{"pending", `{}`, []string{"Pending approval", "No request data"}},
		{"approved", `{"conditions":[{"type":"Approved","status":"True"}]}`, []string{"Approved, not issued", "No request data"}},
		{"denied", `{"conditions":[{"type":"Denied","status":"True"}]}`, []string{"Denied", "No request data"}},
		{"approved, then failed", `{"conditions":[{"type":"Approved","status":"True"},{"type":"Failed","status":"True"}]}`, []string{"Signing failed", "No request data"}},
		{"unreadable certificate", `{"conditions":[{"type":"Approved","status":"True"}],"certificate":"bm90IGEgY2VydA=="}`, []string{"No request data", "The returned certificate could not be read"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := coreAlertTitles(coreCSRSections(coreObj(t, `{"status":`+tt.status+`}`), coreNow)); !slices.Equal(got, tt.want) {
				t.Errorf("alerts %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCoreTypeChecks(t *testing.T) {
	const gen = `"metadata":{"generation":3},`
	for _, tt := range []struct{ name, obj, note, line string }{
		{"nothing reported", `{` + gen + `"status":{"observedGeneration":3}}`, "Type-checking has not been reported for this policy.", ""},
		{"none found", `{` + gen + `"status":{"observedGeneration":3,"typeChecking":{}}}`, "", "The API server reported zero type-check warnings for observed generation 3."},
		{"older generation", `{` + gen + `"status":{"observedGeneration":2,"typeChecking":{"expressionWarnings":[{"fieldRef":"a","warning":"b"}]}}}`,
			"Stale result from observed generation 2; the policy is generation 3.", ""},
		{"no generation", `{"status":{"typeChecking":{}}}`, "Type-check warning freshness could not be determined.", "The API server reported zero type-check warnings."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := coreTypeChecks(coreObj(t, tt.obj))
			if line := strings.Join(s.Lines, ""); s.Note != tt.note || line != tt.line {
				t.Errorf("note %q line %q", s.Note, line)
			}
		})
	}
}

func TestCorePolicyBindings(t *testing.T) {
	item := map[string]any{"metadata": map[string]any{"name": "b"}, "spec": map[string]any{"policyName": "p"}}
	whole := resourceapi.Coverage{Status: resourceapi.CoverageComplete}
	for _, tt := range []struct {
		name        string
		l           loaded[ResourceList]
		title, note string
	}{
		{"loading", loaded[ResourceList]{}, "Bindings", "Looking for readable bindings…"},
		{"none", loaded[ResourceList]{ok: true, data: ResourceList{Coverage: whole}}, "Bindings (0)", "No readable bindings select this policy; this policy has no effect."},
		{"one", loaded[ResourceList]{ok: true, data: ResourceList{Coverage: whole, Items: []map[string]any{item}}}, "Bindings (1)", ""},
		{"none in a partial answer", loaded[ResourceList]{ok: true}, "Bindings (0+)", "Binding availability could not be established; this policy may still have readable bindings."},
		{"failed", loaded[ResourceList]{err: errors.New("x")}, "Bindings", "Could not check which bindings select this policy: x"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if s := corePolicyBindings(tt.l, "K", "p"); s.Title != tt.title || s.Note != tt.note {
				t.Errorf("got %q %q", s.Title, s.Note)
			}
		})
	}
}

func TestCoreQuota(t *testing.T) {
	s := coreQuota(coreObj(t, `{"spec":{"hard":{"pods":"99"}},"status":{"hard":{"cpu":"2","memory":"10Gi","pods":"10","secrets":"0"},"used":{"cpu":"1900m","memory":"1Gi","pods":"10","secrets":"0"}}}`), "q")
	want := [][]string{{"cpu", "1900m", "2", "95%"}, {"memory", "1Gi", "10Gi", "10%"}, {"pods", "10", "10", "100%"}, {"secrets", "0", "0", "none allowed"}}
	if !slices.EqualFunc(s.Grid.Rows, want, slices.Equal[[]string]) {
		t.Errorf("rows %v", s.Grid.Rows)
	}
	if tones := []Tone{ToneDegraded, ToneNeutral, ToneUnhealthy, ToneUnhealthy}; !slices.Equal(s.Grid.Tones, tones) {
		t.Errorf("tones %v, want %v", s.Grid.Tones, tones)
	}
}

func TestCoreCollapseRanges(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"10.0.0.0/8", "10.0.0.0/8"},
		{"junk 10.0.0.0/8", "10.0.0.0/8 junk"},
		{"10.0.0.2/32 10.0.0.1/32", "10.0.0.1/32 10.0.0.2/32"},
		{"10.0.0.3/32 10.0.0.1/32 10.0.0.2/32 10.0.0.9/32", "10.0.0.1–3/32 × 3 10.0.0.9/32"},
		{"10.0.0.0/24 10.0.1.0/24 10.0.2.0/24", "10.0.0–2.0/24 × 3"},
	} {
		if got := strings.Join(coreCollapse(strings.Fields(tt.in)), " "); got != tt.want {
			t.Errorf("%s: %q", tt.in, got)
		}
	}
}

func TestCoreHostTLS(t *testing.T) {
	tls := []map[string]any{{"secretName": "no-hosts"}, {"hosts": []any{"a.example.com", "*.wild.com"}}}
	for host, want := range map[string]bool{"a.example.com": true, "b.example.com": false, "x.wild.com": true, "x.y.wild.com": false, "wild.com": false, "": false} {
		if got := coreHostTLS(host, tls); got != want {
			t.Errorf("%q: %v", host, got)
		}
	}
}

func TestCoreVersionOrder(t *testing.T) {
	got := []string{"foo", "v1alpha1", "v1", "v2beta1", "v2", "v1beta2", "v10"}
	slices.SortFunc(got, coreCompareVersions)
	if want := []string{"v10", "v2", "v1", "v2beta1", "v1beta2", "v1alpha1", "foo"}; !slices.Equal(got, want) {
		t.Errorf("order %v", got)
	}
	if got := corePreferredVersion([]map[string]any{{"name": "v2", "served": false}, {"name": "v1beta1", "served": true}}); got != "v1beta1" {
		t.Errorf("preferred %q", got)
	}
}

func TestCoreSchema(t *testing.T) {
	schema := coreObj(t, `{"properties":{"spec":{"type":"object","required":["ports"],"properties":{
		"ports":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"port":{"x-kubernetes-int-or-string":true}}}},
		"labels":{"additionalProperties":{"type":"string"}},
		"a.b":{"type":"string","enum":["x",1],"default":false},
		"kind":{"oneOf":[{"required":["a"]},{"required":["b","c"]}]}}}}}`)
	types := map[string]string{}
	for _, f := range coreFields(coreFields(schema, "")[0].schema, "spec") {
		types[f.path] = coreTypeLabel(f.schema) + cond(f.required, "!", "")
	}
	for path, want := range map[string]string{"spec.ports": "[]object!", "spec.labels": "map[string]string", `spec["a.b"]`: "string", "spec.kind": "any"} {
		if types[path] != want {
			t.Errorf("%s is %q, want %q", path, types[path], want)
		}
	}
	for query, want := range map[string]string{"spec.ports[0].port": "spec.ports[].port", "spec.ports.name": "spec.ports[].name", "a.b": `spec["a.b"]`} {
		if hits := coreFindFields(schema, query); len(hits) == 0 || hits[0].path != want {
			t.Errorf("%q finds %v, want %s", query, hits, want)
		}
	}
	props := coreMapAt(schema, "properties", "spec", "properties")
	if got := coreConstraints(coreMapAt(props, "a.b")); !slices.Equal(got, []string{"enum: x · 1", "default: false"}) {
		t.Errorf("constraints %q", got)
	}
	if got := coreFacts(coreMapAt(props, "kind")); !slices.Equal(got, []string{"One of: a · b + c"}) {
		t.Errorf("facts %q", got)
	}
}

func TestCoreEventDuration(t *testing.T) {
	for last, want := range map[string]string{"2026-05-01T10:00:00Z": "", "2026-05-01T10:00:45Z": "45s", "2026-05-01T10:05:30Z": "5m", "2026-05-01T12:10:00Z": "2h 10m", "2026-05-03T13:00:00Z": "2d 3h"} {
		s := coreFind(coreEventSections(coreObj(t, `{"firstTimestamp":"2026-05-01T10:00:00Z","lastTimestamp":"`+last+`"}`), coreNow), "Timing")
		if got := coreValue(s, "Duration"); got != want {
			t.Errorf("%s: %q, want %q", last, got, want)
		}
	}
}

func TestAnAccountWithADangerousGrantIsWarnedAbout(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/serviceaccounts/default/ci", map[string]any{"resource": map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": "ci", "namespace": "default"}}})
	grant := func(role string, verbs ...any) map[string]any {
		return map[string]any{"direct": []any{map[string]any{"role": map[string]any{"kind": "ClusterRole", "name": role}, "rules": []any{map[string]any{"verbs": verbs, "resources": []any{"*"}}}}}}
	}
	path := "/api/rbac/subject/ServiceAccount/default/ci"
	h.route(path, grant("view", "get", "list"))
	h.app.openDetail(KindItem{Kind: "ServiceAccount", Resource: "serviceaccounts"}, "default", "ci")
	h.settle()
	h.tt.Frame()
	h.settle()
	h.wantNoTexts("read-only wildcard", "Permissive grant detected")
	h.route(path, grant("deployer", "bind"))
	h.app.loadAccess()
	h.settle()
	h.wantTexts("bind", "Permissive grant detected")
}
