package nativeui

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/skyhook-io/radar/pkg/opencost"
)

// objectCost is what one workload costs, on its Cost tab.
type objectCost struct {
	current   *opencost.WorkloadCostDetailResponse
	curErr    error
	curBusy   bool
	trend     *opencost.WorkloadCostTrendResponse
	trendErr  error
	trendBusy bool
	rangeIdx  int
	trendGen  int
	hover     int
	since     time.Time // when cost discovery was first pending
}

func (a *App) loadObjectCost(d *detailState) {
	v := d.cost
	if v == nil {
		v = &objectCost{rangeIdx: slices.Index(costRanges, "24h"), hover: -1}
		d.cost = v
	}
	v.curBusy = true
	go func() {
		var out opencost.WorkloadCostDetailResponse
		err := a.client.do(context.Background(), http.MethodGet, objectPath("/opencost/workload", d.item.Kind, d.namespace, d.name), nil, &out)
		a.post(func() {
			v.curBusy, v.curErr = false, err
			if err != nil {
				log.Printf("[nativeui] Failed to read the cost of %s %s/%s: %v", d.item.Kind, d.namespace, d.name, err)
			} else {
				v.current = &out
			}
			a.noteObjectCostDiscovery(d)
		})
	}()
	a.loadObjectCostTrend(d)
}

func (a *App) loadObjectCostTrend(d *detailState) {
	v := d.cost
	v.trendBusy = true
	v.trendGen++
	gen := v.trendGen
	q := url.Values{"range": {costRanges[v.rangeIdx]}}
	go func() {
		var out opencost.WorkloadCostTrendResponse
		err := a.client.do(context.Background(), http.MethodGet, objectPath("/opencost/workload", d.item.Kind, d.namespace, d.name)+"/trend", q, &out)
		a.post(func() {
			if v.trendGen != gen {
				return
			}
			v.trendBusy, v.trendErr = false, err
			if err != nil {
				log.Printf("[nativeui] Failed to read the cost history of %s %s/%s: %v", d.item.Kind, d.namespace, d.name, err)
				return
			}
			v.trend = &out
		})
	}()
}

func (a *App) noteObjectCostDiscovery(d *detailState) {
	v := d.cost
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
			if a.detail == d && d.cost == v && d.tab == tabCost {
				a.loadObjectCost(d)
			}
		})
	})
}

func (v *objectCost) hasTrend() bool {
	return v.trend != nil && v.trend.Available && slices.ContainsFunc(v.trend.DataPoints, func(p opencost.CostDataPoint) bool { return p.Value > 0 })
}

func (v *objectCost) state() string {
	cur, tr := v.current, v.trend
	if cur != nil && cur.Available && cur.Current != nil {
		switch {
		case v.trendBusy && tr == nil:
			return "data"
		case v.trendErr != nil || tr != nil && !tr.Available && tr.Reason != opencost.ReasonNoMetrics:
			return "partial_missing_history"
		case cur.Current.HourlyCost == 0 && !v.hasTrend():
			return "zero"
		case tr == nil || !tr.Available:
			return "partial_missing_history"
		}
		return "data"
	}
	if v.hasTrend() {
		return "partial_missing_current"
	}
	reason := ""
	switch {
	case cur != nil && cur.Reason != "":
		reason = cur.Reason
	case tr != nil:
		reason = tr.Reason
	}
	if reason != "" && reason != opencost.ReasonNoMetrics && reason != "history_unsupported" {
		return reason
	}
	for _, err := range []error{v.curErr, v.trendErr} {
		switch statusCode(err) {
		case http.StatusForbidden:
			return "access_denied"
		case http.StatusNotFound:
			return "not_found"
		}
		if err != nil {
			return "load_error"
		}
	}
	if v.curBusy || v.trendBusy || cur == nil {
		return "loading"
	}
	return opencost.ReasonNoMetrics
}

