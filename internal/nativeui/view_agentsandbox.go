package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
)

const sandboxWhatItIs = "Agent Sandbox gives each agent its own sandboxed Pod; claims take sandboxes from warm pools kept ready ahead of demand."

func (a *App) sandboxPage(c *ui.Context, _ *theme.Tokens) {
	a.pollSandbox(c)
	v := a.sandbox
	if v.tab != sandboxTabOverview {
		a.sbScreenPollLists(c)
	}
	p := a.pal()
	root := ui.Column(c).Fill()
	v.width = root.LayoutBounds().W
	was, stacked := v.wide(), v.stacked()
	root.Draw(func(_ *ui.Painter, r ui.Rect) {
		if was != (r.W >= sbScreenWideAt) || stacked != (r.W < sbScreenStackedAt) {
			c.Invalidate()
		}
	})
	root.Children(func() {
		if v.tab == sandboxTabOverview {
			a.sbScreenOverviewPage(c, p)
			return
		}
		a.sbScreenListPage(c, p)
	})
}

// sbScreenHead is a screen's title, with the workspace's name leading back to
// the Overview, and what the screen is narrowed to.
func (a *App) sbScreenHead(c *ui.Context, p *palette, sub, intro string, chips []pgScreenChip, right func()) {
	tab := a.sandbox.tab
	ui.Column(c.Key("head")).Padding(16, 16, 10, 16).Gap(6).Shrink(0).MinWidth(0).Children(func() {
		stacked := a.sandbox.stacked()
		row := ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0)
		if stacked {
			row.Wrap()
		}
		row.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(cond[float32](stacked, 230, 0)).Children(func() {
				ui.Icon(c, lucide.Boxes()).FontSize(14).TextColor(p.Text3).Shrink(0)
				crumb := ui.Text(c, "Agent Sandbox").FontSize(14).TextColor(p.Text3).SingleLine().Shrink(0)
				if tab != sandboxTabOverview {
					crumb.Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Agent Sandbox overview")
					if crumb.Hovered() {
						crumb.TextColor(p.Text).Underline().UnderlineOffset(2)
					}
					if crumb.Clicked() {
						a.sandboxTab(sandboxTabOverview)
					}
				}
				ui.Text(c, "/").FontSize(14).TextColor(p.Text3)
				ui.Text(c, sandboxTabs[tab]).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine()
			})
			if right != nil {
				right()
			}
		})
		if sub != "" {
			ui.Text(c.Key("sub"), sub).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		}
		if intro != "" {
			ui.Text(c.Key("intro"), intro).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		}
		if ns := a.selectedNamespaces(); len(ns) > 0 {
			chips = append([]pgScreenChip{{"Namespace: " + strings.Join(ns, ", "), func() { a.setNamespaces(nil) }}}, chips...)
		}
		sbScreenChips(c.Key("chips"), p, chips)
	})
}

func sbScreenChips(c *ui.Context, p *palette, chips []pgScreenChip) {
	if len(chips) == 0 {
		return
	}
	ui.Row(c).Gap(6).Wrap().Shrink(0).Children(func() {
		for _, ch := range chips {
			ui.Row(c.Key(ch.label)).Gap(4).Padding(2, 6, 2, 10).Radius(999).Background(p.Elevated).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, ch.label).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Shrink(1)
				b := ui.ButtonBase(c.Key("x")).Label("Remove " + ch.label).Padding(2).Radius(999).Shrink(0).Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(p.Text2) })
				if b.Clicked() {
					ch.clear()
				}
			})
		}
	})
}

// sbScreenEmpty is a whole screen with nothing to show.
func sbScreenEmpty(c *ui.Context, p *palette, title, detail string, action func()) {
	ui.Column(c.Key("nothing")).Grow(1).Center().Padding(24).Children(func() {
		ui.Column(c).MaxWidth(448).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, lucide.Boxes()).FontSize(36).TextColor(p.Text3.Alpha(0.5))
			ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text).MarginTop(8).TextAlign(ui.Center).Wrap()
			ui.Text(c, detail).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).Selectable()
			if action != nil {
				ui.Row(c).MarginTop(12).Children(action)
			}
		})
	})
}

