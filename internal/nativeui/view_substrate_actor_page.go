package nativeui

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

var subActorTabs = []string{"overview", "snapshots", "logs", "egress", "spec"}

// subActorPage is an actor's page: where it lives and how it stands, then its
// tabs.
func (a *App) subActorPage(c *ui.Context, _ *theme.Tokens, ref substrate.Ref) {
	p, o := a.pal(), a.subActorState().actor(ref)
	a.subActorPoll(c, o)
	d := subActorNow(&o.read)
	route := &a.substrate.route

	ui.Column(c.Key("head")).Padding(14, 20, 10, 20).Gap(6).Shrink(0).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			link := func(key, label string, open func()) {
				l := ui.Text(c.Key(key), label).FontSize(14).TextColor(p.Text3).SingleLine().Shrink(0).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label)
				if l.Hovered() {
					l.TextColor(p.Text).Underline().UnderlineOffset(2)
				}
				if l.Clicked() {
					open()
				}
				ui.Text(c.Key(key+"/"), "/").FontSize(14).TextColor(p.Text3)
			}
			a.kaObjReturnLink(c, p)
			ui.Icon(c, lucide.Bot()).FontSize(14).TextColor(p.Text3).Shrink(0)
			link("home", "Agent Substrate", func() { a.subGo(subOverview, nil) })
			link("list", "Actors", func() { a.subShowActors(nil) })
			ui.Text(c.Key("name"), ref.Name).Font(fontMono).FontSize(18).FontWeight(600).TextColor(p.Text).SingleLine().Grow(1).Basis(0).MinWidth(0).Tooltip(ref.Name).Selectable()
			if a.iconButton(c.Key("refresh"), lucide.RefreshCw(), "Refresh", ui.Color{}) {
				clear(o.due)
				o.preview.key, o.full.key = "", ""
			}
		})
		ui.Row(c.Key("status")).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if d != nil {
				subActorBadge(c, d.Actor.State, d.Row.WorkerImpact, d.Actor.UpdateTime)
			}
			subActorAtespace(c.Key("atespace"), p, ref.Atespace, 14)
		})
	})
	snapshots := ""
	if d != nil && len(d.Actor.Snapshots) > 0 {
		snapshots = fmt.Sprint(len(d.Actor.Snapshots))
	}
	at := max(0, slices.Index(subActorTabs, route.tab))
	ui.Column(c.Key("tabs")).Padding(0, 12).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		if a.webTabs(c, []webTab{
			{label: "Overview", icon: lucide.LayoutDashboard}, {label: "Snapshots", icon: lucide.Camera, count: snapshots},
			{label: "Logs", icon: lucide.ScrollText}, {label: "Egress", icon: lucide.Globe}, {label: "Spec", icon: lucide.FileCode},
		}, &at) {
			route.tab = subActorTabs[at]
		}
	})
	switch {
	case d == nil && o.read.err == nil:
		pgScreenLoading(c.Key("loading"), p, "Loading "+ref.Name+"…")
		return
	case d == nil:
		a.subActorFailed(c.Key("failed"), p, ref, o.read.err, "Go to Actors", func() { a.subShowActors(nil) })
		return
	}
	// Each tab scrolls from its own top.
	ui.Scroll(c.Key("body:" + subActorTabs[at])).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Column(c).Padding(16, 24).Gap(16).FillWidth().MaxWidth(1024).MinWidth(0).Children(func() {
				pgScreenStale(c, p, o.read.err, true, o.read.at)
				tab := func(id string) func() { return func() { route.tab = id } }
				switch subActorTabs[at] {
				case "snapshots":
					a.subActorSnapshots(c, p, d)
				case "logs":
					a.subActorLogsTab(c, p, o, d)
				case "egress":
					a.subActorEgressTab(c, p, d)
				case "spec":
					a.subActorSpec(c, p, o, d)
				default:
					a.subActorOverview(c, p, o, d, true, nil, tab)
				}
			})
		})
	})
}

