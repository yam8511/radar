package nativeui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utiljson "k8s.io/apimachinery/pkg/util/json"
)

// bkSet is whether the object has a value there, zero and false included.
func bkSet(obj map[string]any, path ...string) bool { return dig(obj, path...) != nil }

func bkMap(obj map[string]any, path ...string) map[string]any {
	m, _ := dig(obj, path...).(map[string]any)
	return m
}

func bkLen(obj map[string]any, path ...string) int {
	l, _ := dig(obj, path...).([]any)
	return len(l)
}

// bkOr is the value there, or the default its controller applies.
func bkOr(obj map[string]any, def int64, path ...string) int64 {
	if n, ok := num(obj, path...); ok {
		return n
	}
	return def
}

func bkYesNo(yes bool) string { return cond(yes, "Yes", "No") }

func bkSuffixed(v, suffix string) string { return cond(v == "", "", v+suffix) }

// bkWhen is a timestamp with its age, or fallback without one.
func bkWhen(s, fallback string, now time.Time) string {
	if s == "" {
		return fallback
	}
	return whenText(s, now)
}

// bkOwner names the owner of a kind.
func bkOwner(obj map[string]any, kind string) string {
	for _, o := range list(obj, "metadata", "ownerReferences") {
		if str(o, "kind") == kind {
			return str(o, "name")
		}
	}
	return ""
}

// bkConditions are the conditions, newest first, for a kind whose types do
// not all mean that True is good. tone reads the ones it knows.
func bkConditions(conds []map[string]any, tone func(c map[string]any) (Tone, bool)) []Section {
	if len(conds) == 0 {
		return nil
	}
	conds = slices.SortedStableFunc(slices.Values(conds), func(a, b map[string]any) int {
		return cmp.Or(stamp(b, "lastTransitionTime").Compare(stamp(a, "lastTransitionTime")), strings.Compare(str(a, "type"), str(b, "type")))
	})
	g := &Grid{Columns: []string{"Type", "Status", "Reason", "Message"}, ToneCol: 1}
	for _, c := range conds {
		t, known := tone(c)
		if !known {
			t = conditionTone(str(c, "type"), str(c, "status"))
		}
		g.Rows = append(g.Rows, []string{str(c, "type"), str(c, "status"), str(c, "reason"), str(c, "message")})
		g.Tones = append(g.Tones, t)
	}
	return []Section{{Title: "Conditions", Grid: g}}
}

// bkSelector shows a label selector, with or without its matchLabels.
func bkSelector(title, empty string, sel map[string]any) Section {
	s := Section{Title: title}
	if sel["matchLabels"] == nil && sel["matchExpressions"] == nil {
		s.Tags = pairs(strMap(sel))
	} else {
		s.Tags = pairs(strMap(sel, "matchLabels"))
	}
	for _, e := range list(sel, "matchExpressions") {
		s.Tags = append(s.Tags, strings.TrimSpace(str(e, "key")+" "+str(e, "operator")+" "+strings.Join(texts(e, "values"), ", ")))
	}
	if len(s.Tags) == 0 {
		s.Note = empty
	}
	return s
}

func bkResources(r map[string]string) string {
	var out []string
	if v := r["cpu"]; v != "" {
		out = append(out, "CPU: "+v)
	}
	if v := r["memory"]; v != "" {
		out = append(out, "Mem: "+v)
	}
	for _, k := range slices.Sorted(maps.Keys(r)) {
		if k != "cpu" && k != "memory" {
			out = append(out, k+": "+r[k])
		}
	}
	return strings.Join(out, ", ")
}

func bkPodTemplate(title string, tmpl map[string]any) Section {
	s := Section{Title: title}
	if req, lim := strMap(tmpl, "spec", "resources", "requests"), strMap(tmpl, "spec", "resources", "limits"); len(req)+len(lim) > 0 {
		s.Cards = append(s.Cards, Card{Title: "Pod (aggregate)", Sub: "Shared by all containers",
			Fields: nonEmpty(kv("Requests", bkResources(req)), kv("Limits", bkResources(lim)))})
	}
	add := func(ct map[string]any, init bool) {
		card := Card{Title: str(ct, "name"), Badge: cond(init, "Init", ""), Fields: nonEmpty(kv("Image", str(ct, "image")))}
		if cmd := append(texts(ct, "command"), texts(ct, "args")...); init && len(cmd) > 0 {
			card.Code = "$ " + strings.Join(cmd, " ")
		}
		var ports []string
		for _, p := range list(ct, "ports") {
			ports = append(ports, bkSuffixed(str(p, "name"), ": ")+val(p, "containerPort")+"/"+firstNonEmpty(str(p, "protocol"), "TCP"))
		}
		effective := strMap(ct, "resources", "limits")
		maps.Copy(effective, strMap(ct, "resources", "requests"))
		card.Fields = append(card.Fields, nonEmpty(kv("Ports", strings.Join(ports, ", ")), kv("Resources", bkResources(effective)))...)
		s.Cards = append(s.Cards, card)
	}
	for _, ct := range list(tmpl, "spec", "initContainers") {
		add(ct, true)
	}
	for _, ct := range list(tmpl, "spec", "containers") {
		add(ct, false)
	}
	return s
}

