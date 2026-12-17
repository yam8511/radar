package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/internal/integration"
)

var cnpgProblemCategories = []struct{ ID, Label string }{
	{"availability", "Availability"}, {"protection", "Backups"}, {"declarations", "Declarations"}, {"pooling", "Pooling"},
}

// cnpgMaxPills instances fit the Cluster column; the rest are counted.
const cnpgMaxPills = 5

// pgScreenClustersSub is the Clusters screen's subtitle. Counts over kinds Radar
// did not fully read are floors.
func pgScreenClustersSub(f *cnpgFleet, context string) string {
	n := len(f.Rows)
	total := cond(slices.Contains(f.Incomplete, "clusters"), "≥", "") + fmt.Sprint(n)
	attention := pgLowerCount(f.Attention, len(f.Incomplete) > 0, "")
	s := total + " PostgreSQL " + pluralWordN(n, "cluster", "clusters") + " · "
	if attention == "" {
		s += "Needs attention: unknown"
	} else {
		s += attention + " need attention"
	}
	if context != "" {
		s += " · " + context
	}
	return s
}

// pgScreenClustersEmpty says why no cluster shows.
func pgScreenClustersEmpty(cov *integration.KindCoverage, namespaces []string, context string) (title, detail string) {
	state := "notInstalled"
	if cov != nil {
		state = cov.State
	}
	switch state {
	case integration.KindCoverageDenied:
		return "No access to PostgreSQL clusters", "Your identity cannot list CloudNativePG Clusters. Other CloudNativePG kinds may still be browsable under Resource kinds."
	case integration.KindCoverageSyncing:
		return "Loading PostgreSQL clusters", "Radar is still syncing CloudNativePG Clusters from the API server."
	case integration.KindCoverageError:
		return "PostgreSQL clusters could not be read", "Reading CloudNativePG Clusters failed; see the Radar server log."
	case integration.KindCoveragePartial, integration.KindCoverageUncached:
		return "No visible PostgreSQL clusters", pgCoverageEmpty(cov, "PostgreSQL clusters")
	}
	if len(namespaces) > 0 {
		return "No PostgreSQL clusters in the selected namespaces",
			"None in " + strings.Join(namespaces, ", ") + " in " + context + ". Clear the namespace filter to see the whole cluster."
	}
	return "No PostgreSQL clusters in " + context, "The CloudNativePG CRDs are installed. Clusters, backups and declarations appear here once they exist."
}

// pgScreenRowStatus is a cluster's status dot and the sentence behind it: problems
// decide it first, then the operator's phase, and a phase Radar cannot read
// stays unknown.
func pgScreenRowStatus(r *cnpgFleetRow) fact {
	phase := "CNPG phase: " + orDefault(r.Status.Text, "not reported")
	var lead *cnpgProblem
	for i := range r.Problems {
		if p := &r.Problems[i]; p.Severity != cnpgPosture && (lead == nil || p.Severity == cnpgCritical && lead.Severity != cnpgCritical) {
			lead = p
		}
	}
	if r.Attention && lead != nil {
		f := fact{Text: "Needs attention: " + lead.Title, Tone: ToneDegraded}
		if lead.Severity == cnpgCritical {
			f = fact{Text: "Critical: " + lead.Title, Tone: ToneUnhealthy}
		}
		if more := len(r.Problems) - 1; more > 0 {
			f.Text += fmt.Sprintf(" (+%d more)", more)
		}
		return f
	}
	f := fact{Tone: r.Status.Tone, Unknown: r.Status.Unknown}
	switch {
	case f.Unknown:
		f.Text = "Status unknown · " + phase
	case f.Tone == ToneHealthy || f.Tone == ToneNeutral:
		f.Text = "No concerns detected in what Radar read · " + phase
	default:
		f.Text = "No concerns detected, but the cluster is not healthy · " + phase
	}
	return f
}

func pgScreenPillLabel(i cnpgInstance) string {
	role := map[string]string{"primary": "primary", "replica": "replica (standby)"}[i.Role]
	ready := "Pod readiness unknown"
	if i.Ready != nil {
		ready = cond(*i.Ready, "Pod ready", "Pod not ready")
	}
	return i.Name + " · " + orDefault(role, "role unknown") + " · " + ready
}

func pgScreenPills(pods []cnpgInstance, most int) (shown, hidden []cnpgInstance) {
	if len(pods) <= most {
		return pods, nil
	}
	return pods[:most-1], pods[most-1:]
}

