package nativeui

import (
	"context"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	topoMinZoom = 0.1
	topoMaxZoom = 2
	// Above this many namespaces the drawing starts with every one collapsed.
	topoChipsAbove   = 5
	auditBadgeMaxAge = 30 * time.Second
)

// topoCamera maps the drawing to the pane: a point p is drawn at p*Z + X, Y.
type topoCamera struct{ X, Y, Z float32 }

func (cam topoCamera) rect(r ui.Rect) ui.Rect {
	return ui.Rect{X: r.X*cam.Z + cam.X, Y: r.Y*cam.Z + cam.Y, W: r.W * cam.Z, H: r.H * cam.Z}
}

// zoomAt zooms by factor and keeps the point of the drawing under (x, y).
func (cam topoCamera) zoomAt(factor, x, y float32) topoCamera {
	z := min(max(cam.Z*factor, topoMinZoom), topoMaxZoom)
	return topoCamera{x - (x-cam.X)*z/cam.Z, y - (y-cam.Y)*z/cam.Z, z}
}

// fitCamera shows r whole, with the web UI's margin around it.
func fitCamera(r ui.Rect, w, h, most float32) topoCamera {
	const padding = 0.15
	if r.W <= 0 || r.H <= 0 || w <= 0 || h <= 0 {
		return topoCamera{Z: 1}
	}
	z := min(max(min(w/(r.W*(1+padding)), h/(r.H*(1+padding))), topoMinZoom), most)
	return topoCamera{w/2 - (r.X+r.W/2)*z, h/2 - (r.Y+r.H/2)*z, z}
}

// topoView is the Topology page.
type topoView struct {
	object   bool   // one object's own graph, on its page: drawn whole, without filters
	view     string // resources, traffic or fleet
	mode     string // how it groups
	policies bool
	paused   bool
	missed   bool // a change came while paused

	data    Topology
	err     error
	loaded  bool
	loading bool
	gen     int
	nsKey   string // the pick the levels and the grouping belong to
	nsKnown bool

	hidden   map[string]bool
	rsChosen bool
	expanded map[string]bool // the pod groups drawn Pod by Pod
	levels   map[string]topoLevel
	chips    bool // groups without a level of their own are collapsed
	decided  bool

	nodes []TopoNode // what the filters leave
	scene topoScene

	cam        topoCamera
	panned     float32 // how far the drag under way has gone
	held       bool    // a press holds the drawing in this frame
	heldBefore bool
	paneW      float32
	paneH      float32
	fit        bool // show everything once the pane has a size
	focusGroup string
	focusNode  string

	filtersOpen bool
	asking      string // the kind "Show Anyway" is asked about
	confirmed   map[string]bool
	groupOpen   bool
	legendOpen  bool
	warnOpen    bool
	nsQuery     string

	search topoSearch
	export topoExport

	audit   map[string]auditBadge
	auditAt time.Time
	auditNS string

	promotable map[string]bool // Rollouts the user may promote; absent while unknown
	promote    *topoPromote
}

type topoSearch struct {
	open  bool
	focus bool
	query string
	index int
	hover string // the row the pointer last came onto: one that only scrolled under it is not picked
	input ui.Handle
}

// topoPromote asks before a Rollout waiting for approval moves on.
type topoPromote struct {
	namespace, name string
	act             nodeActivity
	open, busy      bool
	err             error
}

func newTopoView() *topoView {
	tv := &topoView{
		view: topoResources, mode: groupNamespace, filtersOpen: true, fit: true, cam: topoCamera{Z: 1},
		hidden: map[string]bool{}, expanded: map[string]bool{}, levels: map[string]topoLevel{},
		confirmed: map[string]bool{}, promotable: map[string]bool{},
	}
	for _, k := range topoHiddenByDefault {
		tv.hidden[k] = true
	}
	return tv
}

// loadTopology reads the graph. While updates are paused it only notes that
// something changed, unless what is asked for changed too.
func (a *App) loadTopology() {
	tv := a.topo
	nss := a.selectedNamespaces()
	key := strings.Join(nss, ",")
	if !tv.nsKnown || key != tv.nsKey {
		// A pick of namespaces has few enough objects to draw without frames
		// around them; every namespace has not.
		if len(nss) == 0 && tv.mode == groupNone {
			tv.mode = groupNamespace
		} else if len(nss) > 0 && tv.mode == groupNamespace {
			tv.mode = groupNone
		}
		tv.nsKey, tv.nsKnown = key, true
		tv.resetLevels()
	} else if tv.paused && tv.loaded {
		tv.missed = true
		return
	}
	a.fetchTopology()
}

