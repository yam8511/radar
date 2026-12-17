package nativeui

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/topology"
)

// Whether a GitOps tool or Helm puts back what an operation writes, as the web
// UI reads it (packages/k8s-ui/src/utils/gitops-write-guard.ts). No record
// that the source sets a field is "may revert", never "safe": the record is of
// a previous apply, not of what Git declares today.

type pgOpScope struct {
	// kind is metadata, spec or create-child, or one no GitOps tool reverts:
	// status, none, or delete for a Pod the operator recreates.
	kind  string
	paths []string
	owner string
}

func (s pgOpScope) unguarded() bool {
	return s.kind == "status" || s.kind == "delete" || s.kind == "none"
}

type pgOpEvidence struct {
	Manager            *topology.ManagerAnswer `json:"manager"`
	ManagerUnavailable string                  `json:"managerUnavailable"`
	Policy             *pgOpPolicy             `json:"policy"`
	PolicyError        string                  `json:"policyError"`
	Paths              []pgOpPath              `json:"paths"`
}

type pgOpPolicy struct {
	Tool            string `json:"tool"`
	Auto            *bool  `json:"auto"`
	SelfHeal        *bool  `json:"selfHeal"`
	Suspended       *bool  `json:"suspended"`
	Interval        string `json:"interval"`
	Replace         bool   `json:"replace"`
	DriftDetection  string `json:"driftDetection"`
	ObjectReconcile string `json:"objectReconcile"`
}

type pgOpOwner struct {
	Manager     string `json:"manager"`
	Subresource string `json:"subresource"`
	Tool        string `json:"tool"`
}

type pgOpPath struct {
	Path          string      `json:"path"`
	Error         string      `json:"error"`
	LastApplied   string      `json:"lastApplied"`
	OwnedBy       []pgOpOwner `json:"ownedBy"`
	OwnedByGitOps bool        `json:"ownedByGitOps"`
	Approximate   bool        `json:"approximate"`
	Empty         bool        `json:"empty"`
	Ignored       string      `json:"ignored"`
	IgnoredBy     string      `json:"ignoredBy"`
}

func (c *Client) GitOpsWriteEvidence(ctx context.Context, kind, group, namespace, name string, paths []string) (pgOpEvidence, error) {
	if paths == nil {
		paths = []string{}
	}
	var out pgOpEvidence
	err := c.send(ctx, http.MethodPost, "/gitops/write-evidence", nil, map[string]any{
		"kind": kind, "group": group, "namespace": namespace, "name": name, "paths": paths,
	}, &out)
	return out, err
}

type pgOpLevel int

const (
	pgOpNone pgOpLevel = iota
	pgOpInfo
	pgOpMayRevert
	pgOpWillRevert
)

type pgOpVerdict struct {
	level    pgOpLevel
	headline string
	reason   string
	tool     string
	fix      string
	// refs are the managers the verdict names that Radar read.
	refs []topology.ResourceRef
}

func pgOpRef(r topology.ResourceRef) string {
	if r.Namespace == "" {
		return r.Kind + " " + r.Name
	}
	return r.Kind + " " + r.Namespace + "/" + r.Name
}

func pgOpRefNames(refs []topology.ResourceRef) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = pgOpRef(r)
	}
	return strings.Join(names, " and ")
}

func pgOpSameRef(a, b topology.ResourceRef) bool {
	return a.Kind == b.Kind && a.Group == b.Group && a.Namespace == b.Namespace && a.Name == b.Name
}

func pgOpAddRef(refs []topology.ResourceRef, more ...topology.ResourceRef) []topology.ResourceRef {
	for _, r := range more {
		if !slices.ContainsFunc(refs, func(x topology.ResourceRef) bool { return pgOpSameRef(x, r) }) {
			refs = append(refs, r)
		}
	}
	return refs
}

// pgOpClaims are the managers an object's own metadata names. A native Helm
// release's annotations count only when nothing else answers.
func pgOpClaims(e topology.ManagerEvidence) []topology.ManagerClaim {
	gitops := len(e.Recorders) > 0
	var out []topology.ManagerClaim
	for _, c := range e.Claims {
		if !c.Copied {
			out = append(out, c)
			gitops = gitops || c.Source != "helm-release"
		}
	}
	if gitops {
		out = slices.DeleteFunc(out, func(c topology.ManagerClaim) bool { return c.Source == "helm-release" })
	}
	return out
}

