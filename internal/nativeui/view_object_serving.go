package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

func (a *App) servingCard(c *ui.Context, p *palette, d *detailState) {
	services, entries := d.relation("services"), d.entryPoints()
	if len(services)+len(entries) == 0 {
		return
	}
	svcs := d.servingObjects(services)
	title, badge, ink := "Internal service only", "Internal", p.Text3
	switch d.exposure() {
	case "External entrypoint":
		title, badge, ink = "External entrypoint configured", "External", p.Info
	case "External service":
		title, badge, ink = "External service configured", "External", p.Info
		if slices.ContainsFunc(svcs, func(s map[string]any) bool {
			return str(s, "spec", "type") == "LoadBalancer" && serviceAddress(s) == ""
		}) {
			title, badge, ink = "External service pending", "Pending", p.Warning
		}
	}
	path := plural(len(services), "service targets", "services target") + " this workload without an ingress or route."
	if len(entries) > 0 {
		path = plural(len(entries), "entry point", "entry points") + " detected. Use Topology to inspect the serving graph."
		if len(services) > 0 {
			path = plural(len(entries), "entry point routes", "entry points route") + " to " + plural(len(services), "service", "services") + "."
		}
	}
	summaryCard(c.Key("serving"), p, lucide.Network(), "Serving configuration", "Topology", func() { a.setTab(tabTopology) }, func() {
		ui.Row(c.Key("head")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(p.Text)
			appChip(c, p, badge, ink)
			ui.Text(c, path).FontSize(13).TextColor(p.Text2)
		})
		if len(svcs) > 0 {
			factLabel(c.Key("ports-label"), p, "Ports")
			for i, s := range svcs {
				if i == 2 {
					small(c.Key("more"), "+"+plural(len(svcs)-i, "service", "services"), p.Text3)
					break
				}
				ui.Column(c.Key(fmt.Sprint("svc", i))).Gap(4).Children(func() { servicePorts(c, p, s, len(svcs) > 1) })
			}
		}
		if len(services) > 0 {
			ui.Column(c.Key("services")).Gap(4).Children(func() {
				factLabel(c, p, "Services")
				a.refChips(c, p, services)
			})
		}
		ui.Column(c.Key("addresses")).Gap(4).Children(func() {
			factLabel(c, p, "Addresses & hosts")
			labels := servingAddresses(svcs, d.servingObjects(entries))
			if len(labels) == 0 {
				small(c, cond(len(entries) > 0, "Route details unavailable.", "Internal cluster traffic only."), p.Text3)
			}
			for i, l := range labels {
				if i == summaryRefs {
					small(c.Key("more"), fmt.Sprintf("+%d", len(labels)-i), p.Text3)
					break
				}
				mono(c.Key(i), l, p.Text2).Selectable()
			}
		})
		if len(entries) > 0 {
			ui.Column(c.Key("entries")).Gap(4).Children(func() {
				factLabel(c, p, "Entry point resources")
				a.refChips(c, p, entries)
			})
		}
	})
}

func servicePorts(c *ui.Context, p *palette, s map[string]any, named bool) {
	if named {
		mono(c, str(s, "metadata", "name"), p.Text3)
	}
	for i, x := range list(s, "spec", "ports") {
		ui.Row(c.Key(i)).Gap(10).Padding(5, 10).Radius(6).Border(1, p.Border).Background(p.Well).AlignItems(ui.Center).Children(func() {
			small(c, cmp.Or(str(x, "name"), fmt.Sprint("port-", i+1)), p.Text)
			small(c, cmp.Or(str(x, "protocol"), "TCP"), p.Text3)
			to := val(x, "port") + " → " + cmp.Or(val(x, "targetPort"), val(x, "port"))
			if np := val(x, "nodePort"); np != "" {
				to += " (NodePort: " + np + ")"
			}
			mono(c, to, p.Text2)
		})
	}
}

// serviceAddress is where traffic from outside reaches a Service or Ingress.
func serviceAddress(s map[string]any) string {
	for _, in := range list(s, "status", "loadBalancer", "ingress") {
		if v := cmp.Or(str(in, "hostname"), str(in, "ip")); v != "" {
			return v
		}
	}
	if l, _ := dig(s, "spec", "externalIPs").([]any); len(l) > 0 {
		return fmt.Sprint(l[0])
	}
	return str(s, "spec", "externalName")
}

