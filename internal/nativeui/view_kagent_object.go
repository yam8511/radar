package nativeui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/auth"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/kagent"
)

// The header, the overviews and the spec tab of a kagent object
// (KagentPages.tsx, KagentDetailPage.tsx, host.tsx).

func (a *App) kaObjCrumb(c *ui.Context, p *palette, d *detailState) {
	tab, _ := kaTabOf(d.item)
	link := func(key, label string) bool {
		l := ui.Text(c.Key(key), label).FontSize(13).TextColor(p.Text3).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).SingleLine()
		if l.Hovered() {
			l.TextColor(p.Text).Underline()
		}
		return l.Clicked()
	}
	ui.Row(c.Key("kagent-crumb")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		if link("home", "kagent") {
			a.kaShow(kagentTabOverview, false)
		}
		small(c, "/", p.Text3).FontSize(13)
		if link("list", tab) {
			a.kaShow(tab, false)
		}
		small(c, "/", p.Text3).FontSize(13)
	})
}

func (a *App) kaObjBadge(c *ui.Context, d *detailState) bool {
	if !isKagentObject(d.item) || d.read.Resource == nil {
		return false
	}
	// An Agent's two badges leave its name no room in the drawer's header.
	if d.full || !isKagentAgent(d.item) {
		kaObjBadgeRow(c.Key("status"), d).Justify(ui.End)
	}
	return true
}

func kaObjBadgeRow(c *ui.Context, d *detailState) ui.Element {
	status, sessions := kaObjBadges(d.item.Kind, d.read.Resource, time.Now())
	return ui.Row(c).GapX(6).GapY(4).Wrap().MinWidth(0).Children(func() {
		status.draw(c.Key("change")).Shrink(0)
		if sessions != "" {
			webBadge(c.Key("sessions"), sessions, ToneNeutral).Shrink(0)
		}
	})
}

// kaObjBadgeStrip is an Agent's badges under the drawer's header.
func (a *App) kaObjBadgeStrip(c *ui.Context, d *detailState) {
	if !isKagentAgent(d.item) || d.full || !d.loaded || d.err != nil || d.read.Resource == nil {
		return
	}
	kaObjBadgeRow(c.Key("kagent-badges"), d).Shrink(0).Padding(0, 16, 4, 16)
}

func (a *App) kaObjOverview(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	o := a.kaObj(d)
	isAgent := d.item.Kind == kagent.KindAgent
	if o.loading() {
		pgScreenLoading(c, p, cond(isAgent, "Reading Agent configuration…", "Reading dependency configuration…"))
		return
	}
	cnpgScroll(c, func() {
		box := ui.Column(c.Key("body")).Gap(16).MinWidth(0)
		box.Children(func() {
			a.kaObjStale(c, p, o)
			if isAgent {
				a.kaObjAgent(c, tk, p, d, o)
			} else {
				a.kaObjDependency(c, tk, p, d, o)
			}
			a.objectFactsEnd(c, d)
		})
		o.width = box.LayoutBounds().W
	})
}

func (a *App) kaObjStale(c *ui.Context, p *palette, o *kaObject) {
	var at time.Time
	if o.ws == &a.kagent.ws {
		at = a.kagent.wsAt
	}
	if o.ws.err != nil && o.ws.ok {
		ui.Column(c.Key("stale-config")).MinWidth(0).Children(func() { pgScreenStale(c, p, o.ws.err, true, at) })
	}
	if r := o.runtime; r.summary.err != nil && r.summary.ok {
		ui.Column(c.Key("stale-runtime")).MinWidth(0).Children(func() { pgScreenStale(c, p, r.summary.err, true, r.at) })
	}
}

func kaObjRow(p *palette, label string, f subPoolFact, link string, open func(), more func(c *ui.Context)) pgHARow {
	return subTplRow(label, func(c *ui.Context) {
		ui.Column(c).Gap(6).MinWidth(0).Children(func() {
			subTplFact(c, p, f, cond(open == nil, "", link), open)
			if more != nil {
				more(c.Key("more"))
			}
		})
	})
}

func kaObjText(p *palette, label, text string) pgHARow {
	return subTplRow(label, func(c *ui.Context) {
		ui.Text(c, text).FontSize(13).LineHeight(1.45).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
	})
}

