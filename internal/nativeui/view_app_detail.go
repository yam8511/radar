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
)

// applicationDetail is the web UI's ApplicationDetail: the header with its
// scope and verdict, the context strip, then the application's views.
func (a *App) applicationDetail(c *ui.Context, tk *theme.Tokens, r *appRow) {
	v := a.apps
	p := a.pal()
	e := newAppEntry(r, appDiscoveredEnvs(v.data.Applications))
	ws := appSortedWorkloads(r)
	envs, notCompared := a.appCodeEnvs(r)
	viewed := appViewedCode(envs, r.Key)
	a.apps.code.envs, a.apps.code.notCompared = envs, notCompared
	scoped := a.appScopeWorkload()
	if scoped == nil && a.detail == nil {
		a.apps.scope = ""
	}
	if scoped == nil && len(ws) == 1 && a.detail == nil {
		// A single-workload application has no application scope: it is the
		// workload, inside the application.
		a.appSelectWorkload(ws[0])
		scoped = a.appScopeWorkload()
	}
	overall := e.health
	tone := appHealthColor(p, overall)
	verdict := appHealthLabels[overall]
	rt := batchRuntime(r)
	if e.class == "job" && overall == rt.health {
		verdict = rt.label
	}
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Shrink(0).Padding(12, 24).GapX(12).GapY(8).Wrap().AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			back := ui.ButtonBase(c.Key("apps-back")).Label("Applications").Row().Gap(6).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
			back.Children(func() {
				ui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(cond(back.Hovered(), p.Text, p.Text3))
				ui.Text(c, "Applications").FontSize(12).TextColor(cond(back.Hovered(), p.Text, p.Text3))
			})
			if back.Clicked() {
				a.appLeaveScope()
				v.open = ""
			}
			ui.Box(c).Size(1, 24).Background(p.Border).Shrink(0)
			ui.Box(c).Size(32, 32).Radius(6).Center().Shrink(0).Border(1, tone.Alpha(0.35)).Background(tone.Alpha(0.1)).Children(func() {
				ui.Icon(c, lucide.Boxes()).FontSize(16).TextColor(tone)
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(200).Children(func() {
				ui.Text(c, r.Name).FontSize(22).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0).Shrink(1).Tooltip(r.Name)
				if len(ws) > 0 && !(len(ws) == 1 && scoped != nil) {
					ui.Text(c, "/").FontSize(18).TextColor(p.Text3).Shrink(0)
					a.appScopeSelector(c, p, ws, scoped)
				}
			})
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Justify(ui.End).Children(func() {
				ui.Row(c).Gap(8).Padding(4, 10).Radius(6).AlignItems(ui.Center).MinWidth(0).Border(1, tone.Alpha(0.4)).Background(tone.Alpha(0.1)).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(tone).Shrink(0)
					ui.Text(c, verdict).FontSize(14).FontWeight(600).TextColor(tone).SingleLine().MinWidth(0).Tooltip(verdict)
				})
				if w, n, ok := appRestartWarning(ws); ok {
					label := fmt.Sprintf("Pod warning: %s · %s", orDefault(w.Reason, "Restarts"), plural(n, "restart", "restarts"))
					ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.Warning).Padding(4, 8).Radius(6).Border(1, p.Warning.Alpha(0.35)).
						Background(p.Warning.Alpha(0.12)).SingleLine().Tooltip(w.Kind + "/" + w.Name + " · " + plural(n, "restart", "restarts"))
				}
				if r.VersionSkew && len(e.versions) > 1 {
					el := ui.Text(c, fmt.Sprintf("%d versions", len(e.versions))).Font(fontMono).FontSize(12).TextColor(p.Warning).Padding(4, 8).Radius(6).
						Border(1, p.Warning.Alpha(0.35)).Background(p.Warning.Alpha(0.12))
					if tip := appVersionTip(ws); tip != "" {
						el.Tooltip(tip)
					}
				}
			})
		})
		a.appContextStrip(c, p, r, e, viewed, cond(len(ws) == 1, scoped, nil))
		if scoped != nil {
			a.appEmbeddedPage(c, tk)
			return
		}
		a.appViews(c, tk, p, r, e)
	})
}

// appSortedWorkloads keeps the rows in one order whatever order the server
// sends them in.
func appSortedWorkloads(r *appRow) []appWorkload {
	ws := slices.Clone(r.Workloads)
	slices.SortStableFunc(ws, func(x, y appWorkload) int {
		if c := strings.Compare(x.Name, y.Name); c != 0 {
			return c
		}
		if c := strings.Compare(x.Kind, y.Kind); c != 0 {
			return c
		}
		return strings.Compare(x.Namespace, y.Namespace)
	})
	return ws
}

