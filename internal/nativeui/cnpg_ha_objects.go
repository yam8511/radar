package nativeui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The composed Overview of every CloudNativePG kind but Cluster
// (packages/k8s-ui/src/components/cnpg/CNPG*Summary.tsx). A nil workspace is
// one that could not be read: what needs it then says so.

// pgHAUnavailable is why the workspace cannot answer for a kind in a
// namespace, or "" when it can.
func pgHAUnavailable(w *cnpgWorkspace, key, namespace, what string) string {
	if w == nil {
		return what + " could not be read"
	}
	cov, ok := w.Coverage[key]
	if !ok || cov.State == integration.KindCoverageNotInstalled {
		return what + " are not installed"
	}
	if readable(cov, namespace) {
		return ""
	}
	return coverageGap(cov, what, namespace)
}

func pgHAList(w *cnpgWorkspace, key string) []*unstructured.Unstructured {
	if w == nil {
		return nil
	}
	return w.list(key)
}

// cnpgObjectOverview is the Overview tab of a CloudNativePG object, in the
// drawer and on the full page; the object's fields have a tab of their own.
func (a *App) cnpgObjectOverview(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	a.pollCNPGObject(c, d)
	cnpgScroll(c, func() {
		a.cnpgSummary(c, p, d)
		if d.facts != nil {
			// The summary leads with the object's issues once it can.
			if cnpgOwnsDiagnosis(d) {
				for i, g := range d.read.RelatedFindings {
					a.relatedFindings(c.Key(fmt.Sprint("related", i)), tk, p, d.facts, g)
				}
			} else {
				a.objectFactsStart(c, tk, d)
			}
		}
		a.objectFactsEnd(c, d)
	})
}

func (a *App) pgHAObjectSummary(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	var w *cnpgWorkspace
	if o.loaded && o.data.Installed {
		w = &o.data
	}
	a.pgHAObjectReads(d, w)
	ov := &o.overview
	switch d.item.Kind {
	case "Pooler":
		pgHARefreshFailed(c.Key("stale-caps"), p, ov.poolerCaps, time.Time{})
		pgHARefreshFailed(c.Key("stale-runtime"), p, ov.poolerRuntime, parseTime(ov.poolerRuntime.data.SampledAt))
		pgHARefreshFailed(c.Key("stale-state"), p, ov.poolerState, parseTime(ov.poolerState.data.SampledAt))
	case "Subscription", "Publication":
		pgHARefreshFailed(c.Key("stale-slots"), p, ov.publisher, parseTime(ov.publisher.data.SampledAt))
	}
	if problems := pgHAObjectProblems(w, d.read.Resource, d.item); len(problems) > 0 {
		ui.Column(c.Key("problems")).Gap(8).MinWidth(0).Children(func() {
			for i, x := range problems[:min(3, len(problems))] {
				a.cnpgProblemCallout(c.Key(x.ID), p, x, true, func() {
					if rest := len(problems) - 3; i == 2 && rest > 0 {
						small(c.Key("more"), fmt.Sprintf("+%d more", rest), p.Text3)
					}
				})
			}
		})
	}
	a.pgHABlocks(c, p, d.full, a.pgHAObjectBlocks(d, w))
}

// pgHAObjectProblems are the object's own Radar issues, most severe first.
func pgHAObjectProblems(w *cnpgWorkspace, obj map[string]any, item KindItem) []cnpgProblem {
	if w == nil {
		return nil
	}
	var out []cnpgProblem
	for _, is := range w.Issues {
		if is.Kind != item.Kind || is.Group != item.Group || is.Namespace != str(obj, "metadata", "namespace") || is.Name != str(obj, "metadata", "name") {
			continue
		}
		title, detail := cnpgIssueText(is, time.Now())
		x := cnpgProblem{ID: is.ID + ":" + is.Kind + "/" + is.Name, Severity: cond(is.Severity == "critical", cnpgCritical, cnpgWarning), Category: cnpgIssueCategory(is.Kind, is.Reason),
			Title: title, Detail: detail, Reason: is.Reason, Source: cnpgFromIssue, Subject: veleroRef{Kind: is.Kind, Group: is.Group, Namespace: is.Namespace, Name: is.Name}}
		x.Origin, x.OriginDetail = cnpgIssueOrigin(is.Kind, is.Reason)
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b cnpgProblem) int { return int(a.Severity) - int(b.Severity) })
	return out
}

func (a *App) pgHAObjectBlocks(d *detailState, w *cnpgWorkspace) []pgHABlock {
	obj, ov := d.read.Resource, &d.pg().overview
	now := time.Now()
	switch d.item.Kind {
	case "Backup":
		return pgHABackupBlocks(obj, w, now)
	case "ScheduledBackup":
		var preview *cnpgsvc.CNPGSchedulePreview
		if ov.schedule.ok {
			preview = &ov.schedule.data.Facts.Preview
		}
		return pgHAScheduleBlocks(obj, w, preview, now)
	case "ObjectStore":
		return pgHAStoreBlocks(obj, w)
	case "ImageCatalog", "ClusterImageCatalog":
		return pgHACatalogBlocks(obj, w, d.item.Kind)
	case "Database":
		return pgHADatabaseBlocks(obj, w)
	case "DatabaseRole":
		return pgHARoleBlocks(obj, w)
	case "Publication":
		return a.pgHAPublicationBlocks(obj, w, ov)
	case "Subscription":
		return pgHASubscriptionBlocks(obj, w, ov)
	case "Pooler":
		return a.pgHAPoolerBlocks(d, w)
	}
	return nil
}

// ---- Reads beyond the workspace

