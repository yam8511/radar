package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
	"github.com/skyhook-io/radar/internal/vulnintel"
)

// vulnCol is one column of a table: fixed wide, or a share of what is left,
// no narrower than min. The header, the rows and what opens under them all lay
// out by the same columns, so detail lines up under what it belongs to.
type vulnCol struct {
	label, tip     string
	fixed, min, fr float32
	right          bool
}

const vulnGap = 16

// spanCols is neighbouring columns as one.
func spanCols(cols []vulnCol) vulnCol {
	var s vulnCol
	for _, k := range cols {
		s.fixed += k.fixed
		s.fr += k.fr
		s.min += max(k.min, k.fixed)
	}
	gaps := float32(vulnGap * (len(cols) - 1))
	s.fixed += gaps
	s.min += gaps
	return s
}

func vulnCell(c *ui.Context, k vulnCol, body func()) {
	e := ui.Column(c).MinWidth(max(k.min, cond(k.fr == 0, k.fixed, 0))).Basis(k.fixed).Grow(k.fr).Shrink(cond[float32](k.fr == 0, 0, 1))
	if k.right {
		e.AlignItems(ui.End)
	}
	e.Children(body)
}

func vulnCells(c *ui.Context, cols []vulnCol, align ui.Align, cells ...func()) {
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(vulnGap).AlignItems(align).Children(func() {
		for i, k := range cols {
			vulnCell(c.Key(i), k, cells[i])
		}
	})
}

// wideTable is a bordered box as wide as the page that scrolls sideways where
// its content, at least width wide, does not fit.
func wideTable(c *ui.Context, p *palette, width float32, body func()) ui.Element {
	box := ui.ScrollHorizontal(c).Radius(8).Border(1, p.Border)
	// A scroller's content has no width to fill, so it takes the one the last
	// frame laid out.
	last := box.LayoutBounds().W
	box.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W != last {
			c.Invalidate()
		}
	})
	return box.Children(func() { ui.Column(c).Shrink(0).Width(max(width, last-2)).Children(body) })
}

func vulnTableCard(c *ui.Context, p *palette, width float32, cols []vulnCol, rows func()) {
	wideTable(c.Key("scroll"), p, width, func() {
		ui.Row(c).Padding(8, 12, 8, 40).Children(func() {
			vulnCells(c, cols, ui.Center, mapCols(cols, func(k vulnCol) {
				t := ui.Text(c, strings.ToUpper(k.label)).FontSize(11).FontWeight(600).TextColor(p.Text3).SingleLine()
				if k.tip != "" {
					t.Underline().UnderlineOffset(2).Tooltip(k.tip)
				}
			})...)
		})
		rows()
	}).Background(p.Surface)
}

func mapCols(cols []vulnCol, cell func(vulnCol)) []func() {
	out := make([]func(), len(cols))
	for i, k := range cols {
		out[i] = func() { cell(k) }
	}
	return out
}

// vulnRow is a table row that opens to show more.
func (a *App) vulnRow(c *ui.Context, p *palette, key, label string, summary, detail func()) {
	v := a.vulns
	open := v.open[key]
	ui.Column(c.Key(key)).BorderWidth(cond[float32](strings.HasPrefix(key, "fold:"), 0, 1), 0, 0, 0).BorderColor(p.Border).Children(func() {
		b := ui.ButtonBase(c.Key("row")).Label(label).Row().Gap(12).Padding(10, 12).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover)
		}
		b.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown, lucide.ChevronRight)()).FontSize(16).TextColor(p.Text3).Shrink(0)
			summary()
		})
		if b.Clicked() {
			v.open[key] = !open
		}
		if open {
			ui.Column(c.Key("detail")).PaddingY(8).Background(p.Base).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(detail)
		}
	})
}

// vulnSub is a line of an open row, under the row's own columns.
func vulnSub(c *ui.Context, cols []vulnCol, cells ...func()) {
	ui.Row(c).Padding(6, 12, 6, 40).Children(func() { vulnCells(c, cols, ui.Start, cells...) })
}

func nothing() {}

func small(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(color).SingleLine()
}

func mono(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(color).SingleLine()
}

func imageText(c *ui.Context, image, digest string, size float32, color ui.Color) {
	name, _ := imageParts(image)
	tip := image
	if digest != "" && !strings.Contains(image, digest) {
		tip += "\n" + digest
	}
	ui.Text(c, name).Font(fontMono).FontSize(size).TextColor(color).SingleLine().Shrink(1).MinWidth(0).Tooltip(tip)
}

// sevCounts are the findings per severity, zeros left out.
func sevCounts(c *ui.Context, p *palette, n vulnCounts) {
	if totalFindings(n) == 0 {
		small(c, "No CVEs reported", p.Text3)
		return
	}
	ui.Row(c).Gap(10).Children(func() {
		for _, s := range vulnSeverities {
			if k := countOf(n, s.key); k > 0 {
				tip := fmt.Sprintf("%d %s", k, s.label)
				if s.key == vulnerabilities.SeverityUnknown {
					tip = fmt.Sprintf("%d not yet rated by the scanner", k)
				}
				mono(c.Key(s.letter), fmt.Sprintf("%s %d", s.letter, k), vulnSevColor(p, s.key)).Tooltip(tip)
			}
		}
	})
}

func sevBar(c *ui.Context, p *palette, n vulnCounts) {
	ui.Column(c).Gap(4).MaxWidth(280).Children(func() {
		sevStrip(c, p, n)
		sevCounts(c, p, n)
	})
}

func sevText(c *ui.Context, p *palette, s vulnSeverity, fromScore bool, score *float64) {
	t := small(c, cond(s == vulnerabilities.SeverityUnknown, "Unknown", vulnSevLabel(s)), vulnSevColor(p, s)).FontWeight(500)
	if fromScore {
		tip := "Trivy gave no severity; rated from its CVSS score"
		if score != nil {
			tip += fmt.Sprintf(" (%.1f)", *score)
		}
		t.Underline().UnderlineOffset(2).Tooltip(tip)
	}
}

