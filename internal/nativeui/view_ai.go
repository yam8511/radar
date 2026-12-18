package nativeui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The investigations page (web/src/components/diagnose/DiagnoseSurface.tsx,
// maximized): the history on the left, and on the right the composer, a run,
// or what stands between the user and one.

const (
	aiHistoryWidth = 288
	// aiHistoryBeside is how wide the page must be for the history to stay
	// beside a run, which has two panes of its own.
	aiHistoryBeside = 1750
	aiPollEvery     = 4 * time.Second
)

func profileLabel(p string) string {
	return map[string]string{"safeguarded": "Radar safeguards", "full-local": "agent setup"}[p]
}

func (a *App) aiPage(c *ui.Context, tk *theme.Tokens) {
	v, p := a.ai, a.pal()
	a.keepComposer()
	a.pollAI(c)
	setup := v.setupPending()
	showHistory := v.agents.Eligible && (!setup || len(v.runs) > 0)
	run := v.open
	if v.consent != nil || v.capacity != nil || v.startErr != nil {
		run = nil
	}
	page := ui.Column(c).Fill().Background(p.Base)
	width := v.width
	if width == 0 {
		width, _ = c.Size()
	}
	page.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != v.width {
			v.width = r.W
			c.Invalidate()
		}
	})
	beside := run == nil || width >= aiHistoryBeside
	page.Children(func() {
		a.aiHeader(c, p, run, showHistory, beside)
		ui.Row(c.Key("ai-body")).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if showHistory && beside && (run == nil || !v.historyHidden) {
				a.aiHistory(c.Key("history"), p)
			}
			ui.Column(c.Key("ai-main")).Grow(1).Basis(0).MinWidth(0).Children(func() {
				switch {
				case v.agentsErr != nil && len(v.agents.Agents) == 0:
					a.aiCentered(c, p, "Couldn't read the AI agents: "+v.agentsErr.Error(), "Try again", func() { a.loadAIAgents(true) })
				case !v.agentsLoaded:
					ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
				case !v.agents.Eligible:
					msg := "AI investigations are not available in this Radar."
					if v.agents.UnavailableReason == "no-mcp" {
						msg = "AI investigations need Radar's MCP server, which is off."
					}
					a.aiCentered(c, p, msg, "", nil)
				case v.consent != nil:
					ui.Scroll(c.Key("consent")).Fill().Children(func() {
						ui.Column(c).AlignItems(ui.Center).Padding(32, 24).Children(func() {
							ui.Column(c).Width(min(720, width-aiHistoryWidth-48)).Children(func() { a.consentCard(c, p, v.consent) })
						})
					})
				case v.capacity != nil:
					a.aiCapacityView(c, p, v.capacity)
				case v.startErr != nil:
					a.aiStartError(c, p)
				case run != nil:
					a.aiRunPage(c, tk, run)
				case setup:
					a.aiSetup(c, p)
				default:
					a.aiHome(c, p, width)
				}
			})
			if showHistory && !beside && v.historyOpen {
				a.aiHistoryOverlay(c, p)
			}
		})
	})
}

// pollAI keeps the history fresh while the page is open, as runs go on
// without the window.
func (a *App) pollAI(c *ui.Context) {
	v := a.ai
	if !v.agentsLoaded || !v.agents.Eligible {
		return
	}
	if v.polled.IsZero() {
		v.polled = c.Now()
	}
	wait := aiPollEvery - c.Now().Sub(v.polled)
	if wait <= 0 {
		v.polled, wait = c.Now(), aiPollEvery
		a.loadAIRuns()
	}
	c.After(wait)
}

func (a *App) aiCentered(c *ui.Context, p *palette, text, button string, run func()) {
	ui.Column(c).Grow(1).Center().Gap(12).Padding(24).Children(func() {
		ui.Text(c, text).FontSize(14).TextColor(p.Text2).TextAlign(ui.Center).MaxWidth(560).Selectable()
		if button != "" && a.settingsButton(c, button, setSecondary, false) {
			run()
		}
	})
}

// aiConfigLine is how a run is driven: "via Claude Code · Radar safeguards · Opus".
func aiConfigLine(agent, profile, model, effort string) string {
	effort = cond(agent == "codex", orDefault(effort, "medium"), "")
	for _, o := range claudeModels {
		if o.value == model && model != "" {
			model = o.label
		}
	}
	return "via " + joinParts(" · ", agentLabel(agent), profileLabel(profile), model, effort)
}

