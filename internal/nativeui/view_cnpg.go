package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/integration"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var cnpgTabs = []string{cnpgTabClusters, cnpgTabBackups, cnpgTabSchedules, cnpgTabPoolers}

func (a *App) cnpgPage(c *ui.Context, tk *theme.Tokens) {
	v := a.cnpg
	sub := cnpgSubtitles[v.tab]
	if v.tab == cnpgTabClusters && v.loaded {
		sub = fmt.Sprintf("%s · %d need attention", plural(len(v.fleet.Rows), "PostgreSQL cluster", "PostgreSQL clusters"), v.fleet.Attention)
	}
	if ns := a.selectedNamespaces(); len(ns) > 0 {
		sub += " · " + strings.Join(ns, ", ")
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		a.workspaceHeader(c, lucide.Database(), "CloudNativePG", v.tab, sub, v.loading, nil)
		if v.err != nil {
			feedback.Alert(c, "Could not read CloudNativePG", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
		}
		if !v.loaded {
			if v.err == nil {
				ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			}
			return
		}
		if note := cnpgCoverageNote(v); note != "" {
			feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
		switch v.tab {
		case cnpgTabClusters:
			a.cnpgClusters(c, tk)
		case cnpgTabBackups:
			a.cnpgBackups(c, tk)
		case cnpgTabSchedules:
			a.cnpgSchedules(c, tk)
		case cnpgTabPoolers:
			a.cnpgPoolers(c, tk)
		}
	})
}

var cnpgKindLabels = map[string]string{
	"clusters": "Clusters", "pods": "instance Pods", "backups": "Backups", "scheduledBackups": "ScheduledBackups",
	"poolers": "Poolers", "databases": "Databases", "publications": "Publications", "subscriptions": "Subscriptions",
	"databaseRoles": "DatabaseRoles", "imageCatalogs": "ImageCatalogs", "clusterImageCatalogs": "ClusterImageCatalogs", "objectStores": "ObjectStores",
}

// cnpgCoverageNote names the kinds Radar could not read completely: counts
// built on them are lower bounds, and their facts read unknown.
func cnpgCoverageNote(v *cnpgView) string {
	var gaps []string
	for _, k := range v.fleet.Incomplete {
		gaps = append(gaps, coverageGap(v.data.coverage(k), cnpgKindLabels[k], ""))
	}
	if len(gaps) == 0 {
		return ""
	}
	return sentence(strings.Join(gaps, "; ")) + " Counts built on them are lower bounds."
}

func (a *App) cnpgClusters(c *ui.Context, tk *theme.Tokens) {
	v := a.cnpg
	f := v.fleet
	if len(f.Rows) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Database(), Title: "No PostgreSQL clusters",
				Description: "There are no CloudNativePG Clusters you can read in the namespaces shown."})
		})
		return
	}
	partial := len(f.Incomplete) > 0
	count := func(n int) string {
		if partial {
			if n == 0 {
				return "–"
			}
			return fmt.Sprintf("≥%d", n)
		}
		return fmt.Sprint(n)
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		p := a.pal()
		filter := func(key, label, n string, on bool, pick func()) {
			b := ui.ButtonBase(c.Key(key)).Label(label+" "+n).Row().Gap(6).Padding(3, 10).Radius(999).AlignItems(ui.Center).
				Border(1, cond(on, p.Accent, p.Border)).Background(cond(on, p.AccentMuted, ui.Transparent)).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Text(c, label).FontSize(13).TextColor(cond(on, p.AccentText, p.Text2))
				ui.Text(c, n).Font(fontMono).FontSize(12).TextColor(cond(on, p.AccentText, p.Text))
			})
			if b.Clicked() {
				pick()
			}
		}
		sel := cond(v.attention, 1, 0)
		if a.segments(c.Key("cnpg-seg"), []string{"All clusters", "Needs attention"}, []string{fmt.Sprint(len(f.Rows)), count(f.Attention)}, &sel) {
			v.attention, v.posture = sel == 1, ""
		}
		for _, pc := range cnpgPostureChecks {
			on := v.posture == pc.Filter
			filter("posture-"+pc.Filter, pc.Label, count(f.Posture[pc.Filter]), on, func() {
				v.attention = false
				if on {
					v.posture = ""
				} else {
					v.posture = pc.Filter
				}
			})
		}
		ui.Box(c).Grow(1)
		ui.Box(c.Key("search")).Width(220).Children(func() {
			field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Filter clusters…"})
		})
	})
	rows := v.shownRows()
	if len(rows) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Title: "No clusters match", Description: "No cluster matches this filter."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 150},
		{Title: "Status", Width: 160},
		{Title: "Ready", Width: 64},
		{Title: "Primary", Width: 150},
		{Title: "Replication", MinWidth: 150},
		{Title: "Backups", MinWidth: 170},
		{Title: "PG", Width: 56},
		{Title: "Top problem", MinWidth: 220},
	}
	v.clusterTable.Selected = &v.clusterSel
	v.clusterTable.Key = func(i int) any { return rows[i].Namespace + "/" + rows[i].Name }
	before := v.clusterSel
	ui.Table(c, webTable(c, &v.clusterTable), webCols(cols), len(rows), func(row, col int) {
		r := rows[row]
		switch col {
		case 0:
			ui.Column(c).Children(func() {
				ui.Text(c, r.Name).SingleLine().TruncateMiddle().Tooltip(r.Name)
				ui.Text(c, r.Namespace).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			})
		case 1:
			ui.Box(c).Shrink(0).Children(func() { statusTag(c, r.Status.Text, r.Status.Tone) }).Tooltip(r.Status.Detail)
		case 2:
			text, tone, note := r.readyText()
			ui.Text(c, text).SingleLine().TextColor(toneText(tk, tone)).Tooltip(note)
		case 3:
			ui.Text(c, r.primary()).SingleLine().TruncateMiddle().TextColor(tk.TextSecondary)
		case 4:
			factCell(c, tk, r.Replication)
		case 5:
			factCell(c, tk, r.Protection)
		case 6:
			ui.Text(c, orDefault(r.PGVersion, "—")).SingleLine().TextColor(tk.TextSecondary)
		case 7:
			p := r.topProblem()
			if p == nil {
				ui.Text(c, "—").TextColor(tk.TextTertiary)
				return
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(cnpgSeverityColor(tk, p.Severity))
				ui.Text(c, p.Title).SingleLine().Grow(1).MinWidth(0).Tooltip(p.Detail)
				if n := len(r.Problems) - 1; n > 0 {
					ui.Text(c, fmt.Sprintf("+%d", n)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				}
			})
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.clusterSel != before && v.clusterSel >= 0 && v.clusterSel < len(rows) {
		r := rows[v.clusterSel]
		a.openRef("Cluster", cnpgGroup, r.Namespace, r.Name)
		v.clusterSel = -1
	}
}

func toneText(tk *theme.Tokens, tone Tone) ui.Color {
	switch tone {
	case ToneHealthy:
		return tk.Success
	case ToneDegraded:
		return tk.Warning
	case ToneUnhealthy:
		return tk.Error
	}
	return tk.Text
}

func cnpgSeverityColor(tk *theme.Tokens, s cnpgSeverity) ui.Color {
	switch s {
	case cnpgCritical:
		return tk.Error
	case cnpgWarning:
		return tk.Warning
	}
	return tk.TextTertiary
}

// factCell shows a fact on one line: unknown values in a muted colour, a
// tone only when the fact establishes one.
func factCell(c *ui.Context, tk *theme.Tokens, f fact) {
	color := toneText(tk, f.Tone)
	if f.Unknown {
		color = tk.TextTertiary
	} else if f.Tone == ToneNeutral || f.Tone == ToneHealthy {
		color = tk.TextSecondary
	}
	tip := strings.TrimSpace(strings.Join([]string{f.Detail, f.Source}, " "))
	ui.Text(c, f.Text).SingleLine().TextColor(color).Tooltip(tip)
}

func (a *App) cnpgBackups(c *ui.Context, tk *theme.Tokens) {
	v := a.cnpg
	backups := v.data.list("backups")
	clusters := v.data.list("clusters")
	if len(backups) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.ArchiveRestore(), Title: "No backups",
				Description: orDefault(cnpgListGap(v.data.coverage("backups")), "No CloudNativePG Backups in the last week.")})
		})
		return
	}
	if v.data.BackupsOmitted > 0 {
		ui.Text(c, fmt.Sprintf("Settled backups older than a week are not shown (%d), except each cluster's newest successful one.", v.data.BackupsOmitted)).
			FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	}
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 200},
		{Title: "Cluster", Width: 170},
		{Title: "Outcome", MinWidth: 220},
		{Title: "Method", Width: 140},
		{Title: "Schedule", Width: 150},
		{Title: "Started", Width: 110},
		{Title: "Took", Width: 80},
	}
	v.backupTable.Selected = &v.backupSel
	v.backupTable.Key = func(i int) any { return backups[i].GetNamespace() + "/" + backups[i].GetName() }
	before := v.backupSel
	ui.Table(c, webTable(c, &v.backupTable), webCols(cols), len(backups), func(row, col int) {
		b := backups[row]
		switch col {
		case 0:
			ui.Text(c, b.GetName()).SingleLine().TruncateMiddle().Tooltip(b.GetNamespace() + "/" + b.GetName())
		case 1:
			name := specCluster(b)
			if targetClusterOf(b, clusters) == nil && name != "" {
				ui.Text(c, name+" (earlier)").SingleLine().TextColor(tk.TextTertiary).Tooltip("Made by an earlier Cluster of this name, or a Cluster Radar did not read")
				return
			}
			ui.Text(c, orDefault(name, "—")).SingleLine()
		case 2:
			label, tone := cnpgBackupPhase(str(b.Object, "status", "phase"))
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Shrink(0).Children(func() { statusTag(c, label, tone) })
				if e := str(b.Object, "status", "error"); e != "" {
					ui.Text(c, e).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Grow(1).MinWidth(0).Tooltip(e)
				}
			})
		case 3:
			method := orDefault(str(b.Object, "status", "method"), str(b.Object, "spec", "method"))
			if method == "plugin" {
				method = orDefault(str(b.Object, "spec", "pluginConfiguration", "name"), "plugin")
			}
			ui.Text(c, orDefault(method, "barmanObjectStore")).SingleLine().TruncateMiddle().TextColor(tk.TextSecondary).Tooltip(method)
		case 4:
			ui.Text(c, orDefault(cnpgScheduledBackupOf(b), "On demand")).SingleLine().TextColor(tk.TextSecondary)
		case 5:
			ui.Text(c, ago(backupStarted(b))).SingleLine().TextColor(tk.TextSecondary).Tooltip(localTime(backupStarted(b)))
		case 6:
			start, stop := parseTime(str(b.Object, "status", "startedAt")), parseTime(str(b.Object, "status", "stoppedAt"))
			text := "—"
			if !start.IsZero() && !stop.IsZero() && !stop.Before(start) {
				text = shortDuration(stop.Sub(start))
			}
			ui.Text(c, text).SingleLine().TextColor(tk.TextSecondary)
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.backupSel != before && v.backupSel >= 0 && v.backupSel < len(backups) {
		b := backups[v.backupSel]
		a.openRef("Backup", cnpgGroup, b.GetNamespace(), b.GetName())
		v.backupSel = -1
	}
}

