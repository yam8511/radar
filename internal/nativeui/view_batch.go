package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The page of a kind that runs things, as the web UI lays it out
// (web/src/components/execution/BatchExecutionView.tsx).

func (a *App) batchPage(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	v := d.batch
	if v == nil {
		v = &batchView{}
	}
	members := d.item.Kind == "JobSet"
	if !v.runs.ok && !members {
		a.objectScroll(c, func() {
			a.objectFactsStart(c, tk, d)
			if v.runs.err != nil {
				batchNote(c, p, "Run history unavailable", v.runs.err.Error())
				return
			}
			ui.Column(c).Padding(40).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		})
		return
	}
	ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		if parentKind(d.item.Kind) && !members {
			a.runRail(c.Key("rail"), p, d, v)
		}
		ui.Column(c.Key("main")).Grow(1).Basis(0).MinWidth(0).Children(func() {
			a.objectScroll(c, func() { a.batchMain(c, tk, p, d, v) })
		})
	})
}

func batchNote(c *ui.Context, p *palette, title, text string) {
	ui.Column(c).Padding(16).Gap(4).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text)
		if text != "" {
			setHint(c, p, text)
		}
	})
}

func (a *App) runRail(c *ui.Context, p *palette, d *detailState, v *batchView) {
	now := time.Now()
	kind, runs := d.item.Kind, v.runs.data.Runs
	n := countRuns(runs)
	ui.Column(c).Width(288).Shrink(0).Background(p.Surface).BorderWidth(0, 1, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Column(c).Padding(12).Gap(6).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			factLabel(c, p, cond(argoTemplateKind(kind), "Workflows using this definition", "Run history"))
			ui.Text(c, plural(len(runs), "retained run", "retained runs")).FontSize(14).FontWeight(600).TextColor(p.Text)
			var words []string
			for _, x := range []struct {
				n    int
				word string
			}{{n.running, "running"}, {n.failed, "failed"}, {n.succeeded, "succeeded"}} {
				if x.n > 0 {
					words = append(words, fmt.Sprintf("%d %s", x.n, x.word))
				}
			}
			if len(words) > 0 {
				small(c, strings.Join(words, " · "), p.Text2)
			}
			setHint(c, p, "Retained Kubernetes objects, not all-time history.")
			if keeps := runRetention(kind, d.read.Resource, n); keeps != "" {
				setSmall(c, p, keeps)
			}
			if len(runs) > 8 || n.failed > 0 {
				a.segmented(c.Key("filter"), []string{"All", "Active", "Failed"}, &v.filter, func(i int) { v.filter = i })
			}
			if len(runs) > 20 {
				field.Input(c.Key("search"), &v.search, field.InputProps{Placeholder: "Filter run names", Size: theme.Small}).Label("Filter run names").FillWidth()
			}
		})
		shown := v.shown()
		ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Padding(8).Gap(4).Children(func() {
				switch {
				case len(runs) == 0:
					title, text := emptyRuns(kind, d.read.Resource, now)
					batchNote(c, p, title, text)
				case len(shown) == 0:
					batchNote(c, p, "No runs match these filters", "Change the status filter or run-name search.")
				}
				chosen := runKey(v.current())
				for i := range shown {
					a.runRow(c.Key(runKey(&shown[i])), p, d, &shown[i], runKey(&shown[i]) == chosen, now)
				}
			})
		})
	})
}

func (a *App) runRow(c *ui.Context, p *palette, d *detailState, r *batchRun, chosen bool, now time.Time) {
	name := r.Name
	if d.item.Kind == "ClusterWorkflowTemplate" {
		name = r.Namespace + "/" + name
	}
	b := ui.ButtonBase(c).Label("Run " + name).Row().Gap(8).Padding(8).Radius(6).Justify(ui.Start).AlignItems(ui.Start).Cursor(ui.CursorPointer)
	if chosen {
		b.Background(p.Selection)
	} else if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle().Tooltip(name)
			when := "time unknown"
			if at := runBegan(r); at != "" {
				when = runAgo(at, now)
			}
			if t := runDuration(r, now); t != "" {
				when += " · " + t
			}
			ui.Text(c, when+" · "+runWork(r)).FontSize(11).TextColor(p.Text3).SingleLine()
		})
		webBadge(c, runPhaseText(r, true), batchTone(r.Phase)).Shrink(0)
	})
	if b.Clicked() {
		a.selectRun(d, runKey(r))
	}
}