func pgOpCandidates(m *topology.ManagerAnswer) []topology.ResourceRef {
	e := m.Direct
	if m.Via != nil {
		e = *m.Via
	}
	qualified := slices.Clone(e.Recorders)
	var out []topology.ResourceRef
	if m.Lead != nil {
		qualified = append(qualified, *m.Lead)
		out = append(out, *m.Lead)
	}
	claims := pgOpClaims(e)
	for _, c := range claims {
		if c.Manager.Namespace != "" {
			qualified = append(qualified, c.Manager)
		}
	}
	for _, c := range claims {
		ref := c.Manager
		if ref.Namespace == "" {
			// A claim without a namespace is the one manager of its kind and
			// name the answer already holds.
			var matches []topology.ResourceRef
			for _, q := range qualified {
				if q.Namespace != "" && q.Kind == ref.Kind && q.Group == ref.Group && q.Name == ref.Name {
					matches = pgOpAddRef(matches, q)
				}
			}
			if len(matches) == 1 {
				ref = matches[0]
			}
		}
		out = pgOpAddRef(out, ref)
	}
	return pgOpAddRef(out, e.Recorders...)
}

// pgOpTool is the GitOps tool of a manager, "" for one that is not a GitOps
// controller.
func pgOpTool(r topology.ResourceRef) string {
	switch {
	case r.Kind == "Application" && r.Group == "argoproj.io":
		return "Argo CD"
	case r.Kind == "Kustomization" && r.Group == "kustomize.toolkit.fluxcd.io", r.Kind == "HelmRelease" && r.Group == "helm.toolkit.fluxcd.io":
		return "Flux"
	}
	return ""
}

func pgOpChainUnread(m *topology.ManagerAnswer) bool {
	if m.ChainEnd != "" && m.ChainEnd != "unfollowed" {
		return true
	}
	return m.Stop != nil && !slices.Contains([]string{"gone", "replaced", "excluded"}, m.Stop.State)
}

