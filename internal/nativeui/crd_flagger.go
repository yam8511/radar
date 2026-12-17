package nativeui

import (
	"fmt"
	"strings"
	"time"
)

var flaggerKinds = map[string]kindView{
	"flagger.app/canaries":        {status: flaggerStatus, cells: flaggerCells, sections: flaggerSections, ownConditions: true},
	"flagger.app/metrictemplates": {status: flaggerTemplateStatus, cells: flaggerTemplateCells, sections: flaggerTemplateSections, ownConditions: true},
}

func flaggerStatus(obj map[string]any) (string, Tone) {
	suspended := dig(obj, "spec", "suspend") == true
	switch phase := str(obj, "status", "phase"); {
	case phase == "Failed":
		return phase, ToneUnhealthy
	case phase == "" && suspended:
		return "Suspend requested", ToneNeutral
	case phase == "Succeeded" && !suspended:
		return phase, ToneHealthy
	default:
		return firstNonEmpty(phase, "Not reported"), ToneNeutral
	}
}

// flaggerAnalysis prefers spec.analysis as the controller does, which still
// takes the older spec.canaryAnalysis.
func flaggerAnalysis(obj map[string]any) map[string]any {
	if a := bkMap(obj, "spec", "analysis"); a != nil {
		return a
	}
	return bkMap(obj, "spec", "canaryAnalysis")
}

func flaggerStrategy(obj map[string]any) string {
	a := flaggerAnalysis(obj)
	mirrored := cond(a["mirror"] == true, " with mirroring", "")
	switch {
	case n64(a, "iterations") <= 0:
		return "Canary" + mirrored
	case bkLen(a, "match") > 0:
		return "A/B testing"
	}
	return "Blue/green" + mirrored
}

func flaggerWeight(obj map[string]any) string {
	return firstNonEmpty(bkSuffixed(val(obj, "status", "canaryWeight"), "%"), "Not reported")
}

func flaggerCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(flaggerStatus(obj))
	r.cells["strategy"] = plainCell(flaggerStrategy(obj))
	r.cells["target"] = plainCell(cond(str(obj, "spec", "targetRef", "name") != "", str(obj, "spec", "targetRef", "kind")+"/"+str(obj, "spec", "targetRef", "name"), ""))
	r.cells["canaryWeight"] = plainCell(cond(n64(flaggerAnalysis(obj), "iterations") > 0, "Not weighted", flaggerWeight(obj)))
	r.cells["suspended"] = plainCell(bkYesNo(dig(obj, "spec", "suspend") == true))
}

// flaggerTarget links to what is released. The controller picks its client by
// the target's kind and ignores its apiVersion, but for Knative.
func flaggerTarget(obj map[string]any) Field {
	ref := bkMap(obj, "spec", "targetRef")
	group, kind := "", str(ref, "kind")
	switch kind {
	case "Deployment", "DaemonSet":
		group = "apps"
	case "Service":
		group = cond(str(ref, "apiVersion") == "serving.knative.dev/v1", "serving.knative.dev", "")
	default:
		return kv("Canary target", str(ref, "name"))
	}
	return refFact("Canary target", kind, group, str(obj, "metadata", "namespace"), str(ref, "name"))
}

func flaggerScaler(obj map[string]any) Field {
	ref := bkMap(obj, "spec", "autoscalerRef")
	groups := map[string]string{"HorizontalPodAutoscaler": "autoscaling", "ScaledObject": "keda.sh"}
	group, ok := groups[str(ref, "kind")]
	if !ok {
		return kv("Canary autoscaler", str(ref, "name"))
	}
	return refFact("Canary autoscaler", str(ref, "kind"), group, str(obj, "metadata", "namespace"), str(ref, "name"))
}

