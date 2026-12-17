package nativeui

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// forwardsButton counts the running forwards in the top bar and opens their
// panel; with none there is nothing to show.
func (a *App) forwardsButton(c *ui.Context) {
	active, failed := a.activeForwards()
	if len(active) == 0 {
		return
	}
	p := a.pal()
	f := &a.fwd
	tip := plural(len(active), "active port forward", "active port forwards")
	if failed > 0 {
		tip = fmt.Sprintf("%s — %d failed", plural(len(active), "port forward", "port forwards"), failed)
	}
	b := ui.ButtonBase(c.Key("forwards")).Label(tip).Row().Gap(6).Height(28).PaddingX(8).Radius(6).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
	if !f.open {
		b.Tooltip(tip)
	}
	if f.open || b.Hovered() {
		b.Background(p.Elevated)
	}
	b.Children(func() {
		ui.Icon(c, lucide.Plug()).FontSize(18).TextColor(cond(failed > 0, p.Error, p.Success))
		ui.Text(c, strconv.Itoa(len(active))).Font(fontMono).FontSize(12).TextColor(p.Text2)
		if failed > 0 && !f.open {
			webBadge(c, strconv.Itoa(failed), ToneUnhealthy)
		}
	})
	if b.Clicked() {
		a.showForwards(!f.open)
	}
	if !f.open {
		return
	}
	hovered := false
	open := true
	ui.PopoverBase(c.Key("forwards-panel"), b, &open, func(panel ui.Element) {
		popupPanel(panel, p, 416, "Port forwards").MarginTop(8).Radius(12).Border(2, p.Accent.Alpha(0.4))
		hovered = panel.Hovered()
		panel.Children(func() { a.forwardsList(c, p, active, failed) })
	})
	// A press elsewhere closes it, as the plug does.
	if !open && f.open {
		a.showForwards(false)
	}
	a.autoHideForwards(c, hovered)
}

func (a *App) forwardsList(c *ui.Context, p *palette, active []PortForward, failed int) {
	tint := cond(failed > 0, p.Error, p.Success)
	ui.Row(c.Key("head")).Padding(8, 12).Gap(8).AlignItems(ui.Center).Background(tint.Alpha(0.1)).
		BorderWidth(0, 0, 1, 0).BorderColor(tint.Alpha(0.2)).Children(func() {
		ui.Icon(c, lucide.Plug()).FontSize(16).TextColor(p.AccentText)
		ui.Text(c, "Port Forwards").FontSize(14).FontWeight(500).TextColor(p.Text)
		webBadge(c, strconv.Itoa(len(active)), ToneNeutral)
		if failed > 0 {
			webBadge(c, fmt.Sprintf("%d failed", failed), ToneUnhealthy)
		}
		ui.Box(c).Grow(1)
		if forwardAction(c.Key("minimize"), p, lucide.ChevronUp(), "Minimize port forwards", false, p.Text3) {
			a.showForwards(false)
		}
	})
	if a.fwd.err != nil {
		ui.Text(c.Key("err"), "Failed to load port forwards: "+a.fwd.err.Error()).FontSize(12).TextColor(p.Error).Wrap().Selectable().
			Padding(12).Background(p.Error.Alpha(0.1))
	}
	ui.Scroll(c.Key("list")).MaxHeight(448).Children(func() {
		for i, f := range active {
			row := ui.Column(c.Key("forward:"+f.ID)).Padding(12).Gap(4).BorderWidth(cond[float32](i > 0, 1, 0), 0, 0, 0).BorderColor(p.Border)
			if f.Status == "error" {
				row.Background(p.Error.Alpha(0.1))
			} else if row.Hovered() {
				row.Background(p.Elevated)
			}
			row.Children(func() { a.forwardRow(c, p, f) })
		}
	})
}

