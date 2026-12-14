package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/substrate"
)

func (a *App) substratePage(c *ui.Context, tk *theme.Tokens) {
	v := a.substrate
	ws := v.ws
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Agent Substrate", "All atespaces · the namespace filter does not apply", ws.loading, nil)
		if ws.err != nil {
			feedback.Alert(c, "Could not read Agent Substrate", feedback.AlertProps{Type: feedback.Error, Description: ws.err.Error(), Selectable: true})
		}
		if !ws.ok {
			if ws.err == nil {
				ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			}
			return
		}
		w := ws.data
		items := make([]nav.TabItem, len(substrateTabs))
		sel := 0
		for i, t := range substrateTabs {
			items[i] = nav.TabItem{Label: t}
			if t == v.tab {
				sel = i
			}
		}
		nav.Tabs(c.Key("substrate-tab"), &sel, nav.TabsProps{Items: items}, nil)
		if substrateTabs[sel] != v.tab {
			v.tab = substrateTabs[sel]
			if v.tab == substrateTabActors {
				v.filter, v.attention = nil, false
			}
			v.query = ""
			a.loadSubstrate()
		}
		if msg := substrateTierNotice(w.APITier); msg != "" {
			kind := feedback.Warning
			if w.APITier.State == "connecting" {
				kind = feedback.Info
			}
			feedback.Alert(c, msg, feedback.AlertProps{Type: kind, Variant: feedback.Outlined, Selectable: true})
		}
		if gaps := substrateCoverageGaps(w); len(gaps) > 0 {
			feedback.Alert(c, "Radar read only part of Agent Substrate: "+strings.Join(gaps, "; ")+". Counts that rest on it are lower bounds.",
				feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Selectable: true})
		}
		switch v.tab {
		case substrateTabActors:
			a.substrateActors(c, tk, w)
		case substrateTabWorkers:
			a.substrateWorkers(c, tk, w)
		case substrateTabTemplates:
			a.substrateTemplates(c, tk, w)
		default:
			a.substrateOverview(c, tk, w)
		}
	})
}

func (a *App) substrateOverview(c *ui.Context, tk *theme.Tokens, w substrateWorkspace) {
	v := a.substrate
	ui.Scroll(c.Key("substrate-overview")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			title := "Needs attention"
			if n := len(w.NeedsAttention); n > 0 {
				title += fmt.Sprintf(" · %d", n)
			}
			card(c, tk, title, func() { a.substrateAttention(c, tk, w) })
			card(c, tk, "At a glance", func() {
				for i, f := range substrateFacts(w) {
					ui.Row(c.Key(fmt.Sprint("fact", i))).Gap(12).AlignItems(ui.Center).PaddingY(4).Children(func() {
						ui.Text(c, f.label).Width(150).Shrink(0).TextColor(tk.TextSecondary)
						ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(cnpgToneColor(tk, f.tone))
						t := ui.Text(c, f.value).Selectable()
						if f.tip != "" {
							t.Tooltip(f.tip)
						}
					})
				}
				if action.Button(c.Key("pools"), "Open WorkerPools", action.ButtonProps{Size: theme.Small}).AlignSelf(ui.Start).Clicked() {
					a.showKindList("WorkerPool", substrateGroup)
				}
			})
			if len(w.Atespaces) > 0 {
				card(c, tk, "Atespaces", func() {
					for _, s := range w.Atespaces {
						ui.Row(c.Key("ats:" + s.Name)).Gap(12).AlignItems(ui.Center).PaddingY(2).Children(func() {
							ui.Text(c, s.Name).Width(200).Shrink(0).SingleLine().TruncateMiddle()
							actors := "actors " + s.ActorsRead
							if s.Actors != nil {
								actors = plural(s.Actors.Total, "actor", "actors")
								if s.ActorsRead == "partial" {
									actors = "≥" + actors
								}
							}
							templates := "templates " + s.TemplatesRead
							if s.Templates != nil {
								templates = plural(*s.Templates, "template", "templates")
								if s.TemplatesRead == "partial" {
									templates = "≥" + templates
								}
							}
							ui.Text(c, actors+" · "+templates).TextColor(tk.TextSecondary)
						})
					}
				})
			}
		})
	})
}

