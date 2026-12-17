package nativeui

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"log"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// Exporting the topology drawing: a picture of it, or its shapes as SVG or
// draw.io (packages/k8s-ui/src/utils/graph-{model,svg,drawio}.ts).

type exportFormat struct{ label, ext string }

var exportFormats = []exportFormat{{"PNG", "png"}, {"SVG", "svg"}, {"draw.io", "drawio"}}

type topoExport struct {
	open        bool
	busy        bool
	name        string
	visible     bool // what the pane shows rather than everything
	format      int
	scale       int
	transparent bool
	err         error
}

const (
	exportPadding = 16
	// The most pixels of one picture: four bytes each while it is drawn.
	exportMaxPixels = 120_000_000
)

func (tv *topoView) openExport(now time.Time) {
	x := &tv.export
	x.open, x.err = true, nil
	x.name = "topology-" + now.UTC().Format("2006-01-02T15-04-05")
	x.scale = max(x.scale, 1)
}

func (tv *topoView) exportSize() (w, h int) {
	if tv.export.visible {
		k := tv.export.scale
		return int(math.Ceil(float64(tv.paneW))) * k, int(math.Ceil(float64(tv.paneH))) * k
	}
	b := tv.scene.bounds
	return int(math.Ceil(float64(b.W))) + 2*exportPadding, int(math.Ceil(float64(b.H))) + 2*exportPadding
}

func (a *App) runTopoExport() {
	tv := a.topo
	x := &tv.export
	if a.SaveText == nil || x.busy {
		return
	}
	x.busy, x.err = true, nil
	opts := *x
	format := exportFormats[opts.format]
	// The drawing as it is now, apart from the window, which goes on changing.
	shot := &App{shell: a.shell, topo: &topoView{
		view: tv.view, scene: tv.scene, audit: tv.audit, cam: tv.cam, paneW: tv.paneW, paneH: tv.paneH, export: opts,
	}}
	go func() {
		data, err := shot.topoExportData(opts, format)
		path := ""
		if err == nil {
			name := strings.TrimSpace(opts.name)
			path, err = a.SaveText(firstNonEmpty(name, "topology")+"."+format.ext, string(data))
		}
		a.post(func() {
			x.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to export the topology: %v", err)
				x.err = err
				return
			}
			if path != "" {
				x.open = false
				a.notice = "Exported " + format.label + " to " + path
			}
		})
	}()
}

func (a *App) topoExportData(opts topoExport, format exportFormat) ([]byte, error) {
	tv := a.topo
	if format.ext == "png" {
		return a.topoPicture()
	}
	model := tv.exportModel()
	if format.ext == "drawio" {
		return []byte(writeDrawio(model, opts.name)), nil
	}
	frame := ui.Rect{X: -24, Y: -24, W: tv.scene.bounds.W + 48, H: tv.scene.bounds.H + 48}
	if opts.visible {
		z := tv.cam.Z
		frame = ui.Rect{X: -tv.cam.X / z, Y: -tv.cam.Y / z, W: tv.paneW / z, H: tv.paneH / z}
	}
	return []byte(writeTopoSVG(model, opts.name, a.shell.dark, frame, !opts.transparent)), nil
}

func (a *App) topoPicture() ([]byte, error) {
	tv := a.topo
	w, h := tv.exportSize()
	if w*h > exportMaxPixels {
		return nil, errors.New("The graph is too large for one picture. Export the visible area, or use SVG.")
	}
	cam, scale := topoCamera{exportPadding, exportPadding, 1}, 1
	if tv.export.visible {
		cam, scale = tv.cam, tv.export.scale
		w, h = w/scale, h/scale
	}
	p := a.pal()
	img := ui.Render(func(c *ui.Context) {
		c.SetTheme(radarConfig().Theme(a.shell.dark))
		pane := ui.Box(c).Fill().Clip()
		if !tv.export.transparent {
			pane.Background(p.Base)
		}
		a.topoDrawing(c, a.topo, p, pane, cam, ui.Rect{W: float32(w), H: float32(h)}, false)
	}, w, h, float32(scale))
	var out bytes.Buffer
	err := png.Encode(&out, img)
	return out.Bytes(), err
}

