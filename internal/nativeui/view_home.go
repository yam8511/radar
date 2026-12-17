package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) pagePane(c *ui.Context, tk *theme.Tokens) {
	switch a.page {
	case pageHome:
		a.homePage(c, tk)
	case pageIssues:
		a.issuesPage(c, tk)
	case pageApplications:
		a.applicationsPage(c, tk)
	case pageTraffic:
		a.trafficPage(c, tk)
	case pageCost:
		a.costPage(c, tk)
	case pageTopology:
		a.topologyPage(c, tk)
	case pageTimeline:
		a.timelinePage(c, tk)
	case pageHelm:
		a.helmPage(c, tk)
	case pageAudit, pageUpgrade, pageVulns:
		a.checksPage(c, tk)
	case pageKagent:
		a.kagentPage(c, tk)
	case pageSandbox:
		a.sandboxPage(c, tk)
	case pageSubstrate:
		a.substratePage(c, tk)
	case pageCapacity:
		a.capacityPage(c, tk)
	case pageGPUs:
		a.gpusPage(c, tk)
	case pageCompare:
		a.comparePage(c, tk)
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
	p := paletteFor(tk.Dark)
	ui.Row(c).Shrink(0).Gap(16).AlignItems(ui.Center).Children(func() {
		if icon, ok := pageIcons[title]; ok {
			ui.Box(c).Size(40, 40).Shrink(0).Center().Children(func() {
				ui.Icon(c, icon()).FontSize(32).TextColor(p.AccentText)
			})
		}
		ui.Column(c).Gap(2).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(p.Text)
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(14).TextColor(p.Text2)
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
	return webCard(c, tk, title, "", body)
}

// webCard is the web UI's card: a header bar with the title and what it
// covers, set off by a rule, over the body.
func webCard(c *ui.Context, tk *theme.Tokens, title, sub string, body func()) ui.Element {
	p := paletteFor(tk.Dark)
	return ui.Column(c).MinWidth(0).Radius(14).Background(p.Surface).Border(1, p.Border).Children(func() {
		if title != "" {
			ui.Row(c).Padding(14, 20).Gap(12).AlignItems(ui.Baseline).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(p.Text).Shrink(0)
				if sub != "" {
					ui.Text(c, sub).FontSize(14).TextColor(p.Text2).SingleLine().Shrink(1).MinWidth(0)
				}
			})
		}
		ui.Column(c).Padding(16, 20).Gap(12).MinWidth(0).Children(body)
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

// pageIcons are the icons the web UI heads its pages with.
var pageIcons = map[string]func() *ui.SVG{
	"Helm":              lucide.ShipWheel,
	"Topology":          lucide.Network,
	"Timeline":          lucide.Clock,
	"Best practices":    lucide.ClipboardCheck,
	"Upgrade impact":    lucide.CircleArrowUp,
	"Vulnerabilities":   lucide.ShieldAlert,
	"Issues":            lucide.TriangleAlert,
	"Applications":      lucide.Boxes,
	"Live Traffic":      lucide.Activity,
	"Capacity":          lucide.Gauge,
	"Capacity overview": lucide.Server,
	"Databases":         lucide.Database,
	"Backup & restore":  lucide.ArchiveRestore,
	"kagent":            lucide.Bot,
	"Agent Sandbox":     lucide.Boxes,
	"Agent Substrate":   lucide.Bot,
	"Gitea Actions":     lucide.Workflow,
	"AI investigations": lucide.Sparkles,
	"Cost":              lucide.Coins,
	"GPUs":              lucide.Cpu,
	"Cost Insights":     lucide.Coins,
}
