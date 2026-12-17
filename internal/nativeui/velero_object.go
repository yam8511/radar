package nativeui

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

// The page and drawer of a Backup, Restore, Schedule or BackupStorageLocation
// (web/src/components/velero/VeleroDetailPage.tsx, VeleroPages.tsx): what they
// read, and the words of their facts. Nothing here says a backup would
// restore: Velero never tests a restore.

const (
	tabVeleroRuns     = "velero-runs"
	tabVeleroRestores = "velero-restores"
	tabVeleroBackups  = "velero-backups"
	tabVeleroContents = "velero-contents"
	tabVeleroLog      = "velero-log"
	tabVeleroVolumes  = "velero-volumes"
)

var veleroTabLabels = map[string]string{
	tabVeleroRuns: "Runs", tabVeleroRestores: "Restores", tabVeleroBackups: "Backups",
	tabVeleroContents: "Contents", tabVeleroLog: "Log", tabVeleroVolumes: "Volumes",
}

// veleroDetailKinds are the kinds with a page of their own, and the tab of the
// workspace that lists each.
var veleroDetailKinds = map[string]int{
	"Backup": veleroTabBackups, "Restore": veleroTabRestores, "Schedule": veleroTabSchedules, "BackupStorageLocation": veleroTabLocations,
}

func isVeleroDetail(item KindItem) bool {
	_, ok := veleroDetailKinds[item.Kind]
	return ok && item.Group == veleroGroup
}

// veleroExtraTabs are the tabs only the object's page has, after Overview.
func veleroExtraTabs(item KindItem) []string {
	if !isVeleroDetail(item) {
		return nil
	}
	switch item.Kind {
	case "Backup":
		return []string{tabVeleroRestores, tabVeleroContents, tabVeleroLog, tabVeleroVolumes}
	case "Restore":
		return []string{tabVeleroContents, tabVeleroLog, tabVeleroVolumes}
	case "Schedule":
		return []string{tabVeleroRuns}
	}
	return []string{tabVeleroBackups}
}

// --- What the object's tabs read ---

// vlObject is what the open Velero object's screens hold.
type vlObject struct {
	context string
	gen     int // of the object's own read
	due     map[string]time.Time

	runs   loaded[velerosvc.RunsResponse] // a schedule's backups, or a backup's restores
	stored loaded[veleroStored]           // the backups naming a location
	view   int                            // All or Failed

	messages    loaded[vlObjMessages]
	allMessages bool

	contents vlObjContentsView
	log      vlObjLogView
	volumes  vlObjVolumesView

	width float32 // of the open tab, as last laid out
	rows  ui.ListState
}

func (a *App) veleroObj(d *detailState) *vlObject {
	if d.velero == nil || d.velero.context != a.context {
		d.velero = &vlObject{context: a.context, due: map[string]time.Time{}}
		d.velero.log.wrap = true
	}
	return d.velero
}

// pollVeleroObject reads what the open Velero object's screens need, while
// they are drawn. What makes Velero create a DownloadRequest (messages,
// contents, log, volume records) is never read here.
func (a *App) pollVeleroObject(c *ui.Context, d *detailState) {
	if !isVeleroDetail(d.item) {
		return
	}
	o := a.veleroObj(d)
	if a.switching() || d.namespace == "" {
		return
	}
	a.pollVelero(c)
	if isVeleroSchedule(d.item) || isVeleroBackup(d.item) {
		a.pollVeleroOps(c, d)
	}
	if o.gen != d.gen {
		o.gen = d.gen
		delete(o.due, "stored")
	}
	ns, name := d.namespace, d.name
	switch d.item.Kind {
	case "Schedule":
		pollRead(a, o.due, "runs", &o.runs, veleroInterval, func(ctx context.Context) (velerosvc.RunsResponse, error) {
			return a.client.veleroRunsOf(ctx, "backups", ns, "schedule", name)
		}, nil)
	case "Backup":
		pollRead(a, o.due, "runs", &o.runs, veleroInterval, func(ctx context.Context) (velerosvc.RunsResponse, error) {
			return a.client.veleroRunsOf(ctx, "restores", ns, "backup", name)
		}, nil)
	case "BackupStorageLocation":
		a.readVeleroStored(d)
	}
	a.pollVeleroVolumes(c, d, o)
}

