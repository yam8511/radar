package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/podlogs"
)

// cnpgLogsState is the lines of every instance Pod, merged. Its fields belong
// to the UI thread; the stream hands lines over through inbox.
type cnpgLogsState struct {
	wantPod   string // selected when the Pods are first read; "" selects all
	container string // "" reads every container
	interval  pgInterval
	span      int // of pgLogRanges
	spanSet   bool

	started              bool
	gen                  int
	cancel               context.CancelFunc
	loading, connecting  bool
	streaming, closed    bool
	err                  error
	notice, emptyMessage string
	captured             time.Time

	pods     []podlogs.PodInfo
	podsRead bool
	selected map[string]bool
	labels   map[string]string
	seen     map[string]bool // Pod/container that wrote a line since its status was read

	lines  []pgLogLine
	shown  int
	counts [5]int
	code   *editor.State

	hidden     [5]bool
	mode       int
	noTimes    bool
	noWrap     bool
	noFollow   bool
	query      string
	match      int // highlight, only or hide
	podsOpen   bool
	found      bool // the query is marked in the lines
	unfind     bool // the marks are to be cleared
	style      pgLogStyle
	theme      editor.Theme
	themedDark bool
	themed     bool

	inboxMu sync.Mutex
	inbox   []podlogs.Entry
	flushAt bool
}

func (l *cnpgLogsState) close() {
	l.closed = true
	l.stop()
}

// leaveTabs lets go of what the Logs and Activity tabs hold only while they
// show: the stream, and an interval a chart sent them to.
func (o *cnpgObject) leaveTabs(tab string) {
	if l := &o.logs; tab != tabLogs && l.started {
		l.stop()
		l.started, l.interval = false, pgInterval{}
	}
	if tab != tabPGActivity {
		o.activity.interval = pgInterval{}
	}
}

func (l *cnpgLogsState) stop() {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.gen++
	l.loading, l.streaming, l.connecting = false, false, false
}

func (l *cnpgLogsState) params() url.Values {
	q := url.Values{"container": {orDefault(l.container, "all")}}
	if l.interval.set() {
		// An interval is read from its start with both bounds applied by the
		// server; the line count does not apply to it.
		q.Set("sinceTime", l.interval.since.UTC().Format(time.RFC3339))
		q.Set("untilTime", l.interval.until.UTC().Format(time.RFC3339))
		return q
	}
	r := pgLogRanges[l.span]
	if r.lines > 0 {
		q.Set("tailLines", strconv.Itoa(r.lines))
	} else {
		q.Set("sinceSeconds", strconv.Itoa(r.secs))
	}
	return q
}

func (c *Client) CNPGClusterLogs(ctx context.Context, namespace, name string, q url.Values) (cnpgsvc.ClusterLogsResponse, error) {
	var out cnpgsvc.ClusterLogsResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/logs", q, &out)
	return out, err
}

// openCNPGLogs opens the Logs tab on one instance, and on a time range when
// since and until are set.
func (a *App) openCNPGLogs(d *detailState, pod, container string, since, until time.Time) {
	l := &d.pg().logs
	l.stop()
	l.wantPod, l.container, l.interval = pod, container, pgInterval{since, until}
	if container == "all" {
		l.container = ""
	}
	l.pods, l.podsRead, l.selected, l.lines, l.started = nil, false, nil, nil, false
	a.setTab(tabLogs)
}

func (l *cnpgLogsState) setPods(pods []podlogs.PodInfo) {
	names := make([]string, len(pods))
	for i, p := range pods {
		names[i] = p.Name
	}
	every := func(list []string) map[string]bool {
		out := map[string]bool{}
		for _, n := range list {
			out[n] = true
		}
		return out
	}
	switch {
	case !l.podsRead && slices.Contains(names, l.wantPod):
		l.selected = map[string]bool{l.wantPod: true}
	case !l.podsRead || !slices.ContainsFunc(l.pods, func(p podlogs.PodInfo) bool { return !l.selected[p.Name] }):
		l.selected = every(names)
	}
	l.pods = pods
	l.podsRead = l.podsRead || len(pods) > 0
}

