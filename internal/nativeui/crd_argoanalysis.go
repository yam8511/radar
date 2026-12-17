package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

func argoAnalysisRunCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(argoAnalysisStatus(obj))
	labels := strMap(obj, "metadata", "labels")
	trigger := labels["rollout-type"]
	if step := labels["step-index"]; trigger != "" && step != "" {
		trigger += " (step " + step + ")"
	}
	r.cells["trigger"] = plainCell(trigger)
	results := list(obj, "status", "metricResults")
	if len(results) == 0 {
		r.cells["metrics"] = plainCell("")
		return
	}
	total, passing, failing := 0, 0, 0
	var tip []string
	for _, m := range results {
		phase, dry := str(m, "phase"), m["dryRun"] == true
		tip = append(tip, str(m, "name")+": "+firstNonEmpty(phase, "Unknown")+cond(dry, " (dry-run)", ""))
		// A dry run does not count toward the verdict.
		if dry {
			continue
		}
		total++
		switch phase {
		case "Successful":
			passing++
		case "Failed", "Error", "Inconclusive":
			failing++
		}
	}
	l := plainCell(fmt.Sprintf("%d/%d passing", passing, total))
	if failing > 0 {
		l = inked(fmt.Sprintf("%d/%d not passing", failing, total), inkWarn)
	}
	r.cells["metrics"] = l.tipped(strings.Join(tip, "\n"))
}

// argoRunTone is how an AnalysisRun's own overview colors its phases: one
// still running is no problem yet.
func argoRunTone(phase string) Tone {
	return cond(phase == "Running" || phase == "Pending", ToneNeutral, argoAnalysisTone(phase))
}

func argoAnalysisRunSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	results := list(obj, "status", "metricResults")
	verdict := func(phases ...string) string {
		for _, m := range results {
			if slices.Contains(phases, str(m, "phase")) {
				return str(m, "message")
			}
		}
		return ""
	}
	message := firstNonEmpty(str(obj, "status", "message"), verdict("Failed", "Error"), verdict("Inconclusive"))
	switch phase {
	case "Failed", "Error":
		out = append(out, alertSection(ToneUnhealthy, cond(phase == "Error", "Analysis could not run", "Analysis failed — the rollout will be aborted"),
			firstNonEmpty(message, "One or more metrics breached their failure condition.")))
	case "Inconclusive":
		out = append(out, alertSection(ToneDegraded, "Analysis was inconclusive — the rollout is paused for a human decision",
			firstNonEmpty(message, "No metric failed outright, but none met its success condition either.")))
	}
	labels := strMap(obj, "metadata", "labels")
	out = append(out,
		factSection("Status", toned("Phase", phase, argoRunTone(phase)), kv("Triggered as", labels["rollout-type"]), kv("Canary step", labels["step-index"]),
			kv("Started", bkWhen(str(obj, "status", "startedAt"), "", now)), kv("Completed", bkWhen(str(obj, "status", "completedAt"), "", now)),
			kv("Message", str(obj, "status", "message")),
			refFact("Rollout", "Rollout", argoRolloutGroup, str(obj, "metadata", "namespace"), bkOwner(obj, "Rollout"))),
		factSection("Measurement Tally", kv("Measurements", val(obj, "status", "runSummary", "count")), kv("Successful", val(obj, "status", "runSummary", "successful")),
			kv("Failed", val(obj, "status", "runSummary", "failed")), kv("Inconclusive", val(obj, "status", "runSummary", "inconclusive")),
			kv("Errored", val(obj, "status", "runSummary", "error"))))
	if len(results) > 0 {
		s := Section{Title: fmt.Sprintf("Metrics (%d)", len(results))}
		for _, m := range results {
			s.Cards = append(s.Cards, argoMetricCard(obj, m))
		}
		out = append(out, s)
	}
	return append(out, argoArgsSection(obj))
}

