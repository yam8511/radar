package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The web UI's AppCodeAcrossEnvs and the host's reads behind it: which code
// each environment of the application runs.

const (
	appCodeMax      = 24 // WORKLOAD_SOURCES_MAX
	appCodeInterval = 2 * time.Minute
	appStaleSource  = "source refresh failed; cached code may be out of date"
)

// appCodeView holds every workload's source read, by workload, for whichever
// application is open.
type appCodeView struct {
	due   map[string]time.Time
	reads map[string]*loaded[appSrcResponse]

	// What the open application drew this frame from them.
	envs        []appCodeEnv
	notCompared int
}

func (c *Client) appWorkloadSource(ctx context.Context, r appCodeRef) (appSrcResponse, error) {
	var out appSrcResponse
	err := c.do(ctx, http.MethodGet, "/workloads/"+sourceKinds[r.kind]+"/"+url.PathEscape(r.namespace)+"/"+url.PathEscape(r.name)+"/source", nil, &out)
	return out, err
}

// appSourceKind mirrors the server's workloadSourceTargets.
func appSourceKind(kind, group string) bool {
	if _, ok := sourceKinds[kind]; !ok {
		return false
	}
	switch kind {
	case "Rollout":
		return group == "" || group == "argoproj.io"
	case "Job", "CronJob":
		return group == "" || group == "batch"
	}
	return group == "" || group == "apps"
}

func appCodeRefs(r *appRow) []appCodeRef {
	var out []appCodeRef
	for _, w := range r.Workloads {
		if appSourceKind(w.Kind, w.Group) {
			out = append(out, appCodeRef{kind: w.Kind, group: w.Group, namespace: w.Namespace, name: w.Name})
		}
	}
	return out
}

// appCodeRead is the read of one workload as the panel takes it: an answer
// the server refused, or a workload that is gone, outranks a cached one.
func (v *appCodeView) read(ref appCodeRef) appCodeRead {
	l := v.reads[ref.key()]
	out := appCodeRead{ref: ref, status: "loading"}
	if l == nil {
		return out
	}
	status := statusCode(l.err)
	drop := status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound
	switch {
	case l.ok && !drop:
		src := l.data
		out.status, out.source, out.stale = "ready", &src, l.err != nil
	case l.err != nil:
		out.status, out.denied = "unreadable", status == http.StatusForbidden
	}
	return out
}

// appCodeEnvs is the host's environmentCode: each environment instance of the
// open application (or the application alone) and its workloads' code. Past
// the read limit across environments only the viewed one is read, and the
// others say why they are not compared (notCompared is the limit then).
func (a *App) appCodeEnvs(r *appRow) (envs []appCodeEnv, notCompared int) {
	v := a.apps
	if v.code == nil {
		v.code = &appCodeView{due: map[string]time.Time{}, reads: map[string]*loaded[appSrcResponse]{}}
	}
	cv := v.code
	rows := []*appRow{r}
	if insts := appIdentityInstances(r, v.data.Applications); len(insts) > 1 {
		rows = nil
		for _, in := range insts {
			if row := v.row(in.key); row != nil {
				rows = append(rows, row)
			}
		}
	}
	all := 0
	for _, row := range rows {
		all += len(appCodeRefs(row))
	}
	over := all > appCodeMax
	viewedRefs := appCodeRefs(r)
	read := func(row *appRow) bool { return !over || (row.Key == r.Key && len(viewedRefs) <= appCodeMax) }
	for _, row := range rows {
		if !read(row) {
			continue
		}
		for _, ref := range appCodeRefs(row) {
			l := cv.reads[ref.key()]
			if l == nil {
				l = &loaded[appSrcResponse]{}
				cv.reads[ref.key()] = l
			}
			pollRead(a, cv.due, ref.key(), l, appCodeInterval, func(ctx context.Context) (appSrcResponse, error) {
				return a.client.appWorkloadSource(ctx, ref)
			}, nil)
		}
	}
	for _, row := range rows {
		ready, desired := appServingReadiness(row.Workloads)
		in := appCodeEnvInput{appKey: row.Key, env: row.Name, health: row.Health, ready: ready, desired: desired, workloadCount: len(row.Workloads)}
		if row.Identity != nil {
			in.env = row.Identity.Env
		}
		if !read(row) {
			envs = append(envs, appSummarizeEnv(in))
			continue
		}
		refs := appCodeRefs(row)
		in.complete = len(refs) == len(row.Workloads)
		if slices.ContainsFunc(row.Workloads, func(w appWorkload) bool { return w.Rollout != nil && w.Rollout.Phase == "stalled" }) {
			if s, ok := appRolloutSummary(row); ok {
				in.rolloutNote = s.label
			}
		}
		for _, ref := range refs {
			in.reads = append(in.reads, cv.read(ref))
		}
		envs = append(envs, appSummarizeEnv(in))
	}
	if over {
		notCompared = appCodeMax
	}
	return envs, notCompared
}

