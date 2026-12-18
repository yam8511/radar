package nativeui

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The Schema tab of a CustomResourceDefinition's page: the web UI's
// CRDSchemaBrowser, an outline of the fields beside the one chosen.

const tabCRDSchema = "crd-schema"

func isCRDDefinition(item KindItem) bool {
	return item.Kind == "CustomResourceDefinition" && item.Group == "apiextensions.k8s.io"
}

func crdSchemaExtraTabs(item KindItem) []string {
	if isCRDDefinition(item) {
		return []string{tabCRDSchema}
	}
	return nil
}

// crdNode is one field with the field that holds it, whose rules may decide
// whether its value is accepted.
type crdNode struct {
	coreField
	parentPath string // the display path above the field's own name
	parent     *crdNode
}

func crdChildren(schema map[string]any, path string, parent *crdNode) []*crdNode {
	var out []*crdNode
	var walk func(schema map[string]any, path string)
	walk = func(schema map[string]any, path string) {
		props, required := coreMapAt(schema, "properties"), texts(schema, "required")
		for _, name := range slices.Sorted(maps.Keys(props)) {
			child, _ := props[name].(map[string]any)
			at := path
			if corePlainName.MatchString(name) {
				at += cond(path == "", "", ".") + name
			} else {
				at += "[" + fmt.Sprintf("%q", name) + "]"
			}
			out = append(out, &crdNode{coreField: coreField{name: name, path: at, schema: child, required: slices.Contains(required, name)}, parentPath: path, parent: parent})
		}
		if key, element := coreElement(schema); element != nil {
			walk(element, path+cond(key == "items", "[]", "{}"))
		}
	}
	walk(schema, path)
	return out
}

func crdIndex(schema map[string]any) []*crdNode {
	var out []*crdNode
	var walk func(nodes []*crdNode)
	walk = func(nodes []*crdNode) {
		for _, n := range nodes {
			out = append(out, n)
			walk(crdChildren(n.schema, n.path, n))
		}
	}
	walk(crdChildren(schema, "", nil))
	return out
}

var (
	crdLooseIndex = regexp.MustCompile(`\[[^"\]][^\]]*\]|\[\]|\{\}`)
	crdLooseDots  = regexp.MustCompile(`\.{2,}`)
)

// crdLoose drops what an API error or kubectl writes into a path (list
// indexes, map keys) and what people leave out, so a pasted path still finds
// its field.
func crdLoose(path string) string {
	return crdLooseDots.ReplaceAllString(crdLooseIndex.ReplaceAllString(strings.ToLower(path), ""), ".")
}

// crdFilter is the web's filterCRDSchema: the field the query names exactly
// leads, so the cap never hides it.
func crdFilter(index []*crdNode, query string, limit int) ([]*crdNode, int) {
	term := strings.ToLower(strings.TrimSpace(query))
	loose := crdLoose(term)
	var exact, rest []*crdNode
	total := 0
	for _, n := range index {
		display := strings.ToLower(n.path)
		l := crdLoose(display)
		if !strings.Contains(display, term) && !(loose != "" && strings.Contains(l, loose)) {
			continue
		}
		total++
		if display == term || l == loose {
			exact = append(exact, n)
		} else if len(rest) < limit {
			rest = append(rest, n)
		}
	}
	out := append(exact, rest...)
	return out[:min(limit, len(out))], total
}

type crdRule struct{ rule, message string }
type crdComposition struct{ label, value string }

func crdCompositions(schema map[string]any) []crdComposition {
	var out []crdComposition
	for _, k := range []string{"oneOf", "anyOf", "allOf", "not"} {
		v := schema[k]
		if v == nil || v == false {
			continue
		}
		var alternatives []map[string]any
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				m, _ := e.(map[string]any)
				alternatives = append(alternatives, m)
			}
		case map[string]any:
			alternatives = []map[string]any{x}
		default:
			alternatives = []map[string]any{nil}
		}
		requiredOnly := true
		var sets []string
		for _, alt := range alternatives {
			names := texts(alt, "required")
			if len(names) == 0 || len(alt) != 1 {
				requiredOnly = false
				break
			}
			sets = append(sets, strings.Join(names, " + "))
		}
		if requiredOnly {
			out = append(out, crdComposition{cond(k == "oneOf", "One of", k), strings.Join(sets, " · ")})
		} else {
			out = append(out, crdComposition{k, coreJSON(v)})
		}
	}
	return out
}

type crdRuleGroup struct {
	path         string
	rules        []crdRule
	compositions []crdComposition
}