func (a *App) substrateAttention(c *ui.Context, tk *theme.Tokens, w substrateWorkspace) {
	v := a.substrate
	rows := w.NeedsAttention
	ran, skipped := substrateChecksLine(w)
	if len(rows) == 0 {
		text := "No problems found by the checks that ran."
		if ran == 0 {
			text = "No check could run on this read."
		}
		ui.Text(c, text)
	}
	shown := rows
	if !v.showAll && len(rows) > substrateAttentionShown {
		shown = rows[:substrateAttentionShown]
	}
	now := time.Now()
	for _, r := range shown {
		a.substrateRow(c.Key(r.ID), tk, r, now)
	}
	if len(rows) > substrateAttentionShown {
		label := "Show fewer"
		if !v.showAll {
			label = fmt.Sprintf("Show %d more", len(rows)-substrateAttentionShown)
		}
		if ui.ButtonBase(c.Key("more")).Label(label).AlignSelf(ui.Start).Children(func() {
			ui.Text(c, label).TextColor(tk.Link)
		}).Clicked() {
			v.showAll = !v.showAll
		}
	}
	line := fmt.Sprintf("%d of %d checks ran", ran, len(w.Checks))
	tip := ""
	if len(skipped) > 0 {
		tip = "Not checked on this read:\n" + strings.Join(skipped, "\n")
	}
	if len(w.NotAssessed) > 0 {
		if tip != "" {
			tip += "\n\n"
		}
		tip += "Not assessed by any check: " + strings.Join(w.NotAssessed, ", ")
	}
	t := ui.Text(c, line).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	if tip != "" {
		t.Tooltip(tip)
	}
}

func (a *App) substrateLink(c *ui.Context, tk *theme.Tokens, s substrate.Subject) {
	label := substrateSubjectText(s)
	if ui.ButtonBase(c.Key("subj:" + s.Kind + "/" + s.Atespace + s.Namespace + "/" + s.Name + substrateFilterText(s.Filter))).Label(label).AlignSelf(ui.Start).Children(func() {
		ui.Text(c, label).SingleLine().TextColor(tk.Link)
	}).Clicked() {
		a.substrateOpen(s)
	}
}

func (a *App) substrateRow(c *ui.Context, tk *theme.Tokens, r substrate.Attention, now time.Time) {
	ui.Row(c).Gap(10).AlignItems(ui.Start).Padding(10).Radius(tk.BorderRadiusLG).Background(tk.FillQuaternary).Children(func() {
		color := tk.TextTertiary
		switch r.Severity {
		case "critical":
			color = tk.Error
		case "alert":
			color = tk.Orange
		case "warning":
			color = tk.Warning
		}
		ui.Box(c).Width(8).Height(8).Radius(4).MarginTop(6).Shrink(0).Background(color)
		ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, r.Title).Bold()
				if h := substrateHeld(r.Since, now); h != "" {
					ui.Text(c, h).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).
						Tooltip("Substrate records no transition time; this is since the newest change among what the row covers.")
				}
				if r.Severity == "info" {
					display.Tag(c, "In progress", display.TagProps{Size: theme.Small})
				}
			})
			if r.Reading != "" {
				lead, rest, _ := strings.Cut(r.Reading, ". ")
				t := ui.Text(c, sentence(lead)).TextColor(tk.TextSecondary).Selectable()
				if rest != "" {
					t.Tooltip(r.Reading)
				}
			}
			for i, g := range r.Groups {
				if i >= 4 {
					ui.Text(c, fmt.Sprintf("and %d more groups", len(r.Groups)-4)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
					break
				}
				ui.Row(c.Key(fmt.Sprint("g", i))).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("%d ×", g.Count)).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
					if g.Subject != nil {
						a.substrateLink(c, tk, *g.Subject)
					}
					if g.Cause == "memoryLimit" {
						ui.Text(c, "memory limit").FontSize(tk.FontSizeSM).TextColor(tk.Error)
					}
					if g.Text != "" {
						ui.Text(c, g.Text).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine().Tooltip(g.Text)
					}
				})
			}
			if r.NextStep != "" {
				ui.Text(c, "Next: "+r.NextStep).FontSize(tk.FontSizeSM).Selectable()
			}
			for _, cmd := range []string{r.Command, r.ThenCommand} {
				if cmd != "" {
					ui.Text(c, cmd).FontSize(tk.FontSizeSM).Font("monospace").TextColor(tk.TextSecondary).Selectable()
				}
			}
			ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
				a.substrateLink(c, tk, r.Subject)
				for _, rel := range r.Related {
					a.substrateLink(c, tk, rel)
				}
			})
		})
	})
}

