package nativeui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

// The application graph's per-workload colour (tagWorkloadOwnership and the
// web UI's TopologyWorkloadLegend): a workload's exclusive satellites carry
// its hue; shared and unattached resources stay neutral.

// appNeutralOwner is the focus on the shared / unscoped nodes.
const appNeutralOwner = "__neutral__"

// appSeriesColors are SERIES_COLORS, the categorical palette of the web UI's
// charts, so workload colours match the rest of the UI.
var appSeriesColors = []uint32{0x3B82F6, 0x10B981, 0xF97316, 0xA855F7, 0xEC4899, 0xEAB308, 0x06B6D4, 0x84CC16, 0xEF4444, 0x6366F1}

func appWorkloadHue(i int) ui.Color { return rgbHex(appSeriesColors[i%len(appSeriesColors)]) }

var (
	appGitOpsManagerKinds  = map[string]bool{"Application": true, "Kustomization": true, "HelmRelease": true, "GitRepository": true}
	appSecretProducerKinds = map[string]bool{"SealedSecret": true, "Certificate": true}
)

// appOwnerStamp is what a node of the application graph belongs to.
type appOwnerStamp struct {
	owner string   // the workload that owns it exclusively; empty when shared
	color int      // the owner's colour; -1 without one
	focus []string // every workload it touches
}

// appTagOwnership is tagWorkloadOwnership over the application graph: the
// stamp of each node by its id, and each workload's colour by appScopeKey.
func appTagOwnership(t Topology, seeds []appWorkload) (map[string]appOwnerStamp, map[string]int) {
	colors := map[string]int{}
	for _, s := range seeds {
		if k := appWorkloadScopeKey(s); !mapHas(colors, k) {
			colors[k] = len(colors)
		}
	}
	byID := map[string]TopoNode{}
	for _, n := range t.Nodes {
		byID[n.ID] = n
	}
	seedOf := map[string]string{}
	for _, s := range seeds {
		var candidates []TopoNode
		for _, n := range t.Nodes {
			if n.resourceKind() == s.Kind && n.Name == s.Name && n.namespace() == s.Namespace {
				candidates = append(candidates, n)
			}
		}
		for _, n := range candidates {
			if nodeKindGroup(s.Kind, n.group()) == nodeKindGroup(s.Kind, s.Group) {
				if _, ok := seedOf[n.ID]; !ok {
					seedOf[n.ID] = appWorkloadScopeKey(s)
				}
			}
		}
	}
	managed, templateRuns := map[string][]string{}, map[string][]string{}
	neighbors := map[string][]string{}
	template := func(k string) bool { return k == "WorkflowTemplate" || k == "ClusterWorkflowTemplate" }
	for _, e := range t.Edges {
		switch {
		case e.Type == "manages":
			managed[e.Source] = append(managed[e.Source], e.Target)
		case e.Type == "configures" && template(byID[e.Source].Kind) && (byID[e.Target].Kind == "Workflow" || byID[e.Target].Kind == "CronWorkflow"):
			templateRuns[e.Source] = append(templateRuns[e.Source], e.Target)
		}
		for _, pair := range [][2]string{{e.Source, e.Target}, {e.Target, e.Source}} {
			if !slices.Contains(neighbors[pair[0]], pair[1]) {
				neighbors[pair[0]] = append(neighbors[pair[0]], pair[1])
			}
		}
	}
	// Controller ownership is authoritative: every seed and its managed
	// descendants first, then templates claim only runs nobody owns.
	core := map[string]string{}
	claim := func(queue []string, key string) {
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if _, ok := core[id]; ok {
				continue
			}
			core[id] = key
			for _, c := range managed[id] {
				if _, ok := core[c]; !ok {
					queue = append(queue, c)
				}
			}
		}
	}
	seedIDs := make([]string, 0, len(seedOf))
	for _, n := range t.Nodes {
		if _, ok := seedOf[n.ID]; ok {
			seedIDs = append(seedIDs, n.ID)
		}
	}
	for _, id := range seedIDs {
		claim([]string{id}, seedOf[id])
	}
	for _, id := range seedIDs {
		if template(byID[id].Kind) {
			claim(slices.Clone(templateRuns[id]), seedOf[id])
		}
	}
	stamps := map[string]appOwnerStamp{}
	for _, n := range t.Nodes {
		if key, ok := core[n.ID]; ok {
			stamps[n.ID] = appOwnerStamp{owner: key, color: colors[key], focus: []string{key}}
			continue
		}
		var related []string
		add := func(id string) {
			if o, ok := core[id]; ok && !slices.Contains(related, o) {
				related = append(related, o)
			}
		}
		for _, nb := range neighbors[n.ID] {
			add(nb)
			kind := byID[nb].Kind
			if kind == "Service" || (appSecretProducerKinds[n.Kind] && kind == "Secret") {
				for _, x := range neighbors[nb] {
					add(x)
				}
			}
		}
		st := appOwnerStamp{color: -1, focus: related}
		if len(related) == 1 && !appGitOpsManagerKinds[n.Kind] {
			st.owner, st.color = related[0], colors[related[0]]
		}
		stamps[n.ID] = st
	}
	return stamps, colors
}

// appTopoFocus is the workload whose surroundings stay lit: the legend's,
// else the hovered node's.
func (v *appsView) appTopoFocus() string { return orDefault(v.hintWas, v.hoverWas) }

