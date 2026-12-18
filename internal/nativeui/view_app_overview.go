package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// appOverview is ApplicationOverview.
func (a *App) appOverview(c *ui.Context, tk *theme.Tokens, p *palette, r *appRow, e appEntry) {
	v := a.apps
	ws := appSortedWorkloads(r)
	rel := r.Relationships
	if rel == nil {
		rel = &appRelationships{}
	}
	hasEntrypoints := len(rel.ServiceRefs)+len(rel.IngressRefs)+len(rel.RouteRefs) > 0
	hasDeps := len(rel.ConfigRefs)+len(rel.ScalerRefs)+len(rel.StorageRefs)+len(rel.PDBRefs)+len(rel.NetworkPolicyRefs) > 0
	appIssues := a.appCurrentIssues(r)
	acts := appBatchActivities(r.Workloads)
	pureBatch := e.class == "job"
	envs, notCompared := v.code.envs, v.code.notCompared
	viewed := appViewedCode(envs, r.Key)
	insts := appIdentityInstances(r, v.data.Applications)
	main := func(wide bool) {
		col := ui.Column(c).Gap(16).MinWidth(0)
		if wide {
			col.Grow(1).Basis(0)
		}
		col.Children(func() {
			a.appOverviewIssues(c.Key("issues"), tk, p, r, appIssues)
			if len(insts) > 1 && len(envs) > 1 {
				a.appEnvironmentsPanel(c.Key("envs"), p, envs, r.Key, appGroupEnvTokens(insts), notCompared)
			}
			a.appLatestIncident(c.Key("incident"), p, r, len(appIssues) == 0)
			a.appFacts(c.Key("facts"), p, r, e, ws, acts, pureBatch, viewed)
			if hasEntrypoints {
				a.appEntrypoints(c.Key("entrypoints"), p, rel)
			}
			appPanel(c.Key("workloads"), p, "Workloads", func() { a.appWorkloads(c, p, ws, viewed) })
			if !pureBatch && len(acts) > 0 {
				appBatchOverview(c.Key("batch"), p, acts)
			}
		})
	}
	aside := func(width float32) {
		col := ui.Column(c).Gap(16).MinWidth(0)
		if width > 0 {
			col.Width(width).Shrink(0)
		}
		col.Children(func() {
			a.appProvenance(c.Key("provenance"), p, r)
			if hasDeps {
				a.appDependencies(c.Key("deps"), p, rel)
			}
		})
	}
	root := ui.Column(c).FillWidth()
	v.width = root.LayoutBounds().W
	wide := v.width == 0 || v.width >= 960
	root.Draw(func(_ *ui.Painter, b ui.Rect) {
		if wide != (b.W == 0 || b.W >= 960) {
			c.Invalidate()
		}
	})
	root.Children(func() {
		if wide {
			ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
				main(true)
				aside(cond[float32](v.width >= 1400, 380, 320))
			})
			return
		}
		ui.Column(c).Gap(16).Children(func() {
			main(false)
			aside(0)
		})
	})
}

// appCurrentIssues are the open issues the app's issue read gives it.
func (a *App) appCurrentIssues(r *appRow) []issuesapi.Issue {
	v := a.apps
	if v.issues == nil || v.issuesFor != r.Key {
		return nil
	}
	return a.appIssuesFor(r, v.issues.Issues)
}

