package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

func (a *App) listPane(c *ui.Context, tk *theme.Tokens) {
	item, l := a.item, &a.lst
	p := a.pal()
	a.followListExtras(c)
	rows := a.visibleRows()
	a.listShortcuts(c, rows)
	ui.Column(c).Fill().Children(func() {
		a.listToolbar(c, p, item)
		ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			a.listNotices(c, p, item)
			a.filterChips(c, p, item)
			a.resourceTable(c, p, item, rows)
		})
		if l.picking && len(l.picked) > 0 {
			a.bulkBar(c, p, item)
		}
		if a.cmpMode {
			a.compareTray(c)
		}
	})
}

// toolIcon is a round-cornered icon button of the toolbar, tinted while on.
func toolIcon(c *ui.Context, p *palette, icon *ui.SVG, label, tip string, on bool) ui.Element {
	b := ui.ButtonBase(c).Label(label).Padding(8).Radius(8).Cursor(ui.CursorPointer).Tooltip(tip).Shrink(0).AccessSelected(on)
	color := p.Text2
	switch {
	case on:
		b.Background(p.Accent.Alpha(0.15))
		color = p.AccentText
	case b.Hovered():
		b.Background(p.Elevated)
		color = p.Text
	}
	return b.Children(func() { ui.Icon(c, icon).FontSize(16).TextColor(color) })
}

func (a *App) listToolbar(c *ui.Context, p *palette, item KindItem) {
	l := &a.lst
	f := l.filter(item)
	ui.Row(c.Key("toolbar")).Shrink(0).PaddingX(16).PaddingY(10).Gap(8).Wrap().AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Grow(1).Basis(200).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Box(c).MaxWidth(400).MinWidth(160).Grow(1).Shrink(1).Children(func() {
				in := field.SearchBar(c, &a.query, field.SearchBarProps{
					Placeholder: cond(l.regex, "Search by regex... (press /)", "Search... (press /)"), ShortKey: "mod+f", Loading: a.loading,
				}).Label("Search " + item.Label)
				if !c.FocusTakesText() && c.Shortcut(0, ui.KeySlash) {
					in.Focus()
				}
			})
			if toolIcon(c.Key("regex"), p, lucide.Regex(), cond(l.regex, "Disable regex search", "Enable regex search"),
				cond(l.regex, "Regex search enabled — click to disable", "Enable regex search"), l.regex).Clicked() {
				l.regex = !l.regex
			}
			if _, err := searchPattern(a.query, l.regex); err != nil {
				ui.Text(c, "Invalid regex pattern").FontSize(12).TextColor(p.Error).SingleLine().Tooltip(err.Error())
			}
		})
		if opts := l.facets(item).problems; len(opts) > 0 || len(f.problems) > 0 {
			a.countedFilter(c.Key("problems"), p, lucide.TriangleAlert(), "Problems", &l.problemsOpen, opts, &f.problems, nil, 260)
		}
		if opts := l.facets(item).labels; len(opts) > 0 || len(f.labels) > 0 {
			a.countedFilter(c.Key("labels"), p, lucide.Tag(), "Labels", &l.labelsOpen, opts, &f.labels, &l.labelQuery, 340)
		}
		if n := l.facets(item).inactive; n > 0 {
			choice.Checkbox(c.Key("inactive"), &f.inactive, fmt.Sprintf("Show inactive (%d)", n), choice.CheckboxProps{})
		}
		if f.ownerName != "" && chipOff(c.Key("owner"), p, f.ownerKind+": "+f.ownerName) {
			f.ownerKind, f.ownerName = "", ""
		}
		if n := f.count(a.query); n > 0 {
			b := ui.ButtonBase(c.Key("clear-filters")).Label("Clear filters").Row().Gap(6).Padding(5, 10).Radius(8).AlignItems(ui.Center).Shrink(0).
				Cursor(ui.CursorPointer).Tooltip("Reset all filters").Background(p.Selection)
			b.Children(func() {
				ui.Icon(c, lucide.RotateCcw()).FontSize(14).TextColor(p.AccentText)
				small(c, fmt.Sprintf("Clear filters (%d)", n), p.AccentText)
			})
			if b.Clicked() {
				a.query = ""
				*f = listFilters{inactive: f.inactive}
			}
		}
		a.columnPicker(c.Key("columns"), p, item)
		if toolIcon(c.Key("create"), p, lucide.Plus(), "Create "+item.Kind, "Create "+item.Kind, false).Clicked() {
			a.startCreate(item)
		}
		a.compareModeButton(c)
		if toolIcon(c.Key("select"), p, lucide.ListChecks(), cond(l.picking, "Hide selection checkboxes", "Show selection checkboxes"),
			cond(l.picking, "Hide selection checkboxes (b)", "Show selection checkboxes (b)"), l.picking).Clicked() {
			a.togglePicking()
		}
		dot, label := p.TextDisabled, "Refreshing every 30s"
		if a.live {
			dot, label = p.Success, "Auto-updating"
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot)
			ui.Text(c, label).FontSize(12).TextColor(p.Text2).SingleLine()
		})
	})
}

