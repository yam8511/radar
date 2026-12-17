package nativeui

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// yamlAssist checks the YAML of one editor as it is typed, and completes it.
type yamlAssist struct {
	st      *editor.State
	checked uint64
	began   bool

	schemas   *yamlSchemas
	schemaFor string // the kinds the schemas were asked for
	note      string // why there are none

	errors []string // what stops the YAML from parsing
}

// Past this the check would be felt while typing.
const maxAssistBytes = 1 << 20

func (a *App) assistYAML(st *editor.State) *yamlAssist {
	y := &yamlAssist{st: st}
	st.OnCompletion = func(r editor.CompletionRequest) { y.complete(r) }
	st.OnHover = func(r editor.HoverRequest) { y.hover(r) }
	return y
}

// follow checks the text again once it changed.
func (a *App) follow(y *yamlAssist) {
	v := y.st.Buffer.Version()
	if y.began && v == y.checked {
		return
	}
	y.began, y.checked, y.errors = true, v, nil
	if y.st.Buffer.Len() > maxAssistBytes {
		y.st.SetDiagnostics(v, nil)
		return
	}
	docs, problems := parseYAMLText(y.st.Buffer.String())
	for _, p := range problems {
		y.errors = append(y.errors, fmt.Sprintf("Line %d: %s", p.Line+1, p.Text))
	}
	if len(problems) == 0 {
		a.askSchemas(y, yamlIdentities(docs))
		for i, n := range docs {
			problems = append(problems, y.schemas.doc(i).check(n)...)
		}
	}
	out := make([]editor.Diagnostic, 0, len(problems))
	for _, p := range problems {
		start, end := y.span(p)
		out = append(out, editor.Diagnostic{Start: start, End: end, Message: p.Text, Source: cond(p.Blocking, "yaml", "schema"),
			Severity: cond(p.Blocking, editor.SeverityError, editor.SeverityWarning)})
	}
	y.st.SetDiagnostics(v, out)
}

// span is a problem's place as offsets; one without a length is its line.
func (y *yamlAssist) span(p yamlProblem) (int, int) {
	b := y.st.Buffer
	line := min(p.Line, b.LineCount()-1)
	text := []rune(b.Line(line))
	col, n := min(p.Col, len(text)), p.Len
	if n == 0 {
		col, n = 0, len(text)
	}
	end := min(col+n, len(text))
	return b.Offset(editor.Pos{Line: line, Col: len(string(text[:col]))}), b.Offset(editor.Pos{Line: line, Col: len(string(text[:end]))})
}

func (a *App) askSchemas(y *yamlAssist, ids []yamlIdentity) {
	key := fmt.Sprint(ids)
	if key == y.schemaFor || len(ids) == 0 || len(ids) > 64 {
		return
	}
	y.schemaFor, y.schemas, y.note = key, nil, ""
	go func() {
		got, err := a.client.YAMLSchemas(context.Background(), ids)
		if err != nil {
			log.Printf("[nativeui] Failed to read the cluster's schemas: %v", err)
		}
		a.post(func() {
			if y.schemaFor != key {
				return
			}
			y.began = false // check again, now against the schemas
			if err != nil {
				y.note = "Schema checks are off: " + err.Error()
				return
			}
			y.schemas = &got
			for _, d := range got.Documents {
				if d.Status != "available" && y.note == "" {
					y.note = "No schema to check against: " + d.Error
				}
			}
		})
	}()
}

func (y *yamlAssist) place(offset int) (yamlPlace, *docSchema) {
	b := y.st.Buffer
	pos := b.Pos(offset)
	at := placeAt(strings.Split(b.String(), "\n"), pos.Line, pos.Col)
	return at, y.schemas.doc(at.doc)
}

func (y *yamlAssist) complete(r editor.CompletionRequest) {
	if y.schemas == nil {
		return
	}
	at, schema := y.place(r.Offset)
	var items []editor.Completion
	for _, g := range schema.suggest(at) {
		items = append(items, editor.Completion{
			Label: g.Label, Insert: g.Insert, Documentation: g.Doc,
			Detail: g.Detail + cond(g.Required, " · required", ""),
			Kind:   cond(at.key == "", editor.CompletionField, editor.CompletionConstant),
		})
	}
	y.st.ShowCompletions(r.Offset-len(r.Prefix), items)
}

func (y *yamlAssist) hover(r editor.HoverRequest) {
	if y.schemas == nil {
		return
	}
	b := y.st.Buffer
	pos := b.Pos(r.Offset)
	line := b.Line(pos.Line)
	l := readYAMLLine(line)
	if l.key == "" || pos.Col < l.indent || pos.Col > l.indent+len(l.key) {
		return
	}
	at, schema := y.place(b.Offset(editor.Pos{Line: pos.Line, Col: l.indent}))
	sub := schema.at(append(at.path, l.key))
	if sub == nil {
		return
	}
	desc, _ := sub["description"].(string)
	head := l.key
	if t := strings.Join(schemaTypes(sub), " | "); t != "" {
		head += ": " + t
	}
	start := b.Offset(editor.Pos{Line: pos.Line, Col: l.indent})
	y.st.ShowHover(start, start+len(l.key), head, func(c *ui.Context) {
		if desc != "" {
			ui.Text(c, desc).FontSize(12).Wrap().MaxWidth(420)
		}
	})
}

// yamlErrors lists why the text can't be reviewed.
func (a *App) yamlErrors(c *ui.Context, p *palette, y *yamlAssist) {
	for i, e := range y.errors {
		ui.Row(c.Key(fmt.Sprint("yaml-error", i))).Shrink(0).Padding(6, 12).Gap(8).AlignItems(ui.Center).Background(p.Error.Alpha(0.1)).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(p.Error)
			ui.Text(c, e).FontSize(12).TextColor(p.Error).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
		})
	}
	if y.note != "" && len(y.errors) == 0 {
		ui.Box(c.Key("yaml-note")).Shrink(0).Padding(4, 12).Children(func() { setHint(c, p, y.note) })
	}
}

// ServesWeb is whether the server answers its root with the web UI: a build
// made without the frontend has none.
func (c *Client) ServesWeb(ctx context.Context) bool {
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	req.Host, req.RemoteAddr = c.host, "127.0.0.1:0"
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	return rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `id="radar"`)
}