func subActorAtespace(c *ui.Context, p *palette, name string, size float32) {
	ui.RichText(c, ui.Span{Text: "Atespace: ", Color: p.Text3}, ui.Span{Text: name, Font: fontMono, Color: p.Text}).FontSize(size).
		Tooltip("Substrate’s own scope for actors and templates; not a Kubernetes namespace.")
}

func (a *App) subActorFailed(c *ui.Context, p *palette, ref substrate.Ref, err error, label string, back func()) {
	title, detail := subActorFailure(ref, err)
	ui.Column(c).Grow(1).Center().Padding(24).Children(func() {
		ui.Column(c).MaxWidth(448).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
			ui.Icon(c, lucide.Bot()).FontSize(36).TextColor(p.Text3.Alpha(0.5))
			ui.Text(c, title).FontSize(18).FontWeight(500).TextColor(p.Text).MarginTop(8).TextAlign(ui.Center).Wrap().MinWidth(0)
			ui.Text(c, detail).FontSize(14).TextColor(p.Text2).TextAlign(ui.Center).Wrap().MinWidth(0).Selectable()
			ui.Row(c).MarginTop(12).Children(func() {
				if a.settingsButton(c, label, setSecondary, false) {
					back()
				}
			})
		})
	})
}

// subActorDrawerView is an actor beside its list: the same Overview, with ways
// into the page's tabs.
func (a *App) subActorDrawerView(c *ui.Context, _ *theme.Tokens, ref substrate.Ref) {
	p, o := a.pal(), a.subActorState().actor(ref)
	a.subActorPoll(c, o)
	d := subActorNow(&o.read)
	shut := func() { a.subActorDrawer(nil) }
	if c.Shortcut(0, ui.KeyEscape) {
		shut()
	}
	ui.Row(c.Key("head")).Gap(12).Padding(12, 12, 12, 16).AlignItems(ui.Start).Shrink(0).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Column(c).Gap(3).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
			if d != nil {
				subActorBadge(c, d.Actor.State, d.Row.WorkerImpact, d.Actor.UpdateTime)
			}
			ui.Text(c.Key("name"), ref.Name).Font(fontMono).FontSize(16).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0).MaxWidthPercent(100).Tooltip(ref.Name)
			subActorAtespace(c.Key("atespace"), p, ref.Atespace, 12)
		})
		if a.iconButton(c.Key("close"), lucide.X(), "Close (Esc)", ui.Color{}) {
			shut()
		}
	})
	switch {
	case d == nil && o.read.err == nil:
		pgScreenLoading(c.Key("loading"), p, "Loading "+ref.Name+"…")
		return
	case d == nil:
		a.subActorFailed(c.Key("failed"), p, ref, o.read.err, "Close", shut)
		return
	}
	open := func(tab string) func() { return func() { a.subOpenActor(ref, tab) } }
	cnpgScroll(c.Key("body"), func() {
		pgScreenStale(c, p, o.read.err, true, o.read.at)
		a.subActorOverview(c, p, o, d, false, func(c *ui.Context) {
			ui.Row(c).Gap(8).Wrap().MinWidth(0).Children(func() {
				for _, b := range []struct {
					label, tab string
					icon       func() *ui.SVG
				}{{"Open actor", "", lucide.Maximize2}, {"Snapshots", "snapshots", lucide.Camera}, {"Logs", "logs", lucide.ScrollText}} {
					if subActorButton(c.Key(b.label), p, b.icon(), b.label) {
						open(b.tab)()
					}
				}
			})
		}, open)
	})
}

func subActorButton(c *ui.Context, p *palette, icon *ui.SVG, label string) bool {
	b := ui.ButtonBase(c).Label(label).Row().Gap(6).Padding(5, 10).Radius(6).AlignItems(ui.Center).Shrink(0).Border(1, p.Border).Cursor(ui.CursorPointer)
	b.Background(cond(b.Hovered(), p.Hover, p.Surface))
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(p.Text2)
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine()
	})
	return b.Clicked()
}

