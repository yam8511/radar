package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

var topoViews = []string{"resources", "traffic"}

func (a *App) topologyPage(c *ui.Context, tk *theme.Tokens) {
	tv := a.topo
	p := a.pal()
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		if tv.filtersOpen && tv.loaded {
			a.topoFilters(c)
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(12, 16).Gap(10).Children(func() {
			ui.Row(c).Shrink(0).Gap(10).AlignItems(ui.Center).Children(func() {
				if !tv.filtersOpen && a.iconButton(c.Key("topo-filters"), lucide.Funnel(), "Show filters", p.Text2) {
					tv.filtersOpen = true
				}
				ui.Text(c, "All Namespaces").FontSize(14).TextColor(p.Text2)
				if ns := a.selectedNamespaces(); len(ns) > 0 {
					ui.Text(c, "/").FontSize(14).TextColor(p.Text3)
					ui.Text(c, strings.Join(ns, ", ")).FontSize(14).FontWeight(500).TextColor(p.Text).
						Padding(2, 10).Radius(6).Background(p.Elevated).Border(1, p.Border)
				}
				ui.Box(c.Key("topo-search")).Width(240).Children(func() {
					field.SearchBar(c, &tv.query, field.SearchBarProps{Placeholder: "Search", ShortKey: "/"})
				})
				ui.Box(c).Grow(1)
				if tv.loading {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if tv.loaded && tv.err == nil {
					ui.Text(c, fmt.Sprintf("%d objects · %d links", len(tv.layout.Pos), len(tv.layout.Edges))).FontSize(13).TextColor(p.Text3)
				}
				ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(6, 12).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Background(p.Success)
					ui.Text(c, "Auto-updating").FontSize(14).TextColor(p.Text2)
				})
				a.segmented(c.Key("topo-view"), []string{"Resources", "Traffic"}, &tv.viewTab, func(i int) {
					tv.view = topoViews[i]
					a.loadTopology()
				})
			})
			if tv.err != nil {
				feedback.Alert(c, "Could not read the topology", feedback.AlertProps{Type: feedback.Error, Description: tv.err.Error(), Selectable: true})
			}
			if !tv.loaded {
				ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
				return
			}
			t := tv.data
			switch {
			case t.RequiresNamespaceFilter:
				feedback.Alert(c, "This cluster is too large to draw every namespace", feedback.AlertProps{Type: feedback.Info, Description: "Pick a namespace at the top to draw its objects."})
				return
			case len(t.Nodes) > topoMaxNodes:
				feedback.Alert(c, fmt.Sprintf("%d objects are too many to draw here", len(t.Nodes)), feedback.AlertProps{Type: feedback.Info, Description: "Pick a namespace at the top to draw fewer."})
				return
			}
			if notes := topoNotes(t); notes != "" {
				feedback.Alert(c, notes, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
			}
			if len(tv.layout.Pos) == 0 {
				ui.Box(c).Grow(1).Center().Children(func() {
					ui.Text(c, "Nothing to draw in this view.").TextColor(p.Text2)
				})
				return
			}
			a.topoCanvas(c, tk)
			topoLegend(c, tk)
		})
	})
}

// segmented is the web UI's two-way switch: the chosen side filled with the
// accent.
func (a *App) segmented(c *ui.Context, labels []string, sel *int, changed func(int)) {
	p := a.pal()
	ui.Row(c).Gap(2).Padding(3).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		for i, l := range labels {
			b := ui.ButtonBase(c.Key(l)).Label(l).Row().Padding(5, 14).Radius(6).Cursor(ui.CursorPointer)
			color := p.Text2
			switch {
			case i == *sel:
				b.Background(p.Accent)
				color = ui.RGB(0xFF, 0xFF, 0xFF)
			case b.Hovered():
				b.Background(p.Hover)
			}
			b.Children(func() { ui.Text(c, l).FontSize(14).FontWeight(500).TextColor(color) })
			if b.Clicked() && i != *sel {
				*sel = i
				changed(i)
			}
		}
	})
}

