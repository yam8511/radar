package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/traffic"
)

// trafficPage is the web UI's Live Traffic view (web/src/components/traffic).
func (a *App) trafficPage(c *ui.Context, tk *theme.Tokens) {
	v := a.traffic
	p := a.pal()
	switch {
	case v.sources == nil && v.sourcesErr == nil:
		ui.Column(c).Fill().Center().Gap(12).Children(func() {
			ui.Icon(c, lucide.Radar()).FontSize(36).TextColor(p.Success)
			ui.Text(c, "Detecting traffic sources…").FontSize(14).FontWeight(500).TextColor(p.Text)
		})
		return
	case v.sourcesErr != nil:
		ui.Box(c).Fill().Center().Children(func() {
			ui.Column(c).Width(480).Gap(12).Children(func() {
				feedback.Alert(c, "Could not detect traffic sources", feedback.AlertProps{Type: feedback.Error, Description: v.sourcesErr.Error(), Selectable: true})
				ui.Row(c).Children(func() {
					if a.secondaryButton(c.Key("detect-again"), "Detect again") {
						v.sourcesErr = nil
						a.detectTraffic()
					}
				})
			})
		})
		return
	case !trafficAvailable(v.sources):
		a.trafficWizard(c, v.sources)
		return
	}
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		a.trafficSidebar(c)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			a.trafficMain(c, tk)
		})
	})
}

// trafficWizard is the web UI's TrafficWizard choice screen: what Radar found
// in the cluster, and what would give it traffic.
func (a *App) trafficWizard(c *ui.Context, s *traffic.SourcesResponse) {
	p := a.pal()
	ui.Scroll(c.Key("traffic-wizard")).Fill().Children(func() {
		ui.Column(c).Padding(48, 24).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Width(512).Gap(24).Children(func() {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, "Traffic Visibility").FontSize(18).FontWeight(500).TextColor(p.Text)
					ui.Text(c, "View service-to-service network flows in your cluster").FontSize(14).TextColor(p.Text2)
				})
				ui.Column(c).Padding(16).Gap(12).Radius(8).Background(p.Elevated.Alpha(0.5)).Children(func() {
					ui.Text(c, "Cluster Detection").FontSize(14).FontWeight(500).TextColor(p.Text)
					ui.Row(c).Gap(16).Children(func() {
						check := func(ok bool, label string) {
							ui.Row(c.Key(label)).Gap(8).Grow(1).Basis(0).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, cond(ok, lucide.CircleCheck(), lucide.CircleX())).FontSize(16).TextColor(cond(ok, p.Success, p.Warning))
								ui.Text(c, label).FontSize(14).TextColor(p.Text2)
							})
						}
						check(true, "Platform: "+orDefault(s.Cluster.Platform, "generic"))
						check(s.Cluster.CNI != "" && s.Cluster.CNI != "unknown", "CNI: "+orDefault(s.Cluster.CNI, "unknown"))
					})
					if s.Cluster.CNI == "cilium" {
						ui.Text(c, "Hubble: "+cond(s.Cluster.DataplaneV2, "Enabled", "Not enabled")).FontSize(14).TextColor(p.Text2)
					}
				})
				for _, d := range s.Detected {
					switch d.Status {
					case "error":
						feedback.Alert(c.Key("err-"+d.Name), titleCase(d.Name)+" detection failed", feedback.AlertProps{Type: feedback.Error, Description: d.Message})
					case "not_found":
						feedback.Alert(c.Key("nf-"+d.Name), titleCase(d.Name)+cond(d.Version != "", " "+d.Version, "")+" is installed but not usable",
							feedback.AlertProps{Type: feedback.Warning, Description: d.Message})
					}
				}
				if r := s.Recommended; r != nil {
					ui.Column(c).Padding(16).Gap(10).Radius(8).Border(1, p.Accent.Alpha(0.3)).Background(p.Accent.Alpha(0.05)).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							appChip(c, p, "Recommended", p.AccentText)
							ui.Text(c, titleCase(r.Name)).FontSize(14).FontWeight(500).TextColor(p.Text)
						})
						ui.Text(c, r.Reason).FontSize(14).TextColor(p.Text2).Wrap()
						if r.InstallCommand != "" {
							terminalBlock(c, p, "", r.InstallCommand)
						}
						if r.DocsURL != "" && a.OpenURL != nil && a.secondaryButton(c.Key("docs"), "View documentation") {
							a.openExternal(r.DocsURL)
						}
					})
				} else if !slices.ContainsFunc(s.Detected, func(d traffic.SourceStatus) bool { return d.Status == "not_found" }) {
					ui.Column(c).Padding(16).Gap(10).Radius(8).Border(1, p.Border).Children(func() {
						ui.Text(c, "No traffic source detected. Install Cilium with Hubble for traffic visibility.").FontSize(14).TextColor(p.Text2).Wrap()
						if a.OpenURL != nil && a.secondaryButton(c.Key("hubble-docs"), "View Hubble Documentation") {
							a.openExternal("https://docs.cilium.io/en/stable/gettingstarted/hubble/")
						}
					})
				}
				ui.Row(c).Children(func() {
					if a.secondaryButton(c.Key("detect-again"), "Detect again") {
						a.traffic.sources = nil
						a.detectTraffic()
					}
				})
			})
		})
	})
}

