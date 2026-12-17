package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

type connectionScreen int

// What takes the place of the pages while there is no cluster to show.
const (
	screenNone connectionScreen = iota
	screenSwitching
	screenSwitchHidden
	screenConnecting
	screenDisconnected
	screenRefused
)

func (a *App) connectionScreen() connectionScreen {
	switch {
	case a.switching():
		return cond(a.sw.hidden, screenSwitchHidden, screenSwitching)
	case a.sw.refused != nil:
		return screenRefused
	case a.conn.State == "connected", a.firstSync():
		return screenNone
	case a.conn.State == "disconnected":
		return screenDisconnected
	}
	return screenConnecting
}

func (a *App) connectionPane(c *ui.Context, screen connectionScreen) {
	p := a.pal()
	switch screen {
	case screenSwitching:
		a.switchingPane(c, p)
	case screenSwitchHidden:
		text := "The switch is still running. Resources will appear when the cluster is ready."
		if a.sw.op != nil && a.sw.op.Phase == "stopping" {
			text = "Stopping the switch…"
		}
		ui.Column(c.Key("switch-hidden")).Fill().Center().Padding(32).Children(func() {
			ui.Text(c, text).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center)
		})
	case screenConnecting:
		a.loaderPane(c, p, "Connecting to cluster", func() {
			if a.conn.Context != "" {
				ui.Text(c.Key("context"), a.conn.Context).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center)
			}
			progress := a.conn.Progress
			if a.connErr != nil {
				progress = a.connErr.Error()
			}
			if progress != "" {
				ui.Text(c.Key("progress"), progress).FontSize(12).TextColor(p.Text3).Wrap().TextAlign(ui.Center).MarginTop(8)
			}
		})
	case screenDisconnected:
		a.disconnectedPane(c, p)
	case screenRefused:
		r := a.sw.refused
		f := connectionFailure{context: r.context, err: r.err, errType: r.errType, refused: true, busy: a.sw.checking,
			backLabel: "connection status", back: func() { a.sw.refused = nil }, retry: func() { a.switchContext(r.context) }}
		if a.context != "" {
			f.backLabel = a.clusterOf(a.context).cluster
		}
		a.connectionErrorPane(c, p, f)
	}
}

func (a *App) loaderPane(c *ui.Context, p *palette, label string, body func()) {
	ui.Column(c.Key("loader")).Fill().Center().Padding(32).Children(func() {
		ui.Image(c, radarIcon).Size(44, 44)
		ui.Row(c).Gap(10).AlignItems(ui.Center).MarginTop(12).Children(func() {
			feedback.Spin(c, feedback.SpinProps{}, nil)
			ui.Text(c, label).FontSize(17).FontWeight(600).TextColor(p.Text)
		})
		ui.Column(c).MaxWidth(480).Gap(4).MarginTop(6).AlignItems(ui.Center).Children(body)
	})
}

