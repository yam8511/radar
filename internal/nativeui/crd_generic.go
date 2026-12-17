package nativeui

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode"
)

// genericSections reads a resource nobody wrote an overview for: the plain
// values of its status and spec, then the nested ones to unfold.
func genericSections(obj map[string]any) []Section {
	var out []Section
	if s := genericStatus(obj); s.badge && s.tone != ToneNeutral {
		out = append(out, alertSection(s.tone, s.text, s.tip))
	}
	status, _ := obj["status"].(map[string]any)
	spec, _ := obj["spec"].(map[string]any)
	out = append(out,
		Section{Title: "Status", Fields: plainFields(status, "phase", "state", "ready", "available", "replicas", "currentReplicas",
			"readyReplicas", "availableReplicas", "updatedReplicas", "observedGeneration", "message", "reason")},
		Section{Title: "Status Details", Nested: nestedValues(status)},
		Section{Title: "Specification", Fields: plainFields(spec, "replicas", "selector", "schedule", "suspend", "concurrencyPolicy",
			"parallelism", "completions", "backoffLimit", "image", "command", "args", "ports", "resources")},
		Section{Title: "Specification Details", Nested: nestedValues(spec)})
	for _, s := range out {
		if !s.empty() && s.Alert == nil {
			return out
		}
	}
	return append(out, Section{Title: "Custom Resource", Note: "This resource type doesn't have a dedicated view. Use the YAML tab to see the full resource definition."})
}

// isNested is whether a value holds objects, rather than text and numbers.
func isNested(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		return true
	case []any:
		return slices.ContainsFunc(t, func(x any) bool {
			switch x.(type) {
			case map[string]any, []any:
				return true
			}
			return false
		})
	}
	return false
}

func plainFields(obj map[string]any, first ...string) []Field {
	keys := slices.DeleteFunc(slices.Sorted(maps.Keys(obj)), func(k string) bool {
		return k == "conditions" || isNested(obj[k]) || slices.Contains(first, k)
	})
	var out []Field
	for _, k := range append(slices.Clone(first), keys...) {
		if v, ok := obj[k]; ok && !isNested(v) {
			out = append(out, Field{Label: fieldName(k), Value: plainValue(v)})
		}
	}
	return out
}

func nestedValues(obj map[string]any) []Nested {
	var out []Nested
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if k != "conditions" && isNested(obj[k]) {
			out = append(out, Nested{Name: fieldName(k), Value: obj[k]})
		}
	}
	return out
}

func plainValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "-"
	case bool:
		return cond(t, "Yes", "No")
	case string:
		return firstNonEmpty(t, "-")
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, jsonText(x))
		}
		return firstNonEmpty(strings.Join(out, ", "), "-")
	case map[string]any:
		b, _ := json.Marshal(t)
		return string(b)
	}
	return jsonText(v)
}

// fieldName is a JSON key as words: "podCIDRBlock" reads "Pod CIDR Block".
func fieldName(key string) string {
	r := []rune(key)
	var b strings.Builder
	for i, ch := range r {
		if i > 0 && unicode.IsUpper(ch) && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) || (i+1 < len(r) && unicode.IsLower(r[i+1]) && unicode.IsUpper(r[i-1]))) {
			b.WriteByte(' ')
		}
		if i == 0 {
			ch = unicode.ToUpper(ch)
		}
		b.WriteRune(ch)
	}
	return b.String()
}
