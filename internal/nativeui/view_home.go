package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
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

func refLabel(kind, ns, name string) string {
	if ns == "" {
		return kind + " " + name
	}
	return kind + " " + ns + "/" + name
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
