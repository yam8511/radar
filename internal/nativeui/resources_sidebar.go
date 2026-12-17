package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// workspaceLink is a workspace listed under Integrations in the Resources
// sidebar, in place of its custom resources' category.
type workspaceLink struct {
	page, label string
	icon        func() *ui.SVG
	categories  []string // the categories it claims
	installed   func(*App) bool
	nav         func(*App) workspaceNav
}

var integrations = []workspaceLink{
	{pageSandbox, "Agent Sandbox", lucide.Boxes, nil, (*App).sandboxInstalled, (*App).sandboxNav},
	{pageSubstrate, "Agent Substrate", lucide.Bot, nil, (*App).substrateInstalled, (*App).substrateNav},
	{pageCNPG, "CloudNativePG", lucide.Database, []string{"CloudNativePG"}, (*App).cnpgInstalled, (*App).cnpgNav},
	{pageKagent, "kagent", lucide.Bot, []string{"Agents"}, (*App).kagentInstalled, (*App).kagentNav},
	{pageVelero, "Velero", lucide.Archive, []string{"Velero"}, (*App).veleroInstalled, (*App).veleroNav},
}

const (
	resourcesSidebarWidth = 224
	countPillWidth        = 32
)

// resourcesSidebar is the web UI's ResourcesSidebar: a filter, Favorites,
// Integrations, then every category with its kinds and how many there are.
func (a *App) resourcesSidebar(c *ui.Context) {
	p := a.pal()
	bg := p.Surface
	if a.shell.dark {
		bg = p.Base
	}
	ui.Column(c.Key("kinds")).Width(resourcesSidebarWidth).Shrink(0).Background(bg).
		BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Box(c).PaddingX(8).PaddingY(12).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).Height(36).PaddingX(8).Gap(6).AlignItems(ui.Center).Radius(8).
				Background(p.Elevated).Border(1, p.BorderLight).Children(func() {
				ui.Icon(c, lucide.Search()).FontSize(14).TextColor(p.Text3)
				ui.TextInput(c.Key("kind-filter"), &a.shell.kindFilter).Placeholder("Filter resources...").
					Grow(1).FontSize(14).Background(ui.Transparent).Border(0, ui.Transparent).Padding(0)
				if a.shell.kindFilter != "" {
					b := ui.ButtonBase(c.Key("clear-filter")).Label("Clear filter").Padding(2).Radius(4).Cursor(ui.CursorPointer)
					b.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(p.Text3) })
					if b.Clicked() {
						a.shell.kindFilter = ""
					}
				}
			})
		})
		ui.Scroll(c.Key("kinds-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Padding(8).Children(func() { a.kindsNav(c, p) })
		})
	})
}

