package nativeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// dockTerminalTheme is the web UI's terminal, dark in both themes.
var dockTerminalTheme = &terminal.Theme{
	Foreground: ui.RGB(0xE2, 0xE8, 0xF0), Background: ui.RGB(0x0F, 0x17, 0x2A),
	Cursor: ui.RGB(0x60, 0xA5, 0xFA), CursorText: ui.RGB(0x0F, 0x17, 0x2A),
	Selection: ui.RGB(0x3B, 0x82, 0xF6).Alpha(0.5),
	Palette: [16]ui.Color{
		ui.RGB(0x1E, 0x29, 0x3B), ui.RGB(0xF8, 0x71, 0x71), ui.RGB(0x4A, 0xDE, 0x80), ui.RGB(0xFA, 0xCC, 0x15),
		ui.RGB(0x60, 0xA5, 0xFA), ui.RGB(0xC0, 0x84, 0xFC), ui.RGB(0x22, 0xD3, 0xEE), ui.RGB(0xF1, 0xF5, 0xF9),
		ui.RGB(0x47, 0x55, 0x69), ui.RGB(0xFC, 0xA5, 0xA5), ui.RGB(0x86, 0xEF, 0xAC), ui.RGB(0xFD, 0xE0, 0x47),
		ui.RGB(0x93, 0xC5, 0xFD), ui.RGB(0xD8, 0xB4, 0xFE), ui.RGB(0x67, 0xE8, 0xF9), ui.RGB(0xF8, 0xFA, 0xFC),
	},
}

func (a *App) dockShortcuts(c *ui.Context) {
	if len(a.dock.tabs) == 0 {
		return
	}
	if c.Shortcut(ui.Ctrl, ui.KeyBackquote) || c.Shortcut(ui.Cmd, ui.KeyJ) {
		a.toggleDock()
	}
}

// dockBesidePage is whether the open page places the dock itself, beside its
// own sidebar.
func (a *App) dockBesidePage() bool {
	return a.connectionScreen() == screenNone && !a.firstSync() && a.page == pageTraffic && a.traffic != nil && trafficAvailable(a.traffic.sources)
}

// dockPane is the web UI's BottomDock.
func (a *App) dockPane(c *ui.Context) {
	d := &a.dock
	if len(d.tabs) == 0 {
		return
	}
	p := a.pal()
	_, window := c.Size()
	height := min(max(d.height, dockMinHeight), window*dockMaxRatio)
	target := height
	switch {
	case !d.expanded:
		target = dockCollapsedHeight
	case d.maximized:
		target = window - headerRows
	}
	box := ui.Column(c.Key("dock")).Shrink(0).Clip().Background(p.Base).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Label("Dock")
	// The edge being dragged stays under the pointer.
	if d.resizing {
		box.Jump("height", target)
	}
	box.Height(box.Animate("height", target, 150*time.Millisecond))
	t := d.tab(d.active)
	box.Children(func() {
		a.dockHeader(c, p, t)
		if d.expanded && t != nil {
			ui.Column(c.Key(t.id)).Grow(1).Basis(0).MinHeight(0).Children(func() { a.dockContent(c, t) })
		}
		if d.expanded && !d.maximized {
			grip := ui.Box(c.Key("dock-resize")).Absolute().Left(0).Top(0).Right(0).Height(5).Cursor(ui.CursorResizeNS).Label("Resize dock")
			if grip.Hovered() || d.resizing {
				grip.Background(p.Accent.Alpha(0.5))
			}
			_, dy, held := grip.Dragged()
			switch {
			case held && !d.resizing:
				d.dragTo = height
				fallthrough
			case held:
				// What the pointer goes past a limit is kept, so that coming
				// back moves the edge only once the pointer is over it again.
				d.dragTo -= dy
				if dy != 0 {
					d.height = min(max(d.dragTo, dockMinHeight), window*dockMaxRatio)
				}
			}
			d.resizing = held
		}
	})
	// A shell keeps its Escape: an editor in it needs the key.
	if d.maximized && !d.shellFocused(c) && (t == nil || t.shell == nil || !t.shell.searchInput.Focused(c)) && c.Shortcut(0, ui.KeyEscape) {
		d.maximized = false
	}
	a.pasteDialog(c)
}

