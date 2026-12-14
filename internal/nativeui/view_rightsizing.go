package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/prometheus"
	"github.com/skyhook-io/radar/pkg/rightsizing"
)

const (
	rightsizingDescription = "Find CPU and memory requests to increase, reduce, or review. Radar never changes them."
	rightsizingDocsURL     = "https://radarhq.io/docs/features/rightsizing"
	rightsizingMethodology = "Based on 7 days of history: CPU P95 and memory maximum, plus 15% headroom. Memory reductions require verifiable restart history."
)

// rightsizingPage is the Cost page's Rightsizing tab
// (web/src/components/rightsizing/RightsizingScanView.tsx).
func (a *App) rightsizingPage(c *ui.Context, tk *theme.Tokens) {
	v := a.rs
	p := a.pal()
	pageHeader(c, tk, "Cost Insights", "Understand current allocation and find CPU and memory requests worth tuning.", false, nil)
	a.costTabs(c)
	ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, "Rightsizing").FontSize(16).FontWeight(600).TextColor(p.Text)
			ui.Text(c, rightsizingDescription).FontSize(14).TextColor(p.Text2)
		})
		a.rightsizingActions(c)
	})

	st := v.status
	scan := v.shown()
	switch {
	case v.statusErr != nil:
		a.rsCentered(c, false, "Could not check for metrics", v.statusErr.Error(), func() {
			if a.secondaryButton(c.Key("rs-check"), "Check again") {
				a.loadRightsizing()
			}
		})
	case st == nil || st.Discovering && !st.Connected:
		a.rsCentered(c, true, "Looking for Prometheus…", "Radar is checking the current cluster for workload metrics.", nil)
	case !st.Connected:
		a.rsCentered(c, false, "Metrics history is required",
			"Rightsizing needs 7 days of Kubernetes workload history from a PromQL-compatible metrics backend (Prometheus, VictoriaMetrics, Thanos, or Mimir).\nCost Overview remains available without it.",
			func() {
				if a.secondaryButton(c.Key("rs-check"), cond(v.loading, "Checking…", "Check again")) && !v.loading {
					a.loadRightsizing()
				}
			})
	case v.readErr != nil && scan == nil:
		a.rsCentered(c, false, "Could not retrieve scan status", v.readErr.Error(), func() {
			if a.brandButton(c.Key("rs-retry"), "Retry status") {
				a.loadRightsizing()
			}
		})
	case !v.loaded:
		a.rsCentered(c, true, "Loading scan…", "Checking for an existing scan in this cluster and namespace scope.", nil)
	case scan == nil && v.actErr != nil:
		a.rsCentered(c, false, "Rightsizing scan failed", v.actErr.Error(), func() {
			if a.brandButton(c.Key("rs-try"), "Try again") {
				a.runRightsizingScan()
			}
		})
	case scan == nil && v.pending():
		a.rsScanning(c)
	case scan == nil:
		a.rsFirstRun(c)
	case scan.ScanStatus != "running" && scan.State == "unavailable":
		if cs := scan.ClusterScope; cs != nil && clusterScopeWithheld(cs.State) {
			a.rsCentered(c, false, "Recommendations withheld for this cluster", cs.Note, nil)
			return
		}
		a.rsCentered(c, false, "Rightsizing is unavailable", rsUnavailableMessage(scan.Reason), func() {
			if a.brandButton(c.Key("rs-try"), "Try again") {
				a.runRightsizingScan()
			}
		})
	case scan.ScanStatus == "running" && scan.Coverage.WorkloadsDiscovered == 0 && len(scan.Workloads) == 0:
		a.rsScanning(c)
	default:
		a.rsResults(c, scan)
	}
}

