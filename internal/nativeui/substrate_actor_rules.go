package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// What the actor screens say (web/src/components/substrate/SubstrateActors.tsx,
// SubstrateActorPage.tsx and SubstrateActorOverview.tsx).

// ---- The list

var subActorSorts = []struct{ value, label, said string }{
	{"attention", "Needs attention first", "needs attention first"},
	{"updated", "Newest change first", "newest change first"},
	{"name", "By name", "by atespace and name"},
}

func subActorSortSaid(sort string) string {
	for _, s := range subActorSorts {
		if s.value == sort {
			return s.said
		}
	}
	return subActorSorts[0].said
}

// subActorNodeMeaning is what each node mode lists: what a node's loss stops,
// and what it could lose.
var subActorNodeMeaning = map[string]string{
	"running":       "Actors whose worker is on this node: losing the node stops them.",
	"localSnapshot": "Actors whose newest snapshot is stored only on this node: losing the node loses that state. Deleting the worker Pod alone doesn’t.",
}

var subActorKagentFilter = map[string]string{
	"sessions":                   "kagent sessions",
	substrate.KagentAgentSession: "Agent sessions",
	substrate.KagentSandbox:      "kagent sandboxes",
	substrate.KagentUnattributed: "Not tied to an Agent",
}

var subActorKagentOrder = []string{"sessions", substrate.KagentAgentSession, substrate.KagentSandbox, substrate.KagentUnattributed}

// subActorImpactFilter are the worker-impact filters a link can carry.
var subActorImpactFilter = map[string]string{
	"restarted":   "Sandbox lost",
	"unavailable": "Worker unavailable",
	"draining":    "Worker draining",
}

var subActorWaiting = map[string]string{
	"restore":    "restoring on its worker",
	"checkpoint": "checkpointing on its worker",
	"revert":     "reverting in the API server",
	"delete":     "deleting in the API server",
	"unrecorded": "no worker recorded",
}

// subActorSourcesNote is where the rows came from when the shared read did
// not hold them all.
func subActorSourcesNote(sources []string) string {
	switch {
	case slices.Contains(sources, "actor"):
		return "Read directly by name from Substrate: the shared read and the atespace read stopped at their limit before this actor."
	case slices.Contains(sources, "atespace"):
		return "Read directly from this atespace: the shared read does not hold all of it."
	}
	return ""
}

// subActorStates are the states a segment asks for, none for every state. A
// link to one transitional state keeps that state inside the In progress
// segment.
func subActorStates(segment, linked string) []string {
	if _, ok := subActorStateLabels[linked]; ok {
		return []string{linked}
	}
	for _, s := range subActorSegments {
		if s.id == segment {
			return s.states
		}
	}
	return nil
}

// subActorStateText is what a state cell says under its chip, and on hover. A
// named cause reads in a few words, the same on every row; Substrate's whole
// message is on hover.
func subActorStateText(r *substrate.ActorRow) (text, hover string) {
	extra, message := "", r.Reason
	if r.State == substrate.StateCrashed && r.Cause != "" {
		extra = "Memory-limit kill"
		if r.Reason != "" {
			message = "Substrate’s message: " + r.Reason + "."
		}
	} else {
		extra = subStateExtra(r.State, r.Reason)
	}
	// A pending upload shows in the snapshot column.
	if r.State == substrate.StateSuspended && strings.HasPrefix(extra, "upload pending") {
		extra = ""
	}
	waiting, reading := "", ""
	if w := r.WaitingOn; w != nil {
		waiting, reading = subActorWaiting[w.On], w.Reading
	}
	return subActorJoin(" · ", waiting, extra), subActorJoin(" ", message, reading)
}