// pgLoadLogs reads a snapshot of the range.
func (a *App) pgLoadLogs(d *detailState) {
	l := &d.pg().logs
	if l.closed {
		return
	}
	l.stop()
	gen := l.gen
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel, l.started, l.loading, l.err = cancel, true, true, nil
	q := l.params()
	go func() {
		res, err := a.client.CNPGClusterLogs(ctx, d.namespace, d.name, q)
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err != nil {
				log.Printf("[nativeui] Failed to read the logs of Cluster %s/%s: %v", d.namespace, d.name, err)
				return
			}
			l.notice, l.emptyMessage, l.labels, l.captured = res.Notice, res.EmptyMessage, res.SourceLabels, parseTime(res.CapturedAt)
			l.setPods(res.Pods)
			l.seen, l.lines = map[string]bool{}, nil
			l.take(res.Logs)
			l.render()
		})
	}()
}

// take keeps new lines; the oldest leave from the top.
func (l *cnpgLogsState) take(entries []podlogs.Entry) {
	for _, e := range entries {
		l.seen[e.Pod+"/"+e.Container] = true
		l.lines = append(l.lines, pgLogLineOf(e))
	}
	if over := len(l.lines) - maxLogLines; over > 0 {
		l.lines = slices.Clone(l.lines[over:])
	}
}

// pgStreamLogs follows every instance. The stream sends its own last lines, so
// those already shown are dropped.
func (a *App) pgStreamLogs(d *detailState) {
	l := &d.pg().logs
	if l.closed || l.interval.set() {
		return
	}
	l.stop()
	gen := l.gen
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel, l.started, l.connecting = cancel, true, true
	l.err, l.notice, l.captured, l.lines, l.seen = nil, "", time.Time{}, nil, map[string]bool{}
	l.inboxMu.Lock()
	l.inbox = nil
	l.inboxMu.Unlock()
	l.render()
	q := url.Values{"container": {orDefault(l.container, "all")}, "tailLines": {"50"}}
	if s := pgLogRanges[l.span].secs; s > 0 {
		q.Set("sinceSeconds", strconv.Itoa(s))
	}
	on := func(fn func()) {
		a.post(func() {
			if gen == l.gen {
				fn()
			}
		})
	}
	ended := false // read and written by the stream's goroutine only
	handle := func(ev StreamEvent) {
		var m struct {
			Pods                              []podlogs.PodInfo
			Pod, Reason, Notice, EmptyMessage string
			Error                             string
		}
		if ev.Name == "log" {
			var e podlogs.Entry
			if json.Unmarshal(ev.Data, &e) != nil || e.Pod == "" {
				return
			}
			l.inboxMu.Lock()
			l.inbox = append(l.inbox, e)
			schedule := !l.flushAt
			l.flushAt = true
			l.inboxMu.Unlock()
			if schedule {
				time.AfterFunc(150*time.Millisecond, func() { on(l.flush) })
			}
			return
		}
		if json.Unmarshal(ev.Data, &m) != nil {
			return
		}
		switch ev.Name {
		case "connected":
			on(func() {
				l.connecting, l.streaming, l.emptyMessage = false, true, m.EmptyMessage
				if len(l.selected) > 0 {
					l.pods, l.podsRead = m.Pods, true
				} else {
					l.setPods(m.Pods)
				}
			})
		case "pod_added":
			on(func() {
				for _, p := range m.Pods {
					l.forget(p.Name)
					if !slices.ContainsFunc(l.pods, func(x podlogs.PodInfo) bool { return x.Name == p.Name }) {
						l.pods = append(l.pods, p)
					}
					if l.selected == nil {
						l.selected = map[string]bool{}
					}
					l.selected[p.Name] = true
				}
				l.emptyMessage = ""
			})
		case "pod_updated":
			on(func() {
				for _, p := range m.Pods {
					// Fresh status supersedes output seen before it: a Pod can run
					// its init containers again after a sandbox restart.
					l.forget(p.Name)
					if i := slices.IndexFunc(l.pods, func(x podlogs.PodInfo) bool { return x.Name == p.Name }); i >= 0 {
						l.pods[i] = p
					}
				}
			})
		case "pod_removed":
			on(func() {
				l.forget(m.Pod)
				l.pods = slices.DeleteFunc(l.pods, func(x podlogs.PodInfo) bool { return x.Name == m.Pod })
			})
		case "notice":
			on(func() { l.notice = m.Notice })
		case "error":
			on(func() { l.err = &APIError{Message: orDefault(m.Error, "Workload log stream connection failed")} })
		case "end":
			ended = true
			on(func() {
				// After a closed connection the notice says why the stream stopped.
				if m.Reason == "connection_closed" {
					return
				}
				l.notice, l.pods = "", nil
				l.emptyMessage = orDefault(m.EmptyMessage, l.emptyMessage)
			})
		}
	}
	go func() {
		err := a.client.Stream(ctx, cnpgPath("clusters", d.namespace, d.name)+"/logs/stream", q, handle)
		if err != nil && ctx.Err() == nil {
			log.Printf("[nativeui] Log stream for Cluster %s/%s ended: %v", d.namespace, d.name, err)
		}
		on(func() {
			l.flush()
			l.streaming, l.connecting = false, false
			if !ended && l.err == nil {
				l.err = err
				if err == nil {
					l.err = &APIError{Message: "Workload log stream connection failed"}
				}
			}
		})
	}()
}