func (a *App) batchMain(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState, v *batchView) {
	width, _ := c.Size()
	now := time.Now()
	members := d.item.Kind == "JobSet"
	r := v.current()
	var obj map[string]any // what the chosen run is
	if !parentKind(d.item.Kind) {
		obj = d.read.Resource
	} else if v.runFor == runKey(r) && v.run.ok {
		obj = v.run.data
	}
	var wf *wfModel
	if r != nil && r.Kind == "workflows" && obj != nil {
		wf = buildWorkflow(obj)
	}
	definition := d.read.Resource
	if v.template.ok {
		definition = effectiveDefinition(definition, v.template.data)
	}
	a.objectFactsStart(c, tk, d)
	a.kueueSection(c.Key("kueue"), d)
	if members {
		a.memberTable(c.Key("members"), p, d, v, now)
	}
	if v.run.err != nil && r != nil {
		batchNote(c, p, cond(members, "Selected Job unavailable", "Selected run unavailable"), v.run.err.Error())
	}
	activity := func() {
		if r == nil {
			return
		}
		var steps []runStep
		if r.Kind != "workflows" {
			steps = jobSteps(r, obj)
		} else if wf != nil {
			steps = wf.activity
		}
		a.runActivity(c.Key("activity"), p, d, r, steps, now)
	}
	left := func() {
		switch {
		case r != nil:
			a.runCard(c.Key("run"), p, d, v, r, obj, definition, wf, now)
		case v.missing():
			batchNote(c, p, "Selected Job is currently unavailable", "This Job is not currently retained. It may have been removed or be waiting for recreation. Your selection is preserved if it reappears; choose another shown Job to switch.")
		case members && !v.runs.ok:
		case members:
			batchNote(c, p, "No selected Job", "This JobSet has no readable child Jobs to inspect.")
		default:
			batchNote(c, p, "No selected run", "There are no retained "+childWord(d.item.Kind)+" to inspect.")
		}
		if members && r != nil {
			a.runPodsPanel(c.Key("pods"), p, v, r, now)
			activity()
		}
		if r != nil && r.Kind == "workflows" {
			a.executionPanel(c.Key("execution"), p, d, v, r, wf)
		}
	}
	right := func() {
		a.batchConfigPanel(c.Key("config"), p, d, v, definition, now)
		if !members {
			activity()
		}
		a.sourceSection(c, tk, d)
		a.objectFactsEnd(c, d)
	}
	if width < 1200 {
		left()
		right()
		return
	}
	ui.Row(c.Key("cards")).Gap(16).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("left")).Grow(17).Basis(0).MinWidth(0).Gap(16).Children(left)
		ui.Column(c.Key("right")).Grow(9).Basis(0).MinWidth(300).Gap(16).Children(right)
	})
}

// iconPanel is a panel with a heading line of its own.
func iconPanel(c *ui.Context, p *palette, icon *ui.SVG, title, detail string, body func()) {
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).Padding(12, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).FontSize(16).TextColor(p.Text2)
			}
			ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1)
			if detail != "" {
				small(c, detail, p.Text3)
			}
		})
		ui.Column(c).Padding(16).Gap(10).MinWidth(0).Children(body)
	})
}

// unfold is a line that opens what it names, remembered by path.
func (a *App) unfold(c *ui.Context, p *palette, d *detailState, path, title string, body func()) {
	open := d.open[path]
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c).Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(title)
		b.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
			ui.Text(c, title).FontSize(12).TextColor(p.Text2)
		})
		if b.Clicked() {
			d.flip(path)
		}
		if open {
			body()
		}
	})
}

func (d *detailState) flip(path string) {
	if d.open == nil {
		d.open = map[string]bool{}
	}
	d.open[path] = !d.open[path]
}

