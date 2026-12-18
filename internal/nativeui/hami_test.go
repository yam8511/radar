package nativeui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/skyhook-io/radar/internal/prometheus"
)

const (
	hamiUUIDA = "GPU-aaaaaaaa-1111-2222-3333-444444444444-extra"
	hamiUUIDB = "GPU-bbbbbbbb-1111-2222-3333-444444444444-extra"
	hamiUUIDC = "GPU-cccccccc-1111-2222-3333-444444444444-extra"
)

func hamiS(v float64, labels ...string) promSeries {
	l := map[string]string{}
	for i := 0; i+1 < len(labels); i += 2 {
		l[labels[i]] = labels[i+1]
	}
	return promSeries{Labels: l, DataPoints: []promPoint{{Timestamp: 1, Value: &v}}}
}

func hamiHost(name, node, idx, uuid string, v float64, extra ...string) promSeries {
	return hamiS(v, append([]string{"__name__", name, "node", node, "device_index", idx, "device_uuid", uuid, "device_type", "NVIDIA-A100", "zone", "vGPU"}, extra...)...)
}

func hamiCtr(name, ns, pod, ctr, uuid string, v float64) promSeries {
	if len(uuid) > 40 {
		uuid = uuid[:40]
	}
	return hamiS(v, "__name__", name, "namespace", ns, "pod", pod, "container", ctr, "vdevice_index", "0", "device_uuid", uuid, "zone", "vGPU")
}

func TestHAMiParsesBothSchemas(t *testing.T) {
	r := parseHAMi([]promSeries{
		hamiHost("hami_host_gpu_memory_used_bytes", "gpu-1", "0", hamiUUIDA, 2<<30),
		hamiHost("hami_host_gpu_utilization_ratio", "gpu-1", "0", hamiUUIDA, 37),
		hamiHost("hami_host_gpu_temperature_celsius", "gpu-1", "0", hamiUUIDA, 54),
		hamiHost("hami_host_gpu_ecc_errors_total", "gpu-1", "0", hamiUUIDA, 3, "error_type", "corrected"),
		hamiHost("hami_host_gpu_ecc_errors_total", "gpu-1", "0", hamiUUIDA, 0, "error_type", "uncorrected"),
		// The legacy copy of the same device loses to the current name.
		hamiS(99, "__name__", "HostCoreUtilization", "nodeid", "gpu-1", "deviceidx", "0", "deviceuuid", hamiUUIDA, "devicetype", "NVIDIA-A100"),
		// A device only the legacy schema reports.
		hamiS(1<<30, "__name__", "HostGPUMemoryUsage", "nodeid", "gpu-1", "deviceidx", "1", "deviceuuid", hamiUUIDB, "devicetype", "NVIDIA-A100"),
		hamiCtr("hami_vgpu_memory_used_bytes", "ml", "serve-1", "app", hamiUUIDA, 1<<30),
		hamiCtr("hami_vgpu_memory_limit_bytes", "ml", "serve-1", "app", hamiUUIDA, 4<<30),
		hamiCtr("hami_container_device_utilization_ratio", "ml", "serve-1", "app", hamiUUIDA, 12),
		hamiS(5<<30, "__name__", "vGPU_device_memory_limit_in_bytes", "podnamespace", "ml", "podname", "serve-1", "ctrname", "app", "vdeviceid", "0", "deviceuuid", hamiUUIDA[:40]),
		hamiS(2<<30, "__name__", "vGPU_device_memory_usage_in_bytes", "podnamespace", "ml", "podname", "old-1", "ctrname", "app", "vdeviceid", "0", "deviceuuid", hamiUUIDB[:40]),
		// A scrape that attached its own namespace/pod labels.
		hamiS(7, "__name__", "hami_container_last_kernel_elapsed_seconds", "namespace", "kube-system", "pod", "hami-device-plugin-x", "exported_namespace", "ml", "exported_pod", "serve-1", "container", "app", "vdevice_index", "0", "device_uuid", hamiUUIDA[:40]),
		hamiS(1, "__name__", "hami_vgpumonitor_collect_success", "node", "gpu-1"),
		hamiS(0, "__name__", "hami_vgpumonitor_collect_success", "node", "gpu-2"),
		hamiS(5, "__name__", "unrelated_metric"),
	})
	if len(r.Devices) != 2 || len(r.Allocs) != 2 {
		t.Fatalf("devices %+v allocs %+v", r.Devices, r.Allocs)
	}
	a := r.Devices[0]
	if a.UUID != hamiUUIDA || *a.Util != 37 || *a.MemUsed != 2<<30 || *a.Temp != 54 || *a.ECCCorrected != 3 || *a.ECCFatal != 0 {
		t.Errorf("device a %+v", a)
	}
	if b := r.Devices[1]; b.Index != "1" || *b.MemUsed != 1<<30 || b.Util != nil {
		t.Errorf("legacy device b %+v", b)
	}
	if x := r.Allocs[0]; x.Pod != "old-1" || *x.MemUsed != 2<<30 || x.MemLimit != nil {
		t.Errorf("legacy alloc %+v", x)
	}
	x := r.Allocs[1]
	if x.Pod != "serve-1" || *x.MemLimit != 4<<30 || *x.MemUsed != 1<<30 || *x.SM != 12 || x.LastKernel == nil || *x.LastKernel != 7 {
		t.Errorf("alloc %+v", x)
	}
	if strings.Join(r.Failed, ",") != "gpu-2" || len(r.Collected) != 2 || !r.found() {
		t.Errorf("failed %v collected %v", r.Failed, r.Collected)
	}
	if got := r.allocsOn(&r.Devices[0]); len(got) != 1 || got[0].Pod != "serve-1" {
		t.Errorf("allocs on a: %+v", got)
	}
	if d := r.deviceOf(&r.Allocs[0]); d == nil || d.Index != "1" {
		t.Errorf("legacy alloc device %+v", d)
	}
	if empty := parseHAMi(nil); empty.found() {
		t.Error("nothing found something")
	}
}