func (t *dockTab) icon() *ui.SVG {
	switch t.kind {
	case dockWorkloadLogs:
		return lucide.Layers()
	case dockFlows:
		return lucide.Activity()
	case dockLogs:
		return lucide.FileText()
	}
	return lucide.Terminal()
}

func (a *App) dockHeader(c *ui.Context, p *palette, active *dockTab) {
	d := &a.dock
	closing := 0
	ui.Row(c.Key("dock-header")).Shrink(0).Height(dockCollapsedHeight).PaddingX(8).Gap(8).AlignItems(ui.Center).
		Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.ScrollHorizontal(c.Key("dock-tabs")).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				for _, t := range d.tabs {
					current := t.id == d.active
					b := ui.ButtonBase(c.Key(t.id)).Label(t.title).Row().Gap(6).Padding(4, 8).Radius(4).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
					fg := cond(current || b.Hovered(), p.Text, p.Text3)
					switch {
					case current:
						b.Background(p.Elevated)
					case b.Hovered():
						b.Background(p.Elevated.Alpha(0.5))
					}
					shut := false
					b.Children(func() {
						ui.Icon(c, t.icon()).FontSize(14).TextColor(fg)
						ui.Text(c, t.title).FontSize(12).TextColor(fg).SingleLine().MaxWidth(120).Tooltip(orDefault(t.tooltip, t.title))
						x := ui.ButtonBase(c.Key("close")).Label("Close " + t.title).Row().Padding(2).Radius(4).Cursor(ui.CursorPointer)
						if x.Hovered() {
							x.Background(p.Hover)
						}
						x.Opacity(cond[float32](b.Hovered() || x.Hovered() || x.Focused(), 1, 0))
						x.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(fg) })
						shut = x.Clicked()
					})
					switch {
					case shut:
						closing = t.id
					case b.Clicked():
						d.active, d.expanded = t.id, true
					}
				}
			})
		})
		if active != nil && active.kind == dockFlows && d.expanded && a.traffic != nil {
			ui.Box(c.Key("flow-search")).Width(192).Shrink(0).Children(func() {
				field.SearchBar(c, &a.traffic.flowQuery, field.SearchBarProps{Placeholder: "Filter flows...", Size: theme.Small})
			})
		}
		ui.Row(c.Key("dock-buttons")).Gap(4).Shrink(0).AlignItems(ui.Center).Children(func() {
			if len(d.tabs) > 1 && a.dockButton(c.Key("all"), lucide.Trash2(), "Close all", 14) {
				a.closeAllDockTabs()
				return
			}
			if d.expanded {
				icon, label := lucide.Maximize2(), "Maximize"
				if d.maximized {
					icon, label = lucide.Minimize2(), "Restore (Esc)"
				}
				if a.dockButton(c.Key("max"), icon, label, 14) {
					d.maximized = !d.maximized
				}
			}
			icon, label := lucide.ChevronUp(), "Expand"
			if d.expanded {
				icon, label = lucide.ChevronDown(), "Collapse"
			}
			if a.dockButton(c.Key("toggle"), icon, label, 16) {
				a.toggleDock()
			}
		})
	})
	if closing != 0 {
		a.closeDockTab(closing)
	}
}

func (a *App) dockButton(c *ui.Context, icon *ui.SVG, label string, size float32) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Padding(4).Radius(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(label)
	if b.Hovered() {
		b.Background(p.Elevated)
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(size).TextColor(cond(b.Hovered(), p.Text, p.Text3)) })
	return b.Clicked()
}

func (a *App) dockContent(c *ui.Context, t *dockTab) {
	switch t.kind {
	case dockLogs, dockWorkloadLogs:
		ui.Column(c).Fill().PaddingTop(4).Children(func() { a.logsTab(c, theme.TokensOf(c), t.logs) })
	case dockFlows:
		a.trafficFlowTab(c)
	case dockNode:
		a.nodeShell(c, t)
	default:
		a.shellPane(c, t)
	}
}

