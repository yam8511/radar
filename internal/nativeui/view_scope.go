package nativeui

import (
	"cmp"
	"embed"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The marks the web UI shows for the cloud a cluster runs on.
//
//go:embed logos
var logoFiles embed.FS

var providerLogos = map[string]ui.ImageSource{
	"GKE": mustLogo("gcp.png"), "EKS": mustLogo("aws.png"), "EKS dark": mustLogo("aws-dark.png"), "AKS": mustLogo("azure.svg"),
}

func mustLogo(name string) ui.ImageSource {
	data, err := logoFiles.ReadFile("logos/" + name)
	if err != nil {
		panic(err)
	}
	img, err := ui.DecodeImage(data)
	if err != nil {
		panic(fmt.Sprintf("%s: %v", name, err))
	}
	return img
}

// providerLogo draws the cloud's mark; a cluster whose name tells no cloud
// has none.
func (a *App) providerLogo(c *ui.Context, provider string, size float32) {
	img := providerLogos[provider]
	if provider == "EKS" && a.shell.dark {
		img = providerLogos["EKS dark"]
	}
	if img == nil {
		return
	}
	ui.Box(c.Key("logo")).Size(size, size).Shrink(0).Center().Children(func() {
		// Amazon's mark is wider than tall.
		ui.Image(c, img).Size(size, cond(provider == "EKS", size*0.6, size))
	})
}

// clusterName is a context's cluster beside its cloud's mark, its full name
// on hover where that says more.
func (a *App) clusterName(c *ui.Context, context string, size float32, color ui.Color) {
	n := a.clusterOf(context)
	row := ui.Row(c.Key("cluster:" + context)).Gap(6).AlignItems(ui.Center).MinWidth(0)
	if n.cluster != context {
		row.Tooltip(context)
	}
	row.Children(func() {
		a.providerLogo(c, n.provider, 16)
		ui.Text(c, n.cluster).FontSize(size).FontWeight(500).TextColor(color).SingleLine().TruncateMiddle().MinWidth(0)
	})
}

type namespaceMenu struct {
	open   bool
	draft  map[string]bool
	search string
	input  ui.Handle
	focus  bool
	list   ui.ListState

	partial bool            // the panel about kinds kept in only some namespaces
	kinds   map[string]bool // its unfolded groups
}

type contextMenu struct {
	open  bool
	at    string // which of the buttons opened it
	query string
	input ui.Handle
	focus bool
	index int // the row the arrows are on
	seek  bool
}

// scopePill is the cluster and the namespaces the window shows, in one frame.
func (a *App) scopePill(c *ui.Context) {
	p := a.pal()
	ui.Row(c.Key("scope")).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Stretch).Height(32).
		Clip().MinWidth(0).Children(func() {
		a.contextCell(c, p)
		if a.ns.scope == nil {
			return
		}
		ui.Box(c).Width(1).Shrink(0).Background(p.Border)
		a.namespaceCell(c, p)
		if col := a.ns.scope.Collection; col.affects(a.ns.picks) {
			ui.Box(c).Width(1).Shrink(0).Background(p.Border)
			a.partialCell(c, p, col)
		}
	})
}

func cellButton(c *ui.Context, p *palette, label string, disabled bool) ui.Element {
	b := ui.ButtonBase(c).Label(label).Row().Gap(6).PaddingX(12).AlignItems(ui.Center).Justify(ui.Center).MinWidth(0)
	if disabled {
		return b.Disabled(true).Opacity(0.6)
	}
	if b.Cursor(ui.CursorPointer).Hovered() {
		b.Background(p.Hover)
	}
	return b
}

