package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// What the CloudNativePG screens share: their filters and own reads, and the
// notices, tables and empty states of web/src/components/workspace.

type cnpgScreenState struct {
	category string // Clusters: one problem category
	cluster  string // Declarations, Pooling: "namespace/name"
	show     string // Declarations: "failed", "pending" or all
	open     map[string]bool

	scope    string
	operator *pgScreenRead[cnpgsvc.CNPGOperatorResponse]
	poolers  map[string]*pgScreenPooler
	slots    map[string]*pgScreenRead[cnpgsvc.CNPGClusterRuntimeResponse]
}

// pgScreenRead is a read that knows when it last succeeded.
type pgScreenRead[T any] struct {
	loaded[T]
	at time.Time
}

func pgScreenPoll[T any](a *App, due map[string]time.Time, name string, r *pgScreenRead[T], interval time.Duration, read func(context.Context) (T, error)) {
	pollRead(a, due, name, &r.loaded, interval, read, func() {
		if r.err == nil {
			r.at = time.Now()
		}
	})
}

// pgScreens is the screens' state, its reads dropped when they belong to
// another cluster or namespace filter.
func (a *App) pgScreens() *cnpgScreenState {
	s := &a.cnpg.screens
	if scope := a.homeScope(); s.operator == nil || s.scope != scope {
		s.scope = scope
		s.operator = &pgScreenRead[cnpgsvc.CNPGOperatorResponse]{}
		s.poolers = map[string]*pgScreenPooler{}
		s.slots = map[string]*pgScreenRead[cnpgsvc.CNPGClusterRuntimeResponse]{}
	}
	if s.open == nil {
		s.open = map[string]bool{}
	}
	return s
}

// openTab shows one screen with its filters cleared, narrowed to a cluster
// ("namespace/name") where cluster is set.
func (v *cnpgView) openTab(tab, cluster string) {
	v.tab = tab
	v.attention, v.posture, v.query = false, "", ""
	v.screens.category, v.screens.show, v.screens.cluster = "", "", cluster
}

func pgScreenFold(s *cnpgScreenState, c *ui.Context, p *palette, key, label string, body func()) {
	open := s.open[key]
	setFold(c, p, key, label, &open, body)
	s.open[key] = open
}

// pgScreenOpenPage opens an object's own page on a tab.
func (a *App) pgScreenOpenPage(kind, group, namespace, name, tab string) {
	a.openRef(kind, group, namespace, name)
	if d := a.detail; d != nil && d.item.Kind == kind && d.item.Group == group && d.namespace == namespace && d.name == name {
		a.openFull(tab)
	}
}

// pgScreenInspected says the object is the one open beside the screen.
func (a *App) pgScreenInspected(kind, group, namespace, name string) bool {
	d := a.detail
	return d != nil && d.item.Kind == kind && d.item.Group == group && d.namespace == namespace && d.name == name
}

func pgScreenNotice(c *ui.Context, p *palette, body func()) {
	ui.Row(c).Gap(8).Padding(8, 12).Radius(8).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Start).Shrink(0).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Text3).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(body)
	})
}

// pgScreenIncomplete words the incomplete kinds by what was left unread, each
// reason once.
func pgScreenIncomplete(w cnpgWorkspace, kinds []string, jobs bool) string {
	var labels []string
	names := map[string][]string{}
	add := func(kind string, cov *integration.KindCoverage) {
		l := coverageLabel(cov)
		if _, ok := names[l]; !ok {
			labels = append(labels, l)
		}
		names[l] = append(names[l], kind)
	}
	for _, k := range kinds {
		add(cnpgKindNames[k], covOf(w.Coverage, k))
	}
	if jobs {
		add("Job", w.JobCoverage)
	}
	for i, l := range labels {
		labels[i] = strings.Join(names[l], ", ") + " (" + l + ")"
	}
	return strings.Join(labels, "; ")
}

