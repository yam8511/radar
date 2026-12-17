package nativeui

import "testing"

func TestCrossplane(t *testing.T) {
	const bucket = "s3.aws.upbound.io/buckets"
	mr := func(meta, conds string) string {
		return `{"apiVersion":"s3.aws.upbound.io/v1beta1","kind":"Bucket","metadata":{"name":"b"` + meta + `},
			"spec":{"providerConfigRef":{"name":"default"},"forProvider":{"region":"eu"}},"status":{"conditions":[` + conds + `]}}`
	}
	const ready, synced = `{"type":"Ready","status":"True"}`, `{"type":"Synced","status":"True"}`
	const paused = `,"annotations":{"crossplane.io/paused":"true"}`
	runInfraCases(t, []infraCase{
		{name: "new", kind: bucket, obj: mr("", ""), status: "Pending"},
		{name: "ready", kind: bucket, obj: mr("", ready+","+synced), status: "Ready", tone: ToneHealthy, shows: []string{"forProvider", "default"}},
		{name: "out of sync outranks ready", kind: bucket, obj: mr("", ready+`,{"type":"Synced","status":"False","reason":"ReconcileError","message":"denied"}`),
			status: "Out of sync", tone: ToneDegraded, alerts: "Out of sync", shows: []string{"denied"}},
		{name: "not ready", kind: bucket, obj: mr("", synced+`,{"type":"Ready","status":"False","reason":"Creating"}`), status: "Creating", tone: ToneUnhealthy, alerts: "Creating"},
		{name: "provisioning", kind: bucket, obj: mr("", synced+`,{"type":"Ready","status":"Unknown"}`), status: "Provisioning", tone: ToneDegraded},
		{name: "paused", kind: bucket, obj: mr(paused, ready+`,{"type":"Synced","status":"False","reason":"ReconcilePaused"}`),
			status: "Ready (reported)", alerts: "Reconciliation paused"},
		{name: "pause not confirmed", kind: bucket, obj: mr(paused, ready+","+synced), status: "Ready", tone: ToneHealthy, alerts: "Pause requested"},
		{name: "terminating", kind: bucket, obj: mr(`,"deletionTimestamp":"2026-11-30T00:00:00Z"`, ready+","+synced), status: "Terminating", tone: ToneDegraded},
		{name: "v2 composite", kind: "example.org/apps", status: "Ready", tone: ToneHealthy, shows: []string{"Composite Resource", "app-comp"},
			obj: `{"apiVersion":"example.org/v1","kind":"App","metadata":{"name":"a","namespace":"n"},"spec":{"crossplane":{"compositionRef":{"name":"app-comp"},"resourceRefs":[]}},
				"status":{"conditions":[` + ready + "," + synced + `]}}`},
		{name: "provider config never shows the secret", kind: "aws.upbound.io/providerconfigs", status: "3 in use", tone: ToneHealthy, shows: []string{"creds", "3 resources"},
			obj: `{"apiVersion":"aws.upbound.io/v1beta1","kind":"ProviderConfig","metadata":{"name":"default"},
				"spec":{"credentials":{"source":"Secret","secretRef":{"name":"creds","namespace":"x","key":"k"}}},"status":{"users":3}}`},
		{name: "provider unhealthy", kind: "pkg.crossplane.io/providers", status: "UnhealthyPackageRevision", tone: ToneDegraded, alerts: "Provider unhealthy",
			obj: `{"apiVersion":"pkg.crossplane.io/v1","kind":"Provider","metadata":{"name":"p"},"spec":{"package":"xpkg/p:v1"},"status":{"currentRevision":"p-1",
				"conditions":[{"type":"Installed","status":"True"},{"type":"Healthy","status":"False","reason":"UnhealthyPackageRevision"}]}}`,
			cells: map[string]string{"package": "xpkg/p:v1", "revision": "p-1"}},
		{name: "empty pipeline", kind: "apiextensions.crossplane.io/compositions", status: "", alerts: "Empty pipeline",
			obj:   `{"apiVersion":"apiextensions.crossplane.io/v1","kind":"Composition","metadata":{"name":"c"},"spec":{"mode":"Pipeline","compositeTypeRef":{"apiVersion":"example.org/v1","kind":"Policy"}}}`,
			cells: map[string]string{"composite": "Policy", "mode": "Pipeline", "functions": "-"}, shows: []string{"policies.example.org"}},
	})
}

func TestCrossplaneRefs(t *testing.T) {
	obj := infraJSON(t, `{"metadata":{"namespace":"own"},"spec":{"resourceRefs":[{"apiVersion":"v1","kind":"Service","name":"a"},{"kind":"NoName"},{"apiVersion":"x.io/v1","kind":"B","name":"b","namespace":"other"}]}}`)
	refs := crossComposedRefs(obj)
	if len(refs) != 2 || refs[0].Namespace != "own" || refs[0].Group != "" || refs[1].Namespace != "other" || refs[1].Group != "x.io" {
		t.Errorf("refs = %+v", refs)
	}
	for group, want := range map[string]string{"s3.aws.upbound.io": "aws.upbound.io", "s3.aws.m.upbound.io": "aws.m.upbound.io",
		"kubernetes.crossplane.io": "kubernetes.crossplane.io", "example.org": "example.org"} {
		if got := crossProviderGroup(group); got != want {
			t.Errorf("provider group of %s = %s, want %s", group, got, want)
		}
	}
}
