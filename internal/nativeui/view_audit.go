package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	bp "github.com/skyhook-io/radar/pkg/audit"
	"github.com/skyhook-io/radar/pkg/checks"
)

const auditDescription = "Security, reliability, and efficiency best practices (NSA/CISA, CIS, Polaris, Kubescape), grouped into a remediation queue."

// auditPage is the web UI's Best practices (web/src/components/audit
// AuditView.tsx BestPracticesView) over its ChecksView.
func (a *App) auditPage(c *ui.Context, tk *theme.Tokens) {
	v := a.audit
	p := a.pal()
	if t := v.toast; t != nil {
		v.toast = nil
		feedback.ShowToast(c, feedback.ToastProps{Title: t.title, Description: t.detail,
			Type: cond(t.failed, feedback.ToastError, feedback.ToastSuccess)})
	}
	if !v.loading && !v.at.IsZero() {
		if left := auditRefresh - time.Since(v.at); left > 0 {
			c.After(left)
		} else {
			a.loadAudit()
		}
	}
	a.auditSettingsDialog(c, p)
	switch {
	case !v.loaded:
		chkCentered(c, p, true, "Loading checks…")
		return
	case v.err != nil:
		chkCentered(c, p, false, "Failed to load checks")
		return
	}
	ui.Scroll(c.Key("audit-scroll")).TrackScroll(&v.scroll).Fill().Children(func() {
		ui.Column(c).Padding(16).Gap(16).Children(func() {
			chkPageHeader(c, p, "Best practices", auditDescription, func() { a.auditHeaderActions(c, p) })
			a.checksView(c, p)
		})
	})
}

func chkCentered(c *ui.Context, p *palette, loading bool, text string) {
	ui.Column(c).Fill().Center().Gap(10).Children(func() {
		if loading {
			feedback.Spin(c, feedback.SpinProps{}, nil)
		}
		ui.Text(c, text).FontSize(14).TextColor(p.Text2)
	})
}

// chkPageHeader is the web UI's PageHeader: the page's art and title with its
// one-line description, the actions at the right, wrapping under it when
// the window is narrow.
func chkPageHeader(c *ui.Context, p *palette, title, description string, actions func()) {
	ui.Row(c).Shrink(0).Gap(16).GapY(12).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Row(c).Grow(1).Basis(192).MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
			if icon, ok := pageIcons[title]; ok {
				ui.Box(c).Size(40, 40).Shrink(0).Center().Children(func() {
					ui.Icon(c, icon()).FontSize(32).TextColor(p.AccentText)
				})
			}
			ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine()
				if description != "" {
					ui.Text(c, description).FontSize(14).TextColor(p.Text3).SingleLine().Tooltip(description)
				}
			})
		})
		if actions != nil {
			ui.Row(c).MarginLeft(ui.Auto).Gap(8).AlignItems(ui.Center).Wrap().Justify(ui.End).Children(actions)
		}
	})
}

// chkFreshness is the web UI's FreshnessControl: "Auto-updating" for the
// polled scan, "Updated N ago" for a snapshot, with a refresh button.
func (a *App) chkFreshness(c *ui.Context, p *palette, auto bool, at time.Time, fetching bool, refresh func()) {
	ui.Row(c.Key("freshness")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
		age := ""
		if !at.IsZero() {
			age = chkUpdatedAgo(time.Since(at))
		}
		exact := ""
		if !at.IsZero() {
			exact = "Last updated " + at.Local().Format("3:04:05 PM")
		}
		degraded := a.switching() || a.conn.State != "connected"
		switch {
		case degraded:
			ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip("Not connected to the cluster — data may be stale until the connection is restored.").Children(func() {
				ui.Text(c, "Reconnecting…").FontSize(12).TextColor(p.Text3)
				if age != "" {
					ui.Text(c, "· updated "+age).FontSize(12).TextColor(p.TextDisabled)
				}
			})
		case auto:
			ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip(orDefault(exact, "Updates automatically as the data changes.")).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(chkGreen)
				ui.Text(c, "Auto-updating").FontSize(12).TextColor(p.Text3)
				if age != "" {
					ui.Text(c, "· updated "+age).FontSize(12).TextColor(p.TextDisabled)
				}
			})
		case age != "":
			ui.Text(c, "Updated "+age).FontSize(12).TextColor(p.Text3).Tooltip(exact)
		}
		b := ui.ButtonBase(c.Key("refresh")).Label("Refresh now").Padding(6).Radius(8).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() {
			ui.Icon(c, lucide.RefreshCw()).FontSize(14).TextColor(cond(fetching || b.Hovered(), p.Text2, p.Text3))
		})
		if b.Clicked() {
			refresh()
		}
	})
}

