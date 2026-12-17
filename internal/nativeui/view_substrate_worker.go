package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// The Workers screen, the table it shares with a pool's page, and the card on
// a worker's own Pod (web/src/components/substrate/SubstrateWorkers.tsx,
// SubstrateWorkerPodContext.tsx).

func (a *App) subWorkersScreen(c *ui.Context, _ *theme.Tokens) {
	v, tier := a.subTablesState(), a.subTplTierNow()
	if v.seq != a.substrate.route.seq {
		v.seq = a.substrate.route.seq
		f := a.substrate.route.filter
		v.pod, v.pool = "", f["pool"]
		v.state = max(0, slices.IndexFunc(subWorkerSegments, func(s struct{ id, label string }) bool { return s.id == f["state"] }))
	}
	if tier != nil && subConnected(*tier) {
		subWorkerPoll(a, a.substrate.due, "workers-list", &v.workers, "/substrate/workers", nil)
	}
	subTplListPage(a, c, "Workers", "Cluster-wide", "workers", &v.workers, func(p *palette, l *subWorkerList) {
		ws := &a.substrate.ws.data
		subTplNotice(c.Key("coverage"), p, subTplCoverageText(l.Coverage.Pools, subTplPart{"workers", l.Coverage.Workers}, subTplPart{"actors", l.Coverage.Actors}))
		empty := subWorkerEmptyPools(l, ws.Pools)
		a.subWorkerBar(c.Key("bar"), v, l, empty)
		a.subWorkerTable(c.Key("table"), p, v.open, subWorkerShown(l, v.pool, v.pod, subWorkerSegments[v.state].id), l.Coverage, ws, true, func() {
			ui.Text(c, "No workers match.").FontSize(14).TextColor(p.Text3)
		})
		if len(empty) > 0 {
			ui.Row(c.Key("empty-pools")).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).Children(func() {
				small(c, "Pools with no registered workers", p.Text2)
				for _, r := range empty {
					if pgHALink(c.Key(r.Key()), p, r.Key()+" →") {
						a.subOpenPool(r.Namespace, r.Name)
					}
				}
			})
		}
	})
}

// subWorkerEmptyPools are Kubernetes' pools without a registered worker, which
// only a full read of the workers can tell.
func subWorkerEmptyPools(l *subWorkerList, pools []substrate.PoolRow) []substrate.PoolRef {
	if subCoverageInPart(l.Coverage.Workers) {
		return nil
	}
	var out []substrate.PoolRef
	for _, r := range pools {
		ref := substrate.PoolRef{Namespace: r.Namespace, Name: r.Name}
		if r.Kubernetes != nil && !slices.ContainsFunc(l.Workers, func(w subWorkerRow) bool { return w.poolKey() == ref.Key() }) {
			out = append(out, ref)
		}
	}
	return out
}

func subWorkerShown(l *subWorkerList, pool, pod, segment string) []subWorkerRow {
	pod = strings.ToLower(strings.TrimSpace(pod))
	var out []subWorkerRow
	for _, w := range l.Workers {
		if (pool == "" || w.poolKey() == pool) && strings.Contains(strings.ToLower(w.Pod), pod) && subWorkerIn(w, segment) {
			out = append(out, w)
		}
	}
	return out
}

func (a *App) subWorkerBar(c *ui.Context, v *subTables, l *subWorkerList, empty []substrate.PoolRef) {
	partial := subCoverageInPart(l.Coverage.Workers)
	labels, counts := make([]string, len(subWorkerSegments)), make([]string, len(subWorkerSegments))
	for i, s := range subWorkerSegments {
		labels[i] = s.label
		counts[i] = subWorkerCount(len(subWorkerShown(l, v.pool, v.pod, s.id)), partial || s.id == "attention" && subCoverageInPart(l.Coverage.Actors))
	}
	var pools []string
	for _, w := range l.Workers {
		pools = append(pools, w.poolKey())
	}
	for _, r := range empty {
		pools = append(pools, r.Key())
	}
	if v.pool != "" {
		pools = append(pools, v.pool)
	}
	slices.Sort(pools)
	opts := []field.SelectOption{{Value: "", Label: "Every pool"}}
	for _, k := range slices.Compact(pools) {
		opts = append(opts, field.SelectOption{Value: k, Label: strings.Replace(k, "/", " / ", 1)})
	}
	ui.Row(c).GapX(8).GapY(8).Wrap().AlignItems(ui.Center).Shrink(0).Children(func() {
		a.segments(c.Key("segments"), labels, counts, &v.state)
		ui.Box(c.Key("search")).Width(208).Children(func() {
			field.SearchBar(c, &v.pod, field.SearchBarProps{Placeholder: "Search workers…", Size: theme.Small})
		})
		subTplSelect(c.Key("pool"), "Pool", 224, &v.pool, opts)
	})
}

