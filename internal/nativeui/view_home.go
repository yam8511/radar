package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) pagePane(c *ui.Context, tk *theme.Tokens) {
	switch a.page {
	case pageHome:
		a.homePage(c, tk)
	case pageTopology:
		a.topologyPage(c, tk)
	case pageTimeline:
		a.timelinePage(c, tk)
	case pageHelm:
		a.helmPage(c, tk)
	case pageAudit:
		a.auditPage(c, tk)
	case pageUpgrade:
		a.upgradePage(c, tk)
	case pageKagent:
		a.kagentPage(c, tk)
	case pageSandbox:
		a.sandboxPage(c, tk)
	case pageSubstrate:
		a.substratePage(c, tk)
	case pageCapacity:
		a.capacityPage(c, tk)
	case pageCNPG:
		a.cnpgPage(c, tk)
	case pageVelero:
		a.veleroPage(c, tk)
	case pageGitea:
		a.giteaPage(c, tk)
	case pageAI:
		a.aiPage(c, tk)
	}
}

// pageHeader is a page's title row; extra builds what goes on its right.
func pageHeader(c *ui.Context, tk *theme.Tokens, title, subtitle string, loading bool, extra func()) {
	ui.Row(c).Shrink(0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(20).Bold()
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			}
		})
		if loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
		ui.Box(c).Grow(1)
		if extra != nil {
			extra()
		}
	})
}

func card(c *ui.Context, tk *theme.Tokens, title string, body func()) ui.Element {
	return ui.Column(c).Padding(16).Gap(12).MinWidth(0).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
		if title != "" {
			ui.Text(c, title).Bold()
		}
		body()
	})
}

func (a *App) homePage(c *ui.Context, tk *theme.Tokens) {
	h := a.home
	d := h.data
	sub := ""
	if h.loaded && h.err == nil {
		sub = strings.TrimSpace(strings.Join([]string{d.Cluster.Name, d.Cluster.Platform, d.Cluster.Version}, " · "))
	}
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Home", sub, h.loading, nil)
		if h.err != nil {
			feedback.Alert(c, "Could not read the cluster summary", feedback.AlertProps{Type: feedback.Error, Description: h.err.Error(), Selectable: true})
		}
		if !h.loaded {
			ui.Box(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			return
		}
		if note := homeCoverage(d); note != "" {
			feedback.Alert(c, note, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
		ui.Scroll(c.Key("home-scroll")).TrackScroll(&h.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Gap(12).PaddingBottom(16).Children(func() {
				a.homeStats(c, tk, d)
				ui.Grid(c).ColumnTracks(ui.Fr(1).Min(320), ui.Fr(1).Min(320)).Gap(12).Children(func() {
					card(c, tk, "Capacity", func() { capacityCard(c, tk, d) })
					card(c, tk, "Pods", func() { podPhases(c, tk, d) })
				})
				ui.Grid(c).ColumnTracks(ui.Fr(1).Min(320), ui.Fr(1).Min(320)).Gap(12).AlignItems(ui.Start).Children(func() {
					card(c, tk, fmt.Sprintf("Problems (%d)", len(d.Problems)), func() { a.problemList(c, tk, d.Problems) })
					card(c, tk, "Recent changes", func() { a.changeList(c, tk, d.RecentChanges) })
				})
				card(c, tk, "Workloads", func() { workloadCounts(c, tk, d) })
			})
		})
	})
}

// homeCoverage says when the summary leaves things out, so a missing count
// never reads as zero.
func homeCoverage(d Dashboard) string {
	var parts []string
	if d.AccessRestricted {
		parts = append(parts, "you cannot read any namespace")
	}
	if len(d.ResourceCounts.Restricted) > 0 {
		parts = append(parts, "not counted for lack of access: "+strings.Join(d.ResourceCounts.Restricted, ", "))
	}
	if len(d.PartialData) > 0 {
		parts = append(parts, "still loading: "+strings.Join(d.PartialData, ", "))
	}
	if d.NodesFailed {
		parts = append(parts, "Nodes could not be loaded yet")
	}
	if d.NodesUncollected {
		parts = append(parts, "Radar cannot list Nodes, so Node figures are missing")
	}
	if len(parts) == 0 {
		return ""
	}
	s := strings.Join(parts, "; ")
	return strings.ToUpper(s[:1]) + s[1:]
}

