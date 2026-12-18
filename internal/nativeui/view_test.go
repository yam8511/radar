package nativeui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/prometheus"
	"github.com/skyhook-io/radar/pkg/opencost"
	"github.com/skyhook-io/radar/pkg/traffic"
)

// fakeAPI answers the routes the window reads, as Radar's server would.
type fakeAPI struct {
	mu             sync.Mutex
	trafficSources *traffic.SourcesResponse
	costSummary    *opencost.CostSummary
	rsScan         *prometheus.RightsizingScanResponse // the scope's last scan; POST stores rightsizingFixture
	promMissing    bool
	switched       []string
	nsPicks        []string
	listHits       map[string]int
	gets           map[string]int
	push           chan string // frames written to open event streams
	forwards       []map[string]any
	writeConn      []string // X-Radar-Connection of each write
	logQuery       []string
	writes         []recordedWrite
	restartCode    string
	depRV          string
	topoViews      []string
	upgradeTargets []string
	giteaUnset     bool
	giteaRunning   bool
	velero         bool
	veleroPaused   bool
	cnpg           bool
	cnpgSuspended  bool
	capacity       string
	kagent         string // "" none, "on" installed, "denied" Agents unreadable
	kagentSessions string // "" not configured, "on" connected
	sandbox        string // "" none, "on", "controllerDown", "sandboxesDenied"
	substrate      string // "" none, "on", "notConfigured"
	substrateQuery string
	helmUntracked  bool // the web release has no recorded chart source until one is put
	aiConsented    map[string]bool
	aiStatus       string          // the run's status once its stream has been read
	denied         map[string]bool // "exec/<namespace>" or "helmWrite/<namespace>" the capabilities refuse
	capsAsked      []string        // the namespace of each capabilities read
	theme          string          // the theme saved in /api/settings
	themePuts      []string
	localShell     bool           // Radar opens shells on this machine
	gpu            bool           // the cluster has GPUs
	routes         map[string]any // extra GET answers a test adds, by path
	// answers replaces the answer of one write, keyed by "METHOD path".
	answers     map[string]func(body string) (int, any)
	gpuDevQuery url.Values // the last devices read
	// installEvents is what the install stream sends, one JSON object each.
	installEvents []string
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{listHits: map[string]int{}, gets: map[string]int{}, push: make(chan string, 8)}
}

