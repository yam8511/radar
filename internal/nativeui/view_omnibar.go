package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const (
	omniPlaceholder = "Search resources & commands…"
	omniLabel       = "Search resources and commands"
	omniRowHeight   = 32
)

// omnibarField is the box in the top bar.
func (a *App) omnibarField(c *ui.Context) {
	o := &a.omni
	p := a.pal()
	o.sync(a)
	ui.Row(c.Key("omnibar-slot")).Grow(1).Basis(0).MinWidth(224).Justify(ui.Center).PaddingX(12).Children(func() {
		box := ui.Row(c.Key("omnibar")).Grow(1).Basis(0).MaxWidth(512).MinHeight(32).PaddingX(10).Gap(6).Radius(6).
			AlignItems(ui.Center).Cursor(ui.CursorText)
		if o.allPill {
			box.Wrap().PaddingY(4)
		}
		if o.open {
			box.Background(p.Surface).Border(1, p.Border)
		} else {
			box.Background(p.Elevated).Border(1, ui.Transparent)
		}
		if box.Pressed() {
			o.show(a, c.Now())
		}
		box.Children(func() {
			ui.Icon(c, lucide.Search()).FontSize(14).TextColor(p.Text3)
			a.omnibarPills(c, p, box.Bounds().W)
			in := ui.TextInputBase(c.Key(fmt.Sprint("omnibar-input-", o.mount)), &o.text).Label(omniLabel).
				Grow(1).Basis(0).MinWidth(80).FontSize(14).TextColor(p.Text).PlaceholderColor(p.Text3).
				OnTextKey(func(k ui.TextKey) bool { return o.key(a, k) }).Bind(&o.input)
			if len(o.pills) == 0 {
				in.Placeholder(omniPlaceholder)
			}
			if o.toEnd {
				n := len([]rune(o.text))
				in.SetTextSelection(n, n)
				o.toEnd = false
			}
			if in.Changed() {
				o.typed(a, c.Now())
			}
			if in.Focused() && !o.focused {
				o.show(a, c.Now())
			}
			o.focused = in.Focused()
			a.omnibarHelp(c, p)
			if o.text == "" && len(o.pills) == 0 {
				keyCap(c, p, ui.ShortcutText(ui.Cmd, ui.KeyK), p.Surface)
			}
		})
		if box.Clicked() && !o.focused {
			o.input.Focus(c)
		}
		a.omnibarSuggestions(c, p, box)
		a.omnibarResults(c, p, box)
	})
}

func keyCap(c *ui.Context, p *palette, keys string, bg ui.Color) {
	ui.Text(c, keys).FontSize(10).TextColor(p.Text3).Padding(2, 4).Radius(4).Background(bg).Border(1, p.BorderLight).SingleLine().Shrink(0)
}

