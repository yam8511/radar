package nativeui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	vel "github.com/skyhook-io/radar/pkg/velero"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The operators' cards: Argo Rollouts, Postgres, backups and AI agents.

func rolloutSteps(obj map[string]any) (steps []any, index int, weight string) {
	steps, _ = dig(obj, "spec", "strategy", "canary", "steps").([]any)
	if f, ok := dig(obj, "status", "currentStepIndex").(float64); ok {
		index = int(f)
	}
	for _, s := range steps[:min(index+1, len(steps))] {
		if m, ok := s.(map[string]any); ok && m["setWeight"] != nil {
			weight = fmt.Sprint(m["setWeight"])
		}
	}
	return steps, index, weight
}

func rolloutText(obj map[string]any, act health.WorkloadRolloutActivity, degraded bool) string {
	phase := str(obj, "status", "phase")
	steps, index, weight := rolloutSteps(obj)
	blueGreen := dig(obj, "spec", "strategy", "blueGreen") != nil
	out := ""
	switch {
	case degraded:
		out = firstNonEmpty(str(obj, "status", "message"), act.Detail, "degraded")
	case blueGreen:
		out = cond(phase == "Paused", "blue-green: waiting to promote", "blue-green: preview starting")
	case len(steps) > 0:
		out = fmt.Sprintf("step %d of %d", min(index+1, len(steps)), len(steps))
	default:
		out = orDefault(phase, "applying change")
	}
	if weight != "" {
		out += " · set to " + weight + "% traffic"
	}
	return out
}

func (a *App) rolloutsCard() *homeCard {
	q := &a.home.rollouts
	open := func() { a.setKind("rollouts.argoproj.io") }
	if !q.ok {
		if q.err != nil && !isForbidden(q.err) {
			return a.uncheckedCard("Argo Rollouts", "rollouts", "Argo Rollouts", "", true, open)
		}
		if q.err != nil {
			return a.uncheckedCard("Argo Rollouts", "rollouts", "Argo Rollouts", "", false, open)
		}
		return nil
	}
	cov := q.data.Coverage
	gaps := cov.Status == resourceapi.CoveragePartial
	if len(q.data.Items) == 0 {
		if gaps {
			return a.uncheckedCard("Argo Rollouts", "rollouts", "Argo Rollouts", listGap(cov), false, open)
		}
		return nil
	}
	type moving struct {
		obj      map[string]any
		act      health.WorkloadRolloutActivity
		degraded bool
	}
	var busy []moving
	degraded, paused, progressing, silent := 0, 0, 0, 0
	for _, obj := range q.data.Items {
		act := health.WorkloadRollout(&unstructured.Unstructured{Object: obj})
		phase := str(obj, "status", "phase")
		bad := act.Phase == health.RolloutStalled
		switch {
		case bad:
			degraded++
		case phase == "" && !act.Active:
			silent++
		case act.Active:
			progressing++
		}
		if phase == "Paused" {
			paused++
		}
		if bad || act.Active {
			busy = append(busy, moving{obj, act, bad})
		}
	}
	sort.SliceStable(busy, func(i, j int) bool { return busy[i].degraded && !busy[j].degraded })
	n := len(q.data.Items)
	card := &homeCard{title: "Argo Rollouts", art: "rollouts", open: open, status: plural(n, "rollout", "rollouts"), calmText: "All on their stable version."}
	switch {
	case degraded > 0:
		card.tone, card.status = toneCrit, fmt.Sprintf("%d degraded", degraded)
	case progressing > 0:
		card.tone, card.status = toneInfo, fmt.Sprintf("%d in progress", progressing)
	}
	switch {
	case q.err != nil:
		card.partial = "Argo Rollouts didn’t refresh"
	case gaps:
		card.partial, card.partialTip = "some namespaces weren’t read", listGap(cov)
	case silent > 0:
		card.partial = fmt.Sprintf("%d %s no phase yet", silent, cond(silent == 1, "reports", "report"))
	}
	card.calm = degraded+progressing == 0 && silent == 0
	if card.calm && card.partial == "" {
		return card
	}
	card.body = func(c *ui.Context, p *palette) {
		ui.Column(c).Gap(10).Children(func() {
			for i, r := range busy[:min(2, len(busy))] {
				steps, index, _ := rolloutSteps(r.obj)
				ui.Column(c.Key(i)).Gap(4).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
						ui.Text(c, str(r.obj, "metadata", "name")).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle().MinWidth(0)
						ui.Text(c, rolloutText(r.obj, r.act, r.degraded)).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Shrink(2)
						if str(r.obj, "status", "phase") == "Paused" {
							ui.Box(c).Grow(1)
							ui.Text(c, "paused").FontSize(12).TextColor(p.Text3).Shrink(0)
						}
					})
					if len(steps) > 0 {
						ui.Row(c).Gap(2).Children(func() {
							for s := range steps {
								color := p.Elevated
								if s < index {
									color = toneFill(p, toneOK)
								} else if s == index {
									color = toneFill(p, cond(r.degraded, toneCrit, toneInfo))
								}
								ui.Box(c.Key(s)).Height(6).Grow(1).Basis(0).Radius(2).Background(color)
							}
						})
					}
				})
			}
			figureRow(c, func() {
				a.countFigure(c, p, n, "rollouts", toneOK)
				a.countFigure(c, p, paused, "paused", toneOK)
				a.countFigure(c, p, degraded, "degraded", toneCrit)
			})
		})
	}
	return card
}

