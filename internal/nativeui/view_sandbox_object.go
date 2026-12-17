package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// sandboxCrumb is where the object lives: Agent Sandbox / <its kind's list> /.
func (a *App) sandboxCrumb(c *ui.Context, p *palette, d *detailState) {
	link := func(key, label string) bool {
		l := ui.Text(c.Key(key), label).FontSize(13).TextColor(p.Text3).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).SingleLine()
		if l.Hovered() {
			l.TextColor(p.Text).Underline()
		}
		return l.Clicked()
	}
	ui.Row(c.Key("sandbox-crumb")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Icon(c, lucide.Boxes()).FontSize(14).TextColor(p.Text3)
		if link("home", "Agent Sandbox") {
			a.setKind(pageSandbox)
		}
		small(c, "/", p.Text3).FontSize(13)
		if link("list", sbObjKinds[d.item.Group+"/"+d.item.Kind]) {
			a.sbObjList(d.item.Kind, "", "", false)
		}
		small(c, "/", p.Text3).FontSize(13)
	})
}

// sandboxObjectOverview is the composed Overview: Radar's reading where it
// needs attention, the facts, and the controller's own conditions.
func (a *App) sandboxObjectOverview(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	o, obj := a.sbObj(d), d.read.Resource
	var own, folded []agentsandbox.Attention
	if o.ws.ok {
		own, folded = sbObjReadings(&o.ws.data, d.item.Kind, d.namespace, d.name)
	}
	rows := slices.Concat(own, folded)
	u := sbObjTyped(d.item.Kind, obj)
	reading := sandboxReadingOf(u)
	v := sbObjView{a: a, d: d, o: o, obj: obj, u: u, own: own, reading: reading, level: reading.Level, now: time.Now()}
	if l := o.server.tone(sandboxObjectKey(d.item.Kind, d.namespace, d.name)); l != "" {
		v.level = l
	}
	cnpgScroll(c, func() {
		for i, r := range rows {
			a.sbObjCallout(c.Key(fmt.Sprint("row", i)), p, v, r)
		}
		switch {
		case len(own) == 0 && (o.ws.ok || o.ws.err != nil):
			a.objectFactsStart(c, tk, d)
		case d.facts != nil:
			for i, g := range d.read.RelatedFindings {
				a.relatedFindings(c.Key(fmt.Sprint("related", i)), tk, p, d.facts, g)
			}
		}
		blocks := []pgHABlock{{Title: "At a glance", Rows: v.glance()}, {Title: "About", Rows: v.about()}}
		if others := sbObjOtherConditions(obj, reading.Text, rows); len(others) > 0 {
			blocks = append(blocks, pgHABlock{Title: "Also reported", Draw: func(c *ui.Context) { a.sbObjOthers(c, p, obj, others) }})
		}
		a.pgHABlocks(c, p, d.full, blocks)
		if conds := list(obj, "status", "conditions"); len(conds) > 0 || d.item.Kind != "SandboxWarmPool" {
			fold := func(c *ui.Context) {
				a.pgHAConditionsFold(c, p, d, "sb-conditions", "Controller conditions", "The controller has not reported status.conditions.", conds)
			}
			if d.full {
				cnpgCard(c.Key("conditions"), p, "", nil, func() { fold(c) })
			} else {
				fold(c.Key("conditions"))
			}
		}
		a.objectFactsEnd(c, d)
	})
}

