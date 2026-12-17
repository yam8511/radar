package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourcecontext"
)

// What Kueue decided about a Job, a JobSet or a RayJob
// (packages/k8s-ui/src/components/resources/KueueAdmissionSection.tsx).

type kueueView struct {
	uid       string
	admission loaded[server.KueueAdmissionResponse]
	positions map[string]*loaded[server.KueuePositionResponse] // by Workload uid
	waiting   bool
}

func admittedKind(item KindItem) bool {
	return item.Group == "batch" && item.Kind == "Job" || item.Group == "jobset.x-k8s.io" && item.Kind == "JobSet" ||
		item.Group == "ray.io" && item.Kind == "RayJob"
}

// kueueHint is what the object itself says about who runs it: whether Kueue
// is named, whether another controller runs it, and whether it ended.
func kueueHint(item KindItem, obj map[string]any) (hinted, external, ended bool) {
	own := map[string]string{"Job": "kubernetes.io/job-controller", "RayJob": "ray.io/kuberay-operator", "JobSet": "jobset.sigs.k8s.io/jobset-controller"}[item.Kind]
	by := str(obj, "spec", "managedBy")
	external = by != "" && by != own
	labels, notes := strMap(obj, "metadata", "labels"), strMap(obj, "metadata", "annotations")
	const prebuilt = "kueue.x-k8s.io/prebuilt-workload-name"
	hinted = labels["kueue.x-k8s.io/queue-name"] != "" || labels[prebuilt] != "" || notes[prebuilt] != "" ||
		by == "kueue.x-k8s.io/multikueue" || item.Kind == "JobSet" && external
	for _, typ := range []string{"Complete", "Failed"} {
		ended = ended || str(conditionOf(obj, typ), "status") == "True"
	}
	if item.Kind == "RayJob" {
		ended = ended || slices.Contains([]string{"Complete", "Failed", "ValidationFailed"}, str(obj, "status", "jobDeploymentStatus"))
	}
	return hinted, external, ended
}

func (a *App) loadKueue(d *detailState) {
	uid := str(d.read.Resource, "metadata", "uid")
	if !admittedKind(d.item) || d.namespace == "" || uid == "" {
		return
	}
	if d.kueue == nil || d.kueue.uid != uid {
		d.kueue = &kueueView{uid: uid, positions: map[string]*loaded[server.KueuePositionResponse]{}}
	}
	v := d.kueue
	if v.admission.loading {
		return
	}
	loadThen(a, &v.admission, func(ctx context.Context) (server.KueueAdmissionResponse, error) {
		var out server.KueueAdmissionResponse
		err := a.client.do(ctx, http.MethodGet, objectPath("/kueue/admission", d.item.Resource, d.namespace, d.name), groupQuery(d.item.Group), &out)
		return out, err
	}, func() {
		if a.detail != d || d.kueue != v {
			return
		}
		if v.admission.err != nil {
			log.Printf("[nativeui] Failed to read the Kueue admission of %s %s/%s: %v", d.item.Kind, d.namespace, d.name, v.admission.err)
		}
		for _, w := range v.workloads() {
			if k, _ := kueueOf(&w); k != nil && k.Phase == resourcecontext.KueuePhasePending && (k.Active == nil || *k.Active) {
				a.loadPosition(v, w.Namespace, w.Name, w.UID)
			}
		}
		a.followKueue(d, v)
	})
}

func (a *App) loadPosition(v *kueueView, ns, name, uid string) {
	l := v.positions[uid]
	if l == nil {
		l = &loaded[server.KueuePositionResponse]{}
		v.positions[uid] = l
	}
	if l.loading {
		return
	}
	load(a, l, func(ctx context.Context) (server.KueuePositionResponse, error) {
		var out server.KueuePositionResponse
		err := a.client.do(ctx, http.MethodGet, objectPath("/kueue/position", ns, name), nil, &out)
		return out, err
	})
}

// followKueue reads the admission again while it can still change.
func (a *App) followKueue(d *detailState, v *kueueView) {
	if s := errorStatus(v.admission.err); v.waiting || s >= 400 && s < 500 || v.admission.ok && !v.admission.data.Installed {
		return
	}
	hinted, _, ended := kueueHint(d.item, d.read.Resource)
	slow := d.item.Kind != "JobSet" && (ended || !hinted && len(v.workloads()) == 0)
	v.waiting = true
	time.AfterFunc(runsEvery[cond(slow, 0, 1)], func() {
		a.post(func() {
			v.waiting = false
			if a.detail == d && d.kueue == v && a.conn.State == "connected" {
				a.loadKueue(d)
			}
		})
	})
}

