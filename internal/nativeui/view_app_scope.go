package nativeui

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The application's workload scope: one of its workloads shown inside the
// application's frame, below its header and context strip, as the web UI's
// ApplicationDetail renders the host's WorkloadView.

func appScopeKey(kind, group, namespace, name string) string {
	return kind + "|" + appCanonicalGroup(kind, group) + "|" + namespace + "|" + name
}

func appWorkloadScopeKey(w appWorkload) string {
	return appScopeKey(w.Kind, w.Group, w.Namespace, w.Name)
}

// appScopeWorkload is the open application's workload shown in its frame,
// or nil in application scope.
func (a *App) appScopeWorkload() *appWorkload {
	v := a.apps
	d := a.detail
	if a.page != pageApplications || v.open == "" || v.scope == "" || d == nil || !d.full {
		return nil
	}
	if appScopeKey(d.item.Kind, d.item.Group, d.namespace, d.name) != v.scope {
		return nil
	}
	r := v.openRow()
	if r == nil {
		return nil
	}
	for i := range r.Workloads {
		if appWorkloadScopeKey(r.Workloads[i]) == v.scope {
			return &r.Workloads[i]
		}
	}
	return nil
}

// appEmbedsDetail is whether the open object's page is drawn inside the
// application rather than over the window.
func (a *App) appEmbedsDetail() bool { return a.appScopeWorkload() != nil }

// appSelectWorkload shows one of the application's workloads in its frame.
func (a *App) appSelectWorkload(w appWorkload) {
	v := a.apps
	v.scope = appWorkloadScopeKey(w)
	v.scopeOpen, v.hint = false, ""
	a.openRef(w.Kind, w.Group, w.Namespace, w.Name)
	if d := a.detail; d != nil && appScopeKey(d.item.Kind, d.item.Group, d.namespace, d.name) == v.scope {
		if !d.full {
			a.setFull(true)
		}
		// Choosing another workload of the application is not a step into it.
		a.trail = nil
	}
}

// appSelectWorkloadRef selects the workload a code reference names.
func (a *App) appSelectWorkloadRef(ref appCodeRef) {
	r := a.apps.openRow()
	if r == nil {
		return
	}
	key := appScopeKey(ref.kind, ref.group, ref.namespace, ref.name)
	for _, w := range r.Workloads {
		if appWorkloadScopeKey(w) == key {
			a.appSelectWorkload(w)
			return
		}
	}
}

// appLeaveScope returns to application scope.
func (a *App) appLeaveScope() {
	if a.appEmbedsDetail() {
		a.closeDetail()
	}
	a.apps.scope = ""
}

// appObjectBack is the embedded page's back button: application scope, as
// the web UI's onBack. False when the page is not embedded.
func (a *App) appObjectBack() bool {
	if len(a.trail) > 0 || !a.appEmbedsDetail() {
		return false
	}
	a.appLeaveScope()
	if r := a.apps.openRow(); r != nil && len(r.Workloads) == 1 {
		// A single-workload application has no application scope to return to.
		a.apps.open = ""
	}
	return true
}

// appCarryScope is the env switch keeping its place: the matching workload of
// the sibling (exact kind and name, else the env-affix-stripped stem), or the
// sibling's own default scope, said in a toast.
func (a *App) appCarryScope(from *appWorkload, target *appRow, tokens map[string]bool) {
	if from == nil || target == nil {
		return
	}
	var match *appWorkload
	for i := range target.Workloads {
		w := &target.Workloads[i]
		if w.Kind == from.Kind && appCanonicalGroup(w.Kind, w.Group) == appCanonicalGroup(from.Kind, from.Group) && w.Name == from.Name {
			match = w
			break
		}
	}
	if match == nil {
		stem := appStripEnvAffix(from.Name, tokens)
		for i := range target.Workloads {
			w := &target.Workloads[i]
			if w.Kind == from.Kind && appCanonicalGroup(w.Kind, w.Group) == appCanonicalGroup(from.Kind, from.Group) && appStripEnvAffix(w.Name, tokens) == stem {
				match = w
				break
			}
		}
	}
	if match != nil {
		a.appSelectWorkload(*match)
		return
	}
	env := target.Name
	if target.Identity != nil {
		env = target.Identity.Env
	}
	if len(target.Workloads) == 1 {
		a.toast = "No matching workload in " + env + ". Showing the instance workload instead."
		return
	}
	a.toast = "No matching workload in " + env + ". Showing the instance overview instead."
}

