package nativeui

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/prometheus"
)

const (
	hamiEvery        = 30 * time.Second
	hamiPodLimit     = 50
	hamiClusterRows  = 50
	hamiSourceNote   = "vGPU readings from HAMi's vGPU monitor through Prometheus. Where DCGM Exporter reports a GPU, its readings are shown, not HAMi's."
	hamiSharedNote   = "Each row is the container's own reading. A shared GPU's readings are never divided between its Pods."
	hamiTruncatedMsg = "Prometheus answered with more series than Radar returns in one response, so none of them are shown."
)

var hamiWorkloadPods = map[string]bool{
	"deployments": true, "statefulsets": true, "daemonsets": true, "replicasets": true, "jobs": true, "rollouts": true,
}

func hamiPctText(v *float64) string {
	if v == nil {
		return "not reported"
	}
	return fmt.Sprintf("%.0f%%", math.Round(hamiPercent(*v)))
}

func hamiMemText(a *hamiAlloc) string {
	switch {
	case a.MemUsed == nil && a.MemLimit == nil:
		return "not reported"
	case a.MemLimit == nil || *a.MemLimit <= 0:
		return bytesOf(*a.MemUsed)
	case a.MemUsed == nil:
		return "? / " + bytesOf(*a.MemLimit)
	}
	return fmt.Sprintf("%s / %s (%.0f%%)", bytesOf(*a.MemUsed), bytesOf(*a.MemLimit), math.Round(*a.MemUsed / *a.MemLimit * 100))
}

func hamiKernelText(v *float64) string {
	if v == nil {
		return "—"
	}
	return gpuAgeText(*v) + " ago"
}

func hamiShortUUID(u string) string {
	if len(u) > 16 {
		return u[:16] + "…"
	}
	return u
}

// hamiDeviceLabel names the GPU an allocation sits on.
func hamiDeviceLabel(r *hamiRead, a *hamiAlloc, withNode bool) string {
	if d := r.deviceOf(a); d != nil && d.Index != "" {
		if withNode && d.Node != "" {
			return d.Node + " · GPU " + d.Index
		}
		return "GPU " + d.Index
	}
	return orDefault(hamiShortUUID(a.UUID), "vGPU "+a.VDevice)
}

func hamiFailedOn(r *hamiRead, nodes ...string) bool {
	for _, n := range r.Failed {
		if len(nodes) == 0 || slices.Contains(nodes, n) {
			return true
		}
	}
	return false
}

func hamiIncomplete(c *ui.Context, p *palette, text string) {
	ui.Row(c.Key("hami-failed")).Gap(6).Padding(6, 10).Radius(6).Background(p.Warning.Alpha(0.08)).MinWidth(0).Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
	})
}

// hamiState draws the read's loading, refusal and failure states and says
// whether the readings can be drawn.
func hamiState(c *ui.Context, p *palette, l *loaded[hamiRead], at time.Time) bool {
	switch {
	case !l.ok && l.err == nil:
		ui.Text(c.Key("hami-loading"), "Loading HAMi readings…").FontSize(12).TextColor(p.Text3)
		return false
	case !l.ok && hamiQuiet(l.err):
		return false
	case !l.ok && statusCode(l.err) == http.StatusForbidden:
		nodeGPUNotice(c.Key("hami-denied"), p, "HAMi readings not permitted", l.err.Error())
		return false
	case !l.ok:
		nodeGPUNotice(c.Key("hami-error"), p, "HAMi readings unavailable", l.err.Error())
		return false
	}
	if !hamiQuiet(l.err) {
		pgScreenStale(c.Key("hami-stale"), p, l.err, l.ok, at)
	}
	if l.data.Truncated {
		nodeGPUNotice(c.Key("hami-truncated"), p, "HAMi readings too large to show", hamiTruncatedMsg)
		return false
	}
	return true
}

// ---- Node page --------------------------------------------------------------

