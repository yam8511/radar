package nativeui

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// The web's Capacity primitives the Pool page and Demand draw with.

// capPoolLevelSeverity is the web's healthToSeverity for a health level.
func capPoolLevelSeverity(l health.Level) string {
	switch l {
	case health.LevelHealthy:
		return "success"
	case health.LevelDegraded:
		return "warning"
	case sandboxAlert:
		return "alert"
	case health.LevelUnhealthy:
		return "error"
	case health.LevelNeutral:
		return "info"
	}
	return "neutral"
}

func capPoolReadyBadge(c *ui.Context, ready *bool) ui.Element {
	switch {
	case ready == nil:
		return capBadge(c, "Status unknown", "neutral")
	case *ready:
		return capBadge(c, "Ready", "success")
	}
	return capBadge(c, "Unready", "error")
}

func capPoolNodeBadge(c *ui.Context, n *capacityapi.NodeMember) ui.Element {
	if n.Lifecycle != nil {
		return capBadge(c, n.Lifecycle.Label, capPoolLevelSeverity(n.Lifecycle.Level))
	}
	label, sev := "Ready (condition)", "success"
	switch {
	case n.Ready != nil && !*n.Ready:
		label, sev = "NotReady (condition)", "error"
	case n.Ready == nil:
		label, sev = "Readiness unknown", "neutral"
	case n.Cordoned:
		label, sev = "Cordoned", "warning"
	}
	return capBadge(c, label, sev).Tooltip("Kubernetes readiness only; removal status is unavailable from this Radar.")
}

func capPoolClaimBadge(c *ui.Context, stage capacityapi.ClaimStage) ui.Element {
	switch stage {
	case "", capacityapi.ClaimStageUnknown:
		return capBadge(c, "Unknown", "neutral")
	case capacityapi.ClaimStageFailed:
		return capBadge(c, string(stage), "error")
	case capacityapi.ClaimStageTerminating, capacityapi.ClaimStagePending:
		return capBadge(c, string(stage), "warning")
	case capacityapi.ClaimStageReady:
		return capBadge(c, string(stage), "success")
	}
	return capBadge(c, string(stage), "info")
}

func capPoolConditionBadge(c *ui.Context, s capacityapi.ConditionStatus) ui.Element {
	switch s {
	case capacityapi.ConditionTrue:
		return capBadge(c, string(s), "success")
	case capacityapi.ConditionFalse:
		return capBadge(c, string(s), "warning")
	}
	return capBadge(c, string(s), "neutral")
}

func capPoolSeverityBadge(c *ui.Context, s issuesapi.Severity) ui.Element {
	return capBadge(c, string(s), cond(s == issuesapi.SeverityCritical, "error", "warning")).Shrink(0)
}

// capPoolDeniedBadge is the web's DeniedBadge: unavailable, never zero.
func capPoolDeniedBadge(c *ui.Context) ui.Element {
	return capBadge(c, "Unavailable — Pod access denied", "warning").
		Tooltip("Pod access is denied. This value cannot be computed — it is unavailable, not zero.")
}

// capPoolQuantity is the web's QuantityInline: the one-line value with its
// certainty, or what stands in for an empty observation.
func capPoolQuantity(c *ui.Context, tk *theme.Tokens, p *palette, o *capacityapi.QuantityObservation, empty string) {
	text := capQuantityText(o, 4)
	ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
		switch {
		case text != "":
			mono(c, text, p.Text2).Tooltip(capPoolTitle(o, ""))
			if o.Certainty != capacityapi.CertaintyExact {
				capCertaintyGlyph(c, tk, o.Certainty, "")
			}
		case o == nil:
			small(c, empty, p.Text3)
		case o.Certainty == capacityapi.CertaintyUnknown:
			small(c, "Unknown", p.Text3).Tooltip(capPoolTitle(o, ""))
		case o.Certainty == capacityapi.CertaintyExact:
			// Only an exact observation proves the zero.
			mono(c, "0", p.Text2).Tooltip(capPoolTitle(o, ""))
		default:
			small(c, empty, p.Text3)
			capCertaintyGlyph(c, tk, o.Certainty, "")
		}
	})
}

