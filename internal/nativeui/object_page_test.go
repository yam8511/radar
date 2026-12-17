package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/trace"
)

func samples(values ...float64) []any {
	start := time.Now().Add(-time.Hour).Unix()
	var out []any
	for i, v := range values {
		out = append(out, map[string]any{"timestamp": start + int64(i)*600, "value": v})
	}
	return out
}

func series(pod string, values ...float64) map[string]any {
	return map[string]any{"labels": map[string]any{"pod": pod}, "dataPoints": samples(values...)}
}

func webTrace(tested bool) map[string]any {
	t := map[string]any{
		"subject": map[string]any{"kind": "Service", "namespace": "default", "name": "web"},
		"verdict": "healthy", "brokenAt": -1,
		"upstreams": []any{map[string]any{"resource": map[string]any{"kind": "Ingress", "group": "networking.k8s.io", "namespace": "default", "name": "front"}, "edge": "routes",
			"findings": []any{}, "config": map[string]any{"hostnames": []any{"web.example.com"}}}},
		"downstream": []any{
			map[string]any{"resource": map[string]any{"kind": "Service", "namespace": "default", "name": "web"}, "edge": "entry", "findings": []any{},
				"config": map[string]any{"serviceType": "ClusterIP", "ports": []any{map[string]any{"name": "http", "port": 80, "targetPort": "8080"}}}},
			map[string]any{"resource": map[string]any{"kind": "Pods", "namespace": "default", "name": "app=web"}, "edge": "selects", "meta": map[string]any{"ready": 1, "selected": 2},
				"findings": []any{map[string]any{"code": "problem:CrashLoopBackOff", "severity": "warning", "message": "web-2 keeps crashing"}},
				"config":   map[string]any{"pods": []any{map[string]any{"name": "web-1", "ready": true}, map[string]any{"name": "web-2", "ready": false}}}},
		},
	}
	if tested {
		t["headline"] = "Reached via API server - not live traffic"
		t["coverage"] = map[string]any{"tested": 1, "passed": 1, "failed": 0, "skipped": 1}
		t["routes"] = []any{map[string]any{"route": "web:80", "target": "web:80", "outcome": "verified", "confidence": "indirect", "evidence": "HTTP 200",
			"inClusterRequest": map[string]any{"protocol": "http", "scheme": "http", "path": "/", "host": "web.example.com"},
			"byVantage":        []any{map[string]any{"vantage": "local", "path": "apiserver", "outcome": "verified", "evidence": "HTTP 200 OK"}}}}
		t["notTested"] = []any{map[string]any{"route": "web:9090", "reason": "UDP ports can't be tested", "reasonClass": "coverage"}}
	}
	return t
}