// appRestartWarning is restartWarning: the workload with the most restarts.
func appRestartWarning(ws []appWorkload) (appWorkload, int, bool) {
	var worst appWorkload
	n := 0
	for _, w := range ws {
		if w.Restarts > 0 && w.Restarts > n {
			worst, n = w, w.Restarts
		}
	}
	return worst, n, n > 0
}

// openAppWorkload shows one of the application's workloads inside it.
func (a *App) openAppWorkload(w appWorkload) { a.appSelectWorkload(w) }

// appScopeSelector is ApplicationScopeSelector: the application, or one of
// its workloads.
func (a *App) appScopeSelector(c *ui.Context, p *palette, ws []appWorkload, sel *appWorkload) {
	v := a.apps
	label, icon := "Application", lucide.Boxes()
	if sel != nil {
		label, icon = sel.Name, kindIcon(sel.Kind, sel.Group)
	}
	if len(ws) <= 1 {
		ui.Row(c).Gap(6).Padding(4, 10).Radius(6).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).Children(func() {
			ui.Icon(c, icon).FontSize(14).TextColor(p.Text)
			ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(p.Text)
		})
		return
	}
	b := ui.ButtonBase(c.Key("app-scope")).Label(label).Row().Gap(6).Padding(4, 10).Radius(6).AlignItems(ui.Center).MinWidth(0).
		Border(1, p.Border).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(p.Text)
		ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0).Shrink(1)
		if sel != nil {
			ui.Text(c, sel.Kind).FontSize(10).TextColor(p.Text3).Padding(0, 4).Radius(3).Background(p.Hover).Shrink(0)
		}
		ui.Icon(c, cond(v.scopeOpen, lucide.ChevronUp(), lucide.ChevronDown())).FontSize(14).TextColor(p.Text3)
	})
	if b.Clicked() {
		v.scopeOpen = !v.scopeOpen
	}
	if !v.scopeOpen {
		return
	}
	ui.PopoverBase(c.Key("app-scope-menu"), b, &v.scopeOpen, func(panel ui.Element) {
		popupPanel(panel, p, 448, "Application scope").Children(func() {
			ui.Column(c).Padding(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				if appScopeOption(c.Key("scope-app"), p, lucide.Boxes(), "Application", "App scope", sel == nil) {
					v.scopeOpen = false
					a.appLeaveScope()
				}
			})
			ui.Row(c).Padding(8, 12, 4, 12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "WORKLOADS").FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3).Grow(1)
				ui.Text(c, fmt.Sprint(len(ws))).FontSize(10).TextColor(p.Text3)
			})
			if len(ws) > 8 {
				ui.Box(c.Key("scope-filter")).Padding(4, 8).Children(func() {
					field.SearchBar(c, &v.scopeQuery, field.SearchBarProps{Placeholder: "Filter workloads..."})
				})
			}
			q := strings.ToLower(strings.TrimSpace(v.scopeQuery))
			var shown []appWorkload
			for _, w := range ws {
				if q == "" || strings.Contains(strings.ToLower(w.Kind+" "+w.Namespace+" "+w.Name), q) {
					shown = append(shown, w)
				}
			}
			ui.Scroll(c.Key("scope-list")).MaxHeight(320).Children(func() {
				ui.Column(c).Padding(4).Children(func() {
					if len(shown) == 0 {
						ui.Text(c, "No workloads match.").FontSize(12).TextColor(p.Text3).Padding(8)
						return
					}
					for _, w := range shown {
						sub := fmt.Sprintf("%s · %d/%d ready", w.Kind, w.Ready, w.Desired) + cond(w.Reason != "", " · "+w.Reason, "")
						if appScopeOption(c.Key("scope-"+w.Kind+"/"+w.Namespace+"/"+w.Name), p, kindIcon(w.Kind, w.Group), w.Name, sub, sel != nil && appWorkloadScopeKey(*sel) == appWorkloadScopeKey(w)) {
							v.scopeOpen = false
							a.openAppWorkload(w)
						}
					}
				})
			})
		})
	})
}

func appScopeOption(c *ui.Context, p *palette, icon *ui.SVG, title, subtitle string, active bool) bool {
	b := ui.ButtonBase(c).Label(title).Row().FillWidth().Gap(10).Padding(6, 8).Radius(4).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
	switch {
	case active:
		b.Background(p.SelectionStrong)
	case b.Hovered():
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(p.Text2).Shrink(0)
		ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine()
			ui.Text(c, subtitle).FontSize(11).TextColor(p.Text3).SingleLine()
		})
	})
	return b.Clicked()
}