var chkGreen = rgbHex(0x22c55e)

// chkUpdatedAgo is the web's formatUpdatedAgo.
func chkUpdatedAgo(d time.Duration) string {
	switch {
	case d < 10*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds())/10*10)
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return "over a day ago"
}

func (a *App) auditHeaderActions(c *ui.Context, p *palette) {
	v := a.audit
	a.chkFreshness(c, p, true, v.at, v.loading, a.loadAudit)
	if n := len(v.settings.data.IgnoredNamespaces); v.settings.ok && n > 0 {
		label := fmt.Sprintf("%d %s hidden", n, cond(n == 1, "namespace", "namespaces"))
		b := ui.ButtonBase(c.Key("ns-hidden")).Label(label).Shrink(0).Cursor(ui.CursorPointer)
		b.Children(func() { ui.Text(c, label).FontSize(12).TextColor(cond(b.Hovered(), p.Text2, p.Text3)) })
		if b.Clicked() {
			a.openAuditSettings()
		}
	}
	if n := chkAnnotationIgnored(v.data); n > 0 {
		who := cond(v.data.NamespaceIgnoreChecks, "Resources or namespaces", "Resources")
		ui.Text(c.Key("annotated"), fmt.Sprintf("%d %s hidden by annotation", n, cond(n == 1, "finding", "findings"))).
			FontSize(12).TextColor(p.Text3).Shrink(0).
			Tooltip(who + " that opted out of a check with the " + v.data.IgnoreChecksAnnotation + " annotation")
	}
	b := ui.ButtonBase(c.Key("settings")).Label("Checks settings").Padding(8).Radius(8).Cursor(ui.CursorPointer).Tooltip("Checks settings")
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Icon(c, lucide.Settings()).FontSize(16).TextColor(cond(b.Hovered(), p.Text2, p.Text3)) })
	if b.Clicked() {
		a.openAuditSettings()
	}
}

