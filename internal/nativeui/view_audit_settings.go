package nativeui

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	bp "github.com/skyhook-io/radar/pkg/audit"
)

const inClusterSettingsURL = "https://github.com/skyhook-io/radar/blob/main/docs/in-cluster.md#installation-settings"

func (a *App) openAuditSettings() {
	v := a.audit
	v.dialog = &chkDialog{}
	if !v.settings.loading && (!v.settings.ok || time.Since(v.settingsAt) >= auditSettingsStale) {
		a.loadAuditSettings()
	}
}

// auditSettingsDialog is the web UI's Checks settings (AuditSettingsDialog):
// namespaces whose findings are hidden and the checks that run. Radar's
// operator may own them, and then they are only shown.
func (a *App) auditSettingsDialog(c *ui.Context, p *palette) {
	v := a.audit
	d := v.dialog
	if d == nil {
		return
	}
	if !d.synced && v.settings.ok {
		d.sync(v.settings.data)
	}
	caps := a.capsFor("")
	operator := caps != nil && caps.ConfigManagement == "operator"
	canEdit := caps != nil && !operator
	pending, invalid, duplicate := chkPendingNamespace(d.newNS, d.ignored)
	canAdd := pending != "" && invalid == "" && !duplicate
	add := func() {
		if canAdd {
			d.ignored = append(d.ignored, pending)
			d.newNS = ""
		}
	}
	open := overlayDialog(c.Key("audit-settings"), p, "Checks Settings", 512, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Checks Settings", "", close)
		ui.Scroll(c.Key("body")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(24).Children(func() {
				if operator {
					a.operatorManagedNotice(c.Key("operator"), p, "audit")
				}
				ui.Column(c.Key("namespaces")).Gap(4).Children(func() {
					chkEyebrow(c, p, "Ignored Namespaces")
					ui.Text(c, "Findings in these namespaces are hidden from all views.").FontSize(12).TextColor(p.Text3).Wrap().MarginBottom(8)
					ui.Column(c).Gap(6).MarginBottom(8).Children(func() {
						for _, ns := range d.ignored {
							ui.Row(c.Key("ns:"+ns)).Padding(6, 12).Radius(8).Background(p.Elevated).AlignItems(ui.Center).Children(func() {
								ui.Text(c, ns).FontSize(14).TextColor(p.Text).Grow(1).Basis(0).MinWidth(0)
								if operator {
									return
								}
								b := ui.ButtonBase(c.Key("remove")).Label("Remove " + ns).Padding(4).Radius(4).Disabled(!canEdit).
									Opacity(cond[float32](canEdit, 1, 0.4))
								if canEdit {
									b.Cursor(ui.CursorPointer)
								}
								if canEdit && b.Hovered() {
									b.Background(p.Hover)
								}
								b.Children(func() {
									ui.Icon(c, lucide.Trash2()).FontSize(14).TextColor(cond(canEdit && b.Hovered(), rgbHex(0xf87171), p.Text3))
								})
								if b.Clicked() {
									d.ignored = slices.DeleteFunc(slices.Clone(d.ignored), func(n string) bool { return n == ns })
								}
							})
						}
						if len(d.ignored) == 0 {
							ui.Text(c, "No namespaces ignored.").FontSize(12).TextColor(p.Text3).PaddingY(8)
						}
					})
					if !operator {
						ui.Row(c.Key("add")).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
								in := field.Input(c.Key("new-ns"), &d.newNS, field.InputProps{Size: theme.Small, Placeholder: "Add namespace...",
									Invalid: invalid != "" || duplicate}).Label("Add namespace").FillWidth().Disabled(!canEdit)
								if in.Submitted() {
									add()
								}
							})
							off := !canEdit || !canAdd
							b := ui.ButtonBase(c.Key("plus")).Label("Add").Padding(6, 12).Radius(8).Background(p.Accent).
								Disabled(off).Opacity(cond[float32](off, 0.5, 1))
							if !off {
								b.Cursor(ui.CursorPointer)
								if b.Hovered() {
									b.Background(p.AccentLight)
								}
							}
							b.Children(func() { ui.Icon(c, lucide.Plus()).FontSize(16).TextColor(rsWhite) })
							if b.Clicked() {
								add()
							}
						})
					}
					if invalid != "" || duplicate {
						ui.Text(c.Key("ns-error"), cond(duplicate, `"`+pending+`" is already in the list.`, "Namespace "+invalid+".")).
							FontSize(12).TextColor(rgbHex(0xf87171)).Wrap().MarginTop(6)
					}
				})
				ui.Column(c.Key("checks")).Gap(4).Children(func() {
					chkEyebrow(c, p, "Enabled Checks")
					ui.Text(c, cond(operator, "Checks enabled by the installation’s audit policy.", "Uncheck to disable specific checks globally across all views.")).
						FontSize(12).TextColor(p.Text3).Wrap().MarginBottom(8)
					ui.Column(c).Gap(2).Children(func() {
						for _, check := range chkCatalogByTitle(a.audit.data.Checks) {
							enabled := !slices.Contains(d.disabled, check.ID)
							ui.Row(c.Key("check:"+check.ID)).Gap(12).Padding(8, 12).Radius(8).AlignItems(ui.Center).Children(func() {
								before := enabled
								choice.Checkbox(c.Key("on"), &enabled, "", choice.CheckboxProps{}).Label(check.Title).Disabled(!canEdit)
								if enabled != before {
									d.disabled = chkToggleDisabled(d.disabled, check.ID)
								}
								ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
									ui.Text(c, check.Title).FontSize(14).TextColor(p.Text).Wrap().MinWidth(0)
									ui.Text(c, check.Description).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(check.Description)
								})
							})
						}
					})
				})
			})
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), cond(operator, "Close", "Cancel"), setSecondary, false) {
				close()
			}
			if operator {
				return
			}
			// Until the saved lists have arrived, saving would send empty ones and wipe them.
			off := !canEdit || !d.synced || v.saving || invalid != "" || duplicate
			ui.Box(c.Key("save")).Tooltip(chkSaveTip(canEdit, invalid, duplicate)).Children(func() {
				if a.settingsButton(c.Key("save-btn"), cond(v.saving, "Saving...", "Save"), setBrand, off) {
					a.saveAuditSettings(chkSettings{IgnoredNamespaces: d.ignored, DisabledChecks: d.disabled}, func() {
						if v.dialog == d {
							v.dialog = nil
						}
					})
				}
			})
		})
	})
	if !open {
		v.dialog = nil
	}
}

