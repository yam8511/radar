package nativeui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The web UI's POLL_COPY (web/src/components/poll/pollDefinition.ts).
const (
	pollSendFailed = "Couldn't send your answers. Try again in a moment."
	pollTooLong    = "Your answers are too long to send. Shorten the longest one and try again."
	pollClosedText = "This poll has closed. Thanks for taking the time."
	pollCloudWhat  = "Radar Cloud is our hosted service for teams: alerts, AI root cause and every cluster in one place. There's a free tier."
)

func (a *App) pollCardView(c *ui.Context) {
	p := a.pal()
	cornerCard(c.Key("poll-card"), p, "Got two minutes to help us improve Radar OSS?", p.Border).Children(func() {
		cardIcon(c, p, lucide.MessageSquareHeart(), 8)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, "Got two minutes to help us improve Radar OSS?").FontSize(14).FontWeight(500).TextColor(p.Text).Wrap()
			ui.Text(c, "Seven quick questions about how you use it. Anonymous.").FontSize(12).LineHeight(1.6).TextColor(p.Text2).Wrap()
			ui.Row(c).Gap(4).AlignItems(ui.Center).PaddingTop(8).Children(func() {
				if a.settingsButton(c.Key("sure"), "Sure", setBrand, false) {
					a.openPoll()
				}
				if quietButton(c.Key("later"), "Not now", 12, p.Text2, p.Text) {
					a.dismissPoll("snooze")
				}
				if quietButton(c.Key("never"), "Don't ask again", 12, p.Text3, p.Text) {
					a.dismissPoll("never")
				}
			})
		})
		if cardClose(c, p, "Close") {
			a.dismissPoll("snooze")
		}
	})
}

func (a *App) pollDialogView(c *ui.Context) {
	s := &a.nudge.poll
	if s.phase != pollDialog {
		return
	}
	p := a.pal()
	f := s.dlg
	var then func()
	open := overlayDialog(c.Key("poll"), p, "Radar OSS poll", 600, func(_ ui.Element, close func()) {
		switch f.phase {
		case pollQuestions:
			a.pollQuestionsView(c, p, f, close)
		case pollContact:
			a.pollContactView(c, p, f, close)
		case pollThanks:
			a.pollThanksView(c, p, f, close, func(view cloudView) {
				then = func() { a.openCloud("oss-poll", view) }
				close()
			})
		}
	})
	if !open {
		s.phase = pollDone
		c.Invalidate() // the top bar, already built, no longer lights its button
		if then != nil {
			then()
		}
	}
}

// pollHead is the row above each screen: how far along, and the way out.
func pollHead(c *ui.Context, p *palette, label string, done float32, close func()) {
	ui.Row(c.Key("head")).Padding(20, 20, 0, 28).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(p.Text3).Shrink(0)
		bar := ui.Row(c).Grow(1).Basis(0).Height(4).Radius(2).Clip().Background(p.Elevated)
		bar.Children(func() { ui.Box(c).WidthPercent(done * 100).Height(4).Radius(2).Background(p.Accent) })
		if dialogClose(c) {
			close()
		}
	})
}

func (f *pollForm) sendNote(c *ui.Context, p *palette) {
	switch {
	case f.closed:
		ui.Text(c.Key("closed"), pollClosedText).FontSize(12).TextColor(p.Text2).Wrap()
	case f.failed != "":
		ui.Text(c.Key("failed"), f.failed).FontSize(12).TextColor(p.Error).Wrap()
	}
}

func pollFoot(c *ui.Context, p *palette, fn func()) {
	ui.Row(c.Key("foot")).Padding(14, 28).Gap(8).AlignItems(ui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(fn)
}

func pollBack(c *ui.Context, p *palette) bool {
	b := ui.ButtonBase(c.Key("back")).Label("Back").Row().Gap(6).PaddingY(6).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
	fg := cond(b.Hovered(), p.Text, p.Text2)
	b.Children(func() {
		ui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(fg)
		ui.Text(c, "Back").FontSize(14).TextColor(fg)
	})
	return b.Clicked()
}

func (a *App) pollQuestionsView(c *ui.Context, p *palette, f *pollForm, close func()) {
	screen, n := f.screen()
	pollHead(c, p, fmt.Sprintf("%d of %d", f.step+1, n), float32(f.step+1)/float32(n), close)
	ui.Scroll(c.Key("screen:" + screen.id)).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(12, 28, 20, 28).MinHeight(330).Children(func() {
			if f.step == 0 {
				ui.Text(c, "Every question is optional. Answers are anonymous, and Radar never sends cluster data.").FontSize(12).LineHeight(1.6).TextColor(p.Text2).Wrap().PaddingBottom(12)
			}
			if screen.title != "" {
				ui.Text(c, screen.title).FontSize(16).FontWeight(600).TextColor(p.Text).Wrap()
			}
			for i, q := range screen.questions {
				f.questionView(c.Key(q.ID), p, q, screen.title != "", i == 0)
			}
			ui.Column(c).PaddingTop(16).Children(func() { f.sendNote(c, p) })
		})
	})
	pollFoot(c, p, func() {
		if f.step > 0 && !f.sending && pollBack(c, p) {
			f.back()
		}
		ui.Box(c).Grow(1)
		label := "Next"
		switch {
		case f.closed:
			label = "Done"
		case f.sending:
			label = "Sending…"
		case f.step+1 >= n && !f.contactAsked:
			label = "Finish"
		}
		if a.settingsButton(c.Key("next"), label, setBrand, f.sending) {
			if f.closed {
				close()
			} else {
				a.pollNext()
			}
		}
	})
}

