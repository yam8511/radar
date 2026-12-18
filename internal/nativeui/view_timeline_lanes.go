package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The Timeline's lanes (packages/k8s-ui/src/components/timeline/
// TimelineSwimlanes.tsx): a row per object, what happened to it as markers along
// the window, over a bar of its health.

const (
	laneLabelW  = 360
	laneGutterW = 32
	laneRowH    = 44
	laneChildH  = 36
	laneRail    = 22
	glyphRow    = 13
	glyphChild  = 11
)

var (
	nowPurple = ui.RGB(0xA8, 0x55, 0xF7)
	healthOK  = ui.RGB(0x22, 0xC5, 0x5E)
	healthBad = ui.RGB(0xEF, 0x44, 0x44)
	healthNil = ui.RGB(0x9C, 0xA3, 0xAF)
)

func warningMark(dark bool) ui.Color {
	return cond(dark, ui.RGB(0xFB, 0xBF, 0x24), ui.RGB(0xF5, 0x9E, 0x0B))
}

func degradedBar(dark bool) ui.Color {
	return cond(dark, ui.RGB(0xB8, 0x86, 0x1E), ui.RGB(0xF5, 0x9E, 0x0B))
}

// healthFill paints an element as a stretch of health.
func healthFill(e ui.Element, dark bool, health string) ui.Element {
	switch health {
	case "healthy":
		return e.Background(healthOK)
	case "degraded", "rolling":
		return e.Background(degradedBar(dark))
	case "unhealthy":
		return e.Background(healthBad)
	case "mixed":
		return e.Background(healthOK).Stripes(degradedBar(dark), 5, 5, 25)
	}
	return e.Background(healthNil.Alpha(0.5))
}

func eventMark(dark bool, p *palette, e *TimelineEvent) ui.Color {
	switch {
	case e.problematic():
		return warningMark(dark)
	case e.historical():
		return p.Text3
	}
	return cond(dark, ui.RGB(0x60, 0xA5, 0xFA), ui.RGB(0x25, 0x63, 0xEB))
}

// eventGlyph draws what happened as a shape: a triangle up for made, down for
// deleted, a diamond for trouble, a disc otherwise, a ring for what Radar read
// off the object rather than saw.
func eventGlyph(el ui.Element, dark bool, p *palette, e *TimelineEvent, size float32) ui.Element {
	color := eventMark(dark, p, e)
	return el.Size(size, size).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
		cx, cy, h := r.X+r.W/2, r.Y+r.H/2, size/2
		path := &ui.Path{}
		switch {
		case e.problematic() && !e.historical():
			d := size * 0.8 / 1.4142
			path.MoveTo(cx, cy-d).LineTo(cx+d, cy).LineTo(cx, cy+d).LineTo(cx-d, cy).Close()
		case e.historical():
			pt.Stroke(ui.Rect{X: cx - h, Y: cy - h, W: size, H: size}, color, h, 2)
			return
		case e.change() && e.EventType == "add":
			path.MoveTo(cx, cy-h).LineTo(cx+size/1.7, cy+h).LineTo(cx-size/1.7, cy+h).Close()
		case e.change() && e.EventType == "delete":
			path.MoveTo(cx-size/1.7, cy-h).LineTo(cx+size/1.7, cy-h).LineTo(cx, cy+h).Close()
		default:
			path.Circle(cx, cy, h)
		}
		pt.FillPath(path, color)
	})
}