// ---- Shared pieces

// subActorTo links a subject, by its own name unless label gives another.
func (a *App) subActorTo(s substrate.Subject, label string) pgHARun {
	r := pgDo(orDefault(label, subSubjectLabel(s, 0)), func() { a.subOpenSubject(s) })
	r.Mono = true
	return r
}

func (a *App) subActorNode(name string) pgHARun {
	return a.subActorTo(substrate.Subject{Kind: substrate.SubjectNode, Name: name}, "")
}

func (a *App) subActorTemplate(ref substrate.Ref) pgHARun {
	return a.subActorTo(substrate.Subject{Kind: substrate.SubjectActorTemplate, Atespace: ref.Atespace, Name: ref.Name}, "")
}

// subActorValue is a value with its dot, a link to where it is told in full,
// and the source it comes from.
type subActorValue struct {
	level    health.Level
	text     string
	link     *pgHARun // in place of text
	source   pgHALine
	more     string
	openMore func()
}

func (a *App) subActorValue(c *ui.Context, p *palette, v subActorValue) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		subDot(c, p, v.level).MarginTop(6)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).GapX(8).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(func() {
				if v.link != nil {
					ui.Box(c.Key("link")).MinWidth(0).Children(func() { a.pgHADrawLine(c, p, pgLine(*v.link)) })
				} else {
					ui.Text(c.Key("text"), v.text).FontSize(13).LineHeight(1.45).TextColor(cond(v.level == health.LevelHealthy, p.Text, sandboxInk(p, v.level))).Wrap().MinWidth(0).Selectable()
				}
				if v.openMore != nil && vlScreenLink(c.Key("more"), p, v.more+" →", 12).Shrink(0).Clicked() {
					v.openMore()
				}
			})
			if len(v.source.Runs) > 0 {
				v.source.Small = true
				a.pgHADrawLine(c.Key("source"), p, v.source)
			}
		})
	})
}

// subActorFold is a fold of the open actor, closed until the reader opens it.
func subActorFold(c *ui.Context, p *palette, o *subActorOpen, key, title, summary string, body func()) {
	open := o.open[key]
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c.Key("title")).Label(title).Row().Gap(6).AlignItems(ui.Center).AlignSelf(ui.Start).MinWidth(0).Cursor(ui.CursorPointer)
		b.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(13).TextColor(p.Text3).Shrink(0)
			t := ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(p.Text2).SingleLine()
			if b.Hovered() {
				t.TextColor(p.Text)
			}
			if summary != "" && !open {
				small(c, summary, p.Text3)
			}
		})
		if b.Clicked() {
			o.open[key] = !open
		}
		if open {
			ui.Column(c.Key("body")).Gap(6).MinWidth(0).Children(body)
		}
	})
}

// ---- Snapshots

