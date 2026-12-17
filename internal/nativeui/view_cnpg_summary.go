package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/pkg/topology"
)

// cnpgOverviewState is what the Overview of any CloudNativePG object reads
// beyond the workspace.
type cnpgOverviewState struct {
	schedule loaded[cnpgsvc.CNPGScheduleCapabilitiesResponse]

	poolerRuntime loaded[cnpgsvc.CNPGPoolerRuntimeResponse]
	poolerCaps    loaded[cnpgsvc.CNPGPoolerCapabilitiesResponse]
	poolerState   loaded[cnpgsvc.CNPGPgBouncerStateResponse]

	// far is the workspace of the namespaces a Subscription's publisher lives
	// in, or of every namespace for what may be used from anywhere.
	far      loaded[cnpgWorkspace]
	farScope string
	// publisher is the runtime of the Cluster that keeps a subscription's slot.
	publisher    loaded[cnpgsvc.CNPGClusterRuntimeResponse]
	publisherKey string
}

// cnpgSummary leads the Overview of a CloudNativePG object with the
// workspace's reading of it.
func (a *App) cnpgSummary(c *ui.Context, p *palette, d *detailState) {
	if !isCNPG(d.item) || !d.loaded || d.read.Resource == nil {
		return
	}
	if d.full && d.tab != tabOverview {
		return
	}
	o := d.pg()
	ui.Column(c.Key("cnpg-summary")).Gap(16).MinWidth(0).Children(func() {
		switch {
		case isCNPGCluster(d.item):
			a.pgHAClusterSummary(c, p, d)
		case o.loading && !o.loaded:
			small(c, "Loading summary…", p.Text3)
		default:
			a.pgHAObjectSummary(c, p, d)
		}
	})
}

// cnpgOwnsDiagnosis says the summary already presents the object's issues.
func cnpgOwnsDiagnosis(d *detailState) bool {
	return isCNPG(d.item) && d.cnpg != nil && d.cnpg.loaded && (!isCNPGCluster(d.item) || d.cnpg.row != nil)
}

func (a *App) cnpgClusterOverview(c *ui.Context, p *palette, d *detailState) {
	cnpgScroll(c, func() {
		a.cnpgSummary(c, p, d)
		a.pgHAConditions(c.Key("conditions"), p, d)
		a.objectFactsEnd(c, d)
	})
}

// pgHAConditions are the operator's own conditions, folded.
func (a *App) pgHAConditions(c *ui.Context, p *palette, d *detailState) {
	cnpgCard(c, p, "", nil, func() {
		a.pgHAConditionsFold(c, p, d, "cnpg-conditions", "Operator conditions", "The operator has not reported status.conditions.", list(d.read.Resource, "status", "conditions"))
	})
}

func (a *App) pgHAConditionsFold(c *ui.Context, p *palette, d *detailState, key, title, empty string, conds []map[string]any) {
	summary := "No conditions reported"
	if len(conds) > 0 {
		summary = fmt.Sprintf("%d reported · status.conditions", len(conds))
	}
	a.pgHAFold(c, p, d, key, title, summary, false, func() {
		if len(conds) == 0 {
			small(c, empty, p.Text3)
			return
		}
		a.pgHAConditionRows(c, p, conds)
	})
}

func (a *App) pgHAConditionRows(c *ui.Context, p *palette, conds []map[string]any) {
	for i, x := range conds {
		ui.Row(c.Key(i)).Gap(16).AlignItems(ui.Start).MinWidth(0).Children(func() {
			ui.Row(c).Width(240).Shrink(0).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
				small(c, str(x, "type"), p.Text3).FontSize(13)
				webBadge(c, orDefault(str(x, "status"), "Unknown"), ToneNeutral)
			})
			ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
				last := pgFaint("Not reported")
				if t := parseTime(str(x, "lastTransitionTime")); !t.IsZero() {
					last = pgHARun{Text: ago(t), Shade: shadeFaint, Tip: str(x, "lastTransitionTime")}
				}
				for j, l := range []pgHALine{
					pgLine(pgDim("Reason: " + orDefault(str(x, "reason"), "Not reported"))),
					pgLine(pgDim(orDefault(str(x, "message"), "No message reported"))),
					pgLine(pgFaint("Last transition: "), last),
				} {
					l.Small = true
					a.pgHADrawLine(c.Key(j), p, l)
				}
			})
		})
	}
}