func TestHAMiUUIDMatching(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{hamiUUIDA, hamiUUIDA[:40], true},
		{hamiUUIDA[:40], hamiUUIDA, true},
		{strings.ToUpper(hamiUUIDA), hamiUUIDA[:40], true},
		{hamiUUIDA, hamiUUIDB[:40], false},
		{"GPU-a", "GPU-abcdef", false},
		{"", hamiUUIDA, false},
		{"GPU-1", "GPU-1", true},
	} {
		if got := hamiSameUUID(c.a, c.b); got != c.want {
			t.Errorf("%q %q: %v", c.a, c.b, got)
		}
	}
}

func TestHAMiFillsOnlyWhatDCGMLacks(t *testing.T) {
	h := &hamiDevice{Node: "gpu-1", Index: "0", UUID: hamiUUIDA, Util: gpuF(42), MemUsed: gpuF(3 << 30)}
	for _, c := range []struct {
		name                   string
		g                      *prometheus.GPUDeviceTelemetry
		h                      *hamiDevice
		compute                string
		computeFrom, mem, from string
	}{
		{"DCGM wins", &prometheus.GPUDeviceTelemetry{UUID: hamiUUIDA, ComputePercent: gpuF(3), FBUsedBytes: gpuI(1 << 30)}, h, "3", "DCGM", "1.00 GiB", "DCGM"},
		{"HAMi fills both", &prometheus.GPUDeviceTelemetry{UUID: hamiUUIDA}, h, "42", "HAMi", "3.00 GiB", "HAMi"},
		{"HAMi fills memory only", &prometheus.GPUDeviceTelemetry{UUID: hamiUUIDA, ComputePercent: gpuF(0)}, h, "0", "DCGM", "3.00 GiB", "HAMi"},
		{"a MIG slice gets no whole-card reading", &prometheus.GPUDeviceTelemetry{UUID: hamiUUIDA, MIGInstanceID: "1"}, h, "", "", "", ""},
		{"HAMi only", nil, h, "42", "HAMi", "3.00 GiB", "HAMi"},
		{"HAMi over 100 is clamped", nil, &hamiDevice{Util: gpuF(140)}, "100", "HAMi", "", ""},
		{"nothing is not zero", nil, &hamiDevice{}, "", "", "", ""},
	} {
		r := mergeGPUReading(c.g, c.h)
		compute, mem := "", ""
		if r.Compute != nil {
			compute = trimNumber(*r.Compute)
		}
		if r.Mem != nil {
			mem = bytesOf(*r.Mem)
		}
		if compute != c.compute || r.ComputeFrom != c.computeFrom || mem != c.mem || r.MemFrom != c.from {
			t.Errorf("%s: %+v (%s %s)", c.name, r, compute, mem)
		}
	}
	read := &hamiRead{Devices: []hamiDevice{*h}}
	if hamiDeviceFor(read, &prometheus.GPUDeviceTelemetry{Node: "gpu-2", UUID: hamiUUIDA}) != nil {
		t.Error("matched another node's GPU")
	}
	if hamiDeviceFor(read, &prometheus.GPUDeviceTelemetry{Node: "gpu-1", GPU: "0"}) == nil {
		t.Error("no match by index without a UUID")
	}
	if !hamiCovered(h, []prometheus.GPUDeviceTelemetry{{Node: "gpu-1", UUID: hamiUUIDA}}) || hamiCovered(h, nil) {
		t.Error("covered")
	}
}

