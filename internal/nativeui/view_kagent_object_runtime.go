package nativeui

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/kagent"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// The Sessions and Revisions tabs of an Agent's page, and the sessions its
// drawer shows (KagentRuntimeTabs.tsx, KagentAgentSessions.tsx).

// connection is Substrate's, once it was asked; away says its answers can't
// be used.
func (o *kaObject) connection() (status *subStatus, loading, away bool) {
	s := &o.runtime.status
	switch {
	case s.ok:
		return &s.data, false, subAway(s.data.APITier)
	case s.err == nil:
		return nil, true, false
	}
	return nil, false, true
}

func (a *App) kaObjSessionsTab(c *ui.Context, p *palette, d *detailState) {
	o := a.kaObj(d)
	status, loading, away := o.connection()
	if loading {
		pgScreenLoading(c, p, "Checking Substrate connection…")
		return
	}
	if away {
		cnpgScroll(c, func() { a.kaObjAwayNotice(c, p, status) })
		return
	}
	a.kaObjPollActors(d, o)
	cnpgScroll(c, func() {
		box := ui.Column(c.Key("body")).Gap(16).MinWidth(0)
		box.Children(func() {
			cnpgCard(c.Key("sessions"), p, "Sessions", nil, func() { a.kaObjSessions(c, p, d, o) })
			l := &o.actors
			if slices.ContainsFunc(l.data.Rows, func(r substrate.ActorRow) bool { return r.State == substrate.StateCrashed }) {
				ui.Column(c.Key("recover")).MinWidth(0).Children(func() {
					subNotice(c, p, "Recover crashed sessions through kagent’s SessionService/RevertSession, or stop active turns and delete the chat in kagent. Moving or reverting the actor directly can lose the session.")
				})
			}
			pgScreenStale(c, p, l.err, l.ok, l.at)
			ui.Column(c.Key("actors")).MinWidth(0).Children(func() {
				if l.err != nil && !l.ok {
					subNotice(c, p, kaSessionsFailure(l.err, d.namespace, d.name))
					return
				}
				a.kaObjActors(c, p, d, o)
			})
			ui.Text(c.Key("outcomes"), "Conversation outcomes: not visible to Radar.").FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0)
		})
		o.width = box.LayoutBounds().W
	})
}

// kaObjSessions is how many sessions the Agent has, on which revisions and in
// which states, and the few that need attention.
func (a *App) kaObjSessions(c *ui.Context, p *palette, d *detailState, o *kaObject) {
	a.kaObjPollSessions(d, o)
	x := o.sessionsNow()
	switch {
	case x != nil:
	case o.sessions.err == nil:
		ui.Text(c.Key("loading"), "Reading this Agent’s sessions from Substrate…").FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0)
		return
	default:
		ui.Column(c.Key("failed")).MinWidth(0).Children(func() { subNotice(c, p, kaSessionsFailure(o.sessions.err, d.namespace, d.name)) })
		return
	}
	say, now := kaObjSessionsSay(x, d.namespace, d.name), time.Now()
	pgScreenStale(c, p, o.sessions.err, true, o.sessions.at)
	ui.Row(c.Key("head")).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
		ui.RichText(c, ui.Span{Text: say.count, Weight: 500, Color: p.Text}, ui.Span{Text: say.rest}).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		if x.Sessions.Total > 0 && vlScreenLink(c.Key("list"), p, "List its sessions in Agent Substrate →", 14).Clicked() {
			a.kaOpenSessions(d.kaRef())
		}
	})
	if say.lower != "" {
		pgHASmall(c.Key("lower"), say.lower, p.Text3).Selectable()
	}
	if x.Sessions.Total > 0 {
		a.subStateBar(c.Key("states"), p, &x.Sessions, !x.Complete, nil)
	}
	if len(x.Attention) > 0 {
		ui.Column(c.Key("attention")).Gap(6).MinWidth(0).Children(func() {
			for i := range x.Attention {
				a.kaObjAttentionRow(c.Key(i), p, d, &x.Attention[i], now)
			}
		})
	}
	if say.ambiguous != "" {
		pgHASmall(c.Key("ambiguous"), say.ambiguous, p.Text2).Selectable()
	}
	if say.hint != "" {
		pgHASmall(c.Key("hint"), say.hint, p.Text2).Selectable()
	}
}

