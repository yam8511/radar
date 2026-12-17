package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// A Radar result as a card: what was read, and beside it what the agent says
// it shows (web/src/components/diagnose/EvidenceCard.tsx).

func evColor(p *palette, tone string) ui.Color {
	switch tone {
	case evError:
		return p.Error
	case evAlert:
		return p.Alert
	case evWarning:
		return p.Warning
	case evInfo:
		return p.Info
	case "ok":
		return p.Success
	}
	return p.Text3
}

var evIcons = map[string]func() *ui.SVG{
	"issue": lucide.CircleAlert, "startup": lucide.ShieldAlert, "crash": lucide.Bug, "resource": lucide.Boxes, "logs": lucide.ScrollText,
	"events": lucide.Clock3, "changes": lucide.FileClock, "dns": lucide.Network, "network": lucide.Network, "inventory": lucide.ListTree,
	"ranking": lucide.ChartColumn, "posture": lucide.ShieldCheck, "receipt": lucide.CircleCheck, "alerts": lucide.BellRing, "helm": lucide.Package,
	"permissions": lucide.KeyRound, "metrics": lucide.ChartLine, "topology": lucide.Network, "relationships": lucide.Network,
}

// linkable is whether the run's objects are in the cluster Radar shows now.
func (r *aiRunView) linkable() bool { return !r.dead() }

func evRoleColor(p *palette, role string) ui.Color {
	switch role {
	case "cause":
		return p.Error
	case "symptom":
		return p.Warning
	case "rules_out", "benign":
		return p.Success
	}
	return p.Text3
}

func smallTag(c *ui.Context, p *palette, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(11).FontWeight(500).TextColor(color.Mix(p.Text, 0.15)).Padding(1, 6).Radius(4).Background(color.Alpha(0.12)).SingleLine().MinWidth(0).Shrink(1)
}

// cardPlace is where a card stands, which decides what it repeats.
type cardPlace struct {
	inStory bool
	compact bool
	open    bool
}

func (a *App) evidenceCard(c *ui.Context, p *palette, r *aiRunView, o *evObservation, items []evItem, at cardPlace) {
	g := o.group
	key := "card:" + g.key()
	if o != g.latest || at.inStory {
		key += fmt.Sprintf(":%d:%v", o.rev, at.inStory)
	}
	open, set := r.opens[key]
	if !set {
		open = at.open
	}
	mine := itemsOn(items, o)
	lit := r.lit == g.key() && time.Now().Before(r.litUntil)
	if lit {
		c.After(time.Until(r.litUntil))
	}
	color := evColor(p, o.tone)
	card := ui.Column(c).Radius(8).Background(p.Surface).Border(1, cond(lit, p.Accent, p.Border)).Clip()
	if lit {
		card.Background(p.AccentMuted)
	}
	if r.jump == g.key() {
		top := card.LayoutBounds()
		if top.H > 0 && r.findingsTop.H > 0 {
			r.findings.Y = max(0, r.findings.Y+top.Y-r.findingsTop.Y-16)
			r.jump = ""
		}
		c.Invalidate()
	}
	card.Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(o.title).Row().Gap(10).Padding(10, 12).AlignItems(ui.Start).Justify(ui.Start).Cursor(ui.CursorPointer)
		if head.Hovered() {
			head.Background(p.Hover)
		}
		head.Children(func() {
			icon := evIcons[g.kind]
			if icon == nil {
				icon = lucide.FileText
			}
			ui.Box(c).PaddingY(2).Shrink(0).Children(func() { ui.Icon(c, icon()).FontSize(15).TextColor(color) })
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, o.title).FontSize(13).FontWeight(600).TextColor(p.Text).MaxLines(2).MinWidth(0).Shrink(1)
					var roles []string
					for _, it := range mine {
						if !slices.Contains(roles, it.Role) {
							roles = append(roles, it.Role)
							smallTag(c, p, evRoleLabel[it.Role], evRoleColor(p, it.Role))
						}
					}
				})
				if o.summary != "" {
					ui.Text(c, o.summary).FontSize(12).LineHeight(1.45).TextColor(p.Text2).MaxLines(2)
				}
				past := o.past
				switch {
				case past:
					setHint(c, p, "Previous observation · not confirmed by the latest check")
				case o != g.latest:
					setHint(c, p, fmt.Sprintf("Captured in turn %d · a later read has replaced it", o.src.turn+1))
				case o.src.turn > 0:
					setHint(c, p, fmt.Sprintf("Captured in turn %d", o.src.turn+1))
				}
			})
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3).Shrink(0)
		})
		if head.Clicked() {
			r.opens[key] = !open
		}
		var notes []func()
		for i, it := range mine {
			if it.Claim != "" && !at.inStory {
				notes = append(notes, func() { ui.Text(c.Key(i), it.Claim).FontSize(12).TextColor(p.Text2).Wrap().Selectable() })
			}
			if it.Gap != "" {
				notes = append(notes, func() { setHint(c, p, "Not shown: "+it.Gap) })
			}
			for _, h := range it.rules {
				notes = append(notes, func() { setHint(c, p, "Rules out: "+h) })
			}
		}
		if len(notes) > 0 {
			ui.Column(c.Key("notes")).Gap(3).Padding(0, 12, 10, 37).Children(func() {
				for _, n := range notes {
					n()
				}
			})
		}
		if open {
			ui.Column(c.Key("body")).Gap(8).Padding(10, 12, 12, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
				a.evBlocks(c, p, r, key, o.blocks, at.compact)
				ui.Row(c.Key("source")).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, joinParts(" · ", prettyTool(o.src.step.Tool), o.src.scope())).FontSize(11).TextColor(p.Text3).SingleLine().MinWidth(0).Shrink(1)
					if homeLink(c, "View result", 11, p.AccentText).Clicked() {
						r.payload = o.src.step
					}
				})
			})
		}
	})
}