func (a *App) contextCell(c *ui.Context, p *palette) {
	if len(a.contexts) == 1 && a.contexts[0].Name == "in-cluster" {
		ui.Row(c.Key("context")).PaddingX(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "in-cluster").FontSize(13).FontWeight(500).TextColor(p.Info).SingleLine()
		})
		return
	}
	if a.switching() && a.sw.hidden {
		b := cellButton(c.Key("progress"), p, "Show switch progress", false)
		b.Children(func() {
			verb := cond(a.sw.op != nil && a.sw.op.Phase == "stopping", "Stopping switch to", "Switching to")
			ui.Text(c, verb+" "+a.clusterOf(a.switchTarget()).cluster+"…").FontSize(13).TextColor(p.AccentText).SingleLine()
		})
		if b.Clicked() {
			a.sw.hidden = false
		}
		return
	}
	b := cellButton(c.Key("context"), p, "Switch cluster", a.contextsLocked()).MaxWidth(264).Shrink(1)
	a.contextLabel(c, p, b, "")
	a.contextPopup(c, p, b, "header")
}

// contextLabel fills a button that opens the clusters: with text, or with the
// cluster in use.
func (a *App) contextLabel(c *ui.Context, p *palette, b ui.Element, text string) {
	name := func(s string) ui.Element {
		return ui.Text(c, s).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0)
	}
	b.Children(func() {
		if a.sw.checking || a.switching() {
			ui.Box(c).Size(16, 16).Shrink(0).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{CustomSize: 14}, nil) })
			name("Switching…")
			return
		}
		if text != "" {
			name(text)
		} else {
			x, _ := a.contextInfo(a.context)
			n := a.clusterOf(a.context)
			if n.provider == "" {
				ui.Icon(c, lucide.Server()).FontSize(14).TextColor(p.Text2).Shrink(0)
			}
			a.providerLogo(c, n.provider, 16)
			name(orDefault(n.cluster, "Unknown")).TruncateMiddle().Tooltip(a.context)
			several := a.severalSources()
			if q := nameQualifier(x, several); q != "" {
				ui.Text(c, q).FontSize(12).TextColor(p.Text3).SingleLine().MaxWidth(80).Tooltip(q)
			}
			if several && x.Source != "" {
				ui.Icon(c, lucide.FolderOpen()).FontSize(12).TextColor(p.Text3).Shrink(0).Tooltip("From kubeconfig: " + x.Source)
			}
		}
		ui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(p.Text2).Shrink(0)
	})
}

func (a *App) severalSources() bool {
	first := ""
	for _, x := range a.contexts {
		if x.Source == "" {
			continue
		}
		if first != "" && x.Source != first {
			return true
		}
		first = x.Source
	}
	return false
}

// nameQualifier is what Radar added to a context's name because another
// kubeconfig has the same one, unless it only repeats the source shown.
func nameQualifier(x ContextInfo, sourceShown bool) string {
	if x.OriginalName == "" || x.OriginalName == x.Name {
		return ""
	}
	q := strings.TrimSpace(strings.TrimPrefix(x.Name, x.OriginalName))
	if sourceShown && q == "("+x.Source+")" {
		return ""
	}
	return q
}

// contextsLocked is whether the cluster can't be chosen here.
func (a *App) contextsLocked() bool {
	return len(a.contexts) == 0 || a.configManaged || a.conn.ErrorType == "settings" || a.sw.checking || a.switching()
}

func (a *App) openContextMenu() { a.showContexts("header") }

func (a *App) showContexts(at string) {
	if a.contextsLocked() {
		return
	}
	a.ctxMenu = contextMenu{open: true, at: at, focus: true, index: -1}
}

// contextRow is one cluster in the list.
type contextRow struct {
	ContextInfo
	contextName
	qualifier, group, label string
}

