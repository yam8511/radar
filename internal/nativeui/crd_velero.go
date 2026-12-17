package nativeui

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var veleroKinds = map[string]kindView{
	"velero.io/backups":                 {status: veleroRunStatus, cells: veleroBackupCells, sections: veleroBackupSections},
	"velero.io/restores":                {status: veleroRunStatus, cells: veleroRestoreCells, sections: veleroRestoreSections},
	"velero.io/schedules":               {status: veleroScheduleStatus, cells: veleroScheduleCells, sections: veleroScheduleSections},
	"velero.io/backupstoragelocations":  {status: veleroLocationStatus, cells: veleroLocationCells, sections: veleroLocationSections},
	"velero.io/volumesnapshotlocations": {cells: veleroSnapshotCells, sections: veleroSnapshotSections},
	"velero.io/backuprepositories":      {status: veleroRepoStatus, cells: veleroRepoCells, sections: veleroRepoSections},
}

var veleroWords = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// veleroLabel is a phase in plain words. The partly failed ones share a label,
// so the overview shows the exact phase beside it.
func veleroLabel(phase string) string {
	switch phase {
	case "":
		return "Unknown"
	case "WaitingForPluginOperations":
		return "Plugin work"
	case "FailedValidation":
		return "Rejected"
	case "WaitingForPluginOperationsPartiallyFailed", "FinalizingPartiallyFailed":
		return "Partially failed"
	}
	first, rest, _ := strings.Cut(veleroWords.ReplaceAllString(phase, "$1 $2"), " ")
	return strings.TrimSpace(first + " " + strings.ToLower(rest))
}

func veleroPhaseFields(label string, tone Tone, phase string) []Field {
	out := []Field{toned("Phase", label, tone)}
	if phase != "" && !strings.EqualFold(phase, strings.ReplaceAll(label, " ", "")) {
		out = append(out, infraMono("Velero's phase", phase))
	}
	return out
}

// --- Backups and Restores ---

func veleroRunStatus(obj map[string]any) (string, Tone) {
	phase := str(obj, "status", "phase")
	return veleroLabel(phase), runPhaseTone(phase)
}

func veleroPartial(phase string) bool { return strings.HasSuffix(phase, "PartiallyFailed") }

func veleroActive(phase string) bool {
	return slices.Contains([]string{"InProgress", "WaitingForPluginOperations", "WaitingForPluginOperationsPartiallyFailed",
		"Finalizing", "FinalizingPartiallyFailed"}, phase)
}

func veleroDuration(obj map[string]any, now time.Time) string {
	start, end := parseTime(str(obj, "status", "startTimestamp")), parseTime(str(obj, "status", "completionTimestamp"))
	if end.IsZero() {
		end = now
	}
	if start.IsZero() || end.Before(start) {
		return ""
	}
	return longSpan(end.Sub(start))
}

func veleroExpiry(obj map[string]any, now time.Time) string {
	at := parseTime(str(obj, "status", "expiration"))
	switch {
	case at.IsZero():
		return ""
	case !at.After(now):
		return "Expired"
	}
	return shortSpan(at.Sub(now)) + " remaining"
}

func veleroErrorsCell(obj map[string]any) listCell {
	errors, warnings := n64(obj, "status", "errors"), n64(obj, "status", "warnings")
	var parts []string
	if errors > 0 {
		parts = append(parts, fmt.Sprintf("%dE", errors))
	}
	if warnings > 0 {
		parts = append(parts, fmt.Sprintf("%dW", warnings))
	}
	if len(parts) == 0 {
		return plainCell("")
	}
	return inked(strings.Join(parts, " / "), cond(errors > 0, inkBad, inkWarn))
}

func veleroNamespacesCell(obj map[string]any) listCell {
	if ns := texts(obj, "spec", "includedNamespaces"); len(ns) > 0 {
		return plainCell(fmt.Sprint(len(ns))).tipped(strings.Join(ns, ", "))
	}
	return plainCell("*")
}

func veleroBackupCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(veleroRunStatus(obj)).tipped(str(obj, "status", "phase"))
	loc := str(obj, "spec", "storageLocation")
	r.cells["storageLocation"] = cond(loc != "", plainCell(loc), inked("Not assigned", inkDim))
	r.cells["namespaces"] = veleroNamespacesCell(obj)
	r.cells["duration"] = plainCell(veleroDuration(obj, now))
	expiry := veleroExpiry(obj, now)
	r.cells["expiry"] = cond(expiry == "Expired", inked(expiry, inkBad), plainCell(expiry))
	r.cells["errors"] = veleroErrorsCell(obj)
}

func veleroRestoreCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(veleroRunStatus(obj)).tipped(str(obj, "status", "phase"))
	r.cells["backupName"] = plainCell(str(obj, "spec", "backupName"))
	r.cells["duration"] = plainCell(veleroDuration(obj, now))
	r.cells["errors"] = veleroErrorsCell(obj)
}

// veleroRunAlert says what became of a run. noun is "Backup" or "Restore".
func veleroRunAlert(obj map[string]any, noun, rejected, partly string) Section {
	phase := str(obj, "status", "phase")
	_, tone := veleroRunStatus(obj)
	errors, warnings := n64(obj, "status", "errors"), n64(obj, "status", "warnings")
	reason := str(obj, "status", "failureReason")
	lower := strings.ToLower(noun)
	s := Section{}
	switch {
	case phase == "FailedValidation":
		s = issueAlert(ToneUnhealthy, noun+" Validation Failed", firstNonEmpty(reason, rejected))
	case tone == ToneUnhealthy:
		s = issueAlert(ToneUnhealthy, noun+" Failed", firstNonEmpty(reason, fmt.Sprintf("%d error(s) occurred during %s.", errors, lower)))
	case veleroPartial(phase):
		s = issueAlert(ToneDegraded, noun+" Partially Failed", firstNonEmpty(reason, fmt.Sprintf("%d error(s) occurred — %s", errors, partly)))
	case warnings > 0:
		text := fmt.Sprintf("This %s completed, with %d warning(s).", lower, warnings)
		if phase != "Completed" {
			text = fmt.Sprintf("This %s has reported %d warning(s) so far. It is %s, so this is not a final count.", lower, warnings, strings.ToLower(veleroLabel(phase)))
		}
		// Warnings raise no issue, so this always shows.
		return alertSection(ToneDegraded, fmt.Sprintf("%d Warning(s)", warnings), text)
	default:
		return s
	}
	s.Alert.Items = texts(obj, "status", "validationErrors")
	return s
}

func veleroRunTimes(obj map[string]any, now time.Time) []Field {
	when := func(label, key string) Field {
		s := str(obj, "status", key)
		return kv(label, cond(s != "", whenText(s, now), ""))
	}
	return []Field{when("Started", "startTimestamp"), when("Completed", "completionTimestamp"), kv("Duration", orDefault(veleroDuration(obj, now), "-"))}
}

func veleroProgress(obj map[string]any, label, key string) Section {
	if !veleroActive(str(obj, "status", "phase")) || dig(obj, "status", "progress") == nil {
		return Section{}
	}
	done, total := n64(obj, "status", "progress", key), n64(obj, "status", "progress", "totalItems")
	pct := 0.0
	if total > 0 {
		pct = min(float64(done)/float64(total)*100, 100)
	}
	return Section{Title: "Progress", Progress: &Progress{Pct: pct, Left: label, Right: fmt.Sprintf("%d/%d · %.0f%%", done, total, pct)}}
}

// veleroScope is what a run includes and leaves out. Naming no namespace
// means all of them, which only needs saying when something else is set.
func veleroScope(obj map[string]any, more ...Field) Section {
	names := func(label, key string) Field { return kv(label, strings.Join(texts(obj, "spec", key), ", ")) }
	included := names("Included Namespaces", "includedNamespaces")
	s := factSection("Scope", append([]Field{included, names("Excluded Namespaces", "excludedNamespaces"),
		names("Included Resources", "includedResources"), names("Excluded Resources", "excludedResources")}, more...)...)
	if included.Value == "" && len(s.Fields) > 0 {
		s.Fields = append([]Field{kv("Included Namespaces", "* (all)")}, s.Fields...)
	}
	return s
}

func veleroSelectorText(sel map[string]any) string {
	if len(strMap(sel, "matchLabels")) == 0 && len(list(sel, "matchExpressions")) == 0 {
		return ""
	}
	return selectorText(sel)
}

// veleroSwitch is a bool Velero gives a default of its own when it is unset.
func veleroSwitch(obj map[string]any, unset string, path ...string) string {
	v, ok := dig(obj, path...).(bool)
	if !ok {
		return unset
	}
	return yesNo(v)
}

