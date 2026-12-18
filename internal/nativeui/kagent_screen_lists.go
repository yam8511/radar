package nativeui

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/auth"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/kagent"
)

// The workspace's tables (web/src/components/kagent/KagentLists.tsx). Where
// the pane is narrow, secondary facts move under the name they qualify.

func (a *App) kaListToolbar(c *ui.Context, w *kagentWorkspace) {
	v := a.kagent
	var total, problems int
	var all kagent.Count
	noun := v.tab
	switch v.tab {
	case kagentTabAgents:
		_, total, problems = v.shownAgents(w, false)
		all = w.Counts.Agents
	case kagentTabServers:
		_, total, problems = v.shownServers(w)
		all = w.Counts.MCPServers
	case kagentTabModels:
		_, total, problems = v.shownModels(w)
		all, noun = w.Counts.Models, "models"
	}
	// A partial read that found none says nothing.
	count := func(n int) string {
		return cond(all.LowerBound && n == 0, "", kaCount(kagent.Count{N: n, LowerBound: all.LowerBound}))
	}
	ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
		sel := cond(v.problems, 1, 0)
		if a.segments(c.Key("show"), []string{"All", "Problems"}, []string{count(total), count(problems)}, &sel) {
			v.problems = sel == 1
		}
		ui.Box(c.Key("search")).Width(208).Children(func() {
			field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Search " + noun + "…", Size: theme.Small})
		})
	})
}

// kaEmpty is why a list is empty: nothing there, nothing readable, or nothing
// matching the search.
func kaEmpty(w *kagentWorkspace, key, noun, query string) string {
	var cov *integration.KindCoverage
	if x, ok := w.Coverage[key]; ok {
		cov = &x
	}
	if strings.TrimSpace(query) != "" && cov != nil {
		switch cov.State {
		case integration.KindCoverageFull:
			return "No " + noun + " match your search."
		case integration.KindCoveragePartial:
			return "No " + noun + " match in what Radar could read."
		}
	}
	return pgCoverageEmpty(cov, noun)
}

// kaTableMin keeps tool and Secret names, which do not wrap, readable: their
// tables scroll sideways in a narrower pane.
const kaTableMin = 660

// kaTable is a table with what it says of itself over it.
func kaTable(c *ui.Context, p *palette, title, about, empty string, minWidth float32, cols []pgScreenCol, rows []pgScreenRow) {
	ui.Column(c).Gap(8).MinWidth(0).Shrink(0).Children(func() {
		ui.Row(c.Key("about")).GapX(10).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if title != "" {
				ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
			}
			smallLines(c.Key("sub"), about, p.Text3)
		})
		pgScreenSection(c.Key("rows"), p, "", empty, "", minWidth, cols, rows)
	})
}

// kaRow is a row that opens its object; cells the pane has no room for are
// nil.
func (a *App) kaRow(ref kagent.ObjectRef, cells ...func()) pgScreenRow {
	return pgScreenRow{key: ref.Key(), label: "Open " + ref.Kind + " " + ref.NamespacedName(), open: func() { a.kaOpen(ref) },
		cells: slices.DeleteFunc(cells, func(f func()) bool { return f == nil })}
}

// kaWide keeps a cell or column only where the pane shows every one.
func kaWide(wide bool, cell func()) func() {
	if !wide {
		return nil
	}
	return cell
}

func kaCols(cols ...pgScreenCol) []pgScreenCol {
	return slices.DeleteFunc(cols, func(k pgScreenCol) bool { return k.share == 0 })
}

func (a *App) kaAgentsTable(c *ui.Context, p *palette, w *kagentWorkspace, overview bool) {
	v := a.kagent
	wide := v.wide()
	share := func(wideShare, narrowShare float32) float32 { return cond(wide, wideShare, narrowShare) }
	agents, _, _ := v.shownAgents(w, overview)
	namespaces := a.selectedNamespaces()
	var rows []pgScreenRow
	for _, x := range agents {
		change := func() { kaReading(c.Key("change"), p, x.Reading, kaChangeText(x.LatestChange.State)) }
		session := func() {
			ui.Column(c.Key("session")).MinWidth(0).Children(func() { kaSessionValue(c, p, v.runtime.row(x.Ref), &v.runtime, namespaces) })
		}
		revision := kaRevisionText(x.NewSessionsRevision)
		rows = append(rows, a.kaRow(x.Ref,
			func() {
				a.kaName(c, p, x.Ref)
				if x.Description != "" {
					pgScreenSub(c, p, x.Description)
				}
				if wide {
					return
				}
				pgScreenSub(c, p, x.Ref.Namespace)
				ui.Box(c.Key("change-box")).MarginTop(6).MinWidth(0).Children(change)
				ui.RichText(c.Key("revision"), ui.Span{Text: "New sessions: "}, ui.Span{Text: revision, Font: cond(x.NewSessionsRevision != "", fontMono, "")}).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				session()
			},
			kaWide(wide, change),
			kaWide(wide, func() {
				t := smallLines(c, revision, p.Text)
				if x.NewSessionsRevision != "" {
					t.Font(fontMono).Tooltip(x.NewSessionsRevision)
				}
			}),
			func() { a.kaAgentModel(c, p, x) },
			func() { kaAgentServers(c, p, x) },
			kaWide(wide, session),
			kaWide(wide, func() { smallLines(c, x.Ref.Namespace, p.Text) }),
		))
	}
	query := cond(overview, "", v.query)
	kaTable(c, p, cond(overview, "Agents", ""), "The latest change and the revision new sessions run are separate facts.", kaEmpty(w, "agents", "Agents", query), 0,
		kaCols(pgScreenCol{title: "Agent", share: share(20, 38)}, pgScreenCol{title: "Latest change", share: share(14, 0)}, pgScreenCol{title: "New sessions run", share: share(14, 0)},
			pgScreenCol{title: "Model", share: share(17, 34)}, pgScreenCol{title: "MCP servers", share: share(12, 28)}, pgScreenCol{title: "Sessions", share: share(13, 0)},
			pgScreenCol{title: "Namespace", share: share(10, 0)}), rows)
}

