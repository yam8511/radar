package nativeui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

var (
	emerald400 = rgbHex(0x34d399)
	emerald500 = rgbHex(0x10b981)
	emerald600 = rgbHex(0x059669)
	emerald950 = rgbHex(0x022c22)
)

// cloudAssurances stand in until, or unless, the Hub states its own.
var cloudAssurances = []string{
	"Secure outbound-only tunnel",
	"Disconnect and delete your data anytime",
	"SOC 2 Type II · SSO & SCIM on Enterprise",
	"3 clusters free, no card required",
}

func (a *App) emerald() ui.Color { return cond(a.shell.dark, emerald400, emerald600) }

// cloudButton is the top bar's way into the Radar Cloud dialog. Its dot shows
// until the dialog was opened once, and while a connection is being made.
func (a *App) cloudButton(c *ui.Context) {
	d := &a.cloud
	if d.offer == nil || a.OpenURL == nil {
		return
	}
	d.followContext(a)
	p := a.pal()
	b := ui.ButtonBase(c.Key("cloud")).Label("Radar Cloud").Size(28, 28).Radius(6).Center().Shrink(0).Cursor(ui.CursorPointer)
	b.Background(cond(b.Hovered(), p.Hover, p.Elevated))
	dot := d.status.active() || !a.nudge.saved.CloudSeen
	b.Children(func() {
		ui.Icon(c, lucide.Cloud()).FontSize(16).TextColor(cond(b.Hovered(), p.Text, p.Text2))
		if dot {
			ui.Box(c.Key("dot")).Absolute().Top(2).Right(2).Size(7, 7).Radius(4).Background(emerald500)
		}
	})
	if !d.open {
		ui.TooltipBase(c, b, func(tip ui.Element) {
			tip.Column().Gap(2).MaxWidth(300).Padding(8, 10).Margin(6).Radius(6).Background(p.Raised).Border(1, p.BorderLight).Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.2)).Children(func() {
				ui.Text(c, "Meet Radar Cloud").FontSize(12).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "See all your clusters in one place, share with your team, and get alerts and automatic AI investigations.").FontSize(12).TextColor(p.Text2).Wrap()
			})
		})
	}
	if b.Clicked() {
		a.openCloud("", cloudPitch)
	}
	// The poll's last screen names this button, so it lights up meanwhile.
	if a.pollPointsAtCloud() {
		b.Background(emerald500.Alpha(0.2)).Border(2, emerald500).Shadow(0, 0, 14, 2, emerald400.Alpha(0.6))
	}
}

func (a *App) cloudView(c *ui.Context) {
	d := &a.cloud
	if !d.open || d.offer == nil {
		return
	}
	p := a.pal()
	if !overlayDialog(c.Key("cloud-dialog"), p, "Radar Cloud", 580, func(_ ui.Element, close func()) {
		flow := d.inFlow && (d.blocked != nil || d.preparing || d.status.live())
		ui.Row(c.Key("head")).Padding(24, 20, 16, 32).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
			radarSweep(c)
			ui.Text(c, "RADAR CLOUD").Font(fontMono).FontSize(16).LetterSpacing(1.9).TextColor(a.emerald()).Grow(1)
			if dialogClose(c) {
				close()
			}
		})
		switch {
		// Asking for the Self-Managed view wins over a connection being made,
		// which goes on; Back returns to it.
		case d.selfManaged:
			a.cloudSelfManagedView(c, p)
		case flow:
			cloudScroll(c, "flow", func() { a.cloudFlowView(c, p) })
		default:
			cloudScroll(c, "pitch", func() { a.cloudPitchView(c, p) })
			a.cloudFooter(c, p, close)
		}
	}) {
		d.open = false
	}
}

func cloudScroll(c *ui.Context, key string, fn func()) {
	ui.Scroll(c.Key(key)).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).PaddingX(32).PaddingBottom(20).Children(fn)
	})
}

// radarSweep is the sign above the dialog: a scope with its beam.
func radarSweep(c *ui.Context) {
	ui.Box(c).Size(30, 30).Radius(15).Shrink(0).Center().Background(rgbHex(0x03180f)).Border(1, emerald400.Alpha(0.6)).Shadow(0, 0, 12, 0, emerald500.Alpha(0.35)).
		ConicGradient(ui.ConicGradient{Angle: 300, Stops: []ui.GradientStop{
			{Color: rgbHex(0x03180f)}, {Color: rgbHex(0x064e3b), At: 0.14}, {Color: rgbHex(0xa7f3d0), At: 0.25}, {Color: rgbHex(0x03180f), At: 0.251}, {Color: rgbHex(0x03180f), At: 1},
		}}).Children(func() {
		ui.Box(c).Size(16, 16).Radius(8).Border(1, emerald600.Alpha(0.6))
	})
}

