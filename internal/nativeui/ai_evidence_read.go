package nativeui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// How each Radar tool's result reads as cards: the rules of
// web/src/components/diagnose/investigationEvidence/adapters. A result that is
// not what its tool sends is a gap, never a guess.

var resultLabels = map[string]string{
	"diagnose": "Workload diagnosis", "issues": "Issue scan", "get_resource": "Resource details", "list_resources": "Resource inventory",
	"list_namespaces": "Namespace inventory", "get_events": "Kubernetes events", "get_pod_logs": "Container logs", "get_changes": "Recent changes",
	"get_neighborhood": "Relationships", "get_topology": "Topology", "get_workload_logs": "Workload logs", "wait_for": "Wait",
	"get_prometheus_rules": "Alert rules", "get_helm_release": "Helm release", "get_subject_permissions": "Permissions",
	"query_prometheus": "Prometheus query", "top_resources": "Resource ranking", "get_cluster_audit": "Posture findings",
	"get_cluster_upgrade_readiness": "Upgrade readiness", "get_runtime_versions": "Runtime versions", "list_helm_releases": "Helm releases",
	"list_packages": "Installed packages", "search": "Search results", "discover_metrics": "Metric discovery", "get_cost": "Cost", "get_rightsizing": "Rightsizing",
}

func resultLabel(tool string) string { return orDefault(resultLabels[tool], "Investigation result") }

type payload = map[string]any

func rowsOf(v payload, path ...string) []any { l, _ := dig(v, path...).([]any); return l }

