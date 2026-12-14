package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

// veleroAttentionShown is how many Needs attention rows show before "Show
// all": a cluster of failed runs would otherwise push the schedules off screen.
const veleroAttentionShown = 8

func (a *App) veleroPage(c *ui.Context, tk *theme.Tokens) {
	v := a.velero
	sub := "Velero"
	if v.installation != "" {
		sub += " · namespace " + v.installation
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Backup & restore", sub, v.loading, nil)
		if v.err != nil {
			feedback.Alert(c, "Could not read Velero", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
		}
		if !v.loaded {
			if v.err == nil {
				ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			}
			return
		}
		if !v.data.Installed || len(v.data.Installations) == 0 {
			ui.Box(c).Grow(1).Center().Children(func() {
				display.Empty(c, display.EmptyProps{Icon: lucide.ArchiveRestore(), Title: "No Velero installation",
					Description: "Radar found no Velero objects you can read in this cluster."})
			})
			return
		}
		if len(v.data.Installations) > 1 {
			items := make([]nav.TabItem, len(v.data.Installations))
			sel := 0
			for i, in := range v.data.Installations {
				items[i] = nav.TabItem{Label: in.Namespace}
				if in.Namespace == v.installation {
					sel = i
				}
			}
			nav.Tabs(c.Key("velero-inst"), &sel, nav.TabsProps{Items: items, Variant: nav.TabsSquare, Size: theme.Small}, nil)
			if ns := v.data.Installations[sel].Namespace; ns != v.installation {
				v.installation = ns
				a.loadVeleroRuns()
			}
		}
		if v.data.ForcedNamespace != "" {
			ui.Text(c, "Radar is limited to namespace "+v.data.ForcedNamespace+".").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		}
		items := make([]nav.TabItem, len(veleroTabs))
		for i, t := range veleroTabs {
			items[i] = nav.TabItem{Label: t}
		}
		tab := v.tab
		nav.Tabs(c.Key("velero-tab"), &tab, nav.TabsProps{Items: items}, nil)
		if tab != v.tab {
			v.tab = tab
			a.loadVeleroRuns()
		}
		if note := veleroCoverageNote(v); note != "" {
			feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
		switch v.tab {
		case veleroTabOverview:
			a.veleroOverview(c, tk)
		case veleroTabSchedules:
			a.veleroSchedules(c, tk, v.schedules(), true)
		case veleroTabBackups:
			a.veleroRunList(c, tk, v.runs[0])
		case veleroTabRestores:
			a.veleroRunList(c, tk, v.runs[1])
		case veleroTabLocations:
			a.veleroLocations(c, tk)
		}
	})
}

// veleroCoverageNote names the kinds read only in part: counts over them are
// lower bounds, and an empty list proves nothing.
func veleroCoverageNote(v *veleroView) string {
	names := map[string]string{"schedules": "schedules", "backups": "backups", "restores": "restores",
		"backupStorageLocations": "storage locations", "backupRepositories": "backup repositories"}
	var partial []string
	for _, k := range []string{"schedules", "backups", "restores", "backupStorageLocations", "backupRepositories"} {
		if v.readInPart(k) {
			partial = append(partial, names[k])
		}
	}
	if len(partial) == 0 {
		return ""
	}
	return "Radar could not read all the " + joinAnd(partial) + ", so counts are lower bounds and what is missing may need attention."
}

func (a *App) veleroOverview(c *ui.Context, tk *theme.Tokens) {
	v := a.velero
	problems := veleroAttention(v.data, v.installation)
	capped := veleroCapped(v.data, v.installation)
	ui.Scroll(c.Key("velero-overview")).TrackScroll(&v.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
			a.veleroStatusLine(c, tk)
			card(c, tk, "", func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Needs attention").Bold()
					n := fmt.Sprint(len(problems) + capped)
					if veleroCoverageNote(v) != "" {
						n = "≥" + n
					}
					display.Tag(c, n, display.TagProps{Size: theme.Small})
				})
				if len(problems) == 0 {
					msg := "Nothing needs attention."
					if veleroCoverageNote(v) != "" {
						msg = "Nothing in what Radar can read needs attention."
					}
					ui.Text(c, msg).TextColor(tk.TextSecondary)
					return
				}
				shown := problems
				if !v.attentionAll && len(shown) > veleroAttentionShown {
					shown = shown[:veleroAttentionShown]
				}
				ui.Column(c).Gap(8).Children(func() {
					for _, p := range shown {
						a.veleroProblemRow(c, tk, p)
					}
				})
				if rest := len(problems) - len(shown); rest > 0 {
					if action.Button(c.Key("attention-all"), fmt.Sprintf("Show all %d", len(problems)), action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
						v.attentionAll = true
					}
				}
				if capped > 0 {
					ui.Text(c, fmt.Sprintf("%s more not shown: Radar sends the first 50 per installation.", plural(capped, "issue", "issues"))).
						FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			})
			card(c, tk, "Schedules", func() {
				scheds := v.schedules()
				if len(scheds) == 0 {
					ui.Text(c, "No schedules.").TextColor(tk.TextSecondary)
					return
				}
				ui.Box(c).Height(float32(min(48+36*len(scheds), 360))).Children(func() {
					a.veleroSchedules(c, tk, scheds, false)
				})
			})
		})
	})
}

