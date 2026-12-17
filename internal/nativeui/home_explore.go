package nativeui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// The web UI's Explore cards: the ways into the cluster.

// kindTally is a set of kinds' counts. floor: some kind was counted in only
// part of the scope, or may not be listed at all.
type kindTally struct {
	kinds           []APIResource
	objects, inUse  int
	counted, floor  bool
	denied, partial bool
}

func (a *App) tallyKinds(rs []APIResource) kindTally {
	t := kindTally{kinds: rs, denied: len(rs) > 0}
	for _, r := range rs {
		key := countKey(r.Kind, r.Group)
		n, ok := a.shell.counts[key]
		if ok {
			t.counted = true
			t.objects += n
			if n > 0 {
				t.inUse++
			}
		}
		bounded, forbidden := floorOf(a.shell.countsCoverage[key]), a.shell.countsForbidden[key]
		t.floor = t.floor || bounded || forbidden
		t.denied = t.denied && forbidden
		t.partial = t.partial || !ok || bounded
	}
	return t
}

// tip lists the kinds behind a total, largest first.
func (t kindTally) tip(counts map[string]int) string {
	rows := slices.Clone(t.kinds)
	count := func(r APIResource) int { return counts[countKey(r.Kind, r.Group)] }
	rows = slices.DeleteFunc(rows, func(r APIResource) bool { return count(r) == 0 })
	sort.SliceStable(rows, func(i, j int) bool { return count(rows[i]) > count(rows[j]) })
	var lines []string
	for i, r := range rows {
		if i == 8 {
			lines = append(lines, fmt.Sprintf("+%d more kinds", len(rows)-i))
			break
		}
		lines = append(lines, r.Kind+"  "+groupedInt(count(r)))
	}
	return strings.Join(lines, "\n")
}

var homeResourceGroups = []string{"Workloads", "Networking", "Configuration", "Storage", "Access Control"}

type kindGroup struct {
	name string
	kindTally
}

func (g kindGroup) reading(counts map[string]int) (label, why string) {
	switch {
	case counts == nil:
		return "–", "Counting…"
	case g.counted && g.floor && g.objects == 0:
		return "–", "None found in what you can read, but some of these kinds can’t be listed here."
	case g.counted:
		return boundedCount(g.objects, g.floor), ""
	case g.denied:
		return "–", "You can’t list these kinds here, so they aren’t counted."
	}
	return "–", "Radar hasn’t counted these kinds yet."
}

func (a *App) allResourcesCard() *homeCard {
	var custom []APIResource
	for _, r := range a.catalog.all {
		if r.IsCRD {
			custom = append(custom, r)
		}
	}
	var rows []kindGroup
	sections := a.catalog.Sections()
	for _, name := range homeResourceGroups {
		var kinds []APIResource
		for _, s := range sections {
			if s.Title != name || s.CRD {
				continue
			}
			for _, it := range s.Items {
				kinds = append(kinds, APIResource{Kind: it.Kind, Group: it.Group})
			}
		}
		rows = append(rows, kindGroup{name, a.tallyKinds(kinds)})
	}
	crds := a.tallyKinds(custom)
	rows = append(rows, kindGroup{"Custom resources · " + plural(crds.inUse, "kind", "kinds"), crds})
	uncounted := a.tallyKinds(a.catalog.all).partial || len(a.shell.countsForbidden) > 0
	status := ""
	if n := len(a.catalog.all); n > 0 {
		status = plural(n, "kind", "kinds") + " installed"
	}
	return &homeCard{title: "All resources", art: "resources", tone: toneInfo, status: status, open: func() { a.openView(viewResources) }, body: func(c *ui.Context, p *palette) {
		ui.Column(c).Gap(4).Children(func() {
			for _, r := range rows {
				label, why := r.reading(a.shell.counts)
				row := ui.Row(c.Key(r.name)).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, r.name).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0)
					ui.Box(c).Grow(1).MinWidth(16).Height(1).MarginTop(8).Draw(func(pt *ui.Painter, b ui.Rect) {
						for x := b.X; x < b.X+b.W; x += 4 {
							pt.Fill(ui.Rect{X: x, Y: b.Y, W: 1.5, H: 1}, p.BorderLight, 0)
						}
					})
					ui.Text(c, label).FontSize(12).TextColor(cond(label == "–", p.Text3, p.Text)).Shrink(0)
				})
				if tip := orDefault(why, r.tip(a.shell.counts)); tip != "" {
					row.Tooltip(tip)
				}
			}
			if a.shell.counts != nil && uncounted {
				ui.Text(c, "Kinds Radar hasn’t loaded yet, or can’t read everywhere, aren’t fully counted.").FontSize(11).TextColor(p.Text3).Wrap().PaddingTop(4)
			}
		})
	}}
}