// contextRows are the clusters matching the query, by cloud, then account,
// then name. Groups are named only where there is more than one account.
func (a *App) contextRows(query string) []contextRow {
	order := map[string]int{"GKE": 0, "EKS": 1, "AKS": 2, "": 3}
	several := a.severalSources()
	accounts := map[string]bool{}
	var rows []contextRow
	for _, x := range a.contexts {
		r := contextRow{ContextInfo: x, contextName: parseContextName(orDefault(x.OriginalName, x.Name)), qualifier: nameQualifier(x, several)}
		r.group = r.provider + ":" + r.account
		accounts[r.group] = true
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(x, y contextRow) int {
		return cmp.Or(order[x.provider]-order[y.provider], strings.Compare(x.account, y.account), strings.Compare(x.cluster, y.cluster))
	})
	q := strings.ToLower(strings.TrimSpace(query))
	var out []contextRow
	for _, r := range rows {
		if len(accounts) > 1 {
			r.label = orDefault(r.provider, "Other")
			if r.provider != "" && r.account != "" {
				r.label += " · " + r.account
			}
		}
		text := strings.Join([]string{r.Name, r.OriginalName, r.region, cond(several, r.Source, ""), r.label}, "\n")
		if q == "" || strings.Contains(strings.ToLower(text), q) {
			out = append(out, r)
		}
	}
	return out
}

func popupPanel(panel ui.Element, p *palette, width float32, label string) ui.Element {
	return panel.Column().Width(width).MarginTop(4).Radius(8).Clip().Background(p.Raised).Border(1, p.BorderLight).
		Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.25)).Label(label)
}

func (a *App) contextPopup(c *ui.Context, p *palette, anchor ui.Element, at string) {
	m := &a.ctxMenu
	if anchor.Clicked() {
		if m.open {
			m.open = false
		} else {
			a.showContexts(at)
		}
	}
	if !m.open || m.at != at {
		return
	}
	if a.contextsLocked() {
		m.open = false
		return
	}
	rows := a.contextRows(m.query)
	// The current cluster can be picked only to leave a screen about another.
	selectable := a.sw.refused != nil || a.conn.ErrorType == errSwitchStopped
	choose := func(r contextRow) {
		if r.Name == a.context && !selectable {
			return
		}
		m.open = false
		a.switchContext(r.Name)
	}
	longest := 0
	for _, r := range rows {
		longest = max(longest, len(r.cluster)+len(r.region)+len(r.qualifier))
	}
	ui.PopoverBase(c.Key("contexts:"+at), anchor, &m.open, func(panel ui.Element) {
		popupPanel(panel, p, min(max(float32(longest)*8+90, 280), 420), "Clusters").Children(func() {
			if len(a.contexts) > 1 {
				a.contextSearch(c, p, rows, choose)
			}
			if len(rows) == 0 {
				ui.Text(c, fmt.Sprintf("No clusters match %q", m.query)).FontSize(12).TextColor(p.Text3).Wrap().TextAlign(ui.Center).Padding(24, 12)
				return
			}
			ui.Scroll(c.Key("clusters")).MaxHeight(400).Children(func() {
				for i, r := range rows {
					if i == 0 || rows[i-1].group != r.group {
						if i > 0 {
							ui.Box(c.Key("gap:" + r.group)).Height(1).MarginY(4).Background(p.BorderLight)
						}
						if r.label != "" {
							ui.Row(c.Key("group:"+r.group)).Padding(4, 12).Background(p.Elevated).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
								ui.Text(c, r.label).FontSize(11).FontWeight(600).TextColor(p.Text2).SingleLine()
							})
						}
					}
					if a.contextMenuRow(c.Key("row:"+r.Name), p, r, i, selectable) {
						choose(r)
					}
				}
			})
			if m.query != "" && len(rows) < len(a.contexts) {
				ui.Text(c, fmt.Sprintf("%d of %d clusters", len(rows), len(a.contexts))).FontSize(10).TextColor(p.Text3).Padding(6, 12).
					Background(p.Base).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
			}
		})
	})
	m.seek = false
}