// count is how many filters narrow the table, the search among them.
func (f *listFilters) count(query string) int {
	n := len(f.columns) + len(f.problems) + len(f.labels)
	if f.ownerName != "" {
		n++
	}
	if query != "" {
		n++
	}
	return n
}

// chipOff is a filter in force, with the button that lifts it.
func chipOff(c *ui.Context, p *palette, label string) bool {
	gone := false
	ui.Row(c).Gap(4).Padding(4, 8).Radius(6).AlignItems(ui.Center).Shrink(0).Background(p.Info.Alpha(0.15)).Children(func() {
		small(c, label, p.Text).MaxWidth(220)
		b := ui.ButtonBase(c.Key("off")).Label("Remove " + label).Radius(4).Cursor(ui.CursorPointer)
		b.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(cond(b.Hovered(), p.Text, p.Text2)) })
		gone = b.Clicked()
	})
	return gone
}

// countedFilter is a menu of choices with how many rows each would keep.
func (a *App) countedFilter(c *ui.Context, p *palette, icon *ui.SVG, label string, open *bool, opts []optionCount, on *[]string, query *string, width float32) {
	b := a.vulnPill(c, vulnChip{label: cond(len(*on) > 0, fmt.Sprintf("%s: %d", label, len(*on)), label), icon: icon, count: -1, on: len(*on) > 0 || *open, caret: true})
	if b.Clicked() {
		*open = !*open
		if query != nil {
			*query = ""
		}
	}
	if !*open {
		return
	}
	ui.PopoverBase(c.Key("panel"), b, open, func(panel ui.Element) {
		popupPanel(panel, p, width, label).Children(func() {
			if query != nil {
				ui.Box(c).Padding(8).Children(func() {
					field.SearchBar(c, query, field.SearchBarProps{Placeholder: "Search " + strings.ToLower(label) + "...", Size: theme.Small})
				})
			}
			a.optionList(c, p, opts, on, query, "No matches")
			ui.Row(c).Padding(4, 8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				if len(*on) > 0 && quietButton(c.Key("clear"), "Clear", 12, p.Text2, p.Text) {
					*on = nil
				}
				ui.Box(c).Grow(1)
				if quietButton(c.Key("done"), "Done", 12, p.Text2, p.Text) {
					*open = false
				}
			})
		})
	})
}

func (a *App) optionList(c *ui.Context, p *palette, opts []optionCount, on *[]string, query *string, none string) {
	// What is chosen but no row has now stays listed, to be taken off.
	for _, v := range *on {
		if !slices.ContainsFunc(opts, func(o optionCount) bool { return o.value == v }) {
			opts = append(slices.Clone(opts), optionCount{v, 0})
		}
	}
	if query != nil && *query != "" {
		q := strings.ToLower(*query)
		opts = slices.DeleteFunc(slices.Clone(opts), func(o optionCount) bool { return !strings.Contains(strings.ToLower(o.value), q) })
	}
	ui.Scroll(c.Key("options")).MaxHeight(300).Children(func() {
		ui.Column(c).Padding(4).Children(func() {
			for _, o := range opts[:min(len(opts), 300)] {
				if checkRow(c.Key(o.value), p, o.value, o.n, "", slices.Contains(*on, o.value)) {
					*on = toggled(*on, o.value)
				}
			}
			if len(opts) == 0 {
				ui.Text(c, none).FontSize(12).TextColor(p.TextDisabled).Padding(8)
			}
		})
	})
}

// filterChips names the filters in force, each with a click to lift it.
func (a *App) filterChips(c *ui.Context, p *palette, item KindItem) {
	f := a.lst.filter(item)
	if len(f.columns)+len(f.problems)+len(f.labels) == 0 {
		return
	}
	labels := map[string]string{}
	for _, col := range a.listPrefs(item).arranged(listColumns(item, a.lst.printer)) {
		labels[col.key] = col.label
	}
	ui.Row(c.Key("chips")).Shrink(0).Wrap().Gap(6).Padding(6, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		keys := slices.Sorted(maps.Keys(f.columns))
		for _, key := range keys {
			cf := f.columns[key]
			if chipOff(c.Key(key), p, firstNonEmpty(labels[key], key)+": "+cond(cf.exclude, "not ", "")+strings.Join(cf.values, ", ")) {
				f.setColumn(key, columnFilter{})
			}
		}
		if len(f.problems) > 0 && chipOff(c.Key("problems"), p, "Problems: "+strings.Join(f.problems, ", ")) {
			f.problems = nil
		}
		if len(f.labels) > 0 && chipOff(c.Key("labels"), p, strings.Join(f.labels, ", ")) {
			f.labels = nil
		}
	})
}

