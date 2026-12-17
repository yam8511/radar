package nativeui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/health"
)

// meterReading is one resource of a pool or of the cluster. A negative value
// is unknown; amounts are in millicores or MiB.
type meterReading struct {
	requested, inUse, total float64
	reqFloor, useFloor      bool
	scoped                  bool // the requests cover only some namespaces
}

func (m meterReading) share(v float64) float64 {
	if m.total <= 0 || v < 0 {
		return -1
	}
	return v / m.total * 100
}

// poolRow is one line of the Capacity table.
type poolRow struct {
	name, chip, facts, sub, tip string
	behind                      string // the older version, when it lags the newest pool
	counts                      health.NodeFleetCounts
	pressure                    int
	nodes                       []server.DashboardPoolNode
	cpu, mem                    meterReading
	open                        func()
}

const homeTileLimit = 8

// requestsByPool joins Capacity's requests to the dashboard's pools. The two
// answers are read apart, so a pool joins only while both see the same nodes.
func requestsByPool(pool *server.DashboardNodePool, groups []capacityapi.CapacityGroupSummary) (cpu, mem float64, floor, ok bool) {
	for _, g := range groups {
		r, al := g.ScheduledRequests, g.Allocatable
		if g.ID != pool.ID || r == nil || al == nil || r.Certainty == capacityapi.CertaintyUnknown || r.Certainty == capacityapi.CertaintyUpperBound {
			continue
		}
		cpuTotal, memTotal := vectorCPU(al.Resources), vectorMiB(al.Resources)
		if g.NodeCount != pool.Counts.Total || math.Round(cpuTotal) != float64(pool.CPUAllocatableMillis) ||
			math.Abs(memTotal-float64(pool.MemoryAllocatableMiB)) > float64(max(g.NodeCount, 1)) {
			return 0, 0, false, false
		}
		return vectorCPU(r.Resources), vectorMiB(r.Resources), r.Certainty == capacityapi.CertaintyLowerBound, true
	}
	return 0, 0, false, false
}

func vectorCPU(v capacityapi.ResourceVector) float64 {
	n, _ := quantityValue(v["cpu"])
	return n * 1000
}

func vectorMiB(v capacityapi.ResourceVector) float64 {
	n, _ := quantityValue(v["memory"])
	return n / (1 << 20)
}

func (a *App) poolRows(d *Dashboard, limit int, newest string) (rows []poolRow, note string) {
	np := d.NodePools
	if np == nil {
		return nil, ""
	}
	show := np.Pools
	if np.PoolCount > limit {
		show = np.Pools[:min(limit-1, len(np.Pools))]
	}
	groups := a.capacityGroups()
	for i := range show {
		pool := &show[i]
		r := poolRow{name: pool.Name, counts: pool.Counts, pressure: pool.Pressure, nodes: pool.Nodes,
			cpu: meterReading{requested: -1, inUse: -1, total: float64(pool.CPUAllocatableMillis)},
			mem: meterReading{requested: -1, inUse: -1, total: float64(pool.MemoryAllocatableMiB)}}
		lead := ""
		switch pool.Source {
		case "role":
			r.chip, lead = "role", "These nodes carry no pool label, so they are grouped by their role."
		case "machineType":
			r.chip, lead = "machine type", "These nodes carry no pool label or role, so they are grouped by machine type."
		case "none":
			lead = "These nodes carry no pool label, role or machine type."
		}
		types := strings.Join(pool.InstanceTypes[:min(2, len(pool.InstanceTypes))], ", ")
		if more := pool.InstanceTypeCount - 2; more > 0 {
			types += fmt.Sprintf(" +%d", more)
		}
		if pool.Source == "machineType" {
			types = ""
		}
		for _, v := range pool.Versions {
			if newest != "" && v != newest {
				r.behind = "v" + strings.TrimPrefix(pool.Versions[0], "v")
			}
		}
		versions := ""
		if len(pool.Versions) > 0 {
			versions = "v" + strings.Join(pool.Versions, ", v")
		}
		r.facts = joinParts(" · ", types, cond(r.behind == "", versions, ""), cond(pool.Karpenter, "Karpenter", ""))
		r.tip = joinParts("\n", lead, nodeStates(pool.Counts, pool.Pressure), strings.Join(pool.InstanceTypes, ", "), cond(versions != "", "Kubernetes "+versions, ""))
		floor := pool.UsageUnreportedNodes+pool.UsageMissingNodes > 0
		if pool.CPUUsageMillis != nil {
			r.cpu.inUse, r.cpu.useFloor = float64(*pool.CPUUsageMillis), floor
		}
		if pool.MemoryUsageMiB != nil {
			r.mem.inUse, r.mem.useFloor = float64(*pool.MemoryUsageMiB), floor
		}
		if cpu, mem, floor, ok := requestsByPool(pool, groups); ok {
			r.cpu.requested, r.mem.requested = cpu, mem
			r.cpu.reqFloor, r.mem.reqFloor = floor, floor
		}
		r.open = func() { a.setKind(cond(a.homeCapacityOn(), pageCapacity, "nodes")) }
		rows = append(rows, r)
	}
	if len(rows) > 0 && !a.poolsJoined(np) {
		note = a.unjoinedNote()
	}
	return rows, note
}

