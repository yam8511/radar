package nativeui

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The rules of the backup and recovery surfaces: what an object records, and
// what can and cannot be concluded from it (docs/cnpg.md).

func pgRecMeta(obj map[string]any) (ns, name string) {
	return str(obj, "metadata", "namespace"), str(obj, "metadata", "name")
}

func pgRecIs(obj map[string]any, group string) bool {
	return strings.HasPrefix(str(obj, "apiVersion"), group+"/")
}

func pgRecMatches(backup, cluster map[string]any) bool {
	if backup == nil || cluster == nil {
		return false
	}
	return cnpgrules.BackupMatchesCluster(pgCluster(backup), pgCluster(cluster))
}

func pgRecUTC(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") + " UTC" }

func pgRecFormatUTC(iso string) string {
	if t := parseTime(iso); !t.IsZero() {
		return pgRecUTC(t)
	}
	return iso
}

// pgRecURL is the form two URLs are compared in; ok is false for one that
// cannot be compared, which then matches nothing.
func pgRecURL(value string) (string, bool) {
	if value == "" {
		return "", true
	}
	if strings.ContainsAny(value, `\?#`) || !strings.Contains(value, "://") {
		return "", false
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	port := u.Port()
	if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n)
	}
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[strings.ToLower(u.Scheme)]
	}
	path := value[strings.Index(value, "://")+3:]
	if i := strings.Index(path, "/"); i >= 0 {
		path = strings.TrimRight(path[i:], "/")
	} else {
		path = ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port + path, true
}

// --- Backup runs ---

const pgRecRunWindow = 7 * 24 * time.Hour

func pgRecInFlight(b map[string]any) bool {
	phase := str(b, "status", "phase")
	return phase != "completed" && phase != "failed"
}

func pgRecRunTime(b map[string]any) time.Time {
	return parseTime(firstNonEmpty(str(b, "status", "stoppedAt"), str(b, "status", "startedAt"), str(b, "metadata", "creationTimestamp")))
}

func pgRecRunStart(b map[string]any) time.Time {
	return parseTime(firstNonEmpty(str(b, "status", "startedAt"), str(b, "metadata", "creationTimestamp")))
}

// pgRecRuns are the runs of the last week and every one still in flight,
// newest first.
func pgRecRuns(backups []map[string]any, now time.Time) []map[string]any {
	var out []map[string]any
	for _, b := range backups {
		at := pgRecRunTime(b)
		if pgRecIs(b, cnpgGroup) && (pgRecInFlight(b) || (!at.IsZero() && now.Sub(at) <= pgRecRunWindow)) {
			out = append(out, b)
		}
	}
	slices.SortStableFunc(out, func(a, b map[string]any) int { return pgRecRunTime(b).Compare(pgRecRunTime(a)) })
	return out
}

func pgRecRunFailed(b map[string]any) bool {
	_, tone := pgBackupStatus(b)
	return tone == ToneUnhealthy
}

func pgRecRunDetail(b map[string]any) string {
	var parts []string
	if m := pgBackupMethod(b); m != "" {
		parts = append(parts, m)
	}
	start, stop := pgRecRunStart(b), parseTime(str(b, "status", "stoppedAt"))
	if !start.IsZero() && !stop.IsZero() && !stop.Before(start) {
		parts = append(parts, "took "+longSpan(stop.Sub(start)))
	}
	return orDefault(strings.Join(parts, " · "), "—")
}

// pgRecFromSchedule says the schedule created the Backup. An owner reference
// must match by UID: a schedule recreated under the same name did not create
// the old one's Backups. The label carries only a name, so it answers only
// when no such reference exists.
func pgRecFromSchedule(b, schedule map[string]any) bool {
	ns, name := pgRecMeta(schedule)
	if !pgRecIs(b, cnpgGroup) || str(b, "metadata", "namespace") != ns {
		return false
	}
	owned := false
	for _, ref := range list(b, "metadata", "ownerReferences") {
		if str(ref, "kind") != "ScheduledBackup" || !pgRecIs(ref, cnpgGroup) {
			continue
		}
		owned = true
		if uid := str(schedule, "metadata", "uid"); uid != "" && str(ref, "name") == name && str(ref, "uid") == uid {
			return true
		}
	}
	return !owned && strMap(b, "metadata", "labels")["cnpg.io/scheduled-backup"] == name
}

