package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// issuesPage is the web UI's Issues pane (web/src/components/issues).
func (a *App) issuesPage(c *ui.Context, tk *theme.Tokens) {
	v := a.issues
	p := a.pal()
	ui.Scroll(c.Key("issues-scroll")).TrackScroll(&v.scroll).Fill().Children(func() {
		ui.Column(c).Padding(16).Gap(16).Children(func() {
			pageHeader(c, tk, "Issues", "Live cluster problems, with critical issues first.", false, func() {
				a.issuesHeaderRight(c, v)
			})
			a.sharedInstallAILine(c, p)
			if !v.loaded {
				if v.err != nil {
					ui.Box(c).Height(200).Center().Children(func() {
						ui.Text(c, "Failed to load issues").TextColor(p.Text2)
					})
					return
				}
				ui.Column(c).Height(200).Center().Gap(8).Children(func() {
					feedback.Spin(c, feedback.SpinProps{}, nil)
					ui.Text(c, "Loading issues…").FontSize(14).TextColor(p.Text2)
				})
				return
			}
			d := v.data
			if v.err != nil {
				a.issuesNotice(c, "Issue refresh failed. Showing the last successful result.")
			}
			if impact := visibilityImpact(d.Visibility); impact != "" {
				a.issuesNotice(c, "Limited visibility — "+impact+" Results may be incomplete.")
			}
			lines := uncheckedLines(d.UncheckedSources)
			if len(d.Issues) > 0 && len(lines) > 0 {
				a.issuesNotice(c, strings.Join(lines, "\n"))
			}
			if d.TotalMatched > len(d.Issues) {
				ui.Text(c, fmt.Sprintf("Showing %d of %d issues (capped) — narrow by namespace to see the rest.", len(d.Issues), d.TotalMatched)).
					FontSize(12).TextColor(p.Text3)
			}
			shown := v.shown()
			switch {
			case len(d.Issues) > 0 && len(shown) == 0:
				ui.Column(c).PaddingY(48).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "No issues match the selected severity.").FontSize(14).TextColor(p.Text2)
					clear := ui.ButtonBase(c.Key("clear-sev")).Label("Clear filter").Cursor(ui.CursorPointer)
					clear.Children(func() { ui.Text(c, "Clear filter").FontSize(12).TextColor(p.AccentText) })
					if clear.Clicked() {
						v.severity = map[issuesapi.Severity]bool{}
					}
				})
			case len(d.Issues) == 0 && len(lines) > 0:
				a.issuesEmptyCard(c, false, "No issues found", strings.Join(lines, " "))
			case len(d.Issues) == 0:
				a.issuesEmptyCard(c, true, "No issues detected",
					"Radar's checks found nothing broken in the selected scope. They don't cover every failure, and Audit lists configuration that can still break things.")
			default:
				ui.Column(c).Gap(8).Children(func() {
					for _, is := range shown {
						a.issueRow(c.Key("issue:"+issueKey(is)), tk, v, is)
					}
				})
			}
		})
	})
}

func (a *App) issuesHeaderRight(c *ui.Context, v *issuesView) {
	p := a.pal()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(cond(v.err == nil, p.Success, p.Warning))
			label := "Auto-updating"
			if !v.at.IsZero() {
				label += " · updated " + updatedAgo(v.at)
			}
			ui.Text(c, label).FontSize(12).TextColor(p.Text2)
			if v.loading {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			} else if a.iconButton(c.Key("issues-refresh"), lucide.RefreshCw(), "Refresh", p.Text3) {
				a.loadIssues()
			}
		})
		total := len(v.data.Issues)
		if total == 0 {
			return
		}
		summaryTile(c.Key("tile-all"), p, fmt.Sprint(total), cond(total == 1, "issue", "issues"), p.Text, false)
		for _, s := range []issuesapi.Severity{issuesapi.SeverityCritical, issuesapi.SeverityWarning} {
			n := 0
			for _, is := range v.data.Issues {
				if is.Severity == s {
					n++
				}
			}
			if n == 0 && !v.severity[s] {
				continue
			}
			if summaryTile(c.Key("tile-"+string(s)), p, fmt.Sprint(n), severityLabel(s), severityColor(p, s), v.severity[s]) {
				if v.severity[s] {
					delete(v.severity, s)
				} else {
					v.severity[s] = true
				}
			}
		}
	})
}