func (a *App) nodeShell(c *ui.Context, t *dockTab) {
	p := a.pal()
	if t.nvidia && !t.ended && t.debugErr == nil {
		a.gpuHints(c, p, t)
	}
	centered := func(body func()) {
		ui.Column(c).Grow(1).Basis(0).Center().Gap(10).Padding(16).Children(body)
	}
	switch {
	case t.ended && t.shell == nil:
		centered(func() {
			ui.Text(c, terminalEndedNotice).FontSize(12).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MaxWidth(480)
			if a.secondaryButton(c.Key("close-ended"), "Close") {
				a.closeDockTab(t.id)
			}
		})
	case t.creating:
		centered(func() {
			feedback.Spin(c, feedback.SpinProps{}, nil)
			ui.Text(c, "Creating debug pod on "+t.node+"...").FontSize(14).TextColor(p.Text2)
			ui.Text(c, "This may take a moment while the pod starts").FontSize(12).TextColor(p.Text3)
		})
	case t.debugErr != nil:
		centered(func() {
			ui.Icon(c, lucide.CircleAlert()).FontSize(24).TextColor(p.Error)
			ui.Text(c, "Failed to create debug shell").FontSize(14).TextColor(p.Error)
			ui.Text(c, t.debugErr.Error()).FontSize(12).TextColor(p.Text3).Wrap().TextAlign(ui.Center).MaxWidth(448).Selectable()
			if a.brandButton(c.Key("retry"), "Retry") {
				a.createDebugPod(t)
			}
		})
	default:
		a.shellPane(c, t)
	}
}

var gpuCommands = []struct{ label, command string }{
	{"Driver installed on the node", "chroot /host nvidia-smi"},
	{"NVIDIA GPU Operator driver", "chroot /host/run/nvidia/driver nvidia-smi"},
	{"GKE-installed driver", "chroot /host /home/kubernetes/bin/nvidia/bin/nvidia-smi"},
}

func (a *App) gpuHints(c *ui.Context, p *palette, t *dockTab) {
	ui.Column(c.Key("gpu-hints")).Shrink(0).Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		b := ui.ButtonBase(c).Label("NVIDIA GPU debug commands").Row().Justify(ui.Start).Gap(6).Padding(6, 12).AlignItems(ui.Center).Cursor(ui.CursorPointer).Expanded(t.hintsOpen)
		fg := cond(b.Hovered(), p.Text, p.Text2)
		b.Children(func() {
			ui.Icon(c, cond(t.hintsOpen, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(fg)
			ui.Text(c, "NVIDIA GPU debug commands").FontSize(12).FontWeight(500).TextColor(fg)
		})
		if b.Clicked() {
			t.hintsOpen = !t.hintsOpen
		}
		if !t.hintsOpen {
			return
		}
		ui.Scroll(c).MaxHeight(150).Children(func() {
			ui.Column(c).Padding(0, 12, 8, 12).Gap(8).Children(func() {
				ui.Text(c, "Use the location that matches how the driver was installed.").FontSize(12).TextColor(p.Text3)
				for i, g := range gpuCommands {
					ui.Column(c.Key(i)).Gap(4).Children(func() {
						ui.Text(c, g.label).FontSize(12).TextColor(p.Text2)
						ui.Row(c).Gap(8).Wrap().Children(func() {
							a.copyCommand(c.Key("smi"), p, g.command)
							a.copyCommand(c.Key("pmon"), p, g.command+" pmon -c 5")
						})
					})
				}
				ui.Column(c.Key("xid")).Gap(4).Children(func() {
					ui.Text(c, "GPU errors (Xid) in the kernel log").FontSize(12).TextColor(p.Text2)
					ui.Row(c).Children(func() { a.copyCommand(c, p, "dmesg | grep -i xid") })
				})
			})
		})
	})
}

func (a *App) copyCommand(c *ui.Context, p *palette, command string) {
	ui.Row(c).Gap(8).Padding(2, 4, 2, 8).Radius(4).AlignItems(ui.Center).Background(p.Elevated).Border(1, p.BorderLight).Children(func() {
		ui.Text(c, command).Font(fontMono).FontSize(12).TextColor(p.Text).SingleLine().Selectable()
		action.CopyButton(c, command, action.CopyButtonProps{Size: theme.Small})
	})
}

