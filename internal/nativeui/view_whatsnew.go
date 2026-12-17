package nativeui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/internal/usagedata"
)

var noteIcons = map[string]func() *ui.SVG{
	"Activity": lucide.Activity, "BellOff": lucide.BellOff, "Bot": lucide.Bot, "Boxes": lucide.Boxes, "Braces": lucide.Braces,
	"Bug": lucide.Bug, "ChartLine": lucide.ChartLine, "Database": lucide.Database, "Download": lucide.Download,
	"GitBranch": lucide.GitBranch, "GitCommitHorizontal": lucide.GitCommitHorizontal, "GitCompareArrows": lucide.GitCompareArrows,
	"HardDrive": lucide.HardDrive, "History": lucide.History, "Hourglass": lucide.Hourglass, "Layers": lucide.Layers,
	"Link2": lucide.Link2, "MessageCircleQuestionMark": lucide.MessageCircleQuestionMark, "Network": lucide.Network,
	"RefreshCcw": lucide.RefreshCcw, "Scale": lucide.Scale, "ScanSearch": lucide.ScanSearch, "ScrollText": lucide.ScrollText,
	"Search": lucide.Search, "ShieldAlert": lucide.ShieldAlert, "SlidersHorizontal": lucide.SlidersHorizontal,
	"Undo2": lucide.Undo2, "Zap": lucide.Zap,
}

// noteTones color the small cards by position, so cards from several
// releases never repeat one side by side: the tile, then its icon in light
// and dark.
var noteTones = [][3]ui.Color{
	{rgbHex(0x8b5cf6), rgbHex(0x7c3aed), rgbHex(0xa78bfa)},
	{rgbHex(0x14b8a6), rgbHex(0x0d9488), rgbHex(0x2dd4bf)},
	{rgbHex(0x10b981), rgbHex(0x059669), rgbHex(0x34d399)},
	{rgbHex(0x6366f1), rgbHex(0x4f46e5), rgbHex(0x818cf8)},
}

// whatsNewRow is the rail's link to the notes, with a dot while some are
// unread.
func (a *App) whatsNewRow(c *ui.Context, p *palette) {
	if !a.notesAvailable() {
		return
	}
	unread := len(a.unreadNotes()) > 0
	row := ui.Row(c.Key("rail:whats-new")).Children(func() {
		if a.railRow(c, p, lucide.Megaphone(), "What's new", false) {
			a.openWhatsNew()
		}
	})
	row.Column().AlignItems(ui.Stretch)
	if unread {
		row.Children(func() {
			ui.Box(c.Key("unread")).Absolute().Left(24).Top(7).Size(8, 8).Radius(4).Background(p.Accent).Border(1, p.Sidebar).Label("Unread notes")
		})
	}
}

