package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/kagent"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// The page and drawer of a kagent Agent, MCP server or model
// (web/src/components/kagent/KagentPages.tsx, KagentRuntimeTabs.tsx,
// KagentDetailPage.tsx): what they read and the rules their facts follow.

const (
	tabKagentSessions  = "sessions"
	tabKagentRevisions = "revisions"

	kaObjRevisionsShown = 50
	kaObjToolsFilterAt  = 20
)

var kaObjPlural = map[string]string{
	kagent.KindAgent: "agents", kagent.KindAgentTemplate: "agenttemplates", kagent.KindHarness: "harnesses", kagent.KindModelConfig: "modelconfigs",
	kagent.KindRemoteMCPServer: "remotemcpservers", kagent.KindEgressPolicy: "egresspolicies", kagent.KindWorkerPool: "workerpools",
}

func isKagentObject(item KindItem) bool {
	_, ok := kaTabOf(item)
	return ok
}

func isKagentAgent(item KindItem) bool {
	return item.Group == kagent.Group && item.Kind == kagent.KindAgent
}

// kaObjExtraTabs are an Agent's Sessions and Revisions, which a Radar
// without the kagent workspace does not serve.
func (a *App) kaObjExtraTabs(item KindItem) []string {
	if isKagentAgent(item) && a.kaWorkspaceSupport() == kaSupported {
		return []string{tabKagentSessions, tabKagentRevisions}
	}
	return nil
}

// kaObjTabOrder is the web UI's order of the page's tabs; the ones it leaves
// out follow.
var kaObjTabOrder = []string{tabOverview, tabKagentSessions, tabKagentRevisions, tabSpec, tabHistory, tabYAML}

func kaObjSortTabs(tabs []string) []string {
	rank := func(t string) int {
		if i := slices.Index(kaObjTabOrder, t); i >= 0 {
			return i
		}
		return len(kaObjTabOrder)
	}
	slices.SortStableFunc(tabs, func(x, y string) int { return rank(x) - rank(y) })
	return tabs
}

// kaObject is what the open object's screens read beside the object.
type kaObject struct {
	context string
	due     map[string]time.Time
	width   float32

	// own are the objects read one by one, with the caller's get access.
	own *kagentLive

	ws      *loaded[kagentWorkspace] // over every namespace
	runtime *kaRuntime               // of the object's namespace

	sessions  subWorkerRead[kagentAgentSessions]
	actors    subWorkerRead[subActorList]
	actorPage int
	actorHeld bool // actors holds the page before, kept while this one loads
	templates subWorkerRead[subTplList]
	created   map[substrate.Ref]*subWorkerRead[subTplDetail]

	substrate subWorkerRead[substrateWorkspace]
	pools     map[string]*subWorkerRead[subPoolDetail]

	filter    map[string]*string // of the long lists of tools
	showUsers bool
}

func (a *App) kaObj(d *detailState) *kaObject {
	o, _ := d.live.(*kaObject)
	if o == nil || o.context != a.context {
		o = &kaObject{context: a.context, due: map[string]time.Time{}, created: map[substrate.Ref]*subWorkerRead[subTplDetail]{},
			pools: map[string]*subWorkerRead[subPoolDetail]{}, filter: map[string]*string{}, ws: &loaded[kagentWorkspace]{}, runtime: &kaRuntime{}}
		d.live = o
	}
	if uid := str(d.read.Resource, "metadata", "uid"); o.own == nil || o.own.uid != uid {
		o.own = &kagentLive{uid: uid}
	}
	o.own.version = bkVersion(d)
	return o
}

// pollKagentObject keeps what every tab of the open object shows read while
// it is drawn; a tab reads the rest itself.
func (a *App) pollKagentObject(c *ui.Context, d *detailState) {
	if !isKagentObject(d.item) || a.switching() || !d.loaded || d.err != nil || d.namespace == "" {
		return
	}
	o := a.kaObj(d)
	c.After(homeStep)
	o.ws, o.runtime = a.kaPollPage(d.namespace)
	x, _ := o.agent(d)
	if x == nil {
		return
	}
	for _, r := range x.References {
		if r.Target.Kind == kagent.KindWorkerPool {
			a.kaObjPollPool(o, r.Target)
		}
	}
}

