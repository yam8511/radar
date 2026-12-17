package nativeui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

const (
	pgPerfSessions = iota
	pgPerfHealth
	pgPerfHistory
)

type cnpgPerformanceState struct {
	section  int
	instance string // the instance picked; "" follows the primary
	group    int    // of pgChartGroups
	span     int    // of pgHistoryRanges
	interval *pgGap // selected on a chart
	spanSet  bool   // span holds a choice, not the zero value

	samples []pgSample
	sampled string    // the newest reading in samples
	seen    time.Time // when the tab was last drawn

	sessions    loaded[cnpgsvc.CNPGSessionsResponse]
	sessionsPod string
	history     [4]loaded[pgHistory]
	usage       map[string]*loaded[*pgPodUsage]

	databases    []string // picked for the database size chart
	allDatabases bool
	hover        map[string]float32
	keyed        map[string]float32 // where the arrow keys put each chart's mark
	drag         *pgDrag
}

func (c *Client) CNPGSessions(ctx context.Context, namespace, name, pod string) (cnpgsvc.CNPGSessionsResponse, error) {
	q := url.Values{}
	if pod != "" {
		q.Set("pod", pod)
	}
	var out cnpgsvc.CNPGSessionsResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/sessions", q, &out)
	return out, err
}

type pgPodUsage struct {
	Containers []struct {
		Name  string `json:"name"`
		Usage struct {
			CPU    string `json:"cpu"`
			Memory string `json:"memory"`
		} `json:"usage"`
	} `json:"containers"`
}

// CNPGPodUsage is nil when nothing measures the Pod: the metrics API is
// missing, or has not sampled it yet.
func (c *Client) CNPGPodUsage(ctx context.Context, namespace, pod string) (*pgPodUsage, error) {
	out := &pgPodUsage{}
	err := c.do(ctx, http.MethodGet, "/metrics/pods/"+url.PathEscape(namespace)+"/"+url.PathEscape(pod), nil, out)
	var api *APIError
	if errors.As(err, &api) && pgNoMetricsAPI(api) {
		return nil, nil
	}
	return out, err
}

func pgNoMetricsAPI(e *APIError) bool {
	msg := strings.ToLower(e.Message)
	if e.Status != http.StatusNotFound && e.Status != http.StatusInternalServerError || !strings.Contains(msg, "metrics") {
		return false
	}
	return slices.ContainsFunc([]string{"may not be installed", "not found", "could not find the requested resource", "no matches for kind", "no resource matches",
		"no metrics known", "not available", "unable to fetch metrics", "currently unable to handle the request"}, func(s string) bool { return strings.Contains(msg, s) })
}

func (a *App) cnpgPerformanceTab(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	st := &o.performance
	if !st.spanSet {
		st.span, st.spanSet = pgHistoryDefault, true
	}
	if time.Since(st.seen) > 30*time.Second {
		st.samples, st.sampled = nil, ""
	}
	st.seen = time.Now()
	rt := o.rt()
	if rt != nil && rt.SampledAt != st.sampled {
		st.sampled = rt.SampledAt
		st.samples = append(st.samples, pgSampleOf(rt))
		st.samples = st.samples[max(0, len(st.samples)-pgSampleLimit):]
	}
	cnpgScroll(c, func() {
		if rt == nil {
			if o.runtime.err != nil {
				pgConfNotice(c.Key("failed"), p, func() { setSmall(c, p, "Live instance data could not be loaded: "+o.runtime.err.Error()) })
				return
			}
			pgConfLoading(c.Key("loading"), p, "Reading live state…")
			return
		}
		denied := ""
		if rt.Permission.Proxy == "denied" {
			denied = orDefault(grantText(rt.Permission.Grant), "get pods/proxy in namespace "+d.namespace)
		}
		ui.Row(c.Key("sections")).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			a.segments(c, []string{"Sessions", "Database health", "History"}, nil, &st.section)
			if st.section == pgPerfHistory {
				return
			}
			at := ago(parseTime(rt.SampledAt))
			switch {
			case denied != "":
				setHint(c, p, "Live instance data needs access you do not have")
			case pgMetricsMeasured(rt.Instances):
				setHint(c, p, "Live instance data · sampled "+at)
			default:
				setHint(c, p, "No instance data yet; checked "+at)
			}
		})
		pgConfStale(c.Key("stale"), p, o.runtime.err)
		inst := pgPickedInstance(rt.Instances, st.instance)
		switch st.section {
		case pgPerfSessions:
			a.pgSessions(c, p, d, inst, denied)
		case pgPerfHealth:
			a.pgHealth(c, p, d, inst, denied)
		default:
			a.pgTrends(c, p, d, inst, denied)
		}
	})
}