func (a *App) aiHeader(c *ui.Context, p *palette, r *aiRunView, showHistory, beside bool) {
	v := a.ai
	ui.Row(c.Key("ai-header")).Shrink(0).MinHeight(56).Padding(8, 16).Gap(12).AlignItems(ui.Center).Background(p.Surface).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		if r != nil {
			if a.iconButton(c.Key("ai-home"), lucide.ArrowLeft(), "All investigations", p.Text2) {
				a.closeAIRun()
				a.loadAIRuns()
			}
		}
		if showHistory && r != nil {
			shown := cond(beside, !v.historyHidden, v.historyOpen)
			if a.iconButton(c.Key("ai-history"), lucide.PanelLeftOpen(), cond(shown, "Hide", "Show")+" investigation history", p.Text2) {
				if beside {
					v.historyHidden = !v.historyHidden
				} else {
					v.historyOpen = !v.historyOpen
				}
			}
		} else if r == nil {
			ui.Box(c).Size(32, 32).Center().Shrink(0).Children(func() {
				ui.Icon(c, lucide.Sparkles()).FontSize(16).TextColor(p.AccentText)
			})
		}
		title, config := "AI investigations", ""
		if r != nil {
			title, config = r.run.title(), aiConfigLine(r.run.Agent, r.run.Profile, orDefault(r.run.Model, r.model), r.run.Effort)
		} else if ag, profile, ok := v.chosen(); ok {
			config = aiConfigLine(ag.Name, profile, cond(ag.Name == v.agent, v.model, ""), v.effort)
		}
		ui.Column(c.Key("ai-identity")).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0).Tooltip(title)
				if r != nil && r.run.ID != exampleRunID {
					word, color := runWord(p, r.run.Status)
					ui.Text(c, word).FontSize(12).FontWeight(500).TextColor(color).Shrink(0)
					ui.Text(c, shortClock(r.run.UpdatedAt, time.Now())).FontSize(12).TextColor(p.Text3).Shrink(0)
				}
			})
			if config == "" {
				return
			}
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, config).FontSize(12).TextColor(p.Text3).SingleLine().MinWidth(0)
				if a.smallIcon(c.Key("ai-settings"), lucide.Settings2(), "AI settings", p.Text3) {
					a.openSettings(settingsAI)
				}
			})
		})
		if r == nil {
			if v.agents.Eligible && a.settingsButton(c.Key("mcp"), "Connect an AI tool (MCP)", setSecondary, false) {
				a.openMCPDialog()
			}
			return
		}
		if r.run.ID == exampleRunID {
			return
		}
		if !r.run.running() && r.run.Trigger != "background" && v.agents.Enabled {
			if a.iconButton(c.Key("ai-rerun"), lucide.RotateCcw(), "Re-run this investigation from scratch", p.Text3) {
				a.startInvestigation(r.run.rerun(time.Now()))
			}
		}
		if r.handoffAllowed() {
			if cmd := resumeCommand(r.run, a.handoffURL(), a.powershell); cmd != "" {
				a.handoffButton(c, p, r.run, cmd)
			}
		}
	})
}

// smallIcon is an icon to press beside text.
func (a *App) smallIcon(c *ui.Context, icon *ui.SVG, label string, color ui.Color) bool {
	b := ui.ButtonBase(c).Label(label).Padding(2).Radius(4).Cursor(ui.CursorPointer).Tooltip(label).Shrink(0)
	if b.Hovered() {
		b.Background(a.pal().Hover)
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(12).TextColor(color) })
	return b.Clicked()
}

func runWord(p *palette, status string) (string, ui.Color) {
	switch status {
	case "running":
		return "Running", p.AccentText
	case "done":
		return "Completed", p.Text2
	case "error":
		return "Failed", p.Error
	case "stopped":
		return "Stopped", p.Text3
	case "stopping":
		return "Stopping", p.Text3
	case "stale":
		return "Read-only", p.Text3
	}
	return status, p.Text3
}

