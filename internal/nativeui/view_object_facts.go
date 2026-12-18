package nativeui

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// objectFactsStart is what comes before an object's own facts: what is wrong
// with it, and with what it refers to.
func (a *App) objectFactsStart(c *ui.Context, tk *theme.Tokens, d *detailState) {
	p := a.pal()
	f := d.facts
	if f == nil {
		a.appOverviewLead(c, d)
		return
	}
	if n := len(f.issues.data.Issues); n > 0 {
		ui.Column(c.Key("issues")).Gap(8).Children(func() {
			factsHeading(c, p, lucide.TriangleAlert(), fmt.Sprintf("Operational issues (%d)", n))
			for i, is := range f.issues.data.Issues {
				a.issueRow(c.Key(fmt.Sprint("issue", i, is.ID)), tk, f.issues, is)
			}
		})
	}
	a.appOverviewLead(c, d)
	switch {
	case d.item.Kind == "HorizontalPodAutoscaler":
		a.hpaChart(c.Key("hpa"), p, d)
	case d.item.Kind == "PersistentVolumeClaim":
		a.pvcUsage(c.Key("pvc"), p, d)
	}
	a.reachHint(c, p, d)
	for i, g := range d.read.RelatedFindings {
		a.relatedFindings(c.Key(fmt.Sprint("related", i)), tk, p, f, g)
	}
}

func factsHeading(c *ui.Context, p *palette, icon *ui.SVG, text string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(15).TextColor(p.Text3)
		ui.Text(c, text).FontSize(12).FontWeight(600).TextColor(p.Text2)
	})
}

func (a *App) relatedFindings(c *ui.Context, tk *theme.Tokens, p *palette, f *objectFacts, g issuesapi.RelatedFindingsGroup) {
	limits := relatedLimits(g)
	if len(g.Findings) == 0 && len(limits) == 0 {
		return
	}
	ui.Column(c).Gap(8).Children(func() {
		heading := "Related findings"
		if n := len(g.Findings); n > 0 {
			heading = fmt.Sprintf("Related findings (%d)", n)
		}
		factsHeading(c, p, lucide.Info(), heading)
		for i, is := range g.Findings {
			a.issueRow(c.Key(fmt.Sprint("issue", i, is.ID)), tk, f.issues, is)
		}
		v := g.AssociatedVia
		name := v.Kind + " " + strings.TrimPrefix(v.Namespace+"/"+v.Name, "/") + cond(v.Group != "", " ("+v.Group+")", "")
		ui.Row(c).Gap(4).Wrap().Children(func() {
			ui.Text(c, "Via").FontSize(12).TextColor(p.Text2)
			if inlineLink(c.Key("via"), p, name) {
				a.openRef(v.Kind, v.Group, v.Namespace, v.Name)
			}
		})
		ui.Text(c, "These findings concern the linked resources; this resource's status is reported separately.").FontSize(12).TextColor(p.Text2).Wrap()
		for i, l := range limits {
			ui.Text(c.Key(i), l).FontSize(12).TextColor(p.Text2).Wrap()
		}
	})
}

// objectFactsEnd is what comes after them: what policies and audits say.
func (a *App) objectFactsEnd(c *ui.Context, d *detailState) {
	if d.facts == nil {
		return
	}
	p := a.pal()
	a.policySection(c.Key("policy"), p, d.facts)
	a.auditSection(c.Key("audit"), p, d.facts)
}