func (a *App) switchingPane(c *ui.Context, p *palette) {
	s := &a.sw
	stopping := s.op != nil && s.op.Phase == "stopping"
	a.loaderPane(c, p, cond(stopping, "Stopping switch", "Switching context"), func() {
		n := a.clusterOf(a.switchTarget())
		ui.Row(c.Key("target")).Gap(6).AlignItems(ui.Center).Children(func() {
			if n.provider != "" {
				ui.Text(c, n.provider).FontSize(12).FontWeight(500).TextColor(p.Info).SingleLine()
				for _, v := range []string{n.account, n.region} {
					if v != "" {
						ui.Text(c, "• "+v).FontSize(12).TextColor(p.Text3).SingleLine()
					}
				}
				ui.Text(c, "•").FontSize(12).TextColor(p.Text3)
			}
			ui.Text(c, n.cluster).FontSize(12).FontWeight(500).TextColor(p.Text2).SingleLine()
		})
		op := s.op
		if !op.running() {
			return
		}
		if op.Progress != "" {
			ui.Text(c.Key("progress"), op.Progress).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MarginTop(8)
		}
		line := "Elapsed " + elapsedText(time.Since(op.StartedAt))
		seconds := func(n float64) string { return elapsedText(time.Duration(n * float64(time.Second))) }
		if op.Phase == "preflight" && op.PreflightTimeoutSeconds > 0 {
			line += " · Connectivity check limit " + seconds(op.PreflightTimeoutSeconds)
		} else if op.Phase == "switching" && a.conn.Context == op.Target && a.conn.SyncStatus != nil && a.conn.SyncStatus.Phase == "syncing_critical" {
			line += " · Initial workload sync limit " + seconds(op.SyncTimeoutSeconds)
		}
		ui.Text(c.Key("elapsed"), line).FontSize(12).TextColor(p.Text3).MarginTop(8)
		if op.CanStop && op.Phase != "preflight" {
			ui.Text(c.Key("closed"), "The previous connection is closed. Stop to choose a cluster.").FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center)
		}
		ui.Row(c.Key("actions")).Gap(8).MarginTop(8).AlignItems(ui.Center).Children(func() {
			if op.Phase == "preflight" {
				if a.settingsButton(c.Key("cancel"), "Cancel switch", setSecondary, s.ending) {
					a.endSwitch("cancelSwitch")
				}
				return
			}
			if op.CanStop && a.settingsButton(c.Key("stop"), "Stop switch", setSecondary, s.ending) {
				a.endSwitch("stopSwitch")
			}
			hide := ui.ButtonBase(c.Key("hide")).Label("Hide progress").Padding(6, 12).Radius(6).Cursor(ui.CursorPointer)
			hide.Children(func() { ui.Text(c, "Hide progress").FontSize(12).TextColor(cond(hide.Hovered(), p.Text, p.Text2)) })
			if hide.Clicked() {
				s.hidden = true
			}
		})
		if s.endErr != "" {
			ui.Text(c.Key("error"), s.endErr).FontSize(12).TextColor(p.Error).Wrap().TextAlign(ui.Center)
		}
	})
}

// connectionFailure is what an error screen is about: the connection that was
// lost, or a cluster a switch could not reach.
type connectionFailure struct {
	context, clusterName, err, errType, since string

	refused   bool // the window is still on the cluster it had
	busy      bool
	backLabel string
	back      func()
	retry     func()
}

func (a *App) disconnectedPane(c *ui.Context, p *palette) {
	s, last := a.conn, a.sw.last
	f := connectionFailure{context: s.Context, clusterName: s.ClusterName, err: s.Error, errType: s.ErrorType, since: outageSince(s.DisconnectedAt, time.Now()),
		busy: a.retry.busy, retry: func() { a.retryConnection(false) }}
	// A stopped switch closed the old connection, so going back is offered
	// even where the window still names that cluster.
	if _, ok := a.contextInfo(last); ok && (last != s.Context || s.ErrorType == errSwitchStopped) {
		f.backLabel = a.clusterOf(last).cluster
		f.back = func() { a.switchContext(last) }
	}
	switch s.ErrorType {
	case errSwitchStopped:
		ui.Column(c.Key("stopped")).Fill().Center().Gap(12).Padding(32).Children(func() {
			ui.Text(c, "Cluster switch stopped").FontSize(20).FontWeight(600).TextColor(p.Text)
			ui.Text(c, "The previous connection was closed. Choose a cluster to reconnect.").FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center)
			ui.Row(c).Gap(12).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				a.contextChip(c, p, "Choose a cluster")
				if f.back != nil && a.screenButton(c.Key("back"), p, "Reconnect to "+f.backLabel, nil, false, a.sw.checking) {
					f.back()
				}
			})
		})
	case "settings":
		// Settings are read when Radar starts: nothing here can clear it.
		ui.Scroll(c.Key("settings-error")).Fill().Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(48, 32).Children(func() {
				errorMark(c, p)
				ui.Text(c, "Settings Need a Change").FontSize(20).FontWeight(600).TextColor(p.Text).MarginTop(16).MarginBottom(24)
				ui.Column(c).FillWidth().MaxWidth(576).Padding(16).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
					ui.Text(c, s.Error).FontSize(14).TextColor(p.Text2).Wrap().Selectable()
				})
			})
		})
	default:
		a.connectionErrorPane(c, p, f)
	}
}

func errorMark(c *ui.Context, p *palette) {
	ui.Box(c).Size(56, 56).Radius(28).Center().Background(p.Error.Alpha(0.1)).Children(func() {
		ui.Icon(c, lucide.ServerOff()).FontSize(32).TextColor(p.Error)
	})
}

