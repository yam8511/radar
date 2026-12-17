package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/kagent"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// The Agents entry of the Resources sidebar, which Agent Substrate, Agent
// Sandbox and kagent share: each adds its screens and what needs attention on
// them (web/src/components/workspace/sidebar.ts and the three
// use…SidebarWorkspace hooks).

const (
	sbScreenAgents      = "agents"
	sbScreenAgentsLabel = "Agents" // also the category the runtimes' kinds are under

	substrateSidebarInterval = time.Minute
	kagentLegacyGroup        = "kagent.dev"
)

// sbScreenCount is how many things need attention; n is nil where nothing was
// found but the read was partial, so zero would claim too much.
type sbScreenCount struct {
	n     *int
	lower bool
	title string
}

func (k *sbScreenCount) pill() pgScreenNavCount {
	switch {
	case k == nil:
		return pgScreenNavCount{}
	case k.n == nil || *k.n == 0 && k.lower:
		return pgScreenNavCount{"–", orDefault(k.title, "Count unavailable")}
	case *k.n <= 0:
		return pgScreenNavCount{}
	}
	return pgScreenNavCount{bounded(k.lower, *k.n), orDefault(k.title, fmt.Sprint(*k.n))}
}

// sbScreenDest is a screen in the sidebar. kind is the one it lists, whose
// place it takes.
type sbScreenDest struct {
	section, label string
	kind           *KindItem
	count          *sbScreenCount
	active         bool
	open           func()
}

// sbScreenRuntime is one tool's part of the entry.
type sbScreenRuntime struct {
	tool, scope, note string
	count             *sbScreenCount
	dests             []sbScreenDest
}

// sbScreenSidebar is the entry's own state: its reads are the pages' own.
type sbScreenSidebar struct {
	scope  string
	due    map[string]time.Time
	kinds  bool
	picked bool // kinds says what was chosen, not the default
}

func (a *App) sbScreenAgentsInstalled() bool {
	_, legacy := a.catalog.ForRef(kagent.KindAgent, kagentLegacyGroup)
	return a.substrateInstalled() || a.sandboxInstalled() || a.kagentInstalled() || legacy
}

// sbScreenListed says the open screen is the kind's list.
func (a *App) sbScreenListed(it KindItem) bool {
	tab, ok := sbScreenTabOf(it)
	return ok && a.page == pageSandbox && a.sandbox.tab == tab
}

func (a *App) sbScreenSidebarRead(c *ui.Context) {
	a.pollSandbox(c)
	if a.switching() {
		return
	}
	s := &a.sandbox.side
	if scope := a.homeScope(); s.scope != scope {
		if s.scope != "" && a.page != pageKagent {
			gen := a.kagent.ws.gen + 1
			a.kagent.ws = loaded[kagentWorkspace]{}
			a.kagent.ws.gen = gen
		}
		s.scope, s.due = scope, map[string]time.Time{}
	}
	c.After(homeStep)
	if a.substrateInstalled() {
		pollRead(a, s.due, "substrate", &a.substrate.ws, substrateSidebarInterval, a.client.SubstrateWorkspace, nil)
	}
	if a.kagentInstalled() {
		ns := a.selectedNamespaces()
		pollRead(a, s.due, "kagent", &a.kagent.ws, sandboxInterval, func(ctx context.Context) (kagentWorkspace, error) { return a.client.KagentWorkspace(ctx, ns) }, nil)
	}
}

func (a *App) sbScreenKindItem(kind, group string) *KindItem {
	if it, ok := a.catalog.ForRef(kind, group); ok {
		return &it
	}
	return nil
}

// sbScreenRuntimes are the agent runtimes this cluster serves.
func (a *App) sbScreenRuntimes() []sbScreenRuntime {
	var out []sbScreenRuntime
	if a.substrateInstalled() {
		out = append(out, a.sbScreenSubstrate())
	}
	if a.sandboxInstalled() {
		out = append(out, a.sbScreenSandbox())
	}
	if a.kagentInstalled() {
		out = append(out, a.sbScreenKagent())
	} else if _, legacy := a.catalog.ForRef(kagent.KindAgent, kagentLegacyGroup); legacy {
		out = append(out, a.sbScreenLegacyKagent())
	}
	for i := range out {
		for j, d := range out[i].dests {
			if d.kind != nil && a.page == "" && d.kind.ID() == a.item.ID() {
				out[i].dests[j].active = true
			}
		}
	}
	return out
}

