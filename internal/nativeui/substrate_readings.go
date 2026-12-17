package nativeui

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// How Substrate's values read on every screen: labels, tones and the
// sentences that explain them (web/src/components/substrate/readings.ts).
//
// Tones are health levels: neutral is the web UI's blue "info", unknown its
// grey.

// subReading is a value as a badge, and what it means.
type subReading struct {
	Label   string
	Level   health.Level
	Meaning string
}

// --- Actors

var subActorStateLabels = map[string]string{
	substrate.StateRunning: "Running", substrate.StateSuspended: "Suspended", substrate.StateResuming: "Resuming",
	substrate.StateSuspending: "Suspending", substrate.StateReverting: "Reverting", substrate.StateCrashed: "Crashed",
	substrate.StateDeleting: "Deleting", substrate.StateUnknown: "Unknown",
}

func subActorStateLabel(state string) string { return cmp.Or(subActorStateLabels[state], state) }

// subInProgressStates are the states an actor passes through between running
// and suspended.
var subInProgressStates = []string{substrate.StateResuming, substrate.StateSuspending, substrate.StateReverting, substrate.StateDeleting}

// subActorStateOrder is the state bar's order, and its legend's.
var subActorStateOrder = []string{substrate.StateCrashed, substrate.StateResuming, substrate.StateSuspending, substrate.StateReverting,
	substrate.StateDeleting, substrate.StateRunning, substrate.StateSuspended, substrate.StateUnknown}

func subActorStateLevel(state string) health.Level {
	switch state {
	case substrate.StateRunning:
		return health.LevelHealthy
	case substrate.StateCrashed:
		return health.LevelUnhealthy
	}
	if slices.Contains(subInProgressStates, state) {
		return health.LevelNeutral
	}
	return health.LevelUnknown
}

// subActorStateFill is a state's fill on a bar or a legend dot. A badge's word
// tells Suspended from Unknown; a bar has none, so Suspended takes the quiet
// resting fill, and an actor Radar can't place never reads as one at rest.
func subActorStateFill(p *palette, state string) ui.Color {
	if state == substrate.StateSuspended {
		return p.BorderLight
	}
	return subFill(p, subActorStateLevel(state))
}

func subWorkerImpactLevel(kind string) health.Level {
	switch kind {
	case substrate.ImpactRestarted:
		return health.LevelUnhealthy
	case substrate.ImpactUnavailable:
		return sandboxAlert
	}
	return health.LevelDegraded
}

func subImpactLabel(kind string) string {
	switch kind {
	case substrate.ImpactUnavailable:
		return "worker unavailable"
	case substrate.ImpactDraining:
		return "worker draining"
	case substrate.ImpactRestarted:
		return "sandbox lost"
	}
	return kind
}

// subActorReading is an actor's state, qualified when its worker is in trouble
// or when a transition has held past the stuck threshold.
func subActorReading(state string, impact *substrate.WorkerImpact, updated, now time.Time) subReading {
	label := subActorStateLabel(state)
	switch {
	case state == substrate.StateCrashed:
		return subReading{Label: label, Level: health.LevelUnhealthy}
	case impact != nil:
		return subReading{label + " · " + subImpactLabel(impact.Kind), subWorkerImpactLevel(impact.Kind), impact.Reading}
	case subStuck(state, updated, now):
		return subReading{label + " · stuck", health.LevelDegraded,
			label + " for longer than " + subDuration(substrate.StuckAfter) + ", past Radar’s stuck threshold."}
	}
	return subReading{Label: label, Level: subActorStateLevel(state)}
}

// subStuck is a resume, suspend, revert or delete held past Radar's threshold.
func subStuck(state string, updated, now time.Time) bool {
	return slices.Contains(subInProgressStates, state) && !updated.IsZero() && now.Sub(updated) > substrate.StuckAfter
}

