package nativeui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// One investigation: what the agent did on the left, what it concluded on the
// right (web/src/components/diagnose/InvestigationView.tsx).

const (
	// aiSplitAt is how wide a run must be for its two panes to stand side by side.
	aiSplitAt = 1000
	// aiFollowWithin is how near its end Activity still follows it.
	aiFollowWithin = 64
)

func (a *App) runAgent(r *aiRunView) AIAgent {
	for _, ag := range a.ai.agents.Agents {
		if ag.Name == r.run.Agent {
			return ag
		}
	}
	return AIAgent{}
}

// fold opens and closes a part of the run; it stays as the user left it.
func (r *aiRunView) fold(c *ui.Context, p *palette, key, label string, shown bool, body func()) {
	open := shown
	if on, ok := r.opens[key]; ok {
		open = on
	}
	was := open
	cloudFold(c, p, key, label, &open, body)
	if open != was {
		r.opens[key] = open
	}
}

func (a *App) aiRunPage(c *ui.Context, tk *theme.Tokens, r *aiRunView) {
	p := a.pal()
	if r.tracksIssue() && r.replayed {
		if wait := originalIssueEvery - time.Since(r.issueRead); wait > 0 {
			c.After(wait)
		} else {
			a.checkOriginalIssue(r)
		}
	}
	if r.busy() {
		c.After(time.Second)
	}
	width := a.ai.width
	if width >= aiHistoryBeside && !a.ai.historyHidden {
		width -= aiHistoryWidth
	}
	ui.Column(c.Key("run:" + r.run.ID)).Grow(1).Basis(0).MinHeight(0).Children(func() {
		a.aiRunBanners(c, p, r)
		if width >= aiSplitAt {
			ui.Row(c.Key("panes")).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
				ui.Column(c.Key("activity-pane")).Width(max(320, min(width*0.3, 520))).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
					a.aiActivityPane(c, p, r, true)
					a.aiRunComposer(c, p, r)
				})
				ui.Column(c.Key("findings-pane")).Grow(1).Basis(0).MinWidth(0).Children(func() { a.aiFindingsPane(c, tk, p, r) })
			})
		} else {
			a.aiPaneTabs(c, p, r)
			if r.pane == paneFindings {
				a.aiFindingsPane(c, tk, p, r)
			} else {
				a.aiActivityPane(c, p, r, false)
			}
			a.aiRunComposer(c, p, r)
		}
	})
	a.aiApplyDialog(c, p, r)
	a.aiPayloadDialog(c, p, r)
}

func (a *App) aiPaneTabs(c *ui.Context, p *palette, r *aiRunView) {
	ui.Row(c.Key("tabs")).Shrink(0).PaddingX(16).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		for _, pane := range []string{paneActivity, paneFindings} {
			on := r.pane == pane
			b := ui.ButtonBase(c.Key(pane)).Label(capital(pane)).Row().Gap(6).AlignItems(ui.Center).Padding(8, 10).Cursor(ui.CursorPointer).
				BorderWidth(0, 0, 2, 0).BorderColor(cond(on, p.Accent, ui.Color{})).AccessSelected(on)
			b.Children(func() {
				ui.Text(c, capital(pane)).FontSize(13).FontWeight(500).TextColor(cond(on, p.Text, p.Text3))
				if pane == paneFindings && r.unread {
					ui.Box(c).Size(6, 6).Radius(3).Background(p.Accent).Label("New findings")
				}
			})
			if b.Clicked() {
				a.showPane(r, pane)
			}
		}
	})
}

// aiBanner is a remark over the whole run, with at most one thing to do.
func (a *App) aiBanner(c *ui.Context, p *palette, title, text string, warn bool, action string, run func()) {
	color := cond(warn, p.Warning, p.Accent)
	ui.Row(c).Shrink(0).Padding(8, 16).Gap(12).AlignItems(ui.Center).Background(color.Alpha(0.08)).BorderWidth(0, 0, 1, 0).BorderColor(color.Alpha(0.35)).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			if title != "" {
				ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(p.Text)
			}
			ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
		})
		if action != "" && a.settingsButton(c, action, setSecondary, false) {
			run()
		}
	})
}

