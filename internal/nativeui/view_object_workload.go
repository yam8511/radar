package nativeui

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/hpadiag"
)

const (
	summaryRefs   = 6
	summaryPods   = 5
	summaryEvents = 5
)

// workloadSummary is the Overview of a Deployment, StatefulSet or DaemonSet,
// as the web UI's WorkloadOverviewTab.
func (a *App) workloadSummary(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	width, _ := c.Size()
	wide := width >= 1300
	a.objectScroll(c, func() {
		a.objectFactsStart(c, tk, d)
		a.summaryStrip(c.Key("strip"), p, d)
		a.capWorkloadDemandLink(c.Key("capacity-demand"), d)
		ui.Row(c.Key("cards")).Gap(16).AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key("main")).Grow(3).Basis(0).MinWidth(0).Gap(16).Children(func() {
				a.runtimeCard(c, tk, p, d)
				a.servingCard(c, p, d)
			})
			ui.Column(c.Key("inputs")).Grow(2).Basis(0).MinWidth(0).Gap(16).Children(func() {
				if !wide {
					a.recentActivity(c.Key("activity"), p, d)
				}
				a.inputsCard(c, p, d)
				a.summaryRelated(c, p, d)
				a.vulnDetailSection(c, d)
				a.objectFactsEnd(c, d)
			})
			if wide {
				ui.Column(c.Key("side")).Width(340).Shrink(0).Children(func() { a.recentActivity(c, p, d) })
			}
		})
	})
}

// workloadState is a workload's state in a word, with what is behind it.
func workloadState(resource string, obj map[string]any) (label, detail string, tone Tone, act health.WorkloadRolloutActivity) {
	text, tone := workloadHealth(resource, obj, countsOf(resource, obj))
	act = workloadActivity(resource, obj)
	if act.Phase != health.RolloutIdle && act.Phase != "" {
		return act.Label, act.Detail, max(tone, activityTone(act)), act
	}
	return cond(tone == ToneNeutral, "Stable", healthWord(text, tone)), cmp.Or(act.Detail, text), tone, act
}

func (a *App) summaryStrip(c *ui.Context, p *palette, d *detailState) {
	obj, f := d.read.Resource, d.facts
	n := countsOf(d.item.Resource, obj)
	label, detail, tone, _ := workloadState(d.item.Resource, obj)
	serving := len(d.relation("services"))+len(d.entryPoints()) > 0
	if serving && tone == ToneHealthy {
		detail = "runtime health"
	}
	cell := func(name, detail string, value func()) {
		ui.Column(c.Key(name)).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, strings.ToUpper(name)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
			value()
			if detail != "" {
				ui.Text(c, detail).FontSize(12).TextColor(p.Text3).SingleLine().Tooltip(detail)
			}
		})
	}
	big := func(s string) func() {
		return func() { ui.Text(c, s).FontSize(14).FontWeight(600).TextColor(p.Text).SingleLine() }
	}
	ui.Row(c).Padding(12, 16).Gap(16).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		cell("State", detail, func() { ui.Row(c).Children(func() { webBadge(c, label, tone) }) })
		rest := fmt.Sprintf("%d/%d updated · %d available", n.updated, n.desired, n.available)
		if d.item.Kind == "DaemonSet" {
			rest = fmt.Sprintf("%d/%d up-to-date", n.updated, n.desired)
		}
		cell("Ready", rest, big(fmt.Sprintf("%d/%d", min(n.ready, n.desired), n.desired)))
		value, why := "-", "no pod refs"
		if refs := d.relation("pods"); len(refs) > 0 {
			value, why = fmt.Sprint(len(refs)), "status unavailable"
		}
		if f != nil && f.podsLoaded && f.podsErr == nil {
			ready := 0
			for _, x := range f.pods {
				if x.Ready {
					ready++
				}
			}
			total, bad := len(f.pods), len(f.pods)-ready
			value, why = fmt.Sprintf("%d/%d", ready, total), "all ready"
			if serving {
				value, why = fmt.Sprint(total), "runtime instances"
			}
			switch {
			case total == 0:
				why = cond(serving, "none running", "no pods found")
			case bad > 0:
				why = fmt.Sprintf("%d need attention", bad)
			}
		}
		cell("Pods", why, big(value))
		if serving {
			cell("Exposure", "configured, not probed", big(d.exposure()))
		}
	})
}