// sbScreenPick goes to a tab of a workspace that keeps it by label.
func (a *App) sbScreenPick(page, label string, nav workspaceNav) func() {
	return func() {
		if i := slices.Index(nav.items, label); i >= 0 {
			nav.pick(i)
		}
		if a.page == page {
			a.closeDetail()
			return
		}
		a.showPage(page)
	}
}

func (a *App) sbScreenSubstrate() sbScreenRuntime {
	r := sbScreenRuntime{tool: "Agent Substrate", scope: "cluster-wide"}
	screens := map[string]*sbScreenCount{}
	if a.substrate.ws.ok {
		r.count, screens = sbScreenSubstrateCounts(a.substrate.ws.data)
	}
	for _, tab := range []string{substrateTabOverview, substrateTabActors, substrateTabTemplates, substrateTabWorkers} {
		r.dests = append(r.dests, sbScreenDest{section: "Substrate", label: tab, count: screens[strings.ToLower(tab)],
			active: a.page == pageSubstrate && a.substrate.tab == tab, open: a.sbScreenPick(pageSubstrate, tab, a.substrateNav())})
	}
	if it := a.sbScreenKindItem("WorkerPool", substrateGroup); it != nil {
		r.dests = append(r.dests, sbScreenDest{section: "Substrate", label: "Pools", kind: it, count: screens["pools"], open: func() { a.setKind(it.ID()) }})
	}
	return r
}

func (a *App) sbScreenSandbox() sbScreenRuntime {
	v := a.sandbox
	namespaces := a.selectedNamespaces()
	counts := map[int]*sbScreenCount{}
	r := sbScreenRuntime{tool: "Agent Sandbox", scope: "all namespaces"}
	if w := &v.ws.data; v.ws.ok && w.Installed {
		namespaces = w.Namespaces
		r.count = sbScreenSandboxCount(w.Sidebar.Total, "object", "objects")
		for tab, n := range map[int]agentsandbox.Count{sandboxTabSandboxes: w.Sidebar.Sandboxes, sandboxTabClaims: w.Sidebar.Claims, sandboxTabWarmPools: w.Sidebar.WarmPools} {
			counts[tab] = sbScreenSandboxCount(n, sbScreenKinds[tab].noun, sbScreenKinds[tab].nouns)
		}
	}
	if len(namespaces) > 0 {
		r.scope = "namespace " + strings.Join(namespaces, ", ")
		r.note = "Counts for " + r.scope
	}
	if r.count != nil {
		r.count.title += " Scope: " + r.scope + "."
	}
	for tab, label := range sandboxTabs {
		d := sbScreenDest{section: "Sandbox", label: label, count: counts[tab], active: a.page == pageSandbox && v.tab == tab, open: func() { a.sandboxTab(tab) }}
		if k, ok := sbScreenKinds[tab]; ok {
			d.kind = a.sbScreenKindItem(k.kind, k.group)
		}
		r.dests = append(r.dests, d)
	}
	return r
}

func (a *App) sbScreenKagent() sbScreenRuntime {
	v := a.kagent
	// Runtime crashes and pool capacity are the Substrate's to count: here they
	// would be counted twice.
	count := &sbScreenCount{lower: true, title: "Configuration findings; runtime crashes and pool capacity are counted by Agent Substrate."}
	if v.ws.ok {
		n := v.ws.data.Counts.Findings
		count.lower = n.LowerBound
		if n.N > 0 || !n.LowerBound {
			count.n = &n.N
		}
	}
	r := sbScreenRuntime{tool: "kagent", count: count}
	for _, tab := range kagentTabs {
		d := sbScreenDest{section: "kagent", label: tab, active: a.page == pageKagent && v.tab == tab, open: a.sbScreenPick(pageKagent, tab, a.kagentNav())}
		switch tab {
		case kagentTabAgents:
			d.kind = a.sbScreenKindItem(kagent.KindAgent, kagent.Group)
		case kagentTabServers:
			d.kind = a.sbScreenKindItem(kagent.KindRemoteMCPServer, kagent.Group)
		case kagentTabModels:
			d.kind = a.sbScreenKindItem(kagent.KindModelConfig, kagent.Group)
		}
		r.dests = append(r.dests, d)
	}
	return r
}

