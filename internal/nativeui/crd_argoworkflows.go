package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

var argoWorkflowKinds = map[string]kindView{
	"argoproj.io/workflows":                {status: argoWorkflowStatus, cells: argoWorkflowCells, sections: argoWorkflowSections},
	"argoproj.io/cronworkflows":            {status: argoCronWorkflowStatus, cells: argoCronWorkflowCells, sections: argoCronWorkflowSections},
	"argoproj.io/workflowtemplates":        {cells: argoWorkflowTemplateCells, sections: argoWorkflowTemplateSections},
	"argoproj.io/clusterworkflowtemplates": {cells: argoWorkflowTemplateCells, sections: argoWorkflowTemplateSections},
}

// argoWorkflowTone leaves a run in progress uncolored: that is its ordinary
// state.
func argoWorkflowTone(phase string) Tone {
	return cond(phase == "Running", ToneNeutral, wfPhaseTone(phase))
}

func argoWorkflowStatus(obj map[string]any) (string, Tone) {
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	return phase, argoWorkflowTone(phase)
}

// argoSpan is how long something ran, or has so far.
func argoSpan(started, finished string, now time.Time) (time.Duration, bool) {
	from, err := time.Parse(time.RFC3339, started)
	if err != nil {
		return 0, false
	}
	if to, err := time.Parse(time.RFC3339, finished); err == nil {
		return to.Sub(from), true
	}
	return now.Sub(from), true
}

func argoWorkflowCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(argoWorkflowStatus(obj))
	r.cells["duration"] = plainCell("")
	if span, ok := argoSpan(str(obj, "status", "startedAt"), str(obj, "status", "finishedAt"), now); ok {
		r.cells["duration"] = plainCell(shortSpan(span)).sortNum(span.Seconds())
	}
	pods, done := int64(0), int64(0)
	for _, n := range bkMap(obj, "status", "nodes") {
		if n, _ := n.(map[string]any); str(n, "type") == "Pod" {
			pods++
			done += cond[int64](str(n, "phase") == "Succeeded", 1, 0)
		}
	}
	r.cells["progress"] = plainCell("")
	if pods > 0 {
		r.cells["progress"] = plainCell(fmt.Sprintf("%d/%d", done, pods)).sortNum(ratioOf(done, pods))
	}
	template := str(obj, "spec", "workflowTemplateRef", "name")
	r.cells["template"] = plainCell(template).tipped(template)
}

func argoWorkflowProblems(obj map[string]any, m *wfModel) []string {
	phase := str(obj, "status", "phase")
	if !failedPhase(phase) {
		return nil
	}
	short := func(s string) string {
		if r := []rune(s); len(r) > 300 {
			return string(r[:299]) + "…"
		}
		return s
	}
	out := []string{short(firstNonEmpty(str(obj, "status", "message"), "Workflow "+strings.ToLower(phase)))}
	n := 0
	for _, node := range m.nodes {
		leaf := slices.Contains([]string{"Pod", "Suspend", "Skipped", "Container"}, node.typ)
		if !failedPhase(node.phase) || (!leaf && node.message == "") {
			continue
		}
		if n++; n > 12 {
			break
		}
		if text := short(node.label + cond(node.message != "", ": "+node.message, " failed")); !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

func argoSeconds(s int64) string {
	m, h := s/60, s/3600
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case m < 60:
		return fmt.Sprintf("%dm", m) + cond(s%60 > 0, fmt.Sprintf(" %ds", s%60), "")
	}
	return fmt.Sprintf("%dh", h) + cond(m%60 > 0, fmt.Sprintf(" %dm", m%60), "")
}

func argoWorkflowSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	phase, tone := argoWorkflowStatus(obj)
	m := buildWorkflow(obj)
	if problems := argoWorkflowProblems(obj, m); len(problems) > 0 {
		out = append(out, alertSection(ToneUnhealthy, "Workflow Issues", "", problems...))
	} else if phase == "Succeeded" {
		out = append(out, alertSection(ToneHealthy, "Workflow Completed Successfully", ""))
	}

	duration := ""
	if span, ok := argoSpan(str(obj, "status", "startedAt"), str(obj, "status", "finishedAt"), now); ok {
		duration = longSpan(span) + cond(str(obj, "status", "finishedAt") == "", " (running)", "")
	}
	definition := Field{}
	for _, ref := range m.refs {
		if !ref.task {
			link := ref.link()
			definition = Field{Label: "Definition", Value: ref.label(), Ref: &link}
			break
		}
	}
	estimated := ""
	if s, ok := num(obj, "status", "estimatedDuration"); ok {
		estimated = argoSeconds(s)
	}
	var usage []string
	for _, kv := range pairs(bkStrings(bkMap(obj, "status", "resourcesDuration"))) {
		k, v, _ := strings.Cut(kv, "=")
		usage = append(usage, k+": "+v+"s")
	}
	out = append(out, factSection("Status", toned("Phase", phase, tone), kv("Duration", duration),
		kv("Started", bkWhen(str(obj, "status", "startedAt"), "", now)), kv("Finished", bkWhen(str(obj, "status", "finishedAt"), "Running...", now)),
		definition, kv("Progress", str(obj, "status", "progress")), kv("Estimated Duration", estimated), kv("Resource Usage", strings.Join(usage, ", "))))

	if len(m.nodes) > 0 {
		out = append(out, argoExecution(m, now))
	}
	return append(out, argoParameters(list(obj, "spec", "arguments", "parameters")))
}

