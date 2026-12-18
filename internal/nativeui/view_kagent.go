package nativeui

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/kagent"
)

// The kagent workspace's screens
// (web/src/components/kagent/{KagentView,KagentOverview}.tsx).

func (a *App) kagentPage(c *ui.Context, tk *theme.Tokens) {
	v, p := a.kagent, a.pal()
	open := a.settings != nil && a.settings.open
	if v.settingsOpen && !open {
		// The sessions may come through another connection now.
		clear(v.runtime.due)
	}
	v.settingsOpen = open
	c.After(homeStep)
	support := a.kaWorkspaceSupport()
	if !a.switching() && a.kagentInstalled() && support == kaSupported {
		a.kaPollWorkspace()
		if v.showsSessions() {
			a.kaPollRuntime(&v.runtime, a.selectedNamespaces())
		}
	}
	root := ui.Column(c).Fill()
	v.width = root.LayoutBounds().W
	was, narrow := v.wide(), v.narrow()
	root.Draw(func(_ *ui.Painter, r ui.Rect) {
		if was != (r.W >= sbScreenWideAt) || narrow != (r.W < kaCardsAt) {
			c.Invalidate()
		}
	})
	root.Children(func() {
		switch {
		case a.kaLegacyOnly():
			subEmpty(c, p, "kagent workspace requires kagent 1.x",
				"Radar detected the older kagent.dev API. The workspace supports api.kagent.dev, used by kagent 1.x. You can browse the installed resources from the sidebar.",
				func() {
					if a.settingsButton(c, "Open Agents", setSecondary, false) {
						if it, ok := a.catalog.ForRef(kagent.KindAgent, kagentLegacyGroup); ok {
							a.openKind(it)
						}
					}
				})
		case support == kaChecking:
			pgScreenLoading(c, p, "Reading kagent configuration…")
		case support != kaSupported:
			subEmpty(c, p, cond(support == kaUnknown, "Could not check kagent workspace support", "kagent workspace needs a newer Radar"),
				"This Radar keeps the existing Agents list and drawer.",
				func() {
					if a.settingsButton(c, "Open Agents", setSecondary, false) {
						// The generic list: openKind would route back to this workspace.
						if it, ok := a.catalog.ForRef(kagent.KindAgent, kagent.Group); ok {
							a.page = ""
							a.showKind(it)
							a.closeDetail()
						}
					}
				})
		case v.ws.ok && !v.ws.data.Installed, !v.ws.ok && !a.kagentInstalled():
			subEmpty(c, p, "kagent is not installed", "This cluster serves no api.kagent.dev resources.", nil)
		case !v.ws.ok && v.ws.err != nil && !sbScreenStillLoading(v.ws.err):
			subEmpty(c, p, "Could not read kagent", v.ws.err.Error(), nil)
		case !v.ws.ok:
			pgScreenLoading(c, p, "Reading kagent configuration…")
		default:
			a.kaScreen(c, tk, p)
		}
	})
}

// kaCardsAt is the width the Overview's four cards fit in one row at.
const kaCardsAt = 720

func (v *kagentView) wide() bool   { return v.width == 0 || v.width >= sbScreenWideAt }
func (v *kagentView) narrow() bool { return v.width > 0 && v.width < kaCardsAt }

func (v *kagentView) showsSessions() bool {
	return v.tab == kagentTabOverview || v.tab == kagentTabAgents
}

func (a *App) kaScreen(c *ui.Context, tk *theme.Tokens, p *palette) {
	v := a.kagent
	w := &v.ws.data
	ui.Row(c.Key("head")).Padding(16, 16, 12, 16).Gap(8).AlignItems(ui.Center).Shrink(0).MinWidth(0).Children(func() {
		ui.Text(c, "kagent /").FontSize(18).TextColor(p.Text3).SingleLine().Shrink(0)
		ui.Text(c, v.tab).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine().Grow(1).MinWidth(0)
		if a.secondaryButton(c.Key("refresh"), "Refresh") {
			a.loadKagent()
		}
	})
	pgScreenBody(c.Key(v.tab), func() {
		a.kaStale(c.Key("stale-box"), p)
		kaCoverageNotice(c.Key("coverage"), p, w.Coverage)
		switch v.tab {
		case kagentTabAgents:
			a.kaListToolbar(c.Key("bar"), w)
			a.kaAgentsTable(c.Key("agents"), p, w, false)
		case kagentTabServers:
			a.kaListToolbar(c.Key("bar"), w)
			a.kaServersTable(c.Key("servers"), p, w)
		case kagentTabModels:
			a.kaListToolbar(c.Key("bar"), w)
			a.kaModelsTable(c.Key("models"), p, w)
			a.kaProvidersTable(c.Key("providers"), p, w)
		default:
			a.kaOverview(c, tk, p, w)
		}
	})
}