// pgPicker chooses the instance whose exporter is read.
func (a *App) pgPicker(c *ui.Context, p *palette, d *detailState, inst *cnpgsvc.CNPGInstanceRuntime) {
	rt, st := d.pg().rt(), &d.pg().performance
	if rt == nil || len(rt.Instances) < 2 || inst == nil {
		return
	}
	opts := make([]field.SelectOption, len(rt.Instances))
	for i, x := range rt.Instances {
		opts[i] = field.SelectOption{Value: x.Pod, Label: x.Pod + map[string]string{"primary": " (primary)", "replica": " (standby)"}[x.Role]}
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		small(c, "Instance", p.Text2)
		cur := inst.Pod
		ui.Box(c).Width(280).Children(func() {
			if field.Select(c, &cur, field.SelectProps{Options: opts}).Changed() {
				st.instance = cur
			}
		})
	})
}

// pgPerfCard is a card with the source of its figures beneath.
func pgPerfCard(c *ui.Context, p *palette, title, on string, aside func(), foot string, body func()) {
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).Padding(10, 16).Gap(6).AlignItems(ui.Center).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Text).SingleLine()
			if on != "" {
				ui.Text(c, on).Font(fontMono).FontSize(13).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0)
			}
			if aside != nil {
				ui.Box(c).Grow(1)
				aside()
			}
		})
		ui.Column(c).Padding(14, 16).Gap(12).MinWidth(0).Children(body)
		if foot != "" {
			ui.Column(c).Padding(8, 16).MinWidth(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() { setHint(c, p, foot) })
		}
	})
}

func pgDenied(c *ui.Context, p *palette, title, text, grant string) {
	ui.Column(c).Padding(16).Gap(8).Radius(12).Border(1, p.Border).BorderStyle(ui.BorderDashed).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Lock()).FontSize(16).TextColor(p.Text)
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Text)
		})
		ui.Text(c, text).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0)
		ui.Column(c).Padding(8, 12).Radius(6).Background(p.Elevated).MinWidth(0).Children(func() {
			ui.Text(c, "requires: "+grant).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
		})
	})
}

func pgProxyDenied(c *ui.Context, p *palette, what, grant string) {
	pgDenied(c, p, "No access to live instance data", what+" are read from each instance through the Kubernetes API proxy, which your identity may not use. These readings are unavailable.", grant)
}

type pgMetric struct {
	label, value, caption, tip string
	tone                       Tone
}

func pgMetricRow(c *ui.Context, p *palette, metrics ...pgMetric) {
	ui.Row(c).Wrap().Gap(28).AlignItems(ui.Start).MinWidth(0).Children(func() {
		for _, m := range metrics {
			ui.Column(c.Key(m.label)).Gap(2).Children(func() {
				ui.Text(c, m.label).FontSize(12).TextColor(p.Text3)
				v := ui.Text(c, orDefault(m.value, "—")).Font(fontMono).FontSize(16).TextColor(cond(m.tone == ToneNeutral, p.Text, toneInk(p, m.tone))).Selectable()
				if m.tip != "" {
					v.Tooltip(m.tip)
				}
				if m.caption != "" {
					ui.Text(c, m.caption).FontSize(11).TextColor(p.Text3)
				}
			})
		}
	})
}

// pgCounted shows a count that wants a look as soon as there is any.
func pgCounted(v *float64) (string, Tone) {
	if v == nil {
		return "", ToneNeutral
	}
	return pgGrouped(*v), cond(*v > 0, ToneDegraded, ToneNeutral)
}

// pgSourceState says a source was read in part or not at all; nothing when it
// was read.
func pgSourceState(c *ui.Context, p *palette, label string, s cnpgsvc.CNPGRuntimeSource) {
	switch s.State {
	case "ok":
		return
	case "denied":
		setHint(c, p, label+": no access (needs get pods/proxy)")
		return
	}
	setHint(c, p, label+": "+joinParts(" · ", cond(s.State == "partial", "partial", s.State), s.Reason, s.Error))
}

func pgUnavailable(c *ui.Context, p *palette, inst *cnpgsvc.CNPGInstanceRuntime, what string) {
	if inst == nil {
		pgConfNote(c, p, "No instance is reported, so "+what+" is unknown.")
		return
	}
	pgSourceState(c, p, what, inst.Metrics.CNPGRuntimeSource)
}

type pgCol struct {
	title string
	flex  float32
	right bool
}

type pgCell struct {
	text, tip string
	color     ui.Color
	sans      bool
}