// capacityGroups are Capacity's groups, none once its last read failed.
func (a *App) capacityGroups() []capacityapi.CapacityGroupSummary {
	if q := &a.home.capacity; q.ok && q.err == nil {
		return q.data.Groups
	}
	return nil
}

// poolsJoined: Capacity's requests belong to some listed pool. The last row
// reads Capacity only then, so that it sums the rows above it.
func (a *App) poolsJoined(np *server.DashboardNodePools) bool {
	groups := a.capacityGroups()
	return np != nil && slices.ContainsFunc(np.Pools, func(pool server.DashboardNodePool) bool {
		_, _, _, ok := requestsByPool(&pool, groups)
		return ok
	})
}

func (a *App) unjoinedNote() string {
	q := &a.home.capacity
	switch {
	case a.home.caps.data.Karpenter.State == capacityapi.IntegrationSyncing,
		a.homeCapacityOn() && q.err == nil && (!q.ok || q.data.State == capacityapi.IntegrationSyncing):
		return "Per-pool requests appear once Capacity finishes loading"
	case q.err != nil:
		return "Per-pool requests are unknown: Capacity’s last refresh failed"
	case q.data.State == capacityapi.IntegrationAvailable && len(q.data.Groups) > 0:
		return "Per-pool requests appear once Capacity catches up with recent node changes"
	}
	return "Per-pool requests come from Capacity, which isn’t available here"
}

func nodeStates(n health.NodeFleetCounts, pressure int) string {
	return joinParts(" · ", tally(n.Ready, "ready"), tally(n.NotReady, "not ready"), tally(n.Cordoned, "cordoned"), tally(n.Removing, "being removed"), tally(pressure, "under pressure"))
}

