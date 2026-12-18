package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

const pageVelero = "page:velero"

const veleroGroup = vel.Group

// VeleroWorkspace reads every Velero installation the caller can see, as
// readings rather than objects.
func (c *Client) VeleroWorkspace(ctx context.Context) (velerosvc.WorkspaceResponse, error) {
	var out velerosvc.WorkspaceResponse
	err := c.do(ctx, http.MethodGet, "/velero/workspace", nil, &out)
	return out, err
}

// VeleroRuns reads the Backups or Restores ("backups", "restores") of one
// installation, newest first.
func (c *Client) VeleroRuns(ctx context.Context, plural, namespace string) (velerosvc.RunsResponse, error) {
	var out velerosvc.RunsResponse
	q := url.Values{}
	if namespace != "" {
		q.Set("namespace", namespace)
	}
	err := c.do(ctx, http.MethodGet, "/velero/runs/"+plural, q, &out)
	return out, err
}

const (
	veleroTabOverview = iota
	veleroTabBackups
	veleroTabSchedules
	veleroTabRestores
	veleroTabLocations
)

var veleroTabs = []string{"Overview", "Backups", "Schedules", "Restores", "Storage locations"}

type veleroView struct {
	data    velerosvc.WorkspaceResponse
	err     error
	loaded  bool
	loading bool
	gen     int
	at      time.Time // of the last good read
	due     time.Time
	context string

	tab          int
	installation string // the namespace the screens are narrowed to, or "" for all
	open         map[string]bool
	width        float32 // of the screen, as last laid out

	runs [2]*veleroRunList // backups, restores
}

type veleroRunList struct {
	plural     string
	data       velerosvc.RunsResponse
	err        error
	loaded     bool
	loading    bool
	gen        int
	namespace  string // what the last request was narrowed to
	due        time.Time
	failedOnly bool
	query      string
	limit      int
}

const (
	veleroInterval = 30 * time.Second
	veleroRunPage  = 200
)

func (r *veleroRunList) reset() {
	r.gen++
	r.data, r.err, r.loaded, r.loading = velerosvc.RunsResponse{}, nil, false, false
	r.due, r.limit = time.Time{}, veleroRunPage
}

func newVeleroView() *veleroView {
	return &veleroView{open: map[string]bool{}, runs: [2]*veleroRunList{{plural: "backups", limit: veleroRunPage}, {plural: "restores", limit: veleroRunPage}}}
}

// veleroInstalled says whether the cluster serves Velero's kinds, so the
// page is offered only where there is something to show.
func (a *App) veleroInstalled() bool {
	_, ok := a.catalog.ForRef("Schedule", veleroGroup)
	return ok
}

// pollVelero keeps a.velero.data current while something that shows it is
// drawn, at the web UI's refetch interval.
func (a *App) pollVelero(c *ui.Context) {
	if a.switching() {
		return
	}
	c.After(homeStep)
	if v := a.velero; v.context != a.context || !v.loading && !time.Now().Before(v.due) {
		a.loadVelero()
	}
}

// loadVelero reads the workspace now. What another cluster answered is
// dropped, never shown while this one's loads.
func (a *App) loadVelero() {
	v := a.velero
	if v.context != a.context {
		v.context = a.context
		v.data, v.loaded, v.err = velerosvc.WorkspaceResponse{}, false, nil
		for _, r := range v.runs {
			r.reset()
		}
	}
	v.gen++
	gen := v.gen
	v.loading, v.due = true, time.Now().Add(veleroInterval)
	if r := v.runList(); r != nil {
		r.due = time.Time{} // read again too, as the next frame polls it
	}
	go func() {
		d, err := a.client.VeleroWorkspace(context.Background())
		a.post(func() {
			if gen != v.gen {
				return
			}
			v.loading = false
			v.err = err
			if err == nil {
				v.data, v.loaded, v.at = d, true, time.Now()
				v.keepInstallation()
			}
		})
	}()
}

// keepInstallation drops the narrowing to an installation that is no longer
// read, rather than show an empty screen.
func (v *veleroView) keepInstallation() {
	if !slices.ContainsFunc(v.data.Installations, func(in velerosvc.Installation) bool { return in.Namespace == v.installation }) {
		v.installation = ""
	}
}

// runList is the run list the open screen shows, or nil.
func (v *veleroView) runList() *veleroRunList {
	switch v.tab {
	case veleroTabBackups:
		return v.runs[0]
	case veleroTabRestores:
		return v.runs[1]
	}
	return nil
}

// pollVeleroRuns keeps the open run list current. The installation narrows
// the read on the server, so its cap counts only that installation's runs.
func (a *App) pollVeleroRuns() {
	r := a.velero.runList()
	if r == nil || a.switching() || a.velero.context != a.context {
		return
	}
	if r.namespace != a.velero.installation {
		r.reset()
	}
	if !r.loading && !time.Now().Before(r.due) {
		a.loadVeleroRuns()
	}
}

