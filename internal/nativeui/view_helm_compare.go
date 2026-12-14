package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// severityBadges are the web UI's SEVERITY_BADGE (Badge.tsx), light then
// dark, for the tones the compare page uses beyond the status ones.
var severityBadges = map[string][2]badgeColors{
	"info": tailwindBadge(0xe0f2fe, 0x0369a1, 0x7dd3fc, 0x082f49, 0x38bdf8, 0x0369a1),
}

// severityBadge is the web UI's small badge in one of its severities:
// success, warning and error share the status colors.
func severityBadge(c *ui.Context, label, sev string) ui.Element {
	dark := theme.TokensOf(c).Dark
	p := paletteFor(dark)
	colors := badgeColors{p.Hover.Alpha(0.5), p.Text2, p.Border}
	tones := map[string]Tone{"success": ToneHealthy, "warning": ToneDegraded, "error": ToneUnhealthy}
	if t, ok := tones[sev]; ok {
		colors = statusBadges[t][cond(dark, 1, 0)]
	} else if b, ok := severityBadges[sev]; ok {
		colors = b[cond(dark, 1, 0)]
	}
	return ui.Text(c, label).FontSize(11).FontWeight(500).LineHeight(18.0/11).Padding(0, 6).Radius(6).
		Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border).SingleLine().Shrink(0)
}

var helmPurple = ui.RGB(0xC0, 0x84, 0xFC)

func (a *App) helmComparePage(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	cs := r.compare
	p := a.pal()
	revs := slices.Clone(r.data.History)
	slices.SortFunc(revs, func(x, y HelmRevision) int { return cmp.Compare(x.Revision, y.Revision) })
	pairReady := cs.from > 0 && cs.to > 0 && cs.from != cs.to
	ui.Column(c).Fill().Background(p.Base).Children(func() {
		a.helmCompareHeader(c, r, revs, pairReady)
		ui.Scroll(c.Key("helm-compare")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Row(c).Gap(16).Padding(16).AlignItems(ui.Start).Children(func() {
				if pairReady {
					a.helmCompareNav(c, cs)
				}
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(16).Children(func() {
					if !pairReady {
						compareCard(c, p, "", cs, func() {
							ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
								ui.Icon(c, lucide.TriangleAlert()).FontSize(20).TextColor(p.Warning)
								ui.Column(c).Gap(4).Children(func() {
									ui.Text(c, "Pick two different revisions to compare").FontSize(14).FontWeight(500).TextColor(p.Text)
									ui.Text(c, "Use the revision selectors above to choose a source and target revision.").FontSize(14).TextColor(p.Text2)
								})
							})
						})
						return
					}
					left, right := findRevision(revs, cs.from), findRevision(revs, cs.to)
					a.helmCompareSummary(c, cs, left, right)
					a.helmTextDiffSection(c, cs, "manifest", lucide.Code(), "Rendered manifest diff",
						"Rendered Kubernetes YAML is the ground truth for what Helm would apply between these revisions.", &cs.manifest, "No rendered manifest changes found.")
					a.helmResourcesSection(c, cs, left, right)
					a.helmTextDiffSection(c, cs, "effective-values", lucide.Settings(), "Effective values diff",
						"Computed values for each revision are compared here, including that revision's chart defaults and user overrides.", &cs.effective, "No effective value changes found.")
					a.helmTextDiffSection(c, cs, "overrides", lucide.Settings(), "User overrides diff",
						"Only values explicitly supplied to each release revision are compared here.", &cs.overrides, "No user override changes found.")
					a.helmHooksSection(c, cs)
					a.helmTextDiffSection(c, cs, "notes", lucide.FileText(), "Release notes diff",
						"NOTES.txt output can reveal chart-level instructions that changed without changing live Kubernetes objects.", &cs.notes, "No release notes changes found.")
				})
			})
		})
	})
}

func findRevision(revs []HelmRevision, n int) *HelmRevision {
	for i := range revs {
		if revs[i].Revision == n {
			return &revs[i]
		}
	}
	return nil
}