func (a *App) listNotices(c *ui.Context, p *palette, item KindItem) {
	kind := strings.ToLower(item.Plural())
	note := func(icon *ui.SVG, color ui.Color, text string) {
		ui.Row(c.Key(text)).Shrink(0).Gap(8).Padding(8, 16).AlignItems(ui.Center).Background(color.Alpha(0.08)).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Icon(c, icon).FontSize(14).TextColor(color)
			ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Selectable().Grow(1).MinWidth(0)
		})
	}
	if _, restricted := a.listRestriction(item); a.listErr != nil && a.list.Items != nil && !restricted && errorCode(a.listErr) != "list_too_large" && !(IsUnavailable(a.listErr) && a.conn.State != "connected") {
		note(lucide.TriangleAlert(), p.Error, "Could not refresh "+kind+": "+a.listErr.Error())
	}
	if caps := a.capsFor(""); item.Kind == "Secret" && item.Group == "" && caps != nil && caps.SecretCollection == "disabled-by-policy" && a.listErr == nil && a.list.Items != nil {
		note(lucide.Info(), p.Text3, "Read live with your access. Refresh to see changes.")
	}
	if s := coverageNote(a.list.Coverage, kind); s != "" {
		note(lucide.TriangleAlert(), p.Warning, s)
	}
	if s := narrowedNote(a.list.Coverage); s != "" {
		note(lucide.Info(), p.Info, s)
	}
}

// emptyKindNote explains the kinds whose objects live only for a moment.
var emptyKindNote = map[string]string{
	"UpdateRequest":   "Kyverno creates an UpdateRequest to generate or mutate resources in the background and removes it when done, so an empty list is the usual state.",
	"EphemeralReport": "Kyverno writes EphemeralReports while it evaluates policies and folds them into PolicyReports, so an empty list is the usual state.",
}

func (a *App) rowsEmpty(c *ui.Context, p *palette, item KindItem) {
	kind := strings.ToLower(item.Plural())
	icon, title, detail, copyErr := lucide.Box(), emptyListText(kind, a.list.Coverage, len(a.lst.all) > 0), "", ""
	switch {
	case errorCode(a.listErr) == "list_too_large":
		icon, title = lucide.Layers(), "Too many "+kind+" to show"
		detail = "Choose a namespace or smaller namespace set to load this view.\nRadar limits full table loads to keep the window responsive."
	case a.listErr != nil:
		icon, title, detail = lucide.TriangleAlert(), "Could not list "+kind, a.listErr.Error()
		copyErr = detail
	case len(a.lst.all) == 0:
		detail = firstNonEmpty(emptyKindNote[item.Kind], a.emptyHere(item))
	case listKey(item) == "apps/replicasets" && !a.lst.filter(item).inactive:
		detail = "ReplicaSets with no replicas are hidden. Use Show inactive to list them."
	}
	ui.Column(c).Grow(1).Center().Gap(8).Padding(24).Children(func() {
		display.Empty(c, display.EmptyProps{Icon: icon, Title: title})
		if detail != "" {
			ui.Text(c, detail).FontSize(13).TextColor(p.Text3).Wrap().MaxWidth(520).TextAlign(ui.Center).Selectable()
		}
		if copyErr != "" {
			setCopyBrief(c.Key("copy-error"), copyErr, "Copy error")
		}
	})
}

func (a *App) secretsOff() bool {
	return slices.ContainsFunc(a.list.Coverage.Gaps, func(g resourceapi.Gap) bool { return g.Code == "radar_kind_not_collected" })
}

const (
	pickColumn    = "select"
	compareColumn = "compare"
)

// tableColumns are the columns shown now, with the widths that fill the room.
func (a *App) tableColumns(item KindItem, all []listColumn) []listColumn {
	l := &a.lst
	prefs := a.listPrefs(item)
	f := l.filter(item)
	var cols []listColumn
	for _, col := range all {
		if prefs.visible(col) {
			cols = append(cols, col)
		}
	}
	room := l.width
	if a.cmpMode {
		room -= 40
	}
	if l.picking {
		room -= 40
	}
	keep := func(key string) bool {
		_, filtered := f.columns[key]
		return filtered || prefs.Shown[key] || slices.Contains(prefs.Pinned, key) || a.sort.Column == key || prefs.Widths[key] > 0
	}
	sig := fmt.Sprint(item.ID(), room, l.facets(item).longest, prefs.Widths, prefs.Shown, prefs.Pinned, prefs.Order, prefs.Custom, f.columns, a.sort.Column)
	// While an edge is dragged the table has widths nobody saved yet: the
	// other columns hold still until the user lets go.
	dragging := !sameWidths(a.table.Columns.Widths, prefs.Widths)
	if sig != l.fitted && !(dragging && l.fitted != "") {
		l.widths, l.dropped = fitColumns(cols, room, l.facets(item).longest, prefs.Widths, keep)
		l.fitted = sig
	}
	return slices.DeleteFunc(cols, func(col listColumn) bool { return slices.Contains(l.dropped, col.key) })
}