// --- Postgres ---

func postgresLine(r *cnpgFleetRow) attentionRow {
	out := attentionRow{tone: toneOK, name: r.Name, tip: r.Namespace + "/" + r.Name}
	state := "readiness not reported"
	switch {
	case r.Hibernated:
		state = "hibernated"
	case r.Contradicted && r.PodReady != nil:
		state = fmt.Sprintf("%d/%d instances ready", r.PodReady[0], r.PodReady[1])
	case r.Ready != nil && r.Desired != nil:
		state = fmt.Sprintf("%d/%d instances ready", *r.Ready, *r.Desired)
	}
	detail := r.Protection.Text
	for _, pr := range r.Problems {
		if pr.Severity == cnpgPosture {
			continue
		}
		out.tone, detail = cond(pr.Severity == cnpgCritical, toneCrit, toneWarn), pr.Title
		break
	}
	out.reason = joinParts(" · ", state, detail)
	return out
}

func (a *App) postgresCard() *homeCard {
	if !a.cnpgInstalled() {
		return nil
	}
	q := &a.home.cnpg
	open := func() { a.setKind(pageCNPG) }
	if !q.ok {
		if q.err != nil {
			return a.uncheckedCard("Postgres", "cnpg", "Postgres clusters", "", !isForbidden(q.err), open)
		}
		return nil
	}
	fleet := buildCNPGFleet(q.data, time.Now())
	if len(fleet.Rows) == 0 {
		if len(fleet.Incomplete) > 0 {
			return a.uncheckedCard("Postgres", "cnpg", "Postgres clusters", "", false, open)
		}
		return nil
	}
	backups, hibernated, critical, unready := 0, 0, false, 0
	for i := range fleet.Rows {
		r := &fleet.Rows[i]
		if r.Hibernated {
			hibernated++
		} else if r.Ready == nil || r.Desired == nil || *r.Ready < *r.Desired || r.Contradicted {
			unready++
		}
		for _, pr := range r.Problems {
			critical = critical || pr.Severity == cnpgCritical
		}
		if slices.ContainsFunc(r.Problems, func(pr cnpgProblem) bool { return pr.Severity != cnpgPosture && pr.Category == "protection" }) {
			backups++
		}
	}
	rows := slices.Clone(fleet.Rows)
	sort.SliceStable(rows, func(i, j int) bool { return postgresLine(&rows[i]).tone > postgresLine(&rows[j]).tone })
	card := &homeCard{title: "Postgres", art: "cnpg", open: open, status: plural(len(rows), "cluster", "clusters")}
	if fleet.Attention > 0 {
		card.tone, card.status = cond(critical, toneCrit, toneWarn), needAttention(fleet.Attention, len(fleet.Incomplete) > 0)
	}
	switch {
	case q.err != nil:
		card.partial = "Postgres didn’t refresh"
	case len(fleet.Incomplete) > 0:
		card.partial = listWords(fleet.Incomplete) + " not fully read"
	}
	card.calm = fleet.Attention == 0 && unready == 0
	card.calmText = cond(hibernated == len(rows), "All clusters hibernated; no backup or archiving failures reported.", "All running instances ready; no backup or archiving failures reported.")
	card.body = func(c *ui.Context, p *palette) {
		ui.Column(c).Gap(4).Children(func() {
			for i := range rows[:min(4, len(rows))] {
				attentionLine(c.Key(i), p, postgresLine(&rows[i]))
			}
			if more := len(rows) - 4; more > 0 {
				cardNote(c, "+"+plural(more, "more cluster", "more clusters"), p.Text3)
			}
		})
		if backups > 0 {
			ui.Box(c).Grow(1).MinHeight(8)
			cardNote(c, fmt.Sprintf("%d with backup or archiving problems", backups), p.Text3)
		}
	}
	return card
}

