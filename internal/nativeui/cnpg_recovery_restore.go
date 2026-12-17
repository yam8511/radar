package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

type pgRecSourceKind int

const (
	pgRecFromStore pgRecSourceKind = iota
	pgRecFromInTree
	pgRecFromBackup
)

// pgRecSource is where a restore reads from. Plugin backups are restored
// through the ObjectStore with the backup's ID pinned: CloudNativePG restores
// a bootstrap.recovery.backup reference only from in-tree or snapshot backups.
// A snapshot restores its own consistent point; replaying WAL past it needs a
// WAL archive, which this restore does not configure.
type pgRecSource struct {
	kind       pgRecSourceKind
	store      string
	server     string
	inTree     map[string]any
	backup     string // the Backup's name, for a plugin Backup too
	backupID   string
	backupEnd  string
	snapshot   bool
	major      int64
	clusterUID string // of the cluster that took a plugin Backup
}

func (s pgRecSource) archive() pgRecArchive {
	if s.kind == pgRecFromInTree {
		return pgRecArchive{inTree: s.inTree, server: s.server}
	}
	return pgRecArchive{store: s.store, server: s.server}
}

// pins says the source is one base backup in an archive.
func (s pgRecSource) pins() bool { return s.kind == pgRecFromStore && s.backupID != "" }

func (s pgRecSource) describe() string {
	switch {
	case s.kind == pgRecFromStore && s.backup != "":
		return fmt.Sprintf("Backup %s (ID %s) in ObjectStore %s", s.backup, s.backupID, s.store)
	case s.kind == pgRecFromStore:
		return "ObjectStore " + s.store + " · server " + s.server
	case s.kind == pgRecFromInTree:
		return "Barman object store (in-tree) · server " + s.server
	case s.snapshot:
		return "Backup " + s.backup + " (volume snapshot)"
	}
	return "Backup " + s.backup
}

type pgRecTargetKind int

const (
	pgRecLatest pgRecTargetKind = iota
	pgRecTime
	pgRecBackupEnd
)

// targets are the recovery targets the manifest can deliver, the default first.
func (s pgRecSource) targets() []pgRecTargetKind {
	switch {
	case s.kind == pgRecFromBackup && s.snapshot:
		return []pgRecTargetKind{pgRecBackupEnd}
	case s.pins():
		return []pgRecTargetKind{pgRecBackupEnd, pgRecLatest, pgRecTime}
	}
	return []pgRecTargetKind{pgRecLatest, pgRecTime}
}

func pgRecMethodIs(b map[string]any, method string) bool {
	return str(b, "spec", "method") == method || str(b, "status", "method") == method
}

func pgRecEnd(b map[string]any) string {
	return firstNonEmpty(str(b, "status", "stoppedAt"), str(b, "status", "startedAt"))
}

// pgRecPluginOf is the plugin a Backup ran through.
func pgRecPluginOf(b map[string]any) string {
	if str(b, "spec", "method") != "plugin" {
		return ""
	}
	return str(b, "spec", "pluginConfiguration", "name")
}

func pgRecBarman(cluster map[string]any) cnpgrules.BackupPlugin {
	if cluster == nil {
		return cnpgrules.BackupPlugin{}
	}
	p, _ := cnpgrules.ParseBackupDeclaration(pgCluster(cluster)).BarmanPlugin()
	return p
}

// pgRecRecordedArchive is the in-tree archive a Backup recorded writing to.
// Its restore reads WAL from there too, whatever the Cluster declares today.
func pgRecRecordedArchive(b map[string]any) (pgRecArchive, bool) {
	server := firstNonEmpty(str(b, "status", "serverName"), str(b, "spec", "cluster", "name"))
	path := str(b, "status", "destinationPath")
	if pgRecMethodIs(b, "plugin") || pgRecMethodIs(b, "volumeSnapshot") || path == "" || server == "" {
		return pgRecArchive{}, false
	}
	return pgRecArchive{inTree: map[string]any{"destinationPath": path, "endpointURL": str(b, "status", "endpointURL")}, server: server}, true
}

