package nativeui

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
)

const (
	pageSandbox = "page:agent-sandbox"

	sandboxGroup    = "agents.x-k8s.io"
	sandboxExtGroup = "extensions.agents.x-k8s.io"

	sandboxTabOverview  = "Overview"
	sandboxTabWarmPools = "Warm pools"

	// sandboxAttentionShown rows show before the rest fold; the server
	// orders them worst first.
	sandboxAttentionShown = 8
)

// sandboxWorkspace is GET /api/agentsandbox/workspace: the Overview and
// Needs attention, computed from what the caller can read in the namespaces
// shown.
type sandboxWorkspace struct {
	Context         string                              `json:"context"`
	Installed       bool                                `json:"installed"`
	Namespaces      []string                            `json:"namespaces"`
	ForcedNamespace string                              `json:"forcedNamespace,omitempty"`
	Coverage        map[string]integration.KindCoverage `json:"coverage"`
	agentsandbox.Summary
}

func (c *Client) AgentSandboxWorkspace(ctx context.Context, namespaces []string) (sandboxWorkspace, error) {
	var out sandboxWorkspace
	err := c.do(ctx, http.MethodGet, "/agentsandbox/workspace", nsQuery(namespaces), &out)
	return out, err
}

type sandboxView struct {
	tab     string
	ws      loaded[sandboxWorkspace]
	showAll bool

	poolSel   int
	poolTable ui.ListState
	scroll    ui.ScrollState
}

func newSandboxView() *sandboxView {
	return &sandboxView{tab: sandboxTabOverview, poolSel: -1}
}

func (a *App) sandboxInstalled() bool {
	_, ok := a.catalog.ForRef("Sandbox", sandboxGroup)
	return ok
}

func (a *App) loadSandbox() {
	ns := a.selectedNamespaces()
	load(a, &a.sandbox.ws, func(ctx context.Context) (sandboxWorkspace, error) { return a.client.AgentSandboxWorkspace(ctx, ns) })
}

// showKindList opens the list of one kind, as the sidebar would.
func (a *App) showKindList(kind, group string) {
	item, ok := a.catalog.ForRef(kind, group)
	if !ok {
		a.toast = "Radar cannot list " + kind + " objects here yet"
		return
	}
	a.setKind(item.ID())
}

var sandboxKindPermission = map[string]string{
	"sandboxes": "list sandboxes." + sandboxGroup,
	"claims":    "list sandboxclaims." + sandboxExtGroup,
	"warmPools": "list sandboxwarmpools." + sandboxExtGroup,
	"templates": "list sandboxtemplates." + sandboxExtGroup,
}

var sandboxKindLabel = map[string]string{
	"sandboxes": "Sandboxes", "claims": "SandboxClaims", "warmPools": "SandboxWarmPools", "templates": "SandboxTemplates",
}

// sandboxLeftOut is what a kind the summary could not read at all reads as:
// unknown with the reason, never none.
func sandboxLeftOut(w sandboxWorkspace, key string) (string, Tone) {
	cov := w.Coverage[key]
	switch cov.State {
	case integration.KindCoverageNotInstalled:
		return "Not installed", ToneNeutral
	case integration.KindCoverageDenied:
		return "Unknown — no access (missing " + sandboxKindPermission[key] + ")", ToneNeutral
	}
	return "Unknown — " + strings.ToLower(coverageGap(cov, sandboxKindLabel[key], "")), ToneNeutral
}

var sandboxControllerUnread = map[string]string{
	"user_forbidden":                "no access",
	"outside_namespace_pin":         "outside Radar’s namespace scope",
	"radar_namespace_not_collected": "not collected by Radar",
	"radar_kind_not_collected":      "not collected by Radar",
	"kind_sync_pending":             "still loading",
	"kind_sync_timed_out":           "loading is overdue",
	"read_error":                    "couldn’t be read",
}