// clusterRow is the table's last line: every node, with the requests of the
// Pods that could be read.
func (a *App) clusterRow(d *Dashboard) poolRow {
	n := d.ResourceCounts.Nodes
	r := poolRow{name: "All nodes", counts: n, tip: nodeStates(n, 0), open: func() { a.setKind("nodes") },
		cpu: meterReading{requested: -1, inUse: -1}, mem: meterReading{requested: -1, inUse: -1}}
	if np := d.NodePools; np != nil && np.PoolCount > 1 {
		r.name = fmt.Sprintf("All %d pools", np.PoolCount)
	}
	r.name += " →"
	if np := d.NodePools; np != nil && len(np.Pools) == np.PoolCount {
		for _, pool := range np.Pools {
			r.cpu.total += float64(pool.CPUAllocatableMillis)
			r.mem.total += float64(pool.MemoryAllocatableMiB)
			r.pressure += pool.Pressure
		}
	}
	m := d.Metrics
	read := func(s *server.MetricSummary, out *meterReading) {
		if m == nil || s == nil {
			return
		}
		out.total = float64(s.CapacityMillis)
		if m.UsageAvailable {
			out.inUse, out.useFloor = float64(s.UsageMillis), m.UsageUnreportedNodes+m.UsageMissingNodes > 0
		}
		if !m.RequestsUnavailable && !m.RequestsLoading && !m.RequestsFailed {
			out.requested, out.scoped = float64(s.RequestsMillis), m.RequestsNamespaces != nil
		}
	}
	if m != nil {
		read(m.CPU, &r.cpu)
		read(m.Memory, &r.mem)
	}
	ov := &a.home.capacity
	fromCapacity := false
	if s := ov.data.Summary.ClusterScheduling; s != nil && s.ScheduledRequests != nil && a.poolsJoined(d.NodePools) {
		if q := s.ScheduledRequests; q.Certainty == capacityapi.CertaintyExact || q.Certainty == capacityapi.CertaintyLowerBound {
			floor := q.Certainty == capacityapi.CertaintyLowerBound
			r.cpu.requested, r.mem.requested = vectorCPU(q.Resources), vectorMiB(q.Resources)
			r.cpu.reqFloor, r.mem.reqFloor, r.cpu.scoped, r.mem.scoped = floor, floor, false, false
			fromCapacity = true
			switch {
			case floor:
				r.sub = "requests from the pods you can read"
			case len(a.selectedNamespaces()) > 0:
				r.sub = "requests in all namespaces"
			}
		}
	}
	if r.sub == "" && !fromCapacity && m != nil {
		switch {
		case m.RequestsFailed:
			r.sub = "requests unknown: couldn’t load pods"
		case m.RequestsLoading:
			r.sub = "requests: reading pods…"
		case m.RequestsUnavailable:
			r.sub = "requests unknown: pods can’t be listed here"
		case m.RequestsNamespaces != nil:
			switch s := m.RequestsNamespaces; {
			case s.Count == 0:
				r.sub = "no pods read in this scope"
			case s.Count == 1 && len(s.Names) == 1:
				r.sub = "requests in " + s.Names[0]
			default:
				r.sub = fmt.Sprintf("requests in %d namespaces", s.Count)
			}
		}
	}
	if pods := d.ResourceCounts.Pods; r.sub == "" && d.NodePools != nil && d.NodePools.PodsAllocatable > 0 && pods.Running > 0 && len(a.selectedNamespaces()) == 0 && !d.ResourceCounts.PodsPartial {
		r.sub = groupedInt(pods.Running) + " running pods · " + groupedInt(int(d.NodePools.PodsAllocatable)) + " pod slots"
	}
	return r
}

// restRow sums the pools the table leaves out.
func restRow(all poolRow, shown []poolRow, hidden int, open func()) poolRow {
	out := poolRow{name: plural(hidden, "more pool", "more pools") + " →", open: open, counts: all.counts}
	for _, r := range shown {
		out.counts.Total -= r.counts.Total
		out.counts.Ready -= r.counts.Ready
		out.counts.NotReady -= r.counts.NotReady
	}
	left := func(m meterReading, of func(poolRow) meterReading) meterReading {
		res := meterReading{requested: m.requested, inUse: m.inUse, total: m.total, reqFloor: m.reqFloor, useFloor: m.useFloor}
		if m.scoped {
			res.requested = -1
		}
		for _, r := range shown {
			x := of(r)
			res.total -= x.total
			if res.requested >= 0 && x.requested >= 0 && !x.reqFloor && !m.reqFloor {
				res.requested -= x.requested
			} else {
				res.requested = -1
			}
			if res.inUse >= 0 && x.inUse >= 0 && !x.useFloor && !m.useFloor {
				res.inUse -= x.inUse
			} else {
				res.inUse = -1
			}
		}
		res.total = max(res.total, 0)
		// Reads a moment apart can leave less than nothing: that is unknown.
		res.requested, res.inUse = cond(res.requested < 0, -1, res.requested), cond(res.inUse < 0, -1, res.inUse)
		return res
	}
	out.cpu = left(all.cpu, func(r poolRow) meterReading { return r.cpu })
	out.mem = left(all.mem, func(r poolRow) meterReading { return r.mem })
	return out
}

type homeNote struct{ text, detail string }

