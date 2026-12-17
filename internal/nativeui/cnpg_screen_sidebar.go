package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The CloudNativePG entry of the Resources sidebar
// (web/src/components/cnpg/useCNPGSidebarWorkspace.ts).

const (
	pgScreenSidebarLabel    = "Databases"
	pgScreenSidebarCategory = "CloudNativePG"
	pgScreenUnmeasured      = " Disk use and replication lag are counted on the CloudNativePG views."
)

// pgScreenNavCount is the attention count of a screen: label is empty when
// there is nothing to show, and "–" when it is not known.
type pgScreenNavCount struct {
	label, title string
}

// pgScreenAttention counts a screen's clusters. Disk use and replication lag
// only ever add problems, so a count without them is a floor, and its zero is
// not "none".
func pgScreenAttention(f *cnpgFleet, tab string, measured bool) pgScreenNavCount {
	n, what, extra := 0, "", ""
	switch tab {
	case cnpgTabClusters:
		n, what = f.Attention, "clusters need attention"
		if !measured {
			extra = pgScreenUnmeasured
		}
	case cnpgTabBackups:
		n, what = f.Counts["protection"], "clusters with failing backups or WAL archiving"
	case cnpgTabDeclarations:
		n, what = f.Counts["declarations"], "clusters with declarations that are not reconciled"
	case cnpgTabPooling:
		n, what = f.Counts["pooling"], "clusters with Pooler problems"
	default:
		return pgScreenNavCount{}
	}
	partial := len(f.Incomplete) > 0
	switch {
	case n == 0 && partial:
		return pgScreenNavCount{"–", "Unknown: some CloudNativePG data could not be read." + extra}
	case n == 0 && extra != "":
		return pgScreenNavCount{"–", "None found in the workspace read." + extra}
	case n == 0:
		return pgScreenNavCount{}
	}
	title := fmt.Sprintf("%d %s.", n, what)
	if partial {
		title += " Some CloudNativePG data is not readable, so this is a lower bound."
	}
	if partial || extra != "" {
		return pgScreenNavCount{fmt.Sprintf("≥%d", n), "At least " + title + extra}
	}
	return pgScreenNavCount{fmt.Sprint(n), title}
}

func (a *App) pgScreenKinds() []KindItem {
	for _, s := range a.catalog.Sections() {
		if s.Title == pgScreenSidebarCategory {
			return s.Items
		}
	}
	return nil
}

// pgScreenNavShown are the screens and the other kinds a filter leaves.
func (a *App) pgScreenNavShown(filter string) (screens []string, kinds []KindItem) {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), filter) }
	all := filter == "" || has(pgScreenSidebarLabel) || has(pgScreenSidebarCategory)
	for _, t := range cnpgTabs {
		if all || has(t) || t == cnpgTabClusters && has("Cluster") {
			screens = append(screens, t)
		}
	}
	for _, it := range a.pgScreenKinds() {
		// Clusters is the Cluster kind's list.
		if !isCNPGCluster(it) && (filter == "" || has(it.Kind) || has(it.Group)) {
			kinds = append(kinds, it)
		}
	}
	return screens, kinds
}

// pgScreenSidebarRead keeps the counts current on the other Resources pages,
// where nothing else reads the workspace. Disk use and lag are left out there,
// and an older reading of them with it.
func (a *App) pgScreenSidebarRead(c *ui.Context) {
	v := a.cnpg
	if a.page == pageCNPG || a.switching() {
		return
	}
	c.After(homeStep)
	if v.due != nil && v.scope == a.homeScope() && (v.loading || time.Now().Before(v.due["workspace"])) {
		return
	}
	if scope := a.homeScope(); v.scope != scope || v.due == nil {
		v.cnpgSource = cnpgSource{scope: scope, gen: v.gen, due: map[string]time.Time{}}
	}
	v.disk.ok, v.disk.err, v.metrics.ok, v.metrics.err = false, nil, false, nil
	delete(v.due, "disk")
	delete(v.due, "metrics")
	v.due["workspace"] = time.Now().Add(30 * time.Second)
	a.readCNPGWorkspace(&v.cnpgSource, a.selectedNamespaces(), func() {})
}

