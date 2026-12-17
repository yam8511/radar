package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
)

const (
	trivyInstallURL  = "https://aquasecurity.github.io/trivy-operator/latest/getting-started/installation/"
	vulnDescription  = "Known CVEs in the images that run now, from Trivy Operator's reports."
	seriousRiskTip   = "Only rows affecting a workload that is privileged, has host access or runs as root. Leaves out may run as root and privilege escalation, which mark most workloads."
	trivyNumbersNote = "Reports list what was known when each image was scanned, after Trivy's own filters. A CVE counts once per package version in an image, and findings Trivy left unrated are rated from their CVSS score, so totals can differ from the summaries in Trivy's reports."
)

// vulnsPage is the web UI's Vulnerabilities tab of Checks
// (web/src/components/audit/VulnerabilitiesView.tsx).
func (a *App) vulnsPage(c *ui.Context, tk *theme.Tokens) {
	v := a.vulns
	// Another workload's or namespace's rows would pass for this one's. They go
	// here and not when the read starts, which a button of their table may do.
	if v.data != nil && !v.query.sameSubject(a.vulnQuery()) {
		v.data = nil
	}
	p := a.pal()
	served, known := a.vulnReportsServed()
	noScanner := (known && !served) || (v.data == nil && vulnKindUnknown(v.err))
	if !noScanner && !v.loading && !v.at.IsZero() {
		if left := v.vulnDue(c.Now()); left > 0 {
			c.After(left)
		} else {
			v.rechecked = true
			a.loadVulns()
		}
	}
	// Trivy Operator was installed while the page was open.
	if !noScanner && !v.loading && v.at.IsZero() && v.gen > 0 {
		a.loadVulns()
	}
	ui.Scroll(c.Key("vuln-scroll")).TrackScroll(&v.scroll).Fill().Children(func() {
		ui.Column(c).Padding(16).Gap(16).Children(func() {
			pageHeader(c, tk, "Vulnerabilities", cond(noScanner, vulnDescription, ""), v.loading, func() {
				if v.data != nil && !noScanner {
					a.vulnHeaderActions(c, p)
				}
			})
			a.java4Panel(c, p)
			switch {
			case noScanner:
				a.noScannerCard(c, p)
			case v.data == nil && v.err != nil:
				gpuEmptyState(c, p, false, "Couldn't read vulnerability reports", v.err.Error(), func() {
					if a.brandButton(c.Key("retry"), "Retry") {
						v.retries = 0
						a.loadVulns()
					}
				})
			case v.data == nil:
				gpuEmptyState(c, p, true, "Reading vulnerability reports…", "", nil)
			default:
				a.vulnTriage(c, p)
				a.vulnCoverage(c, p)
				a.vulnBody(c, p)
			}
		})
	})
}

func (a *App) vulnHeaderActions(c *ui.Context, p *palette) {
	v := a.vulns
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Updated "+updatedAgo(v.at)).FontSize(12).TextColor(p.Text3)
		if a.iconButton(c.Key("refresh"), lucide.RefreshCw(), "Refresh vulnerabilities", p.Text2) {
			a.loadVulns()
		}
		a.vulnPageMenu(c.Key("menu"), p)
	})
}

