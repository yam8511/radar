package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	kqGroup       = "kueue.x-k8s.io"
	kqEarlier     = "Reported state describes an earlier generation"
	kqNotReported = "Not reported"
)

var kueueKinds = map[string]kindView{
	kqGroup + "/clusterqueues":                  {status: kqClusterStatus, cells: kqClusterCells, sections: kqClusterSections, ownConditions: true, live: kqClusterLive},
	kqGroup + "/localqueues":                    {status: kqLocalStatus, cells: kqLocalCells, sections: kqLocalSections, ownConditions: true, live: kqLocalLive},
	kqGroup + "/workloads":                      {status: kqWorkloadStatus, cells: kqWorkloadCells, sections: kqWorkloadSections, ownConditions: true, live: kqWorkloadLive},
	kqGroup + "/resourceflavors":                {status: kqFlavorStatus, cells: kqFlavorCells},
	kqGroup + "/admissionchecks":                {status: kqCheckStatus, cells: kqCheckCells, sections: kqCheckSections, ownConditions: true},
	"autoscaling.x-k8s.io/provisioningrequests": {status: kqProvisioningStatus, cells: kqProvisioningCells, sections: kqProvisioningSections, ownConditions: true},
}

// --- What a condition says ---

func kqGeneration(obj map[string]any) int64 { return n64(obj, "metadata", "generation") }

// kqStale is whether a condition was reported before the spec last changed.
func kqStale(c, obj map[string]any) bool {
	seen := n64(c, "observedGeneration")
	return seen > 0 && seen < kqGeneration(obj)
}

func kqActive(obj map[string]any) (string, Tone) {
	active := conditionOf(obj, "Active")
	switch str(active, "status") {
	case "True":
		return "Active", ToneHealthy
	case "False":
		return firstNonEmpty(str(active, "reason"), "Inactive"), ToneDegraded
	}
	return "Unknown", ToneNeutral
}

// kqStopOnly is whether a queue reports a stop someone asked for and nothing
// else. Kueue gives a stopped ClusterQueue the reason Stopped even when it is
// also missing a flavor; only its message lists every cause.
func kqStopOnly(c map[string]any, cluster bool) bool {
	return str(c, "status") == "False" && str(c, "reason") == "Stopped" &&
		!(cluster && strings.HasPrefix(str(c, "message"), "Can't admit new workloads: is stopped, "))
}

func kqQueueStatus(obj map[string]any, cluster bool) (string, Tone) {
	active := conditionOf(obj, "Active")
	if kqStale(active, obj) {
		return cond(str(active, "status") == "True", "Active", firstNonEmpty(str(active, "reason"), "Unknown")) + " (stale)", ToneNeutral
	}
	if kqStopOnly(active, cluster) {
		return "Stopped", ToneNeutral
	}
	return kqActive(obj)
}

func kqClusterStatus(obj map[string]any) (string, Tone) { return kqQueueStatus(obj, true) }
func kqLocalStatus(obj map[string]any) (string, Tone)   { return kqQueueStatus(obj, false) }

func kqFlavorStatus(map[string]any) (string, Tone) { return "Configured", ToneNeutral }

func kqCheckStatus(obj map[string]any) (string, Tone) {
	if kqStale(conditionOf(obj, "Active"), obj) {
		return "Stale", ToneNeutral
	}
	return kqActive(obj)
}

func kqFirstTrue(obj map[string]any, types ...string) map[string]any {
	for _, t := range types {
		if c := conditionOf(obj, t); str(c, "status") == "True" {
			return c
		}
	}
	return nil
}

func kqWorkloadCondition(obj map[string]any) map[string]any {
	return kqFirstTrue(obj, "Finished", "Evicted", "Preempted", "Admitted", "QuotaReserved")
}

func kqFailed(reason string) bool {
	return slices.Contains([]string{"Failed", "FailedToStart", "OutOfSync", "OwnerNotFound"}, reason)
}

