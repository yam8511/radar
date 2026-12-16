package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const allContainers = "All containers"

func (a *App) logsTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	lv := d.logs
	if lv == nil {
		return
	}
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Row(c).Shrink(0).Padding(4, 16, 8, 16).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			if d.item.Kind == "Pod" {
				opts := []field.SelectOption{{Value: "", Label: "Default container"}}
				for _, n := range logContainers(d.read.Resource) {
					opts = append(opts, field.SelectOption{Value: n, Label: n})
				}
				chosen := lv.container
				ui.Box(c.Key("log-container")).Width(180).Children(func() {
					if field.Select(c, &chosen, field.SelectProps{Options: opts, Size: theme.Small}).Changed() && chosen != lv.container {
						lv.container = chosen
						a.startLogs()
					}
				})
				prev := lv.previous
				if choice.Checkbox(c.Key("log-previous"), &prev, "Previous", choice.CheckboxProps{}).Changed() {
					lv.previous = prev
					a.startLogs()
				}
			}
			ts := lv.timestamps
			if choice.Checkbox(c.Key("log-ts"), &ts, "Timestamps", choice.CheckboxProps{}).Changed() {
				lv.timestamps = ts
				a.rerenderLogs(lv)
			}
			follow := lv.follow
			if choice.Checkbox(c.Key("log-follow"), &follow, "Follow", choice.CheckboxProps{}).Changed() {
				lv.follow = follow
				if follow {
					lv.code.ScrollTo(lv.code.Buffer.LineCount() - 1)
				}
			}
			ui.Box(c).Grow(1)
			q := lv.query
			ui.Box(c.Key("log-find")).Width(180).Children(func() {
				field.SearchBar(c, &q, field.SearchBarProps{Placeholder: "Find in logs", Size: theme.Small})
			})
			if q != lv.query {
				lv.query = q
				lv.code.Find(q)
			}
			if lv.query != "" {
				n, cur := lv.code.FindMatches()
				ui.Text(c, fmt.Sprintf("%d/%d", cur, n)).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			}
			if lv.streaming {
				if action.ActionIcon(c, lucide.Pause(), action.ActionIconProps{Title: "Stop streaming"}).Clicked() {
					lv.stop()
				}
			} else if action.ActionIcon(c, lucide.Play(), action.ActionIconProps{Title: "Stream again"}).Clicked() {
				a.startLogs()
			}
			if a.SaveText != nil && action.ActionIcon(c, lucide.Download(), action.ActionIconProps{Title: "Save logs"}).Clicked() {
				a.saveLogs(d, lv)
			}
		})
		if lv.err != nil {
			ui.Box(c).Shrink(0).PaddingX(16).PaddingBottom(8).Children(func() {
				feedback.Alert(c, "Logs unavailable", feedback.AlertProps{Type: feedback.Error, Description: lv.err.Error(), Selectable: true})
			})
		} else if lv.notice != "" {
			ui.Box(c).Shrink(0).PaddingX(16).PaddingBottom(8).Children(func() {
				feedback.Alert(c, lv.notice, feedback.AlertProps{Type: feedback.Info})
			})
		}
		if len(lv.entries) == 0 && lv.err == nil {
			ui.Column(c).Grow(1).Center().Children(func() {
				if lv.streaming {
					feedback.Spin(c, feedback.SpinProps{}, nil)
				} else {
					display.Empty(c, display.EmptyProps{Icon: lucide.ScrollText(), Title: "No log lines", Description: lv.ended})
				}
			})
			return
		}
		editor.View(c.Key("log-view"), lv.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
		ui.Row(c).Shrink(0).PaddingX(16).Height(24).Gap(8).AlignItems(ui.Center).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Children(func() {
			ui.Text(c, fmt.Sprintf("%d lines", len(lv.entries)))
			if len(lv.entries) >= maxLogLines {
				ui.Text(c, fmt.Sprintf("(only the last %d are kept)", maxLogLines))
			}
			ui.Box(c).Grow(1)
			switch {
			case lv.streaming:
				ui.Text(c, "Streaming")
			case lv.ended != "":
				ui.Text(c, "Ended: "+lv.ended)
			default:
				ui.Text(c, "Stopped")
			}
		})
	})
}

func (a *App) saveLogs(d *detailState, lv *logView) {
	text := renderLogs(lv.entries, true, d.item.Kind != "Pod")
	name := d.name + ".log"
	save := a.SaveText
	go func() {
		path, err := save(name, text+"\n")
		a.post(func() {
			switch {
			case err != nil:
				a.toast = "Could not save the logs: " + err.Error()
			case path != "":
				a.notice = "Saved " + path
			}
		})
	}()
}