func (f *fakeAPI) hits(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[path]
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	// As the server's host guard on a loopback-only listener does.
	if host, _, _ := strings.Cut(r.Host, ":"); host != "127.0.0.1" && host != "localhost" {
		w.WriteHeader(http.StatusForbidden)
		write(map[string]any{"error": "loopback-only Radar requires a loopback request Host"})
		return
	}
	p := r.URL.Path
	if p == "/api/events/stream" {
		f.stream(w, r)
		return
	}
	if p == "/api/diagnose/runs/run-1/stream" {
		f.aiStream(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets[p]++
	if r.Method != http.MethodGet {
		f.writeConn = append(f.writeConn, r.Header.Get("X-Radar-Connection"))
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.writes = append(f.writes, recordedWrite{method: r.Method, path: p, query: r.URL.Query(), body: string(body)})
	}
	if p == "/mcp" || p == "/api/agents" || strings.HasPrefix(p, "/api/diagnose/") {
		f.serveAI(w, r, p)
		return
	}
	if answer, ok := f.answers[r.Method+" "+p]; ok {
		status, v := answer(f.writes[len(f.writes)-1].body)
		if evs, ok := v.(sseEvents); ok {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(status)
			for _, ev := range evs {
				fmt.Fprintf(w, "data: %s\n\n", ev)
			}
			return
		}
		w.WriteHeader(status)
		write(v)
		return
	}
	if v, ok := f.routes[p]; ok && r.Method == http.MethodGet {
		if fn, ok := v.(func(http.ResponseWriter, *http.Request)); ok {
			fn(w, r)
			return
		}
		write(v)
		return
	}
	switch {
	case p == "/api/connection":
		write(map[string]any{"state": "connected", "context": "kind-demo", "connectionId": "conn-1"})
	case p == "/api/settings" && r.Method == http.MethodPut:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if th, ok := body["theme"].(string); ok {
			f.themePuts = append(f.themePuts, th)
		}
		write(map[string]any{})
	case p == "/api/settings":
		write(map[string]any{"theme": f.theme, "pinnedKinds": []map[string]any{{"name": "deployments", "kind": "Deployment", "group": "apps"}}})
	case p == "/api/resource-counts":
		write(map[string]any{"counts": map[string]int{"Pod": 2, "apps/Deployment": 1, "Service": 0}, "unavailable": []string{"coordination.k8s.io/Lease"}})
	case p == "/api/capabilities":
		ns := r.URL.Query().Get("namespace")
		f.capsAsked = append(f.capsAsked, ns)
		write(map[string]any{"exec": !f.denied["exec/"+ns], "helmWrite": !f.denied["helmWrite/"+ns], "localTerminal": f.localShell, "features": map[string]any{"kagentWorkspace": true}})
	case p == "/api/contexts":
		write([]map[string]any{{"name": "kind-demo", "isCurrent": true}, {"name": "prod"}})
	case strings.HasPrefix(p, "/api/contexts/") && r.Method == http.MethodPost:
		f.switched = append(f.switched, strings.TrimPrefix(p, "/api/contexts/"))
		write(map[string]any{"status": "ok"})
	case p == "/api/sessions":
		write(map[string]any{"portForwards": 0, "execSessions": 0})
	case p == "/api/cluster/namespace-scope", p == "/api/cluster/namespace":
		if r.Method == http.MethodPost {
			var body struct{ Namespaces []string }
			_ = json.Unmarshal([]byte(f.writes[len(f.writes)-1].body), &body)
			f.nsPicks = body.Namespaces
		}
		write(map[string]any{"actives": f.nsPicks, "context": "kind-demo", "accessibleNamespaces": []string{"default", "kube-system"}, "authoritative": true, "canClearNamespace": true})
	case p == "/api/namespaces":
		write([]map[string]any{{"name": "default"}, {"name": "kube-system"}})
	case p == "/api/api-resources":
		res := []map[string]any{
			{"group": "cert-manager.io", "version": "v1", "kind": "Certificate", "name": "certificates", "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}},
		}
		if f.cnpg {
			for _, k := range [][2]string{{"Cluster", "clusters"}, {"Backup", "backups"}, {"ScheduledBackup", "scheduledbackups"}, {"Pooler", "poolers"}} {
				res = append(res, map[string]any{"group": "postgresql.cnpg.io", "version": "v1", "kind": k[0], "name": k[1], "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}})
			}
		}
		if f.kagent != "" {
			for _, k := range [][2]string{{"Agent", "agents"}, {"ModelConfig", "modelconfigs"}, {"RemoteMCPServer", "remotemcpservers"}, {"ModelProviderConfig", "modelproviderconfigs"}} {
				res = append(res, map[string]any{"group": cond(f.kagent == "legacy", "kagent.dev", "api.kagent.dev"), "version": "v1alpha3", "kind": k[0], "name": k[1], "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}})
			}
		}
		if f.substrate != "" {
			res = append(res, map[string]any{"group": "ate.dev", "version": "v1alpha1", "kind": "WorkerPool", "name": "workerpools", "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}})
		}
		if f.sandbox != "" {
			res = append(res, map[string]any{"group": "agents.x-k8s.io", "version": "v1beta1", "kind": "Sandbox", "name": "sandboxes", "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}})
			for _, k := range [][2]string{{"SandboxClaim", "sandboxclaims"}, {"SandboxWarmPool", "sandboxwarmpools"}, {"SandboxTemplate", "sandboxtemplates"}} {
				res = append(res, map[string]any{"group": "extensions.agents.x-k8s.io", "version": "v1beta1", "kind": k[0], "name": k[1], "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}})
			}
		}
		if f.velero {
			for _, k := range [][2]string{{"Schedule", "schedules"}, {"Backup", "backups"}, {"Restore", "restores"}, {"BackupStorageLocation", "backupstoragelocations"}} {
				res = append(res, map[string]any{"group": "velero.io", "version": "v1", "kind": k[0], "name": k[1], "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}})
			}
		}
		write(res)
	case p == "/api/resources/pods":
		f.listHits[r.URL.Query().Get("namespaces")]++
		write(map[string]any{
			"kind": "pods",
			"items": []any{
				pod("web-1", "default", "Running", ""),
				pod("api-1", "default", "Running", "CrashLoopBackOff"),
			},
			"coverage": map[string]any{"status": "complete", "scope": map[string]any{"type": "cluster"}, "gaps": []any{}},
		})
	case p == "/api/resources/certificates":
		if r.URL.Query().Get("group") != "cert-manager.io" {
			w.WriteHeader(http.StatusBadRequest)
			write(map[string]any{"error": "group missing"})
			return
		}
		write(map[string]any{"kind": "certificates", "items": []any{
			map[string]any{"metadata": map[string]any{"name": "tls-web", "namespace": "default", "uid": "c1"},
				"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}},
		}, "coverage": map[string]any{"status": "complete", "gaps": []any{}}})
	case p == "/api/resources/nodes":
		w.WriteHeader(http.StatusForbidden)
		write(map[string]any{"error": "nodes is forbidden"})
	case p == "/api/resources/pods/default/web-1":
		write(map[string]any{
			"resource": pod("web-1", "default", "Running", ""),
			"relationships": map[string]any{
				"owner":          map[string]any{"kind": "ReplicaSet", "namespace": "default", "name": "web-7d9f"},
				"services":       []any{map[string]any{"kind": "Service", "namespace": "default", "name": "web"}},
				"serviceAccount": map[string]any{"kind": "ServiceAccount", "namespace": "default", "name": "web", "state": "denied"},
				"ownership":      map[string]any{"complete": true},
			},
		})
	case p == "/api/resources/services/default/web":
		write(map[string]any{"resource": map[string]any{
			"metadata": map[string]any{"name": "web", "namespace": "default"},
			"spec":     map[string]any{"type": "ClusterIP", "clusterIP": "10.0.0.7"},
		}})
	case p == "/api/resources/services":
		write(map[string]any{"kind": "services", "items": []any{}, "coverage": map[string]any{"status": "complete", "gaps": []any{}}})
	case p == "/api/pods/default/web-1/logs/stream":
		f.logQuery = append(f.logQuery, r.URL.RawQuery)
		for _, l := range []string{"starting", "listening on :8080"} {
			fmt.Fprintf(w, "event: log\ndata: {\"timestamp\":\"2026-12-13T10:00:00Z\",\"content\":\"%s\",\"container\":\"app\"}\n\n", l)
		}
		fmt.Fprint(w, "event: end\ndata: {\"reason\":\"stream ended\"}\n\n")
	case p == "/api/portforwards/available/pod/default/web-1":
		write(map[string]any{"ports": []any{map[string]any{"port": 8080, "protocol": "TCP", "containerName": "app", "name": "http"}}})
	case p == "/api/portforwards" && r.Method == http.MethodGet:
		write(append([]map[string]any{}, f.forwards...))
	case p == "/api/portforwards" && r.Method == http.MethodPost:
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		fwd := map[string]any{"id": "pf-1", "namespace": req["namespace"], "podName": req["podName"], "podPort": req["podPort"], "localPort": 50123, "status": "running", "listenAddress": req["listenAddress"]}
		if port, ok := req["localPort"]; ok {
			fwd["localPort"] = port
		}
		f.forwards = append(f.forwards, fwd)
		write(fwd)
	case strings.HasPrefix(p, "/api/portforwards/") && r.Method == http.MethodDelete:
		f.forwards = nil
		write(map[string]any{"status": "stopped"})
	case p == "/api/applications":
		write(appsFixture())
	case p == "/api/applications/history":
		write(map[string]any{"summary": map[string]any{"state": "change", "title": "Upgraded to 1.4.2"}, "anchors": []any{map[string]any{"type": "helm", "title": "Helm upgrade", "status": "deployed", "revision": "7", "timestamp": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}}})
	case p == "/api/opencost/summary":
		if f.costSummary != nil {
			write(f.costSummary)
		} else {
			write(costSummaryFixture())
		}
	case p == "/api/prometheus/status":
		write(promStatus{Available: !f.promMissing, Connected: !f.promMissing})
	case p == "/api/prometheus/rightsizing/scan" && r.Method == http.MethodPost:
		scan := rightsizingFixture()
		f.rsScan = &scan
		write(f.rsScan)
	case p == "/api/prometheus/rightsizing/scan":
		write(f.rsScan)
	case p == "/api/opencost/application":
		write(appCostFixture())
	case p == "/api/opencost/application/trend":
		write(appCostTrendFixture())
	case p == "/api/opencost/nodes":
		write(costNodesFixture())
	case p == "/api/opencost/trend":
		write(costTrendFixture())
	case p == "/api/opencost/workloads":
		write(costWorkloadsFixture(r.URL.Query().Get("namespace")))
	case p == "/api/traffic/sources":
		if f.trafficSources != nil {
			write(f.trafficSources)
		} else {
			write(trafficSourcesFixture())
		}
	case p == "/api/traffic/connect":
		write(map[string]any{"connected": true})
	case p == "/api/traffic/flows":
		write(trafficFlowsFixture())
	case p == "/api/issues":
		write(issuesFixture())
	case strings.HasPrefix(p, "/api/issues/resource/"):
		write(issueCorrelationFixture(r.URL.Query().Get("correlate")))
	case p == "/api/dashboard":
		write(map[string]any{
			"cluster":        map[string]any{"name": "kind-demo", "platform": "kind", "version": "v1.31"},
			"health":         map[string]any{"warningEvents": 2},
			"problems":       []any{map[string]any{"kind": "Pod", "namespace": "default", "name": "web-1", "severity": "critical", "reason": "CrashLoopBackOff", "message": "back-off restarting"}},
			"resourceCounts": map[string]any{"pods": map[string]any{"total": 3, "running": 2, "failed": 1}, "nodes": map[string]any{"total": 1, "ready": 1}, "restricted": []string{"secrets"}},
			"recentChanges":  []any{map[string]any{"kind": "Deployment", "namespace": "default", "name": "web", "changeType": "update", "timestamp": "2026-12-01T00:00:00Z"}},
			"metrics":        map[string]any{"usageAvailable": true, "cpu": map[string]any{"usageMillis": 500, "requestsMillis": 1000, "capacityMillis": 4000, "usagePercent": 12, "requestPercent": 25}},
		})
	case p == "/api/topology":
		f.topoViews = append(f.topoViews, r.URL.Query().Get("view"))
		write(map[string]any{
			"nodes": []any{
				map[string]any{"id": "deployment/default/web", "kind": "Deployment", "name": "web", "status": "healthy", "data": map[string]any{"namespace": "default", "apiVersion": "apps/v1"}},
				map[string]any{"id": "pod/default/web-1", "kind": "Pod", "name": "web-1", "status": "unhealthy", "data": map[string]any{"namespace": "default"}},
			},
			"edges": []any{map[string]any{"id": "e1", "source": "deployment/default/web", "target": "pod/default/web-1", "type": "manages"}},
		})
	case p == "/api/timeline/events":
		w.Header().Set("Content-Type", "application/x-ndjson")
		now := time.Now().UTC().Format(time.RFC3339)
		fmt.Fprintf(w, `{"id":"1","timestamp":"%s","kind":"Pod","namespace":"default","name":"web-1","eventType":"Warning","reason":"BackOff","message":"back-off restarting"}`+"\n", now)
		fmt.Fprintf(w, `{"id":"2","timestamp":"%s","kind":"Deployment","apiVersion":"apps/v1","namespace":"default","name":"web","eventType":"update","reason":"scaled"}`+"\n", now)
		fmt.Fprint(w, `{"type":"end","cursor":"1:2","truncated":false}`+"\n")
	case p == "/api/metrics/pods/default/web-1/history":
		write(map[string]any{"metricsAPIReachable": true, "containers": []any{
			map[string]any{"name": "app", "dataPoints": []any{map[string]any{"timestamp": "2026-12-01T00:00:00Z", "cpu": 2e6, "memory": 1 << 20}, map[string]any{"timestamp": "2026-12-01T00:01:00Z", "cpu": 4e6, "memory": 2 << 20}}},
			map[string]any{"name": "sidecar", "dataPoints": []any{map[string]any{"timestamp": "2026-12-01T00:00:00Z", "cpu": 1e6, "memory": 1 << 20}}},
		}})
	case p == "/api/helm/inventory":
		write(map[string]any{
			"releases": []any{map[string]any{"name": "web", "namespace": "default", "chart": "web", "chartVersion": "1.2.0", "appVersion": "2.0", "status": "deployed", "revision": 3, "updated": "2026-12-01T00:00:00Z", "resourceHealth": "healthy"},
				map[string]any{"name": "traefik", "namespace": "kube-system", "chart": "traefik", "chartVersion": "30.0.0", "status": "deployed", "revision": 1, "updated": "2026-12-01T00:00:00Z",
					"controller": map[string]any{"tool": "k3s", "kind": "HelmChart", "group": "helm.cattle.io", "namespace": "kube-system", "name": "traefik"}}},
			"observed":      []any{map[string]any{"name": "secret-app", "namespace": "team-b", "chart": "app", "chartVersion": "0.1.0", "resourceCount": 2, "resourceHealth": "unknown"}},
			"storageDenied": map[string]any{"count": 1, "names": []string{"team-b"}},
		})
	case p == "/api/helm/releases/default/web" && r.Method == http.MethodGet:
		write(map[string]any{"name": "web", "namespace": "default", "chart": "web", "chartVersion": "1.2.0", "status": "deployed", "revision": 3, "description": "Upgrade complete",
			"history": []any{
				map[string]any{"revision": 2, "status": "superseded", "chart": "web-1.1.0", "updated": "2026-11-30T00:00:00Z", "description": "Upgrade complete"},
				map[string]any{"revision": 3, "status": "deployed", "chart": "web-1.2.0", "updated": "2026-12-01T00:00:00Z", "description": "Upgrade complete"},
			},
			"resources": []any{map[string]any{"kind": "Deployment", "apiVersion": "apps/v1", "name": "web", "namespace": "default", "status": "Running", "ready": "1/1"}}})
	case p == "/api/helm/releases/default/web/values":
		write(map[string]any{"userSupplied": map[string]any{"replicaCount": 2}})
	case p == "/api/helm/releases/default/web/rollback":
		write(map[string]any{"status": "success"})
	case p == "/api/helm/releases/default/web" && r.Method == http.MethodDelete,
		p == "/api/helm/releases/default/web/upgrade":
		write(map[string]any{"status": "success"})
	case p == "/api/helm/releases/default/web/source" && r.Method == http.MethodPut:
		f.helmUntracked = false
		write(map[string]any{"status": "success"})
	case p == "/api/helm/releases/default/web/source":
		write(map[string]any{"revision": 3, "candidates": []any{map[string]any{"type": "repository", "reference": "charts", "url": "https://charts.example.com"}}})
	case p == "/api/helm/upgrade-check":
		write(map[string]any{"releases": map[string]any{
			"default/web":         map[string]any{"currentVersion": "1.2.0", "latestVersion": "1.3.0", "updateAvailable": true},
			"kube-system/traefik": map[string]any{"currentVersion": "30.0.0", "latestVersion": "31.0.0", "updateAvailable": true}}})
	case p == "/api/helm/repositories" && r.Method == http.MethodGet:
		write([]any{map[string]any{"name": "charts", "url": "https://charts.example.com", "lastUpdated": time.Now().Add(-3 * time.Hour).Format(time.RFC3339)},
			map[string]any{"name": "extra", "url": "https://extra.example.com"}})
	case strings.HasPrefix(p, "/api/helm/repositories/"):
		write(map[string]any{"status": "success"})
	case p == "/api/helm/oci-sources":
		write([]string{"oci://registry.example.com/charts"})
	case p == "/api/helm/charts":
		write(map[string]any{"total": 3, "charts": []any{
			map[string]any{"name": "web", "version": "1.3.0", "appVersion": "2.1", "description": "A web server", "repository": "charts"},
			map[string]any{"name": "old", "version": "0.1.0", "repository": "charts", "deprecated": true},
			map[string]any{"name": "cache", "version": "4.0.0", "repository": "extra"}}})
	case p == "/api/helm/charts/charts/web/1.3.0":
		write(map[string]any{"name": "web", "version": "1.3.0", "description": "A web server", "home": "https://web.example.com", "repository": "charts",
			"maintainers": []any{map[string]any{"name": "Sam"}}, "readme": "# Web\n\nServes pages.", "values": map[string]any{"replicaCount": 1, "image": map[string]any{"tag": "2.1"}}})
	case strings.HasSuffix(p, "/upgrade-stream"), strings.HasSuffix(p, "/rollback-stream"):
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"progress\",\"phase\":\"upgrading\",\"message\":\"Applying the chart\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"complete\"}\n\n")
	case p == "/api/helm/releases/install-stream":
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range f.installEvents {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	case p == "/api/helm/releases/default/web/upgrade-info" && f.helmUntracked:
		write(map[string]any{"currentVersion": "1.2.0", "sourceIssue": "untracked", "error": "select and confirm a chart source to continue"})
	case p == "/api/helm/releases/default/web/upgrade-info":
		write(map[string]any{"currentVersion": "1.2.0", "latestVersion": "1.3.0", "updateAvailable": true, "repositoryName": "charts", "sourceType": "repository"})
	case p == "/api/helm/releases/default/web/versions":
		write([]string{"1.3.0", "1.2.0", "1.1.0"})
	case p == "/api/helm/releases/default/web/values/preview":
		write(map[string]any{"manifestDiff": "--- current\n+++ new\n@@ -1 +1 @@\n-replicas: 2\n+replicas: 3\n"})
	case p == "/api/helm/releases/default/web/diff":
		write(map[string]any{"diff": "@@ -1 +1 @@\n-image: web:1.1\n+image: web:1.2\n"})
	case p == "/api/helm/releases/default/web/values/diff":
		write(map[string]any{"diff": ""})
	case p == "/api/helm/releases/default/web/notes/diff":
		write(map[string]any{"diff": ""})
	case p == "/api/helm/releases/default/web/hooks/diff":
		write(map[string]any{"added": []any{}, "removed": []any{}, "unchanged": []any{},
			"modified": []any{map[string]any{"name": "web-migrate", "namespace": "default", "kind": "Job", "events": []string{"pre-upgrade"}, "weight": 5, "manifestChanged": true}}})
	case p == "/api/helm/releases/default/web/resources/diff":
		write(map[string]any{"added": []any{map[string]any{"kind": "ConfigMap", "name": "web-extra", "namespace": "default"}},
			"modified": []any{map[string]any{"kind": "Deployment", "name": "web", "namespace": "default", "summary": "image changed", "fieldCount": 1,
				"fields": []any{map[string]any{"path": "spec.template.spec.containers[*].image", "oldValue": "web:1.1", "newValue": "web:1.2"}}}},
			"unchanged": []any{map[string]any{"kind": "Service", "name": "web", "namespace": "default"}}})
	case p == "/api/audit":
		write(map[string]any{
			"summary":  map[string]any{"passing": 5, "warning": 1, "danger": 1, "categories": map[string]any{"Security": map[string]any{"passing": 2, "warning": 0, "danger": 1}, "Reliability": map[string]any{"passing": 3, "warning": 1, "danger": 0}}},
			"findings": []any{map[string]any{"kind": "Deployment", "group": "apps", "namespace": "default", "name": "web", "checkID": "privileged", "category": "Security", "severity": "danger", "message": "Container app runs privileged"}, map[string]any{"kind": "Deployment", "group": "apps", "namespace": "default", "name": "web", "checkID": "probes", "category": "Reliability", "severity": "warning", "message": "No readiness probe"}},
			"checks":   map[string]any{"privileged": map[string]any{"id": "privileged", "title": "Privileged containers", "category": "Security", "description": "Privileged containers can reach the host.", "remediation": "Remove securityContext.privileged."}, "probes": map[string]any{"id": "probes", "title": "Readiness probe", "category": "Reliability"}},
		})
	case p == "/api/upgrade-readiness":
		target := cmp.Or(r.URL.Query().Get("target"), "1.32")
		f.upgradeTargets = append(f.upgradeTargets, target)
		write(map[string]any{"currentVersion": "1.31", "targetVersion": target, "reviewedThrough": "1.32", "verdict": "blocked",
			"summary": map[string]any{"blocked": 1, "passed": 1, "findings": 1},
			"checks": []any{
				map[string]any{"id": "path", "category": "Upgrade path", "title": "Control plane version sequence", "status": "passed", "summary": "The target is the next minor version.", "findings": []any{}},
				map[string]any{"id": "apis", "category": "API compatibility", "title": "Removed API usage", "status": "blocked", "summary": "1 manifest uses a removed API.", "findings": []any{
					map[string]any{"ruleID": "r1", "title": "flowcontrol v1beta3 is removed", "level": "blocker", "resource": map[string]any{"group": "apps", "kind": "Deployment", "namespace": "default", "name": "web"}, "impact": "Applying it fails after the upgrade.", "remediation": "Use flowcontrol.apiserver.k8s.io/v1."}}},
			},
			"coverage": map[string]any{"state": "complete"}})
	case p == "/api/rbac/subject/ServiceAccount/default/default":
		write(map[string]any{
			"subject": map[string]any{"kind": "ServiceAccount", "namespace": "default", "name": "default"},
			"direct": []any{map[string]any{
				"binding": map[string]any{"kind": "ClusterRoleBinding", "name": "web-admin", "roleRef": map[string]any{"kind": "ClusterRole", "name": "cluster-admin"}},
				"role":    map[string]any{"kind": "ClusterRole", "name": "cluster-admin"},
				"rules":   []any{map[string]any{"verbs": []string{"*"}, "apiGroups": []string{"*"}, "resources": []string{"*"}}},
			}},
			"inheritedFromGroups": []any{},
			"flat":                []any{map[string]any{"verbs": []string{"*"}, "apiGroups": []string{"*"}, "resources": []string{"*"}}},
			"usedByPods":          []any{map[string]any{"namespace": "default", "name": "web-1"}},
		})
	case p == "/api/resources/preview":
		write(map[string]any{"context": "kind-demo", "documents": []any{map[string]any{"index": 0, "status": "accepted", "kind": "Pod", "namespace": "default", "name": "web-1", "action": "update", "reviewedResourceVersion": "42", "baselineYaml": "a: 1\n", "predictedYaml": "a: 2\n"}}})
	case p == "/api/resources/apply":
		write([]any{map[string]any{"kind": "Pod", "name": "web-1", "namespace": "default"}})
	case p == "/api/resources/pods/default/web-1" && r.Method == http.MethodDelete:
		write(map[string]any{})
	case p == "/api/resources/deployments/default/web" && r.Method == http.MethodDelete:
		if r.URL.Query().Get("resourceVersion") != f.deploymentVersion() {
			w.WriteHeader(http.StatusConflict)
			write(map[string]any{"error": "the object changed since it was reviewed"})
			return
		}
		write(map[string]any{})
	case p == "/api/resources/deployments/default/web":
		write(map[string]any{"resource": map[string]any{
			"metadata": map[string]any{"name": "web", "namespace": "default", "uid": "dep-uid", "resourceVersion": f.deploymentVersion()},
			"spec":     map[string]any{"replicas": float64(2)},
		}})
	case p == "/api/resources/deployments":
		write(map[string]any{"kind": "deployments", "items": []any{}, "coverage": map[string]any{"status": "complete", "gaps": []any{}}})
	case p == "/api/workloads/deployments/default/web/source":
		write(map[string]any{
			"templateContainers": []string{"web"},
			"images": []any{
				map[string]any{"container": "web", "kind": "container", "image": "reg/web@sha256:1", "source": map[string]any{
					"repository": map[string]any{"value": "http://gitea.ci.svc:3000/admin/app", "from": "oci-label"},
					"revision":   map[string]any{"value": fakeSHA, "from": "oci-label"}}},
				map[string]any{"container": "istio-proxy", "kind": "sidecar", "image": "proxyv2", "source": map[string]any{}, "unknown": map[string]any{"reason": "no_source_metadata"}},
			},
		})
	case p == "/api/gitea/connection" && r.Method == http.MethodGet:
		servers := []any{}
		if !f.giteaUnset {
			servers = append(servers, map[string]any{"url": "https://git.example.com", "tokenFile": "/t", "aliases": []string{"http://gitea.ci.svc:3000"}})
		}
		write(map[string]any{"available": true, "revision": "r1", "servers": servers})
	case p == "/api/gitea/connection" && r.Method == http.MethodPut:
		var body struct {
			Servers []map[string]any `json:"servers"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.giteaUnset = len(body.Servers) == 0
		write(map[string]any{"available": true, "revision": "r2", "servers": body.Servers})
	case p == "/api/gitea/runs":
		status := "completed"
		if f.giteaRunning {
			status = "running"
		}
		write(map[string]any{"owner": "admin", "repo": "app", "repoUrl": "https://git.example.com/admin/app",
			"commitUrl": "https://git.example.com/admin/app/commit/" + fakeSHA,
			"runs": []any{map[string]any{"id": 2, "runNumber": 2, "attempt": 1, "workflow": "deploy.yaml", "title": "Ship it",
				"status": status, "conclusion": "success", "headSha": fakeSHA, "url": "https://git.example.com/admin/app/actions/runs/2"}}})
	case p == "/api/gitea/runs/rerun":
		f.giteaRunning = true
		w.WriteHeader(http.StatusCreated)
		write(map[string]any{"id": 2, "runNumber": 2, "attempt": 2, "status": "queued", "headSha": fakeSHA})
	case p == "/api/workloads/deployments/default/web/scale":
		write(map[string]any{"message": "Workload scaled"})
	case p == "/api/workloads/deployments/default/web/restart":
		if f.restartCode != "" {
			w.WriteHeader(http.StatusConflict)
			write(map[string]any{"error": "the rollout is paused", "error_code": f.restartCode})
			return
		}
		write(map[string]any{"changed": true, "restartedAt": "now"})
	case p == "/api/workloads/deployments/default/web/revisions":
		write([]any{map[string]any{"number": 2, "image": "web:2", "isCurrent": true, "template": "spec:\n  image: web:2\n"}, map[string]any{"number": 1, "image": "web:1", "template": "spec:\n  image: web:1\n"}})
	case p == "/api/workloads/deployments/default/web/rollback":
		write(map[string]any{"message": "ok"})
	case p == "/api/resources/nodes/n1":
		write(map[string]any{"resource": map[string]any{"metadata": map[string]any{"name": "n1", "uid": "n1-uid"}}})
	case p == "/api/nodes/n1/drain-plan":
		write(map[string]any{"summary": map[string]any{"evict": 1, "skip": 1}, "pods": []any{map[string]any{"namespace": "default", "name": "web-1", "outcome": "evict"}, map[string]any{"namespace": "kube-system", "name": "proxy", "outcome": "skip", "reason": "DaemonSet"}}})
	case p == "/api/nodes/n1/drain":
		write(map[string]any{"outcome": "complete", "evictedPods": []string{"default/web-1"}})
	case p == "/api/events":
		write([]any{
			map[string]any{"type": "Warning", "reason": "BackOff", "message": "Back-off restarting failed container", "count": float64(4),
				"involvedObject": map[string]any{"kind": "Pod", "namespace": "default", "name": "web-1"},
				"lastTimestamp":  "2026-12-13T10:00:00Z"},
			map[string]any{"type": "Normal", "reason": "Pulled", "message": "elsewhere",
				"involvedObject": map[string]any{"kind": "Pod", "namespace": "default", "name": "api-1"}},
		})
	case strings.HasPrefix(p, "/api/capacity"):
		f.serveCapacity(w, r)
	case strings.HasPrefix(p, "/api/agentsandbox/"):
		f.serveSandbox(w, r)
	case strings.HasPrefix(p, "/api/kagent/"), strings.HasPrefix(p, "/api/substrate/kagent/"):
		f.serveKagent(w, r)
	case strings.HasPrefix(p, "/api/substrate/"):
		f.serveSubstrate(w, r)
	case strings.HasPrefix(p, "/api/gpus/"), strings.HasPrefix(p, "/api/resource-actions/"),
		p == "/api/resources/deployments/ml/llm-serve", p == "/api/resources/workloads/ml/job-trainer-abc":
		f.serveGPUs(w, r, p)
	case strings.HasPrefix(p, "/api/cnpg/"), strings.HasPrefix(p, "/api/resources/clusters/pg/"), strings.HasPrefix(p, "/api/resources/scheduledbackups/pg/"):
		f.serveCNPG(w, r)
	case strings.HasPrefix(p, "/api/velero/"), strings.HasPrefix(p, "/api/resources/schedules/velero/"), strings.HasPrefix(p, "/api/resources/backups/velero/"):
		f.serveVelero(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAPI) stream(w http.ResponseWriter, r *http.Request) {
	fl := w.(http.Flusher)
	fmt.Fprint(w, "event: connection_state\ndata: {\"state\":\"connected\"}\n\n")
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame := <-f.push:
			fmt.Fprint(w, frame)
			fl.Flush()
		}
	}
}

// harness runs posted callbacks on the test goroutine, the tester's UI thread.
type harness struct {
	t     *testing.T
	queue chan func()
	tt    *ui.Tester
	app   *App
	api   *fakeAPI
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, queue: make(chan func(), 256), api: newFakeAPI()}
	h.app = New(NewClient(h.api, "127.0.0.1:9280"), "test", func(fn func()) { h.queue <- fn })
	h.tt = ui.NewTester(h.app.View, 1280, 900)
	h.app.post(func() {
		h.app.refreshCluster()
		h.app.reloadList()
	})
	h.settle()
	return h
}

// settle runs callbacks until none arrive for a short while.
func (h *harness) settle() {
	h.t.Helper()
	for {
		select {
		case fn := <-h.queue:
			fn()
			h.tt.Frame()
		case <-time.After(150 * time.Millisecond):
			h.tt.Frame()
			return
		}
	}
}

// until runs callbacks until cond holds, or fails after a while.
func (h *harness) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.After(3 * time.Second)
	for !cond() {
		select {
		case fn := <-h.queue:
			fn()
			h.tt.Frame()
		case <-time.After(50 * time.Millisecond):
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestWindowListsPodsWithStatus(t *testing.T) {
	h := newHarness(t)
	for _, want := range []string{"Pod", "web-1", "api-1", "CrashLoopBackOff", "Connected", "kind-demo"} {
		if !h.tt.HasText(want) {
			t.Errorf("missing %q; texts %q", want, h.tt.Texts())
		}
	}
}

func openWeb1(t *testing.T, h *harness) {
	t.Helper()
	if err := h.tt.Click("web-1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.key() != "pods/default/web-1" {
		t.Fatalf("detail not open: %+v", h.app.detail)
	}
}

func TestClickingARowOpensItsOverview(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	for _, want := range []string{"Overview", "Metadata", "Pod · default", "Related 3"} {
		if !h.tt.HasText(want) {
			t.Errorf("missing %q; texts %q", want, h.tt.Texts())
		}
	}
	if err := h.tt.Click("YAML"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !strings.Contains(h.app.detail.code.Buffer.String(), "phase: Running") {
		t.Fatalf("yaml not loaded")
	}
	if err := h.tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail != nil {
		t.Fatal("detail stayed open after Close")
	}
}

func TestRelatedOpensTheReferencedObject(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	if err := h.tt.Click("Related 3"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("no access") {
		t.Errorf("a denied reference should say so; texts %q", h.tt.Texts())
	}
	if err := h.tt.Click("Service default/web"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.detail == nil || h.app.detail.key() != "services/default/web" {
		t.Fatalf("followed to %+v", h.app.detail)
	}
	if h.app.item.Resource != "services" {
		t.Fatalf("list shows %s, want services", h.app.item.Resource)
	}
}

func TestEventsTabShowsOnlyThisObjectsEvents(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	// "Events" also names a sidebar item; the tab click itself is covered by Related.
	h.app.setTab(tabEvents)
	h.settle()
	if !h.tt.HasText("BackOff") || h.tt.HasText("Pulled") {
		t.Fatalf("events tab; texts %q", h.tt.Texts())
	}
	if !h.tt.HasText("×4") {
		t.Errorf("count missing; texts %q", h.tt.Texts())
	}
}

func TestCRDsAreListedWithTheirGroup(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1280, 2400)
	h.tt.Frame()
	if err := h.tt.Click("Cert Manager"); err != nil { // opens the closed category
		t.Fatal(err)
	}
	h.settle()
	if err := h.tt.Click("Certificate"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("tls-web") {
		t.Fatalf("CRD list; err %v texts %q", h.app.listErr, h.tt.Texts())
	}
}

func TestFilterNarrowsTheTable(t *testing.T) {
	h := newHarness(t)
	h.app.query = "api"
	h.tt.Frame()
	if h.tt.HasText("web-1") || !h.tt.HasText("api-1") {
		t.Fatalf("filter did not apply; texts %q", h.tt.Texts())
	}
}

func TestNamespaceFilterIsSentToTheList(t *testing.T) {
	h := newHarness(t)
	h.app.setNamespaces([]string{"kube-system"})
	h.settle()
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	if h.api.listHits["kube-system"] == 0 {
		t.Fatalf("list never asked for the namespace: %v", h.api.listHits)
	}
}

func TestDeniedListShowsTheAccessScreen(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1280, 2400)
	h.tt.Frame()
	if err := h.tt.Click("Node"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("You don't have access to Node") || !h.tt.HasText("How to get access") {
		t.Fatalf("error not shown; texts %q", h.tt.Texts())
	}
}

func TestSwitchContextCallsTheRoute(t *testing.T) {
	h := newHarness(t)
	h.app.switchContext("prod")
	h.settle()
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	if len(h.api.switched) != 1 || h.api.switched[0] != "prod" {
		t.Fatalf("switched %v", h.api.switched)
	}
}

func TestStreamedChangeReloadsTheListAndOpenObject(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.app.watch(ctx); close(done) }()
	defer func() {
		cancel()
		<-done
	}()
	h.until("the stream to open", func() bool { return h.app.live })

	lists, gets := h.api.hits("/api/resources/pods"), h.api.hits("/api/resources/pods/default/web-1")
	h.api.push <- "event: k8s_event\ndata: {\"kind\":\"Service\",\"namespace\":\"default\",\"name\":\"other\"}\n\n"
	h.api.push <- "event: k8s_event\ndata: {\"kind\":\"Pod\",\"namespace\":\"default\",\"name\":\"web-1\",\"operation\":\"update\"}\n\n"
	h.until("the list to reload", func() bool { return h.api.hits("/api/resources/pods") > lists })
	h.until("the object to reload", func() bool { return h.api.hits("/api/resources/pods/default/web-1") > gets })
	if !h.tt.HasText("Auto-updating") {
		t.Errorf("the toolbar should say updates are live; texts %q", h.tt.Texts())
	}
}

func TestLogsTabStreamsThePodsLines(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	if err := h.tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	h.until("the log lines", func() bool {
		return h.app.detail.logs != nil && len(h.app.detail.logs.entries) == 2 && !h.app.detail.logs.streaming
	})
	lv := h.app.detail.logs
	if got := lv.code.Buffer.String(); got != "starting\nlistening on :8080" {
		t.Fatalf("buffer %q", got)
	}
	if lv.ended != "stream ended" {
		t.Errorf("ended %q", lv.ended)
	}
	lv.timestamps = true
	h.app.rerenderLogs(lv)
	if !strings.HasPrefix(lv.code.Buffer.String(), "2026-12-13T10:00:00Z starting") {
		t.Errorf("timestamps not shown: %q", lv.code.Buffer.String())
	}
	lv.container, lv.previous = "app", true
	h.app.startLogs(lv)
	h.settle()
	h.api.mu.Lock()
	last := h.api.logQuery[len(h.api.logQuery)-1]
	h.api.mu.Unlock()
	if !strings.Contains(last, "container=app") || !strings.Contains(last, "previous=true") {
		t.Fatalf("query %q", last)
	}
}

func TestPortsTabForwardsAndStops(t *testing.T) {
	h := newHarness(t)
	opened := ""
	h.app.OpenURL = func(u string) error { opened = u; return nil }
	openWeb1(t, h)
	h.app.client.Connection(context.Background()) // learn the connection id writes name
	if err := h.tt.Click("Ports"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if err := h.tt.Click("Forward 8080"); err != nil {
		t.Fatalf("%v; texts %q", err, h.tt.Texts())
	}
	h.settle()
	if !h.tt.HasText("http://localhost:50123") || !h.tt.HasText("Port Forwards") {
		t.Fatalf("forward not shown; texts %q", h.tt.Texts())
	}
	if err := h.tt.Click("Open http://localhost:50123"); err != nil {
		t.Fatal(err)
	}
	if opened != "http://localhost:50123" {
		t.Errorf("opened %q", opened)
	}
	if err := h.tt.Click("Stop"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if len(h.app.forwards) != 0 || h.tt.HasText("Port Forwards") || !h.tt.HasText("Forward 8080") {
		t.Fatalf("forward still shown; texts %q", h.tt.Texts())
	}
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	for _, id := range h.api.writeConn {
		if id != "conn-1" {
			t.Fatalf("a write did not name the connection: %v", h.api.writeConn)
		}
	}
}

func TestTabsFollowTheKind(t *testing.T) {
	for kind, want := range map[string]string{
		"Pod":        "overview,related,events,logs,ports,access,yaml",
		"Deployment": "overview,related,events,logs,yaml",
		"Service":    "overview,related,events,ports,yaml",
		"ConfigMap":  "overview,related,events,yaml",
	} {
		if got := strings.Join(tabsFor(KindItem{Kind: kind}), ","); got != want {
			t.Errorf("%s: %s, want %s", kind, got, want)
		}
	}
}
