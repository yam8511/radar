package nativeui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// The confirmation every CloudNativePG operation goes through. It states the
// effect and the literal API writes, sends back the facts it showed, and never
// sends a write twice: after an answer that leaves open whether the write took
// effect, the object stays locked until the user says they looked.

type pgOpWrite struct{ summary, detail string }

// pgOpSpec is what the dialog shows and sends, rebuilt from the dialog's facts
// on every frame.
type pgOpSpec struct {
	title, confirm, effect string
	body                   func(c *ui.Context, p *palette)
	notes, warnings        []string
	writes                 []pgOpWrite
	scope                  pgOpScope
	typed                  string
	danger                 bool
	params                 any
	// invalid is why the operation cannot run; incomplete is what the form
	// still needs.
	invalid, incomplete string
	success             func(cnpgsvc.CNPGActionResult) string
	track               func(cnpgsvc.CNPGActionResult) *pgOp
	// proceed replaces the write for a dialog that leads elsewhere.
	proceed func()
}

type pgOpDialog struct {
	t      cnpgTarget
	verb   string
	params map[string]string
	// cluster is the context the dialog opened on.
	context string

	caps     *cnpgsvc.CNPGClusterCapabilitiesResponse
	schedule *cnpgsvc.CNPGScheduleCapabilitiesResponse
	pooler   *cnpgsvc.CNPGPoolerCapabilitiesResponse
	plan     *cnpgsvc.CNPGDestroyPlan
	storage  *cnpgsvc.CNPGClusterStorageResponse
	object   map[string]any
	reading  bool
	readErr  error
	readGen  int

	runtime   loaded[cnpgsvc.CNPGClusterRuntimeResponse]
	ha        loaded[cnpgsvc.CNPGClusterHAResponse]
	workspace cnpgSource
	due       map[string]time.Time

	guard      pgOpGuard
	typed      string
	showWrites bool
	showPlan   bool
	err        error

	// The form. touched: the user chose the standby, so the default no longer
	// follows what the runtime read finds.
	method     string
	backupFrom string
	backupName string
	pick       string
	touched    bool
	sel        string
	reuse      bool
	keep       string
	size       string
	// draft is the schedule, form what edits it while it is a simple one, and
	// checked the draft the server was last asked about.
	draft     string
	drafted   string
	draftedAt time.Time
	checked   string
	form      pgRecSimple
	badTime   bool
	preview   loaded[cnpgsvc.CNPGSchedulePreview]
}

// pgOpOutcome outlives the dialog: closing it must not unlock a second write.
type pgOpOutcome struct {
	pending bool
	err     error
}

func (s *cnpgOpsState) key(t cnpgTarget, context string) string {
	return context + "\x00" + t.Kind + "\x00" + t.Namespace + "\x00" + t.Name
}

func (s *cnpgOpsState) outcome(dl *pgOpDialog) pgOpOutcome {
	if o := s.outcomes[s.key(dl.t, dl.context)]; o != nil {
		return *o
	}
	return pgOpOutcome{}
}

func pgOpPlural(kind string) string {
	switch kind {
	case "ScheduledBackup":
		return "scheduledbackups"
	case "Pooler":
		return "poolers"
	}
	return "clusters"
}

// pgOpCode classifies a failed write as the web UI does: without a code that
// says nothing was written, a lost or failed answer may hide a write that
// happened.
func pgOpCode(err error) string {
	var ae *APIError
	if !errors.As(err, &ae) {
		return "outcome_unknown"
	}
	switch {
	case ae.Code == "cluster_unavailable":
		return "unavailable"
	case ae.Code != "":
		return ae.Code
	}
	switch ae.Status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return "outcome_unknown"
	}
	return ""
}

func pgOpLocks(err error) bool {
	if err == nil {
		return false
	}
	code := pgOpCode(err)
	return code == "outcome_unknown" || code == "partial"
}