// cloudCTA is the dialog's one green button.
func cloudCTA(c *ui.Context, label string, icon *ui.SVG, disabled bool) bool {
	b := ui.ButtonBase(c).Label(label).Row().Gap(6).Padding(9, 20).Radius(10).AlignItems(ui.Center).Shrink(0).Disabled(disabled)
	b.Background(cond(b.Hovered() && !disabled, emerald400, emerald500))
	if disabled {
		b.Opacity(0.6)
	} else {
		b.Cursor(ui.CursorPointer).Shadow(0, 0, cond[float32](b.Hovered(), 30, 22), 0, emerald500.Alpha(cond[float32](b.Hovered(), 0.5, 0.35)))
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(13.5).FontWeight(700).TextColor(emerald950).SingleLine()
		if icon != nil {
			ui.Icon(c, icon).FontSize(14).TextColor(emerald950)
		}
	})
	return b.Clicked() && !disabled
}

// cloudText is a paragraph of the dialog, with a link at its end if it has one.
func (a *App) cloudText(c *ui.Context, p *palette, size float32, text, link, url string) ui.Element {
	clicked := false
	e := ui.RichText(c).FontSize(size).LineHeight(1.6).TextColor(p.Text2).Wrap()
	e.Children(func() {
		if text != "" {
			ui.Text(c, text+cond(link != "", " ", ""))
		}
		if link != "" {
			clicked = inlineLink(c.Key("link"), p, link)
		}
	})
	if clicked {
		a.openLink(url)
	}
	return e
}

func (a *App) cloudPitchView(c *ui.Context, p *palette) {
	d := &a.cloud
	ui.Text(c, "Close the laptop. Radar keeps watching.").FontSize(22).FontWeight(600).TextColor(p.Text).Wrap()
	ui.Text(c, "Radar Cloud is the hosted side of Radar: alerts, AI root cause and every cluster in one place, for you and your team.").
		FontSize(14).LineHeight(1.6).TextColor(p.Text2).Wrap().PaddingTop(10)
	ui.RichText(c, ui.Span{Text: "The Radar you're running "}, ui.Span{Text: "stays free and open source, always.", Weight: 600, Color: p.Text}).
		FontSize(14).LineHeight(1.6).TextColor(p.Text2).Wrap().PaddingTop(6)
	ui.Column(c.Key("highlights")).Gap(10).PaddingTop(22).Children(func() {
		for _, h := range []struct {
			icon       func() *ui.SVG
			lead, rest string
		}{
			{lucide.Bell, "Alerts", " to Slack or any webhook. One per failure, not per crash-looping pod."},
			{lucide.Sparkles, "AI investigations", ": root cause with evidence, automatic on alerts or on demand"},
			{lucide.Users, "Your team", ": share any view with just a link, scoped by your existing RBAC"},
			{lucide.Globe, "Every cluster", ": the whole fleet in one view and one MCP endpoint"},
			{lucide.History, "History", ": events and changes kept long after Kubernetes deletes them"},
		} {
			ui.Row(c.Key(h.lead)).Gap(10).AlignItems(ui.Start).Children(func() {
				ui.Icon(c, h.icon()).FontSize(16).TextColor(a.emerald()).Shrink(0).MarginTop(2)
				ui.RichText(c, ui.Span{Text: h.lead, Weight: 500, Color: p.Text}, ui.Span{Text: h.rest}).
					FontSize(13).LineHeight(1.5).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
			})
		}
	})
	ui.Box(c).Height(18)
	cloudFold(c, p, "more", "How it works and what it costs", &d.moreOpen, func() {
		ui.Column(c.Key("more-body")).PaddingLeft(18).PaddingTop(10).Gap(14).Children(func() {
			lead := "Radar runs in your cluster and tunnels outward to Radar Cloud, so there's no ingress to open."
			if d.driver() && a.conn.State == "connected" {
				lead = "Setup runs here in the app: Radar is installed in your cluster and tunnels outward to Radar Cloud, so there's no ingress to open."
			}
			a.cloudText(c.Key("how"), p, 12, lead+" Live views are fetched from your cluster when someone opens them, within their permissions. Radar Cloud stores event history, changes and investigation results, so you can go back in time to debug.", "", "")
			section := func(title, text, link, url string) {
				ui.Column(c.Key(title)).Gap(2).Children(func() {
					ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(p.Text)
					a.cloudText(c, p, 12, text, link, url)
				})
			}
			section("Investigations", "In our public benchmark, the same agent diagnosed faults 3× faster on average with Radar than with plain kubectl, and Radar answered 1.6–3.6× faster on average than the other AI SRE tools we tested. Run it automatically on the alert rules you choose, or on demand from any issue, with no CLI or API key.",
				"See the benchmarks →", "https://radarhq.io/benchmark")
			section("What it costs", "Radar Cloud is "+firstNonEmpty(d.info.data.FreeTier, "free for 3 clusters")+", including 100 investigations a month. Paid plans add investigations for every cluster, with optional $1 overage, plus enterprise features like SSO, SCIM and audit logs.",
				"See pricing →", "https://radarhq.io/pricing")
			a.cloudText(c.Key("who"), p, 12, "Built in the open by Skyhook, a CNCF Silver member and a small team you can actually talk to.", "Meet us →", "https://radarhq.io/about")
		})
	})
}