// fixVersion is an installed version and the one to move to. Where Radar
// couldn't pick one, the scanner's list stands as written, without an arrow
// or the color of a recommendation.
func fixVersion(c *ui.Context, p *palette, installed, fixed, target string) {
	tip := ""
	switch {
	case target != "":
		tip = installed + " → " + target + cond(fixed != "" && fixed != target, " (fixed releases: "+fixed+")", "")
	case fixed != "":
		tip = "Installed " + installed + ". The scanner lists " + fixed + " as fixed, but Radar couldn't confirm it's above the installed version."
	}
	r := ui.Row(c).Gap(6).MinWidth(0).Shrink(1)
	if tip != "" {
		r.Tooltip(tip)
	}
	r.Children(func() {
		mono(c, installed, p.Text3).Shrink(100).MinWidth(0)
		mono(c, cond(target == "" && fixed != "", "·", "→"), p.Text3).Shrink(0)
		switch {
		case target != "":
			mono(c, target, p.Success).Shrink(1).MinWidth(0)
		case fixed != "":
			mono(c, "fixed in "+fixed, p.Text2).Shrink(1).MinWidth(0)
		default:
			mono(c, "no fix yet", p.Text3).Shrink(1).MinWidth(0)
		}
	})
}

func kevChipText(c *ui.Context, p *palette, label, tip string) {
	appChip(c, p, label, p.Error).Tooltip(tip)
}

func kevBadge(c *ui.Context, p *palette, k *vulnintel.KEV) {
	if k != nil {
		kevChipText(c, p, cond(k.RansomwareUse == "known", "KEV · ransomware", "KEV"), kevTip(k))
	}
}

func kevCount(c *ui.Context, p *palette, n int, what string) {
	if n > 0 {
		kevChipText(c, p, fmt.Sprintf("%d KEV", n), fmt.Sprintf("%d %s %s in CISA's Known Exploited Vulnerabilities catalog.", n, what, cond(n == 1, "is", "are")))
	}
}

func refOfWorkload(w vulnerabilities.Workload) vulnWorkload {
	return vulnWorkload{Kind: w.Kind, Group: w.Group, Namespace: w.Namespace, Name: w.Name}
}

func (a *App) riskyWorkload(w vulnWorkload) *vulnerabilities.RiskyWorkload {
	pr := a.vulns.data.PodRisk
	if pr == nil {
		return nil
	}
	for i := range pr.Workloads {
		if r := &pr.Workloads[i]; sameWorkload(r.WorkloadRef, w) && r.Group == w.Group {
			return r
		}
	}
	return nil
}

// riskBadge is a row's or a workload's risky Pod settings as one small badge,
// which opens to what was found and why it matters. id tells the page's
// badges apart.
func (a *App) riskBadge(c *ui.Context, p *palette, id string, factors []vulnRisk, workloads []vulnerabilities.RiskyWorkload, own bool) {
	v := a.vulns
	label := riskBadgeLabel(factors, v.filter.risks)
	if label == "" {
		return
	}
	open := v.riskOpen == id
	b := ui.ButtonBase(c.Key("risk")).Label("Risky settings: "+label).Row().Gap(4).Padding(1, 6).Radius(4).AlignItems(ui.Center).Shrink(0).
		Background(p.Elevated).Cursor(ui.CursorPointer)
	fg := cond(b.Hovered() || open, p.Text, p.Text2)
	b.Children(func() {
		ui.Icon(c, lucide.ShieldAlert()).FontSize(11).TextColor(fg)
		ui.Text(c, label).FontSize(10).FontWeight(500).TextColor(fg).SingleLine()
	})
	if b.Clicked() {
		open = !open
		v.riskOpen = cond(open, id, "")
	}
	if !open {
		return
	}
	ui.PopoverBase(c.Key("risk-panel"), b, &open, func(panel ui.Element) {
		popupPanel(panel, p, 288, "Risky settings").Children(func() {
			ui.Column(c).Padding(12).Gap(8).Children(func() {
				for _, e := range riskEntries(factors, workloads, own) {
					ui.Column(c.Key(string(e.key))).Gap(2).Children(func() {
						color := cond(e.serious, p.Text, p.Text2)
						ui.Row(c).Gap(4).AlignItems(ui.Baseline).Wrap().Children(func() {
							found := strings.Join(e.evidence, ", ")
							more := found != "" || len(e.workloads) > 0
							ui.Text(c, e.short+cond(more, ":", "")).FontSize(12).FontWeight(500).TextColor(color)
							if found != "" {
								ui.Text(c, found+cond(len(e.workloads) > 0, " in", "")).FontSize(12).TextColor(color)
							}
							if len(e.workloads) > 0 {
								w := e.workloads[0]
								if setLink(c, p, "open", w.Name, false) {
									open = false
									a.openRef(w.Kind, w.Group, w.Namespace, w.Name)
								}
								if n := len(e.workloads) - 1; n > 0 {
									small(c, fmt.Sprintf("+%d more", n), p.Text3)
								}
							}
						})
						ui.Text(c, e.why).FontSize(12).TextColor(p.Text3).Wrap()
					})
				}
			})
		})
	})
	if !open && v.riskOpen == id {
		v.riskOpen = ""
	}
}

// rowRisk is the badge of a row that stands for several workloads.
func (a *App) rowRisk(c *ui.Context, p *palette, key string, factors []vulnRisk, workloads []vulnWorkload) {
	var risky []vulnerabilities.RiskyWorkload
	for _, w := range distinctWorkloads(workloads) {
		if r := a.riskyWorkload(w); r != nil {
			risky = append(risky, *r)
		}
	}
	a.riskBadge(c, p, key, factors, risky, false)
}

func (a *App) workloadRisk(c *ui.Context, p *palette, key string, w vulnWorkload) {
	if r := a.riskyWorkload(w); r != nil {
		a.riskBadge(c, p, key+"/"+w.Namespace+"/"+w.Kind+"/"+w.Name+"/"+w.Container, r.Factors, []vulnerabilities.RiskyWorkload{*r}, true)
	}
}