// contextChip opens the clusters from a screen about one that failed.
func (a *App) contextChip(c *ui.Context, p *palette, text string) {
	b := cellButton(c.Key("choose"), p, text, a.contextsLocked()).Height(36).Radius(8).Border(1, p.Border)
	a.contextLabel(c, p, b, text)
	a.contextPopup(c, p, b, "screen")
}

func (a *App) screenButton(c *ui.Context, p *palette, label string, icon *ui.SVG, brand, disabled bool) bool {
	b := ui.ButtonBase(c).Label(label).Row().Gap(8).Height(36).PaddingX(16).Radius(8).AlignItems(ui.Center).Shrink(0).Disabled(disabled)
	if disabled {
		b.Opacity(0.5)
	} else {
		b.Cursor(ui.CursorPointer)
	}
	fg := p.Text
	if brand {
		fg = rsWhite
		b.Background(cond(b.Hovered(), p.AccentLight, p.Accent))
	} else {
		b.Background(cond(b.Hovered(), p.Hover, p.Surface)).Border(1, p.Border)
	}
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(16).TextColor(fg)
		}
		ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(fg).SingleLine()
	})
	return b.Clicked()
}

func (a *App) connectionErrorPane(c *ui.Context, p *palette, f connectionFailure) {
	x, _ := a.contextInfo(f.context)
	// A terminal opens on the cluster in use, whose kubeconfig may not hold
	// the one a refused switch was for.
	help := helpFor(f.errType, orDefault(x.OriginalName, f.context), x.AWSProfile, !f.refused && !a.conn.AutoRetryStopped, !f.refused)
	signIn := a.localShell && isAuthError(f.errType) && !help.diagnostic && help.fix != nil && !help.fix.copyOnly
	// The raw text starts open only where nothing else says what went wrong.
	if a.sw.rawErrorSeen != f.err {
		a.sw.rawErrorSeen, a.sw.rawError = f.err, f.errType == "" || f.errType == "unknown"
	}
	run := func(command string) { a.runLocalCommand("Auth", command) }
	ui.Scroll(c.Key("connection-error")).Fill().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(40, 32).Children(func() {
			errorMark(c, p)
			ui.Row(c.Key("title")).Gap(6).AlignItems(ui.Center).MarginTop(16).Children(func() {
				ui.Text(c, cond(f.refused, "Couldn't switch to", help.title)).FontSize(20).FontWeight(600).TextColor(p.Text)
				if f.refused {
					a.clusterName(c, f.context, 20, p.Text)
				}
			})
			ui.Row(c.Key("context-line")).Gap(5).AlignItems(ui.Center).MarginTop(6).Children(func() {
				say := func(text string) { ui.Text(c, text).FontSize(14).TextColor(p.Text2).SingleLine() }
				if f.refused {
					say(help.title)
					if a.context != "" {
						say("· You're still on " + f.backLabel)
					}
					return
				}
				say("Context:")
				if f.context == "" {
					say("(none)")
				} else {
					a.clusterName(c, f.context, 14, p.Text2)
				}
				if f.since != "" {
					say("· since " + f.since)
				}
			})
			if f.clusterName != "" {
				ui.Text(c.Key("cluster-name"), "Cluster: "+f.clusterName).FontSize(14).TextColor(p.Text2).SingleLine().MarginTop(4)
			}
			a.connectionActions(c, p, f, signIn, func() { run(help.fix.command) })
			if isAuthError(f.errType) && !f.refused {
				ui.Text(c.Key("recovery"), recoveryNote(f.errType, a.conn.AutoRetryStopped)).FontSize(12).TextColor(p.Text3).Wrap().TextAlign(ui.Center).MaxWidth(576).MarginTop(12)
			}
			ui.Column(c.Key("help")).FillWidth().MaxWidth(576).MarginTop(24).Padding(16).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
				ui.Text(c, cond(help.fix != nil, "How to fix", "What to check")).FontSize(14).FontWeight(500).TextColor(p.Text).PaddingBottom(8)
				for i, h := range help.hints {
					ui.Row(c.Key(i)).Gap(8).PaddingBottom(4).AlignItems(ui.Start).Children(func() {
						ui.Text(c, "-").FontSize(14).TextColor(p.Text3)
						ui.Text(c, h).FontSize(14).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
					})
				}
				for i, h := range []*commandHint{help.fix, help.fallback} {
					if h == nil {
						continue
					}
					part := ui.Column(c.Key(fmt.Sprint("command-", i))).Gap(8).MarginTop(12)
					if i == 1 {
						part.PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5))
					}
					part.Children(func() {
						ui.Text(c, h.label).FontSize(12).TextColor(p.Text3).Wrap()
						a.commandLine(c, p, h, run)
					})
				}
				if f.err != "" {
					a.rawConnectionError(c, p, f.err)
				}
			})
		})
	})
}

