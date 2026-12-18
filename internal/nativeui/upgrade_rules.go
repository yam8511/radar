package nativeui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	ur "github.com/skyhook-io/radar/pkg/upgradereadiness"
)

// The rules of the web UI's Upgrade impact (web/src/components/audit
// UpgradeReadinessView.tsx).

const upgradeDocsURL = "https://radarhq.io/docs/features/upgrade-impact"

// upgFindingCap is how many findings of an issue type show before "Show all".
const upgFindingCap = 8

// upgStale is how long a scan read stays fresh: opening the page again
// within it reads nothing.
const upgStale = 30 * time.Second

// upgResponse is GET /api/upgrade-readiness: the scan and when it ran.
type upgResponse struct {
	ur.ScanResults
	ObservedAt time.Time `json:"observedAt"`
	ScanID     string    `json:"scanId"`
	FromCache  bool      `json:"fromCache,omitempty"`
}

func (c *Client) UpgradeImpact(ctx context.Context, target string, refresh bool) (upgResponse, error) {
	q := url.Values{}
	if target != "" {
		q.Set("target", target)
	}
	if refresh {
		q.Set("refresh", "true")
	}
	var out upgResponse
	err := c.do(ctx, http.MethodGet, "/upgrade-readiness", q, &out)
	return out, err
}

type upgStatusMeta struct {
	label string
	tone  string // error, warning, info, success, neutral
}

var upgStatus = map[ur.CheckStatus]upgStatusMeta{
	"blocked":        {"Blocked", "error"},
	"warning":        {"Warning", "warning"},
	"review":         {"Review", "info"},
	"unknown":        {"Incomplete", "neutral"},
	"passed":         {"Passed", "success"},
	"not_applicable": {"Not applicable", "neutral"},
}

func upgStatusOf(s ur.CheckStatus) upgStatusMeta {
	if m, ok := upgStatus[s]; ok {
		return m
	}
	return upgStatus["unknown"]
}

var upgStatusOrder = map[ur.CheckStatus]int{"blocked": 0, "warning": 1, "review": 2, "unknown": 3, "passed": 4, "not_applicable": 5}

var upgCheckPriority = map[string]int{"control-plane-upgrade-path": 0}

func upgPriority(id string) int {
	if p, ok := upgCheckPriority[id]; ok {
		return p
	}
	return 1
}

// upgSortChecks orders by the action each needs.
func upgSortChecks(in []ur.Check) []ur.Check {
	out := slices.Clone(in)
	slices.SortStableFunc(out, func(a, b ur.Check) int {
		return cmp.Or(upgStatusOrder[a.Status]-upgStatusOrder[b.Status], upgPriority(a.ID)-upgPriority(b.ID),
			compareText(a.Category, b.Category), compareText(a.Title, b.Title))
	})
	return out
}

func upgIncompleteCount(checks []ur.Check) int {
	n := 0
	for _, c := range checks {
		if c.Status == "unknown" || c.Caveat != "" {
			n++
		}
	}
	return n
}

func upgEvaluationSummary(total int, s ur.Summary, incomplete int) string {
	applicable := max(0, total-s.NotApplicable)
	label := ""
	if incomplete > 0 {
		label = fmt.Sprintf(" · %d with incomplete evidence", incomplete)
	}
	return fmt.Sprintf("%d evaluated · %d applicable%s · %d not applicable", total, applicable, label, s.NotApplicable)
}

func upgUnavailableKindsMessage(kinds []string) string {
	return "Radar could not inspect: " + strings.Join(kinds, ", ") + ". Affected checks are marked incomplete."
}

func upgEvidenceCoverageLabel(c ur.Check) string {
	if c.Caveat == "" {
		return ""
	}
	if c.Status == "unknown" && c.Inspected == 0 {
		return "No evidence"
	}
	return "Partial evidence"
}

func upgEvidenceLabel(c ur.Check) string {
	if n := len(c.Findings); n > 0 {
		return plural(n, "finding", "findings")
	}
	if c.Inspected > 0 {
		return fmt.Sprintf("%d inspected", c.Inspected)
	}
	return ""
}

type upgSummary struct {
	headline, body string
	tone           string // error, warning, info, neutral, success
}