func (a *App) kaObjPollPool(o *kaObject, ref kagent.ObjectRef) {
	if !a.substrateInstalled() {
		return
	}
	subWorkerPoll(a, o.due, "substrate", &o.substrate, "/substrate/workspace", nil)
	if !o.substrate.ok || !subConnected(o.substrate.data.APITier) {
		return
	}
	key := ref.NamespacedName()
	if o.pools[key] == nil {
		o.pools[key] = &subWorkerRead[subPoolDetail]{}
	}
	subWorkerPoll(a, o.due, "pool/"+key, o.pools[key], objectPath("/substrate/workerpools", ref.Namespace, ref.Name), nil)
}

func (a *App) kaObjPollSessions(d *detailState, o *kaObject) {
	subWorkerPoll(a, o.due, "sessions", &o.sessions, objectPath("/substrate/kagent/agents", d.namespace, d.name)+"/sessions", nil)
}

// kaObjPollActors reads one page of the Agent's sessions, the ones that need
// attention first.
func (a *App) kaObjPollActors(d *detailState, o *kaObject) {
	page := o.actorPage
	pollRead(a, o.due, "actors", &o.actors.loaded, substrateInterval, func(ctx context.Context) (subActorList, error) {
		return a.client.SubstrateActorList(ctx, url.Values{"agent": {d.namespace + "/" + d.name}, "sort": {"attention"},
			"limit": {strconv.Itoa(subActorPageSize)}, "offset": {strconv.Itoa(page * subActorPageSize)}})
	}, func() {
		if o.actors.err == nil {
			o.actors.at, o.actorHeld = time.Now(), false
		}
	})
}

func (o *kaObject) turnActors(page int) {
	o.actorPage, o.actorHeld = page, o.actors.ok
	o.actors.gen++ // an answer still on its way is another page's
	o.actors.loading, o.actors.err = false, nil
	delete(o.due, "actors")
}

func (a *App) kaObjPollCreated(o *kaObject, ref substrate.Ref) *subWorkerRead[subTplDetail] {
	r := o.created[ref]
	if r == nil {
		r = &subWorkerRead[subTplDetail]{}
		o.created[ref] = r
	}
	subWorkerPoll(a, o.due, "created/"+ref.Atespace+"/"+ref.Name, r, objectPath("/substrate/templates", ref.Atespace, ref.Name), nil)
	return r
}

// sessionsNow is the Agent's sessions, nil when they could not be read or the
// caller may no longer see them.
func (o *kaObject) sessionsNow() *kagentAgentSessions {
	x, ok := o.sessions.shown()
	if !ok || statusCode(o.sessions.err) == http.StatusForbidden {
		return nil
	}
	return x
}

func (d *detailState) kaRef() kagent.ObjectRef {
	return kagent.ObjectRef{Kind: d.item.Kind, Group: d.item.Group, Namespace: d.namespace, Name: d.name}
}

// loading is whether the workspace has no answer yet, not even a failure.
func (o *kaObject) loading() bool {
	return !o.ws.ok && (o.ws.err == nil || sbScreenStillLoading(o.ws.err))
}

func (o *kaObject) agent(d *detailState) (*kagent.AgentView, *kagentWorkspace) {
	if !o.ws.ok || !isKagentAgent(d.item) {
		return nil, nil
	}
	for i := range o.ws.data.Agents {
		if o.ws.data.Agents[i].Ref.Key() == d.kaRef().Key() {
			return &o.ws.data.Agents[i], &o.ws.data
		}
	}
	return nil, nil
}

func kaObjModel(w *kagentWorkspace, ref kagent.ObjectRef) *kagent.ModelView {
	if w == nil {
		return nil
	}
	for i := range w.Models {
		if w.Models[i].Ref.Key() == ref.Key() {
			return &w.Models[i]
		}
	}
	return nil
}