// shellPane is a terminal under its small toolbar.
func (a *App) shellPane(c *ui.Context, t *dockTab) {
	s := t.shell
	if s == nil {
		return
	}
	p := a.pal()
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		a.shellToolbar(c, p, t, s)
		ui.Column(c.Key("shell-body")).Grow(1).Basis(0).MinHeight(0).Background(dockTerminalTheme.Background).Children(func() {
			switch {
			case s.err != "" && !t.ended:
				a.shellError(c, p, t, s)
			case s.term != nil:
				// Under the modal question the keys belong to it.
				ui.Box(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
					terminal.View(c.Key(fmt.Sprint("shell-", s.gen)), s.term).Fill().AutoFocus().Bind(&s.input)
				})
				if s.focusInput {
					s.focusInput = false
					s.input.Focus(c)
				}
				a.shellSearch(c, p, s)
			}
		})
		if t.ended {
			ui.Row(c.Key("ended")).Shrink(0).MinHeight(40).Gap(12).Padding(6, 12).AlignItems(ui.Center).Background(p.Surface).
				BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				note := terminalEndedNotice + " Open the Pod again to start a new terminal."
				if t.kind == dockNode {
					note = terminalEndedNotice + " Open the Node again to start a new debug shell."
				}
				ui.Text(c, note).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0)
				if a.secondaryButton(c.Key("close-ended"), "Close") {
					a.closeDockTab(t.id)
				}
			})
		}
	})
}

// toolLink is a small text button of the terminal's toolbar.
func (a *App) toolLink(c *ui.Context, icon *ui.SVG, label, tip string, disabled bool) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Gap(4).Padding(2, 8).Radius(4).AlignItems(ui.Center).Shrink(0).Disabled(disabled).Tooltip(tip)
	fg := p.Text3
	switch {
	case disabled:
		b.Opacity(0.5)
	case b.Hovered():
		b.Background(p.Elevated)
		fg = p.Text
	}
	if !disabled {
		b.Cursor(ui.CursorPointer)
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(12).TextColor(fg)
		ui.Text(c, label).FontSize(12).TextColor(fg).SingleLine()
	})
	return b.Clicked()
}

func (a *App) shellToolbar(c *ui.Context, p *palette, t *dockTab, s *shellSession) {
	dot, state := p.Success, "Connected"
	switch {
	case t.ended:
		dot, state = p.Text3, "Ended"
	case s.connecting:
		dot, state = p.Warning, "Connecting..."
	case s.closed || s.err != "":
		dot, state = p.Error, "Disconnected"
	}
	ui.Row(c.Key("shell-toolbar")).Shrink(0).Height(32).PaddingX(8).Gap(8).AlignItems(ui.Center).
		Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(dot).Label(state).Tooltip(state)
		if t.kind == dockLocal {
			ui.Text(c, "Local Terminal").FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
			a.localShellNotes(c, p, t)
		} else {
			ui.Text(c, t.pod).FontSize(12).TextColor(p.Text3).SingleLine().TruncateMiddle()
			a.shellContainerPicker(c, p, t)
		}
		noShell := s.errType == "shell_not_found"
		if !t.ended && !s.connecting && s.closed && s.errType != "pod_replaced" {
			if a.toolLink(c.Key("reconnect"), lucide.RefreshCw(), cond(noShell, "Retry terminal", "Reconnect"), "", t.kind == dockLocal && !a.localShellAllowed(t)) {
				a.startShell(t)
			}
		}
		ui.Box(c).Grow(1)
		if s.err != "" || s.term == nil {
			return
		}
		if a.toolLink(c.Key("search"), lucide.Search(), "Search", "Search output ("+searchKeys()+")", false) {
			s.openSearch()
		}
		chosen := overlay.DropdownMenu(c.Key("options"), &a.dock.optionsOpen, overlay.DropdownMenuProps{Items: []overlay.MenuItem{
			{Key: "copy", Label: "Copy on select", Icon: cond(a.dock.copyOnSelect, lucide.Check(), lucide.Minus())},
		}}, func(b ui.Element) {
			b.Label("Terminal options").Padding(4).Radius(4).Cursor(ui.CursorPointer).Tooltip("Terminal options")
			if b.Hovered() {
				b.Background(p.Elevated)
			}
			b.Children(func() { ui.Icon(c, lucide.EllipsisVertical()).FontSize(14).TextColor(p.Text3) })
		})
		if chosen == "copy" {
			a.setCopyOnSelect(!a.dock.copyOnSelect)
		}
		ui.Text(c, pasteHint()).FontSize(11).TextColor(p.Text3.Alpha(0.7)).SingleLine().MinWidth(0)
	})
}