// subPlacementLevel is an actor's cell in a worker's placement: its badge's
// tone, the worker's trouble first.
func subPlacementLevel(state, impact string) health.Level {
	if impact != "" && state != substrate.StateCrashed {
		return subWorkerImpactLevel(impact)
	}
	return subActorStateLevel(state)
}

type subActorSegment struct {
	id, label string
	states    []string
}

// subActorSegments are the Actors screen's: one per state an operator acts on,
// the transitions together.
var subActorSegments = []subActorSegment{
	{"all", "All", nil}, {"crashed", "Crashed", []string{substrate.StateCrashed}}, {"inProgress", "In progress", subInProgressStates},
	{"suspended", "Suspended", []string{substrate.StateSuspended}}, {"running", "Running", []string{substrate.StateRunning}},
}

// subSegmentCount is nil where the counts were not read.
func subSegmentCount(counts *substrate.StateCounts, id string) *int {
	if counts == nil {
		return nil
	}
	n := 0
	if id == "all" {
		n = counts.Total
	}
	for _, s := range subActorSegments {
		if s.id == id {
			for _, st := range s.states {
				n += counts.ByState[st]
			}
		}
	}
	return &n
}

// subSegmentOfState is the segment a state from a link falls under.
func subSegmentOfState(state string) string {
	if state == "inProgress" {
		return state
	}
	for _, s := range subActorSegments {
		if state != "" && slices.Contains(s.states, state) {
			return s.id
		}
	}
	return "all"
}

// subStateExtra is what a state badge leaves to say: "for 36m", "upload
// pending for 36m", or the crash message.
func subStateExtra(state, reason string) string {
	label := subActorStateLabels[state]
	if reason == "" || reason == label {
		return ""
	}
	if label != "" && strings.HasPrefix(reason, label+" ") {
		return reason[len(label)+1:]
	}
	if state == substrate.StateCrashed {
		return reason
	}
	return strings.ToLower(reason[:1]) + reason[1:]
}

// --- Snapshots and resumes

func subFidelityLabel(f string) string {
	switch f {
	case substrate.FidelityMemory, substrate.FidelityVolumes:
		return f
	case substrate.FidelityRootFS:
		return "root filesystem"
	}
	return "unspecified"
}

func subResumesWith(with string) string {
	switch with {
	case substrate.ResumeMemory:
		return "resumes where it left off"
	case substrate.ResumeFilesystem:
		return "restarts the agent on its saved files"
	case substrate.ResumeVolumes:
		return "restarts the agent with its saved volumes only"
	case substrate.ResumeCold:
		return "boots fresh"
	}
	return "Substrate names no fidelity, so what a resume restores is unknown"
}

func subResumesOlder(r *substrate.ActorRow) bool {
	return r.NewestSnapshot != nil && r.ResumeGeneration != r.NewestSnapshot.Generation
}

// subResumeText is which generation a resume starts from, and what it gives
// back.
func subResumeText(r *substrate.ActorRow) string {
	if r.ResumeGeneration == 0 {
		return subResumesWith(substrate.ResumeCold)
	}
	what := subResumesWith(r.Resume.With)
	if r.Resume.Condition == substrate.ConditionCompatibleRuntime {
		what = "resumes where it left off on a compatible runtime"
	}
	if subResumesOlder(r) {
		return fmt.Sprintf("resumes from gen %d: %s", r.ResumeGeneration, what)
	}
	return what
}

// subResumeConditionSentence is what a resume restores. Memory holds only on a
// compatible runtime; a known mismatch restarts from the saved files.
func subResumeConditionSentence(with, condition string) string {
	switch condition {
	case substrate.ConditionCompatibleRuntime:
		return "Snapshot holds memory: resumes where it left off on a compatible runtime, otherwise restarts from its saved files."
	case substrate.ConditionRuntimeMismatch:
		return "Restarts from its saved files: no worker of its class can restore its memory."
	}
	switch with {
	case substrate.ResumeMemory:
		return "Resumes where it left off: the snapshot holds its memory."
	case substrate.ResumeFilesystem:
		return "Resumes by restarting the agent on its saved files: the snapshot holds its root filesystem, not its memory."
	case substrate.ResumeVolumes:
		return "Resumes by restarting the agent with only its saved volumes."
	case substrate.ResumeCold:
		return "Boots fresh: there is no snapshot to resume from."
	}
	return "What a resume restores is unknown: Substrate names no fidelity for the snapshot."
}