func kaObjServer(w *kagentWorkspace, ref kagent.ObjectRef) *kagent.MCPServerView {
	if w == nil {
		return nil
	}
	for i := range w.MCPServers {
		if w.MCPServers[i].Ref.Key() == ref.Key() {
			return &w.MCPServers[i]
		}
	}
	return nil
}

func kaObjRefOf(x *kagent.AgentView, role string) *kagent.Reference {
	for i := range x.References {
		if x.References[i].Role == role {
			return &x.References[i]
		}
	}
	return nil
}

// --- Navigation

// kaOpenSessions lists an Agent's sessions in Agent Substrate.
func (a *App) kaOpenSessions(ref kagent.ObjectRef) {
	a.subShowActors(map[string]string{"agent": ref.NamespacedName()})
}

// kaObjOpenActor opens a session's actor; from the Agent's own page, with the
// way back to it.
func (a *App) kaObjOpenActor(d *detailState, ref substrate.Ref) {
	from := &subAgentReturn{context: a.context, page: a.page, agent: d.kaRef(), tab: d.tab}
	full := d.full
	a.subOpenActor(ref, "")
	if full {
		a.substrate.agent = from
	}
}

// subAgentReturn is the Agent's page an actor's page was opened from.
type subAgentReturn struct {
	context, page string
	agent         kagent.ObjectRef
	tab           string
}

func (a *App) subReturnToAgent(r *subAgentReturn) {
	if r.page != pageSubstrate {
		a.showPage(r.page)
	}
	a.pgScreenOpenPage(r.agent.Kind, r.agent.Group, r.agent.Namespace, r.agent.Name, r.tab)
}

// --- The badge

// kaObjBadges are the object's own status, apart from what new sessions run.
func kaObjBadges(kind string, obj map[string]any, now time.Time) (status sandboxBadge, sessions string) {
	r := kagentKindReading(kind, obj, now)
	status = sandboxBadge{Label: r.Text, Tip: r.Summary, Level: kaLevel(r.Tone)}
	switch kind {
	case kagent.KindAgent:
		status.Label = "Latest change " + strings.ToLower(kaChangeText(kaObjLatestChange(r)))
		sessions = "New sessions none prepared"
		if rev := str(obj, "status", "latestSuccessfulRevision"); rev != "" {
			sessions = "New sessions revision " + kaRevisionText(rev)
		}
	case kagent.KindModelConfig:
		status.Label = kaModelStatus(r.View())
	case kagent.KindRemoteMCPServer:
		status.Label = kaMCPReading(r)
	}
	return status, sessions
}

// kaObjLatestChange is the object's own reading in the workspace's words.
func kaObjLatestChange(r kagent.Reading) string {
	switch r.State {
	case kagent.StateReady:
		return "prepared"
	case kagent.StateStale:
		return "notProcessed"
	}
	return string(r.State)
}

// --- At a glance

func kaObjModelFact(x *kagent.AgentView, w *kagentWorkspace) subPoolFact {
	f := subPoolFact{level: health.LevelUnknown, source: "Latest change’s declared model"}
	m := x.Model
	if m == nil {
		f.text = cond(x.Incomplete, "Not fully read", "No model declared")
		return f
	}
	if cfg := kaObjModel(w, m.Ref); cfg != nil {
		f.source = orDefault(cfg.Provider, "Provider not reported") + " · " + orDefault(cfg.Model, "Model not reported")
	}
	state := "Model unread"
	switch {
	case m.State == "absent":
		state, f.level = "Model missing", health.LevelUnhealthy
	case m.State == "notPermitted":
		state, f.level = "Reference not permitted", health.LevelUnhealthy
	case m.State == "present" && m.Reading != nil:
		state, f.level = kaModelStatus(*m.Reading), kaLevel(m.Reading.Tone)
	}
	f.text = state + " · " + m.Ref.Name
	return f
}