// summaryTile is the web UI's SummaryTile: a figure over its label, which
// toggles a filter when it has a color.
func summaryTile(c *ui.Context, p *palette, value, label string, color ui.Color, active bool) bool {
	b := ui.ButtonBase(c).Label(value+" "+label).Column().Gap(2).Padding(8, 12).MinWidth(54).Radius(8).
		Border(1, cond(active, color, p.Border)).Background(cond(active, color.Alpha(0.12), p.Surface)).Cursor(ui.CursorPointer)
	b.Children(func() {
		ui.Text(c, value).FontSize(14).FontWeight(600).TextColor(color)
		ui.Text(c, label).FontSize(12).TextColor(p.Text2)
	})
	return b.Clicked()
}

func updatedAgo(t time.Time) string {
	if time.Since(t) < 10*time.Second {
		return "just now"
	}
	return ago(t)
}

func severityLabel(s issuesapi.Severity) string {
	if s == issuesapi.SeverityCritical {
		return "Critical"
	}
	return "Warning"
}

func severityColor(p *palette, s issuesapi.Severity) ui.Color {
	if s == issuesapi.SeverityCritical {
		return p.Error
	}
	return p.Warning
}

func visibilityImpact(v any) string {
	if m, ok := v.(map[string]any); ok {
		if s, ok := m["impact"].(string); ok {
			return s
		}
	}
	return ""
}

func (a *App) issuesNotice(c *ui.Context, text string) {
	p := a.pal()
	ui.Row(c).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0)
	})
}

func (a *App) issuesEmptyCard(c *ui.Context, healthy bool, title, body string) {
	p := a.pal()
	tone := cond(healthy, p.Success, p.Text2)
	ui.Column(c).Padding(32, 24).Gap(8).AlignItems(ui.Center).Radius(12).
		Border(1, cond(healthy, p.Success.Alpha(0.3), p.Border)).Background(cond(healthy, p.Success.Alpha(0.06), p.Surface)).Children(func() {
		ui.Icon(c, cond(healthy, lucide.CircleCheck(), lucide.Info())).FontSize(22).TextColor(tone)
		ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(tone)
		ui.Text(c, body).FontSize(12).TextColor(cond(healthy, p.Success.Alpha(0.85), p.Text2)).TextAlign(ui.Center).Wrap().MaxWidth(440)
	})
}

// issueRow is the web UI's IssueRow: a header that toggles, and under it the
// diagnosis, recent changes, context and the resources it touches.
func (a *App) issueRow(c *ui.Context, tk *theme.Tokens, v *issuesView, listIssue issuesapi.Issue) {
	p := a.pal()
	open := v.open == issueKey(listIssue)
	is := listIssue
	if open && v.corr != nil && v.corr.issue != nil {
		is = *v.corr.issue
	}
	sev := severityColor(p, is.Severity)
	ui.Row(c).Radius(12).AlignItems(ui.Stretch).Clip().Border(1, cond(open, p.BorderLight, p.Border)).Background(p.Surface).Children(func() {
		ui.Box(c).Width(3).Shrink(0).Background(sev).Opacity(cond[float32](open, 1, 0.7))
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			head := ui.ButtonBase(c.Key("head")).Label(issueTitle(is)).Row().Gap(12).Padding(12, 16, 12, 12).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			switch {
			case open:
				head.Background(sev.Alpha(0.08))
			case head.Hovered():
				head.Background(sev.Alpha(0.05))
			}
			head.Children(func() { a.issueHeader(c, is, open) })
			if head.Clicked() {
				a.toggleIssue(v, listIssue)
			}
			if !open && (is.ActionPrimary != "" || is.Hazard != "") {
				ui.Column(c).Gap(4).Padding(0, 16, 12, 18).Children(func() {
					if is.Cause != "" {
						ui.Text(c, is.Cause).FontSize(12).TextColor(p.Text).Wrap()
					}
					if is.Hazard != "" {
						ui.Text(c, is.Hazard).FontSize(12).TextColor(p.Warning).Wrap()
					}
					if is.ActionPrimary != "" {
						ui.Text(c, is.ActionPrimary).FontSize(12).TextColor(p.Text3).Wrap()
					}
				})
			}
			if open {
				ui.Column(c.Key("body")).Padding(16, 16, 16, 18).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
					a.issueBody(c, tk, v, is)
				})
			}
		})
	})
}

