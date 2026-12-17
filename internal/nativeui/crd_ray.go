package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/pkg/health"
)

const rayGroup = "ray.io"

var rayKinds = map[string]kindView{
	"ray.io/rayclusters": {status: rayClusterStatus, cells: rayClusterCells, sections: rayClusterSections, ownConditions: true, live: rayClusterPods},
	"ray.io/rayjobs":     {status: rayJobStatus, cells: rayJobCells, sections: rayJobSections, live: rayJobEvidence},
	"ray.io/rayservices": {status: rayServiceStatus, cells: rayServiceCells, sections: rayServiceSections, ownConditions: true, live: rayServiceEvidence},
	"ray.io/raycronjobs": {status: rayCronJobStatus, cells: rayCronJobCells},
}

// rayStale is whether the controller last reported on an earlier spec.
func rayStale(obj map[string]any) bool {
	generation, known := num(obj, "metadata", "generation")
	seen, reported := num(obj, "status", "observedGeneration")
	return known && reported && seen < generation
}

// rayKnown falls back to the generic overview for versions nothing here knows
// the fields of.
func rayKnown(obj map[string]any) bool { return str(obj, "apiVersion") == "ray.io/v1" }

// rayWorkers are the reported worker counts. KubeRay leaves a zero out, so one
// is only unknown until it has written the status.
func rayWorkers(obj map[string]any, key string) (int64, bool) {
	if n, ok := num(obj, "status", key); ok {
		return n, true
	}
	return 0, n64(obj, "status", "observedGeneration") > 0
}

func rayClusterStatus(obj map[string]any) (string, Tone) {
	failure, head := conditionOf(obj, "RayClusterReplicaFailure"), conditionOf(obj, "HeadPodReady")
	switch {
	case rayStale(obj):
		return "Status stale", ToneNeutral
	case condition(obj, "RayClusterSuspending") == "True":
		return "Suspending", ToneDegraded
	case condition(obj, "RayClusterSuspended") == "True":
		return "Suspended", ToneNeutral
	case dig(obj, "spec", "suspend") == true:
		return "Suspension requested", ToneNeutral
	case str(failure, "status") == "True":
		return firstNonEmpty(str(failure, "reason"), "Replica failure"), ToneUnhealthy
	case str(obj, "status", "state") == "failed":
		return "Failed", ToneUnhealthy
	case str(head, "status") == "False":
		return firstNonEmpty(str(head, "reason"), "Head not ready"), ToneDegraded
	case str(head, "status") == "True":
		ready, known := rayWorkers(obj, "readyWorkerReplicas")
		desired, wanted := rayWorkers(obj, "desiredWorkerReplicas")
		running, counted := rayWorkers(obj, "availableWorkerReplicas")
		switch {
		case !known || !wanted:
			return "Head ready", ToneNeutral
		case ready < desired:
			return fmt.Sprintf("Workers %d/%d ready", ready, desired), ToneDegraded
		case counted && running > ready:
			return fmt.Sprintf("%d workers unready", running-ready), ToneDegraded
		}
		return "Ready", ToneHealthy
	case condition(obj, "RayClusterProvisioned") == "True":
		return "Provisioned", ToneNeutral
	}
	return "Unknown", ToneNeutral
}

func rayWorkerText(obj map[string]any, key, unknown string) string {
	n, ok := rayWorkers(obj, key)
	return cond(ok, fmt.Sprint(n), unknown)
}

func rayClusterCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(rayClusterStatus(obj))
	r.cells["rayVersion"] = plainCell(str(obj, "spec", "rayVersion"))
	r.cells["workers"] = plainCell(rayWorkerText(obj, "readyWorkerReplicas", "?") + "/" + rayWorkerText(obj, "desiredWorkerReplicas", "?"))
	r.cells["headService"] = plainCell(str(obj, "status", "head", "serviceName"))
}

func rayRef(label, kind string, obj map[string]any, name string) Field {
	return refFact(label, kind, rayGroup, str(obj, "metadata", "namespace"), name)
}

