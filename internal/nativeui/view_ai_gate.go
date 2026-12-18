package nativeui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// What stands between a start and its run: a missing agent, the disclosure,
// a sign-in, or every slot taken (web/src/components/diagnose/
// AgentSetupNotice.tsx, AgentControls.tsx, InvestigationCapacityNotice.tsx).

func (a *App) aiStartError(c *ui.Context, p *palette) {
	v := a.ai
	ui.Column(c).Grow(1).Center().Gap(12).Padding(24).Children(func() {
		ui.Text(c, startRefusal(v.startErr)).FontSize(14).TextColor(p.Text2).TextAlign(ui.Center).MaxWidth(560).Selectable()
		ui.Row(c).Gap(8).Children(func() {
			if strings.TrimSpace(v.ask.text) != "" && a.settingsButton(c.Key("back"), "Back to your question", setSecondary, false) {
				v.startErr, v.ask.focus, v.ask.toEnd = nil, true, true
			}
			if a.settingsButton(c.Key("dismiss"), "Dismiss", setSecondary, false) {
				v.startErr = nil
			}
		})
	})
}

// startRefusal says why a run did not start. The connection check's own words
// are about writes, which an investigation is not.
func startRefusal(err error) string {
	switch errorCode(err) {
	case "context_changed":
		return "The cluster changed since this view loaded. Check which cluster you're on and ask again."
	case "cluster_unavailable":
		return "Radar isn't connected to a cluster right now. Ask again once it reconnects."
	}
	return err.Error()
}

func (a *App) aiCapacityView(c *ui.Context, p *palette, cp *aiCapacity) {
	v := a.ai
	target := cp.start.label()
	if cp.context != "" && a.context != "" && cp.context != a.context {
		a.aiCentered(c, p, "The cluster changed since you asked to investigate "+target+
			", so Radar won't start it here. Open the resource in this cluster to investigate it.", "Dismiss", func() { v.capacity = nil })
		return
	}
	known := v.runsLoaded && v.runsErr == nil
	holding := v.holdingSlots()
	free := known && len(holding) < cp.limit
	ui.Scroll(c.Key("capacity")).Fill().Children(func() {
		ui.Column(c).AlignItems(ui.Center).Padding(24, 16).Children(func() {
			ui.Column(c).Width(576).Gap(16).Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					title, text := strconv.Itoa(cp.limit)+" investigations are already running",
						fmt.Sprintf("Radar runs up to %d at a time. Stop one to start %s, or wait for one to finish.", cp.limit, target)
					if free {
						title, text = "A slot is free", "Start "+target+" now."
					}
					ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
					ui.Text(c, text).FontSize(14).TextColor(p.Text2)
				})
				if !known {
					ui.Text(c, "Loading the running investigations…").FontSize(14).TextColor(p.Text3)
				} else if len(holding) > 0 {
					ui.Column(c).Radius(8).Border(1, p.Border).Children(func() {
						for i, r := range holding {
							a.aiHoldingRow(c.Key(r.ID), p, cp, r, i > 0)
						}
					})
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if a.settingsButton(c.Key("start"), "Start investigation", setBrand, known && !free || a.context == "" && cp.context != "") {
						a.startInvestigation(cp.start)
					}
					if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
						v.capacity = nil
					}
				})
			})
		})
	})
}

func (a *App) aiHoldingRow(c *ui.Context, p *palette, cp *aiCapacity, r AIRun, rule bool) {
	label := firstNonEmpty(r.title(), r.Preview, "Investigation")
	stopping := cp.stopping[r.ID] || r.Status == "stopping"
	row := ui.Row(c).Gap(12).Padding(8, 12).AlignItems(ui.Center)
	if rule {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, label).FontSize(14).TextColor(p.Text).SingleLine()
			note := "Started " + ago(r.CreatedAt)
			if stopping {
				note = "Stopping…"
			} else if cp.settled[r.ID] {
				note = "Still running. Radar couldn't stop it; try again."
			}
			ui.Text(c, note).FontSize(12).TextColor(p.Text3)
		})
		if a.settingsButton(c.Key("open"), "Open", setSecondary, false) {
			a.openAIRun(r)
		}
		if a.settingsButton(c.Key("stop"), "Stop", setSecondary, stopping) {
			a.stopHolding(cp, r.ID)
		}
	})
}

var agentInstalls = []struct{ label, install, docs string }{
	{"Claude Code", "npm install -g @anthropic-ai/claude-code", "https://code.claude.com/docs/en/setup"},
	{"Codex", "npm install -g @openai/codex", "https://github.com/openai/codex"},
	{"Cursor CLI", "curl https://cursor.com/install -fsS | bash", "https://cursor.com/docs/cli/overview"},
	{"OpenCode", "npm install -g opencode-ai", "https://opencode.ai/docs/"},
}