func upgSummaryMeta(verdict ur.Verdict, target, reviewed string, s ur.Summary, coverage string) upgSummary {
	partial := cond(coverage == "partial", " Evidence coverage is also incomplete.", "")
	switch verdict {
	case "blocked":
		return upgSummary{fmt.Sprintf("%d upgrade %s found", s.Blocked, cond(s.Blocked == 1, "blocker", "blockers")),
			"Resolve blocked checks before moving the control plane to Kubernetes " + target + "." + partial, "error"}
	case "warning":
		return upgSummary{fmt.Sprintf("%d upgrade %s attention", s.Warnings, cond(s.Warnings == 1, "warning needs", "warnings need")),
			"Resolve or explicitly accept these risks before scheduling Kubernetes " + target + "." + partial, "warning"}
	case "review":
		return upgSummary{fmt.Sprintf("%d upgrade %s review", s.Reviews, cond(s.Reviews == 1, "item needs", "items need")),
			"Verify the affected configuration before scheduling Kubernetes " + target + "." + partial, "info"}
	case "unknown":
		body := "Checks are reviewed through Kubernetes " + reviewed + ", not " + target + "."
		switch {
		case s.Unknown > 0:
			body = fmt.Sprintf("%d %s incomplete, so this is not a readiness guarantee.", s.Unknown, cond(s.Unknown == 1, "check is", "checks are"))
		case coverage != "complete":
			body = "No blocker was found in the evidence Radar could inspect; this is not a cluster-wide readiness guarantee."
		}
		return upgSummary{"Upgrade evidence is incomplete", body, "neutral"}
	}
	return upgSummary{"No blockers found for Kubernetes " + target,
		"Every applicable reviewed check passed. This result covers the evidence sources listed below.", "success"}
}

// upgFindingGroup is one issue type of a check: findings with the same rule,
// level, impact, remediation and sources.
type upgFindingGroup struct {
	key      string
	findings []ur.Finding
}

func upgGroupFindings(findings []ur.Finding) []upgFindingGroup {
	var out []upgFindingGroup
	at := map[string]int{}
	for _, f := range findings {
		k := upgGroupKey(f)
		if i, ok := at[k]; ok {
			out[i].findings = append(out[i].findings, f)
			continue
		}
		at[k] = len(out)
		out = append(out, upgFindingGroup{key: k, findings: []ur.Finding{f}})
	}
	return out
}

func upgGroupKey(f ur.Finding) string {
	b, err := json.Marshal([]any{f.RuleID, f.Title, f.Level, f.Impact, f.Remediation, f.AppliesFrom, f.References})
	if err != nil {
		return f.RuleID + "\x00" + f.Title + "\x00" + string(f.Level)
	}
	return string(b)
}

// upgIssueReferences are a finding's sources its check does not already list.
func upgIssueReferences(check, finding []ur.Reference) []ur.Reference {
	var out []ur.Reference
	for _, r := range finding {
		if !slices.ContainsFunc(check, func(c ur.Reference) bool { return c.URL == r.URL }) {
			out = append(out, r)
		}
	}
	return out
}

func upgLevelMeta(l ur.Level) upgStatusMeta {
	switch l {
	case "blocker":
		return upgStatusMeta{"Blocker", "error"}
	case "warning":
		return upgStatusMeta{"Warning", "warning"}
	}
	return upgStatusMeta{"Review", "info"}
}

