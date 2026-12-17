package nativeui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

func pgSeconds(s *float64) string {
	switch {
	case s == nil:
		return "—"
	case *s < 1:
		return fmt.Sprintf("%.0f ms", *s*1000)
	case *s < 90:
		return fmt.Sprintf("%.1f s", *s)
	case *s < 5400:
		return fmt.Sprintf("%.0f min", math.Round(*s/60))
	}
	return fmt.Sprintf("%.1f h", *s/3600)
}

// pgAge is pgSeconds in whole seconds, for how long a session has lasted.
func pgAge(s *float64) string {
	if s != nil && *s >= 1 && *s < 90 {
		return fmt.Sprintf("%.0f s", *s)
	}
	return pgSeconds(s)
}

func pgGrouped(v float64) string {
	s := strconv.FormatFloat(v, 'f', 0, 64)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// pgIDAge is a transaction or multixact ID age as a readable count. A
// non-zero age never reads as zero.
func pgIDAge(v float64) string {
	unit := func(d float64, s string) string {
		x := v / d
		if x < 10 {
			return strings.TrimSuffix(fmt.Sprintf("%.1f", x), ".0") + s
		}
		return fmt.Sprintf("%.0f", math.Round(x)) + s
	}
	switch {
	case v < 1e3:
		return fmt.Sprintf("%.0f", v)
	case v < 1e6:
		return unit(1e3, "k")
	case v < 1e9:
		return unit(1e6, " M")
	}
	return unit(1e9, " B")
}

// ---- Instances

// pgPickedInstance is the instance Sessions and Database health read: the one
// chosen, else the primary, else the first, so standbys stay reachable without
// a primary.
func pgPickedInstance(instances []cnpgsvc.CNPGInstanceRuntime, pick string) *cnpgsvc.CNPGInstanceRuntime {
	var primary *cnpgsvc.CNPGInstanceRuntime
	for i := range instances {
		if instances[i].Pod == pick {
			return &instances[i]
		}
		if primary == nil && instances[i].Role == "primary" {
			primary = &instances[i]
		}
	}
	if primary == nil && len(instances) > 0 {
		return &instances[0]
	}
	return primary
}

func pgMetricsMeasured(instances []cnpgsvc.CNPGInstanceRuntime) bool {
	return slices.ContainsFunc(instances, func(i cnpgsvc.CNPGInstanceRuntime) bool {
		m := pgMetricFacts(&i)
		if m == nil {
			return false
		}
		for _, v := range []*float64{m.MaxConnections, m.PostmasterStartTime, m.SessionsTotal, m.WaitingBackends, m.OldestXactSeconds, m.WalBytes, m.WalSegments,
			m.XactCommitTotal, m.XactRollbackTotal, m.BlksHit, m.BlksRead, m.DeadlocksTotal, m.TempBytesTotal, m.LastUpdateTimestamp} {
			if v != nil {
				return true
			}
		}
		return len(m.Databases) > 0 || len(m.Sessions) > 0 || len(m.DatabaseSizes) > 0 || m.ExtensionUpdates != nil || m.Checkpoints != nil
	})
}

// ---- Connections

type pgConnections struct {
	value, limit, detail string
	ratio                *float64 // used of usable; nil while the limit is unknown
	tone                 Tone
}

func pgConnectionTone(ratio float64) Tone {
	switch {
	case ratio >= 0.95:
		return ToneUnhealthy
	case ratio >= 0.8:
		return ToneDegraded
	}
	return ToneNeutral
}

// pgConnectionFigure is the one connections figure Sessions shows.
// pg_stat_activity knows the superuser reserve, so it gives usable headroom;
// the exporter's count stands in when that read is unavailable and says what
// it cannot account for.
func pgConnectionFigure(exec *cnpgsvc.CNPGSessionsResponse, m *cnpgsvc.CNPGInstanceMetricFacts) *pgConnections {
	if exec != nil && exec.CNPGSessionFacts != nil {
		f := exec.CNPGSessionFacts
		usable := f.MaxConnections - f.SuperuserReservedConnections
		ratio := 1.0
		if usable > 0 {
			ratio = float64(f.ClientBackends) / float64(usable)
		}
		return &pgConnections{
			value:  fmt.Sprintf("%d in use", f.ClientBackends),
			limit:  fmt.Sprintf("of %d usable (max_connections %d, %d reserved)", usable, f.MaxConnections, f.SuperuserReservedConnections),
			detail: fmt.Sprintf("Client backends from pg_stat_activity; %d of max_connections %d are reserved for superusers", f.SuperuserReservedConnections, f.MaxConnections),
			ratio:  &ratio, tone: pgConnectionTone(ratio),
		}
	}
	if m == nil || m.SessionsTotal == nil {
		return nil
	}
	out := &pgConnections{value: fmt.Sprintf("%.0f in use", *m.SessionsTotal), limit: "max_connections not reported", detail: "Sessions from the metrics exporter"}
	if m.MaxConnections != nil {
		ratio := 1.0
		if *m.MaxConnections > 0 {
			ratio = *m.SessionsTotal / *m.MaxConnections
		}
		out.limit = fmt.Sprintf("of max_connections %.0f (superuser reserve not read)", *m.MaxConnections)
		out.detail = "Sessions from the metrics exporter; the superuser reserve is read only with exec into the instance"
		out.ratio, out.tone = &ratio, pgConnectionTone(ratio)
	}
	return out
}

// ---- Blocking

type pgWaiter struct {
	session   cnpgsvc.CNPGBackend
	children  []*pgWaiter
	alsoWaits []int // blockers other than the one it is shown under
	cycle     bool  // waits on one of its own ancestors: a deadlock
}

// pgBlockingTree builds blocker to victim trees from pg_blocking_pids. A root
// blocks others and waits on nobody listed; a victim appears under each
// blocker it waits on. Sessions left over after walking from the roots are in
// a cycle PostgreSQL has not resolved yet and become marked roots.
func pgBlockingTree(sessions []cnpgsvc.CNPGBackend) []*pgWaiter {
	listed := map[int]bool{}
	for _, s := range sessions {
		listed[s.PID] = true
	}
	victims := map[int][]cnpgsvc.CNPGBackend{}
	for _, s := range sessions {
		for _, b := range s.BlockedBy {
			if listed[b] {
				victims[b] = append(victims[b], s)
			}
		}
	}
	seen := map[int]bool{}
	var build func(s cnpgsvc.CNPGBackend, parent int, path []int) *pgWaiter
	build = func(s cnpgsvc.CNPGBackend, parent int, path []int) *pgWaiter {
		seen[s.PID] = true
		n := &pgWaiter{session: s}
		for _, b := range s.BlockedBy {
			if len(path) == 0 || b != parent {
				n.alsoWaits = append(n.alsoWaits, b)
			}
		}
		next := append(slices.Clone(path), s.PID)
		for _, v := range victims[s.PID] {
			if slices.Contains(next, v.PID) {
				n.cycle = true
				continue
			}
			n.children = append(n.children, build(v, s.PID, next))
		}
		return n
	}
	waitsOnListed := func(s cnpgsvc.CNPGBackend) bool {
		return slices.ContainsFunc(s.BlockedBy, func(b int) bool { return listed[b] })
	}
	var roots []*pgWaiter
	for _, s := range sessions {
		if !waitsOnListed(s) && len(victims[s.PID]) > 0 {
			roots = append(roots, build(s, 0, nil))
		}
	}
	// Waiting on a backend that is not listed: capped, or ended between reads.
	for _, s := range sessions {
		if !seen[s.PID] && len(s.BlockedBy) > 0 && !waitsOnListed(s) {
			roots = append(roots, build(s, 0, nil))
		}
	}
	for _, s := range sessions {
		if !seen[s.PID] {
			n := build(s, 0, nil)
			n.cycle = true
			roots = append(roots, n)
		}
	}
	return roots
}

// victims is how many sessions wait behind this one, directly or not.
func (n *pgWaiter) victims() int {
	pids := map[int]bool{}
	var walk func(*pgWaiter)
	walk = func(n *pgWaiter) {
		for _, ch := range n.children {
			pids[ch.session.PID] = true
			walk(ch)
		}
	}
	walk(n)
	return len(pids)
}

// ---- Database health

type pgDatabaseRow struct {
	name                                              string
	rollbacks, tempFiles, tempBytes, xidAge, multiAge *float64
	idle                                              bool // commits and rollbacks both reported zero
}

// pgDatabaseRows has a row per database any family names; what a family did
// not report stays nil.
func pgDatabaseRows(m *cnpgsvc.CNPGInstanceMetricFacts) []*pgDatabaseRow {
	rows := map[string]*pgDatabaseRow{}
	row := func(name string) *pgDatabaseRow {
		if rows[name] == nil {
			rows[name] = &pgDatabaseRow{name: name}
		}
		return rows[name]
	}
	for _, d := range m.Databases {
		r := row(d.Database)
		if d.XactCommit != nil && d.XactRollback != nil {
			if n := *d.XactCommit + *d.XactRollback; n > 0 {
				v := *d.XactRollback / n
				r.rollbacks = &v
			} else {
				r.idle = true
			}
		}
		r.tempFiles, r.tempBytes = d.TempFiles, d.TempBytes
	}
	for _, x := range m.XidAge {
		row(x.Database).xidAge = &x.Age
	}
	for _, x := range m.MxidAge {
		row(x.Database).multiAge = &x.Age
	}
	out := make([]*pgDatabaseRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *pgDatabaseRow) int { return cmp.Compare(a.name, b.name) })
	return out
}