func (a *App) sbObjCallout(c *ui.Context, p *palette, v sbObjView, r agentsandbox.Attention) {
	d := v.d
	self := r.Subject.Kind == d.item.Kind && r.Subject.Namespace == d.namespace && r.Subject.Name == d.name
	var pod map[string]any
	if self {
		pod = v.o.podNow()
	}
	x := sbObjProblemOf(r, pod)
	ink := sandboxInk(p, sandboxSeverityLevel(r.Severity))
	logs := d.full && self && d.item.Kind == "Sandbox" && r.Rule == agentsandbox.RuleFailed && sbObjLogReason(r.Reason) && v.o.podName != "" && a.sbObjLogs(d.namespace)
	about := !self && r.Subject.Kind != d.item.Kind
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Shrink(0).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, r.Title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0).Selectable()
			if x.detail != "" {
				pgHASmall(c.Key("detail"), x.detail, p.Text2).Selectable()
			}
			if len(x.related) > 0 {
				ui.Box(c.Key("related")).MinWidth(0).Children(func() { a.pgHADrawLine(c, p, sbObjRelated(x)) })
			}
			if x.next != "" {
				ui.RichText(c.Key("next"), ui.Span{Text: "Next step: ", Weight: 500}, ui.Span{Text: x.next}).FontSize(12).LineHeight(1.45).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			}
			if r.RawDetail != "" {
				a.pgHAFold(c.Key("raw"), p, d, "sb-raw/"+r.ID, orDefault(r.RawDetailLabel, "Original evidence"), "", false, func() {
					pgHASmall(c, r.RawDetail, p.Text2).Selectable()
				})
			}
			if !about && !r.Issue && !logs {
				return
			}
			ui.Row(c.Key("meta")).Gap(12).Wrap().AlignItems(ui.Center).MinWidth(0).MarginTop(2).Children(func() {
				if about {
					l := pgLine(pgFaint(r.Subject.Kind+" "), pgTo(r.Subject.Kind, r.Subject.Group, r.Subject.Namespace, r.Subject.Name, ""))
					l.Small = true
					ui.Box(c.Key("subject")).Children(func() { a.pgHADrawLine(c, p, l) })
				}
				if r.Issue && pgHALink(c.Key("issue"), p, "See in Issues →") {
					a.sbObjOpenIssue(d, self)
				}
				if logs && pgHALink(c.Key("logs"), p, "Pod logs →") {
					a.sbObjPodLogs(d.namespace, v.o.podName)
				}
			})
		})
	})
}

// sbObjOpenIssue opens the issue Radar lists for the object itself, or Issues
// when the row is about another one.
func (a *App) sbObjOpenIssue(d *detailState, self bool) {
	if self && d.facts != nil {
		for _, is := range d.facts.issues.data.Issues {
			if is.Kind == d.item.Kind && is.Name == d.name && is.Namespace == d.namespace {
				a.openIssue(is.ID)
				return
			}
		}
	}
	a.setKind(pageIssues)
}

func sbObjRelated(x sbObjProblem) pgHALine {
	l := pgHALine{Small: true, Runs: []pgHARun{pgDim(x.lead + " ")}}
	shown := x.related[:min(3, len(x.related))]
	more := len(x.related) - len(shown)
	for i, r := range shown {
		if i > 0 {
			l.Runs = append(l.Runs, pgDim(cond(i == len(shown)-1 && more == 0, " and ", ", ")))
		}
		l.Runs = append(l.Runs, pgTo(r.Kind, r.Group, r.Namespace, r.Name, ""))
	}
	l.Runs = append(l.Runs, pgDim(cond(more > 0, fmt.Sprintf(" and %d more", more), "")+"."))
	return l
}

func (a *App) sbObjPodLogs(ns, pod string) {
	a.openRef("Pod", "", ns, pod)
	if d := a.detail; d != nil && d.item.Kind == "Pod" && d.name == pod {
		a.openFull(tabLogs)
	}
}

// ---- Facts

// sbObjView is what one frame of an object's facts is drawn from.
type sbObjView struct {
	a       *App
	d       *detailState
	o       *sbObject
	obj     map[string]any
	u       *unstructured.Unstructured
	own     []agentsandbox.Attention
	reading sandboxReading
	level   health.Level // the server's severity where it has a row
	now     time.Time
}

// sbObjState is a row of one reading with its dot, and its source beneath.
func sbObjState(a *App, label, text, source string, level health.Level) pgHARow {
	return pgHARow{Label: label, Draw: func(c *ui.Context) { sbObjDimension(c, a.pal(), text, source, level) }}
}

func sbObjDimension(c *ui.Context, p *palette, text, source string, level health.Level) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		sandboxDot(c, p, level).MarginTop(5)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, text).FontSize(13).LineHeight(1.45).TextColor(cond(level == health.LevelHealthy, p.Text, sandboxInk(p, level))).Wrap().MinWidth(0).Selectable()
			if source != "" {
				pgHASmall(c, source, p.Text3).Selectable()
			}
		})
	})
}

func (v sbObjView) ref(kind, group, name string) pgHARun {
	return pgTo(kind, group, v.d.namespace, name, "")
}

