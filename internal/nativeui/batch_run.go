package nativeui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/skyhook-io/radar/internal/server"
)

// The rules behind the run page of batch kinds
// (web/src/components/execution/BatchExecutionView.tsx and its neighbours).

type batchRun = server.WorkloadRun

func runKey(r *batchRun) string {
	if r == nil {
		return ""
	}
	return r.Kind + "/" + r.Namespace + "/" + r.Name
}

// runsKind is whether a kind's page is about what it ran.
func runsKind(item KindItem) bool {
	switch item.Group {
	case "batch":
		return item.Kind == "Job" || item.Kind == "CronJob"
	case "argoproj.io":
		return item.Kind == "Workflow" || item.Kind == "CronWorkflow" || argoTemplateKind(item.Kind)
	case "keda.sh":
		return item.Kind == "ScaledJob"
	case "jobset.x-k8s.io":
		return item.Kind == "JobSet"
	}
	return false
}

func argoTemplateKind(kind string) bool {
	return kind == "WorkflowTemplate" || kind == "ClusterWorkflowTemplate"
}

// parentKind is whether a kind starts runs, rather than being one.
func parentKind(kind string) bool { return kind != "Job" && kind != "Workflow" }

// runsParent is a kind whose logs are those of one of its runs.
func runsParent(item KindItem) bool { return runsKind(item) && parentKind(item.Kind) }

func configurationTitle(kind string) string {
	switch kind {
	case "CronJob":
		return "Schedule & job definition"
	case "CronWorkflow":
		return "Schedule & workflow definition"
	case "ScaledJob":
		return "Trigger & job definition"
	case "WorkflowTemplate", "ClusterWorkflowTemplate":
		return "Current definition"
	case "Job":
		return "Job definition"
	case "JobSet":
		return "JobSet details"
	}
	return "Workflow definition"
}

func childWord(kind string) string {
	switch kind {
	case "CronJob", "ScaledJob":
		return "Jobs"
	case "CronWorkflow", "WorkflowTemplate", "ClusterWorkflowTemplate":
		return "Workflows"
	}
	return "runs"
}

// runPhaseText is a run's phase in words. A Job being deleted whose Pods are
// still ending has no active Pods, so its phase reads Pending.
func runPhaseText(r *batchRun, short bool) string {
	if r.Deleting && r.Phase == "Pending" {
		return "Deleting"
	}
	phase := r.Phase
	if short {
		phase = map[string]string{"Succeeded": "OK", "Running": "Run", "Pending": "Pend"}[phase]
		phase = cmp.Or(phase, r.Phase)
	}
	return phase + cond(r.Deleting, " · deleting", "")
}

func batchTone(phase string) Tone {
	switch phase {
	case "Succeeded", "Complete":
		return ToneHealthy
	case "Failed", "Error":
		return ToneUnhealthy
	case "Pending", "Suspended":
		return ToneDegraded
	}
	return ToneNeutral
}

func runSpan(d time.Duration) string {
	s := int(max(0, d).Seconds())
	switch m, h := s/60, s/3600; {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case m < 60:
		return fmt.Sprintf("%dm %ds", m, s%60)
	case h < 48:
		return fmt.Sprintf("%dh %dm", h, m%60)
	default:
		return fmt.Sprintf("%dd %dh", h/24, h%24)
	}
}

func runAgo(value string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, value)
	switch {
	case err != nil:
		return value
	case now.Sub(t) < time.Minute:
		return "just now"
	}
	return runSpan(now.Sub(t)) + " ago"
}

func runDuration(r *batchRun, now time.Time) string {
	start, err := time.Parse(time.RFC3339, r.StartedAt)
	if err != nil {
		return ""
	}
	end := now
	if r.FinishedAt != "" {
		if end, err = time.Parse(time.RFC3339, r.FinishedAt); err != nil {
			return ""
		}
	}
	if end.Before(start) {
		return ""
	}
	return runSpan(end.Sub(start))
}

func runBegan(r *batchRun) string { return cmp.Or(r.StartedAt, r.ScheduledAt, r.FinishedAt) }