func (a *App) subActorSnapshots(c *ui.Context, p *palette, d *subActorDetail) {
	rows := slices.Clone(d.Actor.Snapshots)
	slices.SortStableFunc(rows, func(x, y substrate.Snapshot) int { return int(y.Generation) - int(x.Generation) })
	row := &d.Row
	text, level, node := "Fresh boot", health.LevelNeutral, ""
	if row.ResumeGeneration != 0 {
		text = fmt.Sprintf("Generation %d", row.ResumeGeneration)
		if i := slices.IndexFunc(rows, func(s substrate.Snapshot) bool { return s.Generation == row.ResumeGeneration }); i >= 0 {
			label, _, l := subActorKept(&rows[i])
			text += " · " + subFidelityLabel(rows[i].Fidelity) + " · " + label
			level, node = l, rows[i].Locality
		}
	}
	facts := []pgHARow{
		{Label: "Generation", Draw: func(c *ui.Context) {
			a.subActorValue(c, p, subActorValue{level: level, text: text, source: pgNote("Substrate’s recorded resume choice on the current template")})
		}},
		pgRow("What returns", pgLine(pgTxt(subResumeConditionSentence(row.Resume.With, row.Resume.Condition)))),
	}
	if node != "" {
		facts = append(facts, pgRow("Recorded locality", pgLine(a.subActorNode(node))))
	}
	a.pgHABlocks(c.Key("source"), p, true, []pgHABlock{{Title: "Resume source", Rows: facts}})

	note := "Newest recorded generation first."
	if n := subActorUnlisted(rows); n > 0 {
		note += " Substrate’s record of an actor lists only its active and in-progress generations, so " + cond(n == 1, "1 earlier generation is", fmt.Sprintf("%d earlier generations are", n)) + " not listed."
	}
	cols := []pgScreenCol{{title: "Generation", width: 104}, {title: "Holds", share: 1}, {title: "Where it is kept", width: 270}, {title: "Taken by", width: 104}, {title: "Sandbox class", width: 130}}
	out := make([]pgScreenRow, len(rows))
	for i := range rows {
		s := &rows[i]
		out[i] = pgScreenRow{key: fmt.Sprint(s.Generation), cells: []func(){
			func() { mono(c, fmt.Sprint(s.Generation), p.Text).FontSize(13) },
			func() { pgScreenText(c, subFidelityLabel(s.Fidelity), p.Text).FontSize(13) },
			func() {
				label, detail, level := subActorKept(s)
				pgScreenText(c, label, cond(level == health.LevelHealthy, p.Text, sandboxInk(p, level))).FontSize(13)
				pgScreenSub(c, p, detail)
				if s.Locality != "" {
					a.pgHADrawLine(c.Key("node"), p, pgLine(a.subActorNode(s.Locality)))
				}
			},
			func() {
				switch s.Owner {
				case "tag":
					pgScreenText(c, "a tag", p.Text).FontSize(13).Tooltip("A tag’s copy, such as the template’s golden snapshot.")
				case "actor":
					pgScreenText(c, "this actor", p.Text).FontSize(13)
				default:
					pgScreenText(c, "unknown", p.Text3).FontSize(13)
				}
			},
			func() {
				if s.SandboxClass == "" {
					pgScreenText(c, "unknown", p.Text3).FontSize(13)
					return
				}
				mono(c, s.SandboxClass, p.Text).FontSize(12.5)
			},
		}}
	}
	ui.Column(c.Key("list")).Gap(6).MinWidth(0).Children(func() {
		ui.Text(c.Key("title"), "Snapshots").FontSize(14).FontWeight(600).TextColor(p.Text)
		smallLines(c.Key("note"), note, p.Text3)
		pgScreenSection(c.Key("rows"), p, "", "No snapshots yet: the actor has not suspended, so it would boot fresh.", "", 760, cols, out)
	})
}

// ---- Logs

