package nativeui

import (
	"slices"
	"strings"
	"time"
)

var inferenceKinds = map[string]kindView{
	"inference.networking.k8s.io/inferencepools":        {status: inferencePoolStatus, cells: inferencePoolCells},
	"inference.networking.x-k8s.io/inferencepools":      {status: inferencePoolStatus, cells: inferencePoolCells},
	"inference.networking.x-k8s.io/inferenceobjectives": {status: inferenceObjectiveStatus, cells: inferenceObjectiveCells},
	"llm-d.ai/inferenceobjectives":                      {status: inferenceObjectiveStatus, cells: inferenceObjectiveCells},
}

// inferencePoolStatus leaves out the placeholder parent a pool has before any
// Gateway route refers to it.
func inferencePoolStatus(obj map[string]any) (string, Tone) {
	parents := list(obj, "status", "parents")
	if _, ok := dig(obj, "status", "parents").([]any); !ok {
		parents = list(obj, "status", "parent")
	}
	referenced := false
	var conds []map[string]any
	for _, p := range parents {
		if ref := netMap(p, "parentRef"); str(ref, "name") != "" && !(str(ref, "kind") == "Status" && str(ref, "name") == "default") {
			referenced = true
			conds = append(conds, list(p, "conditions")...)
		}
	}
	if !referenced {
		return "Not referenced", ToneNeutral
	}
	var refused map[string]any
	accepted, good := 0, 0
	for _, c := range conds {
		status := str(c, "status")
		switch str(c, "type") {
		case "ResolvedRefs":
			if status == "False" {
				return firstNonEmpty(str(c, "reason"), "RefsNotResolved"), ToneDegraded
			}
		case "Accepted":
			accepted++
			if status == "True" {
				good++
			} else if status == "False" && refused == nil {
				refused = c
			}
		}
	}
	switch {
	case accepted > 0 && good == accepted:
		return "Accepted", ToneHealthy
	case good > 0:
		return "Partially accepted", ToneDegraded
	case refused != nil:
		return firstNonEmpty(str(refused, "reason"), "NotAccepted"), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func inferencePoolCells(obj map[string]any, r *Row, _ time.Time) {
	labels := netMap(obj, "spec", "selector", "matchLabels")
	if labels == nil {
		labels = netMap(obj, "spec", "selector")
	}
	var sel, ports []string
	for k, v := range labels {
		switch v.(type) {
		case string, float64, int64, int:
			sel = append(sel, k+"="+jsonText(v))
		}
	}
	slices.Sort(sel)
	if _, ok := dig(obj, "spec", "targetPorts").([]any); ok {
		for _, p := range list(obj, "spec", "targetPorts") {
			ports = append(ports, val(p, "number"))
		}
	} else {
		ports = []string{val(obj, "spec", "targetPortNumber")}
	}
	ext := netMap(obj, "spec", "endpointPickerRef")
	if ext == nil {
		ext = netMap(obj, "spec", "extensionRef")
	}
	r.cells[colStatus] = badgeCell(inferencePoolStatus(obj))
	r.cells["selector"] = plainCell(netMore(sel, 2)).tipped(strings.Join(sel, ", "))
	r.cells["targetPorts"] = plainCell(strings.Join(netUnique(ports), ", "))
	r.cells["extensionRef"] = plainCell(str(ext, "name"))
}

func inferenceObjectiveStatus(obj map[string]any) (string, Tone) {
	c := conditionOf(obj, "Accepted")
	if c == nil {
		c = conditionOf(obj, "Ready")
	}
	switch str(c, "status") {
	case "True":
		return "Accepted", ToneHealthy
	case "False":
		return firstNonEmpty(str(c, "reason"), "NotAccepted"), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func inferenceObjectiveCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(inferenceObjectiveStatus(obj))
	r.cells["poolRef"] = plainCell(str(obj, "spec", "poolRef", "name"))
	r.cells["priority"] = numCell(n64(obj, "spec", "priority"))
}