// omnibarPills are the query's filters. A narrow box keeps room to type and
// counts the ones it leaves out.
func (a *App) omnibarPills(c *ui.Context, p *palette, width float32) {
	o := &a.omni
	limit := 0
	switch {
	case width >= 480 && len(o.pills) < 3:
		limit = 2
	case width >= 400 || width == 0:
		limit = 1
	}
	folds := len(o.pills) > limit
	if !folds {
		o.allPill = false
	}
	shown := o.pills
	if folds && !o.allPill {
		shown = o.pills[:limit]
	}
	remove := -1
	for i, f := range shown {
		ui.Row(c.Key("pill:"+f.key+":"+f.value)).Shrink(0).Gap(4).Padding(2, 4, 2, 6).Radius(6).AlignItems(ui.Center).
			Background(p.Elevated).Border(1, p.BorderLight).Children(func() {
			ui.Text(c, f.key+":").FontSize(12).TextColor(p.Text3).SingleLine()
			ui.Text(c, f.value).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().MaxWidth(130).Tooltip(f.value)
			x := ui.ButtonBase(c.Key("remove")).Label("Remove " + f.key + ":" + f.value + " filter").TabStop(false).KeepFocus().Cursor(ui.CursorPointer)
			x.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(cond(x.Hovered(), p.Text, p.Text3)) })
			if x.Clicked() {
				remove = i
			}
		})
	}
	if folds {
		label, text := "Show all search filters", fmt.Sprintf("+%d more", len(o.pills)-limit)
		if limit == 0 {
			text = fmt.Sprint(len(o.pills))
		}
		if o.allPill {
			label, text = "Show fewer search filters", "less"
		}
		b := ui.ButtonBase(c.Key("pills-toggle")).Label(label).Row().Gap(4).AlignItems(ui.Center).Shrink(0).Padding(2, 6).Radius(6).TabStop(false).KeepFocus().
			Background(p.Elevated).Border(1, p.BorderLight).Cursor(ui.CursorPointer)
		b.Children(func() {
			if limit == 0 && !o.allPill {
				ui.Icon(c, lucide.ListFilter()).FontSize(12).TextColor(p.Text2)
			}
			ui.Text(c, text).FontSize(12).FontWeight(500).TextColor(p.Text2).SingleLine()
		})
		if b.Clicked() {
			o.allPill = !o.allPill
		}
	}
	if remove >= 0 {
		o.pills = append(o.pills[:remove:remove], o.pills[remove+1:]...)
		o.input.Focus(c)
	}
}

// searchOperators are what internal/search/parse.go reads in a query.
var searchOperators = [][2]string{
	{"ns:prod", "filter by namespace"},
	{"kind:Deployment", "filter by resource kind"},
	{"kind:Event", "search Event reasons and messages"},
	{"label:app=api", "filter by label"},
	{"image:nginx", "match container image"},
	{"redis cache", "multiple terms — all must match"},
}

func (a *App) omnibarHelp(c *ui.Context, p *palette) {
	b := ui.Box(c.Key("omnibar-help")).Label("Search syntax help").Role(ui.RoleImage).Padding(2).Cursor(ui.CursorDefault).Shrink(0)
	b.Children(func() {
		ui.Icon(c, lucide.CircleQuestionMark()).FontSize(14).TextColor(cond(b.Hovered(), p.Text2, p.Text3))
	})
	ui.TooltipBase(c, b, func(tip ui.Element) {
		tip.AttachTo(b, ui.AnchorBottomRight, ui.AnchorTopRight).MarginTop(6).Width(300).Padding(12).Radius(8).
			Background(p.Raised).Border(1, p.Border).Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.2))
		ui.Column(c).Gap(6).Children(func() {
			omniHeading(c, p, "Search syntax").PaddingBottom(2)
			for _, op := range searchOperators {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, op[0]).Font(fontMono).FontSize(12).TextColor(p.Text).Padding(2, 6).Radius(4).
						Background(p.Elevated).Border(1, p.BorderLight).SingleLine().Shrink(0)
					ui.Text(c, op[1]).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
				})
			}
			ui.Text(c, "Type ns: or kind: for value suggestions.").FontSize(11).TextColor(p.Text3).PaddingTop(4)
		})
	})
}

func omniHeading(c *ui.Context, p *palette, text string) ui.Element {
	return ui.Text(c, strings.ToUpper(text)).FontSize(10).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3).SingleLine()
}

func omniPopup(c *ui.Context, key string, p *palette) ui.Element {
	return ui.Column(c.Key(key)).Radius(8).Clip().Background(p.Raised).Border(1, p.Border).
		Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.25)).KeepFocus()
}