func (a *App) loadVeleroRuns() {
	r := a.velero.runList()
	if r == nil {
		return
	}
	if r.namespace != a.velero.installation {
		r.reset()
	}
	r.gen++
	gen, ns := r.gen, a.velero.installation
	r.namespace, r.loading, r.due = ns, true, time.Now().Add(veleroInterval)
	go func() {
		d, err := a.client.VeleroRuns(context.Background(), r.plural, ns)
		a.post(func() {
			if gen != r.gen {
				return
			}
			r.loading, r.err = false, err
			if err == nil {
				r.data, r.loaded = d, true
			}
		})
	}()
}

func (v *veleroView) schedules() []vel.ScheduleReading {
	return inInstallation(v.data.Schedules, v.installation, func(s vel.ScheduleReading) string { return s.Namespace })
}

func (v *veleroView) locations() []vel.LocationReading {
	return inInstallation(v.data.Locations, v.installation, func(l vel.LocationReading) string { return l.Namespace })
}

func inInstallation[T any](rows []T, ns string, nsOf func(T) string) []T {
	if ns == "" {
		return rows
	}
	var out []T
	for _, r := range rows {
		if nsOf(r) == ns {
			out = append(out, r)
		}
	}
	return out
}

// readInPart says a kind was not read everywhere it may live, so counts over
// it are lower bounds and an empty answer proves nothing.
func (v *veleroView) readInPart(key string) bool { return vlScreenInPart(v.data, key) }

// veleroRef names an object a reading is about.
type veleroRef struct{ Kind, Group, Namespace, Name string }

// veleroProblem is one row of Needs attention: a reading Radar computed, or
// an Issue Velero's objects raise.
type veleroProblem struct {
	ID       string
	Category string
	Title    string
	Detail   string
	Raw      string // Velero's own text, when Detail is Radar's reading of it
	NextStep string
	Subject  veleroRef
	Related  []veleroRef
	Lead     string
	Tone     Tone
	IsIssue  bool // ID is an Issue's, rather than a reading of Radar's
}