func searchKeys() string {
	if ui.Cmd != ui.Ctrl {
		return ui.ShortcutText(ui.Cmd, ui.KeyF)
	}
	return ui.ShortcutText(ui.Ctrl|ui.Shift, ui.KeyF)
}

func pasteHint() string {
	if ui.Cmd != ui.Ctrl {
		return "⌘C to copy, ⌘V to paste"
	}
	return "Ctrl+Shift+C to copy, Ctrl+Shift+V to paste"
}

func (a *App) shellContainerPicker(c *ui.Context, p *palette, t *dockTab) {
	others := false
	opts := []field.SelectOption{}
	for _, n := range t.containers {
		others = others || n != t.container
		opts = append(opts, field.SelectOption{Value: n, Label: n})
	}
	if t.ended || !others {
		return
	}
	chosen := t.container
	ui.Text(c, "Container").FontSize(12).TextColor(p.Text2).Shrink(0)
	ui.Box(c.Key("shell-container")).Width(170).Children(func() {
		if field.Select(c, &chosen, field.SelectProps{Options: opts, Size: theme.Small}).Changed() {
			a.setShellContainer(t, chosen)
		}
	})
}

func (a *App) localShellNotes(c *ui.Context, p *palette, t *dockTab) {
	note := func(label, context, tip string) {
		ui.Row(c.Key("for")).Gap(4).AlignItems(ui.Center).MinWidth(0).Tooltip(tip).Children(func() {
			ui.Text(c, label).FontSize(12).TextColor(p.Text2).Shrink(0)
			ui.Text(c, parseContextName(context).cluster).FontSize(12).TextColor(p.Text2).SingleLine()
		})
	}
	unconfirmed := t.reported && !t.confirmed
	switch {
	case t.confirmed:
		note("Opened for:", t.context, "Radar supplied a temporary kubeconfig for "+t.context+". Shell settings and commands can override it.")
	case !t.reported && t.wanted != "":
		note("Requested:", t.wanted, "A new shell has been requested for "+t.wanted+".")
	default:
		tip := "The server has not reported this terminal's kubeconfig."
		if t.reported {
			tip = "Radar could not create a temporary kubeconfig. This shell uses the original or inherited kubeconfig."
		}
		ui.Text(c, "Context not confirmed").FontSize(12).TextColor(p.Warning).SingleLine().Tooltip(tip)
	}
	if a.context == "" || a.localShellAllowed(t) {
		return
	}
	tip := fmt.Sprintf("Radar is showing %s. This terminal is for %s. Switch back to reconnect, or open a new terminal.", a.context, orDefault(t.wanted, "no active context"))
	ui.Row(c.Key("differs")).Gap(4).AlignItems(ui.Center).Shrink(0).Tooltip(tip).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(12).TextColor(p.Warning)
		ui.Text(c, cond(unconfirmed, "Requested context differs", "Different context")).FontSize(12).TextColor(p.Warning).SingleLine()
	})
	if a.brandButton(c.Key("new-shell"), "New terminal") {
		a.openLocalTerminal()
	}
}