func (a *App) sbScreenRetry(c *ui.Context, loading bool) {
	if a.settingsButton(c, cond(loading, "Retrying…", "Retry"), setSecondary, loading) {
		a.loadSandbox()
	}
}

func (a *App) sbScreenNotInstalled(c *ui.Context, p *palette) {
	sbScreenEmpty(c, p, "Agent Sandbox is not installed", "No agents.x-k8s.io resources are served in "+orDefault(a.context, "this cluster")+".", nil)
}

func sbScreenStale(c *ui.Context, p *palette, err error, ok bool, at time.Time) {
	if err != nil && ok {
		ui.Box(c.Key("stale-box")).Padding(0, 16, 10, 16).Shrink(0).Children(func() { pgScreenStale(c, p, err, ok, at) })
	}
}

// ---- Overview

func (a *App) sbScreenOverviewPage(c *ui.Context, p *palette) {
	ws := &a.sandbox.ws
	switch {
	case !ws.ok && !a.sandboxInstalled(), ws.ok && !ws.data.Installed:
		a.sbScreenNotInstalled(c, p)
		return
	case !ws.ok && ws.err == nil:
		pgScreenLoading(c, p, "Loading Agent Sandbox…")
		return
	case !ws.ok:
		sbScreenEmpty(c, p, "Agent Sandbox data unavailable", sentence(ws.err.Error()), func() { a.sbScreenRetry(c, ws.loading) })
		return
	}
	w := &ws.data
	sub := "All namespaces"
	if len(w.Namespaces) > 0 {
		sub = "Namespace: " + strings.Join(w.Namespaces, ", ")
	}
	objects := 0
	if n := w.Counts.Sandboxes; n != nil {
		objects += n.Total
	}
	if n := w.Counts.Claims; n != nil {
		objects += n.Total
	}
	if n := w.Counts.WarmPools; n != nil {
		objects += n.Total
	}
	a.sbScreenHead(c, p, sub, cond(objects == 0, sandboxWhatItIs, ""), nil, nil)
	sbScreenStale(c, p, ws.err, ws.ok, ws.at)
	now := time.Now()
	pgScreenBody(c.Key("overview"), func() {
		if text := sbScreenOverviewGaps(w); text != "" {
			pgScreenNotice(c.Key("coverage"), p, func() { ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable() })
		}
		rows, total := w.Attention, w.AttentionTotal
		down := slices.IndexFunc(rows, func(r agentsandbox.Attention) bool { return r.Rule == agentsandbox.RuleControllerNotRunning })
		if down >= 0 {
			a.sbScreenCallout(c.Key("controller"), p, rows[down])
			rows, total = slices.Delete(slices.Clone(rows), down, down+1), total-1
		}
		vlScreenCard(c.Key("attention"), p, "Needs attention", func() {
			if len(rows) == 0 {
				text := "Nothing in what Radar can read needs attention."
				switch {
				case down >= 0:
					text = "No other findings in the objects Radar read."
				case w.AttentionComplete:
					text = "Nothing needs attention."
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if w.AttentionComplete && down < 0 {
						sandboxDot(c, p, health.LevelHealthy)
					}
					ui.Text(c, text).FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0)
				})
			}
			a.sbScreenAttentionList(c, p, rows, now)
			if total > len(rows) {
				ui.Text(c.Key("capped"), fmt.Sprintf("Showing %d of %d findings.", len(rows), total)).FontSize(12).TextColor(p.Text3).Wrap()
			}
		})
		vlScreenCard(c.Key("glance"), p, "At a glance", func() {
			for i, f := range sandboxFacts(w, now) {
				a.sbScreenFact(c.Key(i), p, w, f)
			}
		})
	})
}