func (a *App) usageNotes(d *Dashboard) []homeNote {
	m := d.Metrics
	if m == nil || d.ResourceCounts.Nodes.Total == 0 {
		return nil
	}
	if !m.UsageAvailable {
		hint := "Install it with: kubectl apply -f https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml"
		switch strings.ToLower(d.Cluster.Platform) {
		case "minikube":
			hint = "Turn it on with: minikube addons enable metrics-server"
		case "gke", "aks":
			hint = "metrics-server usually comes installed here; check whether it was turned off or removed."
		}
		return []homeNote{{"No in-use data from metrics-server", hint}}
	}
	if n := m.UsageMissingNodes; n > 0 {
		return []homeNote{{plural(n, "ready node has", "ready nodes have") + " no metrics-server sample", "What is in use is at least what is shown."}}
	}
	return nil
}

func acceleratorNote(v capacityapi.ResourceVector, floor bool) homeNote {
	var keys, names []string
	gpus := true
	for k, q := range v {
		if n, ok := quantityValue(q); !ok || n <= 0 {
			continue
		}
		name := ""
		switch {
		case strings.HasPrefix(k, "nvidia.com/mig-"):
			name = "MIG"
		case strings.HasSuffix(k, "gpu.shared"):
			name = "Shared"
		case k == "nvidia.com/gpu":
			name = "NVIDIA"
		case k == "amd.com/gpu":
			name = "AMD"
		case strings.HasPrefix(k, "gpu.intel.com/"):
			name = "Intel"
		case k == "google.com/tpu":
			name, gpus = "TPU", false
		default:
			continue
		}
		keys, names = append(keys, k), append(names, name)
	}
	if len(keys) == 0 {
		return homeNote{}
	}
	slices.Sort(keys)
	names = uniqueStrings(names)
	if len(names) == 1 {
		return homeNote{names[0] + cond(gpus, " GPUs", " accelerators"), strings.Join(keys, ", ")}
	}
	return homeNote{cond(floor, "≥ ", "") + fmt.Sprint(len(names)) + cond(gpus, " GPU types", " accelerator types"), strings.Join(keys, ", ")}
}