// pgOpReason is why an operation is not offered, "" when it is.
func pgOpReason(c integration.ActionCapability) string {
	switch {
	case c.Allowed:
		return ""
	case c.Reason != "":
		return c.Reason
	case c.Permission == "denied":
		return "Your account may not do this (" + orDefault(grantText(c.Grant), "permission denied") + ")"
	}
	return "Not available"
}

// ---- Opening and reading

func (a *App) openPGOp(t cnpgTarget, verb string, params map[string]string) *pgOpDialog {
	dl := &pgOpDialog{t: t, verb: verb, params: params, context: a.context, due: map[string]time.Time{}, pick: params["instance"], keep: "delete"}
	dl.sel = params["instance"]
	if verb == "unfence" && dl.sel == "" {
		dl.sel = "*"
	}
	dl.backupFrom = params["target"]
	dl.backupName = pgOpBackupName(t.Name, time.Now())
	a.cnpgOps.dl = dl
	a.readPGOp(dl, true)
	return dl
}

// readPGOp reads the facts a confirmation binds. They are read when the dialog
// opens and after a refusal, never under the user's hands.
func (a *App) readPGOp(dl *pgOpDialog, first bool) {
	dl.readGen++
	gen := dl.readGen
	dl.reading = true
	t, verb := dl.t, dl.verb
	go func() {
		ctx := context.Background()
		next := pgOpDialog{}
		var err error
		switch {
		case t.Kind == "ScheduledBackup":
			var v cnpgsvc.CNPGScheduleCapabilitiesResponse
			v, err = a.client.CNPGScheduleCapabilities(ctx, t.Namespace, t.Name)
			next.schedule = &v
		case t.Kind == "Pooler":
			var v cnpgsvc.CNPGPoolerCapabilitiesResponse
			v, err = a.client.CNPGPoolerCapabilities(ctx, t.Namespace, t.Name)
			next.pooler = &v
		case verb == "destroyInstance":
			var v cnpgsvc.CNPGDestroyPlan
			v, err = a.client.CNPGDestroyPlan(ctx, t.Namespace, t.Name, dl.params["instance"])
			next.plan = &v
			if err == nil {
				// Only to know whether the fence can be offered.
				if caps, cerr := a.client.CNPGClusterCapabilities(ctx, t.Namespace, t.Name); cerr == nil {
					next.caps = &caps
				} else {
					log.Printf("[nativeui] Failed to read the capabilities of Cluster %s/%s: %v", t.Namespace, t.Name, cerr)
				}
			}
		default:
			var v cnpgsvc.CNPGClusterCapabilitiesResponse
			v, err = a.client.CNPGClusterCapabilities(ctx, t.Namespace, t.Name)
			next.caps = &v
			if err == nil && verb == "resize" {
				var st cnpgsvc.CNPGClusterStorageResponse
				st, err = a.client.CNPGClusterStorage(ctx, t.Namespace, t.Name)
				next.storage = &st
				if err == nil {
					var r ResourceRead
					r, err = a.client.GetResource(ctx, "clusters", cnpgGroup, t.Namespace, t.Name)
					next.object = r.Resource
				}
			}
		}
		a.post(func() {
			if gen != dl.readGen {
				return
			}
			dl.reading, dl.readErr = false, err
			if err != nil {
				return
			}
			dl.caps, dl.schedule, dl.pooler, dl.plan, dl.storage, dl.object = next.caps, next.schedule, next.pooler, next.plan, next.storage, next.object
			if first {
				dl.seed()
			}
		})
	}()
}

func (dl *pgOpDialog) loaded() bool {
	return dl.caps != nil || dl.schedule != nil || dl.pooler != nil || dl.plan != nil
}

// seed fills the form from the facts just read.
func (dl *pgOpDialog) seed() {
	switch {
	case dl.schedule != nil:
		dl.draft = dl.schedule.Facts.Schedule
	case dl.caps != nil:
		dl.reuse = dl.caps.Facts.Maintenance.ReusePVC
		if ms := usableMethods(dl.caps); len(ms) > 0 {
			dl.method = pgOpMethodKey(ms[firstUsableMethod(dl.caps)])
		}
		if t := dl.resizeTarget(); t != nil {
			dl.size = t.Declared
		}
	}
}

