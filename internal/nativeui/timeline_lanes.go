package nativeui

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/skyhook-io/radar/pkg/resourceid"
)

// The Timeline's lanes, as the web UI builds them (packages/k8s-ui/src/utils/
// resource-hierarchy.ts, navigation.ts and applications.ts): one lane per
// object, objects under what owns or serves them, and the members of one
// application under its header.

// timelineGrouping is how the lanes nest.
type timelineGrouping string

const (
	groupByApp   timelineGrouping = "app"
	groupByOwner timelineGrouping = "owner"
	groupFlat    timelineGrouping = "flat"
)

type timelineLane struct {
	id, kind, group, namespace, name string
	// resolved is set when the API group is known, ambiguous when two groups
	// have an object of this kind, namespace and name.
	resolved, ambiguous bool
	events              []*TimelineEvent
	children            []*timelineLane
	// all is the lane's events and its descendants', the most important last.
	all []*TimelineEvent

	// An application's header.
	app      bool
	appKey   string
	evidence string
	absent   bool
	// How the lane came where it is.
	structural, matchedByName, byContract bool

	score int
}

func isBuiltinAPIGroup(group string) bool {
	switch group {
	case "", "apps", "batch", "autoscaling", "policy",
		"networking.k8s.io", "storage.k8s.io", "scheduling.k8s.io",
		"coordination.k8s.io", "node.k8s.io", "discovery.k8s.io",
		"rbac.authorization.k8s.io", "admissionregistration.k8s.io",
		"authentication.k8s.io", "authorization.k8s.io", "certificates.k8s.io",
		"apiextensions.k8s.io", "apiregistration.k8s.io", "events.k8s.io",
		"flowcontrol.apiserver.k8s.io", "resource.k8s.io":
		return true
	}
	return false
}

// laneID names an object's lane. Only a custom resource's group is part of it.
func laneID(kind, group, namespace, name string) string {
	if !isBuiltinAPIGroup(group) {
		kind += "." + group
	}
	return laneKey(kind, namespace, name)
}

func laneKey(kind, namespace, name string) string { return kind + "/" + namespace + "/" + name }

type laneIdentity struct{ kind, group, namespace, name string }

func (i laneIdentity) key() string { return laneKey(i.kind, i.namespace, i.name) }

func parseLaneID(id string) (laneIdentity, bool) {
	parts := strings.SplitN(id, "/", 3)
	if len(parts) != 3 {
		return laneIdentity{}, false
	}
	kind, group, _ := strings.Cut(parts[0], ".")
	return laneIdentity{kind, group, parts[1], parts[2]}, true
}

// canonicalGroup is the group to compare a kind by: a built-in kind's own when
// none was recorded.
func canonicalGroup(kind, group string) string {
	if group != "" {
		return group
	}
	g, _ := builtinGroup(kind)
	return g
}

func builtinGroup(kind string) (string, bool) { return resourceid.BuiltinGroup(kind) }

// appMember is the application a lane belongs to.
type appMember struct{ key, name, evidence string }

type appIndex struct {
	byResource    map[string]appMember
	byUnqualified map[string]appMember
	byEvidence    map[string]appMember
	// resources keeps byResource's order, for the name match.
	resources []string
}

