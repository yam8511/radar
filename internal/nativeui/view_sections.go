package nativeui

import (
	"fmt"
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) overviewSection(c *ui.Context, d *detailState, s Section) {
	if s.empty() {
		return
	}
	p := a.pal()
	if al := s.Alert; al != nil {
		if al.UnlessIssues && d.facts != nil && len(d.facts.issues.data.Issues) > 0 {
			return
		}
		overviewAlert(c, p, al)
		return
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		if s.Title != "" {
			ui.Text(c, s.Title).Bold().TextColor(p.Text2).FontSize(13)
		}
		if s.Note != "" {
			setHint(c, p, s.Note)
		}
		for i, f := range s.Fields {
			a.factRow(c.Key(fmt.Sprint("f", i)), p, f, 14)
		}
		if s.Progress != nil {
			progressBar(c, p, s.Progress)
		}
		chips(c, s.Tags)
		for _, l := range s.Lines {
			ui.Row(c).Padding(6, 10).Radius(6).Background(p.Elevated).Children(func() { setSmall(c, p, l) })
		}
		for i, x := range s.Cards {
			a.overviewCard(c.Key(fmt.Sprint("card", i)), p, x)
		}
		if s.Grid != nil && len(s.Grid.Rows) > 0 {
			a.miniGrid(c, p, s.Grid)
		}
		codeBlock(c, p, s.Code)
		for _, n := range s.Nested {
			a.nestedValue(c.Key("n/"+n.Name), p, d, s.Title+"/"+n.Name, n.Name, n.Value)
		}
	})
}

func overviewAlert(c *ui.Context, p *palette, al *Alert) {
	ink := cond(al.Tone == ToneNeutral, p.Info, toneInk(p, al.Tone))
	icon := lucide.Info()
	switch al.Tone {
	case ToneHealthy:
		icon = lucide.CircleCheck()
	case ToneDegraded, ToneAlert, ToneUnhealthy:
		icon = lucide.TriangleAlert()
	}
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.1)).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, al.Title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().Selectable()
			if al.Text != "" {
				setSmall(c, p, al.Text)
			}
			for _, t := range al.Items {
				setSmall(c, p, "• "+t)
			}
		})
	})
}

func (a *App) factRow(c *ui.Context, p *palette, f Field, size float32) {
	ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, f.Label).Width(140).Shrink(0).FontSize(size).TextColor(p.Text3).Wrap()
		switch {
		case f.Ref != nil:
			a.factLink(c, p, f.Value, *f.Ref, size)
		case f.Badge || f.Tone != ToneNeutral && !f.Ink:
			statusTag(c, f.Value, f.Tone)
		default:
			t := ui.Text(c, f.Value).Selectable().Grow(1).Basis(0).MinWidth(0).FontSize(size).Wrap()
			t.TextColor(cond(f.Ink && f.Tone != ToneNeutral, toneInk(p, f.Tone), p.Text))
			if f.Mono {
				t.Font(fontMono)
			}
		}
	})
}

func (a *App) factLink(c *ui.Context, p *palette, label string, r Ref, size float32) {
	l := ui.Text(c, label).FontSize(size).Grow(1).Basis(0).MinWidth(0).Wrap().Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Focusable().Label("Open " + r.Kind + " " + r.Name).TextColor(p.AccentText)
	if l.Hovered() {
		l.Underline()
	}
	if l.Clicked() {
		a.followRef(r)
	}
}

func progressBar(c *ui.Context, p *palette, b *Progress) {
	ui.Column(c).Gap(4).Children(func() {
		if b.Left != "" || b.Right != "" {
			ui.Row(c).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, b.Left).FontSize(12).TextColor(p.Text3)
				ui.Text(c, b.Right).FontSize(12).TextColor(p.Text3)
			})
		}
		ui.Row(c).Height(8).Radius(4).Background(p.Hover).ClipX().Children(func() {
			if b.Pct > 0 {
				ui.Row(c).Height(8).Radius(4).WidthPercent(float32(min(100, b.Pct))).Background(toneInk(p, b.Tone))
			}
		})
		if b.Note != "" {
			ui.Text(c, b.Note).FontSize(12).TextColor(p.Text3).AlignSelf(ui.Center)
		}
	})
}

func chips(c *ui.Context, tags []string) {
	if len(tags) == 0 {
		return
	}
	ui.Row(c).Wrap().Gap(6).Children(func() {
		for _, t := range tags {
			display.Tag(c, t, display.TagProps{Size: theme.Small})
		}
	})
}

func codeBlock(c *ui.Context, p *palette, code string) {
	if code == "" {
		return
	}
	ui.Column(c).Padding(8, 10).Radius(6).Background(p.Elevated).MinWidth(0).Children(func() {
		ui.Text(c, code).FontSize(12).Font(fontMono).TextColor(p.Text2).Wrap().Selectable()
	})
}