func (v sbObjView) glance() []pgHARow {
	switch v.d.item.Kind {
	case "Sandbox":
		return v.sandbox()
	case "SandboxClaim":
		return v.claim()
	}
	return v.warmPool()
}

func (v sbObjView) sandbox() []pgHARow {
	label, _ := sandboxReadingLabel(v.reading.Text)
	blocked := v.blocked()
	confirmed := v.reading.Text == "Suspended" && str(conditionOf(v.obj, "Suspended"), "status") == "True"
	var rows []pgHARow
	switch {
	case confirmed:
		rows = append(rows, sbObjState(v.a, "State", "Controller confirms suspension", "Suspended=True (PodTerminated) · Sandbox status", health.LevelNeutral))
	case blocked:
		rows = append(rows, sbObjState(v.a, "State", "Suspension blocked", "Requested: Suspended · Observed: refused (PodNotOwned)", v.level))
	default:
		rows = append(rows, sbObjState(v.a, "State", label, "Ready condition · Sandbox status", v.level))
	}
	if blocked {
		pod, command := health.AgentSandboxPodName(v.u), ""
		for _, r := range v.own {
			if r.Rule == agentsandbox.RuleSuspensionBlocked {
				command = r.Command
				break
			}
		}
		if command == "" && pod != "" {
			command = health.PodOwnersCommand(v.d.namespace, pod)
		}
		r := pgRow("Conflicting Pod", pgLine(v.ref("Pod", "", pod)), pgNote("Not owned by this Sandbox — controller refuses to delete it"))
		if command != "" {
			r.Draw = func(c *ui.Context) { sbObjCommand(c, v.a.pal(), command) }
		}
		rows = append(rows, r)
	} else {
		rows = append(rows, v.podRow(confirmed))
	}
	kind, name := sbObjOwner(v.obj)
	owner := pgRow("Owner", pgLine(pgFaint("none: no warm pool or claim owns it")))
	if kind != "" && name != "" {
		owner.Lines[0] = pgLine(pgTxt(kind+" "), pgMono(name))
	}
	if l := map[string]string{"SandboxClaim": "Claim", "SandboxWarmPool": "Warm pool"}[kind]; l != "" && name != "" {
		owner = pgRow(l, pgLine(v.ref(kind, sandboxExtGroup, name)))
	}
	return append(rows, owner, pgRow("Expiry", v.expiry(kind == "SandboxClaim" && name != "")))
}

// blocked is whether the controller refuses to suspend the Sandbox.
func (v sbObjView) blocked() bool {
	if len(v.own) == 0 {
		return v.reading.Text == "Suspension blocked"
	}
	return slices.ContainsFunc(v.own, func(r agentsandbox.Attention) bool { return r.Rule == agentsandbox.RuleSuspensionBlocked })
}

func (v sbObjView) podRow(confirmed bool) pgHARow {
	pods := sbObjPods(v.d.read.Relationships)
	row := pgRow("Pod")
	switch {
	case len(pods.pods) > 0:
		var l pgHALine
		for i, r := range pods.pods {
			l.Runs = append(l.Runs, pgTxt(cond(i > 0, ", ", "")), pgTo("Pod", "", r.Namespace, r.Name, ""))
		}
		if phase := str(v.o.podNow(), "status", "phase"); phase != "" {
			l.Runs = append(l.Runs, pgDim(" · "+phase))
		}
		if one := pods.one(); one != nil && v.a.sbObjLogs(v.d.namespace) {
			l.Runs = append(l.Runs, pgTxt("  "), pgDo("Logs →", func() { v.a.sbObjPodLogs(one.Namespace, one.Name) }))
		}
		row.Lines = append(row.Lines, l)
	case pods.none:
		row.Lines = append(row.Lines, pgLine(pgDim("none: no Pod Radar can read names this Sandbox as its owner")))
	case confirmed:
		row.Lines = append(row.Lines, pgLine(pgDim("Terminated (reported by controller)")), pgNote("Pod visibility unknown — Radar couldn’t read every Pod that could belong to it"))
	default:
		row.Lines = append(row.Lines, pgLine(pgFaint("unknown: Radar couldn’t read every Pod that could belong to it")))
	}
	if waiting := sbObjWaiting(v.obj, v.o.podNow()); len(waiting) > 0 {
		row.Draw = func(c *ui.Context) {
			p := v.a.pal()
			for i, w := range waiting {
				ui.Column(c.Key(fmt.Sprint("waiting", i))).Gap(2).MarginTop(2).MinWidth(0).Children(func() {
					pgHASmall(c, "Waiting"+cond(w[0] != "", ": "+w[0], ""), cond(fatalWaiting[w[0]], p.Error, p.Text2)).Selectable()
					ui.Row(c).BorderWidth(0, 0, 0, 2).BorderColor(p.Border).PaddingLeft(8).MinWidth(0).Children(func() {
						pgHACode(c, w[1], p.Text2).Grow(1).Basis(0).Selectable()
					})
				})
			}
		}
	}
	return row
}

