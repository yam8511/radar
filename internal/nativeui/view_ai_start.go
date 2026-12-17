package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// The question composer and its resource picker
// (web/src/components/diagnose/QuestionComposer.tsx, ResourcePicker.tsx).

func (a *App) exampleLink(c *ui.Context, p *palette) {
	ui.Row(c.Key("example")).Gap(4).AlignItems(ui.Center).Children(func() {
		if homeLink(c, "See an example investigation", 12, p.AccentText).Clicked() {
			a.openAIRun(exampleRun())
		}
		ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(p.AccentText)
	})
}

func (a *App) aiHome(c *ui.Context, p *palette, width float32) {
	v := a.ai
	ag, _, _ := v.chosen()
	ui.Scroll(c.Key("home")).Fill().Children(func() {
		ui.Column(c).AlignItems(ui.Center).Padding(40, 24).Children(func() {
			ui.Column(c).Width(min(672, width-aiHistoryWidth-48)).Children(func() {
				name := orDefault(ag.Label, ag.Name)
				if !ag.Questions {
					a.aiPickOne(c, p, name)
					return
				}
				ui.Text(c, "What are you seeing?").FontSize(20).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "Describe a problem, or ask whether something looks right. "+name+
					" investigates it with Radar's read-only tools and shows what it found, with the evidence.").FontSize(14).TextColor(p.Text3).MarginTop(4)
				a.composerBox(c, p)
				a.loadSuggestions()
				a.composerSuggestions(c, p)
				ui.Row(c.Key("browse")).Gap(4).MarginTop(16).AlignItems(ui.Center).Children(func() {
					if homeLink(c, "Or pick a problem from Issues", 12, p.Text3).Clicked() {
						a.openView(viewIssues)
					}
					ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(p.Text3)
				})
				if v.exampleOffered() {
					ui.Box(c).MarginTop(12).Children(func() { a.exampleLink(c, p) })
				}
			})
		})
	})
}

// aiPickOne is the start page for an agent that takes no question of its own.
func (a *App) aiPickOne(c *ui.Context, p *palette, name string) {
	ui.Column(c).AlignItems(ui.Center).Gap(8).PaddingY(40).Children(func() {
		ui.Text(c, "Choose an investigation").FontSize(20).FontWeight(600).TextColor(p.Text)
		ui.Text(c, "Pick a problem from Issues, then choose Investigate to start a focused investigation with "+name+".").
			FontSize(14).TextColor(p.Text3).TextAlign(ui.Center).MaxWidth(448)
		if a.settingsButton(c.Key("browse"), "Browse issues", setBrand, false) {
			a.openView(viewIssues)
		}
		if a.ai.exampleOffered() {
			a.exampleLink(c, p)
		}
	})
}

