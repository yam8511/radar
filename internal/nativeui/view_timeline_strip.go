package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The strip over the Timeline, as the web UI's scrubber: how much history is
// loaded, its activity as a histogram, and the band that picks the slice the
// lanes show.

type stripDrag int

const (
	dragNone stripDrag = iota
	dragMove
	dragFrom
	dragTo
	dragNew
)

type stripState struct {
	open             bool
	fromDay, toDay   time.Time
	fromTime, toTime string
	problem          string

	drag   stripDrag
	start  msRange // the window when the drag began
	moved  float32
	origin float32
	// hover is what the histogram says under the pointer.
	hover string
}

const (
	stripHeight = 48
	// minLensPx is as narrow as the band is drawn, so that it can be held.
	minLensPx = 40
	// newLensPx is how far a drag over the histogram goes before it draws a
	// new band, rather than being a click that slipped.
	newLensPx = 20
	staleMs   = 15 * minuteMs
)

func stripButton(b ui.Element, p *palette) ui.Element {
	return b.Row().Height(34).Radius(6).Gap(6).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).
		Background(cond(b.Hovered(), p.Hover, p.Elevated)).Cursor(ui.CursorPointer)
}

func (tv *timelineView) rangeLabel() string {
	switch {
	case tv.mode.frozen:
		return pillTime(tv.mode.sel.from) + " – " + pillTime(tv.mode.sel.to)
	case tv.mode.all:
		return "All history"
	}
	return "Last " + formatWindow(tv.mode.width)
}

func (a *App) timelineStrip(c *ui.Context, p *palette) {
	tv := a.tl
	sel := tv.selection()
	centred := func(key string, body func()) {
		ui.Row(c.Key(key)).Height(stripHeight).Gap(6).AlignItems(ui.Center).Shrink(0).Children(body)
	}
	ui.Row(c).Shrink(0).Padding(8, 16).Gap(12).AlignItems(ui.Start).Background(p.Surface).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		centred("range-row", func() {
			b := stripButton(ui.ButtonBase(c.Key("range")).Label("History range"), p).Padding(0, 10)
			b.Tooltip(stampTime(sel.from) + " – " + stampTime(sel.to)).Children(func() {
				ui.Text(c, tv.rangeLabel()).FontSize(13).FontWeight(600).TextColor(p.Text).SingleLine()
				ui.Icon(c, lucide.ChevronDown()).FontSize(14).TextColor(p.Text3)
			})
			if b.Clicked() {
				tv.strip.open = !tv.strip.open
				tv.strip.setCustom(sel)
			}
			a.rangePopover(c.Key("range-panel"), p, b)
		})
		centred("zoom", func() { a.zoomStepper(c, p, sel) })
		ui.Column(c.Key("chart")).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			a.stripChart(c.Key("track"), p, sel)
			a.stripCaption(c.Key("stamps"), p, sel)
		})
		centred("live", func() { a.liveChip(c, p) })
	})
}

func (a *App) zoomStepper(c *ui.Context, p *palette, sel msRange) {
	tv := a.tl
	w := tv.window()
	ui.Text(c, "ZOOM").FontSize(10).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3).
		Tooltip("The slice shown in the lanes below — always within the loaded range")
	step := func(icon *ui.SVG, label string, wider bool) {
		next := nextWindow(w.width(), wider, sel.width())
		off := next == w.width() || tv.list
		b := stripButton(ui.ButtonBase(c.Key(label)).Label(label), p).Width(30).Justify(ui.Center).Disabled(off).Tooltip(label)
		if off {
			b.Opacity(0.45).Cursor(ui.CursorDefault)
		}
		b.Children(func() { ui.Icon(c, icon).FontSize(14).TextColor(p.Text2) })
		if b.Clicked() {
			tv.lens = resizeWindow(w, next, sel)
		}
	}
	step(lucide.Minus(), "Zoom in", false)
	ui.Text(c, formatWindow(w.width())).FontSize(13).FontWeight(600).TextColor(p.Text).MinWidth(40).TextAlign(ui.Center).FontFeatures("tnum")
	step(lucide.Plus(), "Zoom out", true)
}