func (a *App) openExternal(u string) {
	if err := a.OpenURL(u); err != nil {
		a.toast = "Could not open the link: " + err.Error()
	}
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (a *App) trafficSidebar(c *ui.Context) {
	v := a.traffic
	p := a.pal()
	section := func(icon *ui.SVG, title string, body func()) {
		ui.Column(c.Key("sec-"+title)).Padding(10, 12).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).Gap(8).PaddingBottom(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).FontSize(14).TextColor(p.Text3)
				ui.Text(c, strings.ToUpper(title)).FontSize(10).FontWeight(500).LetterSpacing(0.6).TextColor(p.Text3)
			})
			body()
		})
	}
	ui.Column(c.Key("traffic-filters")).Width(288).Shrink(0).Background(p.Surface).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Padding(12, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Traffic Filters").FontSize(14).FontWeight(500).TextColor(p.Text)
		})
		ui.Scroll(c.Key("traffic-filter-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Children(func() {
				ui.Column(c).Padding(10, 12).Gap(8).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
					a.trafficSelect(c.Key("range"), lucide.Clock(), trafficRangeLabels, &v.rangeIdx, a.loadTrafficFlows)
					labels := cond(v.rateBased(), rateThresholdLabel, connThresholdLabel)
					a.trafficSelect(c.Key("volume"), lucide.Funnel(), labels, &v.minIdx, nil)
				})
				section(lucide.Funnel(), "Filtering", func() {
					if a.trafficToggle(c.Key("hide-system"), lucide.Cpu(), "Hide System", "Filter out infrastructure traffic (kube-system, monitoring, etc.)", &v.hideSystem) {
						a.loadTrafficFlows()
					}
					a.trafficToggle(c.Key("hide-external"), lucide.Globe(), "Hide External", "Hide traffic to/from external services", &v.hideExternal)
				})
				ui.Column(c).Padding(10, 12).Gap(8).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, lucide.Puzzle()).FontSize(14).TextColor(p.Text2)
						ui.Text(c, "Cluster Addons").FontSize(12).FontWeight(500).TextColor(p.Text).
							Tooltip("Monitoring, logging, cert-manager, etc. Excludes ingress controllers and service mesh.")
					})
					a.trafficSegments(c.Key("addons"), []string{"Show", "Group", "Hide"}, &v.addonMode, nil)
				})
				section(lucide.Eye(), "Display", func() {
					a.trafficToggle(c.Key("ns-colors"), lucide.Layers(), "Namespace Colors", "Color nodes by their namespace", &v.nsColors)
					a.trafficToggle(c.Key("collapse-internet"), lucide.Globe(), "Collapse Internet", "Group inbound external IPs into single 'Internet' node", &v.collapseInternet)
					if a.trafficToggle(c.Key("group-workload"), lucide.Boxes(), "Group by Workload", "Draw a workload's pods as one node. Off, each pod gets its own node", &v.groupByWorkload) {
						a.loadTrafficFlows()
					}
				})
				section(lucide.Network(), "Detection", func() {
					a.trafficToggle(c.Key("aggregate"), lucide.Layers(), "Aggregate External", "Group traffic to same external service (e.g., multiple MongoDB hosts)", &v.aggregate)
					a.trafficToggle(c.Key("by-port"), lucide.Server(), "Identify by Port", "Label well-known ports (27017→MongoDB, 6379→Redis). Heuristic-based.", &v.detectServices)
				})
				a.trafficL7Filters(c)
				a.trafficNamespaceList(c)
			})
		})
	})
}

func (a *App) trafficSelect(c *ui.Context, icon *ui.SVG, labels []string, sel *int, changed func()) {
	p := a.pal()
	opts := make([]field.SelectOption, len(labels))
	for i, l := range labels {
		opts[i] = field.SelectOption{Value: l, Label: l}
	}
	cur := labels[min(*sel, len(labels)-1)]
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(p.Text3)
		ui.Box(c).Grow(1).Children(func() {
			if field.Select(c, &cur, field.SelectProps{Options: opts}).Changed() {
				if i := slices.Index(labels, cur); i >= 0 && i != *sel {
					*sel = i
					if changed != nil {
						changed()
					}
				}
			}
		})
	})
}

// trafficToggle is the web sidebar's ToggleOption: an icon, a label and a
// switch, the description on hover.
func (a *App) trafficToggle(c *ui.Context, icon *ui.SVG, label, tip string, on *bool) bool {
	p := a.pal()
	b := ui.ButtonBase(c).Label(label).Row().Gap(8).Padding(6, 8).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	switch {
	case *on:
		b.Background(p.Accent.Alpha(0.12))
	case b.Hovered():
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(cond(*on, p.AccentText, p.Text2))
		ui.Text(c, label).FontSize(12).TextColor(cond(*on, p.AccentText, p.Text)).Grow(1)
		ui.Icon(c, lucide.Info()).FontSize(12).TextColor(p.Text3).Tooltip(tip)
		ui.Box(c).Size(28, 16).Radius(8).Padding(2).Background(cond(*on, p.Accent, p.Border)).
			Justify(cond(*on, ui.End, ui.Start)).Children(func() {
			ui.Box(c).Size(12, 12).Radius(6).Background(ui.RGB(0xFF, 0xFF, 0xFF))
		})
	})
	if b.Clicked() {
		*on = !*on
		return true
	}
	return false
}