// topoCategories orders the Filters sidebar as the web UI does.
var topoCategories = []struct {
	name  string
	kinds []string
}{
	{"Networking", append(append([]string{}, networkKinds...), "HTTPRoute", "GRPCRoute", "Gateway")},
	{"Workloads", workloadKinds},
	{"Configuration", configKinds},
	{"Storage", storageKinds},
	{"Access Control", accessKinds},
	{"Cluster", clusterKinds},
}

// topoFilters is the Filters sidebar: each kind drawn, with its count, to
// turn on or off.
func (a *App) topoFilters(c *ui.Context) {
	tv := a.topo
	p := a.pal()
	count := map[string]int{}
	for _, n := range tv.data.Nodes {
		count[n.Kind]++
	}
	sections := make([][]string, len(topoCategories)+1)
	for kind := range count {
		placed := false
		for i, cat := range topoCategories {
			if slices.Contains(cat.kinds, kind) {
				sections[i] = append(sections[i], kind)
				placed = true
				break
			}
		}
		if !placed {
			sections[len(topoCategories)] = append(sections[len(topoCategories)], kind)
		}
	}
	ui.Column(c.Key("topo-filters")).Width(300).Shrink(0).Background(p.Sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Padding(14, 18).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Filters").FontSize(16).FontWeight(500).TextColor(p.Text).Grow(1)
			if a.iconButton(c.Key("hide-filters"), lucide.ChevronLeft(), "Hide filters", p.Text2) {
				tv.filtersOpen = false
			}
		})
		ui.Row(c).Padding(10, 18).Gap(8).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			for _, b := range []struct {
				label string
				icon  *ui.SVG
				hide  bool
			}{{"Show All", lucide.Eye(), false}, {"Hide All", lucide.EyeOff(), true}} {
				el := ui.ButtonBase(c.Key(b.label)).Label(b.label).Row().Gap(6).Grow(1).Basis(0).Padding(7, 10).Radius(6).
					Justify(ui.Center).AlignItems(ui.Center).Background(p.Elevated).Cursor(ui.CursorPointer)
				if el.Hovered() {
					el.Background(p.Hover)
				}
				el.Children(func() {
					ui.Icon(c, b.icon).FontSize(14).TextColor(p.Text2)
					ui.Text(c, b.label).FontSize(14).TextColor(p.Text2)
				})
				if el.Clicked() {
					clear(tv.hidden)
					if b.hide {
						for k := range count {
							tv.hidden[k] = true
						}
					}
					a.relayoutTopology()
				}
			}
		})
		ui.Scroll(c.Key("topo-filter-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Padding(8, 14).Gap(4).Children(func() {
				for i, kinds := range sections {
					if len(kinds) == 0 {
						continue
					}
					name := "Custom resources"
					if i < len(topoCategories) {
						name = topoCategories[i].name
						order := topoCategories[i].kinds
						slices.SortFunc(kinds, func(x, y string) int { return slices.Index(order, x) - slices.Index(order, y) })
					} else {
						slices.Sort(kinds)
					}
					ui.Text(c, strings.ToUpper(name)).FontSize(13).FontWeight(500).LetterSpacing(0.8).TextColor(p.Text2).Padding(14, 4, 6, 4)
					for _, k := range kinds {
						a.topoFilterRow(c.Key("kind:"+k), k, count[k])
					}
				}
			})
		})
		shown := len(tv.layout.Pos)
		ui.Row(c).Padding(12, 18).Gap(4).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, fmt.Sprintf("Showing %d of %d resources", shown, len(tv.data.Nodes))).FontSize(14).TextColor(p.Text2)
			if n := len(tv.data.Nodes) - shown; n > 0 {
				ui.Text(c, fmt.Sprintf("· %d filtered", n)).FontSize(14).TextColor(p.Warning)
			}
		})
	})
}