func sameWidths(a, b map[string]float32) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func (a *App) resourceTable(c *ui.Context, p *palette, item KindItem, rows []Row) {
	l := &a.lst
	// A refusal stands in for rows a refresh before it left behind, as the web's does.
	if reason, ok := a.listRestriction(item); ok && !(a.loading && a.list.Items == nil && a.listErr == nil) {
		a.restrictedState(c, p, item, reason)
		return
	}
	if len(rows) == 0 {
		if a.loading && a.list.Items == nil && a.listErr == nil {
			ui.Column(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			return
		}
		a.rowsEmpty(c, p, item)
		return
	}
	prefs := a.listPrefs(item)
	all := prefs.arranged(listColumns(item, l.printer))
	shown := a.tableColumns(item, all)

	var cols []ui.TableColumn
	if a.cmpMode {
		cols = append(cols, ui.TableColumn{ID: compareColumn, Width: 40, Fixed: true, Frozen: true})
	}
	if l.picking {
		cols = append(cols, ui.TableColumn{ID: pickColumn, Width: 40, Fixed: true, Frozen: true})
	}
	lead := len(cols)
	for _, col := range shown {
		// A column without a width can't stand beside a pinned one.
		width := l.widths[col.key]
		if width <= 0 {
			width = max(col.width, growFloor(col))
		}
		cols = append(cols, ui.TableColumn{
			ID: col.key, Title: cond(col.custom, col.label, strings.ToUpper(col.label)), Width: width, MinWidth: 56,
			Sortable: col.sortable(), Frozen: slices.Contains(prefs.Pinned, col.key),
		})
	}

	a.styleTable(&a.table)
	a.table.HeaderCell = func(cell ui.Element, i int) {
		cell.FontSize(12).LetterSpacing(0.3).PaddingX(10)
		if i < lead {
			if cols[i].ID == pickColumn {
				a.pickAll(c, rows)
			}
			return
		}
		col := shown[i-lead]
		if col.tip != "" {
			cell.Tooltip(col.tip)
		}
		a.headerFilter(c.Key("filter:"+col.key), p, item, col)
	}

	// An object opened from elsewhere has no row chosen yet: mark its row,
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
	a.table.Label = func(i int) string { return rows[i].Name }
	now := time.Now()
	audit := a.topo.audit
	tbl := ui.Table(c, &a.table, cols, len(rows), func(row, i int) {
		r := rows[row]
		if i < lead {
			if cols[i].ID == compareColumn {
				if side := a.comparePickSide(r); side != 0 {
					sideChip(c, side, false, false)
				}
				return
			}
			on := l.picked[r.UID]
			was := on
			choice.Checkbox(c.Key("pick"), &on, "", choice.CheckboxProps{}).Label("Select " + r.Name)
			if on != was {
				l.pick(r.UID, on)
			}
			return
		}
		key := shown[i-lead].key
		badge := audit[item.Group+"|"+item.Kind+"|"+r.Namespace+"|"+r.Name]
		switch {
		case key == colName:
			a.nameCell(c, p, r, badge)
		case key == "containers" && r.squares != nil:
			containerSquares(c, p, r.squares)
		case key == "node" && r.cells[key].filter != "":
			a.nodeCell(c, p, item, r.cells[key].text)
		case key == "endpoints" && listKey(item) == "/services" && badge.high+badge.medium > 0:
			a.drawCell(c, p, badgeCell("No endpoints", cond(badge.high > 0, ToneUnhealthy, ToneDegraded)).tipped(strings.Join(badge.messages, "\n")))
		default:
			a.drawCell(c, p, r.cell(key, now))
		}
	}).Grow(1).Basis(0).MinHeight(0).Label(item.Label)
	if w := tbl.LayoutBounds().W; w > 0 && w != l.width {
		l.width = w
		c.Invalidate()
	} else if w == 0 {
		c.Invalidate()
	}
	if tbl.Changed() {
		a.tableArranged(item, all, shown)
	}
	a.sortClicked(item)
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

// sortClicked keeps the sort a click on a heading chose. The table only ever
// turns a column's order around; the third click goes back to the order the
// kind reads best in.
func (a *App) sortClicked(item KindItem) {
	l := &a.lst
	if a.sort == l.lastSort {
		return
	}
	if l.lastSort.Descending && a.sort.Column == l.lastSort.Column && !a.sort.Descending {
		a.sort = ui.SortOrder{}
	}
	l.lastSort = a.sort
	a.savePrefs(item, func(p *ListPrefs) { p.Sort, p.Desc = a.sort.Column, a.sort.Descending })
}

// tableArranged keeps the widths and the order the user dragged.
func (a *App) tableArranged(item KindItem, all, shown []listColumn) {
	keys := func(cols []listColumn) []string {
		out := make([]string, len(cols))
		for i, c := range cols {
			out[i] = c.key
		}
		return out
	}
	lay := a.table.Columns
	order := slices.DeleteFunc(slices.Clone(lay.Order), func(k string) bool { return k == pickColumn || k == compareColumn })
	prefs := a.listPrefs(item)
	if sameWidths(lay.Widths, prefs.Widths) && len(order) == 0 {
		return
	}
	a.savePrefs(item, func(p *ListPrefs) {
		p.Widths = map[string]float32{}
		for k, w := range lay.Widths {
			p.Widths[k] = w
		}
		if len(order) > 0 && !slices.Equal(order, keys(shown)) {
			p.Order = placeShown(keys(all), order)
		}
	})
}

func (a *App) nameCell(c *ui.Context, p *palette, r Row, badge auditBadge) {
	row := ui.Row(c).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center)
	row.Children(func() {
		name := ui.Text(c, r.Name).FontSize(14).FontWeight(500).TextColor(cond(r.terminating, p.Text3, p.Text)).SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
		if r.terminating {
			name.Strikethrough()
			ui.Text(c, "Terminating").FontSize(11).FontWeight(500).TextColor(p.Error).Background(p.Error.Alpha(0.12)).Padding(1, 6).Radius(4).SingleLine().Shrink(0)
		}
		if n := badge.high + badge.medium; n > 0 {
			color := cond(badge.high > 0, p.Error, p.Warning)
			tip := strings.Join(badge.messages, "\n")
			if len(badge.messages) > 6 {
				tip = fmt.Sprintf("%d audit findings · %d high · %d medium", n, badge.high, badge.medium)
			}
			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Tooltip(tip).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(color)
				ui.Text(c, fmt.Sprint(n)).FontSize(11).TextColor(color)
			})
		}
		if row.Hovered() {
			ui.Box(c.Key("copy")).Shrink(0).Children(func() { setCopyBrief(c, r.Name, "Copy name") })
		}
	})
}