func pgRecSourceOfBackup(b, cluster map[string]any) (pgRecSource, bool) {
	if str(b, "status", "phase") != "completed" {
		return pgRecSource{}, false
	}
	s := pgRecSource{kind: pgRecFromBackup, backup: str(b, "metadata", "name"), backupEnd: pgRecEnd(b), major: max(n64(b, "status", "majorVersion"), 0)}
	if !pgRecMethodIs(b, "plugin") {
		s.snapshot = pgRecMethodIs(b, "volumeSnapshot")
		return s, true
	}
	if pgRecPluginOf(b) != cnpgrules.BarmanPluginName || !pgRecMatches(b, cluster) {
		return pgRecSource{}, false
	}
	p := pgRecBarman(cluster)
	s.kind, s.store, s.server, s.backupID = pgRecFromStore, p.ObjectStore, p.ServerName, str(b, "status", "backupId")
	s.clusterUID = str(cluster, "metadata", "uid")
	return s, s.store != "" && s.server != "" && s.backupID != ""
}

// pgRecSourcesOf are where a Cluster's backups can be restored from, in order
// of preference.
func pgRecSourcesOf(cluster map[string]any, backups []map[string]any) []pgRecSource {
	ns, name := pgRecMeta(cluster)
	var out []pgRecSource
	if p := pgRecBarman(cluster); p.ObjectStore != "" {
		out = append(out, pgRecSource{store: p.ObjectStore, server: orDefault(p.ServerName, name)})
	}
	if in, _ := dig(cluster, "spec", "backup", "barmanObjectStore").(map[string]any); in != nil {
		out = append(out, pgRecSource{kind: pgRecFromInTree, inTree: in, server: orDefault(str(in, "serverName"), name)})
	}
	mine := slices.DeleteFunc(slices.Clone(backups), func(b map[string]any) bool {
		return !pgRecIs(b, cnpgGroup) || str(b, "spec", "cluster", "name") != name || str(b, "metadata", "namespace") != ns
	})
	slices.SortStableFunc(mine, func(a, b map[string]any) int { return parseTime(pgRecEnd(b)).Compare(parseTime(pgRecEnd(a))) })
	for _, b := range mine {
		if s, ok := pgRecSourceOfBackup(b, cluster); ok {
			out = append(out, s)
		}
	}
	return out
}

// pgRecSourcesOfStore is one source per server the store's status reports,
// newest evidence first.
func pgRecSourcesOfStore(store map[string]any) []pgRecSource {
	windows := pgWindows(store)
	slices.SortStableFunc(windows, func(a, b pgWindow) int { return parseTime(b.success).Compare(parseTime(a.success)) })
	var out []pgRecSource
	for _, w := range windows {
		out = append(out, pgRecSource{store: str(store, "metadata", "name"), server: w.server})
	}
	return out
}

func pgRecFind(objects []map[string]any, ns, name string) map[string]any {
	for _, o := range objects {
		if ons, oname := pgRecMeta(o); ons == ns && oname == name && name != "" {
			return o
		}
	}
	return nil
}

type pgRecAvailability int

const (
	pgRecNone pgRecAvailability = iota
	pgRecAvailable
	pgRecUnknown
)

type pgRecAssessment struct {
	sources  []pgRecSource
	state    pgRecAvailability
	disabled string // nothing to restore from, and everything was read
	unread   string // what could not be read, so absence proves nothing
}

