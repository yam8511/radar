package nativeui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

const copiedShownFor = 2 * time.Second

// overlayDialog is the frame of the dialogs opened from the top bar. It
// reports false once the user closes it.
func overlayDialog(c *ui.Context, p *palette, label string, width float32, fn func(panel ui.Element, close func())) bool {
	open := true
	ui.DialogBase(c, &open, func(back, panel ui.Element) {
		w, h := c.Size()
		back.Background(ui.RGBA(0, 0, 0, 0.5))
		panel.Column().Width(min(width, w-32)).MaxHeight(min(980, h-64)).Radius(12).Background(p.Raised).Border(1, p.Border).
			Clip().Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.3)).Label(label)
		fn(panel, func() { open = false })
	})
	return open
}

func dialogClose(c *ui.Context) bool {
	return action.ActionIcon(c.Key("close"), lucide.X(), action.ActionIconProps{Title: "Close"}).Clicked()
}

func (a *App) diagnosticsView(c *ui.Context) {
	d := &a.diag
	if !d.open {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("diagnostics"), p, "Diagnostics", 672, func(panel ui.Element, close func()) {
		if panel.OverlayShortcut(ui.Cmd|ui.Shift, ui.KeyD) {
			close()
		}
		ui.Row(c).Padding(14, 20).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Diagnostics").FontSize(14).FontWeight(600).TextColor(p.Text)
			if d.snap.ok {
				ui.Text(c, "v"+trimV(d.snap.data.RadarVersion)+" · up "+d.snap.data.Uptime).FontSize(12).TextColor(p.Text3)
			}
			ui.Box(c).Grow(1)
			if dialogClose(c) {
				close()
			}
		})
		ui.Scroll(c.Key("sections")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(16).Children(func() { a.diagnosticsBody(c, p) })
		})
		a.diagnosticsFooter(c, p)
	})
	if !open {
		d.open = false
	}
}

func (a *App) diagnosticsBody(c *ui.Context, p *palette) {
	d := &a.diag
	if err := d.snap.err; err != nil {
		ui.Column(c.Key("error")).PaddingY(32).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, err.Error()).FontSize(14).TextColor(p.Text).Wrap().Selectable()
			if d.snap.ok {
				ui.Text(c, "Showing the snapshot from "+clock(d.snap.data.Timestamp)+".").FontSize(14).TextColor(p.Text2)
			}
			if a.settingsButton(c.Key("retry"), cond(d.snap.loading, "Retrying…", "Retry diagnostics"), setBrand, d.snap.loading) {
				a.loadDiagnostics()
			}
		})
	} else if !d.snap.ok {
		ui.Column(c.Key("loading")).PaddingY(32).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Loading diagnostics…").FontSize(14).TextColor(p.Text3)
		})
	}
	if !d.snap.ok {
		return
	}
	rows := func(of []diagRow) {
		for i, r := range of {
			diagRowView(c.Key(i), p, r)
		}
	}
	for _, sec := range diagSections(d.snap.data) {
		box := ui.Column(c.Key(sec.title)).Padding(10, 14).Radius(8).Gap(2).Background(p.Elevated.Alpha(0.2)).Border(1, p.BorderLight)
		if sec.warn {
			yellow := ui.RGB(0xEA, 0xB3, 0x08)
			box.Background(yellow.Alpha(0.05)).Border(1, yellow.Alpha(0.3))
		}
		box.Children(func() {
			ui.Text(c, strings.ToUpper(sec.title)).FontSize(11).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3).PaddingBottom(4)
			rows(sec.rows)
			if len(sec.sub) > 0 {
				ui.Column(c.Key("sub")).MarginTop(6).PaddingTop(6).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderLight).Children(func() {
					ui.Text(c, strings.ToUpper(sec.subtitle)).FontSize(10).TextColor(p.Text3)
					rows(sec.sub)
				})
			}
		})
	}
}

func diagRowView(c *ui.Context, p *palette, r diagRow) {
	label := strings.TrimLeft(r.label, " ")
	ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(p.Text2).Shrink(0).PaddingLeft(float32(len(r.label)-len(label)) * 4)
		ui.Text(c, r.value).FontSize(12).TextColor(cond(r.warn, p.Warning, p.Text)).TextAlign(ui.End).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
	})
}

func (a *App) diagnosticsFooter(c *ui.Context, p *palette) {
	d := &a.diag
	now := c.Now()
	button := func(id string, icon *ui.SVG, label, after string) bool {
		left := copiedShownFor - now.Sub(d.copiedAt)
		done := d.copied == id && left > 0
		if done {
			c.After(left)
			icon, label = lucide.Check(), after
		}
		b := ui.ButtonBase(c.Key(id)).Label(label).Row().Gap(6).Padding(6, 12).Radius(6).AlignItems(ui.Center).Shrink(0).Disabled(!d.snap.ok)
		fg := cond(done, p.Success, cond(b.Hovered() && d.snap.ok, p.Text, p.Text2))
		b.Background(cond(done, p.Success.Alpha(0.2), p.Elevated))
		if d.snap.ok {
			b.Cursor(ui.CursorPointer)
		} else {
			b.Opacity(0.5)
		}
		b.Children(func() {
			ui.Icon(c, icon).FontSize(14).TextColor(fg)
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
		})
		if !b.Clicked() || !d.snap.ok {
			return false
		}
		d.copied, d.copiedAt = id, now
		return true
	}
	ui.Row(c.Key("footer")).Padding(12, 20).Gap(8).AlignItems(ui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		if button("markdown", lucide.Copy(), "Copy as Markdown", "Copied!") {
			c.WriteClipboard(diagMarkdown(d.snap.data, true))
		}
		if button("json", lucide.Copy(), "Copy Raw JSON", "Copied!") {
			c.WriteClipboard(diagJSON(d.snap.data))
		}
		ui.Box(c).Grow(1)
		if a.OpenURL == nil {
			return
		}
		slack := ui.ButtonBase(c.Key("slack")).Label("Ask in Slack").Row().Gap(6).Padding(6, 12).Radius(6).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
		fg := cond(slack.Hovered(), p.Text, p.Text2)
		if slack.Hovered() {
			slack.Background(p.Elevated)
		}
		slack.Children(func() {
			ui.Icon(c, slackIcon).FontSize(14).TextColor(fg)
			ui.Text(c, "Ask in Slack").FontSize(12).FontWeight(500).TextColor(fg)
		})
		if slack.Clicked() {
			a.openLink(communityURL)
		}
		if button("report", lucide.ExternalLink(), "Report Bug", "Opened!") {
			link, text := bugReportURL(d.snap.data)
			if text != "" {
				c.WriteClipboard(text)
				a.notice = "The report is too long for a link, so it was copied. Paste it into the issue."
			}
			a.openLink(link)
		}
	})
}

func (a *App) openLink(url string) {
	if a.OpenURL == nil {
		return
	}
	if err := a.OpenURL(url); err != nil {
		a.toast = "Could not open the browser: " + err.Error()
	}
}