func rayClusterSections(obj map[string]any, _ time.Time) []Section {
	conds := list(obj, "status", "conditions")
	if !rayKnown(obj) {
		return append(genericSections(obj), bkConditions(conds, func(map[string]any) (Tone, bool) { return ToneNeutral, false })...)
	}
	var out []Section
	stale := rayStale(obj)
	if stale {
		out = append(out, alertSection(ToneNeutral, "Status describes an earlier generation", fmt.Sprintf("Specification generation %s; controller observed %s. Counts and conditions below retain that observation.",
			val(obj, "metadata", "generation"), val(obj, "status", "observedGeneration"))))
	}
	head := conditionOf(obj, "HeadPodReady")
	headText, headTone := rayReadiness(head, "Not ready", stale)
	s := factSection("Runtime Health", kv("Ray Version", firstNonEmpty(str(obj, "spec", "rayVersion"), "Not specified")), toned("Head", headText, headTone),
		kv("Suspension Requested", bkYesNo(dig(obj, "spec", "suspend") == true)), kv("Reported State", str(obj, "status", "state")),
		kv("Ready workers", rayWorkerText(obj, "readyWorkerReplicas", "Not reported")), kv("Running workers", rayWorkerText(obj, "availableWorkerReplicas", "Not reported")),
		kv("Desired workers", rayWorkerText(obj, "desiredWorkerReplicas", "Not reported")))
	if message := str(head, "message"); message != "" {
		s.Lines = append(s.Lines, message)
	}
	s.Lines = append(s.Lines, "Controller-reported worker Pod counts. Running does not mean ready. These label-based counts can differ from the directly owned Pods below.")
	if !bkSet(obj, "status", "observedGeneration") {
		s.Lines = append(s.Lines, "Observed generation is not reported.")
	}
	if condition(obj, "RayClusterProvisioned") == "True" {
		s.Lines = append(s.Lines, "Provisioned records initial provisioning, not continuing runtime health.")
	}
	out = append(out, s)

	groups := list(obj, "spec", "workerGroupSpecs")
	gs := Section{Title: fmt.Sprintf("Worker Groups (%d)", len(groups)), Note: "Declared sizing, not observed group health. Replicas can span multiple hosts; controller-reported worker counts above are Pods. In-tree autoscaling: " +
		cond(dig(obj, "spec", "enableInTreeAutoscaling") == true, "enabled", "disabled") + "."}
	if len(groups) == 0 {
		gs.Lines = []string{"No worker groups declared."}
	}
	const none = "Not specified"
	for _, g := range groups {
		limit := firstNonEmpty(val(g, "maxReplicas"), none)
		if n64(g, "maxReplicas") == 2147483647 {
			limit = "No limit"
		}
		suspend := ""
		if g["suspend"] != nil {
			suspend = cond(g["suspend"] == true, "Requested", "Not requested")
		}
		gs.Cards = append(gs.Cards, Card{Title: str(g, "groupName"), Fields: nonEmpty(kv("Replicas", firstNonEmpty(val(g, "replicas"), none)),
			kv("Min / Max Replicas", firstNonEmpty(val(g, "minReplicas"), none)+" / "+limit), kv("Hosts per Replica", firstNonEmpty(val(g, "numOfHosts"), none)), kv("Controller Suspension", suspend))})
	}
	refs := Section{Title: "References"}
	for _, o := range list(obj, "metadata", "ownerReferences") {
		group, _, _ := strings.Cut(str(o, "apiVersion"), "/")
		if kind := str(o, "kind"); o["controller"] == true && group == rayGroup && (kind == "RayService" || kind == "RayJob") {
			refs.Fields = append(refs.Fields, nonEmpty(rayRef("Controller", kind, obj, str(o, "name")))...)
		}
	}
	ns := str(obj, "metadata", "namespace")
	refs.Fields = append(refs.Fields, nonEmpty(refFact("Reported Head Pod", "Pod", "", ns, str(obj, "status", "head", "podName")),
		refFact("Reported Head Service", "Service", "", ns, str(obj, "status", "head", "serviceName")))...)
	return append(append(out, gs, refs), bkConditions(conds, func(c map[string]any) (Tone, bool) {
		on, off := str(c, "status") == "True", str(c, "status") == "False"
		switch typ := str(c, "type"); {
		case stale:
		case typ == "HeadPodReady" && on:
			return ToneHealthy, true
		case typ == "HeadPodReady" && off, typ == "RayClusterSuspending" && on:
			return ToneDegraded, true
		case typ == "RayClusterReplicaFailure" && on:
			return ToneUnhealthy, true
		}
		return ToneNeutral, true
	})...)
}

// rayReadiness reads a readiness condition, uncolored once it is about an
// earlier spec.
func rayReadiness(c map[string]any, not string, stale bool) (string, Tone) {
	suffix := cond(stale, " (stale)", "")
	switch str(c, "status") {
	case "True":
		return "Ready" + suffix, cond(stale, ToneNeutral, ToneHealthy)
	case "False":
		return not + suffix, cond(stale, ToneNeutral, ToneDegraded)
	}
	return cond(c == nil || not == "Not ready" && str(c, "type") == "HeadPodReady", "Not reported", "Unknown") + suffix, ToneNeutral
}

// --- RayJob ---