// appOverviewIssues is the web host's AppOverviewIssues.
func (a *App) appOverviewIssues(c *ui.Context, tk *theme.Tokens, p *palette, r *appRow, issues []issuesapi.Issue) {
	v := a.apps
	hasData := v.issues != nil && v.issuesFor == r.Key
	errNow := v.issuesErr != nil && v.issuesFor == r.Key
	if errNow && !hasData {
		appIssueState(c, p, "Issues unavailable", v.issuesErr.Error())
		return
	}
	if !hasData {
		return
	}
	impact := visibilityImpact(v.issues.Visibility)
	truncated := max(v.issues.TotalMatched, len(v.issues.Issues)) > len(v.issues.Issues)
	if !errNow && impact == "" && !truncated && len(issues) == 0 {
		return
	}
	ui.Column(c).Gap(8).Children(func() {
		switch {
		case errNow:
			appIssueState(c.Key("err"), p, "Issue refresh failed", "Showing the last successful result for this application.")
		case impact != "":
			appIssueState(c.Key("impact"), p, cond(len(issues) > 0, "Issue visibility is limited", "No visible issues"), impact+" Results may be incomplete.")
		}
		if truncated {
			appIssueState(c.Key("trunc"), p, "Issue results are incomplete", "Radar reached the issue limit for these namespaces. Some issues for this application may be missing.")
		}
		if len(issues) == 0 {
			return
		}
		if v.issueList == nil {
			v.issueList = newIssuesView()
		}
		for _, is := range issues {
			ui.Box(c.Key("issue-" + issueKey(is))).Children(func() { a.issueRow(c, tk, v.issueList, is) })
		}
	})
}

func appIssueState(c *ui.Context, p *palette, headline, body string) {
	ui.Row(c).Gap(12).Padding(12, 16).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, headline).FontSize(14).FontWeight(600).TextColor(p.Text)
			ui.Text(c, body).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		})
	})
}

// appLatestIncident is ApplicationLatestHistory: the latest incident, while
// no issue is current.
func (a *App) appLatestIncident(c *ui.Context, p *palette, r *appRow, show bool) {
	h := a.appReadableHistory(r)
	if h == nil || h.Summary == nil || h.Summary.State != "incident" || !show {
		return
	}
	s := h.Summary
	ui.Row(c).Gap(12).Padding(12, 16).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Size(32, 32).Radius(6).Center().Shrink(0).Background(p.Warning.Alpha(0.15)).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
		})
		ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, s.Title).FontSize(14).FontWeight(600).TextColor(p.Text).Wrap().MinWidth(0)
				appChip(c, p, "Latest incident", p.Warning)
			})
			if s.Detail != "" {
				ui.Text(c, s.Detail).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).MaxLines(2)
			}
			if s.Timestamp != "" && !strings.HasPrefix(s.Timestamp, "0001-01-01T00:00:00") {
				ui.Text(c, s.Timestamp).FontSize(12).TextColor(p.Text3)
			}
			if r.SourceRef == nil && h.SourceRef != nil {
				a.appSourceLink(c.Key("src"), p, h.SourceRef)
			}
		})
		vt := ui.ButtonBase(c.Key("view-timeline")).Label("View timeline").Shrink(0).Cursor(ui.CursorPointer)
		vt.Children(func() { ui.Text(c, "View timeline").FontSize(12).FontWeight(500).TextColor(p.AccentText) })
		if vt.Clicked() {
			a.selectAppTab(r, "timeline")
		}
	})
}

// sourceObjectLabel names the deployment source's object.
func sourceObjectLabel(s *appSourceRef) string {
	k := strings.ToLower(s.Kind)
	switch {
	case s.Type == "helm":
		return "Helm release"
	case s.Tool == "argocd" || k == "application":
		return "Argo CD application"
	case k == "helmrelease":
		return "Flux HelmRelease"
	case k == "kustomization":
		return "Flux Kustomization"
	}
	return "GitOps source"
}

// appOpenSource opens the deployment source's own page.
func (a *App) appOpenSource(s *appSourceRef) {
	switch s.Type {
	case "helm":
		a.openHelmByName(s.Namespace, s.Name)
	case "gitops":
		a.openRef(s.Kind, s.Group, s.Namespace, s.Name)
	}
}

func (a *App) appSourceLink(c *ui.Context, p *palette, s *appSourceRef) {
	label := "View " + sourceObjectLabel(s)
	b := ui.ButtonBase(c).Label(label).Row().Gap(6).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
	b.Children(func() {
		t := ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText)
		if b.Hovered() {
			t.Underline()
		}
		ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(p.AccentText)
	})
	if b.Clicked() {
		a.appOpenSource(s)
	}
}