// bkLookupFailure says why a lookup came back short: a denial is expected
// and reads calmly, a fault does not. what is the tail of the sentence.
func bkLookupFailure(err error, what string, incomplete bool) string {
	switch denied := statusCode(err) == http.StatusForbidden; {
	case err == nil:
		return ""
	case denied && incomplete:
		return "This may be incomplete: you don’t have permission to check " + what + "."
	case denied:
		return "You don’t have permission to check " + what + "."
	case incomplete:
		return fmt.Sprintf("This may be incomplete — could not check %s: %v", what, err)
	}
	return fmt.Sprintf("Could not check %s: %v", what, err)
}

// bkStrings are the values of a map as text, numbers and booleans included.
func bkStrings(m map[string]any) map[string]string {
	out := map[string]string{}
	for k := range m {
		out[k] = val(m, k)
	}
	return out
}

// bkControlledBy is whether owner, and not an earlier object of its name, is
// the controller of obj.
func bkControlledBy(obj, owner map[string]any, group, kind string) bool {
	uid := str(owner, "metadata", "uid")
	if uid == "" || str(obj, "metadata", "namespace") != str(owner, "metadata", "namespace") {
		return false
	}
	for _, o := range list(obj, "metadata", "ownerReferences") {
		g, _, _ := strings.Cut(str(o, "apiVersion"), "/")
		if o["controller"] == true && g == group && str(o, "kind") == kind && str(o, "name") == str(owner, "metadata", "name") && str(o, "uid") == uid {
			return true
		}
	}
	return false
}

// bkUnstructured is a copy of the object as the Kubernetes decoder makes it,
// whole numbers as int64: rules shared with the server read no other.
func bkUnstructured(obj map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{}}
	if b, err := json.Marshal(obj); err == nil {
		_ = utiljson.Unmarshal(b, &u.Object)
	}
	if u.Object == nil {
		u.Object = map[string]any{}
	}
	return u
}

// bkGeneric is the overview of a kind without one of its own, with a banner
// that says what its badge says.
func bkGeneric(obj map[string]any, tone Tone, title, text string) []Section {
	out := genericSections(obj)
	if len(out) > 0 && out[0].Alert != nil {
		out = out[1:]
	}
	return append([]Section{alertSection(tone, title, text)}, out...)
}

// bkCount is the number of entries there, or nothing without any.
func bkCount(n int) listCell {
	if n <= 0 {
		return plainCell("")
	}
	return numCell(int64(n))
}

// bkTrue is whether a condition of the type is True.
func bkTrue(obj map[string]any, types ...string) bool {
	return slices.ContainsFunc(types, func(t string) bool { return condition(obj, t) == "True" })
}

// bkResourceList sums up a resource list in a line.
func bkResourceList(r map[string]any) string {
	var parts []string
	rest := len(r)
	for _, k := range [][2]string{{"cpu", "CPU: "}, {"memory", "Mem: "}, {"nvidia.com/gpu", "GPU: "}} {
		if v := val(r, k[0]); v != "" {
			parts = append(parts, k[1]+v)
			rest--
		}
	}
	if rest > 0 {
		parts = append(parts, fmt.Sprintf("+%d more", rest))
	}
	return strings.Join(parts, ", ")
}

// bkNameList is the first three names and how many more there are.
func bkNameList(names []string) string {
	var distinct []string
	for _, n := range names {
		if n != "" && !slices.Contains(distinct, n) {
			distinct = append(distinct, n)
		}
	}
	if len(distinct) > 3 {
		return fmt.Sprintf("%s +%d", strings.Join(distinct[:3], ", "), len(distinct)-3)
	}
	return strings.Join(distinct, ", ")
}

// bkNumber is the number there, or nothing when it is not set.
func bkNumber(obj map[string]any, path ...string) listCell {
	if n, ok := num(obj, path...); ok {
		return numCell(n)
	}
	return plainCell("")
}