func cloudFold(c *ui.Context, p *palette, key, label string, open *bool, body func()) {
	b := ui.ButtonBase(c.Key(key)).Label(label).Row().Gap(6).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
	fg := cond(b.Hovered(), p.Text, p.Text2)
	b.Children(func() {
		ui.Icon(c, cond(*open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(fg)
		ui.Text(c, label).FontSize(12.5).TextColor(fg).Underline().UnderlineOffset(2)
	})
	if b.Clicked() {
		*open = !*open
	}
	if *open {
		body()
	}
}

// cloudNote is a boxed remark above the footer's buttons.
func cloudNote(c *ui.Context, p *palette, spans ...ui.Span) {
	ui.Box(c).Padding(12).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.RichText(c, spans...).FontSize(12).LineHeight(1.6).TextColor(p.Text2).Wrap()
	})
}

func (p *palette) code(s string) ui.Span {
	return ui.Span{Text: s, Font: fontMono, Size: 11, Color: p.Text}
}

func (a *App) cloudFooter(c *ui.Context, p *palette, close func()) {
	d := &a.cloud
	driver, connected := d.driver(), a.conn.State == "connected"
	var found *cloudRadar
	if driver && connected && d.found.err == nil && len(d.found.data.Connected) > 0 {
		found = &d.found.data.Connected[0]
	}
	browser := d.tag(cloudSignupURL(d.appURL(), "driver-footer-browser-link", d.handoff))
	ui.Column(c.Key("foot")).Padding(20, 32).Gap(12).Shrink(0).Background(p.Base).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		if d.info.data.Notice != "" {
			cloudNote(c.Key("notice"), p, ui.Span{Text: d.info.data.Notice})
		}
		if found != nil {
			spans := []ui.Span{
				{Text: "This cluster is already connected to Radar Cloud.", Weight: 600, Color: p.Text},
				{Text: " Found release "}, p.code(firstNonEmpty(found.Release, found.Deployment)), {Text: " in namespace "}, p.code(found.Namespace),
			}
			switch {
			case found.HubHost != "":
				spans = append(spans, ui.Span{Text: " configured for a Radar Cloud at "}, p.code(found.HubHost), ui.Span{Text: " — open that one to see this cluster."})
			case found.ClusterURL != "":
				spans = append(spans, ui.Span{Text: " configured to connect. Open Radar Cloud to see it; if it isn’t there, its page shows the recovery options."})
			default:
				spans = append(spans, ui.Span{Text: " with Cloud settings Radar can’t read from here. Look for it in Radar Cloud; if it isn’t there, an admin can recover the pairing with "},
					p.code("radar cloud status"), ui.Span{Text: "."})
			}
			if n := len(d.found.data.Connected) - 1; n > 0 {
				spans = append(spans, ui.Span{Text: fmt.Sprintf(" %s carry Cloud settings too.", plural(n, "more install", "more installs"))})
			}
			cloudNote(c.Key("found"), p, spans...)
		}
		ui.Row(c.Key("buttons")).Gap(16).AlignItems(ui.Center).Children(func() {
			switch {
			case found != nil:
				// Another Hub is named, not linked: the link would open ours.
				if found.HubHost == "" && cloudCTA(c.Key("cta"), cond(found.ClusterURL != "", "Open in Radar Cloud", "Open Radar Cloud"), nil, false) {
					a.openLink(d.tag(firstNonEmpty(found.ClusterURL, d.appURL()+"/clusters")))
				}
			case driver && connected:
				label := cond(d.handoff != nil && d.handoff.retryable, "Try again", "Connect this cluster…")
				if cloudCTA(c.Key("cta"), label, nil, d.found.loading) {
					a.prepareCloud()
				}
			case driver:
				if cloudCTA(c.Key("cta"), "Continue in Radar Cloud", nil, false) {
					a.openLink(browser)
				}
			default:
				if cloudCTA(c.Key("cta"), "Try Cloud free", nil, false) {
					a.openLink(d.tag(cloudSignupURL(d.appURL(), "wizard-signup-button", nil)))
				}
			}
			if found == nil && a.settingsButton(c.Key("self"), "Run Radar Cloud yourself", setSecondary, false) {
				d.selfManaged = true
			}
			ui.Box(c).Grow(1)
			if quietButton(c.Key("later"), cond(found != nil, "Close", "Maybe later"), 12, p.Text3, p.Text) {
				close()
			}
		})
		if driver && d.handoff != nil && d.handoff.detail != "" {
			ui.Text(c.Key("detail"), "Radar couldn’t inspect this cluster: "+d.handoff.detail).FontSize(11.5).LineHeight(1.5).TextColor(p.Warning).Wrap().Selectable()
		}
		if driver && connected && found == nil {
			a.cloudText(c.Key("mechanics"), p, 11, "Nothing installs on click. You'll see what gets installed in "+firstNonEmpty(a.context, "this cluster")+" and approve it before anything changes.",
				"Or set up in the browser →", browser)
		}
		items := d.info.data.Assurances
		if len(items) == 0 {
			items = cloudAssurances
		}
		twoColumns(c.Key("assurances"), len(items), 12, 8, func(i int) ui.Element {
			return ui.Row(c.Key(i)).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Check()).FontSize(12).TextColor(a.emerald()).Shrink(0)
				ui.Text(c, items[i]).FontSize(11).TextColor(p.Text3).Wrap().Shrink(1).MinWidth(0)
			})
		})
	})
}