func argoNamed(items []map[string]any, name string) map[string]any {
	for _, x := range items {
		if str(x, "name") == name {
			return x
		}
	}
	return nil
}

func argoMetricCard(obj, m map[string]any) Card {
	phase := str(m, "phase")
	card := Card{Title: str(m, "name"), Badge: firstNonEmpty(phase, "Unknown") + cond(m["dryRun"] == true, " (dry-run)", ""), Tone: argoRunTone(phase)}
	def := argoNamed(list(obj, "spec", "metrics"), card.Title)
	var latest map[string]any
	if ms := list(m, "measurements"); len(ms) > 0 {
		latest = ms[len(ms)-1]
	}
	card.Fields = nonEmpty(kv("latest", str(latest, "value")), kv("success if", str(def, "successCondition")), kv("fail if", str(def, "failureCondition")))
	var tally []string
	if m["count"] != nil {
		tally = append(tally, val(m, "count")+" measured")
	}
	for _, x := range [][2]string{{"successful", "ok"}, {"failed", "failed"}, {"inconclusive", "inconclusive"}, {"error", "errored"}, {"consecutiveError", "consecutive errors"}} {
		if n := n64(m, x[0]); n != 0 {
			tally = append(tally, fmt.Sprintf("%d %s", n, x[1]))
		}
	}
	if def["failureLimit"] != nil {
		tally = append(tally, "failure limit "+val(def, "failureLimit"))
	}
	if len(tally) > 0 {
		card.Lines = append(card.Lines, strings.Join(tally, " · "))
	}
	if msg := str(m, "message"); msg != "" {
		card.Lines = append(card.Lines, msg)
	}
	if msg := str(latest, "message"); msg != "" && msg != str(m, "message") {
		card.Lines = append(card.Lines, msg)
	}
	return card
}

func argoArgsSection(obj map[string]any) Section {
	args := list(obj, "spec", "args")
	if len(args) == 0 {
		return Section{}
	}
	s := Section{Title: fmt.Sprintf("Arguments (%d)", len(args))}
	for _, arg := range args {
		s.Fields = append(s.Fields, kv(str(arg, "name"), firstNonEmpty(val(arg, "value"), cond(arg["valueFrom"] != nil, "from reference", "-"))))
	}
	return s
}

func argoAnalysisTemplateCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["metricCount"] = numCell(int64(bkLen(obj, "spec", "metrics")))
}

var argoProviders = []string{"prometheus", "web", "kubernetes", "job", "wavefront", "newRelic", "datadog", "cloudWatch", "graphite", "influxdb", "skywalking", "plugin"}

func argoProvider(metric map[string]any) (name string, details map[string]any) {
	provider := bkMap(metric, "provider")
	for _, key := range append(slices.Clone(argoProviders), slices.Sorted(maps.Keys(provider))...) {
		if key != "" && provider[key] != nil {
			return key, bkMap(provider, key)
		}
	}
	return "", nil
}

