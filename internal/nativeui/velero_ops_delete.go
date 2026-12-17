package nativeui

import (
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/lobehub/lobe-mygo/pkg/feedback"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

// How a Velero Backup is deleted, and where a deletion asked for stands
// (web/src/components/velero/VeleroDeleteBackup.tsx, backupDelete.tsx).

// vlOpDeletion is GET .../deletion (internal/server/velero_delete.go).
type vlOpDeletion struct {
	State   string   `json:"state"`
	Errors  []string `json:"errors"`
	Request string   `json:"request"`
	Created string   `json:"created"`
	// ServerStopped is said of a waiting request only.
	ServerStopped bool `json:"serverStopped"`
}

func (d vlOpDeletion) settled() bool {
	switch d.State {
	case "refused", "failed", "unknown", "deleted":
		return true
	}
	return false
}

func (o *vlOpObject) follows() bool {
	if o.deletion.err != nil {
		st := errorStatus(o.deletion.err)
		return st < 400 || st >= 500
	}
	return !o.deletion.ok || !o.deletion.data.settled()
}

// vlOpDeletePath is how a Backup is deleted from Radar.
type vlOpDeletePath int

const (
	// vlOpPathPending: not decided yet, so neither delete is offered.
	vlOpPathPending vlOpDeletePath = iota
	// vlOpPathRequest: Delete backup, a DeleteBackupRequest.
	vlOpPathRequest
	// vlOpPathUnstored and vlOpPathRejected: Delete object, offered only where
	// Velero would never act on a request and nothing is in storage.
	vlOpPathUnstored
	vlOpPathRejected
)

func (p vlOpDeletePath) object() bool { return p == vlOpPathUnstored || p == vlOpPathRejected }

type vlOpRequests int

const (
	vlOpRequestUnknown vlOpRequests = iota
	vlOpRequestNone
	vlOpRequestOpen
)

// vlOpPathOf is the delete that applies to one Backup. missing is whether a
// storage location is known not to exist.
func vlOpPathOf(backup map[string]any, requests vlOpRequests, missing func(location string) bool) vlOpDeletePath {
	if len(backup) == 0 {
		return vlOpPathPending
	}
	finalizers, _ := dig(backup, "metadata", "finalizers").([]any)
	if str(backup, "metadata", "deletionTimestamp") != "" || len(finalizers) > 0 {
		return vlOpPathRequest
	}
	phase, location := str(backup, "status", "phase"), str(backup, "spec", "storageLocation")
	path := vlOpPathRequest
	switch {
	// Queued and ReadyToStart are not included: Velero's queue may be handing
	// the backup to its controller.
	case (phase == "" || phase == "New") && location == "":
		path = vlOpPathUnstored
	case phase == "FailedValidation" && (location == "" || missing(location)):
		path = vlOpPathRejected
	}
	switch {
	case path == vlOpPathRequest || requests == vlOpRequestOpen:
		return vlOpPathRequest
	case requests == vlOpRequestUnknown:
		return vlOpPathPending
	}
	return path
}

// veleroLocationMissing is whether every storage location in namespace was read
// and name is not among them.
func (a *App) veleroLocationMissing(namespace, name string) bool {
	if !a.velero.loaded {
		return false
	}
	if _, ok := a.velero.location(namespace, name); ok {
		return false
	}
	return vlOpCovers(a.velero.data.Coverage["backupStorageLocations"], namespace)
}

// vlOpView is what the header of a Backup offers or says.
type vlOpView struct {
	path vlOpDeletePath
	// chip stands in for the button while a deletion is under way or unreadable.
	chip, chipTip string
	chipTone      Tone
	spin          bool
	// blocked is why Velero would refuse to delete the backup now.
	blocked string
	nothing bool
}

const vlOpPartly = "Some of its data may already have been removed."

func (a *App) veleroDeleteView(o *vlOpObject) vlOpView {
	b := o.d.read.Resource
	ns, phase := o.d.namespace, str(b, "status", "phase")
	del, read := o.deletion.data, o.deletion.ok
	if str(b, "metadata", "uid") == "" {
		return vlOpView{nothing: true}
	}
	request := orDefault(del.Request, o.request)
	started := request != "" || phase == "Deleting"
	open := started && !(read && del.settled())
	requests := vlOpRequestNone
	switch {
	case !read && o.deletion.err == nil:
		requests = vlOpRequestUnknown
	case o.deletion.err != nil || open:
		requests = vlOpRequestOpen
	}
	missing := func(name string) bool { return a.veleroLocationMissing(ns, name) }
	v := vlOpView{path: vlOpPathOf(b, requests, missing)}
	if v.path.object() {
		return v
	}
	if read && del.State == "deleted" {
		return vlOpView{nothing: true}
	}
	// A backup only Delete object could remove, whose requests can't be read
	// now: say so rather than offer a Delete backup Velero would refuse.
	objectUnreadable := o.deletion.err != nil && vlOpPathOf(b, vlOpRequestNone, missing).object()
	if o.deletion.err != nil && !read || objectUnreadable || open {
		switch {
		case o.deletion.err != nil && (!read || objectUnreadable):
			v.chipTone = ToneDegraded
			v.chip = cond(started && !objectUnreadable, "Deletion requested", "Deletion status unreadable")
			v.chipTip = cond(started, "Velero was asked to delete this backup, but Radar can’t read how it is going: ",
				"Radar can’t read this backup’s deletion requests: ") + o.deletion.err.Error()
		default:
			v.spin = true
			v.chip, v.chipTip = "Deleting…", "Velero was asked to delete this backup."
			switch {
			case del.State == "waiting" && del.ServerStopped:
				v.chip, v.chipTip = "Waiting for Velero", "Waiting for the Velero server, which isn’t running."
			case del.State == "waiting":
				v.chipTip = "Waiting for Velero to start deleting."
			case del.State == "inProgress":
				v.chipTip = "Velero is deleting the backup."
			}
		}
		return v
	}
	if v.path == vlOpPathPending {
		v.nothing = true
		return v
	}
	server, _ := a.veleroServer(ns)
	var location *vel.LocationReading
	if l, ok := a.velero.location(ns, str(b, "spec", "storageLocation")); ok && a.velero.loaded {
		location = &l
	}
	v.blocked = vlOpDeleteRefusal(b, location, server.Replicas != nil && *server.Replicas == 0, server.DeletionDisabled)
	return v
}

// vlOpDeleteRefusal is why Velero would refuse to delete this backup now, from
// what Radar can see, or "".
func vlOpDeleteRefusal(backup map[string]any, location *vel.LocationReading, stopped, disabled bool) string {
	phase, name := str(backup, "status", "phase"), str(backup, "spec", "storageLocation")
	switch {
	case vel.BackupStillRunning(phase):
		return "This backup is still running (" + phase + "). Velero deletes a backup only once it has finished."
	case stopped:
		return "The Velero server isn’t running, so nothing would be deleted now. Start it first."
	case disabled:
		return "Velero runs with its backup-deletion controller disabled (--restore-only or --disable-controllers=backup-deletion), so it would never process the deletion."
	case name == "":
		return "This backup has no storage location yet; wait for Velero to start it before deleting."
	case location != nil && location.AccessMode == "ReadOnly":
		return "Its storage location " + name + " is read-only, and Velero does not delete backups from a read-only location."
	case location != nil && location.Phase != "Available":
		return "Its storage location " + name + " is not available, and Velero deletes a backup only from an available location."
	}
	return ""
}

// vlOpRestoring are the Restores Velero has not finished: they still read the
// backup.
func vlOpRestoring(runs []velerosvc.RunRow) []string {
	var out []string
	for _, r := range runs {
		if r.Phase == "" || r.Phase == "New" || vel.BackupStillRunning(r.Phase) {
			out = append(out, r.Name)
		}
	}
	return out
}

// veleroDeletionRead follows one answer: the outcome of a request sent from
// this window is announced once.
func (a *App) veleroDeletionRead(o *vlOpObject, namespace, name string) {
	d := o.deletion.data
	if o.deletion.err != nil {
		log.Printf("[nativeui] Failed to read the deletion of backup %s/%s: %v", namespace, name, o.deletion.err)
		return
	}
	if d.State == "deleted" && !o.ended && a.veleroOps.obj == o {
		// The object goes with the backup.
		o.ended = true
		a.reloadList()
		if a.detail == o.d {
			a.loadDetail()
		}
	}
	if d.State != "refused" && d.State != "failed" {
		return
	}
	key := o.context + "\x00" + namespace + "\x00" + d.Request
	if said, sent := a.veleroOps.told[key]; !sent || said || d.Request == "" {
		return
	}
	a.veleroOps.told[key] = true
	t := &feedback.ToastProps{Type: feedback.ToastError, Title: "Velero refused to delete backup " + name, Description: strings.Join(d.Errors, "; ")}
	if d.State == "failed" {
		t.Title, t.Description = "Deleting backup "+name+" failed", strings.TrimSpace(vlOpPartly+" "+t.Description)
	}
	a.veleroOps.toast = t
}

// ---- The Deletion row of a Backup's summary

var vlOpRefusedLocation = regexp.MustCompile(`^Its storage location (\S+) (is unavailable|is read-only|doesn’t exist)$`)

// vlOpDeletionRow is the summary row of a deletion Velero settled without
// deleting: refused, failed, or ended where Radar can't tell. A refusal is
// about the request: the location may have changed since.
func (a *App) vlOpDeletionRow(d *detailState) (pgHARow, bool) {
	o := a.veleroOps.obj
	if o == nil || o.d != d || !isVeleroBackup(d.item) || !o.deletion.ok {
		return pgHARow{}, false
	}
	del := o.deletion.data
	label := map[string]string{"refused": "Refused", "failed": "Failed", "unknown": "Outcome unknown"}[del.State]
	if label == "" || del.State == "unknown" && del.Request == "" && str(d.read.Resource, "status", "phase") != "Deleting" {
		return pgHARow{}, false
	}
	raw, plain := strings.Join(del.Errors, "; "), make([]string, len(del.Errors))
	for i, e := range del.Errors {
		plain[i] = orDefault(veleroPlainReason(e), e)
	}
	reason := strings.Join(plain, "; ")
	tip := ""
	if raw != "" && raw != reason {
		tip = "Velero’s message: " + raw
	}
	runs := []pgHARun{{Text: label, Shade: cond(del.State == "unknown", shadeWarn, shadeBad)}}
	if at := parseTime(del.Created); !at.IsZero() {
		runs = append(runs, pgHARun{Text: " " + ago(at), Shade: shadeDim, Tip: localTime(at)})
	}
	say := func(s string) pgHARun { return pgHARun{Text: s, Tip: tip} }
	runs = append(runs, pgTxt(" — "))
	switch {
	case del.State == "unknown":
		runs = append(runs, say("Velero no longer has the request and the backup is still here; check the backup, or delete it again"))
	case del.State == "failed":
		runs = append(runs, say(strings.TrimSpace(vlOpPartly+" "+reason)))
	default:
		var m []string
		if len(del.Errors) == 1 {
			m = vlOpRefusedLocation.FindStringSubmatch(reason)
		}
		if m == nil {
			runs = append(runs, say(orDefault(vlOpLowerFirst(reason), "Velero gave no reason")+"; nothing was deleted"))
			break
		}
		then := map[string]string{"is unavailable": "was unavailable", "is read-only": "was read-only", "doesn’t exist": "didn’t exist"}[m[2]]
		tip = "Velero’s message: " + raw
		where := pgMono(m[1])
		if _, ok := a.velero.location(d.namespace, m[1]); ok {
			where = pgTo("BackupStorageLocation", veleroGroup, d.namespace, m[1], "")
		}
		runs = append(runs, say("at the time, storage location "), where, say(" "+then+"; nothing was deleted"))
	}
	return pgRow("Deletion", pgLine(runs...)), true
}

var vlOpWord = regexp.MustCompile(`^[A-Z][a-z]`)

func vlOpLowerFirst(s string) string {
	if !vlOpWord.MatchString(s) || strings.HasPrefix(s, "Velero") {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// vlOpDeletesObject is whether Delete object is what the header of this Backup
// offers, for the page's next step.
func (a *App) vlOpDeletesObject(d *detailState) bool {
	o := a.veleroOps.obj
	return o != nil && o.d == d && isVeleroBackup(d.item) && a.veleroDeleteView(o).path.object()
}

// ---- Delete object

// vlOpObjectDelete marks the generic delete dialog of a Backup Velero never
// stored.
type vlOpObjectDelete struct{ title, text string }

func vlOpObjectNotice(path vlOpDeletePath, backup map[string]any) *vlOpObjectDelete {
	location := str(backup, "spec", "storageLocation")
	why := "Velero never started this backup and gave it no storage location, so it won’t act on a deletion request for it."
	if path == vlOpPathRejected {
		why = "Velero rejected this backup before it ran, so it wrote nothing, and " +
			cond(location != "", "its storage location "+location+" doesn’t exist", "it has no storage location") +
			", so Velero won’t act on a deletion request for it."
	}
	// Velero submits nothing new for a schedule while one of its runs is New.
	if s := str(backup, "metadata", "labels", "velero.io/schedule-name"); s != "" && path == vlOpPathUnstored {
		why += " While it is queued, Velero holds schedule " + s + "; deleting it removes that hold."
	}
	return &vlOpObjectDelete{"Nothing of this backup is in storage", why}
}

func (a *App) deleteVeleroObject(d *detailState, path vlOpDeletePath) {
	dl := &actionDialog{
		verb: actDelete, item: d.item, namespace: d.namespace, name: d.name, open: true,
		uid:     str(d.read.Resource, "metadata", "uid"),
		version: str(d.read.Resource, "metadata", "resourceVersion"),
		velero:  vlOpObjectNotice(path, d.read.Resource),
	}
	a.loadCascade(dl)
	a.dlg = dl
}

// openVeleroDelete opens the delete that applies to the open Backup, or says
// why none does now.
func (a *App) openVeleroDelete(d *detailState) {
	v := a.veleroDeleteView(a.veleroOps.of(d, a.context))
	switch {
	case v.path.object():
		a.deleteVeleroObject(d, v.path)
	case v.chip != "":
		a.toast = v.chipTip
	case v.nothing:
		a.toast = "Radar hasn’t read this backup’s deletion requests yet"
	case v.blocked != "":
		a.toast = v.blocked
	default:
		a.openVeleroOp(d, vlOpDelete)
	}
}

func vlOpRestoresNote(names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf("Restore %s is still restoring from this backup. Deleting it removes the data it reads, so it may fail.", names[0])
	}
	return fmt.Sprintf("Restores %s are still restoring from this backup. Deleting it removes the data they read, so they may fail.", strings.Join(names, ", "))
}

// vlOpResumeText is what resuming does, with the run Velero waits for.
func vlOpResumeText(r vel.ResumeOutlook, now time.Time) string {
	if r.NextRun == nil || r.Outcome != vel.ResumeWaits && r.Outcome != vel.ResumeSkips {
		return r.Summary
	}
	return r.Summary + " Next run " + nextRunText(vel.ScheduleReading{NextRun: r.NextRun, NextRunCertain: r.NextRunCertain}, now) + "."
}
