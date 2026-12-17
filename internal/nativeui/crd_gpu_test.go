package nativeui

import "testing"

func TestGPUOperators(t *testing.T) {
	const amd = "amd.com/deviceconfigs"
	runInfraCases(t, []infraCase{
		{name: "policy", kind: "nvidia.com/clusterpolicies", status: "Not Ready", tone: ToneDegraded, alerts: "GPU Operator not ready",
			obj:   `{"kind":"ClusterPolicy","spec":{"driver":{"enabled":true},"gds":{"enabled":false}},"status":{"state":"notReady"}}`,
			cells: map[string]string{"components": "Driver", "mig": "-"}, shows: []string{"GPUDirect Storage (off)"}},
		{name: "autoscaled service", kind: "apps.nvidia.com/nimservices", status: "Ready", tone: ToneHealthy,
			obj:   `{"kind":"NIMService","spec":{"image":{"repository":"nvcr.io/llama","tag":"1"},"scale":{"enabled":true,"hpa":{"minReplicas":1,"maxReplicas":4}}},"status":{"state":"Ready","availableReplicas":2}}`,
			cells: map[string]string{"model": "nvcr.io/llama:1", "replicas": "2 (1-4)"}},
		{name: "cache", kind: "apps.nvidia.com/nimcaches", status: "PVC-Created", tone: ToneDegraded,
			obj: `{"kind":"NIMCache","spec":{"source":{"hf":{"modelName":"m"}}},"status":{"state":"PVC-Created"}}`, cells: map[string]string{"source": "HF: m"}},
		{name: "pipeline", kind: "apps.nvidia.com/nimpipelines", status: "Unknown",
			obj: `{"kind":"NIMPipeline","spec":{"services":[{"enabled":false},{}]}}`, cells: map[string]string{"services": "1/2 enabled"}},
		{name: "amd condition wins", kind: amd, status: "Broken", tone: ToneUnhealthy, alerts: "Broken",
			obj:   `{"kind":"DeviceConfig","spec":{"driver":{"enable":true,"version":"6"}},"status":{"devicePlugin":{"desiredNumber":2,"availableNumber":2},"conditions":[{"type":"Ready","status":"False","reason":"Broken"}]}}`,
			cells: map[string]string{"driver": "Enabled (6)", "nodes": "2/2"}},
		{name: "amd counts", kind: amd, status: "Degraded", tone: ToneDegraded, obj: `{"kind":"DeviceConfig","status":{"driver":{"desiredNumber":2,"availableNumber":1}}}`, cells: map[string]string{"nodes": "1/2"}},
		{name: "amd nothing to run", kind: amd, status: "Unknown", obj: `{"kind":"DeviceConfig","status":{"driver":{"desiredNumber":0}}}`},
	})
}
