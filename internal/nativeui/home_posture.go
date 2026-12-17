package nativeui

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/server"
)

// The web UI's Posture cards: best practices, vulnerabilities, certificates,
// cost and rightsizing.

func shortTally(n int) string { return compactCount(float64(n), 1000, false) }

func (a *App) bestPracticesCard(d *Dashboard) *homeCard {
	au := d.Audit
	if au == nil {
		return nil
	}
	card := &homeCard{title: "Best practices", art: "checks", tone: toneQuiet, open: func() { a.setKind(pageAudit) }}
	switch {
	case au.Danger > 0:
		card.status = groupedInt(au.Danger) + " high"
	case au.Warning > 0:
		card.status = groupedInt(au.Warning) + " medium"
	case len(au.MissingInputs) > 0:
		card.status = "Partly checked"
	case au.Passing > 0:
		card.tone, card.status = toneOK, "All passing"
	default:
		card.status = "Nothing checked yet"
	}
	if len(au.MissingInputs) > 0 {
		card.partial = strings.Join(au.MissingInputs, ", ") + " not read"
	}
	var cats []string
	for name, s := range au.Categories {
		if s.Danger+s.Warning > 0 {
			cats = append(cats, name)
		}
	}
	sort.Slice(cats, func(i, j int) bool {
		x, y := au.Categories[cats[i]], au.Categories[cats[j]]
		if x.Danger != y.Danger {
			return x.Danger > y.Danger
		}
		if x.Warning != y.Warning {
			return x.Warning > y.Warning
		}
		return cats[i] < cats[j]
	})
	card.body = func(c *ui.Context, p *palette) {
		splitBar(c, p, 8, splitPart{au.Danger, toneAlert}, splitPart{au.Warning, toneWarn}, splitPart{au.Passing, toneOK})
		figureRow(c, func() {
			a.countFigure(c, p, au.Danger, "high", toneAlert)
			a.countFigure(c, p, au.Warning, "medium", toneWarn)
			a.countFigure(c, p, au.Passing, "passing", toneOK)
		}).PaddingTop(12)
		ui.Column(c).Gap(2).PaddingTop(12).Children(func() {
			for _, name := range cats[:min(3, len(cats))] {
				s := au.Categories[name]
				text := joinParts(" · ", cond(s.Danger > 0, shortTally(s.Danger)+" high", ""), cond(s.Warning > 0, shortTally(s.Warning)+" medium", ""))
				factRow(c.Key(name), p, name, text, fmt.Sprintf("%s high · %s medium · %s passing", groupedInt(s.Danger), groupedInt(s.Warning), groupedInt(s.Passing)))
			}
			if np := d.NetworkPolicyCoverage; np != nil && np.TotalWorkloads+np.IgnoredNamespaceWorkloads+np.HostNetworkWorkloads > 0 {
				text, tip := policyCoverage(np)
				factRow(c.Key("network-policy"), p, "Network policy", text, tip)
			}
		})
	}
	return card
}

func factRow(c *ui.Context, p *palette, name, value, tip string) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, name).FontSize(12).TextColor(p.Text2).SingleLine().Shrink(0)
		ui.Box(c).Grow(1)
		ui.Text(c, value).FontSize(12).TextColor(p.Text3).SingleLine().MinWidth(0)
	}).Tooltip(tip)
}

func policyCoverage(np *server.DashboardNetworkPolicyCoverage) (text, tip string) {
	text = "no workloads assessed"
	if np.TotalWorkloads > 0 {
		text = shortTally(np.CoveredWorkloads) + " of " + shortTally(np.TotalWorkloads) + " covered"
	}
	tip = groupedInt(np.CoveredWorkloads) + " of " + groupedInt(np.TotalWorkloads) + " workloads are matched by an enforced network policy"
	if np.CoveredWorkloadsIfStaged != np.CoveredWorkloads {
		text += " · " + shortTally(np.CoveredWorkloadsIfStaged) + " after staged"
		tip += "; " + groupedInt(np.CoveredWorkloadsIfStaged) + " would be once the staged policy changes apply"
	}
	tip += "."
	left := joinParts("; ", tally(np.IgnoredNamespaceWorkloads, "in namespaces ignored in Checks settings"),
		tally(np.HostNetworkWorkloads, "on the host network, where network policies may not apply"))
	if left != "" {
		tip += " Not counted: " + left + "."
	}
	return text, tip
}