// workloadsCell is a row's workloads on one line: how many, and how many of
// them are exposed. total is −1 where only the list says, a floor when capped.
func (a *App) workloadsCell(c *ui.Context, p *palette, list []vulnWorkload, total int, capped bool, exposed []vulnerabilities.ExposedWorkload, exposedTotal int, unknown bool) {
	count := cond(total >= 0, total, len(distinctWorkloads(list)))
	tip := workloadNamesTip(list, total, capped,
		func(w vulnWorkload) bool { return routesFor(exposed, w) != nil },
		func(w vulnWorkload) bool {
			r := a.riskyWorkload(w)
			return r != nil && riskBadgeLabel(r.Factors, a.vulns.filter.risks) != ""
		})
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		n := mono(c, cond(capped, "≥ ", "")+fmt.Sprint(count), p.Text).FontWeight(500)
		if tip != "" {
			n.Underline().UnderlineOffset(2).Tooltip(tip)
		}
		switch {
		case exposedTotal > 0:
			small(c, "·", p.Text3)
			ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip(exposedCountTip(exposed, exposedTotal, cond(capped, -1, count))).Children(func() {
				ui.Icon(c, lucide.Globe()).FontSize(12).TextColor(p.Text2)
				small(c, fmt.Sprintf("%d exposed", exposedTotal), p.Text2)
			})
		case unknown:
			small(c, "· exposure unknown", p.Text3).Tooltip(exposureTip)
		}
	})
}

// workloadLinks names workloads, each opening it, with its own marks.
func (a *App) workloadLinks(c *ui.Context, p *palette, key string, list []vulnWorkload, exposed []vulnerabilities.ExposedWorkload, total int) {
	for i, w := range list {
		ui.Row(c.Key(fmt.Sprint("w", i))).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			if e := routesFor(exposed, w); e != nil {
				ui.Icon(c, lucide.Globe()).FontSize(12).TextColor(p.Text2).Shrink(0).Tooltip(routesTip(e.Routes, max(e.RoutesTotal, len(e.Routes))))
			}
			b := ui.ButtonBase(c.Key("open")).Label("Open " + w.Kind + " " + w.Namespace + "/" + w.Name).Row().Gap(6).AlignItems(ui.Baseline).MinWidth(0).Shrink(1).Cursor(ui.CursorPointer)
			if tip := ownerTip(vulnOwnerOf(a.vulns.data, w)); tip != "" {
				b.Tooltip(tip)
			}
			b.Children(func() {
				small(c, w.Name, cond(b.Hovered(), p.Accent, p.AccentText)).Shrink(1).MinWidth(0)
				small(c, w.Kind+" · "+w.Namespace+cond(w.Container != "", " · "+w.Container, ""), p.Text3).Shrink(100).MinWidth(0)
			})
			if b.Clicked() {
				a.openRef(w.Kind, w.Group, w.Namespace, w.Name)
			}
			a.workloadRisk(c, p, key, w)
		})
	}
	if more := total - len(list); more > 0 {
		small(c, fmt.Sprintf("and %d more", more), p.Text3)
	}
}

func column(c *ui.Context, gap float32, body func()) func() {
	return func() { ui.Column(c).Gap(gap).MinWidth(0).Children(body) }
}

// --- By fix ---

var fixCols = []vulnCol{
	{label: "Package", min: 200, fr: 1.2},
	{label: "Upgrade", min: 220, fr: 1.5, tip: "Upgrading a package means rebuilding the image that holds it."},
	{label: "Clears", min: 120, fr: 0.8},
	{label: "Images", fixed: 64, right: true},
	{label: "Workloads", min: 220, fr: 1.4},
}

func fixKey(f vulnerabilities.Fix) string {
	return f.PackageType + "/" + f.Package + "/" + firstNonEmpty(f.To, strings.Join(f.FixedVersions, "|"))
}

// upgradeText is a fix's versions, installed to target.
func upgradeText(c *ui.Context, p *palette, f vulnerabilities.Fix) {
	tip := strings.Join(f.From, ", ") + " → " + f.To
	if f.To == "" {
		tip = "Radar can't pick one release that fixes every CVE here: it can't order this package's versions, or no listed release is above the installed one. These are the fixed releases the scanner lists."
	}
	ui.Row(c).Gap(6).MinWidth(0).Tooltip(tip).Children(func() {
		mono(c, installedLabel(f.From), p.Text3).Shrink(100).MinWidth(0)
		mono(c, cond(f.To != "", "→", "·"), p.Text3).Shrink(0)
		if f.To != "" {
			mono(c, f.To, p.Success).Shrink(1).MinWidth(0)
		} else {
			mono(c, "fixed in "+strings.Join(f.FixedVersions, ", "), p.Text2).Shrink(1).MinWidth(0)
		}
	})
}

func (a *App) fixTable(c *ui.Context, p *palette, fixes []vulnerabilities.Fix) {
	vulnTableCard(c, p, 960, fixCols, func() {
		for _, f := range fixes {
			key := fixKey(f)
			var runners []vulnWorkload
			for _, i := range f.Affected {
				runners = append(runners, i.Workloads...)
			}
			a.vulnRow(c, p, key, "Upgrade "+f.Package, func() {
				vulnCells(c, fixCols, ui.Center, func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
						mono(c, f.Package, p.Text).FontSize(14).Shrink(1).MinWidth(0)
						kevCount(c.Key("kev"), p, f.KEVCVEs, "of the CVEs it clears")
						a.rowRisk(c, p, key, f.RiskFactors, runners)
					})
					if f.PackageType != "" {
						small(c, ecosystemLabel(f.PackageType), p.Text3)
					}
				}, func() { upgradeText(c, p, f) }, func() { sevCounts(c, p, f.Counts) },
					func() { mono(c, fmt.Sprint(f.Images), p.Text2) },
					func() {
						a.workloadsCell(c, p, runners, f.Workloads, false, f.Exposed, f.ExposedTotal, f.ExposureUnknown)
					})
			}, func() { a.fixDetail(c, p, key, f) })
		}
	})
}

