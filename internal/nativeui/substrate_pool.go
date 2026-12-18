package nativeui

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// A WorkerPool's own page and drawer
// (web/src/components/substrate/SubstratePoolSummary.tsx, SubstratePoolPage.tsx).

const (
	tabPoolWorkers = "workers"

	// subPoolCardLimit is the most workers shown as cards; past it each is one
	// row with a slot bar.
	subPoolCardLimit = 12
)

func isSubPool(item KindItem) bool { return item.Group == substrateGroup && item.Kind == "WorkerPool" }

func subPoolExtraTabs(item KindItem) []string {
	if isSubPool(item) {
		return []string{tabPoolWorkers}
	}
	return nil
}

type subPoolDetail struct {
	APITier   substrateapi.APITier `json:"apiTier"`
	Pool      substrate.PoolRow    `json:"pool"`
	Attention *substrate.Attention `json:"attention"`
	PodRead   string               `json:"podRead"`
	Workers   []subWorkerRow       `json:"workers"`
	// Templates is nil when they were not read, and empty when none matches.
	Templates []substrate.Ref   `json:"templates"`
	Coverage  subWorkerCoverage `json:"coverage"`
}

// subPoolObj is what the open WorkerPool's screens read beside the object.
type subPoolObj struct {
	read subWorkerRead[subPoolDetail]
	due  map[string]time.Time
	open map[string]bool // the Workers tab's rows
}

func (a *App) subPool(d *detailState) *subPoolObj {
	o, fresh := coreLive[subPoolObj](d)
	if fresh {
		o.due, o.open = map[string]time.Time{}, map[string]bool{}
	}
	return o
}

// shown is the pool as Substrate and Kubernetes have it together. A read too
// small to tell whether the pool exists leaves nothing to show either.
func (o *subPoolObj) shown() (*subPoolDetail, bool) { return o.read.shown("incomplete") }

// pollSubstrateObject reads what Agent Substrate says of the open object,
// while it is drawn.
func (a *App) pollSubstrateObject(c *ui.Context, d *detailState) {
	if a.switching() || !d.loaded || d.err != nil || d.namespace == "" {
		return
	}
	if isSubPool(d.item) {
		o := a.subPool(d)
		subWorkerPoll(a, o.due, "pool", &o.read, objectPath("/substrate/workerpools", d.namespace, d.name), nil)
		c.After(homeStep)
		return
	}
	if pool := a.subWorkerPodPool(d); pool != "" {
		o := a.subWorkerPodRead(d)
		subWorkerPoll(a, o.due, "workers", &o.read, "/substrate/workers", url.Values{"pool": {d.namespace + "/" + pool}})
		c.After(homeStep)
	}
}

func (a *App) subWorkerPodRead(d *detailState) *subWorkerPodObj {
	o, fresh := coreLive[subWorkerPodObj](d)
	if fresh {
		o.due = map[string]time.Time{}
	}
	return o
}

// subPoolBadge is the chip beside the pool's name: the workspace's reading of
// it, or the controller's own status while there is none.
func (a *App) subPoolBadge(d *detailState) (subReading, bool) {
	if !isSubPool(d.item) || d.read.Resource == nil {
		return subReading{}, false
	}
	data, ok := a.subPool(d).shown()
	if !ok {
		v := health.SubstrateWorkerPool(bkUnstructured(d.read.Resource), time.Now())
		return subReading{Label: v.Reason, Level: v.Level}, true
	}
	r := subPoolReading(&data.Pool, data.Attention)
	if r.Kubernetes != "" {
		r.Meaning += " Kubernetes: " + r.Kubernetes + "."
	}
	return r.subReading, true
}

// ---- The page's problem

type subPoolProblem struct {
	title, detail, next, more, origin string
	level                             health.Level
}