// vulnPageMenu downloads the view or every finding as CSV, and turns the
// view's optional columns on and off.
func (a *App) vulnPageMenu(c *ui.Context, p *palette) {
	v := a.vulns
	b := ui.ButtonBase(c).Label("More actions").Size(28, 28).Center().Radius(6).Cursor(ui.CursorPointer)
	if b.Hovered() || v.pageMenu {
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Icon(c, lucide.EllipsisVertical()).FontSize(16).TextColor(p.Text2) })
	if b.Clicked() {
		v.pageMenu = !v.pageMenu
	}
	if !v.pageMenu {
		return
	}
	ui.PopoverBase(c.Key("panel"), b, &v.pageMenu, func(panel ui.Element) {
		popupPanel(panel, p, 268, "More actions").Children(func() {
			ui.Column(c).Padding(4).Children(func() {
				blocked := cond(v.filter.kev && v.kevRefused, kevDownloadBlocked, "")
				download := func(as vulnBy, label string) {
					off := blocked != "" || v.exporting != ""
					r := ui.ButtonBase(c.Key("csv:"+string(as))).Label(label).Row().FillWidth().Gap(8).Padding(6, 8).Radius(4).
						AlignItems(ui.Center).Justify(ui.Start).Disabled(off).Opacity(cond[float32](off, 0.5, 1))
					if !off {
						r.Cursor(ui.CursorPointer)
					}
					if blocked != "" {
						r.Tooltip(blocked)
					}
					if r.Hovered() && !off {
						r.Background(p.Hover)
					}
					r.Children(func() {
						if v.exporting == as {
							feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
						} else {
							ui.Icon(c, lucide.FileSpreadsheet()).FontSize(14).TextColor(p.Text2)
						}
						ui.Text(c, label).FontSize(13).TextColor(p.Text).SingleLine()
					})
					if r.Clicked() {
						v.pageMenu = false
						a.downloadVulnCSV(as)
					}
				}
				if a.SaveText != nil {
					download(v.by, "Download "+vulnViewLabel(v.by)+" as CSV")
					download(vulnerabilities.ViewFindings, "Download all findings as CSV")
				}
				first := true
				for _, col := range vulnColumns[v.by] {
					if v.data.View != v.by || !col.has(v.data) {
						continue
					}
					if first && a.SaveText != nil {
						ui.Box(c.Key("rule")).Height(1).MarginY(4).Background(p.Border)
					}
					first = false
					label := "Show " + col.label
					hint, tip := "", ""
					if col.key == "workload.owner" {
						hint, tip, _ = ownerColumnNote(v.data)
					}
					ui.Column(c.Key("col:" + col.key)).Children(func() {
						if menuRow(c, p, label, slices.Contains(a.vulnCols, col.key)) {
							a.toggleVulnColumn(col.key)
						}
						if hint != "" {
							ui.Text(c, hint).FontSize(11).TextColor(p.Text3).Padding(0, 8, 4, 30).Tooltip(tip)
						}
					})
				}
			})
		})
	})
}

func vulnViewLabel(by vulnBy) string {
	for _, w := range vulnViews {
		if w.key == by {
			return w.label
		}
	}
	return string(by)
}

func (a *App) noScannerCard(c *ui.Context, p *palette) {
	ui.Column(c.Key("no-scanner")).Gap(16).Padding(24).Radius(16).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Icon(c, lucide.ShieldAlert()).FontSize(20).TextColor(p.Text3).MarginTop(2).Shrink(0)
			ui.Column(c).Gap(4).MinWidth(0).Children(func() {
				ui.Text(c, "Trivy Operator isn't installed in this cluster").FontSize(16).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "Radar reads the vulnerability reports Trivy Operator writes for each running image. With it installed, this page shows:").
					FontSize(14).TextColor(p.Text2).Wrap().MaxWidth(672)
			})
		})
		ui.Column(c).Gap(6).PaddingLeft(32).Children(func() {
			for _, s := range []string{
				"The package upgrades that clear the most Critical and High CVEs",
				"Every image, CVE and workload, worst first",
				"Which affected workloads have a route from outside the cluster",
				"CSV downloads for a compliance tracker or a ticket import",
			} {
				ui.Text(c, "•  "+s).FontSize(14).TextColor(p.Text2).Wrap()
			}
		})
		ui.Row(c).Gap(16).PaddingLeft(32).AlignItems(ui.Center).Wrap().Children(func() {
			if a.OpenURL != nil && a.brandButton(c.Key("install"), "Install Trivy Operator") {
				a.openExternal(trivyInstallURL)
			}
			ui.Text(c, "Findings appear here once Trivy has scanned your workloads.").FontSize(12).TextColor(p.Text3)
		})
	})
}

func vulnSevColor(p *palette, s vulnSeverity) ui.Color {
	switch s {
	case vulnerabilities.SeverityCritical:
		return p.Error
	case vulnerabilities.SeverityHigh:
		return p.Alert
	case vulnerabilities.SeverityMedium:
		return p.Warning
	case vulnerabilities.SeverityLow:
		return p.Info
	}
	return p.Text3
}