func (a *App) vulnerabilitiesCard() *homeCard {
	if served, _ := a.vulnReportsServed(); !served {
		return nil
	}
	q := &a.home.vulns
	card := &homeCard{title: "Vulnerabilities", art: "vulnerabilities", tone: toneQuiet, open: func() { a.setKind(pageVulns) }}
	if q.err != nil && !vulnReadSettles(q.err) {
		if vulnKindUnknown(q.err) || isForbidden(q.err) {
			return nil
		}
		card.status, card.partial = "Couldn't check", "the scan reports couldn't be read"
		return card
	}
	if !q.ok || q.data == nil || q.data.Summary.ImagesScanned+q.data.Summary.ImagesUnscanned == 0 {
		return nil
	}
	s := &q.data.Summary
	certainty := findingsCertainty(q.data)
	if certainty == vulnUnknown {
		card.status, card.calm = "No reports yet", true
		card.calmText = "Radar has no scan report it can read for the running images yet, so there’s nothing to count."
		return card
	}
	floor := cond(certainty == vulnLowerBound, "≥", "")
	if certainty != vulnExact {
		card.partial = "some running images aren’t scanned or their reports aren’t readable"
	}
	card.calm = s.ImagesWithCritical == 0 && s.FixableCriticalHighCVEs == 0
	card.calmText = "No critical CVEs in the scanned images."
	switch {
	case s.ImagesWithCritical > 0:
		card.status = floor + plural(s.ImagesWithCritical, "image", "images") + " with critical CVEs"
	case card.calm:
		card.tone = toneOK
	}
	if card.calm && card.partial == "" {
		return card
	}
	card.body = func(c *ui.Context, p *palette) {
		figureRow(c, func() {
			a.figure(c, p, floor+fmt.Sprint(s.ImagesWithCritical), "images with critical", cond(s.ImagesWithCritical > 0, toneCrit, toneOK))
			a.figure(c, p, floor+fmt.Sprint(s.FixableCriticalHighCVEs), "fixable critical + high", cond(s.FixableCriticalHighCVEs > 0, toneWarn, toneOK))
		})
	}
	return card
}

func (a *App) certificatesCard(d *Dashboard) *homeCard {
	ch := d.CertificateHealth
	if ch == nil || ch.Total == 0 && !ch.Partial && !ch.Unread {
		return nil
	}
	unchecked := slices.Contains(d.ResourceCounts.AccessUnchecked, "secrets")
	card := &homeCard{title: "Certificates", art: "certificates", tone: toneQuiet, open: func() {
		a.setKind(cond(ch.CertManager > 0 && ch.CertManager == ch.Total, "certificates.cert-manager.io", "secrets"))
	}}
	gap := cond(unchecked, "access to Secrets couldn’t be checked everywhere", "Secrets weren’t read in every namespace")
	note := func(text string) func(*ui.Context, *palette) {
		return func(c *ui.Context, p *palette) { cardNote(c, text, p.Text2) }
	}
	switch {
	case ch.Unread && !unchecked:
		a.noteUnread("Certificates", "TLS Secrets can’t be read here, and Radar found no cert-manager Certificate with an expiry to stand in for them.")
		return nil
	case ch.Unread:
		card.status, card.body = "Couldn't check", note("Access to Secrets couldn’t be checked here, so certificates aren’t checked.")
		return card
	case ch.Total == 0:
		card.partial, card.body = gap, note("No TLS certificates in the Secrets Radar could read, so this isn’t a verdict for the rest.")
		return card
	}
	card.tone = toneOK
	switch {
	case ch.Expired > 0:
		card.tone, card.status = toneCrit, fmt.Sprintf("%d expired", ch.Expired)
	case ch.Critical > 0:
		card.tone, card.status = toneAlert, fmt.Sprintf("%d %s within a week", ch.Critical, cond(ch.Critical == 1, "expires", "expire"))
	case ch.Warning > 0:
		card.tone, card.status = toneWarn, fmt.Sprintf("%d expiring", ch.Warning)
	}
	card.calm = card.tone == toneOK
	card.calmLead, card.calmText = plural(ch.Total, "certificate", "certificates"), ", none expiring soon."
	if ch.Partial {
		card.partial = cond(ch.CertManager > 0, "other TLS Secrets weren’t read", gap)
	}
	if card.calm && card.partial == "" {
		return card
	}
	soonest := []string{"Expiring first"}
	for _, s := range ch.Soonest {
		when := fmt.Sprintf("%dd", s.DaysLeft)
		if s.DaysLeft < 0 {
			when = fmt.Sprintf("expired %dd ago", -s.DaysLeft)
		} else if s.DaysLeft == 0 {
			when = "today"
		}
		soonest = append(soonest, s.Namespace+"/"+s.Name+"  "+when)
	}
	foot := groupedInt(ch.Total) + " cert-manager certificates"
	if ch.CertManager != ch.Total {
		foot = groupedInt(ch.Total) + " TLS certificates Radar could read" + cond(ch.CertManager > 0, ", "+groupedInt(ch.CertManager)+" from cert-manager", "")
	}
	card.body = func(c *ui.Context, p *palette) {
		counts := ui.Column(c).Gap(12).Children(func() {
			splitBar(c, p, 8, splitPart{ch.Expired, toneCrit}, splitPart{ch.Critical, toneAlert}, splitPart{ch.Warning, toneWarn}, splitPart{ch.Healthy, toneOK})
			figureRow(c, func() {
				a.countFigure(c, p, ch.Expired, "expired", toneCrit)
				a.countFigure(c, p, ch.Critical, "≤ 7 days", toneAlert)
				a.countFigure(c, p, ch.Warning, "≤ 30 days", toneWarn)
			})
		})
		if len(soonest) > 1 {
			counts.Tooltip(strings.Join(soonest, "\n"))
		}
		ui.Box(c).Grow(1).MinHeight(8)
		cardNote(c, foot, p.Text3)
	}
	return card
}