func (a *App) kaObjConditions(c *ui.Context, p *palette, d *detailState) {
	conds := list(kagentShown(d.item.Kind, d.read.Resource), "status", "conditions")
	fold := func() {
		a.pgHAConditionsFold(c, p, d, "kagent-conditions", "kagent conditions", "No status.conditions reported.", conds)
	}
	if !d.full {
		ui.Column(c.Key("conditions")).MinWidth(0).Children(fold)
		return
	}
	cnpgCard(c.Key("conditions"), p, "", nil, fold)
}

// --- An Agent

func (a *App) kaObjAgent(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState, o *kaObject) {
	x, w := o.agent(d)
	if x == nil {
		ui.Column(c.Key("unread")).MinWidth(0).Children(func() {
			subNotice(c, p, "Radar cannot compose this Agent’s workspace from its list read. The individual object reads below use your get access.")
		})
		a.kaObjRenderer(c.Key("renderer"), p, d)
		return
	}
	ref, now := d.kaRef(), time.Now()
	a.kaFindings(c.Key("findings"), tk, w, &ref)

	goTab := func(tab string) func() { return func() { a.subPoolOpen(d, tab) } }
	revision := subPoolFact{text: kaRevisionText(x.NewSessionsRevision), source: "Last revision prepared by kagent", level: health.LevelUnknown}
	if x.NewSessionsRevision != "" {
		revision.level, revision.mono = health.LevelNeutral, true
	}
	var openModel func()
	if x.Model != nil {
		openModel = func() { a.kaOpen(x.Model.Ref) }
	}
	glance := []pgHARow{
		kaObjRow(p, "Latest change", subPoolFact{text: kaChangeText(x.LatestChange.State), source: "Reported by kagent", level: kaLevel(x.Reading.Tone)}, "Revisions", goTab(tabKagentRevisions), nil),
		kaObjRow(p, "New sessions run", revision, "Revisions", goTab(tabKagentRevisions), nil),
		kaObjRow(p, "Model", kaObjModelFact(x, w), "Model", openModel, nil),
		kaObjRow(p, "Tools", kaObjToolsFact(x, w), "MCP servers", func() { a.kaShow(kagentTabServers, false) }, nil),
		kaObjRow(p, "Sessions", kaObjSessionsFact(ref, o.runtime, now), "Sessions", goTab(tabKagentSessions), nil),
	}
	if x.NewSessionsRevision != "" {
		row := o.runtime.row(ref)
		var openPool func()
		if row != nil && len(row.Placement.Pools) > 0 && a.substrateInstalled() {
			pool := row.Placement.Pools[0]
			openPool = func() { a.subOpenPool(pool.Namespace, pool.Name) }
		}
		glance = append(glance, kaObjRow(p, "Placement", kaObjPlacementFact(row), "Worker pool", openPool, nil))
	}
	glance = append(glance, kaObjRow(p, "Conversation outcomes", subPoolFact{text: "Not visible to Radar", level: health.LevelUnknown}, "", nil, nil))

	a.pgHABlocks(c, p, d.full, []pgHABlock{
		{Title: "At a glance", Rows: glance},
		{Title: "Configuration of the latest change" + kaObjChangeSuffix(x.LatestChange.State), Draw: func(c *ui.Context) { a.kaObjConfiguration(c, p, d, o, x, w) }},
		{Title: "About", Rows: a.kaObjAgentAbout(p, d, o, x, now)},
	})
	a.kaObjConditions(c, p, d)
}