func (a *App) overviewCard(c *ui.Context, p *palette, x Card) {
	ui.Column(c).Gap(6).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
		if x.Title != "" || x.Badge != "" || x.Sub != "" || len(x.Marks) > 0 {
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
				switch {
				case x.Ref != nil:
					l := ui.Text(c, x.Title).FontSize(13).FontWeight(500).TextColor(p.AccentText).Cursor(ui.CursorPointer).
						Role(ui.RoleButton).Focusable().Label("Open " + x.Ref.Kind + " " + x.Ref.Name)
					if l.Clicked() {
						a.followRef(*x.Ref)
					}
				case x.Title != "":
					ui.Text(c, x.Title).FontSize(13).FontWeight(500).TextColor(p.Text).Selectable()
				}
				statusTag(c, x.Badge, x.Tone)
				for _, m := range x.Marks {
					if m.Hue != "" {
						hued(c, m.Text, m.Hue)
					} else {
						statusTag(c, m.Text, m.Tone)
					}
				}
				if x.Sub != "" {
					ui.Text(c, x.Sub).FontSize(12).TextColor(p.Text3).Selectable()
				}
			})
		}
		for i, f := range x.Fields {
			a.factRow(c.Key(fmt.Sprint("f", i)), p, f, 12)
		}
		for _, l := range x.Lines {
			setSmall(c, p, l)
		}
		chips(c, x.Tags)
		if x.Code != "" {
			ui.Text(c, x.Code).FontSize(12).Font(fontMono).TextColor(p.Text2).Wrap().Selectable()
		}
	})
}

// miniGrid lays out a few rows in columns. It is not a Table: sections are
// short, and they scroll with the rest of the overview.
func (a *App) miniGrid(c *ui.Context, p *palette, g *Grid) {
	ui.Column(c).Radius(6).Border(1, p.Border).ClipX().Children(func() {
		ui.Row(c).Padding(6, 10).Gap(12).Background(p.Elevated).Children(func() {
			for _, col := range g.Columns {
				ui.Text(c, col).FontSize(12).Bold().TextColor(p.Text2).Grow(1).Basis(0).MinWidth(0).SingleLine()
			}
		})
		for i, row := range g.Rows {
			ui.Row(c.Key(i)).Padding(6, 10).Gap(12).AlignItems(ui.Start).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				for j, cell := range row {
					at := [2]int{i, j}
					tone := g.Badges[at]
					if g.Tones != nil && j == g.ToneCol && i < len(g.Tones) {
						tone = g.Tones[i]
					}
					ui.Row(c.Key(j)).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
						switch ref, linked := g.Links[at]; {
						case linked:
							a.factLink(c, p, cell, ref, 12)
						case tone != ToneNeutral:
							statusTag(c, cell, tone)
						default:
							ui.Text(c, cell).Selectable().FontSize(12).Wrap().MinWidth(0).TextColor(p.Text)
							if g.Copy[at] {
								copyValue(c, cell, g.CopyBrief)
							}
						}
					})
				}
			})
		}
	})
}

// nestedValue unfolds an object or a list of them, one level at a time.
func (a *App) nestedValue(c *ui.Context, p *palette, d *detailState, path, name string, v any) {
	count := ""
	switch t := v.(type) {
	case []any:
		count = fmt.Sprintf("(%d items)", len(t))
	case map[string]any:
		count = fmt.Sprintf("(%d fields)", len(t))
	}
	open := d.open[path]
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		row := ui.ButtonBase(c).Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(name)
		row.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
			ui.Text(c, name).FontSize(13).FontWeight(500).TextColor(p.Text2)
			ui.Text(c, count).FontSize(12).TextColor(p.Text3)
		})
		if row.Clicked() {
			if d.open == nil {
				d.open = map[string]bool{}
			}
			d.open[path] = !open
		}
		if !open {
			return
		}
		ui.Column(c).Gap(4).MarginLeft(18).MinWidth(0).Children(func() {
			child := func(name string, v any) {
				if isNested(v) {
					a.nestedValue(c.Key(name), p, d, path+"/"+name, name, v)
					return
				}
				a.factRow(c.Key(name), p, Field{Label: name, Value: plainValue(v)}, 12)
			}
			switch t := v.(type) {
			case []any:
				for i, x := range t {
					child(fmt.Sprintf("[%d]", i), x)
				}
			case map[string]any:
				keys := slices.Sorted(maps.Keys(t))
				for _, deep := range []bool{false, true} {
					for _, k := range keys {
						if isNested(t[k]) == deep {
							child(fieldName(k), t[k])
						}
					}
				}
			}
		})
	})
}