func rayJobStatus(obj map[string]any) (string, Tone) {
	stage := str(obj, "status", "jobDeploymentStatus")
	switch stage {
	case "Failed", "ValidationFailed":
		return stage, ToneUnhealthy
	case "Retrying", "Suspending":
		return stage, ToneDegraded
	case "Suspended":
		return stage, ToneNeutral
	}
	switch str(obj, "status", "jobStatus") {
	case "SUCCEEDED":
		return "Succeeded", ToneNeutral
	case "RUNNING":
		return "Running", ToneHealthy
	case "FAILED":
		return "Failed", ToneUnhealthy
	case "STOPPED":
		return "Stopped", ToneNeutral
	case "PENDING":
		return "Pending", ToneNeutral
	}
	switch stage {
	case "Complete":
		return stage, ToneNeutral
	case "Running":
		return stage, ToneHealthy
	case "Initializing", "Waiting":
		return stage, ToneDegraded
	}
	return "Unknown", ToneNeutral
}

func rayJobCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(rayJobStatus(obj))
	r.cells["jobStatus"] = plainCell(str(obj, "status", "jobStatus"))
	r.cells["deploymentStatus"] = plainCell(str(obj, "status", "jobDeploymentStatus"))
	r.cells["cluster"] = plainCell(str(obj, "status", "rayClusterName"))
}

func rayJobLocal(obj map[string]any) bool {
	by := str(obj, "spec", "managedBy")
	return by == "" || by == "ray.io/kuberay-operator"
}

func rayJobMode(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "submissionMode"), "K8sJobMode")
}

func rayJobSections(obj map[string]any, now time.Time) []Section {
	if !rayKnown(obj) {
		return genericSections(obj)
	}
	var out []Section
	spec, status := bkMap(obj, "spec"), bkMap(obj, "status")
	local, mode := rayJobLocal(obj), rayJobMode(obj)
	stage, state := str(status, "jobDeploymentStatus"), str(status, "jobStatus")
	failed := stage == "Failed" || stage == "ValidationFailed"
	moving := stage == "Retrying" || stage == "Suspending"
	if !local {
		out = append(out, alertSection(ToneNeutral, "Externally managed RayJob", "Managed by "+str(spec, "managedBy")+". Reported runtime names may refer to another cluster; local absence does not establish execution state."))
	}

	stageTone, stateTone := ToneNeutral, ToneNeutral
	switch {
	case failed:
		stageTone = ToneUnhealthy
	case moving:
		stageTone = ToneDegraded
	case stage == "Suspended":
	case state == "FAILED":
		stateTone = ToneUnhealthy
	case state == "RUNNING" || state == "SUCCEEDED":
		stateTone = ToneHealthy
	}
	when := func(path ...string) string { return bkWhen(str(status, path...), "", now) }
	s := factSection("Execution", toned("Controller lifecycle", firstNonEmpty(stage, "Not reported"), stageTone),
		toned("Last reported application state", firstNonEmpty(state, "Not reported"), stateTone), kv("Reason", str(status, "reason")), kv("Message", strings.TrimSpace(str(status, "message"))),
		kv("Suspension requested", bkYesNo(spec["suspend"] == true)), kv("Ray job ID", str(status, "jobId")), kv("Application started", when("rayJobInfo", "startTime")),
		kv("Application ended", when("rayJobInfo", "endTime")), kv("Reported failed runs", val(status, "failed")), kv("Reported successful runs", val(status, "succeeded")),
		kv("Controller attempt started", when("startTime")), kv("Controller terminal time", when("endTime")))
	if failed && state == "SUCCEEDED" {
		s.Lines = append(s.Lines, "The application reported success, but the controller lifecycle failed. Review the controller message and submitter evidence.")
	} else if failed && state != "" && state != "FAILED" && state != "STOPPED" {
		s.Lines = append(s.Lines, "Controller failure does not establish that the application has stopped.")
	}
	if stage == "Retrying" {
		s.Lines = append(s.Lines, "Preparing to retry. The reported failure and submitter may belong to the attempt being cleaned up.")
	}
	s.Lines = append(s.Lines, "Application and controller times describe different events. Status is a controller snapshot; cleared fields are not retained as attempt history. See Timeline for recorded events and YAML for the full resource.")
	out = append(out, s)
	if since := str(status, "jobStatusCheckFailureStartTime"); since != "" {
		out = append(out, alertSection(ToneDegraded, "Application status checks are failing", "Checks have been failing since "+whenText(since, now)+". Application state is the last reported observation."))
	}

	selected, reported := str(spec, "clusterSelector", "ray.io/cluster"), str(status, "rayClusterName")
	cluster := func(label, name string) Field {
		return cond(local, rayRef(label, "RayCluster", obj, name), kv(label, name))
	}
	about := map[string]string{
		"K8sJobMode":      "A Kubernetes Job submits the application to Ray.",
		"HTTPMode":        "The controller submits directly through the Ray API; there is no submitter Job.",
		"InteractiveMode": "The controller waits for spec.jobId to identify a manually submitted Ray job.",
		"SidecarMode":     "A container in the head Pod submits the application; there is no submitter Job.",
	}
	run := factSection("Submission and runtime", kv("Submission mode", mode))
	run.Note = firstNonEmpty(about[mode], "Submission behavior is defined by the reported mode.")
	if len(bkMap(spec, "clusterSelector")) > 0 && selected == "" {
		run.Lines = append(run.Lines, "Cluster selection has no ray.io/cluster name.")
	}
	run.Fields = append(run.Fields, nonEmpty(cluster("Selected existing RayCluster", selected))...)
	if selected == "" || selected != reported {
		run.Fields = append(run.Fields, nonEmpty(cluster(cond(selected == "", "Reported RayCluster", "Last reported runtime differs from the selected cluster"), reported))...)
	}
	if selected == "" && reported == "" {
		run.Lines = append(run.Lines, "No runtime cluster reported.")
	} else if local {
		run.Lines = append(run.Lines, "Open the RayCluster for head/worker Pods and their logs.")
	}
	return append(out, run, Section{Title: "Entrypoint", Code: firstNonEmpty(str(spec, "entrypoint"), "Not specified")},
		factSection("Job configuration", kv("Entrypoint CPUs", val(spec, "entrypointNumCpus")), kv("Entrypoint GPUs", val(spec, "entrypointNumGpus")),
			kv("Entrypoint custom resources", str(spec, "entrypointResources")), kv("RayJob retry limit", val(spec, "backoffLimit")),
			kv("Submitter retry limit", val(spec, "submitterConfig", "backoffLimit")), kv("Active deadline", bkSuffixed(val(spec, "activeDeadlineSeconds"), "s")),
			kv("Pre-running deadline", bkSuffixed(val(spec, "preRunningDeadlineSeconds"), "s"))), rayCleanup(spec))
}