func (a *App) stripCaption(c *ui.Context, p *palette, sel msRange) {
	tv := a.tl
	w := tv.window()
	ui.Row(c).Height(14).Gap(8).AlignItems(ui.Center).Children(func() {
		stamp := func(s string) {
			ui.Text(c, s).FontSize(10.5).TextColor(p.Text3).SingleLine().Shrink(0).FontFeatures("tnum")
		}
		stamp(stampTime(sel.from))
		caption, color := plural(tv.model.inQuery, "event", "events")+" · viewing full range — drag a handle to narrow", p.Text3
		if w.width() < sel.width()-1000 {
			caption = fmt.Sprintf("%s — %s · %s", stampTime(w.from), hhmm(w.to), plural(tv.model.inWindow, "event", "events"))
			if tv.latched() && !tv.mode.frozen {
				caption += " · Last " + formatWindow(w.width())
			}
			color = p.AccentText
		}
		if tv.strip.hover != "" {
			caption, color = tv.strip.hover, p.Text
		}
		ui.Text(c, caption).FontSize(10.5).TextColor(color).SingleLine().Grow(1).Basis(0).MinWidth(0).TextAlign(ui.Center)
		stamp(stampTime(sel.to) + cond(tv.mode.frozen, "", " · now"))
	})
}

func (a *App) liveChip(c *ui.Context, p *palette) {
	tv := a.tl
	label, tip, dot, behind := "Live", "Following the cluster as it changes", p.Success, false
	switch {
	case tv.mode.frozen:
		label, tip = "Go live", "Jump to now and follow the cluster"
		if n := tv.newSince(); n > 0 {
			label = fmt.Sprintf("Go live · %s new", groupedInt(n))
		}
		if c.Now().UnixMilli()-tv.mode.asOf > staleMs {
			dot = p.Warning
		}
	case !tv.latched():
		tip, behind = "The window is behind the live edge — click to jump to now", true
	}
	b := stripButton(ui.ButtonBase(c.Key("chip")).Label(label), p).Padding(0, 12).Tooltip(tip)
	if tv.mode.frozen {
		b.Border(1, dot.Alpha(0.5)).Background(dot.Alpha(cond[float32](b.Hovered(), 0.18, 0.10)))
	}
	b.Children(func() {
		d := ui.Box(c).Size(8, 8).Radius(4).Shrink(0)
		if behind {
			d.Border(1.5, dot)
		} else {
			d.Background(dot)
		}
		ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(p.Text).SingleLine()
	})
	if b.Clicked() && (tv.mode.frozen || behind) {
		tv.goLive()
		a.loadTimeline()
	}
}

func (s *stripState) setCustom(sel msRange) {
	s.fromDay, s.toDay = time.UnixMilli(sel.from), time.UnixMilli(sel.to)
	s.fromTime, s.toTime, s.problem = s.fromDay.Format("15:04"), s.toDay.Format("15:04"), ""
}

// custom is the range typed into the popover, or what is wrong with it.
func (s *stripState) custom() (msRange, string) {
	at := func(day time.Time, clock string) (int64, bool) {
		t, err := time.Parse("15:04", strings.TrimSpace(clock))
		if err != nil || day.IsZero() {
			return 0, false
		}
		y, m, d := day.Date()
		return time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, time.Local).UnixMilli(), true
	}
	from, ok := at(s.fromDay, s.fromTime)
	to, ok2 := at(s.toDay, s.toTime)
	switch {
	case !ok || !ok2:
		return msRange{}, "Enter the times as HH:MM."
	case to <= from:
		return msRange{}, `"To" must be after "From".`
	}
	return msRange{from, to}, ""
}

