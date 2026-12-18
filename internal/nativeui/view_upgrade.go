package nativeui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	ur "github.com/skyhook-io/radar/pkg/upgradereadiness"
)

// upgradeView is the Upgrade impact tab of Checks: one scan per target
// version, the last one shown while another is read.
type upgradeView struct {
	reads   map[string]*upgRead // by target asked for, "" for the next minor
	context string              // whose scans reads holds
	target  string
	shown   *upgRead
	scroll  ui.ScrollState

	open      map[string]bool // checks
	groupOpen map[string]bool // issue types, by check and index
	groupAll  map[string]bool
	method    bool

	plans loaded[ResourceList]
}

type upgRead struct {
	data    upgResponse
	ok      bool
	err     error
	loading bool
	gen     int
	at      time.Time
}

func newUpgradeView() *upgradeView {
	return &upgradeView{reads: map[string]*upgRead{}, open: map[string]bool{}, groupOpen: map[string]bool{}, groupAll: map[string]bool{}}
}

func (a *App) loadUpgrade(refresh bool) {
	v := a.upgrade
	if v.context != a.context {
		v.reads, v.shown, v.context = map[string]*upgRead{}, nil, a.context
	}
	r := v.reads[v.target]
	if r == nil {
		r = &upgRead{}
		v.reads[v.target] = r
	}
	if a.upgPlansServed() && !v.plans.loading {
		pollRead(a, map[string]time.Time{}, "plans", &v.plans, 0, func(ctx context.Context) (ResourceList, error) {
			return a.client.ListResources(ctx, "plans", "upgrade.cattle.io", nil)
		}, nil)
	}
	if !refresh && (r.loading || r.ok && time.Since(r.at) < upgStale) {
		return
	}
	r.gen++
	gen, target := r.gen, v.target
	r.loading = true
	go func() {
		d, err := a.client.UpgradeImpact(context.Background(), target, refresh)
		a.post(func() {
			if gen != r.gen {
				return
			}
			r.loading, r.err, r.at = false, err, time.Now()
			if err == nil {
				r.data, r.ok = d, true
			}
		})
	}()
}

func (a *App) upgPlansServed() bool {
	return slices.ContainsFunc(a.catalog.all, func(r APIResource) bool { return r.Group == "upgrade.cattle.io" && r.Name == "plans" })
}

func (a *App) setUpgradeTarget(t string) {
	a.upgrade.target = t
	a.loadUpgrade(false)
}

// upgradePage is the web UI's UpgradeReadinessView.
func (a *App) upgradePage(c *ui.Context, tk *theme.Tokens) {
	v := a.upgrade
	p := a.pal()
	r := v.reads[v.target]
	if r == nil {
		r = &upgRead{}
	}
	shown := r
	if !r.ok && r.err == nil && v.shown != nil && v.shown.ok {
		shown = v.shown // what the last target said, until this one answers
	}
	if r.ok {
		v.shown = r
	}
	ui.Scroll(c.Key("upgrade-scroll")).TrackScroll(&v.scroll).Fill().Children(func() {
		ui.Column(c).Padding(16).Gap(16).Children(func() {
			switch {
			case r.err != nil:
				a.upgPlansNotice(c, p)
				a.upgError(c, p, r.err)
			case !shown.ok:
				a.upgPlansNotice(c, p)
				ui.Column(c.Key("loading")).MinHeight(320).Center().Gap(10).Children(func() {
					feedback.Spin(c, feedback.SpinProps{}, nil)
					ui.Text(c, "Analyzing upgrade impact…").FontSize(14).TextColor(p.Text2)
				})
			default:
				a.upgBody(c, p, shown, r.loading, shown != r)
			}
		})
	})
}

func (a *App) upgError(c *ui.Context, p *palette, err error) {
	var ae *APIError
	body := "Failed to analyze upgrade impact."
	isAPI := errors.As(err, &ae)
	if isAPI {
		body = ae.Error()
	}
	ui.Column(c.Key("error")).MinHeight(320).Center().Gap(6).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(28).TextColor(p.Text3).MarginBottom(4)
		ui.Text(c, "Unable to analyze upgrade impact").FontSize(14).FontWeight(600).TextColor(p.Text)
		ui.Text(c, body).FontSize(13).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MaxWidth(480).Selectable()
		if isAPI && ae.Status == http.StatusBadRequest {
			ui.Row(c).MarginTop(8).Children(func() {
				if a.brandButton(c.Key("next"), "Use next Kubernetes version") {
					a.setUpgradeTarget("")
				}
			})
		}
	})
}

