package nativeui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/internal/kueuequeues"
	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/resourcecontext"
	"github.com/skyhook-io/radar/pkg/schedulinginsight"
	"github.com/skyhook-io/radar/pkg/topology"
)

// What a Kueue object's own status does not say: the objects it names, the
// Workloads of a queue, and where a Workload stands in one.

type kqLive struct {
	bkReads
	uid          string
	queues       loaded[ResourceList]
	position     loaded[server.KueuePositionResponse]
	provisioning loaded[server.KueueProvisioningResponse]
	answered     string // the version of the object the reads above answer for
	at           time.Time
	works        kqWorks
}

func kqState(d *detailState) *kqLive {
	uid := str(d.read.Resource, "metadata", "uid")
	st, ok := d.live.(*kqLive)
	if !ok || st.uid != uid {
		st = &kqLive{uid: uid}
		d.live = st
	}
	st.version = bkVersion(d)
	return st
}

// due is whether the reads beside the named objects are to be made again.
func (st *kqLive) due() bool {
	if st.answered == st.version && time.Since(st.at) < bkReadEvery {
		return false
	}
	st.answered, st.at = st.version, time.Now()
	return true
}

// kqRead is what a read of a named object found. Only a read that could
// prove it says the object is gone.
type kqRead struct {
	obj     map[string]any
	missing bool
	loading bool
	denied  bool
	why     string
}

func kqReadOf(l *loaded[ResourceRead]) kqRead {
	if l.err != nil {
		return kqUnread(l.err)
	}
	if !l.ok {
		return kqRead{loading: true, why: "checking…"}
	}
	return kqRead{obj: l.data.Resource}
}

func kqUnread(err error) kqRead {
	var ae *APIError
	if !errors.As(err, &ae) {
		return kqRead{why: "the read failed"}
	}
	code := readreason.Code(ae.Code)
	if ae.Status == http.StatusNotFound {
		switch code {
		case readreason.ObjectNotFound:
			return kqRead{missing: true}
		case "":
			return kqRead{why: "this Radar can’t confirm whether it exists"}
		}
	}
	if act, _ := readreason.ActionFor(code); act == readreason.ActionUserAccess {
		return kqRead{denied: true, why: "you can’t read it"}
	}
	switch code {
	case readreason.KindSyncPending:
		return kqRead{loading: true, why: "checking…"}
	case readreason.ClusterConnecting:
		return kqRead{why: "Radar is still loading it"}
	case readreason.KindSyncTimedOut:
		return kqRead{why: "Radar’s copy is overdue"}
	case readreason.RadarForbidden, readreason.RadarCredentialsRejected:
		return kqRead{why: "Radar can’t read it"}
	case readreason.RadarKindNotCollected, readreason.RadarNamespaceNotCollected:
		return kqRead{why: "Radar doesn’t collect it"}
	case readreason.ConnectionChanged, readreason.ClusterDisconnected:
		return kqRead{why: "Radar’s connection changed"}
	case readreason.KindUnknown:
		return kqRead{why: "Radar’s API discovery doesn’t list its kind"}
	}
	return kqRead{why: "the read failed"}
}

// state is the read in a badge, by the status of the object when found.
func (r kqRead) state(status func(map[string]any) (string, Tone)) (string, Tone) {
	switch {
	case r.missing:
		return "Not found", ToneUnhealthy
	case r.loading:
		return "Checking…", ToneNeutral
	case r.obj == nil:
		return "Not read: " + r.why, ToneNeutral
	case status == nil:
		return "Found", ToneNeutral
	}
	return status(r.obj)
}

func kqCard(r kqRead, kind, ns, name string, status func(map[string]any) (string, Tone)) Card {
	text, tone := r.state(status)
	card := Card{Title: name, Badge: text, Tone: tone, Ref: &Ref{Kind: kind, Group: kqGroup, Namespace: ns, Name: name}}
	if c := conditionOf(r.obj, "Active"); str(c, "message") != "" && str(c, "status") != "True" {
		at := ""
		if kqStale(c, r.obj) {
			at = fmt.Sprintf("Reported for generation %d (now %d): ", n64(c, "observedGeneration"), kqGeneration(r.obj))
		}
		card.Lines = append(card.Lines, at+str(c, "message"))
	}
	return card
}

func kqQueueCard(r kqRead, name string) Card {
	card := kqCard(r, "ClusterQueue", "", name, kqClusterStatus)
	if r.obj == nil {
		return card
	}
	text := "Read from the ClusterQueue"
	if c := conditionOf(r.obj, "Active"); str(c, "reason") != "" && str(c, "status") != "True" {
		text += ": " + str(c, "reason") + cond(kqStale(c, r.obj), " (stale)", "")
	}
	if p := str(r.obj, "spec", "stopPolicy"); p != "" && p != "None" {
		text += " · stop policy " + p
	}
	card.Lines = slices.Insert(card.Lines, 0, text)
	return card
}