func kqWorkloadStatus(obj map[string]any) (string, Tone) {
	c := kqWorkloadCondition(obj)
	switch typ := str(c, "type"); typ {
	case "Finished":
		if reason := str(c, "reason"); kqFailed(reason) {
			return reason, ToneUnhealthy
		}
		return typ, ToneNeutral
	case "Evicted", "Preempted":
		return typ, ToneDegraded
	case "Admitted":
		return typ, ToneHealthy
	case "QuotaReserved":
		return typ, ToneNeutral
	}
	return "Pending", ToneNeutral
}

func kqProvisioningCondition(obj map[string]any) map[string]any {
	return kqFirstTrue(obj, "Failed", "CapacityRevoked", "BookingExpired", "Provisioned", "Accepted")
}

func kqProvisioningStatus(obj map[string]any) (string, Tone) {
	c := kqProvisioningCondition(obj)
	typ := str(c, "type")
	if kqStale(c, obj) {
		return typ + " (stale)", ToneNeutral
	}
	switch typ {
	case "Failed", "CapacityRevoked":
		return typ, ToneUnhealthy
	case "Provisioned":
		return typ, ToneHealthy
	}
	return firstNonEmpty(typ, "Unknown"), ToneNeutral
}

// kqProvisioningMessage prefers what an accepted request waits for now.
func kqProvisioningMessage(obj map[string]any) string {
	c := kqProvisioningCondition(obj)
	if p := conditionOf(obj, "Provisioned"); str(c, "type") == "Accepted" && str(p, "status") == "False" && !kqStale(p, obj) && str(p, "message") != "" {
		return str(p, "message")
	}
	return str(c, "message")
}

// --- Lists ---

func kqCohort(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "cohortName"), str(obj, "spec", "cohort"))
}

func kqQueueCounts(obj map[string]any, r *Row) {
	for _, k := range []string{"pendingWorkloads", "reservingWorkloads", "admittedWorkloads"} {
		r.cells[k] = bkNumber(obj, "status", k)
	}
}

func kqClusterCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kqClusterStatus(obj))
	r.cells["cohort"] = plainCell(kqCohort(obj))
	r.cells["flavors"] = plainCell(bkNameList(kqFlavorNames(obj)))
	kqQueueCounts(obj, r)
}

func kqLocalCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kqLocalStatus(obj))
	r.cells["clusterQueue"] = plainCell(str(obj, "spec", "clusterQueue"))
	kqQueueCounts(obj, r)
}

func kqPriority(obj map[string]any) string {
	return firstNonEmpty(val(obj, "spec", "priority"), str(obj, "spec", "priorityClassRef", "name"), str(obj, "spec", "priorityClassName"))
}

func kqWorkloadCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kqWorkloadStatus(obj))
	r.cells["queueName"] = plainCell(str(obj, "spec", "queueName"))
	r.cells["admittedBy"] = plainCell(str(obj, "status", "admission", "clusterQueue"))
	r.cells["priority"] = plainCell(kqPriority(obj))
	if n, ok := num(obj, "spec", "priority"); ok {
		r.cells["priority"] = numCell(n)
	}
}

func kqFlavorCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["nodeLabels"] = bkCount(len(bkMap(obj, "spec", "nodeLabels")))
	r.cells["taints"] = bkCount(bkLen(obj, "spec", "nodeTaints"))
}

func kqCheckCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kqCheckStatus(obj))
	r.cells["controllerName"] = plainCell(str(obj, "spec", "controllerName"))
}

func kqProvisioningCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kqProvisioningStatus(obj))
	r.cells["provisioningClassName"] = plainCell(str(obj, "spec", "provisioningClassName"))
	r.cells["podSets"] = bkCount(bkLen(obj, "spec", "podSets"))
}

// --- Queues ---