func cnpgListGap(cov integration.KindCoverage) string {
	if cov.State == integration.KindCoverageFull {
		return ""
	}
	return sentence(coverageGap(cov, cnpgKindLabels["backups"], ""))
}

func (a *App) cnpgSchedules(c *ui.Context, tk *theme.Tokens) {
	v := a.cnpg
	scheds := v.data.list("scheduledBackups")
	clusters := v.data.list("clusters")
	backups := v.data.list("backups")
	if len(scheds) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.CalendarClock(), Title: "No backup schedules",
				Description: "No ScheduledBackups in the namespaces shown."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 180},
		{Title: "Cluster", Width: 170},
		{Title: "State", MinWidth: 200},
		{Title: "Runs", MinWidth: 200},
		{Title: "Method", Width: 130},
		{Title: "Last run", Width: 190},
	}
	v.scheduleTable.Selected = &v.scheduleSel
	v.scheduleTable.Key = func(i int) any { return scheds[i].GetNamespace() + "/" + scheds[i].GetName() }
	before := v.scheduleSel
	ui.Table(c, webTable(c, &v.scheduleTable), webCols(cols), len(scheds), func(row, col int) {
		s := scheds[row]
		switch col {
		case 0:
			ui.Text(c, s.GetName()).SingleLine().TruncateMiddle()
		case 1:
			ui.Text(c, orDefault(specCluster(s), "—")).SingleLine()
		case 2:
			label, tone, why := cnpgScheduleState(s, clusters)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Shrink(0).Children(func() { statusTag(c, label, tone) })
				if why != "" {
					ui.Text(c, why).SingleLine().FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Grow(1).MinWidth(0).Tooltip(why)
				}
			})
		case 3:
			cron := str(s.Object, "spec", "schedule")
			reading := v.data.ScheduleReadings[s.GetNamespace()+"/"+s.GetName()]
			if reading == "" {
				ui.Text(c, cron).SingleLine().TextColor(tk.TextSecondary).Tooltip("The operator cannot parse this schedule, or Radar did not read it")
				return
			}
			ui.Text(c, reading).SingleLine().Tooltip("cron " + cron + " (six fields, seconds first)")
		case 4:
			ui.Text(c, orDefault(str(s.Object, "spec", "method"), "barmanObjectStore")).SingleLine().TextColor(tk.TextSecondary)
		case 5:
			ui.Text(c, cnpgLastRun(s, backups)).SingleLine().TextColor(tk.TextSecondary)
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.scheduleSel != before && v.scheduleSel >= 0 && v.scheduleSel < len(scheds) {
		s := scheds[v.scheduleSel]
		a.openRef("ScheduledBackup", cnpgGroup, s.GetNamespace(), s.GetName())
		v.scheduleSel = -1
	}
}

