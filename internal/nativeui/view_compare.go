package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The A and B colors of the web UI's compare flow (blue-400, emerald-400),
// one place for the chips, pills and tray slots.
type sideTone struct {
	chip, chipText, border, fill ui.Color
}

var sideTones = map[byte]sideTone{
	'a': {chip: ui.RGB(0x60, 0xA5, 0xFA).Alpha(0.9), chipText: ui.RGB(0x17, 0x25, 0x54), border: ui.RGB(0x60, 0xA5, 0xFA).Alpha(0.4), fill: ui.RGB(0x3B, 0x82, 0xF6).Alpha(0.1)},
	'b': {chip: ui.RGB(0x34, 0xD3, 0x99).Alpha(0.9), chipText: ui.RGB(0x02, 0x2C, 0x22), border: ui.RGB(0x34, 0xD3, 0x99).Alpha(0.4), fill: ui.RGB(0x10, 0xB9, 0x81).Alpha(0.1)},
}

func sideLabel(side byte) string { return strings.ToUpper(string(side)) }

// compareGradient is the thin blue-to-emerald rule the web UI draws over
// the comparison and its tray.
func compareGradient(c *ui.Context, p *palette) {
	ui.Row(c).Height(2).Shrink(0).Children(func() {
		ui.Box(c).Grow(1).Basis(0).Background(sideTones['a'].chip.Alpha(0.7))
		ui.Box(c).Grow(1).Basis(0).Background(p.Accent.Alpha(0.4))
		ui.Box(c).Grow(1).Basis(0).Background(sideTones['b'].chip.Alpha(0.7))
	})
}

func sideChip(c *ui.Context, side byte, failed, faded bool) {
	t := sideTones[side]
	bg, fg := t.chip, t.chipText
	if failed {
		bg, fg = ui.RGB(0xF8, 0x71, 0x71).Alpha(0.9), ui.RGB(0x45, 0x0A, 0x0A)
	}
	if faded {
		bg = bg.Alpha(0.45)
	}
	ui.Box(c).Size(16, 16).Shrink(0).Radius(4).Background(bg).Center().Children(func() {
		ui.Text(c, sideLabel(side)).FontSize(10).Bold().TextColor(fg)
	})
}

// refText is a namespace/name with the namespace dimmed, as the web UI's
// pills write it.
func refText(c *ui.Context, p *palette, r compareRef, color ui.Color) {
	ui.Row(c).MinWidth(0).Shrink(1).Children(func() {
		if r.Namespace != "" {
			ui.Text(c, r.Namespace+"/").FontSize(12).Font(fontMono).TextColor(color.Alpha(0.6)).SingleLine().Shrink(0)
		}
		ui.Text(c, r.Name).FontSize(12).Font(fontMono).TextColor(color).SingleLine().TruncateMiddle().MinWidth(0)
	})
}

func (a *App) comparePage(c *ui.Context, tk *theme.Tokens) {
	v := a.rcmp
	p := a.pal()
	if v == nil {
		ui.Column(c).Fill().Center().Gap(12).Children(func() {
			ui.Text(c, "This compare link is missing required parameters.").FontSize(14).TextColor(p.Text2)
			if a.brandButton(c, "Back to resources") {
				a.page = ""
			}
		})
		return
	}
	ui.Column(c).Fill().Background(p.Base).Children(func() {
		compareGradient(c, p)
		a.compareHeader(c, v)
		a.compareBanners(c, v)
		ui.Column(c).Grow(1).Basis(0).MinHeight(0).Padding(12).Children(func() {
			if !v.settled && !(v.aDone && v.bDone) {
				ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
					feedback.Spin(c, feedback.SpinProps{}, nil)
					ui.Text(c, "Loading resources…").FontSize(12).TextColor(p.Text2)
				})
				return
			}
			ui.Box(c).Grow(1).Basis(0).MinHeight(0).Radius(8).Border(1, p.Border).Clip().Children(func() {
				editor.DiffView(c.Key("compare-diff"), v.diff).Fill()
			})
		})
	})
}

