package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func dialogHead(c *ui.Context, p *palette, title, sub string, close func()) {
	ui.Row(c).Padding(14, 20).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text)
			if sub != "" {
				ui.Text(c, sub).FontSize(12).TextColor(p.Text3).SingleLine().TruncateMiddle()
			}
		})
		if dialogClose(c) {
			close()
		}
	})
}

func dialogFoot(c *ui.Context, p *palette, fn func()) {
	ui.Row(c).Padding(12, 20).Gap(8).AlignItems(ui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(fn)
}

func (a *App) imagesView(c *ui.Context) {
	dl := a.setImage
	if dl == nil {
		return
	}
	p := a.pal()
	target := dl.item.Kind + " " + dl.namespace + "/" + dl.name
	open := overlayDialog(c.Key("images-dialog"), p, "Update container images", 760, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Update container images", target, close)
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(14).Children(func() { a.imagesBody(c, p, dl) })
		})
		dialogFoot(c, p, func() {
			ups, empty := dl.updates()
			said := "No changes"
			switch {
			case empty:
				said = "Enter an image for every container"
			case len(ups) > 0:
				said = plural(len(ups), "image", "images") + " changed"
			}
			small(c, said, p.Text3)
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, dl.busy) {
				close()
			}
			label := cond(len(ups) > 0, "Update "+plural(len(ups), "image", "images"), "Update images")
			if a.settingsButton(c.Key("send"), cond(dl.busy, "Updating…", label), setBrand, !dl.ready()) {
				a.sendImages(dl)
			}
		})
	})
	if !open && !dl.busy && a.setImage == dl {
		a.setImage = nil
	}
}

func (a *App) imagesBody(c *ui.Context, p *palette, dl *imagesDialog) {
	if dl.have == nil {
		if dl.loadErr == nil {
			ui.Row(c).Gap(8).Padding(40, 0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				ui.Text(c, "Loading current images…").FontSize(14).TextColor(p.Text2)
			})
			return
		}
		feedback.Alert(c, "Couldn’t load container images", feedback.AlertProps{Type: feedback.Error, Description: dl.loadErr.Error(), Selectable: true})
		if a.settingsButton(c.Key("retry"), "Retry", setSecondary, dl.loading) {
			a.loadImages(dl, nil)
		}
		return
	}
	if dl.loadErr != nil {
		feedback.Alert(c, "Refresh required", feedback.AlertProps{Type: feedback.Warning, Description: "Radar couldn’t verify the latest images. " + dl.loadErr.Error(), Selectable: true})
		if a.settingsButton(c.Key("retry"), "Retry refresh", setSecondary, dl.loading) {
			a.loadImages(dl, dl.sendErr)
		}
	}
	if t := dl.have.Target; t.Name != "" && (t.Name != dl.name || !strings.EqualFold(t.Resource, dl.item.Resource)) {
		ui.Text(c, fmt.Sprintf("This Rollout reads its Pod template from %s %s/%s. That referenced object will be updated.", t.Kind, t.Namespace, t.Name)).
			FontSize(12).TextColor(p.Text2).Wrap()
	}
	ui.Box(c).Padding(8, 12).Radius(6).Background(p.AccentMuted).Children(func() {
		ui.Text(c, dl.have.Behavior.describe()).FontSize(12).TextColor(p.Text2).Wrap()
	})
	if len(dl.managers) > 0 {
		names := make([]string, len(dl.managers))
		for i, m := range dl.managers {
			names[i] = m.Kind + " " + strings.TrimPrefix(m.Namespace+"/"+m.Name, "/")
		}
		feedback.Alert(c, "Managed by "+strings.Join(names, ", "), feedback.AlertProps{Type: feedback.Warning,
			Description: "It may put the old image back the next time it syncs. For a lasting change, update its source."})
		choice.Checkbox(c.Key("ack"), &dl.acked, "Change the live object anyway", choice.CheckboxProps{})
	}
	a.imageGroup(c, p, dl, "Containers", "container")
	a.imageGroup(c, p, dl, "Init containers", "initContainer")
	if dl.sendErr != nil {
		text := dl.sendErr.Error()
		if dl.kept != "" {
			text = strings.TrimSpace(text)
			if !strings.HasSuffix(text, ".") && !strings.HasSuffix(text, "!") && !strings.HasSuffix(text, "?") {
				text += "."
			}
			text += " " + dl.kept
		}
		feedback.Alert(c, "Nothing was changed", feedback.AlertProps{Type: feedback.Error, Description: text, Selectable: true})
	}
}

