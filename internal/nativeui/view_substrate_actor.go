package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// The Actors list, filtered and paged by the server; counts per state come
// from Substrate's full read, not the page.
func (a *App) subActorsScreen(c *ui.Context, tk *theme.Tokens) {
	p, v := a.pal(), a.subActorState()
	ws := &a.substrate.ws
	a.subActorPollList(c, v, !ws.ok || ws.data.APITier.State == "connected")
	enabled := !ws.ok || ws.data.APITier.State == "connected"
	var d *subActorList
	code := ""
	if enabled {
		d, code = subActorNow(&v.list), errorCode(v.list.err)
	}
	tier := subActorTier(d, v.list.err, code, ws)
	away := d == nil && tier != nil && tier.State != "connected"

	f := v.filter
	intro := "Cluster-wide · all atespaces"
	if f["atespace"] != "" {
		intro = "Atespace: " + f["atespace"]
	} else if ns := v.atespaces(); ns != "" {
		intro = "Atespaces: " + ns
	}
	a.subHeader(c.Key("head"), p, "Actors", intro, nil)
	pgScreenBody(c.Key("body"), func() {
		partial := subActorPartial(d)
		if d != nil && d.Counts != nil {
			vlScreenCard(c.Key("phases"), p, "Reported phases", func() {
				a.subStateBar(c, p, d.Counts, partial, func(state string) { v.set("state", state, "attention", "") })
			})
		}
		if f["node"] != "" && !away {
			ui.Row(c.Key("node")).GapX(12).GapY(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				at := cond(v.nodeHas() == "localSnapshot", 1, 0)
				if a.segments(c.Key("holds"), []string{"Running here", "Snapshots only on this node"}, nil, &at) {
					v.set("nodeHas", cond(at == 1, "localSnapshot", "running"))
				}
				smallLines(c, subActorNodeMeaning[v.nodeHas()], p.Text2)
			})
		}
		if d != nil {
			if note := subActorSourcesNote(d.Sources); note != "" {
				smallLines(c.Key("sources"), note, p.Text3).Selectable()
			}
		}
		if !away {
			a.subActorBar(c.Key("bar"), p, v, d, ws, partial)
		}
		if d != nil {
			if text := subKagentUnread(d.KagentUnread, d.KagentAgents); text != "" {
				smallLines(c.Key("unread"), text, p.Text2).Selectable()
			}
			if d.KagentTemplatesPartial {
				smallLines(c.Key("templates"), "Some templates were unread. More sessions may belong to an Agent’s earlier revisions.", p.Text2).Selectable()
			}
		}
		switch {
		case away:
			a.subTierBanner(c.Key("banner"), tk, p, *tier)
			a.subConnectNotice(c.Key("away"), p, *tier)
		case d == nil && v.list.err != nil:
			pgScreenNotice(c.Key("failed"), p, func() {
				ui.Text(c, "Radar couldn’t read the actors: "+strings.TrimSuffix(subActorMessage(v.list.err), ".")+".").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			})
		default:
			pgScreenStale(c, p, v.list.err, v.list.ok, v.list.at)
			a.subActorTable(c.Key("table"), p, v, d)
		}
		if v.attention() {
			smallLines(c.Key("foot"), "Includes reported crashes, lost sandboxes, unavailable workers and stuck transitions. Failed golden builds also have a template finding.", p.Text3)
		}
		if tier != nil {
			a.subSourceLine(c.Key("source"), p, *tier)
		}
	})
}

// subActorTier is the connection the list was read through. A refused read
// says why in its code, which wins over the workspace's older tier.
func subActorTier(d *subActorList, err error, code string, ws *loaded[substrateWorkspace]) *substrateapi.APITier {
	switch {
	case d == nil && code != "":
		t := subActorTierOf(err)
		return &t
	case d != nil:
		return &d.APITier
	case ws.ok:
		return &ws.data.APITier
	}
	return nil
}

func subActorTierOf(err error) substrateapi.APITier {
	t := substrateapi.APITier{State: "failed", Code: errorCode(err), Reason: subActorMessage(err)}
	switch t.Code {
	case "notConfigured", "targetChanged":
		t.State = "notConfigured"
	case "sharedRadar", "apiDisabled":
		t.State = "disabled"
	}
	return t
}

