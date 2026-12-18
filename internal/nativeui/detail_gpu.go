package nativeui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/prometheus"
)

// The Node overview's GPU activity: what DCGM Exporter measured on each GPU
// or MIG slice of the node, and the efficiency advisory where the operator
// turned it on. The web's NodeGPUTelemetryStrip.

const (
	nodeGPUEvery         = 30 * time.Second
	nodeGPUAdvisoryEvery = 5 * time.Minute
	// The engine's fresh limit (gpuMaxFreshSampleAge).
	nodeGPUFreshFor = 300.0
)

type nodeGPU struct {
	due   map[string]time.Time
	tel   loaded[prometheus.GPUTelemetryResponse]
	telAt time.Time
	adv   loaded[prometheus.GPUAdvisoryResponse]
	advAt time.Time
}

var gpuSharingLabels = map[string]string{
	"exclusive": "Exclusive", "mig": "MIG", "time_sliced": "Time-sliced", "mps": "MPS shared", "hami": "Shared vGPU (HAMi)", "dra": "DRA",
}

var gpuProvenance = map[string][2]string{
	"uid_verified":   {"UID verified", "The series' Pod UID matches the live Pod."},
	"pod_label_only": {"Name matched", "Matched by Pod name and namespace; the Pod UID was not verified."},
	"device_only":    {"Device only", "The reading is not attributed to a Pod."},
}

// gpuComputeLabel says which DCGM metric a compute reading is: graphics-engine
// activity is the profiling metric, GPU_UTIL the coarser fallback.
func gpuComputeLabel(family string) string {
	switch family {
	case "gr_engine_util_ratio", "gr_engine_active":
		return "graphics engine active"
	case "dev_gpu_util_ratio", "dev_gpu_util":
		return "GPU utilization"
	}
	return "compute"
}

func gpuAgeText(seconds float64) string {
	s := int64(math.Max(0, math.Floor(seconds)))
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	case s < 86400:
		return fmt.Sprintf("%dh", s/3600)
	}
	return fmt.Sprintf("%dd", s/86400)
}

func gpuDeviceName(g *prometheus.GPUDeviceTelemetry) string {
	name := firstNonEmpty(g.Device, g.UUID, "GPU")
	if g.GPU != "" {
		name = "GPU " + g.GPU
	}
	if g.MIGInstanceID != "" {
		name += " · slice " + g.MIGInstanceID
		if g.MIGComputeInstanceID != "" {
			name += "/" + g.MIGComputeInstanceID
		}
	}
	return name
}

func gpuSharingText(g *prometheus.GPUDeviceTelemetry) string {
	if g.Sharing == "mig" && g.MIGProfile != "" {
		return "MIG " + g.MIGProfile
	}
	return orDefault(gpuSharingLabels[string(g.Sharing)], "Sharing unknown")
}

// gpuAged adds the time since the answer arrived to each reading's age: a
// paused poll must not keep a reading fresh.
func gpuAged(r *prometheus.GPUTelemetryResponse, at, now time.Time) []prometheus.GPUDeviceTelemetry {
	if r == nil || r.Status != prometheus.GPUTelemetryAvailable {
		return nil
	}
	elapsed := 0.0
	if !at.IsZero() {
		elapsed = math.Max(0, now.Sub(at).Seconds())
	}
	out := make([]prometheus.GPUDeviceTelemetry, len(r.Devices))
	for i, g := range r.Devices {
		g.SampleAgeSeconds += elapsed
		g.Fresh = g.Fresh && g.SampleAgeSeconds <= nodeGPUFreshFor
		out[i] = g
	}
	return out
}

// gpuAttributionText is whose work a node reading is, as far as that is known.
func gpuAttributionText(g *prometheus.GPUDeviceTelemetry) string {
	switch {
	case g.Pod != nil:
		return g.Pod.Namespace + "/" + g.Pod.Name
	case g.PodAccessWithheld:
		return "Pod hidden: its namespace is outside your access or Radar's view"
	case g.AttributionMismatch:
		return "Not attributed: the series' Pod UID does not match the live Pod"
	case g.ReadingScope == "device" && g.Sharing != "exclusive" && (len(g.CoResidentPods) > 0 || g.CoResidentWithheld > 0):
		lead := cond(g.Sharing == "unknown", "Pods on this GPU:", "Shared by")
		if len(g.CoResidentPods) == 0 {
			return fmt.Sprintf("%s %d hidden %s", lead, g.CoResidentWithheld, cond(g.CoResidentWithheld == 1, "Pod", "Pods"))
		}
		var names []string
		for _, p := range g.CoResidentPods {
			names = append(names, p.Namespace+"/"+p.Name)
		}
		return lead + " " + strings.Join(names, ", ") + cond(g.CoResidentWithheld > 0, fmt.Sprintf(" +%d hidden", g.CoResidentWithheld), "")
	}
	return "No Pod attributed"
}