// ---- Shared: problems and verdicts

func cnpgSeverityTone(s cnpgSeverity) Tone {
	switch s {
	case cnpgCritical:
		return ToneUnhealthy
	case cnpgWarning:
		return ToneDegraded
	}
	return ToneNeutral
}

// cnpgProblemOrigin is where a problem's evidence comes from.
func cnpgProblemOrigin(x cnpgProblem) (label, detail string) {
	switch x.Source {
	case cnpgFromAudit:
		return "Best-practice check", x.SourceDetail
	case cnpgFromMeasurement:
		return cond(x.MeasuredBy != "", "Measured by "+x.MeasuredBy, "Measured"), x.SourceDetail
	}
	return orDefault(x.Origin, "Detected by Radar"), x.OriginDetail
}

// cnpgProblemMeta is the line under a problem: its subject unless that is the
// Cluster or the page's own object, its origin, the way to Issues, and what
// the caller adds.
func (a *App) cnpgProblemMeta(c *ui.Context, p *palette, x cnpgProblem, self bool, more func()) {
	ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).MinWidth(0).MarginTop(4).Children(func() {
		if x.Subject.Name != "" && !self && x.Subject.Kind != "Cluster" {
			l := pgLine(pgFaint(x.Subject.Kind+" "), pgTo(x.Subject.Kind, x.Subject.Group, x.Subject.Namespace, x.Subject.Name, ""))
			if n := len(x.Also); n > 0 {
				names := make([]string, n)
				for i, s := range x.Also {
					names[i] = x.Subject.Kind + " " + s
				}
				l.Runs = append(l.Runs, pgHARun{Text: fmt.Sprintf(" and %d more", n), Shade: shadeFaint, Tip: strings.Join(names, "\n")})
			}
			l.Small = true
			a.pgHADrawLine(c.Key("subject"), p, l)
		}
		label, detail := cnpgProblemOrigin(x)
		o := small(c.Key("origin"), label, p.Text3)
		if detail != "" {
			o.Tooltip(detail)
		}
		if x.Source == cnpgFromIssue && pgHALink(c.Key("issue"), p, "See in Issues →") {
			id := strings.TrimSuffix(x.ID, ":"+x.Subject.Kind+"/"+x.Subject.Name)
			if strings.HasPrefix(x.ID, "backups-failed:") {
				id = ""
			}
			if id == "" {
				a.setKind(pageIssues)
			} else {
				a.openIssue(id)
			}
		}
		if more != nil {
			more()
		}
	})
}

// pgHALink is a small link at the end of a line.
func pgHALink(c *ui.Context, p *palette, label string) bool {
	l := ui.Text(c, label).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).SingleLine().Shrink(0)
	if l.Hovered() {
		l.Underline()
	}
	return l.Clicked()
}

// pgHAProblemDetail words the scheduler's message, with the original one fold
// away.
func (a *App) pgHAProblemDetail(c *ui.Context, p *palette, x cnpgProblem) {
	if x.Detail == "" {
		return
	}
	text, raw := x.Detail, x.Origin == "Kubernetes scheduler"
	if raw {
		text = pgScreenSchedulerCause(text)
	}
	ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
	if raw {
		pgScreenFold(a.pgScreens(), c, p, "problem-scheduler:"+x.ID, "Scheduler message", func() {
			ui.Text(c, x.Detail).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		})
	}
}