func pgRecLastOf(schedule map[string]any, backups []map[string]any) map[string]any {
	var last map[string]any
	for _, b := range backups {
		if pgRecFromSchedule(b, schedule) && (last == nil || pgRecRunStart(b).After(pgRecRunStart(last))) {
			last = b
		}
	}
	return last
}

// pgRecLast is when a schedule last ran and how that run ended.
type pgRecLast struct {
	at   time.Time
	text string
	tone Tone
}

// pgRecLastRun reads the newest Backup the schedule created; its own
// lastScheduleTime says only that it fired. Settled Backups older than a week
// are not loaded, so the newest one here can be from an earlier run.
func pgRecLastRun(schedule map[string]any, backups []map[string]any, readable bool) pgRecLast {
	fired := parseTime(str(schedule, "status", "lastScheduleTime"))
	last := pgRecLastOf(schedule, backups)
	switch {
	case last == nil && fired.IsZero():
		return pgRecLast{}
	case last == nil:
		return pgRecLast{at: fired, text: cond(readable, "no Backup found for it", "outcome needs list backups")}
	}
	started := pgRecRunStart(last)
	if !fired.IsZero() && !started.IsZero() && started.Before(fired.Add(-2*time.Minute)) {
		return pgRecLast{at: fired, text: "its Backup is not loaded"}
	}
	text, tone := pgBackupStatus(last)
	if started.IsZero() {
		started = fired
	}
	return pgRecLast{at: started, text: strings.ToLower(text), tone: tone}
}

// pgRecScheduleState is a schedule's state, and why it cannot run when the
// Cluster declares no destination for its method.
func pgRecScheduleState(s map[string]any, clusters []*unstructured.Unstructured, backups []map[string]any, now time.Time) (text string, tone Tone, blocker string) {
	blocker = scheduleBlocker(pgCluster(s), clusters)
	if pgSuspended(s) || pgOverdue(s, now) > 0 {
		text, tone = pgScheduleStatus(s)
		return text, tone, blocker
	}
	if blocker != "" || str(s, "status", "lastScheduleTime") != "" || pgRecLastOf(s, backups) != nil {
		return "Enabled", ToneNeutral, blocker
	}
	return "Enabled · not run yet", ToneNeutral, blocker
}

// --- Destinations ---

type pgRecHealth struct {
	text, evidence string
	tone           Tone
}

// pgRecStoreHealth infers an ObjectStore's upload health from the clusters
// that archive to it now: the store publishes none of its own.
func pgRecStoreHealth(store map[string]any, users []map[string]any) pgRecHealth {
	if len(users) == 0 {
		return pgRecHealth{text: "Unknown", evidence: "No visible cluster uses this store"}
	}
	windows := map[string]pgWindow{}
	for _, w := range pgWindows(store) {
		windows[w.server] = w
	}
	var archiving, notArchiving, failedBackup []string
	failing := 0
	for _, u := range users {
		name := str(u, "metadata", "name")
		p, _ := cnpgrules.ParseBackupDeclaration(pgCluster(u)).BarmanPlugin()
		state := str(conditionOf(u, "ContinuousArchiving"), "status")
		switch state {
		case "True":
			archiving = append(archiving, name)
		case "False":
			notArchiving = append(notArchiving, name)
		}
		if windows[p.ServerName].failing {
			failedBackup = append(failedBackup, name)
		}
		if state == "False" || windows[p.ServerName].failing {
			failing++
		}
	}
	switch {
	case failing > 0:
		var parts []string
		if len(notArchiving) > 0 {
			parts = append(parts, "WAL archiving failing on "+strings.Join(notArchiving, ", "))
		}
		if len(failedBackup) > 0 {
			parts = append(parts, "a backup failed after the last success for "+strings.Join(failedBackup, ", "))
		}
		text := "Uploads failing"
		if failing < len(users) {
			text = fmt.Sprintf("Uploads failing for %d of %d clusters", failing, len(users))
		}
		return pgRecHealth{text, "Inferred: " + strings.Join(parts, "; "), ToneUnhealthy}
	case len(archiving) == len(users):
		return pgRecHealth{"Uploads succeeding", "Inferred from WAL archiving on " + strings.Join(archiving, ", "), ToneHealthy}
	case len(archiving) > 0:
		return pgRecHealth{text: "No failures reported", evidence: "Archiving on " + strings.Join(archiving, ", ") + "; no archiving result from the others"}
	}
	return pgRecHealth{text: "No failures reported", evidence: "Its clusters report no archiving result yet"}
}

