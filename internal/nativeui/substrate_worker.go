package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// Agent Substrate's workers: their list, the actors in their slots, and what
// a worker's own Pod says of it. The wire shapes repeat the server's
// unexported response structs over the same exported types.

const subWorkerPoolLabel = "ate.dev/worker-pool"

type subWorkerActor struct {
	Atespace     string                  `json:"atespace"`
	Name         string                  `json:"name"`
	State        string                  `json:"state"`
	Template     substrate.Ref           `json:"template"`
	UpdateTime   time.Time               `json:"updateTime"`
	WorkerImpact *substrate.WorkerImpact `json:"workerImpact"`
	Kagent       *substrate.KagentActor  `json:"kagent"`
}

func (x subWorkerActor) ref() substrate.Ref {
	return substrate.Ref{Atespace: x.Atespace, Name: x.Name}
}

func (x subWorkerActor) impact() string {
	if x.WorkerImpact == nil {
		return ""
	}
	return x.WorkerImpact.Kind
}

type subWorkerRow struct {
	substrate.Worker
	HasFreeSlot       bool                     `json:"hasFreeSlot"`
	HeldForSeconds    *int64                   `json:"heldForSeconds"`
	PodReady          *bool                    `json:"podReady"`
	PodTerminating    bool                     `json:"podTerminating"`
	WorkerState       *substrate.WorkerReading `json:"workerState"`
	AttentionSeverity string                   `json:"attentionSeverity"`
	// Actors is nil when they were not read, and empty when none is on it.
	Actors []subWorkerActor `json:"actors"`
}

func (w subWorkerRow) poolKey() string { return w.Namespace + "/" + w.Pool }

func (w subWorkerRow) full() bool { return w.State == substrate.WorkerActive && !w.HasFreeSlot }

type subWorkerCoverage struct {
	Workers   *substrateapi.Coverage    `json:"workers"`
	Actors    *substrateapi.Coverage    `json:"actors"`
	Templates *substrateapi.Coverage    `json:"templates"`
	Pools     *integration.KindCoverage `json:"pools"`
}

type subWorkerList struct {
	APITier  substrateapi.APITier `json:"apiTier"`
	Coverage subWorkerCoverage    `json:"coverage"`
	Workers  []subWorkerRow       `json:"workers"`
}

// subWorkerRead is a read of one of these screens and when it last succeeded.
type subWorkerRead[T any] struct {
	loaded[T]
	at time.Time
}

// subWorkerPoll reads while the screen is drawn, at the web UI's interval.
func subWorkerPoll[T any](a *App, due map[string]time.Time, key string, r *subWorkerRead[T], path string, q url.Values) {
	pollRead(a, due, key, &r.loaded, substrateInterval, func(ctx context.Context) (T, error) {
		var out T
		err := a.client.do(ctx, http.MethodGet, path, q, &out)
		return out, err
	}, func() {
		if r.err == nil {
			r.at = time.Now()
		}
	})
}

// shown is the answer to draw: a failure that ends the read for good replaces
// what an earlier one kept.
func (r *subWorkerRead[T]) shown(alsoEnds ...string) (*T, bool) {
	if !r.ok || r.err != nil && (subDefinitive(r.err) || slices.Contains(alsoEnds, errorCode(r.err))) {
		return nil, false
	}
	return &r.data, true
}

// ---- What a worker says

// subWorkerSlots is what one worker's slots hold. total is unknown when the
// worker reported no capacity.
func subWorkerSlots(w subWorkerRow) (used, free int, total int, known bool) {
	used = len(w.Actors)
	if w.Allocated != nil {
		used = max(used, int(w.Allocated.Actors))
	}
	if w.Capacity == nil {
		return used, 0, 0, false
	}
	total = int(w.Capacity.Actors)
	return used, max(0, total-used), total, true
}

// subWorkerSlotsText counts free slots, not their positions. A worker that
// takes no new actors has unused slots, not free ones.
func subWorkerSlotsText(w subWorkerRow) string {
	used, free, total, known := subWorkerSlots(w)
	if !known {
		return plural(used, "actor", "actors") + " · slot capacity unknown"
	}
	rest := fmt.Sprintf("%d unused · takes no new actors", free)
	if w.State == substrate.WorkerActive {
		rest = fmt.Sprintf("%d free", free)
	}
	return fmt.Sprintf("%d of %d actor slots used · %s", used, total, rest)
}

// subWorkerLost is the actors lost to the worker's restart while Substrate has
// not yet reconciled it, said beside the chip.
func subWorkerLost(w subWorkerRow) string {
	if w.WorkerState == nil || w.WorkerState.Kind != "reconciling" || w.WorkerState.Lost == nil || *w.WorkerState.Lost == 0 {
		return ""
	}
	return plural(*w.WorkerState.Lost, "actor", "actors") + " lost"
}