func (a *App) subActorLogsTab(c *ui.Context, p *palette, o *subActorOpen, d *subActorDetail) {
	source := subActorSources[o.source].value
	container := o.container
	if source == "lifecycle" || source == "worker" {
		container = ""
	}
	a.subActorPollLogs(c, o, &o.full, "full", &d.Actor, source, container, subActorTail)
	r := &o.full
	logs := subActorNow(&r.pgScreenRead)
	if logs == nil || !logs.available() {
		title := cond(logs == nil && r.err == nil, "Worker logs", "Worker logs unavailable")
		cnpgCard(c.Key("card"), p, title, nil, func() { a.subActorLogBody(c, p, o, d, r, false, false) })
		return
	}
	ui.Row(c.Key("bar")).GapX(12).GapY(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		labels := make([]string, len(subActorSources))
		for i, s := range subActorSources {
			labels[i] = s.label
		}
		ui.ScrollHorizontal(c.Key("source")).MaxWidthPercent(100).MinWidth(0).Children(func() { a.segments(c, labels, nil, &o.source) })
		if d.Template != nil && len(d.Template.Containers) > 1 && (source == "all" || source == "containers") {
			opts := []field.SelectOption{{Label: "every container"}}
			for _, n := range d.Template.Containers {
				opts = append(opts, field.SelectOption{Value: n, Label: n})
			}
			ui.Row(c.Key("container")).Gap(8).AlignItems(ui.Center).Children(func() {
				small(c, "Container", p.Text2)
				ui.Box(c).Width(180).Children(func() {
					field.Select(c, &o.container, field.SelectProps{Options: opts, Size: theme.Small}).Label("Container").FillWidth()
				})
			})
		}
		if logs.Origin == "worker" && !r.at.IsZero() {
			ui.Row(c.Key("live")).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				subDot(c, p, health.LevelHealthy)
				smallLines(c, "Live: re-read while this tab is open, newest at the bottom · read "+subRelativeTime(r.at, time.Now()), p.Text2).Tooltip(subLocalTime(r.at))
			})
		}
	})
	// The server weighs a memory-limit kill on every source, so a view that
	// leaves out the worker's records still knows of one.
	hidden := logs.MemoryKill != nil && subActorHidesWorker(source, container)
	if hidden {
		kill, tie := logs.MemoryKill, ""
		if d.Actor.State == substrate.StateCrashed && d.Actor.Crash != nil {
			tie = subKillTiming(kill.Time, d.Actor.Crash.Time)
		}
		what := " attempt whose tie to the crash is unconfirmed"
		if kill.Current {
			what = ", " + orDefault(tie, "tied to this crash")
		}
		l := pgLine(pgDim("This view hides the worker’s record of a memory-limit kill"+what+". "), pgDo("Show all sources", func() { o.source, o.container = 0, "" }))
		l.Small = true
		a.pgHADrawLine(c.Key("hidden"), p, l)
	}
	a.subActorLogBody(c.Key("lines"), p, o, d, r, false, hidden)
}

