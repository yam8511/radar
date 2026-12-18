package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// crossDeleteFact is what deleting a Crossplane resource whose reconciliation
// is paused needs to say about it. Only such resources have one.
type crossDeleteFact struct {
	label      string // "Bucket ns/name"
	finalizers []string
	deleting   bool
}

var crossFinalizers = []string{
	"finalizer.managedresource.crossplane.io",
	"composite.apiextensions.crossplane.io",
	"finalizer.apiextensions.crossplane.io",
}

// crossDeleteFactOf is nil unless the pause annotation asks, as a string, to
// pause a resource Crossplane reconciles: a managed resource, a composite or
// claim, or anything whose controller confirmed the pause.
func crossDeleteFactOf(obj map[string]any) *crossDeleteFact {
	if dig(obj, "metadata", "annotations", "crossplane.io/paused") != "true" {
		return nil
	}
	if !crossIsManaged(obj) && !crossIsComposite(obj) && crossPause(obj) != crossPaused {
		return nil
	}
	ns := str(obj, "metadata", "namespace")
	return &crossDeleteFact{
		label:      firstNonEmpty(str(obj, "kind"), "Resource") + " " + cond(ns != "", ns+"/", "") + firstNonEmpty(str(obj, "metadata", "name"), "Unnamed"),
		finalizers: texts(obj, "metadata", "finalizers"),
		deleting:   str(obj, "metadata", "deletionTimestamp") != "",
	}
}

func (f *crossDeleteFact) holdsCrossplane() bool {
	return slices.ContainsFunc(f.finalizers, func(s string) bool { return slices.Contains(crossFinalizers, s) })
}

func crossNames(facts []*crossDeleteFact) string {
	var names []string
	for i, f := range facts {
		if i == 5 {
			names = append(names, fmt.Sprintf("and %d more", len(facts)-5))
			break
		}
		names = append(names, f.label)
	}
	return strings.Join(names, ", ")
}

// crossDeleteNotice is the web UI's CrossplaneDeleteNotice for total chosen
// resources, of which facts are the paused ones: a plain note, or a warning.
func crossDeleteNotice(facts []*crossDeleteFact, total int, force bool) (string, *Alert) {
	var paused, blocked, finalized []*crossDeleteFact
	for _, f := range facts {
		if f == nil {
			continue
		}
		paused = append(paused, f)
		if f.holdsCrossplane() {
			blocked = append(blocked, f)
		}
		if len(f.finalizers) > 0 {
			finalized = append(finalized, f)
		}
	}
	if len(paused) == 0 {
		return "", nil
	}
	if force && len(finalized) == 0 || !force && len(blocked) == 0 {
		return "Reconciliation pause is requested for " + crossNames(paused) + ". The pause annotation alone does not block Kubernetes deletion; remaining finalizers determine whether cleanup must finish first.", nil
	}
	already := slices.ContainsFunc(blocked, func(f *crossDeleteFact) bool { return f.deleting })
	one := len(blocked) == 1
	var title, lead, more string
	switch {
	case force:
		title = "Force delete bypasses controller cleanup"
		if total == 1 {
			lead = "Reconciliation pause is requested for " + crossNames(finalized) + ". This resource has finalizers."
		} else {
			lead = fmt.Sprintf("Of %d selected resources, %d %s pause requested and finalizers: %s.", total, len(finalized), cond(len(finalized) == 1, "has", "have"), crossNames(finalized))
		}
		more = "Force delete strips finalizers and can leave external or related resources behind. It does not resume reconciliation or guarantee what other controllers will delete."
	default:
		title = cond(already, "Deletion requested while reconciliation is paused", "Pause can hold deletion in Terminating")
		if total == 1 {
			lead = "Pause requested on " + crossNames(blocked) + ". This resource holds a Crossplane finalizer."
		} else {
			lead = fmt.Sprintf("Of %d selected resources, %d %s pause requested and %s a Crossplane finalizer: %s.", total, len(blocked), cond(one, "has", "have"), cond(one, "holds", "hold"), crossNames(blocked))
		}
		state := "Kubernetes can accept the deletion request."
		if already {
			state = cond(total == 1, "Deletion has already been requested.", "Some deletions have already been requested.")
		}
		more = state + " The pause annotation tells " + cond(one, "this resource’s controller", "these resources’ controllers") +
			" to defer finalizer cleanup. Removing the pause requests resumption and may allow pending work, including deletion under " + cond(one, "its policies", "their policies") + "."
	}
	return "", &Alert{Tone: ToneDegraded, Title: title, Text: lead + "\n" + more}
}

// crossDeleteView draws the notice in a delete dialog.
func crossDeleteView(c *ui.Context, p *palette, facts []*crossDeleteFact, total int, force bool) {
	note, alert := crossDeleteNotice(facts, total, force)
	switch {
	case alert != nil:
		ui.Box(c.Key("crossplane-delete")).Children(func() { overviewAlert(c, p, alert) })
	case note != "":
		ui.Text(c.Key("crossplane-delete"), note).FontSize(12).TextColor(p.Text2).Wrap()
	}
}