// poll keeps what the dialog shows beside its facts current: how far each
// standby is behind, and what a drain would meet.
func (a *App) pollPGOp(c *ui.Context, dl *pgOpDialog) {
	if dl.t.Kind != "Cluster" || a.switching() {
		return
	}
	ns, name := dl.t.Namespace, dl.t.Name
	if dl.verb == "switchover" {
		c.After(homeStep)
		pollRead(a, dl.due, "runtime", &dl.runtime, 5*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterRuntimeResponse, error) {
			return a.client.CNPGClusterRuntime(ctx, ns, name)
		}, nil)
	}
	if slices.Contains([]string{"switchover", "setMaintenance", "unsetMaintenance"}, dl.verb) {
		pollRead(a, dl.due, "ha", &dl.ha, time.Hour, func(ctx context.Context) (cnpgsvc.CNPGClusterHAResponse, error) {
			return a.client.CNPGClusterHA(ctx, ns, name)
		}, nil)
	}
	if dl.verb == "restart" && dl.due["workspace"].IsZero() {
		dl.due["workspace"] = time.Now()
		a.readCNPGWorkspace(&dl.workspace, []string{ns}, func() {})
	}
}

// reviewed is the context, object and facts a write binds.
func (dl *pgOpDialog) reviewed() (context, uid string, facts any) {
	switch {
	case dl.plan != nil:
		return dl.plan.Context, dl.plan.UID, dl.plan.Facts
	case dl.schedule != nil:
		return dl.schedule.Context, dl.schedule.UID, dl.schedule.Facts
	case dl.pooler != nil:
		f := dl.pooler.Facts
		return dl.pooler.Context, dl.pooler.UID, map[string]any{"paused": f.Paused, "generation": f.Generation}
	case dl.caps != nil:
		if dl.verb == "cancelBackend" || dl.verb == "terminateBackend" {
			return dl.caps.Context, dl.caps.UID, map[string]any{}
		}
		return dl.caps.Context, dl.caps.UID, dl.caps.Facts
	}
	return "", "", nil
}

func (dl *pgOpDialog) ready(s pgOpSpec, o pgOpOutcome) bool {
	return dl.loaded() && !dl.reading && !o.pending && o.err == nil && s.invalid == "" && s.incomplete == "" &&
		(s.typed == "" || strings.TrimSpace(dl.typed) == s.typed) && dl.guard.satisfied(s.scope)
}

// ---- Sending

func (a *App) submitPGOp(dl *pgOpDialog) {
	s := a.pgOpSpec(dl)
	if !dl.ready(s, a.cnpgOps.outcome(dl)) {
		return
	}
	if s.proceed != nil {
		s.proceed()
		return
	}
	st := &a.cnpgOps
	key := st.key(dl.t, dl.context)
	if st.outcomes == nil {
		st.outcomes = map[string]*pgOpOutcome{}
	}
	o := &pgOpOutcome{pending: true}
	st.outcomes[key] = o
	dl.err = nil
	reviewed, uid, facts := dl.reviewed()
	t := dl.t
	go func() {
		res, err := a.client.CNPGAction(context.Background(), pgOpPlural(t.Kind), t.Namespace, t.Name, dl.verb, reviewed, uid, facts, s.params)
		a.post(func() {
			o.pending = false
			if err == nil {
				delete(st.outcomes, key)
				a.donePGOp(dl, s, res)
				return
			}
			log.Printf("[nativeui] CloudNativePG %s on %s %s/%s failed: %v", dl.verb, t.Kind, t.Namespace, t.Name, err)
			if IsContextChanged(err) {
				a.refreshCluster()
			}
			a.refreshCNPG()
			if pgOpLocks(err) {
				o.err = err
				return
			}
			delete(st.outcomes, key)
			// What would be confirmed next is read again, and the name typed for
			// the facts that were refused no longer stands for them.
			dl.err, dl.typed = err, ""
			a.readPGOp(dl, false)
		})
	}()
}

