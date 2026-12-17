package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// subActorOverview is the actor in one look: what is wrong and what to do
// about it, then how it would come back, where it runs, what it last said and
// what it may reach. The page frames its parts as cards; the drawer does not.
func (a *App) subActorOverview(c *ui.Context, p *palette, o *subActorOpen, d *subActorDetail, framed bool, actions func(*ui.Context), open func(tab string) func()) {
	a.subActorPollLogs(c, o, &o.preview, "preview", &d.Actor, "", "", subActorPreview)
	logs, now := subActorNow(&o.preview.pgScreenRead), time.Now()
	problem := subActorProblemOf(d, logs, now)
	if problem != nil {
		a.subActorCallout(c.Key("problem"), p, o, d, problem, now)
	}
	if actions != nil {
		actions(c.Key("actions"))
	}
	actor, row := &d.Actor, &d.Row

	recovery := pgHARow{Label: "Recovery", Draw: func(c *ui.Context) {
		v := subActorValue{level: health.LevelNeutral, text: subActorResumes(row), source: pgNote("Current template · " + subResumeSentence(row)), more: "Snapshots", openMore: open("snapshots")}
		if actor.Kagent != nil {
			v.text, v.source = cond(actor.Kagent.Sandbox, "Looks like a kagent sandbox", "Looks like a kagent session"), pgNote("Inferred from the actor name")
		}
		if row.Resume.With == substrate.ResumeUnknown {
			v.level = health.LevelUnknown
		}
		a.subActorValue(c.Key("value"), p, v)
		a.subActorSteps(c.Key("steps"), p, o, d, logs, problem)
	}}
	recent := pgHARow{Label: "Recent logs", Draw: func(c *ui.Context) {
		r := &o.preview
		v := subActorValue{level: health.LevelNeutral, text: subActorLogSummary(logs, r.loading || r.err == nil, r.err), source: pgNote("Actor-filtered records from Kubernetes worker Pods"), more: "Logs", openMore: open("logs")}
		missing := logs != nil && !logs.available()
		if missing {
			v.source = pgNote(subActorLogGap(logs, actor.State))
		}
		if logs == nil || missing || r.err != nil {
			v.level = health.LevelUnknown
		}
		a.subActorValue(c.Key("value"), p, v)
		if logs != nil && len(logs.Lines) > 0 {
			subActorFold(c.Key("lines"), p, o, "lines", "Recent lines", "", func() { a.subActorLogBody(c, p, o, d, r, true, false) })
		}
	}}
	outbound := pgHARow{Label: "Outbound policy", Draw: func(c *ui.Context) {
		text, level := subActorEgressText(d)
		v := subActorValue{level: level, text: text, source: pgNote("Actor egress policy from Substrate"), more: "Egress", openMore: open("egress")}
		if d.subActorDeniesAll() {
			v.text, v.source = "Default deny", pgNote(text)
		}
		a.subActorValue(c, p, v)
	}}
	a.pgHABlocks(c.Key("facts"), p, framed, []pgHABlock{
		{Title: "At a glance", Rows: []pgHARow{recovery, {Label: "Placement", Draw: func(c *ui.Context) { a.subActorPlacement(c, p, d) }}, recent, outbound}},
		{Title: "About", Rows: a.subActorAbout(d, now)},
	})
}

func (a *App) subActorCallout(c *ui.Context, p *palette, o *subActorOpen, d *subActorDetail, x *subActorProblem, now time.Time) {
	ink := sandboxInk(p, x.level)
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Shrink(0).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, x.title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0).Selectable()
			if x.detail != "" {
				pgHASmall(c.Key("detail"), x.detail, p.Text2).Selectable()
			}
			if x.next != "" {
				ui.RichText(c.Key("next"), ui.Span{Text: "Next step: ", Weight: 500}, ui.Span{Text: x.next}).FontSize(12).LineHeight(1.45).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			}
			if x.raw != "" {
				subActorFold(c.Key("raw"), p, o, "raw:"+x.id, "Details", "", func() { pgHASmall(c, x.raw, p.Text2).Selectable() })
			}
			ui.Row(c.Key("meta")).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				small(c.Key("origin"), x.origin, p.Text3)
				if t := d.Template; d.Actor.State == substrate.StateCrashed && t != nil && t.Actors != nil && t.Actors.ByState[substrate.StateCrashed] > 1 {
					label := fmt.Sprintf("%s%d reported crashed on this template →", cond(subCoverageInPart(&d.Coverage.Actors), "≥", ""), t.Actors.ByState[substrate.StateCrashed])
					if vlScreenLink(c.Key("crashed"), p, label, 12).Clicked() {
						a.subShowActors(map[string]string{"state": substrate.StateCrashed, "template": subTemplateFilter(d.Actor.Template)})
					}
				}
			})
			if n := len(x.more); n > 0 {
				subActorFold(c.Key("more"), p, o, "more", fmt.Sprintf("+%d more", n), "", func() {
					for i := range x.more {
						title, _ := subActorAttentionText(&x.more[i], d, now)
						pgHASmall(c.Key(i), title, p.Text2).Selectable()
					}
				})
			}
		})
	})
}