func (a *App) upgBody(c *ui.Context, p *palette, read *upgRead, fetching, previous bool) {
	v := a.upgrade
	d := read.data
	noAccess := d.Coverage.State == "no_access"
	cv := d.Coverage
	chkPageHeader(c, p, "Upgrade impact",
		"Find configuration and compatibility changes before upgrading Kubernetes "+d.CurrentVersion+" → "+d.TargetVersion+".", func() {
			if !noAccess {
				ui.Row(c.Key("target")).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Target").FontSize(12).TextColor(p.Text3)
					selected := orDefault(v.target, d.TargetVersion)
					opts := upgTargetOptions(d.CurrentVersion, d.ReviewedThrough, selected)
					if len(opts) > 1 {
						value := selected
						options := make([]field.SelectOption, len(opts))
						for i, o := range opts {
							options[i] = field.SelectOption{Value: o, Label: o}
						}
						ui.Box(c).Width(96).Children(func() {
							field.Select(c.Key("pick"), &value, field.SelectProps{Options: options, Size: theme.Small}).Label("Target Kubernetes version").FillWidth()
						})
						if value != selected {
							a.setUpgradeTarget(value)
						}
					} else {
						ui.Text(c, d.TargetVersion).FontSize(12).FontWeight(500).TextColor(p.Text).Padding(6, 10).Radius(6).Background(p.Elevated)
					}
				})
			}
			at := d.ObservedAt
			if at.IsZero() {
				at = read.at
			}
			a.chkFreshness(c, p, false, at, fetching, func() { a.loadUpgrade(true) })
		})
	if previous && v.target != "" && v.target != d.TargetVersion {
		upgNotice(c.Key("previous"), p, "Analyzing Kubernetes "+v.target,
			"Results for Kubernetes "+d.TargetVersion+" remain visible until the new scan completes.")
	}
	if !noAccess {
		upgSummaryCard(c.Key("summary"), p, d)
	}
	if !noAccess && upgCompareMinor(d.TargetVersion, d.ReviewedThrough) > 0 {
		upgNotice(c.Key("reviewed"), p, "Coverage ends at Kubernetes "+d.ReviewedThrough,
			"Known results are shown, but checks added after "+d.ReviewedThrough+" are not included for "+d.TargetVersion+
				". Update Radar when a release with "+d.TargetVersion+" coverage is available, then run this scan again.")
	}
	if !noAccess && len(cv.ScopedNamespaces) > 0 {
		n := len(cv.ScopedNamespaces)
		upgNotice(c.Key("scoped"), p, fmt.Sprintf("Scoped to %d %s", n, cond(n == 1, "namespace", "namespaces")),
			"Results do not cover namespaced configuration outside "+upgFormatNamespaces(cv.ScopedNamespaces)+".")
	}
	if len(a.selectedNamespaces()) > 0 && len(cv.ScopedNamespaces) == 0 && len(cv.ScopedKinds) == 0 && !noAccess {
		upgNotice(c.Key("cluster-wide"), p, "Cluster-wide upgrade scan",
			"The current namespace browsing filter does not limit upgrade checks. Radar evaluates every namespace your identity can read.")
	}
	if !noAccess && len(cv.UnavailableKinds) > 0 {
		upgNotice(c.Key("unavailable"), p, "Some live resources were unavailable", upgUnavailableKindsMessage(cv.UnavailableKinds))
	}
	if n := len(cv.ScopedKinds); !noAccess && n > 0 {
		upgNotice(c.Key("scoped-kinds"), p, fmt.Sprintf("%d cached %s narrower coverage", n, cond(n == 1, "resource kind has", "resource kinds have")),
			"Informer evidence is namespace-limited for "+upgFormatScopedKinds(cv.ScopedKinds)+". Radar does not treat absence outside those per-kind scopes as proof.")
	}
	if cv.State == "partial" && len(cv.ScopedNamespaces) == 0 && len(cv.UnavailableKinds) == 0 && len(cv.ScopedKinds) == 0 {
		upgNotice(c.Key("partial"), p, "Some evidence is incomplete", "Evidence labels on affected rows explain what Radar could not verify.")
	}
	a.upgPlansNotice(c, p)
	if noAccess {
		ui.Column(c.Key("no-access")).Center().Padding(40, 24).Gap(6).Children(func() {
			ui.Icon(c, lucide.FileSearch()).FontSize(28).TextColor(p.Text3).MarginBottom(4)
			ui.Text(c, "Upgrade checks need namespace access").FontSize(14).FontWeight(600).TextColor(p.Text)
			ui.Text(c, "Radar cannot inspect workload configuration in this cluster for your current identity. Ask a cluster administrator for read access, then refresh this page.").
				FontSize(13).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MaxWidth(480)
		})
		return
	}
	a.upgChecks(c.Key("checks"), p, d)
}

