package nativeui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// How the CloudNativePG summaries are written: titled blocks of labelled
// rows, each row some lines of text whose parts carry their own color, link
// and tooltip. A summary is data until pgHABlocks draws it.

type pgHAShade int

const (
	shadeText pgHAShade = iota
	shadeDim
	shadeFaint
	shadeGood
	shadeWarn
	shadeBad
)

type pgHARun struct {
	Text  string
	Shade pgHAShade
	Mono  bool
	Tip   string
	Ref   *veleroRef
	Do    func()
}

type pgHALine struct {
	Runs  []pgHARun
	Small bool
	Dot   *fact
	Badge *fact  // a status badge before the text
	Also  string // a second badge, of what needs a look
}

type pgHARow struct {
	Label string
	Link  *pgHARun // a label that links, or is in mono
	Lines []pgHALine
	Draw  func(c *ui.Context)
}

type pgHABlock struct {
	Title string
	Hint  string // beside the title, small
	Rows  []pgHARow
	Draw  func(c *ui.Context)
}

func pgHAShadeOf(f fact) pgHAShade {
	switch {
	case f.Unknown:
		return shadeFaint
	case f.Tone == ToneHealthy:
		return shadeGood
	case f.Tone == ToneDegraded, f.Tone == ToneAlert:
		return shadeWarn
	case f.Tone == ToneUnhealthy:
		return shadeBad
	}
	return shadeText
}

func pgHAInk(p *palette, s pgHAShade) ui.Color {
	switch s {
	case shadeDim:
		return p.Text2
	case shadeFaint:
		return p.Text3
	case shadeGood:
		return p.Success
	case shadeWarn:
		return p.Warning
	case shadeBad:
		return p.Error
	}
	return p.Text
}

func pgTxt(s string) pgHARun   { return pgHARun{Text: s} }
func pgDim(s string) pgHARun   { return pgHARun{Text: s, Shade: shadeDim} }
func pgFaint(s string) pgHARun { return pgHARun{Text: s, Shade: shadeFaint} }
func pgMono(s string) pgHARun  { return pgHARun{Text: s, Mono: true} }

func pgWarn(s string) pgHARun { return pgHARun{Text: s, Shade: shadeWarn} }

// pgTo links to an object by its name, or by label when one is given.
func pgTo(kind, group, ns, name, label string) pgHARun {
	return pgHARun{Text: orDefault(label, name), Mono: label == "", Ref: &veleroRef{Kind: kind, Group: group, Namespace: ns, Name: name}}
}

func pgDo(label string, do func()) pgHARun { return pgHARun{Text: label, Do: do} }

func pgLine(runs ...pgHARun) pgHALine { return pgHALine{Runs: runs} }

// pgNote is the small print under a value.
func pgNote(s string) pgHALine { return pgHALine{Runs: []pgHARun{pgFaint(s)}, Small: true} }

func pgRow(label string, lines ...pgHALine) pgHARow { return pgHARow{Label: label, Lines: lines} }

// pgFactLine is a fact's text with its age; the source and the moment are on
// hover.
func pgFactLine(f fact) pgHALine {
	tip := []string{}
	if !f.At.IsZero() {
		tip = append(tip, f.At.UTC().Format("Mon, 02 Jan 2006 15:04:05 UTC"))
	}
	for _, s := range []string{f.Source, f.Detail} {
		if s != "" {
			tip = append(tip, s)
		}
	}
	l := pgLine(pgHARun{Text: f.Text, Shade: pgHAShadeOf(f), Tip: strings.Join(tip, " · ")})
	if !f.At.IsZero() {
		l.Runs = append(l.Runs, pgHARun{Text: cond(f.Text != "", " · ", "") + ago(f.At), Shade: shadeDim, Tip: l.Runs[0].Tip})
	}
	return l
}

// pgFactRow is a fact with its source written beneath.
func pgFactRow(label string, f fact) pgHARow {
	r := pgRow(label, pgFactLine(f))
	if f.Source != "" {
		r.Lines = append(r.Lines, pgNote(f.Source))
	}
	return r
}

// pgAgo is a timestamp as an age, or missing when the object reports none.
func pgAgo(at, missing string) pgHALine {
	t := parseTime(at)
	if t.IsZero() {
		return pgLine(pgFaint(orDefault(missing, "Not reported")))
	}
	return pgFactLine(fact{At: t})
}

func pgOr(value, missing string) pgHALine {
	if value == "" {
		return pgLine(pgFaint(missing))
	}
	return pgLine(pgTxt(value))
}

