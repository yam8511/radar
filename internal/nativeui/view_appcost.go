package nativeui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/opencost"
)

// appCostTab is the Applications detail Cost tab
// (web/src/components/cost/ApplicationCostTab.tsx).
func (a *App) appCostTab(c *ui.Context, tk *theme.Tokens, r *appRow) {
	p := a.pal()
	refs := appCostRefs(r)
	unsupported := len(r.Workloads) - len(refs)
	if len(refs) == 0 {
		appCostCentered(c, p, "No steady-state workloads in this app are currently cost-attributed.")
		return
	}
	v := a.apps.cost
	if v == nil || v.key != r.Key {
		a.loadAppCost(r)
		v = a.apps.cost
	}
	state := v.state()
	switch {
	case state == "loading":
		ui.Row(c).MinHeight(320).Center().Gap(8).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			ui.Text(c, "Loading application cost…").FontSize(14).TextColor(p.Text3)
		})
		return
	case isCostDiscoveryPending(state) && !v.since.IsZero() && time.Since(v.since) < costDiscoveryGrace:
		ui.Column(c).MinHeight(320).Center().Gap(12).Children(func() {
			feedback.Spin(c, feedback.SpinProps{}, nil)
			ui.Text(c, "Looking for cost data…").FontSize(14).FontWeight(500).TextColor(p.Text)
			ui.Text(c, "Radar is checking OpenCost metrics in a PromQL-compatible backend and a local Kubecost 3 Aggregator. First discovery can take a few seconds.").
				FontSize(12).TextColor(p.Text3).MaxWidth(448).Wrap().TextAlign(ui.Center)
			again := ui.ButtonBase(c.Key("appcost-again")).Label("Check again").Cursor(ui.CursorPointer)
			busy := v.curBusy || v.trendBusy
			again.Children(func() {
				ui.Text(c, cond(busy, "Checking…", "Check again")).FontSize(12).TextColor(cond(busy, p.TextDisabled, cond(again.Hovered(), p.Text, p.AccentText)))
			})
			if again.Clicked() && !busy {
				v.since = time.Now()
				a.loadAppCost(r)
			}
		})
		return
	case state != "data" && state != "zero" && state != "partial_missing_history" && state != "partial_missing_current":
		appCostCentered(c, p, appCostUnavailableMessage(state))
		return
	}

	cur, tr := v.current, v.trend
	hasCurrent := cur != nil && cur.Available && cur.Coverage.Included > 0
	var totals *opencost.ApplicationCostTotals
	if hasCurrent {
		totals = &cur.Totals
	}
	coverage := opencost.ApplicationCostCoverage{Total: len(refs)}
	switch {
	case state == "partial_missing_current" && tr != nil:
		coverage = tr.Coverage
	case cur != nil:
		coverage = cur.Coverage
	case tr != nil:
		coverage = tr.Coverage
	}
	included := coverage.Included
	total := coverage.Total + unsupported
	hourly := 0.0
	if totals != nil {
		hourly = totals.HourlyCost
	}
	var points []opencost.CostDataPoint
	if tr != nil && tr.Available {
		points = tr.DataPoints
	}
	hasTrend := len(points) >= 2 && hasPositiveCost(points)
	var rows []opencost.ApplicationWorkloadCost
	curCurrency, trendCurrency, source, window := opencost.DefaultCurrency, opencost.DefaultCurrency, "", ""
	if cur != nil {
		rows = cur.Workloads
		curCurrency = orDefault(cur.Currency, curCurrency)
		trendCurrency = curCurrency
		source, window = cur.Source, cur.Window
	}
	if tr != nil {
		trendCurrency = orDefault(tr.Currency, trendCurrency)
		if cur == nil {
			curCurrency = trendCurrency
		}
		source = orDefault(source, tr.Source)
	}
	maxCost := 0.0
	for _, row := range rows {
		if row.Current != nil {
			maxCost = math.Max(maxCost, row.Current.HourlyCost)
		}
	}
	historyUnsupported := tr != nil && tr.Reason == "history_unsupported"
	withheld := state == "partial_missing_history" && tr != nil && (tr.Reason == opencost.ReasonClusterScope || tr.Reason == opencost.ReasonPartialData)
	hourlyLabel, rate, allocTitle, allocPeriod := costRateLabels(window)
	trendLoading := v.trendBusy && (tr == nil || tr.Range != costRanges[v.rangeIdx])

	ui.Column(c).Gap(16).Children(func() {
		if cur != nil && cur.Partial || tr != nil && tr.Partial || state == "partial_missing_history" && !historyUnsupported && !withheld ||
			state == "partial_missing_current" || unsupported > 0 {
			text := fmt.Sprintf("Showing tracked steady-state compute for %d of %d workloads.", included, total)
			if n := len(coverage.Unavailable); n > 0 {
				text += fmt.Sprintf(" %d workload%s could not be included for this window.", n, cond(n == 1, "", "s"))
			}
			if unsupported > 0 {
				text += fmt.Sprintf(" %d batch or unsupported workload%s excluded from this compute view.", unsupported, cond(unsupported == 1, " is", "s are"))
			}
			ui.Row(c).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Well).AlignItems(ui.Start).Children(func() {
				ui.Icon(c, lucide.CircleAlert()).FontSize(16).TextColor(p.Text3)
				ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().Grow(1)
			})
		}

		costCard(c, p, func() {
			ui.Row(c).Padding(12, 16).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Children(func() {
					ui.Icon(c, lucide.TrendingUp()).FontSize(16).TextColor(p.Text3)
					ui.Column(c).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "Application compute cost").FontSize(14).FontWeight(600).TextColor(p.Text)
							ui.Icon(c.Key("appcost-info"), lucide.CircleQuestionMark()).FontSize(14).TextColor(p.Text3).
								Tooltip("Values are based on CPU and memory allocation grouped by the workloads in this application. The cost provider attributes the greater of requested or observed resources.")
						})
						ui.Text(c, "CPU and memory allocation rate ("+trendCurrency+"/hr) for Deployment, StatefulSet, and DaemonSet workloads").FontSize(12).TextColor(p.Text3)
					})
				})
				if !historyUnsupported {
					a.costRangeSelector(c, &v.rangeIdx, func() { a.loadAppCostTrend(r) })
				}
			})
			if historyUnsupported {
				ui.Row(c).Padding(16).Gap(16).Children(func() {
					appCostMetric(c, p, hourlyLabel, cond(totals != nil, costPerHour(hourly, curCurrency), "—"), fmt.Sprintf("%d of %d workloads included", included, total), 24)
					appCostMetric(c, p, "Projected monthly", cond(totals != nil, costMonthly(hourly, curCurrency), "—"), rate+" × 730 hours", 24)
				})
				return
			}
			ui.Row(c).Padding(16).Gap(16).AlignItems(ui.Start).Children(func() {
				ui.Column(c).Width(240).Shrink(0).Gap(16).Children(func() {
					spend := "—"
					if !trendLoading && state != "partial_missing_history" && len(points) >= 2 && tr != nil {
						spend = cond(tr.WindowTotalCost > 0, "~"+formatCost(tr.WindowTotalCost, trendCurrency), formatCost(0, trendCurrency))
					}
					sub := fmt.Sprintf("%d of %d workloads included", included, total)
					switch {
					case withheld:
						sub = "Historical data withheld"
					case state == "partial_missing_history":
						sub = "Historical data incomplete"
					}
					appCostMetric(c, p, "Spend over "+costRanges[v.rangeIdx], spend, sub, 24)
					appCostMetric(c, p, "Projected monthly", cond(totals != nil, costMonthly(hourly, curCurrency), "—"),
						cond(totals != nil, costPerHour(hourly, curCurrency)+" · "+rate, "Current allocation unavailable"), 24)
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					placeholder := func(body func()) {
						ui.Row(c).Height(240).Center().Gap(8).Padding(0, 16).Radius(6).Border(1, p.Border).Background(p.Well.Alpha(0.6)).Children(body)
					}
					switch {
					case trendLoading:
						placeholder(func() {
							feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
							ui.Text(c, "Loading historical cost…").FontSize(14).TextColor(p.Text3)
						})
					case hasTrend && len(appChartSeries(tr)) > 0:
						series := appChartSeries(tr)
						a.stackedCostChart(c, &v.hover, series, trendCurrency, 0, 0)
						ui.Row(c).Gap(12).Wrap().PaddingTop(8).Children(func() {
							for i, s := range series {
								costLegend(c, p, costSeries[i%len(costSeries)], s.Namespace, "")
							}
						})
					default:
						placeholder(func() {
							msg := "No historical workload owner cost points for this range."
							if withheld {
								msg = cond(tr.Reason == opencost.ReasonPartialData,
									"The metrics store answered only in part for this range, so cost history is withheld rather than shown too low.",
									"Cost history withheld for this cluster")
							}
							ui.Text(c, msg).FontSize(14).TextColor(p.Text3).Wrap().TextAlign(ui.Center)
						})
					}
				})
			})
		})

		ui.Row(c).Gap(16).Children(func() {
			tile := func(label, value, sub string) {
				ui.Column(c).Grow(1).Basis(0).Padding(16).Radius(8).Border(1, p.Border).Background(p.Surface.Alpha(0.5)).Children(func() {
					appCostMetric(c, p, label, value, sub, 18)
				})
			}
			tile("Tracked workloads", fmt.Sprintf("%d/%d", included, total), cond(unsupported > 0, fmt.Sprintf("%d unsupported", unsupported), "All supported workloads included"))
			tile("Projected daily", cond(totals != nil, costDaily(hourly, curCurrency), "—"),
				cond(totals != nil, costPerHour(hourly, curCurrency)+" · "+rate, "Current allocation unavailable"))
		})

		a.allocationUse(c, curCurrency, totals, allocTitle, allocPeriod+" · Included workloads only", rate)

		costCard(c, p, func() {
			ui.Row(c).Padding(12, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Column(c).Grow(1).Children(func() {
					ui.Text(c, "Workload contributors").FontSize(14).FontWeight(600).TextColor(p.Text)
					ui.Text(c, "Projected monthly from the "+rate+", sorted by spend").FontSize(12).TextColor(p.Text3)
				})
				ui.Text(c, fmt.Sprintf("%d tracked", len(rows))).FontSize(12).TextColor(p.Text3)
			})
			if len(rows) == 0 {
				ui.Text(c, "No workload cost rows available for this application.").FontSize(14).TextColor(p.Text3).Padding(24, 16)
				return
			}
			for i, row := range rows {
				a.appCostRow(c, row, i > 0, maxCost, curCurrency)
			}
		})

		dataThrough := ""
		if cur != nil {
			dataThrough = cur.DataThrough
		}
		foot := costSourceLabel(source) + " · " + costFreshness(source, cond(source == "kubecost", window, "1h"), dataThrough) + ". "
		if curCurrency != opencost.DefaultCurrency {
			foot += "Labeled " + curCurrency + "; no conversion. "
		}
		foot += cond(historyUnsupported, "Historical application charts are not available for Kubecost yet. ", "Historical spend uses the selected range. ")
		foot += "Projected monthly values multiply the " + rate + ". Batch/job cost is separate; storage/PVC and network costs remain at namespace and cluster level."
		ui.Text(c, foot).FontSize(12).TextColor(p.Text3).Wrap()
	})
}