// nodeHAMi is what HAMi adds to a node's GPU activity: the GPUs DCGM did not
// list, and the containers sharing the node's GPUs.
func (a *App) nodeHAMi(c *ui.Context, p *palette, v *nodeGPU, dcgm []prometheus.GPUDeviceTelemetry) {
	if v.tel.ok && v.tel.data.Status == prometheus.GPUTelemetryPrometheusUnavailable {
		return
	}
	ui.Column(c.Key("hami")).Gap(8).MinWidth(0).Children(func() {
		if !hamiState(c, p, &v.hami, v.hamiAt) {
			return
		}
		r := &v.hami.data
		if !r.found() {
			if len(dcgm) == 0 {
				ui.Text(c.Key("hami-none"), "No HAMi metrics found for this node.").FontSize(12).TextColor(p.Text3)
			}
			return
		}
		if hamiFailedOn(r) {
			hamiIncomplete(c, p, "HAMi's monitor on this node reported a failed collection, so its readings may be incomplete.")
		}
		for i := range r.Devices {
			h := &r.Devices[i]
			if hamiCovered(h, dcgm) {
				continue
			}
			ui.Column(c.Key("hami-gpu-"+h.Node+h.UUID+h.Index)).Gap(6).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
				a.hamiDeviceCard(c, p, r, h)
			})
		}
		if len(r.Allocs) > 0 {
			ui.Text(c.Key("hami-allocs-title"), "vGPU allocations (HAMi)").FontSize(12).Bold().TextColor(p.Text2).MarginTop(4)
			a.hamiAllocTable(c.Key("hami-allocs"), p, r, r.Allocs, true, false)
		} else if len(r.Devices) > 0 {
			ui.Text(c.Key("hami-no-allocs"), "No vGPU allocations on this node's GPUs.").FontSize(12).TextColor(p.Text3)
		}
		ui.Text(c.Key("hami-source"), hamiSourceNote).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
	})
}

func (a *App) hamiDeviceCard(c *ui.Context, p *palette, r *hamiRead, h *hamiDevice) {
	ui.Row(c.Key("head")).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, "GPU "+orDefault(h.Index, "?")).FontSize(12).Bold().TextColor(p.Text)
		if h.Type != "" {
			ui.Text(c, h.Type).FontSize(12).TextColor(p.Text3)
		}
		capBadge(c, "HAMi", "note").Tooltip("Reported by HAMi's vGPU monitor. DCGM Exporter has no readings for this GPU.")
		n := len(r.allocsOn(h))
		capBadge(c, plural(n, "vGPU allocation", "vGPU allocations"), "structural")
	})
	g := mergeGPUReading(nil, h)
	gpuReadings(c, p, g, p.Text, "")
	hamiExtras(c, p, h)
}

// gpuReadings is the Compute and memory pair, each marked with its source
// when HAMi supplied it.
func gpuReadings(c *ui.Context, p *palette, g gpuReading, ink ui.Color, computeLabel string) {
	ui.Row(c.Key("readings")).Gap(8).MinWidth(0).Children(func() {
		reading := func(key, label string, value func()) {
			ui.Column(c.Key(key)).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, label).FontSize(11).TextColor(p.Text3)
				ui.Row(c).Gap(4).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(value)
			})
		}
		reading("compute", "Compute", func() {
			if g.Compute == nil {
				ui.Text(c, "not reported").FontSize(12).TextColor(p.Text3).Tooltip("No compute reading was reported")
				return
			}
			ui.Text(c, fmt.Sprintf("%.0f%%", math.Round(*g.Compute))).FontSize(12).Bold().TextColor(ink)
			if g.ComputeFrom == "HAMi" {
				ui.Text(c, "GPU utilization").FontSize(11).TextColor(p.Text3)
				capBadge(c, "HAMi", "note").Tooltip("DCGM Exporter reported no compute for this GPU; this is HAMi's reading.")
			} else if computeLabel != "" {
				ui.Text(c, computeLabel).FontSize(11).TextColor(p.Text3)
			}
		})
		reading("vram", "VRAM", func() {
			if g.Mem == nil {
				ui.Text(c, "not reported").FontSize(12).TextColor(p.Text3)
				return
			}
			ui.Text(c, bytesOf(*g.Mem)).FontSize(12).Bold().TextColor(ink)
			if g.MemTotal != nil {
				ui.Text(c, "/ "+bytesOf(*g.MemTotal)).FontSize(12).TextColor(p.Text3)
			}
			if g.MemFrom == "HAMi" {
				ui.Text(c, "used").FontSize(11).TextColor(p.Text3)
				capBadge(c, "HAMi", "note").Tooltip("DCGM Exporter reported no memory for this GPU; this is HAMi's reading.")
			}
		})
	})
}