func (l *cnpgLogsState) forget(pod string) {
	for k := range l.seen {
		if strings.HasPrefix(k, pod+"/") {
			delete(l.seen, k)
		}
	}
}

func (l *cnpgLogsState) flush() {
	l.inboxMu.Lock()
	batch := l.inbox
	l.inbox, l.flushAt = nil, false
	l.inboxMu.Unlock()
	if len(batch) == 0 {
		return
	}
	before, style, first := len(l.lines), l.style, l.shown == 0
	l.take(batch)
	l.count()
	if first || len(l.lines) != before+len(batch) || l.viewStyle() != style {
		l.render()
		return
	}
	var b strings.Builder
	for i := before; i < len(l.lines); i++ {
		if l.passes(&l.lines[i]) {
			b.WriteByte('\n')
			l.lines[i].render(&b, style)
			l.shown++
		}
	}
	if b.Len() > 0 {
		end := l.code.Buffer.Len()
		l.code.Buffer.EditRemote(editor.Edit{Start: end, End: end, Text: b.String()})
		l.afterRender()
	}
}

const (
	pgMatchAll = iota
	pgMatchOnly
	pgMatchHide
)

func (l *cnpgLogsState) inPods(x *pgLogLine) bool { return x.Pod == "" || l.selected[x.Pod] }

func (l *cnpgLogsState) passes(x *pgLogLine) bool {
	if !l.inPods(x) || l.hidden[x.severity] {
		return false
	}
	if l.query == "" || l.match == pgMatchAll {
		return true
	}
	return strings.Contains(strings.ToLower(x.Content), strings.ToLower(l.query)) == (l.match == pgMatchOnly)
}

func (l *cnpgLogsState) shownPods() []podlogs.PodInfo {
	var out []podlogs.PodInfo
	for _, p := range l.pods {
		if l.selected[p.Name] {
			out = append(out, p)
		}
	}
	return out
}

func (l *cnpgLogsState) viewStyle() pgLogStyle {
	var lines []*pgLogLine
	for i := range l.lines {
		if l.inPods(&l.lines[i]) {
			lines = append(lines, &l.lines[i])
		}
	}
	pods := l.shownPods()
	return pgLogStyle{l.mode, !l.noTimes, pgMixesPods(pods, lines), l.container == "" && pgMixesContainers(pods, lines)}
}

func (l *cnpgLogsState) count() {
	l.counts = [5]int{}
	for i := range l.lines {
		if l.inPods(&l.lines[i]) {
			l.counts[l.lines[i].severity]++
		}
	}
}

// render draws the kept lines again after a choice changed what shows.
func (l *cnpgLogsState) render() {
	l.ensure()
	l.style = l.viewStyle()
	l.count()
	l.shown = 0
	var b strings.Builder
	for i := range l.lines {
		if !l.passes(&l.lines[i]) {
			continue
		}
		if l.shown > 0 {
			b.WriteByte('\n')
		}
		l.lines[i].render(&b, l.style)
		l.shown++
	}
	l.code.Buffer.Set(b.String())
	l.afterRender()
}

