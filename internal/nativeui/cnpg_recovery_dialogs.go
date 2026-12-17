package nativeui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// What the backup and recovery dialogs share: their reads, and the reviewed
// confirmation the writes go through.

// cnpgRestoreState is the backup and recovery dialogs that are open. A dialog
// opened from the setup guide hides it until it closes.
type cnpgRestoreState struct {
	restore  *pgRecRestore
	guide    *pgRecGuide
	attach   *pgRecAttach
	plan     *pgRecPlan
	repair   *pgRecRepair
	record   *pgRecRecord
	evidence *pgRecShown

	runs  pgRecRunsState
	folds pgRecFolds
}

// cnpgRestoreDialogs draws them.
func (a *App) cnpgRestoreDialogs(c *ui.Context) {
	s := &a.cnpgRestore
	a.pgRecAttachView(c)
	a.pgRecPlanView(c)
	a.pgRecRepairView(c)
	if s.attach == nil && s.plan == nil && s.repair == nil && a.cnpgOps.dl == nil {
		a.pgRecGuideView(c)
	}
	a.pgRecRecordView(c)
	a.pgRecEvidenceView(c)
	a.pgRecRestoreView(c)
}

// pgRecForeign says a dialog's facts were read from another cluster.
func (a *App) pgRecForeign(context string) bool { return context != a.context || a.switching() }

func (c *Client) CNPGRecovery(ctx context.Context, namespace, name string) (cnpgsvc.CNPGRecoveryResponse, error) {
	var out cnpgsvc.CNPGRecoveryResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/recovery", nil, &out)
	return out, err
}

func (c *Client) CNPGRestoreChecks(ctx context.Context, namespace, name string) (cnpgsvc.CNPGRestoreChecksResponse, error) {
	var out cnpgsvc.CNPGRestoreChecksResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/restore-checks", nil, &out)
	return out, err
}

func (c *Client) CNPGRestoreCapability(ctx context.Context, namespace string) (integration.ActionCapability, error) {
	var out integration.ActionCapability
	err := c.do(ctx, http.MethodGet, "/cnpg/restore/capability", url.Values{"namespace": {namespace}}, &out)
	return out, err
}

func (c *Client) CNPGSchedulePreview(ctx context.Context, namespace, cluster, schedule string) (cnpgsvc.CNPGSchedulePreview, error) {
	var out cnpgsvc.CNPGSchedulePreview
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, cluster)+"/schedule-preview", url.Values{"schedule": {schedule}}, &out)
	return out, err
}

func (c *Client) CNPGMethodPreview(ctx context.Context, namespace, name string) (cnpgsvc.ScheduleMethodPreview, error) {
	var out cnpgsvc.ScheduleMethodPreview
	err := c.do(ctx, http.MethodGet, cnpgPath("scheduledbackups", namespace, name)+"/method-preview", nil, &out)
	return out, err
}

func (c *Client) CNPGArchivingPreview(ctx context.Context, namespace, name, reviewedContext, store, server string) (cnpgsvc.ArchivingPreview, error) {
	var out cnpgsvc.ArchivingPreview
	err := c.send(ctx, http.MethodPost, cnpgPath("clusters", namespace, name)+"/protection/preview", nil,
		map[string]any{"reviewedContext": reviewedContext, "objectStore": store, "serverName": server}, &out)
	return out, err
}

func (c *Client) CNPGRestoreNote(ctx context.Context, namespace, name string, body any) (cnpgsvc.CNPGRestoreValidation, error) {
	var out cnpgsvc.CNPGRestoreValidation
	err := c.send(ctx, http.MethodPost, cnpgPath("clusters", namespace, name)+"/restore-validation", nil, body, &out)
	return out, err
}

func (c *Client) pgRecOperator(ctx context.Context) (cnpgsvc.CNPGOperatorResponse, error) {
	var out cnpgsvc.CNPGOperatorResponse
	err := c.do(ctx, http.MethodGet, "/cnpg/operator", nil, &out)
	return out, err
}

// ---- Reviewed writes

