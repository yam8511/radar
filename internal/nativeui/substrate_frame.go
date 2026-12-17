package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// The frame every Agent Substrate screen shares
// (web/src/components/substrate/{SubstrateView,shared,SubstrateConnect}.tsx).

// subTerms are Substrate's terms, defined where they first appear on a screen.
var subTerms = map[string]string{
	"atespace": "Substrate’s own scope for actors and templates; not a Kubernetes namespace.",
	"golden":   "The prepared starting snapshot a template builds for new actors. Without it, they boot cold.",
	"slot":     "A place for one actor on a worker; a worker’s actor limit is its number of slots. A free slot takes an actor only when the worker also has the CPU and memory the actor’s template asks.",
}

const subNotConnectedTip = "Kept in Substrate’s API, not Kubernetes. Radar reads it once it is connected to that API."

// --- Reading

func (c *Client) subStatus(ctx context.Context) (subStatus, error) {
	var out subStatus
	err := c.do(ctx, http.MethodGet, "/substrate/status", nil, &out)
	return out, err
}

func (c *Client) subConnection(ctx context.Context) (subConnection, error) {
	var out subConnection
	err := c.do(ctx, http.MethodGet, "/substrate/connection", nil, &out)
	return out, err
}

func (v *substrateView) stamp() {
	if v.ws.err == nil {
		v.wsAt = time.Now()
	}
}

func (a *App) subPoll(c *ui.Context) {
	if a.switching() {
		return
	}
	v := a.substrate
	open := a.settings != nil && a.settings.open
	if v.settingsOpen && !open {
		// Every read may go through another connection now.
		a.loadSubstrate()
	}
	v.settingsOpen = open
	if !a.substrateInstalled() {
		return
	}
	c.After(homeStep)
	pollRead(a, v.due, "ws", &v.ws, substrateInterval, a.client.SubstrateWorkspace, v.stamp)
	pollRead(a, v.due, "status", &v.status, substrateInterval, a.client.subStatus, nil)
	pollRead(a, v.due, "connection", &v.conn, time.Hour, a.client.subConnection, nil)
	pollRead(a, v.due, "prometheus", &v.prom, time.Minute, a.client.PrometheusStatus, nil)
}

// --- The page

func (a *App) substratePage(c *ui.Context, tk *theme.Tokens) {
	a.subPoll(c)
	v := a.substrate
	if a.detail != nil || v.route.actor != nil {
		// One drawer at a time, and an actor's page has none for an actor.
		v.drawer = nil
	}
	screen := func() { a.subScreen(c, tk) }
	if v.drawer == nil {
		screen()
		return
	}
	ref := *v.drawer
	ui.Split(c, &a.detailWidth, screen, func() { a.subActorDrawerView(c, tk, ref) }).
		SplitSecond().SplitLimits(ui.SplitLimits{FirstMin: 320, SecondMin: 360}).Fill()
}

func (a *App) subScreen(c *ui.Context, tk *theme.Tokens) {
	v, p := a.substrate, a.pal()
	root := ui.Column(c).Fill()
	v.width = root.LayoutBounds().W
	was, narrow := v.wide(), v.narrow()
	root.Draw(func(_ *ui.Painter, r ui.Rect) {
		if was != (r.W >= sbScreenWideAt) || narrow != (r.W < sbScreenStackedAt) {
			c.Invalidate()
		}
	})
	root.Children(func() {
		switch r := v.route; {
		case r.actor != nil:
			a.subActorPage(c, tk, *r.actor)
		case r.template != nil:
			a.subTemplatePage(c, tk, *r.template)
		default:
			a.subGate(c, p, "Agent Substrate", func(w *substrateWorkspace) {
				switch r.screen {
				case subActors:
					a.subActorsScreen(c, tk)
				case subTemplates:
					a.subTemplatesScreen(c, tk)
				case subWorkers:
					a.subWorkersScreen(c, tk)
				case subPools:
					a.subPoolsScreen(c, p, w)
				default:
					a.subOverviewScreen(c, tk, p, w)
				}
			})
		}
	})
}

