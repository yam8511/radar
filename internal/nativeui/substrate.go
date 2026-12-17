package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/substrate"
)

const (
	pageSubstrate = "page:substrate"

	substrateGroup = "ate.dev"

	// How often the web UI refetches a Substrate read while a screen shows it.
	substrateInterval = 15 * time.Second
)

// The wire shapes of /api/substrate/*: the server's response structs are
// unexported, so their fields are repeated here over the same exported types.

type substrateCoverage struct {
	*substrateapi.SnapshotCoverage
	Pools integration.KindCoverage `json:"pools"`
}

type substrateSummary struct {
	Pools *struct {
		Total  int `json:"total"`
		Short  int `json:"short"`
		Full   int `json:"full"`
		NoRoom int `json:"noRoom"`
	} `json:"pools,omitempty"`
	Workers   *substrate.WorkerCounts `json:"workers,omitempty"`
	Slots     *substrate.Usage        `json:"slots,omitempty"`
	FreeSlots []struct {
		Pool    substrate.PoolRef `json:"pool"`
		Free    int64             `json:"free"`
		Lacking string            `json:"lacking,omitempty"`
	} `json:"freeSlots,omitzero"`
	Actors *struct {
		Total          int `json:"total"`
		Crashed        int `json:"crashed"`
		AttentionCount int `json:"attentionCount"`
	} `json:"actors,omitempty"`
	Templates *struct {
		Total          int  `json:"total"`
		GoldenFailed   int  `json:"goldenFailed"`
		AttentionCount int  `json:"attentionCount"`
		NoMatchingPool *int `json:"noMatchingPool,omitempty"`
	} `json:"templates,omitempty"`
}

type substrateAtespace struct {
	Name          string                 `json:"name"`
	ActorsRead    string                 `json:"actorsRead"`
	Actors        *substrate.StateCounts `json:"actors,omitempty"`
	TemplatesRead string                 `json:"templatesRead"`
	Templates     *int                   `json:"templates,omitempty"`
}

type substrateWorkspace struct {
	APITier        substrateapi.APITier     `json:"apiTier"`
	Coverage       substrateCoverage        `json:"coverage"`
	Summary        substrateSummary         `json:"summary"`
	ActorStates    *substrate.StateCounts   `json:"actorStates,omitempty"`
	NeedsAttention []substrate.Attention    `json:"needsAttention"`
	Pools          []substrate.PoolRow      `json:"pools"`
	Checks         []substrate.Check        `json:"checks"`
	NotAssessed    []string                 `json:"notAssessed"`
	Service        substrate.ServiceSummary `json:"service"`
	Atespaces      []substrateAtespace      `json:"atespaces,omitzero"`
}

type substrateActors struct {
	Coverage       substrateapi.Coverage  `json:"coverage"`
	AttentionCount *int                   `json:"attentionCount,omitempty"`
	Total          *int                   `json:"total,omitempty"`
	Counts         *substrate.StateCounts `json:"counts,omitempty"`
	Rows           []substrate.ActorRow   `json:"rows"`
}

type substrateAssigned struct {
	Atespace string        `json:"atespace"`
	Name     string        `json:"name"`
	State    string        `json:"state"`
	Template substrate.Ref `json:"template"`
}

type substrateWorkerRow struct {
	substrate.Worker
	HasFreeSlot       bool                     `json:"hasFreeSlot"`
	HeldForSeconds    *int64                   `json:"heldForSeconds,omitempty"`
	PodReady          *bool                    `json:"podReady,omitempty"`
	PodTerminating    bool                     `json:"podTerminating,omitempty"`
	WorkerState       *substrate.WorkerReading `json:"workerState,omitempty"`
	AttentionSeverity string                   `json:"attentionSeverity,omitempty"`
	Actors            []substrateAssigned      `json:"actors,omitzero"`
}

type substrateWorkers struct {
	Coverage struct {
		Workers substrateapi.Coverage `json:"workers"`
		Actors  substrateapi.Coverage `json:"actors"`
	} `json:"coverage"`
	Counts  *substrate.WorkerCounts `json:"counts,omitempty"`
	Workers []substrateWorkerRow    `json:"workers"`
}

type substrateTemplates struct {
	Coverage struct {
		Templates substrateapi.Coverage    `json:"templates"`
		Actors    substrateapi.Coverage    `json:"actors"`
		Pools     integration.KindCoverage `json:"pools"`
	} `json:"coverage"`
	Templates []substrate.TemplateRow `json:"templates"`
}

