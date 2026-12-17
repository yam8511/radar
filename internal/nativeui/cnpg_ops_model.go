package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// What became of a requested operation, judged by what the cluster reports
// since (web/src/components/cnpg/operations/model.ts). A good answer to the
// write only means it was accepted; the operator acts on it later. Evidence
// that cannot be read is "cannot be followed", never "stalled".

type pgOpState string

const (
	pgOpRequested    pgOpState = "requested"
	pgOpObserved     pgOpState = "observed"
	pgOpProgressing  pgOpState = "progressing"
	pgOpCompleted    pgOpState = "completed"
	pgOpFailed       pgOpState = "failed"
	pgOpStalled      pgOpState = "stalled"
	pgOpSuperseded   pgOpState = "superseded"
	pgOpUnobservable pgOpState = "unobservable"
)

const (
	// pgOpStall: no progress for this long, while it can be observed, is a stall.
	pgOpStall = 10 * time.Minute
	// pgOpGiveUp: an operation Radar cannot observe is followed this long.
	pgOpGiveUp = 15 * time.Minute
	// pgOpFirstRead: until then, sources not read again yet are only awaited.
	pgOpFirstRead = 20 * time.Second

	pgOpHealthy = "Cluster in healthy state"
)

var pgOpStateText = map[pgOpState]string{
	pgOpRequested: "requested", pgOpObserved: "observed by the operator", pgOpProgressing: "in progress",
	pgOpCompleted: "completed", pgOpFailed: "failed", pgOpStalled: "stalled",
	pgOpSuperseded: "superseded", pgOpUnobservable: "cannot be followed",
}

var pgOpStateTone = map[pgOpState]Tone{
	pgOpRequested: ToneNeutral, pgOpObserved: ToneNeutral, pgOpProgressing: ToneNeutral,
	pgOpCompleted: ToneHealthy, pgOpFailed: ToneUnhealthy, pgOpStalled: ToneDegraded,
	pgOpSuperseded: ToneNeutral, pgOpUnobservable: ToneNeutral,
}

// pgOpMark is whether something was seen done: unknown is neither.
type pgOpMark int

const (
	pgOpNo pgOpMark = iota
	pgOpYes
	pgOpDark
)

func pgOpMarkOf(b bool) pgOpMark { return cond(b, pgOpYes, pgOpNo) }

type pgOpStep struct {
	label string
	done  pgOpMark
}

type pgOpBaseline struct {
	primary   string
	instances []string
	podUIDs   map[string]string
	fenced    []string
}

type pgOp struct {
	id                          int
	kind, label                 string
	context, namespace, cluster string
	clusterUID                  string
	target, targetUID           string
	base                        pgOpBaseline
	started, progressed         time.Time
	checked, finished           time.Time
	state                       pgOpState
	detail                      string
	steps                       []pgOpStep
	key                         string
}

func (o *pgOp) ended() bool {
	return o.state == pgOpCompleted || o.state == pgOpFailed || o.state == pgOpSuperseded
}

func (o *pgOp) followed() bool { return !o.ended() && o.finished.IsZero() }

// pgOpRead is when a source last answered, what Cluster it answered for, and
// whether its latest read failed.
type pgOpRead struct {
	at     time.Time
	failed bool
	uid    string
}

// pgOpSeen is everything an operation is judged by. Any source can be missing.
type pgOpSeen struct {
	now time.Time
	// identity is the latest good read of the Cluster's UID.
	identity                        pgOpRead
	identityPending, identityFailed bool

	facts   *cnpgsvc.CNPGClusterFacts
	cluster map[string]any
	ha      *cnpgsvc.CNPGClusterHAResponse
	runtime *cnpgsvc.CNPGClusterRuntimeResponse
	// backups are the namespace's; backupsOK is false when they cannot be read.
	backups   []map[string]any
	backupsOK bool

	factsRead, clusterRead, haRead, runtimeRead, backupsRead pgOpRead
}

// fresh drops what was not read since the operation started, what failed to be
// read again, and what was read from a Cluster that replaced this one.
func (s pgOpSeen) fresh(o *pgOp) pgOpSeen {
	stale := func(r pgOpRead, bound bool) bool {
		return r.at.IsZero() || r.failed || r.at.Before(o.started) || bound && o.clusterUID != "" && r.uid != o.clusterUID
	}
	if stale(s.identity, false) {
		s.identity.uid = ""
	}
	if stale(s.factsRead, true) {
		s.facts = nil
	}
	if stale(s.clusterRead, true) {
		s.cluster = nil
	}
	if stale(s.haRead, true) {
		s.ha = nil
	}
	if stale(s.runtimeRead, true) {
		s.runtime = nil
	}
	if stale(s.backupsRead, false) {
		s.backups, s.backupsOK = nil, false
	}
	return s
}