// appFact is ApplicationFact's card.
func appFact(c *ui.Context, p *palette, label string, value func(), detail string, mono bool) {
	ui.Column(c).Gap(4).Padding(12, 16).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Grow(1).Basis(0).Children(func() {
		ui.Text(c, strings.ToUpper(label)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3).SingleLine()
		value()
		if detail != "" {
			el := ui.Text(c, detail).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(detail)
			if mono {
				el.Font(fontMono)
			}
		}
	})
}

func appFactValue(c *ui.Context, p *palette, value string, mono bool) {
	el := ui.Text(c, value).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine().Tooltip(value)
	if mono {
		el.Font(fontMono)
	}
}

// appBatchStats is batchOverviewStats.
type appBatchStats struct {
	latestValue, latestDetail, retainedValue, activeValue, activeDetail, scheduleValue, scheduleDetail string
	scheduleMono                                                                                       bool
}

func appBatchStatsOf(acts []appBatchActivity) appBatchStats {
	var latest *appBatchActivity
	sorted := slices.Clone(acts)
	slices.SortStableFunc(sorted, func(x, y appBatchActivity) int {
		return cmp.Or(appBatchTime(y.w.Batch).Compare(appBatchTime(x.w.Batch)), strings.Compare(x.w.Name, y.w.Name))
	})
	if len(sorted) > 0 {
		latest = &sorted[0]
	}
	var schedules, roots []string
	retained, succeeded, failed, active := 0, 0, 0, 0
	for _, x := range acts {
		b := x.w.Batch
		if b.Schedule != "" && !slices.Contains(schedules, b.Schedule) {
			schedules = append(schedules, b.Schedule)
		}
		retained += b.RetainedRuns
		succeeded += b.SucceededRuns
		failed += b.FailedRuns
		active += b.ActiveRuns
		if appJobSet(x.w) {
			if s := orDefault(b.LatestRunPhase, "Unknown"); !slices.Contains(roots, s) {
				roots = append(roots, s)
			}
		}
	}
	rootStates := strings.Join(roots, ", ")
	var s appBatchStats
	s.latestValue, s.latestDetail = "None", "No retained runs"
	if latest != nil {
		s.latestValue = orDefault(latest.w.Batch.LatestRunPhase, latest.label)
		s.latestDetail = orDefault(latest.w.Batch.LatestRunName, latest.w.Name)
		if t := appBatchTime(latest.w.Batch); !t.IsZero() {
			s.latestDetail += " · " + ago(t)
		}
	}
	s.retainedValue = cond(retained > 0, fmt.Sprintf("%d succeeded / %d failed", succeeded, failed), "0 retained")
	switch {
	case active > 0:
		s.activeValue = fmt.Sprintf("%d running", active)
		var names []string
		for _, x := range acts {
			if x.w.Batch.ActiveRuns > 0 {
				names = append(names, x.w.Name)
			}
		}
		if len(names) <= 2 {
			s.activeDetail = strings.Join(names, ", ")
		} else {
			s.activeDetail = fmt.Sprintf("%s +%d more", strings.Join(names[:2], ", "), len(names)-2)
		}
	case rootStates != "":
		s.activeValue, s.activeDetail = rootStates, "JobSet root lifecycle; running Pods are not inferred."
	default:
		s.activeValue, s.activeDetail = "None", "No active batch work"
	}
	switch len(schedules) {
	case 0:
		s.scheduleValue = "None"
	case 1:
		s.scheduleValue, s.scheduleMono = schedules[0], true
		if latest != nil && latest.w.Batch.LastSuccessfulAt != "" {
			if t := appParseTime(latest.w.Batch.LastSuccessfulAt); !t.IsZero() {
				s.scheduleDetail = "last success " + ago(t)
			}
		}
	default:
		s.scheduleValue = fmt.Sprintf("%d schedules", len(schedules))
	}
	return s
}