// webDeployment opens the Deployment web, with everything its page reads.
func webDeployment(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	obj := deploymentFixture("default", "web", 2, "nginx:1.27")
	obj["resource"].(map[string]any)["status"] = map[string]any{"replicas": 2, "readyReplicas": 1, "updatedReplicas": 2, "availableReplicas": 1}
	obj["relationships"] = map[string]any{
		"services":  []any{map[string]any{"kind": "Service", "namespace": "default", "name": "web"}},
		"ingresses": []any{map[string]any{"kind": "Ingress", "group": "networking.k8s.io", "namespace": "default", "name": "front"}},
	}
	h.route("/api/resources/deployments/default/web", obj)
	now := time.Now().UTC()
	h.route("/api/workloads/deployments/default/web/pods", map[string]any{"pods": []any{
		map[string]any{"name": "web-1", "containers": []any{"app"}, "ready": true, "phase": "Running", "healthLevel": "healthy", "createdAt": now.Add(-time.Hour).Format(time.RFC3339)},
		map[string]any{"name": "web-2", "containers": []any{"app"}, "ready": false, "phase": "Running", "healthLevel": "unhealthy", "reason": "CrashLoopBackOff", "restartCount": 7, "createdAt": now.Add(-time.Hour).Format(time.RFC3339)},
	}})
	h.route("/api/workloads/deployments/default/web/history", map[string]any{"events": []any{
		map[string]any{"id": "e1", "timestamp": now.Add(-10 * time.Minute).Format(time.RFC3339), "kind": "Pod", "namespace": "default", "name": "web-2", "eventType": "Warning", "reason": "BackOff", "message": "back-off restarting failed container", "source": "k8s_event"},
		map[string]any{"id": "e2", "timestamp": now.Add(-30 * time.Minute).Format(time.RFC3339), "kind": "Deployment", "namespace": "default", "name": "web", "eventType": "update", "source": "informer"},
	}})
	h.route("/api/issues/resource/Deployment/default/web", []any{map[string]any{
		"id": "i1", "kind": "Deployment", "group": "apps", "namespace": "default", "name": "web", "severity": "critical", "reason": "CrashLoopBackOff", "message": "web-2 keeps crashing"}})
	h.route("/api/audit/resource/Deployment/default/web", []any{map[string]any{
		"kind": "Deployment", "namespace": "default", "name": "web", "checkID": "noLimits", "category": "Efficiency", "severity": "warning", "message": "No memory limit is set"}})
	h.route("/api/prometheus/status", map[string]any{"available": true, "connected": true})
	h.route("/api/prometheus/resources/Deployment/default/web", func(w http.ResponseWriter, r *http.Request) {
		unit := map[string]string{"cpu": "cores", "memory": "bytes", "restarts": "restarts"}[r.URL.Query().Get("category")]
		_ = json.NewEncoder(w).Encode(map[string]any{"unit": firstNonEmpty(unit, "bytes/s"), "result": map[string]any{"series": []any{series("web-1", 0.1, 0.2, 0.15, 0.3, 0.2, 0.25), series("web-2", 0.05, 0.1, 0.1, 0.12, 0.2, 0.1)}}})
	})
	h.route("/api/prometheus/workload/Deployment/default/web", map[string]any{
		"state": "ready", "source": "istio", "sources": []any{map[string]any{"id": "istio", "label": "Istio", "state": "ready"}}, "pods": 2, "podsTotal": 2,
		"panels": map[string]any{
			"requests": map[string]any{"state": "ready", "unit": "req/s", "series": []any{map[string]any{"labels": map[string]any{}, "dataPoints": samples(1, 2, 3, 2, 4, 5)}}},
			"cpu":      map[string]any{"state": "ready", "unit": "cores", "series": []any{series("web-1", 0.1, 0.2, 0.15, 0.3, 0.2, 0.25)}},
			"memory":   map[string]any{"state": "ready", "unit": "bytes", "series": []any{series("web-1", 1e8, 1.1e8, 1.2e8, 1.2e8, 1.3e8, 1.25e8)}},
		},
	})
	h.route("/api/prometheus/rightsizing/Deployment/default/web", map[string]any{
		"kind": "Deployment", "namespace": "default", "name": "web", "window": "7d", "source": "prometheus", "ownerCoverage": "ksm_history", "replicas": 2, "sampleAvailable": true,
		"rows": []any{map[string]any{"decision": map[string]any{}, "container": "app", "resource": "cpu", "fit": "over", "confidence": "high", "currentRequest": "1", "currentRequestValue": 1,
			"recommendedRequest": "300m", "recommendedRequestValue": 0.3, "observed": map[string]any{"statistic": "p95", "value": 0.25}, "sampleCount": 100, "expectedSamples": 100, "coverage": 1}},
	})
	h.route("/api/opencost/workload/Deployment/default/web", map[string]any{"available": true, "source": "opencost", "currency": "USD", "window": "1h",
		"current": map[string]any{"name": "web", "kind": "Deployment", "hourlyCost": 0.1, "cpuCost": 0.06, "memoryCost": 0.04, "replicas": 2, "cpuUsageAvailable": true, "cpuAllocationUse": 40, "cpuUsageCost": 0.024}})
	h.route("/api/opencost/workload/Deployment/default/web/trend", map[string]any{"available": true, "source": "opencost", "currency": "USD", "range": "24h", "windowTotalCost": 2.4, "dataPoints": samples(0.1, 0.1, 0.12, 0.1, 0.09, 0.1)})
	h.route("/api/trace/Service/default/web", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(webTrace(r.URL.Query().Get("probe") == "true"))
	})
	h.route("/api/trace/Service/default/web/probe-in-cluster/capability", map[string]any{"allowed": true, "cluster": "kind-demo", "namespace": "default", "maxProbes": 5})
	h.list("deployments.apps", obj["resource"].(map[string]any))
	h.click("web")
	if h.app.detail == nil || h.app.detail.name != "web" {
		t.Fatalf("the Deployment did not open: %+v", h.app.detail)
	}
	return h
}