func subActorJoin(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

// subActorPartial is whether the list's counts are lower bounds.
func subActorPartial(d *subActorList) bool {
	return d == nil || subCoverageInPart(&d.Coverage) || len(d.KagentUnread) > 0 || d.KagentTemplatesPartial
}

// subActorNone is what an empty list says: only a full read proves there is
// nothing.
func subActorNone(d *subActorList, workerPartial bool) string {
	switch {
	case d == nil:
		return "Actors were not read."
	case d.Coverage.State == "denied" || d.Coverage.State == "failed":
		return "No actors: " + subCoverageReason(&d.Coverage, "actors") + "."
	case workerPartial:
		return "No matching actors observed. Some worker disruptions could not be assessed."
	case subCoverageInPart(&d.Coverage):
		return "No actors match in what Radar could read (" + subCoverageReason(&d.Coverage, "actors") + ")."
	case len(d.KagentUnread) > 0:
		return "No actors match where Radar could read kagent’s Agents; it couldn’t read them in " + strings.Join(d.KagentUnread, ", ") + "."
	case d.KagentTemplatesPartial:
		return "No matching sessions observed. More may match once their templates are read."
	}
	return "No actors match."
}

// ---- Snapshots

// subActorKept is where a snapshot's state is kept. Substrate records no
// upload time, so none is shown.
func subActorKept(s *substrate.Snapshot) (label, detail string, level health.Level) {
	at := s.Locality != ""
	switch s.Durable {
	case substrate.DurableCompleted:
		return "Durable copy", cond(at, "Uploaded to object storage. Recorded locality:", "Uploaded to object storage."), health.LevelHealthy
	case substrate.DurablePending:
		if at {
			return "Only on its node", "Upload pending. Recorded locality:", health.LevelDegraded
		}
		return "Upload pending", "Substrate names no node holding its files.", health.LevelDegraded
	}
	if at {
		return "Only on its node", "No durable copy recorded. Recorded locality:", health.LevelDegraded
	}
	return "Not stored", "No durable copy or node locality recorded.", health.LevelDegraded
}

// subActorUnlisted counts the generations below the newest the list lacks.
func subActorUnlisted(rows []substrate.Snapshot) int {
	newest, seen := 0, map[int32]bool{}
	for _, s := range rows {
		newest = max(newest, int(s.Generation))
		seen[s.Generation] = true
	}
	return newest - len(seen)
}

// ---- What is wrong with it

var subActorWorkerRules = []string{substrate.RuleWorkerUnavailable, substrate.RuleWorkerDraining, substrate.RuleWorkerRestarting}

// subActorPlan is what to do about a crash.
type subActorPlan struct{ text, command, then string }

func subActorRow(d *subActorDetail, rule string) *substrate.Attention {
	for i := range d.Attention {
		if d.Attention[i].Rule == rule {
			return &d.Attention[i]
		}
	}
	return nil
}

func subActorCrashPlan(d *subActorDetail, kill *subActorKill) *subActorPlan {
	if golden := subActorRow(d, substrate.RuleGoldenFailed); golden != nil {
		return &subActorPlan{text: "This actor built " + subRefText(d.Actor.Template) + "’s golden snapshot. " + golden.NextStep}
	}
	if kill != nil && kill.Current && kill.NextStep != "" {
		return &subActorPlan{kill.NextStep, kill.Command, kill.ThenCommand}
	}
	if crash := subActorRow(d, substrate.RuleCrashedActors); crash != nil {
		return &subActorPlan{crash.NextStep, crash.Command, crash.ThenCommand}
	}
	switch {
	case d.Recovery == nil:
		return nil
	case d.Actor.Kagent != nil:
		return &subActorPlan{text: subKagentStep(d.Actor.Kagent, d.Row.Kagent)}
	}
	return &subActorPlan{text: "Fix the crash cause, then revert the actor.", command: subRevertCommand(substrate.Ref{Atespace: d.Actor.Atespace, Name: d.Actor.Name})}
}

// subActorProblem is the one thing a page leads with.
type subActorProblem struct {
	id            string
	level         health.Level
	title, detail string
	raw, origin   string
	next          string
	more          []substrate.Attention
}

func subActorProblemOf(d *subActorDetail, logs *subActorLogs, now time.Time) *subActorProblem {
	actor := &d.Actor
	crashed := actor.State == substrate.StateCrashed
	var more []substrate.Attention
	for _, r := range d.Attention {
		if !slices.Contains(subActorWorkerRules, r.Rule) && r.Rule != substrate.RuleCrashedActors && !(crashed && r.Rule == substrate.RuleGoldenFailed) {
			more = append(more, r)
		}
	}
	x := &subActorProblem{origin: "Substrate API", more: more}
	switch impact := d.Row.WorkerImpact; {
	case crashed:
		var kill *subActorKill
		if logs != nil {
			kill = logs.MemoryKill
		}
		x.crash(d, kill, now)
	case impact != nil:
		x.id, x.level = "worker", subWorkerImpactLevel(impact.Kind)
		x.title = map[string]string{"unavailable": "Worker unavailable", "draining": "Worker draining", "restarted": "Worker restarted and sandbox was lost"}[impact.Kind]
		x.next = impact.NextStep
		lead, rest := subSplitReading(impact.Reading)
		x.raw = rest
		recorded := "Recorded as " + strings.ToLower(subActorStateLabel(actor.State))
		switch at, recent := subActorOutput(logs, now); {
		case impact.Kind == "restarted" || logs == nil:
			recorded += "."
		case at.IsZero():
			recorded += "; Radar found no output from it in the worker’s log, so it may not be serving."
		default:
			recorded += "; its last log line was " + subRelativeTime(at, now) + cond(recent, ".", ", so it may not be serving.")
		}
		gone := ""
		if !impact.Deadline.IsZero() {
			gone = "The Pod is due to be gone " + subRelativeTime(impact.Deadline, now) + "."
		}
		x.detail = subActorJoin(" ", lead, recorded, gone)
	case len(more) > 0:
		first := more[0]
		x.id, x.level, x.next, x.more = first.ID, subSeverityLevel(first.Severity), first.NextStep, more[1:]
		var message string
		x.title, message = subActorAttentionText(&first, d, now)
		if distinct := subWithoutRepeats(message, first.NextStep); distinct != "" {
			x.detail, x.raw = subSplitReading(distinct)
		}
	default:
		return nil
	}
	return x
}

func (x *subActorProblem) crash(d *subActorDetail, kill *subActorKill, now time.Time) {
	at, message := d.Actor.UpdateTime, ""
	var crashed time.Time
	if c := d.Actor.Crash; c != nil {
		crashed, message = c.Time, c.Message
		if !crashed.IsZero() {
			at = crashed
		}
	}
	tie := ""
	if kill != nil {
		tie = subKillTiming(kill.Time, crashed)
	}
	lead, rest := "", ""
	if message != "" {
		lead, rest = subSplitReading(message)
	}
	x.id, x.level, x.title = "crash", health.LevelUnhealthy, "Actor crashed"
	if !at.IsZero() {
		x.title += " " + subRelativeTime(at, now)
	}
	switch {
	case kill != nil && kill.Current:
		x.origin = "Worker Pod logs"
		x.detail = "Cause, from its worker’s log: " + subMemoryKill(kill.LimitBytes, kill.used()) + cond(tie != "", ", "+tie, "") + "."
		x.raw = subActorJoin(" ", fmt.Sprintf("Read from the worker’s log in %s/%s. Radar ties it to this crash by timing: the record names this actor%s and the lines read show no restart between them.",
			kill.Namespace, kill.Pod, cond(tie != "", ", came "+tie+",", "")), message)
	default:
		x.detail = "Substrate recorded no crash message."
		if message != "" {
			x.detail = "Substrate’s message: " + lead
		}
		attempt := ""
		if kill != nil {
			attempt = fmt.Sprintf("A memory-limit kill attempt was recorded in %s/%s%s. Substrate reported %s.", kill.Namespace, kill.Pod, cond(tie != "", " "+tie, ""), strings.TrimSuffix(orDefault(lead, "no crash cause"), "."))
		}
		x.raw = subActorJoin(" ", rest, attempt)
	}
	x.next = "Investigate the crash cause before trying to recover the actor."
	if plan := subActorCrashPlan(d, kill); plan != nil {
		x.next = plan.text
	}
}

// subActorOutput is the actor's newest own log line, and whether it is recent
// enough to say the actor still runs.
func subActorOutput(logs *subActorLogs, now time.Time) (newest time.Time, recent bool) {
	if logs == nil {
		return
	}
	for _, l := range logs.Lines {
		if l.Kind == substrate.LogKindContainer && l.Time.After(newest) {
			newest = l.Time
		}
	}
	return newest, !newest.IsZero() && now.Sub(newest) < subRecentOutput
}

// subActorAttentionText says a needs-attention row about this actor: the row
// itself is about every actor it covers, and its reading names the longest.
func subActorAttentionText(r *substrate.Attention, d *subActorDetail, now time.Time) (title, message string) {
	held := ""
	if at := d.Actor.UpdateTime; !at.IsZero() {
		held = subDuration(now.Sub(at))
	}
	also := ""
	if n := r.Count - 1; n == 1 {
		also = "1 other actor is in the same state."
	} else if n > 1 {
		also = fmt.Sprintf("%d other actors are in the same state.", n)
	}
	switch r.Rule {
	case substrate.RuleStuckTransition:
		reading := ""
		if w := d.Row.WaitingOn; w != nil {
			reading = w.Reading
		}
		return subActorStateLabel(d.Actor.State) + cond(held != "", " for at least "+held, "") + ", longer than a transition should take", subActorJoin(" ", reading, also)
	case substrate.RuleUploadOverdue:
		generation, where := "", "its node"
		if s := d.Row.NewestSnapshot; s != nil {
			generation = fmt.Sprintf(" generation %d", s.Generation)
			if s.Locality != "" {
				where = "node " + s.Locality
			}
		}
		return "Snapshot" + generation + " not stored yet" + cond(held != "", ", for at least "+held, ""),
			subActorJoin(" ", "Until the upload finishes, its state exists only on "+where+"; losing that node could lose it.", also)
	}
	return r.Title, r.Reading
}

// subActorRecovery is what a revert leaves. At a glance already says how the
// newest snapshot resumes, so only an older target says it here.
func subActorRecovery(r *substrate.Recovery, newest *substrate.Snapshot) string {
	if r.Generation == 0 {
		return "A revert returns it to suspended with nothing stored, so it boots fresh."
	}
	text := fmt.Sprintf("A revert returns it to suspended at generation %d, its newest stored snapshot.", r.Generation)
	if newest == nil || newest.Generation != r.Generation {
		text += " " + subResumeConditionSentence(r.With, r.Condition)
	}
	return text
}

// subActorResumes is the next resume, in a few words.
func subActorResumes(r *substrate.ActorRow) string {
	if r.ResumeGeneration == 0 {
		return "Boots fresh"
	}
	how := map[string]string{
		substrate.ResumeMemory: "with memory", substrate.ResumeFilesystem: "with saved files", substrate.ResumeVolumes: "with saved volumes only",
		substrate.ResumeCold: "as a fresh boot",
	}[r.With]
	if r.Condition == "compatibleRuntime" {
		how = "with memory, if the runtime is compatible"
	}
	return fmt.Sprintf("Resumes from snapshot generation %d (%s)", r.ResumeGeneration, orDefault(how, "with unreported fidelity"))
}

const subActorEgressDenied = "so Substrate denies all outbound traffic"

// subActorDeniesAll is whether the actor can reach nothing.
func (d *subActorDetail) subActorDeniesAll() bool {
	return d.Egress.State == "none" || d.Egress.State == "set" && d.Egress.Rules == 0
}

func subActorRules(n int) string { return fmt.Sprintf("%d %s", n, cond(n == 1, "rule", "rules")) }

func subActorEgressText(d *subActorDetail) (string, health.Level) {
	e := &d.Egress
	why := cond(e.Message != "", ": "+e.Message, "")
	switch e.State {
	case "set":
		if e.Rules == 0 {
			return "A policy with no rules, " + subActorEgressDenied, health.LevelNeutral
		}
		text := subActorRules(e.Rules)
		if len(e.Destinations) > 0 {
			text += " · " + strings.Join(e.Destinations, ", ")
			if e.More > 0 {
				text += fmt.Sprintf(" and %d more", e.More)
			}
		}
		return text, health.LevelNeutral
	case "none":
		return "No egress policy, " + subActorEgressDenied, health.LevelNeutral
	case "denied":
		return "Substrate denied permission to read this actor’s egress policy" + why, health.LevelUnknown
	}
	return "Couldn’t be read" + why, health.LevelUnknown
}

// ---- Logs

func (k *subActorKill) used() int64 {
	if k.UsageBytes == nil {
		return 0
	}
	return *k.UsageBytes
}

var subActorSources = []struct{ value, label string }{
	{"all", "All"}, {"containers", "Container output"}, {"lifecycle", "Lifecycle events"}, {"worker", "Worker process records"},
}

// subActorHidesWorker is whether a log view leaves out the worker's own
// records, where a memory-limit kill is written.
func subActorHidesWorker(source, container string) bool {
	return source == "containers" || source == "lifecycle" || source == "all" && container != ""
}

func (l *subActorLogs) available() bool {
	return l.ReasonCode == "candidates" || l.ReasonCode == "noMatch" || l.Origin == "worker" && l.ReasonCode == ""
}

func subActorKillLine(lines []subActorLogLine, kill *subActorKill) int {
	for i := len(lines) - 1; i >= 0; i-- {
		l := &lines[i]
		if l.Kind == substrate.LogKindWorker && l.MemoryLimitBytes != nil && l.Pod == kill.Pod && l.Namespace == kill.Namespace && (kill.Time.IsZero() || l.Time.Equal(kill.Time)) {
			return i
		}
	}
	return -1
}

// subActorLogQuery is what finds an actor's lines in an external log backend:
// Substrate's own log attribute keys.
func subActorLogQuery(ref substrate.Ref) string {
	return fmt.Sprintf("ate.actor.name=%q ate.atespace=%q", ref.Name, ref.Atespace)
}

// subActorLogGap is what a log read could not give.
func subActorLogGap(l *subActorLogs, state string) string {
	node := cond(l.Node != "", "node "+l.Node, "its node")
	switch l.ReasonCode {
	case "workerPodGone":
		pod := ""
		if l.Worker != nil {
			pod = l.Worker.Pod
		}
		return "The worker Pod " + pod + " is gone; Substrate still lists the worker, so its lines went with the Pod."
	case "nodeGone":
		return "The node it last ran on, " + l.Node + ", is gone from the cluster, and its worker Pods’ logs with it."
	case "noWorkerPods":
		return "No worker Pod runs on " + node + " now: the one it ran in is gone, and its lines with it."
	case "podsDenied":
		return "Finding the worker Pods on " + node + " requires list on pods in the worker namespaces."
	case "logsDenied":
		return "Reading the worker Pod logs on " + node + " requires get on pods/log in the worker namespaces."
	case "podsNotCollected":
		return "Radar doesn’t hold Pods in every namespace, so it can’t search the worker Pods on " + node + "."
	}
	return "A " + strings.ToLower(subActorStateLabel(state)) + " actor runs on no worker, and Substrate names no node it ran on."
}

func subActorSearched(p *subActorSearchedPod) string {
	why := cond(p.Message != "", ": "+p.Message, "")
	switch p.Outcome {
	case "read":
		return fmt.Sprintf("read, %d matching lines%s", p.Matched, cond(p.Truncated, " (newest lines cut off)", ""))
	case "gone":
		return "gone"
	case "denied":
		return orDefault(p.Message, "requires get pods/log in "+p.Namespace)
	}
	return "couldn’t be read" + why
}

// subActorLogSummary is the Recent logs line at a glance.
func subActorLogSummary(l *subActorLogs, loading bool, err error) string {
	switch {
	case loading && l == nil && err == nil:
		return "Reading worker logs…"
	case l != nil && !l.available():
		return "Worker logs unavailable"
	case err != nil:
		return "Worker logs couldn’t be read"
	case l == nil:
		return "Worker logs not read"
	case len(l.Lines) > 0:
		return fmt.Sprintf("%d%s %s read%s", len(l.Lines), cond(l.truncated(), "", " recent"), cond(len(l.Lines) == 1, "line", "lines"), cond(l.Partial, " from available worker Pods", ""))
	case l.Partial || l.truncated():
		return "No matches in the worker logs Radar could search"
	}
	return "No matches in the recent log window"
}

// ---- A read that failed

func subActorFailure(ref substrate.Ref, err error) (title, detail string) {
	switch code := errorCode(err); code {
	case "notFound":
		return "Substrate has no actor " + ref.Name, fmt.Sprintf("There is no actor %s in atespace %s. It may have been deleted since this link was made.", ref.Name, ref.Atespace)
	case "denied":
		return "Substrate denied reading " + ref.Name, subActorMessage(err)
	case "":
		return ref.Name + " couldn’t be read", subActorMessage(err)
	default:
		t := subTierReading(subActorTierOf(err))
		return t.Title, subActorJoin(" ", t.Detail, t.NextStep)
	}
}
