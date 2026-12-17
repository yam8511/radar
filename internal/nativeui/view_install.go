package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// installView is the web UI's InstallWizard dialog, over whichever page
// opened it.
func (a *App) installView(c *ui.Context, tk *theme.Tokens) {
	w := a.install
	if w == nil {
		return
	}
	p := a.pal()
	w.checkValues()
	open := overlayDialog(c.Key("install-chart"), p, "Install "+w.chart, 768, func(_ ui.Element, close func()) {
		a.installHeader(c, p, w, close)
		if w.step != installRunning {
			a.installSteps(c, p, w)
		}
		ui.Scroll(c.Key("body")).TrackScroll(&w.scroll).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c.Key(int(w.step))).Padding(16).Gap(20).Children(func() {
				switch {
				case w.loading:
					ui.Column(c).Height(130).Center().Gap(10).Children(func() {
						feedback.Spin(c, feedback.SpinProps{}, nil)
						ui.Text(c, "Loading chart details…").FontSize(14).TextColor(p.Text3)
					})
				case w.step == installInfo:
					a.installInfoStep(c, tk, w)
				case w.step == installValues:
					a.installValuesStep(c, p, w)
				case w.step == installReview:
					a.installReviewStep(c, tk, w)
				default:
					a.installRunningStep(c, p, w)
				}
			})
		})
		a.installFooter(c, p, w, close)
	})
	if !open && a.install == w {
		a.closeInstall()
	}
}

func (a *App) installHeader(c *ui.Context, p *palette, w *installWizard, close func()) {
	ui.Row(c).Shrink(0).Gap(12).Padding(12, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		a.chartLogo(c, p, w.detail.icon, 32)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Install "+w.chart).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine()
				if w.hub {
					ui.Icon(c, lucide.Globe()).FontSize(16).TextColor(p.Accent).Tooltip("From ArtifactHub")
				}
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, w.repo+" / "+w.version).FontSize(14).TextColor(p.Text3).SingleLine()
				h := w.detail.hub
				if h == nil {
					return
				}
				if h.Repository.Official {
					ui.Icon(c, lucide.BadgeCheck()).FontSize(14).TextColor(p.Accent).Tooltip("Official")
				}
				if h.Repository.VerifiedPublisher {
					ui.Icon(c, lucide.Shield()).FontSize(14).TextColor(p.Success).Tooltip("Verified Publisher")
				}
			})
		})
		if dialogClose(c) {
			close()
		}
	})
}

func (a *App) installSteps(c *ui.Context, p *palette, w *installWizard) {
	ui.Row(c).Shrink(0).Padding(12, 16).Center().BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Background(p.Surface.Alpha(0.5)).Children(func() {
		for i, label := range []string{"Details", "Values", "Review"} {
			if i > 0 {
				ui.Icon(c, lucide.ChevronRight()).FontSize(16).TextColor(p.TextDisabled).MarginX(8)
			}
			on := w.step == installStep(i)
			b := ui.ButtonBase(c.Key(label)).Label("Step: "+label).Row().Gap(8).Padding(6, 12).Radius(16).AlignItems(ui.Center).Cursor(ui.CursorPointer).AccessSelected(on)
			if on {
				b.Background(p.AccentMuted)
			}
			b.Children(func() {
				ui.Box(c).Size(20, 20).Radius(10).Center().Background(cond(on, p.Accent, p.Elevated)).Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(12).FontWeight(500).TextColor(cond(on, rsWhite, p.Text2))
				})
				ui.Text(c, label).FontSize(14).TextColor(cond(on, p.AccentText, cond(b.Hovered(), p.Text, p.Text2)))
			})
			if b.Clicked() && !w.loading {
				w.goTo(installStep(i))
			}
		}
	})
}