func (a *App) capacityPanel(c *ui.Context, d *Dashboard, width, panel float32) {
	p := a.pal()
	n := d.ResourceCounts.Nodes
	reading := !d.NodesFailed && n.Total == 0 && (slices.Contains(d.PartialData, "Node") || d.DeferredLoading)
	ui.Row(c).Gap(12).AlignItems(ui.Baseline).MinWidth(0).Children(func() {
		title := homeLink(c, cond(a.homeCapacityOn(), "Capacity", "Nodes"), 14, p.Text)
		if title.Clicked() {
			a.setKind(cond(a.homeCapacityOn(), pageCapacity, "nodes"))
		}
		sub := "nodes"
		switch {
		case d.NodesFailed:
			sub = "Radar couldn’t load nodes"
		case reading:
			sub = "Reading nodes…"
		case n.Total > 0 && n.Ready == n.Total:
			sub = "nodes, all ready"
		case n.Total > 0:
			sub = fmt.Sprintf("nodes, %d ready", n.Ready)
		}
		if !d.NodesFailed && !reading {
			ui.Text(c, groupedInt(n.Total)).FontSize(24).FontWeight(600).TextColor(p.Text)
		}
		ui.Text(c, sub).FontSize(13).TextColor(p.Text2).SingleLine().MinWidth(0)
		ui.Box(c).Grow(1)
		down := n.NotReady + n.RemovingUnhealthy
		switch {
		case d.NodePools != nil && d.NodePools.Unhealthy > 0:
			l := homeLink(c, fmt.Sprintf("%d not healthy", d.NodePools.Unhealthy), 12, homeToneText(p, a.shell.dark, cond(down > 0, toneCrit, toneWarn)))
			if l.Clicked() {
				a.setKind("nodes")
			}
		case d.NodeVersionSkew != nil:
			l := homeLink(c, fmt.Sprintf("Node versions differ (%s–%s) →", d.NodeVersionSkew.MinVersion, d.NodeVersionSkew.MaxVersion), 12, homeToneText(p, a.shell.dark, toneWarn))
			if l.Clicked() {
				a.setKind(pageUpgrade)
			}
		}
	})
	if d.NodesFailed {
		cardNote(c, "Radar couldn’t load nodes, so pools aren’t shown.", p.Text3)
		return
	}
	if n.Total == 0 {
		cardNote(c, cond(reading, "Reading nodes…", "No nodes."), p.Text3)
		return
	}
	newest := ""
	if d.NodePools != nil {
		best := -1
		for _, pool := range d.NodePools.Pools {
			for _, v := range pool.Versions {
				if major, minor, ok := minorOf(v); ok && major*1000+minor > best {
					newest, best = v, major*1000+minor
				}
			}
		}
	}
	rows, joinNote := a.poolRows(d, cond(width < 1000, 2, 3), newest)
	all := a.clusterRow(d)
	facts := d.NodePools != nil && d.NodePools.PoolCount <= 3
	if d.NodePools != nil {
		if hidden := d.NodePools.PoolCount - len(rows); hidden > 0 {
			rows = append(rows, restRow(all, rows, hidden, func() { a.setKind(cond(a.homeCapacityOn(), pageCapacity, "nodes")) }))
		}
	}
	beside := panel >= 700
	grid := func(key string) ui.Element {
		return ui.Grid(c.Key(key)).ColumnTracks(ui.Fr(1), ui.Fixed(cond[float32](beside, 132, 108)), ui.Fr(1.2), ui.Fr(1.2)).GapX(16).AlignItems(ui.Center)
	}
	grid("head").Children(func() {
		for _, t := range []string{"Pool", "Nodes", "CPU requested", "Memory requested"} {
			ui.Text(c, t).FontSize(11).TextColor(p.Text3).SingleLine()
		}
	})
	row := func(i int, r poolRow, last bool) {
		ui.Box(c.Key(fmt.Sprintf("rule%d", i))).Height(1).Background(p.Border.Alpha(cond[float32](last, 1, 0.5)))
		grid(fmt.Sprintf("row%d", i)).MinHeight(34).Children(func() {
			name := ui.ButtonBase(c.Key("name")).Label(r.name).Column().AlignItems(ui.Start).MinWidth(0).Cursor(ui.CursorPointer)
			if r.tip != "" {
				name.Tooltip(r.tip)
			}
			name.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, r.name).FontSize(13).FontWeight(500).TextColor(cond(name.Hovered(), p.AccentText, p.Text)).SingleLine().MinWidth(0)
					if r.chip != "" {
						ui.Text(c, r.chip).FontSize(10).TextColor(p.Text3).Padding(0, 5).Radius(4).Background(p.Elevated).Shrink(0)
					}
				})
				warn := homeToneText(p, a.shell.dark, toneWarn)
				if text := cond(facts, r.facts, ""); text != "" || r.behind != "" || r.sub != "" {
					ui.Row(c).Gap(4).MinWidth(0).Children(func() {
						if t := orDefault(r.sub, text); t != "" {
							ui.Text(c, t).FontSize(11).TextColor(p.Text3).SingleLine().MinWidth(0)
						}
						if r.behind != "" {
							ui.Text(c, r.behind).FontSize(11).TextColor(warn).Shrink(0)
						}
					})
				}
			})
			if name.Clicked() {
				r.open()
			}
			a.nodeTiles(c, p, r)
			a.meter(c, p, r.cpu, "cpu", beside)
			a.meter(c, p, r.mem, "memory", beside)
		})
	}
	for i, r := range rows {
		row(i, r, false)
	}
	if len(rows) != 1 || all.sub != "" {
		row(len(rows), all, true)
	}
	notes := a.usageNotes(d)
	if joinNote != "" && len(rows) > 0 {
		notes = append(notes, homeNote{joinNote, ""})
	}
	a.capacityFooter(c, p, rows, notes)
}