// sevStrip is the stacked bar of findings per severity.
func sevStrip(c *ui.Context, p *palette, n vulnCounts) {
	total := float32(totalFindings(n))
	ui.Box(c).Height(6).Radius(3).Clip().Background(p.Elevated).Draw(func(pt *ui.Painter, r ui.Rect) {
		x := r.X
		for _, s := range vulnSeverities {
			if k := countOf(n, s.key); k > 0 {
				w := r.W * float32(k) / total
				pt.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, vulnSevColor(p, s.key), 0)
				x += w
			}
		}
	})
}

// vulnTriage is the headline, the severity distribution and the filters.
func (a *App) vulnTriage(c *ui.Context, p *palette) {
	v := a.vulns
	ui.Column(c.Key("triage")).Gap(14).Padding(16).Radius(16).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.End).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { a.vulnHeadline(c, p) })
			ui.Box(c.Key("search")).Width(288).Shrink(1).MinWidth(160).Children(func() {
				before := v.filter.text
				field.SearchBar(c, &v.filter.text, field.SearchBarProps{Placeholder: "Image, CVE, package or workload"})
				if v.filter.text != before {
					a.vulnTextChanged()
				}
			})
		})
		known := findingsCertainty(v.data) != vulnUnknown
		if known && totalFindings(v.data.Summary.Counts) > 0 {
			sevStrip(c.Key("strip"), p, v.data.Summary.Counts)
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			a.vulnFilters(c, p, known)
			ui.Box(c).Grow(1)
			sel := slices.IndexFunc(vulnViews, func(w struct {
				key         vulnBy
				label, name string
			}) bool {
				return w.key == v.by
			})
			labels := make([]string, len(vulnViews))
			for i, w := range vulnViews {
				labels[i] = w.label
			}
			a.segmented(c.Key("by"), labels, &sel, func(i int) {
				a.setVulns(func(v *vulnView) { v.by = vulnViews[i].key })
			})
		})
	})
}

// vulnHeadline is how many images have Critical CVEs, over the other totals.
// Each is a lower bound while anything is unscanned or unread.
func (a *App) vulnHeadline(c *ui.Context, p *palette) {
	d := a.vulns.data
	s := d.Summary
	certainty := findingsCertainty(d)
	if certainty == vulnUnknown {
		text := "Findings unknown"
		if len(d.Coverage.Gaps) == 0 {
			text = "No running image is scanned yet"
			if s.ImagesUnscanned > 0 {
				text += fmt.Sprintf(" · %d not scanned", s.ImagesUnscanned)
			}
		}
		ui.Text(c, text).FontSize(14).TextColor(p.Text2)
		return
	}
	bound := cond(certainty == vulnLowerBound, "≥ ", "")
	ui.Row(c).Gap(8).AlignItems(ui.Baseline).Wrap().Children(func() {
		n := ui.Text(c, bound+groupedInt(s.ImagesWithCritical)).Font(fontMono).FontSize(24).FontWeight(600).TextColor(p.Text)
		if bound != "" {
			n.Tooltip("At least: some running images have no report, or some reports aren't readable")
		}
		ui.Text(c, cond(s.ImagesWithCritical == 1, "image", "images")+" with Critical CVEs").FontSize(14).TextColor(p.Text2)
		of := fmt.Sprintf("· of %d scanned", s.ImagesScanned)
		if s.ImagesUnscanned > 0 {
			of += fmt.Sprintf(", %d not scanned yet", s.ImagesUnscanned)
		}
		ui.Text(c, of).FontSize(14).TextColor(p.Text3)
	})
	line := fmt.Sprintf("%s%d Critical and High CVEs with a fix · %s%d of %d workloads with Critical or High",
		bound, s.FixableCriticalHighCVEs, bound, s.WorkloadsWithCriticalOrHigh, s.Workloads)
	if slices.ContainsFunc(d.Coverage.Gaps, vulnNamesOnly) {
		line += " (a Deployment may count once per ReplicaSet)"
	}
	ui.Text(c, line).FontSize(12).TextColor(p.Text3).Wrap()
}

type vulnChip struct {
	label, tip string
	icon       *ui.SVG
	count      int // −1 for none
	on, danger bool
	caret      bool
	// inert chips say why they can't filter.
	inert bool
}

