package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/skyhook-io/radar/internal/trace"
)

const reachProblemRows = 3

// reachHint points from a drawer to the object's network path.
func (a *App) reachHint(c *ui.Context, p *palette, d *detailState) {
	targets := d.reachTargets()
	if d.full || len(targets) == 0 {
		return
	}
	title, text, link := "Reachability · Network Path", "", "Run test →"
	switch {
	case d.item.Kind == "Service":
		text = "Verify the live path to these pods. A quick live connection test from where Radar runs."
	case tracedKinds[d.item.Kind] != "":
		text = "Verify the path in through the front door. A quick live probe of the declared host and path."
	default:
		var names []string
		for _, r := range targets {
			names = append(names, r.Name)
		}
		title, link = "Trace network path", "Trace the traffic path →"
		text = "Exposed by " + cond(len(names) == 1, "Service ", "Services ") + joinWords(names) + "."
	}
	if v := d.reach; v != nil && v.tested != nil && !v.stale {
		text, link = firstNonEmpty(v.tested.Headline, text), "See test detail →"
	}
	appPanel(c.Key("reach-hint"), p, title, func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, text).FontSize(13).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0)
			if inlineLink(c.Key("open"), p, link) {
				a.openFull(tabReach)
			}
		})
	})
}

func (a *App) reachTab(c *ui.Context, p *palette, d *detailState) {
	targets := d.reachTargets()
	if len(targets) == 0 {
		a.centeredNote(c, p, lucide.Waypoints(), "No network path", "No Service selects this object.")
		return
	}
	if d.reach == nil {
		d.reach = &reachView{targets: targets, path: "/"}
		a.startReach(d)
	}
	v := d.reach
	v.targets = targets
	if now := time.Now(); !v.loading && !v.due.IsZero() {
		if now.Before(v.due) {
			c.After(v.due.Sub(now))
		} else {
			a.loadTrace(d)
		}
	}
	a.objectScroll(c, func() {
		a.reachBar(c, p, d, v)
		if v.staticErr != nil && v.static == nil {
			a.centeredNote(c, p, lucide.CircleAlert(), "Couldn't load reachability", v.staticErr.Error())
			return
		}
		t := v.shown()
		if t == nil {
			ui.Row(c.Key("loading")).Padding(40, 0).Gap(10).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				spinner(c, lucide.LoaderCircle(), 16, p.Text3, false)
				ui.Text(c, "Loading the network path…").FontSize(13).TextColor(p.Text3)
			})
			return
		}
		a.reachNotices(c, p, v)
		a.reachVerdict(c.Key("verdict"), p, v, t)
		ui.Row(c.Key("body")).Gap(16).AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key("paths")).Grow(1).Basis(0).MinWidth(0).Children(func() { a.reachPaths(c, p, v, t) })
			ui.Column(c.Key("hops")).Grow(1).Basis(0).MinWidth(0).Children(func() { a.reachHops(c, p, t) })
		})
		a.reachFooter(c.Key("footer"), p, v, t)
	})
	a.consentDialog(c, p, d, v)
}

func (a *App) reachBar(c *ui.Context, p *palette, d *detailState, v *reachView) {
	ui.Row(c.Key("bar")).Gap(8).AlignItems(ui.Center).Children(func() {
		if len(v.targets) > 1 {
			small(c, "Reached through:", p.Text3).Shrink(0)
			opts := []field.SelectOption{}
			for i, r := range v.targets {
				opts = append(opts, field.SelectOption{Value: fmt.Sprint(i), Label: r.Kind + " " + r.Name})
			}
			chosen := fmt.Sprint(v.target)
			if field.Select(c.Key("target"), &chosen, field.SelectProps{Options: opts, Size: theme.Small}).Changed() {
				for i := range v.targets {
					if chosen == fmt.Sprint(i) {
						a.pickReach(d, i)
						return
					}
				}
			}
		} else {
			r := v.ref()
			small(c, r.Kind+" "+r.Name, p.Text2)
		}
		ui.Box(c).Grow(1)
		small(c, "HTTP path", p.Text3).Shrink(0)
		ui.Box(c.Key("path")).Width(180).Tooltip("Method GET. A custom path applies to the reachability and in-cluster tests; leave “/” and the in-cluster test uses each route’s own declared path.").Children(func() {
			field.Input(c, &v.path, field.InputProps{Placeholder: "/", Size: theme.Small})
		})
		busy := v.testing || v.inRunning
		label := cond(v.tested == nil, "Run test", "Re-run test")
		if a.settingsButton(c.Key("run"), cond(v.testing, "Testing…", label), setBrand, busy) {
			v.path = reachPath(v.path)
			a.runReach(d)
		}
		if v.cap == nil {
			return
		}
		again := cond(v.inCluster, "Re-run in-cluster", "Test in-cluster")
		ui.Box(c.Key("in")).Tooltip(cond(v.cap.Allowed, "Send the requests from a short-lived Pod inside the cluster", v.cap.Reason)).Children(func() {
			if a.settingsButton(c, cond(v.inRunning, "Running in-cluster test…", again), setSecondary, busy || !v.cap.Allowed || v.shown() == nil) {
				v.path = reachPath(v.path)
				v.consent = true
			}
		})
	})
}

