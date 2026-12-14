package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const pageGitea = "page:gitea"

// sourceSection shows what the workload's images were built from and, with
// Gitea set up, the Gitea Actions runs that built each commit.
func (a *App) sourceSection(c *ui.Context, tk *theme.Tokens, d *detailState) {
	v := d.source
	if !hasSource(d.item) || v == nil {
		return
	}
	ui.Column(c.Key("source")).Gap(8).Children(func() {
		ui.Text(c, "Source").Bold().TextColor(tk.TextSecondary).FontSize(tk.FontSizeSM)
		switch {
		case !v.loaded:
			ui.Row(c).Children(func() { feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil) })
			return
		case v.err != nil:
			ui.Text(c, "Radar could not read this workload's source: "+v.err.Error()).TextColor(tk.TextTertiary).FontSize(tk.FontSizeSM).Selectable()
			return
		case len(v.rows) == 0:
			ui.Text(c, "No running Pods to read the images of.").TextColor(tk.TextTertiary).FontSize(tk.FontSizeSM)
			return
		}
		for i, r := range v.rows {
			ui.Column(c.Key(fmt.Sprint("src#", i))).Gap(6).Padding(10, 12).Radius(tk.BorderRadius).Background(tk.FillQuaternary).Children(func() {
				a.sourceRowView(c, tk, r)
			})
		}
		if a.gitea != nil && a.gitea.loaded && a.gitea.conn.Available && len(a.gitea.conn.Servers) == 0 {
			if ui.ButtonBase(c.Key("setup")).Label("Set up Gitea to see the runs that built these commits").Row().AlignSelf(ui.Start).Children(func() {
				ui.Text(c, "Set up Gitea to see the runs that built these commits").TextColor(tk.Primary).FontSize(tk.FontSizeSM)
			}).Clicked() {
				a.showPage(pageGitea)
			}
		}
	})
}

func (a *App) sourceRowView(c *ui.Context, tk *theme.Tokens, r *sourceRow) {
	ui.Text(c, strings.Join(r.containers, ", ")).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine()
	if r.unknown != "" {
		ui.Text(c, unknownSourceText(r.unknown)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		return
	}
	repoLabel, repoURL, commitURL := r.repository, "", ""
	if r.runs != nil && r.runsErr == nil {
		repoLabel, repoURL, commitURL = r.runs.Owner+"/"+r.runs.Repo, r.runs.RepoURL, r.runs.CommitURL
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Icon(c, lucide.GitBranch()).FontSize(14).TextColor(tk.TextTertiary)
		a.linkText(c.Key("repo"), tk, repoLabel, repoURL)
		ui.Icon(c, lucide.GitCommitHorizontal()).FontSize(14).TextColor(tk.TextTertiary)
		a.linkText(c.Key("commit"), tk, shortSHA(r.revision), commitURL).Font("monospace")
	})
	switch {
	case !a.giteaReady():
	case !r.runsLoaded:
		ui.Row(c).Children(func() { feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil) })
	case r.runsErr != nil:
		msg := r.runsErr.Error()
		if errorCode(r.runsErr) == "notConfigured" {
			msg = "No saved Gitea server serves this repository. Add the address it records as an alias in Gitea Actions."
		}
		ui.Text(c, msg).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Selectable()
	case len(r.runs.Runs) == 0:
		ui.Text(c, "No Gitea Actions run built this commit.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	default:
		for i, run := range r.runs.Runs {
			ui.Row(c.Key(fmt.Sprint("run#", i))).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
				statusTag(c, runState(run), runTone(run))
				a.linkText(c.Key("link"), tk, runLabel(run), run.URL).Grow(1)
				if when := runWhen(run, time.Now()); when != "" {
					ui.Text(c, when).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).Shrink(0)
				}
				if run.Finished() && action.Button(c.Key("rerun"), "Re-run", action.ButtonProps{Size: theme.Small}).Clicked() {
					a.rerun = &rerunState{open: true, row: r, run: run}
				}
			})
		}
	}
}

// linkText is a label that opens url in the browser, or plain text without one.
func (a *App) linkText(c *ui.Context, tk *theme.Tokens, label, url string) ui.Element {
	if url == "" || a.OpenURL == nil {
		return ui.Text(c, label).FontSize(tk.FontSizeSM).Selectable().SingleLine().TruncateMiddle().MinWidth(0)
	}
	el := ui.ButtonBase(c).Label(label).Row().MinWidth(0).Children(func() {
		ui.Text(c, label).FontSize(tk.FontSizeSM).TextColor(tk.Primary).SingleLine().TruncateMiddle()
	})
	if el.Clicked() {
		if err := a.OpenURL(url); err != nil {
			a.toast = "Could not open " + url + ": " + err.Error()
		}
	}
	return el
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func runLabel(r GiteaRun) string {
	label := fmt.Sprintf("#%d %s", r.RunNumber, r.Workflow)
	if r.Attempt > 1 {
		label += fmt.Sprintf(" · attempt %d", r.Attempt)
	}
	if r.Title != "" {
		label += " · " + r.Title
	}
	return label
}

func runState(r GiteaRun) string {
	if r.Finished() && r.Conclusion != "" {
		return r.Conclusion
	}
	return r.Status
}

func runTone(r GiteaRun) Tone {
	switch runState(r) {
	case "success":
		return ToneHealthy
	case "failure", "cancelled":
		return ToneUnhealthy
	case "skipped":
		return ToneNeutral
	}
	return ToneDegraded
}

func runWhen(r GiteaRun, now time.Time) string {
	for _, s := range []string{r.CompletedAt, r.StartedAt} {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return ago(t)
		}
	}
	return ""
}