func appContextFact(c *ui.Context, p *palette, label string, body func()) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, strings.ToUpper(label)).FontSize(10).LetterSpacing(0.4).TextColor(p.Text3).Shrink(0)
		body()
	})
}

func (a *App) appContextStrip(c *ui.Context, p *palette, r *appRow, e appEntry, code *appCodeEnv, single *appWorkload) {
	v := a.apps
	ui.Row(c).Shrink(0).Padding(8, 24).GapX(20).GapY(8).AlignItems(ui.Center).Wrap().BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			appProvenanceBadge(c, p, r)
			appCategoryChip(c, p, r)
			appClassBadge(c, p, e.class, e.composition)
			if e.class != "job" {
				if s, ok := appBatchSignalOf(r); ok {
					appChip(c, p, s.label, appChipTone(p, s.tone)).Tooltip(s.detail)
				}
			}
		})
		if single != nil && single.Name != r.Name {
			appContextFact(c, p, "Workload", func() {
				ui.Text(c, single.Kind+"/"+single.Name).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine()
			})
		}
		if insts := appIdentityInstances(r, v.data.Applications); len(insts) > 1 {
			appContextFact(c, p, "Environment", func() { a.appEnvSwitcher(c, p, r, insts) })
		} else if e.env != "" {
			appContextFact(c, p, "Environment", func() {
				if e.envInferred {
					ui.Text(c, "~"+e.env).FontSize(12).Italic().TextColor(p.Text2).
						Tooltip(fmt.Sprintf("Inferred from namespace %q — confirm with an environment label.", orDefault(e.namespace, e.env)))
				} else {
					ui.Text(c, e.env).FontSize(12).TextColor(p.Text2)
				}
			})
		}
		switch {
		case e.namespace != "":
			appContextFact(c, p, "Namespace", func() { ui.Text(c, e.namespace).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine() })
		case len(e.namespaces) > 1:
			appContextFact(c, p, "Namespaces", func() {
				ui.Text(c, fmt.Sprintf("%d namespaces", len(e.namespaces))).FontSize(12).TextColor(p.Text2).Tooltip(strings.Join(e.namespaces, ", "))
			})
		}
		switch {
		case e.class == "job":
			appContextFact(c, p, "Runtime", func() { ui.Text(c, batchRuntime(r).label).FontSize(12).TextColor(p.Text2) })
		case e.desired > 0:
			appContextFact(c, p, "Ready", func() { readyBar(c, p, e.ready, e.desired, 64) })
		}
		if e.class != "job" {
			if s, ok := appRolloutSummary(r); ok {
				appContextFact(c, p, "Runtime", func() { statusDotLabel(c, p, s.label, s.health).Tooltip(appRolloutTip(s)) })
			}
		}
		if r.AppVersion != "" || appShowTagsAsVersion(e.versions, code) {
			appContextFact(c, p, "Version", func() { appVersionCell(c, p, r, true) })
		}
		if code != nil && code.status != "loading" && len(code.commits) > 0 {
			appContextFact(c, p, "Code", func() { a.appCodeFact(c, p, code) })
		}
	})
}

