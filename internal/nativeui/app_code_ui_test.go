package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// acSource is one workload's /source answer running revision.
func acSource(name, revision string) map[string]any {
	return map[string]any{
		"workload": map[string]any{"group": "apps", "kind": "Deployment", "name": name},
		"images": []any{map[string]any{"container": "app", "kind": "container", "image": "ghcr.io/acme/" + name + ":1", "pods": 1, "provenance": "read",
			"digest": "sha256:" + strings.Repeat(revision[:1], 64), "platform": "linux/amd64",
			"source": map[string]any{"revision": map[string]any{"value": revision, "from": "oci-label"}, "repository": map[string]any{"value": acRepo, "from": "oci-label"}}}},
		"templateContainers": []string{"app"},
	}
}

func appCodeHarness(t *testing.T, revs map[string]string) *harness {
	t.Helper()
	h := newHarness(t)
	h.tt.SetSize(1440, 1200)
	h.route("/api/applications", appFamilyFixture())
	h.route("/api/applications/history", map[string]any{})
	for _, env := range []string{"dev", "staging", "prod"} {
		for _, name := range []string{"billing", "billing-worker"} {
			path := "/api/workloads/deployments/billing-" + env + "/" + name + "/source"
			switch rev := revs[env]; rev {
			case "denied":
				h.route(path, func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
				})
			default:
				h.route(path, acSource(name, rev))
			}
		}
	}
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("billing-dev/app/billing")
	h.tt.Frame()
	h.settle()
	return h
}

func TestAppEnvironmentsPanel(t *testing.T) {
	h := appCodeHarness(t, map[string]string{"dev": acShaA, "staging": acShaB, "prod": acShaA})
	h.wantTexts("the panel", "Environments", "acme/api", "staging runs different code from dev", "viewing",
		"2 workloads ·", "aaaaaaa", "bbbbbbb", "same code", "differs", "Open", "Healthy · 2/2 ready", "Degraded · 2/3 ready")
	// Two workloads differ, so no single compare link for the environment;
	// each workload row has its own.
	h.wantNoTexts("one link per workload", "differs · compare")
	h.wantTexts("the grid", "WORKLOAD", "DEV", "STAGING", "PROD", "staging differs", "compare staging")
	h.wantTexts("the code fact and column", "CODE")
	h.wantTexts("the version still shows", "2.0.0")
	if h.app.apps.code.notCompared != 0 {
		t.Error("six workloads are compared")
	}
	h.click("Open")
	if h.app.apps.open != "billing-staging/app/billing" {
		t.Errorf("Open switches environment, open is %q", h.app.apps.open)
	}
}

func TestAppEnvironmentsPanelDenied(t *testing.T) {
	h := appCodeHarness(t, map[string]string{"dev": acShaA, "staging": acShaA, "prod": "denied"})
	h.wantTexts("a denied environment", "You can't read this environment's Pods", "same code")
	h.wantNoTexts("no verdict on a denied side", "differs")
}

func TestAppWorkloadOpensInsideTheApp(t *testing.T) {
	h := appCodeHarness(t, map[string]string{"dev": acShaA, "staging": acShaA, "prod": acShaA})
	r := h.app.apps.openRow()
	var worker appWorkload
	for _, w := range r.Workloads {
		if w.Name == "billing-worker" {
			worker = w
		}
	}
	h.app.appSelectWorkload(worker)
	h.tt.Frame()
	h.settle()
	if !h.app.appEmbedsDetail() || h.app.page != pageApplications || h.app.apps.open != r.Key {
		t.Fatalf("the workload shows inside the app: embeds %v page %q open %q", h.app.appEmbedsDetail(), h.app.page, h.app.apps.open)
	}
	h.wantTexts("the app frame stays", "ENVIRONMENT", "billing-worker")
	h.app.objectBack()
	h.settle()
	if h.app.detail != nil || h.app.apps.scope != "" || h.app.apps.open != r.Key {
		t.Errorf("back returns to app scope: detail %v scope %q", h.app.detail != nil, h.app.apps.scope)
	}
	h.wantTexts("app scope", "Environments", "Workloads")
}

func TestAppWorkloadScopeFollowsEnvironment(t *testing.T) {
	h := appCodeHarness(t, map[string]string{"dev": acShaA, "staging": acShaA, "prod": acShaA})
	r := h.app.apps.openRow()
	h.app.appSelectWorkload(r.Workloads[1])
	h.settle()
	from := h.app.apps.scope
	h.app.switchAppInstance("billing-prod/app/billing")
	h.settle()
	if h.app.apps.open != "billing-prod/app/billing" || !h.app.appEmbedsDetail() || h.app.detail.namespace != "billing-prod" {
		t.Fatalf("the env switch keeps the workload: open %q scope %q (was %q)", h.app.apps.open, h.app.apps.scope, from)
	}
}

