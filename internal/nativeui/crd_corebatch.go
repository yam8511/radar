package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	autoscalingv2 "k8s.io/api/autoscaling/v2"

	"github.com/skyhook-io/radar/pkg/hpadiag"
)

var coreBatchKinds = map[string]kindView{
	"apps/replicasets": {sections: coreReplicaSetSections, status: func(obj map[string]any) (string, Tone) {
		return workloadHealth("replicasets", obj, countsOf("replicasets", obj))
	}},
	"batch/jobs": {sections: coreJobSections,
		status: coreCell(func(obj map[string]any, r *Row) { jobCells(obj, r, time.Now()) })},
	"batch/cronjobs": {sections: coreCronJobSections,
		status: coreCell(func(obj map[string]any, r *Row) { cronJobCells(obj, r, time.Now()) })},
	"autoscaling/horizontalpodautoscalers": {sections: coreHPASections, status: hpaBadge, ownConditions: true},
	"policy/poddisruptionbudgets":          {sections: corePDBSections, status: coreCell(pdbCells)},
}

var coreVPAKinds = map[string]kindView{
	"autoscaling.k8s.io/verticalpodautoscalers": {sections: coreVPASections},
}

func coreReplicaSetSections(obj map[string]any, _ time.Time) []Section {
	desired, ready, available := n64(obj, "spec", "replicas"), n64(obj, "status", "readyReplicas"), n64(obj, "status", "availableReplicas")
	var short, items []string
	if ready < desired {
		short = append(short, fmt.Sprintf("%d of %d pods are not ready", desired-ready, desired))
	}
	if available < desired {
		short = append(short, fmt.Sprintf("%d pods are not available", desired-available))
	}
	for _, cd := range list(obj, "status", "conditions") {
		msg, status := str(cd, "message"), str(cd, "status")
		switch {
		case msg == "":
		case status == "False":
			items = append(items, str(cd, "type")+": "+msg)
		case status == "True" && str(cd, "type") == "ReplicaFailure":
			items = append(items, msg)
		}
	}
	var out []Section
	// Radar's issues count the missing Pods; what the controller was refused
	// stays either way.
	if len(short) > 0 {
		a := alertSection(ToneUnhealthy, "Issues Detected", "", short...)
		a.Alert.UnlessIssues = true
		out = append(out, a)
	}
	if len(items) > 0 {
		out = append(out, alertSection(ToneUnhealthy, "Issues Detected", "", items...))
	}
	owner := Field{}
	if refs := list(obj, "metadata", "ownerReferences"); len(refs) > 0 {
		owner = coreNamed("Owner", str(refs[0], "kind"), coreGroup(str(refs[0], "apiVersion")), coreNS(obj), str(refs[0], "name"))
	}
	g := &Grid{Columns: []string{"Container", "Image"}}
	for _, c := range list(obj, "spec", "template", "spec", "containers") {
		g.Rows = append(g.Rows, []string{str(c, "name"), str(c, "image")})
	}
	return append(out,
		factSection("Status", kv("Replicas", fmt.Sprintf("%d/%d", ready, desired)), kv("Available", val(obj, "status", "availableReplicas")),
			owner, kv("Revision", strMap(obj, "metadata", "annotations")["deployment.kubernetes.io/revision"])),
		Section{Title: "Selector", Tags: coreSelectorAt(obj, "spec", "selector")},
		Section{Title: "Containers", Grid: g})
}

func coreOr(obj map[string]any, fallback int64, path ...string) int64 {
	if n, ok := num(obj, path...); ok {
		return n
	}
	return fallback
}