func (a *App) aiRunBanners(c *ui.Context, p *palette, r *aiRunView) {
	again := func() { a.startInvestigation(r.run.rerun(time.Now())) }
	canStart := cond(a.ai.agents.Enabled, "Investigate again", "")
	switch {
	case r.example():
		a.aiBanner(c.Key("banner"), p, "Example", "A sample investigation from a test cluster, not from yours. It is read-only.", false, "Close example", a.closeAIRun)
	case r.stale():
		a.aiBanner(c.Key("banner"), p, "", "This investigation ran on "+orDefault(parseContextName(r.run.Context).cluster, "another cluster")+
			". It is read-only because the cluster connection it ran on has closed.", true, "", nil)
	case r.gone:
		a.aiBanner(c.Key("banner"), p, "", "This investigation is closed and read-only. Evidence already loaded in this view is preserved, but Radar can no longer continue the run.", true, canStart, again)
	case r.replayed && r.endedEarly():
		how := cond(r.run.Status == "stopped", "This investigation was stopped before it reached a conclusion.", "This investigation ended before it reached a complete conclusion.")
		a.aiBanner(c.Key("banner"), p, how, "Evidence collected so far is preserved. See Activity for the final error or stopped state.", true, canStart, again)
	}
	if r.historyErr == "" {
		return
	}
	if r.historyRetry {
		a.aiBanner(c.Key("history-banner"), p, "Saved history is temporarily unavailable", r.historyErr+" Radar is retrying without discarding this run.", true, "", nil)
	} else {
		a.aiBanner(c.Key("history-banner"), p, "Saved history is unavailable", r.historyErr, true, "", nil)
	}
}

// --- Activity ---

func (a *App) aiActivityPane(c *ui.Context, p *palette, r *aiRunView, header bool) {
	if header {
		ui.Row(c.Key("activity-head")).Shrink(0).Padding(10, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, "Activity").FontSize(13).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "Agent reasoning and tool calls").FontSize(11).TextColor(p.Text3)
			})
			calls := 0
			for _, t := range r.turns {
				calls += t.calls()
			}
			if calls > 0 {
				ui.Text(c, plural(calls, "tool call", "tool calls")).FontSize(11).TextColor(p.Text3)
			} else if len(r.turns) > 1 {
				ui.Text(c, plural(len(r.turns), "turn", "turns")).FontSize(11).TextColor(p.Text3)
			}
		})
	}
	s := &r.activity
	if r.stick || s.Y >= s.MaxY-aiFollowWithin {
		s.Y = math.MaxFloat32
	}
	r.stick = false
	ui.Column(c.Key("activity-body")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Scroll(c.Key("activity")).TrackScroll(s).Fill().Label("Activity").Children(func() {
			ui.Column(c).Padding(16).Gap(20).Children(func() {
				if len(r.turns) == 0 {
					a.aiActivityEmpty(c, p, r)
				}
				for i, t := range r.turns {
					a.aiTurnView(c.Key(i), p, r, i, t, !header)
				}
				if r.sending == "question" || r.sending == "verify" || r.sending == "apply" {
					aiWaiting(c.Key("sending"), p, map[string]string{"question": "Sending…", "verify": "Starting the check…", "apply": "Applying the fix…"}[r.sending])
				} else if r.awaitVerify && (r.lastTurn() == nil || r.lastTurn().done) {
					aiWaiting(c.Key("await"), p, "Waiting to verify the applied change…")
				}
				if r.verifyErr != "" {
					a.aiProblem(c.Key("verify-error"), p, r.verifyErr, cond(r.blocked(), "", "Check current status"), func() { a.checkStatus(r) })
				}
			})
		})
		if s.Y < s.MaxY-aiFollowWithin {
			b := ui.ButtonBase(c.Key("latest")).Label(cond(r.busy(), "Jump to latest", "Scroll to bottom")).Row().Gap(4).AlignItems(ui.Center).Absolute().Bottom(10).Right(16).
				Padding(4, 10).Radius(14).Background(p.Raised).Border(1, p.Border).Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.2)).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Icon(c, lucide.ArrowDown()).FontSize(12).TextColor(p.Text2)
				ui.Text(c, cond(r.busy(), "Jump to latest", "Scroll to bottom")).FontSize(12).TextColor(p.Text2)
			})
			if b.Clicked() {
				r.stick = true
			}
		}
	})
}