func (f *pollForm) questionView(c *ui.Context, p *palette, q pollQuestion, compact, first bool) {
	top := float32(0)
	switch {
	case compact:
		top = cond[float32](first, 16, 20)
	case !first:
		top = 24
	}
	ui.Column(c).PaddingTop(top).Children(func() {
		ui.Text(c, q.Title).FontSize(cond[float32](compact, 14, 16)).FontWeight(cond(compact, 500, 600)).TextColor(p.Text).Wrap()
		if q.Hint != "" {
			ui.Text(c, q.Hint).FontSize(12).TextColor(p.Text3).PaddingTop(4)
		}
		options := orderedOptions(q, f.seed)
		if len(options) > 0 {
			option := func(i int) ui.Element { return f.optionView(c.Key(options[i].ID), p, q, options[i]) }
			ui.Column(c.Key("options")).PaddingTop(cond[float32](compact, 8, 16)).Gap(6).Children(func() {
				if compact {
					twoColumns(c, len(options), 6, 6, option)
					return
				}
				for i := range options {
					option(i)
				}
			})
		}
		if q.Kind != "text" && (q.TextOption == "" || !slices.Contains(f.answers[q.ID].Choices, q.TextOption)) {
			return
		}
		ui.Column(c.Key("text")).PaddingTop(12).Gap(6).Children(func() {
			label, rows := q.Title, 4
			if q.Kind != "text" {
				label, rows = "Tell us more", 2
				ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(p.Text)
			}
			if field.TextArea(c.Key("in"), f.text(q.ID), field.TextAreaProps{Placeholder: q.TextPlaceholder, MinRows: rows}).Label(label).Changed() {
				f.keepText(q.ID)
			}
		})
	})
}

func (f *pollForm) optionView(c *ui.Context, p *palette, q pollQuestion, o pollOption) ui.Element {
	on := slices.Contains(f.answers[q.ID].Choices, o.ID)
	single := q.Kind == "single"
	var b ui.Element
	changed := false
	if single {
		picked := cond(on, o.ID, "")
		b = ui.RadioBase(c, &picked, o.ID)
		// A second click takes the answer back: every question is optional.
		changed = b.Changed() || on && b.Clicked()
	} else {
		checked := on
		b = ui.CheckboxBase(c, &checked)
		changed = b.Changed()
	}
	b.Label(o.Label).Row().Gap(10).Padding(8, 12).Radius(6).AlignItems(ui.Start).Justify(ui.Start).Cursor(ui.CursorPointer)
	if changed {
		ans := f.answers[q.ID]
		ans.Choices = toggleChoice(q, ans.Choices, o.ID)
		f.answers[q.ID] = ans
	}
	hovered := b.Hovered()
	b.Border(1, cond(on, p.Accent.Alpha(0.6), p.Border))
	switch {
	case on:
		b.Background(p.AccentMuted)
	case hovered:
		b.Background(p.Hover)
	}
	return b.Children(func() {
		mark := ui.Box(c).Size(14, 14).Radius(cond[float32](single, 7, 3)).Shrink(0).MarginTop(3).Center().
			Border(1, cond(on, p.Accent, p.Text3)).Background(cond(on, p.Accent, p.Surface))
		mark.Children(func() {
			switch {
			case on && single:
				ui.Box(c).Size(6, 6).Radius(3).Background(rsWhite)
			case on:
				ui.Icon(c, lucide.Check()).FontSize(10).TextColor(rsWhite)
			}
		})
		ui.Text(c, o.Label).FontSize(14).TextColor(cond(on || hovered, p.Text, p.Text2)).Wrap().Grow(1).Basis(0).MinWidth(0)
	})
}

