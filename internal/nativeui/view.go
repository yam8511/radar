package nativeui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"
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
						if a.railView() == viewResources && a.page != pageCompare && (a.detail == nil || !a.detail.full) {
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
		a.bulkDialog(c)
		a.createView(c, tk)
		a.imagesView(c)
		a.stopView(c)
		a.rolloutConfirm(c)
		a.cnpgActionDialogs(c)
		a.cnpgRestoreDialogs(c)
		a.veleroActionDialogs(c)
		a.submitView(c)
		a.debugView(c)
		a.filesView(c)
		a.imageFSView(c)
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
	embedded := a.appEmbedsDetail()
	if a.detail != nil && a.detail.full && !embedded {
		a.objectPage(c, tk)
		return
	}
	// A list works as soon as its own kind is here; pages need them all.
	if a.page != "" && a.firstSync() {
		a.syncPane(c)
		return
	}
	first := func() { a.listPane(c, tk) }
	if a.page != "" {
		first = func() { a.pagePane(c, tk) }
	}
	if a.detail == nil || embedded {
		first()
		return
	}
	ui.Split(c, &a.detailWidth, first, func() { a.detailPane(c, tk) }).
		SplitSecond().SplitLimits(ui.SplitLimits{FirstMin: 320, SecondMin: 360}).Fill()
}

func toneColor(t Tone) display.TagColor {
	switch t {
	case ToneHealthy:
		return display.TagSuccess
	case ToneDegraded:
		return display.TagWarning
	case ToneAlert:
		return display.TagOrange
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