func evRowKind(kind string) bool { return kind == "row" || kind == "event" || kind == "change" }

// evBlocks shows a card's body, the first rows of it until the rest are asked for.
func (a *App) evBlocks(c *ui.Context, p *palette, r *aiRunView, key string, blocks []evBlock, compact bool) {
	limit := cond(compact, 3, 8)
	all := r.opens[key+":all"]
	rows := 0
	for _, b := range blocks {
		if evRowKind(b.kind) {
			rows++
		}
	}
	if rows <= limit+1 {
		all = true
	}
	shown := 0
	for i := range blocks {
		b := &blocks[i]
		if evRowKind(b.kind) {
			// What names the resource in question is never among the rest.
			if !all && shown >= limit && !b.named {
				continue
			}
			shown++
		} else if b.kind == "head" && !all && shown >= limit {
			continue
		}
		a.evBlock(c.Key(i), p, r, fmt.Sprintf("%s:%d", key, i), b, compact)
	}
	if rows > limit+1 {
		ui.Row(c.Key("more")).Children(func() {
			if homeLink(c, cond(all, "Show fewer", fmt.Sprintf("Show all %d", rows)), 12, p.AccentText).Clicked() {
				r.opens[key+":all"] = !all
			}
		})
	}
}

func (a *App) evBlock(c *ui.Context, p *palette, r *aiRunView, key string, b *evBlock, compact bool) {
	switch b.kind {
	case "text":
		ui.Text(c, b.text).FontSize(12).LineHeight(1.5).TextColor(p.Text2).Wrap().Selectable()
	case "hint":
		setHint(c, p, b.text)
	case "warn":
		setWarn(c, p, b.text)
	case "error":
		ui.Text(c, b.text).FontSize(12).TextColor(p.Error).Wrap().Selectable()
	case "head":
		ui.Text(c, b.text).FontSize(11).FontWeight(600).TextColor(p.Text3)
	case "chips":
		ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
			for i, ch := range b.chips {
				if ch.text == "" {
					continue
				}
				if b.ref != nil && ch.text == namedPath(b.ref.Namespace, b.ref.Name) && r.linkable() {
					if homeLink(c, ch.text, 12, p.AccentText).Clicked() {
						a.openRef(b.ref.Kind, b.ref.Group, b.ref.Namespace, b.ref.Name)
					}
					continue
				}
				smallTag(c.Key(i), p, ch.text, cond(ch.tone == "", p.Text2, evColor(p, ch.tone)))
			}
		})
	case "facts":
		ui.Row(c).Gap(16).Wrap().Children(func() {
			for i, f := range b.facts {
				if f.value == "" {
					continue
				}
				ui.Column(c.Key(i)).Gap(1).Children(func() {
					ui.Text(c, f.label).FontSize(11).TextColor(p.Text3)
					ui.Text(c, f.value).FontSize(13).FontWeight(500).TextColor(cond(f.tone == "", p.Text, evColor(p, f.tone))).Selectable()
				})
			}
		})
	case "log":
		r.logBlock(c, p, key, b, compact)
	case "row":
		a.evRow(c, p, r, b)
	case "event":
		ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).MarginTop(6).Background(evColor(p, b.tone)).Shrink(0)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, b.text).FontSize(12).FontWeight(600).TextColor(p.Text)
					if b.count > 1 {
						ui.Text(c, fmt.Sprintf("×%d", b.count)).FontSize(11).TextColor(p.Text3)
					}
					ui.Box(c).Grow(1)
					evWhen(c, p, r, b.at)
				})
				ui.Text(c, b.detail).FontSize(12).TextColor(p.Text2).Wrap().Selectable()
			})
		})
	case "change":
		a.evChange(c, p, r, key, b)
	case "chart":
		evChart(c, p, b)
	}
}

