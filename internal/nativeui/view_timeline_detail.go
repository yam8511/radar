package nativeui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The drawer under the Timeline: the event chosen, with the others of its
// marker or what else happened around it, and what an update changed.

const (
	detailMinH   = 240
	detailMaxPer = 0.8
	detailRailW  = 288
)

func (a *App) timelineDetail(c *ui.Context, tv *timelineView, p *palette) {
	if tv.selected == "" || tv.list {
		return
	}
	i, e := tv.chosen()
	if e == nil {
		tv.closeEvent()
		return
	}
	_, window := c.Size()
	limit := window * detailMaxPer
	h := min(max(tv.detailH, detailMinH), max(limit, detailMinH))
	dark := a.shell.dark
	ui.Column(c).Height(h).Shrink(0).Background(p.Surface).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderLight).Label("Event details").Children(func() {
		a.eventHeader(c.Key("head"), tv, p, e, i)
		ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.detailRail(c.Key("rail"), tv, p, dark)
			ui.Scroll(c.Key("body:" + e.ID)).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Column(c).Padding(14, 16).Gap(10).Children(func() { a.eventFacts(c, tv, p, e) })
			})
		})
		grip := ui.Box(c.Key("resize")).Absolute().Left(0).Top(0).Right(0).Height(5).Cursor(ui.CursorResizeNS).Label("Resize event details")
		if grip.Hovered() || tv.resizing {
			grip.Background(p.Accent.Alpha(0.5))
		}
		_, dy, held := grip.Dragged()
		if held && !tv.resizing {
			tv.dragTo = h
		}
		if held {
			tv.dragTo -= dy
			tv.detailH = min(max(tv.dragTo, detailMinH), limit)
		}
		tv.resizing = held
	})
}

func (a *App) eventHeader(c *ui.Context, tv *timelineView, p *palette, e *TimelineEvent, i int) {
	ui.Row(c).Shrink(0).Height(40).Padding(0, 12, 0, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		eventGlyph(ui.Box(c), a.shell.dark, p, e, 12)
		ui.Text(c, e.breakdownLabel()).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine().Shrink(0)
		ui.Text(c, e.Kind).Font(fontMono).FontSize(10).TextColor(p.Text2).Padding(1, 5).Radius(4).Border(1, p.Border).Shrink(0)
		ui.Text(c, e.Name).Font(fontMono).FontSize(13).TextColor(p.Text).TruncateMiddle().Shrink(1).MinWidth(0)
		if e.Namespace != "" {
			ui.Text(c, "in "+e.Namespace).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
		}
		ui.Text(c, e.Timestamp.Local().Format("Jan 2, 2006 15:04:05")).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
		if n := len(tv.members); n > 1 {
			ui.Text(c, fmt.Sprintf("%d events", n)).FontSize(11).FontWeight(500).TextColor(p.AccentText).Padding(1, 7).Radius(999).Background(p.AccentMuted).Shrink(0)
		}
		ui.Box(c).Grow(1)
		if len(tv.listed) > 1 {
			if a.iconButton(c.Key("prev"), lucide.ChevronLeft(), "Previous event", p.Text3) {
				tv.step(-1)
			}
			ui.Text(c, fmt.Sprintf("%d of %d", i+1, len(tv.listed))).FontSize(12).TextColor(p.Text3).FontFeatures("tnum").Shrink(0)
			if a.iconButton(c.Key("next"), lucide.ChevronRight(), "Next event", p.Text3) {
				tv.step(1)
			}
		}
		if a.iconButton(c.Key("close"), lucide.X(), "Close (Esc)", p.Text3) {
			tv.closeEvent()
		}
	})
}

func (a *App) detailRail(c *ui.Context, tv *timelineView, p *palette, dark bool) {
	ui.Scroll(c).Width(detailRailW).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Column(c).Padding(6).Gap(1).Children(func() {
			for i, e := range tv.listed {
				if i == 1 && len(tv.members) == 1 {
					menuCaption(c, p, "WITHIN ±15 MIN")
				}
				b := ui.ButtonBase(c.Key(e.ID)).Label(e.breakdownLabel()+" "+e.Name).Row().FillWidth().Gap(8).Padding(5, 8).Radius(4).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				switch {
				case e.ID == tv.selected:
					b.Background(p.Selection)
				case b.Hovered():
					b.Background(p.Hover)
				}
				b.Children(func() {
					eventGlyph(ui.Box(c), dark, p, e, 10)
					ui.Text(c, e.breakdownLabel()).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().Shrink(0)
					ui.Text(c, e.Name).Font(fontMono).FontSize(11).TextColor(p.Text3).TruncateMiddle().Grow(1).Basis(0).MinWidth(0)
					ui.Text(c, e.Timestamp.Local().Format("15:04:05")).FontSize(11).TextColor(p.Text3).FontFeatures("tnum").Shrink(0)
				})
				if b.Clicked() {
					tv.selected = e.ID
				}
			}
		})
	})
}