// gpuSamePod: the advisory refreshes less often than readings, so a decision
// about a Pod that has since left the GPU must not label the one that took it.
func gpuSamePod(a, b *prometheus.GPUPodRef) bool {
	if a == nil {
		return true
	}
	return b != nil && a.Namespace == b.Namespace && a.Name == b.Name && (a.UID == "" || b.UID == "" || a.UID == b.UID)
}

func gpuSameDevice(d *prometheus.GPUAdvisoryDevice, g *prometheus.GPUDeviceTelemetry) bool {
	same := d.GPU == g.GPU
	if d.UUID != "" {
		same = d.UUID == g.UUID
	}
	return d.Node == g.Node && same && d.MIGInstanceID == g.MIGInstanceID && d.MIGComputeInstanceID == g.MIGComputeInstanceID && gpuSamePod(d.Pod, g.Pod)
}

func gpuAdvisoryFor(adv *prometheus.GPUAdvisoryResponse, g *prometheus.GPUDeviceTelemetry) *prometheus.GPUAdvisoryDevice {
	if adv == nil || adv.Status != prometheus.GPUTelemetryAvailable {
		return nil
	}
	for i := range adv.Devices {
		if gpuSameDevice(&adv.Devices[i], g) {
			return &adv.Devices[i]
		}
	}
	return nil
}

// gpuAdvisoryReason says why a GPU did not fire, in the web's words.
func gpuAdvisoryReason(d *prometheus.GPUAdvisoryDevice, window string, threshold float64) string {
	reason := string(d.Reason)
	switch reason {
	case "mig", "time_sliced", "mps", "hami", "dra":
		return "This GPU is shared or partitioned: " + gpuSharingLabels[reason] + ". One Pod's use cannot be judged."
	case "activity_above_threshold":
		return fmt.Sprintf("GPU compute (%s) was at or above %s%% in the last %s.", gpuComputeLabel(string(d.ComputeMetricFamily)), trimNumber(threshold), window)
	case "serving":
		return "Inference servers wait for requests while holding a GPU, so Radar does not judge them."
	case "stale":
		return "The newest reading is older than five minutes."
	case "window_incomplete":
		return "Radar does not have " + window + " of readings for this Pod on this GPU yet."
	case "sample_gap":
		return "Readings stopped for more than ten minutes in the last " + window + "."
	case "sharing_unknown":
		return "Radar could not confirm this GPU is unshared."
	case "sharing_changed":
		return "How this GPU is shared changed in the last " + window + "."
	case "pod_label_only":
		return "Readings are matched to this Pod by name only, not by its UID."
	case "device_only":
		return cond(d.Pod != nil, "Readings are not attributed to this Pod.", "Readings are not attributed to any Pod.")
	case "device_unknown":
		return "Readings do not name the physical GPU, so Radar cannot tell they all come from one device."
	case "pod_recreated":
		return "The Pod was recreated in the last " + window + "."
	case "migrated":
		return "The Pod moved to another GPU or node in the last " + window + "."
	case "access_denied":
		return "Its Pod is outside your access."
	case "no_pod_uid":
		return cond(d.Pod != nil, "no Pod UID on readings.", "Readings are not attributed to any Pod.")
	}
	return "Radar could not judge this GPU."
}

func trimNumber(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", f), "0"), ".")
}

func gpuWindow(adv *prometheus.GPUAdvisoryResponse) string {
	return fmt.Sprintf("%dh", int(math.Round(float64(adv.WindowSeconds)/3600)))
}

var gpuStateNotice = map[prometheus.GPUTelemetryState]string{
	prometheus.GPUTelemetryPrometheusUnavailable: "GPU activity not connected",
	prometheus.GPUTelemetryQueryFailed:           "GPU activity unavailable",
	prometheus.GPUTelemetryAccessDenied:          "GPU activity not permitted",
	prometheus.GPUTelemetryScopeUnprovable:       "GPU activity withheld for this cluster",
	prometheus.GPUTelemetryNoDCGMSeries:          "GPU activity not found: no DCGM Exporter metrics",
	prometheus.GPUTelemetryNoGPURequested:        "No GPU requested",
}

func gpuScopeWithheld(s *prometheus.ClusterScope) bool {
	if s == nil {
		return false
	}
	switch s.State {
	case "several_clusters", "label_missing", "unknown":
		return true
	}
	return false
}