// appEnvSwitcher is EnvSwitcher: the instances side by side, or a menu of
// them past four environments.
func (a *App) appEnvSwitcher(c *ui.Context, p *palette, r *appRow, insts []appInstance) {
	v := a.apps
	envCounts := map[string]int{}
	for _, in := range insts {
		envCounts[in.env]++
	}
	collapsed := appCollapseInstances(insts, r.Key)
	var cells []appGroupCell
	for _, in := range collapsed {
		cells = append(cells, appGroupCell{env: in.env, version: in.version})
	}
	lag := appGroupLag(cells)
	var members []appEntry
	for i := range v.data.Applications {
		if row := &v.data.Applications[i]; row.Identity != nil && r.Identity != nil && row.Identity.Key == r.Identity.Key {
			members = append(members, appEntry{row: row})
		}
	}
	tip := func(in appInstance) string {
		s := in.name + cond(in.version != "", " · "+in.version, "")
		if code := appViewedCode(v.code.envs, in.key); code != nil && code.appKey == in.key {
			if l := appEnvCommitLabel(code); l != "" && l != "—" {
				s += "\nCode " + l
				if len(code.commits) == 1 {
					if repo := appRepoDisplayName(code.commits[0].repository); repo != "" {
						s += " · " + repo
					}
				}
			}
		}
		for _, m := range members {
			if m.row.Key == in.key && m.row.Identity.Evidence != "" {
				s += "\n" + m.row.Identity.Evidence
			}
		}
		return s
	}
	extras := func() {
		if slices.ContainsFunc(members, func(m appEntry) bool { return m.row.Identity.Evidence != "" }) {
			ui.Box(c).Padding(1, 4).Radius(3).Background(p.Hover).Border(1, p.Border).Shrink(0).Tooltip(appIdentityTip("", members)).Children(func() {
				ui.Icon(c, lucide.Layers()).FontSize(12).TextColor(p.Text3)
			})
		}
		if lag != "" {
			appChip(c, p, lag, p.Warning)
		}
	}
	pick := func(in appInstance) {
		if in.key != r.Key {
			a.switchAppInstance(in.key)
		}
	}
	if len(collapsed) <= 4 {
		ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
			for _, in := range insts {
				active := in.key == r.Key
				b := ui.ButtonBase(c.Key("env-"+in.key)).Label(in.env).Row().Gap(4).Padding(2, 6).Radius(6).AlignItems(ui.Center).
					Border(1, cond(active, p.Accent, p.Border)).Background(cond(active, p.SelectionStrong, p.Surface)).Tooltip(tip(in)).AccessSelected(active)
				if !active {
					b.Cursor(ui.CursorPointer)
					if b.Hovered() {
						b.Background(p.Hover)
					}
				}
				b.Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(appHealthColor(p, in.health))
					ui.Text(c, in.env).FontSize(12).FontWeight(cond(active, 500, 400)).TextColor(p.Text)
					if envCounts[in.env] > 1 {
						ui.Text(c, in.name).FontSize(12).TextColor(p.Text3).SingleLine().MaxWidth(128)
					}
				})
				if b.Clicked() {
					pick(in)
				}
			}
			extras()
		})
		return
	}
	var active *appInstance
	for i := range collapsed {
		if collapsed[i].key == r.Key {
			active = &collapsed[i]
		}
	}
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("env-menu")).Label("Environments").Row().Gap(6).Padding(2, 8).Radius(6).AlignItems(ui.Center).
			Border(1, p.Border).Background(p.Surface).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() {
			if active != nil {
				ui.Box(c).Size(6, 6).Radius(3).Background(appHealthColor(p, active.health))
			}
			label := "—"
			if active != nil {
				label = active.env
			}
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text)
			ui.Text(c, fmt.Sprintf("· %d environments", len(collapsed))).FontSize(12).TextColor(p.Text3)
			ui.Icon(c, cond(v.envOpen, lucide.ChevronUp(), lucide.ChevronDown())).FontSize(12).TextColor(p.Text3)
		})
		if b.Clicked() {
			v.envOpen = !v.envOpen
		}
		extras()
		if !v.envOpen {
			return
		}
		ui.PopoverBase(c.Key("env-menu-panel"), b, &v.envOpen, func(panel ui.Element) {
			popupPanel(panel, p, 320, "Environments").Children(func() {
				ui.Scroll(c.Key("env-list")).MaxHeight(320).Children(func() {
					ui.Column(c).Padding(4).Children(func() {
						for _, in := range insts {
							on := in.key == r.Key
							row := ui.ButtonBase(c.Key("envi-"+in.key)).Label(in.env).Row().FillWidth().Gap(8).Padding(6, 8).Radius(4).AlignItems(ui.Center).
								Justify(ui.Start).Cursor(ui.CursorPointer).Tooltip(tip(in))
							switch {
							case on:
								row.Background(p.SelectionStrong)
							case row.Hovered():
								row.Background(p.Hover)
							}
							row.Children(func() {
								ui.Box(c).Size(6, 6).Radius(3).Background(appHealthColor(p, in.health)).Shrink(0)
								ui.Text(c, in.env).FontSize(12).FontWeight(500).TextColor(p.Text).Width(96).Shrink(0).SingleLine()
								ui.Text(c, in.name).FontSize(12).TextColor(p.Text2).Grow(1).MinWidth(0).SingleLine()
								if in.version != "" {
									ui.Text(c, appMidTruncate(in.version, 18)).Font(fontMono).FontSize(10).TextColor(p.Text3).Shrink(0)
								}
							})
							if row.Clicked() {
								v.envOpen = false
								pick(in)
							}
						}
					})
				})
			})
		})
	})
}