// kaStale says a refresh failed while older answers stay up: the oldest of
// them, where both did.
func (a *App) kaStale(c *ui.Context, p *palette) {
	v := a.kagent
	err, at := v.ws.err, v.wsAt
	if r := &v.runtime; v.showsSessions() && r.read() && r.summary.err != nil && (err == nil || r.at.Before(at)) {
		err, at = r.summary.err, r.at
	}
	if err != nil {
		pgScreenStale(c, p, err, true, at)
	}
}

func (a *App) kaOverview(c *ui.Context, tk *theme.Tokens, p *palette, w *kagentWorkspace) {
	a.kaCards(c.Key("cards"), p, w)
	ui.Column(c.Key("attention")).Gap(8).MinWidth(0).Shrink(0).Children(func() {
		n := w.Counts.Findings
		ui.RichText(c, ui.Span{Text: "Needs attention ", Weight: 600, Color: p.Text},
			ui.Span{Text: "· " + kaCount(n) + " configuration " + pluralWord(n, "finding", "findings") + " in " + plural(w.Counts.Groups.N, "group", "groups") +
				cond(w.Counts.Groups.Incomplete, " (grouping incomplete)", "")}).FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0)
		a.kaFindings(c.Key("findings"), tk, w, nil)
	})
	a.kaAgentsTable(c.Key("agents"), p, w, true)
}

type kaCardLine struct {
	text  string
	level health.Level
}

// kaAgentCard is the Agents by what became of their latest change; nothing
// where none of them could be read.
func kaAgentCard(w *kagentWorkspace) (value string, lines []kaCardLine) {
	if w.unread("agents") {
		return "Unknown", nil
	}
	bound := cond(w.Counts.Agents.LowerBound, "≥", "")
	states := w.Counts.AgentsByLatestChange
	count := func(state string) string { return bound + groupedInt(states[state]) }
	lines = append(lines, kaCardLine{count(kagent.ChangePrepared) + " prepared", health.LevelNeutral})
	bad := kaCardLine{count(kagent.ChangeBlocked) + " blocked", health.LevelNeutral}
	if states[kagent.ChangeFailed] > 0 {
		bad.text += " · " + count(kagent.ChangeFailed) + " failed"
	}
	if states[kagent.ChangeBlocked] > 0 || states[kagent.ChangeFailed] > 0 {
		bad.level = health.LevelUnhealthy
	}
	lines = append(lines, bad)
	if states[kagent.ChangePreparing] > 0 {
		lines = append(lines, kaCardLine{count(kagent.ChangePreparing) + " processing", health.LevelUnknown})
	}
	for _, s := range slices.Sorted(maps.Keys(states)) {
		if states[s] > 0 && !slices.Contains([]string{kagent.ChangePrepared, kagent.ChangeBlocked, kagent.ChangeFailed, kagent.ChangePreparing}, s) {
			lines = append(lines, kaCardLine{count(s) + " " + strings.ToLower(kaChangeText(s)), health.LevelUnknown})
		}
	}
	return kaCount(w.Counts.Agents), lines
}

// kaOf is how many of an inventory, the total only where it is exact.
func kaOf(n, total kagent.Count) string {
	return kaCount(n) + cond(total.LowerBound, "", " of "+kaCount(total))
}

func (w *kagentWorkspace) credentialProblems() kagent.Count {
	bad := map[string]bool{}
	for _, f := range w.Findings {
		if f.Reason == kagent.ReasonAPIKeySecretMissing {
			bad[f.Subject.Key()] = true
		}
	}
	return kagent.Count{N: len(bad), LowerBound: w.Counts.Models.LowerBound}
}