func (a *App) appFacts(c *ui.Context, p *palette, r *appRow, e appEntry, ws []appWorkload, acts []appBatchActivity, pureBatch bool, code *appCodeEnv) {
	h := a.appReadableHistory(r)
	stats := appBatchStatsOf(acts)
	runtimeHealth := appHealthOf(orDefault(r.RuntimeHealth, func() string {
		var hs []string
		for _, w := range ws {
			hs = append(hs, w.Health)
		}
		return worstAppHealth(hs...)
	}()))
	ui.Row(c).GapX(12).GapY(12).Wrap().AlignItems(ui.Stretch).Children(func() {
		cell := func(key string, body func()) {
			ui.Row(c.Key(key)).Grow(1).Basis(220).MinWidth(200).AlignItems(ui.Stretch).Children(body)
		}
		cell("runtime", func() {
			value, detail := appHealthLabels[runtimeHealth], cond(e.desired > 0, fmt.Sprintf("%d/%d ready", e.ready, e.desired), "No desired replicas")
			if pureBatch {
				value, detail = batchRuntime(r).label, stats.activeDetail
			} else if s, ok := appRolloutSummary(r); ok {
				value = cond(runtimeHealth == "healthy" || runtimeHealth == "neutral", s.label, appHealthLabels[runtimeHealth]+" · "+s.label)
				detail = fmt.Sprintf("%d workload%s affected · %d/%d ready", s.count, cond(s.count == 1, "", "s"), e.ready, e.desired)
			}
			appFact(c, p, "Runtime", func() { appFactValue(c, p, value, false) }, detail, false)
		})
		if st := r.SourceStatus; st != nil && (st.Sync != "" || st.Health != "") {
			cell("delivery", func() {
				detail := ""
				if r.SourceRef != nil {
					detail = sourceObjectLabel(r.SourceRef)
				}
				appFact(c, p, "Delivery", func() { appDeliveryStatus(c, p, st) }, detail, false)
			})
		}
		if pureBatch {
			cell("resources", func() {
				appFact(c, p, "Batch resources", func() { appFactValue(c, p, fmt.Sprint(len(ws)), false) }, orDefault(appKindComposition(ws), "No workloads"), false)
			})
			cell("active", func() {
				appFact(c, p, "Active runs", func() { appFactValue(c, p, stats.activeValue, false) }, stats.activeDetail, false)
			})
			cell("retained", func() {
				appFact(c, p, "Retained runs", func() { appFactValue(c, p, stats.retainedValue, false) }, "Kubernetes-retained history", false)
			})
		} else {
			cell("workloads", func() {
				var parts []string
				for _, k := range e.composition {
					parts = append(parts, fmt.Sprintf("%d %s", k.n, k.kind))
				}
				appFact(c, p, "Workloads", func() { appFactValue(c, p, fmt.Sprint(len(ws)), false) }, orDefault(strings.Join(parts, " / "), "No workloads"), false)
			})
			value := r.AppVersion
			if value == "" {
				value = cond(len(e.versions) == 0, "Unknown", appVersionList(e.versions))
			}
			if r.AppVersion != "" || len(e.versions) == 0 || appShowTagsAsVersion(e.versions, code) {
				cell("version", func() { appFact(c, p, "Version", func() { appFactValue(c, p, value, false) }, "", false) })
			}
		}
		if h != nil && h.Summary != nil && h.Summary.State == "change" {
			s := h.Summary
			cell("change", func() {
				ui.Column(c).Gap(4).Padding(12, 16).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Grow(1).Basis(0).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "LATEST CHANGE").FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3).Grow(1)
						hb := ui.ButtonBase(c.Key("history")).Label("History").Cursor(ui.CursorPointer)
						hb.Children(func() { ui.Text(c, "History").FontSize(12).FontWeight(500).TextColor(p.AccentText) })
						if hb.Clicked() {
							a.selectAppTab(r, "timeline")
						}
					})
					appFactValue(c, p, s.Title, false)
					if s.Detail != "" {
						ui.Text(c, s.Detail).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(s.Detail)
					}
					if r.SourceRef == nil && h.SourceRef != nil {
						a.appSourceLink(c.Key("src"), p, h.SourceRef)
					}
				})
			})
		}
	})
}