// veleroStatusLine says whether Velero is working in one line of figures.
func (a *App) veleroStatusLine(c *ui.Context, tk *theme.Tokens) {
	v := a.velero
	in, _ := v.server()
	scheds := v.schedules()
	locs := v.locations()
	figure := func(key, label string, body func(), onClick func()) {
		b := ui.ButtonBase(c.Key(key)).Label(label).Column().Gap(4).Padding(12).Grow(1).Basis(0).MinWidth(0).
			Radius(tk.BorderRadiusLG).Background(tk.BgContainer).Border(1, tk.BorderSecondary)
		b.Children(func() {
			ui.Text(c, label).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			body()
		})
		if onClick != nil && b.Clicked() {
			onClick()
		}
	}
	ui.Row(c).Gap(12).Shrink(0).Children(func() {
		figure("server", "Server", func() {
			text, tone := serverText(in)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				statusTag(c, text, tone)
				if in.Server.Deployment != "" {
					ui.Text(c, in.Server.Deployment).SingleLine().TextColor(tk.TextTertiary)
				}
			})
		}, func() {
			a.openRef("Deployment", "apps", in.Namespace, orDefault(in.Server.Deployment, "velero"))
		})
		figure("schedules", "Schedules", func() {
			need := 0
			for _, s := range scheds {
				if s.Attention {
					need++
				}
			}
			t := fmt.Sprint(len(scheds))
			if need > 0 {
				t += fmt.Sprintf(" · %d need attention", need)
			}
			ui.Text(c, t).Bold().SingleLine()
		}, func() { a.veleroTab(veleroTabSchedules) })
		figure("newest", "Newest successful scheduled backup", func() {
			if v.readInPart("backups") && len(scheds) > 0 {
				if r, from := newestScheduled(scheds); r != nil {
					ui.Text(c, ago(runTime(*r))+" · "+from).Bold().SingleLine()
				} else {
					ui.Text(c, "Unknown").Bold().TextColor(tk.TextTertiary)
				}
				return
			}
			if r, from := newestScheduled(scheds); r != nil {
				ui.Text(c, ago(runTime(*r))+" · "+from).Bold().SingleLine().Tooltip(r.Name)
			} else {
				ui.Text(c, "None kept").Bold().TextColor(tk.Warning)
			}
		}, func() { a.veleroTab(veleroTabBackups) })
		figure("storage", "Storage", func() {
			avail := 0
			for _, l := range locs {
				if l.Phase == "Available" {
					avail++
				}
			}
			color := tk.Success
			if avail < len(locs) {
				color = tk.Warning
			}
			if avail == 0 {
				color = tk.Error
			}
			ui.Text(c, fmt.Sprintf("%d of %d available", avail, len(locs))).Bold().TextColor(color).SingleLine()
		}, func() { a.veleroTab(veleroTabLocations) })
	})
}