func aiWaiting(c *ui.Context, p *palette, text string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
	})
}

func (a *App) aiActivityEmpty(c *ui.Context, p *palette, r *aiRunView) {
	title, text, wait := "Loading saved activity", "Restoring this run from saved history.", true
	switch {
	case r.run.running():
		title, text = "Starting the investigation", "Reasoning and tool activity will appear here."
	case r.replayed || r.closed:
		title, text, wait = "No activity recorded", "No saved activity is available for this run.", false
	}
	ui.Column(c.Key("empty")).AlignItems(ui.Center).PaddingY(32).Gap(6).Children(func() {
		if wait {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
		ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Text)
		ui.Text(c, text).FontSize(12).TextColor(p.Text3).TextAlign(ui.Center)
	})
}

func (a *App) aiProblem(c *ui.Context, p *palette, text, action string, run func()) {
	setPanel(c, p.Error.Alpha(0.07), p.Error.Alpha(0.35)).Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(p.Text).Wrap().Selectable()
		if action != "" {
			ui.Row(c).Children(func() {
				if a.settingsButton(c, action, setSecondary, false) {
					run()
				}
			})
		}
	})
}

func (a *App) aiTurnView(c *ui.Context, p *palette, r *aiRunView, n int, t *aiTurn, tabs bool) {
	last := n == len(r.turns)-1
	if t.explains > 0 {
		word := "Plain-language explanation"
		if !t.done {
			word = "Explaining assessment…"
		} else if t.err != "" {
			word = "Explanation failed"
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, word+" ·").FontSize(12).TextColor(p.Text3)
			if homeLink(c, "View in Findings", 12, p.AccentText).Clicked() {
				a.showPane(r, paneFindings)
			}
		})
		return
	}
	ui.Column(c).Gap(10).Children(func() {
		question := t.question
		if n == 0 && question == "" {
			question = r.run.Question
		}
		if t.verify {
			ui.Text(c, "Workload verification · Checking the current workload").FontSize(12).FontWeight(500).TextColor(p.Text2).Wrap()
		} else if question != "" {
			ui.Row(c.Key("q")).Justify(ui.End).Children(func() {
				ui.Text(c, question).FontSize(13).TextColor(p.Text).Wrap().Selectable().Padding(8, 12).Radius(10).Background(p.Accent.Alpha(0.1)).MaxWidthPercent(85)
			})
		}
		heading := "Investigation"
		if t.apply {
			heading = "Applying fix"
		} else if n > 0 {
			heading = "Working"
		}
		if len(t.activity) > 0 {
			ui.Text(c, heading).FontSize(11).FontWeight(600).TextColor(p.Text3)
		}
		for _, s := range t.servers {
			if s.Status == "" || s.Status == "connected" || s.Status == "pending" {
				continue
			}
			how := orDefault(map[string]string{"failed": "failed to connect", "needs-auth": "needs authentication"}[s.Status], "is "+words(s.Status))
			setWarn(c, p, "MCP server "+s.Name+" "+how+".")
		}
		for i, it := range t.activity {
			key := fmt.Sprintf("%d:%d", n, i)
			if it.step != nil {
				a.aiStepView(c.Key(key), p, r, key, it.step)
			} else if th := strings.TrimSpace(it.text.String()); th != "" {
				writing := last && !t.done && i == len(t.activity)-1
				r.thinking(c.Key(key), p, key, th, writing)
			}
		}
		if !t.done && !r.dead() {
			a.aiTurnRunning(c.Key("running"), p, r, t)
		}
		if t.done {
			a.aiTurnEnd(c.Key("end"), p, r, n, t, tabs)
		}
	})
}

// thinking is the agent's reasoning, two lines of it until it is asked for.
func (r *aiRunView) thinking(c *ui.Context, p *palette, key, text string, writing bool) {
	ui.Column(c).Gap(2).Padding(0, 0, 0, 10).BorderWidth(0, 0, 0, 2).BorderColor(p.Border).Children(func() {
		long := len(text) > 160 || strings.Contains(text, "\n")
		if writing || !long || r.opens["think:"+key] {
			markdown.Markdown(c.Key("text"), text, markdown.MarkdownProps{Variant: markdown.Chat, FontSize: 12, Animated: writing})
		} else {
			ui.Text(c.Key("short"), plainVerdict(text)).FontSize(12).LineHeight(1.5).TextColor(p.Text3).MaxLines(2)
		}
		if long && !writing {
			open := r.opens["think:"+key]
			ui.Row(c.Key("toggle")).Children(func() {
				if homeLink(c, cond(open, "Show less", "Show reasoning"), 11, p.Text3).Clicked() {
					r.opens["think:"+key] = !open
				}
			})
		}
	})
}