func (a *App) helmCompareHeader(c *ui.Context, r *helmRelease, revs []HelmRevision, pairReady bool) {
	cs := r.compare
	p := a.pal()
	ui.Row(c).Shrink(0).Wrap().Gap(12).Justify(ui.SpaceBetween).AlignItems(ui.Start).Padding(12, 16).
		Background(p.Surface).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Column(c).MinWidth(0).Gap(4).Children(func() {
			back := ui.ButtonBase(c.Key("back")).Label("Back to release").Row().Gap(6).AlignItems(ui.Center).
				Padding(4, 8).Radius(6).Cursor(ui.CursorPointer).AlignSelf(ui.Start).MarginBottom(4)
			color := p.Text2
			if back.Hovered() {
				back.Background(p.Elevated)
				color = p.Text
			}
			back.Children(func() {
				ui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(color)
				ui.Text(c, "Back to release").FontSize(12).FontWeight(500).TextColor(color)
			})
			if back.Clicked() {
				r.compare = nil
				return
			}
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Package()).FontSize(20).TextColor(helmPurple)
				ui.Text(c, r.row.Name).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine()
				if r.loaded {
					statusTag(c, r.data.Status, helmStatusTone(r.data.Status))
				}
				if r.row.Storage != "" && r.row.Storage != r.row.Namespace {
					webBadge(c, "stored in "+r.row.Storage, ToneNeutral)
				}
			})
			ui.Text(c, r.row.Namespace).FontSize(14).TextColor(p.Text3)
		})
		if r.compare == nil {
			return
		}
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Padding(8).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.7)).Children(func() {
			from := a.revisionSelect(c, "From", cs.from, revs)
			swap := ui.ButtonBase(c.Key("swap")).Label("Swap revisions").Padding(6).Radius(6).Border(1, p.Border).
				Background(p.Elevated).Tooltip("Swap revisions")
			if pairReady {
				swap.Cursor(ui.CursorPointer)
				if swap.Hovered() {
					swap.Background(p.Hover)
				}
			}
			swap.Children(func() {
				ui.Icon(c, lucide.ArrowLeftRight()).FontSize(16).TextColor(cond(pairReady, p.Text2, p.TextDisabled))
			})
			to := a.revisionSelect(c, "To", cs.to, revs)
			switch {
			case swap.Clicked() && pairReady:
				a.setCompareRevisions(r, cs.to, cs.from)
			case from != cs.from || to != cs.to:
				a.setCompareRevisions(r, from, to)
			}
		})
	})
}

func (a *App) revisionSelect(c *ui.Context, label string, value int, revs []HelmRevision) int {
	p := a.pal()
	opts := make([]field.SelectOption, len(revs))
	for i, h := range revs {
		opts[i] = field.SelectOption{Value: strconv.Itoa(h.Revision), Label: fmt.Sprintf("rev %d - %s - %s", h.Revision, h.Status, h.Chart)}
	}
	v := strconv.Itoa(value)
	ui.Row(c.Key("rev-" + label)).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(p.Text3)
		ui.Box(c).Width(300).Children(func() {
			field.Select(c, &v, field.SelectProps{Options: opts, Size: theme.Small, Placeholder: "No revisions", Disabled: len(revs) == 0})
		})
	})
	n, err := strconv.Atoi(v)
	if err != nil {
		return value
	}
	return n
}

// compareCard is the web UI's card-inner-lg; it comes into view when the
// nav or a summary pill asks for its section.
func compareCard(c *ui.Context, p *palette, id string, cs *helmCompare, body func()) {
	e := ui.Column(c.Key("sec-"+id)).MinWidth(0).Gap(12).Padding(16).Radius(12).Border(1, p.Border).Background(p.Surface).Children(body)
	if id != "" && cs.jump == id {
		e.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart, Animation: &ui.Smooth})
		cs.jump = ""
	}
}

