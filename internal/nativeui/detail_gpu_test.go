package nativeui

import (
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/prometheus"
	"github.com/skyhook-io/radar/pkg/gpuadvisory"
)

func gpuF(v float64) *float64 { return &v }
func gpuI(v int64) *int64     { return &v }

func TestNodeGPUAttribution(t *testing.T) {
	pod := &prometheus.GPUPodRef{Namespace: "ml", Name: "train-0"}
	for _, c := range []struct {
		g    prometheus.GPUDeviceTelemetry
		want string
	}{
		{prometheus.GPUDeviceTelemetry{Pod: pod}, "ml/train-0"},
		{prometheus.GPUDeviceTelemetry{PodAccessWithheld: true}, "Pod hidden: its namespace is outside your access or Radar's view"},
		{prometheus.GPUDeviceTelemetry{AttributionMismatch: true}, "Not attributed: the series' Pod UID does not match the live Pod"},
		{prometheus.GPUDeviceTelemetry{ReadingScope: "device", Sharing: "time_sliced", CoResidentPods: []prometheus.GPUPodRef{{Namespace: "a", Name: "x"}, {Namespace: "b", Name: "y"}}, CoResidentWithheld: 2}, "Shared by a/x, b/y +2 hidden"},
		{prometheus.GPUDeviceTelemetry{ReadingScope: "device", Sharing: "unknown", CoResidentWithheld: 1}, "Pods on this GPU: 1 hidden Pod"},
		// An exclusive GPU's co-resident Pods do not make it shared.
		{prometheus.GPUDeviceTelemetry{ReadingScope: "device", Sharing: "exclusive", CoResidentPods: []prometheus.GPUPodRef{{Namespace: "a", Name: "x"}}}, "No Pod attributed"},
		{prometheus.GPUDeviceTelemetry{}, "No Pod attributed"},
	} {
		if got := gpuAttributionText(&c.g); got != c.want {
			t.Errorf("%+v: %q, want %q", c.g, got, c.want)
		}
	}
}

func TestNodeGPUAdvisoryMatchesTheSameDeviceAndPod(t *testing.T) {
	g := prometheus.GPUDeviceTelemetry{Node: "n1", GPU: "0", UUID: "GPU-a", Pod: &prometheus.GPUPodRef{Namespace: "ml", Name: "p", UID: "u1"}}
	for _, c := range []struct {
		d    prometheus.GPUAdvisoryDevice
		want bool
	}{
		{prometheus.GPUAdvisoryDevice{Node: "n1", GPU: "9", UUID: "GPU-a", Pod: &prometheus.GPUPodRef{Namespace: "ml", Name: "p", UID: "u1"}}, true},
		{prometheus.GPUAdvisoryDevice{Node: "n1", GPU: "0"}, true},
		{prometheus.GPUAdvisoryDevice{Node: "n1", GPU: "0", UUID: "GPU-b"}, false},
		{prometheus.GPUAdvisoryDevice{Node: "n2", GPU: "0", UUID: "GPU-a"}, false},
		// The Pod that held the GPU when the advisory was made has since left it.
		{prometheus.GPUAdvisoryDevice{Node: "n1", UUID: "GPU-a", Pod: &prometheus.GPUPodRef{Namespace: "ml", Name: "p", UID: "u0"}}, false},
		{prometheus.GPUAdvisoryDevice{Node: "n1", UUID: "GPU-a", MIGInstanceID: "1"}, false},
	} {
		if got := gpuSameDevice(&c.d, &g); got != c.want {
			t.Errorf("%+v: %v", c.d, got)
		}
	}
}

func TestNodeGPUReadingsAgeWhileNoAnswerComes(t *testing.T) {
	r := &prometheus.GPUTelemetryResponse{Status: prometheus.GPUTelemetryAvailable, Devices: []prometheus.GPUDeviceTelemetry{{SampleAgeSeconds: 240, Fresh: true}}}
	at := time.Now()
	if g := gpuAged(r, at, at.Add(30*time.Second))[0]; !g.Fresh || g.SampleAgeSeconds != 270 {
		t.Errorf("%+v", g)
	}
	if g := gpuAged(r, at, at.Add(2*time.Minute))[0]; g.Fresh || gpuAgeText(g.SampleAgeSeconds) != "6m" {
		t.Errorf("%+v", g)
	}
}

func TestNodeGPUAdvisoryReasons(t *testing.T) {
	for reason, want := range map[string]string{
		"mig":                      "This GPU is shared or partitioned: MIG. One Pod's use cannot be judged.",
		"activity_above_threshold": "GPU compute (graphics engine active) was at or above 5% in the last 24h.",
		"window_incomplete":        "Radar does not have 24h of readings for this Pod on this GPU yet.",
		"no_pod_uid":               "no Pod UID on readings.",
		"something_new":            "Radar could not judge this GPU.",
	} {
		d := prometheus.GPUAdvisoryDevice{Pod: &prometheus.GPUPodRef{Name: "p"}, ComputeMetricFamily: "gr_engine_active"}
		d.Reason = gpuadvisory.Reason(reason)
		if got := gpuAdvisoryReason(&d, "24h", 5); got != want {
			t.Errorf("%s: %q", reason, got)
		}
	}
}