func (a *App) aiStepView(c *ui.Context, p *palette, r *aiRunView, key string, s *AIStep) {
	failed := s.IsError != nil && *s.IsError
	open := r.opens["step:"+key]
	ui.Column(c).Gap(6).Children(func() {
		what := describeToolCall(s.Tool, s.Summary)
		row := ui.ButtonBase(c.Key("row")).Label(what).Row().Gap(8).Padding(4, 6).Radius(6).AlignItems(ui.Start).Justify(ui.Start).Cursor(ui.CursorPointer)
		if row.Hovered() {
			row.Background(p.Hover)
		}
		row.Children(func() {
			ui.Box(c).Size(14, 18).Center().Shrink(0).Children(func() {
				switch {
				case s.Status == "running" && !r.dead():
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				case failed:
					ui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(p.Error)
				case s.IsError == nil:
					ui.Icon(c, lucide.CircleQuestionMark()).FontSize(13).TextColor(p.Text3)
				default:
					ui.Icon(c, lucide.CircleCheck()).FontSize(13).TextColor(p.Success)
				}
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, what).FontSize(12).LineHeight(1.5).TextColor(p.Text).MaxLines(2)
				ui.Text(c, joinParts(" · ", toolName(s.Tool), compactArgs(s.Summary))).Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine()
				if failed {
					ui.Text(c, shortenMiddle(orDefault(callError(s.Result), "The call failed."), 100, 36)).FontSize(11).TextColor(p.Error).Wrap()
				}
			})
			if s.Ms >= 2000 {
				ui.Text(c, fmt.Sprintf("%.1fs", float64(s.Ms)/1000)).FontSize(11).TextColor(p.Text3).Shrink(0)
			}
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(13).TextColor(p.Text3).Shrink(0)
		})
		if row.Clicked() {
			r.opens["step:"+key] = !open
		}
		if open {
			a.aiStepDetail(c.Key("detail"), p, r, s)
		}
	})
}

func prettyJSON(s string) string {
	var b bytes.Buffer
	if json.Indent(&b, []byte(s), "", "  ") != nil {
		return s
	}
	return b.String()
}

// aiShownResult is how much of a result its row shows; the dialog has it all.
const aiShownResult = 4000

func (a *App) aiStepDetail(c *ui.Context, p *palette, r *aiRunView, s *AIStep) {
	ui.Column(c).Gap(6).Padding(0, 6, 6, 28).Children(func() {
		box := func(key, text string) {
			ui.Scroll(c.Key(key)).MaxHeight(256).Radius(6).Background(p.Well).Border(1, p.Border).Children(func() {
				ui.Text(c, text).Font(fontMono).FontSize(11).LineHeight(1.5).TextColor(p.Text2).Wrap().Selectable().Padding(8)
			})
		}
		if args := strings.TrimSpace(s.Summary); args != "" && args != "{}" {
			ui.Text(c, "Arguments").FontSize(11).FontWeight(500).TextColor(p.Text3)
			box("args", prettyJSON(args))
		}
		if s.Result != "" {
			whole := prettyJSON(s.Result)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Original result").FontSize(11).FontWeight(500).TextColor(p.Text3).Grow(1)
				if homeLink(c, "View payload", 11, p.AccentText).Clicked() {
					r.payload = s
				}
				setCopy(c, whole, "Copy the result")
			})
			if len(whole) > aiShownResult {
				whole = strings.ToValidUTF8(whole[:aiShownResult], "") + "\n…"
			}
			box("result", whole)
			if s.Truncated {
				setHint(c, p, "Only part of this result was saved.")
			}
		} else if s.Status != "running" {
			setHint(c, p, "This step returned no result.")
		}
		if g := r.evidenceOf().cardOf(s); g != nil {
			ui.Row(c).Children(func() {
				if homeLink(c, "Show evidence", 12, p.AccentText).Clicked() {
					a.showEvidence(r, g)
				}
			})
		}
	})
}