func (a *App) helmCompareNav(c *ui.Context, cs *helmCompare) {
	p := a.pal()
	ui.Column(c).Width(220).Shrink(0).Padding(8).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Text(c, "COMPARE").FontSize(11).FontWeight(500).TextColor(p.Text3).Padding(0, 8, 8, 8)
		for _, s := range helmCompareSections {
			b := ui.ButtonBase(c.Key("nav-"+s[0])).Label(s[1]).Row().Padding(6, 8).Radius(6).Cursor(ui.CursorPointer)
			color := p.Text2
			if b.Hovered() {
				b.Background(p.Elevated)
				color = p.Text
			}
			b.Children(func() { ui.Text(c, s[1]).FontSize(12).TextColor(color) })
			if b.Clicked() {
				cs.jump = s[0]
			}
		}
	})
}

func sectionHeader(c *ui.Context, p *palette, icon *ui.SVG, title, desc string, badges func()) {
	ui.Row(c).Wrap().Gap(12).Justify(ui.SpaceBetween).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(240).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).FontSize(16).TextColor(p.Text2)
				ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(p.Text)
			})
			ui.Text(c, desc).FontSize(14).TextColor(p.Text2).Wrap()
		})
		if badges != nil {
			ui.Row(c).Wrap().Gap(6).Children(badges)
		}
	})
}

func compareLoading(c *ui.Context, p *palette, label string, height float32) {
	ui.Column(c).Height(height).Center().Gap(8).Children(func() {
		feedback.Spin(c, feedback.SpinProps{}, nil)
		ui.Text(c, label).FontSize(12).TextColor(p.Text2)
	})
}

func compareEmpty(c *ui.Context, p *palette, label string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(12).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.5)).Children(func() {
		ui.Icon(c, lucide.CircleCheck()).FontSize(16).TextColor(p.Success)
		ui.Text(c, label).FontSize(14).TextColor(p.Text2)
	})
}

func compareError(c *ui.Context, p *palette, err error) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).Padding(12).Radius(8).Border(1, p.Error.Alpha(0.3)).Background(p.Error.Alpha(0.1)).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Error)
		msg := "Failed to load this comparison surface."
		if err != nil {
			msg = err.Error()
		}
		ui.Text(c, msg).FontSize(14).TextColor(p.Text2).Wrap().Selectable()
	})
}

func (a *App) helmCompareSummary(c *ui.Context, cs *helmCompare, left, right *HelmRevision) {
	p := a.pal()
	compareCard(c, p, "summary", cs, func() {
		ui.Column(c).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.GitCompare()).FontSize(16).TextColor(p.Text2)
				ui.Text(c, fmt.Sprintf("Revision %d -> %d", cs.from, cs.to)).FontSize(16).FontWeight(600).TextColor(p.Text)
			})
			ui.Text(c, "Start with the rendered manifest diff below, then use resources, values, hooks, and notes as supporting evidence.").
				FontSize(14).TextColor(p.Text2).Wrap()
		})
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "EVIDENCE").FontSize(12).FontWeight(500).TextColor(p.Text3)
			textPill := func(label, id string, s *helmTextSection) {
				st := helmDiffStats(s.diff)
				a.signalPill(c, cs, label, id, st.summary(), cond(st.changed, "info", "neutral"), s.loading, s.err)
			}
			textPill("Manifest", "manifest", &cs.manifest)
			resVal, resTone := "same", "neutral"
			if d := cs.res; d != nil {
				n := len(d.Added) + len(d.Removed) + len(d.Modified)
				switch {
				case d.ParseErrorCount > 0:
					resVal, resTone = fmt.Sprintf("partial, %d changed", n), "warning"
				case n > 0:
					resVal, resTone = fmt.Sprintf("%d changed", n), "warning"
				}
			}
			a.signalPill(c, cs, "Resources", "resources", resVal, resTone, cs.resLoading, cs.resErr)
			textPill("Effective values", "effective-values", &cs.effective)
			textPill("Overrides", "overrides", &cs.overrides)
			hookVal, hookTone := "same", "neutral"
			if d := cs.hooks; d != nil {
				n := len(d.Added) + len(d.Removed) + len(d.Modified)
				hookVal, hookTone = fmt.Sprintf("%d changed", n), cond(n > 0, "warning", "neutral")
			}
			a.signalPill(c, cs, "Hooks", "hooks", hookVal, hookTone, cs.hooksLoading, cs.hooksErr)
			textPill("Notes", "notes", &cs.notes)
		})
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "RELEASE METADATA").FontSize(12).FontWeight(500).TextColor(p.Text3)
			val := func(r *HelmRevision, f func(*HelmRevision) string) string {
				if r == nil {
					return ""
				}
				return f(r)
			}
			updated := func(r *HelmRevision) string {
				if r.Updated.IsZero() {
					return ""
				}
				return r.Updated.Local().Format("Jan 2, 2006, 3:04 PM")
			}
			rows := []metadataRow{
				{"Chart", val(left, func(r *HelmRevision) string { return r.Chart }), val(right, func(r *HelmRevision) string { return r.Chart }), false},
				{"Status", val(left, func(r *HelmRevision) string { return r.Status }), val(right, func(r *HelmRevision) string { return r.Status }), true},
				{"App version", val(left, func(r *HelmRevision) string { return r.AppVersion }), val(right, func(r *HelmRevision) string { return r.AppVersion }), false},
				{"Updated", val(left, updated), val(right, updated), false},
			}
			a.metadataTable(c, cs.from, cs.to, rows)
		})
	})
}

