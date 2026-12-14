package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/gpus"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/accelerators"
	ra "github.com/skyhook-io/radar/pkg/resourceactions"
)

func exact(n int64) accelerators.CountFact { return accelerators.ExactCount(n) }

func gpuH100() gpus.AcceleratorClass {
	return gpus.AcceleratorClass{
		ID: "nvidia-h100", Family: accelerators.FamilyGPU, Vendor: "NVIDIA", Product: "NVIDIA H100 80GB HBM3",
		Sharing: accelerators.SharingExclusive, ResourceKey: "nvidia.com/gpu", Unit: accelerators.UnitGPU, UnitLabel: "GPUs",
		Nodes: exact(2), Allocatable: exact(16), Requested: exact(10), Unallocated: exact(6), MaxNodeUnallocated: 4, AttentionCount: 1,
	}
}

func gpuMIG() gpus.AcceleratorClass {
	return gpus.AcceleratorClass{
		ID: "nvidia-a100-mig", Family: accelerators.FamilyGPU, Vendor: "NVIDIA", Product: "NVIDIA A100 MIG 1g.10gb",
		Sharing: accelerators.SharingMIG, MIGProfile: "1g.10gb", ResourceKey: "nvidia.com/mig-1g.10gb", Unit: accelerators.UnitMIGSlice,
		UnitLabel: "MIG slices", Nodes: exact(1), SingleNodeName: "gpu-node-3", Allocatable: exact(14), Requested: exact(3), Unallocated: exact(11),
	}
}

func gpuWorkspaceFixture() server.GPUWorkspaceResponse {
	since := time.Now().Add(-90 * time.Minute)
	waiting := time.Now().Add(-20 * time.Minute)
	stack := []gpus.StackComponent{
		{Key: "driver", Label: "Driver", Desired: 2, Ready: 2, DaemonSets: []gpus.StackComponentRef{{Namespace: "gpu-operator", Name: "nvidia-driver-daemonset"}}},
		{Key: "device-plugin", Label: "Device plugin", Desired: 2, Ready: 1, DaemonSets: []gpus.StackComponentRef{{Namespace: "gpu-operator", Name: "nvidia-device-plugin-daemonset"}}},
	}
	kq := exact(2)
	return server.GPUWorkspaceResponse{
		Discovered:       true,
		DiscoverySources: []gpus.DiscoverySource{gpus.DiscoveryNodes, gpus.DiscoveryPods},
		Coverage: map[string]integration.KindCoverage{
			"nodes": {State: "full"}, "pods": {State: "full"}, "resourceSlices": {State: "notInstalled"},
			"daemonSets": {State: "full"}, "kueueWorkloads": {State: "full"},
		},
		PhysicalInventory: gpus.PhysicalGPUInventory{Total: exact(16), ProvableNodes: intp(2), ObservedGPUNodes: intp(2)},
		Classes:           []gpus.AcceleratorClass{gpuH100(), gpuMIG()},
		Attention: []gpus.AttentionItem{
			{ID: "pod-unsched-1", Severity: "warning", Reason: "Unschedulable", Title: "Pod can't be scheduled", Message: "0/3 nodes have 8 free nvidia.com/gpu",
				Kind: "Pod", Namespace: "ml", Name: "trainer-0", Category: gpus.AttentionWorkload,
				RequestedByKey: []gpus.PendingResourceRequest{{ResourceKey: "nvidia.com/gpu", Quantity: 5}}, WaitingSince: &waiting},
			{ID: "node-xid-1", Severity: "critical", Reason: "GPUXidError", Title: "GPU reported an Xid error", Kind: "Node", Name: "gpu-node-2", Category: gpus.AttentionDevice},
		},
		AttentionTotal: 2, DeviceAttentionCount: 1, WorkloadAttentionCount: 1,
		Waiting: gpus.WaitingSummary{UnscheduledGPUPods: exact(1),
			UnscheduledRequestsByKey: []gpus.PendingResourceRequest{{ResourceKey: "nvidia.com/gpu", Quantity: 8}}, KueueAwaitingWorkloads: &kq},
		Prometheus:       &server.GPUPrometheusStatus{State: "connected"},
		Stack:            &stack,
		WorkloadsInScope: &server.GPUWorkloadsScopeSummary{Total: 3, AttentionCount: 1},
		Holders: &server.GPUOverviewHolders{
			ByWorkload: []server.GPUHolderRow{
				{Ref: server.GPUWorkloadRef{Kind: "Deployment", Group: "apps", Namespace: "ml", Name: "llm-serve"}, Pods: 2, GPUs: 8, Product: "NVIDIA H100 80GB HBM3", RunningSince: &since},
				{Ref: server.GPUWorkloadRef{Kind: "StatefulSet", Group: "apps", Namespace: "ml", Name: "embedder"}, Pods: 1, GPUs: 2, Product: "NVIDIA H100 80GB HBM3"},
			},
			TotalWorkloads:  2,
			ByNamespace:     []server.GPUNamespaceHolderRow{{Namespace: "ml", Workloads: 2, Pods: 3, GPUs: 10, Product: "NVIDIA H100 80GB HBM3"}},
			TotalNamespaces: 1,
		},
		CapacityDemandAccessible: true,
	}
}