func sbScreenOverviewGaps(w *sandboxWorkspace) string {
	text := ""
	if w.ForcedNamespace != "" {
		text = "Radar is limited to namespace " + w.ForcedNamespace + ". "
	}
	if gaps := sandboxCoverageGaps(w); len(gaps) > 0 {
		text += "Radar couldn’t read all of Agent Sandbox here: " + strings.Join(gaps, "; ") +
			". What it couldn’t read shows as unknown, and the counts that rest on it as lower bounds."
	}
	return strings.TrimSpace(text)
}

func (a *App) sbScreenFact(c *ui.Context, p *palette, w *sandboxWorkspace, f sandboxFact) {
	ui.Row(c).Gap(16).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Text(c, f.label).FontSize(14).TextColor(p.Text3).Width(cond[float32](a.sandbox.wide(), 152, 104)).Shrink(0)
		sandboxDot(c, p, f.level).MarginTop(6)
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, f.value).FontSize(14).TextColor(sandboxInk(p, f.level)).Wrap().MinWidth(0).Selectable()
				if f.link != "" && vlScreenLink(c, p, f.link+" →", 12).Clicked() {
					if tab := slices.Index(sandboxTabs, f.link); tab > 0 {
						a.sandboxTab(tab)
					} else {
						a.openRef("Deployment", "apps", w.Controller.Namespace, w.Controller.Name)
					}
				}
			})
			ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				smallLines(c, f.source, p.Text3).Selectable()
				if f.label != "Sandboxes" || w.Expired.RecentTotal == 0 {
					return
				}
				tip := "Expired in the last 7 days. Sandboxes with shutdownPolicy Retain stay until deleted; Delete removes them on expiry."
				if w.Expired.LowerBound {
					tip += " Some namespaces weren’t read, so there may be more."
				}
				smallLines(c, bounded(w.Expired.LowerBound, w.Expired.RecentTotal)+" sandboxes and claims expired in the last 7 days", p.Text3).Tooltip(tip)
				if vlScreenLink(c, p, "Recently expired sandboxes →", 12).Clicked() {
					a.sbScreenShow(sandboxTabSandboxes, sbScreenFilter{state: sbScreenRecentlyExpired})
				}
				if vlScreenLink(c, p, "Recently expired claims →", 12).Clicked() {
					a.sbScreenShow(sandboxTabClaims, sbScreenFilter{segment: slices.Index(sbScreenSegments[sandboxTabClaims], "Expired"), state: sbScreenRecentlyExpired})
				}
			})
		})
	})
}

func sbScreenTo(r agentsandbox.Ref) pgHARun { return pgTo(r.Kind, r.Group, r.Namespace, r.Name, "") }

// sbScreenRefs is a lead and the objects it speaks of: "Not ready: a, b and c."
func sbScreenRefs(lead string, refs []agentsandbox.Ref, rest int) pgHALine {
	runs := []pgHARun{pgDim(lead + " ")}
	for i, r := range refs {
		if i > 0 {
			runs = append(runs, pgDim(cond(i == len(refs)-1 && rest == 0, " and ", ", ")))
		}
		runs = append(runs, sbScreenTo(r))
	}
	return pgHALine{Small: true, Runs: append(runs, pgDim(cond(rest > 0, fmt.Sprintf(" and %d more.", rest), ".")))}
}

// sbScreenCallout is the stopped controller, before everything that waits on
// it.
func (a *App) sbScreenCallout(c *ui.Context, p *palette, r agentsandbox.Attention) {
	ink := sandboxInk(p, sandboxSeverityLevel(r.Severity))
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Shrink(0).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, r.Title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0).Selectable()
			if d := sandboxCalloutDetail(r); d != "" {
				smallLines(c.Key("detail"), d, p.Text2).Selectable()
			}
			if rel := r.Related; rel != nil && len(rel.Refs) > 0 {
				shown := rel.Refs[:min(3, len(rel.Refs))]
				a.pgHADrawLine(c.Key("related"), p, sbScreenRefs(rel.Lead, shown, len(rel.Refs)-len(shown)))
			}
			if r.NextStep != "" {
				ui.RichText(c.Key("next"), ui.Span{Text: "Next step: ", Weight: 500}, ui.Span{Text: r.NextStep}).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			}
			if r.Issue {
				ui.Row(c.Key("issue")).Children(func() { a.sbScreenIssueLink(c, p, r) })
			}
		})
	})
}

