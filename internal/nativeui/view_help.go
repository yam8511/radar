package nativeui

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

// The list of keyboard shortcuts, the web UI's ShortcutHelpOverlay, with the
// keys this window has.

type shortcutEntry struct {
	text string
	keys []string // ways to press it; "+" joins keys held together, " " ones pressed in turn
}

type shortcutGroup struct {
	title   string
	entries []shortcutEntry
}

func (a *App) shortcutGroups() []shortcutGroup {
	nav := shortcutGroup{title: "Navigation"}
	for _, v := range viewCommands {
		if v.keys != "" {
			nav.entries = append(nav.entries, shortcutEntry{"Go to " + railItemFor(v.view).label, []string{v.keys}})
		}
	}
	nav.entries = append(nav.entries,
		shortcutEntry{"Switch namespace", []string{"n"}},
		shortcutEntry{"Switch context", []string{"c"}},
	)
	out := []shortcutGroup{nav, {"General", []shortcutEntry{
		{"Search resources & commands", []string{"Cmd+K"}},
		{"Toggle dark/light theme", []string{"t"}},
		{"Open settings", []string{"g s"}},
		{"Open diagnostics", []string{"Cmd+Shift+D"}},
	}}}
	if a.page == "" {
		out = append(out, shortcutGroup{"Resource list", []shortcutEntry{
			{"Search", []string{"/"}},
			{"Next / previous row", []string{"j", "k", "↓", "↑"}},
			{"First row", []string{"g g"}},
			{"Last row", []string{"Shift+G"}},
			{"YAML of the open resource", []string{"y"}},
			{"Detail of the open resource", []string{"e"}},
			{"Logs of the open resource", []string{"l"}},
			{"Sort by name, age or status", []string{"Shift+N", "Shift+A", "Shift+S"}},
			{"Selection checkboxes", []string{"b"}},
			{"Previous / next kind", []string{"[", "]"}},
		}})
	}
	if a.page == pageHelm && a.helm != nil && a.helm.open == nil && !a.helm.charts {
		out = append(out, shortcutGroup{"Helm", []shortcutEntry{{"Search releases", []string{"/"}}}})
	}
	if a.page == pageTopology {
		out = append(out, shortcutGroup{"Topology", []shortcutEntry{
			{"Search topology", []string{"/"}},
			{"Fit view", []string{"f", "0"}},
			{"Zoom in", []string{"+"}},
			{"Zoom out", []string{"-"}},
		}})
	}
	if len(a.dock.tabs) > 0 {
		out = append(out, shortcutGroup{"Dock", []shortcutEntry{{"Toggle dock", []string{"Ctrl+`", "Cmd+J"}}}})
	}
	return out
}

func (a *App) helpView(c *ui.Context) {
	if !a.helpOpen {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("help"), p, "Keyboard shortcuts", 672, func(panel ui.Element, close func()) {
		if panel.OverlayShortcut(ui.Shift, ui.KeySlash) {
			close()
		}
		ui.Row(c.Key("head")).Padding(14, 20).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Keyboard Shortcuts").FontSize(16).FontWeight(600).TextColor(p.Text).Grow(1)
			if dialogClose(c) {
				close()
			}
		})
		groups := a.shortcutGroups()
		ui.Scroll(c.Key("keys")).Shrink(1).MinHeight(0).Children(func() {
			ui.Row(c).Padding(16, 20).Gap(32).AlignItems(ui.Start).Children(func() {
				for i, side := range [][]shortcutGroup{groups[:1], groups[1:]} {
					ui.Column(c.Key(i)).Grow(1).Basis(0).MinWidth(0).Gap(16).Children(func() {
						for _, g := range side {
							shortcutBlock(c.Key(g.title), p, g)
						}
					})
				}
			})
		})
		ui.Row(c.Key("foot")).Padding(10, 20).Gap(4).AlignItems(ui.Center).Shrink(0).Background(p.Surface.Alpha(0.5)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			say := func(s string) { ui.Text(c, s).FontSize(12).TextColor(p.Text3) }
			say("Press")
			kbd(c, p, "?")
			say("to toggle this overlay")
			ui.Box(c).Grow(1)
			say("Press")
			kbd(c, p, "Esc")
			say("to close")
		})
	})
	if !open {
		a.helpOpen = false
	}
}

func shortcutBlock(c *ui.Context, p *palette, g shortcutGroup) {
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, strings.ToUpper(g.title)).FontSize(12).FontWeight(600).LetterSpacing(0.5).TextColor(p.Text3).PaddingBottom(4)
		for _, e := range g.entries {
			ui.Row(c.Key(e.text)).Gap(6).PaddingY(2).AlignItems(ui.Center).Children(func() {
				ui.Text(c, e.text).FontSize(14).TextColor(p.Text2).Grow(1).Basis(0).MinWidth(0)
				for i, keys := range e.keys {
					if i > 0 {
						ui.Text(c, "/").FontSize(10).TextColor(p.Text3)
					}
					for j, k := range strings.FieldsFunc(keys, func(r rune) bool { return r == '+' || r == ' ' }) {
						if j > 0 && strings.Contains(keys, "+") {
							ui.Text(c, "+").FontSize(10).TextColor(p.Text3)
						}
						kbd(c, p, keyLabel(k))
					}
				}
			})
		}
	})
}

func keyLabel(k string) string {
	mac := runtime.GOOS == "darwin"
	switch k {
	case "Cmd":
		return cond(mac, "⌘", "Ctrl")
	case "Shift":
		return cond(mac, "⇧", "Shift")
	}
	return k
}

func kbd(c *ui.Context, p *palette, key string) {
	ui.Row(c).MinWidth(24).Height(24).PaddingX(6).Radius(4).Shrink(0).Center().Background(p.Elevated).Border(1, p.BorderLight).Children(func() {
		ui.Text(c, key).Font(fontMono).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
	})
}