func kqFlavorNames(obj map[string]any) []string {
	var names []string
	for _, g := range list(obj, "spec", "resourceGroups") {
		for _, f := range list(g, "flavors") {
			if n := str(f, "name"); n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	return names
}

// kqPolicies are the plain words for a policy value, after the descriptions
// in Kueue's CRDs. A value not listed is shown alone, never as a near one.
var kqPolicies = map[string]map[string]string{
	"stopPolicy": {
		"None":         "Not stopped by policy.",
		"Hold":         "Stopped: no new reservations; reservations are cancelled for Workloads not yet admitted, and admitted Workloads run to completion.",
		"HoldAndDrain": "Stopped and draining: no new reservations; reservations are cancelled and admitted Workloads are evicted.",
	},
	"queueingStrategy": {
		"StrictFIFO":     "By priority, then creation time; the Workload at the head that can’t be admitted blocks those behind it, even if they fit.",
		"BestEffortFIFO": "By priority, then creation time; a Workload that can’t be admitted doesn’t block those behind it that fit.",
	},
	"withinClusterQueue": {
		"Never":                     "A pending Workload never preempts Workloads in this ClusterQueue.",
		"LowerPriority":             "A pending Workload that doesn’t fit nominal quota may preempt lower-priority Workloads in this ClusterQueue.",
		"LowerOrNewerEqualPriority": "A pending Workload may preempt Workloads in this ClusterQueue with lower priority, or equal priority and newer.",
	},
	"reclaimWithinCohort": {
		"Never":         "Never preempts Workloads of other ClusterQueues in the cohort.",
		"LowerPriority": "May preempt lower-priority Workloads of cohort ClusterQueues that use more than their nominal quota.",
		"Any":           "May preempt Workloads of cohort ClusterQueues that use more than their nominal quota, regardless of priority.",
	},
	"borrowWithinCohort": {
		"Never":         "A Workload that must borrow never preempts in other cohort ClusterQueues.",
		"LowerPriority": "A Workload that must borrow may preempt lower-priority Workloads in other cohort ClusterQueues.",
	},
	"preference": {
		"BorrowingOverPreemption": "When every flavor needs borrowing or preemption, prefer borrowing.",
		"PreemptionOverBorrowing": "When every flavor needs borrowing or preemption, prefer preemption.",
	},
	"admissionMode": {
		"UsageBasedAdmissionFairSharing": "Admission fair sharing: Workloads are ordered by their LocalQueue’s recent resource usage.",
		"NoAdmissionFairSharing":         "Admission fair sharing is off for this ClusterQueue.",
	},
	"whenCanBorrow": {
		"MayStopSearch": "Stop at the first flavor where the Workload fits or fits by borrowing.",
		"TryNextFlavor": "Try the next flavor before borrowing in this one.",
	},
	"whenCanPreempt": {
		"MayStopSearch": "Stop at the first flavor where the Workload fits or fits by preempting.",
		"TryNextFlavor": "Try the next flavor before preempting in this one.",
	},
}

func kqPolicy(version, field, value string) string {
	meaning := ""
	switch {
	case version != kqGroup+"/v1beta1" && version != kqGroup+"/v1beta2":
	case version == kqGroup+"/v1beta1" && (field == "whenCanBorrow" && value == "Borrow" || field == "whenCanPreempt" && value == "Preempt"):
		meaning = kqPolicies[field]["MayStopSearch"] + " (Equivalent to MayStopSearch in newer Kueue.)"
	default:
		meaning = kqPolicies[field][value]
	}
	return firstNonEmpty(meaning, "Radar has no description of this value for "+firstNonEmpty(version, "this API version")+".")
}

func kqStaleAlert(obj map[string]any) []Section {
	active := conditionOf(obj, "Active")
	if !kqStale(active, obj) {
		return nil
	}
	return []Section{alertSection(ToneNeutral, kqEarlier, fmt.Sprintf("Active condition: generation %d; queue: generation %d. The reported state may not reflect the current specification.",
		n64(active, "observedGeneration"), kqGeneration(obj)))}
}

func kqReported(obj map[string]any, cluster bool, now time.Time) Section {
	active := conditionOf(obj, "Active")
	text, tone := kqQueueStatus(obj, cluster)
	s := Section{Title: "Reported by controller", Fields: []Field{toned("State", text, tone)}}
	if active == nil {
		s.Lines = append(s.Lines, "No Active condition reported.")
	} else {
		if reason := str(active, "reason"); !strings.HasPrefix(text, reason) {
			s.Fields = append(s.Fields, kv("Reason", reason))
		}
		if m := str(active, "message"); m != "" {
			s.Fields = append(s.Fields, kv("Message", m))
		}
		at := "Active=" + str(active, "status")
		if t := str(active, "lastTransitionTime"); t != "" {
			at += " since " + whenText(t, now)
		}
		if seen := n64(active, "observedGeneration"); seen > 0 {
			at += fmt.Sprintf(" · observed generation %d of %s", seen, firstNonEmpty(val(obj, "metadata", "generation"), "?"))
		} else {
			at += " · observed generation not reported"
		}
		s.Lines = append(s.Lines, at)
	}
	for _, k := range [][2]string{{"Pending", "pendingWorkloads"}, {"Reserving quota", "reservingWorkloads"}, {"Admitted", "admittedWorkloads"}} {
		s.Fields = append(s.Fields, kv(k[0], firstNonEmpty(val(obj, "status", k[1]), kqNotReported)))
	}
	s.Lines = append(s.Lines, "Reserving includes admitted Workloads, so these counts are not additive. Admission does not establish that Pods are running.")
	return s
}

func kqConfigured(obj map[string]any) Section {
	raw := str(obj, "spec", "stopPolicy")
	policy := firstNonEmpty(raw, "None")
	return Section{Title: "Configured", Fields: []Field{kv("Stop policy", policy+cond(raw == "", " (not set)", ""))},
		Lines: []string{kqPolicy(str(obj, "apiVersion"), "stopPolicy", policy)}}
}

type kqQuotaRow struct {
	flavor, resource                 string
	configured                       bool
	nominal, borrowLimit, lendLimit  string
	reserved, used                   string
	borrowedReservation, borrowedUse string
}

func kqQuotaRows(obj map[string]any, cluster bool) []*kqQuotaRow {
	var rows []*kqQuotaRow
	row := func(flavor, resource string) *kqQuotaRow {
		for _, r := range rows {
			if r.flavor == flavor && r.resource == resource {
				return r
			}
		}
		r := &kqQuotaRow{flavor: flavor, resource: resource}
		rows = append(rows, r)
		return r
	}
	if cluster {
		for _, g := range list(obj, "spec", "resourceGroups") {
			for _, f := range list(g, "flavors") {
				for _, q := range list(f, "resources") {
					r := row(str(f, "name"), str(q, "name"))
					r.configured, r.nominal, r.borrowLimit, r.lendLimit = true, val(q, "nominalQuota"), val(q, "borrowingLimit"), val(q, "lendingLimit")
				}
			}
		}
	}
	for _, f := range list(obj, "status", "flavorsReservation") {
		for _, q := range list(f, "resources") {
			r := row(str(f, "name"), str(q, "name"))
			r.reserved, r.borrowedReservation = val(q, "total"), val(q, "borrowed")
		}
	}
	usage := "flavorsUsage"
	if !cluster && str(obj, "apiVersion") == kqGroup+"/v1beta1" {
		usage = "flavorUsage"
	}
	for _, f := range list(obj, "status", usage) {
		for _, q := range list(f, "resources") {
			r := row(str(f, "name"), str(q, "name"))
			r.used, r.borrowedUse = val(q, "total"), val(q, "borrowed")
		}
	}
	return rows
}

func kqQuota(obj map[string]any, cluster bool) Section {
	cohort := cluster && kqCohort(obj) != ""
	s := Section{Title: cond(cluster, "Quota by Flavor", "Quota Accounting"),
		Note: "Reserved and admitted usage are quota accounting from resource requests, not measured utilization. Admitted usage is included in reservations." +
			cond(cohort, " Nominal quota is not a hard ceiling when borrowing is available.", "")}
	rows := kqQuotaRows(obj, cluster)
	if len(rows) == 0 {
		s.Lines = []string{cond(cluster, "No quota configuration or accounting reported.", "No quota accounting reported.")}
		return s
	}
	told := func(v string) string { return firstNonEmpty(v, kqNotReported) }
	g := &Grid{Columns: []string{"Flavor", "Resource", "Reserved", "Admitted usage"}, Links: map[[2]int]Ref{}}
	if cluster {
		g.Columns = slices.Insert(g.Columns, 2, "Nominal")
	}
	for i, r := range rows {
		cells := []string{r.flavor, r.resource, told(r.reserved), told(r.used)}
		if cluster {
			cells = slices.Insert(cells, 2, told(r.nominal))
			if !r.configured {
				cells[1] += " (Not in current configuration)"
			}
		}
		g.Rows = append(g.Rows, cells)
		if r.flavor != "" {
			g.Links[[2]int{i, 0}] = Ref{Kind: "ResourceFlavor", Group: kqGroup, Name: r.flavor}
		}
		var more []string
		if cohort && r.configured {
			if r.borrowLimit != "" {
				more = append(more, "Borrowing limit: "+r.borrowLimit)
			}
			if r.lendLimit != "" {
				more = append(more, "Lending limit: "+r.lendLimit)
			}
		}
		if cluster && (firstNonEmpty(r.borrowedReservation, "0") != "0" || firstNonEmpty(r.borrowedUse, "0") != "0") {
			more = append(more, "Borrowed reservation: "+told(r.borrowedReservation), "Borrowed admitted usage: "+told(r.borrowedUse))
		}
		if len(more) > 0 {
			s.Lines = append(s.Lines, r.flavor+" "+r.resource+": "+strings.Join(more, " · "))
		}
	}
	s.Grid = g
	return s
}

func kqQueueConditions(obj map[string]any, cluster bool) []Section {
	return bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		switch {
		case kqStale(c, obj) || str(c, "type") != "Active":
		case str(c, "status") == "True":
			return ToneHealthy, true
		case str(c, "status") == "False" && !kqStopOnly(c, cluster):
			return ToneDegraded, true
		}
		return ToneNeutral, true
	})
}