func (a *App) pgHAObjectReads(d *detailState, w *cnpgWorkspace) {
	o := d.pg()
	ov := &o.overview
	switch d.item.Kind {
	case "ScheduledBackup":
		pollRead(a, o.due, "schedule", &ov.schedule, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGScheduleCapabilitiesResponse, error) {
			return a.client.CNPGScheduleCapabilities(ctx, d.namespace, d.name)
		}, nil)
	case "Pooler":
		a.pgHAPoolerReads(d)
	case "Publication":
		// Logical replication crosses namespaces, so its subscribers are
		// looked for in every one the caller can read.
		pollRead(a, o.due, "far", &ov.far, 30*time.Second, func(ctx context.Context) (cnpgWorkspace, error) {
			return a.client.CNPGWorkspace(ctx, nil)
		}, nil)
		a.pgHAPublisherRead(o, d.namespace, str(d.read.Resource, "spec", "cluster", "name"))
	case "Subscription":
		if w == nil {
			return
		}
		if ns := pgHAHostNamespace(pgCluster(d.read.Resource), w.list("clusters")); ns != "" && ns != d.namespace {
			if ov.farScope != ns {
				ov.far, ov.farScope = loaded[cnpgWorkspace]{gen: ov.far.gen + 1}, ns
				delete(o.due, "far")
			}
			pollRead(a, o.due, "far", &ov.far, 30*time.Second, func(ctx context.Context) (cnpgWorkspace, error) {
				return a.client.CNPGWorkspace(ctx, []string{ns})
			}, nil)
		}
		if p := pgHASubscriptionPath(d.read.Resource, w, ov).publisher; p.known() {
			a.pgHAPublisherRead(o, p.namespace, p.name)
		}
	}
}

func (a *App) pgHAPublisherRead(o *cnpgObject, namespace, cluster string) {
	if cluster == "" {
		return
	}
	ov := &o.overview
	if key := namespace + "/" + cluster; ov.publisherKey != key {
		ov.publisher, ov.publisherKey = loaded[cnpgsvc.CNPGClusterRuntimeResponse]{gen: ov.publisher.gen + 1}, key
		delete(o.due, "publisher")
	}
	if ov.publisher.ok && ov.publisher.data.Permission.Proxy == "denied" {
		return
	}
	pollRead(a, o.due, "publisher", &ov.publisher, 5*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterRuntimeResponse, error) {
		return a.client.CNPGClusterRuntime(ctx, namespace, cluster)
	}, nil)
}

// ---- Shared rows

func pgHAMono(value, missing string) pgHALine {
	if value == "" {
		return pgLine(pgFaint(missing))
	}
	return pgLine(pgMono(value))
}

func pgHABadgeLine(text string, tone Tone) pgHALine {
	return pgHALine{Badge: &fact{Text: text, Tone: tone}}
}

func pgHALinkRow(label pgHARun, lines ...pgHALine) pgHARow {
	return pgHARow{Link: &label, Lines: lines}
}

// pgHASay is a row without a label.
func pgHASay(lines ...pgHALine) []pgHARow { return []pgHARow{{Lines: lines}} }

func pgHALinks(kind string, objs []*unstructured.Unstructured) pgHALine {
	var l pgHALine
	for i, o := range objs {
		if i > 0 {
			l.Runs = append(l.Runs, pgTxt("   "))
		}
		l.Runs = append(l.Runs, pgTo(kind, cnpgGroup, o.GetNamespace(), o.GetName(), ""))
	}
	return l
}

func pgHAClusterRow(obj map[string]any, w *cnpgWorkspace) pgHARow {
	name := str(obj, "spec", "cluster", "name")
	if name == "" {
		return pgRow("Cluster", pgLine(pgFaint("Not set")))
	}
	ns := str(obj, "metadata", "namespace")
	clusters := pgHAList(w, "clusters")
	visible := targetClusterOf(pgCluster(obj), clusters) != nil
	l := pgLine(pgTo("Cluster", cnpgGroup, ns, name, ""))
	if !visible && pgHAFind(clusters, ns, name) != nil {
		l = pgLine(pgMono(name), pgFaint(" · an earlier Cluster of that name; the current one is a different object"))
	} else if w != nil && !visible && pgHAUnavailable(w, "clusters", ns, "Clusters") == "" {
		l.Runs = append(l.Runs, pgFaint(" · not found in this namespace"))
	}
	return pgRow("Cluster", l)
}

func pgHAMethod(obj map[string]any) string {
	switch m := pgBackupMethod(obj); m {
	case "plugin":
		if n := str(obj, "spec", "pluginConfiguration", "name"); n != "" {
			return "Plugin · " + n
		}
		return "Plugin"
	case "barmanObjectStore":
		return "Barman object store (in-tree)"
	case "volumeSnapshot":
		return "Volume snapshot"
	default:
		return m
	}
}

// ---- Backup