// issueIcon is the icon of a reason that names a failure.
func issueIcon(reason string) *ui.SVG {
	has := func(parts ...string) bool {
		for _, s := range parts {
			if strings.Contains(reason, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("OOM", "InsufficientMemory", "MemoryPressure"):
		return lucide.MemoryStick()
	case has("ImagePull", "ImageName", "BackOff") && has("Image"):
		return lucide.Package()
	case reason == "BackOff", reason == "CrashLoopBackOff":
		return lucide.RefreshCw()
	case has("CreateContainer", "RunContainer", "ContainerStatusUnknown"):
		return lucide.Box()
	case has("FailedScheduling", "FailedMount", "FailedAttachVolume", "NotReady", "NodeStatusUnknown", "HostPortConflict"):
		return lucide.Ban()
	case has("Pressure", "InsufficientCPU", "Scale", "Metric"):
		return lucide.Gauge()
	case has("ProgressDeadline", "ReplicaFailure", "MinimumReplicas"):
		return lucide.RotateCcw()
	case has("Provisioning", "FailedBinding", "VolumeFailedDelete"):
		return lucide.HardDrive()
	case has("DeadlineExceeded", "BackoffLimit"):
		return lucide.Timer()
	case reason == "Unhealthy":
		return lucide.TriangleAlert()
	}
	return lucide.CircleAlert()
}

// lanePaint is what one row draws, kept while the window stays where it is.
type lanePaint struct {
	clusters []eventCluster
	health   laneHealth
	segments []healthSegment
	problems int
}

func (tv *timelineView) paintOf(r laneRow) *lanePaint {
	m := &tv.model
	if m.paintKey != m.rowsKey {
		m.paintKey, m.paints = m.rowsKey, map[string]*lanePaint{}
	}
	key := fmt.Sprint(r.lane.id, r.expanded, r.children > 0)
	if pt := m.paints[key]; pt != nil {
		return pt
	}
	w := tv.window()
	l := r.lane
	pt := &lanePaint{}
	events := l.trackEvents(r.expanded)
	pt.clusters = clusterEvents(events, w)
	now := max(tv.now, w.to)
	if l.app || (r.children > 0 && !r.expanded) {
		pt.segments = memberHealth(l, w, now)
	} else {
		pt.health = healthOf(l, events, w.from, now)
	}
	for _, e := range l.everything() {
		if w.holds(e.ms()) && e.problematic() {
			pt.problems++
		}
	}
	m.paints[key] = pt
	return pt
}

func (a *App) timelineLanes(c *ui.Context, tv *timelineView, p *palette) {
	rows := tv.laneRows()
	w := tv.window()
	body := ui.Column(c).Grow(1).Basis(0).MinHeight(0).Background(p.Base)
	body.HandleInput(func(ev ui.InputEvent) bool { return tv.wheel(ev) })
	body.Children(func() {
		a.lanesHeader(c.Key("header"), tv, p, w)
		tv.rows.Key = func(i int) any {
			if i < len(rows) {
				return rows[i].key()
			}
			return i
		}
		tv.rows.KeepOffset = true
		ui.List(c.Key("rows"), &tv.rows, len(rows), func(i int) {
			switch r := rows[i]; {
			case r.head:
				ui.Row(c).Height(26).Padding(0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Pin()).FontSize(11).TextColor(p.Text3)
					ui.Text(c, "PINNED").FontSize(10).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3)
				})
			case r.rule:
				ui.Box(c).Height(9).Children(func() { ui.Box(c).Absolute().Left(0).Right(0).Top(4).Height(1).Background(p.BorderLight) })
			case r.end:
				ui.Text(c, "The timeline shows only resources with activity in the loaded range").FontSize(12).TextColor(p.Text3).
					TextAlign(ui.Center).Padding(16)
			case r.empty:
				a.lanesEmpty(c, tv, p)
			default:
				a.laneRow(c, tv, p, r, w)
			}
		}).Grow(1).Basis(0).MinHeight(0).Label("Resource activity")
	})
}

// wheel zooms with Ctrl, as a map does, and pans sideways. The plain wheel
// goes on to scroll the rows.
func (tv *timelineView) wheel(ev ui.InputEvent) bool {
	sel, w := tv.selection(), tv.window()
	switch {
	case ev.Kind == ui.InputZoom && ev.Scale > 0:
		tv.lens = zoomWindow(w, 1/float64(ev.Scale), sel)
	case ev.Kind != ui.InputScroll:
		return false
	case ev.Mods&(ui.Ctrl|ui.Super) != 0:
		tv.lens = zoomWindow(w, wheelZoomFactor(ev.DY), sel)
	case ev.DX != 0 && ev.DX*ev.DX > ev.DY*ev.DY:
		tv.pan(ev.DX)
	case ev.Mods&ui.Shift != 0 && ev.DY != 0:
		tv.pan(ev.DY)
	default:
		return false
	}
	return true
}

// pan moves the window by px of the lanes' width.
func (tv *timelineView) pan(px float32) {
	sel, w := tv.selection(), tv.window()
	d := int64(float64(px) * float64(w.width()) / float64(max(tv.trackW, 1)))
	tv.lens = clampWindow(msRange{w.from + d, w.to + d}, sel)
}