func (c *Client) SubstrateWorkspace(ctx context.Context) (substrateWorkspace, error) {
	var out substrateWorkspace
	err := c.do(ctx, http.MethodGet, "/substrate/workspace", nil, &out)
	return out, err
}

func (c *Client) SubstrateWorkers(ctx context.Context) (substrateWorkers, error) {
	var out substrateWorkers
	err := c.do(ctx, http.MethodGet, "/substrate/workers", nil, &out)
	return out, err
}

func (c *Client) SubstrateTemplates(ctx context.Context) (substrateTemplates, error) {
	var out substrateTemplates
	err := c.do(ctx, http.MethodGet, "/substrate/templates", nil, &out)
	return out, err
}

// The workspace's screens. Pools is the WorkerPool kind's own list.
const (
	subOverview  = "overview"
	subActors    = "actors"
	subTemplates = "templates"
	subWorkers   = "workers"
	subPools     = "pools"
)

var subScreens = []string{subOverview, subActors, subTemplates, subWorkers, subPools}

var subScreenLabel = map[string]string{
	subOverview: "Overview", subActors: "Actors", subTemplates: "Templates", subWorkers: "Workers", subPools: "Pools",
}

// subRoute is where the workspace is, as the web UI's address says it.
type subRoute struct {
	screen string
	// actor and template are the page open over the screen, if any.
	actor, template *substrate.Ref
	// tab is the actor page's.
	tab string
	// filter is the query a link narrowed the list to: state, atespace,
	// template, pool, worker, node, nodeHas, agent, q. seq counts the visits,
	// so a list knows when to start over on it.
	filter map[string]string
	seq    int
}

type substrateView struct {
	route subRoute
	// back are the places an actor's or a template's page was opened from.
	back []subRoute
	// drawer is the actor shown beside the screen. Substrate's actors are not
	// Kubernetes objects, so they have a drawer of their own.
	drawer *substrate.Ref

	// actors is what the actor screens keep.
	actors *subActorView
	// tables is what the Templates and Workers screens keep.
	tables *subTables

	ws     loaded[substrateWorkspace]
	wsAt   time.Time
	status loaded[subStatus]
	conn   loaded[subConnection]
	prom   loaded[promStatus]
	due    map[string]time.Time
	// settingsOpen notices the settings dialog closing, after which every
	// read may go through another connection.
	settingsOpen bool

	width  float32
	open   map[string]bool
	scroll map[string]*ui.ScrollState

	poolFilter int
	poolQuery  string
}

func newSubstrateView() *substrateView {
	return &substrateView{route: subRoute{screen: subOverview}, due: map[string]time.Time{}, open: map[string]bool{}, scroll: map[string]*ui.ScrollState{}}
}

func (a *App) substrateInstalled() bool {
	_, ok := a.catalog.ForRef("WorkerPool", substrateGroup)
	return ok
}

// loadSubstrate reads everything again as the next frame polls it.
func (a *App) loadSubstrate() {
	v := a.substrate
	clear(v.due)
	if v.actors == nil {
		return
	}
	clear(v.actors.listDue)
	if v.actors.one != nil {
		clear(v.actors.one.due)
	}
}

// subGo opens a screen narrowed to a filter.
func (a *App) subGo(screen string, filter map[string]string) {
	v := a.substrate
	v.route = subRoute{screen: screen, filter: filter, seq: v.route.seq + 1}
	v.back, v.drawer = nil, nil
	if a.page == pageSubstrate {
		a.closeDetail()
		return
	}
	a.showPage(pageSubstrate)
}

func (a *App) subShowActors(filter map[string]string)  { a.subGo(subActors, filter) }
func (a *App) subShowWorkers(filter map[string]string) { a.subGo(subWorkers, filter) }

// subOpenActor opens an actor's page, on a tab or its first.
func (a *App) subOpenActor(ref substrate.Ref, tab string) {
	a.subPage(subRoute{screen: subActors, actor: &ref, tab: tab})
}

func (a *App) subOpenTemplate(ref substrate.Ref) {
	a.subPage(subRoute{screen: subTemplates, template: &ref})
}

