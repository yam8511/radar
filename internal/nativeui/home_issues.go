package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// issueChip says when an issue began relative to its resource's life: whether
// it ever worked, or stopped working (packages/k8s-ui issue-timing.ts).
func issueChip(is issuesapi.Issue) string {
	basis := is.IssueTimingBasis
	partial := is.OnsetCoverage != nil && is.OnsetCoverage.Unknown > 0
	unknown := is.OnsetUnknown || partial
	if unknown && basis != "owner_condition" && basis != "pod_creation" && basis != "spec" {
		return ""
	}
	if basis == "deletion" && is.IssueTiming != "" {
		return "since deletion"
	}
	grouped := is.Count > 1
	switch is.IssueTiming {
	case "started_after_resource_was_healthy":
		switch {
		case basis == "owner_condition":
			return cond(unknown, "workload regressed · onset unknown", "health regressed")
		case unknown && basis == "pod_creation":
			return cond(grouped, "new pods failed after healthy", "later rollout regressed")
		case is.Category == "node_fault":
			return "fault reported"
		case is.Kind == "Node" && is.Reason == "NotReady":
			return "NotReady"
		}
		return "after healthy"
	case "started_at_resource_creation":
		switch {
		case unknown && basis == "owner_condition":
			return "workload never healthy"
		case unknown && basis == "pod_creation":
			return cond(grouped, "startup pod failures", "pod failed at startup")
		case unknown && basis == "spec":
			return "invalid at first reconcile"
		case is.Kind == "Pod" && (basis == "pod_creation" || basis == "owner_condition"),
			(is.Group == "" || is.Group == "apps") && slices.Contains([]string{"Deployment", "StatefulSet", "DaemonSet", "ReplicaSet"}, is.Kind),
			(is.Group == "" || is.Group == "argoproj.io") && is.Kind == "Rollout":
			return "since deploy"
		}
		return "since creation"
	}
	return ""
}

var homeKindShort = map[string]string{
	"HorizontalPodAutoscaler": "HPA", "VerticalPodAutoscaler": "VPA", "PodDisruptionBudget": "PDB",
	"PersistentVolumeClaim": "PVC", "PersistentVolume": "PV", "CustomResourceDefinition": "CRD",
}

// stillSyncing: the source's kinds are only still loading, which passes on its
// own.
func stillSyncing(s issuesapi.UncheckedSource) bool {
	return s.Source != "helm" && s.Reason == "kind_sync_pending"
}

func (a *App) openIssue(id string) {
	a.issues.focusID = id
	a.setKind(pageIssues)
}

// openWarningEvents shows the Timeline's list at the warnings the cluster kept.
func (a *App) openWarningEvents() {
	tv := a.tl
	tv.showList(true)
	tv.filter = timelineFilter{source: sourceEvents, problems: true}
	tv.mode = timelineMode{width: tv.mode.width, all: true}
	a.setKind(pageTimeline)
}

func (a *App) homeIssues(c *ui.Context, d *Dashboard) {
	p := a.pal()
	h := a.home
	q := &h.issueList
	issues := q.data.Issues
	var gaps []issuesapi.UncheckedSource
	loading := false
	for _, s := range q.data.UncheckedSources {
		if stillSyncing(s) {
			loading = true
		} else {
			gaps = append(gaps, s)
		}
	}
	lines := uncheckedLines(gaps)
	impact := visibilityImpact(q.data.Visibility)
	failed := !q.ok && q.err != nil
	critical := slices.ContainsFunc(issues, func(is issuesapi.Issue) bool { return is.Severity == issuesapi.SeverityCritical })
	color := p.Text3
	switch {
	case critical:
		color = p.Error
	case len(issues) > 0 || failed || impact != "" || len(lines) > 0:
		color = p.Warning
	}
	panel := ui.Column(c).Radius(12).Background(p.Surface).Border(1, p.Border).Clip()
	if h.width < 760 {
		panel.MaxHeight(480)
	}
	panel.Children(func() {
		ui.Row(c).Padding(10, 14).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(color)
			ui.Text(c, "ACTIVE ISSUES").FontSize(12).FontWeight(600).LetterSpacing(0.6).TextColor(p.Text)
			if q.ok && q.loading {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
			count := "..."
			if failed {
				count = "error"
			} else if q.ok {
				count = groupedInt(max(len(issues), q.data.TotalMatched))
			}
			ui.Text(c, count).FontSize(11).FontWeight(600).TextColor(color).Padding(1, 7).Radius(8).Background(color.Alpha(0.15))
			ui.Box(c).Grow(1)
			l := homeLink(c, "View all", 12, p.AccentText)
			if l.Clicked() {
				a.setKind(pageIssues)
			}
		})
		notice := func(text string) {
			ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Padding(8, 14).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Background(p.Warning.Alpha(0.06))
		}
		if q.ok && q.err != nil {
			notice("Issue refresh failed. Showing the last successful result.")
		}
		if impact != "" {
			notice("Limited visibility - " + impact + " Results may be incomplete.")
		}
		if len(lines) > 0 {
			a.homeUnchecked(c, p, lines)
		} else if loading {
			ui.Text(c, "Still loading some resources, so their issues may not show yet.").FontSize(12).TextColor(p.Text3).Wrap().Padding(8, 14)
		}
		switch {
		case failed:
			issuesState(c, p, "Issues unavailable", q.err.Error())
		case !q.ok:
			issuesState(c, p, "Loading issues", "Checking live cluster issues for the selected scope.")
		case len(issues) > 0:
			if n := q.data.TotalMatched; n > len(issues) {
				ui.Text(c, fmt.Sprintf("Showing %d of %d issues. Narrow by namespace to see the rest.", len(issues), n)).FontSize(11).TextColor(p.Text3).Wrap().Padding(8, 14, 0, 14)
			}
			ui.Scroll(c.Key("home-issue-list")).TrackScroll(&h.issues).MaxHeight(760).Shrink(1).Children(func() {
				ui.Column(c).Children(func() {
					for _, is := range issues {
						a.homeIssue(c.Key(is.ID), p, is, len(issues) <= 8)
					}
				})
			})
		case impact != "":
			issuesState(c, p, "No visible active issues", "Radar could not read every workload source in this scope.")
		case len(lines) > 0:
			issuesState(c, p, "No issues found", "Some checks didn’t return a usable result.")
		case loading:
			issuesState(c, p, "No issues found yet", "Radar is still loading some resources.")
		default:
			issuesState(c, p, "No active issues", "No critical or warning issues across the selected scope.")
		}
		if n := d.Health.WarningEvents; n > 0 {
			b := ui.ButtonBase(c.Key("warning-events")).Label(plural(n, "recent warning event", "recent warning events")).Row().Padding(8, 14).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Cursor(ui.CursorPointer).
				Tooltip("Warning events the cluster still keeps. Kubernetes drops events after an hour unless the cluster is set to keep them longer.")
			b.Children(func() {
				ui.Text(c, plural(n, "recent warning event", "recent warning events")).FontSize(12).TextColor(p.Text2)
				ui.Box(c).Grow(1)
				ui.Text(c, "Timeline →").FontSize(12).TextColor(cond(b.Hovered(), p.Text, p.AccentText))
			})
			if b.Clicked() {
				a.openWarningEvents()
			}
		}
	})
}