// pgOpGuardVerdict judges one write. err is why the evidence could not be
// read: then nothing is known of what manages the object.
func pgOpGuardVerdict(scope pgOpScope, ev *pgOpEvidence, err error) pgOpVerdict {
	if scope.unguarded() {
		return pgOpVerdict{}
	}
	unknown := ""
	switch {
	case err != nil:
		unknown = err.Error()
	case ev == nil:
		unknown = "no answer"
	case ev.ManagerUnavailable != "":
		unknown = gapReason(readreason.Code(ev.ManagerUnavailable))
	}
	if unknown != "" {
		if scope.kind == "create-child" {
			return pgOpVerdict{}
		}
		return pgOpVerdict{level: pgOpMayRevert, tool: "a GitOps tool", headline: "A GitOps tool may revert this change.",
			reason: "Radar couldn't check what manages this resource right now (" + unknown + "), so it can't tell whether a GitOps tool or Helm reverts this change. Close and reopen this dialog to check again."}
	}
	m := ev.Manager
	if m == nil || m.State == "none" || m.State == "unknown" {
		if m != nil && pgOpChainUnread(m) && scope.kind != "create-child" {
			return pgOpVerdict{level: pgOpMayRevert, tool: "a GitOps tool", headline: "A GitOps tool may revert this change.",
				reason: "Radar couldn't follow this resource's controller chain, so it can't tell whether a GitOps tool or Helm manages it."}
		}
		return pgOpVerdict{}
	}

	candidates := pgOpCandidates(m)
	names := pgOpRefNames(candidates)
	out := pgOpVerdict{tool: "a GitOps tool"}
	who := "A GitOps tool"
	owner, helm := "", false
	if m.Lead != nil {
		owner = pgOpTool(*m.Lead)
		helm = m.Lead.Kind == "HelmRelease" && m.Lead.Group == ""
	}
	switch {
	case owner != "":
		out.tool, who = owner, owner+" "+pgOpRef(*m.Lead)
		out.fix = "For a lasting change, change it in the GitOps source."
	case helm:
		out.tool, who = "Helm", "Helm release "+strings.TrimPrefix(pgOpRef(*m.Lead), "HelmRelease ")
		out.fix = "For a lasting change, change the release's chart values."
	}
	for _, r := range candidates {
		if r.Namespace != "" && (pgOpTool(r) != "" || helm) {
			out.refs = append(out.refs, r)
		}
	}
	settle := func(level pgOpLevel, reason string) pgOpVerdict {
		// A list alone does not show that its manager applies the object.
		if m.State == "listed" && m.Via == nil && m.Lead != nil && level >= pgOpMayRevert {
			level = pgOpMayRevert
			reason = "Radar can't confirm " + pgOpRef(*m.Lead) + " applies this object: its status lists it, but the object's metadata doesn't name it. If it does: " + reason
		}
		// A chart adopted by a GitOps tool can still be upgraded by hand.
		if level == pgOpInfo && scope.kind != "create-child" && m.Via == nil && m.Lead != nil && m.Lead.Kind != "HelmRelease" {
			for _, c := range m.Direct.Claims {
				if c.Source == "helm-release" && !c.Copied && !c.Weak {
					level = pgOpMayRevert
					reason += " Its metadata also says Helm release " + strings.TrimPrefix(pgOpRef(c.Manager), "HelmRelease ") + " installed it; the next helm upgrade or rollback of that release may overwrite this change."
					break
				}
			}
		}
		out.level, out.reason = level, reason
		switch level {
		case pgOpWillRevert:
			out.headline = who + " will revert this change."
		case pgOpMayRevert:
			out.headline = who + " may revert this change."
		case pgOpInfo:
			if m.Lead != nil {
				out.headline = cond(m.State == "listed", "Listed by ", "Managed by ") + who + "."
			}
		}
		return out
	}

	if scope.kind == "create-child" {
		if helm {
			return settle(pgOpInfo, "A new object isn't part of the release, so a Helm upgrade is not expected to revert it.")
		}
		return settle(pgOpInfo, "A new object isn't in the GitOps source, so "+names+" is not expected to revert it.")
	}
	// What sets an empty field has nothing to put back.
	if len(scope.paths) > 0 && !slices.ContainsFunc(scope.paths, func(path string) bool {
		return !slices.ContainsFunc(ev.Paths, func(p pgOpPath) bool { return p.Path == path && p.Empty })
	}) {
		return pgOpVerdict{}
	}
	if pgOpChainUnread(m) {
		return settle(pgOpMayRevert, "Radar couldn't follow this resource's controller chain, so it can't tell whether a GitOps tool or Helm manages it.")
	}
	direct := slices.DeleteFunc(pgOpClaims(m.Direct), func(c topology.ManagerClaim) bool { return m.Via != nil && c.Source == "helm-release" })
	if m.Via != nil && len(direct) == 0 {
		out = settle(pgOpInfo, "This resource is generated from "+pgOpRef(m.Via.Object)+"; changes to the parent may replace it.")
		out.headline = "Generated from " + pgOpRef(m.Via.Object) + "."
		return out
	}
	if m.Via != nil || m.State == "disagree" || m.State == "shared" || len(candidates) > 1 {
		return settle(pgOpMayRevert, names+" may overwrite these fields. A single manager's ignore rules or sync policy cannot exempt this change.")
	}
	if helm {
		set := slices.ContainsFunc(ev.Paths, func(p pgOpPath) bool {
			return slices.Contains(scope.paths, p.Path) && slices.ContainsFunc(p.OwnedBy, func(o pgOpOwner) bool { return o.Tool == "helm" })
		})
		return settle(pgOpMayRevert, cond(set, "Helm set this field; the next Helm upgrade or rollback will overwrite it.",
			"If the chart sets this field, the next Helm upgrade or rollback will overwrite it."))
	}
	optedOut := ev.Policy != nil && ev.Policy.ObjectReconcile == "ignore"
	if (m.State != "agree" && m.State != "listed" || owner == "") && !optedOut {
		return settle(pgOpMayRevert, "This resource's metadata names "+names+", but its recorded membership isn't confirmed. A sync may overwrite this change.")
	}
	if owner == "" {
		return settle(pgOpMayRevert, "Radar doesn't know how "+names+" treats this change.")
	}
	worst, reason := pgOpNone, ""
	for _, path := range scope.paths {
		if l, why := pgOpPathVerdict(*m.Lead, ev, path); l > worst || reason == "" {
			worst, reason = l, why
		}
	}
	return settle(worst, reason)
}