// ---- The table

type subWorkerCol struct {
	pgScreenCol
	cell func(c *ui.Context, w subWorkerRow)
}

func (a *App) subWorkerCols(p *palette) []subWorkerCol {
	col := func(title, tip string, share float32, cell func(c *ui.Context, w subWorkerRow)) subWorkerCol {
		return subWorkerCol{pgScreenCol{title: title, tip: tip, share: share}, cell}
	}
	wide := a.subTplWide()
	usage := func(dim string) func(c *ui.Context, w subWorkerRow) {
		return func(c *ui.Context, w subWorkerRow) {
			s := subWorkerUsage(w, dim)
			t := pgScreenText(c, orDefault(s, "unknown"), cond(s == "", p.Text3, p.Text))
			if dim == "actors" && w.Capacity != nil && w.Capacity.Actors == 0 {
				t.Tooltip(subWorkerNoCapacity)
			}
		}
	}
	cols := []subWorkerCol{
		col("Worker Pod", "", cond[float32](wide, 20, 25), func(c *ui.Context, w subWorkerRow) {
			vlScreenName(c.Key("name"), p, w.Pod).TruncateMiddle()
			if !wide && w.Node != "" {
				pgScreenSub(c.Key("node"), p, w.Node)
			}
			if pgHALink(c.Key("pod"), p, "Open Pod →") {
				a.openRef("Pod", "", w.Namespace, w.Pod)
			}
		}),
		col("State", "", cond[float32](wide, 20, 25), func(c *ui.Context, w subWorkerRow) {
			ui.Row(c.Key("chip")).GapX(6).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				subWorkerChip(w).draw(c.Key("badge"))
				if s := subWorkerHeld(w); s != "" {
					small(c.Key("held"), s, p.Text3)
				}
			})
			if s := joinParts(" · ", subWorkerLost(w), subWorkerPod(w.PodReady, w.PodTerminating)); s != "" {
				pgScreenSub(c.Key("pod"), p, s)
			}
		}),
		col("Actor slots", subTerms["slot"], cond[float32](wide, 10, 28), func(c *ui.Context, w subWorkerRow) {
			ui.Row(c.Key("slots")).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				usage("actors")(c.Key("used"), w)
				if w.full() {
					sandboxBadge{Label: "Full", Tip: subWorkerFullTip, Level: health.LevelUnknown}.draw(c.Key("full"))
				}
			})
			if !wide {
				pgScreenSub(c.Key("reserved"), p, orDefault(subWorkerUsage(w, "cpu"), "unknown")+" CPU · "+orDefault(subWorkerUsage(w, "memory"), "unknown")+" reserved").Tooltip(subWorkerReserved)
			}
		}),
	}
	if wide {
		cols = append(cols, col("CPU reserved", subWorkerReserved, 10, usage("cpu")), col("Memory reserved", subWorkerReserved, 12, usage("memory")),
			col("Node", "", 17, func(c *ui.Context, w subWorkerRow) {
				if w.Node == "" {
					pgScreenText(c, "unknown", p.Text3)
					return
				}
				vlScreenName(c, p, w.Node).FontSize(12).TruncateMiddle()
			}))
	}
	return cols
}

func subWorkerChip(w subWorkerRow) subReading {
	return subWorkerReading(w.State, w.WorkerState, w.AttentionSeverity)
}

