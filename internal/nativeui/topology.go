package nativeui

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
)

// Topology layout: a layered drawing, left to right, as the web UI's. Each
// connected group of objects is laid out on its own and the groups are
// stacked, largest first, so an unrelated ConfigMap does not stretch a
// column of the Deployment it has nothing to do with.

const (
	topoNodeW    = 210
	topoNodeH    = 56
	topoColGap   = 90
	topoRowGap   = 12
	topoGroupGap = 36
	topoMaxNodes = 1500
	topoHeaderH  = 30
)

type topoPos struct {
	X, Y float32
}

// TopoLayout places each node, in layout units before zoom.
type TopoLayout struct {
	Pos    map[string]topoPos
	Blocks []topoBlock // one per namespace, cluster-scoped objects last
	Edges  []TopoEdge  // the edges drawn: both ends shown, shortcuts dropped
	W, H   float32
}

// visibleEdges drops edges to missing nodes, and shortcut edges whose
// skipped kind is shown: they would draw a second line beside the path
// through that kind.
func visibleEdges(t Topology) []TopoEdge {
	present := make(map[string]bool, len(t.Nodes))
	kinds := map[string]bool{}
	for _, n := range t.Nodes {
		present[n.ID] = true
		kinds[n.Kind] = true
	}
	var out []TopoEdge
	seen := map[[2]string]bool{}
	for _, e := range t.Edges {
		if !present[e.Source] || !present[e.Target] || e.Source == e.Target {
			continue
		}
		if e.SkipIfKindVisible != "" && kinds[e.SkipIfKindVisible] {
			continue
		}
		k := [2]string{e.Source, e.Target}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	return out
}

// LayoutTopology places the nodes of t in layers.
func LayoutTopology(t Topology) TopoLayout {
	edges := visibleEdges(t)
	out := TopoLayout{Pos: make(map[string]topoPos, len(t.Nodes)), Edges: edges}
	if len(t.Nodes) == 0 {
		return out
	}
	byID := make(map[string]TopoNode, len(t.Nodes))
	for _, n := range t.Nodes {
		byID[n.ID] = n
	}
	succ := map[string][]string{}
	pred := map[string][]string{}
	for _, e := range edges {
		succ[e.Source] = append(succ[e.Source], e.Target)
		pred[e.Target] = append(pred[e.Target], e.Source)
	}

	var y float32
	var width float32
	for _, ns := range topoNamespaces(t.Nodes) {
		title := ns.name
		if title == "" {
			title = "Cluster-scoped"
		}
		out.Blocks = append(out.Blocks, topoBlock{Title: title, Y: y})
		y += topoHeaderH
		for _, group := range topoGroups(ns.nodes, succ, pred) {
			rank := topoRanks(group, succ)
			layers := topoOrder(group, rank, succ, pred, byID)
			var groupH float32
			for col, layer := range layers {
				for row, id := range layer {
					out.Pos[id] = topoPos{
						X: float32(col) * (topoNodeW + topoColGap),
						Y: y + float32(row)*(topoNodeH+topoRowGap),
					}
				}
				h := float32(len(layer))*(topoNodeH+topoRowGap) - topoRowGap
				groupH = max(groupH, h)
				width = max(width, float32(col)*(topoNodeW+topoColGap)+topoNodeW)
			}
			y += groupH + topoGroupGap
		}
		y += topoGroupGap
	}
	out.W, out.H = width, max(y-2*topoGroupGap, 0)
	return out
}

// topoGroups splits the nodes into connected groups, largest first; a tie
// keeps the order of the first node's sort key, so the drawing is stable.
func topoGroups(nodes []TopoNode, succ, pred map[string][]string) [][]string {
	in := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		in[n.ID] = true
	}
	sorted := slices.Clone(nodes)
	slices.SortFunc(sorted, func(a, b TopoNode) int { return cmp.Compare(topoKey(a), topoKey(b)) })
	seen := map[string]bool{}
	var groups [][]string
	for _, n := range sorted {
		if seen[n.ID] {
			continue
		}
		var group []string
		stack := []string{n.ID}
		seen[n.ID] = true
		for len(stack) > 0 {
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			group = append(group, id)
			for _, next := range append(slices.Clone(succ[id]), pred[id]...) {
				if in[next] && !seen[next] {
					seen[next] = true
					stack = append(stack, next)
				}
			}
		}
		groups = append(groups, group)
	}
	slices.SortStableFunc(groups, func(a, b []string) int { return cmp.Compare(len(b), len(a)) })
	return groups
}

func topoKey(n TopoNode) string {
	ns, _ := n.Data["namespace"].(string)
	return ns + "\x00" + n.Kind + "\x00" + n.Name + "\x00" + n.ID
}

// topoRanks gives each node its longest path from a node nothing points at.
// Edges that close a cycle are ignored, found by a depth-first search.
func topoRanks(group []string, succ map[string][]string) map[string]int {
	in := map[string]bool{}
	for _, id := range group {
		in[id] = true
	}
	const (
		white = iota
		grey
		black
	)
	color := map[string]int{}
	var order []string // reverse postorder: a topological order without back edges
	var visit func(string)
	visit = func(id string) {
		color[id] = grey
		for _, next := range succ[id] {
			if in[next] && color[next] == white {
				visit(next)
			}
		}
		color[id] = black
		order = append(order, id)
	}
	for _, id := range group {
		if color[id] == white {
			visit(id)
		}
	}
	slices.Reverse(order)
	pos := make(map[string]int, len(order))
	for i, id := range order {
		pos[id] = i
	}
	rank := make(map[string]int, len(group))
	for _, id := range order {
		for _, next := range succ[id] {
			if in[next] && pos[next] > pos[id] {
				rank[next] = max(rank[next], rank[id]+1)
			}
		}
	}
	return rank
}