func pgTable(c *ui.Context, p *palette, cols []pgCol, n int, cells func(row int) []pgCell) {
	cell := func(col pgCol, t ui.Element) {
		t.Grow(col.flex).Basis(0).MinWidth(0)
		if col.right {
			t.TextAlign(ui.End)
		}
	}
	ui.Column(c).MinWidth(0).Children(func() {
		ui.Row(c.Key("head")).Gap(12).Padding(6, 0).Children(func() {
			for i, col := range cols {
				cell(col, ui.Text(c.Key(i), strings.ToUpper(col.title)).FontSize(11).TextColor(p.Text3).SingleLine())
			}
		})
		for r := range n {
			ui.Row(c.Key(r)).Gap(12).Padding(6, 0).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.5)).Children(func() {
				for i, x := range cells(r) {
					t := ui.Text(c.Key(i), x.text).FontSize(12).TextColor(x.color).SingleLine()
					if !x.sans {
						t.Font(fontMono)
					}
					if x.tip != "" {
						t.Tooltip(x.tip)
					}
					cell(cols[i], t)
				}
			})
		}
	})
}

// ---- Sessions

func (a *App) pgSessions(c *ui.Context, p *palette, d *detailState, inst *cnpgsvc.CNPGInstanceRuntime, denied string) {
	st := &d.pg().performance
	pod := ""
	if inst != nil {
		pod = inst.Pod
	}
	// The Pod is always named: the server's own "primary" is its reading of
	// the status, which can differ from the one picked.
	if pod != st.sessionsPod {
		st.sessionsPod = pod
		st.sessions = loaded[cnpgsvc.CNPGSessionsResponse]{gen: st.sessions.gen + 1}
		delete(d.pg().due, "sessions")
	}
	if !st.sessions.ok || st.sessions.data.State != "denied" {
		pollRead(a, d.pg().due, "sessions", &st.sessions, 10*time.Second, func(ctx context.Context) (cnpgsvc.CNPGSessionsResponse, error) {
			return a.client.CNPGSessions(ctx, d.namespace, d.name, pod)
		}, nil)
	}
	var exec *cnpgsvc.CNPGSessionsResponse
	if r := &st.sessions; r.ok && r.data.State == "ok" && r.data.Pod == pod && r.data.CNPGSessionFacts != nil {
		exec = &r.data
	}
	headroom := true
	switch {
	case denied != "":
		a.pgPicker(c.Key("picker"), p, d, inst)
		pgPerfCard(c.Key("sessions"), p, cond(inst != nil, "Sessions on", "Sessions"), pod, nil, "", func() {
			pgProxyDenied(c, p, "Session counts by state, lock waits and connection headroom", denied)
		})
	case inst == nil:
		pgConfRichRow(c.Key("prerequisite"), func() {
			ui.Text(c, "Available once the primary is running.").FontSize(13).TextColor(p.Text3)
			if pgConfLink(c, p, "See Overview →") {
				a.setTab(tabOverview)
			}
		})
		pgPerfCard(c.Key("sessions"), p, "Sessions", "", nil, "", func() { pgConfNote(c, p, "Session aggregates not measured.") })
	default:
		a.pgPicker(c.Key("picker"), p, d, inst)
		m := pgMetricFacts(inst)
		headroom = m == nil || pgConnectionFigure(exec, m) == nil
		pgSessionCounts(c.Key("sessions"), p, inst, m, exec)
	}
	a.pgBlocking(c.Key("blocking"), p, d, headroom)
}