// cnpgScheduleState: a suspended schedule runs nothing, and an enabled one
// whose method has no destination on its Cluster fails every run.
func cnpgScheduleState(s *unstructured.Unstructured, clusters []*unstructured.Unstructured) (string, Tone, string) {
	if suspended, _ := dig(s.Object, "spec", "suspend").(bool); suspended {
		return "Suspended", ToneDegraded, ""
	}
	if b := scheduleBlocker(s, clusters); b != "" {
		return "Blocked", ToneUnhealthy, b
	}
	if targetClusterOf(s, clusters) == nil {
		return "Enabled", ToneNeutral, "Its Cluster " + specCluster(s) + " was not read"
	}
	return "Enabled", ToneHealthy, ""
}

// cnpgLastRun is the schedule's newest Backup and its outcome; only a
// completed Backup is evidence of a successful run.
func cnpgLastRun(s *unstructured.Unstructured, backups []*unstructured.Unstructured) string {
	var newest *unstructured.Unstructured
	for _, b := range backups {
		if b.GetNamespace() == s.GetNamespace() && cnpgScheduledBackupOf(b) == s.GetName() && (newest == nil || backupStarted(b).After(backupStarted(newest))) {
			newest = b
		}
	}
	if newest == nil {
		if t := parseTime(str(s.Object, "status", "lastScheduleTime")); !t.IsZero() {
			return "Submitted " + ago(t) + " · no Backup read"
		}
		return "Not run yet"
	}
	label, _ := cnpgBackupPhase(str(newest.Object, "status", "phase"))
	return label + " · " + ago(backupStarted(newest))
}

