package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) createView(c *ui.Context, tk *theme.Tokens) {
	d := a.creating
	if d == nil {
		return
	}
	p := a.pal()
	title := "Create " + d.item.Kind
	if d.copyOf != "" {
		title = "Duplicate " + d.item.Kind + " " + d.copyOf
	}
	if d.title != "" {
		title = d.title
	}
	if d.review == nil {
		a.follow(d.assist)
	}
	open := overlayDialog(c.Key("create-dialog"), p, title, cond[float32](d.review != nil, 1100, 760), func(_ ui.Element, close func()) {
		ui.Row(c).Padding(14, 20).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1)
			if dialogClose(c) && !d.busy {
				close()
			}
		})
		_, h := c.Size()
		room := max(h-300, 200)
		ui.Column(c).Padding(12, 20).Gap(10).Shrink(1).MinHeight(0).Children(func() {
			a.createErrors(c, d)
			if d.review != nil {
				a.createReview(c, p, tk, d, min(room, 460))
				return
			}
			a.createEditor(c, p, d, min(room, 520))
		})
		ui.Row(c).Padding(12, 20).Gap(8).AlignItems(ui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			if d.review != nil {
				if a.settingsButton(c.Key("back"), "Back to editing", setSecondary, d.busy) {
					d.review, d.err = nil, nil
					return
				}
				ui.Box(c).Grow(1)
				if d.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if a.settingsButton(c.Key("apply"), cond(d.reviewedOpts.create, "Create reviewed resources", "Apply reviewed changes"), setBrand, d.busy || !reviewAccepted(d.review)) {
					a.applyCreate(d)
				}
				return
			}
			if d.back != nil && a.settingsButton(c.Key("guide"), d.backLabel, setSecondary, d.busy) {
				a.creating = nil
				d.back(d.code.Buffer.String())
				return
			}
			modes := []struct {
				label, tip string
				create     bool
			}{{"Apply", "Create the objects, or update the ones that exist", false}, {"Create", "Create the objects; fail when one exists", true}}
			if d.locked {
				modes = nil
			}
			for _, m := range modes {
				if modeButton(c.Key(m.label), p, m.label, d.opts.create == m.create).Tooltip(m.tip).Clicked() {
					d.opts.create = m.create
				}
			}
			if !d.opts.create {
				choice.Checkbox(c.Key("force"), &d.opts.force, "Force", choice.CheckboxProps{}).Tooltip("Take over fields that another tool, such as Helm or a controller, manages")
			}
			ui.Box(c).Grow(1)
			if d.busy {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, d.busy) {
				close()
			}
			if a.settingsButton(c.Key("review"), "Review", setBrand, d.busy || d.pending != nil || len(d.assist.errors) > 0) {
				a.reviewCreate(d)
			}
		})
	})
	if !open && !d.busy && a.creating == d {
		a.creating = nil
	}
}

// modeButton is one of a few choices beside each other.
func modeButton(c *ui.Context, p *palette, label string, on bool) ui.Element {
	b := ui.ButtonBase(c).Label(label).Padding(4, 10).Radius(6).Cursor(ui.CursorPointer).AccessSelected(on).Shrink(0)
	if on {
		b.Background(p.SelectionStrong)
	}
	return b.Children(func() { small(c, label, cond(on, p.AccentText, p.Text2)) })
}

func (a *App) createErrors(c *ui.Context, d *createDialog) {
	if d.err != nil {
		title := "Nothing was changed"
		switch {
		case len(d.partial) > 0:
			title = "Not everything was written"
		case IsContextChanged(d.err):
			title = "The cluster changed since this review"
		}
		ui.Box(c.Key("err")).Shrink(0).Children(func() {
			feedback.Alert(c, title, feedback.AlertProps{Type: feedback.Error, Description: d.err.Error(), Selectable: true})
		})
	}
	if len(d.partial) == 0 {
		return
	}
	names := make([]string, len(d.partial))
	for i, r := range d.partial {
		names[i] = r.Kind + " " + strings.TrimPrefix(r.Namespace+"/"+r.Name, "/")
	}
	ui.Box(c.Key("partial")).Shrink(0).Children(func() {
		feedback.Alert(c, "Already created: "+strings.Join(names, ", "), feedback.AlertProps{Type: feedback.Warning,
			Description: "Fix the document that failed, then apply: the ones that exist are updated, not created again."})
	})
}

func (a *App) createEditor(c *ui.Context, p *palette, d *createDialog, height float32) {
	if a.OpenText != nil {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if a.settingsButton(c.Key("import"), "Import YAML file", setSecondary, d.busy) {
				a.importYAML(d)
			}
			if d.file != "" {
				small(c, d.file, p.Text3)
			}
		})
	}
	if f := d.pending; f != nil {
		ui.Row(c.Key("replace")).Gap(8).Padding(8, 12).Radius(8).AlignItems(ui.Center).Shrink(0).Background(p.Warning.Alpha(0.1)).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning)
			ui.Text(c, "Replace what you typed with "+f.name+"?").FontSize(13).TextColor(p.Text).Wrap().Grow(1).MinWidth(0)
			if a.settingsButton(c.Key("keep"), "Keep mine", setSecondary, false) {
				d.pending = nil
			}
			if a.settingsButton(c.Key("take"), "Replace", setBrand, false) {
				a.takeFile(d, f)
			}
		})
	}
	if d.copyOf != "" {
		small(c, "Change the name or the namespace: this is a copy of "+d.copyOf+".", p.Text2)
	}
	a.yamlErrors(c, p, d.assist)
	ui.Box(c).Height(height).Shrink(1).MinHeight(120).Radius(8).Border(1, p.Border).Clip().Children(func() {
		editor.View(c.Key("create-yaml"), d.code).Fill()
	})
	small(c, "The server checks the YAML in a dry run before anything is written.", p.Text3)
}

func (a *App) createReview(c *ui.Context, p *palette, tk *theme.Tokens, d *createDialog, height float32) {
	docs := d.review.Documents
	ui.Scroll(c).MaxHeight(180).Shrink(0).Children(func() { reviewSummary(c, tk, d.review) })
	if d.review.NonAtomic && len(docs) > 1 {
		small(c, "The documents are written one after another: when one fails, the ones before it stay.", p.Text3)
	}
	if len(docs) > 1 {
		ui.Row(c).Gap(4).Wrap().Shrink(0).Children(func() {
			for i, doc := range docs {
				label := firstNonEmpty(strings.TrimSpace(doc.Kind+" "+doc.Name), fmt.Sprintf("Document %d", i+1))
				if modeButton(c.Key(i), p, label, i == d.at).Clicked() {
					d.at = i
				}
			}
		})
	}
	if d.at < len(d.docs) && docs[d.at].PredictedYAML != "" {
		ui.Box(c).Height(height).Shrink(1).MinHeight(120).Radius(8).Border(1, p.Border).Clip().Children(func() {
			editor.View(c.Key(fmt.Sprintf("doc-%d", d.at)), d.docs[d.at]).Fill()
		})
	}
}
