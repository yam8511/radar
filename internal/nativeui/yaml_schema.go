package nativeui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"
)

// Checking YAML against the cluster's own OpenAPI schemas, and completing it
// from them.

type yamlIdentity struct {
	Index      int    `json:"index"`
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
}

// yamlSchemas is what POST /resources/schemas answers: a root per document,
// and the definitions they refer to.
type yamlSchemas struct {
	Documents []struct {
		Index     int    `json:"index"`
		Status    string `json:"status"`
		BundleKey string `json:"bundleKey"`
		SchemaRef string `json:"schemaRef"`
		Error     string `json:"error"`
	} `json:"documents"`
	Bundles map[string]struct {
		Definitions map[string]any `json:"definitions"`
	} `json:"bundles"`
}

func (c *Client) YAMLSchemas(ctx context.Context, docs []yamlIdentity) (yamlSchemas, error) {
	var out yamlSchemas
	err := c.send(ctx, http.MethodPost, "/resources/schemas", nil, map[string]any{"documents": docs}, &out)
	return out, err
}

// docSchema is the schema of one document.
type docSchema struct {
	defs map[string]any
	root map[string]any
}

func (s *yamlSchemas) doc(i int) *docSchema {
	if s == nil {
		return nil
	}
	for _, d := range s.Documents {
		if d.Index == i && d.Status == "available" {
			return &docSchema{defs: s.Bundles[d.BundleKey].Definitions, root: map[string]any{"$ref": d.SchemaRef}}
		}
	}
	return nil
}

// resolve follows references and folds allOf into one schema. The name of
// the last definition followed is kept under "$name".
func (s *docSchema) resolve(schema map[string]any) map[string]any {
	for range 16 {
		ref, _ := schema["$ref"].(string)
		if ref != "" {
			name := strings.TrimPrefix(ref, "#/definitions/")
			def, _ := s.defs[name].(map[string]any)
			if def == nil {
				return map[string]any{}
			}
			next := maps.Clone(def)
			next["$name"] = name
			for k, v := range schema {
				if k != "$ref" && k != "$name" {
					next[k] = v
				}
			}
			schema = next
			continue
		}
		all, _ := schema["allOf"].([]any)
		if len(all) == 0 {
			return schema
		}
		next := maps.Clone(schema)
		delete(next, "allOf")
		for _, part := range all {
			m, _ := part.(map[string]any)
			for k, v := range s.resolve(m) {
				if next[k] == nil {
					next[k] = v
				}
			}
		}
		schema = next
	}
	return map[string]any{}
}

