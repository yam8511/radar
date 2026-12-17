package nativeui

import (
	"fmt"
	"strings"
	"time"
)

// gpuKinds are the GPU operators': NVIDIA's, its NIM operator's and AMD's.
var gpuKinds = map[string]kindView{
	"nvidia.com/clusterpolicies":  {status: nvidiaStatus, cells: nvidiaPolicyCells, sections: nvidiaPolicySections},
	"nvidia.com/nvidiadrivers":    {status: nvidiaStatus, cells: nvidiaDriverCells, sections: nvidiaDriverSections},
	"apps.nvidia.com/nimservices": {status: nimStatus, cells: nimServiceCells},
	"apps.nvidia.com/nimcaches":   {status: nimStatus, cells: nimCacheCells},
	"apps.nvidia.com/nimpipelines": {status: nimStatus, cells: func(obj map[string]any, r *Row, _ time.Time) {
		r.cells[colStatus] = badgeCell(nimStatus(obj))
		r.cells["services"] = plainCell(nimPipelineServices(obj))
	}},
	"amd.com/deviceconfigs": {status: amdStatus, cells: amdCells},
}

// --- NVIDIA GPU operator ---

func nvidiaStatus(obj map[string]any) (string, Tone) {
	switch s := str(obj, "status", "state"); s {
	case "ready":
		return "Ready", ToneHealthy
	case "notReady":
		return "Not Ready", ToneDegraded
	case "disabled":
		return "Disabled", ToneNeutral
	default:
		return orDefault(s, "Unknown"), ToneNeutral
	}
}

var nvidiaComponents = [][2]string{
	{"driver", "Driver"}, {"toolkit", "Container Toolkit"}, {"devicePlugin", "Device Plugin"}, {"dcgmExporter", "DCGM Exporter"},
	{"dcgm", "DCGM"}, {"gfd", "GPU Feature Discovery"}, {"migManager", "MIG Manager"}, {"nodeStatusExporter", "Node Status Exporter"},
	{"vgpuManager", "vGPU Manager"}, {"gds", "GPUDirect Storage"},
}

// nvidiaParts are the components the policy turns on and off; one it says
// nothing about is left out.
func nvidiaParts(obj map[string]any) (on, all []string) {
	for _, c := range nvidiaComponents {
		enabled, set := dig(obj, "spec", c[0], "enabled").(bool)
		switch {
		case !set:
		case enabled:
			on, all = append(on, c[1]), append(all, c[1])
		default:
			all = append(all, c[1]+" (off)")
		}
	}
	return on, all
}

func nvidiaPolicyCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(nvidiaStatus(obj))
	on, _ := nvidiaParts(obj)
	text := strings.Join(on, ", ")
	r.cells["components"] = plainCell(text).tipped(text)
	r.cells["mig"] = plainCell(str(obj, "spec", "mig", "strategy"))
}

func nvidiaPolicySections(obj map[string]any, _ time.Time) []Section {
	status, tone := nvidiaStatus(obj)
	alert := Section{}
	if status == "Not Ready" {
		alert = alertSection(ToneDegraded, "GPU Operator not ready", "One or more operator components have not reached ready state.")
	}
	_, all := nvidiaParts(obj)
	return []Section{alert,
		factSection("Operator Status", toned("State", status, tone), kv("Operator Namespace", str(obj, "status", "namespace")),
			kv("MIG Strategy", str(obj, "spec", "mig", "strategy"))),
		infraTags(fmt.Sprintf("Components (%d)", len(all)), all)}
}

func nvidiaDriverCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(nvidiaStatus(obj))
	r.cells["driverType"] = plainCell(str(obj, "spec", "driverType"))
	r.cells["version"] = plainCell(val(obj, "spec", "version"))
}

func nvidiaDriverSections(obj map[string]any, _ time.Time) []Section {
	status, tone := nvidiaStatus(obj)
	alert := Section{}
	if status == "Not Ready" {
		alert = alertSection(ToneDegraded, "Driver rollout not ready", "The driver DaemonSet has not reached ready state on all selected nodes.")
	}
	precompiled := Field{Label: "Precompiled"}
	if v, ok := dig(obj, "spec", "usePrecompiled").(bool); ok {
		precompiled.Value = yesNo(v)
	}
	return []Section{alert,
		factSection("Driver", toned("State", status, tone), kv("Type", str(obj, "spec", "driverType")), kv("Version", val(obj, "spec", "version")),
			infraMono("Image", str(obj, "spec", "image")), infraMono("Repository", str(obj, "spec", "repository")), precompiled),
		infraTags("Node Selector", pairs(strMap(obj, "spec", "nodeSelector")))}
}