func (a *App) fixDetail(c *ui.Context, p *palette, key string, f vulnerabilities.Fix) {
	vulnSub(c.Key("cves"), []vulnCol{fixCols[0], spanCols(fixCols[1:])}, func() {
		small(c, plural(f.CVEsTotal, "CVE", "CVEs")+cond(f.To != "", " cleared", ""), p.Text3)
	}, func() {
		ui.Row(c).Gap(6).Wrap().Children(func() {
			for _, id := range f.CVEs {
				b := ui.ButtonBase(c.Key(id)).Label("Show "+id).Row().Padding(1, 6).Radius(4).Background(p.Elevated).Cursor(ui.CursorPointer)
				b.Children(func() {
					ui.Text(c, id).Font(fontMono).FontSize(11).TextColor(cond(b.Hovered(), p.Text, p.Text2))
				})
				if b.Clicked() {
					a.setVulns(func(v *vulnView) { v.by, v.filter.text = vulnerabilities.ViewCVE, id })
				}
			}
			if more := f.CVEsTotal - len(f.CVEs); more > 0 {
				small(c, fmt.Sprintf("and %d more", more), p.Text3)
			}
		})
	})
	for i, im := range f.Affected {
		vulnSub(c.Key(i), []vulnCol{fixCols[0], fixCols[1], spanCols(fixCols[2:4]), fixCols[4]},
			func() { imageText(c, im.Image, "", 12, p.Text) },
			func() {
				if len(f.From) > 1 {
					mono(c, strings.Join(im.InstalledVersions, ", "), p.Text3)
				}
			}, nothing,
			column(c, 2, func() { a.workloadLinks(c, p, key+fmt.Sprint(i), im.Workloads, f.Exposed, im.WorkloadsTotal) }))
	}
	if more := f.Images - len(f.Affected); more > 0 {
		small(c, plural(more, "more image.", "more images."), p.Text3).Padding(6, 40)
	}
}

// --- By image ---

func (a *App) imageCols() []vulnCol {
	cols := []vulnCol{{label: "Image", min: 220, fr: 1.6}}
	if k := a.vulnColumn("image.os"); k != nil {
		cols = append(cols, vulnCol{label: k.label, tip: k.tip, min: 140, fr: 0.8})
	}
	cols = append(cols, vulnCol{label: "Findings", min: 180, fr: 1.2}, vulnCol{label: "With a fix", fixed: 88, right: true}, vulnCol{label: "Workloads", min: 150, fr: 1.6})
	if k := a.vulnColumn("image.scanner"); k != nil {
		cols = append(cols, vulnCol{label: k.label, tip: k.tip, fixed: 112})
	}
	return append(cols, vulnCol{label: "Scanned", fixed: 72, right: true})
}

func osText(c *ui.Context, p *palette, os string, eol bool) {
	if os != "" {
		mono(c, os, p.Text3).Shrink(1).MinWidth(0)
	}
	if eol {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Tooltip("Trivy reports this OS release as end of life.").Children(func() {
			ui.Icon(c, lucide.CalendarX()).FontSize(12).TextColor(p.Text3)
			small(c, "end of life", p.Text3)
		})
	}
}

func (a *App) imageTable(c *ui.Context, p *palette, images []vulnerabilities.Image) {
	cols := a.imageCols()
	hasOS, hasScanner := a.vulnColumn("image.os") != nil, a.vulnColumn("image.scanner") != nil
	width := float32(860) + cond[float32](hasOS, 156, 0) + cond[float32](hasScanner, 128, 0)
	vulnTableCard(c, p, width, cols, func() {
		for _, im := range images {
			name, path := imageParts(im.Image)
			cells := []func(){func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					imageText(c, im.Image, im.Digest, 14, p.Text)
					if !hasOS {
						osText(c, p, im.OS, im.OSEndOfLife)
					}
					if !im.FindingsUnread {
						kevCount(c.Key("kev"), p, im.KEVCVEs, "of its CVEs")
					}
					a.rowRisk(c, p, im.ID, im.RiskFactors, im.Workloads)
				})
				if path != "" {
					mono(c, path, p.Text3)
				}
			}}
			if hasOS {
				cells = append(cells, func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
						osText(c, p, cond(im.OS == "" && !im.OSEndOfLife, "—", im.OS), im.OSEndOfLife)
					})
				})
			}
			cells = append(cells, func() {
				if im.FindingsUnread {
					small(c, "Findings not read", p.Warning)
				} else {
					sevBar(c, p, im.Counts)
				}
			}, func() {
				if im.FindingsUnread {
					mono(c, "—", p.Text2)
					return
				}
				fixable, total := totalFindings(im.Fixable), totalFindings(im.Counts)
				mono(c, fmt.Sprintf("%d of %d", fixable, total), p.Text2).Tooltip(fmt.Sprintf("%d of %d findings have a fixed release", fixable, total))
			}, func() {
				a.workloadsCell(c, p, im.Workloads, -1, im.WorkloadsTotal > len(im.Workloads), im.Exposed, im.ExposedTotal, im.ExposureUnknown)
			})
			if hasScanner {
				cells = append(cells, func() {
					text := "—"
					if im.Scanner != nil {
						text = strings.TrimSpace(im.Scanner.Name + " " + im.Scanner.Version)
					}
					small(c, text, p.Text2)
				})
			}
			cells = append(cells, func() { small(c, ago(im.ScannedAt), p.Text3) })
			a.vulnRow(c, p, im.ID, "Image "+name, func() { vulnCells(c, cols, ui.Center, cells...) }, func() {
				split := 3 + cond(hasOS, 1, 0)
				vulnSub(c, []vulnCol{spanCols(cols[:split]), spanCols(cols[split:])},
					column(c, 6, func() { a.imageFindings(c, p, im) }),
					column(c, 4, func() {
						title := plural(im.WorkloadsTotal, "container", "containers")
						if im.WorkloadsTotal > len(im.Workloads) {
							title += fmt.Sprintf(" (first %d)", len(im.Workloads))
						}
						small(c, title, p.Text2).FontWeight(500)
						a.workloadLinks(c, p, im.ID, im.Workloads, im.Exposed, 0)
					}))
			})
		}
	})
}