func reachPath(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return s
}

func (a *App) reachNotices(c *ui.Context, p *palette, v *reachView) {
	notice := func(key, title, text, command string, ink ui.Color) {
		ui.Column(c.Key(key)).Gap(6).Padding(10, 14).Radius(8).Border(1, ink.Alpha(0.4)).Background(ink.Alpha(0.06)).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text)
			if text != "" {
				ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
			}
			if command != "" {
				a.reachCommand(c, p, command)
			}
		})
	}
	if v.testErr != nil {
		notice("failed", "Reachability test failed", v.testErr.Error(), "", p.Error)
	}
	if v.stale {
		notice("stale", "Cluster state changed since this test", "Its results are left out of the verdict. Run the test again to check the path as it is now.", "", p.Warning)
	}
	if v.noteTitle != "" {
		notice("note", v.noteTitle, v.note, v.noteRemedy, p.Warning)
	}
}

func (a *App) reachCommand(c *ui.Context, p *palette, command string) {
	ui.Row(c.Key("command")).Gap(8).Padding(6, 10).Radius(6).Background(p.Well).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
		mono(c, command, p.Text2).Selectable().Grow(1).MinWidth(0)
		setCopyBrief(c.Key("copy"), command, "Copy command")
	})
}

func (a *App) reachVerdict(c *ui.Context, p *palette, v *reachView, t *trace.Trace) {
	tone := reachTone(t)
	ink := cond(tone == ToneNeutral, p.Text3, toneInk(p, tone))
	tested := v.tested != nil && !v.stale
	problems := reachProblems(t)
	title := t.Headline
	if !tested {
		title = "Configured, not tested yet"
		if len(problems) > 0 {
			title = problems[0].title
		} else if t.Reason != "" {
			title = t.Reason
		}
	}
	ui.Column(c).Gap(10).Padding(14, 16).Radius(8).Border(1, ink.Alpha(0.4)).Background(ink.Alpha(0.06)).Children(func() {
		ui.Row(c.Key("title")).Gap(10).AlignItems(ui.Center).Children(func() {
			icon := lucide.Info()
			switch tone {
			case ToneHealthy:
				icon = lucide.CircleCheck()
			case ToneDegraded, ToneAlert:
				icon = lucide.TriangleAlert()
			case ToneUnhealthy:
				icon = lucide.CircleX()
			}
			if v.testing {
				spinner(c, lucide.LoaderCircle(), 18, p.Text3, false)
			} else {
				ui.Icon(c, icon).FontSize(18).TextColor(ink).Shrink(0)
			}
			ui.Text(c, firstNonEmpty(title, "Nothing to report")).FontSize(15).FontWeight(600).TextColor(p.Text).Wrap().Grow(1).MinWidth(0).Selectable()
			if cov := t.Coverage; tested && cov != nil {
				small(c, plural(cov.Tested, "live check", "live checks"), p.Text3).Shrink(0)
			}
		})
		for i, x := range problems {
			if i == reachProblemRows {
				small(c.Key("more"), fmt.Sprintf("+%d more %s", len(problems)-i, cond(len(problems)-i == 1, "problem", "problems")), p.Text3)
				break
			}
			ui.Column(c.Key(fmt.Sprint("problem", i))).Gap(4).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Margin(6, 0, 0, 0).Shrink(0).Background(cond(x.severity == "critical", p.Error, p.Warning))
					if x.tag != "" {
						appChip(c, p, x.tag, p.Text3)
					}
					if i > 0 || x.title != title {
						ui.Text(c, x.title).FontSize(13).TextColor(p.Text).Wrap().Grow(1).MinWidth(0).Selectable()
					} else {
						ui.Text(c, firstNonEmpty(x.next, "See the hops below.")).FontSize(13).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0)
					}
					if r := x.resource; r != nil && r.Name != "" && r.Kind != "" {
						if inlineLink(c.Key("open"), p, r.Kind+" "+r.Name) {
							a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
						}
					}
				})
				if x.next != "" && (i > 0 || x.title != title) {
					ui.Text(c, x.next).FontSize(12).TextColor(p.Text2).Wrap().Padding(0, 0, 0, 15)
				}
				if x.command != "" {
					a.reachCommand(c, p, x.command)
				}
			})
		}
	})
}