// appKindComposition is workloadKindComposition: the most common kind first.
func appKindComposition(ws []appWorkload) string {
	counts := map[string]int{}
	for _, w := range ws {
		if w.Kind != "" {
			counts[w.Kind]++
		}
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	slices.SortFunc(kinds, func(x, y string) int { return cmp.Or(counts[y]-counts[x], strings.Compare(x, y)) })
	var parts []string
	for _, k := range kinds {
		parts = append(parts, plural(counts[k], k, k+"s"))
	}
	return strings.Join(parts, " / ")
}

// appDeliveryStatus is SourceDeliveryStatus: sync and health, each with its dot.
func appDeliveryStatus(c *ui.Context, p *palette, st *appSourceStatus) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
		first := true
		for _, x := range []struct{ label, health string }{{st.Sync, appSyncHealth(st.Sync)}, {st.Health, appReportedHealth(st.Health)}} {
			if x.label == "" {
				continue
			}
			if !first {
				ui.Text(c, "·").FontSize(14).TextColor(p.Text3)
			}
			first = false
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(appHealthColor(p, x.health))
				ui.Text(c, x.label).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine()
			})
		}
	})
}

// appPanel is the web UI's ApplicationPanel.
func appPanel(c *ui.Context, p *palette, title string, body func()) ui.Element {
	return ui.Column(c).Padding(16).Gap(12).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		if title != "" {
			ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
		}
		body()
	})
}

func appBatchOverview(c *ui.Context, p *palette, acts []appBatchActivity) {
	s := appBatchStatsOf(acts)
	appPanel(c, p, "Batch activity", func() {
		ui.Row(c).GapX(16).GapY(12).Wrap().Children(func() {
			bare := func(label, value, detail string, mono bool) {
				ui.Column(c.Key(label)).Gap(4).Grow(1).Basis(160).MinWidth(0).Children(func() {
					ui.Text(c, strings.ToUpper(label)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
					appFactValue(c, p, value, mono)
					if detail != "" {
						ui.Text(c, detail).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(detail)
					}
				})
			}
			bare("Latest run", s.latestValue, s.latestDetail, false)
			bare("Retained runs", s.retainedValue, "Kubernetes-retained history", false)
			bare("Active work", s.activeValue, s.activeDetail, false)
			bare("Schedules", s.scheduleValue, s.scheduleDetail, s.scheduleMono)
		})
	})
}

func (a *App) appEntrypoints(c *ui.Context, p *palette, rel *appRelationships) {
	external := len(rel.IngressRefs)+len(rel.RouteRefs) > 0
	appPanel(c, p, "Entrypoints", func() {
		ui.Column(c).Gap(4).Children(func() {
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, cond(external, "External entrypoints configured", "Internal services configured")).FontSize(14).FontWeight(600).TextColor(p.Text)
				appChip(c, p, cond(external, "External", "Internal"), cond(external, p.Info, p.Text3))
			})
			ui.Text(c, cond(external, "Traffic can enter this application through ingress or route resources.",
				"Services target this application, but no ingress or route was detected.")).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		})
		ui.Row(c).Gap(12).Children(func() {
			for _, f := range []struct {
				label string
				n     int
			}{{"Services", len(rel.ServiceRefs)}, {"Ingresses", len(rel.IngressRefs)}, {"Routes", len(rel.RouteRefs)}} {
				ui.Column(c.Key("ep-" + f.label)).Gap(4).Grow(1).Basis(0).Children(func() {
					ui.Text(c, strings.ToUpper(f.label)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
					ui.Text(c, fmt.Sprint(f.n)).FontSize(14).FontWeight(600).TextColor(p.Text)
				})
			}
		})
		ui.Column(c).Gap(12).PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			a.appRefGroup(c.Key("svc"), p, "Services", rel.ServiceRefs, 0, false)
			a.appRefGroup(c.Key("ing"), p, "Ingresses", rel.IngressRefs, 0, false)
			a.appRefGroup(c.Key("route"), p, "Routes", rel.RouteRefs, 0, false)
		})
	})
}