func (v *substrateView) wide() bool   { return v.width == 0 || v.width >= sbScreenWideAt }
func (v *substrateView) narrow() bool { return v.width > 0 && v.width < sbScreenStackedAt }

// subGate is the loading, error and not-installed states every screen shares;
// body draws once the workspace's read is there.
func (a *App) subGate(c *ui.Context, p *palette, label string, body func(w *substrateWorkspace)) {
	v := a.substrate
	switch {
	case v.ws.ok:
		if v.ws.err != nil {
			ui.Box(c.Key("stale-box")).Padding(12, 16, 0, 16).Shrink(0).Children(func() { pgScreenStale(c, p, v.ws.err, true, v.wsAt) })
		}
		body(&v.ws.data)
	case !a.substrateInstalled():
		subEmpty(c, p, "Agent Substrate is not installed", "No ate.dev resources are served in "+cmp.Or(a.context, "this cluster")+".", nil)
	case v.ws.err != nil:
		subEmpty(c, p, label+" unavailable", v.ws.err.Error(), func() {
			if a.settingsButton(c, cond(v.ws.loading, "Retrying…", "Retry"), setSecondary, v.ws.loading) {
				a.loadSubstrate()
			}
		})
	default:
		pgScreenLoading(c, p, "Loading "+label+"…")
	}
}

// subEmpty is a whole screen with nothing to show.
func subEmpty(c *ui.Context, p *palette, title, detail string, action func()) {
	ui.Column(c.Key("nothing")).Grow(1).Center().Padding(24).Children(func() {
		ui.Column(c).MaxWidth(448).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, lucide.Bot()).FontSize(36).TextColor(p.Text3.Alpha(0.5))
			ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text).MarginTop(8).TextAlign(ui.Center).Wrap()
			ui.Text(c, detail).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).Selectable()
			if action != nil {
				ui.Row(c).MarginTop(12).Gap(8).Children(action)
			}
		})
	})
}

// subHeader is the crumb and title every screen starts with; intro is a line
// under it, and below draws what comes after (filters).
func (a *App) subHeader(c *ui.Context, p *palette, title, intro string, below func()) {
	ui.Column(c).Padding(16, 16, 10, 16).Gap(4).Shrink(0).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Icon(c, lucide.Bot()).FontSize(14).TextColor(p.Text3).Shrink(0)
			crumb := ui.Text(c, "Agent Substrate").FontSize(14).TextColor(p.Text3).SingleLine().Shrink(0)
			if title != subScreenLabel[subOverview] {
				crumb.Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Agent Substrate overview")
				if crumb.Hovered() {
					crumb.TextColor(p.Text).Underline().UnderlineOffset(2)
				}
				if crumb.Clicked() {
					a.subGo(subOverview, nil)
				}
			}
			ui.Text(c, "/").FontSize(14).TextColor(p.Text3)
			ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0).Shrink(1)
		})
		if intro != "" {
			ui.Text(c, intro).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		}
		if below != nil {
			ui.Row(c).MarginTop(6).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(below)
		}
	})
}

// --- Colors

func subFill(p *palette, l health.Level) ui.Color {
	switch l {
	case health.LevelHealthy:
		return p.Success
	case health.LevelDegraded:
		return p.Warning
	case sandboxAlert:
		return p.Alert
	case health.LevelUnhealthy:
		return p.Error
	case health.LevelNeutral:
		return rgbHex(0x0ea5e9)
	}
	return rgbHex(0x94a3b8)
}

// subDot is the web UI's StatusDot.
func subDot(c *ui.Context, p *palette, l health.Level) ui.Element {
	return ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(subFill(p, l))
}

var subInfoBadge = tailwindBadge(0xe0f2fe, 0x0369a1, 0x7dd3fc, 0x082f49, 0x38bdf8, 0x0369a1)