func (a *App) rightsizingActions(c *ui.Context) {
	v := a.rs
	p := a.pal()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		meth := ui.ButtonBase(c.Key("rs-meth")).Label("Methodology").Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(rightsizingMethodology)
		meth.Children(func() {
			col := cond(meth.Hovered(), p.Accent, p.AccentText)
			ui.Text(c, "Methodology").FontSize(12).TextColor(col)
			ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(col)
		})
		if meth.Clicked() {
			a.openExternal(rightsizingDocsURL)
		}
		if s := v.shown(); s != nil && !s.ScannedAt.IsZero() {
			ui.Text(c, "Scanned "+s.ScannedAt.Local().Format("Jan 2, 2006, 3:04 PM")).FontSize(12).TextColor(p.Text3)
		}
		if v.status == nil || !v.status.Connected || !v.loaded || v.shown() == nil && !v.pending() {
			return
		}
		label := "Run again"
		switch {
		case v.starting:
			label = "Starting…"
		case v.stopping:
			label = "Stopping…"
		case v.pending():
			label = "Stop scan"
		}
		b := ui.ButtonBase(c.Key("rs-rescan")).Label(label).Row().Gap(6).Padding(4, 10).Radius(6).AlignItems(ui.Center).
			Background(p.Accent).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.AccentLight)
		}
		b.Children(func() {
			if v.pending() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			} else {
				ui.Icon(c, lucide.RefreshCw()).FontSize(14).TextColor(rsWhite)
			}
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(rsWhite)
		})
		if b.Clicked() && !v.starting && !v.stopping {
			if v.pending() {
				a.stopRightsizingScan()
			} else {
				a.runRightsizingScan()
			}
		}
	})
}

func (a *App) brandButton(c *ui.Context, label string) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Padding(6, 12).Radius(6).AlignItems(ui.Center).Background(p.Accent).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.AccentLight)
	}
	b.Children(func() { ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(rsWhite) })
	return b.Clicked()
}

func (a *App) rsCentered(c *ui.Context, loading bool, title, body string, action func()) {
	p := a.pal()
	ui.Column(c).MinHeight(224).Center().Padding(32, 24).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Column(c).MaxWidth(576).AlignItems(ui.Center).Gap(4).Children(func() {
			if loading {
				feedback.Spin(c, feedback.SpinProps{}, nil)
			} else {
				ui.Icon(c, lucide.Gauge()).FontSize(32).TextColor(p.Text3)
			}
			ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(p.Text).MarginTop(8)
			ui.Text(c, body).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).Selectable()
			if action != nil {
				ui.Row(c).MarginTop(12).Gap(12).Children(action)
			}
		})
	})
}

func (a *App) rsScanning(c *ui.Context) {
	a.rsCentered(c, true, "Analyzing CPU and memory requests…",
		"Comparing 7 days of CPU and memory usage with configured requests. Results appear as batches finish; scans run for up to three minutes.", nil)
}

func (a *App) rsScopeLabel() string {
	nss := a.selectedNamespaces()
	switch len(nss) {
	case 0:
		return "all visible namespaces"
	case 1:
		return nss[0]
	}
	return fmt.Sprintf("%d selected namespaces", len(nss))
}

func (a *App) rsFirstRun(c *ui.Context) {
	p := a.pal()
	ui.Column(c).Padding(32).Radius(12).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Center).Gap(4).Children(func() {
		ui.Icon(c, lucide.Gauge()).FontSize(36).TextColor(p.Text3)
		ui.Text(c, "Review CPU and memory requests").FontSize(16).FontWeight(600).TextColor(p.Text).MarginTop(8)
		ui.Text(c, "Scan "+a.rsScopeLabel()+" to find CPU and memory requests to increase, reduce, or review alongside autoscaling.").
			FontSize(14).TextColor(p.Text2).MaxWidth(576).Wrap().TextAlign(ui.Center)
		ui.Text(c, rightsizingMethodology).FontSize(12).TextColor(p.Text3).MarginTop(8).Wrap().TextAlign(ui.Center)
		ui.Row(c).MarginTop(16).Children(func() {
			if a.brandButton(c.Key("rs-run"), "Scan visible workloads") {
				a.runRightsizingScan()
			}
		})
	})
}

func rsNotice(c *ui.Context, p *palette, loading bool, warn bool, text string) {
	box := ui.Row(c).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Start)
	if warn {
		box.Background(p.Warning.Alpha(0.1)).Border(1, p.Warning.Alpha(0.4))
	}
	box.Children(func() {
		if loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		} else {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(cond(warn, p.Warning, p.Text2))
		}
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Grow(1)
	})
}