func (a *App) kaObjConfiguration(c *ui.Context, p *palette, d *detailState, o *kaObject, x *kagent.AgentView, w *kagentWorkspace) {
	ui.Column(c).Gap(12).MinWidth(0).Children(func() {
		if x.LatestChange.State != "prepared" && x.NewSessionsRevision != "" {
			pgHASmall(c.Key("still"), "New sessions still run revision "+kaRevisionText(x.NewSessionsRevision)+", prepared before this change. The configuration below describes the latest change; Radar does not reconstruct that prepared revision’s configuration.", p.Text2).Selectable()
		}
		if x.Incomplete {
			ui.Column(c.Key("incomplete")).MinWidth(0).Children(func() {
				subNotice(c, p, "Some declared references were not read or the template traversal reached its limit. The chain below is incomplete.")
			})
		}
		rows := make([]pgHARow, len(x.References))
		for i, r := range x.References {
			rows[i] = subTplRow(kagentRoleText(r.Role), func(c *ui.Context) { a.kaObjReferenceLine(c, p, d, o, r, w) })
		}
		if len(rows) > 0 {
			ui.Column(c.Key("references")).MinWidth(0).Children(func() { a.pgHARows(c, p, rows) })
		} else {
			ui.Text(c.Key("none"), cond(x.Incomplete, "References could not be read.", "No references declared.")).FontSize(13).TextColor(p.Text3).Wrap().MinWidth(0)
		}
		if x.Incomplete {
			a.pgHAFold(c.Key("individual"), p, d, "kagent-individual", "Configuration from individual object reads", "Uses get access", false, func() {
				a.kaObjRenderer(c.Key("renderer"), p, d)
			})
		}
		if len(x.Cycle) > 0 {
			ui.Column(c.Key("cycle")).MinWidth(0).Children(func() { subNotice(c, p, "Subagent template cycle: "+strings.Join(x.Cycle, " → ")) })
		}
	})
}

func (a *App) kaObjAgentAbout(p *palette, d *detailState, o *kaObject, x *kagent.AgentView, now time.Time) []pgHARow {
	template := orDefault(str(kagentShown(kagent.KindAgent, d.read.Resource), "spec", "template", "ref", "name"), "None declared")
	tr := kaObjRefOf(x, "template")
	if x.InlineTemplate {
		template, tr = "Inline", nil
	}
	return []pgHARow{
		kaObjText(p, "Description", orDefault(x.Description, "No description")),
		subTplRow("Template", func(c *ui.Context) {
			if tr != nil {
				a.kaName(c, p, tr.Target)
				return
			}
			ui.Text(c, template).FontSize(13).LineHeight(1.45).TextColor(p.Text).Wrap().MinWidth(0)
		}),
		subTplRow("Harness", func(c *ui.Context) {
			r := kaObjRefOf(x, "harness")
			runtime, image := x.HarnessType, kagent.ReadAgentRevisions(bkUnstructured(d.read.Resource)).WorkloadImage
			if r != nil && r.Unread != "outside_namespace_pin" {
				if h := kaObjDirect(kagent.KindHarness, o.own.get(a, "harnesses", kagent.Group, r.Target.Namespace, r.Target.Name)); h != nil {
					runtime = orDefault(runtime, kaObjHarnessType(h))
					image = orDefault(image, str(h, "spec", "workload", "image"))
				}
			}
			ui.Column(c).Gap(2).MinWidth(0).Children(func() {
				ui.Row(c).GapX(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					if r != nil {
						a.kaName(c.Key("name"), p, r.Target)
					}
					ui.Text(c.Key("runtime"), orDefault(runtime, "Runtime not reported")).FontSize(13).LineHeight(1.45).TextColor(p.Text2).Wrap().MinWidth(0)
				})
				if image != "" {
					pgHASmall(c.Key("image"), image, p.Text3).Selectable()
				}
			})
		}),
		subTplRow("Created", func(c *ui.Context) {
			if x.Created.IsZero() {
				ui.Text(c, "Not reported").FontSize(13).LineHeight(1.45).TextColor(p.Text)
				return
			}
			ui.Text(c, subRelativeTime(x.Created, now)).FontSize(13).LineHeight(1.45).TextColor(p.Text).Tooltip(subLocalTime(x.Created))
		}),
	}
}