func runStamp(r *batchRun) int64 {
	var out int64
	for _, v := range []string{r.StartedAt, r.ScheduledAt, r.FinishedAt} {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			out = max(out, t.UnixMilli())
		}
	}
	return out
}

func compareRuns(a, b *batchRun) int {
	rank := func(phase string) int {
		switch phase {
		case "Failed", "Error":
			return 0
		case "Running", "Pending":
			return 1
		case "Succeeded":
			return 2
		}
		return 3
	}
	return cmp.Or(cond(a.Active, 0, 1)-cond(b.Active, 0, 1), cmp.Compare(runStamp(b), runStamp(a)),
		rank(a.Phase)-rank(b.Phase), strings.Compare(a.Name, b.Name))
}

// defaultRun is the run shown until one is chosen: what runs now, else the
// latest.
func defaultRun(runs []batchRun) *batchRun {
	var out *batchRun
	for i := range runs {
		if out == nil || compareRuns(&runs[i], out) < 0 {
			out = &runs[i]
		}
	}
	return out
}

func runWork(r *batchRun) string {
	pods := func(n int) string { return cond(n == 1, "pod", "pods") }
	switch {
	case r.PodTotal > 0 && r.PodRunning > 0:
		return fmt.Sprintf("%d %s %s", r.PodRunning, cond(r.Kind == "jobs", "active", "running"), pods(r.PodRunning))
	case r.PodTotal > 0 && r.PodPending > 0 && r.PodSucceeded == 0 && r.PodFailed == 0:
		return fmt.Sprintf("%d pending %s", r.PodPending, pods(r.PodPending))
	case r.PodTotal > 0 && r.PodFailed > 0 && r.Phase != "Succeeded":
		return fmt.Sprintf("%d/%d pods failed", r.PodFailed, r.PodTotal)
	case r.PodTotal > 0:
		return fmt.Sprintf("%d/%d completed pods", r.PodSucceeded, r.PodTotal)
	case r.Desired > 0:
		return fmt.Sprintf("%d/%d completions", r.Succeeded, r.Desired)
	}
	return "work unknown"
}

type phaseCounts struct{ running, failed, succeeded int }

func countRuns(runs []batchRun) (n phaseCounts) {
	for _, r := range runs {
		n.running += cond(r.Active, 1, 0)
		n.failed += cond(failedPhase(r.Phase), 1, 0)
		n.succeeded += cond(r.Phase == "Succeeded", 1, 0)
	}
	return n
}