func (a *App) reachPaths(c *ui.Context, p *palette, v *reachView, t *trace.Trace) {
	summaryCard(c, p, lucide.Route(), "Paths", "", nil, func() {
		if len(t.Routes)+len(t.NotTested) == 0 {
			ui.Text(c, cond(v.tested == nil, "No test has been run. The hops beside this are what is configured.", "No path could be tested.")).FontSize(13).TextColor(p.Text3).Wrap()
		}
		for i := range t.Routes {
			r := &t.Routes[i]
			key := fmt.Sprint(i, r.Route)
			open := v.selected == key || len(t.Routes) == 1
			text, tone := outcomeText(r)
			ui.Column(c.Key(key)).Gap(6).Children(func() {
				row := ui.ButtonBase(c.Key("row")).Label("Path "+r.Route).Row().Gap(8).Padding(6, 8).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if open || row.Hovered() {
					row.Background(p.Hover)
				}
				row.Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(cond(tone == ToneNeutral, p.Text3, toneInk(p, tone)))
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, r.Route).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle()
						if r.Target != "" && r.Target != r.Route {
							small(c, "→ "+r.Target, p.Text3)
						}
					})
					webBadge(c, text, tone)
				})
				if row.Clicked() {
					v.selected = cond(v.selected == key, "", key)
				}
				if !open {
					return
				}
				ui.Column(c.Key("detail")).Gap(6).Padding(0, 8, 8, 24).Children(func() {
					if r.Evidence != "" {
						ui.Text(c, r.Evidence).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
					}
					for j, x := range r.ByVantage {
						vt, vtone := outcomeText(&trace.RouteResult{Outcome: x.Outcome, Confidence: x.Confidence})
						ui.Row(c.Key(j)).Gap(8).AlignItems(ui.Start).Children(func() {
							small(c, vt, cond(vtone == ToneNeutral, p.Text3, toneInk(p, vtone))).Width(96).Shrink(0)
							ui.Column(c).Grow(1).MinWidth(0).Children(func() {
								small(c, vantageText(x)+cond(x.FailedLayer != "", " · failed at "+strings.ToUpper(x.FailedLayer), ""), p.Text2)
								if x.Evidence != "" && x.Evidence != r.Evidence {
									ui.Text(c, x.Evidence).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
								}
							})
						})
					}
					for j, f := range r.Localization {
						small(c.Key(fmt.Sprint("fact", j)), strings.TrimPrefix(cond(f.OK, "✓ ", "✗ ")+strings.ToUpper(f.Layer)+" "+f.Target+cond(f.Detail != "", " · "+f.Detail, ""), " "), p.Text3)
					}
					if r.Command != "" {
						a.reachCommand(c, p, r.Command)
					}
				})
			})
		}
		for i, s := range t.NotTested {
			ui.Row(c.Key(fmt.Sprint("skip", i))).Gap(8).Padding(6, 8).AlignItems(ui.Start).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Margin(5, 0, 0, 0).Shrink(0).Border(1, p.Text3)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, firstNonEmpty(s.Route, "Another path")).FontSize(13).TextColor(p.Text2).SingleLine().TruncateMiddle()
					ui.Text(c, s.Reason).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
					if s.Command != "" {
						a.reachCommand(c, p, s.Command)
					}
				})
			})
		}
	})
}

