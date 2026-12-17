package nativeui

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// yamlTab is the YAML, read-only, or being edited and reviewed.
func (a *App) yamlTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	ed := d.edit
	p := a.pal()
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		if ed != nil && ed.review == nil {
			a.follow(ed.assist)
		}
		ui.Row(c).Shrink(0).Padding(4, 16, 8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			switch {
			case ed == nil:
				a.yamlBar(c, p, d)
			case ed.review == nil:
				a.yamlEditBar(c, p, ed)
			default:
				a.yamlReviewBar(c, p, ed)
			}
			if ed != nil && ed.busy {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
		})
		if ed != nil && ed.err != nil {
			ui.Column(c.Key("edit-err")).Shrink(0).PaddingX(16).PaddingBottom(8).Gap(6).Children(func() { a.yamlError(c, p, ed) })
		}
		switch {
		case ed == nil:
			editor.View(c.Key("yaml-view"), d.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
		case ed.review == nil:
			a.editLimits(c, p, d)
			a.yamlErrors(c, p, ed.assist)
			editor.View(c.Key("yaml-edit"), ed.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
		default:
			reviewSummary(c, tk, ed.review)
			if ed.reviewCode != nil {
				editor.View(c.Key("yaml-review"), ed.reviewCode).Grow(1).Basis(0).MinHeight(0).FillWidth()
			}
		}
	})
}

func (a *App) yamlBar(c *ui.Context, p *palette, d *detailState) {
	if isSecret(d.item) {
		if a.secondaryButton(c.Key("plain"), cond(d.plain, "Hide values", "Show values")) {
			a.showPlain(d, !d.plain)
		}
		if !d.plain {
			small(c, "Secret values are hidden here. Show them to edit, copy or save this YAML.", p.Text3)
			return
		}
	}
	if d.item.Kind != "Event" && action.Button(c.Key("edit"), "Edit", action.ButtonProps{Size: theme.Small}).Clicked() {
		a.startEdit()
	}
	ui.Box(c).Grow(1)
	setCopy(c.Key("copy-yaml"), d.code.Buffer.String(), "Copy YAML")
	if a.SaveText != nil && a.iconButton(c.Key("download"), lucide.Download(), "Download YAML", p.Text2) {
		a.downloadYAML(d)
	}
	if d.item.Kind != "Event" && a.iconButton(c.Key("duplicate"), lucide.CopyPlus(), "Duplicate", p.Text2) {
		a.duplicate(d)
	}
}

func (a *App) yamlEditBar(c *ui.Context, p *palette, ed *editState) {
	small(c, "Editing: changes are reviewed by a server dry run before they apply.", p.Text3)
	ui.Box(c).Grow(1)
	choice.Checkbox(c.Key("force-apply"), &ed.force, "Force", choice.CheckboxProps{}).Disabled(ed.busy).Tooltip(
		"Override field ownership (server-side apply).\nOn (default): your edits overwrite fields owned by Helm, Flux, Argo or kubectl, but an active controller may put them back.\nOff: if another manager owns a field you changed, the whole save is rejected and nothing is applied.")
	if action.Button(c.Key("cancel-edit"), "Cancel", action.ButtonProps{Size: theme.Small}).Disabled(ed.busy).Clicked() {
		a.cancelEdit()
	}
	if action.Button(c.Key("review"), cond(ed.busy, "Preparing review…", "Review changes"), action.ButtonProps{Size: theme.Small, Variant: action.Primary}).
		Disabled(ed.busy || len(ed.assist.errors) > 0).Clicked() {
		a.reviewEdit()
	}
}

func (a *App) yamlReviewBar(c *ui.Context, p *palette, ed *editState) {
	small(c, "Review: what the server would store, against what it stores now.", p.Text3)
	ui.Box(c).Grow(1)
	if action.Button(c.Key("apply"), "Apply", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).
		Disabled(ed.busy || ed.code.Buffer.String() != ed.reviewed || !reviewAccepted(ed.review)).Clicked() {
		a.applyEdit()
	}
	if action.Button(c.Key("back"), "Back to editing", action.ButtonProps{Size: theme.Small}).Disabled(ed.busy).Clicked() {
		ed.review, ed.err, ed.moved = nil, nil, false
	}
	if action.Button(c.Key("cancel-edit"), "Cancel", action.ButtonProps{Size: theme.Small}).Disabled(ed.busy).Clicked() {
		a.cancelEdit()
	}
}

func (a *App) yamlError(c *ui.Context, p *palette, ed *editState) {
	title := "Nothing was changed"
	if IsContextChanged(ed.err) {
		title = "The cluster changed since this view loaded"
	}
	summary, details := saveErrorText(ed.err.Error())
	feedback.Alert(c, title, feedback.AlertProps{Type: feedback.Error, Description: cond(ed.details, ed.err.Error(), summary), Selectable: true})
	if details && inlineLink(c.Key("details"), p, cond(ed.details, "Hide details", "Show details")) {
		ed.details = !ed.details
	}
	if ed.moved {
		small(c, "The object changed since your review. This is the review of your edit against it as it is now.", p.Warning)
	}
}

