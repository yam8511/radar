package nativeui

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// A layered drawing, left to right, with edges in right angles: boxes in
// columns by the longest path to them, ordered to cross few edges, aligned to
// their neighbours, and each edge turning in a track of its own between two
// columns. The web UI leaves this to ELK; the rules are the same.

type topoPoint struct{ X, Y float32 }

// layered is where layLayers put boxes and edges, from the origin.
type layered struct {
	pos    []topoPoint
	routes [][]topoPoint // one per edge, from its source to its target
	w, h   float32
}

const (
	trackGap    = 10 // between two edges that turn in one channel
	channelEdge = 20 // a straight run beside each column
	packAspect  = 1.6
)

// layLayers places boxes of the given sizes. Boxes no edge joins are laid out
// apart and packed in rows.
func layLayers(sizes []topoPoint, edges [][2]int, gap, layerGap float32) layered {
	out := layered{pos: make([]topoPoint, len(sizes)), routes: make([][]topoPoint, len(edges))}
	parent := make([]int, len(sizes))
	for i := range parent {
		parent[i] = i
	}
	var root func(int) int
	root = func(i int) int {
		if parent[i] != i {
			parent[i] = root(parent[i])
		}
		return parent[i]
	}
	for _, e := range edges {
		// The smaller index leads, so the order of the parts is the order given.
		a, b := root(e[0]), root(e[1])
		parent[max(a, b)] = min(a, b)
	}
	type part struct {
		items, edges []int
		layered
	}
	var parts []*part
	byRoot := map[int]*part{}
	for i := range sizes {
		r := root(i)
		p := byRoot[r]
		if p == nil {
			p = &part{}
			byRoot[r] = p
			parts = append(parts, p)
		}
		p.items = append(p.items, i)
	}
	for i, e := range edges {
		p := byRoot[root(e[0])]
		p.edges = append(p.edges, i)
	}
	slices.SortStableFunc(parts, func(a, b *part) int { return cmp.Compare(len(b.items), len(a.items)) })

	var area, widest float64
	for _, p := range parts {
		p.layered = layPart(sizes, edges, p.items, p.edges, gap, layerGap)
		area += float64(p.w+gap) * float64(p.h+gap)
		widest = max(widest, float64(p.w))
	}
	limit := float32(max(widest, math.Sqrt(area*packAspect)))
	var x, y, rowH float32
	for _, p := range parts {
		if x > 0 && x+p.w > limit {
			x, y, rowH = 0, y+rowH+gap, 0
		}
		for k, i := range p.items {
			out.pos[i] = topoPoint{x + p.pos[k].X, y + p.pos[k].Y}
		}
		for k, i := range p.edges {
			for _, pt := range p.routes[k] {
				out.routes[i] = append(out.routes[i], topoPoint{x + pt.X, y + pt.Y})
			}
		}
		out.w, out.h = max(out.w, x+p.w), max(out.h, y+p.h)
		x += p.w + gap
		rowH = max(rowH, p.h)
	}
	return out
}

// layVertex is a box, or where an edge passes a column on its way to a later
// one (item < 0).
type layVertex struct {
	item, rank int
	size       topoPoint
	y          float32 // its middle
	in, out    []int
}