func rayCleanup(spec map[string]any) Section {
	s := Section{Title: "Runtime cleanup"}
	strategy := bkMap(spec, "deletionStrategy")
	switch {
	case len(bkMap(spec, "clusterSelector")) > 0:
		s.Lines = []string{"Runtime cleanup is not applied to a selected existing cluster."}
	case strategy != nil:
		s.Lines = []string{"Requires the operator’s RayJobDeletionPolicy feature gate. These are declared rules, not proof that cleanup occurred."}
		for _, rule := range list(strategy, "deletionRules") {
			when := "Controller " + str(rule, "condition", "jobDeploymentStatus")
			if state := str(rule, "condition", "jobStatus"); state != "" {
				when = "Application " + state
			}
			s.Lines = append(s.Lines, fmt.Sprintf("%s · %s · TTL %ds", str(rule, "policy"), when, n64(rule, "condition", "ttlSeconds")))
		}
		if strategy["onSuccess"] != nil {
			s.Lines = append(s.Lines, "On success: "+str(strategy, "onSuccess", "policy"))
		}
		if strategy["onFailure"] != nil {
			s.Lines = append(s.Lines, "On failure: "+str(strategy, "onFailure", "policy"))
		}
	case spec["shutdownAfterJobFinishes"] == true:
		ttl := val(spec, "ttlSecondsAfterFinished")
		s.Lines = []string{"Cluster shutdown requested after completion" + cond(ttl != "", " (TTL "+ttl+"s)", "") + "."}
	default:
		s.Lines = []string{"No completion shutdown requested."}
	}
	s.Lines = append(s.Lines, "Operator configuration can affect cleanup. Missing runtime resources do not establish application failure.")
	return s
}

// --- RayService ---

// rayConditionStale: KubeRay leaves the observed generation behind while it
// refuses a spec or is suspended, so only what claims to be so now is stale.
func rayConditionStale(obj, c map[string]any) bool {
	return str(c, "status") == "True" && slices.Contains([]string{"Ready", "UpgradeInProgress", "RollbackInProgress"}, str(c, "type")) && rayStale(obj)
}

func rayServiceStatus(obj map[string]any) (string, Tone) {
	for _, t := range [][2]string{{"Suspending", "Suspending"}, {"Suspended", "Suspended"}, {"RollbackInProgress", "RollingBack"}, {"UpgradeInProgress", "Upgrading"}} {
		c := conditionOf(obj, t[0])
		if str(c, "status") != "True" {
			continue
		}
		if rayConditionStale(obj, c) {
			return t[1] + " (stale)", ToneNeutral
		}
		return t[1], cond(t[0] == "Suspended", ToneNeutral, ToneDegraded)
	}
	if ready := conditionOf(obj, "Ready"); ready != nil {
		switch {
		case rayConditionStale(obj, ready):
			return "Ready (stale)", ToneNeutral
		case str(ready, "status") == "True":
			return "Ready", ToneHealthy
		case str(ready, "status") == "False":
			return firstNonEmpty(str(ready, "reason"), "NotReady"), ToneDegraded
		}
		return "Unknown", ToneNeutral
	}
	return cond(dig(obj, "spec", "suspend") == true, "Suspension requested", "Unknown"), ToneNeutral
}

func rayServiceCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(rayServiceStatus(obj))
	r.cells["serviceStatus"] = plainCell(str(obj, "status", "serviceStatus"))
	clusters := str(obj, "status", "activeServiceStatus", "rayClusterName")
	if pending := str(obj, "status", "pendingServiceStatus", "rayClusterName"); pending != "" {
		clusters = strings.TrimSpace(clusters + " pending: " + pending)
	}
	r.cells["clusters"] = plainCell(clusters)
}

func rayServiceSections(obj map[string]any, _ time.Time) []Section {
	conds := list(obj, "status", "conditions")
	if !rayKnown(obj) {
		return append(genericSections(obj), bkConditions(conds, func(map[string]any) (Tone, bool) { return ToneNeutral, false })...)
	}
	var out []Section
	suspended := dig(obj, "spec", "suspend") == true && condition(obj, "Suspended") == "True"
	if rayStale(obj) && suspended {
		out = append(out, Section{Note: "Reconciliation is paused while suspended; the controller may retain an earlier observed generation."})
	} else if rayStale(obj) {
		out = append(out, alertSection(ToneNeutral, "Observed generation differs", fmt.Sprintf("Specification generation %s; controller reports observed generation %s. KubeRay can retain this value during suspension or terminal failure; conditions below preserve its reported state.",
			val(obj, "metadata", "generation"), val(obj, "status", "observedGeneration"))))
	}
	ready := conditionOf(obj, "Ready")
	text, tone := rayReadiness(ready, "Not ready", rayConditionStale(obj, ready))
	s := factSection("Serving and Rollout", toned("Proxy Readiness", text, tone), kv("Readiness Reason", str(ready, "reason")),
		kv("Reported Serve Endpoints", val(obj, "status", "numServeEndpoints")), kv("Suspension Requested", bkYesNo(dig(obj, "spec", "suspend") == true)),
		kv("Declared Upgrade Strategy", firstNonEmpty(str(obj, "spec", "upgradeStrategy", "type"), "Not specified")))
	for _, c := range conds {
		typ := str(c, "type")
		if str(c, "status") != "True" || !slices.Contains([]string{"UpgradeInProgress", "RollbackInProgress", "Suspending", "Suspended"}, typ) {
			continue
		}
		stale := rayConditionStale(obj, c)
		s.Fields = append(s.Fields, toned(typ, firstNonEmpty(str(c, "reason"), "True")+cond(stale, " (stale)", ""), cond(stale || typ == "Suspended", ToneNeutral, ToneDegraded)))
	}
	if message := str(ready, "message"); message != "" {
		s.Lines = append(s.Lines, message)
	}
	s.Lines = append(s.Lines, "Ready means Serve proxy endpoints are reported, not that every application or revision is healthy. Endpoint counts span revisions. Suspension is complete only when the controller reports Suspended.")
	if !bkSet(obj, "status", "observedGeneration") {
		s.Lines = append(s.Lines, "The controller has not reported an observed generation.")
	}
	out = append(out, s)

	revisions := 0
	for _, slot := range [][2]string{{"Active", "activeServiceStatus"}, {"Pending", "pendingServiceStatus"}} {
		v := bkMap(obj, "status", slot[1])
		name := str(v, "rayClusterName")
		if name == "" {
			continue
		}
		revisions++
		rs := factSection(slot[0]+" Revision", rayRef("RayCluster", "RayCluster", obj, name), kv("Serve Target Capacity", bkSuffixed(val(v, "targetCapacity"), "%")),
			kv("Configured Traffic Share", bkSuffixed(val(v, "trafficRoutedPercent"), "%")))
		if len(rs.Fields) > 1 {
			rs.Lines = []string{"Target capacity scales Serve replica targets. Traffic share is configured route weight, not measured requests."}
		}
		out = append(out, rs, rayApplications(slot[0], v))
	}
	if revisions == 0 {
		out = append(out, Section{Title: "Runtime Revisions", Note: "No named runtime revision is reported."})
	}
	return append(out, bkConditions(conds, func(c map[string]any) (Tone, bool) {
		on := str(c, "status") == "True"
		switch typ := str(c, "type"); {
		case rayConditionStale(obj, c):
		case typ == "Ready" && on:
			return ToneHealthy, true
		case typ == "Ready" && str(c, "status") == "False", on && (typ == "UpgradeInProgress" || typ == "RollbackInProgress" || typ == "Suspending"):
			return ToneDegraded, true
		}
		return ToneNeutral, true
	})...)
}

func rayServeTone(state string) Tone {
	switch state {
	case "RUNNING", "HEALTHY":
		return ToneHealthy
	case "DEPLOY_FAILED", "UNHEALTHY":
		return ToneUnhealthy
	case "DEPLOYING", "UPDATING", "UPSCALING", "DOWNSCALING", "DELETING":
		return ToneDegraded
	}
	return ToneNeutral
}