func veleroBackupSections(obj map[string]any, now time.Time) []Section {
	label, tone := veleroRunStatus(obj)
	status := append(veleroPhaseFields(label, tone, str(obj, "status", "phase")), kv("Queue Position", val(obj, "status", "queuePosition")))
	status = append(append(status, veleroRunTimes(obj, now)...), kv("Expiration", orDefault(veleroExpiry(obj, now), "-")))
	status = append(status, veleroCounts(obj)...)
	return infraShown(
		veleroRunAlert(obj, "Backup", "Velero rejected this backup before it started — nothing was backed up.",
			"some items were not backed up. Do not assume this backup is complete."),
		factSection("Status", status...), veleroProgress(obj, "Items backed up", "itemsBackedUp"),
		veleroScope(obj, kv("Label Selector", veleroSelectorText(veleroSelector(obj)))),
		factSection("Options", kv("Kept for", vlOpRetention(str(obj, "spec", "ttl"))),
			kv("Item Operation Timeout", firstNonEmpty(str(obj, "spec", "itemOperationTimeout"), "default")),
			kv("Snapshot Volumes", veleroSwitch(obj, "default", "spec", "snapshotVolumes")),
			kv("Default FS Backup", veleroSwitch(obj, "No", "spec", "defaultVolumesToFsBackup"))))
}

func veleroRestoreSections(obj map[string]any, now time.Time) []Section {
	label, tone := veleroRunStatus(obj)
	var mapping []string
	into := strMap(obj, "spec", "namespaceMapping")
	for _, from := range slices.Sorted(maps.Keys(into)) {
		mapping = append(mapping, from+" → "+into[from])
	}
	// Any of these may match; one without terms matches everything, so the
	// list then narrows nothing.
	var matchAny []string
	for _, sel := range list(obj, "spec", "orLabelSelectors") {
		text := veleroSelectorText(sel)
		if text == "" {
			matchAny = nil
			break
		}
		matchAny = append(matchAny, text)
	}
	status := append(veleroPhaseFields(label, tone, str(obj, "status", "phase")),
		refFact("Backup", "Backup", veleroGroup, str(obj, "metadata", "namespace"), str(obj, "spec", "backupName")))
	status = append(append(status, veleroRunTimes(obj, now)...), veleroCounts(obj)...)
	return infraShown(
		veleroRunAlert(obj, "Restore", "Velero rejected this restore before it started — nothing was restored.", "some items were not restored."),
		factSection("Status", status...),
		veleroProgress(obj, "Items restored", "itemsRestored"),
		veleroScope(obj, kv("Namespace Mapping", strings.Join(mapping, ", ")),
			kv("Label Selector", veleroSelectorText(veleroSelector(obj))),
			kv("Label Selectors (match any)", strings.Join(matchAny, " | "))),
		factSection("Options", kv("Restore PVs", veleroSwitch(obj, "default", "spec", "restorePVs")),
			kv("Existing Resource Policy", firstNonEmpty(str(obj, "spec", "existingResourcePolicy"), "none"))))
}

func veleroCounts(obj map[string]any) []Field {
	errors, warnings := n64(obj, "status", "errors"), n64(obj, "status", "warnings")
	e, w := kv("Errors", fmt.Sprint(errors)), kv("Warnings", fmt.Sprint(warnings))
	if errors > 0 {
		e = inkFact("Errors", fmt.Sprint(errors), ToneUnhealthy)
	}
	if warnings > 0 {
		w = inkFact("Warnings", fmt.Sprint(warnings), ToneDegraded)
	}
	return []Field{e, w}
}

// veleroSpecTab is the Spec & status of an object with a page of its own: its
// facts, with what Velero says of them and what needs a read of its own.
func (a *App) veleroSpecTab(c *ui.Context, d *detailState) {
	live := func() {}
	switch d.item.Kind {
	case "Backup":
		live = func() { a.veleroBackupStorage(c.Key("storage"), d) }
	case "BackupStorageLocation":
		live = func() { a.veleroLocationStored(c.Key("stored"), d) }
	}
	a.objectScroll(c, func() {
		drawn := false
		for i, s := range sectionsFor(d.item, d.read.Resource, time.Now()) {
			if !drawn && (s.Title == "Options" || s.Title == "Metadata") {
				drawn = true
				live()
			}
			if s.Title == "Status" && (d.item.Kind == "Backup" || d.item.Kind == "Restore") {
				ui.Column(c.Key(i)).MinWidth(0).Children(func() {
					a.overviewSection(c, d, s)
					a.veleroRunMessages(c.Key("messages"), a.pal(), d, "status")
				})
				continue
			}
			a.overviewSection(c.Key(i), d, s)
		}
		if !drawn {
			live()
		}
	})
}