func (v sbObjView) expiry(claimed bool) pgHALine {
	text, at := sandboxExpiryWords(v.u, v.now)
	ttl := sandboxTTLWords(v.u)
	switch {
	case text != "":
		l := pgLine(pgHARun{Text: text, Shade: shadeDim, Tip: at.Local().Format("Jan 2, 2006, 3:04:05 PM")})
		if ttl != "" {
			l.Runs = append(l.Runs, pgDim(", or "+ttl+" if sooner"))
		}
		return l
	case ttl != "":
		return pgLine(pgDim(ttl))
	case claimed:
		return pgLine(pgHARun{Text: "none of its own", Shade: shadeFaint, Tip: "This Sandbox sets no shutdownTime; its claim’s expiry can still end it."})
	}
	return pgLine(pgFaint("no expiry"))
}

var sbObjCleanup = regexp.MustCompile(`(?i)\bcleanup initiated\b`)

func (v sbObjView) claim() []pgHARow {
	const source = "Ready condition · SandboxClaim status"
	expired := v.reading.Text == "Expired"
	state := sbObjState(v.a, "State", "Expired", source, health.LevelNeutral)
	if !expired {
		label, _ := sandboxReadingLabel(v.reading.Text)
		state = sbObjState(v.a, "State", label, orDefault(sandboxStateMessage(v.u, v.reading), source), v.level)
	}

	pool := pgRow("Requested pool", pgLine(pgFaint("no warm pool")))
	if name := agentsandbox.ClaimWarmPool(v.u); name != "" {
		var ws *sandboxWorkspace
		if v.o.ws.ok {
			ws = &v.o.ws.data
		}
		presence, row := sbObjClaimPool(ws, v.own, v.d.namespace, name)
		l := sbObjPresence(v.ref("SandboxWarmPool", sandboxExtGroup, name), presence)
		if row != nil {
			count := func(n *int64) string {
				if n == nil {
					return "?"
				}
				return fmt.Sprint(*n)
			}
			l.Runs = append(l.Runs, pgDim(" · "+count(row.Ready)+"/"+count(row.Desired)+" ready"))
		}
		browse := pgLine(pgDo("Browse warm pools in this namespace →", func() { v.a.sbObjBrowsePools(v.d.namespace) }))
		browse.Small = true
		pool.Lines = []pgHALine{l, browse}
	}

	bound := pgLine(pgHARun{Text: "not bound", Shade: shadeFaint, Tip: "The claim’s status names no Sandbox now."})
	if name := agentsandbox.ClaimSandbox(v.u); name != "" {
		bound = pgLine(v.ref("Sandbox", sandboxGroup, name))
	} else if expired {
		bound = pgLine(pgFaint("not bound (expired)"))
	}

	expiry := pgRow("Expiry & cleanup", v.expiry(false))
	if expired {
		started := sbObjCleanup.MatchString(str(conditionOf(v.obj, "Ready"), "message"))
		expiry.Lines = append(expiry.Lines, pgNote(cond(started, "Controller initiated cleanup. ", "")+"Cleanup outcome unknown."))
	}
	return []pgHARow{state, pool, pgRow("Bound sandbox", bound), expiry}
}

// sbObjPresence links an object only when it is known to exist.
func sbObjPresence(r pgHARun, presence agentsandbox.Presence) pgHALine {
	switch presence {
	case agentsandbox.Present:
		return pgLine(r)
	case agentsandbox.Absent:
		return pgLine(pgMono(r.Text), pgHARun{Text: "  not found", Shade: shadeBad})
	}
	return pgLine(pgMono(r.Text), pgFaint("  not read"))
}