func (a *App) rerunDialog(c *ui.Context, tk *theme.Tokens) {
	rs := a.rerun
	if rs == nil {
		return
	}
	ui.Modal(c.Key("gitea-rerun"), &rs.open, func() {
		ui.Column(c).Width(480).Gap(14).Children(func() {
			ui.Text(c, fmt.Sprintf("Run #%d %s again?", rs.run.RunNumber, rs.run.Workflow)).Bold().FontSize(tk.FontSizeLG)
			repo := rs.row.repository
			if rs.row.runs != nil {
				repo = rs.row.runs.Owner + "/" + rs.row.runs.Repo
			}
			ui.Text(c, fmt.Sprintf("Gitea runs the whole workflow again for commit %s of %s, including any step that deploys. It does not pick up commits made since.", shortSHA(rs.row.revision), repo)).
				TextColor(tk.TextSecondary)
			if rs.err != nil {
				feedback.Alert(c, "The run was not started", feedback.AlertProps{Type: feedback.Error, Description: rs.err.Error(), Selectable: true})
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if rs.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if action.Button(c.Key("cancel"), "Cancel", action.ButtonProps{}).Clicked() && !rs.busy {
					rs.open = false
				}
				if action.Button(c.Key("confirm"), "Run again", action.ButtonProps{Variant: action.Primary}).Disabled(rs.busy).Clicked() {
					a.runRerun()
				}
			})
		})
	})
	if !rs.open && !rs.busy && a.rerun == rs {
		a.rerun = nil
	}
}

func (a *App) giteaPage(c *ui.Context, tk *theme.Tokens) {
	g := a.gitea
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		pageHeader(c, tk, "Gitea Actions", "Show the run that built each workload's commit, and run it again", g == nil || !g.loaded, nil)
		if g == nil || !g.loaded {
			return
		}
		if g.err != nil {
			feedback.Alert(c, "Could not read the Gitea settings", feedback.AlertProps{Type: feedback.Error, Description: g.err.Error(), Selectable: true})
			return
		}
		if !g.conn.Available {
			feedback.Alert(c, "Gitea Actions are off in this Radar", feedback.AlertProps{Type: feedback.Info, Variant: feedback.Outlined, Description: g.conn.Reason})
			return
		}
		ui.Scroll(c.Key("gitea-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Gap(12).MaxWidth(760).Children(func() {
				ui.Text(c, "Radar reads each token from its file on every call, and saves only the file's path. "+
					"Aliases are other addresses your images record as their source, such as the in-cluster address CI cloned from.").
					TextColor(tk.TextSecondary).FontSize(tk.FontSizeSM)
				for i := range g.editing {
					a.giteaServerForm(c.Key(fmt.Sprint("server#", i)), tk, g, i)
				}
				if len(g.editing) == 0 {
					display.Empty(c, display.EmptyProps{Icon: lucide.Workflow(), Title: "No Gitea server", Description: "Add the Gitea server your images are built on."})
				}
				if g.saveErr != nil {
					feedback.Alert(c, "Not saved", feedback.AlertProps{Type: feedback.Error, Description: g.saveErr.Error(), Selectable: true})
				}
				if g.saved {
					feedback.Alert(c, "Saved. Radar reached every server with its token.", feedback.AlertProps{Type: feedback.Success, Variant: feedback.Outlined})
				}
				ui.Row(c).Gap(8).Children(func() {
					if action.Button(c.Key("add"), "Add server", action.ButtonProps{}).Clicked() && len(g.editing) < 16 {
						g.editing = append(g.editing, giteaDraft{})
						g.saved = false
					}
					ui.Box(c).Grow(1)
					if g.saving {
						feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					}
					if action.Button(c.Key("discard"), "Discard", action.ButtonProps{}).Disabled(g.saving).Clicked() {
						g.editing, g.saveErr, g.saved = draftsOf(g.conn), nil, false
					}
					if action.Button(c.Key("save"), "Save", action.ButtonProps{Variant: action.Primary}).Disabled(g.saving).Clicked() {
						a.saveGitea()
					}
				})
			})
		})
	})
}

func (a *App) giteaServerForm(c *ui.Context, tk *theme.Tokens, g *giteaState, i int) {
	d := &g.editing[i]
	ui.Column(c).Gap(8).Padding(12).Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).Background(tk.BgContainer).Children(func() {
		row := func(label string, body func()) {
			ui.Row(c.Key(label)).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).Width(110).Shrink(0).TextColor(tk.TextSecondary)
				ui.Box(c).Grow(1).MinWidth(0).Children(body)
			})
		}
		row("URL", func() {
			if field.Input(c, &d.url, field.InputProps{Placeholder: "https://gitea.example.com", Size: theme.Small}).Changed() {
				g.saved = false
			}
		})
		row("Token file", func() {
			if field.Input(c, &d.tokenFile, field.InputProps{Placeholder: "~/.radar/gitea-token", Size: theme.Small}).Changed() {
				g.saved = false
			}
		})
		if d.tokenError != "" {
			ui.Text(c, d.tokenError).FontSize(tk.FontSizeSM).TextColor(tk.Error).Selectable()
		}
		ui.Row(c.Key("aliases")).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Text(c, "Aliases").Width(110).Shrink(0).TextColor(tk.TextSecondary)
			ui.Box(c).Grow(1).MinWidth(0).Children(func() {
				if field.TextArea(c, &d.aliases, field.TextAreaProps{Placeholder: "One per line, e.g. http://gitea.gitea.svc:3000", MinRows: 2}).Changed() {
					g.saved = false
				}
			})
		})
		ui.Row(c).Justify(ui.End).Children(func() {
			if action.Button(c.Key("remove"), "Remove", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
				g.editing = append(g.editing[:i:i], g.editing[i+1:]...)
				g.saved = false
			}
		})
	})
}
