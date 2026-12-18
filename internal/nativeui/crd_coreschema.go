package nativeui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func coreVersionSchema(v map[string]any) map[string]any {
	return coreMapAt(v, "schema", "openAPIV3Schema")
}

var coreKubeVersion = regexp.MustCompile(`^v(\d+)(?:(alpha|beta)(\d+))?$`)

// coreCompareVersions orders API versions as Kubernetes does: stable before
// beta before alpha, then the higher number, then names it cannot read.
func coreCompareVersions(a, b string) int {
	x, y := coreKubeVersion.FindStringSubmatch(a), coreKubeVersion.FindStringSubmatch(b)
	switch {
	case x == nil && y == nil:
		return strings.Compare(a, b)
	case x == nil:
		return 1
	case y == nil:
		return -1
	}
	stage := map[string]int{"": 2, "beta": 1, "alpha": 0}
	n := func(s string) int { v, _ := strconv.Atoi(s); return v }
	return cmp.Or(stage[y[2]]-stage[x[2]], n(y[1])-n(x[1]), n(y[3])-n(x[3]))
}

func corePreferredVersion(versions []map[string]any) string {
	best := ""
	for _, v := range versions {
		if name := str(v, "name"); v["served"] == true && (best == "" || coreCompareVersions(name, best) < 0) {
			best = name
		}
	}
	if best == "" && len(versions) > 0 {
		best = str(versions[0], "name")
	}
	return best
}

// coreField is one field of a schema. Items and map values get no field of
// their own: like kubectl explain, what they hold is reached through a [] or
// {} in the path.
type coreField struct {
	name, path string
	schema     map[string]any
	required   bool
}

var corePlainName = regexp.MustCompile(`^[A-Za-z0-9_$@-]+$`)

func coreFields(schema map[string]any, path string) []coreField {
	var out []coreField
	props, required := coreMapAt(schema, "properties"), texts(schema, "required")
	for _, name := range slices.Sorted(maps.Keys(props)) {
		child, _ := props[name].(map[string]any)
		at := path
		if corePlainName.MatchString(name) {
			at += cond(path == "", "", ".") + name
		} else {
			at += "[" + strconv.Quote(name) + "]"
		}
		out = append(out, coreField{name: name, path: at, schema: child, required: slices.Contains(required, name)})
	}
	if key, element := coreElement(schema); element != nil {
		out = append(out, coreFields(element, path+cond(key == "items", "[]", "{}"))...)
	}
	return out
}

// coreElement is what an array or a map holds.
func coreElement(schema map[string]any) (string, map[string]any) {
	if items := coreMapAt(schema, "items"); items != nil {
		return "items", items
	}
	if values := coreMapAt(schema, "additionalProperties"); values != nil {
		return "values", values
	}
	return "", nil
}

func coreTypeLabel(schema map[string]any) string {
	key, element := coreElement(schema)
	switch {
	case schema["x-kubernetes-int-or-string"] == true:
		return "int-or-string"
	case str(schema, "type") == "array":
		return "[]" + cond(key == "items", coreTypeLabelOf(element), "any")
	case key == "values":
		return "map[string]" + coreTypeLabel(element)
	case schema["additionalProperties"] == true:
		return "map[string]any"
	}
	return firstNonEmpty(str(schema, "type"), "any")
}

func coreTypeLabelOf(schema map[string]any) string {
	if schema == nil {
		return "any"
	}
	return coreTypeLabel(schema)
}