func coreJobSections(obj map[string]any, now time.Time) []Section {
	is := func(typ string) map[string]any {
		for _, cd := range list(obj, "status", "conditions") {
			if str(cd, "type") == typ && str(cd, "status") == "True" {
				return cd
			}
		}
		return nil
	}
	failed, complete := is("Failed"), is("Complete")
	limit, failures := coreOr(obj, 6, "spec", "backoffLimit"), n64(obj, "status", "failed")
	var out []Section
	switch {
	case failed != nil:
		text := "Job failed: " + str(failed, "reason")
		switch str(failed, "reason") {
		case "BackoffLimitExceeded":
			text = fmt.Sprintf("Job failed: reached backoff limit (%d retries)", limit)
		case "DeadlineExceeded":
			text = fmt.Sprintf("Job failed: exceeded active deadline (%ds)", n64(obj, "spec", "activeDeadlineSeconds"))
		default:
			if msg := str(failed, "message"); msg != "" {
				text += " - " + msg
			}
		}
		out = append(out, issueAlert(ToneUnhealthy, "Job Issues", text))
	case complete != nil:
		out = append(out, alertSection(ToneHealthy, "Job Completed Successfully", ""))
	case failures > 0:
		out = append(out, alertSection(ToneUnhealthy, "Job Issues", fmt.Sprintf("%d pod(s) failed — ", failures)+
			cond(limit > failures, fmt.Sprintf("%d retries remaining", limit-failures), "no retries remaining")))
	}
	if dig(obj, "spec", "suspend") == true && failed == nil && (complete != nil || failures == 0) {
		if strMap(obj, "metadata", "labels")["kueue.x-k8s.io/queue-name"] != "" {
			out = append(out, alertSection(ToneNeutral, "Held by Kueue until admitted", "See Kueue admission for the queue and admission evidence."))
		} else {
			out = append(out, alertSection(ToneNeutral, "Job Suspended", "Pods will not be created until this Job is resumed."))
		}
	}
	duration := ""
	if start := stamp(obj, "status", "startTime"); !start.IsZero() {
		end := stamp(obj, "status", "completionTime")
		for _, cd := range []map[string]any{failed, complete} {
			if end.IsZero() {
				end = stamp(cd, "lastTransitionTime")
			}
		}
		duration = cond(end.IsZero(), longSpan(now.Sub(start))+" (running)", longSpan(end.Sub(start)))
	}
	completions := max(n64(obj, "spec", "completions"), 1)
	seconds := func(label, key string) Field {
		n, ok := num(obj, "spec", key)
		return kv(label, cond(ok, fmt.Sprintf("%ds", n), ""))
	}
	return append(out,
		factSection("Status",
			kv("Succeeded", fmt.Sprint(n64(obj, "status", "succeeded"))), kv("Failed", fmt.Sprint(failures)),
			kv("Active", fmt.Sprint(n64(obj, "status", "active"))),
			kv("Completions", fmt.Sprintf("%d/%d", n64(obj, "status", "succeeded"), completions)), kv("Duration", duration)),
		factSection("Configuration",
			kv("Parallelism", fmt.Sprint(coreOr(obj, 1, "spec", "parallelism"))), kv("Completions", fmt.Sprint(completions)),
			kv("Backoff Limit", fmt.Sprint(limit)), seconds("Deadline", "activeDeadlineSeconds"), seconds("TTL After Finish", "ttlSecondsAfterFinished")))
}

func coreCronJobSections(obj map[string]any, now time.Time) []Section {
	last, success := str(obj, "status", "lastScheduleTime"), str(obj, "status", "lastSuccessfulTime")
	active := list(obj, "status", "active")
	var out []Section
	switch {
	case dig(obj, "spec", "suspend") == true:
		out = append(out, alertSection(ToneNeutral, "CronJob Suspended", "No new jobs will be scheduled until this CronJob is resumed."))
	case last == "":
		out = append(out, alertSection(ToneNeutral, "Never Scheduled", "Kubernetes has not recorded a scheduled run. Check the schedule and controller Events."))
	case len(active) == 0 && stamp(obj, "status", "lastScheduleTime").After(stamp(obj, "status", "lastSuccessfulTime")):
		out = append(out, alertSection(ToneNeutral, "Latest completion not verified",
			"No successful completion is recorded after the latest scheduled run. Last success: "+coreAgo(success, now, "never")+". Inspect the Job history to check the execution outcome."))
	}
	schedule := str(obj, "spec", "schedule")
	when := func(s string) string { return cond(s == "", "Never", whenText(s, now)) }
	deadline := "None"
	if n, ok := num(obj, "spec", "startingDeadlineSeconds"); ok {
		deadline = fmt.Sprintf("%ds", n)
	}
	out = append(out,
		factSection("Schedule", kv("Schedule", schedule), kv("Human", cronWords(schedule)),
			kv("Time Zone", firstNonEmpty(str(obj, "spec", "timeZone"), "Controller local time (zone not reported)")),
			kv("Suspend", coreYesNo(dig(obj, "spec", "suspend") == true)),
			kv("Last Schedule", when(last)), kv("Last Success", when(success)), kv("Active Jobs", fmt.Sprint(len(active)))),
		factSection("Configuration", kv("Concurrency", firstNonEmpty(str(obj, "spec", "concurrencyPolicy"), "Allow")),
			kv("Starting Deadline", deadline), kv("Success History", fmt.Sprint(coreOr(obj, 3, "spec", "successfulJobsHistoryLimit"))),
			kv("Failed History", fmt.Sprint(coreOr(obj, 1, "spec", "failedJobsHistoryLimit")))))
	jobs := Section{Title: "Active Jobs"}
	for _, j := range active {
		jobs.Fields = append(jobs.Fields, refFact("Job", "Job", "batch", firstNonEmpty(str(j, "namespace"), coreNS(obj)), str(j, "name")))
	}
	jobs.Fields = nonEmpty(jobs.Fields...)
	return append(out, jobs)
}