// cardOf is the first card a step's result feeds.
func (ev *aiEvidence) cardOf(s *AIStep) *evGroup {
	for _, g := range ev.groups {
		if slices.ContainsFunc(g.all, func(o *evObservation) bool { return o.src.step == s }) {
			return g
		}
	}
	return nil
}

// showEvidence brings a card into view and marks it for a moment.
func (a *App) showEvidence(r *aiRunView, g *evGroup) {
	a.showPane(r, paneFindings)
	r.jump, r.lit, r.litUntil = g.key(), g.key(), time.Now().Add(2*time.Second)
	r.opens["card:"+g.key()] = true
}

func (a *App) aiTurnRunning(c *ui.Context, p *palette, r *aiRunView, t *aiTurn) {
	agent := agentLabel(r.run.Agent)
	text := ""
	switch {
	case r.stopping || r.run.Status == "stopping":
		text = "Stopping investigation…"
	case t.apply:
		text = "Applying the fix…"
	case len(t.activity) > 0:
		text = "Thinking…"
	case t.phase == "connected":
		text = "Connected to Radar's tools"
	case t.phase == "ready":
		tools := ""
		if t.tools > 0 {
			tools = plural(t.tools, "Radar tool", "Radar tools")
		}
		text = joinParts(" · ", agent+" ready", t.model, tools)
	case t.phase == "":
		text = "Starting investigation…"
	default:
		text = agent + " starting…"
	}
	now := time.Now()
	if s := elapsed(t.began, now); s >= 3 && r.replayed {
		text += fmt.Sprintf(" · %ds elapsed", s)
	}
	if s := elapsed(t.heard, now); s >= 30 {
		text += fmt.Sprintf(" · still working — no update for %ds", s)
	}
	aiWaiting(c, p, text)
}

func (a *App) aiTurnEnd(c *ui.Context, p *palette, r *aiRunView, n int, t *aiTurn, tabs bool) {
	ui.Column(c).Gap(8).Children(func() {
		if t.apply {
			a.aiApplyOutcome(c, p, r, n, t)
			return
		}
		if t.err != "" {
			action, run := "", func() {}
			switch {
			case n != len(r.turns)-1 || r.dead():
			case t.verify && !r.blocked():
				action, run = "Check current status", func() { a.checkStatus(r) }
			case n == 0 && !r.run.running() && a.ai.agents.Enabled:
				action, run = "Retry investigation", func() { a.startInvestigation(r.run.rerun(time.Now())) }
			}
			a.aiProblem(c.Key("error"), p, t.err, action, run)
			return
		}
		if !t.assesses() {
			if answer := t.answer(); answer != "" {
				a.agentText(c.Key("answer"), p, r, nil, answer, 13)
			}
			return
		}
		cur := r.assessment() == n
		word := "Assessment ready"
		switch {
		case !cur:
			word = "Earlier assessment"
		case t.verify:
			word = "Verification complete"
		case r.needsCheck():
			word = "Assessment before apply"
		}
		if !tabs {
			ui.Text(c, cond(cur, "Assessment · shown in Findings", "Earlier assessment · "+plainVerdict(orDefault(t.diagnosis.Summary, t.diagnosis.RootCause)))).
				FontSize(12).TextColor(p.Text3).Wrap().Selectable()
			return
		}
		setPanel(c, p.Surface, p.Border).Children(func() {
			ui.Text(c, word).FontSize(11).FontWeight(600).TextColor(p.Text3)
			ui.Text(c, plainVerdict(orDefault(t.diagnosis.Summary, t.diagnosis.RootCause))).FontSize(13).TextColor(p.Text).Wrap().Selectable()
			if cur {
				ui.Row(c).Children(func() {
					if homeLink(c, "View Findings →", 12, p.AccentText).Clicked() {
						a.showPane(r, paneFindings)
					}
				})
			}
		})
	})
}