// rayServeOrder lists applications or deployments, failures first.
func rayServeOrder(statuses map[string]any) []string {
	rank := func(state string) int {
		switch rayServeTone(state) {
		case ToneUnhealthy:
			return 0
		case ToneNeutral:
			return 1
		case ToneDegraded:
			return 2
		}
		return 3
	}
	of := func(name string) int {
		n := rank(str(statuses, name, "status"))
		for deployment := range bkMap(statuses, name, "serveDeploymentStatuses") {
			n = min(n, rank(str(statuses, name, "serveDeploymentStatuses", deployment, "status")))
		}
		return n
	}
	names := slices.Sorted(maps.Keys(statuses))
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(of(a), of(b)) })
	return names
}

func rayApplications(role string, slot map[string]any) Section {
	apps := bkMap(slot, "applicationStatuses")
	s := Section{Title: role + " Applications", Note: "Application states are snapshots reported by KubeRay, not a live Serve dashboard query."}
	if len(apps) == 0 {
		s.Lines = []string{"Application status is not reported for this revision. During a NewCluster upgrade, the active application map can be cleared while its endpoint still serves requests."}
		return s
	}
	const shown = 20
	names := rayServeOrder(apps)
	for _, name := range names[:min(shown, len(names))] {
		state := str(apps, name, "status")
		card := Card{Title: name, Badge: firstNonEmpty(state, "Not reported"), Tone: rayServeTone(state)}
		if message := str(apps, name, "message"); message != "" {
			card.Lines = append(card.Lines, message)
		}
		deployments := bkMap(apps, name, "serveDeploymentStatuses")
		order := rayServeOrder(deployments)
		card.Lines = append(card.Lines, cond(len(order) > 0, fmt.Sprintf("Serve deployments (%d)", len(order)), "Deployment status is not reported."))
		for _, deployment := range order[:min(shown, len(order))] {
			state, message := str(deployments, deployment, "status"), str(deployments, deployment, "message")
			card.Fields = append(card.Fields, Field{Label: deployment, Value: firstNonEmpty(state, "Not reported") + cond(message != "", " — "+message, ""), Tone: rayServeTone(state), Ink: true})
		}
		if len(order) > shown {
			card.Lines = append(card.Lines, fmt.Sprintf("Showing %d of %d deployments, failures first. See YAML for the full list.", shown, len(order)))
		}
		s.Cards = append(s.Cards, card)
	}
	if len(names) > shown {
		s.Lines = []string{fmt.Sprintf("Showing %d of %d applications, failures first. See YAML for the full list.", shown, len(names))}
	}
	return s
}

func rayCronJobStatus(obj map[string]any) (string, Tone) {
	return cond(dig(obj, "spec", "suspend") == true, "Suspended", "Active"), ToneNeutral
}

func rayCronJobCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(rayCronJobStatus(obj))
	r.cells["schedule"] = plainCell(str(obj, "spec", "schedule")).inMono()
	// Unset is not UTC: KubeRay reads the schedule in its own Pod's zone, which
	// the object cannot tell.
	zone := str(obj, "spec", "timeZone")
	r.cells["timeZone"] = inked(firstNonEmpty(zone, "Operator local"), cond(zone == "", inkDim, inkPlain))
	last := stamp(obj, "status", "lastScheduleTime")
	r.cells["lastSchedule"] = plainCell("")
	if !last.IsZero() {
		r.cells["lastSchedule"] = plainCell(Age(last, now)).sortNum(float64(last.Unix()))
	}
}

// --- What the overviews load ---

type rayPod struct {
	Name         string   `json:"name"`
	Ready        bool     `json:"ready"`
	Phase        string   `json:"phase"`
	Reason       string   `json:"reason"`
	HealthLevel  string   `json:"healthLevel"`
	RestartCount int      `json:"restartCount"`
	Containers   []string `json:"containers"`
	LastReason   string   `json:"lastTerminationReason"`
	CreatedAt    string   `json:"createdAt"`
}

type rayPods struct {
	Pods      []rayPod `json:"pods"`
	Total     int      `json:"total"`
	Truncated bool     `json:"truncated"`
}

type rayLive struct {
	key     string
	at      time.Time
	pods    loaded[rayPods]
	objects map[string]*loaded[ResourceRead] // by resource/name
}

// rayState is what the overview has loaded, emptied and loaded again when the
// object changes and refreshed as it is looked at.
func rayState(a *App, d *detailState, every time.Duration, read func(*rayLive)) *rayLive {
	key := str(d.read.Resource, "metadata", "uid") + "/" + str(d.read.Resource, "metadata", "resourceVersion")
	st, ok := d.live.(*rayLive)
	if !ok {
		st = &rayLive{objects: map[string]*loaded[ResourceRead]{}}
		d.live = st
	}
	if st.key != key || time.Since(st.at) > every {
		st.key, st.at = key, time.Now()
		read(st)
	}
	return st
}