func (a *App) topoFilterRow(c *ui.Context, kind string, n int) {
	tv := a.topo
	p := a.pal()
	off := tv.hidden[kind]
	el := ui.ButtonBase(c).Label(kind).Row().Gap(12).Padding(9, 12).Radius(8).AlignItems(ui.Center).
		Background(p.Elevated).Cursor(ui.CursorPointer)
	if el.Hovered() {
		el.Background(p.Hover)
	}
	if off {
		el.Background(ui.Color{}).Opacity(0.5)
	}
	el.Children(func() {
		ui.Icon(c, kindIcon(kind, "")).FontSize(18).TextColor(p.Text2)
		ui.Text(c, kind).FontSize(15).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
		countPill(c, p, fmt.Sprint(n), false, false)
	})
	if el.Clicked() {
		if off {
			delete(tv.hidden, kind)
		} else {
			tv.hidden[kind] = true
		}
		a.relayoutTopology()
	}
}

func topoNotes(t Topology) string {
	var parts []string
	if len(t.HiddenKinds) > 0 {
		parts = append(parts, "hidden to keep the drawing fast: "+strings.Join(t.HiddenKinds, ", "))
	}
	if t.SummaryMode {
		parts = append(parts, "Pods are counted per workload, not drawn one by one")
	}
	parts = append(parts, t.Warnings...)
	if len(parts) == 0 {
		return ""
	}
	s := strings.Join(parts, "; ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// edgeColor gives each relationship its own color, as the web UI does.
func edgeColor(tk *theme.Tokens, typ string) ui.Color {
	switch typ {
	case "exposes", "routes-to":
		return tk.Info
	case "uses", "configures":
		return tk.Warning
	case "protects":
		return tk.Success
	}
	return tk.TextQuaternary
}

func statusColor(tk *theme.Tokens, status string) ui.Color {
	switch status {
	case "healthy":
		return tk.Success
	case "degraded", "warning":
		return tk.Warning
	case "unhealthy", "error":
		return tk.Error
	}
	return tk.TextQuaternary
}

func (a *App) topoCanvas(c *ui.Context, tk *theme.Tokens) {
	tv := a.topo
	l := tv.layout
	z := tv.zoom
	const pad = 16
	selected := ""
	if d := a.detail; d != nil {
		for _, n := range tv.data.Nodes {
			ns, _ := n.Data["namespace"].(string)
			if n.Kind == d.item.Kind && n.Name == d.name && ns == d.namespace {
				selected = n.ID
			}
		}
	}
	q := strings.ToLower(strings.TrimSpace(tv.query))
	matches := func(n TopoNode) bool { return q != "" && strings.Contains(strings.ToLower(n.Name), q) }

	pal := a.pal()
	ui.Column(c.Key("topo-frame")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.ScrollBoth(c.Key("topo-scroll")).Grow(1).Basis(0).MinHeight(0).Radius(10).
			Background(pal.Base).Border(1, pal.Border).Children(func() {
			canvas := ui.Box(c).Size(l.W*z+2*pad, l.H*z+2*pad).Shrink(0)
			canvas.Draw(func(p *ui.Painter, r ui.Rect) {
				for _, e := range l.Edges {
					s, t := l.Pos[e.Source], l.Pos[e.Target]
					x0, y0 := r.X+pad+(s.X+topoNodeW)*z, r.Y+pad+(s.Y+topoNodeH/2)*z
					x1, y1 := r.X+pad+t.X*z, r.Y+pad+(t.Y+topoNodeH/2)*z
					mid := (x1 - x0) / 2
					path := new(ui.Path).MoveTo(x0, y0).CubeTo(x0+mid, y0, x1-mid, y1, x1, y1)
					width := float32(1.2)
					color := edgeColor(tk, e.Type)
					if selected != "" {
						if e.Source == selected || e.Target == selected {
							width = 2.4
						} else {
							color = color.Alpha(0.35)
						}
					}
					p.StrokePath(path, width, color)
				}
			}).Children(func() {
				for _, b := range l.Blocks {
					ui.Text(c.Key("block:"+b.Title), b.Title).Absolute().Left(pad).Top(pad + b.Y*z).
						FontSize(tk.FontSizeLG * z).Bold().TextColor(tk.TextSecondary).NoWrap()
				}
				for _, n := range tv.data.Nodes {
					pos, ok := l.Pos[n.ID]
					if !ok {
						continue
					}
					a.topoNode(c, tk, n, pad+pos.X*z, pad+pos.Y*z, z, n.ID == selected, matches(n))
				}
			})
		})
		a.zoomControls(c)
	})
}

func (a *App) topoNode(c *ui.Context, tk *theme.Tokens, n TopoNode, x, y, z float32, selected, match bool) {
	p := a.pal()
	ns, _ := n.Data["namespace"].(string)
	status := statusColor(tk, n.Status)
	el := ui.ButtonBase(c.Key(n.ID)).Label(refLabel(n.Kind, ns, n.Name)).Absolute().Left(x).Top(y).
		Size(topoNodeW*z, topoNodeH*z).Column().Gap(1*z).Padding(6*z, 10*z).Justify(ui.Center).AlignItems(ui.Stretch).Radius(6*z).
		Background(p.Surface).Border(1, status.Alpha(0.55)).Tooltip(topoTooltip(n))
	switch {
	case selected:
		el.Border(2, p.Accent)
	case match:
		el.Border(2, p.Warning).Background(p.Warning.Alpha(0.12))
	}
	el.Children(func() {
		ui.Row(c).Gap(5 * z).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, kindIcon(n.Kind, topoGroup(n))).FontSize(11 * z).TextColor(p.Text2)
			ui.Text(c, strings.ToUpper(n.Kind)).FontSize(9 * z).LetterSpacing(0.4).TextColor(p.Text2).SingleLine().Grow(1).MinWidth(0)
			ui.Box(c).Size(6*z, 6*z).Radius(3 * z).Background(status)
		})
		ui.Text(c, n.Name).FontSize(12 * z).FontWeight(600).TextColor(p.Text).SingleLine().TruncateMiddle()
		if s, _ := n.Data["statusSummary"].(string); s != "" {
			ui.Text(c, s).FontSize(10 * z).TextColor(p.Text2).SingleLine()
		}
	})
	if el.Clicked() {
		a.openRef(n.Kind, topoGroup(n), ns, n.Name)
	}
}