func pgHABackupBlocks(obj map[string]any, w *cnpgWorkspace, now time.Time) []pgHABlock {
	ns := str(obj, "metadata", "namespace")
	started, stopped := parseTime(str(obj, "status", "startedAt")), parseTime(str(obj, "status", "stoppedAt"))
	end := pgLine(pgFaint("Not reported"))
	switch {
	case !stopped.IsZero():
		end = pgFactLine(fact{At: stopped})
		if !started.IsZero() && !stopped.Before(started) {
			end.Runs = append(end.Runs, pgDim(" · took "+longSpan(stopped.Sub(started))))
		}
	case !started.IsZero():
		end = pgLine(pgDim("Not stopped · running for " + longSpan(max(now.Sub(started), 0))))
	}
	pod := pgLine(pgFaint("Not reported"))
	if n := str(obj, "status", "instanceID", "podName"); n != "" {
		pod = pgLine(pgTo("Pod", "", ns, n, ""))
	}
	target := pgLine(pgDim("Not set · the Cluster's backup target applies"))
	if t := str(obj, "spec", "target"); t != "" {
		target = pgLine(pgTxt(t))
	}
	outcome := []pgHARow{pgRow("Phase", pgHABadgeLine(pgBackupStatus(obj))), pgRow("Started", pgAgo(str(obj, "status", "startedAt"), "")), pgRow("Stopped", end),
		pgRow("Taken on", pod), pgRow("Backup ID", pgHAMono(str(obj, "status", "backupId"), "Not reported")), pgRow("Target", target)}
	if e := str(obj, "status", "error"); e != "" {
		outcome = append(outcome, pgRow("Error", pgLine(pgHARun{Text: e, Shade: shadeBad})))
	}

	trigger := pgLine(pgTxt("On demand"))
	if s := cnpgScheduledBackupOf(pgCluster(obj)); s != "" {
		trigger = pgLine(pgTxt("ScheduledBackup "), pgTo("ScheduledBackup", cnpgGroup, ns, s, ""))
		if live := pgHAFind(pgHAList(w, "scheduledBackups"), ns, s); live != nil && !pgHAFromSchedule(pgCluster(obj), live) {
			trigger = pgLine(pgTxt("ScheduledBackup "), pgMono(s), pgFaint(" · an earlier schedule of that name; the current one is a different object"))
		}
	}

	destination := pgLine(pgFaint("Not reported"))
	store := ""
	if pgBackupMethod(obj) == "plugin" && str(obj, "spec", "pluginConfiguration", "name") == cnpgrules.BarmanPluginName {
		if cl := targetClusterOf(pgCluster(obj), pgHAList(w, "clusters")); cl != nil {
			if plugin, ok := cnpgrules.ParseBackupDeclaration(cl).BarmanPlugin(); ok {
				store = plugin.ObjectStore
			}
		}
	}
	if store != "" {
		destination = pgLine(pgTxt("ObjectStore "), pgTo("ObjectStore", cnpgStoreGroup, ns, store, ""), pgFaint(" · from the Cluster's current configuration"))
	} else if pgBackupMethod(obj) == "volumeSnapshot" {
		destination = pgLine(pgTxt("Volume snapshot"))
	} else if path := str(obj, "status", "destinationPath"); path != "" {
		destination = pgLine(pgMono(path))
	}
	return []pgHABlock{{Title: "Outcome", Rows: outcome}, {Title: "Relationships", Rows: []pgHARow{pgHAClusterRow(obj, w), pgRow("Trigger", trigger),
		pgRow("Destination", destination), pgRow("Method", pgOr(pgHAMethod(obj), "Not reported"))}}}
}

// pgHAFromSchedule says this very ScheduledBackup made the Backup: one
// recreated under the same name did not.
func pgHAFromSchedule(b, schedule *unstructured.Unstructured) bool {
	if b.GetNamespace() != schedule.GetNamespace() {
		return false
	}
	owned := false
	for _, r := range b.GetOwnerReferences() {
		if r.Kind != "ScheduledBackup" || !strings.HasPrefix(r.APIVersion, cnpgGroup+"/") {
			continue
		}
		owned = true
		if r.Name == schedule.GetName() && r.UID != "" && r.UID == schedule.GetUID() {
			return true
		}
	}
	return !owned && b.GetLabels()["cnpg.io/scheduled-backup"] == schedule.GetName()
}

// ---- ScheduledBackup

func pgHAPreviewRows(v *cnpgsvc.CNPGSchedulePreview) []pgHARow {
	if !v.Valid {
		return []pgHARow{pgRow("Reading", pgLine(pgWarn("Not a schedule the operator can run: "+v.Error)))}
	}
	declared := v.Clock != nil && v.Clock.Declared
	var rows []pgHARow
	if v.Description != "" {
		l := pgLine(pgTxt(v.Description))
		if !declared {
			l.Runs = append(l.Runs, pgFaint(" · UTC estimate"))
		}
		rows = append(rows, pgRow("Reading", l))
	}
	upcoming := pgRow(cond(declared, "Calculated upcoming times", "Estimated upcoming times"))
	for i, at := range v.NextRuns {
		t := parseTime(at)
		text := t.UTC().Format("2006-01-02 15:04:05 UTC")
		if i == 0 && v.RunsImmediately {
			text = "due (" + text + ")"
		}
		upcoming.Lines = append(upcoming.Lines, pgHALine{Small: true, Runs: []pgHARun{{Text: text, Mono: true, Tip: "Your time: " + t.Local().Format("2006-01-02 15:04:05")}}})
	}
	upcoming.Lines = append(upcoming.Lines, pgNote(pgHAScheduleBasis(v)))
	return append(rows, upcoming)
}

// pgHAScheduleBasis says why the first run is when it is.
func pgHAScheduleBasis(v *cnpgsvc.CNPGSchedulePreview) string {
	clock, declared := "Operator clock is not established; upcoming times assume UTC.", false
	if v.Clock != nil {
		clock, declared = v.Clock.Source, v.Clock.Declared
	}
	if v.Suspended {
		return "Suspended: nothing runs until it is resumed. " + clock
	}
	basis := cond(v.Basis == "lastCheckTime", "Counted from the operator's last check (status.lastCheckTime).", "Counted from now; the operator starts counting at its first check.")
	if v.RunsImmediately {
		clock += cond(declared, " A run is due on the declared clock.", " A run is due in this UTC estimate.") + " The operator takes at most one catch-up backup."
	}
	return basis + " " + clock
}