func (a *App) contextSearch(c *ui.Context, p *palette, rows []contextRow, choose func(contextRow)) {
	m := &a.ctxMenu
	ui.Row(c.Key("search")).Padding(8).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Grow(1).Gap(6).Padding(5, 8).Radius(4).AlignItems(ui.Center).Background(p.Surface).Border(1, p.BorderLight).Children(func() {
			ui.Icon(c, lucide.Search()).FontSize(14).TextColor(p.Text3)
			in := ui.TextInputBase(c.Key("query"), &m.query).Label("Search clusters").Placeholder("Search clusters...").PlaceholderColor(p.Text3).
				Grow(1).Basis(0).MinWidth(0).FontSize(12).TextColor(p.Text).Bind(&m.input).
				OnTextKey(func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyDown:
						m.index = min(m.index+1, len(rows)-1)
					case ui.KeyUp:
						m.index = max(m.index-1, 0)
					case ui.KeyEnter:
						if m.index >= 0 && m.index < len(rows) {
							choose(rows[m.index])
						} else if len(rows) > 0 {
							m.index = 0
						}
					default:
						return false
					}
					m.seek = true
					return true
				})
			if m.focus {
				m.focus = false
				m.input.Focus(c)
			}
			if in.Changed() {
				m.index = -1
			}
			if m.query != "" {
				x := ui.ButtonBase(c.Key("clear")).Label("Clear search").KeepFocus().Cursor(ui.CursorPointer)
				x.Children(func() { ui.Icon(c, lucide.X()).FontSize(14).TextColor(p.Text3) })
				if x.Clicked() {
					m.query, m.index = "", -1
				}
			}
		})
	})
}

func (a *App) contextMenuRow(c *ui.Context, p *palette, r contextRow, i int, selectable bool) bool {
	m := &a.ctxMenu
	current := r.Name == a.context
	b := ui.ButtonBase(c).Label(r.Name).Row().Justify(ui.Start).AlignItems(ui.Center).Gap(8).Padding(8, 12)
	fg := p.Text
	if current {
		b.Background(p.Selection)
		fg = p.AccentText
	} else if i == m.index || b.Hovered() {
		b.Background(p.Hover)
	}
	if current && !selectable {
		b.Disabled(true)
	} else {
		b.Cursor(ui.CursorPointer)
	}
	if m.seek && i == m.index {
		b.ScrollIntoView()
	}
	b.Children(func() {
		ui.Box(c).Size(16, 16).Shrink(0).Center().Children(func() {
			if current {
				ui.Icon(c, lucide.Check()).FontSize(14).TextColor(p.AccentText)
			} else {
				ui.Box(c).Size(6, 6).Radius(3).Background(p.Text3.Alpha(0.3))
			}
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				a.providerLogo(c, r.provider, 16)
				ui.Text(c, r.cluster).FontSize(14).FontWeight(500).TextColor(fg).SingleLine().TruncateMiddle().Grow(1).Basis(0).MinWidth(0)
				if r.qualifier != "" {
					ui.Text(c, r.qualifier).FontSize(12).TextColor(p.Text3).SingleLine().MaxWidth(120).Shrink(0)
				}
				if r.region != "" {
					ui.Text(c, r.region).FontSize(10).TextColor(p.Text3).Background(p.Elevated).Radius(4).PaddingX(4).SingleLine().Shrink(0)
				}
			})
			if r.Source != "" && a.severalSources() {
				ui.Row(c.Key("source")).Gap(3).AlignItems(ui.Center).MinWidth(0).Tooltip("From kubeconfig: " + r.Source).Children(func() {
					ui.Icon(c, lucide.FolderOpen()).FontSize(10).TextColor(p.Text3)
					ui.Text(c, r.Source).Font(fontMono).FontSize(10).TextColor(p.Text3).SingleLine().TruncateMiddle().MinWidth(0)
				})
			}
			// OpenShift writes a context per project for one server; only the
			// full name tells them apart.
			if full := orDefault(r.OriginalName, r.Name); full != r.cluster {
				ui.Text(c.Key("full"), full).FontSize(10).TextColor(p.Text3).SingleLine().MinWidth(0)
			}
		})
	})
	return b.Clicked()
}