func subPoolProblemOf(data *subPoolDetail) *subPoolProblem {
	f := data.Attention
	if f == nil {
		return nil
	}
	r := subPoolReading(&data.Pool, f)
	lead, rest := subSplitReading(f.Reading)
	x := &subPoolProblem{title: r.Label, detail: lead, more: rest, next: f.NextStep, level: subSeverityLevel(f.Severity), origin: "Kubernetes and Substrate"}
	// The title already counts the shortfall, which the first sentence repeats.
	if strings.HasPrefix(r.Label, "Short of workers · ") && rest != "" {
		x.detail, x.more = rest, ""
	}
	if r.Controller {
		x.origin = "WorkerPool controller status"
	} else if f.Rule == substrate.RulePoolShort {
		x.next = "Compare controller readiness with Substrate registrations below."
	}
	return x
}

// subPoolUnread is why a fact has nothing to show: the whole read's failure, or
// the workers' own.
func subPoolUnread(o *subPoolObj, namespace string) string {
	data, ok := o.shown()
	switch {
	case !ok && o.read.err == nil:
		return "Reading Substrate…"
	case !ok:
		return subPoolReadFailure(o.read.err, namespace)
	case data.APITier.State != "connected":
		return subTierReading(data.APITier).Detail
	}
	return subCoverageReason(data.Coverage.Workers, "workers")
}

// subPoolFact is one value of At a glance, with where it came from.
type subPoolFact struct {
	text, source string
	level        health.Level
	mono         bool
}

func subPoolProvisioning(obj map[string]any, data *subPoolDetail, loading bool, unread, namespace string) subPoolFact {
	desired, hasDesired := num(obj, "spec", "replicas")
	ready, hasReady := num(obj, "status", "readyReplicas")
	f := subPoolFact{level: health.LevelUnknown}
	f.text = cond(hasDesired, fmt.Sprintf("%d desired by spec", desired), "Desired workers unreported") + " · " +
		cond(hasReady, fmt.Sprintf("%d ready reported by controller", ready), "Controller readiness unreported")
	var k *substrate.Pool
	if data != nil {
		k = data.Pool.Kubernetes
	}
	var pods *substrate.PoolPods
	kh := ""
	if k != nil {
		pods, kh = k.Pods, k.Health
	}
	switch {
	case kh == string(health.LevelUnhealthy):
		f.level = health.LevelUnhealthy
	case kh == string(health.LevelHealthy) && (pods == nil || hasReady && int64(pods.Ready) == ready):
		f.level = health.LevelHealthy
	case kh == string(health.LevelDegraded) || pods != nil && hasReady && int64(pods.Ready) < ready:
		f.level = health.LevelDegraded
	}
	switch {
	case pods != nil:
		f.source = fmt.Sprintf("Pods observed by Radar: %d present, %d ready", pods.Created, pods.Ready) + cond(pods.Terminating > 0, fmt.Sprintf(", %d terminating", pods.Terminating), "")
		if hasReady && int64(pods.Ready) != ready {
			f.source += " · Counts differ from the controller’s status"
		}
	case loading:
		f.source = "Reading Pod counts…"
	case data == nil:
		f.source = unread
	case data.PodRead == "denied":
		f.source = "Requires list on pods in " + namespace
	case data.PodRead == "uncollected":
		f.source = "Worker Pods are not collected"
	default:
		f.source = "WorkerPool not read"
	}
	return f
}

func subPoolRegistration(data *subPoolDetail, unread string) subPoolFact {
	if data == nil || data.Pool.Placement == nil {
		return subPoolFact{text: "Unknown", source: unread, level: health.LevelUnknown}
	}
	w, partial := data.Pool.Placement.Workers, subCoverageInPart(data.Coverage.Workers)
	f := subPoolFact{source: "Worker registrations from Substrate", level: cond(w.Active > 0, health.LevelHealthy, health.LevelNeutral)}
	if data.Attention != nil {
		f.level = subSeverityLevel(data.Attention.Severity)
	}
	if partial {
		f.level, f.source = health.LevelUnknown, subCoverageReason(data.Coverage.Workers, "workers")
	}
	ge := cond(partial, "≥", "")
	switch {
	case partial && w.Total == 0:
		f.text = "Unknown"
	case partial && w.Active == 0:
		f.text = fmt.Sprintf("%s%d registered · accepting actors unknown", ge, w.Total)
	default:
		f.text = fmt.Sprintf("%s%d registered · %s%d accepting actors", ge, w.Total, ge, w.Active)
	}
	return f
}