// --- Backups ---

type backupTally struct {
	attention    int
	partial      bool
	lastGood     time.Time
	runsUnread   int
	onTime       int
	timingNeeded int // schedules whose timing can't be told
}

func lateSchedule(st vel.ScheduleState) bool {
	switch st {
	case vel.StateLate, vel.StateProbablyLate, vel.StateLateOrHeld, vel.StateHeld, vel.StateRejected, vel.StateCannotRun:
		return true
	}
	return false
}

// tallyBackups counts what needs attention once: while a server's settings
// can't be read, its late schedules, and its held ones, each are one fault.
func tallyBackups(d velerosvc.WorkspaceResponse) backupTally {
	t := backupTally{attention: len(veleroAttention(d, "")) + veleroCapped(d, "")}
	for _, cov := range d.Coverage {
		t.partial = t.partial || cov.State != integration.KindCoverageFull
	}
	for _, in := range d.Installations {
		if in.Server.Source != "unread" {
			continue
		}
		t.partial = true
		late, held := 0, 0
		for _, s := range d.Schedules {
			if s.Namespace != in.Namespace || !s.Attention {
				continue
			}
			switch s.State {
			case vel.StateLate:
				late++
			case vel.StateHeld:
				held++
			}
		}
		t.attention -= max(late-1, held-1, 0)
	}
	for _, s := range d.Schedules {
		switch s.State {
		case vel.StateOnSchedule, vel.StateDue, vel.StateAlwaysDue:
			t.onTime++
		case vel.StatePaused, vel.StateSchedulingDisabled:
		default:
			if !lateSchedule(s.State) {
				t.timingNeeded++
			}
		}
		if s.Runs.Read != vel.RunsReadFull {
			t.runsUnread++
		}
		if r := s.Runs.NewestCompleted; r != nil && r.Completed != nil && r.Completed.After(t.lastGood) {
			t.lastGood = *r.Completed
		}
	}
	return t
}

func backupLine(s *vel.ScheduleReading) attentionRow {
	out := attentionRow{tone: toneOK, name: s.Name, reason: s.Cron, keepReason: true, tip: s.Namespace + "/" + s.Name + " · " + scheduleStateLabel(s.State)}
	if lateSchedule(s.State) {
		out.tone = toneWarn
	}
	newest := s.Runs.Newest
	switch {
	case s.State == vel.StatePaused:
		out.tone, out.age = toneQuiet, "paused"
	case newest != nil && (strings.Contains(newest.Phase, "Failed") || newest.Phase == "FailedValidation"):
		out.tone, out.age = toneCrit, newest.Phase
	case s.Runs.NewestCompleted != nil && s.Runs.NewestCompleted.Completed != nil:
		out.age = compactAge(*s.Runs.NewestCompleted.Completed) + " ago"
	case s.Runs.Read != vel.RunsReadFull:
		out.tone, out.age = cond(out.tone == toneOK, toneQuiet, out.tone), "runs not read"
	default:
		out.tone, out.age = cond(out.tone == toneOK, toneQuiet, out.tone), "no good run"
	}
	return out
}