// switchConfirm asks before a switch that ends live sessions.
func (a *App) switchConfirm(c *ui.Context) {
	s := &a.sw
	if s.confirm == "" {
		return
	}
	p := a.pal()
	open, answered := true, false
	ui.Modal(c.Key("switch-confirm"), &open, func() {
		ui.Column(c).Width(400).Gap(12).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(20).TextColor(p.Warning)
				ui.Text(c, "Active Sessions").FontSize(16).FontWeight(600).TextColor(p.Text)
			})
			ui.Text(c, "Switching contexts will terminate active sessions:").FontSize(14).TextColor(p.Text2).Wrap()
			ui.Column(c).Gap(4).Children(func() {
				count := func(n int, one, many string, dot ui.Color) {
					if n == 0 {
						return
					}
					ui.Row(c.Key(one)).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(dot)
						ui.Text(c, plural(n, one, many)).FontSize(14).TextColor(p.Text)
					})
				}
				count(s.sessions.PortForwards, "port forward", "port forwards", p.Info)
				count(s.sessions.ExecSessions, "terminal session", "terminal sessions", p.Success)
			})
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Switch to:").FontSize(12).TextColor(p.Text3).SingleLine()
				a.clusterName(c, s.confirm, 12, p.Text2)
			})
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
					open = false
				}
				if a.settingsButton(c.Key("switch"), "Switch Anyway", setDanger, false) {
					answered = true
				}
			})
		})
	})
	if answered || !open {
		name := s.confirm
		s.confirm = ""
		if answered {
			a.performSwitch(name)
		}
	}
}

const (
	namespacesHelpURL = "https://radarhq.io/docs/configuration/files#namespaces-missing-from-the-picker"
	collectionNote    = "Radar collects some kinds only in some namespaces."
)

func (a *App) namespacesLocked() bool {
	s := a.ns.scope
	return s == nil || a.ns.pending || s.CacheScoped && !s.NamespaceRescope || a.namespaceFilterOff() != "" || a.connectionScreen() != screenNone
}

func (a *App) openNamespaceMenu() {
	if a.namespacesLocked() {
		return
	}
	draft := map[string]bool{}
	for _, n := range a.ns.picks {
		draft[n] = true
	}
	a.nsMenu = namespaceMenu{open: true, draft: draft, focus: true}
}