func pgHAScheduleBlocks(obj map[string]any, w *cnpgWorkspace, preview *cnpgsvc.CNPGSchedulePreview, now time.Time) []pgHABlock {
	status := pgRow("Status", pgHABadgeLine(pgScheduleStatus(obj)))
	if !pgSuspended(obj) {
		if b := scheduleBlocker(pgCluster(obj), pgHAList(w, "clusters")); b != "" {
			status.Lines = append(status.Lines, pgHABadgeLine(b, ToneDegraded), pgNote("The resource list status comes from the ScheduledBackup alone."))
		}
	}
	cron := str(obj, "spec", "schedule")
	schedule := pgHAMono(cron, "Not set")
	if cron != "" {
		schedule.Runs = append(schedule.Runs, pgFaint(" · six fields, seconds first"))
	}
	rows := []pgHARow{status, pgHAClusterRow(obj, w), pgRow("Schedule", schedule)}
	if cron != "" && preview != nil && preview.Schedule == cron {
		rows = append(rows, pgHAPreviewRows(preview)...)
	}
	next := pgNextRun(obj, now)
	rows = append(rows, pgRow("Last scheduled", pgAgo(str(obj, "status", "lastScheduleTime"), "Never")),
		pgRow("Next run reported by the operator", pgOr(cond(next == "-", "", next), "Not reported")),
		pgRow("Method", pgLine(pgTxt(orDefault(pgHAMethod(obj), "Barman object store (in-tree) · default")))))
	return []pgHABlock{{Title: "Schedule", Rows: rows}, pgHARecentRuns(obj, w)}
}

func pgHARecentRuns(obj map[string]any, w *cnpgWorkspace) pgHABlock {
	ns := str(obj, "metadata", "namespace")
	runs := pgHABlock{Title: "Recent runs"}
	if why := pgHAUnavailable(w, "backups", ns, "Backups"); why != "" {
		runs.Rows = pgHASay(pgLine(pgFaint(why)))
		return runs
	}
	var mine []*unstructured.Unstructured
	for _, b := range w.list("backups") {
		if pgHAFromSchedule(b, pgCluster(obj)) {
			mine = append(mine, b)
		}
	}
	slices.SortStableFunc(mine, func(a, b *unstructured.Unstructured) int { return backupStarted(b).Compare(backupStarted(a)) })
	shown := mine[:min(5, len(mine))]
	if len(mine) > len(shown) {
		runs.Hint = fmt.Sprintf("%d of %d", len(shown), len(mine))
	}
	for _, b := range shown {
		l := pgHABadgeLine(pgBackupStatus(b.Object))
		l.Runs = []pgHARun{pgFaint("Not started")}
		if at := str(b.Object, "status", "startedAt"); !parseTime(at).IsZero() {
			l.Runs = append([]pgHARun{pgDim("started ")}, pgAgo(at, "").Runs...)
		}
		runs.Rows = append(runs.Rows, pgHALinkRow(pgTo("Backup", cnpgGroup, ns, b.GetName(), ""), l))
	}
	if len(shown) == 0 {
		runs.Rows = pgHASay(pgLine(pgDim("No Backups from this schedule are visible")))
	}
	if w.BackupsOmitted > 0 {
		runs.Rows = append(runs.Rows, pgHASay(pgNote("Backups older than 7 days are not listed."))...)
	}
	return runs
}

// ---- ObjectStore

type pgHAStoreUser struct {
	cluster *unstructured.Unstructured
	server  string
	archive fact
	window  *pgWindow
}

func (u pgHAStoreUser) failing() bool {
	return u.archive.Tone == ToneUnhealthy || u.window != nil && u.window.failing
}

func pgHAStoreUsers(store map[string]any, clusters []*unstructured.Unstructured) []pgHAStoreUser {
	windows := pgWindows(store)
	var out []pgHAStoreUser
	for _, cl := range clusters {
		plugin, ok := cnpgrules.ParseBackupDeclaration(cl).BarmanPlugin()
		if !ok || plugin.ObjectStore == "" || plugin.ObjectStore != str(store, "metadata", "name") || cl.GetNamespace() != str(store, "metadata", "namespace") {
			continue
		}
		u := pgHAStoreUser{cluster: cl, server: orDefault(plugin.ServerName, cl.GetName()), archive: pgHAArchiving(cl)}
		if i := slices.IndexFunc(windows, func(w pgWindow) bool { return w.server == u.server }); i >= 0 {
			u.window = &windows[i]
		}
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b pgHAStoreUser) int { return strings.Compare(a.cluster.GetName(), b.cluster.GetName()) })
	return out
}

func pgHAArchiving(cluster *unstructured.Unstructured) fact {
	c := cnpgCondition(cluster, "ContinuousArchiving")
	at := parseTime(str(c, "lastTransitionTime"))
	switch str(c, "status") {
	case "True":
		return fact{Text: "WAL archiving", Tone: ToneHealthy, At: at}
	case "False":
		m := str(c, "message")
		return fact{Text: "WAL archiving failing" + cond(m != "", " · "+m, ""), Tone: ToneUnhealthy, At: at}
	}
	return fact{Text: cond(c == nil, "WAL archiving not reported", "WAL archiving unknown"), Unknown: true}
}

// pgHAStoreHealth is inferred: an ObjectStore publishes no health of its own,
// so the evidence is the archiving condition of the Clusters that use it and
// whether a backup failed after the last that succeeded.
func pgHAStoreHealth(users []pgHAStoreUser) fact {
	if len(users) == 0 {
		return fact{Text: "No visible cluster uses this store", Unknown: true}
	}
	failing, healthy := 0, 0
	var latest time.Time
	for _, u := range users {
		if u.archive.Tone == ToneHealthy {
			healthy++
		}
		if !u.failing() {
			continue
		}
		failing++
		at := time.Time{}
		if u.window != nil {
			at = parseTime(u.window.failure)
		}
		if at.IsZero() && u.archive.Tone == ToneUnhealthy {
			at = u.archive.At
		}
		if at.After(latest) {
			latest = at
		}
	}
	switch {
	case failing == len(users):
		return fact{Text: "Uploads failing", Tone: ToneUnhealthy, At: latest}
	case failing > 0:
		return fact{Text: fmt.Sprintf("Uploads failing for %d of %d clusters", failing, len(users)), Tone: ToneUnhealthy, At: latest}
	case healthy == len(users):
		return fact{Text: "Uploads succeeding", Tone: ToneHealthy}
	}
	return fact{Text: "No failures reported", Unknown: true}
}