type veleroLocationRead struct {
	phase   string
	missing bool
}

// veleroBackupStorage adds the health of the bucket, which the backup's own
// phase does not reflect: it stays Completed when the location is gone.
func (a *App) veleroBackupStorage(c *ui.Context, d *detailState) {
	obj := d.read.Resource
	name := str(obj, "spec", "storageLocation")
	var loc *veleroLocationRead
	if name != "" {
		st := infraRead(a, d, func(ctx context.Context) (veleroLocationRead, error) {
			r, err := a.client.GetResource(ctx, "backupstoragelocations", veleroGroup, str(obj, "metadata", "namespace"), name)
			if statusCode(err) == http.StatusNotFound {
				return veleroLocationRead{missing: true}, nil
			}
			return veleroLocationRead{phase: str(r.Resource, "status", "phase")}, err
		})
		if st.ok && st.err == nil {
			loc = &st.data
		}
	}
	a.overviewSection(c, d, veleroStorage(obj, loc))
}

// veleroStorage is where a backup is kept. loc is nil while the location has
// not been read, which says nothing about its health.
func veleroStorage(obj map[string]any, loc *veleroLocationRead) Section {
	ns, name := str(obj, "metadata", "namespace"), str(obj, "spec", "storageLocation")
	s := Section{Title: "Storage"}
	where := refFact("Storage Location", "BackupStorageLocation", veleroGroup, ns, name)
	switch {
	case name == "":
		where = kv("Storage Location", "Not assigned yet")
	case loc != nil && loc.missing:
		where = toned("Storage Location", name+" · Not found", ToneUnhealthy)
		s.Note = "This backup names a storage location that no longer exists in this namespace. Velero restores from the location recorded on the backup, so there is nothing here to restore from until it is recreated."
	case loc != nil && loc.phase != "" && loc.phase != "Available":
		s.Note = "This backup is stored in a location Velero reports as " + loc.phase + ". Its own phase does not change when that happens — until the location recovers, there is nothing here to restore from."
	}
	s.Fields = []Field{where}
	if loc != nil && loc.phase != "" && loc.phase != "Available" {
		s.Fields = append(s.Fields, toned("Location", loc.phase, ToneUnhealthy))
	}
	for _, l := range texts(obj, "spec", "volumeSnapshotLocations") {
		s.Fields = append(s.Fields, refFact("Volume Snapshot Location", "VolumeSnapshotLocation", veleroGroup, ns, l))
	}
	return s
}

// --- Schedules ---

// veleroScheduleStatus puts a rejected spec before a pause: pausing is a
// choice, and the rejection is still there after resuming. Velero can leave
// the phase empty and record only the errors.
func veleroScheduleStatus(obj map[string]any) (string, Tone) {
	phase := str(obj, "status", "phase")
	switch {
	case phase == "FailedValidation" || len(texts(obj, "status", "validationErrors")) > 0:
		return "Rejected", ToneUnhealthy
	case veleroPaused(obj):
		return "Paused", ToneDegraded
	case phase == "Enabled":
		return "Enabled", ToneHealthy
	}
	return veleroLabel(phase), ToneNeutral
}

func veleroPaused(obj map[string]any) bool { return dig(obj, "spec", "paused") == true }

// veleroCron reads a schedule's cron. Only a wrong number of fields counts as
// malformed; Velero's own verdict is the status. One with a time zone gets no
// wording, which would read as the cluster's time.
func veleroCron(obj map[string]any) (cron, readable string, malformed bool) {
	cron = strings.TrimSpace(str(obj, "spec", "schedule"))
	if cron == "" {
		return "", "", false
	}
	fields := strings.Fields(cron)
	first := strings.ToUpper(fields[0])
	zoned := len(fields) > 1 && (strings.HasPrefix(first, "CRON_TZ=") || strings.HasPrefix(first, "TZ="))
	if zoned {
		fields = fields[1:]
	}
	malformed = !strings.HasPrefix(fields[0], "@") && len(fields) != 5
	if !malformed && !zoned {
		readable = cadenceText(cron)
	}
	return cron, cond(readable == cron, "", readable), malformed
}