func (m *namespaceMenu) picked() []string {
	var out []string
	for n, on := range m.draft {
		if on {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// limitedList is whether the list is only what Radar could find, and the user
// can name more namespaces.
func (a *App) limitedList() bool {
	return !a.ns.scope.Authoritative && !a.ns.scope.ListFailed && !a.configManaged
}

func (a *App) namespaceTip() string {
	s, picks := a.ns.scope, a.ns.picks
	off := a.namespaceFilterOff()
	switch {
	case off != "":
		return off
	case s.CacheScoped:
		watched := orDefault(s.CacheScopeNamespace, pickLabel(picks))
		if s.NamespaceRescope {
			return "Radar is watching only " + watched + " to stay fast on large clusters. Pick another namespace to re-point it (takes a moment; closes open terminals)."
		}
		return "Radar is watching only " + watched + " on this cluster."
	case len(picks) == 0 && a.limitedList():
		return "Radar can’t list namespaces on this cluster."
	case len(picks) == 0 && !s.Authoritative:
		return "Showing the namespaces your account can access."
	case len(picks) == 0:
		return "Currently viewing all namespaces. Click to narrow the view."
	case len(picks) == 1:
		return "View is filtered to namespace " + picks[0] + ". Click to switch or reset."
	}
	return fmt.Sprintf("View is filtered to %d namespaces. Click to adjust or reset.", len(picks))
}

func (a *App) namespaceCell(c *ui.Context, p *palette) {
	m := &a.nsMenu
	b := cellButton(c.Key("namespace"), p, "Switch active namespaces", a.namespacesLocked()).MinWidth(110).MaxWidth(200).Shrink(1)
	if !m.open {
		b.Tooltip(a.namespaceTip())
	}
	b.Children(func() {
		if len(a.ns.picks) == 0 {
			ui.Icon(c, lucide.Globe()).FontSize(14).TextColor(p.Text3).Shrink(0)
		}
		ui.Text(c, cond(a.ns.pending, "Switching…", pickLabel(a.ns.picks))).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0)
		ui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(p.Text2).Shrink(0)
	})
	toggled := b.Clicked()
	if toggled && !m.open {
		a.openNamespaceMenu()
		toggled = false
	}
	if !m.open {
		return
	}
	// A page the filter does not reach must not apply a half-made choice.
	if a.namespacesLocked() {
		m.open = false
		return
	}
	a.namespacePopup(c, p, b)
	if toggled {
		m.open = false
	}
	if !m.open {
		a.setNamespaces(m.picked())
	}
}

const namespaceRowHeight = 32

func (a *App) namespacePopup(c *ui.Context, p *palette, anchor ui.Element) {
	m, s := &a.nsMenu, a.ns.scope
	items := cleanPicks(append(slices.Clone(s.AccessibleNamespaces), a.ns.picks...))
	q := strings.ToLower(strings.TrimSpace(m.search))
	var shown []string
	longest := 0
	for _, n := range items {
		longest = max(longest, len(n)+cond(n == s.KubeconfigNamespace, 12, 0)+cond(slices.Contains(s.DeniedNamespaces, n), 11, 0))
		if strings.Contains(strings.ToLower(n), q) {
			shown = append(shown, n)
		}
	}
	apply := func(picks ...string) {
		m.open = false
		m.draft = map[string]bool{}
		for _, n := range picks {
			m.draft[n] = true
		}
	}
	ui.PopoverBase(c.Key("namespaces"), anchor, &m.open, func(panel ui.Element) {
		popupPanel(panel, p, min(max(float32(longest)*7.5+110, 240), 420), "Namespaces").Children(func() {
			if len(items) > 6 {
				ui.Row(c.Key("search")).Gap(8).Padding(6, 8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
					ui.Icon(c, lucide.Search()).FontSize(14).TextColor(p.Text3)
					ui.TextInputBase(c, &m.search).Label("Filter namespaces").Placeholder("Filter namespaces").PlaceholderColor(p.Text3).
						Grow(1).Basis(0).MinWidth(0).FontSize(14).TextColor(p.Text).Bind(&m.input)
					if m.focus {
						m.focus = false
						m.input.Focus(c)
					}
				})
			}
			if s.CacheScoped {
				ui.Text(c, "Radar is watching one namespace to stay fast on large clusters. Pick another to re-point it — takes a moment and closes open terminals.").
					FontSize(11).TextColor(p.Text2).Wrap().Padding(6, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.Border)
			} else {
				a.namespaceBulk(c, p, shown, q != "", func() { apply() })
			}
			if len(shown) == 0 {
				text := cond(a.limitedList(), "No namespaces yet.", "No namespaces available.")
				ui.Text(c, cond(q != "", "No matches.", text)).FontSize(12).TextColor(p.Text3).Padding(12)
			} else {
				ui.List(c.Key("rows"), &m.list, len(shown), func(i int) {
					if a.namespaceMenuRow(c.Key(shown[i]), p, shown[i]) {
						apply(shown[i])
					}
				}).Height(min(float32(len(shown))*namespaceRowHeight, 320)).MarginY(4)
			}
			ui.Row(c.Key("footer")).Padding(6, 12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				picks := m.picked()
				text := fmt.Sprintf("%d selected", len(picks))
				switch {
				case s.CacheScoped:
					text = cond(len(picks) == 1, strings.Join(picks, ""), "Select a namespace")
				case len(picks) == 0:
					text = "All namespaces"
				}
				ui.Text(c, text).FontSize(11).TextColor(p.Text3).SingleLine().Grow(1).MinWidth(0)
				done := ui.ButtonBase(c.Key("done")).Label("Done").Padding(2, 8).Radius(4).Cursor(ui.CursorPointer)
				done.Background(cond(done.Hovered(), p.Hover, p.Elevated)).Children(func() { ui.Text(c, "Done").FontSize(11).TextColor(p.Text) })
				if done.Clicked() {
					m.open = false
				}
			})
			if a.limitedList() {
				a.namespaceHelp(c, p)
			}
		})
	})
}

