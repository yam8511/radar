package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The Velero entry of the Resources sidebar
// (web/src/components/velero/useVeleroSidebarWorkspace.ts).

const (
	vlScreenSidebarLabel    = "Backup & restore"
	vlScreenSidebarCategory = "Velero"
)

// vlScreenNavShown are the screens and the other kinds a filter leaves.
func (a *App) vlScreenNavShown(filter string) (tabs []int, kinds []KindItem) {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), filter) }
	all := filter == "" || has(vlScreenSidebarLabel) || has(vlScreenSidebarCategory)
	for tab, label := range veleroTabs {
		t, listed := vlScreenTabs[tab]
		if all || has(label) || listed && (has(t.kind) || has(veleroGroup)) {
			tabs = append(tabs, tab)
		}
	}
	for _, s := range a.catalog.Sections() {
		if s.Title != vlScreenSidebarCategory {
			continue
		}
		for _, it := range s.Items {
			// The screens are those kinds' lists.
			if _, ok := vlScreenTabOf(it); !ok && (filter == "" || has(it.Kind) || has(it.Group)) {
				kinds = append(kinds, it)
			}
		}
	}
	return tabs, kinds
}

// vlScreenListed says the open screen is the kind's list.
func (a *App) vlScreenListed(it KindItem) bool {
	tab, ok := vlScreenTabOf(it)
	return ok && a.page == pageVelero && a.velero.tab == tab
}

func (a *App) vlScreenNav(c *ui.Context, p *palette, filter string) {
	a.pollVelero(c)
	v := a.velero
	tabs, kinds := a.vlScreenNavShown(filter)
	onPage := a.page == pageVelero
	read := v.loaded && v.data.Installed && v.context == a.context
	var total pgScreenNavCount
	if read {
		total = vlScreenAttentionCount(v.data)
	}
	if a.vlScreenNavHead(c.Key("head"), p, total) && !onPage {
		a.veleroTab(veleroTabOverview)
	}
	kindOpen := a.page == "" && slices.ContainsFunc(kinds, func(it KindItem) bool { return it.ID() == a.item.ID() })
	if !onPage && !kindOpen && filter == "" {
		return
	}
	ui.Column(c.Key("screens")).Gap(2).MinWidth(0).Children(func() {
		for _, tab := range tabs {
			on := onPage && v.tab == tab
			label := veleroTabs[tab]
			b := ui.ButtonBase(c.Key(label)).Label(label).Row().Gap(6).Padding(6, 12, 6, 38).Radius(8).Justify(ui.Start).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
			switch {
			case on:
				b.Background(p.SelectionStrong)
			case b.Hovered():
				b.Background(p.Elevated)
			}
			b.Children(func() {
				ui.Text(c, label).FontSize(14).FontWeight(cond(on, 500, 400)).TextColor(cond(on, p.AccentText, p.Text2)).SingleLine().Grow(1).MinWidth(0)
				// Beside a count the longest label has no room for a star that only offers.
				if it, ok := a.catalog.ForRef(vlScreenTabs[tab].kind, veleroGroup); ok && (b.Hovered() || a.pinned(it)) {
					a.pinStar(c, p, it)
				}
				if read {
					pgScreenNavPill(c, p, vlScreenTabCount(v.data, tab))
				}
			})
			if b.Clicked() {
				a.veleroTab(tab)
			}
		}
		if len(kinds) == 0 {
			return
		}
		label := fmt.Sprintf("Other kinds (%d)", len(kinds))
		open, chosen := v.open["sidebar-kinds"]
		open = cond(chosen, open, kindOpen)
		head := ui.ButtonBase(c.Key("kinds")).Label(label).Row().Gap(6).Padding(6, 8, 4, 38).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		head.Children(func() {
			ui.Icon(c, cond(open || filter != "", lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3)
			ui.Text(c, strings.ToUpper(label)).FontSize(10.5).FontWeight(600).LetterSpacing(0.3).TextColor(cond(head.Hovered(), p.Text2, p.Text3)).SingleLine()
		})
		if head.Clicked() {
			v.open["sidebar-kinds"] = !open
		}
		if !open && filter == "" {
			return
		}
		ui.Column(c.Key("kind-rows")).Gap(2).PaddingLeft(16).MinWidth(0).Children(func() {
			for _, it := range kinds {
				a.kindRow(c.Key(it.ID()), p, it)
			}
		})
	})
}

// vlScreenNavHead is the entry itself: the job Velero does, with its name
// beneath.
func (a *App) vlScreenNavHead(c *ui.Context, p *palette, n pgScreenNavCount) bool {
	row := ui.ButtonBase(c).Label(vlScreenSidebarLabel+" "+vlScreenSidebarCategory).Row().Gap(8).Padding(5, 12).Radius(10).
		AlignItems(ui.Center).Justify(ui.Start).MinWidth(0).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(p.Elevated)
	}
	row.Children(func() {
		ui.Icon(c, lucide.Archive()).FontSize(16).TextColor(p.Text)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
			ui.Text(c, vlScreenSidebarLabel).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
			ui.Text(c, vlScreenSidebarCategory).FontSize(12).TextColor(p.Text3).SingleLine()
		})
		pgScreenNavPill(c, p, n)
	})
	return row.Clicked()
}