// exposure is how far from the workload its traffic may come, by what is
// configured in front of it.
func (d *detailState) exposure() string {
	if len(d.entryPoints()) > 0 {
		return "External entrypoint"
	}
	for _, s := range d.servingObjects(d.relation("services")) {
		switch str(s, "spec", "type") {
		case "LoadBalancer", "NodePort", "ExternalName":
			return "External service"
		}
	}
	return "Internal service"
}

// servingObjects are those of refs that Radar could read.
func (d *detailState) servingObjects(refs []Ref) []map[string]any {
	var out []map[string]any
	if d.facts == nil {
		return nil
	}
	for _, r := range refs {
		if o := d.facts.serving[refKey(r)]; o != nil {
			out = append(out, o)
		}
	}
	return out
}

func summaryCard(c *ui.Context, p *palette, icon *ui.SVG, title, link string, act func(), body func()) {
	ui.Column(c).Padding(14, 16).Gap(12).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c.Key("title")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(15).TextColor(p.Text2)
			ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1)
			if link != "" && inlineLink(c.Key("to"), p, link) {
				act()
			}
		})
		body()
	})
}

func factLabel(c *ui.Context, p *palette, text string) {
	ui.Text(c, text).FontSize(12).FontWeight(500).TextColor(p.Text3)
}

// summaryFact is one chip of the Runtime card.
type summaryFact struct {
	label, value string
	warn         bool
}

func runtimeFacts(d *detailState, progress bool, scaler *hpadiag.Diagnosis) []summaryFact {
	obj, kind := d.read.Resource, d.item.Kind
	n := countsOf(d.item.Resource, obj)
	out := []summaryFact{{cond(kind == "DaemonSet", "Target nodes", "Target replicas"), fmt.Sprint(n.desired), false}}
	add := func(show bool, label, value string, warn bool) {
		if show {
			out = append(out, summaryFact{label, value, warn})
		}
	}
	if kind == "DaemonSet" {
		now := n64(obj, "status", "currentNumberScheduled")
		add(now != int64(n.desired), "Scheduled", fmt.Sprint(now), true)
	} else if dig(obj, "status", "replicas") != nil {
		now := n64(obj, "status", "replicas")
		add(now != int64(n.desired), "Current", fmt.Sprint(now), true)
	}
	add(!progress && n.updated != n.desired, "Updated", fmt.Sprintf("%d/%d", n.updated, n.desired), true)
	away := max(0, int64(n.desired-n.available))
	for _, k := range []string{"unavailableReplicas", "numberUnavailable"} {
		if dig(obj, "status", k) != nil {
			away = n64(obj, "status", k)
		}
	}
	add(away > 0, "Unavailable", fmt.Sprint(away), true)
	mis := n64(obj, "status", "numberMisscheduled")
	add(mis > 0, "Misscheduled", fmt.Sprint(mis), true)
	add(true, "Strategy", cmp.Or(str(obj, "spec", "strategy", "type"), str(obj, "spec", "updateStrategy", "type"), "RollingUpdate"), false)
	if kind == "StatefulSet" {
		was, next := str(obj, "status", "currentRevision"), str(obj, "status", "updateRevision")
		part := val(obj, "spec", "updateStrategy", "rollingUpdate", "partition")
		if was != "" && next != "" && was != next {
			add(true, "Revision", was+" → "+next, true)
		} else {
			add(part != "" && part != "0", "Partition", part, false)
		}
	}
	seen := n64(obj, "status", "observedGeneration")
	add(seen > 0 && seen < n64(obj, "metadata", "generation"), "Controller seen", fmt.Sprint(seen), true)
	if scaler != nil {
		add(true, "Min", fmt.Sprint(scaler.Bounds.Min), false)
		add(true, "Max", fmt.Sprint(scaler.Bounds.Max), false)
	}
	return out
}