// subPoolOffActive is the actors on workers that take no new ones.
func subPoolOffActive(p substrate.PoolRow, actorsPartial bool) int64 {
	if actorsPartial || p.Placement == nil || !p.Placement.Complete || p.Actors == nil || p.Placement.Workers.Draining+p.Placement.Workers.Unavailable == 0 {
		return 0
	}
	return int64(*p.Actors) - p.Placement.Slots.Used
}

func subPoolSlots(p substrate.PoolRow, connected bool) string {
	pl := p.Placement
	switch {
	case pl == nil:
		return cond(connected, "Unknown", "Not connected")
	case pl.Slots.Total == 0:
		return cond(pl.Complete, "0 slots", "Unknown")
	case pl.Complete:
		return fmt.Sprintf("%d of %d used", pl.Slots.Used, pl.Slots.Total)
	case pl.Slots.Used == 0:
		return fmt.Sprintf("Usage unknown · ≥%d slots", pl.Slots.Total)
	}
	return fmt.Sprintf("≥%d used · ≥%d slots", pl.Slots.Used, pl.Slots.Total)
}

func subPoolPlaceable(data *subPoolDetail, unread string) subPoolFact {
	if data == nil {
		return subPoolFact{text: "Unknown", source: unread, level: health.LevelUnknown}
	}
	f := subPoolFact{text: subPoolSlots(data.Pool, data.APITier.State == "connected"), source: unread, level: health.LevelUnknown}
	if data.Pool.Placement == nil {
		return f
	}
	partial := subCoverageInPart(data.Coverage.Workers)
	f.source = "Slots on active workers · actor CPU and memory can limit placement"
	switch {
	case partial:
		f.source = subCoverageReason(data.Coverage.Workers, "workers")
	case data.Attention != nil:
		f.level = subSeverityLevel(data.Attention.Severity)
	case data.Pool.Capacity == "free":
		f.level = health.LevelHealthy
	}
	if n := subPoolOffActive(data.Pool, subCoverageInPart(data.Coverage.Actors)); n > 0 {
		f.source += fmt.Sprintf(" · +%d on non-active workers", n)
	}
	return f
}

func subPoolTemplates(data *subPoolDetail, unread string) subPoolFact {
	if data == nil {
		return subPoolFact{text: "Unknown", source: unread, level: health.LevelUnknown}
	}
	partial := subCoverageInPart(data.Coverage.Templates)
	if data.Templates == nil || partial {
		f := subPoolFact{text: "Unknown", source: subCoverageReason(data.Coverage.Templates, "templates"), level: health.LevelUnknown}
		if len(data.Templates) > 0 {
			f.text = fmt.Sprintf("≥%d label-matched", len(data.Templates))
		}
		return f
	}
	return subPoolFact{text: fmt.Sprintf("%d label-matched", len(data.Templates)), source: "Template selectors matched against this pool’s labels", level: health.LevelNeutral}
}

// subPoolCoverageLine says how much of the WorkerPools was read, empty when all
// of them were.
func subPoolCoverageLine(data *subPoolDetail) string {
	if cov := data.Coverage.Pools; cov == nil || cov.State != integration.KindCoverageFull {
		return coverageLabel(cov)
	}
	return ""
}

// ---- The object's own fields

// subPoolConfig is one sandbox class and the SandboxConfig it runs under.
type subPoolConfig struct {
	class, current, pending, requested string
}

func subPoolConfigs(obj map[string]any) []subPoolConfig {
	reported := list(obj, "status", "sandboxClasses")
	var out []subPoolConfig
	for _, x := range list(obj, "spec", "sandboxClasses") {
		cfg := subPoolConfig{class: str(x, "name"), requested: str(x, "configRef", "name")}
		if at := argoNamed(reported, cfg.class); at != nil {
			cfg.current, cfg.pending = str(at, "configRef", "name"), str(at, "pendingConfigRef", "name")
		}
		out = append(out, cfg)
	}
	return out
}