func schemaTypes(schema map[string]any) []string {
	name, _ := schema["$name"].(string)
	if open, _ := schema["x-kubernetes-int-or-string"].(bool); open || strings.HasSuffix(name, ".Quantity") || strings.HasSuffix(name, ".IntOrString") {
		return []string{"string", "number", "integer"}
	}
	var out []string
	switch t := schema["type"].(type) {
	case string:
		out = append(out, t)
	case []any:
		for _, v := range t {
			if name, ok := v.(string); ok && name != "null" {
				out = append(out, name)
			}
		}
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		alts, _ := schema[key].([]any)
		for _, alt := range alts {
			m, _ := alt.(map[string]any)
			if t, ok := m["type"].(string); ok && !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

func schemaProps(schema map[string]any) map[string]any {
	props, _ := schema["properties"].(map[string]any)
	return props
}

// takesAny is whether fields the schema doesn't list are kept.
func takesAny(schema map[string]any) bool {
	for _, key := range []string{"x-kubernetes-preserve-unknown-fields", "x-kubernetes-embedded-resource"} {
		if on, _ := schema[key].(bool); on {
			return true
		}
	}
	if extra, has := schema["additionalProperties"]; has {
		return extra != false
	}
	return len(schemaProps(schema)) == 0
}

// child is the schema of a field, nil when nothing is known of it.
func (s *docSchema) child(schema map[string]any, key string) map[string]any {
	if m, ok := schemaProps(schema)[key].(map[string]any); ok {
		return s.resolve(m)
	}
	if m, ok := schema["additionalProperties"].(map[string]any); ok {
		return s.resolve(m)
	}
	return nil
}

func (s *docSchema) item(schema map[string]any) map[string]any {
	if m, ok := schema["items"].(map[string]any); ok {
		return s.resolve(m)
	}
	return nil
}

// at walks to the schema at path: keys, and "[]" for an item of a list.
func (s *docSchema) at(path []string) map[string]any {
	if s == nil {
		return nil
	}
	cur := s.resolve(s.root)
	for _, p := range path {
		if cur == nil {
			return nil
		}
		if p == "[]" {
			cur = s.item(cur)
		} else {
			cur = s.child(cur, p)
		}
	}
	return cur
}

// yamlProblem is something wrong at a place of the text. Line and Col count
// from 0, Col in characters.
type yamlProblem struct {
	Line, Col, Len int
	Text           string
	Blocking       bool // the text does not parse
}

const maxYAMLProblems = 100

var yamlErrorLine = regexp.MustCompile(`line (\d+):?\s*`)

// parseYAMLText reads the documents of text, and where it stops parsing.
func parseYAMLText(text string) ([]*yamlv3.Node, []yamlProblem) {
	dec := yamlv3.NewDecoder(strings.NewReader(text))
	var docs []*yamlv3.Node
	for {
		var n yamlv3.Node
		err := dec.Decode(&n)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			msg := strings.TrimPrefix(err.Error(), "yaml: ")
			line := 0
			if m := yamlErrorLine.FindStringSubmatchIndex(msg); m != nil {
				line, _ = strconv.Atoi(msg[m[2]:m[3]])
				line = max(line-1, 0)
				msg = msg[:m[0]] + msg[m[1]:]
			}
			return docs, []yamlProblem{{Line: line, Text: msg, Blocking: true}}
		}
		if len(n.Content) > 0 && n.Content[0].Tag != "!!null" {
			docs = append(docs, n.Content[0])
		}
	}
}

func yamlIdentities(docs []*yamlv3.Node) []yamlIdentity {
	var out []yamlIdentity
	for i, n := range docs {
		id := yamlIdentity{Index: i, APIVersion: nodeField(n, "apiVersion"), Kind: nodeField(n, "kind")}
		if id.APIVersion != "" && id.Kind != "" {
			out = append(out, id)
		}
	}
	return out
}

func nodeField(n *yamlv3.Node, key string) string {
	if n.Kind != yamlv3.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key && n.Content[i+1].Kind == yamlv3.ScalarNode {
			return n.Content[i+1].Value
		}
	}
	return ""
}

func (s *docSchema) check(n *yamlv3.Node) []yamlProblem {
	if s == nil {
		return nil
	}
	var out []yamlProblem
	s.checkNode(n, s.resolve(s.root), 0, &out)
	return out
}

func nodeProblem(n *yamlv3.Node, text string) yamlProblem {
	return yamlProblem{Line: n.Line - 1, Col: n.Column - 1, Len: max(len([]rune(n.Value)), 1), Text: text}
}

func (s *docSchema) checkNode(n *yamlv3.Node, schema map[string]any, depth int, out *[]yamlProblem) {
	if n.Kind == yamlv3.AliasNode {
		n = n.Alias
	}
	if schema == nil || n == nil || depth > 64 || len(*out) >= maxYAMLProblems || n.Tag == "!!null" {
		return
	}
	types := schemaTypes(schema)
	if got := nodeType(n); len(types) > 0 && !slices.Contains(types, got) && !(got == "integer" && slices.Contains(types, "number")) {
		*out = append(*out, nodeProblem(n, fmt.Sprintf("Incorrect type. Expected %q.", strings.Join(types, " | "))))
		return
	}
	switch n.Kind {
	case yamlv3.MappingNode:
		s.checkMapping(n, schema, depth, out)
	case yamlv3.SequenceNode:
		item := s.item(schema)
		for _, e := range n.Content {
			s.checkNode(e, item, depth+1, out)
		}
	case yamlv3.ScalarNode:
		if enum := enumValues(schema); len(enum) > 0 && !slices.Contains(enum, n.Value) {
			*out = append(*out, nodeProblem(n, "Value is not accepted. Valid values: "+strings.Join(enum, ", ")+"."))
		}
	}
}

func (s *docSchema) checkMapping(n *yamlv3.Node, schema map[string]any, depth int, out *[]yamlProblem) {
	seen := map[string]bool{}
	merged := false
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		if key.Tag == "!!merge" {
			merged = true
			continue
		}
		seen[key.Value] = true
		sub := s.child(schema, key.Value)
		if sub == nil {
			if !takesAny(schema) {
				*out = append(*out, nodeProblem(key, fmt.Sprintf("Property %s is not in the cluster's schema.", key.Value)))
			}
			continue
		}
		if note, _ := sub["deprecationMessage"].(string); note != "" {
			*out = append(*out, nodeProblem(key, strings.TrimSpace(strings.TrimPrefix(note, "[radar-advisory:deprecated]"))))
		}
		s.checkNode(val, sub, depth+1, out)
	}
	required, _ := schema["required"].([]any)
	for _, r := range required {
		if name, ok := r.(string); ok && !seen[name] && !merged {
			p := yamlProblem{Line: n.Line - 1, Col: n.Column - 1, Len: 1, Text: fmt.Sprintf("Missing property %q.", name)}
			if len(n.Content) > 0 {
				p.Len = len([]rune(n.Content[0].Value))
			}
			*out = append(*out, p)
		}
	}
}