func (a *App) kaObjReferenceLine(c *ui.Context, p *palette, d *detailState, o *kaObject, r kagent.Reference, w *kagentWorkspace) {
	t := r.Target
	plural := orDefault(kaObjPlural[t.Kind], strings.ToLower(t.Kind))
	var direct *loaded[ResourceRead]
	if kaObjReadsDirect(r) {
		direct = o.own.get(a, plural, t.Group, t.Namespace, t.Name)
	}
	v := kaObjReference(r, w, direct, time.Now())
	isPool, why := t.Kind == kagent.KindWorkerPool, ""
	if isPool {
		v.text, why, v.level = o.kaObjPool(r, a.substrateInstalled())
		v.reading = nil
	}
	ui.Column(c).Gap(3).MinWidth(0).Children(func() {
		ui.Row(c.Key("head")).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if isPool && a.substrateInstalled() {
				if vlScreenLink(c.Key("pool"), p, t.Name, 12).Font(fontMono).Clicked() {
					a.subOpenPool(t.Namespace, t.Name)
				}
			} else {
				a.kaName(c.Key("name"), p, t)
			}
			ui.Row(c.Key("state")).Gap(6).AlignItems(ui.Start).MinWidth(0).Children(func() {
				subDot(c, p, v.level).MarginTop(5)
				text := ui.Text(c, v.text).FontSize(13).LineHeight(1.45).TextColor(p.Text2).Wrap().MinWidth(0)
				if x := v.reading; x != nil {
					text.TextColor(subTone(p, v.level)).
						Tooltip("kagent" + cond(x.Condition != "", " · "+x.Condition, "") + cond(x.Summary != "", " · "+x.Summary, ""))
				}
			})
		})
		line := func(key, text string, ink ui.Color) { pgHASmall(c.Key(key), text, ink).Selectable() }
		line("ref", t.Kind+" "+t.NamespacedName(), p.Text3)
		if r.From.Kind != kagent.KindAgent {
			line("via", "via "+cond(r.From.Kind == kagent.KindAgentTemplate, "template", r.From.Kind)+" "+r.From.Name+" · "+r.From.Namespace, p.Text3)
		}
		if !isPool && v.grant {
			kaGrant(c.Key("grant"), p, "Needs ", auth.Grant{Verb: "get", Group: t.Group, Resource: plural, Namespace: t.Namespace})
		} else if !isPool && v.unread != "" {
			line("unread", v.unread, p.Text2)
		}
		if why != "" {
			line("pool-why", why, p.Text3)
		}
		if r.PolicyUnknown {
			line("policy", "Namespace labels were not read, so whether allowedNamespaces permits this reference is unknown.", p.Text2)
		}
		if v.credential != nil {
			line("model", v.provider+" → "+v.model+" → "+kagentCredential(*v.credential), p.Text2)
		}
		if r.Role == "mcpServer" || r.Role == "subagentMcpServer" {
			a.kaObjReferenceTools(c.Key("tools"), p, d, o, r, v)
		}
		if r.Key != "" {
			line("key", "Key: "+r.Key, p.Text3)
		}
		if r.Fallback {
			line("fallback", "Falls back to the Agent model for summarization.", p.Text3)
		}
	})
}

func (a *App) kaObjReferenceTools(c *ui.Context, p *palette, d *detailState, o *kaObject, r kagent.Reference, v kaObjRefView) {
	missing := v.missing(r.Tools)
	ui.Column(c).Gap(3).MinWidth(0).Children(func() {
		spans := []ui.Span{{Text: "Tools asked: "}}
		for i, tool := range r.Tools {
			if i > 0 {
				spans = append(spans, ui.Span{Text: ", "})
			}
			if slices.Contains(missing, tool) {
				spans = append(spans, ui.Span{Text: tool + " (missing)", Color: p.Warning})
			} else {
				spans = append(spans, ui.Span{Text: tool})
			}
		}
		if len(r.Tools) == 0 {
			spans = append(spans, ui.Span{Text: "all offered tools"})
		}
		ui.RichText(c.Key("asked"), append(spans, ui.Span{Text: "."})...).FontSize(12).LineHeight(1.45).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		if v.offeredKnown && len(v.offered) > 0 {
			a.kaObjOffered(c.Key("offered"), p, d, o, "kagent-tools/"+r.From.Key()+"/"+r.Field+"/"+r.Target.Key(), v.offered)
		} else {
			pgHASmall(c.Key("offered-none"), "Tools offered: "+cond(v.offeredKnown, "none", "unknown")+".", p.Text2)
		}
		if len(missing) > 0 {
			pgHASmall(c.Key("missing"), "Not offered: "+strings.Join(missing, ", "), p.Warning).Selectable()
		}
	})
}