func pgSessionCounts(c *ui.Context, p *palette, inst *cnpgsvc.CNPGInstanceRuntime, m *cnpgsvc.CNPGInstanceMetricFacts, exec *cnpgsvc.CNPGSessionsResponse) {
	if m == nil {
		pgPerfCard(c, p, "Sessions on", inst.Pod, nil, "", func() { pgUnavailable(c, p, inst, "Sessions") })
		return
	}
	foot := "Counts by state, database, user and application from the metrics exporter (platform users excluded). Individual blocking sessions, with their query text, are below when you can exec into the instance."
	pgPerfCard(c, p, "Sessions on", inst.Pod, nil, foot, func() {
		pgSourceState(c, p, "Sessions", inst.Metrics.CNPGRuntimeSource)
		conns := pgMetric{label: "Connections"}
		if f := pgConnectionFigure(exec, m); f != nil {
			conns = pgMetric{"Connections", f.value, f.limit, f.detail, f.tone}
		}
		waiting := pgMetric{label: "Waiting on locks"}
		waiting.value, waiting.tone = pgCounted(m.WaitingBackends)
		idle := pgMetric{label: "Idle in transaction"}
		if m.SessionsTotal != nil {
			n := 0.0
			for state, v := range m.SessionsByState {
				if strings.HasPrefix(state, "idle in transaction") {
					n += v
				}
			}
			idle.value, idle.tone = pgCounted(&n)
		}
		oldest := pgMetric{label: "Oldest transaction", value: pgSeconds(m.OldestXactSeconds)}
		if m.OldestXactSeconds != nil && *m.OldestXactSeconds > 300 {
			oldest.tone = ToneDegraded
		}
		pgMetricRow(c.Key("figures"), p, conns, waiting, idle, oldest)
		rows := slices.Clone(m.Sessions)
		slices.SortStableFunc(rows, func(x, y cnpgsvc.CNPGSessionGroup) int { return int(y.Count - x.Count) })
		if len(rows) == 0 {
			t := "No client sessions."
			switch {
			case m.SessionsTotal == nil:
				t = "Sessions unknown: this sample from the exporter has no cnpg_backends_total, so sessions were not measured. PostgreSQL may not be accepting connections, or the exporter does not collect it."
			case inst.Metrics.State == "partial":
				t = "No client sessions seen in what was read."
			}
			pgConfNote(c.Key("none"), p, t)
			return
		}
		pgTable(c.Key("rows"), p, []pgCol{{"State", 2, false}, {"Database", 2, false}, {"User", 2, false}, {"Application", 3, false}, {"Sessions", 1, true}}, len(rows), func(i int) []pgCell {
			r := rows[i]
			return []pgCell{
				{text: r.State, color: cond(strings.HasPrefix(r.State, "idle in transaction"), toneInk(p, ToneDegraded), p.Text), sans: true},
				{text: r.Database, color: p.Text}, {text: r.User, color: p.Text},
				{text: orDefault(r.Application, "—"), color: p.Text2, sans: true},
				{text: pgGrouped(r.Count), color: p.Text},
			}
		})
	})
}

// pgBlocking is who blocks whom on one instance, with each instance's CPU and
// memory beside it so lock waits and resource pressure can be told apart.
func (a *App) pgBlocking(c *ui.Context, p *palette, d *detailState, headroom bool) {
	r := &d.pg().performance.sessions
	data := &r.data
	title, aside := "Blocking", func() {}
	if r.ok && data.Pod != "" {
		title = "Blocking on"
	}
	if at := parseTime(data.CapturedAt); r.ok && !at.IsZero() {
		aside = func() { setHint(c, p, "read "+ago(at)) }
	}
	foot := "Source: pg_stat_activity and pg_blocking_pids over pods/exec."
	if r.ok && data.State == "ok" && data.CNPGSessionFacts != nil && len(data.Sessions) > 0 {
		foot += " Query text is cut at 200 characters."
	}
	pgPerfCard(c, p, title, data.Pod, aside, foot, func() {
		if !r.ok {
			if r.err != nil {
				pgConfNote(c, p, "Sessions could not be read: "+r.err.Error())
			} else {
				pgConfLoading(c, p, "Reading pg_stat_activity…")
			}
			return
		}
		pgConfStale(c.Key("stale"), p, r.err)
		switch {
		case data.State == "denied":
			pgDenied(c, p, "No access to blocking detail", "Who blocks whom is read inside PostgreSQL, which needs exec into the instance.", orDefault(grantText(data.Permission.Grant), "create pods/exec"))
			return
		case data.State == "unavailable":
			pgConfNote(c, p, "Blocking detail not measured.")
			return
		case data.State != "ok" || data.CNPGSessionFacts == nil:
			pgConfNote(c.Key("unread"), p, "Sessions on "+orDefault(data.Pod, "the primary")+" could not be read ("+data.State+")"+cond(data.Error != "", ": "+data.Error, "")+".")
			a.pgUsage(c, p, d, data.Instances)
			return
		}
		if f := pgConnectionFigure(data, nil); headroom && f != nil {
			ui.Column(c.Key("headroom")).Gap(4).Children(func() {
				pgConfRichRow(c, func() {
					small(c, "Connections", p.Text3)
					ui.Text(c, f.value).Font(fontMono).FontSize(13).TextColor(cond(f.tone == ToneNeutral, p.Text, toneInk(p, f.tone)))
					small(c, f.limit, p.Text2).Tooltip(f.detail)
				})
				pgStoreBar(c, p, *f.ratio, cond(f.tone == ToneNeutral, p.Accent, toneInk(p, f.tone)), true)
			})
		}
		roots := pgBlockingTree(data.Sessions)
		if len(roots) == 0 {
			ui.Text(c.Key("free"), "No session is waiting on another session’s lock on "+data.Pod+".").FontSize(13).TextColor(p.Text2).Wrap()
		} else {
			ui.Column(c.Key("tree")).Gap(8).MinWidth(0).Children(func() {
				if data.Truncated {
					setWarn(c, p, fmt.Sprintf("Showing %d of %d sessions involved in blocking (oldest transactions first).", len(data.Sessions), data.InvolvedTotal))
				}
				for _, n := range roots {
					a.pgBlockedRow(c.Key(n.session.PID), p, d, n, 0)
				}
			})
		}
		a.pgUsage(c, p, d, data.Instances)
	})
}