func (a *App) policySection(c *ui.Context, p *palette, f *objectFacts) {
	note := func(text string, color ui.Color) {
		appPanel(c, p, "Policy", func() { ui.Text(c, text).FontSize(13).TextColor(color).Wrap() })
	}
	r := f.policy
	switch {
	case statusCode(f.policyErr) == http.StatusForbidden:
		note("You don’t have permission to view policy results in this namespace.", p.Text3)
		return
	case statusCode(f.policyErr) == http.StatusNotFound:
		return
	case f.policyErr != nil:
		note("Could not load policy results: "+f.policyErr.Error(), p.Error)
		return
	case r == nil || r.Status == "not_installed":
		return
	case !r.Evaluated:
		text := cond(r.Status == "warmup", "Policy results are still loading from the cluster.", "Policy results are unavailable, so this resource has not been checked.")
		note(text+cond(r.ReasonCode != "", " ("+r.ReasonCode+")", ""), p.Text3)
		return
	}
	appPanel(c, p, "Policy", func() {
		switch {
		case r.checked() == 0:
			ui.Text(c, "No policy applies to this resource.").FontSize(13).TextColor(p.Text3)
		case len(r.Findings) == 0:
			ui.Text(c, cond(r.partial(), "", "All ")+plural(r.Counts.Pass, "check", "checks")+" passing.").FontSize(13).TextColor(p.Text2)
		default:
			for i, x := range r.Findings {
				label, ink := x.Result, p.Text2
				switch strings.ToLower(x.Result) {
				case "fail":
					label, ink = "Fail", p.Error
				case "warn":
					label, ink = "Warn", p.Warning
				case "error":
					label, ink = "Error", p.Alert
				case "skip":
					label = "Skipped"
				}
				ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
					appChip(c, p, label, ink)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, x.Policy+cond(x.Rule != "" && x.Rule != x.Policy, " · "+x.Rule, "")).FontSize(13).TextColor(p.Text).SingleLine()
						if x.Message != "" {
							ui.Text(c, x.Message).FontSize(12).TextColor(p.Text2).Wrap()
						}
					})
				})
			}
			if n := r.Counts.Pass; n > 0 {
				ui.Text(c, fmt.Sprintf("%d other %s passing", n, cond(n == 1, "check", "checks"))).FontSize(12).TextColor(p.Text3)
			}
		}
		if n := r.WithheldByFamily; n > 0 {
			ui.Text(c, cond(n == 1, "1 result is not shown here because you don’t have permission to read the report it came from.",
				fmt.Sprintf("%d results are not shown here because you don’t have permission to read the reports they came from.", n))).FontSize(12).TextColor(p.Text3).Wrap()
		}
		if len(r.DeniedGroups) > 0 {
			ui.Text(c, fmt.Sprintf("Some policy results could not be read (%s), so this list may be incomplete.", strings.Join(r.DeniedGroups, ", "))).FontSize(12).TextColor(p.Text3).Wrap()
		}
		if !r.LiveUpdates {
			ui.Text(c, "These results are not updating live.").FontSize(12).TextColor(p.Text3)
		}
	})
}

func (a *App) auditSection(c *ui.Context, p *palette, f *objectFacts) {
	if len(f.audit) == 0 {
		return
	}
	high := 0
	for _, x := range f.audit {
		if x.Severity == "danger" {
			high++
		}
	}
	appPanel(c, p, "", func() {
		head := ui.ButtonBase(c.Key("head")).Label("Audit Findings").Row().Gap(8).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
		head.Children(func() {
			ui.Icon(c, cond(f.auditOpen, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(15).TextColor(p.Text3)
			ui.Icon(c, lucide.ClipboardCheck()).FontSize(15).TextColor(p.Text2)
			ui.Text(c, "Audit Findings").FontSize(14).FontWeight(600).TextColor(p.Text)
			if high > 0 {
				small(c, fmt.Sprintf("%d high", high), p.Error)
			}
			if n := len(f.audit) - high; n > 0 {
				small(c, fmt.Sprintf("%d medium", n), p.Warning)
			}
		})
		if head.Clicked() {
			f.auditOpen = !f.auditOpen
		}
		if !f.auditOpen {
			return
		}
		for i, x := range f.audit {
			bad := x.Severity == "danger"
			ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Icon(c, cond(bad, lucide.ShieldAlert(), lucide.TriangleAlert())).FontSize(14).TextColor(cond(bad, p.Error, p.Warning)).Shrink(0)
				ui.Text(c, x.Message).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0)
				ui.Text(c, x.Category).FontSize(10).FontWeight(500).TextColor(p.Text3).Shrink(0)
			})
		}
		ui.Row(c.Key("all")).Children(func() {
			if inlineLink(c, p, "View all findings") {
				a.showPage(pageAudit)
			}
		})
	})
}