func (a *App) issueHeader(c *ui.Context, is issuesapi.Issue, open bool) {
	p := a.pal()
	sev := severityColor(p, is.Severity)
	headline, _ := issueMessageParts(is)
	ui.Icon(c, cond(is.Severity == issuesapi.SeverityCritical, lucide.CircleAlert(), lucide.TriangleAlert())).FontSize(18).TextColor(sev)
	ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, issueTitle(is)).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Shrink(0)
			ui.Text(c, issueGroupLabel(is.CategoryGroup)).FontSize(11).FontWeight(600).TextColor(p.Text).
				Padding(2, 8).Radius(6).Background(p.Elevated).Shrink(0)
			if !open && is.Reason != "" {
				line := is.Reason
				if headline != "" {
					line += " — " + headline
				}
				ui.Text(c, line).FontSize(12).TextColor(p.Text3).SingleLine().Grow(1).MinWidth(0)
			}
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			kindChip(c, p, is.Kind)
			name := is.Name
			if is.Namespace != "" {
				name = is.Namespace + " / " + name
			}
			ui.Text(c, name).FontSize(12).FontWeight(500).TextColor(p.Text2).SingleLine().MinWidth(0)
			if af := affectedSummary(is.Affected); af != "" {
				ui.Text(c, "·").FontSize(12).TextColor(p.Text3)
				ui.Text(c, af).FontSize(12).TextColor(p.Text3).Shrink(0)
			}
			if par := is.IncidentParent; par != nil {
				ui.Text(c, "·").FontSize(12).TextColor(p.Text3)
				ui.Text(c, "↳ "+incidentParentLabel(par.FactType, string(par.Confidence))+" "+par.Ref.Kind+" / "+par.Ref.Name).
					FontSize(12).TextColor(p.Text3).SingleLine().MinWidth(0)
			}
		})
	})
	ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		label := severityLabel(is.Severity)
		ui.Text(c, label).FontSize(12).FontWeight(600).Padding(2, 10).Radius(6).
			TextColor(cond(open, ui.RGB(0xFF, 0xFF, 0xFF), sev)).Background(cond(open, sev, sev.Alpha(0.15)))
		if !is.FirstSeen.IsZero() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Clock()).FontSize(12).TextColor(p.Text3)
				age := compactAge(is.FirstSeen)
				if is.OnsetCoverage != nil && is.OnsetCoverage.Unknown > 0 {
					age = "≥" + age
				}
				ui.Text(c, age).FontSize(12).TextColor(p.Text3)
			}).Tooltip(issueAgeTitle(is))
		}
		if a.ai.agents.Enabled {
			inv := ui.ButtonBase(c.Key("investigate")).Label("Investigate").Row().Gap(4).Padding(4, 8).Radius(6).
				AlignItems(ui.Center).Border(1, p.Border).Cursor(ui.CursorPointer)
			inv.Children(func() {
				ui.Icon(c, lucide.Sparkles()).FontSize(12).TextColor(p.AccentText)
				ui.Text(c, "Investigate").FontSize(12).FontWeight(500).TextColor(p.Text)
			})
			if inv.Clicked() {
				a.startInvestigation(aiStart{Kind: is.Kind, Group: is.Group, Namespace: is.Namespace, Name: is.Name, IssueID: is.ID})
			}
		}
		ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(16).TextColor(p.Text3)
	})
}

func kindChip(c *ui.Context, p *palette, kind string) {
	ui.Text(c, strings.ToUpper(kind)).Font(fontMono).FontSize(10).TextColor(p.Text2).
		Padding(1, 5).Radius(4).Background(p.Elevated).Shrink(0)
}

// compactAge is the web UI's formatCompactAge: "45s", "12m", "3h", "4d".
func compactAge(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d.Seconds()), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func issueAgeTitle(is issuesapi.Issue) string {
	var parts []string
	if !is.FirstSeen.IsZero() {
		parts = append(parts, "Active at least since "+is.FirstSeen.Local().Format("2006-01-02 15:04:05"))
	}
	if !is.ResourceCreatedAt.IsZero() {
		parts = append(parts, is.Kind+" created "+ago(is.ResourceCreatedAt))
	}
	if !is.LastSeen.IsZero() {
		parts = append(parts, "Last seen "+ago(is.LastSeen))
	}
	return strings.Join(parts, "\n")
}