// evWhen is a time as its age, or as it was for a run that is over.
func evWhen(c *ui.Context, p *palette, r *aiRunView, t time.Time) {
	if t.IsZero() {
		return
	}
	full := t.Local().Format("Jan 2, 2006, 15:04:05")
	s := full
	if !r.dead() {
		s = ago(t)
	}
	ui.Text(c, s).FontSize(11).TextColor(p.Text3).Shrink(0).Tooltip(full)
}

func (a *App) evRow(c *ui.Context, p *palette, r *aiRunView, b *evBlock) {
	row := ui.Row(c).Gap(8).AlignItems(ui.Start)
	if b.named {
		row.Padding(3, 6).Radius(4).Background(p.AccentMuted)
	}
	row.Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).MarginTop(6).Background(evColor(p, b.tone)).Shrink(0)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			if b.ref != nil && r.linkable() {
				ui.Row(c).Children(func() {
					if homeLink(c, b.text, 12, p.Text).Clicked() {
						a.openRef(b.ref.Kind, b.ref.Group, b.ref.Namespace, b.ref.Name)
					}
				})
			} else {
				ui.Text(c, b.text).FontSize(12).TextColor(p.Text).Wrap().Selectable()
			}
			if b.detail != "" {
				ui.Text(c, b.detail).FontSize(12).TextColor(p.Text3).Wrap().Selectable()
			}
		})
		if b.right != "" {
			ui.Text(c, b.right).FontSize(11).TextColor(p.Text3).Shrink(0)
		}
	})
}

func (r *aiRunView) logBlock(c *ui.Context, p *palette, key string, b *evBlock, compact bool) {
	limit := cond(compact, 2, 12)
	lines, all := b.lines, r.opens[key+":log"]
	if !all && len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			label := b.text
			if len(lines) < len(b.lines) {
				label += fmt.Sprintf(" · last %d of %d lines", len(lines), len(b.lines))
			}
			ui.Text(c, label).FontSize(11).TextColor(p.Text3).Grow(1).Basis(0).MinWidth(0).SingleLine()
			if len(b.lines) > limit {
				if homeLink(c, cond(all, "Show fewer", "Show all"), 11, p.AccentText).Clicked() {
					r.opens[key+":log"] = !all
				}
			}
			setCopy(c, strings.Join(b.lines, "\n"), "Copy")
		})
		ui.Scroll(c.Key("lines")).MaxHeight(320).Radius(6).Background(p.Well).Border(1, p.Border).Children(func() {
			ui.Text(c, strings.Join(lines, "\n")).Font(fontMono).FontSize(11).LineHeight(1.5).TextColor(p.Text2).Wrap().Selectable().Padding(8)
		})
	})
}

func (a *App) evChange(c *ui.Context, p *palette, r *aiRunView, key string, b *evBlock) {
	ch := b.change
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			kindChip(c, p, ch.Kind)
			path := namedPath(ch.Namespace, ch.Name)
			if r.linkable() && ch.ChangeType != "delete" {
				if homeLink(c, path, 12, p.Text).Clicked() {
					a.openRef(ch.Kind, apiGroup(ch.APIVersion), ch.Namespace, ch.Name)
				}
			} else {
				ui.Text(c, path).FontSize(12).TextColor(p.Text).SingleLine().MinWidth(0).Shrink(1)
			}
			ui.Text(c, words(ch.ChangeType)).FontSize(11).TextColor(p.Text3).Shrink(0)
			ui.Box(c).Grow(1)
			evWhen(c, p, r, b.at)
		})
		if ch.UpdatesInWindow > 1 {
			setHint(c, p, joinParts(", ", fmt.Sprintf("%d updates", ch.UpdatesInWindow), prefixed("first ", cond(ch.FirstUpdateAt == "", "", ago(parseTime(ch.FirstUpdateAt))))))
		}
		if ch.Summary != "" {
			setSmall(c, p, ch.Summary)
		}
		if v := ch.RunningPreviousValue; v != nil {
			setWarn(c, p, plural(v.Pods, "Pod likely still holds", "Pods likely still hold")+" the earlier value.")
		}
		if len(ch.ConsumedBy) > 0 || ch.ConsumedByWithheld != nil {
			s := strings.Join(ch.ConsumedBy, ", ")
			if ch.ConsumedByWithheld != nil {
				s = joinParts(" ", s, fmt.Sprintf("(%d more you cannot read)", ch.ConsumedByWithheld.Count))
			}
			setHint(c, p, "Referenced by "+s)
		}
		if len(ch.Fields) == 0 {
			return
		}
		diff, ok := into[eventDiff](map[string]any{"fields": ch.Fields})
		if !ok {
			return
		}
		r.fold(c, p, key+":diff", plural(len(ch.Fields), "changed field", "changed fields"), len(ch.Fields) <= 2, func() { a.diffView(c, p, &diff) })
	})
}

