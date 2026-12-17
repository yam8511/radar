package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/helm"
)

// helmTabs switches the Helm page between what is installed and what could be.
func (a *App) helmTabs(c *ui.Context) {
	h, p := a.helm, a.pal()
	tab := func(label string, icon *ui.SVG, on bool, count string) bool {
		clicked := false
		ui.Column(c.Key(label)).AlignItems(ui.Stretch).PaddingTop(10).Children(func() {
			b := ui.ButtonBase(c).Label(label).Row().Gap(8).PaddingX(16).PaddingBottom(10).AlignItems(ui.Center).Cursor(ui.CursorPointer).AccessSelected(on)
			color := cond(on || b.Hovered(), p.Text, p.Text2)
			b.Children(func() {
				ui.Icon(c, icon).FontSize(16).TextColor(color)
				ui.Text(c, label).FontSize(15).FontWeight(500).TextColor(color)
				if count != "" {
					countPill(c, p, count, false, false)
				}
			})
			line := ui.Box(c).Height(2)
			if on {
				line.Background(p.Accent)
			}
			clicked = b.Clicked()
		})
		return clicked
	}
	ui.Row(c).Shrink(0).Gap(4).PaddingX(16).Background(p.Well).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		if tab("Installed", lucide.List(), !h.charts, cond(h.loaded, fmt.Sprint(len(h.rows)), "")) {
			h.charts = false
			a.checkHelmUpgrades()
		}
		if tab("Catalog", lucide.LayoutGrid(), h.charts, "") {
			h.charts = true
			a.loadCatalog(false)
		}
	})
}

func (a *App) chartCatalogView(c *ui.Context) {
	v := a.helm.catalog
	ui.Column(c.Key("catalog")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		a.catalogBar(c, v)
		if v.err != nil {
			ui.Box(c).Padding(12, 16, 0, 16).Children(func() {
				feedback.Alert(c, "Could not read the charts", feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
			})
		}
		switch {
		case v.loading:
			a.catalogEmpty(c, nil, "Loading charts…", nil)
		case v.err != nil:
			ui.Box(c).Grow(1)
		case v.hub:
			a.hubCharts(c, v)
		default:
			a.localCharts(c, v)
		}
	})
}

func (a *App) catalogBar(c *ui.Context, v *chartCatalog) {
	p := a.pal()
	refused := ""
	if !a.helmWriteAllowed("") {
		refused = helmWriteRefused("")
	}
	ui.Row(c).Shrink(0).Wrap().GapX(16).GapY(8).Padding(12, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Background(p.Surface.Alpha(0.5)).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Package()).FontSize(20).TextColor(p.Text2)
			ui.Text(c, "Charts").FontSize(15).FontWeight(500).TextColor(p.Text2)
			if !v.loading {
				n := len(v.shownLocal())
				if v.hub {
					n = len(v.found)
				}
				countPill(c, p, fmt.Sprint(n), false, false)
			}
		})
		src := cond(v.hub, 1, 0)
		a.segmented(c.Key("source"), []string{"My Repos", "ArtifactHub"}, &src, func(i int) { a.setCatalogSource(i == 1) })
		if v.hub {
			changed := choice.Checkbox(c.Key("official"), &v.official, "Official", choice.CheckboxProps{}).Changed()
			changed = choice.Checkbox(c.Key("verified"), &v.verified, "Verified", choice.CheckboxProps{}).Changed() || changed
			ui.Row(c.Key("sort")).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.ArrowUpDown()).FontSize(14).TextColor(p.Text3)
				ui.Box(c).Width(140).Children(func() {
					changed = field.Select(c, &v.sort, field.SelectProps{Size: theme.Small, Options: []field.SelectOption{
						{Value: hubSortRelevance, Label: "Relevance"}, {Value: hubSortStars, Label: "Stars"}, {Value: hubSortUpdated, Label: "Last Updated"}}}).
						Changed() || changed
				})
			})
			if changed {
				a.searchCharts(0)
			}
		} else {
			a.repositoryMenu(c, v, refused)
		}
		ui.Box(c.Key("search")).Grow(1).Basis(220).MaxWidth(450).Children(func() {
			before := v.query
			field.SearchBar(c, &v.query, field.SearchBarProps{Placeholder: cond(v.hub, "Search ArtifactHub...", "Search charts...")})
			if v.query != before {
				a.searchCharts(chartDebounce)
			}
		})
		if v.hub {
			return
		}
		if choice.Checkbox(c.Key("all-versions"), &v.allVersions, "All versions", choice.CheckboxProps{}).Changed() {
			a.searchCharts(0)
		}
		if v.updatingAll {
			ui.Row(c.Key("updating")).Size(28, 28).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil) })
		} else if a.refreshButton(c.Key("update-all"), "Update all repositories", refused) {
			a.updateAllRepositories()
		}
	})
}