type pgCheckpointView struct {
	share         string // "" when too few checkpoints for one to mean anything
	pressure      bool
	restartpoints bool
}

// pgCheckpoints reads one instance's checkpoint counters. Restartpoints are
// counted apart only in pg_stat_checkpointer, and matter on a standby or where
// any were done.
func pgCheckpoints(x *cnpgsvc.CNPGCheckpointCounters, role string) pgCheckpointView {
	v := pgCheckpointView{restartpoints: x.Source == "pg_stat_checkpointer" && (role != "primary" || x.RestartpointsDone != nil && *x.RestartpointsDone > 0)}
	if x.Timed == nil || x.Requested == nil {
		return v
	}
	if total := *x.Timed + *x.Requested; total >= 10 {
		share := *x.Requested / total
		v.share, v.pressure = fmt.Sprintf("%.0f %%", share*100), share > 0.5
	}
	return v
}

// ---- Rates

type pgLatest struct {
	value float64
	at    int64
	stale bool // the series stopped, so this is not a current rate
}

// pgHistoryRecentSteps is how many trailing steps without a point still count
// as the latest reading.
const pgHistoryRecentSteps = 2

// pgHistoryLatest is the newest value of one line of a Prometheus chart, nil
// when history is not from Prometheus or the chart has no point.
func pgHistoryLatest(h *pgHistory, chart, series string) *pgLatest {
	if h == nil || !h.ok() {
		return nil
	}
	i := slices.IndexFunc(h.Charts, func(c pgHistoryChart) bool { return c.ID == chart })
	if i < 0 || h.Charts[i].State != "ok" {
		return nil
	}
	end := parseTime(orDefault(h.End, h.SampledAt))
	step := float64(cond(h.StepSeconds > 0, h.StepSeconds, 60))
	for _, s := range h.Charts[i].Series {
		if s.Labels[h.Charts[i].SeriesBy] != series {
			continue
		}
		for j := len(s.DataPoints) - 1; j >= 0; j-- {
			pt := s.DataPoints[j]
			if pt.Value != nil {
				return &pgLatest{value: *pt.Value, at: pt.Timestamp, stale: !end.IsZero() && float64(end.Unix()-pt.Timestamp) > pgHistoryRecentSteps*step}
			}
		}
	}
	return nil
}