func layPart(sizes []topoPoint, edges [][2]int, items, edgeIdx []int, gap, layerGap float32) layered {
	local := make(map[int]int, len(items))
	vs := make([]layVertex, len(items))
	for k, i := range items {
		local[i] = k
		vs[k] = layVertex{item: k, size: sizes[i]}
	}
	succ := make([][]int, len(items))
	for _, i := range edgeIdx {
		a, b := local[edges[i][0]], local[edges[i][1]]
		if a != b && !slices.Contains(succ[a], b) {
			succ[a] = append(succ[a], b)
		}
	}
	order := topoSorted(succ)
	at := make([]int, len(items))
	for i, v := range order {
		at[v] = i
	}
	// An edge back to an earlier box closes a cycle; it is laid out turned round.
	forward := func(a, b int) (int, int, bool) {
		if at[a] < at[b] {
			return a, b, false
		}
		return b, a, true
	}
	type pair [2]int
	next := make([][]int, len(items))
	prev := make([][]int, len(items))
	seen := map[pair]bool{}
	for _, a := range order {
		for _, b := range succ[a] {
			u, v, _ := forward(a, b)
			if !seen[pair{u, v}] {
				seen[pair{u, v}] = true
				next[u] = append(next[u], v)
				prev[v] = append(prev[v], u)
			}
		}
	}
	for _, v := range order {
		for _, w := range next[v] {
			vs[w].rank = max(vs[w].rank, vs[v].rank+1)
		}
	}
	// What nothing points at sits beside what it points at, not at the far left.
	for _, v := range slices.Backward(order) {
		if len(prev[v]) == 0 && len(next[v]) > 0 {
			r := math.MaxInt
			for _, w := range next[v] {
				r = min(r, vs[w].rank)
			}
			vs[v].rank = r - 1
		}
	}

	join := func(a, b int) {
		if !slices.Contains(vs[a].out, b) {
			vs[a].out = append(vs[a].out, b)
			vs[b].in = append(vs[b].in, a)
		}
	}
	// Edges of one box past the same column pass it together.
	passes := map[pair]int{}
	chains := map[pair][]int{}
	for _, u := range order {
		for _, v := range next[u] {
			chain := []int{u}
			for r := vs[u].rank + 1; r < vs[v].rank; r++ {
				d, ok := passes[pair{u, r}]
				if !ok {
					d = len(vs)
					passes[pair{u, r}] = d
					vs = append(vs, layVertex{item: -1, rank: r})
				}
				join(chain[len(chain)-1], d)
				chain = append(chain, d)
			}
			join(chain[len(chain)-1], v)
			chains[pair{u, v}] = append(chain, v)
		}
	}

	layers := orderLayers(vs)
	alignLayers(vs, layers, gap)

	var top float32 = math.MaxFloat32
	var bottom float32
	for i := range vs {
		top = min(top, vs[i].y-vs[i].size.Y/2)
	}
	for i := range vs {
		vs[i].y -= top
		bottom = max(bottom, vs[i].y+vs[i].size.Y/2)
	}

	out := layered{pos: make([]topoPoint, len(items)), routes: make([][]topoPoint, len(edgeIdx)), h: bottom}
	turns := map[pair]float32{}
	var x float32
	for l, layer := range layers {
		var w float32
		for _, v := range layer {
			w = max(w, vs[v].size.X)
			if vs[v].item >= 0 {
				out.pos[vs[v].item] = topoPoint{x, vs[v].y - vs[v].size.Y/2}
			}
		}
		x += w
		out.w = x
		if l < len(layers)-1 {
			tracks, n := channelTracks(vs, layer)
			width := max(layerGap, 2*channelEdge+float32(n-1)*trackGap)
			first := x + (width-float32(n-1)*trackGap)/2
			for seg, t := range tracks {
				turns[seg] = first + float32(t)*trackGap
			}
			x += width
		}
	}
	for k, i := range edgeIdx {
		a, b := local[edges[i][0]], local[edges[i][1]]
		if a == b {
			continue
		}
		u, v, back := forward(a, b)
		chain := chains[pair{u, v}]
		pts := []topoPoint{{out.pos[u].X + vs[u].size.X, vs[u].y}}
		for j := 1; j < len(chain); j++ {
			from, to := chain[j-1], chain[j]
			if tx, ok := turns[pair{from, to}]; ok {
				pts = append(pts, topoPoint{tx, vs[from].y}, topoPoint{tx, vs[to].y})
			}
		}
		pts = append(pts, topoPoint{out.pos[v].X, vs[v].y})
		pts = straighten(pts)
		if back {
			slices.Reverse(pts)
		}
		out.routes[k] = pts
	}
	return out
}

