package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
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

	substrateTabOverview  = "Overview"
	substrateTabActors    = "Actors"
	substrateTabWorkers   = "Workers"
	substrateTabTemplates = "Templates"

	substrateAttentionShown = 6
	substrateActorsLimit    = 500
)

var substrateTabs = []string{substrateTabOverview, substrateTabActors, substrateTabWorkers, substrateTabTemplates}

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

func (c *Client) SubstrateActors(ctx context.Context, filter map[string]string, attention bool) (substrateActors, error) {
	q := url.Values{"sort": {"attention"}, "limit": {fmt.Sprint(substrateActorsLimit)}}
	for k, v := range filter {
		q.Set(k, v)
	}
	if attention {
		q.Set("attention", "1")
	}
	var out substrateActors
	err := c.do(ctx, http.MethodGet, "/substrate/actors", q, &out)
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

type substrateView struct {
	tab       string
	ws        loaded[substrateWorkspace]
	actors    loaded[substrateActors]
	workers   loaded[substrateWorkers]
	templates loaded[substrateTemplates]
	showAll   bool

	// filter is the /actors query a finding's link set; attention narrows
	// to the actors the Needs attention filter covers.
	filter    map[string]string
	attention bool
	query     string

	actorSel, workerSel, templateSel       int
	actorTable, workerTable, templateTable ui.ListState
	scroll                                 ui.ScrollState
}

func newSubstrateView() *substrateView {
	return &substrateView{tab: substrateTabOverview, actorSel: -1, workerSel: -1, templateSel: -1}
}

func (a *App) substrateInstalled() bool {
	_, ok := a.catalog.ForRef("WorkerPool", substrateGroup)
	return ok
}

func (a *App) loadSubstrate() {
	v := a.substrate
	load(a, &v.ws, a.client.SubstrateWorkspace)
	switch v.tab {
	case substrateTabActors:
		filter, attention := v.filter, v.attention
		load(a, &v.actors, func(ctx context.Context) (substrateActors, error) {
			return a.client.SubstrateActors(ctx, filter, attention)
		})
	case substrateTabWorkers:
		load(a, &v.workers, a.client.SubstrateWorkers)
	case substrateTabTemplates:
		load(a, &v.templates, a.client.SubstrateTemplates)
	}
}

// substrateShowActors opens the Actors tab on a filter, as a finding's link
// to a filtered actor list does.
func (a *App) substrateShowActors(filter map[string]string, attention bool) {
	v := a.substrate
	v.tab, v.filter, v.attention, v.query = substrateTabActors, filter, attention, ""
	v.actors = loaded[substrateActors]{}
	a.loadSubstrate()
}

// substrateOpen follows a finding's subject: Kubernetes objects open in the
// resource view, Substrate's own on their tab.
func (a *App) substrateOpen(s substrate.Subject) {
	v := a.substrate
	switch s.Kind {
	case substrate.SubjectActors:
		a.substrateShowActors(s.Filter, false)
	case substrate.SubjectActor:
		a.substrateShowActors(map[string]string{"atespace": s.Atespace, "q": s.Name}, false)
	case substrate.SubjectActorTemplate:
		v.tab, v.query = substrateTabTemplates, s.Name
		a.loadSubstrate()
	case substrate.SubjectWorker:
		v.tab, v.query = substrateTabWorkers, s.Name
		a.loadSubstrate()
	case substrate.SubjectWorkerPool:
		a.openRef("WorkerPool", substrateGroup, s.Namespace, s.Name)
	case substrate.SubjectNode:
		a.openRef("Node", "", "", s.Name)
	case substrate.SubjectPod:
		a.openRef("Pod", "", s.Namespace, s.Name)
	}
}

func substrateSubjectText(s substrate.Subject) string {
	switch s.Kind {
	case substrate.SubjectActors:
		return "View actors"
	case substrate.SubjectActorTemplate:
		return "Template " + s.Name
	case substrate.SubjectWorkerPool:
		return "WorkerPool " + s.Name
	}
	return s.Kind + " " + s.Name
}

var substrateRuleArea = map[string]string{
	"noMatchingPool": "templates", "missingTemplate": "templates", "goldenSnapshotFailed": "templates",
	"workerUnavailable": "workers", "workerDraining": "workers", "workerRestarting": "workers",
	"poolShort": "pools", "poolFull": "pools", "poolNoRoom": "pools",
	"nodeUploadsOverdue": "nodes",
}

func substrateArea(rule string) string {
	if a, ok := substrateRuleArea[rule]; ok {
		return a
	}
	return "actors"
}

func substrateSeverityTone(s string) Tone {
	switch s {
	case "critical":
		return ToneUnhealthy
	case "alert", "warning":
		return ToneDegraded
	}
	return ToneNeutral
}

func toneRank(t Tone) int {
	switch t {
	case ToneUnhealthy:
		return 3
	case ToneDegraded:
		return 2
	case ToneHealthy:
		return 1
	}
	return 0
}

// substrateAreaTone is a fact's tone where Needs attention has rows about
// its area: the worst of theirs, so a condition reads one tone in its row and
// in the fact. Info rows are expected and do not colour it.
func substrateAreaTone(w substrateWorkspace, area string, base Tone) Tone {
	for _, r := range w.NeedsAttention {
		if r.Severity == "info" || substrateArea(r.Rule) != area {
			continue
		}
		if t := substrateSeverityTone(r.Severity); toneRank(t) > toneRank(base) {
			base = t
		}
	}
	return base
}

func coverageInPart(c *substrateapi.Coverage) bool { return c == nil || c.State != "full" }

func ge(partial bool, n int) string {
	if partial {
		return fmt.Sprintf("≥%d", n)
	}
	return fmt.Sprint(n)
}

type substrateFact struct {
	label, value, tip string
	tone              Tone
}

// substrateFacts is the status line: pools, workers, slots, actors,
// templates, then what Prometheus says. A value Radar did not read says so,
// never 0.
func substrateFacts(w substrateWorkspace) []substrateFact {
	s := w.Summary
	connected := w.APITier.State == "connected"
	notRead := "Not connected"
	if connected {
		notRead = "Unknown"
	}
	var snap *substrateapi.SnapshotCoverage = w.Coverage.SnapshotCoverage
	cov := func(pick func(*substrateapi.SnapshotCoverage) *substrateapi.Coverage) *substrateapi.Coverage {
		if snap == nil {
			return nil
		}
		return pick(snap)
	}
	poolsPartial := w.Coverage.Pools.State != integration.KindCoverageFull && w.Coverage.Pools.State != ""
	var facts []substrateFact

	if p := s.Pools; p != nil {
		var notes []string
		if p.Short > 0 {
			notes = append(notes, fmt.Sprintf("%d short of workers", p.Short))
		}
		if p.Full > 0 {
			notes = append(notes, fmt.Sprintf("%d full", p.Full))
		}
		if p.NoRoom > 0 {
			notes = append(notes, fmt.Sprintf("%d with no room for an actor", p.NoRoom))
		}
		f := substrateFact{label: "Worker pools", value: strings.Join(append([]string{ge(poolsPartial, p.Total) + " " + pluralWordN(p.Total, "pool", "pools")}, notes...), " · ")}
		if poolsPartial && p.Total == 0 {
			f.value = "Pool count unknown"
		}
		base := ToneNeutral
		switch {
		case len(notes) > 0:
			base = ToneDegraded
		case p.Total > 0:
			base = ToneHealthy
		}
		f.tone = substrateAreaTone(w, "pools", base)
		if poolsPartial {
			f.tip = "WorkerPools: " + coverageGap(w.Coverage.Pools, "WorkerPools", "")
		}
		facts = append(facts, f)
	} else {
		facts = append(facts, substrateFact{label: "Worker pools", value: "Unknown", tip: "WorkerPools: " + coverageGap(w.Coverage.Pools, "WorkerPools", "")})
	}

	if wc := s.Workers; wc != nil {
		partial := coverageInPart(cov(func(c *substrateapi.SnapshotCoverage) *substrateapi.Coverage { return &c.Workers }))
		parts := []string{ge(partial, wc.Active) + " active"}
		if partial && wc.Active == 0 {
			parts[0] = "Active worker count unknown"
		}
		if wc.Draining > 0 {
			parts = append(parts, ge(partial, wc.Draining)+" draining")
		}
		if wc.Unavailable > 0 {
			parts = append(parts, ge(partial, wc.Unavailable)+" unavailable")
		}
		base := ToneNeutral
		switch {
		case wc.Unavailable > 0:
			base = ToneDegraded
		case partial:
		case wc.Total > 0:
			base = ToneHealthy
		}
		facts = append(facts, substrateFact{label: "Workers", value: strings.Join(parts, " · "), tone: substrateAreaTone(w, "workers", base)})
	} else {
		// Without the API, the worker Pods Kubernetes calls ready stand in, said as Pods.
		ready, desired, readable, known, desiredKnown := 0, int64(0), 0, 0, true
		for _, p := range w.Pools {
			if p.Kubernetes == nil {
				continue
			}
			known++
			if p.Kubernetes.Pods != nil {
				readable++
				ready += p.Kubernetes.Pods.Ready
			}
			if p.Kubernetes.Desired == nil {
				desiredKnown = false
			} else {
				desired += *p.Kubernetes.Desired
			}
		}
		partial := poolsPartial || readable < known
		f := substrateFact{label: "Worker Pods", tip: "Ready worker Pods, from Kubernetes. Whether Substrate places actors on them needs its API."}
		switch {
		case readable == 0 || (partial && ready == 0):
			f.value = "Worker Pod readiness unknown"
		default:
			f.value = ge(partial, ready) + " Pods ready"
			if desiredKnown {
				f.value += fmt.Sprintf(" of %d desired", desired)
				if !partial && int64(ready) < desired {
					f.tone = ToneDegraded
				}
			}
		}
		facts = append(facts, f)
	}

	if sl := s.Slots; sl != nil {
		partial := coverageInPart(cov(func(c *substrateapi.SnapshotCoverage) *substrateapi.Coverage { return &c.Workers }))
		f := substrateFact{label: "Actor slots", tip: "Over active workers, the only ones Substrate places actors on. Slots count actors only: placement also books each actor’s CPU and memory."}
		switch {
		case partial && sl.Total == 0:
			f.value = "Actor slot capacity unknown"
		case partial:
			f.value = fmt.Sprintf("≥%d actor slots", sl.Total)
		default:
			f.value = fmt.Sprintf("%d of %d actor slots used", sl.Used, sl.Total)
			f.tone = ToneHealthy
			if sl.Total-sl.Used <= 0 {
				f.tone = ToneDegraded
			}
			var blocked []string
			var blockedFree int64
			for _, fs := range s.FreeSlots {
				if fs.Lacking != "" {
					blocked = append(blocked, fs.Pool.Name)
					blockedFree += fs.Free
				}
			}
			if len(blocked) > 0 {
				who := blocked[0] + "’s workers have"
				if len(blocked) > 1 {
					who = fmt.Sprintf("%d pools’ workers have", len(blocked))
				}
				f.value += " · " + who + " no CPU or memory left for an actor"
				if blockedFree >= sl.Total-sl.Used {
					f.tone = ToneDegraded
				}
			}
		}
		facts = append(facts, f)
	} else {
		facts = append(facts, substrateFact{label: "Actor slots", value: notRead})
	}

	if ac := s.Actors; ac != nil {
		partial := coverageInPart(cov(func(c *substrateapi.SnapshotCoverage) *substrateapi.Coverage { return &c.Actors }))
		f := substrateFact{label: "Actors", value: ge(partial, ac.Total) + " total"}
		switch {
		case partial && ac.Total == 0:
			f.value = "Actor count unknown"
		case ac.Crashed > 0:
			f.value += fmt.Sprintf(", %d crashed", ac.Crashed)
			f.tone = ToneUnhealthy
		case ac.Total > 0:
			f.tone = ToneHealthy
		}
		facts = append(facts, f)
	} else {
		facts = append(facts, substrateFact{label: "Actors", value: notRead})
	}

	if t := s.Templates; t != nil {
		partial := coverageInPart(cov(func(c *substrateapi.SnapshotCoverage) *substrateapi.Coverage { return &c.Templates }))
		noPool := 0
		if t.NoMatchingPool != nil {
			noPool = *t.NoMatchingPool
		}
		parts := []string{ge(partial, t.Total) + " " + pluralWordN(t.Total, "template", "templates")}
		if t.GoldenFailed > 0 {
			parts = append(parts, fmt.Sprintf("%d golden snapshot failed", t.GoldenFailed))
		}
		if noPool > 0 {
			parts = append(parts, fmt.Sprintf("%d with no pool", noPool))
		}
		f := substrateFact{label: "Templates", value: strings.Join(parts, " · ")}
		base := ToneNeutral
		switch {
		case partial && t.Total == 0:
			f.value = "Template count unknown"
		case noPool > 0 || t.GoldenFailed > 0:
			base = ToneDegraded
		case t.Total > 0:
			base = ToneHealthy
		}
		f.tone = substrateAreaTone(w, "templates", base)
		facts = append(facts, f)
	} else {
		facts = append(facts, substrateFact{label: "Templates", value: notRead})
	}
	return append(facts, substrateServiceFacts(w)...)
}

func pluralWordN(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// substrateServiceFacts is what Prometheus says about delivery. A value it
// didn't give is unknown, never a calm none; and where Substrate's API holds
// a definite problem (crashed actors, unstored snapshots), that sets the
// colour, whatever Prometheus counted.
func substrateServiceFacts(w substrateWorkspace) []substrateFact {
	svc := w.Service
	window := orDefault(svc.Window, "1h")
	var facts []substrateFact
	measured := svc.Read && (svc.SlowestResume != nil || svc.Crashes != nil || svc.NodesOverdue > 0 || svc.MostFailedResumes != nil)
	if !measured {
		f := substrateFact{label: "Delivery (" + window + ")", value: "Unavailable · no Substrate series",
			tip: orDefault(svc.Why, "Prometheus holds no Agent Substrate series, so resume latency, failed resumes and crash rates are unknown.")}
		if svc.Collecting {
			f.value = "Being collected from Prometheus"
		}
		facts = append(facts, f)
	} else {
		var resume []string
		if r := svc.SlowestResume; r != nil {
			resume = append(resume, "slowest p95 "+trimFloat(r.Value)+"s on "+r.Pool.Name)
		}
		failed := svc.MostFailedResumes != nil && svc.MostFailedResumes.Value > 0
		if failed {
			resume = append(resume, trimFloat(svc.MostFailedResumes.Value)+"% failed on "+svc.MostFailedResumes.Pool.Name)
		}
		f := substrateFact{label: "Resumes (" + window + ")", value: "Unknown"}
		if len(resume) > 0 {
			f.value, f.tone = strings.Join(resume, ", "), ToneHealthy
			if failed {
				f.tone = ToneDegraded
			}
		}
		facts = append(facts, f)
		crashedNow := 0
		if w.Summary.Actors != nil {
			crashedNow = w.Summary.Actors.Crashed
		}
		c := substrateFact{label: "Crashes (" + window + ")", value: "Unknown"}
		if svc.Crashes != nil && !(*svc.Crashes < 0.5 && svc.PoolsUnknown > 0) {
			n := int(*svc.Crashes + 0.5)
			c.value, c.tone = fmt.Sprint(n), ToneHealthy
			if n > 0 || crashedNow > 0 {
				c.tone = ToneUnhealthy
			}
			if crashedNow > 0 && n == 0 {
				c.tip = fmt.Sprintf("Prometheus counts no crashes in the last %s; Substrate’s API lists %s now.", window, plural(crashedNow, "crashed actor", "crashed actors"))
			}
		}
		facts = append(facts, c)
	}
	unstored, worst := 0, ToneNeutral
	for _, r := range w.NeedsAttention {
		if r.Rule != "uploadOverdue" && r.Rule != "nodeUploadsOverdue" {
			continue
		}
		if r.Rule == "uploadOverdue" {
			unstored += r.Count
		}
		if t := substrateSeverityTone(r.Severity); toneRank(t) > toneRank(worst) {
			worst = t
		}
	}
	switch {
	case unstored > 0:
		facts = append(facts, substrateFact{label: "Uploads", value: plural(unstored, "snapshot", "snapshots") + " not stored yet", tone: worst})
	case svc.Read && svc.NodesOverdue > 0:
		if worst == ToneNeutral {
			worst = ToneDegraded
		}
		facts = append(facts, substrateFact{label: "Uploads", value: "Overdue on " + plural(svc.NodesOverdue, "node", "nodes"), tone: worst})
	}
	return facts
}

// substrateTierNotice says why Substrate's API is not read, and what that
// leaves: Kubernetes' side only.
func substrateTierNotice(t substrateapi.APITier) string {
	switch t.State {
	case "connected":
		if t.LastError != nil {
			return "Showing Substrate’s read from " + ago(t.ReadAt) + "; the newest read failed: " + t.LastError.Message
		}
		return ""
	case "connecting":
		return "Reading Substrate’s API for the first time…"
	}
	msg := orDefault(t.Reason, "Radar is not connected to Substrate’s API.")
	if t.Code == "notConfigured" {
		msg += " Connect it in Settings → Agent Substrate in Radar’s web UI."
	}
	return sentence(msg) + " Actors, templates and workers are kept in Substrate’s API, so only WorkerPools from Kubernetes show here."
}

// substrateCoverageGaps names each API kind read only in part, with the
// atespaces left out.
func substrateCoverageGaps(w substrateWorkspace) []string {
	var gaps []string
	if s := w.Coverage.SnapshotCoverage; s != nil {
		for _, k := range []struct {
			name string
			c    substrateapi.Coverage
		}{{"actors", s.Actors}, {"templates", s.Templates}, {"workers", s.Workers}, {"atespaces", s.Atespaces}} {
			if k.c.State == "full" || k.c.State == "" {
				continue
			}
			g := k.name + " (" + k.c.State
			if k.c.Code != "" {
				g += ": " + k.c.Code
			}
			if len(k.c.DeniedAtespaces) > 0 {
				g += "; denied in " + namesAndMore(k.c.DeniedAtespaces, 4)
			}
			if len(k.c.UnreadAtespaces) > 0 {
				g += "; not read in " + namesAndMore(k.c.UnreadAtespaces, 4)
			}
			gaps = append(gaps, g+")")
		}
	}
	if st := w.Coverage.Pools.State; st != "" && st != integration.KindCoverageFull && st != integration.KindCoverageNotInstalled {
		gaps = append(gaps, "WorkerPools ("+strings.ToLower(coverageGap(w.Coverage.Pools, "WorkerPools", ""))+")")
	}
	return gaps
}

// substrateChecksLine is what the checks covered, so an empty list never
// reads as healthy.
func substrateChecksLine(w substrateWorkspace) (ran int, skipped []string) {
	for _, c := range w.Checks {
		switch {
		case c.Ran:
			ran++
		case c.Collecting:
			skipped = append(skipped, c.Label+": still collecting")
		default:
			skipped = append(skipped, c.Label+": "+orDefault(c.Why, "its inputs were not read"))
		}
	}
	return ran, skipped
}

// substrateHeld is how long a state has held at least: Substrate records
// no transition time, but every change updates the object.
func substrateHeld(updated time.Time, now time.Time) string {
	if updated.IsZero() || !now.After(updated) {
		return ""
	}
	return "at least " + shortDuration(now.Sub(updated))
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

func substrateGoldenText(g substrate.Golden) (string, Tone) {
	switch g.State {
	case substrate.GoldenReady:
		return "Golden ready", ToneHealthy
	case substrate.GoldenFailed:
		return "Golden failed", ToneUnhealthy
	case substrate.GoldenBuilding:
		if g.Blocked != "" {
			return "Golden blocked: no pool", ToneDegraded
		}
		return "Golden building", ToneDegraded
	case substrate.GoldenDisabled:
		return "No golden snapshot", ToneNeutral
	}
	return orDefault(g.State, "Unknown"), ToneNeutral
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

func substrateFilterText(f map[string]string) string {
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + f[k]
	}
	return strings.Join(parts, " · ")
}