func (a *App) aiApplyOutcome(c *ui.Context, p *palette, r *aiRunView, n int, t *aiTurn) {
	title, color := "Outcome unknown", p.Warning
	switch t.outcome {
	case "confirmed":
		title, color = "Applied", p.Success
	case "failed":
		title, color = "Not applied", p.Error
	}
	setPanel(c, color.Alpha(0.07), color.Alpha(0.35)).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text)
		if t.err != "" {
			setSmall(c, p, t.err)
		}
		if answer := t.answer(); answer != "" {
			a.agentText(c.Key("answer"), p, r, nil, answer, 12)
		}
		if n == r.lastApply() && r.needsCheck() && !r.awaitVerify && !r.dead() {
			ui.Row(c).Children(func() {
				if a.settingsButton(c, "Check current status", setSecondary, r.blocked()) {
					a.checkStatus(r)
				}
			})
		}
	})
}

// agentText is the agent's markdown; a link to evidence shows its card.
func (a *App) agentText(c *ui.Context, p *palette, r *aiRunView, items []evItem, text string, size float32) {
	markdown.Markdown(c, text, markdown.MarkdownProps{Variant: markdown.Chat, FontSize: size, OnLink: func(link string) {
		if n, ok := strings.CutPrefix(link, storyLink); ok {
			for _, it := range items {
				if fmt.Sprint(it.index) == n && it.obs != nil {
					a.showEvidence(r, it.obs.group)
				}
			}
			return
		}
		a.openLink(link)
	}})
}

// --- The composer ---

func (a *App) aiRunComposer(c *ui.Context, p *palette, r *aiRunView) {
	if r.example() || r.stale() || r.gone {
		return
	}
	ui.Column(c.Key("run-composer")).Shrink(0).Padding(10, 16).Gap(8).Background(p.Surface).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		if r.sendErr != nil {
			ui.Text(c, r.sendErr.Error()).FontSize(12).TextColor(p.Error).Wrap().Selectable()
		}
		if r.stopping || r.run.Status == "stopping" {
			setHint(c, p, "Stopping investigation…")
			return
		}
		if r.canStop() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Agent is working…").FontSize(12).TextColor(p.Text3).Grow(1)
				if a.settingsButton(c, "Stop agent", setSecondary, false) {
					a.stopAIRun(r)
				}
			})
			return
		}
		if r.run.Trigger == "background" {
			setHint(c, p, cond(r.run.running(), "Radar is investigating this in the background.", "Radar ran this investigation in the background. It takes no follow-ups."))
			if !r.run.running() && r.run.IssueID != "" && a.ai.agents.Enabled {
				ui.Row(c).Children(func() {
					if a.settingsButton(c, "Investigate further", setSecondary, false) {
						s := r.run.rerun(time.Now())
						a.startInvestigation(s)
					}
				})
			}
			return
		}
		if r.readOnly() {
			setHint(c, p, orDefault(r.run.ContinueBlockedReason, "This investigation is read-only."))
			return
		}
		hint := "Ask a follow-up or refine…"
		switch {
		case !r.replayed:
			hint = "Loading investigation history…"
		case r.awaitVerify:
			hint = "Waiting to verify the applied change…"
		case r.busy():
			hint = "Agent is working…"
		}
		ui.Row(c).Gap(8).AlignItems(ui.End).Children(func() {
			ui.TextAreaBase(c.Key("follow-up"), &r.followUp).Lines(1, 5).MaxLength(maxQuestionLength).FontSize(13).TextColor(p.Text).Padding(7, 10).Radius(8).Background(p.Base).
				Border(1, cond(r.input.Focused(c), p.Accent, p.Border)).Placeholder(hint).PlaceholderColor(p.Text3).Label("Follow-up question").Bind(&r.input).
				Grow(1).Basis(0).MinWidth(0).OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyEnter || k.Mods&ui.Shift != 0 {
					return false
				}
				if strings.TrimSpace(r.followUp) != "" && !r.blocked() {
					a.sendFollowUp(r)
					k.SetText("")
				}
				return true
			})
			if a.settingsButton(c.Key("send"), "Send", setBrand, strings.TrimSpace(r.followUp) == "" || r.blocked()) {
				a.sendFollowUp(r)
			}
		})
	})
}

// --- Dialogs ---