// topoSorted orders vertices so that edges go forward, but for those that
// close a cycle.
func topoSorted(succ [][]int) []int {
	state := make([]byte, len(succ))
	order := make([]int, 0, len(succ))
	incoming := make([]int, len(succ))
	for _, s := range succ {
		for _, b := range s {
			incoming[b]++
		}
	}
	var visit func(int)
	visit = func(v int) {
		state[v] = 1
		for _, w := range slices.Backward(succ[v]) {
			if state[w] == 0 {
				visit(w)
			}
		}
		order = append(order, v)
	}
	// From what nothing points at first, so a cycle behind it keeps its direction.
	for v := len(succ) - 1; v >= 0; v-- {
		if state[v] == 0 && incoming[v] == 0 {
			visit(v)
		}
	}
	for v := range succ {
		if state[v] == 0 {
			visit(v)
		}
	}
	slices.Reverse(order)
	return order
}

// orderLayers orders each column by the mean place of its neighbours, over a
// few sweeps, and keeps the order that crosses fewest edges.
func orderLayers(vs []layVertex) [][]int {
	depth := 0
	for i := range vs {
		depth = max(depth, vs[i].rank)
	}
	layers := make([][]int, depth+1)
	seen := make([]bool, len(vs))
	// Depth first, so what hangs together starts together.
	var place func(int)
	place = func(v int) {
		if seen[v] {
			return
		}
		seen[v] = true
		layers[vs[v].rank] = append(layers[vs[v].rank], v)
		for _, w := range vs[v].out {
			place(w)
		}
		for _, w := range vs[v].in {
			place(w)
		}
	}
	for v := range vs {
		place(v)
	}
	index := make([]int, len(vs))
	reindex := func(l []int) {
		for i, v := range l {
			index[v] = i
		}
	}
	for _, l := range layers {
		reindex(l)
	}
	sweep := func(l []int, near func(int) []int) {
		mean := make(map[int]float64, len(l))
		for _, v := range l {
			ns := near(v)
			if len(ns) == 0 {
				mean[v] = float64(index[v])
				continue
			}
			var sum float64
			for _, w := range ns {
				sum += float64(index[w])
			}
			mean[v] = sum / float64(len(ns))
		}
		slices.SortStableFunc(l, func(a, b int) int { return cmp.Compare(mean[a], mean[b]) })
		reindex(l)
	}
	best, fewest := cloneLayers(layers), layerCrossings(vs, layers, index)
	for range 6 {
		if fewest == 0 {
			break
		}
		for i := 1; i < len(layers); i++ {
			sweep(layers[i], func(v int) []int { return vs[v].in })
		}
		for i := len(layers) - 2; i >= 0; i-- {
			sweep(layers[i], func(v int) []int { return vs[v].out })
		}
		if n := layerCrossings(vs, layers, index); n < fewest {
			best, fewest = cloneLayers(layers), n
		}
	}
	return best
}

func cloneLayers(layers [][]int) [][]int {
	out := make([][]int, len(layers))
	for i, l := range layers {
		out[i] = slices.Clone(l)
	}
	return out
}

func layerCrossings(vs []layVertex, layers [][]int, index []int) int {
	total := 0
	for _, l := range layers {
		// Ends in the order of their starts; each pair out of order is a crossing.
		var ends []int
		for _, v := range l {
			to := make([]int, len(vs[v].out))
			for i, w := range vs[v].out {
				to[i] = index[w]
			}
			slices.Sort(to)
			base := len(ends)
			for _, e := range to {
				i, _ := slices.BinarySearch(ends[:base], e+1)
				total += base - i
			}
			ends = append(ends, to...)
			slices.Sort(ends)
		}
	}
	return total
}