// subWorkerTable is the workers, under a header per pool when grouped. A row
// opens to the actors on it. Its nested rows are what pgScreenTable has no
// place for.
func (a *App) subWorkerTable(c *ui.Context, p *palette, open map[string]bool, rows []subWorkerRow, cov subWorkerCoverage, ws *substrateWorkspace, grouped bool, empty func()) {
	if len(rows) == 0 {
		ui.Column(c).Padding(18, 16).Gap(4).Radius(12).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Start).Shrink(0).Children(func() {
			if subCoverageInPart(cov.Workers) {
				ui.Text(c, "No workers: "+subCoverageReason(cov.Workers, "workers")+".").FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0).Selectable()
				return
			}
			empty()
		})
		return
	}
	cols := a.subWorkerCols(p)
	heads := make([]pgScreenCol, 0, len(cols)+1)
	for _, k := range cols {
		heads = append(heads, k.pgScreenCol)
	}
	last := pgScreenCol{title: "Assignments", width: 176}
	heads = append(heads, last)
	groups := []subWorkerGroup{{"", subWorkerSort(rows)}}
	if grouped {
		groups = subWorkerGroups(rows)
	}
	partial := subCoverageInPart(cov.Actors)
	wideTable(c, p, cond[float32](a.subTplWide(), 900, 700), func() {
		ui.Row(c.Key("head")).Background(p.Base.Alpha(0.6)).Children(func() {
			for i, k := range heads {
				k.size(ui.Box(c.Key(i))).Padding(9, 12).Children(func() {
					t := ui.Text(c, strings.ToUpper(k.title)).FontSize(11).FontWeight(500).LetterSpacing(0.3).TextColor(p.Text3).Wrap()
					if k.tip != "" {
						t.Tooltip(k.tip)
					}
				})
			}
		})
		for _, g := range groups {
			if grouped {
				a.subWorkerGroupHead(c.Key("pool/"+g.key), p, g, ws)
			}
			for _, w := range g.workers {
				key := w.Namespace + "/" + w.Name
				ui.Column(c.Key(key)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
					e := ui.ButtonBase(c.Key("row")).Label(cond(open[key], "Hide", "Show") + " assigned actors for " + w.Pod).Row().Justify(ui.Start).Cursor(ui.CursorPointer)
					switch {
					case e.Hovered():
						e.Background(p.Hover.Alpha(0.5))
					case w.full():
						e.Background(p.Elevated.Alpha(0.4))
					}
					e.AlignItems(ui.Start).Children(func() {
						for i, k := range cols {
							k.size(ui.Column(c.Key(i))).Padding(10, 12).Gap(2).AlignItems(ui.Start).Children(func() { k.cell(c, w) })
						}
						last.size(ui.Row(c.Key("assigned"))).Padding(10, 12).Gap(4).AlignItems(ui.Start).Children(func() {
							ui.Icon(c, cond(open[key], lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.AccentText).Shrink(0)
							ui.Text(c, cond(open[key], "Hide assigned actors", subWorkerActorsLabel(w, partial))).FontSize(12).TextColor(p.AccentText).Wrap().Grow(1).Basis(0).MinWidth(0)
						})
					})
					if e.Clicked() {
						open[key] = !open[key]
					}
					if open[key] {
						ui.Column(c.Key("actors")).Padding(10, 16, 10, 44).Gap(6).Background(p.Base.Alpha(0.4)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).MinWidth(0).AlignItems(ui.Start).
							Children(func() { a.subWorkerActors(c, p, w, partial) })
					}
				})
			}
		}
	}).Radius(12).Background(p.Surface).Shrink(0)
}

func (a *App) subWorkerGroupHead(c *ui.Context, p *palette, g subWorkerGroup, ws *substrateWorkspace) {
	namespace, name, _ := strings.Cut(g.key, "/")
	var row *substrate.PoolRow
	if i := slices.IndexFunc(ws.Pools, func(r substrate.PoolRow) bool { return r.Namespace == namespace && r.Name == name }); i >= 0 {
		row = &ws.Pools[i]
	}
	ui.Row(c).GapX(8).GapY(4).Wrap().Padding(8, 12).AlignItems(ui.Center).Background(p.Base.Alpha(0.6)).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).MinWidth(0).Children(func() {
		if row != nil && row.Kubernetes != nil {
			if vlScreenLink(c.Key("pool"), p, name+" →", 14).Font(fontMono).FontWeight(500).Clicked() {
				a.subOpenPool(namespace, name)
			}
		} else {
			ui.Text(c.Key("pool"), name).Font(fontMono).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine()
		}
		smallLines(c.Key("workers"), joinParts(" · ", namespace, subWorkerPoolText(row, g.workers), subWorkerPoolSlots(row)), p.Text3)
		if row != nil {
			subPoolReading(row, subTplPoolFinding(ws, namespace, name)).draw(c.Key("reading"))
		}
	})
}

