package nativeui

import (
	"slices"
	"strings"
	"time"
)

const kserveStop = "serving.kserve.io/stop"

var kserveKinds = map[string]kindView{
	"serving.kserve.io/inferenceservices":      {status: kserveStatus, cells: kserveCells, sections: kserveSections, ownConditions: true},
	"serving.kserve.io/servingruntimes":        {status: kserveRuntimeStatus, cells: kserveRuntimeCells},
	"serving.kserve.io/clusterservingruntimes": {status: kserveRuntimeStatus, cells: kserveRuntimeCells},
	"serving.kserve.io/inferencegraphs":        {status: kserveReadyStatus, cells: kserveGraphCells},
	"serving.kserve.io/trainedmodels":          {status: kserveReadyStatus, cells: kserveTrainedCells},
	"serving.kserve.io/llminferenceservices":   {status: kserveLLMStatus, cells: kserveLLMCells},
}

// kserveStopRequested is whether the owner asked for the model to stop and
// KServe reports it did.
func kserveStopRequested(obj map[string]any) bool {
	return strings.EqualFold(strMap(obj, "metadata", "annotations")[kserveStop], "true") && bkTrue(obj, "Stopped")
}

// kserveFailure is a component that is not ready for a reason of its own, as
// after a resume that failed.
func kserveFailure(obj map[string]any) map[string]any {
	for _, typ := range []string{"Ready", "PredictorReady", "TransformerReady", "ExplainerReady", "CanaryPredictorReady"} {
		if c := conditionOf(obj, typ); str(c, "status") == "False" && str(c, "reason") != "Stopped" {
			return c
		}
	}
	return nil
}

func kserveStatus(obj map[string]any) (string, Tone) {
	switch str(obj, "status", "modelStatus", "transitionStatus") {
	case "BlockedByFailedLoad":
		return "Load failed", ToneUnhealthy
	case "InvalidSpec":
		return "Invalid spec", ToneUnhealthy
	}
	if kserveStopRequested(obj) {
		if c := kserveFailure(obj); c != nil {
			return firstNonEmpty(str(c, "reason"), str(c, "type")+" false"), ToneUnhealthy
		}
		return "Stopped", ToneNeutral
	}
	ready := conditionOf(obj, "Ready")
	switch {
	case ready == nil:
		return "Unknown", ToneNeutral
	case str(ready, "status") == "True":
		return "Ready", ToneHealthy
	}
	return firstNonEmpty(str(ready, "reason"), "NotReady"), ToneDegraded
}

func kserveCells(obj map[string]any, r *Row, _ time.Time) {
	model := bkMap(obj, "spec", "predictor", "model")
	r.cells[colStatus] = badgeCell(kserveStatus(obj))
	r.cells["url"] = plainCell(str(obj, "status", "url"))
	r.cells["modelFormat"] = plainCell(str(model, "modelFormat", "name"))
	r.cells["runtime"] = plainCell(str(model, "runtime"))
	r.cells["deploymentMode"] = plainCell(firstNonEmpty(strMap(obj, "metadata", "annotations")["serving.kserve.io/deploymentMode"], str(obj, "status", "deploymentMode")))
}

func kserveSections(obj map[string]any, _ time.Time) []Section {
	stopping := kserveStopRequested(obj)
	out := genericSections(obj)
	if stopping {
		text, tone := kserveStatus(obj)
		out = bkGeneric(obj, tone, text, cond(tone == ToneNeutral, "This model is stopped and isn't serving requests.", ""))
	}
	return append(out, bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		return ToneNeutral, str(c, "type") == "Stopped" || stopping && str(c, "status") == "False" && str(c, "reason") == "Stopped"
	})...)
}

func kserveRuntimeStatus(obj map[string]any) (string, Tone) {
	return cond(dig(obj, "spec", "disabled") == true, "Disabled", "Enabled"), ToneNeutral
}

func kserveRuntimeCells(obj map[string]any, r *Row, _ time.Time) {
	var formats []string
	for _, f := range list(obj, "spec", "supportedModelFormats") {
		formats = append(formats, str(f, "name"))
	}
	r.cells[colStatus] = badgeCell(kserveRuntimeStatus(obj))
	r.cells["modelFormats"] = plainCell(bkNameList(formats))
	r.cells["image"] = plainCell("")
	if containers := list(obj, "spec", "containers"); len(containers) > 0 {
		r.cells["image"] = plainCell(str(containers[0], "image"))
	}
}

func kserveReadyStatus(obj map[string]any) (string, Tone) {
	ready := conditionOf(obj, "Ready")
	switch str(ready, "status") {
	case "True":
		return "Ready", ToneHealthy
	case "False":
		return firstNonEmpty(str(ready, "reason"), "NotReady"), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func kserveGraphCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kserveReadyStatus(obj))
	r.cells["nodes"] = bkCount(len(bkMap(obj, "spec", "nodes")))
}

// kserveShort keeps both ends of a long URI.
func kserveShort(uri string) string {
	const limit = 44
	r := []rune(uri)
	if len(r) <= limit {
		return uri
	}
	keep := (limit - 1) / 2
	return string(r[:keep]) + "…" + string(r[len(r)-keep:])
}

func kserveTrainedCells(obj map[string]any, r *Row, _ time.Time) {
	uri := str(obj, "spec", "model", "storageUri")
	r.cells[colStatus] = badgeCell(kserveReadyStatus(obj))
	r.cells["framework"] = plainCell(str(obj, "spec", "model", "framework"))
	r.cells["storageUri"] = plainCell(kserveShort(uri)).tipped(uri)
	r.cells["inferenceService"] = plainCell(str(obj, "spec", "inferenceService"))
}

func kserveLLMStatus(obj map[string]any) (string, Tone) {
	if text, tone := kserveReadyStatus(obj); text != "Unknown" {
		return text, tone
	}
	conds := list(obj, "status", "conditions")
	for _, c := range conds {
		if str(c, "status") == "False" {
			return firstNonEmpty(str(c, "reason"), str(c, "type"), "NotReady"), ToneDegraded
		}
	}
	if len(conds) > 0 && !slices.ContainsFunc(conds, func(c map[string]any) bool { return str(c, "status") != "True" }) {
		return "Ready", ToneHealthy
	}
	return "Unknown", ToneNeutral
}

func kserveLLMCells(obj map[string]any, r *Row, _ time.Time) {
	uri := str(obj, "spec", "model", "uri")
	r.cells[colStatus] = badgeCell(kserveLLMStatus(obj))
	r.cells["model"] = plainCell(firstNonEmpty(str(obj, "spec", "model", "name"), kserveShort(uri))).tipped(uri)
	r.cells["replicas"] = bkNumber(obj, "spec", "replicas")
}
