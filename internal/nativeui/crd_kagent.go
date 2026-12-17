package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	aicontext "github.com/skyhook-io/radar/pkg/ai/context"
	"github.com/skyhook-io/radar/pkg/kagent"
	"github.com/skyhook-io/radar/pkg/substrate"
)

var kagentKinds = map[string]kindView{
	"api.kagent.dev/agents": {status: kagentKindStatus(kagent.KindAgent), cells: kagentKindCells(kagent.KindAgent, kagentAgentCells),
		sections: kagentAgentSections, ownConditions: true, live: kagentAgentLive},
	"api.kagent.dev/sandboxtemplates":     kagentPlainKind(kagent.KindSandboxTemplate, kagentTemplateCells),
	"api.kagent.dev/modelconfigs":         kagentPlainKind(kagent.KindModelConfig, kagentModelCells),
	"api.kagent.dev/modelproviderconfigs": kagentPlainKind(kagent.KindModelProviderConfig, kagentProviderCells),
	"api.kagent.dev/remotemcpservers":     kagentPlainKind(kagent.KindRemoteMCPServer, kagentServerCells),
	"api.kagent.dev/agenttemplates":       {sections: kagentPlainSections(kagent.KindAgentTemplate), ownConditions: true},
	"api.kagent.dev/harnesses":            {sections: kagentPlainSections(kagent.KindHarness), ownConditions: true},
	"api.kagent.dev/egresspolicies":       {sections: kagentPlainSections(kagent.KindEgressPolicy), ownConditions: true},
}

func kagentPlainKind(kind string, cells func(obj map[string]any, r *Row)) kindView {
	return kindView{status: kagentKindStatus(kind), cells: kagentKindCells(kind, cells), sections: kagentPlainSections(kind), ownConditions: true}
}

func kagentKindReading(kind string, obj map[string]any, now time.Time) kagent.Reading {
	u := bkUnstructured(obj)
	if u.GetKind() == "" {
		u.SetKind(kind) // items of a list can come without it
	}
	if u.GetAPIVersion() == "" {
		u.SetAPIVersion(kagent.Group + "/v1alpha3")
	}
	r, _ := kagent.Read(u, now)
	return r
}

func kagentKindStatus(kind string) func(map[string]any) (string, Tone) {
	return func(obj map[string]any) (string, Tone) {
		r := kagentKindReading(kind, obj, time.Now())
		return r.Text, kagentTone(r.Tone)
	}
}

func kagentKindCells(kind string, rest func(obj map[string]any, r *Row)) func(map[string]any, *Row, time.Time) {
	return func(obj map[string]any, r *Row, now time.Time) {
		x := kagentKindReading(kind, obj, now)
		badge := badgeCell(x.Text, kagentTone(x.Tone))
		switch {
		case x.State == kagent.StateReady && x.Egress != nil:
			badge = badge.tipped(x.Egress.Summary)
		case x.Tone != kagent.ToneHealthy:
			badge = badge.tipped(x.Summary)
		}
		r.cells[colStatus] = badge
		rest(obj, r)
	}
}

// kagentShown is a copy of the object without the literal header and
// environment values and the URLs that can hold a credential.
func kagentShown(kind string, obj map[string]any) map[string]any {
	out := bkUnstructured(obj).Object
	aicontext.RedactKagentLiterals(out, kind)
	return out
}

func kagentPlainSections(kind string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		shown := kagentShown(kind, obj)
		return append(genericSections(shown), kagentConditions(shown)...)
	}
}

func kagentConditions(shown map[string]any) []Section {
	return bkConditions(list(shown, "status", "conditions"), func(map[string]any) (Tone, bool) { return ToneNeutral, false })
}

// --- Lists ---