func (a *App) subWorkerActors(c *ui.Context, p *palette, w subWorkerRow, partial bool) {
	if text := subWorkerNoActors(w, partial); text != "" {
		smallLines(c.Key("none"), text, p.Text3)
		return
	}
	now := time.Now()
	ui.Row(c.Key("list")).GapX(16).GapY(4).Wrap().FillWidth().MinWidth(0).Children(func() {
		for _, x := range w.Actors {
			label, agent := subCompactActor(x.Name, x.Kagent)
			ui.Row(c.Key(subRefText(x.ref()))).Width(352).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
				subActorReading(x.State, x.WorkerImpact, x.UpdateTime, now).draw(c.Key("state")).Shrink(0)
				if vlScreenLink(c.Key("name"), p, label, 12).Font(fontMono).TruncateMiddle().Tooltip(x.Name).Clicked() {
					a.subOpenSubject(substrate.Subject{Kind: substrate.SubjectActor, Atespace: x.Atespace, Name: x.Name})
				}
				small(c.Key("where"), joinParts(" · ", x.Atespace, agent), p.Text3).Shrink(1).MinWidth(0)
			})
		}
	})
	if pgHALink(c.Key("all"), p, "In the Actors list →") {
		a.subShowActors(map[string]string{"worker": w.Name, "pool": w.poolKey()})
	}
}

// ---- A worker's own Pod

// subWorkerPodCard is what Substrate says of the worker that runs in the Pod.
func (a *App) subWorkerPodCard(c *ui.Context, p *palette, d *detailState) {
	pool := a.subWorkerPodPool(d)
	if pool == "" || d.namespace == "" {
		return
	}
	o := a.subWorkerPodRead(d)
	w := o.worker(d.namespace, pool, d.name)
	var actors *substrateapi.Coverage
	if data, ok := o.read.shown(); ok {
		actors = data.Coverage.Actors
	}
	podState := "· " + subWorkerPodState(d.read.Resource)
	key := d.namespace + "/" + pool
	rows := []pgHARow{
		subTplRow("State", func(c *ui.Context) {
			ui.Row(c).GapX(6).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				if w == nil {
					ui.Text(c.Key("absent"), o.absent()).FontSize(13).LineHeight(1.45).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
				} else {
					subWorkerChip(*w).draw(c.Key("badge"))
					if s := subWorkerHeld(*w); s != "" {
						small(c.Key("held"), s, p.Text3)
					}
				}
				small(c.Key("pod"), podState, p.Text2)
			})
		}),
		subTplRow("Pool", func(c *ui.Context) {
			ui.Row(c).GapX(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				if vlScreenLink(c.Key("pool"), p, pool+" →", 13).Font(fontMono).Clicked() {
					a.subOpenPool(d.namespace, pool)
				}
				if w != nil {
					small(c.Key("slots"), "· "+subWorkerSlotsText(*w), p.Text3)
				}
			})
		}),
	}
	if w != nil {
		rows = append(rows, subTplRow("Assignments", func(c *ui.Context) {
			if vlScreenLink(c, p, subWorkerPodActors(*w, subCoverageInPart(actors))+" →", 13).Clicked() {
				a.subShowActors(map[string]string{"pool": key, "worker": w.Name})
			}
		}))
	}
	a.pgHABlocks(c, p, d.full, []pgHABlock{{Title: "Substrate worker", Rows: rows, Draw: func(c *ui.Context) {
		pgHASmall(c, "Pod logs, metrics and restarts cover the shared worker process.", p.Text3)
	}}})
}

func subWorkerPodActors(w subWorkerRow, partial bool) string {
	if w.Actors == nil || partial && len(w.Actors) == 0 {
		return "View assigned actors"
	}
	return fmt.Sprintf("Show %s%d assigned %s", cond(partial, "≥", ""), len(w.Actors), cond(len(w.Actors) == 1, "actor", "actors"))
}

// subWorkerPodScope says whose logs or metrics a worker Pod's are.
func (a *App) subWorkerPodScope(c *ui.Context, p *palette, d *detailState, what string) ui.Element {
	box := ui.Box(c).MinWidth(0).Shrink(0)
	pool := a.subWorkerPodPool(d)
	if pool == "" || d.namespace == "" {
		return ui.Box(c).Hidden(true)
	}
	l := pgLine(pgDim("These "+what+" cover the shared worker Pod across all actors it hosts. "), pgDo("View assigned actors →", func() {
		a.subShowActors(map[string]string{"pool": d.namespace + "/" + pool, "worker": d.name})
	}))
	l.Small = true
	return box.Children(func() { a.pgHADrawLine(c, p, l) })
}