func (v sbObjView) warmPool() []pgHARow {
	ready := val(v.obj, "status", "readyReplicas")
	if ready == "" && n64(v.obj, "status", "observedGeneration") > 0 {
		ready = "0" // the controller leaves a zero out
	}
	source := "status.readyReplicas / spec.replicas"
	if len(v.own) > 0 {
		if plain, _ := sandboxSchedulerReason(&v.own[0]); plain != "" {
			source = "Can’t schedule · " + plain + " · " + source
		} else if v.own[0].Reading != "" {
			source = v.own[0].Reading + " · " + source
		}
	}
	text := sandboxWarmPoolBadge(v.u, v.o.server).Label + " · " + orDefault(ready, "?") + "/" + orDefault(val(v.obj, "spec", "replicas"), "?") + " ready"
	rows := []pgHARow{sbObjState(v.a, "Warm reserve", text, source, v.level)}

	tmpl := pgRow("Template", pgLine(pgFaint("no template")))
	if name := agentsandbox.WarmPoolTemplate(v.u); name != "" {
		var presence agentsandbox.Presence
		if v.o.ws.ok {
			if r := sbObjPoolRow(&v.o.ws.data, v.d.namespace, v.d.name); r != nil && r.Template == name {
				presence = r.TemplatePresence
			}
		}
		if presence == "" {
			presence = sbObjRelation(v.own, "template", name)
		}
		tmpl.Lines[0] = sbObjPresence(v.ref("SandboxTemplate", sandboxExtGroup, name), presence)
	}
	pool := v.o.poolView(v.d, v.own)
	rows = append(rows, tmpl, v.members(pool), v.claims(pool))
	if e := sbObjPoolWarning(v.o.events.data); e != nil {
		l := pgLine(pgWarn(orDefault(e.Reason, "Warning")))
		if !e.Timestamp.IsZero() {
			l.Runs = append(l.Runs, pgFaint("  "+ago(e.Timestamp)))
		}
		r := pgRow("Controller event", l)
		if e.Message != "" {
			r.Lines = append(r.Lines, pgHALine{Small: true, Runs: []pgHARun{pgDim(e.Message)}})
		}
		rows = append(rows, r)
	}
	return rows
}

// sbObjUnread says why a list of the pool's namespace has nothing to show,
// empty once it was read.
func sbObjUnread(l *sbScreenList, key string) string {
	switch l.state() {
	case sbScreenRead:
		return ""
	case sbScreenFailed:
		if sbScreenDenied(l.err) {
			return "Unknown — no access (missing " + sandboxKindPermission[key] + ")"
		}
		return "Unknown — " + sandboxKindLabel[key] + " couldn’t be read (" + l.err.Error() + ")"
	}
	return "Reading…"
}

// sbObjMembersShown members show here; the Sandboxes list has the rest.
const sbObjMembersShown = 12

func (v sbObjView) members(pool *sbObjPool) pgHARow {
	row := pgRow("Members")
	if len(pool.members) == 0 {
		l := pgLine(pgFaint(sbObjUnread(&v.o.sandboxes, "sandboxes")))
		if v.o.sandboxes.ok {
			l = pgLine(pgDim(cond(pool.membersInFull, "No member sandboxes", "Unknown — Sandboxes in this namespace were not read in full")))
		}
		row.Lines = []pgHALine{l}
		return row
	}
	row.Draw = func(c *ui.Context) {
		p := v.a.pal()
		line := func(c *ui.Context, first, second func()) {
			ui.Row(c).Gap(12).PaddingY(5).AlignItems(ui.Start).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Column(c.Key("first")).Grow(3).Basis(0).MinWidth(0).Children(first)
				ui.Column(c.Key("second")).Grow(2).Basis(0).MinWidth(0).Children(second)
			})
		}
		ui.Column(c).Gap(6).MinWidth(0).Children(func() {
			ui.Column(c).MinWidth(0).Children(func() {
				line(c.Key("head"), func() { small(c, "Sandbox", p.Text3) }, func() { small(c, "State", p.Text3) })
				for _, m := range pool.members[:min(sbObjMembersShown, len(pool.members))] {
					line(c.Key("m/"+m.name),
						func() { v.a.pgHADrawLine(c, p, pgLine(v.ref("Sandbox", sandboxGroup, m.name))) },
						func() { sbObjDimension(c, p, m.label, "", m.level) })
				}
			})
			ui.Row(c).Gap(12).Wrap().Children(func() {
				if slices.ContainsFunc(pool.members, func(m sbObjMember) bool { return m.level != health.LevelHealthy }) && pgHALink(c.Key("notready"), p, "Show not ready →") {
					v.a.sbObjList("Sandbox", v.d.namespace, v.d.name, true)
				}
				if pgHALink(c.Key("all"), p, cond(len(pool.members) > sbObjMembersShown, "View all members →", "View in Sandboxes →")) {
					v.a.sbObjList("Sandbox", v.d.namespace, v.d.name, false)
				}
			})
			if !pool.membersInFull {
				pgHASmall(c, "Partial view — Sandboxes in this namespace were not read in full", p.Text3)
			}
		})
	}
	return row
}

