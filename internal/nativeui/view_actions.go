package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// actionsMenu is the detail header's menu of what can be done to the object.
func (a *App) actionsMenu(c *ui.Context, d *detailState) {
	acts := actionsFor(d)
	if len(acts) == 0 {
		return
	}
	items := make([]overlay.MenuItem, 0, len(acts)+1)
	for i, it := range acts {
		if it.Verb == actDelete && i > 0 {
			items = append(items, overlay.MenuItem{Divider: true})
		}
		items = append(items, overlay.MenuItem{Key: it.Verb, Label: it.Label, Danger: it.Danger, Disabled: it.Disabled})
	}
	if chosen := overlay.DropdownMenu(c.Key("actions"), &a.actionsOpen, overlay.DropdownMenuProps{Items: items}, func(t ui.Element) {
		action.StyleButton(c, t, "Actions", action.ButtonProps{Size: theme.Small}).Label("Actions")
	}); chosen != "" {
		a.chooseAction(chosen)
	}
}

// actionDialog shows the review of the chosen action over the window.
func (a *App) actionDialogView(c *ui.Context, tk *theme.Tokens) {
	dl := a.dlg
	if dl == nil {
		return
	}
	ui.Modal(c.Key("action-dialog"), &dl.open, func() {
		ui.Column(c).Width(480).MaxHeight(640).Gap(14).Children(func() {
			if dl.verb == actScale {
				dl.parseReplicas()
			}
			title, confirm, danger := a.dialogText(dl)
			ui.Text(c, title).Bold().FontSize(tk.FontSizeLG)
			a.dialogBody(c, tk, dl)
			if dl.err != nil {
				feedback.Alert(c, "Nothing was changed", feedback.AlertProps{Type: feedback.Error, Description: dl.err.Error(), Selectable: true})
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if dl.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if action.Button(c.Key("cancel"), "Cancel", action.ButtonProps{}).Clicked() && !dl.busy {
					dl.open = false
				}
				btn := action.Button(c.Key("confirm"), confirm, action.ButtonProps{Variant: action.Primary}).Disabled(dl.busy || !a.dialogReady(dl))
				if danger {
					btn.Background(tk.Error).Border(1, tk.Error)
				}
				if btn.Clicked() {
					a.runAction(dl)
				}
			})
		})
	})
	if !dl.open && !dl.busy {
		a.dlg = nil
	}
}

// dialogText is the dialog's title and its confirm button: the button says
// what happens, so a glance at it is enough.
func (a *App) dialogText(dl *actionDialog) (title, confirm string, danger bool) {
	if r := dl.reviewed; r != nil {
		if r.scale {
			if _, _, ok := r.params(); ok {
				return r.title, fmt.Sprintf("Scale to %d", r.replicas()), r.replicas() == 0
			}
		}
		return r.title, r.confirm, r.danger
	}
	if dl.velero != nil {
		return veleroDialogText(dl)
	}
	if dl.cnpg != nil {
		return cnpgDialogText(dl)
	}
	t := dl.target()
	switch dl.verb {
	case actDelete:
		return "Delete " + t + "?", "Delete", true
	case actScale:
		if dl.replicas < 0 {
			return "Scale " + t, "Scale", false
		}
		return "Scale " + t, fmt.Sprintf("Scale to %d", int(dl.replicas)), false
	case actRestart:
		return "Restart " + t + "?", "Restart", false
	case actRollback:
		if dl.revision > 0 {
			return "Roll back " + t, fmt.Sprintf("Roll back to %d", dl.revision), false
		}
		return "Roll back " + t, "Roll back", false
	case actPause:
		return "Pause the rollout of " + t + "?", "Pause", false
	case actResume:
		return "Resume the rollout of " + t + "?", "Resume", false
	case actCordon:
		return "Cordon " + t + "?", "Cordon", false
	case actUncordon:
		return "Uncordon " + t + "?", "Uncordon", false
	case actDrain:
		return "Drain " + t + "?", "Drain", true
	}
	return dl.verb, "OK", false
}

func (a *App) dialogReady(dl *actionDialog) bool {
	if dl.reviewed != nil {
		return reviewedReady(dl)
	}
	if dl.velero != nil {
		return veleroDialogReady(dl)
	}
	if dl.cnpg != nil {
		return cnpgDialogReady(dl)
	}
	switch dl.verb {
	case actScale:
		return dl.replicas >= 0
	case actRollback:
		return dl.revision > 0
	case actDrain:
		return dl.plan != nil && !dl.planLoading
	}
	return true
}

