package nativeui

import (
	"context"
	"log"
	"net/http"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/rollouts"
)

// What a person can do to an Argo Rollout that is under way
// (packages/k8s-ui/src/components/resources/renderers/RolloutRenderer.tsx).

type rolloutControl struct {
	version string
	caps    loaded[server.RolloutCapabilities]
	sending string // the action on its way
	asking  *rolloutVerb
}

type rolloutVerb struct {
	action, label, pending string
	hint, blocked          string
	title, effect          string // what to confirm first, when there is anything
	danger                 bool
}

// rolloutSeen is whether the status describes the spec there is now. A
// workloadRef keeps the template on another object, so it cannot be told.
func rolloutSeen(obj map[string]any) bool {
	if dig(obj, "spec", "workloadRef") != nil {
		return false
	}
	// Argo writes observedGeneration as a string.
	seen, err := strconv.ParseInt(str(obj, "status", "observedGeneration"), 10, 64)
	return err != nil || seen >= n64(obj, "metadata", "generation")
}

// rolloutVerbs leaves out what the caller may not do; blocked is for what
// the Rollout's state rules out.
func rolloutVerbs(obj map[string]any, caps server.RolloutCapabilities) []rolloutVerb {
	phase := str(obj, "status", "phase")
	aborted := dig(obj, "status", "abort") == true
	settled := phase == "Healthy" && !aborted
	steps := len(list(obj, "spec", "strategy", "canary", "steps"))
	at := n64(obj, "status", "currentStepIndex")
	waits := phase == "Paused"
	switch str(obj, "status", "canary", "currentStepAnalysisRunStatus", "status") {
	case "Running", "Pending", "Inconclusive":
		// An analysis holds a canary that is Progressing, with nothing paused.
		waits = true
	}
	const retryFirst = "Retry the rollout first"
	abortedFirst := cond(aborted, retryFirst, "")
	var out []rolloutVerb
	if caps.Promote {
		out = append(out, rolloutVerb{action: "promote", label: "Promote", pending: "Promoting…",
			hint:    "Clear the current pause, or advance past the running analysis, and continue",
			blocked: firstNonEmpty(abortedFirst, cond(waits, "", "Rollout is not paused and no analysis is running"))})
	}
	if caps.PromoteFull {
		out = append(out, rolloutVerb{action: "promote-full", label: "Promote full", pending: "Promoting…",
			hint:    "Skip every remaining step, pause, and analysis — emergency hotfix path",
			blocked: firstNonEmpty(cond(settled && rolloutSeen(obj), "Nothing left to promote", ""), abortedFirst),
			title:   "Promote fully?",
			effect:  "Every remaining step, pause, and analysis is skipped and the new version goes to 100% of production traffic immediately."})
	}
	if caps.SkipStep {
		out = append(out, rolloutVerb{action: "skip-step", label: "Skip step", pending: "Skipping…",
			hint:    "Advance one canary step without waiting for it",
			blocked: firstNonEmpty(cond(at < int64(steps), "", "No canary step left to skip"), abortedFirst)})
	}
	if caps.Retry && aborted {
		out = append(out, rolloutVerb{action: "retry", label: "Retry", pending: "Retrying…",
			hint: "Clear the abort and resume the rollout from its current step"})
	}
	if caps.Abort && !aborted {
		out = append(out, rolloutVerb{action: "abort", label: "Abort", pending: "Aborting…", danger: true,
			hint:    "Shift all traffic back to the stable revision and stop progressing",
			blocked: cond(settled, "Rollout is fully promoted — roll back instead", ""),
			title:   "Abort rollout?",
			effect:  "All production traffic shifts back to the stable revision and the rollout stops progressing."})
	}
	return out
}

func (a *App) rolloutBar(c *ui.Context, d *detailState) {
	if !isRollout(d.item) {
		return
	}
	if d.rollout == nil {
		d.rollout = &rolloutControl{}
	}
	v := d.rollout
	if at := str(d.read.Resource, "metadata", "resourceVersion"); at != "" && at != v.version {
		v.version = at
		load(a, &v.caps, func(ctx context.Context) (server.RolloutCapabilities, error) {
			var out server.RolloutCapabilities
			err := a.client.do(ctx, http.MethodGet, rolloutPath(d.namespace, d.name, "capabilities"), nil, &out)
			return out, err
		})
	}
	verbs := rolloutVerbs(d.read.Resource, v.caps.data)
	if !v.caps.ok || len(verbs) == 0 {
		return
	}
	ui.Row(c.Key("rollout-actions")).Gap(8).Wrap().Children(func() {
		for i := range verbs {
			x := &verbs[i]
			off, tip := x.blocked != "" || v.sending != "" || v.caps.data.Terminating, firstNonEmpty(x.blocked, x.hint)
			if v.caps.data.Terminating {
				tip = "Rollout is being deleted"
			}
			// A disabled button shows no tooltip of its own.
			ui.Box(c.Key(x.action)).Tooltip(tip).Children(func() {
				if !a.settingsButton(c, cond(v.sending == x.action, x.pending, x.label), cond(x.danger, setDanger, setSecondary), off) {
					return
				}
				if x.title != "" {
					v.asking = x
				} else {
					a.sendRollout(d, x.action)
				}
			})
		}
	})
}

func (a *App) sendRollout(d *detailState, action string) {
	v := d.rollout
	if v.sending != "" {
		return
	}
	v.sending = action
	go func() {
		var out rollouts.OperationResult
		err := a.client.send(context.Background(), http.MethodPost, rolloutPath(d.namespace, d.name, action), nil, nil, &out)
		a.post(func() {
			v.sending = ""
			if err != nil {
				log.Printf("[nativeui] Failed to %s Rollout %s/%s: %v", action, d.namespace, d.name, err)
				a.toast = "Rollout action failed: " + err.Error()
				return
			}
			a.notice = firstNonEmpty(out.Message, "Sent "+action+" to "+d.name)
			a.reloadIfOpen(d.item, d.namespace, d.name)
			a.reloadList()
		})
	}()
}

func (a *App) rolloutConfirm(c *ui.Context) {
	d := a.detail
	if d == nil || d.rollout == nil || d.rollout.asking == nil {
		return
	}
	p, v := a.pal(), d.rollout
	x := v.asking
	open := overlayDialog(c.Key("rollout-confirm"), p, x.title, 480, func(_ ui.Element, close func()) {
		dialogHead(c, p, x.title, "Rollout "+d.namespace+"/"+d.name, close)
		ui.Column(c).Padding(16, 20).Gap(12).Children(func() {
			setText(c, p, x.effect)
			// The page may have moved on while this was open.
			for _, now := range rolloutVerbs(d.read.Resource, v.caps.data) {
				if now.action == x.action && now.blocked != "" {
					feedback.Alert(c, now.blocked, feedback.AlertProps{Type: feedback.Warning})
				}
			}
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
				close()
			}
			if a.settingsButton(c.Key("send"), x.label, cond(x.danger, setDanger, setBrand), false) {
				a.sendRollout(d, x.action)
				close()
			}
		})
	})
	if !open {
		v.asking = nil
	}
}
