package nativeui

import (
	_ "embed"
	"log"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

//go:embed radar-icon.svg
var radarIconSVG []byte

var radarIcon = ui.MustParseSVG(radarIconSVG)

// shellState is the window's frame, as the web UI draws it around its views:
// the primary rail, the top bar and the Resources sidebar.
type shellState struct {
	dark      bool
	themePref string // "dark", "light", or "" when the user never chose
	collapsed bool   // the user's choice to show the rail's icons only
	narrow    bool   // the window has no room for the rail's labels

	kindFilter        string
	pinned            []PinnedKind
	counts            map[string]int
	countsUnavailable map[string]bool
	countsForbidden   map[string]bool
	countsReasons     map[string]string
	countsCoverage    map[string]resourceapi.Coverage
	favoritesOpen     bool
	integrationsOpen  map[string]bool
	showEmpty         bool
}

func (s *shellState) slim() bool { return s.collapsed || s.narrow }

// railNeeds is the window's width under which the rail shows icons only,
// whatever the user chose.
const railNeeds = 976

// SetRailCollapsed restores the rail as an earlier run left it.
func (a *App) SetRailCollapsed(on bool) { a.shell.collapsed = on }

func (a *App) toggleRail() {
	a.shell.collapsed = !a.shell.collapsed
	if a.SaveRailCollapsed == nil {
		return
	}
	if err := a.SaveRailCollapsed(a.shell.collapsed); err != nil {
		log.Printf("[nativeui] Failed to keep the rail's state: %v", err)
	}
}

func (s *shellState) themeChosen() bool { return s.themePref == "dark" || s.themePref == "light" }

// The primary rail's views, in the web UI's order, as far as this window
// has them.
const (
	viewHome      = "home"
	viewResources = "resources"
	viewIssues    = "issues"
	viewApps      = "applications"
	viewTraffic   = "traffic"
	viewTopology  = "topology"
	viewTimeline  = "timeline"
	viewHelm      = "helm"
	viewChecks    = "checks"
	viewCapacity  = "capacity"
	viewGPUs      = "gpus"
	viewCost      = "cost"
)

type railItem struct {
	view, label string
	icon        func() *ui.SVG
}

var railItems = []railItem{
	{viewHome, "Home", lucide.House},
	{viewResources, "Resources", lucide.List},
	{viewIssues, "Issues", lucide.TriangleAlert},
	{viewTopology, "Topology", lucide.Network},
	{viewApps, "Applications", lucide.Boxes},
	{viewTimeline, "Timeline", lucide.Clock},
	{viewTraffic, "Live Traffic", lucide.Activity},
	{viewHelm, "Helm", lucide.Package},
	{viewChecks, "Checks", lucide.ShieldCheck},
	{viewCapacity, "Capacity", lucide.Gauge},
	{viewGPUs, "GPUs", lucide.Cpu},
	{viewCost, "Cost", lucide.Coins},
}

// railView is the rail item the open page belongs to: the integration
// workspaces live in the Resources sidebar, as in the web UI.
func (a *App) railView() string {
	switch a.page {
	case "", pageCompare:
		return viewResources
	case pageHome:
		return viewHome
	case pageIssues:
		return viewIssues
	case pageApplications:
		return viewApps
	case pageTraffic:
		return viewTraffic
	case pageCost:
		return viewCost
	case pageTopology:
		return viewTopology
	case pageTimeline:
		return viewTimeline
	case pageHelm:
		return viewHelm
	case pageAudit, pageUpgrade, pageVulns:
		return viewChecks
	case pageCapacity:
		return viewCapacity
	case pageGPUs:
		return viewGPUs
	case pageAI, pageGitea:
		return ""
	}
	return viewResources
}

func (a *App) openView(view string) {
	switch view {
	case viewHome:
		a.setKind(pageHome)
	case viewResources:
		if a.page != "" {
			a.openKind(a.item)
		}
	case viewIssues:
		a.setKind(pageIssues)
	case viewTopology:
		a.setKind(pageTopology)
	case viewApps:
		a.setKind(pageApplications)
	case viewTraffic:
		a.setKind(pageTraffic)
	case viewCost:
		a.setKind(pageCost)
	case viewTimeline:
		a.setKind(pageTimeline)
	case viewHelm:
		a.setKind(pageHelm)
	case viewChecks:
		if a.page != pageAudit && a.page != pageUpgrade && a.page != pageVulns {
			a.setKind(pageAudit)
		}
	case viewCapacity:
		a.setKind(pageCapacity)
	case viewGPUs:
		a.setKind(pageGPUs)
	}
}

// communityURL is the web UI's Community link (web/src/components/community.tsx).
const communityURL = "https://radarhq.io/slack"

const (
	railWide   = 176
	railSlim   = 56
	headerRows = 51 // the rail's brand row and the top bar line up
)

// navRail is the web UI's primary navigation (PrimaryNavRail).
func (a *App) navRail(c *ui.Context, tk *theme.Tokens) {
	p := a.pal()
	w := float32(railWide)
	if a.shell.slim() {
		w = railSlim
	}
	ui.Column(c.Key("rail")).Width(w).Shrink(0).Background(p.Sidebar).
		BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		a.brandRow(c, p)
		current := a.railView()
		ui.Column(c).Gap(2).PaddingTop(12).PaddingX(8).Grow(1).MinHeight(0).Children(func() {
			for _, it := range railItems {
				if it.view == viewGPUs && !a.gpuDiscovered && a.page != pageGPUs {
					continue
				}
				if a.railRow(c.Key("rail:"+it.view), p, it.icon(), it.label, it.view == current) {
					if it.view == current && a.detail != nil && a.detail.full {
						a.closeDetail()
					}
					a.openView(it.view)
				}
			}
		})
		ui.Column(c).Gap(2).PaddingX(8).PaddingTop(4).
			BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
			a.whatsNewRow(c, p)
			if a.OpenURL != nil && a.railRow(c.Key("rail:community"), p, slackIcon, "Community", false) {
				if err := a.OpenURL(communityURL); err != nil {
					log.Printf("[nativeui] Failed to open %s: %v", communityURL, err)
				}
			}
			if a.railRow(c.Key("rail:settings"), p, lucide.Settings(), "Settings", a.settings != nil && a.settings.open) {
				a.openSettings(settingsOverview)
			}
		})
		if a.shell.narrow {
			return
		}
		ui.Column(c).Gap(2).PaddingX(8).PaddingTop(4).PaddingBottom(8).
			BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
			icon, label := lucide.PanelLeftClose(), "Collapse"
			if a.shell.slim() {
				icon, label = lucide.PanelLeftOpen(), "Expand"
			}
			if a.railRow(c.Key("rail:collapse"), p, icon, label, false) {
				a.toggleRail()
			}
		})
	})
}