func strs(v payload, path ...string) []string {
	var out []string
	for _, x := range rowsOf(v, path...) {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func objects(v payload, path ...string) []payload {
	var out []payload
	for _, x := range rowsOf(v, path...) {
		if m, ok := x.(payload); ok {
			out = append(out, m)
		}
	}
	return out
}

func yes(v payload, path ...string) bool { b, _ := dig(v, path...).(bool); return b }

func float(v any) (float64, bool) { f, ok := v.(float64); return f, ok }

func words(s string) string { return strings.ReplaceAll(s, "_", " ") }

func namedPath(ns, name string) string {
	if ns == "" {
		return name
	}
	return ns + "/" + name
}

func (ev *aiEvidence) unreadable(src *evSource, label string) {
	ev.limit(orDefault(label, resultLabel(src.tool)), "Radar couldn't summarize this investigation step. Review it in Activity.", "unknown")
}

func (ev *aiEvidence) read(src *evSource) {
	s, label := src.step, resultLabel(src.tool)
	switch {
	case s.IsError != nil && *s.IsError:
		ev.limit(label, orDefault(callError(s.Result), "This investigation step failed."), "error")
		return
	case s.Truncated:
		ev.limit(label, "Only part of this investigation result was saved, so Radar could not summarize it here.", "unknown")
		return
	case strings.TrimSpace(s.Result) == "":
		ev.limit(label, "This investigation step did not return details Radar could summarize.", "unknown")
		return
	case s.IsError == nil:
		ev.limit(label, "Radar cannot confirm whether this investigation step completed successfully.", "unknown")
	}
	var raw any
	if json.Unmarshal([]byte(s.Result), &raw) != nil {
		ev.unreadable(src, "")
		return
	}
	v, _ := raw.(payload)
	switch src.tool {
	case "list_resources", "list_namespaces":
		ev.readList(src, raw)
		return
	}
	if v == nil {
		ev.unreadable(src, "")
		return
	}
	switch src.tool {
	case "diagnose":
		ev.readDiagnose(src, v)
	case "get_resource":
		ev.readResource(src, v)
	case "issues":
		ev.readIssues(src, v)
	case "get_events":
		ev.readEvents(src, v)
	case "get_pod_logs":
		ev.narrowed(src, v)
		if !ev.addLogs(src, payload{"pod": orDefault(src.arg("name"), "Pod"), "container": orDefault(str(v, "container"), src.arg("container")), "logs": v},
			src.args["previous"] == true, strs(v, "warnings"), ev.askedAbout(src, "Pod"), src.arg("namespace")) {
			ev.unreadable(src, "")
		}
	case "get_workload_logs":
		ev.readWorkloadLogs(src, v)
	case "get_changes":
		ev.readChanges(src, v)
	case "search", "list_packages", "list_helm_releases":
		ev.readFound(src, v)
	case "top_resources":
		ev.readRanking(src, v)
	case "get_helm_release":
		ev.readHelm(src, v)
	case "get_subject_permissions":
		ev.readPermissions(src, v)
	case "get_cluster_audit", "get_cluster_upgrade_readiness":
		ev.readPosture(src, v)
	case "get_neighborhood", "get_topology":
		ev.readGraph(src, v)
	case "query_prometheus":
		ev.readQuery(src, v)
	case "discover_metrics":
		ev.readMetricNames(src, v)
	case "get_prometheus_rules":
		ev.readRules(src, v)
	}
}

// askedAbout is how the object a call named relates to the run's.
func (ev *aiEvidence) askedAbout(src *evSource, implied string) evRelevance {
	s := src.subject()
	s.kind = orDefault(s.kind, implied)
	return ev.relevanceOf(s)
}

func (ev *aiEvidence) narrowed(src *evSource, v payload) {
	if yes(v, "relatedIssuesTruncated") {
		ev.limit("Related Issues", "Radar returned part of the related Issues; more findings may exist.", "truncated")
	}
	if str(v, "narrowHint") != "" {
		label := resultLabel(src.tool)
		ev.limit(label, label+" returned part of the matching results to keep this investigation fast. More may exist.", "truncated")
	}
}

func (ev *aiEvidence) empty(src *evSource, id, checked, title, scope, text string, rel evRelevance) {
	if !src.ok {
		return
	}
	o := evObservation{relevance: rel, tier: tierChecked, tone: evNone, title: title, summary: scope, checked: checked}
	if text != "" {
		o.blocks = []evBlock{{kind: "text", text: text}}
	}
	ev.observe(src, "receipt", id, o)
}

// --- Workloads ---

func objectSubject(obj payload) evSubject {
	return evSubject{kind: str(obj, "kind"), group: apiGroup(str(obj, "apiVersion")), ns: str(obj, "metadata", "namespace"), name: str(obj, "metadata", "name")}
}

var diagnosable = []string{"pod", "deployment", "statefulset", "daemonset", "rollout"}

func severityTone(s string) string {
	switch strings.ToLower(s) {
	case "critical", "error":
		return evError
	case "high", "alert":
		return evAlert
	case "info", "low":
		return evInfo
	}
	return evWarning
}

func (ev *aiEvidence) readDiagnose(src *evSource, v payload) {
	if str(v, "verdict") != "" && str(v, "subject", "name") != "" && str(v, "summary", "headline") != "" {
		ev.readNetwork(src, v)
		return
	}
	obj, _ := v["resource"].(payload)
	root := objectSubject(obj)
	if root.kind == "" || root.name == "" {
		ev.unreadable(src, "")
		return
	}
	bundle := ev.relevanceOf(root)
	near := cond(bundle == onTarget, nearIt, elsewhere)
	rowAt := func(kind, name string) evRelevance {
		if bundle != onTarget {
			return elsewhere
		}
		if sameKind(kind, root.kind) && name == root.name {
			return onTarget
		}
		return nearIt
	}
	workload := slices.Contains(diagnosable, strings.ToLower(root.kind))
	ev.narrowed(src, v)
	ev.limit("Diagnosis coverage", str(v, "coverage"), "unknown")
	pods := strs(v, "podNames")
	if bundle == onTarget {
		for _, p := range pods {
			ev.pods[p] = true
		}
	}

	issues, issuesOK := into[[]issuesapi.Issue](v["relatedIssues"])
	issuesOK = issuesOK || v["relatedIssues"] == nil
	if !issuesOK {
		ev.unreadable(src, "Classified issues")
	}
	type blocker struct {
		payload
		pods   []string
		folded bool
	}
	var blockers []*blocker
	for _, b := range objects(v, "startupBlockers") {
		i := -1
		if str(b, "kind") == "Pod" {
			i = slices.IndexFunc(blockers, func(x *blocker) bool {
				return str(x.payload, "kind") == "Pod" && str(x.payload, "reason") == str(b, "reason") && str(x.payload, "message") == str(b, "message")
			})
		}
		if i >= 0 {
			blockers[i].pods = append(blockers[i].pods, str(b, "name"))
			continue
		}
		blockers = append(blockers, &blocker{payload: b, pods: []string{str(b, "name")}})
	}
	critical := false
	for _, is := range issues {
		critical = critical || is.Severity == issuesapi.SeverityCritical
		// The issue and its Pods' blocker are one fact seen twice.
		var in []string
		for _, b := range blockers {
			if m := str(b.payload, "message"); !b.folded && str(b.payload, "kind") == "Pod" && str(b.payload, "reason") == is.Reason && (m == is.Message || m == is.Cause) {
				b.folded, in = true, b.pods
				break
			}
		}
		ev.addIssue(src, is, near, in)
	}
	if len(issues) == 0 && issuesOK && workload && len(rowsOf(v, "resourceContext", "relatedFindings")) == 0 {
		ev.empty(src, "issues:diagnose:"+src.scope(), "issues", "Radar's diagnosis found no live issues", src.scope(), "", bundle)
	}
	ev.addResource(src, obj, v, critical, bundle)

	for _, b := range blockers {
		if b.folded {
			continue
		}
		kind, name, reason, msg := str(b.payload, "kind"), str(b.payload, "name"), str(b.payload, "reason"), str(b.payload, "message")
		id := "startup:" + kind + ":" + name + ":" + reason
		sum := msg
		if kind == "Pod" {
			id = "startup:Pod:" + reason + ":" + msg
			if len(b.pods) > 1 {
				sum = fmt.Sprintf("%d pods · %s", len(b.pods), msg)
			}
		}
		o := evObservation{relevance: rowAt(kind, name), tier: tierKey, tone: severityTone(str(b.payload, "severity")), title: reason, summary: sum,
			subject: evSubject{kind: kind, anyGroup: kind != "Pod", ns: root.ns, name: name},
			blocks:  []evBlock{{kind: "chips", chips: podChips(kind, b.pods)}, {kind: "text", text: msg}}}
		for _, p := range b.pods {
			o.also = append(o.also, evSubject{kind: kind, ns: root.ns, name: p})
		}
		ev.observe(src, "startup", id, o)
	}
	for _, cr := range objects(v, "crashCause") {
		in, ct := strs(cr, "pods"), str(cr, "container")
		what := orDefault(str(cr, "reason"), str(cr, "state"))
		line := stripANSI(str(cr, "logLine"))
		rel := near
		sub := evSubject{kind: "Pod", ns: root.ns, container: ct}
		if len(in) == 1 {
			rel, sub.name = rowAt("Pod", in[0]), in[0]
		}
		o := evObservation{relevance: rel, tier: tierKey, tone: evError, title: strings.TrimSpace(ct + " " + what), summary: line, subject: sub, blocks: []evBlock{
			{kind: "chips", chips: []evChip{{what, evError}, {"exit " + str(cr, "exitCode"), ""}, {ct, ""}}},
			{kind: "hint", text: joinParts(" · ", strings.Join(in, ", "), words(str(cr, "logSource")))},
			{kind: "log", text: "Selected crash line", lines: []string{line}},
		}}
		for _, p := range in {
			o.also = append(o.also, evSubject{kind: "Pod", ns: root.ns, name: p})
		}
		ev.observe(src, "crash", strings.Join(in, ",")+":"+ct+":"+what, o)
	}
	if yes(v, "crashCauseTruncated") {
		ev.limit("Crash evidence", "Radar returned part of the crash-cause candidates.", "truncated")
	}

	absent := map[string]bool{}
	for _, x := range objects(v, "expectedPreviousLogAbsences") {
		where := str(x, "pod") + " / " + str(x, "container")
		absent[where] = true
		ev.empty(src, "previous-log-absence:"+where, "logs", "No previous logs expected", where,
			"Captured container status shows zero restarts and no prior termination, so a previous log stream should not exist.", rowAt("Pod", str(x, "pod")))
	}
	logsWhole := true
	for _, f := range []struct {
		field    string
		previous bool
	}{{"logsCurrent", false}, {"logsPrevious", true}} {
		for _, e := range objects(v, f.field) {
			where := str(e, "pod") + " / " + str(e, "container")
			if f.previous && absent[where] && len(rowsOf(e, "logs", "lines")) == 0 {
				continue
			}
			logsWhole = logsWhole && str(e, "error") == ""
			ev.addLogs(src, e, f.previous, nil, rowAt("Pod", str(e, "pod")), root.ns)
		}
	}
	if l, ok := v["logsCurrent"].([]any); ok && len(l) == 0 {
		ev.limit("Current logs", "No container logs were available, so Radar could not evaluate them.", "unknown")
	}
	ev.limit("Logs", str(v, "logsError"), "error")
	cut := yes(v, "logCoverage", "selectionTruncated")
	if cut {
		ev.limit("Log pod coverage", "Log collection selected "+str(v, "logCoverage", "selectedPods")+" of "+str(v, "logCoverage", "resolvedPods")+" pods.", "truncated")
	}
	if yes(v, "logCoverage", "contentTruncated") {
		cut = true
		ev.limit("Log excerpt coverage", "The response includes "+str(v, "logCoverage", "shownLines")+" of "+str(v, "logCoverage", "totalLines")+
			" selected log lines after the size limit; these are excerpts, not the container's full log history.", "truncated")
	}
	if src.ok && bundle == onTarget && workload {
		covers := map[string]bool{"issue": issuesOK, "startup": true}
		// Only a full read of every stream can say a crash is over.
		covers["crash"] = logsWhole && !cut && src.arg("container") == "" && src.arg("since") == "" && src.args["tail_lines"] == nil &&
			str(v, "logsError") == "" && len(objects(v, "logsCurrent")) > 0 && !yes(v, "crashCauseTruncated")
		ev.covers[src] = covers
	}

	gitops := v["gitopsDiagnosis"] != nil
	scope := src.scope()
	partial := str(v, "coverage") != ""
	if ev.limit("Events", str(v, "eventsError"), "error"); str(v, "eventsError") == "" && (v["events"] != nil || !gitops) {
		total, _ := num(v, "eventsTotalGroups")
		rows := objects(v, "events")
		whole := int(total) <= len(rows)
		if !whole {
			ev.limit("Events", fmt.Sprintf("Radar received %d of %d event groups.", len(rows), total), "truncated")
		}
		ev.addEvents(src, rows, "events:diagnose:"+scope, whole && !partial, near, root, "No warning events", "")
	}
	if ev.limit("Recent changes", str(v, "recentChangesError"), "error"); str(v, "recentChangesError") == "" && (v["recentChanges"] != nil || !gitops) {
		whole := !yes(v, "recentChangesSaturated") && !yes(v, "recentChangesCoverageLimited")
		ctx, hasCtx := into[issuesapi.ChangeContext](v["changeContext"])
		ev.addChanges(src, v["recentChanges"], "changes:diagnose:"+scope, cond(hasCtx, &ctx, nil), whole, near, root, "Recent changes", scope)
	}
	if yes(v, "recentChangesSaturated") {
		ev.limit("Recent changes", "The recent-change result limit was reached; additional changes may exist in the requested window.", "truncated")
	}
	if yes(v, "recentChangesCoverageLimited") {
		ev.limit("Recent changes", "Recent-change coverage is limited because Radar could not confirm permission to read every referenced source. The visible result cannot prove that no recent changes exist.", "unknown")
	}
	ev.addVitals(src, v, root, bundle)
	ev.addDNS(src, v, near)
}

func podChips(kind string, pods []string) []evChip {
	out := []evChip{{kind, ""}}
	if len(pods) > 1 {
		out[0].text = fmt.Sprintf("%d %ss", len(pods), kind)
	}
	for _, p := range pods {
		out = append(out, evChip{p, ""})
	}
	return out
}

func (ev *aiEvidence) addDNS(src *evSource, v payload, rel evRelevance) {
	signals := strs(v, "dnsContext", "signals")
	rules := objects(v, "dnsContext", "coreDNSRules")
	if len(signals)+len(rules) == 0 {
		return
	}
	bad := slices.ContainsFunc(signals, dnsFailure.MatchString)
	o := evObservation{relevance: rel, tier: cond(bad, tierSupporting, tierContext), tone: cond(bad, evWarning, evInfo), title: cond(bad, "DNS failure signals", "DNS configuration")}
	for _, s := range signals {
		o.blocks = append(o.blocks, evBlock{kind: "text", text: s})
	}
	for _, r := range rules {
		o.blocks = append(o.blocks, evBlock{kind: "log", text: str(r, "kind") + " " + namedPath(str(r, "namespace"), str(r, "name")) + " · " + str(r, "key") + " line " + str(r, "line"), lines: []string{str(r, "text")}})
	}
	if o.summary = plural(len(rules), "CoreDNS rule", "CoreDNS rules"); len(signals) > 0 {
		o.summary = signals[0]
	}
	ev.observe(src, "dns", src.scope(), o)
}

var dnsFailure = regexp.MustCompile(`(?i)\b(errors?|failed|failures?|timeouts?|nxdomain|servfail)\b`)

func (ev *aiEvidence) addIssue(src *evSource, is issuesapi.Issue, rel evRelevance, pods []string) {
	path := namedPath(is.Namespace, is.Name)
	o := evObservation{relevance: rel, tier: cond(is.Severity == issuesapi.SeverityCritical, tierKey, tierSupporting), tone: severityTone(string(is.Severity)),
		title: issueTitle(is), summary: firstNonEmpty(is.Cause, is.Message, is.Reason),
		subject: evSubject{kind: is.Kind, group: is.Group, ns: is.Namespace, name: is.Name}}
	chips := []evChip{{string(is.Severity), severityTone(string(is.Severity))}, {is.Kind, ""}, {path, ""}}
	if len(pods) > 0 {
		chips = append(chips, podChips("Pod", pods)...)
		for _, p := range pods {
			o.also = append(o.also, evSubject{kind: "Pod", ns: is.Namespace, name: p})
		}
	}
	o.blocks = []evBlock{{kind: "chips", chips: chips, ref: &aiPin{is.Kind, is.Group, is.Namespace, is.Name}}}
	for _, s := range uniqueStrings([]string{is.Cause, is.Message}) {
		if s != "" && s != o.summary {
			o.blocks = append(o.blocks, evBlock{kind: "text", text: s})
		}
	}
	if is.Action != "" {
		o.blocks = append(o.blocks, evBlock{kind: "hint", text: is.Action})
	}
	id := is.ID
	if id == "" {
		id = is.Kind + ":" + path + ":" + is.Reason
	}
	ev.observe(src, "issue", id, o)
}

var badCondition = regexp.MustCompile(`(?i)(pressure|failed|failure|stalled|degraded|unavailable|suspended|paused|terminating)$`)

// evCondition reads a condition by its name: most are good when True, the
// pressure and failure ones are not.
func evCondition(kind, status, reason string) string {
	good := cond(badCondition.MatchString(kind), "False", "True")
	switch {
	case status == good:
		return "ok"
	case status == "Unknown", strings.EqualFold(reason, "PodCompleted"):
		return evNone
	}
	return evError
}

func (ev *aiEvidence) addResource(src *evSource, obj, v payload, issueShown bool, rel evRelevance) {
	s := objectSubject(obj)
	ctx, _ := v["resourceContext"].(payload)
	git, _ := v["gitopsDiagnosis"].(payload)
	reason := str(ctx, "issueSummary", "topReason")
	severity := str(ctx, "issueSummary", "highestSeverity")
	issues, _ := num(ctx, "issueSummary", "count")
	var blocks []evBlock
	bad := false

	if git != nil {
		b := evBlock{kind: "chips", chips: []evChip{{cond(str(git, "tool") == "argocd", "Argo CD", "Flux"), ""}}}
		for _, f := range []struct{ label, key string }{{"Sync", "sync"}, {"Health", "health"}, {"Operation", "operationPhase"}, {"Ready", "ready"}} {
			val := str(git, f.key)
			if val == "" {
				continue
			}
			low := strings.ToLower(val)
			wrong := low == "degraded" || low == "missing" || low == "outofsync" || low == "failed" || low == "error" || strings.HasPrefix(low, "false")
			bad = bad || wrong
			b.chips = append(b.chips, evChip{f.label + ": " + val, cond(wrong, evWarning, "")})
		}
		if yes(git, "suspended") {
			b.chips = append(b.chips, evChip{"Suspended", evInfo})
		}
		if r := str(git, "appliedRevision"); r != "" {
			b.chips = append(b.chips, evChip{r, ""})
		}
		blocks = append(blocks, evBlock{kind: "head", text: "GitOps controller status"}, b)
	}

	replicas, judged := dig(ctx, "workloadSummary", "replicas").(payload)
	if replicas == nil && (s.kind == "Deployment" || s.kind == "StatefulSet") {
		replicas = payload{"desired": orAny(dig(obj, "spec", "replicas"), 1.0), "ready": orAny(dig(obj, "status", "readyReplicas"), 0.0)}
	}
	ready := ""
	if desired, ok := num(replicas, "desired"); ok {
		n, _ := num(replicas, "ready")
		ready = fmt.Sprintf("%d/%d", n, desired)
		unavailable, _ := num(replicas, "unavailable")
		short := judged && desired > 0 && (n < desired || unavailable > 0)
		bad = bad || short
		f := evBlock{kind: "facts", facts: []evFact{{"Ready replicas", ready, cond(judged && n < desired, evWarning, "")}}}
		for _, x := range []struct{ label, key string }{{"Available", "available"}, {"Updated", "updated"}, {"Unavailable", "unavailable"}} {
			if val := str(replicas, x.key); val != "" {
				f.facts = append(f.facts, evFact{label: x.label, value: val})
			}
		}
		ready += " replicas ready"
		blocks = append(blocks, f)
	}
	conditions := objects(ctx, "statusSummary", "conditions")
	if ctx == nil {
		conditions = objects(obj, "status", "conditions")
	}
	if len(conditions) > 0 && s.kind != "SealedSecret" {
		blocks = append(blocks, evBlock{kind: "head", text: "Conditions"})
	}
	for _, x := range conditions {
		tone := evCondition(str(x, "type"), str(x, "status"), str(x, "reason"))
		bad = bad || (tone == evError && ctx != nil)
		blocks = append(blocks, evBlock{kind: "row", tone: tone, text: str(x, "type") + "=" + str(x, "status"), detail: joinParts(" · ", str(x, "reason"), str(x, "message"))})
	}
	for _, x := range objects(ctx, "scaledBy") {
		state := str(x, "hpaSummary", "state")
		if state == "" {
			continue
		}
		wrong := state == "limited_max" || strings.Contains(state, "unavailable") || strings.Contains(state, "unable") || strings.Contains(state, "error")
		bad = bad || wrong
		blocks = append(blocks, evBlock{kind: "row", tone: cond(wrong, evWarning, evNone), text: "Scaled by " + str(x, "kind") + " " + str(x, "name"), detail: words(state)})
	}
	warnings := strs(v, "warnings")
	for _, w := range warnings {
		blocks = append(blocks, evBlock{kind: "hint", text: w})
	}
	phase := orDefault(str(ctx, "statusSummary", "phase"), str(obj, "status", "phase"))
	sum := firstNonEmpty(cond(issueShown, "", reason), prefixed("Health ", str(git, "health")), prefixed("Ready ", str(git, "ready")), prefixed("Sync ", str(git, "sync")),
		ready, phase, reason, cond(len(warnings) > 0, firstOf(warnings), ""), s.ns)
	if len(blocks) == 0 {
		blocks = append(blocks, evBlock{kind: "facts", facts: []evFact{{"Created", str(obj, "metadata", "creationTimestamp"), ""}}})
	}
	o := evObservation{relevance: rel, tier: tierContext, tone: evNone, title: s.kind + " " + namedPath(s.ns, s.name), summary: sum, subject: s}
	switch {
	case strings.EqualFold(severity, "critical") && !issueShown:
		o.tier = tierKey
	case issues > 0 || bad:
		o.tier = tierSupporting
	}
	switch {
	case issues > 0:
		o.tone = severityTone(severity)
	case bad || len(warnings) > 0:
		o.tone = evWarning
	}
	blocks = append([]evBlock{{kind: "chips", chips: []evChip{{s.kind, ""}, {namedPath(s.ns, s.name), ""}}, ref: &aiPin{s.kind, s.group, s.ns, s.name}}}, blocks...)
	o.blocks = blocks
	for _, x := range objects(ctx, "omitted") {
		ev.limit(str(x, "field"), "Radar left out part of the resource context ("+words(str(x, "reason"))+").", cond(str(x, "reason") == "budget_exceeded", "truncated", "unknown"))
	}
	ev.observe(src, "resource", str(obj, "apiVersion")+":"+s.kind+":"+s.ns+":"+s.name, o)
}

func orAny(v, fallback any) any {
	if v == nil {
		return fallback
	}
	return v
}

func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

func firstOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func (ev *aiEvidence) readResource(src *evSource, v payload) {
	obj, extra := v, payload{}
	if inner, ok := v["resource"].(payload); ok && str(v, "metadata", "name") == "" {
		obj, extra = inner, v
	}
	if str(obj, "kind") == "Secret" && str(obj, "metadata", "name") == "" {
		obj = payload{"kind": "Secret", "apiVersion": "v1", "metadata": payload{"name": obj["name"], "namespace": obj["namespace"]}}
	}
	s := objectSubject(obj)
	if s.kind == "" || s.name == "" {
		ev.unreadable(src, "")
		return
	}
	rel := ev.relevanceOf(s)
	ev.addResource(src, obj, extra, false, rel)
	ev.narrowed(src, extra)
	for field, label := range map[string]string{"eventsError": "Events", "recentChangesError": "Recent changes", "metricsError": "Metrics", "revisionsError": "Revisions", "includeError": "Requested include"} {
		ev.limit(label, str(extra, field), "error")
	}
	if extra["events"] != nil && str(extra, "eventsError") == "" {
		ev.addEvents(src, objects(extra, "events"), "events:resource:"+src.scope(), true, rel, s, "No events in this window", "")
	}
	if extra["recentChanges"] != nil && str(extra, "recentChangesError") == "" {
		ev.addChanges(src, extra["recentChanges"], "changes:resource:"+src.scope(), nil, !yes(extra, "recentChangesSaturated") && !yes(extra, "recentChangesCoverageLimited"), rel, s, "Recent changes", src.scope())
	}
}

func (ev *aiEvidence) readNetwork(src *evSource, v payload) {
	sub := evSubject{kind: str(v, "subject", "kind"), group: str(v, "subject", "group"), ns: str(v, "subject", "namespace"), name: str(v, "subject", "name")}
	verdict := str(v, "verdict")
	bad := verdict == "broken" || verdict == "degraded"
	o := evObservation{relevance: ev.relevanceOf(sub), tier: cond(bad, tierSupporting, tierContext), subject: sub,
		tone:    orDefault(map[string]string{"broken": evError, "degraded": evWarning, "healthy": evInfo}[verdict], evNone),
		title:   sub.kind + " path · " + namedPath(sub.ns, sub.name),
		summary: firstNonEmpty(str(v, "diagnosis", "summary"), str(v, "reason"), str(v, "summary", "headline"))}
	facts := evBlock{kind: "facts", facts: []evFact{{"Verdict", verdict, cond(bad, o.tone, "")}}}
	for _, k := range []string{"tested", "passed", "failed", "skipped"} {
		facts.facts = append(facts.facts, evFact{label: capital(k), value: str(v, "summary", k)})
	}
	o.blocks = []evBlock{facts, {kind: "text", text: str(v, "summary", "headline")}}
	if next := str(v, "diagnosis", "nextAction"); next != "" {
		o.blocks = append(o.blocks, evBlock{kind: "hint", text: next})
	}
	for _, r := range objects(v, "routes") {
		tone := map[string]string{"pass": "ok", "passed": "ok", "fail": evError, "failed": evError}[strings.ToLower(str(r, "outcome"))]
		if yes(r, "benign") {
			tone = evNone
		}
		o.blocks = append(o.blocks, evBlock{kind: "row", tone: orDefault(tone, evNone), text: joinParts(" → ", str(r, "route"), str(r, "target")),
			detail: joinParts(" · ", words(str(r, "outcome")), str(r, "failedLayer"), str(r, "evidence"))})
	}
	if n, _ := num(v, "summary", "skipped"); n > 0 {
		ev.limit("Network path coverage", plural(int(n), "intended route was", "intended routes were")+" not tested. "+str(v, "summary", "headline"), "unknown")
	}
	ev.observe(src, "network", sub.group+":"+sub.kind+":"+sub.ns+":"+sub.name, o)
}

func (ev *aiEvidence) readIssues(src *evSource, v payload) {
	res, ok := into[issuesapi.Response](v)
	if _, isList := v["issues"].([]any); !ok || (!isList && v["issues"] != nil) {
		ev.unreadable(src, "")
		return
	}
	ev.narrowed(src, v)
	for _, line := range uncheckedLines(res.UncheckedSources) {
		ev.limit("Issue scan", line, "unknown")
	}
	for _, is := range res.Issues {
		ev.addIssue(src, is, ev.relevanceOf(evSubject{kind: is.Kind, group: is.Group, ns: is.Namespace, name: is.Name}), nil)
	}
	total, _ := num(v, "total_matched")
	if int(total) > len(res.Issues) && str(v, "narrowHint") == "" {
		ev.limit("Issue scan", fmt.Sprintf("The query returned %d of %d matching issues.", len(res.Issues), total), "truncated")
	}
	if len(res.Issues) == 0 && total == 0 && len(res.UncheckedSources) == 0 {
		ev.empty(src, "issues:"+src.scope(), "issues", "No live issues matched this search", src.scope(), "", ev.askedAbout(src, ""))
	}
	ev.limit("Recent changes", str(v, "recent_changes_error"), "error")
	if rows := rowsOf(v, "recent_changes"); len(rows) > 0 {
		ev.addChanges(src, v["recent_changes"], "changes:issues:"+src.scope(), nil, !yes(v, "recent_changes_truncated"), elsewhere, evSubject{}, "Recent changes", src.scope())
	}
	if yes(v, "recent_changes_truncated") {
		ev.limit("Recent changes", "The issue scan returned part of the recent changes.", "truncated")
	}
	if yes(v, "correlation_truncated") {
		ev.limit("Issue change correlation", "Not all issues were checked against recent changes.", "truncated")
	}
}

// --- Events, logs and changes ---

func (ev *aiEvidence) readEvents(src *evSource, v payload) {
	if _, ok := v["events"].([]any); !ok && v["events"] != nil {
		ev.unreadable(src, "")
		return
	}
	ev.narrowed(src, v)
	if yes(v, "accessDenied") {
		ev.limit("Events", "Events in "+src.scope()+" are not readable with your permissions.", "error")
		return
	}
	title := "No events in this window"
	text := "Events outside this window or its filters are not covered, and a namespace you cannot read also returns nothing."
	rows := objects(v, "events")
	if yes(v, "partialScope") {
		read := orDefault(strings.Join(strs(v, "scopeNamespaces"), ", "), "the namespaces you can read")
		title = "No events in the namespaces you can read"
		text = "Read " + read + ". Namespaces outside your permissions were not read, so this does not clear the cluster."
		if len(rows) > 0 {
			ev.limit("Events", "This cluster-wide events read covered only the namespaces you can read ("+read+").", "unknown")
		}
	}
	args, _ := json.Marshal(src.args)
	ev.addEvents(src, rows, "events:"+string(args), str(v, "narrowHint") == "", ev.askedAbout(src, ""), src.subject(), title, text)
}

func (ev *aiEvidence) addEvents(src *evSource, rows []payload, id string, whole bool, rel evRelevance, sub evSubject, none, noneText string) {
	scope := src.scope()
	if len(rows) == 0 {
		if whole {
			ev.empty(src, id, "events", none, scope, noneText, rel)
		}
		return
	}
	o := evObservation{relevance: rel, tier: tierContext, tone: evNone, title: "Kubernetes events", subject: sub, blocks: []evBlock{{kind: "hint", text: scope}}}
	lead := rows[0]
	for _, e := range rows {
		n, _ := num(e, "count")
		warn := str(e, "type") == "Warning"
		if warn && o.tone == evNone {
			o.tier, o.tone, lead = tierSupporting, evWarning, e
		}
		msg := str(e, "message")
		o.mentions = append(o.mentions, msg)
		for _, key := range []string{"object", "involvedObject", "resource"} {
			if name := str(e, key, "name"); name != "" {
				o.also = append(o.also, evSubject{kind: str(e, key, "kind"), anyGroup: true, ns: orDefault(str(e, key, "namespace"), sub.ns), name: name})
			}
		}
		o.blocks = append(o.blocks, evBlock{kind: "event", text: str(e, "reason"), detail: msg, count: int(n), at: parseTime(str(e, "lastTimestamp")), tone: cond(warn, evWarning, evNone)})
	}
	o.summary = str(lead, "reason") + ": " + str(lead, "message")
	if len(rows) > 1 {
		o.summary += fmt.Sprintf(" · %d event groups", len(rows))
	}
	ev.observe(src, "events", id, o)
}

var (
	ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	errorLine  = regexp.MustCompile(`(?i)\b(error|fatal|panic|exception|traceback|fail(ed|ure)?|denied|refused|timed? ?out|oom|killed|unhealthy)\b`)
)

func stripANSI(s string) string { return ansiEscape.ReplaceAllString(s, "") }

// addLogs files one container's stream; false when entry is no stream.
func (ev *aiEvidence) addLogs(src *evSource, entry payload, previous bool, warnings []string, rel evRelevance, ns string) bool {
	logs, _ := entry["logs"].(payload)
	pod, ct, failed := str(entry, "pod"), str(entry, "container"), str(entry, "error")
	_, counted := num(logs, "totalLines")
	if (logs == nil || !counted) && failed == "" {
		return false
	}
	which := cond(previous, "Previous logs", "Current logs")
	where := pod + " / " + orDefault(ct, "container unknown")
	var lines []string
	for _, l := range rowsOf(logs, "lines") {
		if s, ok := l.(string); ok {
			lines = append(lines, stripANSI(s))
		}
	}
	if failed != "" && len(lines) == 0 {
		ev.limit(which, where+": "+failed, "error")
		return true
	}
	fallback := yes(logs, "fallback")
	bad := !fallback && slices.ContainsFunc(lines, errorLine.MatchString)
	o := evObservation{relevance: rel, tier: cond(bad, tierSupporting, tierContext), tone: cond(bad, evWarning, evNone), title: which + " · " + where,
		subject: evSubject{kind: "Pod", ns: ns, name: pod, container: ct, stream: cond(previous, "previous", "current")}}
	o.summary = cond(len(lines) == 0, "No lines captured", plural(len(lines), "selected line", "selected lines"))
	chips := []evChip{{where, ""}, {cond(previous, "previous instance", "current instance"), ""}}
	if fallback {
		chips = append(chips, evChip{"Log tail · filter matched nothing", ""})
	}
	o.blocks = []evBlock{{kind: "chips", chips: chips},
		{kind: "hint", text: str(logs, "matchedLines") + " of " + str(logs, "totalLines") + " read lines matched the filter"}}
	if len(lines) > 0 {
		o.blocks = append(o.blocks, evBlock{kind: "log", text: "Selected log excerpt", lines: lines})
	} else {
		o.blocks = append(o.blocks, evBlock{kind: "hint", text: "No lines were captured from this stream."})
	}
	if failed != "" {
		o.blocks = append(o.blocks, evBlock{kind: "error", text: failed})
	}
	for _, w := range warnings {
		o.blocks = append(o.blocks, evBlock{kind: "warn", text: w})
	}
	if rel == nearIt && pod != "" {
		ev.pods[pod] = true
	}
	ev.observe(src, "logs", cond(previous, "previous", "current")+":"+ns+":"+where, o)
	return true
}

func (ev *aiEvidence) readWorkloadLogs(src *evSource, v payload) {
	parts := strings.Split(str(v, "workload"), "/")
	if len(parts) != 3 {
		ev.unreadable(src, "")
		return
	}
	w := evSubject{kind: properKind(singularKind(parts[0])), anyGroup: true, ns: parts[1], name: parts[2]}
	rel := ev.relevanceOf(w)
	scope := w.kind + " " + namedPath(w.ns, w.name)
	previous := src.args["previous"] == true
	ev.narrowed(src, v)
	if e := str(v, "logsError"); e != "" {
		ev.limit("Workload logs", e, "error")
		return
	}
	pods, _ := num(v, "pods")
	if pods == 0 {
		text := str(v, "emptyMessage")
		if s, ok := v["logs"].(string); ok && text == "" {
			text = s
		}
		ev.empty(src, "workload-logs:"+cond(previous, "previous", "current")+":"+scope, "logs", "No pods to read logs from", scope, text, rel)
		return
	}
	rows := objects(v, "logs")
	if len(rows) == 0 {
		ev.limit("Workload logs", "Radar found "+plural(int(pods), "pod", "pods")+" but got no logs from "+cond(pods == 1, "it", "them")+", so the logs were not checked.", "unknown")
	}
	for _, e := range rows {
		row := ev.relevanceOf(evSubject{kind: "Pod", ns: w.ns, name: str(e, "pod")})
		if row != onTarget && rel == onTarget {
			row = nearIt
		}
		if !ev.addLogs(src, e, previous, strs(v, "warnings"), row, w.ns) {
			ev.unreadable(src, cond(previous, "Previous logs", "Current logs"))
		}
	}
}

func (ev *aiEvidence) readChanges(src *evSource, v payload) {
	if _, ok := v["changes"].([]any); !ok && v["changes"] != nil {
		ev.unreadable(src, "Recent changes")
		return
	}
	ev.narrowed(src, v)
	failed := strs(v, "sourcesErrored")
	for _, e := range failed {
		ev.limit("Recent changes", e, "error")
	}
	title := "Recent changes"
	if since := src.arg("since"); since != "" {
		title += " · last " + since
	}
	ev.addChanges(src, v["changes"], "changes:"+src.scope(), nil, str(v, "narrowHint") == "" && len(failed) == 0, ev.askedAbout(src, ""), src.subject(), title, src.scope())
	if v["created"] != nil {
		g := ev.byKey["changes\x00changes:"+src.scope()]
		for _, s := range objects(v, "created") {
			if g != nil && g.latest.src == src {
				g.latest.blocks = append(g.latest.blocks, evBlock{kind: "row", tone: evNone, text: "Created", right: ago(parseTime(str(s, "first"))), detail: joinParts(" · ", str(s, "namespace"), strings.Join(strs(s, "objects"), ", "))})
			}
		}
	}
	if adm, ok := v["clusterScopedChanges"].(payload); ok {
		const label = "Cluster-scoped admission changes"
		ev.limit(label, str(adm, "error"), "error")
		missing := str(adm, "incomplete")
		// Radar not having watched for long enough is so on every fresh start.
		ev.limit(label, missing, cond(strings.Contains(missing, " only since "), "history", "unknown"))
		if rows := objects(adm, "changes"); len(rows) > 0 {
			for _, r := range rows {
				why := cond(str(r, "applicability") == "applies", "Applies: ", "May apply: ") + str(r, "applies_because")
				r["summary"] = joinParts(" · ", str(r, "summary"), why)
			}
			ev.addChanges(src, adm["changes"], "admission:"+src.scope(), nil, !yes(adm, "truncated"), elsewhere, evSubject{}, label, src.scope())
		}
	}
}

func (ev *aiEvidence) addChanges(src *evSource, raw any, id string, ctx *issuesapi.ChangeContext, whole bool, rel evRelevance, sub evSubject, title, scope string) {
	rows, ok := into[[]issuesapi.RecentChange](raw)
	if !ok && raw != nil {
		ev.unreadable(src, "Recent changes")
		return
	}
	changed := ctx != nil && ctx.Changed
	if len(rows) == 0 && !changed {
		if whole {
			ev.empty(src, id, "changes", "No recorded changes in this window", scope, "", rel)
		}
		return
	}
	o := evObservation{relevance: rel, tier: tierContext, tone: evInfo, title: title, subject: sub}
	if changed || slices.ContainsFunc(rows, func(c issuesapi.RecentChange) bool { return c.ApplicationConfigurationChange }) {
		o.tier = tierSupporting
	}
	switch {
	case changed && ctx.What == "pod_template":
		o.summary = "Pod template changed; newest ReplicaSet created " + ctx.When + " ago"
	case changed && ctx.What != "":
		o.summary = joinParts(" · ", capital(words(ctx.What)), prefixedAgo(ctx.When))
	case len(rows) == 1:
		c := rows[0]
		o.summary = joinParts(" · ", c.Kind+" "+c.Name+" "+words(c.ChangeType), c.Summary)
	default:
		o.summary = plural(len(rows), "change", "changes") + " · " + scope
	}
	if ctx != nil && ctx.Evidence != "" {
		o.blocks = append(o.blocks, evBlock{kind: "hint", text: ctx.Evidence})
	}
	for i := range rows {
		c := &rows[i]
		o.also = append(o.also, evSubject{kind: c.Kind, group: apiGroup(c.APIVersion), anyGroup: c.APIVersion == "", ns: c.Namespace, name: c.Name})
		o.blocks = append(o.blocks, evBlock{kind: "change", change: c, at: parseTime(c.Timestamp)})
	}
	ev.observe(src, "changes", id, o)
}

func prefixedAgo(when string) string {
	if when == "" {
		return ""
	}
	return when + " ago"
}

// --- Lists ---

func (ev *aiEvidence) readList(src *evSource, raw any) {
	rows, isList := raw.([]any)
	v, _ := raw.(payload)
	if !isList {
		var ok bool
		if rows, ok = v["items"].([]any); !ok || str(v, "summary") == "" {
			ev.unreadable(src, "")
			return
		}
	}
	var items []payload
	for _, r := range rows {
		m, _ := r.(payload)
		if m == nil || str(m, "name") == "" {
			ev.unreadable(src, "")
			return
		}
		if src.tool == "list_namespaces" {
			m["kind"] = "Namespace"
		}
		items = append(items, m)
	}
	if len(items) == 0 {
		if str(v, "coverage", "status") == "complete" {
			ev.empty(src, "inventory:"+src.scope()+":"+str(v, "summary"), "inventory", "No "+cond(src.arg("kind") == "", "matching resources", kindPlural(properKind(singularKind(src.arg("kind")))))+cond(src.arg("namespace") == "", "", " in "+src.arg("namespace")), str(v, "summary"), "", elsewhere)
			return
		}
		ev.limit("Resource inventory", orDefault(str(v, "summary"), "Radar found no matching resources for "+src.scope()+". Anything you do not have permission to read was not searched."), "unknown")
		return
	}
	noun := "Resources"
	kinds := map[string]bool{}
	for _, m := range items {
		kinds[str(m, "kind")] = true
	}
	if len(kinds) == 1 && str(items[0], "kind") != "" {
		noun = kindPlural(str(items[0], "kind"))
	}
	if ns := src.arg("namespace"); ns != "" {
		noun += " in " + ns
	}
	partial := str(v, "coverage", "status") == "partial" || len(rowsOf(v, "coverage", "narrowedBy")) > 0
	sum := plural(len(items), "returned", "returned")
	if read := strs(v, "coverage", "read", "namespaces", "names"); partial && len(read) > 0 {
		sum += " · only " + cond(len(read) > 2, plural(len(read), "namespace", "namespaces"), strings.Join(read, ", ")) + " read"
	}
	ev.addRows(src, noun, sum, cond(partial, str(v, "summary"), ""), items)
}

func (ev *aiEvidence) addRows(src *evSource, title, sum, note string, items []payload) {
	args, _ := json.Marshal(src.args)
	o := evObservation{relevance: elsewhere, tone: evNone, title: title, summary: sum}
	for _, m := range items {
		s := evSubject{kind: str(m, "kind"), group: str(m, "group"), anyGroup: str(m, "group") == "", ns: str(m, "namespace"), name: str(m, "name")}
		health := strings.ToLower(orDefault(str(m, "summaryContext", "health"), str(m, "health")))
		issues, _ := num(m, "summaryContext", "issueCount")
		issue := firstNonEmpty(str(m, "issue"), str(m, "healthIssue"), str(m, "summaryContext", "topReason"))
		bad := health == "unhealthy" || health == "degraded" || issues > 0 || issue != ""
		if bad {
			o.tone = evWarning
		}
		o.also = append(o.also, s)
		o.blocks = append(o.blocks, evBlock{kind: "row", text: namedPath(s.ns, s.name), detail: joinParts(" · ", firstNonEmpty(str(m, "status"), str(m, "detail")), issue), right: s.kind,
			tone: cond(bad, evWarning, cond(health == "healthy", "ok", evNone)), named: ev.relevanceOf(s) == onTarget, ref: &aiPin{s.kind, s.group, s.ns, s.name}})
	}
	if note != "" {
		o.blocks = append([]evBlock{{kind: "hint", text: note}}, o.blocks...)
	}
	ev.observe(src, "inventory", src.tool+":"+string(args), o)
}

// readFound reads the lists that are not of Kubernetes objects by kind:
// search hits, packages and Helm releases.
func (ev *aiEvidence) readFound(src *evSource, v payload) {
	var rows []payload
	title := ""
	switch src.tool {
	case "search":
		title = "Search results for “" + src.arg("query") + "”"
		rows = objects(v, "hits")
	case "list_packages":
		title = "Installed packages"
		for _, p := range append(objects(v, "packages"), objects(v, "items")...) {
			p["name"] = orDefault(str(p, "releaseName"), str(p, "chart"))
			p["detail"] = joinParts(" · ", str(p, "version"), strings.Join(strs(p, "sources"), ", "))
			rows = append(rows, p)
		}
	default:
		title = "Helm releases"
		for _, p := range append(objects(v, "releases"), objects(v, "observed")...) {
			p["status"] = joinParts(" · ", str(p, "status"), strings.TrimSpace(str(p, "chart")+" "+str(p, "chartVersion")))
			rows = append(rows, p)
		}
	}
	ev.narrowed(src, v)
	if len(rows) == 0 {
		ev.empty(src, src.tool+":"+src.scope()+":"+src.arg("query"), "inventory", "No "+strings.ToLower(title[:1])+title[1:], src.scope(), str(v, "summary"), elsewhere)
		return
	}
	ev.addRows(src, title, plural(len(rows), "returned", "returned"), "", rows)
}

func (ev *aiEvidence) readRanking(src *evSource, v payload) {
	if v["metricsAvailable"] == false {
		ev.limit("Resource ranking", orDefault(str(v, "reason"), "Metrics are not available, so Radar could not rank resources."), "unknown")
		return
	}
	rows := append(objects(v, "items"), objects(v, "workloads")...)
	if len(rows) == 0 || str(v, "kind") == "" {
		ev.unreadable(src, "")
		return
	}
	kind, sort := str(v, "kind"), orDefault(str(v, "sort"), "cpu")
	o := evObservation{relevance: elsewhere, tone: evNone, title: "Top " + kind + " by " + sort, summary: fmt.Sprintf("%d ranked · %s", len(rows), src.scope())}
	for i, r := range rows {
		s := evSubject{kind: str(r, "kind"), group: str(r, "group"), anyGroup: str(r, "group") == "", ns: str(r, "namespace"), name: str(r, "name")}
		mine := ev.relevanceOf(s) == onTarget || (s.kind == "Pod" && ev.pods[s.name])
		if mine {
			o.relevance = nearIt
		}
		use := func(label, key, limit, unit string) string {
			n := str(r, key)
			if n == "" {
				return ""
			}
			if l, _ := num(r, limit); l > 0 {
				return label + " " + n + unit + " of " + str(r, limit) + unit
			}
			return label + " " + n + unit
		}
		restarts := ""
		if n, _ := num(r, "restarts"); n > 0 {
			restarts = plural(int(n), "restart", "restarts")
		}
		o.also = append(o.also, s)
		o.blocks = append(o.blocks, evBlock{kind: "row", tone: evNone, named: mine, text: fmt.Sprintf("%d. %s", i+1, namedPath(s.ns, s.name)), right: s.kind,
			detail: joinParts(" · ", use("CPU", "cpuMilli", "cpuLimitMilli", "m"), use("memory", "memoryMi", "memoryLimitMi", "Mi"), restarts), ref: &aiPin{s.kind, s.group, s.ns, s.name}})
	}
	ev.observe(src, "ranking", kind+":"+sort+":"+src.scope(), o)
}

// --- Helm, permissions, posture and graphs ---

func (ev *aiEvidence) readHelm(src *evSource, v payload) {
	if seen, ok := v["observed"].(payload); ok && str(v, "name") == "" {
		ev.addRows(src, "Helm release "+namedPath(str(seen, "namespace"), str(seen, "name")), "Seen from its objects", str(v, "summary"), []payload{seen})
		return
	}
	name, ns, status := str(v, "name"), str(v, "namespace"), str(v, "status")
	if name == "" || status == "" {
		ev.unreadable(src, "")
		return
	}
	rel := elsewhere
	o := evObservation{title: "Helm release " + namedPath(ns, name), tone: evInfo, tier: tierContext, subject: evSubject{kind: "HelmRelease", anyGroup: true, ns: ns, name: name}}
	var rows []evBlock
	for _, r := range objects(v, "resources") {
		s := evSubject{kind: str(r, "kind"), group: apiGroup(str(r, "apiVersion")), ns: str(r, "namespace"), name: str(r, "name")}
		mine := str(r, "apiVersion") != "" && ev.relevanceOf(s) == onTarget
		if mine {
			rel = nearIt
		}
		rows = append(rows, evBlock{kind: "row", tone: evNone, named: mine, text: namedPath(s.ns, s.name), right: s.kind, detail: joinParts(" · ", str(r, "status"), str(r, "message")), ref: &aiPin{s.kind, s.group, s.ns, s.name}})
	}
	o.relevance = rel
	op := str(v, "lastOperation", "status")
	issue := str(v, "healthIssue")
	failed := strings.Contains(strings.ToLower(status), "failed") || op == "failed"
	if failed || !strings.EqualFold(status, "deployed") || issue != "" || op == "stuck_pending" {
		o.tier, o.tone = tierSupporting, cond(failed, evError, evWarning)
	}
	chart := strings.TrimSpace(str(v, "chart") + " " + str(v, "chartVersion"))
	o.summary = joinParts(" · ", chart, status, "revision "+str(v, "revision"))
	if issue != "" {
		o.summary = status + " · " + issue
	}
	o.blocks = []evBlock{{kind: "facts", facts: []evFact{{"Chart", chart, ""}, {"Status", status, cond(o.tier == tierSupporting, o.tone, "")}, {"Revision", str(v, "revision"), ""}, {"Updated", str(v, "updated"), ""}}}}
	for _, s := range []string{str(v, "healthSummary"), str(v, "description"), str(v, "lastOperation", "message")} {
		if s != "" {
			o.blocks = append(o.blocks, evBlock{kind: "text", text: s})
		}
	}
	if h := objects(v, "history"); len(h) > 0 {
		o.blocks = append(o.blocks, evBlock{kind: "head", text: "Revisions"})
		for _, r := range h[:min(len(h), 10)] {
			o.blocks = append(o.blocks, evBlock{kind: "row", tone: evNone, text: "Revision " + str(r, "revision"), detail: joinParts(" · ", str(r, "status"), str(r, "chart"), str(r, "description"))})
		}
	}
	if len(rows) > 0 {
		o.blocks = append(append(o.blocks, evBlock{kind: "head", text: "Resources"}), rows...)
	}
	for _, f := range []struct{ key, label string }{{"valuesError", "Helm values"}, {"valuesDiffError", "Helm values diff"}, {"diffError", "Helm manifest diff"}, {"notesDiffError", "Helm notes diff"}, {"resourceDiffError", "Helm resource diff"}} {
		ev.limit(f.label, str(v, f.key), "error")
	}
	ev.observe(src, "helm", orDefault(str(v, "storageNamespace"), ns)+":"+ns+":"+name, o)
}

func (ev *aiEvidence) readPermissions(src *evSource, v payload) {
	s := evSubject{kind: str(v, "subject", "kind"), anyGroup: true, ns: str(v, "subject", "namespace"), name: str(v, "subject", "name")}
	if s.kind == "" || s.name == "" {
		ev.unreadable(src, "")
		return
	}
	who := s.kind + " " + namedPath(s.ns, s.name)
	o := evObservation{relevance: elsewhere, tier: tierContext, tone: evInfo, subject: s}
	if s.kind == "ServiceAccount" && s.ns == ev.target.Namespace && s.name == ev.serviceAccount() {
		o.relevance = onTarget
	}
	if ck, ok := v["accessCheck"].(payload); ok {
		what := str(ck, "resource")
		if sub := str(ck, "subresource"); sub != "" {
			what += "/" + sub
		}
		if g := str(ck, "group"); g != "" {
			what += "." + g
		}
		verb, failed := str(ck, "verb"), str(ck, "evaluationError")
		allowed, denied := yes(ck, "allowed"), yes(ck, "denied")
		unknown := failed != "" && !allowed && !denied
		verdict := orDefault(str(ck, "reason"), cond(allowed, "Allowed by RBAC", cond(denied, "Explicitly denied", "No RBAC rule allows it")))
		o.title = who + cond(allowed, " can ", " cannot ") + verb + " " + what
		if unknown {
			o.title, verdict = "Could not check whether "+who+" can "+verb+" "+what, "Could not be evaluated: "+failed
		}
		if !allowed {
			o.tier, o.tone = tierSupporting, evWarning
		}
		ns := str(ck, "namespace")
		o.summary = joinParts(" · ", verdict, cond(ns == "", "cluster-wide", "namespace "+ns), str(ck, "resourceName"))
		o.blocks = []evBlock{{kind: "text", text: o.summary}}
		ev.limit("Permissions", failed, "error")
		ev.observe(src, "permissions", "check:"+who+":"+verb+":"+what+":"+ns+":"+str(ck, "resourceName"), o)
		return
	}
	bindings, rules := objects(v, "bindings"), objects(v, "flatRules")
	cut := yes(v, "truncated")
	o.title = "Permissions of " + who
	o.summary = plural(len(bindings), "binding", "bindings") + fmt.Sprintf(" · %d%s effective %s", len(rules), cond(cut, "+", ""), cond(len(rules) == 1 && !cut, "rule", "rules"))
	for _, b := range bindings {
		o.blocks = append(o.blocks, evBlock{kind: "row", tone: evNone, text: firstNonEmpty(str(b, "name"), str(b, "binding", "name")), right: firstNonEmpty(str(b, "kind"), str(b, "binding", "kind")),
			detail: joinParts(" ", str(b, "roleRef", "kind"), str(b, "roleRef", "name"))})
	}
	if len(rules) > 0 {
		o.blocks = append(o.blocks, evBlock{kind: "head", text: "Effective rules"})
	}
	for _, r := range rules[:min(len(rules), 200)] {
		what := append(strs(r, "resources"), strs(r, "nonResourceURLs")...)
		o.blocks = append(o.blocks, evBlock{kind: "row", tone: evNone, text: strings.Join(strs(r, "verbs"), ", "), detail: joinParts(" · ", strings.Join(what, ", "), strings.Join(strs(r, "apiGroups"), ", "), strings.Join(strs(r, "resourceNames"), ", "))})
	}
	if cut {
		ev.limit("Permissions", orDefault(str(v, "narrowHint"), "The effective rule list was truncated; it is not the subject's complete permission set."), "truncated")
	}
	ev.limit("Permissions", str(v, "subjectWarning"), "unknown")
	ev.observe(src, "permissions", "subject:"+who, o)
}

// serviceAccount is what the target runs as, from its own captured spec.
func (ev *aiEvidence) serviceAccount() string {
	for _, src := range slices.Backward(ev.source) {
		if src.tool != "diagnose" && src.tool != "get_resource" {
			continue
		}
		v := toolArgs(src.step.Result)
		obj := v
		if inner, ok := v["resource"].(payload); ok {
			obj = inner
		}
		if ev.relevanceOf(objectSubject(obj)) != onTarget {
			continue
		}
		spec := cond(str(obj, "kind") == "Pod", dig(obj, "spec"), dig(obj, "spec", "template", "spec"))
		if str(obj, "kind") == "CronJob" {
			spec = dig(obj, "spec", "jobTemplate", "spec", "template", "spec")
		}
		if m, ok := spec.(payload); ok {
			return orDefault(str(m, "serviceAccountName"), "default")
		}
	}
	return ""
}

func (ev *aiEvidence) readPosture(src *evSource, v payload) {
	upgrade := src.tool == "get_cluster_upgrade_readiness"
	label, rows := "Posture findings", objects(v, "findings")
	if upgrade {
		label = "Upgrade findings"
		if t := str(v, "targetVersion"); t != "" {
			label += " for " + t
		}
		if v["check"] == nil {
			ev.empty(src, "posture:upgrade:verdict:"+src.scope(), "posture", label, orDefault(prefixed("verdict ", words(str(v, "verdict"))), src.scope()), str(v, "verdictCaveat"), elsewhere)
			return
		}
		rows = objects(v, "check", "findings")
	} else if _, ok := v["findings"].([]any); !ok && v["findings"] != nil {
		ev.unreadable(src, "")
		return
	}
	if yes(v, "truncated") {
		ev.limit(label, "The scan hit its cap; findings past it were not returned. A namespace-scoped scan shows the rest.", "unknown")
	}
	if missing := strs(v, "missingInputs"); len(missing) > 0 {
		ev.limit(label, "Inputs missing from the scan: "+strings.Join(missing, ", ")+".", "unknown")
	}
	o := evObservation{relevance: elsewhere, tier: tierContext, tone: evNone, title: label}
	mine, other := 0, []evBlock{}
	for _, f := range rows {
		var s evSubject
		check, sev, msg := str(f, "check"), str(f, "severity"), str(f, "message")
		if upgrade {
			at, _ := f["resource"].(payload)
			if at == nil {
				at, _ = f["managedBy"].(payload)
			}
			s = evSubject{kind: str(at, "kind"), group: str(at, "group"), ns: str(at, "namespace"), name: str(at, "name")}
			check, sev, msg = orDefault(str(f, "title"), str(v, "check", "title")), orDefault(str(f, "level"), "review"), joinParts(" ", str(f, "impact"), str(f, "evidence", "detail"))
		} else if parts := strings.Split(str(f, "resource"), "/"); len(parts) == 3 {
			s = evSubject{kind: parts[0], anyGroup: true, ns: parts[1], name: parts[2]}
		}
		if s.name == "" {
			continue
		}
		on := ev.relevanceOf(s) == onTarget
		b := evBlock{kind: "row", tone: cond(on, severityTone(sev), evNone), named: on, text: check, right: sev, detail: joinParts(" · ", s.kind+" "+namedPath(s.ns, s.name), msg, str(f, "remediation"))}
		o.also = append(o.also, s)
		if on {
			mine++
			o.blocks = append(o.blocks, b)
		} else {
			other = append(other, b)
		}
	}
	args, _ := json.Marshal(src.args)
	id := src.tool + ":" + string(args)
	switch {
	case mine > 0:
		o.relevance = onTarget
		o.summary = plural(mine, "finding", "findings") + " on this resource · " + src.scope()
		ev.observe(src, "posture", id, o)
	case len(other) > 0 && ev.target.Name == "":
		o.blocks = other
		o.summary = plural(len(other), "finding", "findings") + " · " + src.scope()
		ev.observe(src, "posture", id, o)
	default:
		text := ""
		if len(other) > 0 {
			text = plural(len(other), "finding", "findings") + " elsewhere in the scan."
		}
		title := "No " + strings.ToLower(label[:1]) + label[1:]
		ev.empty(src, "posture:"+id, "posture", title+cond(ev.target.Name != "", " on this resource", ""), src.scope(), text, nearIt)
	}
}

func (ev *aiEvidence) readGraph(src *evSource, v payload) {
	graph := v
	near := src.tool == "get_neighborhood"
	if near {
		graph, _ = v["subgraph"].(payload)
	}
	nodes, edges := objects(graph, "nodes"), objects(graph, "edges")
	nodeCount, edgeCount := len(nodes), len(edges)
	o := evObservation{relevance: elsewhere, tier: tierContext, tone: evInfo, title: "Resource topology"}
	if stats, ok := v["stats"].(payload); ok {
		n, _ := num(stats, "nodes")
		e, _ := num(stats, "edges")
		nodeCount, edgeCount = int(n), int(e)
	} else if graph == nil || graph["nodes"] == nil {
		ev.unreadable(src, "")
		return
	}
	problems := strs(v, "problems")
	names := map[string]string{}
	for _, n := range nodes {
		s := evSubject{kind: str(n, "kind"), anyGroup: true, ns: firstNonEmpty(str(n, "namespace"), str(n, "data", "namespace")), name: str(n, "name")}
		names[str(n, "id")] = s.kind + " " + s.name
		o.also = append(o.also, s)
		if st := str(n, "status"); !near && (st == "unhealthy" || st == "degraded") {
			problems = append(problems, s.kind+" "+s.name+": "+st)
		}
	}
	for _, s := range problems {
		o.blocks = append(o.blocks, evBlock{kind: "row", tone: evWarning, text: s})
	}
	if len(problems) > 0 {
		o.tone = evWarning
	}
	for _, e := range edges {
		o.blocks = append(o.blocks, evBlock{kind: "row", tone: evNone, text: orDefault(names[str(e, "source")], str(e, "source")), detail: words(str(e, "type")) + " → " + orDefault(names[str(e, "target")], str(e, "target"))})
	}
	for _, ns := range objects(v, "namespaces") {
		o.blocks = append(o.blocks, evBlock{kind: "head", text: str(ns, "namespace")})
		for _, ch := range strs(ns, "chains") {
			o.blocks = append(o.blocks, evBlock{kind: "row", tone: evNone, text: ch})
		}
	}
	o.summary = fmt.Sprintf("%d nodes · %d relationships", nodeCount, edgeCount)
	ev.narrowed(src, v)
	for _, w := range strs(v, "warnings") {
		ev.limit("Topology coverage", w, "unknown")
	}
	if yes(v, "requiresNamespaceFilter") {
		ev.limit("Topology scale", "The all-namespace topology was not built because the cluster is too large; run a namespace-scoped topology search to collect a smaller graph.", "unknown")
	} else if yes(v, "largeCluster") {
		ev.limit("Topology scale", "Large-cluster optimizations were active; high-cardinality detail may be grouped.", "truncated")
	}
	kind, id := "topology", src.scope()
	if near {
		root := evSubject{kind: str(v, "root", "kind"), group: str(v, "root", "group"), ns: str(v, "root", "namespace"), name: str(v, "root", "name")}
		o.title, o.subject, o.relevance = "Relationships around "+root.kind+" "+root.name, root, ev.relevanceOf(root)
		kind, id = "relationships", root.group+":"+root.kind+":"+root.ns+":"+root.name
		if yes(v, "truncated") && str(v, "narrowHint") == "" {
			ev.limit("Relationships", "The relationship view reached its resource limit and may be incomplete.", "truncated")
		}
	}
	ev.observe(src, kind, id, o)
}

// --- Prometheus ---

var vitalLabels = map[string]string{"cpu": "CPU usage", "memory": "Memory working set", "restarts": "Restarts in trailing 1h"}

func readSeries(rows []payload) []evSeries {
	out := make([]evSeries, 0, len(rows))
	for _, s := range rows {
		x := evSeries{name: seriesName(s)}
		for _, p := range objects(s, "dataPoints") {
			t, _ := float(p["timestamp"])
			if val, ok := float(p["value"]); ok {
				x.points = append(x.points, evPoint{time.Unix(0, int64(t*float64(time.Second))), val})
			}
		}
		out = append(out, x)
	}
	return out
}

func seriesName(s payload) string {
	labels, _ := s["labels"].(payload)
	for _, k := range []string{"pod", "container", "workload", "deployment", "instance", "job"} {
		if v := str(labels, k); v != "" {
			return v
		}
	}
	var parts []string
	for _, k := range sortedKeys(labels) {
		if k != "__name__" {
			parts = append(parts, k+"="+str(labels, k))
		}
	}
	return strings.Join(parts, ", ")
}

func windowLabel(start, end, step string) string {
	from, to := parseTime(start), parseTime(end)
	if from.IsZero() || !to.After(from) {
		return ""
	}
	m := int(to.Sub(from).Round(time.Minute).Minutes())
	w := fmt.Sprintf("%dm", m)
	switch {
	case m >= 2880:
		w = fmt.Sprintf("%dd", (m+720)/1440)
	case m >= 120:
		w = fmt.Sprintf("%dh", (m+30)/60)
	case m == 60:
		w = "1h"
	}
	w += " window"
	if step != "" && step != "0s" {
		w += " · " + step + " step"
	}
	return w
}

func (ev *aiEvidence) addVitals(src *evSource, v payload, sub evSubject, rel evRelevance) {
	m, ok := v["metrics"].(payload)
	if !ok {
		return
	}
	ev.limit("Workload metrics", str(m, "error"), "error")
	pods, _ := num(m, "pods")
	label := plural(int(pods), "current pod", "current pods")
	if yes(m, "partial") {
		omitted, _ := num(m, "omittedPods")
		label = fmt.Sprintf("first %d of %d current pods", pods, pods+omitted)
	}
	window := windowLabel(str(m, "window", "start"), str(m, "window", "end"), str(m, "window", "step"))
	for _, s := range objects(m, "series") {
		name := vitalLabels[str(s, "category")]
		if name == "" {
			continue
		}
		series := readSeries(objects(s, "series"))
		o := evObservation{relevance: rel, tier: tierSupporting, tone: evNone, title: name + " · " + src.scope(), subject: sub,
			summary: joinParts(" · ", cond(len(series) == 0, "No samples in the window", label), window),
			blocks:  []evBlock{{kind: "chart", series: series, unit: str(s, "unit")}, {kind: "log", text: "Query", lines: []string{str(s, "query")}}}}
		if yes(s, "incomplete") {
			o.summary += " · store answered in part"
			ev.limit("Workload metrics", name+": "+orDefault(str(s, "incompleteNote"), "the metrics store answered only in part"), "truncated")
		}
		ev.observe(src, "metrics", "diagnose:"+sub.kind+":"+sub.ns+":"+sub.name+":"+str(s, "category"), o)
	}
}

var evMetricNames = map[string]string{
	"container_cpu_usage_seconds_total": "CPU usage", "container_cpu_cfs_throttled_seconds_total": "CPU throttling",
	"container_memory_working_set_bytes": "Memory working set", "container_memory_usage_bytes": "Memory usage", "container_memory_rss": "Memory RSS",
	"kube_pod_container_status_restarts_total": "Restarts", "container_network_receive_bytes_total": "Network received",
	"container_network_transmit_bytes_total": "Network transmitted", "container_fs_usage_bytes": "Filesystem usage", "up": "Scrape target up",
}

// exactNames are the names a matcher selects when it lists them whole; a
// pattern that could select more lists none.
func exactNames(op, value string) []string {
	if op == "=" {
		return []string{value}
	}
	if op != "=~" {
		return nil
	}
	value = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(strings.TrimPrefix(value, "^"), "$"), "("), ")")
	var out []string
	for _, n := range strings.Split(value, "|") {
		plain := strings.ReplaceAll(n, `\.`, "")
		if plain == "" || strings.ContainsAny(plain, `.*+?[](){}\^$`) {
			return nil
		}
		out = append(out, strings.ReplaceAll(n, `\.`, "."))
	}
	return out
}