func (v sbObjView) claims(pool *sbObjPool) pgHARow {
	row, text := pgRow("Claims referencing"), sbObjUnread(&v.o.claims, "claims")
	if text == "" && !pool.claimsInFull {
		text = "Unknown — claims in this namespace were not read in full"
	}
	if text == "" && len(pool.claims) == 0 {
		text = "none"
	}
	if text != "" {
		row.Lines = []pgHALine{pgLine(pgFaint(text))}
		return row
	}
	row.Lines = []pgHALine{pgLine(
		pgTxt(fmt.Sprintf("%d referencing · %d currently bound", len(pool.claims), pool.bound)+cond(pool.expired > 0, fmt.Sprintf(" · %d expired", pool.expired), "")+"  "),
		pgDo("View claims →", func() { v.a.sbObjList("SandboxClaim", v.d.namespace, v.d.name, false) }))}
	row.Draw = func(c *ui.Context) {
		p := v.a.pal()
		ui.Row(c).Gap(6).Wrap().MinWidth(0).MarginTop(4).Children(func() {
			for _, m := range pool.claims[:min(6, len(pool.claims))] {
				b := ui.ButtonBase(c.Key("c/"+m.name)).Label(m.name).Row().Gap(6).Padding(3, 8).Radius(6).Border(1, p.Border).Background(p.Base).AlignItems(ui.Center).Cursor(ui.CursorPointer).MinWidth(0)
				if b.Hovered() {
					b.Border(1, p.Accent)
				}
				b.Children(func() {
					sandboxDot(c, p, m.level)
					ui.Text(c, m.name).Font(fontMono).FontSize(12).TextColor(p.Text).SingleLine().TruncateMiddle().MinWidth(0)
					small(c, m.label, p.Text3).Shrink(0)
				})
				if b.Clicked() {
					v.a.openRef("SandboxClaim", sandboxExtGroup, v.d.namespace, m.name)
				}
			}
		})
	}
	return row
}

func (v sbObjView) about() []pgHARow {
	mono := func(label, value, missing string) pgHARow {
		return pgRow(label, pgLine(cond(value != "", pgMono(value), pgFaint(missing))))
	}
	text := func(label, value, missing string) pgHARow {
		return pgRow(label, pgLine(cond(value != "", pgTxt(value), pgFaint(missing))))
	}
	created := pgRow("Created", pgLine(pgFaint("unknown")))
	if t := parseTime(str(v.obj, "metadata", "creationTimestamp")); !t.IsZero() {
		created.Lines[0] = pgLine(pgHARun{Text: ago(t), Shade: shadeDim, Tip: t.Local().Format("Jan 2, 2006, 3:04:05 PM")})
	}
	switch v.d.item.Kind {
	case "Sandbox":
		var rows []pgHARow
		if cts := sbObjContainers(v.obj); len(cts) > 0 {
			r := pgRow(cond(len(cts) == 1, "Image", "Images"))
			for _, ct := range cts {
				if len(cts) > 1 {
					r.Lines = append(r.Lines, pgNote(ct.name+cond(ct.init, " (init)", "")))
				}
				r.Lines = append(r.Lines, pgLine(cond(ct.image != "", pgMono(ct.image), pgFaint("no image set"))))
			}
			rows = append(rows, r)
		}
		node := pgRow("Node", pgLine(pgFaint("not reported")))
		if n := str(v.obj, "status", "nodeName"); n != "" {
			node.Lines[0] = pgLine(pgTo("Node", "", "", n, ""))
		}
		return append(rows,
			text("Operating mode", orDefault(str(v.obj, "spec", "operatingMode"), "Running"), ""),
			text("Shutdown policy", str(v.obj, "spec", "shutdownPolicy"), "not set"),
			text("Failed pod policy", str(v.obj, "spec", "failedPodPolicy"), "not set"),
			node, created)
	case "SandboxClaim":
		return []pgHARow{text("Shutdown policy", str(v.obj, "spec", "lifecycle", "shutdownPolicy"), "not set"), created}
	}
	observed := mono("Observed generation", val(v.obj, "status", "observedGeneration"), "not reported")
	if seen, ok := num(v.obj, "status", "observedGeneration"); ok {
		if spec := n64(v.obj, "metadata", "generation"); seen < spec {
			observed.Lines[0].Runs = append(observed.Lines[0].Runs, pgFaint(fmt.Sprintf("  (spec is %d)", spec)))
		}
	}
	return []pgHARow{mono("Desired replicas", val(v.obj, "spec", "replicas"), "not set"), observed, created}
}