// pgOpPathVerdict judges one field against its manager's sync policy.
func pgOpPathVerdict(lead topology.ResourceRef, ev *pgOpEvidence, path string) (pgOpLevel, string) {
	tool, kind, policy := pgOpTool(lead), "the "+lead.Kind, ev.Policy
	helm := lead.Kind == "HelmRelease"
	nextSync := "the next sync"
	if tool == "Flux" {
		nextSync = "the next reconcile"
		if policy != nil && policy.Interval != "" {
			nextSync += " (every " + policy.Interval + ")"
		}
	}
	var pe *pgOpPath
	for i := range ev.Paths {
		if ev.Paths[i].Path == path {
			pe = &ev.Paths[i]
		}
	}
	ignored := ""
	if pe != nil {
		ignored = pe.Ignored
	}
	reconcile := ""
	if policy != nil {
		reconcile = policy.ObjectReconcile
	}
	rule := func(def string) string { return orDefault(pe.IgnoredBy, def) }
	exempt := ""
	switch {
	case helm && reconcile == "ignore":
		exempt = "the object opts out of drift detection"
	case helm && ignored == "effective":
		exempt = "drift detection ignores this field (" + rule("ignore rule") + ")"
	case !helm && reconcile == "ignore":
		return pgOpInfo, "This object opts out of " + tool + " reconciliation, so a sync is not expected to overwrite it."
	case reconcile == "if-not-present":
		return pgOpMayRevert, "This object carries " + tool + "'s IfNotPresent annotation, but Radar can't confirm the GitOps source declares it; if it doesn't, the next reconcile overwrites this change."
	case !helm && ignored == "effective":
		return pgOpInfo, capitalized(kind) + " ignores this field (" + rule("ignore rule") + "), so a sync is not expected to overwrite it."
	}
	declared := pe != nil && pe.Error == "" && (pe.LastApplied == "present" || pe.OwnedByGitOps)
	replace := policy != nil && policy.Replace
	if !declared && !replace {
		const may = "It may be overwritten on sync if the GitOps source declares this field."
		if pe == nil || pe.Error != "" {
			cause := ""
			if pe != nil {
				cause = " (" + pe.Error + ")"
			}
			return pgOpMayRevert, "Radar can't see which fields the GitOps source declares" + cause + ". " + may
		}
		return pgOpMayRevert, "Radar found no record of the GitOps source setting this field, but that doesn't rule it out. " + may
	}
	switch ignored {
	case "unevaluated":
		return pgOpMayRevert, "Radar can't confirm " + kind + "'s ignore rule (" + rule("spec.ignoreDifferences") + ") covers this field, so the next sync may overwrite it."
	case "comparison-only":
		return pgOpMayRevert, capitalized(kind) + " excludes this field from comparison (" + rule("ignoreDifferences") + ") without RespectIgnoreDifferences, so self-heal won't react, but the next sync will overwrite it."
	}
	why := capitalized(kind) + " syncs with Replace=true, which replaces the whole object."
	if declared {
		note := "the last applied configuration sets this field"
		if pe.OwnedByGitOps {
			for _, o := range pe.OwnedBy {
				if o.Subresource == "" && (o.Tool == "argocd" && tool == "Argo CD" || o.Tool == "fluxcd" && tool == "Flux") {
					note = o.Manager + cond(pe.Approximate, " manages", " owns") + " this field"
					break
				}
			}
		}
		why = "The GitOps source sets this field (" + note + ")."
	}
	on := func(b *bool) bool { return b != nil && *b }
	switch {
	case exempt != "":
		return pgOpMayRevert, why + " Flux won't correct it as drift because " + exempt + ", but the next Helm upgrade overwrites it."
	case policy == nil:
		return pgOpMayRevert, why + " Radar couldn't read " + kind + "'s sync policy (" + orDefault(ev.PolicyError, "unavailable") + "); the next sync will overwrite it."
	case on(policy.Suspended):
		return pgOpMayRevert, why + " " + capitalized(kind) + " is suspended; resuming it will overwrite this change."
	case on(policy.SelfHeal):
		return pgOpWillRevert, why + " It will be overwritten at " + nextSync + "."
	case helm:
		return pgOpMayRevert, why + " Drift detection is " + orDefault(policy.DriftDetection, "disabled") + ", so it stays until the next Helm upgrade by Flux overwrites it."
	case tool == "Argo CD" && on(policy.Auto):
		return pgOpMayRevert, why + " Self-heal is off; the next sync will overwrite it."
	}
	return pgOpMayRevert, why + " Auto-sync is off; the next sync will overwrite it."
}