// pgScreenCoverage is the web UI's CoverageNotice: some kinds this screen
// counts were not read.
func (a *App) pgScreenCoverage(c *ui.Context, p *palette, s *cnpgSource, kinds []string, namespace string, jobs bool) {
	var incomplete []string
	for _, k := range s.fleet.Incomplete {
		cov := covOf(s.data.Coverage, k)
		if slices.Contains(kinds, k) && (cov == nil || !readable(*cov, namespace)) {
			incomplete = append(incomplete, k)
		}
	}
	jc := s.data.JobCoverage
	jobs = jobs && jc != nil && coverageIncomplete(jc.State) && !readable(*jc, namespace)
	if len(incomplete) == 0 && !jobs {
		return
	}
	pgScreenNotice(c.Key("coverage"), p, func() {
		ui.Text(c, "Some data used on this screen was not read.").FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		pgScreenFold(a.pgScreens(), c, p, "coverage", "Coverage details", func() {
			ui.Text(c, pgScreenIncomplete(s.data, incomplete, jobs)+". Counts over incomplete data are lower bounds.").
				FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		})
	})
}

// pgScreenStale says a refresh failed while the last good answer stays up.
func pgScreenStale(c *ui.Context, p *palette, err error, ok bool, at time.Time) {
	if err == nil || !ok {
		return
	}
	reason := []rune(err.Error())
	if len(reason) > 160 {
		reason = append(reason[:160:160], '…')
	}
	ui.Row(c.Key("stale")).Gap(6).AlignItems(ui.Start).Shrink(0).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning).Shrink(0)
		ui.Text(c, "Last refresh failed: "+string(reason)+" · showing data from "+orDefault(ago(at), "an earlier read")).
			FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
	})
}

// pgScreenEmpty is a whole screen with nothing to show.
func pgScreenEmpty(c *ui.Context, p *palette, title, detail string, action func()) {
	ui.Column(c).Grow(1).Center().Padding(24).Children(func() {
		ui.Column(c).MaxWidth(448).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, lucide.Database()).FontSize(36).TextColor(p.Text3.Alpha(0.5))
			ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text).MarginTop(8).TextAlign(ui.Center).Wrap()
			if detail != "" {
				ui.Text(c, detail).FontSize(14).TextColor(p.Text2).Wrap().TextAlign(ui.Center).Selectable()
			}
			if action != nil {
				ui.Row(c).MarginTop(12).Children(action)
			}
		})
	})
}

func pgScreenLoading(c *ui.Context, p *palette, label string) {
	ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
		feedback.Spin(c, feedback.SpinProps{}, nil)
		ui.Text(c, label).FontSize(14).TextColor(p.Text3)
	})
}

// pgCoverageEmpty is the text of an empty collection, from how much of it was
// read.
func pgCoverageEmpty(cov *integration.KindCoverage, noun string) string {
	if cov == nil {
		return "This kind is not installed."
	}
	capital := strings.ToUpper(noun[:1]) + noun[1:]
	switch cov.State {
	case integration.KindCoverageFull:
		return "No " + noun + " in this scope."
	case integration.KindCoveragePartial, integration.KindCoverageUncached:
		var causes []string
		if len(cov.DeniedNamespaces) > 0 {
			causes = append(causes, "no access in "+strings.Join(cov.DeniedNamespaces, ", "))
		}
		if len(cov.UncachedNamespaces) > 0 {
			causes = append(causes, "Radar does not cache "+noun+" in "+strings.Join(cov.UncachedNamespaces, ", "))
		}
		if len(causes) > 0 {
			return "No " + noun + " visible: " + strings.Join(causes, "; ") + "."
		}
		if cov.State == integration.KindCoverageUncached {
			return "Radar does not cache " + noun + " in this scope."
		}
		return "No " + noun + " visible. Some namespaces were not read."
	case integration.KindCoverageDenied:
		return "No access to " + noun + "."
	case integration.KindCoverageSyncing:
		return capital + " are still loading."
	case integration.KindCoverageError:
		return capital + " could not be read."
	}
	return "This kind is not installed."
}