func (h *harness) page(tab string) {
	h.t.Helper()
	h.app.openFull(tab)
	h.tt.Frame()
	h.settle()
	if h.app.detail.tab != tab {
		h.t.Fatalf("on tab %q, want %q of %q", h.app.detail.tab, tab, h.app.objectTabs(h.app.detail))
	}
}

func TestFullViewOpensFromTheDrawerAndGoesBack(t *testing.T) {
	h := webDeployment(t)
	h.click("Open full view")
	if !h.app.detail.full {
		t.Fatal("the page did not open")
	}
	want := []string{tabOverview, tabSpec, tabTopology, tabHistory, tabLogs, tabMetrics, tabReach, tabCost, tabYAML}
	if got := h.app.objectTabs(h.app.detail); !slices.Equal(got, want) {
		t.Errorf("tabs %q, want %q", got, want)
	}
	h.wantTexts("the summary", "web-2", "CrashLoopBackOff")

	h.app.openRef("Pod", "", "default", "web-1")
	h.tt.Frame()
	h.settle()
	if d := h.app.detail; !d.full || d.name != "web-1" || len(h.app.trail) != 1 {
		t.Fatalf("opening a Pod: full %v, %q, trail %d", d.full, d.name, len(h.app.trail))
	}
	h.click("Back to Deployment web")
	if d := h.app.detail; !d.full || d.name != "web" || len(h.app.trail) != 0 {
		t.Fatalf("going back: full %v, %q, trail %d", d.full, d.name, len(h.app.trail))
	}
	h.app.objectBack()
	h.settle()
	if h.app.detail == nil || h.app.detail.full {
		t.Error("the last step back does not return to the drawer")
	}
}

func TestDrawerShowsWhatRadarFound(t *testing.T) {
	h := webDeployment(t)
	h.wantTexts("the overview", "web-2 keeps crashing", "Trace network path")
	h.click("Trace the traffic path →")
	if d := h.app.detail; !d.full || d.tab != tabReach {
		t.Errorf("the link leads to full %v, tab %q", d.full, d.tab)
	}
}

func TestObjectTabsShowTheirData(t *testing.T) {
	h := webDeployment(t)
	for _, x := range []struct {
		tab   string
		texts []string
	}{
		{tabSpec, []string{"nginx:1.27"}},
		{tabHistory, []string{"BackOff"}},
		{tabMetrics, []string{"Requests / sec", "Network and storage"}},
		{tabCost, []string{"Historical compute cost", "SPEND OVER 24H", "~$2.40", "$73.00/mo", "300m"}},
	} {
		h.page(x.tab)
		h.wantTexts(x.tab, x.texts...)
	}
}

func TestMetricsTabWithoutAStore(t *testing.T) {
	h := webDeployment(t)
	h.route("/api/prometheus/status", map[string]any{"available": false, "connected": false})
	asked := 0
	h.answer("POST /api/prometheus/connect", func(string) (int, any) {
		asked++
		return http.StatusOK, map[string]any{"available": false, "connected": false}
	})
	h.page(tabMetrics)
	h.wantNoTexts("no store", "Requests / sec")
	if asked != 1 {
		t.Errorf("Radar was asked to look for a store %d times, want once", asked)
	}
	h.app.loadProm(h.app.detail)
	h.settle()
	if asked != 1 {
		t.Errorf("a refresh looked for a store again")
	}
}