// workloads are those that answer for this instance of the object.
func (v *kueueView) workloads() []server.KueueAdmissionWorkload {
	if v == nil || !v.admission.ok || v.admission.data.UID != v.uid {
		return nil
	}
	return v.admission.data.Workloads
}

// managed is whether Kueue, rather than a person, may hold the object.
func (v *kueueView) managed(obj map[string]any) bool {
	return strMap(obj, "metadata", "labels")["kueue.x-k8s.io/queue-name"] != "" || v != nil && v.admission.err == nil && len(v.workloads()) > 0
}

func kueueOf(w *server.KueueAdmissionWorkload) (*resourcecontext.KueueScheduling, *resourcecontext.SchedulingObservation) {
	if w.Scheduling == nil {
		return nil, nil
	}
	for i := range w.Scheduling.Observations {
		if o := &w.Scheduling.Observations[i]; o.Kueue != nil {
			return o.Kueue, o
		}
	}
	return nil, nil
}

var kueueStates = map[string]string{
	"finished": "Finished", "admitted": "Admitted", "quota_reserved": "Quota reserved", "deactivated": "Deactivated",
	"deactivated_by_kueue": "Deactivated by Kueue", "deactivation_pending": "Deactivating", "on_hold": "On hold",
	"no_decision": "Awaiting evaluation", "insufficient_quota": "Waiting for quota", "exceeds_quota": "Too large for the flavors tried",
	"no_matching_flavor": "No fit among the flavors tried", "resource_unavailable": "Resource not in the queue",
	"topology_placement_failed": "Topology placement failed", "waiting_for_preemption": "Waiting for preempted workloads",
	"preemption_gated": "Preemption gated", "admission_gated": "Admission gated", "namespace_not_eligible": "Namespace not eligible",
	"local_queue_missing": "LocalQueue missing", "local_queue_inactive": "LocalQueue inactive", "cluster_queue_missing": "ClusterQueue missing",
	"cluster_queue_inactive": "ClusterQueue inactive", "admission_check_rejected": "Admission check rejected",
	"admission_checks_pending": "Waiting for admission checks", "topology_assignment_pending": "Waiting for topology assignment",
	"waiting_for_pods_ready": "Waiting for admitted workloads to start", "requeue_backoff": "Waiting to requeue",
	"dra_resources_unresolved": "DRA resources unresolved", "invalid_workload": "Invalid workload", "assignment_error": "Assignment error",
	"scheduling_simulation_failed": "Scheduling simulation failed", "unrecognized": "Unclassified reason", "preempted": "Preempted",
	"pods_ready_timeout": "Pods not ready in time", "evicted": "Evicted",
}

var kueueHints = map[string]string{
	"exceeds_quota":            "In its last attempt, Kueue found the requests too large for every flavor it tried. If the queue has no larger flavor, reduce them or ask an admin to raise its quota.",
	"no_matching_flavor":       "In its last attempt, no flavor Kueue tried fits the Workload's node selectors, tolerations or topology, or the flavor an earlier slice was admitted to.",
	"resource_unavailable":     "The ClusterQueue has no quota for a resource the job requests. If the request is required, use a queue that offers it or ask an admin to add quota. Remove it only if unintended.",
	"namespace_not_eligible":   "The ClusterQueue does not accept this namespace. Use another LocalQueue, or ask an admin.",
	"local_queue_missing":      "Check the job's queue name, or ask an admin to create the LocalQueue.",
	"cluster_queue_missing":    "The LocalQueue points at a ClusterQueue that doesn't exist or is being deleted. An admin needs to restore it or repoint the LocalQueue.",
	"local_queue_inactive":     "The LocalQueue may be stopped on purpose or misconfigured. Its status says which.",
	"cluster_queue_inactive":   "The ClusterQueue may be stopped on purpose or misconfigured. Its status says which.",
	"admission_check_rejected": "An admission check rejected the Workload. Kueue usually deactivates it next.",
	"deactivation_pending":     "Kueue is deactivating the Workload. It will not be admitted until reactivated.",
	"deactivated_by_kueue":     "Kueue deactivated this Workload. Fix the cause it reports, then set it active again to retry.",
	"invalid_workload":         "Kueue rejects the job's resource requests. Fix them and resubmit.",
}

var kueuePhases = map[resourcecontext.KueuePhase]string{
	resourcecontext.KueuePhasePending: "Pending admission", "quota_reserved": "Quota reserved", "admitted": "Admitted", "finished": "Finished",
}

// admissionText is one observation in the words of the Admission card.
type admissionText struct {
	phase, reason, hint, main, since string
	phaseTone, reasonTone            Tone
	inactive                         bool
	outcome                          string
	staleNote, aside                 string
	fact                             *resourcecontext.KueueAdmissionFact
}