func (a *App) sbObjOthers(c *ui.Context, p *palette, obj map[string]any, others []map[string]any) {
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		for i, x := range others {
			shade := cond(sbObjConditionTone(obj, x) == sbCondWarning, shadeWarn, shadeBad)
			ui.Column(c.Key(i)).MinWidth(0).Children(func() {
				l := pgLine(pgHARun{Text: str(x, "type") + "=" + str(x, "status"), Shade: shade})
				if r := str(x, "reason"); r != "" {
					l.Runs = append(l.Runs, pgFaint(" ("+r+")"))
				}
				a.pgHADrawLine(c, p, l)
				if m := str(x, "message"); m != "" {
					pgHASmall(c, m, p.Text2).Selectable()
				}
			})
		}
	})
}

func sbObjCommand(c *ui.Context, p *palette, command string) {
	ui.Row(c).Gap(4).MarginTop(4).Padding(2, 2, 2, 8).Radius(6).Border(1, p.Border).Background(p.Elevated).AlignItems(ui.Center).AlignSelf(ui.Start).MinWidth(0).Children(func() {
		ui.Text(c, command).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().Shrink(1).MinWidth(0).Selectable()
		setCopy(c, command, "Copy command")
	})
}

// ---- The drawer's actions

// sandboxActionStrip is where the drawer goes next from the object.
func (a *App) sandboxActionStrip(c *ui.Context, d *detailState) {
	if !isSandboxObject(d.item) || d.full || !d.loaded || d.err != nil || d.read.Resource == nil {
		return
	}
	type action struct {
		label string
		do    func()
	}
	var actions []action
	add := func(label string, do func()) { actions = append(actions, action{label, do}) }
	ns, name := d.namespace, d.name
	o, u := a.sbObj(d), sbObjTyped(d.item.Kind, d.read.Resource)
	switch d.item.Kind {
	case "Sandbox":
		v := sbObjView{reading: sandboxReadingOf(u)}
		if o.ws.ok {
			v.own, _ = sbObjReadings(&o.ws.data, d.item.Kind, ns, name)
		}
		conflicting := ""
		if v.blocked() {
			conflicting = health.AgentSandboxPodName(u)
		}
		if pod := sbObjPods(d.read.Relationships).one(); conflicting != "" {
			add("Open conflicting Pod", func() { a.openRef("Pod", "", ns, conflicting) })
		} else if pod != nil {
			if a.sbObjLogs(ns) {
				add("Pod logs", func() { a.sbObjPodLogs(pod.Namespace, pod.Name) })
			}
			add("Open Pod", func() { a.openRef("Pod", "", pod.Namespace, pod.Name) })
		}
	case "SandboxClaim":
		if s := agentsandbox.ClaimSandbox(u); s != "" {
			add("Open Sandbox", func() { a.openRef("Sandbox", sandboxGroup, ns, s) })
		}
		add("Browse warm pools", func() { a.sbObjBrowsePools(ns) })
	case "SandboxWarmPool":
		add("View sandboxes", func() { a.sbObjList("Sandbox", ns, name, false) })
		add("View claims", func() { a.sbObjList("SandboxClaim", ns, name, false) })
	}
	if len(actions) == 0 {
		return
	}
	ui.Row(c.Key("sandbox-strip")).Shrink(0).Gap(6).AlignItems(ui.Center).MinWidth(0).Padding(8, 16, 0, 16).Children(func() {
		for _, x := range actions {
			if a.settingsButton(c.Key(x.label), x.label, setSecondary, false) {
				x.do()
			}
		}
	})
}

