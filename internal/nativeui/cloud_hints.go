package nativeui

import (
	"net/url"
	"regexp"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// In-context pointers to Radar Cloud, as the web UI's cloudHints show them.
// Each opens the one Cloud dialog, tagged with the hint it came from, and
// shows only where the top bar's Radar Cloud button does (cloudHints). None
// of them asks the cluster anything: a cluster already found connected is
// known only from a lookup the Cloud dialog itself made.

const (
	hintAISetup  = "ai-setup"
	hintAIShared = "ai-shared"
	hintSettings = "settings-ai"
	hintShare    = "share"
	hintMCP      = "mcp"

	// cloudShareShows is how many link copies offer Radar Cloud, then the
	// icon just copies (CLOUD_SHARE_SHOWS).
	cloudShareShows = 3
)

func (a *App) cloudHintHidden(entry string) bool { return a.nudge.saved.CloudHintsHidden[entry] }

// hideCloudHint closes a hint for good.
func (a *App) hideCloudHint(entry string) {
	if a.nudge.saved.CloudHintsHidden == nil {
		a.nudge.saved.CloudHintsHidden = map[string]bool{}
	}
	a.nudge.saved.CloudHintsHidden[entry] = true
	a.saveNudges()
}

// cloudSentence is a hint's sentence with "Radar Cloud" in it as a faint
// link (CloudHintLink): the sentence's own colour, quietly underlined, so it
// stays a remark rather than a call to action. leave runs first, to close what
// the hint sits in, and says whether it did.
func (a *App) cloudSentence(c *ui.Context, p *palette, size float32, color ui.Color, before, entry, after string, leave func() bool) {
	ui.RichText(c).FontSize(size).LineHeight(1.5).TextColor(color).Wrap().MinWidth(0).Children(func() {
		if before != "" {
			ui.Text(c.Key("before"), before).TextColor(color)
		}
		l := ui.Text(c.Key("link"), "Radar Cloud").Underline().UnderlineOffset(2).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Radar Cloud")
		l.TextColor(cond(l.Hovered(), p.Text, color)).DecorationColor(cond(l.Hovered(), p.Text2, p.Border))
		if l.Clicked() {
			if leave == nil || leave() {
				a.openCloud(entry, cloudPitch)
			}
		}
		if after != "" {
			ui.Text(c.Key("after"), after).TextColor(color)
		}
	})
}

// agentSetupCloudRow is AgentSetupCloudRow: one more option under the agent
// CLIs, drawn like them, whose arrow points on to the Cloud dialog.
func (a *App) agentSetupCloudRow(c *ui.Context, p *palette) {
	if !a.cloudHints() {
		return
	}
	ui.Column(c.Key("cloud")).Gap(8).Padding(12).Radius(8).Background(p.Well).Border(1, p.Border).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Radar Cloud").FontSize(14).FontWeight(500).TextColor(p.Text).Grow(1)
			b := ui.ButtonBase(c.Key("learn")).Label("Learn more").Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			b.Children(func() {
				fg := cond(b.Hovered(), p.Text, p.Text3)
				ui.Text(c, "Learn more").FontSize(12).TextColor(fg)
				ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(fg)
			})
			if b.Clicked() {
				a.openCloud(hintAISetup, cloudPitch)
			}
		})
		ui.Text(c, "Runs investigations for you, with no agent CLI or API key on this machine. It can also start one when an alert fires.").
			FontSize(12).LineHeight(1.5).TextColor(p.Text2).Wrap().Padding(6, 8).Radius(6).Background(p.Elevated)
	})
}

// sharedInstallAI is whether investigations are off because Radar is a team
// installation, which is when the Issues page says so once.
func (a *App) sharedInstallAI() bool {
	v := a.ai
	return a.cloudHints() && v.agentsLoaded && !v.agents.Eligible && v.agents.UnavailableReason == "shared"
}

