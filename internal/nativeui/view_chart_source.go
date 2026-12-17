package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/helm"
)

// filterFrom is how many rows a list has before it gets a filter.
const filterFrom = 6

func (a *App) chartSourceView(c *ui.Context, r *helmRelease) {
	d := r.source
	if d == nil {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("chart-source"), p, "Choose chart source", 576, func(panel ui.Element, close func()) {
		_, h := c.Size()
		panel.Height(min(576, h*0.85))
		a.sourceHeader(c, p, d, close)
		if d.view != sourcesManual {
			a.sourceTabs(c, p, d)
		}
		ui.Column(c.Key(int(d.view))).Grow(1).Basis(0).MinHeight(0).Children(func() {
			switch d.view {
			case sourcesPublic:
				a.publicSources(c, p, d)
			case sourcesManual:
				a.manualSource(c, p, d)
			default:
				a.addedSources(c, p, d)
			}
		})
	})
	if !open && r.source == d {
		r.source = nil
	}
}

// sourcesManaged reports whether the sources come from Radar's deployment
// and cannot be changed here.
func (a *App) sourcesManaged() bool {
	caps := a.capsFor("")
	return caps != nil && caps.ConfigManagement == "operator"
}

func (a *App) sourceHeader(c *ui.Context, p *palette, d *chartSourceDialog, close func()) {
	ui.Column(c).Shrink(0).Gap(8).Padding(14, 16, 12, 16).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, cond(d.view == sourcesManual, "Add chart source", "Choose chart source")).FontSize(16).FontWeight(600).TextColor(p.Text).Grow(1)
			if dialogClose(c) {
				close()
			}
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if d.loading || d.busy {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
			ui.Text(c, strings.TrimPrefix(d.chart+" · "+d.statusLine(), " · ")).FontSize(12).TextColor(p.Text3).Wrap().Selectable().MinWidth(0)
		})
		if st := d.status; !d.loading && (st == nil || st.Changing) &&
			setLink(c, p, "reread", cond(st == nil, "Retry", "Refresh source state"), false) {
			a.loadChartSource(d)
		}
		if note := d.issueNote(); note != "" {
			setSmall(c, p, note)
		}
		if d.problem != "" {
			feedback.Alert(c.Key("problem"), "The upgrade was not applied", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Description: d.problem, Selectable: true})
		}
		if d.listErr != nil {
			setWarn(c, p, "Could not read the configured sources: "+d.listErr.Error())
		}
		if a.sourcesManaged() {
			setHint(c, p, "The chart sources are set where Radar is deployed (helm.ociSources), so they cannot be changed here.")
		}
	})
}

func (a *App) sourceTabs(c *ui.Context, p *palette, d *chartSourceDialog) {
	ui.Row(c).Shrink(0).Gap(20).PaddingX(16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		for i, label := range []string{"My Repos", "ArtifactHub"} {
			on := d.view == chartSourceView(i)
			b := ui.ButtonBase(c.Key(label)).Label(label).Column().AlignItems(ui.Stretch).Cursor(ui.CursorPointer).AccessSelected(on)
			b.Children(func() {
				ui.Text(c, label).FontSize(14).TextColor(cond(on || b.Hovered(), p.Text, p.Text2)).PaddingY(8)
				line := ui.Box(c).Height(2)
				if on {
					line.Background(p.Accent)
				}
			})
			if b.Clicked() && !on {
				d.view, d.filter, d.sel = chartSourceView(i), "", ""
			}
		}
	})
}

// sourceChoice is one source to choose: its name with what is known of it, and
// its address.
func sourceChoice(c *ui.Context, p *palette, label, title, note, address, warn string, badges []string, on bool) bool {
	b := ui.ButtonBase(c).Label(label).Column().AlignItems(ui.Stretch).Gap(4).Padding(12, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).
		Cursor(ui.CursorPointer).AccessSelected(on)
	switch {
	case on:
		b.Background(p.Active)
	case b.Hovered():
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Row(c).Wrap().GapX(8).GapY(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
			if note != "" {
				ui.Text(c, note).FontSize(12).TextColor(p.Text3)
			}
			for _, s := range badges {
				appChip(c.Key(s), p, s, p.Text2)
			}
		})
		ui.Text(c, address).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap()
		if warn != "" {
			ui.Text(c, warn).FontSize(12).TextColor(p.Warning)
		}
	})
	return b.Clicked()
}

func sourceFooter(c *ui.Context, p *palette, body func()) {
	ui.Column(c.Key("footer")).Shrink(0).Gap(8).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(body)
}

func (a *App) manualLink(c *ui.Context, p *palette, d *chartSourceDialog) {
	if setLink(c, p, "manual", cond(d.view == sourcesManual, "Back to sources", "Add manually"), false) {
		d.view = cond(d.view == sourcesManual, sourcesAdded, sourcesManual)
	}
}