func (a *App) veleroTab(tab int) {
	a.velero.tab = tab
	a.loadVeleroRuns()
}

func (a *App) veleroProblemRow(c *ui.Context, tk *theme.Tokens, p veleroProblem) {
	ui.Column(c.Key(p.ID)).Gap(4).Padding(10).Radius(tk.BorderRadius).Background(tk.FillQuaternary).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			color := tk.Warning
			switch p.Tone {
			case ToneUnhealthy:
				color = tk.Error
			case ToneNeutral:
				color = tk.TextTertiary
			}
			ui.Box(c).Size(8, 8).Radius(4).Background(color).Shrink(0)
			ui.Text(c, p.Title).Bold().SingleLine()
			if p.Subject.Name != "" {
				a.veleroRefLink(c, tk, "subject", p.Subject)
			}
		})
		if p.Detail != "" {
			ui.Text(c, p.Detail).Selectable()
		}
		if p.NextStep != "" {
			ui.Text(c, "Next step: "+p.NextStep).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
		}
		if len(p.Related) > 0 {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, p.Lead).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				for i, r := range p.Related {
					a.veleroRefLink(c, tk, i, r)
				}
			})
		}
		if p.Raw != "" {
			ui.Text(c, "Velero’s message: "+p.Raw).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).
				SingleLine().Tooltip(p.Raw).Selectable()
		}
	})
}

func (a *App) veleroRefLink(c *ui.Context, tk *theme.Tokens, key any, r veleroRef) {
	label := r.Kind + " " + r.Name
	if r.Kind == "BackupStorageLocation" {
		label = "Storage location " + r.Name
	}
	if action.Button(c.Key(key), label, action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
		a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	}
}

func (a *App) veleroSchedules(c *ui.Context, tk *theme.Tokens, scheds []vel.ScheduleReading, full bool) {
	v := a.velero
	if len(scheds) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.CalendarClock(), Title: "No schedules",
				Description: "This installation has no Velero schedules you can read."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 180},
		{Title: "State", Width: 130},
		{Title: "Runs", MinWidth: 160},
		{Title: "Next run", Width: 150},
		{Title: "Newest success", Width: 150},
		{Title: "Stored in", Width: 140},
		{Title: "Kept for", Width: 130},
	}
	locPhase := map[string]string{}
	for _, l := range v.locations() {
		locPhase[l.Name] = l.Phase
	}
	v.schedTable.Key = func(i int) any { return scheds[i].Namespace + "/" + scheds[i].Name }
	before := v.schedSel
	now := time.Now()
	t := ui.Table(c, webTable(c, &v.schedTable), webCols(cols), len(scheds), func(row, col int) {
		s := scheds[row]
		switch col {
		case 0:
			ui.Text(c, s.Name).SingleLine().TruncateMiddle().Tooltip(s.Name)
		case 1:
			label, tone, detail := scheduleBadge(s)
			tip := detail
			if s.State != vel.StateOnSchedule && s.State != vel.StateDue {
				tip = scheduleReasonText(s, false)
			}
			ui.Box(c).Children(func() { statusTag(c, label, tone) }).Tooltip(tip)
		case 2:
			text := cadenceText(s.Cron)
			if text == "" {
				text = s.Cron
			}
			ui.Text(c, text).SingleLine().Tooltip(s.Cron + " · " + s.Zone.Name)
		case 3:
			ui.Text(c, nextRunText(s, now)).SingleLine().TextColor(tk.TextSecondary)
		case 4:
			text := newestSuccessText(s)
			color := tk.TextSecondary
			if text == "None kept" || text == "Never" {
				color = tk.Warning
			}
			ui.Text(c, text).SingleLine().TextColor(color)
		case 5:
			name := s.Location.Name
			if name == "" {
				ui.Text(c, "Default (unknown)").SingleLine().TextColor(tk.TextTertiary)
				return
			}
			color := tk.Text
			tip := ""
			if p := locPhase[name]; p != "" && p != "Available" {
				color, tip = tk.Error, "This storage location is "+p
			}
			if s.Location.ReadOnly {
				color, tip = tk.Error, "This storage location is read-only"
			}
			ui.Text(c, name).SingleLine().TextColor(color).Tooltip(tip)
		case 6:
			ui.Text(c, retentionText(s.TTL)).SingleLine().TextColor(tk.TextSecondary)
		}
	}).Label("Velero schedules")
	if full {
		t.Grow(1).Basis(0).MinHeight(0)
	} else {
		t.Fill()
	}
	if v.schedSel != before && v.schedSel >= 0 && v.schedSel < len(scheds) {
		s := scheds[v.schedSel]
		a.openRef("Schedule", veleroGroup, s.Namespace, s.Name)
		v.schedSel = -1
	}
}

