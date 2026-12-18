package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// appCodeRow is one recorded code change of the app's workloads.
type appCodeRow struct {
	key      string
	at       time.Time
	workload string
	wkey     string
	change   appCodeChange
}

// appWorkloadCodeChanges is appCodeChangesFromEvents: the recorded code
// changes of the given workloads, newest first.
func appWorkloadCodeChanges(events []*TimelineEvent, ws []appWorkload) []appCodeRow {
	wanted := map[string]bool{}
	for _, w := range ws {
		wanted[strings.ToLower(w.Group)+"/"+strings.ToLower(w.Kind)+"/"+w.Namespace+"/"+w.Name] = true
	}
	var out []appCodeRow
	for _, e := range events {
		if e.Reason != appRunningCodeChanged || e.Diff == nil {
			continue
		}
		if !wanted[strings.ToLower(appGroupOf(e.APIVersion))+"/"+strings.ToLower(e.Kind)+"/"+e.Namespace+"/"+e.Name] {
			continue
		}
		for _, ch := range appCodeChangesOf(e) {
			out = append(out, appCodeRow{key: e.ID + "/running." + ch.container, at: e.Timestamp, workload: e.Name, wkey: e.Namespace + "/" + e.Name, change: ch})
		}
	}
	slices.SortStableFunc(out, func(x, y appCodeRow) int { return y.at.Compare(x.at) })
	return out
}

// appDeployRow is one row of Deploys: a delivery, a run of deliveries of one
// revision, or a code change.
type appDeployRow struct {
	records []appHistoryAnchor
	keys    []string
	code    *appCodeRow
	at      time.Time
}

// appDeployRows interleaves deliveries and code changes by time and folds
// consecutive deliveries of one revision (a sync loop, a periodic
// reconcile) into one row.
func appDeployRows(records []appHistoryAnchor, code []appCodeRow) []appDeployRow {
	type item struct {
		rec  *appHistoryAnchor
		key  string
		code *appCodeRow
		at   time.Time
	}
	var items []item
	seen := map[string]int{}
	for i := range records {
		r := &records[i]
		base := r.Type + "\x00" + r.Title + "\x00" + r.Timestamp + "\x00" + r.Revision
		n := seen[base]
		seen[base] = n + 1
		key := base
		if n > 0 {
			key = fmt.Sprintf("%s#%d", base, n)
		}
		items = append(items, item{rec: r, key: key, at: appParseTime(r.Timestamp)})
	}
	for i := range code {
		items = append(items, item{code: &code[i], key: code[i].key, at: code[i].at})
	}
	slices.SortStableFunc(items, func(x, y item) int { return y.at.Compare(x.at) })
	var rows []appDeployRow
	prev := ""
	for _, it := range items {
		if it.code != nil {
			rows = append(rows, appDeployRow{code: it.code, at: it.at})
			prev = ""
			continue
		}
		key := ""
		if it.rec.Revision != "" && !it.at.IsZero() {
			key = it.rec.Type + "\x00" + it.rec.Title + "\x00" + it.rec.Revision + "\x00" + it.rec.Status
		}
		if key != "" && key == prev && len(rows) > 0 {
			last := &rows[len(rows)-1]
			last.records = append(last.records, *it.rec)
			last.keys = append(last.keys, it.key)
			continue
		}
		rows = append(rows, appDeployRow{records: []appHistoryAnchor{*it.rec}, keys: []string{it.key}, at: it.at})
		prev = key
	}
	return rows
}