func (a *App) addedSources(c *ui.Context, p *palette, d *chartSourceDialog) {
	all := d.choices()
	if len(all) > filterFrom {
		sourceFilter(c, p, &d.filter, "Filter by name or address", func() { d.sel = "" })
	}
	q := strings.ToLower(strings.TrimSpace(d.filter))
	missing, selected := d.missing(), d.selected()
	ui.Scroll(c.Key("list")).TrackScroll(&d.scroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Children(func() {
			shown := 0
			for _, s := range all {
				if !strings.Contains(strings.ToLower(s.Reference+" "+s.URL), q) {
					continue
				}
				shown++
				key := sourceKey(s)
				recorded := d.status.Recorded != nil && sourceKey(*d.status.Recorded) == key
				title, note := s.Reference, "Configured repository"
				if s.Type == "oci" {
					title, note = "OCI chart", "Registered source"
				}
				if recorded {
					note = cond(d.status.Confirmed, "Current source", "Last recorded source")
				}
				warn := ""
				if recorded && !d.status.Configured {
					warn = "Not configured here"
				} else if indexUnavailable(d.status, key) {
					warn = "Refresh its index in Helm Catalog"
				}
				address := firstNonEmpty(s.URL, s.Reference)
				if sourceChoice(c.Key(key), p, "Choose configured source: "+address, title, note, address, warn, nil, d.sel == key) {
					d.sel = key
				}
			}
			if shown == 0 && d.status != nil {
				ui.Column(c.Key("none")).Padding(48, 16).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, cond(q != "", "No matching sources.", "No configured sources found.")).FontSize(14).TextColor(p.Text2)
					if q == "" && d.chart != "" && a.settingsButton(c.Key("public"), "Find a public source", setBrand, false) {
						d.view, d.sel = sourcesPublic, ""
					}
				})
			}
		})
	})
	sourceFooter(c, p, func() {
		isMissing := selected != nil && missing != nil && sourceKey(*selected) == sourceKey(*missing)
		switch {
		case isMissing:
			name := freeRepositoryName(missing.Reference, d.repos)
			switch {
			case name == "":
				setHint(c, p, "Radar picks a repository name from the address.")
			case name == missing.Reference:
				setHint(c, p, "Saved in Helm as "+name+".")
			default:
				setHint(c, p, "Saved in Helm as "+name+". The name "+missing.Reference+" is already taken or needs normalization.")
			}
		case d.canRecord(selected):
			setHint(c, p, "Radar compares the chart information Helm saved. Matching copies can come from more than one publisher.")
		case selected != nil:
			setHint(c, p, "Review the chart version, settings and resource changes before applying.")
		}
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			a.manualLink(c, p, d)
			ui.Box(c).Grow(1)
			if isMissing {
				label := cond(d.status.Confirmed, "Add repository and use it", "Add repository")
				if a.settingsButton(c.Key("add"), label, setBrand, d.waiting() || a.sourcesManaged()) {
					a.addMissing(d)
				}
				return
			}
			if d.canRecord(selected) && setLink(c, p, "record", "Check and record source", d.waiting()) {
				a.recordSource(d, *selected)
			}
			if d.status != nil && d.status.Revision > 0 && a.settingsButton(c.Key("use"), "Select for upgrade", setBrand, selected == nil || d.waiting()) {
				a.upgradeFrom(d, *selected)
			}
		})
	})
}

func indexUnavailable(st *helm.ChartSourceStatus, key string) bool {
	for _, s := range st.Suggestions {
		if sourceKey(s.Source) == key {
			return s.State == "index_unavailable"
		}
	}
	return false
}

func sourceFilter(c *ui.Context, p *palette, text *string, placeholder string, changed func()) {
	ui.Box(c.Key("filter")).Shrink(0).Padding(12, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		before := *text
		field.SearchBar(c, text, field.SearchBarProps{Placeholder: placeholder})
		if *text != before {
			changed()
		}
	})
}

func (a *App) manualSource(c *ui.Context, p *palette, d *chartSourceDialog) {
	managed := a.sourcesManaged()
	ui.Scroll(c.Key("form")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(16).Gap(16).Children(func() {
			kind := cond(d.oci, 1, 0)
			ui.Row(c).Children(func() {
				a.segmented(c.Key("kind"), []string{"Helm repository", "OCI registry"}, &kind, func(i int) { d.oci = i == 1 })
			})
			if d.oci {
				setField(c, p, "OCI prefix", "", &d.prefix, "oci://registry.example.com/charts")
			} else {
				setField(c, p, "Repository name", "", &d.name, "Repository name")
				setField(c, p, "Repository address", "", &d.address, "https://charts.example.com")
			}
			setHint(c, p, "After adding a source, choose it for an upgrade or check and record it for this release.")
			if d.oci && len(d.prefixes) > 0 {
				ui.Column(c.Key("registered")).Gap(4).Children(func() {
					setHint(c, p, "Registered OCI prefixes")
					for _, s := range d.prefixes {
						ui.Row(c.Key(s)).Gap(8).PaddingY(6).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
							ui.Text(c, s).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
							if !managed && !d.busy && a.iconButton(c.Key("remove"), lucide.Trash2(), "Remove "+s, p.Text2) {
								a.removeOCISource(d, s)
							}
						})
					}
				})
			}
		})
	})
	sourceFooter(c, p, func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			a.manualLink(c, p, d)
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("submit"), cond(d.oci, "Register OCI source", "Add repository"), setBrand, managed || d.busy || !d.manualReady()) {
				a.submitManualSource(d)
			}
		})
	})
}

