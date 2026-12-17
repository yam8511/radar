package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// Findings: the agent's assessment, the Radar results it rests on, and what
// to do next (web/src/components/diagnose/AssessmentCard.tsx and AnalysisStory.tsx).

const aiFindingsWidth = 880

func (a *App) aiFindingsPane(c *ui.Context, _ *theme.Tokens, p *palette, r *aiRunView) {
	r.unread = false
	ev := r.evidenceOf()
	cur := r.assessment()
	scroll := ui.Scroll(c.Key("findings")).TrackScroll(&r.findings).Grow(1).Basis(0).MinHeight(0).Label("Findings")
	r.findingsTop = scroll.LayoutBounds()
	scroll.Children(func() {
		ui.Column(c).AlignItems(ui.Center).Padding(16).Children(func() {
			ui.Column(c).WidthPercent(100).MaxWidth(aiFindingsWidth).Gap(16).Children(func() {
				a.aiOriginalIssueCard(c, p, r)
				if cur < 0 {
					a.aiNoAssessment(c.Key("none"), p, r, ev)
					a.aiCaptured(c.Key("captured"), p, r, ev, nil, nil)
					return
				}
				a.aiAssessment(c, p, r, ev, cur)
			})
		})
	})
}

func (a *App) aiOriginalIssueCard(c *ui.Context, p *palette, r *aiRunView) {
	if !r.tracksIssue() {
		return
	}
	s := r.originalIssue
	state, text, color := "Checking", "", p.Text3
	switch {
	case s == nil && r.issueErr != nil:
		state, text = "Unconfirmed", originalIssueText["read_unavailable"]
	case s == nil:
	case s.Reason == "recently_stable":
		state, text = "Currently stable", originalIssueText[s.Reason]
	case s.Status == "active":
		state, text, color = "Detected", originalIssueText[s.Reason], p.Warning
	case s.Status == "cleared":
		state, text, color = "Cleared", originalIssueText[s.Reason], p.Success
	default:
		state, text = "Unconfirmed", originalIssueText[s.Reason]
	}
	title := "Original issue"
	if s != nil && issueCategoryLabels[string(s.Category)] != "" {
		title += " · " + issueCategoryLabels[string(s.Category)]
	}
	ui.Row(c.Key("original-issue")).Gap(8).Padding(10, 12).Radius(8).AlignItems(ui.Start).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).MarginTop(5).Background(color).Shrink(0)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text)
				smallTag(c, p, state, color)
			})
			if text != "" {
				setSmall(c, p, text)
			}
			if s != nil && s.Evidence != "" {
				setHint(c, p, s.Evidence)
			}
		})
		if s != nil && !s.CheckedAt.IsZero() {
			ui.Text(c, "checked "+ago(s.CheckedAt)).FontSize(11).TextColor(p.Text3).Shrink(0)
		}
	})
}

func (a *App) aiNoAssessment(c *ui.Context, p *palette, r *aiRunView, ev *aiEvidence) {
	t := r.lastTurn()
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "Assessment").FontSize(15).FontWeight(600).TextColor(p.Text)
		setPanel(c, p.Surface, p.Border).Children(func() {
			switch {
			case !r.replayed && !r.run.running():
				aiWaiting(c, p, "Loading the investigation…")
			case r.busy() && t != nil:
				a.aiProgress(c, p, r, t, len(ev.source))
			case r.busy():
				aiWaiting(c, p, "Investigating")
			case t != nil && t.err != "":
				ui.Text(c, t.err).FontSize(13).TextColor(p.Text).Wrap().Selectable()
			default:
				setText(c, p, "The agent did not provide a final assessment.")
			}
		})
	})
}