func (a *App) reachHops(c *ui.Context, p *palette, t *trace.Trace) {
	summaryCard(c, p, lucide.Waypoints(), "Along this path", "", nil, func() {
		if len(t.Upstreams) > 0 {
			factLabel(c.Key("up-label"), p, "Comes in through")
			for i := range t.Upstreams {
				a.reachHop(c.Key(fmt.Sprint("up", i)), p, t, &t.Upstreams[i], true)
			}
			factLabel(c.Key("down-label"), p, "Then")
		}
		for i := range t.Downstream {
			a.reachHop(c.Key(fmt.Sprint("hop", i)), p, t, &t.Downstream[i], i == len(t.Downstream)-1)
		}
		if t.Truncated {
			small(c.Key("cut"), "This path branches further than Radar follows; some hops are left out.", p.Warning)
		}
	})
}

// hopFacts is what a hop is set to do, in a line.
func hopFacts(h *trace.Hop) []string {
	c := h.Config
	var out []string
	if n, ok := h.Meta["selected"].(float64); ok {
		ready, _ := h.Meta["ready"].(float64)
		out = append(out, fmt.Sprintf("%.0f/%.0f pods ready", ready, n))
	}
	if c == nil {
		return out
	}
	if c.ServiceType != "" {
		out = append(out, c.ServiceType)
	}
	for _, x := range c.Ports {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %d → %s", x.Name, x.Port, firstNonEmpty(x.TargetPort, fmt.Sprint(x.Port)))))
	}
	for _, l := range c.Listeners {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s:%d %s", l.Protocol, l.Port, l.Hostname)))
	}
	if len(c.Hostnames) > 0 {
		out = append(out, strings.Join(c.Hostnames, ", "))
	}
	if len(c.Addresses) > 0 {
		out = append(out, "at "+strings.Join(c.Addresses, ", "))
	}
	if c.ServedBy != "" {
		out = append(out, "served by "+c.ServedBy)
	}
	return out
}