func (a *App) brandRow(c *ui.Context, p *palette) {
	row := ui.ButtonBase(c.Key("brand")).Label("Radar — go to home").Row().Height(headerRows).Shrink(0).Justify(ui.Start).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Opacity(0.8)
	}
	row.Children(func() {
		ui.Row(c).Width(railSlim).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(28, 28).Radius(8).Clip().Padding(2).
				Background(ui.RGBA(16, 185, 129, 0.10)).BorderWidth(1, 1, 1, 1).BorderColor(ui.RGBA(16, 185, 129, 0.20)).
				Children(func() { ui.Image(c, radarIcon).Size(22, 22) })
		})
		if !a.shell.slim() {
			ui.Column(c).Children(func() {
				ui.Text(c, "Radar").FontSize(15).FontWeight(600).TextColor(p.Text).LineHeight(1)
				ui.Text(c, "BY SKYHOOK").FontSize(9).LetterSpacing(0.4).TextColor(p.Text3).PaddingTop(2)
			})
		}
	})
	if row.Clicked() {
		a.setKind(pageHome)
	}
}

// railRow is one row of the rail: a 36px pill, its icon in a 40px column.
// The current page is a neutral pill; only its icon takes the brand color.
func (a *App) railRow(c *ui.Context, p *palette, icon *ui.SVG, label string, current bool) bool {
	row := ui.ButtonBase(c).Label(label).Row().Height(36).Radius(8).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	text, iconColor := p.Text2, p.Text3
	switch {
	case current:
		row.Background(p.Active)
		text, iconColor = p.Text, p.AccentText
	case hovered:
		row.Background(p.Hover)
		text, iconColor = p.Text, p.Text2
	}
	if a.shell.slim() {
		row.Tooltip(label)
	}
	row.Children(func() {
		ui.Row(c).Width(40).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(18).TextColor(iconColor)
		})
		if !a.shell.slim() {
			ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(text).SingleLine().PaddingRight(12)
		}
	})
	return row.Clicked()
}