func kaObjToolsFact(x *kagent.AgentView, w *kagentWorkspace) subPoolFact {
	s, missing := x.MCPServers, len(x.ToolsNotOffered)
	unknown := x.Incomplete || s.Unread+s.Failing+s.Absent+s.NotPermitted > 0
	for _, r := range x.References {
		if r.Role == "mcpServer" || r.Role == "subagentMcpServer" {
			server := kaObjServer(w, r.Target)
			unknown = unknown || server == nil || !server.ToolsOfferedKnown
		}
	}
	f := subPoolFact{level: cond(unknown, health.LevelUnknown, health.LevelNeutral)}
	if s.Failing+s.Absent+s.NotPermitted+missing > 0 {
		f.level = health.LevelDegraded
	}
	var rest []string
	for _, n := range []struct {
		n    int
		what string
	}{{s.Unread, "unread"}, {s.Absent, "absent"}, {s.NotPermitted, "not permitted"}} {
		if n.n > 0 {
			rest = append(rest, fmt.Sprintf("%d %s", n.n, n.what))
		}
	}
	f.source = strings.Join(rest, " · ")
	tools := fmt.Sprintf("%d missing tools", missing)
	if unknown {
		tools = cond(missing > 0, "≥"+tools, "Missing tools unknown")
	}
	f.text = fmt.Sprintf("%s%d MCP %s · %s%d failing · %s", cond(x.Incomplete, "≥", ""), s.Declared, cond(s.Declared == 1 && !x.Incomplete, "server", "servers"),
		cond(x.Incomplete || s.Unread > 0, "≥", ""), s.Failing, tools)
	return f
}

func kaObjSessionsFact(ref kagent.ObjectRef, r *kaRuntime, now time.Time) subPoolFact {
	f := subPoolFact{source: "from Substrate", level: health.LevelUnknown}
	if t := r.tier(); t != nil {
		if !t.ReadAt.IsZero() {
			f.source += " · " + subRelativeTime(t.ReadAt, now)
		}
		if t.Refreshing {
			f.source += " · refreshing…"
		}
		if t.LastError != nil {
			f.source += " · Last Substrate read failed: " + t.LastError.Message + ". Showing the previous snapshot."
		}
	}
	row := r.row(ref)
	switch {
	case row != nil:
		ge := cond(row.Complete, "", "≥")
		f.text = fmt.Sprintf("%s%d %s · %s%d crashed · %s%d on other revisions", ge, row.Sessions.Total, cond(row.Sessions.Total == 1 && row.Complete, "session", "sessions"),
			ge, row.Crashed, ge, row.OnOtherRevisions)
		f.level = cond(row.Crashed > 0, health.LevelUnhealthy, health.LevelNeutral)
	case r.complete():
		f.text = "No summary for this Agent in what Radar could read."
	default:
		f.text = r.unavailable([]string{ref.Namespace})
	}
	return f
}

var kaObjPlacements = map[string]string{
	"unknown": "Placement unknown", "mayFit": "May fit on an active worker", "noActiveWorkers": "No active workers",
	"full": "All actor slots booked", "noRoom": "No active worker has room",
}

func kaObjPlacementFact(row *kaSessionRow) subPoolFact {
	if row == nil {
		return subPoolFact{text: "Not read", source: "Prepared revision’s Substrate template and active workers were not read", level: health.LevelUnknown}
	}
	f := subPoolFact{text: orDefault(kaObjPlacements[row.Placement.State], "Placement unknown"), source: row.Placement.Reading, level: health.LevelDegraded}
	switch row.Placement.State {
	case "mayFit":
		f.level = health.LevelNeutral
	case "unknown", "":
		f.level = health.LevelUnknown
	}
	return f
}

// kaObjChangeSuffix qualifies a configuration no session runs yet.
func kaObjChangeSuffix(state string) string {
	switch state {
	case "prepared":
		return ""
	case "notProcessed":
		return " (not yet processed)"
	}
	return " (" + strings.ToLower(kaChangeText(state)) + ")"
}

// --- A reference of the latest change