// pgRecWrite sends one reviewed write. Its lock is kept with the other
// operations' locks and outlives the dialog: an answer that leaves open
// whether the write took effect must not be followed by a second one.
func (a *App) pgRecWrite(key string, write func(context.Context) error, done func(), refused func(error)) {
	st := &a.cnpgOps
	if st.outcomes[key] != nil {
		return
	}
	if st.outcomes == nil {
		st.outcomes = map[string]*pgOpOutcome{}
	}
	o := &pgOpOutcome{pending: true}
	st.outcomes[key] = o
	go func() {
		err := write(context.Background())
		a.post(func() {
			o.pending = false
			a.refreshCNPG()
			if err == nil {
				delete(st.outcomes, key)
				done()
				return
			}
			log.Printf("[nativeui] CloudNativePG backup write failed: %v", err)
			if IsContextChanged(err) {
				a.refreshCluster()
			}
			if pgOpLocks(err) {
				o.err = err
				return
			}
			delete(st.outcomes, key)
			refused(err)
		})
	}()
}

// pgRecForm is one backup or recovery dialog.
type pgRecForm struct {
	key            string
	width          float32
	title, effect  string
	target         cnpgTarget
	context        string
	confirm        string
	body           func()
	warnings       []string
	notes          []string
	disabled       string // why it cannot be confirmed
	incomplete     string // what the form still needs
	busy           bool
	err            error
	errTitle       string
	writes         []pgOpWrite
	guard          *pgOpGuard
	scope          pgOpScope
	lock           string // the write's key among the outcomes, "" for a form that writes nothing
	lockedTitle    string
	review         func() // reads the facts again after a lock was lifted
	backLabel      string
	back           func()
	submit, closed func()
	open           *bool // the fold of the API writes
}

func (a *App) pgRecDialog(c *ui.Context, p *palette, f pgRecForm) {
	var o pgOpOutcome
	if x := a.cnpgOps.outcomes[f.lock]; f.lock != "" && x != nil {
		o = *x
	}
	busy := f.busy || o.pending
	ready := !busy && o.err == nil && f.disabled == "" && f.incomplete == "" && (f.guard == nil || f.guard.satisfied(f.scope))
	sub := f.target.Kind + " " + f.target.Namespace + "/" + f.target.Name
	if f.context != "" {
		sub += " · context " + f.context
	}
	open := overlayDialog(c.Key(f.key), p, f.title, max(f.width, 620), func(_ ui.Element, close func()) {
		dialogHead(c, p, f.title, sub, func() {
			if !o.pending {
				close()
			}
		})
		ui.Scroll(c.Key("body")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(14).MinWidth(0).Children(func() {
				if f.effect != "" {
					ui.Text(c.Key("effect"), f.effect).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
				}
				if f.disabled != "" {
					ui.Box(c.Key("disabled")).MinWidth(0).Children(func() {
						overviewAlert(c, p, &Alert{Title: "This action is not available", Text: f.disabled})
					})
				}
				ui.Column(c.Key("form")).Gap(12).MinWidth(0).Children(f.body)
				pgOpLines(c, p, "warning", f.warnings, true)
				pgOpLines(c, p, "note", f.notes, false)
				if f.guard != nil {
					ui.Column(c.Key("guard")).MinWidth(0).Children(func() { a.guardView(c, p, f.guard, f.scope, busy, close) })
				}
				if len(f.writes) > 0 && f.open != nil {
					ui.Column(c.Key("writes")).Gap(8).MinWidth(0).Children(func() {
						setFold(c, p, "fold", "The API write", f.open, func() {
							for i, w := range f.writes {
								ui.Column(c.Key(i)).Gap(4).MinWidth(0).PaddingLeft(18).Children(func() {
									setSmall(c, p, w.summary)
									previewBlock(c, p, w.detail)
								})
							}
						})
					})
				}
				a.pgRecResult(c.Key("result"), p, f, o)
			})
		})
		dialogFoot(c, p, func() {
			if f.back != nil && a.settingsButton(c.Key("back"), f.backLabel, setSecondary, busy) {
				f.back()
			}
			ui.Row(c.Key("state")).Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				if busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if f.incomplete != "" && f.disabled == "" {
					ui.Text(c, f.incomplete).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
				}
			})
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, o.pending) {
				close()
			}
			if a.settingsButton(c.Key("confirm"), f.confirm, setBrand, !ready) {
				f.submit()
			}
		})
	})
	if !open && !o.pending {
		f.closed()
	}
}