// refreshButton is a small icon button that says why it is off.
func (a *App) refreshButton(c *ui.Context, label, refused string) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Size(28, 28).Radius(8).Center().Disabled(refused != "").Tooltip(firstNonEmpty(refused, label))
	if b.Hovered() && refused == "" {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, lucide.RefreshCw()).FontSize(16).TextColor(cond(refused == "", p.Text2, p.TextDisabled))
	})
	return b.Clicked() && refused == ""
}

func (a *App) setCatalogSource(hub bool) {
	v := a.helm.catalog
	if v.hub == hub {
		return
	}
	v.hub = hub
	a.searchCharts(0)
}

func (a *App) repositoryMenu(c *ui.Context, v *chartCatalog, refused string) {
	p := a.pal()
	anchor := ui.ButtonBase(c.Key("repos")).Label("Repository").Row().Gap(8).Padding(7, 12).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Border(1, p.BorderLight)
	anchor.Background(cond(anchor.Hovered(), p.Hover, p.Elevated)).Children(func() {
		ui.Icon(c, lucide.Database()).FontSize(16).TextColor(p.Text3)
		ui.Text(c, firstNonEmpty(v.repo, "All Repositories")).FontSize(14).TextColor(p.Text).SingleLine()
		ui.Icon(c, lucide.ChevronDown()).FontSize(16).TextColor(p.Text3)
	})
	if anchor.Clicked() {
		v.repoMenu = !v.repoMenu
	}
	ui.PopoverBase(c.Key("repo-panel"), anchor, &v.repoMenu, func(panel ui.Element) {
		popupPanel(panel, p, 272, "Repositories").Children(func() {
			pick := func(name string) {
				v.repo, v.repoMenu = name, false
				v.rows.ScrollTo(0, ui.Start)
			}
			ui.Scroll(c.Key("rows")).MaxHeight(260).Children(func() {
				ui.Column(c).Padding(4).Children(func() {
					if menuRow(c.Key("all"), p, "All Repositories", v.repo == "") {
						pick("")
					}
					ui.Box(c).Height(1).MarginY(4).Background(p.Border)
					switch {
					case v.reposErr != nil:
						ui.Text(c, "Could not read the repositories: "+v.reposErr.Error()).FontSize(12).TextColor(p.Error).Padding(6, 8).Wrap()
					case len(v.repos) == 0:
						ui.Text(c, "No repositories configured").FontSize(13).TextColor(p.Text3).Padding(6, 8)
					}
					for _, r := range v.repos {
						ui.Row(c.Key("repo:" + r.Name)).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Column(c).AlignItems(ui.Stretch).Grow(1).Basis(0).MinWidth(0).Children(func() {
								if menuRow(c, p, r.Name, v.repo == r.Name) {
									pick(r.Name)
								}
							})
							if !r.LastUpdated.IsZero() {
								ui.Text(c, compactAge(r.LastUpdated)).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
							}
							if v.updating[r.Name] {
								ui.Row(c).Size(28, 28).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil) })
							} else if a.refreshButton(c.Key("update"), "Update "+r.Name, refused) {
								a.updateRepository(r.Name)
							}
						})
					}
				})
			})
		})
	})
}

// catalogEmpty fills the catalog with one message. Without an icon it is
// still loading.
func (a *App) catalogEmpty(c *ui.Context, icon *ui.SVG, title string, body func()) {
	p := a.pal()
	ui.Column(c.Key("empty")).Grow(1).Center().Gap(10).Children(func() {
		if icon == nil {
			feedback.Spin(c, feedback.SpinProps{}, nil)
			ui.Text(c, title).FontSize(14).TextColor(p.Text3)
			return
		}
		ui.Icon(c, icon).FontSize(48).TextColor(p.TextDisabled)
		ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text2)
		if body != nil {
			body()
		}
	})
}

// catalogColumns are the web UI's breakpoints.
func catalogColumns(width float32) int {
	switch {
	case width >= 1280:
		return 4
	case width >= 1024:
		return 3
	case width >= 768:
		return 2
	}
	return 1
}