// checksView is the shared ChecksView for one cluster: the triage card,
// what could not run, and the remediation queue.
func (a *App) checksView(c *ui.Context, p *palette) {
	v := a.audit
	d := v.data
	queue := chkQueue(d.GroupedChecks, d.Checks, v.filter)
	totals, findings := chkTotals(queue)
	ui.Column(c.Key("triage")).Gap(14).Padding(16).Radius(16).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Row(c).Gap(12).GapY(12).AlignItems(ui.End).Wrap().Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, fmt.Sprint(len(queue))).FontSize(24).FontWeight(600).TextColor(p.Text)
				ui.Text(c, cond(len(queue) == 1, "check", "checks")).FontSize(14).TextColor(p.Text2)
				if findings > len(queue) {
					ui.Text(c, fmt.Sprintf("· %d findings", findings)).FontSize(14).TextColor(p.Text3)
				}
			})
			ui.Box(c).Grow(1)
			ui.Box(c.Key("search")).Width(256).Children(func() {
				field.SearchBar(c, &v.filter.query, field.SearchBarProps{Placeholder: "Search checks…"})
			})
		})
		chkSeverityBar(c, p, totals)
		ui.Row(c).Gap(6).GapY(6).AlignItems(ui.Center).Wrap().Children(func() {
			for _, s := range chkSeverities {
				if chkLegendChip(c.Key("sev:"+s), p, chkSeverityLabel[s], totals[s], chkFill(s), chkText(c, s), v.filter.severity[s]) {
					chkToggle(v.filter.severity, s)
				}
			}
			chkDivider(c, p)
			for _, cat := range chkCategories {
				if chkFilterPill(c.Key("cat:"+cat), p, cat, v.filter.category[cat]) {
					chkToggle(v.filter.category, cat)
				}
			}
			if fws := chkFrameworks(d.Checks); len(fws) > 0 {
				chkDivider(c.Key("fw-div"), p)
				for _, fw := range fws {
					if chkFilterPill(c.Key("fw:"+fw), p, fw, v.filter.framework[fw]) {
						chkToggle(v.filter.framework, fw)
					}
				}
			}
		})
	})
	if len(d.MissingInputs) > 0 {
		a.chkMissingInputs(c.Key("missing"), p, d.MissingInputs)
	}
	switch {
	case len(queue) == 0 && v.filter.active():
		chkEmpty(c, p, nil, "No checks match the current filters", "Clear a filter to see more of the queue.", true, func() {
			if chkSmallButton(c.Key("clear"), p, "Clear all filters") {
				v.filter = newAuditView().filter
			}
		})
	case len(queue) == 0 && len(d.MissingInputs) > 0:
		chkEmpty(c, p, nil, "No findings in the available data", "The audit is incomplete. This does not mean all checks passed.", false, nil)
	case len(queue) == 0 && chkEvaluated(d) == 0:
		chkEmpty(c, p, nil, "No resources evaluated", "No resources were evaluated with the current scope and check settings.", false, nil)
	case len(queue) == 0:
		chkEmpty(c, p, lucide.ShieldCheck(), "Nothing to remediate", "Every audited resource passed its checks.", true, nil)
	default:
		ui.Column(c.Key("queue")).Gap(6).Children(func() {
			for _, fc := range queue {
				a.chkCard(c.Key("check:"+fc.checkID), p, fc, d)
			}
		})
	}
}

func chkToggle(set map[string]bool, k string) {
	if set[k] {
		delete(set, k)
	} else {
		set[k] = true
	}
}

func chkDivider(c *ui.Context, p *palette) {
	ui.Box(c).Width(1).Height(20).MarginX(6).Background(p.Border)
}

// chkSeverityBar is the DistributionBar: each severity's share of the queue.
func chkSeverityBar(c *ui.Context, p *palette, totals map[string]int) {
	total := 0
	for _, s := range chkSeverities {
		total += totals[s]
	}
	ui.Box(c.Key("sev-bar")).Height(8).Radius(4).Clip().Background(p.Elevated).Label("Severity distribution").Draw(func(pt *ui.Painter, r ui.Rect) {
		if total == 0 {
			return
		}
		x := r.X
		for _, s := range chkSeverities {
			if n := totals[s]; n > 0 {
				w := r.W * float32(n) / float32(total)
				pt.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, chkFill(s), 0)
				x += w
			}
		}
	})
}

func chkLegendChip(c *ui.Context, p *palette, label string, count int, fill, text ui.Color, active bool) bool {
	b := ui.ButtonBase(c).Label(label).Row().Gap(6).Padding(4, 10).Radius(999).AlignItems(ui.Center).Cursor(ui.CursorPointer).AccessSelected(active)
	switch {
	case active:
		b.Background(p.Elevated).Border(1, p.Border)
	case b.Hovered():
		b.Background(p.Hover.Alpha(0.6)).Border(1, ui.Transparent)
	default:
		b.Border(1, ui.Transparent)
	}
	b.Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Background(fill).Opacity(cond[float32](count == 0, 0.3, 1))
		ui.Text(c, fmt.Sprint(count)).FontSize(12).FontWeight(600).TextColor(cond(count > 0, text, p.Text3))
		ui.Text(c, label).FontSize(12).TextColor(p.Text2)
	})
	return b.Clicked()
}

