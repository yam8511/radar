package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
)

var sandboxTabs = []string{sandboxTabOverview, sandboxTabWarmPools}

func (a *App) sandboxPage(c *ui.Context, tk *theme.Tokens) {
	v := a.sandbox
	ws := v.ws
	sub := "All namespaces"
	if ns := a.selectedNamespaces(); len(ns) > 0 {
		sub = "Namespace " + strings.Join(ns, ", ")
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Agent Sandbox", sub, ws.loading, nil)
		if ws.err != nil {
			feedback.Alert(c, "Could not read Agent Sandbox", feedback.AlertProps{Type: feedback.Error, Description: ws.err.Error(), Selectable: true})
		}
		if !ws.ok {
			if ws.err == nil {
				ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			}
			return
		}
		w := ws.data
		if !w.Installed {
			ui.Box(c).Grow(1).Center().Children(func() {
				display.Empty(c, display.EmptyProps{Icon: lucide.Boxes(), Title: "Agent Sandbox is not installed",
					Description: "No agents.x-k8s.io resources are served in " + orDefault(w.Context, "this cluster") + "."})
			})
			return
		}
		items := make([]nav.TabItem, len(sandboxTabs))
		sel := 0
		for i, t := range sandboxTabs {
			items[i] = nav.TabItem{Label: t}
			if t == v.tab {
				sel = i
			}
		}
		nav.Tabs(c.Key("sandbox-tab"), &sel, nav.TabsProps{Items: items}, nil)
		v.tab = sandboxTabs[sel]
		gaps := sandboxCoverageGaps(w)
		if len(gaps) > 0 || w.ForcedNamespace != "" {
			msg := ""
			if w.ForcedNamespace != "" {
				msg = "Radar is limited to namespace " + w.ForcedNamespace + ". "
			}
			if len(gaps) > 0 {
				msg += "Radar couldn’t read all of Agent Sandbox here: " + strings.Join(gaps, "; ") +
					". What it couldn’t read shows as unknown, and the counts that rest on it as lower bounds."
			}
			feedback.Alert(c, msg, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Selectable: true})
		}
		if v.tab == sandboxTabWarmPools {
			a.sandboxWarmPools(c, tk, w)
			return
		}
		a.sandboxOverview(c, tk, w)
	})
}

func (a *App) sandboxOverview(c *ui.Context, tk *theme.Tokens, w sandboxWorkspace) {
	v := a.sandbox
	now := time.Now()
	ui.Scroll(c.Key("sandbox-overview")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			title := "Needs attention"
			if w.AttentionTotal > 0 {
				title += " · " + fmt.Sprint(w.AttentionTotal)
			}
			card(c, tk, title, func() { a.sandboxAttention(c, tk, w, now) })
			card(c, tk, "At a glance", func() {
				for i, f := range sandboxFacts(w, now) {
					ui.Row(c.Key(fmt.Sprint("fact", i))).Gap(12).AlignItems(ui.Start).PaddingY(4).Children(func() {
						ui.Text(c, f.label).Width(140).Shrink(0).TextColor(tk.TextSecondary)
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(cnpgToneColor(tk, f.tone))
								ui.Text(c, f.value).Selectable()
							})
							ui.Text(c, f.source).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
							if f.label == "Sandboxes" || f.label == "Claims" {
								a.sandboxExpired(c, tk, w, f.label)
							}
						})
						switch {
						case f.kind != "":
							if action.Button(c.Key("list"), "Open "+map[string]string{"Sandbox": "Sandboxes", "SandboxClaim": "Claims", "SandboxWarmPool": "Warm pools"}[f.kind],
								action.ButtonProps{Size: theme.Small}).Clicked() {
								if f.kind == "SandboxWarmPool" {
									v.tab = sandboxTabWarmPools
								} else {
									a.showKindList(f.kind, f.group)
								}
							}
						case f.label == "Controller" && w.Controller.Ready != nil:
							if action.Button(c.Key("ctrl"), "Open Deployment", action.ButtonProps{Size: theme.Small}).Clicked() {
								a.openRef("Deployment", "apps", w.Controller.Namespace, w.Controller.Name)
							}
						}
					})
				}
			})
		})
	})
}