func (a *App) reachHop(c *ui.Context, p *palette, t *trace.Trace, h *trace.Hop, last bool) {
	tone := ToneHealthy
	for _, f := range h.Findings {
		switch f.Severity {
		case "critical":
			tone = ToneUnhealthy
		case "warning":
			tone = max(tone, ToneDegraded)
		}
	}
	ink := cond(tone == ToneHealthy, p.Border, toneInk(p, tone))
	ui.Column(c).Gap(4).Children(func() {
		ui.Column(c.Key("card")).Gap(4).Padding(8, 12).Radius(6).Border(1, ink).Background(p.Well).Children(func() {
			ui.Row(c.Key("name")).Gap(8).AlignItems(ui.Center).Children(func() {
				small(c, h.Resource.Kind, p.Text3).Shrink(0)
				known := h.Resource.Name != "" && h.Resource.Kind != "ExternalName" && h.Resource.Kind != "Pods"
				if known {
					if inlineLink(c.Key("open"), p, h.Resource.Name) {
						a.openRef(h.Resource.Kind, h.Resource.Group, h.Resource.Namespace, h.Resource.Name)
					}
				} else {
					small(c, h.Resource.Name, p.Text)
				}
				if ns := h.Resource.Namespace; ns != "" && ns != t.Subject.Namespace {
					small(c, ns, p.Text3)
				}
			})
			if facts := hopFacts(h); len(facts) > 0 {
				ui.Text(c.Key("facts"), strings.Join(facts, " · ")).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
			}
			for i, f := range h.Findings {
				col := p.Text2
				switch f.Severity {
				case "critical":
					col = p.Error
				case "warning":
					col = p.Warning
				}
				ui.Text(c.Key(fmt.Sprint("f", i)), f.Message).FontSize(12).TextColor(col).Wrap().Tooltip(firstNonEmpty(f.Cause, f.Action)).Selectable()
			}
			if cfg := h.Config; cfg != nil {
				for i, pod := range cfg.Pods {
					if i == 8 {
						small(c.Key("pods-more"), fmt.Sprintf("+%d more pods", max(cfg.PodTotal, len(cfg.Pods))-i), p.Text3)
						break
					}
					ui.Row(c.Key(fmt.Sprint("pod", i))).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(cond(pod.Ready, p.Success, p.Warning))
						if inlineLink(c.Key("open"), p, pod.Name) {
							a.openRef("Pod", "", firstNonEmpty(h.Resource.Namespace, t.Subject.Namespace), pod.Name)
						}
					})
				}
			}
			for i, r := range h.Probes {
				if i == 8 {
					small(c.Key("probes-more"), fmt.Sprintf("+%d more checks", len(h.Probes)-i), p.Text3)
					break
				}
				mark, col := "✓", p.Success
				text := r.Detail
				switch {
				case r.Skipped:
					mark, col, text = "–", p.Text3, firstNonEmpty(r.Reason, "not tried")
				case !r.OK:
					mark, col, text = "✗", p.Error, firstNonEmpty(r.Error, r.Detail, "failed")
				case r.Tone == "degraded":
					mark, col = "!", p.Warning
				}
				how := cond(r.Path == "apiserver", "via API server", cond(string(r.Vantage) == "in-cluster", "in the cluster", "from here"))
				ui.Row(c.Key(fmt.Sprint("probe", i))).Gap(8).AlignItems(ui.Start).Children(func() {
					small(c, mark, col).Width(10).Shrink(0)
					small(c, strings.ToUpper(string(r.Layer)), p.Text3).Width(40).Shrink(0)
					ui.Text(c, strings.TrimPrefix(text+" · "+how, " · ")).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).MinWidth(0).Tooltip(r.Target)
				})
			}
		})
		if !last {
			ui.Icon(c.Key("down"), lucide.ArrowDown()).FontSize(12).TextColor(p.Text3).Margin(0, 0, 0, 14)
		}
	})
}

func (a *App) reachFooter(c *ui.Context, p *palette, v *reachView, t *trace.Trace) {
	when := "no test has been run"
	switch {
	case v.stale:
		when = "cluster state changed since this test — results excluded from the verdict"
	case v.tested != nil:
		when = "observed " + v.testedAt.Format("15:04:05")
	}
	ui.Row(c).Gap(32).Padding(10, 16).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		for _, x := range []struct{ label, text string }{{"WHAT WAS TESTED", reachTested(t)}, {"WHEN", when}} {
			ui.Column(c.Key(x.label)).Gap(2).Children(func() {
				ui.Text(c, x.label).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
				small(c, x.text, p.Text2)
			})
		}
	})
}

func (a *App) consentDialog(c *ui.Context, p *palette, d *detailState, v *reachView) {
	t := v.shown()
	if !v.consent || t == nil || v.cap == nil {
		return
	}
	lines, sends := consentLines(t, v.cap, v.path)
	open := overlayDialog(c.Key("consent"), p, "Run in-cluster reachability test?", 600, func(panel ui.Element, done func()) {
		panel.Children(func() {
			ui.Column(c).Padding(20).Gap(14).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.TriangleAlert()).FontSize(18).TextColor(p.Warning)
					ui.Text(c, "Run in-cluster reachability test?").FontSize(16).FontWeight(600).TextColor(p.Text)
				})
				ui.Text(c, "This creates one short-lived, self-deleting Job per request, sending real pod-to-pod traffic from inside the cluster. Each Pod runs under the target namespace’s default ServiceAccount with no token mounted — not as you — and your cluster may inject sidecars into it.").
					FontSize(13).TextColor(p.Text2).Wrap()
				ui.Column(c).Padding(10, 12).Radius(6).Background(p.Well).Border(1, p.Border).Gap(2).Children(func() {
					for i, l := range lines {
						ui.Text(c.Key(i), l).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
					}
				})
				ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
					if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
						done()
					}
					if a.settingsButton(c.Key("confirm"), "Run test", setBrand, !sends) {
						done()
						a.runInCluster(d)
					}
				})
			})
		})
	})
	if !open {
		v.consent = false
	}
}