func commandBox(c *ui.Context, p *palette, command string) {
	ui.Row(c).Gap(6).Padding(4, 4, 4, 8).Radius(6).AlignItems(ui.Center).Background(p.Elevated).Children(func() {
		ui.Text(c, command).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().Selectable().Grow(1).Basis(0).MinWidth(0)
		action.CopyButton(c, command, action.CopyButtonProps{Size: theme.Small})
	})
}

func (a *App) aiSetup(c *ui.Context, p *palette) {
	v := a.ai
	state, title, text, still := "install", "Set up AI investigations",
		"Radar runs investigations through a coding agent CLI on your own machine, with no Radar cloud and no API key. Install one of these:", "Still not found."
	switch {
	case v.agents.CLIOverride:
		state, title, text, still = "override", "Radar can't run your RADAR_AI_CLI_BIN", "Fix the path, or remove it and restart Radar.", "Still can't run it."
	case len(v.usableAgents()) > 0:
		state, title, text, still = "restart", "AI investigations aren't available right now", "Try again in a moment.", "Still not available."
	}
	ui.Scroll(c.Key("setup")).Fill().Children(func() {
		ui.Column(c).AlignItems(ui.Center).Padding(40, 16).Children(func() {
			ui.Column(c).Width(448).Gap(12).Children(func() {
				ui.Box(c).Size(40, 40).Center().Radius(12).Background(p.Accent.Alpha(0.05)).Border(1, p.Accent.Alpha(0.3)).AlignSelf(ui.Start).Children(func() {
					ui.Icon(c, lucide.Sparkles()).FontSize(20).TextColor(p.AccentText)
				})
				ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(p.Text)
				ui.Text(c, text).FontSize(14).TextColor(p.Text2)
				if state == "install" {
					for _, ag := range agentInstalls {
						ui.Column(c.Key(ag.label)).Gap(8).Padding(12).Radius(8).Background(p.Well).Border(1, p.Border).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Children(func() {
								ui.Text(c, ag.label).FontSize(14).FontWeight(500).TextColor(p.Text).Grow(1)
								if a.OpenURL != nil && homeLink(c, "Docs", 12, p.Text3).Clicked() {
									a.openLink(ag.docs)
								}
							})
							commandBox(c, p, ag.install)
						})
					}
					a.agentSetupCloudRow(c, p)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if a.settingsButton(c.Key("check"), cond(v.agentsLoading, "Checking…", "Check again"), setBrand, v.agentsLoading) {
						v.checkedFor = state
						a.loadAIAgents(true)
					}
					if v.checkedFor == state && !v.agentsLoading {
						ui.Text(c, cond(v.agentsErr != nil, "Couldn't check. Try again.", still)).FontSize(12).TextColor(p.Text2)
					}
				})
				if v.exampleOffered() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Not sure yet?").FontSize(14).TextColor(p.Text2)
						a.exampleLink(c, p)
					})
				}
				ui.Text(c, "Your agent runs locally. Resource details and logs are sent to its model provider under your account, not to Radar.").
					FontSize(12).TextColor(p.Text3)
			})
		})
	})
}

// aiConsentDialog asks over another page; on the investigations page the card
// takes the composer's place.
func (a *App) aiConsentDialog(c *ui.Context, _ *theme.Tokens) {
	cn := a.ai.consent
	if cn == nil || a.page == pageAI {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("ai-consent"), p, "AI investigation", 560, func(_ ui.Element, _ func()) {
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Children(func() { a.consentCard(c, p, cn) })
		})
	})
	if !open && a.ai.consent == cn && !cn.busy {
		a.ai.consent = nil
	}
}

func consentBullets(agent, profile string) []string {
	if profile == "safeguarded" {
		switch agent {
		case "claude":
			return []string{"Radar safeguards disable Claude's built-in tools and limit MCP access to Radar's read-only investigation tools. " +
				"Your Claude settings, hooks, and CLAUDE.md instructions still apply and are outside Radar's control."}
		case "codex":
			return []string{"Radar safeguards exclude your Codex configuration and other MCP servers. " +
				"Codex's sandboxed shell can still read files on this machine; it cannot write or reach the network."}
		}
		return []string{"Radar uses this agent's safeguarded execution profile. Review the agent's documented restrictions before continuing."}
	}
	out := []string{"Radar cannot constrain the agent's other configured tools or MCP servers. " +
		"They may access local files or the network and may be able to change your cluster."}
	switch agent {
	case "claude":
		return append(out, "Claude uses the permissions from your setup; Radar does not override them.")
	case "cursor-agent", "opencode":
		return append(out, aiProfileNote(agent, profile, true))
	}
	return append(out, "Radar still enables the agent CLI's own sandbox, but that sandbox does not constrain external MCP servers.")
}