func nodeType(n *yamlv3.Node) string {
	switch n.Kind {
	case yamlv3.MappingNode:
		return "object"
	case yamlv3.SequenceNode:
		return "array"
	}
	switch n.Tag {
	case "!!int":
		return "integer"
	case "!!float":
		return "number"
	case "!!bool":
		return "boolean"
	}
	return "string"
}

func enumValues(schema map[string]any) []string {
	raw, _ := schema["enum"].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if v != nil {
			out = append(out, fmt.Sprint(v))
		}
	}
	return out
}

// yamlPlace is where in a document the caret is, read from the indentation:
// YAML being typed seldom parses.
type yamlPlace struct {
	doc   int
	path  []string        // to the mapping or list the caret is in
	key   string          // the key whose value is being typed, "" for a key
	typed map[string]bool // the mapping's other keys
}

var yamlKey = regexp.MustCompile(`^("[^"]*"|'[^']*'|[^\s:#"'][^:#]*?)\s*:(\s|$)`)

type yamlLine struct {
	dashes []int // the columns of the list dashes it starts with
	indent int   // the column of what follows them
	key    string
	value  string
	blank  bool
}

func readYAMLLine(s string) yamlLine {
	var l yamlLine
	for {
		l.indent = len(s) - len(strings.TrimLeft(s, " "))
		rest := s[l.indent:]
		if rest == "-" || strings.HasPrefix(rest, "- ") {
			l.dashes = append(l.dashes, l.indent)
			s = strings.Repeat(" ", l.indent+1) + rest[1:]
			continue
		}
		if rest == "" || rest[0] == '#' {
			l.blank = len(l.dashes) == 0
			return l
		}
		if m := yamlKey.FindStringSubmatch(rest); m != nil {
			l.key = strings.Trim(m[1], `"'`)
			l.value = strings.TrimSpace(rest[len(m[0]):])
		}
		return l
	}
}