func (a *App) lanesHeader(c *ui.Context, tv *timelineView, p *palette, w msRange) {
	sel := tv.selection()
	now := tv.now
	ui.Row(c).Height(32).Shrink(0).AlignItems(ui.Center).Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Width(laneLabelW).Shrink(0).Padding(0, 8, 0, 16).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "RESOURCE").FontSize(11).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3).Grow(1)
			open := tv.mostlyExpanded()
			b := ui.ButtonBase(c.Key("all")).Label(cond(open, "Collapse all", "Expand all")).Tooltip(cond(open, "Collapse all (E)", "Expand all (E)")).
				Size(24, 24).Radius(4).Center().Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(p.Hover)
			}
			b.Children(func() {
				ui.Icon(c, cond(open, lucide.ChevronsDownUp(), lucide.ChevronsUpDown())).FontSize(14).TextColor(p.Text3)
			})
			if b.Clicked() {
				tv.expandAll(!open)
			}
		})
		domain := tv.domain()
		earlier := w.from <= sel.from && sel.from > domain.from
		later := w.to >= sel.to && sel.to < time.Now().UnixMilli()-minuteMs
		axis := ui.Box(c.Key("axis")).Grow(1).Basis(0).MinWidth(0).Height(32)
		tv.trackW = axis.LayoutBounds().W
		axis.Children(func() {
			nowX := float32(-100)
			if w.holds(now) {
				nowX = w.x(now)
			}
			for _, t := range axisTicks(w) {
				x, label := w.x(t), axisTime(t, c.Now())
				// A label with its day reaches further out than a time alone.
				wide := cond[float32](len(label) > 5, 2.5, 0)
				if x < cond[float32](earlier, 3.5, 1.5)+wide || x > cond[float32](later, 96.5, 100)-wide || (x > nowX-4 && x < nowX+4) {
					continue
				}
				ui.Text(c.Key(t), label).Absolute().LeftPercent(x).Top(9).TranslatePercent(-50, 0).
					FontSize(11).TextColor(p.Text3).SingleLine().FontFeatures("tnum")
			}
			if nowX >= 0 {
				ui.Text(c.Key("now"), "Now").Absolute().LeftPercent(nowX).Top(8).TranslatePercent(-50, 0).
					FontSize(11).FontWeight(600).TextColor(nowPurple).SingleLine()
			}
			edge := func(label string, icon *ui.SVG, past bool) {
				b := ui.ButtonBase(c.Key(label)).Label(label).Tooltip(label).Absolute().Top(5).Size(22, 22).Radius(11).Center().
					Border(1, p.Border).Background(p.Elevated).Cursor(ui.CursorPointer)
				if past {
					b.Left(2)
				} else {
					b.Right(2)
				}
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() { ui.Icon(c, icon).FontSize(13).TextColor(p.Text2) })
				if b.Clicked() {
					tv.extend(past)
				}
			}
			if earlier {
				edge("Start of loaded history — load earlier", lucide.ChevronLeft(), true)
			}
			if later {
				edge("End of loaded history — load more recent", lucide.ChevronRight(), false)
			}
		})
		ui.Box(c).Width(laneGutterW).Shrink(0)
	})
}

func (a *App) laneRow(c *ui.Context, tv *timelineView, p *palette, r laneRow, w msRange) {
	l := r.lane
	row := ui.Row(c).Height(cond[float32](r.depth == 0, laneRowH, laneChildH)).AlignItems(ui.Stretch).
		BorderWidth(cond[float32](l.app, 1, 0), 0, 1, 0).BorderColor(cond(r.depth == 0, p.Border, p.BorderSubtle))
	switch {
	case row.Hovered():
		row.Background(p.Hover.Alpha(0.5))
	case l.app:
		row.Background(p.Surface)
	}
	if l.absent {
		row.Opacity(0.6)
	}
	row.Children(func() {
		a.laneLabel(c.Key("label"), tv, p, r, row.Hovered())
		a.laneTrack(c.Key("track"), tv, p, r, w)
		ui.Box(c).Width(laneGutterW).Shrink(0)
	})
}

func railX(depth int) float32 { return laneRail * float32(depth+1) }

