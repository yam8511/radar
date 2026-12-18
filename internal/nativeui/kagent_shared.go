package nativeui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/auth"
	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/kagent"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// What the kagent screens and the kagent objects' pages share: the reads,
// the words and the findings' callouts
// (web/src/components/kagent/shared.tsx, KagentOverview.tsx).

const (
	kaWorkspaceInterval = 30 * time.Second
	kaRuntimeInterval   = 15 * time.Second
	kaSummaryPage       = 1000
)

// --- Opening

// kaOpen opens an Agent's, MCP server's or model's own page, and the ordinary
// drawer for anything else.
func (a *App) kaOpen(ref kagent.ObjectRef) {
	if _, ok := kaKindTab[ref.Kind]; ok && ref.Group == kagent.Group {
		a.pgScreenOpenPage(ref.Kind, ref.Group, ref.Namespace, ref.Name, tabOverview)
		return
	}
	a.openRef(ref.Kind, ref.Group, ref.Namespace, ref.Name)
}

// kaKindTab is the screen that lists each of the three main kinds.
var kaKindTab = map[string]string{
	kagent.KindAgent: kagentTabAgents, kagent.KindRemoteMCPServer: kagentTabServers, kagent.KindModelConfig: kagentTabModels,
}

func kaTabOf(it KindItem) (string, bool) {
	tab, ok := kaKindTab[it.Kind]
	return tab, ok && it.Group == kagent.Group
}

// --- Reading

// kaSessionRow is one Agent's sessions as Substrate's snapshot has them.
type kaSessionRow struct {
	substrate.KagentAgentSessions
	Crashed               int                       `json:"crashed"`
	OnNewSessionsRevision int                       `json:"onNewSessionsRevision"`
	OnOtherRevisions      int                       `json:"onOtherRevisions"`
	Placement             substrate.KagentPlacement `json:"placement"`
}

// kaSummary is GET /api/substrate/kagent/summary, every page of it.
type kaSummary struct {
	APITier    substrateapi.APITier          `json:"apiTier"`
	Coverage   substrateapi.SnapshotCoverage `json:"coverage"`
	Rows       []kaSessionRow                `json:"rows"`
	Total      int                           `json:"total"`
	LowerBound bool                          `json:"lowerBound"`
	Offset     int                           `json:"offset"`

	// cut: a later page failed, so the rows are not every Agent.
	cut bool
}

// kaRuntime is what Substrate says of the Agents in some namespaces: the
// connection, then, once it is up, the summary.
type kaRuntime struct {
	scope   string
	due     map[string]time.Time
	status  loaded[subStatus]
	summary loaded[kaSummary]
	at      time.Time // the summary's last good answer
}

func (c *Client) kaSummary(ctx context.Context, namespaces []string) (kaSummary, error) {
	var all kaSummary
	for {
		q := url.Values{"namespaces": {strings.Join(namespaces, ",")}, "offset": {strconv.Itoa(len(all.Rows))}, "limit": {strconv.Itoa(kaSummaryPage)}}
		var page kaSummary
		if err := c.do(ctx, http.MethodGet, "/substrate/kagent/summary", q, &page); err != nil {
			if len(all.Rows) == 0 {
				return kaSummary{}, err
			}
			all.cut = true
			return all, nil
		}
		if len(all.Rows) == 0 {
			all = page
		} else {
			all.Rows = append(all.Rows, page.Rows...)
			all.LowerBound = all.LowerBound || page.LowerBound
			all.Total = page.Total
		}
		if len(page.Rows) == 0 || len(all.Rows) >= page.Total {
			return all, nil
		}
	}
}