func (a *App) pgBlockedRow(c *ui.Context, p *palette, d *detailState, n *pgWaiter, depth int) {
	s := n.session
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		ui.Column(c.Key("session")).Padding(10, 12).Gap(5).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0).Children(func() {
			waiting := s.WaitEventType == "Lock"
			ui.Row(c).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
				ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Text(c, fmt.Sprint("pid ", s.PID)).Font(fontMono).FontSize(13).FontWeight(600).TextColor(p.Text)
					if v := n.victims(); depth == 0 && v > 0 {
						small(c, fmt.Sprint("blocks ", v), toneInk(p, ToneUnhealthy)).FontWeight(500)
					}
					if waiting {
						small(c, "waiting on "+orDefault(s.WaitEvent, "a lock"), toneInk(p, ToneDegraded))
					}
					if n.cycle {
						small(c, "lock cycle", toneInk(p, ToneUnhealthy))
					}
					if len(n.alsoWaits) > 0 {
						var on []string
						for _, b := range n.alsoWaits {
							on = append(on, strconv.Itoa(b))
						}
						small(c, "also waits on "+strings.Join(on, ", "), p.Text3)
					}
					small(c, orDefault(s.State, "—"), cond(strings.HasPrefix(s.State, "idle in transaction"), toneInk(p, ToneDegraded), p.Text2))
				})
				signal := func(label, tip, verb string) {
					l := ui.Text(c.Key(verb), label).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(fmt.Sprint(label, " pid ", s.PID)).Shrink(0).Tooltip(tip)
					if l.Hovered() {
						l.Underline()
					}
					if l.Clicked() {
						a.openCNPGAction(cnpgTarget{"Cluster", d.namespace, d.name}, verb, a.pgBackendParams(d, s))
					}
				}
				signal("Stop query", "pg_cancel_backend: stops the statement it is running now. An idle-in-transaction session is running nothing, so it keeps its locks.", "cancelBackend")
				signal("Terminate…", "pg_terminate_backend: ends the session and rolls back its open transaction.", "terminateBackend")
			})
			ui.Row(c).Wrap().Gap(12).MinWidth(0).Children(func() {
				mono(c, orDefault(s.User, "—")+"@"+orDefault(s.Database, "—"), p.Text2)
				if s.Application != "" {
					small(c, s.Application, p.Text2)
				}
				if s.ClientAddr != "" {
					mono(c, s.ClientAddr, p.Text2)
				}
				if s.WaitEventType != "" && !waiting {
					small(c, "wait "+s.WaitEventType+"/"+s.WaitEvent, p.Text2)
				}
				small(c, "transaction "+pgAge(s.XactAgeSeconds), p.Text2)
				small(c, "query "+pgAge(s.QueryAgeSeconds), p.Text2)
				small(c, "connected "+pgAge(s.BackendAgeSeconds), p.Text2)
			})
			if s.Query != "" {
				ui.Column(c).Padding(4, 8).Radius(4).Background(p.Elevated).MinWidth(0).Children(func() {
					ui.Text(c, s.Query+cond(s.QueryTruncated, " …", "")).Font(fontMono).FontSize(11.5).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
				})
			}
		})
		if len(n.children) > 0 {
			ui.Column(c.Key("waiting")).Margin(0, 0, 0, 20).Padding(0, 0, 0, 12).Gap(6).BorderWidth(0, 0, 0, 1).BorderColor(p.Border).MinWidth(0).Children(func() {
				for _, ch := range n.children {
					a.pgBlockedRow(c.Key(ch.session.PID), p, d, ch, depth+1)
				}
			})
		}
	})
}

// pgBackendParams are the facts of one backend as they were read: the signal
// is sent only while it still has this start time.
func (a *App) pgBackendParams(d *detailState, s cnpgsvc.CNPGBackend) map[string]string {
	r := d.pg().performance.sessions.data
	out := map[string]string{"pod": r.Pod, "podUID": string(r.PodUID), "pid": strconv.Itoa(s.PID), "backendStart": s.BackendStart,
		"user": s.User, "state": s.State, "database": s.Database, "query": s.Query}
	if s.XactAgeSeconds != nil {
		out["xactAge"] = pgAge(s.XactAgeSeconds)
	}
	return out
}

// ---- CPU and memory