func (a *App) donePGOp(dl *pgOpDialog, s pgOpSpec, res cnpgsvc.CNPGActionResult) {
	if s.track != nil {
		if op := s.track(res); op != nil {
			reviewed, uid, _ := dl.reviewed()
			op.context, op.namespace = reviewed, dl.t.Namespace
			if dl.t.Kind == "Cluster" {
				op.clusterUID, op.cluster = uid, dl.t.Name
			}
			a.trackPGOp(op)
		}
	}
	msg := orDefault(res.Message, "Requested.")
	if s.success != nil {
		msg = s.success(res)
	}
	a.notice = msg
	if a.cnpgOps.dl == dl {
		a.cnpgOps.dl = nil
	}
	a.refreshCNPG()
	if a.page == "" {
		a.reloadList()
	}
	if d := a.detail; d != nil && d.item.Group == cnpgGroup && d.namespace == dl.t.Namespace {
		a.loadDetail()
	}
}

// reviewAgain lifts the lock an uncertain answer left, on the user's word that
// they looked at what the cluster has now.
func (a *App) reviewAgain(dl *pgOpDialog) {
	delete(a.cnpgOps.outcomes, a.cnpgOps.key(dl.t, dl.context))
	dl.err, dl.typed = nil, ""
	a.refreshCNPG()
	a.readPGOp(dl, false)
}

// ---- The dialog

func (a *App) pgOpView(c *ui.Context) {
	dl := a.cnpgOps.dl
	if dl == nil {
		return
	}
	// What was reviewed belongs to the cluster it was read from.
	if dl.context != a.context || a.switching() {
		a.cnpgOps.dl = nil
		return
	}
	a.pollPGOp(c, dl)
	p := a.pal()
	s := pgOpSpec{title: pgOpTitle(dl), confirm: "Confirm"}
	if dl.loaded() {
		s = a.pgOpSpec(dl)
		a.readGuard(&dl.guard, dl.t, s.scope)
	}
	o := a.cnpgOps.outcome(dl)
	reviewed, _, _ := dl.reviewed()
	sub := dl.t.Kind + " " + dl.t.Namespace + "/" + dl.t.Name
	if reviewed != "" {
		sub += " · context " + reviewed
	}
	open := overlayDialog(c.Key("cnpg-op"), p, s.title, 600, func(_ ui.Element, close func()) {
		dialogHead(c, p, s.title, sub, func() {
			if !o.pending {
				close()
			}
		})
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(14).MinWidth(0).Children(func() { a.pgOpBody(c, p, dl, s, o, close) })
		})
		dialogFoot(c, p, func() {
			ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				if o.pending || dl.reading && dl.loaded() {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if s.incomplete != "" && s.invalid == "" {
					setHint(c, p, s.incomplete)
				}
			})
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, o.pending) {
				close()
			}
			if a.settingsButton(c.Key("confirm"), s.confirm, cond(s.danger, setDanger, setBrand), !dl.ready(s, o)) {
				a.submitPGOp(dl)
			}
		})
	})
	if !open && !a.cnpgOps.outcome(dl).pending && a.cnpgOps.dl == dl {
		a.cnpgOps.dl = nil
	}
}