func staleCondition(c *resourcecontext.ConditionSummary, gen int64) bool {
	return c != nil && c.ObservedGeneration != 0 && gen != 0 && c.ObservedGeneration < gen
}

func admissionOf(o *resourcecontext.SchedulingObservation, now time.Time) admissionText {
	k, main := o.Kueue, o.PrimaryCondition
	var st *resourcecontext.KueueAdmissionState
	out := admissionText{phase: "Admission"}
	if k != nil {
		st = k.Admission
		out.phase, out.outcome = cmp.Or(kueuePhases[k.Phase], string(k.Phase)), string(k.Outcome)
		out.inactive = st == nil && k.Active != nil && !*k.Active
	}
	stale := staleCondition(main, o.SubjectGeneration)
	if st != nil {
		stale = st.Stale
	}
	switch {
	case stale || o.Decision == "unknown":
	case k != nil && k.Phase == "finished":
		out.phaseTone = map[string]Tone{"failed": ToneUnhealthy, "succeeded": ToneHealthy}[out.outcome]
	case st != nil:
		out.phaseTone = cond(string(st.State) == "admitted", ToneHealthy, ToneNeutral)
	default:
		out.phaseTone = cond(o.Decision == "satisfied", ToneHealthy, ToneDegraded)
	}
	mainReason := ""
	if main != nil {
		mainReason = main.Reason
	}
	if st == nil {
		switch {
		case o.Decision == "held" && !out.inactive:
			out.aside = "Admission held"
		case o.Decision == "unknown":
			out.aside = "Admission unknown"
		}
		if stale {
			out.staleNote = fmt.Sprintf("Stale evidence: condition generation %d; Workload generation %d.", main.ObservedGeneration, o.SubjectGeneration)
		}
	} else {
		code := string(st.State)
		other := ""
		if code == "unrecognized" && st.Blocker != nil {
			other = st.Blocker.Reason
		}
		phaseState := code == "admitted" || code == "quota_reserved" || code == "finished"
		if !phaseState && !(code == "unrecognized" && other == mainReason) {
			out.reason = cmp.Or(kueueStates[code], code)
			if other != "" {
				out.reason = "Kueue: " + other
			}
			out.reasonTone = cond(!st.Stale && string(st.Attention) == "action_needed", ToneDegraded, ToneNeutral)
		}
		if st.Inactive != nil && k.Phase == resourcecontext.KueuePhasePending {
			out.phase = ""
		}
		if !st.Stale {
			out.hint = kueueHints[code]
			if code == "deactivated" && string(st.Attention) == "unknown" {
				out.hint = "The Workload doesn't say whether Kueue or a person deactivated it. The earlier eviction it still reports may or may not be why."
			}
		}
		for _, f := range []*resourcecontext.KueueAdmissionFact{st.Inactive, st.Blocker, st.Disruption} {
			if f != nil && string(f.Code) == code {
				told := main != nil && f.Name == main.Type || slices.ContainsFunc(o.Disruptions, func(c resourcecontext.ConditionSummary) bool { return c.Type == f.Name })
				if out.reason != "" && string(f.Source) == "condition" && !told {
					out.fact = f
				}
				break
			}
		}
		if st.Stale {
			out.staleNote = "Reported before the Workload's spec last changed; it may not reflect the current spec."
		} else if staleCondition(main, o.SubjectGeneration) {
			out.staleNote = "The " + cond(out.fact != nil, "condition in Technical details", "condition below") + " was reported before the Workload's spec last changed."
		}
	}
	switch {
	case out.fact != nil:
		f := out.fact
		out.main = f.Name + cond(f.Reason != "", " · "+f.Reason, "") + cond(f.Message != "", ": "+f.Message, "")
		if f.Since != "" {
			out.since = f.Name + " since " + agoText(f.Since, now)
		}
	case main == nil:
		out.main = "No primary admission condition reported."
	default:
		out.main = cmp.Or(main.Message, cond(main.Reason != "", main.Reason+" · ", "")+main.Type+"="+main.Status)
		if main.LastTransitionTime != "" {
			out.since = main.Type + "=" + main.Status + " since " + agoText(main.LastTransitionTime, now)
		}
	}
	return out
}

func agoText(value string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	if now.Sub(t) < time.Second {
		return "just now"
	}
	return Age(t, now) + " ago"
}