func (a *App) substrateNotRead(c *ui.Context, err error) bool {
	if err == nil {
		return false
	}
	ui.Box(c).Grow(1).Center().Children(func() {
		display.Empty(c, display.EmptyProps{Icon: lucide.Bot(), Title: "Substrate’s API was not read", Description: err.Error()})
	})
	return true
}

func (a *App) substrateToolbar(c *ui.Context, tk *theme.Tokens, extra func()) {
	v := a.substrate
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Box(c.Key("search")).Width(240).Children(func() {
			field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Filter by name"})
		})
		if extra != nil {
			extra()
		}
	})
}

func (a *App) substrateActors(c *ui.Context, tk *theme.Tokens, w substrateWorkspace) {
	v := a.substrate
	l := v.actors
	if a.substrateNotRead(c, l.err) {
		return
	}
	if !l.ok {
		ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		return
	}
	d := l.data
	a.substrateToolbar(c, tk, func() {
		label := "Needs attention"
		if d.AttentionCount != nil {
			label += fmt.Sprintf(" · %d", *d.AttentionCount)
		}
		props := action.ButtonProps{Size: theme.Small}
		if v.attention {
			props.Variant = action.Primary
		}
		if action.Button(c.Key("attn"), label, props).Clicked() {
			a.substrateShowActors(v.filter, !v.attention)
		}
		if len(v.filter) > 0 {
			ui.Text(c, substrateFilterText(v.filter)).TextColor(tk.TextSecondary)
			if action.Button(c.Key("clear"), "Clear filter", action.ButtonProps{Size: theme.Small}).Clicked() {
				a.substrateShowActors(nil, v.attention)
			}
		}
	})
	summary := ""
	if d.Total != nil {
		summary = plural(*d.Total, "actor", "actors")
		if coverageInPart(&d.Coverage) {
			summary = "≥" + summary
		}
		if *d.Total > len(d.Rows) {
			summary += fmt.Sprintf(", first %d shown", len(d.Rows))
		}
	}
	if s := substrateStateCounts(d.Counts); s != "" {
		summary += " · " + s
	}
	if summary != "" {
		ui.Text(c, summary).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	}
	q := strings.ToLower(v.query)
	var rows []substrate.ActorRow
	for _, r := range d.Rows {
		if q == "" || strings.Contains(strings.ToLower(r.Name), q) {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Bot(), Title: "No actors", Description: "No actor Radar read matches."})
		})
		return
	}
	now := time.Now()
	cols := []ui.TableColumn{
		{Title: "Actor", MinWidth: 200},
		{Title: "State", Width: 160},
		{Title: "Atespace", Width: 140},
		{Title: "Template", MinWidth: 160},
		{Title: "Worker", MinWidth: 160},
		{Title: "Held for", Width: 120},
	}
	v.actorTable.Selected = &v.actorSel
	v.actorTable.Key = func(i int) any { return rows[i].Atespace + "/" + rows[i].Name }
	ui.Table(c, webTable(c, &v.actorTable), webCols(cols), len(rows), func(row, col int) {
		r := rows[row]
		switch col {
		case 0:
			ui.Text(c, r.Name).SingleLine().TruncateMiddle().Tooltip(r.Name)
		case 1:
			ui.Column(c).Gap(2).Children(func() {
				ui.Box(c).Shrink(0).Children(func() { statusTag(c, r.State, substrateStateTone(r.State)) })
				if r.Cause == "memoryLimit" {
					ui.Text(c, "Memory limit").FontSize(tk.FontSizeSM).TextColor(tk.Error).Tooltip(r.Reason)
				} else if r.WorkerImpact != nil {
					ui.Text(c, "Worker "+r.WorkerImpact.Kind).FontSize(tk.FontSizeSM).TextColor(tk.Warning).Tooltip(r.WorkerImpact.Reading)
				} else if r.Reason != "" {
					ui.Text(c, r.Reason).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).SingleLine().Tooltip(r.Reason)
				}
			})
		case 2:
			ui.Text(c, r.Atespace).SingleLine().TextColor(tk.TextSecondary)
		case 3:
			ui.Text(c, r.Template.Name).SingleLine().TruncateMiddle().TextColor(tk.TextSecondary).Tooltip(r.Template.Name)
		case 4:
			if r.Worker != nil {
				ui.Text(c, r.Worker.Pod).SingleLine().TruncateMiddle().TextColor(tk.TextSecondary).Tooltip(r.Worker.Pool + " · " + r.Node)
			} else {
				ui.Text(c, "—").TextColor(tk.TextTertiary)
			}
		case 5:
			ui.Text(c, substrateHeld(r.UpdateTime, now)).TextColor(tk.TextSecondary)
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.actorSel >= 0 && v.actorSel < len(rows) {
		if r := rows[v.actorSel]; r.Worker != nil {
			a.openRef("Pod", "", r.Worker.Namespace, r.Worker.Pod)
		} else {
			a.toast = r.Name + " has no worker: it is " + r.State
		}
		v.actorSel = -1
	}
}

func (a *App) substrateWorkers(c *ui.Context, tk *theme.Tokens, w substrateWorkspace) {
	v := a.substrate
	l := v.workers
	if a.substrateNotRead(c, l.err) {
		return
	}
	if !l.ok {
		ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		return
	}
	d := l.data
	a.substrateToolbar(c, tk, nil)
	if n := d.Counts; n != nil {
		s := fmt.Sprintf("%d active · %d draining · %d unavailable", n.Active, n.Draining, n.Unavailable)
		if coverageInPart(&d.Coverage.Workers) {
			s = "At least: " + s
		}
		ui.Text(c, s).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	}
	q := strings.ToLower(v.query)
	var rows []substrateWorkerRow
	for _, r := range d.Workers {
		if q == "" || strings.Contains(strings.ToLower(r.Name+" "+r.Pod+" "+r.Pool), q) {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Bot(), Title: "No workers", Description: "No worker Radar read matches."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Worker Pod", MinWidth: 200},
		{Title: "State", Width: 170},
		{Title: "Pool", MinWidth: 140},
		{Title: "Node", MinWidth: 140},
		{Title: "Actors", Width: 120},
		{Title: "Pod", Width: 110},
		{Title: "Held for", Width: 120},
	}
	v.workerTable.Selected = &v.workerSel
	v.workerTable.Key = func(i int) any { return rows[i].Namespace + "/" + rows[i].Pod }
	ui.Table(c, webTable(c, &v.workerTable), webCols(cols), len(rows), func(row, col int) {
		r := rows[row]
		switch col {
		case 0:
			ui.Text(c, orDefault(r.Pod, r.Name)).SingleLine().TruncateMiddle().Tooltip(r.Name)
		case 1:
			tone := ToneHealthy
			switch r.State {
			case substrate.WorkerUnavailable:
				tone = ToneUnhealthy
			case substrate.WorkerDraining:
				tone = ToneDegraded
			case substrate.WorkerUnknown:
				tone = ToneNeutral
			}
			if t := substrateSeverityTone(r.AttentionSeverity); toneRank(t) > toneRank(tone) {
				tone = t
			}
			ui.Column(c).Gap(2).Children(func() {
				ui.Box(c).Shrink(0).Children(func() { statusTag(c, r.State, tone) })
				if r.WorkerState != nil && r.WorkerState.Kind != r.State {
					ui.Text(c, r.WorkerState.Kind).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Tooltip(r.WorkerState.Reading)
				}
			})
		case 2:
			ui.Text(c, r.Pool).SingleLine().TextColor(tk.TextSecondary)
		case 3:
			ui.Text(c, r.Node).SingleLine().TextColor(tk.TextSecondary)
		case 4:
			switch {
			case r.Capacity == nil:
				ui.Text(c, "Unknown").TextColor(tk.TextTertiary)
			default:
				used := int32(0)
				if r.Allocated != nil {
					used = r.Allocated.Actors
				}
				ui.Text(c, fmt.Sprintf("%d of %d", used, r.Capacity.Actors)).TextColor(tk.TextSecondary).
					Tooltip(fmt.Sprintf("CPU %dm · memory %s capacity", r.Capacity.CPUMillicores, formatBytes(float64(r.Capacity.MemoryBytes))))
			}
		case 5:
			switch {
			case r.PodReady == nil:
				ui.Text(c, "Not read").TextColor(tk.TextTertiary)
			case r.PodTerminating:
				ui.Text(c, "Terminating").TextColor(tk.Warning)
			case *r.PodReady:
				ui.Text(c, "Ready").TextColor(tk.TextSecondary)
			default:
				ui.Text(c, "Not ready").TextColor(tk.Error)
			}
		case 6:
			if r.HeldForSeconds != nil {
				ui.Text(c, "at least "+shortDuration(time.Duration(*r.HeldForSeconds)*time.Second)).TextColor(tk.TextSecondary)
			}
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.workerSel >= 0 && v.workerSel < len(rows) {
		r := rows[v.workerSel]
		a.openRef("Pod", "", r.Namespace, r.Pod)
		v.workerSel = -1
	}
}

func (a *App) substrateTemplates(c *ui.Context, tk *theme.Tokens, w substrateWorkspace) {
	v := a.substrate
	l := v.templates
	if a.substrateNotRead(c, l.err) {
		return
	}
	if !l.ok {
		ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		return
	}
	d := l.data
	a.substrateToolbar(c, tk, nil)
	q := strings.ToLower(v.query)
	var rows []substrate.TemplateRow
	for _, r := range d.Templates {
		if q == "" || strings.Contains(strings.ToLower(r.Name), q) {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Bot(), Title: "No templates", Description: "No template Radar read matches."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Template", MinWidth: 200},
		{Title: "Startup", Width: 190},
		{Title: "Atespace", Width: 140},
		{Title: "Actors", MinWidth: 170},
		{Title: "Pools", MinWidth: 160},
		{Title: "Per actor", Width: 150},
	}
	v.templateTable.Selected = &v.templateSel
	v.templateTable.Key = func(i int) any { return rows[i].Atespace + "/" + rows[i].Name }
	ui.Table(c, webTable(c, &v.templateTable), webCols(cols), len(rows), func(row, col int) {
		r := rows[row]
		switch col {
		case 0:
			ui.Text(c, r.Name).SingleLine().TruncateMiddle().Tooltip(r.Name)
		case 1:
			text, tone := substrateGoldenText(r.Golden)
			tag := ui.Box(c).Shrink(0).Children(func() { statusTag(c, text, tone) })
			if r.Golden.Error != "" {
				tag.Tooltip(r.Golden.Error)
			}
		case 2:
			ui.Text(c, r.Atespace).SingleLine().TextColor(tk.TextSecondary)
		case 3:
			s := "Not read"
			if r.Actors != nil {
				s = plural(r.Actors.Total, "actor", "actors")
				if r.AttentionCount != nil && *r.AttentionCount > 0 {
					s += fmt.Sprintf(" · %d need attention", *r.AttentionCount)
				}
			}
			ui.Text(c, s).SingleLine().TextColor(tk.TextSecondary).Tooltip(substrateStateCounts(r.Actors))
		case 4:
			switch {
			case r.MatchingPools == nil:
				ui.Text(c, "Unknown").TextColor(tk.TextTertiary)
			case len(r.MatchingPools) == 0 && r.MatchingPoolsComplete:
				ui.Text(c, "No pool matches").TextColor(tk.Error)
			default:
				names := make([]string, len(r.MatchingPools))
				for i, p := range r.MatchingPools {
					names[i] = p.Name
				}
				s := namesAndMore(names, 3)
				if !r.MatchingPoolsComplete {
					s += " (at least)"
				}
				ui.Text(c, s).SingleLine().TextColor(tk.TextSecondary).Tooltip(strings.Join(names, ", "))
			}
		case 5:
			parts := []string{}
			if r.CPUMillicores > 0 {
				parts = append(parts, fmt.Sprintf("%dm CPU", r.CPUMillicores))
			}
			if r.MemoryBytes > 0 {
				parts = append(parts, formatBytes(float64(r.MemoryBytes)))
			}
			ui.Text(c, orDefault(strings.Join(parts, " · "), "No limits")).TextColor(tk.TextSecondary)
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.templateSel >= 0 && v.templateSel < len(rows) {
		r := rows[v.templateSel]
		v.templateSel = -1
		a.substrateShowActors(map[string]string{"template": r.Atespace + "/" + r.Name}, false)
	}
}