// upgNotice is the web UI's CoverageNotice.
func upgNotice(c *ui.Context, p *palette, headline, body string) {
	ui.Row(c).Gap(8).Padding(8, 12).Radius(8).AlignItems(ui.Start).Background(p.Elevated).Border(1, p.Border).Children(func() {
		ui.Icon(c, lucide.FileSearch()).FontSize(16).TextColor(p.Text3).Shrink(0).MarginTop(1)
		ui.RichText(c, ui.Span{Text: headline + ".", Weight: 500, Color: p.Text2}, ui.Span{Text: " " + body}).
			FontSize(12).TextColor(p.Text3).Wrap().Grow(1).Basis(0).MinWidth(0)
	})
}

func (a *App) upgPlansNotice(c *ui.Context, p *palette) {
	v := a.upgrade
	if !a.upgPlansServed() || !v.plans.ok || v.plans.err != nil {
		return
	}
	plans := upgDistributionPlans(v.plans.data.Items)
	if len(plans) == 0 {
		return
	}
	partial := upgPlansLowerBound(&v.plans.data.Coverage)
	ui.Row(c.Key("plans")).Gap(8).Padding(8, 12).Radius(8).AlignItems(ui.Start).Background(p.Elevated).Border(1, p.Border).Children(func() {
		ui.Icon(c, lucide.FileSearch()).FontSize(16).TextColor(p.Text3).Shrink(0).MarginTop(1)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.RichText(c, ui.Span{Text: fmt.Sprintf("%s%d upgrade %s defined for this cluster.", cond(partial, "At least ", ""), len(plans),
				cond(len(plans) == 1, "Plan is", "Plans are")), Weight: 500, Color: p.Text2},
				ui.Span{Text: " system-upgrade-controller upgrades the nodes it selects:"}).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
			for _, pl := range plans {
				ui.Row(c.Key(pl.namespace + "/" + pl.name)).Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
					label := pl.namespace + "/" + pl.name
					b := ui.ButtonBase(c.Key("open")).Label(label).Cursor(ui.CursorPointer)
					b.Children(func() { ui.Text(c, label).FontSize(12).TextColor(p.AccentText) })
					if b.Clicked() {
						a.openRef("Plan", "upgrade.cattle.io", pl.namespace, pl.name)
					}
					ui.Text(c, "· "+pl.version+" · "+pl.state).FontSize(12).TextColor(p.Text3)
				})
			}
		})
	})
}

