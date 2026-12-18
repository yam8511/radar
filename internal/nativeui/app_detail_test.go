package nativeui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// appFamilyFixture is one app in three environments, each its own row.
func appFamilyFixture() appsResponse {
	var out appsResponse
	const body = `{"applications":[
	{"key":"billing-dev/app/billing","name":"billing","namespace":"billing-dev","tier":6,"workload_class":"service","health":"healthy","runtimeHealth":"healthy","versions":["2.0.0"],
	 "identity":{"key":"billing","env":"dev","confidence":"medium","evidence":"name stem \"billing\" + shared image repo repo/billing","source":"name_stem"},
	 "workloads":[{"kind":"Deployment","group":"apps","namespace":"billing-dev","name":"billing","workload_class":"service","version":"2.0.0","health":"healthy","ready":1,"desired":1},
	              {"kind":"Deployment","group":"apps","namespace":"billing-dev","name":"billing-worker","workload_class":"worker","version":"2.0.0","health":"healthy","ready":1,"desired":1}]},
	{"key":"billing-staging/app/billing","name":"billing","namespace":"billing-staging","tier":6,"workload_class":"service","health":"degraded","runtimeHealth":"degraded","versions":["1.0.0"],
	 "identity":{"key":"billing","env":"staging","confidence":"medium","evidence":"name stem \"billing\" + shared image repo repo/billing","source":"name_stem"},
	 "workloads":[{"kind":"Deployment","group":"apps","namespace":"billing-staging","name":"billing","workload_class":"service","version":"1.0.0","health":"degraded","ready":1,"desired":2,"restarts":4,"reason":"CrashLoopBackOff"},
	              {"kind":"Deployment","group":"apps","namespace":"billing-staging","name":"billing-worker","workload_class":"worker","version":"1.0.0","health":"healthy","ready":1,"desired":1}]},
	{"key":"billing-prod/app/billing","name":"billing","namespace":"billing-prod","tier":6,"workload_class":"service","health":"healthy","runtimeHealth":"healthy","versions":["1.0.0"],
	 "identity":{"key":"billing","env":"prod","confidence":"medium","evidence":"name stem \"billing\" + shared image repo repo/billing","source":"name_stem"},
	 "workloads":[{"kind":"Deployment","group":"apps","namespace":"billing-prod","name":"billing","workload_class":"service","version":"1.0.0","health":"healthy","ready":3,"desired":3},
	              {"kind":"Deployment","group":"apps","namespace":"billing-prod","name":"billing-worker","workload_class":"worker","version":"1.0.0","health":"healthy","ready":1,"desired":1}]}
	]}`
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		panic(err)
	}
	return out
}

func TestApplicationFamilyFoldsAndSwitches(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1440, 1000)
	h.route("/api/applications", appFamilyFixture())
	h.route("/api/applications/history", map[string]any{})
	h.app.showPage(pageApplications)
	h.settle()
	h.wantTexts("the folded family", "billing", "3 envs", "3 instances", "staging is behind dev")
	if h.app.apps.expanded["billing"] {
		t.Fatal("a family starts folded")
	}

	h.app.openApplication("billing-staging/app/billing")
	h.settle()
	h.wantTexts("the staging instance", "ENVIRONMENT", "dev", "staging", "prod", "Pod warning: CrashLoopBackOff · 4 restarts",
		"Workloads", "billing-worker", "Application identity", "Inferred application boundary")
	if err := h.tt.Click("prod"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.apps.open != "billing-prod/app/billing" {
		t.Fatalf("picking prod should open its instance, open is %q", h.app.apps.open)
	}
	if h.tt.HasText("Pod warning: CrashLoopBackOff · 4 restarts") {
		t.Error("the prod instance has no restarts")
	}
}

func TestApplicationScopeSelector(t *testing.T) {
	h := newHarness(t)
	h.route("/api/applications", appFamilyFixture())
	h.route("/api/applications/history", map[string]any{})
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("billing-dev/app/billing")
	h.settle()
	h.app.apps.scopeOpen = true
	h.settle()
	h.wantTexts("the scope menu", "App scope", "WORKLOADS", "Deployment · 1/1 ready", "billing-worker")
}

func TestApplicationOverviewIssues(t *testing.T) {
	h := newHarness(t)
	h.route("/api/applications", appFamilyFixture())
	h.route("/api/applications/history", map[string]any{})
	h.route("/api/issues", issuesapi.Response{Total: 2, TotalMatched: 3, Issues: []issuesapi.Issue{{
		ID: "crash", Severity: issuesapi.SeverityCritical, Category: "crash_loop", CategoryGroup: "runtime",
		Kind: "Deployment", Group: "apps", Namespace: "billing-staging", Name: "billing", Reason: "CrashLoopBackOff",
		Message: "back-off restarting failed container", FirstSeen: time.Now().Add(-time.Hour), LastSeen: time.Now(),
	}, {
		ID: "other", Severity: issuesapi.SeverityWarning, Category: "image_pull_failed", CategoryGroup: "startup",
		Kind: "Deployment", Group: "apps", Namespace: "billing-dev", Name: "billing", Reason: "ImagePullBackOff",
		FirstSeen: time.Now().Add(-time.Hour), LastSeen: time.Now(),
	}}})
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("billing-staging/app/billing")
	h.settle()
	h.wantTexts("the app's issues", "Issue results are incomplete",
		"Radar reached the issue limit for these namespaces. Some issues for this application may be missing.", "back-off restarting failed container")
	if h.tt.HasText("ImagePullBackOff") {
		t.Error("an issue of another instance is not this application's")
	}
}

func TestApplicationNowWithoutIssues(t *testing.T) {
	h := newHarness(t)
	h.route("/api/applications", appFamilyFixture())
	h.route("/api/applications/history", map[string]any{})
	h.route("/api/issues", issuesapi.Response{})
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("billing-staging/app/billing")
	h.settle()
	if h.tt.HasText("Issues unavailable") || h.tt.HasText("No visible issues") {
		t.Error("a complete empty answer shows no issue state")
	}
}

func TestApplicationTopology(t *testing.T) {
	h := newHarness(t)
	h.route("/api/applications", appFamilyFixture())
	h.route("/api/applications/history", map[string]any{})
	h.route("/api/topology", map[string]any{
		"nodes": []any{
			map[string]any{"id": "deployment/billing-dev/billing", "kind": "Deployment", "name": "billing", "status": "healthy", "data": map[string]any{"namespace": "billing-dev", "apiVersion": "apps/v1"}},
			map[string]any{"id": "pod/billing-dev/billing-1", "kind": "Pod", "name": "billing-1", "status": "healthy", "data": map[string]any{"namespace": "billing-dev"}},
			map[string]any{"id": "deployment/billing-dev/unrelated", "kind": "Deployment", "name": "unrelated", "status": "healthy", "data": map[string]any{"namespace": "billing-dev", "apiVersion": "apps/v1"}},
		},
		"edges": []any{map[string]any{"id": "e1", "source": "deployment/billing-dev/billing", "target": "pod/billing-dev/billing-1", "type": "manages"}},
	})
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("billing-dev/app/billing")
	h.settle()
	h.app.selectAppTab(h.app.apps.openRow(), "topology")
	h.settle()
	tv := h.app.apps.topo
	if tv == nil || !tv.loaded {
		t.Fatal("the topology should be read")
	}
	var names []string
	for _, n := range tv.data.Nodes {
		names = append(names, n.Name)
	}
	if len(names) != 2 {
		t.Errorf("the app's graph is its workloads' surroundings, got %q", names)
	}
	h.wantTexts("the app's graph", "Zoom in", "Fit view")
}