// issueBody is the open row: What's wrong, Recent changes, Next step, the raw
// error, Context, and the subject with the resources folded into it.
func (a *App) issueBody(c *ui.Context, tk *theme.Tokens, v *issuesView, is issuesapi.Issue) {
	p := a.pal()
	var sections []func()
	if is.Hazard != "" {
		sections = append(sections, func() {
			ui.Row(c).Gap(8).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning)
				ui.Text(c, is.Hazard).FontSize(14).TextColor(p.Warning).Wrap().Grow(1).MinWidth(0)
			})
		})
	}
	headline, detail := issueMessageParts(is)
	sections = append(sections, func() {
		extra := ""
		if is.Cause != "" && is.Reason != "" {
			extra = "· " + is.Reason
		}
		issueSection(c, p, lucide.TriangleAlert(), "WHAT'S WRONG", extra, p.Warning, func() {
			if is.Cause != "" {
				ui.Text(c, is.Cause).FontSize(14).TextColor(p.Text).Wrap()
			} else {
				ui.Row(c).Wrap().Children(func() {
					ui.Text(c, is.Reason).FontSize(14).FontWeight(500).TextColor(p.Text)
					if headline != "" {
						ui.Text(c, " — "+headline).FontSize(14).TextColor(p.Text2).Wrap()
					}
				})
			}
			if meta := issueMeta(is); meta != "" {
				ui.Text(c, meta).FontSize(12).TextColor(p.Text3).Wrap()
			}
			if a.veleroIssueMessages(v, is) {
				a.veleroRunMessages(c.Key("messages"), p, a.detail, "issue")
			}
		})
	})
	if v.corr != nil && v.corr.key == v.open {
		sections = append(sections, func() { a.issueRecentChanges(c, v, is) })
	}
	if is.Action != "" || len(is.ActionSecondary) > 0 || (is.RemediationKind == "create-namespace" && is.RemediationTarget != "") {
		sections = append(sections, func() {
			issueSection(c, p, lucide.ArrowRight(), "NEXT STEP", "", p.Success, func() {
				if s := issueGuidance(is); s != "" {
					ui.Text(c, s).FontSize(14).TextColor(p.Text2).Wrap()
				}
				if len(is.ActionSecondary) > 0 {
					if is.ActionSecondaryTitle != "" {
						ui.Text(c, is.ActionSecondaryTitle).FontSize(12).FontWeight(500).TextColor(p.Text2)
					}
					for i, step := range is.ActionSecondary {
						bullet := "•"
						if is.Reason == "SharedResourceWarning" {
							bullet = fmt.Sprintf("%d.", i+1)
						}
						ui.Text(c, bullet+" "+step).FontSize(14).TextColor(p.Text2).Wrap()
					}
				}
				if is.RemediationKind == "create-namespace" && is.RemediationTarget != "" {
					ui.Text(c, "Suggested fix: create namespace "+is.RemediationTarget+" — apply it from the GitOps detail page.").FontSize(12).TextColor(p.Text3).Wrap()
				}
			})
		})
	}
	if cl := is.ConditionalCleanup; cl != nil {
		sections = append(sections, func() {
			issueSection(c, p, lucide.Eraser(), "CONDITIONAL CLEANUP", "", p.Text3, func() {
				ui.Text(c, cl.Condition).FontSize(14).TextColor(p.Text).Wrap()
				if cl.Caution != "" {
					ui.Text(c, cl.Caution).FontSize(12).TextColor(p.Text2).Wrap()
				}
				for _, r := range cl.Removals {
					ui.Text(c, "Finalizer "+r.Finalizer).FontSize(12).TextColor(p.Text3)
					terminalBlock(c, p, "kubectl · server dry run", r.Kubectl)
				}
			})
		})
	}
	shown := orDefault(is.Cause, strings.TrimSpace(headline+" "+detail))
	var raw []string
	if is.RawMessage != "" {
		raw = append(raw, is.RawMessage)
	} else if is.Cause != "" && is.MessageSource != "radar" && is.Message != "" {
		raw = append(raw, is.Message)
	}
	if detail != "" {
		raw = append(raw, detail)
	}
	raw = slices.Compact(slices.DeleteFunc(raw, func(s string) bool { return s == shown }))
	if len(raw) > 0 {
		sections = append(sections, func() {
			issueSection(c, p, lucide.Terminal(), "RAW ERROR", "", p.Text3, func() {
				terminalBlock(c, p, "", strings.Join(raw, "\n"))
			})
		})
	}
	if par := is.IncidentParent; par != nil {
		sections = append(sections, func() {
			label := strings.ToUpper(incidentParentLabel(par.FactType, string(par.Confidence)))
			extra := ""
			if par.Confidence != "" {
				extra = string(par.Confidence) + " confidence"
			}
			issueSection(c, p, nil, label, extra, p.Text3, func() {
				a.issueRefLine(c.Key("parent"), "", par.Ref, 0)
			})
		})
	}
	if ctx := is.DiagnosticContext; ctx != nil {
		var facts []issuesapi.DiagnosticFact
		for _, f := range ctx.Facts {
			if f.Message != "" || len(f.Refs) > 0 || len(f.RelatedIssues) > 0 {
				facts = append(facts, f)
			}
		}
		if len(facts) > 0 {
			sections = append(sections, func() {
				issueSection(c, p, lucide.Workflow(), "CONTEXT", diagnosticRoleLabel(string(ctx.Role)), p.Text3, func() {
					for i, f := range facts {
						a.issueFact(c.Key(fmt.Sprint("fact", i)), f)
					}
				})
			})
		}
	}
	sections = append(sections, func() { a.issueAffected(c, is) })

	ui.Column(c).Children(func() {
		for i, s := range sections {
			ui.Column(c.Key(fmt.Sprint("sec", i))).PaddingY(14).BorderWidth(cond(i == 0, float32(0), 1), 0, 0, 0).
				BorderColor(p.Border.Alpha(0.7)).Children(s)
		}
	})
}