func (a *App) sbScreenIssueLink(c *ui.Context, p *palette, r agentsandbox.Attention) {
	if vlScreenLink(c.Key("issue"), p, "See in Issues →", 12).Clicked() {
		a.openIssue(issueSubjectKey(r.Subject.Kind, r.Subject.Group, r.Subject.Namespace, r.Subject.Name))
	}
}

func (a *App) sbScreenAttentionList(c *ui.Context, p *palette, rows []agentsandbox.Attention, now time.Time) {
	v := a.sandbox
	shown := rows
	if len(rows) > sandboxAttentionShown && !v.showAll {
		shown = rows[:sandboxAttentionShown]
	}
	for i, r := range shown {
		ui.Column(c.Key(r.ID)).Gap(3).MinWidth(0).PaddingTop(cond[float32](i > 0, 10, 0)).
			BorderWidth(cond[float32](i > 0, 1, 0), 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() { a.sbScreenAttentionRow(c, p, r, now) })
	}
	if len(rows) <= sandboxAttentionShown {
		return
	}
	label := "Show fewer"
	if !v.showAll {
		label = fmt.Sprintf("Show %d more%s", len(rows)-sandboxAttentionShown, sandboxFoldedSummary(rows[sandboxAttentionShown:]))
	}
	if sbScreenFold(c.Key("more"), p, label, v.showAll, p.AccentText) {
		v.showAll = !v.showAll
	}
}

func sbScreenFold(c *ui.Context, p *palette, label string, open bool, ink ui.Color) bool {
	b := ui.ButtonBase(c).Label(label).Row().Gap(4).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
	b.Children(func() {
		ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3)
		t := ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(ink)
		if b.Hovered() {
			t.Underline().UnderlineOffset(2)
		}
	})
	return b.Clicked()
}