// kaObjOffered folds the tools a server publishes, with a filter over a long
// list.
func (a *App) kaObjOffered(c *ui.Context, p *palette, d *detailState, o *kaObject, key string, tools []string) {
	a.pgHAFold(c, p, d, key, fmt.Sprintf("Tools offered (%d)", len(tools)), "", false, func() {
		shown := tools
		if len(tools) > kaObjToolsFilterAt {
			q := o.filter[key]
			if q == nil {
				q = new(string)
				o.filter[key] = q
			}
			ui.Box(c.Key("filter")).Width(208).Children(func() {
				field.SearchBar(c, q, field.SearchBarProps{Placeholder: "Filter tools…", Size: theme.Small})
			})
			if s := strings.ToLower(strings.TrimSpace(*q)); s != "" {
				shown = slices.DeleteFunc(slices.Clone(tools), func(t string) bool { return !strings.Contains(strings.ToLower(t), s) })
			}
		}
		if len(shown) == 0 {
			pgHASmall(c.Key("no-match"), "No tools match your filter.", p.Text3)
			return
		}
		const labels, column = 170, 320
		per := max(1, int((o.width-labels)/column))
		ui.Column(c.Key("list")).Gap(4).MinWidth(0).Children(func() {
			for i := 0; i < len(shown); i += per {
				ui.Row(c.Key(i)).Gap(16).MinWidth(0).Children(func() {
					for j := range per {
						ui.Column(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Children(func() {
							if i+j < len(shown) {
								ui.Text(c, shown[i+j]).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Tooltip(shown[i+j])
							}
						})
					}
				})
			}
		})
	})
}

// --- An MCP server or a model

func (a *App) kaObjDependency(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState, o *kaObject) {
	var w *kagentWorkspace
	if o.ws.ok {
		w = &o.ws.data
	}
	ref := d.kaRef()
	if w != nil {
		a.kaFindings(c.Key("findings"), tk, w, &ref)
	}
	var glance, about []pgHARow
	var used *kagent.Impact
	server := kaObjServer(w, ref)
	if d.item.Kind == kagent.KindModelConfig {
		glance, about, used = kaObjModelRows(p, d, kaObjModel(w, ref))
	} else {
		glance, about, used = a.kaObjServerRows(p, d, o, server)
	}
	about = append(about, kaObjText(p, "Namespace", d.namespace))

	users := subPoolFact{text: "Unknown · Agent inventory not read", level: health.LevelUnknown}
	var toUsers func()
	if used != nil {
		users.text = kagentConsumers(*used)
		if !used.LowerBound {
			users.level = health.LevelNeutral
		}
		if len(used.Agents) > 0 {
			toUsers = func() { o.showUsers = true }
		}
	}
	glance = append(glance, kaObjRow(p, "Used by", users, "Used by", toUsers, nil))

	a.pgHABlocks(c, p, d.full, []pgHABlock{{Title: "At a glance", Rows: glance}, {Title: "About", Rows: about}})
	switch {
	case used == nil:
		ui.Column(c.Key("used-by-unknown")).MinWidth(0).Children(func() {
			subNotice(c, p, "Used by: unknown. Radar needs list access to this kind and its Agent consumers to compose the inventory; this page’s object was read with get access.")
		})
	case len(used.Agents) > 0:
		box := ui.Column(c.Key("used-by")).MinWidth(0)
		if o.showUsers {
			o.showUsers = false
			box.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
		}
		box.Children(func() { a.kaObjUsedBy(c, p, *used, w, server) })
	}
	a.kaObjConditions(c, p, d)
}

func kaObjModelRows(p *palette, d *detailState, m *kagent.ModelView) (glance, about []pgHARow, used *kagent.Impact) {
	obj := kagentShown(d.item.Kind, d.read.Resource)
	reading, cr := kagentKindReading(d.item.Kind, d.read.Resource, time.Now()).View(), kaObjCredential(obj, d.namespace)
	provider, name := kagent.RedactURLsInText(str(obj, "spec", "provider")), kagent.RedactURLsInText(str(obj, "spec", "model"))
	if m != nil {
		reading, cr, used = m.Reading, m.Credential, &m.UsedBy
		provider, name = orDefault(m.Provider, provider), orDefault(m.Model, name)
	}
	level := kaLevel(reading.Tone)
	glance = []pgHARow{
		kaObjRow(p, "Status", subPoolFact{text: kaModelStatus(reading), source: "Reported by kagent", level: level}, "", nil, nil),
		kaObjRow(p, "Credential", subPoolFact{text: kagentCredential(cr), source: "Model configuration; credential values are never read", level: level, mono: cr.Secret != nil}, "", nil, nil),
	}
	return glance, []pgHARow{kaObjText(p, "Provider", orDefault(provider, "Not reported")), kaObjText(p, "Model", orDefault(name, "Not reported"))}, used
}

func (a *App) kaObjServerRows(p *palette, d *detailState, o *kaObject, s *kagent.MCPServerView) (glance, about []pgHARow, used *kagent.Impact) {
	own := kagentKindReading(d.item.Kind, d.read.Resource, time.Now())
	reading, status := own.View(), kaMCPReading(own)
	stored := str(d.read.Resource, "spec", "url")
	url := kagent.StripURLCredentials(stored)
	label := cond(stored != "" && stored != url, "URL (credentials removed)", "URL")
	if s != nil {
		reading, status, used = s.Reading, kaMCPStatus(s.Reading, &s.Failing), &s.UsedBy
		url = orDefault(s.URL, url)
	}
	offered := subPoolFact{text: "Unknown — controller discovery did not publish a tool list", source: "Tools discovered by kagent", level: health.LevelUnknown}
	var tools []string
	known := s != nil && s.ToolsOfferedKnown
	if known {
		tools = s.ToolsOffered
	} else if reading.State == kagent.StateReady {
		tools, known = kagent.DiscoveredTools(bkUnstructured(kagentShown(d.item.Kind, d.read.Resource))), true
	}
	if known {
		offered.text, offered.level = fmt.Sprintf("%d tools", len(tools)), health.LevelNeutral
	}
	var more func(c *ui.Context)
	if len(tools) > 0 {
		more = func(c *ui.Context) { a.kaObjOffered(c, p, d, o, "kagent-tools", tools) }
	}
	glance = []pgHARow{
		kaObjRow(p, "Status", subPoolFact{text: status, source: "Reported by kagent", level: kaLevel(reading.Tone)}, "", nil, nil),
		kaObjRow(p, "Tools offered", offered, "", nil, more),
	}
	return glance, []pgHARow{subTplRow(label, func(c *ui.Context) {
		ui.Text(c, orDefault(url, "Not reported")).Font(fontMono).FontSize(12).LineHeight(1.5).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
	}), kaObjText(p, "Header sources", kaObjHeaders(s))}, used
}

func (a *App) kaObjUsedBy(c *ui.Context, p *palette, im kagent.Impact, w *kagentWorkspace, server *kagent.MCPServerView) {
	rows := make([]pgScreenRow, len(im.Agents))
	for i, x := range im.Agents {
		use, change := kaObjUse(x, w, server)
		rows[i] = pgScreenRow{key: x.Agent.Key(), cells: []func(){
			func() {
				a.kaName(c, p, x.Agent)
				pgScreenSub(c, p, x.Agent.Namespace)
			},
			func() {
				pgScreenText(c, use, p.Text).Selectable()
				pgScreenSub(c, p, kagentEffectText(x.Effect))
			},
			func() { pgScreenText(c, change, p.Text) },
		}}
	}
	footer := ""
	if im.Count > len(im.Agents) {
		footer = fmt.Sprintf("Showing %d of %s%d Agents.", len(im.Agents), cond(im.LowerBound, "at least ", ""), im.Count)
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Row(c.Key("title")).GapX(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, "Used by").FontSize(14).FontWeight(600).TextColor(p.Text)
			small(c, kagentConsumers(im), p.Text3)
		})
		pgScreenSection(c.Key("table"), p, "", "", footer, 0, []pgScreenCol{{title: "Agent", share: 30},
			{title: cond(server != nil, "Tools asked / Effect", "Role / Effect"), share: 40}, {title: "Latest change", share: 30}}, rows)
	})
}