// draw is the reading as a badge, with what it means on hover.
func (r subReading) draw(c *ui.Context) ui.Element {
	b := sandboxBadge{Label: r.Label, Tip: r.Meaning, Level: r.Level}.draw(c)
	if r.Level == health.LevelNeutral {
		k := subInfoBadge[cond(theme.TokensOf(c).Dark, 1, 0)]
		b.Background(k.bg).TextColor(k.fg).Border(0.5, k.border)
	}
	return b
}

// --- Sources

// subSourceLine is where the screen's values come from: Substrate's API
// (endpoint, identity, read age), Prometheus, and Kubernetes.
func (a *App) subSourceLine(c *ui.Context, p *palette, t substrateapi.APITier) {
	a.subSources(c, p, t, true)
}

func (a *App) subSources(c *ui.Context, p *palette, t substrateapi.APITier, failure bool) {
	v := a.substrate
	part := func(key string, l health.Level, label string, runs ...pgHARun) {
		ui.Row(c.Key(key)).Gap(6).AlignItems(ui.Start).MinWidth(0).MaxWidthPercent(100).Children(func() {
			subDot(c, p, l).MarginTop(5)
			ui.Box(c).MinWidth(0).Shrink(1).Children(func() {
				a.pgHADrawLine(c, p, pgHALine{Small: true, Runs: append([]pgHARun{pgFaint(label + "  ")}, runs...)})
			})
		})
	}
	ui.Row(c).GapX(16).GapY(4).Wrap().Shrink(0).AlignItems(ui.Center).MinWidth(0).Children(func() {
		switch t.State {
		case "connected":
			part("api", health.LevelHealthy, "Substrate API", subIdentityRuns(t, v.status.data, time.Now())...)
		case "connecting":
			part("api", health.LevelUnknown, "Substrate API", pgDim("connecting…"))
		default:
			r := subTierReading(t)
			part("api", r.Level, "Substrate API", pgDim(strings.ToLower(r.Title)))
		}
		if failure && t.LastError != nil {
			smallLines(c.Key("failure"), subRefreshFailure(t), p.Warning).Tooltip(t.LastError.Message)
		}
		prom := "unknown"
		if v.prom.ok {
			prom = cond(v.prom.data.Connected, "connected", "not connected")
		}
		part("prometheus", cond(prom == "connected", health.LevelHealthy, health.LevelUnknown), "Prometheus", pgDim(prom))
		part("kubernetes", health.LevelHealthy, "Kubernetes", pgDim("WorkerPools and worker Pods"))
	})
}

const subSharedAsCallerTip = "ate-client is usually one of Substrate’s global owners, so it can see every atespace. Radar only reads with it: it lists actors, templates and workers and never changes them. The token is minted with your own Kubernetes access, so it works only while you may create tokens for ate-system/ate-client. This may change to reading with your own Substrate access."

// subIdentityRuns is who Radar reads Substrate as, where, and when it last did.
func subIdentityRuns(t substrateapi.APITier, s subStatus, now time.Time) []pgHARun {
	endpoint := t.Endpoint
	if endpoint == "" && s.APIService.Name != "" {
		endpoint = fmt.Sprintf("%s/%s:%d", s.APIService.Namespace, s.APIService.Name, s.APIService.Port)
	}
	mono := func(s string) pgHARun { return pgHARun{Text: s, Mono: true, Shade: shadeDim} }
	var runs []pgHARun
	if endpoint != "" {
		runs = append(runs, mono(endpoint), pgDim(" "))
	}
	switch {
	case t.Identity != nil && t.Identity.Mode == "sharedAsCaller":
		id := mono("ate-system/ate-client")
		id.Tip = subSharedAsCallerTip
		runs = append(runs, pgDim("as Substrate’s shared client identity ("), id, pgDim("), minted with your Kubernetes access"))
	case t.Identity != nil && t.Identity.Mode == "tokenFile":
		runs = append(runs, pgDim("as a token file"))
	case t.Identity != nil && t.Identity.Principal != "":
		runs = append(runs, pgDim("as "), mono(t.Identity.Principal))
	default:
		runs = append(runs, pgDim("as "), mono("the shared identity"))
	}
	if !t.ReadAt.IsZero() {
		tip := "The read finished " + subLocalTime(t.ReadAt) + "."
		if !t.ReadStartedAt.IsZero() {
			tip = "Read from " + subLocalTime(t.ReadStartedAt) + " to " + subLocalTime(t.ReadAt) + ": the counts were observed over that interval, not at one instant."
		}
		runs = append(runs, pgDim(" · "), pgHARun{Text: "read " + subRelativeTime(t.ReadAt, now), Shade: shadeDim, Tip: tip})
	}
	if t.Refreshing && t.LastError == nil {
		runs = append(runs, pgDim(" · refreshing…"))
	}
	return runs
}

