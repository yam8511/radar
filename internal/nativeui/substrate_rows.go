package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// Needs attention as one list
// (web/src/components/substrate/SubstrateAttentionList.tsx).

// subAttentionBudget is how many rows show before the rest folds; every
// critical row shows. The server's ranking is kept, so the fold never hides
// something more urgent than what shows.
const subAttentionBudget = 3

func subAttentionShown(rows []substrate.Attention) int {
	critical := 0
	for _, r := range rows {
		if r.Severity == substrate.SeverityCritical {
			critical++
		}
	}
	return min(len(rows), max(subAttentionBudget, critical))
}

// subAttentionMore is the fold's label: how many rows it holds, by severity.
func subAttentionMore(rows []substrate.Attention) string {
	var by []string
	for _, s := range subSeverities {
		n := 0
		for _, r := range rows {
			if r.Severity == s {
				n++
			}
		}
		if n > 0 {
			by = append(by, fmt.Sprintf("%d %s", n, s))
		}
	}
	return fmt.Sprintf("Show %d more (%s)", len(rows), strings.Join(by, ", "))
}

func subWorkerRule(rule string) bool { return subAttentionArea(rule) == subWorkers }

// --- Links

// subLinkRuns is a link to what a row names, after its kind. short drops the
// namespace, which then shows on hover: every row repeating it is noise.
func (a *App) subLinkRuns(s substrate.Subject, label string, short bool) []pgHARun {
	full := subSubjectLabel(s, 0)
	r := pgHARun{Text: orDefault(label, full), Mono: s.Kind != substrate.SubjectActors, Do: func() { a.subOpenSubject(s) }}
	if s.Kind == substrate.SubjectActors {
		r.Text += " →"
		return []pgHARun{r}
	}
	if label == "" && short && s.Namespace != "" && s.Name != "" {
		r.Text, r.Tip = s.Name, full
	}
	return []pgHARun{pgDim(subSubjectKind(s.Kind) + " "), r}
}

func (a *App) subActorsRun(text string, filter map[string]string) pgHARun {
	return pgHARun{Text: text, Do: func() { a.subShowActors(filter) }}
}

// subRowLinkLabel words a row's link to the actors it covers.
func subRowLinkLabel(r *substrate.Attention) string {
	switch r.Rule {
	case substrate.RuleCrashedActors:
		return "View all crashed actors"
	case substrate.RuleUploadOverdue:
		return "View all suspended actors"
	case substrate.RuleStuckTransition:
		return "View all " + orDefault(r.Subject.Filter["state"], "transitioning") + " actors"
	case substrate.RuleWorkerRestarting:
		if r.Subject.Kind == substrate.SubjectActors {
			return "View " + plural(r.Count, "affected actor", "affected actors")
		}
	}
	return ""
}

// subGroupFilter is the Actors list narrowed to one group of a row: its
// template, or the worker the actors wait on. Nil for any other group.
func subGroupFilter(r *substrate.Attention, g substrate.Tally) map[string]string {
	if g.Subject == nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range r.Subject.Filter {
		out[k] = v
	}
	switch {
	case g.Subject.Kind == substrate.SubjectActorTemplate:
		out["template"] = g.Subject.Atespace + "/" + g.Subject.Name
	case g.Subject.Kind == substrate.SubjectWorker && g.Subject.Name != "":
		out["worker"] = g.Subject.Name
	default:
		return nil
	}
	return out
}

func (a *App) subGroupRun(r *substrate.Attention, g substrate.Tally) pgHARun {
	label := g.Text
	if g.Subject != nil {
		label = subSubjectLabel(*g.Subject, 0)
	}
	run := pgHARun{Text: label, Mono: true}
	if f := subGroupFilter(r, g); f != nil {
		run.Do = func() { a.subShowActors(f) }
	}
	return run
}

func (a *App) subGroupRuns(r *substrate.Attention, groups []substrate.Tally) []pgHARun {
	var runs []pgHARun
	for i, g := range groups {
		if i > 0 {
			runs = append(runs, pgDim(cond(i == len(groups)-1, " and ", ", ")))
		}
		runs = append(runs, a.subGroupRun(r, g), pgDim(fmt.Sprintf(" (%d)", g.Count)))
	}
	return runs
}

// --- A crash row's remedies

// subRemedy is a step of a known cause, and the groups it is for.
type subRemedy struct {
	step, command, then, cause string
	groups                     []substrate.Tally
}

func (r *subRemedy) count() int {
	n := 0
	for _, g := range r.groups {
		n += g.Count
	}
	return n
}