func (a *App) imageGroup(c *ui.Context, p *palette, dl *imagesDialog, title, typ string) {
	var rows []containerImage
	for _, ci := range dl.have.Containers {
		if ci.Type == typ {
			rows = append(rows, ci)
		}
	}
	if len(rows) == 0 {
		return
	}
	ui.Column(c.Key("group-" + typ)).Gap(8).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(p.Text3)
		ui.Column(c).Radius(8).Border(1, p.Border).Clip().Children(func() {
			cols := func(name, now, next func()) {
				ui.Box(c).Grow(0.6).Basis(0).MinWidth(0).Children(name)
				ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(now)
				ui.Box(c).Grow(1.2).Basis(0).MinWidth(0).Children(next)
			}
			head := func(s string) func() { return func() { small(c, s, p.Text3) } }
			ui.Row(c).Padding(8, 12).Gap(12).Background(p.Base).Children(func() {
				cols(head("Name"), head("Current image"), head("New image"))
			})
			for _, ci := range rows {
				draft := dl.drafts[ci.key()]
				ui.Row(c.Key(ci.Name)).Padding(10, 12).Gap(12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
					cols(func() { mono(c, ci.Name, p.Text) }, func() {
						ui.Column(c).Gap(4).AlignItems(ui.Start).Children(func() {
							ui.Text(c, ci.Image).Font(fontMono).FontSize(11).TextColor(p.Text3).Wrap().Selectable()
							if dl.changed[ci.key()] {
								statusTag(c, "Changed in cluster", ToneDegraded)
							}
						})
					}, func() {
						field.Input(c.Key("image"), draft, field.InputProps{Invalid: strings.TrimSpace(*draft) == ""}).
							Label("New image for " + ci.Name).Disabled(dl.busy).FillWidth()
					})
				})
			}
		})
	})
}

// revisionDiff shows what the chosen revision's Pod template changes.
func (a *App) revisionDiff(c *ui.Context, p *palette, dl *actionDialog) {
	if dl.revision <= 0 {
		small(c, "Choose a revision to see what going back to it changes.", p.Text3)
		return
	}
	if dl.revDiff == nil {
		small(c, "Radar has no Pod template of that revision to compare.", p.Text3)
		return
	}
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		mono(c, fmt.Sprintf("#%d (current) vs #%d", dl.revBase, dl.revision), p.Text2)
		ui.Box(c).Grow(1)
		if !dl.revSame {
			full := &dl.revDiff.ExpandUnchanged
			if inlineLink(c.Key("full"), p, cond(*full, "Show changes only", "Show full spec")) {
				*full = !*full
			}
		}
	})
	if dl.revSame {
		ui.Text(c, "Templates are identical").FontSize(13).TextColor(p.Text3)
		return
	}
	ui.Box(c).Height(260).Radius(8).Border(1, p.Border).Clip().Children(func() {
		editor.DiffView(c.Key(fmt.Sprintf("rev-diff-%d", dl.revision)), dl.revDiff).Fill()
	})
}

const maxCascadeNames = 8