// sandboxExpired is the last seven days' expirations of one kind, beneath
// its line.
func (a *App) sandboxExpired(c *ui.Context, tk *theme.Tokens, w sandboxWorkspace, label string) {
	kind := map[string]string{"Sandboxes": "Sandbox", "Claims": "SandboxClaim"}[label]
	var rows []agentsandbox.ExpiredEntry
	for _, e := range w.Expired.Recent {
		if e.Ref.Kind == kind {
			rows = append(rows, e)
		}
	}
	if len(rows) == 0 {
		return
	}
	more := ""
	if len(rows) > 3 {
		more = fmt.Sprintf(" and %d more", len(rows)-3)
		rows = rows[:3]
	}
	parts := make([]string, len(rows))
	for i, e := range rows {
		parts[i] = e.Ref.Name + " " + ago(e.At)
	}
	ui.Text(c, "Expired in the last 7 days: "+strings.Join(parts, ", ")+more).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Selectable()
}

func (a *App) sandboxAttention(c *ui.Context, tk *theme.Tokens, w sandboxWorkspace, now time.Time) {
	v := a.sandbox
	rows := w.Attention
	if len(rows) == 0 {
		text := "Nothing in what Radar can read needs attention."
		if w.AttentionComplete {
			text = "Nothing needs attention."
		}
		ui.Text(c, text).TextColor(tk.TextSecondary)
		return
	}
	shown := rows
	if !v.showAll && len(rows) > sandboxAttentionShown {
		shown = rows[:sandboxAttentionShown]
	}
	for _, r := range shown {
		a.sandboxRow(c.Key(r.ID), tk, r, now)
	}
	if len(rows) > sandboxAttentionShown {
		label := "Show fewer"
		if !v.showAll {
			label = fmt.Sprintf("Show %d more%s", len(rows)-sandboxAttentionShown, sandboxFoldedSummary(rows[sandboxAttentionShown:]))
		}
		if ui.ButtonBase(c.Key("more")).Label(label).AlignSelf(ui.Start).Children(func() {
			ui.Text(c, label).TextColor(tk.Link)
		}).Clicked() {
			v.showAll = !v.showAll
		}
	}
	if w.AttentionTotal > len(rows) {
		ui.Text(c, fmt.Sprintf("Radar sends the first %d of %d rows.", len(rows), w.AttentionTotal)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
}

func (a *App) sandboxRef(c *ui.Context, tk *theme.Tokens, r agentsandbox.Ref) {
	if ui.ButtonBase(c.Key("ref:" + sandboxRefKey(r))).Label(r.Name).AlignSelf(ui.Start).Children(func() {
		ui.Text(c, r.Name).SingleLine().TextColor(tk.Link)
	}).Clicked() {
		a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	}
}

func (a *App) sandboxRow(c *ui.Context, tk *theme.Tokens, r agentsandbox.Attention, now time.Time) {
	ui.Row(c).Gap(10).AlignItems(ui.Start).Padding(10).Radius(tk.BorderRadiusLG).Background(tk.FillQuaternary).Children(func() {
		color := tk.Warning
		switch r.Severity {
		case agentsandbox.SeverityCritical:
			color = tk.Error
		case agentsandbox.SeverityAlert:
			color = tk.Orange
		}
		ui.Box(c).Width(8).Height(8).Radius(4).MarginTop(6).Shrink(0).Background(color)
		ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, r.Title).Bold()
				if age, tip := sandboxAge(r, now); age != "" {
					ui.Text(c, age).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Tooltip(tip)
				}
				if r.Issue {
					display.Tag(c, "In Issues", display.TagProps{Size: theme.Small})
				}
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, r.Subject.Kind).TextColor(tk.TextSecondary)
				a.sandboxRef(c, tk, r.Subject)
				if r.Subject.Namespace != "" {
					ui.Text(c, "· "+r.Subject.Namespace).TextColor(tk.TextTertiary)
				}
			})
			if d := sandboxDetail(r); d != "" {
				ui.Text(c, d).TextColor(tk.TextSecondary).Selectable()
			}
			if r.NextStep != "" {
				ui.Text(c, "Next: "+sandboxNextStep(r)).FontSize(tk.FontSizeSM).Selectable()
			}
			if r.Command != "" {
				ui.Text(c, r.Command).FontSize(tk.FontSizeSM).Font("monospace").TextColor(tk.TextSecondary).Selectable()
			}
			if im := sandboxImpact(r); im != "" {
				ui.Text(c, sentence(im)).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			}
			if rel := r.Related; rel != nil && len(rel.Refs) > 0 {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					// The controller's lead is already its impact line.
					if r.Rule != agentsandbox.RuleControllerNotRunning {
						ui.Text(c, rel.Lead).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
					}
					for _, ref := range rel.Refs {
						a.sandboxRef(c, tk, ref)
					}
				})
			}
			if rels := sandboxRelations(r); len(rels) > 0 {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
					for i, rl := range rels {
						ui.Row(c.Key(fmt.Sprint("rel", i))).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Text(c, sandboxRelationLabel(rl)).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
							switch rl.Presence {
							case agentsandbox.Present:
								a.sandboxRef(c, tk, rl.Ref)
							case agentsandbox.Absent:
								ui.Text(c, rl.Ref.Name).FontSize(tk.FontSizeSM)
								ui.Text(c, "not found").FontSize(tk.FontSizeSM).TextColor(tk.Error)
							default:
								ui.Text(c, rl.Ref.Name).FontSize(tk.FontSizeSM)
								ui.Text(c, "not read").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
							}
						})
					}
				})
			}
			if r.RawDetail != "" {
				label := orDefault(r.RawDetailLabel, "Source’s message")
				first, _, _ := strings.Cut(r.RawDetail, "\n")
				ui.Text(c, label+": "+first).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).SingleLine().Selectable().Tooltip(r.RawDetail)
			}
		})
	})
}

