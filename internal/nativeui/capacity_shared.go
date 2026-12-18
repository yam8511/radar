package nativeui

import (
	"context"
	"fmt"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"k8s.io/apimachinery/pkg/api/resource"
)

// capCertaintyValueLabel is the web's certaintyValueLabel.
func capCertaintyValueLabel(cert capacityapi.Certainty) string {
	switch cert {
	case capacityapi.CertaintyExact:
		return "Exact"
	case capacityapi.CertaintyLowerBound:
		return "Lower bound"
	case capacityapi.CertaintyUpperBound:
		return "Upper bound"
	}
	return "Unknown certainty"
}

// capCertaintyGlyph is the web's CertaintyGlyph: the mark in a small frame,
// and on hover the reason given, or else the certainty in words.
func capCertaintyGlyph(c *ui.Context, tk *theme.Tokens, cert capacityapi.Certainty, reason string) ui.Element {
	p := paletteFor(tk.Dark)
	tip := reason
	if tip == "" {
		tip = capCertaintyValueLabel(cert)
	}
	return ui.Box(c).Padding(0, 4).Radius(4).Border(1, p.Border).Shrink(0).Tooltip(tip).Label(tip).Cursor(ui.CursorHelp).Children(func() {
		ui.Text(c, glyph(cert)).Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine()
	})
}

// capQuantityText is the web's quantityText: at most max resources, then
// "+N".
func capQuantityText(o *capacityapi.QuantityObservation, max int) string {
	if o == nil || len(o.Resources) == 0 {
		return ""
	}
	names := make([]string, 0, len(o.Resources))
	for r := range o.Resources {
		names = append(names, r)
	}
	names = sortedResources(names)
	var parts []string
	for i, r := range names {
		if max > 0 && i == max {
			parts = append(parts, fmt.Sprintf("+%d", len(names)-max))
			break
		}
		parts = append(parts, capLabeledQuantity(r, o.Resources[r]))
	}
	return strings.Join(parts, " · ")
}

func capLabeledQuantity(r, v string) string {
	q := capFormatQuantity(r, v)
	switch {
	case r == "cpu" || r == "memory":
		return q
	case r == "pods":
		if q == "1" {
			return "1 pod"
		}
		return q + " pods"
	case capWholeOrMigGPU(r):
		return "gpu " + q
	}
	return r + " " + q
}

// capWholeOrMigGPU is the web's isWholeOrMigGpuKey.
func capWholeOrMigGPU(key string) bool {
	return strings.HasSuffix(key, "/gpu") ||
		(strings.HasPrefix(key, "nvidia.com/mig-") && !strings.HasSuffix(key, ".shared")) ||
		key == "gpu.intel.com/i915" || key == "gpu.intel.com/xe"
}

// capFormatQuantity is the web's formatQuantity: CPU through
// formatCPUString, memory and disk through formatMemoryString, the rest as
// written.
func capFormatQuantity(r, q string) string {
	switch r {
	case "cpu":
		v, ok := capParseQuantity(q)
		if !ok {
			return q
		}
		return capCores(math.Round(v*1e9) / 1e9)
	case "memory", "ephemeral-storage":
		v, ok := capParseQuantity(q)
		if !ok {
			return q
		}
		return capBytes(v)
	}
	return q
}

func capParseQuantity(q string) (float64, bool) {
	parsed, err := resource.ParseQuantity(strings.TrimSpace(q))
	if err != nil {
		return 0, false
	}
	return parsed.AsApproximateFloat64(), true
}

func capCores(cores float64) string {
	switch {
	case cores == 0:
		return "0 cores"
	case cores < 0:
		return "-" + capCores(-cores)
	case cores >= 1:
		r := math.Round(cores*10) / 10
		if r == math.Trunc(r) {
			return strconv.FormatFloat(r, 'f', 0, 64) + " cores"
		}
		return strconv.FormatFloat(r, 'f', 1, 64) + " cores"
	case cores >= 0.01:
		return strconv.FormatFloat(cores, 'f', 2, 64) + " cores"
	}
	return "<0.01 cores"
}