// issueSection is the web UI's CardSection: an uppercase label with its icon,
// over the content.
func issueSection(c *ui.Context, p *palette, icon *ui.SVG, label, extra string, tone ui.Color, body func()) {
	ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(15).TextColor(tone).Shrink(0)
		}
		ui.Column(c).Gap(6).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(11).FontWeight(600).LetterSpacing(0.5).TextColor(cond(tone == p.Text3, p.Text2, tone))
				if extra != "" {
					ui.Text(c, extra).FontSize(11).TextColor(p.Text3)
				}
			})
			body()
		})
	})
}

func terminalBlock(c *ui.Context, p *palette, label, text string) {
	ui.Column(c).Gap(4).Padding(8, 10).Radius(6).Background(p.Base).Border(1, p.Border).Children(func() {
		if label != "" {
			ui.Text(c, label).FontSize(10).TextColor(p.Text3)
		}
		ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
	})
}

// issueGuidance is the next step without the hazard, which shows on its own.
func issueGuidance(is issuesapi.Issue) string {
	s := orDefault(is.ActionPrimary, is.Action)
	if is.Hazard != "" {
		s = strings.TrimSpace(strings.ReplaceAll(s, is.Hazard, ""))
	}
	return s
}

// issueMeta is the muted line under What's wrong: retries, restarts, onset,
// last seen and the change that preceded it.
func issueMeta(is issuesapi.Issue) string {
	var meta []string
	if is.Stuck {
		meta = append(meta, "Stuck")
	} else if is.OperationRetryCount > 0 {
		meta = append(meta, "Retrying")
	}
	if is.OperationRetryCount > 0 {
		meta = append(meta, fmt.Sprintf("retried %d×", is.OperationRetryCount))
	}
	var crash []string
	if is.RestartCount > 0 {
		crash = append(crash, plural(int(is.RestartCount), "restart", "restarts"))
	}
	if is.LastTerminatedReason != "" {
		crash = append(crash, "last exit: "+is.LastTerminatedReason)
	}
	if rl := is.RestartLoop; rl != nil {
		if rl.WorkloadPods > 1 {
			crash = append(crash, fmt.Sprintf("%d of %d pods looping", rl.LoopingPods, rl.WorkloadPods))
		}
		if rl.StartupProbeFailure != nil {
			crash = append(crash, "startup probe failures seen")
		}
		if rl.LivenessProbeFailure != nil {
			crash = append(crash, "liveness probe failures seen")
		}
		if rl.ReadinessProbeFailure != nil {
			crash = append(crash, "readiness probe failures seen")
		}
	}
	if len(crash) > 0 {
		meta = append(meta, strings.Join(crash, " · "))
	}
	partial := is.OnsetCoverage != nil && is.OnsetCoverage.Unknown > 0 && !is.FirstSeen.IsZero()
	switch {
	case partial:
		total := is.OnsetCoverage.Known + is.OnsetCoverage.Unknown
		meta = append(meta, fmt.Sprintf("some signals active at least %s; timing unknown for %d of %d signals", ago(is.FirstSeen), is.OnsetCoverage.Unknown, total))
	case !is.FirstSeen.IsZero():
		meta = append(meta, "active at least "+ago(is.FirstSeen))
	}
	if is.TimingSummary != "" {
		meta = append(meta, is.TimingSummary)
	}
	if is.OnsetUnknown && !partial {
		meta = append(meta, "exact onset unknown")
	}
	if !is.FirstSeen.IsZero() && !is.LastSeen.IsZero() {
		meta = append(meta, "last seen "+ago(is.LastSeen))
	}
	if ch := is.ChangeContext; ch != nil {
		parts := []string{"Changed"}
		if ch.When != "" {
			parts[0] = "Changed " + ch.When + " ago"
		}
		if ch.What != "" {
			parts = append(parts, strings.ReplaceAll(ch.What, "_", " "))
		}
		if ch.Evidence != "" {
			parts = append(parts, ch.Evidence)
		}
		meta = append(meta, strings.Join(parts, " · "))
	}
	return strings.Join(meta, " · ")
}

