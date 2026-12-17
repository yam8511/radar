package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// View builds the whole window for one frame.
func (a *App) View(c *ui.Context) {
	cfg := radarConfig()
	if !a.shell.themeChosen() {
		a.shell.dark = c.Theme().Dark
	}
	c.SetTheme(cfg.Theme(a.shell.dark))
	tk := theme.TokensOf(c)
	if a.toast != "" {
		feedback.ShowToast(c, feedback.ToastProps{Title: a.toast, Type: feedback.ToastError})
		a.toast = ""
	}
	if a.notice != "" {
		feedback.ShowToast(c, feedback.ToastProps{Title: a.notice, Type: feedback.ToastSuccess})
		a.notice = ""
	}
	a.retireDockTabs()
	a.leaveTrafficFlows()
	a.globalShortcuts(c)
	a.windowActive(c.WindowActive())
	w, _ := c.Size()
	a.shell.narrow = w < railNeeds
	screen := a.connectionScreen()
	ui.Column(c).Fill().Background(a.pal().Base).Children(func() {
		ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.navRail(c, tk)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				a.topBar(c, tk)
				a.unreachableBanner(c)
				ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
					ui.Row(c).Grow(1).Basis(0).MinHeight(0).Clip().AlignItems(ui.Stretch).Children(func() {
						if screen != screenNone {
							ui.Column(c.Key("connection")).Grow(1).Basis(0).MinWidth(0).Children(func() { a.connectionPane(c, screen) })
							return
						}
						if a.railView() == viewResources && a.page != pageCompare {
							a.resourcesSidebar(c)
						}
						ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { a.main(c, tk) })
					})
					if !a.dockBesidePage() {
						a.dockPane(c)
					}
					a.omnibarScrim(c)
				})
			})
		})
		a.actionDialogView(c, tk)
		a.switchConfirm(c)
		a.comparePickerView(c, tk)
		a.rerunDialog(c, tk)
		a.aiConsentDialog(c, tk)
		a.mcpDialogView(c, tk)
		a.settingsDialogView(c)
		a.whatsNewView(c)
		a.aboutView(c)
		a.helpView(c)
		a.diagnosticsView(c)
		a.cloudView(c)
		a.nudgesView(c)
		feedback.ToastHost(c, feedback.ToastHostProps{})
	})
}

func (a *App) main(c *ui.Context, tk *theme.Tokens) {
	// A list works as soon as its own kind is here; pages need them all.
	if a.page != "" && a.firstSync() {
		a.syncPane(c)
		return
	}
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
	p := a.pal()
	ui.Column(c).Fill().Children(func() {
		// The web UI's toolbar: no title, the kind is the one chosen in the sidebar.
		ui.Row(c.Key("toolbar")).Shrink(0).PaddingX(16).PaddingY(10).Gap(12).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Box(c).Width(380).Children(func() {
				field.SearchBar(c, &a.query, field.SearchBarProps{Placeholder: "Search...", ShortKey: "mod+f", Loading: a.loading})
			})
			if item.CRD {
				ui.Text(c, item.Group).FontSize(12).TextColor(p.Text3).Font(fontMono)
			}
			ui.Box(c).Grow(1)
			dot, label := p.TextDisabled, "Refreshing every 30s"
			if a.live {
				dot, label = p.Success, "Auto-updating"
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(dot)
				ui.Text(c, label).FontSize(12).TextColor(p.Text2)
			})
			a.compareModeButton(c)
		})
		ui.Column(c).Grow(1).Basis(0).MinHeight(0).Gap(12).Children(func() {
			if a.listErr != nil && !(IsUnavailable(a.listErr) && a.conn.State != "connected") {
				feedback.Alert(c, "Could not list "+item.Label, feedback.AlertProps{Type: feedback.Error, Description: a.listErr.Error(), Selectable: true})
			}
			if note := coverageNote(a.list.Coverage); note != "" {
				feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
			}

			a.resourceTable(c, tk, item)
		})
		if a.cmpMode {
			a.compareTray(c)
		}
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

	cols := []ui.TableColumn{webColumn("Name", 0, true)}
	cols[0].MinWidth = 160
	if a.cmpMode {
		cols = append([]ui.TableColumn{{ID: "compare", Title: "", Width: 36}}, cols...)
	}
	showNS := !item.Cluster
	if showNS {
		cols = append(cols, webColumn("Namespace", 160, true))
	}
	cols = append(cols, webColumn("Status", 150, true))
	for _, n := range extra {
		cols = append(cols, webColumn(n, 120, true))
	}
	cols = append(cols, webColumn("Age", 80, true))
	a.styleTable(&a.table)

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
		if a.cmpMode {
			if col == 0 {
				if side := a.comparePickSide(r); side != 0 {
					sideChip(c, side, false, false)
				}
				return
			}
			col--
		}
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
		// In compare mode a row is a pick, not an object to open.
		if a.cmpMode {
			r := rows[a.selected]
			a.cmpPicks = togglePick(a.cmpPicks, compareRef{Namespace: r.Namespace, Name: r.Name})
			a.selected = -1
			return
		}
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
	webBadge(c, status, tone)
}

// webColumn is a column headed as the web UI's tables head theirs: in
// capitals. The ID keeps the title as written, for the sort.
func webColumn(title string, width float32, sortable bool) ui.TableColumn {
	return ui.TableColumn{ID: title, Title: strings.ToUpper(title), Width: width, Sortable: sortable}
}

// webCols heads columns as the web UI does, in capitals; the IDs keep the
// titles as written, for sorting and the widths the user gives them.
func webCols(cols []ui.TableColumn) []ui.TableColumn {
	out := slices.Clone(cols)
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = out[i].Title
		}
		out[i].Title = strings.ToUpper(out[i].Title)
	}
	return out
}

// webTable gives a table the web UI's header and selection.
func webTable(c *ui.Context, s *ui.ListState) *ui.ListState {
	p := paletteFor(theme.TokensOf(c).Dark)
	s.SelectionColor = p.SelectionStrong
	s.SelectionTextColor = p.Text
	s.HeaderCell = func(cell ui.Element, _ int) {
		cell.FontSize(12).LetterSpacing(0.3)
	}
	return s
}

// styleTable gives a table the web UI's density (px-3.5 py-2.5 cells, a
// 12px header) and its brand-tinted selection.
func (a *App) styleTable(s *ui.ListState) {
	p := a.pal()
	s.RowHeight = 46
	s.SelectionColor = p.SelectionStrong
	s.SelectionTextColor = p.Text
	s.HeaderCell = func(cell ui.Element, _ int) {
		cell.FontSize(12).LetterSpacing(0.3).PaddingX(14)
	}
}
