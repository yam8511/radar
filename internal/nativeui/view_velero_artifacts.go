package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
)

// What a run recorded and logged, read from the object storage through a
// DownloadRequest (web/src/components/velero/VeleroRunArtifacts.tsx). A tab,
// filter or search is the user's request; nothing here is read on a timer.

type vlObjContents struct {
	Groups []struct {
		Kind    string `json:"kind"`
		Count   int    `json:"count"`
		Matched int    `json:"matched"`
		Items   []struct {
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
			Action    string `json:"action"`
		} `json:"items"`
	} `json:"groups"`
	Total      int            `json:"total"`
	Matched    int            `json:"matched"`
	Namespaces []string       `json:"namespaces"`
	Actions    map[string]int `json:"actions"`
	Truncated  bool           `json:"truncated"`
}

type vlObjContentsView struct {
	text, q, action, namespace string
	read                       loaded[vlObjContents]
}

var (
	vlObjActions      = []string{"", "failed", "warned", "created", "updated", "skipped"}
	vlObjActionLabels = map[string]string{"": "All actions", "failed": "Failed", "warned": "With warnings", "created": "Created", "updated": "Updated", "skipped": "Skipped"}
	vlObjActionTones  = map[string]Tone{"failed": ToneUnhealthy, "warned": ToneDegraded}
)

func (a *App) readVeleroContents(d *detailState) {
	v := &a.veleroObj(d).contents
	path, q := vlOpPath(veleroPlural(d.item), d.namespace, d.name, "contents"), url.Values{"q": {v.q}, "action": {v.action}, "namespace": {v.namespace}}
	load(a, &v.read, func(ctx context.Context) (vlObjContents, error) {
		var out vlObjContents
		err := a.client.send(ctx, http.MethodPost, path, q, nil, &out)
		return out, err
	})
}

// vlObjForget drops an answer to other filters, so it is never shown as this
// one's.
func vlObjForget[T any](l *loaded[T]) {
	var none T
	l.data, l.ok, l.err = none, false, nil
}

func (a *App) veleroContentsTab(f *vlObjFlow, d *detailState, o *vlObject) {
	p, v, restore := f.p, &o.contents, d.item.Kind == "Restore"
	data := v.read.data
	again := func() {
		vlObjForget(&v.read)
		o.rows.ScrollTo(0, ui.Start)
		a.readVeleroContents(d)
	}
	f.add("filter", func(c *ui.Context) {
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			in := field.Input(c.Key("text"), &v.text, field.InputProps{Placeholder: "Kind, namespace or name"}).Label("Filter contents").Width(256)
			if (a.settingsButton(c.Key("search"), "Search", setSecondary, false) || in.Submitted()) && v.q != v.text {
				v.q = v.text
				again()
			}
			opts := []field.SelectOption{{Value: "", Label: "All namespaces"}}
			names := data.Namespaces
			if !v.read.ok && v.namespace != "" {
				names = []string{v.namespace}
			}
			for _, ns := range names {
				opts = append(opts, field.SelectOption{Value: ns, Label: ns})
			}
			before := v.namespace
			ui.Box(c.Key("namespace")).Width(220).Children(func() {
				field.Select(c, &v.namespace, field.SelectProps{Options: opts}).Label("Contents namespace").FillWidth()
			})
			if v.namespace != before {
				again()
			}
		})
	})
	if restore {
		a.vlObjActionFilter(f, v, again)
	}
	a.vlObjArtifactError(f, "error", v.read.err, v.read.ok, func() { a.readVeleroContents(d) })
	if !v.read.ok {
		if v.read.err == nil {
			f.text("loading", "Loading contents…")
		}
		return
	}
	f.text("totals", plural(data.Total, "item", "items")+" · "+plural(len(data.Namespaces), "namespace", "namespaces")+" · "+plural(data.Matched, "matching item", "matching items"))
	if restore && data.Actions["failed"]+data.Actions["warned"] > 0 {
		f.note("failed-means", "Velero records an item as failed when any warning or error was reported for it. "+
			cond(data.Actions["warned"] > 0, "This restore finished with no errors, so those items read With warnings. ", "")+
			"These counts are items; the restore’s warning count is Velero’s messages, and the Log counts log lines, so the three can differ.")
	}
	if data.Truncated {
		f.notice("cut", "Showing the first 5,000 matching items. Counts and filters cover the whole file.")
	}
	if data.Matched == 0 {
		f.notice("none", cond(data.Total == 0, "Velero recorded no items in this run.", "No contents match these filters."))
	}
	cols := []pgScreenCol{{title: "Namespace", width: 200}, {title: "Name", share: 1}}
	if restore {
		cols = append(cols, pgScreenCol{title: "Action", width: 150})
	}
	for _, g := range data.Groups {
		if g.Matched == 0 {
			continue
		}
		f.table(vlObjTable{key: "kind:" + g.Kind, title: g.Kind, sub: fmt.Sprintf("%d total · %d matching", g.Count, g.Matched), cols: cols, rows: len(g.Items),
			empty:  "Matching items omitted by the row limit. Narrow the filters to see them.",
			rowKey: func(i int) string { return fmt.Sprintf("%d", i) },
			cells: func(c *ui.Context, i int) []func() {
				it := g.Items[i]
				cells := []func(){
					func() { pgScreenText(c, orDefault(it.Namespace, "Cluster-scoped"), p.Text) },
					func() { pgHACode(c, it.Name, p.Text).Selectable() },
				}
				if restore {
					cells = append(cells, func() {
						if it.Action == "" {
							pgScreenText(c, "Not recorded", p.Text)
							return
						}
						webBadge(c, orDefault(vlObjActionLabels[it.Action], it.Action), vlObjActionTones[it.Action])
					})
				}
				return cells
			},
		})
	}
}

