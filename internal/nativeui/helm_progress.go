package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/helm"
)

// The progress Helm reports while an upgrade or rollback runs, as the web
// UI's HelmReleaseDrawer shows it (streamHelmProgress and ProgressLog).

// helmStep is one line of the progress log: a phase and what Helm said.
type helmStep struct{ phase, message string }

// helmStream runs one of the -stream routes and calls progress with each step
// Helm reports, on the request's goroutine. what names the operation in the
// error a stream cut short gets.
func (c *Client) helmStream(ctx context.Context, path string, q url.Values, body any, failure, what string, progress func(helmStep)) error {
	var failed error
	done := false
	err := c.stream(ctx, http.MethodPost, path, q, body, func(ev StreamEvent) {
		var e struct {
			Type      string `json:"type"`
			Phase     string `json:"phase"`
			Message   string `json:"message"`
			ErrorCode string `json:"errorCode"`
		}
		if err := json.Unmarshal(ev.Data, &e); err != nil || done {
			return
		}
		switch e.Type {
		case "progress":
			if e.Message != "" {
				progress(helmStep{firstNonEmpty(e.Phase, "progress"), e.Message})
			}
		case "complete":
			done = true
		case "error":
			done, failed = true, &APIError{Status: http.StatusInternalServerError, Message: firstNonEmpty(e.Message, failure), Code: e.ErrorCode}
		}
	})
	switch {
	case err != nil:
		return err
	case failed != nil:
		return failed
	case !done:
		return errors.New(failure + ": stream ended before completion. Radar stopped reporting before the " + what + " finished; check the release before trying again.")
	}
	return nil
}

// HelmUpgradeStream upgrades a release to version, applying values.
func (c *Client) HelmUpgradeStream(ctx context.Context, ns, name, version, repository string, values map[string]any, progress func(helmStep)) error {
	q := url.Values{"version": {version}}
	if repository != "" {
		q.Set("repository", repository)
	}
	return c.helmStream(ctx, helmPath(ns, name)+"/upgrade-stream", q, map[string]any{"values": values}, "Upgrade failed", "upgrade", progress)
}

// HelmSourceUpgradeStream upgrades a release from a source the user chose.
func (c *Client) HelmSourceUpgradeStream(ctx context.Context, ns, name string, values map[string]any, version string, sel helm.SourceUpgradeSelection, progress func(helmStep)) error {
	return c.helmStream(ctx, helmPath(ns, name)+"/source/upgrade-stream", url.Values{"version": {version}},
		map[string]any{"values": values, "sourceUpgrade": sel}, "Upgrade failed", "upgrade", progress)
}

// HelmRollbackStream rolls a release back to revision.
func (c *Client) HelmRollbackStream(ctx context.Context, ns, name string, revision int, progress func(helmStep)) error {
	return c.helmStream(ctx, helmPath(ns, name)+"/rollback-stream", url.Values{"revision": {strconv.Itoa(revision)}}, nil, "Rollback failed", "rollback", progress)
}

// helmProgressLog is ProgressLog: each step's phase as a badge beside its
// message, the last ones in view.
func (a *App) helmProgressLog(c *ui.Context, steps []helmStep, scroll *ui.ScrollState, running bool) {
	if len(steps) == 0 && !running {
		return
	}
	p := a.pal()
	ui.Scroll(c.Key("progress")).TrackScroll(scroll).MaxHeight(192).Shrink(0).Label("Helm progress").Children(func() {
		ui.Column(c).Gap(6).Children(func() {
			if len(steps) == 0 {
				ui.Row(c.Key("starting")).Gap(8).AlignItems(ui.Center).Children(func() {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					ui.Text(c, "Waiting for Helm…").FontSize(12).TextColor(p.Text2)
				})
			}
			for i, s := range steps {
				badge, text := p.Info, p.Text2
				switch s.phase {
				case "error":
					badge, text = p.Error, p.Error
				case "complete":
					badge, text = p.Success, p.Success
				}
				ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Text(c, s.phase).FontSize(12).FontWeight(500).TextColor(badge).Padding(2, 6).Radius(4).Background(badge.Alpha(0.15)).Shrink(0)
					ui.Text(c, s.message).FontSize(12).TextColor(text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0).PaddingY(2)
				})
			}
		})
	})
}