func (a *App) compareHeader(c *ui.Context, v *compareView) {
	p := a.pal()
	ui.Row(c).Shrink(0).Wrap().Gap(12).AlignItems(ui.Center).Padding(10, 16).
		Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Icon(c, lucide.GitCompare()).FontSize(20).TextColor(p.Accent)
		ui.Row(c).Gap(4).AlignItems(ui.Baseline).Shrink(0).Children(func() {
			ui.Text(c, "Compare").FontSize(14).FontWeight(600).TextColor(p.Text)
			ui.Text(c, "·").FontSize(14).TextColor(p.Text3)
			ui.Text(c, v.item.Kind).FontSize(14).FontWeight(500).TextColor(p.Text2)
		})
		ui.Row(c).Grow(1).MinWidth(288).Gap(8).AlignItems(ui.Center).Children(func() {
			a.comparePill(c, v, 'a', v.a, v.aErr)
			swap := ui.ButtonBase(c.Key("swap")).Label("Swap A and B").Padding(6).Radius(8).Cursor(ui.CursorPointer).Tooltip("Swap A and B")
			if swap.Hovered() {
				swap.Background(p.Elevated)
			}
			swap.Children(func() { ui.Icon(c, lucide.ArrowLeftRight()).FontSize(14).TextColor(p.Text3) })
			if swap.Clicked() {
				a.swapCompare()
			}
			a.comparePill(c, v, 'b', v.b, v.bErr)
		})
		ui.Row(c).Gap(4).Shrink(0).Children(func() {
			changed := false
			changed = a.compareToggle(c, &v.rawMetadata, lucide.Sparkles(), "Raw metadata", "Keep server-assigned noise (uid, resourceVersion, managedFields, last-applied)") || changed
			changed = a.compareToggle(c, &v.specOnly, lucide.FileCode2(), "Spec only", "Drop status fields from both sides") || changed
			diffOnly := !v.showUnchanged
			if a.compareToggle(c, &diffOnly, lucide.FileText(), "Diff only", "Collapse unchanged regions") {
				v.showUnchanged, changed = !diffOnly, true
			}
			changed = a.compareToggle(c, &v.unified, lucide.Rows(), "Unified", "Switch between side-by-side and single-column") || changed
			if changed {
				v.refresh()
			}
		})
		ui.Box(c).Width(1).Height(20).Shrink(0).Background(p.Border)
		if action.ActionIcon(c.Key("close"), lucide.X(), action.ActionIconProps{Title: "Close"}).Clicked() {
			a.closeCompare()
		}
	})
}

// comparePill names one side; a click on it picks another object for it.
func (a *App) comparePill(c *ui.Context, v *compareView, side byte, r compareRef, err error) {
	p := a.pal()
	t := sideTones[side]
	border, fill, text := t.border, t.fill, p.Text
	if err != nil {
		border, fill, text = p.Error.Alpha(0.5), p.Error.Alpha(0.1), p.Error
	}
	tip := r.String()
	if err != nil {
		tip += " — " + err.Error()
	}
	b := ui.ButtonBase(c.Key("pill-"+string(side))).Label("Pick a different resource for side "+sideLabel(side)).Row().
		Gap(8).AlignItems(ui.Center).Padding(4, 8, 4, 6).Radius(8).Border(1, border).Background(fill).
		MinWidth(0).MaxWidth(288).Cursor(ui.CursorPointer).Tooltip(tip)
	hovered := b.Hovered()
	b.Children(func() {
		sideChip(c, side, err != nil, false)
		if err != nil {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(12).TextColor(p.Error)
		}
		refText(c, p, r, text)
		ui.Icon(c, lucide.Pencil()).FontSize(12).TextColor(cond(hovered, p.Text, ui.Color{}))
	})
	if b.Clicked() {
		a.openComparePicker(v.item, r, side, false)
	}
}

