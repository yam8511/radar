package nativeui

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// homeCard is one Home card (web/src/components/home/HomeCard.tsx), in one of
// three states: attention, with figures and the named things to act on; calm,
// when everything it covers was read and nothing needs acting on; or partial,
// when some of it wasn't read, which never goes calm and says what is missing.
type homeCard struct {
	title  string
	art    string
	tone   homeTone
	status string
	calm   bool
	// calmText is the calm card's sentence; calmLead is its first words, darker.
	calmLead, calmText  string
	partial, partialTip string
	open                func()
	// linked: the body has its own links, so only the header opens the page.
	linked bool
	// hero: the drawing shows the place the card opens, large beside the body.
	hero bool
	// showcase: shown only while it fits the section's first row of four.
	showcase bool
	body     func(c *ui.Context, p *palette)
}

const (
	homeCardMin      = 280 // narrower, titles and the names in the rows get cut
	homeCardMinTight = 260 // allowed only when it saves a card from a row of its own
)

// homeToneText colors status text: only a problem takes a color, so color keeps
// meaning something.
func homeToneText(p *palette, dark bool, t homeTone) ui.Color {
	switch t {
	case toneWarn:
		return rgbHex(cond[uint32](dark, 0xFBBF24, 0xD97706))
	case toneAlert:
		return rgbHex(cond[uint32](dark, 0xFB923C, 0xEA580C))
	case toneCrit:
		return rgbHex(cond[uint32](dark, 0xF87171, 0xDC2626))
	}
	return p.Text3
}

func toneFill(p *palette, t homeTone) ui.Color {
	switch t {
	case toneOK:
		return rgbHex(0x10B981)
	case toneInfo:
		return rgbHex(0x0EA5E9)
	case toneWarn:
		return rgbHex(0xF59E0B)
	case toneAlert:
		return rgbHex(0xF97316)
	case toneCrit:
		return rgbHex(0xEF4444)
	}
	return p.Text3.Alpha(0.4)
}

func toneBorder(p *palette, t homeTone, hover bool) ui.Color {
	switch t {
	case toneWarn:
		return toneFill(p, t).Alpha(cond[float32](hover, 0.7, 0.4))
	case toneAlert, toneCrit:
		return toneFill(p, t).Alpha(cond[float32](hover, 0.7, 0.45))
	}
	if hover {
		return p.Accent.Alpha(0.45)
	}
	return p.Border
}

// homeGridColumns is how many cards go on a row, and on the last one: n cards
// spread evenly over as few rows as fit them, so four go two by two rather
// than three and one. The last row's cards share its width.
func homeGridColumns(n int, width, gap float32) (cols, last int) {
	at := func(lo float32) (int, int) {
		fit := max(1, int((width+gap)/(lo+gap)))
		rows := (n + fit - 1) / fit
		cols := (n + rows - 1) / rows
		if n%cols == 0 {
			return cols, cols
		}
		return cols, n % cols
	}
	cols, last = at(homeCardMin)
	if n > 1 && last == 1 {
		if c, l := at(homeCardMinTight); l > 1 {
			return c, l
		}
	}
	return cols, last
}

// homeSection is a titled group of cards. It hides when none of them has
// anything to show.
func (a *App) homeSection(c *ui.Context, title string, width float32, cards ...*homeCard) {
	p := a.pal()
	var shown []*homeCard
	for _, card := range cards {
		if card != nil && !(card.showcase && len(shown) >= 4) {
			shown = append(shown, card)
		}
	}
	if len(shown) == 0 {
		return
	}
	gap := cond[float32](width >= 1200, 16, 12)
	cols, last := homeGridColumns(len(shown), width, gap)
	ui.Column(c.Key("section:" + title)).Gap(6).MinWidth(0).Children(func() {
		ui.Text(c, strings.ToUpper(title)).FontSize(12).FontWeight(600).LetterSpacing(0.6).TextColor(p.Text3)
		ui.Column(c).Gap(gap).Children(func() {
			for i := 0; i < len(shown); {
				n := cols
				if len(shown)-i <= last {
					n = last
				}
				w := (width - gap*float32(n-1)) / float32(n)
				ui.Row(c.Key(i)).Gap(gap).AlignItems(ui.Stretch).Children(func() {
					for _, card := range shown[i : i+n] {
						a.homeCard(c.Key(card.title), card, w)
					}
				})
				i += n
			}
		})
	})
}