// crdRulesOf are a field's own rules, then those of each item or map value it
// holds, each under the path its self refers to; deepest first.
func crdRulesOf(schema map[string]any, path string) []crdRuleGroup {
	var levels []crdRuleGroup
	for level, at := schema, path; level != nil; {
		g := crdRuleGroup{path: at, compositions: crdCompositions(level)}
		for _, r := range list(level, "x-kubernetes-validations") {
			rule, _ := r["rule"].(string)
			message, _ := r["message"].(string)
			g.rules = append(g.rules, crdRule{rule, message})
		}
		if len(g.rules) > 0 || len(g.compositions) > 0 {
			levels = append(levels, g)
		}
		key, element := coreElement(level)
		at += cond(key == "items", "[]", "{}")
		level = element
	}
	slices.Reverse(levels)
	return levels
}

// crdEnclosingRules are the rules on the fields that contain n, nearest
// first, then the document's own.
func crdEnclosingRules(n *crdNode, root map[string]any) []crdRuleGroup {
	var out []crdRuleGroup
	for up := n.parent; up != nil; up = up.parent {
		out = append(out, crdRulesOf(up.schema, up.path)...)
	}
	return append(out, crdRulesOf(root, "")...)
}

const crdSchemaHits = 200

type crdSchemaBrowser struct {
	version, filter, selected string
	raw                       coreSchemaRaw
	open                      map[string]bool // outline rows, by version and path
	shown                     map[string]int  // rows past the first page, by list
	groups                    map[string]bool // parent rule groups opened or closed
	more                      map[string]bool
	copied                    string
	copiedAt                  time.Time

	indexFor string
	index    []*crdNode
	byPath   map[string]*crdNode
	searched string
	hits     []*crdNode
	total    int
}

func (s *crdSchemaBrowser) indexOf(version string, schema map[string]any) {
	if s.indexFor == version && s.index != nil {
		return
	}
	s.indexFor, s.index, s.byPath, s.searched = version, crdIndex(schema), map[string]*crdNode{}, ""
	for _, n := range s.index {
		s.byPath[n.path] = n
	}
}

func (a *App) crdSchemaTab(c *ui.Context, p *palette, d *detailState) {
	s, fresh := detailOwn[crdSchemaBrowser](d, "crd-schema-tab")
	if fresh {
		s.open, s.shown, s.groups, s.more = map[string]bool{}, map[string]int{}, map[string]bool{}, map[string]bool{}
	}
	obj := d.read.Resource
	versions := list(obj, "spec", "versions")
	at := slices.IndexFunc(versions, func(x map[string]any) bool { return str(x, "name") == s.version })
	if at < 0 {
		s.version = corePreferredVersion(versions)
		at = slices.IndexFunc(versions, func(x map[string]any) bool { return str(x, "name") == s.version })
	}
	var schema map[string]any
	if at >= 0 {
		schema = coreVersionSchema(versions[at])
	}
	raw := s.raw.mode == 1
	query := strings.TrimSpace(s.filter)
	if schema != nil && (query != "" || s.selected != "") {
		s.indexOf(s.version, schema)
	}
	var selected *crdNode
	if s.selected != "" && s.byPath != nil {
		if selected = s.byPath[s.selected]; selected == nil {
			s.selected = ""
		}
	}
	if schema != nil && query != "" {
		if key := s.version + "\n" + s.filter; s.searched != key {
			s.searched = key
			s.hits, s.total = crdFilter(s.index, s.filter, crdSchemaHits)
		}
	}
	ui.Column(c.Key("crd-schema")).Grow(1).Basis(0).MinHeight(0).MinWidth(0).Children(func() {
		ui.Row(c.Key("bar")).Shrink(0).Gap(12).Wrap().AlignItems(ui.Center).Padding(12).Background(p.Surface).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			if !raw {
				ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
					field.SearchBar(c.Key("filter"), &s.filter, field.SearchBarProps{Placeholder: "Find a field or paste an error path"})
				})
			} else {
				ui.Box(c).Grow(1).Basis(0)
			}
			if len(versions) > 1 {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					small(c, "Version", p.Text2)
					var opts []field.SelectOption
					for _, x := range versions {
						name := str(x, "name")
						opts = append(opts, field.SelectOption{Value: name, Label: strings.Join(nonEmptyTexts(name, coreVersionNotes(x)), " · ")})
					}
					field.Select(c.Key("version"), &s.version, field.SelectProps{Options: opts, Size: theme.Small}).Label("Schema version")
				})
			}
			a.coreSchemaModes(c, &s.raw)
			if !raw && query != "" && schema != nil {
				small(c, plural(s.total, "matching field", "matching fields")+cond(s.total > crdSchemaHits, " — showing 200; narrow the filter", ""), p.Text3)
			}
		})
		switch {
		case schema == nil:
			ui.Column(c).Padding(16).Children(func() {
				setHint(c, p, "Radar didn't receive a schema for this version. The YAML tab shows the object as returned.")
			})
		case raw:
			ui.Scroll(c.Key("raw")).Grow(1).Basis(0).MinHeight(0).Children(func() {
				ui.Column(c).Padding(16).Gap(8).MinWidth(0).Children(func() {
					a.coreSchemaRawView(c, p, &s.raw, s.version, schema)
				})
			})
		default:
			a.crdSchemaPanes(c, p, d, s, schema, selected, query)
		}
	})
}