// kaPollWorkspace keeps the workspace of the selected namespaces read. Like
// every poll, it runs only as often as the screen is drawn, so the caller asks
// for the next frame with c.After(homeStep).
func (a *App) kaPollWorkspace() {
	v := a.kaRescope()
	ns := a.selectedNamespaces()
	pollRead(a, v.due, "workspace", &v.ws, kaWorkspaceInterval, func(ctx context.Context) (kagentWorkspace, error) {
		return a.client.KagentWorkspace(ctx, ns)
	}, func() {
		if v.ws.err == nil {
			v.wsAt = time.Now()
		}
		kaRetrySoon(a, v.ws.err, v.due, "workspace")
	})
}

// kaPollPage keeps read what an object's page needs whatever the namespace
// filter is: the workspace over every namespace, and the sessions in the
// object's own.
func (a *App) kaPollPage(namespace string) (*loaded[kagentWorkspace], *kaRuntime) {
	v := a.kaRescope()
	if a.switching() || !a.kagentInstalled() {
		return &v.all, &v.pageRuntime
	}
	all := &v.all
	if len(a.selectedNamespaces()) == 0 {
		all = &v.ws
		a.kaPollWorkspace()
	} else {
		pollRead(a, v.due, "all", all, kaWorkspaceInterval, func(ctx context.Context) (kagentWorkspace, error) {
			return a.client.KagentWorkspace(ctx, nil)
		}, func() { kaRetrySoon(a, all.err, v.due, "all") })
	}
	a.kaPollRuntime(&v.pageRuntime, []string{namespace})
	return all, &v.pageRuntime
}

// kaRetrySoon asks again shortly while Radar still discovers kagent's kinds.
func kaRetrySoon(a *App, err error, due map[string]time.Time, name string) {
	if sbScreenStillLoading(err) {
		const wait = 2 * time.Second
		due[name] = time.Now().Add(wait)
		time.AfterFunc(wait, func() { a.post(func() {}) })
	}
}

func (a *App) kaPollRuntime(r *kaRuntime, namespaces []string) {
	// The summary depends on the connection, which Settings can change.
	if scope := a.context + "|" + strings.Join(namespaces, ","); r.scope != scope || r.due == nil {
		*r = kaRuntime{scope: scope, due: map[string]time.Time{}, status: loaded[subStatus]{gen: r.status.gen + 1}, summary: loaded[kaSummary]{gen: r.summary.gen + 1}}
	}
	pollRead(a, r.due, "status", &r.status, kaRuntimeInterval, a.client.subStatus, nil)
	if !r.status.ok || !subConnected(r.status.data.APITier) {
		return
	}
	pollRead(a, r.due, "summary", &r.summary, kaRuntimeInterval, func(ctx context.Context) (kaSummary, error) {
		return a.client.kaSummary(ctx, namespaces)
	}, func() {
		if r.summary.err == nil {
			r.at = time.Now()
		}
	})
}

// kaRescope drops what another cluster or namespace filter answered.
func (a *App) kaRescope() *kagentView {
	v := a.kagent
	if scope := a.homeScope(); v.scope != scope || v.due == nil {
		gen, all := v.ws.gen+1, v.all.gen+1
		v.scope, v.due = scope, map[string]time.Time{}
		v.ws, v.all = loaded[kagentWorkspace]{gen: gen}, loaded[kagentWorkspace]{gen: all}
	}
	return v
}

func (r *kaRuntime) read() bool {
	return r.summary.ok && (!r.status.ok || subConnected(r.status.data.APITier))
}

func (r *kaRuntime) rows() []kaSessionRow {
	if !r.read() {
		return nil
	}
	return r.summary.data.Rows
}

// row is one Agent's sessions, nil where no summary names it.
func (r *kaRuntime) row(ref kagent.ObjectRef) *kaSessionRow {
	rows := r.rows()
	for i := range rows {
		if rows[i].Agent.Namespace == ref.Namespace && rows[i].Agent.Name == ref.Name {
			return &rows[i]
		}
	}
	return nil
}

// tier is the connection the rows were read through, nil while nothing says.
func (r *kaRuntime) tier() *substrateapi.APITier {
	switch {
	case r.read():
		return &r.summary.data.APITier
	case r.status.ok:
		return &r.status.data.APITier
	}
	return nil
}