// sbScreenLegacyKagent is a kagent from before its API group moved: its
// workspace reads nothing there, so its kinds' own lists stand in.
func (a *App) sbScreenLegacyKagent() sbScreenRuntime {
	r := sbScreenRuntime{tool: "kagent", dests: []sbScreenDest{{section: "kagent", label: kagentTabOverview,
		active: a.page == pageKagent, open: a.sbScreenPick(pageKagent, kagentTabOverview, a.kagentNav())}}}
	for _, k := range [][2]string{{kagent.KindAgent, kagentTabAgents}, {kagent.KindRemoteMCPServer, kagentTabServers}, {kagent.KindModelConfig, kagentTabModels}} {
		if it := a.sbScreenKindItem(k[0], kagentLegacyGroup); it != nil {
			r.dests = append(r.dests, sbScreenDest{section: "kagent", label: k[1], kind: it, open: func() { a.setKind(it.ID()) }})
		}
	}
	return r
}

// sbScreenSandboxCount is a count the server made: at least that many where a
// read was partial, unknown where such a read found none.
func sbScreenSandboxCount(k agentsandbox.Count, one, many string) *sbScreenCount {
	if k.Count == nil {
		return &sbScreenCount{lower: true, title: "Unknown: Radar couldn’t read every " + one + ", so nothing found doesn’t mean nothing needs attention."}
	}
	title := cond(k.LowerBound, "At least ", "") + plural(*k.Count, one+" needs attention", many+" need attention") + "."
	if k.LowerBound {
		title += " Some couldn’t be read, so there may be more."
	}
	return &sbScreenCount{n: k.Count, lower: k.LowerBound, title: title}
}

// sbScreenSubstrateCounts are the findings across Agent Substrate, and the
// objects that need attention on each of its screens
// (web/src/components/substrate/attention.ts).
func sbScreenSubstrateCounts(w substrateWorkspace) (*sbScreenCount, map[string]*sbScreenCount) {
	connected := w.APITier.State == "connected"
	cov := substrateapi.SnapshotCoverage{}
	if w.Coverage.SnapshotCoverage != nil {
		cov = *w.Coverage.SnapshotCoverage
	}
	part := func(list ...substrateapi.Coverage) bool {
		return slices.ContainsFunc(list, func(k substrateapi.Coverage) bool { return k.State != "full" })
	}
	noPools := w.Coverage.Pools.State != integration.KindCoverageFull && coverageIncomplete(w.Coverage.Pools.State)
	const pools, api = "some WorkerPools could not be read", "Radar is not connected to Substrate’s API"
	why := map[string]string{}
	for _, area := range []string{"actors", "templates", "workers", "pools"} {
		switch {
		case area == "pools" && noPools:
			why[area] = pools
		case area == "pools" && (!connected || part(cov.Workers)):
			why[area] = "Substrate’s workers were not read"
		case area == "pools":
		case !connected:
			why[area] = api
		case area == "templates" && (noPools || w.Summary.Templates == nil || w.Summary.Templates.NoMatchingPool == nil):
			why[area] = pools
		case area == "actors" && part(cov.Actors, cov.Workers), area == "templates" && part(cov.Templates, cov.Actors, cov.Workers), area == "workers" && part(cov.Workers, cov.Actors):
			why[area] = "some " + area + " could not be read"
		}
	}
	count := func(n *int, why, one, many string) *sbScreenCount {
		switch {
		case why != "" && (n == nil || *n == 0):
			return &sbScreenCount{lower: true, title: "Unknown: " + why + ", so nothing found does not mean nothing needs attention."}
		case n == nil:
			return &sbScreenCount{lower: true, title: "The attention count was not reported."}
		case why != "":
			return &sbScreenCount{n: n, lower: true, title: "At least " + plural(*n, one, many) + ". " + sandboxCapital(why) + ", so there may be more."}
		}
		return &sbScreenCount{n: n, title: plural(*n, one, many) + "."}
	}

	findings := 0
	distinct := map[string]map[string]bool{"workers": {}, "pools": {}}
	for _, r := range w.NeedsAttention {
		// An info row is expected and still within its budget.
		if r.Severity == "info" {
			continue
		}
		findings++
		switch area := substrateArea(string(r.Rule)); area {
		case "workers":
			distinct[area][r.ID] = true
		case "pools":
			distinct[area][sbScreenSubjectKey(r.Subject)] = true
		}
	}
	unread := firstNonEmpty(why["actors"], why["templates"], why["workers"], why["pools"])
	screens := map[string]*sbScreenCount{}
	screen := func(area, noun string, n *int) {
		screens[area] = count(n, why[area], noun+" needs attention", noun+"s need attention")
	}
	var actors, templates *int
	if s := w.Summary.Actors; s != nil {
		actors = &s.AttentionCount
	}
	if s := w.Summary.Templates; s != nil {
		templates = &s.AttentionCount
	}
	workers, poolN := len(distinct["workers"]), len(distinct["pools"])
	screen("actors", "actor", actors)
	screen("templates", "template", templates)
	screen("workers", "worker", &workers)
	screen("pools", "pool", &poolN)
	return count(&findings, unread, "finding needs attention in Overview", "findings need attention in Overview"), screens
}