// appCollapseInstances is collapseIdentityInstances: one entry per
// environment, the newest version and the worst health of its instances.
func appCollapseInstances(insts []appInstance, activeKey string) []appInstance {
	var order []string
	byEnv := map[string][]appInstance{}
	for _, in := range insts {
		if _, ok := byEnv[in.env]; !ok {
			order = append(order, in.env)
		}
		byEnv[in.env] = append(byEnv[in.env], in)
	}
	var out []appInstance
	for _, env := range order {
		group := byEnv[env]
		newest := group[0]
		for _, in := range group[1:] {
			if appNewerDefined(in.version, newest.version) {
				newest = in
			}
		}
		display := newest
		var hs []string
		for _, in := range group {
			hs = append(hs, in.health)
			if in.key == activeKey {
				display = in
			}
		}
		display.health = worstAppHealth(hs...)
		display.version = newest.version
		out = append(out, display)
	}
	return out
}

func appNewerDefined(a, b string) bool {
	switch {
	case a == "":
		return false
	case b == "":
		return true
	}
	return appNewer(a, b)
}

// switchAppInstance opens a sibling environment on the same view.
func (a *App) switchAppInstance(key string) {
	v := a.apps
	tab := v.tab
	var tokens map[string]bool
	if r := v.openRow(); r != nil {
		tokens = appGroupEnvTokens(appIdentityInstances(r, v.data.Applications))
	}
	if from := a.appScopeWorkload(); from != nil {
		w := *from
		a.appLeaveScope()
		a.openApplication(key)
		a.appCarryScope(&w, v.openRow(), tokens)
		return
	}
	a.openApplication(key)
	if v.open == key && tab != "overview" {
		if r := v.openRow(); r != nil {
			a.selectAppTab(r, tab)
		}
	}
}

type appView struct{ id, label string }

// appViews are the tabs and the open view.
func (a *App) appViews(c *ui.Context, tk *theme.Tokens, p *palette, r *appRow, e appEntry) {
	v := a.apps
	views := []appView{{"overview", "Overview"}}
	if a.appDeliverySource(r) != nil && (len(appDeliveryRecords(a.appReadableHistory(r))) > 0 || v.tab == "deploys") {
		views = append(views, appView{"deploys", "Deploys"})
	}
	views = append(views, appView{"topology", "Topology"}, appView{"timeline", "Timeline"})
	if len(appCostRefs(r)) > 0 {
		views = append(views, appView{"cost", "Cost"})
	}
	tab := slices.IndexFunc(views, func(x appView) bool { return x.id == v.tab })
	if tab < 0 {
		tab, v.tab = 0, "overview"
	}
	tabs := make([]webTab, len(views))
	for i, x := range views {
		tabs[i] = webTab{label: x.label}
		if x.id == "cost" {
			tabs[i].icon = lucide.Coins
		}
	}
	ui.Box(c).Shrink(0).PaddingX(24).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		if a.webTabs(c, tabs, &tab) {
			a.selectAppTab(r, views[tab].id)
		}
	})
	switch views[tab].id {
	case "topology":
		a.appTopologyView(c, p, r)
	default:
		ui.Scroll(c.Key("app-detail-scroll-" + views[tab].id)).TrackScroll(&v.detail).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Box(c).Padding(16, 24).Children(func() {
				switch views[tab].id {
				case "deploys":
					a.appDeploysView(c, p, r)
				case "timeline":
					a.appHistoryView(c, p, r)
				case "cost":
					a.appCostTab(c, tk, r)
				default:
					a.appOverview(c, tk, p, r, e)
				}
			})
		})
	}
}

// appReadableHistory is the application's history read, or nil while it
// isn't there or its read failed.
func (a *App) appReadableHistory(r *appRow) *appHistory {
	v := a.apps
	if v.history == nil || v.historyFor != r.Key {
		return nil
	}
	return v.history
}

// appDeliverySource is where the application's deliveries are recorded.
func (a *App) appDeliverySource(r *appRow) *appSourceRef {
	h := a.appReadableHistory(r)
	if h != nil && h.SourceRef == nil && len(h.PartialSources) > 0 {
		return nil
	}
	if h != nil && h.SourceRef != nil {
		return h.SourceRef
	}
	return r.SourceRef
}

func appLoadingNote(c *ui.Context, p *palette, text string) {
	ui.Column(c).Height(160).Center().Gap(10).Children(func() {
		feedback.Spin(c, feedback.SpinProps{}, nil)
		ui.Text(c, text).FontSize(13).TextColor(p.Text3)
	})
}