func topoTooltip(n TopoNode) string {
	ns, _ := n.Data["namespace"].(string)
	lines := []string{refLabel(n.Kind, ns, n.Name), "Status: " + n.Status}
	if s, _ := n.Data["statusSummary"].(string); s != "" {
		lines = append(lines, s)
	}
	if s, _ := n.Data["statusIssue"].(string); s != "" {
		lines = append(lines, s)
	}
	return strings.Join(lines, "\n")
}

func topoLegend(c *ui.Context, tk *theme.Tokens) {
	items := []struct {
		label string
		color ui.Color
	}{
		{"manages", tk.TextQuaternary},
		{"exposes / routes to", tk.Info},
		{"uses / configures", tk.Warning},
		{"protects", tk.Success},
	}
	ui.Row(c).Shrink(0).Gap(16).AlignItems(ui.Center).Children(func() {
		for _, it := range items {
			ui.Row(c.Key(it.label)).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(18, 2).Background(it.color)
				ui.Text(c, it.label).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			})
		}
		ui.Box(c).Grow(1)
		ui.Text(c, "Click an object to open it").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	})
}

// zoomControls float at the drawing's bottom left, as the web UI's do.
func (a *App) zoomControls(c *ui.Context) {
	tv := a.topo
	p := a.pal()
	ui.Column(c.Key("zoom")).Absolute().Left(12).Bottom(12).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
		for _, z := range []struct {
			key, tip string
			icon     *ui.SVG
			apply    func()
		}{
			{"zoom-in", "Zoom in", lucide.Plus(), func() { tv.zoom = min(tv.zoom*1.25, 2) }},
			{"zoom-out", "Zoom out", lucide.Minus(), func() { tv.zoom = max(tv.zoom/1.25, 0.4) }},
			{"zoom-reset", "Actual size", lucide.Maximize(), func() { tv.zoom = 1 }},
		} {
			ui.Box(c.Key(z.key)).Padding(4).Children(func() {
				if a.iconButton(c, z.icon, z.tip, p.Text2) {
					z.apply()
				}
			})
		}
	})
}
