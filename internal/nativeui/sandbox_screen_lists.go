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
	"github.com/skyhook-io/radar/pkg/agentsandbox"
)

// The Sandboxes, Claims and Warm pools lists
// (web/src/components/agentsandbox/AgentSandboxTables.tsx).

func (a *App) sbScreenListPage(c *ui.Context, p *palette) {
	v := a.sandbox
	tab := v.tab
	k, r, f := sbScreenKinds[tab], v.lists[tab], v.filters[tab]
	where := orDefault(a.context, "this cluster")
	switch state := r.state(); {
	case !a.sandboxInstalled():
		a.sbScreenNotInstalled(c, p)
		return
	case state == sbScreenLoading:
		pgScreenLoading(c, p, "Loading Agent Sandbox…")
		return
	case state == sbScreenNotServed:
		sbScreenEmpty(c, p, "Not served by this Agent Sandbox", "Agent Sandbox is installed in "+where+", but its version doesn't serve this kind.", nil)
		return
	case state == sbScreenFailed && sbScreenDenied(r.err):
		sbScreenEmpty(c, p, "No access to Agent Sandbox objects", "Missing permission to "+sandboxKindPermission[k.key]+" in this scope.", nil)
		return
	case state == sbScreenFailed:
		sbScreenEmpty(c, p, "Agent Sandbox data unavailable", r.err.Error(), func() { a.sbScreenRetry(c, r.loading) })
		return
	}

	var chips []pgScreenChip
	if f.pool != "" {
		_, name, _ := strings.Cut(f.pool, "/")
		chips = append(chips, pgScreenChip{"Warm pool: " + name, func() { f.pool = "" }})
	}
	switch f.state {
	case sbScreenNotReady:
		chips = append(chips, pgScreenChip{"Not ready", func() { f.state = "" }})
	case sbScreenRecentlyExpired:
		chips = append(chips, pgScreenChip{"Expired in the last 7 days", func() { f.state = "" }})
	}
	a.sbScreenHead(c, p, v.subtitle(tab, a.selectedNamespaces()), "", chips, func() {
		item, ok := a.catalog.ForRef(k.kind, k.group)
		if !ok {
			return
		}
		label := "Create " + k.noun
		b := ui.ButtonBase(c.Key("create")).Label(label).Row().Gap(6).Padding(6, 10).Radius(6).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).Cursor(ui.CursorPointer)
		b.Background(cond(b.Hovered(), p.Hover, p.Surface))
		b.Children(func() {
			ui.Icon(c, lucide.Plus()).FontSize(14).TextColor(p.Text)
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
		})
		if b.Clicked() {
			a.startCreate(item)
		}
	})
	for _, other := range []int{sandboxTabSandboxes, sandboxTabClaims, sandboxTabWarmPools} {
		if l := v.lists[other]; l.ok && l.err != nil {
			sbScreenStale(c, p, l.err, true, l.at)
			break
		}
	}
	pgScreenBody(c.Key(tab), func() {
		a.sbScreenBar(c, p, tab)
		also := map[int]int{sandboxTabSandboxes: sandboxTabClaims, sandboxTabClaims: sandboxTabWarmPools, sandboxTabWarmPools: sandboxTabClaims}[tab]
		if text := v.sbScreenGaps(tab, also); text != "" {
			pgScreenNotice(c.Key("coverage"), p, func() { ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable() })
		}
		if f.segment == sbScreenAttention && v.attentionPending() {
			ui.Column(c.Key("pending")).Height(128).Children(func() { pgScreenLoading(c, p, "Loading Agent Sandbox…") })
			return
		}
		now := time.Now()
		var rows []*sbScreenItem
		for _, it := range v.data().rows[tab] {
			if f.keeps(tab, it, now) {
				rows = append(rows, it)
			}
		}
		empty := r.emptyText(k.key)
		switch {
		case f.narrowed():
			empty = "No " + sandboxKindLabel[k.key] + " match these filters."
		case strings.TrimSpace(f.query) != "":
			empty = "No " + sandboxKindLabel[k.key] + " match this search."
		}
		shown := rows[:min(len(rows), f.limit)]
		t := sbScreenTable{a: a, c: c, p: p, wide: v.wide(), now: now, data: v.data()}
		t.many = slices.ContainsFunc(rows, func(it *sbScreenItem) bool { return it.u.GetNamespace() != rows[0].u.GetNamespace() })
		cols, cells := t.columns(tab)
		out := make([]pgScreenRow, len(shown))
		for i, it := range shown {
			ns, name := it.u.GetNamespace(), it.u.GetName()
			out[i] = pgScreenRow{key: it.key, label: k.kind + " " + name, active: a.pgScreenInspected(k.kind, k.group, ns, name),
				open: func() { a.openRef(k.kind, k.group, ns, name) }, cells: cells(it)}
		}
		width := cond[float32](t.wide, 760, 560)
		if v.stacked() {
			width, cols = 0, t.stack(cols, out)
		}
		pgScreenSection(c.Key("table"), p, "", empty, "", width, cols, out)
		if len(rows) > len(shown) && vlScreenLink(c.Key("more"), p, fmt.Sprintf("Show %d more of %d", min(sbScreenPage, len(rows)-len(shown)), len(rows)), 12).Clicked() {
			f.limit += sbScreenPage
		}
	})
}

