package nativeui

import (
	"fmt"
	"strings"
	"time"
)

const coreCRDKey = "apiextensions.k8s.io/customresourcedefinitions"

var coreDefinitionKinds = map[string]kindView{
	coreCRDKey: {sections: coreDefinitionSections, status: coreCell(crdCells), live: coreSchemaLive},
	"/events":  {sections: coreEventSections},
}

func coreVersionNotes(v map[string]any) string {
	var notes []string
	if v["storage"] == true {
		notes = append(notes, "storage")
	}
	if v["deprecated"] == true {
		notes = append(notes, "deprecated")
	}
	if v["served"] != true {
		notes = append(notes, "not served")
	}
	if coreVersionSchema(v) == nil {
		notes = append(notes, "schema not received")
	}
	return strings.Join(notes, " · ")
}

func coreDefinitionSections(obj map[string]any, _ time.Time) []Section {
	r := Row{cells: map[string]listCell{}}
	crdCells(obj, &r)
	var out []Section
	if st := r.cells[colStatus]; st.tone == ToneUnhealthy || st.tone == ToneDegraded {
		out = append(out, alertSection(st.tone, st.text, st.tip))
	}
	def := factSection("Definition", kv("Kind", str(obj, "spec", "names", "kind")), kv("Group", str(obj, "spec", "group")), kv("Scope", str(obj, "spec", "scope")))
	for _, v := range list(obj, "spec", "versions") {
		text := str(v, "name")
		if notes := coreVersionNotes(v); notes != "" {
			text += " · " + notes
		}
		if warning := str(v, "deprecationWarning"); warning != "" {
			text += "\n" + warning
		}
		def.Fields = append(def.Fields, kv("Version", text))
	}
	names := func(key string) string { return str(obj, "spec", "names", key) }
	svc := coreMapAt(obj, "spec", "conversion", "webhook", "clientConfig", "service")
	hook := refFact("Webhook service", "Service", "", str(svc, "namespace"), str(svc, "name"))
	if hook.Ref != nil {
		hook.Value += " " + str(svc, "path")
	}
	return append(out, def, factSection("Names & conversion", kv("Plural", names("plural")), kv("Singular", names("singular")), kv("List kind", names("listKind")),
		kv("Short names", strings.Join(texts(obj, "spec", "names", "shortNames"), ", ")), kv("Categories", strings.Join(texts(obj, "spec", "names", "categories"), ", ")),
		kv("Conversion strategy", str(obj, "spec", "conversion", "strategy")), hook))
}

// coreEventSections reads both APIs' Events: events.k8s.io names the same
// facts otherwise, and keeps the old names behind "deprecated".
func coreEventSections(obj map[string]any, now time.Time) []Section {
	about := coreMapAt(obj, "involvedObject")
	if about == nil {
		about = coreMapAt(obj, "regarding")
	}
	source := coreMapAt(obj, "source")
	if source == nil {
		source = coreMapAt(obj, "deprecatedSource")
	}
	count := max(n64(obj, "count"), n64(obj, "deprecatedCount"), n64(obj, "series", "count"), 1)
	first := firstNonEmpty(str(obj, "firstTimestamp"), str(obj, "deprecatedFirstTimestamp"), str(obj, "eventTime"))
	last := firstNonEmpty(str(obj, "lastTimestamp"), str(obj, "series", "lastObservedTime"), str(obj, "deprecatedLastTimestamp"), str(obj, "metadata", "creationTimestamp"))
	typ := firstNonEmpty(str(obj, "type"), "Normal")
	title := typ
	if reason := str(obj, "reason"); reason != "" {
		title += " · " + reason
	}
	if count > 1 {
		title += fmt.Sprintf(" (%d times)", count)
	}
	banner := alertSection(cond(typ == "Warning", ToneDegraded, ToneNeutral), title, firstNonEmpty(str(obj, "message"), str(obj, "note")))

	object := refFact("Name", str(about, "kind"), coreGroup(str(about, "apiVersion")), str(about, "namespace"), str(about, "name"))
	duration := ""
	if a, b := coreTime(first), coreTime(last); !a.IsZero() && !b.IsZero() && !a.Equal(b) {
		duration = cond(b.Sub(a) < time.Second, "instant", coreDuration(b.Sub(a)))
	}
	version := Section{}
	if v := str(about, "resourceVersion"); v != "" {
		version = factSection("Resource Version", kv("Object Version", v), kv("API Version", str(about, "apiVersion")))
	}
	return []Section{banner,
		factSection("Involved Object", kv("Kind", str(about, "kind")), object, kv("Namespace", str(about, "namespace")),
			Field{Label: "UID", Value: str(about, "uid"), Mono: true}, Field{Label: "Field", Value: str(about, "fieldPath"), Mono: true}),
		factSection("Timing", kv("Count", cond(count > 1, fmt.Sprint(count), "")), kv("First Seen", whenText(first, now)), kv("Last Seen", whenText(last, now)), kv("Duration", duration)),
		factSection("Source", kv("Component", firstNonEmpty(str(source, "component"), str(obj, "reportingComponent"), str(obj, "reportingController"))),
			kv("Host", str(source, "host"))),
		version}
}

func coreTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// coreDuration leaves the seconds out from a minute on.
func coreDuration(d time.Duration) string {
	if d < time.Hour {
		return shortSpan(d)
	}
	return longSpan(d)
}
