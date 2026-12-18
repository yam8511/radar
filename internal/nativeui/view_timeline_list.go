package nativeui

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The Timeline as a list of what happened, newest first, as the web UI's
// TimelineList: repeated trouble folded into one card, and the steps Kubernetes
// takes on its own left out until asked for.

// listLimit is how many events of each sort the list takes.
const listLimit = 2000

type timelineListState struct {
	rows ui.ListState
	open map[string]bool
	// sent is the window the list gave the strip. Another one there means the
	// user moved the band.
	sent        msRange
	first, last int

	key         string
	items       []listItem
	routine     int
	truncated   bool
	onlyRoutine bool
	shown       int // the events listed, before folding
	selected    string
}

// listItem is one row: a group's caption, or one or several events.
type listItem struct {
	key   string
	group string
	n     int
	event *TimelineEvent
	// first is the oldest of the repeats that event stands for.
	first *TimelineEvent
	count int
	// others are the rest of a child's problems, behind event.
	others []*TimelineEvent
	nested bool
}

// managed reports an object that something else runs.
func (e *TimelineEvent) managed() bool {
	return e.Owner != nil || e.Kind == "ReplicaSet" || e.Kind == "Pod" || e.Kind == "Event"
}

func (e *TimelineEvent) problem() bool { return e.EventType == "Warning" || e.unhealthyChange() }

func repeats(e *TimelineEvent) bool {
	if e.EventType == "Warning" {
		return e.Reason != ""
	}
	switch e.Reason {
	case "OOMKilled", "CrashLoopBackOff", "BackOff", "FailedScheduling", "Unhealthy":
		return e.change()
	}
	return false
}

// foldEvents joins what repeats, newest first: a child's problems all into one
// item when fold is set, and the same trouble of one object otherwise.
func foldEvents(events []*TimelineEvent, fold bool) []listItem {
	type group struct {
		child  bool
		events []*TimelineEvent
	}
	groups := map[string]*group{}
	var order []*group
	for _, e := range events {
		object := laneID(e.Kind, apiGroup(e.APIVersion), e.Namespace, e.Name)
		key, child := "one:"+e.ID, false
		switch {
		case fold && e.managed() && e.problem():
			key, child = "fold:"+object, true
		case repeats(e):
			key = "same:" + object + ":" + e.Reason
		}
		g := groups[key]
		if g == nil {
			g = &group{child: child}
			groups[key] = g
			order = append(order, g)
		}
		g.events = append(g.events, e)
	}
	out := make([]listItem, 0, len(order))
	for _, g := range order {
		slices.SortStableFunc(g.events, newestFirst)
		it := listItem{event: g.events[0], count: 1}
		switch {
		case len(g.events) == 1:
		case g.child:
			it.others = g.events[1:]
		default:
			it.first, it.count = g.events[len(g.events)-1], len(g.events)
		}
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(a, b listItem) int { return newestFirst(a.event, b.event) })
	return out
}

func describeFolded(others []*TimelineEvent) string {
	counts := map[string]int{}
	var reasons []string
	changes := 0
	for _, e := range others {
		if e.Source != "k8s_event" || e.Reason == "" {
			changes++
			continue
		}
		if counts[e.Reason] == 0 {
			reasons = append(reasons, e.Reason)
		}
		counts[e.Reason] += max(int(e.Count), 1)
	}
	slices.SortStableFunc(reasons, func(a, b string) int { return cmp.Compare(counts[b], counts[a]) })
	var parts []string
	for _, r := range reasons {
		parts = append(parts, cond(counts[r] > 1, fmt.Sprintf("%s ×%d", r, counts[r]), r))
	}
	if changes > 0 {
		parts = append(parts, plural(changes, "status change", "status changes"))
	}
	return strings.Join(parts, ", ")
}

// ageGroup is the caption an event is listed under.
func ageGroup(t, now time.Time) string {
	switch d := now.Sub(t); {
	case d < 5*time.Minute:
		return "Last 5 minutes"
	case d < 30*time.Minute:
		return "Last 30 minutes"
	case d < time.Hour:
		return "Last hour"
	}
	y, m, d := now.Local().Date()
	if t.Before(time.Date(y, m, d, 0, 0, 0, 0, time.Local)) {
		return "Older"
	}
	return "Today"
}