// sbScreenBar is a list's filters: what state, which warm pool, which name.
func (a *App) sbScreenBar(c *ui.Context, p *palette, tab int) {
	v := a.sandbox
	f, r := v.filters[tab], v.lists[tab]
	labels := sbScreenSegments[tab]
	counts := make([]string, len(labels))
	// A count of everything beside a narrowed list would read as its own.
	if f.query == "" && f.pool == "" && f.state == "" {
		for i := range labels {
			n := 0
			for _, it := range v.data().rows[tab] {
				if it.in(tab, i) {
					n++
				}
			}
			switch {
			case i != sbScreenAttention:
				counts[i] = bounded(r.partial(), n)
			case !v.attentionPending():
				counts[i] = bounded(v.attentionPartial(tab), n)
			}
		}
	}
	before := *f
	ui.Row(c.Key("bar")).GapX(8).GapY(8).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
		if v.stacked() {
			opts := make([]field.SelectOption, len(labels))
			for i, l := range labels {
				opts[i] = field.SelectOption{Value: fmt.Sprint(i), Label: strings.TrimSpace(l + " " + counts[i])}
			}
			at := fmt.Sprint(f.segment)
			ui.Box(c.Key("segment")).Width(200).Children(func() {
				field.Select(c, &at, field.SelectProps{Options: opts, Size: theme.Small}).Label("Filter by state").FillWidth()
			})
			f.segment = slices.IndexFunc(opts, func(o field.SelectOption) bool { return o.Value == at })
		} else {
			a.segments(c.Key("segments"), labels, counts, &f.segment)
		}
		if picks := v.data().picks[tab]; len(picks) > 0 {
			namespace := func(key string) string { ns, _, _ := strings.Cut(key, "/"); return ns }
			many := slices.ContainsFunc(picks, func(k string) bool { return namespace(k) != namespace(picks[0]) })
			opts := []field.SelectOption{{Value: "", Label: "All warm pools"}}
			if f.pool != "" && !slices.Contains(picks, f.pool) {
				picks = append(slices.Clone(picks), f.pool)
			}
			for _, key := range picks {
				_, name, _ := strings.Cut(key, "/")
				opts = append(opts, field.SelectOption{Value: key, Label: cond(many, key, name)})
			}
			ui.Box(c.Key("pool")).Width(200).Children(func() {
				field.Select(c, &f.pool, field.SelectProps{Options: opts, Size: theme.Small}).Label("Filter by warm pool").FillWidth()
			})
		}
		ui.Box(c.Key("space")).Grow(1)
		ui.Box(c.Key("search")).Width(256).Children(func() {
			field.SearchBar(c, &f.query, field.SearchBarProps{Placeholder: "Search " + sbScreenKinds[tab].nouns + " by name", Size: theme.Small})
		})
	})
	if *f != before {
		f.limit = sbScreenPage
		c.Invalidate()
	}
}

// sbScreenTable draws the cells of one list.
type sbScreenTable struct {
	a    *App
	c    *ui.Context
	p    *palette
	wide bool
	many bool // the rows span namespaces
	now  time.Time
	data *sbScreenData
}