func (a *App) subActorBar(c *ui.Context, p *palette, v *subActorView, d *subActorList, ws *loaded[substrateWorkspace], partial bool) {
	f := v.filter
	phase := subSegmentOfState(f["state"])
	ids, labels, counts := []string{}, []string{}, []string{}
	add := func(id, label string, n *int, partial bool) {
		count := ""
		if n != nil && (!partial || *n > 0) {
			count = cond(partial, "≥", "") + groupedInt(*n)
		}
		ids, labels, counts = append(ids, id), append(labels, label), append(counts, count)
	}
	for i, s := range subActorSegments {
		var n *int
		if d != nil {
			n = subSegmentCount(d.Counts, s.id)
		}
		add(s.id, s.label, n, partial)
		if i == 0 {
			var n *int
			if d != nil {
				n = d.AttentionCount
			}
			add("attention", "Needs attention", n, partial || d != nil && subCoverageInPart(&d.WorkerCoverage))
		}
	}
	at := slices.Index(ids, cond(v.attention(), "attention", phase))
	ui.Column(c).Gap(8).MinWidth(0).Shrink(0).Children(func() {
		ui.Row(c).GapX(8).GapY(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			picked := false
			ui.ScrollHorizontal(c.Key("segments")).MaxWidthPercent(100).MinWidth(0).Children(func() { picked = a.segments(c, labels, counts, &at) })
			if picked {
				switch id := ids[at]; id {
				case "attention":
					v.set("attention", "1", "state", "")
				case "inProgress":
					v.set("attention", "", "state", id)
				default:
					v.set("attention", "", "state", strings.Join(subActorStates(id, ""), ","))
				}
			}
			ui.Box(c.Key("search")).Width(200).Children(func() {
				before := v.search
				field.SearchBar(c, &v.search, field.SearchBarProps{Placeholder: "Search actor name…", Size: theme.Small})
				if v.search != before {
					v.typed = time.Now()
					c.Invalidate()
				}
			})
			n := 0
			for _, on := range []bool{f["atespace"] != "", f["template"] != "", f["pool"] != "", v.kagent() != "", f["sort"] != ""} {
				if on {
					n++
				}
			}
			label := "Filters" + cond(n > 0, fmt.Sprintf(" · %d", n), "")
			b := ui.ButtonBase(c.Key("filters")).Label(label).Row().Gap(6).Padding(6, 12).Radius(6).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).Cursor(ui.CursorPointer)
			b.Background(cond(b.Hovered(), p.Hover, p.Surface))
			b.Children(func() {
				ui.Icon(c, lucide.SlidersHorizontal()).FontSize(14).TextColor(p.Text)
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
			})
			if b.Clicked() {
				v.menus = !v.menus
			}
		})
		if v.menus {
			a.subActorMenus(c.Key("menus"), v, d, ws)
		}
		sbScreenChips(c.Key("chips"), p, v.chips(phase))
	})
}

// chips are the filters no menu shows, or that a menu may hide while closed.
func (v *subActorView) chips(phase string) []pgScreenChip {
	f := v.filter
	var out []pgScreenChip
	add := func(on bool, label string, drop ...string) {
		if on {
			out = append(out, pgScreenChip{label, func() {
				for _, k := range drop {
					v.set(k, "")
				}
			}})
		}
	}
	impact, has := subActorImpactFilter[f["impact"]]
	add(f["worker"] != "", "Worker: "+f["worker"], "worker")
	add(has, impact, "impact")
	add(f["node"] != "", "Node: "+f["node"], "node", "nodeHas")
	add(v.kagent() != "", "kagent: "+subActorKagentFilter[v.kagent()], "kagent", "atespaces")
	add(v.atespaces() != "", "Atespaces: "+v.atespaces(), "atespaces")
	add(f["agent"] != "", "kagent Agent: "+f["agent"], "agent")
	if label, ok := subActorStateLabels[f["state"]]; ok && (phase == "inProgress" || phase == "all") {
		out = append(out, pgScreenChip{"Phase: " + label, func() { v.set("attention", "", "state", cond(phase == "all", "", phase)) }})
	}
	return out
}

