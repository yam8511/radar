package nativeui

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

// What the Velero screens say of the workspace
// (web/src/components/velero/{attention,coverage}.ts and VeleroOverview.tsx).

var vlScreenTrailing = regexp.MustCompile(`[\s:;,]+$`)

// vlScreenSentence ends one of Velero's messages with a full stop, which they
// often leave out.
func vlScreenSentence(s string) string {
	s = vlScreenTrailing.ReplaceAllString(strings.TrimSpace(s), "")
	if s == "" || strings.ContainsAny(s[len(s)-1:], ".!?)") || strings.HasSuffix(s, "…") {
		return s
	}
	return s + "."
}

// vlScreenSpan is a duration in its largest whole unit: 45s, 12m, 23h, 3d.
func vlScreenSpan(d time.Duration) string {
	switch {
	case d < time.Second:
		return "<1s"
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	return shortDuration(d)
}

func vlScreenAge(t time.Time) string {
	if d := time.Since(t); d >= time.Second {
		return vlScreenSpan(d)
	}
	return "0s"
}

// vlScreenAgo is how long ago t was. Moments ago may land slightly ahead of
// this machine's clock.
func vlScreenAgo(t time.Time) string {
	switch d := time.Since(t); {
	case t.IsZero():
		return "-"
	case d <= -time.Minute:
		return localTime(t)
	case d < time.Second:
		return "just now"
	}
	return vlScreenAge(t) + " ago"
}

// vlScreenInPart says a kind was not read everywhere it may live, so counts
// over it are lower bounds and an empty answer proves nothing.
func vlScreenInPart(d velerosvc.WorkspaceResponse, key string) bool {
	cov, ok := d.Coverage[key]
	return !ok || coverageIncomplete(cov.State)
}

var vlScreenKinds = []struct{ key, kind string }{
	{"schedules", "Schedule"}, {"backups", "Backup"}, {"backupStorageLocations", "BackupStorageLocation"},
	{"restores", "Restore"}, {"backupRepositories", "BackupRepository"},
}

// vlScreenUnread names the kinds a screen reads that were not read in full,
// and why, or is empty.
func vlScreenUnread(d velerosvc.WorkspaceResponse, keys ...string) string {
	var labels []string
	names := map[string][]string{}
	for _, key := range keys {
		if !vlScreenInPart(d, key) {
			continue
		}
		l := coverageLabel(covOf(d.Coverage, key))
		if names[l] == nil {
			labels = append(labels, l)
		}
		for _, k := range vlScreenKinds {
			if k.key == key {
				names[l] = append(names[l], k.kind)
			}
		}
	}
	if len(labels) == 0 {
		return ""
	}
	for i, l := range labels {
		labels[i] = strings.Join(names[l], ", ") + " (" + l + ")"
	}
	return "Radar couldn’t read some of the Velero data on this screen: " + strings.Join(labels, "; ") + ". What it couldn’t read shows as unknown."
}

func vlScreenInstallations(d velerosvc.WorkspaceResponse, inst string) []velerosvc.Installation {
	return inInstallation(d.Installations, inst, func(in velerosvc.Installation) string { return in.Namespace })
}

// vlScreenAttentionPartial says Needs attention may be missing rows: a kind
// read in part, or a server Deployment Radar could not read, which hides a
// stopped server and disabled backups.
func vlScreenAttentionPartial(d velerosvc.WorkspaceResponse, inst string) bool {
	for _, k := range vlScreenKinds {
		if vlScreenInPart(d, k.key) {
			return true
		}
	}
	return slices.ContainsFunc(vlScreenInstallations(d, inst), func(in velerosvc.Installation) bool { return in.Server.Source == vel.ServerUnread })
}

// vlScreenFoldable counts the rows that may be one where a server Deployment
// is unread: a stopped server takes the late schedules into its row, disabled
// backups the held ones. Without them a count stays a lower bound whichever
// is true.
func vlScreenFoldable(d velerosvc.WorkspaceResponse) int {
	n := 0
	for _, in := range d.Installations {
		if in.Server.Source != vel.ServerUnread {
			continue
		}
		late, held := 0, 0
		for _, s := range d.Schedules {
			if s.Namespace == in.Namespace && s.Attention {
				late += cond(s.State == vel.StateLate, 1, 0)
				held += cond(s.State == vel.StateHeld, 1, 0)
			}
		}
		n += max(late-1, held-1, 0)
	}
	return n
}

// vlScreenAttentionCount is the sidebar's count of what Needs attention
// lists, with the Issues the server counted but did not send.
func vlScreenAttentionCount(d velerosvc.WorkspaceResponse) pgScreenNavCount {
	n := len(veleroAttention(d, "")) + veleroCapped(d, "") - vlScreenFoldable(d)
	partial := vlScreenAttentionPartial(d, "")
	switch {
	case partial && n == 0:
		return pgScreenNavCount{"–", "Unknown: some Velero data could not be read, so nothing found does not mean nothing needs attention."}
	case partial:
		return pgScreenNavCount{fmt.Sprintf("≥%d", n), fmt.Sprintf("At least %d in Needs attention. Some Velero data could not be read, so there may be more.", n)}
	case n == 0:
		return pgScreenNavCount{}
	}
	return pgScreenNavCount{fmt.Sprint(n), fmt.Sprintf("%d in Needs attention.", n)}
}

// vlScreenTab is a list screen: the kind it lists and how it is counted.
type vlScreenTab struct{ kind, coverage, one, many string }

var vlScreenTabs = map[int]vlScreenTab{
	veleroTabBackups:   {"Backup", "backups", "backup", "backups"},
	veleroTabSchedules: {"Schedule", "schedules", "schedule", "schedules"},
	veleroTabRestores:  {"Restore", "restores", "restore", "restores"},
	veleroTabLocations: {"BackupStorageLocation", "backupStorageLocations", "storage location", "storage locations"},
}

// vlScreenTabOf is the screen that lists a kind.
func vlScreenTabOf(item KindItem) (int, bool) {
	if item.Group == veleroGroup {
		for tab, t := range vlScreenTabs {
			if t.kind == item.Kind {
				return tab, true
			}
		}
	}
	return 0, false
}

// vlScreenTabCount counts the rows of Needs attention about a screen's kind.
// Issues the server capped may be about any kind, so while there are some
// every screen's count is a lower bound.
func vlScreenTabCount(d velerosvc.WorkspaceResponse, tab int) pgScreenNavCount {
	t, ok := vlScreenTabs[tab]
	if !ok {
		return pgScreenNavCount{}
	}
	n := 0
	for _, p := range veleroAttention(d, "") {
		n += cond(p.Subject.Kind == t.kind, 1, 0)
	}
	unread, capped := vlScreenInPart(d, t.coverage), veleroCapped(d, "") > 0
	title := plural(n, t.one+" needs", t.many+" need") + " attention."
	switch {
	case n == 0 && unread:
		return pgScreenNavCount{"–", "Unknown: Radar couldn’t read every " + t.one + "."}
	case n == 0 && capped:
		return pgScreenNavCount{"–", "Unknown: Radar lists only the newest issues."}
	case n == 0:
		return pgScreenNavCount{}
	case unread:
		return pgScreenNavCount{fmt.Sprintf("≥%d", n), "At least " + title + " Some could not be read."}
	case capped:
		return pgScreenNavCount{fmt.Sprintf("≥%d", n), "At least " + title + " Radar lists only the newest issues, so there may be more."}
	}
	return pgScreenNavCount{fmt.Sprint(n), title}
}

// ---- Needs attention, in groups

type vlScreenGroup struct {
	id, title string
	rows      []veleroProblem
	visible   int
}

// vlScreenBudget is how many rows show across all groups before folding, so
// a burst of failed runs cannot push the server, schedule and storage groups
// off the screen. Every group shows at least its first row.
const vlScreenBudget = 8

func vlScreenGroupOf(p veleroProblem) string {
	switch {
	case p.Category == "server":
		return "server"
	case p.Category == "schedule" || p.Subject.Kind == "Schedule":
		return "schedules"
	case p.Category == "location" || slices.Contains([]string{"BackupStorageLocation", "VolumeSnapshotLocation", "BackupRepository"}, p.Subject.Kind):
		return "storage"
	}
	return "runs"
}

func vlScreenGroups(rows []veleroProblem) []vlScreenGroup {
	groups := []vlScreenGroup{{id: "server", title: "Velero server"}, {id: "schedules", title: "Schedules"},
		{id: "storage", title: "Storage"}, {id: "runs", title: "Backups and restores"}}
	for _, p := range rows {
		id := vlScreenGroupOf(p)
		i := slices.IndexFunc(groups, func(g vlScreenGroup) bool { return g.id == id })
		groups[i].rows = append(groups[i].rows, p)
	}
	groups = slices.DeleteFunc(groups, func(g vlScreenGroup) bool { return len(g.rows) == 0 })
	budget := vlScreenBudget
	for i := range groups {
		groups[i].visible = max(1, min(len(groups[i].rows), budget))
		budget = max(0, budget-groups[i].visible)
	}
	return groups
}

// vlScreenCappedNotes say which installations' Issues the server capped.
func vlScreenCappedNotes(d velerosvc.WorkspaceResponse, inst string) []string {
	var notes []string
	for ns, total := range d.IssueTotals {
		if inst != "" && ns != inst {
			continue
		}
		sent := 0
		for _, is := range d.Issues {
			sent += cond(is.Namespace == ns, 1, 0)
		}
		if total > sent {
			notes = append(notes, fmt.Sprintf("Showing %d of %d issues in %s, the newest.", sent, total, ns))
		}
	}
	slices.Sort(notes)
	return notes
}

// ---- Velero at a glance

// vlScreenServerFact reads every server of the installations. Kubernetes
// leaves readyReplicas out at zero, so absent reads as none ready.
func vlScreenServerFact(ins []velerosvc.Installation) fact {
	read := 0
	var down, notReady []string
	for _, in := range ins {
		if in.Server.Replicas == nil {
			continue
		}
		read++
		switch {
		case *in.Server.Replicas == 0:
			down = append(down, in.Namespace)
		case in.Server.ReadyReplicas == nil || *in.Server.ReadyReplicas == 0:
			notReady = append(notReady, in.Namespace)
		}
	}
	where := func(nss []string) string { return cond(len(ins) > 1, " in "+strings.Join(nss, ", "), "") }
	switch {
	case read == 0:
		return fact{Text: "unknown", Unknown: true}
	case len(down) > 0:
		return fact{Text: "not running" + where(down), Tone: ToneUnhealthy}
	case len(notReady) > 0:
		return fact{Text: "not ready" + where(notReady), Tone: ToneDegraded}
	}
	return fact{Text: cond(read < len(ins), "running where Radar can read it", "running"), Tone: ToneHealthy}
}

func vlScreenSchedulesFact(scheds []vel.ScheduleReading, partial bool) fact {
	if len(scheds) == 0 {
		return cond(partial, fact{Text: "unknown — not read", Unknown: true}, fact{Text: "none"})
	}
	of := fmt.Sprint(len(scheds)) + cond(partial, " Radar can read", "")
	need, paused, unreadable, worst := 0, 0, 0, ToneDegraded
	for _, s := range scheds {
		paused += cond(s.State == vel.StatePaused, 1, 0)
		unreadable += cond(s.State == vel.StateUnknown, 1, 0)
		if s.Attention || s.State == vel.StateRejected {
			need++
			worst = max(worst, scheduleTone(s))
		}
	}
	tail := cond(paused > 0, fmt.Sprintf(", %d paused", paused), "")
	switch {
	case need > 0:
		return fact{Text: fmt.Sprintf("%d of %s need attention%s", need, of, tail), Tone: worst}
	case unreadable > 0:
		// A cron Radar cannot read is not known to be fine.
		return fact{Text: fmt.Sprintf("%s%s, %d with a cron Radar can’t read", of, tail, unreadable), Unknown: true}
	}
	return fact{Text: of + tail + ", none need attention", Tone: ToneHealthy}
}

const (
	vlScreenManual      = "manual"
	vlScreenManualTitle = "Created with Back up now, not by the schedule"
	vlScreenRunsUnknown = "Unknown — backups were not read"
	vlScreenNoneKept    = "None kept: expired backups are eligible for garbage collection"
)

// vlScreenNewestFact is the newest successful run of any schedule; ref is the
// backup it opens. An age is not a verdict: whether it is late is each
// schedule's state.
func vlScreenNewestFact(scheds []vel.ScheduleReading, partial bool) (f fact, ref *veleroRef) {
	var best *vel.ScheduleRun
	unread := partial
	for i, s := range scheds {
		unread = unread || s.Runs.Read == vel.RunsReadUnknown
		if r := s.Runs.NewestCompleted; r != nil && (best == nil || runTime(*r).After(runTime(*best))) {
			best, ref = scheds[i].Runs.NewestCompleted, &veleroRef{"Backup", veleroGroup, s.Namespace, r.Name}
		}
	}
	switch {
	case best != nil:
		tip := []string{best.Name, localTime(runTime(*best))}
		if best.Manual {
			tip = append(tip, vlScreenManualTitle)
		}
		if unread {
			tip = append(tip, "some schedules or their backups were not read")
		}
		return fact{Text: vlScreenAgo(runTime(*best)) + cond(best.Manual, ", "+vlScreenManual, ""), Detail: strings.Join(tip, " · ")}, ref
	case partial && len(scheds) == 0:
		return fact{Text: "unknown — not read", Unknown: true}, nil
	case unread:
		return fact{Text: "unknown — backups were not read", Unknown: true}, nil
	case len(scheds) == 0:
		return fact{Text: "no schedules"}, nil
	}
	return fact{Text: "none kept", Tone: ToneDegraded}, nil
}

func vlScreenStorageFact(locs []vel.LocationReading, partial bool) fact {
	if len(locs) == 0 {
		return cond(partial, fact{Text: "unknown — not read", Unknown: true}, fact{Text: "no locations", Tone: ToneUnhealthy})
	}
	ok, bad := 0, 0
	for _, l := range locs {
		ok += cond(l.Phase == "Available", 1, 0)
		bad += cond(l.Phase == "Unavailable", 1, 0)
	}
	f := fact{Text: fmt.Sprintf("%d of %d%s %s available", ok, len(locs), cond(partial, " Radar can read", ""),
		cond(len(locs) == 1 && !partial, "location", "locations"))}
	switch {
	case bad > 0:
		f.Tone = ToneUnhealthy
	case ok == len(locs):
		f.Tone = ToneHealthy
	default:
		f.Unknown = true
	}
	return f
}

// ---- Namespaces no schedule selects

// vlScreenPatternMax is the longest pattern Velero accepts: with its
// wildcards read as letters it must be a namespace name.
const vlScreenPatternMax = 63

type vlScreenGlob struct {
	star, any bool
	chars     string
	from, to  byte // a range, when chars is empty
}

func (t vlScreenGlob) matches(b byte) bool {
	return t.any || t.chars != "" && strings.IndexByte(t.chars, b) >= 0 || t.chars == "" && t.from != 0 && b >= t.from && b <= t.to
}

func vlScreenParseGlob(pattern string) ([]vlScreenGlob, bool) {
	var out []vlScreenGlob
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			out = append(out, vlScreenGlob{star: true})
		case '?':
			out = append(out, vlScreenGlob{any: true})
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end <= 0 {
				return nil, false
			}
			body := pattern[i+1 : i+1+end]
			i += 1 + end
			if len(body) == 3 && body[1] == '-' {
				if body[0] > body[2] {
					return nil, false
				}
				out = append(out, vlScreenGlob{from: body[0], to: body[2]})
				continue
			}
			out = append(out, vlScreenGlob{chars: body})
		default:
			out = append(out, vlScreenGlob{chars: pattern[i : i+1]})
		}
	}
	return out, true
}