func pgCores(cpu string) string {
	v := quantity(cpu, true) / 1000
	switch {
	case v == 0:
		return "0 cores"
	case v >= 1:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", math.Round(v*10)/10), ".0") + " cores"
	case v >= 0.01:
		return fmt.Sprintf("%.2f cores", v)
	}
	return "<0.01 cores"
}

func pgMemory(mem string) string {
	v := quantity(mem, false)
	const gib = 1 << 30
	switch {
	case v >= 10*gib:
		return fmt.Sprintf("%.1f GiB", v/gib)
	case v >= gib:
		return fmt.Sprintf("%.2f GiB", v/gib)
	case v >= 1<<20:
		return fmt.Sprintf("%.0f MiB", v/(1<<20))
	case v >= 1<<10:
		return fmt.Sprintf("%.0f KiB", v/(1<<10))
	}
	return fmt.Sprintf("%.0f B", v)
}

func pgUsageTone(used, limit float64) Tone {
	switch {
	case limit <= 0:
		return ToneNeutral
	case used/limit >= 0.9:
		return ToneUnhealthy
	case used/limit >= 0.75:
		return ToneDegraded
	}
	return ToneNeutral
}

func (a *App) pgUsage(c *ui.Context, p *palette, d *detailState, instances []cnpgsvc.CNPGSessionInstance) {
	if len(instances) == 0 {
		return
	}
	o := d.pg()
	st := &o.performance
	if st.usage == nil {
		st.usage = map[string]*loaded[*pgPodUsage]{}
	}
	none := true
	for _, i := range instances {
		u := st.usage[i.Pod]
		if u == nil {
			u = &loaded[*pgPodUsage]{}
			st.usage[i.Pod] = u
		}
		pollRead(a, o.due, "usage/"+i.Pod, u, 30*time.Second, func(ctx context.Context) (*pgPodUsage, error) {
			return a.client.CNPGPodUsage(ctx, d.namespace, i.Pod)
		}, nil)
		none = none && u.ok && u.data == nil
	}
	ui.Column(c.Key("usage")).Gap(4).MinWidth(0).Children(func() {
		ui.Text(c, "Resource usage").FontSize(13).FontWeight(600).TextColor(p.Text)
		if none {
			setHint(c, p, "CPU and memory not measured: the metrics API has no readings for these Pods (metrics-server may be missing, or has not sampled them yet).")
			return
		}
		setHint(c, p, "CPU and memory of each instance’s postgres container (metrics-server)")
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
			for _, i := range instances {
				pgInstanceUsage(c.Key(i.Pod), p, i, st.usage[i.Pod])
			}
		})
	})
}

func pgInstanceUsage(c *ui.Context, p *palette, i cnpgsvc.CNPGSessionInstance, u *loaded[*pgPodUsage]) {
	ui.Column(c).Grow(1).Basis(250).MinWidth(0).Padding(8, 12).Gap(3).Radius(8).Border(1, p.Border).Background(p.Well).Children(func() {
		pgConfRichRow(c, func() {
			ui.Text(c, i.Pod).Font(fontMono).FontSize(12).FontWeight(600).TextColor(p.Text)
			small(c, i.Role, p.Text3)
		})
		var cpu, mem string
		found := false
		if u.data != nil {
			for _, x := range u.data.Containers {
				if x.Name == "postgres" {
					cpu, mem, found = x.Usage.CPU, x.Usage.Memory, true
				}
			}
		}
		switch {
		case !u.ok && u.err == nil:
			setHint(c, p, "reading…")
		case u.ok && u.data == nil:
			setHint(c, p, "not measured yet: no metrics for this Pod")
		case !found:
			setHint(c, p, "not measured"+cond(u.err != nil, fmt.Sprintf(": %v", u.err), ""))
		default:
			line := func(text string, tone Tone) {
				ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(cond(tone == ToneNeutral, p.Text, toneInk(p, tone))).Wrap().MinWidth(0)
			}
			line("CPU "+pgCores(cpu)+" · "+cond(i.CPULimit != "", "limit "+pgCores(i.CPULimit), "no limit"), pgUsageTone(quantity(cpu, true), quantity(i.CPULimit, true)))
			line("Memory "+pgMemory(mem)+" · "+cond(i.MemoryLimit != "", "limit "+pgMemory(i.MemoryLimit), "no limit"), pgUsageTone(quantity(mem, false), quantity(i.MemoryLimit, false)))
		}
	})
}

// ---- Database health

var pgRatesFoot = map[string]string{
	"prometheus": "Prometheus’s latest commit and rollback rates across every instance and database of the cluster.",
	"sampled":    "Rates are the change between the primary exporter's last two query runs seen while this page is open, never across a change of primary.",
	"none":       "No current commit or rollback rate: Prometheus has no recent point, and this page samples only the primary through its exporter.",
}