func subRefreshFailure(t substrateapi.APITier) string {
	return "Last Substrate API read failed " + subRelativeTime(t.LastError.At, time.Now()) + ". Showing the previous read."
}

// subRefreshFailureNotice is the same as a notice, with the reason.
func subRefreshFailureNotice(c *ui.Context, p *palette, t substrateapi.APITier) {
	if t.LastError != nil {
		subNotice(c, p, strings.TrimSpace(subRefreshFailure(t)+" "+t.LastError.Message))
	}
}

func subNotice(c *ui.Context, p *palette, text string) {
	pgScreenNotice(c, p, func() { ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable() })
}

// subCoverageNotice says which of the kinds this screen reads were not read in
// full, and why. kinds are actors, templates, workers and atespaces; the
// WorkerPools are always among them.
func subCoverageNotice(c *ui.Context, p *palette, cov substrateCoverage, kinds ...string) {
	if text := subCoverageText(cov, kinds...); text != "" {
		subNotice(c, p, text)
	}
}

func subCoverageText(cov substrateCoverage, kinds ...string) string {
	var parts []string
	// A kind the answer leaves out was not read because the connection is down,
	// which the connection's own banner says.
	if s := cov.SnapshotCoverage; s != nil {
		for _, k := range kinds {
			x := map[string]*substrateapi.Coverage{subActors: &s.Actors, subTemplates: &s.Templates, subWorkers: &s.Workers, "atespaces": &s.Atespaces}[k]
			if x != nil && x.State != "" && subCoverageInPart(x) {
				parts = append(parts, k+": "+subCoverageReason(x, k))
			}
		}
	}
	if coverageIncomplete(cov.Pools.State) {
		parts = append(parts, "WorkerPools: "+coverageLabel(&cov.Pools))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Radar couldn’t read all of what this screen shows — " + strings.Join(parts, "; ") + ". Counts over it are lower bounds, and what it couldn’t read shows as unknown."
}

// --- The connection

// subTierBannered says a failure is the banner's to state; the rest (not set,
// turned off, no sign-in) is the connect notice's.
func subTierBannered(t substrateapi.APITier) bool {
	switch t.State {
	case "connected", "notConfigured", "connecting":
		return false
	}
	return t.Code != substrateapi.CodeSharedRadar && t.Code != substrateapi.CodeAPIDisabled && t.Code != substrateapi.CodeTargetChanged
}

// subTierBanner is why actor values are missing when the connection fails, and
// what to do next.
func (a *App) subTierBanner(c *ui.Context, tk *theme.Tokens, p *palette, t substrateapi.APITier) {
	if !subTierBannered(t) {
		return
	}
	r := subTierReading(t)
	ink, icon := p.Text3, lucide.CircleHelp()
	if r.Level == health.LevelUnhealthy {
		ink, icon = p.Error, lucide.CircleX()
	}
	ui.Row(c).Gap(8).Padding(12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.1)).AlignItems(ui.Start).Shrink(0).MinWidth(0).Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).AlignItems(ui.Start).Children(func() {
			ui.Text(c, "Substrate API: "+strings.ToLower(r.Title)).FontSize(14).FontWeight(500).TextColor(cond(ink == p.Error, ink, p.Text)).Wrap().MinWidth(0)
			if r.Detail != "" {
				ui.Text(c, r.Detail).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			}
			a.subNextStep(c.Key("next"), tk, p, 12, r.NextStep, r.Command)
		})
	})
}