type pgOpVerdictOf struct {
	state  pgOpState
	detail string
	steps  []pgOpStep
	// key changes whenever the operation moves; without one it cannot stall.
	key string
	// final: nothing will ever report more.
	final bool
}

// advance judges the operation by what was just seen.
func (o *pgOp) advance(s pgOpSeen) {
	if o.ended() {
		return
	}
	o.checked = s.now
	age := s.now.Sub(o.started)
	cur := s.fresh(o)
	if o.clusterUID != "" && cur.identity.uid != "" && cur.identity.uid != o.clusterUID {
		o.state, o.detail, o.finished = pgOpSuperseded, "The Cluster was deleted and recreated; this operation no longer applies to it", s.now
		return
	}
	if o.clusterUID != "" && cur.identity.uid == "" {
		expired := age > pgOpGiveUp
		unread := s.identity.at.Before(o.started)
		failed := s.identity.failed || unread && s.identityFailed
		if !expired && !failed && unread {
			o.state, o.detail = pgOpRequested, "Waiting for the first read since the request"
			return
		}
		o.state, o.detail = pgOpUnobservable, "The Cluster identity has not been verified since this operation was requested"
		if expired && !s.identityPending {
			o.finished = s.now
		}
		return
	}
	v := o.observe(cur)
	if v.key != "" && v.key != o.key {
		o.progressed = s.now
	}
	anyFailed := s.factsRead.failed || s.clusterRead.failed || s.haRead.failed || s.runtimeRead.failed || s.backupsRead.failed
	if v.state == pgOpUnobservable && !v.final && age < pgOpFirstRead && !anyFailed {
		v.state, v.detail = pgOpRequested, "Waiting for the first read since the request"
	}
	if quiet := s.now.Sub(o.progressed); v.key != "" && quiet > pgOpStall &&
		(v.state == pgOpProgressing || v.state == pgOpObserved || v.state == pgOpRequested) {
		v.state = pgOpStalled
		v.detail = fmt.Sprintf("No progress for %d min", int(quiet.Round(time.Minute)/time.Minute)) + cond(v.detail != "", " · "+v.detail, "")
	}
	o.state, o.detail = v.state, v.detail
	if v.steps != nil {
		o.steps = v.steps
	}
	if v.key != "" {
		o.key = v.key
	}
	if o.ended() || v.state == pgOpUnobservable && (v.final || age > pgOpGiveUp) {
		o.finished = s.now
	}
}

// pgOpConflicts: a newer operation that changes the same thing makes an older
// unfinished one moot, as what it waits for will never come.
var pgOpConflicts = map[string][]string{
	"switchover":       {"switchover", "hibernate", "rehydrate"},
	"restart":          {"restart", "hibernate", "fence"},
	"restartInstance":  {"hibernate", "restart", "fence"},
	"fence":            {"fence", "unfence", "hibernate"},
	"unfence":          {"fence", "unfence", "hibernate"},
	"hibernate":        {"hibernate", "rehydrate"},
	"rehydrate":        {"hibernate", "rehydrate"},
	"setMaintenance":   {"setMaintenance", "unsetMaintenance"},
	"unsetMaintenance": {"setMaintenance", "unsetMaintenance"},
}

func pgOpSupersede(ops []*pgOp, next *pgOp) {
	for _, o := range ops {
		if o.ended() || o.context != next.context || o.namespace != next.namespace || o.cluster != next.cluster ||
			!slices.Contains(pgOpConflicts[o.kind], next.kind) {
			continue
		}
		if o.kind == "restartInstance" && next.kind == "fence" && !slices.Contains(next.base.instances, o.target) {
			continue
		}
		o.state, o.detail, o.finished = pgOpSuperseded, "Superseded by "+next.label, next.started
	}
}

// ---- Evidence

func (s *pgOpSeen) haInstance(pod string) *cnpgsvc.CNPGHAInstance {
	if s.ha == nil || s.ha.Pods.State != "ok" {
		return nil
	}
	for i := range s.ha.Instances {
		if s.ha.Instances[i].Pod == pod {
			return &s.ha.Instances[i]
		}
	}
	return nil
}