func (a *App) trafficSegments(c *ui.Context, labels []string, sel *int, changed func()) {
	p := a.pal()
	ui.Row(c).Radius(6).Background(p.Elevated).Children(func() {
		for i, l := range labels {
			b := ui.ButtonBase(c.Key(l)).Label(l).Grow(1).Basis(0).Padding(6, 0).Radius(6).Justify(ui.Center).Cursor(ui.CursorPointer)
			switch {
			case i == *sel:
				b.Background(p.Accent)
			case b.Hovered():
				b.Background(p.Hover)
			}
			b.Children(func() {
				ui.Text(c, l).FontSize(11).FontWeight(500).TextColor(cond(i == *sel, ui.RGB(0xFF, 0xFF, 0xFF), p.Text2))
			})
			if b.Clicked() && i != *sel {
				*sel = i
				if changed != nil {
					changed()
				}
			}
		}
	})
}

func (a *App) trafficL7Filters(c *ui.Context) {
	v := a.traffic
	p := a.pal()
	verdicts, statuses := map[string]bool{}, map[string]bool{}
	hasL7 := false
	for _, f := range v.data.Aggregated {
		hasL7 = hasL7 || f.L7Protocol != ""
		for k, n := range f.VerdictCounts {
			if n > 0 {
				verdicts[k] = true
			}
		}
		for k, n := range f.HTTPStatusCounts {
			if n > 0 {
				statuses[k] = true
			}
		}
		if f.ErrorCount > 0 {
			statuses["5xx"] = true
		}
	}
	if !hasL7 && len(verdicts) == 0 {
		return
	}
	chips := func(title string, values []string, avail map[string]bool, sel map[string]bool, tone func(string) ui.Color) {
		var shown []string
		for _, s := range values {
			if avail[s] || sel[s] {
				shown = append(shown, s)
			}
		}
		if len(shown) == 0 {
			return
		}
		ui.Text(c, title).FontSize(11).TextColor(p.Text2).PaddingTop(6)
		ui.Row(c).Gap(4).Wrap().Children(func() {
			for _, s := range shown {
				on := sel[s]
				b := ui.ButtonBase(c.Key(title+s)).Label(s).Padding(3, 8).Radius(4).Cursor(ui.CursorPointer).
					Border(1, cond(on, tone(s), p.Border)).Background(cond(on, tone(s).Alpha(0.2), ui.Transparent))
				b.Children(func() { ui.Text(c, s).FontSize(11).TextColor(cond(on, tone(s), p.Text2)) })
				if b.Clicked() {
					if on {
						delete(sel, s)
					} else {
						sel[s] = true
					}
				}
			}
		})
	}
	ui.Column(c).Padding(10, 12).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Gap(8).PaddingBottom(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Funnel()).FontSize(14).TextColor(p.Text3)
			ui.Text(c, "L7 FILTERS").FontSize(10).FontWeight(500).LetterSpacing(0.6).TextColor(p.Text3)
		})
		if hasL7 {
			ui.Text(c, "Protocol").FontSize(11).TextColor(p.Text2)
			a.trafficSegments(c.Key("l7"), []string{"All", "HTTP", "DNS", "TCP"}, &v.l7, nil)
		}
		chips("Verdict", []string{"forwarded", "dropped", "error"}, verdicts, v.verdicts, func(s string) ui.Color {
			return map[string]ui.Color{"forwarded": p.Success, "dropped": p.Error, "error": p.Warning}[s]
		})
		chips("Status", []string{"2xx", "3xx", "4xx", "5xx"}, statuses, v.statuses, func(s string) ui.Color {
			return map[string]ui.Color{"2xx": p.Success, "3xx": p.Info, "4xx": p.Warning, "5xx": p.Error}[s]
		})
	})
}

func (a *App) trafficNamespaceList(c *ui.Context) {
	v := a.traffic
	p := a.pal()
	nss := v.namespaceList()
	if len(nss) == 0 {
		return
	}
	names := make([]string, len(nss))
	for i, n := range nss {
		names[i] = n.name
	}
	colors := nsColors(names)
	ui.Column(c).Padding(10, 12).Gap(4).Children(func() {
		ui.Row(c).Gap(8).PaddingBottom(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Layers()).FontSize(14).TextColor(p.Text3)
			ui.Text(c, "NAMESPACES").FontSize(10).FontWeight(500).LetterSpacing(0.6).TextColor(p.Text3).Grow(1)
			for _, l := range []string{"All", "None"} {
				b := ui.ButtonBase(c.Key("ns-" + l)).Label(l).Cursor(ui.CursorPointer)
				b.Children(func() { ui.Text(c, l).FontSize(10).TextColor(cond(b.Hovered(), p.Text, p.AccentText)) })
				if b.Clicked() {
					clear(v.hiddenNS)
					if l == "None" {
						for _, n := range names {
							v.hiddenNS[n] = true
						}
					}
				}
			}
		})
		for _, n := range nss {
			hidden := v.hiddenNS[n.name]
			color := cond(v.nsColors, colors[n.name], p.Elevated)
			b := ui.ButtonBase(c.Key("ns:"+n.name)).Label(n.name).Row().Padding(5, 8).Radius(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Background(cond(hidden, p.Elevated.Alpha(0.4), color))
			b.Children(func() {
				name := ui.Text(c, n.name).FontSize(11).FontWeight(600).SingleLine().Grow(1).MinWidth(0).
					TextColor(cond(hidden, p.Text3, ui.RGB(0xFF, 0xFF, 0xFF)))
				if hidden {
					name.Strikethrough()
				}
				ui.Text(c, fmt.Sprint(n.n)).FontSize(10).TextColor(cond(hidden, p.Text3, ui.RGB(0xFF, 0xFF, 0xFF).Alpha(0.8)))
			})
			if b.Clicked() {
				if hidden {
					delete(v.hiddenNS, n.name)
				} else {
					v.hiddenNS[n.name] = true
				}
			}
		}
	})
}