func argoExecution(m *wfModel, now time.Time) Section {
	g := &Grid{Columns: []string{"Step", "Phase", "Type", "Duration", "Details"}, ToneCol: 1, Links: map[[2]int]Ref{}}
	for i, row := range m.rows() {
		n := row.node
		name := strings.Repeat(" ", min(row.depth, 6)) + n.label
		switch {
		case n.typ == "Skipped" || n.phase == "Skipped":
			name += " (skipped)"
		case n.typ == "Suspend":
			name += " (suspend)"
		}
		duration := "-"
		if span, ok := argoSpan(n.started, n.finished, now); ok {
			duration = longSpan(span)
		}
		detail := cond(failedPhase(n.phase), n.message, "")
		if n.ref != nil {
			detail = strings.TrimPrefix(detail+" · Uses "+n.ref.label(), " · ")
			g.Links[[2]int{i, 4}] = n.ref.link()
		}
		g.Rows = append(g.Rows, []string{name, n.phase, n.shown, duration, detail})
		g.Tones = append(g.Tones, argoWorkflowTone(n.phase))
	}
	return Section{Title: fmt.Sprintf("Execution (%s)", plural(len(m.nodes), "node", "nodes")), Grid: g}
}

func argoParameters(params []map[string]any) Section {
	if len(params) == 0 {
		return Section{}
	}
	s := Section{Title: fmt.Sprintf("Arguments (%d)", len(params))}
	for _, p := range params {
		s.Fields = append(s.Fields, kv(str(p, "name"), firstNonEmpty(val(p, "value"), "-")))
	}
	return s
}

func argoCronWorkflowStatus(obj map[string]any) (string, Tone) {
	switch active := bkLen(obj, "status", "active"); {
	case dig(obj, "spec", "suspend") == true:
		return "Suspended", ToneDegraded
	case active > 0:
		return fmt.Sprintf("%d active", active), ToneNeutral
	case str(obj, "status", "lastScheduledTime") != "":
		return "Idle", ToneNeutral
	}
	return "Never run", ToneNeutral
}

func argoSchedules(obj map[string]any) []string {
	if s := texts(obj, "spec", "schedules"); len(s) > 0 {
		return s
	}
	if s := str(obj, "spec", "schedule"); s != "" {
		return []string{s}
	}
	return nil
}

func argoCronWorkflowCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(argoCronWorkflowStatus(obj))
	r.cells["schedule"] = plainCell(strings.Join(argoSchedules(obj), ", ")).inMono()
	last := stamp(obj, "status", "lastScheduledTime")
	r.cells["lastRun"] = plainCell("Never").sortNum(0)
	if !last.IsZero() {
		r.cells["lastRun"] = plainCell(Age(last, now)).sortNum(float64(last.Unix()))
	}
	template := firstNonEmpty(str(obj, "spec", "workflowSpec", "workflowTemplateRef", "name"), str(obj, "spec", "workflowSpec", "entrypoint"))
	r.cells["template"] = plainCell(template).tipped(template)
}

func argoCronWorkflowSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	ns := str(obj, "metadata", "namespace")
	suspended := dig(obj, "spec", "suspend") == true
	active := list(obj, "status", "active")
	last := str(obj, "status", "lastScheduledTime")
	if suspended {
		out = append(out, alertSection(ToneNeutral, "CronWorkflow Suspended", "No new Workflows will be scheduled until this CronWorkflow is resumed."))
	} else if last == "" && len(active) == 0 {
		out = append(out, alertSection(ToneNeutral, "Never Scheduled", "This CronWorkflow has no retained active or historical Workflow runs in status."))
	}
	schedules := argoSchedules(obj)
	human := ""
	if len(schedules) == 1 {
		human = cronWords(schedules[0])
	}
	spec := bkMap(obj, "spec", "workflowSpec")
	ref := bkMap(spec, "workflowTemplateRef")
	template := Field{}
	if name := firstNonEmpty(str(ref, "name"), str(ref, "template")); name != "" {
		cluster := ref["clusterScope"] == true
		link := wfTemplateRef{name: name, namespace: cond(cluster, "", ns), cluster: cluster}
		to := link.link()
		template = Field{Label: "Template Ref", Value: link.label(), Ref: &to}
	}
	deadline := "None"
	if s := n64(obj, "spec", "startingDeadlineSeconds"); s != 0 {
		deadline = fmt.Sprintf("%ds", s)
	}
	out = append(out,
		factSection("Schedule", kv(cond(len(schedules) == 1, "Schedule", "Schedules"), strings.Join(schedules, ", ")), kv("Human", human),
			kv("Timezone", firstNonEmpty(str(obj, "spec", "timezone"), "Cluster default")), kv("Suspend", bkYesNo(suspended)),
			kv("Concurrency", firstNonEmpty(str(obj, "spec", "concurrencyPolicy"), "Allow")), kv("Last Scheduled", bkWhen(last, "Never", now)),
			kv("Active Workflows", fmt.Sprint(len(active)))),
		factSection("Workflow Template", template, kv("Entrypoint", firstNonEmpty(str(spec, "entrypoint"), "-")),
			kv("Arguments", fmt.Sprint(bkLen(spec, "arguments", "parameters"))), kv("Templates", fmt.Sprint(bkLen(spec, "templates")))),
		factSection("History", kv("Success History", fmt.Sprint(bkOr(obj, 3, "spec", "successfulJobsHistoryLimit"))),
			kv("Failed History", fmt.Sprint(bkOr(obj, 1, "spec", "failedJobsHistoryLimit"))), kv("Starting Deadline", deadline)))
	if len(active) > 0 {
		s := Section{Title: "Active Workflows"}
		for _, wf := range active {
			s.Fields = append(s.Fields, nonEmpty(refFact("Workflow", "Workflow", argoRolloutGroup, firstNonEmpty(str(wf, "namespace"), ns), str(wf, "name")))...)
		}
		out = append(out, s)
	}
	return out
}

func argoWorkflowTemplateCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["entrypoint"] = plainCell(str(obj, "spec", "entrypoint"))
	r.cells["templates"] = numCell(int64(bkLen(obj, "spec", "templates")))
}

func argoWorkflowTemplateSections(obj map[string]any, _ time.Time) []Section {
	templates := list(obj, "spec", "templates")
	out := []Section{factSection("Overview", kv("Entrypoint", str(obj, "spec", "entrypoint")), kv("Templates", fmt.Sprint(len(templates))),
		kv("Service Account", str(obj, "spec", "serviceAccountName")))}
	if len(templates) > 0 {
		s := Section{Title: fmt.Sprintf("Templates (%d)", len(templates))}
		names := func(t map[string]any, side string) string {
			var out []string
			for _, p := range list(t, side, "parameters") {
				out = append(out, str(p, "name"))
			}
			for _, x := range list(t, side, "artifacts") {
				out = append(out, str(x, "name")+" (artifact)")
			}
			return strings.Join(out, ", ")
		}
		for _, t := range templates {
			typ := "unknown"
			for _, k := range []string{"steps", "dag", "script", "container", "resource"} {
				if t[k] != nil {
					typ = k
					break
				}
			}
			s.Cards = append(s.Cards, Card{Title: str(t, "name"), Sub: typ, Fields: nonEmpty(
				kv("Image", firstNonEmpty(str(t, "container", "image"), str(t, "script", "image"))), kv("Inputs", names(t, "inputs")), kv("Outputs", names(t, "outputs")))})
		}
		out = append(out, s)
	}
	out = append(out, argoParameters(list(obj, "spec", "arguments", "parameters")))
	if secrets := list(obj, "spec", "imagePullSecrets"); len(secrets) > 0 {
		s := Section{Title: fmt.Sprintf("Image Pull Secrets (%d)", len(secrets))}
		for _, x := range secrets {
			s.Tags = append(s.Tags, str(x, "name"))
		}
		out = append(out, s)
	}
	return out
}
