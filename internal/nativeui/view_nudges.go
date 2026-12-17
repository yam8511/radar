package nativeui

import (
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

var (
	yellow500  = rgbHex(0xeab308)
	githubIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="currentColor" d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0016 8c0-4.42-3.58-8-8-8z"/></svg>`))
	starFilled = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" stroke="currentColor" stroke-width="2" stroke-linejoin="round" d="M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.123 2.123 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.123 2.123 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.122 2.122 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.122 2.122 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.122 2.122 0 0 0 1.597-1.16z"/></svg>`))
)

// starButton is the top bar's GitHub button, with its count in a wide window.
func (a *App) starButton(c *ui.Context) {
	s := &a.nudge.star
	w, _ := c.Size()
	s.visible = w >= starWidth && a.OpenURL != nil
	if !s.visible {
		return
	}
	p := a.pal()
	wide := w >= 1280
	b := ui.ButtonBase(c.Key("star")).Label(cond(s.starred, "Open Radar on GitHub", "Star Radar on GitHub")).Row().Gap(6).Height(28).PaddingX(8).Radius(6).
		AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
	b.Background(cond(b.Hovered(), p.Hover, p.Elevated))
	fg := cond(b.Hovered(), p.Text, p.Text2)
	b.Children(func() {
		ui.Icon(c, githubIcon).FontSize(16).TextColor(fg)
		if !wide {
			return
		}
		if s.starred {
			ui.Icon(c, starFilled).FontSize(12).TextColor(yellow500)
		} else {
			ui.Icon(c, lucide.Star()).FontSize(12).TextColor(fg)
		}
		if s.counted {
			ui.Box(c).Size(1, 12).Background(p.Border)
			ui.Text(c, groupedInt(s.count)).FontSize(12).TextColor(fg).SingleLine()
		}
	})
	if b.Clicked() {
		a.star()
	}
	if !s.callout {
		return
	}
	open := true
	ui.PopoverBase(c.Key("star-callout"), b, &open, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorBottomRight, ui.AnchorTopRight).Column().Width(256).MarginTop(8).Padding(12).Gap(8).Radius(8).
			Background(p.Raised).Border(1, p.Border).Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.25)).Label("Star Radar")
		panel.Children(func() {
			ui.Text(c, "Enjoying Radar? Show your support with a star!").FontSize(14).TextColor(p.Text).Wrap()
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				st := ui.ButtonBase(c.Key("star")).Label("Star on GitHub").Row().Gap(6).Padding(6, 12).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				st.Background(yellow500.Alpha(cond[float32](st.Hovered(), 0.25, 0.15)))
				st.Children(func() {
					ui.Icon(c, lucide.Star()).FontSize(14).TextColor(yellow500)
					ui.Text(c, "Star on GitHub").FontSize(12).FontWeight(500).TextColor(yellow500)
				})
				if st.Clicked() {
					a.star()
				}
				if quietButton(c.Key("later"), "Maybe later", 12, p.Text3, p.Text2) {
					open = false
				}
			})
		})
	})
	if !open && s.callout {
		a.dismissStar()
	}
}

// groupedInt writes 12345 as 12,345.
func groupedInt(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// quietButton is a button that is only its words.
func quietButton(c *ui.Context, label string, size float32, color, hover ui.Color) bool {
	b := ui.ButtonBase(c).Label(label).Row().Padding(6, 8).Radius(6).Shrink(0).Cursor(ui.CursorPointer)
	b.Children(func() {
		ui.Text(c, label).FontSize(size).TextColor(cond(b.Hovered(), hover, color)).SingleLine()
	})
	return b.Clicked()
}

// nudgesView builds the card in the window's corner, if any.
func (a *App) nudgesView(c *ui.Context) {
	now := c.Now()
	if left := a.advanceFirstRun(now); left > 0 {
		c.After(left)
	}
	if left := a.advancePoll(now); left > 0 {
		c.After(left)
	}
	switch {
	case a.firstRunShowing():
		a.firstRunView(c)
	case a.updateShowing():
		a.updateCardView(c)
	case a.nudge.poll.phase == pollCard && !a.nudgeShowing(nudgePoll):
		a.pollCardView(c)
	}
	a.pollDialogView(c)
	a.recordNudges()
}

// cornerCard is the frame the cards share.
func cornerCard(c *ui.Context, p *palette, label string, border ui.Color) ui.Element {
	return ui.Row(c).Absolute().Right(16).Bottom(16).Width(336).Padding(14).Gap(12).AlignItems(ui.Start).Radius(12).
		Background(p.Raised).Border(1, border).Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.25)).Role(ui.RoleGroup).Label(label)
}

func cardIcon(c *ui.Context, p *palette, icon *ui.SVG, radius float32) {
	ui.Box(c).Size(32, 32).Radius(radius).Shrink(0).Center().Background(p.AccentMuted).Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(p.Accent)
	})
}

func cardClose(c *ui.Context, p *palette, label string) bool {
	b := ui.ButtonBase(c.Key("close")).Label(label).Size(22, 22).Radius(4).Center().Shrink(0).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Elevated)
	}
	b.Children(func() { ui.Icon(c, lucide.X()).FontSize(14).TextColor(cond(b.Hovered(), p.Text, p.Text3)) })
	return b.Clicked()
}