// kaModelState is how the Agent's model reads; a grant is what reading it
// needs.
func kaModelState(m *kagent.DependencyState) (string, *auth.Grant) {
	switch {
	case m.State == "notPermitted":
		return "Not permitted by allowedNamespaces", nil
	case m.State == "unread" && m.Unread == integration.KindCoverageDenied:
		return "Unread · needs ", &auth.Grant{Verb: "list", Resource: "modelconfigs", Group: m.Ref.Group, Namespace: m.Ref.Namespace}
	case m.State == "unread":
		return "Unread · " + m.Unread, nil
	case m.Reading != nil:
		return kaModelStatus(*m.Reading), nil
	case m.State == "absent":
		return "Absent", nil
	}
	return "Present", nil
}

func (a *App) kaAgentModel(c *ui.Context, p *palette, x kagent.AgentView) {
	if x.Model == nil {
		pgScreenText(c, cond(x.Incomplete, "Not fully read", "No model declared"), p.Text3)
		return
	}
	a.kaName(c, p, x.Model.Ref)
	text, grant := kaModelState(x.Model)
	if grant != nil {
		kaGrant(c.Key("grant"), p, text, *grant)
		return
	}
	pgScreenSub(c, p, text)
}

func kaServersText(x kagent.AgentView) (head string, subs []string) {
	s := x.MCPServers
	head = cond(x.Incomplete, "≥", "") + groupedInt(s.Declared) + " declared"
	if s.Failing > 0 {
		head += " · " + groupedInt(s.Failing) + " failing"
	}
	for _, n := range []struct {
		n    int
		what string
	}{{s.Unread, " unread"}, {s.Absent, " absent"}, {s.NotPermitted, " not permitted"}} {
		if n.n > 0 {
			subs = append(subs, groupedInt(n.n)+n.what)
		}
	}
	return head, subs
}

func kaAgentServers(c *ui.Context, p *palette, x kagent.AgentView) {
	head, subs := kaServersText(x)
	pgScreenText(c, head, p.Text)
	for _, s := range subs {
		pgScreenSub(c.Key(s), p, s)
	}
}

func kaUsedBy(c *ui.Context, p *palette, im kagent.Impact) {
	if im.Consumers == "none" {
		pgScreenText(c, "—", p.Text3).Tooltip("No Agent uses it")
		return
	}
	pgScreenText(c, kagentConsumers(im), p.Text)
}

func kaUsedByUnder(c *ui.Context, p *palette, im kagent.Impact) {
	none := im.Consumers == "none"
	t := pgScreenSub(c.Key("used"), p, "Used by: "+cond(none, "—", kagentConsumers(im)))
	if none {
		t.Tooltip("No Agent uses it")
	}
}

func (a *App) kaServersTable(c *ui.Context, p *palette, w *kagentWorkspace) {
	v := a.kagent
	wide := v.wide()
	share := func(wideShare, narrowShare float32) float32 { return cond(wide, wideShare, narrowShare) }
	servers, _, _ := v.shownServers(w)
	var rows []pgScreenRow
	for _, s := range servers {
		rows = append(rows, a.kaRow(s.Ref,
			func() {
				a.kaName(c, p, s.Ref)
				if !wide {
					pgScreenSub(c, p, s.Ref.Namespace)
				}
			},
			func() {
				kaReading(c, p, s.Reading, kaMCPStatus(s.Reading, &s.Failing))
				if !wide {
					kaUsedByUnder(c, p, s.UsedBy)
				}
			},
			func() {
				pgScreenText(c, cond(s.ToolsOfferedKnown, groupedInt(len(s.ToolsOffered)), "Unknown"), cond(s.ToolsOfferedKnown, p.Text, p.Text3))
			},
			kaWide(wide, func() { kaUsedBy(c, p, s.UsedBy) }),
			func() {
				switch {
				case !s.ToolsOfferedKnown:
					pgScreenText(c, "Unknown", p.Text)
				case len(s.AskedNotOffered) == 0:
					pgScreenText(c, "—", p.Text).Tooltip("No requested tools were found missing")
				default:
					tools := make([]string, len(s.AskedNotOffered))
					for i, t := range s.AskedNotOffered {
						tools[i] = t.Tool
					}
					pgScreenText(c, strings.Join(tools, ", "), p.Text)
				}
			},
			kaWide(wide, func() { pgScreenText(c, s.Ref.Namespace, p.Text) }),
		))
	}
	about := cond(v.problems, "Showing servers with discovery problems.", "Controller discovery is separate from what a running session can reach.")
	kaTable(c, p, "", about, kaEmpty(w, "mcpServers", "MCP servers", v.query), kaTableMin,
		kaCols(pgScreenCol{title: "MCP server", share: share(20, 27)}, pgScreenCol{title: "Status", share: share(22, 27)}, pgScreenCol{title: "Tools offered", share: share(10, 23)},
			pgScreenCol{title: "Used by", share: share(15, 0)}, pgScreenCol{title: "Missing tools", share: share(21, 23)}, pgScreenCol{title: "Namespace", share: share(12, 0)}), rows)
}

