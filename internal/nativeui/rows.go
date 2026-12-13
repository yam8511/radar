package nativeui

import (
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

// Row is one object of a list, flattened for the table.
type Row struct {
	UID       string
	Name      string
	Namespace string
	Status    string
	Tone      Tone
	Created   time.Time
	Extra     []string // printer-column values, in ResourceList.Columns order
}

// Tone is the health a row's status reads as.
type Tone int

const (
	ToneNeutral Tone = iota
	ToneHealthy
	ToneDegraded
	ToneUnhealthy
)

func str(m map[string]any, path ...string) string {
	v := dig(m, path...)
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

func num(m map[string]any, path ...string) (int64, bool) {
	switch t := dig(m, path...).(type) {
	case float64:
		return int64(t), true
	case int64:
		return t, true
	case int:
		return int64(t), true
	}
	return 0, false
}

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

// BuildRows flattens a list's items, keeping printer-column cells when the
// server sent them.
func BuildRows(list ResourceList) []Row {
	visible := visibleColumns(list.Columns)
	rows := make([]Row, 0, len(list.Items))
	for _, it := range list.Items {
		r := Row{
			UID:       str(it, "metadata", "uid"),
			Name:      str(it, "metadata", "name"),
			Namespace: str(it, "metadata", "namespace"),
		}
		if ts := str(it, "metadata", "creationTimestamp"); ts != "" {
			r.Created, _ = time.Parse(time.RFC3339, ts)
		}
		r.Status, r.Tone = statusOf(it, kindForList(list.Kind))
		if cells, ok := list.Cells[r.UID]; ok {
			for _, i := range visible {
				if i < len(cells) && cells[i] != nil {
					r.Extra = append(r.Extra, fmt.Sprint(cells[i]))
				} else {
					r.Extra = append(r.Extra, "")
				}
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// visibleColumns are the printer columns kubectl shows without -o wide, minus
// the ones the table already has.
func visibleColumns(cols []PrinterColumn) []int {
	var out []int
	for i, c := range cols {
		if c.Priority > 0 {
			continue
		}
		switch strings.ToLower(c.Name) {
		case "name", "namespace", "age":
			continue
		}
		out = append(out, i)
	}
	return out
}

func VisibleColumnNames(cols []PrinterColumn) []string {
	idx := visibleColumns(cols)
	out := make([]string, len(idx))
	for i, j := range idx {
		out[i] = cols[j].Name
	}
	return out
}

// statusOf reads an object's health. Objects from the typed informer caches
// carry no kind, so the list's kind stands in when the object has none.
func statusOf(obj map[string]any, listKind string) (string, Tone) {
	kind := str(obj, "kind")
	if kind == "" {
		kind = listKind
	}
	switch kind {
	case "Pod":
		phase := str(obj, "status", "phase")
		if reason := waitingReason(obj); reason != "" {
			return reason, ToneUnhealthy
		}
		switch phase {
		case "Running":
			return phase, ToneHealthy
		case "Succeeded":
			return "Completed", ToneNeutral
		case "Pending":
			return phase, ToneDegraded
		case "Failed":
			return phase, ToneUnhealthy
		}
		return phase, ToneNeutral
	case "Deployment", "StatefulSet", "ReplicaSet":
		want, _ := num(obj, "spec", "replicas")
		ready, _ := num(obj, "status", "readyReplicas")
		return readyTone(ready, want)
	case "DaemonSet":
		want, _ := num(obj, "status", "desiredNumberScheduled")
		ready, _ := num(obj, "status", "numberReady")
		return readyTone(ready, want)
	case "Node":
		if cond := condition(obj, "Ready"); cond == "True" {
			if b, _ := dig(obj, "spec", "unschedulable").(bool); b {
				return "Ready,SchedulingDisabled", ToneDegraded
			}
			return "Ready", ToneHealthy
		} else if cond != "" {
			return "NotReady", ToneUnhealthy
		}
	case "PersistentVolumeClaim", "PersistentVolume", "Namespace":
		phase := str(obj, "status", "phase")
		switch phase {
		case "Bound", "Active":
			return phase, ToneHealthy
		case "Pending", "Released", "Terminating":
			return phase, ToneDegraded
		case "Lost", "Failed":
			return phase, ToneUnhealthy
		}
		return phase, ToneNeutral
	case "Event":
		if str(obj, "type") == "Warning" {
			return str(obj, "reason"), ToneDegraded
		}
		return str(obj, "reason"), ToneNeutral
	case "Job":
		if condition(obj, "Failed") == "True" {
			return "Failed", ToneUnhealthy
		}
		if condition(obj, "Complete") == "True" {
			return "Complete", ToneHealthy
		}
		return "Running", ToneDegraded
	}
	if c := condition(obj, "Ready"); c == "True" {
		return "Ready", ToneHealthy
	} else if c == "False" {
		return "NotReady", ToneUnhealthy
	}
	return "", ToneNeutral
}

func readyTone(ready, want int64) (string, Tone) {
	s := fmt.Sprintf("%d/%d", ready, want)
	switch {
	case want == 0:
		return s, ToneNeutral
	case ready >= want:
		return s, ToneHealthy
	case ready == 0:
		return s, ToneUnhealthy
	default:
		return s, ToneDegraded
	}
}

func condition(obj map[string]any, typ string) string {
	conds, _ := dig(obj, "status", "conditions").([]any)
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if str(m, "type") == typ {
			return str(m, "status")
		}
	}
	return ""
}

func waitingReason(obj map[string]any) string {
	statuses, _ := dig(obj, "status", "containerStatuses").([]any)
	for _, s := range statuses {
		m, _ := s.(map[string]any)
		if r := str(m, "state", "waiting", "reason"); r != "" && r != "ContainerCreating" {
			return r
		}
	}
	return ""
}

// FilterRows keeps the rows whose name or namespace contains every word of q.
func FilterRows(rows []Row, q string) []Row {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return rows
	}
	out := rows[:0:0]
	for _, r := range rows {
		hay := strings.ToLower(r.Namespace + "/" + r.Name + " " + r.Status)
		match := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				match = false
				break
			}
		}
		if match {
			out = append(out, r)
		}
	}
	return out
}

// SortRows sorts by a column title; ties fall back to namespace then name so
// the order never shifts between refreshes.
func SortRows(rows []Row, column string, desc bool, extraCols []string) {
	extra := -1
	for i, n := range extraCols {
		if n == column {
			extra = i
		}
	}
	key := func(r Row) string {
		switch column {
		case "Namespace":
			return r.Namespace
		case "Status":
			return r.Status
		case "Age":
			// Newer first when ascending reads as "youngest age first".
			return fmt.Sprintf("%020d", -r.Created.Unix())
		}
		if extra >= 0 && extra < len(r.Extra) {
			return r.Extra[extra]
		}
		return r.Name
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := key(rows[i]), key(rows[j])
		if a != b {
			if desc {
				return a > b
			}
			return a < b
		}
		if rows[i].Namespace != rows[j].Namespace {
			return rows[i].Namespace < rows[j].Namespace
		}
		return rows[i].Name < rows[j].Name
	})
}

// Age prints a duration the way kubectl does: 45s, 12m, 5h, 3d.
func Age(created, now time.Time) string {
	if created.IsZero() {
		return ""
	}
	d := now.Sub(created)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// ToYAML renders an object for the read-only detail view. Secret values are
// replaced: the YAML pane can be copied and screenshotted.
func ToYAML(obj map[string]any, listKind string) string {
	if obj == nil {
		return ""
	}
	if str(obj, "kind") == "Secret" || listKind == "Secret" {
		obj = redactSecret(obj)
	}
	b, err := yaml.Marshal(obj)
	if err != nil {
		return "# " + err.Error()
	}
	return string(b)
}

func redactSecret(obj map[string]any) map[string]any {
	out := maps.Clone(obj)
	for _, field := range []string{"data", "stringData"} {
		m, ok := obj[field].(map[string]any)
		if !ok {
			continue
		}
		red := make(map[string]any, len(m))
		for k := range m {
			red[k] = "<redacted>"
		}
		out[field] = red
	}
	return out
}

var listKinds = map[string]string{
	"pods": "Pod", "deployments": "Deployment", "statefulsets": "StatefulSet",
	"replicasets": "ReplicaSet", "daemonsets": "DaemonSet", "jobs": "Job",
	"nodes": "Node", "persistentvolumeclaims": "PersistentVolumeClaim",
	"persistentvolumes": "PersistentVolume", "namespaces": "Namespace",
	"events": "Event", "secrets": "Secret",
}

// kindForList maps the list route's kind segment to the Kind its objects have.
func kindForList(plural string) string { return listKinds[plural] }