func (a *App) localCharts(c *ui.Context, v *chartCatalog) {
	p := a.pal()
	charts := v.shownLocal()
	if len(charts) == 0 {
		a.catalogEmpty(c, lucide.CircleAlert(), "No charts found", func() {
			hint := func(s string) { ui.Text(c, s).FontSize(14).TextColor(p.Text3) }
			switch {
			case strings.TrimSpace(v.query) != "":
				hint("Try a different search term")
			case len(v.repos) == 0:
				hint("No Helm repositories configured.")
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					hint("Add repositories using")
					codeText(c, p, "helm repo add")
				})
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					hint("Or try searching on")
					if setLink(c, p, "to-hub", "ArtifactHub", false) {
						a.setCatalogSource(true)
					}
				})
			default:
				hint("Your repositories may be out of date.")
				if a.helmWriteAllowed("") && a.settingsButton(c.Key("update"), cond(v.updatingAll, "Updating…", "Update all repositories now"), setBrand, v.updatingAll) {
					a.updateAllRepositories()
				}
				if setLink(c, p, "to-hub", "Or browse ArtifactHub instead", false) {
					a.setCatalogSource(true)
				}
			}
		})
		return
	}
	w, _ := c.Size()
	cols := catalogColumns(w)
	rows, charts := catalogRows(charts, cols, v.repo == "")
	ui.List(c.Key("local"), &v.rows, len(rows), func(i int) {
		r := rows[i]
		if r.count > 0 {
			ui.Row(c).Gap(8).Padding(16, 16, 12, 16).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Database()).FontSize(16).TextColor(p.Text3)
				ui.Text(c, r.title).FontSize(14).FontWeight(500).TextColor(p.Text2)
				ui.Text(c, fmt.Sprintf("(%d)", r.count)).FontSize(12).TextColor(p.Text3)
			})
			return
		}
		cardLine(c, r, cols, i == 0, func(i int) { a.localChartCard(c, p, charts[i]) })
	}).Grow(1).Basis(0).MinHeight(0)
}

func cardLine(c *ui.Context, r catalogRow, cols int, first bool, card func(i int)) {
	ui.Row(c).Gap(12).Padding(cond[float32](first, 16, 0), 16, 12, 16).AlignItems(ui.Stretch).Children(func() {
		for i := r.from; i < r.from+cols; i++ {
			ui.Column(c.Key(i)).AlignItems(ui.Stretch).Grow(1).Basis(0).MinWidth(0).Children(func() {
				if i < r.to {
					card(i)
				}
			})
		}
	})
}

func (a *App) chartCard(c *ui.Context, p *palette, label string, pad float32, body func()) bool {
	b := ui.ButtonBase(c).Label(label).Column().AlignItems(ui.Stretch).Justify(ui.Start).Grow(1).Padding(pad).Radius(8).Border(1, p.BorderLight).Cursor(ui.CursorPointer)
	b.Background(p.Elevated.Alpha(cond[float32](b.Hovered(), 0.9, 0.4)))
	b.Children(body)
	return b.Clicked()
}

// chartLogo is the chart's picture, or a package where there is none.
func (a *App) chartLogo(c *ui.Context, p *palette, address string, size float32) {
	box := ui.Box(c).Size(size, size).Radius(4).Shrink(0).Center().Clip()
	img := a.remoteImage(address)
	if img == nil {
		box.Background(p.Hover).Children(func() { ui.Icon(c, lucide.Package()).FontSize(size / 2).TextColor(p.Text3) })
		return
	}
	box.Background(p.Elevated).Children(func() { ui.Image(c, img).Size(size-8, size-8).Fit(ui.Contain) })
}

func (a *App) localChartCard(c *ui.Context, p *palette, ch helm.ChartInfo) {
	if a.chartCard(c, p, "Install "+ch.Name+" "+ch.Version, 12, func() {
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			a.chartLogo(c, p, ch.Icon, 40)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, ch.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Shrink(1).MinWidth(0)
					if ch.Deprecated {
						appChip(c, p, "deprecated", p.Warning)
					}
				})
				version := ch.Version
				if ch.AppVersion != "" {
					version += "  |  App: " + ch.AppVersion
				}
				ui.Text(c, version).FontSize(12).TextColor(p.Text3).SingleLine()
			})
		})
		chartBlurb(c, p, ch.Description, 8)
	}) {
		a.startInstall(chartPick{repo: ch.Repository, chart: ch.Name, version: ch.Version}, a.openInstalled)
	}
}

func chartBlurb(c *ui.Context, p *palette, text string, top float32) {
	if text != "" {
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().MaxLines(2).MarginTop(top)
	}
}

