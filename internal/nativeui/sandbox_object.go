package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The page and drawer of a Sandbox, SandboxClaim or SandboxWarmPool
// (web/src/components/agentsandbox/AgentSandboxSummary.tsx): what they read,
// and the rules their facts follow.

// sbObjKinds are the kinds with a composed Overview, and their list's name.
var sbObjKinds = map[string]string{
	sandboxGroup + "/Sandbox": "Sandboxes", sandboxExtGroup + "/SandboxClaim": "Claims", sandboxExtGroup + "/SandboxWarmPool": "Warm pools",
}

func isSandboxObject(item KindItem) bool { return sbObjKinds[item.Group+"/"+item.Kind] != "" }

// sbObject is what the open object's screens hold.
type sbObject struct {
	context string
	gen     int // of the object's own read
	due     map[string]time.Time

	ws      loaded[sandboxWorkspace] // the summary of the object's namespace
	server  *sandboxServer
	podName string
	pod     loaded[ResourceRead]

	// A warm pool's namespace, and what the controller said of the pool.
	sandboxes, claims sbScreenList
	events            loaded[[]TimelineEvent]

	pool    sbObjPool
	poolKey string
}

func (a *App) sbObj(d *detailState) *sbObject {
	o, _ := d.live.(*sbObject)
	if o == nil || o.context != a.context {
		o = &sbObject{context: a.context, due: map[string]time.Time{}}
		o.sandboxes.served, o.claims.served = true, true
		d.live = o
	}
	return o
}

// pollSandboxObject reads what the open object's screens need, while they are
// drawn.
func (a *App) pollSandboxObject(c *ui.Context, d *detailState) {
	if !isSandboxObject(d.item) {
		return
	}
	o := a.sbObj(d)
	if a.switching() || d.namespace == "" || !d.loaded || d.err != nil {
		return
	}
	c.After(homeStep)
	if o.gen != d.gen {
		o.gen = d.gen
		delete(o.due, "pod")
	}
	ns, name := d.namespace, d.name
	pollRead(a, o.due, "ws", &o.ws, sandboxInterval, func(ctx context.Context) (sandboxWorkspace, error) {
		return a.client.AgentSandboxWorkspace(ctx, []string{ns})
	}, func() {
		if o.ws.ok {
			o.server = sandboxServerReadings(&o.ws.data)
		}
	})
	switch d.item.Kind {
	case "Sandbox":
		pod := ""
		if one := sbObjPods(d.read.Relationships).one(); one != nil {
			pod = one.Name
			a.capsFor(ns)
		}
		if o.podName != pod {
			o.podName = pod
			o.pod = loaded[ResourceRead]{gen: o.pod.gen + 1} // an answer still on its way is another Pod's
			delete(o.due, "pod")
		}
		if pod != "" {
			pollRead(a, o.due, "pod", &o.pod, sandboxInterval, func(ctx context.Context) (ResourceRead, error) {
				return a.client.GetResource(ctx, "pods", "", ns, pod)
			}, nil)
		}
	case "SandboxWarmPool":
		retry := func(key string, l *sbScreenList) func() {
			return func() {
				if sbScreenStillLoading(l.err) {
					o.due[key] = time.Now().Add(2 * time.Second)
				}
			}
		}
		pollRead(a, o.due, "sandboxes", &o.sandboxes.loaded, sandboxInterval, func(ctx context.Context) (sbScreenAnswer, error) {
			return a.client.sbObjList(ctx, "sandboxes", sandboxGroup, ns)
		}, retry("sandboxes", &o.sandboxes))
		pollRead(a, o.due, "claims", &o.claims.loaded, sandboxInterval, func(ctx context.Context) (sbScreenAnswer, error) {
			return a.client.sbObjList(ctx, "sandboxclaims", sandboxExtGroup, ns)
		}, retry("claims", &o.claims))
		pollRead(a, o.due, "events", &o.events, 15*time.Second, func(ctx context.Context) ([]TimelineEvent, error) {
			return a.client.sbObjEvents(ctx, "SandboxWarmPool", sandboxExtGroup, ns, name)
		}, nil)
	}
}

func (c *Client) sbObjList(ctx context.Context, plural, group, namespace string) (sbScreenAnswer, error) {
	l, err := c.ListResources(ctx, plural, group, []string{namespace})
	out := sbScreenAnswer{cov: l.Coverage}
	for _, o := range l.Items {
		out.items = append(out.items, bkUnstructured(o))
	}
	return out, err
}