func (a *App) imageFindings(c *ui.Context, p *palette, im vulnerabilities.Image) {
	title := "Findings, worst first"
	if im.Matching != im.FindingsTotal {
		title = fmt.Sprintf("%d of %d findings match", im.Matching, im.FindingsTotal)
	}
	small(c, title, p.Text2).FontWeight(500)
	switch {
	case im.FindingsUnread:
		setWarn(c, p, "Not read: this request reached its findings limit before this image. Narrow with the namespace picker.")
	case len(im.Findings) == 0:
		small(c, cond(im.FindingsTotal == 0, "No CVEs reported for this image.", "No findings match the filters."), p.Text3)
	default:
		cols := []vulnCol{{label: "CVE", min: 220, fr: 0.6}, {label: "Severity", fixed: 72}, {label: "Package", fr: 0.8}, {label: "Fix", fr: 1.4}}
		purl := a.vulnColumn("image.packageUrl")
		if purl != nil {
			cols = append(cols, vulnCol{label: purl.label, tip: purl.tip, fr: 1})
		}
		for i, f := range im.Findings {
			cells := []func(){func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
					a.cveLink(c.Key("id"), p, f.ID, f.Title, f.Link)
					kevBadge(c, p, f.KEV)
				})
			}, func() { sevText(c, p, f.Severity, f.SeverityFromScore, f.Score) },
				func() { mono(c, f.Package, p.Text2) },
				func() { fixVersion(c, p, f.InstalledVersion, f.FixedVersion, f.FixTarget) }}
			if purl != nil {
				cells = append(cells, func() { mono(c, firstNonEmpty(f.PackageURL, "—"), p.Text3).Tooltip(f.PackageURL) })
			}
			ui.Row(c.Key(i)).PaddingY(4).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() { vulnCells(c, cols, ui.Center, cells...) })
		}
	}
	ui.Row(c).Gap(12).Children(func() {
		if more := im.Matching - len(im.Findings); more > 0 {
			small(c, fmt.Sprintf("%d more in the report.", more), p.Text3)
		}
		if setLink(c, p, "report", "Open the scan report", false) {
			a.openRef(im.Report.Kind, im.Report.Group, im.Report.Namespace, im.Report.Name)
		}
	})
}

func (a *App) cveLink(c *ui.Context, p *palette, id, title, link string) {
	if link == "" || a.OpenURL == nil {
		t := mono(c, id, p.Text).Shrink(1).MinWidth(0)
		if title != "" {
			t.Tooltip(title)
		}
		return
	}
	b := ui.ButtonBase(c).Label("Open the advisory of " + id).Row().MinWidth(0).Shrink(1).Cursor(ui.CursorPointer)
	if title != "" {
		b.Tooltip(title)
	}
	b.Children(func() { mono(c, id, cond(b.Hovered(), p.Accent, p.AccentText)).Shrink(1).MinWidth(0) })
	if b.Clicked() {
		a.openExternal(link)
	}
}

// --- By CVE ---

func (a *App) cveTable(c *ui.Context, p *palette, cves []vulnerabilities.CVE) {
	cols := []vulnCol{{label: "CVE", min: 260, fr: 1.6}, {label: "Severity", fixed: 72}, {label: "Score", fixed: 48, right: true}}
	width := float32(1080)
	var on [3]bool
	for i, k := range []struct {
		key   string
		wide  float32
		right bool
	}{{"cve.epss", 64, true}, {"cve.published", 92, false}, {"cve.age", 76, true}} {
		if col := a.vulnColumn(k.key); col != nil {
			on[i] = true
			width += k.wide + vulnGap
			cols = append(cols, vulnCol{label: col.label, tip: col.tip, fixed: k.wide, right: k.right})
		}
	}
	extra := len(cols) - 3
	cols = append(cols, vulnCol{label: "Package", min: 180, fr: 1.4}, vulnCol{label: "Fix", fixed: 56}, vulnCol{label: "Images", fixed: 64, right: true}, vulnCol{label: "Workloads", min: 200, fr: 1.2})
	vulnTableCard(c, p, width, cols, func() {
		for _, v := range cves {
			var runners []vulnWorkload
			for _, i := range v.Affected {
				runners = append(runners, i.Workloads...)
			}
			cells := []func(){func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					mono(c, v.ID, p.Text).FontSize(14).Shrink(1).MinWidth(0)
					kevBadge(c.Key("kev"), p, v.KEV)
					a.rowRisk(c, p, v.ID, v.RiskFactors, runners)
				})
				if v.Title != "" {
					small(c, v.Title, p.Text3)
				}
			}, func() { sevText(c, p, v.Severity, false, nil) }, func() {
				score := "—"
				if v.Score != nil {
					score = fmt.Sprintf("%.1f", *v.Score)
				}
				mono(c, score, p.Text2)
			}}
			if on[0] {
				cells = append(cells, func() { epssCell(c, p, v.EPSS, a.vulns.data.Intel.EPSS) })
			}
			if on[1] {
				cells = append(cells, func() {
					if v.PublishedAt == nil {
						mono(c, "—", p.Text2)
						return
					}
					mono(c, v.PublishedAt.UTC().Format(time.DateOnly), p.Text2).Tooltip("Published " + plural(daysSince(*v.PublishedAt), "day", "days") +
						" ago. That is the CVE's age, not how long it has been in this cluster.")
				})
			}
			if on[2] {
				cells = append(cells, func() {
					if v.PublishedAt == nil {
						mono(c, "—", p.Text2)
						return
					}
					mono(c, groupedInt(daysSince(*v.PublishedAt))+" d", p.Text2)
				})
			}
			cells = append(cells, func() { mono(c, strings.Join(v.Packages, ", "), p.Text2) },
				func() { cveFix(c, p, v) },
				func() { mono(c, fmt.Sprint(v.Images), p.Text2) },
				func() {
					a.workloadsCell(c, p, runners, v.Workloads, false, v.Exposed, v.ExposedTotal, v.ExposureUnknown)
				})
			a.vulnRow(c, p, v.ID, v.ID, func() { vulnCells(c, cols, ui.Center, cells...) }, func() {
				sub := []vulnCol{cols[0], spanCols(cols[1 : 3+extra]), spanCols(cols[3+extra : 5+extra]), cols[5+extra], cols[6+extra]}
				for i, im := range v.Affected {
					vulnSub(c.Key(i), sub, func() { imageText(c, im.Image, "", 12, p.Text) }, nothing,
						column(c, 2, func() {
							for j, k := range im.Packages {
								ui.Row(c.Key(j)).Gap(6).MinWidth(0).Children(func() {
									mono(c, k.Package, p.Text2).Shrink(0)
									fixVersion(c, p, k.InstalledVersion, k.FixedVersion, k.FixTarget)
								})
							}
						}), nothing,
						column(c, 2, func() { a.workloadLinks(c, p, v.ID+fmt.Sprint(i), im.Workloads, v.Exposed, im.WorkloadsTotal) }))
				}
				ui.Row(c).Gap(16).Padding(6, 40).Children(func() {
					if more := v.Images - len(v.Affected); more > 0 {
						small(c, plural(more, "more image.", "more images."), p.Text3)
					}
					if v.Link != "" {
						a.settingsURL(c, "advisory", "Advisory", v.Link)
					}
				})
			})
		}
	})
}