var coreHPAStates = map[hpadiag.State]struct {
	label string
	tone  Tone
}{
	hpadiag.StateOK:                 {"Stable", ToneHealthy},
	hpadiag.StateScalingUp:          {"Scaling Up", ToneDegraded},
	hpadiag.StateScalingDown:        {"Scaling Down", ToneDegraded},
	hpadiag.StateLimitedMax:         {"Maxed", ToneDegraded},
	hpadiag.StateLimitedMin:         {"At min", ToneNeutral},
	hpadiag.StateMetricsUnavailable: {"Metrics unavailable", ToneUnhealthy},
	hpadiag.StateMetricsIncomplete:  {"Metrics incomplete", ToneDegraded},
	hpadiag.StateUnableToScale:      {"Unable to scale", ToneUnhealthy},
	hpadiag.StateScaledToZero:       {"Scaled to zero", ToneNeutral},
	hpadiag.StateDisabled:           {"Disabled", ToneNeutral},
	hpadiag.StatePinned:             {"Pinned", ToneNeutral},
	hpadiag.StateStale:              {"Stale", ToneNeutral},
	hpadiag.StateStabilized:         {"Stabilized", ToneNeutral},
}

func coreHPASections(obj map[string]any, now time.Time) []Section {
	var d *hpadiag.Diagnosis
	if h := typed[autoscalingv2.HorizontalPodAutoscaler](obj); h != nil && len(strMap(obj, "spec")) > 0 {
		d = hpadiag.Analyze(h)
	}
	var out []Section
	if d != nil {
		out = append(out, coreHPADiagnosis(d))
	}
	last := str(obj, "status", "lastScaleTime")
	out = append(out, factSection("Scaling", coreTarget(obj, "spec", "scaleTargetRef"),
		kv("Current", val(obj, "status", "currentReplicas")), kv("Desired", val(obj, "status", "desiredReplicas")),
		kv("Min", firstNonEmpty(val(obj, "spec", "minReplicas"), "1")), kv("Max", val(obj, "spec", "maxReplicas")),
		kv("Last Scale", whenText(last, now))))

	specs := list(obj, "spec", "metrics")
	ms := Section{Title: "Metrics"}
	if d != nil && len(d.Metrics) > 0 {
		for i, m := range d.Metrics {
			x := Card{Title: m.Name, Sub: m.Type, Badge: strings.ReplaceAll(m.Status, "_", " "), Fields: nonEmpty(kv("Current", m.Current), kv("Target", m.Target))}
			switch m.Status {
			case "ok":
				x.Tone = ToneHealthy
			case "missing":
				x.Tone = ToneDegraded
			}
			if i < len(specs) && str(specs[i], "type") == "Object" {
				x.Title = firstNonEmpty(str(specs[i], "object", "metric", "name"), x.Title)
				x.Fields = append(x.Fields, coreObjectMetric(obj, specs[i])...)
			}
			ms.Cards = append(ms.Cards, x)
		}
		return append(out, ms, coreConditions(obj, coreHPACondition))
	}
	for i, m := range list(obj, "status", "currentMetrics") {
		var spec map[string]any
		if i < len(specs) {
			spec = specs[i]
		}
		x := Card{Title: firstNonEmpty(str(m, "resource", "name"), str(m, "type"))}
		have, isPct := num(m, "resource", "current", "averageUtilization")
		want, wantPct := num(spec, "resource", "target", "averageUtilization")
		current := cond(isPct, fmt.Sprintf("%d%%", have), val(m, "resource", "current", "averageValue"))
		target := cond(wantPct, fmt.Sprintf("%d%%", want), val(spec, "resource", "target", "averageValue"))
		x.Badge = firstNonEmpty(current, "-") + " / " + firstNonEmpty(target, "-")
		if isPct && wantPct {
			switch {
			case have > want:
				x.Tone = ToneUnhealthy
			case have*10 > want*8:
				x.Tone = ToneDegraded
			default:
				x.Tone = ToneHealthy
			}
		}
		ms.Cards = append(ms.Cards, x)
	}
	sources := Section{Title: "Object metric sources"}
	for _, m := range specs {
		if str(m, "type") == "Object" && m["object"] != nil {
			sources.Cards = append(sources.Cards, Card{Title: str(m, "object", "metric", "name"), Fields: coreObjectMetric(obj, m)})
		}
	}
	return append(out, ms, sources, coreConditions(obj, coreHPACondition))
}