// runRetention is how many finished runs the parent keeps.
func runRetention(kind string, obj map[string]any, n phaseCounts) string {
	defaults := kind == "CronJob" || kind == "CronWorkflow"
	if !defaults && kind != "ScaledJob" {
		return ""
	}
	limit := func(key string, fallback int64) int64 {
		if v, ok := num(obj, "spec", key); ok {
			return v
		}
		return cond(defaults, fallback, -1)
	}
	ok, bad := limit("successfulJobsHistoryLimit", 3), limit("failedJobsHistoryLimit", 1)
	var kept, reached []string
	for _, x := range []struct {
		limit int64
		have  int
		name  string
		word  string
	}{{ok, n.succeeded, "succeeded", "Success"}, {bad, n.failed, "failed", "Failure"}} {
		if x.limit < 0 {
			continue
		}
		kept = append(kept, cond(x.limit == 0, "no "+x.name, fmt.Sprintf("latest %d %s", x.limit, x.name)))
		if x.limit > 0 && int64(x.have) >= x.limit {
			reached = append(reached, x.word)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	out := "Keeps " + strings.Join(kept, " / ") + "."
	switch len(reached) {
	case 2:
		out += " Success and failure limits reached."
	case 1:
		out += " " + reached[0] + " limit reached."
	}
	return out
}

func emptyRuns(kind string, obj map[string]any, now time.Time) (title, text string) {
	if argoTemplateKind(kind) {
		return "No retained Workflows use this definition", "No readable Workflow objects currently reference this definition."
	}
	if last := cmp.Or(str(obj, "status", "lastScheduleTime"), str(obj, "status", "lastScheduledTime")); last != "" {
		return "No retained runs", "This resource last scheduled work " + runAgo(last, now) + ", but its " + childWord(kind) + " are no longer retained in Kubernetes."
	}
	return "No runs yet", "Kubernetes does not currently have retained " + childWord(kind) + " for this resource."
}

// runFacts are the rows of the selected run.
func runFacts(r *batchRun, obj map[string]any, wf *wfModel, kind string, now time.Time) []Field {
	var out []Field
	add := func(label, value string) {
		if value != "" {
			out = append(out, Field{Label: label, Value: value})
		}
	}
	members := kind == "JobSet"
	if j := r.JobSet; j != nil {
		add("Role", j.ReplicatedJob)
		add("JobSet restart attempt", hashed(j.RestartAttempt))
		add("Job restart attempt", hashed(j.JobRestartAttempt))
	}
	add("Started", cond(r.StartedAt != "", runAgo(r.StartedAt, now), "-"))
	add("Finished", cond(r.FinishedAt != "", runAgo(r.FinishedAt, now), cond(r.Active, "Running", "-")))
	add("Duration", cmp.Or(runDuration(r, now), "-"))
	add("Progress", r.Progress)
	if !members && (parentKind(kind) || r.Trigger != "" || r.ScheduledAt != "") {
		trigger := map[string]string{"manual": "Manual", "event": "Event"}[r.Trigger]
		add("Trigger", cmp.Or(trigger, cond(r.ScheduledAt != "", "Cron schedule", "-")))
	}
	if r.ScheduledAt != "" {
		add("Cron scheduled", runAgo(r.ScheduledAt, now))
		delay := "-"
		due, err1 := time.Parse(time.RFC3339, r.ScheduledAt)
		began, err2 := time.Parse(time.RFC3339, r.StartedAt)
		if err1 == nil && err2 == nil && !began.Before(due) {
			delay = runSpan(began.Sub(due))
		}
		add("Start delay", delay)
	}
	add("Parallelism", cond(r.Parallelism > 0, fmt.Sprint(r.Parallelism), "-"))
	add("Pods", cmp.Or(wf.podText(r), "-"))
	if r.Kind == "workflows" {
		add("Execution nodes", cmp.Or(wf.nodeText(), "-"))
		add("Resource duration", wf.resourceText())
		return out
	}
	limit, ok := num(obj, "spec", "backoffLimit")
	if !ok {
		limit = 6
	}
	add("Retry limit", plural(int(limit), "retry", "retries"))
	return out
}

func hashed(s string) string { return cond(s == "", "", "#"+s) }

// memberIndexes place a Job in its JobSet.
func memberIndexes(j *server.JobSetMember) []string {
	if j == nil {
		return nil
	}
	var out []string
	add := func(label, index, total string) {
		if index != "" {
			out = append(out, label+": #"+index+cond(total != "", " / "+total, ""))
		}
	}
	add("Job index", j.JobIndex, j.ReplicatedJobReplicas)
	add("Global index", j.GlobalIndex, j.GlobalReplicas)
	if j.GroupName != "" {
		out = append(out, "Group: "+j.GroupName)
	}
	add("Group index", j.GroupIndex, j.GroupReplicas)
	return out
}

func jobSteps(r *batchRun, job map[string]any) []runStep {
	var out []runStep
	add := func(at, label, detail string, tone Tone, plain bool) {
		if at != "" {
			out = append(out, runStep{at, label, detail, tone, plain})
		}
	}
	add(r.ScheduledAt, "Cron scheduled", "", ToneNeutral, true)
	add(r.StartedAt, "Job started", "", ToneNeutral, true)
	is := func(typ string) bool { return str(conditionOf(job, typ), "status") == "True" }
	for _, c := range list(job, "status", "conditions") {
		typ := str(c, "type")
		if str(c, "status") != "True" || typ == "SuccessCriteriaMet" && is("Complete") || typ == "FailureTarget" && is("Failed") {
			continue
		}
		label, tone := spacedWords(typ), ToneNeutral
		switch typ {
		case "Complete":
			label, tone = "Job completed", ToneHealthy
		case "Failed":
			label, tone = "Job failed", ToneUnhealthy
		case "FailureTarget":
			label, tone = "Job is failing", ToneUnhealthy
		case "SuccessCriteriaMet":
			label, tone = "Completion target reached", ToneHealthy
		case "Suspended":
			label, tone = "Job suspended", ToneDegraded
		}
		add(cmp.Or(str(c, "lastTransitionTime"), str(c, "lastProbeTime")), label, cmp.Or(str(c, "message"), str(c, "reason")), tone, false)
	}
	if len(out) == 0 {
		add(r.FinishedAt, "Job "+strings.ToLower(r.Phase), r.Message, cond(r.Phase == "Failed", ToneUnhealthy, ToneHealthy), false)
	}
	slices.SortStableFunc(out, func(a, b runStep) int { return compareStarts(a.at, b.at) })
	return out
}

func spacedWords(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' && s[i-1] >= 'a' && s[i-1] <= 'z' {
			b.WriteByte(' ')
		}
		b.WriteRune(cond(r == '_', ' ', r))
	}
	return b.String()
}