// placeAt finds the place of column col on a line; text after the caret on
// that line is left out.
func placeAt(lines []string, line, col int) yamlPlace {
	at := yamlPlace{typed: map[string]bool{}}
	start := 0
	for i := 0; i < line; i++ {
		if strings.HasPrefix(lines[i], "---") {
			if start > 0 || slices.ContainsFunc(lines[:i], func(s string) bool { return !readYAMLLine(s).blank }) {
				at.doc++
			}
			start = i + 1
		}
	}
	own := lines[line]
	col = min(col, len(own))
	cur := readYAMLLine(own[:col])
	limit := cur.indent
	if strings.TrimSpace(own[:col]) == "" {
		limit = col
	}
	if cur.key != "" {
		at.key = cur.key
	}
	var path []string
	inList, level := false, true // level: still among the caret's siblings
	leave := func(dashes []int) {
		for _, d := range slices.Backward(dashes) {
			if d < limit || (inList && d <= limit) {
				path = append(path, "[]")
				limit, inList, level = d, true, false
			}
		}
	}
	leave(cur.dashes)
	for i := line - 1; i >= start; i-- {
		l := readYAMLLine(lines[i])
		if l.blank {
			continue
		}
		switch {
		case l.key != "" && (l.indent < limit || (inList && l.indent == limit && len(l.dashes) == 0)) && (l.value == "" || l.value[0] == '#' || l.value[0] == '&'):
			path = append(path, l.key)
			limit, inList, level = l.indent, false, false
			leave(l.dashes)
		case l.indent == limit && !inList:
			if level && l.key != "" {
				at.typed[l.key] = true
			}
			leave(l.dashes)
		}
		if limit == 0 && !inList && len(path) > 0 {
			break
		}
	}
	// The keys after the caret are the mapping's too.
	if len(cur.dashes) == 0 || at.key == "" {
		indent := cur.indent
		if strings.TrimSpace(own[:col]) == "" {
			indent = col
		}
		for i := line + 1; i < len(lines) && !strings.HasPrefix(lines[i], "---"); i++ {
			l := readYAMLLine(lines[i])
			if l.blank {
				continue
			}
			if l.indent < indent || (len(l.dashes) > 0 && l.dashes[0] < indent) {
				break
			}
			if l.indent == indent && l.key != "" {
				at.typed[l.key] = true
			}
		}
	}
	slices.Reverse(path)
	at.path = path
	return at
}

// yamlSuggestion is one thing that can be typed at a place.
type yamlSuggestion struct {
	Label, Detail, Doc, Insert string
	Required                   bool
}

// suggest lists what the schema allows at a place.
func (s *docSchema) suggest(at yamlPlace) []yamlSuggestion {
	schema := s.at(at.path)
	if schema == nil {
		return nil
	}
	if at.key != "" {
		return s.suggestValues(s.child(schema, at.key))
	}
	if slices.Contains(schemaTypes(schema), "array") {
		return nil
	}
	required, _ := schema["required"].([]any)
	var out []yamlSuggestion
	for name, raw := range schemaProps(schema) {
		if at.typed[name] || (name == "status" && len(at.path) == 0) {
			continue
		}
		m, _ := raw.(map[string]any)
		sub := s.resolve(m)
		types := schemaTypes(sub)
		g := yamlSuggestion{Label: name, Insert: name + ": ", Detail: strings.Join(types, " | "), Required: slices.Contains(required, any(name))}
		g.Doc, _ = sub["description"].(string)
		if slices.Contains(types, "object") || slices.Contains(types, "array") {
			g.Insert = name + ":"
		}
		out = append(out, g)
	}
	if len(out) == 0 && len(schemaProps(schema)) == 0 {
		return s.suggestValues(schema)
	}
	slices.SortFunc(out, func(x, y yamlSuggestion) int {
		if x.Required != y.Required {
			return cond(x.Required, -1, 1)
		}
		return cmp.Compare(x.Label, y.Label)
	})
	return out
}

func (s *docSchema) suggestValues(schema map[string]any) []yamlSuggestion {
	if schema == nil {
		return nil
	}
	values := enumValues(schema)
	if len(values) == 0 && slices.Equal(schemaTypes(schema), []string{"boolean"}) {
		values = []string{"true", "false"}
	}
	var out []yamlSuggestion
	for _, v := range values {
		out = append(out, yamlSuggestion{Label: v, Insert: v})
	}
	return out
}