// sandboxController reads the controller Deployment; unknown says why, and
// a Deployment under another name is not found, never stopped.
func sandboxController(c agentsandbox.Controller, now time.Time) (text string, tone Tone, unknown bool) {
	held := func(s string) string {
		if c.Since != nil && now.After(*c.Since) {
			return s + " for " + shortDuration(now.Sub(*c.Since))
		}
		return s
	}
	switch c.State {
	case agentsandbox.ControllerRunning:
		if c.Ready != nil && c.Desired != nil {
			return fmt.Sprintf("Running (%d/%d ready)", *c.Ready, *c.Desired), ToneHealthy, false
		}
		return "Running", ToneHealthy, false
	case agentsandbox.ControllerNotReady:
		return held("Not ready"), ToneUnhealthy, false
	case agentsandbox.ControllerScaledToZero:
		return held("Scaled to zero"), ToneUnhealthy, false
	case agentsandbox.ControllerNotInstalled:
		return "Not installed", ToneNeutral, false
	case agentsandbox.ControllerNotFound:
		return "Unknown — not found as " + c.Namespace + "/" + c.Name, ToneNeutral, true
	}
	if c.Code == "user_forbidden" {
		return "Unknown — no access (missing get deployments in namespace " + c.Namespace + ")", ToneNeutral, true
	}
	why := "not read"
	if s, ok := sandboxControllerUnread[string(c.Code)]; ok {
		why = s
	} else if c.Code != "" {
		why = string(c.Code)
	}
	return "Unknown — " + why, ToneNeutral, true
}

// sandboxCoverageGaps names each kind the summary read only in part, and the
// controller when it could not be read.
func sandboxCoverageGaps(w sandboxWorkspace) []string {
	var gaps []string
	for _, k := range []string{"sandboxes", "claims", "warmPools", "templates"} {
		cov, ok := w.Coverage[k]
		if !ok {
			continue
		}
		switch cov.State {
		case integration.KindCoverageFull, integration.KindCoverageNotInstalled:
			continue
		case integration.KindCoverageDenied:
			gaps = append(gaps, sandboxKindLabel[k]+" (no access — missing "+sandboxKindPermission[k]+")")
		default:
			gaps = append(gaps, sandboxKindLabel[k]+" ("+strings.ToLower(coverageGap(cov, sandboxKindLabel[k], ""))+")")
		}
	}
	if text, _, unknown := sandboxController(w.Controller, time.Now()); unknown {
		gaps = append(gaps, "the controller Deployment ("+strings.TrimPrefix(text, "Unknown — ")+")")
	}
	return gaps
}

func bounded(lowerBound bool, n int) string {
	if lowerBound {
		return fmt.Sprintf("≥%d", n)
	}
	return fmt.Sprint(n)
}

// sandboxFact is one At a glance line: the value, its tone and where it
// came from.
type sandboxFact struct {
	label, value, source string
	tone                 Tone
	kind, group          string
}