// appEmbeddedPage is the workload's own page inside the application.
func (a *App) appEmbeddedPage(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c.Key("app-workload")).Grow(1).Basis(0).MinHeight(0).Children(func() { a.objectPage(c, tk) })
}

// tabAppDeploys is the application's Deploys inside the page of a
// single-workload application's workload, the extra tab the web UI's
// ApplicationDetail hands its host's WorkloadView.
const tabAppDeploys = "app-deploys"

// appSingleScope is the open single-workload application whose workload the
// object d is, shown inside the application.
func (a *App) appSingleScope(d *detailState) *appRow {
	v := a.apps
	if d == nil || v == nil || a.page != pageApplications || v.open == "" || v.scope == "" {
		return nil
	}
	if appScopeKey(d.item.Kind, d.item.Group, d.namespace, d.name) != v.scope {
		return nil
	}
	r := v.openRow()
	if r == nil || len(r.Workloads) != 1 || appWorkloadScopeKey(r.Workloads[0]) != v.scope {
		return nil
	}
	return r
}

// appDeploysOffered is whether the application offers Deploys: it has a
// delivery source and recorded deliveries, or Deploys is already open.
func (a *App) appDeploysOffered(r *appRow, open bool) bool {
	return a.appDeliverySource(r) != nil && (len(appDeliveryRecords(a.appReadableHistory(r))) > 0 || open)
}

// appExtraTabs are the application's tabs on its workload's page.
func (a *App) appExtraTabs(d *detailState) []string {
	if r := a.appSingleScope(d); r != nil && a.appDeploysOffered(r, d.tab == tabAppDeploys) {
		return []string{tabAppDeploys}
	}
	return nil
}

// enterAppDeploys reads what Deploys interleaves: the deliveries and the
// running-code changes among the application's events.
func (a *App) enterAppDeploys() {
	r := a.appSingleScope(a.detail)
	if r == nil {
		return
	}
	a.loadAppHistory()
	a.loadAppTopology(r)
	a.loadAppEvents(r)
}

func (a *App) appDeploysTab(c *ui.Context, p *palette, d *detailState) {
	r := a.appSingleScope(d)
	if r == nil {
		return
	}
	ui.Scroll(c.Key("app-deploys")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Box(c).Padding(16).Children(func() { a.appDeploysView(c, p, r) })
	})
}

// appOverviewLead leads a single-workload application's workload Overview
// with the Environments panel a multi-workload application shows on its own.
func (a *App) appOverviewLead(c *ui.Context, d *detailState) {
	r := a.appSingleScope(d)
	if r == nil || !d.full {
		return
	}
	v := a.apps
	insts := appIdentityInstances(r, v.data.Applications)
	if len(insts) < 2 || len(v.code.envs) < 2 {
		return
	}
	a.appEnvironmentsPanel(c.Key("app-envs"), a.pal(), v.code.envs, r.Key, appGroupEnvTokens(insts), v.code.notCompared)
}

// appTimelineDeploysLink is the Timeline's way to the application's deploys.
func (a *App) appTimelineDeploysLink(c *ui.Context, p *palette, d *detailState) {
	if !slices.Contains(a.appExtraTabs(d), tabAppDeploys) {
		return
	}
	b := ui.ButtonBase(c.Key("app-deploys-link")).Label("View application deploys").Shrink(0).Cursor(ui.CursorPointer)
	b.Children(func() {
		t := ui.Text(c, "View application deploys").FontSize(12).TextColor(p.AccentText).SingleLine()
		if b.Hovered() {
			t.Underline()
		}
	})
	if b.Clicked() {
		a.setTab(tabAppDeploys)
	}
}
