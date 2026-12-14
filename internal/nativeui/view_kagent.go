package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/kagent"
)

func (a *App) kagentPage(c *ui.Context, tk *theme.Tokens) {
	v := a.kagent
	ws := v.ws
	sub := "AI agents"
	if ns := a.selectedNamespaces(); len(ns) > 0 {
		sub += " · " + strings.Join(ns, ", ")
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		if v.open != nil && ws.ok {
			a.kagentObjectPage(c, tk)
			return
		}
		pageHeader(c, tk, "kagent", sub, ws.loading || v.sessions.loading, nil)
		if ws.err != nil {
			feedback.Alert(c, "Could not read kagent", feedback.AlertProps{Type: feedback.Error, Description: ws.err.Error(), Selectable: true})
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
				display.Empty(c, display.EmptyProps{Icon: lucide.Bot(), Title: "kagent is not installed", Description: "This cluster serves no api.kagent.dev resources."})
			})
			return
		}
		items := make([]nav.TabItem, len(kagentTabs))
		sel := 0
		for i, t := range kagentTabs {
			items[i] = nav.TabItem{Label: t}
			if t == v.tab {
				sel = i
			}
		}
		nav.Tabs(c.Key("kagent-tab"), &sel, nav.TabsProps{Items: items}, nil)
		if kagentTabs[sel] != v.tab {
			v.tab, v.query = kagentTabs[sel], ""
		}
		if gaps := kagentCoverageGaps(w); len(gaps) > 0 {
			feedback.Alert(c, "Radar could not read every kagent object. Counts are lower bounds in what Radar can read.",
				feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Description: sentence(strings.Join(gaps, "; ")), Selectable: true})
		}
		switch v.tab {
		case kagentTabAgents:
			a.kagentListToolbar(c, tk, w, kagentTabAgents)
			a.kagentAgents(c, tk, w, false)
		case kagentTabServers:
			a.kagentListToolbar(c, tk, w, kagentTabServers)
			a.kagentServers(c, tk, w)
		case kagentTabModels:
			a.kagentListToolbar(c, tk, w, kagentTabModels)
			a.kagentModels(c, tk, w)
		default:
			a.kagentOverview(c, tk, w)
		}
	})
}

func (a *App) kagentOpen(ref kagent.ObjectRef) {
	switch ref.Kind {
	case kagent.KindAgent, kagent.KindRemoteMCPServer, kagent.KindModelConfig:
		r := ref
		a.kagent.open = &r
		a.kagent.objectScroll = ui.ScrollState{}
	default:
		a.openRef(ref.Kind, ref.Group, ref.Namespace, ref.Name)
	}
}

func (a *App) kagentShowProblems(tab string) {
	v := a.kagent
	v.tab, v.query = tab, ""
	v.problems[tab] = true
}

func (a *App) kagentOverview(c *ui.Context, tk *theme.Tokens, w kagentWorkspace) {
	v := a.kagent
	ui.Scroll(c.Key("kagent-overview")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			a.kagentKPIs(c, tk, w)
			title := "Needs attention · " + kagentCount(w.Counts.Findings) + " configuration " + pluralWord(w.Counts.Findings, "finding", "findings") +
				" in " + plural(w.Counts.Groups.N, "group", "groups")
			if w.Counts.Groups.Incomplete {
				title += " (grouping incomplete)"
			}
			card(c, tk, title, func() { a.kagentAttention(c, tk, w, nil) })
			card(c, tk, "Agents", func() {
				ui.Text(c, "The latest change and the revision new sessions run are separate facts.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				a.kagentAgents(c, tk, w, true)
			})
		})
	})
}