// subRemedies are a row's groups by remedy: those whose cause names one, and
// the rest, which share the row's general step.
func subRemedies(r *substrate.Attention) (remedies []subRemedy, rest []substrate.Tally) {
	for _, g := range r.Groups {
		if g.NextStep == "" {
			rest = append(rest, g)
			continue
		}
		i := slices.IndexFunc(remedies, func(x subRemedy) bool {
			return x.step == g.NextStep && x.command == g.Command && x.then == g.ThenCommand
		})
		if i < 0 {
			i = len(remedies)
			remedies = append(remedies, subRemedy{step: g.NextStep, command: g.Command, then: g.ThenCommand, cause: g.Cause})
		}
		remedies[i].groups = append(remedies[i].groups, g)
	}
	return remedies, rest
}

// subSplits says a row splits its crashes by remedy: no one command is offered
// as though every crash shared it.
func subSplits(r *substrate.Attention) bool {
	remedies, rest := subRemedies(r)
	return len(remedies) > 1 || len(remedies) == 1 && len(rest) > 0
}

func subCauseWords(cause string) string {
	return cond(cause == substrate.CauseMemoryLimit, "killed over their memory limit", "")
}

// subNamedRemedyGroups is how many templates a remedy names on the visible
// line; more wait under the step.
const subNamedRemedyGroups = 2

func subOthersLead(r *substrate.Attention, remedies []subRemedy, rest []substrate.Tally) string {
	others := r.Count - remedies[0].count()
	who := cond(others == 1, "The other one", fmt.Sprintf("The other %d", others))
	if len(remedies) != 1 || remedies[0].cause != substrate.CauseMemoryLimit {
		return who + " crashed"
	}
	// A template lands in the rest when any of its crashes is not of the named
	// cause, so its others may be of it: they "include" other causes.
	if !slices.ContainsFunc(rest, func(g substrate.Tally) bool { return g.Count != 1 }) {
		return who + " crashed for another reason"
	}
	return who + " include crashes for other reasons"
}

// --- Drawing

func (a *App) subAttentionRows(c *ui.Context, tk *theme.Tokens, key string, rows []substrate.Attention) {
	p, v := a.pal(), a.substrate
	n := subAttentionShown(rows)
	more := key + ":more"
	shown := rows
	if !v.open[more] {
		shown = rows[:n]
	}
	ui.Column(c.Key(key)).MinWidth(0).Children(func() {
		for i := range shown {
			r := &shown[i]
			e := ui.Column(c.Key(r.ID)).Padding(6, 0).Gap(3).MinWidth(0)
			if i > 0 {
				e.BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6))
			}
			e.Children(func() { a.subAttentionRow(c, tk, p, key, r) })
		}
		if len(rows) > n {
			ui.Box(c.Key("fold")).MarginTop(8).Children(func() {
				if sbScreenFold(c, p, cond(v.open[more], "Show fewer", subAttentionMore(rows[n:])), v.open[more], p.AccentText) {
					v.open[more] = !v.open[more]
				}
			})
		}
	})
}

func (a *App) subSmall(c *ui.Context, p *palette, runs ...pgHARun) {
	a.pgHADrawLine(c, p, pgHALine{Small: true, Runs: runs})
}