func (a *App) shellError(c *ui.Context, p *palette, t *dockTab, s *shellSession) {
	line := func(text string, size float32, color ui.Color) {
		ui.Text(c, text).FontSize(size).TextColor(color).Wrap().TextAlign(ui.Center).MaxWidth(448).Selectable()
	}
	details := func() {
		if t.kind == dockTerminal && a.secondaryButton(c.Key("open-pod"), "Open current Pod details") {
			a.followRef(Ref{Kind: "Pod", Namespace: t.namespace, Name: t.pod})
		}
	}
	ui.Scroll(c).Fill().Background(p.Base).Children(func() {
		ui.Column(c).FillWidth().Padding(24, 16).Gap(10).AlignItems(ui.Center).Children(func() {
			switch s.errType {
			case "pod_replaced":
				line("The original Pod was replaced", 14, p.Text)
				line("This terminal belongs to the previous Pod. Review the current Pod before opening a new terminal.", 12, p.Text2)
				details()
			case "shell_not_found":
				line("Couldn't start a shell in container "+t.container, 14, p.Warning)
				line(cond(s.executable != "", "This image may not include "+s.executable+".", "This image may not include a shell."), 12, p.Text3)
				if t.kind == dockTerminal && !t.ended && a.brandButton(c.Key("debug-container"), "Start a debug container") {
					a.debugFromShell(t)
				}
			default:
				line("Failed to connect", 14, p.Error)
				line(s.err, 12, p.Text2)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					details()
					if (t.kind != dockLocal || a.localShellAllowed(t)) && a.brandButton(c.Key("retry"), "Retry") {
						a.startShell(t)
					}
				})
			}
		})
	})
}

// shellSearch is the find bar over the terminal's corner. It floats: taking a
// row would resize the shell and reflow its screen.
func (a *App) shellSearch(c *ui.Context, p *palette, s *shellSession) {
	if !s.searching {
		return
	}
	st := s.term.SearchStatus()
	ui.Row(c.Key("shell-search")).Absolute().Top(4).Right(12).Width(400).Gap(6).Padding(4, 8).Radius(6).AlignItems(ui.Center).
		Background(p.Raised).Border(1, p.Border).Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.25)).ZIndex(5).Children(func() {
		ui.Icon(c, lucide.Search()).FontSize(14).TextColor(p.Text3)
		before := s.query
		in := ui.TextInputBase(c.Key("query"), &s.query).Grow(1).Basis(0).MinWidth(0).FontSize(13).TextColor(p.Text).
			Placeholder("Search output").Label("Search terminal output").Bind(&s.searchInput)
		in.OnTextKey(func(k ui.TextKey) bool {
			switch {
			case k.Key == ui.KeyEscape:
				s.closeSearch()
			case k.Key == ui.KeyEnter && k.Mods == ui.Shift:
				s.term.SearchPrevious()
			case k.Key == ui.KeyEnter:
				s.term.SearchNext()
			default:
				return false
			}
			return true
		})
		if s.focusSearch {
			s.focusSearch = false
			s.searchInput.Focus(c)
			s.searchInput.SelectAll(c)
		}
		if s.query != before {
			s.term.Search(s.query)
			st = s.term.SearchStatus()
		}
		if s.query != "" {
			count := "0 results"
			if st.Total > 0 {
				count = fmt.Sprintf("%d / %d", st.Selected, st.Total)
			}
			ui.Text(c, count).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
		}
		if a.dockButton(c.Key("older"), lucide.ChevronUp(), "Older match (Enter)", 14) {
			s.term.SearchNext()
		}
		if a.dockButton(c.Key("newer"), lucide.ChevronDown(), "Newer match (Shift+Enter)", 14) {
			s.term.SearchPrevious()
		}
		if a.dockButton(c.Key("close"), lucide.X(), "Close search", 14) {
			s.closeSearch()
		}
	})
}

func (a *App) pasteDialog(c *ui.Context) {
	q := a.dock.paste
	if q == nil {
		return
	}
	p := a.pal()
	open := true
	answered := false
	ui.Modal(c.Key("paste-confirm"), &open, func() {
		ui.Column(c).Width(480).Gap(12).Children(func() {
			ui.Text(c, "Paste multiple lines?").FontSize(16).FontWeight(600).TextColor(p.Text)
			setText(c, p, fmt.Sprintf("This pastes %d lines into the shell — they run immediately.", q.lines))
			ui.Scroll(c).MaxHeight(200).Radius(6).Background(p.Elevated).Children(func() {
				ui.Text(c, q.text).Font(fontMono).FontSize(12).TextColor(p.Text2).Padding(8).Wrap()
			})
			choice.Checkbox(c.Key("quiet"), &q.quiet, "Don't ask again this session", choice.CheckboxProps{})
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
					open = false
				}
				if a.settingsButton(c.Key("paste"), "Paste", setBrand, false) {
					answered = true
				}
			})
		})
	})
	if answered || !open {
		a.answerPaste(answered)
	}
}