var appRefPrefix = map[string]string{"Service": "svc", "Ingress": "ing", "HTTPRoute": "httproute", "GRPCRoute": "grpcroute", "ConfigMap": "cm", "Secret": "secret",
	"HorizontalPodAutoscaler": "hpa", "PodDisruptionBudget": "pdb", "NetworkPolicy": "netpol", "PersistentVolumeClaim": "pvc", "ScaledObject": "scaledobject"}

// appRefGroup is ApplicationRelatedNameGroup: up to twelve refs, then a count.
func (a *App) appRefGroup(c *ui.Context, p *palette, label string, refs []appResourceRef, total int, hideLabel bool) {
	if len(refs) == 0 {
		return
	}
	count := max(total, len(refs))
	shown := refs[:min(12, len(refs))]
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		if !hideLabel {
			ui.Text(c, label+cond(count > 1, fmt.Sprintf(" (%d)", count), "")).FontSize(12).FontWeight(500).TextColor(p.Text3)
		}
		ui.Row(c).GapX(6).GapY(6).Wrap().Children(func() {
			for i, r := range shown {
				a.appRefChip(c.Key(fmt.Sprint("ref", i)), p, r)
			}
			if more := count - len(shown); more > 0 {
				appChip(c, p, fmt.Sprintf("+%d more", more), p.Text3)
			}
		})
	})
}

func (a *App) appRefChip(c *ui.Context, p *palette, r appResourceRef) {
	prefix := appRefPrefix[r.Kind]
	if prefix == "" {
		prefix = strings.ToLower(r.Kind)
	}
	b := ui.ButtonBase(c).Label(r.Kind+" "+r.Name).Row().Gap(4).Padding(2, 6).Radius(4).AlignItems(ui.Center).Border(1, p.Border).
		Background(p.Base).Cursor(ui.CursorPointer).MinWidth(0).Tooltip(r.Kind + " " + cond(r.Namespace != "", r.Namespace+"/", "") + r.Name)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, kindIcon(r.Kind, r.Group)).FontSize(12).TextColor(p.Text3).Shrink(0)
		ui.Text(c, prefix).FontSize(11).TextColor(p.Text3).Shrink(0)
		ui.Text(c, r.Name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0)
	})
	if b.Clicked() {
		a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	}
}

func (a *App) appDependencies(c *ui.Context, p *palette, rel *appRelationships) {
	groups := []struct {
		label, detail string
		refs          []appResourceRef
		total         int
	}{
		{"Configuration", "ConfigMaps and Secrets referenced by app workloads.", rel.ConfigRefs, rel.Configs},
		{"Autoscaling", "Autoscalers controlling app workloads.", rel.ScalerRefs, rel.Scalers},
		{"Storage", "PersistentVolumeClaims mounted by app workloads.", rel.StorageRefs, rel.Storage},
		{"Availability policy", "PodDisruptionBudgets protecting app workloads.", rel.PDBRefs, rel.PDBs},
		{"Network policy", "Network policies selecting app workloads.", rel.NetworkPolicyRefs, rel.NetworkPolicies},
	}
	appPanel(c, p, "Dependencies", func() {
		shown := 0
		for _, g := range groups {
			if len(g.refs) == 0 {
				continue
			}
			count := max(g.total, len(g.refs))
			ui.Column(c.Key("dep-"+g.label)).Gap(4).MinWidth(0).PaddingTop(cond[float32](shown > 0, 12, 0)).
				BorderWidth(cond[float32](shown > 0, 1, 0), 0, 0, 0).BorderColor(p.Border).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, g.label).FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1).MinWidth(0)
					appChip(c, p, plural(count, "resource", "resources"), p.Text3)
				})
				ui.Text(c, g.detail).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				ui.Box(c).MarginTop(4).Children(func() { a.appRefGroup(c, p, g.label, g.refs, count, true) })
			})
			shown++
		}
	})
}