// omnibarSuggestions are the values of the filter being typed.
func (a *App) omnibarSuggestions(c *ui.Context, p *palette, box ui.Element) {
	o := &a.omni
	key, partial, values := o.suggestions(a)
	if len(values) == 0 {
		return
	}
	o.suggestAt = min(o.suggestAt, len(values)-1)
	ui.Overlay(c, func() {
		pop := omniPopup(c, "omnibar-suggest", p).Width(280).AttachTo(box, ui.AnchorBottomLeft, ui.AnchorTopLeft).MarginTop(4)
		pointed := o.followPointer(pop)
		pop.Children(func() {
			omniHeading(c, p, key).Padding(6, 10, 4, 10)
			ui.Scroll(c.Key("values")).MaxHeight(224).PaddingBottom(4).Children(func() {
				for i, v := range values {
					b := ui.ButtonBase(c.Key("value:"+v)).Label(v).Row().Justify(ui.Start).Padding(4, 10).TabStop(false).Cursor(ui.CursorPointer)
					if pointed && b.Hovered() {
						o.suggestAt = i
					}
					if i == o.suggestAt {
						b.Background(p.Selection)
						if o.reveal {
							b.ScrollIntoView()
						}
					}
					b.Children(func() { markedText(c, p, v, []string{partial}, 14, p.Text) })
					if b.Clicked() {
						o.accept(v)
						o.input.Focus(c)
					}
				}
			})
		})
		if pop.PressedOutside() {
			o.hide(false)
		}
	})
	o.reveal = false
}

// followPointer is whether the pointer moved over el since the last frame:
// rows scrolling under a resting pointer must not take the arrows' choice.
func (o *omnibar) followPointer(el ui.Element) bool {
	x, y, ok := el.PointerPosition()
	at := [2]float32{x, y}
	moved := ok && o.pointed && at != o.pointer
	o.pointer, o.pointed = at, ok
	return moved
}

func markedText(c *ui.Context, p *palette, text string, tokens []string, size float32, color ui.Color) ui.Element {
	spans := make([]ui.Span, 0, 3)
	for _, r := range markMatches(text, tokens) {
		s := ui.Span{Text: r.text}
		if r.hit {
			s.Weight, s.Color = 600, p.AccentText
		}
		spans = append(spans, s)
	}
	return ui.RichText(c, spans...).FontSize(size).TextColor(color).SingleLine().MinWidth(0)
}

// omnibarScrim dims the page behind the results; the rail and the top bar
// stay lit.
func (a *App) omnibarScrim(c *ui.Context) {
	if !a.omni.open {
		return
	}
	ui.Box(c.Key("omnibar-scrim")).Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(50).
		Background(ui.RGBA(0, 0, 0, cond(a.shell.dark, float32(0.5), 0.15)))
}

func (a *App) omnibarResults(c *ui.Context, p *palette, box ui.Element) {
	o := &a.omni
	if !o.open {
		return
	}
	if _, _, values := o.suggestions(a); len(values) > 0 {
		return
	}
	o.build(a)
	if len(o.rows) == 0 && !o.searching() {
		return
	}
	w, h := c.Size()
	listHeight := h * 0.6
	o.visible = int(listHeight / omniRowHeight)
	var run *omniRow
	ui.Overlay(c, func() {
		pop := omniPopup(c, "omnibar-results", p).Width(min(640, w-32)).AttachTo(box, ui.AnchorBottom, ui.AnchorTop).
			AttachEdgeMargin(16).MarginTop(17).Label("Search results")
		pointed := o.followPointer(pop)
		pop.Children(func() {
			ui.Scroll(c.Key("rows")).MaxHeight(listHeight).PaddingY(4).Children(func() {
				show := func(match func(omniRow) bool) {
					for i := range o.rows {
						if !match(o.rows[i]) {
							continue
						}
						if a.omnibarRow(c, p, &o.rows[i], pointed) {
							run = &o.rows[i]
						}
					}
				}
				in := func(section string) func(omniRow) bool {
					return func(r omniRow) bool { return r.section == section && r.kind != rowInvestigate }
				}
				has := func(section string) bool {
					for _, r := range o.rows {
						if in(section)(r) {
							return true
						}
					}
					return false
				}
				if has(sectionRecent) {
					omniHeading(c, p, sectionRecent).Padding(4, 12)
					show(in(sectionRecent))
				}
				if has(sectionLeading) {
					omniHeading(c, p, catKinds).Padding(4, 12)
					show(in(sectionLeading))
				}
				if o.searching() {
					a.omnibarSearchState(c, p)
					show(in(sectionResources))
				}
				for _, cat := range omniCategories {
					if has(cat) {
						omniHeading(c, p, cat).Padding(8, 12, 4, 12)
						show(in(cat))
					}
				}
				show(func(r omniRow) bool { return r.kind == rowInvestigate })
			})
			ui.Row(c).Gap(12).Padding(6, 12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				hint := func(text string) { ui.Text(c, text).FontSize(11).TextColor(p.Text3).SingleLine() }
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.CornerDownLeft()).FontSize(12).TextColor(p.Text3)
					hint("open")
				})
				hint("↑↓ navigate")
				hint("PgUp/PgDn page")
				hint("esc close")
			})
		})
		if pop.PressedOutside() {
			o.hide(false)
		}
	})
	o.reveal = false
	if run != nil {
		o.run(a, *run)
	}
}