// subResumeSentence is what the next resume does, naming the generation when
// it is not the newest.
func subResumeSentence(r *substrate.ActorRow) string {
	if r.ResumeGeneration == 0 {
		return subResumeConditionSentence(substrate.ResumeCold, "")
	}
	s := subResumeConditionSentence(r.Resume.With, r.Resume.Condition)
	if subResumesOlder(r) {
		s += fmt.Sprintf(" It resumes from generation %d: the newest is not stored yet.", r.ResumeGeneration)
	}
	return s
}

// subDiscardWhy is why a revert drops a generation newer than the one it
// keeps.
var subDiscardWhy = map[string]string{
	substrate.DiscardLocalOnly:       "only on its node",
	substrate.DiscardUploadPending:   "its upload may still finish; waiting for it before reverting keeps it",
	substrate.DiscardUploadAbandoned: "Substrate will never record its upload",
	substrate.DiscardIncomplete:      "recorded but never captured",
}

// subDurable is where a snapshot's files are kept.
func subDurable(s substrate.Snapshot) subReading {
	at := s.Locality
	switch s.Durable {
	case substrate.DurableCompleted:
		return subReading{"stored", health.LevelHealthy, "Uploaded to object storage: it survives the loss of the node it was taken on."}
	case substrate.DurablePending:
		if at == "" {
			return subReading{"upload pending", health.LevelDegraded, "Still uploading. Until it completes, the state exists only on the node it was taken on."}
		}
		return subReading{"upload pending", health.LevelDegraded, "Still uploading from node " + at + ". Until it completes, the state exists only on that node."}
	}
	if at == "" {
		return subReading{"not stored", health.LevelDegraded, "Substrate recorded no durable copy, and names no node holding the files."}
	}
	return subReading{"only on " + at, health.LevelDegraded, "Substrate recorded no durable copy: the files exist only on node " + at + "."}
}

// --- Next steps

// subMemoryRebuildStep is the one plan for a template whose golden actor and
// actors were both killed over its memory limit. Its commands are the crash
// group's, in that order.
func subMemoryRebuildStep(crashed int) string {
	what := "Revert the actors, move them over, then resume."
	if crashed == 1 {
		what = "Revert the actor, move it over, then resume."
	}
	return "Recreate with more memory and identical volumes, mounts and snapshot location. " + what + " The move may keep only volumes."
}

const (
	subKagentRecoverStep = "This actor looks like a kagent session. Recover it through kagent (its RevertSession API, or Recover on the chat where offered) or delete the chat there. Moved to another template with kubectl ate, it can’t be recovered."
	subKagentSandboxStep = "This actor looks like a kagent sandbox. If so, delete the sandbox through kagent (its SandboxService) and create a new one; don’t move or revert it with kubectl ate."
	// subKagentOutcome is what Radar can't see of a kagent session: its chat.
	subKagentOutcome = "Conversation outcome: not visible to Radar. kagent keeps chats in its own database, and a suspended actor can follow a failed model call."
)

// subKagentStep is kagent's step for an actor it runs, naming the Agent when
// the session is attributed to one.
func subKagentStep(session *substrate.KagentSession, k *substrate.KagentActor) string {
	switch {
	case session != nil && session.Sandbox, k != nil && k.Kind == substrate.KagentSandbox:
		return subKagentSandboxStep
	case k != nil && k.Kind == substrate.KagentAgentSession && k.Agent != nil:
		return strings.Replace(subKagentRecoverStep, "This actor looks like a kagent session", "This actor is a session of kagent Agent "+k.Agent.Key(), 1)
	}
	return subKagentRecoverStep
}