func veleroScheduleCells(obj map[string]any, r *Row, now time.Time) {
	label, tone := veleroScheduleStatus(obj)
	status := badgeCell(label, tone)
	if veleroPaused(obj) && label != "Paused" {
		status = status.withSub("Paused").tipped("Also paused — this schedule will not run until it is resumed")
	}
	r.cells[colStatus] = status
	cron, readable, malformed := veleroCron(obj)
	cell := plainCell(cron).inMono().tipped(cron).withSub(readable)
	if malformed {
		cell = inked(cron, inkBad).inMono().withSub("Invalid cron").tipped(cron + " is not a valid cron expression — this schedule cannot run")
	}
	r.cells["schedule"] = cell
	last := "Never"
	if at := parseTime(str(obj, "status", "lastBackup")); !at.IsZero() {
		last = Age(at, now)
	}
	r.cells["lastBackup"] = plainCell(last)
}

func veleroScheduleSections(obj map[string]any, now time.Time) []Section {
	label, tone := veleroScheduleStatus(obj)
	phase := str(obj, "status", "phase")
	paused, rejected := Section{}, Section{}
	if veleroPaused(obj) {
		paused = alertSection(ToneDegraded, "Schedule Paused", "This backup schedule is currently paused. No new backups will be created.")
	}
	if label == "Rejected" {
		text := "The schedule spec failed validation and is not active — no backups are being created."
		if veleroPaused(obj) {
			text = "The schedule spec failed validation. Velero recorded that while the schedule was active; it does not re-validate a paused schedule, so this may or may not still be true when it resumes."
		}
		rejected = issueAlert(ToneUnhealthy, "Validation Failed", text)
		rejected.Alert.Items = texts(obj, "status", "validationErrors")
	}
	// Enabled only means Velero accepted the schedule; the header says whether
	// it runs on time.
	var fields []Field
	if phase != "Enabled" {
		fields = veleroPhaseFields(label, tone, phase)
	}
	last := "Never"
	if s := str(obj, "status", "lastBackup"); s != "" {
		last = whenText(s, now)
	}
	fields = append(fields, infraMono("Cron Schedule", orDefault(str(obj, "spec", "schedule"), "-")), kv("Last Backup", last),
		kv("Paused", cond(veleroPaused(obj), "Yes", "")), kv("Use Owner References", cond(dig(obj, "spec", "useOwnerReferencesInBackup") == true, "Yes", "")))

	names := func(label, key string) Field {
		return kv(label, strings.Join(texts(obj, "spec", "template", key), ", "))
	}
	template := Section{}
	if dig(obj, "spec", "template") != nil {
		included := names("Included Namespaces", "includedNamespaces")
		included.Value = orDefault(included.Value, "* (all)")
		template = factSection("Backup Template",
			refFact("Storage Location", "BackupStorageLocation", veleroGroup, str(obj, "metadata", "namespace"), str(obj, "spec", "template", "storageLocation")),
			kv("Kept for", vlOpRetention(str(obj, "spec", "template", "ttl"))), included, names("Excluded Namespaces", "excludedNamespaces"),
			names("Included Resources", "includedResources"), names("Excluded Resources", "excludedResources"),
			kv("Snapshot Volumes", veleroSwitch(obj, "", "spec", "template", "snapshotVolumes")),
			kv("Default FS Backup", veleroSwitch(obj, "", "spec", "template", "defaultVolumesToFsBackup")),
			names("Volume Snapshot Locations", "volumeSnapshotLocations"))
	}
	return infraShown(paused, rejected, factSection("Schedule", fields...), template)
}

// --- Storage locations ---

func veleroLocationStatus(obj map[string]any) (string, Tone) {
	phase := str(obj, "status", "phase")
	switch phase {
	case "Available":
		return phase, ToneHealthy
	case "Unavailable":
		return phase, ToneUnhealthy
	}
	return veleroLabel(phase), ToneNeutral
}

func veleroLocationCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(veleroLocationStatus(obj)).tipped(str(obj, "status", "message"))
	r.cells["provider"] = plainCell(str(obj, "spec", "provider"))
	bucket := str(obj, "spec", "objectStorage", "bucket")
	r.cells["bucket"] = plainCell(bucket).tipped(bucket)
	r.cells["default"] = cond(dig(obj, "spec", "default") == true, hueBadge("Yes", "blue"), plainCell(""))
	r.cells["lastValidation"] = plainCell(Age(parseTime(str(obj, "status", "lastValidationTime")), now))
}

