package nativeui

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// listShortcuts are the keys of the table, while nothing takes text.
func (a *App) listShortcuts(c *ui.Context, rows []Row) {
	l := &a.lst
	if c.FocusTakesText() || a.dock.shellFocused(c) || a.bulk != nil || a.creating != nil || a.dlg != nil {
		l.gAt = time.Time{}
		return
	}
	move := func(to int) {
		if len(rows) == 0 || a.cmpMode {
			return
		}
		a.selected = min(max(to, 0), len(rows)-1)
		a.table.ScrollIntoView(a.selected)
	}
	switch {
	case c.Shortcut(0, ui.KeyJ), c.Shortcut(0, ui.KeyDown):
		move(a.selected + 1)
	case c.Shortcut(0, ui.KeyK), c.Shortcut(0, ui.KeyUp):
		move(a.selected - 1)
	case c.Shortcut(ui.Shift, ui.KeyG):
		move(len(rows) - 1)
	case c.Shortcut(0, ui.KeyG):
		if !l.gAt.IsZero() && c.Now().Sub(l.gAt) < chordTimeout {
			l.gAt, a.chordAt = time.Time{}, time.Time{}
			move(0)
		} else {
			l.gAt = c.Now()
		}
	case c.Shortcut(0, ui.KeyY):
		a.setTab(tabYAML)
	case c.Shortcut(0, ui.KeyE):
		a.setTab(tabOverview)
	case c.Shortcut(0, ui.KeyL):
		a.setTab(tabLogs)
	case c.Shortcut(0, ui.KeyB):
		a.togglePicking()
	case c.Shortcut(ui.Shift, ui.KeyN):
		a.sortBy(colName)
	case c.Shortcut(ui.Shift, ui.KeyA):
		a.sortBy(colAge)
	case c.Shortcut(ui.Shift, ui.KeyS):
		a.sortBy(colStatus)
	case c.Shortcut(0, ui.KeyBracketLeft):
		a.stepKind(-1)
	case c.Shortcut(0, ui.KeyBracketRight):
		a.stepKind(1)
	}
}

// sortBy does what a click on the column's heading does.
func (a *App) sortBy(key string) {
	if !slices.ContainsFunc(listColumns(a.item, a.lst.printer), func(c listColumn) bool { return c.key == key }) {
		return
	}
	a.sort = ui.SortOrder{Column: key, Descending: a.sort.Column == key && !a.sort.Descending}
}

// stepKind lists the kind before or after this one in the sidebar.
func (a *App) stepKind(by int) {
	var ids []string
	for _, s := range a.catalog.Sections() {
		for _, it := range s.Items {
			ids = append(ids, it.ID())
		}
	}
	if i := slices.Index(ids, a.item.ID()); i >= 0 {
		a.setKind(ids[(i+by+len(ids))%len(ids)])
	}
}