func (a *App) vlObjActionFilter(f *vlObjFlow, v *vlObjContentsView, again func()) {
	f.add("actions", func(c *ui.Context) {
		var ids, labels, counts []string
		sel := 0
		for _, id := range vlObjActions {
			if id == "warned" && v.read.data.Actions[id] == 0 && v.action != id {
				continue
			}
			if id == v.action {
				sel = len(ids)
			}
			n := v.read.data.Actions[id]
			if id == "" {
				n = v.read.data.Total
			}
			ids, labels, counts = append(ids, id), append(labels, vlObjActionLabels[id]), append(counts, cond(v.read.ok, fmt.Sprint(n), ""))
		}
		ui.Row(c).Children(func() {
			if a.segments(c, labels, counts, &sel) {
				v.action = ids[sel]
				again()
			}
		})
	})
}

// --- Log ---

type vlObjLog struct {
	Lines []struct {
		Number int    `json:"number"`
		Level  string `json:"level"`
		Text   string `json:"text"`
	} `json:"lines"`
	Counts       map[string]int `json:"counts"`
	Matched      int            `json:"matched"`
	Truncated    bool           `json:"truncated"`
	Partial      bool           `json:"partial"`
	DecodedBytes int64          `json:"decodedBytes"`
	Limit        string         `json:"limit"`
	Levels       []string       `json:"levels"`
}

type vlObjLogView struct {
	text, q string
	// chosen is "" until the user picks levels: the server then chooses, so a
	// run with errors or warnings opens on them in one download.
	chosen string
	wrap   bool
	read   loaded[vlObjLog]
}

var vlObjLevels = []string{"error", "warning", "info", "debug", "other"}

func (v *vlObjLogView) levels() string {
	switch v.chosen {
	case "":
		return "auto"
	case "all":
		return strings.Join(vlObjLevels, ",")
	case "problems":
		return "error,warning"
	}
	return v.chosen
}

// selected is the levels shown, as the server chose them when the user did not.
func (v *vlObjLogView) selected() string {
	return orDefault(v.chosen, cond(slices.Contains(v.read.data.Levels, "info"), "all", "problems"))
}

