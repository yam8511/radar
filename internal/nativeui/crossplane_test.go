package nativeui

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCrossplaneLikelyManagedGroup(t *testing.T) {
	for _, tc := range []struct {
		kind, group string
		want        bool
	}{
		{"Bucket", "s3.aws.upbound.io", true},
		{"Object", "kubernetes.crossplane.io", true},
		{"Release", "helm.crossplane.io", true},
		{"Bucket", "storage.gcp.crossplane.io", true},
		{"ProviderConfig", "aws.upbound.io", false},
		{"ProviderConfigUsage", "aws.upbound.io", true},
		{"Composition", "apiextensions.crossplane.io", false},
		{"Provider", "pkg.crossplane.io", false},
		{"Usage", "protection.crossplane.io", false},
		{"Operation", "ops.crossplane.io", false},
		{"Thing", "crossplane.io", false},
		{"Deployment", "apps", false},
		{"Bucket", "", false},
	} {
		if got := crossLikelyMRGroup(tc.kind, tc.group); got != tc.want {
			t.Errorf("%s.%s: %v, want %v", tc.kind, tc.group, got, tc.want)
		}
	}
}

func TestCrossplaneManagedColumns(t *testing.T) {
	item := KindItem{Kind: "Bucket", Group: "s3.aws.upbound.io", Resource: "buckets", CRD: true, Cluster: true}
	var keys []string
	for _, c := range listColumns(item, []PrinterColumn{{Name: "READY"}}) {
		keys = append(keys, c.key)
	}
	for _, want := range []string{"kind", "external", "provider", colStatus} {
		if !slices.Contains(keys, want) {
			t.Errorf("columns %v lack %q", keys, want)
		}
	}
	if slices.ContainsFunc(keys, func(k string) bool { return strings.HasPrefix(k, "printer:") }) {
		t.Errorf("printer columns mixed into the curated set: %v", keys)
	}

	obj := map[string]any{"kind": "Bucket", "metadata": map[string]any{"name": "b", "annotations": map[string]any{"crossplane.io/external-name": "my-bucket"}},
		"spec": map[string]any{"providerConfigRef": map[string]any{"name": "default"}}}
	r := &Row{cells: map[string]listCell{}}
	crossMRCells(obj, r, time.Now())
	if r.cells["kind"].text != "Bucket" || r.cells["external"].text != "my-bucket" || !r.cells["external"].mono || r.cells["provider"].text != "default" {
		t.Errorf("cells %+v", r.cells)
	}
	r = &Row{cells: map[string]listCell{}}
	crossMRCells(map[string]any{"spec": "broken", "metadata": map[string]any{"annotations": 3}}, r, time.Now())
	if r.cells["external"].text != "-" || r.cells["provider"].text != "-" {
		t.Errorf("malformed object cells %+v", r.cells)
	}
}

func crossPausedMR(name string, finalizers []any, deleting bool) map[string]any {
	md := map[string]any{"name": name, "annotations": map[string]any{"crossplane.io/paused": "true"}, "finalizers": finalizers}
	if deleting {
		md["deletionTimestamp"] = "2026-12-01T00:00:00Z"
	}
	return map[string]any{"kind": "Bucket", "metadata": md, "spec": map[string]any{"providerConfigRef": map[string]any{"name": "default"}}}
}

func TestCrossplaneDeleteNotice(t *testing.T) {
	held := []any{"finalizer.managedresource.crossplane.io"}
	if crossDeleteFactOf(map[string]any{"metadata": map[string]any{"annotations": map[string]any{"crossplane.io/paused": "true"}}}) != nil {
		t.Error("a resource Crossplane doesn't reconcile has a pause fact")
	}
	unpaused := crossPausedMR("b", held, false)
	unpaused["metadata"].(map[string]any)["annotations"] = map[string]any{"crossplane.io/paused": true}
	if crossDeleteFactOf(unpaused) != nil {
		t.Error("a non-string pause annotation counts as paused")
	}

	note, alert := crossDeleteNotice([]*crossDeleteFact{crossDeleteFactOf(crossPausedMR("b", nil, false))}, 1, false)
	if alert != nil || !strings.HasPrefix(note, "Reconciliation pause is requested for Bucket b. The pause annotation alone does not block") {
		t.Errorf("no finalizers: %q %+v", note, alert)
	}

	_, alert = crossDeleteNotice([]*crossDeleteFact{crossDeleteFactOf(crossPausedMR("b", held, false))}, 1, false)
	if alert == nil || alert.Title != "Pause can hold deletion in Terminating" ||
		!strings.Contains(alert.Text, "Pause requested on Bucket b. This resource holds a Crossplane finalizer.\nKubernetes can accept the deletion request. The pause annotation tells this resource’s controller") {
		t.Errorf("held: %+v", alert)
	}

	_, alert = crossDeleteNotice([]*crossDeleteFact{crossDeleteFactOf(crossPausedMR("b", held, true))}, 1, false)
	if alert == nil || alert.Title != "Deletion requested while reconciliation is paused" || !strings.Contains(alert.Text, "Deletion has already been requested.") {
		t.Errorf("deleting: %+v", alert)
	}

	_, alert = crossDeleteNotice([]*crossDeleteFact{crossDeleteFactOf(crossPausedMR("b", []any{"other"}, false))}, 1, true)
	if alert == nil || alert.Title != "Force delete bypasses controller cleanup" || !strings.Contains(alert.Text, "This resource has finalizers.") {
		t.Errorf("force: %+v", alert)
	}

	var facts []*crossDeleteFact
	for i := range 7 {
		facts = append(facts, crossDeleteFactOf(crossPausedMR(string(rune('a'+i)), held, false)))
	}
	_, alert = crossDeleteNotice(facts, 9, false)
	if alert == nil || !strings.Contains(alert.Text, "Of 9 selected resources, 7 have pause requested and hold a Crossplane finalizer: Bucket a, Bucket b, Bucket c, Bucket d, Bucket e, and 2 more.") ||
		!strings.Contains(alert.Text, "these resources’ controllers") {
		t.Errorf("bulk: %+v", alert)
	}
}

func TestCrossplaneDeleteDialogWarnsOfThePause(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	obj := h.app.detail.read.Resource
	md := obj["metadata"].(map[string]any)
	md["annotations"] = map[string]any{"crossplane.io/paused": "true"}
	md["finalizers"] = []any{"finalizer.managedresource.crossplane.io"}
	obj["spec"] = map[string]any{"providerConfigRef": map[string]any{"name": "default"}}
	h.app.chooseAction(actDelete)
	h.settle()
	h.wantTexts("delete dialog", "Pause can hold deletion in Terminating")
}