func (a *App) pgScreenNav(c *ui.Context, p *palette, filter string) {
	a.pgScreenSidebarRead(c)
	v := a.cnpg
	screens, kinds := a.pgScreenNavShown(filter)
	onPage := a.page == pageCNPG
	count := func(tab string) pgScreenNavCount {
		if !v.loaded || !v.data.Installed {
			return pgScreenNavCount{}
		}
		return pgScreenAttention(&v.fleet, tab, onPage)
	}
	if a.pgScreenNavHead(c.Key("head"), p, count(cnpgTabClusters)) && !onPage {
		v.openTab(cnpgTabClusters, "")
		a.setKind(pageCNPG)
	}
	kindOpen := a.page == "" && slices.ContainsFunc(kinds, func(it KindItem) bool { return it.ID() == a.item.ID() })
	if !onPage && !kindOpen && filter == "" {
		return
	}
	cluster, hasCluster := a.catalog.ForRef("Cluster", cnpgGroup)
	ui.Column(c.Key("screens")).Gap(2).MinWidth(0).Children(func() {
		for _, tab := range screens {
			on := onPage && v.tab == tab
			b := ui.ButtonBase(c.Key(tab)).Label(tab).Row().Gap(6).Padding(6, 12, 6, 38).Radius(8).Justify(ui.Start).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
			switch {
			case on:
				b.Background(p.SelectionStrong)
			case b.Hovered():
				b.Background(p.Elevated)
			}
			b.Children(func() {
				ui.Text(c, tab).FontSize(14).FontWeight(cond(on, 500, 400)).TextColor(cond(on, p.AccentText, p.Text2)).SingleLine().Grow(1).MinWidth(0)
				if tab == cnpgTabClusters && hasCluster {
					a.pinStar(c, p, cluster)
				}
				pgScreenNavPill(c, p, count(tab))
			})
			if b.Clicked() {
				v.openTab(tab, "")
				if !onPage {
					a.setKind(pageCNPG)
				}
			}
		}
		if ns := a.selectedNamespaces(); len(ns) > 0 {
			ui.Text(c.Key("scope"), "Counts for namespace "+strings.Join(ns, ", ")).FontSize(11).TextColor(p.Text3).Padding(2, 8, 0, 38).Wrap().MinWidth(0)
		}
		if len(kinds) == 0 {
			return
		}
		label := fmt.Sprintf("Other kinds (%d)", len(kinds))
		open, chosen := a.pgScreens().open["sidebar-kinds"]
		open = cond(chosen, open, kindOpen)
		head := ui.ButtonBase(c.Key("kinds")).Label(label).Row().Gap(6).Padding(6, 8, 4, 38).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		head.Children(func() {
			ui.Icon(c, cond(open || filter != "", lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3)
			ui.Text(c, strings.ToUpper(label)).FontSize(10.5).FontWeight(600).LetterSpacing(0.3).TextColor(cond(head.Hovered(), p.Text2, p.Text3)).SingleLine()
		})
		if head.Clicked() {
			a.pgScreens().open["sidebar-kinds"] = !open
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

// pgScreenNavHead is the entry itself: the job it does, with its tool beneath.
func (a *App) pgScreenNavHead(c *ui.Context, p *palette, n pgScreenNavCount) bool {
	row := ui.ButtonBase(c).Label(pgScreenSidebarLabel+" "+pgScreenSidebarCategory).Row().Gap(8).Padding(5, 12).Radius(10).
		AlignItems(ui.Center).Justify(ui.Start).MinWidth(0).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(p.Elevated)
	}
	row.Children(func() {
		ui.Icon(c, lucide.Database()).FontSize(16).TextColor(p.Text)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
			ui.Text(c, pgScreenSidebarLabel).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
			ui.Text(c, pgScreenSidebarCategory).FontSize(12).TextColor(p.Text3).SingleLine()
		})
		pgScreenNavPill(c, p, n)
	})
	return row.Clicked()
}

func pgScreenNavPill(c *ui.Context, p *palette, n pgScreenNavCount) {
	if n.label == "" {
		return
	}
	bg, ink := p.Elevated, p.TextDisabled
	if n.label != "–" {
		ink = toneInk(p, ToneDegraded)
		bg = ink.Alpha(0.15)
	}
	ui.Text(c.Key("count"), n.label).Font(fontMono).FontSize(12).TextColor(ink).Background(bg).Radius(4).
		MinWidth(countPillWidth).Padding(2, 4).TextAlign(ui.Center).Shrink(0).Tooltip(n.title)
}