func coreJSON(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// coreConstraints are a field's own rules in the order the web UI lists them.
func coreConstraints(schema map[string]any) []string {
	var out []string
	for _, f := range [][2]string{{"x-kubernetes-list-type", "list type"}, {"x-kubernetes-list-map-keys", "list keys"}, {"x-kubernetes-map-type", "map type"}} {
		if l := texts(schema, f[0]); len(l) > 0 {
			out = append(out, f[1]+": "+strings.Join(l, ", "))
		} else if v := val(schema, f[0]); v != "" {
			out = append(out, f[1]+": "+v)
		}
	}
	for _, k := range []string{"format", "enum", "default", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf",
		"minLength", "maxLength", "pattern", "minItems", "maxItems", "uniqueItems", "minProperties", "maxProperties", "nullable"} {
		v, set := schema[k]
		if !set {
			continue
		}
		if l, ok := v.([]any); ok && k == "enum" {
			var vals []string
			for _, x := range l {
				vals = append(vals, coreJSON(x))
			}
			out = append(out, "enum: "+strings.Join(vals, " · "))
			continue
		}
		out = append(out, k+": "+coreJSON(v))
	}
	return out
}

// coreFacts are the sentences about a field: what Kubernetes adds to the
// schema, its validation rules and its alternatives.
func coreFacts(schema map[string]any) []string {
	var out []string
	for _, f := range [][2]string{
		{"x-kubernetes-embedded-resource", "Holds a Kubernetes object: apiVersion, kind and metadata are implied."},
		{"x-kubernetes-preserve-unknown-fields", "Accepts fields not declared in this schema."},
		{"x-kubernetes-int-or-string", "Accepts an integer or a string."},
	} {
		if schema[f[0]] == true {
			out = append(out, f[1])
		}
	}
	for _, r := range list(schema, "x-kubernetes-validations") {
		out = append(out, strings.Join(nonEmptyTexts(str(r, "message"), str(r, "rule")), "\n"))
	}
	for _, k := range []string{"oneOf", "anyOf", "allOf", "not"} {
		v := schema[k]
		if v == nil {
			continue
		}
		alternatives := list(schema, k)
		if m, ok := v.(map[string]any); ok {
			alternatives = []map[string]any{m}
		}
		var required []string
		for _, x := range alternatives {
			if names := texts(x, "required"); len(names) > 0 && len(x) == 1 {
				required = append(required, strings.Join(names, " + "))
			}
		}
		if len(alternatives) > 0 && len(required) == len(alternatives) {
			out = append(out, cond(k == "oneOf", "One of", k)+": "+strings.Join(required, " · "))
		} else {
			out = append(out, k+": "+coreJSON(v))
		}
	}
	return out
}

// coreFindFields searches a whole schema. An error from the API server writes
// indexes into a path (spec.ports[0].name), which no schema path has.
func coreFindFields(schema map[string]any, query string) []coreField {
	loose := func(s string) string {
		s = coreIndex.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "$1")
		return strings.ReplaceAll(s, "..", ".")
	}
	term, plain := loose(query), strings.ToLower(strings.TrimSpace(query))
	var exact, out []coreField
	var walk func(fields []coreField)
	walk = func(fields []coreField) {
		for _, f := range fields {
			path := loose(f.path)
			switch {
			case path == term && term != "":
				exact = append(exact, f)
			case term != "" && strings.Contains(path, term) || plain != "" && strings.Contains(strings.ToLower(f.path), plain):
				out = append(out, f)
			}
			walk(coreFields(f.schema, f.path))
		}
	}
	walk(coreFields(schema, ""))
	return append(exact, out...)
}

// A quoted index is a property whose name has a dot, and stays.
var coreIndex = regexp.MustCompile(`(\["[^\]]*\])|\[[^"\]][^\]]*\]|\[\]|\{\}`)

// --- The browser ---

const (
	coreSchemaPage = 100
	coreSchemaHits = 200
)

type coreSchemaState struct {
	version, query, searched string
	open                     map[string]bool
	shown                    map[string]int
	hits                     []coreField
	raw                      coreSchemaRaw
}