// pgScreenWorstCoverage is the least complete coverage of the kinds, for a
// collection built from several.
func pgScreenWorstCoverage(w cnpgWorkspace, kinds ...string) *integration.KindCoverage {
	rank := map[string]int{integration.KindCoverageError: 1, integration.KindCoverageDenied: 2, integration.KindCoverageUncached: 3,
		integration.KindCoverageSyncing: 4, integration.KindCoveragePartial: 5, integration.KindCoverageFull: 6, "notInstalled": 7}
	var worst *integration.KindCoverage
	best := 99
	for _, k := range kinds {
		cov := covOf(w.Coverage, k)
		if cov == nil {
			continue
		}
		if r := cond(rank[cov.State] == 0, 9, rank[cov.State]); r < best {
			worst, best = cov, r
		}
	}
	return worst
}

type pgScreenChip struct {
	label string
	clear func()
}

// pgScreenChips are the filters in force, each with a way to drop it; the
// namespace filter comes last.
func (a *App) pgScreenChips(c *ui.Context, p *palette, chips []pgScreenChip) {
	if ns := a.selectedNamespaces(); len(ns) > 0 {
		chips = append(chips, pgScreenChip{"Namespace: " + strings.Join(ns, ", "), func() { a.setNamespaces(nil) }})
	}
	if len(chips) == 0 {
		return
	}
	ui.Row(c.Key("chips")).Gap(6).Wrap().Shrink(0).Children(func() {
		for _, ch := range chips {
			ui.Row(c.Key(ch.label)).Gap(4).Padding(2, 6, 2, 10).Radius(999).Background(p.Elevated).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, ch.label).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Shrink(1)
				b := ui.ButtonBase(c.Key("x")).Label("Remove " + ch.label).Padding(2).Radius(999).Shrink(0).Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() { ui.Icon(c, lucide.X()).FontSize(12).TextColor(p.Text2) })
				if b.Clicked() {
					ch.clear()
				}
			})
		}
	})
}

// pgScreenPill is a rounded filter with a count.
func pgScreenPill(c *ui.Context, p *palette, label, count, aria string, on, disabled bool) bool {
	b := ui.ButtonBase(c).Label(aria).Row().Gap(6).Padding(3, 10).Radius(999).AlignItems(ui.Center).Shrink(0).Disabled(disabled).
		Border(1, cond(on, p.Accent, p.Border))
	if !disabled {
		b.Cursor(ui.CursorPointer)
	}
	switch {
	case on:
		b.Background(p.AccentMuted)
	case b.Hovered() && !disabled:
		b.Background(p.Hover)
	}
	ink := cond(on, p.AccentText, p.Text2)
	if disabled {
		ink = ink.Alpha(0.6)
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(ink).SingleLine()
		ui.Text(c, count).Font(fontMono).FontSize(12).TextColor(ink).SingleLine()
	})
	return b.Clicked()
}

// pgScreenCol is as wide as width, or else takes its share of what is left.
type pgScreenCol struct {
	title string
	tip   string // what the column says, on hover
	share float32
	width float32
}

func (k pgScreenCol) size(e ui.Element) ui.Element {
	if k.width > 0 {
		return e.Width(k.width).Shrink(0)
	}
	return e.Grow(k.share).Basis(0).MinWidth(0)
}

type pgScreenRow struct {
	key, label string
	active     bool
	open       func()
	cells      []func()
}

// pgScreenTable is the web UI's SectionTable. Its rows are as high as their
// text, which ui.Table's are not, so it suits the tens of rows these screens
// have.
func pgScreenTable(c *ui.Context, p *palette, minWidth float32, cols []pgScreenCol, rows []pgScreenRow) {
	wideTable(c, p, minWidth, func() {
		ui.Row(c.Key("head")).Background(p.Base.Alpha(0.6)).Children(func() {
			for i, k := range cols {
				k.size(ui.Box(c.Key(i))).Padding(9, 12).Children(func() {
					t := ui.Text(c, strings.ToUpper(k.title)).FontSize(11).FontWeight(500).LetterSpacing(0.3).TextColor(p.Text3).Wrap()
					if k.tip != "" {
						t.Tooltip(k.tip)
					}
				})
			}
		})
		for _, r := range rows {
			ui.Column(c.Key(r.key)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
				var e ui.Element
				if r.open != nil {
					e = ui.ButtonBase(c.Key("row")).Label(r.label).Row().Justify(ui.Start).Cursor(ui.CursorPointer)
				} else {
					e = ui.Row(c.Key("row"))
				}
				switch {
				case r.active:
					e.Background(p.Selection)
				case r.open != nil && e.Hovered():
					e.Background(p.Hover.Alpha(0.5))
				}
				e.AlignItems(ui.Start).Children(func() {
					for i, k := range cols {
						k.size(ui.Column(c.Key(i))).Padding(10, 12).Gap(2).AlignItems(ui.Start).Children(r.cells[i])
					}
				})
				if r.open != nil && e.Clicked() {
					r.open()
				}
			})
		}
	}).Radius(12).Background(p.Surface).Shrink(0)
}