func (c *Client) sbObjEvents(ctx context.Context, kind, group, namespace, name string) ([]TimelineEvent, error) {
	var out []TimelineEvent
	err := c.do(ctx, http.MethodGet, "/changes", url.Values{"namespace": {namespace}, "kind": {kind}, "name": {name}, "group": {group},
		"include_managed": {"true"}, "since": {time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)}, "sources": {"k8s_event"}, "limit": {"500"}}, &out)
	return out, err
}

// podNow is the Sandbox's only Pod as last read, nil until it was.
func (o *sbObject) podNow() map[string]any {
	if !o.pod.ok || o.podName == "" || str(o.pod.data.Resource, "metadata", "name") != o.podName {
		return nil
	}
	return o.pod.data.Resource
}

// sbObjLogs is whether the caller may read the logs of Pods in a namespace,
// false until that is known.
func (a *App) sbObjLogs(namespace string) bool {
	caps := a.capsFor(namespace)
	return caps != nil && caps.Logs
}

// ---- The server's rows about an object

// sbObjReadings are the rows about the object itself, or where it has none
// the rows that fold it in: a warm pool's reserve row names its sandboxes that
// are not ready, the controller's row the Sandboxes waiting on it, and a
// Sandbox's row stands for the claim it belongs to.
func sbObjReadings(w *sandboxWorkspace, kind, ns, name string) (own, folded []agentsandbox.Attention) {
	same := func(r agentsandbox.Ref) bool { return r.Kind == kind && r.Namespace == ns && r.Name == name }
	for _, r := range w.Attention {
		if same(r.Subject) {
			own = append(own, r)
		}
	}
	if len(own) > 0 {
		return own, nil
	}
	for _, r := range w.Attention {
		if r.Related != nil && slices.ContainsFunc(r.Related.Refs, same) ||
			kind == "SandboxClaim" && slices.ContainsFunc(r.Relations, func(x agentsandbox.Relation) bool { return x.Role == "owner" && same(x.Ref) }) {
			folded = append(folded, r)
		}
	}
	return nil, folded
}

// sbObjProblem is a row as its callout shows it.
type sbObjProblem struct {
	row     agentsandbox.Attention
	detail  string
	next    string
	lead    string
	related []agentsandbox.Ref
}

// sbObjProblemOf leaves out the Pod the server guessed by name, which the Pod
// row links as owned, except for a refused suspension, whose Pod is foreign.
// There the command has a place of its own, so the next step loses it.
func sbObjProblemOf(r agentsandbox.Attention, pod map[string]any) sbObjProblem {
	x := sbObjProblem{row: r, detail: sandboxCalloutDetail(r), next: r.NextStep}
	if r.Related != nil {
		x.lead, x.related = r.Related.Lead, r.Related.Refs
	}
	if r.Rule == agentsandbox.RuleSuspensionBlocked {
		if r.Command != "" {
			x.next = strings.Replace(x.next, " ("+r.Command+")", "", 1)
		}
		return x
	}
	x.related = slices.DeleteFunc(slices.Clone(x.related), func(r agentsandbox.Ref) bool { return r.Kind == "Pod" })
	if r.Subject.Kind == "Sandbox" && r.Rule == agentsandbox.RuleFailed {
		x.next = orDefault(sbObjImageNextStep(r.Reason, pod), x.next)
		if sbObjLogReason(r.Reason) {
			x.detail = strings.TrimSpace(sbObjExit(pod) + " " + x.detail)
		}
	}
	return x
}

func sbObjLogReason(reason string) bool { return reason == "PodFailed" || reason == "CrashLoopBackOff" }

func sbObjStatuses(pod map[string]any) []map[string]any {
	return append(list(pod, "status", "initContainerStatuses"), list(pod, "status", "containerStatuses")...)
}

// sbObjExit is the first container of a Pod that exited with an error.
func sbObjExit(pod map[string]any) string {
	for _, cs := range sbObjStatuses(pod) {
		path := []string{"state", "terminated"}
		if _, ok := dig(cs, path...).(map[string]any); !ok {
			path[0] = "lastState"
		}
		code, ok := num(cs, append(path, "exitCode")...)
		if !ok || code == 0 {
			continue
		}
		who, reason := "Container", str(cs, append(path, "reason")...)
		if n := str(cs, "name"); n != "" {
			who = `Container "` + n + `"`
		}
		return fmt.Sprintf("%s exited with code %d%s.", who, code, cond(reason != "", " ("+reason+")", ""))
	}
	return ""
}

