package nativeui

import (
	"cmp"
	"slices"
)

// Layers of a graph whose nodes are all one size: the Live Traffic graph's
// drawing. Connected groups are stacked, largest first.

type topoPos struct {
	X, Y float32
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