// runEvents put a parent's runs on its timeline.
func runEvents(runs []batchRun) []TimelineEvent {
	var out []TimelineEvent
	for _, r := range runs {
		kind, version := "Job", "batch/v1"
		if r.Kind == "workflows" {
			kind, version = "Workflow", "argoproj.io/v1alpha1"
		}
		var created *time.Time
		if t, err := time.Parse(time.RFC3339, cmp.Or(r.StartedAt, r.ScheduledAt)); err == nil {
			created = &t
		}
		add := func(what, at, typ, reason, message string) {
			t, err := time.Parse(time.RFC3339, at)
			if err != nil {
				return
			}
			out = append(out, TimelineEvent{ID: "batch-run:" + r.Kind + ":" + r.Namespace + ":" + r.Name + ":" + what, Timestamp: t, Source: "historical",
				Kind: kind, APIVersion: version, Namespace: r.Namespace, Name: r.Name, EventType: typ, Reason: reason, Message: message, CreatedAt: created})
		}
		add("scheduled", r.ScheduledAt, "Normal", kind+" scheduled", "")
		add("started", r.StartedAt, "Normal", kind+" started", "")
		verb := map[string]string{"Succeeded": "succeeded", "Failed": "failed", "Error": "errored"}[r.Phase]
		add("finished", r.FinishedAt, cond(failedPhase(r.Phase), "Warning", "Normal"), kind+" "+cmp.Or(verb, strings.ToLower(r.Phase)), r.Message)
	}
	slices.SortStableFunc(out, func(a, b TimelineEvent) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), strings.Compare(a.ID, b.ID))
	})
	return out
}

// What a run executes (web/src/components/execution/execution-definition.ts).

type execUnit struct{ name, typ, image, command, requests, limits string }

type execDefinition struct {
	shape                                 string
	units                                 []execUnit
	templates, configMaps, secrets, pulls []string
	account, retry, deadline, ttl, atOnce string
}

func (d *execDefinition) equal(o *execDefinition) bool {
	return d == nil || o == nil || fmt.Sprintf("%+v", *d) == fmt.Sprintf("%+v", *o)
}

func definitionOf(kind string, obj map[string]any) *execDefinition {
	sub := func(path ...string) map[string]any { m, _ := dig(obj, path...).(map[string]any); return m }
	if obj == nil {
		return nil
	}
	switch kind {
	case "Job", "jobs":
		return jobDefinition(sub("spec"))
	case "CronJob":
		return jobDefinition(sub("spec", "jobTemplate", "spec"))
	case "ScaledJob":
		return jobDefinition(sub("spec", "jobTargetRef"))
	case "CronWorkflow":
		return argoDefinition(sub("spec", "workflowSpec"))
	case "WorkflowTemplate", "ClusterWorkflowTemplate":
		return argoDefinition(sub("spec"))
	case "Workflow", "workflows":
		if stored := sub("status", "storedWorkflowTemplateSpec"); stored != nil {
			return argoDefinition(stored)
		}
		return argoDefinition(sub("spec"))
	}
	return nil
}