func (a *App) installInfoStep(c *ui.Context, tk *theme.Tokens, w *installWizard) {
	p, d := a.pal(), w.detail
	if w.err != nil {
		feedback.Alert(c, "Could not read the chart's details", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Selectable: true,
			Description: sentence(w.err.Error()) + " You can still install it, but its default values are not shown."})
	}
	if d.hub != nil {
		a.hubFacts(c, p, d)
	}
	if d.description != "" {
		ui.Column(c.Key("about")).Gap(12).Padding(16).Radius(8).Background(p.Elevated.Alpha(0.4)).Children(func() {
			ui.Text(c, d.description).FontSize(14).TextColor(p.Text2).Wrap().Selectable()
			if webAddress(d.home) || len(d.maintainers) > 0 {
				ui.Row(c).Wrap().Gap(16).PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).AlignItems(ui.Center).Children(func() {
					if webAddress(d.home) {
						a.settingsURL(c, "home", "Homepage", d.home)
					}
					if len(d.maintainers) > 0 {
						iconText(c, lucide.User(), strings.Join(d.maintainers, ", "), p.Text3)
					}
				})
			}
		})
	}
	ui.Column(c.Key("release")).Gap(6).Children(func() {
		setLabel(c, p, "Release Name")
		field.Input(c.Key("in"), &w.release, field.InputProps{Placeholder: "my-release"}).Label("Release Name")
		if problem := releaseNameError(strings.TrimSpace(w.release)); problem != "" {
			fieldProblem(c, p, "Release name "+problem+".")
		} else {
			setHint(c, p, "A unique name for this release in the namespace")
		}
	})
	ui.Column(c.Key("namespace")).Gap(6).Children(func() {
		setLabel(c, p, "Namespace")
		opts := make([]field.AutoCompleteOption, len(a.namespaces))
		for i, ns := range a.namespaces {
			opts[i] = field.AutoCompleteOption{Value: ns}
		}
		before := w.namespace
		field.AutoComplete(c.Key("in"), &w.namespace, field.AutoCompleteProps{Options: opts, Placeholder: "Enter namespace name"}).Label("Namespace")
		if w.namespace != before {
			a.installNamespaceChanged()
		}
		if problem := labelError(strings.TrimSpace(w.namespace)); problem != "" {
			fieldProblem(c, p, "Namespace "+problem+".")
		}
		choice.Checkbox(c.Key("create"), &w.createNS, "Create namespace if it doesn't exist", choice.CheckboxProps{})
	})
	if d.readme != "" {
		ui.Column(c.Key("readme")).Gap(12).Children(func() {
			label := cond(w.readme, "Hide", "Show") + " Chart README"
			b := ui.ButtonBase(c.Key("toggle")).Label(label).Row().Gap(8).AlignItems(ui.Center).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Icon(c, lucide.BookOpen()).FontSize(16).TextColor(p.AccentText)
				ui.Text(c, label).FontSize(14).TextColor(p.AccentText)
			})
			if b.Clicked() {
				w.readme = !w.readme
			}
			if w.readme {
				a.readmeBox(c.Key("text"), tk, d.readme, &w.readmeAt)
			}
		})
	}
}

// hubFacts is what ArtifactHub knows of the chart.
func (a *App) hubFacts(c *ui.Context, p *palette, d chartFacts) {
	h := d.hub
	critical, high := 0, 0
	if h.Security != nil {
		critical, high = h.Security.Critical, h.Security.High
	}
	if h.Stars == 0 && h.OrgCount == 0 && critical+high == 0 && !h.Signed && h.License == "" {
		return
	}
	ui.Row(c.Key("hub-facts")).Wrap().Gap(16).Padding(12).Radius(8).AlignItems(ui.Center).Background(p.Elevated.Alpha(0.4)).Children(func() {
		fact := func(icon *ui.SVG, text, tip string, color ui.Color) {
			row := ui.Row(c.Key(text)).Gap(4).AlignItems(ui.Center)
			if tip != "" {
				row.Tooltip(tip)
			}
			row.Children(func() {
				if icon != nil {
					ui.Icon(c, icon).FontSize(16).TextColor(color)
				}
				ui.Text(c, text).FontSize(14).TextColor(color)
			})
		}
		if h.Stars > 0 {
			fact(lucide.Star(), shortCount(h.Stars), plural(h.Stars, "star", "stars"), p.Warning)
		}
		if h.OrgCount > 0 {
			fact(lucide.Building2(), plural(h.OrgCount, "org", "orgs"), "Used in "+plural(h.OrgCount, "production environment", "production environments"), p.Text2)
		}
		if critical+high > 0 {
			fact(lucide.Shield(), plural(critical+high, "issue", "issues"), fmt.Sprintf("Security: %d critical, %d high", critical, high),
				cond(critical > 0, p.Error, p.Alert))
		}
		if h.Signed {
			fact(lucide.BadgeCheck(), "Signed", "", p.Success)
		}
		if h.License != "" {
			fact(nil, h.License, "", p.Text3)
		}
	})
}