func (a *App) whatsNewView(c *ui.Context) {
	w := &a.whatsNew
	if !w.open {
		return
	}
	p := a.pal()
	n := w.notes
	newest, mixed := n.versions[0], len(n.versions) > 1
	to := newest
	if releaseVersion(w.to) != nil {
		to = vPrefixed(w.to)
	}
	from := ""
	if w.since != nil && releaseVersion(*w.since) != nil && vPrefixed(*w.since) != to {
		from = vPrefixed(*w.since)
	}
	title := "What's new in Radar " + releaseLine(newest)
	switch {
	case mixed && from != "" && n.complete:
		title = "What's new since Radar " + releaseLine(from)
	case mixed:
		// Older releases were left out, so "since" would overpromise.
		title = "Recent highlights in Radar"
	}
	// Only releases older than the newest are named: the heading has that one.
	olderTag := func(version string) string { return cond(mixed && version != newest, releaseLine(version), "") }

	// Runs after the dialog closed, so what it opens is not under it.
	var then func()
	open := overlayDialog(c.Key("whats-new"), p, "What's new", cond[float32](len(n.highlights) == maxNoteCards, 840, 760), func(_ ui.Element, close func()) {
		ui.Row(c.Key("head")).Padding(20, 24, 16, 24).Gap(16).AlignItems(ui.Center).Shrink(0).Gradient(p.AccentMuted, p.AccentMuted.Alpha(0), 180).Children(func() {
			ui.Box(c).Size(44, 44).Radius(12).Shrink(0).Center().Background(p.Accent).Children(func() { ui.Icon(c, lucide.Megaphone()).FontSize(20).TextColor(rsWhite) })
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(6).Children(func() {
				ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(p.Text).Wrap()
				if from == "" {
					ui.Text(c, cond(mixed, "Highlights from recent releases", "Highlights from this release")).FontSize(12).TextColor(p.Text3)
					return
				}
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, from).Font(fontMono).FontSize(12).Padding(2, 6).Radius(4).Background(p.Elevated).TextColor(p.Text2)
					ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(p.Text3)
					ui.Text(c, to).Font(fontMono).FontSize(12).Padding(2, 6).Radius(4).Background(p.AccentMuted).TextColor(p.AccentText)
				})
			})
			if dialogClose(c) {
				close()
			}
		})
		ui.Scroll(c.Key("notes")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(0, 24, 24, 24).Gap(8).Children(func() {
				card := func(h releaseHighlight, tone int) ui.Element {
					link := cond(h.CTA != "", a.notesLink(h.Path), nil)
					e := a.noteCard(c.Key(h.version+"/"+h.ID), p, h, tone, olderTag(h.version), link != nil)
					if link != nil && e.Clicked() {
						then = link
						close()
					}
					return e
				}
				if len(n.highlights) == 0 {
					return
				}
				card(n.highlights[0], -1)
				rest := n.highlights[1:]
				twoColumns(c.Key("cards"), len(rest), 8, 8, func(i int) ui.Element { return card(rest[i], i%len(noteTones)) })
				if len(n.lines) == 0 {
					return
				}
				ui.Text(c, strings.ToUpper(cond(mixed, "Also new", "Also in this release"))).FontSize(12).FontWeight(500).LetterSpacing(0.3).TextColor(p.Text3).MarginTop(8)
				twoColumns(c.Key("lines"), len(n.lines), 24, 4, func(i int) ui.Element {
					l := n.lines[i]
					return ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, lucide.Check()).FontSize(14).TextColor(p.Accent).MarginTop(2)
						ui.Text(c, l.text).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
						if tag := olderTag(l.version); tag != "" {
							ui.Text(c, tag).Font(fontMono).FontSize(11).TextColor(p.Text3).Shrink(0)
						}
					})
				})
			})
		})
		a.usageAskView(c, p, func() {
			then = func() { a.openSettings(settingsPrivacy) }
			close()
		})
		ui.Row(c.Key("foot")).Padding(12, 24).Gap(8).Justify(ui.End).AlignItems(ui.Center).Shrink(0).Background(p.Base.Alpha(0.6)).
			BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			if a.OpenURL != nil {
				b := ui.ButtonBase(c.Key("changelog")).Label("Full changelog").Row().Gap(6).Padding(6, 16).Radius(8).AlignItems(ui.Center).Border(1, p.Border).Cursor(ui.CursorPointer)
				fg := cond(b.Hovered(), p.Text, p.Text2)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() {
					ui.Text(c, "Full changelog").FontSize(14).FontWeight(500).TextColor(fg)
					ui.Icon(c, lucide.ExternalLink()).FontSize(14).TextColor(fg)
				})
				if b.Clicked() {
					a.openLink(changelogURL)
				}
			}
			ok := ui.ButtonBase(c.Key("ok")).Label("Got it").Row().Padding(7, 16).Radius(8).Cursor(ui.CursorPointer)
			ok.Background(cond(ok.Hovered(), p.AccentLight, p.Accent))
			ok.Children(func() { ui.Text(c, "Got it").FontSize(14).FontWeight(500).TextColor(rsWhite) })
			if ok.Clicked() {
				close()
			}
		})
	})
	if !open {
		a.closeWhatsNew()
		if then != nil {
			then()
		}
	}
}

// twoColumns lays cells out two to a row; an odd one out takes the row alone.
func twoColumns(c *ui.Context, n int, colGap, rowGap float32, cell func(i int) ui.Element) {
	ui.Column(c).Gap(rowGap).Children(func() {
		for i := 0; i < n; i += 2 {
			ui.Row(c.Key(i)).Gap(colGap).AlignItems(ui.Stretch).Children(func() {
				for j := i; j < min(i+2, n); j++ {
					cell(j).Grow(1).Basis(0).MinWidth(0)
				}
			})
		}
	})
}