func (t *sbScreenTable) columns(tab int) ([]pgScreenCol, func(*sbScreenItem) []func()) {
	col := func(title string, share float32) pgScreenCol { return pgScreenCol{title: title, share: share} }
	open := func() {
		ui.Text(t.c, "Open →").FontSize(12).FontWeight(500).TextColor(t.p.AccentText).SingleLine().AlignSelf(ui.End)
	}
	switch tab {
	case sandboxTabSandboxes:
		if !t.wide {
			return []pgScreenCol{col("Sandbox", 29), col("State", 41), col("Expiry, age", 21), {width: 72}}, func(it *sbScreenItem) []func() {
				return []func(){func() { t.name(it); t.ownerUnder(it) }, func() { t.state(it) }, func() { t.expiry(it); t.old(it) }, open}
			}
		}
		return []pgScreenCol{col("Sandbox", 21), col("State", 33), col("Claim or pool", 17), col("Expiry", 14), col("Age", 8), {width: 72}}, func(it *sbScreenItem) []func() {
			return []func(){func() { t.name(it) }, func() { t.state(it) }, func() { t.owner(it) }, func() { t.expiry(it) }, func() { t.age(it) }, open}
		}
	case sandboxTabClaims:
		if !t.wide {
			return []pgScreenCol{col("Claim", 20), col("State", 30), col("Warm pool & binding", 24), col("Expiry, age", 17), {width: 72}}, func(it *sbScreenItem) []func() {
				return []func(){func() { t.name(it) }, func() { t.state(it) }, func() { t.binding(it) }, func() { t.expiry(it); t.old(it) }, open}
			}
		}
		return []pgScreenCol{col("Claim", 19), col("State", 25), col("Warm pool & binding", 31), col("Expiry", 11), col("Age", 7), {width: 72}}, func(it *sbScreenItem) []func() {
			return []func(){func() { t.name(it) }, func() { t.state(it) }, func() { t.binding(it) }, func() { t.expiry(it) }, func() { t.age(it) }, open}
		}
	}
	if !t.wide {
		return []pgScreenCol{col("Warm pool", 24), col("State", 28), col("Template", 20), col("Claims referencing", 19), {width: 72}}, func(it *sbScreenItem) []func() {
			return []func(){func() { t.name(it); t.old(it) }, func() {
				t.poolState(it)
				pgScreenSub(t.c, t.p, sbScreenReadyOf(it)+" ready")
			}, func() { t.template(it) }, func() { t.claims(it) }, open}
		}
	}
	return []pgScreenCol{col("Warm pool", 19), col("State", 24), col("Ready", 10), col("Template", 17), col("Claims referencing", 17), col("Age", 7), {width: 72}}, func(it *sbScreenItem) []func() {
		return []func(){func() { t.name(it) }, func() { t.poolState(it) }, func() {
			ui.Text(t.c, sbScreenReadyOf(it)).Font(fontMono).FontSize(14).TextColor(t.p.Text)
			pgScreenSub(t.c, t.p, "of desired")
		}, func() { t.template(it) }, func() { t.claims(it) }, func() { t.age(it) }, open}
	}
}

// stack puts a row's cells under each other, the ones past the state with
// their column's title, and returns the one column left.
func (t *sbScreenTable) stack(cols []pgScreenCol, rows []pgScreenRow) []pgScreenCol {
	for i := range rows {
		cells := rows[i].cells
		rows[i].cells = []func(){func() {
			for j, draw := range cells {
				switch {
				case cols[j].title == "": // the row itself opens the object
				case j < 2:
					ui.Column(t.c.Key(j)).Gap(2).AlignItems(ui.Start).FillWidth().MinWidth(0).Children(draw)
				default:
					ui.Row(t.c.Key(j)).Gap(8).AlignItems(ui.Start).FillWidth().MinWidth(0).Children(func() {
						ui.Text(t.c, cols[j].title).FontSize(12).TextColor(t.p.Text3).Width(84).Shrink(0).PaddingTop(2).Wrap()
						ui.Column(t.c).Gap(2).AlignItems(ui.Start).Grow(1).Basis(0).MinWidth(0).Children(draw)
					})
				}
			}
		}}
	}
	return []pgScreenCol{{title: cols[0].title, share: 1}}
}

func (t *sbScreenTable) absent(text, tip string) {
	e := pgScreenText(t.c, text, t.p.Text3)
	if tip != "" {
		e.Tooltip(tip)
	}
}

func (t *sbScreenTable) name(it *sbScreenItem) {
	vlScreenName(t.c.Key("name"), t.p, it.u.GetName()).TruncateMiddle()
	if t.many {
		pgScreenSub(t.c.Key("ns"), t.p, it.u.GetNamespace())
	}
}

// link opens another object than its row's.
func (t *sbScreenTable) link(r agentsandbox.Ref, size float32) {
	l := vlScreenLink(t.c.Key("link:"+r.Kind), t.p, r.Name, size).Font(fontMono).TruncateMiddle().MaxWidthPercent(100).Tooltip(r.Kind + " " + r.Name)
	if l.Clicked() {
		t.a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	}
}