func capBytes(b float64) string {
	if b < 0 {
		return "-" + capBytes(-b)
	}
	const ki, mi, gi = 1024.0, 1024.0 * 1024, 1024.0 * 1024 * 1024
	switch {
	case b >= gi:
		g := b / gi
		if g >= 10 {
			return strconv.FormatFloat(g, 'f', 1, 64) + " GiB"
		}
		return strconv.FormatFloat(g, 'f', 2, 64) + " GiB"
	case b >= mi:
		return strconv.FormatFloat(math.Round(b/mi), 'f', 0, 64) + " MiB"
	case b >= ki:
		return strconv.FormatFloat(math.Round(b/ki), 'f', 0, 64) + " KiB"
	}
	return strconv.FormatFloat(b, 'f', -1, 64) + " B"
}

// --- Coverage (shared.tsx: "unavailable ≠ zero", lower bound, staleness)

// capCov is a source's coverage, nil when the response did not report it.
func capCov(m capacityapi.CoverageBySource, src capacityapi.CoverageSource) *capacityapi.SourceCoverage {
	if cov, ok := m[src]; ok {
		return &cov
	}
	return nil
}

func capCovObserved(cov *capacityapi.SourceCoverage) bool {
	return cov != nil && (cov.Status == capacityapi.CoverageAvailable || cov.Status == capacityapi.CoveragePartial)
}

// capCovLowerBound: partial (stale node metrics excepted) or narrower than
// the cluster.
func capCovLowerBound(cov *capacityapi.SourceCoverage) bool {
	if !capCovObserved(cov) {
		return false
	}
	return (cov.Status == capacityapi.CoveragePartial && cov.ReasonCode != "node_metrics_stale") || cov.Scope != capacityapi.CoverageScopeCluster
}

func capCovDenied(cov *capacityapi.SourceCoverage) bool {
	return cov != nil && cov.Status == capacityapi.CoverageDenied
}

func capNamespaceCoverage(cov *capacityapi.SourceCoverage) string {
	switch {
	case cov != nil && cov.Scope == capacityapi.CoverageScopeExplicitNamespaces:
		if n := len(cov.Namespaces); n > 0 {
			return fmt.Sprintf("%d selected %s", n, cond(n == 1, "namespace", "namespaces"))
		}
		return "the selected namespaces"
	case cov != nil && cov.Scope == capacityapi.CoverageScopeAllAuthorizedNamespaces:
		return "all namespaces authorized for this user"
	}
	return "the observed inventory"
}

// capCoverageMessage is the web UI's coverageMessage.
func capCoverageMessage(cov *capacityapi.SourceCoverage, subject string) string {
	switch {
	case cov == nil:
		return subject + " coverage was not reported"
	case cov.Reason != "":
		return cov.Reason
	case capCovLowerBound(cov):
		return subject + " is a lower-bound view of " + capNamespaceCoverage(cov)
	case cov.Status == capacityapi.CoverageAvailable:
		return subject + " observed"
	case cov.Status == capacityapi.CoveragePartial:
		return subject + " has partial coverage"
	case cov.Status == capacityapi.CoverageDenied:
		return subject + " is hidden by permissions"
	case cov.Status == capacityapi.CoverageSyncing:
		return subject + " is still syncing"
	case cov.Status == capacityapi.CoverageError:
		return subject + " could not be observed"
	}
	return subject + " is unavailable"
}

// capCoverageCertainty is CapacityOverview's coverageCertainty: only an
// observed source is exact or a lower bound.
func capCoverageCertainty(cov *capacityapi.SourceCoverage) capacityapi.Certainty {
	switch {
	case capCovDenied(cov), !capCovObserved(cov):
		return capacityapi.CertaintyUnknown
	case capCovLowerBound(cov):
		return capacityapi.CertaintyLowerBound
	}
	return capacityapi.CertaintyExact
}

// --- Words and times