func kagentAgentCells(obj map[string]any, r *Row) {
	inline := bkMap(obj, "spec", "template", "inline")
	ref := str(obj, "spec", "template", "ref", "name")
	model := ""
	if m := kagentRefOf(bkMap(inline, "modelConfig"), kagent.KindModelConfig, ""); m != nil {
		model = m.Name
	} else if ref != "" {
		model = "From template"
	}
	revision := str(obj, "status", "latestSuccessfulRevision")
	r.cells["kagentTemplate"] = plainCell(firstNonEmpty(ref, cond(inline != nil, "Inline", "")))
	r.cells["kagentHarness"] = plainCell(str(obj, "spec", "harnessRef", "name"))
	r.cells["kagentModel"] = plainCell(model)
	r.cells["kagentRevision"] = plainCell(kagent.ShortRevision(revision)).inMono().tipped(revision)
}

func kagentTemplateCells(obj map[string]any, r *Row) {
	r.cells["kagentWorkerPool"] = plainCell(kagent.RedactURLsInText(str(obj, "spec", "substrate", "workerPoolRef", "name")))
}

func kagentModelCells(obj map[string]any, r *Row) {
	r.cells["kagentProvider"] = plainCell(kagent.RedactURLsInText(str(obj, "spec", "provider")))
	r.cells["kagentModel"] = plainCell(kagent.RedactURLsInText(str(obj, "spec", "model")))
}

func kagentProviderCells(obj map[string]any, r *Row) {
	r.cells["kagentProvider"] = plainCell(kagent.RedactURLsInText(str(obj, "spec", "type")))
	r.cells["kagentEndpoint"] = plainCell(kagent.StripURLCredentials(str(obj, "spec", "endpoint")))
}

func kagentServerCells(obj map[string]any, r *Row) {
	tools := len(kagent.DiscoveredTools(bkUnstructured(obj)))
	r.cells["kagentURL"] = plainCell(kagent.StripURLCredentials(str(obj, "spec", "url")))
	r.cells["kagentDiscoveredTools"] = bkCount(tools)
	if tools == 0 && kagentKindReading(kagent.KindRemoteMCPServer, obj, time.Now()).State == kagent.StateReady {
		r.cells["kagentDiscoveredTools"] = numCell(0)
	}
}

// --- The Agent ---

func kagentAgentSections(obj map[string]any, now time.Time) []Section {
	x, shown := kagentKindReading(kagent.KindAgent, obj, now), kagentShown(kagent.KindAgent, obj)
	out := kagentBanners(x)

	s := factSection("Agent", toned("Status", x.Text, kagentTone(x.Tone)))
	if x.State == kagent.StateReady {
		s.Fields = append(s.Fields, kv("Reading", x.Summary))
	}
	desired, latest := str(shown, "status", "desiredRevision"), str(shown, "status", "latestSuccessfulRevision")
	starts, change := "No prepared revision yet, so no session can start", "Not compiled yet"
	if latest != "" {
		starts = "revision " + kagent.ShortRevision(latest)
	}
	if desired != "" {
		change = "revision " + kagent.ShortRevision(desired) + cond(desired == latest, " (the same)", "")
	}
	image := str(shown, "status", "workloadImage")
	s.Fields = append(s.Fields, kv("New sessions start on", starts), kv("Latest change", change), Field{Label: "Workload image", Value: firstNonEmpty(image, "Not reported"), Mono: image != ""})
	const warnings = 10
	told := texts(shown, "status", "warnings")
	for i, w := range told[:min(warnings, len(told))] {
		s.Fields = append(s.Fields, kv(cond(i == 0, "Warnings", ""), kagent.RedactURLsInText(w)))
	}
	if len(told) > warnings {
		s.Fields = append(s.Fields, kv("", fmt.Sprintf("+%d more", len(told)-warnings)))
	}
	s.Fields = append(s.Fields, kv("Conversation outcomes", "Not visible to Radar"))
	s.Lines = []string{"Existing sessions keep the revision they started on. Ready means kagent can start sessions; a Ready agent’s conversations can still fail, for example on model errors."}
	return append(append(out, s), kagentConditions(shown)...)
}