// capPoolBar is the web's ResourceBar in its quiet scheme: brand-calm fill,
// amber only at 90% and over, never red. Inline draws label · track · percent.
func capPoolBar(c *ui.Context, p *palette, used, total string, percent float64, inline bool, label, tip string) {
	clamped := math.Max(0, math.Min(percent, 100))
	if math.IsNaN(clamped) {
		clamped = 0
	}
	fill := ui.RGB(0x34, 0xD3, 0x99)
	if clamped >= 90 {
		fill = ui.RGB(0xF5, 0x9E, 0x0B)
	}
	track := func(h float32) {
		ui.Box(c.Key("track")).Height(h).Radius(h/2).Border(1, p.Border).Background(p.Elevated).Grow(1).MinWidth(48).Children(func() {
			ui.Box(c).Height(h).Radius(h / 2).Background(fill).WidthPercent(float32(clamped))
		})
	}
	pct := fmt.Sprintf("%d%%", int(math.Round(percent)))
	var e ui.Element
	if inline {
		e = ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, label).FontSize(10).FontWeight(500).TextColor(p.Text3).Width(28).Shrink(0).SingleLine()
			track(4)
			ui.Text(c, pct).Font(fontMono).FontSize(10.5).TextColor(p.Text2).Width(32).TextAlign(ui.End).Shrink(0).SingleLine()
		})
	} else {
		e = ui.Column(c).Gap(2).MinWidth(0).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Baseline).MinWidth(0).Children(func() {
				ui.Text(c, used+" / "+total).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Grow(1)
				ui.Text(c, pct).Font(fontMono).FontSize(10).TextColor(p.Text3).Shrink(0)
			})
			track(6)
		})
	}
	if tip != "" {
		e.Tooltip(tip)
	}
}

// capPoolUsageInline is the web's ActualUsageInline.
func capPoolUsageInline(c *ui.Context, p *palette, u *capacityapi.UsageObservation, cov *capacityapi.SourceCoverage) {
	if u == nil {
		ui.Text(c, capPoolMissingUsage(cov)).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		return
	}
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		if capPoolStale(cov) {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				capBadge(c, "Stale sample", "warning")
				if len(u.Utilization) > 0 {
					small(c, capTimestamp(u.Quantity.AsOf), p.Text3)
				}
			})
		}
		if len(u.Utilization) == 0 {
			small(c, "No utilization values reported", p.Text3)
			return
		}
		var shown []capacityapi.ResourceUtilization
		for _, e := range u.Utilization {
			if e.Resource == "cpu" || e.Resource == "memory" {
				shown = append(shown, e)
			}
		}
		if len(shown) == 0 {
			shown = u.Utilization[:min(2, len(u.Utilization))]
		}
		for _, e := range shown {
			ui.Box(c.Key(e.Resource)).MinWidth(0).Children(func() {
				capPoolBar(c, p, capFormatQuantity(e.Resource, e.Usage), capFormatQuantity(e.Resource, e.Allocatable), e.Percent, true, capPoolShortLabel(e.Resource),
					fmt.Sprintf("Actual %s usage across %d of %d nodes with samples", strings.ToLower(resourceLabel(e.Resource)), u.CoveredNodes, u.TotalNodes))
			})
		}
	})
}

// capPoolShortLabel is the web's shortResourceLabel.
func capPoolShortLabel(r string) string {
	switch r {
	case "memory":
		return "MEM"
	case "ephemeral-storage":
		return "DISK"
	case "nvidia.com/gpu":
		return "GPU"
	}
	up := func(s string) string {
		if len(s) > 4 {
			s = s[:4]
		}
		b := []rune(s)
		for i, ch := range b {
			if ch >= 'a' && ch <= 'z' {
				b[i] = ch - 32
			}
		}
		return string(b)
	}
	for i := len(r) - 1; i >= 0; i-- {
		if r[i] == '/' {
			suffix := r[i+1:]
			if suffix == "" {
				return "EXT"
			}
			if len(suffix) > 4 && suffix[:4] == "pod-" {
				suffix = suffix[4:]
			}
			return up(suffix)
		}
	}
	return up(r)
}