func (a *App) fetchTopology() {
	tv := a.topo
	tv.gen++
	gen, nss := tv.gen, a.selectedNamespaces()
	view := cond(tv.view == topoTraffic, topoTraffic, topoResources)
	policies := tv.policies
	tv.loading, tv.missed = true, false
	go func() {
		t, err := a.client.Topology(context.Background(), view, nss, policies)
		a.post(func() {
			if gen != tv.gen {
				return
			}
			tv.loading, tv.loaded = false, true
			tv.err = err
			if err != nil {
				log.Printf("[nativeui] Failed to read the topology: %v", err)
				return
			}
			tv.data = t
			a.arrangeTopology(tv)
			a.askPromotable(tv)
		})
	}()
	a.loadAuditBadges(nss)
}

// resetLevels forgets which groups are collapsed, for a drawing of other
// objects or in other groups.
func (tv *topoView) resetLevels() {
	clear(tv.levels)
	tv.decided, tv.chips, tv.fit = false, false, true
}

func (a *App) topoFilter() topoFilter {
	tv := a.topo
	return topoFilter{view: tv.view, hidden: tv.hidden, rsChosen: tv.rsChosen, namespaces: a.selectedNamespaces()}
}

func (tv *topoView) level(group string) topoLevel {
	if l, ok := tv.levels[group]; ok {
		return l
	}
	return cond(tv.chips, levelChip, levelFull)
}

// arrangeTopology filters, groups and places the objects read. What the user
// looks at stays where it is on the screen.
func (a *App) arrangeTopology(tv *topoView) {
	nodes, edges, single := tv.data.Nodes, tv.data.Edges, true
	if !tv.object {
		nodes, edges = a.topoFilter().apply(tv.data)
		single = len(a.selectedNamespaces()) == 1
	}
	tv.nodes = nodes
	for _, id := range slices.Sorted(maps.Keys(tv.expanded)) {
		nodes, edges = expandPodGroup(nodes, edges, id)
	}
	if !tv.decided && len(nodes) > 0 {
		names := map[string]bool{}
		if tv.mode == groupNamespace && tv.view != topoFleet {
			for _, n := range nodes {
				if ns := n.namespace(); ns != "" {
					names[ns] = true
				}
			}
		}
		tv.chips, tv.decided = len(names) > topoChipsAbove, true
	}
	anchor, was, anchored := tv.anchor()
	tv.scene = buildScene(nodes, edges, sceneOptions{view: tv.view, mode: tv.mode, single: single, level: tv.level})
	if anchored && !tv.fit {
		if now, ok := tv.scene.find(anchor); ok {
			tv.cam.X += (was.X - now.X) * tv.cam.Z
			tv.cam.Y += (was.Y - now.Y) * tv.cam.Z
		}
	}
}

// anchor is the object or group nearest to the middle of the pane.
func (tv *topoView) anchor() (string, ui.Rect, bool) {
	best, at, found := "", ui.Rect{}, false
	var near float32
	try := func(id string, r ui.Rect) {
		s := tv.cam.rect(r)
		dx, dy := s.X+s.W/2-tv.paneW/2, s.Y+s.H/2-tv.paneH/2
		if d := dx*dx + dy*dy; !found || d < near {
			best, at, near, found = id, r, d, true
		}
	}
	for _, n := range tv.scene.nodes {
		try(n.ID, n.rect)
	}
	if !found {
		for _, g := range tv.scene.groups {
			try("group:"+g.key, g.rect)
		}
	}
	return best, at, found
}

func (s *topoScene) find(id string) (ui.Rect, bool) {
	for _, n := range s.nodes {
		if n.ID == id {
			return n.rect, true
		}
	}
	if key, ok := strings.CutPrefix(id, "group:"); ok {
		for _, g := range s.groups {
			if g.key == key {
				return g.rect, true
			}
		}
	}
	return ui.Rect{}, false
}

