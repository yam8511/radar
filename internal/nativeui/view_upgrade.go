package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) upgradePage(c *ui.Context, tk *theme.Tokens) {
	v := a.upgrade
	d := v.data
	sub := ""
	if v.loaded && v.err == nil {
		sub = "Kubernetes " + d.CurrentVersion + " → " + d.TargetVersion
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Upgrade impact", sub, v.loading, func() {
			if len(v.targets) > 0 {
				items := make([]nav.TabItem, len(v.targets))
				sel := 0
				for i, t := range v.targets {
					items[i] = nav.TabItem{Label: t}
					if t == v.target {
						sel = i
					}
				}
				before := sel
				nav.Tabs(c.Key("upgrade-target"), &sel, nav.TabsProps{Items: items, Variant: nav.TabsSquare, Size: theme.Small}, nil)
				if sel != before {
					v.target = v.targets[sel]
					a.loadUpgrade(false)
				}
			}
			if action.Button(c.Key("upgrade-rescan"), "Scan again", action.ButtonProps{Size: theme.Small}).Disabled(v.loading).Clicked() {
				a.loadUpgrade(true)
			}
		})
		if v.err != nil {
			feedback.Alert(c, "Could not assess the upgrade", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
		}
		if !v.loaded {
			ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			return
		}
		if v.err != nil && len(d.Checks) == 0 {
			return
		}
		title, typ := upgradeVerdict(d.Verdict)
		feedback.Alert(c, title, feedback.AlertProps{Type: typ, Description: upgradeSummary(d)})
		if note := upgradeCoverage(d); note != "" {
			feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
		ui.Scroll(c.Key("upgrade-scroll")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Gap(8).PaddingBottom(16).Children(func() {
				for _, ch := range upgradeOrder(d.Checks) {
					a.upgradeCheck(c, tk, ch)
				}
			})
		})
	})
}

// upgradeVerdict reads the verdict as Radar states it: it never promises an
// upgrade is safe, only that nothing it knows of blocks it.
func upgradeVerdict(v string) (string, feedback.AlertType) {
	switch v {
	case "blocked":
		return "Something blocks this upgrade", feedback.Error
	case "warning":
		return "This upgrade needs changes first", feedback.Warning
	case "review":
		return "Some things need review before upgrading", feedback.Warning
	case "no_known_blockers":
		return "No known blockers", feedback.Success
	}
	return "Radar could not tell whether this upgrade is blocked", feedback.Info
}

func upgradeSummary(d UpgradeReadiness) string {
	s := d.Summary
	parts := []string{}
	add := func(n int, word string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, word))
		}
	}
	add(s.Blocked, "blocking")
	add(s.Warnings, "warnings")
	add(s.Reviews, "to review")
	add(s.Passed, "passed")
	add(s.Unknown, "unknown")
	add(s.NotApplicable, "not applicable")
	out := strings.Join(parts, " · ")
	if d.ReviewedThrough != "" && d.ReviewedThrough != d.TargetVersion {
		out += ". Radar's rules cover changes up to Kubernetes " + d.ReviewedThrough + ": what changes after that is not checked."
	}
	return out
}