func gpuDevicesFixture() server.GPUDevicesResponse {
	ready, notReady := true, false
	row := func(node string, req int64, ok *bool, issues []gpus.AttentionItem) gpus.DeviceRow {
		c := gpuH100()
		return gpus.DeviceRow{ID: node + "/nvidia.com/gpu", NodeName: node, NodeAccessible: true, ClassID: c.ID, Family: c.Family, Vendor: c.Vendor,
			Product: c.Product, Sharing: c.Sharing, ResourceKey: c.ResourceKey, Unit: c.Unit, UnitLabel: c.UnitLabel,
			Allocatable: exact(8), Requested: exact(req), Pods: exact(2), NodeReady: ok, Issues: issues}
	}
	m := gpuMIG()
	items := []gpus.DeviceRow{
		row("gpu-node-2", 6, &notReady, []gpus.AttentionItem{{ID: "node-xid-1", Title: "GPU reported an Xid error"}}),
		row("gpu-node-1", 4, &ready, []gpus.AttentionItem{}),
		{ID: "gpu-node-3/mig", NodeName: "gpu-node-3", NodeAccessible: true, ClassID: m.ID, Family: m.Family, Product: m.Product, Sharing: m.Sharing,
			MIGProfile: m.MIGProfile, ResourceKey: m.ResourceKey, Unit: m.Unit, UnitLabel: m.UnitLabel, Allocatable: exact(14), Requested: exact(3),
			Pods: exact(3), NodeReady: &ready, Issues: []gpus.AttentionItem{}},
	}
	return server.GPUDevicesResponse{Discovered: true, Items: items, Total: len(items), Limit: 50, Classes: []gpus.AcceleratorClass{gpuH100(), gpuMIG()},
		Coverage: map[string]integration.KindCoverage{"nodes": {State: "full"}, "pods": {State: "full"}, "resourceSlices": {State: "notInstalled"}}}
}

func gpuWorkloadsFixture(namespaces string) server.GPUWorkloadsResponse {
	req := func(n int64) []server.GPUWorkloadRequestEntry {
		return []server.GPUWorkloadRequestEntry{{ID: "r", ResourceKey: "nvidia.com/gpu", Unit: accelerators.UnitGPU, UnitLabel: "GPUs", Quantity: n, Product: "NVIDIA H100 80GB HBM3"}}
	}
	items := []server.GPUWorkloadRow{
		{ID: "w1", Ref: server.GPUWorkloadRef{Kind: "Deployment", Group: "apps", Namespace: "ml", Name: "llm-serve"}, PodCount: 2, RunningPods: 2,
			Status: server.GPUWorkloadStatusRunning, Requests: req(8), Nodes: []string{"gpu-node-1", "gpu-node-2"}, NodeCount: 2, Issues: []gpus.AttentionItem{}, UID: "uid-llm"},
		{ID: "w2", Ref: server.GPUWorkloadRef{Kind: "Job", Group: "batch", Namespace: "ml", Name: "trainer"}, PodCount: 1, PendingPods: 1,
			Status: server.GPUWorkloadStatusPending, Requests: req(8), Nodes: []string{}, Issues: []gpus.AttentionItem{{Title: "Pod can't be scheduled"}},
			KueueWorkload: "job-trainer-abc", KueueWorkloadUID: "uid-kq"},
	}
	if namespaces == "empty" {
		items = nil
	}
	return server.GPUWorkloadsResponse{Discovered: true, Items: items, Total: len(items), VisibleTotal: 2, Limit: 50,
		Classes:  []gpus.AcceleratorClass{gpuH100()},
		Coverage: map[string]integration.KindCoverage{"pods": {State: "full"}, "resourceClaims": {State: "notInstalled"}}}
}

