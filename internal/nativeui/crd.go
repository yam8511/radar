package nativeui

import (
	"fmt"
	"maps"
	"time"

	"github.com/egoist/mygo/ui"
)

// kindView is what Radar shows of one kind beyond its YAML: the custom
// resources it knows, and built-in kinds whose overview has more than metadata.
// The columns of a custom resource are in crdColumns.
type kindView struct {
	// status is the badge beside the object's name.
	status func(obj map[string]any) (string, Tone)
	// cells fills every column crdColumns lists for the kind.
	cells func(obj map[string]any, r *Row, now time.Time)
	// sections come before the metadata and the conditions, which every object
	// has. A kind without them gets genericSections.
	sections func(obj map[string]any, now time.Time) []Section
	// ownConditions is whether sections shows the conditions already.
	ownConditions bool
	// live draws what needs a request of its own, after the sections
	// and ahead of the metadata, or ahead of both with liveFirst.
	live      func(a *App, c *ui.Context, p *palette, d *detailState)
	liveFirst bool
}

// kindViews are the kinds by listKey, "group/plural".
var kindViews map[string]kindView

// It is filled here because a live view leads back to it.
func init() {
	kindViews = mergeKinds(certManagerKinds, coreKindViews, networkKindViews, policyKindViews, infraKindViews, batchKindViews)
}

func mergeKinds(sets ...map[string]kindView) map[string]kindView {
	out := map[string]kindView{}
	for _, s := range sets {
		maps.Copy(out, s)
	}
	return out
}

// shapeViews recognize kinds by what their objects look like, for providers
// whose plurals have no end.
var shapeViews []func(obj map[string]any) (kindView, bool)

func viewOf(item KindItem, obj map[string]any) (kindView, bool) {
	if v, ok := kindViews[listKey(item)]; ok {
		return v, true
	}
	for _, match := range shapeViews {
		if v, ok := match(obj); ok {
			return v, true
		}
	}
	return kindView{}, false
}

// statusFor is the badge beside an object's name.
func statusFor(item KindItem, obj map[string]any) (string, Tone) {
	v, _ := viewOf(item, obj)
	switch {
	case v.status != nil:
		return v.status(obj)
	case item.CRD:
		s := genericStatus(obj)
		return cond(s.badge, s.text, ""), s.tone
	}
	return statusOf(obj, item.Kind)
}

// sectionsFor is what the detail pane's first tab shows.
func sectionsFor(item KindItem, obj map[string]any, now time.Time) []Section {
	v, _ := viewOf(item, obj)
	var out []Section
	switch {
	case obj == nil:
		return nil
	case v.sections != nil:
		out = v.sections(obj, now)
	case item.CRD:
		out = genericSections(obj)
	default:
		return Overview(obj, item.Kind, now)
	}
	out = append(out, metadataSection(obj, now))
	if c := conditionsSection(obj); c != nil && !v.ownConditions {
		out = append(out, *c)
	}
	return out
}

// Alert is a problem or a notice at the top of an overview.
type Alert struct {
	Tone  Tone // ToneNeutral for a notice
	Title string
	Text  string
	Items []string
	// UnlessIssues hides it while Radar lists issues of the object, which say
	// the same.
	UnlessIssues bool
}

// Progress is a bar with what its ends stand for.
type Progress struct {
	Pct         float64 // 0 to 100
	Tone        Tone
	Left, Right string
	Note        string
}

func alertSection(tone Tone, title, text string, items ...string) Section {
	return Section{Alert: &Alert{Tone: tone, Title: title, Text: text, Items: items}}
}

// issueAlert is an alert Radar's own list of issues makes redundant.
func issueAlert(tone Tone, title, text string) Section {
	return Section{Alert: &Alert{Tone: tone, Title: title, Text: text, UnlessIssues: true}}
}

// factSection is a section of the fields that have a value.
func factSection(title string, fields ...Field) Section {
	return Section{Title: title, Fields: nonEmpty(fields...)}
}

func kv(label, value string) Field { return Field{Label: label, Value: value} }

func toned(label, value string, tone Tone) Field {
	return Field{Label: label, Value: value, Tone: tone, Badge: true}
}

// inkFact is a value in the color of its tone.
func inkFact(label, value string, tone Tone) Field {
	return Field{Label: label, Value: value, Tone: tone, Ink: true}
}

// refFact links to another object. Without a name it is left out.
func refFact(label, kind, group, namespace, name string) Field {
	if name == "" {
		return Field{Label: label}
	}
	return Field{Label: label, Value: name, Ref: &Ref{Kind: kind, Group: group, Namespace: namespace, Name: name}}
}

// conditionOf is the condition of a type, nil when there is none.
func conditionOf(obj map[string]any, typ string) map[string]any {
	for _, c := range list(obj, "status", "conditions") {
		if str(c, "type") == typ {
			return c
		}
	}
	return nil
}

// dayText is a timestamp as a date, "-" without one.
func dayText(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "-"
	}
	return t.Local().Format("Jan 2, 2006")
}

// whenText is a timestamp with how long ago it was.
func whenText(s string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	if t.After(now) {
		return fmt.Sprintf("%s (in %s)", t.Local().Format("2006-01-02 15:04:05"), Age(now, t))
	}
	return fmt.Sprintf("%s (%s ago)", t.Local().Format("2006-01-02 15:04:05"), Age(t, now))
}

// texts are the text values of a list.
func texts(obj map[string]any, path ...string) []string {
	raw, _ := dig(obj, path...).([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		out = append(out, jsonText(v))
	}
	return out
}
