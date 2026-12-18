package nativeui

import (
	"log"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) settingsDialogView(c *ui.Context) {
	if a.settings == nil || !a.settings.open {
		return
	}
	a.settings.followContext(a)
	d := a.settings
	d.poll(a)
	d.checkRelay(a)
	d.syncSubstrate()

	p := a.pal()
	asking := d.confirm != nil
	open := true
	ui.DialogBase(c.Key("settings"), &open, func(back, panel ui.Element) {
		w, h := c.Size()
		back.Background(ui.RGBA(0, 0, 0, 0.5))
		panel.Width(min(1024, w-64)).Height(min(800, h-64)).Radius(12).Background(p.Raised).Border(1, p.Border).
			Clip().Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.3)).Label("Settings")
		a.settingsHeader(c, p, d)
		ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.settingsNav(c, p, d)
			ui.Scroll(c.Key("settings:" + d.section)).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Column(c).Padding(20).Children(func() { a.settingsSection(c, d) })
			})
		})
		a.settingsFooter(c, p, d)
	})
	if !open && d.open && !asking {
		d.requestClose()
	}
	a.settingsConfirmView(c, d)
}

func (a *App) settingsHeader(c *ui.Context, p *palette, d *settingsDialog) {
	ui.Row(c).Padding(16).Gap(10).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Icon(c, lucide.Settings()).FontSize(20).TextColor(p.Text2)
		ui.Column(c).Grow(1).Children(func() {
			ui.Text(c, "Settings").FontSize(18).FontWeight(600).TextColor(p.Text)
			ver := a.version
			if ver != "" && ver[0] >= '0' && ver[0] <= '9' {
				ver = "v" + ver
			}
			ui.Text(c, "Radar "+ver+" · by Skyhook").FontSize(11).TextColor(p.Text3)
		})
		a.settingsUpdateButton(c, p)
		if action.ActionIcon(c.Key("settings-close"), lucide.X(), action.ActionIconProps{Title: "Close settings"}).Clicked() {
			d.requestClose()
		}
	})
}

func (a *App) settingsNav(c *ui.Context, p *palette, d *settingsDialog) {
	icons := map[string]*ui.SVG{
		settingsOverview: lucide.LayoutDashboard(), settingsPerms: lucide.Shield(), settingsConnection: lucide.Boxes(),
		settingsMetrics: lucide.Activity(), settingsCost: lucide.Coins(), settingsSubstrate: lucide.Bot(),
		settingsAI: lucide.Sparkles(), settingsPrivacy: lucide.EyeOff(), settingsAdvanced: lucide.SlidersHorizontal(),
	}
	ui.Column(c).Width(200).Shrink(0).Padding(12).Gap(2).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		for _, s := range []string{settingsOverview, settingsPerms, settingsConnection, settingsMetrics, settingsCost, settingsSubstrate, settingsAI, settingsPrivacy, settingsAdvanced} {
			if s == settingsSubstrate && !d.substrateShown(a) {
				continue
			}
			label, active := settingsSectionLabels[s], d.section == s
			b := ui.ButtonBase(c.Key("settings-nav:"+s)).Label(label).Row().Gap(8).Padding(6, 10).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			fg := p.Text2
			switch {
			case active:
				b.Background(p.Active)
				fg = p.Text
			case b.Hovered():
				b.Background(p.Hover)
				fg = p.Text
			}
			b.Children(func() {
				ui.Icon(c, icons[s]).FontSize(16).TextColor(fg)
				ui.Text(c, label).FontSize(14).FontWeight(cond(active, 500, 400)).TextColor(fg).Grow(1).SingleLine()
				if d.sectionDirty(s) {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(p.Accent).Tooltip("Unsaved changes")
				}
			})
			if b.Clicked() {
				d.show(a, s)
			}
		}
	})
}