// complete says every page was read.
func (r *kaRuntime) complete() bool { return r.read() && !r.summary.data.cut }

func (r *kaRuntime) lowerBound() bool { return !r.complete() || r.summary.data.LowerBound }

// unavailable is why there are no rows.
func (r *kaRuntime) unavailable(namespaces []string) string {
	if t := r.tier(); t != nil && !subConnected(*t) {
		x := subTierReading(*t)
		return x.Title + cond(x.Detail != "", ": "+x.Detail, "")
	}
	if err := cmp.Or(r.summary.err, r.status.err); err != nil {
		return kaSessionsFailure(err, orDefault(strings.Join(namespaces, ", "), "this scope"), "")
	}
	return "Reading sessions from Substrate…"
}

// kaSessionsFailure is why an Agent's sessions could not be counted.
func kaSessionsFailure(err error, namespace, name string) string {
	code := errorCode(err)
	switch code {
	case substrateapi.CodeSharedRadar, substrateapi.CodeAPIDisabled, substrateapi.CodeMintDenied, substrateapi.CodeUserTokenRequired, substrateapi.CodeNotConfigured,
		substrateapi.CodeTargetChanged, substrateapi.CodeNotInstalled, substrateapi.CodeUnreachable, substrateapi.CodeUnauthenticated:
		state := "failed"
		switch code {
		case substrateapi.CodeNotConfigured, substrateapi.CodeTargetChanged:
			state = "notConfigured"
		case substrateapi.CodeSharedRadar, substrateapi.CodeAPIDisabled:
			state = "disabled"
		}
		r := subTierReading(substrateapi.APITier{State: state, Code: code, Reason: err.Error()})
		return "Radar doesn’t read Substrate’s API here, so it can’t count this Agent’s sessions. " + r.Title + cond(r.Detail != "", ": "+r.Detail, ".")
	case "outside_namespace_pin":
		return err.Error()
	}
	var ae *APIError
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusForbidden:
		return "You can’t list kagent Agents in namespace " + namespace + ", so Radar can’t say which actors are this Agent’s sessions."
	case code == "incomplete":
		return "Radar hasn’t read kagent’s Agents in namespace " + namespace + " yet. Try again shortly."
	case code == substrateapi.CodeNotFound:
		return "Radar doesn’t find Agent " + namespace + "/" + name + " among kagent’s Agents."
	}
	return "Radar couldn’t read this Agent’s sessions: " + err.Error() + "."
}

// --- Words

func kaLevel(t kagent.Tone) health.Level { return health.Level(t) }

func kaRevisionText(rev string) string {
	return orDefault(kagent.ShortRevision(rev), "No revision prepared")
}

// kaMCPStatus is what controller discovery says of a server, which is not what
// a running session can reach. failing is the workspace's own answer, nil
// where the server is not in it.
func kaMCPStatus(r kagent.ReadingView, failing *bool) string {
	failed := r.State == kagent.StateFailed || r.State == kagent.StateNotReady
	if failing != nil {
		failed = *failing
	}
	return kagentMCPStatus(r, failed)
}

// kaMCPReading is the same from the object's own status, which still says how
// the last discovery went when it has not seen the latest change.
func kaMCPReading(r kagent.Reading) string {
	last := r
	if r.Previous != nil {
		last = *r.Previous
	}
	failed := last.State == kagent.StateFailed || last.State == kagent.StateNotReady
	return kagentMCPStatus(r.View(), failed)
}

func kaCount(n kagent.Count) string { return cond(n.LowerBound, "≥", "") + groupedInt(n.N) }

// --- Drawing