// eligibility is whether the namespace may submit to the queue. Its labels
// are read only when the queue's selector needs them.
func (st *kqLive) eligibility(a *App, queue kqRead, ns string) (string, Tone) {
	switch {
	case queue.loading:
		return "Checking the ClusterQueue…", ToneNeutral
	case queue.missing:
		return "Unknown: the ClusterQueue was not found", ToneNeutral
	case queue.obj == nil:
		return "Unknown: ClusterQueue not read (" + queue.why + ")", ToneNeutral
	}
	if !kqSelects(bkMap(queue.obj, "spec", "namespaceSelector")) {
		return kqEligible(queue.obj, nil, "")
	}
	read := kqReadOf(st.get(a, "namespaces", "", "", ns))
	switch {
	case read.loading:
		return kqEligible(queue.obj, nil, "Checking the namespace…")
	case read.missing:
		return kqEligible(queue.obj, nil, "Unknown: the Namespace was not found")
	case read.obj == nil:
		return kqEligible(queue.obj, nil, "Unknown: its labels weren’t read ("+read.why+")")
	}
	return kqEligible(queue.obj, strMap(read.obj, "metadata", "labels"), "")
}

// kqParentStopped is whether a LocalQueue is inactive only because its
// ClusterQueue was stopped on purpose. Both reports must be current: a calmer
// reading needs evidence, not the absence of any against it.
func kqParentStopped(local, queue map[string]any) bool {
	current := func(c, obj map[string]any) bool {
		return n64(c, "observedGeneration") > 0 && n64(c, "observedGeneration") == kqGeneration(obj)
	}
	own, theirs := conditionOf(local, "Active"), conditionOf(queue, "Active")
	return str(own, "status") == "False" && str(own, "reason") == "ClusterQueueIsInactive" && current(own, local) &&
		queue != nil && str(queue, "metadata", "name") == str(local, "spec", "clusterQueue") &&
		kqStopOnly(theirs, true) && strings.TrimSuffix(str(theirs, "message"), ".") == "Can't admit new workloads: is stopped" && current(theirs, queue)
}

func kqLocalLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	st, obj := kqState(d), d.read.Resource
	if name := str(obj, "spec", "clusterQueue"); name != "" {
		queue := kqReadOf(st.get(a, "clusterqueues", kqGroup, "", name))
		s := Section{Title: "ClusterQueue", Cards: []Card{kqQueueCard(queue, name)}, Lines: kqParentNote(obj, queue, name)}
		text, tone := st.eligibility(a, queue, d.namespace)
		s.Fields = []Field{inkFact("Namespace "+d.namespace, text, tone)}
		s.Note = "From ClusterQueue " + name + " namespaceSelector."
		a.overviewSection(c.Key("queue"), d, s)
	}
	st.works.draw(a, c.Key("workloads"), d, st)
}

func kqParentNote(obj map[string]any, queue kqRead, name string) []string {
	if queue.missing {
		return []string{"This LocalQueue points at a ClusterQueue that doesn't exist; Workloads submitted here can't be admitted until it does."}
	}
	if kqParentStopped(obj, queue.obj) {
		return []string{"ClusterQueue " + name + " reports Stopped (read from the ClusterQueue), so this LocalQueue's inactivity follows an intentional stop."}
	}
	if str(conditionOf(obj, "Active"), "reason") != "ClusterQueueIsInactive" || queue.loading {
		return nil
	}
	theirs := conditionOf(queue.obj, "Active")
	switch {
	case queue.denied:
		return []string{"The cause is on ClusterQueue " + name + ", which you can’t read; a cluster administrator can check it."}
	case str(theirs, "status") == "True" && !kqStale(theirs, queue.obj):
		return []string{"ClusterQueue " + name + " now reports Active; this LocalQueue’s report hasn’t caught up."}
	}
	return []string{"Inspect the ClusterQueue for the cause of its reported inactivity."}
}

func kqClusterLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	st, obj := kqState(d), d.read.Resource
	st.works.draw(a, c.Key("workloads"), d, st)

	cohort := kqCohort(obj)
	if cohort == "" {
		a.overviewSection(c.Key("cohort"), d, Section{Title: "Cohort", Lines: []string{"None: this ClusterQueue neither lends nor borrows quota."}})
	} else {
		if st.due() {
			load(a, &st.queues, func(ctx context.Context) (ResourceList, error) {
				return a.client.ListResources(ctx, "clusterqueues", kqGroup, nil)
			})
		}
		a.overviewSection(c.Key("cohort"), d, kqCohortSection(&st.queues, cohort, d.name))
	}

	groups := list(obj, "spec", "resourceGroups")
	s := Section{Title: "Resource flavors, in configured preference order"}
	for i, g := range groups {
		sub := ""
		if len(groups) > 1 {
			sub = firstNonEmpty(strings.Join(texts(g, "coveredResources"), ", "), fmt.Sprintf("Resource group %d", i+1))
		}
		for n, f := range list(g, "flavors") {
			name := str(f, "name")
			if name == "" {
				continue
			}
			card := kqCard(kqReadOf(st.get(a, "resourceflavors", kqGroup, "", name)), "ResourceFlavor", "", name, nil)
			card.Title, card.Sub = fmt.Sprintf("%d. %s", n+1, name), sub
			s.Cards = append(s.Cards, card)
		}
	}
	if len(groups) == 0 {
		s.Lines = []string{"No resource groups configured."}
	}
	a.overviewSection(c.Key("flavors"), d, s)

	checks := Section{Title: "Required admission checks"}
	for _, check := range kqRequiredChecks(obj) {
		card := kqCard(kqReadOf(st.get(a, "admissionchecks", kqGroup, "", check.name)), "AdmissionCheck", "", check.name, kqCheckStatus)
		card.Lines = slices.Insert(card.Lines, 0, cond(len(check.flavors) > 0, "Applies to flavors: "+strings.Join(check.flavors, ", "), "Applies to all flavors"))
		checks.Cards = append(checks.Cards, card)
	}
	if len(checks.Cards) > 0 {
		a.overviewSection(c.Key("checks"), d, checks)
	}
}

