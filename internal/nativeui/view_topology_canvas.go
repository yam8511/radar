package nativeui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The drawing of the Topology page: a pane that pans and zooms over cards
// and edges. Cards are elements, so they take the keyboard and a screen
// reader; frames and edges are painted under them.

// Below this zoom a card's text could not be read, so it draws none.
const topoTextZoom = 0.2

func (a *App) topoCanvas(c *ui.Context, tv *topoView, p *palette) {
	pane := ui.Box(c.Key("topo-canvas")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Clip().Background(p.Base)
	b := pane.LayoutBounds()
	if b.W <= 0 || b.H <= 0 {
		// The size is known once the pane was laid out.
		c.AnimationFrame()
		return
	}
	if tv.paneW > 0 {
		// What is in the middle stays there as the pane gives way to a panel.
		tv.cam.X += (b.W - tv.paneW) / 2
	}
	tv.paneW, tv.paneH = b.W, b.H
	a.aimTopology(tv)
	tv.heldBefore, tv.held = tv.held, false
	tv.panBy(pane)
	pane.HandleInput(func(ev ui.InputEvent) bool {
		switch {
		case ev.Kind == ui.InputZoom && ev.Scale > 0:
			tv.cam = tv.cam.zoomAt(ev.Scale, ev.X, ev.Y)
		case ev.Kind == ui.InputScroll && ev.DY != 0:
			tv.cam = tv.cam.zoomAt(float32(math.Pow(2, -float64(ev.DY)*0.002)), ev.X, ev.Y)
		default:
			return false
		}
		return true
	})
	a.topoDrawing(c, tv, p, pane, tv.cam, ui.Rect{W: b.W, H: b.H}, true)
}

// panBy moves the drawing with a drag that started on el, and reports whether
// el was clicked rather than dragged.
func (tv *topoView) panBy(el ui.Element) bool {
	dx, dy, held := el.Dragged()
	if held {
		if !tv.heldBefore {
			tv.panned = 0
		}
		tv.held = true
		tv.cam.X += dx
		tv.cam.Y += dy
		tv.panned += float32(math.Abs(float64(dx)) + math.Abs(float64(dy)))
		el.Cursor(ui.CursorGrabbing)
	}
	if !el.Clicked() {
		return false
	}
	clicked := tv.panned < 5
	tv.panned = 0
	return clicked
}

// topoDrawing fills pane with what cam shows of the scene. An export draws the
// same without the dots.
func (a *App) topoDrawing(c *ui.Context, tv *topoView, p *palette, pane ui.Element, cam topoCamera, view ui.Rect, live bool) {
	dark := a.shell.dark
	still := !live || c.Preferences().ReduceMotion
	selected := ""
	if live {
		selected = a.topoSelected()
	}
	pane.Draw(func(pt *ui.Painter, r ui.Rect) {
		if live {
			paintDots(pt, r, cam)
		}
		for i := range tv.scene.groups {
			if g := &tv.scene.groups[i]; !g.bare && overlaps(cam.rect(g.rect), view) {
				paintGroup(pt, p, g, offset(cam.rect(g.rect), r), cam.Z, dark)
			}
		}
		for i := range tv.scene.edges {
			paintEdge(pt, &tv.scene.edges[i], tv.view, cam, r, view, still)
		}
		if cam.Z >= topoTextZoom {
			for i := range tv.scene.edges {
				paintEdgeLabel(pt, p, &tv.scene.edges[i], cam, r, view)
			}
		}
	})
	pane.Children(func() {
		for i := range tv.scene.groups {
			g := &tv.scene.groups[i]
			if r := cam.rect(g.rect); !g.bare && overlaps(r, view) {
				a.topoGroupHead(c.Key("group:"+g.key), tv, p, g, r, cam.Z, live)
			}
		}
		for i := range tv.scene.nodes {
			n := &tv.scene.nodes[i]
			if r := cam.rect(n.rect); overlaps(r, view) {
				a.topoCard(c.Key("node:"+n.ID), tv, p, n.TopoNode, r, cam.Z, n.ID == selected, live)
			}
		}
	})
}

func overlaps(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func offset(r, by ui.Rect) ui.Rect {
	r.X += by.X
	r.Y += by.Y
	return r
}

func paintDots(pt *ui.Painter, r ui.Rect, cam topoCamera) {
	gap := 20 * cam.Z
	for gap < 14 {
		gap *= 2
	}
	mod := func(v float32) float32 { return v - float32(math.Floor(float64(v/gap)))*gap }
	size := max(1, cam.Z)
	for y := r.Y + mod(cam.Y); y < r.Y+r.H; y += gap {
		for x := r.X + mod(cam.X); x < r.X+r.W; x += gap {
			pt.Fill(ui.Rect{X: x, Y: y, W: size, H: size}, rgbHex(0x334155).Alpha(0.6), size/2)
		}
	}
}

type groupColors struct{ border, header, label, icon ui.Color }

func topoGroupColors(app, dark bool) groupColors {
	tint, label, icon := rgbHex(0x3B82F6), rgbHex(0x1D4ED8), rgbHex(0x2563EB)
	if dark {
		label, icon = rgbHex(0x93C5FD), rgbHex(0x60A5FA)
	}
	if app {
		tint, label, icon = rgbHex(0x10B981), rgbHex(0x047857), rgbHex(0x059669)
		if dark {
			label, icon = rgbHex(0x6EE7B7), rgbHex(0x34D399)
		}
	}
	return groupColors{tint.Alpha(cond[float32](dark, 0.4, 0.3)), tint.Alpha(cond[float32](dark, 0.2, 0.15)), label, icon}
}

// groupHeadHeight keeps a header readable when the drawing is small: the room
// above a group's objects is larger than the header needs.
func groupHeadHeight(g *sceneGroup, z float32) float32 {
	if g.level == levelCards {
		return 40 * z
	}
	return max(groupHeaderH*z, min(26, (groupPadTop-8)*z))
}

func paintGroup(pt *ui.Painter, p *palette, g *sceneGroup, r ui.Rect, z float32, dark bool) {
	col := topoGroupColors(g.app, dark)
	radius := 12 * z
	if g.level == levelChip {
		pt.Fill(r, col.header.Over(p.Base), radius)
	} else {
		pt.Fill(r, p.Surface.Alpha(0.4), radius)
		pt.FillRadii(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: groupHeadHeight(g, z)}, [4]float32{radius, radius, 0, 0}, col.header)
	}
	pt.Stroke(r, col.border, radius, max(1, 2*z))
}

// topoEdgeColor is the color of each relationship; everything that carries
// requests is green in the Network Flow view.
func topoEdgeColor(view, typ string) ui.Color {
	if view == topoTraffic {
		return rgbHex(0x22C55E)
	}
	switch typ {
	case "routes-to":
		return rgbHex(0x22C55E)
	case "exposes":
		return rgbHex(0x3B82F6)
	case "configures":
		return rgbHex(0xF59E0B)
	case "uses":
		return rgbHex(0xEC4899)
	case "protects":
		return rgbHex(0x8B5CF6)
	case "references":
		return rgbHex(0x14B8A6)
	}
	return rgbHex(0x64748B)
}

func topoEdgeWidth(view string) float32 { return cond[float32](view == topoTraffic, 2, 1.5) }

func topoEdgeDash(e *sceneEdge) []float32 {
	switch {
	case e.flowing:
		return []float32{5, 5}
	case e.Type == "references":
		return []float32{2, 3}
	case e.Partial:
		return []float32{6, 3}
	}
	return nil
}

func paintEdge(pt *ui.Painter, e *sceneEdge, view string, cam topoCamera, r, vis ui.Rect, still bool) {
	if len(e.pts) < 2 {
		return
	}
	z := cam.Z
	pts := make([]topoPoint, len(e.pts))
	lo, hi := topoPoint{math.MaxFloat32, math.MaxFloat32}, topoPoint{-math.MaxFloat32, -math.MaxFloat32}
	for i, q := range e.pts {
		x, y := q.X*z+cam.X, q.Y*z+cam.Y
		lo, hi = topoPoint{min(lo.X, x), min(lo.Y, y)}, topoPoint{max(hi.X, x), max(hi.Y, y)}
		pts[i] = topoPoint{x + r.X, y + r.Y}
	}
	if !overlaps(ui.Rect{X: lo.X - 2, Y: lo.Y - 2, W: hi.X - lo.X + 4, H: hi.Y - lo.Y + 4}, vis) {
		return
	}
	color := topoEdgeColor(view, e.Type)
	width := max(0.75, topoEdgeWidth(view)*z)
	last := len(pts) - 1
	tip, dir := pts[last], unit(pts[last-1], pts[last])
	head := min(max(4, 9*z), 14)
	pts[last] = topoPoint{tip.X - dir.X*head*0.8, tip.Y - dir.Y*head*0.8}

	line := roundedLine(pts, 6*z)
	if dash := topoEdgeDash(e); dash != nil {
		path := new(ui.Path).MoveTo(line[0][0], line[0][1])
		for _, q := range line[1:] {
			path.LineTo(q[0], q[1])
		}
		var shift float32
		if e.flowing && !still {
			const period = 500 * time.Millisecond
			shift = -10 * z * float32(pt.Now().UnixNano()%int64(period)) / float32(period)
			pt.AnimationFrameRate(20)
		}
		path.Dash(shift, dash[0]*z, dash[1]*z)
		pt.StrokePath(path, width, color)
	} else {
		pt.StrokePolyline(line, width, color)
	}
	pt.FillPath(new(ui.Path).MoveTo(tip.X, tip.Y).
		LineTo(tip.X-dir.X*head+dir.Y*head*0.45, tip.Y-dir.Y*head-dir.X*head*0.45).
		LineTo(tip.X-dir.X*head-dir.Y*head*0.45, tip.Y-dir.Y*head+dir.X*head*0.45).Close(), color)

}

func paintEdgeLabel(pt *ui.Painter, p *palette, e *sceneEdge, cam topoCamera, r, vis ui.Rect) {
	z := cam.Z
	at := topoPoint{e.labelAt.X*z + cam.X, e.labelAt.Y*z + cam.Y}
	if e.Label == "" || !vis.Contains(at.X, at.Y) {
		return
	}
	span := ui.Span{Text: e.Label, Size: 10 * z, Color: p.Text2}
	w, h := pt.MeasureText(400, span)
	x, y := at.X+r.X-w/2, at.Y+r.Y-h/2
	pt.Fill(ui.Rect{X: x - 4*z, Y: y - 2*z, W: w + 8*z, H: h + 4*z}, p.Surface.Alpha(0.9), 2*z)
	pt.RichText(x, y, w+2, span)
}

func unit(a, b topoPoint) topoPoint {
	dx, dy := float64(b.X-a.X), float64(b.Y-a.Y)
	d := math.Hypot(dx, dy)
	if d == 0 {
		return topoPoint{1, 0}
	}
	return topoPoint{float32(dx / d), float32(dy / d)}
}

// roundedLine is a line with its corners rounded, in short straight pieces: on
// a GPU those draw without a mask of the whole line.
func roundedLine(pts []topoPoint, radius float32) [][2]float32 {
	out := [][2]float32{{pts[0].X, pts[0].Y}}
	for i := 1; i < len(pts)-1; i++ {
		a, b, c := pts[i-1], pts[i], pts[i+1]
		half := func(p, q topoPoint) float32 {
			return float32(math.Hypot(float64(p.X-q.X), float64(p.Y-q.Y))) / 2
		}
		r := min(radius, half(a, b), half(b, c))
		in, on := unit(a, b), unit(b, c)
		s, e := topoPoint{b.X - in.X*r, b.Y - in.Y*r}, topoPoint{b.X + on.X*r, b.Y + on.Y*r}
		for _, t := range []float32{0, 0.25, 0.5, 0.75, 1} {
			u := 1 - t
			out = append(out, [2]float32{u*u*s.X + 2*u*t*b.X + t*t*e.X, u*u*s.Y + 2*u*t*b.Y + t*t*e.Y})
		}
	}
	end := pts[len(pts)-1]
	return append(out, [2]float32{end.X, end.Y})
}

// topoGroupHead is a group's name and its level buttons, and what a collapsed
// group shows of its objects.
func (a *App) topoGroupHead(c *ui.Context, tv *topoView, p *palette, g *sceneGroup, r ui.Rect, z float32, live bool) {
	if z < topoTextZoom/2 {
		return
	}
	col := topoGroupColors(g.app, a.shell.dark)
	icon := cond(g.app, lucide.Tag(), lucide.Box())
	pill := func(text string, size float32) {
		ui.Text(c, text).FontSize(size).TextColor(p.Text2).NoWrap().Shrink(0).Padding(2*z, 6*z).Radius(4 * z).Background(p.Surface.Alpha(0.5))
	}
	if g.level == levelChip {
		tier := chipTier(g.count)
		name := [4]float32{14, 20, 36, 60}[tier] * z
		mark := [4]float32{14, 20, 36, 48}[tier] * z
		pad := [4]float32{8, 10, 14, 16}[tier] * z
		ui.Column(c).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).Padding(pad, pad+4*z).Justify(ui.Center).Gap(6 * z).Children(func() {
			ui.Row(c).Gap(8 * z).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).FontSize(mark).TextColor(col.icon).Shrink(0)
				ui.Text(c, g.key).FontSize(name).Bold().TextColor(col.label).SingleLine().Shrink(1).MinWidth(0)
				if z >= topoTextZoom {
					pill(fmt.Sprint(g.count), 10*z)
					if g.worst != "" {
						ui.Box(c).Size(8*z, 8*z).Radius(4 * z).Background(topoStatusColor(g.worst)).Shrink(0)
					}
					groupActivity(c, p, g, z)
				}
				ui.Box(c).Grow(1)
				if live && z >= topoTextZoom {
					a.levelButtons(c, tv, g, col.icon, 16*z)
				}
			})
			if len(g.kinds) == 0 || z < topoTextZoom {
				return
			}
			ui.Row(c).Gap(4 * z).AlignItems(ui.Center).Wrap().Children(func() {
				shown := min(len(g.kinds), chipPills[tier])
				for _, k := range g.kinds[:shown] {
					ui.Row(c.Key("kind:"+k.kind)).Gap(4*z).AlignItems(ui.Center).Shrink(0).Padding(2*z, 6*z).Radius(4 * z).Background(p.Surface.Alpha(0.5)).Children(func() {
						ui.Icon(c, kindIcon(k.kind, "")).FontSize(10 * z).TextColor(p.Text3)
						ui.Text(c, plural(k.n, k.kind, pluralLabel(k.kind))).FontSize(10 * z).TextColor(p.Text2).NoWrap()
					})
				}
				if more := len(g.kinds) - shown; more > 0 {
					ui.Text(c, fmt.Sprintf("+%d", more)).FontSize(10 * z).TextColor(p.Text3)
				}
			})
		})
		return
	}
	full := g.level == levelFull
	ui.Row(c).Absolute().Left(r.X).Top(r.Y).Size(r.W, groupHeadHeight(g, z)).Padding(0, cond[float32](full, 16, 12)*z).Gap(cond[float32](full, 12, 8) * z).AlignItems(ui.Center).Children(func() {
		name := cond(full, max(24*z, min(13, 48*z)), 16*z)
		ui.Icon(c, icon).FontSize(cond(full, max(28*z, min(13, 48*z)), 20*z)).TextColor(col.icon).Shrink(0)
		ui.Text(c, g.key).FontSize(name).Bold().TextColor(col.label).SingleLine().Shrink(1).MinWidth(0)
		pill(fmt.Sprint(cond(full, g.count, len(g.cards))), max(12*z, min(10, 40*z)))
		if !full {
			groupActivity(c, p, g, z)
		}
		ui.Box(c).Grow(1)
		if live && z >= topoTextZoom {
			a.levelButtons(c, tv, g, col.icon, 16*z)
		}
	})
	if !full {
		for i, card := range g.cards {
			at := ui.Rect{
				X: r.X + (gridSide+float32(i%g.cols)*(gridCardW+gridGap))*z,
				Y: r.Y + (gridTop+float32(i/g.cols)*(gridCardH+gridGap))*z,
				W: gridCardW * z, H: gridCardH * z,
			}
			a.gridCard(c.Key("card:"+card.main.ID), tv, p, card, at, z, live)
		}
	}
}