func (a *App) compareToggle(c *ui.Context, on *bool, icon *ui.SVG, label, tip string) bool {
	p := a.pal()
	b := ui.ButtonBase(c.Key("toggle-"+label)).Label(label).Row().Gap(6).AlignItems(ui.Center).
		Padding(6, 10).Radius(8).Cursor(ui.CursorPointer).Tooltip(tip)
	color := p.Text2
	switch {
	case *on:
		b.Border(1, p.Accent.Alpha(0.5)).Background(p.Accent.Alpha(0.15))
		color = p.AccentText
	case b.Hovered():
		b.Border(1, ui.Color{}).Background(p.Elevated)
		color = p.Text
	default:
		b.Border(1, ui.Color{})
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(color)
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(color).SingleLine()
	})
	if b.Clicked() {
		*on = !*on
		return true
	}
	return false
}

func (a *App) compareBanners(c *ui.Context, v *compareView) {
	p := a.pal()
	banner := func(color ui.Color, icon *ui.SVG, fn func()) {
		ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Padding(8, 16).Background(color.Alpha(0.1)).
			BorderWidth(0, 0, 1, 0).BorderColor(color.Alpha(0.2)).Children(func() {
			ui.Icon(c, icon).FontSize(14).TextColor(color)
			fn()
		})
	}
	switch {
	case v.aErr != nil && v.bErr != nil:
		banner(p.Error, lucide.TriangleAlert(), func() {
			ui.Text(c, fmt.Sprintf("Failed to load both sides — A: %v · B: %v — click the affected pill to pick a different resource.", v.aErr, v.bErr)).
				FontSize(12).TextColor(p.Error).Wrap().Selectable()
		})
	case v.aErr != nil || v.bErr != nil:
		side, err := "A", v.aErr
		if err == nil {
			side, err = "B", v.bErr
		}
		banner(p.Error, lucide.TriangleAlert(), func() {
			ui.Text(c, fmt.Sprintf("Failed to load side %s: %v — click the affected pill to pick a different resource.", side, err)).
				FontSize(12).TextColor(p.Error).Wrap().Selectable()
		})
	case v.identical():
		banner(p.Success, lucide.GitCompare(), func() {
			ui.Text(c, "These resources are identical"+cond(v.specOnly, " (spec only)", "")+".").FontSize(12).TextColor(p.Success)
		})
	}
}

// comparePickerView is the dialog that picks the other object.
func (a *App) comparePickerView(c *ui.Context, tk *theme.Tokens) {
	pk := a.cmpPicker
	if pk == nil {
		return
	}
	p := a.pal()
	ui.Modal(c.Key("compare-picker"), &pk.open, func() {
		ui.Column(c).Width(576).MaxHeight(560).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(12, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Icon(c, lucide.GitCompare()).FontSize(20).TextColor(p.Accent)
				title := "Compare to another " + pk.item.Kind
				if pk.side == 'b' && !pk.launch {
					title = "Replace side B with another " + pk.item.Kind
				}
				ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1)
				if action.ActionIcon(c.Key("close"), lucide.X(), action.ActionIconProps{Title: "Close"}).Clicked() {
					pk.open = false
				}
			})
			ui.Column(c).Gap(8).Padding(12, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					sideChip(c, cond(pk.launch, byte('a'), pk.side), false, false)
					refText(c, p, pk.source, p.Text)
				})
				field.SearchBar(c, &pk.query, field.SearchBarProps{Placeholder: "Search by name or namespace…"})
			})
			if note := coverageNote(pk.coverage, pk.item.Resource); note != "" {
				ui.Text(c, note).FontSize(12).TextColor(p.Warning).Padding(8, 16).Wrap()
			}
			a.comparePickerList(c, tk, pk)
		})
	})
	if !pk.open {
		a.cmpPicker = nil
	}
}

