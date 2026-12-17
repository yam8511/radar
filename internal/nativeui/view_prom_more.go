package nativeui

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"github.com/skyhook-io/radar/internal/prometheus"
)

const rightsizingMethod = "Uses seven days of 5-minute samples: CPU P95 and memory maximum, plus 15% headroom. Reductions are staged and rounded to practical values; memory reductions also require verifiable restart history. Radar does not change requests."

// rightsizingFailed is whether what keeps guidance back is worth telling.
func rightsizingFailed(r *prometheus.RightsizingResponse) bool {
	if r.ClusterScope != nil && clusterScopeWithheld(r.ClusterScope.State) {
		return true
	}
	for _, x := range r.Rows {
		if x.QueryError != "" || x.LiveInventoryUnavailable {
			return true
		}
	}
	return slices.ContainsFunc(r.Warnings, func(w prometheus.RightsizingScanWarning) bool {
		return w.Code == "owner_metrics_query_failed" || strings.HasPrefix(w.Code, "cpu_") || strings.HasPrefix(w.Code, "memory_")
	})
}

func rightsizingRows(r *prometheus.RightsizingResponse) []rsRow {
	rows := flattenScan(&prometheus.RightsizingScanResponse{Workloads: []prometheus.RightsizingScanWorkload{{
		Kind: r.Kind, Namespace: r.Namespace, Name: r.Name, Replicas: r.Replicas, ScaledToZero: r.ScaledToZero, ManagedBy: r.ManagedBy, Rows: r.Rows,
	}}})
	slices.SortStableFunc(rows, func(a, b rsRow) int { return strings.Compare(a.container, b.container) })
	return rows
}

// rightsizingStrip is the workload's guidance in brief, under its metrics.
func (a *App) rightsizingStrip(c *ui.Context, p *palette, d *detailState, v *promView) {
	r := v.rightsizing.data
	if r == nil || v.rightsizing.err != nil || (!r.SampleAvailable || len(r.Rows) == 0) && !rightsizingFailed(r) {
		return
	}
	a.rightsizingDetail(c, p, d, v, r, false)
}

func (a *App) rightsizingDetail(c *ui.Context, p *palette, d *detailState, v *promView, r *prometheus.RightsizingResponse, full bool) {
	source := "Prometheus"
	if v.status != nil && v.status.Source != nil && v.status.Source.Kind == "openobserve" {
		source = "OpenObserve"
	}
	ui.Column(c).Padding(14, 16).Gap(12).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Row(c.Key("head")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Gauge()).FontSize(15).TextColor(p.Text2)
			ui.Text(c, "Rightsizing · "+source).FontSize(14).FontWeight(600).TextColor(p.Text)
			ui.Icon(c, lucide.Info()).FontSize(14).TextColor(p.Text3).Tooltip(rightsizingMethod)
			ui.Box(c).Grow(1)
			small(c, "Last "+firstNonEmpty(r.Window, "7d"), p.Text3)
			if !full && inlineLink(c.Key("details"), p, "Details") {
				a.setTab(tabCost)
			}
		})
		if full {
			ui.Text(c, "Evidence-based guidance for this workload, not a savings estimate or automatic change.").FontSize(13).TextColor(p.Text2).Wrap()
			ui.Row(c.Key("context")).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
				whole := r.OwnerCoverage == "ksm_history"
				small(c, "Last "+firstNonEmpty(r.Window, "7d")+" · "+cond(whole, "retained ownership", "current pods only"), p.Text3)
				if m := r.ManagedBy; m != nil {
					small(c, "Detected manager · "+managerText(m), p.Text3)
				}
				if r.ScaledToZero {
					appChip(c, p, "No current replicas · showing retained evidence", p.Text2)
				}
				if !whole {
					appChip(c, p, "Current pods only · confidence capped", p.Warning)
				}
			})
		}
		if r.ClusterScope != nil && clusterScopeWithheld(r.ClusterScope.State) {
			ui.Text(c, "Recommendations withheld").FontSize(13).FontWeight(500).TextColor(p.Warning)
			ui.Text(c, r.ClusterScope.Note).FontSize(12).TextColor(p.Text3).Wrap()
			return
		}
		rows := rightsizingRows(r)
		if len(rows) == 0 {
			ui.Text(c, firstNonEmpty(r.Reason, "No rightsizing evidence is available.")).FontSize(13).TextColor(p.Text3).Wrap()
		}
		for _, row := range rows {
			ui.Column(c.Key(row.container)).Gap(10).Padding(10, 12).Radius(6).Border(1, p.Border).Background(p.Well).Children(func() {
				mono(c, row.container, p.Text)
				ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("cpu")).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
						factLabel(c, p, "CPU request")
						rsRequestCell(c, p, row.cpu, row.scaledToZero, row.review["cpu"])
					})
					ui.Column(c.Key("memory")).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
						factLabel(c, p, "Memory request")
						rsRequestCell(c, p, row.memory, row.scaledToZero, row.review["memory"])
					})
				})
				if full {
					ui.Row(c.Key("why")).Gap(16).AlignItems(ui.Start).Children(func() {
						rsWhy(c.Key("cpu"), p, "CPU", row.cpu, row.review["cpu"])
						rsWhy(c.Key("memory"), p, "Memory", row.memory, row.review["memory"])
					})
				}
			})
		}
		for i, w := range r.Warnings {
			ui.Text(c.Key(fmt.Sprint("w", i)), w.Message).FontSize(12).TextColor(p.Warning).Wrap()
		}
	})
}