// missing names an object that has no page to link to: "not found" only where
// every object of its kind there was read.
func (t *sbScreenTable) missing(name string, absent bool) {
	vlScreenName(t.c.Key("missing"), t.p, name).TruncateMiddle()
	if absent {
		pgScreenSub(t.c, t.p, "not found").TextColor(t.p.Error)
		return
	}
	pgScreenSub(t.c, t.p, "not read")
}

func sbScreenOwnerWord(r *agentsandbox.Ref) string {
	return cond(r.Kind == "SandboxClaim", "claim", "warm pool")
}

func (t *sbScreenTable) owner(it *sbScreenItem) {
	if it.owner == nil {
		t.noOwner(it)
		return
	}
	t.link(*it.owner, 14)
	pgScreenSub(t.c, t.p, sbScreenOwnerWord(it.owner))
}

func (t *sbScreenTable) ownerUnder(it *sbScreenItem) {
	if it.owner == nil {
		t.noOwner(it)
		return
	}
	ui.Row(t.c.Key("owner")).Gap(4).AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Children(func() {
		ui.Text(t.c, sbScreenOwnerWord(it.owner)).FontSize(12).TextColor(t.p.Text3).SingleLine().Shrink(0)
		t.link(*it.owner, 12)
	})
}

// noOwner is "standalone" only where every claim in the namespace was read,
// since a claim can name a Sandbox it doesn't own.
func (t *sbScreenTable) noOwner(it *sbScreenItem) {
	size := cond[float32](t.wide, 14, 12)
	if _, other := sbScreenOwner(it.u); other != nil {
		vlScreenName(t.c.Key("other"), t.p, other.Name).FontSize(size)
		pgScreenSub(t.c, t.p, other.Kind)
		return
	}
	text, tip := "no warm pool; claims not read", "No warm pool or claim owns it. Radar couldn’t read every claim here, so one may name it."
	if t.a.sandbox.lists[sandboxTabClaims].readIn(it.u.GetNamespace()) {
		text, tip = "standalone", "No warm pool or claim owns it, and no claim names it."
	}
	pgScreenText(t.c, text, t.p.Text3).FontSize(size).Tooltip(tip)
}

func (t *sbScreenTable) state(it *sbScreenItem) {
	ui.Row(t.c.Key("state")).GapX(6).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		sandboxReadingBadge(it.status, it.level).draw(t.c)
		if it.u.GetKind() != "Sandbox" {
			return
		}
		if mode := sandboxRequestedMode(it.u, it.status); mode != "" {
			small(t.c, "requested "+mode, t.p.Text3)
		}
	})
	// The pool's own column says which one is missing.
	if it.status.Text == "WarmPoolNotFound" {
		return
	}
	if message := sandboxStateMessage(it.u, it.status); message != "" {
		pgScreenSub(t.c.Key("message"), t.p, message).Tooltip(orDefault(sandboxReadingMessage(it.u), message))
	}
}

func (t *sbScreenTable) expiry(it *sbScreenItem) {
	ttl := sandboxTTLWords(it.u)
	text, at := sandboxExpiryWords(it.u, t.now)
	switch {
	case text != "":
		if ttl != "" {
			text += ", or " + ttl + " if sooner"
		}
		pgScreenText(t.c, text, t.p.Text2).Tooltip(at.Local().Format("Mon, 02 Jan 2006 15:04:05 MST"))
	case ttl != "":
		pgScreenText(t.c, ttl, t.p.Text2)
	case it.owner != nil && it.owner.Kind == "SandboxClaim":
		t.absent("none of its own", "This Sandbox sets no shutdownTime; its claim’s expiry can still end it.")
	default:
		t.absent("no expiry", "")
	}
}

func (t *sbScreenTable) age(it *sbScreenItem) {
	if at := it.u.GetCreationTimestamp(); !at.IsZero() {
		pgScreenText(t.c, sandboxSpan(t.now.Sub(at.Time)), t.p.Text2).Tooltip(localTime(at.Time))
		return
	}
	t.absent("unknown", "")
}

func (t *sbScreenTable) old(it *sbScreenItem) {
	if at := it.u.GetCreationTimestamp(); !at.IsZero() {
		pgScreenSub(t.c.Key("old"), t.p, sandboxSpan(t.now.Sub(at.Time))+" old").Tooltip(localTime(at.Time))
	}
}