func (a *App) laneLabel(c *ui.Context, tv *timelineView, p *palette, r laneRow, hovered bool) {
	l := r.lane
	pad := float32(8)
	if r.depth > 0 {
		pad = railX(r.depth-1) + 14
	}
	box := ui.Row(c).Width(laneLabelW).Shrink(0).Padding(0, 8, 0, pad).Gap(6).AlignItems(ui.Center).
		BorderWidth(0, 1, 0, 0).BorderColor(p.BorderSubtle)
	box.Draw(func(pt *ui.Painter, rc ui.Rect) {
		for d, goesOn := range r.trunks {
			x := rc.X + railX(d)
			mid := rc.Y + rc.H/2
			if d == r.depth-1 {
				pt.Line(x, mid, x+10, mid, 1, p.BorderLight)
				pt.Line(x, rc.Y, x, cond(goesOn, rc.Y+rc.H, mid), 1, p.BorderLight)
			} else if goesOn {
				pt.Line(x, rc.Y, x, rc.Y+rc.H, 1, p.BorderLight)
			}
		}
	})
	box.Children(func() {
		if r.children > 0 {
			b := ui.ButtonBase(c.Key("toggle")).Label(cond(r.expanded, "Collapse ", "Expand ")+l.name).Size(20, 20).Radius(4).Center().Shrink(0).Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(p.Hover)
			}
			b.Children(func() {
				ui.Icon(c, cond(r.expanded, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
			})
			if b.Clicked() {
				tv.overrides[l.id] = !r.expanded
			}
		} else if r.depth == 0 {
			ui.Box(c).Size(20, 20).Shrink(0)
		}
		if r.depth == 0 {
			ui.Column(c.Key("text")).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					if l.app {
						ui.Row(c).Gap(3).Padding(1, 5).Radius(4).AlignItems(ui.Center).Shrink(0).Background(p.AccentMuted).Children(func() {
							ui.Icon(c, lucide.Layers()).FontSize(10).TextColor(p.AccentText)
							ui.Text(c, "APP").FontSize(10).FontWeight(600).TextColor(p.AccentText)
						})
					}
					a.laneName(c.Key("name"), tv, p, l, 14, 600)
					a.laneCounts(c, tv, p, r)
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					if l.absent {
						ui.Text(c, "app not present in the current view/grouping").FontSize(11).TextColor(p.Text3).SingleLine()
						return
					}
					if !l.app {
						a.laneKind(c, tv, p, l)
					}
					if l.namespace != "" {
						ui.Text(c, l.namespace).FontSize(11).TextColor(p.Text3).SingleLine().Shrink(1).MinWidth(0)
					}
				})
			})
		} else {
			a.laneKind(c, tv, p, l)
			a.laneName(c.Key("name"), tv, p, l, 13, 400)
			a.laneCounts(c, tv, p, r)
			ui.Box(c).Grow(1)
		}
		pinned := tv.model.isPinned[l.id]
		if l.ambiguous || (!hovered && !pinned) {
			return
		}
		tip := cond(pinned, "Unpin", "Pin — keep this row visible while you pan and zoom")
		if l.app {
			tip = cond(pinned, "Unpin app", "Pin app — keep all its rows visible while you pan and zoom")
		}
		b := ui.ButtonBase(c.Key("pin")).Label(cond(pinned, "Unpin ", "Pin ")+l.name).Tooltip(tip).Size(22, 22).Radius(4).Center().Shrink(0).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() { ui.Icon(c, lucide.Pin()).FontSize(13).TextColor(cond(pinned, p.Accent, p.Text3)) })
		if b.Clicked() {
			a.togglePin(l)
		}
	})
}

func (a *App) laneKind(c *ui.Context, tv *timelineView, p *palette, l *timelineLane) {
	chip := func(s string) ui.Element {
		return ui.Text(c, s).Font(fontMono).FontSize(10).TextColor(p.Text2).Padding(1, 5).Radius(4).Border(1, p.Border).SingleLine()
	}
	chip(l.kind).Shrink(0)
	if tv.model.colliding[l.collisionKey()] {
		group := cond(l.ambiguous, "unknown group", cond(l.group == "", "core", l.group))
		chip(group).Shrink(1).MinWidth(0).Tooltip("Another resource has this kind, namespace and name in a different API group")
	}
}

func (a *App) laneName(c *ui.Context, tv *timelineView, p *palette, l *timelineLane, size float32, weight int) {
	title := l.name
	switch {
	case l.byContract:
		title += " · linked by naming"
	case l.matchedByName:
		title += " · matched by name"
	}
	b := ui.ButtonBase(c).Label("Open " + l.name).Tooltip(cond(l.app, "Open in Applications", title)).Shrink(1).MinWidth(0)
	can := !l.ambiguous && !l.absent
	if can {
		b.Cursor(ui.CursorPointer)
	}
	b.Children(func() {
		t := ui.Text(c, l.name).FontSize(size).FontWeight(weight).TruncateMiddle().MinWidth(0)
		if !l.app {
			t.Font(fontMono)
		}
		t.TextColor(cond(can && b.Hovered(), p.AccentText, p.Text))
	})
	if !b.Clicked() || !can {
		return
	}
	if l.app {
		a.setKind(pageApplications)
		a.openApplication(l.appKey)
		return
	}
	a.openRef(l.kind, canonicalGroup(l.kind, l.group), l.namespace, l.name)
}