// subActorSteps is how to bring the actor back, for a reader who will: what a
// revert leaves and drops, then the commands. kagent's actors get none.
func (a *App) subActorSteps(c *ui.Context, p *palette, o *subActorOpen, d *subActorDetail, logs *subActorLogs, problem *subActorProblem) {
	if d.Actor.Kagent != nil {
		return
	}
	command, then := "", ""
	var kill *subActorKill
	if logs != nil {
		kill = logs.MemoryKill
	}
	plan := (*subActorPlan)(nil)
	if d.Actor.State == substrate.StateCrashed {
		plan = subActorCrashPlan(d, kill)
	}
	switch {
	case plan != nil:
		command, then = plan.command, plan.then
	case d.Row.WorkerImpact != nil:
		command = d.Row.WorkerImpact.Command
	case problem != nil:
		for i := range d.Attention {
			if r := &d.Attention[i]; r.ID == problem.id {
				command, then = r.Command, r.ThenCommand
			}
		}
	}
	revert := d.Recovery
	if subActorRow(d, substrate.RuleGoldenFailed) != nil {
		revert = nil
	}
	if command == "" && revert == nil {
		return
	}
	ui.Box(c).MarginTop(4).MinWidth(0).Children(func() {
		subActorFold(c, p, o, "steps", "Recovery steps", "", func() {
			a.pgHADrawLine(c.Key("target"), p, pgHALine{Small: true, Runs: []pgHARun{pgDim("Target actor "), {Text: subRefText(o.ref), Shade: shadeDim, Mono: true}, pgDim(".")}})
			if revert != nil {
				pgHASmall(c.Key("revert"), subActorRecovery(revert, d.Row.NewestSnapshot), p.Text2).Selectable()
				for i := range revert.Discarded {
					if x := &revert.Discarded[i]; x.Why == substrate.DiscardUploadPending {
						pgHASmall(c.Key("pending"), fmt.Sprintf("To keep generation %d, wait for its upload to finish before reverting.", x.Generation), p.Text2).Selectable()
						break
					}
				}
				for i := range revert.Discarded {
					x := &revert.Discarded[i]
					holds := cond(x.Fidelity != "", " ("+subFidelityLabel(x.Fidelity)+")", "")
					pgHASmall(c.Key(i), fmt.Sprintf("•  A revert drops generation %d%s: %s.", x.Generation, holds, orDefault(subDiscardWhy[x.Why], x.Why)), p.Text2).Selectable()
				}
			}
			if command != "" {
				a.subCommand(c, theme.TokensOf(c), "command", command)
				if then != "" {
					a.subCommand(c, theme.TokensOf(c), "then", then)
				}
			}
		})
	})
}

