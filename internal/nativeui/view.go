package nativeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

var sectionIcons = map[string]func() *ui.SVG{
	"Workloads":     lucide.Boxes,
	"Networking":    lucide.Network,
	"Configuration": lucide.Settings,
	"Storage":       lucide.HardDrive,
	"Cluster":       lucide.Server,
}

// View builds the whole window for one frame.
func (a *App) View(c *ui.Context) {
	theme.Apply(c)
	tk := theme.TokensOf(c)
	if a.toast != "" {
		feedback.ShowToast(c, feedback.ToastProps{Title: a.toast, Type: feedback.ToastError})
		a.toast = ""
	}
	if a.notice != "" {
		feedback.ShowToast(c, feedback.ToastProps{Title: a.notice, Type: feedback.ToastSuccess})
		a.notice = ""
	}
	ui.Column(c).Fill().Background(tk.BgLayout).Children(func() {
		a.header(c, tk)
		ui.Split(c, &a.sidebarWidth, func() { a.sidebar(c) }, func() { a.main(c, tk) }).
			SplitLimits(ui.SplitLimits{FirstMin: 180, FirstMax: 360}).Grow(1).Basis(0).MinHeight(0)
		a.statusBar(c, tk)
		a.actionDialogView(c, tk)
		a.rerunDialog(c, tk)
		feedback.ToastHost(c, feedback.ToastHostProps{})
	})
}

func (a *App) header(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Shrink(0).Height(48).PaddingX(12).Gap(12).AlignItems(ui.Center).
		Background(tk.BgContainer).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Radar()).FontSize(20).TextColor(tk.Primary)
			ui.Text(c, "Radar").FontSize(tk.FontSizeLG).Bold()
		})
		ui.Box(c).Grow(1)

		ctxOpts := make([]field.SelectOption, 0, len(a.contexts))
		for _, x := range a.contexts {
			ctxOpts = append(ctxOpts, field.SelectOption{Value: x.Name, Label: x.Name})
		}
		chosen := a.context
		ui.Box(c.Key("context")).Width(280).Children(func() {
			if field.Select(c, &chosen, field.SelectProps{
				Options: ctxOpts, Placeholder: "Context", Size: theme.Small, Disabled: a.switching || len(ctxOpts) < 2,
			}).Changed() && chosen != a.context {
				a.switchContext(chosen)
			}
		})

		nsOpts := []field.SelectOption{{Value: allNamespaces, Label: allNamespaces}}
		for _, n := range a.namespaces {
			nsOpts = append(nsOpts, field.SelectOption{Value: n, Label: n})
		}
		ns := a.namespace
		ui.Box(c.Key("namespace")).Width(220).Children(func() {
			if field.Select(c, &ns, field.SelectProps{
				Options: nsOpts, Size: theme.Small, Disabled: a.item.Cluster && a.page == "",
			}).Changed() && ns != a.namespace {
				a.setNamespace(ns)
			}
		})

		if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{Title: "Refresh"}).Clicked() {
			a.refreshCluster()
			a.reloadList()
			if a.detail != nil {
				a.loadDetail()
			}
		}
	})
}

func (a *App) sidebar(c *ui.Context) {
	selected := a.item.ID()
	if a.page != "" {
		selected = a.page
	}
	if ui.Sidebar(c, &selected, func() {
		ui.SidebarSection(c.Key("section:Overview"), "Overview", &a.overviewOpen, func() {
			for _, p := range pageItems {
				if p.ID == pageVelero && !a.veleroInstalled() {
					continue
				}
				if p.ID == pageCNPG && !a.cnpgInstalled() {
					continue
				}
				if p.ID == pageKagent && !a.kagentInstalled() {
					continue
				}
				if p.ID == pageSandbox && !a.sandboxInstalled() {
					continue
				}
				if p.ID == pageSubstrate && !a.substrateInstalled() {
					continue
				}
				ui.SidebarItem(c, p.ID, p.Icon(), p.Label)
			}
		})
		for _, s := range a.catalog.Sections() {
			icon := sectionIcons[s.Title]
			if s.CRD {
				icon = lucide.Layers
			}
			ui.SidebarSection(c.Key("section:"+s.Title), s.Title, a.sectionOpen(s), func() {
				for _, it := range s.Items {
					var svg *ui.SVG
					if icon != nil {
						svg = icon()
					}
					row := ui.SidebarItem(c, it.ID(), svg, it.Label)
					if it.ID() == a.item.ID() && !a.loading && a.listErr == nil {
						row.Children(func() { ui.Badge(c, fmt.Sprint(len(a.list.Items))) })
					}
				}
			})
		}
	}).Fill().Changed() {
		a.setKind(selected)
	}
}

func (a *App) main(c *ui.Context, tk *theme.Tokens) {
	first := func() { a.listPane(c, tk) }
	if a.page != "" {
		first = func() { a.pagePane(c, tk) }
	}
	if a.detail == nil {
		first()
		return
	}
	ui.Split(c, &a.detailWidth, first, func() { a.detailPane(c, tk) }).
		SplitSecond().SplitLimits(ui.SplitLimits{FirstMin: 320, SecondMin: 360}).Fill()
}