var squareDark = map[string]ui.Color{
	"ready": ui.RGB(0x22, 0xC5, 0x5E), "running": ui.RGB(0xEA, 0xB3, 0x08), "starting": ui.RGB(0xEA, 0xB3, 0x08),
	"waiting": ui.RGB(0xEF, 0x44, 0x44), "terminated": ui.RGB(0xEF, 0x44, 0x44),
}

// containerSquares is one square for each container, the init ones first.
func containerSquares(c *ui.Context, p *palette, sq []podSquare) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		init := false
		for i, s := range sq {
			if init && !s.init {
				ui.Box(c.Key("sep")).Size(1, 12).Background(p.BorderLight)
			}
			init = s.init
			box := ui.Box(c.Key(i)).Size(11, 11).Radius(2.5).Shrink(0).Tooltip(s.tip).Label(strings.ReplaceAll(s.tip, "\n", ", "))
			switch color, known := squareDark[s.state]; {
			case known:
				box.Background(color)
			case s.state == "completed":
				box.Background(p.TextDisabled.Alpha(0.5)).Border(1, p.TextDisabled)
			default:
				box.Border(1, p.TextDisabled).BorderStyle(ui.BorderDashed)
			}
			if s.restarts > 0 {
				box.Border(1.5, p.Alert)
			}
		}
	})
}

func (a *App) nodeCell(c *ui.Context, p *palette, item KindItem, node string) {
	ui.Row(c).MinWidth(0).FillWidth().Children(func() {
		b := ui.ButtonBase(c.Key("node")).Label("Filter pods on " + node).Row().MinWidth(0).Shrink(1).Cursor(ui.CursorPointer).Tooltip("Filter pods on " + node)
		b.Children(func() {
			t := ui.Text(c, node).FontSize(13).TextColor(cond(b.Hovered(), p.AccentText, p.Text2)).SingleLine().TruncateMiddle()
			if b.Hovered() {
				t.Underline().UnderlineOffset(2)
			}
		})
		if b.Clicked() {
			a.lst.filter(item).setColumn("node", columnFilter{values: []string{node}})
		}
	})
}

func (p *palette) ink(k cellInk) ui.Color {
	switch k {
	case inkStrong:
		return p.Text
	case inkDim:
		return p.TextDisabled
	case inkGood:
		return p.Success
	case inkWarn:
		return p.Warning
	case inkBad:
		return p.Error
	case inkAlert:
		return p.Alert
	case inkViolet:
		return hueBadges["violet"][0].fg
	}
	return p.Text2
}

var hueBadges = map[string][2]badgeColors{
	"blue":   tailwindBadge(0xdbeafe, 0x1d4ed8, 0x93c5fd, 0x172554, 0x60a5fa, 0x1d4ed8),
	"violet": tailwindBadge(0xede9fe, 0x6d28d9, 0xc4b5fd, 0x2e1065, 0xa78bfa, 0x6d28d9),
	"orange": tailwindBadge(0xffedd5, 0xc2410c, 0xfdba74, 0x431407, 0xfb923c, 0xc2410c),
	"cyan":   tailwindBadge(0xcffafe, 0x155e75, 0x67e8f9, 0x083344, 0x22d3ee, 0x0e7490),
	"green":  tailwindBadge(0xd1fae5, 0x047857, 0x6ee7b7, 0x022c22, 0x34d399, 0x047857),
}