func (st *rayLive) object(a *App, resource, group, namespace, name string) {
	l := st.objects[resource+"/"+name]
	if l == nil {
		l = &loaded[ResourceRead]{}
		st.objects[resource+"/"+name] = l
	}
	load(a, l, func(ctx context.Context) (ResourceRead, error) {
		return a.client.GetResource(ctx, resource, group, namespace, name)
	})
}

func rayClusterPods(a *App, c *ui.Context, _ *palette, d *detailState) {
	uid := str(d.read.Resource, "metadata", "uid")
	if !rayKnown(d.read.Resource) || uid == "" {
		return
	}
	st := rayState(a, d, 10*time.Second, func(st *rayLive) {
		path := objectPath("/workloads", "rayclusters", d.namespace, d.name) + "/pods"
		load(a, &st.pods, func(ctx context.Context) (out rayPods, err error) {
			err = a.client.do(ctx, http.MethodGet, path, url.Values{"ownerUID": {uid}, "limit": {"200"}}, &out)
			return out, err
		})
	})
	s := Section{Title: "Runtime Pods", Note: "Directly controlled by this RayCluster incarnation. Cleanup Job descendants are excluded. Ray session logs under /tmp/ray aren't read."}
	l := &st.pods
	switch {
	case l.err != nil && !l.ok:
		a.overviewSection(c.Key("pods-error"), d, alertSection(ToneDegraded, "Pod evidence unavailable", l.err.Error()))
		return
	case !l.ok:
		s.Lines = []string{"Reading runtime Pods…"}
	default:
		if l.err != nil {
			s.Lines = append(s.Lines, "Pod list not refreshed: "+l.err.Error())
		}
		s.Lines = append(s.Lines, "All runtime Pods · "+plural(l.data.Total, "Pod", "Pods")+cond(l.data.Truncated, fmt.Sprintf(" (showing %d, failures first)", len(l.data.Pods)), ""))
		if l.data.Total == 0 {
			s.Lines = append(s.Lines, "No directly owned Pods in this scope.")
			break
		}
		s.Grid = rayPodGrid(d.namespace, l.data.Pods, time.Now())
	}
	a.overviewSection(c.Key("pods"), d, s)
}

func rayPodGrid(namespace string, pods []rayPod, now time.Time) *Grid {
	g := &Grid{Columns: []string{"Pod", "Status", "Containers", "Restarts", "Age"}, Links: map[[2]int]Ref{}, Badges: map[[2]int]Tone{}}
	for i, p := range pods {
		state := strings.Trim(p.Phase+" / "+p.Reason, " /")
		restarts := fmt.Sprint(p.RestartCount)
		if p.LastReason != "" && p.LastReason != "Unknown" && p.LastReason != "Completed" {
			restarts += " (last " + p.LastReason + ")"
		}
		age := ""
		if at, err := time.Parse(time.RFC3339, p.CreatedAt); err == nil {
			age = Age(at, now)
		}
		g.Rows = append(g.Rows, []string{p.Name, firstNonEmpty(state, cond(p.Ready, "Ready", "Not Ready")), fmt.Sprint(len(p.Containers)), restarts, age})
		g.Links[[2]int{i, 0}] = Ref{Kind: "Pod", Namespace: namespace, Name: p.Name}
		g.Badges[[2]int{i, 1}] = levelTone(health.Level(p.HealthLevel))
	}
	return g
}

func rayJobEvidence(a *App, c *ui.Context, _ *palette, d *detailState) {
	root := d.read.Resource
	selected := str(root, "spec", "clusterSelector", "ray.io/cluster")
	submits := rayJobMode(root) == "K8sJobMode" && str(root, "metadata", "uid") != ""
	if !rayKnown(root) || !rayJobLocal(root) || !submits && selected == "" {
		return
	}
	st := rayState(a, d, 30*time.Second, func(st *rayLive) {
		if submits {
			st.object(a, "jobs", "batch", d.namespace, d.name)
		}
		if selected != "" {
			st.object(a, "rayclusters", rayGroup, d.namespace, selected)
		}
	})
	if l := st.objects["rayclusters/"+selected]; l != nil && selected != "" {
		a.overviewSection(c.Key("selected"), d, raySelected(l))
	}
	if l := st.objects["jobs/"+d.name]; submits && l != nil {
		a.overviewSection(c.Key("submitter"), d, raySubmitter(root, l, time.Now()))
	}
}

func raySelected(l *loaded[ResourceRead]) Section {
	switch {
	case statusCode(l.err) == http.StatusNotFound:
		return alertSection(ToneDegraded, "Selected cluster unavailable", "The selected existing RayCluster was not found. RayJob initialization requires that cluster.")
	case l.err != nil:
		return alertSection(ToneDegraded, "Selected cluster unavailable", l.err.Error())
	case !l.ok:
		return Section{Note: "Checking selected RayCluster…"}
	}
	return Section{Note: "Selected RayCluster is present. It may be shared; its health is separate from this application."}
}