func pgRecStoreUsers(store map[string]any, clusters []map[string]any) []map[string]any {
	ns, name := pgRecMeta(store)
	var out []map[string]any
	for _, c := range clusters {
		if str(c, "metadata", "namespace") != ns || !pgRecIs(c, cnpgGroup) {
			continue
		}
		if p, ok := cnpgrules.ParseBackupDeclaration(pgCluster(c)).BarmanPlugin(); ok && p.ObjectStore == name {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b map[string]any) int {
		return strings.Compare(str(a, "metadata", "name"), str(b, "metadata", "name"))
	})
	return out
}

// pgRecArchive is one WAL archive: an ObjectStore's server, or an in-tree
// object store's path.
type pgRecArchive struct {
	store  string // the ObjectStore; "" for an in-tree archive
	inTree map[string]any
	server string
}

func pgRecArchiveMatches(cluster map[string]any, a pgRecArchive) bool {
	if cluster == nil {
		return false
	}
	if a.store != "" {
		p, ok := cnpgrules.ParseBackupDeclaration(pgCluster(cluster)).BarmanPlugin()
		return ok && p.ObjectStore == a.store && orDefault(p.ServerName, str(cluster, "metadata", "name")) == a.server
	}
	own := func(key string) string { return str(cluster, "spec", "backup", "barmanObjectStore", key) }
	path := str(a.inTree, "destinationPath")
	if own("destinationPath") == "" || path == "" || firstNonEmpty(own("serverName"), str(cluster, "metadata", "name")) != a.server {
		return false
	}
	return pgRecSameURL(own("destinationPath"), path) && pgRecSameURL(own("endpointURL"), str(a.inTree, "endpointURL"))
}

func pgRecSameURL(a, b string) bool {
	x, okX := pgRecURL(a)
	y, okY := pgRecURL(b)
	return okX && okY && x == y
}

// --- Restore validation ---

const pgRecValidationAnnotation = "radar.skyhook.io/restore-validation"

type pgRecNoteRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	UID       string `json:"uid"`
	Verified  bool   `json:"verified"`
}

type pgRecNote struct {
	Version    int           `json:"version"`
	RecordedAt string        `json:"recordedAt"`
	RecordedBy string        `json:"recordedBy"`
	Checked    string        `json:"checked"`
	TargetTime string        `json:"targetTime"`
	Source     *pgRecNoteRef `json:"source"`
	Target     *pgRecNoteRef `json:"target"`
}

// pgRecNoteOf is the validation note recorded on a restored Cluster. One in
// another format is skipped, and so is one copied from another Cluster.
func pgRecNoteOf(cluster map[string]any) *pgRecNote {
	raw := strMap(cluster, "metadata", "annotations")[pgRecValidationAnnotation]
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var n pgRecNote
	if json.Unmarshal([]byte(raw), &n) != nil || n.Version != 1 || n.RecordedAt == "" || n.Checked == "" {
		return nil
	}
	if n.Target != nil && n.Target.UID != "" && n.Target.UID != str(cluster, "metadata", "uid") {
		return nil
	}
	return &n
}

func (n *pgRecNote) about(cluster map[string]any) bool {
	return n != nil && n.Source != nil && n.Source.UID != "" && n.Source.UID == str(cluster, "metadata", "uid")
}