func (a *App) rsResults(c *ui.Context, scan *prometheus.RightsizingScanResponse) {
	v := a.rs
	p := a.pal()
	all := flattenScan(scan)
	scope := all[:0:0]
	hasSystem := false
	for _, r := range all {
		hasSystem = hasSystem || r.system
		if v.allSystem || !r.system {
			scope = append(scope, r)
		}
	}
	var identity []rsRow
	for _, r := range scope {
		if v.matchesIdentity(r) {
			identity = append(identity, r)
		}
	}
	counts := classCounts(identity)
	var filtered []rsRow
	for _, r := range identity {
		if matchesClass(r, v.class) {
			filtered = append(filtered, r)
		}
	}

	if v.actErr != nil || v.readErr != nil {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				err := v.actErr
				msg := "Could not start or stop the scan. "
				if v.readErr != nil {
					err, msg = v.readErr, "Could not retrieve scan status. The scan may still be running. "
				}
				rsNotice(c, p, false, true, msg+err.Error())
			})
			if a.secondaryButton(c.Key("rs-retry-status"), "Retry status") {
				v.actErr = nil
				a.loadRightsizing()
			}
		})
	}
	if v.pending() {
		text := "Preparing scan…"
		if cur := v.scan; cur != nil && cur.Coverage.WorkloadsDiscovered > 0 {
			text = fmt.Sprintf("Scanning — %d of %d workloads attempted.", cur.Coverage.WorkloadsEvaluated, cur.Coverage.WorkloadsDiscovered)
		}
		text += " Results and rankings update as batches finish. You can leave this page and return."
		if scan != v.scan {
			text += " Showing previous results until the first batch is ready."
		}
		rsNotice(c, p, true, false, text)
	}
	a.rsSummary(c, scan, counts)
	if !v.pending() {
		a.rsNotes(c, scan)
	}

	switch {
	case v.pending() && len(all) == 0:
		a.rsCentered(c, true, "Preparing recommendations…", "The scan is running. Recommendations appear after each batch finishes.", nil)
		return
	case scan.Reason == "only_daemonsets_without_nodes":
		rsEmptyCard(c, p, "Only DaemonSets with no nodes in this scope",
			"Every workload here is a DaemonSet that runs on no node right now, so none was scanned. Open one from Resources to see recommendations from its retained history.")
		return
	case scan.Coverage.WorkloadsDiscovered == 0 || len(all) == 0:
		rsEmptyCard(c, p, "No supported workloads in this scope", "No Deployment, StatefulSet, or DaemonSet containers are visible in the selected namespaces.")
		return
	}

	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
		a.rsFilters(c, all, scope, filtered, hasSystem)
		switch {
		case len(filtered) == 0 && v.pending():
			rsEmpty(c, p, "No matching results yet", "The scan is still running. More workloads may match these filters as batches finish.", "", nil)
		case len(filtered) == 0:
			a.rsNoMatch(c, scope, counts, hasSystem)
		default:
			a.rsTable(c, filtered[:min(len(filtered), v.limit)])
			if rest := len(filtered) - v.limit; rest > 0 {
				ui.Row(c).Justify(ui.Center).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
					more := ui.ButtonBase(c.Key("rs-more")).Label("Show more").Cursor(ui.CursorPointer)
					more.Children(func() {
						ui.Text(c, fmt.Sprintf("Show %d more", min(rightsizingPage, rest))).FontSize(12).FontWeight(500).TextColor(p.AccentText)
					})
					if more.Clicked() {
						v.limit += rightsizingPage
					}
				})
			}
		}
	})
}