// ---- Spec & status

// sandboxSpecTab is the object as any custom resource shows, with its
// conditions last and folded: the Overview already says what they mean.
func (a *App) sandboxSpecTab(c *ui.Context, d *detailState) {
	p, conds := a.pal(), sbObjSortedConditions(d.read.Resource)
	a.objectScroll(c, func() {
		for i, s := range sectionsFor(d.item, d.read.Resource, time.Now()) {
			if s.Title == "Metadata" && len(conds) > 0 {
				a.pgHAFold(c.Key("conditions"), p, d, "sb-spec-conditions", fmt.Sprintf("Conditions (%d)", len(conds)), "", false, func() {
					sbObjConditionRows(c, p, d.read.Resource, conds)
				})
			}
			a.overviewSection(c.Key(i), d, s)
		}
	})
}

// sbObjSortedConditions puts problems first, then goes by type.
func sbObjSortedConditions(obj map[string]any) []map[string]any {
	conds := list(obj, "status", "conditions")
	slices.SortStableFunc(conds, func(a, b map[string]any) int {
		if x, y := sbObjConditionTone(obj, a).problem(), sbObjConditionTone(obj, b).problem(); x != y {
			return cond(x, -1, 1)
		}
		return strings.Compare(str(a, "type"), str(b, "type"))
	})
	return conds
}

func sbObjConditionRows(c *ui.Context, p *palette, obj map[string]any, conds []map[string]any) {
	ui.Column(c).Gap(10).MarginLeft(22).MinWidth(0).Children(func() {
		for i, x := range conds {
			tone := sbObjConditionTone(obj, x)
			icon, ink := lucide.CircleAlert(), p.Text3
			switch tone {
			case sbCondOK:
				icon, ink = lucide.CircleCheck(), p.Success
			case sbCondNeutral:
				icon = lucide.Minus()
			case sbCondUnknown:
				ink = p.Warning
			case sbCondWarning:
				icon, ink = lucide.TriangleAlert(), p.Warning
			case sbCondFail:
				icon, ink = lucide.CircleX(), p.Error
			}
			ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
				ui.Icon(c, icon).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
						ui.Text(c, str(x, "type")).FontSize(13).FontWeight(500).TextColor(p.Text).Selectable()
						webBadge(c, orDefault(str(x, "status"), "Unknown"), cond(tone == sbCondFail || tone == sbCondUnclear, ToneUnhealthy, ToneNeutral))
						if r := str(x, "reason"); r != "" {
							pgHASmall(c, "("+r+")", p.Text3).Selectable()
						}
					})
					if m := str(x, "message"); m != "" {
						pgHASmall(c.Key("message"), m, p.Text2).Selectable()
					}
					if at := parseTime(str(x, "lastTransitionTime")); !at.IsZero() {
						pgHASmall(c.Key("last"), "Last transition: "+ago(at), p.Text3).Tooltip(str(x, "lastTransitionTime"))
					}
				})
			})
		}
	})
}

// ---- Lists

// sbObjList opens a kind's list, narrowed to what one warm pool owns and serves
// when one is named.
func (a *App) sbObjList(kind, namespace, pool string, notReady bool) {
	tab, ok := sbScreenTabOf(KindItem{Kind: kind, Group: cond(kind == "Sandbox", sandboxGroup, sandboxExtGroup)})
	if !ok {
		return
	}
	f := sbScreenFilter{state: cond(notReady, sbScreenNotReady, "")}
	if pool != "" {
		f.pool = namespace + "/" + pool
	}
	a.sbScreenShow(tab, f)
}

// sbObjBrowsePools opens the warm pools of one namespace.
func (a *App) sbObjBrowsePools(namespace string) {
	// Where the pick scopes Radar's cache, one link must not rebuild it.
	if a.ns.scope == nil || !a.ns.scope.CacheScoped {
		a.setNamespaces([]string{namespace})
	}
	a.sbObjList("SandboxWarmPool", "", "", false)
}