// pgRecRestoredFrom says restored declares a recovery that can be of this
// live cluster, leaving out what is known to be about a predecessor of it.
func pgRecRestoredFrom(restored, cluster map[string]any, backups []map[string]any) bool {
	ns, name := pgRecMeta(cluster)
	rns, rname := pgRecMeta(restored)
	recovery, _ := dig(restored, "spec", "bootstrap", "recovery").(map[string]any)
	if rns != ns || rname == name || recovery == nil {
		return false
	}
	created := parseTime(str(cluster, "metadata", "creationTimestamp"))
	before := func(s string) bool {
		t := parseTime(s)
		return !t.IsZero() && !created.IsZero() && t.Before(created)
	}
	if before(str(restored, "metadata", "creationTimestamp")) || before(str(recovery, "recoveryTarget", "targetTime")) {
		return false
	}
	if n := pgRecNoteOf(restored); n != nil && n.Source != nil && n.Source.UID != "" && !n.about(cluster) {
		return false
	}
	if from := str(recovery, "backup", "name"); from != "" {
		for _, b := range backups {
			if bns, bname := pgRecMeta(b); bns == ns && bname == from {
				return pgRecMatches(b, cluster)
			}
		}
		return false
	}
	sourceName := str(recovery, "source")
	var archive pgRecArchive
	for _, e := range list(restored, "spec", "externalClusters") {
		if str(e, "name") != sourceName {
			continue
		}
		if str(e, "plugin", "name") == cnpgrules.BarmanPluginName && str(e, "plugin", "parameters", "barmanObjectName") != "" {
			archive = pgRecArchive{store: str(e, "plugin", "parameters", "barmanObjectName"), server: orDefault(str(e, "plugin", "parameters", "serverName"), sourceName)}
		} else if in, _ := e["barmanObjectStore"].(map[string]any); in != nil {
			archive = pgRecArchive{inTree: in, server: orDefault(str(in, "serverName"), sourceName)}
		}
		break
	}
	if !pgRecArchiveMatches(cluster, archive) {
		return false
	}
	id := str(recovery, "recoveryTarget", "backupID")
	if id == "" {
		return true
	}
	pinned := false
	for _, b := range backups {
		if str(b, "metadata", "namespace") == ns && str(b, "spec", "cluster", "name") == name && str(b, "status", "backupId") == id {
			if pgRecMatches(b, cluster) {
				return true
			}
			pinned = true
		}
	}
	return !pinned
}

// pgRecValidation is what is known of a restore test of this cluster's
// backups, and the Cluster it was restored into.
func pgRecValidation(cluster map[string]any, clusters, backups []map[string]any, backupsReadable bool) (fact, *veleroRef) {
	ns := str(cluster, "metadata", "namespace")
	into := func(c map[string]any) *veleroRef {
		rns, rname := pgRecMeta(c)
		return &veleroRef{Kind: "Cluster", Group: cnpgGroup, Namespace: rns, Name: rname}
	}
	var restored []map[string]any
	var noted map[string]any
	var note *pgRecNote
	for _, c := range clusters {
		if !pgRecRestoredFrom(c, cluster, backups) {
			continue
		}
		restored = append(restored, c)
		if n := pgRecNoteOf(c); n.about(cluster) && (note == nil || parseTime(n.RecordedAt).After(parseTime(note.RecordedAt))) {
			noted, note = c, n
		}
	}
	if note != nil {
		by := "by a user Radar could not identify"
		if note.RecordedBy != "" {
			by = "by " + note.RecordedBy
		}
		target := ""
		if note.TargetTime != "" {
			target = " (target " + note.TargetTime + ")"
		}
		checked := note.Checked
		if r := []rune(checked); len(r) > 140 {
			checked = string(r[:140]) + "…"
		}
		return fact{Text: "Validation recorded", At: parseTime(note.RecordedAt),
			Source: fmt.Sprintf("Recorded %s on %s%s: %s. A person's note, not a check Radar ran.", by, str(noted, "metadata", "name"), target, checked)}, into(noted)
	}
	if len(restored) == 0 {
		// A recovery by Backup name is attributable only when that Backup could be read.
		if !backupsReadable {
			for _, c := range clusters {
				if cns, cname := pgRecMeta(c); cns == ns && cname != str(cluster, "metadata", "name") && str(c, "spec", "bootstrap", "recovery", "backup", "name") != "" {
					return fact{Text: "Unknown: no access to Backups", Unknown: true, Source: "A Cluster in " + ns + " recovers from a Backup Radar cannot read"}, nil
				}
			}
		}
		return fact{Text: "None recorded", Unknown: true, Source: "Kubernetes does not record restore tests"}, nil
	}
	r := restored[0]
	rname := str(r, "metadata", "name")
	fromArchive := str(r, "spec", "bootstrap", "recovery", "source") != ""
	from := cond(fromArchive, "the same archive currently configured for this Cluster", "this cluster's backups")
	if n64(r, "status", "readyInstances") <= 0 {
		return fact{Text: cond(fromArchive, "Archive recovery", "Recovery") + " declared in " + rname, Unknown: true,
			Source: "Cluster " + rname + " bootstraps from " + from + " but has no ready instance yet"}, into(r)
	}
	return fact{Text: cond(fromArchive, "Archive restored", "Restored") + " into " + rname,
		Source: fmt.Sprintf("Cluster %s bootstrapped from %s and has ready instances · created %s. No validation note is recorded on it; this proves one recovery, not that today's backups restore.",
			rname, from, orDefault(str(r, "metadata", "creationTimestamp"), "unknown"))}, into(r)
}