func (a *App) laneCounts(c *ui.Context, tv *timelineView, p *palette, r laneRow) {
	if r.children > 0 {
		ui.Text(c, fmt.Sprintf("+%d", r.children)).FontSize(11).TextColor(p.Text3).Shrink(0).Tooltip(plural(r.children, "related row", "related rows") + " in this window")
	}
	if n := tv.paintOf(r).problems; n > 0 && (r.depth == 0 || r.children > 0) {
		warn := warningMark(a.shell.dark)
		ui.Row(c).Gap(3).Padding(1, 5).Radius(4).AlignItems(ui.Center).Shrink(0).Background(warn.Alpha(0.15)).
			Tooltip(plural(n, "problem", "problems") + " (OOMKilled, CrashLoopBackOff, etc.)").Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(11).TextColor(p.Warning)
			ui.Text(c, fmt.Sprint(n)).FontSize(11).FontWeight(500).TextColor(p.Warning)
		})
	}
}

func (a *App) laneTrack(c *ui.Context, tv *timelineView, p *palette, r laneRow, w msRange) {
	dark := a.shell.dark
	pt := tv.paintOf(r)
	track := ui.Box(c).Grow(1).Basis(0).MinWidth(0).Cursor(ui.CursorGrab)
	ticks := axisTicks(w)
	now := tv.now
	track.Draw(func(pr *ui.Painter, rc ui.Rect) {
		at := func(t int64) float32 { return rc.X + w.x(t)/100*rc.W }
		for _, t := range ticks {
			pr.Line(at(t), rc.Y, at(t), rc.Y+rc.H, 1, p.Border.Alpha(0.4))
		}
		pr.Line(rc.X, rc.Y+rc.H/2, rc.X+rc.W, rc.Y+rc.H/2, 1, p.Border.Alpha(0.4))
		if w.holds(now) {
			pr.Line(at(now), rc.Y, at(now), rc.Y+rc.H, 2, nowPurple.Alpha(0.7))
		}
	})
	if dx, _, held := track.Dragged(); held {
		track.Cursor(ui.CursorGrabbing)
		if dx != 0 {
			tv.pan(dx)
		}
	}
	track.Children(func() {
		a.laneHealthBar(c, tv, p, r, pt, w)
		size := cond[float32](r.depth == 0, glyphRow, glyphChild)
		for _, cl := range pt.clusters {
			a.laneMarker(c.Key(cl.events[0].ID), tv, p, dark, cl, size, r.depth == 0)
		}
	})
}

func (a *App) laneHealthBar(c *ui.Context, tv *timelineView, p *palette, r laneRow, pt *lanePaint, w msRange) {
	dark := a.shell.dark
	// An open application keeps a thin bar: its members show their own.
	ghost := r.lane.app && r.expanded
	h := cond[float32](ghost, 4, 7)
	bar := func(key int, from, to int64, health, tip string) {
		from, to = max(from, w.from), min(to, w.to)
		if to <= from {
			return
		}
		x := w.x(from)
		e := healthFill(ui.Box(c.Key(key)), dark, health).Absolute().LeftPercent(x).WidthPercent(max(w.x(to)-x, 0.12)).
			Top(cond[float32](r.depth == 0, laneRowH, laneChildH)/2 - h/2).Height(h).Radius(2).Tooltip(tip)
		e.Opacity(cond[float32](ghost, 0.4, 1))
	}
	for i, s := range pt.segments {
		bar(i, s.from, s.to, s.health, s.tooltip())
	}
	for i, s := range pt.health.spans {
		bar(i, s.from, s.to, s.health, fmt.Sprintf("Health: %s · %s - %s", s.health, hhmm(s.from), hhmm(s.to)))
	}
	if created := pt.health.created; created != 0 && created < w.from && len(pt.health.spans) > 0 && r.depth == 0 {
		ui.Text(c.Key("created"), "← "+createdBefore(created, c.Now())).Absolute().Left(2).Top(4).FontSize(9).TextColor(p.Text3).SingleLine()
	}
}