func chkEyebrow(c *ui.Context, p *palette, s string) {
	ui.Text(c, strings.ToUpper(s)).FontSize(12).FontWeight(500).LetterSpacing(0.6).TextColor(p.Text2)
}

func chkToggleDisabled(disabled []string, id string) []string {
	if slices.Contains(disabled, id) {
		return slices.DeleteFunc(slices.Clone(disabled), func(x string) bool { return x == id })
	}
	return append(slices.Clone(disabled), id)
}

// chkCatalogByTitle is the catalog in the order the dialog lists it.
func chkCatalogByTitle(catalog map[string]bp.CheckMeta) []bp.CheckMeta {
	out := make([]bp.CheckMeta, 0, len(catalog))
	for _, m := range catalog {
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b bp.CheckMeta) int {
		if r := compareText(a.Title, b.Title); r != 0 {
			return r
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// operatorManagedNotice is the web UI's OperatorManagedNotice.
func (a *App) operatorManagedNotice(c *ui.Context, p *palette, helmValue string) {
	ui.Row(c).Gap(8).Padding(12).Radius(8).AlignItems(ui.Start).Background(p.Elevated.Alpha(0.5)).Border(1, p.Border).Children(func() {
		ui.Icon(c, lucide.Lock()).FontSize(16).TextColor(p.Text3).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, "Managed by your operator").FontSize(14).FontWeight(500).TextColor(p.Text)
			spans := []ui.Span{{Text: "To change these settings, ask your operator to update "}}
			if helmValue != "" {
				spans = append(spans, ui.Span{Text: helmValue, Font: fontMono}, ui.Span{Text: " in "})
			}
			spans = append(spans, ui.Span{Text: "Radar’s Helm values or startup configuration."})
			ui.RichText(c, spans...).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
			a.settingsURL(c, "guide", "Configuration guide", inClusterSettingsURL)
		})
	})
}