// readVeleroStored reads the backups of a location once, and again after the
// location itself was.
func (a *App) readVeleroStored(d *detailState) {
	o := a.veleroObj(d)
	ns, name := d.namespace, d.name
	pollRead(a, o.due, "stored", &o.stored, 24*time.Hour, func(ctx context.Context) (veleroStored, error) {
		var out veleroStored
		err := a.client.do(ctx, http.MethodGet, vlOpPath("backupstoragelocations", ns, name, "backups"), nil, &out)
		return out, err
	}, nil)
}

func (c *Client) veleroRunsOf(ctx context.Context, plural, namespace, by, name string) (velerosvc.RunsResponse, error) {
	var out velerosvc.RunsResponse
	err := c.do(ctx, http.MethodGet, "/velero/runs/"+plural, url.Values{"namespace": {namespace}, by: {name}}, &out)
	return out, err
}

// scheduleActivity is the reading of an open Schedule, read by its operations.
func (a *App) scheduleActivity(d *detailState) *loaded[velerosvc.ScheduleActivityResponse] {
	if o := a.veleroOps.obj; o != nil && o.d == d && isVeleroSchedule(d.item) {
		return &o.activity
	}
	return &loaded[velerosvc.ScheduleActivityResponse]{}
}

// headerStatus is the chip beside an object's name. A schedule's says what it
// is doing (late, held), which its phase does not: one can be Enabled and
// hours late.
func (a *App) headerStatus(d *detailState) (label string, tone Tone, detail string) {
	if act := a.scheduleActivity(d); act.ok {
		return scheduleBadge(act.data.Reading)
	}
	label, tone = statusFor(d.item, d.read.Resource)
	return label, tone, ""
}

// enterVeleroTab reads what a run recorded on opening its tab, each time, and
// never before.
func (a *App) enterVeleroTab(d *detailState) {
	if !isVeleroDetail(d.item) || !d.full {
		return
	}
	o := a.veleroObj(d)
	o.rows = ui.ListState{}
	switch d.tab {
	case tabVeleroContents:
		if !o.contents.read.loading {
			a.readVeleroContents(d)
		}
	case tabVeleroLog:
		if !o.log.read.loading {
			a.readVeleroLog(d)
		}
	case tabVeleroVolumes:
		if !o.volumes.record.loading {
			a.readVeleroVolumes(d)
		}
	}
}

func veleroPlural(item KindItem) string { return cond(item.Kind == "Restore", "restores", "backups") }

// --- Words ---