func (a *App) kaObjAttentionRow(c *ui.Context, p *palette, d *detailState, r *substrate.ActorRow, now time.Time) {
	ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		subActorBadge(c, r.State, r.WorkerImpact, r.UpdateTime)
		name := r.Name
		if r.Kagent != nil {
			name = subShortSession(r.Kagent.SessionID)
		}
		if vlScreenLink(c.Key("open"), p, "session "+name, 12.5).Font(fontMono).Clicked() {
			a.kaObjOpenActor(d, substrate.Ref{Atespace: r.Atespace, Name: r.Name})
		}
		if text, hover := subActorStateText(r); text != "" {
			pgHASmall(c.Key("why"), text, p.Text2).Tooltip(orDefault(hover, text))
		}
		if !r.UpdateTime.IsZero() {
			small(c.Key("when"), subRelativeTime(r.UpdateTime, now), p.Text3).Tooltip(subLocalTime(r.UpdateTime))
		}
	})
}

func (a *App) kaObjActors(c *ui.Context, p *palette, d *detailState, o *kaObject) {
	l := &o.actors.data
	if !o.actors.ok {
		pgScreenSection(c, p, "", "Loading actors…", "", 0, nil, nil)
		return
	}
	if len(l.Rows) == 0 {
		pgScreenSection(c, p, "", subActorNone(l, false), "", 0, nil, nil)
		return
	}
	wide := o.width == 0 || o.width >= sbScreenWideAt
	cols := []pgScreenCol{{title: "Session", share: 25}, {title: "State", share: 23}, {title: "Revision", share: 15}, {title: "Worker or last node", share: 18}, {title: "Saved session state", share: 19}}
	if wide {
		cols = []pgScreenCol{{title: "Session", share: 27}, {title: "State", share: 19}, {title: "Revision", share: 14}, {title: "Worker or last node", share: 13}, {title: "Saved session state", share: 18}, {title: "Updated", share: 9}}
	}
	cols = append(cols, pgScreenCol{width: 76})
	rows := make([]pgScreenRow, len(l.Rows))
	for i := range l.Rows {
		r := &l.Rows[i]
		cells := []func(){
			func() {
				name := r.Name
				if r.Kagent != nil {
					name = "session " + subShortSession(r.Kagent.SessionID)
				}
				subActorLine(c, name, p.Text).Font(fontMono).FontSize(12.5).FontWeight(500).Tooltip(r.Name)
			},
			func() { subActorStateCell(c, p, r) },
			func() {
				which, revision := kaObjSessionRevision(r)
				small(c, which, p.Text)
				if revision != "" {
					smallLines(c, revision, p.Text3).Font(fontMono)
				}
			},
			func() { subActorWorkerCell(c, p, r) },
			func() { kaObjSavedCell(c, p, r) },
		}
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
		rows[i] = pgScreenRow{key: r.Atespace + "/" + r.Name, label: "Open actor " + r.Name,
			open: func() { a.kaObjOpenActor(d, substrate.Ref{Atespace: r.Atespace, Name: r.Name}) }, cells: cells}
	}
	ui.Column(c).Gap(8).MinWidth(0).Opacity(cond[float32](o.actorHeld, 0.6, 1)).Children(func() {
		pgScreenTable(c.Key("rows"), p, cond[float32](wide, 900, 720), cols, rows)
		a.kaObjPager(c.Key("pager"), p, o, l)
	})
}