func managerText(m *prometheus.WorkloadManager) string {
	out := []string{}
	for _, s := range []string{string(m.Kind), m.Name} {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " · ")
}

// rightsizingPanel is the guidance in full, on the Cost tab.
func (a *App) rightsizingPanel(c *ui.Context, p *palette, d *detailState) {
	v := a.ensureProm(c, d)
	note := func(text string, configure bool) {
		ui.Row(c).Padding(14, 16).Gap(10).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Center).Children(func() {
			ui.Text(c, text).FontSize(13).TextColor(p.Text3).Wrap().Grow(1)
			if configure && a.settingsButton(c.Key("configure"), "Configure metrics", setSecondary, false) {
				a.openSettings(settingsMetrics)
			}
		})
	}
	ans := v.rightsizing
	switch {
	case v.status == nil && v.statusErr == nil || v.connecting:
		note("Checking Prometheus connection…", false)
	case v.status == nil || !v.status.Connected:
		note("Connect Prometheus to compare requests with observed demand.", true)
	case ans.err != nil:
		note("Rightsizing unavailable — "+ans.err.Error(), false)
	case ans.data == nil:
		note("Analyzing seven days of workload demand…", false)
	default:
		a.rightsizingDetail(c, p, d, v, ans.data, true)
	}
}

var gpuStateTitles = map[prometheus.GPUTelemetryState]string{
	prometheus.GPUTelemetryPrometheusUnavailable: "GPU activity not connected",
	prometheus.GPUTelemetryQueryFailed:           "GPU activity unavailable",
	prometheus.GPUTelemetryAccessDenied:          "GPU activity not permitted",
	prometheus.GPUTelemetryScopeUnprovable:       "GPU activity withheld for this cluster",
	prometheus.GPUTelemetryNoDCGMSeries:          "GPU activity not found: no DCGM Exporter metrics",
}

func (a *App) gpuStrip(c *ui.Context, p *palette, d *detailState, v *promView) {
	r := v.gpu.data
	if r == nil || v.gpu.err == nil && r.Status == prometheus.GPUTelemetryNoGPURequested {
		return
	}
	appPanel(c, p, "GPU activity", func() {
		if v.gpu.err != nil && r.Status == "" {
			ui.Text(c, cond(statusCode(v.gpu.err) == http.StatusForbidden, "GPU activity not permitted", "GPU activity unavailable")).FontSize(13).TextColor(p.Text2)
			ui.Text(c, v.gpu.err.Error()).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
			return
		}
		if r.Status != prometheus.GPUTelemetryAvailable {
			title := gpuStateTitles[r.Status]
			if r.Status == prometheus.GPUTelemetryNoSeriesForTarget {
				title = "No GPU activity readings for this " + cond(d.item.Kind == "Node", "node", "workload")
			}
			ui.Text(c, firstNonEmpty(title, "GPU activity state unknown")).FontSize(13).TextColor(p.Text2)
			if r.Reason != "" {
				ui.Text(c, r.Reason).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
			}
			return
		}
		if r.Reason != "" {
			ui.Text(c, r.Reason).FontSize(12).TextColor(p.Warning).Wrap()
		}
		for i := range r.Devices {
			a.gpuDevice(c.Key(i), p, d, &r.Devices[i])
		}
		ui.Text(c, "Measured by DCGM Exporter through Prometheus. Separate from the GPUs Kubernetes has allocated.").FontSize(12).TextColor(p.Text3).Wrap()
	})
}

func sharingLabel(g *prometheus.GPUDeviceTelemetry) string {
	switch string(g.Sharing) {
	case "exclusive":
		return "Exclusive"
	case "mig":
		return strings.TrimSpace("MIG " + g.MIGProfile)
	case "time_sliced":
		return "Time-sliced"
	case "mps":
		return "MPS shared"
	case "hami":
		return "Shared vGPU (HAMi)"
	case "dra":
		return "DRA"
	}
	return "Sharing unknown"
}

