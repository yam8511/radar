package nativeui

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// Agent Substrate's actors: what the list, an actor's page and its drawer
// read. The wire shapes repeat the server's unexported response structs over
// the same exported types.

const (
	subActorInterval = 15 * time.Second
	subActorPageSize = 50
	subActorTail     = 500
	subActorPreview  = 8
)

type subActorList struct {
	APITier        substrateapi.APITier   `json:"apiTier"`
	Coverage       substrateapi.Coverage  `json:"coverage"`
	WorkerCoverage substrateapi.Coverage  `json:"workerCoverage"`
	Sources        []string               `json:"sources"`
	AttentionCount *int                   `json:"attentionCount,omitempty"`
	Total          *int                   `json:"total,omitempty"`
	Counts         *substrate.StateCounts `json:"counts,omitempty"`
	Rows           []substrate.ActorRow   `json:"rows"`
	Limit          int                    `json:"limit"`
	Offset         int                    `json:"offset"`

	KagentAgents           *integration.KindCoverage `json:"kagentAgents,omitempty"`
	KagentUnread           []string                  `json:"kagentUnread,omitempty"`
	KagentTemplatesPartial bool                      `json:"kagentTemplatesPartial,omitempty"`
}

type subActorDetail struct {
	APITier  substrateapi.APITier   `json:"apiTier"`
	Actor    substrate.Actor        `json:"actor"`
	Row      substrate.ActorRow     `json:"row"`
	Template *substrate.TemplateRow `json:"template,omitempty"`
	Worker   *struct {
		State string `json:"state"`
	} `json:"worker,omitempty"`
	Egress    substrateapi.EgressSummary `json:"egress"`
	Attention []substrate.Attention      `json:"attention"`
	Recovery  *substrate.Recovery        `json:"recovery,omitempty"`
	// MatchingPools is nil when Radar cannot say, and empty when none match.
	MatchingPools         []substrate.PoolRef `json:"matchingPools"`
	MatchingPoolsComplete bool                `json:"matchingPoolsComplete"`
	Coverage              struct {
		Actors       substrateapi.Coverage     `json:"actors"`
		Templates    substrateapi.Coverage     `json:"templates"`
		Workers      substrateapi.Coverage     `json:"workers"`
		KagentAgents *integration.KindCoverage `json:"kagentAgents,omitempty"`
	} `json:"coverage"`
}

type subActorLogLine struct {
	substrate.LogLine
	Pod       string `json:"pod"`
	Namespace string `json:"namespace"`
}