func (a *App) subActorMenus(c *ui.Context, v *subActorView, d *subActorList, ws *loaded[substrateWorkspace]) {
	f := v.filter
	pick := func(key, label, value, all string, width float32, opts []field.SelectOption, set func(string)) {
		if all != "" {
			opts = append([]field.SelectOption{{Label: all}}, opts...)
		}
		// A filter from a link that the menu doesn't list still shows.
		if value != "" && !slices.ContainsFunc(opts, func(o field.SelectOption) bool { return o.Value == value }) {
			opts = append(opts, field.SelectOption{Value: value, Label: value})
		}
		was := value
		ui.Box(c.Key(key)).Width(width).Children(func() {
			field.Select(c, &value, field.SelectProps{Options: opts, Size: theme.Small}).Label(label).FillWidth()
		})
		if value != was {
			set(value)
			c.Invalidate()
		}
	}
	ui.Row(c).GapX(8).GapY(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		var spaces, templates, pools, kagent, sorts []field.SelectOption
		if ws.ok {
			for _, s := range ws.data.Atespaces {
				note := map[string]string{"denied": " · no access", "unread": " · not read"}[s.ActorsRead]
				spaces = append(spaces, field.SelectOption{Value: s.Name, Label: s.Name + note})
			}
			for _, s := range ws.data.Pools {
				pools = append(pools, field.SelectOption{Value: s.Namespace + "/" + s.Name, Label: s.Namespace + " / " + s.Name})
			}
		}
		for _, t := range v.templates.data.Templates {
			if f["atespace"] == "" || t.Atespace == f["atespace"] {
				templates = append(templates, field.SelectOption{Value: t.Atespace + "/" + t.Name, Label: t.Atespace + " / " + t.Name})
			}
		}
		pick("atespace", "Atespace", f["atespace"], "All atespaces", 180, spaces, func(s string) {
			v.set("atespace", s)
			if s != "" && !strings.HasPrefix(f["template"], s+"/") {
				v.set("template", "")
			}
		})
		pick("template", "Template", f["template"], "Any template", 260, templates, func(s string) { v.set("template", s) })
		pick("pool", "Pool", f["pool"], "Any pool", 200, pools, func(s string) { v.set("pool", s) })
		if v.kagent() != "" || f["agent"] != "" || d != nil && d.kagent() {
			for _, k := range subActorKagentOrder {
				kagent = append(kagent, field.SelectOption{Value: k, Label: subActorKagentFilter[k]})
			}
			pick("kagent", "kagent", v.kagent(), "Any kagent link", 190, kagent, func(s string) {
				v.set("kagent", s, "agent", "")
				v.set("atespaces", v.atespaces())
			})
		}
		for _, s := range subActorSorts {
			sorts = append(sorts, field.SelectOption{Value: s.value, Label: s.label})
		}
		pick("sort", "Sort", orDefault(f["sort"], "attention"), "", 200, sorts, func(s string) { v.set("sort", cond(s == "attention", "", s)) })
	})
}

// kagent is whether this cluster serves kagent, so rows can name an Agent.
func (d *subActorList) kagent() bool {
	return d.KagentAgents != nil || slices.ContainsFunc(d.Rows, func(r substrate.ActorRow) bool { return r.Kagent != nil })
}