func fieldProblem(c *ui.Context, p *palette, s string) {
	ui.Text(c, s).FontSize(12).TextColor(p.Error).Wrap()
}

// readmeBox shows a chart's README. Its text comes from the chart's
// publisher: links open in the browser only when they are web addresses.
func (a *App) readmeBox(c *ui.Context, tk *theme.Tokens, text string, scroll *ui.ScrollState) {
	p := a.pal()
	ui.Scroll(c).MaxHeight(384).Radius(8).Background(p.Well.Alpha(0.6)).Border(1, p.BorderSubtle).TrackScroll(scroll).Children(func() {
		ui.Column(c).Padding(16).Children(func() {
			markdown.Markdown(c, withoutComments(text), markdown.MarkdownProps{FontSize: tk.FontSizeSM, LoadImage: a.fetchImage, OnLink: func(u string) {
				if a.OpenURL != nil && webAddress(u) {
					a.openExternal(u)
				}
			}})
		})
	})
}

// installBanner is a colored note. Without an icon it shows a spinner.
func installBanner(c *ui.Context, p *palette, icon *ui.SVG, color ui.Color, title, text string, extra func()) {
	ui.Row(c).Gap(12).Padding(16).Radius(8).Border(1, color.Alpha(0.3)).Background(color.Alpha(0.1)).AlignItems(ui.Start).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(20).TextColor(color).Shrink(0)
		} else {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).AlignItems(ui.Start).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
			if text != "" {
				ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
			}
			if extra != nil {
				extra()
			}
		})
	})
}

func (a *App) installValuesStep(c *ui.Context, p *palette, w *installWizard) {
	text := w.values()
	has := text != ""
	installBanner(c, p, lucide.CircleCheck(), p.Accent, "Ready to install with defaults",
		cond(has, "Default values are shown below. Edit only the values you want to change, then proceed to install.",
			"Most charts work out of the box. You can skip this step or customize values below."), func() {
			if webAddress(w.detail.home) {
				a.settingsURL(c, "docs", "View chart documentation", w.detail.home)
			}
		})
	ui.Column(c.Key("values")).Radius(8).Border(1, p.Border).Clip().Children(func() {
		label := "Add configuration values"
		if has {
			label = cond(w.editing, "Hide", "Show") + " configuration values"
		}
		b := ui.ButtonBase(c.Key("toggle")).Label(label).Row().Gap(8).Padding(12, 16).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
		b.Background(p.Elevated.Alpha(cond[float32](b.Hovered(), 1, 0.5))).Children(func() {
			ui.Icon(c, cond(w.editing, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(16).TextColor(p.Text2)
			ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(p.Text)
			ui.Text(c, "(optional)").FontSize(12).TextColor(p.Text3)
			if has && !w.editing && text == w.base {
				ui.Text(c, "Default values loaded").FontSize(12).TextColor(p.Success).MarginLeft(8)
			}
		})
		if b.Clicked() {
			w.editing = !w.editing
		}
		if !w.editing {
			return
		}
		ui.Column(c.Key("edit")).Gap(12).Padding(16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				if w.base != "" && a.settingsButton(c.Key("reset"), cond(has, "Reset to defaults", "Load default values"), setSecondary, text == w.base) {
					w.setValues(w.base)
				}
				if has && setLink(c, p, "clear", "Clear all", false) {
					w.setValues("")
				}
			})
			if w.yamlErr != nil {
				feedback.Alert(c, w.yamlErr.Error(), feedback.AlertProps{Type: feedback.Error, Selectable: true})
			}
			if has {
				ui.Box(c.Key("editor")).Height(300).Radius(6).Clip().Border(1, p.Border).Children(func() {
					editor.View(c.Key("install-values"), w.code).Fill()
				})
				return
			}
			ui.Column(c.Key("none")).Gap(6).PaddingY(28).Radius(8).Center().Background(p.Well.Alpha(0.5)).Children(func() {
				ui.Text(c, cond(w.base == "", "No default values available for this chart", "No values set")).FontSize(14).TextColor(p.Text3)
				ui.Text(c, cond(webAddress(w.detail.home), "Check the documentation for available options", "You can add custom values manually")).FontSize(12).TextColor(p.TextDisabled)
				if a.settingsButton(c.Key("add"), "Add custom values", setSecondary, false) {
					w.setValues("# Custom values\n")
				}
			})
		})
	})
}