func (l *cnpgLogsState) afterRender() {
	l.find()
	if !l.noFollow {
		l.code.ScrollTo(l.code.Buffer.LineCount() - 1)
	}
}

// find marks the matches of the query, with the editor's bar to step through
// them, and takes both away when the query is cleared.
func (l *cnpgLogsState) find() {
	switch {
	case l.query != "":
		l.code.Find(l.query)
		l.found = true
	case l.found:
		l.found, l.unfind = false, true
	}
}

func (l *cnpgLogsState) ensure() {
	if l.code != nil {
		return
	}
	buf := editor.NewBuffer("")
	buf.SetLanguage(&editor.Language{Name: "CloudNativePG logs", Tokenizer: pgLogTokens{}})
	l.code = &editor.State{Buffer: buf, ReadOnly: true, NoScrollPastEnd: true, SoftWrap: true, LineNumbers: editor.LineNumbersOff,
		NoFolding: true, NoIndentGuides: true, NoActiveLine: true, Theme: &l.theme, Label: "Cluster logs",
		RenderFindBar: func(c *ui.Context, bar ui.Element, f *editor.FindBar) {
			if l.unfind {
				l.unfind = false
				*f.Query() = ""
				f.Close()
				return
			}
			editor.DefaultFindBar(c, bar, f)
		}}
}

func (a *App) pgIntervalBanner(c *ui.Context, p *palette, i pgInterval, note string, clear func()) {
	ui.Row(c).Shrink(0).Wrap().Gap(10).Padding(6, 12).AlignItems(ui.Center).Radius(8).Border(1, p.Accent.Alpha(0.4)).Background(p.Accent.Alpha(0.1)).Children(func() {
		ui.Text(c, i.label()).FontSize(13).FontWeight(500).TextColor(p.Text)
		ui.Text(c, note).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(300).MinWidth(0)
		if pgConfLink(c, p, "Show all") {
			clear()
		}
	})
}

func (a *App) cnpgLogsTab(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	l := &o.logs
	l.ensure()
	if !l.spanSet {
		l.span, l.spanSet = pgLogRangeDefault, true
	}
	if !l.started {
		a.pgLoadLogs(d)
	}
	if dark := c.Theme().Dark; !l.themed || l.themedDark != dark {
		l.theme, l.themed, l.themedDark = *editor.DefaultTheme(c.Theme()), true, dark
		l.theme.Background = p.Surface
		for kind, color := range map[editor.TokenKind]ui.Color{editor.TokenInvalid: toneInk(p, ToneUnhealthy), editor.TokenNumber: toneInk(p, ToneDegraded),
			editor.TokenComment: p.Text3, editor.TokenKeyword: p.AccentText, editor.TokenType: p.Text2, editor.TokenText: p.Text} {
			l.theme.Tokens[kind] = editor.TokenStyle{Color: color}
		}
	}
	noSource := l.podsRead && len(l.pods) == 0 || !l.podsRead && !l.loading && !l.connecting
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		if l.interval.set() {
			ui.Column(c.Key("interval")).Shrink(0).Padding(12, 12, 0, 12).Children(func() {
				a.pgIntervalBanner(c, p, l.interval, "Selected on a History chart. Lines from the start of the interval, up to 64 KiB per instance; the line-count selector does not apply and streaming is off.", func() {
					l.interval = pgInterval{}
					a.pgLoadLogs(d)
				})
			})
		}
		a.pgLogStatus(c, p, d)
		a.pgLogBar(c.Key("bar"), p, d, noSource)
		if l.err != nil && len(l.lines) > 0 {
			ui.Row(c.Key("error")).Shrink(0).Padding(6, 14).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				setSmall(c, p, l.err.Error()+" · Previously loaded logs remain below.")
			})
		}
		if l.shown > 0 {
			l.code.SoftWrap = !l.noWrap
			editor.View(c.Key("lines"), l.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
			ui.Row(c.Key("foot")).Shrink(0).Padding(4, 14).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				t := plural(len(l.lines), "line", "lines")
				if l.shown < len(l.lines) {
					t = fmt.Sprintf("%s of %s", groupedInt(l.shown), t)
				}
				if len(l.lines) >= maxLogLines {
					t += fmt.Sprintf(" (only the last %s are kept)", groupedInt(maxLogLines))
				}
				setHint(c, p, t)
				ui.Box(c).Grow(1)
				if l.streaming {
					setHint(c, p, "Streaming")
				}
			})
			return
		}
		ui.Column(c.Key("empty")).Grow(1).Center().Padding(24).Gap(10).Children(func() {
			text := func(s string, color ui.Color) {
				ui.Text(c, s).FontSize(13).TextColor(color).Wrap().TextAlign(ui.Center).Selectable()
			}
			switch {
			case l.loading || l.connecting:
				feedback.Spin(c, feedback.SpinProps{}, nil)
			case l.err != nil:
				text(l.err.Error(), toneInk(p, ToneUnhealthy))
			case len(l.lines) > 0:
				text("No lines match the filters.", p.Text3)
			case len(l.pods) == 0:
				a.pgNoLogSource(c, p, d)
			case l.streaming:
				text("Waiting for logs…", p.Text3)
			default:
				text(orDefault(l.emptyMessage, "No logs available"), p.Text3)
			}
		})
	})
}