func argoProviderLabel(name string) string {
	switch name {
	case "":
		return ""
	case "newRelic":
		return "New Relic"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func argoAnalysisTemplateSections(obj map[string]any, _ time.Time) []Section {
	metrics := list(obj, "spec", "metrics")
	if len(metrics) == 0 && bkLen(obj, "spec", "args") == 0 {
		return []Section{{Note: "This template declares no metrics."}}
	}
	s := Section{Title: fmt.Sprintf("Metrics (%d)", len(metrics))}
	for _, m := range metrics {
		name, d := argoProvider(m)
		fields := []Field{
			kv("Interval", val(m, "interval")), kv("Count", val(m, "count")), kv("Initial Delay", val(m, "initialDelay")),
			kv("Success if", str(m, "successCondition")), kv("Fail if", str(m, "failureCondition")), kv("Failure Limit", val(m, "failureLimit")),
			kv("Inconclusive Limit", val(m, "inconclusiveLimit")), kv("Consecutive Error Limit", val(m, "consecutiveErrorLimit"))}
		switch name {
		case "prometheus", "graphite":
			fields = append(fields, kv("Address", str(d, "address")), kv("Query", str(d, "query")))
		case "datadog", "newRelic", "influxdb", "wavefront":
			fields = append(fields, kv("Query", str(d, "query")))
		case "web":
			fields = append(fields, kv("URL", str(d, "url")), kv("JSON Path", str(d, "jsonPath")), kv("Method", str(d, "method")))
		case "job":
			if cts := list(d, "spec", "template", "spec", "containers"); len(cts) > 0 {
				fields = append(fields, kv("Job Image", str(cts[0], "image")))
			}
		case "kubernetes":
			fields = append(fields, kv("Function", str(d, "function")))
		}
		s.Cards = append(s.Cards, Card{Title: str(m, "name"), Badge: argoProviderLabel(name), Fields: nonEmpty(fields...)})
	}
	return []Section{s, argoArgsSection(obj)}
}

func argoExperimentCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(argoAnalysisStatus(obj))
}

func argoExperimentSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	phase, tone := argoAnalysisStatus(obj)
	message := str(obj, "status", "message")
	switch phase {
	case "Failed", "Error":
		out = append(out, alertSection(ToneUnhealthy, cond(phase == "Error", "Experiment could not run", "Experiment failed"),
			firstNonEmpty(message, "One or more templates or analyses did not succeed.")))
	case "Inconclusive":
		out = append(out, alertSection(ToneDegraded, "Experiment inconclusive", firstNonEmpty(message, "An analysis matched neither its success nor failure condition.")))
	}
	out = append(out, factSection("Status", toned("Phase", phase, tone), kv("Duration", val(obj, "spec", "duration")), kv("Message", message),
		kv("Available At", bkWhen(str(obj, "status", "availableAt"), "", now)),
		refFact("Rollout", "Rollout", argoRolloutGroup, str(obj, "metadata", "namespace"), bkOwner(obj, "Rollout"))))

	if templates := list(obj, "spec", "templates"); len(templates) > 0 {
		s := Section{Title: fmt.Sprintf("Templates (%d)", len(templates))}
		for _, t := range templates {
			st := argoNamed(list(obj, "status", "templateStatuses"), str(t, "name"))
			ready := ""
			if st != nil {
				ready = fmt.Sprintf("%d/%d", n64(st, "readyReplicas"), bkOr(st, n64(t, "replicas"), "replicas"))
			}
			s.Cards = append(s.Cards, Card{Title: str(t, "name"), Badge: str(st, "status"), Tone: argoAnalysisTone(str(st, "status")), Fields: nonEmpty(
				kv("Replicas", val(t, "replicas")), kv("Weight", bkSuffixed(val(t, "weight"), "%")), kv("Ready", ready), kv("Pod Hash", str(st, "podTemplateHash")))})
		}
		out = append(out, s)
	}
	if analyses := list(obj, "spec", "analyses"); len(analyses) > 0 {
		g := &Grid{Columns: []string{"Name", "Phase", "Template", "Run"}, ToneCol: 1, Links: map[[2]int]Ref{}}
		for i, x := range analyses {
			run := argoNamed(list(obj, "status", "analysisRuns"), str(x, "name"))
			g.Rows = append(g.Rows, []string{str(x, "name"), str(run, "phase"), str(x, "templateName"), str(run, "analysisRun")})
			g.Tones = append(g.Tones, argoAnalysisTone(str(run, "phase")))
			if str(x, "templateName") != "" {
				g.Links[[2]int{i, 2}] = argoTemplateRef(obj, x)
			}
			if name := str(run, "analysisRun"); name != "" {
				g.Links[[2]int{i, 3}] = argoRunRef(obj, name)
			}
		}
		out = append(out, Section{Title: fmt.Sprintf("Analyses (%d)", len(analyses)), Grid: g})
	}
	return out
}
