package nativeui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	ra "github.com/skyhook-io/radar/pkg/resourceactions"
)

// The reviewed resource-actions API: a preview names what changes and binds
// the write to the object as previewed, and the execute is refused when the
// object changed since.
func reviewedPath(id ra.ActionID, stage string) string {
	parts := strings.SplitN(string(id), "/", 3)
	if len(parts) != 3 {
		return "/resource-actions/" + url.PathEscape(string(id)) + "/" + stage
	}
	return "/resource-actions/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/" + url.PathEscape(parts[2]) + "/" + stage
}

func (c *Client) PreviewAction(ctx context.Context, id ra.ActionID, target ra.TargetRef, params json.RawMessage) (ra.PreviewResponse, error) {
	var out ra.PreviewResponse
	err := c.send(ctx, http.MethodPost, reviewedPath(id, "preview"), nil, ra.PreviewRequest{Target: target, Parameters: params}, &out)
	return out, err
}

func (c *Client) ExecuteAction(ctx context.Context, id ra.ActionID, target ra.TargetRef, params json.RawMessage, from ra.FromPreview) (ra.ExecuteResponse, error) {
	var out ra.ExecuteResponse
	execID := make([]byte, 16)
	if _, err := rand.Read(execID); err != nil {
		return out, err
	}
	err := c.send(ctx, http.MethodPost, reviewedPath(id, "execute"), nil, ra.ExecuteRequest{
		Target: target, Parameters: params, ExecutionID: hex.EncodeToString(execID), FromPreview: &from,
	}, &out)
	return out, err
}

// reviewedDialog is a reviewed action under review: the parameters chosen,
// and the preview that answers them.
type reviewedDialog struct {
	id      ra.ActionID
	target  ra.TargetRef
	title   string
	confirm string
	effect  string // what the action does, shown before a preview answers
	danger  bool
	success string
	note    string // always shown under the review
	fixed   json.RawMessage
	report  func(ra.ExecuteResponse) string

	scale        bool
	baseline     int64
	replicasText string
	blocked      string // why the action cannot run on this object

	preview    *ra.PreviewResponse
	previewFor string
	previewErr error
	previewing bool
	gen        int
}

func (r *reviewedDialog) params() (json.RawMessage, string, bool) {
	if !r.scale {
		return r.fixed, "", true
	}
	n, err := strconv.ParseInt(strings.TrimSpace(r.replicasText), 10, 64)
	if err != nil || n < 0 || n > 10000 {
		return nil, "", false
	}
	return json.RawMessage(fmt.Sprintf(`{"replicas":%d}`, n)), strconv.FormatInt(n, 10), true
}

func (r *reviewedDialog) replicas() int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(r.replicasText), 10, 64)
	return n
}

// openReviewed shows the review of one reviewed action; the preview is
// asked for as soon as its parameters are complete.
func (a *App) openReviewed(r *reviewedDialog, kind, group string) {
	a.dlg = &actionDialog{
		verb: string(r.id), item: KindItem{Kind: kind, Group: group},
		namespace: r.target.Namespace, name: r.target.Name, open: true, reviewed: r,
	}
}