func coreHPADiagnosis(d *hpadiag.Diagnosis) Section {
	st := coreHPAStates[d.State]
	s := Section{Title: "Diagnosis", Cards: []Card{{Title: d.Summary,
		Sub:   fmt.Sprintf("%d/%d replicas, bounds %d-%d", d.Bounds.Current, d.Bounds.Desired, d.Bounds.Min, d.Bounds.Max),
		Badge: firstNonEmpty(st.label, "Unknown"), Tone: st.tone}}}
	for _, r := range d.Reasons {
		x := Card{Title: "Evidence", Sub: strings.Join(nonEmptyTexts(strings.ReplaceAll(string(r.ID), "_", " "), r.ConditionType, r.ConditionReason), " · ")}
		// The headline said it already when the reason named the state.
		if string(r.ID) != string(d.State) && r.Message != d.Summary {
			x.Lines = append(x.Lines, r.Message)
		}
		if r.Detail != "" {
			// Only a reason built from a condition carries Kubernetes' own words.
			x.Lines = append(x.Lines, cond(r.ConditionType != "", "Kubernetes: “"+r.Detail+"”", r.Detail))
		}
		s.Cards = append(s.Cards, x)
	}
	return s
}

func coreObjectMetric(obj, m map[string]any) []Field {
	kind, group := str(m, "object", "describedObject", "kind"), coreGroup(str(m, "object", "describedObject", "apiVersion"))
	ns, name := coreNS(obj), str(m, "object", "describedObject", "name")
	// The metrics API reads a Namespace metric of the HPA's own namespace,
	// whatever name the HPA gives.
	own := kind == "Namespace" && group == ""
	if own {
		name, ns = ns, ""
	}
	sel := coreSelectorAt(m, "object", "metric", "selector")
	return nonEmpty(coreNamed("Object", kind, group, ns, name), kv("API Group", group), kv("Selector", strings.Join(sel, ", ")),
		kv("Scope", cond(own, "This HPA's namespace", "")))
}

func coreHPACondition(cd map[string]any) Tone {
	typ, status := str(cd, "type"), str(cd, "status")
	says := strings.ToLower(str(cd, "reason") + " " + str(cd, "message"))
	switch {
	case typ != "ScaledToZero" && typ != "ScalingLimited":
		return corePolarity(cd)
	case status == "False":
		return ToneHealthy
	case status != "True" || typ == "ScaledToZero":
		return ToneNeutral
	case strings.Contains(says, "toomany") || strings.Contains(says, "maximum"):
		return ToneDegraded
	case strings.Contains(says, "toofew") || strings.Contains(says, "minimum"):
		return ToneHealthy
	}
	return ToneDegraded
}