func sandboxFacts(w sandboxWorkspace, now time.Time) []sandboxFact {
	ctrl, tone, _ := sandboxController(w.Controller, now)
	src := "Deployment " + w.Controller.Namespace + "/" + w.Controller.Name + " · cluster-level check, outside namespace filter"
	if w.Controller.State == agentsandbox.ControllerNotInstalled {
		src = "No Agent Sandbox CRDs served"
	}
	facts := []sandboxFact{{label: "Controller", value: ctrl, tone: tone, source: src}}

	sb := sandboxFact{label: "Sandboxes", source: sandboxGroup, kind: "Sandbox", group: sandboxGroup}
	switch s := w.Counts.Sandboxes; {
	case s == nil:
		sb.value, sb.tone = sandboxLeftOut(w, "sandboxes")
	case s.Total == 0:
		sb.value = map[bool]string{true: "None Radar can read", false: "None"}[s.LowerBound]
	default:
		lb := s.LowerBound
		var problems, others []string
		add := func(to *[]string, n int, what string) {
			if n > 0 {
				*to = append(*to, bounded(lb, n)+" "+what)
			}
		}
		add(&problems, s.Failed, "failed")
		add(&problems, s.Unschedulable, "can’t schedule")
		add(&problems, s.SuspensionBlocked, "suspension blocked")
		add(&problems, s.Unknown, "unknown")
		add(&others, s.Running, "running")
		add(&others, s.Starting, "starting")
		add(&others, s.Suspended, "suspended")
		add(&others, s.Expired, "expired")
		add(&others, s.Finished, "finished")
		add(&others, s.Terminating, "terminating")
		var sub []string
		switch {
		case len(problems) > 0:
			sb.value, sub = strings.Join(problems, " · "), others
		case s.Running > 0:
			head := []string{bounded(lb, s.Running) + " running"}
			if s.Starting > 0 {
				head = append(head, bounded(lb, s.Starting)+" starting")
			}
			sb.value = strings.Join(head, " · ")
			for _, o := range others {
				if !strings.HasSuffix(o, " running") && !strings.HasSuffix(o, " starting") {
					sub = append(sub, o)
				}
			}
		default:
			sb.value = strings.Join(others, " · ")
		}
		switch {
		case s.Failed > 0:
			sb.tone = ToneUnhealthy
		case s.SuspensionBlocked > 0 || s.Unschedulable > 0 || s.Starting > 0 || s.Unknown > 0:
			sb.tone = ToneDegraded
		case !lb && s.Running > 0:
			sb.tone = ToneHealthy
		}
		sb.source = strings.Join(append(append([]string{bounded(lb, s.Total) + " total"}, sub...), sandboxGroup), " · ")
	}
	facts = append(facts, sb)

	cl := sandboxFact{label: "Claims", source: sandboxExtGroup, kind: "SandboxClaim", group: sandboxExtGroup}
	switch c := w.Counts.Claims; {
	case c == nil:
		cl.value, cl.tone = sandboxLeftOut(w, "claims")
	case c.Total == 0:
		cl.value = map[bool]string{true: "None Radar can read", false: "None"}[c.LowerBound]
	default:
		lb := c.LowerBound
		switch {
		case c.Waiting > 0:
			cl.value, cl.tone = bounded(lb, c.Waiting)+" waiting · "+bounded(lb, c.Bound)+" bound", ToneDegraded
		case c.Bound > 0:
			cl.value = bounded(lb, c.Bound) + " bound"
			if !lb {
				cl.tone = ToneHealthy
			}
		default:
			cl.value = bounded(lb, c.Expired) + " expired"
		}
		src := []string{bounded(lb, c.Total) + " total"}
		if c.Expired > 0 && (c.Waiting > 0 || c.Bound > 0) {
			src = append(src, bounded(lb, c.Expired)+" expired")
		}
		cl.source = strings.Join(append(src, sandboxExtGroup), " · ")
	}
	facts = append(facts, cl)

	wp := sandboxFact{label: "Warm reserve", source: sandboxExtGroup, kind: "SandboxWarmPool", group: sandboxExtGroup}
	switch p := w.Counts.WarmPools; {
	case p == nil:
		wp.value, wp.tone = sandboxLeftOut(w, "warmPools")
	case p.Total == 0:
		wp.value = map[bool]string{true: "None Radar can read", false: "None"}[p.LowerBound]
	default:
		readyLB, desiredLB := p.LowerBound || p.ReadyLowerBound, p.LowerBound || p.DesiredLowerBound
		ready, target := bounded(readyLB, int(p.Ready)), bounded(desiredLB, int(p.Desired))
		if readyLB && p.Ready == 0 {
			ready = "unknown"
		}
		if desiredLB && p.Desired == 0 {
			target = "unknown"
		}
		pools := plural(p.Total, "pool", "pools")
		if p.LowerBound {
			pools = fmt.Sprintf("≥%d pools", p.Total)
		}
		if ready == "unknown" || target == "unknown" {
			wp.value = ready + " ready · target " + target + " in " + pools
		} else {
			wp.value = ready + " of " + target + " ready in " + pools
		}
		cause := "status.readyReplicas / spec.replicas"
		var top *agentsandbox.Attention
		for i := range w.Attention {
			if w.Attention[i].Category == agentsandbox.CategoryWarmPool {
				top = &w.Attention[i]
				break
			}
		}
		switch {
		case top != nil:
			wp.tone = sandboxSeverityTone(top.Severity)
			cause = top.Subject.Name + ": " + strings.ToLower(top.Title)
		case readyLB || desiredLB:
		case p.Ready >= p.Desired:
			wp.tone = ToneHealthy
		default:
			wp.tone = ToneDegraded
		}
		wp.source = cause + " · " + sandboxExtGroup
	}
	return append(facts, wp)
}

func sandboxSeverityTone(s agentsandbox.Severity) Tone {
	if s == agentsandbox.SeverityCritical {
		return ToneUnhealthy
	}
	return ToneDegraded
}

// sandboxAge is how long a row's state has lasted. since is the latest
// condition transition Radar can see, and Kubernetes keeps that time when
// only the reason changes, so the state began no earlier: an upper bound,
// rounded up. The controller's Available flip is exact.
func sandboxAge(a agentsandbox.Attention, now time.Time) (text, tip string) {
	if a.Since == nil || !now.After(*a.Since) {
		return "", ""
	}
	d := now.Sub(*a.Since)
	if a.Rule == agentsandbox.RuleControllerNotRunning {
		return shortDuration(d), "Not running for " + shortDuration(d) + ", since its Available condition turned False."
	}
	up := ceilingDuration(d)
	return "up to " + up, "Began up to " + up + " ago. Radar sees when the condition last changed; Kubernetes keeps that time when only the reason changes, so this state may have begun later."
}