func (a *App) crdSchemaPanes(c *ui.Context, p *palette, d *detailState, s *crdSchemaBrowser, schema map[string]any, selected *crdNode, query string) {
	w, _ := c.Size()
	wide := w >= 760
	roots := crdChildren(schema, "", nil)
	outline := func(pane ui.Element) {
		pane.Children(func() {
			ui.Column(c).Padding(12).Gap(1).MinWidth(0).Children(func() {
				if query != "" {
					for _, n := range s.hits {
						a.crdOutlineRow(c.Key("hit/"+n.path), p, s, n, true)
					}
					return
				}
				a.crdOutlineRows(c, p, s, roots, "")
				if len(roots) == 0 {
					setHint(c, p, "This schema declares no fields.")
				}
			})
		})
	}
	detail := func(pane ui.Element) {
		pane.Children(func() {
			ui.Column(c).Padding(16).Gap(12).MinWidth(0).Children(func() {
				if selected != nil {
					a.crdFieldDetail(c.Key("field/"+selected.path), p, s, selected, schema)
					return
				}
				ui.Text(c, str(d.read.Resource, "spec", "names", "kind")+" · "+s.version).FontSize(14).FontWeight(500).TextColor(p.Text)
				setSmall(c, p, "Select a field to see its rules, or paste a path from an API error into the filter.")
				coreSchemaFacts(c, p, schema, str(schema, "description"), "")
				a.crdChildFields(c.Key("root-fields"), p, s, roots, "/")
			})
		})
	}
	if wide {
		ui.Row(c.Key("panes")).Grow(1).Basis(0).MinHeight(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			outline(ui.Scroll(c.Key("outline")).Grow(2).Basis(0).MinWidth(0).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Label("Schema outline"))
			detail(ui.Scroll(c.Key("detail")).Grow(3).Basis(0).MinWidth(0).Label("Schema field detail"))
		})
		return
	}
	ui.Column(c.Key("panes")).Grow(1).Basis(0).MinHeight(0).MinWidth(0).Children(func() {
		outline(ui.Scroll(c.Key("outline")).MaxHeight(256).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Label("Schema outline"))
		detail(ui.Scroll(c.Key("detail")).Grow(1).Basis(0).MinHeight(0).Label("Schema field detail"))
	})
}

func crdMore(c *ui.Context, p *palette, s *crdSchemaBrowser, list string, total int) int {
	limit := coreSchemaPage + s.shown[list]
	if rest := total - limit; rest > 0 {
		more := ui.ButtonBase(c.Key("more/"+list)).Cursor(ui.CursorPointer).Label("Show more fields").Padding(4, 0)
		more.Children(func() {
			ui.Text(c, fmt.Sprintf("Show %d more", min(rest, coreSchemaPage))).FontSize(12).TextColor(p.AccentText)
		})
		if more.Clicked() {
			s.shown[list] += coreSchemaPage
		}
	}
	return limit
}

func (a *App) crdOutlineRows(c *ui.Context, p *palette, s *crdSchemaBrowser, nodes []*crdNode, under string) {
	limit := coreSchemaPage + s.shown["outline:"+under]
	for _, n := range nodes[:min(limit, len(nodes))] {
		a.crdOutlineRow(c.Key(n.path), p, s, n, false)
	}
	crdMore(c, p, s, "outline:"+under, len(nodes))
}

// crdPiece is a part of a field's path as a search hit shows it, with the
// query's match in it (from == to for none).
type crdPiece struct {
	text     string
	from, to int
}