func pgHAStoreBlocks(obj map[string]any, w *cnpgWorkspace) []pgHABlock {
	ns := str(obj, "metadata", "namespace")
	why := pgHAUnavailable(w, "clusters", ns, "Clusters")
	var users []pgHAStoreUser
	if why == "" {
		users = pgHAStoreUsers(obj, w.list("clusters"))
	}
	provider, secret := pgStoreProvider(obj)
	credentials := pgLine(pgFaint("No Secret referenced"))
	if secret != "" {
		credentials = pgLine(pgTxt("Secret "), pgTo("Secret", "", ns, secret, ""))
	}
	used := pgHABlock{Title: "Used by"}
	switch {
	case why != "":
		used.Rows = pgHASay(pgLine(pgFaint(why)))
	case len(users) == 0:
		used.Rows = pgHASay(pgLine(pgDim("No visible cluster uses this store")))
		if w.coverage("clusters").State == integration.KindCoveragePartial {
			used.Rows[0].Lines = append(used.Rows[0].Lines, pgNote("Clusters in namespaces you cannot read are not checked."))
		}
	default:
		var names []*unstructured.Unstructured
		for _, u := range users {
			names = append(names, u.cluster)
		}
		used.Rows = pgHASay(pgHALinks("Cluster", names))
	}
	return []pgHABlock{pgHAUploads(ns, users, why), pgHAWindows(obj, users),
		{Title: "Destination", Rows: []pgHARow{pgRow("Path", pgHAMono(str(obj, "spec", "configuration", "destinationPath"), "Not set")),
			pgRow("Provider", pgOr(provider, "Not reported")), pgRow("Credentials", credentials), pgRow("Retention", pgOr(str(obj, "spec", "retentionPolicy"), "Not set"))}}, used}
}

func pgHAUploads(ns string, users []pgHAStoreUser, why string) pgHABlock {
	b := pgHABlock{Title: "Upload health", Hint: "inferred"}
	if why != "" {
		b.Rows = pgHASay(pgLine(pgFaint("Unknown · " + why + ", which are the only evidence")))
		return b
	}
	f := pgHAStoreHealth(users)
	l := pgFactLine(f)
	l.Dot = &f
	b.Rows = pgHASay(l)
	if len(users) > 0 {
		whose := cond(len(users) == 1, "1 cluster's", fmt.Sprintf("%d clusters'", len(users)))
		b.Rows[0].Lines = append(b.Rows[0].Lines, pgNote("Inferred from "+whose+" WAL archiving and backup results — ObjectStore has no health status"))
	}
	for _, u := range users {
		last := pgLine(pgFaint("No recovery window for server " + u.server))
		if u.window != nil {
			last = pgLine(append([]pgHARun{pgDim("Last backup success ")}, pgAgo(u.window.success, "not recorded").Runs...)...)
			if u.window.failure != "" {
				shade := cond(u.window.failing, shadeBad, shadeDim)
				last.Runs = append(last.Runs, pgHARun{Text: " · last failure ", Shade: shade})
				for _, r := range pgAgo(u.window.failure, "").Runs {
					r.Shade = shade
					last.Runs = append(last.Runs, r)
				}
			}
		}
		last.Small = true
		b.Rows = append(b.Rows, pgHALinkRow(pgTo("Cluster", cnpgGroup, ns, u.cluster.GetName(), ""), pgFactLine(u.archive), last))
	}
	return b
}

func pgHAWindows(obj map[string]any, users []pgHAStoreUser) pgHABlock {
	b := pgHABlock{Title: "Recovery window", Hint: "ObjectStore status"}
	at := func(s, missing string) pgHARun {
		if s == "" {
			return pgFaint(missing)
		}
		if t := parseTime(s); !t.IsZero() {
			return pgTxt(t.UTC().Format("Mon, 02 Jan 2006 15:04:05 UTC"))
		}
		return pgTxt("unknown")
	}
	for _, x := range pgWindows(obj) {
		label := pgMono(x.server)
		if i := slices.IndexFunc(users, func(u pgHAStoreUser) bool { return u.server == x.server }); i >= 0 {
			label = pgHAMonoLink(pgTo("Cluster", cnpgGroup, str(obj, "metadata", "namespace"), users[i].cluster.GetName(), x.server))
		}
		r := pgHALinkRow(label, pgLine(pgDim("First recoverability point "), at(x.first, "Not reported")), pgLine(pgDim("Last successful backup "), at(x.success, "None recorded")))
		if x.failure != "" {
			failed := at(x.failure, "")
			failed.Shade = cond(x.failing, shadeWarn, shadeText)
			r.Lines = append(r.Lines, pgLine(pgDim("Last failed backup "), failed))
		}
		if x.failing {
			r.Lines = append(r.Lines, pgNote(cond(x.success != "", "A backup failed after the last recorded success.", "No successful backup recorded.")))
		}
		b.Rows = append(b.Rows, r)
	}
	if len(b.Rows) == 0 {
		b.Rows = pgHASay(pgLine(pgFaint("No server has reported a recovery window")))
	}
	return b
}

// ---- Image catalogs