func hasPositiveCost(points []opencost.CostDataPoint) bool {
	for _, p := range points {
		if p.Value > 0 {
			return true
		}
	}
	return false
}

func appChartSeries(tr *opencost.ApplicationCostTrendResponse) []opencost.CostTrendSeries {
	if tr == nil {
		return nil
	}
	var out []opencost.CostTrendSeries
	for _, s := range tr.Series {
		if len(s.DataPoints) >= 2 {
			out = append(out, opencost.CostTrendSeries{Namespace: s.Name + " (" + s.Kind + ")", DataPoints: s.DataPoints})
		}
	}
	return out
}

func appCostCentered(c *ui.Context, p *palette, text string) {
	ui.Column(c).MinHeight(320).Center().Gap(12).Children(func() {
		ui.Icon(c, lucide.Coins()).FontSize(32).TextColor(p.Text3.Alpha(0.5))
		ui.Text(c, text).FontSize(14).TextColor(p.Text2).MaxWidth(448).Wrap().TextAlign(ui.Center)
	})
}

func appCostMetric(c *ui.Context, p *palette, label, value, sub string, size float32) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, strings.ToUpper(label)).FontSize(12).FontWeight(500).TextColor(p.Text3)
		ui.Text(c, value).FontSize(size).FontWeight(600).TextColor(p.Text)
		if sub != "" {
			ui.Text(c, sub).FontSize(12).TextColor(p.Text3)
		}
	})
}

