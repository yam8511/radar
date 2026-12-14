package nativeui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	"github.com/skyhook-io/radar/pkg/kagent"
)

const (
	pageKagent = "page:kagent"

	kagentTabOverview = "Overview"
	kagentTabAgents   = "Agents"
	kagentTabServers  = "MCP servers"
	kagentTabModels   = "Models"
)

var kagentTabs = []string{kagentTabOverview, kagentTabAgents, kagentTabServers, kagentTabModels}

// kagentWorkspace is GET /api/kagent/workspace: configuration and dependency
// findings over what the caller can read. coverage is the namespaces shown;
// referenceCoverage is wider, for references that leave them.
type kagentWorkspace struct {
	Context           string                              `json:"context"`
	Installed         bool                                `json:"installed"`
	Namespaces        []string                            `json:"namespaces"`
	ForcedNamespace   string                              `json:"forcedNamespace,omitempty"`
	Coverage          map[string]integration.KindCoverage `json:"coverage"`
	ReferenceCoverage map[string]integration.KindCoverage `json:"referenceCoverage"`
	kagent.Workspace
	Groups []kagent.AttentionGroup `json:"groups"`
	Counts kagent.Counts           `json:"counts"`
}

func (w kagentWorkspace) coverage(key string) integration.KindCoverage {
	if c, ok := w.Coverage[key]; ok {
		return c
	}
	return integration.KindCoverage{State: integration.KindCoverageUncached}
}

// unread: nothing of this kind could be read, so its count is unknown, not
// zero.
func (w kagentWorkspace) unread(key string) bool {
	switch w.coverage(key).State {
	case integration.KindCoverageDenied, integration.KindCoverageUncached, integration.KindCoverageSyncing, integration.KindCoverageError:
		return true
	}
	return false
}

// kagentSessions is the part of GET /api/substrate/kagent/summary the window
// shows: sessions per Agent, read from Agent Substrate's snapshot.
type kagentSessions struct {
	Rows       []kagentSessionRow `json:"rows"`
	Total      int                `json:"total"`
	LowerBound bool               `json:"lowerBound"`
	Offset     int                `json:"offset"`
}

type kagentSessionRow struct {
	Agent struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
	} `json:"agent"`
	Sessions struct {
		Total int `json:"total"`
	} `json:"sessions"`
	Complete bool `json:"complete"`
	Crashed  int  `json:"crashed"`
}

// partial: the page read is not every Agent, or the server said its counts
// are lower bounds.
func (s kagentSessions) partial() bool {
	if s.LowerBound || s.Offset+len(s.Rows) < s.Total {
		return true
	}
	for _, r := range s.Rows {
		if !r.Complete {
			return true
		}
	}
	return false
}

func (s kagentSessions) row(ref kagent.ObjectRef) (kagentSessionRow, bool) {
	for _, r := range s.Rows {
		if r.Agent.Namespace == ref.Namespace && r.Agent.Name == ref.Name {
			return r, true
		}
	}
	return kagentSessionRow{}, false
}