// crdPathPieces splits a hit into its muted parent path and its own name,
// and marks the query's match across that boundary, as the web's
// SchemaPathText does. A hit only the loose match found has nothing marked.
func crdPathPieces(n *crdNode, query string) (parent, leaf crdPiece) {
	parent, leaf = crdPiece{text: n.parentPath + "."}, crdPiece{text: n.name}
	term := strings.ToLower(strings.TrimSpace(query))
	lower := strings.ToLower(n.path)
	if term == "" || len(lower) != len(n.path) {
		return parent, leaf
	}
	at := strings.Index(lower, term)
	if at < 0 {
		return parent, leaf
	}
	mark := func(piece *crdPiece, start, end int) {
		from, to := max(at, start), min(at+len(term), end)
		if from < to {
			piece.from, piece.to = from-start, to-start
		}
	}
	cut := len(n.parentPath)
	if plain := strings.HasSuffix(n.path, n.name) && len(n.path) == cut+len(n.name)+cond(cut > 0, 1, 0); plain {
		mark(&parent, 0, min(cut+1, len(n.path)))
		mark(&leaf, len(n.path)-len(n.name), len(n.path))
		return parent, leaf
	}
	// A quoted name shows bare: mark the query within it.
	mark(&parent, 0, cut)
	if i := strings.Index(strings.ToLower(n.name), term); i >= 0 && len(strings.ToLower(n.name)) == len(n.name) {
		leaf.from, leaf.to = i, i+len(term)
	}
	return parent, leaf
}

func crdMarked(c *ui.Context, p *palette, piece crdPiece, size float32, color ui.Color) ui.Element {
	if piece.from >= piece.to {
		return ui.Text(c, piece.text).Font(fontMono).FontSize(size).TextColor(color).Wrap().MinWidth(0)
	}
	return ui.RichText(c,
		ui.Span{Text: piece.text[:piece.from]},
		ui.Span{Text: piece.text[piece.from:piece.to], Color: p.Text, Background: p.Accent.Alpha(0.18), Radius: 2},
		ui.Span{Text: piece.text[piece.to:]},
	).Font(fontMono).FontSize(size).TextColor(color).Wrap().MinWidth(0)
}

func crdRequired(c *ui.Context, p *palette) {
	ui.Text(c, "REQUIRED").FontSize(11).Bold().TextColor(p.Text2)
}

func (a *App) crdOutlineRow(c *ui.Context, p *palette, s *crdSchemaBrowser, n *crdNode, searching bool) {
	key := s.version + "/" + n.path
	open := s.open[key]
	var children []*crdNode
	if !searching {
		children = crdChildren(n.schema, n.path, n)
	}
	ui.Column(c).MinWidth(0).Children(func() {
		row := ui.Row(c).AlignItems(ui.Start).Radius(4).MinWidth(0)
		switch {
		case s.selected == n.path:
			row.Background(p.Selection)
		case row.Hovered():
			row.Background(p.Hover)
		}
		row.Children(func() {
			if len(children) > 0 {
				chev := ui.ButtonBase(c.Key("expand")).Cursor(ui.CursorPointer).Label("Expand " + n.path).Padding(7).Shrink(0)
				chev.Children(func() {
					ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3)
				})
				if chev.Clicked() {
					s.open[key] = !open
				}
			} else {
				ui.Box(c).Width(26).Shrink(0)
			}
			pick := ui.ButtonBase(c.Key("pick")).Column().Cursor(ui.CursorPointer).Label(n.path).Padding(5, 8, 5, 0).Grow(1).Basis(0).MinWidth(0).Justify(ui.Start).AlignItems(ui.Start)
			pick.Children(func() {
				parent, leaf := crdPathPieces(n, cond(searching, s.filter, ""))
				if searching && n.parentPath != "" {
					crdMarked(c, p, parent, 11, p.Text3)
				}
				ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					crdMarked(c, p, leaf, 13, p.Text)
					small(c, coreTypeLabel(n.schema), p.Text3)
					if n.required {
						crdRequired(c, p)
					}
				})
			})
			if pick.Clicked() {
				s.selected = n.path
			}
		})
		if open && len(children) > 0 {
			ui.Column(c.Key("children")).MarginLeft(13).PaddingLeft(12).BorderWidth(0, 0, 0, 1).BorderColor(p.Border).MinWidth(0).Children(func() {
				a.crdOutlineRows(c, p, s, children, n.path)
			})
		}
	})
}