// aimTopology moves the view to what was asked for once the pane has a size.
func (a *App) aimTopology(tv *topoView) {
	if tv.paneW <= 0 || tv.paneH <= 0 || len(tv.scene.nodes)+len(tv.scene.groups) == 0 {
		return
	}
	switch {
	case tv.focusNode != "":
		if r, ok := tv.scene.find(tv.focusNode); ok {
			const z = 1.2
			tv.cam = topoCamera{tv.paneW/2 - (r.X+r.W/2)*z, tv.paneH/2 - (r.Y+r.H/2)*z, z}
		}
	case tv.focusGroup != "":
		if r, ok := tv.scene.find("group:" + tv.focusGroup); ok {
			tv.cam = fitCamera(r, tv.paneW, tv.paneH, 1.5)
		}
	case tv.fit:
		// Clear of the bars along the top.
		bars := float32(0)
		if !tv.object {
			_, bars = a.topoBars()
		}
		tv.cam = fitCamera(tv.scene.bounds, tv.paneW, tv.paneH-bars, topoMaxZoom)
		tv.cam.Y += bars
	}
	tv.fit, tv.focusNode, tv.focusGroup = false, "", ""
}

func (a *App) setTopoView(view string) {
	tv := a.topo
	if tv.view == view {
		return
	}
	// Fleet draws the same objects as Resources, fewer of them.
	same := (tv.view == topoTraffic) == (view == topoTraffic)
	tv.view = view
	if view == topoFleet {
		tv.mode = groupNamespace
	}
	tv.resetLevels()
	if same && tv.loaded && tv.err == nil {
		a.arrangeTopology(tv)
		return
	}
	a.fetchTopology()
}

func (a *App) setTopoGrouping(mode string) {
	tv := a.topo
	if tv.mode != mode {
		tv.mode = mode
		tv.resetLevels()
		a.arrangeTopology(tv)
	}
}

func (a *App) setTopoPaused(paused bool) {
	tv := a.topo
	tv.paused = paused
	if !paused && tv.missed {
		a.fetchTopology()
	}
}

func (a *App) setGroupLevel(tv *topoView, group string, l topoLevel) {
	tv.levels[group] = l
	a.arrangeTopology(tv)
	tv.focusGroup = group
}

func (a *App) setAllLevels(l topoLevel) {
	tv := a.topo
	clear(tv.levels)
	for _, g := range tv.scene.groups {
		tv.levels[g.key] = l
	}
	tv.chips = l == levelChip
	tv.fit = true
	a.arrangeTopology(tv)
}

func (a *App) togglePodGroup(tv *topoView, id string) {
	if tv.expanded[id] {
		delete(tv.expanded, id)
	} else {
		tv.expanded[id] = true
	}
	a.arrangeTopology(tv)
}

// replicaSetsShown is whether the sidebar reads ReplicaSets as on: the kind
// is, or every one in view stands alone and so is drawn anyway.
func (tv *topoView) replicaSetsShown(nodes []TopoNode) bool {
	if !tv.hidden["ReplicaSet"] {
		return true
	}
	if tv.rsChosen || tv.view == topoFleet {
		return false
	}
	any := false
	for _, n := range nodes {
		if n.Kind == "ReplicaSet" {
			if n.Data["standalone"] != true {
				return false
			}
			any = true
		}
	}
	return any
}

func (a *App) toggleTopoKind(kind string, shown bool) {
	tv := a.topo
	if kind == "ReplicaSet" {
		tv.rsChosen = true
	}
	if shown {
		tv.hidden[kind] = true
	} else {
		delete(tv.hidden, kind)
	}
	a.arrangeTopology(tv)
}

func (a *App) showAllKinds(kinds []string, show bool) {
	tv := a.topo
	tv.rsChosen = true
	clear(tv.hidden)
	if !show {
		for _, k := range kinds {
			tv.hidden[k] = true
		}
	}
	tv.fit = true
	a.arrangeTopology(tv)
}

// openTopoNode opens the object of a node. Internet and a group of Pods stand
// for no object.
func (a *App) openTopoNode(n TopoNode) {
	if n.Kind == "Internet" || (n.Kind == "PodGroup" && topoNodeGroup(n) == "") {
		return
	}
	a.openRef(topoResourceKind(n), topoNodeGroup(n), n.namespace(), n.Name)
}

// topoSelected is the node of the object open beside the drawing.
func (a *App) topoSelected() string {
	d := a.detail
	if d == nil {
		return ""
	}
	found := ""
	for _, n := range a.topo.scene.nodes {
		if n.Name != d.name || n.namespace() != d.namespace || topoResourceKind(n.TopoNode) != d.item.Kind {
			continue
		}
		if g := topoNodeGroup(n.TopoNode); g == d.item.Group {
			return n.ID
		} else if g == "" {
			found = n.ID
		}
	}
	return found
}