func (a *App) veleroLocations(c *ui.Context, tk *theme.Tokens) {
	v := a.velero
	locs := v.locations()
	if len(locs) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Database(), Title: "No storage locations",
				Description: "Velero rejects every backup in an installation without a storage location."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 160},
		{Title: "Availability", MinWidth: 220},
		{Title: "Last validated", Width: 130},
		{Title: "Bucket", MinWidth: 160},
		{Title: "Backups", Width: 220},
		{Title: "Schedules", Width: 90},
	}
	v.locTable.Key = func(i int) any { return locs[i].Namespace + "/" + locs[i].Name }
	before := v.locSel
	ui.Table(c, webTable(c, &v.locTable), webCols(cols), len(locs), func(row, col int) {
		l := locs[row]
		switch col {
		case 0:
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, l.Name).SingleLine()
				if l.Default {
					display.Tag(c, "default", display.TagProps{Size: theme.Small})
				}
				if l.AccessMode == "ReadOnly" {
					display.Tag(c, "read-only", display.TagProps{Size: theme.Small, Color: display.TagWarning})
				}
			})
		case 1:
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				phase := orDefault(l.Phase, "Unknown")
				tone := ToneNeutral
				switch phase {
				case "Available":
					tone = ToneHealthy
				case "Unavailable":
					tone = ToneUnhealthy
				}
				ui.Box(c).Shrink(0).Children(func() { statusTag(c, phase, tone) })
				if l.Phase == "Unavailable" {
					why := veleroPlainReason(l.Message)
					if why == "" {
						why = l.Message
					}
					ui.Text(c, why).SingleLine().TextColor(tk.TextSecondary).Tooltip(l.Message)
				}
			})
		case 2:
			text := "Never"
			if l.LastValidation != nil {
				text = ago(*l.LastValidation)
			}
			color := tk.TextSecondary
			if l.ValidationOverdue || l.NeverValidated {
				color = tk.Warning
			}
			ui.Text(c, text).SingleLine().TextColor(color).Tooltip(locationReasonText(l))
		case 3:
			ui.Text(c, bucketText(l)).SingleLine().TextColor(tk.TextSecondary)
		case 4:
			if l.Backups == nil {
				ui.Text(c, "Unknown").TextColor(tk.TextTertiary)
				return
			}
			b := l.Backups
			ui.Text(c, fmt.Sprintf("%d · %d completed · %d expired", b.Targeting, b.CompletedNotExpired, b.Expired)).SingleLine().
				Tooltip("Backups naming this location; completed means completed and not expired, not that the data is in the bucket.")
		case 5:
			if l.Schedules == nil {
				ui.Text(c, "Unknown").TextColor(tk.TextTertiary)
				return
			}
			names := make([]string, len(l.Schedules))
			for i, s := range l.Schedules {
				names[i] = s.Name
			}
			ui.Text(c, fmt.Sprint(len(l.Schedules))).SingleLine().Tooltip(strings.Join(names, "\n"))
		}
	}).Grow(1).Basis(0).MinHeight(0).Label("Velero storage locations")
	if v.locSel != before && v.locSel >= 0 && v.locSel < len(locs) {
		l := locs[v.locSel]
		a.openRef("BackupStorageLocation", veleroGroup, l.Namespace, l.Name)
		v.locSel = -1
	}
}