// vulnPill is the web UI's FilterPill.
func (a *App) vulnPill(c *ui.Context, s vulnChip) ui.Element {
	p := a.pal()
	b := ui.ButtonBase(c).Label(s.label).Row().Gap(6).Padding(5, 10).Radius(6).AlignItems(ui.Center).Shrink(0).Border(1, p.BorderLight).AccessSelected(s.on)
	fg := p.Text2
	accent := cond(s.danger, p.Error, p.Text)
	switch {
	case s.inert:
		fg = p.Text3
		b.BorderStyle(ui.BorderDashed)
	case s.on:
		fg = cond(s.danger, p.Error, p.Text)
		b.Background(accent.Alpha(0.10)).Border(1, accent.Alpha(0.25)).Cursor(ui.CursorPointer)
	default:
		b.Cursor(ui.CursorPointer)
		if b.Hovered() {
			fg = p.Text
			b.Background(p.Hover)
		}
	}
	if s.tip != "" {
		b.Tooltip(s.tip)
	}
	b.Children(func() {
		if s.icon != nil {
			ui.Icon(c, s.icon).FontSize(13).TextColor(fg)
		}
		ui.Text(c, s.label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
		if s.count >= 0 {
			ui.Text(c, groupedInt(s.count)).FontSize(12).TextColor(p.Text3).SingleLine()
		}
		if s.caret {
			ui.Icon(c, lucide.ChevronDown()).FontSize(13).TextColor(p.Text3)
		}
	})
	return b
}

func (a *App) vulnFilters(c *ui.Context, p *palette, known bool) {
	v := a.vulns
	d, f := v.data, &v.filter
	if known {
		a.severityFilter(c.Key("severity"), p)
		ui.Box(c).Width(1).Height(20).MarginX(6).Background(p.Border)
	}
	toggle := func(on *bool) { a.setVulns(func(*vulnView) { *on = !*on }) }
	if d.Intel != nil && (d.Summary.ImagesScanned > 0 || f.kev) {
		a.kevChip(c.Key("kev"), func() { toggle(&f.kev) })
	}
	if d.Exposure != nil && a.vulnPill(c.Key("exposed"), vulnChip{label: "Exposed", tip: exposedChipTip, icon: lucide.Globe(), count: -1, on: f.exposed}).Clicked() {
		toggle(&f.exposed)
	}
	if d.PodRisk != nil {
		serious := sameRisks(f.risks, seriousRisks())
		if serious || slices.ContainsFunc(seriousRisks(), func(r vulnRisk) bool { return d.PodRisk.Counts[r] > 0 }) {
			if a.vulnPill(c.Key("serious"), vulnChip{label: "Serious risk", tip: seriousRiskTip, count: -1, on: serious}).Clicked() {
				a.setVulns(func(*vulnView) { f.risks = cond(serious, nil, seriousRisks()) })
			}
		}
	}
	a.moreVulnFilters(c.Key("more"), p, known)
	if w := f.workload; w != nil {
		ui.Row(c.Key("workload")).Gap(6).Padding(4, 6, 4, 12).Radius(999).AlignItems(ui.Center).Shrink(0).
			Background(p.Selection).Border(1, p.SelectionBorder).Children(func() {
			ui.Text(c, w.Name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
			ui.Text(c, w.Kind+" · "+w.Namespace).FontSize(12).TextColor(p.Text3).SingleLine()
			x := ui.ButtonBase(c.Key("x")).Label("Show every workload").Padding(2).Radius(999).Cursor(ui.CursorPointer)
			x.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(p.Text2) })
			if x.Clicked() {
				a.setVulns(func(*vulnView) { f.workload = nil })
			}
		})
	}
}

// kevChip filters by the KEV catalog. Without it the chip stays, inert, and
// says why, so the page never reads as having no known exploited CVEs.
func (a *App) kevChip(c *ui.Context, toggle func()) {
	v := a.vulns
	in := v.data.Intel
	if !feedReady(in.KEV) {
		label := cond(in.KEV.State == "loading", "Loading KEV data", "Known exploited · no data")
		a.vulnPill(c, vulnChip{label: label, tip: feedNote("KEV", in.KEV), icon: lucide.Flame(), count: -1, inert: true})
		return
	}
	icon := lucide.Flame
	if in.KEV.Stale {
		icon = lucide.TriangleAlert
	}
	if a.vulnPill(c, vulnChip{label: "Known exploited", tip: strings.TrimSpace(kevChipTip + " " + feedStatusText(in)), icon: icon(),
		count: cond(v.data.Summary.ImagesScanned > 0, v.data.Summary.KEVCVEs, -1), on: v.filter.kev && !v.kevRefused, danger: true}).Clicked() {
		toggle()
	}
}