func jobDefinition(spec map[string]any) *execDefinition {
	pod, _ := dig(spec, "template", "spec").(map[string]any)
	mains, inits := list(pod, "containers"), list(pod, "initContainers")
	out := &execDefinition{shape: "Pod · " + plural(len(mains), "container", "containers")}
	if len(inits) > 0 {
		out.shape += fmt.Sprintf(" · %d init", len(inits))
	}
	for _, c := range inits {
		out.units = append(out.units, execUnitOf(c, "Init container", ""))
	}
	for _, c := range mains {
		out.units = append(out.units, execUnitOf(c, "Container", ""))
	}
	out.needs(pod, append(slices.Clone(inits), mains...))
	get := func(key string, fallback int64) int64 {
		if n, ok := num(spec, key); ok {
			return n
		}
		return fallback
	}
	seconds := func(key string) string {
		if n, ok := num(spec, key); ok {
			return fmt.Sprintf("%ds", n)
		}
		return ""
	}
	out.account = cmp.Or(str(pod, "serviceAccountName"), "default")
	out.retry = fmt.Sprintf("Backoff limit %d · restart %s", get("backoffLimit", 6), cmp.Or(str(pod, "restartPolicy"), "Never"))
	out.deadline, out.ttl = seconds("activeDeadlineSeconds"), seconds("ttlSecondsAfterFinished")
	out.atOnce = fmt.Sprintf("%d parallel · %s · %s", get("parallelism", 1), plural(int(get("completions", 1)), "completion", "completions"), cmp.Or(str(spec, "completionMode"), "NonIndexed"))
	out.settle()
	return out
}

func argoDefinition(spec map[string]any) *execDefinition {
	out := &execDefinition{account: cmp.Or(str(spec, "serviceAccountName"), "default"), retry: "Not configured"}
	templates := list(spec, "templates")
	var entry map[string]any
	var ran []map[string]any
	var retries []string
	retry := func(name string, obj map[string]any, path ...string) {
		if r, ok := dig(obj, path...).(map[string]any); ok {
			retries = append(retries, argoRetry(name, r))
		}
	}
	retry("Defaults", spec, "templateDefaults", "retryStrategy")
	retry("Workflow", spec, "retryStrategy")
	for _, t := range templates {
		name := str(t, "name")
		if entry == nil && name != "" && name == str(spec, "entrypoint") {
			entry = t
		}
		for key, typ := range map[string]string{"container": "Container", "script": "Script"} {
			if c, ok := t[key].(map[string]any); ok {
				ran = append(ran, c)
				if c["resources"] == nil && t["resources"] != nil {
					c = maps.Clone(c)
					c["resources"] = t["resources"]
				}
				out.units = append(out.units, execUnitOf(c, typ, name))
			}
		}
		for _, c := range list(t, "containerSet", "containers") {
			ran = append(ran, c)
			out.units = append(out.units, execUnitOf(c, "Container", name+"/"+str(c, "name")))
		}
		out.needs(t, nil)
		retry(cmp.Or(name, "template"), t, "retryStrategy")
		for _, task := range templateTasks(t) {
			if r := templateRefOf(task, "templateRef", "", true); r != nil {
				out.templates = append(out.templates, r.kind()+"/"+r.name)
			}
		}
	}
	out.needs(spec, ran)
	if len(retries) > 0 {
		out.retry = strings.Join(retries, " · ")
	}
	ref := templateRefOf(spec, "workflowTemplateRef", "", false)
	switch {
	case entry != nil:
		out.shape = argoShape(entry)
	case ref != nil:
		out.shape = ref.kind() + " · " + ref.name
	case len(templates) > 0:
		out.shape = fmt.Sprintf("%d defined %s", len(templates), cond(len(templates) == 1, "template", "templates"))
	default:
		out.shape = "Inline workflow"
	}
	if ref != nil && len(templates) == 0 {
		out.templates = append(out.templates, ref.kind()+"/"+ref.name)
	}
	if n, ok := num(spec, "activeDeadlineSeconds"); ok {
		out.deadline = fmt.Sprintf("%ds", n)
	}
	if n, ok := num(spec, "parallelism"); ok {
		out.atOnce = fmt.Sprintf("%d maximum", n)
	} else if fast, ok := dig(entry, "dag", "failFast").(bool); ok {
		out.atOnce = "DAG fail-fast " + cond(fast, "on", "off")
	}
	out.settle()
	return out
}