func (s *pgOpSeen) runtimeInstance(pod string) *cnpgsvc.CNPGInstanceRuntime {
	if s.runtime == nil {
		return nil
	}
	for i := range s.runtime.Instances {
		if s.runtime.Instances[i].Pod == pod {
			return &s.runtime.Instances[i]
		}
	}
	return nil
}

// restartedSince: the Pod was recreated, its postgres container started again,
// or PostgreSQL's own start time moved, as an in-place restart keeps the
// container.
func (s *pgOpSeen) restartedSince(pod string, since time.Time, uid string) pgOpMark {
	known := s.ha != nil && s.ha.Pods.State == "ok"
	later := func(v string) bool {
		t, err := time.Parse(time.RFC3339, v)
		return err == nil && t.After(since)
	}
	if h := s.haInstance(pod); h != nil && (uid != "" && h.PodUID != uid || later(h.PodCreatedAt) || later(h.PostgresStartedAt)) {
		return pgOpYes
	}
	if r := s.runtimeInstance(pod); r != nil && r.Metrics.PostmasterStartTime != nil {
		known = true
		if *r.Metrics.PostmasterStartTime*1000 > float64(since.UnixMilli()) {
			return pgOpYes
		}
	}
	return cond(known, pgOpNo, pgOpDark)
}

func (s *pgOpSeen) ready(pod string) pgOpMark {
	if h := s.haInstance(pod); h != nil {
		return pgOpMarkOf(h.Ready)
	}
	if s.facts != nil {
		for _, i := range s.facts.Instances {
			if i.Pod == pod && i.PodReadable {
				return pgOpMarkOf(i.Ready)
			}
		}
	}
	return pgOpDark
}

// streaming is whether pod streams from the primary, by its own report or the
// primary's. With the proxy allowed an instance that does not answer is "not
// yet"; without it nothing is known.
func (s *pgOpSeen) streaming(pod string) pgOpMark {
	if s.runtime == nil || s.runtime.Permission.Proxy == "denied" {
		return pgOpDark
	}
	answered := func(st *cnpgsvc.CNPGInstanceStatus) bool {
		return st.CNPGInstanceStatusFacts != nil && (st.State == "ok" || st.State == "partial")
	}
	own := s.runtimeInstance(pod)
	if own != nil && answered(&own.Status) && own.Status.RoleDetail != "" {
		return pgOpMarkOf(own.Status.RoleDetail == "streaming")
	}
	name := ""
	if s.facts != nil {
		name = s.facts.CurrentPrimary
	}
	for i := range s.runtime.Instances {
		r := &s.runtime.Instances[i]
		if name != "" && r.Pod != name || name == "" && r.Role != "primary" {
			continue
		}
		if !answered(&r.Status) {
			break
		}
		if r.Status.Replication == nil {
			return pgOpDark
		}
		return pgOpMarkOf(slices.ContainsFunc(r.Status.Replication, func(x cnpgsvc.CNPGReplicationStatus) bool {
			return x.ApplicationName == pod && x.State == "streaming"
		}))
	}
	if own != nil && own.Status.State == "denied" {
		return pgOpDark
	}
	return pgOpNo
}

func pgOpCondition(cluster map[string]any, kind string) map[string]any {
	for _, c := range list(cluster, "status", "conditions") {
		if str(c, "type") == kind {
			return c
		}
	}
	return nil
}

// pgOpSum is completed only when every step was seen done: one that cannot be
// seen keeps the operation from completing, and from stalling.
func pgOpSum(steps []pgOpStep) pgOpState {
	done, pending := 0, 0
	for _, s := range steps {
		switch s.done {
		case pgOpYes:
			done++
		case pgOpNo:
			pending++
		}
	}
	switch {
	case done == len(steps):
		return pgOpCompleted
	case pending > 0:
		return cond(done > 0, pgOpProgressing, pgOpRequested)
	}
	return pgOpUnobservable
}

func pgOpKey(steps []pgOpStep, extra string) string {
	var b strings.Builder
	b.WriteString("k")
	for _, s := range steps {
		b.WriteByte("01?"[s.done])
	}
	return b.String() + extra
}

func pgOpPhase(f *cnpgsvc.CNPGClusterFacts) string {
	if f == nil || f.Phase == "" || f.Phase == pgOpHealthy {
		return ""
	}
	return f.Phase + cond(f.PhaseReason != "", ": "+f.PhaseReason, "")
}