func (a *App) homeStats(c *ui.Context, tk *theme.Tokens, d Dashboard) {
	rc := d.ResourceCounts
	type stat struct {
		label, value, detail string
		bad                  bool
		open                 string
	}
	stats := []stat{
		{"Nodes", fmt.Sprintf("%d/%d", rc.Nodes.Ready, rc.Nodes.Total), "ready", rc.Nodes.NotReady > 0, "nodes"},
		{"Pods", fmt.Sprintf("%d/%d", rc.Pods.Running, rc.Pods.Total), "running", rc.Pods.Failed > 0, "pods"},
		{"Deployments", fmt.Sprintf("%d/%d", rc.Deployments.Available, rc.Deployments.Total), "available", rc.Deployments.Unavailable > 0, "deployments.apps"},
		{"Problems", fmt.Sprint(len(d.Problems)), fmt.Sprintf("%d warning events", d.Health.WarningEvents), len(d.Problems) > 0, pageTimeline},
	}
	ui.Grid(c).Columns(4).Gap(12).Children(func() {
		for i, s := range stats {
			el := ui.ButtonBase(c.Key(i)).Label(s.label).Column().Gap(4).Padding(16).Radius(tk.BorderRadiusLG).
				Background(tk.BgContainer).Border(1, tk.BorderSecondary).Disabled(s.open == "")
			el.Children(func() {
				ui.Text(c, s.label).TextColor(tk.TextSecondary)
				color := tk.Text
				if s.bad {
					color = tk.Error
				}
				ui.Text(c, s.value).FontSize(26).Bold().TextColor(color)
				ui.Text(c, s.detail).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
			})
			if el.Clicked() {
				if s.open == pageTimeline {
					a.tl.onlyProblems = true
				}
				a.setKind(s.open)
			}
		}
	})
}

func capacityCard(c *ui.Context, tk *theme.Tokens, d Dashboard) {
	m := d.Metrics
	if m == nil || (m.CPU == nil && m.Memory == nil) {
		ui.Text(c, "No Node capacity to show.").TextColor(tk.TextSecondary)
		return
	}
	row := func(label string, s *MetricSummary, format func(int64) string) {
		if s == nil || s.CapacityMillis <= 0 {
			return
		}
		ui.Column(c.Key(label)).Gap(6).Children(func() {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, label).Bold()
				ui.Box(c).Grow(1)
				ui.Text(c, "of "+format(s.CapacityMillis)).TextColor(tk.TextSecondary)
			})
			cap := float64(s.CapacityMillis)
			levels := &ui.MeterLevels{Warning: 0.8 * cap, Critical: 0.95 * cap}
			if m.UsageAvailable {
				ui.Meter(c, float64(s.UsageMillis), 0, cap, levels).Label(label + " used")
			}
			if !m.RequestsUnavailable && !m.RequestsLoading {
				ui.Meter(c, float64(s.RequestsMillis), 0, cap, &ui.MeterLevels{NormalColor: tk.Info}).Label(label + " requested")
			}
			var parts []string
			if m.UsageAvailable {
				parts = append(parts, fmt.Sprintf("%s used (%d%%)", format(s.UsageMillis), s.UsagePercent))
			} else {
				parts = append(parts, "usage unknown (no metrics-server)")
			}
			switch {
			case m.RequestsLoading:
				parts = append(parts, "requests still loading")
			case m.RequestsUnavailable:
				parts = append(parts, "requests unknown (no access to Pods)")
			default:
				parts = append(parts, fmt.Sprintf("%s requested (%d%%)", format(s.RequestsMillis), s.RequestPercent))
			}
			ui.Text(c, strings.Join(parts, " · ")).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		})
	}
	row("CPU", m.CPU, formatMillicores)
	row("Memory", m.Memory, func(mib int64) string { return formatBytes(float64(mib) * 1024 * 1024) })
}