func (a *App) signalPill(c *ui.Context, cs *helmCompare, label, id, value, tone string, loading bool, err error) {
	p := a.pal()
	switch {
	case err != nil:
		value, tone = "failed", "warning"
	case loading:
		value, tone = "loading", "neutral"
	}
	b := ui.ButtonBase(c.Key("pill-"+id)).Label(label).Row().Gap(8).AlignItems(ui.Center).Padding(6, 10).Radius(6).
		Border(1, p.Border).Cursor(ui.CursorPointer)
	b.Background(cond(b.Hovered(), p.Elevated, p.Surface))
	b.Children(func() {
		ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(p.Text2)
		severityBadge(c, value, tone)
	})
	if b.Clicked() {
		cs.jump = id
	}
}

type metadataRow struct {
	label, left, right string
	status             bool
}

func (a *App) metadataTable(c *ui.Context, from, to int, rows []metadataRow) {
	p := a.pal()
	tracks := []ui.Track{ui.Fixed(120), ui.Fr(1), ui.Fixed(24), ui.Fr(1), ui.Fixed(80)}
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.5)).Clip().Children(func() {
		ui.Grid(c).ColumnTracks(tracks...).Gap(12).Padding(8, 12).Background(p.Surface.Alpha(0.7)).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			for _, h := range []string{"Field", fmt.Sprintf("Rev %d", from), "", fmt.Sprintf("Rev %d", to)} {
				ui.Text(c, h).FontSize(12).FontWeight(500).TextColor(p.Text3)
			}
			ui.Text(c, "Diff").FontSize(12).FontWeight(500).TextColor(p.Text3).TextAlign(ui.End)
		})
		for i, r := range rows {
			changed := r.left != r.right
			g := ui.Grid(c.Key(i)).ColumnTracks(tracks...).Gap(12).Padding(10, 12).AlignItems(ui.Center)
			if i > 0 {
				g.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
			}
			if changed {
				g.Background(p.AccentMuted.Alpha(0.3))
			}
			g.Children(func() {
				ui.Text(c, r.label).FontSize(14).FontWeight(500).TextColor(p.Text2)
				metadataValue(c, p, r.left, r.status, true)
				ui.Text(c, "->").FontSize(14).TextColor(p.Text3).TextAlign(ui.Center)
				metadataValue(c, p, r.right, r.status, false)
				ui.Row(c).Justify(ui.End).Children(func() { severityBadge(c, cond(changed, "changed", "same"), cond(changed, "info", "neutral")) })
			})
		}
	})
}

func metadataValue(c *ui.Context, p *palette, v string, status, muted bool) {
	if status && v != "" {
		ui.Row(c).Children(func() { statusTag(c, v, helmStatusTone(v)) })
		return
	}
	ui.Text(c, cmp.Or(v, "-")).FontSize(14).TextColor(cond(muted, p.Text2, p.Text)).Wrap().MinWidth(0)
}