// vlObjTook is a duration in two units, zero ones included: 5h 0m, 3s.
func vlObjTook(start, end string) string {
	from, to := parseTime(start), parseTime(end)
	if from.IsZero() || to.IsZero() {
		return ""
	}
	s := int(max(0, to.Sub(from)).Seconds())
	switch {
	case s >= 86400:
		return fmt.Sprintf("%dd %dh", s/86400, s/3600%24)
	case s >= 3600:
		return fmt.Sprintf("%dh %dm", s/3600, s/60%60)
	case s >= 60:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	return fmt.Sprintf("%ds", s)
}

// vlObjMoment is a time from now, either way.
func vlObjMoment(iso string, now time.Time) string {
	t := parseTime(iso)
	switch {
	case t.IsZero():
		return "—"
	case t.After(now):
		return "in " + shortSpan(t.Sub(now))
	}
	return agoText(iso, now)
}

func vlObjExpired(iso string, now time.Time) bool {
	t := parseTime(iso)
	return !t.IsZero() && t.Before(now)
}

func vlObjLocal(iso string) string {
	if t := parseTime(iso); !t.IsZero() {
		return localTime(t)
	}
	return iso
}

// vlObjWhen is when a run finished and how long it took, or how far it got.
func vlObjWhen(obj map[string]any, now time.Time) string {
	start, end := str(obj, "status", "startTimestamp"), str(obj, "status", "completionTimestamp")
	switch {
	case end != "":
		took := vlObjTook(start, end)
		return "finished " + vlObjMoment(end, now) + cond(took != "", " · took "+took, "")
	case start != "":
		return "started " + vlObjMoment(start, now)
	}
	return ""
}

// vlObjRestoreExclusions are the kinds Velero itself excludes from every
// restore; they say nothing of what the user chose.
var vlObjRestoreExclusions = []string{"nodes", "events", "events.events.k8s.io", "backups.velero.io", "restores.velero.io",
	"resticrepositories.velero.io", "csinodes.storage.k8s.io", "volumeattachments.storage.k8s.io", "backuprepositories.velero.io"}

// vlObjRestoreNarrowed is whether resource or label filters narrow a restore.
func vlObjRestoreNarrowed(spec map[string]any) bool {
	s := maps.Clone(spec)
	if s == nil {
		return false
	}
	var kept []any
	for _, r := range vlOpStrings(spec["excludedResources"]) {
		if !slices.Contains(vlObjRestoreExclusions, r) {
			kept = append(kept, r)
		}
	}
	s["excludedResources"] = kept
	_, narrowed := vlOpSelects(s)
	return narrowed
}

func vlObjDeclared(narrowed bool) string {
	return cond(narrowed, "as declared · narrowed by resource or label filters", "as declared")
}

type vlObjTarget struct{ From, To string }

// vlObjTargets is where a restore puts things. A mapping for an excluded
// namespace does nothing, since Velero restores nothing from it.
func vlObjTargets(included, excluded []string, mapping map[string]string) (every bool, out []vlObjTarget) {
	if len(included) > 0 && !slices.Contains(included, "*") {
		for _, ns := range included {
			out = append(out, vlObjTarget{ns, mapping[ns]})
		}
		return false, out
	}
	for _, from := range slices.Sorted(maps.Keys(mapping)) {
		if !slices.Contains(excluded, from) {
			out = append(out, vlObjTarget{from, mapping[from]})
		}
	}
	return true, out
}

// vlObjInto is vlObjTargets as one line, for a list.
func vlObjInto(r velerosvc.RunRow) string {
	names := func(l *[]string) []string {
		if l == nil {
			return nil
		}
		return *l
	}
	excluded := names(r.ExcludedNamespaces)
	every, targets := vlObjTargets(names(r.IncludedNamespaces), excluded, r.NamespaceMapping)
	var named []string
	for _, t := range targets {
		named = append(named, t.From+cond(t.To != "", " → "+t.To, ""))
	}
	text := strings.Join(named, ", ")
	if every {
		text = "Every namespace in the backup" + cond(text != "", ", with "+text, "")
	}
	return text + cond(len(excluded) > 0, ", except "+strings.Join(excluded, ", "), "")
}

// vlObjLocation is a storage location's state as a page reads it. Missing is
// said only when the namespace's locations were read in full.
type vlObjLocation struct {
	loc     *vel.LocationReading
	text    string
	shade   pgHAShade
	missing bool
}

func vlObjLocationState(v *veleroView, ns, name string) vlObjLocation {
	if l, ok := v.location(ns, name); ok {
		switch l.Phase {
		case "Available":
			return vlObjLocation{loc: &l, text: "available", shade: shadeGood}
		case "":
			return vlObjLocation{loc: &l, text: "not validated yet", shade: shadeDim}
		}
		return vlObjLocation{loc: &l, text: strings.ToLower(l.Phase), shade: shadeBad}
	}
	if v.loaded && v.data.Coverage["backupStorageLocations"].State == "full" {
		return vlObjLocation{text: "not found: Velero has no such location", shade: shadeBad, missing: true}
	}
	return vlObjLocation{text: "not read", shade: shadeDim}
}

func (s vlObjLocation) line(ns, name string) pgHALine {
	who := pgTxt(name)
	if s.loc != nil {
		who = pgTo("BackupStorageLocation", veleroGroup, ns, name, name)
	}
	return pgLine(who, pgHARun{Text: "  " + s.text, Shade: s.shade})
}

var vlObjFinished = map[string]bool{"Completed": true, "PartiallyFailed": true}

// vlObjRestoreAnswer is whether a restore from this backup can work: "No" with
// the reason where that is certain, "" when nothing but a restore would tell.
func vlObjRestoreAnswer(backup map[string]any, at *vlObjLocation) (text string, uncertain bool) {
	phase := str(backup, "status", "phase")
	switch {
	case at != nil && at.missing:
		return "No: its storage location doesn’t exist", false
	case at != nil && at.loc != nil && at.loc.Phase == "Unavailable":
		return "No: its storage location is unavailable, and Velero refuses a restore from an unavailable location", false
	case phase == "Deleting" || str(backup, "metadata", "deletionTimestamp") != "":
		return "Uncertain: it is being deleted, so its contents may already be gone from storage", true
	case vlObjFinished[phase]:
		return "", false
	case phase == "Failed":
		return "Uncertain: the backup failed after it started. Some contents may have reached storage.", true
	case phase == "" || phase == "New":
		return "Not yet: Velero hasn’t started the backup.", false
	}
	return "Wait for the backup to finish. Its stored contents may still be incomplete.", true
}

var vlObjZoneLabels = map[string][2]string{
	"cron":          {"set in the cron expression", "The cron expression names its own zone (CRON_TZ= or TZ=)."},
	"server":        {"the Velero server’s time zone", "The Velero server Deployment sets TZ, and its rollout is complete."},
	"serverDefault": {"the Velero server’s time zone", "The Velero server runs in UTC: its Deployment sets no TZ, or sets TZ=UTC."},
	"inferred":      {"inferred from a backup’s name", "An offset read from the name of the backup the schedule last submitted, which Velero writes in its local time. An offset carries no daylight-saving rules."},
	"unknown":       {"assumed: the Velero server’s zone is unknown", "Radar couldn’t read the Velero server’s zone, so times are estimated in UTC."},
}

func vlObjZone(z vel.Zone) (label, detail string) {
	l, ok := vlObjZoneLabels[string(z.Source)]
	if !ok {
		return string(z.Source), ""
	}
	return l[0], l[1]
}

// vlObjNextRunTip is the moment of the next run, and why it is an estimate
// when it is one.
func vlObjNextRunTip(s vel.ScheduleReading) string {
	if s.NextRun == nil {
		return ""
	}
	at := localTime(*s.NextRun)
	if s.NextRunCertain {
		return at
	}
	var why []string
	if s.DayMatch == "unknown" {
		why = append(why, dayMatchUnknown)
	}
	if !zoneConfirmed(s.Zone) {
		_, detail := vlObjZone(s.Zone)
		why = append(why, detail)
	}
	return at + " · an estimate: " + strings.Join(why, " ")
}

var vlObjDefaultDetail = map[string]string{
	"spec":    "A location in this namespace sets spec.default.",
	"server":  "No location sets spec.default; the Velero server’s --default-backup-storage-location names it.",
	"unknown": "No location sets spec.default, and Radar couldn’t read the Velero server’s flags.",
	"none":    "No location sets spec.default and the Velero server’s --default-backup-storage-location is empty, so a backup that names no location fails.",
}

func vlObjDefault(l vel.LocationReading) (text, detail string) {
	detail = vlObjDefaultDetail[string(l.DefaultSource)]
	switch {
	case l.Default:
		return "Yes", detail
	case string(l.DefaultSource) == "unknown":
		return "Unknown", detail
	}
	return "No", detail
}

// vlObjBucket is "s3://bucket/prefix" for the providers with a URL scheme.
func vlObjBucket(provider, bucket, prefix string) string {
	if bucket == "" {
		return ""
	}
	scheme := map[string]string{"aws": "s3://", "gcp": "gs://"}[strings.TrimPrefix(provider, "velero.io/")]
	return scheme + bucket + cond(prefix != "", "/"+strings.TrimLeft(prefix, "/"), "")
}

// vlObjOutcomes counts runs by outcome.
func vlObjOutcomes(runs []velerosvc.RunRow) string {
	completed, failed := 0, 0
	for _, r := range runs {
		switch {
		case r.Phase == "Completed":
			completed++
		case veleroFailedPhases[r.Phase]:
			failed++
		}
	}
	other := len(runs) - completed - failed
	if len(runs) > 0 && other == 0 && failed == 0 {
		return "all completed"
	}
	out := strconv.Itoa(completed) + " completed"
	if failed > 0 {
		out += fmt.Sprintf(" · %d failed or partially failed", failed)
	}
	if other > 0 {
		out += fmt.Sprintf(" · %d other", other)
	}
	return out
}

func vlObjFailed(runs []velerosvc.RunRow) []velerosvc.RunRow {
	var out []velerosvc.RunRow
	for _, r := range runs {
		if veleroFailedPhases[r.Phase] {
			out = append(out, r)
		}
	}
	return out
}

// vlObjPartial is whether a read of runs left some out, so its counts are
// lower bounds.
func vlObjPartial(q *loaded[velerosvc.RunsResponse]) bool {
	return q.ok && (coverageIncomplete(q.data.Coverage.State) || q.data.Truncated)
}

// vlObjBounded is a count over what was read.
func vlObjBounded(n int, q *loaded[velerosvc.RunsResponse]) string {
	return cond(n > 0 && (!q.ok || vlObjPartial(q)), "≥", "") + strconv.Itoa(n)
}

func vlObjCapital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// vlObjRunsEmpty is why a list of runs is empty, or that what was read holds
// no match.
func vlObjRunsEmpty(q *loaded[velerosvc.RunsResponse], noun, filtered string) string {
	if !q.ok {
		if q.err == nil {
			return "Loading " + noun + "…"
		}
		return vlObjCapital(noun) + " could not be read: " + q.err.Error()
	}
	cov := q.data.Coverage
	switch {
	case coverageIncomplete(cov.State):
		return filtered + " in what Radar could read (" + coverageLabel(&cov) + ")."
	case len(q.data.Runs) == 0:
		return pgCoverageEmpty(&cov, noun)
	case q.data.Truncated:
		return fmt.Sprintf("%s in the newest %s.", filtered, groupDigits(len(q.data.Runs)))
	}
	return filtered + "."
}

// vlObjRunsNotes is what is said above a list of runs whose read failed or
// left some out.
func vlObjRunsNotes(q *loaded[velerosvc.RunsResponse], noun string) []string {
	if !q.ok {
		return nil
	}
	var out []string
	if q.err != nil {
		out = append(out, "The last refresh of "+noun+" failed ("+q.err.Error()+"); what is shown is from before it.")
	}
	if coverageIncomplete(q.data.Coverage.State) {
		out = append(out, "Some "+noun+" were not read: "+coverageLabel(&q.data.Coverage)+". Counts are lower bounds.")
	}
	if q.data.Truncated {
		out = append(out, fmt.Sprintf("Only the newest %d of %d %s are listed.", len(q.data.Runs), q.data.Total, noun))
	}
	return out
}

func groupDigits(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// vlObjStoredTotal is how many backups name a location: the list is capped.
func vlObjStoredTotal(s veleroStored) int { return max(s.Stored, len(s.Backups)) }

func vlObjStoredFailed(s veleroStored) int {
	n := 0
	for _, b := range s.Backups {
		if veleroFailedPhases[b.Phase] {
			n++
		}
	}
	return n
}