// appViewedCode is the viewed environment's code, or nil.
func appViewedCode(envs []appCodeEnv, key string) *appCodeEnv {
	for i := range envs {
		if envs[i].appKey == key {
			return &envs[i]
		}
	}
	if len(envs) == 1 {
		return &envs[0]
	}
	return nil
}

func (v *appsView) row(key string) *appRow {
	for i := range v.data.Applications {
		if v.data.Applications[i].Key == key {
			return &v.data.Applications[i]
		}
	}
	return nil
}

// --- Why a commit is not known

type appReasonLine struct{ where, reason string }

func appReasonLines(ws []appCodeWorkload, prefix string, skip func(w appCodeWorkload, container string) bool) []appReasonLine {
	multi := len(ws) > 1
	var out []appReasonLine
	for _, w := range ws {
		if w.status == "unreadable" {
			out = append(out, appReasonLine{prefix + w.ref.name, "couldn't be read"})
			continue
		}
		for _, r := range w.unknownReasons {
			if skip != nil && skip(w, r.container) {
				continue
			}
			where := prefix
			if multi || prefix != "" {
				where += w.ref.name + " › "
			}
			out = append(out, appReasonLine{where + r.container, appUnknownReasonLabel(r.reason)})
		}
	}
	return out
}

func appDedupeReasons(lines []appReasonLine) []appReasonLine {
	var out []appReasonLine
	for _, l := range lines {
		if !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

func appSameUnknownImages(a, b appCodeWorkload, container string) bool {
	find := func(w appCodeWorkload) *appCodeDigests {
		for i := range w.unknownContainers {
			if w.unknownContainers[i].container == container {
				return &w.unknownContainers[i]
			}
		}
		return nil
	}
	return appSameDigests(find(a), find(b))
}

func appWorkloadHasNoPods(w appCodeWorkload) bool {
	return w.status == "unknown" && len(w.containers) == 0 && len(w.unknownContainers) == 0 && len(w.quietContainers) == 0 && len(w.unknownReasons) == 0
}

// appUnknownPairLines says why one workload pair can't be compared.
func appUnknownPairLines(w appWorkloadCmp, viewed, other *appCodeEnv) []appReasonLine {
	if w.viewed == nil || w.other == nil {
		side, in := w.viewed, other.env
		if side == nil {
			side, in = w.other, viewed.env
		}
		return []appReasonLine{{fmt.Sprintf("%s (%s)", w.name, side.ref.namespace), "no single match in " + in}}
	}
	a, b := *w.viewed, *w.other
	lines := slices.Concat(
		appReasonLines([]appCodeWorkload{a}, viewed.env+" › ", func(x appCodeWorkload, c string) bool { return appSameUnknownImages(x, b, c) }),
		appReasonLines([]appCodeWorkload{b}, other.env+" › ", func(x appCodeWorkload, c string) bool { return appSameUnknownImages(a, x, c) }))
	switch {
	case a.stale:
		lines = append(lines, appReasonLine{viewed.env + " › " + a.ref.name, appStaleSource})
	case viewed.stale:
		lines = append(lines, appReasonLine{viewed.env, appStaleSource})
	}
	switch {
	case b.stale:
		lines = append(lines, appReasonLine{other.env + " › " + b.ref.name, appStaleSource})
	case other.stale:
		lines = append(lines, appReasonLine{other.env, appStaleSource})
	}
	if appWorkloadHasNoPods(a) {
		lines = append(lines, appReasonLine{viewed.env + " › " + a.ref.name, "no running Pods"})
	}
	if appWorkloadHasNoPods(b) {
		lines = append(lines, appReasonLine{other.env + " › " + b.ref.name, "no running Pods"})
	}
	if len(lines) > 0 {
		return lines
	}
	allIn := func(x appCodeWorkload) map[string]bool {
		out := map[string]bool{}
		for _, c := range x.containers {
			out[c.container] = true
		}
		for _, c := range slices.Concat(x.unknownContainers, x.quietContainers) {
			out[c.container] = true
		}
		return out
	}
	named := func(x appCodeWorkload) []string {
		var out []string
		for _, c := range x.containers {
			out = append(out, c.container)
		}
		for _, c := range x.unknownContainers {
			if !slices.Contains(out, c.container) {
				out = append(out, c.container)
			}
		}
		return out
	}
	inA, inB := allIn(a), allIn(b)
	for _, c := range named(a) {
		if !inB[c] {
			lines = append(lines, appReasonLine{w.name + " › " + c, "only in " + viewed.env})
		}
	}
	for _, c := range named(b) {
		if !inA[c] {
			lines = append(lines, appReasonLine{w.name + " › " + c, "only in " + other.env})
		}
	}
	for _, side := range []struct {
		env string
		w   appCodeWorkload
	}{{viewed.env, a}, {other.env, b}} {
		for _, c := range side.w.containers {
			if len(c.commits) > 1 || c.pending || c.unresolved {
				lines = append(lines, appReasonLine{side.env + " › " + w.name + " › " + c.container, "rollout in progress"})
			}
		}
	}
	if len(lines) > 0 {
		return lines
	}
	var quiet []string
	for _, c := range slices.Concat(a.quietContainers, b.quietContainers) {
		if !slices.Contains(quiet, c.container) {
			quiet = append(quiet, c.container)
		}
	}
	for _, c := range quiet {
		qa, qb := appFindQuiet(a, c), appFindQuiet(b, c)
		if !appSameDigests(qa, qb) {
			if qa != nil && qb != nil && (len(qa.digests) == 0 || len(qb.digests) == 0) {
				return []appReasonLine{{w.name, "sidecar image can't be compared"}}
			}
			return []appReasonLine{{w.name, "sidecar image differs"}}
		}
	}
	return []appReasonLine{{w.name, "commits can't be matched (short SHAs without a repository)"}}
}

func appFindQuiet(w appCodeWorkload, container string) *appCodeDigests {
	for i := range w.quietContainers {
		if w.quietContainers[i].container == container {
			return &w.quietContainers[i]
		}
	}
	return nil
}

// appSinceOf is when an environment's single commit started running.
func appSinceOf(commits []appCommit) time.Time {
	if len(commits) != 1 || commits[0].since == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, commits[0].since)
	if err != nil {
		return time.Time{}
	}
	return t
}

var appFluxSHA = regexp.MustCompile(`(?i)sha1:([0-9a-f]{7,40})`)

// appShortRevision is shortRevisionForCommit.
func appShortRevision(rev string) string {
	s := strings.TrimSpace(rev)
	if m := appFluxSHA.FindStringSubmatch(s); m != nil {
		return m[1][:7]
	}
	if appFullSHA.MatchString(strings.ToLower(s)) && len(s) == 40 {
		return s[:7]
	}
	return s
}

// appDeployedBy is who last synced the environment's configuration.
func appDeployedBy(env *appCodeEnv) string {
	d := env.deployment
	if d == nil {
		return ""
	}
	tool := d.Tool
	switch tool {
	case "argocd":
		tool = "Argo CD"
	case "fluxcd":
		tool = "Flux"
	}
	part := tool + " synced config"
	for _, s := range d.Sources {
		if s.Revision != "" {
			part += " " + appShortRevision(s.Revision)
			break
		}
	}
	parts := []string{part}
	if t, err := time.Parse(time.RFC3339, d.SyncedAt); err == nil {
		parts = append(parts, appAgo(t))
	}
	return strings.Join(parts, " · ")
}

// appAgo is formatRelativeAgeTime.
func appAgo(t time.Time) string {
	if d := time.Since(t); d < time.Second {
		return "just now"
	}
	return ago(t)
}

// --- Drawing

// appCommitPill is CommitPill: the short SHA, linked to its forge page when
// the repository has one.
func (a *App) appCommitPill(c *ui.Context, p *palette, cm appCommit) {
	short := orDefault(appShortCommit(cm.revision), cm.revision)
	href := appCommitURL(cm.repository, cm.revision)
	b := ui.ButtonBase(c).Label(short).Row().Gap(4).Padding(1, 8, 1, 6).Radius(999).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).Background(p.Surface)
	if href != "" {
		b.Cursor(ui.CursorPointer).Tooltip(cm.revision)
		if b.Hovered() {
			b.Border(1, p.Accent)
		}
	} else if short != cm.revision {
		b.Tooltip(cm.revision)
	}
	b.Children(func() {
		ui.Icon(c, lucide.GitCommitHorizontal()).FontSize(12).TextColor(p.Text3)
		ui.Text(c, short).Font(fontMono).FontSize(12).TextColor(cond(href != "" && b.Hovered(), p.AccentText, p.Text)).SingleLine()
	})
	if href != "" && b.Clicked() {
		a.openLink(href)
	}
}