// capPoolUsageDetail is the web's ActualUsageDetail.
func capPoolUsageDetail(c *ui.Context, p *palette, u *capacityapi.UsageObservation, cov *capacityapi.SourceCoverage) {
	if u == nil {
		ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
			switch {
			case capPoolStale(cov):
				capBadge(c, "Stale", "warning")
			case cov != nil && cov.Status == capacityapi.CoverageAvailable:
				capBadge(c, "No sample", "neutral")
			default:
				capPoolCoverageBadge(c, cov)
			}
			ui.Text(c, capPoolMissingUsage(cov)).FontSize(14).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
		})
		return
	}
	if capPoolStale(cov) {
		capNotice(c, p, "The latest retained node metrics are stale. Values below were last sampled "+capTimestamp(u.Quantity.AsOf)+".")
	}
	if len(u.Utilization) > 0 {
		for _, e := range u.Utilization {
			ui.Column(c.Key(e.Resource)).Gap(4).MinWidth(0).Children(func() {
				ui.Text(c, resourceLabel(e.Resource)).FontSize(12).FontWeight(500).TextColor(p.Text2)
				capPoolBar(c, p, capFormatQuantity(e.Resource, e.Usage), capFormatQuantity(e.Resource, e.Allocatable), e.Percent, false, "", "")
			})
		}
	} else {
		ui.Text(c, "The usage source returned no comparable utilization values.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
	}
	ui.Text(c, fmt.Sprintf("Coverage: %d of %d nodes · sampled %s. Percentages include only nodes with samples.", u.CoveredNodes, u.TotalNodes, capTimestamp(u.Quantity.AsOf))).
		FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
}

// capPoolCoverageBadge is the web's CoverageBadge.
func capPoolCoverageBadge(c *ui.Context, cov *capacityapi.SourceCoverage) ui.Element {
	if cov == nil {
		return capBadge(c, "Not reported", "neutral")
	}
	if capCovLowerBound(cov) {
		return capBadge(c, "lower bound", "warning")
	}
	sev := "neutral"
	switch cov.Status {
	case capacityapi.CoverageAvailable:
		sev = "success"
	case capacityapi.CoveragePartial:
		sev = "warning"
	case capacityapi.CoverageError, capacityapi.CoverageDenied:
		sev = "error"
	case capacityapi.CoverageSyncing:
		sev = "info"
	}
	label := string(cov.Status)
	for i := 0; i < len(label); i++ {
		if label[i] == '_' {
			label = label[:i] + " " + label[i+1:]
			break
		}
	}
	return capBadge(c, label, sev)
}

// capPoolPressure is the web's PressureDetail.
func capPoolPressure(c *ui.Context, p *palette, lp capacityapi.LimitPressure) {
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, resourceLabel(lp.Resource)).FontSize(12).FontWeight(500).TextColor(p.Text2).Grow(1).MinWidth(0)
			if lp.OverLimit {
				capBadge(c, "Over limit", "warning")
			}
		})
		used, total := capFormatQuantity(lp.Resource, lp.Provisioned), capFormatQuantity(lp.Resource, lp.Limit)
		if lp.Percent == nil {
			ui.Text(c, used+" / "+total+" · ratio unavailable").Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0)
			return
		}
		capPoolBar(c, p, used, total, *lp.Percent, false, "", "")
	})
}

// capPoolMiniCount is the web's MiniCount.
func capPoolMiniCount(c *ui.Context, p *palette, label string, value int) {
	ui.Column(c.Key(label)).Padding(8, 10).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.5)).MinWidth(0).Children(func() {
		ui.Text(c, fmt.Sprint(value)).Font(fontMono).FontSize(16).FontWeight(600).TextColor(p.Text).SingleLine()
		ui.Text(c, label).FontSize(11).TextColor(p.Text3).SingleLine()
	})
}