func buildAppIndex(rows []appRow) *appIndex {
	x := &appIndex{byResource: map[string]appMember{}, byUnqualified: map[string]appMember{}, byEvidence: map[string]appMember{}}
	add := func(id string, m appMember) {
		if _, ok := x.byResource[id]; !ok {
			x.byResource[id] = m
			x.resources = append(x.resources, id)
		}
	}
	for _, r := range rows {
		m := appMember{key: r.Key, name: r.Name}
		if r.Identity != nil {
			m.evidence = r.Identity.Evidence
		}
		for _, w := range r.Workloads {
			if w.Kind != "" && w.Name != "" {
				add(laneID(w.Kind, w.Group, w.Namespace, w.Name), m)
			}
		}
		if rel := r.Relationships; rel != nil {
			for _, refs := range [][]appResourceRef{rel.ServiceRefs, rel.IngressRefs, rel.RouteRefs, rel.ConfigRefs,
				rel.ScalerRefs, rel.StorageRefs, rel.PDBRefs, rel.NetworkPolicyRefs} {
				for _, ref := range refs {
					if ref.Kind != "" && ref.Name != "" {
						add(laneID(ref.Kind, ref.Group, ref.Namespace, ref.Name), m)
					}
				}
			}
		}
		if s := r.SourceRef; s != nil && s.Kind != "" && s.Name != "" {
			add(laneID(s.Kind, s.Group, s.Namespace, s.Name), m)
		}
		for _, k := range r.MatchKeys {
			if strings.HasPrefix(k, "name-stem:") {
				continue
			}
			if _, ok := x.byEvidence[k]; !ok {
				x.byEvidence[k] = m
			}
		}
	}
	ambiguous := map[string]bool{}
	for _, id := range x.resources {
		p, ok := parseLaneID(id)
		if !ok || ambiguous[p.key()] {
			continue
		}
		if _, seen := x.byUnqualified[p.key()]; seen {
			ambiguous[p.key()] = true
			delete(x.byUnqualified, p.key())
			continue
		}
		x.byUnqualified[p.key()] = x.byResource[id]
	}
	return x
}

// evidenceLabels are the labels an application is recognised by, the strongest
// first, with the prefix the server's match keys carry.
var evidenceLabels = [][2]string{
	{"helm", "helm.toolkit.fluxcd.io/name"},
	{"argo", "argocd.argoproj.io/instance"},
	{"instance", "app.kubernetes.io/instance"},
	{"part-of", "app.kubernetes.io/part-of"},
	{"name", "app.kubernetes.io/name"},
	{"app", "app"},
}

// member finds the application of a lane at the root, or none.
func (x *appIndex) member(l *timelineLane) (m appMember, structural, byName, ok bool) {
	if l.ambiguous {
		return appMember{}, false, false, false
	}
	if l.resolved {
		m, ok = x.byResource[l.id]
	} else {
		m, ok = x.byUnqualified[laneKey(l.kind, l.namespace, l.name)]
	}
	if ok {
		return m, true, false, true
	}
	for _, lab := range evidenceLabels {
		for _, e := range l.all {
			if v := e.Labels[lab[1]]; v != "" {
				if m, ok = x.byEvidence[lab[0]+":"+e.Namespace+":"+v]; ok {
					return m, false, false, true
				}
			}
		}
	}
	if m, ok = x.memberByName(l); ok {
		return m, false, true, true
	}
	return appMember{}, false, false, false
}

// memberByName matches a generated name against the workloads that generate
// such names. The longest wins; two applications matching equally match none.
func (x *appIndex) memberByName(l *timelineLane) (appMember, bool) {
	if l.kind != "Pod" && l.kind != "ReplicaSet" && l.kind != "Job" {
		return appMember{}, false
	}
	var best appMember
	bestLen, tie := -1, false
	for _, id := range x.resources {
		p, ok := parseLaneID(id)
		if !ok || p.namespace != l.namespace || !generatesNames(p.kind) || !generatedFrom(l.name, p.name) {
			continue
		}
		m := x.byResource[id]
		switch {
		case len(p.name) > bestLen:
			best, bestLen, tie = m, len(p.name), false
		case len(p.name) == bestLen && m.key != best.key:
			tie = true
		}
	}
	return best, bestLen >= 0 && !tie
}

func generatesNames(kind string) bool {
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Rollout":
		return true
	}
	return false
}

var nameSuffixSegment = regexp.MustCompile(`^[a-z0-9]{4,11}$`)

// generatedFrom reports whether name is parent with one or two generated
// segments after it. A generated suffix holds a digit; "canary" does not.
func generatedFrom(name, parent string) bool {
	suffix, ok := strings.CutPrefix(name, parent+"-")
	if !ok || !strings.ContainsFunc(suffix, unicode.IsDigit) {
		return false
	}
	segs := strings.Split(suffix, "-")
	return len(segs) <= 2 && !slices.ContainsFunc(segs, func(s string) bool { return !nameSuffixSegment.MatchString(s) })
}