func appDistinctCommits(commits []appCommit) []appCommit {
	var out []appCommit
	seen := map[string]bool{}
	for _, cm := range commits {
		k := cm.repository + "@" + cm.revision
		if !seen[k] {
			seen[k] = true
			out = append(out, cm)
		}
	}
	return out
}

func appReasonTip(lines []appReasonLine, fallback, hint string) string {
	var s []string
	for _, l := range appDedupeReasons(lines) {
		s = append(s, l.where+": "+l.reason)
	}
	if len(s) == 0 {
		s = []string{fallback}
	}
	if hint != "" {
		s = append(s, hint)
	}
	return strings.Join(s, "\n")
}

// appExplained is a muted value whose reason is on hover; with open it acts,
// as the hint says.
func appExplained(c *ui.Context, p *palette, text string, lines []appReasonLine, fallback string, hint string, open func()) {
	t := ui.Text(c, text).FontSize(12).TextColor(p.Text3).Underline().UnderlineOffset(2).Wrap().MinWidth(0).
		Tooltip(appReasonTip(lines, fallback, hint))
	if open == nil {
		return
	}
	t.Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(text)
	if t.Hovered() {
		t.TextColor(p.Text2)
	}
	if t.Clicked() {
		open()
	}
}

// appCommits is Commits: the pills, or why no commit is known.
func (a *App) appCommits(c *ui.Context, p *palette, commits []appCommit, ws []appCodeWorkload, hint string, open func()) {
	distinct := appDistinctCommits(commits)
	if len(distinct) == 0 {
		lines := appReasonLines(ws, "", nil)
		var reasons []string
		for _, l := range lines {
			if !slices.Contains(reasons, l.reason) {
				reasons = append(reasons, l.reason)
			}
		}
		text := "commit not known"
		if len(reasons) == 1 {
			text += " · " + reasons[0]
		}
		appExplained(c, p, text, lines, "Radar couldn't read this image's commit.", hint, open)
		return
	}
	ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		for _, cm := range distinct {
			a.appCommitPill(c.Key(cm.repository+"@"+cm.revision), p, cm)
		}
	})
}