func groupActivity(c *ui.Context, p *palette, g *sceneGroup, z float32) {
	for _, it := range []struct {
		n     int
		icon  *ui.SVG
		color ui.Color
		what  string
	}{{g.busy, lucide.LoaderCircle(), p.Info, "in progress"}, {g.await, lucide.Hand(), p.Warning, "waiting for approval"}, {g.stuck, lucide.CircleX(), p.Error, "can't proceed"}} {
		if it.n == 0 {
			continue
		}
		ui.Row(c.Key(it.what)).Gap(2*z).AlignItems(ui.Center).Shrink(0).Padding(2*z, 4*z).Radius(4 * z).Background(p.Surface.Alpha(0.5)).
			Tooltip(fmt.Sprintf("%d %s", it.n, it.what)).Children(func() {
			ui.Icon(c, it.icon).FontSize(10 * z).TextColor(it.color)
			ui.Text(c, fmt.Sprint(it.n)).FontSize(10 * z).TextColor(p.Text2)
		})
	}
}

func (a *App) levelButtons(c *ui.Context, tv *topoView, g *sceneGroup, color ui.Color, size float32) {
	button := func(label string, icon *ui.SVG, off bool) bool {
		b := ui.ButtonBase(c.Key(label)).Label(label + " " + g.key).Row().Padding(size / 4).Radius(size / 4).Shrink(0).Tooltip(label).Disabled(off)
		if off {
			b.Opacity(0.4)
		} else {
			b.Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(color.Alpha(0.15))
			}
		}
		b.Children(func() { ui.Icon(c, icon).FontSize(size).TextColor(color) })
		return b.Clicked()
	}
	ui.Row(c.Key("levels")).Gap(size / 8).Shrink(0).AlignItems(ui.Center).Children(func() {
		if button("Collapse", lucide.Minus(), g.level == levelChip) {
			a.setGroupLevel(tv, g.key, levelChip)
		}
		if button("Workload cards", lucide.LayoutGrid(), g.level == levelCards) {
			a.setGroupLevel(tv, g.key, levelCards)
		}
		if button("Full topology", lucide.Workflow(), g.level == levelFull) {
			a.setGroupLevel(tv, g.key, levelFull)
		}
		if !g.app && button("Focus namespace", lucide.Maximize2(), false) {
			a.setNamespaces([]string{g.key})
		}
	})
}