func (a *App) runCard(c *ui.Context, p *palette, d *detailState, v *batchView, r *batchRun, obj, definition map[string]any, wf *wfModel, now time.Time) {
	members := d.item.Kind == "JobSet"
	parent := parentKind(d.item.Kind)
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).Padding(12, 16).Gap(10).AlignItems(ui.Start).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Column(c).Gap(3).Grow(1).Basis(0).MinWidth(0).Children(func() {
				factLabel(c, p, cond(members, "Selected Job", "Selected run"))
				ref := Ref{Kind: cond(r.Kind == "workflows", "Workflow", "Job"), Group: r.Group, Namespace: r.Namespace, Name: r.Name}
				if parent {
					ui.Row(c).Children(func() { a.factLink(c, p, r.Name, ref, 16) })
				} else {
					ui.Text(c, r.Name).FontSize(16).FontWeight(600).TextColor(p.Text).SingleLine().TruncateMiddle()
				}
				bits := []string{ref.Kind}
				if r.StartedAt != "" {
					bits = append(bits, "started "+runAgo(r.StartedAt, now))
				}
				switch r.Trigger {
				case "manual":
					bits = append(bits, "manual trigger")
				case "event":
					bits = append(bits, "event triggered")
				}
				if r.ScheduledAt != "" {
					bits = append(bits, "scheduled "+runAgo(r.ScheduledAt, now))
				}
				small(c, strings.Join(bits, " · "), p.Text3)
			})
			if parent && r.Kind == "workflows" && obj != nil && v.run.err == nil {
				a.stopButton(c.Key("stop"), obj)
				shutdownBadge(c, obj)
			}
			if !parent && r.Kind == "jobs" && r.Phase == "Suspended" && d.kueue.managed(d.read.Resource) {
				webBadge(c, heldByKueue+cond(r.Deleting, " · deleting", ""), ToneNeutral)
			} else {
				webBadge(c, runPhaseText(r, false), batchTone(r.Phase))
			}
		})
		ui.Column(c).Padding(16).Gap(12).MinWidth(0).Children(func() {
			if members && !slices.ContainsFunc(v.runs.data.Runs, func(x batchRun) bool { return runKey(&x) == runKey(r) }) {
				setHint(c, p, "Selected Job is outside the current filter or shown window.")
			}
			a.factPairs(c, p, runFacts(r, obj, wf, d.item.Kind, now))
			if ix := memberIndexes(r.JobSet); len(ix) > 0 {
				a.unfold(c.Key("indexes"), p, d, "batch/indexes", "Member indices", func() { setSmall(c, p, strings.Join(ix, "   ")) })
			}
			a.runContext(c.Key("context"), p, d, r, obj, definition, wf)
			a.runMessage(c, p, d, v, r)
		})
	})
}

// factPairs lays short facts out two to a line.
func (a *App) factPairs(c *ui.Context, p *palette, fields []Field) {
	for i := 0; i < len(fields); i += 2 {
		ui.Row(c.Key(fmt.Sprint("pair", i))).Gap(24).AlignItems(ui.Start).Children(func() {
			for j := i; j < i+2; j++ {
				ui.Column(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Children(func() {
					if j < len(fields) {
						a.factRow(c, p, fields[j], 13)
					}
				})
			}
		})
	}
}

func (a *App) runMessage(c *ui.Context, p *palette, d *detailState, v *batchView, r *batchRun) {
	failed := failedPhase(r.Phase)
	if r.Message == "" && !failed {
		return
	}
	title := cond(r.Launcher != nil && r.Launcher.Kind == "JobSet", "Job message", "Run message")
	if failed {
		title = "Failure"
	}
	ink := cond(failed, p.Error, p.Info)
	ui.Column(c.Key("message")).Gap(6).Padding(10, 12).Radius(8).Border(1, ink.Alpha(0.3)).Background(ink.Alpha(0.08)).MinWidth(0).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(ink)
		text := r.Message
		long := len(text) > 400
		if long && !d.open["batch/message"] {
			text = clipText(text, 400) + "…"
		}
		if text != "" {
			setSmall(c, p, text)
		}
		ui.Row(c).Gap(16).Children(func() {
			if long && inlineLink(c.Key("more"), p, cond(d.open["batch/message"], "Show less", "Show all")) {
				d.flip("batch/message")
			}
			if !failed {
				return
			}
			outcome := r.PodFailed+r.PodSucceeded+r.PodRunning > 0
			switch {
			case outcome && v.pods.ok && len(v.pods.data.Pods) > 0:
				if inlineLink(c.Key("logs"), p, "View logs") {
					a.setTab(tabLogs)
				}
			case d.item.Kind == "JobSet" || outcome && !v.pods.ok && v.pods.err == nil:
			default:
				if inlineLink(c.Key("timeline"), p, "View timeline") {
					a.setTab(tabHistory)
				}
			}
		})
	})
}