func hued(c *ui.Context, label, hue string) ui.Element {
	colors := hueBadges[hue][cond(theme.TokensOf(c).Dark, 1, 0)]
	return ui.Text(c, label).FontSize(12).FontWeight(500).LineHeight(20.0/12).Padding(2, 8).Radius(6).
		Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border).SingleLine()
}

// drawCell draws what a column says about a row.
func (a *App) drawCell(c *ui.Context, p *palette, l listCell) {
	if l.bar != nil {
		usageBarView(c, p, *l.bar, l.tip)
		return
	}
	row := ui.Row(c).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center)
	if l.tip != "" {
		row.Tooltip(l.tip)
	}
	row.Children(func() {
		switch {
		case l.tls:
			ui.Icon(c, lucide.Shield()).FontSize(15).TextColor(p.Success)
		case l.badge && l.hue != "":
			hued(c, l.text, l.hue).Shrink(1).MinWidth(0)
		case l.badge:
			webBadge(c, l.text, l.tone).Shrink(1).MinWidth(0)
		default:
			if l.prefix != "" {
				ui.Text(c, l.prefix).FontSize(10).FontWeight(600).TextColor(p.Text3).Background(p.Elevated).Padding(1, 4).Radius(3).SingleLine().Shrink(0)
			}
			text := func() {
				t := ui.Text(c, l.text).FontSize(13).TextColor(p.ink(l.ink)).SingleLine().MinWidth(0).Shrink(1)
				if l.mono {
					t.Font(fontMono).FontSize(12)
				}
				if l.bold {
					t.FontWeight(500)
				}
			}
			if l.below && l.sub != "" {
				ui.Column(c).MinWidth(0).Shrink(1).Children(func() {
					text()
					small(c, l.sub, p.Text3).FontSize(11)
				})
				break
			}
			text()
			if l.sub != "" {
				small(c, l.sub, p.Text3).MinWidth(0).Shrink(2)
			}
		}
		if len(l.warn) > 0 {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.ink(l.warnIn)).Shrink(0).Tooltip(strings.Join(l.warn, ", ")).Label(strings.Join(l.warn, ", "))
		}
	})
}

func usageBarView(c *ui.Context, p *palette, b usageBar, tip string) {
	green, yellow, red := ui.RGB(0x22, 0xC5, 0x5E), ui.RGB(0xEA, 0xB3, 0x08), ui.RGB(0xEF, 0x44, 0x44)
	color := green
	switch b.scheme {
	case barCount:
		color = cond(b.pct > 90, yellow, ui.RGB(0x3B, 0x82, 0xF6))
	case barQuiet:
		color = cond(b.pct >= 90, ui.RGB(0xF5, 0x9E, 0x0B), ui.RGB(0x34, 0xD3, 0x99))
	default:
		if b.pct > 85 {
			color = red
		} else if b.pct > 60 {
			color = yellow
		}
	}
	col := ui.Column(c).FillWidth().MinWidth(0).Gap(2)
	if tip != "" {
		col.Tooltip(tip)
	}
	col.Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			mono(c, b.used+" / "+b.total, p.Text2).Grow(1).MinWidth(0)
			mono(c, fmt.Sprintf("%.0f%%", b.pct), p.Text3).FontSize(10).Shrink(0)
		})
		ui.Box(c).Height(6).FillWidth().Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, p.Elevated, r.H/2)
			fill := r
			fill.W = r.W * float32(min(max(b.pct, 0), 100)) / 100
			if fill.W > 0 {
				pt.Fill(fill, color, min(r.H/2, fill.W/2))
			}
			if b.marker > 0 && b.marker <= 100 {
				x := min(max(r.X+r.W*float32(b.marker)/100-1, r.X), r.X+r.W-2)
				pt.Fill(ui.Rect{X: x, Y: r.Y - 2, W: 2, H: r.H + 4}, p.Text.Alpha(0.85), 1)
			}
		})
	})
}