func (a *App) subAttentionRow(c *ui.Context, tk *theme.Tokens, p *palette, list string, r *substrate.Attention) {
	level := subSeverityLevel(r.Severity)
	ui.Row(c.Key("title")).GapX(16).GapY(2).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Children(func() {
			subDot(c, p, level)
			ui.Text(c, r.Title).FontSize(14).FontWeight(500).TextColor(sandboxInk(p, level)).Wrap().MinWidth(0)
		})
		ui.Box(c).MinWidth(0).MaxWidthPercent(100).Children(func() { a.subSmall(c, p, a.subLinkRuns(r.Subject, subRowLinkLabel(r), true)...) })
	})

	crash := r.Rule == substrate.RuleCrashedActors
	lead, rest := subSplitReading(r.Reading)
	if crash {
		// A crash row's visible cause is where its crashes concentrate; its
		// reading is provenance.
		lead, rest = "", r.Reading
		if g := r.Groups; len(g) > 1 && g[0].Subject != nil && g[0].Subject.Kind == substrate.SubjectActorTemplate && g[0].Count*2 > r.Count {
			a.subSmall(c.Key("lead"), p, pgTxt(fmt.Sprintf("%d of the %d use template ", g[0].Count, r.Count)), a.subGroupRun(r, g[0]))
		}
	}
	if lead != "" {
		a.subSmall(c.Key("lead"), p, pgDim(lead))
	}

	key := list + ":" + r.ID
	open := a.substrate.open[key]
	if rest == "" && r.NextStep == "" && r.Command == "" && len(r.Related) == 0 && len(r.Groups) < 2 && len(r.Messages) < 2 && len(r.Nodes) == 0 && len(r.Sample) == 0 {
		return
	}
	if sbScreenFold(c.Key("details"), p, "Details", open, p.Text3) {
		a.substrate.open[key] = !open
	}
	if !open {
		return
	}
	ui.Column(c.Key("more")).Gap(6).PaddingLeft(16).PaddingBottom(2).MinWidth(0).Children(func() {
		if rest != "" {
			a.subSmall(c.Key("rest"), p, pgDim(rest))
		}
		if !r.Since.IsZero() {
			a.subSmall(c.Key("since"), p, pgHARun{Text: "for at least " + subDuration(time.Since(r.Since)), Shade: shadeFaint,
				Tip: "Newest change among them: the condition has held at least since " + subLocalTime(r.Since) + "."})
		}
		if subWorkerRule(r.Rule) && r.Subject.Kind == substrate.SubjectWorker && r.Subject.Name != "" && r.Count > 0 {
			a.subSmall(c.Key("assigned"), p, a.subActorsRun("View all actors assigned to this worker →", map[string]string{"worker": r.Subject.Name}))
		}
		a.subRowSteps(c.Key("steps"), tk, p, r)
		a.subRowRelated(c.Key("related"), p, r)
		a.subRowActors(c.Key("sample"), p, r)
		a.subRowTallies(c.Key("tallies"), p, r)
	})
}

func (a *App) subStep(c *ui.Context, tk *theme.Tokens, p *palette, lead []pgHARun, step, command, then string) {
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		a.subSmall(c.Key("step"), p, append(lead, pgTxt(step))...)
		a.subCommand(c, tk, "command", command)
		if command != "" {
			a.subCommand(c, tk, "then", then)
		}
	})
}

// subRowSteps is a row's next step with its commands; a crash row whose groups
// name a cause gives that cause's remedy first, then what the rest can do.
func (a *App) subRowSteps(c *ui.Context, tk *theme.Tokens, p *palette, r *substrate.Attention) {
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		if !subSplits(r) {
			if r.NextStep != "" || r.Command != "" {
				a.subStep(c.Key("next"), tk, p, []pgHARun{pgTxt("Next step: ")}, r.NextStep, r.Command, r.ThenCommand)
			}
			return
		}
		remedies, rest := subRemedies(r)
		first := &remedies[0]
		lead := []pgHARun{pgTxt(fmt.Sprintf("Next step for %d", first.count()) + cond(first.cause != "", " "+subCauseWords(first.cause), "") + ", ")}
		switch {
		case len(first.groups) > subNamedRemedyGroups:
			lead = append(lead, pgTxt(fmt.Sprintf("on %d templates", len(first.groups))))
		case len(first.groups) == 1:
			lead = append(lead, pgTxt("on "), a.subGroupRun(r, first.groups[0]))
		default:
			for i, g := range first.groups {
				lead = append(lead, pgTxt(cond(i > 0, " and ", "")+fmt.Sprintf("%d on ", g.Count)), a.subGroupRun(r, g))
			}
		}
		a.subStep(c.Key("next"), tk, p, append(lead, pgTxt(": ")), first.step, first.command, first.then)
		if r.Count > first.count() {
			runs := []pgHARun{pgDim(subOthersLead(r, remedies, rest))}
			if len(rest) == 1 && len(remedies) == 1 {
				if f := subGroupFilter(r, rest[0]); f != nil {
					runs = append(runs, pgDim(": "), a.subActorsRun("view crashes on this template →", f))
				}
			}
			if len(runs) == 1 {
				runs = append(runs, pgDim("."))
			}
			a.subSmall(c.Key("others"), p, runs...)
		}
		if len(first.groups) > subNamedRemedyGroups {
			a.subSmall(c.Key("named"), p, append([]pgHARun{pgDim(orDefault(sandboxCapital(subCauseWords(first.cause)), "With that step") + ": ")}, a.subGroupRuns(r, first.groups)...)...)
		}
		for i := range remedies[1:] {
			x := &remedies[i+1]
			lead := append([]pgHARun{pgTxt("Next step for ")}, a.subGroupRuns(r, x.groups)...)
			a.subStep(c.Key(i), tk, p, append(lead, pgTxt(cond(x.cause != "", ", "+subCauseWords(x.cause), "")+": ")), x.step, x.command, x.then)
		}
		if len(rest) > 0 {
			n := (&subRemedy{groups: rest}).count()
			lead := append([]pgHARun{pgTxt("For the other " + cond(n == 1, "one", fmt.Sprint(n)) + ", on ")}, a.subGroupRuns(r, rest)...)
			a.subStep(c.Key("rest"), tk, p, append(lead, pgTxt(": ")), r.NextStep, "", "")
		}
	})
}