func (a *App) trafficMain(c *ui.Context, tk *theme.Tokens) {
	v := a.traffic
	p := a.pal()
	shown := v.shownFlows()
	// A focused view draws its endpoints as they are: grouping the add-ons
	// would fold the focus or its neighbours into the group.
	all := v.graphFlows(shown, v.addonMode == 1 && v.focus == "")
	flows := all
	if v.focus != "" {
		flows = focusNeighborhood(all, v.focus)
	}
	key := fmt.Sprint(v.focus, len(flows), v.at, v.addonMode, v.aggregate, v.detectServices, v.collapseInternet, v.minIdx, v.l7, len(v.hiddenNS), v.hideExternal, mapKeys(v.verdicts), mapKeys(v.statuses), v.hiddenNS)
	if v.graph == nil || v.key != key {
		v.graph, v.key = buildTrafficGraph(flows, v.rateBased()), key
	}
	// The top bar.
	ui.Row(c).Shrink(0).Padding(10, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		a.trafficFocus(c, all)
		a.trafficSourcePill(c)
		ui.Box(c).Grow(1)
		toggle := ui.ButtonBase(c.Key("flows-toggle")).Label("Flows").Row().Gap(6).Padding(5, 10).Radius(6).AlignItems(ui.Center).
			Border(1, p.Border).Background(cond(v.listOpen, p.Elevated, p.Surface)).Cursor(ui.CursorPointer)
		toggle.Children(func() {
			ui.Icon(c, lucide.List()).FontSize(13).TextColor(p.Text2)
			ui.Text(c, "Flows").FontSize(12).TextColor(p.Text)
		})
		if toggle.Clicked() {
			v.listOpen = !v.listOpen
		}
		ui.Text(c, fmt.Sprintf("%d/%d", len(shown), len(v.data.Aggregated))).FontSize(11).TextColor(p.Text2).Padding(5, 10).Radius(6).Border(1, p.Border).
			Tooltip(fmt.Sprintf("%d of the %d connections in this window are shown", len(shown), len(v.data.Aggregated)))
		ui.Row(c).Gap(8).Padding(4, 10).Radius(6).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
			label := "Updating…"
			if !v.at.IsZero() {
				label = "Updated " + updatedAgo(v.at)
			}
			ui.Text(c, label).FontSize(13).TextColor(p.Text2)
			if v.loading || v.connecting {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			} else if a.iconButton(c.Key("traffic-refresh"), lucide.RefreshCw(), "Refresh", p.Text2) {
				a.loadTraffic()
			}
		})
	})
	switch {
	case v.connErr != "":
		ui.Box(c).Padding(0, 12, 8, 12).Children(func() {
			feedback.Alert(c, "Could not connect to the traffic source", feedback.AlertProps{Type: feedback.Error, Description: v.connErr, Selectable: true})
		})
	case v.err != nil:
		ui.Box(c).Padding(0, 12, 8, 12).Children(func() {
			feedback.Alert(c, cond(v.loaded, "Traffic refresh failed. Showing the last successful result.", "Could not read traffic"),
				feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
		})
	}
	if v.data.Warning != "" {
		ui.Box(c).Padding(0, 12, 8, 12).Children(func() {
			feedback.Alert(c, trafficWarningTitle(v.data.WarningKind), feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined, Description: v.data.Warning})
		})
	}
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		switch {
		case !v.loaded && v.err == nil:
			ui.Column(c).Fill().Center().Gap(12).Children(func() {
				feedback.Spin(c, feedback.SpinProps{}, nil)
				ui.Text(c, cond(v.connecting, "Connecting to the traffic source…", "Loading traffic…")).FontSize(14).TextColor(p.Text2)
			})
		case len(v.graph.edges) == 0:
			ui.Column(c).Fill().Center().Gap(8).Children(func() {
				ui.Icon(c, lucide.Activity()).FontSize(28).TextColor(p.Text3)
				ui.Text(c, cond(len(v.data.Aggregated) == 0, "No traffic observed in this window", "No traffic matches the filters")).FontSize(14).FontWeight(500).TextColor(p.Text)
				ui.Text(c, cond(len(v.data.Aggregated) == 0, "Try a longer time range, or check that the source is collecting flows.", "Loosen the filters in the sidebar.")).FontSize(12).TextColor(p.Text2)
			})
		default:
			a.trafficCanvas(c, tk)
		}
	})
	if v.listOpen {
		a.trafficFlowList(c, tk)
	}
}

func trafficWarningTitle(kind string) string {
	switch kind {
	case "partial":
		return "Partial traffic data"
	case "incomplete":
		return "Traffic data may be incomplete"
	}
	return "Traffic source warning"
}

