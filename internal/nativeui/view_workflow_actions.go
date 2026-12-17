package nativeui

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
)

// shutdownBadge says a shutdown was asked for and Argo has not finished it.
func shutdownBadge(c *ui.Context, wf map[string]any) {
	how := shutdownOf(wf)
	if str(wf, "kind") != "Workflow" || how == "" || runEnded(wf) {
		return
	}
	if how == "Terminate" {
		webBadge(c, "Terminating", ToneDegraded).Tooltip("A Terminate was requested. Argo ends the running steps, including any exit handler.")
		return
	}
	webBadge(c, "Stopping", ToneDegraded).Tooltip("A Stop was requested. Argo ends the run after its exit handlers.")
}

func (a *App) stopButton(c *ui.Context, wf map[string]any) {
	state := stopState(wf)
	if state == "" || !a.mayStopWorkflows(str(wf, "metadata", "namespace")) {
		return
	}
	if a.settingsButton(c, cond(state == "stopping", "Terminate…", "Stop…"), setSecondary, str(wf, "metadata", "uid") == "") {
		a.openStop(wf)
	}
}

func (a *App) stopView(c *ui.Context) {
	dl := a.stopping
	if dl == nil {
		return
	}
	if !dl.busy && a.outlived(dl) {
		a.stopping = nil
		return
	}
	p := a.pal()
	title := cond(dl.stopping, "Terminate Workflow", "Stop Workflow")
	open := overlayDialog(c.Key("stop-dialog"), p, title, 540, func(_ ui.Element, close func()) {
		dialogHead(c, p, title, "Workflow "+dl.namespace+"/"+dl.name, close)
		ui.Column(c).Padding(16, 20).Gap(12).Children(func() {
			if dl.stopping {
				setText(c, p, "A Stop was already requested, so Argo lets the exit handlers run. Terminate ends the run now: it stops any exit handler that is running and starts no more.")
			} else {
				setText(c, p, "Ends this run. Choose whether its exit handlers still run.")
				for _, x := range [][2]string{
					{"Stop", "Ends the running steps, starts no new ones, then runs the Workflow’s exit handlers (onExit), so cleanup and notifications still happen."},
					{"Terminate", "Ends the running steps, including any exit handler, and starts no more. Use it when the exit handlers are stuck or must not run."},
				} {
					ui.Column(c.Key(x[0])).Gap(2).Children(func() {
						choice.Radio(c.Key("pick"), &dl.how, x[0], x[0], choice.RadioProps{})
						ui.Box(c).Padding(0, 0, 0, 24).Children(func() { setHint(c, p, x[1]) })
					})
				}
			}
			if dl.suspended {
				setWarn(c, p, "This Workflow is suspended. Some Argo versions apply the stop only after it is resumed.")
			}
			setHint(c, p, "Argo applies this asynchronously, so the phase changes once its controller acts.")
			setHint(c, p, "A stopped run does not resume. Resubmit or retry the Workflow to run it again.")
			previewBlock(c, p, "patch Workflow "+dl.namespace+"/"+dl.name+` {"spec":{"shutdown":"`+dl.how+`"}}`)
			if dl.err != nil {
				feedback.Alert(c, "Nothing was stopped", feedback.AlertProps{Type: feedback.Error, Description: dl.err.Error(), Selectable: true})
			}
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, dl.busy) {
				close()
			}
			if a.settingsButton(c.Key("send"), cond(dl.busy, "Sending…", dl.how), setDanger, dl.busy) {
				a.sendStop(dl)
			}
		})
	})
	if !open && !dl.busy && a.stopping == dl {
		a.stopping = nil
	}
}

// previewBlock is what a dialog is about to send.
func previewBlock(c *ui.Context, p *palette, text string) {
	ui.Column(c).Padding(8, 10).Radius(6).Background(p.Well).MinWidth(0).Children(func() {
		ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
	})
}