func (a *App) comparePickerList(c *ui.Context, tk *theme.Tokens, pk *comparePicker) {
	p := a.pal()
	status := func(text string, color ui.Color) {
		ui.Column(c).Padding(32, 16).AlignItems(ui.Center).Children(func() {
			ui.Text(c, text).FontSize(14).TextColor(color).Wrap().TextAlign(ui.Center)
		})
	}
	if pk.loading {
		status("Loading "+pk.item.Resource+"…", p.Text2)
		return
	}
	if pk.err != nil {
		status(pk.err.Error(), p.Error)
		return
	}
	filtered := filterCandidates(sortCandidates(pk.list, pk.source), pk.query)
	if len(filtered) == 0 {
		msg := "No other " + pk.item.Resource + " available to compare against."
		switch {
		case len(pk.list) > 1:
			msg = "No matches."
		case coverageNote(pk.coverage, pk.item.Resource) != "":
			msg = "No other " + pk.item.Resource + " found in what Radar could read."
		}
		status(msg, p.Text3)
		return
	}
	if pk.hi >= len(filtered) {
		pk.hi = 0
	}
	ui.Scroll(c).MaxHeight(380).Children(func() {
		ui.Column(c).Children(func() {
			for i, r := range filtered {
				b := ui.ButtonBase(c.Key(r.String())).Label(r.String()).Row().Gap(8).AlignItems(ui.Baseline).
					Padding(10, 16).Cursor(ui.CursorPointer)
				if i > 0 {
					b.BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5))
				}
				if b.Hovered() {
					pk.hi = i
				}
				if i == pk.hi {
					b.Background(p.Accent.Alpha(0.1))
				}
				b.Children(func() {
					ui.Text(c, r.Name).FontSize(14).Font(fontMono).TextColor(p.Text).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
					if r.Namespace != "" {
						same := r.Namespace == pk.source.Namespace
						t := ui.Text(c, r.Namespace).FontSize(12).Font(fontMono).TextColor(cond(same, p.Accent, p.Text3)).Shrink(0)
						if same {
							t.Tooltip("Same namespace as the source — likely target")
						}
					}
				})
				if b.Clicked() {
					a.pickCompare(pk, r)
				}
			}
		})
	})
}

// compareModeButton is the list toolbar's switch into compare mode.
func (a *App) compareModeButton(c *ui.Context) {
	p := a.pal()
	tip := cond(a.cmpMode, "Exit compare mode", "Compare two resources side-by-side")
	b := ui.ButtonBase(c.Key("compare-mode")).Label(tip).Padding(8).Radius(8).Cursor(ui.CursorPointer).Tooltip(tip)
	color := p.Text2
	switch {
	case a.cmpMode:
		b.Border(1, p.Accent.Alpha(0.5)).Background(p.Accent.Alpha(0.15))
		color = p.AccentText
	case b.Hovered():
		b.Background(p.Elevated)
		color = p.Text
	}
	b.Children(func() { ui.Icon(c, lucide.GitCompare()).FontSize(16).TextColor(color) })
	if b.Clicked() {
		a.toggleCompareMode()
	}
}

