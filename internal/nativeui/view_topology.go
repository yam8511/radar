package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

var topoViews = []string{"resources", "traffic"}

func (a *App) topologyPage(c *ui.Context, tk *theme.Tokens) {
	tv := a.topo
	sub := ""
	if tv.loaded && tv.err == nil {
		sub = fmt.Sprintf("%d objects · %d links", len(tv.data.Nodes), len(tv.layout.Edges))
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Topology", sub, tv.loading, func() {
			ui.Box(c.Key("topo-search")).Width(220).Children(func() {
				field.SearchBar(c, &tv.query, field.SearchBarProps{Placeholder: "Highlight by name", Size: theme.Small})
			})
			sel := tv.viewTab
			nav.Tabs(c.Key("topo-view"), &sel, nav.TabsProps{Items: []nav.TabItem{
				{Label: "Resources", Icon: lucide.Boxes()},
				{Label: "Traffic", Icon: lucide.Route()},
			}, Variant: nav.TabsSquare, Size: theme.Small}, nil)
			if sel != tv.viewTab {
				tv.viewTab, tv.view = sel, topoViews[sel]
				a.loadTopology()
			}
			if action.ActionIcon(c.Key("zoom-out"), lucide.ZoomOut(), action.ActionIconProps{Title: "Zoom out"}).Clicked() {
				tv.zoom = max(tv.zoom/1.25, 0.4)
			}
			if action.ActionIcon(c.Key("zoom-in"), lucide.ZoomIn(), action.ActionIconProps{Title: "Zoom in"}).Clicked() {
				tv.zoom = min(tv.zoom*1.25, 2)
			}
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
		if len(t.Nodes) == 0 {
			ui.Box(c).Grow(1).Center().Children(func() {
				ui.Text(c, "Nothing to draw in this view.").TextColor(tk.TextSecondary)
			})
			return
		}
		a.topoCanvas(c, tk)
		topoLegend(c, tk)
	})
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

	ui.ScrollBoth(c.Key("topo-scroll")).Grow(1).Basis(0).MinHeight(0).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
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
}

func (a *App) topoNode(c *ui.Context, tk *theme.Tokens, n TopoNode, x, y, z float32, selected, match bool) {
	ns, _ := n.Data["namespace"].(string)
	el := ui.ButtonBase(c.Key(n.ID)).Label(refLabel(n.Kind, ns, n.Name)).Absolute().Left(x).Top(y).
		Size(topoNodeW*z, topoNodeH*z).Row().Radius(tk.BorderRadius*z).Background(tk.BgElevated).
		Border(1, tk.Border).Tooltip(topoTooltip(n))
	switch {
	case selected:
		el.Border(2, tk.Primary)
	case match:
		el.Border(2, tk.Warning).Background(tk.WarningBg)
	}
	el.Children(func() {
		ui.Box(c).Width(4 * z).Height(topoNodeH*z - 2).Shrink(0).Background(statusColor(tk, n.Status)).Radius(2 * z)
		ui.Column(c).Grow(1).MinWidth(0).PaddingX(8 * z).Justify(ui.Center).Children(func() {
			ui.Text(c, n.Kind).FontSize(tk.FontSizeSM * z).TextColor(tk.TextSecondary).SingleLine()
			ui.Text(c, n.Name).FontSize(tk.FontSize * z).Bold().SingleLine().TruncateMiddle()
		})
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