func sbScreenSubjectKey(s substrate.Subject) string {
	return string(s.Kind) + "/" + firstNonEmpty(s.Namespace, s.Atespace) + "/" + s.Name
}

// sbScreenMerge is the runtimes' counts as one: their sum, at least that where
// any of them is, and unknown where that sum is none.
func sbScreenMerge(parts []sbScreenRuntime) (count *sbScreenCount, note string) {
	if len(parts) == 1 {
		return parts[0].count, parts[0].note
	}
	sum, counted, lower := 0, false, false
	var each, notes []string
	for _, r := range parts {
		value := "unknown"
		if r.count != nil {
			counted = true
		}
		if r.count == nil || r.count.n == nil {
			lower = true
		} else {
			sum += *r.count.n
			lower = lower || r.count.lower
			value = bounded(r.count.lower, *r.count.n)
		}
		said := strings.TrimPrefix(r.tool, "Agent ") + ": " + value
		if r.scope != "" {
			said += " · " + r.scope
		}
		each = append(each, said)
		if r.note != "" {
			notes = append(notes, r.tool+": "+r.note)
		}
	}
	if len(notes) > 0 {
		for _, r := range parts {
			if r.note == "" && r.scope == "cluster-wide" {
				notes = append(notes, r.tool+": cluster-wide")
			}
		}
	}
	if counted {
		count = &sbScreenCount{n: &sum, lower: lower, title: "Attention items — " + strings.Join(each, " · ")}
	}
	return count, strings.Join(notes, " · ")
}

// sbScreenFiltered are the screens and the other kinds a filter leaves.
func (a *App) sbScreenFiltered(parts []sbScreenRuntime, filter string) (dests []sbScreenDest, kinds []KindItem) {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), filter) }
	var all []KindItem
	for _, s := range a.catalog.Sections() {
		if s.Title == sbScreenAgentsLabel {
			all = append(all, s.Items...)
		}
	}
	whole := filter == "" || has(sbScreenAgentsLabel) || slices.ContainsFunc(parts, func(r sbScreenRuntime) bool { return has(r.tool) }) ||
		slices.ContainsFunc(all, func(it KindItem) bool { return has(it.Group) })
	taken := map[string]bool{}
	for _, r := range parts {
		for _, d := range r.dests {
			if d.kind != nil {
				taken[d.kind.ID()] = true
			}
			if whole || has(d.label) || has(d.section) || d.kind != nil && (has(d.kind.Kind) || has(d.kind.Resource)) {
				dests = append(dests, d)
			}
		}
	}
	for _, it := range all {
		if !taken[it.ID()] && (filter == "" || has(it.Kind) || has(it.Resource) || has(it.Group)) {
			kinds = append(kinds, it)
		}
	}
	return dests, kinds
}

func (a *App) sbScreenAgentsShown(filter string) bool {
	dests, kinds := a.sbScreenFiltered(a.sbScreenRuntimes(), filter)
	return len(dests)+len(kinds) > 0
}

var sbScreenKindSuffix = map[string]string{substrateGroup: "Substrate", sandboxGroup: "Sandbox", sandboxExtGroup: "Sandbox", kagent.Group: "kagent"}