func (a *App) consentCard(c *ui.Context, p *palette, cn *aiConsent) {
	s := cn.start
	full := s.Profile != "safeguarded"
	about := cond(s.Name == "", "the resources it reads", "this resource")
	box := ui.Column(c.Key("consent-card")).Gap(12).Padding(16).Radius(8)
	if full {
		box.Background(p.Warning.Alpha(0.1)).Border(1, p.Warning.Alpha(0.4))
	} else {
		box.Background(p.Elevated).Border(1, p.Border)
	}
	box.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			icon, color := lucide.ShieldCheck(), p.AccentText
			if full {
				icon, color = lucide.TriangleAlert(), p.Warning
			}
			ui.Icon(c, icon).FontSize(16).TextColor(color)
			ui.Text(c, cond(full, "Run using your "+cn.label+" setup?", "Run an AI investigation with Radar safeguards?")).
				FontSize(14).FontWeight(500).TextColor(p.Text)
		})
		consentSubject(c, p, s)
		body := "This runs your own " + cn.label + " on your machine — no Radar cloud, no API key, no account. " +
			"Radar sends the spec, recent events, and pod logs of " + about + " to it (and on to its model provider under your account, not to Radar). " +
			"Transcripts are kept in your local Radar history on this machine until cleared."
		if !full {
			body += " Radar's investigation tools can only read your cluster."
		}
		ui.Text(c, body).FontSize(14).LineHeight(1.6).TextColor(p.Text2)
		for i, b := range consentBullets(s.Agent, s.Profile) {
			ui.Text(c.Key(i), "• "+b).FontSize(12).TextColor(p.Text3)
		}
		if homeLink(c, "Change the agent and how it runs in Settings", 12, p.AccentText).Clicked() {
			a.openSettings(settingsAI)
		}
		a.signinNotice(c, p, cn)
		if cn.err != nil {
			ui.Row(c).Gap(8).Padding(8).Radius(6).AlignItems(ui.Start).Background(p.Error.Alpha(0.1)).Border(1, p.Error.Alpha(0.3)).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Error).MarginTop(2).Shrink(0)
				ui.Text(c, cn.err.Error()).FontSize(12).TextColor(p.Text).Selectable().Grow(1).Basis(0).MinWidth(0)
			})
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if a.settingsButton(c.Key("consent-no"), "Cancel", setSecondary, cn.busy) {
				a.ai.consent = nil
			}
			label := cond(full, "Continue with my agent setup", "Approve & investigate")
			if cn.waiting {
				label = "Checking sign-in…"
			}
			if a.settingsButton(c.Key("consent-yes"), label, setBrand, cn.busy || cn.waiting) {
				a.approveConsent()
			}
		})
	})
}

func consentSubject(c *ui.Context, p *palette, s aiStart) {
	title, detail := s.label(), s.Question
	if s.Name == "" {
		if s.Question == "" {
			return
		}
		title = strings.Join(strings.Fields(s.Question), " ")
		r := AIRun{Question: s.Question, Namespaces: s.Namespaces, LookBack: s.LookBack}
		if at, err := time.Parse(time.RFC3339Nano, s.AskedAt); err == nil {
			r.AskedAt = at
		}
		detail = r.questionScope(time.Now())
	}
	ui.Column(c).Gap(2).Padding(8, 12).Radius(6).Background(p.Surface).Border(1, p.BorderSubtle).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
		if detail != "" {
			ui.Text(c, detail).FontSize(12).TextColor(p.Text3)
		}
	})
}

// signinNotice warns rather than blocks: the status command may not see every
// credential the agent has.
func (a *App) signinNotice(c *ui.Context, p *palette, cn *aiConsent) {
	st := cn.signin
	if st == nil || st.State != "signed-out" || st.SigninCmd == "" {
		return
	}
	ui.Column(c.Key("signin")).Gap(8).Padding(12).Radius(8).Background(p.Warning.Alpha(0.1)).Border(1, p.Warning.Alpha(0.3)).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
			ui.Text(c, cn.label+" isn't signed in").FontSize(14).FontWeight(500).TextColor(p.Text).Grow(1)
			if cn.checking {
				ui.Text(c, "Checking…").FontSize(12).TextColor(p.Text3)
			} else if homeLink(c, "Check again", 12, p.AccentText).Clicked() {
				a.checkSignin(cn, true)
			}
		})
		ui.Text(c, "The investigation will fail until it is. Run this in a terminal, then check again.").FontSize(12).TextColor(p.Text2)
		commandBox(c, p, st.SigninCmd)
		if cn.rechecked && !cn.checking {
			ui.Text(c, "Still not signed in.").FontSize(12).TextColor(p.Text2)
		}
	})
}
