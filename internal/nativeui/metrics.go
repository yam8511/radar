package nativeui

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
)

// metricsView is the CPU and memory of the open Pod or Node, from the
// samples Radar keeps of metrics-server. It refreshes while the object stays
// open.
type metricsView struct {
	points    []MetricPoint
	err       error
	loaded    bool
	reachable *bool
	stopped   bool

	cpuSel, memSel int
}

var metricsRefresh = 30 * time.Second

func hasMetrics(kind string) bool { return kind == "Pod" || kind == "Node" }

func (a *App) ensureMetrics(d *detailState) {
	if d.metrics != nil || !hasMetrics(d.item.Kind) {
		return
	}
	d.metrics = &metricsView{cpuSel: -1, memSel: -1}
	a.loadMetrics(d)
}

func (a *App) loadMetrics(d *detailState) {
	mv := d.metrics
	go func() {
		var h MetricsHistory
		var err error
		if d.item.Kind == "Node" {
			h, err = a.client.NodeMetricsHistory(context.Background(), d.name)
		} else {
			h, err = a.client.PodMetricsHistory(context.Background(), d.namespace, d.name)
		}
		a.post(func() {
			if mv.stopped || a.detail != d {
				return
			}
			mv.loaded = true
			mv.err = err
			if err == nil {
				mv.points, mv.reachable = h.Series(), h.APIReachable
			}
			time.AfterFunc(metricsRefresh, func() {
				a.post(func() {
					if !mv.stopped && a.detail == d {
						a.loadMetrics(d)
					}
				})
			})
		})
	}()
}

// metricLimits are the lines a chart draws for comparison: a Node's
// allocatable, or the sum of a Pod's container limits and requests. Zero
// means none is set.
type metricLimits struct {
	CPULimit, CPURequest float64 // millicores
	MemLimit, MemRequest float64 // bytes
}

func limitsOf(obj map[string]any, kind string) metricLimits {
	var l metricLimits
	if kind == "Node" {
		l.CPULimit = quantity(dig(obj, "status", "allocatable", "cpu"), true)
		l.MemLimit = quantity(dig(obj, "status", "allocatable", "memory"), false)
		return l
	}
	for _, ct := range list(obj, "spec", "containers") {
		l.CPULimit += quantity(dig(ct, "resources", "limits", "cpu"), true)
		l.CPURequest += quantity(dig(ct, "resources", "requests", "cpu"), true)
		l.MemLimit += quantity(dig(ct, "resources", "limits", "memory"), false)
		l.MemRequest += quantity(dig(ct, "resources", "requests", "memory"), false)
	}
	return l
}

func quantity(v any, milli bool) float64 {
	s, ok := v.(string)
	if !ok || s == "" {
		return 0
	}
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return 0
	}
	if milli {
		return float64(q.MilliValue())
	}
	return float64(q.Value())
}

var chartKinds = map[string]bool{"Pod": true, "Deployment": true, "StatefulSet": true, "DaemonSet": true, "ReplicaSet": true, "Job": true, "CronJob": true, "Node": true}

// hasCharts reports whether Radar charts the kind's metrics from Prometheus.
func hasCharts(item KindItem) bool { return !item.CRD && chartKinds[item.Kind] }