func (a *App) rsSummary(c *ui.Context, scan *prometheus.RightsizingScanResponse, counts rsCounts) {
	v := a.rs
	p := a.pal()
	nss := a.selectedNamespaces()
	ui.Column(c).Padding(16).Gap(12).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Row(c).Gap(4).Wrap().Children(func() {
			ui.Text(c, "Scanned scope:").FontSize(12).TextColor(p.Text2)
			ui.Text(c, cond(len(nss) > 0, strings.Join(nss, ", "), "All visible namespaces")).FontSize(12).FontWeight(500).TextColor(p.Text)
			ui.Text(c, "· Change scan scope in the top bar").FontSize(12).TextColor(p.Text3)
		})
		cards := []struct {
			key, label, helper string
			tone               Tone
		}{
			{"increase", "Increase or add", "Includes proposed increases that need review", ToneDegraded},
			{"review", "Review first", "Check safety signals or workloads with no replicas", ToneNeutral},
			{"reduction", "Reduce requests", "Reclaim meaningful capacity", -1},
		}
		ui.Row(c).Gap(8).Children(func() {
			for _, card := range cards {
				sel := v.class == card.key
				b := ui.ButtonBase(c.Key("rs-class-"+card.key)).Label(card.label).Column().AlignItems(ui.Stretch).Grow(1).Basis(0).Gap(4).Padding(12).Radius(8).
					Border(1, cond(sel, p.Accent, p.Border)).Background(cond(sel, p.AccentMuted, p.Base.Alpha(0.5))).Cursor(ui.CursorPointer)
				if b.Hovered() && !sel {
					b.Background(p.Hover)
				}
				b.Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, card.label).FontSize(14).FontWeight(500).TextColor(p.Text).Grow(1)
						n := plural(counts[card.key], "container", "containers")
						if card.tone < 0 {
							ui.Text(c, n).FontSize(11).FontWeight(500).Padding(1, 6).Radius(6).Background(p.AccentMuted).TextColor(p.AccentText).Shrink(0)
						} else {
							webBadge(c, n, card.tone).FontSize(11).Padding(0, 6)
						}
					})
					ui.Text(c, card.helper).FontSize(12).TextColor(p.Text3)
				})
				if b.Clicked() {
					a.rsSelectClass(cond(sel, "actions", card.key))
				}
			}
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			cv := scan.Coverage
			ui.Text(c, fmt.Sprintf("%d of %d workloads attempted%s · %d with usage data · %s window", cv.WorkloadsEvaluated, cv.WorkloadsDiscovered,
				cond(scan.ScanStatus == "running", " so far", ""), cv.WorkloadsWithData, scan.Window)).FontSize(12).TextColor(p.Text3).Grow(1)
			link := func(key, text string, accent bool, onClick func()) {
				b := ui.ButtonBase(c.Key(key)).Label(text).Cursor(ui.CursorPointer)
				b.Children(func() {
					col := cond(accent, p.AccentText, cond(b.Hovered(), p.Text, p.Text3))
					ui.Text(c, text).FontSize(12).FontWeight(cond(accent, 500, 400)).TextColor(col)
				})
				if b.Clicked() {
					onClick()
				}
			}
			link("rs-inrange", plural(counts["in_range"], "container", "containers")+" · no meaningful change", false, func() {
				a.rsSelectClass(cond(v.class == "in_range", "actions", "in_range"))
			})
			link("rs-needdata", plural(counts["need_data"], "container", "containers")+" · needs evidence", false, func() {
				a.rsSelectClass(cond(v.class == "need_data", "actions", "need_data"))
			})
			if v.class != "actions" {
				link("rs-default", "Recommended actions", true, func() { a.rsSelectClass("actions") })
			}
		})
	})
}

func (a *App) rsSelectClass(class string) {
	a.rs.class = class
	a.rs.limit = rightsizingPage
	a.rs.open = ""
}

func (a *App) rsNotes(c *ui.Context, scan *prometheus.RightsizingScanResponse) {
	title, summary, details, ok := scanNotes(scan)
	if !ok {
		return
	}
	p := a.pal()
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Row(c).Gap(8).Padding(8, 12).AlignItems(ui.Start).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Text2).MarginTop(2)
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(p.Text)
				ui.Text(c, summary).FontSize(12).TextColor(p.Text2).Wrap()
			})
			if len(details) > 0 {
				b := ui.ButtonBase(c.Key("rs-notes-toggle")).Label("Details").Row().Gap(4).AlignItems(ui.Center).Padding(2, 4).Radius(4).Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() {
					ui.Text(c, "Details").FontSize(12).TextColor(p.AccentText)
					ui.Icon(c, cond(a.rs.notesOpen, lucide.ChevronUp(), lucide.ChevronDown())).FontSize(14).TextColor(p.AccentText)
				})
				if b.Clicked() {
					a.rs.notesOpen = !a.rs.notesOpen
				}
			}
		})
		if len(details) > 0 && a.rs.notesOpen {
			ui.Column(c).Gap(4).Padding(8, 12, 8, 36).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				for _, d := range details {
					ui.Text(c, "• "+d).FontSize(12).TextColor(p.Text2).Wrap()
				}
			})
		}
	})
}