func appTone(health string) homeTone {
	h := strings.ToLower(health)
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(h, w) })
	}
	switch {
	case has("unhealthy", "failed", "missing", "error"):
		return toneCrit
	case has("degraded", "warning", "progress"):
		return toneWarn
	case has("healthy", "ok"):
		return toneOK
	}
	return toneQuiet
}

func joinParts(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

// tally is "3 degraded", or nothing for none.
func tally(n int, word string) string {
	if n == 0 {
		return ""
	}
	return groupedInt(n) + " " + word
}

func rfcAge(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	return compactAge(t) + " ago"
}

func (a *App) applicationsCard() *homeCard {
	q := &a.home.apps
	var apps, problems, latest []*appRow
	by := map[homeTone]int{}
	newest := map[string]string{}
	for i := range q.data.Applications {
		r := &q.data.Applications[i]
		if r.Category == "addon" {
			continue
		}
		apps = append(apps, r)
		t := appTone(r.Health)
		by[t]++
		if t == toneCrit || t == toneWarn {
			problems = append(problems, r)
		}
		for _, w := range r.Workloads {
			newest[r.Key] = max(newest[r.Key], w.LatestRevisionAt)
		}
		if newest[r.Key] != "" {
			latest = append(latest, r)
		}
	}
	sort.SliceStable(latest, func(i, j int) bool { return newest[latest[i].Key] > newest[latest[j].Key] })
	card := &homeCard{title: "Applications", art: "applications", tone: toneInfo, open: func() { a.setKind(pageApplications) }}
	switch {
	case by[toneCrit] > 0:
		card.tone = toneCrit
	case by[toneWarn] > 0:
		card.tone = toneWarn
	}
	stale := q.ok && q.err != nil
	switch {
	case q.ok:
		card.status = plural(len(apps), "app", "apps")
		if n := len(problems); n > 0 {
			card.status += " · " + needAttention(n, false)
		}
	case q.err != nil:
		card.status = "Couldn’t load"
	}
	if stale {
		card.partial = "the applications didn’t refresh"
	}
	restricted := q.data.Access != nil && q.data.Access.Restricted
	verdict := "No app reports its health."
	switch ok := by[toneOK]; {
	case ok == 1:
		verdict = "The one app that reports health is healthy."
	case ok > 1:
		verdict = fmt.Sprintf("All %d apps that report health are healthy.", ok)
	}
	if restricted {
		verdict += " Namespaces that can’t be read here aren’t included."
	}
	card.body = func(c *ui.Context, p *palette) {
		switch {
		case !q.ok && q.err != nil:
			cardNote(c, "Radar couldn’t read the applications, so this isn’t a health verdict.", p.Text2)
			return
		case !q.ok:
			cardNote(c, "Reading applications…", p.Text3)
			return
		case len(apps) == 0:
			cardNote(c, cond(restricted, "None among the namespaces Radar can read.", "No applications found in this scope."), p.Text3)
			return
		}
		splitBar(c, p, 8, splitPart{by[toneCrit], toneCrit}, splitPart{by[toneWarn], toneWarn}, splitPart{by[toneOK], toneOK}, splitPart{by[toneQuiet], toneQuiet})
		ui.Text(c, joinParts(" · ", tally(by[toneOK], "healthy"), tally(by[toneWarn], "degraded"), tally(by[toneCrit], "unhealthy"), tally(by[toneQuiet], "no health reported"))).
			FontSize(11).TextColor(p.Text3).Wrap().PaddingTop(6)
		if len(problems) > 0 {
			ui.Column(c).Gap(6).PaddingTop(6).Children(func() {
				for _, r := range problems[:min(4, len(problems))] {
					ui.Row(c.Key(r.Key)).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
						toneDot(c, p, appTone(r.Health))
						ui.Text(c, r.Name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().Grow(1).Basis(0).MinWidth(0)
						ui.Text(c, r.Health).FontSize(12).TextColor(p.Text3).Shrink(0)
					})
				}
			})
			return
		}
		if !stale {
			cardNote(c, verdict, p.Text2).PaddingTop(8)
		}
		if len(latest) > 0 {
			ui.Column(c).Gap(4).PaddingTop(12).Children(func() {
				ui.Text(c, "Latest rollouts").FontSize(11).FontWeight(500).TextColor(p.Text3)
				for _, r := range latest[:min(3, len(latest))] {
					ui.Row(c.Key(r.Key)).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
						ui.Text(c, r.Name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().MinWidth(0)
						if len(r.Versions) == 1 {
							ui.Text(c, r.Versions[0]).FontSize(12).TextColor(p.Text3).SingleLine().MinWidth(0)
						}
						ui.Box(c).Grow(1)
						ui.Text(c, rfcAge(newest[r.Key])).FontSize(12).TextColor(p.Text3).Shrink(0)
					})
				}
			})
		}
	}
	return card
}