func (a *App) helmTextDiffSection(c *ui.Context, cs *helmCompare, id string, icon *ui.SVG, title, desc string, s *helmTextSection, empty string) {
	p := a.pal()
	st := helmDiffStats(s.diff)
	compareCard(c, p, id, cs, func() {
		var badges func()
		if !s.loading && s.err == nil {
			badges = func() {
				severityBadge(c, cond(st.changed, fmt.Sprintf("%d hunks", st.hunks), "same"), cond(st.changed, "info", "neutral"))
				if st.changed {
					severityBadge(c, fmt.Sprintf("+%d", st.additions), "success")
					severityBadge(c, fmt.Sprintf("-%d", st.removals), "error")
				}
			}
		}
		sectionHeader(c, p, icon, title, desc, badges)
		switch {
		case s.loading:
			compareLoading(c, p, "Computing diff...", 144)
		case s.err != nil:
			compareError(c, p, s.err)
		case !st.changed || s.view == nil:
			compareEmpty(c, p, empty)
		default:
			h := min(float32(len(s.view.kinds))*19.5+16, 620)
			ui.Column(c).Height(h).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.6)).Clip().Children(func() {
				diffView(c, theme.TokensOf(c), "diff-"+id, s.view, empty)
			})
		}
	})
}

func (a *App) helmHooksSection(c *ui.Context, cs *helmCompare) {
	p := a.pal()
	d := cs.hooks
	compareCard(c, p, "hooks", cs, func() {
		var badges func()
		if !cs.hooksLoading && cs.hooksErr == nil && d != nil {
			badges = func() { changeCountBadges(c, len(d.Modified), len(d.Added), len(d.Removed)) }
		}
		sectionHeader(c, p, lucide.Anchor(), "Hooks diff",
			"Helm hooks can fail before or after normal resources, so changed hooks are called out separately from the rendered manifest.", badges)
		switch {
		case cs.hooksLoading:
			compareLoading(c, p, "Comparing hooks...", 128)
		case cs.hooksErr != nil:
			compareError(c, p, cs.hooksErr)
		case d == nil || len(d.Added)+len(d.Removed)+len(d.Modified) == 0:
			compareEmpty(c, p, "No hook changes found.")
		default:
			hookGroup(c, p, "Modified hooks", "info", d.Modified)
			hookGroup(c, p, "Added hooks", "success", d.Added)
			hookGroup(c, p, "Removed hooks", "error", d.Removed)
		}
	})
}

func changeCountBadges(c *ui.Context, modified, added, removed int) {
	severityBadge(c, fmt.Sprintf("%d modified", modified), cond(modified > 0, "info", "neutral"))
	severityBadge(c, fmt.Sprintf("%d added", added), cond(added > 0, "success", "neutral"))
	severityBadge(c, fmt.Sprintf("%d removed", removed), cond(removed > 0, "error", "neutral"))
}

func groupTitle(c *ui.Context, p *palette, title, tone string, n int) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		severityBadge(c, strconv.Itoa(n), tone)
		ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
	})
}

func hookGroup(c *ui.Context, p *palette, title, tone string, hooks []HelmHook) {
	if len(hooks) == 0 {
		return
	}
	ui.Column(c.Key(title)).Gap(8).Children(func() {
		groupTitle(c, p, title, tone, len(hooks))
		ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).Gap(8).Children(func() {
			for i, h := range hooks {
				ui.Column(c.Key(i)).MinWidth(0).Gap(8).Padding(12).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.5)).Children(func() {
					ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
						kindBadge(c, h.Kind)
						ui.Text(c, h.Name).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle().MinWidth(0)
						if h.Status != "" {
							statusTag(c, h.Status, helmStatusTone(h.Status))
						}
						if h.ManifestChanged {
							severityBadge(c, "manifest changed", "info")
						}
					})
					ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
						if h.Namespace != "" {
							ui.Text(c, h.Namespace).FontSize(12).TextColor(p.Text3)
						}
						for _, ev := range h.Events {
							severityBadge(c, ev, "neutral")
						}
						if h.Weight != 0 {
							ui.Text(c, fmt.Sprintf("weight %d", h.Weight)).FontSize(12).TextColor(p.Text3)
						}
					})
				})
			}
		})
	})
}