func chkFilterPill(c *ui.Context, p *palette, label string, active bool) bool {
	b := ui.ButtonBase(c).Label(label).Row().Padding(4, 10).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).AccessSelected(active)
	switch {
	case active:
		b.Background(p.Selection).Border(1, p.SelectionBorder)
	case b.Hovered():
		b.Background(p.Hover).Border(1, p.BorderLight)
	default:
		b.Border(1, p.BorderLight)
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(cond(active, p.AccentText, p.Text2))
	})
	return b.Clicked()
}

func chkSmallButton(c *ui.Context, p *palette, label string) bool {
	b := ui.ButtonBase(c).Label(label).Row().Padding(2, 8).Radius(6).Border(1, p.Border).
		Background(p.Elevated).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text) })
	return b.Clicked()
}

// chkEmpty is the web UI's EmptyState; card wraps it in a bordered card.
func chkEmpty(c *ui.Context, p *palette, icon *ui.SVG, headline, body string, card bool, action func()) {
	box := ui.Column(c.Key("empty")).Center().Padding(40, 24).Gap(6)
	if card {
		box.Radius(12).Border(1, p.Border).Background(p.Surface)
	}
	box.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(28).TextColor(p.Success).MarginBottom(4)
		}
		ui.Text(c, headline).FontSize(14).FontWeight(600).TextColor(p.Text).TextAlign(ui.Center).Wrap()
		ui.Text(c, body).FontSize(13).TextColor(p.Text2).TextAlign(ui.Center).Wrap().MaxWidth(480)
		if action != nil {
			ui.Row(c).MarginTop(8).Children(action)
		}
	})
}

// chkMissingInputs is the web UI's warning banner for inputs the scan could
// not read.
func (a *App) chkMissingInputs(c *ui.Context, p *palette, inputs []string) {
	v := a.audit
	ui.Row(c).Gap(10).Padding(12, 14).Radius(8).AlignItems(ui.Start).Background(p.Warning.Alpha(0.08)).
		Border(1, p.Warning.Alpha(0.35)).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning).Shrink(0).MarginTop(1)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, "Some checks could not run").FontSize(14).FontWeight(600).TextColor(p.Text)
			ui.Text(c, "Findings cover only available inputs.").FontSize(13).TextColor(p.Text2).Wrap()
			b := ui.ButtonBase(c.Key("inputs")).Label(fmt.Sprintf("Unavailable inputs (%d)", len(inputs))).Row().Gap(4).
				MarginTop(4).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Icon(c, cond(v.inputs, lucide.ChevronDown, lucide.ChevronRight)()).FontSize(14).TextColor(p.Text3)
				ui.Text(c, fmt.Sprintf("Unavailable inputs (%d)", len(inputs))).FontSize(13).FontWeight(500).TextColor(p.Text2)
			})
			if b.Clicked() {
				v.inputs = !v.inputs
			}
			if v.inputs {
				ui.Text(c, chkInputsText(inputs)).FontSize(13).TextColor(p.Text2).Wrap().Selectable().PaddingLeft(18)
			}
			if chkReplicaSetsMissing(inputs) {
				ui.RichText(c.Key("rs"), ui.Span{Text: "Running replicas on same node", Italic: true},
					ui.Span{Text: " could not be fully evaluated: ReplicaSet inventory or ownership evidence was unavailable, so affected Deployments were skipped, not passed."}).
					FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0).MarginTop(4)
			}
		})
	})
}