func (a *App) cnpgProblemCallout(c *ui.Context, p *palette, x cnpgProblem, self bool, more func()) {
	tone := cnpgSeverityTone(x.Severity)
	ink := cond(tone == ToneNeutral, p.Text2, toneInk(p, tone))
	ui.Row(c).Gap(10).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Icon(c, cond(tone == ToneNeutral, lucide.Info(), lucide.TriangleAlert())).FontSize(16).TextColor(ink).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, x.Title).FontSize(14).FontWeight(500).TextColor(ink).Wrap().MinWidth(0).Selectable()
			a.pgHAProblemDetail(c, p, x)
			a.cnpgProblemMeta(c, p, x, self, more)
		})
	})
}

// cnpgProblemList leads with the first problem and opens the others in place.
// cluster is the Cluster the list is about; key names the list where a page
// has several.
func (a *App) cnpgProblemList(c *ui.Context, p *palette, problems []cnpgProblem, cluster string, key string) {
	if len(problems) == 0 {
		return
	}
	d := a.detail
	path := "cnpg-problems/" + cluster + "/" + key
	rest := problems[1:]
	// Away from an object's page there is nowhere to keep the fold.
	open := d == nil || d.open[path]
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		a.cnpgProblemCallout(c.Key("top"), p, problems[0], false, func() {
			if len(rest) > 0 && d != nil && pgHALink(c.Key("more"), p, cond(open, "Hide", fmt.Sprintf("+%d more", len(rest)))) {
				d.flip(path)
			}
		})
		if len(rest) == 0 || !open {
			return
		}
		ui.Column(c.Key("rest")).Gap(10).Padding(12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
			for _, x := range rest {
				ui.Column(c.Key(x.ID)).MinWidth(0).Children(func() {
					tone := cnpgSeverityTone(x.Severity)
					ui.Text(c, x.Title).FontSize(13).FontWeight(500).TextColor(cond(tone == ToneNeutral, p.Text, toneInk(p, tone))).Wrap().MinWidth(0).Selectable()
					a.pgHAProblemDetail(c, p, x)
					a.cnpgProblemMeta(c, p, x, false, nil)
				})
			}
		})
	})
}

// cnpgVerdict is the verdict behind a tab's mark, as the tab's first line:
// nothing when the dimension is fine.
func (a *App) cnpgVerdict(c *ui.Context, p *palette, d *detailState, id cnpgDimensionID) {
	a.pgHAVerdict(c, p, d, id, false)
}

func (a *App) pgHAVerdict(c *ui.Context, p *palette, d *detailState, id cnpgDimensionID, always bool) {
	dim, ok := d.pg().dimension(id)
	if !ok || !always && !dim.marked() {
		return
	}
	a.pgHADrawLine(c, p, pgHALine{Dot: &dim.fact, Runs: []pgHARun{
		pgDim(dim.Label + "  "), {Text: dim.Text, Shade: pgHAShadeOf(dim.fact)}, pgFaint(cond(dim.Source != "", "  "+dim.Source, ""))}})
}

// ---- The Cluster's summary

func (a *App) pgHAClusterSummary(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	r := o.row
	if r == nil {
		switch {
		case !o.loaded && o.err == nil:
			small(c, "Loading summary…", p.Text3)
		default:
			text := "The CloudNativePG workspace summary could not be read. "
			if o.err != nil {
				text = "The CloudNativePG summary could not be loaded: " + sentence(o.err.Error()) + " "
			}
			ui.Text(c, text+cond(d.full, "Configuration shows the declared settings; Operator conditions are below. YAML holds the full object.",
				"Spec & status still shows the object’s fields.")).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		}
		return
	}
	pgHARefreshFailed(c, p, o.runtime, parseTime(o.runtime.data.SampledAt))
	pgHARefreshFailed(c, p, o.ha, parseTime(o.ha.data.SampledAt))
	if !d.full {
		a.cnpgOperatorBanner(c, p, &o.cnpgSource, []string{d.namespace})
	}
	a.cnpgMaintenanceBanner(c.Key("maintenance"), p, d)
	if dig(r.Cluster.Object, "spec", "bootstrap", "recovery") != nil {
		a.cnpgRestoreProgress(c.Key("restore"), p, d)
	}
	a.cnpgProblemList(c.Key("problems"), p, r.Problems, r.Name, "overview")
	a.pgHABlocks(c, p, d.full, a.pgHAClusterBlocks(o, func(tab string) {
		if d.full {
			a.setTab(tab)
		} else {
			a.openFull(tab)
		}
	}))
}