// hamiExtras are the small facts HAMi reports beside compute and memory.
func hamiExtras(c *ui.Context, p *palette, h *hamiDevice) {
	if h == nil {
		return
	}
	var facts []string
	if h.Temp != nil {
		facts = append(facts, fmt.Sprintf("%.0f °C", *h.Temp))
	}
	if h.Power != nil {
		facts = append(facts, fmt.Sprintf("%.0f W", *h.Power))
	}
	if h.MemCtrl != nil {
		facts = append(facts, "memory controller "+hamiPctText(h.MemCtrl))
	}
	if h.ECCCorrected != nil || h.ECCFatal != nil {
		ecc := func(v *float64) string {
			if v == nil {
				return "?"
			}
			return fmt.Sprintf("%.0f", *v)
		}
		facts = append(facts, "ECC "+ecc(h.ECCCorrected)+" corrected · "+ecc(h.ECCFatal)+" uncorrected")
	}
	if len(facts) == 0 {
		return
	}
	ui.Text(c.Key("hami-extras"), "HAMi: "+strings.Join(facts, " · ")).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0).
		Tooltip("Temperature, power, memory-controller use and lifetime ECC errors, as HAMi's vGPU monitor reports them.")
}

func (a *App) hamiAllocTable(c *ui.Context, p *palette, r *hamiRead, allocs []hamiAlloc, showPod, withNode bool) {
	cols := []capCol{
		{title: "Container", share: 1},
		{title: "vGPU memory", tip: "Used / the vGPU limit HAMi enforces", share: 2},
		{title: "SM", tip: "The container's streaming-multiprocessor use", width: 52},
		{title: "Last kernel", tip: "Time since the container last launched a kernel; reported only after one ran", width: 92},
		{title: "GPU", width: 76},
	}
	if showPod {
		cols = append([]capCol{{title: "Pod", share: 2}}, cols...)
	}
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Surface).ClipX().MinWidth(0).Children(func() {
		capTable(c, p, cond(showPod, float32(560), 440), cols, len(allocs), true, func(row, col int) {
			x := &allocs[row]
			if !showPod {
				col++
			}
			switch col {
			case 0:
				label := x.Namespace + "/" + x.Pod
				l := ui.Text(c, label).FontSize(12).Font(fontMono).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Open Pod " + label).Wrap().MinWidth(0)
				if l.Hovered() {
					l.Underline()
				}
				if l.Clicked() && x.Pod != "" {
					a.openRef("Pod", "", x.Namespace, x.Pod)
				}
			case 1:
				ui.Text(c, orDefault(x.Container, "—")).FontSize(12).Font(fontMono).TextColor(p.Text).Wrap().MinWidth(0)
			case 2:
				ui.Text(c, hamiMemText(x)).FontSize(12).TextColor(cond(x.MemUsed == nil && x.MemLimit == nil, p.Text3, p.Text)).Wrap().MinWidth(0)
			case 3:
				ui.Text(c, hamiPctText(x.SM)).FontSize(12).TextColor(cond(x.SM == nil, p.Text3, p.Text))
			case 4:
				t := ui.Text(c, hamiKernelText(x.LastKernel)).FontSize(12).TextColor(cond(x.LastKernel == nil, p.Text3, p.Text))
				if x.LastKernel == nil {
					t.Tooltip("Not reported: HAMi reports it only after the container launched a kernel.")
				}
			case 5:
				ui.Text(c, hamiDeviceLabel(r, x, withNode)).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Tooltip(x.UUID)
			}
		})
	})
}