// --- The spec tab

// kaObjRenderer is everything the object itself declares, each reference read
// on its own.
func (a *App) kaObjRenderer(c *ui.Context, p *palette, d *detailState) {
	view, _ := viewOf(d.item, d.read.Resource)
	ui.Column(c).Gap(20).MinWidth(0).Children(func() {
		var last []Section
		for i, s := range sectionsFor(d.item, d.read.Resource, time.Now()) {
			if view.live != nil && (s.Title == "Metadata" || strings.HasPrefix(s.Title, "Conditions")) {
				last = append(last, s)
				continue
			}
			a.overviewSection(c.Key(i), d, s)
		}
		if view.live != nil {
			view.live(a, c.Key("live"), p, d)
		}
		for _, s := range last {
			a.overviewSection(c.Key("last"+s.Title), d, s)
		}
	})
}

// kaObjSpecTab is, on an Agent's page, what its spec alone declares: the
// Overview follows the references.
func (a *App) kaObjSpecTab(c *ui.Context, p *palette, d *detailState) {
	a.objectScroll(c, func() {
		if !d.full || !isKagentAgent(d.item) {
			a.kaObjRenderer(c.Key("renderer"), p, d)
			return
		}
		obj := kagentShown(kagent.KindAgent, d.read.Resource)
		inline := bkMap(obj, "spec", "template", "inline")
		rows := []pgHARow{
			kaObjText(p, "Template", cond(inline != nil, "Inline", orDefault(str(obj, "spec", "template", "ref", "name"), "None declared"))),
			kaObjText(p, "Harness", orDefault(str(obj, "spec", "harnessRef", "name"), "None declared")),
		}
		var policies []string
		for _, ref := range list(obj, "spec", "egressPolicyRefs") {
			if name := str(ref, "name"); name != "" {
				policies = append(policies, name)
			}
		}
		if len(policies) > 0 {
			rows = append(rows, kaObjText(p, "Egress policies", strings.Join(policies, ", ")))
		}
		var draw func(c *ui.Context)
		if text, err := json.MarshalIndent(inline, "", "  "); inline != nil && err == nil {
			draw = func(c *ui.Context) { previewBlock(c, p, string(text)) }
		}
		a.pgHABlocks(c, p, true, []pgHABlock{{Title: "Spec", Rows: rows, Draw: draw}})
		for i, s := range kagentConditions(obj) {
			a.overviewSection(c.Key(fmt.Sprint("conditions", i)), d, s)
		}
	})
}