func (a *App) rangePopover(c *ui.Context, p *palette, anchor ui.Element) {
	tv := a.tl
	s := &tv.strip
	if !s.open {
		return
	}
	ui.PopoverBase(c, anchor, &s.open, func(panel ui.Element) {
		popupPanel(panel, p, 460, "History range").Children(func() {
			ui.Column(c).Padding(14).Gap(10).Children(func() {
				ui.Text(c, "How much history to load. The blue band zooms into a slice of it.").FontSize(12).TextColor(p.Text2).Wrap()
				caption := func(text string) {
					ui.Text(c, text).FontSize(10).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3)
				}
				caption("PRESETS · apply instantly")
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, r := range timePresets(tv.domain().width()) {
						all := r.label == "All"
						on := !tv.mode.frozen && all == tv.mode.all && (all || tv.mode.width == r.ms)
						b := ui.ButtonBase(c.Key("preset:"+r.label)).Label(cond(all, "All history", "Last "+r.label)).Padding(5, 12).Radius(999).
							Border(1, cond(on, p.SelectionBorder, p.Border)).Cursor(ui.CursorPointer).Selected(on)
						b.Background(cond(on, p.Selection, cond(b.Hovered(), p.Hover, p.Elevated))).Children(func() {
							ui.Text(c, r.label).FontSize(12).FontWeight(500).TextColor(cond(on, p.AccentText, p.Text))
						})
						if b.Clicked() {
							tv.showLast(r.ms, all)
							s.open = false
							a.loadTimeline()
						}
					}
				})
				ui.Box(c).Height(1).Background(p.Border)
				caption("CUSTOM")
				ui.Row(c).Gap(12).Children(func() {
					a.rangeField(c.Key("from"), p, "From", &s.fromDay, &s.fromTime)
					a.rangeField(c.Key("to"), p, "To", &s.toDay, &s.toTime)
				})
				if s.problem != "" {
					ui.Text(c, s.problem).FontSize(12).TextColor(p.Error)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					zone, _ := c.Now().Zone()
					note := "Local time · " + zone
					if o := tv.model.oldest; o != 0 {
						note += " · History since " + pillTime(o)
					}
					ui.Text(c, note).FontSize(11).TextColor(p.Text3).Grow(1).Basis(0).MinWidth(0).Wrap()
					if a.settingsButton(c.Key("now"), "Now", setSecondary, false) {
						s.toDay = time.Now()
						s.toTime = s.toDay.Format("15:04")
					}
					if a.settingsButton(c.Key("apply"), "Apply", setBrand, false) {
						var r msRange
						if r, s.problem = s.custom(); s.problem == "" {
							tv.showRange(r)
							s.open = false
						}
					}
				})
			})
		})
	})
}

func (a *App) rangeField(c *ui.Context, p *palette, label string, day *time.Time, clock *string) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(p.Text2)
		ui.Row(c).Gap(6).Children(func() {
			ui.Box(c.Key("day")).Grow(1).Basis(0).MinWidth(0).Children(func() {
				field.DatePicker(c, day, field.DatePickerProps{Size: theme.Small})
			})
			ui.Box(c.Key("clock")).Width(68).Shrink(0).Children(func() {
				field.Input(c, clock, field.InputProps{Size: theme.Small, Placeholder: "HH:MM"}).Label(label + " time")
			})
		})
	})
}