// capPoolMiniGrid lays out counts in rows of cols.
func capPoolMiniGrid(c *ui.Context, cols int, cells []func()) {
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		for i := 0; i < len(cells); i += cols {
			ui.Row(c.Key(i)).Gap(8).MinWidth(0).Children(func() {
				for j := i; j < i+cols; j++ {
					ui.Box(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Children(func() {
						if j < len(cells) {
							cells[j]()
						}
					})
				}
			})
		}
	})
}

// capPoolTokens is the web's TokenGroup.
func capPoolTokens(c *ui.Context, p *palette, title string, values []string, empty string) {
	ui.Column(c.Key(title)).Gap(6).MinWidth(0).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(p.Text3)
		if len(values) == 0 {
			ui.Text(c, empty).FontSize(14).TextColor(p.Text2)
			return
		}
		ui.Row(c).GapX(4).GapY(4).Wrap().MinWidth(0).Children(func() {
			for i, v := range values {
				capBadge(c.Key(i), v, "neutral").MinWidth(0).Shrink(1)
			}
		})
	})
}

// capPoolRows is the web's KeyValueRows.
func capPoolRows(c *ui.Context, p *palette, rows [][2]string) {
	ui.Column(c).MinWidth(0).Children(func() {
		for i, r := range rows {
			e := ui.Row(c.Key(i)).Gap(16).AlignItems(ui.Center).Padding(8, 0).MinWidth(0)
			if i > 0 {
				e.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
			}
			e.Children(func() {
				ui.Text(c, r[0]).FontSize(14).TextColor(p.Text2).Shrink(0)
				ui.Text(c, r[1]).Font(fontMono).FontSize(14).TextColor(p.Text).TextAlign(ui.End).Grow(1).MinWidth(0).Wrap().Selectable()
			})
		}
	})
}

// capPoolIssueEvidence is the web's CapacityIssueEvidence: how many
// resources an issue touches, and links to those it names.
func (a *App) capPoolIssueEvidence(c *ui.Context, p *palette, is issuesapi.Issue, openMembers func()) {
	total := is.Count
	if total == 0 {
		total = len(is.Members)
	}
	if total == 0 && len(is.Members) == 0 {
		return
	}
	toPool := false
	for _, m := range is.Members {
		if m.Kind == "Node" || m.Kind == "NodeClaim" {
			toPool = true
		}
	}
	ui.Column(c).MarginTop(8).Padding(8, 12).Radius(8).Border(1, p.BorderSubtle).Background(p.Well.Alpha(0.5)).Gap(6).MinWidth(0).Children(func() {
		ui.Row(c).GapX(8).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("%d affected %s", total, cond(total == 1, "resource", "resources"))).FontSize(12).FontWeight(500).TextColor(p.Text2).Grow(1)
			if openMembers != nil && toPool && capLink(c.Key("members"), p, "Inspect nodes & claims →", "") {
				openMembers()
			}
		})
		if len(is.Members) > 0 {
			ui.Row(c).GapX(12).GapY(4).Wrap().MinWidth(0).Children(func() {
				for i, m := range is.Members {
					if capMonoLink(c.Key(i), p, m.Kind+"/"+m.Name, "") {
						a.openRef(m.Kind, m.Group, m.Namespace, m.Name)
					}
				}
			})
		}
		if is.MembersTruncated {
			text := fmt.Sprintf("Additional affected resources are omitted beyond the %d shown.", len(is.Members))
			if total > len(is.Members) {
				text = fmt.Sprintf("Showing %d of %d affected resources.", len(is.Members), total)
			}
			ui.Text(c, text).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
		}
	})
}

// capPoolTwo lays two cards side by side on a wide page, stacked otherwise.
func capPoolTwo(c *ui.Context, wide bool, cards ...func()) {
	if !wide {
		for i, card := range cards {
			ui.Box(c.Key(i)).MinWidth(0).Shrink(0).Children(card)
		}
		return
	}
	for i := 0; i < len(cards); i += 2 {
		ui.Row(c.Key(i)).Gap(16).AlignItems(ui.Stretch).MinWidth(0).Shrink(0).Children(func() {
			for j := i; j < i+2; j++ {
				ui.Column(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Children(func() {
					if j < len(cards) {
						cards[j]()
					}
				})
			}
		})
	}
}