func (a *App) subNextStep(c *ui.Context, tk *theme.Tokens, p *palette, size float32, step, command string) {
	if step == "" {
		return
	}
	ui.Column(c).Gap(2).MinWidth(0).AlignSelf(ui.Stretch).Children(func() {
		ui.Text(c, "Next step: "+step).FontSize(size).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
		a.subCommand(c, tk, "command", command)
	})
}

// subAway says a screen shows the connect notice in place of Substrate's
// values.
func subAway(t substrateapi.APITier) bool { return t.State != "connected" && t.State != "connecting" }

// subConnectNotice stands where actors, templates and workers would be when
// Radar doesn't read Substrate's API: why, and the way to the settings.
func (a *App) subConnectNotice(c *ui.Context, p *palette, t substrateapi.APITier) {
	tk := theme.TokensOf(c)
	local := a.substrate.status.data.CanConfigure
	unset := t.State == "notConfigured" || t.Code == substrateapi.CodeTargetChanged
	r := subTierReading(t)
	// A failure is already in the banner; here only the way to the settings.
	reading := !subTierBannered(t)
	title := "Actors, templates and workers aren’t read"
	switch {
	case local && unset:
		title = "Connect to Substrate’s API"
	case reading:
		title = r.Title
	}
	ui.Column(c).Gap(8).Padding(16).Radius(12).Border(1, p.Border).Background(p.Surface).Shrink(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
		pgScreenText(c, "Substrate keeps actors, templates and workers in its own API, not Kubernetes. Pools, worker Pods and Prometheus readings show below either way.", p.Text2)
		if reading && !(local && unset) && r.Detail != "" {
			pgScreenText(c.Key("detail"), r.Detail, p.Text2).Selectable()
		}
		if reading && !(local && t.State == "notConfigured") {
			a.subNextStep(c.Key("next"), tk, p, 14, r.NextStep, r.Command)
		}
		if local {
			if a.settingsButton(c.Key("open"), "Open Substrate settings", setBrand, false) {
				a.openSettings(settingsSubstrate)
			}
			return
		}
		a.subSettingsLink(c.Key("open"), p)
	})
}

// subSettingsLink is the way to the connection: "Change connection" where it
// can be edited here.
func (a *App) subSettingsLink(c *ui.Context, p *palette) {
	if vlScreenLink(c, p, cond(a.substrate.status.data.CanConfigure, "Change connection", "Connection settings"), 12).FontWeight(500).Clicked() {
		a.openSettings(settingsSubstrate)
	}
}

// --- Commands

// subKubectl is how a kubectl ate command reaches the Substrate Radar reads:
// the flags to add, or what to say in place of the command. Neither while that
// is not known.
type subKubectl struct{ flags, guidance string }

var (
	subClusterEndpoint = regexp.MustCompile(`(?i)\.svc(?:\.|:)`)
	subAbsolutePath    = regexp.MustCompile(`^(?:/|[A-Za-z]:[\\/]|\\\\)`)
	subPlaceholder     = regexp.MustCompile(`<[^<>\s]+>`)
)

func (a *App) subKubectlTarget() subKubectl {
	l := &a.substrate.conn
	switch {
	case l.err != nil:
		return subKubectl{guidance: "Use a client configured for the Substrate instance on this cluster."}
	case !l.ok:
		return subKubectl{}
	}
	return subKubectlFor(&l.data, a.context)
}