func (a *App) installReviewStep(c *ui.Context, tk *theme.Tokens, w *installWizard) {
	p := a.pal()
	installBanner(c, p, lucide.CircleCheck(), p.Accent, "Ready to install", "Review the configuration below and click Install to proceed", nil)
	if w.hub {
		installBanner(c, p, lucide.Globe(), p.Warning, "Installing from ArtifactHub", "This chart will be installed from: "+w.repository(), nil)
	}
	ns := strings.TrimSpace(w.namespace)
	ui.Column(c.Key("summary")).Gap(12).Padding(16).Radius(8).Background(p.Elevated.Alpha(0.4)).Children(func() {
		ui.Text(c, "Installation Summary").FontSize(14).FontWeight(500).TextColor(p.Text2)
		ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).Gap(12).Children(func() {
			fact := func(k, v string, strong bool, extra string) {
				ui.Column(c.Key(k)).Gap(2).MinWidth(0).Children(func() {
					ui.Text(c, k).FontSize(14).TextColor(p.Text3)
					ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
						t := ui.Text(c, v).FontSize(14).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
						if strong {
							t.FontWeight(500)
						}
						if extra != "" {
							ui.Text(c, extra).FontSize(12).TextColor(p.Warning).Shrink(0)
						}
					})
				})
			}
			fact("Release Name", strings.TrimSpace(w.release), true, "")
			// The list can be cut to what the user may see, so a namespace it
			// lacks is created only if it is really missing.
			fact("Namespace", ns, true, cond(w.createNS && !slices.Contains(a.namespaces, ns), "(created if missing)", ""))
			fact("Chart", w.chart, false, "")
			fact("Version", w.version, false, "")
			fact("Source", cond(w.hub, "ArtifactHub: ", "Local: ")+w.repo, false, "")
			fact("Custom Values", cond(w.changed, "Modified", "Using defaults"), false, "")
		})
	})
	if w.changed && w.diff != nil {
		ui.Column(c.Key("changes")).Gap(12).Padding(16).Radius(8).Background(p.Elevated.Alpha(0.4)).Children(func() {
			ui.Text(c, "Values Changes").FontSize(14).FontWeight(500).TextColor(p.Text2)
			ui.Column(c).Height(256).Radius(6).Clip().Children(func() {
				diffView(c, tk, "install-diff", w.diff, "Only blank lines differ.")
			})
		})
	}
	if why := a.installRefused(); why != "" {
		feedback.Alert(c, why, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
	}
}