func topoStatusColor(status string) ui.Color {
	switch status {
	case "healthy":
		return rgbHex(0x22C55E)
	case "degraded":
		return rgbHex(0xF59E0B)
	case "unhealthy":
		return rgbHex(0xEF4444)
	case "neutral":
		return rgbHex(0x38BDF8)
	}
	return rgbHex(0x64748B)
}

// paintStatus draws a card's health: a bar for what is fine or unknown, an
// outline and a wash for what is not.
func paintStatus(pt *ui.Painter, p *palette, r ui.Rect, status string, z float32) {
	outline := func(stroke ui.Color, strokeA float32, wash ui.Color, washA float32) {
		pt.Fill(r, wash.Alpha(washA), 8*z)
		pt.Stroke(r, stroke.Alpha(strokeA), 8*z, max(1, 2*z))
	}
	switch status {
	case "degraded":
		outline(rgbHex(0xEAB308), 0.6, rgbHex(0xFB923C), 0.12)
	case "unhealthy":
		outline(rgbHex(0xEF4444), 0.7, rgbHex(0xF87171), 0.15)
	case "neutral":
		outline(rgbHex(0x38BDF8), 0.55, rgbHex(0x38BDF8), 0.1)
	default:
		pt.Stroke(r, p.Border, 8*z, 1)
		pt.FillRadii(ui.Rect{X: r.X, Y: r.Y, W: 4 * z, H: r.H}, [4]float32{8 * z, 0, 0, 8 * z}, topoStatusColor(status))
	}
}