// clipText cuts text to n bytes at a rune's edge.
func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

func (a *App) runContext(c *ui.Context, p *palette, d *detailState, r *batchRun, obj, definition map[string]any, wf *wfModel) {
	same := func(kind, ns, name string) bool { return kind == d.item.Kind && ns == d.namespace && name == d.name }
	var rows []Field
	if l := r.Launcher; l != nil && !same(l.Kind, l.Namespace, l.Name) {
		label := map[string]string{"ScaledJob": "Triggered by", "JobSet": "Member of"}[l.Kind]
		rows = append(rows, Field{Label: cmp.Or(label, "Scheduled by"), Value: l.Kind + " · " + cond(l.Namespace != "", l.Namespace+"/", "") + l.Name,
			Ref: &Ref{Kind: l.Kind, Group: l.Group, Namespace: l.Namespace, Name: l.Name}})
	}
	if wf != nil {
		used := map[Ref]bool{}
		for _, t := range wf.refs {
			link := t.link()
			if used[link] || !t.task && same(t.kind(), t.namespace, t.name) {
				continue
			}
			used[link] = true
			rows = append(rows, Field{Label: cond(t.task, "Uses", "Definition"), Value: t.label(), Ref: &link})
		}
	}
	ui.Column(c).Gap(12).MinWidth(0).Children(func() {
		if len(rows) > 0 {
			ui.Column(c).Gap(6).Children(func() {
				factLabel(c, p, "Run context")
				for i, f := range rows {
					a.factRow(c.Key(i), p, f, 13)
				}
			})
		}
		a.parameters(c.Key("arguments"), p, "Run arguments", runArguments(obj, d.item.Kind, definition), false)
		a.parameters(c.Key("outputs"), p, "Outputs", named(list(obj, "status", "outputs", "parameters")), false)
		if !parentKind(d.item.Kind) {
			return
		}
		ran := definitionOf(cond(r.Kind == "workflows", "Workflow", "Job"), obj)
		if ran == nil {
			return
		}
		ui.Column(c.Key("ran")).Gap(6).MinWidth(0).Children(func() {
			differs := !definitionOf(d.item.Kind, definition).equal(ran)
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				factLabel(c, p, "Run configuration")
				ui.Box(c).Grow(1)
				small(c, cond(differs, "Execution differs from current definition", "Execution captured for this run"), cond(differs, p.Warning, p.Text3))
			})
			a.definitionRows(c, p, d, "ran", ran, true)
		})
	})
}

func (a *App) parameters(c *ui.Context, p *palette, title string, params []map[string]any, describe bool) {
	if len(params) == 0 {
		return
	}
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		factLabel(c, p, title)
		for i, x := range params {
			ui.Column(c.Key(i)).Padding(8, 12).Gap(4).Radius(6).Background(p.Elevated).MinWidth(0).Children(func() {
				text := parameterText(x)
				if describe && x["value"] != nil {
					text = "Default · " + text
				}
				a.factRow(c, p, Field{Label: str(x, "name"), Value: text}, 12)
				if !describe {
					return
				}
				if note := str(x, "description"); note != "" {
					setHint(c, p, note)
				}
				if allowed := texts(x, "enum"); len(allowed) > 0 {
					setHint(c, p, "Allowed: "+strings.Join(allowed, ", "))
				}
			})
		}
	})
}