func kagentBanners(x kagent.Reading) []Section {
	var out []Section
	if x.State != kagent.StateReady {
		title := x.Text
		switch x.State {
		case kagent.StateBlocked:
			title = "Latest change blocked"
		case kagent.StatePreparing:
			title = cond(x.Tone == kagent.ToneAlert, "Still preparing", "Preparing")
		case kagent.StateStale:
			title = "Status not yet updated for the latest change"
		case kagent.StateNotReported:
			title = "kagent hasn’t reported status yet"
		}
		message := cond(x.State == kagent.StateStale, x.Message, x.Summary)
		if message = strings.TrimPrefix(message, title+": "); message == title {
			message = ""
		}
		issue := x.State == kagent.StateBlocked || x.State == kagent.StateFailed || x.State == kagent.StateNotReady ||
			x.State == kagent.StatePreparing && x.Reason == "ActorTemplateRetrying"
		banner := cond(issue, issueAlert, func(t Tone, title, text string) Section { return alertSection(t, title, text) })
		out = append(out, banner(kagentTone(x.Tone), title, message))
	}
	if x.Egress != nil {
		out = append(out, issueAlert(ToneDegraded, "Egress not applied",
			firstNonEmpty(x.Egress.Message, x.Egress.Reason)+". The runtime runs without these grants; kagent reports this apart from readiness."))
	}
	return out
}

// kagentRefOf is a reference to a model or an MCP server, of kagent's own
// kind in the owner's namespace unless it says otherwise. Earlier releases
// wrote apiGroup for group.
func kagentRefOf(ref map[string]any, kind, namespace string) *Ref {
	name := str(ref, "name")
	if name == "" {
		return nil
	}
	return &Ref{Kind: firstNonEmpty(str(ref, "kind"), kind), Group: firstNonEmpty(str(ref, "group"), str(ref, "apiGroup"), kagent.Group),
		Namespace: firstNonEmpty(str(ref, "namespace"), namespace), Name: name}
}

type kagentLive struct {
	bkReads
	sessions   loaded[kagentAgentSessions]
	sessionsAt time.Time
	uid        string
}

type kagentAgentSessions struct {
	substrate.KagentAgentSessions
	Coverage struct {
		Actors    substrateapi.Coverage `json:"actors"`
		Templates substrateapi.Coverage `json:"templates"`
	} `json:"coverage"`
}

// kagentNote is why a referenced object's own words are missing.
func kagentNote(l *loaded[ResourceRead], kind string) string {
	switch code := statusCode(l.err); {
	case code == http.StatusForbidden:
		return "You can’t read this " + kind
	case code == http.StatusNotFound:
		return kind + " not found"
	case l.ok:
		return ""
	case l.err != nil:
		return "Couldn’t read the " + kind + ": " + l.err.Error()
	}
	return "Reading the " + kind + "…"
}

// kagentTable is a list of references with how each one stands.
type kagentTable struct{ Grid }

func (t *kagentTable) add(label, text string, ref *Ref, state string, tone Tone, badge bool) {
	i := len(t.Rows)
	if t.Links == nil {
		t.Links, t.Badges = map[[2]int]Ref{}, map[[2]int]Tone{}
	}
	t.Rows = append(t.Rows, []string{label, text, state})
	if ref != nil {
		t.Links[[2]int{i, 1}] = *ref
	}
	if badge {
		t.Badges[[2]int{i, 2}] = tone
	}
}