// alignLayers gives each vertex a height: as near to the middle of its
// neighbours as the order and the gaps leave it.
func alignLayers(vs []layVertex, layers [][]int, gap float32) {
	spacing := func(a, b layVertex) float32 {
		g := gap
		switch {
		case a.item < 0 && b.item < 0:
			g = trackGap
		case a.item < 0 || b.item < 0:
			g = gap / 2
		}
		return a.size.Y/2 + g + b.size.Y/2
	}
	for _, l := range layers {
		for i := 1; i < len(l); i++ {
			vs[l[i]].y = vs[l[i-1]].y + spacing(vs[l[i-1]], vs[l[i]])
		}
	}
	mean := func(ids []int) float64 {
		var sum float64
		for _, w := range ids {
			sum += float64(vs[w].y)
		}
		return sum / float64(len(ids))
	}
	align := func(l []int, near func(int) []int) {
		// With the gaps taken out, the nearest allowed heights are the nearest
		// values that never fall: neighbours that would pass each other share
		// their mean.
		type run struct {
			sum, weight float64
			n           int
		}
		var runs []run
		offset := make([]float64, len(l))
		for i, v := range l {
			if i > 0 {
				offset[i] = offset[i-1] + float64(spacing(vs[l[i-1]], vs[v]))
			}
			want, weight := float64(vs[v].y), 0.1
			if ns := near(v); len(ns) > 0 {
				want, weight = mean(ns), 1
				if vs[v].item < 0 {
					weight = 2
				}
			}
			runs = append(runs, run{(want - offset[i]) * weight, weight, 1})
			for len(runs) > 1 {
				a, b := runs[len(runs)-2], runs[len(runs)-1]
				if a.sum/a.weight <= b.sum/b.weight {
					break
				}
				runs = append(runs[:len(runs)-2], run{a.sum + b.sum, a.weight + b.weight, a.n + b.n})
			}
		}
		i := 0
		for _, r := range runs {
			for range r.n {
				vs[l[i]].y = float32(r.sum/r.weight + offset[i])
				i++
			}
		}
	}
	in := func(v int) []int { return vs[v].in }
	out := func(v int) []int { return vs[v].out }
	for range 3 {
		for i := len(layers) - 2; i >= 0; i-- {
			align(layers[i], out)
		}
		for i := 1; i < len(layers); i++ {
			align(layers[i], in)
		}
	}
	for i := len(layers) - 2; i >= 0; i-- {
		align(layers[i], out)
	}
}

// channelTracks gives the edges out of a column the track each turns in. The
// edges that share an end turn together; a straight one needs no track.
func channelTracks(vs []layVertex, layer []int) (map[[2]int]int, int) {
	type bundle struct {
		segs   [][2]int
		lo, hi float32
		from   float32
		down   bool
		track  int
	}
	byEnd := map[int]*bundle{}
	var bundles []*bundle
	for _, a := range layer {
		for _, b := range vs[a].out {
			ya, yb := vs[a].y, vs[b].y
			if d := ya - yb; d < 0.5 && d > -0.5 {
				continue
			}
			key := a
			if len(vs[b].in) > len(vs[a].out) {
				key = b
			}
			bd := byEnd[key]
			if bd == nil {
				bd = &bundle{lo: ya, hi: ya, from: ya}
				byEnd[key] = bd
				bundles = append(bundles, bd)
			}
			bd.segs = append(bd.segs, [2]int{a, b})
			bd.lo, bd.hi = min(bd.lo, ya, yb), max(bd.hi, ya, yb)
			bd.down = bd.down || yb > ya
		}
	}
	// Going down, the lower start turns first, or it would cross the one above.
	slices.SortStableFunc(bundles, func(a, b *bundle) int {
		if a.down != b.down {
			return cond(a.down, -1, 1)
		}
		return cond(a.down, cmp.Compare(b.from, a.from), cmp.Compare(a.from, b.from))
	})
	out := map[[2]int]int{}
	n := 1
	for i, b := range bundles {
		for _, o := range bundles[:i] {
			if o.lo-4 < b.hi && b.lo-4 < o.hi {
				b.track = max(b.track, o.track+1)
			}
		}
		n = max(n, b.track+1)
		for _, s := range b.segs {
			out[s] = b.track
		}
	}
	return out, n
}