// --- Charts ---

func evValue(v float64, unit string) string {
	switch unit {
	case "bytes":
		return formatBytes(v)
	case "bytes/s":
		return formatBytes(v) + "/s"
	case "cores":
		return formatMillicores(int64(v*1000 + 0.5))
	}
	return trimFloat(v)
}

func evChart(c *ui.Context, p *palette, b *evBlock) {
	colors := []ui.Color{p.Info, p.Warning, p.Success, p.Error, p.Accent, p.Alert, p.Text3, p.Text2}
	series := slices.DeleteFunc(slices.Clone(b.series), func(s evSeries) bool { return len(s.points) == 0 })
	if len(series) == 0 {
		setHint(c, p, "No samples.")
		return
	}
	var values []float64
	from, to := series[0].points[0].at, series[0].points[0].at
	for _, s := range series {
		for _, pt := range s.points {
			values = append(values, pt.v)
			if pt.at.Before(from) {
				from = pt.at
			}
			if pt.at.After(to) {
				to = pt.at
			}
		}
	}
	shown := series[:min(len(series), len(colors))]
	ui.Column(c).Gap(6).Children(func() {
		if to.After(from) {
			lo, hi := chart.Extent(values...)
			lo = min(lo, 0)
			if hi <= lo {
				hi = lo + 1
			}
			x, y := chart.NewTime(from, to), chart.NewLinear(lo, hi).Nice(3)
			yTicks := y.Ticks(3)
			for i := range yTicks {
				yTicks[i].Label = evValue(yTicks[i].Value, b.unit)
			}
			chart.Plot(c, chart.Axes{Left: yTicks, Bottom: x.Ticks(4), Label: func(_ chart.Side, t chart.Tick) {
				ui.Text(c, t.Label).NoWrap().FontSize(11).TextColor(p.Text3)
			}}, func(area ui.Element) {
				area.Draw(func(pt *ui.Painter, rect ui.Rect) {
					for _, t := range yTicks {
						pt.Line(rect.X, chart.Y(rect, t.At), rect.X+rect.W, chart.Y(rect, t.At), 1, p.BorderSubtle)
					}
					for i, s := range shown {
						xs, ys := make([]float32, len(s.points)), make([]float32, len(s.points))
						for j, q := range s.points {
							xs[j], ys[j] = x.At(q.at), y.At(q.v)
						}
						if len(xs) > 1 {
							pt.StrokePath(chart.Line(rect, xs, ys, chart.CurveLinear), 1.5, colors[i])
						}
					}
				})
			}).Label("Chart").Height(140).Gap(6)
		}
		for i, s := range shown {
			lo, hi := s.points[0].v, s.points[0].v
			for _, q := range s.points {
				lo, hi = min(lo, q.v), max(hi, q.v)
			}
			last := s.points[len(s.points)-1].v
			ui.Row(c.Key(i)).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(12, 2).Background(colors[i]).Shrink(0)
				ui.Text(c, orDefault(s.name, "value")).FontSize(11).TextColor(p.Text2).TruncateMiddle().Grow(1).Basis(0).MinWidth(0)
				text := evValue(last, b.unit)
				if len(s.points) > 1 {
					text += " now · " + evValue(lo, b.unit) + "–" + evValue(hi, b.unit)
				}
				ui.Text(c, text).FontSize(11).TextColor(p.Text3).Shrink(0)
			})
		}
		if n := len(series) - len(shown); n > 0 {
			setHint(c, p, fmt.Sprintf("%d more series are in the original result.", n))
		}
	})
}
