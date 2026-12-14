package nativeui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
)

// Velero's own operations. A Backup object is not the backup: deleting it
// leaves the files in the bucket and Velero's sync recreates it, so deleting
// a backup goes through Velero, as `velero backup delete` does.
const (
	actVeleroBackup = "velero-backup"
	actVeleroPause  = "velero-pause"
	actVeleroResume = "velero-resume"
	actVeleroDelete = "velero-delete-backup"
)

func (c *Client) VeleroActivity(ctx context.Context, namespace, name string) (velerosvc.ScheduleActivityResponse, error) {
	var out velerosvc.ScheduleActivityResponse
	err := c.do(ctx, http.MethodGet, "/velero/schedules/"+url.PathEscape(namespace)+"/"+url.PathEscape(name)+"/activity", nil, &out)
	return out, err
}

// VeleroBackupNow creates a Backup from the schedule's template. The name and
// submission make a retry return the same Backup rather than a second one.
func (c *Client) VeleroBackupNow(ctx context.Context, namespace, schedule, resourceVersion, name, submission string) (string, error) {
	var out struct {
		Name string `json:"name"`
	}
	err := c.send(ctx, http.MethodPost, "/velero/schedules/"+url.PathEscape(namespace)+"/"+url.PathEscape(schedule)+"/backup", nil,
		map[string]string{"resourceVersion": resourceVersion, "name": name, "submission": submission}, &out)
	return out.Name, err
}

// VeleroSetSchedulePaused pauses or resumes a schedule. skip is
// spec.skipImmediately: nil leaves it to the server's flag, as the CLI does.
func (c *Client) VeleroSetSchedulePaused(ctx context.Context, namespace, name, resourceVersion string, paused bool, skip *bool) (bool, error) {
	verb := "resume"
	if paused {
		verb = "pause"
	}
	var out struct {
		Changed bool `json:"changed"`
	}
	err := c.send(ctx, http.MethodPost, "/velero/schedules/"+url.PathEscape(namespace)+"/"+url.PathEscape(name)+"/"+verb, nil,
		map[string]any{"resourceVersion": resourceVersion, "skipImmediately": skip}, &out)
	return out.Changed, err
}

// VeleroDeleteBackup asks Velero to delete a backup, bound to the UID the user
// reviewed; it returns the DeleteBackupRequest Velero will process.
func (c *Client) VeleroDeleteBackup(ctx context.Context, namespace, name, uid string) (string, error) {
	var out struct {
		Request string `json:"request"`
	}
	err := c.send(ctx, http.MethodPost, "/velero/backups/"+url.PathEscape(namespace)+"/"+url.PathEscape(name)+"/delete", nil,
		map[string]string{"uid": uid}, &out)
	return out.Request, err
}

// veleroActions are the Velero operations an object's kind offers.
func veleroActions(d *detailState) []actionItem {
	if d.item.Group != veleroGroup {
		return nil
	}
	switch d.item.Kind {
	case "Schedule":
		out := []actionItem{{Verb: actVeleroBackup, Label: "Back up now"}}
		if paused, _ := dig(d.read.Resource, "spec", "paused").(bool); paused {
			return append(out, actionItem{Verb: actVeleroResume, Label: "Resume schedule"})
		}
		return append(out, actionItem{Verb: actVeleroPause, Label: "Pause schedule"})
	case "Backup":
		return []actionItem{{Verb: actVeleroDelete, Label: "Delete backup", Danger: true}}
	}
	return nil
}

// veleroDialog holds what a Velero confirmation reviewed.
type veleroDialog struct {
	backupName string
	submission string
	activity   *velerosvc.ScheduleActivityResponse
	activityOK bool
	activityEr error
	skip       bool
	typed      string
}

func newSubmission() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// startVeleroAction prepares a Velero confirmation: Back up now chooses its
// name and submission once, so a retry of this confirmation is the same
// request; a schedule's activity says whether the server would act.
func (a *App) startVeleroAction(dl *actionDialog) {
	dl.velero = &veleroDialog{}
	switch dl.verb {
	case actVeleroBackup:
		dl.velero.backupName = dl.name + "-" + time.Now().UTC().Format("20060102150405")
		dl.velero.submission = newSubmission()
		fallthrough
	case actVeleroResume, actVeleroPause:
		go func() {
			act, err := a.client.VeleroActivity(context.Background(), dl.namespace, dl.name)
			a.post(func() {
				dl.velero.activityOK, dl.velero.activityEr = err == nil, err
				if err == nil {
					dl.velero.activity = &act
				}
			})
		}()
	}
}

func (a *App) performVelero(ctx context.Context, dl *actionDialog) (string, error) {
	c := a.client
	switch dl.verb {
	case actVeleroBackup:
		name, err := c.VeleroBackupNow(ctx, dl.namespace, dl.name, dl.version, dl.velero.backupName, dl.velero.submission)
		if err != nil {
			return "", err
		}
		return "Created backup " + name, nil
	case actVeleroPause, actVeleroResume:
		paused := dl.verb == actVeleroPause
		var skip *bool
		if !paused && dl.velero.skip {
			t := true
			skip = &t
		}
		changed, err := c.VeleroSetSchedulePaused(ctx, dl.namespace, dl.name, dl.version, paused, skip)
		if err != nil {
			return "", err
		}
		word := map[bool]string{true: "Paused", false: "Resumed"}[paused]
		if !changed {
			return fmt.Sprintf("Schedule %s was already %s", dl.name, strings.ToLower(word)), nil
		}
		return word + " schedule " + dl.name, nil
	case actVeleroDelete:
		req, err := c.VeleroDeleteBackup(ctx, dl.namespace, dl.name, dl.uid)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Asked Velero to delete backup %s (request %s)", dl.name, req), nil
	}
	return "", fmt.Errorf("unknown action %q", dl.verb)
}