// omnibarSearchState heads the objects found: how many, what the search did
// not cover, and why there are none.
func (a *App) omnibarSearchState(c *ui.Context, p *palette) {
	o := &a.omni
	ui.Row(c.Key("resources-head")).Padding(4, 12).AlignItems(ui.Center).Children(func() {
		omniHeading(c, p, sectionResources)
		ui.Box(c).Grow(1)
		switch {
		case o.fetching || (o.stale() && o.err == nil):
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		case o.err == nil && o.result.TotalMatched > o.result.Total:
			ui.Text(c, fmt.Sprintf("showing %d of %d", o.result.Total, o.result.TotalMatched)).FontSize(10).TextColor(p.Text3)
		}
	})
	note := o.note()
	if len(note) > 0 {
		ui.Row(c.Key("search-note")).Padding(6, 12).Gap(6).AlignItems(ui.Start).Children(func() {
			ui.Icon(c, lucide.Info()).FontSize(14).TextColor(p.Text3).Shrink(0)
			var act *omniNotePart
			ui.RichText(c).FontSize(12).TextColor(p.Text3).Wrap().Grow(1).Basis(0).MinWidth(0).Children(func() {
				for i := range note {
					n := note[i]
					ui.Text(c.Key(fmt.Sprint("note-", i)), cond(i > 0, " ", "")+n.text)
					if n.action == "" {
						continue
					}
					ui.Text(c.Key(fmt.Sprint("note-gap-", i)), " ")
					l := ui.Text(c.Key(fmt.Sprint("note-action-", i)), n.action).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(n.action)
					if l.Hovered() {
						l.Underline()
					}
					if l.Clicked() {
						act = &note[i]
					}
					ui.Text(c.Key(fmt.Sprint("note-suffix-", i)), n.suffix)
				}
			})
			if act == nil {
				return
			}
			if act.openList != nil {
				ref := *act.openList
				o.hide(true)
				a.openKindNamed(ref.Kind, ref.Group)
				return
			}
			o.addFilter(searchFilter{"kind", act.addKind})
			o.input.Focus(c)
		})
	}
	switch {
	case o.err != nil && !o.stale():
		ui.Row(c.Key("search-error")).Padding(8, 12).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning)
			ui.Text(c, "Search is unavailable right now.").FontSize(12).TextColor(p.Text2)
		})
	case o.current() && len(o.result.Hits) == 0:
		ui.Row(c.Key("search-empty")).Padding(8, 12).Gap(6).AlignItems(ui.Center).Children(func() {
			text := "No resources match."
			if len(note) > 0 {
				text = "No matches in what Radar searched."
			} else if f := o.free(); f != "" {
				text = "No resources match “" + f + "”."
			}
			ui.Text(c, text).FontSize(12).TextColor(p.Text3)
			if len(o.pillValues("ns")) > 0 && setLink(c, p, "omnibar-all-ns", "Remove namespace filter", false) {
				var keep []searchFilter
				for _, f := range o.pills {
					if f.key != "ns" {
						keep = append(keep, f)
					}
				}
				o.pills = keep
				o.input.Focus(c)
			}
		})
	}
}