func (a *App) pgHealth(c *ui.Context, p *palette, d *detailState, inst *cnpgsvc.CNPGInstanceRuntime, denied string) {
	st := &d.pg().performance
	h := a.pgReadHistory(d, 0)
	var prom *pgHistory
	if h.ok {
		prom = &h.data
		pgConfStale(c.Key("history-stale"), p, h.err)
	}
	// The page samples the primary's counters whichever instance is picked, so
	// sampled rates are the primary's and do not follow the picker.
	canSample := denied == "" && pgMetricFacts(cnpgPrimaryOf(d.pg().rt())) != nil
	rates := pgTransactionRates(pgHistoryLatest(prom, "tps", "commits"), pgHistoryLatest(prom, "tps", "rollbacks"), canSample,
		pgLatestRate(st.samples, "commits"), pgLatestRate(st.samples, "rollbacks"), cond(denied != "", "needs "+denied, "—"))
	card := func(title, foot string) {
		pgPerfCard(c.Key("rates"), p, title, "", nil, foot, func() {
			pgMetricRow(c, p, pgMetric{label: "Commits / s", value: rates.commits}, pgMetric{label: "Rollbacks / s", value: rates.rollbacks})
			if rates.at != 0 {
				setHint(c, p, cond(rates.source == "prometheus", "From Prometheus, point ", "Last Prometheus point ")+ago(time.Unix(rates.at, 0)))
			}
		})
	}
	if denied != "" {
		if rates.source != "none" {
			card("Cluster throughput", pgRatesFoot["prometheus"])
		}
		pgProxyDenied(c.Key("denied"), p, "Per-instance transaction figures, cache hit ratio, deadlocks, transaction and multixact ID age, and extension versions", denied)
		return
	}
	card(cond(rates.source == "prometheus", "Cluster throughput", "Throughput on the primary"), pgRatesFoot[rates.source])
	a.pgPicker(c.Key("picker"), p, d, inst)
	m := pgMetricFacts(inst)
	if m == nil {
		pgPerfCard(c.Key("health"), p, "Database health", "", nil, "", func() { pgUnavailable(c, p, inst, "Database health") })
		pgPerfCard(c.Key("checkpoints"), p, "Checkpoints", "", nil, "", func() { pgUnavailable(c, p, inst, "Checkpoints") })
		return
	}
	pgPerfCard(c.Key("health"), p, "Database health on", inst.Pod, nil, "This instance’s exporter. Counters are cumulative since the last statistics reset.", func() {
		pgSourceState(c, p, "Database health", inst.Metrics.CNPGRuntimeSource)
		hit := pgMetric{label: "Cache hit ratio"}
		if m.BlksHit != nil && m.BlksRead != nil && *m.BlksHit+*m.BlksRead > 0 {
			hit.value = fmt.Sprintf("%.1f %%", *m.BlksHit/(*m.BlksHit+*m.BlksRead)*100)
		}
		dead := pgMetric{label: "Deadlocks (total)"}
		dead.value, dead.tone = pgCounted(m.DeadlocksTotal)
		pgMetricRow(c.Key("figures"), p, hit, dead, pgMetric{label: "Oldest transaction", value: pgSeconds(m.OldestXactSeconds)})
		pgDatabases(c.Key("databases"), p, m)
		pgExtensions(c.Key("extensions"), p, m, inst.Metrics.State == "partial")
	})
	a.pgCheckpointCard(c.Key("checkpoints"), p, inst, m)
}

func pgNotExported(c *ui.Context, p *palette, what, family string) {
	setHint(c, p, what+" unknown: the exporter did not report "+family+" (a custom monitoring configuration may have replaced the default query).")
}

var pgAgeFamilies = [][2]string{
	{"cnpg_pg_stat_database_xact_rollback", "Rollback ratio"},
	{"cnpg_pg_stat_database_temp_bytes", "Temporary files"},
	{"cnpg_pg_database_xid_age", "Transaction ID age"},
	{"cnpg_pg_database_mxid_age", "Multixact ID age"},
}