func subWorkerHeld(w subWorkerRow) string {
	if w.HeldForSeconds == nil {
		return ""
	}
	return "for at least " + subDuration(time.Duration(*w.HeldForSeconds)*time.Second)
}

// subWorkerUsage is how much of one dimension is taken, empty when the worker
// reported no capacity.
func subWorkerUsage(w subWorkerRow, dim string) string {
	if w.Capacity == nil {
		return ""
	}
	var used substrate.Resources
	if w.Allocated != nil {
		used = *w.Allocated
	}
	switch dim {
	case "cpu":
		return subCPU(used.CPUMillicores) + " of " + subCPU(w.Capacity.CPUMillicores)
	case "memory":
		return subBytes(used.MemoryBytes) + " of " + subBytes(w.Capacity.MemoryBytes)
	}
	return fmt.Sprintf("%d of %d", used.Actors, w.Capacity.Actors)
}

const (
	subWorkerReserved   = "Reserved: what the actors on it request, with their runtime’s overhead, of the capacity the worker reports to Substrate. Not measured usage."
	subWorkerNoCapacity = "Substrate counts an unreported actor capacity as zero: this worker takes no actors."
	subWorkerFullTip    = "No actor slot left: Substrate places no new actor on this worker until one suspends. The pool’s own badge says whether any of its workers has room."
)

// ---- Order and filters

var (
	subWorkerSeverityRank = map[string]int{"critical": 0, "alert": 1, "warning": 2, "info": 3}
	subWorkerStateRank    = map[string]int{substrate.WorkerUnavailable: 0, substrate.WorkerDraining: 1, substrate.WorkerUnknown: 2, substrate.WorkerActive: 3}
)

// subWorkerRank puts a worker whose actors lost their sandboxes with the
// unavailable ones: its actors are as affected.
func subWorkerRank(w subWorkerRow) int {
	if r, ok := subWorkerSeverityRank[w.AttentionSeverity]; ok {
		return r
	}
	if w.WorkerState != nil && w.WorkerState.Lost != nil && *w.WorkerState.Lost > 0 {
		return 0
	}
	return 4
}

// subWorkerSort puts the worst state first, then full workers, then goes by
// name.
func subWorkerSort(ws []subWorkerRow) []subWorkerRow {
	ws = slices.Clone(ws)
	roomy := func(w subWorkerRow) int { return cond(w.State == substrate.WorkerActive && w.HasFreeSlot, 1, 0) }
	slices.SortStableFunc(ws, func(a, b subWorkerRow) int {
		return cmp.Or(subWorkerRank(a)-subWorkerRank(b), subWorkerStateRank[a.State]-subWorkerStateRank[b.State], roomy(a)-roomy(b), strings.Compare(a.Pod, b.Pod))
	})
	return ws
}

type subWorkerGroup struct {
	key     string
	workers []subWorkerRow
}

// subWorkerGroups is the workers by pool, the pool with the worst worker
// first.
func subWorkerGroups(ws []subWorkerRow) []subWorkerGroup {
	by := map[string][]subWorkerRow{}
	for _, w := range ws {
		by[w.poolKey()] = append(by[w.poolKey()], w)
	}
	out := make([]subWorkerGroup, 0, len(by))
	for k, g := range by {
		out = append(out, subWorkerGroup{k, subWorkerSort(g)})
	}
	slices.SortFunc(out, func(a, b subWorkerGroup) int {
		return cmp.Or(subWorkerRank(a.workers[0])-subWorkerRank(b.workers[0]), strings.Compare(a.key, b.key))
	})
	return out
}

var subWorkerSegments = []struct{ id, label string }{
	{"", "All"}, {"attention", "Needs attention"}, {substrate.WorkerActive, "Active"}, {substrate.WorkerDraining, "Draining"}, {substrate.WorkerUnavailable, "Unavailable"},
}

func subWorkerIn(w subWorkerRow, segment string) bool {
	switch segment {
	case "", "all":
		return true
	case "attention":
		return w.AttentionSeverity != "" && w.AttentionSeverity != "info"
	}
	return w.State == segment
}

// subWorkerCount is a segment's count: a lower bound over a partial read, and
// nothing where that would be 0.
func subWorkerCount(n int, partial bool) string {
	switch {
	case !partial:
		return fmt.Sprint(n)
	case n > 0:
		return fmt.Sprintf("≥%d", n)
	}
	return ""
}