func (a *App) gridCard(c *ui.Context, tv *topoView, p *palette, card workloadCard, r ui.Rect, z float32, live bool) {
	n := card.main
	el := ui.ButtonBase(c).Label(refLabel(n.Kind, n.namespace(), n.Name)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
		Column().AlignItems(ui.Stretch).Justify(ui.Start).Padding(7*z, 10*z, 6*z, 12*z).Gap(1 * z).Radius(8 * z).Clip().Background(p.Surface).Cursor(ui.CursorPointer)
	if el.Hovered() {
		el.Background(p.Elevated)
	}
	el.Draw(func(pt *ui.Painter, r ui.Rect) { paintStatus(pt, p, r, card.status, z) })
	el.Children(func() {
		if z < topoTextZoom {
			return
		}
		ui.Row(c).Gap(5 * z).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, kindIcon(n.Kind, topoNodeGroup(n))).FontSize(14 * z).TextColor(p.Text3).Shrink(0)
			ui.Text(c, strings.ToUpper(n.Kind)).FontSize(10 * z).FontWeight(500).TextColor(p.Text3).SingleLine().Grow(1).Basis(0).MinWidth(0)
			ui.Text(c, fmt.Sprint(card.resources)).FontSize(10 * z).TextColor(p.Text3)
		})
		ui.Text(c, n.Name).FontSize(13 * z).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle()
		if card.subtitle != "" {
			ui.Text(c, card.subtitle).FontSize(11 * z).TextColor(p.Text2).SingleLine()
		}
	})
	if live && tv.panBy(el) {
		a.openTopoNode(n)
	}
}