func formatMillicores(m int64) string {
	if m >= 1000 {
		return trimFloat(float64(m)/1000) + " cores"
	}
	return fmt.Sprintf("%dm", m)
}

func formatBytes(b float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for b >= 1024 && i < len(units)-1 {
		b /= 1024
		i++
	}
	return trimFloat(b) + " " + units[i]
}

func trimFloat(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	return strings.TrimSuffix(s, ".0")
}

func podPhases(c *ui.Context, tk *theme.Tokens, d Dashboard) {
	p := d.ResourceCounts.Pods
	other := p.Total - p.Running - p.Pending - p.Failed - p.Succeeded
	type part struct {
		label string
		n     int
		color ui.Color
	}
	parts := []part{
		{"Running", p.Running, tk.Success},
		{"Pending", p.Pending, tk.Warning},
		{"Failed", p.Failed, tk.Error},
		{"Succeeded", p.Succeeded, tk.Info},
		{"Other", max(other, 0), tk.TextQuaternary},
	}
	if p.Total == 0 {
		ui.Text(c, "No Pods.").TextColor(tk.TextSecondary)
		return
	}
	values := make([]float64, len(parts))
	for i, x := range parts {
		values[i] = float64(x.n)
	}
	slices := chart.Pie(values, 0.02)
	ui.Row(c).Gap(24).AlignItems(ui.Center).Children(func() {
		const size, outer, inner = 140, 68, 46
		ui.Box(c).Size(size, size).Shrink(0).Label(fmt.Sprintf("%d Pods", p.Total)).Draw(func(pt *ui.Painter, r ui.Rect) {
			for i, s := range slices {
				if values[i] > 0 {
					pt.FillPath(chart.Sector(r.X+size/2, r.Y+size/2, inner, outer, s), parts[i].color)
				}
			}
		}).Children(func() {
			ui.Column(c).Fill().Center().Children(func() {
				ui.Text(c, fmt.Sprint(p.Total)).FontSize(22).Bold()
				ui.Text(c, "Pods").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			})
		})
		ui.Column(c).Gap(6).Children(func() {
			for _, x := range parts {
				if x.n == 0 {
					continue
				}
				ui.Row(c.Key(x.label)).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(10, 10).Radius(5).Background(x.color)
					ui.Text(c, x.label).Width(90)
					ui.Text(c, fmt.Sprint(x.n)).Bold()
				})
			}
		})
	})
}

func (a *App) problemList(c *ui.Context, tk *theme.Tokens, problems []DashboardProblem) {
	if len(problems) == 0 {
		display.Empty(c, display.EmptyProps{Description: "Nothing needs attention"})
		return
	}
	ui.Column(c).Gap(2).Children(func() {
		for i, p := range problems {
			if i >= 50 {
				ui.Text(c, fmt.Sprintf("and %d more", len(problems)-i)).TextColor(tk.TextSecondary)
				break
			}
			row := ui.ButtonBase(c.Key(i)).Label(p.Kind + " " + p.Name).Row().Gap(10).Padding(8).AlignItems(ui.Start).Radius(tk.BorderRadius)
			row.Children(func() {
				tone := ToneDegraded
				if p.Severity == "critical" {
					tone = ToneUnhealthy
				}
				ui.Box(c).Width(84).Shrink(0).Children(func() { statusTag(c, p.Reason, tone) })
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, refLabel(p.Kind, p.Namespace, p.Name)).SingleLine().TruncateMiddle()
					if p.Message != "" {
						ui.Text(c, p.Message).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).MaxLines(2)
					}
				})
				if p.Duration != "" {
					ui.Text(c, p.Duration).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Shrink(0)
				}
			})
			if row.Clicked() {
				a.openRef(p.Kind, p.Group, p.Namespace, p.Name)
			}
		}
	})
}