func (a *App) subActorTable(c *ui.Context, p *palette, v *subActorView, d *subActorList) {
	if d == nil && v.list.err == nil {
		pgScreenSection(c, p, "", "Loading actors…", "", 0, nil, nil)
		return
	}
	workers := d != nil && (v.attention() || subActorImpactFilter[v.filter["impact"]] != "") && subCoverageInPart(&d.WorkerCoverage)
	if d == nil || len(d.Rows) == 0 {
		pgScreenSection(c, p, "", subActorNone(d, workers), "", 0, nil, nil)
		return
	}
	wide := a.substrate.wide()
	agents := d.kagent()
	col := func(title string, share float32) pgScreenCol { return pgScreenCol{title: title, share: share} }
	var cols []pgScreenCol
	if wide {
		cols = append(cols, col("Actor", cond[float32](agents, 26, 24)), col("State", cond[float32](agents, 16, 24)), col("Template", cond[float32](agents, 11, 17)))
		if agents {
			cols = append(cols, col("kagent Agent", 12))
		}
		cols = append(cols, col("Worker or last node", 13), col("Newest snapshot", 13), col("Last updated", 9))
	} else {
		cols = append(cols, col("Actor", cond[float32](agents, 25, 35)), col("State", cond[float32](agents, 23, 28)))
		if agents {
			cols = append(cols, col("kagent Agent", 15))
		}
		cols = append(cols, col("Worker or last node", 18), col("Newest snapshot", 19))
	}
	cols = append(cols, pgScreenCol{width: 76})
	rows := make([]pgScreenRow, len(d.Rows))
	open := a.substrate.drawer
	for i := range d.Rows {
		r := &d.Rows[i]
		ref := substrate.Ref{Atespace: r.Atespace, Name: r.Name}
		cells := []func(){func() { subActorNameCell(c, p, r, wide) }, func() { subActorStateCell(c, p, r) }}
		if wide {
			cells = append(cells, func() {
				subActorLine(c, r.Template.Name, p.Text).Font(fontMono).FontSize(12)
			})
		}
		if agents {
			cells = append(cells, func() { a.subActorAgentCell(c, p, v, r, d) })
		}
		cells = append(cells, func() { subActorWorkerCell(c, p, r) }, func() { subActorSnapshotCell(c, p, r) })
		if wide {
			cells = append(cells, func() {
				if r.UpdateTime.IsZero() {
					small(c, "unknown", p.Text3)
					return
				}
				small(c, subRelativeTime(r.UpdateTime, time.Now()), p.Text).Tooltip("Substrate’s last change to the actor: the current state has held at least since " + subLocalTime(r.UpdateTime) + ".")
			})
		}
		cells = append(cells, func() {
			ui.Text(c, "Open →").FontSize(12).FontWeight(500).TextColor(p.AccentText).SingleLine().AlignSelf(ui.End)
		})
		rows[i] = pgScreenRow{key: r.Atespace + "/" + r.Name, label: "Open actor " + r.Name, active: open != nil && *open == ref,
			open: func() { a.subActorDrawer(&ref) }, cells: cells}
	}
	ui.Column(c).Gap(8).MinWidth(0).Shrink(0).Opacity(cond[float32](v.listHeld, 0.6, 1)).Children(func() {
		pgScreenTable(c.Key("rows"), p, cond[float32](wide, 900, 640), cols, rows)
		a.subActorPager(c.Key("pager"), p, v, d, workers)
	})
}

func (a *App) subActorPager(c *ui.Context, p *palette, v *subActorView, d *subActorList, workers bool) {
	if d.Total == nil || *d.Total == 0 {
		return
	}
	page, total := v.page(), *d.Total
	pages := (total + subActorPageSize - 1) / subActorPageSize
	text := fmt.Sprintf("%s–%s of %s%s · %s", groupedInt(d.Offset+1), groupedInt(d.Offset+len(d.Rows)), cond(subActorPartial(d) || workers, "at least ", ""), groupedInt(total), subActorSortSaid(v.filter["sort"]))
	if v.listHeld {
		text = fmt.Sprintf("Loading page %d… showing the page before until it arrives", page+1)
	}
	ui.Row(c).GapX(12).GapY(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		smallLines(c, text, p.Text3)
		if pages < 2 {
			return
		}
		if a.settingsButton(c.Key("prev"), "Previous", setSecondary, page == 0) {
			v.turn(page - 1)
		}
		if a.settingsButton(c.Key("next"), "Next", setSecondary, page+1 >= pages) {
			v.turn(page + 1)
		}
	})
}

// subActorLine is one line of a dense list, its whole text on hover.
func subActorLine(c *ui.Context, text string, ink ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(ink).SingleLine().MinWidth(0).MaxWidthPercent(100).Tooltip(text)
}

// subActorNameCell shortens a kagent session's UUID to its random tail.
func subActorNameCell(c *ui.Context, p *palette, r *substrate.ActorRow, wide bool) {
	name := r.Name
	if r.Kagent != nil {
		name = "session " + subShortSession(r.Kagent.SessionID)
	}
	subActorLine(c, name, p.Text).Font(fontMono).FontSize(12.5).FontWeight(500).Tooltip(r.Name)
	pgScreenSub(c, p, r.Atespace+cond(wide, "", " · "+r.Template.Name))
}