func (a *App) omnibarRow(c *ui.Context, p *palette, r *omniRow, pointed bool) bool {
	o := &a.omni
	name := r.text
	switch r.kind {
	case rowResource:
		name = r.hit.Kind + " " + r.hit.Name
	case rowCommand:
		name = r.cmd.label
	case rowInvestigate:
		name = "Investigate " + r.text
	}
	row := ui.ButtonBase(c.Key(r.id)).Label(name).Row().Justify(ui.Start).Height(omniRowHeight).PaddingX(12).Gap(10).
		AlignItems(ui.Center).TabStop(false).Cursor(ui.CursorPointer).Shrink(0)
	if pointed && row.Hovered() && o.selected != r.id {
		o.selected, o.moved = r.id, true
	}
	if o.selected == r.id {
		row.Background(p.Selection).AccessSelected(true)
		if o.reveal {
			row.ScrollIntoView()
		}
	}
	if r.kind == rowInvestigate {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MarginTop(4)
	}
	row.Children(func() {
		icon := func(svg *ui.SVG, color ui.Color) {
			if svg == nil {
				ui.Box(c).Width(16).Shrink(0)
				return
			}
			ui.Icon(c, svg).FontSize(16).TextColor(color).Shrink(0)
		}
		switch r.kind {
		case rowResource:
			h := r.hit
			if r.section == sectionResources && o.stale() {
				row.Opacity(0.5)
			}
			icon(kindIcon(h.Kind, h.Group), p.Text3)
			markedText(c, p, h.Name, tokensAt(h.Matched, "name"), 14, p.Text)
			if h.SummaryContext != nil {
				if dot, ok := map[string]ui.Color{
					"healthy": p.Success, "degraded": p.Warning, "unhealthy": p.Error, "unknown": p.Text3,
				}[h.SummaryContext.Health]; ok {
					ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0).Label(h.SummaryContext.Health)
				}
			}
			ui.Row(c).Shrink(0).MaxWidth(290).Children(func() {
				markedText(c, p, h.Kind, tokensAt(h.Matched, "kind"), 12, p.Text3)
				if h.Namespace != "" {
					ui.Text(c, " · ").FontSize(12).TextColor(p.Text3).PreserveSpaces()
					markedText(c, p, h.Namespace, tokensAt(h.Matched, "namespace"), 12, p.Text3)
				}
			})
			if where := contentMatch(h.Matched); where != "" {
				ui.Text(c, where).FontSize(10).Italic().TextColor(p.Text3).Shrink(0)
			}
			if h.SummaryContext != nil && h.SummaryContext.IssueCount > 0 {
				ui.Box(c).Grow(1)
				ui.Text(c, plural(h.SummaryContext.IssueCount, "issue", "issues")).FontSize(10).FontWeight(500).TextColor(p.Warning).Shrink(0)
			}
		case rowCommand:
			tokens := strings.Fields(o.text)
			icon(r.cmd.icon, p.Text3)
			markedText(c, p, r.cmd.label, tokens, 14, p.Text)
			if r.cmd.sublabel != "" {
				markedText(c, p, r.cmd.sublabel, tokens, 12, p.Text3).MaxWidth(290)
			}
			if r.cmd.shortcut != "" {
				ui.Box(c).Grow(1)
				keyCap(c, p, r.cmd.shortcut, p.Elevated)
			}
		case rowInvestigate:
			icon(lucide.Sparkles(), p.AccentText)
			ui.Text(c, "Investigate “"+r.text+"”").FontSize(14).TextColor(p.Text).SingleLine().MinWidth(0)
			where := "as a question"
			if n := len(r.namespaces); n > 2 {
				where += fmt.Sprintf(" · in %d namespaces", n)
			} else if n > 0 {
				where += " · in " + strings.Join(r.namespaces, ", ")
			}
			ui.Text(c, where).FontSize(12).TextColor(p.Text3).SingleLine().MaxWidth(290).Shrink(0)
			ui.Box(c).Grow(1)
			ui.Icon(c, lucide.CornerDownLeft()).FontSize(12).TextColor(p.Text3).Shrink(0)
		}
	})
	return row.Clicked()
}