// --- Archiving repair ---

type pgRecSecret struct{ secret, key, what string }

type pgRecDestination struct {
	path, endpoint string
	secrets        []pgRecSecret
	identity       string // credentials come from the workload's identity
	declaredIn     string
}

// pgRecDestinationOf reads where an object store configuration writes and
// which Secrets hold its credentials. Secrets are named, never read.
func pgRecDestinationOf(config map[string]any, declaredIn string) pgRecDestination {
	d := pgRecDestination{path: str(config, "destinationPath"), endpoint: str(config, "endpointURL"), declaredIn: declaredIn}
	for _, f := range [][3]string{
		{"s3Credentials", "accessKeyId", "S3 access key ID"},
		{"s3Credentials", "secretAccessKey", "S3 secret access key"},
		{"s3Credentials", "region", "S3 region"},
		{"s3Credentials", "sessionToken", "S3 session token"},
		{"azureCredentials", "connectionString", "Azure connection string"},
		{"azureCredentials", "storageAccount", "Azure storage account"},
		{"azureCredentials", "storageKey", "Azure storage key"},
		{"azureCredentials", "storageSasToken", "Azure SAS token"},
		{"googleCredentials", "applicationCredentials", "Google application credentials"},
	} {
		if name := str(config, f[0], f[1], "name"); name != "" {
			d.secrets = append(d.secrets, pgRecSecret{name, str(config, f[0], f[1], "key"), f[2]})
		}
	}
	if name := str(config, "endpointCA", "name"); name != "" {
		d.secrets = append(d.secrets, pgRecSecret{name, str(config, "endpointCA", "key"), "endpoint CA bundle"})
	}
	switch {
	case dig(config, "s3Credentials", "inheritFromIAMRole") == true:
		d.identity = "the Pod’s IAM role (inheritFromIAMRole)"
	case dig(config, "azureCredentials", "inheritFromAzureAD") == true:
		d.identity = "the Pod’s Azure AD workload identity (inheritFromAzureAD)"
	case dig(config, "googleCredentials", "gkeEnvironment") == true:
		d.identity = "the GKE workload identity (gkeEnvironment)"
	}
	return d
}

// pgRecResumed is when archiving resumed, at the latest: the later of the last
// failure seen and the condition turning True. Zero when neither is known.
func pgRecResumed(cluster map[string]any, failedAt time.Time) time.Time {
	c := conditionOf(cluster, "ContinuousArchiving")
	if str(c, "status") != "True" {
		return failedAt
	}
	if since := parseTime(str(c, "lastTransitionTime")); since.After(failedAt) {
		return since
	}
	return failedAt
}

var pgRecWALFile = regexp.MustCompile(`^[0-9A-Fa-f]{24}$`)

// pgRecWALAfter says WAL file a comes after b. The last 16 digits are the
// segment's position, which keeps increasing across timelines; known is false
// when either is not a WAL file's name.
func pgRecWALAfter(a, b string) (after, known bool) {
	if !pgRecWALFile.MatchString(a) || !pgRecWALFile.MatchString(b) {
		return false, false
	}
	return strings.ToUpper(a[8:]) > strings.ToUpper(b[8:]), true
}

type pgRecBaseState int

const (
	pgRecBaseUnread pgRecBaseState = iota
	pgRecBaseNone
	pgRecBaseVerified
	pgRecBaseBefore
	pgRecBaseUnverifiable
)

type pgRecBase struct {
	state     pgRecBaseState
	backup    map[string]any
	failedWAL string
	// noFailedWAL says which side of the comparison could not be read: the
	// failed WAL's name, or else the Backup's first.
	noFailedWAL bool
}