func (a *App) kagentKPIs(c *ui.Context, tk *theme.Tokens, w kagentWorkspace) {
	type kpi struct {
		label, value string
		details      []kpiLine
		tone         Tone
		open         func()
	}
	bound := ""
	if w.Counts.Agents.LowerBound {
		bound = "≥"
	}
	agents := kpi{label: "Agents", value: "Unknown", open: func() { a.kagent.tab, a.kagent.query = kagentTabAgents, "" }}
	if !w.unread("agents") {
		st := w.Counts.AgentsByLatestChange
		agents.value = kagentCount(w.Counts.Agents)
		agents.details = append(agents.details, kpiLine{fmt.Sprintf("%s%d prepared", bound, st["prepared"]), ToneNeutral})
		blocked := fmt.Sprintf("%s%d blocked", bound, st["blocked"])
		if st["failed"] > 0 {
			blocked += fmt.Sprintf(" · %s%d failed", bound, st["failed"])
		}
		tone := ToneNeutral
		if st["blocked"] > 0 || st["failed"] > 0 {
			tone = ToneUnhealthy
		}
		agents.details = append(agents.details, kpiLine{blocked, tone})
		if st["preparing"] > 0 {
			agents.details = append(agents.details, kpiLine{fmt.Sprintf("%s%d processing", bound, st["preparing"]), ToneNeutral})
		}
		for _, s := range slices.Sorted(maps.Keys(st)) {
			if n := st[s]; n > 0 && !slices.Contains([]string{"prepared", "blocked", "failed", "preparing"}, s) {
				agents.details = append(agents.details, kpiLine{fmt.Sprintf("%s%d %s", bound, n, strings.ToLower(kagentChangeText(s))), ToneNeutral})
			}
		}
	}
	servers := kpi{label: "Failing MCP servers", value: "Unknown", open: func() { a.kagentShowProblems(kagentTabServers) }}
	if !w.unread("mcpServers") {
		servers.value = kagentCount(w.Counts.MCPServersFailing)
		if !w.Counts.MCPServers.LowerBound {
			servers.value += " of " + kagentCount(w.Counts.MCPServers)
		}
		if w.Counts.MCPServersFailing.N > 0 {
			servers.tone = ToneDegraded
		}
	}
	models := kpi{label: "Models with credential problems", value: "Unknown", open: func() { a.kagentShowProblems(kagentTabModels) }}
	if !w.unread("models") {
		bad := map[string]bool{}
		for _, f := range w.Findings {
			if f.Reason == kagent.ReasonAPIKeySecretMissing {
				bad[f.Subject.Key()] = true
			}
		}
		models.value = kagentCount(kagent.Count{N: len(bad), LowerBound: w.Counts.Models.LowerBound})
		if !w.Counts.Models.LowerBound {
			models.value += " of " + kagentCount(w.Counts.Models)
		}
		if len(bad) > 0 {
			models.tone = ToneDegraded
		}
	}
	sessions := kpi{label: "Attributed sessions", value: "Unknown"}
	switch s := a.kagent.sessions; {
	case s.ok:
		mark := ""
		if s.data.partial() {
			mark = "≥"
		}
		total, crashed := 0, 0
		for _, r := range s.data.Rows {
			total += r.Sessions.Total
			crashed += r.Crashed
		}
		sessions.value = fmt.Sprintf("%s%d", mark, total)
		tone := ToneNeutral
		if crashed > 0 {
			tone = ToneUnhealthy
		}
		sessions.details = []kpiLine{{fmt.Sprintf("%s%d crashed", mark, crashed), tone}}
	case s.err != nil:
		sessions.details = []kpiLine{{kagentSessionsUnavailable(s.err), ToneNeutral}}
	default:
		sessions.details = []kpiLine{{"Reading sessions from Agent Substrate…", ToneNeutral}}
	}
	kpis := []kpi{agents, servers, models, sessions}
	ui.Grid(c).Columns(len(kpis)).Gap(12).Children(func() {
		for i, k := range kpis {
			body := func() {
				ui.Text(c, k.label).TextColor(tk.TextSecondary)
				ui.Text(c, k.value).FontSize(26).Bold().TextColor(toneText(tk, k.tone))
				for _, d := range k.details {
					color := tk.TextTertiary
					if d.tone != ToneNeutral {
						color = toneText(tk, d.tone)
					}
					ui.Text(c, d.text).FontSize(tk.FontSizeSM).TextColor(color).Center()
				}
			}
			if k.open == nil {
				ui.Column(c.Key(fmt.Sprint("kpi", i))).Gap(4).Padding(16).AlignItems(ui.Center).Justify(ui.Center).Radius(tk.BorderRadiusLG).
					Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(body)
				continue
			}
			if ui.ButtonBase(c.Key(fmt.Sprint("kpi", i))).Label(k.label).Column().Gap(4).Padding(16).Radius(tk.BorderRadiusLG).
				Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(body).Clicked() {
				k.open()
			}
		}
	})
}

// kagentAttention lists the finding groups; with agent set, only those that
// concern it.
func (a *App) kagentAttention(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, agent *kagent.ObjectRef) {
	v := a.kagent
	att := w.attention(agent)
	if len(att.active) == 0 && len(att.unused) == 0 {
		switch {
		case agent != nil:
			ui.Text(c, "Nothing concerning this Agent needs attention.").TextColor(tk.TextSecondary)
		case w.Counts.Findings.LowerBound:
			ui.Text(c, "Nothing in what Radar can read needs attention.").TextColor(tk.TextSecondary)
		default:
			ui.Text(c, "Nothing needs attention.").TextColor(tk.TextSecondary)
		}
		return
	}
	byID := w.findingByID()
	folded := w.foldedUnder()
	readings := w.readings()
	for _, g := range att.active {
		a.kagentGroup(c.Key("g:"+g.ID), tk, g, byID, folded, readings, agent)
	}
	if len(att.unused) == 0 {
		return
	}
	note := "no Agent uses — may be staged"
	if att.unusedBound {
		note = "no Agent consumers seen — may be staged"
	}
	head := ui.ButtonBase(c.Key("unused")).Label(att.unusedLabel).Row().Gap(8).PaddingY(6).AlignItems(ui.Center)
	head.Children(func() {
		chevron := lucide.ChevronRight
		if v.unused {
			chevron = lucide.ChevronDown
		}
		ui.Icon(c, chevron()).FontSize(16).TextColor(tk.TextTertiary)
		ui.Text(c, att.unusedLabel).Bold()
		ui.Text(c, note).TextColor(tk.TextTertiary)
	})
	if head.Clicked() {
		v.unused = !v.unused
	}
	if v.unused {
		for _, g := range att.unused {
			a.kagentGroup(c.Key("u:"+g.ID), tk, g, byID, folded, readings, agent)
		}
	}
}

func (a *App) kagentGroup(c *ui.Context, tk *theme.Tokens, g kagent.AttentionGroup, byID map[string]kagent.ObjectFinding,
	folded map[string][]kagent.ObjectFinding, readings map[string]kagent.ReadingView, agent *kagent.ObjectRef) {
	ui.Column(c).Gap(8).PaddingY(4).Children(func() {
		if g.Secret != nil && (agent == nil || len(g.Findings) > 1) {
			label := "API key Secret"
			if len(g.Findings) > 1 {
				label = "Shared API key Secret"
			}
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, label+":").Bold()
				ui.Text(c, g.Secret.NamespacedName()).TextColor(tk.TextSecondary).Selectable()
			})
		}
		for _, id := range g.Findings {
			f, ok := byID[id]
			if !ok {
				continue
			}
			a.kagentFinding(c.Key(id), tk, f, g.Severity, folded[id], readings, agent)
		}
	})
}