// vlScreenGlobMatch matches a namespace pattern as Velero does: "*" any run,
// "?" one character, and a class, where "[a-z]" is a range only when it is
// exactly one; otherwise every character between the brackets is listed as
// written, so "[ab-d]" is a, b, - and d. A pattern Velero refuses matches only
// itself. Patterns come from the cluster, so on a mismatch it resumes after
// the last star and never revisits earlier ones.
func vlScreenGlobMatch(pattern, name string) bool {
	if !strings.ContainsAny(pattern, "*?[") {
		return pattern == name
	}
	if len(pattern) > vlScreenPatternMax || strings.ContainsAny(pattern, `|(){},!\`) {
		return pattern == name
	}
	tokens, ok := vlScreenParseGlob(pattern)
	if !ok {
		return pattern == name
	}
	p, n, starP, starN := 0, 0, -1, 0
	for n < len(name) {
		switch {
		case p < len(tokens) && tokens[p].star:
			starP, starN = p, n
			p++
		case p < len(tokens) && tokens[p].matches(name[n]):
			p++
			n++
		case starP >= 0:
			starN++
			p, n = starP+1, starN
		default:
			return false
		}
	}
	for p < len(tokens) && tokens[p].star {
		p++
	}
	return p == len(tokens)
}

func vlScreenBracketsValid(pattern string) bool {
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end <= 0 {
				return false
			}
			i += 1 + end
		case ']':
			return false
		}
	}
	return true
}

var (
	vlScreenWildcards = regexp.MustCompile(`[*?\[\]]`)
	vlScreenNamespace = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

// vlScreenPatternValid is Velero's validateNamespaceName: "" is allowed (its
// "no namespace"), and with each wildcard read as a letter the pattern must
// leave a namespace name.
func vlScreenPatternValid(pattern string) bool {
	if pattern == "" {
		return true
	}
	if strings.ContainsAny(pattern, "|()!{},") || strings.Contains(pattern, "**") || !vlScreenBracketsValid(pattern) {
		return false
	}
	name := vlScreenWildcards.ReplaceAllString(pattern, "x")
	return len(name) <= vlScreenPatternMax && vlScreenNamespace.MatchString(name)
}

// vlScreenSelectionProblem says why Velero refuses a schedule's namespace
// selection, or is empty. Velero then rejects the schedule, which backs up
// nothing.
func vlScreenSelectionProblem(s vel.ScheduleReading) string {
	set := func(in []string) []string {
		out := slices.Clone(in)
		slices.Sort(out)
		return slices.Compact(out)
	}
	inc, exc := set(s.IncludedNamespaces), set(s.ExcludedNamespaces)
	if slices.Contains(inc, "*") && len(inc) > 1 {
		return "it includes “*” beside other namespaces"
	}
	if slices.Contains(exc, "*") {
		return "it excludes “*”"
	}
	for _, ns := range exc {
		if slices.Contains(inc, ns) {
			return "it both includes and excludes " + ns
		}
	}
	for _, p := range append(inc, exc...) {
		if !vlScreenPatternValid(p) {
			return p + " is not a namespace name or pattern Velero accepts"
		}
	}
	return ""
}

// vlScreenIncludes says whether a schedule's template selects the namespace:
// exclusions win, and a selection Velero refuses selects nothing.
func vlScreenIncludes(s vel.ScheduleReading, ns string) bool {
	matches := func(p string) bool { return vlScreenGlobMatch(p, ns) }
	if vlScreenSelectionProblem(s) != "" || slices.ContainsFunc(s.ExcludedNamespaces, matches) {
		return false
	}
	return len(s.IncludedNamespaces) == 0 || slices.Contains(s.IncludedNamespaces, "*") || slices.ContainsFunc(s.IncludedNamespaces, matches)
}

// vlScreenUncovered are the namespaces no schedule selects, leaving out
// Kubernetes' own and those Velero is installed in. A schedule counts
// whatever its state: this answers what is declared.
func vlScreenUncovered(namespaces []string, scheds []vel.ScheduleReading, ins []velerosvc.Installation) (uncovered []string, leftOut int) {
	for _, ns := range namespaces {
		own := slices.ContainsFunc(ins, func(in velerosvc.Installation) bool { return in.Namespace == ns })
		if own || strings.HasPrefix(ns, "kube-") {
			leftOut++
		} else if !slices.ContainsFunc(scheds, func(s vel.ScheduleReading) bool { return vlScreenIncludes(s, ns) }) {
			uncovered = append(uncovered, ns)
		}
	}
	slices.Sort(uncovered)
	return uncovered, leftOut
}

// ---- The run lists

// vlScreenBounded is a count over what was read: exact only when the read
// covered everything.
func vlScreenBounded(n int, r *veleroRunList) string {
	if n > 0 && (!r.loaded || coverageIncomplete(r.data.Coverage.State) || r.data.Truncated) {
		return fmt.Sprintf("≥%d", n)
	}
	return fmt.Sprint(n)
}

// vlScreenRunsEmpty says why a run list is empty, or that what was read holds
// no match.
func vlScreenRunsEmpty(r *veleroRunList, filtered string) string {
	switch {
	case !r.loaded && r.err == nil:
		return "Loading " + r.plural + "…"
	case !r.loaded:
		return strings.ToUpper(r.plural[:1]) + r.plural[1:] + " could not be read: " + r.err.Error()
	case coverageIncomplete(r.data.Coverage.State):
		return filtered + " in what Radar could read (" + coverageLabel(&r.data.Coverage) + ")."
	case len(r.data.Runs) == 0:
		return pgCoverageEmpty(&r.data.Coverage, r.plural)
	case r.data.Truncated:
		// Only the newest were sent, so an older match may exist.
		return filtered + " in the newest " + pgScreenThousands(float64(len(r.data.Runs))) + "."
	}
	return filtered + "."
}

// vlScreenRunsNotes are what a failed or partial read leaves to say above the
// rows it left.
func vlScreenRunsNotes(r *veleroRunList) []string {
	var notes []string
	if !r.loaded {
		return nil
	}
	if r.err != nil {
		notes = append(notes, fmt.Sprintf("The last refresh of %s failed (%s); what is shown is from before it.", r.plural, r.err))
	}
	if coverageIncomplete(r.data.Coverage.State) {
		notes = append(notes, fmt.Sprintf("Some %s were not read: %s. Counts are lower bounds.", r.plural, coverageLabel(&r.data.Coverage)))
	}
	if r.data.Truncated {
		notes = append(notes, fmt.Sprintf("Only the newest %d of %d %s are listed.", len(r.data.Runs), r.data.Total, r.plural))
	}
	return notes
}

// vlScreenStoredIn is where a backup is stored, and whether that location is
// not available.
func vlScreenStoredIn(r velerosvc.RunRow, locs []vel.LocationReading) (name, state string) {
	if r.StorageLocation == "" {
		return "", "not assigned yet"
	}
	for _, l := range locs {
		if l.Namespace == r.Namespace && l.Name == r.StorageLocation && l.Phase != "Available" {
			return r.StorageLocation, vlScreenPhase(l.Phase)
		}
	}
	return r.StorageLocation, ""
}

func vlScreenPhase(phase string) string { return cmp.Or(strings.ToLower(phase), "not validated") }

// vlScreenTook is how long a run took, or empty while that is not known.
func vlScreenTook(r velerosvc.RunRow) string {
	from, to := parseTime(r.Started), parseTime(r.Completed)
	if from.IsZero() || to.IsZero() {
		return ""
	}
	return longSpan(max(to.Sub(from), 0))
}

// vlScreenItems is "done / total", or empty before Velero reports them.
func vlScreenItems(r velerosvc.RunRow) string {
	if r.ItemsTotal == nil || *r.ItemsTotal == 0 {
		return ""
	}
	done := int64(0)
	if r.ItemsDone != nil {
		done = *r.ItemsDone
	}
	return fmt.Sprintf("%d / %d", done, *r.ItemsTotal)
}

// ---- The schedule and location lists

// vlScreenZone is the zone every schedule's cron is read in, when they share
// one Radar is sure of.
func vlScreenZone(scheds []vel.ScheduleReading) string {
	zone := ""
	for i, s := range scheds {
		if !zoneConfirmed(s.Zone) || i > 0 && s.Zone.Name != zone {
			return ""
		}
		zone = s.Zone.Name
	}
	return zone
}

var vlScreenZoneSources = map[string][2]string{
	"cron":          {"set in the cron expression", "The cron expression names its own zone (CRON_TZ= or TZ=)."},
	"server":        {"the Velero server’s time zone", "The Velero server Deployment sets TZ, and its rollout is complete."},
	"serverDefault": {"the Velero server’s time zone", "The Velero server runs in UTC: its Deployment sets no TZ, or sets TZ=UTC."},
	"inferred":      {"inferred from a backup’s name", "An offset read from the name of the backup the schedule last submitted, which Velero writes in its local time. An offset carries no daylight-saving rules."},
	"unknown":       {"assumed: the Velero server’s zone is unknown", "Radar couldn’t read the Velero server’s zone, so times are estimated in UTC."},
}

// vlScreenNextTip is when a schedule runs next, and why that is an estimate
// where it is one.
func vlScreenNextTip(s vel.ScheduleReading) string {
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
		why = append(why, vlScreenZoneSources[string(s.Zone.Source)][1])
	}
	return at + " · an estimate: " + strings.Join(why, " ")
}

// vlScreenNextRun is a next run in a list. Due within its grace reads on
// schedule, so it is "due now" there, not "was due".
func vlScreenNextRun(s vel.ScheduleReading, now time.Time) string {
	if s.NextRun != nil && s.State == vel.StateDue && s.Reason != vel.ReasonServerDown {
		return "due now"
	}
	return nextRunText(s, now)
}

// vlScreenDefault says a location is the installation's default, or that
// Radar cannot tell; empty where it is not.
func vlScreenDefault(l vel.LocationReading) (text, tip string) {
	switch {
	case !l.Default && l.DefaultSource == "unknown":
		return "default unknown", "No location sets spec.default, and Radar couldn’t read the Velero server’s flags."
	case !l.Default:
		return "", ""
	case l.DefaultSource == "spec":
		return "the default location", "A location in this namespace sets spec.default."
	case l.DefaultSource == "server":
		return "the default location", "No location sets spec.default; the Velero server’s --default-backup-storage-location names it."
	}
	return "the default location", ""
}