func (a *App) pgOpBody(c *ui.Context, p *palette, dl *pgOpDialog, s pgOpSpec, o pgOpOutcome, close func()) {
	if !dl.loaded() {
		if dl.readErr != nil {
			overviewAlert(c, p, &Alert{Tone: ToneUnhealthy, Title: "Could not read what this action would do", Text: dl.readErr.Error()})
			if setLink(c, p, "retry", "Try again", dl.reading) {
				a.readPGOp(dl, true)
			}
			return
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			small(c, "Reading the current state…", p.Text2)
		})
		return
	}
	if s.effect != "" {
		ui.Text(c, s.effect).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
	}
	if dl.readErr != nil {
		overviewAlert(c, p, &Alert{Tone: ToneDegraded, Title: "The current state could not be read again", Text: dl.readErr.Error()})
	}
	if s.invalid != "" {
		overviewAlert(c, p, &Alert{Title: "This action is not available", Text: s.invalid})
	}
	if s.body != nil {
		ui.Column(c.Key("form")).Gap(10).MinWidth(0).Children(func() { s.body(c, p) })
	}
	pgOpLines(c, p, "warning", s.warnings, true)
	pgOpLines(c, p, "note", s.notes, false)
	ui.Column(c.Key("guard")).MinWidth(0).Children(func() { a.guardView(c, p, &dl.guard, s.scope, o.pending, close) })
	if len(s.writes) > 0 {
		ui.Column(c.Key("writes")).Gap(8).MinWidth(0).Children(func() {
			label := "The API write"
			if len(s.writes) > 1 {
				label = fmt.Sprintf("The API writes, in order (%d)", len(s.writes))
			}
			setFold(c, p, "writes", label, &dl.showWrites, func() {
				for i, w := range s.writes {
					ui.Column(c.Key(i)).Gap(4).MinWidth(0).PaddingLeft(18).Children(func() {
						setSmall(c, p, cond(len(s.writes) > 1, fmt.Sprintf("%d. ", i+1), "")+w.summary)
						if w.detail != "" {
							previewBlock(c, p, w.detail)
						}
					})
				}
			})
		})
	}
	if s.typed != "" {
		ui.Column(c.Key("confirm-name")).Gap(4).MinWidth(0).Children(func() {
			setSmall(c, p, "Type "+s.typed+" to confirm")
			field.Input(c.Key("typed"), &dl.typed, field.InputProps{Placeholder: s.typed}).Label("Type " + s.typed + " to confirm").FillWidth().Font(fontMono).Disabled(o.pending)
		})
	}
	a.pgOpResult(c, p, dl, o)
}

// pgOpResult says how the last attempt ended.
func (a *App) pgOpResult(c *ui.Context, p *palette, dl *pgOpDialog, o pgOpOutcome) {
	if o.err == nil {
		if dl.err != nil {
			title := "The action could not be completed"
			if code := pgOpCode(dl.err); code == "changed" || code == "context_changed" {
				title = "Nothing was changed"
			}
			overviewAlert(c, p, &Alert{Tone: ToneUnhealthy, Title: title, Text: dl.err.Error()})
		}
		return
	}
	al := &Alert{Tone: ToneDegraded, Title: "An earlier write to this " + dl.t.Kind + " may have taken effect"}
	if pgOpCode(o.err) == "partial" {
		al.Title = "Earlier writes to this " + dl.t.Kind + " partially completed"
		var ae *APIError
		if errors.As(o.err, &ae) && len(ae.Completed) > 0 {
			al.Items = ae.Completed
		}
	}
	al.Text = sentence(o.err.Error()) + " Writes to this " + dl.t.Kind + " are disabled until you have inspected its current state in Kubernetes."
	ui.Column(c.Key("outcome")).Gap(8).MinWidth(0).Children(func() {
		overviewAlert(c, p, al)
		if len(al.Items) > 0 {
			setHint(c, p, "The list is what that earlier attempt completed.")
		}
		ui.Row(c).Children(func() {
			if a.settingsButton(c.Key("again"), "I checked the current state: review again", setSecondary, false) {
				a.reviewAgain(dl)
			}
		})
	})
}

func pgOpLines(c *ui.Context, p *palette, key string, lines []string, warn bool) {
	if len(lines) == 0 {
		return
	}
	ui.Column(c.Key(key + "s")).Gap(6).MinWidth(0).Children(func() {
		for i, l := range lines {
			ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
				icon, ink := lucide.Info(), p.Text3
				if warn {
					icon, ink = lucide.TriangleAlert(), p.Warning
				}
				ui.Icon(c, icon).FontSize(14).TextColor(ink).Shrink(0).MarginTop(2)
				ui.Text(c, l).FontSize(cond[float32](warn, 13, 12)).TextColor(cond(warn, p.Text, p.Text2)).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
			})
		}
	})
}