// sharedInstallAILine is SharedInstallAiLine. The X hides it for good.
func (a *App) sharedInstallAILine(c *ui.Context, p *palette) {
	if a.cloudHintHidden(hintAIShared) {
		return
	}
	if !a.ai.agentsLoaded && !a.ai.agentsLoading && a.cloudHints() {
		a.loadAIAgents(false)
	}
	if !a.sharedInstallAI() {
		return
	}
	ui.Row(c.Key("ai-shared")).Gap(10).Padding(8, 12).Radius(8).AlignItems(ui.Center).Background(p.Well).Border(1, p.Border).Label("Note").Children(func() {
		ui.Icon(c, lucide.Sparkles()).FontSize(14).TextColor(p.Text3).Shrink(0)
		ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			a.cloudSentence(c, p, 12, p.Text3, "AI investigations aren't available in this shared installation. Run Radar locally with an agent CLI, or use ", hintAIShared, ".", nil)
		})
		if a.iconButton(c.Key("hide"), lucide.X(), "Don't show again", p.Text3) {
			a.hideCloudHint(hintAIShared)
		}
	})
}

// mcpCloudLine is McpCloudLine: what this endpoint covers and what Radar
// Cloud's covers, under the endpoint. This Radar runs on this machine.
func (a *App) mcpCloudLine(c *ui.Context, p *palette, closeDialog func() bool) {
	d := &a.cloud
	if !a.cloudHints() || a.cloudHintHidden(hintMCP) {
		return
	}
	ui.Row(c.Key("mcp-cloud")).Gap(8).AlignItems(ui.Start).PaddingX(2).Children(func() {
		ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			var connected *cloudRadar
			if d.found.ok && d.found.err == nil && len(d.found.data.Connected) > 0 && d.context == a.context {
				connected = &d.found.data.Connected[0]
			}
			if connected != nil && connected.ClusterURL != "" && d.offer.AppURL != "" {
				agents := d.offer.AppURL + "/agents" + cloudSignupQuery + "&utm_content=mcp-dialog-agents-link"
				ui.RichText(c).FontSize(12).LineHeight(1.5).TextColor(p.Text3).Wrap().MinWidth(0).Children(func() {
					ui.Text(c.Key("a"), "This cluster is already connected to ").TextColor(p.Text3)
					l := ui.Text(c.Key("link"), "Radar Cloud").Underline().UnderlineOffset(2).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Radar Cloud")
					l.TextColor(cond(l.Hovered(), p.Text, p.Text3))
					if l.Clicked() {
						a.openLink(agents)
					}
					ui.Text(c.Key("b"), ". Set up an agent there to use one endpoint for every connected cluster.").TextColor(p.Text3)
				})
				return
			}
			a.cloudSentence(c, p, 12, p.Text3, "This endpoint covers this cluster while Radar runs on this machine. ", hintMCP,
				" gives one endpoint for every connected cluster, reachable from anywhere.", closeDialog)
		})
		if a.iconButton(c.Key("hide"), lucide.X(), "Hide this line", p.Text3) {
			a.hideCloudHint(hintMCP)
		}
	})
}

// shareMenu is the popup a copied link opens while it may offer Radar Cloud.
type shareMenu struct {
	open      bool
	withCloud bool
	key       string // the link it belongs to
}

// shareCloudOffered decides, at the copy, whether this popup offers Radar
// Cloud, and counts the offer.
func (a *App) shareCloudOffered() bool {
	if !a.cloudHints() || a.cloudHintHidden(hintShare) || a.nudge.saved.CloudShareShown >= cloudShareShows {
		return false
	}
	a.nudge.saved.CloudShareShown++
	a.saveNudges()
	return true
}

var cloudClusterPath = regexp.MustCompile(`^/c/[A-Za-z0-9_-]{1,64}`)

