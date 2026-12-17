package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/helm"
)

const hookLogLines = 8

func hookStatusTone(p *palette, s string) ui.Color {
	switch strings.ToLower(s) {
	case "succeeded":
		return p.Success
	case "failed":
		return p.Error
	case "running":
		return p.Info
	}
	return p.Text2
}

func hookEventTone(p *palette, e string) ui.Color {
	switch {
	case strings.Contains(e, "delete"):
		return p.Error
	case strings.Contains(e, "install"):
		return p.Success
	case strings.Contains(e, "upgrade"):
		return p.Info
	case strings.Contains(e, "rollback"):
		return p.Warning
	}
	return p.Text2
}

// hookDiagnostic is what Radar found wrong with h. A diagnostic that names
// no namespace applies to the hook of that name.
func hookDiagnostic(all []helm.HookDiagnostic, h helm.HelmHook) *helm.HookDiagnostic {
	var loose *helm.HookDiagnostic
	for i, d := range all {
		if d.Name != h.Name || !strings.EqualFold(d.Kind, h.Kind) {
			continue
		}
		if d.Namespace == h.Namespace {
			return &all[i]
		}
		if d.Namespace == "" || h.Namespace == "" {
			loose = &all[i]
		}
	}
	return loose
}

func (a *App) helmHooksTab(c *ui.Context, r *helmRelease) {
	p := a.pal()
	if len(r.data.Hooks) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Anchor(), Title: "No hooks defined for this release"})
		})
		return
	}
	ui.Scroll(c.Key("helm-hooks")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).Children(func() {
			for i, h := range r.data.Hooks {
				ui.Column(c.Key(i)).Gap(10).Padding(16).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() { hookCard(c, p, r, h) })
			}
		})
	})
}

func hookCard(c *ui.Context, p *palette, r *helmRelease, h helm.HelmHook) {
	ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, h.Name).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap().Selectable()
				appChip(c, p, h.Kind, p.Text2)
			})
			var facts []string
			if h.Namespace != "" {
				facts = append(facts, "Namespace: "+h.Namespace)
			}
			facts = append(facts, fmt.Sprintf("Weight: %d", h.Weight))
			if h.Path != "" {
				facts = append(facts, "Path: "+h.Path)
			}
			ui.Text(c, strings.Join(facts, "   ")).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
		})
		if h.Status != "" {
			appChip(c, p, h.Status, hookStatusTone(p, h.Status))
		}
	})
	ui.Row(c).Wrap().Gap(6).Children(func() {
		for _, e := range h.Events {
			appChip(c.Key(e), p, e, hookEventTone(p, e))
		}
	})
	line := func(k, v string) {
		if v != "" {
			ui.Text(c, k+": "+v).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
		}
	}
	at := func(t *time.Time) string {
		if t == nil || t.IsZero() {
			return ""
		}
		return t.Local().Format("2006-01-02 15:04:05")
	}
	line("Started", at(h.StartedAt))
	line("Completed", at(h.CompletedAt))
	line("Delete policies", strings.Join(h.DeletePolicies, ", "))
	line("Output log policies", strings.Join(h.OutputLogPolicies, ", "))
	if d := hookDiagnostic(r.data.HookDiagnostics, h); d != nil {
		hookEvidence(c, p, d)
	}
}