// costRangeSelector is the web UI's CostTimeRangeSelector.
func (a *App) costRangeSelector(c *ui.Context, idx *int, changed func()) {
	p := a.pal()
	ui.Row(c).Gap(2).Padding(2).Radius(6).Background(p.Elevated).Children(func() {
		for i, r := range costRanges {
			b := ui.ButtonBase(c.Key(r)).Label(r).Padding(3, 10).Radius(4).Cursor(ui.CursorPointer)
			if i == *idx {
				b.Background(p.Surface)
			}
			b.Children(func() {
				ui.Text(c, r).FontSize(11).FontWeight(500).TextColor(cond(i == *idx, p.Text, p.Text3))
			})
			if b.Clicked() && i != *idx {
				*idx = i
				changed()
			}
		}
	})
}

// allocationUse is the web UI's CurrentAllocationUse.
func (a *App) allocationUse(c *ui.Context, cur string, t *opencost.ApplicationCostTotals, title, period, rate string) {
	p := a.pal()
	ok := t != nil
	var cpu, mem, hourly float64
	if ok {
		cpu, mem, hourly = t.CPUCost, t.MemoryCost, t.HourlyCost
	}
	costCard(c, p, func() {
		ui.Column(c).Padding(16).Gap(12).Children(func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
						ui.Icon(c.Key("alloc-info"), lucide.CircleQuestionMark()).FontSize(14).TextColor(p.Text3).
							Tooltip("Cost allocation uses the greater of requested or observed CPU and memory. The percentages compare observed use with that allocated amount; they are not request headroom or a right-sizing recommendation.")
					})
					ui.Text(c, period).FontSize(12).TextColor(p.Text3)
				})
				ui.Column(c).AlignItems(ui.End).Children(func() {
					ui.Text(c, cond(ok, costMonthly(hourly, cur)+"/mo", "—")).FontSize(14).FontWeight(500).TextColor(p.Text)
					if ok {
						ui.Text(c, costPerHour(hourly, cur)+" · "+rate).FontSize(10).TextColor(p.Text3)
					}
				})
			})
			parts := []costPart{}
			if ok {
				parts = []costPart{{cpu, p.Accent}, {mem, costAmber}}
			}
			costBar(c, p, 12, 1, parts)
			ui.Row(c).Gap(8).Children(func() {
				item := func(color ui.Color, label, alloc, use string) {
					ui.Row(c).Grow(1).Basis(0).Padding(8, 10).Radius(6).Background(p.Well).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(10, 10).Radius(2).Background(color)
						ui.Text(c, label).FontSize(12).TextColor(p.Text2).MarginLeft(8).Grow(1)
						ui.Column(c).AlignItems(ui.End).Children(func() {
							ui.Text(c, alloc).FontSize(12).TextColor(p.Text)
							ui.Text(c, use).FontSize(10).TextColor(p.Text3)
						})
					})
				}
				var cpuUse, memUse float64
				var cpuOK, memOK bool
				if ok {
					cpuUse, memUse, cpuOK, memOK = t.CPUAllocationUse, t.MemoryAllocationUse, t.CPUUsageAvailable, t.MemoryUsageAvailable
				}
				item(p.Accent, "CPU", cond(ok, costMonthly(cpu, cur)+"/mo", "—"), formatAllocatedUse(cpu, cpuUse, cpuOK, ok))
				item(costAmber, "Memory", cond(ok, costMonthly(mem, cur)+"/mo", "—"), formatAllocatedUse(mem, memUse, memOK, ok))
			})
		})
	})
}