func TestHAMiTexts(t *testing.T) {
	for _, c := range []struct {
		a    hamiAlloc
		want string
	}{
		{hamiAlloc{MemUsed: gpuF(1 << 30), MemLimit: gpuF(4 << 30)}, "1.00 GiB / 4.00 GiB (25%)"},
		{hamiAlloc{MemUsed: gpuF(1 << 30)}, "1.00 GiB"},
		{hamiAlloc{MemLimit: gpuF(4 << 30)}, "? / 4.00 GiB"},
		{hamiAlloc{}, "not reported"},
	} {
		if got := hamiMemText(&c.a); got != c.want {
			t.Errorf("%+v: %q", c.a, got)
		}
	}
	if hamiPctText(nil) != "not reported" || hamiPctText(gpuF(37.4)) != "37%" || hamiKernelText(nil) != "—" || hamiKernelText(gpuF(125)) != "2m ago" {
		t.Error("texts")
	}
}

func TestHAMiQueriesEscapeLabelValues(t *testing.T) {
	q := hamiHostQuery(`gpu"1\x`)
	if !strings.Contains(q, `node="gpu\"1\\x"`) || !strings.Contains(q, `nodeid="gpu\"1\\x"`) || !strings.Contains(q, "hami_vgpumonitor_collect_success") {
		t.Errorf("host query %s", q)
	}
	q = hamiAllocsByDevice([]string{hamiUUIDA})
	if !strings.Contains(q, `device_uuid=~"(GPU-aaaaaaaa-1111-2222-3333-444444444444).*"`) || !strings.Contains(q, "deviceuuid=~") {
		t.Errorf("device query %s", q)
	}
	q = hamiAllocsByPods("ml", []string{"serve.1"}, []string{"gpu-1"})
	if !strings.Contains(q, `pod=~"(serve\\.1)"`) || !strings.Contains(q, `exported_pod=~`) || !strings.Contains(q, `podname=~`) || !strings.Contains(q, `node=~"(gpu-1)"`) {
		t.Errorf("pod query %s", q)
	}
}

// ---- UI --------------------------------------------------------------------

func hamiAnswer(series ...promSeries) map[string]any {
	return map[string]any{"resultType": "vector", "series": series}
}

// hamiRoute answers the raw query route by what the query asks for.
func hamiRoute(h *harness, status int, host, ctr map[string]any) {
	h.route("/api/prometheus/query", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if r.URL.Query().Get("type") != "instant" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "Cluster-wide metrics require permission to list Pods in all namespaces"})
			return
		}
		out := host
		if strings.Contains(q, "hami_vgpu_memory") {
			out = ctr
		}
		_ = json.NewEncoder(w).Encode(out)
	})
}