// pgHARefreshFailed says what is shown is from an earlier read.
func pgHARefreshFailed[T any](c *ui.Context, p *palette, l loaded[T], at time.Time) {
	if l.err == nil || !l.ok {
		return
	}
	reason := l.err.Error()
	if r := []rune(reason); len(r) > 160 {
		reason = string(r[:160]) + "…"
	}
	text := "Last refresh failed: " + reason
	if !at.IsZero() {
		text += " · showing data from " + ago(at)
	}
	ui.Text(c, text).FontSize(12).TextColor(p.Warning).Wrap().MinWidth(0).Selectable()
}

func (a *App) pgHAClusterBlocks(o *cnpgObject, open func(tab string)) []pgHABlock {
	r := o.row
	ns := r.Namespace
	obj := r.Cluster.Object

	var glance []pgHARow
	for _, dim := range o.dims {
		f := dim.fact
		tab := cnpgDimensionTab(dim.ID)
		row := pgRow(dim.Label, pgHALine{Dot: &f, Runs: []pgHARun{{Text: f.Text, Shade: pgHAShadeOf(f)},
			pgTxt("  "), pgDo(cnpgTabLabels[tab]+" →", func() { open(tab) })}})
		if f.Source != "" {
			row.Lines = append(row.Lines, pgNote(f.Source))
		}
		glance = append(glance, row)
	}

	instances := pgHARow{Label: "Instances", Lines: pgHAReady(r)}
	if primary := r.currentPrimary(); primary != "" {
		if r.PrimaryConflict == "" {
			l := &instances.Lines[0]
			l.Runs = append(l.Runs, pgDim(" · primary "), pgHARun{Text: primary, Mono: true, Shade: shadeDim})
		} else {
			instances.Lines = append(instances.Lines, pgHALine{Small: true, Runs: []pgHARun{pgWarn("CNPG status says primary "), {Text: primary, Mono: true, Shade: shadeWarn},
				pgWarn("; the Pod labelled primary is "), {Text: r.PrimaryConflict, Mono: true, Shade: shadeWarn}, pgWarn(". Status may be stale, or a failover is under way.")}})
		}
	}
	if len(r.Pods) > 0 {
		instances.Draw = func(c *ui.Context) { a.pgHAInstancePills(c, a.pal(), ns, r.Pods) }
	}

	phase := str(obj, "status", "phase")
	says := "reported by CNPG"
	for _, x := range r.Problems {
		if x.Severity != cnpgPosture {
			says = "reported by CNPG · Radar findings above are separate"
		}
	}
	controller := pgHARow{Label: "Controller phase", Draw: func(c *ui.Context) {
		p := a.pal()
		ui.Column(c).Gap(4).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				webBadge(c, orDefault(phase, "Not reported"), ToneNeutral).Shrink(1).MinWidth(0).Tooltip(orDefault(phase, "CloudNativePG has not reported status.phase"))
				small(c, says, p.Text3)
				if (r.Status.Tone == ToneUnhealthy || r.Status.Tone == ToneDegraded) && pgHALink(c.Key("operator"), p, "Operator and plugins →") {
					a.cnpgScreen(cnpgTabOperator)
				}
			})
			if text := pgHABlockedText(obj); text != "" {
				ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			}
		})
	}}
	glance = append(glance, instances, controller)
	if f, rows := pgHABaseBackups(o.rt()); f != nil {
		row := pgFactRow("Standby cloning", *f)
		if len(rows) > 1 {
			row.Lines = nil
			for _, b := range rows {
				row.Lines = append(row.Lines, pgLine(pgTxt(pgHABaseBackupText(b))))
			}
			row.Lines = append(row.Lines, pgNote(f.Source))
		}
		glance = append(glance, row)
	}

	var about []pgHARow
	if r.Replica {
		l := pgLine(pgTxt("Follows "), pgTxt("an external primary"))
		if r.ReplicaSource != "" {
			l.Runs[1] = pgMono(r.ReplicaSource)
		}
		about = append(about, pgRow("Replica cluster", l))
	}
	version := pgLine(pgTxt(orDefault(r.PGVersion, "Unknown")))
	if name := str(obj, "spec", "imageCatalogRef", "name"); name != "" {
		kind := cond(str(obj, "spec", "imageCatalogRef", "kind") == "ClusterImageCatalog", "ClusterImageCatalog", "ImageCatalog")
		version.Runs = append(version.Runs, pgDim(" · "), pgTo(kind, cnpgGroup, cond(kind == "ClusterImageCatalog", "", ns), name, name))
	}
	about = append(about, pgRow("PostgreSQL", version), pgRow("Declarations", pgFactLine(r.Declarations)))
	poolers := pgLine()
	for i, name := range r.Poolers {
		if i > 0 {
			poolers.Runs = append(poolers.Runs, pgTxt("   "))
		}
		poolers.Runs = append(poolers.Runs, pgTo("Pooler", cnpgGroup, ns, name, ""))
	}
	if len(r.Poolers) == 0 {
		poolers.Runs = []pgHARun{cond(r.PoolersKnown, pgDim("None"), pgFaint("No access to Poolers"))}
	}
	about = append(about, pgRow("Poolers", poolers))
	if l, ok := pgHAManagedBy(r.ManagedBy); ok {
		about = append(about, pgRow("Declared in", l))
	}
	return []pgHABlock{{Title: "At a glance", Rows: glance}, {Title: "About", Rows: about}}
}