func (a *App) issueFact(c *ui.Context, f issuesapi.DiagnosticFact) {
	p := a.pal()
	ui.Column(c).Gap(6).Padding(8, 10).Radius(6).Border(1, p.Border.Alpha(0.7)).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, diagnosticFactLabel(f.Type)).FontSize(12).FontWeight(500).TextColor(p.Text2).Shrink(0)
			if f.Confidence != "" {
				ui.Text(c, string(f.Confidence)+" confidence").FontSize(10).TextColor(p.Text3).Padding(1, 6).Radius(4).Background(p.Elevated).Shrink(0)
			}
			if f.Message != "" {
				ui.Text(c, f.Message).FontSize(12).TextColor(p.Text3).Wrap().Grow(1).MinWidth(0)
			}
		})
		for i, r := range f.RelatedIssues {
			a.issueRefLine(c.Key(fmt.Sprint("rel", i)), "Related", r.Ref, r.Count)
		}
		for i, r := range f.Refs {
			a.issueRefLine(c.Key(fmt.Sprint("ref", i)), "", r, 0)
		}
	})
}

func (a *App) issueAffected(c *ui.Context, is issuesapi.Issue) {
	p := a.pal()
	ui.Column(c).Gap(12).Children(func() {
		a.issueRefLine(c.Key("subject"), "SUBJECT", issuesapi.Ref{Group: is.Group, Kind: is.Kind, Namespace: is.Namespace, Name: is.Name}, 0)
		if len(is.Members) == 0 {
			return
		}
		total := is.Count
		if total == 0 {
			total = len(is.Members)
		}
		issueSection(c, p, lucide.Layers(), "AFFECTED RESOURCES", fmt.Sprintf("· %d", total), p.Text3, func() {
			for i, m := range is.Members {
				a.issueRefLine(c.Key(fmt.Sprint("m", i)), "", m, 0)
			}
			if is.MembersTruncated {
				ui.Text(c, fmt.Sprintf("Showing %d of %d — open the subject to see the rest.", len(is.Members), total)).FontSize(12).TextColor(p.Text3)
			}
		})
	})
}

// issueRefLine is the web UI's ResourceLine: a link that opens the object.
func (a *App) issueRefLine(c *ui.Context, label string, r issuesapi.Ref, count int) {
	p := a.pal()
	ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingY(2).Children(func() {
		if label != "" {
			ui.Text(c, label).FontSize(11).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text2)
		}
		kindChip(c, p, r.Kind)
		name := r.Name
		if r.Namespace != "" {
			name = r.Namespace + " / " + name
		}
		link := ui.ButtonBase(c.Key("open")).Label(name).Cursor(ui.CursorPointer).MinWidth(0)
		link.Children(func() {
			ui.Text(c, name).FontSize(14).TextColor(p.AccentText).SingleLine()
		})
		if link.Clicked() {
			a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
		}
		if count > 1 {
			ui.Text(c, fmt.Sprintf("· %d", count)).FontSize(12).TextColor(p.Text3)
		}
	})
}