func (a *App) installRunningStep(c *ui.Context, p *palette, w *installWizard) {
	ns, release := strings.TrimSpace(w.namespace), strings.TrimSpace(w.release)
	switch {
	case w.finished:
		installBanner(c, p, lucide.CircleCheck(), p.Success, "Installation Complete", release+" is now running in "+ns, nil)
	case w.installErr != nil:
		installBanner(c, p, lucide.TriangleAlert(), p.Error, "Installation Failed", "See logs below for details", nil)
	default:
		installBanner(c, p, nil, p.Info, "Installing "+w.chart+"...", "Deploying to namespace "+ns, nil)
	}
	ui.Column(c.Key("log")).Radius(8).Border(1, p.Border).Clip().Background(p.Well).Children(func() {
		ui.Row(c).Gap(8).Padding(8, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Background(p.Elevated.Alpha(0.5)).Children(func() {
			ui.Icon(c, lucide.Terminal()).FontSize(16).TextColor(p.Text3)
			ui.Text(c, "Install Progress").FontSize(12).FontWeight(500).TextColor(p.Text2)
		})
		ui.Scroll(c.Key("lines")).TrackScroll(&w.logScroll).MaxHeight(256).Children(func() {
			ui.Column(c).Padding(12).Gap(8).Children(func() {
				if len(w.logs) == 0 && w.installing {
					ui.Text(c, "Starting installation...").Font(fontMono).FontSize(12).TextColor(p.Text3)
				}
				for i, l := range w.logs {
					color, chip := p.Text2, p.Text3
					switch l.phase {
					case "error":
						color, chip = p.Error, p.Error
					case "complete":
						color, chip = p.Success, p.Success
					}
					ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
						ui.Text(c, l.at.Format("15:04:05")).Font(fontMono).FontSize(12).TextColor(p.TextDisabled).Shrink(0)
						appChip(c, p, strings.ToUpper(l.phase), chip)
						ui.Text(c, l.message).Font(fontMono).FontSize(12).TextColor(color).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
					})
				}
				if w.installing && len(w.logs) > 0 {
					ui.Row(c.Key("waiting")).Gap(8).AlignItems(ui.Center).Children(func() {
						feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
						ui.Text(c, "Waiting for resources...").Font(fontMono).FontSize(12).TextColor(p.Text3)
					})
				}
			})
		})
	})
	if w.installErr != nil {
		ui.Column(c.Key("error")).Gap(8).Padding(16).Radius(8).Border(1, p.Error.Alpha(0.3)).Background(p.Error.Alpha(0.1)).Children(func() {
			ui.Text(c, "Error Details").FontSize(14).FontWeight(500).TextColor(p.Error)
			ui.Text(c, w.installErr.Error()).Font(fontMono).FontSize(12).TextColor(p.Error).Wrap().Selectable()
		})
	}
}

func (a *App) installFooter(c *ui.Context, p *palette, w *installWizard, close func()) {
	ui.Row(c).Shrink(0).Gap(12).Padding(12, 16).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		if w.step == installRunning {
			ui.Box(c).Grow(1)
			switch {
			case w.installing:
				ui.Text(c, "Installing... Closing this window does not stop it.").FontSize(14).TextColor(p.Text3)
			case w.installErr != nil:
				if quietButton(c.Key("to-review"), "Back to Review", 14, p.Text2, p.Text) {
					w.goTo(installReview)
				}
			}
			return
		}
		if w.step != installInfo && quietButton(c.Key("back"), "Back", 14, p.Text2, p.Text) {
			w.goTo(w.step - 1)
		}
		ui.Box(c).Grow(1)
		if quietButton(c.Key("cancel"), "Cancel", 14, p.Text2, p.Text) {
			close()
		}
		if w.step == installReview {
			if a.settingsButton(c.Key("install"), "Install", setBrand, w.loading || a.installRefused() != "") {
				a.runInstall()
			}
			return
		}
		if a.settingsButton(c.Key("next"), "Next", setBrand, w.loading || !w.infoReady() || w.step == installValues && w.yamlErr != nil) {
			w.goTo(w.step + 1)
		}
	})
}

// withoutComments drops the HTML comments a README opens or separates its
// sections with. The Markdown view would print them; those in code stay.
func withoutComments(text string) string {
	if !strings.Contains(text, "<!--") {
		return text
	}
	var out []string
	code, comment := false, false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if !comment && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			code = !code
		}
		if !code && !comment && strings.HasPrefix(trimmed, "<!--") {
			comment, line = true, trimmed[len("<!--"):]
		}
		if comment {
			_, rest, ended := strings.Cut(line, "-->")
			if !ended {
				continue
			}
			comment, line = false, rest
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
