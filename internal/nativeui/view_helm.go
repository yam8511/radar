package nativeui

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) helmPage(c *ui.Context, tk *theme.Tokens) {
	h := a.helm
	if h.open != nil {
		a.helmReleasePage(c, tk, h.open)
		a.installView(c, tk)
		return
	}
	defer a.installView(c, tk)
	rows := h.shown()
	p := a.pal()
	ui.Column(c).Fill().Children(func() {
		ui.Box(c).Padding(16, 24).Children(func() {
			pageHeader(c, tk, "Helm", "Installed Helm releases and the chart catalog for this cluster.", h.loading, nil)
		})
		a.helmTabs(c)
		if h.charts {
			a.chartCatalogView(c)
			return
		}
		ui.Row(c).Shrink(0).Padding(10, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Background(p.Well).Children(func() {
			ui.Box(c.Key("helm-search")).Width(450).Children(func() {
				in := field.SearchBar(c, &h.query, field.SearchBarProps{Placeholder: "Search releases..."})
				if !c.FocusTakesText() && !a.helpOpen && c.Shortcut(0, ui.KeySlash) {
					in.Focus()
				}
			})
		})
		ui.Column(c).Grow(1).Basis(0).MinHeight(0).Padding(12, 16).Gap(12).Children(func() {
			a.helmListBody(c, tk, rows)
		})
	})
}

func (a *App) helmListBody(c *ui.Context, tk *theme.Tokens, rows []helmRow) {
	h := a.helm
	{
		if h.err != nil {
			feedback.Alert(c, "Could not read Helm releases", feedback.AlertProps{Type: feedback.Error, Description: h.err.Error(), Selectable: true})
		}
		if note := helmCoverage(h.inv); note != "" {
			feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
		if h.checkErr != nil {
			feedback.Alert(c, "Upgrade checks failed: "+h.checkErr.Error(), feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Selectable: true})
		}
		if !h.loaded {
			ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			return
		}
		if len(rows) == 0 {
			ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
				display.Empty(c, display.EmptyProps{Icon: lucide.Package(), Title: "No Helm releases found",
					Description: "No release is installed in the namespaces shown."})
				if h.query == "" && a.settingsButton(c.Key("browse"), "Browse charts to install", setSecondary, false) {
					h.charts = true
					a.loadCatalog(false)
				}
			})
			return
		}
		a.helmTable(c, tk, rows)
	}
}

func (h *helmView) shown() []helmRow {
	q := strings.ToLower(strings.TrimSpace(h.query))
	if q == "" {
		return h.rows
	}
	var out []helmRow
	for _, r := range h.rows {
		if strings.Contains(strings.ToLower(r.Namespace+"/"+r.Name+" "+r.Chart), q) {
			out = append(out, r)
		}
	}
	return out
}

// helmCoverage says where Helm's own records went unread, so the rows that
// come from deployed objects are not taken for Helm's answer.
func helmCoverage(inv HelmInventory) string {
	switch {
	case inv.StorageNotCollected:
		return "Radar does not read Helm's records here. Releases are shown from the objects they deployed: status, revision and history are unknown."
	case inv.StorageDenied != nil && inv.StorageDenied.Count > 0:
		where := fmt.Sprintf("%d namespaces", inv.StorageDenied.Count)
		if len(inv.StorageDenied.Names) > 0 && len(inv.StorageDenied.Names) <= 5 {
			where = strings.Join(inv.StorageDenied.Names, ", ")
		}
		return "You cannot read Helm's records in " + where + ". Releases there are shown from the objects they deployed: status, revision and history are unknown."
	}
	return ""
}