func (a *App) helmResourcesSection(c *ui.Context, cs *helmCompare, left, right *HelmRevision) {
	p := a.pal()
	d := cs.res
	compareCard(c, p, "resources", cs, func() {
		var badges func()
		if !cs.resLoading && cs.resErr == nil && d != nil {
			badges = func() {
				changeCountBadges(c, len(d.Modified), len(d.Added), len(d.Removed))
				if d.ParseErrorCount > 0 {
					severityBadge(c, fmt.Sprintf("%d unparsed", d.ParseErrorCount), "warning")
				}
			}
		}
		sectionHeader(c, p, lucide.Link2(), "Rendered resources",
			"Compact index of rendered Kubernetes objects. Use the manifest diff for exact YAML.", badges)
		switch {
		case cs.resLoading:
			compareLoading(c, p, "Comparing rendered resources...", 128)
			return
		case cs.resErr != nil:
			compareError(c, p, cs.resErr)
			return
		case d == nil:
			compareEmpty(c, p, "No rendered resource changes found.")
			return
		}
		changed := len(d.Added) + len(d.Removed) + len(d.Modified)
		chartChanged := left != nil && right != nil && left.Chart != right.Chart
		lowPairing := chartChanged && changed > 0 && len(d.Modified)+len(d.Unchanged) == 0
		if d.ParseErrorCount > 0 {
			compareWarning(c, p, "Rendered resource list may be incomplete.", fmt.Sprintf(
				"Radar could not parse %d rendered manifest document%s for resource grouping. Use the rendered manifest diff above as the source of truth.",
				d.ParseErrorCount, cond(d.ParseErrorCount == 1, "", "s")), nil)
		}
		if lowPairing {
			compareWarning(c, p, "Resource identities do not overlap.",
				"The chart changed and Radar cannot pair old and new resources by name. Use the manifest diff above for the cause; the rows below are identity context.",
				func() {
					ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).Gap(8).Children(func() {
						for _, x := range [][2]string{{"Added:", summarizeResourceKinds(d.Added)}, {"Removed:", summarizeResourceKinds(d.Removed)}} {
							ui.Row(c.Key(x[0])).Gap(4).Children(func() {
								ui.Text(c, x[0]).FontSize(12).FontWeight(500).TextColor(p.Text)
								ui.Text(c, x[1]).FontSize(12).TextColor(p.Text2).Wrap()
							})
						}
					})
				})
		}
		switch {
		case changed == 0:
			compareEmpty(c, p, cond(d.ParseErrorCount > 0, "No rendered resource changes found in parsed documents.", "No rendered resource changes found."))
		case lowPairing:
			ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).Gap(12).Children(func() {
				a.resourceChangeList(c, cs, "Added", "success", d.Added, 8)
				a.resourceChangeList(c, cs, "Removed", "error", d.Removed, 8)
			})
		default:
			if len(d.Modified) > 0 {
				ui.Column(c).Gap(8).Children(func() {
					groupTitle(c, p, "Modified in place", "info", len(d.Modified))
					for i, m := range d.Modified {
						modifiedResource(c.Key(i), p, m, cs.from, cs.to)
					}
				})
			}
			a.resourceChangeList(c, cs, "Added", "success", d.Added, 12)
			a.resourceChangeList(c, cs, "Removed", "error", d.Removed, 12)
		}
	})
}

func compareWarning(c *ui.Context, p *palette, title, body string, extra func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).Padding(12).Radius(8).Border(1, p.Warning.Alpha(0.3)).Background(p.Warning.Alpha(0.1)).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
			ui.Text(c, body).FontSize(14).TextColor(p.Text2).Wrap()
			if extra != nil {
				ui.Box(c).MarginTop(4).Children(extra)
			}
		})
	})
}

