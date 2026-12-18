package nativeui

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"
)

func sdTopo(t *testing.T, nodes ...map[string]any) Topology {
	t.Helper()
	var out Topology
	decodeInto(t, map[string]any{"nodes": nodes, "edges": []any{}}, &out)
	return out
}

func sdNode(id, kind, name, apiVersion string, extra map[string]any) map[string]any {
	data := map[string]any{"namespace": "default"}
	if apiVersion != "" {
		data["apiVersion"] = apiVersion
	}
	for k, v := range extra {
		data[k] = v
	}
	return map[string]any{"id": id, "kind": kind, "name": name, "status": "healthy", "data": data}
}

func sdTree(t *testing.T, warnings []string, nodes ...map[string]any) appGitOpsTree {
	t.Helper()
	root := map[string]any{"id": "root", "ref": map[string]any{"group": "argoproj.io", "kind": "Application", "namespace": "argocd", "name": "api"}, "role": "root"}
	var out appGitOpsTree
	decodeInto(t, map[string]any{"nodes": append([]map[string]any{root}, nodes...), "warnings": warnings}, &out)
	return out
}

func sdDeclared(id, group, kind, ns, name string) map[string]any {
	return map[string]any{"id": id, "ref": map[string]any{"group": group, "kind": kind, "namespace": ns, "name": name}, "role": "declared"}
}