func argoShape(t map[string]any) string {
	name := cmp.Or(str(t, "name"), "entrypoint")
	has := func(key string) bool { return t[key] != nil }
	switch {
	case has("dag"):
		return "DAG · " + name + " · " + plural(len(list(t, "dag", "tasks")), "task", "tasks")
	case has("steps"):
		groups, _ := t["steps"].([]any)
		return "Steps · " + name + " · " + plural(len(templateTasks(t)), "step", "steps") + " in " + plural(len(groups), "group", "groups")
	case has("containerSet"):
		return "Container set · " + name + " · " + plural(len(list(t, "containerSet", "containers")), "container", "containers")
	case has("script"):
		return "Script · " + name
	case has("container"):
		return "Container · " + name
	case has("resource"):
		return "Resource · " + name + " · " + cmp.Or(str(t, "resource", "action"), "operation")
	case has("suspend"):
		return "Suspend · " + name
	case has("http"):
		return "HTTP · " + name
	}
	return "Template · " + name
}

func argoRetry(name string, r map[string]any) string {
	if len(r) == 0 {
		return name + ": until completion"
	}
	limit := "controller limit"
	if v := jsonText(r["limit"]); v != "" {
		limit = v + " retries"
	}
	out := name + ": " + limit + " · " + cmp.Or(str(r, "retryPolicy"), "OnFailure")
	if d := str(r, "backoff", "duration"); d != "" {
		out += " · " + d + " backoff"
	}
	return out
}

func execUnitOf(c map[string]any, typ, fallback string) execUnit {
	return execUnit{name: cmp.Or(str(c, "name"), fallback, typ), typ: typ, image: str(c, "image"),
		command:  strings.Join(append(texts(c, "command"), texts(c, "args")...), " "),
		requests: resourceWords(c, "resources", "requests"), limits: resourceWords(c, "resources", "limits")}
}

func resourceWords(c map[string]any, path ...string) string {
	m, _ := dig(c, path...).(map[string]any)
	var parts []string
	if q, err := resource.ParseQuantity(jsonText(m["cpu"])); err == nil && m["cpu"] != nil {
		parts = append(parts, "CPU "+coresOf(q.AsApproximateFloat64()*1e9))
	}
	if q, err := resource.ParseQuantity(jsonText(m["memory"])); err == nil && m["memory"] != nil {
		parts = append(parts, "memory "+bytesOf(q.AsApproximateFloat64()))
	}
	return strings.Join(parts, " · ")
}

func coresOf(nano float64) string {
	cores := nano / 1e9
	digits := 3
	switch {
	case cores >= 10:
		digits = 1
	case cores >= 1:
		digits = 2
	}
	s := strconv.FormatFloat(cores, 'f', digits, 64)
	s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	return s + cond(s == "1", " core", " cores")
}

func bytesOf(b float64) string {
	const kib, mib, gib = 1 << 10, 1 << 20, 1 << 30
	switch {
	case b >= 10*gib:
		return fmt.Sprintf("%.1f GiB", b/gib)
	case b >= gib:
		return fmt.Sprintf("%.2f GiB", b/gib)
	case b >= mib:
		return fmt.Sprintf("%.0f MiB", b/mib)
	case b >= kib:
		return fmt.Sprintf("%.0f KiB", b/kib)
	}
	return fmt.Sprintf("%.0f B", b)
}

// needs adds the ConfigMaps and Secrets a Pod spec and its containers name.
func (d *execDefinition) needs(pod map[string]any, containers []map[string]any) {
	config := func(m map[string]any, path ...string) {
		if n := str(m, path...); n != "" {
			d.configMaps = append(d.configMaps, n)
		}
	}
	secret := func(m map[string]any, path ...string) {
		if n := str(m, path...); n != "" {
			d.secrets = append(d.secrets, n)
		}
	}
	for _, s := range list(pod, "imagePullSecrets") {
		secret(s, "name")
		d.pulls = append(d.pulls, str(s, "name"))
	}
	for _, c := range containers {
		for _, e := range list(c, "envFrom") {
			config(e, "configMapRef", "name")
			secret(e, "secretRef", "name")
		}
		for _, e := range list(c, "env") {
			config(e, "valueFrom", "configMapKeyRef", "name")
			secret(e, "valueFrom", "secretKeyRef", "name")
		}
	}
	for _, v := range list(pod, "volumes") {
		config(v, "configMap", "name")
		secret(v, "secret", "secretName")
		for _, s := range list(v, "projected", "sources") {
			config(s, "configMap", "name")
			secret(s, "secret", "name")
		}
	}
}