// issueRecentChanges is the web UI's IssueRecentChanges: what changed on the
// subject around when it started failing, from the per-resource read.
func (a *App) issueRecentChanges(c *ui.Context, v *issuesView, is issuesapi.Issue) {
	p := a.pal()
	cr := v.corr
	note := func(s string) { ui.Text(c, s).FontSize(12).TextColor(p.Text3).Wrap() }
	retry := func() {
		b := ui.ButtonBase(c.Key("retry")).Label("Retry").Cursor(ui.CursorPointer)
		b.Children(func() { ui.Text(c, "Retry").FontSize(12).TextColor(p.AccentText) })
		if b.Clicked() {
			if o := v.openIssue(); o != nil {
				a.correlateIssue(v, *o)
			}
		}
	}
	issueSection(c, p, lucide.History(), "RECENT CHANGES", "", p.Text3, func() {
		switch {
		case cr.issue == nil && cr.status == "" && cr.err == nil:
			note("Checking for recent changes…")
			return
		case cr.issue == nil && cr.err != nil:
			ui.Row(c).Gap(6).Children(func() { note("Couldn't read recent changes."); retry() })
			return
		case cr.status == "not_found":
			note("This issue changed since the list loaded.")
			return
		case cr.status == "user_forbidden":
			note("You don't have access to this Helm release's history, so Radar can't confirm nothing changed.")
			return
		case cr.status == "read_error":
			ui.Row(c).Gap(6).Children(func() { note("Couldn't read recent changes."); retry() })
			return
		}
		if cr.err != nil {
			note("Couldn't refresh. Showing the last changes Radar returned.")
		}
		changes := slices.Clone(is.CorrelatedChanges)
		slices.SortFunc(changes, func(x, y issuesapi.RecentChange) int { return strings.Compare(y.Timestamp, x.Timestamp) })
		mixed := is.OnsetCoverage != nil && is.OnsetCoverage.Known > 0 && is.OnsetCoverage.Unknown > 0
		if len(changes) > 0 {
			if is.FirstSeen.IsZero() || mixed {
				a.issueChangeList(c.Key("all"), "", changes)
			} else {
				anchor := is.FirstSeen.Add(30 * time.Second)
				var before, after []issuesapi.RecentChange
				for _, ch := range changes {
					if t, err := time.Parse(time.RFC3339, ch.Timestamp); err == nil && t.After(anchor) {
						after = append(after, ch)
					} else {
						before = append(before, ch)
					}
				}
				a.issueChangeList(c.Key("before"), "Before this was first seen failing", before)
				a.issueChangeList(c.Key("after"), "After this was first seen failing", after)
			}
		} else if nr := is.NoRecentChanges; nr != nil {
			note(fmt.Sprintf("No tracked changes to %s in the last %s.", noChangesScope(is), spanText(time.Duration(nr.WindowSeconds)*time.Second)))
		} else if is.Correlation != nil && is.Correlation.Unknown != nil {
			note("Radar can't confirm nothing changed.")
		}
		if is.CorrelatedChangesMoreNotShown {
			note("More changes from this time aren't shown.")
		}
		if is.CorrelatedChangesIncomplete {
			note("Radar couldn't read all the changes from this time, so some may be missing.")
		}
	})
}

func noChangesScope(is issuesapi.Issue) string {
	subject := "this " + is.Kind
	if is.Kind == "HelmRelease" && is.Group == "helm.sh" {
		subject = "this Helm release"
	}
	if is.NoRecentChanges != nil && is.NoRecentChanges.Scope == "admission_policy" {
		return "the policy that rejected " + subject
	}
	switch is.Kind {
	case "Deployment", "StatefulSet", "DaemonSet", "Rollout", "Pod":
		return subject + " or its ConfigMaps and Secrets"
	}
	return subject
}

func spanText(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	case d >= time.Hour:
		return "hour"
	}
	return fmt.Sprintf("%d minutes", max(int(d.Minutes()), 1))
}