// aiProgress says what the agent reads now, while it has concluded nothing.
func (a *App) aiProgress(c *ui.Context, p *palette, r *aiRunView, t *aiTurn, reads int) {
	what := "Investigating"
	if n := len(t.activity); n > 0 {
		if s := t.activity[n-1].step; s != nil && s.Status == "running" {
			what = describeToolCall(s.Tool, s.Summary) + "…"
		} else if elapsed(t.heard, time.Now()) >= 8 {
			what = "Thinking"
		}
	}
	tail := ""
	if reads > 0 {
		tail = plural(reads, "read", "reads")
	}
	if s := elapsed(t.began, time.Now()); s >= 2 && r.replayed {
		tail = joinParts(" · ", tail, fmt.Sprintf("%ds", s))
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		ui.Text(c, what).FontSize(13).TextColor(p.Text).Grow(1).Basis(0).MinWidth(0).Wrap()
		ui.Text(c, tail).FontSize(12).TextColor(p.Text3).Shrink(0)
	})
}

func (a *App) aiAssessment(c *ui.Context, p *palette, r *aiRunView, ev *aiEvidence, cur int) {
	t := r.turns[cur]
	d := t.diagnosis
	items := ev.resolve(d, cur)
	byRef := func(ref string) int {
		return slices.IndexFunc(d.Evidence, func(e AIEvidenceItem) bool { return e.Ref == ref })
	}
	story := orDefault(d.Report, "")
	parts, placed := placeStory(splitStory(story, byRef), items)
	isStory := d.Summary != "" || len(placed) > 0
	signals := []evSignal{}
	if d.Healthy {
		signals = ev.signals(items)
	}
	openGaps, routine := ev.limitLines()
	needsCheck := r.needsCheck()

	heading := "Assessment"
	switch {
	case needsCheck:
		heading = "Assessment before apply"
	case r.superseded():
		heading = "Earlier assessment"
	case t.verify:
		heading = "AI recheck"
	case r.newerEvidence():
		heading = "Initial assessment"
	}
	ui.Column(c.Key("assessment")).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, heading).FontSize(15).FontWeight(600).TextColor(p.Text)
			if needsCheck {
				smallTag(c, p, "Current state unverified", p.Warning)
			} else if r.newerEvidence() {
				smallTag(c, p, "Newer evidence below", p.Warning)
			}
			if last := r.lastTurn(); r.awaitVerify || r.sending == "verify" || (last.verify && !last.done && !r.dead()) {
				smallTag(c, p, "Verifying…", p.Info)
			}
		})
		if needsCheck {
			ui.Row(c.Key("check")).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					setWarn(c, p, "This assessment predates the apply attempt. Check the current status before relying on it.")
				})
				if !r.dead() && a.settingsButton(c.Key("check-now"), "Check current status", setSecondary, r.blocked()) {
					a.checkStatus(r)
				}
			})
		} else if r.newerEvidence() {
			setWarn(c, p, "Some evidence below was collected after this assessment. Validate the conclusion against it before acting.")
		}
		if d.Healthy && r.originalIssue != nil && r.originalIssue.Status == "active" {
			setWarn(c, p, "Radar still detects the original issue on this resource.")
		}
		a.aiVerdictCard(c.Key("verdict"), p, r, ev, cur, items, parts, placed, signals, openGaps, routine, isStory)
	})

	if r.run.questionOnly() {
		a.aiFocus(c.Key("focus"), p, r, ev, items)
	}
	earlier := 0
	for _, x := range r.turns[:cur] {
		if x.assesses() {
			earlier++
		}
	}
	if earlier > 0 {
		ui.Row(c.Key("earlier")).Children(func() {
			if homeLink(c, plural(earlier, "earlier assessment", "earlier assessments")+" · in Activity", 12, p.Text3).Clicked() {
				a.showPane(r, paneActivity)
			}
		})
	}
	if isStory && len(parts) > 0 {
		a.aiStory(c.Key("story"), p, r, items, parts)
	}
	a.aiNextSteps(c.Key("steps"), p, r, t)
	a.aiCaptured(c.Key("captured"), p, r, ev, items, placed)
}