func (d *execDefinition) settle() {
	for _, l := range []*[]string{&d.templates, &d.configMaps, &d.secrets, &d.pulls} {
		slices.Sort(*l)
		*l = slices.Compact(*l)
	}
}

// definitionTarget is the template a CronWorkflow takes its definition from.
func definitionTarget(kind string, obj map[string]any) *wfTemplateRef {
	if kind != "CronWorkflow" {
		return nil
	}
	spec, _ := dig(obj, "spec", "workflowSpec").(map[string]any)
	return templateRefOf(spec, "workflowTemplateRef", str(obj, "metadata", "namespace"), false)
}

// effectiveDefinition lays a CronWorkflow's own workflowSpec over the
// template it references.
func effectiveDefinition(obj, template map[string]any) map[string]any {
	base, _ := template["spec"].(map[string]any)
	if base == nil {
		return obj
	}
	over, _ := dig(obj, "spec", "workflowSpec").(map[string]any)
	spec := maps.Clone(base)
	maps.Copy(spec, over)
	if over["templates"] == nil {
		spec["templates"] = base["templates"]
	}
	byName, order := map[string]map[string]any{}, []string(nil)
	for _, params := range [][]map[string]any{list(base, "arguments", "parameters"), list(over, "arguments", "parameters")} {
		for _, p := range params {
			name := str(p, "name")
			if name == "" {
				continue
			}
			was := byName[name]
			if was == nil {
				order = append(order, name)
				byName[name] = maps.Clone(p)
				continue
			}
			_, value := p["value"]
			_, from := p["valueFrom"]
			maps.Copy(was, p)
			switch {
			case value:
				delete(was, "valueFrom")
			case from:
				delete(was, "value")
			}
		}
	}
	merged := make([]any, 0, len(order))
	for _, n := range order {
		merged = append(merged, byName[n])
	}
	args := map[string]any{}
	for _, s := range []map[string]any{base, over} {
		if a, _ := s["arguments"].(map[string]any); a != nil {
			maps.Copy(args, a)
		}
	}
	args["parameters"] = merged
	spec["arguments"] = args
	out := maps.Clone(obj)
	own, _ := obj["spec"].(map[string]any)
	own = maps.Clone(own)
	own["workflowSpec"] = spec
	out["spec"] = own
	return out
}

func definitionParameters(kind string, obj map[string]any) []map[string]any {
	switch {
	case kind == "CronWorkflow":
		return named(list(obj, "spec", "workflowSpec", "arguments", "parameters"))
	case argoTemplateKind(kind):
		return named(list(obj, "spec", "arguments", "parameters"))
	}
	return nil
}

func named(params []map[string]any) []map[string]any {
	return slices.DeleteFunc(params, func(p map[string]any) bool { return str(p, "name") == "" })
}

func parameterText(p map[string]any) string {
	switch {
	case p["value"] != nil:
		return jsonText(p["value"])
	case p["valueFrom"] != nil:
		return "Resolved at runtime"
	}
	return "Required"
}

// runArguments are the arguments a run was given that its definition does not
// already say.
func runArguments(run map[string]any, kind string, definition map[string]any) []map[string]any {
	said := map[string]string{}
	for _, p := range definitionParameters(kind, definition) {
		said[str(p, "name")] = parameterText(p)
	}
	return slices.DeleteFunc(named(list(run, "spec", "arguments", "parameters")), func(p map[string]any) bool {
		text, ok := said[str(p, "name")]
		return ok && text == parameterText(p)
	})
}

type batchFacts struct {
	state, schedule, concurrency string
	tone                         Tone
	rows                         []Field
}