// subKagentGoldenStep is the failed golden snapshot's step for a kagent
// Agent's template, which kagent owns and rebuilds.
func subKagentGoldenStep(agent substrate.AgentRef, memory bool) string {
	if memory {
		return "Raise config.runtimeDefaults.memory in kagent’s Helm values; Agent " + agent.Key() + " then gets a new revision and template. Don’t recreate this one."
	}
	return "Fix the cause on Agent " + agent.Key() + ": kagent owns this template and rebuilds it itself. The Agent’s Ready condition says when it retries."
}

// subRevertCommand returns a crashed actor to suspended at its newest stored
// snapshot.
func subRevertCommand(r substrate.Ref) string {
	return "kubectl ate revert actor " + r.Name + " -a " + r.Atespace
}

func subTemplateYAMLCommand(r substrate.Ref) string {
	return "kubectl ate get actor-template " + r.Name + " -a " + r.Atespace + " -o yaml"
}

// --- kagent

// subShortSession is a kagent session id short enough for a row. kagent's ids
// are UUIDv7, whose leading digits are a timestamp shared by sessions started
// together, so the short form is the random tail.
func subShortSession(id string) string {
	hex := strings.ReplaceAll(id, "-", "")
	if len(hex) > 8 {
		return "…" + hex[len(hex)-8:]
	}
	return id
}