func (a *App) listPane(c *ui.Context, tk *theme.Tokens) {
	item := a.item
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, item.Label).FontSize(20).Bold()
				if item.CRD {
					ui.Text(c, item.Group).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				}
			})
			if a.loading {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
			ui.Box(c).Grow(1)
			ui.Box(c).Width(280).Children(func() {
				field.SearchBar(c, &a.query, field.SearchBarProps{Placeholder: "Filter by name or namespace", ShortKey: "mod+f", Size: theme.Small})
			})
		})

		if a.connErr == nil && a.conn.State != "" && a.conn.State != "connected" {
			msg := "Connecting to " + a.conn.Context
			typ := feedback.Info
			if a.conn.State == "disconnected" {
				msg, typ = "Not connected to "+a.conn.Context, feedback.Error
			}
			desc := a.conn.Error
			if desc == "" {
				desc = a.conn.Progress
			}
			feedback.Alert(c, msg, feedback.AlertProps{Type: typ, Description: desc, Selectable: true})
		}
		if a.listErr != nil && !(IsUnavailable(a.listErr) && a.conn.State != "connected") {
			feedback.Alert(c, "Could not list "+item.Label, feedback.AlertProps{Type: feedback.Error, Description: a.listErr.Error(), Selectable: true})
		}
		if note := coverageNote(a.list.Coverage); note != "" {
			feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}

		a.resourceTable(c, tk, item)
	})
}

// coverageNote says when the list is not the whole answer: a partial read is
// never shown as if it were complete.
func coverageNote(cov resourceapi.Coverage) string {
	if cov.Status != resourceapi.CoveragePartial {
		return ""
	}
	n := len(cov.Gaps)
	if n == 0 {
		return "Partial list: some of this scope could not be read."
	}
	return fmt.Sprintf("Partial list: %d part(s) of this scope could not be read (%s).", n, cov.Gaps[0].Code)
}

func (a *App) resourceTable(c *ui.Context, tk *theme.Tokens, item KindItem) {
	extra := VisibleColumnNames(a.list.Columns)
	rows := FilterRows(BuildRows(a.list, item.Kind), a.query)
	SortRows(rows, a.sort.Column, a.sort.Descending, extra)

	if len(rows) == 0 && !a.loading && a.listErr == nil {
		ui.Column(c).Grow(1).Center().Children(func() {
			title := "No " + item.Label
			if a.query != "" {
				title = "Nothing matches “" + a.query + "”"
			}
			display.Empty(c, display.EmptyProps{Icon: lucide.Box(), Title: title})
		})
		return
	}

	cols := []ui.TableColumn{{Title: "Name", Sortable: true, MinWidth: 160}}
	showNS := !item.Cluster
	if showNS {
		cols = append(cols, ui.TableColumn{Title: "Namespace", Width: 160, Sortable: true})
	}
	cols = append(cols, ui.TableColumn{Title: "Status", Width: 150, Sortable: true})
	for _, n := range extra {
		cols = append(cols, ui.TableColumn{Title: n, Width: 120, Sortable: true})
	}
	cols = append(cols, ui.TableColumn{Title: "Age", Width: 70, Align: ui.End, Sortable: true})

	// An object opened from Related has no row chosen yet: mark its row,
	// without reopening it.
	if d := a.detail; d != nil && a.selected < 0 && d.item.ID() == item.ID() {
		for i, r := range rows {
			if r.Namespace == d.namespace && r.Name == d.name {
				a.selected, a.lastSelKey = i, d.key()
				break
			}
		}
	}
	a.table.Key = func(i int) any { return rows[i].UID }
	now := time.Now()
	ui.Table(c, &a.table, cols, len(rows), func(row, col int) {
		r := rows[row]
		if !showNS && col >= 1 {
			col++ // keep the switch below indexed as if Namespace were there
		}
		switch {
		case col == 0:
			ui.Text(c, r.Name).SingleLine().TruncateMiddle()
		case col == 1:
			ui.Text(c, r.Namespace).SingleLine().TextColor(tk.TextSecondary)
		case col == 2:
			statusTag(c, r.Status, r.Tone)
		case col-3 < len(extra):
			v := ""
			if col-3 < len(r.Extra) {
				v = r.Extra[col-3]
			}
			ui.Text(c, v).SingleLine()
		default:
			ui.Text(c, Age(r.Created, now)).SingleLine().TextColor(tk.TextSecondary)
		}
	}).Grow(1).Basis(0).MinHeight(0).Label(item.Label)
	if a.selected >= 0 && a.selected < len(rows) {
		a.selectRow(rows[a.selected])
	}
}

func toneColor(t Tone) display.TagColor {
	switch t {
	case ToneHealthy:
		return display.TagSuccess
	case ToneDegraded:
		return display.TagWarning
	case ToneUnhealthy:
		return display.TagError
	}
	return ""
}

func statusTag(c *ui.Context, status string, tone Tone) {
	if status == "" {
		return
	}
	display.Tag(c, status, display.TagProps{Color: toneColor(tone), Size: theme.Small})
}

func (a *App) statusBar(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Shrink(0).Height(26).PaddingX(12).Gap(12).AlignItems(ui.Center).
		FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).
		Background(tk.BgContainer).BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		dot := tk.TextTertiary
		label := "Starting…"
		switch a.conn.State {
		case "connected":
			dot, label = tk.Success, "Connected"
		case "connecting":
			dot, label = tk.Warning, "Connecting"
		case "disconnected":
			dot, label = tk.Error, "Disconnected"
		}
		ui.Box(c).Size(8, 8).Radius(4).Background(dot)
		ui.Text(c, label)
		if a.conn.Context != "" {
			ui.Text(c, a.conn.Context).SingleLine()
		}
		ui.Box(c).Grow(1)
		if note := forwardsNote(a.forwards); note != "" {
			ui.Text(c, note)
		}
		if a.live {
			ui.Text(c, "Live updates").Tooltip("Following the cluster's changes as they happen")
		} else {
			ui.Text(c, "Refreshing every 30s").Tooltip("The live event stream is not open; Radar retries it")
		}
		ui.Text(c, "Radar "+a.version)
	})
}