func (a *App) submitView(c *ui.Context) {
	s := a.submitting
	if s == nil {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("submit-dialog"), p, "Submit workflow template", 600, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Submit workflow template", "WorkflowTemplate "+s.namespace+"/"+s.name, close)
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(14).Children(func() { a.submitForm(c, p, s) })
		})
		dialogFoot(c, p, func() {
			if s.entry != "" {
				small(c, s.unready(), p.Text3)
			}
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), cond(s.unsure, "Close", "Cancel"), setSecondary, s.busy) {
				close()
			}
			if a.settingsButton(c.Key("send"), cond(s.busy, "Submitting…", "Submit"), setBrand, s.busy || s.unsure || s.unready() != "") {
				a.sendSubmit(s)
			}
		})
	})
	if !open && !s.busy && a.submitting == s {
		a.submitting = nil
	}
}

func (a *App) submitForm(c *ui.Context, p *palette, s *templateSubmit) {
	setText(c, p, "Creates a Workflow that references this template"+cond(s.entry != "", ", starting at "+s.entry, "")+", with the values below.")
	if s.entry == "" {
		setWarn(c, p, s.unready())
	}
	name := strings.TrimSpace(s.runName)
	ui.Column(c.Key("name")).Gap(4).Children(func() {
		factLabel(c, p, "Run name (optional)")
		problem := workflowNameProblem(name)
		field.Input(c.Key("in"), &s.runName, field.InputProps{Placeholder: s.name + "-…", Invalid: problem != ""}).Label("Run name").Disabled(s.busy).FillWidth()
		if problem != "" {
			setWarn(c, p, problem)
		}
	})
	if len(s.params) == 0 {
		setHint(c, p, "This template declares no parameters.")
	}
	for _, x := range s.params {
		submitParam(c.Key("param:"+x.name), p, s, x)
	}
	if s.account != "" {
		setHint(c, p, "This template sets the service account "+s.account+" for its pods; a step can set its own.")
	} else {
		setHint(c, p, "This template sets no workflow-level service account: its steps or Argo’s configured default decide which one the pods use.")
	}
	if s.instance != "" {
		setHint(c, p, "The run is labelled for the Argo controller with instance ID "+s.instance+", as the template is.")
	}
	text := "create Workflow " + s.namespace + "/" + cmp.Or(name, s.name+"-…") + " referencing WorkflowTemplate " + s.name
	if len(s.params) > 0 {
		sent, _ := json.MarshalIndent(s.request().Parameters, "", "  ")
		text += "\n" + string(sent)
	}
	previewBlock(c, p, text)
	switch {
	case s.unsure:
		feedback.Alert(c, "The run may have started", feedback.AlertProps{Type: feedback.Warning, Description: "Check the runs below before submitting again. " + s.err.Error(), Selectable: true})
	case s.err != nil:
		feedback.Alert(c, "Nothing was submitted", feedback.AlertProps{Type: feedback.Error, Description: s.err.Error(), Selectable: true})
	}
}

func submitParam(c *ui.Context, p *palette, s *templateSubmit, x *templateParam) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Gap(6).Children(func() {
			mono(c, x.name, p.Text)
			if x.required {
				small(c, "required", p.Text3)
			}
		})
		problem := x.problem()
		wrong := problem != "" && problem != paramRequired
		empty := cond(x.from != "", "From "+x.from, "")
		if len(x.enum) > 0 {
			var opts []field.SelectOption
			if x.from != "" {
				opts = append(opts, field.SelectOption{Value: "", Label: empty})
			}
			for _, v := range x.enum {
				opts = append(opts, field.SelectOption{Value: v, Label: v})
			}
			field.Select(c.Key("pick"), &x.value, field.SelectProps{Options: opts, Placeholder: cmp.Or(empty, "Choose a value"), Disabled: s.busy}).Label(x.name)
		} else {
			field.Input(c.Key("in"), &x.value, field.InputProps{Placeholder: empty, Invalid: wrong}).Label(x.name).Disabled(s.busy).FillWidth()
		}
		switch {
		case wrong:
			setWarn(c, p, problem)
		case x.about != "":
			setHint(c, p, x.about)
		}
	})
}