type pgRates struct {
	source             string // prometheus, sampled or none
	commits, rollbacks string
	at                 int64 // the Prometheus point shown, or the last one when it is no longer recent
}

// pgTransactionRates: a current Prometheus rate wins, else this page's own
// sampling when it can sample; a Prometheus series that stopped is reported as
// such, never as current.
func pgTransactionRates(commits, rollbacks *pgLatest, canSample bool, sampledCommits, sampledRollbacks *float64, cannot string) pgRates {
	fresh, last := int64(0), int64(0)
	for _, l := range []*pgLatest{commits, rollbacks} {
		if l == nil {
			continue
		}
		last = max(last, l.at)
		if !l.stale && (fresh == 0 || l.at < fresh) {
			fresh = l.at
		}
	}
	switch {
	case fresh != 0:
		text := func(l *pgLatest) string {
			if l == nil || l.stale {
				return "—"
			}
			return fmt.Sprintf("%.1f", l.value)
		}
		return pgRates{"prometheus", text(commits), text(rollbacks), fresh}
	case canSample:
		text := func(v *float64) string {
			if v == nil {
				return "collecting…"
			}
			return fmt.Sprintf("%.1f", *v)
		}
		return pgRates{source: "sampled", commits: text(sampledCommits), rollbacks: text(sampledRollbacks)}
	case last != 0:
		return pgRates{"none", "no recent sample", "no recent sample", last}
	}
	return pgRates{source: "none", commits: cannot, rollbacks: cannot}
}