func appSinceNote(c *ui.Context, p *palette, since time.Time) {
	small(c, "since "+appAgo(since), p.Text3).Tooltip("Running since " + since.Local().Format("Jan 2, 2006 15:04:05"))
}

// appWorkloadsSummary is the running code of an environment with several
// workloads.
func (a *App) appWorkloadsSummary(c *ui.Context, p *palette, env *appCodeEnv) {
	ui.Row(c).GapX(4).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		small(c, fmt.Sprintf("%d workloads ·", len(env.workloads)), p.Text2)
		if len(env.commits) == 0 {
			a.appCommits(c.Key("none"), p, nil, env.workloads, "", nil)
			return
		}
		if len(env.commits) == 1 {
			a.appCommitPill(c.Key("one"), p, env.commits[0])
		} else {
			small(c, appEnvCommitLabel(env), p.Text2)
		}
		if t := appSinceOf(env.commits); !t.IsZero() {
			appSinceNote(c, p, t)
		}
		lines := appReasonLines(env.workloads, "", nil)
		switch {
		case slices.ContainsFunc(env.workloads, func(w appCodeWorkload) bool { return !appWorkloadFullyKnown(w) }):
			text := "some commits not known"
			switch {
			case len(lines) == 1:
				text = lines[0].where + " commit not known"
			case len(lines) > 1:
				text = fmt.Sprintf("%d commits not known", len(lines))
			}
			small(c, "·", p.Text2)
			appExplained(c, p, text, lines, "Some workloads couldn't be read.", "", nil)
		case !env.complete:
			small(c, "· not every workload read", p.Text3)
		}
	})
}

// appVerdict is what an environment's row says compared with the viewed one.
func (a *App) appVerdict(c *ui.Context, p *palette, cmp *appEnvCmp, viewed *appCodeEnv) {
	if cmp == nil {
		return
	}
	switch cmp.verdict {
	case "same":
		small(c, "same code", p.Text3)
		return
	case "differs":
		if cmp.compareURL != "" {
			if appLink(c, p, "differs · compare") {
				a.openLink(cmp.compareURL)
			}
			return
		}
		small(c, "differs", p.Text)
		return
	}
	sides := []*appCodeEnv{viewed, cmp.env}
	if slices.ContainsFunc(sides, func(e *appCodeEnv) bool { return e.status == "loading" }) {
		small(c, "reading…", p.Text3)
		return
	}
	if slices.ContainsFunc(sides, func(e *appCodeEnv) bool { return e.status == "unreadable" || len(e.commits) == 0 }) {
		return
	}
	var stale []appReasonLine
	for _, e := range sides {
		if e.stale {
			stale = append(stale, appReasonLine{e.env, appStaleSource})
		}
	}
	if len(stale) > 0 {
		appExplained(c, p, "can't compare", stale, "Source refresh failed; cached code may be out of date.", "", nil)
		return
	}
	var lines []appReasonLine
	for _, w := range cmp.workloads {
		if w.verdict == "unknown" {
			lines = append(lines, appUnknownPairLines(w, viewed, cmp.env)...)
		}
	}
	fallback := "Some workloads have no counterpart, or their commits can't be told apart."
	if !viewed.complete || !cmp.env.complete {
		fallback = "Not every workload could be read in both environments."
	}
	appExplained(c, p, "can't compare", lines, fallback, "", nil)
}