// subActorLogBody is the lines with where they come from, or what is missing
// and how to look further.
func (a *App) subActorLogBody(c *ui.Context, p *palette, o *subActorOpen, d *subActorDetail, r *subActorLogRead, compact, killAbove bool) {
	logs := subActorNow(&r.pgScreenRead)
	quiet := func(text string) { ui.Text(c, text).FontSize(13).TextColor(p.Text3).Wrap().MinWidth(0).Selectable() }
	switch {
	case logs == nil && r.err != nil:
		quiet("Radar couldn’t read the log: " + strings.TrimSuffix(subActorMessage(r.err), ".") + ".")
		return
	case logs == nil:
		quiet("Reading the worker Pod’s log…")
		return
	}
	now, actor := time.Now(), &d.Actor
	var crashed time.Time
	if actor.State == substrate.StateCrashed && actor.Crash != nil {
		crashed = actor.Crash.Time
	}
	ago := func(t time.Time) pgHARun {
		return pgHARun{Text: subRelativeTime(t, now), Shade: shadeDim, Tip: subLocalTime(t)}
	}
	note := func(key string, runs ...pgHARun) {
		a.pgHADrawLine(c.Key(key), p, pgHALine{Small: true, Runs: runs})
	}
	monoDim := func(s string) pgHARun { return pgHARun{Text: s, Shade: shadeDim, Mono: true} }
	cut := ""
	if logs.truncated() {
		cut = "The byte limit cut off the newest lines in " + cond(logs.Origin == "worker", "the worker Pod log", "one or more worker Pod logs") + "."
	}
	ui.Column(c.Key("log")).Gap(6).MinWidth(0).Children(func() {
		pgScreenStale(c, p, r.err, true, r.at)
		if len(logs.Lines) == 0 {
			none := logs.ReasonCode == "noMatch" || logs.Origin == "worker" && logs.ReasonCode == ""
			runs := []pgHARun{pgDim(cond(none, "No matching log lines.", ""))}
			if !none {
				runs = []pgHARun{pgDim(subActorLogGap(logs, actor.State))}
				if !crashed.IsZero() {
					runs = append(runs, pgDim(" It crashed "), ago(crashed), pgDim("."))
				}
			}
			a.pgHADrawLine(c.Key("gap"), p, pgLine(runs...))
			if none && logs.Origin == "lastNode" {
				note("where", pgDim("Radar searched worker Pods on "+logs.Node+", the node where the actor last ran."+cond(logs.Partial, " Some worker Pod logs there could not be searched.", "")))
			}
			if cut != "" {
				note("cut", pgFaint(cut))
			} else if none && logs.WindowFull {
				note("window", pgFaint("Radar scanned the newest lines. Older lines may exist outside that window."))
			}
			if compact {
				return
			}
			if !none || logs.Origin == "lastNode" || logs.MorePods > 0 || slices.ContainsFunc(logs.Searched, func(s subActorSearchedPod) bool { return s.Outcome != "read" }) {
				a.subActorSearchedPods(c.Key("searched"), p, logs)
			}
			if !none || logs.WindowFull || logs.Origin == "lastNode" {
				runs := []pgHARun{pgDim("To find its lines in your log backend, search for its attributes")}
				if !crashed.IsZero() {
					runs = append(runs, pgDim(" around "), monoDim(subLocalTime(crashed)), pgDim(" (local time)"))
				}
				note("handoff", append(runs, pgDim(":"))...)
				sbObjCommand(c.Key("query"), p, subActorLogQuery(o.ref))
			}
			return
		}
		var pods []string
		for _, l := range logs.Lines {
			if key := l.Namespace + "/" + l.Pod; !slices.Contains(pods, key) {
				pods = append(pods, key)
			}
		}
		if logs.Origin == "worker" && logs.Worker != nil && !compact {
			note("from", pgDim("From its current worker Pod "), monoDim(logs.Worker.Namespace+"/"+logs.Worker.Pod), pgDim("."))
		}
		if logs.Origin == "lastNode" {
			from := pgDim(fmt.Sprintf("%d worker Pods", len(pods)))
			if len(pods) == 1 {
				from = monoDim(pods[0])
			}
			runs := []pgHARun{pgDim("Candidates from "), from, pgDim(" on "), monoDim(logs.Node), pgDim(", the node it last ran on")}
			if !crashed.IsZero() {
				runs = append(runs, pgDim(", before it crashed "), ago(crashed))
			}
			note("from", append(runs, pgDim(": Substrate doesn’t record which Pod it ran in"+cond(len(pods) > 1, ", so each line names its Pod", "")+"."))...)
		}
		mark, label := -1, ""
		kill := logs.MemoryKill
		if kill != nil {
			mark = subActorKillLine(logs.Lines, kill)
			label = subKillLineLabel(kill.Time, kill.Current, crashed)
		}
		if kill != nil && !compact && !killAbove {
			// The cause in full is the Overview's; one line points at the line.
			var runs []pgHARun
			if kill.Current {
				tie := subKillTiming(kill.Time, crashed)
				runs = append(runs, pgDim(cond(mark >= 0, "Marked below: the worker’s memory-limit kill", "The worker’s log records a memory-limit kill")+cond(tie != "", ", "+tie, "")+"."))
			} else {
				runs = append(runs, pgDim("A memory-limit kill attempt was recorded"))
				if !kill.Time.IsZero() {
					runs = append(runs, pgDim(" "), ago(kill.Time))
				}
				runs = append(runs, pgDim(" in "+kill.Namespace+"/"+kill.Pod+"."+cond(actor.State == substrate.StateCrashed, " Substrate’s crash cause is reported separately.", "")))
			}
			if mark >= 0 {
				runs = append(runs, pgDim("  "), pgDo("Jump to line", func() { o.jump = true }))
			}
			a.pgHADrawLine(c.Key("kill"), p, pgLine(runs...))
		}
		if logs.Partial {
			note("partial", pgDim("Some worker Pod logs on this node could not be searched."))
		}
		if !compact && (logs.Partial || cut != "" && logs.Origin == "lastNode") {
			a.subActorSearchedPods(c.Key("searched"), p, logs)
		}
		subActorLogLines(c.Key("lines"), p, o, r, logs.Lines, logs.Origin == "lastNode" && len(pods) > 1, mark, kill != nil && kill.Current, label)
		if cut != "" {
			note("cut", pgFaint(cut))
		} else if logs.WindowFull {
			note("window", pgFaint("Radar reached its log read limit. More lines may exist outside this window."))
		}
	})
}