// chkCard is one check of the queue (CheckCardShell + FleetCheckRow): only
// one is open at a time.
func (a *App) chkCard(c *ui.Context, p *palette, fc chkFleetCheck, d bp.ScanResults) {
	v := a.audit
	open := v.open == fc.checkID
	sev := chkNormalizeSeverity(fc.severity)
	dark := p == &darkPalette
	ui.Row(c).Radius(12).AlignItems(ui.Stretch).Clip().Background(p.Surface).
		Border(cond[float32](open, 2, 1), cond(open, p.BorderLight, p.Border)).Children(func() {
		ui.Box(c).Width(4).Shrink(0).Background(chkRail(sev, dark))
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			head := ui.ButtonBase(c.Key("head")).Label(fc.title).Row().Gap(12).Padding(12, 16, 12, 14).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			switch {
			case open:
				head.Background(chkBand(sev, dark))
			case head.Hovered():
				head.Background(chkFill(sev).Alpha(0.05))
			}
			head.Children(func() {
				ui.Icon(c, chkIcon(sev)()).FontSize(18).TextColor(chkText(c, sev)).Shrink(0)
				ui.Column(c).Gap(6).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Row(c).Gap(8).GapY(4).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, fc.title).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0)
						ui.Text(c, fc.category).FontSize(11).FontWeight(500).TextColor(p.Text2).Padding(1, 8).Radius(999).
							Background(p.Elevated).Border(1, p.Border).Shrink(0)
					})
					clusters := len(fc.clusters)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, plural(fc.totalResources, "resource", "resources")).FontSize(12).FontWeight(500).TextColor(p.Text2)
						if clusters > 1 {
							ui.Text(c, "·").FontSize(12).TextColor(p.Text3)
							ui.Text(c, fmt.Sprintf("%d clusters", clusters)).FontSize(12).TextColor(p.Text3)
						}
					})
				})
				chkSeverityPill(c, p, sev, open)
				// An operator-managed policy refuses the save, so hiding is not offered.
				if caps := a.capsFor(""); caps == nil || caps.ConfigManagement != "operator" {
					a.chkRowMenu(c.Key("menu"), p, fc, head.Hovered() || v.menu == fc.checkID)
				}
				ui.Icon(c, cond(open, lucide.ChevronUp, lucide.ChevronDown)()).FontSize(16).TextColor(p.Text3)
			})
			if head.Clicked() {
				v.open = cond(open, "", fc.checkID)
			}
			if open {
				ui.Column(c.Key("body")).Padding(16, 16, 16, 24).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
					a.chkCardBody(c, p, fc, d)
				})
			}
		})
	})
}

func chkSeverityPill(c *ui.Context, p *palette, sev string, open bool) {
	dark := p == &darkPalette
	t := ui.Text(c, chkSeverityLabel[sev]).FontSize(12).FontWeight(600).Padding(2, 10).Radius(6).SingleLine().Shrink(0)
	if open {
		bg, fg := chkSolid(sev, dark)
		t.Background(bg).TextColor(fg).Border(0.5, bg)
		return
	}
	colors := badgeColors{p.Hover.Alpha(0.5), p.Text2, p.Border}
	if b, ok := chkBadges[sev]; ok {
		colors = b[cond(dark, 1, 0)]
	}
	t.Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border)
}

// chkRowMenu is the quiet "More actions" menu: hide the check or its
// category. It shows on the row's hover, as the web's does.
func (a *App) chkRowMenu(c *ui.Context, p *palette, fc chkFleetCheck, shown bool) {
	v := a.audit
	items := chkMenuItems(fc)
	if len(items) == 0 {
		return
	}
	b := ui.ButtonBase(c).Label("More actions").Size(24, 24).Center().Radius(4).Cursor(ui.CursorPointer).Opacity(cond[float32](shown, 1, 0))
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Icon(c, lucide.Ellipsis()).FontSize(16).TextColor(cond(b.Hovered(), p.Text2, p.Text3)) })
	if b.Clicked() {
		v.menu = cond(v.menu == fc.checkID, "", fc.checkID)
	}
	if v.menu != fc.checkID {
		return
	}
	open := true
	ui.PopoverBase(c.Key("panel"), b, &open, func(panel ui.Element) {
		popupPanel(panel, p, 240, "More actions").Children(func() {
			ui.Column(c).PaddingY(4).Children(func() {
				for i, it := range items {
					r := ui.ButtonBase(c.Key(i)).Label(it).Row().FillWidth().Gap(8).Padding(6, 12).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
					if r.Hovered() {
						r.Background(p.Hover)
					}
					r.Children(func() {
						ui.Icon(c, lucide.EyeOff()).FontSize(14).TextColor(cond(r.Hovered(), p.Text, p.Text2)).Shrink(0)
						ui.Text(c, it).FontSize(12).TextColor(cond(r.Hovered(), p.Text, p.Text2)).Wrap().MinWidth(0)
					})
					if r.Clicked() {
						v.menu = ""
						if i == 0 {
							a.hideCheck(fc.checkID)
						} else {
							a.hideCategory(fc.category)
						}
					}
				}
			})
		})
	})
	if !open {
		v.menu = ""
	}
}