func (a *App) kindsNav(c *ui.Context, p *palette) {
	filter := strings.ToLower(strings.TrimSpace(a.shell.kindFilter))
	filtering := filter != ""
	matches := func(it KindItem) bool {
		return !filtering || strings.Contains(strings.ToLower(it.Kind), filter) || strings.Contains(strings.ToLower(it.Group), filter)
	}

	// Favorites.
	var favs []KindItem
	for _, pk := range a.shell.pinned {
		if it, ok := a.catalog.ForRef(pk.Kind, pk.Group); ok && matches(it) {
			favs = append(favs, it)
		}
	}
	ui.Column(c.Key("favorites")).PaddingBottom(8).Children(func() {
		if a.categoryHeader(c.Key("fav-head"), p, "Favorites", len(a.shell.pinned), a.shell.favoritesOpen || filtering) {
			a.shell.favoritesOpen = !a.shell.favoritesOpen
		}
		if a.shell.favoritesOpen || filtering {
			ui.Column(c).Gap(2).Children(func() {
				if len(a.shell.pinned) == 0 {
					ui.Text(c, "No pinned resources. Use the star beside a resource type to list it here.").
						FontSize(12).TextColor(p.TextDisabled).Padding(8, 12)
				}
				for _, it := range favs {
					a.kindRow(c.Key("fav:"+it.ID()), p, it)
				}
			})
		}
	})

	// Integrations.
	claimed := map[string]bool{}
	var shown []workspaceLink
	for _, in := range integrations {
		if !in.installed(a) {
			continue
		}
		for _, cat := range in.categories {
			claimed[cat] = true
		}
		match := !filtering || strings.Contains(strings.ToLower(in.label), filter)
		switch in.page {
		case pageCNPG:
			screens, kinds := a.pgScreenNavShown(filter)
			match = len(screens)+len(kinds) > 0
		case pageVelero:
			tabs, kinds := a.vlScreenNavShown(filter)
			match = len(tabs)+len(kinds) > 0
		}
		if match {
			shown = append(shown, in)
		}
	}
	if len(shown) > 0 {
		ui.Column(c.Key("integrations")).PaddingBottom(8).Children(func() {
			ui.Text(c, "INTEGRATIONS").FontSize(12).FontWeight(500).LetterSpacing(0.3).TextColor(p.Text3).Padding(6, 8)
			ui.Column(c).Gap(2).Children(func() {
				for _, in := range shown {
					if in.page == pageCNPG {
						ui.Column(c.Key("int:" + in.page)).Gap(2).MinWidth(0).Children(func() { a.pgScreenNav(c, p, filter) })
						continue
					}
					if in.page == pageVelero {
						ui.Column(c.Key("int:" + in.page)).Gap(2).MinWidth(0).Children(func() { a.vlScreenNav(c, p, filter) })
						continue
					}
					if a.navRow(c.Key("int:"+in.page), p, in.icon(), in.label, a.page == in.page, false, func() {}) {
						a.setKind(in.page)
					}
					if a.page == in.page && in.nav != nil {
						a.workspaceSubs(c.Key("subs:"+in.page), p, in.nav(a))
					}
				}
			})
		})
	}

	// Categories.
	for _, s := range a.catalog.Sections() {
		if claimed[s.Title] {
			continue
		}
		var items []KindItem
		total, unknown := 0, false
		for _, it := range s.Items {
			if !matches(it) {
				continue
			}
			n, known := a.kindCount(it)
			if known && n == 0 && !a.shell.showEmpty && !filtering && it.ID() != a.item.ID() {
				continue
			}
			items = append(items, it)
			if known {
				total += n
			} else {
				unknown = true
			}
		}
		if len(items) == 0 {
			continue
		}
		open := *a.sectionOpen(s) || filtering
		ui.Column(c.Key("cat:" + s.Title)).PaddingBottom(8).Children(func() {
			count := total
			if unknown && total == 0 {
				count = -1
			}
			if a.categoryHeader(c.Key("head"), p, s.Title, count, open) {
				o := a.sectionOpen(s)
				*o = !*o
			}
			if open {
				ui.Column(c).Gap(2).Children(func() {
					for _, it := range items {
						a.kindRow(c.Key(it.ID()), p, it)
					}
				})
			}
		})
	}

	label, icon := "Show empty kinds", lucide.Eye()
	if a.shell.showEmpty {
		label, icon = "Hide empty kinds", lucide.EyeOff()
	}
	b := ui.ButtonBase(c.Key("show-empty")).Label(label).Row().Gap(8).Padding(8, 12).MarginTop(8).Justify(ui.Start).
		AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Cursor(ui.CursorPointer)
	color := p.Text3
	if b.Hovered() {
		color = p.Text2
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(color)
		ui.Text(c, label).FontSize(12).TextColor(color)
	})
	if b.Clicked() {
		a.shell.showEmpty = !a.shell.showEmpty
	}
}

// kindCount is how many objects of the kind the scope holds, and whether
// that is known.
func (a *App) kindCount(it KindItem) (int, bool) {
	key := countKey(it.Kind, it.Group)
	if a.shell.countsUnavailable[key] || a.shell.counts == nil {
		return 0, false
	}
	n, ok := a.shell.counts[key]
	return n, ok
}

// categoryHeader is a category's uppercase title with its chevron and total;
// count -1 is unknown.
func (a *App) categoryHeader(c *ui.Context, p *palette, title string, count int, open bool) bool {
	row := ui.ButtonBase(c).Label(title).Row().Gap(8).Padding(6, 8).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
	color := p.Text3
	if row.Hovered() {
		color = p.Text2
	}
	row.Children(func() {
		chev := lucide.ChevronRight()
		if open {
			chev = lucide.ChevronDown()
		}
		ui.Icon(c, chev).FontSize(12).TextColor(color)
		ui.Text(c, strings.ToUpper(title)).FontSize(12).FontWeight(600).LetterSpacing(0.3).TextColor(color).
			SingleLine().Grow(1).MinWidth(0)
		if count >= 0 && !open {
			countPill(c, p, fmt.Sprint(count), false, false)
		}
	})
	return row.Clicked()
}