func (a *App) subActorSearchedPods(c *ui.Context, p *palette, logs *subActorLogs) {
	ui.Column(c).Gap(2).MinWidth(0).Children(func() {
		for i := range logs.Searched {
			s := &logs.Searched[i]
			a.pgHADrawLine(c.Key(i), p, pgHALine{Small: true, Runs: []pgHARun{{Text: s.Namespace + "/" + s.Pod, Shade: shadeFaint, Mono: true}, pgFaint(": " + subActorSearched(s))}})
		}
		if n := logs.MorePods; n > 0 {
			smallLines(c.Key("more"), fmt.Sprintf("%d more worker %s left unsearched", n, cond(n == 1, "Pod", "Pods")), p.Text3)
		}
	})
}

// subActorLogLines opens at the newest line and follows new ones, unless the
// reader has scrolled up to read.
func subActorLogLines(c *ui.Context, p *palette, o *subActorOpen, r *subActorLogRead, lines []subActorLogLine, showPod bool, mark int, current bool, label string) {
	if r.scroll.Y >= r.scroll.MaxY && !o.jump {
		r.scroll.Y = math.MaxFloat32
	}
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0).Children(func() {
		ui.Scroll(c).TrackScroll(&r.scroll).MaxHeight(448).Children(func() {
			ui.Column(c).Padding(8, 12).MinWidth(0).Children(func() {
				for i := range lines {
					l := &lines[i]
					var spans []ui.Span
					faint := func(s string) { spans = append(spans, ui.Span{Text: s + " ", Color: p.Text3}) }
					if !l.Time.IsZero() {
						faint(l.Time.Local().Format("15:04:05"))
					}
					if showPod && l.Pod != "" {
						faint(l.Namespace + "/" + l.Pod)
					}
					faint(cond(l.Kind == substrate.LogKindContainer, orDefault(l.Container, "container"), l.Kind))
					spans = append(spans, ui.Span{Text: orDefault(l.Message, l.Text), Color: p.Text})
					line := ui.Row(c.Key(i)).MinWidth(0)
					if i == mark {
						spans = append(spans, ui.Span{Text: "  " + label, Color: cond(current, p.Error, p.Text3), Weight: 500})
						if current {
							line.BorderWidth(0, 0, 0, 2).BorderColor(p.Error).PaddingLeft(6).MarginLeft(-8)
						}
						if o.jump {
							o.jump = false
							line.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter})
						}
					}
					line.Children(func() {
						ui.RichText(c, spans...).Font(fontMono).FontSize(12).LineHeight(1.6).Grow(1).Basis(0).MinWidth(0).Wrap().Selectable()
					})
				}
			})
		})
	})
}

// ---- Egress and Spec

func (a *App) subActorEgressTab(c *ui.Context, p *palette, d *subActorDetail) {
	e := &d.Egress
	text, level := subActorEgressText(d)
	if e.State == "set" && e.Rules > 0 {
		text = subActorRules(e.Rules)
	}
	cnpgCard(c.Key("egress"), p, "Outbound policy", nil, func() {
		a.subActorValue(c.Key("value"), p, subActorValue{level: level, text: text, source: pgNote("Actor egress policy from Substrate")})
		if e.State != "set" || len(e.Destinations) == 0 {
			return
		}
		small(c.Key("title"), "Destinations from policy", p.Text3).MarginTop(4)
		ui.Row(c.Key("list")).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			for _, s := range e.Destinations {
				webBadge(c.Key(s), s, ToneNeutral).Shrink(1).MinWidth(0)
			}
			if e.More > 0 {
				small(c.Key("more"), fmt.Sprintf("and %d more", e.More), p.Text3)
			}
		})
	})
}

