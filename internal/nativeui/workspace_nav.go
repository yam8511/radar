package nativeui

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// workspaceNav is a workspace's own screens, which the web UI lists under
// the workspace in the Resources sidebar rather than as tabs on the page.
type workspaceNav struct {
	items   []string
	current int
	pick    func(int)
}

func (a *App) cnpgNav() workspaceNav {
	v := a.cnpg
	return workspaceNav{cnpgTabs, max(slices.Index(cnpgTabs, v.tab), 0), func(i int) { v.openTab(cnpgTabs[i], "") }}
}

func (a *App) veleroNav() workspaceNav {
	v := a.velero
	return workspaceNav{veleroTabs, v.tab, func(i int) {
		if i != v.tab {
			v.tab = i
			a.loadVeleroRuns()
		}
	}}
}

func (a *App) kagentNav() workspaceNav {
	v := a.kagent
	return workspaceNav{kagentTabs, max(slices.Index(kagentTabs, v.tab), 0), func(i int) {
		v.open = nil
		if kagentTabs[i] != v.tab {
			v.tab, v.query = kagentTabs[i], ""
		}
	}}
}

func (a *App) sandboxNav() workspaceNav {
	v := a.sandbox
	return workspaceNav{sandboxTabs, max(slices.Index(sandboxTabs, v.tab), 0), func(i int) { v.tab = sandboxTabs[i] }}
}

func (a *App) substrateNav() workspaceNav {
	v := a.substrate
	return workspaceNav{substrateTabs, max(slices.Index(substrateTabs, v.tab), 0), func(i int) {
		if substrateTabs[i] == v.tab {
			return
		}
		v.tab = substrateTabs[i]
		if v.tab == substrateTabActors {
			v.filter, v.attention = nil, false
		}
		v.query = ""
		a.loadSubstrate()
	}}
}

// workspaceHeader is the web UI's WorkspaceHeader: the workspace's icon and
// name as a breadcrumb before the screen's title, and under it what the
// screen covers.
func (a *App) workspaceHeader(c *ui.Context, icon *ui.SVG, crumb, title, sub string, loading bool, right func()) {
	p := a.pal()
	ui.Row(c).Shrink(0).Gap(12).AlignItems(ui.End).Children(func() {
		ui.Column(c).Gap(3).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).FontSize(14).TextColor(p.Text3)
				ui.Text(c, crumb).FontSize(14).TextColor(p.Text3)
				ui.Text(c, "/").FontSize(14).TextColor(p.Text3)
				ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine()
				if loading {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
			})
			if sub != "" {
				ui.Text(c, sub).FontSize(14).TextColor(p.Text2)
			}
		})
		if right != nil {
			right()
		}
	})
}

// segments is the web UI's Segments control: a recessed strip whose chosen
// option is raised.
func (a *App) segments(c *ui.Context, labels, counts []string, sel *int) bool {
	p := a.pal()
	changed := false
	ui.Row(c).Shrink(0).Gap(2).Padding(2).Radius(8).Background(p.Elevated).Children(func() {
		for i, l := range labels {
			on := *sel == i
			label := l
			if i < len(counts) && counts[i] != "" {
				label += " " + counts[i]
			}
			b := ui.ButtonBase(c.Key(l)).Label(label).Row().Gap(6).Padding(4, 12).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			if on {
				b.Background(p.Surface)
			}
			b.Children(func() {
				ui.Text(c, l).FontSize(14).FontWeight(500).TextColor(cond(on, p.Text, p.Text2))
				if i < len(counts) && counts[i] != "" {
					ui.Text(c, counts[i]).Font(fontMono).FontSize(12).TextColor(p.Text3)
				}
			})
			if b.Clicked() && !on {
				*sel, changed = i, true
			}
		}
	})
	return changed
}

// secondaryButton is the web UI's btn-secondary.
func (a *App) secondaryButton(c *ui.Context, label string) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Padding(4, 10).Radius(6).AlignItems(ui.Center).
		Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(p.Text) })
	return b.Clicked()
}