// pgRecBaseAfter is whether a restore can start after the failure without any
// WAL that failed to archive. A Backup started after archiving resumed can
// still begin earlier in the WAL — it is taken from a standby by default, and
// a lagging one begins where it has replayed to — so its own first WAL
// decides. plugin is the archiver, "" for the in-tree one.
func pgRecBaseAfter(ns, name string, backups []map[string]any, read bool, boundary time.Time, plugin, failedWAL string) pgRecBase {
	if !read {
		return pgRecBase{state: pgRecBaseUnread}
	}
	after := pgRecBackupsAfter(ns, name, backups, boundary, plugin)
	if len(after) == 0 {
		return pgRecBase{state: pgRecBaseNone}
	}
	if !pgRecWALFile.MatchString(failedWAL) {
		return pgRecBase{state: pgRecBaseUnverifiable, backup: after[0], noFailedWAL: true}
	}
	for _, b := range after {
		if ok, _ := pgRecWALAfter(str(b, "status", "beginWal"), failedWAL); ok {
			return pgRecBase{state: pgRecBaseVerified, backup: b, failedWAL: failedWAL}
		}
	}
	if _, known := pgRecWALAfter(str(after[0], "status", "beginWal"), failedWAL); known {
		return pgRecBase{state: pgRecBaseBefore, backup: after[0], failedWAL: failedWAL}
	}
	return pgRecBase{state: pgRecBaseUnverifiable, backup: after[0]}
}

// pgRecBackupsAfter are the completed Backups started after boundary, newest
// first, that a restore can start from with this cluster's archive: written by
// the same archiver, or a volume snapshot.
func pgRecBackupsAfter(ns, name string, backups []map[string]any, boundary time.Time, plugin string) []map[string]any {
	var out []map[string]any
	for _, b := range backups {
		method := orDefault(pgBackupMethod(b), "barmanObjectStore")
		same := method == "volumeSnapshot"
		if plugin != "" {
			same = same || (method == "plugin" && str(b, "spec", "pluginConfiguration", "name") == plugin)
		} else {
			same = same || method == "barmanObjectStore"
		}
		started := parseTime(str(b, "status", "startedAt"))
		if same && !boundary.IsZero() && started.After(boundary) && pgRecIs(b, cnpgGroup) && str(b, "metadata", "namespace") == ns &&
			str(b, "spec", "cluster", "name") == name && str(b, "status", "phase") == "completed" {
			out = append(out, b)
		}
	}
	slices.SortStableFunc(out, func(a, b map[string]any) int {
		return parseTime(str(b, "status", "startedAt")).Compare(parseTime(str(a, "status", "startedAt")))
	})
	return out
}

// --- Schedules ---

type pgRecSimple struct{ frequency, time, day string }

var pgRecSimpleCron = regexp.MustCompile(`^0 (\d|[1-5]\d) (\d|1\d|2[0-3]) (\*|[1-9]|[12]\d|3[01]) \* (\*|[0-6])$`)

// pgRecSimpleOf reads a schedule the Daily / Weekly / Monthly form can show.
func pgRecSimpleOf(cron string) (pgRecSimple, bool) {
	m := pgRecSimpleCron.FindStringSubmatch(cron)
	if m == nil || (m[3] != "*" && m[4] != "*") {
		return pgRecSimple{}, false
	}
	pad := func(s string) string { return cond(len(s) == 1, "0"+s, s) }
	s := pgRecSimple{"Daily", pad(m[2]) + ":" + pad(m[1]), "1"}
	if m[3] != "*" {
		s.frequency, s.day = "Monthly", m[3]
	} else if m[4] != "*" {
		s.frequency, s.day = "Weekly", m[4]
	}
	return s, true
}

// cron is the schedule's expression; ok is false while the time is not one.
func (s pgRecSimple) cron() (string, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s.time))
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("0 %d %d %s * %s", t.Minute(), t.Hour(), cond(s.frequency == "Monthly", s.day, "*"), cond(s.frequency == "Weekly", s.day, "*")), true
}

// pgRecBasis says why the first run is when it is.
func pgRecBasis(p cnpgsvc.CNPGSchedulePreview) string {
	clock, declared := "Operator clock is not established; upcoming times assume UTC.", false
	if p.Clock != nil {
		clock, declared = orDefault(p.Clock.Source, clock), p.Clock.Declared
	}
	if p.Suspended {
		return "Suspended: nothing runs until it is resumed. " + clock
	}
	out := "Counted from now; the operator starts counting at its first check. " + clock
	if p.Basis == "lastCheckTime" {
		out = "Counted from the operator's last check (status.lastCheckTime). " + clock
	}
	if p.RunsImmediately {
		out += cond(declared, " A run is due on the declared clock.", " A run is due in this UTC estimate.") + " The operator takes at most one catch-up backup."
	}
	return out
}

// pgRecName shortens base so that the name with its suffix stays in a label's
// 63 characters.
func pgRecName(base string, keep int, suffix string) string {
	if len(base) > keep {
		base = base[:keep]
	}
	return strings.TrimRight(base, "-.") + suffix
}