// subPoolAbout is the pool's classes and their SandboxConfigs: what runs now
// and what is coming, or, for specOnly, only what the spec asks.
func subPoolAbout(obj map[string]any, specOnly bool) []pgHARow {
	classes, config := pgRow("Sandbox classes", pgLine(pgFaint("None declared"))), pgRow("SandboxConfig", pgLine(pgFaint("Unreported")))
	cfgs := subPoolConfigs(obj)
	if len(cfgs) == 0 {
		return []pgHARow{classes, config}
	}
	var names []string
	config.Lines = nil
	to := func(name string) pgHARun { return pgTo("SandboxConfig", substrateGroup, "", name, "") }
	for _, x := range cfgs {
		if x.class != "" {
			names = append(names, x.class)
		}
		l := pgLine()
		if len(cfgs) > 1 && x.class != "" {
			l.Runs = append(l.Runs, pgTxt(x.class+" · "))
		}
		switch {
		case !specOnly && x.current != "" && x.pending != "" && x.pending != x.current:
			l.Runs = append(l.Runs, to(x.current), pgTxt(" → "), to(x.pending))
		case !specOnly && x.current != "":
			l.Runs = append(l.Runs, to(x.current))
		case !specOnly && x.pending != "":
			l.Runs = append(l.Runs, pgTxt("Pending: "), to(x.pending))
		case x.requested == "":
			l.Runs = append(l.Runs, pgFaint("Unreported"))
		case specOnly:
			l.Runs = append(l.Runs, to(x.requested))
		default:
			l.Runs = append(l.Runs, pgTxt("Requested: "), to(x.requested), pgTxt(" (unresolved)"))
		}
		config.Lines = append(config.Lines, l)
	}
	classes.Lines = []pgHALine{pgLine(pgTxt(strings.Join(names, " · ")))}
	return []pgHARow{classes, config}
}

// subPoolConditions are every class's conditions, named by their class.
func subPoolConditions(obj map[string]any) []map[string]any {
	var out []map[string]any
	for _, x := range list(obj, "status", "sandboxClasses") {
		for _, cnd := range list(x, "conditions") {
			m := map[string]any{}
			for k, v := range cnd {
				m[k] = v
			}
			if name := str(x, "name"); name != "" {
				m["type"] = name + " · " + str(cnd, "type")
			}
			out = append(out, m)
		}
	}
	return out
}

// ---- Placement

func subPoolByPod(ws []subWorkerRow) []subWorkerRow {
	ws = slices.Clone(ws)
	slices.SortStableFunc(ws, func(a, b subWorkerRow) int { return strings.Compare(a.Pod, b.Pod) })
	return ws
}

func subPoolNodes(ws []subWorkerRow) []string {
	var out []string
	for _, w := range ws {
		if w.Node != "" && !slices.Contains(out, w.Node) {
			out = append(out, w.Node)
		}
	}
	return out
}

// subPoolActorTip is everything a cell has no room for.
func subPoolActorTip(x subWorkerActor) string {
	s := x.Atespace + " / " + x.Name
	if x.Kagent != nil && x.Kagent.Kind == substrate.KagentAgentSession && x.Kagent.Agent != nil {
		s += " · kagent Agent " + x.Kagent.Agent.Name
	}
	s += " · " + subPoolActorState(x) + " · template " + x.Template.Name
	if x.WorkerImpact != nil {
		s += ". " + x.WorkerImpact.Reading
	}
	return s
}

func subPoolActorState(x subWorkerActor) string {
	s := subActorStateLabel(x.State)
	if k := x.impact(); k != "" {
		s += " · " + subImpactLabel(k)
	}
	return s
}

// subPoolNoWorkersLink names the finding an empty Workers tab leads to.
func subPoolNoWorkersLink(data *subPoolDetail) string {
	if data.Attention == nil {
		return ""
	}
	if k := data.Pool.Kubernetes; k != nil {
		switch k.HealthReason {
		case "SandboxConfigNotFound":
			return "See the missing sandbox configuration →"
		case "Provisioning stalled":
			return "See why provisioning stalled →"
		}
	}
	return "See the capacity finding →"
}