func (a *App) settingsSection(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	title := func(below func()) {
		ui.Column(c).Gap(4).MarginBottom(16).Children(func() {
			ui.Text(c, settingsSectionLabels[d.section]).FontSize(16).FontWeight(600).TextColor(p.Text)
			below()
		})
	}
	head := func(caption string, live bool) {
		title(func() {
			icon := lucide.RotateCw()
			if live {
				icon = lucide.Zap()
			}
			fg := cond(live, p.Text2, p.Text3)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).FontSize(12).TextColor(fg)
				ui.Text(c, caption).FontSize(12).TextColor(fg).Wrap().MinWidth(0)
			})
		})
	}
	// A draft for another cluster stays readable, but nothing in it works.
	forCluster := func(view func(*ui.Context, *settingsDialog)) {
		a.settingsMoved(c, d)
		ui.Column(c.Key("for-cluster")).Disabled(d.moved).Children(func() { view(c, d) })
	}
	const perCluster = "Saved for this cluster · applies when you save, no restart."
	const onRestart = "Takes effect on next launch."
	switch d.section {
	case settingsOverview:
		title(func() { setText(c, p, "What this Radar is connected to right now — select a row for details.") })
		a.settingsOverviewView(c, d)
	case settingsPerms:
		title(func() {
			setText(c, p, "What your current identity can do in this cluster — roles bound to you and your effective, flattened permissions.")
		})
		a.settingsPermsView(c, d)
	case settingsConnection:
		head(onRestart, false)
		if a.settingsConfigReady(c, d) {
			a.settingsConnectionView(c, d)
		}
	case settingsMetrics:
		head(perCluster, true)
		forCluster(a.settingsMetricsView)
	case settingsCost:
		head(perCluster+" Display currency applies to all clusters.", true)
		forCluster(a.settingsCostView)
	case settingsSubstrate:
		head(perCluster, true)
		forCluster(a.settingsSubstrateView)
	case settingsAI:
		head(cond(a.settingsOperatorManaged(), "AI investigations are available in local Radar and Radar Cloud.", "Applies to investigations you start after saving."), true)
		a.settingsAIView(c, d)
	case settingsPrivacy:
		head("Applies immediately.", true)
		a.settingsPrivacyView(c, d)
	case settingsAdvanced:
		head(onRestart, false)
		if a.settingsConfigReady(c, d) {
			a.settingsAdvancedView(c, d)
		}
	}
}

// settingsMoved says why a connection draft cannot be saved any more.
func (a *App) settingsMoved(c *ui.Context, d *settingsDialog) {
	if !d.moved {
		return
	}
	p := a.pal()
	setPanel(c.Key("moved"), p.Warning.Alpha(0.1), p.Warning.Alpha(0.4)).MarginBottom(16).Children(func() {
		setSmall(c, p, "The cluster changed while you had unsaved edits. Your previous draft is still shown below, but cannot be applied to this cluster.")
		if setLink(c, p, "discard-moved", "Discard draft and load current cluster", d.busy()) {
			d.reloadForCluster(a)
		}
	})
}

func (a *App) settingsConfigReady(c *ui.Context, d *settingsDialog) bool {
	p := a.pal()
	switch {
	case d.cfg.ok:
		return true
	case d.cfg.err != nil:
		ui.Text(c, "Failed to load configuration.").FontSize(14).TextColor(p.Error)
		setText(c, p, d.cfg.err.Error())
		setHint(c, p, "Configuration is unavailable. Close Settings and try again.")
	default:
		setHint(c, p, "Loading configuration…")
	}
	return false
}

func (a *App) settingsFooter(c *ui.Context, p *palette, d *settingsDialog) {
	startDirty, forms := d.startDirty(), d.pendingForms()
	elsewhere := slices.DeleteFunc(slices.Clone(forms), func(s string) bool { return s == d.section })
	asking := d.confirmClose && (startDirty || len(forms) > 0)
	if !startDirty && len(elsewhere) == 0 && !asking && d.saveMsg == "" && d.saveErr == "" {
		return
	}
	busy := d.busy()
	review := func() {
		for _, s := range elsewhere {
			if a.settingsButton(c.Key("review:"+s), "Review "+settingsSectionLabels[s], setSecondary, busy) {
				d.show(a, s)
			}
		}
	}
	ui.Row(c.Key("settings-footer")).Padding(12, 16).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).
		Background(p.Elevated.Alpha(0.5)).Children(func() {
		if asking {
			msg := "Unsaved changes."
			if len(forms) > 0 {
				names := make([]string, len(forms))
				for i, s := range forms {
					names[i] = settingsSectionLabels[s]
				}
				msg = strings.Join(names, ", ") + " changes are not saved."
				if startDirty {
					msg += " Startup settings are unsaved."
				}
			}
			ui.Text(c, msg).FontSize(14).TextColor(p.Text).Grow(1).Basis(0).MinWidth(0).Wrap()
			if a.settingsButton(c.Key("keep"), "Keep editing", setSecondary, false) {
				d.confirmClose = false
			}
			if a.settingsButton(c.Key("discard-close"), "Discard", setSecondary, busy) {
				d.discardAll()
				d.open = false
			}
			review()
			if startDirty && a.settingsButton(c.Key("save-close"), "Save startup settings", setBrand, busy) {
				a.saveStartup(d, len(forms) == 0)
			}
			return
		}
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			switch {
			case d.saveErr != "":
				ui.Text(c, "Error: "+d.saveErr).FontSize(12).TextColor(p.Error).Wrap().Selectable()
			case d.saveMsg != "":
				ui.Text(c, d.saveMsg).FontSize(12).TextColor(p.Success).Wrap()
			}
		})
		if startDirty || len(elsewhere) > 0 {
			if a.settingsButton(c.Key("discard"), cond(len(forms) > 0, "Discard all changes", "Discard changes"), setSecondary, busy) {
				d.discardAll()
			}
		}
		review()
		if startDirty && a.settingsButton(c.Key("save-startup"), cond(d.saving, "Saving…", "Save startup settings"), setBrand, busy) {
			a.saveStartup(d, false)
		}
	})
}