func (a *App) aiVerdictCard(c *ui.Context, p *palette, r *aiRunView, ev *aiEvidence, cur int, items []evItem, parts []storyPart, placed map[*evObservation]bool,
	signals []evSignal, openGaps, routine []string, isStory bool) {
	t := r.turns[cur]
	d := t.diagnosis
	var loud []evSignal
	for _, s := range signals {
		if s.says == "" || s.says == "contradiction" {
			loud = append(loud, s)
		}
	}
	border := p.Border
	switch {
	case len(loud) > 0 || d.Inconclusive:
		border = p.Warning.Alpha(0.5)
	case d.Healthy:
		border = p.Success.Alpha(0.5)
	}
	ui.Column(c).Padding(16).Gap(12).Radius(10).Background(p.Surface).Border(1, border).Children(func() {
		title := d.Summary
		if title == "" {
			switch {
			case d.Healthy && slices.ContainsFunc(signals, func(s evSignal) bool { return s.says == "contradiction" }):
				title = "Assessment conflicts with captured evidence"
			case d.Healthy && len(loud) > 0:
				title = "Agent reports no active problem; adverse evidence remains"
			case d.Healthy && len(openGaps) > 0:
				title = "No problem identified in available evidence"
			case d.Healthy:
				title = "No problem found in checked evidence"
			case d.Inconclusive:
				title = "Couldn't determine"
			default:
				title = "Likely cause"
			}
		}
		ui.Row(c.Key("title")).Gap(12).AlignItems(ui.Start).Children(func() {
			var spans []ui.Span
			for _, part := range verdictParts(title) {
				if part.code {
					spans = append(spans, ui.Span{Text: part.text, Font: fontMono, Size: 16, Color: p.Text})
				} else {
					spans = append(spans, ui.Span{Text: part.text})
				}
			}
			ui.RichText(c, spans...).FontSize(18).LineHeight(1.4).FontWeight(600).TextColor(p.Text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
			word, tip, color := certaintyLabel[d.Certainty], certaintyMeans[d.Certainty], p.Text3
			switch {
			case d.Healthy:
				word, tip, color = "Healthy", "The agent found no active problem in what it checked.", p.Success
			case d.Inconclusive:
				word, tip, color = "Inconclusive", "The evidence did not settle the question.", p.Warning
			case d.Certainty == "established":
				color = p.Success
			case d.Certainty == "likely":
				color = p.Info
			}
			if word != "" {
				smallTag(c, p, word, color).Tooltip(tip).Shrink(0)
			}
		})
		if t.question != "" && !t.verify {
			setHint(c, p, "Revised after: “"+strings.Join(strings.Fields(t.question), " ")+"”")
		}
		for i, s := range loud {
			o := s.group.latest
			ui.Row(c.Key(fmt.Sprintf("signal:%d", i))).Gap(8).Padding(8, 10).Radius(6).AlignItems(ui.Center).Background(p.Warning.Alpha(0.1)).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(p.Warning)
				text := "Radar flagged " + o.title + " · no explanation is linked to it"
				if s.says == "contradiction" {
					text = "The agent calls " + o.title + " a cause and still reports healthy"
				}
				ui.Text(c, text).FontSize(12).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0)
				if homeLink(c, "View the card", 12, p.AccentText).Clicked() {
					a.showEvidence(r, s.group)
				}
			})
		}
		if cause := storyPlain(d.RootCause); cause != "" && cause != d.Summary {
			a.agentText(c.Key("cause"), p, r, items, cause, 13)
		} else if d.Inconclusive && d.Summary == "" {
			setText(c, p, "Try a follow-up with more context, or investigate again.")
		}
		still := append(slices.Clone(d.Unresolved), openGaps...)
		if len(still) > 0 {
			setPanel(c.Key("still-open"), p.Base, p.Border).Gap(4).Children(func() {
				ui.Text(c, cond(d.Inconclusive, "What blocked a conclusion", "Still open")).FontSize(12).FontWeight(600).TextColor(p.Text2)
				for i, s := range still {
					bulletText(c.Key(i), p, s)
				}
			})
		}
		if len(routine) > 0 {
			r.fold(c, p, "coverage", fmt.Sprintf("Radar's coverage · %s", plural(len(routine), "routine limit", "routine limits")), false, func() {
				ui.Column(c.Key("routine")).Gap(4).Children(func() {
					for i, s := range routine {
						bulletText(c.Key(i), p, s)
					}
				})
			})
		}
		if !isStory && d.Report != "" {
			r.fold(c, p, "report", "Full analysis", d.RootCause == "", func() { a.agentText(c.Key("report-text"), p, r, items, storyPlain(d.Report), 13) })
		}
		a.aiExplanation(c, p, r, t)
		r.fold(c, p, "details", "Assessment details", false, func() { a.aiAssessmentDetails(c.Key("details-body"), p, r, ev, d, items) })
		ui.Row(c.Key("foot")).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "AI-generated — review before applying").FontSize(11).TextColor(p.Text3).Grow(1)
			cluster := orDefault(parseContextName(r.run.Context).cluster, r.run.Context)
			var cards []*evObservation
			for _, part := range parts {
				if part.card && part.item >= 0 && part.item < len(items) && items[part.item].obs != nil {
					cards = append(cards, items[part.item].obs)
				}
			}
			if len(cards) == 0 {
				for _, it := range items {
					if it.obs != nil && !slices.Contains(cards, it.obs) {
						cards = append(cards, it.obs)
					}
				}
			}
			var flags []string
			for _, s := range loud {
				flags = append(flags, s.group.latest.title)
			}
			ui.Text(c, "Copy for a channel").FontSize(11).TextColor(p.Text3)
			setCopy(c.Key("copy"), r.assessmentText(d, cluster, items, cards, still, flags), "Copy for a channel")
		})
	})
}