func (a *App) capacityFooter(c *ui.Context, p *palette, rows []poolRow, notes []homeNote) {
	ov := &a.home.capacity
	ui.Row(c).GapX(14).GapY(4).Wrap().AlignItems(ui.Center).PaddingTop(4).Children(func() {
		chip := func(n homeNote) {
			t := ui.Text(c, n.text).FontSize(11).TextColor(p.Text3).Padding(1, 6).Radius(4).Background(p.Elevated)
			if n.detail != "" {
				t.Tooltip(n.detail)
			}
		}
		if s := ov.data.Summary.ClusterScheduling; s != nil && s.Allocatable != nil {
			if n := acceleratorNote(s.Allocatable.Resources, s.Allocatable.Certainty == capacityapi.CertaintyLowerBound); n.text != "" {
				chip(n)
			}
		}
		switch len(notes) {
		case 0:
		case 1:
			chip(notes[0])
		default:
			var lines []string
			for _, n := range notes {
				lines = append(lines, strings.TrimSpace(n.text+". "+n.detail))
			}
			chip(homeNote{fmt.Sprintf("%d gaps in this data", len(notes)), strings.Join(lines, "\n")})
		}
		if text := capacityWaiting(&ov.data); ov.ok && text != "" {
			l := homeLink(c, text+" →", 12, homeToneText(p, a.shell.dark, toneWarn))
			if l.Clicked() {
				a.setKind(pageCapacity)
			}
		}
		ui.Box(c).Grow(1)
		legend := func(label string, mark func()) {
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				mark()
				ui.Text(c, label).FontSize(11).TextColor(p.Text3)
			})
		}
		legend("requested", func() { ui.Box(c).Size(14, 6).Radius(3).Background(toneFill(p, toneInfo).Alpha(0.7)) })
		legend("in use", func() { ui.Box(c).Size(2, 12).Background(p.Text) })
		seen := map[string]bool{}
		for _, r := range rows {
			if r.counts.Total > homeTileLimit {
				continue
			}
			for _, n := range r.nodes {
				state := tileState(n)
				if state == "Ready" || seen[state] {
					continue
				}
				seen[state] = true
				legend(state, func() { a.nodeTile(c, p, state, 8, 10) })
			}
		}
	})
}

// capacityWaiting is the one thing Capacity says needs doing first.
func capacityWaiting(ov *capacityapi.OverviewResponse) string {
	if n := ov.Summary.PendingPodCount; n != nil && *n > 0 {
		floor := ov.Coverage[capacityapi.CoveragePods].Status == capacityapi.CoveragePartial
		return floorIf(floor) + plural(*n, "pod", "pods") + " waiting for room on a node"
	}
	for _, act := range ov.Summary.Actions {
		if act.HighestSeverity == "critical" || act.HighestSeverity == "warning" {
			return humanizeCode(act.Code)
		}
	}
	return ""
}

func tileState(n server.DashboardPoolNode) string {
	switch n.Bucket {
	case health.NodeBucketNotReady:
		return "Not ready"
	case health.NodeBucketRemoving:
		return "Being removed"
	case health.NodeBucketCordoned:
		return "Cordoned"
	}
	return cond(n.Pressure, "Under pressure", "Ready")
}

func (a *App) nodeTile(c *ui.Context, p *palette, state string, w, h float32) ui.Element {
	b := ui.Box(c).Size(w, h).Radius(3).Shrink(0)
	switch state {
	case "Ready":
		return b.Background(toneFill(p, toneOK).Alpha(0.25)).Border(1, toneFill(p, toneOK).Alpha(0.6))
	case "Under pressure":
		return b.Background(toneFill(p, toneWarn).Alpha(0.4)).Border(1, toneFill(p, toneWarn))
	case "Being removed":
		return b.Background(toneFill(p, toneWarn).Alpha(0.15)).Border(1, toneFill(p, toneWarn)).BorderStyle(ui.BorderDashed)
	case "Cordoned":
		return b.Border(1, p.Text3).BorderStyle(ui.BorderDashed)
	}
	return b.Background(toneFill(p, toneCrit).Alpha(0.4)).Border(1, toneFill(p, toneCrit))
}