// kaReading is a reading with its dot, and where it comes from on hover.
func kaReading(c *ui.Context, p *palette, r kagent.ReadingView, text string) {
	level := kaLevel(r.Tone)
	tip := "kagent" + cond(r.Condition != "", " · "+r.Condition, "") + cond(r.Summary != "", " · "+r.Summary, "")
	ui.Row(c).Gap(6).AlignItems(ui.Start).MinWidth(0).MaxWidthPercent(100).Children(func() {
		subDot(c, p, level).MarginTop(6)
		pgScreenText(c, orDefault(text, r.Text), subTone(p, level)).Shrink(1).Tooltip(tip)
	})
}

// kaName is an object's name as a link to it.
func (a *App) kaName(c *ui.Context, p *palette, ref kagent.ObjectRef) {
	l := ui.Text(c, ref.Name).Font(fontMono).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(ref.Name).
		SingleLine().MinWidth(0).MaxWidthPercent(100).Tooltip(ref.Name)
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	if l.Clicked() {
		a.kaOpen(ref)
	}
}

// kaSessionValue is an Agent's session and crash counts, or why there are
// none.
func kaSessionValue(c *ui.Context, p *palette, row *kaSessionRow, r *kaRuntime, namespaces []string) {
	if row == nil {
		smallLines(c, cond(r.complete(), "No summary for this Agent in what Radar could read.", r.unavailable(namespaces)), p.Text3)
		return
	}
	n := kagent.Count{N: row.Sessions.Total, LowerBound: !row.Complete}
	pgScreenText(c, kaCount(n)+" "+pluralWord(n, "session", "sessions"), p.Text)
	pgScreenSub(c, p, kaCount(kagent.Count{N: row.Crashed, LowerBound: !row.Complete})+" crashed")
}

// kaRuntimeRead says when Substrate was read, and that the last read failed.
func kaRuntimeRead(c *ui.Context, p *palette, r *kaRuntime) {
	t := r.tier()
	if t == nil || t.ReadAt.IsZero() {
		return
	}
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		tip := t.ReadAt.UTC().Format(http.TimeFormat) + " · Substrate API"
		if !t.ReadStartedAt.IsZero() {
			tip += " · Read from " + subLocalTime(t.ReadStartedAt) + " to " + subLocalTime(t.ReadAt)
		}
		smallLines(c, "Substrate snapshot · "+subRelativeTime(t.ReadAt, time.Now())+cond(t.Refreshing && t.LastError == nil, " · refreshing…", ""),
			cond(t.LastError != nil, p.Warning, p.Text3)).Tooltip(tip)
		if t.LastError != nil {
			smallLines(c.Key("failed"), "Last Substrate read failed: "+t.LastError.Message+". Showing the previous snapshot.", p.Text3)
		}
	})
}

// kaGrant is a missing permission, its verb and resource as code.
func kaGrant(c *ui.Context, p *palette, lead string, g auth.Grant) {
	what, scope, _ := strings.Cut(grantText(&g), " in namespace ")
	if scope != "" {
		scope = " in namespace " + scope
	} else if w, ok := strings.CutSuffix(what, " cluster-wide"); ok {
		what, scope = w, " cluster-wide"
	}
	ui.RichText(c, ui.Span{Text: lead}, ui.Span{Text: what, Font: fontMono, Color: p.Text}, ui.Span{Text: scope}).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
}

var kaCoverageResources = []struct{ key, resource string }{
	{"agents", "agents"}, {"agentTemplates", "agenttemplates"}, {"harnesses", "harnesses"}, {"models", "modelconfigs"},
	{"mcpServers", "remotemcpservers"}, {"egressPolicies", "egresspolicies"}, {"modelProviders", "modelproviderconfigs"}, {"sandboxTemplates", "sandboxtemplates"},
}