// dockActions are the header's ways into the dock for an object.
func (a *App) dockActions(c *ui.Context, d *detailState) {
	if !d.loaded || d.err != nil {
		return
	}
	obj := d.read.Resource
	kind := d.item.Kind
	_, workload := logWorkloadKinds[kind]
	canExec := a.execAllowed(d.namespace)
	pod := kind == "Pod"
	shell := pod && canExec && podRunning(obj)
	node := kind == "Node" && d.item.Group == "" && canExec
	service := kind == "Service" && d.item.Group == ""
	if !pod && !workload && !node && !service {
		return
	}
	ui.Row(c.Key("dock-actions")).Shrink(0).Padding(0, 16, 8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		if shell && a.dockAction(c.Key("terminal"), lucide.Terminal(), "Terminal", true) {
			a.openPodTerminal(obj, "")
		}
		if node && a.dockAction(c.Key("debug"), lucide.Terminal(), "Debug Shell", false) {
			a.openNodeShell(obj)
		}
		if workload && a.dockAction(c.Key("logs"), lucide.FileText(), "Logs", false) {
			a.openWorkloadLogs(kind, d.namespace, d.name)
		}
		if pod {
			a.podLogsAction(c, obj)
		}
		if service || (pod && podRunning(obj)) {
			a.forwardAction(c.Key("forward"), d)
		}
		if shell && a.dockAction(c.Key("files"), lucide.FolderOpen(), "Files", false) {
			a.openFiles(obj)
		}
		if shell && debuggable(obj) && a.dockAction(c.Key("debug-pod"), lucide.Bug(), "Debug", false) {
			a.openPodDebug(obj, "")
		}
	})
}

func (a *App) podLogsAction(c *ui.Context, pod map[string]any) {
	names := logContainers(pod)
	if len(names) == 0 {
		return
	}
	if len(names) == 1 {
		if a.dockAction(c.Key("logs"), lucide.FileText(), "Logs", false) {
			a.openPodLogs(pod, "")
		}
		return
	}
	init := containerNames(pod, "initContainers")
	items := make([]overlay.MenuItem, 0, len(names))
	for _, n := range names {
		it := overlay.MenuItem{Key: n, Label: n, Icon: lucide.FileText()}
		for _, i := range init {
			if i == n {
				it.Extra = "init"
			}
		}
		items = append(items, it)
	}
	if chosen := overlay.DropdownMenu(c.Key("logs"), &a.dock.logsMenuOpen, overlay.DropdownMenuProps{Items: items}, func(b ui.Element) {
		a.styleDockAction(c, b, lucide.FileText(), "Logs", false, true)
	}); chosen != "" {
		a.openPodLogs(pod, chosen)
	}
}

func (a *App) dockAction(c *ui.Context, icon *ui.SVG, label string, brand bool) bool {
	b := ui.ButtonBase(c)
	a.styleDockAction(c, b, icon, label, brand, false)
	return b.Clicked()
}

func (a *App) styleDockAction(c *ui.Context, b ui.Element, icon *ui.SVG, label string, brand, menu bool) {
	p := a.pal()
	b.Label(cond(label == "Logs", "Open logs", label)).Row().Gap(6).Padding(6, 12).Radius(8).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
	fg := rsWhite
	if brand {
		b.Background(cond(b.Hovered(), p.AccentLight, p.Accent))
	} else {
		fg = p.AccentText
		b.Background(cond(b.Hovered(), p.SelectionStrong, p.AccentMuted))
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(fg)
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
		if menu {
			ui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(fg)
		}
	})
}