func (a *App) rsFilters(c *ui.Context, all, scope, filtered []rsRow, hasSystem bool) {
	v := a.rs
	p := a.pal()
	var nss, kinds []string
	for _, r := range all {
		if !slices.Contains(nss, r.namespace) {
			nss = append(nss, r.namespace)
		}
		if !slices.Contains(kinds, r.kind) {
			kinds = append(kinds, r.kind)
		}
	}
	slices.Sort(nss)
	slices.Sort(kinds)
	nsOpts := []field.SelectOption{{Value: "", Label: "All scanned namespaces"}}
	for _, n := range nss {
		nsOpts = append(nsOpts, field.SelectOption{Value: n, Label: n})
	}
	kindOpts := []field.SelectOption{{Value: "", Label: "All kinds"}}
	for _, k := range kinds {
		kindOpts = append(kindOpts, field.SelectOption{Value: k, Label: k})
	}
	ui.Row(c).Gap(8).Padding(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Text(c, "Filter results").FontSize(12).FontWeight(500).TextColor(p.Text2)
		ui.Box(c).Width(240).Children(func() {
			before := v.search
			field.SearchBar(c, &v.search, field.SearchBarProps{Placeholder: "Search workloads…"})
			if v.search != before {
				v.limit, v.open = rightsizingPage, ""
			}
		})
		ui.Box(c).Grow(1)
		ui.Box(c).Width(208).Children(func() {
			before := v.namespace
			field.Select(c, &v.namespace, field.SelectProps{Options: nsOpts, Size: theme.Small})
			if v.namespace != before {
				v.limit, v.open = rightsizingPage, ""
			}
		})
		ui.Box(c).Width(144).Children(func() {
			before := v.kind
			field.Select(c, &v.kind, field.SelectProps{Options: kindOpts, Size: theme.Small})
			if v.kind != before {
				v.limit, v.open = rightsizingPage, ""
			}
		})
		if hasSystem || v.allSystem {
			scopeVal := cond(v.allSystem, "all", "applications")
			ui.Box(c).Width(176).Children(func() {
				field.Select(c, &scopeVal, field.SelectProps{Size: theme.Small, Options: []field.SelectOption{
					{Value: "applications", Label: "Hide system workloads"}, {Value: "all", Label: "Include system workloads"}}})
			})
			if (scopeVal == "all") != v.allSystem {
				v.allSystem = scopeVal == "all"
				v.limit, v.open = rightsizingPage, ""
			}
		}
		ui.Text(c, fmt.Sprintf("%d of %d containers match", len(filtered), len(scope))).FontSize(12).TextColor(p.Text3).Shrink(0)
		if v.search != "" || v.kind != "" || v.namespace != "" || v.allSystem || v.class != "actions" {
			reset := ui.ButtonBase(c.Key("rs-reset")).Label("Reset view").Cursor(ui.CursorPointer)
			reset.Children(func() { ui.Text(c, "Reset view").FontSize(12).TextColor(p.AccentText) })
			if reset.Clicked() {
				a.rsClear()
			}
		}
	})
}

func (a *App) rsClear() {
	v := a.rs
	v.search, v.kind, v.namespace, v.allSystem = "", "", "", false
	a.rsSelectClass("actions")
}

func rsEmptyCard(c *ui.Context, p *palette, title, body string) {
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
		rsEmpty(c, p, title, body, "", nil)
	})
}

func rsEmpty(c *ui.Context, p *palette, title, body, action string, onAction func()) {
	ui.Column(c).Padding(40, 24).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
		ui.Text(c, body).FontSize(13).TextColor(p.Text2).MaxWidth(560).Wrap().TextAlign(ui.Center)
		if action != "" {
			b := ui.ButtonBase(c.Key("rs-empty-action")).Label(action).Padding(2, 8).Radius(6).Border(1, p.Border).Background(p.Elevated).Cursor(ui.CursorPointer).MarginTop(8)
			b.Children(func() { ui.Text(c, action).FontSize(12).FontWeight(500).TextColor(p.Text) })
			if b.Clicked() {
				onAction()
			}
		}
	})
}