// filterDropdown is a chip that opens a panel of filters below it.
func (a *App) filterDropdown(c *ui.Context, p *palette, label, title string, on bool, open *bool, width float32, clear func(), body func()) {
	b := a.vulnPill(c, vulnChip{label: label, count: -1, on: on || *open, caret: true})
	if b.Clicked() {
		*open = !*open
	}
	if !*open {
		return
	}
	ui.PopoverBase(c.Key("panel"), b, open, func(panel ui.Element) {
		popupPanel(panel, p, width, title).Children(func() {
			ui.Column(c).Padding(4).Children(body)
			ui.Row(c).Padding(4, 8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				if clear == nil {
					ui.Text(c, "Nothing selected").FontSize(12).TextColor(p.Text3)
				} else if quietButton(c.Key("clear"), "Clear all", 12, p.Text2, p.Text) {
					clear()
				}
				ui.Box(c).Grow(1)
				if quietButton(c.Key("done"), "Done", 12, p.Text2, p.Text) {
					*open = false
				}
			})
		})
	})
}

func checkRow(c *ui.Context, p *palette, label string, count int, help string, on bool) bool {
	checked := on
	ui.Column(c).Padding(6, 8).Radius(4).Children(func() {
		choice.Checkbox(c.Key("box"), &checked, cond(count >= 0, fmt.Sprintf("%s (%s)", label, groupedInt(count)), label), choice.CheckboxProps{})
		if help != "" {
			ui.Text(c, help).FontSize(12).TextColor(p.Text3).Wrap().PaddingLeft(24)
		}
	})
	return checked != on
}

func toggled[T comparable](list []T, x T) []T {
	if i := slices.Index(list, x); i >= 0 {
		return slices.Delete(slices.Clone(list), i, i+1)
	}
	return append(slices.Clone(list), x)
}

func (a *App) severityFilter(c *ui.Context, p *palette) {
	v := a.vulns
	sel := v.filter.severities
	label := "Severity"
	if len(sel) == 1 {
		label = vulnSevLabel(sel[0])
	} else if len(sel) > 1 {
		label = fmt.Sprintf("Severity: %d", len(sel))
	}
	set := func(next []vulnSeverity) { a.setVulns(func(v *vulnView) { v.filter.severities = next }) }
	var clear func()
	if len(sel) > 0 {
		clear = func() { set(nil) }
	}
	a.filterDropdown(c, p, label, "Severity", len(sel) > 0, &v.sevMenu, 232, clear, func() {
		for _, s := range vulnSeverities {
			if checkRow(c.Key(string(s.key)), p, s.label, countOf(v.data.Summary.Counts, s.key), "", slices.Contains(sel, s.key)) {
				set(toggled(sel, s.key))
			}
		}
	})
}

func vulnSevLabel(s vulnSeverity) string {
	for _, x := range vulnSeverities {
		if x.key == s {
			return x.label
		}
	}
	return string(s)
}