func bulletText(c *ui.Context, p *palette, s string) {
	ui.Row(c).Gap(6).AlignItems(ui.Start).Children(func() {
		ui.Text(c, "•").FontSize(12).TextColor(p.Text3).Shrink(0)
		ui.Text(c, storyPlain(s)).FontSize(12).LineHeight(1.5).TextColor(p.Text2).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
	})
}

func (a *App) aiExplanation(c *ui.Context, p *palette, r *aiRunView, t *aiTurn) {
	x := r.explanation(t.ended)
	ask := func(label string) {
		if r.dead() || !a.runAgent(r).Explains || t.ended == 0 {
			return
		}
		ui.Row(c.Key("explain")).Children(func() {
			if a.settingsButton(c, label, setSecondary, r.blocked()) {
				a.explainAssessment(r, t)
			}
		})
	}
	switch {
	case r.sending == "explain" || (x != nil && !x.done && !r.dead()):
		aiWaiting(c.Key("explaining"), p, "Explaining this assessment…")
	case x == nil:
		ask("Explain simply")
	case x.err != "":
		ui.Text(c, "The explanation failed: "+x.err).FontSize(12).TextColor(p.Error).Wrap().Selectable()
		ask("Try again")
	default:
		text := x.answer()
		r.fold(c, p, "explanation", "Plain-language explanation", true, func() {
			setPanel(c.Key("explanation-text"), p.Base, p.Border).Children(func() {
				a.agentText(c, p, r, nil, text, 13)
				ui.Row(c).Justify(ui.End).Children(func() { setCopy(c, text, "Copy the explanation") })
			})
		})
	}
}