func (a *App) handoffButton(c *ui.Context, p *palette, run AIRun, command string) {
	v := a.ai
	name := agentLabel(run.Agent)
	b := ui.ButtonBase(c.Key("handoff")).Label("Continue in "+name).Row().Gap(6).Height(28).Padding(0, 8).Radius(6).Shrink(0).
		AlignItems(ui.Center).Border(1, p.Border).Background(p.Surface).Cursor(ui.CursorPointer)
	if b.Hovered() || v.handoff {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, lucide.SquareTerminal()).FontSize(14).TextColor(p.Text3)
		ui.Text(c, "Continue in "+name+"…").FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
	})
	if b.Clicked() {
		v.handoff = !v.handoff
	}
	if !v.handoff {
		return
	}
	ui.PopoverBase(c.Key("handoff-panel"), b, &v.handoff, func(panel ui.Element) {
		popupPanel(panel, p, 352, "Continue in "+name).Padding(12).Gap(10).Children(func() {
			ui.Text(c, "Resumes this session in "+name+" with Radar's MCP attached.").FontSize(12).TextColor(p.Text2)
			if name == "Claude Code" {
				ui.Text(c, "The first time, Claude Code may ask to trust Radar's agent folder. Select Yes before pressing Enter; the default exits.").
					FontSize(12).TextColor(p.Text3)
			}
			if a.localShell && a.settingsButton(c.Key("handoff-run"), "Run in Radar terminal", setBrand, false) {
				v.handoff = false
				a.runLocalCommand("Radar Investigation", command)
			}
			ui.Text(c, cond(a.localShell, "Or paste it", "Paste it")+" where you run "+name+":").FontSize(11).TextColor(p.Text3)
			ui.Row(c).Gap(4).AlignItems(ui.Start).Padding(4, 4, 4, 8).Radius(6).Background(p.Well).Border(1, p.Border).Children(func() {
				ui.Text(c, command).Font(fontMono).FontSize(11).TextColor(p.Text2).MaxLines(6).Selectable().Grow(1).Basis(0).MinWidth(0)
				action.CopyButton(c, command, action.CopyButtonProps{Size: theme.Small})
			})
		})
	})
}

// --- The history ---

func (a *App) aiHistoryOverlay(c *ui.Context, p *palette) {
	v := a.ai
	shade := ui.ButtonBase(c.Key("history-shade")).Label("Close investigation history").Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.2))
	if shade.Clicked() || c.Shortcut(0, ui.KeyEscape) {
		v.historyOpen = false
	}
	ui.Row(c.Key("history-over")).Absolute().Left(0).Top(0).Bottom(0).AlignItems(ui.Stretch).Shadow(4, 0, 20, 0, ui.RGBA(0, 0, 0, 0.25)).Children(func() {
		a.aiHistory(c, p)
	})
}

func (a *App) aiHistory(c *ui.Context, p *palette) {
	v := a.ai
	ui.Scroll(c).Width(aiHistoryWidth).Shrink(0).Background(p.Surface).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).
		Label("Investigation history").Children(func() {
		ui.Column(c).Padding(12).Gap(4).Children(func() {
			if v.historyDegraded {
				ui.Text(c, "History isn't being saved right now (disk error) — investigations won't survive a restart.").FontSize(11).TextColor(p.Text2).
					Padding(6, 10).Radius(6).MarginBottom(8).Background(p.Warning.Alpha(0.1)).Border(1, p.Warning.Alpha(0.4))
			}
			if !v.runsLoaded {
				a.aiHistoryLoading(c, p)
				return
			}
			if v.runsErr != nil {
				ui.Row(c).Gap(8).Padding(6, 10).Radius(6).MarginBottom(8).AlignItems(ui.Center).Border(1, p.Border).Tooltip(v.runsErr.Error()).Children(func() {
					ui.Text(c, "Couldn't refresh investigations; showing the last list.").FontSize(11).TextColor(p.Text2).Grow(1).Basis(0).MinWidth(0)
					if homeLink(c, "Try again", 11, p.Text).Clicked() {
						a.loadAIRuns()
					}
				})
			}
			if len(v.runs) == 0 {
				ui.Column(c).AlignItems(ui.Center).Padding(40, 12).Gap(4).Children(func() {
					ui.Icon(c, lucide.Sparkles()).FontSize(28).TextColor(p.AccentText).MarginBottom(8)
					ui.Text(c, "No investigations yet").FontSize(14).FontWeight(500).TextColor(p.Text)
					ui.Text(c, "Investigations run in the background and are kept here.").FontSize(14).TextColor(p.Text3).TextAlign(ui.Center)
				})
				return
			}
			a.aiHistoryRows(c, p)
		})
	})
}