// kaCoverageNotice names each kind Radar could not read completely.
func kaCoverageNotice(c *ui.Context, p *palette, coverage map[string]integration.KindCoverage) {
	var gaps []struct{ key, resource string }
	for _, r := range kaCoverageResources {
		if cov, ok := coverage[r.key]; ok && coverageIncomplete(cov.State) {
			gaps = append(gaps, r)
		}
	}
	if len(gaps) == 0 {
		return
	}
	pgScreenNotice(c, p, func() {
		ui.Text(c, "Radar could not read every kagent object. Counts are lower bounds in what Radar can read.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		for _, g := range gaps {
			cov := coverage[g.key]
			text := g.resource + ": " + coverageLabel(&cov)
			if cov.State != integration.KindCoverageDenied {
				ui.Text(c.Key(g.key), text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
				continue
			}
			grant := auth.Grant{Verb: "list", Resource: g.resource, Group: kagent.Group}
			if len(cov.DeniedNamespaces) == 1 {
				grant.Namespace = cov.DeniedNamespaces[0]
			}
			kaGrant(c.Key(g.key), p, text+". Needs ", grant)
		}
	})
}

// --- Findings

// kaFindings draws the finding groups as callouts: every one when object is
// nil, with those nobody uses folded apart, and otherwise only those that
// concern it. With an object and no finding it draws nothing.
func (a *App) kaFindings(c *ui.Context, _ *theme.Tokens, w *kagentWorkspace, object *kagent.ObjectRef) {
	p := a.pal()
	att := w.attention(object)
	if len(att.active)+len(att.unused) == 0 {
		if object == nil {
			pgScreenText(c, cond(w.Counts.Findings.LowerBound, "Nothing in what Radar can read needs attention.", "Nothing needs attention."), p.Text2)
		}
		return
	}
	d := kaFindingsData{byID: w.findingByID(), folded: w.foldedUnder(), readings: w.readings(), object: object}
	ui.Column(c).Gap(12).MinWidth(0).Shrink(0).Children(func() {
		for _, g := range att.active {
			a.kaGroup(c.Key(g.ID), p, g, d)
		}
		if len(att.unused) == 0 {
			return
		}
		subFold(c.Key("unused"), p, att.unusedLabel, cond(att.unusedBound, "no Agent consumers seen — may be staged", "no Agent uses — may be staged"), a.kagent.folds, func() {
			for _, g := range att.unused {
				a.kaGroup(c.Key(g.ID), p, g, d)
			}
		})
	})
}

type kaFindingsData struct {
	byID     map[string]kagent.ObjectFinding
	folded   map[string][]kagent.ObjectFinding
	readings map[string]kagent.ReadingView
	object   *kagent.ObjectRef
}

func (a *App) kaGroup(c *ui.Context, p *palette, g kagent.AttentionGroup, d kaFindingsData) {
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		if g.Secret != nil && (d.object == nil || d.object.Kind != kagent.KindModelConfig || len(g.Findings) > 1) {
			ui.RichText(c.Key("secret"), ui.Span{Text: cond(len(g.Findings) > 1, "Shared API key Secret: ", "API key Secret: "), Weight: 500},
				ui.Span{Text: g.Secret.NamespacedName(), Font: fontMono, Size: 12}).FontSize(14).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
		}
		for _, id := range g.Findings {
			if f, ok := d.byID[id]; ok {
				a.kaCallout(c.Key(id), p, f, g.Severity, d)
			}
		}
	})
}

// kaMessages is kagent's own words on a finding and on what folds under it,
// each once, and its first line short enough for the callout. whole is empty
// when the preview already says all of it.
func kaMessages(f kagent.ObjectFinding, folded []kagent.ObjectFinding, readings map[string]kagent.ReadingView) (preview, whole string) {
	var all []string
	add := func(m string) {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(all, m) {
			all = append(all, m)
		}
	}
	add(kagentRawMessage(f, readings))
	for _, x := range folded {
		add(readings[x.Subject.Key()].Message)
	}
	whole = strings.ReplaceAll(strings.Join(all, "\n"), "\r\n", "\n")
	first, rest, _ := strings.Cut(whole, "\n")
	preview = kaPreview(first)
	if preview == first && strings.TrimSpace(rest) == "" {
		whole = ""
	}
	return preview, whole
}