// veleroAttention is the Overview's Needs attention list. One fault is one
// row: a stopped server's row names the schedules it leaves late, which get
// no row of their own, and storage it leaves unvalidated is not listed.
func veleroAttention(d velerosvc.WorkspaceResponse, inst string) []veleroProblem {
	var out []veleroProblem
	down := map[string]bool{}
	disabled := map[string]bool{}
	for _, in := range d.Installations {
		if inst != "" && in.Namespace != inst {
			continue
		}
		if in.Server.Replicas != nil && *in.Server.Replicas == 0 {
			down[in.Namespace] = true
		}
	}
	scheds := inInstallation(d.Schedules, inst, func(s vel.ScheduleReading) string { return s.Namespace })
	for _, in := range d.Installations {
		if (inst != "" && in.Namespace != inst) || !down[in.Namespace] {
			continue
		}
		var late []string
		for _, s := range scheds {
			if s.Namespace == in.Namespace && s.Attention && s.State == vel.StateLate {
				late = append(late, s.Name)
			}
		}
		detail := "No pods, so no new scheduled backups are submitted and no storage location is validated."
		if len(late) > 0 {
			detail += fmt.Sprintf(" %s missed runs: %s.", plural(len(late), "schedule has", "schedules have"), namesAndMore(late, 3))
		}
		out = append(out, veleroProblem{
			ID: "server:" + in.Namespace, Category: "server", Title: "Velero server not running", Detail: detail,
			NextStep: veleroStartServer, Tone: ToneUnhealthy,
			Subject: veleroRef{"Deployment", "apps", in.Namespace, orDefault(in.Server.Deployment, "velero")},
		})
	}
	for _, in := range d.Installations {
		if (inst != "" && in.Namespace != inst) || down[in.Namespace] || !in.Server.BackupsDisabled {
			continue
		}
		var names []string
		for _, s := range scheds {
			if s.Namespace == in.Namespace && s.State != vel.StatePaused {
				names = append(names, s.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		disabled[in.Namespace] = true
		out = append(out, veleroProblem{
			ID: "backups-disabled:" + in.Namespace, Category: "server", Title: "Velero backups disabled",
			Detail: fmt.Sprintf("The server runs without its backup controller (--restore-only, or --disable-controllers naming backup or backup-queue), so no backup runs: %s %s %s up nothing.",
				cond(len(names) == 1, "schedule", fmt.Sprintf("%d schedules,", len(names))), namesAndMore(names, 3), cond(len(names) == 1, "backs", "back")),
			NextStep: "Enable the backup controller on the Velero server, or pause the schedules",
			Tone:     ToneUnhealthy,
			Subject:  veleroRef{"Deployment", "apps", in.Namespace, orDefault(in.Server.Deployment, "velero")},
		})
	}
	for _, s := range scheds {
		if !s.Attention || (down[s.Namespace] && s.State == vel.StateLate) || (disabled[s.Namespace] && s.State == vel.StateHeld) {
			continue
		}
		out = append(out, scheduleProblem(s, down[s.Namespace]))
	}
	for _, l := range inInstallation(d.Locations, inst, func(l vel.LocationReading) string { return l.Namespace }) {
		if !l.Attention || (l.Reason == vel.ReasonServerDown && down[l.Namespace]) {
			continue
		}
		out = append(out, locationProblem(l))
	}
	for _, is := range d.Issues {
		if inst != "" && is.Namespace != inst {
			continue
		}
		p := issueProblem(is)
		p.NextStep = "" // said on the object's own page
		out = append(out, p)
	}
	return out
}

// veleroCapped counts the Issues the server counted but did not send.
func veleroCapped(d velerosvc.WorkspaceResponse, inst string) int {
	n := 0
	for ns, total := range d.IssueTotals {
		if inst != "" && ns != inst {
			continue
		}
		sent := 0
		for _, is := range d.Issues {
			if is.Namespace == ns {
				sent++
			}
		}
		n += max(0, total-sent)
	}
	return n
}

func scheduleProblem(s vel.ScheduleReading, serverShown bool) veleroProblem {
	p := veleroProblem{
		ID: "schedule:" + s.Namespace + "/" + s.Name, Category: "schedule", Title: scheduleStateLabel(s.State),
		Detail: scheduleReasonText(s, serverShown), NextStep: scheduleNextStep(s),
		Subject: veleroRef{"Schedule", veleroGroup, s.Namespace, s.Name},
		Tone:    scheduleTone(s),
	}
	if p.Tone == ToneHealthy {
		p.Tone = ToneNeutral
	}
	if s.State == vel.StateHeld && s.Blocker != nil {
		p.Lead = "Queued backup:"
		p.Related = []veleroRef{{"Backup", veleroGroup, s.Namespace, s.Blocker.Name}}
	}
	return p
}

func locationProblem(l vel.LocationReading) veleroProblem {
	title := "Validation overdue"
	if l.NeverValidated {
		title = "Never validated"
	}
	step := veleroCheckServer
	if l.Reason == vel.ReasonServerDown {
		step = veleroStartServer
	}
	return veleroProblem{
		ID: "location:" + l.Namespace + "/" + l.Name, Category: "location", Title: title, Detail: locationReasonText(l),
		NextStep: step, Subject: veleroRef{"BackupStorageLocation", veleroGroup, l.Namespace, l.Name},
		Tone: ToneDegraded,
	}
}

func issueProblem(is velerosvc.Issue) veleroProblem {
	msg := strings.TrimSpace(is.Message)
	plain := veleroPlainReason(msg)
	var parts []string
	if plain != "" {
		parts = append(parts, vlScreenSentence(plain))
	} else if msg != "" {
		parts = append(parts, vlScreenSentence(msg))
	}
	if c := strings.TrimSpace(is.Cause); c != "" {
		parts = append(parts, vlScreenSentence(c))
	}
	p := veleroProblem{
		ID: is.ID, Category: string(is.Category), Title: veleroIssueTitle(is), Detail: strings.Join(parts, " "),
		NextStep: veleroIssueNextStep(is),
		Subject:  veleroRef{is.Kind, orDefault(is.Group, veleroGroup), is.Namespace, is.Name},
		Tone:     ToneDegraded, IsIssue: true,
	}
	if plain != "" {
		p.Raw = msg
	}
	if is.Severity == issuesapi.SeverityCritical {
		p.Tone = ToneUnhealthy
	}
	if len(is.Affected) > 0 {
		p.Lead = "Velero rejected " + plural(len(is.Affected), "run", "runs") + " because of it:"
		for _, r := range is.Affected {
			p.Related = append(p.Related, veleroRef{r.Kind, orDefault(r.Group, veleroGroup), orDefault(r.Namespace, is.Namespace), r.Name})
		}
	}
	return p
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// namesAndMore lists the first few names and counts the rest.
func namesAndMore(names []string, shown int) string {
	if len(names) <= shown {
		return joinAnd(names)
	}
	rest := len(names) - shown
	return strings.Join(names[:shown], ", ") + " and " + plural(rest, "more", "more")
}

func joinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

const (
	veleroStartServer   = "Start the Velero server Deployment, or find out why its pods don’t run"
	veleroCheckServer   = "Check that the Velero server is running, and read its logs"
	veleroCheckHeld     = "Check that the Velero server is running with its backup controller enabled, and inspect its logs for the queued backup."
	veleroDropQueued    = "Check that the Velero server is running with its backup controller enabled, or open the queued backup and use Delete object: nothing of it is in storage."
	veleroShortenName   = "Recreate the schedule with a name of 63 characters or fewer"
	veleroWritable      = "Point the schedule at a writable storage location, or set its location back to ReadWrite"
	veleroCheckSchedCtl = "Check that the Velero server is running with its schedule controller, and read its logs"
)

var scheduleStateLabels = map[vel.ScheduleState]string{
	vel.StatePaused: "Paused", vel.StateSchedulingDisabled: "Scheduling disabled", vel.StateRejected: "Rejected",
	vel.StateCannotRun: "Cannot run", vel.StateNotValidated: "Not validated", vel.StateUnknown: "Unknown",
	vel.StateAlwaysDue: "Always due", vel.StateSkipPending: "Skipping next run", vel.StateHeld: "Held",
	vel.StateLate: "Late", vel.StateProbablyLate: "Probably late", vel.StateLateOrHeld: "Late or held",
	vel.StatePossiblyLate: "Possibly late", vel.StateDue: "Due", vel.StateOnSchedule: "On schedule",
}

func scheduleStateLabel(s vel.ScheduleState) string {
	if l, ok := scheduleStateLabels[s]; ok {
		return l
	}
	return string(s)
}

func scheduleTone(s vel.ScheduleReading) Tone {
	switch s.State {
	case vel.StateRejected, vel.StateCannotRun, vel.StateAlwaysDue, vel.StateLate:
		return ToneUnhealthy
	case vel.StateNotValidated, vel.StatePossiblyLate:
		return ToneDegraded
	case vel.StateProbablyLate, vel.StateLateOrHeld:
		return ToneAlert
	case vel.StateHeld:
		if s.Attention {
			return ToneAlert
		}
	case vel.StateOnSchedule:
		return ToneHealthy
	}
	return ToneNeutral
}

var veleroFailedPhases = map[string]bool{
	"Failed": true, "FailedValidation": true, "PartiallyFailed": true,
	"FinalizingPartiallyFailed": true, "WaitingForPluginOperationsPartiallyFailed": true,
}

// scheduleBadge is how a schedule's state reads on its badge. Due within its
// grace while the server runs is on schedule: Velero submits it on its next
// pass. A schedule that would read healthy says so only when its newest run
// did not fail, and in green only when its zone and day matching are certain.
func scheduleBadge(s vel.ScheduleReading) (string, Tone, string) {
	on := s.State == vel.StateOnSchedule || (s.State == vel.StateDue && s.Reason != vel.ReasonServerDown)
	if !on {
		return scheduleStateLabel(s.State), scheduleTone(s), ""
	}
	if n := s.Runs.Newest; n != nil && veleroFailedPhases[n.Phase] {
		what := "partially failed"
		switch n.Phase {
		case "FailedValidation":
			what = "was rejected"
		case "Failed":
			what = "failed"
		}
		return "Last run failed", ToneAlert, fmt.Sprintf("Its newest run, %s, %s.", n.Name, what)
	}
	if !zoneConfirmed(s.Zone) || s.DayMatch == "unknown" {
		return "On schedule", ToneNeutral, ""
	}
	return "On schedule", ToneHealthy, ""
}

func zoneConfirmed(z vel.Zone) bool {
	return z.Source != "inferred" && z.Source != "unknown"
}

const serverDownSentence = "The Velero server has no pods, so nothing submits backups."

// scheduleReasonText says why a schedule is in its state. serverShown: the
// stopped server is already named on screen, so its consequences don't
// repeat it.
func scheduleReasonText(s vel.ScheduleReading, serverShown bool) string {
	serverDown, isDown := "", s.Reason == vel.ReasonServerDown
	if isDown && !serverShown {
		serverDown = " " + serverDownSentence
	}
	zoneToo := cond(zoneConfirmed(s.Zone), "", " Radar also couldn’t confirm the Velero server’s time zone.")
	switch s.State {
	case vel.StatePaused:
		return "Paused. Velero submits no backups for it until it is resumed."
	case vel.StateSchedulingDisabled:
		return "This Velero server runs without its schedule controller (--restore-only or --disable-controllers), so no schedule runs."
	case vel.StateRejected:
		if len(s.ValidationErrors) > 0 {
			return "Velero rejected this schedule: " + strings.Join(s.ValidationErrors, "; ")
		}
		return "Velero rejected this schedule, so it does not run."
	case vel.StateCannotRun:
		if s.Reason == vel.ReasonLocationReadOnly {
			return fmt.Sprintf("Its storage location %s is read-only, so Velero rejects every backup this schedule submits.", s.Location.Name)
		}
		return "This schedule’s name is longer than 63 characters, too long for the label Velero puts on its backups, so Velero submits no runs."
	case vel.StateNotValidated:
		if !s.Attention {
			return "Waiting for Velero to validate this schedule."
		}
		if isDown {
			return "Velero hasn’t validated this schedule." + serverDown
		}
		if s.Created.IsZero() {
			return "Velero hasn’t validated this schedule. It validates a new schedule as soon as it sees it, so its controller may not be processing schedules."
		}
		return fmt.Sprintf("Velero hasn’t validated this schedule since it was created %s ago, so its controller may not be processing schedules.", vlScreenAge(s.Created))
	case vel.StateUnknown:
		return "Radar can’t read this cron expression the way Velero does, so it can’t say when the schedule runs next."
	case vel.StateAlwaysDue:
		return "This cron expression has no future time, so Velero treats the schedule as always due and submits a new backup whenever none of its backups is waiting to start or running."
	case vel.StateSkipPending:
		return "Set to skip its next run (skipImmediately). Velero moves the schedule past it on its next pass."
	case vel.StateHeld:
		if b := s.Blocker; b != nil {
			if s.Reason == vel.ReasonUnstartedBlocker {
				return fmt.Sprintf("Its backup hasn’t started for %s; Velero submits nothing new until it does.", vlScreenAge(b.Created))
			}
			if b.Phase == "" || b.Phase == "New" {
				return fmt.Sprintf("Its backup was submitted %s and hasn’t started; Velero submits nothing new until it does.", vlScreenAgo(b.Created))
			}
		}
		return "A backup from this schedule is still running; Velero submits the next one after it finishes."
	case vel.StateLate:
		since := "since the schedule was created"
		if s.LastSubmitted != nil {
			since = fmt.Sprintf("since %s (%s)", localTime(*s.LastSubmitted), vlScreenAgo(*s.LastSubmitted))
		}
		cause := " Velero does not catch up on missed runs."
		if isDown {
			cause = serverDown
		}
		return fmt.Sprintf("No backup submitted %s; %s.%s", since, missedText(s.MissedRuns), cause)
	case vel.StateProbablyLate:
		if isDown {
			return "Past its scheduled time." + serverDown
		}
		if s.Reason == vel.ReasonDayMatchUnconfirmed {
			return "Looks late whichever days Velero runs it on. " + dayMatchUnknown + zoneToo
		}
		return "Looks late, but Radar couldn’t confirm the Velero server’s time zone."
	case vel.StateLateOrHeld:
		if isDown {
			return "Past its scheduled time." + serverDown
		}
		return "Past its scheduled time. Radar can’t read this namespace’s backups, so a running backup may be holding it."
	case vel.StatePossiblyLate:
		if s.Reason == vel.ReasonDayMatchUnconfirmed {
			return "Past its estimated time, but it may not be due yet. " + dayMatchUnknown + zoneToo
		}
		return "Past its estimated time, but Radar couldn’t confirm the Velero server’s time zone, so it may not be due yet."
	case vel.StateDue:
		if isDown {
			return cond(serverShown, "Due now, but nothing submits it until the server starts.", "Due now, but the Velero server has no pods, so nothing will submit it.")
		}
		return "Due now. Velero normally submits it within a few minutes."
	}
	return "On schedule"
}

const dayMatchUnknown = "Radar couldn’t read the Velero server’s version: Velero 1.18.3 and later run this schedule only on days matching both its day of month and day of week, earlier versions on days matching either."

func missedText(n int) string {
	switch {
	case n == 0:
		return "its scheduled time passed"
	case n >= 100:
		return "at least 100 scheduled times passed"
	}
	return plural(n, "scheduled time", "scheduled times") + " passed"
}

func scheduleNextStep(s vel.ScheduleReading) string {
	if s.Reason == vel.ReasonServerDown {
		return veleroStartServer
	}
	switch s.State {
	case vel.StateCannotRun:
		if s.Reason == vel.ReasonLocationReadOnly {
			return veleroWritable
		}
		return veleroShortenName
	case vel.StateAlwaysDue:
		return "Change the cron expression to one with a future time"
	case vel.StateRejected:
		return "Fix what Velero rejected in the schedule; Velero validates it again when it changes"
	case vel.StateHeld:
		// A run Velero never started nor gave a location has nothing in storage.
		if b := s.Blocker; b != nil && (b.Phase == "" || b.Phase == "New") && b.StorageLocation == "" {
			return veleroDropQueued
		}
		return veleroCheckHeld
	case vel.StateLate, vel.StateProbablyLate, vel.StateLateOrHeld:
		return veleroCheckSchedCtl
	case vel.StateNotValidated:
		return veleroCheckServer
	}
	return ""
}

func locationReasonText(l vel.LocationReading) string {
	cause := ""
	if l.Reason == vel.ReasonServerDown {
		cause = " The Velero server has no pods, so nothing validates it."
	}
	if l.NeverValidated {
		return "Velero has never validated this location; it validates a new location as soon as it sees it." + cause
	}
	if l.ValidationOverdue && l.LastValidation != nil && l.Frequency != nil {
		return fmt.Sprintf("Velero last validated this location %s ago; it validates every %s.%s",
			vlScreenAge(*l.LastValidation), vlScreenSpan(time.Duration(l.Frequency.Seconds)*time.Second), cause)
	}
	return ""
}

var veleroReasonTitles = map[string]string{
	"BackupPartiallyFailed":             "Backup partially failed",
	"BackupValidationFailed":            "Backup rejected by Velero",
	"RestoreFailed":                     "Restore failed",
	"RestorePartiallyFailed":            "Restore partially failed",
	"RestoreValidationFailed":           "Restore rejected by Velero",
	"ScheduleValidationFailed":          "Schedule rejected by Velero",
	"BackupRepositoryNotReady":          "Backup repository not ready",
	"VeleroRunStalled":                  "Velero run not progressing",
	"VeleroServerNotRunning":            "Velero server not running",
	"VeleroScheduleLate":                "Velero schedule late",
	"VeleroScheduleCannotRun":           "Velero schedule cannot run",
	"VeleroScheduleHeld":                "Velero schedule held",
	"VeleroScheduleNotValidated":        "Velero schedule not validated",
	"VeleroLocationValidationOverdue":   "Storage location validation overdue",
	"BackupRepositoryMaintenanceFailed": "Repository maintenance failing",
}

var veleroCategoryTitles = map[issuesapi.Category]string{
	"backup_failed":             "Backup failed",
	"backup_target_unavailable": "Backup target unavailable",
	"backup_stalled":            "Backup not progressing",
}

func veleroIssueTitle(is velerosvc.Issue) string {
	if t, ok := veleroReasonTitles[is.Reason]; ok {
		return t
	}
	if t, ok := veleroCategoryTitles[is.Category]; ok {
		return t
	}
	return strings.ReplaceAll(string(is.Category), "_", " ")
}

var veleroIssueSteps = map[string]string{
	"BackupFailed":                      "Show its errors, fix the cause, and run the backup again",
	"BackupPartiallyFailed":             "Show its errors to see what was not backed up, and run the backup again once fixed",
	"BackupValidationFailed":            "Fix what Velero rejected, and create the backup again",
	"RestoreFailed":                     "Show its errors, fix the cause, and run the restore again",
	"RestorePartiallyFailed":            "Show its errors to see what was not restored",
	"RestoreValidationFailed":           "Fix what Velero rejected, and create the restore again",
	"ScheduleValidationFailed":          "Fix what Velero rejected in the schedule; Velero validates it again when it changes",
	"BackupStorageLocationUnavailable":  "Check the storage location’s bucket, credentials and endpoint",
	"BackupRepositoryNotReady":          "Read the repository’s message and the Velero server’s logs",
	"BackupRepositoryMaintenanceFailed": "Read the maintenance job’s logs",
	"VeleroRunStalled":                  veleroCheckServer,
	"VeleroServerNotRunning":            veleroStartServer,
	"VeleroScheduleLate":                veleroCheckSchedCtl,
	"VeleroScheduleHeld":                veleroCheckHeld,
	"VeleroScheduleNotValidated":        veleroCheckServer,
	"VeleroLocationValidationOverdue":   veleroCheckServer,
}

// veleroIssueNextStep is the Issue's own action, else what its message
// means, else the step for its kind of fault.
func veleroIssueNextStep(is velerosvc.Issue) string {
	if a := strings.TrimSpace(is.Action); a != "" {
		return a
	}
	if is.Reason == "VeleroScheduleCannotRun" {
		if strings.Contains(is.Message, "63 characters") {
			return veleroShortenName
		}
		if strings.Contains(is.Message, "is read-only") {
			return veleroWritable
		}
	}
	if r := readVeleroReason(is.Message); r != nil {
		return r.step
	}
	if is.Reason == "VeleroScheduleCannotRun" {
		return "Change the cron expression to one with a future time"
	}
	return veleroIssueSteps[is.Reason]
}

type veleroReading struct{ plain, step string }

// Velero passes the object store's and the network's errors through as it
// gets them (an AWS SDK error inside a gRPC error inside a sentence), so the
// common ones read as one plain line with a next step. Credentials come
// first: a wrong key is also a 403.
var veleroReasons = []struct {
	re   *regexp.Regexp
	read func(m []string) veleroReading
}{
	{regexp.MustCompile(`(?i)found an? (backup|restore) with status "?InProgress"? during the server starting`), func(m []string) veleroReading {
		k := strings.ToLower(m[1])
		return veleroReading{"Velero restarted while this " + k + " ran, so it was marked Failed", "Run the " + k + " again"}
	}},
	{regexp.MustCompile(`(?i)NoSuchBucket|bucket does not exist`), func([]string) veleroReading {
		return veleroReading{"The bucket doesn’t exist", "Create the bucket, or point the storage location at an existing one"}
	}},
	{regexp.MustCompile(`(?i)InvalidAccessKeyId|SignatureDoesNotMatch`), func([]string) veleroReading {
		return veleroReading{"Velero’s credentials are wrong", "Fix the credentials Secret Velero uses for this storage location"}
	}},
	{regexp.MustCompile(`(?i)AccessDenied|Forbidden|status code:? 403`), func([]string) veleroReading {
		return veleroReading{"Velero’s credentials can’t access the bucket", "Fix the credentials Secret Velero uses for this storage location, or grant them access to the bucket"}
	}},
	{regexp.MustCompile(`(?i)no such host|i/o timeout|TLS handshake timeout|connection refused|network is unreachable`), func([]string) veleroReading {
		return veleroReading{"Velero can’t reach the object store", "Check the storage location’s endpoint, and that the Velero server can reach it"}
	}},
	{regexp.MustCompile(`(?i)(?:BackupStorageLocation|backup storage location|BSL) "?([a-z0-9][a-z0-9.-]*)"? (?:is in Unavailable status|is currently in Unavailable state)|The BSL "?([a-z0-9][a-z0-9.-]*)"? is unavailable`), func(m []string) veleroReading {
		n := orDefault(m[1], m[2])
		return veleroReading{"Its storage location " + n + " is unavailable", "Make storage location " + n + " available, then try again"}
	}},
	{regexp.MustCompile(`(?i)(?:BackupStorageLocation|backup storage location|BSL) "?([a-z0-9][a-z0-9.-]*)"? is currently in read-only mode`), func(m []string) veleroReading {
		return veleroReading{"Its storage location " + m[1] + " is read-only", "Set storage location " + m[1] + " to read-write, or use another location"}
	}},
	{regexp.MustCompile(`(?i)(?:BackupStorageLocation|backup storage location|BSL) "?([a-z0-9][a-z0-9.-]*)"? not found`), func(m []string) veleroReading {
		return veleroReading{"Its storage location " + m[1] + " doesn’t exist", "Create storage location " + m[1] + ", or use one that exists"}
	}},
	{regexp.MustCompile(`(?i)not specified at backup creation time and the (?:server )?default "?([a-z0-9][a-z0-9.-]*)"? (?:does not exist|was not found)`), func(m []string) veleroReading {
		return veleroReading{"It names no storage location, and the default, " + m[1] + ", doesn’t exist", "Name an existing storage location, or create the default, then create the backup again"}
	}},
	{regexp.MustCompile(`(?i)^backup is still in progress$`), func([]string) veleroReading {
		return veleroReading{"The backup was still running", "Wait for the backup to finish, then delete it again"}
	}},
	{regexp.MustCompile(`(?i)^backup not found$`), func([]string) veleroReading {
		return veleroReading{"Velero couldn’t find the backup", "Check that the backup still exists"}
	}},
}

func readVeleroReason(msg string) *veleroReading {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return nil
	}
	for _, r := range veleroReasons {
		if m := r.re.FindStringSubmatch(msg); m != nil {
			out := r.read(m)
			return &out
		}
	}
	return nil
}

// veleroPlainReason is one plain line for a raw Velero or object-store
// message, or "" when Radar does not recognise it.
func veleroPlainReason(msg string) string {
	if r := readVeleroReason(msg); r != nil {
		return r.plain
	}
	return ""
}

// cadenceText says a schedule's cadence in plain words, or "" for a shape
// Radar does not describe, where the cron itself is the answer.
func cadenceText(cron string) string {
	bare := strings.TrimSpace(cron)
	if i := strings.Index(bare, " "); i > 0 && (strings.HasPrefix(strings.ToUpper(bare), "CRON_TZ=") || strings.HasPrefix(strings.ToUpper(bare), "TZ=")) {
		bare = strings.TrimSpace(bare[i+1:])
	}
	switch strings.ToLower(bare) {
	case "@yearly", "@annually":
		return "Yearly on January 1 at midnight"
	case "@monthly":
		return "Monthly on the 1st at midnight"
	case "@weekly":
		return "Weekly on Sunday at midnight"
	case "@daily", "@midnight":
		return "Daily at midnight"
	case "@hourly":
		return "Every hour"
	}
	if rest, ok := strings.CutPrefix(bare, "@every "); ok {
		return "Every " + strings.TrimSpace(rest)
	}
	// The one wording the lists of every cron share.
	bare = strings.Join(strings.Fields(bare), " ")
	if words := cronWords(bare); words != bare {
		return words
	}
	return ""
}

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return strconv.Itoa(n) + suffix
}

// nextRunText is when a schedule runs next, "~" prefixed when the zone or
// day matching it was evaluated in is not certain. A next run in the past is
// when it was due; it did not happen.
func nextRunText(s vel.ScheduleReading, now time.Time) string {
	if s.NextRun == nil {
		return "—"
	}
	var t string
	if !s.NextRun.After(now) {
		t = "was due " + vlScreenAgo(*s.NextRun)
	} else {
		t = "in " + vlScreenSpan(s.NextRun.Sub(now))
	}
	if !s.NextRunCertain {
		t = "~" + t
	}
	return t
}

// newestSuccessText is a schedule's newest Completed run. Velero deletes
// expired backups, so none kept is not "never".
func newestSuccessText(s vel.ScheduleReading) string {
	switch {
	case s.Runs.Read == vel.RunsReadUnknown:
		return "Unknown — backups were not read"
	case s.Runs.NewestCompleted != nil:
		return vlScreenAgo(runTime(*s.Runs.NewestCompleted))
	case s.LastSubmitted == nil && s.Runs.Newest == nil:
		return "Never"
	}
	return "None kept"
}

var veleroHours = regexp.MustCompile(`^(\d+)h0m0s$`)

// retentionText says a Go duration ttl as people say it; "" is the server's
// default, which Velero also substitutes for an explicit zero.
func retentionText(ttl string) string {
	if ttl == "" {
		return "Server default"
	}
	m := veleroHours.FindStringSubmatch(ttl)
	if m == nil {
		return ttl
	}
	h, err := strconv.Atoi(m[1])
	switch {
	case err != nil:
		return ttl
	case h > 0 && h%24 == 0:
		return plural(h/24, "day", "days")
	}
	return plural(h, "hour", "hours")
}

// shortDuration is a duration in its largest whole unit: 45s, 12m, 5h, 3d.
func shortDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func localTime(t time.Time) string { return t.Local().Format("Jan 2, 15:04") }

func runTime(r vel.ScheduleRun) time.Time {
	if r.Completed != nil {
		return *r.Completed
	}
	return r.RanAt
}

// shown filters a run list by its search and the Failed segment, and counts
// what the search alone leaves.
func (r *veleroRunList) shown() (rows []velerosvc.RunRow, all, failed int) {
	q := strings.ToLower(r.query)
	for _, row := range r.data.Runs {
		if q != "" && !strings.Contains(strings.ToLower(row.Name), q) && !(r.plural == "restores" && strings.Contains(strings.ToLower(row.BackupName), q)) {
			continue
		}
		bad := veleroFailedPhases[row.Phase]
		all++
		if bad {
			failed++
		}
		if bad || !r.failedOnly {
			rows = append(rows, row)
		}
	}
	return rows, all, failed
}

func runPhaseTone(phase string) Tone {
	switch phase {
	case "Completed":
		return ToneHealthy
	case "Failed", "FailedValidation":
		return ToneUnhealthy
	case "PartiallyFailed", "FinalizingPartiallyFailed", "WaitingForPluginOperationsPartiallyFailed":
		return ToneAlert
	case "Deleting":
		return ToneDegraded
	}
	return ToneNeutral
}

func runPhaseLabel(phase string) string { return veleroLabel(phase) }

// restoredInto says where a restore put things: every namespace in the backup
// or the ones it includes, each mapped one with its destination, and what it
// excludes. A mapping for an excluded namespace does nothing.
func restoredInto(r velerosvc.RunRow) string {
	if r.Phase == "FailedValidation" {
		return "Nothing — rejected"
	}
	var inc, exc []string
	if r.IncludedNamespaces != nil {
		inc = *r.IncludedNamespaces
	}
	if r.ExcludedNamespaces != nil {
		exc = *r.ExcludedNamespaces
	}
	every := len(inc) == 0 || slices.Contains(inc, "*")
	if every {
		inc = nil
		for ns := range r.NamespaceMapping {
			if !slices.Contains(exc, ns) {
				inc = append(inc, ns)
			}
		}
		slices.Sort(inc)
	}
	parts := make([]string, len(inc))
	for i, ns := range inc {
		parts[i] = ns
		if to := r.NamespaceMapping[ns]; to != "" {
			parts[i] += " → " + to
		}
	}
	text := strings.Join(parts, ", ")
	if every {
		text = "Every namespace in the backup" + cond(text == "", "", ", with "+text)
	}
	if len(exc) > 0 {
		text += ", except " + strings.Join(exc, ", ")
	}
	return text
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// veleroObjectProblems is what Radar has for one Velero object: its schedule
// or location reading when that needs attention, then Velero's Issues about
// it or naming it among the runs a fault rejected.
func veleroObjectProblems(d velerosvc.WorkspaceResponse, kind, namespace, name string) []veleroProblem {
	var out []veleroProblem
	switch kind {
	case "Schedule":
		for _, s := range d.Schedules {
			if s.Namespace == namespace && s.Name == name && s.Attention {
				p := scheduleProblem(s, false)
				p.Title = "Schedule " + strings.ToLower(p.Title)
				out = append(out, p)
			}
		}
	case "BackupStorageLocation":
		for _, l := range d.Locations {
			if l.Namespace == namespace && l.Name == name && l.Attention {
				p := locationProblem(l)
				p.Title = "Storage location " + strings.ToLower(p.Title[:1]) + p.Title[1:]
				out = append(out, p)
			}
		}
	}
	for _, is := range d.Issues {
		match := is.Kind == kind && is.Namespace == namespace && is.Name == name
		for _, r := range is.Affected {
			if r.Kind == kind && orDefault(r.Namespace, is.Namespace) == namespace && r.Name == name {
				match = true
			}
		}
		if match {
			out = append(out, issueProblem(is))
		}
	}
	return out
}

func (v *veleroView) schedule(namespace, name string) (vel.ScheduleReading, bool) {
	for _, s := range v.data.Schedules {
		if s.Namespace == namespace && s.Name == name {
			return s, true
		}
	}
	return vel.ScheduleReading{}, false
}

func (v *veleroView) location(namespace, name string) (vel.LocationReading, bool) {
	for _, l := range v.data.Locations {
		if l.Namespace == namespace && l.Name == name {
			return l, true
		}
	}
	return vel.LocationReading{}, false
}