func hookEvidence(c *ui.Context, p *palette, d *helm.HookDiagnostic) {
	small := func(s string, color ui.Color) {
		if s != "" {
			ui.Text(c, s).FontSize(12).TextColor(color).Wrap().Selectable()
		}
	}
	ui.Column(c.Key("evidence")).Gap(6).PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ev := d.Evidence
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Diagnostic evidence").FontSize(12).FontWeight(500).TextColor(p.Text2)
			appChip(c, p, d.Phase, cond(strings.EqualFold(d.Phase, "failed"), p.Error, p.Warning))
			if ev != nil && ev.Summary != "" {
				ui.Text(c, ev.Summary).FontSize(12).TextColor(p.Text3)
			}
		})
		small(d.Message, p.Text3)
		small(d.EvidenceUnavailableReason, p.Text3)
		if ev == nil {
			return
		}
		row := func(key any, kind, name, facts string, more ...string) {
			ui.Row(c.Key(key)).Gap(8).Padding(4, 8).Radius(4).Background(p.Well).AlignItems(ui.Start).Children(func() {
				ui.Text(c, kind).FontSize(12).TextColor(p.Text3).Width(72).Shrink(0)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
					small(strings.TrimSuffix(name+"   "+facts, "   "), p.Text)
					for _, m := range more {
						small(m, p.Text3)
					}
				})
			})
		}
		qualified := func(ns, name string) string { return strings.TrimPrefix(ns+"/"+name, "/") }
		for i, j := range ev.Jobs {
			row(fmt.Sprint("job", i), "Job", qualified(j.Namespace, j.Name),
				strings.TrimSpace(fmt.Sprintf("%s  active %d · succeeded %d · failed %d", j.Status, j.Active, j.Succeeded, j.Failed)), j.Conditions...)
		}
		for i, pod := range ev.Pods {
			facts := []string{}
			if pod.Phase != "" {
				facts = append(facts, pod.Phase)
			}
			if pod.Ready != "" {
				facts = append(facts, pod.Ready+" ready")
			}
			if pod.RestartCount > 0 {
				facts = append(facts, plural(int(pod.RestartCount), "restart", "restarts"))
			}
			row(fmt.Sprint("pod", i), "Pod", qualified(pod.Namespace, pod.Name), strings.Join(facts, " · "),
				strings.TrimSuffix(strings.TrimPrefix(pod.Reason+": "+pod.Message, ": "), ": "))
		}
		for i, e := range ev.Events {
			row(fmt.Sprint("event", i), firstNonEmpty(e.Type, "Event"), firstNonEmpty(e.Reason, "Unknown"), e.InvolvedKind+"/"+e.InvolvedName, e.Message)
		}
		for i, l := range ev.Logs {
			ui.Column(c.Key(fmt.Sprint("log", i))).Gap(4).Padding(8).Radius(4).Background(p.Well).Children(func() {
				title := "Logs  " + l.Pod + "/" + l.Container
				if l.Previous {
					title += "  (previous)"
				}
				if l.Fallback {
					title += "  fallback tail"
				}
				small(title, p.Text2)
				if l.Error != "" {
					small(l.Error, p.Text3)
					return
				}
				shown := l.Lines[:min(len(l.Lines), hookLogLines)]
				ui.Text(c, strings.Join(shown, "\n")).Font(fontMono).FontSize(11).TextColor(p.Text2).Wrap().Selectable()
				if n := len(l.Lines) - len(shown); n > 0 {
					small(fmt.Sprintf("+%d more lines", n), p.Text3)
				}
			})
		}
		for _, e := range ev.Errors {
			small("Evidence read error: "+e, p.Text3)
		}
	})
}

func (a *App) helmDependencies(c *ui.Context, tk *theme.Tokens, deps []helm.ChartDependency) {
	p := a.pal()
	card(c.Key("dependencies"), tk, "Chart Dependencies", func() {
		ui.Column(c).Gap(8).Children(func() {
			for i, d := range deps {
				ui.Row(c.Key(i)).Gap(8).Padding(8).Radius(4).AlignItems(ui.Center).Background(p.Well).Children(func() {
					ui.Text(c, d.Name).FontSize(14).FontWeight(500).TextColor(p.Text)
					ui.Text(c, d.Version).FontSize(14).TextColor(p.Text3)
					ui.Box(c).Grow(1)
					if d.Condition != "" {
						ui.Text(c, d.Condition).FontSize(12).TextColor(p.Text3)
					}
					appChip(c, p, cond(d.Enabled, "enabled", "disabled"), cond(d.Enabled, p.Success, p.Text2))
				})
			}
		})
	})
}

func (a *App) helmReadme(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	card(c.Key("readme"), tk, "Chart README", func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).Justify(ui.End).Children(func() {
				action.CopyButton(c, r.data.Readme, action.CopyButtonProps{Size: theme.Small})
			})
			a.readmeBox(c.Key("text"), tk, r.data.Readme, &r.readme)
		})
	})
}