// openInstalled shows the release an install just made. The notice is for a
// release in a namespace the page leaves out, which cannot be opened.
func (a *App) openInstalled(namespace, release string) {
	a.notice = "Installed " + release + " in " + namespace
	a.helm.charts = false
	onPage := a.page == pageHelm
	a.openHelmByName(namespace, release)
	if onPage {
		a.loadHelm()
	}
}

func (a *App) hubCharts(c *ui.Context, v *chartCatalog) {
	p := a.pal()
	hint := func(s string) func() {
		return func() { ui.Text(c, s).FontSize(14).TextColor(p.Text3) }
	}
	if strings.TrimSpace(v.query) == "" {
		a.catalogEmpty(c, lucide.Globe(), "Search ArtifactHub", hint("Enter a search term to find charts from the community"))
		return
	}
	if len(v.found) == 0 {
		a.catalogEmpty(c, lucide.CircleAlert(), "No charts found", hint("Try a different search term or adjust filters"))
		return
	}
	w, _ := c.Size()
	cols := catalogColumns(w)
	rows := cardLines(0, len(v.found), cols)
	ui.List(c.Key("hub"), &v.rows, len(rows), func(i int) {
		cardLine(c, rows[i], cols, i == 0, func(i int) { a.hubChartCard(c, p, v.found[i]) })
	}).Grow(1).Basis(0).MinHeight(0)
}

func (a *App) hubChartCard(c *ui.Context, p *palette, ch helm.ArtifactHubChart) {
	if a.chartCard(c, p, "Install "+ch.Name+" from "+ch.Repository.Name, 16, func() {
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			a.chartLogo(c, p, ch.LogoURL, 48)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, ch.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
				iconText(c, lucide.Building2(), hubPublisher(ch.Repository), p.Text3)
				iconText(c, lucide.Globe(), ch.Repository.Name, p.Text3)
			})
			ui.Column(c).AlignItems(ui.End).Gap(2).Shrink(0).MaxWidth(130).Children(func() {
				if ch.Stars > 0 {
					ui.Row(c).Padding(1, 8).Radius(4).Border(1, p.Border).Children(func() {
						iconText(c, lucide.Star(), fmt.Sprint(ch.Stars), p.Text)
					})
				}
				if ch.UpdatedAt > 0 {
					ui.Text(c, "Updated "+compactAge(time.Unix(ch.UpdatedAt, 0))).FontSize(12).TextColor(p.Text3).SingleLine()
				}
				ui.Text(c, "Version "+ch.Version).FontSize(12).TextColor(p.Text2).SingleLine()
			})
		})
		chartBlurb(c, p, ch.Description, 12)
		ui.Box(c).Grow(1)
		ui.Row(c).Gap(8).MarginTop(12).PaddingTop(12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderLight.Alpha(0.5)).Children(func() {
			if ch.Deprecated {
				appChip(c, p, "deprecated", p.Warning)
			}
			if len(ch.Keywords) > 0 {
				ui.Text(c, ch.Keywords[0]).FontSize(10).TextColor(p.Text3).Padding(2, 8).Radius(4).Background(p.Elevated).Border(1, p.BorderLight).SingleLine().MaxWidth(150)
			}
			ui.Box(c).Grow(1)
			mark := func(icon *ui.SVG, on bool, color ui.Color, yes, no string) {
				label := cond(on, yes, no)
				ui.Box(c.Key(yes)).Padding(6).Radius(4).Label(label).Tooltip(label).Background(cond(on, color.Alpha(0.15), p.Elevated.Alpha(0.5))).
					Children(func() { ui.Icon(c, icon).FontSize(16).TextColor(cond(on, color, p.TextDisabled)) })
			}
			mark(lucide.FileJson(), ch.HasSchema, p.Warning, "Has values schema", "No values schema")
			mark(lucide.PenTool(), ch.Signed, p.Info, "Signed package", "Not signed")
			mark(lucide.Shield(), ch.Repository.VerifiedPublisher, p.Success, "Verified publisher", "Not verified")
			mark(lucide.Star(), hubOfficial(ch), p.Success, "Official package", "Community package")
		})
	}) {
		a.startInstall(chartPick{repo: ch.Repository.Name, chart: ch.Name, version: ch.Version, hub: true}, a.openInstalled)
	}
}

func iconText(c *ui.Context, icon *ui.SVG, text string, color ui.Color) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Icon(c, icon).FontSize(12).TextColor(color).Shrink(0)
		ui.Text(c, text).FontSize(12).TextColor(color).SingleLine().Shrink(1).MinWidth(0)
	})
}

func codeText(c *ui.Context, p *palette, text string) {
	ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(p.Text).Padding(1, 6).Radius(4).Background(p.Elevated)
}