// ---- What each kind waits for

func (o *pgOp) observe(s pgOpSeen) pgOpVerdictOf {
	unreadable := pgOpVerdictOf{state: pgOpUnobservable, detail: "The Cluster is not readable"}
	switch o.kind {
	case "switchover":
		if s.facts == nil {
			return unreadable
		}
		return o.observeSwitchover(s)
	case "restart":
		return o.observeRestart(s, slices.DeleteFunc(slices.Clone(o.base.instances), func(p string) bool { return slices.Contains(o.base.fenced, p) }))
	case "restartInstance":
		return o.observeRestart(s, []string{o.target})
	case "destroyInstance":
		if s.facts == nil {
			return unreadable
		}
		return o.observeDestroy(s)
	case "reload":
		return pgOpVerdictOf{state: pgOpUnobservable, final: true, detail: `Requested. Nothing in the cluster reports when a configuration reload completes; check the instance logs for "received SIGHUP".`}
	case "fence":
		return o.observeFence(s)
	case "unfence":
		var steps []pgOpStep
		for _, p := range o.base.instances {
			ready := s.ready(p)
			steps = append(steps, pgOpStep{p + ": ready again", ready})
			if s.facts == nil || p != s.facts.CurrentPrimary {
				st := ready
				if ready == pgOpYes {
					st = s.streaming(p)
				}
				steps = append(steps, pgOpStep{p + ": streaming from the primary", st})
			}
		}
		return pgOpVerdictOf{state: pgOpSum(steps), steps: steps, key: pgOpKey(steps, "")}
	case "hibernate", "rehydrate":
		if s.cluster == nil {
			return unreadable
		}
		return o.observeHibernation(s)
	case "backup", "run":
		return o.observeBackup(s)
	case "setMaintenance", "unsetMaintenance":
		want := o.kind == "setMaintenance"
		var m *cnpgsvc.CNPGMaintenanceFacts
		if s.facts != nil {
			m = &s.facts.Maintenance
		} else if s.ha != nil {
			m = &s.ha.Maintenance
		}
		switch {
		case m == nil:
			return unreadable
		case m.InProgress == want:
			return pgOpVerdictOf{state: pgOpCompleted, detail: cond(want, "Maintenance window is in progress", "Maintenance window lifted")}
		}
		return pgOpVerdictOf{state: pgOpRequested, detail: "Waiting for the Cluster spec to reflect it", key: fmt.Sprint(m.InProgress)}
	}
	return pgOpVerdictOf{state: pgOpUnobservable, detail: "Radar has no way to follow this operation"}
}

func (o *pgOp) observeSwitchover(s pgOpSeen) pgOpVerdictOf {
	f, target, old := s.facts, o.target, o.base.primary
	if f.CurrentPrimary != "" && f.CurrentPrimary != target && f.CurrentPrimary != old {
		return pgOpVerdictOf{state: pgOpFailed, detail: f.CurrentPrimary + " became primary instead of " + target}
	}
	promoted := f.CurrentPrimary == target
	requested := promoted || f.TargetPrimary == target
	if !requested && f.TargetPrimary == old && f.Phase == pgOpHealthy && s.now.Sub(o.started) > time.Minute {
		return pgOpVerdictOf{state: pgOpFailed, detail: "The operator kept " + old + " as primary" + cond(f.PhaseReason != "", ": "+f.PhaseReason, "")}
	}
	rejoined := pgOpNo
	if promoted {
		rejoined = s.streaming(old)
	}
	steps := []pgOpStep{
		{"Operator accepted " + target + " as target", pgOpMarkOf(requested)},
		{target + " is the primary", pgOpMarkOf(promoted)},
		{old + " is back as a streaming standby", rejoined},
	}
	// Clients reach the new primary only through the read-write Service; while
	// its endpoints cannot be read the switchover is not called completed.
	rwOK := s.ha != nil && s.ha.RWEndpoints.State == "ok"
	rw := pgOpStep{"Read-write Service points at " + target, pgOpDark}
	unverified := "the read-write Service is unverified"
	if rwOK {
		pods := s.ha.RWEndpoints.Pods
		rw.done = pgOpMarkOf(promoted && slices.Contains(pods, target) && !slices.Contains(pods, old))
	} else {
		rw.label += " (endpoints not readable)"
		if s.ha != nil {
			if g := grantText(s.ha.RWEndpoints.Grant); g != "" {
				unverified += " (needs " + g + ")"
			} else if s.ha.RWEndpoints.Reason != "" {
				unverified += " (" + s.ha.RWEndpoints.Reason + ")"
			}
		}
	}
	steps = append(steps, rw, pgOpStep{"Cluster reports a healthy state again", pgOpMarkOf(promoted && f.Phase == pgOpHealthy)})
	v := pgOpVerdictOf{state: pgOpSum(steps), steps: steps, key: pgOpKey(steps, f.Phase)}
	if requested && !promoted {
		v.state = pgOpObserved
	}
	switch {
	case rejoined == pgOpDark && promoted:
		v.detail = "Primary changed; whether " + old + " rejoined needs runtime access (get pods/proxy)" + cond(rwOK, "", "; "+unverified)
	case pgOpPhase(f) != "":
		v.detail = pgOpPhase(f)
	case !rwOK && promoted:
		v.detail = "Primary changed; " + unverified
	}
	return v
}

