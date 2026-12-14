package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) auditPage(c *ui.Context, tk *theme.Tokens) {
	v := a.audit
	s := v.data.Summary
	sub := ""
	if v.loaded && v.err == nil {
		sub = fmt.Sprintf("%d checks passing · %d warnings · %d high", s.Passing, s.Warning, s.Danger)
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Best practices", sub, v.loading, nil)
		if v.err != nil {
			feedback.Alert(c, "Could not run the audit", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
		}
		if !v.loaded {
			ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			return
		}
		if len(v.data.MissingInputs) > 0 {
			feedback.Alert(c, "Some checks ran without everything they read", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined,
				Description: "Not readable: " + strings.Join(v.data.MissingInputs, ", ") + ". Findings that depend on them may be missing."})
		}
		ui.Grid(c).Columns(3).Gap(12).Shrink(0).Children(func() {
			for _, name := range auditCategories[1:] {
				cat := s.Categories[name]
				card(c, tk, name, func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprint(cat.Passing)).FontSize(24).Bold().TextColor(tk.Success)
						ui.Text(c, "passing").TextColor(tk.TextSecondary)
						ui.Box(c).Grow(1)
						if cat.Danger > 0 {
							display.Tag(c, fmt.Sprintf("%d high", cat.Danger), display.TagProps{Color: display.TagError})
						}
						if cat.Warning > 0 {
							display.Tag(c, fmt.Sprintf("%d medium", cat.Warning), display.TagProps{Color: display.TagWarning})
						}
					})
				})
			}
		})
		items := make([]nav.TabItem, len(auditCategories))
		for i, name := range auditCategories {
			items[i] = nav.TabItem{Label: name}
		}
		sel := v.category
		nav.Tabs(c.Key("audit-cat"), &sel, nav.TabsProps{Items: items, Variant: nav.TabsSquare, Size: theme.Small}, nil)
		v.category = sel
		checks := v.shown()
		if len(checks) == 0 {
			ui.Box(c).Grow(1).Center().Children(func() {
				display.Empty(c, display.EmptyProps{Icon: lucide.ShieldCheck(), Title: "Nothing found",
					Description: "Every check passed for what you can read."})
			})
			return
		}
		ui.Scroll(c.Key("audit-scroll")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Gap(8).PaddingBottom(16).Children(func() {
				for _, ch := range checks {
					a.auditCheck(c, tk, ch)
				}
			})
		})
	})
}

func (v *auditView) shown() []auditCheckRow {
	if v.category == 0 {
		return v.checks
	}
	want := auditCategories[v.category]
	var out []auditCheckRow
	for _, ch := range v.checks {
		if ch.Category == want {
			out = append(out, ch)
		}
	}
	return out
}

func (a *App) auditCheck(c *ui.Context, tk *theme.Tokens, ch auditCheckRow) {
	v := a.audit
	meta := v.data.Checks[ch.ID]
	open := v.expanded[ch.ID]
	ui.Column(c.Key(ch.ID)).Radius(tk.BorderRadiusLG).Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(ch.Title).Row().Gap(10).Padding(12).AlignItems(ui.Center)
		head.Children(func() {
			chevron := lucide.ChevronRight
			if open {
				chevron = lucide.ChevronDown
			}
			ui.Icon(c, chevron()).FontSize(16).TextColor(tk.TextTertiary)
			sev := tk.Warning
			if ch.Danger > 0 {
				sev = tk.Error
			}
			ui.Box(c).Width(8).Height(8).Radius(4).Background(sev)
			ui.Text(c, ch.Title).Bold().Grow(1).MinWidth(0).SingleLine()
			display.Tag(c, ch.Category, display.TagProps{Size: theme.Small})
			ui.Text(c, objectCount(len(ch.Findings))).TextColor(tk.TextSecondary)
		})
		if head.Clicked() {
			v.expanded[ch.ID] = !open
		}
		if !open {
			return
		}
		ui.Column(c).PaddingX(14).PaddingBottom(14).Gap(10).Children(func() {
			if meta.Description != "" {
				ui.Text(c, meta.Description).TextColor(tk.TextSecondary).Selectable()
			}
			if meta.Remediation != "" {
				ui.Column(c).Gap(4).Padding(10).Radius(tk.BorderRadius).Background(tk.FillQuaternary).Children(func() {
					ui.Text(c, "How to fix").Bold().FontSize(tk.FontSizeSM)
					ui.Text(c, meta.Remediation).Selectable()
				})
			}
			ui.Column(c).Gap(2).Children(func() {
				for i, f := range ch.Findings[:shownFindings(len(ch.Findings), v.showAll[ch.ID])] {
					label := refLabel(f.Kind, f.Namespace, f.Name)
					b := ui.ButtonBase(c.Key(i)).Label(label).Row().Gap(10).Padding(6).AlignItems(ui.Center).Radius(tk.BorderRadius)
					b.Children(func() {
						color := tk.Warning
						if f.Severity == "danger" {
							color = tk.Error
						}
						ui.Box(c).Width(6).Height(6).Radius(3).Background(color)
						ui.Text(c, label).Width(320).SingleLine().TruncateMiddle()
						ui.Text(c, f.Message).Grow(1).MinWidth(0).SingleLine().TextColor(tk.TextSecondary)
					}).Tooltip(f.Message)
					if b.Clicked() {
						a.openRef(f.Kind, f.Group, f.Namespace, f.Name)
					}
				}
				if rest := len(ch.Findings) - shownFindings(len(ch.Findings), v.showAll[ch.ID]); rest > 0 {
					if action.Button(c.Key("more"), fmt.Sprintf("Show %d more", rest), action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
						v.showAll[ch.ID] = true
					}
				}
			})
			for _, r := range meta.References {
				ui.Text(c, r.Label+" — "+r.URL).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Selectable()
			}
		})
	})
}

func objectCount(n int) string { return plural(n, "object", "objects") }

// plural is a count with the word that agrees with it.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