func (a *App) topoCard(c *ui.Context, tv *topoView, p *palette, n TopoNode, r ui.Rect, z float32, selected, live bool) {
	if n.Kind == "Internet" {
		a.internetCard(c, p, r, z)
		return
	}
	act := topoActivity(n, c.Now())
	audit := tv.audit[n.text("auditKey")]
	el := ui.ButtonBase(c).Label(refLabel(n.Kind, n.namespace(), n.Name)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
		Column().AlignItems(ui.Stretch).Justify(ui.Center).Padding(0, 12*z).Gap(2 * z).Radius(8 * z).Background(p.Surface).Cursor(ui.CursorPointer)
	if live {
		el.Tooltip(topoNodeTip(n, audit, act))
	}
	if el.Hovered() {
		el.Background(p.Elevated)
	}
	a.appTopoCard(tv, el, n, p, selected)
	switch {
	case selected:
		el.Shadow(0, 0, 16*z, 2*z, brand400.Alpha(0.5))
	case !a.shell.dark:
		el.Shadow(0, 1*z, 3*z, 0, ui.RGBA(0, 0, 0, 0.08))
	}
	el.Draw(func(pt *ui.Painter, r ui.Rect) {
		paintStatus(pt, p, r, n.Status, z)
		switch {
		case selected:
			pt.Stroke(r, brand400, 8*z, max(2, 3*z))
		case act.kind == activityAwaiting:
			pt.Stroke(r, p.Warning, 8*z, max(1, 2*z))
		}
	})
	// A button inside a card takes the click from it.
	taken := false
	el.Children(func() {
		if z < topoTextZoom {
			return
		}
		ui.Row(c).Gap(6 * z).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, kindIcon(topoResourceKind(n), topoNodeGroup(n))).FontSize(14 * z).TextColor(p.Text3).Shrink(0)
			ui.Text(c, strings.ToUpper(topoShortKind(n.Kind))).FontSize(10 * z).FontWeight(500).LetterSpacing(0.3 * z).TextColor(p.Text3).
				SingleLine().Grow(1).Basis(0).MinWidth(0)
			tag := func(s string, color ui.Color) {
				ui.Text(c, s).FontSize(9*z).FontWeight(500).TextColor(cond(a.shell.dark, color.Mix(rsWhite, 0.4), color.Mix(rgbHex(0), 0.3))).NoWrap().Shrink(0).
					Padding(2*z, 4*z).Radius(4 * z).Background(color.Alpha(0.18))
			}
			if n.Kind == "KnativeService" && n.text("visibility") == "cluster-local" {
				tag("Cluster-local", p.Info)
			}
			switch role := n.text("trafficRole"); role {
			case "canary", "preview":
				tag(titleWord(role), rgbHex(0xA855F7))
			case "stable", "active":
				tag(titleWord(role), rgbHex(0x14B8A6))
			}
			if s := n.text("policyStatus"); s != "" {
				color := cond(s == "protected", rgbHex(0x22C55E), rgbHex(0xEAB308))
				ui.Text(c, cond(s == "protected", "✓", "!")).FontSize(8*z).Bold().TextColor(color).Size(12*z, 12*z).TextAlign(ui.Center).Shrink(0).
					Radius(2*z).Background(color.Alpha(0.2)).Border(1, color.Alpha(0.3))
			}
			group := n.text("expandedFromGroup")
			if live && (group != "" || (n.Kind == "PodGroup" && len(n.maps("pods")) > 0)) {
				open := group == ""
				label := cond(open, "Expand to show individual pods", "Collapse back to group")
				b := ui.ButtonBase(c.Key("pods")).Label(label).Row().Padding(2 * z).Radius(4 * z).Shrink(0).Cursor(ui.CursorPointer).Tooltip(label)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() {
					ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronUp())).FontSize(14 * z).TextColor(p.Text2)
				})
				if b.Clicked() {
					taken = true
					a.togglePodGroup(tv, firstNonEmpty(group, n.ID))
				}
			}
			if audit.high+audit.medium > 0 {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(12 * z).TextColor(cond(audit.high > 0, p.Error, p.Warning)).Shrink(0)
			}
			ui.Box(c).Size(6*z, 6*z).Radius(3 * z).Background(topoStatusColor(n.Status)).Shrink(0)
		})
		ui.Text(c, n.Name).FontSize(14 * z).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle()
		if act.kind != activityNone {
			taken = a.activityLine(c, tv, p, n, act, z, live) || taken
		} else if s := topoSubtitle(n); s != "" {
			ui.Text(c, s).FontSize(12 * z).TextColor(p.Text2).SingleLine()
		}
	})
	if live && tv.panBy(el) && !taken && !a.appTopoOpen(tv, n) {
		a.openTopoNode(n)
	}
}