// headerFilter is the button in a heading that filters by the column's
// values, where there are few enough to choose from.
func (a *App) headerFilter(c *ui.Context, p *palette, item KindItem, col listColumn) {
	l := &a.lst
	f := l.filter(item)
	cf, on := f.columns[col.key]
	opts := l.facets(item).columns(l.all, col.key)
	if !on && !filterableBy(col.key, len(opts)) {
		return
	}
	if l.filterOpen == nil {
		l.filterOpen = map[string]*bool{}
	}
	open := l.filterOpen[col.key]
	if open == nil {
		open = new(bool)
		l.filterOpen[col.key] = open
	}
	b := ui.ButtonBase(c).Label("Filter by " + col.label).Row().Gap(2).Padding(3).Radius(4).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
	color := p.TextDisabled
	switch {
	case on:
		b.Background(p.Accent.Alpha(0.15))
		color = p.AccentText
	case b.Hovered() || *open:
		b.Background(p.Hover)
		color = p.Text
	}
	b.Children(func() {
		ui.Icon(c, lucide.Funnel()).FontSize(12).TextColor(color)
		if on {
			ui.Text(c, fmt.Sprint(len(cf.values))).FontSize(10).TextColor(color)
		}
	})
	if b.Clicked() {
		*open = !*open
		l.filterQuery, l.excludeNext = "", cf.exclude
	}
	if !*open {
		return
	}
	ui.PopoverBase(c.Key("panel"), b, open, func(panel ui.Element) {
		popupPanel(panel, p, 300, "Filter by "+col.label).Children(func() {
			ui.Row(c).Padding(8, 8, 4, 8).Gap(4).AlignItems(ui.Center).Children(func() {
				for _, m := range []struct {
					label   string
					exclude bool
				}{{"Include", false}, {"Exclude", true}} {
					t := ui.ButtonBase(c.Key(m.label)).Label(m.label).Padding(4, 10).Radius(6).Cursor(ui.CursorPointer).AccessSelected(cf.exclude == m.exclude)
					if cf.exclude == m.exclude {
						t.Background(p.SelectionStrong)
					}
					t.Children(func() { small(c, m.label, cond(cf.exclude == m.exclude, p.AccentText, p.Text2)) })
					if t.Clicked() {
						cf.exclude = m.exclude
						// Which way the filter works is kept with its
						// values, so a filter without any keeps neither.
						if len(cf.values) > 0 {
							f.setColumn(col.key, cf)
						} else {
							l.excludeNext = m.exclude
						}
					}
				}
			})
			if len(cf.values) == 0 {
				cf.exclude = l.excludeNext
			}
			if len(opts) > 5 {
				ui.Box(c).Padding(4, 8).Children(func() {
					field.SearchBar(c, &l.filterQuery, field.SearchBarProps{Placeholder: "Search values...", Size: theme.Small})
				})
			}
			picks := slices.Clone(cf.values)
			a.optionList(c, p, opts, &picks, &l.filterQuery, "No matches")
			if !slices.Equal(picks, cf.values) {
				f.setColumn(col.key, columnFilter{values: picks, exclude: cf.exclude})
			}
			ui.Row(c).Padding(4, 8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				if on && quietButton(c.Key("clear"), "Clear", 12, p.Text2, p.Text) {
					f.setColumn(col.key, columnFilter{})
				}
				// The namespace picker holds for every page; a filter holds
				// for this table.
				if col.key == colNamespace && on && !cf.exclude && a.ns.scope != nil && !a.ns.scope.CacheScoped &&
					quietButton(c.Key("everywhere"), "Apply to all sections", 12, p.AccentText, p.Text) {
					picks := slices.Clone(cf.values)
					f.setColumn(col.key, columnFilter{})
					*open = false
					a.setNamespaces(picks)
				}
				ui.Box(c).Grow(1)
				if quietButton(c.Key("done"), "Done", 12, p.Text2, p.Text) {
					*open = false
				}
			})
		})
	})
}

// columnPicker chooses the columns, pins them and adds labels and
// annotations as columns.
func (a *App) columnPicker(c *ui.Context, p *palette, item KindItem) {
	l := &a.lst
	prefs := a.listPrefs(item)
	tip := "Configure columns"
	if n := len(l.dropped); n > 0 {
		tip += fmt.Sprintf(" · %d hidden to fit", n)
	}
	b := toolIcon(c, p, lucide.Columns3(), "Configure columns", tip, l.colsOpen)
	if b.Clicked() {
		l.colsOpen = !l.colsOpen
		l.addOpen = false
	}
	if !l.colsOpen {
		return
	}
	ui.PopoverBase(c.Key("panel"), b, &l.colsOpen, func(panel ui.Element) {
		popupPanel(panel, p, 320, "Columns").Children(func() {
			ui.Row(c).Padding(6, 8, 6, 12).Gap(4).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, "COLUMNS").FontSize(12).FontWeight(500).TextColor(p.Text2).Grow(1)
				if len(prefs.Widths) > 0 && quietButton(c.Key("widths"), "Reset widths", 12, p.Text3, p.Text) {
					a.savePrefs(item, func(p *ListPrefs) { p.Widths = nil })
					a.layColumns(item)
				}
				if quietButton(c.Key("reset"), "Reset", 12, p.Text3, p.Text) {
					a.savePrefs(item, func(p *ListPrefs) { *p = ListPrefs{Sort: p.Sort, Desc: p.Desc} })
					a.layColumns(item)
				}
			})
			ui.Scroll(c).MaxHeight(380).Children(func() {
				ui.Column(c).Padding(4).Children(func() {
					for _, col := range prefs.arranged(listColumns(item, l.printer)) {
						a.columnRow(c.Key(col.key), p, item, prefs, col)
					}
				})
			})
			ui.Column(c).Padding(8).Gap(6).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				small(c, "Pinned columns stay visible as you scroll.", p.Text3)
				a.addColumn(c, p, item)
			})
		})
	})
}