func (a *App) aiApplyDialog(c *ui.Context, p *palette, r *aiRunView) {
	ap := r.applying
	if ap == nil {
		return
	}
	d := ap.turn.diagnosis
	step := d.steps()[ap.step]
	agent := agentLabel(r.run.Agent)
	open := overlayDialog(c.Key("apply-dialog"), p, "Apply this fix?", 600, func(_ ui.Element, close func()) {
		ui.Scroll(c.Key("body")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(18, 20).Gap(12).Children(func() {
				ui.Text(c, "Apply this fix?").FontSize(16).FontWeight(600).TextColor(p.Text)
				setText(c, p, "Let "+agent+" apply the recommended change to "+r.run.title()+".")
				setPanel(c, p.Well, p.Border).Children(func() {
					ui.Text(c, "Cluster: "+orDefault(parseContextName(r.run.Context).cluster, r.run.Context)).FontSize(13).FontWeight(600).TextColor(p.Text).Wrap().Selectable()
					setHint(c, p, r.run.Context)
				})
				ui.Text(c, "Proposed change").FontSize(12).FontWeight(600).TextColor(p.Text2)
				setPanel(c.Key("change"), p.Surface, p.Border).Children(func() { a.agentText(c, p, r, nil, storyPlain(step.Text), 13) })
				if d.RecommendedReason != "" {
					setSmall(c, p, "Why this step: "+d.RecommendedReason)
				}
				if step.Precondition != "" {
					setWarn(c, p, "The agent said this applies only if: "+onlyIf(step.Precondition)+". Radar has not checked that condition.")
				}
				if d.Confidence != nil && *d.Confidence < 0.5 {
					setWarn(c, p, "The agent reported low confidence in this assessment. Verify the cause before applying.")
				}
				if _, why := r.applyOffer(true); why != "" {
					setWarn(c, p, why)
				}
				setSmall(c, p, agent+" will change your cluster using your kubeconfig credentials. Review the change above; if you're not sure, ask a follow-up first.")
				if r.run.ManagedBy != "" {
					setPanel(c.Key("managed"), p.Warning.Alpha(0.08), p.Warning.Alpha(0.4)).Children(func() {
						setSmall(c, p, r.run.ManagedBy+" manages this object. It may revert a change made here; a lasting fix belongs in its source.")
						b := ui.ButtonBase(c.Key("ack")).Label("Apply it here anyway").Role(ui.RoleCheckBox).Row().Gap(8).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).AccessSelected(ap.acknowledged)
						b.Children(func() {
							ui.Icon(c, cond(ap.acknowledged, lucide.SquareCheck(), lucide.Square())).FontSize(16).TextColor(cond(ap.acknowledged, p.AccentText, p.Text3))
							ui.Text(c, "Apply it here anyway").FontSize(13).TextColor(p.Text)
						})
						if b.Clicked() {
							ap.acknowledged = !ap.acknowledged
						}
					})
				}
			})
		})
		ui.Row(c.Key("foot")).Shrink(0).Padding(12, 20).Gap(8).Justify(ui.End).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
				close()
			}
			// What was offered may have changed while the dialog was open.
			ok, _ := r.applyOffer(a.runAgent(r).Apply)
			current := r.assessment() >= 0 && r.turns[r.assessment()] == ap.turn
			if a.settingsButton(c.Key("apply"), "Apply fix", setBrand, !ok || !current || (r.run.ManagedBy != "" && !ap.acknowledged)) {
				a.confirmApply(r)
			}
		})
	})
	if !open {
		r.applying = nil
	}
}

func (a *App) aiPayloadDialog(c *ui.Context, p *palette, r *aiRunView) {
	s := r.payload
	if s == nil {
		return
	}
	open := overlayDialog(c.Key("payload-dialog"), p, "Original result", 900, func(_ ui.Element, close func()) {
		text := prettyJSON(s.Result)
		ui.Row(c).Shrink(0).Padding(12, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, describeToolCall(s.Tool, s.Summary)).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine()
				if s.Truncated {
					setHint(c, p, "Only part of this result was saved.")
				}
			})
			setCopy(c.Key("copy"), text, "Copy the result")
			if dialogClose(c) {
				close()
			}
		})
		lines := strings.Split(text, "\n")
		ui.List(c.Key("lines"), &r.payloadRows, len(lines), func(i int) {
			ui.Text(c, lines[i]).Font(fontMono).FontSize(12).LineHeight(1.5).TextColor(p.Text2).Wrap().Selectable().PaddingX(16)
		}).Height(560).PaddingY(8)
	})
	if !open {
		r.payload = nil
	}
}