// chkMenuItems is the row menu. The web offers it only to owners; a local
// Radar has no roles.
func chkMenuItems(fc chkFleetCheck) []string {
	return []string{`Hide "` + fc.title + `" check`, "Hide all " + fc.category + " checks"}
}

func (a *App) chkCardBody(c *ui.Context, p *palette, fc chkFleetCheck, d bp.ScanResults) {
	meta, hasMeta := d.Checks[fc.checkID]
	var sections []func()
	if hasMeta && (meta.Description != "" || meta.Remediation != "" || len(meta.References) > 0) {
		if meta.Description != "" {
			sections = append(sections, func() {
				chkSection(c, p, lucide.Info(), "WHY IT MATTERS", "", p.Text3, func() { chkProseText(c, p, meta.Description) })
			})
		}
		if meta.Remediation != "" || len(meta.References) > 0 {
			sections = append(sections, func() {
				chkSection(c, p, lucide.Wrench(), "HOW TO FIX", "", p.Success, func() {
					if meta.Remediation != "" {
						chkProseText(c, p, meta.Remediation)
					}
					if len(meta.References) > 0 {
						ui.Row(c).Gap(16).GapY(6).Wrap().Children(func() {
							for i, r := range meta.References {
								a.chkLink(c.Key(i), p, r.Label, r.URL)
							}
						})
					}
				})
			})
		}
	}
	if ann := d.IgnoreChecksAnnotation; ann != "" {
		nsHint := chkNamespaceHint(fc, d.NamespaceIgnoreChecks)
		sections = append(sections, func() {
			chkSection(c, p, lucide.EyeOff(), cond(nsHint, "SKIP FOR A RESOURCE OR NAMESPACE", "SKIP FOR ONE RESOURCE"), "", p.Text3, func() {
				ui.Text(c, "Add this annotation to a resource listed below. Its findings for this check are then hidden."+
					cond(nsHint, " Put it on the Namespace to skip the check for the whole namespace.", "")).
					FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0)
				chkCopyable(c, p, ann+": "+fc.checkID)
			})
		})
	}
	single := len(fc.clusters) <= 1
	extra := "· " + fmt.Sprint(fc.totalResources)
	if !single {
		extra += fmt.Sprintf(" · %d clusters", len(fc.clusters))
	}
	sections = append(sections, func() {
		chkSection(c, p, lucide.Layers(), "AFFECTED RESOURCES", extra, p.Text3, func() {
			if single {
				if len(fc.clusters) == 1 {
					a.chkResources(c.Key("res"), p, fc.clusters[0])
				}
				return
			}
			for i, cl := range fc.clusters {
				ui.Column(c.Key(i)).Gap(4).Children(func() {
					ui.Text(c, orDefault(cl.Subject.ClusterID, "cluster")+" · "+plural(cl.AffectedResources, "resource", "resources")).
						FontSize(13).FontWeight(500).TextColor(p.Text)
					a.chkResources(c.Key("res"), p, cl)
				})
			}
		})
	})
	ui.Column(c).Children(func() {
		for i, s := range sections {
			ui.Column(c.Key(fmt.Sprint("sec", i))).PaddingY(16).PaddingTop(cond[float32](i == 0, 0, 16)).
				PaddingBottom(cond[float32](i == len(sections)-1, 0, 16)).
				BorderWidth(cond[float32](i == 0, 0, 1), 0, 0, 0).BorderColor(p.Border.Alpha(0.7)).Children(s)
		}
	})
}