// ---- Samples taken while the page is open

const pgSampleLimit = 720

// pgPodSessions are one instance's sessions at one sample. Totals and lock
// waits come from separate exporter queries: each is kept when its own query
// answered.
type pgPodSessions struct {
	byState        map[string]float64
	total, waiting *float64
}

// pgSample is one reading of the instance managers, for trends without
// Prometheus.
type pgSample struct {
	at int64 // unix seconds
	// source is the Pod the primary's counters came from. Counters are per
	// instance, so a rate is never taken across a change of source.
	source string
	// metricsAt is when the exporter generated the values: its own timestamp
	// when it publishes one, else when Radar fetched them (approximate).
	metricsAt   float64
	approximate bool
	lag         map[string]*float64
	counters    map[string]*float64
	walBytes    *float64
	databases   map[string]float64
	pods        map[string]pgPodSessions
}

func pgSampleOf(rt *cnpgsvc.CNPGClusterRuntimeResponse) pgSample {
	s := pgSample{at: parseTime(rt.SampledAt).Unix(), lag: map[string]*float64{}, counters: map[string]*float64{}, pods: map[string]pgPodSessions{}}
	if parseTime(rt.SampledAt).IsZero() {
		s.at = time.Now().Unix()
	}
	for i := range rt.Instances {
		inst := &rt.Instances[i]
		if m := pgMetricFacts(inst); m != nil && (m.SessionsTotal != nil || m.WaitingBackends != nil) {
			x := pgPodSessions{total: m.SessionsTotal, waiting: m.WaitingBackends}
			if m.SessionsTotal != nil {
				x.byState = m.SessionsByState
				if x.byState == nil {
					x.byState = map[string]float64{}
				}
			}
			s.pods[inst.Pod] = x
		}
	}
	primary := cnpgPrimaryOf(rt)
	if primary == nil {
		return s
	}
	if f := primary.Status.CNPGInstanceStatusFacts; f != nil {
		for _, r := range f.Replication {
			s.lag[r.ApplicationName] = r.ReplayLag
		}
	}
	m := pgMetricFacts(primary)
	if m == nil {
		return s
	}
	s.source = primary.Pod + "/" + string(primary.PodUID)
	if m.LastUpdateTimestamp != nil {
		s.metricsAt = *m.LastUpdateTimestamp
	} else {
		s.approximate = true
		if at := parseTime(primary.Metrics.CapturedAt); !at.IsZero() {
			s.metricsAt = float64(at.UnixMilli()) / 1000
		}
	}
	s.walBytes = m.WalBytes
	s.counters = map[string]*float64{"commits": m.XactCommitTotal, "rollbacks": m.XactRollbackTotal, "blksHit": m.BlksHit, "blksRead": m.BlksRead,
		"deadlocks": m.DeadlocksTotal, "tempBytes": m.TempBytesTotal}
	if x := m.Archiver; x != nil {
		s.counters["archived"], s.counters["failed"] = x.ArchivedCount, x.FailedCount
	}
	if x := m.Checkpoints; x != nil {
		s.counters["timed"], s.counters["requested"] = x.Timed, x.Requested
	}
	if m.DatabaseSizes != nil {
		s.databases = map[string]float64{}
		for _, d := range m.DatabaseSizes {
			s.databases[d.Database] = d.Bytes
		}
	}
	return s
}