func raySubmitter(root map[string]any, l *loaded[ResourceRead], now time.Time) Section {
	s := Section{Title: "Observed submitter Job"}
	job := l.data.Resource
	switch {
	case statusCode(l.err) == http.StatusNotFound:
		s.Note = "No submitter Job observed. It may not have been created yet or may have been cleaned up."
		return s
	case l.err != nil:
		return alertSection(ToneDegraded, "Submitter evidence unavailable", l.err.Error())
	case !l.ok:
		s.Note = "Reading submitter Job…"
		return s
	case !bkControlledBy(job, root, rayGroup, "RayJob"):
		return alertSection(ToneDegraded, "Submitter ownership mismatch", "The same-name Job does not report this RayJob incarnation as its controller. Its status is not attributed to this RayJob.")
	}
	r := Row{cells: map[string]listCell{}}
	jobCells(job, &r, now)
	state := toned("Status", r.cells[colStatus].text, r.cells[colStatus].tone)
	deleting := str(job, "metadata", "deletionTimestamp") != ""
	if deleting {
		state = toned("Status", "Deleting", ToneDegraded)
	}
	s.Fields = nonEmpty(refFact("Job", "Job", "batch", str(job, "metadata", "namespace"), str(job, "metadata", "name")), state, kv("Created", bkWhen(str(job, "metadata", "creationTimestamp"), "", now)))
	s.Lines = []string{"Open this Job for submitter Pods and logs. Ownership identifies the RayJob, not a particular attempt."}
	if stage := str(root, "status", "jobDeploymentStatus"); deleting || stage == "Retrying" || stage == "Suspending" {
		s.Lines = append(s.Lines, "The submitter may be part of the attempt being cleaned up.")
	}
	return s
}

func rayServiceEvidence(a *App, c *ui.Context, _ *palette, d *detailState) {
	root := d.read.Resource
	if !rayKnown(root) {
		return
	}
	names := [2]string{str(root, "status", "activeServiceStatus", "rayClusterName"), str(root, "status", "pendingServiceStatus", "rayClusterName")}
	st := rayState(a, d, 30*time.Second, func(st *rayLive) {
		for _, name := range names {
			if name != "" {
				st.object(a, "rayclusters", rayGroup, d.namespace, name)
			}
		}
	})
	for i, role := range []string{"Active", "Pending"} {
		if l := st.objects["rayclusters/"+names[i]]; l != nil && names[i] != "" {
			a.overviewSection(c.Key(role), d, rayRuntime(root, role, l))
		}
	}
}

func rayRuntime(root map[string]any, role string, l *loaded[ResourceRead]) Section {
	s := Section{Title: role + " Revision Runtime", Note: "Directly observed RayCluster conditions, separate from the RayService application snapshot."}
	cluster := l.data.Resource
	switch {
	case statusCode(l.err) == http.StatusNotFound:
		return alertSection(ToneDegraded, "Runtime evidence unavailable", "The named RayCluster was not found; it may have been cleaned up.")
	case l.err != nil:
		return alertSection(ToneDegraded, "Runtime evidence unavailable", "Could not read RayCluster: "+l.err.Error())
	case !l.ok:
		return Section{Title: s.Title, Note: "Reading RayCluster status…"}
	case !bkControlledBy(cluster, root, rayGroup, "RayService"):
		return alertSection(ToneDegraded, "Runtime ownership mismatch", "The named RayCluster does not report this RayService as its controller. Runtime status is not attributed to this revision.")
	}
	stale := rayStale(cluster)
	if stale {
		s.Lines = append(s.Lines, "RayCluster status describes an earlier generation.")
	}
	var conds []map[string]any
	for _, x := range list(cluster, "status", "conditions") {
		if slices.Contains([]string{"HeadPodReady", "RayClusterProvisioned", "RayClusterReplicaFailure", "RayClusterSuspending", "RayClusterSuspended"}, str(x, "type")) {
			conds = append(conds, x)
		}
	}
	table := bkConditions(conds, func(x map[string]any) (Tone, bool) {
		on, off := str(x, "status") == "True", str(x, "status") == "False"
		switch typ := str(x, "type"); {
		case stale:
		case typ == "RayClusterReplicaFailure" && on:
			return ToneUnhealthy, true
		case (typ == "HeadPodReady" || typ == "RayClusterProvisioned") && (on || off):
			return cond(on, ToneHealthy, ToneDegraded), true
		}
		return ToneNeutral, true
	})
	if len(table) == 0 {
		s.Lines = append(s.Lines, "Runtime conditions are not reported by this RayCluster.")
		return s
	}
	s.Grid = table[0].Grid
	return s
}
