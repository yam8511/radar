package nativeui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// timelineLimit is how many events are kept, the server's own cap for one
	// answer.
	timelineLimit      = 10_000
	timelinePoll       = 10 * time.Second
	timelineResync     = 5 * time.Minute
	timelineClockSlack = 5 * time.Minute
	timelineDeltaPages = 10
	// timelineLiveTick is how often a live window moves on: less often than
	// the events are read, so that the lanes do not creep.
	timelineLiveTick   = 30 * time.Second
	timelineTopoEvery  = 30 * time.Second
	timelineDefaultLen = hourMs
	wideRangeMs        = 7 * dayMs
)

// timelineMode is the range of history loaded into the page: the last width up
// to now, everything, or a range that stays put.
type timelineMode struct {
	frozen bool
	width  int64
	all    bool
	sel    msRange
	asOf   int64
}

// timelineScope narrows the Timeline to one application.
type timelineScope struct {
	// object is one object's own history: what is loaded is all of it.
	object     bool
	key, name  string
	namespaces []string
}

// timelineView is the Timeline page.
type timelineView struct {
	// What is loaded.
	ring      []*TimelineEvent // newest first
	truncated bool
	cursor    string
	loadedAt  time.Time
	ringKey   string
	err       error
	loaded    bool
	loading   bool
	gen       int
	polling   bool

	topo      *Topology
	apps      *appIndex
	appRows   []appRow
	contextAt time.Time
	contextOf string
	rev       int // counts changes of the above

	// What is shown.
	list     bool
	scope    *timelineScope
	mode     timelineMode
	lens     msRange
	laneLens msRange // the lanes' window while the list has its own
	laneLive bool    // whether that one was at the live edge
	now      int64
	filter   timelineFilter
	query    string
	grouping timelineGrouping
	sort     timelineSort

	pins       []PinnedLane
	pinnedOnly bool
	// overrides are the lanes the user opened or closed; auto is what each lane
	// did when it was first seen, so that one more Pod does not close it.
	overrides map[string]bool
	auto      map[string]bool

	// The chosen event and the markers's others listed beside it.
	selected string
	members  []*TimelineEvent
	listed   []*TimelineEvent
	detailH  float32
	resizing bool
	dragTo   float32

	model timelineModel
	order laneOrder

	rows   ui.ListState
	strip  stripState
	trackW float32

	viewOpen, kindsOpen, legendOpen bool
	kindQuery                       string
	nsQuery                         string // the large-cluster namespace search

	routine  bool
	listView timelineListState
}

// laneOrder keeps the lanes in place while the page is live.
type laneOrder struct {
	ids  []string
	key  string
	live bool
}

// timelineModel is what the page derives from the events; each part is kept
// until what it came from changes.
type timelineModel struct {
	eventsKey string
	events    []*TimelineEvent // within the scope, deleted ones out if hidden
	filtered  []*TimelineEvent
	lanes     []*timelineLane
	colliding map[string]bool
	kinds     []string

	rowsKey  string
	pinned   []*timelineLane
	visible  []*timelineLane
	isPinned map[string]bool
	inWindow int
	pinnedIn int

	paintKey string
	paints   map[string]*lanePaint

	stripKey   string
	buckets    []timeBucket
	inQuery    int
	queryStats activityStats
	oldest     int64
	recorded   int64
}

func newTimelineView() *timelineView {
	now := time.Now().UnixMilli()
	return &timelineView{
		mode: timelineMode{width: timelineDefaultLen}, lens: msRange{now - timelineDefaultLen, now}, now: now,
		grouping: groupByApp, sort: sortImportance, detailH: 272,
		overrides: map[string]bool{}, auto: map[string]bool{},
	}
}

func (a *App) timelineNamespaces() []string {
	if s := a.tl.scope; s != nil {
		return s.namespaces
	}
	return a.selectedNamespaces()
}

// loadTimeline reads what is new since the last time, or everything when that
// is long ago or for other namespaces.
func (a *App) loadTimeline() { a.readTimeline(false) }