func (a *App) cnpgPoolers(c *ui.Context, tk *theme.Tokens) {
	v := a.cnpg
	poolers := v.data.list("poolers")
	if len(poolers) == 0 {
		ui.Box(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Network(), Title: "No poolers",
				Description: "No CloudNativePG Poolers in the namespaces shown."})
		})
		return
	}
	cols := []ui.TableColumn{
		{Title: "Name", MinWidth: 180},
		{Title: "Cluster", Width: 170},
		{Title: "Type", Width: 80},
		{Title: "Pool mode", Width: 110},
		{Title: "Instances", Width: 170},
		{Title: "Paused", Width: 90},
	}
	v.poolerTable.Selected = &v.poolerSel
	v.poolerTable.Key = func(i int) any { return poolers[i].GetNamespace() + "/" + poolers[i].GetName() }
	before := v.poolerSel
	ui.Table(c, webTable(c, &v.poolerTable), webCols(cols), len(poolers), func(row, col int) {
		p := poolers[row]
		switch col {
		case 0:
			ui.Text(c, p.GetName()).SingleLine().TruncateMiddle()
		case 1:
			ui.Text(c, orDefault(specCluster(p), "—")).SingleLine()
		case 2:
			ui.Text(c, orDefault(str(p.Object, "spec", "type"), "rw")).TextColor(tk.TextSecondary)
		case 3:
			ui.Text(c, orDefault(str(p.Object, "spec", "pgbouncer", "poolMode"), "session")).TextColor(tk.TextSecondary)
		case 4:
			want, _ := num(p.Object, "spec", "instances")
			got, ok := num(p.Object, "status", "instances")
			text := fmt.Sprintf("%d desired", want)
			if ok {
				text = fmt.Sprintf("%d of %d scheduled", got, want)
			}
			ui.Text(c, text).SingleLine().TextColor(tk.TextSecondary).Tooltip("The Pooler's status counts scheduled Pods, not ready ones")
		case 5:
			paused, _ := dig(p.Object, "spec", "pgbouncer", "paused").(bool)
			ui.Text(c, map[bool]string{true: "Requested", false: "No"}[paused]).TextColor(tk.TextSecondary)
		}
	}).Grow(1).Basis(0).MinHeight(0)
	if v.poolerSel != before && v.poolerSel >= 0 && v.poolerSel < len(poolers) {
		p := poolers[v.poolerSel]
		a.openRef("Pooler", cnpgGroup, p.GetNamespace(), p.GetName())
		v.poolerSel = -1
	}
}