func (a *App) settingsConfirmView(c *ui.Context, d *settingsDialog) {
	q := d.confirm
	if q == nil {
		return
	}
	p := a.pal()
	open := q.open
	ui.Modal(c.Key("settings-confirm"), &open, func() {
		ui.Column(c).Width(440).Gap(12).Children(func() {
			ui.Text(c, q.title).FontSize(16).FontWeight(600).TextColor(p.Text).Wrap()
			setText(c, p, q.message)
			if q.err != "" {
				setWarn(c, p, q.err)
			}
			ui.Row(c).Gap(8).Justify(ui.End).MarginTop(4).Children(func() {
				if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, q.busy) {
					open = false
				}
				if a.settingsButton(c.Key("confirm"), cond(q.busy, "Saving…", q.label), cond(q.danger, setDanger, setBrand), q.busy) {
					q.run()
				}
			})
		})
	})
	if !open && !q.busy {
		q.open = false
	}
	if !q.open && d.confirm == q {
		d.confirm = nil
	}
}

type settingsButtonKind int

const (
	setSecondary settingsButtonKind = iota
	setBrand
	setDanger
)

func (a *App) settingsButton(c *ui.Context, label string, kind settingsButtonKind, disabled bool) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Padding(6, 12).Radius(6).AlignItems(ui.Center).Shrink(0).Disabled(disabled)
	if !disabled {
		b.Cursor(ui.CursorPointer)
	}
	fg := rsWhite
	switch kind {
	case setBrand:
		b.Background(cond(b.Hovered(), p.AccentLight, p.Accent))
	case setDanger:
		b.Background(cond(b.Hovered(), p.Error.Alpha(0.85), p.Error))
	default:
		fg = p.Text
		b.Background(cond(b.Hovered(), p.Hover, p.Surface)).Border(1, p.Border)
	}
	b.Children(func() { ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine() })
	return b.Clicked()
}

func setLink(c *ui.Context, p *palette, key, label string, disabled bool) bool {
	clicked := false
	// In a row of its own, so a column does not stretch what can be clicked.
	ui.Row(c.Key(key)).Shrink(0).Children(func() {
		b := ui.ButtonBase(c).Label(label).Row().Shrink(0).Disabled(disabled)
		if !disabled {
			b.Cursor(ui.CursorPointer)
		}
		b.Children(func() {
			ui.Text(c, label).FontSize(12).TextColor(cond(b.Hovered(), p.Accent, p.AccentText))
		})
		clicked = b.Clicked()
	})
	return clicked
}

// settingsURL is a link that leaves the app.
func (a *App) settingsURL(c *ui.Context, key, label, url string) {
	if a.OpenURL == nil {
		return
	}
	p := a.pal()
	b := ui.ButtonBase(c.Key(key)).Label(label).Row().Gap(4).AlignItems(ui.Center).AlignSelf(ui.Start).Shrink(0).Cursor(ui.CursorPointer)
	b.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(p.AccentText)
		ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(p.AccentText)
	})
	if b.Clicked() {
		if err := a.OpenURL(url); err != nil {
			log.Printf("[nativeui] Failed to open %s: %v", url, err)
		}
	}
}

func setPanel(c *ui.Context, bg, border ui.Color) ui.Element {
	return ui.Column(c).Gap(8).Padding(12).Radius(8).Border(1, border).Background(bg)
}

func setText(c *ui.Context, p *palette, s string) {
	ui.Text(c, s).FontSize(14).TextColor(p.Text2).Wrap().Selectable()
}

func setHint(c *ui.Context, p *palette, s string) {
	ui.Text(c, s).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
}

func setSmall(c *ui.Context, p *palette, s string) {
	ui.Text(c, s).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
}