// pgHAText is every word of some blocks, for tests and for copying.
func pgHAText(blocks []pgHABlock) string {
	var b strings.Builder
	for _, k := range blocks {
		b.WriteString("# " + k.Title + "\n")
		for _, r := range k.Rows {
			if r.Link != nil {
				b.WriteString(r.Link.Text)
			}
			b.WriteString(r.Label + ": ")
			for _, l := range r.Lines {
				if l.Badge != nil {
					b.WriteString("[" + l.Badge.Text + "]")
					if l.Also != "" {
						b.WriteString(" [" + l.Also + "]")
					}
				}
				for _, x := range l.Runs {
					b.WriteString(x.Text)
				}
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}

func (a *App) pgHADrawLine(c *ui.Context, p *palette, l pgHALine) {
	size := cond[float32](l.Small, 12, 13)
	para := func(c *ui.Context) {
		e := ui.RichText(c).FontSize(size).LineHeight(1.45).TextColor(p.Text).Wrap().MinWidth(0)
		linked := false
		for _, r := range l.Runs {
			linked = linked || r.Ref != nil || r.Do != nil
		}
		if !linked {
			e.Selectable()
		}
		e.Children(func() {
			for i, r := range l.Runs {
				if r.Text == "" {
					continue
				}
				t := ui.Text(c.Key(i), r.Text)
				if r.Mono {
					t.Font(fontMono)
				}
				if r.Tip != "" {
					t.Tooltip(r.Tip)
				}
				if r.Ref == nil && r.Do == nil {
					t.TextColor(pgHAInk(p, r.Shade))
					continue
				}
				t.TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(r.Text)
				if t.Hovered() {
					t.Underline()
				}
				if t.Clicked() {
					if r.Do != nil {
						r.Do()
					} else {
						a.openRef(r.Ref.Kind, r.Ref.Group, r.Ref.Namespace, r.Ref.Name)
					}
				}
			}
		})
	}
	if l.Dot == nil && l.Badge == nil {
		para(c)
		return
	}
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		if l.Dot != nil {
			cnpgDot(c, p, *l.Dot).MarginTop(5)
		}
		if l.Badge != nil {
			webBadge(c, l.Badge.Text, l.Badge.Tone)
			if l.Also != "" {
				webBadge(c, l.Also, ToneDegraded)
			}
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { para(c) })
	})
}

// pgHARows are labelled rows, the label in a column of its own.
func (a *App) pgHARows(c *ui.Context, p *palette, rows []pgHARow) {
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		for i, r := range rows {
			ui.Row(c.Key(i)).Gap(16).AlignItems(ui.Start).MinWidth(0).Children(func() {
				if r.Label != "" || r.Link != nil {
					ui.Column(c).Width(152).Shrink(0).MinWidth(0).Children(func() {
						if r.Link != nil {
							a.pgHADrawLine(c, p, pgLine(*r.Link))
							return
						}
						ui.Text(c, r.Label).FontSize(13).LineHeight(1.45).TextColor(p.Text3).Wrap()
					})
				}
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					for j, l := range r.Lines {
						a.pgHADrawLine(c.Key(j), p, l)
					}
					if r.Draw != nil {
						r.Draw(c.Key("draw"))
					}
				})
			})
		}
	})
}

// pgHABlocks draws cards on the object's own page, and plain sections in the
// drawer: never a card inside the drawer.
func (a *App) pgHABlocks(c *ui.Context, p *palette, framed bool, blocks []pgHABlock) {
	for i, b := range blocks {
		if len(b.Rows) == 0 && b.Draw == nil {
			continue
		}
		body := func() {
			if len(b.Rows) > 0 {
				a.pgHARows(c, p, b.Rows)
			}
			if b.Draw != nil {
				b.Draw(c.Key("more"))
			}
		}
		k := c.Key("block" + b.Title + string(rune('0'+i)))
		if framed {
			var hint func()
			if b.Hint != "" {
				hint = func() { small(c, b.Hint, p.Text3) }
			}
			cnpgCard(k, p, b.Title, hint, body)
			continue
		}
		ui.Column(k).Gap(8).MinWidth(0).Children(func() {
			if b.Title != "" {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, b.Title).FontSize(13).FontWeight(600).TextColor(p.Text2)
					if b.Hint != "" {
						small(c, b.Hint, p.Text3)
					}
				})
			}
			body()
		})
	}
}

// pgHAFold is a section that opens on its title; summary says what is inside,
// and one that needs attention starts open.
func (a *App) pgHAFold(c *ui.Context, p *palette, d *detailState, key, title, summary string, attention bool, body func()) {
	// The stored flag is whether the user turned it from how it starts.
	open := d.open[key] != attention
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c).Row().Gap(8).Justify(ui.Start).AlignItems(ui.Start).MinWidth(0).Cursor(ui.CursorPointer).Label(title)
		b.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3).Shrink(0).MarginTop(2)
			ui.RichText(c, ui.Span{Text: title, Weight: 600, Color: p.Text}, ui.Span{Text: cond(summary != "", "   "+summary, ""), Color: cond(attention, p.Warning, p.Text3)}).
				FontSize(13).LineHeight(1.45).Wrap().Grow(1).Basis(0).MinWidth(0)
		})
		if b.Clicked() {
			d.flip(key)
		}
		if open {
			body()
		}
	})
}

func pgHAPDBProtection(i cnpgsvc.CNPGHAPDB) string {
	switch i.Protection {
	case "expected":
		return " — expected. CloudNativePG holds the primary in place; when its node is cordoned or drained, the operator first tries to switch over to a ready standby on a schedulable node. Radar can't see replication state, so it can't confirm that a switchover will succeed."
	case "singleInstance":
		return " — a drain of this instance's node waits: there is no standby. For planned maintenance use spec.nodeMaintenanceWindow with reusePVC: true and expect downtime until the node returns."
	case "blocking":
		return " — not the normal idle state (" + orDefault(i.ProtectionReason, "unknown") + "); a drain of the primary's node may stall."
	}
	return ""
}

// pgHASmall and pgHACode are small and mono for text that may take several
// lines; those two stay on one whatever is set after them.
func pgHASmall(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(12).LineHeight(1.45).TextColor(color).Wrap().MinWidth(0)
}

func pgHACode(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(color).Wrap().MinWidth(0)
}