// cloudViewURL is cloudViewUrl: the same view under the cluster's page in
// Radar Cloud, keeping the query the cluster URL carries and dropping ctx.
func cloudViewURL(clusterURL, link string) string {
	base, err := url.Parse(clusterURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return ""
	}
	cluster := cloudClusterPath.FindString(base.Path)
	if cluster == "" {
		return ""
	}
	target, err := url.Parse(link)
	if err != nil {
		return ""
	}
	out := url.URL{Scheme: base.Scheme, Host: base.Host, Path: cluster}
	if target.Path != "/" {
		out.Path += target.Path
	}
	q := base.Query()
	for k, vs := range target.Query() {
		if k == "ctx" {
			continue
		}
		q.Del(k)
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	out.RawQuery = q.Encode()
	return out.String()
}

// shareLinkButton copies link. The first few copies also open a popup that
// confirms the copy, says the link is local, and offers Radar Cloud for a
// link the team can open (ShareLinkButton).
func (a *App) shareLinkButton(c *ui.Context, link, note string) {
	p := a.pal()
	m := &a.cloud.share
	b := ui.ButtonBase(c).Label("Copy link").Row().Size(28, 28).Radius(8).Justify(ui.Center).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Tooltip("Copy link: opens this in a browser on this computer, while Radar runs")
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Icon(c, lucide.Link()).FontSize(18).TextColor(p.Text2) })
	if b.Clicked() {
		if m.open && m.key == link {
			m.open = false
		} else {
			c.WriteClipboard(link)
			if a.shareCloudOffered() {
				*m = shareMenu{open: true, withCloud: true, key: link}
			} else {
				a.notice = note
			}
		}
	}
	if !m.open || m.key != link {
		return
	}
	ui.PopoverBase(c.Key("share-menu"), b, &m.open, func(panel ui.Element) {
		popupPanel(panel, p, 288, "Link copied").Children(func() {
			ui.Column(c).Padding(4).Children(func() {
				ui.Row(c).Gap(8).Padding(8, 10).AlignItems(ui.Start).Children(func() {
					ui.Icon(c, lucide.Check()).FontSize(16).TextColor(p.Success).Shrink(0).MarginTop(1)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						ui.Text(c, "Local link copied").FontSize(14).FontWeight(500).TextColor(p.Text)
						ui.Text(c, "Works on this computer only ("+a.client.host+")").FontSize(12).TextColor(p.Text3).Wrap()
					})
				})
				if m.withCloud && a.cloudHints() {
					a.cloudShareItem(c, p, m, link)
				}
			})
		})
	})
}

// cloudShareItem is CloudShareItem. Without the Cloud dialog's own lookup it
// cannot tell whether the cluster is connected, and says so.
func (a *App) cloudShareItem(c *ui.Context, p *palette, m *shareMenu, link string) {
	d := &a.cloud
	var connected *cloudRadar
	looked := d.driver() && d.found.ok && d.found.err == nil && d.context == a.context
	if looked && len(d.found.data.Connected) > 0 {
		connected = &d.found.data.Connected[0]
	}
	href := ""
	if connected != nil && connected.ClusterURL != "" {
		href = cloudViewURL(connected.ClusterURL, link)
	}
	title, sub := "Get a team link", "Connect this cluster to Radar Cloud to share any view"
	switch {
	case href != "":
		title, sub = "Open in Radar Cloud", "This view, where your team can open it"
	case connected != nil:
		title, sub = "Share from Radar Cloud", "This cluster is already connected to Radar Cloud"
	case d.driver() && !looked:
		title, sub = "Share with Radar Cloud", "See how this cluster can share views with your team"
	}
	ui.Row(c.Key("cloud")).AlignItems(ui.Start).Children(func() {
		b := ui.ButtonBase(c.Key("item")).Label(title).Column().AlignItems(ui.Start).Gap(2).Padding(8, 10).Radius(6).Grow(1).Basis(0).MinWidth(0).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
				if href != "" {
					ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(p.Text3)
				}
			})
			ui.Text(c, sub).FontSize(12).TextColor(p.Text3).Wrap()
		})
		if b.Clicked() {
			m.open = false
			if href != "" {
				a.openLink(href)
			} else {
				a.openCloud(hintShare, cloudPitch)
			}
		}
		x := ui.ButtonBase(c.Key("hide")).Label("Don't show Radar Cloud here again").Tooltip("Don't show this again").Size(24, 24).Radius(4).
			Center().Shrink(0).Cursor(ui.CursorPointer).MarginTop(6)
		if x.Hovered() {
			x.Background(p.Hover)
		}
		x.Children(func() { ui.Icon(c, lucide.X()).FontSize(14).TextColor(p.Text3) })
		if x.Clicked() {
			a.hideCloudHint(hintShare)
			m.open = false
		}
	})
}

func (a *App) settingsOperatorManaged() bool { return a.configManaged }

// settingsAICloud is the AI section of an installation its operator manages,
// where local investigations cannot run.
func (a *App) settingsAICloud(c *ui.Context, p *palette, d *settingsDialog) {
	const lead = "Local AI investigations are unavailable in a shared installation. Use local Radar with an agent CLI, or "
	if !a.cloudHints() {
		ui.Text(c, lead+"Radar Cloud.").FontSize(14).TextColor(p.Text2).Wrap()
		return
	}
	a.cloudSentence(c, p, 14, p.Text2, lead, hintSettings, ".", func() bool {
		// Through the close guard: unsaved edits still ask first.
		d.requestClose()
		return !d.open
	})
}