func upgSummaryCard(c *ui.Context, p *palette, d upgResponse) {
	m := upgSummaryMeta(d.Verdict, d.TargetVersion, d.ReviewedThrough, d.Summary, d.Coverage.State)
	tone := upgDot(p, m.tone)
	bg, border := tone.Alpha(0.05), tone.Alpha(0.3)
	if m.tone == "neutral" {
		bg, border = p.Elevated, p.Border
	}
	icon := map[string]func() *ui.SVG{"error": lucide.CircleAlert, "warning": lucide.TriangleAlert, "info": lucide.FileSearch,
		"neutral": lucide.CircleDashed, "success": lucide.CircleCheck}[m.tone]
	ui.Row(c).Gap(12).GapY(12).Padding(12, 16).Radius(12).AlignItems(ui.Center).Wrap().Background(bg).Border(1, border).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).Basis(280).MinWidth(0).Children(func() {
			ui.Box(c).Padding(8).Radius(999).Background(p.Surface).Shrink(0).Children(func() {
				ui.Icon(c, icon()).FontSize(20).TextColor(upgTone(p, m.tone))
			})
			ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, m.headline).FontSize(14).FontWeight(600).TextColor(p.Text).Wrap()
				ui.Text(c, m.body).FontSize(12).TextColor(p.Text2).Wrap()
			})
		})
		s := d.Summary
		ui.Row(c).Gap(16).GapY(4).AlignItems(ui.Center).Wrap().Children(func() {
			for _, n := range []struct {
				v           int
				tone, label string
			}{{s.Blocked, "error", "blocked"}, {s.Warnings, "warning", "warning"}, {s.Reviews, "info", "review"},
				{s.Passed, "success", "passed"}, {s.Unknown, "neutral", "incomplete"}} {
				if n.v > 0 {
					ui.Row(c.Key(n.label)).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(upgDot(p, n.tone))
						ui.Text(c, fmt.Sprintf("%d %s", n.v, n.label)).FontSize(12).TextColor(p.Text2)
					})
				}
			}
			if s.NotApplicable > 0 {
				ui.Text(c.Key("na"), fmt.Sprintf("%d not applicable", s.NotApplicable)).FontSize(12).TextColor(p.Text2)
			}
		})
	})
}

// upgGrid is whether the window is wide enough for the checks table's three
// columns, as the web's md breakpoint.
func upgGrid(c *ui.Context) bool {
	w, _ := c.Size()
	return w >= 768
}

func (a *App) upgChecks(c *ui.Context, p *palette, d upgResponse) {
	grid := upgGrid(c)
	ui.Column(c).Radius(12).Clip().Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Row(c.Key("head")).Gap(16).Padding(12, 16).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
			ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, "Checks for Kubernetes "+d.TargetVersion).FontSize(14).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "Results are ordered by required action. Expand a row for evidence and remediation.").FontSize(12).TextColor(p.Text3).Wrap()
			})
			ui.Text(c, upgEvaluationSummary(len(d.Checks), d.Summary, upgIncompleteCount(d.Checks))).FontSize(12).TextColor(p.Text3).
				TextAlign(ui.End).Wrap().MaxWidth(320)
		})
		a.upgMethodology(c.Key("method"), p, d)
		if grid {
			ui.Row(c.Key("cols")).Gap(16).Padding(8, 14).Background(p.Elevated).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
				for i, col := range []string{"CHECK", "RESULT", "STATUS"} {
					t := ui.Text(c.Key(col), col).FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
					upgColumn(t, i)
				}
			})
		}
		for i, ch := range upgSortChecks(d.Checks) {
			ui.Column(c.Key("check:"+ch.ID)).BorderWidth(cond[float32](i == 0, 0, 1), 0, 0, 0).BorderColor(p.Border).Children(func() {
				a.upgCheckRow(c, p, ch, grid)
			})
		}
	})
}

// upgColumn sizes a cell of the checks table: 0.9fr (min 230), 1.6fr (min
// 320) and 160.
func upgColumn(e ui.Element, i int) ui.Element {
	switch i {
	case 0:
		return e.Grow(0.9).Basis(0).MinWidth(230)
	case 1:
		return e.Grow(1.6).Basis(0).MinWidth(320)
	}
	return e.Width(160).Shrink(0)
}