func subKubectlFor(x *subConnection, active string) subKubectl {
	if x.View == "managed" {
		m := x.Managed
		if m.Endpoint != "" && (m.Endpoint != "api.ate-system.svc:443" || m.Trust == "caFile" || m.ServerName != "api.ate-system.svc") {
			return subKubectl{guidance: "Use a Substrate client configured for " + m.Endpoint + " from a machine that can reach it, with the installation’s TLS settings."}
		}
		return subKubectl{guidance: "Use kubectl ate with a kubeconfig for this cluster. It port-forwards to the ate-system/api Service."}
	}
	s := x.Settings
	switch {
	case x.Target.Context != active:
		return subKubectl{}
	case s == nil || x.TargetChanged:
		return subKubectl{guidance: "Use a client configured for the Substrate instance on this cluster. Check the connection target in Settings → Agent Substrate."}
	case s.CAFile != "" || s.ServerName != "":
		return subKubectl{guidance: "Use a Substrate client configured for " + cmp.Or(s.Endpoint, "this cluster’s Substrate API") + " with the CA and server name from Settings → Agent Substrate."}
	case subClusterEndpoint.MatchString(s.Endpoint):
		return subKubectl{guidance: "Use a Substrate client from a machine that can resolve and reach " + s.Endpoint + "."}
	case x.Target.InFileName == "" || !subAbsolutePath.MatchString(x.Target.Source):
		return subKubectl{guidance: "Use kubectl ate with a kubeconfig and context for the cluster shown here."}
	}
	flags := " --kubeconfig " + pgShellWord(x.Target.Source) + " --context " + pgShellWord(x.Target.InFileName)
	if s.Endpoint != "" {
		flags += " --endpoint " + pgShellWord(s.Endpoint)
	}
	if s.Identity == "tokenFile" && s.TokenFile != "" {
		flags += " --token-file " + pgShellWord(s.TokenFile)
	}
	return subKubectl{flags: flags}
}

// subCommandText is a command as it can be run here, or what to say in its
// place; both empty while the target is not known.
func (a *App) subCommandText(command string) (run, guidance string) {
	if !strings.HasPrefix(command, "kubectl ate ") {
		return command, ""
	}
	t := a.subKubectlTarget()
	if t.flags == "" {
		return "", t.guidance
	}
	return command + t.flags, ""
}

// subHoles are a command's <placeholders>, each once.
func subHoles(command string) []string {
	var out []string
	for _, h := range subPlaceholder.FindAllString(command, -1) {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// subCommand is a shell command a next step names, to copy. Radar never runs
// it.
func (a *App) subCommand(c *ui.Context, _ *theme.Tokens, key, command string) {
	if command == "" {
		return
	}
	p := a.pal()
	run, guidance := a.subCommandText(command)
	if guidance != "" {
		ui.Text(c.Key(key), guidance).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
	}
	if run == "" {
		return
	}
	ui.Column(c.Key(key)).Gap(2).MinWidth(0).AlignItems(ui.Start).Children(func() {
		ui.Row(c).Gap(4).Padding(1, 2, 1, 8).Radius(6).Border(1, p.Border).Background(p.Elevated).AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Children(func() {
			ui.Text(c, run).Font(fontMono).FontSize(11.5).TextColor(p.Text).Wrap().MinWidth(0).Shrink(1).Selectable()
			setCopy(c.Key("copy"), run, "Copy command")
		})
		if holes := subHoles(run); len(holes) > 0 {
			ui.Text(c.Key("holes"), "fill in "+strings.Join(holes, ", ")).FontSize(11).TextColor(p.Text3)
		}
	})
}

// subPoolKind says the kind's list is the workspace's Pools screen.
func subPoolKind(it KindItem) bool { return it.Kind == "WorkerPool" && it.Group == substrateGroup }

// subPoolFinding is the row about a pool, if any.
func subPoolFinding(w *substrateWorkspace, namespace, name string) *substrate.Attention {
	for i := range w.NeedsAttention {
		f := &w.NeedsAttention[i]
		if f.Severity != substrate.SeverityInfo && f.Subject.Kind == substrate.SubjectWorkerPool && f.Subject.Namespace == namespace && f.Subject.Name == name {
			return f
		}
	}
	return nil
}