func (o *pgOp) observeRestart(s pgOpSeen, pods []string) pgOpVerdictOf {
	if len(pods) == 0 {
		return pgOpVerdictOf{state: pgOpUnobservable, detail: "No instances to follow"}
	}
	var steps []pgOpStep
	done := 0
	for _, p := range pods {
		m := s.restartedSince(p, o.started, o.base.podUIDs[p])
		if m == pgOpYes {
			m = s.ready(p)
		}
		if m == pgOpYes {
			done++
		}
		steps = append(steps, pgOpStep{p + " restarted and ready", m})
	}
	v := pgOpVerdictOf{state: pgOpSum(steps), steps: steps, key: pgOpKey(steps, "")}
	if v.state == pgOpUnobservable {
		v.detail = "Restart or readiness evidence is not readable with your access"
		return v
	}
	v.detail = fmt.Sprintf("%d of %d restarted", done, len(pods))
	if s.facts != nil && s.facts.Phase != "" && s.facts.Phase != pgOpHealthy {
		v.detail += " · " + s.facts.Phase
	}
	return v
}

func (o *pgOp) observeDestroy(s pgOpSeen) pgOpVerdictOf {
	gone, replacement := true, ""
	for _, i := range s.facts.Instances {
		if i.Pod == o.target && (o.targetUID == "" || i.PodUID == o.targetUID) {
			gone = false
		}
		if replacement == "" && !slices.Contains(o.base.instances, i.Pod) {
			replacement = i.Pod
		}
	}
	ready, streams := pgOpNo, pgOpNo
	created, joined := "Operator created a replacement instance", "Replacement streaming from the primary"
	if replacement != "" {
		created, joined = "Replacement "+replacement+" ready", replacement+" streaming from the primary"
		ready = s.ready(replacement)
		streams = ready
		if ready == pgOpYes {
			streams = s.streaming(replacement)
		}
	}
	steps := []pgOpStep{
		{o.target + " removed", pgOpMarkOf(gone)}, {created, ready}, {joined, streams},
		{"Cluster reports a healthy state again", pgOpMarkOf(gone && replacement != "" && s.facts.Phase == pgOpHealthy)},
	}
	return pgOpVerdictOf{state: pgOpSum(steps), steps: steps, detail: pgOpPhase(s.facts), key: pgOpKey(steps, replacement+s.facts.Phase)}
}

// CloudNativePG reports nothing when a fenced instance has stopped, so the
// fence being recorded is the last thing Radar can verify.
func (o *pgOp) observeFence(s pgOpSeen) pgOpVerdictOf {
	var steps, recorded []pgOpStep
	all := len(o.base.instances) > 0
	for _, p := range o.base.instances {
		m := pgOpDark
		if s.facts != nil {
			m = pgOpMarkOf(s.facts.FencedInstances.All || slices.Contains(s.facts.FencedInstances.Instances, p))
		}
		all = all && m == pgOpYes
		r := pgOpStep{p + ": fence recorded on the Cluster", m}
		recorded = append(recorded, r)
		steps = append(steps, r, pgOpStep{p + ": PostgreSQL stopped (CloudNativePG reports no signal for this)", pgOpDark})
	}
	if all {
		return pgOpVerdictOf{state: pgOpUnobservable, steps: steps, final: true, key: pgOpKey(steps, ""),
			detail: "Fence recorded. The operator stops PostgreSQL on a fenced instance, but nothing in the cluster confirms the shutdown; the instance logs show it."}
	}
	return pgOpVerdictOf{state: pgOpSum(recorded), steps: steps, key: pgOpKey(steps, ""), detail: "Waiting for the fence to be recorded on the Cluster"}
}