// kindRow is one kind: its icon, its name and its count.
func (a *App) kindRow(c *ui.Context, p *palette, it KindItem) {
	selected := a.page == "" && it.ID() == a.item.ID() || a.vlScreenListed(it)
	n, known := a.kindCount(it)
	if a.navRow(c, p, kindIcon(it.Kind, it.Group), it.Kind, selected, true, func() {
		label := "–"
		if known {
			label = fmt.Sprint(n)
		}
		a.pinStar(c, p, it)
		countPill(c, p, label, selected, !known)
	}) {
		a.setKind(it.ID())
	}
}

// pinStar is the button that lists a kind under Favorites, or takes it off.
func (a *App) pinStar(c *ui.Context, p *palette, it KindItem) {
	on := a.pinned(it)
	b := ui.ButtonBase(c.Key("pin")).Label(cond(on, "Unpin ", "Pin ") + it.Kind).Padding(2).Radius(4).Cursor(ui.CursorPointer).Shrink(0).
		Tooltip(cond(on, "Remove from favorites", "Add to favorites"))
	color := p.TextDisabled.Alpha(0.35)
	switch {
	case b.Hovered():
		color = p.Text
	case on:
		color = p.Warning
	}
	b.Children(func() { ui.Icon(c, lucide.Star()).FontSize(13).TextColor(color) })
	if b.Clicked() {
		a.toggleFavorite(it)
	}
}

func (a *App) pinned(it KindItem) bool {
	return slices.ContainsFunc(a.shell.pinned, func(k PinnedKind) bool { return k.Kind == it.Kind && k.Group == it.Group })
}

// toggleFavorite changes the favorites, which the web UI shares.
func (a *App) toggleFavorite(it KindItem) {
	was := a.shell.pinned
	same := func(k PinnedKind) bool { return k.Kind == it.Kind && k.Group == it.Group }
	if a.pinned(it) {
		a.shell.pinned = slices.DeleteFunc(slices.Clone(was), same)
	} else {
		a.shell.pinned = append(slices.Clone(was), PinnedKind{Name: it.Resource, Kind: it.Kind, Group: it.Group})
	}
	list := a.shell.pinned
	if list == nil {
		list = []PinnedKind{}
	}
	go func() {
		if err := a.client.PutSettings(context.Background(), map[string]any{"pinnedKinds": list}); err != nil {
			a.post(func() {
				a.shell.pinned = was
				a.toast = "Could not save the favorites: " + err.Error()
			})
		}
	}()
}

// navRow is a row of the Resources sidebar: a 32px pill, brand-tinted when
// chosen.
func (a *App) navRow(c *ui.Context, p *palette, icon *ui.SVG, label string, selected, secondary bool, trailing func()) bool {
	row := ui.ButtonBase(c).Label(label).Row().Gap(8).Padding(6, 12).Radius(10).AlignItems(ui.Center).Justify(ui.Start).
		Cursor(ui.CursorPointer).MinWidth(0)
	text := p.Text
	if secondary {
		text = p.Text2
	}
	switch {
	case selected:
		row.Background(p.SelectionStrong)
		text = p.AccentText
	case row.Hovered():
		row.Background(p.Elevated)
		text = p.Text
	}
	weight := 400
	if !secondary {
		weight = 500
	}
	row.Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(text)
		ui.Text(c, label).FontSize(14).FontWeight(weight).TextColor(text).SingleLine().Grow(1).MinWidth(0).Tooltip(label)
		trailing()
	})
	return row.Clicked()
}

func countPill(c *ui.Context, p *palette, label string, selected, muted bool) {
	bg, fg := p.Elevated, p.Text2
	if selected {
		bg, fg = brand500.Alpha(0.30), p.AccentText
	}
	if muted {
		fg = p.TextDisabled
	}
	ui.Text(c, label).Font(fontMono).FontSize(12).TextColor(fg).Background(bg).Radius(4).
		MinWidth(countPillWidth).Padding(2, 4).TextAlign(ui.Center).Shrink(0)
}

// workspaceSubs lists the open workspace's screens under its row.
func (a *App) workspaceSubs(c *ui.Context, p *palette, n workspaceNav) {
	ui.Column(c).Gap(2).Children(func() {
		for i, label := range n.items {
			on := i == n.current
			b := ui.ButtonBase(c.Key(label)).Label(label).Row().Padding(6, 10, 6, 38).Radius(8).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			switch {
			case on:
				b.Background(p.SelectionStrong)
			case b.Hovered():
				b.Background(p.Elevated)
			}
			b.Children(func() {
				ui.Text(c, label).FontSize(14).FontWeight(cond(on, 500, 400)).TextColor(cond(on, p.Text, p.Text2)).SingleLine()
			})
			if b.Clicked() {
				n.pick(i)
			}
		}
	})
}