// sbObjRegistryDNS mirrors pkg/agentsandbox's registryDNSFailure; the vectors
// in its testdata hold both.
var sbObjRegistryDNS = regexp.MustCompile(`(?i)no such host|server misbehaving|\blookup \S+ on \S+`)

const sbObjRegistryDNSNext = "Check the registry hostname in the Pod template’s image, and that the nodes’ DNS resolves it"

// sbObjImageNextStep is the next step the Pod's pull errors give evidence
// for, only when every container that can't pull says the same.
func sbObjImageNextStep(reason string, pod map[string]any) string {
	pulling := func(s string) bool { return s == "ImagePullBackOff" || s == "ErrImagePull" }
	if !pulling(reason) {
		return ""
	}
	next := ""
	for _, cs := range sbObjStatuses(pod) {
		if !pulling(str(cs, "state", "waiting", "reason")) {
			continue
		}
		if !sbObjRegistryDNS.MatchString(str(cs, "state", "waiting", "message")) {
			return ""
		}
		next = sbObjRegistryDNSNext
	}
	return next
}

// ---- The Sandbox's Pod, owner and containers

// sbObjPodAnswer is which Pods name a Sandbox as their owner. none is said
// only when every Pod the caller may read was checked.
type sbObjPodAnswer struct {
	pods []Ref
	none bool
}

func (x sbObjPodAnswer) one() *Ref {
	if len(x.pods) != 1 {
		return nil
	}
	return &x.pods[0]
}

// sbObjPods finds the Pods by owner reference, never by name.
func sbObjPods(relationships map[string]json.RawMessage) (out sbObjPodAnswer) {
	for _, r := range decodeRefs(relationships["children"]) {
		if r.Kind == "Pod" && r.Group == "" {
			out.pods = append(out.pods, r)
		}
	}
	if len(out.pods) > 0 {
		return out
	}
	var own *struct {
		UnavailableReason string `json:"unavailableReason"`
		Children          struct {
			Complete   bool                           `json:"complete"`
			Truncated  bool                           `json:"truncated"`
			NotChecked []struct{ Kind, Group string } `json:"notChecked"`
		} `json:"children"`
	}
	if raw := relationships["ownership"]; len(raw) == 0 || json.Unmarshal(raw, &own) != nil || own == nil {
		return out
	}
	gaps := own.Children.NotChecked
	switch {
	case own.UnavailableReason != "" || own.Children.Truncated:
	case own.Children.Complete:
		out.none = true
	default:
		// Gaps in other kinds say nothing about Pods; an unnamed one may.
		out.none = len(gaps) > 0 && !slices.ContainsFunc(gaps, func(g struct{ Kind, Group string }) bool {
			return g.Kind == "" || g.Kind == "Pod" && g.Group == ""
		})
	}
	return out
}

// sbObjOwner is what controls an object, by its controller owner reference or
// else its first one.
func sbObjOwner(obj map[string]any) (kind, name string) {
	refs := list(obj, "metadata", "ownerReferences")
	if len(refs) == 0 {
		return "", ""
	}
	at := max(0, slices.IndexFunc(refs, func(r map[string]any) bool { is, _ := r["controller"].(bool); return is }))
	return str(refs[at], "kind"), str(refs[at], "name")
}

type sbObjContainer struct {
	name, image string
	init        bool
}

// sbObjContainers are the containers of a Sandbox's Pod template, init ones
// first.
func sbObjContainers(obj map[string]any) (out []sbObjContainer) {
	for _, field := range []string{"initContainers", "containers"} {
		for _, c := range list(obj, "spec", "podTemplate", "spec", field) {
			if n := str(c, "name"); n != "" {
				out = append(out, sbObjContainer{n, str(c, "image"), field == "initContainers"})
			}
		}
	}
	return out
}

// sbObjWaiting is the containers of the template that wait, with the
// kubelet's message for it.
func sbObjWaiting(obj, pod map[string]any) (out [][2]string) {
	for _, ct := range sbObjContainers(obj) {
		for _, cs := range list(pod, "status", cond(ct.init, "initContainerStatuses", "containerStatuses")) {
			if str(cs, "name") == ct.name {
				if m := str(cs, "state", "waiting", "message"); m != "" {
					out = append(out, [2]string{str(cs, "state", "waiting", "reason"), m})
				}
				break
			}
		}
	}
	return out
}

// ---- A warm pool's members and claims

type sbObjMember struct {
	name, label string
	level       health.Level
}

type sbObjPool struct {
	members       []sbObjMember // worst first
	claims        []sbObjMember
	bound         int
	expired       int
	membersInFull bool
	claimsInFull  bool
}