type subActorSearchedPod struct {
	Namespace string `json:"namespace"`
	Pod       string `json:"pod"`
	Outcome   string `json:"outcome"`
	Message   string `json:"message,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Matched   int    `json:"matched"`
}

type subActorKill struct {
	Time        time.Time `json:"time,omitzero"`
	Pod         string    `json:"pod"`
	Namespace   string    `json:"namespace"`
	LimitBytes  int64     `json:"limitBytes"`
	UsageBytes  *int64    `json:"usageBytes,omitempty"`
	Current     bool      `json:"current"`
	NextStep    string    `json:"nextStep,omitempty"`
	Command     string    `json:"command,omitempty"`
	ThenCommand string    `json:"thenCommand,omitempty"`
}

type subActorLogs struct {
	Origin     string                  `json:"origin"`
	Worker     *substrate.WorkerPodRef `json:"worker,omitempty"`
	Node       string                  `json:"node,omitempty"`
	ReasonCode string                  `json:"reasonCode,omitempty"`
	Lines      []subActorLogLine       `json:"lines"`
	Searched   []subActorSearchedPod   `json:"searched"`
	MorePods   int                     `json:"morePods,omitempty"`
	Partial    bool                    `json:"partial,omitempty"`
	WindowFull bool                    `json:"windowFull"`
	MemoryKill *subActorKill           `json:"memoryKill,omitempty"`
}

func (l *subActorLogs) truncated() bool {
	return slices.ContainsFunc(l.Searched, func(p subActorSearchedPod) bool { return p.Truncated })
}

func (c *Client) SubstrateActorList(ctx context.Context, q url.Values) (subActorList, error) {
	var out subActorList
	err := c.do(ctx, http.MethodGet, "/substrate/actors", q, &out)
	return out, err
}

func subActorPath(ref substrate.Ref) string {
	return "/substrate/actors/" + url.PathEscape(ref.Atespace) + "/" + url.PathEscape(ref.Name)
}

func (c *Client) SubstrateActor(ctx context.Context, ref substrate.Ref) (subActorDetail, error) {
	var out subActorDetail
	err := c.do(ctx, http.MethodGet, subActorPath(ref), nil, &out)
	return out, err
}

func (c *Client) SubstrateActorLogs(ctx context.Context, ref substrate.Ref, source, container string, tail int) (subActorLogs, error) {
	q := url.Values{"tailLines": {strconv.Itoa(tail)}}
	if source != "" {
		q.Set("source", source)
	}
	if container != "" {
		q.Set("container", container)
	}
	var out subActorLogs
	err := c.do(ctx, http.MethodGet, subActorPath(ref)+"/logs", q, &out)
	return out, err
}

// subActorView is the state of the actor screens.
type subActorView struct {
	context string
	seq     int // of the route the filters came from

	// The list. filter holds the /actors query as a link writes it, with
	// page (from 0) beside it.
	filter    map[string]string
	search    string
	typed     time.Time // when search last changed, zero once it is in filter
	menus     bool
	list      pgScreenRead[subActorList]
	listKey   string // of what list holds or is being read
	listHeld  bool   // list holds the page before, kept while this one loads
	listDue   map[string]time.Time
	templates loaded[substrateTemplates]

	one *subActorOpen
}

// subActorOpen is the actor on the page or in the drawer: never both.
type subActorOpen struct {
	ref  substrate.Ref
	due  map[string]time.Time
	read pgScreenRead[subActorDetail]
	open map[string]bool

	preview, full subActorLogRead
	source        int // of subActorSources
	container     string
	jump          bool
	jsonScroll    ui.ScrollState
}

type subActorLogRead struct {
	pgScreenRead[subActorLogs]
	key    string
	scroll ui.ScrollState
}

// now is the answer on show: one Substrate says is gone or refused is not
// kept.
func subActorNow[T any](r *pgScreenRead[T]) *T {
	if !r.ok || subDefinitive(r.err) {
		return nil
	}
	return &r.data
}

// subActorState is the screens' state, started over for another cluster and
// narrowed to what the last link asked for.
func (a *App) subActorState() *subActorView {
	s := a.substrate
	if s.actors == nil || s.actors.context != a.context {
		s.actors = &subActorView{context: a.context, seq: -1, filter: map[string]string{}, listDue: map[string]time.Time{}}
	}
	v := s.actors
	if v.seq != s.route.seq {
		v.seq = s.route.seq
		v.show(s.route.filter)
	}
	return v
}

func (v *subActorView) actor(ref substrate.Ref) *subActorOpen {
	if v.one == nil || v.one.ref != ref {
		v.one = &subActorOpen{ref: ref, due: map[string]time.Time{}, open: map[string]bool{}}
	}
	return v.one
}

// show replaces what the list is narrowed to.
func (v *subActorView) show(filter map[string]string) {
	v.filter = map[string]string{}
	maps.Copy(v.filter, filter)
	v.search, v.typed, v.menus = v.filter["q"], time.Time{}, false
}

// set changes some filters, which starts again at the first page. An empty
// value drops one.
func (v *subActorView) set(pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			delete(v.filter, pairs[i])
		} else {
			v.filter[pairs[i]] = pairs[i+1]
		}
	}
	delete(v.filter, "page")
}

func (v *subActorView) page() int {
	n, _ := strconv.Atoi(v.filter["page"])
	return max(0, n)
}

func (v *subActorView) turn(page int) {
	delete(v.filter, "page")
	if page > 0 {
		v.filter["page"] = strconv.Itoa(page)
	}
}

// query is the /actors request of the filters.
func (v *subActorView) query() url.Values {
	f := v.filter
	q := url.Values{"sort": {orDefault(f["sort"], "attention")}, "limit": {strconv.Itoa(subActorPageSize)}, "offset": {strconv.Itoa(v.page() * subActorPageSize)}}
	for _, k := range []string{"atespace", "template", "pool", "worker", "node", "q", "agent"} {
		if f[k] != "" {
			q.Set(k, f[k])
		}
	}
	if _, ok := subActorImpactFilter[f["impact"]]; ok {
		q.Set("impact", f["impact"])
	}
	if f["node"] != "" {
		q.Set("nodeHas", v.nodeHas())
	}
	if states := subActorStates(subSegmentOfState(f["state"]), f["state"]); len(states) > 0 {
		q.Set("state", strings.Join(states, ","))
	}
	if v.attention() {
		q.Set("attention", "1")
	}
	if k := v.kagent(); k != "" {
		q.Set("kagent", k)
		if ns := v.atespaces(); ns != "" {
			q.Set("namespaces", ns)
		}
	}
	return q
}

func (v *subActorView) attention() bool { return v.filter["attention"] == "1" }

func (v *subActorView) nodeHas() string {
	return cond(v.filter["nodeHas"] == "localSnapshot", "localSnapshot", "running")
}

func (v *subActorView) kagent() string {
	if _, ok := subActorKagentFilter[v.filter["kagent"]]; ok {
		return v.filter["kagent"]
	}
	return ""
}

// atespaces narrows a list of kagent sessions, the only one it applies to.
func (v *subActorView) atespaces() string {
	if k := v.kagent(); k == "sessions" || k == "agentSession" {
		return v.filter["atespaces"]
	}
	return ""
}

// subActorPollList keeps the list current while it is drawn. Another page of
// the same list shows over the page before until it arrives; any other change
// starts empty, since the rows would be another list's.
func (a *App) subActorPollList(c *ui.Context, v *subActorView, enabled bool) {
	if a.switching() {
		return
	}
	c.After(homeStep)
	if !v.typed.IsZero() {
		if wait := 250*time.Millisecond - time.Since(v.typed); wait > 0 {
			c.After(wait)
		} else {
			v.typed = time.Time{}
			v.set("q", v.search)
		}
	}
	if !enabled {
		return
	}
	q := v.query()
	if key := q.Encode(); key != v.listKey {
		was, _ := url.ParseQuery(v.listKey)
		now := maps.Clone(q)
		was.Del("offset")
		delete(now, "offset")
		same := v.list.ok && was.Encode() == now.Encode()
		v.listKey, v.listHeld = key, same
		next := pgScreenRead[subActorList]{}
		if same {
			next = v.list
			next.err, next.loading = nil, false
		}
		next.gen = v.list.gen + 1
		v.list = next
		delete(v.listDue, "list")
	}
	r := &v.list
	pollRead(a, v.listDue, "list", &r.loaded, subActorInterval, func(ctx context.Context) (subActorList, error) {
		return a.client.SubstrateActorList(ctx, q)
	}, func() {
		if r.err == nil {
			r.at, v.listHeld = time.Now(), false
		}
	})
	if v.menus {
		pollRead(a, v.listDue, "templates", &v.templates, subActorInterval, a.client.SubstrateTemplates, nil)
	}
}

func (a *App) subActorPoll(c *ui.Context, o *subActorOpen) {
	if a.switching() {
		return
	}
	c.After(homeStep)
	pgScreenPoll(a, o.due, "actor", &o.read, subActorInterval, func(ctx context.Context) (subActorDetail, error) {
		return a.client.SubstrateActor(ctx, o.ref)
	})
}

// subActorPollLogs reads an actor's log lines. Only an assigned worker's grow,
// so a search of its last node runs once for each phase, worker and crash.
func (a *App) subActorPollLogs(c *ui.Context, o *subActorOpen, r *subActorLogRead, name string, actor *substrate.Actor, source, container string, tail int) {
	if a.switching() {
		return
	}
	worker, crash, interval := "", "", time.Duration(1<<62)
	if as := actor.Assignment; as != nil {
		worker = as.Worker
		if as.Pod != "" && as.Namespace != "" {
			interval = subActorInterval
		}
	}
	if actor.Crash != nil {
		crash = actor.Crash.Time.String()
	}
	if key := strings.Join([]string{source, container, strconv.Itoa(tail), actor.State, worker, crash}, "\x00"); key != r.key {
		gen := r.gen + 1
		r.pgScreenRead, r.key = pgScreenRead[subActorLogs]{}, key
		r.gen = gen
		delete(o.due, name)
	}
	ref := o.ref
	pgScreenPoll(a, o.due, name, &r.pgScreenRead, interval, func(ctx context.Context) (subActorLogs, error) {
		return a.client.SubstrateActorLogs(ctx, ref, source, container, tail)
	})
}

func subActorMessage(err error) string {
	var ae *APIError
	if errors.As(err, &ae) && ae.Message == "" || err == nil {
		return "unknown error"
	}
	return err.Error()
}