func (tv *timelineView) deriveList(now time.Time) {
	tv.derive()
	s := &tv.listView
	sel := tv.selection()
	key := fmt.Sprint(tv.model.eventsKey, sel, tv.routine, now.Unix()/60, tv.selected)
	if key == s.key {
		return
	}
	s.key = key
	var owners, problems, routine []*TimelineEvent
	for _, e := range tv.model.filtered {
		switch {
		case !sel.holds(e.ms()):
		case !e.managed():
			owners = append(owners, e)
		case e.problem():
			problems = append(problems, e)
		case e.ID == tv.selected && !tv.routine:
			// The chosen event stays listed when the routine ones are hidden.
			owners = append(owners, e)
		default:
			routine = append(routine, e)
		}
	}
	head := func(list []*TimelineEvent) []*TimelineEvent { return list[:min(len(list), listLimit)] }
	s.truncated = len(owners) > listLimit || len(problems) > listLimit || (tv.routine && len(routine) > listLimit)
	s.routine = len(head(routine))
	events := slices.Concat(head(owners), head(problems))
	s.onlyRoutine = len(events) == 0 && s.routine > 0 && !tv.routine
	// An application's own page leaves nothing out.
	whole := tv.routine || tv.scope != nil
	if whole {
		events = append(events, head(routine)...)
	}
	slices.SortStableFunc(events, newestFirst)
	s.shown = len(events)

	s.items = s.items[:0:0]
	for len(events) > 0 {
		label := ageGroup(events[0].Timestamp, now)
		n := slices.IndexFunc(events, func(e *TimelineEvent) bool { return ageGroup(e.Timestamp, now) != label })
		if n < 0 {
			n = len(events)
		}
		items := foldEvents(events[:n], !whole)
		events = events[n:]
		s.items = append(s.items, listItem{key: "group:" + label, group: label, n: len(items)})
		for _, it := range items {
			it.key = label + ":" + it.event.ID
			s.items = append(s.items, it)
		}
	}
}

// listRows are the items with those of an open fold under it.
func (s *timelineListState) listRows() []listItem {
	out := make([]listItem, 0, len(s.items))
	for _, it := range s.items {
		out = append(out, it)
		if len(it.others) > 0 && s.open["fold:"+it.key] {
			for _, e := range it.others {
				out = append(out, listItem{key: it.key + ":" + e.ID, event: e, count: 1, nested: true})
			}
		}
	}
	return out
}

const routineHelp = "The everyday steps Kubernetes takes on its own: pods being created, scheduled and started, replica sets scaling, and jobs that a CronJob ran successfully. Hidden by default to keep the list short. Warnings, failures and changes to your deployments, cron jobs and other top-level resources always show."

func (a *App) timelineList(c *ui.Context, tv *timelineView, p *palette) {
	s := &tv.listView
	if s.open == nil {
		s.open = map[string]bool{}
	}
	tv.deriveList(c.Now())
	rows := s.listRows()
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Row(c.Key("routine")).Shrink(0).Padding(8, 16).Gap(6).AlignItems(ui.Center).Children(func() {
			if tv.scope != nil {
				return
			}
			choice.Checkbox(c.Key("show"), &tv.routine, "Show routine activity", choice.CheckboxProps{})
			ui.Icon(c, lucide.Info()).FontSize(14).TextColor(p.Text3).Tooltip(routineHelp)
			text := cond(tv.routine, "none match", "none hidden")
			if s.routine > 0 {
				text = groupedInt(s.routine) + cond(tv.routine, " shown", " hidden")
			}
			ui.Text(c, "· "+text).FontSize(12).TextColor(p.Text3)
			ui.Box(c).Grow(1)
			ui.Text(c, "Showing "+plural(s.shown, "event", "events")).FontSize(12).TextColor(p.Text3).SingleLine()
		})
		if len(rows) == 0 {
			a.listEmpty(c.Key("empty"), tv, p)
			return
		}
		s.rows.KeepOffset = true
		s.rows.Key = func(i int) any {
			if i < len(rows) {
				return rows[i].key
			}
			return i
		}
		ui.List(c.Key("rows"), &s.rows, len(rows), func(i int) {
			switch it := rows[i]; {
			case it.group != "":
				ui.Row(c).Padding(10, 16, 6, 16).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Clock()).FontSize(14).TextColor(p.Text3)
					ui.Text(c, it.group).FontSize(13).FontWeight(500).TextColor(p.Text2)
					ui.Text(c, "("+plural(it.n, "item", "items")+")").FontSize(12).TextColor(p.Text3)
				})
			default:
				ui.Box(c).Padding(0, 16, 0, 24).Children(func() {
					ui.Column(c).BorderWidth(0, 0, 0, 2).BorderColor(p.Border).Padding(4, 0, 4, cond[float32](it.nested, 28, 16)).Gap(2).Children(func() {
						a.listCard(c, tv, p, it)
						if len(it.others) > 0 {
							a.foldToggle(c, tv, p, it)
						}
					})
				})
			}
		}).Grow(1).Basis(0).MinHeight(0).Label("Activity")
		tv.followList(rows)
		tv.scrollToSelected(rows)
		if s.truncated {
			ui.Text(c, "Some older activity in this range is not listed. Narrow the time range to see it.").
				FontSize(12).TextColor(p.Text3).TextAlign(ui.Center).Padding(8, 16).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
		}
	})
}