func (a *App) subActorPlacement(c *ui.Context, p *palette, d *subActorDetail) {
	as, worker := d.Actor.Assignment, d.Worker
	v := subActorValue{level: health.LevelNeutral, text: cond(d.Actor.State == substrate.StateCrashed, "Unassigned while crashed", "Unassigned")}
	if as == nil {
		v.source = pgLine(pgFaint("No worker assignment in Substrate"))
		if d.Row.Node != "" {
			v.source.Runs = append(v.source.Runs, pgFaint(" · Last known node "), a.subActorNode(d.Row.Node))
		}
	} else {
		link := a.subActorTo(substrate.Subject{Kind: substrate.SubjectPod, Namespace: as.Namespace, Name: as.Pod}, as.Pod)
		v.link, v.level = &link, health.LevelUnknown
		text := "Substrate assignment · namespace " + as.Namespace + " · "
		if worker != nil {
			text += "worker " + worker.State
		} else {
			text += "worker state unknown"
			cov := &d.Coverage.Workers
			why := subCoverageReason(cov, "workers")
			if cov.State == "denied" {
				why = orDefault(cov.Message, "Substrate denied permission to read this worker")
			}
			if why != "" {
				text += " · " + why
			}
		}
		v.source = pgLine(pgFaint(text))
		if as.Pool != "" {
			v.source.Runs = append(v.source.Runs, pgFaint(" · Pool "), a.subActorTo(substrate.Subject{Kind: substrate.SubjectWorkerPool, Namespace: as.Namespace, Name: as.Pool}, as.Pool))
		}
		if d.Row.Node != "" {
			v.source.Runs = append(v.source.Runs, pgFaint(" · Node "), a.subActorNode(d.Row.Node))
		}
	}
	switch impact := d.Row.WorkerImpact; {
	case impact != nil:
		v.level = subWorkerImpactLevel(impact.Kind)
	case worker != nil && worker.State == substrate.WorkerActive:
		v.level = health.LevelHealthy
	}
	a.subActorValue(c, p, v)
}

func (a *App) subActorAbout(d *subActorDetail, now time.Time) []pgHARow {
	actor, t := &d.Actor, d.Template
	var rows []pgHARow
	if actor.Kagent != nil {
		rows = append(rows, a.subActorKagent(d))
	}
	template := pgRow("Template", pgLine(a.subActorTemplate(actor.Template)))
	if t != nil {
		cpu, memory := "CPU unreported", "memory unreported"
		if t.CPUMillicores != 0 {
			cpu = subCPU(t.CPUMillicores) + " CPU"
		}
		if t.MemoryBytes != 0 {
			memory = subBytes(t.MemoryBytes)
		}
		template.Lines = append(template.Lines, pgNote(cpu+" · "+memory+" per actor"))
	}
	class := ""
	if as := actor.Assignment; as != nil {
		class = as.SandboxClass
	}
	if s := d.Row.NewestSnapshot; class == "" && s != nil {
		class = s.SandboxClass
	}
	seed := pgLine(pgTxt("Template"))
	if actor.SourceTag != nil {
		seed = pgLine(pgMono(subRefText(*actor.SourceTag)))
	}
	created := pgLine(pgFaint("Unknown"))
	if at := actor.CreateTime; !at.IsZero() {
		created = pgLine(pgHARun{Text: subRelativeTime(at, now), Tip: subLocalTime(at)})
	}
	return append(rows, template, pgRow("Sandbox class", pgOr(class, "Unknown")), pgRow("Seeded from", seed), pgRow("Created", created))
}

func (a *App) subActorKagent(d *subActorDetail) pgHARow {
	session, k := d.Actor.Kagent, d.Row.Kagent
	id := subShortSession(session.SessionID)
	tip := "kagent session " + session.SessionID
	out := pgRow("kagent", pgLine(pgHARun{Text: "session ", Tip: tip}, pgHARun{Text: id, Mono: true, Tip: tip}))
	small := func(s string) pgHALine { l := pgLine(pgDim(s)); l.Small = true; return l }
	switch {
	case k == nil:
	case k.Kind == substrate.KagentAgentSession && k.Agent != nil:
		l := pgLine(pgTxt("Agent "), a.subActorTo(substrate.Subject{Kind: subSubjectAgent, Namespace: k.Agent.Namespace, Name: k.Agent.Name}, k.Agent.Key()))
		switch {
		case k.EarlierRevision:
			l.Runs = append(l.Runs, pgDim(" · on an earlier revision ("+k.Revision+") than the one new sessions start on"))
		case !k.NewSessions && k.Desired:
			l.Runs = append(l.Runs, pgDim(" · on its desired revision"))
		}
		out.Lines = append(out.Lines, l)
	case k.Kind == substrate.KagentSandbox:
		out.Lines = append(out.Lines, small("A kagent sandbox, from a SandboxTemplate: a standalone environment, not an Agent’s chat."))
	default:
		out.Lines = append(out.Lines, small(subKagentUnattributed(k.KagentAttribution, d.Actor.Atespace, d.Coverage.KagentAgents)))
	}
	if !session.Sandbox && (k == nil || k.Kind != substrate.KagentSandbox) {
		out.Lines = append(out.Lines, pgNote(strings.TrimSpace(subKagentOutcome)))
	}
	return out
}
