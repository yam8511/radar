package nativeui

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// What the networking families share.

func netNS(obj map[string]any) string { return str(obj, "metadata", "namespace") }

func netMap(obj map[string]any, path ...string) map[string]any {
	m, _ := dig(obj, path...).(map[string]any)
	return m
}

func netLen(obj map[string]any, path ...string) int {
	l, _ := dig(obj, path...).([]any)
	return len(l)
}

func netCond(conds []map[string]any, typ string) map[string]any {
	for _, c := range conds {
		if str(c, "type") == typ {
			return c
		}
	}
	return nil
}

// netConditions is the conditions table of a list kept somewhere else than in
// status.conditions.
func netConditions(conds []map[string]any) []Section {
	raw := make([]any, 0, len(conds))
	for _, c := range conds {
		raw = append(raw, c)
	}
	if s := conditionsSection(map[string]any{"status": map[string]any{"conditions": raw}}); s != nil {
		return []Section{*s}
	}
	return nil
}

// netTrueFalse is a condition as a True/False/Unknown badge.
func netTrueFalse(label, status string) Field {
	switch status {
	case "True":
		return toned(label, "True", ToneHealthy)
	case "False":
		return toned(label, "False", ToneUnhealthy)
	}
	return toned(label, "Unknown", ToneNeutral)
}

// netCards is a titled list that says so when it is empty.
func netCards(title string, cards []Card, empty string) Section {
	return Section{Title: title, Cards: cards, Note: cond(len(cards) == 0, empty, "")}
}

// netSelector reads a selector written either as labels alone or as a
// Kubernetes LabelSelector.
func netSelector(sel map[string]any) string {
	_, labels := sel["matchLabels"]
	_, exprs := sel["matchExpressions"]
	if labels || exprs {
		return selectorText(sel)
	}
	return strings.Join(pairs(strMap(sel)), ", ")
}

// netMore is the first n names and how many more there are.
func netMore(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(names[:n], ", "), len(names)-n)
}

// netShares are each weight's percentage of them all, "" where the weights say
// nothing: a single target, or none set.
func netShares(items []map[string]any) []string {
	out := make([]string, len(items))
	total, set := 0.0, false
	weight := func(m map[string]any) float64 {
		if w, ok := num(m, "weight"); ok {
			return float64(w)
		}
		return 1
	}
	for _, m := range items {
		total += weight(m)
		set = set || m["weight"] != nil
	}
	if len(items) < 2 || !set || total <= 0 {
		return out
	}
	for i, m := range items {
		out[i] = fmt.Sprintf("%.0f%%", math.Round(weight(m)/total*100))
	}
	return out
}

func netJoin(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

// netUnique keeps the first of equal names.
func netUnique(names []string) []string {
	var out []string
	for _, n := range names {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func netYesNo(v any) string { return cond(v == true, "Yes", "No") }