func batchConfig(kind string, obj map[string]any, runs []batchRun, kueue bool, now time.Time) batchFacts {
	out := batchFacts{}
	row := func(label, value string) { out.rows = append(out.rows, Field{Label: label, Value: value}) }
	suspended, _ := dig(obj, "spec", "suspend").(bool)
	active := len(list(obj, "status", "active")) > 0
	ago := func(key string) string {
		v := str(obj, "status", key)
		return cond(v != "", runAgo(v, now), "Never")
	}
	seconds := func(key, none string) string {
		if n, ok := num(obj, "spec", key); ok {
			return fmt.Sprintf("%ds", n)
		}
		return none
	}
	switch kind {
	case "CronJob", "CronWorkflow":
		out.state = cond(suspended, "Suspended", cond(active, "Active", cond(kind == "CronJob", "Enabled", "Scheduled")))
		out.tone = cond(suspended, ToneDegraded, ToneNeutral)
		out.schedule = cmp.Or(strings.Join(texts(obj, "spec", "schedules"), ", "), str(obj, "spec", "schedule"))
		out.concurrency = cmp.Or(str(obj, "spec", "concurrencyPolicy"), "Allow")
		if kind == "CronJob" {
			row("Last schedule", ago("lastScheduleTime"))
			row("Last success", ago("lastSuccessfulTime"))
			row("Time zone", cmp.Or(str(obj, "spec", "timeZone"), "Controller local time (zone not reported)"))
		} else {
			row("Timezone", cmp.Or(str(obj, "spec", "timezone"), "Cluster default"))
			row("Template", cmp.Or(str(obj, "spec", "workflowSpec", "workflowTemplateRef", "name"), str(obj, "spec", "workflowSpec", "entrypoint"), "-"))
		}
		row("Starting deadline", seconds("startingDeadlineSeconds", "None"))
	case "ClusterWorkflowTemplate":
		row("Scope", "Cluster")
	case "WorkflowTemplate":
	case "ScaledJob":
		out.state, out.tone = scaledJobState(obj)
		var types []string
		for _, t := range list(obj, "spec", "triggers") {
			types = append(types, cmp.Or(str(t, "type"), "trigger"))
		}
		row("Triggers", cmp.Or(strings.Join(types, ", "), "-"))
		row("Polling interval", seconds("pollingInterval", "Default"))
		row("Replica range", fmt.Sprintf("%d min / %s max", n64(obj, "spec", "minReplicaCount"), cmp.Or(jsonText(dig(obj, "spec", "maxReplicaCount")), "-")))
	case "Job":
		out.state = jobPhaseOf(obj)
		out.tone = batchTone(out.state)
		if kueue && out.state == "Suspended" {
			out.state, out.tone = heldByKueue, ToneNeutral
		}
	case "Workflow":
		out.state = cmp.Or(str(obj, "status", "phase"), "Pending")
		out.tone = batchTone(out.state)
		row("Template", cmp.Or(str(obj, "spec", "workflowTemplateRef", "name"), "-"))
		row("Priority", cmp.Or(jsonText(dig(obj, "spec", "priority")), "-"))
	}
	return out
}

const heldByKueue = "Held by Kueue until admitted"

func jobPhaseOf(job map[string]any) string {
	is := func(typ string) bool { return str(conditionOf(job, typ), "status") == "True" }
	suspended, _ := dig(job, "spec", "suspend").(bool)
	switch {
	case suspended || is("Suspended"):
		return "Suspended"
	case n64(job, "status", "active") > 0:
		return "Running"
	case is("Complete"):
		return "Succeeded"
	case is("Failed"):
		return "Failed"
	}
	return "Pending"
}

func scaledJobState(obj map[string]any) (string, Tone) {
	ready, active := conditionOf(obj, "Ready"), conditionOf(obj, "Active")
	switch {
	case str(ready, "status") == "False":
		return cmp.Or(str(ready, "reason"), "NotReady"), ToneUnhealthy
	case str(active, "status") == "True":
		return "Active", ToneHealthy
	case str(active, "status") == "False":
		return "Idle", ToneNeutral
	case str(ready, "status") == "True":
		return "Ready", ToneHealthy
	}
	return "Unknown", ToneNeutral
}