// nameContracts are the names Kubernetes' own controllers give what they
// create. They place a child whose events were recorded without an owner.
var nameContracts = []struct {
	child   string
	parents []string
	suffix  *regexp.Regexp
}{
	{"Job", []string{"CronJob"}, regexp.MustCompile(`^\d+$`)},
	{"Pod", []string{"Job", "ReplicaSet"}, regexp.MustCompile(`^[a-z0-9]{5}$`)},
	{"ReplicaSet", []string{"Deployment"}, regexp.MustCompile(`^[a-z0-9]{8,10}$`)},
}

// ambiguousGroup stands for the group of a name two groups share. No API group
// can be this string, so such a lane never merges with a real one.
const ambiguousGroup = " ambiguous"

// laneBuilder holds the lanes while they are put together.
type laneBuilder struct {
	lanes     map[string]*timelineLane
	order     []*timelineLane
	groupOf   map[string]string // by group-less key, when exactly one is known
	ambiguous map[string]bool
	byKey     map[string]string // group-less key → the first lane's id
	parent    map[string]string
}

func (b *laneBuilder) add(l *timelineLane) *timelineLane {
	b.lanes[l.id] = l
	b.order = append(b.order, l)
	key := laneKey(l.kind, l.namespace, l.name)
	if _, ok := b.byKey[key]; !ok {
		b.byKey[key] = l.id
	}
	return l
}

// ref is the lane of an object named without its group, made if it has none.
func (b *laneBuilder) ref(i laneIdentity) *timelineLane {
	key := i.key()
	if b.ambiguous[key] {
		id := laneID(i.kind, ambiguousGroup, i.namespace, i.name)
		if l := b.lanes[id]; l != nil {
			return l
		}
		return b.add(&timelineLane{id: id, kind: i.kind, ambiguous: true, namespace: i.namespace, name: i.name})
	}
	if id, ok := b.byKey[key]; ok {
		return b.lanes[id]
	}
	group, known := b.groupOf[key]
	return b.add(&timelineLane{id: laneID(i.kind, group, i.namespace, i.name), kind: i.kind, group: group,
		resolved: known, namespace: i.namespace, name: i.name})
}

// exact is the lane with this id, made if it has none.
func (b *laneBuilder) exact(id string) *timelineLane {
	if l := b.lanes[id]; l != nil {
		return l
	}
	i, _ := parseLaneID(id)
	return b.add(&timelineLane{id: id, kind: i.kind, group: i.group, resolved: true, namespace: i.namespace, name: i.name})
}

// root follows the parents up. A lane on a cycle is its own root.
func (b *laneBuilder) root(id string) string {
	seen := map[string]bool{}
	for !seen[id] {
		seen[id] = true
		p, ok := b.parent[id]
		if !ok || b.lanes[p] == nil {
			break
		}
		id = p
	}
	return id
}

func (b *laneBuilder) reaches(from, target string) bool {
	seen := map[string]bool{}
	for from != "" && !seen[from] {
		if from == target {
			return true
		}
		seen[from] = true
		from = b.parent[from]
	}
	return false
}

func topoResourceKind(n TopoNode) string {
	if k, _ := n.Data["resourceKind"].(string); k != "" {
		return k
	}
	return n.Kind
}

func topoNodeGroup(n TopoNode) string {
	v, _ := n.Data["apiVersion"].(string)
	return apiGroup(v)
}