// straighten drops the points a line passes without turning.
func straighten(pts []topoPoint) []topoPoint {
	out := pts[:0:0]
	near := func(a, b float32) bool { return a-b < 0.5 && b-a < 0.5 }
	for _, p := range pts {
		for len(out) > 1 {
			a, b := out[len(out)-2], out[len(out)-1]
			if !(near(a.Y, b.Y) && near(b.Y, p.Y)) && !(near(a.X, b.X) && near(b.X, p.X)) {
				break
			}
			out = out[:len(out)-1]
		}
		if n := len(out); n > 0 && near(out[n-1].X, p.X) && near(out[n-1].Y, p.Y) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// topoLevel is how much of a group is drawn.
type topoLevel string

const (
	levelChip  topoLevel = "chip"
	levelCards topoLevel = "cards"
	levelFull  topoLevel = "full"
)

// The drawing: what is where, in units before zoom.
type topoScene struct {
	nodes  []sceneNode
	groups []sceneGroup
	edges  []sceneEdge
	bounds ui.Rect
}

type sceneNode struct {
	TopoNode
	rect  ui.Rect
	group string
}

type topoKindCount struct {
	kind string
	n    int
}

type sceneGroup struct {
	key    string
	app    bool // grouped by app label rather than by namespace
	level  topoLevel
	rect   ui.Rect
	bare   bool // the only namespace: no frame, no header
	count  int
	worst  string // set when something in it is degraded or unhealthy
	kinds  []topoKindCount
	cards  []workloadCard
	cols   int
	busy   int
	await  int
	stuck  int
	member []TopoNode
}

type sceneEdge struct {
	TopoEdge
	pts     []topoPoint
	labelAt topoPoint
	flowing bool
}

type sceneOptions struct {
	view   string
	mode   string
	single bool // one namespace is picked
	level  func(group string) topoLevel
}

const (
	groupPadX       = 30
	groupPadTop     = 100
	groupPadBottom  = 36
	groupHeaderH    = 56
	gridCardW       = 200
	gridCardH       = 68
	gridGap         = 6
	gridTop         = 48
	gridSide        = 14
	groupActivityW  = 120
	flowingMaxNodes = 200
)

var topoNodeSizes = func() map[string]topoPoint {
	out := map[string]topoPoint{"Internet": {120, 52}, "PodGroup": {200, 64}}
	for w, kinds := range map[float32][]string{
		180: {"ConfigMap", "Secret", "Namespace"},
		200: {"CronJob", "PersistentVolumeClaim"},
		220: {"ServiceAccount", "SealedSecret"},
		240: {"ServiceMonitor", "PodMonitor", "CronWorkflow", "WorkflowTemplate"},
		280: {
			"Deployment", "Rollout", "HelmRelease", "GitRepository", "DaemonSet", "StatefulSet", "ReplicaSet",
			"HorizontalPodAutoscaler", "Node", "KnativeService", "KnativeConfiguration", "KnativeRevision", "KnativeRoute",
			"Broker", "Channel", "Trigger", "PingSource", "ApiServerSource", "ContainerSource", "SinkBinding",
			"IngressRoute", "IngressRouteTCP", "IngressRouteUDP", "Middleware", "MiddlewareTCP", "TraefikService",
			"ServersTransport", "TLSOption", "TLSStore", "HTTPProxy", "CAPICluster", "MachineSet", "MachinePool", "ClusterClass",
		},
		300: {
			"Ingress", "Gateway", "HTTPRoute", "GRPCRoute", "TCPRoute", "UDPRoute", "TLSRoute", "Application",
			"Kustomization", "Pod", "Job", "ServersTransportTCP", "MachineDeployment", "KubeadmControlPlane",
			"MachineHealthCheck", "CalicoNetworkPolicy", "CalicoGlobalNetworkPolicy", "CalicoStagedNetworkPolicy",
			"CalicoStagedGlobalNetworkPolicy", "CalicoStagedKubernetesNetworkPolicy",
		},
		400: {"Workflow"},
	} {
		for _, k := range kinds {
			out[k] = topoPoint{w, 84}
		}
	}
	return out
}()

func topoNodeSize(kind string) topoPoint {
	if s, ok := topoNodeSizes[kind]; ok {
		return s
	}
	return topoPoint{260, 84}
}

// chipTier is the size class of a collapsed group: by tens of objects.
func chipTier(count int) int {
	if count < 1 {
		return 0
	}
	return min(3, int(math.Log10(float64(count))))
}

var chipPills = [4]int{2, 5, 8, 12}

// buildScene groups the objects and places them.
func buildScene(nodes []TopoNode, edges []TopoEdge, o sceneOptions) topoScene {
	keys := topoGroupKeys(nodes, edges, o.mode)
	if o.view == topoTraffic && o.mode != groupNone {
		nodes, edges, keys = splitInternet(nodes, edges, keys, o.mode)
	}
	nodes = slices.Clone(nodes)
	slices.SortStableFunc(nodes, func(a, b TopoNode) int {
		return cmp.Or(cmp.Compare(topoPriority(a.Kind), topoPriority(b.Kind)), cmp.Compare(topoKey(a), topoKey(b)))
	})
	members := map[string][]TopoNode{}
	var names []string
	for _, n := range nodes {
		if k := keys[n.ID]; k != "" {
			if members[k] == nil {
				names = append(names, k)
			}
			members[k] = append(members[k], n)
		}
	}
	slices.Sort(names)

	inner := map[string][]TopoEdge{}
	var across []TopoEdge
	for _, e := range edges {
		if k := keys[e.Source]; k != "" && k == keys[e.Target] {
			inner[k] = append(inner[k], e)
		} else {
			across = append(across, e)
		}
	}

	// Each group as one box, then the objects outside every group.
	var s topoScene
	boxes := make([]topoPoint, 0, len(names))
	boxOf := map[string]int{}
	plans := map[string]layered{}
	for i, name := range names {
		g := newSceneGroup(name, members[name], o)
		g.bare = o.single && o.mode != groupApp && len(names) == 1
		switch g.level {
		case levelCards:
			g.cards = workloadCards(g.member, inner[name])
		case levelFull:
			plans[name] = layNodes(g.member, inner[name])
		}
		size := g.size(plans[name])
		g.rect.W, g.rect.H = size.X, size.Y
		s.groups = append(s.groups, g)
		boxes = append(boxes, size)
		for _, n := range g.member {
			boxOf[n.ID] = i
		}
	}
	var loose []TopoNode
	for _, n := range nodes {
		if keys[n.ID] == "" {
			boxOf[n.ID] = len(boxes)
			loose = append(loose, n)
			boxes = append(boxes, topoNodeSize(n.Kind))
		}
	}

	// Edges between boxes; those that join the same two lay out as one.
	links := map[[2]int]int{}
	var pairs [][2]int
	for _, e := range across {
		p := [2]int{boxOf[e.Source], boxOf[e.Target]}
		if _, ok := links[p]; !ok && p[0] != p[1] {
			links[p] = len(pairs)
			pairs = append(pairs, p)
		}
	}
	plan := layLayers(boxes, pairs, 80, 120)

	rects := make(map[string]ui.Rect, len(nodes))
	for i := range s.groups {
		g := &s.groups[i]
		g.rect.X, g.rect.Y = plan.pos[i].X, plan.pos[i].Y
		if g.level != levelFull {
			for _, n := range g.member {
				rects[n.ID] = g.rect
			}
			continue
		}
		lay := plans[g.key]
		ox, oy := g.rect.X+groupPadX, g.rect.Y+cond[float32](g.bare, groupPadX, groupPadTop)
		for k, n := range g.member {
			size := topoNodeSize(n.Kind)
			r := ui.Rect{X: ox + lay.pos[k].X, Y: oy + lay.pos[k].Y, W: size.X, H: size.Y}
			rects[n.ID] = r
			s.nodes = append(s.nodes, sceneNode{n, r, g.key})
		}
		for k, e := range inner[g.key] {
			pts := make([]topoPoint, len(lay.routes[k]))
			for j, p := range lay.routes[k] {
				pts[j] = topoPoint{ox + p.X, oy + p.Y}
			}
			s.edges = append(s.edges, sceneEdge{TopoEdge: e, pts: pts})
		}
	}
	for _, n := range loose {
		size, at := topoNodeSize(n.Kind), plan.pos[boxOf[n.ID]]
		r := ui.Rect{X: at.X, Y: at.Y, W: size.X, H: size.Y}
		rects[n.ID] = r
		s.nodes = append(s.nodes, sceneNode{n, r, ""})
	}

	allChips := len(s.groups) > 0 && !slices.ContainsFunc(s.groups, func(g sceneGroup) bool { return g.level == levelFull })
	if !allChips {
		drawn := map[string]bool{}
		for i, e := range across {
			p := [2]int{boxOf[e.Source], boxOf[e.Target]}
			src, dst := rects[e.Source], rects[e.Target]
			if p[0] == p[1] {
				continue
			}
			// Edges into a collapsed group meet at its box and draw once.
			end := func(id string, box int) string {
				if box < len(s.groups) && s.groups[box].level != levelFull {
					return "group:" + s.groups[box].key
				}
				return id
			}
			key := end(e.Source, p[0]) + "\x00" + end(e.Target, p[1]) + "\x00" + e.Type
			if drawn[key] {
				continue
			}
			drawn[key] = true
			s.edges = append(s.edges, sceneEdge{TopoEdge: e, pts: s.clearRoute(crossRoute(plan.routes[links[p]], src, dst, i), e, p, i)})
		}
	}
	s.finishEdges(o.view)
	s.bounds = ui.Rect{W: plan.w, H: plan.h}
	return s
}

// layNodes lays out the objects of one group.
func layNodes(nodes []TopoNode, edges []TopoEdge) layered {
	sizes := make([]topoPoint, len(nodes))
	at := make(map[string]int, len(nodes))
	for i, n := range nodes {
		sizes[i], at[n.ID] = topoNodeSize(n.Kind), i
	}
	pairs := make([][2]int, len(edges))
	for i, e := range edges {
		pairs[i] = [2]int{at[e.Source], at[e.Target]}
	}
	return layLayers(sizes, pairs, 40, 85)
}

// crossRoute takes an edge between two objects along the route of their
// boxes: from the object's side to the first turn, and from the last one to
// the other object.
func crossRoute(route []topoPoint, src, dst ui.Rect, i int) []topoPoint {
	from, to := topoPoint{src.X + src.W, src.Y + src.H/2}, topoPoint{dst.X, dst.Y + dst.H/2}
	if len(route) < 2 {
		return []topoPoint{from, to}
	}
	last := len(route) - 1
	if route[0].X > route[last].X {
		from.X, to.X = src.X, dst.X+dst.W
	}
	// Edges between the same two boxes turn a little apart.
	shift := float32(i%7-3) * 5
	pts := []topoPoint{from}
	if last < 3 {
		x := (route[0].X+route[last].X)/2 + shift
		pts = append(pts, topoPoint{x, from.Y}, topoPoint{x, to.Y})
	} else {
		mid := slices.Clone(route[1:last])
		for j := range mid {
			mid[j].X += shift
		}
		mid[0].Y, mid[len(mid)-1].Y = from.Y, to.Y
		pts = append(pts, mid...)
	}
	return straighten(append(pts, to))
}

// clearRoute leads an edge out of its group, and into the other one, through
// the free band under the group's header where other cards are in its way:
// behind them it would read as theirs.
func (s *topoScene) clearRoute(pts []topoPoint, e TopoEdge, box [2]int, i int) []topoPoint {
	around := func(pts []topoPoint, id string, box int) []topoPoint {
		if box >= len(s.groups) || s.groups[box].level != levelFull || s.groups[box].bare || len(pts) < 2 {
			return pts
		}
		g := &s.groups[box]
		var own ui.Rect
		for _, n := range s.nodes {
			if n.ID == id {
				own = n.rect
			}
		}
		right := pts[0].X > own.X+own.W/2
		y, edge := pts[0].Y, cond(right, g.rect.X+g.rect.W, g.rect.X)
		side := cond(right, own.X+own.W, own.X)
		blocked := false
		for _, n := range s.nodes {
			r := n.rect
			if n.group != g.key || n.ID == id {
				continue
			}
			if r.X < own.X+own.W && own.X < r.X+r.W {
				side = cond(right, max(side, r.X+r.W), min(side, r.X))
			} else if (r.X > own.X) == right && y > r.Y-4 && y < r.Y+r.H+4 {
				blocked = true
			}
		}
		if !blocked {
			return pts
		}
		shift := float32(i%7-3) * 4
		x, out := side+cond[float32](right, 22, -22)+shift, edge+cond[float32](right, 20, -20)+shift
		band := g.rect.Y + (groupHeaderH+groupPadTop)/2 + shift
		lead := []topoPoint{pts[0], {x, y}, {x, band}, {out, band}}
		rest := slices.Clone(pts[1:])
		if len(rest) > 1 {
			// The first turn goes on from the band instead of the card.
			rest[0].Y = band
			if (rest[0].X > out) != right {
				lead[3].X = rest[0].X
			}
		} else {
			lead = append(lead, topoPoint{out, rest[0].Y})
		}
		return append(lead, rest...)
	}
	pts = around(pts, e.Source, box[0])
	slices.Reverse(pts)
	pts = around(pts, e.Target, box[1])
	slices.Reverse(pts)
	return straighten(pts)
}

func newSceneGroup(name string, nodes []TopoNode, o sceneOptions) sceneGroup {
	g := sceneGroup{key: name, app: o.mode == groupApp, level: o.level(name), member: nodes, count: len(nodes)}
	counts := map[string]int{}
	for _, n := range nodes {
		counts[n.Kind]++
		if n.Status == "unhealthy" || n.Status == "degraded" {
			g.worst = worstStatus(nodes)
		}
		switch act := topoActivity(n, time.Now()); {
		case act.kind == activityAwaiting:
			g.await++
		case act.kind == activityBlocked:
			g.stuck++
		case act.kind == activityWorking && !act.requested:
			g.busy++
		}
	}
	for k, n := range counts {
		g.kinds = append(g.kinds, topoKindCount{k, n})
	}
	slices.SortFunc(g.kinds, func(a, b topoKindCount) int { return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.kind, b.kind)) })
	return g
}