// kaObjRefView is one reference as the page shows it.
type kaObjRefView struct {
	state string // present, absent, notPermitted, declared or unread
	text  string
	level health.Level
	// reading is kagent's own, where the text is one of its words.
	reading *kagent.ReadingView
	// unread is why there is nothing to say of the object; grant the access
	// that would change it.
	unread string
	grant  bool

	provider, model string // of a ModelConfig, with how it authenticates
	credential      *kagent.Credential

	offered      []string
	offeredKnown bool
}

// kaObjReadsDirect says the page reads the reference's object itself.
func kaObjReadsDirect(r kagent.Reference) bool {
	return r.Target.Group == kagent.Group && r.Unread != "outside_namespace_pin" && (r.State == "unread" || r.Target.Kind == kagent.KindHarness)
}

// kaObjDirect is an object read with the caller's get access, redacted, nil
// when it could not be read or is gone.
func kaObjDirect(kind string, l *loaded[ResourceRead]) map[string]any {
	if l == nil || !l.ok || statusCode(l.err) == http.StatusForbidden || statusCode(l.err) == http.StatusNotFound {
		return nil
	}
	return kagentShown(kind, l.data.Resource)
}

// kaObjReference reads a reference from the workspace, and from the object
// itself where the workspace could not list it. direct is nil when the page
// does not read it.
func kaObjReference(r kagent.Reference, w *kagentWorkspace, direct *loaded[ResourceRead], now time.Time) kaObjRefView {
	t := r.Target
	obj := kaObjDirect(t.Kind, direct)
	waiting := direct != nil && !direct.ok && direct.err == nil
	v := kaObjRefView{state: r.State, level: health.LevelUnknown}
	switch {
	case r.Unread == "outside_namespace_pin":
		v.state = "unread"
	case r.State != "unread":
	case obj != nil:
		v.state = "present"
	case direct != nil && statusCode(direct.err) == http.StatusNotFound:
		v.state = "absent"
	}
	var own *kagent.Reading
	if obj != nil && t.Kind != kagent.KindHarness {
		x := kagentKindReading(t.Kind, obj, now)
		own = &x
	}
	server := kaObjServer(w, t)
	switch v.state {
	case "present":
		v.level, v.text = health.LevelNeutral, "Present"
		if t.Kind == kagent.KindHarness {
			v.text = "kagent reports no status for Harnesses"
			if runtime := kaObjHarnessType(obj); runtime != "" {
				v.text = runtime + " runtime"
			} else if waiting {
				v.text = "Reading runtime…"
			}
			break
		}
		x := r.Reading
		if own != nil {
			view := own.View()
			x = &view
		}
		if x == nil {
			break
		}
		v.reading, v.text, v.level = x, x.Text, kaLevel(x.Tone)
		switch t.Kind {
		case kagent.KindModelConfig:
			v.text = kaModelStatus(*x)
		case kagent.KindRemoteMCPServer:
			switch {
			case server != nil:
				v.text = kaMCPStatus(*x, &server.Failing)
			case own != nil:
				v.text = kaMCPReading(*own)
			default:
				v.text = kaMCPStatus(*x, nil)
			}
		}
	case "absent":
		v.text, v.level = "Absent", health.LevelUnhealthy
	case "notPermitted":
		v.text, v.level = "Not permitted by allowedNamespaces", health.LevelUnhealthy
	case "declared":
		v.text, v.level = "Declared · not read here", health.LevelNeutral
	default:
		v.state, v.text = "unread", "Unread"
		switch {
		case waiting:
			v.unread = "Reading this object directly…"
		case direct != nil && statusCode(direct.err) == http.StatusForbidden:
			v.grant = true
		default:
			v.unread = "Not read: " + orDefault(r.Unread, "unknown") + "."
		}
	}
	if m := kaObjModel(w, t); m != nil {
		v.provider, v.model, v.credential = orDefault(m.Provider, "Provider not reported"), orDefault(m.Model, "Model not reported"), &m.Credential
	} else if obj != nil && t.Kind == kagent.KindModelConfig {
		cr := kaObjCredential(obj, t.Namespace)
		v.credential = &cr
		v.provider = orDefault(kagent.RedactURLsInText(str(obj, "spec", "provider")), "Provider not reported")
		v.model = orDefault(kagent.RedactURLsInText(str(obj, "spec", "model")), "Model not reported")
	}
	switch {
	case server != nil:
		v.offered, v.offeredKnown = server.ToolsOffered, server.ToolsOfferedKnown
	case own != nil && t.Kind == kagent.KindRemoteMCPServer && own.State == kagent.StateReady:
		v.offered, v.offeredKnown = kagent.DiscoveredTools(bkUnstructured(obj)), true
	}
	return v
}