// rsNoMatch is the web UI's ScanEmptyState.
func (a *App) rsNoMatch(c *ui.Context, scope []rsRow, counts rsCounts, hasSystem bool) {
	v := a.rs
	p := a.pal()
	title, body := "No results match the current filters", "Choose another result type or clear a filter."
	action, onAction := "Clear filters", a.rsClear
	onlySystemHidden := len(scope) == 0 && hasSystem && !v.allSystem
	switch {
	case onlySystemHidden:
		title = "System workloads are hidden"
		body = "This scope contains only Kubernetes system workloads. Include them to review platform requests."
		action, onAction = "Include system workloads", func() { v.allSystem = true }
	case v.class == "actions" && v.search == "" && v.kind == "" && v.namespace == "" && counts["increase"]+counts["reduction"]+counts["review"] == 0:
		if counts["need_data"] > 0 {
			queryErrors := slices.ContainsFunc(scope, func(r rsRow) bool {
				return r.cpu != nil && r.cpu.QueryError != "" || r.memory != nil && r.memory.QueryError != ""
			})
			if counts["in_range"] > 0 {
				title = "No actionable changes in available evidence"
				body = fmt.Sprintf("%s had no meaningful request changes; %s still %s evidence. This is not a complete assessment.",
					plural(counts["in_range"], "container", "containers"), plural(counts["need_data"], "container", "containers"), cond(counts["need_data"] == 1, "needs", "need"))
			} else {
				title = "Not enough evidence for recommendations"
				body = cond(queryErrors, "Some metrics queries failed. Inspect affected containers, then retry the scan or select fewer namespaces in the top bar.",
					"There is not enough usable CPU and memory history to recommend changes yet. Inspect the containers to see which resource needs more history.")
			}
			action, onAction = "View containers needing evidence", func() { a.rsSelectClass("need_data") }
		} else {
			title = "No actionable changes"
			body = fmt.Sprintf("No meaningful request changes were found among the %s. This does not assess workloads outside the scan coverage.",
				plural(counts["in_range"], "evaluated container", "evaluated containers"))
			action, onAction = "View evaluated containers", func() { a.rsSelectClass("in_range") }
		}
	}
	rsEmpty(c, p, title, body, action, onAction)
}

// The columns of the results grid, as the web UI's
// minmax(230px,1.15fr) minmax(190px,1fr) minmax(200px,1fr) minmax(220px,.9fr) 28px.
var rsCols = []float32{1.15, 1, 1, 0.9}

func rsGrid(c *ui.Context, cells ...func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).Children(func() {
		for i, cell := range cells {
			if i < len(rsCols) {
				ui.Column(c).Grow(rsCols[i]).Basis(0).MinWidth(0).Children(cell)
			} else {
				ui.Box(c).Width(28).Shrink(0).Children(cell)
			}
		}
	})
}

func (a *App) rsTable(c *ui.Context, rows []rsRow) {
	p := a.pal()
	head := func(t string) func() {
		return func() {
			ui.Text(c, strings.ToUpper(t)).FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
		}
	}
	ui.Row(c).Padding(8, 14).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		rsGrid(c, head("Workload / container"), head("CPU request"), head("Memory request"), head("Total request change"), func() {})
	})
	for i, r := range rows {
		a.rsRow(c, r, i > 0)
	}
}

func (a *App) rsRow(c *ui.Context, r rsRow, divider bool) {
	v := a.rs
	p := a.pal()
	open := v.open == r.id
	ui.Column(c.Key("rs-row-" + r.id)).Children(func() {
		b := ui.ButtonBase(c.Key("rs-toggle")).Label(r.name+" "+r.container).Row().Padding(10, 14).Cursor(ui.CursorPointer)
		if divider {
			b.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
		}
		if b.Hovered() {
			b.Background(p.Hover.Alpha(0.5))
		}
		b.Children(func() {
			rsGrid(c,
				func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						kindBadge(c, r.kind)
						ui.Text(c, r.name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
					})
					ui.Text(c, r.namespace+" · "+r.container).FontSize(12).TextColor(p.Text3).MarginTop(4).SingleLine()
				},
				func() { rsRequestCell(c, p, r.cpu, r.scaledToZero, r.review["cpu"]) },
				func() { rsRequestCell(c, p, r.memory, r.scaledToZero, r.review["memory"]) },
				func() { rsImpactCell(c, p, r) },
				func() {
					ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(16).TextColor(p.Text3)
				},
			)
		})
		if b.Clicked() {
			v.open = cond(open, "", r.id)
		}
		if !open {
			return
		}
		ui.Row(c).Gap(16).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Background(p.Base.Alpha(0.4)).AlignItems(ui.Start).Children(func() {
			rsWhy(c, p, "CPU", r.cpu, r.review["cpu"])
			rsWhy(c, p, "Memory", r.memory, r.review["memory"])
			link := ui.ButtonBase(c.Key("rs-open")).Label("Open workload").Cursor(ui.CursorPointer).Shrink(0)
			link.Children(func() {
				ui.Text(c, "Open workload").FontSize(12).FontWeight(500).TextColor(cond(link.Hovered(), p.Accent, p.AccentText))
			})
			if link.Clicked() {
				a.openRef(r.kind, "apps", r.namespace, r.name)
			}
		})
	})
}