// appDeploysView is ApplicationDeploys without the GitOps parts: Git
// details, nesting code changes under the sync that shipped them, and the
// notes and recording boundary that come with it.
func (a *App) appDeploysView(c *ui.Context, p *palette, r *appRow) {
	v := a.apps
	src := a.appDeliverySource(r)
	if src == nil {
		return
	}
	h := a.appReadableHistory(r)
	records := appDeliveryRecords(h)
	loading := v.historyFor != r.Key && v.historyErr == nil
	unavailable := v.historyErr != nil
	var partial []string
	if h != nil {
		partial = h.PartialSources
	}
	var code []appCodeRow
	if v.eventsLoaded {
		code = appWorkloadCodeChanges(a.appCachedEvents(r), r.Workloads)
	}
	if unavailable {
		records = nil
	}
	rows := appDeployRows(records, code)
	containers, workloads := map[string]bool{}, map[string]bool{}
	for _, x := range code {
		containers[x.wkey+"/"+x.change.container] = true
		workloads[x.wkey] = true
	}
	showContainer := len(containers) > len(workloads)
	multi := len(r.Workloads) > 1
	note := ""
	switch {
	case v.eventsErr != nil:
		note = "Recorded code changes could not be loaded."
	case v.eventsLoaded && v.eventsTrunc:
		note = "Older events are not loaded, so earlier code changes may be missing."
	}
	ui.Column(c).Radius(8).Clip().Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Column(c).Padding(12, 16).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, sourceObjectLabel(src)+" · "+src.Name).FontSize(14).FontWeight(600).TextColor(p.Text)
			ui.Text(c, cond(src.Namespace != "", src.Namespace+" · ", "")+cond(len(code) > 0, "Recorded deliveries and code changes", "Recorded deliveries")).
				FontSize(12).TextColor(p.Text2)
		})
		switch {
		case unavailable:
			appWarningBanner(c.Key("unavailable"), p, "Delivery records could not be refreshed", nil)
		case len(partial) > 0:
			appWarningBanner(c.Key("partial"), p, "Some delivery records are unavailable", partial)
		}
		if loading {
			ui.Text(c, "Loading delivery records…").FontSize(14).TextColor(p.Text2).Padding(16)
		}
		if !unavailable && !loading && len(rows) == 0 && len(partial) == 0 {
			ui.Text(c, "This source has no recorded deliveries.").FontSize(14).TextColor(p.Text2).Padding(16)
		}
		for i, row := range rows {
			k := fmt.Sprint("row", i)
			switch {
			case row.code != nil:
				k = row.code.key
			case len(row.keys) > 0:
				k = row.keys[0]
			}
			ui.Column(c.Key(k)).BorderWidth(cond[float32](i > 0, 1, 0), 0, 0, 0).BorderColor(p.Border).Children(func() {
				switch {
				case row.code != nil:
					appCodeChangeRow(c, p, *row.code, multi, showContainer)
				case len(row.records) > 1:
					a.appDeliveryRun(c, p, row, src)
				default:
					a.appDeliveryRecord(c, p, row.records[0], src, row.keys[0])
				}
			})
		}
		if note != "" {
			ui.Text(c, note).FontSize(12).TextColor(p.Text3).Padding(8, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Wrap().MinWidth(0)
		}
	})
}

func appWarningBanner(c *ui.Context, p *palette, title string, items []string) {
	ui.Row(c).Gap(10).Padding(10, 16).AlignItems(ui.Start).Background(p.Warning.Alpha(0.08)).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning).Shrink(0)
		ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
			for i, s := range items {
				ui.Text(c.Key(fmt.Sprint("item", i)), "• "+s).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
			}
		})
	})
}

// appCodeChangeRow is CodeChangeRow.
func appCodeChangeRow(c *ui.Context, p *palette, x appCodeRow, multi, showContainer bool) {
	ch := x.change
	ui.Row(c).GapX(12).GapY(4).Wrap().Padding(12, 16).AlignItems(ui.Center).Background(p.Raised.Alpha(0.4)).Children(func() {
		if multi {
			ui.Text(c, x.workload).FontSize(14).FontWeight(500).TextColor(p.Text)
		}
		appCodeChangeBadge(c, p, ch)
		repo := ""
		if ch.to.repository != "" {
			repo = appRepoName(ch.to.repository)
		}
		if ch.container != "" && (multi || showContainer) {
			repo += cond(repo != "", " ", "") + "· " + ch.container
		}
		if repo != "" {
			ui.Text(c, repo).FontSize(12).TextColor(p.Text3).MinWidth(0)
		}
		if ch.approximate {
			ui.Text(c, "time approximate").FontSize(12).TextColor(p.Text3).Tooltip("Rebuilt from ReplicaSet history: the change happened at this time or later.")
		}
		ui.Box(c).Grow(1)
		ui.Text(c, cond(ch.approximate, "after ", "")+x.at.Local().Format("2006-01-02 15:04:05")).FontSize(12).TextColor(p.Text3)
	})
}