// iconButton is one of the top bar's square buttons.
func (a *App) iconButton(c *ui.Context, icon *ui.SVG, label string, color ui.Color) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Size(28, 28).Radius(8).Justify(ui.Center).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Tooltip(label)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	if color == (ui.Color{}) {
		color = p.Text2
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(18).TextColor(color) })
	return b.Clicked()
}

// topBar is the web UI's header: the context and namespace in one pill with
// the connection's dot, then the window's actions.
func (a *App) topBar(c *ui.Context, tk *theme.Tokens) {
	p := a.pal()
	ui.Row(c.Key("topbar")).Shrink(0).MinHeight(headerRows).PaddingX(16).Gap(12).AlignItems(ui.Center).
		Background(p.Base.Alpha(0.9)).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			a.scopePill(c)
			dot, tip, label := a.connectionLabel(p)
			ui.Box(c.Key("conn")).Size(10, 10).Radius(5).Shrink(0).Background(dot).Label(tip).Tooltip(tip).MarginLeft(4)
			if w, _ := c.Size(); label != "" && w >= 1280 {
				ui.Text(c.Key("conn-label"), label).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0)
			}
			// Settings are read at startup, so no retry clears their error.
			if a.conn.State == "disconnected" && a.conn.ErrorType != "settings" && a.conn.ErrorType != errSwitchStopped {
				if a.iconButton(c.Key("reconnect"), lucide.RefreshCw(), "Reconnect", p.Text2) {
					a.retryConnection(false)
				}
			} else if a.iconButton(c.Key("refresh"), lucide.RefreshCw(), "Refresh", p.Text2) {
				a.Refresh()
			}
			a.forwardsButton(c)
		})
		a.omnibarField(c)
		ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
			a.starButton(c)
			if a.iconButton(c.Key("ai"), lucide.Sparkles(), "AI investigations", p.AccentText) {
				a.setKind(pageAI)
			}
			a.cloudButton(c)
			if a.localShell {
				// The shell is opened for a context, so there must be one.
				ui.Box(c.Key("local-shell")).Opacity(cond[float32](a.context == "", 0.5, 1)).IgnoreInput(a.context == "").Children(func() {
					if a.iconButton(c, lucide.SquareTerminal(), "Open local terminal", ui.Color{}) {
						a.openLocalTerminal()
					}
				})
			}
			icon, label := lucide.Sun(), "Switch to light theme"
			if !a.shell.dark {
				icon, label = lucide.Moon(), "Switch to dark theme"
			}
			if a.iconButton(c.Key("theme"), icon, label, ui.Color{}) {
				a.setDark(!a.shell.dark)
			}
			if a.iconButton(c.Key("help"), lucide.CircleQuestionMark(), "Keyboard shortcuts (?)", ui.Color{}) {
				a.helpOpen = true
			}
			if a.iconButton(c.Key("diagnostics"), lucide.Bug(), "Report a bug / Diagnostics", ui.Color{}) {
				a.openDiagnostics()
			}
			ui.Text(c, "v"+trimV(a.version)).FontSize(11).TextColor(p.TextDisabled).Font(fontMono)
		})
	})
}

func trimV(v string) string {
	if len(v) > 0 && v[0] == 'v' {
		return v[1:]
	}
	return v
}