func (a *App) updateCardView(c *ui.Context) {
	p := a.pal()
	cornerCard(c.Key("update-card"), p, "Update Available", p.Accent.Alpha(0.5)).Width(384).Radius(8).Padding(16).Children(func() {
		a.updateBody(c, p, true)
		if cardClose(c, p, "Dismiss") {
			a.dismissUpdate()
		}
	})
}

// updateBody says what the new release is and how to get it. The updater has
// a version only when this build can update itself.
func (a *App) updateBody(c *ui.Context, p *palette, current bool) {
	u := a.nudge.update.data
	cardIcon(c, p, lucide.Download(), 16)
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
		ui.Text(c, "Update Available").FontSize(14).FontWeight(500).TextColor(p.Text)
		text := "Radar " + u.LatestVersion + " is available."
		if current {
			text += " You're on " + u.CurrentVersion + "."
		}
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap()
		if a.CheckForUpdates != nil && a.SelfUpdateReady != nil && a.SelfUpdateReady() {
			ui.Row(c).PaddingTop(4).Children(func() {
				if a.settingsButton(c.Key("update-now"), "Update Now", setBrand, false) {
					a.CheckForUpdates()
				}
			})
		} else if u.ReleaseURL != "" && a.OpenURL != nil {
			ui.Row(c).PaddingTop(4).Children(func() {
				if setLink(c, p, "download", "Download from GitHub →", false) {
					a.openLink(u.ReleaseURL)
				}
			})
		}
	})
}

// settingsUpdateButton is the update in the Settings header, where it stays
// after the notice was dismissed.
func (a *App) settingsUpdateButton(c *ui.Context, p *palette) {
	if !a.updateAvailable() {
		a.nudge.settingsUpdate = false
		return
	}
	open := &a.nudge.settingsUpdate
	b := ui.ButtonBase(c.Key("settings-update")).Label("Update available").Row().Gap(6).Padding(6, 10).Radius(8).AlignItems(ui.Center).Shrink(0).
		Border(1, p.Accent.Alpha(0.4)).Cursor(ui.CursorPointer)
	b.Background(cond(b.Hovered(), p.Hover, p.AccentMuted))
	b.Children(func() {
		ui.Icon(c, lucide.Download()).FontSize(16).TextColor(p.AccentText)
		ui.Text(c, "Update available").FontSize(12).FontWeight(600).TextColor(p.AccentText)
	})
	if b.Clicked() {
		*open = !*open
	}
	if !*open {
		return
	}
	ui.PopoverBase(c.Key("settings-update-panel"), b, open, func(panel ui.Element) {
		panel.Row().Gap(12).AlignItems(ui.Start).Width(448).Padding(16).MarginTop(8).Radius(8).Background(p.Raised).
			Border(1, p.Accent.Alpha(0.5)).Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.25)).Label("Update details")
		panel.Children(func() {
			a.updateBody(c, p, false)
			if cardClose(c, p, "Close update details") {
				*open = false
			}
		})
	})
}

func (a *App) firstRunView(c *ui.Context) {
	p := a.pal()
	f := &a.nudge.firstRun
	u := &f.ask
	cornerCard(c.Key("first-run"), p, "Help improve Radar", p.Border).Children(func() {
		if u.answer != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() { usageAnswered(c, p, *u.answer) })
			return
		}
		cardIcon(c, p, lucide.ChartColumn(), 8)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			a.usageBlurb(c, p, u, func() {
				f.closed = true
				a.openSettings(settingsPrivacy)
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingTop(10).Children(func() {
				if a.settingsButton(c.Key("yes"), "Send usage stats", setBrand, u.busy) {
					a.answerUsageAsk(u, true)
				}
				if quietButton(c.Key("no"), "No thanks", 12, p.Text2, p.Text) && !u.busy {
					a.answerUsageAsk(u, false)
				}
			})
		})
		if cardClose(c, p, "Close") {
			f.closed = true
		}
	})
}

func usageAnswered(c *ui.Context, p *palette, on bool) {
	ui.Icon(c, lucide.Check()).FontSize(14).TextColor(p.Accent).Shrink(0)
	ui.Text(c, cond(on, "Thanks.", "Nothing will be sent.")+" Change this any time in Settings > Privacy.").FontSize(12).TextColor(p.Text2).Wrap().Shrink(1).MinWidth(0)
}

// usageBlurb is the question, worded once for every place that asks it.
func (a *App) usageBlurb(c *ui.Context, p *palette, u *usageAsk, readMore func()) {
	ui.Text(c, "Help improve Radar").FontSize(14).FontWeight(500).TextColor(p.Text)
	more := false
	ui.RichText(c).FontSize(12).LineHeight(1.6).TextColor(p.Text2).Wrap().PaddingTop(2).Children(func() {
		ui.Text(c, "Anonymous, with no third-party trackers. ")
		more = inlineLink(c.Key("what"), p, "See what's sent")
	})
	if u.err != "" {
		ui.Text(c, u.err).FontSize(12).TextColor(p.Error).Wrap()
	}
	if more {
		readMore()
	}
}

// inlineLink is an underlined link inside a RichText's sentence.
func inlineLink(c *ui.Context, p *palette, label string) bool {
	l := ui.Text(c, label).Underline().UnderlineOffset(2).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label)
	l.TextColor(cond(l.Hovered(), p.AccentText, p.Text))
	return l.Clicked()
}