func corePDBSections(obj map[string]any, _ time.Time) []Section {
	current, known := num(obj, "status", "currentHealthy")
	desired, wants := num(obj, "status", "desiredHealthy")
	allowed, counted := num(obj, "status", "disruptionsAllowed")
	expected := n64(obj, "status", "expectedPods")
	var out []Section
	switch {
	case known && wants && current < desired:
		out = append(out, alertSection(ToneUnhealthy, "Issues Detected", fmt.Sprintf("Insufficient healthy pods (%d healthy, %d desired)", current, desired)))
	case counted && allowed == 0 && expected > 0:
		out = append(out, alertSection(ToneDegraded, "Issues Detected", "No disruptions currently allowed"))
	}
	typ, value := "", ""
	if v := val(obj, "spec", "maxUnavailable"); v != "" {
		typ, value = "Max Unavailable", v
	} else if v := val(obj, "spec", "minAvailable"); v != "" {
		typ, value = "Min Available", v
	}
	tone := cond(wants && current >= desired, ToneHealthy, ToneUnhealthy)
	pods := factSection("Pod Status", inkFact("Current Healthy", val(obj, "status", "currentHealthy"), tone),
		kv("Desired Healthy", val(obj, "status", "desiredHealthy")), kv("Expected Pods", val(obj, "status", "expectedPods")))
	if known && expected > 0 {
		pods.Progress = &Progress{Pct: min(100, float64(current)/float64(expected)*100), Tone: tone, Left: "Health", Right: fmt.Sprintf("%d/%d healthy", current, expected)}
	}
	return append(out,
		factSection("Budget", kv("Budget Type", typ), kv("Budget Value", value),
			inkFact("Disruptions", cond(counted, fmt.Sprintf("%d allowed", allowed), ""), cond(allowed > 0, ToneHealthy, ToneUnhealthy)),
			kv("Eviction Policy", str(obj, "spec", "unhealthyPodEvictionPolicy"))),
		pods, coreSelectorSection("Selector", "All pods in namespace", coreSelectorAt(obj, "spec", "selector")))
}

func coreVPASections(obj map[string]any, _ time.Time) []Section {
	unsupported, provided := condition(obj, "ConfigUnsupported") == "True", condition(obj, "RecommendationProvided")
	var out []Section
	if unsupported {
		out = append(out, alertSection(ToneUnhealthy, "Configuration Unsupported", str(conditionOf(obj, "ConfigUnsupported"), "message")))
	} else if provided == "False" {
		out = append(out, alertSection(ToneDegraded, "No Recommendations", firstNonEmpty(str(conditionOf(obj, "RecommendationProvided"), "message"),
			"VPA has not produced recommendations yet — insufficient metrics data")))
	}
	if provided == "True" && condition(obj, "LowConfidence") == "True" {
		out = append(out, alertSection(ToneNeutral, "Low Confidence", "Recommendations are based on limited data — consider waiting for more metrics"))
	}
	mode := firstNonEmpty(str(obj, "spec", "updatePolicy", "updateMode"), "Auto")
	conf := factSection("Configuration", coreTarget(obj, "spec", "targetRef"),
		inkFact("Update Mode", mode, map[string]Tone{"Auto": ToneHealthy, "Recreate": ToneDegraded}[mode]))
	if mode == "Off" {
		conf.Note = "Recommendation-only mode — no automatic updates"
	}
	out = append(out, conf)
	rec := &Grid{Columns: []string{"Container", "Estimate", "CPU", "Memory"}}
	for _, r := range list(obj, "status", "recommendation", "containerRecommendations") {
		name := str(r, "containerName")
		for _, e := range [][2]string{{"Target", "target"}, {"Lower Bound", "lowerBound"}, {"Upper Bound", "upperBound"}, {"Uncapped", "uncappedTarget"}} {
			if e[1] == "uncappedTarget" && r[e[1]] == nil {
				continue
			}
			rec.Rows = append(rec.Rows, []string{name, e[0], firstNonEmpty(val(r, e[1], "cpu"), "-"), firstNonEmpty(val(r, e[1], "memory"), "-")})
			name = ""
		}
	}
	policy := Section{Title: "Resource Policy"}
	for _, p := range list(obj, "spec", "resourcePolicy", "containerPolicies") {
		bound := func(key string) string {
			return strings.Join(slices.DeleteFunc([]string{"CPU: " + val(p, key, "cpu"), "Mem: " + val(p, key, "memory")},
				func(s string) bool { return strings.HasSuffix(s, ": ") }), " · ")
		}
		policy.Cards = append(policy.Cards, Card{Title: firstNonEmpty(str(p, "containerName"), "*"), Badge: str(p, "mode"), Fields: nonEmpty(
			kv("Min Allowed", bound("minAllowed")), kv("Max Allowed", bound("maxAllowed")),
			kv("Controlled", strings.Join(texts(p, "controlledResources"), ", ")), kv("Controlled Values", str(p, "controlledValues")))})
	}
	return append(out, Section{Title: "Recommendations", Grid: rec}, policy)
}