func veleroLocationSections(obj map[string]any, now time.Time) []Section {
	label, tone := veleroLocationStatus(obj)
	alert := Section{}
	if tone == ToneUnhealthy {
		alert = issueAlert(ToneUnhealthy, "Storage Location Unavailable", firstNonEmpty(str(obj, "status", "message"),
			"Velero reported this location as unavailable and gave no reason. New backups cannot be written here, and backups already stored here cannot be restored from, while it stays that way."))
	}
	synced, validated := str(obj, "status", "lastSyncedTime"), str(obj, "status", "lastValidationTime")
	return infraShown(alert,
		factSection("Status", append(veleroPhaseFields(label, tone, str(obj, "status", "phase")),
			kv("Last Validation", cond(validated != "", whenText(validated, now), "-")),
			kv("Last Synced", cond(synced != "", whenText(synced, now), "-")), infraMono("Last Synced Revision", str(obj, "status", "lastSyncedRevision")))...),
		factSection("Provider", kv("Provider", infraDash(obj, "spec", "provider")), kv("Bucket", infraDash(obj, "spec", "objectStorage", "bucket")), kv("Prefix", infraDash(obj, "spec", "objectStorage", "prefix")),
			kv("Region", infraDash(obj, "spec", "config", "region")), kv("Access Mode", firstNonEmpty(str(obj, "spec", "accessMode"), "ReadWrite")),
			kv("Default", yesNo(dig(obj, "spec", "default") == true))),
		infraTags("Config", pairs(strMap(obj, "spec", "config"))))
}

type veleroStored struct {
	Backups []struct {
		Namespace  string `json:"namespace"`
		Name       string `json:"name"`
		Phase      string `json:"phase"`
		Expiration string `json:"expiration"`
		Completed  string `json:"completed"`
		Manual     bool   `json:"manual"`
	} `json:"backups"`
	Stored     int  `json:"stored"`
	Restorable int  `json:"restorable"`
	Expired    int  `json:"expired"`
	Truncated  bool `json:"truncated"`
}

// veleroLocationStored lists what depends on the location: "Unavailable" is a
// fact about the bucket, and the backups in it are what it costs.
func (a *App) veleroLocationStored(c *ui.Context, d *detailState) {
	obj, st := d.read.Resource, &a.veleroObj(d).stored
	switch {
	case st.err != nil:
		a.overviewSection(c, d, Section{Title: "Stored Here", Note: infraLookupNote("which backups are stored here", false, st.err)})
	case st.ok:
		a.overviewSection(c, d, veleroStoredSection(obj, st.data, time.Now()))
	}
}

const veleroStoredRows = 50