func (o *sbObject) objectBadge(kind string, u *unstructured.Unstructured, reading sandboxReading) (string, health.Level) {
	b := sandboxReadingBadge(reading, o.server.tone(sandboxObjectKey(kind, u.GetNamespace(), u.GetName())))
	return b.Label, b.Level
}

// poolView is what the open warm pool holds and serves. It is worked out again
// only after one of its reads.
func (o *sbObject) poolView(d *detailState, own []agentsandbox.Attention) *sbObjPool {
	key := fmt.Sprint(d.gen, o.ws.gen, o.ws.loading, o.sandboxes.gen, o.sandboxes.loading, o.claims.gen, o.claims.loading)
	if o.poolKey == key {
		return &o.pool
	}
	o.poolKey = key
	p := sbObjPool{membersInFull: o.sandboxes.readIn(d.namespace), claimsInFull: o.claims.readIn(d.namespace)}
	for _, s := range o.sandboxes.data.items {
		if kind, name := sbObjOwner(s.Object); kind != "SandboxWarmPool" || name != d.name || s.GetNamespace() != d.namespace {
			continue
		}
		label, level := o.objectBadge("Sandbox", s, sandboxReadingOf(s))
		p.members = append(p.members, sbObjMember{s.GetName(), label, level})
	}
	if len(p.members) == 0 {
		notReady := map[string]bool{}
		for _, r := range own {
			if r.Related != nil {
				for _, x := range r.Related.Refs {
					notReady[x.Name] = notReady[x.Name] || x.Kind == "Sandbox"
				}
			}
		}
		for _, r := range d.relation("children") {
			if r.Kind == "Sandbox" {
				m := sbObjMember{r.Name, "Status unread", health.LevelUnknown}
				if notReady[r.Name] {
					m.label, m.level = "Not ready", sandboxAlert
				}
				p.members = append(p.members, m)
			}
		}
	}
	slices.SortFunc(p.members, func(a, b sbObjMember) int {
		if r := sbScreenRank[a.level] - sbScreenRank[b.level]; r != 0 {
			return r
		}
		return strings.Compare(a.name, b.name)
	})
	for _, u := range o.claims.data.items {
		if u.GetNamespace() != d.namespace || agentsandbox.ClaimWarmPool(u) != d.name {
			continue
		}
		r := sandboxReadingOf(u)
		label, level := o.objectBadge("SandboxClaim", u, r)
		p.claims = append(p.claims, sbObjMember{u.GetName(), label, level})
		if r.Text == "Expired" {
			p.expired++
		} else if agentsandbox.ClaimSandbox(u) != "" {
			p.bound++
		}
	}
	o.pool = p
	return &o.pool
}

// sbObjTyped gives an object the kind its readings go by, if it names none.
func sbObjTyped(kind string, obj map[string]any) *unstructured.Unstructured {
	u := bkUnstructured(obj)
	if u.GetKind() == "" {
		u.SetKind(kind)
	}
	return u
}

// sbObjPoolWarning is the controller's newest complaint about a warm pool.
func sbObjPoolWarning(events []TimelineEvent) *TimelineEvent {
	for i, e := range events {
		if e.Reason == "WarmPoolNotProgressing" || e.EventType == "Warning" {
			return &events[i]
		}
	}
	return nil
}

func sbObjPoolRow(w *sandboxWorkspace, ns, name string) *agentsandbox.WarmPoolRow {
	for i, p := range w.WarmPools {
		if p.Namespace == ns && p.Name == name {
			return &w.WarmPools[i]
		}
	}
	return nil
}

// sbObjClaimPool is whether the warm pool a claim names exists. Absent is said
// only when the namespace's pools were read in full and none was cut off.
func sbObjClaimPool(w *sandboxWorkspace, own []agentsandbox.Attention, ns, pool string) (agentsandbox.Presence, *agentsandbox.WarmPoolRow) {
	if w == nil {
		return agentsandbox.Unread, nil
	}
	if r := sbObjPoolRow(w, ns, pool); r != nil {
		return agentsandbox.Present, r
	}
	if p := sbObjRelation(own, "warmPool", pool); p != "" {
		return p, nil
	}
	cov, ok := w.Coverage["warmPools"]
	covered := ok && (cov.State == integration.KindCoverageNotInstalled || cov.State == integration.KindCoverageFull || slices.Contains(cov.AllowedNamespaces, ns))
	return cond(covered && len(w.WarmPools) == w.WarmPoolsTotal, agentsandbox.Absent, agentsandbox.Unread), nil
}