func (a *App) kagentFinding(c *ui.Context, tk *theme.Tokens, f kagent.ObjectFinding, severity kagent.Severity,
	folded []kagent.ObjectFinding, readings map[string]kagent.ReadingView, agent *kagent.ObjectRef) {
	tone := ToneDegraded
	if severity == kagent.SeverityCritical || f.Severity == kagent.SeverityCritical {
		tone = ToneUnhealthy
	}
	var messages []string
	add := func(m string) {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(messages, m) {
			messages = append(messages, m)
		}
	}
	add(kagentRawMessage(f, readings))
	for _, fo := range folded {
		add(readings[fo.Subject.Key()].Message)
	}
	ui.Row(c).Gap(10).AlignItems(ui.Start).Padding(10).Radius(tk.BorderRadiusLG).Background(tk.FillQuaternary).Children(func() {
		ui.Box(c).Width(8).Height(8).Radius(4).MarginTop(6).Shrink(0).Background(cnpgToneColor(tk, tone))
		ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				if agent == nil || f.Subject != *agent {
					a.kagentName(c.Key("subject"), tk, f.Subject, true)
				}
				ui.Text(c, kagentFindingTitle(f)).Bold()
			})
			ui.Text(c, kagentFindingDetail(f)).TextColor(tk.TextSecondary).Selectable()
			if f.Action != "" {
				ui.Text(c, "Next: "+f.Action).FontSize(tk.FontSizeSM).Selectable()
			}
			if len(messages) > 0 {
				msg := strings.Join(messages, "\n")
				first, _, _ := strings.Cut(msg, "\n")
				el := ui.Text(c, "kagent: "+first).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).SingleLine().Selectable()
				if first != msg || len(first) > 120 {
					el.Tooltip(msg)
				}
			}
			if im := f.Affects; im != nil && im.Count > 0 {
				ui.Text(c, "Affects "+kagentConsumers(*im)+":").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				ui.Row(c).Gap(14).Wrap().Children(func() {
					for i, x := range im.Agents {
						if i == 8 {
							break
						}
						effect := kagentEffectText(x.Effect)
						if slices.ContainsFunc(folded, func(fo kagent.ObjectFinding) bool {
							return fo.Subject == x.Agent && fo.Reason == kagent.ReasonNoPreparedRevision
						}) {
							effect += " · no session can start"
						}
						ui.Row(c.Key(x.Agent.Key())).Gap(6).AlignItems(ui.Center).Children(func() {
							a.kagentName(c, tk, x.Agent, false)
							ui.Text(c, x.Agent.Namespace+" · "+effect).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
						})
					}
				})
				if im.Count > 8 {
					ui.Text(c, fmt.Sprintf("and %d more Agents.", im.Count-8)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			}
		})
	})
}

// kagentName is an object's name as a link to its page.
func (a *App) kagentName(c *ui.Context, tk *theme.Tokens, ref kagent.ObjectRef, withKind bool) {
	label := ref.Name
	if withKind {
		label = ref.Kind + " " + ref.NamespacedName()
	}
	if ui.ButtonBase(c.Key("name:" + ref.Key())).Label(label).AlignSelf(ui.Start).Children(func() {
		ui.Text(c, label).SingleLine().TextColor(tk.Link)
	}).Clicked() {
		a.kagentOpen(ref)
	}
}

func (a *App) kagentListToolbar(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, tab string) {
	v := a.kagent
	var total, problems int
	var partial bool
	noun := ""
	switch tab {
	case kagentTabAgents:
		_, total, problems = v.shownAgents(w, false)
		partial, noun = w.Counts.Agents.LowerBound, "Agents"
	case kagentTabServers:
		_, total, problems = v.shownServers(w)
		partial, noun = w.Counts.MCPServers.LowerBound, "MCP servers"
	case kagentTabModels:
		_, total, problems = v.shownModels(w)
		partial, noun = w.Counts.Models.LowerBound, "models"
	}
	count := func(n int) string {
		if partial && n == 0 {
			return ""
		}
		return " " + kagentCount(kagent.Count{N: n, LowerBound: partial})
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		chip := func(key, label string, on bool, pick func()) {
			if ui.ButtonBase(c.Key(key)).Padding(4, 10).Radius(tk.BorderRadiusSM).
				Background(map[bool]ui.Color{true: tk.FillSecondary, false: tk.FillQuaternary}[on]).Children(func() {
				ui.Text(c, label).FontSize(tk.FontSizeSM)
			}).Clicked() {
				pick()
			}
		}
		chip("all", "All"+count(total), !v.problems[tab], func() { v.problems[tab] = false })
		chip("problems", "Problems"+count(problems), v.problems[tab], func() { v.problems[tab] = true })
		ui.Box(c).Grow(1)
		ui.Box(c.Key("search")).Width(220).Children(func() {
			field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Search " + noun})
		})
	})
}

// kagentEmpty says why a list is empty: nothing there, nothing readable, or
// nothing matching the search.
func kagentEmpty(c *ui.Context, w kagentWorkspace, key, noun, query string) {
	cov := w.coverage(key)
	desc := "There are no " + noun + " in the namespaces shown."
	switch {
	case strings.TrimSpace(query) != "" && cov.State == "full":
		desc = "No " + noun + " match your search."
	case strings.TrimSpace(query) != "" && cov.State == "partial":
		desc = "No " + noun + " match in what Radar could read."
	case cov.State != "full":
		desc = sentence(coverageGap(cov, noun, ""))
	}
	ui.Box(c).Grow(1).MinHeight(120).Center().Children(func() {
		display.Empty(c, display.EmptyProps{Icon: lucide.Bot(), Title: "No " + noun, Description: desc})
	})
}