func TestReachabilityTestsThePath(t *testing.T) {
	h := webDeployment(t)
	h.page(tabReach)
	v := h.app.detail.reach
	h.until("the test", func() bool { return v.tested != nil && v.static != nil && v.cap != nil })
	h.settle()
	if v.stale {
		t.Error("the test of an unchanged cluster counts as outdated")
	}
	h.wantTexts("the verdict", "Reached via API server - not live traffic", "web:80", "Verified", "via API server", "UDP ports can't be tested", "1 got through · 1 couldn't be tried", "web-2 keeps crashing")

	h.click("Test in-cluster")
	h.wantTexts("the consent", "Run in-cluster reachability test?", "  → GET http://web:80/ (Host: web.example.com)", "  → 1 path with no derivable request")
	if n := len(h.postsOf("/api/trace/Service/default/web/in-cluster")); n != 0 {
		t.Fatal("Pods were asked for before the user agreed")
	}
	h.answer("POST /api/trace/Service/default/web/in-cluster", func(string) (int, any) {
		return http.StatusOK, map[string]any{"trace": webTrace(true), "inClusterTests": []any{map[string]any{"route": "web:80", "status": "image pull failed", "fallbackCommand": "kubectl run probe"}}}
	})
	h.app.detail.reach.consent = false
	h.app.runInCluster(h.app.detail)
	h.until("the run", func() bool { return !v.inRunning })
	h.settle()
	h.wantTexts("the note", "In-cluster test couldn't run", "image pull failed", "kubectl run probe")

	changed := webTrace(false)
	changed["downstream"].([]any)[1].(map[string]any)["meta"] = map[string]any{"ready": 0, "selected": 2}
	h.route("/api/trace/Service/default/web", changed)
	h.app.loadTrace(h.app.detail)
	h.until("the change", func() bool { return v.stale })
	h.settle()
	h.wantTexts("the outdated test", "Cluster state changed since this test")
	h.wantNoTexts("the outdated test", "Verified")
}

func TestTraceStateIgnoresWhatATestAdds(t *testing.T) {
	read := func(v map[string]any) *trace.Trace {
		b, _ := json.Marshal(v)
		var out trace.Trace
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return &out
	}
	static, tested := read(webTrace(false)), read(webTrace(true))
	tested.Downstream[0].Findings = append(tested.Downstream[0].Findings, trace.Finding{Code: "probe:diverge", Severity: "warning"})
	if traceState(static) != traceState(tested) {
		t.Errorf("a test changes the state:\n%s\n%s", traceState(static), traceState(tested))
	}
	tested.Downstream[0].Config.Selector = map[string]string{"app": "other"}
	if traceState(static) == traceState(tested) {
		t.Error("a new selector goes unnoticed")
	}
}