func (a *App) previewReviewed(dl *actionDialog) {
	r := dl.reviewed
	params, key, ok := r.params()
	if !ok || r.blocked != "" || (r.scale && r.replicas() == r.baseline) {
		r.preview, r.previewFor, r.previewErr = nil, key, nil
		return
	}
	if r.previewFor == key && (r.preview != nil || r.previewErr != nil || r.previewing) {
		return
	}
	r.gen++
	gen := r.gen
	r.previewFor, r.previewing, r.preview, r.previewErr = key, true, nil, nil
	go func() {
		p, err := a.client.PreviewAction(context.Background(), r.id, r.target, params)
		a.post(func() {
			if gen != r.gen {
				return
			}
			r.previewing = false
			if err != nil {
				log.Printf("[nativeui] Preview of %s on %s/%s failed: %v", r.id, r.target.Namespace, r.target.Name, err)
				r.previewErr = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			r.preview = &p
		})
	}()
}

func reviewedReady(dl *actionDialog) bool {
	r := dl.reviewed
	_, key, ok := r.params()
	return ok && r.blocked == "" && r.preview != nil && r.previewFor == key && !r.previewing
}

func (a *App) performReviewed(ctx context.Context, dl *actionDialog) (string, error) {
	r := dl.reviewed
	params, _, _ := r.params()
	res, err := a.client.ExecuteAction(ctx, r.id, r.target, params, r.preview.FromPreview)
	if err != nil {
		// A preview is single-use evidence: after a refusal the user reviews again.
		r.preview, r.previewFor = nil, ""
		return "", err
	}
	if res.Outcome == ra.OutcomeNoop {
		return "Nothing changed: " + r.title + " was already done.", nil
	}
	if r.report != nil {
		return r.report(res), nil
	}
	if r.scale && r.replicas() == 0 && r.success != "" {
		return r.success, nil
	}
	if !r.scale && r.success != "" {
		return r.success, nil
	}
	return r.title + ": done.", nil
}

func (a *App) reviewedBody(c *ui.Context, tk *theme.Tokens, dl *actionDialog) {
	r := dl.reviewed
	p := a.pal()
	say := func(s string) { ui.Text(c, s).TextColor(tk.TextSecondary).Wrap() }
	if r.blocked != "" {
		feedback.Alert(c, "This action is not available", feedback.AlertProps{Type: feedback.Warning, Description: r.blocked})
		return
	}
	if r.scale {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Replicas")
			ui.Box(c.Key("replicas")).Width(140).Children(func() {
				field.Input(c, &r.replicasText, field.InputProps{}).Label("Replicas")
			})
			ui.Text(c, fmt.Sprintf("Current: %d", r.baseline)).FontSize(12).TextColor(p.Text3)
		})
	}
	a.previewReviewed(dl)
	_, _, ok := r.params()
	switch {
	case r.scale && !ok:
		say("Enter a replica count from 0 to 10000.")
	case r.scale && r.replicas() == r.baseline:
		say("Choose a different replica count.")
	case r.previewing:
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			ui.Text(c, "Reviewing what changes…").TextColor(p.Text2)
		})
	case r.previewErr != nil:
		feedback.Alert(c, "Could not review this action", feedback.AlertProps{Type: feedback.Error, Description: r.previewErr.Error(), Selectable: true})
	case r.preview != nil:
		reviewedPreview(c, p, r.preview)
	default:
		say(r.effect)
	}
	if r.preview != nil && r.effect != "" && !r.scale {
		say(r.effect)
	}
	if r.note != "" {
		setHint(c, p, r.note)
	}
	if r.scale && ok && r.replicas() == 0 {
		feedback.Alert(c, "Scaling to 0 stops every Pod", feedback.AlertProps{Type: feedback.Warning})
	}
}

func reviewedPreview(c *ui.Context, p *palette, pr *ra.PreviewResponse) {
	if pr.Summary != "" {
		ui.Text(c, pr.Summary).TextColor(p.Text).Wrap().Selectable()
	}
	for i, ch := range pr.Changes {
		ui.Column(c.Key(fmt.Sprintf("change-%d", i))).Gap(4).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
			name := ch.Object.Kind + " " + strings.TrimPrefix(ch.Object.Namespace+"/"+ch.Object.Name, "/")
			ui.Text(c, string(ch.ChangeType)+" · "+name).FontSize(12).FontWeight(500).TextColor(p.Text2)
			for j, d := range ch.Deltas {
				ui.Row(c.Key(j)).Gap(6).Children(func() {
					ui.Text(c, d.Path).Font(fontMono).FontSize(12).TextColor(p.Text3)
					ui.Text(c, deltaValue(d.Before)+" → "+deltaValue(d.After)).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap()
				})
			}
		})
	}
	for i, w := range pr.Warnings {
		ui.Box(c.Key(fmt.Sprintf("warn-%d", i))).Children(func() {
			feedback.Alert(c, w.Message, feedback.AlertProps{Type: feedback.Warning})
		})
	}
	if pr.PreviewedAs.User != "" {
		ui.Text(c, "Reviewed as "+pr.PreviewedAs.User).FontSize(12).TextColor(p.Text3)
	}
}

func deltaValue(v any) string {
	if v == nil {
		return "unset"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