func (a *App) publicSources(c *ui.Context, p *palette, d *chartSourceDialog) {
	if !d.started {
		ui.Column(c.Key("start")).Grow(1).Center().Gap(12).Padding(24).Children(func() {
			ui.Text(c, "Find public repositories for "+d.chart+".").FontSize(14).TextColor(p.Text2)
			if a.settingsButton(c.Key("search"), "Search ArtifactHub", setBrand, d.chart == "") {
				a.searchPublicSources(d, 0)
			}
			setHint(c, p, "Only the chart name is sent.")
		})
		sourceFooter(c, p, func() { a.manualLink(c, p, d) })
		return
	}
	found := publicListings(d.found, d.chart)
	ui.Column(c.Key("notes")).Shrink(0).Gap(8).Padding(12, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		setSmall(c, p, "Matching names and ArtifactHub badges do not prove where this release was installed from.")
		if d.searching {
			setSmall(c, p, "Searching ArtifactHub...")
		}
		if d.foundErr != nil {
			setWarn(c, p, "Could not search ArtifactHub. You can still add a source manually. "+d.foundErr.Error())
			if setLink(c, p, "retry", "Retry search", d.searching) {
				a.searchPublicSources(d, d.offset)
			}
		}
	})
	if len(found) > filterFrom {
		sourceFilter(c, p, &d.filter, "Filter this page by publisher or address", func() { d.sel = "" })
	}
	q := strings.ToLower(strings.TrimSpace(d.filter))
	var selected *publicListing
	ui.Scroll(c.Key("results")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Children(func() {
			shown := 0
			for _, l := range found {
				r := l.chart.Repository
				if !strings.Contains(strings.ToLower(strings.Join([]string{r.Name, r.DisplayName, hubPublisher(r), r.OrganizationName, r.UserAlias, l.address}, " ")), q) {
					continue
				}
				shown++
				title := firstNonEmpty(r.DisplayName, r.Name)
				publisher := hubPublisher(r)
				var badges []string
				if d.configured(l) {
					badges = append(badges, "Configured")
				}
				if hubOfficial(l.chart) {
					badges = append(badges, cond(l.chart.Official, "ArtifactHub official package", "ArtifactHub official repository"))
				}
				if r.VerifiedPublisher {
					badges = append(badges, "ArtifactHub verified publisher")
				}
				if sourceChoice(c.Key(l.address), p, "Choose source: "+l.address, title, cond(publisher != title, publisher, ""), l.address, "", badges, d.sel == l.address) {
					d.sel = l.address
				}
				if d.sel == l.address {
					selected = &l
				}
			}
			if shown == 0 && d.foundOK {
				ui.Text(c, cond(q != "", "No matching sources on this page.",
					"No exact chart-name matches on this page. Try another page or add a source manually.")).FontSize(14).TextColor(p.Text2).Padding(16).Wrap()
			}
		})
	})
	if d.foundOK {
		ui.Row(c.Key("pages")).Shrink(0).Padding(8, 16).AlignItems(ui.Center).Justify(ui.SpaceBetween).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			if setLink(c, p, "previous", "Previous results", d.offset == 0) {
				a.searchPublicSources(d, d.offset-hubPageSize)
			}
			ui.Text(c, fmt.Sprintf("Search page %d", d.offset/hubPageSize+1)).FontSize(12).TextColor(p.Text3)
			if setLink(c, p, "next", "Next results", len(d.found) < hubPageSize) {
				a.searchPublicSources(d, d.offset+hubPageSize)
			}
		})
	}
	sourceFooter(c, p, func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			a.manualLink(c, p, d)
			ui.Box(c).Grow(1)
			label, blocked := "Add repository", true
			if selected != nil {
				configured := d.configured(*selected)
				blocked = !configured && (d.waiting() || a.sourcesManaged())
				switch {
				case configured:
					label = "Show in My Repos"
				case selected.prefix != "":
					label = "Register OCI source"
				}
			}
			if a.settingsButton(c.Key("add"), label, setBrand, blocked) {
				a.addPublicSource(d, *selected)
			}
		})
	})
}