func (a *App) composerBox(c *ui.Context, p *palette) {
	q := &a.ai.ask
	n := len([]rune(strings.TrimSpace(q.text)))
	ready := n > 0 && n <= maxQuestionLength && !a.ai.starting
	box := ui.Column(c.Key("composer")).MarginTop(16).Radius(8).Background(p.Surface).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.08)).
		Border(1, cond(q.input.Focused(c), p.Accent, p.Border))
	box.Children(func() {
		in := ui.TextAreaBase(c.Key("question"), &q.text).Lines(3, 3).FontSize(14).TextColor(p.Text).Padding(10, 12).
			Placeholder("e.g. checkout returns 502s since the last deploy\ne.g. is catalog's memory use normal?").PlaceholderColor(p.Text3).
			Label("What are you seeing?").Bind(&q.input).OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEnter || k.Mods&ui.Shift != 0 {
				return false
			}
			a.submitQuestion()
			return true
		})
		if q.focus {
			q.focus = false
			q.input.Focus(c)
		}
		if q.toEnd {
			q.toEnd = false
			end := len([]rune(q.text))
			in.SetTextSelection(end, end)
		}
		if in.Changed() {
			q.typed()
		}
		ui.Row(c.Key("chips")).Gap(6).Padding(8, 12).AlignItems(ui.Center).Wrap().BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			if q.pin != nil {
				if a.aiChip(c.Key("pin"), p, "About", q.pin.String(), "Unpin resource") {
					q.pin = nil
				}
			} else {
				a.composerScope(c, p, q)
			}
			// One group, so a narrow composer wraps it whole.
			ui.Row(c.Key("start")).Grow(1).Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Started within").FontSize(12).TextColor(p.Text3)
				ui.Row(c).Radius(6).Border(1, p.Border).Clip().Children(func() {
					for _, w := range aiLookBacks {
						on := orDefault(q.lookBack, defaultLookBack) == w
						b := ui.ButtonBase(c.Key(w)).Label("Started within "+w).Padding(2, 6).Cursor(ui.CursorPointer).AccessSelected(on)
						if on {
							b.Background(p.AccentMuted)
						} else if b.Hovered() {
							b.Background(p.Hover)
						}
						b.Children(func() { ui.Text(c, w).FontSize(12).TextColor(cond(on, p.AccentText, p.Text3)) })
						if b.Clicked() {
							q.lookBack = w
						}
					}
				})
				if a.settingsButton(c.Key("investigate"), cond(a.ai.starting, "Starting…", "Investigate"), setBrand, !ready) {
					a.submitQuestion()
				}
			})
		})
		note := func(s string) {
			ui.Text(c, s).FontSize(11).TextColor(p.Text3).Padding(6, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
		}
		if n > maxQuestionLength {
			note(fmt.Sprintf("Questions can be up to %d characters; this one has %d.", maxQuestionLength, n))
		}
		if q.dropped && q.pin == nil && q.nss == nil {
			note("The cluster changed, so the pinned resource and chosen namespaces were cleared. Your words are kept.")
		}
		if q.picker.open && q.pin == nil {
			a.resourcePicker(c, p, q)
		}
	})
}

// typed opens the picker for an "@" that stands alone; one inside a word, as
// in an email or an image digest, is text.
func (q *aiComposer) typed() {
	if q.pin != nil || q.picker.open {
		return
	}
	blank := func(s string) bool { return s == "" || strings.ContainsAny(s, " \n\t") }
	for i, r := range q.text {
		if r != '@' {
			continue
		}
		before, after := q.text[:i], q.text[i+1:]
		if blank(before[max(len(before)-1, 0):]) && blank(after[:min(len(after), 1)]) {
			q.text = before + after
			q.picker = aiPicker{open: true, focus: true}
			return
		}
	}
}

// aiChip states what the question carries, with a button that takes it away.
func (a *App) aiChip(c *ui.Context, p *palette, lead, text, remove string) bool {
	gone := false
	ui.Row(c).Gap(4).Padding(2, 8).Radius(6).AlignItems(ui.Center).Background(p.Elevated).Border(1, p.Border).Children(func() {
		if lead != "" {
			ui.Text(c, lead).FontSize(12).TextColor(p.Text3)
			ui.Text(c, text).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().MaxWidth(360)
		} else {
			ui.Text(c, text).FontSize(12).TextColor(p.Text2).SingleLine().MaxWidth(240)
		}
		if remove != "" {
			gone = a.smallIcon(c, lucide.X(), remove, p.Text3)
		}
	})
	return gone
}