func kaObjHarnessType(harness map[string]any) string {
	for _, kind := range []string{"kagent", "codex", "claude", "byo"} {
		if bkMap(harness, "spec", kind) != nil {
			return kind
		}
	}
	return ""
}

// kaObjCredential is how a ModelConfig authenticates, by reference only.
func kaObjCredential(obj map[string]any, namespace string) kagent.Credential {
	spec := bkMap(obj, "spec")
	if name := str(spec, "apiKeySecret"); name != "" {
		return kagent.Credential{Mode: "apiKeySecret", Secret: &kagent.ObjectRef{Kind: "Secret", Namespace: namespace, Name: name}, Key: str(spec, "apiKeySecretKey")}
	}
	if _, ok := spec["actorJwt"]; ok {
		return kagent.Credential{Mode: "actorJwt"}
	}
	return kagent.Credential{Mode: cond(dig(spec, "tokenPassthrough") == true, "tokenPassthrough", "none")}
}

// kaObjMissing are the tools asked for that a known discovery doesn't list.
func (v kaObjRefView) missing(asked []string) []string {
	if !v.offeredKnown {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(asked), func(t string) bool { return slices.Contains(v.offered, t) })
}

// kaObjPool is a WorkerPool reference: Substrate's answer, then Kubernetes'.
// sub is why Substrate's is missing.
func (o *kaObject) kaObjPool(r kagent.Reference, installed bool) (text, sub string, level health.Level) {
	t := r.Target
	ws, q := &o.substrate, o.pools[t.NamespacedName()]
	if q == nil {
		q = &subWorkerRead[subPoolDetail]{}
	}
	connected := ws.ok && subConnected(ws.data.APITier)
	if q.err != nil {
		sub = subPoolReadFailure(q.err, t.Namespace)
	} else if ws.ok && !connected {
		sub = subTierReading(ws.data.APITier).Detail
	}
	if r.State == "absent" || errorCode(q.err) == "notFound" {
		return "WorkerPool missing", sub, health.LevelUnhealthy
	}
	var row *substrate.PoolRow
	if data, ok := q.shown("incomplete"); ok && connected {
		row = &data.Pool
	}
	if row != nil && row.Capacity != "" {
		x := subPoolReading(row, nil)
		return cond(row.Capacity == substrate.CapacityFree, "Active workers available", x.Label), sub, x.Level
	}
	var k *substrate.Pool
	if ws.err == nil {
		if row != nil {
			k = row.Kubernetes
		}
		if k == nil && ws.ok {
			for i := range ws.data.Pools {
				if p := &ws.data.Pools[i]; p.Namespace == t.Namespace && p.Name == t.Name {
					k = p.Kubernetes
				}
			}
		}
	}
	if k != nil {
		text = orDefault(k.HealthReason, "Readiness unreported")
		ready := k.ReportedReady
		if k.Pods != nil {
			n := int64(k.Pods.Ready)
			ready = &n
		}
		if ready != nil {
			text = fmt.Sprintf("%d ready", *ready)
			if k.Desired != nil {
				text += fmt.Sprintf(" of %d", *k.Desired)
			}
		}
		return text + " · from Kubernetes", sub, health.Level(orDefault(k.Health, string(health.LevelUnknown)))
	}
	if installed && (!ws.ok && ws.err == nil || connected && !q.ok && q.err == nil) {
		return "Reading worker pool…", sub, health.LevelUnknown
	}
	return "Substrate's pools aren't readable with this connection.", sub, health.LevelUnknown
}

// --- Used by