// sbScreenAttentionRow is what is wrong and with what, then the one line that
// explains it or says what to do; the rest folds under Details.
func (a *App) sbScreenAttentionRow(c *ui.Context, p *palette, r agentsandbox.Attention, now time.Time) {
	v := a.sandbox
	level := sandboxSeverityLevel(r.Severity)
	ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Children(func() {
			sandboxDot(c, p, level)
			ui.Text(c, r.Title).FontSize(14).FontWeight(500).TextColor(sandboxInk(p, level)).Wrap().MinWidth(0)
		})
		if age, tip := sandboxAge(r, now); age != "" {
			small(c, age, p.Text3).Tooltip(tip)
		}
	})

	var related []agentsandbox.Ref
	if r.Related != nil {
		related = r.Related.Refs
	}
	isPod := func(x agentsandbox.Ref) bool { return x.Kind == "Pod" && x.Group == "" }
	podAt := slices.IndexFunc(related, isPod)
	var pod, owned *agentsandbox.Ref
	switch {
	case podAt < 0:
	case r.Rule == agentsandbox.RuleSuspensionBlocked:
		pod = &related[podAt]
	case r.Subject.Kind == "Sandbox":
		owned = a.sbScreenOwnedPod(r.Subject.Namespace, r.Subject.Name)
		pod = owned
	}
	ui.Row(c).GapX(12).GapY(3).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		line := func(key string, runs ...pgHARun) { a.pgHADrawLine(c.Key(key), p, pgHALine{Small: true, Runs: runs}) }
		line("subject", pgFaint(r.Subject.Kind+" "), sbScreenTo(r.Subject))
		if pod != nil {
			line("pod", pgFaint(cond(owned == nil, "Conflicting Pod ", "Pod ")), sbScreenTo(*pod))
		}
		if owned != nil && r.Rule == agentsandbox.RuleFailed && (r.Reason == "PodFailed" || r.Reason == "CrashLoopBackOff") {
			if caps := a.capsFor(owned.Namespace); caps != nil && caps.Logs && vlScreenLink(c.Key("logs"), p, "Pod logs →", 12).Clicked() {
				a.pgScreenOpenPage("Pod", "", owned.Namespace, owned.Name, tabLogs)
			}
		}
		if impact := sandboxImpact(r); len(impact) > 0 {
			line("impact", impact...)
		}
		if len(sandboxNotReadyMembers(&r)) > 0 {
			if vlScreenLink(c.Key("members"), p, "Show all members that aren’t ready →", 12).Clicked() {
				a.sbScreenShow(sandboxTabSandboxes, sbScreenFilter{pool: r.Subject.Namespace + "/" + r.Subject.Name, state: sbScreenNotReady})
			}
		} else if r.Issue {
			a.sbScreenIssueLink(c, p, r)
		}
	})
	if r.Caveat != "" {
		smallLines(c.Key("caveat"), r.Caveat, p.Text2).Selectable()
	}
	detail, next := sandboxAttentionDetail(r), sandboxNextStep(r)
	smallLines(c.Key("evidence"), orDefault(detail, next), p.Text).Selectable()

	others := slices.ContainsFunc(related, func(x agentsandbox.Ref) bool { return x.Kind != "Pod" })
	relations := sandboxRelations(r)
	if detail == "" && r.Command == "" && !others && len(relations) == 0 && r.RawDetail == "" {
		return
	}
	open := v.open["details:"+r.ID]
	if sbScreenFold(c.Key("details"), p, "Details", open, p.Text3) {
		v.open["details:"+r.ID] = !open
	}
	if !open {
		return
	}
	ui.Column(c.Key("more")).Gap(6).PaddingLeft(16).MinWidth(0).Children(func() {
		if detail != "" {
			smallLines(c.Key("next"), "Next step: "+next, p.Text2).Selectable()
		}
		if r.Command != "" {
			ui.Row(c.Key("command")).Gap(4).Padding(2, 4, 2, 8).Radius(6).Border(1, p.Border).Background(p.Elevated).AlignItems(ui.Center).AlignSelf(ui.Start).MinWidth(0).MaxWidthPercent(100).Children(func() {
				ui.Text(c, r.Command).Font(fontMono).FontSize(11.5).TextColor(p.Text).Wrap().MinWidth(0).Shrink(1).Selectable()
				setCopy(c.Key("copy"), r.Command, "Copy command")
			})
		}
		if others {
			a.pgHADrawLine(c.Key("related"), p, sbScreenRefs(r.Related.Lead, related, 0))
		}
		if len(relations) > 0 {
			var runs []pgHARun
			for i, x := range relations {
				runs = append(runs, pgDim(cond(i > 0, " · ", "")+sandboxRelationLabel(x)+" "))
				switch x.Presence {
				case agentsandbox.Present:
					runs = append(runs, sbScreenTo(x.Ref))
				case agentsandbox.Absent:
					runs = append(runs, pgMono(x.Ref.Name), pgHARun{Text: " not found", Shade: shadeBad})
				default:
					runs = append(runs, pgMono(x.Ref.Name), pgFaint(" not read"))
				}
			}
			a.pgHADrawLine(c.Key("relations"), p, pgHALine{Small: true, Runs: runs})
		}
		if r.RawDetail != "" {
			ui.Column(c.Key("raw")).Gap(2).MinWidth(0).Children(func() {
				small(c, orDefault(r.RawDetailLabel, "Source’s message"), p.Text3)
				ui.Text(c, r.RawDetail).Font(fontMono).FontSize(11.5).TextColor(p.Text2).Wrap().MinWidth(0).
					PaddingLeft(8).BorderWidth(0, 0, 0, 2).BorderColor(p.Border).Selectable()
			})
		}
	})
}