// appLink is an accent link with the external-link glyph.
func appLink(c *ui.Context, p *palette, label string) bool {
	b := ui.ButtonBase(c).Label(label).Row().Gap(2).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
	b.Children(func() {
		t := ui.Text(c, label).FontSize(12).TextColor(p.AccentText).SingleLine()
		if b.Hovered() {
			t.Underline()
		}
		ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(p.AccentText)
	})
	return b.Clicked()
}

// appEnvironmentsPanel is AppEnvironmentsPanel: what runs in each
// environment, its state, and whether its code matches the viewed one.
func (a *App) appEnvironmentsPanel(c *ui.Context, p *palette, envs []appCodeEnv, viewedKey string, tokens map[string]bool, notComparedOver int) {
	viewed := appViewedCode(envs, viewedKey)
	if viewed == nil || viewed.appKey != viewedKey || len(envs) < 2 {
		return
	}
	notCompared := notComparedOver > 0
	var cmps []appEnvCmp
	if !notCompared {
		cmps = appCompareEnvironments(envs, viewedKey, tokens)
	}
	multi := !notCompared && slices.ContainsFunc(envs, func(e appCodeEnv) bool { return len(e.workloads) > 1 })
	var repos []string
	for _, e := range envs {
		for _, cm := range e.commits {
			if l := appRepoDisplayName(cm.repository); l != "" && !slices.Contains(repos, l) {
				repos = append(repos, l)
			}
		}
	}
	var differing []string
	for _, cm := range cmps {
		if cm.verdict == "differs" {
			differing = append(differing, cm.env.env)
		}
	}
	summary := ""
	switch {
	case len(differing) > 0:
		summary = fmt.Sprintf("%s %s different code from %s", strings.Join(differing, ", "), cond(len(differing) == 1, "runs", "run"), viewed.env)
	case len(cmps) > 0 && !slices.ContainsFunc(cmps, func(c appEnvCmp) bool { return c.verdict != "same" }):
		summary = "Same code in every environment"
	}
	cmpOf := func(key string) *appEnvCmp {
		for i := range cmps {
			if cmps[i].env.appKey == key {
				return &cmps[i]
			}
		}
		return nil
	}
	ui.Column(c).Padding(16).Gap(4).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Environments").FontSize(14).FontWeight(600).TextColor(p.Text)
			if len(repos) == 1 {
				small(c, repos[0], p.Text3)
			}
			if summary != "" {
				ui.Box(c).Grow(1)
				small(c, summary, p.Text2)
			}
		})
		appWideRows(c, 640, func() {
			for i := range envs {
				env := &envs[i]
				a.appEnvRow(c.Key("env-"+env.appKey), p, env, viewed, cmpOf(env.appKey), multi, notCompared, i == 0)
			}
		})
		if multi {
			ui.Box(c.Key("grid")).PaddingY(8).Children(func() { a.appWorkloadGrid(c, p, envs, viewed, cmps) })
		}
		if notCompared {
			smallLines(c, fmt.Sprintf("Code isn't compared for apps with more than %d workloads across environments. Open a workload to see its commit.", notComparedOver), p.Text3).PaddingY(8)
		}
	})
}

// appWideRows fills its box and scrolls sideways only below min.
func appWideRows(c *ui.Context, min float32, body func()) {
	box := ui.ScrollHorizontal(c).MinWidth(0)
	last := box.LayoutBounds().W
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != last {
			c.Invalidate()
		}
	})
	box.Children(func() {
		ui.Column(c).Shrink(0).Width(max(min, last)).Children(body)
	})
}