// exportBox is one shape of the exported drawing.
type exportBox struct {
	id, parent       string
	shape            string // group, collapsed, internet or resource
	kind, label      string
	name, detail     string
	status           string
	app              bool
	count            int // -1 for none
	icon             *ui.SVG
	x, y, w, h       float32
	childrenOnScreen bool
}

type exportLine struct {
	from, to string
	label    string
	labelAt  topoPoint
	color    ui.Color
	width    float32
	dash     []float32
	pts      []topoPoint
}

type exportModel struct {
	boxes []exportBox
	lines []exportLine
}

func (tv *topoView) exportModel() exportModel {
	var m exportModel
	s := &tv.scene
	groupOf := map[string]string{}
	for i := range s.groups {
		g := &s.groups[i]
		id := "group:" + g.key
		if g.level != levelFull {
			for _, n := range g.member {
				groupOf[n.ID] = id
			}
		}
		if g.bare {
			continue
		}
		b := exportBox{id: id, shape: "group", kind: "Namespace", name: g.key, app: g.app, count: g.count,
			icon: cond(g.app, lucide.Tag(), lucide.Box()), x: g.rect.X, y: g.rect.Y, w: g.rect.W, h: g.rect.H}
		switch g.level {
		case levelChip:
			b.shape, b.status = "collapsed", g.worst
			most := min(len(g.kinds), chipPills[chipTier(g.count)])
			var parts []string
			for _, k := range g.kinds[:most] {
				parts = append(parts, plural(k.n, k.kind, pluralLabel(k.kind)))
			}
			b.detail = strings.Join(parts, ", ")
			if more := len(g.kinds) - most; more > 0 {
				b.detail += fmt.Sprintf(" +%d more", more)
			}
		case levelCards:
			b.shape, b.status, b.count, b.childrenOnScreen = "collapsed", g.worst, len(g.cards), true
		}
		m.boxes = append(m.boxes, b)
		if g.level != levelCards {
			continue
		}
		for j, card := range g.cards {
			m.boxes = append(m.boxes, exportBox{id: fmt.Sprintf("%s#%d", id, j), parent: id, shape: "resource",
				kind: card.main.Kind, label: topoShortKind(card.main.Kind), name: card.main.Name, detail: card.subtitle,
				status: card.status, count: card.resources, icon: kindIcon(card.main.Kind, topoNodeGroup(card.main)),
				x: g.rect.X + gridSide + float32(j%g.cols)*(gridCardW+gridGap), y: g.rect.Y + gridTop + float32(j/g.cols)*(gridCardH+gridGap),
				w: gridCardW, h: gridCardH})
		}
	}
	for _, n := range s.nodes {
		b := exportBox{id: n.ID, shape: "resource", kind: n.Kind, label: topoShortKind(n.Kind), name: n.Name,
			detail: topoSubtitle(n.TopoNode), status: n.Status, count: -1, icon: kindIcon(topoResourceKind(n.TopoNode), topoNodeGroup(n.TopoNode)),
			x: n.rect.X, y: n.rect.Y, w: n.rect.W, h: n.rect.H}
		if n.Kind == "Internet" {
			b.shape, b.icon = "internet", lucide.Globe()
		}
		for i := range s.groups {
			if s.groups[i].key == n.group && !s.groups[i].bare {
				b.parent = "group:" + n.group
			}
		}
		m.boxes = append(m.boxes, b)
	}
	for i := range s.edges {
		e := &s.edges[i]
		m.lines = append(m.lines, exportLine{
			from: firstNonEmpty(groupOf[e.Source], e.Source), to: firstNonEmpty(groupOf[e.Target], e.Target),
			label: e.Label, labelAt: e.labelAt, color: topoEdgeColor(tv.view, e.Type), width: topoEdgeWidth(tv.view), dash: topoEdgeDash(e), pts: e.pts,
		})
	}
	return m
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;", "\n", "&#10;")

// xmlText escapes s and drops the characters XML has no way to write.
func xmlText(s string) string {
	s = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0xFFFE || r == 0xFFFF || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	return xmlEscaper.Replace(s)
}

func hexOf(c ui.Color) string {
	s := c.SRGB()
	return fmt.Sprintf("#%02X%02X%02X", s.R, s.G, s.B)
}

// midTruncate keeps both ends of s: what tells two long names apart is at
// their end.
func midTruncate(s string, most int) string {
	r := []rune(s)
	if len(r) <= most {
		return s
	}
	keep := max(most-1, 2)
	head := (keep + 1) / 2
	return string(r[:head]) + "…" + string(r[len(r)-(keep-head):])
}

func fitText(s string, width, size float32) string {
	return midTruncate(s, max(3, int(width/(size*0.6))))
}

func writeTopoSVG(m exportModel, name string, dark bool, frame ui.Rect, background bool) string {
	p := paletteFor(dark)
	var out strings.Builder
	num := func(v float32) string {
		return fmt.Sprintf("%g", math.Round(float64(v)*10)/10)
	}
	paint := func(attr string, c ui.Color) string {
		s := fmt.Sprintf(`%s="%s"`, attr, hexOf(c))
		if c.A < 255 {
			s += fmt.Sprintf(` %s-opacity="%.2f"`, attr, float64(c.A)/255)
		}
		return s
	}
	rect := func(x, y, w, h, rx float32, rest string) {
		fmt.Fprintf(&out, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" %s/>`, num(x), num(y), num(w), num(h), num(rx), rest)
	}
	text := func(x, y, size float32, weight int, c ui.Color, s, more string) {
		fmt.Fprintf(&out, `<text x="%s" y="%s" font-size="%s" font-weight="%d" %s%s>%s</text>`, num(x), num(y), num(size), weight, paint("fill", c), more, xmlText(s))
	}
	// Icons go in as small pictures, each once: their shapes are not to be had.
	type drawn struct {
		svg   *ui.SVG
		color ui.Color
	}
	icons := map[drawn]string{}
	var defs strings.Builder
	icon := func(svg *ui.SVG, x, y, size float32, c ui.Color) {
		id, ok := icons[drawn{svg, c}]
		if !ok {
			id = fmt.Sprintf("i%d", len(icons))
			icons[drawn{svg, c}] = id
			var buf bytes.Buffer
			if png.Encode(&buf, svg.Image(64, 64, color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A})) == nil {
				fmt.Fprintf(&defs, `<symbol id="%s" viewBox="0 0 64 64"><image width="64" height="64" xlink:href="data:image/png;base64,%s"/></symbol>`, id, base64.StdEncoding.EncodeToString(buf.Bytes()))
			}
		}
		fmt.Fprintf(&out, `<use xlink:href="#%s" href="#%s" x="%s" y="%s" width="%s" height="%s"/>`, id, id, num(x), num(y), num(size), num(size))
	}

	for _, b := range m.boxes {
		if b.shape != "group" {
			continue
		}
		col := topoGroupColors(b.app, dark)
		rect(b.x, b.y, b.w, b.h, 12, paint("fill", p.Surface.Alpha(0.4)))
		fmt.Fprintf(&out, `<path d="M%s %sV%sQ%s %s %s %sH%sQ%s %s %s %sV%sZ" %s/>`, num(b.x), num(b.y+groupHeaderH), num(b.y+12), num(b.x), num(b.y), num(b.x+12), num(b.y),
			num(b.x+b.w-12), num(b.x+b.w), num(b.y), num(b.x+b.w), num(b.y+12), num(b.y+groupHeaderH), paint("fill", col.header))
		rect(b.x, b.y, b.w, b.h, 12, `fill="none" stroke-width="2" `+paint("stroke", col.border))
		icon(b.icon, b.x+16, b.y+14, 28, col.icon)
		title := fitText(b.name, b.w-120, 24)
		text(b.x+56, b.y+37, 24, 700, col.label, title, "")
		text(b.x+68+float32(len([]rune(title)))*24*0.6, b.y+32, 12, 400, p.Text2, fmt.Sprint(b.count), "")
	}
	heads := map[string]string{}
	for _, l := range m.lines {
		color := hexOf(l.color)
		head, ok := heads[color]
		if !ok {
			head = fmt.Sprintf("a%d", len(heads))
			heads[color] = head
			fmt.Fprintf(&defs, `<marker id="%s" viewBox="0 0 10 10" markerWidth="6" markerHeight="6" markerUnits="strokeWidth" orient="auto" refX="9" refY="5"><path d="M0 1L9 5L0 9Z" fill="%s"/></marker>`, head, color)
		}
		dash := ""
		if len(l.dash) == 2 {
			dash = fmt.Sprintf(` stroke-dasharray="%g %g"`, l.dash[0], l.dash[1])
		}
		var d strings.Builder
		for i, q := range roundedLine(l.pts, 6) {
			fmt.Fprintf(&d, "%s%s %s", cond(i == 0, "M", "L"), num(q[0]), num(q[1]))
		}
		fmt.Fprintf(&out, `<path d="%s" fill="none" stroke="%s" stroke-width="%g"%s marker-end="url(#%s)"/>`, d.String(), color, l.width, dash, head)
	}
	for _, b := range m.boxes {
		switch b.shape {
		case "collapsed":
			col := topoGroupColors(b.app, dark)
			rect(b.x, b.y, b.w, b.h, 12, paint("fill", p.Surface))
			rect(b.x, b.y, b.w, b.h, 12, paint("fill", col.header)+` stroke-width="2" `+paint("stroke", col.border))
			icon(b.icon, b.x+12, b.y+12, 16, col.icon)
			text(b.x+34, b.y+25, 14, 700, col.label, fitText(fmt.Sprintf("%s (%d)", b.name, b.count), b.w-60, 14), "")
			if b.status != "" {
				fmt.Fprintf(&out, `<circle cx="%s" cy="%s" r="4" %s/>`, num(b.x+b.w-16), num(b.y+20), paint("fill", topoStatusColor(b.status)))
			}
			if b.detail != "" && b.h >= 44 {
				text(b.x+12, b.y+46, 11, 400, p.Text2, fitText(b.detail, b.w-24, 11), "")
			}
		case "internet":
			rect(b.x, b.y+8, b.w, b.h-16, (b.h-16)/2, paint("fill", p.Selection.Over(p.Surface))+" "+paint("stroke", p.SelectionBorder))
			icon(b.icon, b.x+16, b.y+b.h/2-9, 18, p.AccentText)
			text(b.x+42, b.y+b.h/2+5, 14, 500, p.AccentText, b.name, "")
		case "resource":
			stroke, wash, width := p.Border, p.Surface, 1
			switch b.status {
			case "degraded":
				stroke, wash, width = rgbHex(0xEAB308).Alpha(0.6), rgbHex(0xFB923C).Alpha(0.12), 2
			case "unhealthy":
				stroke, wash, width = rgbHex(0xEF4444).Alpha(0.7), rgbHex(0xF87171).Alpha(0.15), 2
			case "neutral":
				stroke, wash, width = rgbHex(0x38BDF8).Alpha(0.55), rgbHex(0x38BDF8).Alpha(0.1), 2
			}
			rect(b.x, b.y, b.w, b.h, 8, fmt.Sprintf(`%s stroke-width="%d" %s`, paint("fill", wash.Over(p.Surface)), width, paint("stroke", stroke)))
			if width == 1 {
				rect(b.x+1, b.y+6, 3, b.h-12, 1.5, paint("fill", topoStatusColor(b.status)))
			}
			compact := b.h < 70
			kindY, nameY, detailY := b.y+cond[float32](compact, 17, 20), b.y+cond[float32](compact, 35, 41), b.y+cond[float32](compact, 50, 60)
			nameSize, detailSize := cond[float32](compact, 13, 14), cond[float32](compact, 11, 12)
			icon(b.icon, b.x+12, kindY-11, 14, p.Text3)
			text(b.x+31, kindY, 10, 500, p.Text3, fitText(strings.ToUpper(b.label), b.w-70, 12), "")
			if b.count >= 0 {
				text(b.x+b.w-26, kindY, 10, 400, p.Text3, fmt.Sprint(b.count), ` text-anchor="end"`)
			}
			fmt.Fprintf(&out, `<circle cx="%s" cy="%s" r="3" %s/>`, num(b.x+b.w-15), num(kindY-3.5), paint("fill", topoStatusColor(b.status)))
			text(b.x+12, nameY, nameSize, 500, p.Text, fitText(b.name, b.w-28, nameSize), "")
			if b.detail != "" && detailY+4 <= b.y+b.h {
				text(b.x+12, detailY, detailSize, 400, p.Text2, fitText(b.detail, b.w-28, detailSize), "")
			}
		}
	}
	for _, l := range m.lines {
		if l.label == "" {
			continue
		}
		w := float32(len([]rune(l.label)))*6 + 8
		rect(l.labelAt.X-w/2, l.labelAt.Y-8, w, 16, 2, paint("fill", p.Surface.Alpha(0.9)))
		text(l.labelAt.X, l.labelAt.Y+3.5, 10, 400, p.Text2, l.label, ` text-anchor="middle"`)
	}

	bg := ""
	if background {
		bg = fmt.Sprintf(`<rect x="%s" y="%s" width="%s" height="%s" %s/>`, num(frame.X), num(frame.Y), num(frame.W), num(frame.H), paint("fill", p.Base))
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="%s" height="%s" viewBox="%s %s %s %s" font-family="-apple-system, BlinkMacSystemFont, &apos;Segoe UI&apos;, Roboto, Helvetica, Arial, sans-serif">
<title>%s</title>
<defs>%s</defs>
%s%s
</svg>
`, num(frame.W), num(frame.H), num(frame.X), num(frame.Y), num(frame.W), num(frame.H), xmlText(name), defs.String(), bg, out.String())
}

var drawioIcons = map[string]string{
	"Pod": "pod", "PodGroup": "pod", "Deployment": "deploy", "Rollout": "deploy", "DaemonSet": "ds", "StatefulSet": "sts",
	"ReplicaSet": "rs", "Job": "job", "CronJob": "cronjob", "JobSet": "job", "Service": "svc", "Ingress": "ing", "Gateway": "ing",
	"Endpoints": "ep", "EndpointSlice": "ep", "ConfigMap": "cm", "Secret": "secret", "SealedSecret": "secret", "ServiceAccount": "sa",
	"HorizontalPodAutoscaler": "hpa", "VerticalPodAutoscaler": "hpa", "PersistentVolumeClaim": "pvc", "PersistentVolume": "pv",
	"StorageClass": "sc", "Node": "node", "Namespace": "ns", "NetworkPolicy": "netpol", "CiliumNetworkPolicy": "netpol",
	"CiliumClusterwideNetworkPolicy": "netpol", "ClusterNetworkPolicy": "netpol", "CalicoNetworkPolicy": "netpol",
	"CalicoGlobalNetworkPolicy": "netpol", "CalicoStagedNetworkPolicy": "netpol", "CalicoStagedGlobalNetworkPolicy": "netpol",
	"CalicoStagedKubernetesNetworkPolicy": "netpol",
}

const (
	drawioIconStyle  = "aspect=fixed;sketch=0;html=1;dashed=0;verticalLabelPosition=bottom;verticalAlign=top;fillColor=#2875E2;strokeColor=#ffffff;points=[[0.005,0.63,0],[0.1,0.2,0],[0.9,0.2,0],[0.5,0,0],[0.995,0.63,0],[0.72,0.99,0],[0.5,1,0],[0.28,0.99,0]];shape=mxgraph.kubernetes.icon2;"
	drawioCloudStyle = "html=1;outlineConnect=0;fillColor=#CCCCCC;strokeColor=#6881B3;gradientColor=none;gradientDirection=north;strokeWidth=2;fontColor=#1F2937;verticalLabelPosition=bottom;verticalAlign=top;align=center;shape=mxgraph.networks.cloud;"
)

// writeDrawio writes an uncompressed .drawio file, with draw.io's own
// Kubernetes icons and every edge along the route it has on the screen.
func writeDrawio(m exportModel, name string) string {
	type cell struct {
		id, value, style string
		x, y, w, h       float32
	}
	cells := make(map[string]cell, len(m.boxes))
	parents := map[string]string{}
	label := func(lines ...string) string {
		var out []string
		for _, l := range lines {
			if l != "" {
				out = append(out, xmlText(l))
			}
		}
		return strings.Join(out, "<br>")
	}
	fit := func(s string, w float32) string { return midTruncate(s, max(6, int(w/6.5))) }
	for i, b := range m.boxes {
		c := cell{id: fmt.Sprintf("n%d", i+2), x: b.x, y: b.y, w: b.w, h: b.h}
		fill, stroke, font := "#F5F8FF", "#4A6FA5", "#1F3A5F"
		if b.app {
			fill, stroke, font = "#F0FAF6", "#3C8F6E", "#1E4D3A"
		}
		switch b.shape {
		case "group":
			c.style = fmt.Sprintf("swimlane;startSize=40;container=1;collapsible=0;html=1;whiteSpace=wrap;fillColor=%s;swimlaneFillColor=%s;strokeColor=%s;fontColor=%s;fontStyle=1;fontSize=14;align=left;spacingLeft=10;rounded=1;arcSize=2;", fill, fill, stroke, font)
			c.value = label(fmt.Sprintf("%s (%d)", b.name, b.count))
		case "collapsed":
			c.style = fmt.Sprintf("rounded=1;arcSize=8;whiteSpace=wrap;html=1;fillColor=%s;strokeColor=%s;strokeWidth=2;fontColor=%s;align=left;verticalAlign=top;spacingLeft=10;spacingTop=4;%s", fill, stroke, font, cond(b.childrenOnScreen, "container=1;collapsible=0;", ""))
			c.value = fmt.Sprintf("<b>%s</b> (%d)", xmlText(b.name), b.count) + cond(b.detail != "", "<br>"+xmlText(b.detail), "")
		case "internet":
			c.style, c.value = drawioCloudStyle, label(b.name)
			c.x, c.w, c.h = b.x+(b.w-90)/2, 90, 50
		default:
			small := b.h < 70
			k := cond[float32](small, 0.6, 1)
			c.style = fmt.Sprintf("%sprIcon=%s;fontSize=%d;", drawioIconStyle, firstNonEmpty(drawioIcons[b.kind], "crd"), cond(small, 10, 11))
			kind := b.label
			if b.count >= 0 {
				kind = fmt.Sprintf("%s (%d)", kind, b.count)
			}
			c.value = label(fit(b.name, b.w), fit(kind, b.w), cond(small, "", fit(b.detail, b.w)))
			c.x, c.w, c.h = b.x+(b.w-50*k)/2, 50*k, 48*k
		}
		cells[b.id], parents[b.id] = c, b.parent
	}
	round := func(v float32) string { return fmt.Sprintf("%g", math.Round(float64(v)*10)/10) }
	var out strings.Builder
	for _, b := range m.boxes {
		c, parent := cells[b.id], "1"
		var ox, oy float32
		if pc, ok := cells[b.parent]; ok {
			parent, ox, oy = pc.id, pc.x, pc.y
		}
		// The value is HTML, so what a label says is escaped for that and then
		// again as an attribute.
		fmt.Fprintf(&out, `<mxCell id="%s" value="%s" style="%s" vertex="1" parent="%s"><mxGeometry x="%s" y="%s" width="%s" height="%s" as="geometry"/></mxCell>`+"\n",
			c.id, xmlText(c.value), xmlText(c.style), parent, round(c.x-ox), round(c.y-oy), round(c.w), round(c.h))
	}
	for i, l := range m.lines {
		from, okF := cells[l.from]
		to, okT := cells[l.to]
		if !okF || !okT {
			continue
		}
		parent := "1"
		var ox, oy float32
		if p := parents[l.from]; p != "" && p == parents[l.to] {
			parent, ox, oy = cells[p].id, cells[p].x, cells[p].y
		}
		points := ""
		if len(l.pts) > 2 {
			for _, q := range l.pts[1 : len(l.pts)-1] {
				points += fmt.Sprintf(`<mxPoint x="%s" y="%s"/>`, round(q.X-ox), round(q.Y-oy))
			}
			points = `<Array as="points">` + points + `</Array>`
		}
		style := fmt.Sprintf("edgeStyle=orthogonalEdgeStyle;rounded=1;html=1;strokeColor=%s;strokeWidth=%g;%sendArrow=block;endFill=1;fontSize=10;labelBackgroundColor=#FFFFFF;", hexOf(l.color), l.width, cond(l.dash != nil, "dashed=1;", ""))
		fmt.Fprintf(&out, `<mxCell id="e%d" value="%s" style="%s" edge="1" parent="%s" source="%s" target="%s"><mxGeometry relative="1" as="geometry">%s</mxGeometry></mxCell>`+"\n",
			i, xmlText(label(l.label)), style, parent, from.id, to.id, points)
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<mxfile host="app.diagrams.net" agent="Radar">
<diagram id="radar" name="` + xmlText(name) + `"><mxGraphModel grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="0" pageScale="1" math="0" shadow="0"><root>
<mxCell id="0"/><mxCell id="1" parent="0"/>
` + out.String() + `</root></mxGraphModel></diagram>
</mxfile>
`
}