func (a *App) namespaceHelp(c *ui.Context, p *palette) {
	ui.Row(c.Key("help")).Gap(4).Padding(8, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Text(c, "Missing a namespace?").FontSize(11).TextColor(p.Text2)
		if a.OpenURL == nil {
			return
		}
		l := ui.ButtonBase(c.Key("how")).Label("How to add namespaces").Cursor(ui.CursorPointer)
		l.Children(func() { ui.Text(c, "How to add namespaces").FontSize(11).TextColor(p.AccentText) })
		if l.Clicked() {
			if err := a.OpenURL(namespacesHelpURL); err != nil {
				log.Printf("[nativeui] Failed to open %s: %v", namespacesHelpURL, err)
			}
		}
	})
}

// namespaceBulk clears the choice, or picks every namespace listed.
func (a *App) namespaceBulk(c *ui.Context, p *palette, shown []string, searching bool, clearAll func()) {
	m := &a.nsMenu
	button := func(key, name, label string, disabled bool) bool {
		b := ui.ButtonBase(c.Key(key)).Label(name).Padding(2, 6).Radius(4).Disabled(disabled)
		if disabled {
			b.Opacity(0.5)
		} else if b.Cursor(ui.CursorPointer).Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() { ui.Text(c, label).FontSize(12).TextColor(p.Text2).SingleLine() })
		return b.Clicked()
	}
	ui.Row(c.Key("bulk")).Padding(6, 8).Justify(ui.SpaceBetween).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		if button("clear", "Clear namespace selection", "Clear all", len(a.ns.picks) == 0 || !a.ns.scope.CanClearNamespace) {
			clearAll()
		}
		all := len(shown) > 0
		for _, n := range shown {
			all = all && m.draft[n]
		}
		label := "Select all"
		if all {
			label = fmt.Sprintf("Clear %d visible", len(shown))
		} else if searching {
			label = fmt.Sprintf("Select %d visible", len(shown))
		}
		if button("all", label, label, len(shown) == 0) {
			for _, n := range shown {
				m.draft[n] = !all
			}
		}
	})
}

// namespaceMenuRow reports whether the row's "Only" was pressed.
func (a *App) namespaceMenuRow(c *ui.Context, p *palette, name string) bool {
	m, s := &a.nsMenu, a.ns.scope
	only := false
	row := ui.Row(c).Height(namespaceRowHeight).Gap(8).PaddingX(12).AlignItems(ui.Center)
	hovered := row.Hovered()
	if hovered {
		row.Background(p.Hover)
	}
	row.Children(func() {
		if s.CacheScoped {
			picked := strings.Join(m.picked(), ",")
			if choice.Radio(c.Key("pick"), &picked, name, name, choice.RadioProps{}).Grow(1).MinWidth(0).Changed() {
				m.draft = map[string]bool{name: true}
			}
		} else {
			on := m.draft[name]
			if choice.Checkbox(c.Key("pick"), &on, name, choice.CheckboxProps{}).Grow(1).MinWidth(0).Changed() {
				m.draft[name] = on
			}
		}
		if slices.Contains(s.DeniedNamespaces, name) {
			webBadge(c, "No access", ToneUnhealthy).FontSize(10).Tooltip("Radar cannot list pods or deployments in this namespace.")
		}
		if name == s.KubeconfigNamespace {
			ui.Text(c, "KUBECONFIG").FontSize(10).TextColor(p.Text3).SingleLine().Shrink(0)
		}
		if s.CacheScoped {
			return
		}
		b := ui.ButtonBase(c.Key("only")).Label("Show only "+name).Padding(2, 6).Radius(4).Shrink(0).Border(1, p.Border).Cursor(ui.CursorPointer)
		b.Background(cond(b.Hovered(), p.Elevated, p.Surface)).Opacity(cond[float32](hovered || b.Focused(), 1, 0))
		b.Children(func() { ui.Text(c, "Only").FontSize(11).TextColor(p.Text2) })
		only = b.Clicked()
	})
	return only
}