// pgRecAssess is what a Cluster can be restored from, and what Radar could not
// read to say so.
func pgRecAssess(w cnpgWorkspace, loaded bool, ns string, cluster map[string]any) pgRecAssessment {
	var backups, stores []map[string]any
	var unread []string
	miss := func(text string) {
		if !slices.Contains(unread, text) {
			unread = append(unread, text)
		}
	}
	if loaded && readable(w.coverage("backups"), ns) {
		backups = w.Objects["backups"]
	} else {
		miss("Backup sources could not be read in " + ns + ".")
	}
	if loaded && readable(w.coverage("objectStores"), ns) {
		stores = w.Objects["objectStores"]
	}
	if cluster == nil {
		miss("The source Cluster could not be read.")
		return pgRecAssessment{state: pgRecUnknown, unread: strings.Join(unread, " ")}
	}
	out := pgRecAssessment{sources: pgRecSourcesOf(cluster, backups)}
	recorded := false
	for _, s := range out.sources {
		if s.kind == pgRecFromBackup {
			recorded = true
			continue
		}
		e := pgRecEvidenceOf(s, cluster, stores, backups, nil, ns)
		recorded = recorded || e.lastBackup != nil || e.firstPoint != nil
		if s.kind == pgRecFromStore && pgRecFind(stores, ns, s.store) == nil {
			miss("ObjectStore " + s.store + " could not be read in " + ns + ", so its recovery evidence is unknown.")
		}
	}
	for _, p := range cnpgrules.ParseBackupDeclaration(pgCluster(cluster)).Plugins {
		if p.Enabled && p.Name != cnpgrules.BarmanPluginName {
			miss("Recovery sources for plugin " + p.Name + " cannot be assessed.")
		}
	}
	// Schedules are not consulted: barman-cloud takes the destination from the
	// Cluster, so a schedule neither adds a source nor hides one.
	for _, b := range backups {
		if str(b, "spec", "cluster", "name") != str(cluster, "metadata", "name") || str(b, "metadata", "namespace") != ns || !pgRecIs(b, cnpgGroup) || str(b, "spec", "method") != "plugin" {
			continue
		}
		name, plugin := str(b, "metadata", "name"), pgRecPluginOf(b)
		done := str(b, "status", "phase") == "completed"
		switch {
		case plugin != cnpgrules.BarmanPluginName:
			miss("Recovery sources for Backup " + name + " using plugin " + orDefault(plugin, "(not named)") + " cannot be assessed.")
		case done && !pgRecMatches(b, cluster):
			miss("Backup " + name + " belongs to a previous Cluster incarnation, so its archive cannot be inferred from this Cluster.")
		case done && pgRecBarman(cluster).ObjectStore == "":
			miss("Backup " + name + " completed with the barman-cloud plugin, but the Cluster no longer names an ObjectStore, so where it is stored is unknown.")
		}
	}
	switch {
	case recorded:
		out.state = pgRecAvailable
	case len(unread) > 0:
		out.state = pgRecUnknown
	}
	out.unread = strings.Join(unread, " ")
	if out.state == pgRecNone && len(out.sources) == 0 {
		out.disabled = "Nothing to restore from yet: no backup destination and no completed Backup."
	}
	return out
}

// --- Evidence ---

type pgRecPoint struct {
	at     time.Time
	source string
	wal    string
}

// pgRecEvidence is how far back and how far forward a restore can be shown to
// reach. A missing point is unknown, never "none".
type pgRecEvidence struct {
	firstPoint, lastBackup, lastArchived, lastFailure *pgRecPoint
	archiving                                         fact
	gaps                                              []string
}

func pgRecNewest(points ...*pgRecPoint) *pgRecPoint {
	var out *pgRecPoint
	for _, p := range points {
		if p != nil && !p.at.IsZero() && (out == nil || p.at.After(out.at)) {
			out = p
		}
	}
	return out
}

func pgRecPointAt(iso, source string) *pgRecPoint {
	if t := parseTime(iso); !t.IsZero() {
		return &pgRecPoint{at: t, source: source}
	}
	return nil
}

// pgRecArchivesInto says the Cluster's WAL archiving writes the WAL a restore
// from this source replays.
func pgRecArchivesInto(s pgRecSource, cluster map[string]any, ns string, completed []map[string]any) bool {
	switch {
	case cluster == nil:
		return false
	case s.kind == pgRecFromInTree:
		return true
	case s.kind == pgRecFromStore:
		return str(cluster, "metadata", "namespace") == ns && pgRecArchiveMatches(cluster, s.archive()) && pgRecBarman(cluster).WALArchiver
	case s.snapshot:
		return false
	}
	archive, ok := pgRecRecordedArchive(pgRecFind(completed, ns, s.backup))
	return ok && pgRecArchiveMatches(cluster, archive)
}