func (a *App) kagentAgents(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, overview bool) {
	v := a.kagent
	rows, _, _ := v.shownAgents(w, overview)
	if len(rows) == 0 {
		kagentEmpty(c, w, "agents", "Agents", v.query)
		return
	}
	cols := []ui.TableColumn{
		{Title: "Agent", MinWidth: 180},
		{Title: "Latest change", Width: 150},
		{Title: "New sessions run", Width: 140},
		{Title: "Model", MinWidth: 170},
		{Title: "MCP servers", Width: 170},
		{Title: "Sessions", Width: 130},
		{Title: "Namespace", Width: 130},
	}
	v.agentTable.Selected = &v.agentSel
	v.agentTable.Key = func(i int) any { return rows[i].Ref.Key() }
	before := v.agentSel
	table := func() ui.Element {
		return ui.Table(c, webTable(c, &v.agentTable), webCols(cols), len(rows), func(row, col int) {
			x := rows[row]
			switch col {
			case 0:
				ui.Column(c).Children(func() {
					ui.Text(c, x.Ref.Name).SingleLine().TruncateMiddle().Tooltip(x.Ref.Name)
					if x.Description != "" {
						ui.Text(c, x.Description).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Tooltip(x.Description)
					}
				})
			case 1:
				ui.Box(c).Shrink(0).Children(func() {
					statusTag(c, kagentChangeText(x.LatestChange.State), kagentTone(x.Reading.Tone))
				}).Tooltip(orDefault(x.Reading.Summary, x.Reading.Text))
			case 2:
				ui.Text(c, kagentRevision(x.NewSessionsRevision)).SingleLine().TextColor(tk.TextSecondary).Tooltip(x.NewSessionsRevision)
			case 3:
				name, state := kagentAgentModel(x)
				ui.Column(c).Children(func() {
					ui.Text(c, name).SingleLine().TruncateMiddle()
					if state != "" {
						ui.Text(c, state).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
					}
				})
			case 4:
				ui.Column(c).Children(func() {
					s := x.MCPServers
					text := fmt.Sprintf("%d declared", s.Declared)
					if x.Incomplete {
						text = "≥" + text
					}
					if s.Failing > 0 {
						text += fmt.Sprintf(" · %d failing", s.Failing)
					}
					ui.Text(c, text).SingleLine().TextColor(map[bool]ui.Color{true: tk.Warning, false: tk.Text}[s.Failing > 0])
					var more []string
					for _, p := range []struct {
						n     int
						label string
					}{{s.Unread, "unread"}, {s.Absent, "absent"}, {s.NotPermitted, "not permitted"}} {
						if p.n > 0 {
							more = append(more, fmt.Sprintf("%d %s", p.n, p.label))
						}
					}
					if len(more) > 0 {
						ui.Text(c, strings.Join(more, " · ")).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
					}
				})
			case 5:
				a.kagentSessionCell(c, tk, x.Ref)
			case 6:
				ui.Text(c, x.Ref.Namespace).SingleLine().TextColor(tk.TextSecondary)
			}
		})
	}
	if overview {
		ui.Box(c).Height(float32(min(48+44*len(rows), 440))).Children(func() { table().Fill() })
	} else {
		table().Grow(1).Basis(0).MinHeight(0)
	}
	if v.agentSel != before && v.agentSel >= 0 && v.agentSel < len(rows) {
		a.kagentOpen(rows[v.agentSel].Ref)
		v.agentSel = -1
	}
}

// kagentAgentModel is the Agent's model and, beneath it, why it could not be
// read or how kagent reads it.
func kagentAgentModel(x kagent.AgentView) (name, state string) {
	m := x.Model
	if m == nil {
		if x.Incomplete {
			return "Not fully read", ""
		}
		return "No model declared", ""
	}
	switch {
	case m.State == "notPermitted":
		state = "Not permitted by allowedNamespaces"
	case m.State == "unread" && m.Unread == "denied":
		state = "Unread · needs list modelconfigs in " + m.Ref.Namespace
	case m.State == "unread":
		state = "Unread · " + m.Unread
	case m.Reading != nil:
		state = kagentModelStatus(*m.Reading)
	case m.State == "absent":
		state = "Absent"
	default:
		state = "Present"
	}
	return m.Ref.Name, state
}

func (a *App) kagentSessionCell(c *ui.Context, tk *theme.Tokens, ref kagent.ObjectRef) {
	s := a.kagent.sessions
	if !s.ok {
		text := "Reading…"
		if s.err != nil {
			text = "Unknown"
		}
		el := ui.Text(c, text).SingleLine().TextColor(tk.TextTertiary)
		if s.err != nil {
			el.Tooltip(kagentSessionsUnavailable(s.err))
		}
		return
	}
	r, ok := s.data.row(ref)
	if !ok {
		ui.Text(c, "Unknown").SingleLine().TextColor(tk.TextTertiary).Tooltip("No summary for this Agent in what Radar could read.")
		return
	}
	mark := ""
	if !r.Complete {
		mark = "≥"
	}
	ui.Column(c).Children(func() {
		ui.Text(c, fmt.Sprintf("%s%d %s", mark, r.Sessions.Total, pluralWord(kagent.Count{N: r.Sessions.Total, LowerBound: !r.Complete}, "session", "sessions"))).SingleLine()
		ui.Text(c, fmt.Sprintf("%s%d crashed", mark, r.Crashed)).SingleLine().FontSize(tk.FontSizeSM).
			TextColor(map[bool]ui.Color{true: tk.Error, false: tk.TextTertiary}[r.Crashed > 0])
	})
}

