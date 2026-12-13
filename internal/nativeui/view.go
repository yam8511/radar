package nativeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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
	ui.Column(c).Fill().Background(tk.BgLayout).Children(func() {
		a.header(c, tk)
		ui.Split(c, &a.sidebarWidth, func() { a.sidebar(c) }, func() { a.main(c, tk) }).
			SplitLimits(ui.SplitLimits{FirstMin: 180, FirstMax: 360}).Grow(1).Basis(0).MinHeight(0)
		a.statusBar(c, tk)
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
				Options: nsOpts, Size: theme.Small, Disabled: kindItem(a.kind).Cluster,
			}).Changed() && ns != a.namespace {
				a.setNamespace(ns)
			}
		})

		if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{Title: "Refresh"}).Clicked() {
			a.refreshCluster()
			a.reloadList()
		}
	})
}

func (a *App) sidebar(c *ui.Context) {
	selected := a.kind
	if ui.Sidebar(c, &selected, func() {
		for _, s := range Catalog {
			icon := sectionIcons[s.Title]
			ui.SidebarSection(c.Key(s.Title), s.Title, a.sectionsOpen[s.Title], func() {
				for _, it := range s.Items {
					var svg *ui.SVG
					if icon != nil {
						svg = icon()
					}
					item := ui.SidebarItem(c, it.Kind, svg, it.Label)
					if it.Kind == a.kind && !a.loading && a.listErr == nil {
						item.Children(func() { ui.Badge(c, fmt.Sprint(len(a.list.Items))) })
					}
				}
			})
		}
	}).Fill().Changed() {
		a.setKind(selected)
	}
}

func (a *App) main(c *ui.Context, tk *theme.Tokens) {
	if a.detailKey == "" {
		a.listPane(c, tk)
		return
	}
	ui.Split(c, &a.detailWidth, func() { a.listPane(c, tk) }, func() { a.detailPane(c, tk) }).
		SplitSecond().SplitLimits(ui.SplitLimits{FirstMin: 320, SecondMin: 320}).Fill()
}

func (a *App) listPane(c *ui.Context, tk *theme.Tokens) {
	item := kindItem(a.kind)
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, item.Label).FontSize(20).Bold()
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
	rows := FilterRows(BuildRows(a.list), a.query)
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
			statusTag(c, r)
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
		a.openDetail(rows[a.selected])
	}
}

func statusTag(c *ui.Context, r Row) {
	if r.Status == "" {
		return
	}
	color := display.TagColor("")
	switch r.Tone {
	case ToneHealthy:
		color = display.TagSuccess
	case ToneDegraded:
		color = display.TagWarning
	case ToneUnhealthy:
		color = display.TagError
	}
	display.Tag(c, r.Status, display.TagProps{Color: color, Size: theme.Small})
}

func (a *App) detailPane(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Fill().Background(tk.BgContainer).Children(func() {
		ui.Row(c).Shrink(0).Padding(12, 12, 12, 16).Gap(8).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				name := str(a.detail, "metadata", "name")
				ns := str(a.detail, "metadata", "namespace")
				kind := str(a.detail, "kind")
				if name == "" {
					name = a.detailKey
				}
				ui.Text(c, name).Bold().SingleLine().TruncateMiddle()
				sub := kind
				if ns != "" {
					sub += " · " + ns
				}
				ui.Text(c, sub).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			})
			if a.detailCode != nil {
				action.CopyButton(c, a.detailCode.Buffer.String(), action.CopyButtonProps{})
			}
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Title: "Close"}).Clicked() {
				a.selected = -1
				a.closeDetail()
			}
		})
		switch {
		case a.detailErr != nil:
			ui.Box(c).Padding(16).Children(func() {
				feedback.Alert(c, "Could not read this resource", feedback.AlertProps{Type: feedback.Error, Description: a.detailErr.Error(), Selectable: true})
			})
		case a.detail == nil:
			ui.Column(c).Grow(1).Center().Children(func() {
				feedback.Spin(c, feedback.SpinProps{}, nil)
			})
		default:
			editor.View(c, a.detailCode).Grow(1).Basis(0).MinHeight(0).FillWidth()
		}
	})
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
		ui.Text(c, "Radar "+a.version)
	})
}