// queryRelevance is whose numbers a query reads: the target's only when every
// selector names it, or Pods a diagnosis tied to it.
func (ev *aiEvidence) queryRelevance(selectors []payload, unknown bool) evRelevance {
	if unknown || len(selectors) == 0 || ev.target.Namespace == "" {
		return elsewhere
	}
	out := onTarget
	for _, s := range selectors {
		in, mine, other := false, false, false
		for _, m := range objects(s, "matchers") {
			label := str(m, "label")
			names := exactNames(str(m, "op"), str(m, "value"))
			only := func(f func(string) bool) bool {
				return len(names) > 0 && !slices.ContainsFunc(names, func(n string) bool { return !f(n) })
			}
			target := func(n string) bool { return n == ev.target.Name }
			switch {
			case label == "namespace":
				in = only(func(n string) bool { return n == ev.target.Namespace })
			case label == "container":
			case label == "pod" && strings.EqualFold(ev.target.Kind, "Pod"):
				mine, other = mine || only(target), other || !only(target)
			case label == "pod":
				own := only(func(n string) bool { return ev.pods[n] })
				mine, other = mine || own, other || !own
			case label == "workload_type":
				if len(names) > 0 && !only(func(n string) bool { return strings.EqualFold(n, ev.target.Kind) }) {
					other = true
				}
			case label == strings.ToLower(ev.target.Kind) || label == "workload" || (label == "job_name" && strings.EqualFold(ev.target.Kind, "Job")):
				mine, other = mine || only(target), other || !only(target)
			default:
				other = true
			}
		}
		switch {
		case !in:
			return elsewhere
		case mine:
		case other:
			out = max(out, nearIt)
		default:
			return elsewhere
		}
	}
	return out
}

