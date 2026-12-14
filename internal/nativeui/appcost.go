package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/skyhook-io/radar/pkg/opencost"
)

func (c *Client) ApplicationCost(ctx context.Context, refs []opencost.ApplicationWorkloadRef) (opencost.ApplicationCostResponse, error) {
	var out opencost.ApplicationCostResponse
	err := c.send(ctx, http.MethodPost, "/opencost/application", nil, map[string]any{"workloads": refs}, &out)
	return out, err
}

func (c *Client) ApplicationCostTrend(ctx context.Context, refs []opencost.ApplicationWorkloadRef, rng string) (opencost.ApplicationCostTrendResponse, error) {
	var out opencost.ApplicationCostTrendResponse
	err := c.send(ctx, http.MethodPost, "/opencost/application/trend", nil, map[string]any{"workloads": refs, "range": rng}, &out)
	return out, err
}

// appCostView is the Applications detail Cost tab
// (web/src/components/cost/ApplicationCostTab.tsx) for one application.
type appCostView struct {
	key                string
	current            *opencost.ApplicationCostResponse
	trend              *opencost.ApplicationCostTrendResponse
	curErr, trendErr   error
	curBusy, trendBusy bool
	rangeIdx           int
	hover              int
	since              time.Time // when discovery was first seen pending
	curGen, trendGen   int
}

func newAppCostView(key string) *appCostView { return &appCostView{key: key, rangeIdx: 1, hover: -1} }

func isOpenCostWorkloadKind(kind string) bool {
	return kind == "Deployment" || kind == "StatefulSet" || kind == "DaemonSet"
}