func (a *App) terminalTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	s := d.shell
	if s == nil {
		return
	}
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Row(c).Shrink(0).Padding(4, 16, 8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			opts := []field.SelectOption{{Value: "", Label: "Default container"}}
			for _, n := range execContainers(d.read.Resource) {
				opts = append(opts, field.SelectOption{Value: n, Label: n})
			}
			chosen := s.container
			ui.Box(c.Key("shell-container")).Width(200).Children(func() {
				if field.Select(c, &chosen, field.SelectProps{Options: opts, Size: theme.Small, Disabled: s.connecting}).Changed() && chosen != s.container {
					a.openShell(chosen)
				}
			})
			ui.Box(c).Grow(1)
			if !s.connecting && action.ActionIcon(c, lucide.RotateCcw(), action.ActionIconProps{Title: "Reconnect"}).Clicked() {
				a.openShell(s.container)
			}
		})
		switch {
		case s.connecting:
			ui.Column(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		case s.err != nil:
			ui.Box(c).Padding(0, 16, 16, 16).Children(func() {
				feedback.Alert(c, "Could not open a shell", feedback.AlertProps{Type: feedback.Error, Description: s.err.Error(), Selectable: true})
			})
		default:
			ui.Box(c).Grow(1).Basis(0).MinHeight(0).Padding(0, 8, 8, 8).Children(func() {
				terminal.View(c.Key(fmt.Sprint("shell-", s.gen)), s.term).Fill().AutoFocus().Bind(&s.input)
			})
		}
	})
}

// execContainers lists the containers a shell can run in: running regular
// and ephemeral containers, not init containers that have finished.
func execContainers(pod map[string]any) []string {
	var out []string
	for _, key := range []string{"containers", "ephemeralContainers"} {
		for _, c := range list(pod, "spec", key) {
			if n := str(c, "name"); n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}

func (a *App) portsTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	pv := d.ports
	if pv == nil {
		return
	}
	switch {
	case pv.err != nil:
		ui.Box(c).Padding(16).Children(func() {
			feedback.Alert(c, "Could not read the ports", feedback.AlertProps{Type: feedback.Error, Description: pv.err.Error(), Selectable: true})
		})
		return
	case !pv.loaded:
		ui.Column(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		return
	case len(pv.ports) == 0:
		ui.Column(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Cable(), Title: "No declared ports",
				Description: "This " + d.item.Kind + " declares no ports to forward."})
		})
		return
	}
	ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(8, 16, 24, 16).Gap(4).Children(func() {
			ui.Text(c, "Forwards listen on 127.0.0.1 only, on a free local port.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			for i, p := range pv.ports {
				fwd, running := a.forwardFor(d, p.Port)
				ui.Row(c.Key(i)).Padding(8, 0).Gap(10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
					ui.Text(c, fmt.Sprintf("%d/%s", p.Port, strings.ToLower(firstNonEmpty(p.Protocol, "TCP")))).Bold().Width(90).Shrink(0)
					label := p.Name
					if p.ContainerName != "" {
						label = strings.TrimPrefix(label+" · "+p.ContainerName, " · ")
					}
					ui.Text(c, label).SingleLine().Grow(1).MinWidth(0).TextColor(tk.TextSecondary)
					switch {
					case running && fwd.Status == "error":
						statusTag(c, "Error", ToneUnhealthy)
					case running:
						ui.Text(c, fwd.URL()).Selectable()
						if a.OpenURL != nil && action.ActionIcon(c, lucide.ExternalLink(), action.ActionIconProps{Title: "Open " + fwd.URL()}).Clicked() {
							if err := a.OpenURL(fwd.URL()); err != nil {
								a.toast = "Could not open " + fwd.URL() + ": " + err.Error()
							}
						}
					}
					tcp := p.Protocol == "" || strings.EqualFold(p.Protocol, "TCP")
					switch {
					case pv.busy[p.Port]:
						feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					case !tcp:
						// Kubernetes forwards TCP only.
						ui.Text(c, "TCP only").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
					case running:
						if action.Button(c.Key("stop"), "Stop", action.ButtonProps{Size: theme.Small}).Clicked() {
							a.stopForward(fwd.ID)
						}
					default:
						if action.Button(c.Key("fwd"), "Forward", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Label(fmt.Sprintf("Forward %d", p.Port)).Clicked() {
							a.startForward(p.Port)
						}
					}
				})
			}
		})
	})
}

// forwardsNote is the status bar's count of running forwards.
func forwardsNote(fwds []PortForward) string {
	n := 0
	for _, f := range fwds {
		if f.Status == "running" {
			n++
		}
	}
	switch n {
	case 0:
		return ""
	case 1:
		return "1 port forward"
	}
	return fmt.Sprintf("%d port forwards", n)
}
