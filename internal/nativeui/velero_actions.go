package nativeui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/skyhook-io/radar/internal/integration"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

// Velero's own operations (web/src/components/velero/VeleroBackupNow.tsx,
// VeleroSchedulePause.tsx, VeleroDeleteBackup.tsx). A Backup object is not the
// backup: deleting it leaves the files in the bucket and Velero's sync
// recreates it, so deleting a backup goes through Velero, as `velero backup
// delete` does.

func vlOpPath(plural, namespace, name, verb string) string {
	return "/velero/" + plural + "/" + url.PathEscape(namespace) + "/" + url.PathEscape(name) + "/" + verb
}

func (c *Client) VeleroActivity(ctx context.Context, namespace, name string) (velerosvc.ScheduleActivityResponse, error) {
	var out velerosvc.ScheduleActivityResponse
	err := c.do(ctx, http.MethodGet, vlOpPath("schedules", namespace, name, "activity"), nil, &out)
	return out, err
}

// VeleroBackupNow creates a Backup from the schedule's template. The name and
// submission make a retry return the same Backup rather than a second one.
func (c *Client) VeleroBackupNow(ctx context.Context, namespace, schedule, resourceVersion, name, submission string) (string, error) {
	var out struct {
		Name string `json:"name"`
	}
	err := c.send(ctx, http.MethodPost, vlOpPath("schedules", namespace, schedule, "backup"), nil,
		map[string]string{"resourceVersion": resourceVersion, "name": name, "submission": submission}, &out)
	return out.Name, err
}

// VeleroSetSchedulePaused pauses or resumes a schedule. skip is
// spec.skipImmediately: nil leaves it to the server's flag, as the CLI does.
func (c *Client) VeleroSetSchedulePaused(ctx context.Context, namespace, name, resourceVersion string, paused bool, skip *bool) (bool, error) {
	var out struct {
		Changed bool `json:"changed"`
	}
	err := c.send(ctx, http.MethodPost, vlOpPath("schedules", namespace, name, cond(paused, "pause", "resume")), nil,
		map[string]any{"resourceVersion": resourceVersion, "skipImmediately": skip}, &out)
	return out.Changed, err
}

// VeleroDeleteBackup asks Velero to delete a backup, bound to the UID the user
// reviewed; it returns the DeleteBackupRequest Velero will process.
func (c *Client) VeleroDeleteBackup(ctx context.Context, namespace, name, uid string) (string, error) {
	var out struct {
		Request string `json:"request"`
	}
	err := c.send(ctx, http.MethodPost, vlOpPath("backups", namespace, name, "delete"), nil, map[string]string{"uid": uid}, &out)
	return out.Request, err
}

// VeleroBackupDeletion is where the deletion of one backup stands.
func (c *Client) VeleroBackupDeletion(ctx context.Context, namespace, name, uid string) (vlOpDeletion, error) {
	var out vlOpDeletion
	err := c.do(ctx, http.MethodGet, vlOpPath("backups", namespace, name, "deletion"), url.Values{"uid": {uid}}, &out)
	return out, err
}

func (c *Client) veleroRestoresOf(ctx context.Context, namespace, backup string) (velerosvc.RunsResponse, error) {
	var out velerosvc.RunsResponse
	err := c.do(ctx, http.MethodGet, "/velero/runs/restores", url.Values{"namespace": {namespace}, "backup": {backup}}, &out)
	return out, err
}

const (
	vlOpPoll = 30 * time.Second
	// vlOpFollow is how often an unsettled deletion is read.
	vlOpFollow = 2 * time.Second
)

// vlOps is the write side of the Velero views.
type vlOps struct {
	dl    *vlOpDialog
	obj   *vlOpObject
	toast *feedback.ToastProps
	// told are the deletion requests sent from this window, true once their
	// outcome was announced: a refusal found on opening a page is not news.
	told map[string]bool
}

// vlOpObject is what the operations of the open object are decided by.
type vlOpObject struct {
	d       *detailState
	context string
	version string
	due     map[string]time.Time

	activity loaded[velerosvc.ScheduleActivityResponse]
	asked    time.Time // when activity was last asked for

	deletion loaded[vlOpDeletion]
	again    bool   // read deletion though it has settled
	request  string // the request just sent
	ended    bool
}

func (s *vlOps) of(d *detailState, context string) *vlOpObject {
	if o := s.obj; o != nil && o.d == d && o.context == context {
		return o
	}
	s.obj = &vlOpObject{d: d, context: context, due: map[string]time.Time{}}
	return s.obj
}

func isVeleroSchedule(item KindItem) bool {
	return item.Group == veleroGroup && item.Kind == "Schedule"
}

func isVeleroBackup(item KindItem) bool { return item.Group == veleroGroup && item.Kind == "Backup" }

// pollVeleroOps reads what the open object's operations depend on, while they
// are drawn.
func (a *App) pollVeleroOps(c *ui.Context, d *detailState) *vlOpObject {
	o := a.veleroOps.of(d, a.context)
	if a.switching() {
		return o
	}
	if v := str(d.read.Resource, "metadata", "resourceVersion"); v != o.version {
		if o.version != "" {
			o.due = map[string]time.Time{}
			o.again = true
		}
		o.version = v
	}
	a.pollVelero(c)
	if isVeleroSchedule(d.item) {
		a.readVeleroActivity(o)
		return o
	}
	uid := str(d.read.Resource, "metadata", "uid")
	if uid == "" || !o.again && !o.follows() {
		return o
	}
	c.After(vlOpFollow)
	ns, name := d.namespace, d.name
	pollRead(a, o.due, "deletion", &o.deletion, vlOpFollow, func(ctx context.Context) (vlOpDeletion, error) {
		return a.client.VeleroBackupDeletion(ctx, ns, name, uid)
	}, func() { a.veleroDeletionRead(o, ns, name) })
	if o.deletion.loading {
		o.again = false
	}
	return o
}