func (a *App) definitionRows(c *ui.Context, p *palette, d *detailState, path string, x *execDefinition, compact bool) {
	row := func(label, value string, code bool) {
		if value != "" {
			a.factRow(c.Key("def:"+label), p, Field{Label: label, Value: value, Mono: code}, 13)
		}
	}
	row("Execution", x.shape, false)
	units := x.units[:min(len(x.units), cond(compact, 1, 3))]
	for i, u := range units {
		ui.Column(c.Key(fmt.Sprint("unit", i))).Padding(8, 12).Gap(4).Radius(6).Background(p.Elevated).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, u.name).FontSize(12).FontWeight(500).TextColor(p.Text).SingleLine().TruncateMiddle().Grow(1).Basis(0).MinWidth(0)
				ui.Text(c, u.typ).FontSize(11).TextColor(p.Text3).SingleLine().Shrink(0)
			})
			if u.image != "" {
				a.factRow(c.Key("image"), p, Field{Label: "Image", Value: u.image, Mono: true}, 12)
			}
			a.commandBlock(c.Key("command"), p, d, fmt.Sprintf("batch/%s/%d", path, i), u.command)
			if !compact && u.requests != "" {
				a.factRow(c.Key("requests"), p, Field{Label: "Requests", Value: u.requests}, 12)
			}
			if !compact && u.limits != "" {
				a.factRow(c.Key("limits"), p, Field{Label: "Limits", Value: u.limits}, 12)
			}
		})
	}
	if more := len(x.units) - len(units); more > 0 {
		setHint(c, p, fmt.Sprintf("+%d more executable %s", more, cond(more == 1, "template", "templates")))
	}
	row("Uses", strings.Join(x.templates, ", "), true)
	if compact {
		return
	}
	row("Retries", x.retry, false)
	row("Deadline", x.deadline, false)
	row("Parallelism", x.atOnce, false)
	row("Service account", x.account, true)
	row("ConfigMaps", strings.Join(x.configMaps, ", "), true)
	row("Secrets", strings.Join(x.secrets, ", "), true)
	row("TTL after finish", x.ttl, false)
}

// commandBlock shows a command with its line breaks, only the start of one
// that is a whole script, and copies all of it.
func (a *App) commandBlock(c *ui.Context, p *palette, d *detailState, path, command string) {
	if command == "" {
		return
	}
	shown, open := command, d.open[path]
	lines := strings.Split(command, "\n")
	long := len(lines) > 4 || len(command) > 320
	if long && !open {
		shown = clipText(strings.Join(lines[:min(4, len(lines))], "\n"), 320) + "…"
	}
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "Command").FontSize(12).TextColor(p.Text3).Grow(1)
			setCopyBrief(c.Key("copy"), command, "Copy command")
		})
		ui.Column(c).Padding(6, 8).Radius(4).Background(p.Well).MinWidth(0).Children(func() {
			ui.Text(c, shown).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().Selectable()
		})
		if long {
			ui.Row(c).Children(func() {
				if inlineLink(c.Key("more"), p, cond(open, "Show less", "Show all")) {
					d.flip(path)
				}
			})
		}
	})
}