func (a *App) readVeleroLog(d *detailState) {
	v := &a.veleroObj(d).log
	path, q := vlOpPath(veleroPlural(d.item), d.namespace, d.name, "log"), url.Values{"levels": {v.levels()}, "q": {v.q}}
	load(a, &v.read, func(ctx context.Context) (vlObjLog, error) {
		var out vlObjLog
		err := a.client.send(ctx, http.MethodPost, path, q, nil, &out)
		return out, err
	})
}

func (a *App) veleroLogTab(f *vlObjFlow, d *detailState, o *vlObject) {
	p, v := f.p, &o.log
	data := v.read.data
	again := func() {
		vlObjForget(&v.read)
		o.rows.ScrollTo(0, ui.Start)
		a.readVeleroLog(d)
	}
	f.add("levels", func(c *ui.Context) {
		ids := append([]string{"problems"}, vlObjLevels...)
		labels, counts := []string{"Errors + warnings"}, []string{""}
		for _, l := range vlObjLevels {
			labels = append(labels, vlObjCapital(l))
			counts = append(counts, cond(v.read.ok, cond(data.Partial, "≥", "")+fmt.Sprint(data.Counts[l]), ""))
		}
		sel := slices.Index(ids, v.selected())
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			if a.segments(c.Key("segments"), labels, counts, &sel) {
				v.chosen = ids[sel]
				again()
			}
			if a.settingsButton(c.Key("all"), "Show all levels", setSecondary, v.selected() == "all") && v.chosen != "all" {
				v.chosen = "all"
				again()
			}
		})
	})
	f.add("search", func(c *ui.Context) {
		ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
			in := field.Input(c.Key("text"), &v.text, field.InputProps{Placeholder: "Search log text"}).Label("Search log").Width(256)
			if (a.settingsButton(c.Key("search"), "Search", setSecondary, false) || in.Submitted()) && v.q != v.text {
				v.q = v.text
				again()
			}
			choice.Checkbox(c.Key("wrap"), &v.wrap, "Wrap lines", choice.CheckboxProps{})
		})
	})
	a.vlObjArtifactError(f, "error", v.read.err, v.read.ok, func() { a.readVeleroLog(d) })
	if !v.read.ok && v.read.err == nil {
		f.text("loading", "Loading log…")
	}
	if data.Partial {
		f.notice("partial", fmt.Sprintf("Counts and search cover the first %.2f MiB of decoded log (%s). Later lines were not read.", float64(data.DecodedBytes)/(1<<20), data.Limit))
	}
	if d.item.Kind == "Restore" {
		f.note("after", "Velero stores a restore’s log when its main pass ends. Failures it records after that, such as failed post-restore hooks, are in the Overview’s messages, not here.")
	}
	if data.Truncated {
		f.notice("cut", "Showing the first "+plural(len(data.Lines), "matching line", "matching lines")+". Counts and search cover "+cond(data.Partial, "the decoded prefix", "the whole log")+".")
	}
	if !v.read.ok {
		return
	}
	f.table(vlObjTable{key: "log", title: "Run log", sub: fmt.Sprintf("%d matching lines", data.Matched), rows: len(data.Lines),
		cols:   []pgScreenCol{{title: "Line", width: 80}, {title: "Level", width: 100}, {title: "Text", share: 1}},
		empty:  cond(data.Partial, "No matching log lines in the decoded prefix.", "No matching log lines. Try another level or search."),
		rowKey: func(i int) string { return fmt.Sprint(data.Lines[i].Number) },
		cells: func(c *ui.Context, i int) []func() {
			l := data.Lines[i]
			return []func(){
				func() { pgScreenText(c, fmt.Sprint(l.Number), p.Text) },
				func() {
					webBadge(c, l.Level, map[string]Tone{"error": ToneUnhealthy, "warning": ToneDegraded}[l.Level])
				},
				func() {
					if v.wrap {
						pgHACode(c, l.Text, p.Text).Selectable()
						return
					}
					ui.ScrollHorizontal(c).AlignSelf(ui.Stretch).MinWidth(0).Children(func() {
						ui.Text(c, l.Text).Font(fontMono).FontSize(12).TextColor(p.Text).SingleLine().Shrink(0).Selectable()
					})
				},
			}
		},
	})
}
