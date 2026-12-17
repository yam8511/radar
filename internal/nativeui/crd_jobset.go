package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/jobset"
)

var jobSetKinds = map[string]kindView{
	"jobset.x-k8s.io/jobsets":                   {status: jobSetStatus, cells: jobSetCells, sections: jobSetSections, ownConditions: true},
	"leaderworkerset.x-k8s.io/leaderworkersets": {status: lwsStatus, cells: lwsCells},
}

func lwsStatus(obj map[string]any) (string, Tone) {
	switch {
	case condition(obj, "Available") == "True":
		return "Available", ToneHealthy
	case condition(obj, "UpdateInProgress") == "True":
		return "Updating", ToneDegraded
	case condition(obj, "Progressing") == "True":
		return "Progressing", ToneDegraded
	case condition(obj, "Available") == "False":
		return firstNonEmpty(str(conditionOf(obj, "Available"), "reason"), "Unavailable"), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func lwsCells(obj map[string]any, r *Row, _ time.Time) {
	ready, want := n64(obj, "status", "readyReplicas"), bkOr(obj, 1, "spec", "replicas")
	r.cells[colStatus] = badgeCell(lwsStatus(obj))
	r.cells["replicas"] = numCell(want)
	r.cells["size"] = numCell(bkOr(obj, 1, "spec", "leaderWorkerTemplate", "size"))
	r.cells["ready"] = plainCell(fmt.Sprintf("%d/%d", ready, want)).sortNum(ratioOf(ready, want))
	r.cells["updated"] = numCell(n64(obj, "status", "updatedReplicas"))
}

func jobSetStatus(obj map[string]any) (string, Tone) {
	// The lifecycle rule knows v1alpha2 only, as its controller does.
	state := jobset.Lifecycle(bkUnstructured(obj))
	switch state.Phase {
	case jobset.PhaseFinished:
		if state.Outcome == jobset.OutcomeFailed {
			return firstNonEmpty(state.Reason, "Failed"), ToneUnhealthy
		}
		return "Completed", ToneNeutral
	case jobset.PhaseSuspended:
		// Kueue suspends what is submitted to a LocalQueue until it is admitted.
		if strMap(obj, "metadata", "labels")["kueue.x-k8s.io/queue-name"] != "" {
			return "Held by Kueue", ToneNeutral
		}
		return "Suspended", ToneNeutral
	case jobset.PhasePending:
		return "Pending", ToneNeutral
	case jobset.PhaseActive:
		switch state.Condition {
		case "StartupPolicyInProgress":
			return "Starting", ToneDegraded
		case "RestartingJobSet":
			return "Restarting", ToneDegraded
		}
		return "Active", ToneNeutral
	}
	return "Unknown", ToneNeutral
}

func jobSetCells(obj map[string]any, r *Row, _ time.Time) {
	sum := func(field string) listCell {
		n := int64(0)
		for _, s := range list(obj, "status", "replicatedJobsStatus") {
			n += n64(s, field)
		}
		return numCell(n)
	}
	r.cells[colStatus] = badgeCell(jobSetStatus(obj))
	r.cells["replicatedJobs"] = plainCell("")
	if n := bkLen(obj, "spec", "replicatedJobs"); n > 0 {
		r.cells["replicatedJobs"] = numCell(int64(n))
	}
	r.cells["ready"] = sum("ready")
	r.cells["succeeded"] = sum("succeeded")
	r.cells["failed"] = sum("failed")
	r.cells["restarts"] = numCell(n64(obj, "status", "restarts"))
}

func jobSetConditionTone(c map[string]any) (Tone, bool) {
	on := str(c, "status") == "True"
	if !on && str(c, "status") != "False" {
		return ToneNeutral, true
	}
	switch str(c, "type") {
	case "Failed":
		return cond(on, ToneUnhealthy, ToneHealthy), true
	case "Completed", "StartupPolicyCompleted":
		return cond(on, ToneHealthy, ToneNeutral), true
	case "Suspended", "RestartingJobSet":
		return cond(on, ToneDegraded, ToneHealthy), true
	case "StartupPolicyInProgress":
		return cond(on, ToneNeutral, ToneHealthy), true
	}
	return ToneNeutral, false
}

// jobSetSum adds up an array of per-Job counts.
func jobSetSum(obj map[string]any, path ...string) (sum int64, ok bool) {
	counts, ok := dig(obj, path...).([]any)
	for i := range counts {
		sum += n64(map[string]any{"n": counts[i]}, "n")
	}
	return sum, ok
}

func jobSetSections(obj map[string]any, _ time.Time) []Section {
	if str(obj, "apiVersion") != "jobset.x-k8s.io/v1alpha2" {
		return append(genericSections(obj), bkConditions(list(obj, "status", "conditions"), jobSetConditionTone)...)
	}
	var out []Section
	text, tone := jobSetStatus(obj)
	if tone == ToneUnhealthy {
		failed := conditionOf(obj, "Failed")
		if str(failed, "status") != "True" {
			failed = nil
		}
		out = append(out, alertSection(ToneUnhealthy, "Issue Detected", firstNonEmpty(str(failed, "message"), str(failed, "reason"), "The JobSet reached a terminal failed state.")))
	}
	manager := str(obj, "spec", "managedBy")
	if manager != "" && manager != "jobset.sigs.k8s.io/jobset-controller" {
		out = append(out, Section{Note: "Managed by " + manager + ". The built-in JobSet controller does not create Jobs for this resource." +
			cond(manager == "kueue.x-k8s.io/multikueue", " Execution may occur on another cluster; local member absence does not establish remote execution state.", "")})
	}
	out = append(out, factSection("JobSet status", toned("State", text, tone), kv("Terminal state", str(obj, "status", "terminalState")),
		kv("Global restarts", val(obj, "status", "restarts")), kv("Suspend requested", bkYesNo(dig(obj, "spec", "suspend") == true)), kv("Managed by", manager),
		kv("Delete after finish", bkSuffixed(val(obj, "spec", "ttlSecondsAfterFinished"), "s"))))

	roles, statuses := list(obj, "spec", "replicatedJobs"), list(obj, "status", "replicatedJobsStatus")
	if len(roles) > 0 {
		s := Section{Title: fmt.Sprintf("Replicated jobs (%d)", len(roles))}
		for i, role := range roles {
			s.Cards = append(s.Cards, jobSetRole(i, role, argoNamed(statuses, str(role, "name"))))
		}
		out = append(out, s)
	}
	out = append(out, jobSetPolicies(obj, roles, statuses)...)

	enabled := func(yes, no string, path ...string) string {
		b, ok := dig(obj, path...).(bool)
		return cond(ok, cond(b, yes, no), "")
	}
	out = append(out, factSection("Coordination and network", kv("Coordinator role", str(obj, "spec", "coordinator", "replicatedJob")),
		kv("Coordinator Job index", val(obj, "spec", "coordinator", "jobIndex")), kv("Coordinator Pod index", val(obj, "spec", "coordinator", "podIndex")),
		kv("Subdomain", str(obj, "spec", "network", "subdomain")), kv("DNS hostnames", enabled("Enabled", "Disabled", "spec", "network", "enableDNSHostnames")),
		kv("Publish before ready", enabled("Yes", "No", "spec", "network", "publishNotReadyAddresses"))))
	return append(out, bkConditions(list(obj, "status", "conditions"), jobSetConditionTone)...)
}

func jobSetRole(i int, role, status map[string]any) Card {
	replicas := bkOr(role, 1, "replicas")
	indexes := fmt.Sprintf("0–%d", replicas-1)
	switch {
	case replicas <= 0:
		indexes = "None"
	case replicas == 1:
		indexes = "0"
	}
	restarts := ""
	if n, ok := jobSetSum(status, "jobRestarts"); ok {
		restarts = fmt.Sprint(n)
	}
	card := Card{Title: firstNonEmpty(str(role, "name"), fmt.Sprintf("Role %d", i+1))}
	if group := str(role, "groupName"); group != "" {
		card.Badge = "Group " + group
	}
	tmpl := bkMap(role, "template", "spec")
	card.Fields = nonEmpty(kv("Jobs", fmt.Sprint(replicas)), kv("Job indexes", indexes), kv("Parallelism / Job", val(tmpl, "parallelism")),
		kv("Completions / Job", val(tmpl, "completions")), kv("Completion mode", str(tmpl, "completionMode")), kv("Backoff limit", val(tmpl, "backoffLimit")),
		kv("Individual restarts", restarts))
	var counts []string
	for _, c := range [][2]string{{"Ready", "ready"}, {"Active", "active"}, {"Succeeded", "succeeded"}, {"Failed", "failed"}, {"Suspended", "suspended"}} {
		if n := val(status, c[1]); n != "" {
			counts = append(counts, c[0]+" "+n+cond(c[1] == "ready", fmt.Sprintf("/%d", replicas), ""))
		}
	}
	card.Lines = []string{firstNonEmpty(strings.Join(counts, " · "), "Controller status has not been reported for this role.")}
	var after []string
	for _, dep := range list(role, "dependsOn") {
		after = append(after, firstNonEmpty(str(dep, "name"), "Unknown role")+cond(str(dep, "status") != "", " · "+str(dep, "status"), ""))
	}
	if len(after) > 0 {
		card.Fields = append(card.Fields, kv("Starts after", strings.Join(after, ", ")))
	}
	return card
}

func jobSetPolicies(obj map[string]any, roles, statuses []map[string]any) []Section {
	success, failure := bkMap(obj, "spec", "successPolicy"), bkMap(obj, "spec", "failurePolicy")
	if success == nil && failure == nil && !bkSet(obj, "spec", "startupPolicy") {
		return nil
	}
	across := ""
	if op := str(success, "operator"); op != "" {
		across = op + " across " + firstNonEmpty(strings.Join(texts(success, "targetReplicatedJobs"), ", "), "all replicated jobs")
	}
	global := firstNonEmpty(val(obj, "status", "restartsCountTowardsMax"), cond(bkSet(obj, "status", "restarts"), "0", ""), "Not reported")
	individual := "Not reported"
	if bkSet(obj, "status", "replicatedJobsStatus") {
		sum, seen := int64(0), 0
		for _, s := range statuses {
			n, _ := jobSetSum(s, "jobRestartsCountTowardsMax")
			sum += n
		}
		for _, role := range roles {
			seen += cond(argoNamed(statuses, str(role, "name")) != nil, 1, 0)
		}
		individual = fmt.Sprintf("%d (%d of %d roles reported)", sum, seen, len(roles))
	}
	rules := list(failure, "rules")
	s := factSection("Completion and restart policies", kv("Success", across), kv("Restart limit", val(failure, "maxRestarts")),
		kv("Global restarts counted toward limit", global), kv("Individual restarts counted toward limit", individual),
		kv("Restart strategy", str(failure, "restartStrategy")), kv("Default action", cond(len(rules) > 0, "RestartJobSet", "")),
		kv("Startup order", str(obj, "spec", "startupPolicy", "startupPolicyOrder")))
	for i, rule := range rules {
		s.Cards = append(s.Cards, Card{Title: fmt.Sprintf("%d. %s", i+1, firstNonEmpty(str(rule, "name"), fmt.Sprintf("Rule %d", i+1))), Badge: str(rule, "action"), Fields: []Field{
			kv("Applies to", firstNonEmpty(strings.Join(texts(rule, "targetReplicatedJobs"), ", "), "All replicated jobs")),
			kv("Reasons", firstNonEmpty(strings.Join(texts(rule, "onJobFailureReasons"), ", "), "Any Job failure reason")),
			kv("Messages", firstNonEmpty(strings.Join(texts(rule, "onJobFailureMessagePatterns"), ", "), "Any failure message"))}})
	}
	return []Section{s}
}