func pgHACatalogBlocks(obj map[string]any, w *cnpgWorkspace, kind string) []pgHABlock {
	ns, name := str(obj, "metadata", "namespace"), str(obj, "metadata", "name")
	everywhere := kind == "ClusterImageCatalog"
	images := pgHABlock{Title: "Images"}
	majors := map[int64]bool{}
	for _, i := range pgCatalogImages(obj) {
		majors[i.major] = true
		images.Rows = append(images.Rows, pgRow(fmt.Sprintf("PostgreSQL %d", i.major), pgLine(pgMono(i.image))))
	}
	if len(images.Rows) == 0 {
		images.Rows = pgHASay(pgLine(pgFaint("No images listed")))
	}

	used := pgHABlock{Title: "Used by"}
	partial := everywhere && w != nil && w.coverage("clusters").State == integration.KindCoveragePartial
	if !partial {
		if why := pgHAUnavailable(w, "clusters", cond(everywhere, "", ns), "Clusters"); why != "" {
			used.Rows = pgHASay(pgLine(pgFaint(why)))
			return []pgHABlock{images, used}
		}
	}
	users := slices.DeleteFunc(w.list("clusters"), func(cl *unstructured.Unstructured) bool {
		ref := orDefault(str(cl.Object, "spec", "imageCatalogRef", "kind"), "ImageCatalog")
		return str(cl.Object, "spec", "imageCatalogRef", "name") != name || ref != kind || !everywhere && cl.GetNamespace() != ns
	})
	slices.SortFunc(users, func(a, b *unstructured.Unstructured) int {
		return strings.Compare(a.GetNamespace()+"/"+a.GetName(), b.GetNamespace()+"/"+b.GetName())
	})
	for _, u := range users {
		label := pgHAMonoLink(pgTo("Cluster", cnpgGroup, u.GetNamespace(), u.GetName(), cond(everywhere, u.GetNamespace()+"/"+u.GetName(), u.GetName())))
		l := pgLine(pgFaint("Major not set"))
		if major, ok := num(u.Object, "spec", "imageCatalogRef", "major"); ok {
			l = pgLine(pgTxt(fmt.Sprintf("Requests PostgreSQL %d", major)))
			if !majors[major] {
				l = pgLine(pgHARun{Text: fmt.Sprintf("Requests PostgreSQL %d · not in this catalog", major), Shade: shadeBad})
			}
		}
		used.Rows = append(used.Rows, pgHALinkRow(label, l))
	}
	if len(users) == 0 {
		used.Rows = pgHASay(pgLine(pgDim("No visible cluster uses this catalog")))
	}
	if partial {
		used.Rows = append(used.Rows, pgHASay(pgNote("Only clusters in namespaces you can read are listed."))...)
	} else if everywhere {
		used.Rows = append(used.Rows, pgHASay(pgNote("Among clusters you can see; clusters in namespaces you cannot read are not listed"))...)
	}
	return []pgHABlock{images, used}
}

// ---- Declarations

func pgHAObserved(obj map[string]any) fact {
	observed, ok := num(obj, "status", "observedGeneration")
	if !ok {
		return fact{Text: "Not reported", Unknown: true}
	}
	declared, ok := num(obj, "metadata", "generation")
	switch {
	case !ok:
		return fact{Text: fmt.Sprintf("Generation %d", observed)}
	case observed >= declared:
		return fact{Text: fmt.Sprintf("Current · generation %d", declared)}
	}
	return fact{Text: fmt.Sprintf("Behind · observed %d, declared %d", observed, declared), Tone: ToneDegraded}
}

func pgHAAppliedFact(obj map[string]any) fact {
	if pgHAObserved(obj).Tone == ToneDegraded {
		return fact{Text: "Pending · awaiting the operator for the current spec", Unknown: true}
	}
	switch dig(obj, "status", "applied") {
	case true:
		return fact{Text: "Applied", Tone: ToneHealthy}
	case false:
		return fact{Text: "Not applied", Tone: ToneUnhealthy}
	}
	return fact{Text: "Pending · the operator has not reported a result yet", Unknown: true}
}

func pgHAReconciled(obj map[string]any, extra ...pgHARow) pgHABlock {
	applied := pgHAAppliedFact(obj)
	message := pgLine(pgFaint("None"))
	if m := str(obj, "status", "message"); m != "" {
		message = pgLine(pgHARun{Text: m, Shade: cond(applied.Tone == ToneUnhealthy, shadeBad, shadeText)})
	}
	state := pgFactLine(applied)
	state.Dot = &applied
	return pgHABlock{Title: "Reconciled", Rows: append([]pgHARow{pgRow("Applied", state), pgRow("Observed spec", pgFactLine(pgHAObserved(obj))), pgRow("Operator message", message)}, extra...)}
}

func pgHAReclaim(obj map[string]any) pgHARow {
	policy := firstNonEmpty(str(obj, "spec", "databaseReclaimPolicy"), str(obj, "spec", "publicationReclaimPolicy"),
		str(obj, "spec", "subscriptionReclaimPolicy"), str(obj, "spec", "databaseRoleReclaimPolicy"), "retain")
	if strings.EqualFold(policy, "delete") {
		return pgRow("On delete", pgLine(pgWarn(policy+" · removing this resource drops it from PostgreSQL")))
	}
	return pgRow("On delete", pgLine(pgTxt(policy+" · removing this resource leaves PostgreSQL untouched")))
}

func pgHADeclaredIn(obj map[string]any, w *cnpgWorkspace) pgHARow {
	if w != nil {
		if m, ok := w.ManagedBy[str(obj, "kind")+"/"+str(obj, "metadata", "namespace")+"/"+str(obj, "metadata", "name")]; ok {
			if l, ok := pgHAManagedBy(&m); ok {
				return pgRow("Declared in", l)
			}
		}
	}
	return pgRow("Declared in", pgLine(pgFaint("GitOps source not recorded")))
}

