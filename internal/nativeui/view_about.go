package nativeui

import (
	"context"
	"net/http"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/version"
)

// The About dialog, the web UI's AboutDialog. macOS keeps its own panel.

type aboutDialog struct {
	open  bool
	check loaded[version.UpdateInfo]
}

var aboutLinks = []struct{ label, url string }{
	{"Website", "https://radarhq.io"},
	{"Documentation", "https://radarhq.io/docs"},
	{"GitHub", "https://github.com/skyhook-io/radar"},
	{"Slack", communityURL},
}

var channelLabels = map[string]string{"prerelease": "pre-release", "development": "development build", "custom": "custom build"}

func (c *Client) VersionCheck(ctx context.Context) (version.UpdateInfo, error) {
	var out version.UpdateInfo
	err := c.do(ctx, http.MethodGet, "/version-check", nil, &out)
	return out, err
}

func (a *App) OpenAbout() {
	a.about.open = true
	load(a, &a.about.check, a.client.VersionCheck)
}

func (a *App) aboutVersionText() string {
	text := "Radar " + trimV(a.version)
	if l := channelLabels[a.about.check.data.BuildChannel]; l != "" {
		text += " (" + l + ")"
	}
	return text + "\n" + a.Platform + " · desktop app"
}

func (a *App) aboutView(c *ui.Context) {
	if !a.about.open {
		return
	}
	p := a.pal()
	info := a.about.check.data
	var then func()
	open := overlayDialog(c.Key("about"), p, "About Radar", 448, func(_ ui.Element, close func()) {
		leave := func(next func()) {
			then = next
			close()
		}
		ui.Row(c.Key("head")).Padding(20, 20, 16, 20).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Size(44, 44).Radius(12).Clip().Padding(4).Shrink(0).Background(ui.RGBA(16, 185, 129, 0.10)).Border(1, ui.RGBA(16, 185, 129, 0.20)).
				Children(func() { ui.Image(c, radarIcon).Size(34, 34) })
			ui.Column(c).Grow(1).Children(func() {
				ui.Text(c, "Radar").FontSize(18).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "The open-source Kubernetes UI").FontSize(14).TextColor(p.Text2)
				ui.Text(c, "by Skyhook").FontSize(12).TextColor(p.Text3)
			})
			if dialogClose(c) {
				close()
			}
		})
		fact := func(label string, value func()) {
			ui.Row(c.Key(label)).PaddingX(20).Gap(16).AlignItems(ui.Start).MarginBottom(6).Children(func() {
				ui.Text(c, label).FontSize(14).TextColor(p.Text3).Width(64).Shrink(0)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(value)
			})
		}
		plain := func(s string) func() {
			return func() { ui.Text(c, s).FontSize(14).TextColor(p.Text).Selectable() }
		}
		fact("Version", func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, trimV(a.version)).FontSize(14).TextColor(p.Text).Selectable()
				if l := channelLabels[info.BuildChannel]; l != "" {
					ui.Text(c, "· "+l).FontSize(14).TextColor(p.Text3)
				}
				setCopy(c.Key("copy"), a.aboutVersionText(), "Copy version info")
			})
			switch {
			case info.UpdateAvail:
				ui.Text(c, "Radar "+trimV(info.LatestVersion)+" is available").FontSize(12).TextColor(p.Text2)
			case info.LatestVersion != "" && info.BuildChannel == "stable":
				ui.Text(c, "You're up to date").FontSize(12).TextColor(p.Text2)
			}
		})
		fact("Platform", plain(a.Platform))
		fact("License", plain("Apache 2.0"))
		if a.CheckForUpdates != nil || a.notesAvailable() {
			ui.Row(c.Key("buttons")).PaddingX(20).MarginTop(10).Gap(8).Children(func() {
				if a.CheckForUpdates != nil && a.settingsButton(c.Key("updates"), "Check for updates", setBrand, false) {
					leave(a.CheckForUpdates)
				}
				if a.notesAvailable() && a.settingsButton(c.Key("notes"), "What's new", setSecondary, false) {
					leave(a.openWhatsNew)
				}
			})
		}
		ui.Row(c.Key("links")).MarginTop(20).Padding(12, 20).Gap(16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			if a.OpenURL != nil {
				for _, l := range aboutLinks {
					if setLink(c, p, l.label, l.label, false) {
						a.openLink(l.url)
					}
				}
			}
			if setLink(c, p, "report", "Report an issue", false) {
				leave(a.openDiagnostics)
			}
		})
	})
	if !open {
		a.about.open = false
		if then != nil {
			then()
		}
	}
}