// ---- Pod and workload pages -------------------------------------------------

type hamiPods struct {
	read  hamiRead
	pods  int
	total int
	cut   bool
}

type hamiPodState struct {
	due map[string]time.Time
	l   loaded[hamiPods]
	at  time.Time
}

// hamiWorkloadPanel is the Pod's, or the workload's Pods', own vGPU use. It
// reads only while the Metrics tab is drawn.
func (a *App) hamiWorkloadPanel(c *ui.Context, p *palette, d *detailState) {
	kind := d.item.Kind
	if kind == "Node" || d.item.CRD && kind != "Rollout" || d.name == "" || !usesDcgmGPU(d.read.Resource, kind) {
		return
	}
	if kind != "Pod" && !hamiWorkloadPods[d.item.Resource] {
		return
	}
	if d.prom == nil || d.prom.status == nil || !d.prom.status.Connected {
		return
	}
	v, fresh := detailOwn[hamiPodState](d, "hami-pods")
	if fresh {
		v.due = map[string]time.Time{}
	}
	ns, name, resource := d.namespace, d.name, d.item.Resource
	node := str(d.read.Resource, "spec", "nodeName")
	if !a.switching() {
		pollRead(a, v.due, "hami", &v.l, hamiEvery, func(ctx context.Context) (hamiPods, error) {
			return a.client.readPodsHAMi(ctx, kind, resource, ns, name, node)
		}, func() {
			if v.l.err == nil {
				v.at = time.Now()
			}
		})
		c.After(15 * time.Second)
	}
	l := loaded[hamiRead]{ok: v.l.ok, err: v.l.err, data: v.l.data.read}
	if !l.ok && hamiQuiet(l.err) {
		return
	}
	who := cond(kind == "Pod", "this Pod", "this workload's Pods")
	appPanel(c, p, "vGPU usage (HAMi)", func() {
		if !hamiState(c, p, &l, v.at) {
			return
		}
		r := &l.data
		if kind != "Pod" && v.l.data.total == 0 {
			ui.Text(c.Key("hami-no-pods"), "This workload has no Pods to read.").FontSize(12).TextColor(p.Text3)
			return
		}
		if v.l.data.cut {
			ui.Text(c.Key("hami-cut"), fmt.Sprintf("Reading the first %d of %d Pods.", v.l.data.pods, v.l.data.total)).FontSize(12).TextColor(p.Text2)
		}
		if len(r.Allocs) == 0 {
			ui.Text(c.Key("hami-none"), "No HAMi metrics found for "+who+".").FontSize(12).TextColor(p.Text3)
			return
		}
		if hamiFailedOn(r) {
			hamiIncomplete(c, p, "HAMi's monitor on "+cond(kind == "Pod", "this Pod's node", "a node of these Pods")+" reported a failed collection, so the readings may be incomplete.")
		}
		a.hamiAllocTable(c.Key("hami-allocs"), p, r, r.Allocs, kind != "Pod", false)
		ui.Text(c.Key("hami-note"), hamiSharedNote).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
	})
}