// binding is the warm pool a claim names, and the Sandbox it has.
func (t *sbScreenTable) binding(it *sbScreenItem) {
	ns := it.u.GetNamespace()
	switch {
	case it.pool == "":
		t.absent("no warm pool", "")
	case t.data.pools[ns+"/"+it.pool]:
		t.link(agentsandbox.Ref{Kind: "SandboxWarmPool", Group: sandboxExtGroup, Namespace: ns, Name: it.pool}, 14)
	default:
		t.missing(it.pool, t.a.sandbox.lists[sandboxTabWarmPools].readIn(ns))
	}
	switch {
	case it.bound != "":
		t.link(agentsandbox.Ref{Kind: "Sandbox", Group: sandboxGroup, Namespace: ns, Name: it.bound}, 14)
	case it.expired:
		t.absent("not bound (expired)", "This claim expired without a bound Sandbox listed in status.")
	default:
		t.absent("not bound", "The claim’s status names no Sandbox now.")
	}
}

// sbScreenReadyOf is how many of a warm pool's sandboxes are ready. The
// controller leaves a zero out of the status it writes, so a status it has
// written without the count is 0; before that it is not known.
func sbScreenReadyOf(it *sbScreenItem) string {
	n := func(path ...string) string {
		if v, ok := num(it.u.Object, path...); ok {
			return fmt.Sprint(v)
		}
		return "?"
	}
	ready := n("status", "readyReplicas")
	if ready == "?" && n64(it.u.Object, "status", "observedGeneration") > 0 {
		ready = "0"
	}
	return ready + "/" + n("spec", "replicas")
}

func (t *sbScreenTable) poolState(it *sbScreenItem) {
	v := t.a.sandbox
	ns, name := it.u.GetNamespace(), it.u.GetName()
	sandboxWarmPoolBadge(it.u, v.server).draw(t.c.Key("badge"))
	row := v.server.row(sandboxObjectKey("SandboxWarmPool", ns, name))
	if row == nil {
		return
	}
	if plain, raw := sandboxSchedulerReason(row); plain != "" {
		pgScreenSub(t.c.Key("cause"), t.p, "Can’t schedule · "+plain).Tooltip(raw)
	} else if row.Rule == agentsandbox.RuleReserveBelowTarget && row.Reading != "" {
		pgScreenSub(t.c.Key("cause"), t.p, row.Reading)
	}
	if len(sandboxNotReadyMembers(row)) > 0 && sbScreenWrapLink(t.c.Key("members"), t.p, "Show all members that aren’t ready", 12).Clicked() {
		t.a.sbScreenShow(sandboxTabSandboxes, sbScreenFilter{pool: it.key, state: sbScreenNotReady})
	}
}

func sbScreenWrapLink(c *ui.Context, p *palette, label string, size float32) ui.Element {
	l := ui.Text(c, label).FontSize(size).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).Wrap().MinWidth(0)
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	return l
}

func (t *sbScreenTable) template(it *sbScreenItem) {
	name := agentsandbox.WarmPoolTemplate(it.u)
	if name == "" {
		t.absent("no template", "")
		return
	}
	ns := it.u.GetNamespace()
	key := sandboxObjectKey("SandboxWarmPool", ns, it.u.GetName())
	presence := agentsandbox.Unread
	if pool := t.a.sandbox.server.pool(key); pool != nil && pool.Template == name {
		presence = pool.TemplatePresence
	}
	if row := t.a.sandbox.server.row(key); row != nil {
		for _, r := range row.Relations {
			if r.Role == "template" && r.Ref.Name == name {
				presence = r.Presence
			}
		}
	}
	if presence != agentsandbox.Present {
		t.missing(name, presence == agentsandbox.Absent)
		return
	}
	t.link(agentsandbox.Ref{Kind: "SandboxTemplate", Group: sandboxExtGroup, Namespace: ns, Name: name}, 14)
}

// claims are the claims that name a warm pool, unknown where they were not
// all read.
func (t *sbScreenTable) claims(it *sbScreenItem) {
	if !t.a.sandbox.lists[sandboxTabClaims].readIn(it.u.GetNamespace()) {
		t.absent("unknown", "")
		return
	}
	n := t.data.claims[it.key]
	if n.total == 0 {
		t.absent("none", "")
		return
	}
	if sbScreenWrapLink(t.c.Key("claims"), t.p, fmt.Sprintf("%d referencing", n.total), 14).Clicked() {
		t.a.sbScreenShow(sandboxTabClaims, sbScreenFilter{pool: it.key})
	}
	detail := fmt.Sprintf("%d currently bound", n.bound)
	if n.expired > 0 {
		detail += fmt.Sprintf(" · %d expired", n.expired)
	}
	pgScreenSub(t.c, t.p, detail)
}