// appCostRefs are the app's cost-attributed workloads, deduplicated and
// sorted so every request for the same app is the same request.
func appCostRefs(r *appRow) []opencost.ApplicationWorkloadRef {
	var refs []opencost.ApplicationWorkloadRef
	for _, w := range r.Workloads {
		if !isOpenCostWorkloadKind(w.Kind) || w.Namespace == "" || w.Name == "" {
			continue
		}
		ref := opencost.ApplicationWorkloadRef{Kind: w.Kind, Namespace: w.Namespace, Name: w.Name}
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, func(a, b opencost.ApplicationWorkloadRef) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	return refs
}

func (a *App) loadAppCost(r *appRow) {
	v := a.apps.cost
	if v == nil || v.key != r.Key {
		v = newAppCostView(r.Key)
		a.apps.cost = v
	}
	refs := appCostRefs(r)
	if len(refs) == 0 {
		return
	}
	v.curGen++
	gen := v.curGen
	v.curBusy = true
	go func() {
		out, err := a.client.ApplicationCost(context.Background(), refs)
		a.post(func() {
			if gen != v.curGen {
				return
			}
			v.curBusy = false
			if err != nil {
				log.Printf("[nativeui] Failed to read the cost of application %s: %v", r.Key, err)
				v.curErr = err
				return
			}
			v.current, v.curErr = &out, nil
			a.noteAppCostDiscovery(v)
		})
	}()
	a.loadAppCostTrend(r)
}

func (a *App) loadAppCostTrend(r *appRow) {
	v := a.apps.cost
	refs := appCostRefs(r)
	v.trendGen++
	gen := v.trendGen
	rng := costRanges[v.rangeIdx]
	v.trendBusy = true
	go func() {
		out, err := a.client.ApplicationCostTrend(context.Background(), refs, rng)
		a.post(func() {
			if gen != v.trendGen {
				return
			}
			v.trendBusy = false
			if err != nil {
				log.Printf("[nativeui] Failed to read the cost trend of application %s: %v", r.Key, err)
				v.trendErr = err
				return
			}
			v.trend, v.trendErr = &out, nil
			a.noteAppCostDiscovery(v)
		})
	}()
}

// noteAppCostDiscovery retries while the cost source is still being
// discovered, for as long as the Cost page itself would wait.
func (a *App) noteAppCostDiscovery(v *appCostView) {
	if !isCostDiscoveryPending(v.state()) {
		v.since = time.Time{}
		return
	}
	if v.since.IsZero() {
		v.since = time.Now()
	}
	if time.Since(v.since) >= costDiscoveryGrace {
		return
	}
	time.AfterFunc(costDiscoveryRetry, func() {
		a.post(func() {
			if a.apps.cost == v && a.apps.tab == "cost" {
				if r := a.apps.openRow(); r != nil && r.Key == v.key {
					a.loadAppCost(r)
				}
			}
		})
	})
}

// state is the web UI's getApplicationCostState.
func (v *appCostView) state() string {
	cur, tr := v.current, v.trend
	currentHasData := cur != nil && cur.Available && cur.Coverage.Included > 0
	trendHasData := tr != nil && tr.Available && slices.ContainsFunc(tr.DataPoints, func(p opencost.CostDataPoint) bool { return p.Value > 0 })
	if currentHasData {
		switch {
		case v.trendBusy && tr == nil:
			return "data"
		case v.trendErr != nil || tr != nil && !tr.Available && tr.Reason != opencost.ReasonNoMetrics:
			return "partial_missing_history"
		case cur.Totals.HourlyCost == 0 && !trendHasData:
			return "zero"
		case tr == nil || !tr.Available:
			return "partial_missing_history"
		}
		return "data"
	}
	if trendHasData {
		return "partial_missing_current"
	}
	reason := ""
	switch {
	case cur != nil && cur.Reason != "":
		reason = cur.Reason
	case tr != nil && tr.Reason != "":
		reason = tr.Reason
	}
	if reason != "" && reason != opencost.ReasonNoMetrics && reason != "history_unsupported" {
		return reason
	}
	switch {
	case v.curErr != nil || v.trendErr != nil:
		return "load_error"
	case v.curBusy || v.trendBusy || cur == nil:
		return "loading"
	}
	return opencost.ReasonNoMetrics
}

func appCostReasonLabel(reason string) string {
	switch reason {
	case opencost.ReasonNoPrometheus:
		return "Metrics backend not found"
	case opencost.ReasonNoCostSource:
		return "Cost source not found"
	case "query_error":
		return "Cost data unavailable"
	case "access_denied":
		return "No access to this workload"
	case "not_found":
		return "Workload not found"
	case "configuration_mismatch":
		return "Kubecost settings are not valid for this cluster"
	case "deployment_configuration_error":
		return "Radar configuration is invalid"
	case "metrics_settings_error":
		return "Saved metrics settings need review"
	case "cost_settings_error":
		return "Saved cost settings need review"
	case opencost.ReasonClusterScope:
		return "Withheld: shared metrics store"
	case opencost.ReasonPartialData:
		return "Partial answer from the metrics store"
	}
	return "No workload cost metrics"
}

func appCostUnavailableMessage(state string) string {
	switch state {
	case opencost.ReasonQueryError, opencost.ReasonNoCostSource, opencost.ReasonSourceUnavailable, opencost.ReasonMetricsPortForwardDisabled,
		opencost.ReasonKubecostPortForwardDisabled, opencost.ReasonMetricsSettings, opencost.ReasonCostSettings, opencost.ReasonClusterScope,
		opencost.ReasonPartialData, opencost.ReasonDeploymentConfig, opencost.ReasonAuthentication, opencost.ReasonConfigMismatch:
		return costUnavailableMessage(state, false)
	case opencost.ReasonNoPrometheus:
		return "No compatible metrics backend was found. OpenCost application cost requires OpenCost metrics in a PromQL-compatible backend."
	case "history_unsupported":
		return "Historical application cost is not available for Kubecost yet."
	case "access_denied":
		return "Cost data is unavailable because these workloads are not accessible with your current permissions."
	case "not_found":
		return "Cost data is unavailable because the referenced workloads no longer exist."
	case "load_error":
		return "Could not load application cost data. Check access to these workloads and try again."
	}
	return "No workload cost data was returned for this application by the active cost source."
}

// costRateLabels is the web UI's costRateLabels.
func costRateLabels(window string) (hourly, rate, allocationTitle, allocationPeriod string) {
	switch window {
	case "1d":
		return "Hourly (1-day average)", "1-day average hourly rate", "1-day average allocation and use", "Allocation and observed use: 1-day average"
	case "1h":
		return "Hourly (1-hour average)", "1-hour average hourly rate", "1-hour average allocation and use", "Allocation and observed use: 1-hour average"
	}
	return "Current hourly", "current hourly rate", "Current allocation and use", "Allocation and CPU use: 1h average · Memory use: current"
}

func formatAllocatedUse(cost, use float64, usageAvailable, dataAvailable bool) string {
	switch {
	case !dataAvailable:
		return "—"
	case cost <= 0:
		return "No allocation"
	case !usageAvailable:
		return "Usage unavailable"
	}
	return fmt.Sprintf("%d%% allocated use", int(min(100, max(0, math.Round(use)))))
}