func (a *App) subRowRelated(c *ui.Context, p *palette, r *substrate.Attention) {
	var runs []pgHARun
	for _, s := range r.Related {
		// A worker already links to its Pod.
		if r.Subject.Kind == substrate.SubjectWorker && s.Kind == substrate.SubjectPod && s.Name == r.Subject.Name {
			continue
		}
		if len(runs) > 0 {
			runs = append(runs, pgFaint("   "))
		}
		runs = append(runs, a.subLinkRuns(s, "", true)...)
	}
	if len(runs) > 0 {
		a.subSmall(c, p, runs...)
	}
}

// subRowActors are a worker row's actors, under the worker rather than as rows
// of their own.
func (a *App) subRowActors(c *ui.Context, p *palette, r *substrate.Attention) {
	if !subWorkerRule(r.Rule) || len(r.Sample) == 0 {
		return
	}
	shown := r.Sample[:min(4, len(r.Sample))]
	runs := []pgHARun{pgDim("Actors on it: ")}
	for i, s := range shown {
		if i > 0 {
			runs = append(runs, pgDim(", "))
		}
		runs = append(runs, pgHARun{Text: s.Name, Mono: true, Do: func() {
			a.subOpenSubject(substrate.Subject{Kind: substrate.SubjectActor, Atespace: s.Atespace, Name: s.Name})
		}})
	}
	if more := r.Count - len(shown); more > 0 {
		if r.Subject.Kind == substrate.SubjectWorker && r.Subject.Name != "" {
			runs = append(runs, pgDim(" and "), a.subActorsRun("view all assignments →", map[string]string{"worker": r.Subject.Name}))
		} else {
			runs = append(runs, pgDim(fmt.Sprintf(" and %d more", more)))
		}
	}
	a.subSmall(c, p, runs...)
}

type subTallyItem struct {
	runs  []pgHARun
	count int
}

// subRowTallies are a row's breakdowns: actors per template or worker,
// Substrate's most common messages, the nodes holding the files.
func (a *App) subRowTallies(c *ui.Context, p *palette, r *substrate.Attention) {
	var groups, messages, nodes []subTallyItem
	title := "By template"
	// A crash row split by remedy names its templates beside each step already.
	if len(r.Groups) > 1 && !subSplits(r) {
		for _, g := range r.Groups {
			run := a.subGroupRun(r, g)
			if run.Do != nil {
				if g.Subject.Kind == substrate.SubjectWorker {
					run.Text, title = g.Subject.Name, "By worker"
				}
				run.Text += " · View matching actors"
			}
			groups = append(groups, subTallyItem{[]pgHARun{run}, g.Count})
		}
	}
	if len(r.Messages) > 1 {
		for _, m := range r.Messages {
			messages = append(messages, subTallyItem{[]pgHARun{pgDim(m.Text)}, m.Count})
		}
	}
	for _, n := range r.Nodes {
		runs := []pgHARun{pgDim("a node Substrate does not name")}
		if n.Node != "" {
			runs = []pgHARun{{Text: n.Node, Mono: true, Tip: "The actors whose newest snapshot is stored only on this node",
				Do: func() { a.subShowActors(map[string]string{"node": n.Node, "nodeHas": "localSnapshot"}) }}}
		}
		switch n.State {
		case substrate.NodeReady:
			runs = append(runs, pgFaint("  Ready"))
		case substrate.NodeNotReady:
			runs = append(runs, pgHARun{Text: "  not Ready", Shade: shadeBad})
		case substrate.NodeGone:
			runs = append(runs, pgHARun{Text: "  gone from the cluster", Shade: shadeBad})
		}
		if !n.Oldest.IsZero() {
			runs = append(runs, pgHARun{Text: "  waiting for at least " + subDuration(time.Since(n.Oldest)), Shade: shadeFaint, Tip: subLocalTime(n.Oldest)})
		}
		nodes = append(nodes, subTallyItem{runs, n.Count})
	}
	if len(groups)+len(messages)+len(nodes) == 0 {
		return
	}
	ui.Row(c).GapX(32).GapY(8).Wrap().MinWidth(0).AlignItems(ui.Start).Children(func() {
		a.subTallyList(c.Key("groups"), p, title, groups)
		a.subTallyList(c.Key("messages"), p, "Substrate’s messages", messages)
		a.subTallyList(c.Key("nodes"), p, "Nodes holding them", nodes)
	})
}