func upgradeCoverage(d UpgradeReadiness) string {
	cv := d.Coverage
	var parts []string
	if len(cv.UnavailableKinds) > 0 {
		parts = append(parts, "not readable: "+strings.Join(cv.UnavailableKinds, ", "))
	}
	if len(cv.ScopedNamespaces) > 0 {
		parts = append(parts, "read only in "+strings.Join(cv.ScopedNamespaces, ", "))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Some evidence was not read (" + strings.Join(parts, "; ") + "). A check that needed it may say less than it should."
}

var upgradeStatusRank = map[string]int{"blocked": 0, "warning": 1, "review": 2, "unknown": 3, "passed": 4, "not_applicable": 5}

func upgradeOrder(checks []UpgradeCheck) []UpgradeCheck {
	out := slices.Clone(checks)
	slices.SortStableFunc(out, func(a, b UpgradeCheck) int {
		return upgradeStatusRank[a.Status] - upgradeStatusRank[b.Status]
	})
	return out
}

func upgradeStatusColor(tk *theme.Tokens, s string) (ui.Color, display.TagColor, string) {
	switch s {
	case "blocked":
		return tk.Error, display.TagError, "Blocked"
	case "warning":
		return tk.Warning, display.TagWarning, "Warning"
	case "review":
		return tk.Warning, display.TagWarning, "Review"
	case "passed":
		return tk.Success, display.TagSuccess, "Passed"
	case "not_applicable":
		return tk.TextQuaternary, "", "Not applicable"
	}
	return tk.TextTertiary, "", "Unknown"
}

func (a *App) upgradeCheck(c *ui.Context, tk *theme.Tokens, ch UpgradeCheck) {
	v := a.upgrade
	open := v.expanded[ch.ID]
	dot, tag, label := upgradeStatusColor(tk, ch.Status)
	ui.Column(c.Key(ch.ID)).Radius(tk.BorderRadiusLG).Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(ch.Title).Row().Gap(10).Padding(12).AlignItems(ui.Center)
		head.Children(func() {
			chevron := lucide.ChevronRight
			if open {
				chevron = lucide.ChevronDown
			}
			ui.Icon(c, chevron()).FontSize(16).TextColor(tk.TextTertiary)
			ui.Box(c).Width(8).Height(8).Radius(4).Background(dot)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, ch.Title).Bold().SingleLine()
				ui.Text(c, ch.Summary).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine().Tooltip(ch.Summary)
			})
			display.Tag(c, ch.Category, display.TagProps{Size: theme.Small})
			display.Tag(c, label, display.TagProps{Size: theme.Small, Color: tag})
		})
		if head.Clicked() {
			v.expanded[ch.ID] = !open
		}
		if !open {
			return
		}
		ui.Column(c).PaddingX(14).PaddingBottom(14).Gap(10).Children(func() {
			for _, note := range []string{ch.EvidenceNote, ch.Caveat} {
				if note != "" {
					ui.Text(c, note).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
				}
			}
			for i, f := range ch.Findings[:shownFindings(len(ch.Findings), v.showAll[ch.ID])] {
				a.upgradeFinding(c.Key(i), tk, f)
			}
			if rest := len(ch.Findings) - shownFindings(len(ch.Findings), v.showAll[ch.ID]); rest > 0 {
				if action.Button(c.Key("more"), fmt.Sprintf("Show %d more", rest), action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
					v.showAll[ch.ID] = true
				}
			}
			for _, r := range ch.References {
				ui.Text(c, r.Title+" — "+r.URL).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Selectable()
			}
		})
	})
}

func (a *App) upgradeFinding(c *ui.Context, tk *theme.Tokens, f UpgradeFinding) {
	color := tk.Warning
	if f.Level == "blocker" {
		color = tk.Error
	}
	ui.Column(c).Gap(6).Padding(10).Radius(tk.BorderRadius).Background(tk.FillQuaternary).
		BorderWidth(0, 0, 0, 3).BorderColor(color).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, f.Title).Bold().Grow(1).MinWidth(0)
			if f.AppliesFrom != "" {
				display.Tag(c, "from "+f.AppliesFrom, display.TagProps{Size: theme.Small})
			}
		})
		if r := f.Resource; r != nil {
			label := refLabel(r.Kind, r.Namespace, r.Name)
			b := ui.ButtonBase(c.Key("res")).Label(label).Row().Gap(6).AlignItems(ui.Center).AlignSelf(ui.Start)
			b.Children(func() {
				ui.Text(c, label).TextColor(tk.Primary).SingleLine().TruncateMiddle()
			})
			if b.Clicked() {
				a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
			}
		}
		if e := f.Evidence; e.Detail != "" || e.Path != "" {
			ui.Text(c, strings.TrimPrefix(e.Source+": "+strings.TrimSuffix(e.Path+" "+e.Detail, " "), ": ")).
				FontSize(tk.FontSizeSM).Font("monospace").TextColor(tk.TextSecondary).Selectable()
		}
		if f.Impact != "" {
			ui.Text(c, f.Impact).Selectable()
		}
		if f.Remediation != "" {
			ui.Text(c, "Fix: "+f.Remediation).TextColor(tk.TextSecondary).Selectable()
		}
	})
}