func bucketText(l vel.LocationReading) string {
	if l.Bucket == "" {
		return l.Provider
	}
	switch l.Provider {
	case "aws", "velero.io/aws":
		return "s3://" + l.Bucket
	case "gcp", "velero.io/gcp":
		return "gs://" + l.Bucket
	}
	return strings.TrimPrefix(l.Provider+" ", " ") + l.Bucket
}

func (a *App) veleroRunList(c *ui.Context, tk *theme.Tokens, r *veleroRunList) {
	backups := r.plural == "backups"
	kind := "Restore"
	noun := "restores"
	if backups {
		kind, noun = "Backup", "backups"
	}
	ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		failed := r.failedCount()
		items := []nav.TabItem{{Label: "All"}, {Label: fmt.Sprintf("Failed %d", failed)}}
		sel := 0
		if r.failedOnly {
			sel = 1
		}
		nav.Tabs(c.Key("seg-"+r.plural), &sel, nav.TabsProps{Items: items, Variant: nav.TabsSquare, Size: theme.Small}, nil)
		r.failedOnly = sel == 1
		if r.loaded {
			total := fmt.Sprint(r.data.Total)
			if r.data.Coverage.State != "full" {
				total = "≥" + total
			}
			ui.Text(c, total+" "+noun).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		}
		if r.loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
		ui.Box(c).Grow(1)
		ui.Box(c.Key("search-" + r.plural)).Width(240).Children(func() {
			field.SearchBar(c, &r.query, field.SearchBarProps{Placeholder: "Filter " + noun, Size: theme.Small})
		})
	})
	if r.err != nil {
		feedback.Alert(c, "Could not read Velero "+noun, feedback.AlertProps{Type: feedback.Error, Description: r.err.Error(), Selectable: true})
	}
	if !r.loaded {
		if r.err == nil {
			ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		}
		return
	}
	if r.data.Truncated {
		ui.Text(c, fmt.Sprintf("Showing the newest %d of %d.", len(r.data.Runs), r.data.Total)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
	rows := r.shown()
	if len(rows) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			title := "No " + noun
			if r.failedOnly {
				title = "No failed " + noun
			}
			display.Empty(c, display.EmptyProps{Icon: lucide.Archive(), Title: title,
				Description: "Velero keeps runs until they expire, so older ones may have been removed."})
		})
		return
	}
	var cols []ui.TableColumn
	if backups {
		cols = []ui.TableColumn{
			{Title: "Name", MinWidth: 180}, {Title: "Outcome", MinWidth: 220}, {Title: "Schedule", Width: 140},
			{Title: "Started", Width: 90}, {Title: "Items", Width: 90}, {Title: "Errors", Width: 90},
			{Title: "Stored in", Width: 120}, {Title: "Expires", Width: 90},
		}
	} else {
		cols = []ui.TableColumn{
			{Title: "Name", MinWidth: 180}, {Title: "Outcome", MinWidth: 220}, {Title: "Backup", MinWidth: 160},
			{Title: "Restored into", MinWidth: 160}, {Title: "Started", Width: 90}, {Title: "Errors", Width: 90},
		}
	}
	r.table.Key = func(i int) any { return rows[i].UID }
	before := r.selected
	now := time.Now()
	ui.Table(c, webTable(c, &r.table), webCols(cols), len(rows), func(row, col int) {
		run := rows[row]
		if !backups && col >= 2 {
			col += 10
		}
		switch col {
		case 0:
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, run.Name).SingleLine().TruncateMiddle().Tooltip(run.Name)
				if run.Manual {
					display.Tag(c, "manual", display.TagProps{Size: theme.Small})
				}
			})
		case 1:
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Box(c).Shrink(0).Children(func() { statusTag(c, runPhaseLabel(run.Phase), runPhaseTone(run.Phase)) })
				if run.Reason != "" {
					why := veleroPlainReason(run.Reason)
					if why == "" {
						why = run.Reason
					}
					ui.Text(c, why).SingleLine().TextColor(tk.TextSecondary).Tooltip(run.Reason)
				}
			})
		case 2:
			ui.Text(c, orDefault(run.Schedule, "On demand")).SingleLine().TextColor(tk.TextSecondary)
		case 3, 14:
			at := parseTime(run.Started)
			if at.IsZero() {
				at = parseTime(run.Created)
			}
			ui.Text(c, Age(at, now)).SingleLine().TextColor(tk.TextSecondary).Tooltip(localTime(at))
		case 4:
			if run.ItemsTotal != nil {
				done := int64(0)
				if run.ItemsDone != nil {
					done = *run.ItemsDone
				}
				ui.Text(c, fmt.Sprintf("%d/%d", done, *run.ItemsTotal)).SingleLine().TextColor(tk.TextSecondary)
			}
		case 5, 15:
			errorsCell(c, tk, run)
		case 6:
			ui.Text(c, run.StorageLocation).SingleLine().TextColor(tk.TextSecondary)
		case 7:
			if exp := parseTime(run.Expiration); !exp.IsZero() {
				text := "in " + shortDuration(exp.Sub(now))
				if !exp.After(now) {
					text = "expired"
				}
				ui.Text(c, text).SingleLine().TextColor(tk.TextSecondary).Tooltip(localTime(exp))
			}
		case 12:
			name := run.BackupName
			if name == "" && run.ScheduleName != "" {
				name = "newest of " + run.ScheduleName
			}
			ui.Text(c, name).SingleLine().TruncateMiddle().Tooltip(name)
		case 13:
			text := restoredInto(run)
			ui.Text(c, text).SingleLine().TextColor(tk.TextSecondary).Tooltip(text)
		}
	}).Grow(1).Basis(0).MinHeight(0).Label("Velero " + noun)
	if r.selected != before && r.selected >= 0 && r.selected < len(rows) {
		run := rows[r.selected]
		a.openRef(kind, veleroGroup, run.Namespace, run.Name)
		r.selected = -1
	}
}