func (a *App) homeCard(c *ui.Context, card *homeCard, w float32) {
	p := a.pal()
	calm := card.calm && card.partial == ""
	tone := cond(calm, toneOK, card.tone)
	var frame ui.Element
	if card.linked {
		frame = ui.Column(c)
	} else {
		frame = ui.ButtonBase(c).Label(card.title).Column().Justify(ui.Start).Cursor(ui.CursorPointer)
	}
	hover := !card.linked && frame.Hovered()
	frame.AlignItems(ui.Stretch).Width(w).Shrink(0).MinHeight(172).Radius(12).Background(p.Surface).
		Border(1, toneBorder(p, tone, hover)).Shadow(0, cond[float32](hover, 4, 1), cond[float32](hover, 12, 3), 0, ui.RGBA(0, 0, 0, cond[float32](hover, 0.12, 0.06)))
	large := card.hero && w >= 340
	frame.Children(func() {
		var head ui.Element
		if card.linked {
			head = ui.ButtonBase(c.Key("head")).Label(card.title).Row().Justify(ui.Start).Cursor(ui.CursorPointer)
			if head.Clicked() {
				card.open()
			}
		} else {
			head = ui.Row(c)
		}
		over := hover || card.linked && head.Hovered()
		head.Gap(12).Padding(12, 16, 0, 16).AlignItems(ui.Center).Children(func() {
			if card.art != "" && !large {
				a.drawing(c, card.art, tone, 36)
			}
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, card.title).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine()
				if card.status != "" {
					ui.Text(c, card.status).FontSize(12).FontWeight(500).TextColor(homeToneText(p, a.shell.dark, card.tone)).SingleLine()
				}
			})
			ui.Icon(c, lucide.ChevronRight()).FontSize(14).TextColor(cond(over, p.AccentText, p.Text3)).AlignSelf(ui.Start).Shrink(0)
		})
		switch {
		case calm:
			ui.Column(c).Gap(10).Grow(1).Padding(8, 16, 12, 16).MinWidth(0).Children(func() {
				if card.calmLead != "" {
					ui.RichText(c, ui.Span{Text: card.calmLead, Color: p.Text, Weight: 500}, ui.Span{Text: card.calmText}).FontSize(13).TextColor(p.Text2).Wrap()
				} else if card.calmText != "" {
					ui.Text(c, card.calmText).FontSize(13).TextColor(p.Text2).Wrap()
				}
				if card.body != nil {
					card.body(c, p)
				}
			})
		case large:
			ui.Row(c).Gap(12).Grow(1).AlignItems(ui.Center).Padding(8, 16, 12, 16).MinWidth(0).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { card.body(c, p) })
				ui.Box(c).Opacity(0.9).Shrink(0).Children(func() { a.drawing(c, card.art, toneOK, 92) })
			})
		default:
			ui.Column(c).Grow(1).Padding(8, 16, 12, 16).MinWidth(0).Children(func() {
				if card.body != nil {
					card.body(c, p)
				}
			})
			if card.partial != "" {
				ui.Column(c).Padding(8, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
					t := ui.Text(c, "Partly checked: "+card.partial).FontSize(12).TextColor(homeToneText(p, a.shell.dark, toneWarn)).Wrap()
					if card.partialTip != "" {
						t.Underline().UnderlineOffset(2).Tooltip(card.partialTip)
					}
				})
			}
		}
	})
	if !card.linked && frame.Clicked() && card.open != nil {
		card.open()
	}
}

// compactCount shortens a count for a narrow column: 1,945 stays and 34,567
// becomes 34.6K. A floor rounds down, so "≥" never claims more than was
// counted.
func compactCount(n float64, from float64, floor bool) string {
	if math.Abs(n) < from {
		return groupedInt(int(cond(floor, math.Floor(n), math.Round(n))))
	}
	for _, u := range []struct {
		size float64
		name string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		v := math.Round(n/u.size*10) / 10
		if floor {
			v = math.Floor(n/u.size*10) / 10
		}
		if v >= 1 {
			return trimFloat(v) + u.name
		}
	}
	return groupedInt(int(n))
}

// boundedCount reads "≥N" for a lower bound; a lower-bound zero is no count.
func boundedCount(n int, floor bool) string {
	switch {
	case !floor:
		return groupedInt(n)
	case n == 0:
		return "–"
	}
	return "≥" + groupedInt(n)
}

func needAttention(n int, atLeast bool) string {
	return cond(atLeast, "≥", "") + groupedInt(n) + cond(n == 1 && !atLeast, " needs", " need") + " attention"
}

// figure is a headline number with its label under it.
func (a *App) figure(c *ui.Context, p *palette, value, label string, tone homeTone) ui.Element {
	return ui.Column(c).Gap(4).Shrink(0).Children(func() {
		color := p.Text
		if tone != toneOK && tone != toneQuiet {
			color = homeToneText(p, a.shell.dark, tone)
		}
		ui.Text(c, value).FontSize(24).FontWeight(600).LineHeight(1).TextColor(color).SingleLine()
		ui.Text(c, label).FontSize(11).TextColor(p.Text3).SingleLine()
	})
}

func (a *App) countFigure(c *ui.Context, p *palette, n int, label string, tone homeTone) ui.Element {
	el := a.figure(c, p, compactCount(float64(n), 10000, false), label, cond(n == 0, toneOK, tone))
	if n >= 10000 {
		el.Tooltip(groupedInt(n))
	}
	return el
}

func figureRow(c *ui.Context, body func()) ui.Element {
	return ui.Row(c).GapX(24).GapY(12).Wrap().Children(body)
}

type splitPart struct {
	n    int
	tone homeTone
}