// kaObjUse is what one Agent uses a server or a model for.
func kaObjUse(x kagent.AffectedAgent, w *kagentWorkspace, server *kagent.MCPServerView) (use, change string) {
	var agent *kagent.AgentView
	for i := range w.Agents {
		if w.Agents[i].Ref.Key() == x.Agent.Key() {
			agent = &w.Agents[i]
		}
	}
	change = "Outside this inventory"
	if agent != nil {
		change = kaChangeText(agent.LatestChange.State)
	}
	if server == nil {
		roles := make([]string, len(x.Roles))
		for i, r := range x.Roles {
			roles[i] = kagentRoleText(r)
		}
		return strings.Join(roles, ", "), change
	}
	if agent == nil {
		return "Agent configuration outside this inventory", change
	}
	var asks []string
	for _, r := range agent.References {
		if r.Target.Key() == server.Ref.Key() {
			asks = append(asks, orDefault(strings.Join(r.Tools, ", "), "All offered tools"))
		}
	}
	return strings.Join(asks, "; "), change
}

func kaObjHeaders(s *kagent.MCPServerView) string {
	if s == nil {
		return "Not read"
	}
	var out []string
	for _, h := range s.Headers {
		from := "source not reported"
		if h.From != nil {
			from = h.From.Kind + " " + h.From.NamespacedName() + " · key " + h.Key
		} else if h.Inline {
			from = "inline value (hidden)"
		}
		out = append(out, h.Name+": "+from)
	}
	return orDefault(strings.Join(out, "; "), "No headers declared")
}

// --- Revisions

type kaObjRevision struct {
	revision         string // empty for a latest change kagent compiled nothing of
	evidence         *substrate.KagentAgentRevision
	template         *substrate.TemplateRow
	current, desired bool
}

// kaObjRevisions are the revisions the Agent's status names, then those
// Substrate has templates of. total is how many there are, shown or not.
func kaObjRevisions(status kagent.AgentRevisions, change string, data *kagentAgentSessions, templates []substrate.TemplateRow) (rows []kaObjRevision, total int) {
	ids := []string{status.LatestSuccessful, status.Desired}
	if data != nil {
		for _, r := range data.Revisions {
			ids = append(ids, r.Revision)
		}
	}
	for _, t := range templates {
		ids = append(ids, t.Kagent.Revision)
	}
	var known []string
	for _, id := range ids {
		if id != "" && !slices.Contains(known, id) {
			known = append(known, id)
		}
	}
	total = len(known)
	most := kaObjRevisionsShown
	if change != "" && change != "prepared" && status.Desired == "" {
		rows = append(rows, kaObjRevision{desired: true})
		total, most = total+1, most-1
	}
	for _, id := range known[:min(most, len(known))] {
		r := kaObjRevision{revision: id, current: id == status.LatestSuccessful, desired: id == status.Desired}
		if data != nil {
			for i := range data.Revisions {
				if data.Revisions[i].Revision == id {
					r.evidence = &data.Revisions[i]
				}
			}
		}
		if i := slices.IndexFunc(templates, func(t substrate.TemplateRow) bool { return t.Kagent.Revision == id }); i >= 0 {
			r.template = &templates[i]
		}
		rows = append(rows, r)
	}
	return rows, total
}

// kaObjTemplates are the templates Radar can prove are the Agent's.
func kaObjTemplates(all []substrate.TemplateRow, namespace, name string) []substrate.TemplateRow {
	var out []substrate.TemplateRow
	for _, t := range all {
		if k := t.Kagent; k != nil && k.Kind == substrate.KagentAgentSession && k.Agent != nil && k.Agent.Namespace == namespace && k.Agent.Name == name {
			out = append(out, t)
		}
	}
	return out
}

func (r kaObjRevision) name(change string) string {
	switch {
	case r.revision != "":
		return kaRevisionText(r.revision)
	case change == "blocked" || change == "failed":
		return "Not compiled"
	}
	return "Not reported"
}