// ref adds a reference to an object; own is whether it names the kind kagent
// means, the only one Radar reads.
func (t *kagentTable) ref(a *App, st *kagentLive, label, kind, plural string, r *Ref, budget *int) *loaded[ResourceRead] {
	text := r.Namespace + "/" + r.Name
	if r.Group != kagent.Group || r.Kind != kind {
		t.add(label, fmt.Sprintf("%s (%s, %s)", text, r.Kind, r.Group), nil, "", ToneNeutral, false)
		return nil
	}
	if *budget <= 0 {
		t.add(label, text, r, kind+" not read", ToneNeutral, false)
		return nil
	}
	*budget--
	l := st.get(a, plural, kagent.Group, r.Namespace, r.Name)
	note := kagentNote(l, kind)
	switch {
	case statusCode(l.err) == http.StatusNotFound:
		t.add(label, text, nil, "not found", ToneNeutral, false)
		return nil
	case note != "":
		t.add(label, text, r, note, ToneNeutral, false)
		return nil
	}
	x := kagentKindReading(kind, l.data.Resource, time.Now())
	t.add(label, text, r, x.Text, kagentTone(x.Tone), true)
	return l
}

const kagentListed = 8

func kagentAgentLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	st, ok := d.live.(*kagentLive)
	if uid := str(d.read.Resource, "metadata", "uid"); !ok || st.uid != uid {
		st = &kagentLive{uid: uid}
		d.live = st
	}
	st.version = bkVersion(d)
	agent := kagentShown(kagent.KindAgent, d.read.Resource)
	ns := d.namespace

	var dep kagentTable
	dep.Columns = []string{"Dependency", "Object", "State"}
	inline, name := bkMap(agent, "spec", "template", "inline"), str(agent, "spec", "template", "ref", "name")
	tmpl, unread := inline, ""
	switch {
	case inline != nil:
		dep.add("Template", "Inline", nil, "", ToneNeutral, false)
	case name == "":
		dep.add("Template", "None declared", nil, "", ToneNeutral, false)
	default:
		l := st.get(a, "agenttemplates", kagent.Group, ns, name)
		unread = kagentNote(l, kagent.KindAgentTemplate)
		dep.add("Template", name, &Ref{Kind: kagent.KindAgentTemplate, Group: kagent.Group, Namespace: ns, Name: name}, unread, ToneNeutral, false)
		if unread == "" {
			tmpl = bkMap(kagentShown(kagent.KindAgentTemplate, l.data.Resource), "spec")
		}
	}
	models := kagentListed
	model := func(label string, ref map[string]any, owner, without string) {
		if r := kagentRefOf(ref, kagent.KindModelConfig, owner); r != nil {
			dep.ref(a, st, label, kagent.KindModelConfig, "modelconfigs", r, &models)
		} else if without != "" {
			dep.add(label, without, nil, "", ToneNeutral, false)
		}
	}
	model("Model", bkMap(tmpl, "modelConfig"), ns, cond(unread != "", "From the AgentTemplate, not read", "None declared"))

	if name := str(agent, "spec", "harnessRef", "name"); name == "" {
		dep.add("Harness", "None declared", nil, "", ToneNeutral, false)
	} else {
		l := st.get(a, "harnesses", kagent.Group, ns, name)
		note := kagentNote(l, kagent.KindHarness)
		var spec map[string]any
		if note == "" {
			spec = bkMap(kagentShown(kagent.KindHarness, l.data.Resource), "spec")
			for _, kind := range []string{"kagent", "codex", "claude", "byo"} {
				if bkMap(spec, kind) != nil {
					note = kind
					break
				}
			}
		}
		dep.add("Harness", name, &Ref{Kind: kagent.KindHarness, Group: kagent.Group, Namespace: ns, Name: name}, note, ToneNeutral, false)
		if spec != nil {
			if pool := str(spec, "substrate", "workerPoolRef", "name"); pool != "" {
				dep.add("Worker pool", pool, &Ref{Kind: kagent.KindWorkerPool, Group: "ate.dev", Namespace: ns, Name: pool}, "", ToneNeutral, false)
			} else {
				dep.add("Worker pool", "None declared", nil, "", ToneNeutral, false)
			}
			if image := str(spec, "workload", "image"); image != "" {
				dep.add("Harness image", image, nil, "", ToneNeutral, false)
			}
			model("Summarizer model", bkMap(spec, "kagent", "compaction", "summarizer", "modelConfigRef"), ns, "")
			model("Memory model", bkMap(spec, "kagent", "memory", "modelConfigRef"), ns, "")
		}
	}
	policies := list(agent, "spec", "egressPolicyRefs")
	for i, ref := range policies[:min(kagentListed, len(policies))] {
		name := str(ref, "name")
		dep.add(cond(i == 0, "Egress policies", ""), name, &Ref{Kind: kagent.KindEgressPolicy, Group: kagent.Group, Namespace: ns, Name: name}, "", ToneNeutral, false)
	}
	if len(policies) > kagentListed {
		dep.add("", fmt.Sprintf("+%d more", len(policies)-kagentListed), nil, "", ToneNeutral, false)
	}

	tools, failed := kagentTools(a, st, tmpl, ns)
	if len(failed) > 0 {
		ready := kagentKindReading(kagent.KindAgent, d.read.Resource, time.Now()).State == kagent.StateReady
		a.overviewSection(c.Key("discovery"), d, kagentDiscovery(failed, ready, time.Now()))
	}
	a.overviewSection(c.Key("dependencies"), d, Section{Title: "Dependencies", Grid: &dep.Grid,
		Note: "Declared by the current spec. A dependency kagent can’t resolve is named in the status above; these rows don’t check that each object exists."})
	a.overviewSection(c.Key("tools"), d, tools)
	kagentAgentSessionsLive(a, c.Key("sessions"), d, st)
}