// serveGPUs answers the GPU workspace's reads and the reviewed actions its
// Workloads rows offer, as the server would.
func (f *fakeAPI) serveGPUs(w http.ResponseWriter, r *http.Request, p string) {
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	q := r.URL.Query()
	switch {
	case p == "/api/gpus/workspace" && q.Get("view") == "sidebar":
		write(map[string]any{"discovered": f.gpu})
	case p == "/api/gpus/workspace":
		if !f.gpu {
			write(server.GPUWorkspaceResponse{Discovered: false, Coverage: map[string]integration.KindCoverage{"nodes": {State: "full"}, "pods": {State: "full"}}})
			return
		}
		write(gpuWorkspaceFixture())
	case p == "/api/gpus/devices":
		f.gpuDevQuery = q
		write(gpuDevicesFixture())
	case p == "/api/gpus/workloads":
		write(gpuWorkloadsFixture(q.Get("namespaces")))
	case p == "/api/resources/deployments/ml/llm-serve":
		write(map[string]any{"resource": map[string]any{"kind": "Deployment", "metadata": map[string]any{"name": "llm-serve", "namespace": "ml", "uid": "uid-llm"}, "spec": map[string]any{"replicas": 2}}})
	case p == "/api/resources/workloads/ml/job-trainer-abc":
		write(map[string]any{"resource": map[string]any{"kind": "Workload", "apiVersion": "kueue.x-k8s.io/v1beta1",
			"metadata": map[string]any{"name": "job-trainer-abc", "namespace": "ml", "uid": "uid-kq"}, "spec": map[string]any{"active": true}}})
	case strings.HasSuffix(p, "/access"):
		write(ra.AccessResponse{Access: ra.AccessAllowed})
	case strings.HasSuffix(p, "/preview"):
		var body ra.PreviewRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		summary := "Deactivate Kueue Workload ml/job-trainer-abc."
		if strings.Contains(p, "/scale/") {
			summary = "Scale Deployment ml/llm-serve from 2 to " + strings.TrimSuffix(strings.TrimPrefix(string(body.Parameters), `{"replicas":`), "}") + " replicas."
		}
		write(ra.PreviewResponse{Summary: summary, PreviewedAs: ra.CallerIdentity{User: "me"},
			FromPreview: ra.FromPreview{Digest: "v1:sha256:abc", ActionVersion: 1, APIVersion: "apps/v1"}})
	case strings.HasSuffix(p, "/execute"):
		var body ra.ExecuteRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		write(ra.ExecuteResponse{ExecutionID: body.ExecutionID, Outcome: ra.OutcomeApplied})
	default:
		http.NotFound(w, r)
	}
}

func TestGPUWorkspaceDecodesTheServerShape(t *testing.T) {
	data, err := json.Marshal(gpuWorkspaceFixture())
	if err != nil {
		t.Fatal(err)
	}
	var ws gpuWorkspace
	if err := json.Unmarshal(data, &ws); err != nil {
		t.Fatal(err)
	}
	if !ws.Discovered || len(ws.Classes) != 2 || ws.Holders == nil || len(ws.Holders.ByWorkload) != 2 || ws.Stack == nil ||
		ws.WorkloadsInScope.Total != 3 || ws.Prometheus.State != "connected" || ws.Waiting.KueueAwaitingWorkloads == nil {
		t.Errorf("decoded %+v", ws)
	}
	data, _ = json.Marshal(gpuWorkloadsFixture(""))
	var wl gpuWorkloads
	if err := json.Unmarshal(data, &wl); err != nil {
		t.Fatal(err)
	}
	if wl.Items[1].KueueWorkload != "job-trainer-abc" || wl.Items[0].UID != "uid-llm" || wl.Items[0].Requests[0].UnitLabel != "GPUs" {
		t.Errorf("decoded %+v", wl.Items)
	}
}

