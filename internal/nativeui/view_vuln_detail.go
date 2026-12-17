package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
)

// vulnUpgradesShown is how many upgrades the detail lists; the rest are one
// click away in By fix.
const vulnUpgradesShown = 3

// vulnDetailSection is what the open workload's images are known to contain
// (web/src/components/vulnerabilities/WorkloadVulnerabilitiesSection.tsx).
func (a *App) vulnDetailSection(c *ui.Context, d *detailState) {
	s := d.vulns
	if s == nil || len(s.images.Images) == 0 {
		return
	}
	p := a.pal()
	w := vulnWorkload{Kind: d.item.Kind, Namespace: d.namespace, Name: d.name}
	critical := 0
	for _, im := range s.images.Images {
		if !im.FindingsUnread {
			critical += im.Counts.Critical
		}
	}
	ui.Column(c.Key("vulnerabilities")).Gap(8).Children(func() {
		ui.Text(c, cond(critical > 0, fmt.Sprintf("Vulnerabilities · %d critical", critical), "Vulnerabilities")).Bold().TextColor(p.Text2).FontSize(12)
		for _, im := range s.images.Images {
			a.vulnImageCard(c.Key(im.ID), p, w, im)
		}
		if len(s.images.Unscanned) > 0 && setLink(c, p, "unscanned", "View unscanned images in this workload →", false) {
			a.openVulns(w, vulnerabilities.ViewImage)
		}
		if s.fixes != nil && len(s.fixes.Fixes) > 0 {
			a.vulnUpgradeFirst(c, p, w, s.fixes.Fixes)
		}
	})
}

func (a *App) vulnImageCard(c *ui.Context, p *palette, w vulnWorkload, im vulnerabilities.Image) {
	var names, others []string
	for _, k := range im.Workloads {
		if sameWorkload(k, w) {
			names = append(names, k.Container)
		} else {
			others = append(others, k.Namespace+"/"+k.Name)
		}
	}
	container := strings.Join(uniqueStrings(names), ", ")
	b := ui.ButtonBase(c).Label("Open "+container+" in Vulnerabilities").Row().Gap(8).Padding(8, 12).Radius(6).AlignItems(ui.Center).
		Background(p.Surface).Border(1, p.Border).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).MinWidth(0).Children(func() {
				ui.Text(c, container).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Shrink(0)
				imageText(c, im.Image, "", 12, p.Text3)
			})
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				fix := ""
				if im.FindingsUnread {
					small(c, "Findings not read", p.Warning)
				} else {
					sevCounts(c, p, im.Counts)
					fix = fmt.Sprintf("%d with a fix · ", totalFindings(im.Fixable))
				}
				small(c, fix+"scanned "+ago(im.ScannedAt), p.Text2)
			})
			if also := sharedWith(uniqueStrings(others), len(im.Workloads) < im.WorkloadsTotal); also != "" {
				small(c, also, p.Text3)
			}
		})
		ui.Icon(c, lucide.ChevronRight()).FontSize(16).TextColor(p.Text3).Shrink(0)
	})
	if b.Clicked() {
		a.openVulns(w, vulnerabilities.ViewImage)
	}
}

// sharedWith names other workloads running the same image: one rebuild fixes
// them all. partial says the answer lists only some of them.
func sharedWith(others []string, partial bool) string {
	if len(others) == 0 {
		return ""
	}
	s := "Also runs in " + strings.Join(others[:min(2, len(others))], ", ")
	if rest := len(others) - 2; rest > 0 {
		return s + fmt.Sprintf(" and %d%s more", rest, cond(partial, "+", ""))
	}
	return s + cond(partial, ", maybe more", "")
}

func (a *App) vulnUpgradeFirst(c *ui.Context, p *palette, w vulnWorkload, fixes []vulnerabilities.Fix) {
	cols := []vulnCol{{fr: 1}, {fr: 1.2}, {fixed: 28, right: true}, {fixed: 36, right: true}}
	ui.Column(c.Key("upgrades")).Gap(4).Children(func() {
		ui.Row(c).Children(func() {
			vulnCells(c, cols, ui.Center, func() { small(c, "Upgrade first", p.Text2).FontWeight(500) }, nothing,
				func() { small(c, "C", p.Text3) }, func() { small(c, "H", p.Text3) })
		})
		for _, f := range fixes[:min(vulnUpgradesShown, len(fixes))] {
			ui.Row(c.Key(fixKey(f))).Children(func() {
				vulnCells(c, cols, ui.Center, func() { mono(c, f.Package, p.Text) }, func() {
					if f.To != "" {
						mono(c, "→ "+f.To, p.Success).Tooltip(strings.Join(f.From, ", ") + " → " + f.To)
					} else {
						mono(c, "fixed in "+strings.Join(f.FixedVersions, ", "), p.Text3)
					}
				}, func() { clearedCount(c, p, f.Counts.Critical, vulnerabilities.SeverityCritical, 28) },
					func() { clearedCount(c, p, f.Counts.High, vulnerabilities.SeverityHigh, 36) })
			})
		}
		if more := len(fixes) - vulnUpgradesShown; more > 0 && setLink(c, p, "more", plural(more, "more upgrade", "more upgrades")+" →", false) {
			a.openVulns(w, vulnerabilities.ViewFix)
		}
	})
}