func (a *App) appEnvRow(c *ui.Context, p *palette, env, viewed *appCodeEnv, cmp *appEnvCmp, multi, notCompared, first bool) {
	isViewed := env.appKey == viewed.appKey
	health := ""
	if env.health != "" {
		health = appHealthOf(env.health)
	}
	var state []string
	if health != "" {
		state = append(state, appHealthLabels[health])
	}
	if env.desired > 0 {
		state = append(state, fmt.Sprintf("%d/%d ready", env.ready, env.desired))
	}
	row := ui.Row(c).GapX(16).PaddingY(10).AlignItems(ui.Start)
	if !first {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	}
	row.Children(func() {
		ui.Row(c.Key("env")).Gap(6).AlignItems(ui.Center).Width(150).Shrink(0).Children(func() {
			if health != "" {
				ui.Box(c).Size(6, 6).Radius(3).Background(appHealthColor(p, health)).Shrink(0)
			}
			ui.Text(c, env.env).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0).Shrink(1).Tooltip(env.env)
			if isViewed {
				appChip(c, p, "viewing", p.Text3)
			}
		})
		ui.Column(c.Key("code")).Gap(4).Grow(3).Basis(0).MinWidth(0).Children(func() {
			switch {
			case notCompared:
				if env.workloadCount >= 0 {
					small(c, plural(env.workloadCount, "workload", "workloads"), p.Text2)
				}
			case env.status == "unreadable":
				small(c, cond(env.denied, "You can't read this environment's Pods", "Couldn't read right now"), p.Text3)
			case env.status == "loading":
				small(c, "Reading…", p.Text3)
			case multi:
				a.appWorkloadsSummary(c, p, env)
			default:
				ui.Row(c).GapX(6).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					a.appCommits(c, p, env.commits, env.workloads, "", nil)
					if t := appSinceOf(env.commits); !t.IsZero() {
						appSinceNote(c, p, t)
					}
				})
			}
			if env.rolloutNote != "" {
				ui.Row(c).Children(func() { appChip(c, p, env.rolloutNote, p.Warning) })
			}
		})
		ui.Box(c.Key("state")).Width(130).Shrink(0).Children(func() { small(c, strings.Join(state, " · "), p.Text2) })
		ui.Box(c.Key("by")).Grow(2).Basis(0).MinWidth(0).Children(func() { smallLines(c, appDeployedBy(env), p.Text2) })
		ui.Row(c.Key("verdict")).Gap(12).AlignItems(ui.Center).Justify(ui.End).Width(170).Shrink(0).Children(func() {
			if isViewed {
				return
			}
			if !notCompared {
				a.appVerdict(c, p, cmp, viewed)
			}
			if inlineLinkAccent(c, p, "Open") {
				a.switchAppInstance(env.appKey)
			}
		})
	})
}

func inlineLinkAccent(c *ui.Context, p *palette, label string) bool {
	l := ui.Text(c, label).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).SingleLine()
	if l.Hovered() {
		l.Underline()
	}
	return l.Clicked()
}

func appCodeRowKey(w appCodeWorkload) string {
	return w.ref.namespace + "/" + w.ref.group + "/" + w.ref.kind + "/" + w.ref.name
}