func (a *App) upgMethodology(c *ui.Context, p *palette, d upgResponse) {
	v := a.upgrade
	cv := d.Coverage
	ui.Column(c).Background(p.Base.Alpha(0.3)).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
		b := ui.ButtonBase(c.Key("toggle")).Label("Coverage and methodology").Row().Gap(16).Padding(10, 16).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(p.Hover.Alpha(0.5))
		}
		b.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Icon(c, lucide.FileSearch()).FontSize(14).TextColor(p.Text3)
				ui.Text(c, "Coverage and methodology").FontSize(12).FontWeight(500).TextColor(p.Text2)
			})
			ui.Text(c, "Reviewed through Kubernetes "+d.ReviewedThrough).FontSize(12).TextColor(p.Text3).SingleLine()
			ui.Icon(c, cond(v.method, lucide.ChevronUp, lucide.ChevronDown)()).FontSize(14).TextColor(p.Text3)
		})
		if b.Clicked() {
			v.method = !v.method
		}
		if !v.method {
			return
		}
		second := "Coverage is partial; affected rows explain which evidence was missing, unreadable, or outside the scan scope."
		switch {
		case len(cv.UnavailableKinds) > 0:
			second = upgUnavailableKindsMessage(cv.UnavailableKinds)
		case len(cv.ScopedKinds) > 0:
			second = "Cached evidence has per-kind namespace ceilings for " + upgFormatScopedKinds(cv.ScopedKinds) + "."
		case cv.State == "complete":
			second = "Every required evidence source for the displayed checks was readable."
		}
		ui.Column(c.Key("body")).Gap(8).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Radar evaluated the checks relevant to Kubernetes "+d.CurrentVersion+" → "+d.TargetVersion+
				". Release-specific checks outside this upgrade path are excluded instead of being counted as passed or not applicable.").
				FontSize(12).LineHeight(1.6).TextColor(p.Text2).Wrap()
			ui.Text(c, "Results use live cluster resources and the row-specific evidence scope shown below. "+second).
				FontSize(12).LineHeight(1.6).TextColor(p.Text2).Wrap()
			ui.Row(c.Key("docs")).Children(func() {
				a.chkLink(c.Key("link"), p, "View the complete check catalog and evidence model", upgradeDocsURL)
			})
		})
	})
}