func (a *App) internetCard(c *ui.Context, p *palette, r ui.Rect, z float32) {
	h := 36 * z
	ui.Row(c).Absolute().Left(r.X).Top(r.Y+(r.H-h)/2).Size(r.W, h).Gap(8*z).Padding(0, 14*z).AlignItems(ui.Center).Justify(ui.Center).
		Radius(h/2).Background(p.Selection.Over(p.Surface)).Border(1, p.SelectionBorder).Children(func() {
		if z < topoTextZoom {
			return
		}
		ui.Icon(c, lucide.Globe()).FontSize(18 * z).TextColor(p.AccentText).Shrink(0)
		ui.Text(c, "Internet").FontSize(14 * z).FontWeight(500).TextColor(p.AccentText).NoWrap()
		ui.Box(c).Size(8*z, 8*z).Radius(4 * z).Background(p.Success).Shrink(0)
	})
}

// activityLine says what the object's controller is doing or waiting for, in
// place of the subtitle, which follows it.
func (a *App) activityLine(c *ui.Context, tv *topoView, p *palette, n TopoNode, act nodeActivity, z float32, live bool) bool {
	clicked := false
	subtitle := topoSubtitle(n)
	ui.Row(c.Key("activity")).Gap(4 * z).AlignItems(ui.Center).Children(func() {
		icon, color := lucide.LoaderCircle(), p.Info
		switch act.kind {
		case activityAwaiting:
			icon, color = lucide.Hand(), p.Warning
		case activityBlocked:
			icon, color = lucide.CircleX(), p.Error
		case activityUnanswered:
			icon, color = lucide.TriangleAlert(), p.Warning
		case activityHolding:
			icon, color = cond(act.phase == "paused", lucide.Pause(), lucide.Clock3()), p.Text3
		}
		if act.kind == activityWorking {
			spinner(c, icon, 12*z, color, !live)
		} else {
			ui.Icon(c, icon).FontSize(12 * z).TextColor(color).Shrink(0)
		}
		strong := act.kind == activityAwaiting || act.kind == activityBlocked || act.kind == activityUnanswered
		if act.label != "" {
			t := ui.Text(c, act.label).FontSize(12 * z).TextColor(p.Text2).SingleLine().Shrink(1).MinWidth(0)
			if strong {
				t.FontWeight(500).TextColor(color)
			}
		}
		if subtitle != "" {
			ui.Text(c, cond(act.label != "", "· ", "")+subtitle).FontSize(12 * z).TextColor(p.Text2).SingleLine().Shrink(1).MinWidth(0)
		}
		if !act.since.IsZero() {
			ui.Text(c, "· "+compactAge(act.since)+cond(act.kind == activityUnanswered, " ago", "")).FontSize(12 * z).TextColor(p.Text3).NoWrap().Shrink(0)
		}
		if live && act.gate != "" && tv.promotable[n.namespace()+"/"+n.Name] {
			ui.Box(c).Grow(1)
			b := ui.ButtonBase(c.Key("promote")).Label("Promote "+n.Name).Row().Padding(1*z, 6*z).Radius(4*z).Shrink(0).Cursor(ui.CursorPointer).
				Background(p.Warning.Alpha(0.15)).Border(1, p.Warning.Alpha(0.4))
			b.Children(func() {
				ui.Text(c, "Promote").FontSize(10 * z).FontWeight(500).TextColor(p.Warning).NoWrap()
			})
			if b.Clicked() {
				clicked = true
				a.askPromote(tv, n, act)
			}
		}
	})
	return clicked
}

// spinner turns an icon while something is under way.
func spinner(c *ui.Context, icon *ui.SVG, size float32, color ui.Color, still bool) {
	still = still || c.Preferences().ReduceMotion
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
		var turn float32
		if !still {
			turn = 360 * float32(pt.Now().UnixNano()%int64(time.Second)) / float32(time.Second)
			pt.AnimationFrameRate(20)
		}
		pt.Transform(ui.Rotation(turn), r.X+r.W/2, r.Y+r.H/2, func() { pt.Icon(icon, r, color) })
	})
}