// followList keeps the strip's band on what the list shows, and the list on the
// band when that is moved.
func (tv *timelineView) followList(rows []listItem) {
	s := &tv.listView
	if tv.lens != s.sent {
		s.sent = tv.lens
		i := slices.IndexFunc(rows, func(r listItem) bool { return r.event != nil && r.event.ms() <= tv.lens.to })
		if i < 0 {
			i = len(rows) - 1
		}
		if i == 1 {
			i = 0 // with its caption
		}
		s.rows.ScrollTo(i, ui.Start)
		return
	}
	first, last := s.rows.Visible()
	if first < 0 || last >= len(rows) || tv.strip.drag != dragNone || (first == s.first && last == s.last) {
		return
	}
	s.first, s.last = first, last
	var shown msRange
	for _, r := range rows[first : last+1] {
		if r.event == nil {
			continue
		}
		t := r.event.ms()
		if shown.to == 0 {
			shown.to = t
		}
		shown.from = t
	}
	if shown.to != 0 {
		tv.lens = clampWindow(msRange{min(shown.from, shown.to-minuteMs), shown.to}, tv.selection())
		s.sent = tv.lens
	}
}

func (a *App) foldToggle(c *ui.Context, tv *timelineView, p *palette, it listItem) {
	s := &tv.listView
	open := s.open["fold:"+it.key]
	text := fmt.Sprintf("%d more on this %s: %s", len(it.others), it.event.Kind, describeFolded(it.others))
	b := ui.ButtonBase(c.Key("fold")).Label(text).Row().Gap(4).Padding(2, 4).Radius(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).AlignSelf(ui.Start)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text2)
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).SingleLine()
	})
	if b.Clicked() {
		s.open["fold:"+it.key] = !open
	}
}

func listIcon(dark bool, p *palette, e *TimelineEvent) (*ui.SVG, ui.Color) {
	blue := ui.RGB(0x60, 0xA5, 0xFA)
	if e.change() {
		switch e.EventType {
		case "add":
			return lucide.Plus(), blue
		case "delete":
			return lucide.Trash2(), blue
		case "update":
			return lucide.RefreshCw(), blue
		}
		return lucide.CircleCheck(), p.Text2
	}
	if e.EventType == "Warning" {
		return lucide.CircleAlert(), warningMark(dark)
	}
	return lucide.CircleCheck(), p.Text2
}

var lastNamePart = regexp.MustCompile(`-[a-z0-9]+$`)