// appWorkloadGrid is WorkloadGrid: each workload's commit in each
// environment.
func (a *App) appWorkloadGrid(c *ui.Context, p *palette, envs []appCodeEnv, viewed *appCodeEnv, cmps []appEnvCmp) {
	rows := map[string]appCodeWorkload{}
	var keys []string
	put := func(w appCodeWorkload) {
		k := appCodeRowKey(w)
		if _, ok := rows[k]; !ok {
			rows[k] = w
			keys = append(keys, k)
		}
	}
	for _, w := range viewed.workloads {
		put(w)
	}
	paired := map[*appCodeWorkload]bool{}
	for _, cm := range cmps {
		for _, w := range cm.workloads {
			if w.viewed != nil && w.other != nil {
				paired[w.other] = true
			} else if w.viewed == nil && w.other != nil {
				put(*w.other)
			}
		}
	}
	if viewed.status == "unreadable" {
		for i := range envs {
			if envs[i].appKey == viewed.appKey {
				continue
			}
			for j := range envs[i].workloads {
				if !paired[&envs[i].workloads[j]] {
					put(envs[i].workloads[j])
				}
			}
		}
	}
	slices.SortFunc(keys, func(x, y string) int {
		a, b := rows[x], rows[y]
		return cmp.Or(strings.Compare(a.ref.name, b.ref.name), strings.Compare(a.ref.kind, b.ref.kind))
	})
	pairFor := func(cm *appEnvCmp, key string) *appWorkloadCmp {
		if cm == nil {
			return nil
		}
		for i := range cm.workloads {
			x := &cm.workloads[i]
			if (x.viewed != nil && appCodeRowKey(*x.viewed) == key) || (x.viewed == nil && x.other != nil && appCodeRowKey(*x.other) == key) {
				return x
			}
		}
		return nil
	}
	cmpOf := func(key string) *appEnvCmp {
		for i := range cmps {
			if cmps[i].env.appKey == key {
				return &cmps[i]
			}
		}
		return nil
	}
	openIn := func(env *appCodeEnv, ref appCodeRef) (string, func()) {
		if env.appKey == viewed.appKey {
			return "Open " + ref.name, func() { a.appSelectWorkloadRef(ref) }
		}
		return "Switch to " + env.env, func() { a.switchAppInstance(env.appKey) }
	}
	cell := func(env *appCodeEnv, key string, row appCodeWorkload) {
		var w *appCodeWorkload
		if env.appKey == viewed.appKey {
			for i := range viewed.workloads {
				if appCodeRowKey(viewed.workloads[i]) == key {
					w = &viewed.workloads[i]
				}
			}
		} else if pr := pairFor(cmpOf(env.appKey), key); pr != nil && pr.other != nil {
			w = pr.other
		} else {
			for i := range env.workloads {
				if appCodeRowKey(env.workloads[i]) == key {
					w = &env.workloads[i]
				}
			}
		}
		muted := func(ref *appCodeRef) {
			if ref == nil {
				small(c, "can't read", p.Text3)
				return
			}
			hint, open := openIn(env, *ref)
			appExplained(c, p, "can't read", []appReasonLine{{ref.name + " in " + env.env, "couldn't be read"}}, "", hint, open)
		}
		switch {
		case env.status == "unreadable":
			if w != nil {
				muted(&w.ref)
			} else {
				muted(nil)
			}
		case env.status == "loading":
			small(c, "Reading…", p.Text3)
		case w == nil:
			small(c, "—", p.Text3)
		case w.status == "unreadable":
			muted(&w.ref)
		case w.status == "loading":
			small(c, "Reading…", p.Text3)
		default:
			var commits []appCommit
			for _, ct := range w.containers {
				commits = append(commits, ct.commits...)
			}
			hint, open := openIn(env, w.ref)
			a.appCommits(c, p, commits, []appCodeWorkload{*w}, hint, open)
		}
	}
	verdictFor := func(key string) {
		vs := make([]*appWorkloadCmp, len(cmps))
		for i := range cmps {
			vs[i] = pairFor(&cmps[i], key)
		}
		type diff struct {
			env *appCodeEnv
			url string
		}
		var differing []diff
		for i, v := range vs {
			if v != nil && v.verdict == "differs" {
				differing = append(differing, diff{cmps[i].env, v.compareURL})
			}
		}
		if len(differing) > 0 {
			if len(cmps) == 1 {
				if differing[0].url != "" {
					if appLink(c, p, "differs · compare") {
						a.openLink(differing[0].url)
					}
				} else {
					small(c, "differs", p.Text3)
				}
				return
			}
			var names []string
			var linked []diff
			for _, d := range differing {
				names = append(names, d.env.env)
				if d.url != "" {
					linked = append(linked, d)
				}
			}
			ui.Row(c).GapX(4).Wrap().AlignItems(ui.Center).Children(func() {
				small(c, strings.Join(names, ", ")+" "+cond(len(differing) == 1, "differs", "differ"), p.Text3)
				for n, d := range linked {
					small(c, "·", p.Text3)
					if appLink(c.Key(d.env.appKey), p, cond(len(linked) == 1 && n == 0, "compare "+d.env.env, d.env.env)) {
						a.openLink(d.url)
					}
				}
			})
			return
		}
		if len(vs) > 0 && !slices.ContainsFunc(vs, func(v *appWorkloadCmp) bool { return v == nil || v.verdict != "same" }) {
			small(c, "same", p.Text3)
			return
		}
		if viewed.status == "loading" || slices.ContainsFunc(cmps, func(x appEnvCmp) bool { return x.env.status == "loading" }) {
			return
		}
		var lines []appReasonLine
		for i, v := range vs {
			switch {
			case v == nil && cmps[i].env.status == "unreadable":
				lines = append(lines, appReasonLine{cmps[i].env.env, "couldn't be read"})
			case v != nil && v.verdict == "unknown":
				lines = append(lines, appUnknownPairLines(*v, viewed, cmps[i].env)...)
			}
		}
		appExplained(c, p, "can't compare", lines, "Not every environment's code for this workload is known.", "", nil)
	}
	minW := float32(130 + 110*len(envs) + 190)
	ui.Column(c).Radius(6).Border(1, p.Border).Clip().MinWidth(0).Children(func() {
		appWideRows(c, minW, func() {
			ui.Row(c.Key("head")).PaddingY(6).Children(func() {
				head := func(s string, grow float32) {
					ui.Box(c).Grow(grow).Basis(0).MinWidth(0).PaddingX(12).Children(func() {
						ui.Text(c, strings.ToUpper(s)).FontSize(10).FontWeight(500).LetterSpacing(0.4).TextColor(p.Text3).SingleLine()
					})
				}
				head("Workload", 1)
				for _, e := range envs {
					head(e.env, 1)
				}
				head("", 1.7)
			})
			for _, k := range keys {
				w := rows[k]
				ui.Row(c.Key(k)).PaddingY(6).AlignItems(ui.Start).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
					col := func(key string, grow float32, body func()) {
						ui.Column(c.Key(key)).Grow(grow).Basis(0).MinWidth(0).PaddingX(12).AlignItems(ui.Start).Children(body)
					}
					col("name", 1, func() {
						if slices.ContainsFunc(viewed.workloads, func(x appCodeWorkload) bool { return appCodeRowKey(x) == k }) {
							if inlineLinkAccent(c, p, w.ref.name) {
								a.appSelectWorkloadRef(w.ref)
							}
						} else {
							ui.Text(c, w.ref.name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
						}
					})
					for i := range envs {
						col("e-"+envs[i].appKey, 1, func() { cell(&envs[i], k, w) })
					}
					col("verdict", 1.7, func() { verdictFor(k) })
				})
			}
		})
	})
}