// capFormatDuration is the web UI's formatDuration(ms, detailed).
func capFormatDuration(d time.Duration, detailed bool) string {
	s := int64(d / time.Second)
	if s < 0 {
		s = 0
	}
	m, h := s/60, s/3600
	days := h / 24
	if detailed {
		switch {
		case days > 0:
			return fmt.Sprintf("%dd %dh", days, h%24)
		case h > 0:
			return fmt.Sprintf("%dh %dm", h, m%60)
		case m > 0:
			return fmt.Sprintf("%dm %ds", m, s%60)
		}
		return fmt.Sprintf("%ds", s)
	}
	switch {
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	case s > 0:
		return fmt.Sprintf("%ds", s)
	}
	return "<1s"
}

// capRelativeTime is shared.tsx's relativeTime.
func capRelativeTime(t *time.Time, now time.Time) string {
	if t == nil || t.IsZero() {
		return "—"
	}
	s := int64(math.Round(now.Sub(*t).Seconds()))
	if s < 0 {
		s = 0
	}
	switch {
	case s < 60:
		return fmt.Sprintf("%ds ago", s)
	case s < 3600:
		return fmt.Sprintf("%dm ago", s/60)
	case s < 86400:
		if m := (s % 3600) / 60; m > 0 {
			return fmt.Sprintf("%dh %dm ago", s/3600, m)
		}
		return fmt.Sprintf("%dh ago", s/3600)
	}
	return fmt.Sprintf("%dd ago", s/86400)
}

// capTimestamp is the web UI's formatTimestamp (toLocaleString).
func capTimestamp(t time.Time) string { return t.Local().Format("1/2/2006, 3:04:05 PM") }

// capCount is the web UI's boundedCountLabel: "≥N" for a lower bound, and a
// lower-bound zero is no count.
func capCount(n int, lower bool) string { return boundedCount(n, lower) }

// --- Pieces of the screens

// capBadge is the web UI's <Badge size="sm">: severity success, warning,
// alert, error, info or neutral; "structural" for a data fragment.
func capBadge(c *ui.Context, label, sev string) ui.Element {
	dark := theme.TokensOf(c).Dark
	p := paletteFor(dark)
	colors := badgeColors{p.Hover.Alpha(0.5), p.Text2, p.Border}
	switch sev {
	case "success":
		colors = statusBadges[ToneHealthy][cond(dark, 1, 0)]
	case "warning":
		colors = statusBadges[ToneDegraded][cond(dark, 1, 0)]
	case "error":
		colors = statusBadges[ToneUnhealthy][cond(dark, 1, 0)]
	case "alert":
		colors = capAlertBadge[cond(dark, 1, 0)]
	case "info":
		colors = severityBadges["info"][cond(dark, 1, 0)]
	case "structural":
		colors = badgeColors{p.Elevated, p.Text2, p.Border}
	case "note":
		colors = noteBadge[cond(dark, 1, 0)]
	}
	return ui.Text(c, label).FontSize(11).FontWeight(500).LineHeight(18.0/11).Padding(0, 6).Radius(6).
		Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border).SingleLine().Shrink(0)
}

var capAlertBadge = tailwindBadge(0xffedd5, 0x9a3412, 0xfdba74, 0x431407, 0xfb923c, 0xc2410c)

// noteBadge is the web UI's tone="note": noteworthy, not a status.
var noteBadge = tailwindBadge(0xede9fe, 0x6d28d9, 0xc4b5fd, 0x2e1065, 0xa78bfa, 0x6d28d9)

// capDot is the web UI's StatusDot in a health tone: healthy, degraded,
// alert, unhealthy, unknown or neutral.
func capDot(c *ui.Context, p *palette, tone string) ui.Element {
	b := ui.Box(c).Size(8, 8).Radius(4).Shrink(0)
	switch tone {
	case "healthy":
		return b.Background(p.Success)
	case "degraded":
		return b.Background(p.Warning)
	case "alert":
		return b.Background(p.Alert)
	case "unhealthy":
		return b.Background(p.Error)
	case "unknown":
		return b.Border(1, p.Text3)
	}
	return b.Background(p.Text3)
}