func gpuNodeObj() map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "Node", "metadata": map[string]any{"name": "gpu-1", "uid": "n-uid"},
		"status": map[string]any{"capacity": map[string]any{"nvidia.com/gpu": "2", "cpu": "32"}}}
}

func gpuNodeOpen(h *harness, obj map[string]any) {
	h.route("/api/resources/nodes/_/gpu-1", map[string]any{"resource": obj})
	h.app.openDetail(KindItem{Kind: "Node", Resource: "nodes"}, "", "gpu-1")
	h.settle()
	h.tt.Frame()
	h.settle()
	h.tt.Frame()
	h.settle()
}

func gpuTelemetryFixture() prometheus.GPUTelemetryResponse {
	return prometheus.GPUTelemetryResponse{Status: prometheus.GPUTelemetryAvailable, Devices: []prometheus.GPUDeviceTelemetry{
		{Node: "gpu-1", GPU: "0", UUID: "GPU-a", ModelName: "NVIDIA H100 80GB HBM3", Sharing: "exclusive", ReadingScope: "pod", Provenance: "uid_verified",
			Pod: &prometheus.GPUPodRef{Namespace: "ml", Name: "train-0", UID: "u1"}, ComputePercent: gpuF(3.4), ComputeMetricFamily: "gr_engine_active",
			FBUsedBytes: gpuI(12 << 30), FBTotalBytes: gpuI(80 << 30), SampleAgeSeconds: 20, Fresh: true},
		{Node: "gpu-1", GPU: "1", UUID: "GPU-b", Sharing: "time_sliced", ReadingScope: "pod", Provenance: "pod_label_only",
			Pod: &prometheus.GPUPodRef{Namespace: "ml", Name: "serve-1"}, SampleAgeSeconds: 900, Fresh: false},
	}}
}

func TestNodeOverviewShowsGPUActivityAndTheAdvisory(t *testing.T) {
	h := newHarness(t)
	h.route("/api/capabilities", map[string]any{"gpuAdvisory": true, "gpuAdvisoryValidation": true})
	h.app.caps = nil
	h.route("/api/prometheus/gpu/nodes/gpu-1", gpuTelemetryFixture())
	h.route("/api/prometheus/gpu/nodes/gpu-1/advisory", prometheus.GPUAdvisoryResponse{Status: prometheus.GPUTelemetryAvailable, WindowSeconds: 86400, ThresholdPercent: 5,
		Devices: []prometheus.GPUAdvisoryDevice{
			{Node: "gpu-1", GPU: "0", UUID: "GPU-a", Pod: &prometheus.GPUPodRef{Namespace: "ml", Name: "train-0", UID: "u1"}, Fire: true,
				Workload: &prometheus.GPUAdvisoryWorkloadRef{Kind: "Deployment", Group: "apps", Name: "train"}},
			{Node: "gpu-1", GPU: "1", UUID: "GPU-b", Pod: &prometheus.GPUPodRef{Namespace: "ml", Name: "serve-1"}, Reason: "serving"},
		}})
	gpuNodeOpen(h, gpuNodeObj())
	h.until("the advisory", func() bool { h.tt.Frame(); return h.tt.HasText("compute-quiet 24h") })
	h.wantTexts("telemetry", "GPU activity", "GPU 0", "NVIDIA H100 80GB HBM3", "Exclusive", "ml/train-0", "UID verified",
		"3%", "graphics engine active", "12.0 GiB", "/ 80.0 GiB", "Time-sliced", "Name matched", "stale · 15m ago", "not reported",
		"Radar could not confirm this GPU is unshared, so the reading may include other Pods' work.",
		"Measured by DCGM Exporter through Prometheus. Separate from the GPUs Kubernetes has allocated.")
	h.wantTexts("advisory", "compute-quiet 24h", "Compute-quiet: GPU compute under 5% for 24h.", "Open Deployment train",
		"No advisory: Inference servers wait for requests while holding a GPU, so Radar does not judge them.")
}

func TestNodeGPUSaysWhyThereAreNoReadings(t *testing.T) {
	h := newHarness(t)
	h.route("/api/prometheus/gpu/nodes/gpu-1", prometheus.GPUTelemetryResponse{Status: prometheus.GPUTelemetryNoDCGMSeries, Reason: "No DCGM Exporter series in Prometheus."})
	gpuNodeOpen(h, gpuNodeObj())
	h.wantTexts("none", "GPU activity not found: no DCGM Exporter metrics", "No DCGM Exporter series in Prometheus.")
	if n := h.api.hits("/api/prometheus/gpu/nodes/gpu-1/advisory"); n != 0 {
		t.Errorf("read the advisory %d times", n)
	}
}

func TestNodeWithoutGPUReadsNoGPUActivity(t *testing.T) {
	h := newHarness(t)
	obj := gpuNodeObj()
	obj["status"] = map[string]any{"capacity": map[string]any{"cpu": "4"}}
	gpuNodeOpen(h, obj)
	h.wantNoTexts("cpu node", "GPU activity")
	if n := h.api.hits("/api/prometheus/gpu/nodes/gpu-1"); n != 0 {
		t.Errorf("read GPU activity %d times", n)
	}
}