type kagentFailedServer struct{ name, since string }

// kagentTools are the MCP servers, subagents and skills a template declares,
// and the servers whose discovery failed, which kagent leaves out of an Agent
// it still calls Ready.
func kagentTools(a *App, st *kagentLive, tmpl map[string]any, ns string) (Section, []kagentFailedServer) {
	s := Section{Title: "Tools"}
	var servers kagentTable
	servers.Columns = []string{"MCP server", "Object", "State", "Tools"}
	var failed []kagentFailedServer
	var subagents []Field
	budget, shown, total, others := kagentListed, 0, 0, 0
	for _, t := range list(tmpl, "tools") {
		if sub := bkMap(t, "subAgent"); sub != nil {
			if others++; others <= kagentListed {
				f := kv("Subagent "+str(sub, "name"), "No template named")
				if name := str(sub, "templateRef", "name"); name != "" {
					f = refFact(f.Label, kagent.KindAgentTemplate, kagent.Group, ns, name)
				}
				subagents = append(subagents, f)
			}
			continue
		}
		ref := kagentRefOf(bkMap(t, "mcp", "server"), kagent.KindRemoteMCPServer, ns)
		if ref == nil {
			continue
		}
		if total++; shown >= kagentListed {
			continue
		}
		shown++
		picked := texts(t, "mcp", "tools")
		l := servers.ref(a, st, fmt.Sprint(total), kagent.KindRemoteMCPServer, "remotemcpservers", ref, &budget)
		what := "every tool"
		if len(picked) > 0 {
			what = kagentFirst(picked)
		}
		if dig(t, "mcp", "requireApproval") == true {
			what += " · approval required"
		}
		at := len(servers.Rows) - 1
		servers.Rows[at] = append(servers.Rows[at], what)
		if l == nil {
			continue
		}
		x := kagentKindReading(kagent.KindRemoteMCPServer, l.data.Resource, time.Now())
		if x.State == kagent.StateFailed || x.State == kagent.StateNotReady {
			f := kagentFailedServer{ref.Namespace + "/" + ref.Name, str(conditionOf(l.data.Resource, "Accepted"), "lastTransitionTime")}
			if !slices.ContainsFunc(failed, func(x kagentFailedServer) bool { return x.name == f.name }) {
				failed = append(failed, f)
			}
		}
		offered := kagent.DiscoveredTools(bkUnstructured(l.data.Resource))
		missing := slices.DeleteFunc(slices.Clone(picked), func(p string) bool { return slices.Contains(offered, p) })
		if x.State == kagent.StateReady && len(missing) > 0 {
			s.Lines = append(s.Lines, fmt.Sprintf("%s/%s: Not among the tools kagent's controller discovered: %s. kagent omits a selected tool the server doesn't offer.", ref.Namespace, ref.Name, kagentFirst(missing)))
		}
	}
	if len(servers.Rows) > 0 {
		s.Grid = &servers.Grid
	}
	if total > shown {
		s.Lines = append(s.Lines, fmt.Sprintf("+%d more MCP servers", total-shown))
	}
	if others > kagentListed {
		subagents = append(subagents, kv("Subagents", fmt.Sprintf("+%d more", others-kagentListed)))
	}
	var skills []string
	for _, k := range list(tmpl, "skills") {
		if name := str(k, "name"); name != "" {
			skills = append(skills, name)
		}
	}
	if len(skills) > kagentListed {
		skills = append(skills[:kagentListed:kagentListed], fmt.Sprintf("+%d more", len(skills)-kagentListed))
	}
	s.Fields = append(subagents, nonEmpty(kv("Skills", strings.Join(skills, ", ")))...)
	if s.Grid == nil && len(s.Fields) == 0 {
		return Section{}, nil
	}
	s.Note = "Declared by the current spec. Which tools an MCP server offers is on the server’s own page, from kagent’s discovery."
	return s, failed
}