func hamiFixture() (host, ctr map[string]any) {
	host = hamiAnswer(
		hamiHost("hami_host_gpu_utilization_ratio", "gpu-1", "0", "GPU-a", 90),
		hamiHost("hami_host_gpu_utilization_ratio", "gpu-1", "1", "GPU-b", 42),
		hamiHost("hami_host_gpu_memory_used_bytes", "gpu-1", "1", "GPU-b", 6<<30),
		hamiHost("hami_host_gpu_utilization_ratio", "gpu-1", "2", hamiUUIDC, 17),
		hamiHost("hami_host_gpu_temperature_celsius", "gpu-1", "2", hamiUUIDC, 61),
		hamiHost("hami_host_gpu_power_usage_watts", "gpu-1", "2", hamiUUIDC, 212),
		hamiS(1, "__name__", "hami_vgpumonitor_collect_success", "node", "gpu-1"),
	)
	ctr = hamiAnswer(
		hamiCtr("hami_vgpu_memory_used_bytes", "ml", "serve-1", "app", hamiUUIDC, 1<<30),
		hamiCtr("hami_vgpu_memory_limit_bytes", "ml", "serve-1", "app", hamiUUIDC, 4<<30),
		hamiCtr("hami_container_device_utilization_ratio", "ml", "serve-1", "app", hamiUUIDC, 23),
	)
	return host, ctr
}

func TestNodeGPUFillsFromHAMi(t *testing.T) {
	h := newHarness(t)
	h.route("/api/prometheus/gpu/nodes/gpu-1", gpuTelemetryFixture())
	host, ctr := hamiFixture()
	hamiRoute(h, http.StatusOK, host, ctr)
	gpuNodeOpen(h, gpuNodeObj())
	h.until("HAMi", func() bool { h.tt.Frame(); return h.tt.HasText("vGPU allocations (HAMi)") })
	// GPU 0 keeps DCGM's 3%; GPU 1's missing DCGM readings come from HAMi;
	// GPU 2 is HAMi's alone.
	h.wantTexts("hami", "3%", "42%", "6.00 GiB", "GPU 2", "17%", "HAMi: 61 °C · 212 W", "1 vGPU allocation",
		"ml/serve-1", "app", "1.00 GiB / 4.00 GiB (25%)", "23%", "—", hamiSourceNote)
	h.wantNoTexts("hami", "90%")
}

func TestNodeGPUHAMiStates(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		host   map[string]any
		want   string
	}{
		{"denied", http.StatusForbidden, nil, "HAMi readings not permitted"},
		{"failed", http.StatusBadGateway, nil, "HAMi readings unavailable"},
		{"truncated", http.StatusOK, map[string]any{"resultType": "vector", "series": []any{}, "truncated": true}, "HAMi readings too large to show"},
		{"none", http.StatusOK, hamiAnswer(), "No HAMi metrics found for this node."},
		{"collect failed", http.StatusOK, hamiAnswer(hamiHost("hami_host_gpu_utilization_ratio", "gpu-1", "0", "GPU-z", 5), hamiS(0, "__name__", "hami_vgpumonitor_collect_success", "node", "gpu-1")),
			"HAMi's monitor on this node reported a failed collection, so its readings may be incomplete."},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			h.route("/api/prometheus/gpu/nodes/gpu-1", prometheus.GPUTelemetryResponse{Status: prometheus.GPUTelemetryNoDCGMSeries})
			hamiRoute(h, c.status, c.host, hamiAnswer())
			gpuNodeOpen(h, gpuNodeObj())
			h.until(c.want, func() bool { h.tt.Frame(); return h.tt.HasText(c.want) })
			h.wantNoTexts(c.name, "0%")
		})
	}
}

func TestNodeGPUWithoutPrometheusReadsNoHAMi(t *testing.T) {
	h := newHarness(t)
	h.route("/api/prometheus/gpu/nodes/gpu-1", prometheus.GPUTelemetryResponse{Status: prometheus.GPUTelemetryPrometheusUnavailable})
	gpuNodeOpen(h, gpuNodeObj())
	h.wantTexts("unavailable", "GPU activity not connected")
	h.wantNoTexts("unavailable", "HAMi", "Loading HAMi readings…")
}