// capHealthTone is the web UI's mapHealthToTone for a free-text health.
func capHealthTone(h string) string {
	switch strings.ToLower(h) {
	case "healthy", "ready", "running", "ok", "true", "available", "active":
		return "healthy"
	case "degraded", "warning", "pending", "progressing":
		return "degraded"
	case "unhealthy", "failed", "error", "false", "notready":
		return "unhealthy"
	case "unknown":
		return "unknown"
	}
	return "neutral"
}

// capLink is the web UI's LinkButton: accent text that underlines on hover.
func capLink(c *ui.Context, p *palette, label, tip string) bool {
	l := ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).
		Focusable().Label(label).SingleLine().Shrink(0)
	if tip != "" {
		l.Tooltip(tip)
	}
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	return l.Clicked()
}

// capMonoLink is a resource name that opens it.
func capMonoLink(c *ui.Context, p *palette, label, tip string) bool {
	l := ui.Text(c, label).Font(fontMono).FontSize(12).FontWeight(500).TextColor(p.AccentText).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Focusable().Label(label).Wrap().MinWidth(0)
	if tip != "" {
		l.Tooltip(tip)
	}
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	return l.Clicked()
}

// capSection is the web UI's SectionCard: a title, what it covers, the
// actions on its right, over the body. pad pads the body.
func capSection(c *ui.Context, p *palette, title, sub string, actions func(), pad bool, body func()) {
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Clip().MinWidth(0).Shrink(0).Children(func() {
		ui.Row(c.Key("head")).Padding(12, 16).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).GapX(10).GapY(2).Wrap().AlignItems(ui.Baseline).MinWidth(0).Shrink(1).Children(func() {
				ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Shrink(0)
				if sub != "" {
					ui.Text(c, sub).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				}
			})
			if actions != nil {
				ui.Row(c).GapX(16).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(actions)
			}
		})
		col := ui.Column(c.Key("body")).MinWidth(0)
		if pad {
			col.Padding(12, 16).Gap(12)
		}
		col.Children(body)
	})
}

// capInlineEmpty is the web UI's InlineEmpty.
func capInlineEmpty(c *ui.Context, p *palette, title, detail string) {
	ui.Column(c).Padding(32, 16).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text).TextAlign(ui.Center).Wrap().MinWidth(0)
		ui.Text(c, detail).FontSize(14).TextColor(p.Text2).TextAlign(ui.Center).Wrap().MinWidth(0)
	})
}

// capNotice is the web UI's workspace Notice.
func capNotice(c *ui.Context, p *palette, text string) {
	pgScreenNotice(c, p, func() { ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable() })
}

// capKpi is one tile of the web UI's KpiTile.
type capKpi struct {
	label, value, sub string
	certainty         capacityapi.Certainty
	certaintyTitle    string
	attention         bool
	link              string
	open              func()
}

func capKpiTile(c *ui.Context, tk *theme.Tokens, k capKpi) ui.Element {
	p := paletteFor(tk.Dark)
	var e ui.Element
	if k.open != nil {
		e = ui.ButtonBase(c).Label(k.label).Column().Justify(ui.Start).AlignItems(ui.Start).Cursor(ui.CursorPointer)
		if e.Hovered() {
			e.Background(p.Hover.Alpha(0.4)).Border(1, p.BorderLight)
		} else {
			e.Background(p.Surface).Border(1, p.Border)
		}
	} else {
		e = ui.Column(c).Background(p.Surface).Border(1, p.Border)
	}
	e.Padding(12, 16).Radius(12).MinWidth(0).Children(func() {
		ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, strings.ToUpper(k.label)).FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).SingleLine()
			if k.certainty != "" && k.certainty != capacityapi.CertaintyExact {
				capCertaintyGlyph(c, tk, k.certainty, k.certaintyTitle)
			}
			if k.attention {
				capBadge(c, "Attention", "warning")
			}
		})
		ui.Text(c, k.value).Font(fontMono).FontSize(24).FontWeight(500).TextColor(p.Text).MarginTop(4).SingleLine()
		if k.sub != "" {
			ui.Text(c, k.sub).FontSize(12).TextColor(p.Text2).MarginTop(2).Wrap().MinWidth(0)
		}
		if k.link != "" {
			ui.Text(c, k.link).FontSize(12).FontWeight(500).TextColor(p.AccentText).MarginTop(6)
		}
	})
	if k.open != nil && e.Clicked() {
		k.open()
	}
	return e
}

