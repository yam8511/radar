package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) auditPage(c *ui.Context, tk *theme.Tokens) {
	v := a.audit
	p := a.pal()
	ui.Column(c).Fill().Padding(16).Gap(16).Children(func() {
		pageHeader(c, tk, "Best practices", "Security, reliability and efficiency best practices, grouped into a remediation queue.", v.loading, func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(p.Success)
				ui.Text(c, "Auto-updating").FontSize(14).TextColor(p.Text2)
			})
		})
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
		a.auditSummary(c)
		checks := v.shown()
		if len(checks) == 0 {
			ui.Box(c).Grow(1).Center().Children(func() {
				display.Empty(c, display.EmptyProps{Icon: lucide.ShieldCheck(), Title: "Nothing found",
					Description: "Every check passed for what you can read."})
			})
			return
		}
		ui.Scroll(c.Key("audit-scroll")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Gap(10).PaddingBottom(16).Children(func() {
				for _, ch := range checks {
					a.auditCheck(c, tk, ch)
				}
			})
		})
	})
}

// auditSummary is the web UI's summary card: how many checks and findings,
// the share of each severity, and the chips that filter the queue.
func (a *App) auditSummary(c *ui.Context) {
	v := a.audit
	p := a.pal()
	high, medium, findings := 0, 0, 0
	for _, ch := range v.checks {
		findings += len(ch.Findings)
		if ch.Danger > 0 {
			high++
		} else {
			medium++
		}
	}
	ui.Column(c.Key("audit-summary")).Shrink(0).Gap(14).Padding(18, 24).Radius(14).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprint(len(v.checks))).Font(fontMono).FontSize(28).FontWeight(500).TextColor(p.Text)
			ui.Text(c, "checks").FontSize(16).TextColor(p.Text)
			ui.Text(c, "· "+plural(findings, "finding", "findings")).FontSize(16).TextColor(p.Text2)
			ui.Box(c).Grow(1)
			ui.Box(c.Key("audit-search")).Width(380).Children(func() {
				field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Search checks..."})
			})
		})
		if total := high + medium; total > 0 {
			ui.Box(c).Height(6).Radius(3).Background(p.Elevated).Draw(func(pt *ui.Painter, r ui.Rect) {
				w := r.W * float32(high) / float32(total)
				pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, p.Alert, 3)
				pt.Fill(ui.Rect{X: r.X + w, Y: r.Y, W: r.W - w, H: r.H}, p.Warning, 3)
			})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			for _, s := range []struct {
				label, sev string
				n          int
				color      ui.Color
			}{{"High", "danger", high, p.Alert}, {"Medium", "warning", medium, p.Warning}} {
				on := v.severity == s.sev
				if a.chip(c.Key("sev:"+s.sev), s.label, fmt.Sprint(s.n), s.color, on) {
					v.severity = cond(on, "", s.sev)
				}
			}
			ui.Box(c).Width(1).Height(22).Background(p.Border).MarginX(4)
			for i, name := range auditCategories[1:] {
				on := v.category == i+1
				if a.chip(c.Key("cat:"+name), name, "", ui.Color{}, on) {
					v.category = cond(on, 0, i+1)
				}
			}
		})
	})
}

func cond[T any](ok bool, yes, no T) T {
	if ok {
		return yes
	}
	return no
}

// chip is a filter pill: a colored dot and a count when given, filled while
// it is on.
func (a *App) chip(c *ui.Context, label, count string, dot ui.Color, on bool) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Gap(7).Padding(5, 12).Radius(8).AlignItems(ui.Center).
		Border(1, p.Border).Cursor(ui.CursorPointer)
	switch {
	case on:
		b.Background(p.Selection).Border(1, p.SelectionBorder)
	case b.Hovered():
		b.Background(p.Hover)
	}
	b.Children(func() {
		if dot != (ui.Color{}) {
			ui.Box(c).Size(7, 7).Radius(4).Background(dot)
		}
		if count != "" {
			ui.Text(c, count).FontSize(14).FontWeight(500).TextColor(cond(dot != (ui.Color{}), dot, p.Text))
		}
		ui.Text(c, label).FontSize(14).TextColor(p.Text)
	})
	return b.Clicked()
}