// chkSection is the web UI's CardSection.
func chkSection(c *ui.Context, p *palette, icon *ui.SVG, label, extra string, tone ui.Color, body func()) {
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(14).TextColor(tone)
			ui.Text(c, label).FontSize(11).FontWeight(600).LetterSpacing(0.6).TextColor(cond(tone == p.Text3, p.Text3, tone))
			if extra != "" {
				ui.Text(c, extra).FontSize(11).TextColor(p.Text3)
			}
		})
		ui.Column(c).Gap(8).MinWidth(0).Children(body)
	})
}

// chkProseText renders catalog prose with its `code` runs as chips.
func chkProseText(c *ui.Context, p *palette, text string) {
	parts := chkProse(text)
	spans := make([]ui.Span, len(parts))
	for i, s := range parts {
		spans[i] = ui.Span{Text: s.text}
		if s.code {
			spans[i] = ui.Span{Text: s.text, Font: fontMono, Size: 12, Background: p.Elevated, Radius: 4, PaddingX: 4}
		}
	}
	ui.RichText(c, spans...).FontSize(13).LineHeight(1.6).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
}

func (a *App) chkLink(c *ui.Context, p *palette, label, url string) {
	b := ui.ButtonBase(c).Label(label).Row().Gap(4).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Tooltip(url)
	b.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText)
		ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(p.AccentText)
	})
	if b.Clicked() {
		a.openExternal(url)
	}
}

// chkCopyable is the web UI's CopyableCommand.
func chkCopyable(c *ui.Context, p *palette, command string) {
	ui.Row(c.Key("copy")).Gap(8).Padding(4, 8).Radius(4).AlignItems(ui.Center).Background(p.Well).Children(func() {
		ui.Text(c, command).Font(fontMono).FontSize(11).TextColor(p.Text2).SingleLine().Grow(1).Basis(0).MinWidth(0).Tooltip(command)
		setCopy(c, command, "Copy")
	})
}

// chkResources is one check's affected resources: the evidence they share
// once, then a line each, eight before "View all".
func (a *App) chkResources(c *ui.Context, p *palette, ch checks.Check) {
	v := a.audit
	shared := chkSharedMessage(ch.Findings)
	list := ch.Findings
	if !v.showAll[ch.ID] && len(list) > chkResourceCap {
		list = list[:chkResourceCap]
	}
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		if shared != "" {
			ui.Text(c, shared).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).PaddingX(8).Selectable()
		}
		ui.Column(c).Gap(1).Children(func() {
			for i, f := range list {
				a.chkFinding(c.Key(i), p, f, shared == "")
			}
		})
		if hidden := len(ch.Findings) - len(list); hidden > 0 {
			label := fmt.Sprintf("View all %d →", len(ch.Findings))
			b := ui.ButtonBase(c.Key("all")).Label(label).Padding(4, 8).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
			b.Children(func() { ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText) })
			if b.Clicked() {
				v.showAll[ch.ID] = true
			}
		}
	})
}

func (a *App) chkFinding(c *ui.Context, p *palette, f checks.EffectiveFinding, message bool) {
	r := f.Resource
	name := r.Name
	if r.Namespace != "" {
		name = r.Namespace + " / " + r.Name
	}
	b := ui.ButtonBase(c).Label(r.Kind+" "+name).Column().Gap(2).Padding(4, 8).Radius(6).AlignItems(ui.Stretch).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover.Alpha(0.6))
	}
	b.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).MinWidth(0).Children(func() {
			ui.Text(c, strings.ToUpper(r.Kind)).Font(fontMono).FontSize(11).LetterSpacing(0.5).TextColor(p.Text3).Shrink(0)
			ui.Text(c, name).FontSize(14).FontWeight(500).TextColor(p.AccentText).Wrap().MinWidth(0)
			ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(p.Text3).Opacity(cond[float32](b.Hovered(), 1, 0)).Shrink(0)
		})
		if message && f.Message != "" {
			ui.Text(c, f.Message).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		}
	})
	if b.Clicked() {
		a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	}
}