func TestAppTagOwnership(t *testing.T) {
	node := func(id, kind, name string) map[string]any {
		return map[string]any{"id": id, "kind": kind, "name": name, "data": map[string]any{"namespace": "ns", "apiVersion": cond(kind == "Deployment" || kind == "ReplicaSet", "apps/v1", "v1")}}
	}
	edge := func(s, d, typ string) map[string]any {
		return map[string]any{"id": s + ">" + d, "source": s, "target": d, "type": typ}
	}
	var topo Topology
	decodeInto(t, map[string]any{
		"nodes": []any{node("d/api", "Deployment", "api"), node("rs/api", "ReplicaSet", "api-1"), node("p/api", "Pod", "api-1-x"),
			node("svc/api", "Service", "api"), node("ing/api", "Ingress", "api"), node("d/worker", "Deployment", "worker"),
			node("cm/shared", "ConfigMap", "shared"), node("app/argo", "Application", "api"), node("cm/alone", "ConfigMap", "alone")},
		"edges": []any{edge("d/api", "rs/api", "manages"), edge("rs/api", "p/api", "manages"), edge("svc/api", "p/api", "exposes"),
			edge("ing/api", "svc/api", "routes-to"), edge("cm/shared", "d/api", "configures"), edge("cm/shared", "d/worker", "configures"),
			edge("app/argo", "d/api", "manages")},
	}, &topo)
	seeds := []appWorkload{{Kind: "Deployment", Group: "apps", Namespace: "ns", Name: "api"}, {Kind: "Deployment", Group: "apps", Namespace: "ns", Name: "worker"}}
	stamps, colors := appTagOwnership(topo, seeds)
	api, worker := appWorkloadScopeKey(seeds[0]), appWorkloadScopeKey(seeds[1])
	if colors[api] != 0 || colors[worker] != 1 {
		t.Errorf("colours follow the seed order: %v", colors)
	}
	for id, want := range map[string]string{"d/api": api, "rs/api": api, "p/api": api, "svc/api": api, "ing/api": api, "d/worker": worker, "cm/shared": "", "app/argo": "", "cm/alone": ""} {
		if got := stamps[id].owner; got != want {
			t.Errorf("%s owner %q, want %q", id, got, want)
		}
	}
	if st := stamps["cm/shared"]; len(st.focus) != 2 || st.color != -1 {
		t.Errorf("a shared ConfigMap focuses both: %+v", st)
	}
	if st := stamps["app/argo"]; len(st.focus) != 1 || st.lit(worker) || !st.lit(api) || st.lit(appNeutralOwner) == false {
		t.Errorf("a GitOps manager stays neutral but lights with its workload: %+v", st)
	}
}

func TestAppTopologyLegend(t *testing.T) {
	h := appCodeHarness(t, map[string]string{"dev": acShaA, "staging": acShaA, "prod": acShaA})
	h.route("/api/topology", map[string]any{
		"nodes": []any{
			map[string]any{"id": "deployment/billing-dev/billing", "kind": "Deployment", "name": "billing", "status": "healthy", "data": map[string]any{"namespace": "billing-dev", "apiVersion": "apps/v1"}},
			map[string]any{"id": "deployment/billing-dev/billing-worker", "kind": "Deployment", "name": "billing-worker", "status": "healthy", "data": map[string]any{"namespace": "billing-dev", "apiVersion": "apps/v1"}},
			map[string]any{"id": "configmap/billing-dev/shared", "kind": "ConfigMap", "name": "shared", "status": "healthy", "data": map[string]any{"namespace": "billing-dev"}},
		},
		"edges": []any{
			map[string]any{"id": "e1", "source": "configmap/billing-dev/shared", "target": "deployment/billing-dev/billing", "type": "configures"},
			map[string]any{"id": "e2", "source": "configmap/billing-dev/shared", "target": "deployment/billing-dev/billing-worker", "type": "configures"},
		},
	})
	h.app.selectAppTab(h.app.apps.openRow(), "topology")
	h.settle()
	h.wantTexts("the legend", "Workloads", "Deployment · 1/1", "Shared / unscoped")
	var worker TopoNode
	for _, n := range h.app.apps.topo.data.Nodes {
		if n.Name == "billing-worker" {
			worker = n
		}
	}
	if !h.app.appTopoOpen(h.app.apps.topo, worker) {
		t.Fatal("a workload's card opens it")
	}
	h.settle()
	if !h.app.appEmbedsDetail() || h.app.detail.name != "billing-worker" {
		t.Error("clicking a workload of the app opens it inside the app")
	}
}

func TestKagentNeedsANewerRadar(t *testing.T) {
	h := newHarness(t)
	h.route("/api/capabilities", map[string]any{"exec": true})
	h.api.mu.Lock()
	h.api.kagent = "on"
	h.api.mu.Unlock()
	h.app.post(h.app.refreshCluster)
	h.settle()
	h.app.showPage(pageKagent)
	h.tt.Frame()
	h.settle()
	h.wantTexts("an older Radar", "kagent workspace needs a newer Radar", "This Radar keeps the existing Agents list and drawer.", "Open Agents")
	h.click("Open Agents")
	if h.app.page != "" || h.app.item.Kind != "Agent" || h.app.item.Group != "kagent.dev" && h.app.item.Group != "api.kagent.dev" {
		t.Errorf("opened %q %+v", h.app.page, h.app.item)
	}
	h.app.caps[""] = &capsEntry{failed: true}
	h.app.showPage(pageKagent)
	h.settle()
	h.wantTexts("capabilities unread", "Could not check kagent workspace support")
}

func decodeInto(t *testing.T, v any, out any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
}

func TestAppCodeReadLimit(t *testing.T) {
	data := appFamilyFixture()
	data.Applications = data.Applications[:2]
	for i := range data.Applications {
		r := &data.Applications[i]
		w := r.Workloads[0]
		r.Workloads = nil
		for n := range 13 {
			w.Name = fmt.Sprintf("svc-%02d", n)
			r.Workloads = append(r.Workloads, w)
		}
	}
	h := newHarness(t)
	h.tt.SetSize(1440, 1200)
	h.route("/api/applications", data)
	h.route("/api/applications/history", map[string]any{})
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("billing-dev/app/billing")
	h.tt.Frame()
	h.settle()
	cv := h.app.apps.code
	if cv.notCompared != appCodeMax || len(cv.reads) != 13 {
		t.Fatalf("only the viewed environment is read past the limit: %d reads, notCompared %d", len(cv.reads), cv.notCompared)
	}
	h.wantTexts("the note", "Code isn't compared for apps with more than 24 workloads across environments. Open a workload to see its commit.", "13 workloads")
}