func (c *Client) KagentWorkspace(ctx context.Context, namespaces []string) (kagentWorkspace, error) {
	var out kagentWorkspace
	err := c.do(ctx, http.MethodGet, "/kagent/workspace", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) KagentSessions(ctx context.Context, namespaces []string) (kagentSessions, error) {
	q := url.Values{"namespaces": {strings.Join(namespaces, ",")}, "limit": {"1000"}}
	var out kagentSessions
	err := c.do(ctx, http.MethodGet, "/substrate/kagent/summary", q, &out)
	return out, err
}

type kagentView struct {
	tab      string
	ws       loaded[kagentWorkspace]
	sessions loaded[kagentSessions]

	// open is the object whose page shows, over the tabs.
	open *kagent.ObjectRef

	problems map[string]bool
	query    string
	unused   bool

	agentSel, serverSel, modelSel, providerSel     int
	agentTable, serverTable, modelTable, provTable ui.ListState

	scroll, objectScroll ui.ScrollState
}

func newKagentView() *kagentView {
	return &kagentView{tab: kagentTabOverview, problems: map[string]bool{}, agentSel: -1, serverSel: -1, modelSel: -1, providerSel: -1}
}

func (a *App) kagentInstalled() bool {
	_, ok := a.catalog.ForRef(kagent.KindAgent, kagent.Group)
	return ok
}

func (a *App) loadKagent() {
	v := a.kagent
	ns := a.selectedNamespaces()
	load(a, &v.ws, func(ctx context.Context) (kagentWorkspace, error) { return a.client.KagentWorkspace(ctx, ns) })
	load(a, &v.sessions, func(ctx context.Context) (kagentSessions, error) { return a.client.KagentSessions(ctx, ns) })
}

// pluralWord is the word for a count without the number; "≥1" reads as
// many.
func pluralWord(c kagent.Count, one, many string) string {
	if c.N == 1 && !c.LowerBound {
		return one
	}
	return many
}

// kagentCount reads a count with its certainty: ≥ when Radar could not read
// everything it would count.
func kagentCount(c kagent.Count) string {
	if c.LowerBound {
		return fmt.Sprintf("≥%d", c.N)
	}
	return fmt.Sprint(c.N)
}

func kagentTone(t kagent.Tone) Tone {
	switch t {
	case kagent.ToneHealthy:
		return ToneHealthy
	case kagent.ToneDegraded, kagent.ToneAlert:
		return ToneDegraded
	case kagent.ToneUnhealthy:
		return ToneUnhealthy
	}
	return ToneNeutral
}

var kagentChangeLabels = map[string]string{
	"prepared": "Prepared", "preparing": "Processing", "blocked": "Blocked", "failed": "Failed",
	"notProcessed": "Not yet processed", "notReported": "Not reported", "notReady": "Not ready", "deleting": "Deleting",
}

func kagentChangeText(state string) string {
	if s, ok := kagentChangeLabels[state]; ok {
		return s
	}
	return "Unknown"
}

var kagentRoleLabels = map[string]string{
	"model": "Agent model", "subagentModel": "Subagent model", "summarizer": "Summarizer", "embedding": "Embedding",
	"mcpServer": "MCP server", "subagentMcpServer": "Subagent MCP server", "template": "Template", "subagentTemplate": "Subagent template",
	"harness": "Harness", "workerPool": "Worker pool", "egressPolicy": "Egress policy", "systemPrompt": "System prompt",
	"promptSource": "Prompt source", "outputSchema": "Output schema",
}

func kagentRoleText(role string) string {
	if s, ok := kagentRoleLabels[role]; ok {
		return s
	}
	return role
}

func kagentEffectText(effect string) string {
	switch effect {
	case "blocked":
		return "blocked (first reported cause)"
	case "mayRunWithoutTools":
		return "may run without its tools"
	}
	return "uses it"
}

func kagentConsumers(i kagent.Impact) string {
	switch i.Consumers {
	case "noneSeen":
		return "No Agent consumers seen in what Radar can read"
	case "none":
		return "No Agent uses it — may be staged"
	}
	if i.LowerBound {
		return fmt.Sprintf("≥%d Agents", i.Count)
	}
	return plural(i.Count, "Agent", "Agents")
}

// kagentMCPStatus is what controller discovery says of a server; it is not
// what a running session can reach.
func kagentMCPStatus(r kagent.ReadingView, failing bool) string {
	switch {
	case r.State == kagent.StateStale && failing:
		return "Not processed · last discovery failed"
	case r.State == kagent.StateStale:
		return "Latest change not processed"
	case r.State == kagent.StateNotReady:
		return "Not accepted"
	case failing:
		return "Discovery failed"
	case r.State == kagent.StateReady:
		return "Discovery OK"
	case r.State == kagent.StateDiscoveryOff:
		return "Discovery disabled"
	case r.State == kagent.StateNotReported:
		return "Discovery not reported"
	}
	return r.Text
}

func kagentModelStatus(r kagent.ReadingView) string {
	switch {
	case r.State == kagent.StateStale:
		return "Latest change not processed"
	case r.State == kagent.StateReady:
		return "References resolved"
	case r.Reason == "APIKeySecretNotFound":
		return "API key Secret missing"
	case r.Reason == "APIKeySecretKeyNotFound":
		return "API key Secret key missing"
	case r.Condition == "Accepted" && r.State == kagent.StateFailed:
		return "Not accepted"
	case r.State == kagent.StateNotReported:
		return "Not reported"
	}
	return r.Text
}

// kagentCredential names the Secret and key a model uses; Radar never reads
// their values.
func kagentCredential(cr kagent.Credential) string {
	if cr.Secret != nil {
		key := "key not named"
		if cr.Key != "" {
			key = "key " + cr.Key
		}
		return cr.Secret.NamespacedName() + " · " + key
	}
	switch cr.Mode {
	case "actorJwt":
		return "Actor identity"
	case "tokenPassthrough":
		return "Token passthrough"
	case "none":
		return "No credential declared"
	}
	return cr.Mode
}

var kagentFindingTitles = map[string]string{
	kagent.ReasonNoPreparedRevision:     "No session can start",
	kagent.ReasonChangeBlocked:          "Latest change blocked",
	kagent.ReasonChangeFailed:           "Latest change failed",
	kagent.ReasonPreparationRetrying:    "Golden build failing, kagent retrying",
	kagent.ReasonPreparationFailed:      "Sandbox preparation failed",
	kagent.ReasonWorkerPoolMissing:      "WorkerPool not found",
	kagent.ReasonNotReady:               "kagent reports it not ready",
	kagent.ReasonNotReported:            "kagent has not reported on it",
	kagent.ReasonEgressNotApplied:       "Egress grants not applied",
	kagent.ReasonModelConfigRejected:    "ModelConfig not accepted",
	kagent.ReasonAPIKeySecretMissing:    "API key Secret or key missing",
	kagent.ReasonModelConfigRefsMissing: "ModelConfig reference missing",
	kagent.ReasonToolDiscoveryFailed:    "Tool discovery failed",
	kagent.ReasonDependencyMissing:      "Declared dependency missing",
	kagent.ReasonDependencyNotPermitted: "Reference not permitted",
}

var kagentFindingReadings = map[string]string{
	kagent.ReasonToolDiscoveryFailed:    "kagent's controller can't discover this server's tools; sessions may run without them.",
	kagent.ReasonAPIKeySecretMissing:    "kagent cannot resolve the API key Secret or key this model names.",
	kagent.ReasonModelConfigRejected:    "kagent did not accept this model's configuration.",
	kagent.ReasonModelConfigRefsMissing: "kagent could not resolve a Secret or ConfigMap this model names.",
	kagent.ReasonNoPreparedRevision:     "No revision has been prepared, so no session can start.",
	kagent.ReasonChangeBlocked:          "kagent could not prepare the latest change. New sessions still use the last prepared revision.",
	kagent.ReasonChangeFailed:           "kagent failed to prepare the latest change. New sessions still use the last prepared revision.",
	kagent.ReasonEgressNotApplied:       "The declared egress grants were not applied. Sessions may run without them.",
}

func kagentFindingTitle(f kagent.ObjectFinding) string {
	if t, ok := kagentFindingTitles[f.Reason]; ok {
		return t
	}
	return f.Subject.Kind + " needs attention"
}

// kagentFindingDetail is what the finding means for sessions, then what it
// means for its consumers when nothing uses it.
func kagentFindingDetail(f kagent.ObjectFinding) string {
	d, ok := kagentFindingReadings[f.Reason]
	if !ok {
		if strings.HasPrefix(f.Reason, "KagentDependency") {
			d = f.Message
		} else {
			d = "kagent reported a problem with this configuration."
		}
	}
	if f.Affects != nil && f.Affects.Count == 0 {
		d += " " + kagentConsumers(*f.Affects) + "."
	}
	return d
}

// kagentRawMessage is kagent's own words, beside Radar's reading; dependency
// findings already carry them in their detail.
func kagentRawMessage(f kagent.ObjectFinding, readings map[string]kagent.ReadingView) string {
	if strings.HasPrefix(f.Reason, "KagentDependency") {
		return ""
	}
	if r, ok := readings[f.Subject.Key()]; ok && r.Message != "" {
		return r.Message
	}
	return f.Message
}

func (w kagentWorkspace) readings() map[string]kagent.ReadingView {
	out := map[string]kagent.ReadingView{}
	for _, x := range w.Agents {
		out[x.Ref.Key()] = x.Reading
	}
	for _, x := range w.Models {
		out[x.Ref.Key()] = x.Reading
	}
	for _, x := range w.MCPServers {
		out[x.Ref.Key()] = x.Reading
	}
	return out
}

// kagentAttention is Needs attention: the groups in order (critical first,
// then those that affect Agents), with groups nobody uses kept apart, since
// they may be staged.
type kagentAttention struct {
	active, unused []kagent.AttentionGroup
	// unusedLabel counts the unused subjects by kind; unusedBound says the
	// consumers were not all read.
	unusedLabel string
	unusedBound bool
}

func (w kagentWorkspace) findingByID() map[string]kagent.ObjectFinding {
	out := make(map[string]kagent.ObjectFinding, len(w.Findings))
	for _, f := range w.Findings {
		out[f.ID] = f
	}
	return out
}

// attention keeps the groups that concern agent, or every group when agent
// is nil.
func (w kagentWorkspace) attention(agent *kagent.ObjectRef) kagentAttention {
	byID := w.findingByID()
	var refs []kagent.Reference
	if agent != nil {
		for _, x := range w.Agents {
			if x.Ref == *agent {
				refs = x.References
			}
		}
	}
	concerns := func(f kagent.ObjectFinding) bool {
		if agent == nil || f.Subject == *agent {
			return true
		}
		for _, r := range refs {
			if r.Target == f.Subject && (f.Reason != kagent.ReasonDependencyNotPermitted || r.State == "notPermitted") {
				return true
			}
		}
		if f.Affects != nil {
			for _, x := range f.Affects.Agents {
				if x.Agent == *agent {
					return true
				}
			}
		}
		return false
	}
	var groups []kagent.AttentionGroup
	for _, g := range w.Groups {
		ids := slices.Clone(g.Findings)
		for _, fo := range g.Folded {
			ids = append(ids, fo.Finding)
		}
		if slices.ContainsFunc(ids, func(id string) bool { f, ok := byID[id]; return ok && concerns(f) }) {
			groups = append(groups, g)
		}
	}
	priority := func(g kagent.AttentionGroup) int {
		if g.Severity == kagent.SeverityCritical {
			return 0
		}
		if slices.ContainsFunc(g.Findings, func(id string) bool { f := byID[id]; return f.Affects != nil && f.Affects.Count > 0 }) {
			return 1
		}
		return 2
	}
	sort.SliceStable(groups, func(i, j int) bool { return priority(groups[i]) < priority(groups[j]) })
	var out kagentAttention
	subjects := map[string]kagent.ObjectRef{}
	for _, g := range groups {
		unused := agent == nil && g.Severity != kagent.SeverityCritical && !slices.ContainsFunc(g.Findings, func(id string) bool {
			f := byID[id]
			return f.Affects == nil || f.Affects.Count != 0
		})
		if !unused {
			out.active = append(out.active, g)
			continue
		}
		out.unused = append(out.unused, g)
		for _, id := range g.Findings {
			f := byID[id]
			subjects[f.Subject.Key()] = f.Subject
			if f.Affects != nil && f.Affects.LowerBound {
				out.unusedBound = true
			}
		}
	}
	var parts []string
	for _, k := range [][2]string{{kagent.KindRemoteMCPServer, "MCP server"}, {kagent.KindModelConfig, "model"}, {kagent.KindAgent, "Agent"}} {
		n := 0
		for _, s := range subjects {
			if s.Kind == k[0] {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, plural(n, k[1], k[1]+"s"))
		}
	}
	out.unusedLabel = strings.Join(parts, ", ")
	return out
}

// foldedUnder lists the findings folded under each lead finding: the same
// cause reported again by the objects it reaches.
func (w kagentWorkspace) foldedUnder() map[string][]kagent.ObjectFinding {
	byID := w.findingByID()
	out := map[string][]kagent.ObjectFinding{}
	for _, g := range w.Groups {
		for _, fo := range g.Folded {
			if f, ok := byID[fo.Finding]; ok {
				out[fo.Under] = append(out[fo.Under], f)
			}
		}
	}
	return out
}

// problemAgents are the Agents a finding concerns: its subject, the Agents
// it affects, and the Agents that reference its subject.
func (w kagentWorkspace) problemAgents() map[string]bool {
	out := map[string]bool{}
	subjects := map[kagent.ObjectRef]bool{}
	for _, f := range w.Findings {
		out[f.Subject.Key()] = true
		subjects[f.Subject] = true
		if f.Affects != nil {
			for _, x := range f.Affects.Agents {
				out[x.Agent.Key()] = true
			}
		}
	}
	for _, x := range w.Agents {
		if slices.ContainsFunc(x.References, func(r kagent.Reference) bool { return subjects[r.Target] }) {
			out[x.Ref.Key()] = true
		}
	}
	return out
}

func (w kagentWorkspace) findingSubjects() map[string]bool {
	out := map[string]bool{}
	for _, f := range w.Findings {
		out[f.Subject.Key()] = true
	}
	return out
}

func kagentMatches(query string, fields ...string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	return slices.ContainsFunc(fields, func(f string) bool { return strings.Contains(strings.ToLower(f), q) })
}

// problemsFirst orders rows with problems first and keeps the server's
// order otherwise.
func problemsFirst[T any](rows []T, problem func(T) bool) []T {
	out := slices.Clone(rows)
	sort.SliceStable(out, func(i, j int) bool { return problem(out[i]) && !problem(out[j]) })
	return out
}

func (v *kagentView) shownAgents(w kagentWorkspace, overview bool) (rows []kagent.AgentView, total, problems int) {
	bad := w.problemAgents()
	isProblem := func(x kagent.AgentView) bool { return bad[x.Ref.Key()] }
	for _, x := range w.Agents {
		model := ""
		if x.Model != nil {
			model = x.Model.Ref.Name
		}
		if !overview && !kagentMatches(v.query, x.Ref.Name, x.Ref.Namespace, model) {
			continue
		}
		total++
		if isProblem(x) {
			problems++
		}
		if overview || !v.problems[kagentTabAgents] || isProblem(x) {
			rows = append(rows, x)
		}
	}
	return problemsFirst(rows, isProblem), total, problems
}

func kagentServerProblem(s kagent.MCPServerView) bool { return s.Failing || len(s.AskedNotOffered) > 0 }

func (v *kagentView) shownServers(w kagentWorkspace) (rows []kagent.MCPServerView, total, problems int) {
	for _, s := range w.MCPServers {
		fields := append([]string{s.Ref.Name, s.Ref.Namespace}, s.ToolsOffered...)
		for _, t := range s.AskedNotOffered {
			fields = append(fields, t.Tool)
		}
		if !kagentMatches(v.query, fields...) {
			continue
		}
		total++
		if kagentServerProblem(s) {
			problems++
		}
		if !v.problems[kagentTabServers] || kagentServerProblem(s) {
			rows = append(rows, s)
		}
	}
	return problemsFirst(rows, kagentServerProblem), total, problems
}

func (v *kagentView) shownModels(w kagentWorkspace) (rows []kagent.ModelView, total, problems int) {
	bad := w.findingSubjects()
	isProblem := func(m kagent.ModelView) bool { return bad[m.Ref.Key()] }
	for _, m := range w.Models {
		secret := ""
		if m.Credential.Secret != nil {
			secret = m.Credential.Secret.Name
		}
		if !kagentMatches(v.query, m.Ref.Name, m.Ref.Namespace, m.Model, m.Provider, secret) {
			continue
		}
		total++
		if isProblem(m) {
			problems++
		}
		if !v.problems[kagentTabModels] || isProblem(m) {
			rows = append(rows, m)
		}
	}
	return problemsFirst(rows, isProblem), total, problems
}

// kagentCoverageGaps names each kind Radar could not read completely.
func kagentCoverageGaps(w kagentWorkspace) []string {
	resources := []struct{ key, resource string }{
		{"agents", "agents"}, {"agentTemplates", "agenttemplates"}, {"harnesses", "harnesses"}, {"models", "modelconfigs"},
		{"mcpServers", "remotemcpservers"}, {"egressPolicies", "egresspolicies"}, {"modelProviders", "modelproviderconfigs"}, {"sandboxTemplates", "sandboxtemplates"},
	}
	var out []string
	for _, r := range resources {
		cov, ok := w.Coverage[r.key]
		if !ok {
			continue
		}
		switch cov.State {
		case integration.KindCoverageFull, integration.KindCoverageNotInstalled:
			continue
		}
		gap := coverageGap(cov, r.resource, "")
		if cov.State == integration.KindCoverageDenied {
			grant := "list " + r.resource + "." + kagent.Group
			if len(cov.DeniedNamespaces) == 1 {
				grant += " in " + cov.DeniedNamespaces[0]
			}
			gap += " · needs " + grant
		}
		out = append(out, gap)
	}
	return out
}

// kagentSessionsUnavailable says why the sessions could not be read, in the
// server's own sentence (Agent Substrate not connected, no access, …).
func kagentSessionsUnavailable(err error) string {
	var ae *APIError
	if errors.As(err, &ae) && ae.Message != "" {
		return sentence(ae.Message)
	}
	return sentence(err.Error())
}

func kagentRevision(rev string) string {
	if rev == "" {
		return "No revision prepared"
	}
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