func (a *App) deleteBody(c *ui.Context, p *palette, dl *actionDialog) {
	say := func(s string, color ui.Color) { ui.Text(c, s).FontSize(13).TextColor(color).Wrap() }
	kind := dl.item.Kind
	switch {
	case dl.velero != nil:
		say(fmt.Sprintf("Are you sure you want to delete %q?", dl.name), p.Text)
		say("Deletes the Backup object. Nothing of it is in storage.", p.Text2)
		overviewAlert(c, p, &Alert{Title: dl.velero.title, Text: dl.velero.text})
	case kind == "Namespace" && dl.item.Group == "":
		say(fmt.Sprintf("This will permanently delete the namespace %q and all resources in it.", dl.name), p.Text2)
	case kind == "CustomResourceDefinition":
		say("This deletes the CRD and ALL its instances across the cluster, including those not shown here.", p.Text2)
	case dl.namespace != "":
		say(fmt.Sprintf("This will permanently delete the %s %q from the %q namespace.", kind, dl.name, dl.namespace), p.Text2)
	default:
		say(fmt.Sprintf("This will permanently delete the cluster-scoped %s %q.", kind, dl.name), p.Text2)
	}
	if !dl.force {
		say("If it changed since you opened it, it is not deleted.", p.Text3)
	}
	a.cascadeView(c, p, dl)
	if dl.crossplane != nil {
		crossDeleteView(c, p, []*crossDeleteFact{dl.crossplane}, 1, dl.force)
	}
	if dl.velero == nil {
		choice.Checkbox(c.Key("force-delete"), &dl.force, "Force delete (strips finalizers and bypasses grace period)", choice.CheckboxProps{})
	}
}

func (a *App) cascadeView(c *ui.Context, p *palette, dl *actionDialog) {
	say := func(s string, color ui.Color) { ui.Text(c, s).FontSize(12).TextColor(color).Wrap() }
	warn := func(key, title, text string) {
		ui.Box(c.Key(key)).Children(func() {
			feedback.Alert(c, title, feedback.AlertProps{Type: feedback.Warning, Description: text})
		})
	}
	switch {
	case dl.cascadeLoading:
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			say("Checking for dependent resources...", p.Text3)
		})
		return
	case dl.cascadeErr != nil:
		warn("failed", "Deletion preview unavailable", "Additional resources may be deleted.")
		return
	case dl.cascade == nil:
		return
	}
	pr := dl.cascade
	orphan := pr.Propagation == "Orphan"
	if !orphan || dl.force {
		if n := len(pr.Dependents); n > 0 {
			title, note := "Garbage collection is expected to delete "+plural(n, "dependent resource", "dependent resources"),
				"Kubernetes deletes these through their owner references. Finalizers may delay deletion. This is an observation of the current cache, not a guarantee of completion."
			if pr.Basis != "ownerReferences" {
				title, note = "May also delete "+plural(n, "related resource", "related resources"), "Kubernetes deletes only those that name this one as their owner."
			}
			a.cascadeList(c.Key("dependents"), p, dl, "dependents", title, "", note, pr.Dependents)
		}
		if n := len(pr.PossibleDependents); n > 0 {
			a.cascadeList(c.Key("possible"), p, dl, "possible", "May also delete "+plural(n, "resource", "resources"), "",
				"Another owner or a chain of owners could not be resolved. Kubernetes deletes these only if no live owner remains.", pr.PossibleDependents)
		}
		if pr.Coverage != nil && !pr.Coverage.Complete {
			say("This preview is partial: Radar may not collect or you may not be allowed to read all dependents. Additional resources may be deleted.", p.Text2)
		} else if pr.Coverage != nil && pr.Coverage.Narrowed {
			say("Only resources Radar observes and you can read are listed.", p.Text2)
		}
	}
	if t := pr.ControllerTeardown; t != nil {
		a.teardownView(c.Key("teardown"), p, dl, t)
	}
	if pr.RootResolved != nil && !*pr.RootResolved {
		warn("unverified", "Dependent resources unverified", "Radar couldn't verify which dependent resources Kubernetes will also delete. Additional resources may be deleted but aren't shown here.")
	}
	if orphan {
		if dl.force {
			say("Force delete removes the orphan finalizer and uses Background propagation. Owner-reference dependents may now be garbage collected.", p.Warning)
		} else {
			say("Keeping the pending orphan policy: owner-reference dependents are orphaned. Controller cleanup may still delete resources.", p.Text2)
		}
	}
	for _, what := range pr.NotEnumerated {
		say("Not enumerated: "+what+".", p.Text2)
	}
}