func kagentFirst(names []string) string {
	if len(names) <= 3 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s +%d more", strings.Join(names[:3], ", "), len(names)-3)
}

func kagentDiscovery(failed []kagentFailedServer, ready bool, now time.Time) Section {
	title, since, names := "", "", ""
	if len(failed) == 1 {
		title = "kagent's controller could not discover MCP server " + failed[0].name + "'s tools"
		if failed[0].since != "" {
			since = "Failing since " + agoText(failed[0].since, now) + ". "
		}
	} else {
		title = fmt.Sprintf("kagent's controller could not discover tools on %d MCP servers", len(failed))
		var all []string
		for _, f := range failed {
			all = append(all, f.name)
		}
		names = " " + kagentFirst(all) + "."
	}
	return alertSection(ToneDegraded, title, since+"The agent's runtime discovers tools again on each invocation and omits a server's tools when that fails, so while discovery fails it may run without them"+
		cond(ready, ", even though the agent reads Ready", "")+"."+names)
}

// --- Sessions ---

func kagentAgentSessionsLive(a *App, c *ui.Context, d *detailState, st *kagentLive) {
	if !st.sessions.loading && time.Since(st.sessionsAt) > bkReadEvery {
		st.sessionsAt = time.Now()
		path := "/substrate" + objectPath("/kagent/agents", d.namespace, d.name) + "/sessions"
		load(a, &st.sessions, func(ctx context.Context) (out kagentAgentSessions, err error) {
			err = a.client.do(ctx, http.MethodGet, path, nil, &out)
			return out, err
		})
	}
	l := &st.sessions
	switch {
	case l.err != nil && (!l.ok || statusCode(l.err) == http.StatusForbidden):
		a.overviewSection(c, d, Section{Title: "Sessions", Note: kagentSessionsFailure(l.err, d.namespace, d.name)})
	case !l.ok:
		a.overviewSection(c, d, Section{Title: "Sessions", Note: "Reading this Agent’s sessions from Substrate…"})
	default:
		s := kagentSessionsSection(l.data, d.namespace, d.name, time.Now())
		if l.err != nil {
			s.Lines = append(s.Lines, "Could not refresh: "+sentence(l.err.Error()))
		}
		a.overviewSection(c, d, s)
	}
}