func upgFormatNamespaces(ns []string) string {
	if len(ns) <= 3 {
		return strings.Join(ns, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(ns[:3], ", "), len(ns)-3)
}

func upgFormatScopedKinds(kinds map[string][]string) string {
	keys := make([]string, 0, len(kinds))
	for k := range kinds {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareText)
	labels := make([]string, len(keys))
	for i, k := range keys {
		labels[i] = k + " (" + upgFormatNamespaces(kinds[k]) + ")"
	}
	if len(labels) <= 3 {
		return strings.Join(labels, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(labels[:3], ", "), len(labels)-3)
}

var upgMinorRE = regexp.MustCompile(`^v?(\d+)\.(\d+)`)

func upgParseMinor(v string) (major, minor int, ok bool) {
	m := upgMinorRE.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	return major, minor, err1 == nil && err2 == nil
}

func upgCompareMinor(a, b string) int {
	am, an, aok := upgParseMinor(a)
	bm, bn, bok := upgParseMinor(b)
	if !aok || !bok {
		return compareText(a, b)
	}
	return cmp.Or(am-bm, an-bn)
}

// upgTargetOptions are the minors after current through the reviewed one, and
// the one asked for.
func upgTargetOptions(current, reviewed, selected string) []string {
	set := map[string]bool{}
	cm, cn, cok := upgParseMinor(current)
	rm, rn, rok := upgParseMinor(reviewed)
	if cok && rok && cm == rm {
		for minor := cn + 1; minor <= rn && minor <= cn+20; minor++ {
			set[fmt.Sprintf("%d.%d", cm, minor)] = true
		}
	}
	if selected != "" {
		set[selected] = true
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	slices.SortFunc(out, upgCompareMinor)
	return out
}

// upgPlan is a system-upgrade-controller Plan that upgrades k3s or RKE2.
type upgPlan struct {
	namespace, name, version, state string
}

func upgDistributionPlans(items []map[string]any) []upgPlan {
	var out []upgPlan
	for _, p := range items {
		if !upgIsDistributionPlan(p) {
			continue
		}
		state, _ := upgradePlanStatus(p)
		out = append(out, upgPlan{namespace: str(p, "metadata", "namespace"), name: str(p, "metadata", "name"),
			version: upgradePlanTarget(p), state: state})
	}
	return out
}

func upgIsDistributionPlan(p map[string]any) bool {
	image := str(p, "spec", "upgrade", "image")
	if image == "" {
		return false
	}
	name, _, _ := strings.Cut(image, "@")
	if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
		name = name[:colon]
	}
	return strings.HasSuffix(name, "k3s-upgrade") || strings.HasSuffix(name, "rke2-upgrade")
}

// upgPlansLowerBound is whether the Plans listed may be only some of them.
func upgPlansLowerBound(c *resourceapi.Coverage) bool {
	if c == nil || c.Status == "" || c.Status == "unknown" {
		return true
	}
	return c.Status == "partial" || (c.Status == "complete" && slices.Contains(c.NarrowedBy, resourceapi.NarrowedByNamespaceCollection))
}

// The badge colors of the web's Badge severities.
var upgBadges = map[string][2]badgeColors{
	"error":   tailwindBadge(0xfee2e2, 0xb91c1c, 0xfca5a5, 0x450a0a, 0xf87171, 0xb91c1c),
	"warning": tailwindBadge(0xfef3c7, 0x92400e, 0xfcd34d, 0x451a03, 0xfbbf24, 0xb45309),
	"info":    tailwindBadge(0xe0f2fe, 0x0369a1, 0x7dd3fc, 0x082f49, 0x38bdf8, 0x0369a1),
	"success": tailwindBadge(0xd1fae5, 0x047857, 0x6ee7b7, 0x022c22, 0x34d399, 0x047857),
}

func upgBadge(c *ui.Context, p *palette, label, tone string) ui.Element {
	dark := p == &darkPalette
	colors := badgeColors{p.Hover.Alpha(0.5), p.Text2, p.Border}
	if b, ok := upgBadges[tone]; ok {
		colors = b[cond(dark, 1, 0)]
	}
	return ui.Text(c, label).FontSize(12).FontWeight(500).LineHeight(20.0/12).Padding(0, 8).Radius(6).
		Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border).SingleLine().Shrink(0)
}

// upgTone is a status's icon color, light then dark.
func upgTone(p *palette, tone string) ui.Color {
	dark := p == &darkPalette
	switch tone {
	case "error":
		return cond(dark, rgbHex(0xf87171), rgbHex(0xdc2626))
	case "warning":
		return cond(dark, rgbHex(0xfbbf24), rgbHex(0xd97706))
	case "info":
		return cond(dark, rgbHex(0x60a5fa), rgbHex(0x2563eb))
	case "success":
		return cond(dark, rgbHex(0x34d399), rgbHex(0x059669))
	}
	return p.Text3
}

// upgDot is a summary count's dot.
func upgDot(p *palette, tone string) ui.Color {
	switch tone {
	case "error":
		return rgbHex(0xef4444)
	case "warning":
		return rgbHex(0xf59e0b)
	case "info":
		return rgbHex(0x3b82f6)
	case "success":
		return rgbHex(0x10b981)
	}
	return p.Text3
}