func (ev *aiEvidence) readQuery(src *evSource, v payload) {
	query, mode := str(v, "query"), str(v, "type")
	if query == "" || (mode != "range" && mode != "instant") {
		ev.unreadable(src, "Prometheus query")
		return
	}
	const label = "Prometheus query"
	if yes(v, "partial") {
		ev.limit(label, "The metrics backend returned a partial result, so some series may be missing.", "unknown")
	}
	if w := strs(v, "warnings"); len(w) > 0 {
		ev.limit(label, "The metrics backend returned "+cond(len(w) == 1, "a warning", fmt.Sprintf("%d warnings", len(w)))+" with this result: "+strings.Join(w, "; "), "unknown")
	}
	if i := strs(v, "infos"); len(i) > 0 {
		ev.limit(label, "Prometheus noted about this query: "+strings.Join(i, "; "), "unknown")
	}
	if yes(v, "truncated") {
		ev.limit(label, "The result of `"+query+"` was too large to keep, so Radar cannot chart it. "+str(v, "note"), "unknown")
		return
	}
	selectors := objects(v, "selectors")
	var metrics []string
	for _, s := range selectors {
		if m := str(s, "metric"); m != "" {
			metrics = append(metrics, m)
		}
	}
	metrics = uniqueStrings(metrics)
	rel := ev.queryRelevance(selectors, yes(v, "selectorsUnknown"))
	series := readSeries(objects(v, "series"))
	o := evObservation{relevance: rel, tier: tierSupporting, tone: evNone, title: cond(mode == "range", "Prometheus metrics", "Prometheus values")}
	from := ""
	unit := ""
	if len(metrics) == 1 {
		o.title, from = metrics[0], "Prometheus"
		unit = metricUnit(metrics[0], query)
		if f := evMetricNames[metrics[0]]; f != "" {
			o.title, from = f, metrics[0]
			if rel == onTarget {
				o.title += " · " + ev.target.Kind + " " + namedPath(ev.target.Namespace, ev.target.Name)
			}
		}
	}
	if rel == onTarget {
		o.subject = evSubject{kind: ev.target.Kind, group: ev.target.Group, ns: ev.target.Namespace, name: ev.target.Name}
	}
	window := cond(mode == "range", windowLabel(str(v, "start"), str(v, "end"), str(v, "step")), "")
	o.summary = joinParts(" · ", from, cond(len(series) == 0, "No series matched", fmt.Sprintf("%d series", len(series))), window)
	o.blocks = []evBlock{{kind: "chart", series: series, unit: unit}, {kind: "log", text: "Query", lines: []string{query}}}
	if n := str(v, "note"); n != "" {
		o.blocks = append(o.blocks, evBlock{kind: "hint", text: n})
	}
	ev.observe(src, "metrics", mode+":"+query+":"+str(v, "start")+":"+str(v, "end")+":"+str(v, "step"), o)
}