func TestGPUModel(t *testing.T) {
	primary, own := gpuPrimaryClasses([]gpus.AcceleratorClass{gpuH100(), gpuMIG()})
	if len(primary) != 1 || primary[0].ID != "nvidia-h100" || len(own) != 1 {
		t.Fatalf("primary %v own %v", primary, own)
	}
	s := summarizeGPUs(primary)
	if *s.allocatable != 16 || *s.requested != 10 || *s.unallocated != 6 || !s.allExclusive {
		t.Errorf("summary %+v", s)
	}
	r := deriveClassRow(gpuH100(), false, false, "")
	if !r.hasBar || r.occupied != 10 || r.fragmentedMax != 4 || r.numerator != "10" || r.allocDisplay != "16" || r.nodesText != "2 nodes" {
		t.Errorf("row %+v", r)
	}
	if !strings.Contains(r.title, "10 occupied of 16 allocatable GPUs") || !strings.Contains(r.title, "Most free on any single node: 4.") {
		t.Errorf("title %q", r.title)
	}
	ws := gpuWorkspaceFixture()
	note := waitingFragmentationNote(ws.Attention[0], ws.Classes)
	if note != "6 free across nodes, max 4 on one schedulable node (Pod requests 5)" {
		t.Errorf("fragmentation note %q", note)
	}
	if got := compactProductName("NVIDIA H100 80GB HBM3 SXM5"); got != "H100 80GB HBM3" {
		t.Errorf("compact %q", got)
	}
	if got := formatHolderCount(8, "NVIDIA H100 80GB HBM3", nil); got != "8 × H100 80GB HBM3" {
		t.Errorf("holder count %q", got)
	}
	if gpuNum(1234567) != "1,234,567" {
		t.Errorf("num %q", gpuNum(1234567))
	}
	if title, _ := gpuUndiscovered(map[string]integration.KindCoverage{"pods": {State: "denied"}}, false); title != "Could not verify GPU inventory" {
		t.Errorf("undiscovered %q", title)
	}
}

func TestGPUsHiddenWithoutGPUs(t *testing.T) {
	h := newHarness(t)
	if h.tt.HasText("GPUs") {
		t.Error("the rail offers GPUs on a cluster without any")
	}
}