func (c *Client) readPodsHAMi(ctx context.Context, kind, resource, ns, name, node string) (hamiPods, error) {
	out := hamiPods{pods: 1, total: 1}
	pods, nodes := []string{name}, []string{node}
	if kind != "Pod" {
		var rp runPods
		if err := c.do(ctx, http.MethodGet, objectPath("/workloads", resource, ns, name)+"/pods", url.Values{"limit": {fmt.Sprint(hamiPodLimit)}}, &rp); err != nil {
			return out, err
		}
		pods, nodes = nil, nil
		for _, p := range rp.Pods {
			pods = append(pods, p.Name)
			if p.NodeName != "" && !slices.Contains(nodes, p.NodeName) {
				nodes = append(nodes, p.NodeName)
			}
		}
		out.pods, out.total, out.cut = len(pods), max(rp.Total, len(pods)), rp.Truncated
		if len(pods) == 0 {
			return out, nil
		}
	}
	r, err := c.hamiQueries(ctx, hamiAllocsByPods(ns, pods, nodes))
	out.read = r
	return out, err
}

// ---- GPUs screen ------------------------------------------------------------

type hamiCluster struct {
	read    hamiRead
	dcgm    []prometheus.GPUDeviceTelemetry
	dcgmErr string
}

type hamiClusterState struct {
	due map[string]time.Time
	l   loaded[hamiCluster]
	at  time.Time
}

func (c *Client) readClusterHAMi(ctx context.Context) (hamiCluster, error) {
	var out hamiCluster
	r, err := c.hamiQueries(ctx, hamiHostQuery(""), hamiAllAllocs())
	out.read = r
	if err != nil || len(r.Devices) == 0 {
		return out, err
	}
	var dcgm prometheus.GPUTelemetryResponse
	switch err := c.promRead(ctx, "/prometheus/gpu/cluster", nil, &dcgm); {
	case err != nil:
		out.dcgmErr = err.Error()
	case dcgm.Status == prometheus.GPUTelemetryAvailable:
		out.dcgm = dcgm.Devices
	case dcgm.Status != prometheus.GPUTelemetryNoDCGMSeries && dcgm.Status != prometheus.GPUTelemetryNoSeriesForTarget:
		out.dcgmErr = orDefault(dcgm.Reason, string(dcgm.Status))
	}
	return out, nil
}

// dcgmFor is DCGM's whole-GPU reading of a HAMi device.
func dcgmFor(dcgm []prometheus.GPUDeviceTelemetry, h *hamiDevice) *prometheus.GPUDeviceTelemetry {
	for i := range dcgm {
		g := &dcgm[i]
		if g.MIGInstanceID == "" && hamiDeviceFor(&hamiRead{Devices: []hamiDevice{*h}}, g) != nil {
			return g
		}
	}
	return nil
}

// gpuHAMiCard is the GPUs Overview's view of HAMi-shared GPUs.
func (a *App) gpuHAMiCard(c *ui.Context, ws *gpuWorkspace) {
	if ws == nil || ws.Prometheus == nil || ws.Prometheus.State != "connected" {
		return
	}
	v := a.gpu
	if v.hami == nil {
		v.hami = &hamiClusterState{due: map[string]time.Time{}}
	}
	st := v.hami
	if !a.switching() {
		pollRead(a, st.due, "hami", &st.l, hamiEvery, a.client.readClusterHAMi, func() {
			if st.l.err == nil {
				st.at = time.Now()
			}
		})
		c.After(15 * time.Second)
	}
	p := a.pal()
	l := loaded[hamiRead]{ok: st.l.ok, err: st.l.err, data: st.l.data.read}
	if !l.ok && hamiQuiet(l.err) {
		return
	}
	ui.Column(c.Key("gpu-hami")).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
		r := &l.data
		ui.Column(c.Key("head")).Padding(10, 16).Gap(2).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Text(c, "vGPU sharing (HAMi)").FontSize(14).FontWeight(600).TextColor(p.Text)
			if l.ok && r.found() {
				ui.Text(c, plural(len(r.Devices), "GPU reported by HAMi", "GPUs reported by HAMi")+" · "+plural(len(r.Allocs), "vGPU allocation", "vGPU allocations")).FontSize(11).TextColor(p.Text3)
			}
		})
		ui.Column(c.Key("body")).Padding(12, 16).Gap(8).MinWidth(0).Children(func() {
			if !hamiState(c, p, &l, st.at) {
				return
			}
			if !r.found() {
				ui.Text(c.Key("none"), "No HAMi metrics found in Prometheus.").FontSize(12).TextColor(p.Text3)
				return
			}
			if n := len(r.Failed); n > 0 {
				hamiIncomplete(c, p, fmt.Sprintf("HAMi's monitor reported a failed collection on %s (%s), so its readings may be incomplete.", plural(n, "node", "nodes"), strings.Join(r.Failed, ", ")))
			}
			if e := st.l.data.dcgmErr; e != "" {
				ui.Text(c.Key("dcgm-err"), "DCGM readings could not be read ("+e+"), so HAMi's readings are shown for every GPU.").FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
			}
			if len(r.Devices) > 0 {
				a.gpuHAMiTable(c.Key("devices"), p, r, st.l.data.dcgm)
			} else {
				ui.Text(c.Key("no-devices"), "HAMi reports vGPU allocations but no physical GPU readings.").FontSize(12).TextColor(p.Text3)
			}
			ui.Text(c.Key("source"), hamiSourceNote).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
		})
	})
}