func veleroStoredSection(obj map[string]any, st veleroStored, now time.Time) Section {
	s := Section{Title: "Stored Here"}
	if len(st.Backups) == 0 {
		s.Note = "No backup in this namespace names this location."
		return s
	}
	label, tone := veleroLocationStatus(obj)
	one := st.Restorable == 1
	say := func(format string, args ...any) { s.Lines = append(s.Lines, fmt.Sprintf(format, args...)) }
	switch {
	case st.Restorable == 0:
	case tone == ToneUnhealthy:
		say("%d %s here %s complete and still inside %s retention. While this location is %s, %s not something you can restore from.", st.Restorable,
			cond(one, "backup", "backups"), cond(one, "is", "are"), cond(one, "its", "their"), label, cond(one, "it is", "they are"))
	case tone == ToneNeutral:
		say("Velero has not reported a phase for this location, so whether %s can be restored from right now is not established here.",
			cond(one, "the backup still inside its retention", fmt.Sprintf("the %d backups still inside their retention", st.Restorable)))
	}
	if st.Expired > 0 {
		alone := st.Expired == 1
		say("%d stored %s passed %s retention. Expired backups are eligible for garbage collection.%s", st.Expired,
			cond(alone, "backup has", "backups have"), cond(alone, "its", "their"),
			cond(st.Restorable == 0, " Nothing stored here is still inside its retention.", ""))
	}
	switch {
	case st.Restorable == st.Stored:
	case st.Restorable == 0:
		say("%s both completed and inside its retention.",
			cond(st.Stored == 1, "The backup stored here is not", fmt.Sprintf("None of the %d backups stored here is", st.Stored)))
	default:
		say("%d of %d backups stored here %s completed and inside %s retention.", st.Restorable, st.Stored, cond(one, "is", "are"), cond(one, "its", "their"))
	}

	newest := ""
	g := &Grid{Columns: []string{"Backup", "Phase", "Completed"}, ToneCol: 1, Links: map[[2]int]Ref{}}
	for i, b := range st.Backups {
		expires := parseTime(b.Expiration)
		if b.Phase == "Completed" && (expires.IsZero() || !expires.Before(now)) && b.Completed > newest {
			newest = b.Completed
		}
		if i >= veleroStoredRows {
			continue
		}
		g.Rows = append(g.Rows, []string{b.Name, veleroLabel(b.Phase), cond(b.Completed != "", whenText(b.Completed, now), "-")})
		g.Tones = append(g.Tones, runPhaseTone(b.Phase))
		g.Links[[2]int{i, 0}] = Ref{Kind: "Backup", Group: veleroGroup, Namespace: b.Namespace, Name: b.Name}
	}
	if st.Truncated || len(st.Backups) > veleroStoredRows {
		say("Showing the %d most recent of %d.", len(g.Rows), max(st.Stored, len(st.Backups)))
	}
	if newest != "" {
		say("%s: %s", map[Tone]string{ToneHealthy: "Newest completed backup inside its retention",
			ToneUnhealthy: "Newest completed backup recorded here, while the location is unavailable",
			ToneNeutral:   "Newest completed backup held here"}[tone], whenText(newest, now))
	}
	s.Grid = g
	return s
}

// --- Snapshot locations and repositories ---

func veleroSnapshotCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["provider"] = plainCell(str(obj, "spec", "provider"))
	config := strings.Join(pairs(strMap(obj, "spec", "config")), ", ")
	r.cells["config"] = plainCell(config).tipped(config)
}

func veleroSnapshotSections(obj map[string]any, _ time.Time) []Section {
	return infraShown(factSection("Provider", kv("Provider", infraDash(obj, "spec", "provider"))), infraTags("Config", pairs(strMap(obj, "spec", "config"))))
}

func veleroRepoStatus(obj map[string]any) (string, Tone) {
	phase := str(obj, "status", "phase")
	switch phase {
	case "Ready":
		return phase, ToneHealthy
	case "NotReady":
		return veleroLabel(phase), ToneUnhealthy
	}
	return veleroLabel(phase), ToneNeutral
}

func veleroRepoCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(veleroRepoStatus(obj)).tipped(str(obj, "status", "message"))
	// Velero stopped making restic backups in 1.17 and drops restoring them in
	// 1.19, so one is a migration to plan.
	kind := str(obj, "spec", "repositoryType")
	r.cells["repositoryType"] = cond(kind == "restic", inked(kind, inkWarn), plainCell(kind))
	r.cells["volumeNamespace"] = plainCell(str(obj, "spec", "volumeNamespace"))
}

func veleroRepoSections(obj map[string]any, now time.Time) []Section {
	label, tone := veleroRepoStatus(obj)
	ns := str(obj, "spec", "volumeNamespace")
	alert := Section{}
	if tone == ToneUnhealthy {
		alert = issueAlert(ToneUnhealthy, "Repository Not Ready", firstNonEmpty(str(obj, "status", "message"),
			"Velero reported this repository as not ready and gave no reason. Volume backups for "+orDefault(ns, "its namespace")+" cannot be written while it stays that way."))
	}
	maintained := str(obj, "status", "lastMaintenanceTime")
	return infraShown(alert,
		factSection("Status", append(veleroPhaseFields(label, tone, str(obj, "status", "phase")),
			kv("Last Maintenance", cond(maintained != "", whenText(maintained, now), "-")),
			kv("Maintenance Frequency", infraDash(obj, "spec", "maintenanceFrequency")))...),
		factSection("Repository", kv("Type", infraDash(obj, "spec", "repositoryType")), refFact("Volume Namespace", "Namespace", "", "", ns),
			refFact("Storage Location", "BackupStorageLocation", veleroGroup, str(obj, "metadata", "namespace"), str(obj, "spec", "backupStorageLocation"))))
}

func veleroSelector(obj map[string]any) map[string]any {
	sel, _ := dig(obj, "spec", "labelSelector").(map[string]any)
	return sel
}