// trafficSourcePill is the web UI's TrafficSourcePill: the active source,
// switchable when more than one is available.
func (a *App) trafficSourcePill(c *ui.Context) {
	v := a.traffic
	p := a.pal()
	var avail []string
	for _, d := range v.sources.Detected {
		if d.Status == "available" {
			avail = append(avail, d.Name)
		}
	}
	active := orDefault(v.sources.Active, first(avail))
	if len(avail) > 1 {
		opts := make([]field.SelectOption, len(avail))
		for i, n := range avail {
			opts[i] = field.SelectOption{Value: n, Label: n}
		}
		cur := active
		ui.Box(c.Key("source")).Width(140).Children(func() {
			if field.Select(c, &cur, field.SelectProps{Options: opts}).Changed() && cur != active {
				a.setTrafficSource(cur)
			}
		})
		return
	}
	ui.Row(c).Gap(6).Padding(4, 10).Radius(6).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(7, 7).Radius(4).Background(cond(v.connErr == "", p.Success, p.Error))
		ui.Text(c, active).FontSize(12).TextColor(p.Text)
	})
}

func trafficEdgeColor(p *palette, f traffic.AggregatedFlow, hot bool) ui.Color {
	switch {
	case f.ErrorCount > 0:
		return rgbHex(0xef4444)
	case hot:
		return rgbHex(0xf97316)
	case f.L7Protocol == "HTTP" || f.L7Protocol == "gRPC":
		return rgbHex(0x3b82f6)
	case f.L7Protocol == "DNS":
		return rgbHex(0x06b6d4)
	}
	return rgbHex(0x6b7280)
}

func trafficEdgeWidth(volume float64) float32 {
	switch {
	case volume >= 1000:
		return 4
	case volume >= 100:
		return 3
	case volume >= 10:
		return 2
	}
	return 1.5
}

func (a *App) trafficCanvas(c *ui.Context, tk *theme.Tokens) {
	v := a.traffic
	g := v.graph
	p := a.pal()
	z := v.zoom
	const pad = 24
	rate := v.rateBased()
	window := trafficWindow(v.rangeIdx)
	// The busiest tenth of the edges is the hot path.
	vols := make([]float64, len(g.edges))
	for i, e := range g.edges {
		vols[i] = flowVolume(e.flow, rate)
	}
	slices.Sort(vols)
	hot := 0.0
	if len(vols) >= 5 {
		hot = vols[len(vols)*9/10]
	}
	isHot := func(e trafficEdge) bool { return hot > 0 && flowVolume(e.flow, rate) >= hot }
	var nsNames []string
	for _, n := range v.namespaceList() {
		nsNames = append(nsNames, n.name)
	}
	colors := nsColors(nsNames)
	touches := func(e trafficEdge) bool {
		return v.selected == e.src || v.selected == e.dst || v.selected == e.src+"->"+e.dst
	}
	ui.Column(c.Key("traffic-frame")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.ScrollBoth(c.Key("traffic-scroll")).Grow(1).Basis(0).MinHeight(0).Background(p.Base).Children(func() {
			canvas := ui.Box(c).Size(g.w*z+2*pad, g.h*z+2*pad).Shrink(0)
			canvas.Draw(func(pt *ui.Painter, r ui.Rect) {
				for _, e := range g.edges {
					s, t := g.pos[e.src], g.pos[e.dst]
					x0, y0 := r.X+pad+(s.X+trafficNodeW)*z, r.Y+pad+(s.Y+trafficNodeH/2)*z
					x1, y1 := r.X+pad+t.X*z, r.Y+pad+(t.Y+trafficNodeH/2)*z
					mid := (x1 - x0) / 2
					path := new(ui.Path).MoveTo(x0, y0).CubeTo(x0+mid, y0, x1-mid, y1, x1, y1)
					color := trafficEdgeColor(p, e.flow, isHot(e))
					if e.flow.VerdictCounts["dropped"] > 0 || isHot(e) {
						path.Dash(0, 6*z, 3*z)
					}
					if v.selected != "" && !touches(e) {
						color = color.Alpha(0.25)
					}
					pt.StrokePath(path, trafficEdgeWidth(flowVolume(e.flow, rate))*z, color)
					if !e.flow.DirectionUnknown {
						head := new(ui.Path).MoveTo(x1, y1).LineTo(x1-8*z, y1-4*z).LineTo(x1-8*z, y1+4*z).Close()
						pt.FillPath(head, color)
					}
				}
			}).Children(func() {
				for _, e := range g.edges {
					s, t := g.pos[e.src], g.pos[e.dst]
					mx := pad + ((s.X+trafficNodeW)+t.X)/2*z
					my := pad + ((s.Y+t.Y)/2+trafficNodeH/2)*z
					label := edgeLabel(e.flow, rate, window)
					errs := e.flow.ErrorCount > 0
					bg := cond(errs, rgbHex(0x7f1d1d), cond(isHot(e), rgbHex(0x7c2d12), rgbHex(0x1f2937)))
					fg := cond(errs, rgbHex(0xfecaca), cond(isHot(e), rgbHex(0xfed7aa), rgbHex(0xd1d5db)))
					id := e.src + "->" + e.dst
					lb := ui.ButtonBase(c.Key("edge:"+id)).Label(label).Absolute().Left(mx-40*z).Top(my-8*z).Padding(1*z, 4*z).Radius(3 * z).
						Background(bg.Alpha(cond[float32](v.selected == "" || touches(e), 0.9, 0.3))).Cursor(ui.CursorPointer).Tooltip(edgeTooltip(e, rate))
					lb.Children(func() { ui.Text(c, label).FontSize(9 * z).TextColor(fg).NoWrap() })
					if lb.Clicked() {
						v.selected = cond(v.selected == id, "", id)
					}
				}
				for _, id := range g.order {
					n := g.nodes[id]
					pos, ok := g.pos[id]
					if !ok {
						continue
					}
					a.trafficNode(c, n, pad+pos.X*z, pad+pos.Y*z, z, colors, rate)
				}
			})
		})
		a.trafficLegend(c)
		a.trafficZoom(c)
	})
}