// topoOrder orders each layer to cross fewer edges: a few sweeps that place
// each node at the mean position of its neighbours in the layer before.
func topoOrder(group []string, rank map[string]int, succ, pred map[string][]string, byID map[string]TopoNode) [][]string {
	depth := 0
	for _, id := range group {
		depth = max(depth, rank[id])
	}
	layers := make([][]string, depth+1)
	for _, id := range group {
		layers[rank[id]] = append(layers[rank[id]], id)
	}
	for _, l := range layers {
		slices.SortFunc(l, func(a, b string) int { return cmp.Compare(topoKey(byID[a]), topoKey(byID[b])) })
	}
	index := map[string]int{}
	reindex := func(l []string) {
		for i, id := range l {
			index[id] = i
		}
	}
	for _, l := range layers {
		reindex(l)
	}
	sweep := func(l []string, neighbours map[string][]string) {
		bary := make(map[string]float64, len(l))
		for _, id := range l {
			var sum float64
			n := 0
			for _, nb := range neighbours[id] {
				if i, ok := index[nb]; ok && rank[nb] != rank[id] {
					sum += float64(i)
					n++
				}
			}
			if n == 0 {
				bary[id] = float64(index[id])
			} else {
				bary[id] = sum / float64(n)
			}
		}
		slices.SortStableFunc(l, func(a, b string) int { return cmp.Compare(bary[a], bary[b]) })
		reindex(l)
	}
	for range 4 {
		for i := 1; i < len(layers); i++ {
			sweep(layers[i], pred)
		}
		for i := len(layers) - 2; i >= 0; i-- {
			sweep(layers[i], succ)
		}
	}
	return layers
}

// topoView is the Topology page.
type topoView struct {
	view    string // resources or traffic
	viewTab int
	data    Topology
	layout  TopoLayout
	err     error
	loaded  bool
	loading bool
	gen     int
	zoom    float32
	query   string
	// hidden are the kinds the Filters sidebar turned off; the drawing is
	// laid out again without them, as the web UI does.
	hidden      map[string]bool
	filtersOpen bool
}

func newTopoView() *topoView {
	return &topoView{view: "resources", zoom: 1, hidden: map[string]bool{}, filtersOpen: true}
}

func (a *App) loadTopology() {
	tv := a.topo
	tv.gen++
	gen, view, nss := tv.gen, tv.view, a.selectedNamespaces()
	tv.loading = true
	go func() {
		t, err := a.client.Topology(context.Background(), view, nss)
		hidden := maps.Clone(tv.hidden)
		var layout TopoLayout
		if err == nil && !t.RequiresNamespaceFilter && len(t.Nodes) <= topoMaxNodes {
			layout = LayoutTopology(withoutKinds(t, hidden))
		}
		a.post(func() {
			if gen != tv.gen {
				return
			}
			tv.loading, tv.loaded = false, true
			if err != nil {
				tv.err = err
				return
			}
			tv.data, tv.layout, tv.err = t, layout, nil
		})
	}()
}

// topoGroup is the API group of a topology node, for opening it.
func topoGroup(n TopoNode) string {
	av, _ := n.Data["apiVersion"].(string)
	if g, _, ok := strings.Cut(av, "/"); ok {
		return g
	}
	return ""
}

// topoBlock is the title of a namespace's part of the drawing.
type topoBlock struct {
	Title string
	Y     float32
}

type topoNamespace struct {
	name  string
	nodes []TopoNode
}

// topoNamespaces splits the nodes by namespace, as the web UI groups them:
// one cluster-scoped object linked to many namespaces, such as a shared
// Gateway, would otherwise pull them all into one tangle. Links between
// namespaces are still drawn.
func topoNamespaces(nodes []TopoNode) []topoNamespace {
	by := map[string][]TopoNode{}
	for _, n := range nodes {
		ns, _ := n.Data["namespace"].(string)
		by[ns] = append(by[ns], n)
	}
	out := make([]topoNamespace, 0, len(by))
	for name, ns := range by {
		out = append(out, topoNamespace{name, ns})
	}
	slices.SortFunc(out, func(a, b topoNamespace) int {
		if (a.name == "") != (b.name == "") {
			if a.name == "" {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.name, b.name)
	})
	return out
}

// withoutKinds is t without the nodes of the hidden kinds.
func withoutKinds(t Topology, hidden map[string]bool) Topology {
	if len(hidden) == 0 {
		return t
	}
	out := t
	out.Nodes = make([]TopoNode, 0, len(t.Nodes))
	for _, n := range t.Nodes {
		if !hidden[n.Kind] {
			out.Nodes = append(out.Nodes, n)
		}
	}
	return out
}

// relayoutTopology draws the loaded objects again after the filters change.
func (a *App) relayoutTopology() {
	tv := a.topo
	t := tv.data
	if t.RequiresNamespaceFilter || len(t.Nodes) > topoMaxNodes {
		return
	}
	tv.layout = LayoutTopology(withoutKinds(t, tv.hidden))
}