func issuesState(c *ui.Context, p *palette, title, text string) {
	ui.Column(c).Padding(28, 20).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Text)
		ui.Text(c, text).FontSize(12).TextColor(p.Text3).Wrap().TextAlign(ui.Center)
	})
}

func (a *App) homeUnchecked(c *ui.Context, p *palette, lines []string) {
	h := a.home
	ui.Column(c).Padding(8, 14).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Background(p.Warning.Alpha(0.06)).Children(func() {
		for _, l := range lines {
			cardNote(c, l, p.Text2)
		}
		why := homeLink(c, "Why is this shown?", 12, p.AccentText).AlignSelf(ui.Start)
		if why.Clicked() {
			h.help = !h.help
		}
		if h.help {
			cardNote(c, "Some checks didn’t return a usable result. Issues found by other checks are still shown.", p.Text3)
			cardNote(c, "Radar checks again automatically. If this keeps happening, check Radar’s connection and access to Kubernetes.", p.Text3)
			if a.settingsButton(c, cond(h.issueList.loading, "Checking again…", "Check again"), setSecondary, h.issueList.loading) {
				delete(h.due, "issues")
				a.readHome()
			}
		}
	})
}

func (a *App) homeIssue(c *ui.Context, p *palette, is issuesapi.Issue, long bool) {
	row := ui.ButtonBase(c).Label(issueTitle(is)).Row().Justify(ui.Start).AlignItems(ui.Start).Gap(10).Padding(9, 14).MinWidth(0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(p.Hover)
	}
	if tip := joinParts(" - ", is.Reason, is.Message); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).MarginTop(4).Shrink(0).Background(severityColor(p, is.Severity))
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, issueTitle(is)).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0).Grow(1).Basis(0)
				if chip := issueChip(is); chip != "" {
					ui.Text(c, chip).FontSize(10).TextColor(p.Text3).Padding(0, 5).Radius(4).Background(p.Elevated).SingleLine().Shrink(0)
				}
				if !is.FirstSeen.IsZero() {
					partial := is.OnsetCoverage != nil && is.OnsetCoverage.Unknown > 0
					ui.Text(c, floorIf(partial)+compactAge(is.FirstSeen)).FontSize(10).TextColor(p.Text3).Shrink(0).Tooltip(issueAgeTitle(is))
				}
			})
			ui.Row(c).Gap(6).MinWidth(0).Children(func() {
				ui.Text(c, orDefault(homeKindShort[is.Kind], is.Kind)).FontSize(11).TextColor(p.Text3).Shrink(0)
				ui.Text(c, is.Name).FontSize(11).TextColor(p.Text2).SingleLine().TruncateMiddle().MinWidth(0)
				if is.Namespace != "" {
					ui.Text(c, is.Namespace).FontSize(11).TextColor(p.Text3).SingleLine().MinWidth(0).Shrink(2)
				}
			})
			if is.Message != "" {
				ui.Text(c, strings.TrimSpace(is.Message)).FontSize(11).TextColor(p.Text3).MaxLines(cond(long, 2, 1))
			}
		})
		if _, _, ready := a.ai.chosen(); ready && row.Hovered() {
			if a.iconButton(c.Key("investigate"), lucide.Sparkles(), "Investigate", p.AccentText) {
				a.startInvestigation(aiStart{Kind: is.Kind, Group: is.Group, Namespace: is.Namespace, Name: is.Name, IssueID: is.ID})
			}
		}
	})
	if row.Clicked() {
		a.openIssue(is.ID)
	}
}