// appDeliveryRun is DeliveryRun: several deliveries of one revision as one
// row, opened to list them.
func (a *App) appDeliveryRun(c *ui.Context, p *palette, row appDeployRow, src *appSourceRef) {
	v := a.apps
	first := row.records[0]
	id := "run:" + row.keys[0]
	open := v.deployOpen[id]
	head := ui.ButtonBase(c.Key("run")).Label(first.Title).Row().GapX(12).GapY(4).Wrap().Padding(12, 16).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if head.Hovered() {
		head.Background(p.Hover)
	}
	head.Children(func() {
		ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
		ui.Text(c, first.Title).FontSize(14).FontWeight(500).TextColor(p.Text)
		ui.Text(c, fmt.Sprintf("%s ×%d", first.Revision, len(row.records))).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().Tooltip(first.Revision)
		if first.Status != "" {
			appChip(c, p, first.Status, appHistoryStatusColor(p, first.Status))
		}
		ui.Box(c).Grow(1)
		newest := appParseTime(first.Timestamp).Local().Format("2006-01-02 15:04:05")
		oldest := appParseTime(row.records[len(row.records)-1].Timestamp).Local().Format("2006-01-02 15:04:05")
		ui.Text(c, oldest+" – "+newest).FontSize(12).TextColor(p.Text3)
	})
	if head.Clicked() {
		v.deployOpen[id] = !open
	}
	if !open {
		return
	}
	ui.Column(c.Key("runs")).PaddingLeft(24).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		for i, rec := range row.records {
			ui.Column(c.Key(row.keys[i])).BorderWidth(cond[float32](i > 0, 1, 0), 0, 0, 0).BorderColor(p.Border).Children(func() {
				a.appDeliveryRecord(c, p, rec, src, row.keys[i])
			})
		}
	})
}

// appTopologyView is the application's graph: the native topology drawing
// over the union of its workloads' surroundings.
func (a *App) appTopologyView(c *ui.Context, p *palette, r *appRow) {
	v := a.apps
	tv := v.topo
	if tv == nil || v.topoFor != r.Key {
		tv = nil
	}
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		switch {
		case tv == nil || !tv.loaded:
			ui.Column(c).Grow(1).Center().Children(func() { appLoadingNote(c, p, "Loading topology...") })
			return
		case len(tv.data.Nodes) == 0:
			a.centeredNote(c, p, lucide.Waypoints(), "No topology available", "Radar could not build an application topology for this app.")
			return
		}
		// Focus drawn this frame is what the legend and the cards reported in
		// the last one.
		v.hintWas, v.hoverWas, v.hint, v.hover = v.hint, v.hover, "", ""
		a.topoCanvas(c, tv, p)
		a.appTopoLegend(c, p, r, appSortedWorkloads(r))
		if v.hint != v.hintWas || v.hover != v.hoverWas {
			c.Invalidate()
		}
		if len(tv.data.Warnings) > 0 {
			ui.Column(c.Key("banners")).Absolute().Left(0).Right(0).Top(12).AlignItems(ui.Center).Children(func() {
				a.topoWarnings(c, tv, p, tv.data.Warnings)
			})
		}
		ui.Column(c.Key("controls")).Absolute().Left(16).Bottom(16).Radius(6).Clip().Background(p.Surface).Border(1, p.Border).Children(func() {
			for _, b := range []struct {
				label string
				icon  *ui.SVG
				act   func()
			}{
				{"Zoom in", lucide.Plus(), func() { tv.cam = tv.cam.zoomAt(1.2, tv.paneW/2, tv.paneH/2) }},
				{"Zoom out", lucide.Minus(), func() { tv.cam = tv.cam.zoomAt(1/1.2, tv.paneW/2, tv.paneH/2) }},
				{"Fit view", lucide.Maximize(), func() { tv.fit = true }},
			} {
				if a.iconButton(c.Key(b.label), b.icon, b.label, p.Text2) {
					b.act()
				}
			}
		})
		a.topoPromoteDialog(c, tv, p)
	})
}