func (a *App) backupsCard() *homeCard {
	if !a.veleroInstalled() {
		return nil
	}
	q := &a.home.velero
	open := func() { a.setKind(pageVelero) }
	if !q.ok {
		if q.err != nil {
			return a.uncheckedCard("Backups", "velero", "Velero", "", !isForbidden(q.err), open)
		}
		return nil
	}
	if !q.data.Installed {
		return nil
	}
	t := tallyBackups(q.data)
	if len(q.data.Schedules) == 0 && t.attention == 0 {
		if t.partial {
			return a.uncheckedCard("Backups", "velero", "Velero schedules", "", false, open)
		}
		return nil
	}
	rows := slices.Clone(q.data.Schedules)
	rank := func(s *vel.ScheduleReading) homeTone {
		if l := backupLine(s); l.tone != toneQuiet {
			return l.tone
		}
		return toneOK
	}
	sort.SliceStable(rows, func(i, j int) bool { return rank(&rows[i]) > rank(&rows[j]) })
	card := &homeCard{title: "Backups", art: "velero", open: open}
	switch {
	case t.attention > 0:
		card.tone, card.status = toneWarn, needAttention(t.attention, t.partial)
		if len(rows) > 0 && rank(&rows[0]) == toneCrit {
			card.tone = toneCrit
		}
	case t.timingNeeded > 0:
		card.tone, card.status = toneQuiet, fmt.Sprintf("%d with timing unknown", t.timingNeeded)
	case !t.lastGood.IsZero():
		card.status = "Last good " + compactAge(t.lastGood) + " ago"
	}
	switch {
	case q.err != nil:
		card.partial = "Velero didn’t refresh"
	case t.partial:
		card.partial = "some Velero data couldn’t be read"
	case t.runsUnread > 0:
		card.partial = "backups weren’t read for " + plural(t.runsUnread, "schedule", "schedules")
	}
	card.calm = t.attention == 0 && t.timingNeeded == 0 && t.onTime > 0 && !t.lastGood.IsZero()
	card.calmLead = plural(t.onTime, "schedule", "schedules")
	card.calmText = " on time; the last good backup finished " + compactAge(t.lastGood) + " ago."
	card.body = func(c *ui.Context, p *palette) {
		ui.Column(c).Gap(4).Children(func() {
			for i := range rows[:min(4, len(rows))] {
				attentionLine(c.Key(i), p, backupLine(&rows[i]))
			}
			if more := len(rows) - 4; more > 0 {
				cardNote(c, "+"+plural(more, "more schedule", "more schedules"), p.Text3)
			}
		})
	}
	return card
}

// --- AI agents ---

// agentProduct is one AI agent operator's row: its counts, its problems and
// what of it wasn't read.
type agentProduct struct {
	name, facts string
	attention   int
	tone        homeTone
	gaps        []string
	open        func()
	unread      bool
}

func (a *App) substrateProduct() *agentProduct {
	if !a.substrateInstalled() {
		return nil
	}
	q := &a.home.substrate
	out := &agentProduct{name: "Agent Substrate", open: func() { a.setKind(pageSubstrate) }}
	if !q.ok {
		out.unread = true
		out.gaps = []string{cond(q.err != nil, "Agent Substrate not read", "reading Agent Substrate…")}
		return out
	}
	d := &q.data
	var facts []string
	if d.Summary.Actors != nil {
		facts = append(facts, plural(d.Summary.Actors.Total, "actor", "actors"))
	}
	if w := d.Summary.Workers; w != nil {
		facts = append(facts, fmt.Sprintf("%d/%d workers", w.Active, w.Total))
	}
	out.facts = strings.Join(facts, " · ")
	for _, n := range d.NeedsAttention {
		switch n.Severity {
		case "critical":
			out.attention, out.tone = out.attention+1, toneCrit
		case "alert", "warning":
			out.attention, out.tone = out.attention+1, max(out.tone, cond(n.Severity == "alert", toneAlert, toneWarn))
		}
	}
	gap := func(on bool, text string) {
		if on {
			out.gaps = append(out.gaps, text)
		}
	}
	gap(q.err != nil, "Agent Substrate didn’t refresh")
	if d.APITier.State != "connected" {
		gap(true, "Agent Substrate’s API isn’t connected")
	} else {
		skipped := false
		for _, k := range d.Checks {
			skipped = skipped || !k.Ran
		}
		gap(skipped, "some Agent Substrate checks didn’t run")
		if sc := d.Coverage.SnapshotCoverage; sc != nil {
			gap(sc.Actors.State != "full" || sc.Workers.State != "full" || sc.Templates.State != "full", "some Agent Substrate objects weren’t read")
		}
	}
	gap(d.Coverage.Pools.State != integration.KindCoverageFull, "some WorkerPools weren’t read")
	return out
}

func (a *App) sandboxProduct() *agentProduct {
	if !a.sandboxInstalled() {
		return nil
	}
	q := &a.home.sandbox
	out := &agentProduct{name: "Agent Sandbox", open: func() { a.setKind(pageSandbox) }}
	if !q.ok {
		out.unread = true
		out.gaps = []string{cond(q.err != nil, "Agent Sandbox not read", "reading Agent Sandbox…")}
		return out
	}
	d := &q.data
	if s := d.Counts.Sandboxes; s != nil {
		out.facts = fmt.Sprintf("%d running of %s", s.Running, boundedCount(s.Total, s.LowerBound))
	}
	if out.attention = d.AttentionTotal; out.attention > 0 {
		out.tone = toneWarn
	}
	if q.err != nil {
		out.gaps = append(out.gaps, "Agent Sandbox didn’t refresh")
	}
	if !d.AttentionComplete {
		out.gaps = append(out.gaps, "some sandboxes weren’t read")
	}
	return out
}