func (a *App) openCostTab(tab int) {
	a.costTab = tab
	a.setKind(pageCost)
}

func (a *App) costCard() *homeCard {
	q := &a.home.cost
	if !q.ok {
		return nil
	}
	d := &q.data
	open := func() { a.openCostTab(0) }
	if !d.Available {
		if d.Reason != "cluster_scope" || d.ClusterScope == nil || d.ClusterScope.Note == "" {
			return nil
		}
		return &homeCard{title: "Cost", art: "cost", tone: toneWarn, status: "Withheld", open: open, body: func(c *ui.Context, p *palette) {
			ui.Column(c).Gap(2).Padding(8, 12).Radius(8).Border(1, p.Border).Children(func() {
				ui.Text(c, "Costs withheld for this cluster").FontSize(12).FontWeight(500).TextColor(p.Text)
				cardNote(c, d.ClusterScope.Note, p.Text2)
			})
		}}
	}
	hourly, cur := d.TotalHourlyCost, d.Currency
	top := slices.Clone(d.Namespaces)
	sort.SliceStable(top, func(i, j int) bool { return top[i].HourlyCost > top[j].HourlyCost })
	top = top[:min(3, len(top))]
	return &homeCard{title: "Cost", art: "cost", tone: toneQuiet, status: costMonthly(hourly, cur) + "/mo at today's rate", open: open, body: func(c *ui.Context, p *palette) {
		figureRow(c, func() {
			a.figure(c, p, strings.TrimSuffix(costDaily(hourly, cur), "/day"), "per day", toneOK)
			if hourly > 0 && !d.EfficiencyUnavailable {
				idle := d.TotalIdleCost / hourly * 100
				a.figure(c, p, fmt.Sprintf("%.0f%%", idle), "idle", cond(idle > 40, toneWarn, toneOK))
			}
		})
		ui.Column(c).Gap(4).PaddingTop(12).Children(func() {
			for _, n := range top {
				ui.Row(c.Key(n.Name)).Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, n.Name).FontSize(12).TextColor(p.Text2).SingleLine().Width(96).Shrink(0)
					share := float32(n.HourlyCost / math.Max(top[0].HourlyCost, 0.0001))
					ui.Box(c).Grow(1).MinWidth(20).Height(6).Radius(3).Background(p.Elevated).Draw(func(pt *ui.Painter, r ui.Rect) {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * min(share, 1), H: r.H}, p.Text3.Alpha(0.6), 3)
					})
					ui.Text(c, costDaily(n.HourlyCost, cur)).FontSize(12).TextColor(p.Text).Shrink(0)
				})
			}
		})
	}}
}