func (a *App) kagentServers(c *ui.Context, tk *theme.Tokens, w kagentWorkspace) {
	v := a.kagent
	rows, _, _ := v.shownServers(w)
	sub := "Controller discovery is separate from what a running session can reach."
	if v.problems[kagentTabServers] {
		sub = "Showing servers with discovery problems."
	}
	ui.Text(c, sub).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	if len(rows) == 0 {
		kagentEmpty(c, w, "mcpServers", "MCP servers", v.query)
		return
	}
	cols := []ui.TableColumn{
		{Title: "MCP server", MinWidth: 180},
		{Title: "Status", Width: 220},
		{Title: "Tools offered", Width: 110},
		{Title: "Used by", Width: 170},
		{Title: "Missing tools", MinWidth: 160},
		{Title: "Namespace", Width: 130},
	}
	v.serverTable.Selected = &v.serverSel
	v.serverTable.Key = func(i int) any { return rows[i].Ref.Key() }
	before := v.serverSel
	ui.Table(c, webTable(c, &v.serverTable), webCols(cols), len(rows), func(row, col int) {
		s := rows[row]
		switch col {
		case 0:
			ui.Text(c, s.Ref.Name).SingleLine().TruncateMiddle().Tooltip(s.Ref.Name)
		case 1:
			ui.Box(c).Shrink(0).Children(func() {
				statusTag(c, kagentMCPStatus(s.Reading, s.Failing), kagentTone(s.Reading.Tone))
			}).Tooltip(orDefault(s.Reading.Summary, s.Reading.Text))
		case 2:
			if s.ToolsOfferedKnown {
				ui.Text(c, fmt.Sprint(len(s.ToolsOffered)))
			} else {
				ui.Text(c, "Unknown").TextColor(tk.TextTertiary)
			}
		case 3:
			kagentUsedByCell(c, tk, s.UsedBy)
		case 4:
			switch {
			case !s.ToolsOfferedKnown:
				ui.Text(c, "Unknown").TextColor(tk.TextTertiary)
			case len(s.AskedNotOffered) == 0:
				ui.Text(c, "—").TextColor(tk.TextTertiary).Tooltip("No requested tools were found missing")
			default:
				tools := make([]string, len(s.AskedNotOffered))
				for i, t := range s.AskedNotOffered {
					tools[i] = t.Tool
				}
				ui.Text(c, strings.Join(tools, ", ")).SingleLine().TextColor(tk.Warning).Tooltip(strings.Join(tools, ", "))
			}
		case 5:
			ui.Text(c, s.Ref.Namespace).SingleLine().TextColor(tk.TextSecondary)
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.serverSel != before && v.serverSel >= 0 && v.serverSel < len(rows) {
		a.kagentOpen(rows[v.serverSel].Ref)
		v.serverSel = -1
	}
}

func kagentUsedByCell(c *ui.Context, tk *theme.Tokens, im kagent.Impact) {
	if im.Consumers == "none" {
		ui.Text(c, "—").TextColor(tk.TextTertiary).Tooltip("No Agent uses it")
		return
	}
	ui.Text(c, kagentConsumers(im)).SingleLine().Tooltip(kagentConsumers(im))
}

func (a *App) kagentModels(c *ui.Context, tk *theme.Tokens, w kagentWorkspace) {
	v := a.kagent
	rows, _, _ := v.shownModels(w)
	sub := "Credential references name Secrets and keys; Radar never reads their values."
	if v.problems[kagentTabModels] {
		sub = "Showing models with credential problems."
	}
	ui.Text(c, sub).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	if len(rows) == 0 {
		kagentEmpty(c, w, "models", "models", v.query)
	} else {
		cols := []ui.TableColumn{
			{Title: "ModelConfig", MinWidth: 170},
			{Title: "Status", Width: 200},
			{Title: "Provider / Model", Width: 180},
			{Title: "Credential reference", MinWidth: 200},
			{Title: "Used by", Width: 170},
			{Title: "Namespace", Width: 120},
		}
		v.modelTable.Selected = &v.modelSel
		v.modelTable.Key = func(i int) any { return rows[i].Ref.Key() }
		before := v.modelSel
		ui.Table(c, webTable(c, &v.modelTable), webCols(cols), len(rows), func(row, col int) {
			m := rows[row]
			switch col {
			case 0:
				ui.Text(c, m.Ref.Name).SingleLine().TruncateMiddle().Tooltip(m.Ref.Name)
			case 1:
				ui.Box(c).Shrink(0).Children(func() {
					statusTag(c, kagentModelStatus(m.Reading), kagentTone(m.Reading.Tone))
				}).Tooltip(orDefault(m.Reading.Summary, m.Reading.Text))
			case 2:
				ui.Column(c).Children(func() {
					ui.Text(c, orDefault(m.Provider, "Not reported")).SingleLine()
					ui.Text(c, orDefault(m.Model, "Not reported")).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				})
			case 3:
				ui.Text(c, kagentCredential(m.Credential)).SingleLine().TruncateMiddle().TextColor(tk.TextSecondary).Tooltip(kagentCredential(m.Credential))
			case 4:
				ui.Column(c).Children(func() {
					kagentUsedByCell(c, tk, m.UsedBy)
					if roles := kagentRoles(m.UsedBy); roles != "" {
						ui.Text(c, roles).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Tooltip(roles)
					}
				})
			case 5:
				ui.Text(c, m.Ref.Namespace).SingleLine().TextColor(tk.TextSecondary)
			}
		}).Grow(1).Basis(0).MinHeight(0)
		if v.modelSel != before && v.modelSel >= 0 && v.modelSel < len(rows) {
			a.kagentOpen(rows[v.modelSel].Ref)
			v.modelSel = -1
		}
	}
	if len(w.ModelProviders) == 0 && w.coverage("modelProviders").State == "notInstalled" {
		return
	}
	card(c, tk, "Model providers", func() {
		ui.Text(c, "kagent 1.0.1 does not report ModelProviderConfig status.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		if len(w.ModelProviders) == 0 {
			ui.Text(c, sentence(coverageGap(w.coverage("modelProviders"), "ModelProviderConfigs", ""))).TextColor(tk.TextSecondary)
			if w.coverage("modelProviders").State == "full" {
				ui.Text(c, "None in the namespaces shown.").TextColor(tk.TextSecondary)
			}
			return
		}
		provs := w.ModelProviders
		cols := []ui.TableColumn{{Title: "ModelProviderConfig", MinWidth: 180}, {Title: "Provider", Width: 160}, {Title: "Status", Width: 160}, {Title: "Namespace", Width: 140}}
		v.provTable.Selected = &v.providerSel
		v.provTable.Key = func(i int) any { return provs[i].Ref.Key() }
		before := v.providerSel
		ui.Box(c).Height(float32(min(48+36*len(provs), 260))).Children(func() {
			ui.Table(c, webTable(c, &v.provTable), webCols(cols), len(provs), func(row, col int) {
				p := provs[row]
				switch col {
				case 0:
					ui.Text(c, p.Ref.Name).SingleLine().TruncateMiddle()
				case 1:
					ui.Text(c, orDefault(p.Provider, "Not reported")).SingleLine().TextColor(tk.TextSecondary)
				case 2:
					text := p.Reading.Text
					if p.Reading.State == kagent.StateNotReported {
						text = "Not reported"
					}
					ui.Text(c, text).SingleLine().TextColor(tk.TextSecondary)
				case 3:
					ui.Text(c, p.Ref.Namespace).SingleLine().TextColor(tk.TextSecondary)
				}
			}).Fill()
		})
		if v.providerSel != before && v.providerSel >= 0 && v.providerSel < len(provs) {
			p := provs[v.providerSel].Ref
			a.openRef(p.Kind, p.Group, p.Namespace, p.Name)
			v.providerSel = -1
		}
	})
}

// kagentRoles breaks a model's consumers down by role, unless every one
// uses it as its own model.
func kagentRoles(im kagent.Impact) string {
	if len(im.ByRole) == 0 || len(im.ByRole) == 1 && im.ByRole["model"] == im.Count {
		return ""
	}
	mark := ""
	if im.LowerBound {
		mark = "≥"
	}
	var parts []string
	for _, r := range slices.Sorted(maps.Keys(im.ByRole)) {
		parts = append(parts, fmt.Sprintf("%s: %s%d", kagentRoleText(r), mark, im.ByRole[r]))
	}
	return strings.Join(parts, " · ")
}

// kagentObjectPage is one Agent, MCP server or model, from the workspace's
// own reading of it; Open shows the whole object.
func (a *App) kagentObjectPage(c *ui.Context, tk *theme.Tokens) {
	v := a.kagent
	w := v.ws.data
	ref := *v.open
	pageHeader(c, tk, ref.Name, ref.Kind+" · namespace "+ref.Namespace, v.ws.loading, func() {
		if action.Button(c.Key("kagent-yaml"), "Open "+ref.Kind, action.ButtonProps{Size: theme.Small}).Clicked() {
			a.openRef(ref.Kind, ref.Group, ref.Namespace, ref.Name)
		}
		if action.Button(c.Key("kagent-back"), "Back to kagent", action.ButtonProps{Size: theme.Small}).Clicked() {
			v.open = nil
		}
	})
	ui.Scroll(c.Key("kagent-object:" + ref.Key())).TrackScroll(&v.objectScroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			switch ref.Kind {
			case kagent.KindAgent:
				if x, ok := kagentFind(w.Agents, ref, func(x kagent.AgentView) kagent.ObjectRef { return x.Ref }); ok {
					a.kagentAgentPage(c, tk, w, x)
					return
				}
			case kagent.KindRemoteMCPServer:
				if s, ok := kagentFind(w.MCPServers, ref, func(x kagent.MCPServerView) kagent.ObjectRef { return x.Ref }); ok {
					a.kagentServerPage(c, tk, w, s)
					return
				}
			case kagent.KindModelConfig:
				if m, ok := kagentFind(w.Models, ref, func(x kagent.ModelView) kagent.ObjectRef { return x.Ref }); ok {
					a.kagentModelPage(c, tk, w, m)
					return
				}
			}
			display.Empty(c, display.EmptyProps{Icon: lucide.Bot(), Title: "Not in what Radar read",
				Description: "This " + ref.Kind + " is outside the namespaces shown, or Radar could not read it. Open it to read it directly."})
		})
	})
}