// appCodeFact is AppCodeFact: the verified commits the viewed environment
// runs.
func (a *App) appCodeFact(c *ui.Context, p *palette, env *appCodeEnv) {
	if env == nil || env.status == "loading" || len(env.commits) == 0 {
		return
	}
	missing := appReasonLines(env.workloads, "", nil)
	partial := func() {
		if env.status != "partial" {
			return
		}
		text := "partly known"
		switch {
		case len(missing) == 1:
			text = missing[0].where + " not known"
		case len(missing) > 1:
			text = fmt.Sprintf("%d not known", len(missing))
		}
		small(c, "·", p.Text3)
		appExplained(c, p, text, missing, "Not every workload could be read.", "", nil)
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		if len(env.commits) == 1 {
			cm := env.commits[0]
			a.appCommitPill(c.Key("pill"), p, cm)
			repo := appRepoDisplayName(cm.repository)
			if since := appSinceOf(env.commits); !since.IsZero() {
				small(c, orDefault(repo, "since "+appAgo(since)), p.Text3).MinWidth(0).Shrink(1).
					Tooltip("since " + appAgo(since) + " (" + since.Local().Format("Jan 2, 2006 15:04:05") + ")")
			} else if repo != "" {
				small(c, repo, p.Text3).MinWidth(0).Shrink(1)
			}
			partial()
			return
		}
		var lines []string
		for _, w := range env.workloads {
			for _, ct := range w.containers {
				for _, cm := range ct.commits {
					if l := w.ref.name + " › " + ct.container + " " + appShortCommit(cm.revision); !slices.Contains(lines, l) {
						lines = append(lines, l)
					}
				}
			}
		}
		if len(env.commits) == 2 {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip(strings.Join(lines, "\n")).Children(func() {
				a.appCommitPill(c.Key("a"), p, env.commits[0])
				a.appCommitPill(c.Key("b"), p, env.commits[1])
			})
		} else {
			ui.Text(c, plural(len(env.commits), "commit", "commits")).Font(fontMono).FontSize(12).TextColor(p.Text).Underline().UnderlineOffset(2).
				Tooltip(strings.Join(lines, "\n"))
		}
		partial()
	})
}

// appWorkloadCommits is WorkloadCommits, for a table cell.
func (a *App) appWorkloadCommits(c *ui.Context, p *palette, w *appCodeWorkload) {
	switch {
	case w == nil:
		small(c, "—", p.Text3)
	case w.status == "loading":
		small(c, "Reading…", p.Text3)
	case w.status == "unreadable":
		small(c, "can't read", p.Text3)
	default:
		var commits []appCommit
		for _, ct := range w.containers {
			commits = append(commits, ct.commits...)
		}
		a.appCommits(c, p, commits, []appCodeWorkload{*w}, "", nil)
	}
}

// appCodeOf is the viewed environment's summary of one of its workloads.
func appCodeOf(env *appCodeEnv, w appWorkload) *appCodeWorkload {
	if env == nil {
		return nil
	}
	for i := range env.workloads {
		r := env.workloads[i].ref
		if r.kind == w.Kind && r.group == w.Group && r.namespace == w.Namespace && r.name == w.Name {
			return &env.workloads[i]
		}
	}
	return nil
}

// appGroupEnvTokens are the environments of the open application's group, which
// strip from workload names as the built-in ones do.
func appGroupEnvTokens(insts []appInstance) map[string]bool {
	out := map[string]bool{}
	for _, in := range insts {
		out[in.env] = true
	}
	return out
}