func (a *App) forwardRow(c *ui.Context, p *palette, f PortForward) {
	failed := f.Status == "error"
	busy := a.fwd.busy[f.ID]
	// The spinner takes the place of the button that was pressed.
	act := func(key string, icon *ui.SVG, label string, color ui.Color) bool {
		if busy == key {
			ui.Box(c.Key(key)).Size(26, 26).Shrink(0).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{CustomSize: 14}, nil) })
			return false
		}
		return forwardAction(c.Key(key), p, icon, label, busy != "", color)
	}
	ui.Row(c.Key("name")).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(cond(failed, p.Error, p.Success))
		ui.Text(c, orDefault(f.ServiceName, f.PodName)).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle().
			Grow(1).Basis(0).MinWidth(0).Tooltip(orDefault(f.ServiceName, f.PodName))
		if failed {
			webBadge(c, "Failed", ToneUnhealthy)
			if act("retry", lucide.RotateCw(), "Retry", p.Text3) {
				a.retryForward(f)
			}
		} else {
			icon, tip, color := lucide.Monitor(), "Allow access from other machines", p.TextDisabled
			if f.ListenAddress == listenNetwork {
				icon, tip, color = lucide.Globe(), "Switch to localhost only", p.Warning
			}
			if act("listen", icon, tip, color) {
				a.toggleForwardListen(f)
			}
		}
		if act("stop", lucide.Trash2(), cond(failed, "Dismiss", "Stop")+" "+orDefault(f.ServiceName, f.PodName), p.Text3) {
			a.stopForward(f.ID)
		}
	})
	ui.Text(c, f.Namespace+" · "+f.portLabel()).FontSize(12).TextColor(p.TextDisabled).SingleLine()
	if failed {
		if f.Error != "" {
			ui.Text(c, f.Error).FontSize(12).TextColor(p.Error).Wrap().Selectable().Padding(4, 8).Radius(4).Background(p.Error.Alpha(0.1))
		}
		return
	}
	ui.Row(c.Key("url")).Gap(2).AlignItems(ui.Center).MinHeight(26).Children(func() {
		host := cond(f.ListenAddress == listenNetwork, listenNetwork, "localhost") + ":"
		if a.fwd.editing == f.ID {
			a.forwardPortInput(c, p, f, host)
		} else {
			b := ui.ButtonBase(c.Key("port")).Label("Change local port "+strconv.Itoa(f.LocalPort)).Row().Gap(4).Padding(3, 8).Radius(4).
				AlignItems(ui.Center).Background(p.Elevated).Tooltip("Click to change local port").Disabled(busy != "")
			if busy == "" {
				b.Cursor(ui.CursorPointer)
			}
			b.Children(func() {
				if busy == "port" {
					feedback.Spin(c, feedback.SpinProps{CustomSize: 12}, nil)
				}
				ui.Text(c, host+strconv.Itoa(f.LocalPort)).Font(fontMono).FontSize(12).TextColor(p.AccentText)
				ui.Icon(c, lucide.PenLine()).FontSize(12).TextColor(p.TextDisabled).Opacity(cond[float32](b.Hovered(), 1, 0))
			})
			if b.Clicked() {
				a.editForwardPort(f)
			}
		}
		ui.Box(c).Grow(1)
		if setCopy(c.Key("copy"), f.URL(), "Copy URL") {
			a.fwd.armed = false
		}
		if a.OpenURL != nil && forwardAction(c.Key("open"), p, lucide.ExternalLink(), "Open in browser", false, p.Text3) {
			a.openForward(f)
		}
	})
}

func (a *App) forwardPortInput(c *ui.Context, p *palette, f PortForward, host string) {
	st := &a.fwd
	ui.Row(c.Key("edit")).Padding(3, 8).Radius(4).AlignItems(ui.Center).Background(p.Base).Border(1, p.Accent).Children(func() {
		ui.Text(c, host).Font(fontMono).FontSize(12).TextColor(p.TextDisabled)
		in := ui.TextInputBase(c.Key("port-input"), &st.port).Label("Local port").Width(56).Font(fontMono).FontSize(12).TextColor(p.AccentText).Bind(&st.input).
			OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEnter:
					a.setForwardPort(f, st.port)
				case ui.KeyEscape:
					st.editing = ""
				default:
					return false
				}
				return true
			})
		if st.focus {
			st.focus = false
			st.input.Focus(c)
			st.input.SelectAll(c)
		} else if in.FocusLeft() {
			st.editing = ""
		}
	})
}

func forwardAction(c *ui.Context, p *palette, icon *ui.SVG, label string, disabled bool, color ui.Color) bool {
	b := ui.ButtonBase(c).Label(label).Row().Size(26, 26).Radius(4).Center().Shrink(0).Tooltip(label).Disabled(disabled)
	if disabled {
		b.Opacity(0.5)
	} else if b.Cursor(ui.CursorPointer).Hovered() {
		b.Background(p.Hover)
		color = p.Text
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(14).TextColor(color) })
	return b.Clicked()
}

// listenPicker chooses who can reach the forwards started below it.
func (a *App) listenPicker(c *ui.Context, network *bool) {
	p := a.pal()
	ui.Row(c.Key("listen")).Gap(4).AlignItems(ui.Center).PaddingY(4).Children(func() {
		ui.Text(c, "Listen on").FontSize(12).TextColor(p.Text3).MarginRight(4)
		pick := func(key string, icon *ui.SVG, label, tip string, on bool, color ui.Color) bool {
			b := ui.ButtonBase(c.Key(key)).Label(label).Row().Gap(6).Padding(5, 10).Radius(4).AlignItems(ui.Center).Tooltip(tip).Cursor(ui.CursorPointer).
				Background(cond(on, color, p.Elevated))
			fg := cond(on, rsWhite, cond(b.Hovered(), p.Text, p.Text3))
			b.Children(func() {
				ui.Icon(c, icon).FontSize(12).TextColor(fg)
				ui.Text(c, label).FontSize(12).TextColor(fg)
			})
			return b.Clicked()
		}
		if pick("local", lucide.Monitor(), "localhost", "Only accessible from this machine", !*network, p.Accent) {
			*network = false
		}
		if pick("network", lucide.Globe(), "all interfaces", "Accessible from other machines on the network", *network, ui.RGB(0xD9, 0x77, 0x06)) {
			*network = true
		}
	})
}