// pgScreenReadyLine is the ready count of a fleet row: CNPG's own count, or the
// Pods' where the status claims more than they show.
func pgScreenReadyLine(r *cnpgFleetRow) (text, pods, note string, tone Tone) {
	if r.Ready != nil {
		text, tone, note = r.readyText()
		if note != "" {
			text += " Pods"
		}
		return text, "", note, tone
	}
	if r.PodReady != nil {
		n := r.PodReady[0]
		pods = fmt.Sprintf("%d instance %s ready", n, pluralWordN(n, "Pod", "Pods"))
		if r.Desired != nil {
			pods = fmt.Sprintf("%d of %d instance Pods ready", n, *r.Desired)
		}
	}
	return "Not reported by the operator", pods, "", ToneNeutral
}

// pgScreenStorageUnmeasured is the one reason no cluster's volume usage is measured,
// when that is so; the column then says it once.
func pgScreenStorageUnmeasured(rows []cnpgFleetRow) string {
	reason := ""
	for i, r := range rows {
		if r.Disk == nil || !r.Disk.Unknown {
			return ""
		}
		s := orDefault(r.Disk.Source, r.Disk.Text)
		s = strings.ReplaceAll(strings.ReplaceAll(s, "this cluster's", "their"), "this cluster", "them")
		if i == 0 {
			reason = s
		} else if s != reason {
			return "no measurement"
		}
	}
	if len(rows) == 0 {
		return ""
	}
	return orDefault(reason, "no measurement")
}

// pgScreenStorageFact is the Storage cell: the assessment the Cluster page's
// Storage tab carries.
func pgScreenStorageFact(r *cnpgFleetRow) fact {
	for _, d := range cnpgDimensions(r, nil, nil, nil) {
		if d.ID == cnpgStoring {
			return fact{Text: d.Text, Tone: d.Tone, Source: d.Source, Unknown: d.Unknown}
		}
	}
	if r.Disk != nil {
		return *r.Disk
	}
	return fact{Text: "Not measured", Unknown: true}
}

// pgScreenProblemTip names what measured a measured problem, so a match by name
// stays qualified here.
func pgScreenProblemTip(p *cnpgProblem) string {
	if p.Source == cnpgFromMeasurement && p.MeasuredBy != "" {
		return p.Title + " (measured by " + p.MeasuredBy + ")"
	}
	return p.Title
}

func pgScreenHeadline(r *cnpgFleetRow) (top *cnpgProblem, others []*cnpgProblem) {
	for i := range r.Problems {
		if r.Problems[i].Severity != cnpgPosture {
			top = &r.Problems[i]
			break
		}
	}
	if top == nil && len(r.Problems) > 0 {
		top = &r.Problems[0]
	}
	for i := range r.Problems {
		if p := &r.Problems[i]; p != top {
			others = append(others, p)
		}
	}
	return top, others
}

func pgScreenSeverityFact(s cnpgSeverity) fact {
	return fact{Tone: map[cnpgSeverity]Tone{cnpgCritical: ToneUnhealthy, cnpgWarning: ToneDegraded, cnpgPosture: ToneNeutral}[s]}
}

func (v *cnpgView) pgScreenClusterRows() []cnpgFleetRow {
	rows := v.shownRows()
	if cat := v.screens.category; cat != "" {
		rows = slices.DeleteFunc(rows, func(r cnpgFleetRow) bool { return !r.Categories[cat] })
	}
	return rows
}