func recoveryNote(errType string, stopped bool) string {
	switch {
	case stopped:
		return "Radar stopped checking automatically. Sign in, then use Retry Connection."
	case errType == "auth-rejected":
		return "Radar re-checks in the background — access changes are picked up automatically. Use Retry Connection to check immediately."
	case errType == "auth-plugin-stuck":
		return "Radar re-checks in the background and reconnects when the credential plugin responds. Use Retry Connection to check immediately."
	}
	return "Radar re-checks in the background and reconnects once credentials are refreshed. Use Retry Connection to check immediately."
}

// connectionActions puts the next step first: signing in where Radar can run
// it, going back to a cluster that still works, else trying again.
func (a *App) connectionActions(c *ui.Context, p *palette, f connectionFailure, signIn bool, login func()) {
	ui.Row(c.Key("connection-actions")).Gap(12).MarginTop(20).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		goBack := func(brand bool) {
			if f.back != nil && a.screenButton(c.Key("back"), p, "Back to "+f.backLabel, lucide.ArrowLeft(), brand, f.busy || a.sw.checking) {
				f.back()
			}
		}
		again := func(brand bool) {
			if a.screenButton(c.Key("retry"), p, cond(f.busy, "Connecting...", "Retry Connection"), lucide.RefreshCw(), brand, f.busy) {
				f.retry()
			}
		}
		switch {
		case signIn:
			if a.screenButton(c.Key("sign-in"), p, "Authenticate in terminal", lucide.SquareTerminal(), true, false) {
				login()
			}
			again(false)
			goBack(false)
		case f.refused:
			goBack(true)
			again(false)
		default:
			again(true)
			goBack(false)
		}
		if f.context != "" && f.back == nil {
			a.contextChip(c, p, "Switch context")
		}
	})
}

func (a *App) commandLine(c *ui.Context, p *palette, h *commandHint, run func(string)) {
	ui.Row(c).Gap(8).Padding(8, 12).Radius(6).AlignItems(ui.Center).Background(p.Elevated).Border(1, p.Border).Children(func() {
		ui.Text(c, h.command).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
		if a.localShell && !h.copyOnly {
			b := ui.ButtonBase(c.Key("run")).Label("Run command in terminal").Tooltip("Run in terminal").Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Icon(c, lucide.SquareTerminal()).FontSize(14).TextColor(cond(b.Hovered(), p.Text2, p.Text3))
			})
			if b.Clicked() {
				run(h.command)
			}
		}
		action.CopyButton(c, h.command, action.CopyButtonProps{Size: theme.Small})
	})
}

func (a *App) rawConnectionError(c *ui.Context, p *palette, text string) {
	s := &a.sw
	ui.Column(c.Key("raw")).MarginTop(16).PaddingTop(12).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
		b := ui.ButtonBase(c.Key("raw-fold")).Label("Raw error").Row().Justify(ui.Start).Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Expanded(s.rawError)
		b.Children(func() {
			ui.Icon(c, cond(s.rawError, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
			ui.Text(c, "Raw error").FontSize(12).FontWeight(500).TextColor(cond(b.Hovered(), p.Text2, p.Text3))
		})
		if b.Clicked() {
			s.rawError = !s.rawError
		}
		if s.rawError {
			ui.Scroll(c.Key("raw-text")).MaxHeight(128).Radius(6).Background(p.Elevated).Border(1, p.Border).Children(func() {
				ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(p.Text3).Wrap().Padding(12).Selectable()
			})
		}
	})
}