// idleCores is the CPU the cluster's Pods request and don't use. Requests and
// usage must both cover the whole cluster, or the difference means nothing.
func idleCores(d *Dashboard) (float64, bool) {
	m := d.Metrics
	if m == nil || m.CPU == nil || !m.UsageAvailable || d.NodePools == nil || m.RequestsNamespaces != nil ||
		m.RequestsUnavailable || m.RequestsLoading || m.RequestsFailed || m.UsageUnreportedNodes > 0 || m.UsageMissingNodes > 0 {
		return 0, false
	}
	for _, pool := range d.NodePools.Pools {
		if pool.CPUUsageMillis == nil {
			return 0, false
		}
	}
	return math.Max(0, float64(m.CPU.RequestsMillis-m.CPU.UsageMillis)) / 1000, true
}

func (a *App) homeChartsRead() bool {
	pr := a.home.prom.data
	return pr.Connected || pr.GKESystemMetrics
}

// rightsizingCard says what a scan finds. None runs from here: one reads
// Prometheus for minutes.
func (a *App) rightsizingCard(d *Dashboard) *homeCard {
	if !a.homeChartsRead() {
		return nil
	}
	idle, known := idleCores(d)
	return &homeCard{title: "Rightsizing", art: "cost", tone: toneInfo, status: "From Prometheus", open: func() { a.openCostTab(1) }, body: func(c *ui.Context, p *palette) {
		ui.Column(c).Gap(10).Children(func() {
			if known && idle >= 0.5 {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, cond(idle < 10, fmt.Sprintf("%.1f", idle), groupedInt(int(math.Round(idle))))).FontSize(24).FontWeight(600).TextColor(p.Text).Shrink(0)
					cardNote(c, "CPU cores requested but not in use right now", p.Text2).Grow(1).Basis(0).MinWidth(0)
				})
			}
			cardNote(c, "Compare each workload’s requests with what it used, and get values to set. Runs when you start it.", p.Text2)
		})
	}}
}

// minorOf reads "v1.31.2-gke.1" as 1 and 31.
func minorOf(version string) (major, minor int, ok bool) {
	n, _ := fmt.Sscanf(strings.TrimPrefix(version, "v"), "%d.%d", &major, &minor)
	return major, minor, n == 2
}

// alsoInRadarCard points at what this cluster could show but doesn't yet. It
// only fills a free slot in the section's first row.
func (a *App) alsoInRadarCard(d *Dashboard) *homeCard {
	type feature struct {
		title, text string
		open        func()
	}
	next := "the next version"
	if major, minor, ok := minorOf(d.Cluster.Version); ok {
		next = fmt.Sprintf("%d.%d", major, minor+1)
	}
	features := []feature{{"Upgrade impact", "What breaks on Kubernetes " + next + ": removed APIs still in use, and add-ons to upgrade first.", func() { a.setKind(pageUpgrade) }}}
	if served, known := a.vulnReportsServed(); known && !served {
		features = append(features, feature{"Vulnerabilities", "Install Trivy Operator to see which running images carry critical CVEs, and which have a fix.", func() { a.setKind(pageVulns) }})
	}
	if a.home.prom.ok && !a.homeChartsRead() {
		features = append(features, feature{"Rightsizing", "Connect Prometheus to see which workloads request more CPU and memory than they use.", func() { a.openCostTab(1) }})
	}
	return &homeCard{title: "Also in Radar", tone: toneQuiet, linked: true, showcase: true, open: features[0].open, body: func(c *ui.Context, p *palette) {
		ui.Column(c).Gap(2).Children(func() {
			for _, f := range features[:min(2, len(features))] {
				b := ui.ButtonBase(c.Key(f.title)).Label(f.title).Column().AlignItems(ui.Stretch).Padding(6, 0).Cursor(ui.CursorPointer)
				b.Children(func() {
					ui.Text(c, f.title+" ›").FontSize(12).FontWeight(600).TextColor(cond(b.Hovered(), p.AccentText, p.Text))
					cardNote(c, f.text, p.Text2)
				})
				if b.Clicked() {
					f.open()
				}
			}
		})
	}}
}