func pgHADatabaseRow(obj map[string]any, w *cnpgWorkspace) pgHARow {
	db, ns := str(obj, "spec", "dbname"), str(obj, "metadata", "namespace")
	l := pgHAMono(db, "Not set")
	if db != "" && pgHAUnavailable(w, "databases", ns, "Databases") == "" {
		for _, x := range w.list("databases") {
			if x.GetNamespace() == ns && specCluster(x) != "" && specCluster(x) == str(obj, "spec", "cluster", "name") && str(x.Object, "spec", "name") == db {
				l.Runs = append(l.Runs, pgDim(" · declared by Database "), pgTo("Database", cnpgGroup, ns, x.GetName(), ""))
				break
			}
		}
	}
	return pgRow("Database", l)
}

var pgHARoleMissing = regexp.MustCompile(`role "([^"]+)" does not exist`)

// pgHAMissingRole is a role the operator says is missing and the Cluster does
// not manage either. A role may still be created outside spec.managed.roles.
func pgHAMissingRole(obj map[string]any, cluster *unstructured.Unstructured) string {
	m := pgHARoleMissing.FindStringSubmatch(str(obj, "status", "message"))
	if cluster == nil || m == nil || pgHAManagesRole(cluster, m[1]) {
		return ""
	}
	return m[1]
}

func pgHAManagesRole(cluster *unstructured.Unstructured, role string) bool {
	return slices.ContainsFunc(list(cluster.Object, "spec", "managed", "roles"), func(r map[string]any) bool { return str(r, "name") == role })
}

func pgHADatabaseBlocks(obj map[string]any, w *cnpgWorkspace) []pgHABlock {
	ns := str(obj, "metadata", "namespace")
	var extra []pgHARow
	cluster := targetClusterOf(pgCluster(obj), pgHAList(w, "clusters"))
	if role := pgHAMissingRole(obj, cluster); role != "" {
		extra = append(extra, pgRow("Managed roles", pgLine(pgTxt("“"+role+"” is not among "+cluster.GetName()+"'s managed roles"))))
	}
	related := func(key, kind string) pgHARow {
		what := kind + "s"
		if why := pgHAUnavailable(w, key, ns, what); why != "" {
			return pgRow(what, pgLine(pgFaint(why)))
		}
		cl, db := str(obj, "spec", "cluster", "name"), str(obj, "spec", "name")
		found := slices.DeleteFunc(w.list(key), func(x *unstructured.Unstructured) bool {
			return cl == "" || db == "" || x.GetNamespace() != ns || specCluster(x) != cl || str(x.Object, "spec", "dbname") != db
		})
		if len(found) == 0 {
			return pgRow(what, pgLine(pgDim("No visible "+kind+" declarations")))
		}
		return pgRow(what, pgHALinks(kind, found))
	}
	return []pgHABlock{
		{Title: "Declared", Rows: []pgHARow{pgRow("PostgreSQL database", pgHAMono(str(obj, "spec", "name"), "Not set")), pgRow("Owner role", pgHAMono(str(obj, "spec", "owner"), "Not set")),
			pgRow("Ensure", pgLine(pgTxt(orDefault(str(obj, "spec", "ensure"), "present")))), pgHAReclaim(obj)}},
		pgHAReconciled(obj, extra...),
		{Title: "Source and target", Rows: append([]pgHARow{pgHADeclaredIn(obj, w), pgHAClusterRow(obj, w), related("publications", "Publication"), related("subscriptions", "Subscription")},
			pgHASay(pgNote("Objects created in SQL are not shown."))...)},
	}
}

func pgHARoleBlocks(obj map[string]any, w *cnpgWorkspace) []pgHABlock {
	ns := str(obj, "metadata", "namespace")
	name := firstNonEmpty(str(obj, "spec", "name"), str(obj, "metadata", "name"))
	on := func(key string) bool { return dig(obj, "spec", key) == true }

	password := pgRow("Password", pgLine(pgDim("No password Secret declared")))
	if on("disablePassword") {
		password.Lines[0] = pgLine(pgTxt("Disabled"))
	} else if s := str(obj, "spec", "passwordSecret", "name"); s != "" {
		password.Lines[0] = pgLine(pgTxt("From Secret "), pgMono(s))
	}
	if until := str(obj, "spec", "validUntil"); until != "" {
		password.Lines = append(password.Lines, pgHALine{Small: true, Runs: []pgHARun{pgDim("Valid until " + until + " (PostgreSQL VALID UNTIL; the operator does not rotate it)")}})
	}
	certificate := pgRow("Client certificate", pgLine(pgDim("Not requested")))
	if cc, _ := dig(obj, "spec", "clientCertificate").(map[string]any); cc != nil && cc["enabled"] != false {
		expires := "expiry not reported yet"
		if at := str(obj, "status", "clientCertificate", "expiration"); at != "" {
			expires = "expires " + at
		}
		certificate.Lines[0] = pgLine(pgTxt("Operator-issued in Secret "), pgMono(str(obj, "metadata", "name")+"-client-cert"), pgDim(" · "+expires))
		if m := str(obj, "status", "clientCertificate", "message"); m != "" {
			certificate.Lines = append(certificate.Lines, pgHALine{Small: true, Runs: []pgHARun{pgDim(m)}})
		}
	}

	why := pgHAUnavailable(w, "clusters", ns, "Clusters")
	overridden := pgLine(pgFaint(orDefault(why, "Target Cluster not visible, so whether its spec.managed.roles overrides this role is unknown")))
	if why == "" {
		if cl := targetClusterOf(pgCluster(obj), w.list("clusters")); cl != nil {
			overridden = pgLine(pgDim("No spec.managed.roles entry for this role"))
			if pgHAManagesRole(cl, name) {
				overridden = pgLine(pgWarn("The Cluster declares “" + name + "” in spec.managed.roles, which takes precedence: this DatabaseRole is not reconciled while that entry exists"))
			}
		}
	}
	return []pgHABlock{
		{Title: "Declared", Rows: []pgHARow{pgRow("PostgreSQL role", pgHAMono(name, "Not set")), pgHAClusterRow(obj, w),
			pgRow("Login", pgLine(pgTxt(cond(on("login"), "Allowed", "Not allowed")+cond(on("superuser"), " · superuser", "")))), password, certificate, pgHAReclaim(obj), pgHADeclaredIn(obj, w)}},
		pgHAReconciled(obj, pgRow("Cluster spec", overridden)),
	}
}