// cloudSelfManagedView: running the control plane at home starts with a Radar
// Cloud account, because the Hub signs the license, so that is step 1 here
// rather than a surprise after the click.
func (a *App) cloudSelfManagedView(c *ui.Context, p *palette) {
	d := &a.cloud
	cloudScroll(c, "self-managed", func() {
		ui.Text(c, "Run Radar Cloud yourself").FontSize(20).FontWeight(600).TextColor(p.Text)
		ui.Text(c, "Run the Radar Cloud control plane in your own infrastructure: the same fleet view, alerts, history and team access, and your cluster data never leaves your network.").
			FontSize(13).LineHeight(1.6).TextColor(p.Text2).Wrap().PaddingTop(6)
		ui.Column(c.Key("steps")).Gap(14).PaddingTop(20).Children(func() {
			for i, s := range [][2]string{
				{"Create your Radar Cloud account", "Your license is issued from it. An existing account works too."},
				{"Generate your install command", "Self-Managed is part of Enterprise, with a 14-day free trial."},
				{"Install the control plane, then connect each cluster", "One Helm command installs it. Then one command per cluster to connect it."},
			} {
				ui.Row(c.Key(i)).Gap(12).AlignItems(ui.Start).Children(func() {
					n := ui.Box(c).Size(20, 20).Radius(10).Center().Shrink(0)
					if i == 0 {
						n.Background(emerald500)
					} else {
						n.Border(1, p.Border)
					}
					n.Children(func() {
						ui.Text(c, fmt.Sprint(i+1)).FontSize(10.5).FontWeight(600).TextColor(cond(i == 0, emerald950, p.Text3))
					})
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						ui.Text(c, s[0]).FontSize(13).FontWeight(500).TextColor(cond(i == 0, p.Text, p.Text2)).Wrap()
						ui.Text(c, s[1]).FontSize(12).LineHeight(1.5).TextColor(p.Text3).Wrap()
					})
				})
			}
		})
		ui.Column(c.Key("stages")).Gap(4).PaddingTop(20).Children(func() {
			for _, s := range [][2]string{
				{"For a trial", ", install it in one cluster and open it with port-forward, no public address needed. To connect more clusters, give it an address they can reach."},
				{"For production", ", connect your own Postgres and your IdP to manage users."},
			} {
				ui.RichText(c.Key(s[0]), ui.Span{Text: s[0], Weight: 500, Color: p.Text2}, ui.Span{Text: s[1]}).FontSize(12).LineHeight(1.6).TextColor(p.Text3).Wrap()
			}
			a.cloudText(c.Key("guide"), p, 12, "", "Read the Self-Managed guide →", selfHostedDocs)
		})
	})
	ui.Row(c.Key("foot")).Padding(16, 32).Gap(12).AlignItems(ui.Center).Shrink(0).Background(p.Base).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		b := ui.ButtonBase(c.Key("back")).Label("Back to Radar Cloud").Row().Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		fg := cond(b.Hovered(), p.Text, p.Text2)
		b.Children(func() {
			ui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(fg)
			ui.Text(c, "Back to Radar Cloud").FontSize(12.5).TextColor(fg)
		})
		if b.Clicked() {
			d.selfManaged = false
		}
		ui.Box(c).Grow(1)
		if cloudCTA(c.Key("signup"), "Create your Radar Cloud account", lucide.ArrowUpRight(), false) {
			a.openLink(d.tag(cloudSignupURL(d.appURL(), "self-managed-signup", nil) + "&intent=self-hosting"))
		}
	})
}

func cloudBusy(c *ui.Context) {
	ui.Box(c).Size(16, 16).Center().Shrink(0).Children(func() { feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil) })
}