func (a *App) resourceChangeList(c *ui.Context, cs *helmCompare, title, tone string, refs []HelmResourceRef, limit int) {
	if len(refs) == 0 {
		return
	}
	p := a.pal()
	expanded := cs.expanded[title]
	shown := refs
	if !expanded && len(refs) > limit {
		shown = refs[:limit]
	}
	ui.Column(c.Key("list-" + title)).Gap(8).MinWidth(0).Children(func() {
		groupTitle(c, p, title, tone, len(refs))
		ui.Column(c).Gap(6).Children(func() {
			for i, r := range shown {
				ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Padding(6, 8).Radius(6).Border(1, p.Border).Background(p.Well.Alpha(0.5)).Children(func() {
					kindBadge(c, r.Kind)
					resourceName(c, p, r)
				})
			}
		})
		if len(refs) > limit {
			label := cond(expanded, "Show fewer", fmt.Sprintf("Show %d more", len(refs)-len(shown)))
			b := ui.ButtonBase(c.Key("more")).Label(label).Padding(4, 8).Radius(6).Cursor(ui.CursorPointer).AlignSelf(ui.Start)
			color := p.Text2
			if b.Hovered() {
				b.Background(p.Elevated)
				color = p.Text
			}
			b.Children(func() { ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(color) })
			if b.Clicked() {
				cs.expanded[title] = !expanded
			}
		}
	})
}

func resourceName(c *ui.Context, p *palette, r HelmResourceRef) {
	ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
		ui.Text(c, r.Name).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap()
		if r.Namespace != "" {
			ui.Text(c, r.Namespace).FontSize(12).TextColor(p.Text3)
		}
	})
}

func modifiedResource(c *ui.Context, p *palette, m HelmResourceChange, from, to int) {
	var fields []HelmFieldChange
	for _, f := range m.Fields {
		// A whole-object "changed" row says nothing the header does not.
		if f.Path == "resource" && formatDiffValue(f.OldValue, f.Path) == "changed" && formatDiffValue(f.NewValue, f.Path) == "changed" {
			continue
		}
		fields = append(fields, f)
	}
	visible := fields[:min(len(fields), 8)]
	hidden := len(fields) - len(visible) + max(0, m.FieldCount-len(m.Fields))
	tracks := []ui.Track{ui.Fr(42), ui.Fr(29), ui.Fr(29)}
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Well.Alpha(0.5)).Clip().Children(func() {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Padding(8, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			kindBadge(c, m.Kind)
			resourceName(c, p, m.HelmResourceRef)
		})
		if len(visible) == 0 {
			msg := "Rendered manifest changed; field-level summary unavailable."
			if m.Summary != "" && m.Summary != "resource changed" {
				msg = m.Summary
			}
			ui.Text(c, msg).FontSize(12).TextColor(p.Text2).Padding(8, 12)
		} else {
			ui.Grid(c).ColumnTracks(tracks...).Padding(8, 12).Gap(12).Background(p.Surface).Children(func() {
				for _, h := range []string{"Field", fmt.Sprintf("Rev %d", from), fmt.Sprintf("Rev %d", to)} {
					ui.Text(c, h).FontSize(12).FontWeight(500).TextColor(p.Text3)
				}
			})
			for i, f := range visible {
				ui.Grid(c.Key(i)).ColumnTracks(tracks...).Padding(8, 12).Gap(12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
					ui.Text(c, formatPathLabel(f.Path)).FontSize(12).Font(fontMono).TextColor(p.Text2).Wrap().Tooltip(f.Path)
					ui.Text(c, formatDiffValue(f.OldValue, f.Path)).FontSize(12).TextColor(p.Text2).Wrap().Tooltip(formatFullDiffValue(f.OldValue, f.Path))
					ui.Text(c, formatDiffValue(f.NewValue, f.Path)).FontSize(12).FontWeight(500).TextColor(p.Text).Wrap().Tooltip(formatFullDiffValue(f.NewValue, f.Path))
				})
			}
		}
		if hidden > 0 {
			ui.Text(c, fmt.Sprintf("+%d more changed field%s in the manifest diff", hidden, cond(hidden == 1, "", "s"))).
				FontSize(12).TextColor(p.Text3).Padding(8, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
		}
	})
}