// buildLanes puts events into lanes, nested as grouping says. topo and apps may
// be missing while they load; the lanes then nest by the events' owners alone.
func buildLanes(events []*TimelineEvent, topo *Topology, apps *appIndex, grouping timelineGrouping) []*timelineLane {
	b := &laneBuilder{lanes: map[string]*timelineLane{}, groupOf: map[string]string{}, ambiguous: map[string]bool{},
		byKey: map[string]string{}, parent: map[string]string{}}

	laneOfNode := map[string]string{}
	nodes := map[string]TopoNode{}
	groups := map[string]map[string]bool{}
	note := func(key, group string) {
		if groups[key] == nil {
			groups[key] = map[string]bool{}
		}
		if isBuiltinAPIGroup(group) {
			group = ""
		}
		groups[key][group] = true
	}
	if topo != nil {
		for _, n := range topo.Nodes {
			ns, _ := n.Data["namespace"].(string)
			kind := topoResourceKind(n)
			group := topoNodeGroup(n)
			laneOfNode[n.ID], nodes[n.ID] = laneID(kind, group, ns, n.Name), n
			note(laneKey(kind, ns, n.Name), group)
		}
	}
	for _, e := range events {
		if (e.Kind == "Event" && e.Owner != nil) || e.APIVersion == "" {
			continue
		}
		note(laneKey(e.Kind, e.Namespace, e.Name), apiGroup(e.APIVersion))
	}
	for key, gs := range groups {
		if len(gs) > 1 {
			b.ambiguous[key] = true
			continue
		}
		for g := range gs {
			b.groupOf[key] = g
		}
	}

	// An Event object belongs to the object it is about.
	var about []*TimelineEvent
	for _, e := range events {
		if e.Kind == "Event" && e.Owner != nil {
			about = append(about, e)
			continue
		}
		i := laneIdentity{kind: e.Kind, namespace: e.Namespace, name: e.Name}
		var l *timelineLane
		if e.APIVersion == "" {
			l = b.ref(i)
		} else {
			group := apiGroup(e.APIVersion)
			id := laneID(e.Kind, group, e.Namespace, e.Name)
			if l = b.lanes[id]; l == nil {
				l = b.add(&timelineLane{id: id, kind: e.Kind, group: group, namespace: e.Namespace, name: e.Name})
			}
			l.resolved = true
			if l.group == "" {
				l.group = group
			}
		}
		l.events = append(l.events, e)
	}
	for _, e := range about {
		l := b.ref(laneIdentity{kind: e.Owner.Kind, namespace: e.Namespace, name: e.Owner.Name})
		l.events = append(l.events, e)
	}

	if grouping != groupFlat {
		b.nestByOwner()
		if topo != nil {
			b.nestByTopology(topo, nodes, laneOfNode, apps, grouping)
		}
		b.nestByName()
	}
	return b.assemble(apps, grouping)
}

func laneOwner(l *timelineLane) (kind, name string, ok bool) {
	for _, e := range l.events {
		if e.Owner != nil {
			return e.Owner.Kind, e.Owner.Name, true
		}
	}
	return "", "", false
}

func (b *laneBuilder) nestByOwner() {
	// b.ref may add the owner's lane, which is then visited too.
	for i := 0; i < len(b.order); i++ {
		l := b.order[i]
		kind, name, ok := laneOwner(l)
		if !ok || b.ambiguous[laneKey(kind, l.namespace, name)] {
			continue
		}
		b.parent[l.id] = b.ref(laneIdentity{kind: kind, namespace: l.namespace, name: name}).id
	}
}

func isGatewayRoute(kind string) bool {
	switch kind {
	case "HTTPRoute", "GRPCRoute", "TCPRoute", "TLSRoute", "UDPRoute":
		return true
	}
	return false
}

// attachesToTarget reports whether a "uses" edge files its source under the
// target: an autoscaler or a claim under its workload. Others point from many
// dependents at one thing they share, which does not own them.
func attachesToTarget(n TopoNode) bool {
	kind := topoResourceKind(n)
	switch canonicalGroup(kind, topoNodeGroup(n)) + "/" + kind {
	case "autoscaling/HorizontalPodAutoscaler", "autoscaling.k8s.io/VerticalPodAutoscaler",
		"keda.sh/ScaledObject", "keda.sh/ScaledJob", "/PersistentVolumeClaim":
		return true
	}
	return false
}