// nodeGPUSection reads only while drawn, and only for a node that shows signs
// of a GPU DCGM Exporter can measure.
func (a *App) nodeGPUSection(c *ui.Context, d *detailState) {
	if d.item.Kind != "Node" || d.item.CRD || d.item.Group != "" || d.name == "" || !usesDcgmGPU(d.read.Resource, "Node") {
		return
	}
	v, fresh := detailOwn[nodeGPU](d, "node-gpu")
	if fresh {
		v.due = map[string]time.Time{}
	}
	name := d.name
	caps := a.capsFor("")
	advisoryOn := caps != nil && caps.GPUAdvisory
	if !a.switching() {
		pollRead(a, v.due, "telemetry", &v.tel, nodeGPUEvery, func(ctx context.Context) (prometheus.GPUTelemetryResponse, error) {
			var out prometheus.GPUTelemetryResponse
			err := a.client.promRead(ctx, objectPath("/prometheus/gpu/nodes", name), nil, &out)
			return out, err
		}, func() {
			if v.tel.err == nil {
				v.telAt = time.Now()
			}
		})
		if advisoryOn && v.tel.ok && v.tel.data.Status == prometheus.GPUTelemetryAvailable {
			pollRead(a, v.due, "advisory", &v.adv, nodeGPUAdvisoryEvery, func(ctx context.Context) (prometheus.GPUAdvisoryResponse, error) {
				var out prometheus.GPUAdvisoryResponse
				err := a.client.promRead(ctx, objectPath("/prometheus/gpu/nodes", name)+"/advisory", nil, &out)
				return out, err
			}, func() {
				if v.adv.err == nil {
					v.advAt = time.Now()
				}
			})
		}
		c.After(15 * time.Second)
	}
	p := a.pal()
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Text(c, "GPU activity").Bold().TextColor(p.Text2).FontSize(13)
		a.nodeGPUBody(c, p, v, advisoryOn, caps != nil && caps.GPUAdvisoryValidation, time.Now())
	})
}

func nodeGPUNotice(c *ui.Context, p *palette, title, text string) {
	ui.Column(c.Key("notice")).Gap(2).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
		if text != "" {
			ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		}
	})
}

func gpuSourceLine(c *ui.Context, p *palette) {
	ui.Text(c.Key("source"), "Measured by DCGM Exporter through Prometheus. Separate from the GPUs Kubernetes has allocated.").
		FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
}

func (a *App) nodeGPUBody(c *ui.Context, p *palette, v *nodeGPU, advisoryOn, showReasons bool, now time.Time) {
	pgScreenStale(c, p, v.tel.err, v.tel.ok, v.telAt)
	if !v.tel.ok || v.tel.data.Status != prometheus.GPUTelemetryAvailable {
		switch r := &v.tel.data; {
		case !v.tel.ok && v.tel.err == nil:
			ui.Text(c.Key("loading"), "Loading GPU activity…").FontSize(12).TextColor(p.Text3)
		case !v.tel.ok:
			nodeGPUNotice(c, p, "GPU activity unavailable", v.tel.err.Error())
		case r.Status == prometheus.GPUTelemetryScopeUnprovable && gpuScopeWithheld(r.ClusterScope):
			nodeGPUNotice(c, p, gpuStateNotice[r.Status], r.ClusterScope.Note)
		case r.Status == prometheus.GPUTelemetryNoSeriesForTarget:
			nodeGPUNotice(c, p, "No GPU activity readings for this node", r.Reason)
		default:
			nodeGPUNotice(c, p, orDefault(gpuStateNotice[r.Status], "GPU activity state unknown"), r.Reason)
		}
		gpuSourceLine(c, p)
		return
	}
	var adv *prometheus.GPUAdvisoryResponse
	if advisoryOn && v.adv.ok && v.adv.data.Status == prometheus.GPUTelemetryAvailable {
		adv = &v.adv.data
		pgScreenStale(c.Key("adv-stale"), p, v.adv.err, v.adv.ok, v.advAt)
	}
	if r := v.tel.data.Reason; r != "" {
		ui.Text(c.Key("partial"), r).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
	}
	if adv != nil {
		for _, d := range adv.Devices {
			if d.Reason == "no_pod_uid" && d.Pod != nil {
				gpuPodUIDHint(c, p)
				break
			}
		}
	}
	for i, g := range gpuAged(&v.tel.data, v.telAt, now) {
		ui.Column(c.Key(fmt.Sprint("gpu", i, g.Node, g.UUID, g.GPU, g.MIGInstanceID))).Gap(6).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
			a.nodeGPUDevice(c, p, &g, adv, showReasons)
		})
	}
	gpuSourceLine(c, p)
}