// pgHAReady is the ready count: CNPG's, or the Pods' own when its status
// claims more than they show.
func pgHAReady(r *cnpgFleetRow) []pgHALine {
	desired := "–"
	if r.Desired != nil {
		desired = fmt.Sprint(*r.Desired)
	}
	switch {
	case r.Ready == nil:
		out := []pgHALine{pgLine(pgTxt("Not reported by the operator"))}
		if r.PodReady != nil {
			text := fmt.Sprintf("%s of %s instance Pods ready", fmt.Sprint(r.PodReady[0]), desired)
			if r.Desired == nil {
				text = plural(r.PodReady[0], "instance Pod ready", "instance Pods ready")
			}
			out = append(out, pgHALine{Small: true, Runs: []pgHARun{pgDim(text)}})
		}
		return out
	case r.Contradicted && r.PodReady != nil:
		text, tone, note := r.readyText()
		shade := pgHAShadeOf(fact{Tone: tone})
		return []pgHALine{pgLine(pgHARun{Text: text + " Pods ready", Shade: shade, Tip: note}, pgHARun{Text: fmt.Sprintf("  status says %d", *r.Ready), Shade: shadeWarn, Tip: note})}
	}
	return []pgHALine{pgLine(pgTxt(fmt.Sprintf("%d/%s ready", *r.Ready, desired)))}
}

func (a *App) pgHAInstancePills(c *ui.Context, p *palette, ns string, pods []cnpgInstance) {
	ui.Row(c).Gap(6).Wrap().MarginTop(4).MinWidth(0).Children(func() {
		for _, pod := range pods {
			f := fact{Unknown: pod.Ready == nil}
			readiness := "Pod readiness unknown"
			if pod.Ready != nil {
				f.Tone = cond(*pod.Ready, ToneHealthy, ToneUnhealthy)
				readiness = cond(*pod.Ready, "Pod ready", "Pod not ready")
			}
			role, letter := "Role unknown", "?"
			switch pod.Role {
			case "primary":
				role, letter = "Primary", "P"
			case "replica":
				role, letter = "Replica", "R"
			}
			tip := pod.Name + " · " + role + " · " + readiness
			if pod.Node != "" {
				tip += " · " + pod.Node
			}
			b := ui.ButtonBase(c.Key(pod.Name)).Row().Gap(6).Padding(2, 8).Radius(6).Border(1, p.Border).Background(p.Base).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
			if b.Hovered() {
				b.Border(1, p.Accent)
			}
			b.Children(func() {
				cnpgDot(c, p, f)
				mono(c, pod.Name, p.Text)
				small(c, letter, p.Text3)
			})
			if b.Clicked() {
				a.openRef("Pod", "", ns, pod.Name)
			}
		}
	})
}