func (a *App) pgNoLogSource(c *ui.Context, p *palette, d *detailState) {
	t, link := "No instance log source yet.", "Open Overview →"
	if r := d.pg().row; r != nil {
		i := slices.IndexFunc(r.Problems, func(x cnpgProblem) bool { return x.Job == "initdb" })
		if i >= 0 {
			link = "See Overview’s problem →"
		}
		switch {
		case r.Hibernated:
			t += " The Cluster is hibernated."
		case i >= 0:
			t += " " + r.Problems[i].Title
		}
	}
	ui.Text(c, t).FontSize(13).TextColor(p.Text2).Wrap().TextAlign(ui.Center)
	if pgConfLink(c, p, link) {
		a.setTab(tabOverview)
	}
}

// pgLogStatus is one line: when the snapshot was taken, and what it could not
// show.
func (a *App) pgLogStatus(c *ui.Context, p *palette, d *detailState) {
	l := &d.pg().logs
	waiting, show := "", ""
	// Pods from a stream that is still connecting, or failed, may be the
	// previous stream's.
	if !l.connecting && l.err == nil {
		waiting, show = pgInitNotice(l.shownPods(), l.container, l.seen, func(pod string) string {
			if s := l.labels[pod]; s != "" {
				return s
			}
			parts := strings.Split(pod, "-")
			return strings.Join(parts[max(0, len(parts)-2):], "-")
		})
	}
	if waiting == "" && l.notice == "" && l.captured.IsZero() {
		return
	}
	row := ui.Row(c.Key("status")).Shrink(0).Wrap().Gap(10).Padding(5, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border)
	if waiting != "" || l.notice != "" {
		row.Background(p.Elevated)
	}
	row.Children(func() {
		if !l.captured.IsZero() {
			setHint(c, p, "Snapshot "+l.captured.Local().Format("15:04:05"))
		}
		for _, t := range []string{waiting, l.notice} {
			if t == "" {
				continue
			}
			ui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(toneInk(p, ToneDegraded))
			ui.Text(c, t).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Shrink(1)
			if t == waiting && show != "" && pgConfLink(c, p, "Show its logs") {
				l.container = show
				a.pgLoadLogs(d)
			}
		}
	})
}