func objectCostMessage(state string) string {
	switch state {
	case "access_denied":
		return "You do not have access to view cost for this workload."
	case "not_found":
		return "This workload no longer exists."
	case "load_error":
		return "Could not load workload cost data. Check access to this workload and try again."
	case opencost.ReasonNoMetrics, "history_unsupported":
		return "No workload cost data was returned for this workload by the active cost source."
	case opencost.ReasonNoPrometheus:
		return "No compatible metrics backend was found. OpenCost workload cost requires OpenCost metrics in a PromQL-compatible backend."
	}
	return costUnavailableMessage(state, false)
}

func (a *App) objectCostTab(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	a.objectScroll(c, func() {
		if isOpenCostWorkloadKind(d.item.Kind) {
			if d.cost == nil {
				a.loadObjectCost(d)
			}
			a.objectCostBody(c.Key("cost"), p, d, d.cost)
		}
		a.rightsizingPanel(c.Key("rightsizing"), p, d)
	})
}

func (a *App) objectCostBody(c *ui.Context, p *palette, d *detailState, v *objectCost) {
	state := v.state()
	ui.Column(c).Gap(16).Children(func() {
		switch {
		case state == "loading", isCostDiscoveryPending(state) && !v.since.IsZero() && time.Since(v.since) < costDiscoveryGrace:
			ui.Row(c).MinHeight(200).Center().Gap(8).Children(func() {
				spinner(c, lucide.LoaderCircle(), 16, p.Text3, false)
				ui.Text(c, cond(state == "loading", "Loading workload cost…", "Looking for cost data…")).FontSize(14).TextColor(p.Text3)
			})
			return
		case state != "data" && state != "zero" && state != "partial_missing_history" && state != "partial_missing_current":
			appCostCentered(c, p, objectCostMessage(state))
			return
		}
		a.objectCostCards(c, p, d, v, state)
	})
}