func kqLocalSections(obj map[string]any, now time.Time) []Section {
	configured := kqConfigured(obj)
	queue := refFact("ClusterQueue", "ClusterQueue", kqGroup, "", str(obj, "spec", "clusterQueue"))
	if queue.Value == "" {
		queue.Value = "No ClusterQueue reference reported."
	}
	configured.Fields = append(configured.Fields, queue)
	out := append(kqStaleAlert(obj), kqReported(obj, false, now), configured, kqQuota(obj, false))
	return append(out, kqQueueConditions(obj, false)...)
}

func kqClusterSections(obj map[string]any, now time.Time) []Section {
	out := append(kqStaleAlert(obj), kqReported(obj, true, now), kqConfigured(obj), kqQuota(obj, true), kqAdmissionPolicy(obj))
	return append(out, kqQueueConditions(obj, true)...)
}

func kqAdmissionPolicy(obj map[string]any) Section {
	spec := bkMap(obj, "spec")
	version, cohort := str(obj, "apiVersion"), kqCohort(obj) != ""
	selector := "No namespaces eligible (namespaceSelector not set)"
	if sel := bkMap(spec, "namespaceSelector"); sel != nil {
		selector = cond(kqSelects(sel), selectorText(sel), "All namespaces ({})")
	}
	s := Section{Title: "Admission Policy", Fields: []Field{kv("Eligible namespaces", selector)}}
	policy := func(label, field string, path ...string) {
		if v := val(spec, path...); v != "" {
			s.Fields = append(s.Fields, kv(label, v+": "+kqPolicy(version, field, v)))
		}
	}
	plain := func(label, v string) { s.Fields = append(s.Fields, nonEmpty(kv(label, v))...) }
	policy("Queueing strategy", "queueingStrategy", "queueingStrategy")
	policy("Preemption within queue", "withinClusterQueue", "preemption", "withinClusterQueue")
	if cohort {
		policy("Reclaim within cohort", "reclaimWithinCohort", "preemption", "reclaimWithinCohort")
		policy("Borrow with preemption", "borrowWithinCohort", "preemption", "borrowWithinCohort", "policy")
		plain("Preemption priority threshold", val(spec, "preemption", "borrowWithinCohort", "maxPriorityThreshold"))
		policy("Flavor when borrowing", "whenCanBorrow", "flavorFungibility", "whenCanBorrow")
	}
	policy("Flavor when preempting", "whenCanPreempt", "flavorFungibility", "whenCanPreempt")
	policy("Flavor preference", "preference", "flavorFungibility", "preference")
	policy("Admission fair sharing", "admissionMode", "admissionScope", "admissionMode")
	plain("Fair sharing weight", val(spec, "fairSharing", "weight"))
	plain("Reported weighted share", val(obj, "status", "fairSharing", "weightedShare"))
	s.Lines = []string{"Values include any defaults the API server filled in."}
	if cohort {
		s.Lines = append(s.Lines, "Absent an explicit limit, borrowing has no configured cap and all nominal quota may be lent. Borrowing depends on available cohort quota; a borrowing limit does not guarantee capacity. Reported borrowed amounts are already included in their totals.")
	}
	return s
}