func (a *App) batchConfigPanel(c *ui.Context, p *palette, d *detailState, v *batchView, definition map[string]any, now time.Time) {
	kind := d.item.Kind
	iconPanel(c, p, nil, configurationTitle(kind), "", func() {
		if kind == "JobSet" {
			for i, s := range sectionsFor(d.item, d.read.Resource, now) {
				a.overviewSection(c.Key(i), d, s)
			}
			return
		}
		facts := batchConfig(kind, definition, v.runs.data.Runs, d.kueue.managed(d.read.Resource), now)
		for _, f := range []Field{{Label: "State", Value: facts.state, Tone: facts.tone}, {Label: "Schedule", Value: facts.schedule, Mono: true}, {Label: "Concurrency", Value: facts.concurrency}} {
			if f.Value != "" {
				a.factRow(c.Key(f.Label), p, f, 13)
			}
		}
		switch {
		case v.tplFor != "" && v.template.err != nil:
			batchNote(c, p, "Referenced definition unavailable", v.template.err.Error())
		case v.tplFor != "" && !v.template.ok:
			setHint(c, p, "Reading the referenced definition…")
		default:
			if x := definitionOf(kind, definition); x != nil {
				ui.Column(c.Key("runs")).Gap(8).PaddingTop(10).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
					factLabel(c, p, "What it runs")
					a.definitionRows(c, p, d, "now", x, false)
				})
			}
		}
		for _, f := range facts.rows {
			a.factRow(c.Key("fact:"+f.Label), p, f, 13)
		}
		a.parameters(c.Key("inputs"), p, "Inputs", definitionParameters(kind, definition), true)
	})
}

func (a *App) runActivity(c *ui.Context, p *palette, d *detailState, r *batchRun, steps []runStep, now time.Time) {
	job := r.Launcher != nil && r.Launcher.Kind == "JobSet"
	detail := cond(len(steps) > 0, plural(len(steps), "event", "events"), "")
	iconPanel(c, p, lucide.Activity(), cond(job, "Job activity", "Run activity"), detail, func() {
		if len(steps) == 0 {
			setHint(c, p, "No activity yet. "+cond(job, "This Job", "This run")+" has not reported timing details yet.")
			return
		}
		all := d.open["batch/activity"]
		shown := steps
		if len(steps) > 10 && !all {
			shown = steps[:8]
		}
		for i, s := range shown {
			ui.Row(c.Key(i)).Gap(10).AlignItems(ui.Start).Children(func() {
				ui.Box(c).Width(10).Height(10).Radius(5).MarginTop(4).Shrink(0).Background(stepInk(p, s.tone, s.plain))
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Row(c).Gap(8).Children(func() {
						ui.Text(c, s.label).FontSize(13).FontWeight(500).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0)
						small(c, runAgo(s.at, now), p.Text3)
					})
					if s.detail != "" && s.detail != r.Message && s.tone != ToneUnhealthy {
						setSmall(c, p, s.detail)
					}
				})
			})
		}
		if len(steps) > 10 {
			ui.Row(c.Key("more")).Children(func() {
				if inlineLink(c, p, cond(all, "Show fewer events", fmt.Sprintf("Show all %d events", len(steps)))) {
					d.flip("batch/activity")
				}
			})
		}
	})
}

func stepInk(p *palette, tone Tone, running bool) ui.Color {
	switch {
	case running:
		return p.Accent
	case tone == ToneNeutral:
		return p.Text3
	}
	return toneInk(p, tone)
}

func (a *App) executionPanel(c *ui.Context, p *palette, d *detailState, v *batchView, r *batchRun, wf *wfModel) {
	detail := ""
	if wf != nil && len(wf.nodes) > 0 {
		detail = plural(len(wf.nodes), "node", "nodes")
	}
	iconPanel(c, p, lucide.GitBranch(), "Run execution", detail, func() {
		if wf == nil && v.run.err == nil {
			setHint(c, p, "Reading the Workflow…")
			return
		}
		if detail == "" {
			batchNote(c, p, "Execution detail unavailable", cond(r.Active, "This Workflow has not reported execution nodes yet.", "This retained Workflow no longer has execution-node detail."))
			return
		}
		rows := wf.rows()
		shown := rows
		if wf.large && !d.open["batch/nodes"] {
			shown = wf.preview(rows)
		}
		says := messageRows(shown, r.Message)
		ui.Column(c).Radius(6).Border(1, p.Border).MinWidth(0).Children(func() {
			for i, x := range shown {
				a.nodeRow(c.Key(x.node.id), p, r, x, says[x.node.id], i > 0)
			}
		})
		if len(shown) < len(rows) {
			ui.Row(c).Children(func() {
				if inlineLink(c.Key("all"), p, fmt.Sprintf("Show all %d nodes", len(rows))) {
					d.flip("batch/nodes")
				}
			})
		}
	})
}