func (a *App) objectCostCards(c *ui.Context, p *palette, d *detailState, v *objectCost, state string) {
	cur, tr := v.current, v.trend
	var now *opencost.WorkloadCost
	currency, source, window, through := opencost.DefaultCurrency, "", "", ""
	if cur != nil {
		currency, source, window, through = orDefault(cur.Currency, currency), cur.Source, cur.Window, cur.DataThrough
		if cur.Available {
			now = cur.Current
		}
	}
	trendCurrency := currency
	if tr != nil {
		trendCurrency, source = orDefault(tr.Currency, currency), orDefault(source, tr.Source)
	}
	hourly := 0.0
	if now != nil {
		hourly = now.HourlyCost
	}
	noHistory := tr != nil && tr.Reason == "history_unsupported"
	hourlyLabel, rate, allocTitle, allocPeriod := costRateLabels(window)
	rng := costRanges[v.rangeIdx]
	loading := v.trendBusy && (tr == nil || tr.Range != rng)

	note := ""
	switch {
	case state == "partial_missing_history" && !noHistory:
		note = "Current cost is available, but historical workload owner metrics are not available for this range."
		if tr != nil && (tr.Reason == opencost.ReasonClusterScope || tr.Reason == opencost.ReasonPartialData) {
			note = costUnavailableMessage(tr.Reason, false)
		}
	case state == "partial_missing_current":
		note = "Historical cost is available, but current workload allocation metrics are not available."
	}
	if note != "" {
		ui.Row(c.Key("note")).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Well).AlignItems(ui.Start).Children(func() {
			ui.Icon(c, lucide.CircleAlert()).FontSize(16).TextColor(p.Text3)
			ui.Text(c, note).FontSize(14).TextColor(p.Text2).Wrap().Grow(1)
		})
	}

	costCard(c.Key("history"), p, func() {
		ui.Row(c).Padding(12, 16).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Icon(c, lucide.TrendingUp()).FontSize(16).TextColor(p.Text3)
			ui.Column(c).Grow(1).Children(func() {
				ui.Text(c, cond(noHistory, "Compute allocation cost", "Historical compute cost")).FontSize(14).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "CPU and memory allocation rate ("+trendCurrency+"/hr) attributed by workload ownership").FontSize(12).TextColor(p.Text3)
			})
			if !noHistory {
				a.costRangeSelector(c, &v.rangeIdx, func() { a.loadObjectCostTrend(d) })
			}
		})
		monthly := func() {
			appCostMetric(c, p, "Projected monthly", cond(now != nil, costMonthly(hourly, currency), "—"),
				cond(now != nil, costPerHour(hourly, currency)+" · "+rate, "Current allocation unavailable"), 24)
		}
		if noHistory {
			ui.Row(c).Padding(16).Gap(32).Children(func() {
				appCostMetric(c, p, hourlyLabel, cond(now != nil, costPerHour(hourly, currency), "—"), "", 24)
				monthly()
			})
			return
		}
		ui.Row(c).Padding(16).Gap(16).AlignItems(ui.Start).Children(func() {
			enough := tr != nil && tr.Available && len(tr.DataPoints) >= 2
			ui.Column(c).Width(240).Shrink(0).Gap(16).Children(func() {
				spend := "—"
				if enough && !loading {
					spend = cond(tr.WindowTotalCost > 0, "~"+formatCost(tr.WindowTotalCost, trendCurrency), formatCost(0, trendCurrency))
				}
				appCostMetric(c, p, "Spend over "+rng, spend, "", 24)
				monthly()
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				if !loading && enough && v.hasTrend() {
					a.stackedCostChart(c, &v.hover, []opencost.CostTrendSeries{{Namespace: "Allocation rate", DataPoints: tr.DataPoints}}, trendCurrency, 0, 0)
					return
				}
				ui.Row(c).Height(240).Center().Gap(8).Padding(0, 16).Radius(6).Border(1, p.Border).Background(p.Well.Alpha(0.6)).Children(func() {
					if loading {
						spinner(c, lucide.LoaderCircle(), 16, p.Text3, false)
					}
					ui.Text(c, cond(loading, "Loading historical cost…", "No historical workload owner cost points for this range.")).FontSize(14).TextColor(p.Text3).Wrap()
				})
			})
		})
	})

	ui.Row(c.Key("tiles")).Gap(16).AlignItems(ui.Stretch).Children(func() {
		tile := func(label, value, sub string) {
			ui.Column(c.Key(label)).Grow(1).Basis(0).Padding(16).Radius(8).Border(1, p.Border).Background(p.Surface.Alpha(0.5)).Children(func() {
				appCostMetric(c, p, label, value, sub, 18)
			})
		}
		replicas := "—"
		if now != nil {
			replicas = fmt.Sprint(now.Replicas)
		}
		tile("Live replicas", replicas, "")
		tile("Projected daily", cond(now != nil, costDaily(hourly, currency), "—"), cond(now != nil, costPerHour(hourly, currency)+" · "+rate, "Current allocation unavailable"))
	})

	var totals *opencost.ApplicationCostTotals
	if now != nil {
		totals = &opencost.ApplicationCostTotals{
			HourlyCost: now.HourlyCost, CPUCost: now.CPUCost, MemoryCost: now.MemoryCost, Replicas: now.Replicas,
			CPUUsageCost: now.CPUUsageCost, MemoryUsageCost: now.MemoryUsageCost,
			CPUUsageAvailable: now.CPUUsageAvailable, MemoryUsageAvailable: now.MemoryUsageAvailable,
			CPUAllocationUse: now.CPUAllocationUse, MemoryAllocationUse: now.MemoryAllocationUse,
		}
	}
	a.allocationUse(c.Key("use"), currency, totals, allocTitle, allocPeriod, rate)
	ui.Text(c.Key("source"), costSourceLabel(source)+" · "+costFreshness(source, cond(source == "kubecost", window, "1h"), through)+".").FontSize(12).TextColor(p.Text3).Wrap()
}