func (a *App) sandboxWarmPools(c *ui.Context, tk *theme.Tokens, w sandboxWorkspace) {
	v := a.sandbox
	rows := w.WarmPools
	if len(rows) == 0 {
		desc := "There are no warm pools in the namespaces shown."
		if cov := w.Coverage["warmPools"]; cov.State != "full" {
			desc = sentence(coverageGap(cov, "SandboxWarmPools", ""))
		}
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Boxes(), Title: "No warm pools", Description: desc})
		})
		return
	}
	if w.WarmPoolsTotal > len(rows) {
		ui.Text(c, fmt.Sprintf("Radar sends the first %d of %d warm pools.", len(rows), w.WarmPoolsTotal)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
	cols := []ui.TableColumn{
		{Title: "Warm pool", MinWidth: 180},
		{Title: "Status", Width: 190},
		{Title: "Ready", Width: 110},
		{Title: "Template", MinWidth: 180},
		{Title: "Claims referencing / bound", Width: 200},
		{Title: "Namespace", Width: 130},
		{Title: "Age", Width: 80},
	}
	v.poolTable.Selected = &v.poolSel
	v.poolTable.Key = func(i int) any { return rows[i].Namespace + "/" + rows[i].Name }
	before := v.poolSel
	ui.Table(c, webTable(c, &v.poolTable), webCols(cols), len(rows), func(row, col int) {
		p := rows[row]
		switch col {
		case 0:
			ui.Text(c, p.Name).SingleLine().TruncateMiddle().Tooltip(p.Name)
		case 1:
			ui.Box(c).Shrink(0).Children(func() { statusTag(c, p.State.Text, sandboxLevelTone(p.State.Level)) })
		case 2:
			switch {
			case p.Ready == nil:
				ui.Text(c, "Not reported").TextColor(tk.TextTertiary)
			case p.Desired == nil:
				ui.Text(c, fmt.Sprintf("%d ready", *p.Ready))
			default:
				ui.Text(c, fmt.Sprintf("%d of %d", *p.Ready, *p.Desired))
			}
		case 3:
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, orDefault(p.Template, "—")).SingleLine().TruncateMiddle().TextColor(tk.TextSecondary)
				switch p.TemplatePresence {
				case agentsandbox.Absent:
					ui.Text(c, "not found").TextColor(tk.Error)
				case agentsandbox.Unread:
					ui.Text(c, "not read").TextColor(tk.TextTertiary)
				}
			})
		case 4:
			if p.Claims == nil {
				ui.Text(c, "Not read").TextColor(tk.TextTertiary)
			} else {
				ui.Text(c, fmt.Sprintf("%d / %d", p.Claims.Total, p.Claims.Bound)).TextColor(tk.TextSecondary)
			}
		case 5:
			ui.Text(c, p.Namespace).SingleLine().TextColor(tk.TextSecondary)
		case 6:
			if !p.Created.IsZero() {
				ui.Text(c, shortDuration(time.Since(p.Created))).TextColor(tk.TextSecondary).Tooltip(localTime(p.Created))
			}
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.poolSel != before && v.poolSel >= 0 && v.poolSel < len(rows) {
		p := rows[v.poolSel]
		a.openRef("SandboxWarmPool", sandboxExtGroup, p.Namespace, p.Name)
		v.poolSel = -1
	}
}