func (a *App) laneMarker(c *ui.Context, tv *timelineView, p *palette, dark bool, cl eventCluster, size float32, top bool) {
	e := cl.top
	selected := false
	for _, m := range cl.events {
		selected = selected || m.ID == tv.selected
	}
	b := ui.ButtonBase(c).Label(cond(len(cl.events) > 1, plural(len(cl.events), "event", "events"), e.breakdownLabel()+" "+e.Name)).
		Absolute().TopPercent(50).Center().Radius(999).Cursor(ui.CursorPointer).Tooltip(cl.tooltip(c.Now()))
	// At the ends a marker stays inside the lanes, off the labels.
	switch {
	case cl.x >= 97.5:
		b.LeftPercent(100).TranslatePercent(-100, -50)
	case cl.x <= 1.5:
		b.LeftPercent(0).TranslatePercent(0, -50)
	default:
		b.LeftPercent(cl.x).TranslatePercent(-50, -50)
	}
	switch {
	case len(cl.events) > 1:
		b.Row().Gap(3).Background(p.Surface).Border(1, cond(selected, p.Accent, p.Border)).Children(func() {
			if e.critical() {
				ui.Icon(c, lucide.Ban()).FontSize(cond[float32](top, 11, 9)).TextColor(healthBad)
			} else {
				eventGlyph(ui.Box(c), dark, p, e, cond[float32](top, 11, 9))
			}
			ui.Text(c, fmt.Sprintf("×%d", len(cl.events))).FontSize(11).FontWeight(600).TextColor(p.Text).SingleLine()
		})
		if top {
			b.Padding(2, 6)
		} else {
			b.Padding(1, 4)
		}
	case e.critical() && top:
		b.Size(20, 20).Background(healthBad.Alpha(cond[float32](e.historical(), 0.5, 1)))
		if e.historical() {
			b.Border(1.5, healthBad).BorderStyle(ui.BorderDashed)
		}
		b.Children(func() { ui.Icon(c, issueIcon(e.Reason)).FontSize(12).TextColor(rsWhite) })
	default:
		b.Size(size+4, size+4).Children(func() { eventGlyph(ui.Box(c), dark, p, e, size) })
	}
	if selected {
		b.Shadow(0, 0, 0, 2, p.Accent).ZIndex(1)
	} else if b.Hovered() {
		b.Scale(1.15, 1.15).ZIndex(1)
	}
	if b.Clicked() {
		tv.choose(cl.events)
	}
}

func (a *App) lanesEmpty(c *ui.Context, tv *timelineView, p *palette) {
	m := &tv.model
	title, sub, extra := "No events yet", "Events will appear here as resources change", ""
	clear := false
	elsewhere := 0
	sel := tv.selection()
	for _, e := range m.filtered {
		if sel.holds(e.ms()) {
			elsewhere++
		}
	}
	switch nss := a.timelineNamespaces(); {
	case elsewhere > 0:
		title, sub = "Nothing changed in this view", "Only resources with activity are shown"
		extra = fmt.Sprintf("%s elsewhere in the query range — move the window on the strip above to see them", plural(elsewhere, "event", "events"))
	case tv.filtering() || tv.filter.hideDeleted:
		title, sub, clear = "No matching events", firstNonEmpty(tv.filter.describe(tv.query), "Try adjusting your filters"), true
		if len(nss) > 0 {
			extra = "Searching in: " + namespacesText(nss)
		}
	}
	quiet := elsewhere == 0 && !clear
	ui.Column(c).Padding(64, 24).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.ChartGantt()).FontSize(36).TextColor(p.Text3)
		ui.Text(c, title).FontSize(16).FontWeight(500).TextColor(p.Text)
		ui.Text(c, sub).FontSize(13).TextColor(p.Text2)
		if extra != "" {
			ui.Text(c, extra).FontSize(12).TextColor(p.Text3).Wrap().TextAlign(ui.Center)
		}
		if nss := a.timelineNamespaces(); quiet && len(nss) > 0 {
			namespaceNote(c, p, "Filtering by namespace: ", nss)
		}
		if quiet && a.limitedAccess() {
			rbacNote(c, p)
		}
		if clear && a.settingsButton(c.Key("clear"), "Clear filters", setSecondary, false) {
			tv.clearFilters()
		}
	})
}