func veleroDialogText(dl *actionDialog) (title, confirm string, danger bool) {
	switch dl.verb {
	case actVeleroBackup:
		return "Back up now from " + dl.name + "?", "Back up now", false
	case actVeleroPause:
		return "Pause schedule " + dl.name + "?", "Pause", false
	case actVeleroResume:
		return "Resume schedule " + dl.name + "?", "Resume", false
	case actVeleroDelete:
		return "Delete backup " + dl.name + "?", "Delete backup", true
	}
	return dl.verb, "OK", false
}

// veleroBlocked says why Velero would not act now, when its server says so.
func veleroBlocked(dl *actionDialog) string {
	v := dl.velero
	if dl.verb != actVeleroBackup || v == nil || v.activity == nil {
		return ""
	}
	if v.activity.ServerStopped {
		return "The Velero server is stopped, so the backup would wait until it starts. Start it before backing up."
	}
	if b := v.activity.BackupsDisabled; b != nil && *b {
		return "Velero's backup controller is disabled (--restore-only, or --disable-controllers naming backup or backup-queue), so no backup would run."
	}
	return ""
}

func veleroDialogReady(dl *actionDialog) bool {
	v := dl.velero
	switch dl.verb {
	case actVeleroBackup:
		return v.activityOK && veleroBlocked(dl) == ""
	case actVeleroResume:
		return v.activityOK
	case actVeleroDelete:
		return strings.TrimSpace(v.typed) == dl.name
	}
	return true
}

func (a *App) veleroDialogBody(c *ui.Context, tk *theme.Tokens, dl *actionDialog) {
	v := dl.velero
	say := func(s string) { ui.Text(c, s).TextColor(tk.TextSecondary).Selectable() }
	loading := func() bool {
		if v.activityEr != nil {
			feedback.Alert(c, "Could not read the schedule", feedback.AlertProps{Type: feedback.Error, Description: v.activityEr.Error(), Selectable: true})
			return true
		}
		if !v.activityOK {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				say("Reading the schedule…")
			})
			return true
		}
		return false
	}
	switch dl.verb {
	case actVeleroBackup:
		say("Creates backup " + v.backupName + " from the schedule's template, as velero backup create --from-schedule does. It is one of the schedule's runs: while it is new or in progress, Velero holds the schedule's next run.")
		if loading() {
			return
		}
		r := v.activity.Reading
		facts := [][2]string{
			{"Backs up", namespaceSelection(r.IncludedNamespaces, r.ExcludedNamespaces)},
			{"Stored in", orDefault(r.Location.Name, "the default storage location")},
			{"Kept for", retentionText(r.TTL)},
		}
		ui.Column(c).Gap(4).Children(func() {
			for _, f := range facts {
				ui.Row(c).Gap(12).Children(func() {
					ui.Text(c, f[0]).Width(90).TextColor(tk.TextSecondary)
					ui.Text(c, f[1]).Grow(1).MinWidth(0).Selectable()
				})
			}
		})
		if r.Location.ReadOnly {
			feedback.Alert(c, "Its storage location "+r.Location.Name+" is read-only, so Velero will reject this backup.", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
		if why := veleroBlocked(dl); why != "" {
			feedback.Alert(c, why, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
	case actVeleroPause:
		say("Velero submits no runs of this schedule until it is resumed. A run already started continues, and Back up now still works.")
	case actVeleroResume:
		if loading() {
			return
		}
		res := v.activity.Resume
		if res == nil {
			say("Velero runs the schedule again from its next scheduled time.")
			return
		}
		summary := res.Default.Summary
		if res.Skipping != nil {
			choice.Checkbox(c.Key("skip"), &v.skip, "Skip the run that's due now", choice.CheckboxProps{})
			if v.skip {
				summary = res.Skipping.Summary
			}
		}
		say(summary)
	case actVeleroDelete:
		say("Velero deletes the backup's files in its storage location, its volume snapshots and uploaded volume data, the Restores made from it, then the Backup object. It refuses while the backup runs, or when its storage location is read-only or unavailable.")
		ui.Text(c, "Type the backup's name to confirm").FontSize(tk.FontSizeSM)
		field.Input(c.Key("typed"), &v.typed, field.InputProps{Placeholder: dl.name}).Label("Backup name")
	}
}

// namespaceSelection says what a template's namespace lists select: an empty
// or "*" include list is every namespace.
func namespaceSelection(included, excluded []string) string {
	text := "Every namespace"
	if len(included) > 0 && !(len(included) == 1 && included[0] == "*") {
		text = strings.Join(included, ", ")
	}
	if len(excluded) > 0 {
		text += ", except " + strings.Join(excluded, ", ")
	}
	return text
}