func (a *App) aiHistoryLoading(c *ui.Context, p *palette) {
	if a.ai.runsErr == nil {
		for i := range 3 {
			ui.Column(c.Key(i)).Gap(6).Padding(6, 8).Children(func() {
				ui.Box(c).Height(14).Width(170).Radius(4).Background(p.Hover)
				ui.Box(c).Height(12).Width(90).Radius(4).Background(p.Hover)
			})
		}
		return
	}
	ui.Column(c).AlignItems(ui.Center).Padding(40, 12).Gap(6).Children(func() {
		ui.Icon(c, lucide.CircleAlert()).FontSize(24).TextColor(p.Text3)
		ui.Text(c, "Couldn't load investigations").FontSize(14).FontWeight(500).TextColor(p.Text)
		ui.Text(c, "Radar keeps retrying while this page is open.").FontSize(14).TextColor(p.Text3).TextAlign(ui.Center)
		if a.settingsButton(c.Key("again"), "Try again", setSecondary, false) {
			a.loadAIRuns()
		}
	})
}

func (a *App) aiHistoryRows(c *ui.Context, p *palette) {
	now := time.Now()
	runs := sortedByStart(a.ai.runs)
	clusterOf := func(r AIRun) string { return orDefault(parseContextName(r.Context).cluster, r.Context) }
	// Two contexts can shorten to one cluster name; the full one tells them apart.
	names := map[string]map[string]bool{}
	for _, r := range runs {
		n := clusterOf(r)
		if names[n] == nil {
			names[n] = map[string]bool{}
		}
		names[n][r.Context] = true
	}
	ui.Text(c, "Investigations").FontSize(14).FontWeight(500).TextColor(p.Text2).PaddingX(8)
	day := ""
	for _, r := range runs {
		if d := historyDay(r.CreatedAt, now); d != day {
			day = d
			ui.Text(c.Key("day:"+d), d).FontSize(12).FontWeight(500).TextColor(p.Text3).Padding(12, 8, 4, 8)
		}
		a.aiHistoryRow(c.Key("run:"+r.ID), p, r, clusterOf(r), len(names[clusterOf(r)]) > 1, now)
	}
}

func (a *App) aiHistoryRow(c *ui.Context, p *palette, r AIRun, cluster string, ambiguous bool, now time.Time) {
	v := a.ai
	on := v.open != nil && v.open.run.ID == r.ID
	title := r.title()
	found := plainVerdict(r.Preview)
	row := ui.ButtonBase(c).Label(title).Column().Gap(2).Padding(8).Radius(6).AlignItems(ui.Stretch).Cursor(ui.CursorPointer).
		BorderWidth(0, 0, 0, 2).BorderColor(cond(on, p.Accent, ui.Color{})).AccessSelected(on)
	switch {
	case on:
		row.Background(p.AccentMuted)
	case row.Hovered():
		row.Background(p.Hover)
	}
	small := func(s string, lines int) ui.Element {
		return ui.Text(c, s).FontSize(12).LineHeight(1.35).TextColor(p.Text3).MaxLines(lines)
	}
	row.Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Start).Children(func() {
			ui.Text(c, cond(r.questionOnly(), title, r.Name)).FontSize(14).FontWeight(500).TextColor(p.Text).MaxLines(2).
				Grow(1).Basis(0).MinWidth(0).Tooltip(title)
			word := ""
			switch r.Status {
			case "running", "stopping":
				word = cond(r.Status == "running", "Running", "Stopping")
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			case "error":
				word = "Failed"
				ui.Icon(c, lucide.CircleAlert()).FontSize(14).TextColor(p.Error).MarginTop(3).Shrink(0)
			case "stopped":
				word = "Stopped"
				ui.Icon(c, lucide.Square()).FontSize(14).TextColor(p.Text2).MarginTop(3).Shrink(0)
			}
			if word != "" {
				ui.Text(c, word).FontSize(12).LineHeight(1.6).TextColor(cond(r.Status == "running", p.AccentText, p.Text2)).Shrink(0)
			}
		})
		if found != "" {
			small(found, 2).TextColor(p.Text2)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
			where := r.questionScope(now)
			if !r.questionOnly() {
				where = joinParts(" · ", r.Namespace, r.Kind)
			}
			small(where, 1).SingleLine().Grow(1).Basis(0).MinWidth(0)
			small(historyTime(r.CreatedAt, now), 1).Shrink(0)
		})
		current := r.Context == a.context
		ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip(r.Context + cond(current, " · Current cluster", "")).Children(func() {
			ui.Icon(c, lucide.Server()).FontSize(12).TextColor(cond(current, p.AccentText, p.Text3)).Shrink(0)
			small(cluster, 1).SingleLine().Grow(1).Basis(0).MinWidth(0)
		})
		if ambiguous && r.Context != cluster {
			small(r.Context, 2)
		}
		if r.Question != "" && !r.questionOnly() {
			small("Asked: "+r.Question, 1)
		}
		if found == "" && r.Question == "" && r.Health != nil && r.Health.TopReason != "" {
			small("Started with "+r.Health.TopReason, 1)
		}
	})
	if row.Clicked() {
		v.consent = nil
		a.openAIRun(r)
	}
}