func TestGPUsOverviewDevicesAndWorkloads(t *testing.T) {
	h := newHarness(t)
	h.api.gpu = true
	h.app.refreshCluster()
	h.settle()
	if err := h.tt.Click("GPUs"); err != nil {
		t.Fatalf("no GPUs in the rail: %v", err)
	}
	h.settle()
	h.wantTexts("Overview",
		"16 whole GPUs", "10 requested", "6 unallocated", "1 GPU pod pending",
		"NVIDIA H100 80GB HBM3", "nvidia.com/gpu", "10", "16", "2 nodes", "up to 4 free/node", "1 issue",
		"SEPARATE UNITS · EXCLUDED FROM HEADLINE", "MIG 1g.10gb", "· gpu-node-3",
		"GPU software", "Driver", "Device plugin", "1/2", "16", "physical GPUs on 2 nodes", "connected",
		"Needs attention", "2 GPU workloads awaiting Kueue", "trainer-0", "Pod can't be scheduled",
		"6 free across nodes, max 4 on one schedulable node (Pod requests 5)", "gpu-node-2", "GPU reported an Xid error",
		"Who holds GPUs", "llm-serve", "8 × H100 80GB HBM3", "2 bound workloads", "Workloads (3)")

	if err := h.tt.Click("Namespace"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("holders by namespace", "2 workloads · 3 pods", "10 × H100 80GB HBM3", "1 namespace")

	// A multi-node class opens Devices filtered to it.
	if err := h.tt.Click("NVIDIA H100 80GB HBM3"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.gpu.tab != 1 || h.app.gpu.devClass != "nvidia-h100" {
		t.Fatalf("class row opened tab %d class %q", h.app.gpu.tab, h.app.gpu.devClass)
	}
	if w := h.api.gpuDevQuery; w.Get("class") != "nvidia-h100" || w.Get("limit") != "50" {
		t.Errorf("devices query %v", w)
	}
	h.wantTexts("devices", "GPU devices", "Class: NVIDIA H100 80GB HBM3", "gpu-node-2", "NotReady", "1 issue", "gpu-node-1", "Ready",
		"nvidia.com/gpu · 2 nodes", "nvidia.com/mig-1g.10gb · 1 node", "Showing 1–3 of 3")

	h.app.gpuShowTab(2)
	h.settle()
	h.wantTexts("workloads", "GPU workloads", "llm-serve", "ml", "2/2", "running", "gpu-node-1, gpu-node-2",
		"trainer", "1 pending", "Unscheduled", "Pod can't be scheduled")
}

func TestGPUWorkloadScaleIsReviewed(t *testing.T) {
	h := newHarness(t)
	h.api.gpu = true
	h.app.showPage(pageGPUs)
	h.app.gpuShowTab(2)
	h.settle()
	row := h.app.gpu.wl.Items[0]
	h.app.gpu.rowMenu[row.ID] = true
	h.app.loadGPURowTarget(row)
	h.settle()
	items := h.app.gpuRowMenuItems(row)
	if len(items) != 1 || items[0].Label != "Scale" || items[0].Disabled {
		t.Fatalf("menu %+v", items)
	}
	h.app.startGPURowAction(row, "scale")
	h.settle()
	dl := h.app.dlg
	if dl == nil || dl.reviewed == nil || dl.reviewed.baseline != 2 {
		t.Fatalf("dialog %+v", dl)
	}
	h.wantTexts("dialog", "Scale llm-serve", "Current: 2", "Choose a different replica count.")
	dl.reviewed.replicasText = "4"
	h.settle()
	h.until("the preview", func() bool { return dl.reviewed.preview != nil })
	h.settle()
	h.wantTexts("preview", "Scale Deployment ml/llm-serve from 2 to 4 replicas.", "Reviewed as me", "Scale to 4")
	if err := h.tt.Click("Scale to 4"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	wr, ok := h.api.lastWrite("/api/resource-actions/apps/Deployment/scale/execute")
	if !ok {
		t.Fatal("the scale was never executed")
	}
	var body ra.ExecuteRequest
	_ = json.Unmarshal([]byte(wr.body), &body)
	if string(body.Parameters) != `{"replicas":4}` || body.FromPreview == nil || body.FromPreview.Digest != "v1:sha256:abc" ||
		body.Target.Namespace != "ml" || body.Target.Name != "llm-serve" || body.ExecutionID == "" {
		t.Errorf("execute %+v", body)
	}
	if h.app.dlg != nil {
		t.Error("the dialog stayed open after the scale")
	}
}

func TestGPUWorkloadKueueStop(t *testing.T) {
	h := newHarness(t)
	h.api.gpu = true
	h.app.showPage(pageGPUs)
	h.app.gpuShowTab(2)
	h.settle()
	row := h.app.gpu.wl.Items[1]
	h.app.loadGPURowTarget(row)
	h.settle()
	items := h.app.gpuRowMenuItems(row)
	if len(items) != 1 || items[0].Label != "Stop in Kueue" || items[0].Disabled {
		t.Fatalf("menu %+v", items)
	}
	h.app.startGPURowAction(row, "kueue")
	h.settle()
	h.until("the preview", func() bool { return h.app.dlg.reviewed.preview != nil })
	h.settle()
	h.wantTexts("dialog", "Stop Workload job-trainer-abc", "Deactivate Kueue Workload ml/job-trainer-abc.", "Stop")
	if err := h.tt.Click("Stop"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if _, ok := h.api.lastWrite("/api/resource-actions/kueue.x-k8s.io/Workload/stop/execute"); !ok {
		t.Fatal("the stop was never executed")
	}
	if !h.tt.HasText("Stopped in Kueue. It leaves this list once its Pods stop.") {
		t.Errorf("no notice; texts %q", h.tt.Texts())
	}
}