func (a *App) helmTable(c *ui.Context, tk *theme.Tokens, rows []helmRow) {
	h := a.helm
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 180},
		{Title: "Namespace", Width: 150},
		{Title: "Chart", MinWidth: 180},
		{Title: "App version", Width: 110},
		{Title: "Status", Width: 120},
		{Title: "Health", Width: 150},
		{Title: "Revision", Width: 80},
		{Title: "Updated", Width: 90},
	}
	h.table.Key = func(i int) any { return rows[i].key() }
	before := h.selected
	now := time.Now()
	ui.Table(c, webTable(c, &h.table), webCols(cols), len(rows), func(row, col int) {
		r := rows[row]
		switch col {
		case 0:
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, r.Name).SingleLine()
				if r.Controller != nil {
					display.Tag(c, r.Controller.Tool, display.TagProps{Size: theme.Small, Color: display.TagColor("blue")})
				}
				if v := h.newerChart(r); v != "" {
					tip := "Upgrade available: " + r.ChartVersion + " → " + v
					ui.Icon(c, lucide.CircleArrowUp()).FontSize(14).TextColor(tk.Warning).Shrink(0).Label(tip).Tooltip(tip)
				}
			})
		case 1:
			ui.Text(c, r.Namespace).SingleLine().TextColor(tk.TextSecondary)
		case 2:
			ui.Text(c, strings.TrimSuffix(r.Chart+" "+r.ChartVersion, " ")).SingleLine()
		case 3:
			ui.Text(c, r.AppVersion).SingleLine().TextColor(tk.TextSecondary)
		case 4:
			if r.Observed {
				ui.Text(c, "Unknown").SingleLine().TextColor(tk.TextTertiary).Tooltip("Helm's record of this release could not be read")
			} else {
				statusTag(c, r.Status, helmStatusTone(r.Status))
			}
		case 5:
			ui.Text(c, healthLabel(r.Health)).SingleLine().TextColor(healthColor(tk, r.Health)).Tooltip(r.HealthNote)
		case 6:
			if !r.Observed {
				ui.Text(c, fmt.Sprint(r.Revision)).SingleLine()
			}
		case 7:
			if !r.Updated.IsZero() {
				ui.Text(c, Age(r.Updated, now)).SingleLine().TextColor(tk.TextSecondary)
			}
		}
	}).Grow(1).Basis(0).MinHeight(0).Label("Helm releases")
	if h.selected != before && h.selected >= 0 && h.selected < len(rows) {
		a.openHelmRelease(rows[h.selected])
		h.selected = -1
	}
}

func helmStatusTone(s string) Tone {
	switch s {
	case "deployed", "superseded":
		return ToneHealthy
	case "failed":
		return ToneUnhealthy
	case "":
		return ToneNeutral
	}
	if strings.HasPrefix(s, "pending") || s == "uninstalling" {
		return ToneDegraded
	}
	return ToneNeutral
}

func healthLabel(h string) string {
	if h == "" {
		return ""
	}
	return strings.ToUpper(h[:1]) + h[1:]
}

func healthColor(tk *theme.Tokens, h string) ui.Color {
	switch h {
	case "healthy":
		return tk.Success
	case "degraded":
		return tk.Warning
	case "unhealthy":
		return tk.Error
	}
	return tk.TextTertiary
}