func (r kaObjRevision) role(change string) (text, sub string) {
	switch {
	case r.evidence != nil && r.evidence.Ambiguous:
		text = "Ambiguous — not counted for this Agent"
	case r.current:
		text = "New sessions start here"
	case r.desired:
		text = "Latest change" + cond(change != "", ", "+strings.ToLower(kaChangeText(change)), "")
	default:
		text = "Earlier"
	}
	return text, cond(r.current && r.desired, "Latest change", "")
}

func (r kaObjRevision) sessions(complete, actorsFull bool) string {
	switch {
	case r.evidence != nil && r.evidence.Ambiguous:
		return "Not counted"
	case r.evidence != nil:
		return cond(complete, "", "≥") + strconv.Itoa(r.evidence.Sessions)
	case r.template != nil && r.template.Actors != nil:
		return cond(actorsFull, "", "≥") + strconv.Itoa(r.template.Actors.Total)
	}
	return "Not read"
}

// kaObjRevisionNotes are the revisions whose template tells nothing.
func kaObjRevisionNotes(data *kagentAgentSessions, templates []substrate.TemplateRow) []string {
	var out []string
	for _, r := range data.Revisions {
		read := slices.ContainsFunc(templates, func(t substrate.TemplateRow) bool { return subTplRef(t) == r.Template })
		switch {
		case r.Ambiguous:
			out = append(out, "Revision "+kaRevisionText(r.Revision)+": ambiguous attribution; sessions not counted.")
		case !read:
			out = append(out, fmt.Sprintf("Revision %s: template %s/%s was not read or could not be attributed.", kaRevisionText(r.Revision), r.Template.Atespace, r.Template.Name))
		}
	}
	return out
}

func kaObjHinted(data *kagentAgentSessions) string {
	n := data.HintedEarlierRevisions
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%s%d %s. They are hints and do not count as this Agent’s sessions. ", cond(data.Complete, "", "At least "), n,
		cond(n == 1, "session has an unprovable earlier revision", "sessions have unprovable earlier revisions"))
}

// --- Sessions

// kaObjSessionsText is what an Agent's session counts say.
type kaObjSessionsText struct {
	count, rest, lower, ambiguous, hint string
}

func kaObjSessionsSay(x *kagentAgentSessions, namespace, name string) kaObjSessionsText {
	lower := !x.Complete
	count := func(n int) string { return cond(lower, "at least ", "") + groupedInt(n) }
	total, current, ambiguous := x.Sessions.Total, 0, false
	for _, r := range x.Revisions {
		current += cond(r.NewSessions, r.Sessions, 0)
		ambiguous = ambiguous || r.Ambiguous
	}
	out := kaObjSessionsText{count: count(total), rest: cond(total == 1 && !lower, " session", " sessions")}
	if total > 0 {
		out.rest += fmt.Sprintf(" · %s on the new-sessions revision, %s on other revisions", count(current), count(total-current))
	}
	if n := x.NeedAttention; n > 0 {
		out.rest += " · " + count(n) + cond(n == 1, " needs attention", " need attention")
	}
	if lower {
		out.lower = "Lower bounds apply."
		actors := x.Coverage.Actors
		if actors.State != "full" && !slices.Contains(actors.ReadAtespaces, namespace) || actors.Code == "capExceeded" {
			out.lower += " Radar did not read every actor in atespace " + namespace + cond(actors.Code == "capExceeded", ", which holds more than its read limit", "") + "."
		}
		if x.HintedEarlierRevisions > 0 && x.Coverage.Templates.State != "full" {
			out.lower += " Some templates were unread, so more sessions may belong to this Agent."
		}
	}
	if ambiguous {
		out.ambiguous = "Another Agent’s revision makes a template with the same name, so Radar counts the sessions on it for neither Agent."
	}
	if n := x.HintedEarlierRevisions; n > 0 {
		out.hint = fmt.Sprintf("%s more %s on templates named for %s/%s that Radar can’t prove are its: a deleted Agent with the same name leaves the same names%s. Radar doesn’t count %s.",
			count(n), cond(n == 1, "session runs", "sessions run"), namespace, name, cond(x.HintShared, ", and another Agent’s name fits some of them too", ""), cond(n == 1, "it", "them"))
	}
	return out
}