func (a *App) stripChart(c *ui.Context, p *palette, sel msRange) {
	tv := a.tl
	s := &tv.strip
	m := &tv.model
	w := tv.window()
	dark := a.shell.dark
	track := ui.Box(c).Height(stripHeight).Radius(6).Clip().Background(p.Elevated).Border(1, p.Border).
		Label("Activity over the loaded range").Cursor(ui.CursorCrosshair)
	width := max(track.LayoutBounds().W, 1)
	px := func(t int64) float32 { return sel.x(t) / 100 * width }
	inMs := func(x float32) int64 { return int64(float64(x) / float64(width) * float64(sel.width())) }

	most := 1
	for _, b := range m.buckets {
		most = max(most, b.total)
	}
	now := c.Now()
	track.Draw(func(pt *ui.Painter, r ui.Rect) {
		if m.recorded > sel.from {
			blank := min(px(m.recorded), width)
			pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: blank, H: r.H}, p.Text3.Alpha(0.10), 0)
			if blank > 130 {
				pt.Text(r.X+8, r.Y+6, "no data before "+axisTime(m.recorded, now), 10, p.Text3)
			}
		}
		for _, b := range m.buckets {
			x0, x1 := max(px(b.from), 0), min(px(b.to), width)
			h := barHeight(b.total, most, r.H-6)
			bw := max(x1-x0-1, 1)
			color := p.Text3.Alpha(0.45)
			if b.to > w.from && b.from < w.to {
				color = p.Accent.Alpha(0.6)
			}
			pt.Fill(ui.Rect{X: r.X + x0, Y: r.Y + r.H - h, W: bw, H: h}, color, 1)
			if b.warnings > 0 {
				wh := max(2, h*float32(b.warnings)/float32(b.total))
				pt.Fill(ui.Rect{X: r.X + x0, Y: r.Y + r.H - wh, W: bw, H: wh}, warningMark(dark), 1)
			}
		}
	})

	x0, x1 := px(w.from), px(w.to)
	if x1-x0 < minLensPx {
		x0 = min(max((x0+x1-minLensPx)/2, 0), max(width-minLensPx, 0))
		x1 = x0 + minLensPx
	}
	var lens, left, right ui.Element
	track.Children(func() {
		lens = ui.Box(c.Key("lens")).Absolute().Left(x0).Top(0).Bottom(0).Width(x1-x0).Radius(4).Border(2, p.Accent).
			Background(p.Selection).Cursor(ui.CursorGrab).Label("Visible window")
		lens.Children(func() {
			ui.Row(c).Absolute().LeftPercent(50).Top(16).TranslatePercent(-50, 0).Gap(2).Children(func() {
				for range 3 {
					ui.Box(c).Size(2, 12).Radius(1).Background(p.Accent.Alpha(0.7))
				}
			})
		})
		handle := func(label string, at float32) ui.Element {
			h := ui.Box(c.Key(label)).Absolute().Left(min(max(at-5, 0), max(width-10, 0))).Top(0).Bottom(0).Width(10).Cursor(ui.CursorResizeEW).Label(label)
			h.Children(func() { ui.Box(c).Absolute().Left(1).Top(14).Size(8, 20).Radius(3).Background(p.Accent) })
			return h
		}
		if tv.list {
			return
		}
		left, right = handle("Window start", x0), handle("Window end", x1)
	})

	x, _, over := track.PointerPosition()
	dragged := func(e ui.Element, k stripDrag) bool {
		dx, _, held := e.Dragged()
		if held && s.drag != k {
			s.drag, s.start, s.moved, s.origin = k, w, 0, x
		}
		if held {
			s.moved += dx
		}
		return held
	}
	// The list's band is as wide as what the list shows: it only moves.
	if !(!tv.list && (dragged(left, dragFrom) || dragged(right, dragTo)) || dragged(lens, dragMove) || !tv.list && dragged(track, dragNew)) {
		s.drag = dragNone
	} else if s.moved != 0 {
		tv.lens = clampWindow(s.window(inMs, sel), sel)
	}
	hover := ""
	if over && s.drag == dragNone {
		hover = m.readout(sel.from + inMs(x))
	}
	if hover != s.hover {
		s.hover = hover
		c.Invalidate()
	}
}

// window is the one the drag has made of the window it began with.
func (s *stripState) window(inMs func(float32) int64, sel msRange) msRange {
	next, d := s.start, inMs(s.moved)
	least := min(minWindowMs, sel.width())
	switch s.drag {
	case dragMove:
		next.from, next.to = next.from+d, next.to+d
	case dragFrom:
		next.from = max(sel.from, min(next.from+d, next.to-least))
	case dragTo:
		next.to = min(sel.to, max(next.to+d, next.from+least))
	case dragNew:
		if s.moved < newLensPx && s.moved > -newLensPx {
			break
		}
		at := sel.from + inMs(s.origin)
		if d > 0 {
			return msRange{at, at + max(d, least)}
		}
		return msRange{at + min(d, -least), at}
	}
	return next
}

func (m *timelineModel) readout(at int64) string {
	if m.recorded != 0 && at < m.recorded {
		return "No data recorded before " + pillTime(m.recorded) + " — Radar wasn't watching yet"
	}
	for _, b := range m.buckets {
		if at >= b.from && at < b.to {
			s := fmt.Sprintf("%s – %s · %s", pillTime(b.from), hhmm(b.to), plural(b.total, "event", "events"))
			if b.warnings > 0 {
				s += " · " + plural(b.warnings, "warning", "warnings")
			}
			return s
		}
	}
	return pillTime(at) + " · no events"
}