// pgRecEvidenceOf reads what a source holds; rt is the source cluster's
// runtime, nil when it was not read.
func pgRecEvidenceOf(s pgRecSource, cluster map[string]any, stores, backups []map[string]any, rt *cnpgsvc.CNPGClusterRuntimeResponse, ns string) pgRecEvidence {
	var e pgRecEvidence
	clusterName := str(cluster, "metadata", "name")
	var completed []map[string]any
	for _, b := range backups {
		if str(b, "metadata", "namespace") == ns && str(b, "status", "phase") == "completed" {
			completed = append(completed, b)
		}
	}
	count := func(b map[string]any) {
		e.lastBackup = pgRecNewest(e.lastBackup, pgRecPointAt(pgRecEnd(b), "Backup "+str(b, "metadata", "name")))
	}
	switch s.kind {
	case pgRecFromStore:
		store := pgRecFind(stores, ns, s.store)
		where := "ObjectStore " + s.store + " status, server " + s.server
		found := false
		for _, w := range pgWindows(store) {
			if w.server == s.server {
				found = true
				e.firstPoint, e.lastBackup = pgRecPointAt(w.first, where), pgRecPointAt(w.success, where)
			}
		}
		if store == nil {
			e.gaps = append(e.gaps, "ObjectStore "+s.store+" is not readable, so its recovery window is unknown")
		} else if !found {
			e.gaps = append(e.gaps, "ObjectStore "+s.store+" reports no recovery window for server "+s.server)
		}
		// barman-cloud writes a Backup where its Cluster's plugin points, so a
		// Backup counts only while its Cluster still points at this archive.
		if str(cluster, "metadata", "namespace") == ns && pgRecArchiveMatches(cluster, s.archive()) {
			for _, b := range completed {
				if pgRecPluginOf(b) == cnpgrules.BarmanPluginName && pgRecMatches(b, cluster) {
					count(b)
				}
			}
		}
	case pgRecFromInTree:
		if cluster != nil {
			// An operator that reports per-method times folds volume snapshots into
			// the plain fields; one that does not predates counting them there.
			at := func(plain string) string {
				if m, _ := dig(cluster, "status", plain+"ByMethod").(map[string]any); m != nil {
					return str(m, "barmanObjectStore")
				}
				return str(cluster, "status", plain)
			}
			where := "Cluster " + clusterName + " status"
			e.firstPoint, e.lastBackup = pgRecPointAt(at("firstRecoverabilityPoint"), where), pgRecPointAt(at("lastSuccessfulBackup"), where)
		}
		for _, b := range completed {
			if a, ok := pgRecRecordedArchive(b); ok && a.server == s.server && pgRecSameURL(str(a.inTree, "destinationPath"), str(s.inTree, "destinationPath")) &&
				pgRecSameURL(str(a.inTree, "endpointURL"), str(s.inTree, "endpointURL")) {
				count(b)
			}
		}
	default:
		e.lastBackup = pgRecPointAt(s.backupEnd, "Backup "+s.backup)
	}

	switch {
	case s.kind == pgRecFromBackup && s.snapshot:
		e.archiving = fact{Text: "Not replayed", Source: "A volume snapshot restores to its own end; no archived WAL is applied"}
	case pgRecArchivesInto(s, cluster, ns, completed):
		c := conditionOf(cluster, "ContinuousArchiving")
		on := "ContinuousArchiving condition on " + clusterName
		switch str(c, "status") {
		case "True":
			e.archiving = fact{Text: "Archiving", Tone: ToneHealthy, Source: on}
		case "False":
			e.archiving = fact{Text: "Failing", Tone: ToneUnhealthy, Source: on, Detail: str(c, "message")}
		case "":
			e.archiving = fact{Text: "Not reported", Unknown: true, Source: "Cluster " + clusterName + " has no ContinuousArchiving condition"}
		default:
			e.archiving = fact{Text: "Unknown", Unknown: true, Source: on}
		}
		e.readArchiver(rt)
	default:
		e.archiving = fact{Text: "Unknown", Unknown: true, Source: "No live cluster archives into this source"}
		e.gaps = append(e.gaps, "No live cluster archives into this source, so WAL archived after the last backup is unknown")
	}
	if e.firstPoint == nil && s.kind != pgRecFromBackup {
		e.gaps = append(e.gaps, "The first recoverability point is not reported")
	}
	return e
}