func (a *App) appProvenance(c *ui.Context, p *palette, r *appRow) {
	switch {
	case r.SourceRef != nil:
		s := r.SourceRef
		appPanel(c, p, "Deployment source", func() {
			ui.Column(c).Gap(4).MinWidth(0).Children(func() {
				ui.Text(c, strings.ToUpper(sourceObjectLabel(s))).FontSize(12).FontWeight(600).TextColor(p.Text3)
				ui.Text(c, s.Namespace+"/"+s.Name).Font(fontMono).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0).Tooltip(s.Namespace + "/" + s.Name)
			})
			if st := r.SourceStatus; st != nil {
				appDeliveryStatus(c, p, st)
			}
			a.appSourceLink(c.Key("open-source"), p, s)
		})
	case r.SourceConflict:
		appPanel(c, p, "Deployment source", func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
				ui.Text(c, "Multiple deployment sources detected").FontSize(14).FontWeight(600).TextColor(p.Text).Wrap().MinWidth(0)
			})
			ui.Text(c, "Workloads in this application do not share one deployment manager.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		})
	default:
		appPanel(c, p, "Application identity", func() {
			id := r.Identity
			inferred := id != nil && id.Confidence == "medium"
			label := ""
			if id != nil && id.Source != "" {
				label = appSourceLabel(id.Source)
			}
			title := "Grouped from Kubernetes ownership"
			switch {
			case label != "" && inferred:
				title = "Inferred application boundary"
			case label != "":
				title = "Identified by " + label
			case id == nil && r.Tier > 0:
				title = "Grouped by " + appSourceLabels[appSourceOf(r.Tier)] + " metadata"
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if inferred {
					ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning).Shrink(0)
				}
				ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Wrap().MinWidth(0)
			})
			if inferred && label != "" {
				ui.Text(c, "Matched using "+label+".").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
			}
			if id != nil && id.Evidence != "" {
				ui.Text(c, id.Evidence).Font(fontMono).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(id.Evidence)
			}
		})
	}
}

// appWorkloads is WorkloadsMatrix.
func (a *App) appWorkloads(c *ui.Context, p *palette, ws []appWorkload, code *appCodeEnv) {
	if len(ws) == 0 {
		ui.Text(c, "No inspectable workloads.").FontSize(14).TextColor(p.Text3).Padding(8, 0)
		return
	}
	showCode := code != nil && len(code.commits) > 0
	// When every tag is its workload's commit, Version would repeat Code.
	showVersion := !showCode || slices.ContainsFunc(ws, func(w appWorkload) bool {
		tag := orDefault(w.Version, w.AppVersion)
		var commits []appCommit
		if cw := appCodeOf(code, w); cw != nil {
			for _, ct := range cw.containers {
				commits = append(commits, ct.commits...)
			}
		}
		return tag != "" && !appTagIsCommit(tag, commits)
	})
	weights := []float32{30, 13, 11, 13, 14, 12, 17}
	head := []string{"Workload", "Kind", "Class", "Status", "Runtime", "Version", "Code"}
	shown := func(i int) bool { return (i != 5 || showVersion) && (i != 6 || showCode) }
	cell := func(i int, body func()) {
		if !shown(i) {
			return
		}
		ui.Row(c.Key(fmt.Sprint("c", i))).Padding(0, 8).AlignItems(ui.Center).MinWidth(0).Grow(weights[i]).Basis(0).Children(body)
	}
	box := ui.ScrollHorizontal(c.Key("matrix")).MinWidth(0)
	// The scroll box measures its content, so the table takes the box's last
	// width to fill the card and scrolls only below 640.
	last := box.LayoutBounds().W
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != last {
			c.Invalidate()
		}
	})
	box.Children(func() {
		ui.Column(c).Shrink(0).Width(max(cond[float32](showCode, 680, 640), last)).Children(func() {
			ui.Row(c).PaddingY(8).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				for i, h := range head {
					cell(i, func() {
						ui.Text(c, strings.ToUpper(h)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
					})
				}
			})
			for i, w := range ws {
				label, health := appWorkloadStatus(w)
				reason := w.Reason
				if reason == "Completed" && w.Kind != "Job" {
					reason = ""
				}
				ui.Row(c.Key(fmt.Sprint("w", i))).PaddingY(8).AlignItems(ui.Center).BorderWidth(0, 0, cond[float32](i < len(ws)-1, 1, 0), 0).BorderColor(p.Border).Children(func() {
					cell(0, func() {
						ui.Column(c).Gap(2).MinWidth(0).AlignItems(ui.Start).Children(func() {
							b := ui.ButtonBase(c.Key("open")).Label(w.Name).MinWidth(0).Cursor(ui.CursorPointer)
							b.Children(func() {
								t := ui.Text(c, w.Name).FontSize(14).FontWeight(500).TextColor(cond(b.Hovered(), p.AccentText, p.Text)).SingleLine().Tooltip(w.Name)
								if b.Hovered() {
									t.Underline()
								}
							})
							if b.Clicked() {
								a.openAppWorkload(w)
							}
							if reason != "" {
								ui.Text(c, reason).FontSize(12).TextColor(p.Text3).SingleLine()
							}
						})
					})
					cell(1, func() { ui.Text(c, w.Kind).FontSize(14).TextColor(p.Text2).SingleLine() })
					cell(2, func() { ui.Text(c, appClassOf(w.WorkloadClass)).FontSize(14).TextColor(p.Text2).SingleLine() })
					cell(3, func() { statusDotLabel(c, p, label, health) })
					cell(4, func() { ui.Text(c, appWorkloadRuntimeDetail(w)).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0) })
					cell(5, func() {
						v := orDefault(w.Version, orDefault(w.AppVersion, "-"))
						ui.Text(c, v).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().Tooltip(v)
					})
					cell(6, func() { a.appWorkloadCommits(c, p, appCodeOf(code, w)) })
				})
			}
		})
	})
}