func gpuPodUIDHint(c *ui.Context, p *palette) {
	nodeGPUNotice(c.Key("uid-hint"), p, "GPU efficiency advisories need Pod UIDs on GPU readings",
		"DCGM Exporter adds each Pod's UID to its readings only when started with --kubernetes-enable-pod-uid (or DCGM_EXPORTER_KUBERNETES_ENABLE_POD_UID=true; with the NVIDIA GPU Operator, set it under dcgmExporter.env). It is off by default. Turn it on, and the advisory can judge a Pod after 24 hours of readings.")
}

func (a *App) nodeGPUDevice(c *ui.Context, p *palette, g *prometheus.GPUDeviceTelemetry, adv *prometheus.GPUAdvisoryResponse, showReasons bool) {
	decision := gpuAdvisoryFor(adv, g)
	ui.Row(c.Key("head")).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, gpuDeviceName(g)).FontSize(12).Bold().TextColor(p.Text)
		if g.ModelName != "" {
			ui.Text(c, g.ModelName).FontSize(12).TextColor(p.Text3)
		}
		capBadge(c, gpuSharingText(g), "structural")
		if !g.Fresh {
			capBadge(c, "stale · "+gpuAgeText(g.SampleAgeSeconds)+" ago", "warning").Tooltip("The newest reading is older than five minutes.")
		}
		if decision != nil && decision.Fire {
			capBadge(c, "compute-quiet "+gpuWindow(adv), "info").Tooltip(fmt.Sprintf("GPU compute under %s%% for the last %s", trimNumber(adv.ThresholdPercent), gpuWindow(adv)))
		}
	})
	ui.Row(c.Key("who")).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		who := gpuAttributionText(g)
		t := ui.Text(c, who).FontSize(12).TextColor(cond(g.Pod != nil, p.Text, p.Text2)).Wrap().MinWidth(0).Selectable()
		if g.Pod != nil {
			t.Font(fontMono)
		}
		if pv, ok := gpuProvenance[string(g.Provenance)]; ok {
			capBadge(c, pv[0], "note").Tooltip(pv[1])
		}
	})
	if g.ReadingScope == "pod" && g.Sharing != "exclusive" && g.Sharing != "mig" {
		ui.Text(c.Key("unconfirmed"), "Radar could not confirm this GPU is unshared, so the reading may include other Pods' work.").FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
	}
	if decision != nil {
		a.nodeGPUAdvice(c.Key("advice"), p, decision, adv, showReasons)
	}
	ui.Row(c.Key("readings")).Gap(8).MinWidth(0).Children(func() {
		reading := func(key, label string, value func()) {
			ui.Column(c.Key(key)).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, label).FontSize(11).TextColor(p.Text3)
				ui.Row(c).Gap(4).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(value)
			})
		}
		ink := cond(g.Fresh, p.Text, p.Text3)
		reading("compute", "Compute", func() {
			if g.ComputePercent == nil {
				ui.Text(c, "not reported").FontSize(12).TextColor(p.Text3).Tooltip("No compute reading was reported")
				return
			}
			ui.Text(c, fmt.Sprintf("%.0f%%", math.Round(*g.ComputePercent))).FontSize(12).Bold().TextColor(ink)
			ui.Text(c, gpuComputeLabel(string(g.ComputeMetricFamily))).FontSize(11).TextColor(p.Text3)
		})
		reading("vram", "VRAM", func() {
			if g.FBUsedBytes == nil {
				ui.Text(c, "not reported").FontSize(12).TextColor(p.Text3)
				return
			}
			ui.Text(c, bytesOf(float64(*g.FBUsedBytes))).FontSize(12).Bold().TextColor(ink)
			if g.FBTotalBytes != nil {
				ui.Text(c, "/ "+bytesOf(float64(*g.FBTotalBytes))).FontSize(12).TextColor(p.Text3)
			}
		})
	})
}

func (a *App) nodeGPUAdvice(c *ui.Context, p *palette, d *prometheus.GPUAdvisoryDevice, adv *prometheus.GPUAdvisoryResponse, showReasons bool) {
	window := gpuWindow(adv)
	if !d.Fire {
		if showReasons {
			ui.Text(c, "No advisory: "+gpuAdvisoryReason(d, window, adv.ThresholdPercent)).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
		}
		return
	}
	ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, fmt.Sprintf("Compute-quiet: GPU compute under %s%% for %s.", trimNumber(adv.ThresholdPercent), window)).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
		pod := d.Pod
		if pod == nil {
			return
		}
		kind, group, name := "Pod", "", pod.Name
		if d.Workload != nil {
			kind, group, name = d.Workload.Kind, d.Workload.Group, d.Workload.Name
		}
		label := "Open " + kind + " " + name
		l := ui.Text(c.Key("open"), label).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label)
		if l.Hovered() {
			l.Underline()
		}
		if l.Clicked() {
			a.openRef(kind, group, pod.Namespace, name)
		}
	})
}