func (a *App) eventFacts(c *ui.Context, tv *timelineView, p *palette, e *TimelineEvent) {
	fact := func(label string, value func()) {
		ui.Row(c.Key(label)).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Text(c, label).FontSize(12).TextColor(p.Text3).Width(72).Shrink(0)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Grow(1).Basis(0).MinWidth(0).Children(value)
		})
	}
	fact("Reason", func() {
		ui.Text(c, e.breakdownLabel()).FontSize(13).FontWeight(500).TextColor(p.Text)
		if e.change() && e.Reason != "" && !e.problematic() {
			ui.Text(c, e.Reason).FontSize(12).TextColor(p.Text3)
		}
		if !e.change() && e.EventType != "" {
			ui.Text(c, e.EventType).FontSize(11).TextColor(p.Text2).Padding(1, 6).Radius(4).Background(p.Elevated)
		}
		if e.Count > 1 {
			ui.Text(c, fmt.Sprintf("×%d", e.Count)).FontSize(12).TextColor(p.Text3)
		}
	})
	fact("Resource", func() {
		label := e.Kind + " " + cond(e.Namespace != "", e.Namespace+"/", "") + e.Name
		if group, ok := tv.eventTarget(e); ok {
			if inlineLink(c.Key("open"), p, label) {
				a.openRef(e.Kind, group, e.Namespace, e.Name)
			}
			return
		}
		ui.Text(c, label).FontSize(13).TextColor(p.Text)
	})
	fact("Time", func() {
		ui.Text(c, e.Timestamp.Local().Format("Jan 2, 2006 15:04:05")+" · "+ago(e.Timestamp)).FontSize(13).TextColor(p.Text)
		if e.historical() {
			ui.Text(c, "from metadata").FontSize(11).TextColor(p.Text3)
		}
	})
	if e.HealthState != "" && e.HealthState != "unknown" {
		fact("Health", func() { healthBadge(c, a.shell.dark, e.HealthState) })
	}
	if e.Message != "" {
		ui.Text(c, e.Message).FontSize(13).TextColor(p.Text2).Wrap().Selectable()
	}
	if e.Diff != nil {
		a.diffView(c.Key("diff"), p, e.Diff)
	}
}

func healthBadge(c *ui.Context, dark bool, health string) {
	tone := map[string]Tone{"healthy": ToneHealthy, "degraded": ToneDegraded, "unhealthy": ToneUnhealthy}[health]
	b := statusBadges[tone][cond(dark, 1, 0)]
	ui.Text(c, health).FontSize(11).FontWeight(500).TextColor(b.fg).Padding(1, 7).Radius(4).Background(b.bg).Border(1, b.border).Shrink(0)
}

// diffRow is a line of a diff: a field, or the keys of a map that came and
// went, which Radar records without their values.
type diffRow struct {
	path     string
	old, new any
	keys     map[string][]string
	running  *timelineCodeChange
}

var keyListPath = regexp.MustCompile(`^(.+) \((added|removed|modified|reordered) keys\)$`)