// noteCard is one highlight; tone is -1 for the one that leads.
func (a *App) noteCard(c *ui.Context, p *palette, h releaseHighlight, tone int, tag string, link bool) ui.Element {
	lead := tone < 0
	var e ui.Element
	if link {
		e = ui.ButtonBase(c).Label(h.CTA + ": " + h.Title).Cursor(ui.CursorPointer)
	} else {
		e = ui.Box(c)
	}
	hovered := link && e.Hovered()
	e.Row().Gap(12).AlignItems(ui.Start).Justify(ui.Start).Radius(8).Padding(cond[float32](lead, 14, 12))
	if lead {
		e.Gradient(p.AccentMuted, p.AccentMuted.Alpha(0), 135).Border(1, p.Accent.Alpha(cond[float32](hovered, 0.5, 0.3)))
	} else {
		e.Border(1, cond(hovered, p.Accent.Alpha(0.5), p.Border))
	}
	if hovered {
		e.Background(p.Hover)
	}
	return e.Children(func() {
		tile, fg, size := p.Accent, rsWhite, float32(40)
		if !lead {
			t := noteTones[tone]
			tile, fg, size = t[0].Alpha(0.1), cond(a.shell.dark, t[2], t[1]), 32
		}
		ui.Box(c).Size(size, size).Radius(8).Shrink(0).Center().Background(tile).Children(func() {
			if icon := noteIcons[h.Icon]; icon != nil {
				ui.Icon(c, icon()).FontSize(size / 2).TextColor(fg)
			}
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, h.Title).FontSize(cond[float32](lead, 16, 14)).FontWeight(500).TextColor(p.Text).Wrap().Shrink(1).MinWidth(0)
				if tag != "" {
					ui.Text(c, tag).Font(fontMono).FontSize(11).TextColor(p.Text3).Shrink(0)
				}
			})
			text := h.Description
			if lead && h.LeadDescription != "" {
				text = h.LeadDescription
			}
			ui.Text(c, text).FontSize(cond[float32](lead, 14, 12)).LineHeight(1.6).TextColor(p.Text2).Wrap()
			if link {
				ui.Row(c).Gap(4).AlignItems(ui.Center).PaddingTop(4).Children(func() {
					ui.Text(c, h.CTA).FontSize(12).FontWeight(500).TextColor(p.AccentText)
					ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(p.AccentText)
				})
			}
		})
	})
}

// usageAskView is the question under the notes. Once answered it says what
// was chosen rather than vanish under the pointer.
func (a *App) usageAskView(c *ui.Context, p *palette, readMore func()) {
	u := &a.whatsNew.usage
	row := func() ui.Element {
		return ui.Row(c.Key("usage")).Padding(14, 24).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	}
	if u.answer != nil {
		row().Children(func() {
			ui.Icon(c, lucide.Check()).FontSize(14).TextColor(p.Accent)
			ui.Text(c, cond(*u.answer, "Thanks.", "Nothing will be sent.")+" Change this any time in Settings > Privacy.").FontSize(12).TextColor(p.Text2)
		})
		return
	}
	if !u.offered || u.status.State != usagedata.StateUndecided || !u.status.CanChange {
		return
	}
	a.usageAskShown()
	row().Children(func() {
		ui.Box(c).Size(32, 32).Radius(8).Shrink(0).Center().Background(p.AccentMuted).Children(func() { ui.Icon(c, lucide.ChartColumn()).FontSize(16).TextColor(p.Accent) })
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, "Help improve Radar").FontSize(14).FontWeight(500).TextColor(p.Text)
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Anonymous, with no third-party trackers.").FontSize(12).TextColor(p.Text2)
				if setLink(c, p, "what", "See what's sent", false) {
					readMore()
				}
			})
			if u.err != "" {
				ui.Text(c, u.err).FontSize(12).TextColor(p.Error).Wrap()
			}
		})
		if a.settingsButton(c.Key("yes"), "Send usage stats", setSecondary, u.busy) {
			a.answerUsageAsk(true)
		}
		if a.settingsButton(c.Key("no"), "No thanks", setSecondary, u.busy) {
			a.answerUsageAsk(false)
		}
	})
}