func TestInClusterConsentNamesWhatItSends(t *testing.T) {
	tr := &trace.Trace{NotTested: []trace.RouteSkip{{Route: "udp"}}}
	for i := range 8 {
		tr.Routes = append(tr.Routes, trace.RouteResult{Route: fmt.Sprint("r", i), Target: fmt.Sprintf("svc:%d", i), InClusterRequest: &trace.ProbeRequest{Protocol: "http", Scheme: "http", Path: "/ok"}})
	}
	tr.Routes[0].InClusterRequest = &trace.ProbeRequest{Protocol: "tcp"}
	lines, sends := consentLines(tr, &probeCapability{Namespace: "default", MaxProbes: 5}, "/custom")
	text := strings.Join(lines, "\n")
	for _, want := range []string{"Declared:  9 paths", "Will run:  5 requests, one Pod each", "TCP connection to svc:0", "GET http://svc:1/custom", "…and 2 more", "3 beyond the 5-Pod limit"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if !sends {
		t.Error("nothing would be sent")
	}
	if _, sends := consentLines(&trace.Trace{}, &probeCapability{}, "/"); sends {
		t.Error("a trace without requests sends some")
	}
}

func TestVolumeAndAutoscalerCharts(t *testing.T) {
	h := newHarness(t)
	h.route("/api/prometheus/status", map[string]any{"available": true, "connected": true})
	h.route("/api/prometheus/pvc/default/data", map[string]any{"used": 80 << 30, "capacity": 100 << 30, "ratio": 0.8, "hasData": true, "status": "available"})
	h.route("/api/prometheus/hpa/default/web", map[string]any{
		"current": map[string]any{"series": []any{series("", 2, 2, 3, 3)}}, "desired": map[string]any{"series": []any{series("", 2, 3, 3, 4)}}})
	h.route("/api/resources/persistentvolumeclaims/default/data", map[string]any{"resource": map[string]any{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]any{"name": "data", "namespace": "default"}, "spec": map[string]any{}, "status": map[string]any{"phase": "Bound"}}})
	h.route("/api/resources/horizontalpodautoscalers/default/web", map[string]any{"resource": map[string]any{
		"apiVersion": "autoscaling/v2", "kind": "HorizontalPodAutoscaler", "metadata": map[string]any{"name": "web", "namespace": "default"}, "spec": map[string]any{"maxReplicas": 5}, "status": map[string]any{}}})
	h.app.openRef("PersistentVolumeClaim", "", "default", "data")
	h.tt.Frame()
	h.settle()
	if d := h.app.detail; d == nil || d.prom == nil || d.prom.pvc.data == nil {
		t.Fatalf("the volume's use was not read: %q", h.tt.Texts())
	}
	h.wantTexts("the volume", "80%")
	h.app.openRef("HorizontalPodAutoscaler", "autoscaling", "default", "web")
	h.tt.Frame()
	h.settle()
	if d := h.app.detail; d == nil || d.prom == nil || d.prom.hpa.data == nil {
		t.Fatalf("the replica history was not read: %q", h.tt.Texts())
	}
}

func TestPageFollowsItsPods(t *testing.T) {
	h := webDeployment(t)
	h.page(tabOverview)
	before := h.api.hits("/api/workloads/deployments/default/web/pods")
	h.app.applyChanges(changeBatch{kinds: map[string]bool{"Pod": true}, objects: map[string]bool{"Pod/default/other-1": true}})
	h.settle()
	if n := h.api.hits("/api/workloads/deployments/default/web/pods"); n != before {
		t.Errorf("another workload's Pod made the page read again (%d, then %d)", before, n)
	}
	h.app.applyChanges(changeBatch{kinds: map[string]bool{"Pod": true}, objects: map[string]bool{"Pod/default/web-9": true}})
	h.settle()
	if n := h.api.hits("/api/workloads/deployments/default/web/pods"); n != before+1 {
		t.Errorf("a new Pod of the workload: %d reads, want %d", n, before+1)
	}
}

func TestWorkloadPageListsItsPods(t *testing.T) {
	h := webDeployment(t)
	h.page(tabOverview)
	h.click("View in list")
	f := h.app.lst.filter(h.app.item)
	if h.app.detail != nil || h.app.item.Kind != "Pod" || f.ownerKind != "Deployment" || f.ownerName != "web" {
		t.Errorf("detail %v, list of %s owned by %s %s", h.app.detail != nil, h.app.item.Kind, f.ownerKind, f.ownerName)
	}
}

func TestWorkloadWithoutHTTPMetrics(t *testing.T) {
	h := webDeployment(t)
	h.route("/api/prometheus/workload/Deployment/default/web", map[string]any{"state": "ready",
		"sources": []any{map[string]any{"id": "istio", "label": "Istio", "state": "unavailable"}, map[string]any{"id": "beyla", "label": "Beyla", "state": "unavailable"}},
		"panels":  map[string]any{"requests": map[string]any{"state": "unavailable", "reason": "No HTTP metrics matched", "series": []any{}}}})
	h.page(tabMetrics)
	h.wantTexts("the requests", "No usable HTTP metrics in this window", "No HTTP metrics matched")
	h.wantNoTexts("the requests", "Requests / sec", "Latency · p50 / p95")
}