// syncPane stands in for a page that needs the whole cluster while it loads;
// the kinds already here can be opened.
func (a *App) syncPane(c *ui.Context) {
	p, s := a.pal(), a.conn.SyncStatus
	kinds := slices.Clone(s.Kinds)
	rank := func(k SyncKind) int { return cond(k.Synced, 0, cond(k.Failed, 2, 1)) }
	slices.SortStableFunc(kinds, func(x, y SyncKind) int {
		return cmp.Or(rank(x)-rank(y), strings.Compare(x.Kind, y.Kind))
	})
	failed := 0
	for _, k := range kinds {
		if k.Failed {
			failed++
		}
	}
	ui.Scroll(c.Key("sync")).Fill().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(40, 32).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(576).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					feedback.Spin(c, feedback.SpinProps{}, nil)
					ui.Text(c, "Loading cluster data").FontSize(18).FontWeight(600).TextColor(p.Text)
				})
				ui.Text(c, fmt.Sprintf("%d of %d resource types ready — views open as their data finishes loading. This view needs the full dataset and will appear automatically.", s.synced(), s.total())).
					FontSize(14).TextColor(p.Text2).Wrap().MarginTop(4)
				if failed > 0 {
					ui.Text(c.Key("failed"), plural(failed, "resource type", "resource types")+" failed to load within the sync deadline — affected views will show an error. Retry the connection to try again.").
						FontSize(14).TextColor(p.Error).Wrap().MarginTop(4)
				}
				ui.Scroll(c.Key("kinds")).MaxHeight(320).MarginTop(24).Padding(12).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
					for i := 0; i < len(kinds); i += 2 {
						ui.Row(c.Key(i)).Gap(24).PaddingY(3).Children(func() {
							for j := i; j < i+2; j++ {
								ui.Row(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
									if j < len(kinds) {
										a.syncKindRow(c, p, kinds[j])
									}
								})
							}
						})
					}
				})
			})
		})
	})
}

func (a *App) syncKindRow(c *ui.Context, p *palette, k SyncKind) {
	ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(cond(k.Synced, p.Success, cond(k.Failed, p.Error, p.TextDisabled)))
	if item, ok := a.catalog.ByID(k.Key); ok && k.Synced {
		b := ui.ButtonBase(c.Key(k.Key)).Label("Open " + k.Kind).Row().MinWidth(0).Cursor(ui.CursorPointer)
		b.Children(func() {
			ui.Text(c, k.Kind).FontSize(14).TextColor(cond(b.Hovered(), p.AccentText, p.Text)).SingleLine()
		})
		if b.Clicked() {
			a.openKind(item)
		}
		return
	}
	text := ui.Text(c, k.Kind+cond(k.Failed, " — failed", "")).FontSize(14).SingleLine()
	text.TextColor(cond(k.Failed, p.Error, cond(k.Synced, p.Text, p.Text3)))
}

// unreachableBanner says that what the window shows is the last state Radar
// received: the API server stopped answering, and the cache reads as before.
func (a *App) unreachableBanner(c *ui.Context) {
	if a.conn.State != "connected" || a.conn.APIUnreachableSince == "" {
		return
	}
	title := "Can't reach the cluster's API server"
	if since := outageSince(a.conn.APIUnreachableSince, time.Now()); since != "" {
		title += " since " + since
	}
	ui.Box(c.Key("unreachable")).Shrink(0).Padding(12, 16, 0, 16).Children(func() {
		feedback.Alert(c, title, feedback.AlertProps{Type: feedback.Warning,
			Description: "You're seeing the last state Radar received. Changes are paused until the cluster answers again. Radar keeps checking, and this clears on its own."})
	})
}

// connectionLabel is the header dot's color and words; short is what stands
// beside it, empty while all is well.
func (a *App) connectionLabel(p *palette) (dot ui.Color, full, short string) {
	s := a.conn
	switch {
	case s.State == "disconnected":
		return p.Error, "Disconnected", "Disconnected"
	case s.State == "connecting":
		label := "Connecting"
		if s.SyncStatus != nil {
			label = fmt.Sprintf("Loading cluster data — %d of %d ready", s.SyncStatus.synced(), s.SyncStatus.total())
		}
		return p.Warning, label, label
	case s.State != "connected":
		return p.TextDisabled, "Starting…", ""
	case s.APIUnreachableSince != "":
		return p.Warning, "Can't reach the API server", "API server unreachable"
	case !a.live:
		return p.Success, "Connected · refreshing every 30s (the live event stream is not open; Radar retries it)", ""
	}
	return p.Success, "Connected", ""
}