func kqCohortSection(l *loaded[ResourceList], cohort, self string) Section {
	s := Section{Title: "Cohort", Fields: []Field{{Label: "Name", Value: cohort, Mono: true}}}
	switch {
	case l.err != nil:
		s.Lines = append(s.Lines, "Other members not read: "+firstNonEmpty(kqUnread(l.err).why, "the read failed")+".")
	case !l.ok:
		s.Lines = append(s.Lines, "Other members not read: checking…")
	default:
		var names []string
		for _, q := range l.data.Items {
			if name := str(q, "metadata", "name"); name != self && kqCohort(q) == cohort {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		for _, n := range names {
			s.Fields = append(s.Fields, refFact("Also in this cohort", "ClusterQueue", kqGroup, "", n))
		}
		text := cond(len(names) == 0, "No other ClusterQueue names this cohort.", "")
		switch l.data.Coverage.Status {
		case resourceapi.CoverageComplete:
		case resourceapi.CoveragePartial:
			text += " Radar’s ClusterQueue list was incomplete, so there may be more."
		default:
			text += " This Radar doesn’t say whether its ClusterQueue list is complete."
		}
		if text = strings.TrimSpace(text); text != "" {
			s.Lines = append(s.Lines, text)
		}
	}
	s.Lines = append(s.Lines, "A cohort exists through the ClusterQueues that name it. Radar doesn't read Cohort objects, so a parent cohort or cohort-level quota isn't shown here.")
	return s
}

// --- Workload ---

func kqWorkloadLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	st, obj := kqState(d), d.read.Resource
	pending := schedulinginsight.KueueWorkloadEligibleForPendingPosition(bkUnstructured(obj))
	checked := bkLen(obj, "status", "admissionChecks") > 0
	if (pending || checked) && st.due() {
		st.ask(a, d, pending, checked)
	}
	if pending {
		text, note, retry := positionText(&st.position, st.uid, str(obj, "status", "requeueState", "requeueAt"), time.Now())
		a.overviewSection(c.Key("position"), d, Section{Title: "Queue Position", Lines: nonEmptyLines(text, note)})
		if retry && a.secondaryButton(c.Key("again"), "Ask Kueue again") {
			st.ask(a, d, true, false)
		}
	}
	a.overviewSection(c.Key("path"), d, st.path(a, d))
	if checked {
		a.overviewSection(c.Key("provisioning"), d, kqRequests(&st.provisioning, st.uid))
	}
}

func nonEmptyLines(lines ...string) []string {
	return slices.DeleteFunc(lines, func(l string) bool { return l == "" })
}

func (st *kqLive) ask(a *App, d *detailState, position, provisioning bool) {
	ns, name := d.namespace, d.name
	if position {
		load(a, &st.position, func(ctx context.Context) (out server.KueuePositionResponse, err error) {
			err = a.client.do(ctx, http.MethodGet, objectPath("/kueue/position", ns, name), nil, &out)
			return out, err
		})
	}
	if provisioning {
		load(a, &st.provisioning, func(ctx context.Context) (out server.KueueProvisioningResponse, err error) {
			err = a.client.do(ctx, http.MethodGet, objectPath("/kueue/provisioning", ns, name), nil, &out)
			return out, err
		})
	}
}

// path follows a Workload from its owner to the quota it holds.
func (st *kqLive) path(a *App, d *detailState) Section {
	obj, ns := d.read.Resource, d.namespace
	s := Section{Title: "Admission Path"}
	owner := kqOwner(d)
	if cluster := str(obj, "status", "clusterName"); cluster != "" {
		s.Lines = append(s.Lines, "Kueue reports cluster "+cluster+" for this Workload (status.clusterName). Radar shows this cluster only and doesn't follow that name elsewhere.")
	}
	s.Cards = append(s.Cards, owner)

	queueName, reserved := str(obj, "spec", "queueName"), str(obj, "status", "admission", "clusterQueue")
	finished := bkTrue(obj, "Finished")
	local, configured := kqRead{}, ""
	var queue kqRead
	if queueName == "" {
		s.Cards = append(s.Cards, Card{Sub: "LocalQueue", Lines: []string{"No queue name: spec.queueName is empty, so the Workload names no LocalQueue."}})
	} else {
		local = kqReadOf(st.get(a, "localqueues", kqGroup, ns, queueName))
		if configured = str(local.obj, "spec", "clusterQueue"); configured != "" {
			queue = kqReadOf(st.get(a, "clusterqueues", kqGroup, "", configured))
		}
		card := kqCard(local, "LocalQueue", ns, queueName, kqLocalStatus)
		card.Sub = "LocalQueue"
		if kqParentStopped(local.obj, queue.obj) {
			card.Tone = ToneNeutral
		}
		if local.missing {
			card.Lines = []string{"No LocalQueue " + queueName + " exists in namespace " + ns + cond(reserved != "", " now; the reservation below was made through it earlier.",
				cond(finished || dig(obj, "spec", "active") == false, ".", ". Kueue can't admit this Workload until it does."))}
		}
		s.Cards = append(s.Cards, card)

		card = Card{Sub: "ClusterQueue"}
		switch {
		case configured != "":
			card = kqQueueCard(queue, configured)
			card.Sub = "ClusterQueue"
			card.Lines = append(card.Lines, "Configured by LocalQueue "+queueName+".")
			if reserved == "" {
				text, tone := st.eligibility(a, queue, ns)
				card.Fields = []Field{inkFact("Namespace "+ns, text, tone)}
			}
		case local.obj != nil:
			card.Lines = []string{"The LocalQueue names no ClusterQueue."}
		case local.missing:
			card.Lines = []string{"None: LocalQueue " + queueName + " doesn't exist."}
		case local.loading:
			card.Lines = []string{"Checking…"}
		default:
			card.Lines = []string{"Unknown until the LocalQueue is read."}
		}
		s.Cards = append(s.Cards, card)
	}

	if reserved != "" {
		card := Card{Title: reserved, Ref: &Ref{Kind: "ClusterQueue", Group: kqGroup, Name: reserved}}
		if reserved != configured {
			card = kqQueueCard(kqReadOf(st.get(a, "clusterqueues", kqGroup, "", reserved)), reserved)
		}
		card.Sub = "Reservation"
		card.Lines = append(card.Lines, cond(finished, "Reservation recorded here (the Workload finished, so its quota was released)", "Quota reserved here"))
		if configured != "" && configured != reserved {
			card.Lines = append(card.Lines, "Reserved in "+reserved+"; LocalQueue "+queueName+", as it exists now, names "+configured+".")
		}
		s.Cards = append(s.Cards, card)
	} else {
		card := Card{Sub: "Reservation", Lines: []string{"No reservation reported."}}
		quota := conditionOf(obj, "QuotaReserved")
		if m := str(quota, "message"); str(quota, "status") == "False" && m != "" && !strings.HasPrefix(m, kqFlavorStart) {
			at := "Controller-reported on QuotaReserved: "
			if kqStale(quota, obj) {
				at = fmt.Sprintf("Controller-reported on QuotaReserved for generation %d (now %d): ", n64(quota, "observedGeneration"), kqGeneration(obj))
			}
			card.Lines = append(card.Lines, at+m)
		}
		s.Cards = append(s.Cards, card)
	}

	given := list(obj, "status", "admission", "podSetAssignments")
	for i, x := range given {
		card := Card{Sub: "Flavors"}
		if len(given) > 1 {
			card.Title = firstNonEmpty(str(x, "name"), fmt.Sprintf("PodSet %d", i+1))
		}
		flavors := strMap(x, "flavors")
		for _, resource := range slices.Sorted(maps.Keys(flavors)) {
			name := flavors[resource]
			f := refFact(resource, "ResourceFlavor", kqGroup, "", name)
			if read := kqReadOf(st.get(a, "resourceflavors", kqGroup, "", name)); read.obj == nil {
				text, _ := read.state(nil)
				f.Value += " · " + cond(finished && read.missing, "No longer exists", text)
			}
			card.Fields = append(card.Fields, f)
		}
		if len(flavors) == 0 {
			card.Lines = []string{"No flavors reported."}
		}
		s.Cards = append(s.Cards, card)
	}
	return s
}

func kqOwner(d *detailState) Card {
	var owner *topology.ResourceRef
	var cov *topology.OwnershipCoverage
	_ = json.Unmarshal([]byte(cmp.Or(string(d.read.Relationships["owner"]), "null")), &owner)
	_ = json.Unmarshal([]byte(cmp.Or(string(d.read.Relationships["ownership"]), "null")), &cov)
	card := Card{Sub: "Owner"}
	tell := func(text string) Card { card.Lines = []string{text}; return card }
	switch {
	case cov == nil:
		return tell("Owner not read here.")
	case owner != nil && owner.Name != "":
		card.Title, card.Sub = owner.Name, "Owner · "+owner.Kind
		card.Ref = &Ref{Kind: owner.Kind, Group: owner.Group, Namespace: owner.Namespace, Name: owner.Name}
		return card
	case cov.PrimaryOwnerState == "several":
		return tell("Several owner references; none is the controller.")
	case cov.UnavailableReason == string(readreason.UserForbidden):
		return tell("The owner isn't shown: your access lets you open this Workload, but not list its kind here.")
	case cov.UnavailableReason != "":
		return tell("The owner couldn't be read: " + gapReason(readreason.Code(cov.UnavailableReason)) + ".")
	}
	named := "the owner it names"
	if r := cov.OwnerRef; r != nil && r.Kind != "" && r.Name != "" {
		named = r.Kind + " " + r.Name
	}
	first := strings.ToUpper(named[:1]) + named[1:]
	switch cov.PrimaryOwnerState {
	case "gone":
		return tell(first + " no longer exists.")
	case "replaced":
		return tell(first + " was deleted and recreated; this object names the earlier one.")
	case "unknown":
		if cov.OwnerReason != "" {
			named += " (" + gapReason(readreason.Code(cov.OwnerReason)) + ")"
		}
		return tell("Couldn't check " + named + ".")
	case "withheld":
		return tell("Not visible to you.")
	case "unresolvable":
		return tell("Its owner reference can't be resolved in this cluster.")
	case "excluded":
		return tell("Its owner reference names an Event, which Radar doesn't follow as an owner.")
	}
	return tell(cond(bkLen(d.read.Resource, "metadata", "ownerReferences") > 0, "Owner not resolved.", "No owner reference: this Workload was created directly."))
}

func kqRequests(l *loaded[server.KueueProvisioningResponse], uid string) Section {
	s := Section{Title: "Provisioning Requests"}
	switch x := l.data; {
	case l.err != nil:
		s.Lines = []string{"Could not observe provisioning requests: " + l.err.Error()}
	case !l.ok || x.UID != uid:
		s.Lines = []string{"Looking for provisioning requests…"}
	case !x.Installed:
		s.Lines = []string{"The ProvisioningRequest API is not served by this cluster."}
	case len(x.Requests) == 0:
		s.Lines = []string{"No retained provisioning requests found on this cluster. A request may not be needed or may have been cleaned up. Check results above retain the controller’s explanation; requests on a MultiKueue worker cluster are not included."}
	default:
		s.Note = "Currently retained requests owned by this Workload, not a retry history. Requests may be removed after completion or eviction."
		for _, r := range x.Requests {
			if r == nil {
				continue
			}
			text, tone := kqProvisioningStatus(r.Object)
			card := Card{Title: r.GetName(), Badge: text, Tone: tone, Sub: str(r.Object, "spec", "provisioningClassName"),
				Ref: &Ref{Kind: "ProvisioningRequest", Group: "autoscaling.x-k8s.io", Namespace: r.GetNamespace(), Name: r.GetName()}}
			if r.GetDeletionTimestamp() != nil {
				card.Tags = []string{"Deleting"}
			}
			card.Lines = nonEmptyLines(kqProvisioningMessage(r.Object))
			s.Cards = append(s.Cards, card)
		}
		if x.Truncated {
			s.Lines = []string{fmt.Sprintf("Showing %d of %d retained requests, newest first.", len(x.Requests), x.Total)}
		}
	}
	return s
}

// --- The Workloads of a queue ---

type kqWorks struct {
	pages             []server.KueueQueueWorkloadsResponse
	first, next       loaded[server.KueueQueueWorkloadsResponse]
	at                time.Time
	membership, state string
	// stale: the pages shown answer for the filter before this one.
	stale  bool
	notice string
}

func (w *kqWorks) read(a *App, l *loaded[server.KueueQueueWorkloadsResponse], d *detailState, cursor string, then func()) {
	path := objectPath("/kueue/clusterqueues", d.name) + "/workloads"
	if d.item.Resource == "localqueues" {
		path = objectPath("/kueue/localqueues", d.namespace, d.name) + "/workloads"
	}
	q := url.Values{}
	for k, v := range map[string]string{"membership": w.membership, "state": w.state, "cursor": cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	loadThen(a, l, func(ctx context.Context) (out server.KueueQueueWorkloadsResponse, err error) {
		err = a.client.do(ctx, http.MethodGet, path, q, &out)
		return out, err
	}, then)
}

// restart reads the list from its first page and lets go of the later ones.
func (w *kqWorks) restart(a *App, d *detailState, uid string) {
	w.at = time.Now()
	w.next = loaded[server.KueueQueueWorkloadsResponse]{gen: w.next.gen + 1}
	w.read(a, &w.first, d, "", func() {
		// A queue made again under this name has Workloads of its own.
		if w.first.err == nil && w.first.data.Queue.UID == uid {
			w.pages, w.stale = []server.KueueQueueWorkloadsResponse{w.first.data}, false
		}
	})
}

func (w *kqWorks) more(a *App, d *detailState, uid, cursor string) {
	w.notice = ""
	w.read(a, &w.next, d, cursor, func() {
		var ae *APIError
		switch {
		case errors.As(w.next.err, &ae) && ae.Code == "kueue_cursor_invalid":
			w.notice = "The list restarted from its first page."
			w.restart(a, d, uid)
		case w.next.err == nil && w.next.data.Queue.UID == uid:
			w.pages = append(w.pages, w.next.data)
		}
	})
}

func (w *kqWorks) draw(a *App, c *ui.Context, d *detailState, st *kqLive) {
	// Later pages are not read again on their own: each was true at its moment.
	if !w.first.loading && (w.at.IsZero() || len(w.pages) <= 1 && time.Since(w.at) > bkReadEvery) {
		w.restart(a, d, st.uid)
	}
	if len(w.pages) == 0 {
		s := Section{Title: "Workloads", Lines: []string{"Reading Workloads…"}}
		if w.first.err != nil {
			s.Lines = []string{"Could not read this queue's Workloads: " + w.first.err.Error()}
		}
		a.overviewSection(c.Key("none"), d, s)
		if w.first.err != nil && a.secondaryButton(c.Key("retry"), "Retry") {
			w.restart(a, d, st.uid)
		}
		return
	}
	first, local := &w.pages[0], d.item.Resource == "localqueues"
	m := first.Workloads
	if m == nil {
		a.overviewSection(c.Key("unread"), d, Section{Title: "Workloads", Lines: kqWorksUnread(first.WorkloadsError, d.read.Resource, local)})
	} else {
		s := kqListed(m, local)
		s.Lines = slices.Insert(s.Lines, 0, nonEmptyLines(w.notice)...)
		a.overviewSection(c.Key("head"), d, s)
		w.filters(a, c.Key("filters"), d, st, m, local)
		w.rows(a, c.Key("rows"), d, st, m, local, first.Queue.ClusterQueue)
	}
	if w.first.err != nil {
		a.overviewSection(c.Key("failed"), d, Section{Lines: []string{"Could not refresh: " + w.first.err.Error()}})
	}
	if !local {
		a.overviewSection(c.Key("locals"), d, kqLocalQueues(first))
	}
}

func (w *kqWorks) filters(a *App, c *ui.Context, d *detailState, st *kqLive, m *server.KueueQueueMembers, local bool) {
	set := func(membership, state string) {
		w.membership, w.state, w.stale, w.notice = membership, state, true, ""
		w.restart(a, d, st.uid)
	}
	pill := func(key, label, tip string, n int, lower, on bool) bool {
		p := toolbarPill{label: label, tooltip: tip, count: n, on: on}
		if lower {
			p.count = -1
			if n > 0 {
				p.label += " (≥" + groupedInt(n) + ")"
			}
		}
		return a.pill(c.Key(key), p).Clicked()
	}
	if !local && m.Counts.Members > 0 {
		lower := kqLower(m, "")
		ui.Row(c.Key("membership")).Gap(6).Wrap().Children(func() {
			if pill("all", "All", "Every Workload submitted here or whose admission names this queue", m.Counts.Members, lower, w.membership == "") {
				set("", w.state)
			}
			if pill("submission", "Submitted here", "Workloads whose LocalQueue points at this ClusterQueue now", m.Counts.Submission, lower, w.membership == "submission") {
				set("submission", w.state)
			}
			if pill("reservation", "Reserved here", "Workloads whose quota reservation is recorded in this ClusterQueue, admitted or not, finished ones included", m.Counts.Reservation, kqLower(m, "reservation"), w.membership == "reservation") {
				set("reservation", w.state)
			}
		})
	}
	var states []string
	for s, n := range m.Counts.States {
		if n > 0 {
			states = append(states, s)
		}
	}
	if w.state != "" && !slices.Contains(states, w.state) {
		states = append(states, w.state)
	}
	if len(states) < 2 && w.state == "" {
		return
	}
	slices.SortFunc(states, func(x, y string) int {
		return cmp.Or(m.Counts.States[y]-m.Counts.States[x], strings.Compare(x, y))
	})
	ui.Row(c.Key("states")).Gap(6).Wrap().Children(func() {
		for _, s := range states {
			if pill(s, firstNonEmpty(kueueStates[s], s), "", m.Counts.States[s], kqLower(m, w.membership), w.state == s) {
				set(w.membership, cond(w.state == s, "", s))
			}
		}
	})
}

func (w *kqWorks) rows(a *App, c *ui.Context, d *detailState, st *kqLive, m *server.KueueQueueMembers, local bool, queue string) {
	rows := kqUnique(w.pages)
	if len(rows) == 0 {
		a.overviewSection(c.Key("empty"), d, Section{Lines: kqEmpty(m, local, w.membership != "" || w.state != "")})
		return
	}
	s := Section{}
	for _, row := range rows {
		s.Cards = append(s.Cards, kqRow(row, local, queue, time.Now()))
	}
	ui.Column(c.Key("list")).Opacity(cond[float32](w.stale, 0.6, 1)).Children(func() { a.overviewSection(c.Key("cards"), d, s) })

	showing := "Showing " + groupedInt(len(rows))
	if len(rows) > m.Matching {
		showing += "; the list changed while paging"
	} else {
		showing += " of " + cond(kqLower(m, w.membership), "≥", "") + groupedInt(m.Matching)
	}
	lines := []string{showing + " · sorted by " + cond(local, "name", "namespace and name") + ", finished last; not admission order"}
	if w.next.err != nil {
		lines = append(lines, "Could not read the next page: "+w.next.err.Error()+". Refresh to start over.")
	}
	a.overviewSection(c.Key("foot"), d, Section{Lines: lines})
	ui.Row(c.Key("buttons")).Gap(8).Children(func() {
		if (len(w.pages) > 1 || w.next.err != nil) && a.secondaryButton(c.Key("refresh"), "Refresh") {
			w.notice = ""
			w.restart(a, d, st.uid)
		}
		last := w.pages[len(w.pages)-1].Workloads
		if w.stale || last == nil || last.Next == "" || w.next.err != nil {
			return
		}
		if a.secondaryButton(c.Key("more"), cond(w.next.loading, "Loading…", "Load more")) && !w.next.loading {
			w.more(a, d, st.uid, last.Next)
		}
	})
}

// kqUnique is each member once, where it was first seen and as it was last:
// one that finishes between two pages comes again among the finished.
func kqUnique(pages []server.KueueQueueWorkloadsResponse) []server.KueueQueueWorkload {
	var out []server.KueueQueueWorkload
	for _, p := range pages {
		if p.Workloads == nil {
			continue
		}
		for _, row := range p.Workloads.Items {
			if i := slices.IndexFunc(out, func(x server.KueueQueueWorkload) bool { return x.UID == row.UID }); i >= 0 {
				out[i] = row
			} else {
				out = append(out, row)
			}
		}
	}
	return out
}

func kqPartly(cov resourceapi.Coverage) bool {
	return cov.Status == resourceapi.CoveragePartial || collectedInPart(cov)
}

// kqLower is whether counts are the least there can be. What is reserved
// depends on the Workloads alone; what was submitted also on LocalQueues.
func kqLower(m *server.KueueQueueMembers, membership string) bool {
	return kqPartly(m.Coverage) || membership != "reservation" && m.SubmissionUnresolved != nil
}

func kqBounded(n int, lower bool) string {
	switch {
	case !lower:
		return groupedInt(n)
	case n == 0:
		return "–"
	}
	return "≥" + groupedInt(n)
}

func kqNarrowed(cov resourceapi.Coverage, by string) bool {
	return slices.Contains(cov.NarrowedBy, resourceapi.Narrowing(by))
}

func kqListed(m *server.KueueQueueMembers, local bool) Section {
	text := kqBounded(m.Counts.Members, kqLower(m, ""))
	if text == "–" {
		text = "None in what Radar read"
	}
	s := Section{Title: "Workloads", Fields: []Field{kv("Listed by Radar", text)}}
	if local {
		s.Note = "Radar's read of this namespace's Workloads, finished ones included. Not the controller's count above."
	} else {
		s.Note = "Radar's read of Workloads" + cond(kqNarrowed(m.Coverage, "user_access"), " in the namespaces Radar shows you", "") + ", finished ones included. Not the controller's count above."
	}
	s.Lines = nonEmptyLines(coverageNote(m.Coverage, "Workloads"), narrowedNote(m.Coverage))
	if kqNarrowed(m.Coverage, "namespace_pin") {
		s.Lines = append(s.Lines, "Radar is pinned to one namespace (--namespace-scope); Workloads elsewhere aren't read.")
	}
	if set := m.SubmissionUnresolved; set != nil {
		where := "some namespaces"
		if set.Extent == resourceapi.ExtentAll {
			where = "any namespace it read Workloads in"
		} else if n := len(set.Names); n > 0 && n <= 3 && n == set.Count {
			where = strings.Join(set.Names, ", ")
		}
		s.Lines = append(s.Lines, "Radar couldn't read LocalQueues in "+where+", so Workloads there are listed only when their reservation names this queue.")
	}
	return s
}

func kqEmpty(m *server.KueueQueueMembers, local, filtered bool) []string {
	cov := m.Coverage
	switch {
	case filtered && m.Counts.Members > 0:
		return []string{cond(kqLower(m, ""), "No Workloads match this filter in what Radar could read.", "No Workloads match this filter.")}
	case cov.Status == resourceapi.CoveragePartial || m.SubmissionUnresolved != nil:
		return []string{"No Workloads found where Radar could read."}
	case kqNarrowed(cov, "namespace_collection"):
		return []string{"No Workloads in the namespaces Radar collects."}
	case kqNarrowed(cov, "namespace_pin"):
		return []string{"No Workloads in the namespace Radar is pinned to."}
	case kqNarrowed(cov, "user_access"):
		return []string{"No Workloads in the namespaces Radar shows you."}
	}
	out := []string{cond(local, "No Workloads are submitted to this queue.", "No Workloads belong to this queue.")}
	if !filtered && cov.Status == resourceapi.CoverageComplete && len(cov.NarrowedBy) == 0 {
		out = append(out, cond(local, "Radar read every Workload in this namespace.", "Radar read Workloads and LocalQueues in every namespace."))
	}
	return out
}

func kqRow(row server.KueueQueueWorkload, local bool, queue string, now time.Time) Card {
	card := Card{Title: row.Name, Sub: cond(local, "", row.Namespace), Ref: &Ref{Kind: "Workload", Group: kqGroup, Namespace: row.Namespace, Name: row.Name}}
	if x := row.Admission; x != nil && x.State != "" {
		card.Badge = firstNonEmpty(kueueStates[string(x.State)], string(x.State))
		card.Tone = cond(!x.Stale && x.Attention == "action_needed", ToneDegraded, ToneNeutral)
		for _, f := range []string{kqFact(x.Blocker), kqFact(x.Inactive), kqFact(x.Disruption)} {
			if f != "" {
				card.Lines = append(card.Lines, f)
				break
			}
		}
	}
	if row.Deleting {
		card.Tags = []string{"Deleting"}
	}
	text := kqMembership(row, local, queue)
	if !row.CreatedAt.IsZero() {
		text += " · created " + agoText(row.CreatedAt.Format(time.RFC3339), now)
	}
	card.Lines = slices.Insert(card.Lines, 0, text)
	return card
}

// kqMembership is how a Workload belongs to a queue, naming both queues when
// the one it was submitted to and the one holding its quota differ.
func kqMembership(row server.KueueQueueWorkload, local bool, queue string) string {
	reserved := ""
	if row.Reservation != nil {
		reserved = row.Reservation.ClusterQueue
	}
	// A finished Workload's record says where quota was reserved, not that it
	// is still held.
	finished := row.Phase == "finished" || row.Admission != nil && row.Admission.State == "finished"
	word := cond(finished, "reservation recorded", "reserved")
	var parts []string
	if local {
		switch {
		case reserved == "":
			return "No reservation"
		case queue != "" && reserved != queue:
			parts = []string{word + " in " + reserved, "this LocalQueue now points to " + queue}
		default:
			parts = []string{word + " in " + reserved}
		}
	} else {
		submitted := slices.Contains(row.Membership, kueuequeues.Submission)
		if submitted {
			parts = append(parts, "submitted through "+row.QueueName)
		}
		switch {
		case slices.Contains(row.Membership, kueuequeues.Reservation):
			parts = append(parts, word+" here")
		case reserved != "":
			parts = append(parts, word+" in "+reserved)
		default:
			parts = append(parts, "no reservation")
		}
		if !submitted && row.QueueName != "" {
			switch {
			case row.Submission != nil:
				parts = append(parts, "its LocalQueue "+row.QueueName+" now points to "+row.Submission.ClusterQueue)
			case row.LocalQueueUnread:
				parts = append(parts, "LocalQueue "+row.QueueName+" not read")
			default:
				parts = append(parts, "LocalQueue "+row.QueueName+" not found")
			}
		}
	}
	text := strings.Join(parts, " · ")
	return strings.ToUpper(text[:1]) + text[1:]
}

func kqGapUnknown(e *resourceapi.ReadError) bool {
	return e.Coverage != nil && slices.ContainsFunc(e.Coverage.Gaps, func(g resourceapi.Gap) bool {
		return g.Namespaces != nil && g.Namespaces.Extent == resourceapi.ExtentUnknown
	})
}

func kqWorksUnread(e *resourceapi.ReadError, queue map[string]any, local bool) []string {
	text := "Radar could not read Workloads for this queue."
	if e != nil {
		text = firstNonEmpty(e.Error, text)
		switch {
		case e.ErrorCode == readreason.UserNoNamespaceAccess:
			text = "You don't have access to any namespace, so Radar can't list this queue's Workloads for you."
		case e.ErrorCode != readreason.UserForbidden:
		case local:
			text = "You can't list Workloads in " + str(queue, "metadata", "namespace") + "."
		case kqGapUnknown(e):
			text = "You can't list Workloads in any namespace Radar checked; Radar couldn't list every namespace."
		default:
			text = "You can't list Workloads in any namespace Radar shows you."
		}
	}
	out := []string{text}
	count := func(k string) *int64 {
		if n, ok := num(queue, "status", k); ok {
			return &n
		}
		return nil
	}
	if r := (server.KueueQueueReportedCounts{Pending: count("pendingWorkloads"), Reserving: count("reservingWorkloads"), Admitted: count("admittedWorkloads")}); local && (r.Pending != nil || r.Reserving != nil || r.Admitted != nil) {
		out = append(out, "The controller reports "+kqReportedText(r)+" for this LocalQueue. That is Kueue's own count, not a list Radar can show you.")
	}
	return out
}

func kqReportedText(r server.KueueQueueReportedCounts) string {
	part := func(n *int64, label string) string {
		if n == nil {
			return label + " not reported"
		}
		return groupedInt(int(*n)) + " " + label
	}
	return part(r.Pending, "pending") + " · " + part(r.Reserving, "reserving") + " · " + part(r.Admitted, "admitted")
}

func kqLocalQueues(r *server.KueueQueueWorkloadsResponse) Section {
	const title = "LocalQueues pointing here"
	if e := r.LocalQueuesError; e != nil {
		text := e.Error
		if e.ErrorCode == readreason.UserForbidden {
			text = cond(kqGapUnknown(e), "You can't list LocalQueues in any namespace Radar checked; Radar couldn't list every namespace.", "You can't list LocalQueues in any namespace Radar shows you.")
		}
		return Section{Title: title, Lines: []string{text}}
	}
	q := r.LocalQueues
	if q == nil {
		return Section{}
	}
	s := Section{Title: fmt.Sprintf("%s (%s)", title, kqBounded(q.Total, kqPartly(q.Coverage))), Lines: nonEmptyLines(coverageNote(q.Coverage, "LocalQueues"))}
	if len(q.Items) == 0 {
		s.Lines = append(s.Lines, cond(q.Coverage.Status == resourceapi.CoverageComplete && len(q.Coverage.NarrowedBy) == 0,
			"No LocalQueue points at this ClusterQueue.", "None found in the namespaces Radar could read."))
	}
	for _, x := range q.Items {
		card := Card{Title: x.Namespace + "/" + x.Name, Ref: &Ref{Kind: "LocalQueue", Group: kqGroup, Namespace: x.Namespace, Name: x.Name},
			Lines: []string{"Controller reports " + kqReportedText(x.Reported)}}
		if !x.WorkloadsRead {
			card.Lines = append(card.Lines, kqGapText(x))
		}
		s.Cards = append(s.Cards, card)
	}
	if len(q.Items) < q.Total {
		s.Lines = append(s.Lines, fmt.Sprintf("Showing %d of %s.", len(q.Items), plural(q.Total, "LocalQueue", "LocalQueues")))
	}
	return s
}

func kqGapText(q server.KueueQueueLocalQueue) string {
	where := "in " + q.Namespace
	switch q.WorkloadsGap {
	case readreason.UserForbidden:
		return "You can't list Workloads " + where + ", so its Workloads aren't listed above."
	case readreason.UserPermissionCheckFailed:
		return "Radar hasn't confirmed you may list Workloads " + where + " yet; refresh to check again."
	case readreason.KindSyncPending:
		return "Workloads " + where + " are still loading."
	case readreason.KindSyncTimedOut:
		return "Workloads " + where + " haven't finished loading."
	case readreason.RadarForbidden, readreason.RadarCredentialsRejected, readreason.RadarNamespaceNotCollected:
		return "Radar's own access doesn't cover Workloads " + where + ", so its Workloads aren't listed above."
	}
	return "Radar didn't read Workloads " + where + ", so its Workloads aren't listed above."
}

func kqFact(f *resourcecontext.KueueAdmissionFact) string {
	if f == nil {
		return ""
	}
	return firstNonEmpty(f.Message, f.Reason)
}