func rsRequestCell(c *ui.Context, p *palette, r *rightsizing.Row, scaledToZero bool, review string) {
	cell := requestCell(r, scaledToZero, review)
	ui.Text(c, cell.primary).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
	col := p.Text3
	switch cell.tone {
	case "reduction":
		col = p.AccentText
	case "increase":
		col = statusBadges[ToneDegraded][cond(theme.TokensOf(c).Dark, 1, 0)].fg
	}
	ui.Text(c, cell.secondary).FontSize(12).TextColor(col).MarginTop(2)
	if len(cell.signals) > 0 {
		ui.Row(c).Gap(4).Wrap().MarginTop(4).Children(func() {
			for _, s := range cell.signals {
				tone := ToneNeutral
				switch s {
				case "OOM restart", "Metrics unavailable":
					tone = ToneUnhealthy
				case "Throttling":
					tone = ToneDegraded
				}
				webBadge(c, s, tone).FontSize(11).Padding(0, 6)
			}
		})
	}
}

func rsImpactCell(c *ui.Context, p *palette, r rsRow) {
	switch {
	case r.class == "in_range":
		ui.Text(c, cond(r.impact.cpuChange < 0 || r.impact.memChange < 0, "Below action threshold", "No suggested change")).FontSize(12).TextColor(p.Text3)
		return
	}
	changes := requestChanges(r.impact.cpuChange, r.impact.memChange)
	ui.Text(c, plural(r.replicas, "replica", "replicas")).FontSize(12).TextColor(p.Text2)
	switch {
	case r.scaledToZero:
		ui.Text(c, "No current capacity impact").FontSize(12).TextColor(p.Text3).MarginTop(2)
	case len(changes) > 0:
		for _, ch := range changes {
			ui.Text(c, ch).FontSize(12).TextColor(p.Text3).MarginTop(2)
		}
	default:
		msg := "No suggested change"
		if r.review["cpu"] != "" || r.review["memory"] != "" {
			msg = cond(isReviewedIncrease(r.cpu) || isReviewedIncrease(r.memory), "Increase needs review", "Manual review required")
		}
		ui.Text(c, msg).FontSize(12).TextColor(p.Text3).MarginTop(2)
	}
	if len(changes) > 0 && r.review["cpu"] != "" {
		ui.Text(c, "CPU request needs review").FontSize(12).TextColor(p.Text2)
	}
	if len(changes) > 0 && r.review["memory"] != "" {
		ui.Text(c, "Memory request needs review").FontSize(12).TextColor(p.Text2)
	}
	if (r.cpu != nil || r.memory != nil) && cmpOr(r.cpu, r.memory).Decision.Status == "" {
		ui.Text(c, "Earlier Radar policy").FontSize(12).TextColor(p.Text3)
	}
}

func cmpOr(a, b *rightsizing.Row) *rightsizing.Row {
	if a != nil {
		return a
	}
	return b
}

func rsWhy(c *ui.Context, p *palette, label string, r *rightsizing.Row, review string) {
	ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
		if r == nil {
			ui.Text(c, strings.ToUpper(label)).FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
			ui.Text(c, "No result returned.").FontSize(12).TextColor(p.Text2)
			return
		}
		ui.Text(c, strings.ToUpper("Why this "+strings.ToLower(label)+" guidance")).FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
		ui.Text(c, whyText(label, r)).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
		if note := evidenceNote(r, review); note != "" {
			ui.Text(c, note).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
		}
	})
}

// clusterScopeWithheld mirrors isClusterScopeWithheld: the numbers could not
// be kept to this cluster, so none is shown.
func clusterScopeWithheld(state prometheus.ViewScopeState) bool {
	return state == prometheus.ViewScopeSeveralClusters || state == prometheus.ViewScopeLabelMissing || state == prometheus.ViewScopeUnknown
}

var rsWhite = ui.RGB(0xFF, 0xFF, 0xFF)