func subAgentList(agents []substrate.AgentRef) string {
	names := make([]string, len(agents))
	for i, a := range agents {
		names[i] = a.Key()
	}
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// subKagentUnattributed is why a kagent session is tied to no Agent. atespace
// is the actor's, which kagent makes its Agent's namespace.
func subKagentUnattributed(k substrate.KagentAttribution, atespace string, cov *integration.KindCoverage) string {
	const lead = "Not tied to an Agent"
	switch k.Reason {
	case substrate.KagentEarlierRevision:
		return lead + ": its template is named for " + cmp.Or(subAgentList(k.Candidates), "an Agent") +
			", but for neither of its current revisions. It may be an earlier session of it, or of a deleted Agent with the same name."
	case substrate.KagentAgentNotReadable:
		return lead + ": Radar didn’t read kagent Agents in namespace " + atespace + " (" + subKagentUnreadWhy(cov, atespace) + ")."
	case substrate.KagentNoAgent:
		return lead + ": no kagent Agent in namespace " + atespace + " has a revision with this template."
	case substrate.KagentAmbiguous:
		return lead + ": " + subAgentList(k.Candidates) + " each make a template with this name."
	case substrate.KagentTemplateUnknown:
		return lead + ": kagent did not name its template."
	}
	return lead + "."
}

// subKagentTemplate is what a template is to kagent; empty for one kagent
// doesn't own.
func subKagentTemplate(k *substrate.KagentAttribution) string {
	switch {
	case k == nil:
		return ""
	case k.Kind == substrate.KagentSandbox:
		return "A kagent sandbox’s template"
	case k.Kind != substrate.KagentAgentSession || k.Agent == nil:
		return ""
	}
	which := "a current revision"
	switch {
	case k.EarlierRevision:
		which = "an earlier revision"
		if k.Revision != "" {
			which += " (" + k.Revision + ")"
		}
		which += ", before the one new sessions start on"
	case k.NewSessions:
		which = "the revision new sessions start on"
	case k.Desired:
		which = "its desired revision, not yet the one new sessions start on"
	}
	return "kagent Agent " + k.Agent.Key() + "’s template for " + which
}

// subCompactActor is an actor as a compact list shows it: a kagent session by
// its short id with what runs it beside it, anything else by its name.
func subCompactActor(name string, k *substrate.KagentActor) (label, agent string) {
	if k == nil {
		return name, ""
	}
	switch {
	case k.Kind == substrate.KagentAgentSession && k.Agent != nil:
		agent = "Agent " + k.Agent.Name
	case k.Kind == substrate.KagentSandbox:
		agent = "kagent sandbox"
	}
	return "session " + subShortSession(k.SessionID), agent
}

// subKagentUnreadWhy is why Radar couldn't read the Agents in a namespace.
func subKagentUnreadWhy(cov *integration.KindCoverage, namespace string) string {
	switch {
	case cov == nil:
		return "not read"
	case cov.State == integration.KindCoverageDenied || slices.Contains(cov.DeniedNamespaces, namespace):
		return "you can’t list them"
	case cov.State == integration.KindCoverageSyncing:
		return "still syncing"
	case cov.State == integration.KindCoverageUncached || slices.Contains(cov.UncachedNamespaces, namespace):
		return "Radar doesn’t collect them there"
	case cov.State == integration.KindCoverageError:
		return "the read failed"
	}
	return "not read"
}

// subKagentUnread is what a kagent-filtered list can't say where the Agents
// weren't read; empty when they all were.
func subKagentUnread(unread []string, cov *integration.KindCoverage) string {
	if len(unread) == 0 {
		return ""
	}
	where := make([]string, len(unread))
	for i, ns := range unread {
		where[i] = ns + " (" + subKagentUnreadWhy(cov, ns) + ")"
	}
	return "Radar couldn’t read kagent Agents in " + strings.Join(where, ", ") +
		", so a session there could be any Agent’s: counts of an Agent’s sessions are lower bounds, and a session not tied to an Agent may belong to one."
}

// subKagentCell is the Agent, a sandbox, or why neither, for a table cell.
func subKagentCell(k substrate.KagentAttribution) string {
	switch {
	case k.Kind == substrate.KagentAgentSession && k.Agent != nil:
		return k.Agent.Key()
	case k.Kind == substrate.KagentSandbox:
		return "kagent sandbox"
	}
	switch k.Reason {
	case substrate.KagentEarlierRevision:
		return "earlier revision"
	case substrate.KagentAgentNotReadable:
		return "Agent unknown"
	case substrate.KagentAmbiguous:
		return "ambiguous"
	}
	return "no Agent"
}

// --- Templates

// subGoldenReading is a template's golden snapshot as the reader should take
// it. A build no pool can run never finishes, so it reads as blocked.
func subGoldenReading(g substrate.Golden, k *substrate.KagentAttribution) subReading {
	switch g.State {
	case substrate.GoldenReady:
		return subReading{"Ready", health.LevelHealthy, "New actors start from the golden snapshot."}
	case substrate.GoldenFailed:
		if k != nil && k.Kind == substrate.KagentAgentSession && k.Agent != nil {
			return subReading{"Failed", health.LevelDegraded, "New actors without a seed tag start from a cold boot. " + subKagentGoldenStep(*k.Agent, g.Cause == substrate.CauseMemoryLimit)}
		}
		return subReading{"Failed", health.LevelDegraded, "The build failed and Substrate does not retry it: new actors not seeded from a tag start from a cold boot, not a prepared snapshot. Templates can’t be edited: recreate it to build again."}
	case substrate.GoldenDisabled:
		return subReading{"Disabled", health.LevelUnknown, "The template turns golden snapshots off: every new actor boots cold."}
	}
	if g.Blocked == substrate.GoldenBlockedNoMatchingPool {
		return subReading{"Can’t build: no pool can run it", sandboxAlert, "The build runs as an actor on a worker, and no pool’s labels match the template’s worker selector, so it retries without end. New actors can’t run either."}
	}
	return subReading{"Building", health.LevelDegraded, "Substrate is warming the template up; new actors boot cold until it is ready."}
}

// --- Pools

type subPoolRead struct {
	subReading
	// Controller: the verdict is the WorkerPool controller's.
	Controller bool
	// Kubernetes is its own phase for the WorkerPool, shown as cause or
	// context.
	Kubernetes string
}

// subPoolReading is a pool's one reading, the same in its list and on its
// page: Substrate's capacity verdict with the count behind it, in the tone of
// the finding about it, if any.
func subPoolReading(r *substrate.PoolRow, finding *substrate.Attention) subPoolRead {
	out := subPoolCapacity(r)
	if k := r.Kubernetes; k != nil {
		bad := k.Health == string(health.LevelUnhealthy)
		calm := finding == nil || finding.Severity != substrate.SeverityCritical && finding.Severity != substrate.SeverityAlert
		if bad || k.Health == string(health.LevelDegraded) && k.HealthDetail != "" && calm {
			out.Label, out.Controller = "Sandbox configuration unresolved", true
			switch k.HealthReason {
			case "SandboxConfigNotFound":
				out.Label = "Sandbox configuration missing"
			case "Provisioning stalled":
				out.Label = "Provisioning stalled"
			}
			out.Level = cond(bad, health.LevelUnhealthy, health.LevelDegraded)
			return out
		}
	}
	if finding != nil {
		out.Level = subSeverityLevel(finding.Severity)
	}
	return out
}

func subPoolCapacity(r *substrate.PoolRow) subPoolRead {
	out := subPoolRead{}
	k := r.Kubernetes
	if k != nil {
		out.Kubernetes = k.HealthReason
	}
	switch r.Capacity {
	case substrate.CapacityShort:
		out.subReading = subReading{"Short of workers", health.LevelDegraded, "Fewer workers take actors than the pool wants. New and resuming actors may wait or fail to start."}
		wanted := "?"
		if k != nil && k.Desired != nil {
			wanted = strconv.FormatInt(*k.Desired, 10)
		}
		if r.Placement != nil && r.Placement.Complete {
			out.Label += fmt.Sprintf(" · %d of %s active", r.Placement.Workers.Active, wanted)
		} else if k != nil {
			if n, ok := k.ReadyWorkers(); ok {
				out.Label += fmt.Sprintf(" · %d of %s Pods ready", n, wanted)
			}
		}
	case substrate.CapacityFull:
		// Slots are utilization, not health: only a pool that can place
		// nothing new blocks work.
		out.subReading = subReading{"No free actor slots", health.LevelDegraded, "No active worker has a free actor slot, so Substrate places no more actors in this pool. New actors whose selectors match only this pool cannot start."}
	case substrate.CapacityNoRoom:
		what := subLacking(r.Lacking)
		out.subReading = subReading{"No " + what + " left for an actor", health.LevelDegraded, "Active workers have free actor slots, but none has the " + what + " left for an actor of any template that can run on this pool, so new and resuming actors wait for a worker."}
	case substrate.CapacityFree:
		level := health.LevelUnknown
		if r.Placement != nil && r.Placement.Complete && k != nil && k.Health == string(health.LevelHealthy) {
			level = health.LevelHealthy
		}
		out.subReading = subReading{"Free actor slots", level, "At least one active worker has a free actor slot. Whether an actor fits depends on its size and its snapshot’s restore constraints."}
	default:
		out.subReading = subReading{"Unknown", health.LevelUnknown, "Neither Kubernetes nor Substrate was read well enough to say."}
	}
	return out
}

// subLacking is what a pool's free slots lack.
func subLacking(lacking string) string {
	switch lacking {
	case substrate.LackingCPU:
		return "CPU"
	case substrate.LackingMemory:
		return "memory"
	}
	return "CPU or memory"
}

// subPoolReadFailure is why a pool's read failed. Only notFound proves the
// pool is gone.
func subPoolReadFailure(err error, namespace string) string {
	code, message := errorCode(err), ""
	if err != nil {
		message = err.Error()
	}
	var ae *APIError
	forbidden := errors.As(err, &ae) && ae.Status == http.StatusForbidden
	switch {
	case code == substrateapi.CodeNotFound:
		return "There is no WorkerPool by this name, and Substrate has no workers for one."
	case code == substrateapi.CodeIncomplete:
		return "Radar can’t tell whether this pool exists: it read too little of the WorkerPools or of Substrate’s workers" + cond(message != "", " ("+message+")", "") + "."
	case code == substrateapi.CodeDenied && forbidden:
		return "Reading this WorkerPool requires get on workerpools.ate.dev in namespace " + namespace + "."
	case code == substrateapi.CodeMintDenied, code == substrateapi.CodeUserTokenRequired, code == substrateapi.CodeDenied:
		r := subTierReading(substrateapi.APITier{State: "failed", Code: code, Reason: message})
		return strings.TrimSpace(r.Detail + " " + r.NextStep)
	}
	return "Radar couldn’t read the pool from Substrate’s API" + cond(message != "", ": "+strings.TrimRight(message, "."), "") + "."
}

// --- Workers

// subWorkerReading is a worker's chip. A registration ahead of what Substrate
// reconciled is part of it, and lost sandboxes turn it red: a green "Active"
// over lost actors would say the opposite of the actors' own rows.
func subWorkerReading(state string, ws *substrate.WorkerReading, finding string) subReading {
	out := subReading{"Unknown", health.LevelUnknown, "Substrate’s state for the worker. Only active workers take new actors."}
	switch state {
	case substrate.WorkerActive:
		out.Label, out.Level = "Active", health.LevelHealthy
	case substrate.WorkerDraining:
		out.Label, out.Level = "Draining", health.LevelNeutral
	case substrate.WorkerUnavailable:
		out.Label, out.Level = "Unavailable", sandboxAlert
	}
	if ws != nil && ws.Reading != "" {
		out.Meaning = ws.Reading
	}
	if ws != nil && ws.Kind == substrate.WorkerReconciling {
		out.Label += " · reconciling"
		switch {
		case ws.Lost != nil && *ws.Lost > 0:
			out.Level = health.LevelUnhealthy
		case state == substrate.WorkerUnavailable:
			out.Level = sandboxAlert
		default:
			out.Level = health.LevelDegraded
		}
	}
	if finding != "" {
		out.Level = subSeverityLevel(finding)
	}
	return out
}

// subWorkerPod is what Kubernetes says about a worker's Pod; empty when it was
// not read. Terminating comes first: a Ready Pod being deleted is not counted
// ready.
func subWorkerPod(ready *bool, terminating bool) string {
	switch {
	case terminating:
		return "Pod terminating"
	case ready == nil:
		return ""
	case *ready:
		return "Pod ready"
	}
	return "Pod not ready"
}

// --- Memory-limit kills

// subMemoryKill is a worker's memory-limit kill of an actor's sandbox. used is
// 0 when the log does not say.
func subMemoryKill(limit, used int64) string {
	s := "the worker killed its sandbox over its memory limit of " + subBytes(limit)
	if used > 0 {
		s += " (it used " + subBytes(used) + ")"
	}
	return s
}

// subKillTiming is how long before the crash a kill was; empty when either
// time is unknown.
func subKillTiming(kill, crash time.Time) string {
	if kill.IsZero() || crash.IsZero() || crash.Before(kill) {
		return ""
	}
	return subDuration(crash.Sub(kill)) + " before this crash"
}

// subKillLineLabel is a kill line's label in the log, qualified by whether
// Radar can tie it to the crash.
func subKillLineLabel(kill time.Time, current bool, crash time.Time) string {
	if !current {
		return "memory-limit kill attempt"
	}
	if tie := subKillTiming(kill, crash); tie != "" {
		return "memory-limit kill · " + tie
	}
	return "memory-limit kill"
}

// subRecentOutput: a container line newer than this says the actor still runs,
// on a worker Substrate no longer trusts.
const subRecentOutput = 5 * time.Minute