func errorsCell(c *ui.Context, tk *theme.Tokens, run velerosvc.RunRow) {
	if run.Errors == 0 && run.Warnings == 0 {
		return
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		if run.Errors > 0 {
			ui.Text(c, fmt.Sprint(run.Errors)).TextColor(tk.Error).Tooltip(plural(int(run.Errors), "error", "errors"))
		}
		if run.Warnings > 0 {
			ui.Text(c, fmt.Sprint(run.Warnings)).TextColor(tk.Warning).Tooltip(plural(int(run.Warnings), "warning", "warnings"))
		}
	})
}

// veleroDetailSection leads a Velero object's Overview with Radar's reading
// of it: what needs attention, then the facts its kind is read by.
func (a *App) veleroDetailSection(c *ui.Context, tk *theme.Tokens, d *detailState) {
	v := a.velero
	if d.item.Group != veleroGroup || !v.loaded {
		return
	}
	kind, ns, name := d.item.Kind, d.namespace, d.name
	problems := veleroObjectProblems(v.data, kind, ns, name)
	var facts [][2]string
	tone := ToneNeutral
	badge := ""
	switch kind {
	case "Schedule":
		s, ok := v.schedule(ns, name)
		if !ok {
			break
		}
		badge, tone, _ = scheduleBadge(s)
		cadence := cadenceText(s.Cron)
		if cadence == "" {
			cadence = s.Cron
		} else {
			cadence += " (" + s.Cron + ")"
		}
		zone := s.Zone.Name
		if !zoneConfirmed(s.Zone) {
			zone += ", estimated"
		}
		facts = [][2]string{
			{"Runs", cadence + " · " + zone},
			{"Next run", nextRunText(s, time.Now())},
			{"Newest success", newestSuccessText(s)},
			{"Backs up", namespaceSelection(s.IncludedNamespaces, s.ExcludedNamespaces)},
			{"Stored in", orDefault(s.Location.Name, "the default storage location")},
			{"Kept for", retentionText(s.TTL)},
		}
		if s.Runs.Read != vel.RunsReadUnknown {
			facts = append(facts, [2]string{"Runs kept", fmt.Sprint(s.Runs.Kept)})
		}
	case "BackupStorageLocation":
		l, ok := v.location(ns, name)
		if !ok {
			break
		}
		badge = orDefault(l.Phase, "Unknown")
		switch l.Phase {
		case "Available":
			tone = ToneHealthy
		case "Unavailable":
			tone = ToneUnhealthy
		}
		validated := "Never"
		if l.LastValidation != nil {
			validated = ago(*l.LastValidation)
		}
		facts = [][2]string{{"Bucket", bucketText(l)}, {"Access", orDefault(l.AccessMode, "ReadWrite")}, {"Last validated", validated}}
		if l.Default {
			facts = append(facts, [2]string{"Default", "Yes"})
		}
		if b := l.Backups; b != nil {
			facts = append(facts, [2]string{"Backups", fmt.Sprintf("%d · %d completed · %d expired", b.Targeting, b.CompletedNotExpired, b.Expired)})
		}
		if l.Phase == "Unavailable" && l.Message != "" {
			why := veleroPlainReason(l.Message)
			if why == "" {
				why = l.Message
			}
			facts = append([][2]string{{"Why", why}}, facts...)
		}
	case "Backup", "Restore":
		obj := d.read.Resource
		phase := str(obj, "status", "phase")
		badge, tone = runPhaseLabel(phase), runPhaseTone(phase)
		if kind == "Backup" {
			sched := str(obj, "metadata", "labels", vel.ScheduleNameLabel)
			facts = append(facts, [2]string{"Made by", orDefault(sched, "On demand")})
			if loc := str(obj, "spec", "storageLocation"); loc != "" {
				facts = append(facts, [2]string{"Stored in", loc})
			}
			if exp := parseTime(str(obj, "status", "expiration")); !exp.IsZero() {
				facts = append(facts, [2]string{"Expires", localTime(exp)})
			}
		} else if b := str(obj, "spec", "backupName"); b != "" {
			facts = append(facts, [2]string{"From backup", b})
		}
		e, _ := num(obj, "status", "errors")
		w, _ := num(obj, "status", "warnings")
		if e > 0 || w > 0 {
			facts = append(facts, [2]string{"Errors", fmt.Sprintf("%d errors · %d warnings", e, w)})
		}
	default:
		if len(problems) == 0 {
			return
		}
	}
	ui.Column(c.Key("velero")).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Velero").Bold().TextColor(tk.TextSecondary).FontSize(tk.FontSizeSM)
			statusTag(c, badge, tone)
		})
		for _, p := range problems {
			if p.Subject.Kind == kind && p.Subject.Namespace == ns && p.Subject.Name == name {
				p.Subject = veleroRef{}
			}
			a.veleroProblemRow(c, tk, p)
		}
		for _, f := range facts {
			ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, f[0]).Width(140).Shrink(0).TextColor(tk.TextSecondary)
				ui.Text(c, f[1]).Selectable().Grow(1).MinWidth(0)
			})
		}
	})
}