func (a *App) topologyCard(d *Dashboard) *homeCard {
	rc := &d.ResourceCounts
	unread := func(k string) bool { return slices.Contains(rc.Restricted, k) }
	workloads := rc.Deployments.Total + rc.StatefulSets.Total + rc.DaemonSets.Total
	workloadText := compactCount(float64(workloads), 10000, false)
	if unread("deployments") || unread("statefulsets") || unread("daemonsets") {
		workloadText = cond(workloads > 0, "≥"+groupedInt(workloads), "—")
	}
	nss := a.selectedNamespaces()
	across := "Across " + boundedCount(rc.Namespaces, unread("namespaces")) + cond(rc.Namespaces == 1, " namespace.", " namespaces.")
	switch {
	case len(nss) == 1:
		across = "In " + nss[0] + "."
	case len(nss) > 1:
		across = fmt.Sprintf("Across the %d picked namespaces.", len(nss))
	case unread("namespaces") && rc.Namespaces == 0:
		across = "Namespaces can’t be listed here."
	}
	some := func(n int, one, many string) string {
		if n == 0 {
			return ""
		}
		return plural(n, one, many)
	}
	entry := joinParts(" · ", some(rc.Ingresses, "ingress", "ingresses"), some(rc.Gateways, "gateway", "gateways"), some(rc.Routes, "route", "routes"))
	var missing []string
	for _, k := range []string{"ingresses", "gateways", "routes"} {
		if unread(k) {
			missing = append(missing, k)
		}
	}
	text := "No ingresses or gateways in this scope."
	switch gaps := strings.Join(missing, " or "); {
	case entry != "":
		text = "Traffic enters through " + entry + cond(gaps != "", "; Radar couldn’t count "+gaps, "") + "."
	case gaps != "":
		text = "Radar couldn’t count " + gaps + " here."
	}
	return &homeCard{title: "Topology", art: "topology", tone: toneInfo, hero: true, status: "How the cluster connects", open: func() { a.setKind(pageTopology) }, body: func(c *ui.Context, p *palette) {
		ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).GapX(12).Children(func() {
			a.figure(c, p, cond(unread("services"), "—", compactCount(float64(rc.Services), 10000, false)), "services", toneOK)
			a.figure(c, p, workloadText, "workloads", toneOK)
		})
		cardNote(c, text+" "+across, p.Text2).PaddingTop(10)
	}}
}

func trafficSourceName(s string) string {
	for _, n := range []string{"Hubble", "Beyla", "Caretta", "Calico", "Istio"} {
		if strings.EqualFold(n, s) {
			return n
		}
	}
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (a *App) trafficCard(d *Dashboard) *homeCard {
	card := &homeCard{title: "Live Traffic", art: "traffic", tone: toneQuiet, hero: true, status: "No source yet", open: func() { a.setKind(pageTraffic) }}
	text := "See which services talk to each other, on which ports, and how much."
	source := ""
	if d.TrafficSummary != nil {
		source = trafficSourceName(d.TrafficSummary.Source)
	}
	if source != "" {
		card.tone, card.status = toneInfo, "From "+source
		text = "Which services talk to each other, on which ports, and how much, as it happens."
	}
	card.body = func(c *ui.Context, p *palette) {
		ui.Text(c, text).FontSize(13).TextColor(p.Text2).Wrap()
		if source == "" {
			cardNote(c, "Works with Hubble (Cilium), Istio or Beyla. Open it to see what this cluster needs.", p.Text3).PaddingTop(8)
		}
	}
	return card
}