func (a *App) pgLogBar(c *ui.Context, p *palette, d *detailState, noSource bool) {
	l := &d.pg().logs
	ui.Row(c).Shrink(0).Wrap().Gap(8).Padding(8, 12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		a.pgLogPods(c, p, d, noSource)

		names, inits := pgLogContainerNames(l.pods)
		opts := []field.SelectOption{{Value: "", Label: "All containers"}}
		if l.container != "" && !slices.Contains(names, l.container) {
			names = append(names, l.container)
		}
		for _, n := range names {
			opts = append(opts, field.SelectOption{Value: n, Label: n + cond(inits[n], " (init)", "")})
		}
		container := l.container
		ui.Box(c.Key("container")).Width(170).Children(func() {
			if field.Select(c, &container, field.SelectProps{Options: opts, Size: theme.Small, Disabled: noSource}).Changed() && container != l.container {
				l.container = container
				a.pgLoadLogs(d)
			}
		})

		opts = nil
		for _, r := range pgLogRanges {
			opts = append(opts, field.SelectOption{Value: r.label, Label: r.label})
		}
		span := pgLogRanges[l.span].label
		tip := "How many logs to load per pod — by line count or time range"
		switch {
		case l.streaming:
			tip = "Stop streaming to change the log range"
		case noSource:
			tip = "No log source is available yet"
		}
		ui.Box(c.Key("span")).Width(120).Tooltip(tip).Children(func() {
			if field.Select(c, &span, field.SelectProps{Options: opts, Size: theme.Small, Disabled: noSource || l.streaming || l.interval.set()}).Changed() {
				for i, r := range pgLogRanges {
					if r.label == span && i != l.span {
						l.span = i
						a.pgLoadLogs(d)
					}
				}
			}
		})

		if !l.interval.set() {
			if l.streaming || l.connecting {
				if a.settingsButton(c.Key("stream"), "Stop", setBrand, false) {
					l.stop()
				}
			} else if a.settingsButton(c.Key("stream"), "Stream", setSecondary, noSource) {
				a.pgStreamLogs(d)
			}
		}
		if !l.streaming && !l.connecting && a.iconButton(c.Key("refresh"), lucide.RotateCcw(), "Refresh logs", p.Text2) && !l.loading {
			a.pgLoadLogs(d)
		}
		ui.Row(c.Key("levels")).Gap(4).AlignItems(ui.Center).Children(func() {
			for i, x := range pgLevels {
				label := x.label
				if l.counts[i] > 0 {
					label += " " + groupedInt(l.counts[i])
				}
				on := !l.hidden[i]
				ink := [...]ui.Color{toneInk(p, ToneUnhealthy), toneInk(p, ToneDegraded), p.AccentText, p.Text2, p.Text2}[i]
				b := ui.ButtonBase(c.Key(x.label)).Label(cond(on, "Hide ", "Show ")+x.noun).Tooltip(cond(on, "Hide ", "Show ")+x.noun).Padding(2, 6).Radius(4).Cursor(ui.CursorPointer)
				if on {
					b.Background(ink.Alpha(0.12)).Border(1, ink.Alpha(0.3))
				} else {
					b.Border(1, ui.Transparent)
				}
				b.Children(func() {
					ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(cond(on, ink, p.TextDisabled)).SingleLine()
				})
				if b.Clicked() {
					l.hidden[i] = on
					l.render()
				}
			}
		})
		ui.Row(c.Key("right")).Grow(1).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			a.pgLogSearch(c, p, l)
			ui.Row(c.Key("display")).Gap(4).AlignItems(ui.Center).Children(func() {
				b := ui.ButtonBase(c.Key("mode")).Label("Structured: "+pgLogModes[l.mode]).Tooltip("Structured: "+pgLogModes[l.mode]+" — click to cycle").Padding(4, 8).Radius(6).Cursor(ui.CursorPointer)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() { small(c, pgLogModes[l.mode], p.Text2) })
				if b.Clicked() {
					l.mode = (l.mode + 1) % len(pgLogModes)
					l.render()
				}
				toggle := func(key string, icon *ui.SVG, on bool, off, onText string) bool {
					return a.iconButton(c.Key(key), icon, cond(on, onText, off), cond(on, p.AccentText, p.Text3))
				}
				if toggle("times", lucide.Clock(), !l.noTimes, "Show timestamps", "Hide timestamps") {
					l.noTimes = !l.noTimes
					l.render()
				}
				if toggle("wrap", lucide.TextWrap(), !l.noWrap, "Enable word wrap", "Disable word wrap") {
					l.noWrap = !l.noWrap
				}
				if toggle("follow", lucide.ArrowDownToLine(), !l.noFollow, "Follow new lines", "Stop following new lines") {
					l.noFollow = !l.noFollow
					l.afterRender()
				}
				if a.SaveText != nil && a.iconButton(c.Key("save"), lucide.Download(), cond(len(l.lines) == 0, "No logs loaded", "Export logs"), p.Text2) && len(l.lines) > 0 {
					a.pgSaveLogs(d)
				}
				if a.iconButton(c.Key("clear"), lucide.Trash2(), cond(len(l.lines) == 0, "No logs loaded", "Clear logs"), p.Text2) {
					l.lines = nil
					l.render()
				}
			})
		})
	})
}