func (a *App) upgCheckRow(c *ui.Context, p *palette, ch ur.Check, grid bool) {
	v := a.upgrade
	meta := upgStatusOf(ch.Status)
	open := v.open[ch.ID]
	icon := map[ur.CheckStatus]func() *ui.SVG{"blocked": lucide.CircleAlert, "warning": lucide.TriangleAlert, "review": lucide.FileSearch,
		"unknown": lucide.CircleDashed, "passed": lucide.CircleCheck, "not_applicable": lucide.CircleMinus}[ch.Status]
	if icon == nil {
		icon = lucide.CircleDashed
	}
	iconColor := upgTone(p, meta.tone)
	if ch.Status == "not_applicable" {
		iconColor = p.TextDisabled
	}
	label := upgEvidenceLabel(ch)
	coverage := upgEvidenceCoverageLabel(ch)
	b := ui.ButtonBase(c.Key("row")).Label(ch.Title).Padding(10, 14).Cursor(ui.CursorPointer)
	if grid {
		b.Row().Gap(16).AlignItems(ui.Center)
	} else {
		b.Column().Gap(8).AlignItems(ui.Stretch)
	}
	if b.Hovered() {
		b.Background(p.Hover.Alpha(0.5))
	}
	b.Children(func() {
		first := ui.Row(c.Key("title")).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon()).FontSize(16).TextColor(iconColor).Shrink(0)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, ch.Title).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Tooltip(ch.Title)
				ui.Text(c, ch.Category).FontSize(11).TextColor(p.Text3)
			})
		})
		result := ui.Text(c.Key("summary"), ch.Summary).FontSize(12).LineHeight(1.65).TextColor(p.Text2).Wrap().MinWidth(0)
		status := ui.Row(c.Key("status")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
				upgBadge(c, p, meta.label, meta.tone)
				if label != "" {
					ui.Text(c, label).FontSize(11).TextColor(p.Text3)
				}
				if coverage != "" {
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						warn := cond(p == &darkPalette, rgbHex(0xfcd34d), rgbHex(0xb45309))
						ui.Icon(c, lucide.TriangleAlert()).FontSize(12).TextColor(warn)
						ui.Text(c, coverage).FontSize(11).FontWeight(500).TextColor(warn)
					})
				}
			})
			ui.Icon(c, cond(open, lucide.ChevronUp, lucide.ChevronDown)()).FontSize(16).TextColor(p.Text3)
		})
		if grid {
			upgColumn(first, 0)
			upgColumn(result, 1)
			upgColumn(status, 2)
		} else {
			result.PaddingLeft(26)
			status.PaddingLeft(26)
		}
	})
	if b.Clicked() {
		v.open[ch.ID] = !open
	}
	if !open {
		return
	}
	ui.Column(c.Key("detail")).Gap(12).Padding(12, 16).Background(p.Base.Alpha(0.4)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		groups := upgGroupFindings(ch.Findings)
		if len(ch.Findings) > 0 {
			ui.Column(c.Key("issues")).Gap(8).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "ISSUE TYPES").FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3).Grow(1)
					ui.Text(c, plural(len(groups), "type", "types")+" · "+plural(len(ch.Findings), "finding", "findings")).FontSize(11).TextColor(p.Text3)
				})
				ui.Column(c).Radius(8).Clip().Background(p.Surface).Border(1, p.Border).Children(func() {
					for i, g := range groups {
						ui.Column(c.Key(i)).BorderWidth(cond[float32](i == 0, 0, 1), 0, 0, 0).BorderColor(p.Border).Children(func() {
							a.upgIssueType(c, p, ch, fmt.Sprintf("%s#%d", ch.ID, i), g)
						})
					}
				})
			})
		}
		ui.Row(c.Key("notes")).Gap(16).GapY(8).Wrap().AlignItems(ui.Center).PaddingTop(cond[float32](len(ch.Findings) > 0, 12, 0)).
			BorderWidth(cond[float32](len(ch.Findings) > 0, 1, 0), 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			warn := cond(p == &darkPalette, rgbHex(0xfcd34d), rgbHex(0xb45309))
			if ch.Caveat != "" {
				upgNote(c.Key("caveat"), lucide.TriangleAlert(), "Coverage note: "+ch.Caveat, warn)
			}
			if ch.EvidenceNote != "" {
				upgNote(c.Key("evidence"), lucide.FileSearch(), "Evidence scope: "+ch.EvidenceNote, p.Text3)
			}
			upgNote(c.Key("scope"), lucide.FileSearch(), "Check scope: "+ch.Scope, p.Text3)
			for i, r := range ch.References {
				a.upgReference(c.Key(i), p, r)
			}
		})
	})
}

func upgNote(c *ui.Context, icon *ui.SVG, text string, color ui.Color) {
	ui.Row(c).Gap(6).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(color).Shrink(0).MarginTop(1)
		ui.Text(c, text).FontSize(12).TextColor(color).Wrap().MinWidth(0).Selectable()
	})
}

func (a *App) upgReference(c *ui.Context, p *palette, r ur.Reference) {
	b := ui.ButtonBase(c).Label(r.Title).Row().Gap(4).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Tooltip(r.URL)
	b.Children(func() {
		ui.Icon(c, lucide.BookOpen()).FontSize(12).TextColor(p.AccentText)
		ui.Text(c, r.Title).FontSize(12).TextColor(p.AccentText)
		ui.Icon(c, lucide.ExternalLink()).FontSize(10).TextColor(p.AccentText)
	})
	if b.Clicked() {
		a.openExternal(r.URL)
	}
}