func pgDatabases(c *ui.Context, p *palette, m *cnpgsvc.CNPGInstanceMetricFacts) {
	rows := pgDatabaseRows(m)
	// Whether a database accepts connections is not in the exporter's output,
	// so a missing value is only said to be unreported, never explained.
	cell := func(v *float64, text func(float64) string, high float64) pgCell {
		if v == nil {
			return pgCell{text: "—", tip: "Not reported by the exporter", color: p.Text3}
		}
		return pgCell{text: text(*v), color: cond(high > 0 && *v > high, toneInk(p, ToneDegraded), p.Text)}
	}
	age := func(v *float64) pgCell {
		x := cell(v, pgIDAge, 1e9)
		if v != nil {
			x.tip = pgGrouped(*v) + " of ~2 billion before wraparound"
		}
		return x
	}
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		setHint(c, p, "Per database · counters since the last statistics reset · ID wraparound at ~2 billion")
		if len(rows) > 0 {
			pgTable(c, p, []pgCol{{"Database", 2, false}, {"Rollback ratio", 1.2, true}, {"Temp files", 1, true}, {"Temp bytes", 1, true}, {"Transaction ID age", 1.5, true}, {"Multixact ID age", 1.4, true}}, len(rows), func(i int) []pgCell {
				r := rows[i]
				ratio := cell(r.rollbacks, func(v float64) string { return fmt.Sprintf("%.1f %%", v*100) }, 0.1)
				if r.idle {
					ratio = pgCell{text: "no transactions", color: p.Text3, sans: true}
				}
				return []pgCell{{text: r.name, color: p.Text}, ratio, cell(r.tempFiles, pgGrouped, 0), cell(r.tempBytes, cnpgBytes, 0), age(r.xidAge), age(r.multiAge)}
			})
		}
		absent := 0
		for _, f := range pgAgeFamilies {
			if slices.Contains(m.Missing, f[0]) {
				absent++
				pgNotExported(c, p, f[1], f[0])
			}
		}
		if len(rows) == 0 && absent == 0 {
			setHint(c, p, "The exporter reported no per-database rows.")
		}
	})
}

func pgExtensions(c *ui.Context, p *palette, m *cnpgsvc.CNPGInstanceMetricFacts, partial bool) {
	const family = "cnpg_pg_extensions_update_available"
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		setHint(c, p, "Extensions with updates available")
		switch {
		case slices.Contains(m.Missing, family) || m.ExtensionUpdates == nil:
			pgNotExported(c, p, "Extension versions", family)
		case len(m.ExtensionUpdates) == 0:
			setSmall(c, p, cond(partial, "No extension updates seen in what was read.", "Every installed extension is at its default version."))
		default:
			for _, x := range m.ExtensionUpdates {
				ui.Row(c.Key(x.Database + "/" + x.Extension)).Gap(12).MinWidth(0).Children(func() {
					mono(c, x.Database, p.Text).Width(160).Shrink(0)
					mono(c, x.Extension, p.Text).Width(160).Shrink(0)
					mono(c, x.InstalledVersion+" → "+x.DefaultVersion, p.Text)
				})
			}
			setHint(c, p, "From the primary's metrics exporter (default query pg_extensions). The installed version differs from the default version the server's packages provide; ALTER EXTENSION … UPDATE applies it.")
		}
	})
}

func (a *App) pgCheckpointCard(c *ui.Context, p *palette, inst *cnpgsvc.CNPGInstanceRuntime, m *cnpgsvc.CNPGInstanceMetricFacts) {
	x := m.Checkpoints
	if x == nil {
		pgPerfCard(c, p, "Checkpoints on", inst.Pod, nil, "", func() {
			pgSourceState(c, p, "Checkpoints", inst.Metrics.CNPGRuntimeSource)
			setHint(c, p, "Unknown: the exporter reported neither pg_stat_checkpointer (PostgreSQL 17+) nor pg_stat_bgwriter checkpoint counters.")
		})
		return
	}
	foot := "Cumulative since the statistics were last reset, from " + x.Source + ". " +
		cond(x.Source == "pg_stat_checkpointer", "A standby performs restartpoints instead of checkpoints; they are counted separately.", "Before PostgreSQL 17 a standby counts its restartpoints as checkpoints.") +
		" Many requested checkpoints usually mean max_wal_size is too small for the write load."
	pgPerfCard(c, p, "Checkpoints on", inst.Pod, nil, foot, func() {
		pgSourceState(c, p, "Checkpoints", inst.Metrics.CNPGRuntimeSource)
		v := pgCheckpoints(x, inst.Role)
		n := func(label string, v *float64) pgMetric {
			if v == nil {
				return pgMetric{label: label}
			}
			return pgMetric{label: label, value: pgGrouped(*v)}
		}
		requested := n("Requested", x.Requested)
		if v.pressure {
			requested.tone = ToneDegraded
		}
		all := []pgMetric{n("Timed", x.Timed), requested}
		if v.share != "" {
			all = append(all, pgMetric{label: "Requested share", value: v.share})
		}
		all = append(all, n("Buffers written", x.BuffersWritten))
		if v.restartpoints {
			all = append(all, n("Restartpoints timed", x.RestartpointsTimed), n("Restartpoints requested", x.RestartpointsRequested), n("Restartpoints done", x.RestartpointsDone))
		}
		pgMetricRow(c, p, all...)
	})
}