func servingAddresses(services, entries []map[string]any) []string {
	var out []string
	add := func(o map[string]any, s string) {
		s = str(o, "metadata", "name") + ": " + s
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, s := range services {
		if v := serviceAddress(s); v != "" {
			add(s, v)
		}
	}
	for _, e := range entries {
		switch str(e, "kind") {
		case "Ingress":
			var hosts []string
			for _, r := range list(e, "spec", "rules") {
				hosts = append(hosts, cmp.Or(str(r, "host"), "*"))
			}
			at := serviceAddress(e)
			add(e, cmp.Or(strings.Join(hosts, ", "), "*")+cond(at != "", " @ "+at, " (address pending)"))
		case "Gateway":
			var ls, at []string
			for _, l := range list(e, "spec", "listeners") {
				ls = append(ls, str(l, "protocol")+":"+val(l, "port"))
			}
			for _, x := range list(e, "status", "addresses") {
				at = append(at, str(x, "value"))
			}
			add(e, strings.Join(ls, ", ")+cond(len(at) > 0, " @ "+strings.Join(at, ", "), ""))
		default:
			if hosts, _ := dig(e, "spec", "hostnames").([]any); len(hosts) > 0 {
				add(e, strings.Trim(strings.ReplaceAll(fmt.Sprint(hosts), " ", ", "), "[]"))
			} else if n := len(list(e, "spec", "parentRefs")); n > 0 {
				add(e, plural(n, "parent", "parents"))
			}
		}
	}
	return out
}

func (a *App) inputsCard(c *ui.Context, p *palette, d *detailState) {
	account := d.relation("serviceAccount")
	if len(account) == 0 {
		account = []Ref{{Kind: "ServiceAccount", Namespace: d.namespace, Name: cmp.Or(str(d.read.Resource, "spec", "template", "spec", "serviceAccountName"), "default")}}
	}
	config := slices.DeleteFunc(slices.Clone(d.relation("configRefs")), func(r Ref) bool {
		return r.Kind != "ConfigMap" && r.Kind != "Secret" && r.Kind != "SealedSecret"
	})
	policy := slices.Concat(d.relation("pdbs"), d.relation("networkPolicies"), d.relation("resourceClaims"))
	summaryCard(c.Key("inputs"), p, lucide.Layers(), "Configuration inputs", "Topology", func() { a.setTab(tabTopology) }, func() {
		part := func(label string, refs []Ref, none string) {
			ui.Column(c.Key(label)).Gap(4).Children(func() {
				factLabel(c, p, label)
				if len(refs) == 0 {
					small(c, none, p.Text3)
					return
				}
				a.refChips(c, p, refs)
			})
		}
		part("Identity", account, "")
		part("Config", config, "No ConfigMap or Secret refs found.")
		part("Policy & storage", policy, "No PDB, NetworkPolicy, or storage refs found.")
	})
}

// summaryRelated are the relations the other cards have no place for.
func (a *App) summaryRelated(c *ui.Context, p *palette, d *detailState) {
	monitors, staged := d.relation("monitors"), d.relation("stagedPolicies")
	if len(monitors)+len(staged) == 0 {
		return
	}
	summaryCard(c.Key("related"), p, lucide.Waypoints(), "Related resources", "", nil, func() {
		for _, g := range []struct {
			title string
			refs  []Ref
		}{{"Monitored by", monitors}, {"Staged policies", staged}} {
			if len(g.refs) == 0 {
				continue
			}
			ui.Column(c.Key(g.title)).Gap(4).Children(func() {
				factLabel(c, p, g.title)
				a.refChips(c, p, g.refs)
			})
		}
	})
}

func (a *App) recentActivity(c *ui.Context, p *palette, d *detailState) {
	h := d.history
	summaryCard(c, p, lucide.Clock(), "Recent activity", "Timeline", func() { a.setTab(tabHistory) }, func() {
		switch {
		case h != nil && h.err != nil && !h.loaded:
			ui.Text(c, "Failed to load changes: "+h.err.Error()).FontSize(12).TextColor(p.Error).Wrap()
			return
		case h == nil || !h.loaded:
			small(c, "Loading activity…", p.Text3)
			return
		case len(h.tv.ring) == 0:
			small(c, "No recent activity captured.", p.Text3)
			return
		}
		for i, e := range topActivity(h.tv.ring) {
			ui.Row(c.Key(fmt.Sprint(i, e.ID))).Gap(8).Padding(8, 12).Radius(6).Border(1, p.Border).Background(p.Well).AlignItems(ui.Start).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Margin(5, 0, 0, 0).Shrink(0).Background(cond(e.problem(), p.Warning, p.Accent))
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).Gap(8).Children(func() {
						ui.Text(c, cmp.Or(e.Reason, e.EventType, "update")).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine().Grow(1).MinWidth(0)
						small(c, ago(e.Timestamp), p.Text3).Shrink(0)
					})
					text := e.Message
					if text == "" && e.Diff != nil {
						text = e.Diff.Summary
					}
					ui.Text(c, cmp.Or(text, e.Kind+" "+e.Name)).FontSize(12).TextColor(p.Text2).MaxLines(2)
				})
			})
		}
		if len(h.tv.ring) > summaryEvents {
			ui.Text(c, "Showing highest-signal recent events. Timeline has the full history.").FontSize(12).TextColor(p.Text3).Wrap()
		}
	})
}

// topActivity is the latest of an object's history, problems first.
func topActivity(ring []*TimelineEvent) []*TimelineEvent {
	out := slices.Clone(ring)
	slices.SortStableFunc(out, func(a, b *TimelineEvent) int {
		if a.problem() != b.problem() {
			return cond(a.problem(), -1, 1)
		}
		return newestFirst(a, b)
	})
	return out[:min(len(out), summaryEvents)]
}