// moreVulnFilters holds the filters most views need less often. Each is
// offered only where the view and the answer can apply it.
func (a *App) moreVulnFilters(c *ui.Context, p *palette, known bool) {
	v := a.vulns
	d, f := v.data, &v.filter
	fix := known && v.by != vulnerabilities.ViewFix
	eol := f.eol || d.Summary.ImagesOSEndOfLife > 0
	risk := d.PodRisk != nil && (len(f.risks) > 0 || slices.ContainsFunc(vulnRisks, func(r riskFactor) bool { return d.PodRisk.Counts[r.key] > 0 }))
	if !fix && !eol && !risk {
		return
	}
	on := 0
	for _, x := range []bool{fix && f.fixable, f.eol, len(f.risks) > 0 && !sameRisks(f.risks, seriousRisks())} {
		if x {
			on++
		}
	}
	label := cond(on > 0, fmt.Sprintf("More filters · %d", on), "More filters")
	var clear func()
	if f.fixable || f.eol || len(f.risks) > 0 {
		clear = func() { a.setVulns(func(*vulnView) { f.fixable, f.eol, f.risks = false, false, nil }) }
	}
	a.filterDropdown(c, p, label, "More filters", on > 0, &v.moreMenu, 296, clear, func() {
		if fix && checkRow(c.Key("fixable"), p, "Fix available", -1, "Only findings the scanner lists a fixed release for.", f.fixable) {
			a.setVulns(func(*vulnView) { f.fixable = !f.fixable })
		}
		if eol && checkRow(c.Key("eol"), p, "OS end of life", d.Summary.ImagesOSEndOfLife,
			"Only images whose OS release Trivy reports as end of life. Images not scanned yet stay listed: their OS is unknown.", f.eol) {
			a.setVulns(func(*vulnView) { f.eol = !f.eol })
		}
		if !risk {
			return
		}
		ui.Text(c, "RISK FACTORS").FontSize(11).FontWeight(600).TextColor(p.Text3).Padding(8, 8, 2, 8)
		for _, r := range vulnRisks {
			if checkRow(c.Key(string(r.key)), p, r.label, d.PodRisk.Counts[r.key], "", slices.Contains(f.risks, r.key)) {
				a.setVulns(func(*vulnView) { f.risks = toggled(f.risks, r.key) })
			}
		}
	})
}

// vulnCoverage says how old the scans are, how many rows match, how they are
// sorted, and everything that makes the totals less than the whole.
func (a *App) vulnCoverage(c *ui.Context, p *palette) {
	v := a.vulns
	d := v.data
	s := d.Summary
	ui.Column(c.Key("coverage")).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			note := func(key string, icon *ui.SVG, text, tip string, color ui.Color) {
				ui.Row(c.Key(key)).Gap(4).AlignItems(ui.Center).Shrink(0).Tooltip(tip).Children(func() {
					if icon != nil {
						ui.Icon(c, icon).FontSize(13).TextColor(color)
					}
					if text != "" {
						ui.Text(c, text).FontSize(12).TextColor(color)
					}
				})
			}
			if s.NewestScan != nil {
				scan := "Scanned " + ago(*s.NewestScan)
				if s.OldestScan != nil && !s.OldestScan.Equal(*s.NewestScan) {
					scan = "Scans from " + ago(*s.OldestScan) + " to " + ago(*s.NewestScan)
				}
				ui.Text(c, scan).FontSize(12).TextColor(p.Text3)
			}
			if v.vulnFiltered() && findingsCertainty(d) != vulnUnknown && d.View == v.by {
				n := v.rowCount() + d.Coverage.RowsOmitted + v.cleanCount()
				ui.Text(c, "· "+groupedInt(n)+" "+vulnRowNoun(v.by, n)).FontSize(12).TextColor(p.Text2)
				if setLink(c, p, "clear-filters", "Clear filters", false) {
					a.clearVulnFilters()
				}
			}
			if s.ImagesScanned > 0 {
				tip := trivyNumbersNote
				if n := d.Coverage.InactiveReports; n > 0 {
					tip += " " + fmt.Sprintf("%d %s about older revisions or builds that don't run now, and %s counted.", n,
						cond(n == 1, "report is", "reports are"), cond(n == 1, "isn't", "aren't"))
				}
				note("numbers", lucide.Info(), "", tip, p.Text3)
				if d.Exposure != nil {
					kev := kevReady(d)
					note("sort", lucide.ArrowDownWideNarrow(), cond(kev, "Severity, known exploited, exposure", "Severity, then exposure"), vulnSortRule(v.by, kev), p.Text3)
				}
			}
			if d.Exposure != nil {
				tip := strings.TrimSpace(exposureGapSentence(d.Exposure.Gaps) + " " + uncheckedRoutesSentence(d.Exposure.Unchecked))
				if tip != "" {
					note("exposure", lucide.TriangleAlert(), "Exposure partly unknown", tip, p.Warning)
				}
			}
			for _, n := range intelNotes(d.Intel) {
				note(n.label, lucide.Flame(), n.label, n.tip, cond(n.warn, p.Warning, p.Text3))
			}
			exposed := 0
			for _, u := range d.Unscanned {
				exposed += u.ExposedTotal
			}
			if exposed > 0 {
				note("unscanned", lucide.CircleDashed(), plural(exposed, "exposed workload", "exposed workloads")+" not scanned",
					"Exposed workloads whose images Trivy hasn't scanned yet: their findings are unknown. They're listed under the table.", p.Warning)
			}
		})
		if gaps := vulnGapSentence(d.Coverage.Gaps); gaps != "" {
			setWarn(c.Key("gaps"), p, gaps)
		}
		if d.Coverage.Truncated {
			setWarn(c.Key("truncated"), p, "This request reached its findings limit, so some images' findings weren't read and are marked unread. Narrow with the namespace picker.")
		}
		if v.filter.kev && v.kevRefused {
			why := kevNoCatalog
			if d.Intel != nil {
				why = firstNonEmpty(feedNote("KEV", d.Intel.KEV), why)
			}
			ui.Row(c.Key("kev-off")).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				setWarn(c, p, kevNotApplied+" "+why)
				if setLink(c, p, "remove", "Remove the filter", false) {
					a.setVulns(func(v *vulnView) { v.filter.kev, v.kevRefused = false, false })
				}
			})
		}
		if v.err != nil {
			setWarn(c.Key("stale"), p, "Couldn't refresh: "+strings.TrimSuffix(v.err.Error(), ".")+". Showing the last answer.")
		}
	})
}