// kaObjSessionRevision is which of the Agent's revisions a session runs.
func kaObjSessionRevision(r *substrate.ActorRow) (which, revision string) {
	k := r.Kagent
	if k == nil || k.Kind != substrate.KagentAgentSession {
		return "Unattributed", ""
	}
	return cond(k.NewSessions, "Current", cond(k.EarlierRevision, "Earlier", "Latest change")), kagent.ShortRevision(k.Revision)
}

// kaObjSavedCell is the session's newest snapshot: what resuming it restores.
func kaObjSavedCell(c *ui.Context, p *palette, r *substrate.ActorRow) {
	s := r.NewestSnapshot
	if s == nil {
		subActorSnapshotCell(c, p, r)
		return
	}
	d := subDurable(*s)
	fidelity := cond(s.Fidelity == "volumes", "saved files on attached volumes, without process memory", subFidelityLabel(s.Fidelity))
	tip := fmt.Sprintf("Generation %d, %s: %s %s", s.Generation, fidelity, d.Meaning, subResumeSentence(r))
	smallLines(c, fmt.Sprintf("Snapshot generation %d", s.Generation), p.Text).Tooltip(tip)
	if d.Level == health.LevelHealthy {
		return
	}
	text := d.Label
	if s.Durable == substrate.DurableNone && s.Locality != "" {
		text = "only on its node"
	}
	smallLines(c, text, sandboxInk(p, d.Level)).Tooltip(tip)
}

func (a *App) kaObjPager(c *ui.Context, p *palette, o *kaObject, l *subActorList) {
	if l.Total == nil || *l.Total == 0 {
		return
	}
	page, pages := o.actorPage, (*l.Total+subActorPageSize-1)/subActorPageSize
	text := fmt.Sprintf("%s–%s of %s%s · %s", groupedInt(l.Offset+1), groupedInt(l.Offset+len(l.Rows)), cond(subActorPartial(l), "at least ", ""), groupedInt(*l.Total), subActorSortSaid("attention"))
	if o.actorHeld {
		text = fmt.Sprintf("Loading page %d… showing the page before until it arrives", page+1)
	}
	ui.Row(c).GapX(12).GapY(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		smallLines(c, text, p.Text3)
		if pages < 2 {
			return
		}
		if a.settingsButton(c.Key("prev"), "Previous", setSecondary, page == 0) {
			o.turnActors(page - 1)
		}
		if a.settingsButton(c.Key("next"), "Next", setSecondary, page+1 >= pages) {
			o.turnActors(page + 1)
		}
	})
}

// --- Revisions