// --- Agent Substrate

// kaObjAwayNotice is why Substrate can't be asked, with the way to its
// settings. status is nil when not even that could be read.
func (a *App) kaObjAwayNotice(c *ui.Context, p *palette, status *subStatus) {
	if status == nil {
		subNotice(c, p, "Could not read the Substrate connection status.")
		return
	}
	r := subTierReading(status.APITier)
	pgScreenNotice(c, p, func() {
		ui.Text(c.Key("title"), "Substrate API · "+r.Title).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		if r.Detail != "" {
			ui.Text(c.Key("detail"), r.Detail).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		}
		if vlScreenLink(c.Key("settings"), p, cond(status.CanConfigure, "Open Substrate settings", "Connection settings"), 14).FontWeight(500).AlignSelf(ui.Start).Clicked() {
			a.openSettings(settingsSubstrate)
		}
	})
}

// kaObjReturnLink is, on an actor's page, the way back to the Agent whose
// page it was opened from.
func (a *App) kaObjReturnLink(c *ui.Context, p *palette) {
	r := a.substrate.agent
	if r == nil || r.context != a.context {
		return
	}
	label := "Agent: " + r.agent.Name
	b := ui.ButtonBase(c.Key("agent-return")).Label("Back to " + label).Row().Gap(4).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
	ink := cond(b.Hovered(), p.Text, p.Text3)
	b.Children(func() {
		ui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(ink).Shrink(0)
		ui.Text(c, label).FontSize(14).TextColor(ink).SingleLine().MinWidth(0).Shrink(1)
	})
	if b.Clicked() {
		a.subReturnToAgent(r)
	}
	ui.Text(c.Key("agent-return/"), "/").FontSize(14).TextColor(p.Text3)
}