// ceilingDuration rounds a duration up to its unit, since it is shown as
// an upper bound: 90 minutes is "1h 30m", a day and a bit is "1d 2h".
func ceilingDuration(d time.Duration) string {
	up := func(unit time.Duration) time.Duration {
		return time.Duration(math.Ceil(float64(d)/float64(unit))) * unit
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(up(time.Second).Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(up(time.Minute).Minutes()))
	case d < 24*time.Hour:
		r := up(time.Minute)
		h, m := int(r.Hours()), int(r.Minutes())%60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m)
	}
	r := up(time.Hour)
	days, h := int(r.Hours())/24, int(r.Hours())%24
	if h == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd %dh", days, h)
}

// sandboxDetail is Radar's reading, then for a slow state that it is an
// advisory Radar's Issues do not raise yet.
func sandboxDetail(a agentsandbox.Attention) string {
	var parts []string
	if a.Caveat != "" {
		parts = append(parts, a.Caveat)
	}
	if a.Reading != "" {
		parts = append(parts, a.Reading)
	}
	if a.Rule == agentsandbox.RuleSlow {
		parts = append(parts, "Radar’s Issues raise it after 30 minutes.")
	}
	return strings.Join(parts, " ")
}

// sandboxImpact is what the row means for the objects around it.
func sandboxImpact(a agentsandbox.Attention) string {
	if a.Rule == agentsandbox.RuleControllerNotRunning && a.Related != nil {
		return strings.TrimSuffix(a.Related.Lead, ":")
	}
	if w := a.WaitingClaims; w != nil && w.Count != nil {
		if *w.Count == 0 {
			return "No unbound claim in progress uses it."
		}
		pre := ""
		if w.LowerBound {
			pre = "At least "
		}
		return sentence(pre + plural(*w.Count, "unbound claim in progress uses", "unbound claims in progress use") + " this pool")
	}
	if a.EmptyPool != nil {
		return "Its warm pool " + a.EmptyPool.Name + " has no sandbox ready."
	}
	return ""
}

func sandboxRefKey(r agentsandbox.Ref) string { return r.Kind + "/" + r.Namespace + "/" + r.Name }

// sandboxRelations are the objects a row rests on that it does not already
// link, each with what Radar could say about it.
func sandboxRelations(a agentsandbox.Attention) []agentsandbox.Relation {
	linked := map[string]bool{sandboxRefKey(a.Subject): true}
	if a.Related != nil {
		for _, r := range a.Related.Refs {
			linked[sandboxRefKey(r)] = true
		}
	}
	if a.EmptyPool != nil {
		linked[sandboxRefKey(*a.EmptyPool)] = true
	}
	var out []agentsandbox.Relation
	for _, r := range a.Relations {
		if !linked[sandboxRefKey(r.Ref)] {
			out = append(out, r)
		}
	}
	return out
}

func sandboxRelationLabel(r agentsandbox.Relation) string {
	switch r.Role {
	case "owner":
		switch r.Ref.Kind {
		case "SandboxWarmPool":
			return "Warm pool"
		case "SandboxClaim":
			return "Claim"
		}
		return r.Ref.Kind
	case "warmPool":
		return "Warm pool"
	case "template":
		return "Template"
	case "sandbox":
		return "Sandbox"
	}
	return r.Role
}

func sandboxLevelTone(l health.Level) Tone {
	switch l {
	case health.LevelHealthy:
		return ToneHealthy
	case health.LevelDegraded:
		return ToneDegraded
	case health.LevelUnhealthy:
		return ToneUnhealthy
	}
	return ToneNeutral
}

func sandboxFoldedSummary(rows []agentsandbox.Attention) string {
	counts := map[agentsandbox.Severity]int{}
	for _, r := range rows {
		counts[r.Severity]++
	}
	var parts []string
	for _, s := range []agentsandbox.Severity{agentsandbox.SeverityCritical, agentsandbox.SeverityAlert, agentsandbox.SeverityWarning} {
		if counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " — " + strings.Join(parts, ", ")
}

// sandboxNextStep drops the command the step quotes inline; it shows on a
// line of its own, to copy.
func sandboxNextStep(a agentsandbox.Attention) string {
	if a.Command == "" {
		return a.NextStep
	}
	return strings.Replace(a.NextStep, " ("+a.Command+")", "", 1)
}