// pgRecResult says how the last attempt ended.
func (a *App) pgRecResult(c *ui.Context, p *palette, f pgRecForm, o pgOpOutcome) {
	if o.err == nil && f.err == nil {
		return
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		if o.err == nil {
			title := orDefault(f.errTitle, "The action could not be completed")
			if code := pgOpCode(f.err); code == "changed" || code == "context_changed" {
				title = "Nothing was changed"
			}
			overviewAlert(c, p, &Alert{Tone: ToneUnhealthy, Title: title, Text: f.err.Error()})
			return
		}
		al := &Alert{Tone: ToneDegraded, Title: orDefault(f.lockedTitle, "An earlier write to this "+f.target.Kind+" may have taken effect"),
			Text: sentence(o.err.Error()) + " Writes to this " + f.target.Kind + " are disabled until you have inspected its current state in Kubernetes."}
		var ae *APIError
		if errors.As(o.err, &ae) {
			al.Items = ae.Completed
		}
		overviewAlert(c, p, al)
		ui.Row(c).Children(func() {
			if a.settingsButton(c.Key("again"), "I checked the current state: review again", setSecondary, false) {
				delete(a.cnpgOps.outcomes, f.lock)
				a.refreshCNPG()
				f.review()
			}
		})
	})
}

// ---- Form pieces

func pgRecLabelled(c *ui.Context, p *palette, label string, body func()) {
	ui.Column(c.Key("labelled:" + label)).Gap(4).MinWidth(0).Grow(1).Basis(0).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text2).Wrap()
		body()
	})
}

func pgRecInput(c *ui.Context, p *palette, label string, v *string, placeholder string, disabled bool) bool {
	changed := false
	pgRecLabelled(c, p, label, func() {
		e := field.Input(c.Key("in"), v, field.InputProps{Placeholder: placeholder}).Label(label).FillWidth()
		if disabled {
			e.Disabled(true)
		}
		changed = e.Changed()
	})
	return changed
}

// pgRecTick is a checkbox whose label can be a sentence.
func pgRecTick(c *ui.Context, p *palette, key string, v *bool, label, help string) bool {
	changed := false
	ui.Row(c.Key(key)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		changed = choice.Checkbox(c, v, "", choice.CheckboxProps{}).Label(label).Shrink(0).MarginTop(2).Changed()
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, label).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0)
			if help != "" {
				setHint(c, p, help)
			}
		})
	})
	return changed
}

// pgRecRow is a labelled value of any shape, as the web UI's FactRow.
func pgRecRow(c *ui.Context, p *palette, label string, body func()) {
	ui.Row(c.Key("row:" + label)).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Text(c, label).FontSize(13).Width(150).Shrink(0).TextColor(p.Text2).Wrap()
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(body)
	})
}

func pgRecValue(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(13).TextColor(color).Wrap().MinWidth(0).Selectable()
}

func pgRecNoteText(c *ui.Context, p *palette, text string) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0).Selectable()
}

// pgRecFolds is a detail page's or a dialog's open folds.
type pgRecFolds map[string]bool

func (f pgRecFolds) fold(c *ui.Context, p *palette, key, label string, body func()) {
	open := f[key]
	setFold(c, p, key, label, &open, func() {
		ui.Column(c.Key(key + ":body")).Gap(6).PaddingLeft(18).MinWidth(0).Children(body)
	})
	f[key] = open
}

func (s *cnpgRestoreState) foldsOf() pgRecFolds {
	if s.folds == nil {
		s.folds = pgRecFolds{}
	}
	return s.folds
}