func (v *auditView) shown() []auditCheckRow {
	q := strings.ToLower(strings.TrimSpace(v.query))
	var out []auditCheckRow
	for _, ch := range v.checks {
		if v.category != 0 && ch.Category != auditCategories[v.category] {
			continue
		}
		if v.severity == "danger" && ch.Danger == 0 || v.severity == "warning" && ch.Danger > 0 {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(ch.Title+" "+ch.Category), q) {
			continue
		}
		out = append(out, ch)
	}
	return out
}

func (a *App) auditCheck(c *ui.Context, tk *theme.Tokens, ch auditCheckRow) {
	v := a.audit
	p := a.pal()
	meta := v.data.Checks[ch.ID]
	open := v.expanded[ch.ID]
	sev, sevLabel, icon := p.Warning, "Medium", lucide.CircleAlert
	if ch.Danger > 0 {
		sev, sevLabel, icon = p.Alert, "High", lucide.TriangleAlert
	}
	ui.Column(c.Key(ch.ID)).Radius(12).Background(p.Surface).Border(1, p.Border).BorderWidth(1, 1, 1, 3).
		BorderColor(sev.Alpha(0.85)).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(ch.Title).Row().Gap(16).Padding(14, 20).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		head.Children(func() {
			ui.Icon(c, icon()).FontSize(20).TextColor(sev)
			ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, ch.Title).FontSize(16).FontWeight(600).TextColor(p.Text).SingleLine()
					ui.Text(c, ch.Category).FontSize(13).FontWeight(500).TextColor(p.Text2).Padding(2, 8).Radius(6).Background(p.Elevated)
				})
				ui.Text(c, plural(len(ch.Findings), "resource", "resources")).FontSize(14).TextColor(p.Text2)
			})
			ui.Text(c, sevLabel).FontSize(14).FontWeight(600).TextColor(sev).Padding(3, 12).Radius(6).
				Background(sev.Alpha(0.12)).Border(1, sev.Alpha(0.5))
			ui.Icon(c, cond(open, lucide.ChevronDown, lucide.ChevronRight)()).FontSize(16).TextColor(p.Text2)
		})
		if head.Clicked() {
			v.expanded[ch.ID] = !open
		}
		if !open {
			return
		}
		ui.Column(c).Padding(4, 20, 16, 56).Gap(10).Children(func() {
			if meta.Description != "" {
				ui.Text(c, meta.Description).TextColor(p.Text2).Selectable()
			}
			if meta.Remediation != "" {
				ui.Column(c).Gap(4).Padding(10, 14).Radius(8).Background(p.Well).Border(1, p.Border).Children(func() {
					ui.Text(c, "How to fix").FontWeight(600).FontSize(13).TextColor(p.Text)
					ui.Text(c, meta.Remediation).TextColor(p.Text).Selectable()
				})
			}
			ui.Column(c).Gap(2).Children(func() {
				for i, f := range ch.Findings[:shownFindings(len(ch.Findings), v.showAll[ch.ID])] {
					label := refLabel(f.Kind, f.Namespace, f.Name)
					b := ui.ButtonBase(c.Key(i)).Label(label).Row().Gap(10).Padding(6, 8).AlignItems(ui.Center).Radius(6).Cursor(ui.CursorPointer)
					if b.Hovered() {
						b.Background(p.Hover)
					}
					b.Children(func() {
						ui.Box(c).Width(6).Height(6).Radius(3).Background(cond(f.Severity == "danger", p.Alert, p.Warning))
						ui.Text(c, label).Width(360).SingleLine().TruncateMiddle().TextColor(p.Text)
						ui.Text(c, f.Message).Grow(1).MinWidth(0).SingleLine().TextColor(p.Text2)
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
				ui.Text(c, r.Label+" — "+r.URL).FontSize(13).TextColor(p.Text3).Selectable()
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