func coreSchemaLive(a *App, c *ui.Context, p *palette, d *detailState) {
	versions := list(d.read.Resource, "spec", "versions")
	v, fresh := coreLive[coreSchemaState](d)
	if fresh {
		v.open, v.shown = map[string]bool{}, map[string]int{}
	}
	at := slices.IndexFunc(versions, func(x map[string]any) bool { return str(x, "name") == v.version })
	if at < 0 {
		v.version = corePreferredVersion(versions)
		at = slices.IndexFunc(versions, func(x map[string]any) bool { return str(x, "name") == v.version })
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		kind, group := str(d.read.Resource, "spec", "names", "kind"), str(d.read.Resource, "spec", "group")
		if _, ok := a.catalog.ForRef(kind, group); ok {
			ui.Row(c.Key("instances")).Children(func() {
				if inlineLink(c, p, "View "+kind+" resources →") {
					a.showKindList(kind, group)
				}
			})
		}
		ui.Text(c, "Schema").Bold().TextColor(p.Text2).FontSize(13)
		if !slices.ContainsFunc(versions, func(x map[string]any) bool { return coreVersionSchema(x) != nil }) {
			setHint(c, p, "Radar didn't receive this definition's schema. The YAML tab shows the object as returned.")
			return
		}
		schema := coreVersionSchema(versions[at])
		raw := schema != nil && v.raw.mode == 1
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if schema != nil && !raw {
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Find a field or paste an error path"})
				})
			}
			if len(versions) > 1 {
				var opts []field.SelectOption
				for _, x := range versions {
					name := str(x, "name")
					opts = append(opts, field.SelectOption{Value: name, Label: strings.Join(nonEmptyTexts(name, coreVersionNotes(x)), " · ")})
				}
				field.Select(c.Key("version"), &v.version, field.SelectProps{Options: opts, Size: theme.Small}).Label("Schema version")
			}
			if schema != nil {
				a.coreSchemaModes(c, &v.raw)
			}
		})
		if schema == nil {
			setHint(c, p, "Radar didn't receive a schema for this version. The YAML tab shows the object as returned.")
			return
		}
		if raw {
			a.coreSchemaRawView(c, p, &v.raw, v.version, schema)
			return
		}
		if strings.TrimSpace(v.query) != "" {
			// A large CRD has thousands of fields: search them once per query.
			if key := v.version + "\n" + v.query; v.searched != key {
				v.searched, v.hits = key, coreFindFields(schema, v.query)
			}
			setHint(c, p, plural(len(v.hits), "matching field", "matching fields")+cond(len(v.hits) > coreSchemaHits, " — showing 200; narrow the filter", ""))
			for _, f := range v.hits[:min(coreSchemaHits, len(v.hits))] {
				coreSchemaRow(c.Key("hit/"+f.path), p, v, f, f.path)
			}
			return
		}
		coreSchemaFacts(c, p, schema, "", "")
		fields := coreFields(schema, "")
		if len(fields) == 0 {
			setHint(c, p, "This schema declares no fields.")
		}
		coreSchemaRows(c, p, v, fields, "")
	})
}

func coreSchemaRows(c *ui.Context, p *palette, v *coreSchemaState, fields []coreField, under string) {
	limit := max(coreSchemaPage, v.shown[under])
	for _, f := range fields[:min(limit, len(fields))] {
		coreSchemaRow(c.Key(f.path), p, v, f, f.name)
	}
	if rest := len(fields) - limit; rest > 0 {
		more := ui.ButtonBase(c.Key("more/" + under)).Cursor(ui.CursorPointer).Label("Show more fields")
		more.Children(func() {
			ui.Text(c, fmt.Sprintf("Show %d more", min(rest, coreSchemaPage))).FontSize(12).TextColor(p.AccentText)
		})
		if more.Clicked() {
			v.shown[under] = limit + coreSchemaPage
		}
	}
}

func coreSchemaRow(c *ui.Context, p *palette, v *coreSchemaState, f coreField, title string) {
	key := v.version + "/" + f.path
	open := v.open[key]
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		row := ui.ButtonBase(c).Row().Gap(6).Wrap().Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(f.path)
		row.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
			ui.Text(c, title).FontSize(13).Font(fontMono).TextColor(p.Text)
			ui.Text(c, coreTypeLabel(f.schema)).FontSize(12).TextColor(p.Text3)
			if f.required {
				ui.Text(c, "REQUIRED").FontSize(11).Bold().TextColor(p.Text2)
			}
		})
		if row.Clicked() {
			v.open[key] = !open
		}
		if !open {
			return
		}
		ui.Column(c).Gap(6).MarginLeft(18).MinWidth(0).Children(func() {
			coreSchemaFacts(c, p, f.schema, str(f.schema, "description"), "")
			coreSchemaRows(c, p, v, coreFields(f.schema, f.path), f.path)
		})
	})
}

// coreSchemaFacts draws what a schema says of its value, then what it says of
// the items or values that holds.
func coreSchemaFacts(c *ui.Context, p *palette, schema map[string]any, description, of string) {
	if description != "" {
		setSmall(c, p, cond(of != "", "Each entry ("+of+"): ", "")+description)
	}
	tags := coreConstraints(schema)
	facts := coreFacts(schema)
	if of != "" {
		for i := range tags {
			tags[i] = of + " " + tags[i]
		}
		for i := range facts {
			facts[i] = of + ": " + facts[i]
		}
	}
	// A long default or pattern does not fit a chip.
	for _, t := range tags {
		if len(t) > 60 {
			codeBlock(c, p, t)
		}
	}
	chips(c, slices.DeleteFunc(tags, func(t string) bool { return len(t) > 60 }))
	for _, f := range facts {
		codeBlock(c, p, f)
	}
	if key, element := coreElement(schema); element != nil {
		inner := str(element, "description")
		coreSchemaFacts(c, p, element, cond(inner != description, inner, ""), strings.TrimSpace(of+" "+key))
	}
}