func (a *App) aiAssessmentDetails(c *ui.Context, p *palette, r *aiRunView, ev *aiEvidence, d *AIDiagnosis, items []evItem) {
	ui.Column(c).Gap(8).Children(func() {
		if d.Confidence != nil {
			word := "Low"
			if *d.Confidence >= 0.8 {
				word = "High"
			} else if *d.Confidence >= 0.5 {
				word = "Medium"
			}
			setSmall(c, p, "Agent confidence: "+word+" · self-reported")
		}
		if d.Notes != "" {
			ui.Text(c, "Evidence considered").FontSize(11).FontWeight(600).TextColor(p.Text3)
			a.agentText(c.Key("notes"), p, r, items, storyPlain(d.Notes), 12)
		}
		if len(d.RuledOut) > 0 {
			ui.Text(c, "Ruled out").FontSize(11).FontWeight(600).TextColor(p.Text3)
			for i, x := range d.RuledOut {
				bulletText(c.Key(fmt.Sprintf("ruled:%d", i)), p, x.Hypothesis)
			}
		}
		var refs []string
		if d.RootCauseEvidence != nil {
			refs = d.RootCauseEvidence.Refs
		}
		for _, it := range items {
			if it.src != nil {
				refs = append(refs, it.Ref)
			}
		}
		refs = uniqueStrings(refs)
		var used []*evSource
		for _, s := range ev.source {
			if s.step.EvidenceRef != "" && slices.Contains(refs, s.step.EvidenceRef) {
				used = append(used, s)
			}
		}
		if len(used) > 0 {
			ui.Text(c, fmt.Sprintf("Sources used for this assessment · %d", len(used))).FontSize(11).FontWeight(600).TextColor(p.Text3)
		}
		for i, s := range used {
			ui.Row(c.Key(fmt.Sprintf("source:%d", i))).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, prettyTool(s.step.Tool)+" · "+s.scope()).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Shrink(1)
				if homeLink(c, "View result", 12, p.AccentText).Clicked() {
					r.payload = s.step
				}
			})
		}
		var loose []evItem
		unlinked := d.UnlinkedEvidence
		for _, it := range items {
			if it.obs == nil && it.Claim != "" {
				loose = append(loose, it)
			}
		}
		if len(loose) > 0 {
			ui.Text(c, "Notes without a card").FontSize(11).FontWeight(600).TextColor(p.Text3)
		}
		for i, it := range loose {
			bulletText(c.Key(fmt.Sprintf("loose:%d", i)), p, joinParts(" · ", it.Claim, orDefault(lostReasons[it.lost], "The result is in Activity.")))
		}
		if unlinked > 0 {
			setHint(c, p, plural(unlinked, "citation", "citations")+" could not be matched to Radar's record.")
		}
		if d.EvidenceMalformed {
			setHint(c, p, "The agent's evidence list was malformed, so part of it is missing.")
		}
		if d.OmittedEntries > 0 {
			setHint(c, p, plural(d.OmittedEntries, "entry was", "entries were")+" left out for length.")
		}
		if d.Confidence == nil && d.Notes == "" && len(d.RuledOut)+len(used)+len(loose)+unlinked == 0 {
			setHint(c, p, "The agent cited no Radar results for this assessment.")
		}
	})
}

// aiFocus lists what a question came to rest on, each a thing to investigate
// by itself, as a fix applies to one resource.
func (a *App) aiFocus(c *ui.Context, p *palette, r *aiRunView, ev *aiEvidence, items []evItem) {
	pins := ev.focus(items)
	setPanel(c, p.Surface, p.Border).Children(func() {
		ui.Text(c, "Focused on").FontSize(13).FontWeight(600).TextColor(p.Text)
		if len(pins) == 0 {
			setSmall(c, p, "This assessment didn’t single out one resource Radar read. A fix is applied from an investigation of the resource it changes.")
		}
		if r.stale() {
			setSmall(c, p, "In the cluster this investigation ran against. This investigation ended when Radar switched clusters; connect to that cluster and find them there to investigate one.")
		}
		canAsk := !r.dead() && a.ai.agents.Enabled
		for i, pin := range pins {
			ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, pin.String()).FontSize(13).TextColor(p.Text).SingleLine().MinWidth(0).Grow(1).Basis(0).Selectable()
				if canAsk && a.settingsButton(c, "Investigate", setSecondary, false) {
					a.askAgain(r, &pin)
				}
			})
		}
		if canAsk {
			ui.Row(c.Key("other")).Children(func() {
				if homeLink(c, cond(len(pins) == 0, "Choose a resource to investigate…", "Choose another resource…"), 12, p.AccentText).Clicked() {
					a.askAgain(r, nil)
				}
			})
		}
	})
}