func (a *App) columnRow(c *ui.Context, p *palette, item KindItem, prefs ListPrefs, col listColumn) {
	l := &a.lst
	ui.Row(c).Padding(2, 4).Gap(4).AlignItems(ui.Center).Radius(4).Children(func() {
		on := prefs.visible(col)
		was := on
		ui.Row(c).Grow(1).MinWidth(0).Padding(4).Children(func() {
			label := col.label
			if slices.Contains(l.dropped, col.key) {
				label += " (hidden to fit)"
			}
			choice.Checkbox(c.Key("on"), &on, label, choice.CheckboxProps{}).Disabled(col.key == colName)
		})
		if on != was && col.key != colName {
			a.savePrefs(item, func(p *ListPrefs) {
				if p.Shown == nil {
					p.Shown = map[string]bool{}
				}
				p.Shown[col.key] = on
				if on == !col.hidden && !slices.Contains(l.dropped, col.key) {
					delete(p.Shown, col.key)
				}
			})
		} else if slices.Contains(l.dropped, col.key) && quietButton(c.Key("keep"), "Show", 12, p.AccentText, p.Text) {
			a.savePrefs(item, func(p *ListPrefs) {
				if p.Shown == nil {
					p.Shown = map[string]bool{}
				}
				p.Shown[col.key] = true
			})
		}
		if col.custom && a.smallIcon(c.Key("remove"), lucide.Trash2(), "Remove "+col.label, p.Text3) {
			a.savePrefs(item, func(p *ListPrefs) {
				p.Custom = slices.DeleteFunc(p.Custom, func(cc customColumn) bool { return cc.id() == col.key })
				p.Pinned = slices.DeleteFunc(p.Pinned, func(k string) bool { return k == col.key })
			})
			l.filter(item).setColumn(col.key, columnFilter{})
		}
		pinned := slices.Contains(prefs.Pinned, col.key)
		if on && a.smallIcon(c.Key("pin"), cond(pinned, lucide.PinOff(), lucide.Pin()), cond(pinned, "Unpin ", "Pin ")+col.label, cond(pinned, p.AccentText, p.Text3)) {
			a.savePrefs(item, func(p *ListPrefs) { p.Pinned = toggled(p.Pinned, col.key) })
			a.layColumns(item)
		}
	})
}

func (a *App) addColumn(c *ui.Context, p *palette, item KindItem) {
	l := &a.lst
	if !l.addOpen {
		ui.Row(c).Children(func() {
			if homeLink(c, "Add label/annotation key…", 12, p.AccentText).Clicked() {
				l.addOpen, l.addKey = true, ""
			}
		})
		return
	}
	add := func(cc customColumn) {
		a.savePrefs(item, func(p *ListPrefs) {
			if !slices.Contains(p.Custom, cc) {
				p.Custom = append(p.Custom, cc)
			}
		})
		l.addOpen = false
	}
	ui.Row(c).Gap(4).Children(func() {
		for _, m := range []struct {
			label string
			ann   bool
		}{{"Label", false}, {"Annotation", true}} {
			b := ui.ButtonBase(c.Key(m.label)).Label(m.label).Padding(4, 10).Radius(6).Cursor(ui.CursorPointer).AccessSelected(l.addAnnotation == m.ann)
			if l.addAnnotation == m.ann {
				b.Background(p.SelectionStrong)
			}
			b.Children(func() { small(c, m.label, cond(l.addAnnotation == m.ann, p.AccentText, p.Text2)) })
			if b.Clicked() {
				l.addAnnotation = m.ann
			}
		}
	})
	in := field.Input(c.Key("key"), &l.addKey, field.InputProps{Size: theme.Small, Placeholder: "app.kubernetes.io/name"}).Label("Key")
	key := strings.TrimSpace(l.addKey)
	if in.Submitted() && key != "" {
		add(customColumn{Annotation: l.addAnnotation, Key: key})
		return
	}
	// The keys the rows have, to choose rather than type.
	keys := l.facets(item).keys(l.all, l.addAnnotation)
	n := 0
	for _, o := range keys {
		if n == 6 {
			break
		}
		if key != "" && !strings.Contains(strings.ToLower(o.value), strings.ToLower(key)) {
			continue
		}
		n++
		if menuRow(c.Key("k:"+o.value), p, fmt.Sprintf("%s (%d)", o.value, o.n), false) {
			add(customColumn{Annotation: l.addAnnotation, Key: o.value})
		}
	}
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
			l.addOpen = false
		}
		if a.settingsButton(c.Key("add"), "Add", setBrand, key == "") {
			add(customColumn{Annotation: l.addAnnotation, Key: key})
		}
	})
}