// pgGenerations walks consecutive exporter generations of the same source.
// Samples that share a generation are one reading (the exporter and Radar
// both cache), so only the first counts; a change of source is a gap, never a
// delta.
func pgGenerations(samples []pgSample, keys []string, value func(prev, s *pgSample, seconds float64) *float64) []promPoint {
	var out []promPoint
	var prev *pgSample
	for i := range samples {
		s := &samples[i]
		missing := s.metricsAt == 0 || s.source == ""
		for _, k := range keys {
			missing = missing || s.counters[k] == nil
		}
		switch {
		case missing:
			out = append(out, promPoint{Timestamp: s.at})
			continue
		case prev != nil && prev.source != s.source:
			out = append(out, promPoint{Timestamp: s.at})
		case prev != nil && prev.metricsAt == s.metricsAt:
			continue
		case prev != nil:
			pt := promPoint{Timestamp: s.at}
			if dt := s.metricsAt - prev.metricsAt; dt > 0 {
				pt.Value = value(prev, s, dt)
			}
			out = append(out, pt)
		}
		prev = s
	}
	return out
}

// pgRate is a counter as a rate between generations; a decrease is a reset
// and leaves a gap.
func pgRate(samples []pgSample, key string, per float64) []promPoint {
	return pgGenerations(samples, []string{key}, func(prev, s *pgSample, seconds float64) *float64 {
		d := *s.counters[key] - *prev.counters[key]
		if d < 0 {
			return nil
		}
		d = d / seconds * per
		return &d
	})
}

// pgCacheHit is the hit ratio of the blocks read between generations; no
// reads leaves a gap, not 100 %.
func pgCacheHit(samples []pgSample) []promPoint {
	return pgGenerations(samples, []string{"blksHit", "blksRead"}, func(prev, s *pgSample, _ float64) *float64 {
		hit := *s.counters["blksHit"] - *prev.counters["blksHit"]
		read := *s.counters["blksRead"] - *prev.counters["blksRead"]
		if hit < 0 || read < 0 || hit+read <= 0 {
			return nil
		}
		v := hit / (hit + read) * 100
		return &v
	})
}

// pgLatestRate is nil until two generations of one source were seen.
func pgLatestRate(samples []pgSample, key string) *float64 {
	pts := pgRate(samples, key, 1)
	if len(pts) == 0 {
		return nil
	}
	return pts[len(pts)-1].Value
}

func pgGauge(samples []pgSample, pick func(*pgSample) *float64) []promPoint {
	out := make([]promPoint, len(samples))
	for i := range samples {
		out[i] = promPoint{Timestamp: samples[i].at, Value: pick(&samples[i])}
	}
	return out
}

var pgStateGroups = []string{"active", "idle", "idle in transaction", "other"}