// capScopeBadges is the web UI's ScopeBadges, from one source's coverage.
func capScopeBadges(c *ui.Context, cov *capacityapi.SourceCoverage) {
	label := "Cluster-wide"
	switch {
	case cov != nil && cov.Scope == capacityapi.CoverageScopeExplicitNamespaces:
		label = "Explicit namespaces"
		if n := len(cov.Namespaces); n > 0 {
			label += fmt.Sprintf(" (%d)", n)
		}
	case cov != nil && cov.Scope == capacityapi.CoverageScopeAllAuthorizedNamespaces:
		label = "Authorized namespaces"
	}
	ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		capBadge(c, label, "structural").Tooltip("Pool, node and claim data is cluster-scoped. Pod and workload data covers authorized namespaces.")
		if capCovLowerBound(cov) {
			capBadge(c, "≥ Namespaced data is a lower bound", "warning").
				Tooltip("Pod and workload data is restricted to authorized namespaces. Namespaced counts and demand are lower bounds.")
		}
	})
}

// capFreshness is the web UI's FreshnessControl in auto mode: the live dot
// and a refresh button.
func (a *App) capFreshness(c *ui.Context, p *palette, generated time.Time, fetching bool, refresh func()) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		switch {
		case a.switching():
			ui.Text(c, "Reconnecting…").FontSize(12).TextColor(p.Text3).
				Tooltip("Not connected to the cluster — data may be stale until the connection is restored.")
		default:
			tip := "Updates automatically as the data changes."
			if !generated.IsZero() {
				tip = "Last updated " + generated.Local().Format("3:04:05 PM")
			}
			ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip(tip).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(p.Success)
				ui.Text(c, "Auto-updating").FontSize(12).TextColor(p.Text3)
			})
		}
		b := ui.ButtonBase(c.Key("refresh")).Label("Refresh now").Padding(6).Radius(8).Cursor(ui.CursorPointer).Tooltip("Refresh now")
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() {
			ic := ui.Icon(c, lucide.RefreshCw()).FontSize(14).TextColor(p.Text3)
			if fetching {
				ic.TextColor(p.Text2)
			}
		})
		if b.Clicked() {
			refresh()
		}
	})
}

// capRefreshError is the web UI's RefreshError.
func capRefreshError(c *ui.Context, p *palette, err error) {
	capNotice(c, p, "Refresh failed; showing the last successful capacity snapshot. "+err.Error())
}

// --- Whole-screen states (integrationBlock)

// capViewerClusterRole is the RBAC to ask for, ready to paste: nodes open the
// page, Karpenter's resources add its screens.
const capViewerClusterRole = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: radar-capacity-viewer
rules:
- apiGroups: [""]
  resources: ["nodes"]
  verbs: ["list", "watch"] # opens the Capacity page
- apiGroups: ["karpenter.sh"]
  resources: ["nodepools", "nodeclaims"]
  verbs: ["list", "watch"] # adds the Karpenter screens