func (a *App) appCostRow(c *ui.Context, row opencost.ApplicationWorkloadCost, divider bool, maxCost float64, cur string) {
	p := a.pal()
	b := ui.ButtonBase(c.Key("appcost-"+row.Kind+"/"+row.Namespace+"/"+row.Name)).Label(row.Name).Row().Gap(12).Padding(12, 16).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if divider {
		b.BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6))
	}
	if b.Hovered() {
		b.Background(p.Hover)
	}
	w := row.Current
	hourly := 0.0
	if w != nil {
		hourly = w.HourlyCost
	}
	b.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(220).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, strings.ToUpper(row.Kind)).FontSize(10).TextColor(p.Text3).Padding(2, 6).Radius(4).Background(p.Well).Shrink(0)
				ui.Text(c, row.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0)
				ui.Text(c, row.Namespace).FontSize(12).TextColor(p.Text3).Shrink(0)
			})
			if !row.Available {
				ui.Text(c, appCostReasonLabel(row.Reason)).FontSize(12).TextColor(p.Text3).MarginTop(2)
			}
		})
		ui.Text(c, cond(w != nil, costMonthly(hourly, cur)+"/mo", "—")).Width(110).TextAlign(ui.End).FontSize(14).FontWeight(500).TextColor(p.Text)
		ui.Text(c, cond(w != nil, costPerHour(hourly, cur), "—")).Width(110).TextAlign(ui.End).FontSize(12).TextColor(p.Text3)
		ui.Row(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
			if maxCost > 0 && w != nil {
				share := math.Max(hourly/maxCost, 0.03)
				cpu := 0.0
				if hourly > 0 {
					cpu = w.CPUCost / hourly
				}
				costBar(c, p, 6, share, []costPart{{cpu, p.Accent}, {1 - cpu, costAmber}})
			}
		})
		split := "—"
		if w != nil {
			split = costMonthly(w.CPUCost, cur) + " / " + costMonthly(w.MemoryCost, cur)
		}
		ui.Text(c, split).Width(130).TextAlign(ui.End).FontSize(12).TextColor(p.Text3)
	})
	if b.Clicked() {
		a.openRef(row.Kind, "apps", row.Namespace, row.Name)
	}
}