func edgeTooltip(e trafficEdge, rate bool) string {
	f := e.flow
	lines := []string{e.src + " → " + e.dst}
	if f.L7Protocol != "" {
		lines = append(lines, "Protocol: "+f.L7Protocol)
	} else {
		lines = append(lines, "Protocol: "+strings.ToUpper(orDefault(f.Protocol, "tcp")))
	}
	if f.Port > 0 {
		lines = append(lines, fmt.Sprintf("Port: %d", f.Port))
	}
	if rate {
		lines = append(lines, "Requests: "+formatRate(flowVolume(f, true))+"/s")
	} else {
		lines = append(lines, "Connections: "+formatCount(f.Connections))
	}
	lines = append(lines, "Sent: "+trafficBytes(float64(f.BytesSent))+" · Received: "+trafficBytes(float64(f.BytesRecv)))
	for _, q := range []struct {
		l string
		v float64
	}{{"P50", f.LatencyP50Ms}, {"P95", f.LatencyP95Ms}, {"P99", f.LatencyP99Ms}} {
		if q.v > 0 {
			lines = append(lines, q.l+": "+formatLatency(q.v))
		}
	}
	if f.ErrorCount > 0 {
		lines = append(lines, "Errors: "+cond(rate, formatRate(orDefaultF(f.ErrorRate, float64(f.ErrorCount)))+"/s", formatCount(f.ErrorCount)))
	}
	if f.DirectionUnknown {
		lines = append(lines, "Direction unknown")
	}
	return strings.Join(lines, "\n")
}

func (a *App) trafficNode(c *ui.Context, n *trafficNode, x, y, z float32, colors map[string]ui.Color, rate bool) {
	v := a.traffic
	p := a.pal()
	accent := p.Text3
	switch {
	case n.kind == "Internet" || isExternalKind(n.kind):
		accent = rgbHex(0x0ea5e9)
	case n.kind == "AddonGroup":
		accent = rgbHex(0xa855f7)
	case v.nsColors && n.namespace != "":
		accent = colors[n.namespace]
	}
	fill := cond(v.nsColors && n.namespace != "" && n.kind != "AddonGroup", accent, p.Surface)
	text := cond(fill == p.Surface, p.Text, ui.RGB(0xFF, 0xFF, 0xFF))
	selected := v.selected == n.id
	dim := v.selected != "" && !selected && !strings.Contains(v.selected, n.id)
	el := ui.ButtonBase(c.Key("node:"+n.id)).Label(n.name).Absolute().Left(x).Top(y).Size(trafficNodeW*z, trafficNodeH*z).
		Column().Gap(1*z).Padding(5*z, 9*z).Justify(ui.Center).Radius(6*z).Background(fill).
		Border(cond[float32](selected, 2, 1), cond(selected, p.Accent, accent.Alpha(0.8))).Opacity(cond[float32](dim, 0.4, 1)).
		Cursor(ui.CursorPointer).Tooltip(trafficNodeTooltip(n, rate))
	el.Children(func() {
		ui.Text(c, n.name).FontSize(11 * z).FontWeight(600).TextColor(text).SingleLine().TruncateMiddle()
		sub := n.namespace
		if n.kind == "Internet" {
			sub = "External clients"
		} else if sub == "" {
			sub = n.kind
		}
		ui.Text(c, sub).FontSize(9 * z).TextColor(text.Alpha(0.8)).SingleLine()
		if rate && n.kind != "Internet" && n.kind != "AddonGroup" {
			ui.Text(c, formatRate(n.volume)+" req/s").FontSize(8 * z).TextColor(text.Alpha(0.7)).SingleLine()
		}
	})
	if el.Clicked() {
		v.selected = cond(selected, "", n.id)
	}
}

func trafficNodeTooltip(n *trafficNode, rate bool) string {
	lines := []string{n.name}
	if n.namespace != "" {
		lines = append(lines, "Namespace: "+n.namespace)
	}
	lines = append(lines, "Kind: "+orDefault(n.workloadKind, n.kind))
	lines = append(lines, cond(rate, "Traffic: "+formatRate(n.volume)+" req/s", "Connections: "+formatCount(int64(n.volume))))
	return strings.Join(lines, "\n")
}