func (a *App) issueChangeList(c *ui.Context, heading string, changes []issuesapi.RecentChange) {
	p := a.pal()
	ui.Column(c).Gap(4).Children(func() {
		if heading != "" {
			ui.Text(c, heading).FontSize(12).FontWeight(500).TextColor(p.Text2)
		}
		if len(changes) == 0 {
			ui.Text(c, "None").FontSize(12).TextColor(p.Text3)
			return
		}
		for i, ch := range changes {
			ui.Row(c.Key(fmt.Sprint("ch", i))).Gap(8).AlignItems(ui.Center).Children(func() {
				kind := ch.Kind
				if ch.Source == "helm" || (ch.Kind == "HelmRelease" && ch.APIVersion == "") {
					kind = "Helm release"
				}
				ui.Text(c, strings.ToUpper(kind)).Font(fontMono).FontSize(11).TextColor(p.Text3).Shrink(0)
				name := ch.Name
				if ch.Namespace != "" {
					name = ch.Namespace + " / " + name
				}
				ui.Text(c, name).FontSize(12).TextColor(p.Text).SingleLine().MinWidth(0)
				ui.Text(c, changeVerb(ch)).FontSize(12).TextColor(p.Text2).Shrink(0)
				if t, err := time.Parse(time.RFC3339, ch.Timestamp); err == nil {
					ui.Text(c, compactAge(t)+" ago").FontSize(12).TextColor(p.Text3).Shrink(0).Tooltip(t.Local().Format("2006-01-02 15:04:05"))
				}
				if ch.UpdatesInWindow > 1 {
					ui.Text(c, fmt.Sprintf("· %d updates", ch.UpdatesInWindow)).FontSize(12).TextColor(p.Text3).Shrink(0)
				}
			})
			if ch.Summary != "" {
				ui.Text(c, ch.Summary).FontSize(12).TextColor(p.Text3).Wrap().PaddingLeft(12)
			}
		}
	})
}

var (
	imageFieldPath   = regexp.MustCompile(`(\.image|\[image\])$`)
	workloadConfPath = regexp.MustCompile(`\.(env|envFrom)(\[|$)|\.(command|args)$|\.volumes(\[|$)`)
	configDataPath   = regexp.MustCompile(`^(data|binaryData|stringData)(\.|\s|$)`)
)

const restartedAtPath = "spec.template.metadata.annotations[kubectl.kubernetes.io/restartedAt]"

// changeVerb says what happened to a changed object, read from its change
// type and field paths (k8s-ui change-verb.ts).
func changeVerb(ch issuesapi.RecentChange) string {
	if ch.Source == "helm" || (ch.Kind == "HelmRelease" && ch.APIVersion == "") {
		switch ch.ChangeType {
		case "upgrade_rolled_back":
			return "Helm upgrade rolled back"
		case "upgrade_failed":
			return "Helm upgrade failed"
		case "release_failed":
			return "Helm release failed"
		case "rollback":
			return "Helm rolled back"
		case "pending":
			return "Helm operation stuck"
		case "helm_release_revision":
			for _, f := range ch.Fields {
				if f.Path == "helm.revision" {
					if n, ok := f.NewValue.(float64); ok && n == 1 {
						return "Helm installed"
					}
				}
			}
			return "Helm upgraded"
		}
		return "Changed"
	}
	switch ch.ChangeType {
	case "delete":
		return "Deleted"
	case "add":
		if strings.HasPrefix(ch.Summary, "recreated with changes") || strings.HasPrefix(ch.RankReason, "recreated") {
			return "Recreated"
		}
		return "Created"
	}
	if len(ch.Fields) == 0 {
		return "Changed"
	}
	configKind := ch.Kind == "ConfigMap" || ch.Kind == "Secret"
	all := func(f func(string) bool) bool {
		for _, fl := range ch.Fields {
			if !f(fl.Path) {
				return false
			}
		}
		return true
	}
	if !configKind {
		for _, fl := range ch.Fields {
			if imageFieldPath.MatchString(fl.Path) {
				return "Image changed"
			}
		}
	}
	if all(func(s string) bool {
		return (configKind && configDataPath.MatchString(s)) || workloadConfPath.MatchString(s)
	}) {
		return "Config changed"
	}
	if all(func(s string) bool { return s == "spec.replicas" }) {
		return "Scaled"
	}
	if !configKind && all(func(s string) bool { return s == restartedAtPath }) {
		return "Restarted"
	}
	return "Changed"
}