func subActorStateCell(c *ui.Context, p *palette, r *substrate.ActorRow) {
	subActorBadge(c, r.State, r.WorkerImpact, r.UpdateTime)
	if text, hover := subActorStateText(r); text != "" {
		t := smallLines(c, text, cond(r.State == substrate.StateCrashed, p.Text2, p.Text3)).MaxLines(2)
		if hover != "" {
			t.Tooltip(hover)
		}
	}
}

// subActorAgentCell names an Agent only for an exact attribution; a hint
// stays in the hover.
func (a *App) subActorAgentCell(c *ui.Context, p *palette, v *subActorView, r *substrate.ActorRow, d *subActorList) {
	k := r.Kagent
	if k == nil {
		small(c, "—", p.Text3)
		return
	}
	session := "kagent session " + subShortSession(k.SessionID)
	if k.Kind != substrate.KagentAgentSession || k.Agent == nil {
		hover := session + ": a kagent sandbox, not an Agent’s chat."
		if k.Kind != substrate.KagentSandbox {
			hover = session + ". " + subKagentUnattributed(k.KagentAttribution, r.Atespace, d.KagentAgents)
		}
		subActorLine(c, subKagentCell(k.KagentAttribution), p.Text3).Tooltip(hover)
		return
	}
	agent := k.Agent.Namespace + "/" + k.Agent.Name
	hover := session + " of Agent " + agent
	if k.EarlierRevision {
		hover += ", on an earlier revision (" + k.Revision + ") than the one new sessions start on"
	}
	l := ui.Text(c, k.Agent.Name).Font(fontMono).FontSize(12).TextColor(p.AccentText).Wrap().MinWidth(0).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Sessions of Agent " + agent).
		Tooltip(hover + ". Click to list its sessions.")
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	if l.Clicked() {
		v.set("agent", agent, "kagent", "", "atespaces", "")
	}
	which := "revision"
	switch {
	case k.NewSessions:
		which = "new sessions"
	case k.EarlierRevision:
		which = "earlier revision"
	case k.Desired:
		which = "desired revision"
	}
	pgScreenSub(c, p, which+" · "+orDefault(subActorShortRevision(k.Revision), "not reported"))
}

func subActorWorkerCell(c *ui.Context, p *palette, r *substrate.ActorRow) {
	switch {
	case r.Worker != nil:
		subActorLine(c, r.Worker.Pod, p.Text).Font(fontMono)
		pgScreenSub(c, p, "Assigned worker")
	case r.Node == "":
		small(c, "none", p.Text3)
	default:
		// A node's DNS suffix is the same on every row.
		node, _, _ := strings.Cut(r.Node, ".")
		subActorLine(c, node, p.Text3).Font(fontMono).Tooltip("No worker now. It last ran on node " + r.Node + ", or its snapshot is there.")
		pgScreenSub(c, p, "Last known node")
	}
}

func subActorSnapshotCell(c *ui.Context, p *palette, r *substrate.ActorRow) {
	s := r.NewestSnapshot
	if s == nil {
		subActorLine(c, "none yet · boots fresh", p.Text3).Tooltip("No snapshot yet: it boots fresh.")
		return
	}
	d := subDurable(*s)
	text := d.Label
	tip := fmt.Sprintf("Generation %d, %s: %s %s", s.Generation, subFidelityLabel(s.Fidelity), d.Meaning, subResumeSentence(r))
	smallLines(c, fmt.Sprintf("gen %d · %s", s.Generation, cond(s.Fidelity == "rootfs", "root fs", subFidelityLabel(s.Fidelity))), p.Text).Tooltip(tip)
	if d.Level == health.LevelHealthy {
		return
	}
	// At risk: on a line of its own, so the warning is never cut off.
	if s.Durable == substrate.DurableNone && s.Locality != "" {
		text = "only on its node"
	}
	smallLines(c, text, sandboxInk(p, d.Level)).Tooltip(tip)
}

func subActorBadge(c *ui.Context, state string, impact *substrate.WorkerImpact, updated time.Time) {
	subActorReading(state, impact, updated, time.Now()).draw(c)
}

func subActorShortRevision(s string) string { return s[:min(len(s), 12)] }

// subActorWorkspace is nil until the workspace was read.
func (a *App) subActorWorkspace() *substrateWorkspace {
	if l := &a.substrate.ws; l.ok {
		return &l.data
	}
	return nil
}