func (a *App) trafficLegend(c *ui.Context) {
	v := a.traffic
	p := a.pal()
	items := []struct {
		label  string
		color  ui.Color
		dashed bool
		arrow  bool
	}{
		{"Hot path (top 10%)", rgbHex(0xf97316), true, false},
		{"HTTP / gRPC", rgbHex(0x3b82f6), false, false},
		{"Arrow = who opened it", rgbHex(0x9ca3af), false, true},
		{"No arrow = direction unknown", rgbHex(0x9ca3af), false, false},
		{"DNS", rgbHex(0x06b6d4), false, false},
		{"Errors (5xx)", rgbHex(0xef4444), false, false},
		{"Dropped", rgbHex(0xef4444), true, false},
		{"TCP", rgbHex(0x6b7280), false, false},
	}
	ui.Column(c.Key("legend")).Absolute().Right(12).Bottom(12).Padding(10, 12).Gap(6).Radius(8).Background(p.Surface.Alpha(0.95)).Border(1, p.Border).Children(func() {
		hdr := ui.ButtonBase(c.Key("legend-toggle")).Label("Legend").Row().Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		hdr.Children(func() {
			ui.Text(c, "Legend").FontSize(12).FontWeight(500).TextColor(p.Text).Grow(1)
			ui.Icon(c, cond(v.legendOpen, lucide.ChevronDown(), lucide.ChevronUp())).FontSize(12).TextColor(p.Text3)
		})
		if hdr.Clicked() {
			v.legendOpen = !v.legendOpen
		}
		if !v.legendOpen {
			return
		}
		for _, it := range items {
			ui.Row(c.Key(it.label)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(22, 8).Draw(func(pt *ui.Painter, r ui.Rect) {
					path := new(ui.Path).MoveTo(r.X, r.Y+4).LineTo(r.X+r.W, r.Y+4)
					if it.dashed {
						path.Dash(0, 4, 2)
					}
					pt.StrokePath(path, 1.5, it.color)
					if it.arrow {
						pt.FillPath(new(ui.Path).MoveTo(r.X+r.W, r.Y+4).LineTo(r.X+r.W-5, r.Y+1).LineTo(r.X+r.W-5, r.Y+7).Close(), it.color)
					}
				})
				ui.Text(c, it.label).FontSize(11).TextColor(p.Text2)
			})
		}
		ui.Text(c, "Thicker = more traffic").FontSize(11).Italic().TextColor(p.Text3).PaddingTop(4)
	})
}

func (a *App) trafficZoom(c *ui.Context) {
	v := a.traffic
	p := a.pal()
	ui.Column(c.Key("traffic-zoom")).Absolute().Left(12).Bottom(12).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
		for _, z := range []struct {
			key, tip string
			icon     *ui.SVG
			apply    func()
		}{
			{"zoom-in", "Zoom in", lucide.Plus(), func() { v.zoom = min(v.zoom*1.25, 2) }},
			{"zoom-out", "Zoom out", lucide.Minus(), func() { v.zoom = max(v.zoom/1.25, 0.4) }},
			{"zoom-reset", "Actual size", lucide.Maximize(), func() { v.zoom = 1 }},
		} {
			ui.Box(c.Key(z.key)).Padding(4).Children(func() {
				if a.iconButton(c, z.icon, z.tip, p.Text2) {
					z.apply()
				}
			})
		}
	})
}

// trafficFlowList is the web UI's TrafficFlowList: the newest records in the
// window, narrowed to the selected node or edge.
func (a *App) trafficFlowList(c *ui.Context, tk *theme.Tokens) {
	v := a.traffic
	p := a.pal()
	rows := v.listedFlows()
	ui.Column(c.Key("flow-list")).Height(320).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Background(p.Surface).Children(func() {
		ui.Row(c).Shrink(0).Padding(6, 12).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c).Gap(6).Padding(4, 10).Radius(6).Background(p.Elevated).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Activity()).FontSize(14).TextColor(p.Text)
				ui.Text(c, "Traffic Flows").FontSize(13).FontWeight(500).TextColor(p.Text)
			})
			if v.selected != "" {
				ui.Row(c).Gap(6).Padding(3, 8).Radius(6).Border(1, p.Accent.Alpha(0.4)).AlignItems(ui.Center).Children(func() {
					ui.Text(c, v.selected).FontSize(12).TextColor(p.AccentText).SingleLine()
					if a.iconButton(c.Key("clear-sel"), lucide.X(), "Clear selection", p.Text2) {
						v.selected = ""
					}
				})
			}
			ui.Box(c).Grow(1)
			ui.Box(c.Key("flow-search")).Width(190).Children(func() {
				field.SearchBar(c, &v.flowQuery, field.SearchBarProps{Placeholder: "Filter flows..."})
			})
			if a.iconButton(c.Key("close-flows"), lucide.ChevronDown(), "Hide flows", p.Text2) {
				v.listOpen = false
			}
		})
		cols := []ui.TableColumn{
			{Title: "Time", ID: "time", Width: 110, Sortable: true},
			{Title: "Source", MinWidth: 180},
			{Title: "Destination", MinWidth: 180},
			{Title: "Request", MinWidth: 160},
			{Title: "Status", Width: 80},
			{Title: "Latency", Width: 90},
			{Title: "Verdict", Width: 110},
		}
		if v.sort.Column == "time" && !v.sort.Descending {
			slices.Reverse(rows)
		}
		v.table.Key = func(i int) any { return i }
		ui.Table(c, webTable(c, &v.table), webCols(cols), len(rows), func(row, col int) {
			f := rows[row]
			switch col {
			case 0:
				ui.Text(c, f.LastSeen.Local().Format("15:04:05")).Font(fontMono).FontSize(12).TextColor(p.Text2)
			case 1:
				ui.Text(c, flowEndpointName(f.Source, v.groupByWorkload)).SingleLine().TextColor(p.Text).Tooltip(f.Source.Namespace)
			case 2:
				ui.Text(c, orDefault(f.DestService, flowEndpointName(f.Destination, v.groupByWorkload))).SingleLine().TextColor(p.Text).Tooltip(f.Destination.Namespace)
			case 3:
				ui.Text(c, flowRequest(f)).SingleLine().TextColor(p.Text2)
			case 4:
				if f.HTTPStatus > 0 {
					ui.Text(c, fmt.Sprint(f.HTTPStatus)).Font(fontMono).TextColor(cond(f.HTTPStatus >= 500, p.Error, cond(f.HTTPStatus >= 400, p.Warning, p.Success)))
				} else {
					ui.Text(c, "—").TextColor(p.Text3)
				}
			case 5:
				if f.LatencyNs > 0 {
					ui.Text(c, formatLatency(float64(f.LatencyNs)/1e6)).Font(fontMono).TextColor(p.Text2)
				} else {
					ui.Text(c, "—").TextColor(p.Text3)
				}
			case 6:
				if f.Verdict != "" {
					tone := map[string]ui.Color{"forwarded": p.Success, "dropped": p.Error, "error": p.Warning}[f.Verdict]
					ui.Text(c, titleCase(f.Verdict)).FontSize(11).TextColor(tone).Padding(2, 8).Radius(4).Background(tone.Alpha(0.12)).Border(1, tone.Alpha(0.3))
				}
			}
		}).Grow(1).Basis(0).MinHeight(0).Label("Traffic flows")
		ui.Row(c).Shrink(0).Padding(6, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, plural(len(rows), "flow", "flows")).FontSize(11).TextColor(p.Text2)
		})
	})
}