// pgScreenSection is a titled table, or what stands in for one without rows.
func pgScreenSection(c *ui.Context, p *palette, title, empty, footer string, minWidth float32, cols []pgScreenCol, rows []pgScreenRow) {
	ui.Column(c).Gap(8).Shrink(0).MinWidth(0).Children(func() {
		if title != "" {
			ui.Text(c.Key("title"), title).FontSize(14).FontWeight(600).TextColor(p.Text)
		}
		if len(rows) == 0 {
			ui.Box(c.Key("empty")).Padding(18, 16).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
				ui.Text(c, empty).FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0).Selectable()
			})
		} else {
			pgScreenTable(c.Key("table"), p, minWidth, cols, rows)
		}
		if footer != "" {
			ui.Text(c.Key("foot"), footer).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		}
	})
}

func pgScreenText(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(14).TextColor(color).Wrap().MinWidth(0)
}

func pgScreenSub(c *ui.Context, p *palette, text string) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
}

// pgScreenFact is the web UI's FactValue: the value in its tone, its age, and
// where it came from on hover.
func pgScreenFact(c *ui.Context, p *palette, f fact) {
	text, tip := f.Text, []string{}
	if !f.At.IsZero() {
		if !strings.HasSuffix(text, "ago") {
			text = strings.TrimPrefix(text+" · "+ago(f.At), " · ")
		}
		tip = append(tip, f.At.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT"))
	}
	for _, s := range []string{f.Source, f.Detail} {
		if s != "" {
			tip = append(tip, s)
		}
	}
	t := pgScreenText(c, text, cnpgInk(p, f))
	if len(tip) > 0 {
		t.Tooltip(strings.Join(tip, " · "))
	}
}

// pgScreenLink is a link in the accent color, on its own line.
func pgScreenLink(c *ui.Context, p *palette, label string) bool {
	l := ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label).
		Wrap().MinWidth(0)
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	return l.Clicked()
}

// pgScreenBody is a screen's scrolling content.
func pgScreenBody(c *ui.Context, body func()) {
	ui.Scroll(c.Key("body")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(0, 16, 24, 16).Gap(14).MinWidth(0).Children(body)
	})
}

// pgScreenManager names the GitOps object that manages o, or is empty.
func pgScreenManager(w cnpgWorkspace, o *unstructured.Unstructured) string {
	ref, ok := w.ManagedBy[o.GetKind()+"/"+o.GetNamespace()+"/"+o.GetName()]
	if !ok {
		return ""
	}
	what := ""
	switch {
	case ref.Kind == "Application" && ref.Group == "argoproj.io":
		what = "Argo CD application"
	case ref.Kind == "Kustomization" && ref.Group == "kustomize.toolkit.fluxcd.io":
		what = "Flux Kustomization"
	case ref.Kind == "HelmRelease" && ref.Group == "helm.toolkit.fluxcd.io":
		what = "Flux HelmRelease"
	default:
		return ""
	}
	if ref.Namespace != "" {
		return what + " " + ref.Namespace + "/" + ref.Name
	}
	return what + " " + ref.Name
}

// pgLowerCount is a count that incomplete data makes a floor; a floor of zero
// reads as unknown.
func pgLowerCount(n int, partial bool, unknown string) string {
	if !partial {
		return fmt.Sprint(n)
	}
	if n == 0 {
		return unknown
	}
	return fmt.Sprintf("≥%d", n)
}