func (a *App) subActorSpec(c *ui.Context, p *palette, o *subActorOpen, d *subActorDetail) {
	t := d.Template
	selector := func(m map[string]string) pgHALine {
		if len(m) == 0 {
			return pgLine(pgDim("none"))
		}
		return pgLine(pgMono(strings.Join(pairs(m), ", ")))
	}
	config := []pgHARow{pgRow("Template", pgLine(a.subActorTemplate(d.Actor.Template)))}
	placed := pgRow("Template’s selector", pgLine(pgFaint("unknown: templates were not read")))
	if t == nil {
		config = append(config, pgRow("Configuration", pgLine(pgFaint("Substrate’s templates were not read."))))
	} else {
		placed.Lines[0] = selector(t.WorkerSelector)
		cpu, memory, containers, stored := "", "", pgLine(pgFaint("not listed")), pgLine(pgTxt("the API server’s default location"))
		if t.CPUMillicores != 0 {
			cpu = subCPU(t.CPUMillicores)
		}
		if t.MemoryBytes != 0 {
			memory = subBytes(t.MemoryBytes)
		}
		if len(t.Containers) > 0 {
			containers = pgLine(pgMono(strings.Join(t.Containers, ", ")))
		}
		if t.StorageLocation != "" {
			stored = pgLine(pgMono(t.StorageLocation))
		}
		config = append(config, pgRow("CPU", pgOr(cpu, "not set")), pgRow("Memory", pgOr(memory, "not set")), pgRow("Containers", containers),
			pgRow("Snapshots up to", pgLine(pgTxt(subFidelityLabel(t.PreferredFidelity)))), pgRow("Stored in", stored))
	}
	pools := pgHARow{Label: "Pools matching both", Draw: func(c *ui.Context) {
		switch {
		case d.MatchingPools == nil:
			tip := ""
			if !d.MatchingPoolsComplete {
				tip = "None of the pools Radar could read matches; others may."
			}
			a.pgHADrawLine(c.Key("unknown"), p, pgLine(pgHARun{Text: "unknown", Shade: shadeFaint, Tip: tip}))
		case len(d.MatchingPools) == 0:
			ui.Text(c.Key("none"), "none").FontSize(13).FontWeight(500).TextColor(p.Text)
		default:
			if !d.MatchingPoolsComplete {
				ui.Text(c.Key("least"), "At least these pools match").FontSize(13).TextColor(p.Text)
			}
			a.subTplPoolChips(c.Key("pools"), p, d.MatchingPools, a.subActorWorkspace())
		}
		smallLines(c.Key("note"), "Matching labels, not a promise it fits: CPU, memory and its snapshot’s runtime decide that.", p.Text3)
	}}
	a.pgHABlocks(c.Key("facts"), p, true, []pgHABlock{
		{Title: "Template configuration", Rows: config},
		{Title: "Placement rules", Rows: []pgHARow{pgRow("Actor’s own selector", selector(d.Actor.WorkerSelector)), placed, pools}},
	})
	cnpgCard(c.Key("raw"), p, "", nil, func() {
		subActorFold(c, p, o, "raw", "Raw actor JSON", "Substrate API record", func() {
			raw, err := json.MarshalIndent(d.Actor, "", "  ")
			if err != nil {
				smallLines(c, err.Error(), p.Text3)
				return
			}
			ui.Row(c.Key("copy")).Justify(ui.End).Children(func() { setCopy(c, string(raw), "Copy") })
			ui.Scroll(c.Key("json")).TrackScroll(&o.jsonScroll).MaxHeight(512).Children(func() { previewBlock(c, p, string(raw)) })
		})
	})
}