func (a *App) dialogBody(c *ui.Context, tk *theme.Tokens, dl *actionDialog) {
	if dl.reviewed != nil {
		a.reviewedBody(c, tk, dl)
		return
	}
	if dl.velero != nil {
		a.veleroDialogBody(c, tk, dl)
		return
	}
	if dl.cnpg != nil {
		a.cnpgDialogBody(c, tk, dl)
		return
	}
	say := func(s string) { ui.Text(c, s).TextColor(tk.TextSecondary) }
	switch dl.verb {
	case actDelete:
		say("Kubernetes deletes it in the background, with its dependents. If it changed since you opened it, it is not deleted.")
		if dl.item.Kind == "Backup" && dl.item.Group == veleroGroup {
			say("This deletes only the Backup object. Its files stay in the bucket, and Velero’s backup sync recreates the object from them; use Delete backup to delete the backup itself.")
		}
	case actScale:
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Replicas")
			ui.Box(c.Key("replicas")).Width(140).Children(func() {
				field.Input(c, &dl.replicasText, field.InputProps{}).Label("Replicas")
			})
		})
		if dl.item.Kind == "ReplicaSet" {
			say("A Deployment that owns this ReplicaSet scales it back.")
		}
	case actRestart:
		say("Pods are replaced one by one, as the update strategy says. Refused if the workload changed since you opened it.")
	case actRollback:
		a.revisionList(c, tk, dl)
	case actPause:
		say("Changes to the pod template stop rolling out until you resume.")
	case actResume:
		say("Changes made while paused roll out now.")
	case actCordon:
		say("New pods are not scheduled on this node. Its running pods stay.")
	case actUncordon:
		say("New pods can be scheduled on this node again.")
	case actDrain:
		a.drainPlanView(c, tk, dl)
	}
}

func (a *App) revisionList(c *ui.Context, tk *theme.Tokens, dl *actionDialog) {
	switch {
	case dl.revErr != nil:
		feedback.Alert(c, "Could not read the revisions", feedback.AlertProps{Type: feedback.Error, Description: dl.revErr.Error()})
		return
	case !dl.revLoaded:
		feedback.Spin(c, feedback.SpinProps{}, nil)
		return
	case len(dl.revisions) < 2:
		ui.Text(c, "There is no earlier revision to roll back to.").TextColor(tk.TextSecondary)
		return
	}
	ui.Scroll(c).MaxHeight(320).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			for i, r := range dl.revisions {
				row := ui.ButtonBase(c.Key(i)).Label(fmt.Sprintf("Revision %d", r.Number)).Row().Gap(10).Padding(8).AlignItems(ui.Center).
					Radius(tk.BorderRadius).Disabled(r.IsCurrent)
				if dl.revision == r.Number {
					row.Background(tk.FillTertiary)
				}
				row.Children(func() {
					ui.Text(c, fmt.Sprintf("#%d", r.Number)).Bold().Width(48)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, r.Image).SingleLine().TruncateMiddle()
						if r.ChangeCause != "" {
							ui.Text(c, r.ChangeCause).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine()
						}
					})
					if r.IsCurrent {
						statusTag(c, "Current", ToneHealthy)
					}
				})
				if row.Clicked() && !r.IsCurrent {
					dl.revision = r.Number
				}
			}
		})
	})
}

func (a *App) drainPlanView(c *ui.Context, tk *theme.Tokens, dl *actionDialog) {
	ui.Text(c, "Cordons the node, then evicts its pods, respecting disruption budgets, and waits until they are gone.").TextColor(tk.TextSecondary)
	ui.Row(c).Gap(16).Children(func() {
		opts := dl.drainOpts
		choice.Checkbox(c.Key("emptydir"), &opts.DeleteEmptyDirData, "Delete emptyDir data", choice.CheckboxProps{})
		choice.Checkbox(c.Key("force"), &opts.Force, "Force (pods without a controller)", choice.CheckboxProps{})
		if opts != dl.drainOpts {
			dl.drainOpts = opts
			a.loadDrainPlan(dl)
		}
	})
	switch {
	case dl.planErr != nil:
		feedback.Alert(c, "Could not plan the drain", feedback.AlertProps{Type: feedback.Error, Description: dl.planErr.Error()})
		return
	case dl.plan == nil || dl.planLoading:
		feedback.Spin(c, feedback.SpinProps{}, nil)
		return
	}
	p := dl.plan
	ui.Text(c, fmt.Sprintf("Estimate: %d evicted, %d skipped, %d may block", p.Summary.Evict, p.Summary.Skip, p.Summary.MayBlock)).Bold()
	if p.PDBError != "" {
		feedback.Alert(c, "Disruption budgets could not be checked", feedback.AlertProps{Type: feedback.Warning, Description: p.PDBError})
	}
	ui.Scroll(c).MaxHeight(280).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			for i, pod := range p.Pods {
				ui.Row(c.Key(i)).Gap(8).PaddingY(4).AlignItems(ui.Start).Children(func() {
					tone := ToneNeutral
					switch pod.Outcome {
					case "evict":
						tone = ToneHealthy
					case "may-block":
						tone = ToneUnhealthy
					}
					ui.Box(c).Width(80).Shrink(0).Children(func() { statusTag(c, pod.Outcome, tone) })
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, pod.Namespace+"/"+pod.Name).SingleLine().TruncateMiddle()
						if pod.Reason != "" {
							ui.Text(c, pod.Reason).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
						}
					})
				})
			}
		})
	})
}

