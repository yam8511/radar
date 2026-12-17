package nativeui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// What the Overview says at a glance, and the pools' table
// (web/src/components/substrate/SubstrateOverview.tsx).

// subFact is one reading. A value Radar did not read says so, never 0.
type subFact struct {
	label, value string
	level        health.Level
	// lower: the count covers only part of what exists.
	lower bool
	tip   string
}

func (f subFact) text() string { return cond(f.lower, "≥", "") + f.value }

func (f subFact) hint() string {
	if f.lower {
		return strings.TrimSpace("At least: some of it could not be read. " + f.tip)
	}
	return f.tip
}

func subCount(n int) string { return groupedInt(n) }

// subAreaLevel is a fact's tone where Needs attention has rows about its kind:
// the worst of theirs, so a condition reads one tone in its row and in the
// fact.
func subAreaLevel(w *substrateWorkspace, area string, base health.Level) health.Level {
	worst, ok := subWorstLevel(subRows(w, func(r substrate.Attention) bool {
		return r.Severity != substrate.SeverityInfo && subAttentionArea(r.Rule) == area
	}))
	if !ok {
		return base
	}
	return subWorseLevel(base, worst)
}

func subRows(w *substrateWorkspace, keep func(substrate.Attention) bool) []substrate.Attention {
	var out []substrate.Attention
	for _, r := range w.NeedsAttention {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

func subRowOf(w *substrateWorkspace, rule string) *substrate.Attention {
	for i := range w.NeedsAttention {
		if w.NeedsAttention[i].Rule == rule {
			return &w.NeedsAttention[i]
		}
	}
	return nil
}

type subFleet struct {
	pools, workers, slots, actors, templates subFact
}

// subNotes joins the parts that are not empty.
func subNotes(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

func subNote(n int, text string) string { return cond(n > 0, fmt.Sprintf("%d %s", n, text), "") }

func subFleetFacts(w *substrateWorkspace) subFleet {
	var out subFleet
	cov := w.Coverage.SnapshotCoverage
	if cov == nil {
		cov = &substrateapi.SnapshotCoverage{}
	}
	poolsPartial := coverageIncomplete(w.Coverage.Pools.State)
	poolsWhy := "WorkerPools: " + coverageLabel(&w.Coverage.Pools)
	away := func(label string) subFact {
		return subFact{label: label, value: cond(subConnected(w.APITier), "unknown", "Not connected"), level: health.LevelUnknown, tip: subNotConnectedTip}
	}

	out.pools = subFact{label: "Worker pools", value: "unknown", level: health.LevelUnknown, tip: poolsWhy}
	if k := w.Summary.Pools; k != nil {
		notes := subNotes(subNote(k.Short, "short of workers"), subNote(k.Full, "full"), subNote(k.NoRoom, "with no room for an actor"))
		base := health.LevelNeutral
		switch {
		case notes != "":
			base = health.LevelDegraded
		case k.Total > 0:
			base = health.LevelHealthy
		case poolsPartial:
			base = health.LevelUnknown
		}
		out.pools.value = subNotes(subCount(k.Total)+" "+pluralWordN(k.Total, "pool", "pools"), notes)
		if poolsPartial && k.Total == 0 {
			out.pools.value = "Pool count unknown"
		}
		out.pools.level, out.pools.lower = subAreaLevel(w, subPools, base), poolsPartial && k.Total > 0
		if !poolsPartial {
			out.pools.tip = ""
		}
	}

	if k := w.Summary.Workers; k != nil {
		partial := subCoverageInPart(&cov.Workers)
		least := cond(partial, "≥", "")
		active := least + subCount(k.Active) + " active"
		if partial && k.Active == 0 {
			active = "Active worker count unknown"
		}
		base := health.LevelNeutral
		switch {
		case k.Unavailable > 0:
			base = sandboxAlert
		case partial:
			base = health.LevelUnknown
		case k.Total > 0:
			base = health.LevelHealthy
		}
		note := func(n int, text string) string { return cond(n > 0, least+subNote(n, text), "") }
		out.workers = subFact{label: "Workers", value: subNotes(active, note(k.Draining, "draining"), note(k.Unavailable, "unavailable")), level: subAreaLevel(w, subWorkers, base)}
	} else {
		out.workers = subPodsFact(w, poolsPartial)
	}

	out.slots = away("Actor slots")
	if s := w.Summary.Slots; s != nil {
		out.slots = subSlotsFact(w, subCoverageInPart(&cov.Workers))
	}

	out.actors = away("Actors")
	if k := w.Summary.Actors; k != nil {
		partial := subCoverageInPart(&cov.Actors)
		f := subFact{label: "Actors", value: subCount(k.Total) + " total", level: health.LevelNeutral, lower: partial && k.Total > 0}
		if k.Crashed > 0 {
			f.value += ", " + subCount(k.Crashed) + " crashed"
		}
		switch {
		case partial && k.Total == 0:
			f.value, f.level = "Actor count unknown", health.LevelUnknown
		case k.Crashed > 0:
			f.level = health.LevelUnhealthy
		case k.Total > 0:
			f.level = health.LevelHealthy
		}
		out.actors = f
	}

	out.templates = away("Templates")
	if k := w.Summary.Templates; k != nil {
		partial := subCoverageInPart(&cov.Templates)
		noPool := 0
		if k.NoMatchingPool != nil {
			noPool = *k.NoMatchingPool
		}
		f := subFact{label: "Templates", lower: partial && k.Total > 0,
			value: subNotes(subCount(k.Total)+" "+pluralWordN(k.Total, "template", "templates"), subNote(k.GoldenFailed, "golden snapshot failed"), subNote(noPool, "with no pool"))}
		if k.GoldenFailed > 0 {
			f.tip = "Golden snapshot: " + subTerms["golden"]
		}
		base := health.LevelNeutral
		switch {
		case noPool > 0:
			base = sandboxAlert
		case k.GoldenFailed > 0:
			base = health.LevelDegraded
		case k.Total > 0:
			base = health.LevelHealthy
		}
		f.level = subAreaLevel(w, subTemplates, base)
		if partial && k.Total == 0 {
			f.value, f.level = "Template count unknown", health.LevelUnknown
		}
		out.templates = f
	}
	return out
}

// subPodsFact: without the API, the worker Pods Kubernetes calls ready stand
// in, said as Pods.
func subPodsFact(w *substrateWorkspace, poolsPartial bool) subFact {
	pools, readable, ready, desired := 0, 0, int64(0), int64(0)
	known := true
	for _, r := range w.Pools {
		k := r.Kubernetes
		if k == nil {
			continue
		}
		pools++
		if n, ok := k.ReadyWorkers(); ok {
			readable, ready = readable+1, ready+n
		}
		if k.Desired == nil {
			known = false
		} else {
			desired += *k.Desired
		}
	}
	partial := poolsPartial || readable < pools
	f := subFact{label: "Worker Pods", level: health.LevelNeutral, lower: partial && ready > 0,
		value: subCount(int(ready)) + " Pods ready" + cond(known, " of "+subCount(int(desired))+" desired", ""),
		tip:   "Ready worker Pods, from Kubernetes. Whether Substrate places actors on them needs its API."}
	switch {
	case readable == 0 || partial:
		f.level = health.LevelUnknown
	case known && ready < desired:
		f.level = health.LevelDegraded
	}
	if readable == 0 || partial && ready == 0 {
		f.value = "Worker Pod readiness unknown"
	}
	return f
}

// subSlotsFact does not count free slots out as room: Substrate's per-worker
// actor cap usually far exceeds what the workers' CPU and memory hold. Pools
// whose workers lack the CPU or memory for another actor are named.
func subSlotsFact(w *substrateWorkspace, partial bool) subFact {
	s := w.Summary.Slots
	f := subFact{label: "Actor slots", level: health.LevelUnknown}
	if partial {
		f.value = "Actor slot capacity unknown"
		if s.Total > 0 {
			f.value = cond(s.Used > 0, "≥"+subCount(int(s.Used))+" actor slots used", "Slot usage unknown") + " · ≥" + subCount(int(s.Total)) + " actor slots"
		}
		return f
	}
	f.value = subCount(int(s.Used)) + " of " + subCount(int(s.Total)) + " actor slots used"
	f.tip, f.level = "Over active workers, the only ones Substrate places actors on.", health.LevelDegraded
	free := s.Total - s.Used
	if free <= 0 {
		return f
	}
	var blocked []string
	var blockedFree int64
	lacking := ""
	for _, x := range w.Summary.FreeSlots {
		if x.Lacking == "" {
			continue
		}
		if what := subLacking(x.Lacking); lacking == "" || lacking == what {
			lacking = what
		} else {
			lacking = "CPU or memory"
		}
		blocked, blockedFree = append(blocked, x.Pool.Name), blockedFree+x.Free
	}
	f.tip += " Slots count actors only: placement also books each actor’s CPU and memory."
	if blockedFree == 0 || blockedFree < free {
		f.level = health.LevelHealthy
	}
	if blockedFree > 0 {
		who := fmt.Sprintf("%d pools’ workers have", len(blocked))
		if len(blocked) == 1 {
			who = blocked[0] + "’s workers have"
		}
		f.value += " · " + who + " no " + lacking + " left for an actor"
	}
	return f
}

func subRounded(v float64) string {
	if v < 10 {
		return trimFloat(v)
	}
	return fmt.Sprintf("%.0f", math.Round(v))
}

// subServiceMeasured says whether Prometheus gave any Substrate reading.
func subServiceMeasured(s *substrate.ServiceSummary) bool {
	return s.Read && (s.SlowestResume != nil || s.Crashes != nil || s.NodesOverdue > 0 || s.MostFailedResumes != nil)
}

// subDeliveryFacts are Prometheus' resume latency and failures, and crashes.
// Two rules keep them honest beside the inventory: a value Prometheus didn't
// give is unknown, never a calm "none"; and where Substrate's API holds a
// definite problem, that sets the tone whatever Prometheus counted.
func subDeliveryFacts(w *substrateWorkspace) []subFact {
	s := &w.Service
	window := cmp.Or(s.Window, "1h")
	crashed := 0
	if w.Summary.Actors != nil {
		crashed = w.Summary.Actors.Crashed
	}
	if !subServiceMeasured(s) {
		f := subFact{label: "Delivery (" + window + ")", value: "Unavailable · no Substrate series", level: health.LevelUnknown,
			tip: cmp.Or(s.Why, "Prometheus holds no Agent Substrate series, so resume latency, failed resumes and crash rates are unknown.")}
		if s.Collecting {
			f.value, f.tip = "being collected from Prometheus", s.Why
		}
		return []subFact{f}
	}
	var parts []string
	failed := s.MostFailedResumes != nil && s.MostFailedResumes.Value > 0
	if x := s.SlowestResume; x != nil {
		parts = append(parts, "slowest p95 "+subRounded(x.Value)+"s on "+x.Pool.Name)
	}
	if failed {
		parts = append(parts, subRounded(s.MostFailedResumes.Value)+"% failed on "+s.MostFailedResumes.Pool.Name)
	}
	resumes := subFact{label: "Resumes (" + window + ")", value: cmp.Or(strings.Join(parts, ", "), "unknown"),
		level: cond(failed, health.LevelDegraded, health.LevelHealthy), lower: len(parts) > 0 && s.PoolsUnknown > 0,
		tip: "From Substrate’s Prometheus metrics, over resumes placed on a pool. A resume that fails before placement names no pool and is not counted."}
	if len(parts) == 0 {
		resumes.level = health.LevelUnknown
	}

	n, known := 0, s.Crashes != nil
	if known {
		n = int(math.Round(*s.Crashes))
	}
	partialZero := known && n == 0 && s.PoolsUnknown > 0
	crashes := subFact{label: "Crashes (" + window + ")", value: "unknown", level: health.LevelUnknown, lower: n > 0 && s.PoolsUnknown > 0}
	if known && !partialZero {
		crashes.value, crashes.level = subCount(n), health.LevelHealthy
	}
	if !partialZero && (n > 0 || crashed > 0) {
		crashes.level = health.LevelUnhealthy
	}
	if crashed > 0 && n == 0 {
		crashes.tip = fmt.Sprintf("Prometheus counts %s crashes in the last %s; Substrate’s API lists %s now.", cond(known, "0", "no"), window, plural(crashed, "crashed actor", "crashed actors"))
	}
	return []subFact{resumes, crashes}
}

// subUploads is the snapshot uploads' reading, from Substrate's actors where
// they say something, else from the nodes' own metrics. source is where it
// came from; row is the finding its link opens.
func subUploads(w *substrateWorkspace) (f subFact, source string, row *substrate.Attention) {
	s := &w.Service
	inPart := w.Coverage.SnapshotCoverage == nil || subCoverageInPart(&w.Coverage.SnapshotCoverage.Actors)
	worst := func(base health.Level) health.Level {
		l, ok := subWorstLevel(subRows(w, func(r substrate.Attention) bool {
			return r.Rule == substrate.RuleUploadOverdue || r.Rule == substrate.RuleNodeUploadsOverdue
		}))
		return cond(ok, l, base)
	}
	unstored := 0
	for _, r := range w.NeedsAttention {
		if r.Rule == substrate.RuleUploadOverdue {
			unstored += r.Count
		}
	}
	f = subFact{label: "Uploads"}
	row = subRowOf(w, substrate.RuleUploadOverdue)
	switch {
	case unstored > 0:
		f.value, f.level = subCount(unstored)+" "+pluralWordN(unstored, "snapshot", "snapshots")+" not stored yet", worst(health.LevelDegraded)
		source = "From suspended actor snapshots in Substrate"
		if s.NodesOverdue > 0 {
			source = "Substrate actor snapshots · atelet metrics show overdue uploads on " + plural(s.NodesOverdue, "node", "nodes")
		}
	case s.Read && s.NodesOverdue > 0:
		f.value, f.level = "overdue on "+plural(s.NodesOverdue, "node", "nodes"), worst(sandboxAlert)
		source = "atelet’s own count of snapshot uploads past their deadline."
	default:
		f.value, f.level = "Unknown", health.LevelUnknown
		i := slices.IndexFunc(w.Checks, func(k substrate.Check) bool { return k.Rule == substrate.RuleUploadOverdue })
		source = "Latest suspended snapshots from Substrate"
		if i >= 0 {
			source = cmp.Or(w.Checks[i].Why, source)
			if w.Checks[i].Ran && !inPart {
				f.value, f.level = "No overdue uploads found", health.LevelHealthy
			}
		}
	}
	f.lower = inPart && row != nil
	return f, source, row
}

// subActorsSource says where the actors' count comes from, and how many of its
// crashes are failed golden builds, which Needs attention lists by template.
func subActorsSource(w *substrateWorkspace) string {
	const source = "Reported phases from Substrate"
	cov := w.Coverage.SnapshotCoverage
	if w.Summary.Actors == nil || cov == nil || subCoverageInPart(&cov.Templates) || subRowOf(w, substrate.RuleGoldenFailed) == nil {
		return source
	}
	extra := w.Summary.Actors.Crashed
	if r := subRowOf(w, substrate.RuleCrashedActors); r != nil {
		extra -= r.Count
	}
	if extra <= 0 {
		return source
	}
	return fmt.Sprintf("%s · %d failed golden %s tracked under Templates", source, extra, pluralWordN(extra, "build is", "builds are"))
}

// --- What was checked

type subCheckList struct {
	title string
	items []string
}

// subChecks is what the checks covered: those that ran, those that could not
// and why, and what no check reads, so an empty list never reads as "healthy".
func subChecks(w *substrateWorkspace) (summary string, ran int, lists []subCheckList) {
	var did, running, skipped []string
	why := "their inputs are still being collected"
	for _, k := range w.Checks {
		switch {
		case k.Ran:
			did = append(did, k.Label)
		case k.Collecting:
			if len(running) == 0 {
				why = cmp.Or(k.Why, why)
			}
			running = append(running, k.Label)
		default:
			skipped = append(skipped, k.Label+": "+cmp.Or(k.Why, "its inputs were not read"))
		}
	}
	var counts []string
	if len(running) > 0 {
		counts = append(counts, fmt.Sprintf("%d still running", len(running)))
	}
	if len(skipped) > 0 {
		counts = append(counts, fmt.Sprintf("%d could not", len(skipped)))
	}
	for _, l := range []subCheckList{{"Checks that ran", did}, {"Still running: " + why, running}, {"Not checked on this read", skipped}, {"Not assessed by any check", w.NotAssessed}} {
		if len(l.items) > 0 {
			lists = append(lists, l)
		}
	}
	return subNotes(fmt.Sprintf("%d of %d checks ran", len(did), len(w.Checks)), strings.Join(counts, ", ")), len(did), lists
}

// --- Atespaces

// subAtespaceCount is one atespace's count of a kind: a lower bound when only
// part was read, and no number when none was.
func subAtespaceCount(read string, n *int, noun string) (text, tip string, known bool) {
	switch {
	case read == "denied":
		return "No access", "Substrate denied reading this atespace’s " + noun + ".", false
	case read == "partial" && n != nil && *n == 0:
		return "Unknown", "Radar found no " + noun + " in the part of this atespace it could read.", false
	case read == "unread" || n == nil:
		return "not read", "Radar didn’t read this atespace’s " + noun + ": the read’s budget ran out first, or the connection’s atespaces don’t name it.", false
	case read == "partial":
		return "≥" + subCount(*n), "At least: Radar read only part of this atespace’s " + noun, true
	}
	return subCount(*n), "", true
}

func subAtespaces(w *substrateWorkspace) []substrateAtespace {
	crashed := func(x substrateAtespace) int {
		if x.Actors == nil {
			return 0
		}
		return x.Actors.ByState[substrate.StateCrashed]
	}
	out := slices.Clone(w.Atespaces)
	slices.SortFunc(out, func(x, y substrateAtespace) int {
		return cmp.Or(cmp.Compare(crashed(y), crashed(x)), cmp.Compare(x.Name, y.Name))
	})
	return out
}

// --- Pools

const (
	subPoolsAll = iota
	subPoolsAttention
	subPoolsFree
)

// subPoolKept says a filter keeps a pool. A pool that needs attention is not
// offered as room, free slots or not.
func subPoolKept(w *substrateWorkspace, r *substrate.PoolRow, filter int) bool {
	finding := subPoolFinding(w, r.Namespace, r.Name)
	switch filter {
	case subPoolsAttention:
		return finding != nil
	case subPoolsFree:
		return finding == nil && r.Capacity == substrate.CapacityFree
	}
	return true
}

// subPoolRows are the pools a search and a filter keep, worst first, with the
// count under each filter.
func subPoolRows(w *substrateWorkspace, query string, filter int) (rows []substrate.PoolRow, counts [3]int) {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, r := range w.Pools {
		if !strings.Contains(strings.ToLower(r.Namespace+"/"+r.Name), query) {
			continue
		}
		for i := range counts {
			if subPoolKept(w, &r, i) {
				counts[i]++
				if i == filter {
					rows = append(rows, r)
				}
			}
		}
	}
	rank := func(r substrate.PoolRow) int {
		switch subPoolReading(&r, subPoolFinding(w, r.Namespace, r.Name)).Level {
		case health.LevelUnhealthy:
			return 0
		case sandboxAlert:
			return 1
		case health.LevelDegraded:
			return 2
		case health.LevelHealthy:
			return 4
		}
		return 3
	}
	slices.SortStableFunc(rows, func(x, y substrate.PoolRow) int {
		return cmp.Or(cmp.Compare(rank(x), rank(y)), cmp.Compare(x.Namespace+"/"+x.Name, y.Namespace+"/"+y.Name))
	})
	return rows, counts
}

// subPoolsPartial says the pools' counts are lower bounds.
func subPoolsPartial(w *substrateWorkspace) bool {
	return coverageIncomplete(w.Coverage.Pools.State) || w.Coverage.SnapshotCoverage == nil || subCoverageInPart(&w.Coverage.SnapshotCoverage.Workers)
}

// subPoolWorkers is how many of a pool's workers take actors; sub is the rest.
func subPoolWorkers(r *substrate.PoolRow) (text, sub string, known bool) {
	x := r.Placement
	if x == nil || !x.Complete && x.Workers.Active == 0 {
		return "Unknown", "", false
	}
	text = fmt.Sprintf("%s%d active", cond(x.Complete, "", "≥"), x.Workers.Active)
	if r.Kubernetes != nil && r.Kubernetes.Desired != nil {
		text += fmt.Sprintf(" of %d", *r.Kubernetes.Desired)
	}
	return text, subNotes(subNote(x.Workers.Draining, "draining"), subNote(x.Workers.Unavailable, "unavailable")), true
}

// subSlotsOffActive is how many of a pool's actors sit on workers that take no
// new ones.
func subSlotsOffActive(r *substrate.PoolRow, actorsPartial bool) int {
	x := r.Placement
	if actorsPartial || x == nil || !x.Complete || r.Actors == nil || x.Workers.Draining+x.Workers.Unavailable == 0 {
		return 0
	}
	return *r.Actors - int(x.Slots.Used)
}

// subPoolSlotCell is a pool's actor slots on active workers.
func subPoolSlotCell(r *substrate.PoolRow, connected, actorsPartial bool) (text, sub, tip string, known bool) {
	x := r.Placement
	if x == nil {
		return cond(connected, "Unknown", "Not connected"), "", subNotConnectedTip, false
	}
	s := x.Slots
	if s.Total == 0 {
		if !x.Complete {
			return "Unknown", "", "", false
		}
		return "0 slots", "", "No active worker of this pool has an actor slot, so Substrate places no actors here.", true
	}
	if x.Complete {
		text = fmt.Sprintf("%d of %d used", s.Used, s.Total)
	} else {
		text = cond(s.Used == 0, "Usage unknown", fmt.Sprintf("≥%d used", s.Used)) + fmt.Sprintf(" · ≥%d slots", s.Total)
	}
	if n := subSlotsOffActive(r, actorsPartial); n > 0 {
		sub = fmt.Sprintf("+%d on non-active workers", n)
	}
	return text, sub, "", true
}

// subPoolReady is what the WorkerPool's controller and its Pods say.
func subPoolReady(k *substrate.Pool) (text, sub string) {
	if k == nil {
		return "", ""
	}
	text = "Ready replicas unreported"
	if k.ReportedReady != nil {
		text = fmt.Sprintf("%d ready · controller", *k.ReportedReady)
	}
	if x := k.Pods; x != nil {
		sub = "0 Pods observed"
		if x.Created > 0 {
			sub = fmt.Sprintf("%d of %d observed %s ready", x.Ready, x.Created, pluralWordN(int(x.Created), "Pod", "Pods"))
		}
	}
	return text, sub
}

// subPoolWhy is the line under a pool's reading: Kubernetes' own verdict where
// it explains a problem, else the finding's first sentence.
func subPoolWhy(r *substrate.PoolRow, finding *substrate.Attention) string {
	if k := r.Kubernetes; k != nil && k.HealthDetail != "" {
		return cond(k.HealthReason == "Provisioning stalled", "No Deployment reported", k.HealthDetail)
	}
	if finding != nil && r.Capacity != substrate.CapacityShort {
		first, _, _ := strings.Cut(finding.Reading, ". ")
		return first
	}
	return ""
}