func (a *App) gpuHAMiTable(c *ui.Context, p *palette, r *hamiRead, dcgm []prometheus.GPUDeviceTelemetry) {
	rows := r.Devices
	if len(rows) > hamiClusterRows {
		rows = rows[:hamiClusterRows]
	}
	cols := []capCol{{title: "Node", share: 2}, {title: "GPU", share: 2}, {title: "Compute", share: 1}, {title: "VRAM used", share: 1}, {title: "Allocations", tip: "vGPU allocations HAMi reports on this GPU", width: 110}}
	ui.Column(c).Radius(8).Border(1, p.Border).ClipX().MinWidth(0).Children(func() {
		capTable(c, p, 640, cols, len(rows), true, func(row, col int) {
			h := &rows[row]
			g := mergeGPUReading(dcgmFor(dcgm, h), h)
			source := func(from string) {
				capBadge(c, from, cond(from == "HAMi", "note", "structural")).Tooltip(cond(from == "HAMi", "DCGM Exporter has no reading for this GPU; this is HAMi's.", "Measured by DCGM Exporter."))
			}
			switch col {
			case 0:
				l := ui.Text(c, orDefault(h.Node, "—")).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Open Node " + h.Node).Wrap().MinWidth(0)
				if l.Hovered() {
					l.Underline()
				}
				if l.Clicked() && h.Node != "" {
					a.openRef("Node", "", "", h.Node)
				}
			case 1:
				ui.Text(c, strings.TrimSpace("GPU "+orDefault(h.Index, "?")+" "+h.Type)).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Tooltip(h.UUID)
			case 2:
				ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
					if g.Compute == nil {
						ui.Text(c, "not reported").FontSize(12).TextColor(p.Text3)
						return
					}
					ui.Text(c, fmt.Sprintf("%.0f%%", math.Round(*g.Compute))).FontSize(12).TextColor(p.Text)
					source(g.ComputeFrom)
				})
			case 3:
				ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
					if g.Mem == nil {
						ui.Text(c, "not reported").FontSize(12).TextColor(p.Text3)
						return
					}
					ui.Text(c, bytesOf(*g.Mem)).FontSize(12).TextColor(p.Text)
					source(g.MemFrom)
				})
			case 4:
				ui.Text(c, fmt.Sprint(len(r.allocsOn(h)))).FontSize(12).TextColor(p.Text)
			}
		})
	})
	if len(r.Devices) > len(rows) {
		ui.Text(c.Key("more"), fmt.Sprintf("Showing %d of %d GPUs.", len(rows), len(r.Devices))).FontSize(12).TextColor(p.Text3)
	}
}