// yamlTab is the YAML, read-only, or being edited and reviewed.
func (a *App) yamlTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	ed := d.edit
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Row(c).Shrink(0).Padding(4, 16, 8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			switch {
			case ed == nil:
				if d.item.Kind == "Secret" {
					ui.Text(c, "Secret values are hidden here, so a Secret is not edited from this view.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				} else if d.item.Kind != "Event" && action.Button(c.Key("edit"), "Edit", action.ButtonProps{Size: theme.Small}).Clicked() {
					a.startEdit()
				}
			case ed.review == nil:
				ui.Text(c, "Editing: changes are reviewed by a server dry run before they apply.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Grow(1)
				if action.Button(c.Key("review"), "Review changes", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Disabled(ed.busy).Clicked() {
					a.reviewEdit()
				}
				if action.Button(c.Key("cancel-edit"), "Cancel", action.ButtonProps{Size: theme.Small}).Clicked() {
					a.cancelEdit()
				}
			default:
				changed := ed.code.Buffer.String() != ed.reviewed
				ui.Text(c, "Review: what the server would store, against what it stores now.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Grow(1)
				if action.Button(c.Key("apply"), "Apply", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).
					Disabled(ed.busy || changed || !reviewAccepted(ed.review)).Clicked() {
					a.applyEdit()
				}
				if action.Button(c.Key("back"), "Back to editing", action.ButtonProps{Size: theme.Small}).Disabled(ed.busy).Clicked() {
					ed.review = nil
				}
				if action.Button(c.Key("cancel-edit"), "Cancel", action.ButtonProps{Size: theme.Small}).Disabled(ed.busy).Clicked() {
					a.cancelEdit()
				}
			}
			if ed != nil && ed.busy {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
		})
		if ed != nil && ed.err != nil {
			ui.Box(c).Shrink(0).PaddingX(16).PaddingBottom(8).Children(func() {
				title := "Nothing was changed"
				if IsContextChanged(ed.err) {
					title = "The cluster changed since this view loaded"
				}
				feedback.Alert(c, title, feedback.AlertProps{Type: feedback.Error, Description: ed.err.Error(), Selectable: true})
			})
		}
		switch {
		case ed == nil:
			editor.View(c.Key("yaml-view"), d.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
		case ed.review == nil:
			editor.View(c.Key("yaml-edit"), ed.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
		default:
			reviewSummary(c, tk, ed.review)
			if ed.reviewCode != nil {
				editor.View(c.Key("yaml-review"), ed.reviewCode).Grow(1).Basis(0).MinHeight(0).FillWidth()
			}
		}
	})
}

func reviewSummary(c *ui.Context, tk *theme.Tokens, p *Preview) {
	ui.Column(c).Shrink(0).PaddingX(16).PaddingBottom(8).Gap(6).Children(func() {
		for i, doc := range p.Documents {
			ui.Column(c.Key(i)).Gap(4).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					tone := ToneHealthy
					if doc.Status != "accepted" {
						tone = ToneUnhealthy
					}
					statusTag(c, doc.Status, tone)
					label := doc.Kind + " " + doc.Name
					if doc.Namespace != "" {
						label = doc.Kind + " " + doc.Namespace + "/" + doc.Name
					}
					ui.Text(c, label).Bold()
					if doc.Action != "" {
						ui.Text(c, "· "+doc.Action).TextColor(tk.TextSecondary)
					}
				})
				if doc.Error != "" {
					feedback.Alert(c, doc.Error, feedback.AlertProps{Type: feedback.Error, Selectable: true})
				}
				if len(doc.Warnings) > 0 {
					feedback.Alert(c, "Warnings", feedback.AlertProps{Type: feedback.Warning, Description: strings.Join(doc.Warnings, "\n")})
				}
			})
		}
	})
}