// saveErrorText is the part of an API error that says what to fix, and
// whether it leaves something out (EditableYamlView's formatSaveError).
func saveErrorText(s string) (string, bool) {
	if _, rest, ok := strings.Cut(s, "is invalid:"); ok {
		rest = strings.TrimSpace(rest)
		if target, why, ok := strings.Cut(rest, ": Forbidden:"); ok {
			if i := strings.IndexAny(why, ".{"); i >= 0 {
				why = why[:i]
			}
			return "Cannot update " + strings.TrimSpace(target) + ": " + strings.TrimSpace(why), true
		}
		if i := strings.IndexByte(rest, '{'); i >= 0 {
			rest = rest[:i]
		}
		if rest = strings.TrimSpace(rest); rest != "" {
			return rest, true
		}
	}
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "...", true
	}
	return s, false
}

// editLimits says what the API server won't let an edit of this kind change.
func (a *App) editLimits(c *ui.Context, p *palette, d *detailState) {
	var text, link string
	switch {
	case d.item.Kind == "Pod" && d.item.Group == "":
		text = "Pods have limited editability. Only images, tolerations and the two deadline fields can change; edit the workload that owns the Pod for the rest."
		link = "https://kubernetes.io/docs/concepts/workloads/pods/#pod-update-and-replacement"
	case d.item.Kind == "Job" && d.item.Group == "batch":
		text = "Jobs cannot be modified after creation. Delete and recreate the Job to make changes."
		link = "https://kubernetes.io/docs/concepts/workloads/controllers/job/"
	default:
		return
	}
	ui.Row(c.Key("edit-limits")).Shrink(0).Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.Warning.Alpha(0.1)).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning)
		ui.Text(c, text).FontSize(12).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0)
		if a.OpenURL != nil && inlineLink(c.Key("learn"), p, "Learn more") {
			if err := a.OpenURL(link); err != nil {
				a.toast = "Could not open " + link + ": " + err.Error()
			}
		}
	})
}

func (a *App) showPlain(d *detailState, on bool) {
	d.plain = on
	d.code.Buffer.Set(d.yamlText())
}

func (d *detailState) yamlText() string {
	if !d.plain {
		return ToYAML(d.read.Resource, d.item.Kind)
	}
	text, err := EditableYAML(d.read.Resource, d.item)
	if err != nil {
		return "# " + err.Error()
	}
	return text
}

var notFileName = regexp.MustCompile(`[^a-z0-9._-]+`)

func (a *App) downloadYAML(d *detailState) {
	text, err := EditableYAML(d.read.Resource, d.item)
	if err != nil {
		a.toast = "Could not prepare the YAML: " + err.Error()
		return
	}
	name := notFileName.ReplaceAllString(strings.ToLower(d.item.Kind)+"-"+d.name, "-") + ".yaml"
	save := a.SaveText
	go func() {
		path, err := save(name, text)
		a.post(func() {
			switch {
			case err != nil:
				a.toast = "Could not save the YAML: " + err.Error()
			case path != "":
				a.notice = "Saved " + path
			}
		})
	}()
}

// duplicate opens the create dialog on a copy of the object.
func (a *App) duplicate(d *detailState) {
	text, err := EditableYAML(d.read.Resource, d.item)
	if err != nil {
		a.toast = "Could not prepare the YAML: " + err.Error()
		return
	}
	a.startCreateWith(d.item, text)
	a.creating.copyOf = d.name
}

// refreshEditReview reviews the edit again after a refused write, so the
// review on screen is of the object as it is now. why stays beside it.
func (a *App) refreshEditReview(d *detailState, ed *editState, why error) {
	before := ""
	if len(ed.review.Documents) > 0 {
		before = ed.review.Documents[0].ReviewedResourceVersion
	}
	ed.busy, ed.err = true, why
	text, opts := ed.reviewed, applyOptions{force: ed.reviewedForce}
	go func() {
		p, err := a.client.PreviewYAML(context.Background(), text, opts)
		if err != nil {
			log.Printf("[nativeui] Failed to review the edit of %s %s/%s again: %v", d.item.Kind, d.namespace, d.name, err)
		}
		a.post(func() {
			if d.edit != ed {
				return
			}
			ed.busy = false
			if err != nil {
				return
			}
			ed.takeReview(p, text, opts.force)
			if len(p.Documents) > 0 {
				now := p.Documents[0].ReviewedResourceVersion
				ed.moved = now != "" && before != "" && now != before
			}
		})
	}()
}

func (ed *editState) takeReview(p Preview, text string, force bool) {
	ed.review, ed.reviewed, ed.reviewedForce, ed.reviewCode, ed.moved = &p, text, force, nil, false
	if len(p.Documents) > 0 {
		doc := p.Documents[0]
		ed.reviewCode = &editor.State{Buffer: yamlBuffer(doc.PredictedYAML), ReadOnly: true, DiffBase: yamlBuffer(doc.BaselineYAML)}
	}
}

// objectLink is the address of an object in the web UI this program serves.
func (a *App) objectLink(d *detailState) string {
	name := d.name
	if d.namespace != "" {
		name = d.namespace + "/" + d.name
	}
	q := url.Values{"resource": {name}}
	if d.item.Group != "" {
		q.Set("apiGroup", d.item.Group)
	}
	return fmt.Sprintf("http://%s/resources/%s?%s", a.client.host, d.item.Resource, q.Encode())
}

func (a *App) shareLink(c *ui.Context, d *detailState) {
	if !a.webServed {
		return
	}
	p := a.pal()
	if a.iconButton(c.Key("share"), lucide.Link(), "Copy link: opens this in a browser on this computer, while Radar runs", p.Text2) {
		c.WriteClipboard(a.objectLink(d))
		a.notice = "Link copied. It works on this computer only, while Radar runs."
	}
}