func flaggerSections(obj map[string]any, _ time.Time) []Section {
	text, tone := flaggerStatus(obj)
	phase := str(obj, "status", "phase")
	a := flaggerAnalysis(obj)
	weighted := n64(a, "iterations") <= 0
	suspended := dig(obj, "spec", "suspend") == true
	s := factSection("Canary Rollout", toned("Rollout state", text, tone), kv("Recorded phase", phase), kv("Suspend requested", bkYesNo(suspended)),
		kv("Strategy", flaggerStrategy(obj)), flaggerTarget(obj), flaggerScaler(obj), kv("Reported canary weight", cond(weighted, flaggerWeight(obj), "")),
		kv("Reported failed checks", firstNonEmpty(val(obj, "status", "failedChecks"), "Not reported")))
	s.Lines = []string{"Phase and counters describe Flagger’s last reported rollout, not a live traffic measurement or proof that the latest configuration was reconciled."}
	switch str(obj, "spec", "targetRef", "kind") {
	case "Deployment":
		s.Lines = append(s.Lines, "Flagger normally scales the canary target to zero between analyses. The primary Deployment continues serving; find observed primary resources in Related Resources.")
	case "DaemonSet":
		s.Lines = append(s.Lines, "Flagger parks the canary DaemonSet with a node selector between analyses. Inspect the primary DaemonSet in Related Resources.")
	}
	out := []Section{s}
	if phase == "Failed" {
		out = append(out, issueAlert(ToneDegraded, "Canary rollout failed", "Inspect this Canary’s events for failed metric checks or webhooks; the primary may still be serving the previous version."))
	}

	threshold := "1 (default)"
	if n := n64(a, "threshold"); n > 0 {
		threshold = fmt.Sprint(n)
	}
	skipped := dig(obj, "spec", "skipAnalysis") == true || !bkSet(obj, "spec", "analysis") && !bkSet(obj, "spec", "canaryAnalysis")
	fields := []Field{kv("Interval", firstNonEmpty(str(a, "interval"), "1m (default)")), kv("Failure threshold", threshold), kv("Skip analysis", bkYesNo(skipped))}
	if weighted {
		steps, _ := a["stepWeights"].([]any)
		var weights []string
		for i := range steps {
			weights = append(weights, val(map[string]any{"w": steps[i]}, "w")+"%")
		}
		fields = append(fields, kv("Step weight", firstNonEmpty(strings.Join(weights, ", "), bkSuffixed(val(a, "stepWeight"), "%"), "Not specified")),
			kv("Maximum weight", firstNonEmpty(bkSuffixed(val(a, "maxWeight"), "%"), "Not specified")))
	} else {
		fields = append(fields, kv("Configured iterations", val(a, "iterations")), kv("Reported iteration", firstNonEmpty(val(obj, "status", "iterations"), "Not reported")))
	}
	out = append(out, factSection("Analysis", fields...))

	if metrics := list(a, "metrics"); len(metrics) > 0 {
		ms := Section{Title: fmt.Sprintf("Analysis Metrics (%d)", len(metrics))}
		for _, m := range metrics {
			ms.Cards = append(ms.Cards, flaggerMetric(obj, m))
		}
		out = append(out, ms)
	}
	if hooks := list(a, "webhooks"); len(hooks) > 0 {
		hs := Section{Title: fmt.Sprintf("Analysis Hooks (%d)", len(hooks))}
		for _, h := range hooks {
			hs.Fields = append(hs.Fields, kv(str(h, "name"), firstNonEmpty(str(h, "type"), "rollout")))
		}
		if !suspended && (phase == "Waiting" || phase == "WaitingPromotion") {
			hs.Note = "Flagger is waiting for a confirmation hook. Inspect the confirm-rollout or confirm-promotion hook and this Canary’s events."
		}
		out = append(out, hs)
	}
	return append(out, bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		switch {
		case str(c, "type") != "Promoted":
			return ToneNeutral, true
		case phase == "Failed":
			return ToneUnhealthy, true
		}
		return cond(str(c, "status") == "True", ToneHealthy, ToneNeutral), true
	})...)
}

func flaggerMetric(obj, m map[string]any) Card {
	name, query := str(m, "name"), str(m, "query")
	// Flagger reads only the template's name and namespace, whatever kind the
	// reference claims.
	source := refFact("Source", "MetricTemplate", "flagger.app", firstNonEmpty(str(m, "templateRef", "namespace"), str(obj, "metadata", "namespace")), str(m, "templateRef", "name"))
	templated := source.Value != ""
	switch {
	case templated:
	case query != "":
		source.Value = "Inline query"
	case name == "request-success-rate" || name == "request-duration":
		source.Value = "Built-in provider metric"
	default:
		source.Value = "No query or template declared"
	}
	return Card{Title: name, Code: cond(templated, "", query), Fields: nonEmpty(source, kv("Query interval", firstNonEmpty(str(m, "interval"), "1m (default)")),
		kv("Minimum", val(m, "thresholdRange", "min")), kv("Maximum", val(m, "thresholdRange", "max")),
		kv("Threshold (deprecated)", cond(m["thresholdRange"] == nil, val(m, "threshold"), "")))}
}

func flaggerTemplateStatus(map[string]any) (string, Tone) { return "Configured", ToneNeutral }

func flaggerTemplateCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(flaggerTemplateStatus(obj))
	r.cells["provider"] = plainCell(str(obj, "spec", "provider", "type"))
	r.cells["address"] = plainCell(str(obj, "spec", "provider", "address"))
}

func flaggerTemplateSections(obj map[string]any, _ time.Time) []Section {
	p := bkMap(obj, "spec", "provider")
	s := factSection("Metric Provider", kv("Type", str(p, "type")), kv("Address", str(p, "address")), kv("Region", str(p, "region")),
		kv("TLS certificate verification", cond(p["insecureSkipVerify"] == true, "Disabled", "Enabled")),
		refFact("Credentials Secret", "Secret", "", str(obj, "metadata", "namespace"), str(p, "secretRef", "name")))
	s.Lines = []string{"Declared provider and query configuration. This view does not execute the query or verify provider connectivity."}
	query := str(obj, "spec", "query")
	return append([]Section{s, {Title: "Query Template", Code: query, Note: cond(query == "", "No query is declared.", "")}},
		bkConditions(list(obj, "status", "conditions"), func(map[string]any) (Tone, bool) { return ToneNeutral, true })...)
}