func epssCell(c *ui.Context, p *palette, e *vulnintel.EPSS, feed vulnintel.FeedStatus) {
	value, rank, tip := epssText(e, feed)
	ui.Column(c).AlignItems(ui.End).Tooltip(tip).Children(func() {
		small(c, value, cond(rank != "", p.Text, p.Text3))
		if rank != "" {
			ui.Text(c, rank).FontSize(11).TextColor(p.Text3).SingleLine()
		}
	})
}

// cveFix says whether an upgrade clears the CVE: in every image, some, none.
func cveFix(c *ui.Context, p *palette, v vulnerabilities.CVE) {
	switch {
	case v.FixableImages == 0:
		small(c, "No", p.Text3)
	case v.FixableImages >= v.Images:
		small(c, "Yes", p.Success)
	default:
		small(c, fmt.Sprintf("%d of %d", v.FixableImages, v.Images), p.Text2).
			Tooltip(fmt.Sprintf("A fixed release is reported in %d of the %d images", v.FixableImages, v.Images))
	}
}

// --- By workload ---

func (a *App) workloadTable(c *ui.Context, p *palette, workloads []vulnerabilities.Workload) {
	d := a.vulns.data
	routes := d.Exposure != nil
	owner := a.vulnColumn("workload.owner")
	cols := []vulnCol{{label: "Workload", min: 200, fr: 1.4}}
	if owner != nil {
		cols = append(cols, vulnCol{label: owner.label, tip: owner.tip, min: 160, fr: 1})
	}
	found := len(cols)
	cols = append(cols, vulnCol{label: "Findings across its images", min: 200, fr: 1.2})
	if routes {
		cols = append(cols, vulnCol{label: "Exposed via", min: 180, fr: 1.2})
	}
	cols = append(cols, vulnCol{label: "Containers", min: 200, fr: cond[float32](routes, 2, 2.4)})
	vulnTableCard(c, p, cond[float32](routes, 920, 760)+cond[float32](owner != nil, 176, 0), cols, func() {
		for _, w := range workloads {
			ref := refOfWorkload(w)
			key := w.Namespace + "/" + w.Kind + "/" + w.Name
			cells := []func(){func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, w.Name).FontSize(14).TextColor(p.Text).SingleLine().Shrink(1).MinWidth(0)
					kevCount(c.Key("kev"), p, w.KEVCVEs, "of the CVEs in its images")
					a.workloadRisk(c, p, "row", ref)
				})
				small(c, w.Kind+" · "+w.Namespace, p.Text3)
			}}
			if owner != nil {
				cells = append(cells, func() { ownerCell(c, p, d, ref) })
			}
			cells = append(cells, func() { workloadFindings(c, p, w) })
			if routes {
				cells = append(cells, func() { workloadRoute(c, p, d, w) })
			}
			cells = append(cells, func() { workloadContainers(c, p, w.Containers) })
			a.vulnRow(c, p, key, w.Kind+" "+w.Name, func() { vulnCells(c, cols, ui.Start, cells...) },
				func() { a.workloadUpgrades(c, p, w, cols, found) })
		}
	})
}

func ownerCell(c *ui.Context, p *palette, d *vulnResponse, w vulnWorkload) {
	own := d.Ownership
	if own.Unavailable != "" {
		small(c, "Unknown", p.Text3).Tooltip("Radar couldn't read owners for this answer: it is still loading the cluster or its connection changed. Try again shortly.")
		return
	}
	o := vulnOwnerOf(d, w)
	// A namespace the user can't read may carry a team label.
	teamUnchecked := (o == nil || o.Team == "") && slices.ContainsFunc(own.Unchecked, isNamespaceRead)
	if o == nil {
		if teamUnchecked {
			small(c, "team not checked", p.Text3).Tooltip("Its namespace's team label couldn't be checked with your access.")
		}
		return
	}
	ui.Column(c).MinWidth(0).Tooltip(ownerDetail(o, own)).Children(func() {
		switch m := o.Manager; {
		case m != nil:
			small(c, m.Name, p.Text)
			line := ownerToolLabel(m)
			if m.Tool == "helm" && m.Chart != "" {
				line = "Helm · " + m.Chart
			} else if m.Tool != "helm" && len(m.Sources) > 0 {
				line = cond(m.Tool == "argocd", "Argo CD", "Flux") + " · " + shortRepo(m.Sources[0].Repo)
			}
			small(c, line, p.Text3)
		case o.ManagerUnchecked:
			small(c, "Not checked", p.Text3)
		case o.ManagerUnknown:
			small(c, "Unknown", p.Text3)
		}
		if o.Team != "" {
			small(c, "team: "+o.Team, p.Text2)
		}
		if teamUnchecked {
			small(c, "team not checked", p.Text3)
		}
	})
}