func flowEndpointName(e traffic.Endpoint, byWorkload bool) string {
	if byWorkload && e.Workload != "" {
		return e.Workload
	}
	return e.Name
}

func flowRequest(f traffic.Flow) string {
	switch {
	case f.HTTPMethod != "":
		return strings.TrimSpace(f.HTTPMethod + " " + f.HTTPPath)
	case f.DNSQuery != "":
		return "DNS " + f.DNSQuery
	case f.L7Protocol != "":
		return f.L7Protocol
	}
	s := strings.ToUpper(orDefault(f.Protocol, "tcp"))
	if f.Port > 0 {
		s += fmt.Sprintf(" :%d", f.Port)
	}
	return s
}

// listedFlows is the sample of records, through the sidebar's filters, the
// selection and the search box, newest first.
func (v *trafficView) listedFlows() []traffic.Flow {
	q := strings.ToLower(strings.TrimSpace(v.flowQuery))
	var out []traffic.Flow
	for _, f := range v.data.Flows {
		src := traffic.Endpoint{Name: flowEndpointName(f.Source, v.groupByWorkload), Namespace: f.Source.Namespace}
		dst := traffic.Endpoint{Name: flowEndpointName(f.Destination, v.groupByWorkload), Namespace: f.Destination.Namespace}
		switch {
		case v.hideSystem && (isSystemEndpoint(f.Source) || isSystemEndpoint(f.Destination)):
			continue
		case alwaysFiltered(f.Source.Name) || alwaysFiltered(f.Destination.Name):
			continue
		case v.hideExternal && (isExternalKind(f.Source.Kind) || isExternalKind(f.Destination.Kind)):
			continue
		case v.focus == "" && (f.Source.Namespace != "" && v.hiddenNS[f.Source.Namespace] || f.Destination.Namespace != "" && v.hiddenNS[f.Destination.Namespace]):
			continue
		case len(v.verdicts) > 0 && !v.verdicts[f.Verdict]:
			continue
		}
		if v.selected != "" {
			s, d := endpointID(src), endpointID(dst)
			if v.selected != s && v.selected != d && v.selected != s+"->"+d {
				continue
			}
		} else if v.focus != "" && endpointID(src) != v.focus && endpointID(dst) != v.focus {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(src.Name+" "+dst.Name+" "+f.DestService+" "+flowRequest(f)+" "+f.Verdict), q) {
			continue
		}
		out = append(out, f)
	}
	slices.SortStableFunc(out, func(a, b traffic.Flow) int { return b.LastSeen.Compare(a.LastSeen) })
	return out
}

// trafficFocus is the web UI's TrafficFocusSearch: one endpoint and its
// neighbours, chosen from what the graph draws.
func (a *App) trafficFocus(c *ui.Context, flows []traffic.AggregatedFlow) {
	v := a.traffic
	p := a.pal()
	opts := []field.SelectOption{}
	for _, e := range focusOptions(flows, v.rateBased()) {
		label := e.Name
		if e.Namespace != "" {
			label += "  ·  " + e.Namespace
		}
		opts = append(opts, field.SelectOption{Value: endpointID(e), Label: label})
	}
	cur := v.focus
	ui.Row(c.Key("focus")).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.Crosshair()).FontSize(14).TextColor(cond(v.focus != "", p.AccentText, p.Text2))
		ui.Box(c).Width(cond[float32](v.focus != "", 240, 200)).Children(func() {
			if field.Select(c, &cur, field.SelectProps{Options: opts, Placeholder: "Focus on a workload", Size: theme.Small}).Changed() {
				v.focus, v.selected = cur, ""
			}
		})
		if v.focus != "" && a.iconButton(c.Key("clear-focus"), lucide.X(), "Clear focus", p.Text2) {
			v.focus, v.selected = "", ""
		}
	})
}