func (a *App) pgScreenClustersScreen(c *ui.Context, p *palette) {
	v := a.cnpg
	f := &v.fleet
	s := a.pgScreens()
	if len(f.Rows) == 0 {
		ns := a.selectedNamespaces()
		title, detail := pgScreenClustersEmpty(covOf(v.data.Coverage, "clusters"), ns, a.context)
		var clear func()
		if len(ns) > 0 {
			clear = func() {
				if pgScreenLink(c, p, "Clear namespace filter") {
					a.setNamespaces(nil)
				}
			}
		}
		pgScreenEmpty(c, p, title, detail, clear)
		return
	}
	clustersPartial, partial := slices.Contains(f.Incomplete, "clusters"), len(f.Incomplete) > 0
	pgScreenBody(c, func() {
		a.pgScreenCoverage(c, p, &v.cnpgSource, []string{"clusters", "pods", "backups", "scheduledBackups", "objectStores", "poolers", "databases", "databaseRoles", "publications", "subscriptions"}, "", true)
		a.cnpgOperatorBanner(c, p, &v.cnpgSource, f.namespaces())
		ui.Row(c.Key("posture")).Gap(8).Wrap().Shrink(0).Label("Backup and availability configuration").Children(func() {
			for _, pc := range cnpgPostureChecks {
				n := f.Posture[pc.Filter]
				on := v.posture == pc.Filter
				text := pgLowerCount(n, clustersPartial, "–")
				aria := pc.Label + " " + cond(text == "–", "unknown", text)
				if pgScreenPill(c.Key(pc.Filter), p, pc.Label, text, aria, on, n == 0 && !on) {
					v.posture = cond(on, "", pc.Filter)
				}
			}
		})
		ui.Row(c.Key("filters")).Gap(8).AlignItems(ui.Center).Wrap().Shrink(0).Children(func() {
			sel := cond(v.attention, 1, 0)
			if a.segments(c.Key("seg"), []string{"All clusters", "Needs attention"},
				[]string{cond(clustersPartial, "≥", "") + fmt.Sprint(len(f.Rows)), pgLowerCount(f.Attention, partial, "Unknown")}, &sel) {
				v.attention = sel == 1
			}
			for _, k := range cnpgProblemCategories {
				n := f.Counts[k.ID]
				if n == 0 {
					continue
				}
				on := s.category == k.ID
				text := cond(partial, "≥", "") + fmt.Sprint(n)
				if pgScreenPill(c.Key("cat:"+k.ID), p, k.Label, text, k.Label+" "+text, on, false) {
					s.category = cond(on, "", k.ID)
				}
			}
			ui.Box(c.Key("gap")).Grow(1)
			ui.Box(c.Key("search")).Width(224).Children(func() {
				field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: "Filter clusters…"})
			})
		})
		var chips []pgScreenChip
		for _, k := range cnpgProblemCategories {
			if k.ID == s.category {
				chips = append(chips, pgScreenChip{"Problem: " + k.Label, func() { s.category = "" }})
			}
		}
		for _, pc := range cnpgPostureChecks {
			if pc.Filter == v.posture {
				chips = append(chips, pgScreenChip{"Posture: " + pc.Label, func() { v.posture = "" }})
			}
		}
		if v.query != "" {
			chips = append(chips, pgScreenChip{"Search: " + v.query, func() { v.query = "" }})
		}
		a.pgScreenChips(c, p, chips)
		unmeasured := pgScreenStorageUnmeasured(f.Rows)
		if unmeasured != "" {
			pgScreenSub(c.Key("unmeasured"), p, "Storage: volume usage is not measured for any cluster here ("+unmeasured+
				"). Retained WAL and resize state are on each cluster’s Storage tab.")
		}
		rows := v.pgScreenClusterRows()
		if len(rows) == 0 {
			text := "No clusters match these filters."
			if v.attention && s.category == "" && v.query == "" && v.posture == "" {
				text = cond(partial, "No attention findings in the readable data; other data was not read.", "No clusters need attention.")
			}
			ui.Row(c.Key("none")).Gap(6).Wrap().Padding(22, 16).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
				ui.Text(c, text).FontSize(14).TextColor(p.Text3)
				if pgScreenLink(c, p, "Show all clusters") {
					v.attention, v.posture, v.query, s.category = false, "", "", ""
				}
			})
			return
		}
		out := make([]pgScreenRow, len(rows))
		for i := range rows {
			r := &rows[i]
			out[i] = pgScreenRow{key: r.Namespace + "/" + r.Name, label: r.Name, active: a.pgScreenInspected("Cluster", cnpgGroup, r.Namespace, r.Name),
				open: func() { a.openRef("Cluster", cnpgGroup, r.Namespace, r.Name) },
				cells: []func(){
					func() { a.pgScreenClusterCell(c, p, r) },
					func() { pgScreenFact(c, p, r.Replication) },
					func() { pgScreenStorageCell(c, p, r, unmeasured != "") },
					func() { pgScreenFact(c, p, r.Protection) },
					func() { a.pgScreenAttentionCell(c, p, r) },
					func() { a.pgScreenClusterActions(c, p, r) },
				}}
		}
		pgScreenTable(c.Key("clusters"), p, 780, []pgScreenCol{
			{title: "Cluster", share: 24}, {title: "Replication", share: 18}, {title: "Storage", share: 14}, {title: "Backups", share: 16},
			{title: "Needs attention", share: 18}, {width: 124},
		}, out)
	})
}