// slackIcon is the web UI's Community mark (SlackIcon), in the row's color.
var slackIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M5.042 15.165a2.528 2.528 0 0 1-2.52 2.523A2.528 2.528 0 0 1 0 15.165a2.527 2.527 0 0 1 2.522-2.52h2.52v2.52zM6.313 15.165a2.527 2.527 0 0 1 2.521-2.52 2.527 2.527 0 0 1 2.521 2.52v6.313A2.528 2.528 0 0 1 8.834 24a2.528 2.528 0 0 1-2.521-2.522v-6.313z"/><path fill="currentColor" d="M8.834 5.042a2.528 2.528 0 0 1-2.521-2.52A2.528 2.528 0 0 1 8.834 0a2.528 2.528 0 0 1 2.521 2.522v2.52H8.834zM8.834 6.313a2.528 2.528 0 0 1 2.521 2.521 2.528 2.528 0 0 1-2.521 2.521H2.522A2.528 2.528 0 0 1 0 8.834a2.528 2.528 0 0 1 2.522-2.521h6.312z"/><path fill="currentColor" d="M18.956 8.834a2.528 2.528 0 0 1 2.522-2.521A2.528 2.528 0 0 1 24 8.834a2.528 2.528 0 0 1-2.522 2.521h-2.522V8.834zM17.688 8.834a2.528 2.528 0 0 1-2.523 2.521 2.527 2.527 0 0 1-2.52-2.521V2.522A2.527 2.527 0 0 1 15.165 0a2.528 2.528 0 0 1 2.523 2.522v6.312z"/><path fill="currentColor" d="M15.165 18.956a2.528 2.528 0 0 1 2.523 2.522A2.528 2.528 0 0 1 15.165 24a2.527 2.527 0 0 1-2.52-2.522v-2.522h2.52zM15.165 17.688a2.527 2.527 0 0 1-2.52-2.523 2.526 2.526 0 0 1 2.52-2.52h6.313A2.527 2.527 0 0 1 24 15.165a2.528 2.528 0 0 1-2.522 2.523h-6.313z"/></svg>`))

// checksPage is the web UI's Checks: one page, its checks in tabs.
func (a *App) checksPage(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Fill().Children(func() {
		a.underlineTabs(c.Key("checks-tabs"), []tabLink{
			{pageAudit, "Best practices"}, {pageUpgrade, "Upgrade impact"}, {pageVulns, "Vulnerabilities"},
		})
		ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			switch a.page {
			case pageUpgrade:
				a.upgradePage(c, tk)
			case pageVulns:
				a.vulnsPage(c, tk)
			default:
				a.auditPage(c, tk)
			}
		})
	})
}

type tabLink struct{ page, label string }

// underlineTabs is the web UI's page tabs: the current one underlined in
// the brand color.
func (a *App) underlineTabs(c *ui.Context, tabs []tabLink) {
	p := a.pal()
	ui.Row(c).Shrink(0).MarginX(16).MarginTop(8).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		for _, t := range tabs {
			current := a.page == t.page
			b := ui.ButtonBase(c.Key(t.page)).Label(t.label).Column().AlignItems(ui.Stretch).Padding(8, 12, 0, 12).Cursor(ui.CursorPointer)
			color := p.Text2
			if current || b.Hovered() {
				color = p.Text
			}
			b.Children(func() {
				ui.Text(c, t.label).FontSize(14).FontWeight(500).TextColor(color).PaddingBottom(8)
				bar := ui.Transparent
				if current {
					bar = p.Accent
				}
				ui.Box(c).Height(2).Radius(1).Background(bar)
			})
			if b.Clicked() && !current {
				if t.page == pageUpgrade {
					// The target is the Upgrade tab's own: the other tabs drop it.
					a.upgrade.target = ""
				}
				a.setKind(t.page)
			}
		}
	})
}

// webTab is one of a page's own tabs: its label, an optional icon, and a
// count shown in a pill beside it when not empty.
type webTab struct {
	label string
	icon  func() *ui.SVG
	count string
	mark  func(c *ui.Context) // drawn after the label
}

// webTabs draws a page's own tabs as the web UI does, underlined in the
// brand color, and reports whether the user picked another one.
func (a *App) webTabs(c *ui.Context, tabs []webTab, sel *int) bool {
	p := a.pal()
	changed := false
	ui.Row(c).Shrink(0).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		for i, t := range tabs {
			current := *sel == i
			b := ui.ButtonBase(c.Key(t.label)).Label(t.label).Column().AlignItems(ui.Stretch).Padding(8, 12, 0, 12).Cursor(ui.CursorPointer)
			color := p.Text2
			if current || b.Hovered() {
				color = p.Text
			}
			b.Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingBottom(8).Children(func() {
					if t.icon != nil {
						ui.Icon(c, t.icon()).FontSize(15).TextColor(color)
					}
					ui.Text(c, t.label).FontSize(14).FontWeight(500).TextColor(color)
					if t.count != "" {
						countPill(c, p, t.count, false, false)
					}
					if t.mark != nil {
						t.mark(c)
					}
				})
				ui.Box(c).Height(2).Radius(1).Background(cond(current, p.Accent, ui.Transparent))
			})
			if b.Clicked() && !current {
				*sel, changed = i, true
			}
		}
	})
	return changed
}