func (a *App) vulnBody(c *ui.Context, p *palette) {
	v := a.vulns
	d := v.data
	if d.View != v.by {
		if v.err == nil {
			gpuEmptyState(c, p, true, "Reading vulnerability reports…", "", nil)
		}
		return
	}
	rows := v.rowCount()
	if rows == 0 {
		a.vulnEmpty(c, p)
	} else {
		ui.Column(c.Key("table:" + string(v.by))).Gap(8).Children(func() {
			switch v.by {
			case vulnerabilities.ViewFix:
				a.fixTable(c, p, d.Fixes[:min(v.shown, rows)])
			case vulnerabilities.ViewCVE:
				a.cveTable(c, p, d.CVEs[:min(v.shown, rows)])
			case vulnerabilities.ViewWorkload:
				a.workloadTable(c, p, d.Workloads[:min(v.shown, rows)])
			default:
				a.imageTable(c, p, d.Images[:min(v.shown, rows)])
			}
			if rest := rows - v.shown; rest > 0 {
				if setLink(c, p, "more-rows", fmt.Sprintf("Show %d more (%s not shown)", min(vulnPageRows, rest), groupedInt(rest)), false) {
					v.shown += vulnPageRows
				}
			}
			if n := d.Coverage.RowsOmitted; n > 0 {
				setHint(c, p, plural(n, "more row", "more rows")+" not shown. Narrow with a filter or the namespace picker.")
			}
		})
	}
	if v.cleanCount() > 0 {
		a.cleanFold(c.Key("clean"), p)
	}
	if len(d.Unscanned) > 0 {
		a.unscannedFold(c.Key("unscanned"), p)
	}
}

func (a *App) vulnEmpty(c *ui.Context, p *palette) {
	v := a.vulns
	s := v.data.Summary
	narrowed := v.vulnFiltered() && !v.onlyFolds()
	ui.Column(c.Key("empty")).MinHeight(200).Center().Gap(8).Padding(24).Children(func() {
		ui.Icon(c, lucide.ShieldAlert()).FontSize(32).TextColor(p.Text3.Alpha(0.6))
		ui.Text(c, v.vulnEmptyTitle()).FontSize(16).FontWeight(500).TextColor(p.Text).Wrap().TextAlign(ui.Center)
		switch {
		case narrowed:
			if a.settingsButton(c.Key("clear"), "Clear filters", setSecondary, false) {
				a.clearVulnFilters()
			}
		case s.ImagesScanned == 0 && s.ImagesUnscanned > 0:
			ui.Text(c, "Trivy Operator scans each workload shortly after it starts. If nothing appears within a few minutes, check that it is running and that its target namespaces include these. The images waiting for a report are listed below.").
				FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MaxWidth(520)
		}
	})
}