// messageRows are the rows that show their message. Argo repeats a step's
// failure on everything above it: only the deepest row says it, and none
// says what the run already does.
func messageRows(rows []wfRow, runMessage string) map[string]bool {
	owner := map[string]wfRow{}
	for _, r := range rows {
		m := strings.TrimSpace(r.node.message)
		if m == "" {
			continue
		}
		leaf := len(r.node.children) == 0
		was, ok := owner[m]
		wasLeaf := ok && len(was.node.children) == 0
		if !ok || leaf && !wasLeaf || leaf == wasLeaf && r.depth > was.depth {
			owner[m] = r
		}
	}
	said := strings.TrimSpace(runMessage)
	out := map[string]bool{}
	for m, r := range owner {
		out[r.node.id] = said == "" || !strings.Contains(said, m) && !strings.Contains(m, said)
	}
	return out
}

func (a *App) nodeRow(c *ui.Context, p *palette, r *batchRun, x wfRow, says, line bool) {
	n := x.node
	tone := batchTone(n.phase)
	row := ui.Row(c).Padding(8, 12, 8, 12+float32(min(x.depth, 8))*18).Gap(10).AlignItems(ui.Start)
	if line {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	}
	row.Children(func() {
		ui.Box(c).Width(8).Height(8).Radius(4).MarginTop(5).Shrink(0).Background(stepInk(p, tone, n.phase == "Running"))
		ui.Column(c).Gap(3).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, n.label).FontSize(13).FontWeight(500).TextColor(p.Text)
				ui.Text(c, n.shown).FontSize(11).TextColor(p.Text3)
			})
			if says && failedPhase(n.phase) {
				ui.Text(c, n.message).FontSize(12).TextColor(p.Error).Wrap().Selectable()
			}
			if n.pod != "" {
				a.factLink(c, p, "Pod · "+r.Namespace+"/"+n.pod, Ref{Kind: "Pod", Namespace: r.Namespace, Name: n.pod}, 12)
			}
			switch {
			case n.ref != nil:
				a.factLink(c, p, n.ref.label(), n.ref.link(), 12)
			case n.template != "" && n.template != n.label:
				mono(c, n.template, p.Text3)
			}
		})
		webBadge(c, n.phase, tone).Shrink(0)
	})
}

func (a *App) runPodsPanel(c *ui.Context, p *palette, v *batchView, r *batchRun, now time.Time) {
	l := &v.pods
	iconPanel(c, p, lucide.GitBranch(), "Pods for selected Job", cond(l.data.Total > 0, plural(l.data.Total, "Pod", "Pods"), ""), func() {
		switch {
		case l.err != nil && !l.ok:
			batchNote(c, p, "Pods unavailable", l.err.Error())
		case !l.ok:
			setHint(c, p, "Reading Pods…")
		case len(l.data.Pods) == 0:
			batchNote(c, p, "No Pods currently retained", "No readable Pods owned by this Job are currently available. They may not exist yet or may already have been cleaned up.")
		}
		for i, x := range l.data.Pods {
			tone := ToneHealthy
			switch x.rank() {
			case 0:
			case 4:
				tone = ToneUnhealthy
			case 1, 3:
				tone = ToneDegraded
			default:
				tone = ToneNeutral
			}
			ui.Row(c.Key(i)).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(8).Height(8).Radius(4).Shrink(0).Background(stepInk(p, tone, false))
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					a.factLink(c, p, x.Name, Ref{Kind: "Pod", Namespace: r.Namespace, Name: x.Name}, 13)
					small(c, x.detail(now), p.Text3)
					if x.NodeName != "" {
						small(c, "Node "+x.NodeName, p.Text3)
					}
				})
				webBadge(c, x.label(), tone).Shrink(0)
			})
		}
		if l.data.Truncated {
			setHint(c, p, fmt.Sprintf("Showing %d of %d Pods, with problems first.", len(l.data.Pods), l.data.Total))
		}
	})
}