func diffRows(d *eventDiff) []diffRow {
	var rows []diffRow
	at := map[string]int{}
	for _, f := range d.Fields {
		if ch, ok := parseRunningCodeField(f.Path, f.OldValue, f.NewValue); ok {
			rows = append(rows, diffRow{path: f.Path, running: &ch})
			continue
		}
		m := keyListPath.FindStringSubmatch(f.Path)
		gone, ok := stringList(f.OldValue)
		come, ok2 := stringList(f.NewValue)
		if m == nil || !ok || !ok2 {
			rows = append(rows, diffRow{path: f.Path, old: f.OldValue, new: f.NewValue})
			continue
		}
		i, seen := at[m[1]]
		if !seen {
			i = len(rows)
			at[m[1]] = i
			rows = append(rows, diffRow{path: m[1], keys: map[string][]string{}})
		}
		for _, k := range append(gone, come...) {
			if !slices.Contains(rows[i].keys[m[2]], k) {
				rows[i].keys[m[2]] = append(rows[i].keys[m[2]], k)
			}
		}
	}
	for _, r := range rows {
		if moved := r.keys["reordered"]; len(moved) > 0 {
			r.keys["modified"] = slices.DeleteFunc(r.keys["modified"], func(k string) bool { return slices.Contains(moved, k) })
		}
	}
	return rows
}

func stringList(v any) ([]string, bool) {
	if v == nil {
		return nil, true
	}
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, x := range list {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// hiddenValue says what happened to a value Radar does not show, "" for one it
// does.
func (r diffRow) hiddenValue() string {
	const hidden, set = "(value hidden)", "(set)"
	switch {
	case (r.old == any(hidden) && r.new == any(hidden)) || (r.old == any("changed") && r.new == any("changed")):
		return "Changed"
	case r.old == nil && r.new == any(set):
		return "Set"
	case r.old == any(set) && r.new == nil:
		return "Removed"
	}
	return ""
}

func (r diffRow) keyChanges() string {
	var parts []string
	for _, k := range [][2]string{{"modified", "keys changed"}, {"reordered", "order changed"}, {"added", "added"}, {"removed", "removed"}} {
		if keys := r.keys[k[0]]; len(keys) > 0 {
			parts = append(parts, k[1]+": "+strings.Join(keys, ", "))
		}
	}
	return strings.Join(parts, " · ")
}

func diffValue(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case string:
		return v
	case map[string]any, []any:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		if s := []rune(string(b)); len(s) > 100 {
			return string(s[:97]) + "..."
		}
		return string(b)
	case float64:
		// JSON numbers print as they were written, without an exponent.
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(b)
	}
	return fmt.Sprint(v)
}

func (a *App) diffView(c *ui.Context, p *palette, d *eventDiff) {
	rows := diffRows(d)
	if len(rows) == 0 {
		return
	}
	ui.Column(c).Gap(6).Children(func() {
		if d.Summary != "" {
			ui.Text(c, d.Summary).FontSize(13).TextColor(p.Text2).Wrap()
		}
		for i, r := range rows {
			if r.running != nil {
				ui.Box(c.Key(i)).Children(func() { runningCodeRow(c, p, *r.running) })
				continue
			}
			ui.Column(c.Key(i)).Padding(6, 12).Gap(3).Radius(4).Border(1, p.Border).Background(p.Surface.Alpha(0.5)).Children(func() {
				ui.Text(c, r.path).Font(fontMono).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
				value := func(s string, color ui.Color) ui.Element {
					return ui.Text(c, s).FontSize(13).TextColor(color).Wrap().Shrink(1).MinWidth(0).Selectable()
				}
				hidden := r.hiddenValue()
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					icon := func(s *ui.SVG, color ui.Color) { ui.Icon(c, s).FontSize(13).TextColor(color).Shrink(0) }
					switch {
					case r.keys != nil:
						value(r.keyChanges(), p.Text2)
					case hidden != "":
						icon(map[string]*ui.SVG{"Set": lucide.Plus(), "Removed": lucide.Minus(), "Changed": lucide.RefreshCw()}[hidden], p.Text2)
						value(hidden, p.Text2)
						ui.Row(c).Gap(4).Padding(1, 8).Radius(999).AlignItems(ui.Center).Background(p.Elevated).Shrink(0).Children(func() {
							ui.Icon(c, lucide.EyeOff()).FontSize(11).TextColor(p.Text3)
							ui.Text(c, "value hidden").FontSize(11).TextColor(p.Text3)
						})
					case r.old == nil:
						icon(lucide.Plus(), p.Success)
						value(diffValue(r.new), p.Success)
					case r.new == nil:
						icon(lucide.Minus(), p.Error)
						value(diffValue(r.old), p.Error).Strikethrough()
					default:
						value(diffValue(r.old), p.Error).Strikethrough()
						icon(lucide.ArrowRight(), p.Text3)
						value(diffValue(r.new), p.Success)
					}
				})
			})
		}
	})
}