func (o *pgOp) observeHibernation(s pgOpSeen) pgOpVerdictOf {
	c := pgOpCondition(s.cluster, "cnpg.io/hibernation")
	if o.kind == "hibernate" {
		gone := pgOpDark
		if s.ha != nil && s.ha.Pods.State == "ok" {
			gone = pgOpMarkOf(len(s.ha.Instances) == 0)
		}
		steps := []pgOpStep{{"Hibernation condition true", pgOpMarkOf(str(c, "status") == "True")}, {"Instance Pods removed", gone}}
		return pgOpVerdictOf{state: pgOpSum(steps), steps: steps, detail: str(c, "message"), key: pgOpKey(steps, str(c, "reason"))}
	}
	desired, declared := num(s.cluster, "spec", "instances")
	ready, _ := num(s.cluster, "status", "readyInstances")
	want, all := "?", pgOpDark
	label := "All instances ready"
	if declared {
		want, all = fmt.Sprint(int(desired)), pgOpMarkOf(ready >= desired)
		label = "All " + want + " instances ready"
	}
	steps := []pgOpStep{{"Hibernation condition cleared", pgOpMarkOf(str(c, "status") != "True")}, {label, all}}
	return pgOpVerdictOf{state: pgOpSum(steps), steps: steps, detail: fmt.Sprintf("%d/%s ready", int(ready), want), key: pgOpKey(steps, fmt.Sprint(int(ready)))}
}

func (o *pgOp) observeBackup(s pgOpSeen) pgOpVerdictOf {
	dark := func(why string) pgOpVerdictOf { return pgOpVerdictOf{state: pgOpUnobservable, detail: why} }
	switch {
	case o.clusterUID == "":
		return dark("The source Cluster identity was not recorded for this backup")
	case o.target == "":
		return dark("No Backup name recorded")
	case !s.backupsOK:
		return dark("Backups are not readable with your access")
	}
	for _, b := range s.backups {
		if str(b, "metadata", "name") != o.target || str(b, "metadata", "namespace") != o.namespace {
			continue
		}
		switch phase := str(b, "status", "phase"); phase {
		case "completed":
			return pgOpVerdictOf{state: pgOpCompleted, detail: "Backup " + o.target + " completed"}
		case "failed", "walArchivingFailing":
			why := str(b, "status", "error")
			return pgOpVerdictOf{state: pgOpFailed, detail: "Backup " + o.target + " " + phase + cond(why != "", ": "+why, "")}
		case "":
			return pgOpVerdictOf{state: pgOpObserved, detail: "Backup " + o.target + " created; the operator has not picked it up yet", key: "new"}
		default:
			// The phase holds for as long as the data takes to copy, so an
			// unchanged one is no sign of a stall.
			return pgOpVerdictOf{state: pgOpProgressing, detail: "Backup " + o.target + ": " + phase}
		}
	}
	if s.now.Sub(o.started) > time.Minute {
		return pgOpVerdictOf{state: pgOpUnobservable, detail: "Backup " + o.target + " is not visible (deleted, or outside the backups Radar keeps)", key: "absent"}
	}
	return pgOpVerdictOf{state: pgOpRequested, detail: "Waiting for Backup " + o.target + " to appear", key: "absent"}
}

// handoff is the operation as text for whoever takes over.
func (o *pgOp) handoff() string {
	stamp := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
	out := []string{
		"CloudNativePG: " + o.namespace + "/" + o.cluster,
		"Context: " + o.context,
		"Cluster UID: " + orDefault(o.clusterUID, "not recorded; confirm the live identity"),
		"Action: " + o.label,
		"Requested: " + stamp(o.started),
		"State in this app: " + pgOpStateText[o.state],
	}
	if o.checked.IsZero() {
		out = append(out, "Last checked: not yet checked")
	} else {
		out = append(out, "Last checked: "+stamp(o.checked))
	}
	if o.detail != "" {
		out = append(out, "Observation: "+o.detail)
	}
	for _, s := range o.steps {
		out = append(out, "["+[]string{"pending", "observed", "unknown"}[s.done]+"] "+s.label)
	}
	return strings.Join(append(out, "This is a local observation record, not a shared operation history. Inspect the Cluster’s current Kubernetes facts and verify the remaining steps."), "\n")
}