func (a *App) runtimeCard(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	obj := d.read.Resource
	n := countsOf(d.item.Resource, obj)
	label, detail, tone, act := workloadState(d.item.Resource, obj)
	progress := n.desired > 0 && (act.Active || act.Phase == health.RolloutStalled)
	scalers := d.relation("scalers")
	var scaler *hpadiag.Diagnosis
	for _, r := range scalers {
		if scaler == nil && d.facts != nil {
			scaler = d.facts.scalers[refKey(r)]
		}
	}
	headline := fmt.Sprintf("%d/%d ready", min(n.ready, n.desired), n.desired)
	switch {
	case act.Phase != health.RolloutIdle && act.Phase != "":
		headline = label + cond(detail != "", " · "+detail, "")
	case d.item.Kind == "DaemonSet":
		headline += " on nodes"
	case len(scalers) > 0:
		headline += " · " + plural(len(scalers), "controller", "controllers")
	default:
		headline += " · " + plural(int(n.desired), "replica", "replicas")
	}
	summaryCard(c.Key("runtime"), p, lucide.Boxes(), "Runtime", "Logs", func() { a.setTab(tabLogs) }, func() {
		ui.Row(c.Key("headline")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(toneInk(p, tone))
			ui.Text(c, headline).FontSize(14).FontWeight(500).TextColor(p.Text).SingleLine().Shrink(1).MinWidth(0).Tooltip(headline)
		})
		ui.Row(c.Key("facts")).Gap(6).Wrap().Children(func() {
			for _, x := range runtimeFacts(d, progress, scaler) {
				ui.Row(c.Key(x.label)).Gap(5).Padding(3, 8).Radius(6).Border(1, cond(x.warn, p.Warning, p.Border)).AlignItems(ui.Center).Children(func() {
					small(c, x.label, p.Text3)
					small(c, x.value, p.Text)
				})
			}
		})
		if progress {
			a.rolloutProgress(c.Key("progress"), p, d, n, tone)
		}
		if len(scalers) > 0 {
			ui.Column(c.Key("scalers")).Gap(6).Padding(8, 12).Radius(6).Border(1, p.Border).Background(p.Well).Children(func() {
				factLabel(c, p, "Controlled by")
				a.refChips(c, p, scalers)
				if scaler != nil {
					ui.Text(c, hpaStateText(scaler.State)+" · "+scaler.Summary).FontSize(12).TextColor(p.Text2).Wrap()
				}
			})
		}
		a.sourceSection(c, tk, d)
		ui.Box(c).Height(1).Background(p.Border)
		ui.Row(c.Key("pods-label")).AlignItems(ui.Center).Children(func() {
			factLabel(c, p, "Pods")
			ui.Box(c).Grow(1)
			if inlineLink(c.Key("list"), p, "View in list") {
				a.listPodsOf(d)
			}
		})
		if a.detail != d {
			return
		}
		a.summaryPodRows(c, p, d)
	})
}

func (a *App) rolloutProgress(c *ui.Context, p *palette, d *detailState, n workloadCounts, tone Tone) {
	target := int64(n.desired)
	if d.item.Kind == "StatefulSet" {
		target = max(1, target-n64(d.read.Resource, "spec", "updateStrategy", "rollingUpdate", "partition"))
	}
	updated, ready := min(int64(n.updated), target), min(int64(n.ready), int64(n.desired))
	done := min(float32(min(updated, ready))/float32(target), 1)
	nodes := cond(d.item.Kind == "DaemonSet", " nodes", "")
	ui.Column(c).Gap(6).Padding(8, 12).Radius(6).Border(1, p.Border).Background(p.Well).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			small(c, "Rollout progress", p.Text2).Grow(1)
			small(c, fmt.Sprintf("%d/%d%s updated · %d/%d%s ready", updated, target, nodes, ready, n.desired, nodes), p.Text3)
		})
		bar := cond(tone == ToneUnhealthy, p.Error, cond(tone == ToneDegraded, p.Warning, p.Accent))
		ui.Box(c).Height(6).Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, p.Elevated, 3)
			r.W *= done
			pt.Fill(r, bar, 3)
		})
		if away := n.desired - n.available; away > 0 {
			small(c, fmt.Sprintf("%d unavailable while rollout converges.", away), p.Warning)
		}
	})
}