func (a *App) listCard(c *ui.Context, tv *timelineView, p *palette, it listItem) {
	s := &tv.listView
	e := it.event
	dark := a.shell.dark
	warn := warningMark(dark)
	repeated := it.count > 1
	hasMore := repeated || (e.change() && e.Diff != nil && len(e.Diff.Fields) > 0)
	code := timelineCodeChanges(e)
	open := s.open[it.key]
	selected := tv.selected == e.ID
	card := ui.ButtonBase(c.Key("card")).Label(e.Kind+" "+e.Name).Column().AlignItems(ui.Stretch).Justify(ui.Start).Radius(8).Padding(12).Gap(10).Border(1, p.Border).
		Background(p.Surface).Cursor(ui.CursorPointer).AccessSelected(selected)
	switch {
	case e.EventType == "Warning":
		card.Border(1, cond(card.Hovered(), warn.Alpha(0.5), warn.Alpha(0.3))).Background(warn.Alpha(0.06))
	case card.Hovered():
		card.Border(1, p.BorderLight)
	}
	if selected {
		card.Border(1, p.Accent.Alpha(0.6)).Shadow(0, 0, 0, 2, p.Accent.Alpha(0.6))
	}
	if card.Clicked() {
		tv.selectListed(e)
	}
	card.Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			icon, color := listIcon(dark, p, e)
			ui.Icon(c, icon).FontSize(16).TextColor(color).Shrink(0).MarginTop(2)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
				a.listSubject(c, tv, p, e)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					text := func(s string, color ui.Color, weight int) {
						ui.Text(c, s).FontSize(14).FontWeight(weight).TextColor(color).Wrap().Shrink(1).MinWidth(0)
					}
					switch {
					case !e.change():
						text(e.Reason, cond(e.EventType == "Warning", p.Warning, p.Text2), 500)
						if repeated {
							listBadge(c, p, fmt.Sprintf("x%d", it.count))
							break
						}
						text(e.Message, p.Text2, 400)
					default:
						text(cond((e.historical() || repeated) && e.Reason != "" && len(code) == 0, e.Reason, e.EventType), p.Text, 500)
						switch {
						case repeated:
							listBadge(c, p, fmt.Sprintf("x%d", it.count))
						case len(code) > 0:
							runningCodeChips(c, p, code)
						case e.Diff != nil && e.Diff.Summary != "":
							listBadge(c, p, e.Diff.Summary)
						}
						if e.HealthState != "" && e.HealthState != "unknown" {
							healthBadge(c, dark, e.HealthState)
						}
						if e.historical() && e.Message != "" && len(code) == 0 {
							text(e.Message, p.Text2, 400)
						}
					}
				})
			})
			ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
				when := ago(e.Timestamp)
				if slices.ContainsFunc(code, func(ch timelineCodeChange) bool { return ch.approximate }) {
					when = "after " + when
				}
				if repeated {
					when = ago(it.first.Timestamp) + " → " + when
				}
				ui.Text(c, when).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(e.Timestamp.Local().Format("Jan 2, 2006 15:04:05"))
				if e.Count > 1 && !repeated {
					ui.Text(c, fmt.Sprintf("x%d", e.Count)).FontSize(12).TextColor(p.TextDisabled)
				}
			})
			if hasMore {
				b := ui.ButtonBase(c.Key("more")).Label(cond(open, cond(repeated, "Collapse details", "Collapse changes"), cond(repeated, "Expand details", "Expand changes"))).Size(20, 20).Radius(4).Center().Shrink(0).Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() {
					ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(15).TextColor(p.Text3)
				})
				if b.Clicked() {
					s.open[it.key] = !open
				}
			}
		})
		if !open || !hasMore {
			return
		}
		ui.Column(c.Key("open")).Padding(10, 0, 0, 0).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			if !repeated {
				ui.Text(c, "Changes:").FontSize(12).TextColor(p.Text3)
				a.diffView(c, p, e.Diff)
				return
			}
			for _, o := range []struct {
				label string
				e     *TimelineEvent
			}{{"First occurrence", it.first}, {"Last occurrence", e}} {
				ui.Column(c.Key(o.label)).Gap(2).Children(func() {
					ui.Text(c, o.label+" · "+o.e.Timestamp.Local().Format("Jan 2, 2006 15:04:05")).FontSize(12).TextColor(p.Text3)
					if o.e.Message != "" {
						ui.Text(c, o.e.Message).FontSize(13).TextColor(p.Text2).Wrap().Selectable()
					}
				})
			}
		})
	})
}

func listBadge(c *ui.Context, p *palette, text string) {
	ui.Text(c, text).FontSize(11).TextColor(p.Text2).Padding(1, 7).Radius(4).Background(p.Elevated).SingleLine().Shrink(1).MinWidth(0)
}