func (a *App) sbScreenNav(c *ui.Context, p *palette, filter string) {
	a.sbScreenSidebarRead(c)
	parts := a.sbScreenRuntimes()
	dests, kinds := a.sbScreenFiltered(parts, filter)
	active, sections := false, map[string]bool{}
	tools := make([]string, len(parts))
	for i, r := range parts {
		tools[i] = r.tool
		for _, d := range r.dests {
			active = active || d.active
			sections[d.section] = true
		}
	}
	count, note := sbScreenMerge(parts)
	if sbScreenNavHead(c.Key("head"), p, strings.Join(tools, " · "), count.pill()) && len(parts) > 0 && !active {
		parts[0].dests[0].open()
	}
	kindOpen := a.page == "" && slices.ContainsFunc(kinds, func(it KindItem) bool { return it.ID() == a.item.ID() })
	if !active && !kindOpen && filter == "" {
		return
	}
	ui.Column(c.Key("screens")).Gap(2).MinWidth(0).Children(func() {
		for i, d := range dests {
			if len(sections) > 1 && (i == 0 || dests[i-1].section != d.section) {
				ui.Text(c.Key("section:"+d.section), strings.ToUpper(d.section)).FontSize(10.5).FontWeight(600).LetterSpacing(0.3).
					TextColor(p.Text3).Padding(cond[float32](i == 0, 4, 8), 8, 2, 38).SingleLine()
			}
			a.sbScreenNavRow(c.Key(d.section+"/"+d.label), p, d)
		}
		if note != "" {
			ui.Text(c.Key("note"), note).FontSize(11).TextColor(p.Text3).Padding(2, 8, 0, 38).Wrap().MinWidth(0)
		}
		if len(kinds) == 0 {
			return
		}
		s := &a.sandbox.side
		open := cond(s.picked, s.kinds, kindOpen)
		label := fmt.Sprintf("Other kinds (%d)", len(kinds))
		head := ui.ButtonBase(c.Key("kinds")).Label(label).Row().Gap(6).Padding(6, 8, 4, 38).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		head.Children(func() {
			ui.Icon(c, cond(open || filter != "", lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3)
			ui.Text(c, strings.ToUpper(label)).FontSize(10.5).FontWeight(600).LetterSpacing(0.3).TextColor(cond(head.Hovered(), p.Text2, p.Text3)).SingleLine()
		})
		if head.Clicked() {
			s.kinds, s.picked = !open, true
		}
		if !open && filter == "" {
			return
		}
		ui.Column(c.Key("kind-rows")).Gap(2).MinWidth(0).Children(func() {
			for _, it := range kinds {
				a.sbScreenKindRow(c.Key(it.ID()), p, it)
			}
		})
	})
}

func (a *App) sbScreenNavRow(c *ui.Context, p *palette, d sbScreenDest) {
	b := ui.ButtonBase(c).Label(d.section+" "+d.label).Row().Gap(6).Padding(6, 12, 6, 38).Radius(8).Justify(ui.Start).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
	switch {
	case d.active:
		b.Background(p.SelectionStrong)
	case b.Hovered():
		b.Background(p.Elevated)
	}
	b.Children(func() {
		ui.Text(c, d.label).FontSize(14).FontWeight(cond(d.active, 500, 400)).TextColor(cond(d.active, p.AccentText, p.Text2)).SingleLine().Grow(1).MinWidth(0)
		if d.kind != nil && (b.Hovered() || a.pinned(*d.kind)) {
			a.pinStar(c, p, *d.kind)
		}
		pgScreenNavPill(c, p, d.count.pill())
	})
	if b.Clicked() {
		d.open()
	}
}

// sbScreenKindRow is a kind with the runtime it belongs to, since three of
// them share the list.
func (a *App) sbScreenKindRow(c *ui.Context, p *palette, it KindItem) {
	label := it.Kind
	if s := sbScreenKindSuffix[it.Group]; s != "" {
		label += " · " + s
	}
	n, known := a.kindCount(it)
	selected := a.page == "" && it.ID() == a.item.ID()
	ui.Column(c).MinWidth(0).Tooltip(label).Children(func() {
		if a.navRow(c, p, kindIcon(it.Kind, it.Group), label, selected, true, func() {
			a.pinStar(c, p, it)
			countPill(c, p, cond(known, fmt.Sprint(n), "–"), selected, !known)
		}) {
			a.setKind(it.ID())
		}
	})
}

func sbScreenNavHead(c *ui.Context, p *palette, tools string, n pgScreenNavCount) bool {
	row := ui.ButtonBase(c).Label(sbScreenAgentsLabel+" "+tools).Row().Gap(8).Padding(5, 12).Radius(10).
		AlignItems(ui.Center).Justify(ui.Start).MinWidth(0).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(p.Elevated)
	}
	row.Children(func() {
		ui.Icon(c, lucide.Bot()).FontSize(16).TextColor(p.Text)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
			ui.Text(c, sbScreenAgentsLabel).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
			ui.Text(c, tools).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		})
		pgScreenNavPill(c, p, n)
	})
	return row.Clicked()
}