// subWorkerPoolText is a pool's workers: registered with Substrate, of those
// active, and the count Kubernetes was asked for. It comes from the pool's own
// totals, not the rows a filter left.
func subWorkerPoolText(row *substrate.PoolRow, shown []subWorkerRow) string {
	registered, active, partial := len(shown), 0, false
	for _, w := range shown {
		active += cond(w.State == substrate.WorkerActive, 1, 0)
	}
	var desired *int64
	if row != nil {
		if row.Placement != nil {
			registered, active, partial = row.Placement.Workers.Total, row.Placement.Workers.Active, !row.Placement.Complete
		}
		if row.Kubernetes != nil {
			desired = row.Kubernetes.Desired
		}
	}
	atLeast := cond(partial, "at least ", "")
	reg := atLeast + plural(registered, "worker", "workers") + " registered"
	switch {
	case partial && registered == 0:
		reg = "registrations unknown"
	case desired != nil:
		reg = fmt.Sprintf("%s%d of %d desired workers registered", atLeast, registered, *desired)
	}
	if partial && active == 0 {
		return reg + ", active worker count unknown"
	}
	return fmt.Sprintf("%s, %s%d active", reg, atLeast, active)
}

func subWorkerPoolSlots(row *substrate.PoolRow) string {
	switch {
	case row == nil || row.Placement == nil:
		return ""
	case row.Placement.Complete:
		return fmt.Sprintf("%d of %d actor slots used on active workers", row.Placement.Slots.Used, row.Placement.Slots.Total)
	case row.Placement.Slots.Used > 0:
		return fmt.Sprintf("at least %d actor slots used on active workers", row.Placement.Slots.Used)
	}
	return "actor slot usage unknown"
}

// subWorkerActorsLabel is the assignments cell of a closed row.
func subWorkerActorsLabel(w subWorkerRow, partial bool) string {
	if w.Actors == nil || partial && len(w.Actors) == 0 {
		return "View assigned actors"
	}
	return fmt.Sprintf("Show %s%d assigned actors", cond(partial, "≥", ""), len(w.Actors))
}

func subWorkerNoActors(w subWorkerRow, partial bool) string {
	switch {
	case w.Actors == nil:
		return "Actors were not read, so which actors are on this worker is unknown."
	case len(w.Actors) == 0 && partial:
		return "No assignments found in the actors Radar could read."
	case len(w.Actors) == 0:
		return "No actor is on this worker."
	}
	return ""
}

// ---- A worker's own Pod

// subWorkerPodPool is the pool a worker Pod belongs to, empty for any other
// object.
func (a *App) subWorkerPodPool(d *detailState) string {
	if d.item.Kind != "Pod" || d.item.CRD || d.read.Resource == nil || !a.substrateInstalled() {
		return ""
	}
	return strMap(d.read.Resource, "metadata", "labels")[subWorkerPoolLabel]
}

// subWorkerPodState is the Pod as Kubernetes has it.
func subWorkerPodState(pod map[string]any) string {
	if str(pod, "metadata", "deletionTimestamp") != "" {
		return "Kubernetes Pod terminating"
	}
	for _, x := range list(pod, "status", "conditions") {
		if str(x, "type") == "Ready" {
			switch str(x, "status") {
			case "True":
				return "Kubernetes Pod ready"
			case "False":
				return "Kubernetes Pod not ready"
			}
		}
	}
	return "Kubernetes Pod readiness unreported"
}

type subWorkerPodObj struct {
	read subWorkerRead[subWorkerList]
	due  map[string]time.Time
}

func (r *subWorkerPodObj) worker(namespace, pool, pod string) *subWorkerRow {
	data, ok := r.read.shown()
	if !ok {
		return nil
	}
	for i, w := range data.Workers {
		if w.Namespace == namespace && w.Pool == pool && w.Pod == pod {
			return &data.Workers[i]
		}
	}
	return nil
}

// absent is why there is no worker to show for the Pod.
func (r *subWorkerPodObj) absent() string {
	data, ok := r.read.shown()
	switch {
	case !ok && r.read.err == nil:
		return "Reading Substrate worker state…"
	case !ok:
		if errorCode(r.read.err) != "" {
			t := subTierReading(subTplTier(r.read.err))
			return strings.TrimSpace(t.Detail + " " + t.NextStep)
		}
		return r.read.err.Error()
	case subCoverageInPart(data.Coverage.Workers):
		return subCoverageReason(data.Coverage.Workers, "workers")
	}
	return "No worker registration reported for this Pod"
}

// subWorkerTone is a worker's slot color on the placement cards.
func subWorkerTone(x subWorkerActor) health.Level { return subPlacementLevel(x.State, x.impact()) }