// kqSelects is whether a selector has terms; one without any takes everything.
func kqSelects(sel map[string]any) bool {
	return len(strMap(sel, "matchLabels")) > 0 || bkLen(sel, "matchExpressions") > 0
}

// kqEligible is whether a namespace may submit to a ClusterQueue, by the
// queue's selector. Labels are nil when they were not read, with why.
func kqEligible(queue map[string]any, labels map[string]string, why string) (string, Tone) {
	sel := bkMap(queue, "spec", "namespaceSelector")
	switch {
	case sel == nil:
		return "Not eligible: the ClusterQueue sets no namespaceSelector, so no namespace matches", ToneUnhealthy
	case !kqSelects(sel):
		return "Eligible: the selector is empty ({}), so every namespace matches", ToneHealthy
	}
	known := []string{"In", "NotIn", "Exists", "DoesNotExist"}
	match := true
	for k, v := range strMap(sel, "matchLabels") {
		got, ok := labels[k]
		match = match && ok && got == v
	}
	for _, e := range list(sel, "matchExpressions") {
		op := str(e, "operator")
		if !slices.Contains(known, op) {
			return "Unknown: the selector uses operator " + firstNonEmpty(op, "(none)") + ", which Radar doesn't evaluate", ToneNeutral
		}
		got, ok := labels[str(e, "key")]
		in := ok && slices.Contains(texts(e, "values"), got)
		switch op {
		case "In":
			match = match && in
		case "NotIn":
			match = match && !in
		case "Exists":
			match = match && ok
		default:
			match = match && !ok
		}
	}
	switch {
	case labels == nil:
		return why, ToneNeutral
	case match:
		return "Eligible: its labels match the selector", ToneHealthy
	}
	return "Not eligible: its labels don’t match the selector", ToneUnhealthy
}

type kqRequiredCheck struct {
	name    string
	flavors []string
}

func kqRequiredChecks(obj map[string]any) []kqRequiredCheck {
	var out []kqRequiredCheck
	if str(obj, "apiVersion") == kqGroup+"/v1beta1" {
		for _, n := range texts(obj, "spec", "admissionChecks") {
			out = append(out, kqRequiredCheck{name: n})
		}
	}
	for _, c := range list(obj, "spec", "admissionChecksStrategy", "admissionChecks") {
		out = append(out, kqRequiredCheck{str(c, "name"), texts(c, "onFlavors")})
	}
	return slices.DeleteFunc(out, func(c kqRequiredCheck) bool { return c.name == "" })
}