func TestPodMetricsShowHAMiVGPUUse(t *testing.T) {
	h := newHarness(t)
	h.route("/api/prometheus/status", map[string]any{"available": true, "connected": true})
	h.route("/api/prometheus/gpu/workloads/Pod/ml/serve-1", prometheus.GPUTelemetryResponse{Status: prometheus.GPUTelemetryNoDCGMSeries})
	h.route("/api/resources/pods/ml/serve-1", map[string]any{"resource": map[string]any{"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "serve-1", "namespace": "ml", "uid": "p1"},
		"spec":     map[string]any{"nodeName": "gpu-1", "containers": []any{map[string]any{"name": "app", "resources": map[string]any{"limits": map[string]any{"nvidia.com/gpu": "1", "nvidia.com/gpumem": "4096"}}}}},
		"status":   map[string]any{"phase": "Running"}}})
	_, ctr := hamiFixture()
	var asked []string
	h.route("/api/prometheus/query", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("query"))
		_ = json.NewEncoder(w).Encode(ctr)
	})
	h.app.openRef("Pod", "", "ml", "serve-1")
	h.settle()
	h.page(tabMetrics)
	h.until("HAMi", func() bool { h.tt.Frame(); return h.tt.HasText("vGPU usage (HAMi)") && h.tt.HasText("23%") })
	h.wantTexts("pod", "app", "1.00 GiB / 4.00 GiB (25%)", hamiSharedNote)
	if len(asked) == 0 || !strings.Contains(asked[0], `pod=~"(serve-1)"`) || !strings.Contains(asked[0], `node=~"(gpu-1)"`) {
		t.Errorf("asked %v", asked)
	}
}

func TestGPUsOverviewShowsHAMiDevices(t *testing.T) {
	h := newHarness(t)
	h.api.gpu = true
	host, ctr := hamiFixture()
	hamiRoute(h, http.StatusOK, host, ctr)
	h.route("/api/prometheus/gpu/cluster", prometheus.GPUTelemetryResponse{Status: prometheus.GPUTelemetryAvailable, Devices: []prometheus.GPUDeviceTelemetry{
		{Node: "gpu-1", GPU: "0", UUID: "GPU-a", ComputePercent: gpuF(3), Fresh: true}}})
	h.app.showPage(pageGPUs)
	h.settle()
	h.tt.Frame()
	h.until("HAMi", func() bool { h.tt.Frame(); return h.tt.HasText("vGPU sharing (HAMi)") && h.tt.HasText("42%") })
	h.wantTexts("hami", "3 GPUs reported by HAMi · 1 vGPU allocation", "3%", "DCGM", "42%", "17%", "6.00 GiB", "GPU 2 NVIDIA-A100", "gpu-1")
	h.wantNoTexts("hami", "90%")
}

func TestWorkloadHAMiReadsItsPods(t *testing.T) {
	h := newHarness(t)
	h.route("/api/workloads/deployments/ml/serve/pods", map[string]any{"pods": []any{
		map[string]any{"name": "serve-1", "nodeName": "gpu-1"}, map[string]any{"name": "serve-2", "nodeName": "gpu-1"}}, "total": 3, "truncated": true})
	_, ctr := hamiFixture()
	var asked string
	h.route("/api/prometheus/query", func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query().Get("query")
		_ = json.NewEncoder(w).Encode(ctr)
	})
	got, err := h.app.client.readPodsHAMi(t.Context(), "Deployment", "deployments", "ml", "serve", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.pods != 2 || got.total != 3 || !got.cut || len(got.read.Allocs) != 1 {
		t.Errorf("%+v", got)
	}
	if !strings.Contains(asked, `pod=~"(serve-1|serve-2)"`) || !strings.Contains(asked, `node=~"(gpu-1)"`) {
		t.Errorf("asked %s", asked)
	}
}
