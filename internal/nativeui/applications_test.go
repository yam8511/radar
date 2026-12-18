package nativeui

import (
	"encoding/json"
	"testing"
	"time"
)

func appsFixture() appsResponse {
	var out appsResponse
	const body = `{"applications":[
	{"key":"shop/app/shop","name":"shop","namespace":"shop","tier":5,"workload_class":"mixed","health":"degraded","runtimeHealth":"degraded",
	 "versions":["1.4.2"],"identity":{"key":"shop","env":"prod","confidence":"high","evidence":"helm release shop","source":"label"},
	 "sourceRef":{"type":"helm","kind":"HelmRelease","namespace":"shop","name":"shop"},
	 "workloads":[
	  {"kind":"Deployment","group":"apps","namespace":"shop","name":"shop-web","workload_class":"service","version":"1.4.2","health":"degraded","ready":1,"desired":3,"reason":"CrashLoopBackOff"},
	  {"kind":"CronJob","group":"batch","namespace":"shop","name":"shop-cleanup","workload_class":"job","health":"healthy","batch":{"schedule":"0 * * * *","retainedRuns":2,"succeededRuns":2,"latestRunName":"shop-cleanup-1","latestRunPhase":"Succeeded"}}],
	 "relationships":{"serviceRefs":[{"kind":"Service","namespace":"shop","name":"shop-web"}],"routeRefs":[{"kind":"HTTPRoute","group":"gateway.networking.k8s.io","namespace":"shop","name":"shop-route"}],
	  "configs":1,"configRefs":[{"kind":"ConfigMap","namespace":"shop","name":"shop-env"}]}},
	{"key":"db/app/db","name":"db","namespace":"db","tier":6,"workload_class":"service","health":"healthy","runtimeHealth":"healthy","versions":["17"],
	 "workloads":[{"kind":"StatefulSet","group":"apps","namespace":"db","name":"db","workload_class":"service","version":"17","health":"healthy","ready":1,"desired":1}]},
	{"key":"kube-system/app/coredns","name":"coredns","namespace":"kube-system","tier":8,"category":"addon","workload_class":"service","health":"healthy","runtimeHealth":"healthy",
	 "workloads":[{"kind":"Deployment","group":"apps","namespace":"kube-system","name":"coredns","workload_class":"service","health":"healthy","ready":2,"desired":2}]}
	]}`
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		panic(err)
	}
	return out
}

func TestApplicationsList(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1440, 1100)
	if err := h.tt.Click("Applications"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("the list", "Deployable software in this cluster — your services, workers, and jobs, grouped by app/release evidence.",
		"shop", "db", "Helm", "Label", "prod", "1/3", "1.4.2", "1 Deployment · 1 CronJob", "Show system namespaces", "1 Degraded")
	if h.tt.HasText("coredns") {
		t.Error("an app in a system namespace should be hidden until asked for")
	}
	if err := h.tt.Click("Show system namespaces"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("system apps", "coredns", "Add-on")

	if err := h.tt.Click("1 Degraded"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.tt.HasText("db") {
		t.Errorf("the Degraded tile should filter to degraded apps; texts %q", h.tt.Texts())
	}
}

func TestApplicationDetail(t *testing.T) {
	h := newHarness(t)
	h.route("/api/applications/history", map[string]any{
		"sourceRef": map[string]any{"type": "helm", "kind": "HelmRelease", "namespace": "shop", "name": "shop"},
		"summary":   map[string]any{"state": "change", "title": "Upgraded to 1.4.2"},
		"anchors": []any{map[string]any{"type": "helm", "title": "Helm upgrade", "status": "deployed", "revision": "7",
			"timestamp": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}},
	})
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("shop/app/shop")
	h.settle()
	h.wantTexts("the detail", "Application", "Overview", "Timeline", "Entrypoints", "External entrypoints configured",
		"Workloads", "shop-web", "CrashLoopBackOff", "shop-cleanup", "Succeeded", "Deployment source", "View Helm release", "shop/shop",
		"Dependencies", "Configuration", "shop-env", "Degraded", "LATEST CHANGE", "Upgraded to 1.4.2", "Deploys", "Topology")
	h.app.selectAppTab(h.app.apps.openRow(), "timeline")
	h.settle()
	h.wantTexts("the history", "Application timeline", "Deployments, configuration changes, and problems attributed to this application.",
		"Helm upgrade", "deployed", "Open full Timeline")
	if err := h.tt.Click("Deploys"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("the deliveries", "Helm release · shop", "shop · Recorded deliveries", "Helm upgrade")
	if err := h.tt.Click("Helm upgrade"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("an opened delivery", "Revision 7")
}