// cnpgDetailSection leads a Cluster's Overview with the workspace's reading
// of it: its problems, then one line per health dimension.
func (a *App) cnpgDetailSection(c *ui.Context, tk *theme.Tokens, d *detailState) {
	v := a.cnpg
	if d.item.Group != cnpgGroup || d.item.Kind != "Cluster" || !v.loaded {
		return
	}
	r, ok := v.row(d.namespace, d.name)
	if !ok {
		return
	}
	ready, readyTone, readyNote := r.readyText()
	facts := []struct {
		label string
		f     fact
	}{
		{"Instances", fact{Text: ready, Tone: readyTone, Detail: readyNote}},
		{"Primary", fact{Text: r.primary(), Tone: map[bool]Tone{true: ToneDegraded, false: ToneNeutral}[r.PrimaryConflict != ""]}},
		{"Replication", r.Replication},
		{"WAL archiving", r.WAL},
		{"Last backup", cnpgLastBackupLine(r.LastBackup)},
		{"Schedule", r.Schedule},
		{"Destination", r.Destination},
		{"Recovery window", r.Window},
		{"Declarations", r.Declarations},
	}
	if r.PoolersKnown {
		facts = append(facts, struct {
			label string
			f     fact
		}{"Poolers", fact{Text: orDefault(strings.Join(r.Poolers, ", "), "None")}})
	}
	if r.ReplicaSource != "" {
		facts = append(facts, struct {
			label string
			f     fact
		}{"Replica of", fact{Text: r.ReplicaSource, Detail: "A replica cluster: Radar does not assess its feed from the source"}})
	}
	ui.Column(c.Key("cnpg")).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "CloudNativePG").Bold().TextColor(tk.TextSecondary).FontSize(tk.FontSizeSM)
			statusTag(c, r.Status.Text, r.Status.Tone)
		})
		for _, p := range r.Problems {
			a.cnpgProblemRow(c, tk, p, r.Name)
		}
		for _, f := range facts {
			ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, f.label).Width(140).Shrink(0).TextColor(tk.TextSecondary)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					color := toneText(tk, f.f.Tone)
					if f.f.Unknown {
						color = tk.TextTertiary
					} else if f.f.Tone == ToneNeutral {
						color = tk.Text
					}
					ui.Text(c, f.f.Text).Selectable().TextColor(color)
					if f.f.Detail != "" {
						ui.Text(c, f.f.Detail).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
					}
				})
			})
		}
	})
}

func cnpgLastBackupLine(f fact) fact {
	if f.At.IsZero() {
		return f
	}
	f.Text = localTime(f.At) + " (" + ago(f.At) + ")"
	f.Detail = f.Source
	return f
}

func (a *App) cnpgProblemRow(c *ui.Context, tk *theme.Tokens, p cnpgProblem, cluster string) {
	ui.Column(c.Key("problem:"+p.ID)).Gap(4).Padding(10, 12).Radius(tk.BorderRadius).Background(tk.FillQuaternary).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(cnpgSeverityColor(tk, p.Severity))
			ui.Text(c, p.Title).Bold().Grow(1).MinWidth(0).Selectable()
			if p.Severity == cnpgPosture {
				ui.Text(c, "Posture").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			}
		})
		if p.Detail != "" && p.Detail != p.Title {
			ui.Text(c, p.Detail).TextColor(tk.TextSecondary).Selectable()
		}
		if p.Subject.Name != "" && !(p.Subject.Kind == "Cluster" && p.Subject.Name == cluster) {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "About").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
				a.veleroRefLink(c, tk, "subject", p.Subject)
				if len(p.Also) > 0 {
					ui.Text(c, "and "+namesAndMore(p.Also, 3)).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				}
			})
		}
	})
}

var cnpgSubtitles = map[string]string{
	cnpgTabClusters:  "PostgreSQL clusters",
	cnpgTabBackups:   "Backup runs for every cluster. Configured, backed up and restore-tested are separate facts.",
	cnpgTabSchedules: "ScheduledBackups for every cluster, and when each last ran.",
	cnpgTabPoolers:   "PgBouncer Poolers, the clusters they front, and their readiness.",
}