// The cases of application-topology.test.ts.
func TestAppLayerInventory(t *testing.T) {
	base := func() Topology {
		return sdTopo(t, sdNode("deployment/default/api", "Deployment", "api", "apps/v1", nil), sdNode("service/default/external", "Service", "external", "v1", nil))
	}
	declared := []map[string]any{sdDeclared("deployment", "apps", "Deployment", "default", "api"), sdDeclared("config", "", "ConfigMap", "default", "api-config")}
	many := func(n int, prefix, group, kind string) []map[string]any {
		var out []map[string]any
		for i := range n {
			out = append(out, sdDeclared(fmt.Sprint(prefix, i), group, kind, "monitoring", fmt.Sprint(prefix, i)))
		}
		return out
	}
	for _, tc := range []struct {
		name        string
		topo        Topology
		inv         appInventory
		runtimeOnly int
		managedOnly []string
		summary     string
	}{
		{"overlapping, runtime-only and managed-only", base(), appInventoryFromGitOps(sdTree(t, nil, declared...)), 1, []string{"config"}, ""},
		{"a partial inventory claims no runtime-only", base(), appInventoryFromGitOps(sdTree(t, []string{"Some resources are hidden"}, declared...)), 0, []string{"config"}, ""},
		{"Helm has no completeness signal", base(), appInventoryFromHelm([]HelmResource{{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default", Name: "api", Status: "ready"}}), 0, nil, ""},
		{"source and runtime agree", sdTopo(t, sdNode("deployment/default/api", "Deployment", "api", "apps/v1", nil)), appInventoryFromGitOps(sdTree(t, nil, declared[0])), 0, nil, ""},
		{"same names in different CRD groups stay apart",
			sdTopo(t, sdNode("service/default/api", "Service", "api", "serving.knative.dev/v1", nil)),
			appInventoryFromGitOps(sdTree(t, nil, sdDeclared("core-service", "", "Service", "default", "api"))), 1, []string{"core-service"}, ""},
		{"a pseudo node joins by its real kind",
			sdTopo(t, sdNode("knativeservice/default/api", "KnativeService", "api", "serving.knative.dev/v1", map[string]any{"resourceKind": "Service"})),
			appInventoryFromGitOps(sdTree(t, nil, sdDeclared("knative-service", "serving.knative.dev", "Service", "default", "api"))), 0, nil, ""},
		{"synthetic graph nodes are not runtime-only",
			sdTopo(t, sdNode("podgroup/default/api", "PodGroup", "api", "", nil), map[string]any{"id": "internet", "kind": "Internet", "name": "Internet", "status": "healthy", "data": map[string]any{}}),
			appInventoryFromGitOps(sdTree(t, nil, declared...)), 0, []string{"deployment", "config"}, ""},
		{"generated runtime kinds are not runtime-only",
			sdTopo(t, sdNode("pod/default/api-1", "Pod", "api-1", "v1", nil), sdNode("rs/default/api-1", "ReplicaSet", "api-1", "apps/v1", nil)),
			appInventoryFromGitOps(sdTree(t, nil)), 0, nil, ""},
		{"twelve are listed one by one", sdTopo(t), appInventoryFromGitOps(sdTree(t, nil, many(12, "rule-", "monitoring.coreos.com", "PrometheusRule")...)), 0, nil, ""},
		{"a large inventory is summed up", sdTopo(t),
			appInventoryFromGitOps(sdTree(t, nil, slices.Concat(many(10, "rule-", "monitoring.coreos.com", "PrometheusRule"), many(5, "config-", "", "ConfigMap"))...)),
			0, nil, "10 PrometheusRules · 5 ConfigMaps"},
		{"past two kinds the rest is counted", sdTopo(t),
			appInventoryFromGitOps(sdTree(t, nil, slices.Concat(many(6, "a-", "", "Service"), many(6, "b-", "", "ConfigMap"), many(1, "c-", "", "Secret"))...)),
			0, nil, "6 ConfigMaps · 6 Services · 1 more"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := appLayerInventory(tc.topo, tc.inv)
			if d.runtimeOnly != tc.runtimeOnly {
				t.Errorf("runtime-only %d, want %d", d.runtimeOnly, tc.runtimeOnly)
			}
			if tc.managedOnly != nil {
				var ids []string
				for _, n := range d.managedOnly {
					ids = append(ids, n.id)
				}
				if !slices.Equal(ids, tc.managedOnly) {
					t.Errorf("managed-only %v, want %v", ids, tc.managedOnly)
				}
			} else if tc.summary == "" && len(d.managedOnly) > 0 && len(d.managedOnly) != 12 {
				t.Errorf("managed-only %d, want none", len(d.managedOnly))
			}
			if d.summary != tc.summary {
				t.Errorf("summary %q, want %q", d.summary, tc.summary)
			}
		})
	}
}

func TestAppSourceInventoryLabel(t *testing.T) {
	for _, tc := range []struct {
		src  appSourceRef
		want string
	}{
		{appSourceRef{Type: "helm", Kind: "HelmRelease"}, "Helm"},
		{appSourceRef{Type: "gitops", Kind: "Application"}, "Argo CD"},
		{appSourceRef{Type: "gitops", Tool: "argocd", Kind: "ApplicationSet"}, "Argo CD"},
		{appSourceRef{Type: "gitops", Tool: "fluxcd", Kind: "Kustomization"}, "Flux"},
		{appSourceRef{Type: "gitops", Kind: "Kustomization"}, "GitOps"},
	} {
		if got := appSourceInventoryLabel(&tc.src); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.src, got, tc.want)
		}
	}
}

// sdArgoHarness is the billing family with dev delivered by Argo CD.
func sdArgoHarness(t *testing.T) *harness {
	t.Helper()
	h := appCodeHarness(t, map[string]string{"dev": acShaA, "staging": acShaA, "prod": acShaA})
	r := h.app.apps.openRow()
	r.SourceRef = &appSourceRef{Type: "gitops", Tool: "argocd", Group: "argoproj.io", Kind: "Application", Namespace: "argocd", Name: "billing"}
	h.route("/api/topology", map[string]any{
		"nodes": []any{
			sdNode("deployment/billing-dev/billing", "Deployment", "billing", "apps/v1", map[string]any{"namespace": "billing-dev"}),
			sdNode("deployment/billing-dev/billing-worker", "Deployment", "billing-worker", "apps/v1", map[string]any{"namespace": "billing-dev"}),
			sdNode("configmap/billing-dev/hand-made", "ConfigMap", "hand-made", "v1", map[string]any{"namespace": "billing-dev"}),
		},
		"edges": []any{
			map[string]any{"id": "e1", "source": "configmap/billing-dev/hand-made", "target": "deployment/billing-dev/billing", "type": "configures"},
		},
	})
	h.route("/api/gitops/tree/Application/argocd/billing", map[string]any{"nodes": []any{
		sdDeclared("d1", "apps", "Deployment", "billing-dev", "billing"),
		sdDeclared("d2", "apps", "Deployment", "billing-dev", "billing-worker"),
		sdDeclared("s1", "", "Secret", "billing-dev", "billing-db"),
		sdDeclared("s2", "", "Service", "billing-dev", "billing-gone"),
	}})
	return h
}

func TestAppTopologySourceDifferences(t *testing.T) {
	h := sdArgoHarness(t)
	h.app.selectAppTab(h.app.apps.openRow(), "topology")
	h.tt.Frame()
	h.settle()
	h.wantTexts("the source differences", "SOURCE DIFFERENCES", "2 only in Argo CD", "1 runtime-only resource")
	h.click("Open Argo CD view")
	h.settle()
	// The harness serves no Argo CD kinds, so the open lands on the "cannot open" note.
	if d := h.app.detail; (d == nil || d.item.Kind != "Application" || d.name != "billing") && !h.tt.HasText("Radar cannot open Application objects here yet") {
		t.Errorf("the link opens the Argo CD application, detail %v", d != nil)
	}
}

func TestAppTopologyNoSourceDifferences(t *testing.T) {
	h := sdArgoHarness(t)
	h.route("/api/gitops/tree/Application/argocd/billing", map[string]any{"nodes": []any{
		sdDeclared("d1", "apps", "Deployment", "billing-dev", "billing"),
		sdDeclared("d2", "apps", "Deployment", "billing-dev", "billing-worker"),
		sdDeclared("c1", "", "ConfigMap", "billing-dev", "hand-made"),
	}})
	h.app.selectAppTab(h.app.apps.openRow(), "topology")
	h.tt.Frame()
	h.settle()
	h.wantTexts("the legend", "Workloads", "billing-worker")
	h.wantNoTexts("no differences, no section", "SOURCE DIFFERENCES")
}

// sdSingleFamily is one single-workload app in two environments, delivered by Helm.
func sdSingleFamily(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.tt.SetSize(1440, 1200)
	var apps appsResponse
	row := func(env string, health string) string {
		return `{"key":"api-` + env + `/app/api","name":"api","namespace":"api-` + env + `","tier":5,"workload_class":"service","health":"` + health + `","runtimeHealth":"` + health + `","versions":["1.0.0"],
		 "identity":{"key":"api","env":"` + env + `","confidence":"medium","source":"name_stem"},
		 "sourceRef":{"type":"helm","kind":"HelmRelease","namespace":"api-` + env + `","name":"api"},
		 "workloads":[{"kind":"Deployment","group":"apps","namespace":"api-` + env + `","name":"api","workload_class":"service","version":"1.0.0","health":"` + health + `","ready":1,"desired":1}]}`
	}
	if err := json.Unmarshal([]byte(`{"applications":[`+row("dev", "healthy")+`,`+row("prod", "healthy")+`]}`), &apps); err != nil {
		t.Fatal(err)
	}
	h.route("/api/applications", apps)
	h.route("/api/applications/history", map[string]any{
		"sourceRef": map[string]any{"type": "helm", "kind": "HelmRelease", "namespace": "api-dev", "name": "api"},
		"anchors": []any{map[string]any{"type": "helm", "title": "Helm upgrade", "status": "deployed", "revision": "4",
			"timestamp": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}},
	})
	for _, env := range []string{"dev", "prod"} {
		h.route("/api/workloads/deployments/api-"+env+"/api/source", acSource("api", acShaA))
		h.route("/api/resources/deployments/api-"+env+"/api", deploymentFixture("api-"+env, "api", 1, "ghcr.io/acme/api:1"))
		h.route("/api/workloads/deployments/api-"+env+"/api/history", map[string]any{"events": []any{}})
	}
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("api-dev/app/api")
	h.tt.Frame()
	h.settle()
	h.tt.Frame()
	h.settle()
	return h
}

func TestAppSingleWorkloadDeploysTab(t *testing.T) {
	h := sdSingleFamily(t)
	if !h.app.appEmbedsDetail() {
		t.Fatal("a single-workload application opens on its workload")
	}
	tabs := h.app.objectTabs(h.app.detail)
	if len(tabs) < 2 || tabs[0] != tabOverview || tabs[1] != tabAppDeploys {
		t.Fatalf("Deploys follows Overview: %v", tabs)
	}
	h.wantTexts("the workload's page", "Overview", "Deploys", "Timeline")
	h.wantTexts("the Environments panel leads the Overview", "Environments", "same code")
	h.click("Deploys")
	h.settle()
	h.wantTexts("the application's deliveries", "Helm release · api", "api-dev · Recorded deliveries", "Helm upgrade")
	h.app.setTab(tabHistory)
	h.tt.Frame()
	h.settle()
	h.click("View application deploys")
	h.settle()
	if h.app.detail.tab != tabAppDeploys {
		t.Errorf("the Timeline's link opens Deploys, tab %q", h.app.detail.tab)
	}
}

func TestAppMultiWorkloadScopeHasNoDeploysTab(t *testing.T) {
	h := appCodeHarness(t, map[string]string{"dev": acShaA, "staging": acShaA, "prod": acShaA})
	r := h.app.apps.openRow()
	r.SourceRef = &appSourceRef{Type: "helm", Kind: "HelmRelease", Namespace: "billing-dev", Name: "billing"}
	h.app.appSelectWorkload(r.Workloads[1])
	h.tt.Frame()
	h.settle()
	if slices.Contains(h.app.objectTabs(h.app.detail), tabAppDeploys) {
		t.Error("a workload of a multi-workload application has no Deploys tab")
	}
	if h.app.appSingleScope(h.app.detail) != nil {
		t.Error("no single-workload scope")
	}
}

func TestAppSingleWorkloadNoDeliveriesNoDeploys(t *testing.T) {
	h := newHarness(t)
	h.route("/api/applications", appsFixture())
	h.route("/api/applications/history", map[string]any{})
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("db/app/db")
	h.tt.Frame()
	h.settle()
	if !h.app.appEmbedsDetail() {
		t.Fatal("db opens on its StatefulSet")
	}
	if slices.Contains(h.app.objectTabs(h.app.detail), tabAppDeploys) {
		t.Error("without a delivery source there is no Deploys tab")
	}
	h.wantNoTexts("no lead without other environments", "Environments")
}