// nodeTiles draws a small pool's nodes one by one, and a larger one's as how
// many are healthy.
func (a *App) nodeTiles(c *ui.Context, p *palette, r poolRow) {
	if len(r.nodes) > 0 && len(r.nodes) == r.counts.Total && len(r.nodes) <= homeTileLimit {
		ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
			for _, n := range r.nodes {
				tip := n.Name + " · " + tileState(n)
				if n.CPUPercent != nil {
					tip += fmt.Sprintf(" · CPU %.0f%% in use", *n.CPUPercent)
				}
				if n.MemoryPercent != nil {
					tip += fmt.Sprintf(" · memory %.0f%% in use", *n.MemoryPercent)
				}
				a.nodeTile(c.Key(n.Name), p, tileState(n), 14, 18).Tooltip(tip)
			}
		})
		return
	}
	healthy := max(r.counts.Ready-r.pressure, 0)
	ui.Row(c).AlignItems(ui.Baseline).Children(func() {
		color := homeToneText(p, a.shell.dark, toneWarn)
		if healthy == r.counts.Total {
			color = p.Text
		} else if r.counts.NotReady > 0 {
			color = homeToneText(p, a.shell.dark, toneCrit)
		}
		ui.Text(c, groupedInt(healthy)).FontSize(13).FontWeight(600).TextColor(color)
		ui.Text(c, "/"+groupedInt(r.counts.Total)).FontSize(12).TextColor(p.Text3)
	})
}

// capacityAmount is millicores as cores, or MiB as GiB or TiB. A floor rounds
// down, so "≥" never claims more than was read.
func capacityAmount(v float64, kind string, tib, floor bool) string {
	v /= cond(kind == "cpu", 1000.0, 1024.0)
	if tib {
		v /= 1024
	}
	round := math.Round
	if floor {
		round = math.Floor
	}
	if v < 10 {
		return trimFloat(round(v*10) / 10)
	}
	return compactCount(round(v), 1000, floor)
}

func (a *App) meter(c *ui.Context, p *palette, m meterReading, kind string, beside bool) {
	if m.total <= 0 || m.requested < 0 && m.inUse < 0 {
		ui.Text(c, "—").FontSize(13).TextColor(p.Text3)
		return
	}
	tib := kind != "cpu" && m.total >= 1024*1024
	unit := cond(kind == "cpu", "cpu", cond(tib, "TiB", "GiB"))
	req, use := m.share(m.requested), m.share(m.inUse)
	percent, amount := "—", capacityAmount(m.total, kind, tib, false)+" "+unit
	var tips []string
	if req >= 0 {
		shown := cond(m.reqFloor, math.Floor(req), math.Round(req))
		percent = fmt.Sprintf("%s%.0f%%", floorIf(m.reqFloor), shown)
		got := floorIf(m.reqFloor) + capacityAmount(m.requested, kind, tib, m.reqFloor)
		amount = got + " / " + amount
		tips = append(tips, got+" of "+capacityAmount(m.total, kind, tib, false)+" "+cond(kind == "cpu", "cores", unit)+" requested")
	}
	if use >= 0 {
		tips = append(tips, cond(m.useFloor, "at least ", "")+capacityAmount(m.inUse, kind, tib, m.useFloor)+" in use")
	}
	bar := func() {
		ui.Box(c).Grow(1).MinWidth(24).Height(12).Draw(func(pt *ui.Painter, r ui.Rect) {
			track := ui.Rect{X: r.X, Y: r.Y + 3, W: r.W, H: 6}
			pt.Fill(track, p.Elevated, 3)
			if req > 0 {
				fill := track
				fill.W = r.W * float32(min(req, 100)/100)
				pt.Fill(fill, toneFill(p, cond(req >= 90, toneWarn, toneInfo)).Alpha(cond[float32](req >= 90, 1, 0.7)), 3)
			}
			if use >= 0 {
				pt.Fill(ui.Rect{X: min(r.X+r.W*float32(use/100), r.X+r.W-2), Y: r.Y, W: 2, H: 12}, p.Text, 1)
			}
		})
	}
	pct := func() {
		ui.Text(c, percent).FontSize(12).FontWeight(500).TextColor(p.Text).Width(40).Shrink(0).TextAlign(ui.End)
	}
	amt := func() ui.Element {
		return ui.Text(c, amount).FontSize(11).TextColor(p.Text3).SingleLine()
	}
	var el ui.Element
	if beside {
		el = ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			bar()
			pct()
			amt().Width(92).Shrink(0)
		})
	} else {
		el = ui.Column(c).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() { bar(); pct() })
			amt()
		})
	}
	el.Tooltip(strings.Join(tips, " · "))
}