func metricUnit(metric, query string) string {
	rate := strings.Contains(query, "rate(")
	switch {
	case strings.Contains(query, "/") || strings.Contains(query, "quantile") || strings.Contains(query, "count("):
		return ""
	case strings.HasSuffix(metric, "_bytes"):
		return "bytes"
	case strings.HasSuffix(metric, "_bytes_total"):
		return cond(rate, "bytes/s", "bytes")
	case metric == "container_cpu_usage_seconds_total" && rate:
		return "cores"
	}
	return ""
}

func (ev *aiEvidence) readMetricNames(src *evSource, v payload) {
	n, ok := num(v, "count")
	if !ok {
		ev.unreadable(src, "")
		return
	}
	match, label := str(v, "match"), str(v, "label")
	title := "Metric names"
	if label != "" {
		title = "Values of " + label
	} else if match != "" {
		title += " matching " + match
	}
	if yes(v, "truncated") {
		ev.limit("Metric discovery", "The catalogue was truncated; a narrower selector would show the rest.", "unknown")
	}
	ev.empty(src, "metrics:discover:"+match+":"+label, "metrics", title, fmt.Sprintf("%d %s · last hour", n, cond(label != "", "values", "metrics")), str(v, "note"), elsewhere)
}

func (ev *aiEvidence) readRules(src *evSource, v payload) {
	if _, ok := v["rules"].([]any); !ok && v["rules"] != nil {
		ev.unreadable(src, "")
		return
	}
	if yes(v, "truncated") {
		ev.limit("Alert rules", strings.TrimSpace("The rule list was capped, so additional matching rules may exist. "+str(v, "note")), "truncated")
	}
	names := func(labels payload) bool {
		if str(labels, "namespace") != ev.target.Namespace || ev.target.Name == "" {
			return false
		}
		return str(labels, strings.ToLower(ev.target.Kind)) == ev.target.Name || str(labels, "workload") == ev.target.Name || ev.pods[str(labels, "pod")]
	}
	alerting, named, away, gap := 0, false, true, false
	for _, r := range objects(v, "rules") {
		if !strings.EqualFold(str(r, "type"), "alerting") {
			continue
		}
		alerting++
		active := objects(r, "alerts")
		active = append(active, objects(r, "instances")...)
		rel, mine := elsewhere, 0
		labels, _ := r["labels"].(payload)
		if names(labels) {
			rel = nearIt
		}
		away = away && len(active) > 0
		var rows []evBlock
		for _, in := range active {
			l, _ := in["labels"].(payload)
			on := names(l)
			if on {
				rel, mine = onTarget, mine+1
			}
			if ns := str(l, "namespace"); ns == "" || ns == ev.target.Namespace {
				away = false
			}
			rows = append(rows, evBlock{kind: "row", tone: cond(str(in, "state") == "firing", evAlert, evWarning), named: on, text: orDefault(seriesName(in), "instance"), detail: joinParts(" · ", str(in, "state"), prefixed("value ", str(in, "value")))})
		}
		id := str(r, "group") + ":" + str(r, "name") + ":" + str(r, "query")
		if g := ev.byKey["alerts\x00"+id]; g != nil && len(active) == 0 && g.latest.relevance != elsewhere {
			rel = g.latest.relevance
		}
		named = named || rel != elsewhere
		state := strings.ToLower(str(r, "state"))
		o := evObservation{relevance: rel, tier: tierContext, tone: evNone, title: strings.TrimSpace(str(r, "name") + " " + state)}
		switch state {
		case "firing":
			o.tier, o.tone = tierSupporting, cond(str(labels, "severity") == "critical", evError, evAlert)
		case "pending":
			o.tier, o.tone = tierSupporting, evWarning
		}
		o.summary = "No active instances · " + str(r, "group")
		if len(active) > 0 {
			o.summary = plural(len(active), "active instance", "active instances")
			if mine > 0 {
				o.summary += fmt.Sprintf(", %d naming %s", mine, ev.target)
			}
			o.summary += " · " + str(r, "group")
		}
		for _, k := range []string{"summary", "description"} {
			if s := str(r, "annotations", k); s != "" {
				o.blocks = append(o.blocks, evBlock{kind: "text", text: s})
			}
		}
		o.blocks = append(append(o.blocks, rows...), evBlock{kind: "log", text: "Expression", lines: []string{str(r, "query")}})
		ev.observe(src, "alerts", id, o)
		// A rule read again is in a new state, whatever it names now.
		g := ev.byKey["alerts\x00"+id]
		g.latest = g.all[len(g.all)-1]
		switch health := strings.ToLower(str(r, "health")); health {
		case "ok":
		case "err":
			gap = true
			ev.limit("Alert rule "+str(r, "name"), "Prometheus reported an evaluation error for this rule, so its state may be stale or missing.", "error")
		default:
			gap = true
			ev.limit("Alert rule "+str(r, "name"), "Prometheus has not reported a successful evaluation for this rule, so its state is unknown.", "unknown")
		}
	}
	state := strings.ToLower(src.arg("state"))
	if ev.target.Name == "" || yes(v, "truncated") || named || gap || src.arg("name") != "" || src.arg("group") != "" || (state != "firing" && state != "pending") || (alerting > 0 && !away) {
		return
	}
	text := "0 alerting rules returned (filter: state=" + state + ")."
	if alerting > 0 {
		text = plural(alerting, "alerting rule", "alerting rules") + " returned (filter: state=" + state + "), every instance in another namespace; none names " + ev.target.String() + "."
	}
	ev.empty(src, "alerts:receipt:"+state, "alerts", "No "+state+" alerts matched this "+ev.target.Kind, ev.target.String(), text, onTarget)
}