func (a *App) helmReleasePage(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	if r.compare != nil {
		a.helmComparePage(c, tk, r)
		return
	}
	row := r.row
	// A release a controller installs is changed through the controller:
	// Helm writes from here would be undone on its next run.
	canWrite := !row.Observed && row.Controller == nil && a.helmWriteAllowed(row.Namespace)
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		ui.Row(c).Shrink(0).Gap(12).AlignItems(ui.Center).Children(func() {
			if action.Button(c.Key("helm-back"), "← Releases", action.ButtonProps{Size: theme.Small}).Clicked() {
				a.helm.open = nil
			}
			ui.Column(c).Gap(2).MinWidth(0).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, row.Name).FontSize(20).Bold().SingleLine()
					setCopy(c.Key("copy-name"), row.Name, "Copy name")
				})
				ui.Text(c, strings.TrimSuffix(row.Namespace+" · "+row.Chart+" "+row.ChartVersion, " ")).
					FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine()
			})
			if !row.Observed && !r.loaded {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
			ui.Box(c).Grow(1)
			if !row.Observed {
				statusTag(c, cmp.Or(r.data.Status, row.Status), helmStatusTone(cmp.Or(r.data.Status, row.Status)))
			}
			if v := a.helm.newerChart(row); v != "" {
				appChip(c, a.pal(), v+" available", a.pal().Warning)
			}
			if canWrite && r.loaded && r.err == nil {
				if action.Button(c.Key("helm-upgrade"), "Upgrade", action.ButtonProps{Size: theme.Small}).Clicked() {
					a.openUpgrade(r)
				}
				if action.Button(c.Key("helm-uninstall"), "Uninstall", action.ButtonProps{Size: theme.Small}).Clicked() {
					r.uninstall = &helmUninstall{open: true}
				}
			}
		})
		if by := row.managedBy(); by != "" {
			feedback.Alert(c, "Managed by "+by, feedback.AlertProps{Type: feedback.Info, Variant: feedback.Outlined,
				Description: "It installs this release from its own definition, so change that instead: an upgrade, rollback or values change here would be undone."})
		}
		if row.Observed {
			feedback.Alert(c, "Helm's record of this release could not be read", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined,
				Description: "It is shown from the objects carrying its Helm metadata. That is not proof Helm installed it, and its status, revision and history are unknown."})
			helmFacts(c, tk, row, HelmReleaseDetail{})
			return
		}
		if r.err != nil {
			feedback.Alert(c, "Could not read this release", feedback.AlertProps{Type: feedback.Error, Description: r.err.Error(), Selectable: true})
			return
		}
		if !r.loaded {
			ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			return
		}
		items := []nav.TabItem{
			{Label: "Overview"},
			{Label: fmt.Sprintf("History (%d)", len(r.data.History))},
			{Label: fmt.Sprintf("Resources (%d)", len(r.data.Resources))},
			{Label: "Values"},
			{Label: "Manifest"},
			{Label: fmt.Sprintf("Hooks (%d)", len(r.data.Hooks))},
		}
		sel := r.tab
		nav.Tabs(c.Key("helm-tabs"), &sel, nav.TabsProps{Items: items, Variant: nav.TabsSquare, Size: theme.Small}, nil)
		r.tab = sel
		a.ensureHelmText(r)
		switch r.tab {
		case helmTabOverview:
			ui.Scroll(c.Key("helm-overview")).TrackScroll(&r.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
				ui.Column(c).Gap(12).Children(func() {
					helmFacts(c, tk, row, r.data)
					if strings.TrimSpace(r.data.Notes) != "" {
						card(c, tk, "Notes", func() {
							copyHeader(c, strings.TrimSpace(r.data.Notes), "Copy notes")
							ui.Text(c, strings.TrimSpace(r.data.Notes)).Font("monospace").FontSize(tk.FontSizeSM).Selectable()
						})
					}
					if len(r.data.Dependencies) > 0 {
						a.helmDependencies(c, tk, r.data.Dependencies)
					}
					if strings.TrimSpace(r.data.Readme) != "" {
						a.helmReadme(c, tk, r)
					}
				})
			})
		case helmTabHistory:
			a.helmHistory(c, tk, r)
		case helmTabResources:
			a.helmResources(c, tk, r)
		case helmTabValues:
			a.helmValuesTab(c, tk, r, canWrite)
		case helmTabHooks:
			a.helmHooksTab(c, r)
		case helmTabManifest:
			if r.manErr != nil {
				feedback.Alert(c, "Could not read the manifest", feedback.AlertProps{Type: feedback.Error, Description: r.manErr.Error()})
			}
			if r.man != nil {
				copyHeader(c, r.man.Buffer.String(), "Copy manifest")
				editor.View(c.Key("helm-manifest"), r.man).Grow(1).Basis(0).MinHeight(0).FillWidth()
			}
		}
	})
	a.helmRollbackDialog(c, tk, r)
	a.helmUpgradeDialog(c, tk, r)
	a.helmUninstallDialog(c, tk, r)
	a.chartSourceView(c, r)
}

func helmFacts(c *ui.Context, tk *theme.Tokens, row helmRow, d HelmReleaseDetail) {
	card(c, tk, "", func() {
		ui.Grid(c).ColumnTracks(ui.Fixed(140), ui.Fr(1)).Gap(8).Children(func() {
			fact := func(k, v string, color ui.Color) {
				if v == "" {
					return
				}
				ui.Text(c, k).TextColor(tk.TextSecondary)
				ui.Text(c, v).TextColor(color).Selectable()
			}
			fact("Chart", strings.TrimSuffix(row.Chart+" "+row.ChartVersion, " "), tk.Text)
			fact("App version", row.AppVersion, tk.Text)
			fact("Namespace", row.Namespace, tk.Text)
			if row.Storage != row.Namespace {
				fact("History kept in", row.Storage, tk.Text)
			}
			if !row.Observed {
				fact("Revision", fmt.Sprint(cmp.Or(d.Revision, row.Revision)), tk.Text)
				updated := d.Updated
				if updated.IsZero() {
					updated = row.Updated
				}
				if !updated.IsZero() {
					fact("Updated", updated.Local().Format("2006-01-02 15:04:05"), tk.Text)
				}
				fact("Description", d.Description, tk.Text)
			}
			fact("Health", strings.TrimSuffix(healthLabel(row.Health)+" · "+row.HealthNote, " · "), healthColor(tk, row.Health))
			if row.Operation != nil {
				fact("Last operation", strings.TrimSuffix(row.Operation.Type+" · "+row.Operation.Description, " · "), tk.Warning)
			}
		})
	})
}