func pgHAPublishes(obj map[string]any) []pgHALine {
	if dig(obj, "spec", "target", "allTables") == true {
		return []pgHALine{pgLine(pgTxt("All tables"))}
	}
	var out []pgHALine
	for _, o := range list(obj, "spec", "target", "objects") {
		text := "Unrecognized entry"
		if s := str(o, "tablesInSchema"); s != "" {
			text = "All tables in schema " + s
		} else if t := str(o, "table", "name"); t != "" {
			if s := str(o, "table", "schema"); s != "" {
				t = s + "." + t
			}
			if cols := texts(o, "table", "columns"); len(cols) > 0 {
				t += " (" + strings.Join(cols, ", ") + ")"
			}
			text = t
		}
		out = append(out, pgLine(pgMono(text)))
	}
	if len(out) == 0 {
		return []pgHALine{pgLine(pgFaint("Not set"))}
	}
	return out
}

func (a *App) pgHAPublicationBlocks(obj map[string]any, w *cnpgWorkspace, ov *cnpgOverviewState) []pgHABlock {
	ns, name := str(obj, "metadata", "namespace"), str(obj, "metadata", "name")
	out := []pgHABlock{
		{Title: "Declared", Rows: []pgHARow{pgRow("Publication", pgHAMono(str(obj, "spec", "name"), "Not set")), pgHAClusterRow(obj, w), pgHADatabaseRow(obj, w),
			pgRow("Publishes", pgHAPublishes(obj)...), pgHAReclaim(obj), pgHADeclaredIn(obj, w)}},
		pgHAReconciled(obj),
	}
	everywhere := w
	if ov.far.ok && ov.far.data.Installed {
		everywhere = &ov.far.data
	}
	var paths []pgHALogicalPath
	for _, s := range pgHAList(everywhere, "subscriptions") {
		p := pgHALogicalPathOf(s, everywhere.list("clusters"), everywhere.list("publications"), everywhere.list("poolers"), nil)
		if p.pub != nil && p.pub.GetNamespace() == ns && p.pub.GetName() == name {
			paths = append(paths, p)
		}
	}
	b := pgHABlock{Title: "Subscribers", Hint: "Subscription objects Radar can see"}
	if len(paths) == 0 {
		b.Rows = pgHASay(pgLine(pgFaint(orDefault(pgHAUnavailable(w, "subscriptions", ns, "Subscriptions"),
			"No visible Subscription object reads this publication. Subscribers outside Radar's view, or created in SQL, are not listed."))))
		return append(out, b)
	}
	slots := pgHASlotsOf(ov.publisher)
	b.Draw = func(c *ui.Context) {
		p := a.pal()
		ui.Column(c).Gap(12).MinWidth(0).Children(func() {
			for i, x := range paths {
				ui.Column(c.Key(i)).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Base).MinWidth(0).Children(func() {
					a.pgHARows(c, p, x.compact(pgHASlotFact(x, slots)))
				})
			}
		})
	}
	return append(out, b)
}

// pgHASubscriptionPath joins the publisher's namespace when it is another.
func pgHASubscriptionPath(obj map[string]any, w *cnpgWorkspace, ov *cnpgOverviewState) pgHALogicalPath {
	ns := str(obj, "metadata", "namespace")
	var far *cnpgWorkspace
	if ov.farScope != "" && ov.far.ok && ov.far.data.Installed {
		far = &ov.far.data
	}
	both := func(key string) []*unstructured.Unstructured { return append(pgHAList(w, key), pgHAList(far, key)...) }
	return pgHALogicalPathOf(pgCluster(obj), both("clusters"), both("publications"), both("poolers"), func(at string) string {
		return pgHAUnavailable(cond(at == ns, w, far), "publications", at, "Publications")
	})
}

func pgHASubscriptionBlocks(obj map[string]any, w *cnpgWorkspace, ov *cnpgOverviewState) []pgHABlock {
	source := pgLine(pgFaint("Not set"))
	if pub := str(obj, "spec", "publicationName"); pub != "" {
		source = pgLine(pgTxt("Publication "), pgMono(pub))
		if ext := str(obj, "spec", "externalClusterName"); ext != "" {
			source.Runs = append(source.Runs, pgDim(" on external cluster "), pgMono(ext))
		}
	}
	path := pgHASubscriptionPath(obj, w, ov)
	return []pgHABlock{
		{Title: "Declared", Rows: []pgHARow{pgRow("Subscription", pgHAMono(str(obj, "spec", "name"), "Not set")), pgHAClusterRow(obj, w), pgHADatabaseRow(obj, w),
			pgRow("Subscribes to", source), pgHAReclaim(obj), pgHADeclaredIn(obj, w)}},
		pgHAReconciled(obj),
		{Title: "Replication path", Rows: path.detail(pgHASlotFact(path, pgHASlotsOf(ov.publisher)))},
	}
}