// compareTray is the bar under the list in compare mode: the two picks and
// the button that compares them.
func (a *App) compareTray(c *ui.Context) {
	p := a.pal()
	ready := len(a.cmpPicks) == comparePickCap
	ui.Column(c.Key("compare-tray")).Shrink(0).Background(p.Surface).BorderWidth(1, 0, 0, 0).BorderColor(p.Accent.Alpha(0.3)).Children(func() {
		compareGradient(c, p)
		ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(10, 16).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Icon(c, lucide.GitCompare()).FontSize(16).TextColor(p.Accent)
				ui.Text(c, strings.ToUpper("Compare "+a.item.Kind)).FontSize(12).FontWeight(600).LetterSpacing(0.6).TextColor(p.Text)
				ui.Box(c).Padding(2, 6).Radius(4).Background(p.Elevated).Children(func() {
					ui.Text(c, fmt.Sprintf("%d/2", len(a.cmpPicks))).FontSize(10).FontWeight(500).TextColor(p.Text3)
				})
			})
			ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				a.traySlot(c, 'a', 0)
				ui.Icon(c, lucide.ArrowRight()).FontSize(14).TextColor(p.Text3)
				a.traySlot(c, 'b', 1)
			})
			b := ui.ButtonBase(c.Key("compare")).Label("Compare").Row().Gap(6).AlignItems(ui.Center).Padding(6, 12).Radius(8).Shrink(0)
			color := p.TextDisabled
			if ready {
				b.Background(cond(b.Hovered(), p.AccentLight, p.Accent)).Cursor(ui.CursorPointer)
				color = rsWhite
			} else {
				b.Background(p.Elevated).Border(1, p.BorderLight)
			}
			b.Children(func() {
				ui.Icon(c, lucide.GitCompare()).FontSize(14).TextColor(color)
				ui.Text(c, "Compare").FontSize(12).FontWeight(500).TextColor(color)
			})
			if b.Clicked() && ready {
				a.submitComparePicks()
			}
			if action.ActionIcon(c.Key("exit"), lucide.X(), action.ActionIconProps{Title: "Exit compare mode"}).Clicked() {
				a.toggleCompareMode()
			}
		})
	})
}

func (a *App) traySlot(c *ui.Context, side byte, i int) {
	p := a.pal()
	t := sideTones[side]
	if i >= len(a.cmpPicks) {
		ui.Row(c.Key("slot-"+string(side))).Grow(1).Basis(0).MinWidth(0).MaxWidth(352).Gap(8).AlignItems(ui.Center).
			Padding(4, 10, 4, 6).Radius(8).Border(1, p.BorderLight).Children(func() {
			sideChip(c, side, false, true)
			ui.Text(c, "Pick "+cond(side == 'a', "a resource", "a second resource")+" from the table…").
				FontSize(12).Italic().TextColor(p.Text3).SingleLine()
		})
		return
	}
	r := a.cmpPicks[i]
	ui.Row(c.Key("slot-"+string(side))).Grow(1).Basis(0).MinWidth(0).MaxWidth(352).Gap(8).AlignItems(ui.Center).
		Padding(4, 6).Radius(8).Border(1, t.border).Background(t.fill).Tooltip(r.String()).Children(func() {
		sideChip(c, side, false, false)
		ui.Row(c).Grow(1).MinWidth(0).Children(func() { refText(c, p, r, p.Text) })
		x := ui.ButtonBase(c.Key("remove")).Label("Remove " + sideLabel(side)).Padding(2).Radius(4).Cursor(ui.CursorPointer)
		if x.Hovered() {
			x.Background(p.Elevated)
		}
		x.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(p.Text3) })
		if x.Clicked() {
			a.cmpPicks = append(a.cmpPicks[:i:i], a.cmpPicks[i+1:]...)
		}
	})
}

// comparePickSide is the side a row holds in compare mode, 0 when none.
func (a *App) comparePickSide(r Row) byte {
	for i, p := range a.cmpPicks {
		if p.Namespace == r.Namespace && p.Name == r.Name {
			return "ab"[i]
		}
	}
	return 0
}

// compareLauncher is the detail header's button that compares the open
// object with another of its kind.
func (a *App) compareLauncher(c *ui.Context, d *detailState) {
	tip := "Compare to another " + strings.ToLower(d.item.Kind)
	if action.ActionIcon(c.Key("compare-to"), lucide.GitCompare(), action.ActionIconProps{Title: tip, Variant: action.ActionIconOutlined, Size: theme.Small}).Clicked() {
		a.openComparePicker(d.item, compareRef{Namespace: d.namespace, Name: d.name}, 'a', true)
	}
}