func (a *App) helmHistory(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	history := r.data.History
	canRollback := r.row.Controller == nil && a.helmWriteAllowed(r.row.Namespace)
	if len(history) >= 2 {
		if action.Button(c.Key("compare"), "Compare revisions", action.ButtonProps{Size: theme.Small}).AlignSelf(ui.Start).Clicked() {
			a.openCompare(r, 0, 0)
		}
	}
	ui.Scroll(c.Key("helm-history")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(4).Children(func() {
			for i := len(history) - 1; i >= 0; i-- {
				h := history[i]
				current := h.Revision == r.data.Revision
				ui.Row(c.Key(h.Revision)).Gap(12).Padding(10).AlignItems(ui.Center).Radius(tk.BorderRadius).
					Border(1, tk.BorderSecondary).Children(func() {
					ui.Text(c, fmt.Sprintf("#%d", h.Revision)).Bold().Width(48)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, h.Chart).SingleLine()
							statusTag(c, h.Status, helmStatusTone(h.Status))
							if current {
								display.Tag(c, "current", display.TagProps{Size: theme.Small, Color: display.TagColor("blue")})
							}
						})
						ui.Text(c, strings.TrimSuffix(h.Updated.Local().Format("2006-01-02 15:04")+" · "+h.Description, " · ")).
							FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine().Tooltip(h.Description)
					})
					if !current {
						if action.Button(c.Key("cmp"), "Compare with current", action.ButtonProps{Size: theme.Small}).Clicked() {
							a.openCompare(r, h.Revision, r.data.Revision)
						}
					}
					if canRollback && !current {
						if action.Button(c.Key("rb"), "Roll back to this", action.ButtonProps{Size: theme.Small}).Clicked() {
							r.rollback = &helmRollback{revision: h.Revision, open: true}
						}
					}
				})
			}
		})
	})
}

func (a *App) helmResources(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	res := r.data.Resources
	if len(res) == 0 {
		display.Empty(c, display.EmptyProps{Icon: lucide.Package(), Title: "No resources", Description: "The release's manifest names no objects."})
		return
	}
	ui.Scroll(c.Key("helm-resources")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			for i, x := range res {
				label := refLabel(x.Kind, x.Namespace, x.Name)
				b := ui.ButtonBase(c.Key(i)).Label(label).Row().Gap(10).Padding(8).AlignItems(ui.Center).Radius(tk.BorderRadius).
					Disabled(x.StatusUnread != "")
				b.Children(func() {
					ui.Text(c, x.Kind).Width(180).SingleLine().TextColor(tk.TextSecondary)
					ui.Text(c, strings.TrimPrefix(x.Namespace+"/"+x.Name, "/")).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
					switch {
					case x.StatusUnread != "":
						ui.Text(c, "No access").TextColor(tk.TextTertiary)
					case x.Ready != "":
						ui.Text(c, x.Ready).TextColor(tk.TextSecondary)
					}
					if x.Status != "" {
						statusTag(c, x.Status, resourceTone(x))
					}
				})
				if x.Issue != "" || x.Message != "" {
					b.Tooltip(cmp.Or(x.Issue, x.Message))
				}
				if b.Clicked() {
					a.openRef(x.Kind, apiGroup(x.APIVersion), x.Namespace, x.Name)
				}
			}
		})
	})
}

func resourceTone(x HelmResource) Tone {
	if x.Issue != "" {
		return ToneUnhealthy
	}
	switch strings.ToLower(x.Status) {
	case "running", "ready", "bound", "active", "available", "complete", "succeeded", "healthy":
		return ToneHealthy
	case "pending", "progressing", "degraded":
		return ToneDegraded
	case "failed", "error", "crashloopbackoff", "unhealthy":
		return ToneUnhealthy
	}
	return ToneNeutral
}

func (a *App) helmRollbackDialog(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	rb := r.rollback
	if rb == nil {
		return
	}
	ui.Modal(c.Key("helm-rollback"), &rb.open, func() {
		ui.Column(c).Width(460).Gap(14).Children(func() {
			ui.Text(c, fmt.Sprintf("Roll back %s to revision %d?", r.row.Name, rb.revision)).Bold().FontSize(tk.FontSizeLG)
			if len(rb.steps) == 0 && !rb.busy {
				ui.Text(c, fmt.Sprintf("Helm re-applies revision %d's manifest as a new revision. Objects the current revision added are removed.", rb.revision)).
					TextColor(tk.TextSecondary)
			}
			a.helmProgressLog(c, rb.steps, &rb.stepScroll, rb.busy)
			ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if rb.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					ui.Text(c, "Rolling back… Closing this does not stop it.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				}
				if action.Button(c.Key("cancel"), cond(rb.busy || rb.finished, "Close", "Cancel"), action.ButtonProps{}).Clicked() {
					rb.open = false
				}
				if action.Button(c.Key("confirm"), fmt.Sprintf("Roll back to %d", rb.revision), action.ButtonProps{Variant: action.Primary}).
					Disabled(rb.busy || rb.finished).Clicked() {
					a.runHelmRollback(r)
				}
			})
		})
	})
	if !rb.open && r.rollback == rb {
		r.rollback = nil
	}
}
