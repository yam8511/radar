package nativeui

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Ref is a reference the server resolved to another object.
type Ref struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Group     string `json:"group"`
	// State is set when only the name is known: "denied" or unverified.
	State string `json:"state"`
}

type RefGroup struct {
	Title string
	Refs  []Ref
}

// relationTitles names the relationship families, in the order the pane
// shows them. Families the server adds later still show, by their JSON name,
// after these.
var relationTitles = []struct{ key, title string }{
	{"owner", "Owner"},
	{"deployment", "Deployment"},
	{"managers", "Managed by"},
	{"managedBy", "Managed by"},
	{"children", "Children"},
	{"manages", "Manages"},
	{"pods", "Pods"},
	{"services", "Services"},
	{"ingresses", "Ingresses"},
	{"gateways", "Gateways"},
	{"routes", "Routes"},
	{"routedFrom", "Routed from"},
	{"backends", "Backends"},
	{"configRefs", "Configuration"},
	{"consumers", "Used by"},
	{"storageRefs", "Storage"},
	{"serviceAccount", "Service account"},
	{"node", "Node"},
	{"scalers", "Scalers"},
	{"scaleTarget", "Scale target"},
	{"pdbs", "Disruption budgets"},
	{"networkPolicies", "Network policies"},
	{"protects", "Protects"},
	{"dependencies", "Dependencies"},
	{"dependents", "Dependents"},
	{"references", "References"},
	{"referencedBy", "Referenced by"},
	{"monitors", "Monitors"},
	{"monitorTargets", "Monitor targets"},
	{"olderRevisions", "Older revisions"},
}

// RelatedGroups decodes the families that hold references. "owners" repeats
// "owner" and is folded into it.
func RelatedGroups(rels map[string]json.RawMessage) []RefGroup {
	decoded := map[string][]Ref{}
	for key, raw := range rels {
		if refs := decodeRefs(raw); len(refs) > 0 {
			decoded[key] = refs
		}
	}
	if owners, ok := decoded["owners"]; ok {
		decoded["owner"] = mergeRefs(decoded["owner"], owners)
		delete(decoded, "owners")
	}
	var out []RefGroup
	used := map[string]bool{}
	byTitle := map[string]int{}
	add := func(title string, refs []Ref) {
		if i, ok := byTitle[title]; ok {
			out[i].Refs = mergeRefs(out[i].Refs, refs)
			return
		}
		byTitle[title] = len(out)
		out = append(out, RefGroup{Title: title, Refs: refs})
	}
	for _, rt := range relationTitles {
		if refs, ok := decoded[rt.key]; ok {
			add(rt.title, refs)
			used[rt.key] = true
		}
	}
	var rest []string
	for key := range decoded {
		if !used[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		add(key, decoded[key])
	}
	return out
}

// decodeRefs reads a family that is one reference or a list of them, and
// leaves out anything else (coverage objects, domains).
func decodeRefs(raw json.RawMessage) []Ref {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 {
		return nil
	}
	var refs []Ref
	switch raw[0] {
	case '[':
		if json.Unmarshal(raw, &refs) != nil {
			return nil
		}
	case '{':
		var r Ref
		if json.Unmarshal(raw, &r) != nil {
			return nil
		}
		refs = []Ref{r}
	default:
		return nil
	}
	out := refs[:0]
	for _, r := range refs {
		if r.Kind != "" && r.Name != "" {
			out = append(out, r)
		}
	}
	return out
}

func mergeRefs(a, b []Ref) []Ref {
	seen := map[Ref]bool{}
	out := make([]Ref, 0, len(a)+len(b))
	for _, r := range append(a, b...) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// EventRow is a core Event about one object.
type EventRow struct {
	Type    string
	Reason  string
	Message string
	Count   int64
	Last    time.Time
}

// EventsFor keeps the events about one object, newest first. The UID decides
// when both sides have one, so an object recreated under the same name does
// not inherit its predecessor's events.
func EventsFor(events []map[string]any, kind, namespace, name, uid string) []EventRow {
	var out []EventRow
	for _, e := range events {
		if str(e, "involvedObject", "kind") != kind || str(e, "involvedObject", "name") != name {
			continue
		}
		if ns := str(e, "involvedObject", "namespace"); namespace != "" && ns != "" && ns != namespace {
			continue
		}
		if euid := str(e, "involvedObject", "uid"); uid != "" && euid != "" && euid != uid {
			continue
		}
		row := EventRow{Type: str(e, "type"), Reason: str(e, "reason"), Message: str(e, "message")}
		row.Count, _ = num(e, "count")
		if row.Count == 0 {
			row.Count, _ = num(e, "series", "count")
		}
		if row.Count == 0 {
			row.Count = 1
		}
		for _, p := range [][]string{{"lastTimestamp"}, {"series", "lastObservedTime"}, {"eventTime"}, {"firstTimestamp"}, {"metadata", "creationTimestamp"}} {
			if ts := str(e, p...); ts != "" {
				if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
					row.Last = t
					break
				}
			}
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	return out
}