func setWarn(c *ui.Context, p *palette, s string) {
	ui.Text(c, s).FontSize(12).TextColor(p.Warning).Wrap().Selectable()
}

func setLabel(c *ui.Context, p *palette, s string) {
	ui.Text(c, s).FontSize(14).FontWeight(500).TextColor(p.Text)
}

func setSubHeading(c *ui.Context, p *palette, s string) {
	ui.Text(c, strings.ToUpper(s)).FontSize(12).FontWeight(600).TextColor(p.Text3)
}

func setDivider(c *ui.Context, p *palette) {
	ui.Box(c).Height(1).Background(p.Border).MarginY(16)
}

// setField is a labelled text input with its help above it.
func setField(c *ui.Context, p *palette, label, help string, v *string, placeholder string) bool {
	changed := false
	ui.Column(c.Key("field:" + label)).Gap(4).Children(func() {
		setLabel(c, p, label)
		if help != "" {
			setHint(c, p, help)
		}
		changed = field.Input(c.Key("in"), v, field.InputProps{Placeholder: placeholder}).Label(label).Changed()
	})
	return changed
}

// setSecret is a labelled input that hides what is typed.
func setSecret(c *ui.Context, p *palette, label, help string, v *string, placeholder string) bool {
	changed := false
	ui.Column(c.Key("field:" + label)).Gap(4).Children(func() {
		setLabel(c, p, label)
		if help != "" {
			setHint(c, p, help)
		}
		changed = field.InputPassword(c.Key("in"), v, field.InputProps{Placeholder: placeholder}).Label(label).Changed()
	})
	return changed
}

// setEffective says what runs now when the file will start something else.
func setEffective(c *ui.Context, p *palette, value, running string) {
	if running != "" && running != strings.TrimSpace(value) {
		setHint(c, p, "Currently running: "+running+" (restart to apply)")
	}
}

func setToggle(c *ui.Context, p *palette, label, help string, v *bool, disabled bool) bool {
	changed := false
	ui.Row(c.Key("toggle:" + label)).Gap(12).PaddingY(4).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, label).FontSize(14).TextColor(cond(disabled, p.Text2, p.Text))
			if help != "" {
				setHint(c, p, help)
			}
		})
		changed = choice.Switch(c.Key("switch"), v, choice.SwitchProps{}).Label(label).Disabled(disabled).Changed()
	})
	return changed
}

// setFold is a heading that shows and hides what body builds.
func setFold(c *ui.Context, p *palette, key, label string, open *bool, body func()) {
	b := ui.ButtonBase(c.Key(key)).Label(label).Row().Gap(4).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
	b.Children(func() {
		icon := lucide.ChevronRight()
		if *open {
			icon = lucide.ChevronDown()
		}
		ui.Icon(c, icon).FontSize(14).TextColor(p.Text3)
		ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(cond(b.Hovered(), p.Text, p.Text2))
	})
	if b.Clicked() {
		*open = !*open
	}
	if *open {
		body()
	}
}

// settingsSave is the row a form that saves by itself ends with.
type settingsSave struct {
	dirty, busy, blocked bool
	ready                bool // saving does something without edits
	label, saved, err    string
	detail               string
	warn                 bool
	save, discard        func()
}

func (a *App) settingsSaveRow(c *ui.Context, s settingsSave) {
	p := a.pal()
	ui.Column(c.Key("save-row")).Gap(8).MarginTop(4).PaddingTop(16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Gap(12).MinHeight(32).AlignItems(ui.Center).Children(func() {
			if a.settingsButton(c.Key("save"), cond(s.busy, "Saving…", orDefault(s.label, "Save changes")), setBrand, s.busy || s.blocked || !(s.dirty || s.ready)) {
				s.save()
			}
			if s.saved != "" && !s.dirty && !s.busy && s.err == "" {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Icon(c, lucide.Check()).FontSize(14).TextColor(p.Success)
					setSmall(c, p, s.saved)
				})
			}
			if s.dirty {
				if setLink(c, p, "discard-form", "Discard", s.busy) {
					s.discard()
				}
				setHint(c, p, "Unsaved changes")
			}
		})
		switch {
		case s.busy:
		case s.err != "":
			ui.Text(c, s.err).FontSize(12).TextColor(p.Error).Wrap().Selectable()
		case s.detail != "" && s.warn:
			setWarn(c, p, s.detail)
		case s.detail != "":
			setSmall(c, p, s.detail)
		}
	})
}

func setCopy(c *ui.Context, text, tip string) bool {
	return action.CopyButton(c, text, action.CopyButtonProps{Size: theme.Small}).Tooltip(tip).Clicked()
}