func (a *App) composerScope(c *ui.Context, p *palette, q *aiComposer) {
	nss, tooMany := a.startIn()
	ui.Text(c, "Start in").FontSize(12).TextColor(p.Text3)
	if len(nss) == 0 {
		label := "All namespaces"
		if tooMany > 0 {
			label += fmt.Sprintf(" (%d selected)", tooMany)
		}
		a.aiChip(c.Key("ns-all"), p, "", label, "")
	}
	for _, ns := range nss {
		if a.aiChip(c.Key("ns:"+ns), p, "", ns, "Remove namespace "+ns) {
			rest := slices.DeleteFunc(slices.Clone(nss), func(x string) bool { return x == ns })
			q.nss = &rest
		}
	}
	dashed := func(key, label string, icon *ui.SVG) ui.Element {
		b := ui.ButtonBase(c.Key(key)).Label(label).Row().Gap(4).Padding(2, 8).Radius(6).AlignItems(ui.Center).
			Border(1, p.Border).BorderStyle(ui.BorderDashed).Cursor(ui.CursorPointer)
		b.Children(func() {
			color := cond(b.Hovered(), p.Text, p.Text3)
			if icon != nil {
				ui.Icon(c, icon).FontSize(12).TextColor(color)
			}
			ui.Text(c, label).FontSize(12).TextColor(color)
		})
		return b
	}
	var rest []string
	if len(nss) < maxStartNamespaces {
		for _, ns := range a.namespaces {
			if !slices.Contains(nss, ns) {
				rest = append(rest, ns)
			}
		}
	}
	if len(rest) > 0 {
		add := dashed("ns-add", "+ namespace", nil)
		if add.Clicked() {
			q.nsMenu = !q.nsMenu
		}
		if q.nsMenu {
			ui.PopoverBase(c.Key("ns-add-menu"), add, &q.nsMenu, func(panel ui.Element) {
				popupPanel(panel, p, 240, "Add a namespace to start in").MaxHeight(280).Children(func() {
					ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
						for _, ns := range rest {
							if menuRow(c.Key(ns), p, ns, false) {
								next := append(slices.Clone(nss), ns)
								q.nss, q.nsMenu = &next, false
							}
						}
					})
				})
			})
		}
	}
	if dashed("pin-add", "Pin a resource", lucide.AtSign()).Clicked() {
		q.picker = aiPicker{open: !q.picker.open, focus: true}
	}
}

func (a *App) resourcePicker(c *ui.Context, p *palette, q *aiComposer) {
	pk := &q.picker
	if wait := pk.search(a, c.Now()); wait > 0 {
		c.After(wait)
	}
	hits := pk.hits()
	pk.active = min(pk.active, max(len(hits)-1, 0))
	closePicker := func() {
		pk.gen++
		q.picker = aiPicker{gen: pk.gen}
		q.focus = true
	}
	pick := func(h SearchHit) {
		q.pin = &aiPin{h.Kind, h.Group, h.Namespace, h.Name}
		closePicker()
	}
	ui.Column(c.Key("picker")).Padding(8, 12).Gap(4).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
		in := ui.TextInputBase(c.Key("picker-query"), &pk.query).FontSize(14).TextColor(p.Text).Padding(5, 8).Radius(6).Background(p.Elevated).
			Border(1, cond(pk.input.Focused(c), p.Accent, p.Border)).Placeholder("Search resources by name, kind:Deployment, ns:shop…").PlaceholderColor(p.Text3).
			Label("Search for a resource to pin").Bind(&pk.input).OnTextKey(func(k ui.TextKey) bool {
			switch k.Key {
			case ui.KeyEscape:
				closePicker()
			case ui.KeyDown, ui.KeyUp:
				if n := len(hits); n > 0 {
					pk.active = (pk.active + cond(k.Key == ui.KeyDown, 1, n-1)) % n
				}
			case ui.KeyEnter:
				if len(hits) > 0 {
					pick(hits[pk.active])
				}
			default:
				return false
			}
			return true
		})
		if pk.focus {
			pk.focus = false
			pk.input.Focus(c)
		}
		if in.Changed() {
			pk.typed, pk.active = c.Now(), 0
			c.After(pickerDebounce)
		}
		for i, h := range hits {
			row := ui.ButtonBase(c.Key(fmt.Sprint("hit:", i))).Label(h.Name).Row().Justify(ui.Start).Gap(8).Padding(4, 8).Radius(4).
				AlignItems(ui.Baseline).Cursor(ui.CursorPointer).AccessSelected(i == pk.active)
			if i == pk.active || row.Hovered() {
				row.Background(p.Hover)
			}
			row.Children(func() {
				ui.Text(c, h.Name).FontSize(14).TextColor(p.Text).SingleLine().MinWidth(0)
				ui.Text(c, joinParts(" · ", aiKindLabel(h.Kind, h.Group), h.Namespace)).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
			})
			if row.Clicked() {
				pick(h)
			}
		}
		if pk.current() {
			a.pickerNotes(c, p, pk, len(hits) == 0)
		}
		ui.Text(c, "Pinning starts the investigation at that resource, and lets you apply a fix from it.").FontSize(11).TextColor(p.Text3)
	})
}