func (a *App) kaCards(c *ui.Context, p *palette, w *kagentWorkspace) {
	value := func(text string, level health.Level) {
		ui.Text(c.Key("value"), text).FontSize(24).FontWeight(600).TextColor(cond(level == "", p.Text, sandboxInk(p, level))).SingleLine()
	}
	card := func(key, label string, open func(), body func()) {
		b := ui.ButtonBase(c.Key(key)).Label(label).Column().Gap(2).Padding(12, 16).Radius(12).AlignItems(ui.Start).Justify(ui.Start).
			Background(p.Surface).Border(1, p.Border).MinWidth(0).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(body)
		if b.Clicked() {
			open()
		}
	}
	about := func(text string) { ui.Text(c.Key("label"), text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0) }
	problems := func(key, label, tab, coverage string, n, total kagent.Count) {
		card(key, label, func() { a.kaShow(tab, true) }, func() {
			if w.unread(coverage) {
				value("Unknown", "")
			} else {
				value(kaOf(n, total), cond(n.N > 0, sandboxAlert, health.Level("")))
			}
			about(label)
		})
	}
	ui.Grid(c).Columns(cond(a.kagent.narrow(), 2, 4)).Gap(12).AlignItems(ui.Stretch).Shrink(0).Children(func() {
		n, lines := kaAgentCard(w)
		card("agents", "Agents", func() { a.kaShow(kagentTabAgents, false) }, func() {
			value(n, "")
			about("Agents")
			for i, l := range lines {
				smallLines(c.Key(i), l.text, sandboxInk(p, l.level)).PaddingTop(cond[float32](i < 2, 2, 0))
			}
		})
		problems("servers", "Failing MCP servers", kagentTabServers, "mcpServers", w.Counts.MCPServersFailing, w.Counts.MCPServers)
		problems("models", "Models with credential problems", kagentTabModels, "models", w.credentialProblems(), w.Counts.Models)
		ui.Column(c.Key("sessions")).Gap(2).Padding(12, 16).Radius(12).AlignItems(ui.Start).Background(p.Surface).Border(1, p.Border).MinWidth(0).Children(func() {
			a.kaSessionsCard(c, p)
		})
	})
}

// kaSessionTotals are the sessions and crashes of the Agents read; known is
// false while nothing was, since none is not zero.
func (r *kaRuntime) totals() (sessions, crashed kagent.Count, known bool) {
	rows := r.rows()
	lower := r.lowerBound()
	for _, x := range rows {
		sessions.N += x.Sessions.Total
		crashed.N += x.Crashed
		lower = lower || !x.Complete
	}
	sessions.LowerBound, crashed.LowerBound = lower, lower
	return sessions, crashed, len(rows) > 0 || r.complete()
}

func (a *App) kaSessionsCard(c *ui.Context, p *palette) {
	r := &a.kagent.runtime
	sessions, crashed, known := r.totals()
	head := ui.ButtonBase(c.Key("attributed")).Label("Attributed sessions in Agent Substrate").Column().Gap(2).AlignItems(ui.Start).Justify(ui.Start).MinWidth(0).Cursor(ui.CursorPointer)
	head.Children(func() {
		n := ui.Text(c, cond(known, kaCount(sessions), "Unknown")).FontSize(24).FontWeight(600).TextColor(p.Text).SingleLine()
		l := ui.Text(c, "Attributed sessions →").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		if head.Hovered() {
			n.Underline().UnderlineOffset(2)
			l.Underline().UnderlineOffset(2)
		}
	})
	if head.Clicked() {
		a.kaShowSessions("agentSession", "")
	}
	if known {
		l := vlScreenLink(c.Key("crashed"), p, kaCount(crashed)+" crashed →", 12).TextColor(cond(crashed.N > 0, p.Error, p.Text2)).Label("Crashed attributed sessions in Agent Substrate")
		if l.Clicked() {
			a.kaShowSessions("agentSession", "crashed")
		}
	} else {
		smallLines(c.Key("why"), r.unavailable(a.selectedNamespaces()), p.Text3)
	}
	if vlScreenLink(c.Key("all"), p, "All kagent sessions →", 12).MarginTop(2).Clicked() {
		a.kaShowSessions("sessions", "")
	}
	kaRuntimeRead(c.Key("read"), p, r)
}

// kaShowSessions lists kagent's actors in Agent Substrate: the attributed ones
// ("agentSession") or every kagent-shaped one ("sessions"), in the atespaces
// the namespace filter names.
func (a *App) kaShowSessions(which, state string) {
	f := map[string]string{"kagent": which}
	if ns := strings.Join(a.selectedNamespaces(), ","); ns != "" {
		f["atespaces"] = ns
	}
	if state != "" {
		f["state"] = state
	}
	a.subShowActors(f)
}