// pgRecPrimary is the instance the runtime names primary, nil for none.
func pgRecPrimary(rt *cnpgsvc.CNPGClusterRuntimeResponse) *cnpgsvc.CNPGInstanceRuntime {
	if rt != nil {
		for i := range rt.Instances {
			if rt.Instances[i].Role == "primary" {
				return &rt.Instances[i]
			}
		}
	}
	return nil
}

// pgRecArchiver is what an instance manager reports of archiving, nil when it
// was not read.
func pgRecArchiver(i *cnpgsvc.CNPGInstanceRuntime) *cnpgsvc.CNPGArchivingStatus {
	if i == nil || i.Status.State != "ok" || i.Status.CNPGInstanceStatusFacts == nil {
		return nil
	}
	return i.Status.Archiving
}

// readArchiver adds what the primary's instance manager says of archiving, or
// why it says nothing.
func (e *pgRecEvidence) readArchiver(rt *cnpgsvc.CNPGClusterRuntimeResponse) {
	if rt == nil {
		e.gaps = append(e.gaps, "The last archived WAL time is not loaded")
		return
	}
	primary := pgRecPrimary(rt)
	if arch := pgRecArchiver(primary); arch != nil {
		where := "instance manager on " + primary.Pod
		if p := pgRecPointAt(arch.LastArchivedAt, where); p != nil {
			p.wal, e.lastArchived = arch.LastArchivedWal, p
		}
		if p := pgRecPointAt(arch.LastFailedAt, where); p != nil {
			p.wal, e.lastFailure = arch.LastFailedWal, p
		}
		return
	}
	gap := "The primary’s instance manager did not report archiving"
	switch {
	case rt.Permission.Proxy == "denied":
		gap = "The last archived WAL time needs " + orDefault(grantText(rt.Permission.Grant), "get pods/proxy")
	case primary == nil:
		gap = "No primary is reported, so the last archived WAL time is unknown"
	case primary.Status.State != "ok":
		gap = "The primary’s instance manager could not be read"
		if primary.Status.Error != "" {
			gap += " (" + primary.Status.Error + ")"
		}
		gap += ", so the last archived WAL time is unknown"
	}
	e.gaps = append(e.gaps, gap)
}

func (e pgRecEvidence) latest() *pgRecPoint { return pgRecNewest(e.lastBackup, e.lastArchived) }

// pgRecTargetWarnings are warnings for a point-in-time target, never a block:
// the evidence can be stale or partial, and the operator is the authority on
// what the archive holds.
func pgRecTargetWarnings(t time.Time, e pgRecEvidence, now time.Time) []string {
	var out []string
	if t.After(now) {
		out = append(out, "The target is in the future; recovery cannot reach it and will fail.")
	}
	if e.firstPoint != nil && t.Before(e.firstPoint.at) {
		out = append(out, fmt.Sprintf("The target is before the first recoverability point (%s, from %s); no base backup is old enough and recovery will fail.", pgRecUTC(e.firstPoint.at), e.firstPoint.source))
	}
	latest := e.latest()
	if latest != nil && t.After(latest.at) && !t.After(now) {
		out = append(out, fmt.Sprintf("The target is after the newest evidence Radar has (%s, from %s). If WAL up to the target was not archived, PostgreSQL stops recovery with an error.", pgRecUTC(latest.at), latest.source))
	}
	if latest == nil && e.firstPoint == nil {
		out = append(out, "Radar has no evidence of what this source holds, so the target cannot be checked.")
	}
	return out
}

// pgRecParseTarget reads what was typed as a point in time, in UTC or this
// machine's zone. A local time a clock change skips is refused, not moved.
func pgRecParseTarget(value string, local bool) (time.Time, bool) {
	zone := time.UTC
	if local {
		zone = time.Local
	}
	value = strings.Replace(strings.TrimSpace(value), "T", " ", 1)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, value, zone); err == nil {
			return t, t.Format(layout) == value
		}
	}
	return time.Time{}, false
}