const topoSearchLimit = 10

// topoMatches are the objects drawn that the search finds, and how many more
// the view hides.
func (tv *topoView) topoMatches() ([]TopoNode, int) {
	q := strings.ToLower(strings.TrimSpace(tv.search.query))
	if q == "" {
		return nil, 0
	}
	var out []TopoNode
	shown := map[string]bool{}
	for _, n := range tv.nodes {
		shown[n.ID] = true
		if len(out) < topoSearchLimit && n.Kind != "Internet" && matchesTopoQuery(n, q) {
			out = append(out, n)
		}
	}
	if len(out) > 0 {
		return out, 0
	}
	hidden := 0
	for _, n := range tv.data.Nodes {
		if !shown[n.ID] && matchesTopoQuery(n, q) {
			hidden++
		}
	}
	return nil, hidden
}

func (tv *topoView) openSearch() { tv.search.open, tv.search.focus = true, true }

func (tv *topoView) closeSearch() { tv.search = topoSearch{} }

// goToNode shows a node, opening the group it is hidden in, and its object.
func (a *App) goToNode(n TopoNode) {
	tv := a.topo
	tv.closeSearch()
	for _, g := range tv.scene.groups {
		if g.level != levelFull && slices.ContainsFunc(g.member, func(m TopoNode) bool { return m.ID == n.ID }) {
			tv.levels[g.key] = levelFull
			a.arrangeTopology(tv)
			break
		}
	}
	tv.focusNode = n.ID
	a.openTopoNode(n)
}

func (a *App) loadAuditBadges(nss []string) {
	tv := a.topo
	key := strings.Join(nss, ",")
	if tv.auditNS == key && time.Since(tv.auditAt) < auditBadgeMaxAge {
		return
	}
	tv.auditAt, tv.auditNS = time.Now(), key
	go func() {
		r, err := a.client.AuditBadges(context.Background(), nss)
		a.post(func() {
			if err != nil {
				// The graph is whole without the badges.
				log.Printf("[nativeui] Failed to read the audit badges: %v", err)
				return
			}
			if tv.auditNS == key {
				tv.audit = auditBadges(r)
			}
		})
	}()
}

func rolloutPath(ns, name, what string) string {
	return "/rollouts/" + url.PathEscape(ns) + "/" + url.PathEscape(name) + "/" + what
}

// askPromotable asks, once per Rollout waiting for approval, whether the user
// may promote it.
func (a *App) askPromotable(tv *topoView) {
	for _, n := range tv.data.Nodes {
		key := n.namespace() + "/" + n.Name
		if _, asked := tv.promotable[key]; asked || topoActivity(n, time.Now()).gate == "" {
			continue
		}
		tv.promotable[key] = false
		ns, name := n.namespace(), n.Name
		go func() {
			var out struct {
				Promote     bool `json:"promote"`
				Terminating bool `json:"terminating"`
			}
			err := a.client.do(context.Background(), http.MethodGet, rolloutPath(ns, name, "capabilities"), nil, &out)
			a.post(func() {
				if err != nil {
					log.Printf("[nativeui] Failed to read what can be done to Rollout %s/%s: %v", ns, name, err)
					delete(tv.promotable, key)
					return
				}
				tv.promotable[key] = out.Promote && !out.Terminating
			})
		}()
	}
}

func (a *App) askPromote(tv *topoView, n TopoNode, act nodeActivity) {
	tv.promote = &topoPromote{namespace: n.namespace(), name: n.Name, act: act, open: true}
}

func (a *App) runPromote(tv *topoView) {
	pr := tv.promote
	pr.busy, pr.err = true, nil
	go func() {
		// The gate is the pause the card showed: the server refuses once the
		// Rollout no longer waits there.
		err := a.client.send(context.Background(), http.MethodPost, rolloutPath(pr.namespace, pr.name, "promote"), nil, map[string]string{"gate": pr.act.gate}, nil)
		a.post(func() {
			pr.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to promote Rollout %s/%s: %v", pr.namespace, pr.name, err)
				pr.err = err
				return
			}
			pr.open = false
			a.notice = "Promoted " + pr.name
			if tv.object {
				a.loadDetailGraph()
				return
			}
			a.fetchTopology()
		})
	}()
}