func (a *App) kaObjRevisionsTab(c *ui.Context, p *palette, d *detailState) {
	o := a.kaObj(d)
	status, loading, away := o.connection()
	var data *kagentAgentSessions
	var all *subTplList
	var templates []substrate.TemplateRow
	if !loading && !away {
		a.kaObjPollSessions(d, o)
		data = o.sessionsNow()
	}
	if data != nil {
		subWorkerPoll(a, o.due, "templates", &o.templates, "/substrate/templates", nil)
		if t, ok := o.templates.shown(); ok {
			all, templates = t, kaObjTemplates(t.Templates, d.namespace, d.name)
		}
	}
	change := kaObjLatestChange(kagentKindReading(kagent.KindAgent, d.read.Resource, time.Now()))
	rows, total := kaObjRevisions(kagent.ReadAgentRevisions(bkUnstructured(d.read.Resource)), change, data, templates)
	if len(rows) == 0 && (loading || !away && data == nil && o.sessions.err == nil) {
		pgScreenLoading(c, p, "Reading revisions…")
		return
	}
	cnpgScroll(c, func() {
		if away {
			ui.Column(c.Key("away")).MinWidth(0).Children(func() { a.kaObjAwayNotice(c, p, status) })
		} else if data == nil && o.sessions.err != nil {
			ui.Column(c.Key("failed")).MinWidth(0).Children(func() { subNotice(c, p, kaSessionsFailure(o.sessions.err, d.namespace, d.name)) })
		}
		if data != nil && o.sessions.err != nil {
			pgScreenStale(c, p, o.sessions.err, true, o.sessions.at)
		} else if data != nil {
			pgScreenStale(c, p, o.templates.err, o.templates.ok, o.templates.at)
		}
		empty := "No attributed templates in what Radar can read."
		switch {
		case data == nil:
			empty = "No revisions reported in the Agent’s status."
		case o.templates.err != nil:
			empty = "Templates could not be read."
		case !o.templates.ok:
			empty = "Reading templates…"
		}
		footer := ""
		if total > len(rows) {
			footer = fmt.Sprintf("Showing %d of %d revisions.", len(rows), total)
		}
		cols := []pgScreenCol{{title: "Revision", share: 30}, {title: "Role", share: 70}}
		if data != nil {
			cols = []pgScreenCol{{title: "Revision", share: 19}, {title: "Role", share: 28}, {title: "Template created", share: 20}, {title: "Golden snapshot", share: 19}, {title: "Sessions", share: 14}}
		}
		out := make([]pgScreenRow, len(rows))
		for i, r := range rows {
			out[i] = pgScreenRow{key: orDefault(r.revision, "latest-change"), cells: a.kaObjRevisionCells(c, p, o, r, change, data, all)}
		}
		pgScreenSection(c.Key("revisions"), p, "", empty, footer, 0, cols, out)
		if data == nil {
			return
		}
		pgHASmall(c.Key("times"), "A template’s creation time is when Substrate created it. kagent reports no time when a revision became prepared.", p.Text3)
		for i, n := range kaObjRevisionNotes(data, templates) {
			ui.Column(c.Key(fmt.Sprint("note", i))).MinWidth(0).Children(func() { subNotice(c, p, n) })
		}
		if n := kaObjHinted(data); n != "" {
			ui.Column(c.Key("hinted")).MinWidth(0).Children(func() {
				pgScreenNotice(c, p, func() {
					ui.Text(c, n).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
					if vlScreenLink(c.Key("inspect"), p, "Inspect unattributed sessions →", 14).AlignSelf(ui.Start).Clicked() {
						a.subShowActors(map[string]string{"kagent": "unattributed", "atespace": d.namespace})
					}
				})
			})
		}
	})
}

func (a *App) kaObjRevisionCells(c *ui.Context, p *palette, o *kaObject, r kaObjRevision, change string, data *kagentAgentSessions, all *subTplList) []func() {
	cells := []func(){
		func() {
			e := ui.Text(c, r.name(change)).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			if r.revision != "" {
				e.Tooltip(r.revision)
			}
		},
		func() {
			text, sub := r.role(change)
			pgScreenText(c, text, p.Text)
			if sub != "" {
				pgScreenSub(c, p, sub)
			}
		},
	}
	if data == nil {
		return cells
	}
	return append(cells,
		func() {
			if r.template == nil {
				smallLines(c, cond(r.desired && !r.current, "No prepared template read", "Not reported or unread"), p.Text3)
				return
			}
			x := a.kaObjPollCreated(o, subTplRef(*r.template))
			t, ok := x.shown()
			switch {
			case ok && t.Spec != nil && !t.Spec.CreateTime.IsZero():
				small(c, subRelativeTime(t.Spec.CreateTime, time.Now()), p.Text).Tooltip(subLocalTime(t.Spec.CreateTime))
			case !x.ok && x.err == nil:
				small(c, "Reading…", p.Text)
			default:
				smallLines(c, "Not reported or unread", p.Text)
			}
		},
		func() {
			if r.template == nil {
				pgScreenText(c, "Unknown", p.Text)
				return
			}
			subTplGolden(*r.template, false).draw(c)
		},
		func() {
			full := all != nil && all.Coverage.Actors != nil && all.Coverage.Actors.State == "full"
			pgScreenText(c, r.sessions(data.Complete, full), p.Text)
		},
	)
}