// pgHABlockedText is what a phase the operator cannot get past means.
func pgHABlockedText(obj map[string]any) string {
	s := pgBlocked(obj)
	if s.Alert == nil {
		return ""
	}
	phase := str(obj, "status", "phase")
	text := strings.TrimPrefix(s.Alert.Text, phase+". ")
	if l := cnpgPhaseTerminal[phase]; l == "Unknown Plugin" || l == "Plugin Error" {
		var names []string
		for _, x := range list(obj, "spec", "plugins") {
			if n := str(x, "name"); n != "" {
				names = append(names, n)
			}
		}
		text += " Plugins this cluster uses: " + orDefault(strings.Join(names, ", "), "none listed") + ". The Operator view shows whether each is running and when it last restarted."
	}
	return text
}

// pgHAManagedBy names the GitOps object that manages a resource; another kind
// of manager is not one.
func pgHAManagedBy(m *topology.ResourceRef) (pgHALine, bool) {
	if m == nil {
		return pgHALine{}, false
	}
	label := ""
	switch {
	case m.Kind == "Application" && m.Group == "argoproj.io":
		label = "Argo CD application "
	case m.Kind == "HelmRelease" && m.Group == "helm.toolkit.fluxcd.io":
		label = "Flux HelmRelease "
	case m.Kind == "Kustomization" && m.Group == "kustomize.toolkit.fluxcd.io":
		label = "Flux Kustomization "
	default:
		return pgHALine{}, false
	}
	if m.Namespace == "" {
		return pgLine(pgTxt(label), pgMono(m.Name)), true
	}
	to := pgTo(m.Kind, m.Group, m.Namespace, m.Name, m.Namespace+"/"+m.Name)
	to.Mono = true
	return pgLine(pgTxt(label), to), true
}

// ---- Base backups

func pgHABaseBackupText(b cnpgsvc.CNPGBaseBackupStatus) string {
	who := "for " + b.ApplicationName
	if b.Instance != "" {
		who = "to new instance " + b.Instance
	}
	done := float64(b.StreamedBytes)
	progress := cnpgBytes(done) + " streamed, total not estimated yet"
	if b.TotalBytes != nil && *b.TotalBytes > 0 {
		total := float64(*b.TotalBytes)
		progress = fmt.Sprintf("%s of %s (%.0f %%)", cnpgBytes(done), cnpgBytes(total), min(100, done/total*100))
	}
	return "Base backup " + who + ": " + b.Phase + ", " + progress
}

// pgHABaseBackups is nil when the primary's report was not read, so the
// Overview leaves the fact out rather than claiming none runs.
func pgHABaseBackups(rt *cnpgsvc.CNPGClusterRuntimeResponse) (*fact, []cnpgsvc.CNPGBaseBackupStatus) {
	if rt == nil || rt.Permission.Proxy == "denied" {
		return nil, nil
	}
	primary := cnpgPrimaryOf(rt)
	if !answered(primary) || primary.Status.BaseBackups == nil {
		return nil, nil
	}
	rows := primary.Status.BaseBackups
	f := fact{Text: "None running", Source: "pg_basebackup on the primary, joining instances only"}
	switch len(rows) {
	case 0:
	case 1:
		f.Text = pgHABaseBackupText(rows[0])
	default:
		f.Text = fmt.Sprintf("%d base backups running", len(rows))
	}
	return &f, rows
}