func (a *App) listSubject(c *ui.Context, tv *timelineView, p *palette, e *TimelineEvent) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		group, ok := tv.eventTarget(e)
		b := ui.ButtonBase(c.Key("object")).Label("Open " + e.Name).Row().Gap(8).AlignItems(ui.Center).Shrink(1).MinWidth(0)
		if ok {
			b.Cursor(ui.CursorPointer)
		}
		b.Children(func() {
			listBadge(c, p, firstNonEmpty(e.Kind, "Event"))
			ui.Text(c, e.Name).FontSize(14).FontWeight(500).TextColor(cond(ok && b.Hovered(), p.AccentText, p.Text)).SingleLine().Shrink(1).MinWidth(0)
		})
		if b.Clicked() && ok {
			a.openRef(e.Kind, group, e.Namespace, e.Name)
		}
		if e.Namespace != "" {
			ui.Text(c, "in "+e.Namespace).FontSize(12).TextColor(p.Text3)
		}
		if e.Owner != nil {
			kind, name := e.Owner.Kind, e.Owner.Name
			if kind == "ReplicaSet" {
				kind, name = "Deployment", lastNamePart.ReplaceAllString(name, "")
			}
			ui.Text(c, "←").FontSize(12).TextColor(p.Text3)
			if inlineLink(c.Key("owner"), p, kind+" "+name) {
				g, _ := builtinGroup(kind)
				a.openRef(kind, g, e.Namespace, name)
			}
		}
		if e.CreatedAt != nil {
			ui.Text(c, "• "+compactAge(*e.CreatedAt)+" old").FontSize(12).TextColor(p.Text3).
				Tooltip("Created: " + e.CreatedAt.Local().Format("Jan 2, 2006 15:04:05"))
		}
	})
}

func (a *App) listEmpty(c *ui.Context, tv *timelineView, p *palette) {
	s := &tv.listView
	filtered := tv.filtering() || tv.filter.hideDeleted
	title, sub := "No activity found", "Activity will appear here when cluster changes occur"
	switch {
	case s.onlyRoutine:
		title = "All matching activity is routine"
		sub = fmt.Sprintf("%s %s. Warnings and failures would show here.", plural(s.routine, "routine event", "routine events"), cond(s.routine == 1, "matches", "match"))
	case filtered:
		sub = firstNonEmpty(tv.filter.describe(tv.query), sub)
	}
	ui.Column(c).Grow(1).Center().Gap(6).Padding(24).Children(func() {
		ui.Icon(c, lucide.Clock()).FontSize(36).TextColor(p.Text3)
		ui.Text(c, title).FontSize(16).FontWeight(500).TextColor(p.Text)
		ui.Text(c, sub).FontSize(13).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MaxWidth(448)
		ui.Row(c).Gap(8).AlignItems(ui.Center).MarginTop(8).Children(func() {
			if s.onlyRoutine && a.settingsButton(c.Key("routine"), "Show routine activity", setBrand, false) {
				tv.routine = true
			}
			if filtered && a.settingsButton(c.Key("clear"), "Clear filters", setSecondary, false) {
				tv.clearFilters()
			}
		})
		if a.limitedAccess() && !filtered {
			rbacNote(c, p)
		}
		if nss := a.timelineNamespaces(); len(nss) > 0 {
			namespaceNote(c, p, "Filtering by namespace: ", nss)
		}
	})
}

// selectListed chooses an event from the list, or lets go of the chosen one,
// as the lanes do; the lanes open it when shown.
func (tv *timelineView) selectListed(e *TimelineEvent) {
	if tv.selected == e.ID {
		tv.closeEvent()
		return
	}
	tv.members, tv.selected = []*TimelineEvent{e}, e.ID
	tv.listed = tv.detailEvents()
	tv.listView.selected = e.ID
}

// scrollToSelected brings the chosen event into the list once, when the list
// opens on it.
func (tv *timelineView) scrollToSelected(rows []listItem) {
	s := &tv.listView
	if tv.selected == "" || s.selected == tv.selected {
		return
	}
	i := slices.IndexFunc(rows, func(r listItem) bool { return r.event != nil && r.event.ID == tv.selected })
	if i < 0 {
		return
	}
	s.selected = tv.selected
	s.rows.ScrollTo(i, ui.Center)
}