func (a *App) readVeleroActivity(o *vlOpObject) {
	ns, name, idle := o.d.namespace, o.d.name, !o.activity.loading
	pollRead(a, o.due, "activity", &o.activity, vlOpPoll, func(ctx context.Context) (velerosvc.ScheduleActivityResponse, error) {
		return a.client.VeleroActivity(ctx, ns, name)
	}, nil)
	if idle && o.activity.loading {
		o.asked = time.Now()
	}
}

// veleroChanged reads again what an operation may have changed.
func (a *App) veleroChanged() {
	if o := a.veleroOps.obj; o != nil {
		o.due, o.again = map[string]time.Time{}, true
	}
	if a.velero.loaded || a.velero.err != nil {
		a.loadVelero()
	}
	if a.page == "" {
		a.reloadList()
	}
	if d := a.detail; d != nil && d.item.Group == veleroGroup {
		a.loadDetail()
	}
}

// veleroServer is the server of the installation in namespace, when it was read.
func (a *App) veleroServer(namespace string) (vel.ServerConfig, bool) {
	if v := a.velero; v.loaded {
		for _, in := range v.data.Installations {
			if in.Namespace == namespace {
				return in.Server, true
			}
		}
	}
	return vel.ServerConfig{}, false
}

func newSubmission() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- A schedule's operations

// vlOpDefaultRetention is how long a run that declares no retention is kept.
const vlOpDefaultRetention = "The Velero server’s default (30 days unless it was changed)"

func vlOpRetention(ttl string) string {
	if vel.DeclaredTTL(ttl) == "" {
		return vlOpDefaultRetention
	}
	return retentionText(ttl)
}

// vlOpBackupBlocked is why Back up now could not back anything up, "" when it
// could. A stopped server would only queue it.
func vlOpBackupBlocked(schedule map[string]any, act *velerosvc.ScheduleActivityResponse, backupsDisabled bool) string {
	r := vel.ScheduleReading{}
	if act != nil {
		r = act.Reading
	}
	switch {
	// Velero writes the schedule's name into a label on every backup it makes.
	case len(str(schedule, "metadata", "name")) > 63:
		return "This schedule’s name is longer than 63 characters, so Velero cannot label a backup from it and the backup would fail."
	case r.State == vel.StateCannotRun && r.Reason != vel.ReasonLocationReadOnly:
		return scheduleReasonText(r, false)
	case backupsDisabled:
		return "Velero runs with its backup controller disabled (--restore-only or --disable-controllers), so it would not run this backup."
	case act != nil && act.ServerStopped, r.Reason == vel.ReasonServerDown:
		return "The Velero server isn’t running, so nothing would be backed up now. Start it first."
	case str(schedule, "metadata", "resourceVersion") == "":
		return "The schedule hasn’t loaded yet."
	}
	return ""
}

func vlOpStrings(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// vlOpExclusions are the kinds Velero itself excludes in every backup's spec;
// they say nothing of what the user chose.
var vlOpExclusions = map[string][]string{
	"excludedResources":                {"volumesnapshots.snapshot.storage.k8s.io", "volumesnapshotcontents.snapshot.storage.k8s.io"},
	"excludedClusterScopedResources":   {"volumesnapshotcontents.snapshot.storage.k8s.io"},
	"excludedNamespaceScopedResources": {"volumesnapshots.snapshot.storage.k8s.io"},
}

// vlOpSelects is what a backup template selects, and whether resource or label
// filters narrow it.
func vlOpSelects(template map[string]any) (text string, narrowed bool) {
	included, excluded := vlOpStrings(template["includedNamespaces"]), vlOpStrings(template["excludedNamespaces"])
	text = "All namespaces"
	if len(included) > 0 && !slices.Contains(included, "*") {
		text = strings.Join(included, ", ")
	}
	if len(excluded) > 0 {
		text += ", except " + strings.Join(excluded, ", ")
	}
	for _, scope := range []string{"", "ClusterScoped", "NamespaceScoped"} {
		for _, v := range vlOpStrings(template["included"+scope+"Resources"]) {
			narrowed = narrowed || v != "*"
		}
		field := "excluded" + scope + "Resources"
		for _, v := range vlOpStrings(template[field]) {
			narrowed = narrowed || !slices.Contains(vlOpExclusions[field], v)
		}
	}
	terms := func(v any) bool {
		sel, _ := v.(map[string]any)
		labels, _ := sel["matchLabels"].(map[string]any)
		exprs, _ := sel["matchExpressions"].([]any)
		return len(labels) > 0 || len(exprs) > 0
	}
	anyOf := false
	if or, _ := template["orLabelSelectors"].([]any); len(or) > 0 {
		anyOf = true
		for _, s := range or {
			anyOf = anyOf && terms(s)
		}
	}
	return text, narrowed || terms(template["labelSelector"]) || anyOf
}

// vlOpCovers is whether every object of a kind was read in namespace.
func vlOpCovers(cov integration.KindCoverage, namespace string) bool {
	return cov.State == integration.KindCoverageFull || cov.State == integration.KindCoveragePartial && slices.Contains(cov.AllowedNamespaces, namespace)
}