func (b *laneBuilder) nestByTopology(topo *Topology, nodes map[string]TopoNode, laneOfNode map[string]string, apps *appIndex, grouping timelineGrouping) {
	sameApp := func(x, y string) bool {
		if grouping != groupByApp || apps == nil {
			return false
		}
		a, ok := apps.byResource[x]
		other, ok2 := apps.byResource[y]
		return ok && ok2 && a.key == other.key
	}
	link := func(child, parent string) {
		if b.lanes[child] == nil || sameApp(child, parent) {
			return
		}
		if _, has := b.parent[child]; has {
			return
		}
		b.parent[child] = b.exact(parent).id
	}
	for _, e := range topo.Edges {
		src, dst := laneOfNode[e.Source], laneOfNode[e.Target]
		if src == "" || dst == "" || (b.lanes[src] == nil && b.lanes[dst] == nil) {
			continue
		}
		from, _ := parseLaneID(src)
		to, _ := parseLaneID(dst)
		switch e.Type {
		case "manages":
			// Management is not ownership by itself: the edge only says which
			// of the owners of that name the recorded one is.
			l := b.lanes[dst]
			if l == nil || sameApp(dst, src) {
				continue
			}
			if kind, name, ok := laneOwner(l); ok && kind == from.kind && name == from.name && l.namespace == from.namespace {
				b.parent[dst] = b.exact(src).id
			}
		case "exposes":
			link(dst, src)
		case "routes-to":
			switch {
			case from.kind == "Gateway" && isGatewayRoute(to.kind):
				link(dst, src)
			case (isGatewayRoute(from.kind) || from.kind == "Ingress") && to.kind == "Service":
				link(src, dst)
			case from.kind == "Service":
				link(dst, src)
			}
		case "configures":
			// A Flux source feeds many and keeps its own lane.
			if topoNodeGroup(nodes[e.Source]) != "source.toolkit.fluxcd.io" {
				link(src, dst)
			}
		case "protects":
			link(src, dst)
		case "uses":
			if attachesToTarget(nodes[e.Source]) {
				link(src, dst)
			}
		}
	}
}

func (b *laneBuilder) nestByName() {
	for _, l := range b.order {
		if _, has := b.parent[l.id]; has {
			continue
		}
		for _, k := range nameContracts {
			cut := strings.LastIndexByte(l.name, '-')
			if k.child != l.kind || cut <= 0 || !k.suffix.MatchString(l.name[cut+1:]) {
				continue
			}
			for _, kind := range k.parents {
				id := laneKey(kind, l.namespace, l.name[:cut])
				if id != l.id && b.lanes[id] != nil && !b.reaches(id, l.id) {
					b.parent[l.id], l.byContract = id, true
					break
				}
			}
		}
	}
}

func childKindRank(kind string) int {
	switch kind {
	case "Service", "Gateway", "KnativeService", "Broker", "Channel", "IngressRoute", "IngressRouteTCP", "IngressRouteUDP", "HTTPProxy":
		return 1
	case "HTTPRoute", "GRPCRoute", "TCPRoute", "TLSRoute", "UDPRoute", "Deployment", "Rollout", "StatefulSet", "DaemonSet",
		"KnativeRoute", "KnativeConfiguration", "Trigger", "TraefikService":
		return 2
	case "Job", "CronJob", "ReplicaSet", "KnativeRevision", "PingSource", "ApiServerSource", "ContainerSource", "SinkBinding",
		"Middleware", "MiddlewareTCP":
		return 3
	case "Pod":
		return 4
	case "ConfigMap", "Secret":
		return 5
	}
	return 10
}

func latestMs(events []*TimelineEvent) int64 {
	var t int64
	for _, e := range events {
		t = max(t, e.ms())
	}
	return t
}