// subPage opens a page over the screens and remembers where from.
func (a *App) subPage(to subRoute) {
	v := a.substrate
	from, back := v.route, v.back
	if a.page != pageSubstrate {
		back = nil
	} else if from.actor == nil || to.actor == nil || *from.actor != *to.actor {
		back = append(back, from)
	}
	a.subGo(to.screen, nil)
	to.seq = v.route.seq
	v.route, v.back = to, back
}

// subBack leaves a page for the screen or page it was opened from.
func (a *App) subBack() {
	v := a.substrate
	if len(v.back) == 0 {
		a.subGo(v.route.screen, nil)
		return
	}
	to, back := v.back[len(v.back)-1], v.back[:len(v.back)-1]
	a.subGo(to.screen, nil)
	// A screen left for a page keeps what it was narrowed to since, so it is
	// not told to start over.
	if to.actor != nil || to.template != nil {
		to.seq = v.route.seq
	}
	v.route, v.back = to, back
}

// subBackLabel names where subBack goes.
func (a *App) subBackLabel() string {
	v := a.substrate
	if len(v.back) == 0 {
		return "Back to " + subScreenLabel[v.route.screen]
	}
	to := v.back[len(v.back)-1]
	switch {
	case to.actor != nil:
		return "Back to " + to.actor.Name
	case to.template != nil:
		return "Back to " + to.template.Name
	}
	return "Back to " + subScreenLabel[to.screen]
}

// subActorDrawer shows an actor beside the screen; nil closes it. One drawer
// shows at a time.
func (a *App) subActorDrawer(ref *substrate.Ref) {
	if ref != nil && a.detail != nil {
		a.closeDetail()
	}
	a.substrate.drawer = ref
}

// subOpenPool opens a WorkerPool's page.
func (a *App) subOpenPool(namespace, name string) {
	a.openRef("WorkerPool", substrateGroup, namespace, name)
	a.openFull(tabOverview)
}

// subOpenSubject follows a link: an actor list, an actor (its drawer, or its
// page from an actor's page), a template's page, or a Kubernetes object.
func (a *App) subOpenSubject(s substrate.Subject) {
	ref := substrate.Ref{Atespace: s.Atespace, Name: s.Name}
	switch s.Kind {
	case substrate.SubjectActors:
		a.subShowActors(s.Filter)
	case substrate.SubjectActor:
		switch {
		case ref.Atespace == "" || ref.Name == "":
		case a.page != pageSubstrate || a.substrate.route.actor != nil || a.detail != nil && a.detail.full:
			a.subOpenActor(ref, "")
		default:
			a.subActorDrawer(&ref)
		}
	case substrate.SubjectActorTemplate:
		if ref.Atespace != "" && ref.Name != "" {
			a.subOpenTemplate(ref)
		}
	case substrate.SubjectWorkerPool:
		a.openRef("WorkerPool", substrateGroup, s.Namespace, s.Name)
	case substrate.SubjectWorker, substrate.SubjectPod:
		a.openRef("Pod", "", s.Namespace, s.Name)
	case substrate.SubjectNode:
		a.openRef("Node", "", "", s.Name)
	case subSubjectAgent:
		a.openRef("Agent", substrate.KagentGroup, s.Namespace, s.Name)
	}
}

// subStatus and subConnection add what only these screens read to the
// settings' shapes.
type subStatus struct {
	substrateStatus
	CanConfigure bool `json:"canConfigure"`
}

type subConnection struct {
	substrateConnection
	Managed struct {
		Endpoint   string `json:"endpoint"`
		ServerName string `json:"serverName"`
		Trust      string `json:"trust"`
	} `json:"managed"`
}

func pluralWordN(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func substrateStateTone(state string) Tone {
	switch state {
	case substrate.StateRunning:
		return ToneHealthy
	case substrate.StateCrashed:
		return ToneUnhealthy
	case substrate.StateResuming, substrate.StateSuspending, substrate.StateReverting, substrate.StateDeleting:
		return ToneDegraded
	}
	return ToneNeutral
}

// substrateStateCounts is a phase distribution, busiest first.
func substrateStateCounts(c *substrate.StateCounts) string {
	if c == nil || c.Total == 0 {
		return ""
	}
	type kv struct {
		k string
		v int
	}
	var list []kv
	for k, v := range c.ByState {
		if v > 0 {
			list = append(list, kv{k, v})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	parts := make([]string, len(list))
	for i, e := range list {
		parts[i] = fmt.Sprintf("%d %s", e.v, e.k)
	}
	return strings.Join(parts, " · ")
}