func (g *sceneGroup) size(lay layered) topoPoint {
	letters := float32(len([]rune(g.key))) * 16
	switch g.level {
	case levelChip:
		tier := chipTier(g.count)
		w := max(240+[4]float32{0, 120, 300, 500}[tier], letters+160) + groupActivityW
		h := 20 + [4]float32{20, 28, 40, 56}[tier]
		if pills := min(len(g.kinds), chipPills[tier]); pills > 0 {
			perRow := max(1, int((w-24)/110))
			h += 8 + float32((pills+perRow-1)/perRow)*24
		}
		return topoPoint{w, h}
	case levelCards:
		g.cols = max(1, min(4, len(g.cards)))
		rows := float32((len(g.cards) + g.cols - 1) / g.cols)
		w := max(400, letters+180+groupActivityW, float32(g.cols)*(gridCardW+gridGap)-gridGap+2*gridSide)
		return topoPoint{w, gridTop + rows*(gridCardH+gridGap) - gridGap + gridSide}
	}
	if g.bare {
		return topoPoint{lay.w + 2*groupPadX, lay.h + 2*groupPadX}
	}
	return topoPoint{max(500, letters+200, lay.w+2*groupPadX), lay.h + groupPadTop + groupPadBottom}
}

// finishEdges places the labels and tells which edges move.
func (s *topoScene) finishEdges(view string) {
	byID := make(map[string]sceneNode, len(s.nodes))
	for _, n := range s.nodes {
		byID[n.ID] = n
	}
	labels := map[[2]string]int{}
	for i := range s.edges {
		e := &s.edges[i]
		e.labelAt = routeMiddle(e.pts)
		label := e.Label
		if e.Label != "" {
			// Two edges between the same objects would print one label on the other.
			k := [2]string{e.Source, e.Target}
			if j, ok := labels[k]; ok {
				s.edges[j].Label += " · " + e.Label
				e.Label = ""
			} else {
				labels[k] = i
			}
		}
		if len(s.nodes) >= flowingMaxNodes {
			continue
		}
		for _, role := range []string{"Active", "Preview", "Canary", "Stable"} {
			e.flowing = e.flowing || strings.HasPrefix(label, role)
		}
		role := byID[e.Target].text("trafficRole") != ""
		e.flowing = e.flowing || view == topoTraffic || (e.Type == "manages" && role) ||
			topoChanging(byID[e.Source].TopoNode) || topoChanging(byID[e.Target].TopoNode)
	}
}

// routeMiddle is the middle of the longest straight run of a route.
func routeMiddle(pts []topoPoint) topoPoint {
	var at topoPoint
	var longest float32 = -1
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		if d := float32(math.Abs(float64(a.X-b.X)) + math.Abs(float64(a.Y-b.Y))); d > longest {
			longest, at = d, topoPoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2}
		}
	}
	return at
}