// askAgain puts the run's question in the composer, about pin.
func (a *App) askAgain(r *aiRunView, pin *aiPin) {
	a.closeAIRun()
	a.askAbout(r.run.Question, pin, nil)
	if pin == nil {
		a.ai.ask.picker.open = true
	}
}

// --- The story ---

func (a *App) aiStory(c *ui.Context, p *palette, r *aiRunView, items []evItem, parts []storyPart) {
	ui.Column(c).Padding(16).Gap(12).Radius(10).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Text(c, "Why · Agent analysis").FontSize(13).FontWeight(600).TextColor(p.Text)
		// A long story starts with its first card and what leads to it.
		first := slices.IndexFunc(parts, func(x storyPart) bool { return x.card })
		long := len(parts) > 4 && first >= 0 && first+1 < len(parts)
		open, set := r.opens["story"]
		if !set {
			open = true
		}
		for i, part := range parts {
			if long && !open && i != first && i != first-1 {
				continue
			}
			if !part.card {
				a.agentText(c.Key(i), p, r, items, part.prose, 13)
				continue
			}
			if part.item >= 0 && part.item < len(items) && items[part.item].obs != nil {
				a.evidenceCard(c.Key(i), p, r, items[part.item].obs, items, cardPlace{inStory: true, compact: part.compact, open: !part.compact})
				continue
			}
			lost := lostReason(items, part.item)
			if lost == "nocard" {
				src := items[part.item].src
				ui.Row(c.Key(i)).Children(func() {
					if homeLink(c, "Result in Activity · "+prettyTool(src.step.Tool), 12, p.Text3).Clicked() {
						r.payload = src.step
					}
				})
				continue
			}
			setHint(c.Key(i), p, orDefault(lostReasons[lost], lostReasons["invalid"]))
		}
		if long {
			ui.Row(c.Key("more")).Children(func() {
				if homeLink(c, cond(open, "Show less", "Show the full analysis"), 12, p.AccentText).Clicked() {
					r.opens["story"] = !open
				}
			})
		}
	})
}

// --- Next steps ---

func (a *App) aiNextSteps(c *ui.Context, p *palette, r *aiRunView, t *aiTurn) {
	d := t.diagnosis
	steps := d.steps()
	if len(steps) == 0 {
		return
	}
	heading := "Next steps"
	switch {
	case r.needsCheck():
		heading = "Earlier proposed steps"
	case t.verify:
		heading = "Next steps from AI recheck"
	}
	body := func() { a.aiStepList(c, p, r, t, steps) }
	if r.superseded() {
		r.fold(c, p, "old-steps", cond(d.Healthy, "Recommendations for reference", "Earlier recommendations"), false, body)
		return
	}
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, heading).FontSize(15).FontWeight(600).TextColor(p.Text)
		body()
	})
}