func toneInk(p *palette, t Tone) ui.Color {
	switch t {
	case ToneHealthy:
		return p.Success
	case ToneDegraded:
		return p.Warning
	case ToneAlert:
		return p.Alert
	case ToneUnhealthy:
		return p.Error
	}
	return p.Accent
}

func hpaStateText(s hpadiag.State) string {
	switch s {
	case "limited_max":
		return "Maxed"
	case "limited_min":
		return "At min"
	case "scaling_up":
		return "Scaling Up"
	case "scaling_down":
		return "Scaling Down"
	case "ok":
		return "Stable"
	case "":
		return "Unknown"
	}
	text := strings.ReplaceAll(string(s), "_", " ")
	return strings.ToUpper(text[:1]) + text[1:]
}

func (a *App) summaryPodRows(c *ui.Context, p *palette, d *detailState) {
	f := d.facts
	switch {
	case f == nil || !f.podsLoaded:
		small(c, "Loading pod readiness…", p.Text3)
		return
	case f.podsErr != nil:
		ui.Text(c, "Pod readiness unavailable. Use Logs or Timeline for deeper inspection.").FontSize(13).TextColor(p.Warning).Wrap()
		return
	case len(f.pods) == 0:
		small(c, "No pods currently match this workload.", p.Text3)
		return
	}
	shown := f.pods
	if !f.allPods && len(shown) > summaryPods {
		shown = shown[:summaryPods]
	}
	now := time.Now()
	ui.Column(c.Key("pods")).Gap(2).Children(func() {
		for _, x := range shown {
			ink := appHealthColor(p, x.HealthLevel)
			row := ui.ButtonBase(c.Key(x.Name)).Label("Pod "+x.Name).Row().Gap(10).Padding(6, 8).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			if row.Hovered() {
				row.Background(p.Hover)
			}
			row.Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(ink)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, x.Name).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle()
					small(c, x.detail(now), p.Text3)
				})
				small(c, x.label(), ink).Shrink(0)
			})
			if row.Clicked() {
				a.openRef("Pod", "", d.namespace, x.Name)
			}
		}
	})
	if n := len(f.pods) - summaryPods; n > 0 {
		ui.Row(c.Key("more")).Children(func() {
			if inlineLink(c, p, cond(f.allPods, "Collapse pods", fmt.Sprintf("Show %d more pods", n))) {
				f.allPods = !f.allPods
			}
		})
	}
}

// refChips are links to objects, the first few of them.
func (a *App) refChips(c *ui.Context, p *palette, refs []Ref) {
	ui.Row(c.Key("refs")).Gap(6).Wrap().Children(func() {
		for i, r := range refs {
			if i == summaryRefs {
				appChip(c.Key("more"), p, fmt.Sprintf("+%d", len(refs)-i), p.Text3)
				return
			}
			known := r.State == ""
			b := ui.ButtonBase(c.Key(refKey(r))).Label(r.Kind+" "+r.Name).Row().Gap(6).Padding(3, 8).Radius(6).AlignItems(ui.Center).Border(1, p.Border).Disabled(!known).MinWidth(0)
			if known {
				b.Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover)
				}
			} else {
				b.Tooltip("Radar could not confirm that this object exists")
			}
			b.Children(func() {
				small(c, r.Kind, p.Text3).Shrink(0)
				small(c, r.Name, cond(known, p.Text, p.Text3)).TruncateMiddle().Shrink(1).MinWidth(0)
			})
			if known && b.Clicked() {
				a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
			}
		}
	})
}