func (a *App) subTallyList(c *ui.Context, p *palette, title string, items []subTallyItem) {
	if len(items) == 0 {
		return
	}
	ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(min(320, max(240, a.substrate.width-120))).Children(func() {
		ui.Text(c, title).FontSize(12).TextColor(p.Text3)
		for i, it := range items {
			ui.Row(c.Key(i)).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { a.subSmall(c, p, it.runs...) })
				ui.Text(c, plural(it.count, "actor", "actors")).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
			})
		}
	})
}

// --- The state bar

// subCountableLimit is how many actors the bar draws as one mark each.
const subCountableLimit = 80

// subStateBar is the actors by state as one bar: a mark per actor while there
// are few enough to count, then segments in proportion. The legend carries the
// numbers, and each state opens the actors in it.
func (a *App) subStateBar(c *ui.Context, p *palette, counts *substrate.StateCounts, partial bool, pick func(state string)) {
	ui.Column(c).Gap(8).MinWidth(0).Shrink(0).Children(func() {
		if counts.Total == 0 {
			pgScreenText(c, cond(partial, "No actors observed in the part Radar could read.", "No actors."), p.Text3)
			return
		}
		subBar(c.Key("bar"), p, counts, partial, false)
		ui.Row(c.Key("legend")).GapX(20).GapY(4).Wrap().Children(func() {
			for _, s := range subActorStateOrder {
				n := counts.ByState[s]
				if n == 0 {
					continue
				}
				text := cond(partial, "≥", "") + subCount(n)
				b := ui.ButtonBase(c.Key(s)).Label(subActorStateLabel(s) + " " + text).Row().Gap(6).AlignItems(ui.Center)
				if pick != nil {
					b.Cursor(ui.CursorPointer)
				}
				b.Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(subActorStateFill(p, s))
					l := ui.Text(c, subActorStateLabel(s)).FontSize(14).TextColor(p.Text2)
					if pick != nil && b.Hovered() {
						l.TextColor(p.Text).Underline().UnderlineOffset(2)
					}
					ui.Text(c, text).FontSize(14).FontWeight(500).TextColor(p.Text)
				})
				if pick != nil && b.Clicked() {
					pick(s)
				}
			}
		})
	})
}

// subBarText is the bar in words.
func subBarText(counts *substrate.StateCounts, partial bool) string {
	var parts []string
	for _, s := range subActorStateOrder {
		if n := counts.ByState[s]; n > 0 {
			parts = append(parts, subActorStateLabel(s)+" "+subCount(n))
		}
	}
	return cond(partial, "At least ", "") + subCount(counts.Total) + " actors: " + strings.Join(parts, ", ")
}

func subBar(c *ui.Context, p *palette, counts *substrate.StateCounts, partial, compact bool) {
	marks := !compact && counts.Total <= subCountableLimit
	ui.Row(c).Height(cond[float32](compact, 6, 12)).Gap(cond[float32](marks, 2, 1)).Radius(4).Clip().AlignSelf(ui.Stretch).
		AlignItems(ui.Stretch).Tooltip(subBarText(counts, partial)).Children(func() {
		for _, s := range subActorStateOrder {
			n := counts.ByState[s]
			if n == 0 {
				continue
			}
			fill := subActorStateFill(p, s)
			if marks {
				for i := range n {
					ui.Box(c.Key(fmt.Sprint(s, i))).Grow(1).Basis(0).MinWidth(0).Radius(2).Background(fill)
				}
				continue
			}
			// A handful of actors among thousands keeps a visible sliver.
			ui.Box(c.Key(s)).Grow(float32(n) / float32(counts.Total)).Basis(0).MinWidth(3).Background(fill)
		}
	})
}

// subTone draws a value in its tone, as the web UI's facts do.
func subTone(p *palette, l health.Level) ui.Color {
	if l == health.LevelHealthy {
		return p.Text
	}
	return sandboxInk(p, l)
}