func (a *App) pgLogPods(c *ui.Context, p *palette, d *detailState, noSource bool) {
	l := &d.pg().logs
	n := len(l.shownPods())
	b := ui.ButtonBase(c.Key("pods")).Label("Filter pods").Row().Gap(6).Padding(5, 8).Radius(6).Border(1, p.Border).AlignItems(ui.Center).Disabled(noSource).Cursor(ui.CursorPointer)
	if b.Hovered() || l.podsOpen {
		b.Background(p.Hover)
	}
	b.Children(func() {
		ui.Icon(c, lucide.ListFilter()).FontSize(12).TextColor(p.Text2)
		small(c, fmt.Sprintf("%d/%d pods", n, len(l.pods)), p.Text2)
		ui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(p.Text2)
	})
	if b.Clicked() {
		l.podsOpen = !l.podsOpen
	}
	if !l.podsOpen {
		return
	}
	ui.PopoverBase(c.Key("pod-panel"), b, &l.podsOpen, func(panel ui.Element) {
		popupPanel(panel, p, 320, "Filter pods").Children(func() {
			ui.Row(c).Padding(6, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				if pgConfLink(c, p, cond(n == len(l.pods), "Deselect all", "Select all")) {
					l.selected = map[string]bool{}
					for _, x := range l.pods {
						l.selected[x.Name] = n < len(l.pods)
					}
					l.render()
				}
			})
			ui.Column(c).Padding(4).Children(func() {
				for _, x := range l.pods {
					state := orDefault(x.Phase, cond(x.Ready, "Ready", "Not Ready"))
					tone := ToneDegraded
					switch {
					case state == "Failed":
						tone = ToneUnhealthy
					case x.Ready || state == "Succeeded":
						tone = ToneHealthy
					}
					row := ui.ButtonBase(c.Key(x.Name)).Label(x.Name).Row().Gap(8).Padding(6, 8).Radius(6).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if row.Hovered() {
						row.Background(p.Hover)
					}
					row.Children(func() {
						ui.Icon(c, cond(l.selected[x.Name], lucide.SquareCheck(), lucide.Square())).FontSize(14).TextColor(cond(l.selected[x.Name], p.AccentText, p.Text3))
						small(c, orDefault(l.labels[x.Name], x.Name), p.Text).Grow(1).Basis(0).MinWidth(0).TruncateMiddle()
						small(c, state, toneInk(p, tone))
					})
					if row.Clicked() {
						l.selected[x.Name] = !l.selected[x.Name]
						l.render()
					}
				}
			})
		})
	})
}

func (a *App) pgLogSearch(c *ui.Context, p *palette, l *cnpgLogsState) {
	q := l.query
	ui.Box(c.Key("search")).Width(170).Children(func() {
		field.SearchBar(c, &q, field.SearchBarProps{Placeholder: "Search logs...", Size: theme.Small})
	})
	if q != l.query {
		l.query = q
		if l.match == pgMatchAll {
			l.find()
		} else {
			l.render()
		}
	}
	if l.query == "" {
		return
	}
	if a.segments(c.Key("match"), []string{"Highlight", "Only", "Hide"}, nil, &l.match) {
		l.render()
	}
}

func (a *App) pgSaveLogs(d *detailState) {
	l := &d.pg().logs
	style := pgLogStyle{mode: pgLogRaw, pod: l.style.pod, container: l.style.container}
	var b strings.Builder
	for i := range l.lines {
		if x := &l.lines[i]; l.passes(x) {
			if x.Timestamp != "" {
				b.WriteString(x.Timestamp + " ")
			}
			x.render(&b, style)
			b.WriteByte('\n')
		}
	}
	text, save, name := b.String(), a.SaveText, d.name+"-logs.txt"
	go func() {
		path, err := save(name, text)
		a.post(func() {
			switch {
			case err != nil:
				a.toast = "Failed to download logs: " + err.Error()
			case path != "":
				a.notice = "Saved " + path
			}
		})
	}()
}