func (a *App) pickerNotes(c *ui.Context, p *palette, pk *aiPicker, none bool) {
	again := func() bool { return homeLink(c, "Try again", 12, p.Text).Clicked() }
	if pk.err != nil || pk.result == nil {
		if !pk.loading {
			ui.Row(c.Key("picker-error")).Gap(8).Padding(4, 8).Children(func() {
				ui.Text(c, "Couldn't search resources.").FontSize(12).TextColor(p.Text2)
				if again() {
					pk.fetch(a)
				}
			})
		}
		return
	}
	var parts []string
	for _, part := range searchNote(pk.result.Coverage, pk.result.Hits, pk.query, pk.spent) {
		parts = append(parts, part.text)
	}
	if none && !pk.loading {
		ui.Text(c, cond(len(parts) > 0, "No matches in what Radar searched.", "No matching resources.")).FontSize(12).TextColor(p.Text3).Padding(4, 8)
	}
	if len(parts) > 0 {
		ui.Row(c.Key("picker-note")).Gap(6).Padding(4, 8).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, strings.Join(parts, " ")).FontSize(11).TextColor(p.Text3).Shrink(1).MinWidth(0)
			if pk.spent && pk.result.loading() && again() {
				pk.since, pk.spent = c.Now(), false
				pk.fetch(a)
			}
		})
	}
}

func (a *App) composerSuggestions(c *ui.Context, p *palette) {
	q := &a.ai.ask
	list := q.suggestions()
	if len(list) == 0 {
		return
	}
	ui.Column(c.Key("suggestions")).MarginTop(20).Gap(6).Children(func() {
		ui.Text(c, "From what Radar sees now").FontSize(12).FontWeight(500).TextColor(p.Text3)
		ui.Column(c).Radius(8).Clip().Background(p.Surface).Border(1, p.Border).Children(func() {
			for i, s := range list {
				row := ui.ButtonBase(c.Key(s.key)).Label(s.title+", "+s.where).Row().Justify(ui.Start).Gap(10).Padding(8, 12).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if i > 0 {
					row.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
				}
				over := row.Hovered()
				if over {
					row.Background(p.Hover)
				}
				row.Children(func() {
					icon := lucide.TriangleAlert()
					if s.severity == issuesapi.SeverityCritical {
						icon = lucide.OctagonAlert()
					}
					ui.Icon(c, icon).FontSize(16).TextColor(severityColor(p, s.severity)).Shrink(0)
					ui.Text(c, s.title).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Shrink(0)
					ui.Text(c, s.where).FontSize(14).TextColor(p.Text3).SingleLine().Grow(1).Basis(0).MinWidth(0)
					if over {
						ui.Text(c, "Use").FontSize(12).TextColor(p.Text2)
					}
					ui.Icon(c, lucide.CornerDownLeft()).FontSize(14).TextColor(p.Text3).Shrink(0)
				})
				if row.Clicked() {
					// Words already typed are the question; the row then only says where to start.
					if strings.TrimSpace(q.text) == "" {
						q.text = s.question
					}
					nss := slices.Clone(s.namespaces)
					q.pin, q.nss, q.focus, q.toEnd = s.pin, &nss, true, true
				}
			}
		})
	})
}