// gpuAttribution says whose work a reading is, as far as that is known.
func gpuAttribution(g *prometheus.GPUDeviceTelemetry) string {
	names := func() string {
		var out []string
		for _, r := range g.CoResidentPods {
			out = append(out, r.Namespace+"/"+r.Name)
		}
		s := strings.Join(out, ", ")
		if g.CoResidentWithheld > 0 {
			s += fmt.Sprintf(" +%d hidden", g.CoResidentWithheld)
		}
		return strings.TrimSpace(s)
	}
	switch {
	case g.Pod != nil:
		return "Pod " + g.Pod.Namespace + "/" + g.Pod.Name
	case len(g.CoResidentPods)+g.CoResidentWithheld > 0:
		return cond(g.Sharing == "unknown", "Pods on this GPU: ", "Shared by ") + names()
	case g.PodAccessWithheld:
		return "Pod hidden: its namespace is outside your access or Radar's view"
	case g.AttributionMismatch:
		return "Not attributed: the series' Pod UID does not match the live Pod"
	}
	return "No Pod attributed"
}

func (a *App) gpuDevice(c *ui.Context, p *palette, d *detailState, g *prometheus.GPUDeviceTelemetry) {
	ui.Column(c).Gap(6).Padding(10, 12).Radius(6).Border(1, p.Border).Background(p.Well).Children(func() {
		ui.Row(c.Key("head")).Gap(8).AlignItems(ui.Center).Children(func() {
			name := "GPU " + firstNonEmpty(g.GPU, g.Device, g.UUID)
			if g.MIGInstanceID != "" {
				name += " · slice " + g.MIGInstanceID
				if g.MIGComputeInstanceID != "" {
					name += "/" + g.MIGComputeInstanceID
				}
			}
			ui.Text(c, name).FontSize(13).FontWeight(500).TextColor(p.Text)
			small(c, g.ModelName, p.Text3)
			if d.item.Kind != "Node" && g.Node != "" {
				small(c, g.Node, p.Text3)
			}
			ui.Box(c).Grow(1)
			appChip(c, p, sharingLabel(g), p.Text2)
			if !g.Fresh {
				appChip(c, p, fmt.Sprintf("stale · %dm ago", int(g.SampleAgeSeconds/60)), p.Warning)
			}
		})
		ui.Row(c.Key("who")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, gpuAttribution(g)).FontSize(12).TextColor(p.Text2).Wrap().Shrink(1)
			if g.Pod != nil {
				small(c, cond(g.Provenance == "uid_verified", "UID verified", "Name matched"), p.Text3)
			} else {
				small(c, "Device only", p.Text3)
			}
		})
		if g.Sharing == "unknown" {
			small(c.Key("unknown"), "Radar could not confirm this GPU is unshared, so the reading may include other Pods' work.", p.Text3)
		}
		what := "compute"
		if m := string(g.ComputeMetricFamily); strings.Contains(m, "gr_engine") {
			what = "graphics engine active"
		} else if m != "" {
			what = "GPU utilization"
		}
		bar := func(key, label, text string, share float64, known bool) {
			ui.Row(c.Key(key)).Gap(10).AlignItems(ui.Center).Children(func() {
				small(c, label, p.Text3).Width(64).Shrink(0)
				ui.Box(c).Height(6).Grow(1).Draw(func(pt *ui.Painter, r ui.Rect) {
					pt.Fill(r, p.Elevated, 3)
					if known {
						r.W *= float32(max(0, min(1, share)))
						pt.Fill(r, p.Accent, 3)
					}
				})
				small(c, text, p.Text).Width(220).Shrink(0)
			})
		}
		if x := g.ComputePercent; x != nil {
			bar("compute", "Compute", fmt.Sprintf("%.0f%% %s", *x, what), *x/100, true)
		} else {
			bar("compute", "Compute", "not reported", 0, false)
		}
		switch {
		case g.FBUsedBytes != nil && g.FBTotalBytes != nil && *g.FBTotalBytes > 0:
			bar("vram", "VRAM", formatBytes(float64(*g.FBUsedBytes))+" / "+formatBytes(float64(*g.FBTotalBytes)), float64(*g.FBUsedBytes)/float64(*g.FBTotalBytes), true)
		case g.FBUsedBytes != nil:
			bar("vram", "VRAM", formatBytes(float64(*g.FBUsedBytes))+" used", 0, false)
		default:
			bar("vram", "VRAM", "not reported", 0, false)
		}
	})
}