func (a *App) teardownView(c *ui.Context, p *palette, dl *actionDialog, t *cascadeController) {
	where := map[string]string{
		"remote":  "This controller targets a destination Radar cannot confirm is this cluster. Radar cannot list what it will delete there. ",
		"unknown": "The destination cluster is unknown. Radar cannot show where controller cleanup will run. ",
	}[t.Destination]
	uninstall := t.Action == "uninstall"
	if dl.force {
		text := fmt.Sprintf("Force delete removes %s's finalizer, so its remaining cleanup may be skipped. Cleanup may already have started; removing the finalizer cannot undo it.", t.Controller)
		if t.Terminating {
			text = fmt.Sprintf("This is already being deleted, so %s may already be working to %s. Force delete removes its finalizer but can't undo that.",
				t.Controller, cond(uninstall, "uninstall the Helm release", "delete the resources it manages"))
		}
		feedback.Alert(c, "Controller cleanup may be skipped", feedback.AlertProps{Type: feedback.Warning, Description: where + text})
		return
	}
	title := t.Controller + " is configured to prune managed resources"
	switch {
	case t.Destination == "unknown":
		title = t.Controller + " has a cleanup finalizer"
	case uninstall:
		title = t.Controller + " is configured to uninstall the Helm release"
	}
	if n := len(t.Resources); n > 0 {
		title += fmt.Sprintf(" (%d shown)", n)
	}
	text := cond(uninstall, "Helm uninstalls resources in its stored release manifest", t.Controller+" deletes what its own inventory records") +
		", which can include resources Radar doesn't show."
	a.cascadeList(c, p, dl, "teardown", title, where+text, "", t.Resources)
}

// cascadeList is a foldable list of what goes too: note explains the open
// list, summary always shows.
func (a *App) cascadeList(c *ui.Context, p *palette, dl *actionDialog, id, title, summary, note string, refs []cascadeRef) {
	if dl.cascadeOpen == nil {
		dl.cascadeOpen = map[string]bool{}
	}
	ui.Column(c).Radius(6).Border(1, p.Warning.Alpha(0.3)).Background(p.Warning.Alpha(0.05)).Padding(8, 12).Gap(6).Children(func() {
		b := ui.ButtonBase(c.Key("toggle")).Label(title).Row().Gap(6).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
		if b.Clicked() {
			dl.cascadeOpen[id] = !dl.cascadeOpen[id]
		}
		b.Children(func() {
			ui.Text(c, cond(dl.cascadeOpen[id], "▾", "▸")).FontSize(12).TextColor(p.Warning)
			ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(p.Warning).Wrap()
		})
		if summary != "" {
			ui.Text(c, summary).FontSize(12).TextColor(p.Text2).Wrap()
		}
		if !dl.cascadeOpen[id] {
			return
		}
		for _, g := range groupCascade(refs) {
			ui.Column(c.Key(g.kind)).Gap(2).Children(func() {
				ui.Text(c, fmt.Sprintf("%s (%d)", g.kind, len(g.names))).FontSize(12).FontWeight(500).TextColor(p.Text)
				text := strings.Join(g.names[:min(len(g.names), maxCascadeNames)], ", ")
				if more := len(g.names) - maxCascadeNames; more > 0 {
					text += fmt.Sprintf(" +%d more", more)
				}
				ui.Text(c, text).Font(fontMono).FontSize(11).TextColor(p.Text2).Wrap().Selectable()
			})
		}
		if note != "" {
			ui.Text(c, note).FontSize(12).TextColor(p.Text3).Wrap()
		}
	})
}