// appWorkloadStatus is workloadRuntimeStatus.
func appWorkloadStatus(w appWorkload) (string, string) {
	if w.Rollout != nil && (w.Rollout.Active || w.Rollout.Phase == "stalled") {
		return w.Rollout.Label, rolloutDisplayHealth(w.Rollout, w.Health)
	}
	if appJobSet(w) {
		rt := jobSetRuntime(w)
		return rt.label, rt.health
	}
	b := w.Batch
	switch {
	case b == nil:
		h := appHealthOf(w.Health)
		return appHealthLabels[h], h
	case b.ActiveRuns > 0 || b.LatestRunPhase == "Running":
		return "Running", "neutral"
	case b.LatestRunPhase == "Failed" || b.LatestRunPhase == "Error":
		return "Failed", "unhealthy"
	case b.LatestRunPhase == "Succeeded":
		return "Succeeded", "healthy"
	case b.Suspended:
		return "Suspended", "neutral"
	}
	return "Idle", "neutral"
}

// appWorkloadRuntimeDetail is workloadRuntimeDetail.
func appWorkloadRuntimeDetail(w appWorkload) string {
	if w.Rollout != nil && (w.Rollout.Active || w.Rollout.Phase == "stalled") {
		return orDefault(w.Rollout.Detail, fmt.Sprintf("%d/%d ready", w.Ready, w.Desired))
	}
	if appJobSet(w) {
		phase := "Unknown"
		if w.Batch != nil {
			phase = orDefault(w.Batch.LatestRunPhase, phase)
			if w.Batch.Message != "" {
				return w.Batch.Message
			}
		}
		return "Root lifecycle: " + phase
	}
	b := w.Batch
	if b == nil {
		return fmt.Sprintf("%d/%d ready", w.Ready, w.Desired)
	}
	if b.ActiveRuns > 0 {
		return plural(b.ActiveRuns, "active run", "active runs")
	}
	if b.LatestRunName != "" {
		s := appMidTruncate(b.LatestRunName, 28)
		for _, at := range []string{b.LatestStartedAt, b.LatestFinishedAt, b.LastScheduledAt} {
			if at != "" {
				if t := appParseTime(at); !t.IsZero() {
					s += " · " + ago(t)
				}
				break
			}
		}
		return s
	}
	if b.Schedule != "" {
		return "Schedule " + b.Schedule
	}
	return "No retained runs"
}