func (a *App) pollContactView(c *ui.Context, p *palette, f *pollForm, close func()) {
	pollHead(c, p, "Almost done", 1, close)
	ask := "Could one of Radar's founders set up a 20-minute call with you?"
	ui.Scroll(c.Key("contact")).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(16, 28, 20, 28).Gap(6).MinHeight(330).Children(func() {
			if wrote := pruneAnswers(currentPoll, f.answers)["better"].Text; wrote != "" {
				ui.Text(c, "You wrote:").FontSize(14).TextColor(p.Text2)
				ui.Text(c, "“"+wrote+"”").FontSize(14).Italic().TextColor(p.Text).Wrap().MaxLines(3).PaddingLeft(12).BorderWidth(0, 0, 0, 2).BorderColor(p.Border)
				ui.Text(c, "We'd love to hear more.").FontSize(14).TextColor(p.Text2).PaddingTop(6)
				ui.Text(c, ask).FontSize(16).FontWeight(600).TextColor(p.Text).Wrap()
				ui.Text(c, "Not a sales call, just product feedback.").FontSize(14).TextColor(p.Text2)
			} else {
				ui.Text(c, ask).FontSize(16).FontWeight(600).TextColor(p.Text).Wrap()
				ui.Text(c, "We'd love to hear how you use Radar and what gets in your way. Not a sales call.").FontSize(14).TextColor(p.Text2).Wrap()
			}
			ui.Text(c, "Your email").FontSize(14).FontWeight(500).TextColor(p.Text).PaddingTop(14)
			in := field.Input(c.Key("email"), &f.email, field.InputProps{Placeholder: "you@example.com", Invalid: f.emailMissing}).Label("Your email")
			if in.Changed() && looksLikeEmail(f.email) {
				f.emailMissing = false
			}
			ui.Text(c, "We'll see it next to your answers. Used only to reach you. No newsletter.").FontSize(12).TextColor(p.Text2).Wrap()
			if f.emailMissing {
				ui.Text(c.Key("missing"), "Add your email so we can reach you.").FontSize(12).TextColor(p.Warning)
			}
			f.sendNote(c, p)
		})
	})
	pollFoot(c, p, func() {
		if f.sending {
			ui.Text(c, "Sending…").FontSize(14).TextColor(p.Text2)
		} else if pollBack(c, p) {
			f.back()
		}
		ui.Box(c).Grow(1)
		if f.closed {
			if a.settingsButton(c.Key("done"), "Done", setBrand, false) {
				close()
			}
			return
		}
		// Two answers of equal weight: neither is the right one.
		if a.settingsButton(c.Key("no"), "No thanks", setSecondary, f.sending) {
			a.finishPoll(false)
		}
		if a.settingsButton(c.Key("yes"), "Sure, get in touch", setSecondary, f.sending) {
			a.finishPoll(true)
		}
	})
}

func (a *App) pollThanksView(c *ui.Context, p *palette, f *pollForm, close func(), cloud func(cloudView)) {
	ui.Column(c.Key("thanks")).Padding(24, 28, 20, 28).Gap(16).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Thanks. This goes straight into what we build next.").FontSize(16).FontWeight(600).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0)
			if dialogClose(c) {
				close()
			}
		})
		if f.contact == contactFailed || f.contact == contactSending {
			ui.Column(c.Key("contact")).Gap(6).Children(func() {
				ui.Text(c, "Your answers arrived, but your email didn't go through.").FontSize(14).TextColor(p.Text2).Wrap()
				if setLink(c, p, "again", cond(f.contact == contactSending, "Sending…", "Send the email again"), f.contact == contactSending) {
					a.resendPollContact()
				}
			})
		}
		line := closingLineFor(f.sent, a.cloudHints())
		text := ""
		switch line {
		case closeNone:
			return
		case closeEnough:
			ui.Text(c, "Good to hear. Thanks for using Radar.").FontSize(14).TextColor(p.Text2)
			return
		case closeSelfHost:
			text = "You said a hosted service isn't an option. Radar Cloud also runs inside your own network, including air-gapped ones."
		case closeFreeTier:
			text = "You mentioned price. Radar Cloud has a free tier, so you can try it on a few clusters without paying."
		case closeFirst:
			text = "You hadn't heard of it, so in short: " + pollCloudWhat
		case closeHeard:
			text = "In case you want a quick look: " + pollCloudWhat
		case closeLooked:
			text = "In case it's been a while since you looked: " + pollCloudWhat
		default:
			text = pollCloudWhat
		}
		ui.Column(c.Key("cloud")).PaddingTop(16).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap()
			const where = "It's the cloud button in the top bar, whenever you want a look."
			b := ui.ButtonBase(c.Key("where")).Label(where).Row().Gap(6).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Icon(c, lucide.Cloud()).FontSize(14).TextColor(emerald500)
				t := ui.Text(c, where).FontSize(14).TextColor(p.Text)
				if b.Hovered() {
					t.Underline()
				}
			})
			if b.Clicked() {
				cloud(cond(line == closeSelfHost, cloudSelfManaged, cloudPitch))
			}
		})
	})
	pollFoot(c, p, func() {
		ui.Box(c).Grow(1)
		if a.settingsButton(c.Key("done"), "Done", setBrand, false) {
			close()
		}
	})
}