// investigateButton starts an investigation of the open object; it shows
// only where investigations can run. Like the web, it reads as a labelled
// "Investigate" when the object shows a problem or a run is live, and as a
// quiet icon otherwise.
func (a *App) investigateButton(c *ui.Context, d *detailState) {
	if !a.ai.agents.Enabled {
		return
	}
	_, tone, _ := a.headerStatus(d)
	problem := investigateProblem(tone)
	run, running := a.runningInvestigation(d)
	agent := agentLabel(a.ai.agent)
	tip := cond(problem,
		"Investigate with your own "+agent+" — runs locally and reads this resource's spec, events & logs.",
		"Ask your own "+agent+" about this resource — runs locally, reads its spec, events & logs.")
	if running {
		tip = agent + " is investigating this resource — click to watch it live."
	}
	if !problem && !running {
		if action.ActionIcon(c.Key("investigate"), lucide.Sparkles(), action.ActionIconProps{Title: "Ask AI about this resource"}).Disabled(a.ai.starting).Clicked() {
			a.startInvestigation(aiStart{Kind: d.item.Kind, Group: d.item.Group, Namespace: d.namespace, Name: d.name})
		}
		return
	}
	p := a.pal()
	b := ui.ButtonBase(c.Key("investigate")).Label(cond(running, "Investigation running — click to view", "Investigate with AI")).Row().
		Gap(6).Height(32).Padding(0, 10).Radius(8).Shrink(0).AlignItems(ui.Center).
		Border(1, p.Accent.Alpha(0.4)).Background(p.Accent.Alpha(cond[float32](a.shell.dark, 0.12, 0.05))).Cursor(ui.CursorPointer).Tooltip(tip)
	b.Children(func() {
		if running {
			spinner(c, lucide.LoaderCircle(), 14, p.AccentText, false)
		} else {
			ui.Icon(c, lucide.Sparkles()).FontSize(14).TextColor(p.AccentText)
		}
		ui.Text(c, cond(running, "Investigating…", "Investigate")).FontSize(14).FontWeight(500).TextColor(p.AccentText)
	})
	if b.Clicked() {
		if running {
			a.openAIRun(run)
		} else if !a.ai.starting {
			a.startInvestigation(aiStart{Kind: d.item.Kind, Group: d.item.Group, Namespace: d.namespace, Name: d.name})
		}
	}
}

// investigateProblem mirrors the web's diagnoseHealthHint: only a status the
// header shows as degraded or worse makes the button prominent.
func investigateProblem(t Tone) bool {
	return t == ToneDegraded || t == ToneAlert || t == ToneUnhealthy
}

// runningInvestigation finds a live run of this object on the current cluster.
func (a *App) runningInvestigation(d *detailState) (AIRun, bool) {
	for _, r := range a.ai.runs {
		if r.Status == "running" && r.Context == a.context && strings.EqualFold(r.Kind, d.item.Kind) && r.Group == d.item.Group && r.Namespace == d.namespace && r.Name == d.name {
			return r, true
		}
	}
	return AIRun{}, false
}