func conditionLabel(c resourcecontext.ConditionSummary) string {
	pick := func(yes, no string) string {
		return cond(c.Status == "True", yes, cond(c.Status == "False", no, c.Status))
	}
	switch c.Type {
	case "PodsReady":
		return "Pods ready: " + pick("yes", "no")
	case "WaitingForReplacementPods":
		return "Replacement Pods: " + pick("waiting", "not waiting")
	case "DeactivationTarget":
		if c.Status == "True" {
			return "Deactivation requested"
		}
	case "Evicted", "Preempted":
		if c.Status == "True" {
			return c.Type
		}
	}
	return c.Type + "=" + c.Status
}

// secondary are the conditions beside the main one: those that say nothing
// is wrong come apart, for the technical details.
func secondary(o *resourcecontext.SchedulingObservation) (disruptions, readiness, fine []resourcecontext.ConditionSummary) {
	seen := map[string]bool{}
	if o.PrimaryCondition != nil {
		seen[o.PrimaryCondition.Type] = true
	}
	add := func(c *resourcecontext.ConditionSummary, disruption bool) {
		if c == nil || seen[c.Type] {
			return
		}
		seen[c.Type] = true
		good := c.Type == "PodsReady" && c.Status == "True" || c.Type == "WaitingForReplacementPods" && c.Status == "False"
		switch {
		case good && !staleCondition(c, o.SubjectGeneration):
			fine = append(fine, *c)
		case disruption:
			disruptions = append(disruptions, *c)
		default:
			readiness = append(readiness, *c)
		}
	}
	for i := range o.Disruptions {
		add(&o.Disruptions[i], true)
	}
	if o.Kueue != nil {
		add(o.Kueue.PodsReady, false)
		add(o.Kueue.WaitingForReplacementPods, false)
	}
	return disruptions, readiness, fine
}

func queueRoles(q resourcecontext.SchedulingQueue) string {
	var roles []string
	for _, r := range q.Roles {
		roles = append(roles, string(r))
	}
	s := []rune(strings.Join(roles, " + "))
	if len(s) > 0 {
		s[0] = unicode.ToUpper(s[0])
	}
	return string(s) + " queue"
}

// positionText is where Kueue says a pending Workload stands, what to know
// about that answer, and whether asking again may help.
func positionText(l *loaded[server.KueuePositionResponse], uid, requeueAt string, now time.Time) (text, note string, retry bool) {
	if l == nil || !l.ok {
		if l != nil && l.err != nil {
			return "Couldn't ask Kueue: " + l.err.Error(), "", true
		}
		return "Asking Kueue…", "", false
	}
	r := l.data
	if r.UID != uid {
		return "Waiting for a current answer", "", false
	}
	x := r.Position
	if !r.Eligible || x == nil {
		return "No pending position to look up for the current Workload state.", "", false
	}
	queue := "LocalQueue " + cmp.Or(x.LocalQueue, "(unnamed)")
	read := agoText(x.ReadAt, now)
	switch x.Status {
	case "listed":
		ahead := func(n *int32) int32 {
			if n == nil {
				return 1
			}
			return *n + 1
		}
		text = fmt.Sprintf("#%d in %s · #%d in its ClusterQueue", ahead(x.AheadInLocalQueue), queue, ahead(x.AheadInClusterQueue))
		note = "Kueue's pending order, read " + read + ". Not a promise of admission order or a start time."
		if at, err := time.Parse(time.RFC3339, requeueAt); err == nil && at.After(now) {
			note += " Kueue won't try to admit it again before " + at.Local().Format("Jan 2, 3:04:05 PM") + "."
		}
	case "not_listed":
		text = "Not in Kueue's pending list for " + queue
		note = "Read " + read + ". It may have been admitted or deactivated since, or Kueue hasn't picked it up yet."
	case "limit_reached":
		rows := 0
		if x.Rows != nil {
			rows = *x.Rows
		}
		text = fmt.Sprintf("Not among the first %s Workloads Kueue listed for %s", groupedInt(rows), queue)
		note = "Read " + read + ". Its position is unknown."
	case "queue_unknown":
		return cmp.Or(x.Message, "Kueue doesn't know "+queue+"."), "", true
	case "no_local_queue":
		return "No LocalQueue named, so Kueue holds no position for it.", "", false
	case "not_served":
		return "Radar's API discovery didn't find Kueue's visibility API (visibility.kueue.x-k8s.io).", "", true
	case "unsupported":
		return cmp.Or(x.Message, "Kueue serves its visibility API only at versions Radar doesn't read."), "", false
	case "unavailable":
		act, _ := readreason.ActionFor(x.Code)
		return cmp.Or(x.Message, "Radar couldn't get Kueue's answer."), "", act == readreason.ActionRetry
	default:
		return "Radar reported a position status this view doesn't know: " + string(x.Status), "", false
	}
	if l.err != nil {
		note = "Couldn't refresh · " + note
		retry = true
	}
	return text, note, retry
}