func sortChildrenDeep(l *timelineLane) {
	latest := make(map[*timelineLane]int64, len(l.children))
	for _, c := range l.children {
		latest[c] = latestMs(c.events)
	}
	slices.SortStableFunc(l.children, func(a, b *timelineLane) int {
		if d := childKindRank(a.kind) - childKindRank(b.kind); d != 0 {
			return d
		}
		return int(min(max(latest[b]-latest[a], -1), 1))
	})
	for _, c := range l.children {
		sortChildrenDeep(c)
	}
}

// subtreeEvents is a lane's events and its descendants', each once, in the
// order they are painted.
func subtreeEvents(l *timelineLane) []*TimelineEvent {
	var out []*TimelineEvent
	seen := map[string]bool{}
	var walk func(*timelineLane)
	walk = func(l *timelineLane) {
		for _, e := range l.events {
			if !seen[e.ID] {
				seen[e.ID] = true
				out = append(out, e)
			}
		}
		for _, c := range l.children {
			walk(c)
		}
	}
	walk(l)
	sortForPainting(out)
	return out
}

func sortForPainting(events []*TimelineEvent) {
	slices.SortStableFunc(events, func(a, b *TimelineEvent) int { return paintRank(a) - paintRank(b) })
}

func paintRank(e *TimelineEvent) int {
	switch {
	case e.problematic():
		return 3
	case e.EventType == "delete":
		return 2
	case e.EventType == "add":
		return 1
	}
	return 0
}

func (b *laneBuilder) assemble(apps *appIndex, grouping timelineGrouping) []*timelineLane {
	child := map[string]bool{}
	for _, l := range b.order {
		p, has := b.parent[l.id]
		if !has || b.lanes[p] == nil || b.root(l.id) == l.id {
			continue
		}
		b.lanes[p].children = append(b.lanes[p].children, l)
		child[l.id] = true
	}
	var top []*timelineLane
	for _, l := range b.order {
		if child[l.id] {
			continue
		}
		sortChildrenDeep(l)
		l.all = subtreeEvents(l)
		top = append(top, l)
	}
	if grouping != groupByApp || apps == nil {
		return top
	}

	owner := map[*timelineLane]appMember{}
	members := map[string][]*timelineLane{}
	for _, l := range top {
		m, structural, byName, ok := apps.member(l)
		if !ok {
			continue
		}
		l.structural, l.matchedByName = structural, byName
		owner[l] = m
		members[m.key] = append(members[m.key], l)
	}
	var out []*timelineLane
	placed := map[string]bool{}
	for _, l := range top {
		m, ok := owner[l]
		if !ok || len(members[m.key]) < 2 {
			out = append(out, l)
			continue
		}
		if !placed[m.key] {
			placed[m.key] = true
			out = append(out, appLane(m, members[m.key]))
		}
	}
	return out
}

func appLane(m appMember, members []*timelineLane) *timelineLane {
	l := &timelineLane{id: "app:" + m.key, kind: "AppGroup", app: true, appKey: m.key, name: m.name, evidence: m.evidence, children: members}
	same := true
	for _, c := range members {
		switch {
		case c.namespace == "":
		case l.namespace == "":
			l.namespace = c.namespace
		case l.namespace != c.namespace:
			same = false
		}
	}
	if !same {
		l.namespace = ""
	}
	l.all = subtreeEvents(l)
	return l
}

// collisionKey is what two lanes of different API groups can share.
func (l *timelineLane) collisionKey() string { return laneKey(l.kind, l.namespace, l.name) }

func collidingLanes(lanes []*timelineLane) map[string]bool {
	seen, out := map[string]bool{}, map[string]bool{}
	walkLanes(lanes, func(l *timelineLane) {
		if l.app {
			return
		}
		k := l.collisionKey()
		if seen[k] {
			out[k] = true
		}
		seen[k] = true
	})
	return out
}

func walkLanes(lanes []*timelineLane, fn func(*timelineLane)) {
	for _, l := range lanes {
		fn(l)
		walkLanes(l.children, fn)
	}
}