func (a *App) aiStepList(c *ui.Context, p *palette, r *aiRunView, t *aiTurn, steps []AIDiagnosisStep) {
	d := t.diagnosis
	rec := d.recommended()
	lead := max(rec, 0)
	offer, why := r.applyOffer(a.runAgent(r).Apply)
	all := r.opens["steps:all"]
	ui.Column(c.Key("step-list")).Radius(10).Background(p.Surface).Border(1, p.Border).Clip().Children(func() {
		for i, s := range steps {
			key := fmt.Sprintf("plan:%d", i)
			open, set := r.opens[key]
			if !set {
				open = i == lead || all
			}
			ui.Column(c.Key(i)).BorderWidth(cond[float32](i > 0, 1, 0), 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
				headline := stepHeadline(storyPlain(s.Text))
				head := ui.ButtonBase(c.Key("head")).Label(headline).Row().Gap(8).Padding(10, 14).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
				if head.Hovered() {
					head.Background(p.Hover)
				}
				head.Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(12).TextColor(p.Text3).Shrink(0)
					if k := stepKindLabel[s.Kind]; k != "" {
						smallTag(c, p, k, cond(s.Kind == "mitigate", p.Warning, p.Info)).Shrink(0)
					}
					if i == rec {
						smallTag(c, p, "Recommended", p.Success).Shrink(0)
					}
					ui.Text(c, cond(open, "", headline)).FontSize(13).TextColor(p.Text).SingleLine().Grow(1).Basis(0).MinWidth(0)
					ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(13).TextColor(p.Text3).Shrink(0)
				})
				if head.Clicked() {
					r.opens[key] = !open
				}
				if !open {
					return
				}
				ui.Column(c.Key("body")).Gap(8).Padding(0, 14, 12, 14).Children(func() {
					if s.Precondition != "" {
						setWarn(c, p, "Only if "+onlyIf(s.Precondition)+".")
					}
					a.agentText(c.Key("text"), p, r, nil, storyPlain(s.Text), 13)
					// Fenced commands carry a copy button of their own.
					for j, cmd := range stepCommands(fencedBlock.ReplaceAllString(s.Text, "")) {
						commandBox(c.Key(fmt.Sprintf("cmd:%d", j)), p, cmd)
					}
					if i != rec {
						return
					}
					if d.RecommendedReason != "" {
						setHint(c, p, d.RecommendedReason)
					}
					if why != "" {
						setHint(c, p, why)
					}
					if offer && (s.Kind == "" || s.Kind == "mitigate") {
						ui.Row(c.Key("apply")).Children(func() {
							if a.settingsButton(c, "Apply…", setBrand, false) {
								r.applying = &aiApply{turn: t, step: i}
							}
						})
					}
				})
			})
		}
	})
	if rec < 0 {
		setHint(c, p, "Review these steps before changing the workload.")
	}
	if len(steps) > 1 {
		label := cond(len(steps) == 2, "Expand the other step", "Expand all steps")
		if all {
			label = cond(rec >= 0, "Show only recommended step", "Show only first step")
		}
		ui.Row(c.Key("all-steps")).Children(func() {
			if homeLink(c, label, 12, p.AccentText).Clicked() {
				for i := range steps {
					delete(r.opens, fmt.Sprintf("plan:%d", i))
				}
				r.opens["steps:all"] = !all
			}
		})
	}
}

// --- What else Radar returned ---

func (a *App) aiCaptured(c *ui.Context, p *palette, r *aiRunView, ev *aiEvidence, items []evItem, placed map[*evObservation]bool) {
	shown := map[*evGroup]bool{}
	for o := range placed {
		// A card for an older reading leaves the newest one to be listed.
		if o == o.group.latest {
			shown[o.group] = true
		}
	}
	now, past := ev.captured(items, shown)
	if len(now)+len(past) == 0 {
		return
	}
	label := "Captured results"
	switch {
	case len(shown) > 0:
		label += fmt.Sprintf(" · %d · %d shown above", len(now)+len(past), len(shown))
	case r.busy():
		label += fmt.Sprintf(" · %d collected so far", len(now)+len(past))
	default:
		label += fmt.Sprintf(" · %d", len(now)+len(past))
	}
	if r.jump != "" && slices.ContainsFunc(slices.Concat(now, past), func(g *evGroup) bool { return g.key() == r.jump }) {
		r.opens["captured"] = true
	}
	ui.Column(c).Gap(8).Children(func() {
		r.fold(c, p, "captured", label, len(shown) == 0, func() {
			for i, g := range now {
				a.evidenceCard(c.Key(fmt.Sprintf("now:%d", i)), p, r, g.latest, items, cardPlace{})
			}
			if len(past) == 0 {
				return
			}
			ui.Text(c, "Previous observations").FontSize(13).FontWeight(600).TextColor(p.Text).MarginTop(4)
			setHint(c, p, "Earlier does not mean resolved.")
			for i, g := range past {
				a.evidenceCard(c.Key(fmt.Sprintf("past:%d", i)), p, r, g.latest, items, cardPlace{})
			}
		})
	})
}