// kaPreview keeps the two ends of a long line: what failed, and why.
func kaPreview(line string) string {
	const limit, headLimit, sep = 160, 64, " … "
	r := []rune(line)
	if len(r) <= limit {
		return line
	}
	head, tail := r[:headLimit], string(r[len(r)-(limit-headLimit-len([]rune(sep))):])
	start := string(head)
	if i := strings.LastIndex(start, ": "); i >= 0 && len([]rune(start[:i])) >= 24 {
		start = start[:i]
	}
	if i := strings.Index(tail, ": "); i >= 0 && len([]rune(tail[:i])) < 20 {
		tail = tail[i+2:]
	}
	return strings.TrimRight(start, " ") + sep + strings.TrimLeft(tail, " ")
}

func (a *App) kaCallout(c *ui.Context, p *palette, f kagent.ObjectFinding, severity kagent.Severity, d kaFindingsData) {
	level := sandboxAlert
	if severity == kagent.SeverityCritical || f.Severity == kagent.SeverityCritical {
		level = health.LevelUnhealthy
	}
	ink := sandboxInk(p, level)
	folded := d.folded[f.ID]
	preview, whole := kaMessages(f, folded, d.readings)
	ui.Row(c).Gap(8).Padding(12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Shrink(0).Children(func() {
		ui.Icon(c, cond(level == health.LevelUnhealthy, lucide.CircleX(), lucide.TriangleAlert())).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, kagentFindingTitle(f)).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0)
			if d.object == nil || f.Subject != *d.object {
				ui.Row(c.Key("subject")).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
					small(c, f.Subject.Kind, p.Text3).Shrink(0)
					a.kaName(c, p, f.Subject)
				})
			}
			smallLines(c.Key("detail"), kagentFindingDetail(f), p.Text2).Selectable()
			if preview != "" {
				smallLines(c.Key("preview"), preview, p.Text2).Selectable()
			}
			if f.Affects != nil && f.Affects.Count > 0 {
				a.kaAffected(c.Key("affects"), p, *f.Affects, folded)
			}
			if f.Action != "" {
				ui.RichText(c.Key("next"), ui.Span{Text: "Next step: ", Weight: 500}, ui.Span{Text: f.Action}).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			}
			if whole == "" {
				return
			}
			const label = "kagent's message"
			key := "message:" + f.ID
			if sbScreenFold(c.Key("message"), p, label, a.kagent.folds[key], p.Text3) {
				a.kagent.folds[key] = !a.kagent.folds[key]
			}
			if a.kagent.folds[key] {
				smallLines(c.Key("whole"), whole, p.Text2).PaddingLeft(16).Selectable()
			}
		})
	})
}

const kaAffectedShown = 8

func (a *App) kaAffected(c *ui.Context, p *palette, im kagent.Impact, folded []kagent.ObjectFinding) {
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		smallLines(c, "Affects "+kagentConsumers(im)+":", p.Text2)
		ui.Row(c.Key("agents")).GapX(16).GapY(4).Wrap().MinWidth(0).Children(func() {
			for _, x := range im.Agents[:min(kaAffectedShown, len(im.Agents))] {
				note := x.Agent.Namespace + " · " + kagentEffectText(x.Effect)
				if slices.ContainsFunc(folded, func(f kagent.ObjectFinding) bool {
					return f.Subject == x.Agent && f.Reason == kagent.ReasonNoPreparedRevision
				}) {
					note += " · no session can start"
				}
				ui.Row(c.Key(x.Agent.Key())).GapX(8).AlignItems(ui.Center).Wrap().MinWidth(0).MaxWidthPercent(100).Children(func() {
					a.kaName(c, p, x.Agent)
					smallLines(c.Key("note"), note, p.Text2).Shrink(1)
				})
			}
		})
		if im.Count > kaAffectedShown {
			smallLines(c.Key("more"), "and "+groupedInt(im.Count-kaAffectedShown)+" more Agents.", p.Text2)
		}
	})
}