func (st appOwnerStamp) lit(focus string) bool {
	switch focus {
	case "":
		return true
	case appNeutralOwner:
		return st.owner == ""
	}
	return slices.Contains(st.focus, focus)
}

// appTopoCard gives a card of the application graph its owner's wash, dims
// it outside the focus, and lets hovering it focus its workload.
func (a *App) appTopoCard(tv *topoView, el ui.Element, n TopoNode, p *palette, selected bool) {
	// The main graph, which a picture export draws off the UI thread, never
	// reads the application state.
	if tv == a.topo || a.apps == nil {
		return
	}
	v := a.apps
	if tv != v.topo || v.owners == nil {
		return
	}
	st, ok := v.owners[n.ID]
	if !ok {
		st = appOwnerStamp{color: -1}
	}
	if st.color >= 0 {
		el.Background(appWorkloadHue(st.color).Alpha(0.133).Over(p.Surface))
	}
	if !selected && !st.lit(v.appTopoFocus()) {
		el.Opacity(0.3)
	}
	if el.Hovered() {
		switch {
		case st.owner != "":
			v.hover = st.owner
		case len(st.focus) == 1:
			v.hover = st.focus[0]
		default:
			v.hover = appNeutralOwner
		}
	}
}

// appTopoOpen is a click on a card of the application graph: one of the
// application's workloads opens inside it.
func (a *App) appTopoOpen(tv *topoView, n TopoNode) bool {
	// The main graph, which a picture export draws off the UI thread, never
	// reads the application state.
	if tv == a.topo || a.apps == nil {
		return false
	}
	v := a.apps
	if tv != v.topo || v.owners == nil {
		return false
	}
	r := v.openRow()
	if r == nil {
		return false
	}
	key := appScopeKey(topoResourceKind(n), topoNodeGroup(n), n.namespace(), n.Name)
	for _, w := range r.Workloads {
		if appWorkloadScopeKey(w) == key {
			a.appSelectWorkload(w)
			return true
		}
	}
	return false
}

// appTopoLegend is TopologyWorkloadLegend: the workloads in their colours,
// focused on hover and opened on click.
func (a *App) appTopoLegend(c *ui.Context, p *palette, r *appRow, ws []appWorkload) {
	v := a.apps
	shared := false
	for _, st := range v.owners {
		if st.owner == "" && len(st.focus) != 1 {
			shared = true
			break
		}
	}
	focus := v.appTopoFocus()
	ui.Column(c.Key("legend")).Absolute().Left(16).Top(16).Width(296).Radius(8).Clip().Border(1, p.Border).Background(p.Elevated).Children(func() {
		ui.Row(c).Gap(12).Padding(8, 12).AlignItems(ui.Center).Background(p.Base).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Workloads").FontSize(12).FontWeight(600).TextColor(p.Text).Grow(1)
			ui.Text(c, fmt.Sprint(len(ws))).FontSize(10).FontWeight(500).TextColor(p.Text3).Padding(0, 6).Radius(999).Background(p.Hover)
		})
		ui.Scroll(c.Key("legend-list")).MaxHeight(288).Children(func() {
			ui.Column(c).Padding(4).Children(func() {
				row := func(key string, label string, body func(hovered bool)) ui.Element {
					b := ui.ButtonBase(c.Key("lg-"+key)).Label(label).Row().FillWidth().Gap(8).Padding(6, 8).Radius(6).AlignItems(ui.Center).Justify(ui.Start)
					switch {
					case focus == key:
						b.Background(p.Selection).Border(1, p.SelectionBorder)
					case b.Hovered():
						b.Background(p.Hover)
					}
					if b.Hovered() {
						v.hint = key
					}
					b.Children(func() { body(b.Hovered()) })
					return b
				}
				for _, w := range ws {
					key := appWorkloadScopeKey(w)
					b := row(key, w.Name, func(bool) {
						if i, ok := v.colors[key]; ok {
							ui.Box(c).Size(4, 20).Radius(2).Background(appWorkloadHue(i)).Shrink(0)
						}
						ui.Icon(c, kindIcon(w.Kind, w.Group)).FontSize(14).TextColor(p.Text2).Shrink(0)
						ui.Column(c).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, w.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
							ui.Text(c, fmt.Sprintf("%s · %d/%d", w.Kind, w.Ready, w.Desired)).FontSize(10).LetterSpacing(0.3).TextColor(p.Text3).SingleLine()
						})
					})
					b.Cursor(ui.CursorPointer)
					if b.Clicked() {
						a.appSelectWorkload(w)
					}
				}
				if shared {
					row(appNeutralOwner, "Shared / unscoped", func(bool) {
						ui.Row(c).Width(20).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Box(c).Size(4, 16).Radius(2).Background(p.Border)
							ui.Box(c).Size(6, 6).Radius(3).Background(p.Border)
						})
						ui.Text(c, "Shared / unscoped").FontSize(14).TextColor(p.Text3).SingleLine()
					})
				}
			})
		})
		if d, ok := a.appSourceDiffOf(r); ok {
			a.appSourceDiffSection(c, p, r.SourceRef, d)
		}
	})
}

func mapHas[K comparable, V any](m map[K]V, k K) bool {
	_, ok := m[k]
	return ok
}