// trackEvents is what a lane paints on its own row: everything below it while
// it is collapsed, only its own once its children show theirs.
func (l *timelineLane) trackEvents(expanded bool) []*TimelineEvent {
	if len(l.children) > 0 && !expanded {
		return l.everything()
	}
	return l.events
}

func (l *timelineLane) everything() []*TimelineEvent {
	if l.all == nil {
		l.all = subtreeEvents(l)
	}
	return l.all
}

func (l *timelineLane) activeIn(r msRange) bool {
	return slices.ContainsFunc(l.everything(), func(e *TimelineEvent) bool { return r.holds(e.ms()) })
}

// PinnedLane is a pin, as it is kept for the next start: an object, or an
// application when AppKey is set.
type PinnedLane struct {
	ID        string `json:"id"`
	Kind      string `json:"kind,omitempty"`
	Group     string `json:"group,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	AppKey    string `json:"appKey,omitempty"`
}

func pinOf(l *timelineLane) PinnedLane {
	if l.app {
		return PinnedLane{ID: l.id, Name: l.name, AppKey: l.appKey}
	}
	return PinnedLane{ID: l.id, Kind: l.kind, Group: canonicalGroup(l.kind, l.group), Namespace: l.namespace, Name: l.name}
}

func (p PinnedLane) same(o PinnedLane) bool {
	if p.AppKey != "" || o.AppKey != "" {
		return p.AppKey == o.AppKey
	}
	return p.Kind == o.Kind && p.Namespace == o.Namespace && p.Name == o.Name &&
		canonicalGroup(p.Kind, p.Group) == canonicalGroup(o.Kind, o.Group)
}

func togglePin(pins []PinnedLane, p PinnedLane) []PinnedLane {
	if i := slices.IndexFunc(pins, p.same); i >= 0 {
		return slices.Delete(slices.Clone(pins), i, i+1)
	}
	return append(slices.Clone(pins), p)
}

// splitPinned takes the pinned lanes out of the others: rows holds one for
// every pin, in the pins' order, an empty one where nothing happened to it.
func splitPinned(lanes []*timelineLane, pins []PinnedLane) (rows, rest []*timelineLane, pinned map[string]bool) {
	pinned = map[string]bool{}
	if len(pins) == 0 {
		return nil, lanes, pinned
	}
	found := make([]*timelineLane, len(pins))
	walkLanes(lanes, func(l *timelineLane) {
		if l.ambiguous {
			return
		}
		for i, p := range pins {
			if found[i] == nil && p.same(pinOf(l)) {
				found[i] = l
			}
		}
	})
	covered := map[string]bool{}
	for i, p := range pins {
		if p.AppKey != "" && found[i] != nil {
			walkLanes(found[i].children, func(l *timelineLane) { covered[l.id] = true })
		}
	}
	for i, p := range pins {
		l := found[i]
		switch {
		case l == nil && p.AppKey != "":
			l = &timelineLane{id: p.ID, kind: "AppGroup", app: true, absent: true, appKey: p.AppKey, name: p.Name}
		case l == nil:
			l = &timelineLane{id: p.ID, kind: p.Kind, group: p.Group, resolved: true, namespace: p.Namespace, name: p.Name}
		case covered[l.id]:
			pinned[l.id] = true
			continue
		}
		pinned[l.id] = true
		l.everything()
		rows = append(rows, l)
	}
	for _, l := range lanes {
		if l = withoutPinned(l, pinned); l != nil {
			rest = append(rest, l)
		}
	}
	return rows, rest, pinned
}

func withoutPinned(l *timelineLane, pinned map[string]bool) *timelineLane {
	if pinned[l.id] {
		return nil
	}
	var kept []*timelineLane
	changed := false
	for _, c := range l.children {
		k := withoutPinned(c, pinned)
		changed = changed || k != c
		if k != nil {
			kept = append(kept, k)
		}
	}
	if !changed {
		return l
	}
	if len(kept) == 0 && len(l.events) == 0 {
		return nil
	}
	cp := *l
	cp.children, cp.all = kept, nil
	cp.everything()
	return &cp
}