func kagentFind[T any](rows []T, ref kagent.ObjectRef, key func(T) kagent.ObjectRef) (T, bool) {
	for _, r := range rows {
		if key(r) == ref {
			return r, true
		}
	}
	var zero T
	return zero, false
}

func kagentFacts(c *ui.Context, tk *theme.Tokens, rows func(row func(label string, value func()))) {
	rows(func(label string, value func()) {
		ui.Row(c.Key("fact:" + label)).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Text(c, label).Width(160).Shrink(0).TextColor(tk.TextSecondary)
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(value)
		})
	})
}

func kagentReading(c *ui.Context, tk *theme.Tokens, r kagent.ReadingView, text string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		statusTag(c, text, kagentTone(r.Tone))
		src := "kagent"
		if r.Condition != "" {
			src += " · " + r.Condition
		}
		ui.Text(c, src).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	})
	if r.Summary != "" && r.Summary != text {
		ui.Text(c, r.Summary).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
	}
}

func (a *App) kagentAgentPage(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, x kagent.AgentView) {
	card(c, tk, "At a glance", func() {
		kagentFacts(c, tk, func(row func(string, func())) {
			row("Latest change", func() {
				kagentReading(c, tk, x.Reading, kagentChangeText(x.LatestChange.State))
				if x.LatestChange.Message != "" {
					ui.Text(c, x.LatestChange.Message).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Selectable()
				}
			})
			row("New sessions run", func() {
				ui.Text(c, kagentRevision(x.NewSessionsRevision)).Selectable().Tooltip(x.NewSessionsRevision)
				if x.DesiredRevision != "" && x.DesiredRevision != x.NewSessionsRevision {
					ui.Text(c, "Latest change: "+kagentRevision(x.DesiredRevision)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			})
			row("Model", func() {
				name, state := kagentAgentModel(x)
				if x.Model != nil {
					a.kagentName(c, tk, x.Model.Ref, false)
				} else {
					ui.Text(c, name).TextColor(tk.TextSecondary)
				}
				if state != "" {
					ui.Text(c, state).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			})
			row("Sessions", func() { a.kagentSessionCell(c, tk, x.Ref) })
			if x.Description != "" {
				row("Description", func() { ui.Text(c, x.Description).Selectable() })
			}
			if x.HarnessType != "" {
				row("Harness", func() { ui.Text(c, x.HarnessType+" runtime") })
			}
			if !x.Created.IsZero() {
				row("Created", func() { ui.Text(c, ago(x.Created)).Tooltip(localTime(x.Created)) })
			}
		})
		if len(x.Cycle) > 0 {
			ui.Text(c, "Subagent cycle: "+strings.Join(x.Cycle, " → ")).TextColor(tk.Warning).Selectable()
		}
		if x.Incomplete {
			ui.Text(c, "Radar could not read all of this Agent's configuration; counts are lower bounds.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
	})
	card(c, tk, "Needs attention", func() { a.kagentAttention(c, tk, w, &x.Ref) })
	card(c, tk, "Configuration of the latest change", func() {
		if len(x.References) == 0 {
			ui.Text(c, "It declares no references.").TextColor(tk.TextSecondary)
			return
		}
		for i, r := range x.References {
			a.kagentReference(c.Key(fmt.Sprint("ref", i)), tk, w, r)
		}
	})
	if len(x.ToolsNotOffered) > 0 {
		card(c, tk, "Tools asked but not offered", func() {
			for i, t := range x.ToolsNotOffered {
				ui.Row(c.Key(fmt.Sprint("tno", i))).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, t.Tool).TextColor(tk.Warning).Selectable()
					ui.Text(c, "from").TextColor(tk.TextTertiary)
					a.kagentName(c, tk, t.Server, false)
				})
			}
		})
	}
}

// kagentReference is one object the Agent's latest change names, with how
// Radar reads it.
func (a *App) kagentReference(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, r kagent.Reference) {
	t := r.Target
	state, tone := "Present", ToneNeutral
	switch r.State {
	case "absent":
		state, tone = "Absent", ToneUnhealthy
	case "notPermitted":
		state, tone = "Not permitted by allowedNamespaces", ToneUnhealthy
	case "declared":
		state = "Declared · not read here"
	case "unread":
		state = "Unread"
		switch {
		case r.Unread == "denied":
			state += " · no access"
		case r.Unread != "":
			state += " · " + r.Unread
		}
	default:
		if r.Reading != nil {
			tone = kagentTone(r.Reading.Tone)
			switch t.Kind {
			case kagent.KindModelConfig:
				state = kagentModelStatus(*r.Reading)
			case kagent.KindRemoteMCPServer:
				failing := false
				if s, ok := kagentFind(w.MCPServers, t, func(x kagent.MCPServerView) kagent.ObjectRef { return x.Ref }); ok {
					failing = s.Failing
				}
				state = kagentMCPStatus(*r.Reading, failing)
			default:
				state = r.Reading.Text
			}
		} else if t.Kind == kagent.KindHarness {
			state = "kagent reports no status for Harnesses"
		}
	}
	ui.Row(c).Gap(12).AlignItems(ui.Start).PaddingY(4).Children(func() {
		ui.Text(c, kagentRoleText(r.Role)).Width(160).Shrink(0).TextColor(tk.TextSecondary)
		ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				a.kagentName(c, tk, t, false)
				statusTag(c, state, tone)
			})
			ui.Text(c, t.Kind+" "+t.NamespacedName()).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			if r.From.Kind != kagent.KindAgent {
				via := r.From.Kind
				if via == kagent.KindAgentTemplate {
					via = "template"
				}
				ui.Text(c, "via "+via+" "+r.From.Name+" · "+r.From.Namespace).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			}
			if r.PolicyUnknown {
				ui.Text(c, "Namespace labels were not read, so whether allowedNamespaces permits this reference is unknown.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			}
			if m, ok := kagentFind(w.Models, t, func(x kagent.ModelView) kagent.ObjectRef { return x.Ref }); ok {
				ui.Text(c, orDefault(m.Provider, "Provider not reported")+" → "+orDefault(m.Model, "Model not reported")+" → "+kagentCredential(m.Credential)).
					FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			}
			if r.Role == "mcpServer" || r.Role == "subagentMcpServer" {
				s, known := kagentFind(w.MCPServers, t, func(x kagent.MCPServerView) kagent.ObjectRef { return x.Ref })
				known = known && s.ToolsOfferedKnown
				asked := "all offered tools"
				var missing []string
				if len(r.Tools) > 0 {
					asked = strings.Join(r.Tools, ", ")
					if known {
						for _, tool := range r.Tools {
							if !slices.Contains(s.ToolsOffered, tool) {
								missing = append(missing, tool)
							}
						}
					}
				}
				ui.Text(c, "Tools asked: "+asked+".").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
				if len(missing) > 0 {
					ui.Text(c, "Not offered: "+strings.Join(missing, ", ")).FontSize(tk.FontSizeSM).TextColor(tk.Warning)
				}
				switch {
				case !known:
					ui.Text(c, "Tools offered: unknown.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				case len(s.ToolsOffered) == 0:
					ui.Text(c, "Tools offered: none.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			}
			if r.Key != "" {
				ui.Text(c, "Key: "+r.Key).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			}
			if r.Fallback {
				ui.Text(c, "Falls back to the Agent model for summarization.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			}
		})
	})
}

func (a *App) kagentServerPage(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, s kagent.MCPServerView) {
	card(c, tk, "At a glance", func() {
		kagentFacts(c, tk, func(row func(string, func())) {
			row("Status", func() { kagentReading(c, tk, s.Reading, kagentMCPStatus(s.Reading, s.Failing)) })
			row("Tools offered", func() {
				if !s.ToolsOfferedKnown {
					ui.Text(c, "Unknown").TextColor(tk.TextTertiary)
					return
				}
				ui.Text(c, fmt.Sprint(len(s.ToolsOffered)))
				if len(s.ToolsOffered) > 0 {
					ui.Text(c, strings.Join(s.ToolsOffered, ", ")).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
				}
			})
			row("Used by", func() { ui.Text(c, kagentConsumers(s.UsedBy)) })
			if s.URL != "" {
				row("URL", func() { ui.Text(c, s.URL).Selectable() })
			}
			if s.Protocol != "" {
				row("Protocol", func() { ui.Text(c, s.Protocol) })
			}
			if len(s.Headers) > 0 {
				row("Header sources", func() {
					for i, h := range s.Headers {
						src := "inline value"
						if h.From != nil {
							src = h.From.Kind + " " + h.From.NamespacedName()
							if h.Key != "" {
								src += " · key " + h.Key
							}
						}
						ui.Text(c.Key(fmt.Sprint("hdr", i)), h.Name+" ← "+src).Selectable()
					}
				})
			}
		})
		if len(s.AskedNotOffered) > 0 {
			ui.Text(c, "Asked but not offered:").Bold()
			for i, t := range s.AskedNotOffered {
				var names []string
				for _, ag := range t.Agents {
					names = append(names, ag.Name)
				}
				ui.Text(c.Key(fmt.Sprint("ano", i)), t.Tool+" · by "+namesAndMore(names, 5)).TextColor(tk.Warning).Selectable()
			}
		}
	})
	card(c, tk, "Findings", func() { a.kagentSubjectFindings(c, tk, w, s.Ref) })
	a.kagentUsedBy(c, tk, w, s.UsedBy, &s)
}

func (a *App) kagentModelPage(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, m kagent.ModelView) {
	card(c, tk, "At a glance", func() {
		kagentFacts(c, tk, func(row func(string, func())) {
			row("Status", func() { kagentReading(c, tk, m.Reading, kagentModelStatus(m.Reading)) })
			row("Credential", func() {
				ui.Text(c, kagentCredential(m.Credential)).Selectable()
				ui.Text(c, "Radar names the Secret and key; it never reads their values.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			})
			row("Provider", func() { ui.Text(c, orDefault(m.Provider, "Not reported")) })
			row("Model", func() { ui.Text(c, orDefault(m.Model, "Not reported")).Selectable() })
			row("Used by", func() {
				ui.Text(c, kagentConsumers(m.UsedBy))
				if roles := kagentRoles(m.UsedBy); roles != "" {
					ui.Text(c, roles).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			})
		})
	})
	card(c, tk, "Findings", func() { a.kagentSubjectFindings(c, tk, w, m.Ref) })
	a.kagentUsedBy(c, tk, w, m.UsedBy, nil)
}

// kagentSubjectFindings lists the findings about one object.
func (a *App) kagentSubjectFindings(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, ref kagent.ObjectRef) {
	readings := w.readings()
	folded := w.foldedUnder()
	n := 0
	for _, f := range w.Findings {
		if f.Subject != ref {
			continue
		}
		n++
		a.kagentFinding(c.Key(f.ID), tk, f, f.Severity, folded[f.ID], readings, &ref)
	}
	if n == 0 {
		ui.Text(c, "kagent reports no problem with it.").TextColor(tk.TextSecondary)
	}
}

// kagentUsedBy is the Agents that use a server or model, with the tools or
// role each uses it for.
func (a *App) kagentUsedBy(c *ui.Context, tk *theme.Tokens, w kagentWorkspace, im kagent.Impact, server *kagent.MCPServerView) {
	card(c, tk, "Used by", func() {
		if len(im.Agents) == 0 {
			ui.Text(c, kagentConsumers(im)).TextColor(tk.TextSecondary)
			return
		}
		for i, x := range im.Agents {
			what := ""
			if server != nil {
				ag, ok := kagentFind(w.Agents, x.Agent, func(v kagent.AgentView) kagent.ObjectRef { return v.Ref })
				if !ok {
					what = "Agent configuration outside this inventory"
				} else {
					var asks []string
					for _, r := range ag.References {
						if r.Target == server.Ref {
							if len(r.Tools) > 0 {
								asks = append(asks, strings.Join(r.Tools, ", "))
							} else {
								asks = append(asks, "All offered tools")
							}
						}
					}
					what = strings.Join(asks, "; ")
				}
			} else {
				roles := make([]string, len(x.Roles))
				for j, r := range x.Roles {
					roles[j] = kagentRoleText(r)
				}
				what = strings.Join(roles, ", ")
			}
			change := "Outside this inventory"
			if ag, ok := kagentFind(w.Agents, x.Agent, func(v kagent.AgentView) kagent.ObjectRef { return v.Ref }); ok {
				change = kagentChangeText(ag.LatestChange.State)
			}
			ui.Row(c.Key(fmt.Sprint("used", i))).Gap(12).AlignItems(ui.Start).PaddingY(4).Children(func() {
				ui.Column(c).Width(220).Shrink(0).Children(func() {
					a.kagentName(c, tk, x.Agent, false)
					ui.Text(c, x.Agent.Namespace).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				})
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, what).Selectable()
					ui.Text(c, kagentEffectText(x.Effect)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				})
				ui.Text(c, change).Width(140).Shrink(0).TextColor(tk.TextSecondary)
			})
		}
		if im.Count > len(im.Agents) {
			at := ""
			if im.LowerBound {
				at = "at least "
			}
			ui.Text(c, fmt.Sprintf("Showing %d of %s%d Agents.", len(im.Agents), at, im.Count)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
	})
}

// kpiLine is one line beneath a card's number, coloured only when it is a
// problem.
type kpiLine struct {
	text string
	tone Tone
}