func (a *App) kagentProduct() *agentProduct {
	if !a.kagentInstalled() {
		return nil
	}
	q := &a.home.kagent
	out := &agentProduct{name: "kagent", open: func() { a.setKind(pageKagent) }}
	if !q.ok {
		out.unread = true
		out.gaps = []string{cond(q.err != nil, "kagent not read", "reading kagent…")}
		return out
	}
	n := &q.data.Counts
	out.facts = boundedCount(n.Agents.N, n.Agents.LowerBound) + cond(n.Agents.N == 1, " agent", " agents") + " · " +
		boundedCount(n.MCPServers.N, n.MCPServers.LowerBound) + cond(n.MCPServers.N == 1, " MCP server", " MCP servers")
	if out.attention = n.Findings.N; out.attention > 0 {
		out.tone = cond(n.Critical.N > 0, toneCrit, toneWarn)
	}
	if q.err != nil {
		out.gaps = append(out.gaps, "kagent didn’t refresh")
	}
	if n.Findings.LowerBound || n.Agents.LowerBound || n.MCPServers.LowerBound {
		out.gaps = append(out.gaps, "some kagent objects weren’t read")
	}
	return out
}

func (a *App) agentsCard() *homeCard {
	var products []*agentProduct
	for _, r := range []*agentProduct{a.substrateProduct(), a.sandboxProduct(), a.kagentProduct()} {
		if r != nil {
			products = append(products, r)
		}
	}
	if len(products) == 0 {
		return nil
	}
	title := "AI agents"
	if len(products) == 1 {
		title = products[0].name
	}
	card := &homeCard{title: title, art: "agents", open: products[0].open}
	var gaps, facts []string
	total := 0
	for _, r := range products {
		total += r.attention
		card.tone = max(card.tone, r.tone)
		gaps = append(gaps, r.gaps...)
		if r.facts != "" {
			facts = append(facts, cond(len(products) == 1, "", r.name+": ")+r.facts)
		}
	}
	card.partial = strings.Join(gaps, "; ")
	if total > 0 {
		card.status = needAttention(total, len(gaps) > 0)
	} else if len(gaps) > 0 {
		card.tone = toneQuiet
	}
	card.calm = total == 0
	card.calmLead, card.calmText = strings.Join(facts, "; "), ". Nothing needs attention."
	if card.calmLead == "" {
		card.calmText = "Nothing needs attention."
	}
	if card.calm && card.partial == "" {
		return card
	}
	card.linked = len(products) > 1
	card.body = func(c *ui.Context, p *palette) {
		ui.Column(c).Gap(6).Children(func() {
			for _, r := range products {
				line := attentionRow{tone: r.tone, name: r.name, reason: r.facts}
				if r.unread {
					line.tone, line.reason = toneQuiet, "not read"
				} else if r.attention == 0 && len(r.gaps) > 0 {
					line.tone = toneQuiet
				}
				if r.attention > 0 {
					line.reason = joinParts(" · ", plural(r.attention, "problem", "problems"), r.facts)
				}
				if !card.linked {
					attentionLine(c.Key(r.name), p, line)
					continue
				}
				b := ui.ButtonBase(c.Key(r.name)).Label(r.name).Column().AlignItems(ui.Stretch).Cursor(ui.CursorPointer)
				b.Children(func() { attentionLine(c, p, line) })
				if b.Clicked() {
					r.open()
				}
			}
		})
	}
	return card
}

// listGap names the namespaces a list didn't reach.
func listGap(cov resourceapi.Coverage) string {
	if cov.Status != resourceapi.CoveragePartial {
		return ""
	}
	var names []string
	more := 0
	for _, g := range cov.Gaps {
		if g.Namespaces == nil || g.Namespaces.Extent != "" {
			continue
		}
		names = append(names, g.Namespaces.Names...)
		more = max(more, g.Namespaces.Count-len(g.Namespaces.Names))
	}
	return unreadNames(uniqueStrings(names), more)
}