// workloadFindings counts only a workload's scanned containers: with none
// scanned its findings are unknown, never "no reported CVEs".
func workloadFindings(c *ui.Context, p *palette, w vulnerabilities.Workload) {
	unscanned, unread := 0, 0
	for _, k := range w.Containers {
		switch {
		case !k.Scanned:
			unscanned++
		case k.FindingsUnread:
			unread++
		}
	}
	if unscanned+unread == len(w.Containers) {
		small(c, cond(unread == 0, "Not scanned yet", "Findings not read"), p.Warning)
		return
	}
	sevBar(c, p, w.Counts)
	var missing []string
	if unscanned > 0 {
		missing = append(missing, plural(unscanned, "container", "containers")+" not scanned yet")
	}
	if unread > 0 {
		missing = append(missing, plural(unread, "container", "containers")+" with findings not read")
	}
	if len(missing) > 0 {
		ui.Text(c, "Not counted: "+strings.Join(missing, ", ")).FontSize(12).TextColor(p.Warning).Wrap()
	}
}

func workloadRoute(c *ui.Context, p *palette, d *vulnResponse, w vulnerabilities.Workload) {
	if len(w.Routes) == 0 {
		if w.ExposureUnknown || exposureUnknownIn(d.Exposure.Gaps, w.Namespace) {
			small(c, "Exposure unknown", p.Text3).Tooltip(exposureTip)
		}
		return
	}
	total := max(w.RoutesTotal, len(w.Routes))
	ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Tooltip(routesTip(w.Routes, total)).Children(func() {
		ui.Icon(c, lucide.Globe()).FontSize(12).TextColor(p.Text2).Shrink(0)
		small(c, routeText(w.Routes[0])+cond(total > 1, fmt.Sprintf(" and %d more", total-1), ""), p.Text2).Shrink(1).MinWidth(0)
	})
}

func containerText(k vulnerabilities.WorkloadContainer) string {
	what := "not scanned yet"
	switch {
	case k.Scanned && k.Counts != nil:
		what = firstNonEmpty(countsText(*k.Counts), "no reported CVEs")
	case k.FindingsUnread:
		what = "findings not read"
	}
	name, _ := imageParts(k.Image)
	return k.Name + " (" + name + "): " + what
}

// workloadContainers is two lines at most: past two containers, the first and
// how many more, with each one in the tooltip.
func workloadContainers(c *ui.Context, p *palette, list []vulnerabilities.WorkloadContainer) {
	shown := list
	if len(list) > 2 {
		shown = list[:1]
	}
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		for i, k := range shown {
			ui.Row(c.Key(i)).Gap(8).MinWidth(0).Children(func() {
				small(c, k.Name, p.Text2).Shrink(0)
				imageText(c, k.Image, "", 12, p.Text3)
				ui.Row(c).Shrink(0).Children(func() {
					switch {
					case k.Scanned && k.Counts != nil:
						sevCounts(c, p, *k.Counts)
					case k.FindingsUnread:
						small(c, "findings not read", p.Warning)
					default:
						small(c, "not scanned yet", p.Warning)
					}
				})
			})
		}
		if rest := list[len(shown):]; len(rest) > 0 {
			texts := make([]string, len(rest))
			for i, k := range rest {
				texts[i] = containerText(k)
			}
			small(c, "and "+plural(len(rest), "more container", "more containers"), p.Text3).Underline().UnderlineOffset(2).Tooltip(strings.Join(texts, ". "))
		}
	})
}

const maxWorkloadUpgrades = 8

func clearedCount(c *ui.Context, p *palette, n int, s vulnSeverity, width float32) {
	mono(c, cond(n > 0, fmt.Sprint(n), "–"), cond(n > 0, vulnSevColor(p, s), p.Text3)).Width(width).TextAlign(ui.End).Shrink(0)
}

