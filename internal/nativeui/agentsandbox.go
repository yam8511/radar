package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
)

const (
	pageSandbox = "page:agent-sandbox"

	sandboxGroup    = "agents.x-k8s.io"
	sandboxExtGroup = "extensions.agents.x-k8s.io"

	// sandboxAttentionShown rows show before the rest fold; the server
	// orders them worst first.
	sandboxAttentionShown = 8

	sandboxInterval = 30 * time.Second
)

// The workspace's screens, in the order the sidebar lists them.
const (
	sandboxTabOverview = iota
	sandboxTabSandboxes
	sandboxTabClaims
	sandboxTabWarmPools
)

var sandboxTabs = []string{"Overview", "Sandboxes", "Claims", "Warm pools"}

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

// sandboxInstalled says the cluster serves any of Agent Sandbox's kinds.
func (a *App) sandboxInstalled() bool {
	for kind, group := range map[string]string{"Sandbox": sandboxGroup, "SandboxClaim": sandboxExtGroup, "SandboxWarmPool": sandboxExtGroup, "SandboxTemplate": sandboxExtGroup} {
		if _, ok := a.catalog.ForRef(kind, group); ok {
			return true
		}
	}
	return false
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
func sandboxLeftOut(w *sandboxWorkspace, key string) (string, health.Level) {
	cov := w.Coverage[key]
	switch cov.State {
	case integration.KindCoverageNotInstalled:
		return "Not installed", health.LevelNeutral
	case integration.KindCoverageDenied:
		return "Unknown — no access (missing " + sandboxKindPermission[key] + ")", health.LevelUnknown
	}
	return "Unknown — " + coverageLabel(covOf(w.Coverage, key)), health.LevelUnknown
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
func sandboxController(c agentsandbox.Controller, now time.Time) (text string, level health.Level, unknown bool) {
	held := func(s string) string {
		if c.Since != nil && now.After(*c.Since) {
			return s + " for " + sandboxSpan(now.Sub(*c.Since))
		}
		return s
	}
	switch c.State {
	case agentsandbox.ControllerRunning:
		if c.Ready != nil && c.Desired != nil {
			return fmt.Sprintf("Running (%d/%d ready)", *c.Ready, *c.Desired), health.LevelHealthy, false
		}
		return "Running", health.LevelHealthy, false
	case agentsandbox.ControllerNotReady:
		return held("Not ready"), health.LevelUnhealthy, false
	case agentsandbox.ControllerScaledToZero:
		return held("Scaled to zero"), health.LevelUnhealthy, false
	case agentsandbox.ControllerNotInstalled:
		return "Not installed", health.LevelNeutral, false
	case agentsandbox.ControllerNotFound:
		return "Unknown — not found as " + c.Namespace + "/" + c.Name, health.LevelUnknown, true
	}
	if c.Code == "user_forbidden" {
		return "Unknown — no access (missing get deployments in namespace " + c.Namespace + ")", health.LevelUnknown, true
	}
	why := "not read"
	if s, ok := sandboxControllerUnread[string(c.Code)]; ok {
		why = s
	} else if c.Code != "" {
		why = gapReason(c.Code)
	}
	return "Unknown — " + why, health.LevelUnknown, true
}

// sandboxCoverageGaps names each kind the summary read only in part, and the
// controller when it could not be read.
func sandboxCoverageGaps(w *sandboxWorkspace) []string {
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
			gaps = append(gaps, sandboxKindLabel[k]+" ("+coverageLabel(&cov)+")")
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
	level                health.Level
	link                 string // what its link reads; empty for none
}

func sandboxFacts(w *sandboxWorkspace, now time.Time) []sandboxFact {
	ctrl, level, _ := sandboxController(w.Controller, now)
	src := "Deployment " + w.Controller.Namespace + "/" + w.Controller.Name + " · cluster-level check, outside namespace filter"
	if w.Controller.State == agentsandbox.ControllerNotInstalled {
		src = "No Agent Sandbox CRDs served"
	}
	facts := []sandboxFact{{label: "Controller", value: ctrl, level: level, source: src}}
	switch w.Controller.State {
	case agentsandbox.ControllerRunning, agentsandbox.ControllerNotReady, agentsandbox.ControllerScaledToZero:
		facts[0].link = "Deployment"
	}
	none := func(lowerBound bool) (string, health.Level) {
		if lowerBound {
			return "None Radar can read", health.LevelUnknown
		}
		return "None", health.LevelNeutral
	}

	sb := sandboxFact{label: "Sandboxes", source: sandboxGroup, link: "Sandboxes"}
	switch s := w.Counts.Sandboxes; {
	case s == nil:
		sb.value, sb.level = sandboxLeftOut(w, "sandboxes")
	case s.Total == 0:
		sb.value, sb.level = none(s.LowerBound)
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
			sb.level = health.LevelUnhealthy
		case s.SuspensionBlocked > 0 || s.Unschedulable > 0:
			sb.level = sandboxAlert
		case s.Starting > 0 || s.Unknown > 0:
			sb.level = health.LevelDegraded
		case lb:
			sb.level = health.LevelUnknown
		case s.Running > 0:
			sb.level = health.LevelHealthy
		default:
			sb.level = health.LevelNeutral
		}
		sb.source = strings.Join(append(append([]string{bounded(lb, s.Total) + " total"}, sub...), sandboxGroup), " · ")
	}
	facts = append(facts, sb)

	cl := sandboxFact{label: "Claims", source: sandboxExtGroup, link: "Claims"}
	switch c := w.Counts.Claims; {
	case c == nil:
		cl.value, cl.level = sandboxLeftOut(w, "claims")
	case c.Total == 0:
		cl.value, cl.level = none(c.LowerBound)
	default:
		lb := c.LowerBound
		switch {
		case c.Waiting > 0:
			cl.value, cl.level = bounded(lb, c.Waiting)+" waiting · "+bounded(lb, c.Bound)+" bound", health.LevelDegraded
		case c.Bound > 0:
			cl.value, cl.level = bounded(lb, c.Bound)+" bound", health.LevelHealthy
		default:
			cl.value, cl.level = bounded(lb, c.Expired)+" expired", health.LevelNeutral
		}
		if lb && c.Waiting == 0 {
			cl.level = health.LevelUnknown
		}
		src := []string{bounded(lb, c.Total) + " total"}
		if c.Expired > 0 && (c.Waiting > 0 || c.Bound > 0) {
			src = append(src, bounded(lb, c.Expired)+" expired")
		}
		cl.source = strings.Join(append(src, sandboxExtGroup), " · ")
	}
	facts = append(facts, cl)

	wp := sandboxFact{label: "Warm reserve", source: sandboxExtGroup, link: "Warm pools"}
	switch p := w.Counts.WarmPools; {
	case p == nil:
		wp.value, wp.level = sandboxLeftOut(w, "warmPools")
	case p.Total == 0:
		wp.value, wp.level = none(p.LowerBound)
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
			wp.level = sandboxSeverityLevel(top.Severity)
			cause = top.Subject.Name + ": " + strings.ToLower(top.Title)
			if plain, _ := sandboxSchedulerReason(top); plain != "" {
				cause = top.Subject.Name + ": can’t schedule (" + strings.ToLower(plain) + ")"
			}
		case readyLB || desiredLB:
			wp.level = health.LevelUnknown
		case p.Ready >= p.Desired:
			wp.level = health.LevelHealthy
		default:
			wp.level = health.LevelDegraded
		}
		wp.source = cause + " · " + sandboxExtGroup
	}
	return append(facts, wp)
}

// sandboxImpact is what a row means for the objects around it.
func sandboxImpact(a agentsandbox.Attention) []pgHARun {
	if a.Rule == agentsandbox.RuleControllerNotRunning && a.Related != nil {
		return []pgHARun{pgFaint(strings.TrimSuffix(a.Related.Lead, ":"))}
	}
	if w := a.WaitingClaims; w != nil && w.Count != nil {
		if *w.Count == 0 {
			return []pgHARun{pgFaint("no unbound claim in progress uses it")}
		}
		return []pgHARun{pgFaint(cond(w.LowerBound, "at least ", "") +
			plural(*w.Count, "unbound claim in progress uses", "unbound claims in progress use") + " this pool")}
	}
	if a.EmptyPool != nil {
		return []pgHARun{pgFaint("its warm pool "), sbScreenTo(*a.EmptyPool), pgFaint(" has no sandbox ready")}
	}
	return nil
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