`

// capEmptyScreen is the web UI's ScreenEmptyState.
func capEmptyScreen(c *ui.Context, p *palette, icon *ui.SVG, title, detail string, action func()) {
	ui.Column(c.Key("empty-screen")).Grow(1).Center().Padding(24).MinHeight(0).Children(func() {
		ui.Column(c).MaxWidth(448).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, icon).FontSize(36).TextColor(p.Text3.Alpha(0.5))
			ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text).MarginTop(8).TextAlign(ui.Center).Wrap()
			ui.Text(c, detail).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).Selectable()
			if action != nil {
				ui.Column(c).MarginTop(12).AlignSelf(ui.Stretch).Children(action)
			}
		})
	})
}

// capDenied is the web UI's DeniedCapacityState: what the 403 means, what
// still works, and the grant to request.
func capDenied(c *ui.Context, p *palette, detail string) {
	capEmptyScreen(c, p, lucide.Shield(), "Capacity access denied", detail, func() {
		ui.Text(c, "Your readable pods still carry their scheduler verdicts — the Pod drawer and Issues answer “why is this pod pending” at pod grain without these permissions.").
			FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
		ui.Column(c).MarginTop(12).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
			ui.Row(c).Padding(6, 12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, "PERMISSIONS TO REQUEST").FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).Grow(1)
				setCopy(c, capViewerClusterRole, "Copy")
			})
			ui.Text(c, capViewerClusterRole).Font(fontMono).FontSize(11).TextColor(p.Text2).Padding(8, 12).Selectable()
		})
	})
}

// capSyncingLabel is the web UI's capacitySyncingLabel.
func capSyncingLabel(reasonCode string) string {
	switch reasonCode {
	case "cluster_connecting":
		return "Connecting to the cluster before checking Karpenter…"
	case "cluster_disconnected":
		return "Cluster disconnected; waiting to reconnect…"
	case "cluster_client_unavailable":
		return "Waiting for the Kubernetes client…"
	case "discovery_unavailable":
		return "Waiting for Kubernetes API discovery…"
	case "karpenter_discovery_partial":
		return "Karpenter API discovery is incomplete; retrying…"
	case "dynamic_cache_unavailable":
		return "Waiting for the Karpenter resource cache…"
	case "nodepools_syncing":
		return "Syncing Karpenter NodePools…"
	}
	return "Capacity data is syncing…"
}

// capBlock is the web UI's integrationBlock: the loading, error, syncing,
// not-detected and denied screens, drawn instead of a screen's body. It
// reports whether it drew one.
func capBlock(c *ui.Context, p *palette, ok bool, state capacityapi.IntegrationState, cov capacityapi.CoverageBySource, err error, loadingLabel string) bool {
	switch {
	case !ok && err == nil:
		pgScreenLoading(c, p, loadingLabel)
	case !ok:
		if msg, denied := capacityDenied(err); denied {
			capDenied(c, p, msg)
		} else {
			capEmptyScreen(c, p, lucide.TriangleAlert(), "Capacity unavailable", err.Error(), nil)
		}
	case state == capacityapi.IntegrationSyncing:
		code := ""
		if np := capCov(cov, capacityapi.CoverageNodePools); np != nil {
			code = np.ReasonCode
		}
		pgScreenLoading(c, p, capSyncingLabel(code))
	case state == capacityapi.IntegrationNotDetected:
		capEmptyScreen(c, p, lucide.Gauge(), "Karpenter not detected", "Capacity appears automatically when this cluster exposes Karpenter NodePools.", nil)
	case state == capacityapi.IntegrationDenied:
		capDenied(c, p, "This user cannot read the Karpenter resources Capacity needs to diagnose this cluster.")
	default:
		return false
	}
	return true
}

// --- Paging and the NodePool selector

// capPageControls is the web UI's PageControls.
func capPageControls(c *ui.Context, p *palette, page int, hasPrev, hasNext, busy bool) (prev, next bool) {
	ui.Row(c.Key("pages")).Gap(8).AlignItems(ui.Center).Justify(ui.End).Shrink(0).Children(func() {
		ui.Text(c, fmt.Sprintf("Page %d", page)).FontSize(12).TextColor(p.Text3).MarginRight(4)
		btn := func(key, label string, icon *ui.SVG, left, on bool) bool {
			b := ui.ButtonBase(c.Key(key)).Label(label).Row().Gap(4).Padding(6, 12).Radius(8).Border(1, p.Border).AlignItems(ui.Center).Disabled(!on)
			if on {
				b.Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover)
				}
			}
			ink := cond(on, p.Text2, p.Text2.Alpha(0.5))
			b.Children(func() {
				if left {
					ui.Icon(c, icon).FontSize(14).TextColor(ink)
				}
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(ink)
				if !left {
					ui.Icon(c, icon).FontSize(14).TextColor(ink)
				}
			})
			return on && b.Clicked()
		}
		prev = btn("prev", "Previous", lucide.ChevronLeft(), true, hasPrev && !busy)
		next = btn("next", "Next", lucide.ChevronRight(), false, hasNext && !busy)
	})
	return prev, next
}

// capPoolSelector is the web UI's PoolSelector: the NodePools a page at a
// time, read once (no polling), with a way to load more.
type capPoolSelector struct {
	page   loaded[capacityapi.PoolListResponse]
	cursor string
	names  []string
	read   bool
	// recovering: the server forgot the cursor; the list starts over.
	recovering bool
}

const capPoolPageLimit = 100

func (a *App) capPoolSelectorRead(s *capPoolSelector) {
	if s.read || s.page.loading {
		return
	}
	s.read = true
	cursor := s.cursor
	s.page.gen++
	gen := s.page.gen
	s.page.loading = true
	go func() {
		d, err := a.client.CapacityPools(context.Background(), capPoolPageLimit, cursor)
		a.post(func() {
			if gen != s.page.gen {
				return
			}
			s.page.loading, s.page.err = false, err
			s.recovering = false
			switch {
			case err == nil:
				s.page.data, s.page.ok = d, true
			case cursor != "" && capCursorInvalid(err):
				s.cursor, s.names, s.read, s.recovering = "", nil, false, true
			}
		})
	}()
}

// capPoolSelect draws the selector; it reports a new choice ("" for none).
func (a *App) capPoolSelect(c *ui.Context, p *palette, s *capPoolSelector, pool, label, emptyLabel, unavailableLabel string) (string, bool) {
	a.capPoolSelectorRead(s)
	const loadMore = "__load_more_nodepools__"
	var pageNames []string
	if s.page.ok {
		for _, it := range s.page.data.Items {
			pageNames = append(pageNames, it.Resource.Ref.Name)
		}
	}
	seen := map[string]bool{}
	var names []string
	for _, n := range append(slices.Clone(s.names), pageNames...) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if pool != "" && !seen[pool] {
		names = append([]string{pool}, names...)
	}
	opts := []field.SelectOption{{Value: "", Label: emptyLabel}}
	for _, n := range names {
		opts = append(opts, field.SelectOption{Value: n, Label: n})
	}
	switch {
	case !s.page.ok && s.page.loading:
		opts = append(opts, field.SelectOption{Value: "__loading__", Label: "Loading NodePools…", Disabled: true})
	case s.cursor != "" && s.page.loading:
		opts = append(opts, field.SelectOption{Value: "__loading__", Label: "Loading more NodePools…", Disabled: true})
	case s.page.ok && s.page.data.Page.HasMore && s.page.data.Page.NextCursor != "":
		opts = append(opts, field.SelectOption{Value: loadMore, Label: "Load more NodePools…"})
	}
	value := pool
	chose, changed := "", false
	ui.Column(c).Gap(4).MinWidth(224).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text2).Shrink(0)
			ui.Box(c).Grow(1).MinWidth(160).Children(func() {
				field.Select(c.Key("pool-select"), &value, field.SelectProps{Options: opts, Size: theme.Small}).Label(label).FillWidth()
			})
		})
		if s.page.err != nil || s.recovering {
			ui.Text(c, cond(s.recovering, "NodePool list changed; reloading options.", unavailableLabel)).
				FontSize(12).TextColor(p.Text3).TextAlign(ui.End).Wrap().MinWidth(0)
		}
	})
	switch {
	case value == pool:
	case value == loadMore:
		if s.page.ok && s.page.data.Page.NextCursor != "" {
			s.names = names
			s.cursor, s.read = s.page.data.Page.NextCursor, false
		}
	default:
		chose, changed = value, true
	}
	return chose, changed
}

// --- Tables (the web UI's TABLE_HEAD / TH / TD)

// capCol is one column: a fixed width, or a share of what is left when
// width is 0.
type capCol struct {
	title, tip string
	width      float32
	share      float32
}

// capTable draws a table that scrolls sideways below minWidth. head is the
// header's background; nil draws it on the card.
func capTable(c *ui.Context, p *palette, minWidth float32, cols []capCol, rows int, small bool, cell func(row, col int)) {
	box := ui.ScrollHorizontal(c.Key("table")).MinWidth(0)
	last := box.LayoutBounds().W
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != last {
			c.Invalidate()
		}
	})
	padY := cond(small, float32(6), 10)
	box.Children(func() {
		ui.Column(c).Shrink(0).Width(max(minWidth, last)).Children(func() {
			head := ui.Row(c.Key("head")).AlignItems(ui.Center)
			if !small {
				head.Background(p.Base.Alpha(0.6)).BorderWidth(0, 0, 1, 0).BorderColor(p.Border)
			}
			head.Children(func() {
				for i, col := range cols {
					capColBox(c.Key(i), col).Padding(cond(small, float32(6), 10), 12).Children(func() {
						t := ui.Text(c, strings.ToUpper(col.title)).FontSize(11).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).SingleLine()
						if col.tip != "" {
							t.Tooltip(col.tip).Cursor(ui.CursorHelp)
						}
					})
				}
			})
			for r := 0; r < rows; r++ {
				row := ui.Row(c.Key(r)).AlignItems(ui.Start)
				if r > 0 || small {
					row.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
				}
				if row.Hovered() {
					row.Background(p.Hover.Alpha(0.5))
				}
				row.Children(func() {
					for i, col := range cols {
						capColBox(c.Key(i), col).Padding(padY, 12).Column().Gap(2).MinWidth(0).Children(func() { cell(r, i) })
					}
				})
			}
		})
	})
}

func capColBox(c *ui.Context, col capCol) ui.Element {
	b := ui.Box(c)
	if col.width > 0 {
		return b.Width(col.width).Shrink(0)
	}
	return b.Grow(max(col.share, 1)).Basis(0).MinWidth(0)
}

// capOpenIdentity opens a resource the Capacity API named.
func (a *App) capOpenIdentity(id capacityapi.ResourceIdentity) {
	group := id.Ref.Group
	if group == "" && strings.Contains(id.APIVersion, "/") {
		group = id.APIVersion[:strings.Index(id.APIVersion, "/")]
	}
	a.openRef(id.Ref.Kind, group, id.Ref.Namespace, id.Ref.Name)
}

// capMuted is a tertiary "—" or short note.
func capMuted(c *ui.Context, p *palette, text string) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
}

// capDisclosure is a chevron and label that toggles open.
func capDisclosure(c *ui.Context, p *palette, open *bool, label string, accent bool) ui.Element {
	b := ui.ButtonBase(c).Row().Gap(6).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).Label(label).Expanded(*open)
	ink := cond(accent, p.AccentText, p.Text2)
	b.Children(func() {
		ui.Icon(c, cond(*open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(ink).Shrink(0)
		t := ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(ink).Wrap().MinWidth(0)
		if accent && b.Hovered() {
			t.Underline().UnderlineOffset(2)
		}
	})
	if b.Clicked() {
		*open = !*open
	}
	return b
}

// capAgeTime is the web UI's formatRelativeAgeTime.
func capAgeTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "—"
	}
	d := time.Since(*t)
	if d < 0 {
		if d > -time.Minute {
			return "just now"
		}
		return capTimestamp(*t)
	}
	if d < time.Second {
		return "just now"
	}
	return compactAge(*t) + " ago"
}