func pgStateGroup(state string) string {
	switch {
	case state == "active" || state == "idle":
		return state
	case strings.HasPrefix(state, "idle in transaction"):
		return "idle in transaction"
	}
	return "other"
}

// pgChartedDatabases are the databases seen, largest first, and the ones
// drawn: the five largest unless some were picked.
func pgChartedDatabases(samples []pgSample, picked []string, every bool) (all, shown []string) {
	var latest map[string]float64
	seen := map[string]bool{}
	for _, s := range samples {
		if s.databases != nil {
			latest = s.databases
		}
		for d := range s.databases {
			if !seen[d] {
				seen[d] = true
				all = append(all, d)
			}
		}
	}
	size := func(d string) float64 {
		if v, ok := latest[d]; ok {
			return v
		}
		return -1
	}
	slices.SortFunc(all, func(a, b string) int { return cmp.Or(cmp.Compare(size(b), size(a)), cmp.Compare(a, b)) })
	if every {
		return all, all
	}
	for _, d := range all {
		if slices.Contains(picked, d) {
			shown = append(shown, d)
		}
	}
	if len(picked) > 0 {
		return all, shown
	}
	return all, all[:min(5, len(all))]
}

// ---- Gaps

type pgGap struct {
	start, end float64
	label      string
}

func pgPresent(lines []chartLine) (present map[int64]bool, at []int64) {
	present, seen := map[int64]bool{}, map[int64]bool{}
	for _, l := range lines {
		for _, p := range l.points {
			if !seen[p.Timestamp] {
				seen[p.Timestamp] = true
				at = append(at, p.Timestamp)
			}
			if p.Value != nil {
				present[p.Timestamp] = true
			}
		}
	}
	slices.Sort(at)
	return present, at
}

// pgHistoryGaps are the steps where no line has a sample. A run that starts
// the window is before the series existed or beyond retention; any other is a
// missed scrape or an instance that was down.
func pgHistoryGaps(lines []chartLine, start, end, step int64) []pgGap {
	if step <= 0 || end <= start {
		return nil
	}
	present, _ := pgPresent(lines)
	var out []pgGap
	run, prev := int64(-1), start
	flush := func() {
		if run < 0 {
			return
		}
		label := "No sample recorded (instance down, restarting or not scraped)"
		if run == start {
			label = "No sample: before this series existed or beyond Prometheus retention"
		}
		half := float64(step) / 2
		out = append(out, pgGap{max(float64(start), float64(run)-half), min(float64(end), float64(prev)+half), label})
		run = -1
	}
	for t := start; t <= end; t += step {
		if present[t] {
			flush()
		} else if run < 0 {
			run = t
		}
		prev = t
	}
	flush()
	return out
}

// pgSampleGaps run between the samples around each stretch where no line has
// a value.
func pgSampleGaps(lines []chartLine) []pgGap {
	present, at := pgPresent(lines)
	var out []pgGap
	for i := 0; i < len(at); i++ {
		if present[at[i]] {
			continue
		}
		j := i
		for j+1 < len(at) && !present[at[j+1]] {
			j++
		}
		out = append(out, pgGap{float64(at[max(0, i-1)]), float64(at[min(len(at)-1, j+1)]), "No sample: the source did not answer"})
		i = j
	}
	return out
}

// pgUncharted are the instances a per-instance chart should have a line for
// but does not: a stopped standby would otherwise vanish from the very chart
// about it and leave the others reading calm.
func pgUncharted(expected, charted []string) []string {
	var out []string
	for _, p := range expected {
		if !slices.Contains(charted, p) {
			out = append(out, p)
		}
	}
	return out
}

func pgSpan(seconds float64) string {
	switch {
	case seconds < 90:
		return fmt.Sprintf("%.0f s", seconds)
	case seconds < 5400:
		return fmt.Sprintf("%.0f min", math.Round(seconds/60))
	}
	return fmt.Sprintf("%.1f h", seconds/3600)
}