// splitBar is a bar split into parts, 2px apart. Every part but the healthy
// one stays visible however small: one failing pod among hundreds is the
// point of the bar.
func splitBar(c *ui.Context, p *palette, height float32, parts ...splitPart) ui.Element {
	return ui.Box(c).Height(height).Radius(height / 2).Background(p.Elevated).Draw(func(pt *ui.Painter, r ui.Rect) {
		for _, s := range splitWidths(r.W, parts) {
			pt.Fill(ui.Rect{X: r.X + s.x, Y: r.Y, W: s.w, H: r.H}, toneFill(p, s.tone), height/2)
		}
	})
}

type splitSpan struct {
	x, w float32
	tone homeTone
}

func splitWidths(width float32, parts []splitPart) []splitSpan {
	var out []splitSpan
	total, pinned := 0, map[int]bool{}
	var shown []splitPart
	for _, s := range parts {
		if s.n > 0 {
			shown = append(shown, s)
			total += s.n
		}
	}
	if total == 0 {
		return nil
	}
	free := width - 2*float32(len(shown)-1)
	// Parts under their least width take it, and the rest share what is left.
	for again := true; again; {
		again = false
		for i, s := range shown {
			if !pinned[i] && s.tone != toneOK && free*float32(s.n)/float32(total) < 6 {
				pinned[i], again = true, true
				free -= 6
				total -= s.n
				break
			}
		}
	}
	x := float32(0)
	for i, s := range shown {
		w := float32(6)
		if !pinned[i] {
			w = max(free*float32(s.n)/float32(max(total, 1)), 0)
		}
		out = append(out, splitSpan{x, w, s.tone})
		x += w + 2
	}
	return out
}

func toneDot(c *ui.Context, p *palette, t homeTone) {
	ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(toneFill(p, t))
}

// attentionRow is one named thing with its reason and age. A short reason (a
// version, a status word) stays whole; a long one gives way to the name.
type attentionRow struct {
	tone       homeTone
	name       string
	reason     string
	keepReason bool
	age        string
	tip        string
}

func attentionLine(c *ui.Context, p *palette, r attentionRow) {
	el := ui.Row(c).Height(18).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
		toneDot(c, p, r.tone)
		ui.Text(c, r.name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle().MinWidth(0).MaxWidthPercent(65)
		if r.reason != "" {
			t := ui.Text(c, r.reason).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0)
			if r.keepReason {
				t.Shrink(0).MaxWidthPercent(50)
			} else {
				t.Shrink(4)
			}
		}
		ui.Box(c).Grow(1)
		if r.age != "" {
			ui.Text(c, r.age).FontSize(12).TextColor(p.Text3).Shrink(0).SingleLine()
		}
	})
	if r.tip != "" {
		el.Tooltip(r.tip)
	}
}

const (
	fitRow = 18
	fitGap = 4
	fitMin = 3
)

// fitList shows as many rows as the card has room for and counts the rest.
// The rows don't size the card: cards on a row stretch to the tallest, and the
// list fills what that leaves. extra counts items the list was never given.
func fitList(c *ui.Context, p *palette, rows []attentionRow, extra int, noun func(int) string) {
	least := float32(min(len(rows), fitMin))*(fitRow+fitGap) - fitGap
	box := ui.Column(c.Key("fit")).Grow(1).Basis(0).MinHeight(max(least, 0)).Gap(fitGap).Clip()
	last := box.LayoutBounds().H
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.H != last {
			c.Invalidate()
		}
	})
	room := max(fitMin, int((last+fitGap)/(fitRow+fitGap)))
	overflow := len(rows) > room || extra > 0 && len(rows) > 0
	shown := rows
	if overflow && len(rows)+1 > room {
		shown = rows[:room-1]
	}
	box.Children(func() {
		for i, r := range shown {
			attentionLine(c.Key(i), p, r)
		}
		if hidden := len(rows) - len(shown) + extra; overflow && hidden > 0 {
			ui.Text(c, fmt.Sprintf("+%d more %s", hidden, noun(hidden))).FontSize(12).TextColor(p.Text3).Height(fitRow)
		}
	})
}

func cardNote(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(color).Wrap()
}

// uncheckedCard stands for an integration Radar couldn't read. Nothing
// readable is what the caller's access allows and stays that way, so it is
// named in the page's last line; a failed read can clear, so it keeps a card.
func (a *App) uncheckedCard(title, art, what, detail string, failed bool, open func()) *homeCard {
	if !failed {
		why := "Radar couldn’t read " + what + " everywhere, and found none where it could, so this isn’t a health verdict."
		if detail != "" {
			why += " " + detail + "."
		}
		a.noteUnread(title, why)
		return nil
	}
	return &homeCard{title: title, art: art, tone: toneQuiet, status: "Couldn't check", open: open, body: func(c *ui.Context, p *palette) {
		cardNote(c, "Radar couldn’t read "+what+", so this isn’t a health verdict.", p.Text2)
	}}
}

func (a *App) noteUnread(title, why string) {
	a.home.unread = append(a.home.unread, unreadArea{title, why})
}