// --- NVIDIA NIM operator ---

func nimStatus(obj map[string]any) (string, Tone) {
	switch s := str(obj, "status", "state"); s {
	case "Ready":
		return s, ToneHealthy
	case "Failed":
		return s, ToneUnhealthy
	case "NotReady", "Pending", "InProgress", "Started", "PVC-Created":
		return s, ToneDegraded
	default:
		return orDefault(s, "Unknown"), ToneNeutral
	}
}

func nimServiceCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(nimStatus(obj))
	model := str(obj, "status", "model", "name")
	if model == "" {
		model = str(obj, "spec", "image", "repository")
		if tag := val(obj, "spec", "image", "tag"); model != "" && tag != "" {
			model += ":" + tag
		}
	}
	r.cells["model"] = plainCell(model).tipped(model)
	r.cells["replicas"] = plainCell(nimReplicas(obj))
}

func nimReplicas(obj map[string]any) string {
	available := infraCount(obj, "status", "availableReplicas")
	if dig(obj, "spec", "scale", "enabled") == true {
		low, high := val(obj, "spec", "scale", "hpa", "minReplicas"), val(obj, "spec", "scale", "hpa", "maxReplicas")
		if low != "" && high != "" {
			return available + " (" + low + "-" + high + ")"
		}
		return available + " (hpa)"
	}
	if desired := val(obj, "spec", "replicas"); desired != "" {
		return available + "/" + desired
	}
	return available
}

func nimCacheCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(nimStatus(obj))
	source := nimCacheSource(obj)
	r.cells["source"] = plainCell(source).tipped(source)
	r.cells["storage"] = plainCell(val(obj, "spec", "storage", "pvc", "size"))
}

// nimCacheSource is where the model comes from; a source that names no model
// reads as none.
func nimCacheSource(obj map[string]any) string {
	source, _ := dig(obj, "spec", "source").(map[string]any)
	for _, s := range []struct {
		key, label string
		model      []string
	}{
		{"ngc", "NGC", []string{"modelPuller", "modelEndpoint"}},
		{"dataStore", "DataStore", []string{"modelName", "datasetName"}},
		{"hf", "HF", []string{"modelName", "datasetName"}},
	} {
		if source[s.key] == nil {
			continue
		}
		if model := firstNonEmpty(str(source, s.key, s.model[0]), str(source, s.key, s.model[1])); model != "" {
			return s.label + ": " + model
		}
		return ""
	}
	return ""
}

func nimPipelineServices(obj map[string]any) string {
	services := list(obj, "spec", "services")
	enabled := 0
	for _, s := range services {
		if s["enabled"] != false {
			enabled++
		}
	}
	if enabled < len(services) {
		return fmt.Sprintf("%d/%d enabled", enabled, len(services))
	}
	return fmt.Sprint(len(services))
}

// --- AMD GPU operator ---

func amdStatus(obj map[string]any) (string, Tone) {
	ready := conditionOf(obj, "Ready")
	switch str(ready, "status") {
	case "False":
		return firstNonEmpty(str(ready, "reason"), "NotReady"), ToneUnhealthy
	case "True":
		return "Ready", ToneHealthy
	}
	// A version of the operator without conditions reports only counts.
	parts, short := 0, false
	for _, key := range []string{"driver", "devicePlugin", "metricsExporter", "configManager"} {
		if desired := n64(obj, "status", key, "desiredNumber"); desired > 0 {
			parts++
			short = short || n64(obj, "status", key, "availableNumber") < desired
		}
	}
	switch {
	case parts == 0:
		return "Unknown", ToneNeutral
	case short:
		return "Degraded", ToneDegraded
	}
	return "Ready", ToneHealthy
}

func amdCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(amdStatus(obj))
	driver := ""
	if on, ok := dig(obj, "spec", "driver", "enable").(bool); ok {
		driver = cond(on, "Enabled", "Disabled")
		if v := val(obj, "spec", "driver", "version"); on && v != "" {
			driver += " (" + v + ")"
		}
	}
	r.cells["driver"] = plainCell(driver)
	image := str(obj, "spec", "devicePlugin", "devicePluginImage")
	r.cells["devicePluginImage"] = plainCell(image).tipped(image)
	from := "devicePlugin"
	if dig(obj, "status", from) == nil {
		from = "driver"
	}
	nodes := ""
	if desired := n64(obj, "status", from, "desiredNumber"); desired > 0 {
		nodes = fmt.Sprintf("%d/%d", n64(obj, "status", from, "availableNumber"), desired)
	}
	r.cells["nodes"] = plainCell(nodes)
}