// kaRoles breaks a model's consumers down by role, unless every one uses it as
// its own model.
func kaRoles(im kagent.Impact) string {
	if len(im.ByRole) == 1 && im.ByRole["model"] == im.Count {
		return ""
	}
	var parts []string
	for _, r := range slices.Sorted(maps.Keys(im.ByRole)) {
		parts = append(parts, kagentRoleText(r)+": "+kaCount(kagent.Count{N: im.ByRole[r], LowerBound: im.LowerBound}))
	}
	return strings.Join(parts, " · ")
}

// kaCredential names the Secret and key a model uses; Radar never reads their
// values.
func kaCredential(c *ui.Context, p *palette, cr kagent.Credential) {
	if cr.Secret == nil {
		pgScreenText(c, kagentCredential(cr), p.Text)
		return
	}
	monoLines(c, cr.Secret.NamespacedName(), p.Text)
	monoLines(c.Key("key"), cond(cr.Key != "", "key "+cr.Key, "key not named"), p.Text3)
}

func (a *App) kaModelsTable(c *ui.Context, p *palette, w *kagentWorkspace) {
	v := a.kagent
	wide := v.wide()
	share := func(wideShare, narrowShare float32) float32 { return cond(wide, wideShare, narrowShare) }
	models, _, _ := v.shownModels(w)
	var rows []pgScreenRow
	for _, m := range models {
		rows = append(rows, a.kaRow(m.Ref,
			func() {
				a.kaName(c, p, m.Ref)
				if wide {
					return
				}
				pgScreenSub(c, p, m.Ref.Namespace)
				pgScreenSub(c.Key("model"), p, orDefault(m.Provider, "Provider not reported")+" · "+orDefault(m.Model, "Model not reported"))
				kaUsedByUnder(c, p, m.UsedBy)
			},
			func() { kaReading(c, p, m.Reading, kaModelStatus(m.Reading)) },
			kaWide(wide, func() {
				pgScreenText(c, orDefault(m.Provider, "Not reported"), p.Text)
				pgScreenSub(c, p, orDefault(m.Model, "Not reported"))
			}),
			func() { kaCredential(c, p, m.Credential) },
			kaWide(wide, func() {
				kaUsedBy(c, p, m.UsedBy)
				if roles := kaRoles(m.UsedBy); roles != "" {
					pgScreenSub(c, p, roles)
				}
			}),
			kaWide(wide, func() { pgScreenText(c, m.Ref.Namespace, p.Text) }),
		))
	}
	about := cond(v.problems, "Showing models with credential problems.", "Credential references name Secrets and keys; Radar never reads their values.")
	kaTable(c, p, "", about, kaEmpty(w, "models", "models", v.query), kaTableMin,
		kaCols(pgScreenCol{title: "ModelConfig", share: share(20, 38)}, pgScreenCol{title: "Status", share: share(18, 27)}, pgScreenCol{title: "Provider / Model", share: share(17, 0)},
			pgScreenCol{title: "Credential reference", share: share(20, 35)}, pgScreenCol{title: "Used by", share: share(15, 0)}, pgScreenCol{title: "Namespace", share: share(10, 0)}), rows)
}

func (a *App) kaProvidersTable(c *ui.Context, p *palette, w *kagentWorkspace) {
	var rows []pgScreenRow
	for _, x := range w.ModelProviders {
		rows = append(rows, a.kaRow(x.Ref,
			func() { pgScreenText(c, x.Ref.Name, p.Text) },
			func() { pgScreenText(c, orDefault(x.Provider, "Not reported"), p.Text) },
			func() {
				pgScreenText(c, cond(x.Reading.State == kagent.StateNotReported, "Not reported", x.Reading.Text), p.Text)
			},
			func() { pgScreenText(c, x.Ref.Namespace, p.Text) },
		))
	}
	kaTable(c, p, "Model providers", "kagent 1.0.1 does not report ModelProviderConfig status.", kaEmpty(w, "modelProviders", "ModelProviderConfigs", ""), 0,
		[]pgScreenCol{{title: "ModelProviderConfig", share: 1}, {title: "Provider", share: 1}, {title: "Status", share: 1}, {title: "Namespace", share: 1}}, rows)
}