func (a *App) upgIssueType(c *ui.Context, p *palette, ch ur.Check, key string, g upgFindingGroup) {
	v := a.upgrade
	f := g.findings[0]
	level := upgLevelMeta(f.Level)
	open := v.groupOpen[key]
	b := ui.ButtonBase(c.Key("head")).Label(f.Title).Row().Gap(12).Padding(10, 12).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(p.Hover.Alpha(0.5))
	}
	b.Children(func() {
		ui.Row(c).Gap(8).GapY(4).AlignItems(ui.Center).Wrap().Grow(1).Basis(0).MinWidth(0).Children(func() {
			upgBadge(c, p, level.label, level.tone)
			ui.Text(c, f.Title).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0).Tooltip(f.Title)
		})
		ui.Text(c, plural(len(g.findings), "finding", "findings")).FontSize(11).TextColor(p.Text3).Shrink(0)
		ui.Icon(c, cond(open, lucide.ChevronUp, lucide.ChevronDown)()).FontSize(14).TextColor(p.Text3)
	})
	if b.Clicked() {
		v.groupOpen[key] = !open
	}
	if !open {
		return
	}
	refs := upgIssueReferences(ch.References, f.References)
	ui.Column(c.Key("body")).Gap(12).Padding(12).Background(p.Base.Alpha(0.3)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		detail := func(icon *ui.SVG, label, text string) {
			ui.Row(c.Key(label)).Gap(8).AlignItems(ui.Start).Grow(1).Basis(240).MinWidth(0).Children(func() {
				ui.Icon(c, icon).FontSize(14).TextColor(p.Text3).Shrink(0).MarginTop(1)
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Text(c, label).FontSize(11).FontWeight(500).LetterSpacing(0.5).TextColor(p.Text3)
					ui.Text(c, text).FontSize(12).LineHeight(1.65).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
				})
			})
		}
		ui.Row(c.Key("details")).Gap(12).GapY(12).Wrap().AlignItems(ui.Start).Children(func() {
			detail(lucide.TriangleAlert(), "IMPACT", f.Impact)
			detail(lucide.Wrench(), "REMEDIATION", f.Remediation)
		})
		if f.AppliesFrom != "" || len(refs) > 0 {
			ui.Row(c.Key("refs")).Gap(16).GapY(4).Wrap().AlignItems(ui.Center).PaddingTop(8).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
				if f.AppliesFrom != "" {
					ui.Text(c, "Applies from Kubernetes "+f.AppliesFrom).FontSize(11).TextColor(p.Text3)
				}
				for i, r := range refs {
					a.upgReference(c.Key(i), p, r)
				}
			})
		}
		all := v.groupAll[key]
		list := g.findings
		if !all && len(list) > upgFindingCap {
			list = list[:upgFindingCap]
		}
		ui.Column(c.Key("findings")).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
			for i, x := range list {
				ui.Column(c.Key(i)).BorderWidth(cond[float32](i == 0, 0, 1), 0, 0, 0).BorderColor(p.Border.Alpha(0.7)).Children(func() {
					a.upgFindingRow(c, p, x)
				})
			}
		})
		if len(g.findings) > upgFindingCap {
			label := cond(all, "Show fewer findings", fmt.Sprintf("Show all %d findings", len(g.findings)))
			mb := ui.ButtonBase(c.Key("more")).Label(label).Padding(4).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
			mb.Children(func() { ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText) })
			if mb.Clicked() {
				v.groupAll[key] = !all
			}
		}
	})
}

func (a *App) upgFindingRow(c *ui.Context, p *palette, f ur.Finding) {
	ui.Row(c).Gap(12).GapY(4).PaddingY(8).AlignItems(ui.Center).Wrap().Children(func() {
		if r := f.Resource; r != nil {
			label := r.Name
			if r.Namespace != "" {
				label = r.Namespace + "/" + r.Name
			}
			b := ui.ButtonBase(c.Key("res")).Label(r.Kind+" "+label).Row().Gap(6).Padding(2, 4).Radius(4).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
			if b.Hovered() {
				b.Background(p.Hover)
			}
			b.Children(func() {
				kindBadge(c, r.Kind)
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.AccentText).SingleLine().MaxWidth(280).TruncateMiddle()
			})
			if b.Clicked() {
				a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
			}
		}
		ui.Row(c.Key("evidence")).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Icon(c, lucide.FileSearch()).FontSize(12).TextColor(p.Text3).Shrink(0)
			ui.Text(c, f.Evidence.Path).Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine().MinWidth(0).Selectable()
			if f.Evidence.Detail != "" {
				ui.Text(c, " · "+f.Evidence.Detail).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0).Selectable()
			}
		})
		if m := f.ManagedBy; m != nil {
			ns := cond(m.Namespace != "", m.Namespace+"/", "")
			ui.Text(c.Key("managed"), "Managed by "+m.Kind+" "+ns+m.Name).FontSize(11).TextColor(p.Text3)
		}
	})
}