// partialCell says that some kinds are kept in only some namespaces.
func (a *App) partialCell(c *ui.Context, p *palette, col *NamespaceCollection) {
	m := &a.nsMenu
	b := cellButton(c.Key("partial"), p, "Partial: where Radar collects some kinds", false).Shrink(0).Expanded(m.partial)
	if !m.partial {
		b.Tooltip(collectionNote)
	}
	b.Children(func() {
		ui.Icon(c, lucide.CircleDashed()).FontSize(14).TextColor(p.Text2)
		ui.Text(c, "Partial").FontSize(13).TextColor(p.Text2).SingleLine()
	})
	if b.Clicked() {
		m.partial = !m.partial
	}
	ui.PopoverBase(c.Key("partial-panel"), b, &m.partial, func(panel ui.Element) {
		popupPanel(panel, p, 288, "Where Radar collects some kinds").Padding(12).Children(func() {
			ui.Text(c, collectionNote).FontSize(12).FontWeight(500).TextColor(p.Text).Wrap().PaddingBottom(8)
			ui.Scroll(c).MaxHeight(360).Children(func() {
				for i, g := range col.Groups {
					a.collectionGroup(c.Key(i), p, g)
				}
			})
			if col.MayBeIncomplete {
				ui.Text(c, "Radar can’t list every namespace here, so it may collect in more than these.").FontSize(12).TextColor(p.Text2).Wrap().PaddingTop(8)
			}
		})
	})
}

func (a *App) collectionGroup(c *ui.Context, p *palette, g NamespaceCollectionGroup) {
	m := &a.nsMenu
	var names []string
	for _, k := range g.Kinds {
		names = append(names, englishPlural(k.Kind))
	}
	kinds, folded := listNames(names, "kind"), len(names) > 3
	if folded {
		kinds = plural(len(names), "kind", "kinds")
	}
	where := listNames(g.Namespaces.Names, "namespace")
	if g.Namespaces.Count == 0 {
		where = "no namespace you can see"
	} else if len(g.Namespaces.Names) == 0 {
		where = plural(g.Namespaces.Count, "namespace", "namespaces")
	}
	key := strings.Join(names, ",")
	sentence := func() {
		ui.Text(c, kinds+" in "+where).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
	}
	ui.Column(c).PaddingY(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		if !folded {
			ui.Row(c).PaddingLeft(16).Children(sentence)
			return
		}
		b := ui.ButtonBase(c.Key("fold")).Label(kinds + " in " + where).Row().Justify(ui.Start).Gap(4).Cursor(ui.CursorPointer).Expanded(m.kinds[key])
		b.Children(func() {
			ui.Icon(c, cond(m.kinds[key], lucide.ChevronDown(), lucide.ChevronRight())).FontSize(12).TextColor(p.Text3).MarginTop(2)
			sentence()
		})
		if b.Clicked() {
			if m.kinds == nil {
				m.kinds = map[string]bool{}
			}
			m.kinds[key] = !m.kinds[key]
		}
		if m.kinds[key] {
			ui.Text(c, strings.Join(names, ", ")).FontSize(12).TextColor(p.Text2).Wrap().PaddingLeft(16).PaddingTop(4)
		}
	})
}