func (a *App) pgScreenClusterCell(c *ui.Context, p *palette, r *cnpgFleetRow) {
	status := pgScreenRowStatus(r)
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).FillWidth().Children(func() {
		ui.Box(c).PaddingTop(6).Shrink(0).Label(status.Text).Children(func() { cnpgDot(c, p, status) }).Tooltip(status.Text)
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
			ui.Text(c, r.Name).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0).MaxLines(2).Tooltip(r.Name)
			a.pgScreenOperation(c, p, r)
			ui.Row(c.Key("ns")).MinWidth(0).MaxWidthPercent(100).Children(func() {
				small(c, r.Namespace, p.Text3).MinWidth(0).Shrink(1).Tooltip("Namespace " + r.Namespace)
				if r.PGVersion != "" {
					small(c, "  ·  PG "+r.PGVersion, p.Text3).Shrink(0).Tooltip("PostgreSQL version")
				}
			})
			text, pods, note, tone := pgScreenReadyLine(r)
			t := ui.Text(c.Key("ready"), text).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0)
			if note != "" {
				t.DottedUnderline().UnderlineOffset(2).TextColor(toneInk(p, tone)).Tooltip(note)
			}
			if pods != "" {
				ui.Text(c.Key("pods"), pods).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
			}
			pgScreenInstancePills(c, p, r)
		})
	})
}

func pgScreenInstancePills(c *ui.Context, p *palette, r *cnpgFleetRow) {
	if len(r.Pods) == 0 {
		return
	}
	shown, hidden := pgScreenPills(r.Pods, cnpgMaxPills)
	ui.Row(c.Key("pills")).Gap(3).MarginTop(3).AlignItems(ui.Center).Children(func() {
		for _, i := range shown {
			f := fact{Unknown: i.Ready == nil}
			if i.Ready != nil {
				f.Tone = cond(*i.Ready, ToneHealthy, ToneUnhealthy)
			}
			ui.Row(c.Key(i.Name)).Gap(3).Padding(1, 4).Radius(4).Border(1, p.Border).Background(p.Well).AlignItems(ui.Center).Shrink(0).
				Label(pgScreenPillLabel(i)).Tooltip(pgScreenPillLabel(i)).Children(func() {
				cnpgDot(c, p, f).Size(6, 6)
				ui.Text(c, orDefault(map[string]string{"primary": "P", "replica": "R"}[i.Role], "?")).Font(fontMono).FontSize(10.5).TextColor(p.Text2)
			})
		}
		if len(hidden) > 0 {
			names := make([]string, len(hidden))
			for i, h := range hidden {
				names[i] = pgScreenPillLabel(h)
			}
			ui.Text(c.Key("more"), fmt.Sprintf("+%d", len(hidden))).FontSize(10.5).TextColor(p.Text3).Shrink(0).PaddingX(2).
				Label(fmt.Sprintf("%d more instances", len(hidden))).Tooltip(strings.Join(names, "\n"))
		}
	})
}

func pgScreenStorageCell(c *ui.Context, p *palette, r *cnpgFleetRow, quiet bool) {
	f := pgScreenStorageFact(r)
	if quiet && f.Unknown {
		ui.Text(c, "—").FontSize(14).TextColor(p.Text3).Tooltip(orDefault(f.Source, "Volume usage not measured"))
		return
	}
	pgScreenFact(c.Key("use"), p, f)
	if r.Growth != nil {
		tip := strings.TrimPrefix(r.Growth.Source+" · "+r.Growth.Detail, " · ")
		pgScreenSub(c.Key("growth"), p, r.Growth.Text).Tooltip(strings.TrimSuffix(tip, " · "))
	}
}

func (a *App) pgScreenAttentionCell(c *ui.Context, p *palette, r *cnpgFleetRow) {
	top, others := pgScreenHeadline(r)
	if top == nil {
		ui.Text(c, "—").FontSize(14).TextColor(p.Text3)
		return
	}
	headline := orDefault(top.Short, top.Title)
	pgScreenText(c.Key("top"), headline, cnpgInk(p, pgScreenSeverityFact(top.Severity))).MaxLines(3).Tooltip(pgScreenProblemTip(top))
	if top.Unverified {
		ui.Text(c.Key("by"), "measured by "+top.MeasuredBy).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
	}
	if len(others) == 0 {
		return
	}
	tips := make([]string, len(others))
	for i, o := range others {
		tips[i] = "• " + pgScreenProblemTip(o)
	}
	b := ui.ButtonBase(c.Key("more")).Label(fmt.Sprintf("%d more problems: open %s with every problem listed", len(others), r.Name)).
		Row().Radius(4).Cursor(ui.CursorPointer).Tooltip(strings.Join(tips, "\n"))
	b.Children(func() {
		t := ui.Text(c, fmt.Sprintf("+%d more", len(others))).FontSize(12).TextColor(p.AccentText)
		if b.Hovered() {
			t.Underline().UnderlineOffset(2)
		}
	})
	if b.Clicked() {
		a.pgScreenOpenProblems(r)
	}
}