func refLabel(kind, ns, name string) string {
	if ns == "" {
		return kind + " " + name
	}
	return kind + " " + ns + "/" + name
}

func (a *App) changeList(c *ui.Context, tk *theme.Tokens, changes []DashboardChange) {
	if len(changes) == 0 {
		display.Empty(c, display.EmptyProps{Description: "No changes seen yet"})
		return
	}
	ui.Column(c).Gap(2).Children(func() {
		for i, ch := range changes {
			row := ui.ButtonBase(c.Key(i)).Label(ch.Kind + " " + ch.Name).Row().Gap(10).Padding(8).AlignItems(ui.Start).Radius(tk.BorderRadius)
			row.Children(func() {
				ui.Text(c, ch.ChangeType).Width(56).Shrink(0).FontSize(tk.FontSizeSM).TextColor(changeColor(tk, ch.ChangeType))
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, refLabel(ch.Kind, ch.Namespace, ch.Name)).SingleLine().TruncateMiddle()
					if ch.Summary != "" {
						ui.Text(c, ch.Summary).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).MaxLines(2)
					}
				})
				ui.Text(c, ago(ch.Timestamp)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Shrink(0)
			})
			if row.Clicked() && ch.ChangeType != "delete" {
				a.openRef(ch.Kind, "", ch.Namespace, ch.Name)
			}
		}
	})
}

func changeColor(tk *theme.Tokens, typ string) ui.Color {
	switch typ {
	case "add":
		return tk.Success
	case "delete":
		return tk.Error
	}
	return tk.Info
}

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func workloadCounts(c *ui.Context, tk *theme.Tokens, d Dashboard) {
	rc := d.ResourceCounts
	type row struct {
		label   string
		total   int
		ok, bad int
		okWord  string
		badWord string
	}
	rows := []row{
		{"Deployments", rc.Deployments.Total, rc.Deployments.Available, rc.Deployments.Unavailable, "available", "unavailable"},
		{"StatefulSets", rc.StatefulSets.Total, rc.StatefulSets.Ready, rc.StatefulSets.Unready, "ready", "not ready"},
		{"DaemonSets", rc.DaemonSets.Total, rc.DaemonSets.Ready, rc.DaemonSets.Unready, "ready", "not ready"},
		{"Jobs", rc.Jobs.Total, rc.Jobs.Succeeded, rc.Jobs.Failed, "succeeded", "failed"},
		{"CronJobs", rc.CronJobs.Total, rc.CronJobs.Active, rc.CronJobs.Suspended, "active", "suspended"},
		{"PersistentVolumeClaims", rc.PVCs.Total, rc.PVCs.Bound, rc.PVCs.Pending, "bound", "pending"},
	}
	ui.Grid(c).ColumnTracks(ui.Fr(1).Min(160), ui.Fixed(60), ui.Fr(2)).GapX(16).GapY(8).AlignItems(ui.Center).Children(func() {
		for _, r := range rows {
			ui.Text(c, r.label)
			ui.Text(c, fmt.Sprint(r.total)).Bold()
			ui.Row(c).Gap(8).Children(func() {
				if r.ok > 0 {
					display.Tag(c, fmt.Sprintf("%d %s", r.ok, r.okWord), display.TagProps{Color: display.TagSuccess})
				}
				if r.bad > 0 {
					color := display.TagError
					if r.badWord == "suspended" || r.badWord == "pending" {
						color = display.TagWarning
					}
					display.Tag(c, fmt.Sprintf("%d %s", r.bad, r.badWord), display.TagProps{Color: color})
				}
			})
		}
		ui.Text(c, "Services · Ingresses · ConfigMaps · Secrets").TextColor(tk.TextSecondary)
		ui.Box(c)
		ui.Text(c, fmt.Sprintf("%d · %d · %d · %d", rc.Services, rc.Ingresses, rc.ConfigMaps, rc.Secrets)).TextColor(tk.TextSecondary)
	})
}