func (a *App) readTimeline(full bool) {
	tv := a.tl
	nss := a.timelineNamespaces()
	key := strings.Join(slices.Sorted(slices.Values(nss)), ",")
	if key != tv.ringKey {
		tv.ring, tv.loaded, tv.err, tv.cursor, tv.truncated = nil, false, nil, "", false
		tv.ringKey = key
		tv.rev++
		full = true
	} else if tv.loading && !full {
		return
	}
	if now := time.Now().UnixMilli(); !tv.mode.frozen && now-tv.now >= timelineLiveTick.Milliseconds() {
		tv.advance(now)
	}
	a.readTimelineContext(nss, key, full)
	a.pollTimeline()

	tv.gen++
	gen, cursor := tv.gen, tv.cursor
	if full || !tv.loaded || time.Since(tv.loadedAt) >= timelineResync {
		cursor = ""
	}
	tv.loading = true
	go func() {
		ctx := context.Background()
		batch, delta, err := timelineBatch{}, cursor != "", error(nil)
		if delta {
			batch, err = a.client.timelineDelta(ctx, cursor, nss)
			// The server no longer knows the cursor: start over.
			if apiErr := (*APIError)(nil); errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest {
				delta = false
			}
		}
		at := time.Now()
		if !delta {
			batch, err = a.client.Timeline(ctx, time.UnixMilli(0), at.Add(timelineClockSlack), nss, timelineLimit)
		}
		a.post(func() {
			if gen != tv.gen {
				return
			}
			tv.loading = false
			if err != nil {
				log.Printf("[nativeui] Failed to read the timeline: %v", err)
				tv.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			tv.err, tv.loaded, tv.cursor = nil, true, batch.Cursor
			if delta {
				tv.merge(batch.Events)
				return
			}
			tv.loadedAt, tv.truncated = at, batch.Truncated
			tv.ring = nil
			tv.merge(batch.Events)
			tv.rev++
			if !tv.mode.frozen {
				tv.advance(time.Now().UnixMilli())
			}
		})
	}()
}

// timelineDelta reads page after page of what came after cursor. Where it stops
// short, the next poll goes on from the cursor it got to.
func (c *Client) timelineDelta(ctx context.Context, cursor string, nss []string) (timelineBatch, error) {
	out := timelineBatch{Cursor: cursor}
	for range timelineDeltaPages {
		b, err := c.TimelineSince(ctx, out.Cursor, nss)
		if err != nil {
			return out, err
		}
		out.Events = append(out.Events, b.Events...)
		out.Cursor = firstNonEmpty(b.Cursor, out.Cursor)
		if !b.More {
			break
		}
	}
	return out, nil
}

func newestFirst(a, b *TimelineEvent) int {
	return cmp.Or(b.Timestamp.Compare(a.Timestamp), cmp.Compare(b.Seq, a.Seq), cmp.Compare(a.ID, b.ID))
}

// merge adds events to the ring. A row sent again replaces the one it repeats:
// a Kubernetes Event counts up under one id.
func (tv *timelineView) merge(events []TimelineEvent) {
	if len(events) == 0 {
		return
	}
	at := make(map[string]int, len(tv.ring)+len(events))
	ring := slices.Clone(tv.ring)
	for i, e := range ring {
		at[e.ID] = i
	}
	for i := range events {
		e := &events[i]
		j, ok := at[e.ID]
		switch {
		case !ok:
			at[e.ID] = len(ring)
			ring = append(ring, e)
		case e.Seq >= ring[j].Seq:
			ring[j] = e
		}
	}
	slices.SortFunc(ring, newestFirst)
	if len(ring) > timelineLimit {
		ring, tv.truncated = ring[:timelineLimit], true
	}
	tv.ring = ring
	tv.rev++
}

// readTimelineContext reads the relations and applications the lanes nest by.
// Without them the lanes nest by the owners the events carry.
func (a *App) readTimelineContext(nss []string, key string, full bool) {
	tv := a.tl
	if tv.contextOf != key {
		tv.topo, tv.apps, tv.appRows = nil, nil, nil
	} else if !full && time.Since(tv.contextAt) < timelineTopoEvery {
		return
	}
	tv.contextOf, tv.contextAt = key, time.Now()
	keep := func(apply func()) {
		a.post(func() {
			if tv.contextOf == key {
				apply()
				tv.rev++
			}
		})
	}
	go func() {
		t, err := a.client.Topology(context.Background(), "resources", nss, false)
		if err != nil {
			log.Printf("[nativeui] Failed to read the timeline's relations: %v", err)
			return
		}
		keep(func() { tv.topo = &t })
	}()
	go func() {
		r, err := a.client.Applications(context.Background(), nss)
		if err != nil {
			log.Printf("[nativeui] Failed to read the timeline's applications: %v", err)
			return
		}
		keep(func() { tv.appRows, tv.apps = r.Applications, buildAppIndex(r.Applications) })
	}()
}

// pollTimeline keeps the open page current: changes announce themselves, but
// Kubernetes Events and the time itself do not.
func (a *App) pollTimeline() {
	tv := a.tl
	if tv.polling {
		return
	}
	tv.polling = true
	time.AfterFunc(timelinePoll, func() {
		a.post(func() {
			tv.polling = false
			if a.tl != tv || a.page != pageTimeline {
				return
			}
			a.loadTimeline()
			a.pollTimeline()
		})
	})
}

// needsNamespace reports a cluster too large to draw the lanes of as a whole.
func (tv *timelineView) needsNamespace() bool {
	return tv.scope == nil && tv.topo != nil && tv.topo.RequiresNamespaceFilter
}

func (tv *timelineView) domain() msRange {
	m := &tv.model
	tv.derive()
	now := max(tv.now, cond(tv.mode.frozen, tv.mode.sel.to, 0))
	from := now - hourMs
	if m.oldest != 0 {
		from = min(from, m.oldest)
	}
	return msRange{from, now}
}

// selection is the range of history on the page, the strip's whole width.
func (tv *timelineView) selection() msRange {
	d := tv.domain()
	if tv.mode.frozen {
		return clampSelection(tv.mode.sel, d)
	}
	width := tv.mode.width
	if tv.mode.all {
		width = d.width()
	}
	return clampSelection(msRange{tv.now - width, tv.now}, d)
}

// window is the slice of the selection the lanes show.
func (tv *timelineView) window() msRange { return clampWindow(tv.lens, tv.selection()) }

func (tv *timelineView) latched() bool {
	d := tv.lens.to - tv.selection().to
	return d <= latchMs && d >= -latchMs
}

// advance moves a live page to now. A window at its end moves along; one the
// user moved back stays where they look.
func (tv *timelineView) advance(now int64) {
	latched := tv.latched()
	tv.now = now
	sel := tv.selection()
	if latched {
		tv.lens = msRange{sel.to - tv.lens.width(), sel.to}
	}
	tv.lens = clampWindow(tv.lens, sel)
}

func (tv *timelineView) lensToRecent() {
	sel := tv.selection()
	tv.lens = msRange{sel.to - min(timelineDefaultLen, sel.width()), sel.to}
}

// showLast shows the last width up to now, or all there is.
func (tv *timelineView) showLast(width int64, all bool) {
	tv.now = time.Now().UnixMilli()
	tv.mode = timelineMode{width: width, all: all}
	if d := tv.domain().width(); all || width > d {
		tv.mode.width = d
	}
	if tv.mode.width > wideRangeMs {
		tv.lensToRecent()
		return
	}
	tv.lens = tv.selection()
}

func (tv *timelineView) showRange(r msRange) {
	now := time.Now().UnixMilli()
	tv.mode = timelineMode{frozen: true, sel: clampSelection(r, tv.domain()), asOf: now}
	tv.lensToRecent()
}

func (tv *timelineView) extend(past bool) {
	tv.now = time.Now().UnixMilli()
	sel := tv.selection()
	frozen := tv.mode.frozen
	tv.mode = timelineMode{frozen: true, sel: sel, asOf: tv.now}
	if !frozen {
		tv.mode.sel = msRange{sel.from, sel.to}
	}
	tv.mode.sel = extendSelection(tv.mode.sel, msRange{tv.domain().from, tv.now}, past)
}

// goLive returns to now, with the same length of history.
func (tv *timelineView) goLive() {
	if tv.mode.frozen {
		width := tv.selection().width()
		tv.now = time.Now().UnixMilli()
		tv.mode = timelineMode{width: width}
	}
	tv.lensToRecent()
}

// newSince counts what happened after the range that stays put.
func (tv *timelineView) newSince() int {
	if !tv.mode.frozen {
		return 0
	}
	from := tv.mode.sel.to
	n := 0
	for _, e := range tv.model.events {
		if e.ms() <= from {
			break
		}
		n++
	}
	return n
}

func (tv *timelineView) clearFilters() {
	tv.query, tv.filter = "", timelineFilter{}
}

func (tv *timelineView) filtering() bool {
	return tv.filter.active() || strings.TrimSpace(tv.query) != ""
}

// derive brings the events and lanes up to date with what is loaded and
// filtered.
func (tv *timelineView) derive() {
	m := &tv.model
	scope := ""
	if tv.scope != nil {
		scope = tv.scope.key
	}
	key := fmt.Sprint(tv.rev, tv.filter, tv.query, tv.grouping, scope)
	if key == m.eventsKey {
		return
	}
	m.eventsKey = key
	m.oldest, m.recorded = 0, 0
	events := tv.ring
	if tv.scope != nil && !tv.scope.object {
		events = tv.scopedEvents()
	}
	m.events = make([]*TimelineEvent, 0, len(events))
	for _, e := range events {
		if tv.filter.hideDeleted && e.EventType == "delete" {
			continue
		}
		m.events = append(m.events, e)
		if t := e.ms(); m.oldest == 0 || t < m.oldest {
			m.oldest = t
		}
		if t := e.ms(); !e.historical() && (m.recorded == 0 || t < m.recorded) {
			m.recorded = t
		}
	}
	m.kinds = kindOptions(m.events)
	q := strings.ToLower(strings.TrimSpace(tv.query))
	m.filtered = m.filtered[:0:0]
	for _, e := range m.events {
		if tv.filter.admits(e) && e.mentions(q) {
			m.filtered = append(m.filtered, e)
		}
	}
	topo := tv.topo
	if topo != nil && topo.RequiresNamespaceFilter {
		topo = nil
	}
	m.lanes = buildLanes(m.filtered, topo, tv.apps, tv.grouping)
	now := time.Now().UnixMilli()
	for _, l := range m.lanes {
		l.score = laneScore(l, now)
	}
	m.colliding = collidingLanes(m.lanes)
	walkLanes(m.lanes, func(l *timelineLane) {
		if _, seen := tv.auto[l.id]; !seen {
			tv.auto[l.id] = len(l.children) > 0 && len(l.children) <= 4
		}
	})
}

// scopedEvents are the events of the application the page is narrowed to.
func (tv *timelineView) scopedEvents() []*TimelineEvent {
	i := slices.IndexFunc(tv.appRows, func(r appRow) bool { return r.Key == tv.scope.key })
	if i < 0 {
		return nil
	}
	index := buildAppIndex(tv.appRows[i : i+1])
	var out []*TimelineEvent
	seen := map[string]bool{}
	for _, l := range buildLanes(tv.ring, tv.topo, nil, groupByOwner) {
		if _, _, _, ok := index.member(l); !ok {
			continue
		}
		for _, e := range l.everything() {
			if !seen[e.ID] {
				seen[e.ID] = true
				out = append(out, e)
			}
		}
	}
	slices.SortFunc(out, newestFirst)
	return out
}

// deriveRows orders the lanes and picks those the window shows.
func (tv *timelineView) deriveRows() {
	tv.derive()
	m := &tv.model
	w := tv.window()
	key := fmt.Sprint(m.eventsKey, tv.sort, w, tv.pins, tv.mode.frozen, tv.list)
	if key == m.rowsKey {
		return
	}
	m.rowsKey = key
	m.inWindow, m.pinnedIn = 0, 0
	for _, e := range m.filtered {
		if w.holds(e.ms()) {
			m.inWindow++
		}
	}
	if tv.list {
		return
	}
	ordered := tv.inPlace(sortLanes(m.lanes, tv.sort, w))
	var rest []*timelineLane
	m.pinned, rest, m.isPinned = splitPinned(ordered, tv.pins)
	m.visible = m.visible[:0:0]
	for _, l := range rest {
		if l.activeIn(w) {
			m.visible = append(m.visible, l)
		}
	}
	for _, l := range m.pinned {
		for _, e := range l.everything() {
			if w.holds(e.ms()) {
				m.pinnedIn++
			}
		}
	}
	if len(tv.pins) == 0 {
		tv.pinnedOnly = false
	}
}

func (tv *timelineView) inPlace(lanes []*timelineLane) []*timelineLane {
	ids := make([]string, len(lanes))
	byID := make(map[string]*timelineLane, len(lanes))
	for i, l := range lanes {
		ids[i], byID[l.id] = l.id, l
	}
	o := &tv.order
	key := fmt.Sprint(tv.sort, tv.grouping, tv.query, tv.filter)
	live := !tv.mode.frozen
	if live && o.live && o.key == key && o.ids != nil {
		ids = mergeOrder(o.ids, ids)
	}
	*o = laneOrder{ids: ids, key: key, live: live}
	out := make([]*timelineLane, 0, len(ids))
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out
}

// deriveStrip counts the query range's events for the strip and the chips.
func (tv *timelineView) deriveStrip() {
	tv.derive()
	m := &tv.model
	sel, zoom := tv.selection(), tv.window().width()
	if tv.list {
		// The list's window changes as it scrolls; the bars do not.
		zoom = tv.laneLens.width()
	}
	key := fmt.Sprint(m.eventsKey, sel, zoom)
	if key == m.stripKey {
		return
	}
	m.stripKey = key
	m.buckets = bucketEvents(m.events, bucketSize(zoom, sel.width()), sel)
	in := make([]*TimelineEvent, 0, len(m.events))
	for _, e := range m.events {
		if sel.holds(e.ms()) {
			in = append(in, e)
		}
	}
	m.inQuery, m.queryStats = len(in), statsOf(in)
}

// showList switches between the list and the lanes. The band on the strip
// follows what the list shows, so the lanes' window is put aside meanwhile.
func (tv *timelineView) showList(on bool) {
	if tv.list == on {
		return
	}
	if on {
		tv.laneLens, tv.laneLive = tv.lens, tv.latched()
		tv.listView.sent = tv.lens
	} else {
		tv.lens = tv.laneLens
		if tv.laneLive {
			to := tv.selection().to
			tv.lens = msRange{to - tv.laneLens.width(), to}
		}
	}
	tv.list = on
	// The chosen event carries over, as the web UI keeps it in the URL: the
	// list scrolls to it, the lanes open it.
	tv.listView.selected = ""
}

func (tv *timelineView) expanded(l *timelineLane) bool {
	if on, ok := tv.overrides[l.id]; ok {
		return on
	}
	return tv.auto[l.id]
}

func (tv *timelineView) mostlyExpanded() bool {
	n, open := 0, 0
	walkLanes(tv.model.lanes, func(l *timelineLane) {
		if len(l.children) > 0 {
			n++
			if tv.expanded(l) {
				open++
			}
		}
	})
	return n > 0 && open*2 >= n
}

func (tv *timelineView) expandAll(on bool) {
	tv.overrides = map[string]bool{}
	walkLanes(tv.model.lanes, func(l *timelineLane) {
		if len(l.children) > 0 {
			tv.overrides[l.id] = on
		}
	})
}

// childrenShown are the children an open lane lists: those something happened
// to in the window, the ones the user holds on to, and an application's own.
func (tv *timelineView) childrenShown(l *timelineLane, w msRange) []*timelineLane {
	var out []*timelineLane
	for _, c := range l.children {
		if tv.model.isPinned[c.id] || tv.overrides[c.id] || c.structural || c.activeIn(w) {
			out = append(out, c)
		}
	}
	return out
}

// laneRow is a lane as one row of the list.
type laneRow struct {
	lane     *timelineLane
	children int // how many the window shows
	expanded bool
	depth    int
	// trunks says for each level above, its own last, whether more rows follow
	// on it.
	trunks []bool
	pinned bool
	// head is the "Pinned" caption, end the note closing the list, empty the
	// place of an empty state.
	head, rule, end, empty bool
}

func (r laneRow) key() string {
	switch {
	case r.head:
		return "head"
	case r.rule:
		return "rule"
	case r.end:
		return "end"
	case r.empty:
		return "empty"
	}
	return cond(r.pinned, "pinned:", "") + r.lane.id
}

func (tv *timelineView) laneRows() []laneRow {
	tv.deriveRows()
	m := &tv.model
	w := tv.window()
	var out []laneRow
	var add func(l *timelineLane, trunks []bool, pinned bool)
	add = func(l *timelineLane, trunks []bool, pinned bool) {
		kids := tv.childrenShown(l, w)
		open := tv.expanded(l) && len(kids) > 0
		out = append(out, laneRow{lane: l, children: len(kids), expanded: open, depth: len(trunks), trunks: trunks, pinned: pinned})
		if open {
			for i, c := range kids {
				add(c, append(slices.Clone(trunks), i < len(kids)-1), pinned)
			}
		}
	}
	if len(m.pinned) > 0 {
		out = append(out, laneRow{head: true})
		for _, l := range m.pinned {
			add(l, nil, true)
		}
		out = append(out, laneRow{rule: true})
	}
	switch {
	case tv.pinnedOnly && len(m.pinned) > 0:
	case len(m.visible) == 0:
		if m.pinnedIn == 0 {
			out = append(out, laneRow{empty: true})
		}
	default:
		for _, l := range m.visible {
			add(l, nil, false)
		}
		out = append(out, laneRow{end: true})
	}
	return out
}

func (a *App) togglePin(l *timelineLane) {
	tv := a.tl
	tv.pins = togglePin(tv.pins, pinOf(l))
	if a.SavePinnedLanes == nil {
		return
	}
	if err := a.SavePinnedLanes(tv.pins); err != nil {
		log.Printf("[nativeui] Failed to keep the timeline's pinned rows: %v", err)
	}
}

// choose opens the events of a marker, or closes them when they are open.
func (tv *timelineView) choose(events []*TimelineEvent) {
	list := bySeverity(events)
	if tv.selected != "" && slices.EqualFunc(list, tv.members, func(a, b *TimelineEvent) bool { return a.ID == b.ID }) {
		tv.closeEvent()
		return
	}
	tv.members, tv.selected = list, list[0].ID
	tv.listed = tv.detailEvents()
}

func (tv *timelineView) closeEvent() { tv.selected, tv.members, tv.listed = "", nil, nil }

const correlationMs = 15 * minuteMs

// detailEvents is what the drawer lists: a marker's events, or for a single one
// what else happened around it.
func (tv *timelineView) detailEvents() []*TimelineEvent {
	if len(tv.members) != 1 {
		return tv.members
	}
	at := tv.members[0]
	var near []*TimelineEvent
	for _, e := range tv.model.filtered {
		if d := e.ms() - at.ms(); e.ID != at.ID && d <= correlationMs && d >= -correlationMs {
			near = append(near, e)
		}
	}
	slices.SortStableFunc(near, func(a, b *TimelineEvent) int { return cmp.Compare(a.ms(), b.ms()) })
	return append([]*TimelineEvent{at}, near[:min(len(near), 30)]...)
}

func (tv *timelineView) chosen() (int, *TimelineEvent) {
	for i, e := range tv.listed {
		if e.ID == tv.selected {
			return i, e
		}
	}
	return -1, nil
}

func (tv *timelineView) step(by int) {
	i, _ := tv.chosen()
	if j := i + by; i >= 0 && j >= 0 && j < len(tv.listed) {
		tv.selected = tv.listed[j].ID
	}
}

// cycle moves through a marker's events and round again.
func (tv *timelineView) cycle(by int) {
	n := len(tv.members)
	i := slices.IndexFunc(tv.members, func(e *TimelineEvent) bool { return e.ID == tv.selected })
	if i >= 0 && n > 1 {
		tv.selected = tv.members[(i+by+n)%n].ID
	}
}

// eventTarget is the API group to open an event's object with. An event
// recorded without one names an object only where a single group is known.
func (tv *timelineView) eventTarget(e *TimelineEvent) (group string, ok bool) {
	if e.APIVersion != "" {
		return apiGroup(e.APIVersion), true
	}
	var lane *timelineLane
	walkLanes(tv.model.lanes, func(l *timelineLane) {
		if lane == nil && slices.ContainsFunc(l.events, func(x *TimelineEvent) bool { return x.ID == e.ID }) {
			lane = l
		}
	})
	switch {
	case lane != nil && lane.ambiguous:
		return "", false
	case lane != nil && lane.resolved && lane.kind == e.Kind:
		return lane.group, true
	}
	g, ok := builtinGroup(e.Kind)
	return g, ok
}

const (
	// appFocusMs is how much of an application's activity is shown, and
	// appAfterMs how much of that comes after the last thing recorded.
	appFocusMs = hourMs
	appAfterMs = 45 * minuteMs
)

// openAppOnTimeline shows one application's activity on the Timeline, around
// the last thing recorded of it.
func (a *App) openAppOnTimeline(r *appRow) {
	tv := a.tl
	nss := slices.Clone(r.Namespaces)
	if len(nss) == 0 && r.Namespace != "" {
		nss = []string{r.Namespace}
	}
	if s := r.SourceRef; s != nil && s.Namespace != "" && !slices.Contains(nss, s.Namespace) {
		nss = append(nss, s.Namespace)
	}
	tv.scope = &timelineScope{key: r.Key, name: r.Name, namespaces: nss}
	tv.grouping = groupByApp
	tv.showList(false)
	tv.closeEvent()
	tv.now = time.Now().UnixMilli()
	tv.mode = timelineMode{width: dayMs}
	if at := a.apps.history.latest(); at != 0 {
		to := min(tv.now, at+appAfterMs)
		tv.mode = timelineMode{frozen: true, sel: msRange{to - appFocusMs, to}, asOf: tv.now}
		tv.lens = tv.mode.sel
	} else {
		tv.lens = msRange{tv.now - dayMs, tv.now}
	}
	a.setKind(pageTimeline)
}

// latest is the time of the last change or incident recorded, 0 for none.
func (h *appHistory) latest() int64 {
	var out int64
	if h == nil {
		return 0
	}
	note := func(s string) {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			out = max(out, t.UnixMilli())
		}
	}
	for _, e := range h.Anchors {
		note(e.Timestamp)
	}
	for _, e := range h.Incidents {
		note(e.LastSeen)
	}
	return out
}

func (a *App) clearTimelineScope() {
	tv := a.tl
	tv.scope = nil
	tv.showLast(timelineDefaultLen, false)
	tv.closeEvent()
	a.readTimeline(true)
}

// SetPinnedLanes restores the Timeline's pinned rows.
func (a *App) SetPinnedLanes(pins []PinnedLane) { a.tl.pins = pins }