func kagentSessionsFailure(err error, ns, name string) string {
	code := ""
	if ae, ok := err.(*APIError); ok {
		code = ae.Code
	}
	switch code {
	case "sharedRadar", "apiDisabled", "mintDenied", "userTokenRequired", "notConfigured", "targetChanged", "notInstalled", "unreachable", "unauthenticated":
		return "Radar doesn’t read Substrate’s API here, so it can’t count this Agent’s sessions. " + kagentSessionsUnavailable(err)
	case "outside_namespace_pin":
		return kagentSessionsUnavailable(err)
	case "incomplete":
		return "Radar hasn’t read kagent’s Agents in namespace " + ns + " yet. Try again shortly."
	case "notFound":
		return "Radar doesn’t find Agent " + ns + "/" + name + " among kagent’s Agents."
	}
	if statusCode(err) == http.StatusForbidden {
		return "You can’t list kagent Agents in namespace " + ns + ", so Radar can’t say which actors are this Agent’s sessions."
	}
	return "Radar couldn’t read this Agent’s sessions: " + kagentSessionsUnavailable(err)
}

func kagentSessionsSection(x kagentAgentSessions, ns, name string, now time.Time) Section {
	lower := !x.Complete
	count := func(n int) string { return cond(lower, "at least ", "") + groupedInt(n) }
	total, current, ambiguous := x.Sessions.Total, 0, false
	for _, r := range x.Revisions {
		current += cond(r.NewSessions, r.Sessions, 0)
		ambiguous = ambiguous || r.Ambiguous
	}
	head := count(total) + cond(total == 1 && !lower, " session", " sessions")
	if total > 0 {
		head += fmt.Sprintf(" · %s on the new-sessions revision, %s on other revisions", count(current), count(total-current))
	}
	if n := x.NeedAttention; n > 0 {
		head += " · " + count(n) + cond(n == 1, " needs attention", " need attention")
	}
	s := Section{Title: "Sessions", Lines: []string{head}}
	if lower {
		note := "Lower bounds apply."
		actors := x.Coverage.Actors
		if actors.State != "full" && !slices.Contains(actors.ReadAtespaces, ns) || actors.Code == "capExceeded" {
			note += " Radar did not read every actor in atespace " + ns + cond(actors.Code == "capExceeded", ", which holds more than its read limit", "") + "."
		}
		if x.HintedEarlierRevisions > 0 && x.Coverage.Templates.State != "full" {
			note += " Some templates were unread, so more sessions may belong to this Agent."
		}
		s.Lines = append(s.Lines, note)
	}
	if by := substrateStateCounts(&x.Sessions); by != "" {
		s.Fields = []Field{kv("By state", by)}
	}
	if len(x.Attention) > 0 {
		g := &Grid{Columns: []string{"Session", "State", "Reading", "Changed"}, ToneCol: 1}
		for _, row := range x.Attention {
			id := row.Name
			if row.Kagent != nil {
				id = row.Kagent.SessionID
				if hex := strings.ReplaceAll(id, "-", ""); len(hex) > 8 {
					id = "…" + hex[len(hex)-8:]
				}
			}
			changed := ""
			if !row.UpdateTime.IsZero() {
				changed = agoText(row.UpdateTime.Format(time.RFC3339), now)
			}
			reading := row.Reason
			if row.State == substrate.StateCrashed && row.Cause == substrate.CauseMemoryLimit {
				reading = "Memory-limit kill"
			}
			g.Rows = append(g.Rows, []string{id, row.State, reading, changed})
			g.Tones = append(g.Tones, substrateStateTone(row.State))
		}
		s.Grid = g
	}
	if ambiguous {
		s.Lines = append(s.Lines, "Another Agent’s revision makes a template with the same name, so Radar counts the sessions on it for neither Agent.")
	}
	if n := x.HintedEarlierRevisions; n > 0 {
		s.Lines = append(s.Lines, fmt.Sprintf("%s more %s on templates named for %s/%s that Radar can’t prove are its: a deleted Agent with the same name leaves the same names%s. Radar doesn’t count %s.",
			count(n), cond(n == 1, "session runs", "sessions run"), ns, name, cond(x.HintShared, ", and another Agent’s name fits some of them too", ""), cond(n == 1, "it", "them")))
	}
	return s
}