func (a *App) pgScreenClusterActions(c *ui.Context, p *palette, r *cnpgFleetRow) {
	ui.Row(c).Gap(2).AlignItems(ui.Center).Justify(ui.End).FillWidth().Children(func() {
		logs := ui.ButtonBase(c.Key("logs")).Label("Logs from every instance of " + r.Name).Padding(6).Radius(6).Cursor(ui.CursorPointer).
			Tooltip("Logs from every instance")
		if logs.Hovered() {
			logs.Background(p.Hover)
		}
		logs.Children(func() { ui.Icon(c, lucide.FileText()).FontSize(14).TextColor(p.Text2) })
		if logs.Clicked() {
			a.pgScreenOpenLogs(r)
		}
		open := ui.ButtonBase(c.Key("open")).Label("Open "+r.Name).Row().Gap(4).Padding(4, 8).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		if open.Hovered() {
			open.Background(p.Hover)
		}
		open.Children(func() {
			ui.Text(c, "Open").FontSize(12).FontWeight(500).TextColor(p.AccentText)
			ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(p.AccentText)
		})
		if open.Clicked() {
			a.pgScreenOpenPage("Cluster", cnpgGroup, r.Namespace, r.Name, tabOverview)
		}
	})
}

// pgScreenOpenProblems opens the cluster's page with every problem listed.
func (a *App) pgScreenOpenProblems(r *cnpgFleetRow) {
	a.pgScreenOpenPage("Cluster", cnpgGroup, r.Namespace, r.Name, tabOverview)
	if d := a.detail; d != nil && isCNPGCluster(d.item) && d.name == r.Name {
		if fold := "cnpg-problems/" + r.Name + "/overview"; !d.open[fold] {
			d.flip(fold)
		}
	}
}

// pgScreenOpenLogs opens the cluster's logs, on the Pod a problem is about
// when one is.
func (a *App) pgScreenOpenLogs(r *cnpgFleetRow) {
	a.pgScreenOpenPage("Cluster", cnpgGroup, r.Namespace, r.Name, tabLogs)
	for _, x := range r.Problems {
		if d := a.detail; x.Subject.Kind == "Pod" && d != nil && isCNPGCluster(d.item) && d.name == r.Name {
			a.openCNPGLogs(d, x.Subject.Name, "", time.Time{}, time.Time{})
			return
		}
	}
}

// pgScreenOperation is the latest operation this window started on the
// cluster. The fleet does not follow it.
func (a *App) pgScreenOperation(c *ui.Context, p *palette, r *cnpgFleetRow) {
	ops := a.cnpgOps.opsOf(a.context, r.Namespace, r.Name, string(r.Cluster.GetUID()))
	if len(ops) == 0 {
		return
	}
	op := ops[len(ops)-1]
	state := pgOpStateText[op.state]
	tip := op.label + ": " + state + "."
	if op.detail != "" {
		tip += " " + op.detail
	}
	if op.clusterUID == "" {
		tip += " Cluster UID was not recorded; verify identity."
	}
	tip += " The fleet does not poll this operation. Open the Cluster to follow it."
	checked := "not yet checked"
	if !op.checked.IsZero() {
		checked = "checked " + ago(op.checked)
	}
	ui.Column(c.Key("operation")).MinWidth(0).FillWidth().AlignItems(ui.Start).Children(func() {
		b := ui.ButtonBase(c).Label(op.label + " · " + state).Row().Gap(4).AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Cursor(ui.CursorPointer).Tooltip(tip)
		b.Children(func() {
			cnpgDot(c, p, fact{Tone: pgOpStateTone[op.state]})
			t := ui.Text(c, op.label).FontSize(11).TextColor(p.AccentText).SingleLine().MinWidth(0)
			if b.Hovered() {
				t.Underline().UnderlineOffset(2)
			}
			ui.Text(c, "· "+state).FontSize(11).TextColor(p.AccentText).SingleLine().Shrink(0)
		})
		if b.Clicked() {
			a.pgScreenOpenPage("Cluster", cnpgGroup, r.Namespace, r.Name, tabOverview)
		}
		ui.Text(c, "This window · "+checked).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
	})
}