// sbObjRelation is what the first row with such a relation says of the named
// object.
func sbObjRelation(own []agentsandbox.Attention, role, name string) agentsandbox.Presence {
	for _, r := range own {
		for _, x := range r.Relations {
			if x.Role == role {
				return cond(x.Ref.Name == name, x.Presence, "")
			}
		}
	}
	return ""
}

// ---- Conditions

type sbObjCondTone int

const (
	sbCondOK sbObjCondTone = iota
	sbCondNeutral
	sbCondUnknown
	sbCondWarning
	sbCondUnclear // False, of a type whose polarity isn't known
	sbCondFail
)

func (t sbObjCondTone) problem() bool { return t >= sbCondWarning }

// sbObjConditionTone mirrors GenericRenderer's genericConditionTone. A
// Sandbox's Suspended says which state it is in, not whether it is well.
func sbObjConditionTone(obj, cd map[string]any) sbObjCondTone {
	typ, status, kind := str(cd, "type"), str(cd, "status"), str(obj, "kind")
	if status != "True" && status != "False" {
		return sbCondUnknown
	}
	if kind == "Sandbox" && typ == "Suspended" {
		return cond(status == "False" && str(cd, "reason") == "PodNotOwned", sbCondWarning, sbCondNeutral)
	}
	if typ == "Ready" && status == "False" && (kind == "Sandbox" || kind == "SandboxClaim") {
		switch health.AgentSandbox(bkUnstructured(obj)).Level {
		case health.LevelNeutral:
			return sbCondNeutral
		case health.LevelDegraded:
			return sbCondWarning
		case health.LevelUnknown:
			return sbCondUnknown
		}
	}
	yes := status == "True"
	switch typ {
	case "Degraded", "Warning", "ScalingLimited":
		return cond(yes, sbCondWarning, sbCondOK)
	case "Ready", "Available", "Healthy", "Initialized", "Complete":
		return cond(yes, sbCondOK, sbCondFail)
	}
	if conditionTone(typ, "True") == ToneUnhealthy {
		return cond(yes, sbCondFail, sbCondOK)
	}
	return cond(yes, sbCondOK, sbCondUnclear)
}

// sbObjOtherConditions report a problem the reading doesn't already explain.
// The reading is Ready's; it covers PodScheduled when the scheduler is its
// source, and Suspended when it is a refused suspension.
func sbObjOtherConditions(obj map[string]any, reading string, rows []agentsandbox.Attention) (out []map[string]any) {
	covered := map[string]bool{"": true, "Ready": true}
	if s := conditionOf(obj, "PodScheduled"); str(s, "status") == "False" && str(s, "reason") == reading {
		covered["PodScheduled"] = true
	}
	if reading == "Suspension blocked" {
		covered["Suspended"] = true
	}
	for _, r := range rows {
		if r.RawDetailSource == agentsandbox.DetailScheduler {
			covered["PodScheduled"] = true
		}
		if r.Rule == agentsandbox.RuleSuspensionBlocked {
			covered["Suspended"] = true
		}
	}
	for _, c := range list(obj, "status", "conditions") {
		if !covered[str(c, "type")] && sbObjConditionTone(obj, c).problem() {
			out = append(out, c)
		}
	}
	return out
}

// ---- The header's badge

// sbObjBadge is the chip beside the object's name, which agrees with its list
// and its Needs attention row.
func (a *App) sbObjBadge(d *detailState) (sandboxBadge, bool) {
	if !isSandboxObject(d.item) || d.read.Resource == nil {
		return sandboxBadge{}, false
	}
	u, o := sbObjTyped(d.item.Kind, d.read.Resource), a.sbObj(d)
	if d.item.Kind == "SandboxWarmPool" {
		return sandboxWarmPoolBadge(u, o.server), true
	}
	return sandboxReadingBadge(sandboxReadingOf(u), o.server.tone(sandboxObjectKey(d.item.Kind, d.namespace, d.name))), true
}

// statusBadge draws the chip beside an object's name.
func (a *App) statusBadge(c *ui.Context, d *detailState) {
	if b, ok := a.sbObjBadge(d); ok {
		b.draw(c.Key("status"))
		return
	}
	if r, ok := a.subPoolBadge(d); ok {
		r.draw(c.Key("status"))
		return
	}
	if a.kaObjBadge(c, d) || a.kqLocalBadge(c, d) {
		return
	}
	status, tone, tip := a.headerStatus(d)
	ui.Row(c.Key("status")).Shrink(0).Tooltip(tip).Children(func() { statusTag(c, status, tone) })
}