func capitalized(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// pgOpGuard is the guard of one open dialog.
type pgOpGuard struct {
	key     string
	pending bool
	ev      *pgOpEvidence
	err     error
	acked   bool
	// ackFor is the verdict the acknowledgement was given for.
	ackFor string
}

func (g *pgOpGuard) verdict(scope pgOpScope) pgOpVerdict { return pgOpGuardVerdict(scope, g.ev, g.err) }

func (g *pgOpGuard) satisfied(scope pgOpScope) bool {
	if scope.unguarded() {
		return true
	}
	if g.pending || g.key == "" {
		return false
	}
	v := g.verdict(scope)
	return v.level < pgOpMayRevert || g.acked && g.ackFor == v.headline+v.reason
}

// readGuard asks what manages t, once per set of fields an open dialog writes.
func (a *App) readGuard(g *pgOpGuard, t cnpgTarget, scope pgOpScope) {
	a.readGuardOf(g, t, cnpgGroup, scope)
}

func (a *App) readGuardOf(g *pgOpGuard, t cnpgTarget, group string, scope pgOpScope) {
	if scope.unguarded() {
		return
	}
	key := scope.kind + ":" + strings.Join(scope.paths, ",")
	if g.key == key {
		return
	}
	g.key, g.pending = key, true
	go func() {
		ev, err := a.client.GitOpsWriteEvidence(context.Background(), t.Kind, group, t.Namespace, t.Name, scope.paths)
		a.post(func() {
			if g.key != key {
				return
			}
			g.pending, g.err, g.ev = false, err, nil
			if err == nil {
				g.ev = &ev
			}
		})
	}()
}

func (a *App) guardView(c *ui.Context, p *palette, g *pgOpGuard, scope pgOpScope, busy bool, close func()) {
	if scope.kind == "delete" {
		setSmall(c, p, scope.owner+" recreates this Pod; GitOps sync is not involved.")
		return
	}
	if scope.unguarded() {
		return
	}
	if g.pending || g.key == "" {
		ui.Row(c).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Well).AlignItems(ui.Center).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			small(c, "Checking GitOps ownership…", p.Text2)
		})
		return
	}
	v := g.verdict(scope)
	if v.level == pgOpNone {
		return
	}
	links := func() {
		for _, r := range v.refs {
			if setLink(c, p, "manager"+pgOpRef(r), "View "+pgOpRef(r), busy) {
				close()
				if r.Group == "" {
					a.openHelmByName(r.Namespace, r.Name)
				} else {
					a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
				}
			}
		}
	}
	if v.level == pgOpInfo {
		ui.Column(c).Gap(4).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Well).Children(func() {
			setSmall(c, p, strings.TrimSpace(v.headline+" "+v.reason))
			links()
		})
		return
	}
	ui.Column(c).Gap(8).Children(func() {
		overviewAlert(c, p, &Alert{Tone: ToneDegraded, Title: v.headline, Text: strings.TrimSpace(v.reason + " " + v.fix)})
		links()
		if g.ackFor != v.headline+v.reason {
			g.ackFor, g.acked = v.headline+v.reason, false
		}
		choice.Checkbox(c.Key("ack"), &g.acked, "I understand "+v.tool+" "+cond(v.level == pgOpWillRevert, "will", "may")+" revert this.", choice.CheckboxProps{}).Disabled(busy)
	})
}