// plural is a count with the word that agrees with it.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func cond[T any](ok bool, yes, no T) T {
	if ok {
		return yes
	}
	return no
}

// The severity ladder's colors (checks/severity.ts over ui/severity-tone.ts).
var (
	chkFills = map[string]ui.Color{"critical": rgbHex(0xef4444), "high": rgbHex(0xf97316), "medium": rgbHex(0xeab308), "low": rgbHex(0x94a3b8)}
	chkTexts = map[string][2]ui.Color{
		"critical": {rgbHex(0xdc2626), rgbHex(0xf87171)}, "high": {rgbHex(0xea580c), rgbHex(0xfb923c)},
		"medium": {rgbHex(0xa16207), rgbHex(0xfacc15)}, "low": {rgbHex(0x64748b), rgbHex(0x94a3b8)},
	}
	chkBadges = map[string][2]badgeColors{
		"critical": tailwindBadge(0xfee2e2, 0xb91c1c, 0xfca5a5, 0x450a0a, 0xf87171, 0xb91c1c),
		"high":     tailwindBadge(0xffedd5, 0x9a3412, 0xfdba74, 0x431407, 0xfb923c, 0xc2410c),
		"medium":   tailwindBadge(0xfef9c3, 0x854d0e, 0xfde047, 0x422006, 0xfacc15, 0xa16207),
	}
)

func chkFill(s string) ui.Color { return chkFills[chkNormalizeSeverity(s)] }

func chkText(c *ui.Context, s string) ui.Color {
	return chkTexts[chkNormalizeSeverity(s)][cond(theme.TokensOf(c).Dark, 1, 0)]
}

func chkRail(s string, dark bool) ui.Color {
	if s == "low" {
		return cond(dark, rgbHex(0x475569), rgbHex(0xcbd5e1))
	}
	return chkFill(s)
}

func chkBand(s string, dark bool) ui.Color {
	light := map[string]uint32{"critical": 0xfef2f2, "high": 0xfff7ed, "medium": 0xfefce8, "low": 0xf8fafc}
	if !dark {
		return rgbHex(light[s])
	}
	switch s {
	case "critical":
		return rgbHex(0x450a0a).Alpha(0.4)
	case "high":
		return rgbHex(0x431407).Alpha(0.3)
	case "medium":
		return rgbHex(0x422006).Alpha(0.3)
	}
	return rgbHex(0x0f172a).Alpha(0.4)
}

func chkSolid(s string, dark bool) (bg, fg ui.Color) {
	switch s {
	case "critical":
		return rgbHex(0xdc2626), rsWhite
	case "high":
		return rgbHex(0xf97316), rgbHex(0x431407)
	case "medium":
		return rgbHex(0xfacc15), rgbHex(0x422006)
	}
	return cond(dark, rgbHex(0x475569), rgbHex(0x64748b)), rsWhite
}

func chkIcon(s string) func() *ui.SVG {
	switch s {
	case "critical":
		return lucide.OctagonAlert
	case "high":
		return lucide.TriangleAlert
	case "low":
		return lucide.Info
	}
	return lucide.CircleAlert
}

// chip is a filter pill: a colored dot and a count when given, filled while
// it is on.
func (a *App) chip(c *ui.Context, label, count string, dot ui.Color, on bool) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Gap(7).Padding(5, 12).Radius(8).AlignItems(ui.Center).
		Border(1, p.Border).Cursor(ui.CursorPointer)
	switch {
	case on:
		b.Background(p.Selection).Border(1, p.SelectionBorder)
	case b.Hovered():
		b.Background(p.Hover)
	}
	b.Children(func() {
		if dot != (ui.Color{}) {
			ui.Box(c).Size(7, 7).Radius(4).Background(dot)
		}
		if count != "" {
			ui.Text(c, count).FontSize(14).FontWeight(500).TextColor(cond(dot != (ui.Color{}), dot, p.Text))
		}
		ui.Text(c, label).FontSize(14).TextColor(p.Text)
	})
	return b.Clicked()
}