func (a *App) crdChildFields(c *ui.Context, p *palette, s *crdSchemaBrowser, nodes []*crdNode, under string) {
	if len(nodes) == 0 {
		return
	}
	ui.Column(c).Gap(2).MinWidth(0).Children(func() {
		ui.Text(c, "Fields").FontSize(13).FontWeight(500).TextColor(p.Text)
		limit := coreSchemaPage + s.shown["fields:"+under]
		for _, n := range nodes[:min(limit, len(nodes))] {
			b := ui.ButtonBase(c.Key(n.path)).Row().Gap(8).Wrap().Padding(4, 8).Radius(4).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).Label(n.path)
			if b.Hovered() {
				b.Background(p.Hover)
			}
			b.Children(func() {
				ui.Text(c, n.name).Font(fontMono).FontSize(13).TextColor(p.AccentText)
				small(c, coreTypeLabel(n.schema), p.Text3)
				if n.required {
					crdRequired(c, p)
				}
			})
			if b.Clicked() {
				s.selected = n.path
			}
		}
		crdMore(c, p, s, "fields:"+under, len(nodes))
	})
}

func (a *App) crdFieldDetail(c *ui.Context, p *palette, s *crdSchemaBrowser, n *crdNode, root map[string]any) {
	ui.Row(c.Key("head")).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Text(c, n.path).Font(fontMono).FontSize(14).TextColor(p.Text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
		copied := s.copied == n.path && copiedLeft(c, s.copiedAt, copiedBrief)
		b := ui.ButtonBase(c.Key("copy")).Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Copy field path").Shrink(0)
		b.Children(func() {
			ui.Icon(c, cond(copied, lucide.Check(), lucide.Copy())).FontSize(12).TextColor(p.Text2)
			small(c, cond(copied, "Copied", "Copy"), p.Text2)
		})
		if b.Clicked() {
			c.WriteClipboard(n.path)
			s.copied, s.copiedAt = n.path, c.Now()
		}
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, coreTypeLabel(n.schema)).Font(fontMono).FontSize(13).TextColor(p.Text2)
		if n.required {
			crdRequired(c, p)
		}
	})
	coreSchemaFacts(c, p, n.schema, str(n.schema, "description"), "")
	if groups := crdEnclosingRules(n, root); len(groups) > 0 {
		ui.Column(c.Key("parent-rules")).Gap(8).MinWidth(0).Children(func() {
			small(c, "Rules on parent fields", p.Text3).FontWeight(500)
			for i, g := range groups {
				a.crdRuleGroupView(c.Key(i), p, s, n.path, g, i == 0)
			}
		})
	}
	a.crdChildFields(c.Key("fields"), p, s, crdChildren(n.schema, n.path, n), n.path)
}

func (a *App) crdRuleGroupView(c *ui.Context, p *palette, s *crdSchemaBrowser, at string, g crdRuleGroup, first bool) {
	key := at + "\n" + g.path
	open, ok := s.groups[key]
	if !ok {
		open = first
	}
	count := len(g.rules) + len(g.compositions)
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Row().Gap(4).AlignItems(ui.Start).Justify(ui.Start).Cursor(ui.CursorPointer).Label(g.path)
		head.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3).MarginTop(2)
			ui.Row(c).Gap(4).Wrap().MinWidth(0).Children(func() {
				small(c, plural(count, "rule", "rules")+" on", p.Text3)
				if g.path == "" {
					small(c, "Document root", p.Text3)
				} else {
					mono(c, g.path, p.Text3)
				}
			})
		})
		if head.Clicked() {
			s.groups[key] = !open
		}
		if !open {
			return
		}
		var items []func()
		for _, r := range g.rules {
			items = append(items, func() {
				ui.Column(c).Gap(4).Padding(8, 10).Radius(6).Background(p.Well).Border(1, p.Border).MinWidth(0).Children(func() {
					if r.message != "" {
						ui.Text(c, r.message).FontSize(13).TextColor(p.Text2).Wrap().Selectable()
					}
					ui.Text(c, r.rule).Font(fontMono).FontSize(12).TextColor(cond(r.message != "", p.Text3, p.Text2)).Wrap().Selectable()
				})
			})
		}
		for _, cm := range g.compositions {
			items = append(items, func() {
				ui.Text(c, cm.label+": "+cm.value).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
			})
		}
		more := s.more[key]
		for i, draw := range items {
			if i < 3 || more {
				ui.Column(c.Key(i)).MinWidth(0).Children(draw)
			}
		}
		if count > 3 && inlineLink(c.Key("more"), p, cond(more, "Show fewer", fmt.Sprintf("Show %d more", count-3))) {
			s.more[key] = !more
		}
	})
}