// workloadUpgrades is what a workload's owner changes: the By fix rows
// narrowed to it. found is the index of the findings column.
func (a *App) workloadUpgrades(c *ui.Context, p *palette, w vulnerabilities.Workload, cols []vulnCol, found int) {
	v := a.vulns
	ref := refOfWorkload(w)
	u := a.vulnUpgradesFor(ref)
	var fixes []vulnerabilities.Fix
	if u.data != nil {
		fixes = u.data.Fixes
	}
	total, fixable := totalFindings(w.Counts), totalFindings(w.Fixable)
	unknown := 0
	for _, k := range w.Containers {
		if !k.Scanned || k.FindingsUnread {
			unknown++
		}
	}
	filtered := len(v.filter.severities) > 0 || strings.TrimSpace(v.filter.text) != ""
	lead, color := "", p.Text2
	switch {
	case u.data == nil && u.err == nil:
		lead, color = "Reading its upgrades…", p.Text3
	case u.err != nil:
		lead, color = "Couldn't read its upgrades: "+strings.TrimSuffix(u.err.Error(), ".")+".", p.Warning
	case total == 0 && unknown > 0:
		lead, color = cond(unknown == len(w.Containers), "No findings were read for its containers: not scanned yet, or too many to read.",
			"Its other containers have no reported CVEs; the rest weren't read."), p.Warning
	case filtered && len(fixes) == 0:
		lead = "None of the findings that match has a fixed release yet."
	case filtered:
		lead = plural(len(fixes), "upgrade", "upgrades") + " for the findings that match"
	case len(fixes) == 0:
		lead, color = fmt.Sprintf("None of its %d findings has a fixed release yet.", total), p.Text3
	default:
		// Without a confirmed version for every upgrade, they don't promise to clear.
		clears := !slices.ContainsFunc(fixes, func(f vulnerabilities.Fix) bool { return f.To == "" })
		lead = plural(len(fixes), cond(clears, "upgrade clears", "upgrade listed for"), cond(clears, "upgrades clear", "upgrades listed for")) +
			fmt.Sprintf(" %d of its %d findings", fixable, total)
		if total > fixable {
			lead += fmt.Sprintf("; %d have no fix yet", total-fixable)
		}
		if unknown > 0 {
			lead += ". " + plural(unknown, "container's", "containers'") + " findings weren't read"
		}
	}
	line := func(key string, body func()) {
		ui.Row(c.Key(key)).Padding(6, 12, 6, 40).Gap(16).Wrap().Children(body)
	}
	line("lead", func() { ui.Text(c, lead).FontSize(12).TextColor(color).Wrap() })
	sub := []vulnCol{spanCols(cols[:found]), spanCols(cols[found : len(cols)-1]), cols[len(cols)-1]}
	if len(fixes) > 0 {
		vulnSub(c.Key("heads"), sub, nothing, func() {
			ui.Row(c).Gap(8).Children(func() {
				small(c, "C", p.Text3).Width(28).TextAlign(ui.End).Shrink(0)
				small(c, "H", p.Text3).Width(36).TextAlign(ui.End).Shrink(0)
				small(c, "Upgrade", p.Text3)
			})
		}, nothing)
	}
	for _, f := range fixes[:min(maxWorkloadUpgrades, len(fixes))] {
		vulnSub(c.Key(fixKey(f)), sub, func() {
			ui.Row(c).Gap(8).MinWidth(0).Children(func() {
				mono(c, f.Package, p.Text).Shrink(1).MinWidth(0)
				if f.PackageType != "" {
					small(c, ecosystemLabel(f.PackageType), p.Text3).Shrink(1).MinWidth(0)
				}
			})
		}, func() {
			ui.Row(c).Gap(8).MinWidth(0).Children(func() {
				clearedCount(c, p, f.Counts.Critical, vulnerabilities.SeverityCritical, 28)
				clearedCount(c, p, f.Counts.High, vulnerabilities.SeverityHigh, 36)
				upgradeText(c, p, f)
			})
		}, func() {
			if len(w.Containers) > 1 {
				ui.Row(c).Gap(12).Wrap().Children(func() {
					for i, im := range f.Affected {
						imageText(c.Key(i), im.Image, "", 12, p.Text3)
					}
				})
			}
		})
	}
	if tip := ownerTip(vulnOwnerOf(v.data, ref)); tip != "" {
		line("owner", func() { ui.Text(c, tip).FontSize(12).TextColor(p.Text2).Wrap() })
	}
	line("actions", func() {
		show := func(by vulnBy) {
			a.setVulns(func(v *vulnView) { v.by, v.filter.workload, v.filter.text = by, &ref, "" })
		}
		if setLink(c, p, "open", "Open "+w.Name, false) {
			a.openRef(w.Kind, w.Group, w.Namespace, w.Name)
		}
		if total > 0 && setLink(c, p, "cves", cond(filtered, "Its CVEs", "All its CVEs"), false) {
			show(vulnerabilities.ViewCVE)
		}
		if len(fixes) > maxWorkloadUpgrades && setLink(c, p, "fixes", fmt.Sprintf("All %d upgrades", len(fixes)), false) {
			show(vulnerabilities.ViewFix)
		}
		if len(w.Routes) > 0 && a.vulnTraffic(ref) && setLink(c, p, "traffic", "See traffic", false) {
			a.showTrafficOf(ref)
		}
	})
}

// --- Folds under the table ---

var foldCols = []vulnCol{{min: 220, fr: 1.6}, {min: 300, fr: 4}}

func (a *App) vulnFold(c *ui.Context, p *palette, key string, icon *ui.SVG, color ui.Color, title string, body func()) {
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Surface).ClipX().Children(func() {
		a.vulnRow(c, p, "fold:"+key, title, func() {
			ui.Icon(c, icon).FontSize(16).TextColor(color)
			ui.Text(c, title).FontSize(14).TextColor(p.Text2).Grow(1).MinWidth(0).Wrap()
		}, body)
	})
}

func (a *App) cleanFold(c *ui.Context, p *palette) {
	v := a.vulns
	n := v.cleanCount()
	if v.by == vulnerabilities.ViewWorkload {
		title := plural(n, "workload runs", "workloads run") + " only images with no reported CVEs"
		a.vulnFold(c, p, "clean", lucide.ShieldCheck(), p.Success, title, func() {
			ui.Column(c).Padding(4, 12, 4, 40).Gap(2).Children(func() {
				a.workloadLinks(c, p, "clean", v.data.CleanWorkloads, nil, n)
			})
		})
		return
	}
	a.vulnFold(c, p, "clean", lucide.ShieldCheck(), p.Success, plural(n, "scanned image has", "scanned images have")+" no reported CVEs", func() {
		for i, k := range v.data.Clean {
			vulnSub(c.Key(i), foldCols, func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
					imageText(c, k.Image, "", 12, p.Text)
					osText(c, p, "", k.OSEndOfLife)
					small(c, "scanned "+ago(k.ScannedAt), p.Text3).Shrink(0)
				})
			}, column(c, 2, func() { a.workloadLinks(c, p, "clean"+k.ID, k.Workloads, nil, k.WorkloadsTotal) }))
		}
	})
}

func (a *App) unscannedFold(c *ui.Context, p *palette) {
	d := a.vulns.data
	n := len(d.Unscanned) + d.Coverage.UnscannedOmitted
	a.vulnFold(c, p, "unscanned", lucide.CircleDashed(), p.Text3, plural(n, "running image has", "running images have")+" no report yet: unknown, not clean", func() {
		for i, u := range d.Unscanned {
			vulnSub(c.Key(i), foldCols, func() {
				imageText(c, u.Image, "", 12, p.Text)
				if u.OtherBuildScanned {
					small(c, "Trivy scanned another build of this tag", p.Text3).Underline().UnderlineOffset(2).Tooltip(otherBuildTip)
				}
			}, column(c, 2, func() { a.workloadLinks(c, p, "unscanned"+u.Image, u.Workloads, u.Exposed, u.WorkloadsTotal) }))
		}
	})
}

// smallLines and monoLines wrap: an element made single-line stays so.
func smallLines(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(color).Wrap().MinWidth(0)
}

func monoLines(c *ui.Context, text string, color ui.Color) ui.Element {
	return smallLines(c, text, color).Font(fontMono)
}
