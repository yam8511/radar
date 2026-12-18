package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// A Pooler's Overview (packages/k8s-ui/src/components/cnpg/CNPGPoolerSummary.tsx).

func (a *App) pgHAPoolerReads(d *detailState) {
	o := d.pg()
	ov := &o.overview
	path := cnpgPath("poolers", d.namespace, d.name)
	pollRead(a, o.due, "pooler-caps", &ov.poolerCaps, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGPoolerCapabilitiesResponse, error) {
		return a.client.CNPGPoolerCapabilities(ctx, d.namespace, d.name)
	}, nil)
	pollRead(a, o.due, "pooler-runtime", &ov.poolerRuntime, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGPoolerRuntimeResponse, error) {
		var out cnpgsvc.CNPGPoolerRuntimeResponse
		err := a.client.do(ctx, http.MethodGet, path+"/runtime", nil, &out)
		return out, err
	}, nil)
	if !ov.poolerCaps.ok || ov.poolerCaps.data.Actions.ObserveState.Permission == "denied" || ov.poolerState.ok && ov.poolerState.data.Permission.Exec == "denied" {
		return
	}
	pollRead(a, o.due, "pooler-state", &ov.poolerState, 15*time.Second, func(ctx context.Context) (cnpgsvc.CNPGPgBouncerStateResponse, error) {
		var out cnpgsvc.CNPGPgBouncerStateResponse
		err := a.client.do(ctx, http.MethodGet, path+"/pgbouncer-state", nil, &out)
		return out, err
	}, nil)
}

const pgHAPauseSource = "Each PgBouncer’s SHOW STATE"

// pgHAObservedPause is what the PgBouncers say of themselves: all paused,
// none, some, or not known. ok is false before there is anything to say.
func pgHAObservedPause(ov *cnpgOverviewState) (f fact, ok bool) {
	unknown := func(text string) (fact, bool) {
		return fact{Text: "Observed: " + text, Unknown: true, Source: pgHAPauseSource}, true
	}
	if !ov.poolerCaps.ok {
		return fact{}, false
	}
	if observe := ov.poolerCaps.data.Actions.ObserveState; observe.Permission == "denied" {
		return unknown("Not observable: needs " + orDefault(grantText(observe.Grant), "create pods/exec"))
	}
	st := ov.poolerState
	if !st.ok {
		if st.err == nil {
			return unknown("Reading…")
		}
		return unknown("Not observable: " + st.err.Error())
	}
	if st.data.Permission.Exec == "denied" {
		return unknown("Not observable: needs " + orDefault(grantText(st.data.Permission.Grant), "create pods/exec"))
	}
	pods := st.data.Pods
	if len(pods) == 0 {
		return unknown("No PgBouncer Pods")
	}
	read, paused := 0, 0
	var unread []string
	for _, p := range pods {
		if p.State != "ok" || p.Paused == nil {
			unread = append(unread, p.Pod+" ("+orDefault(p.Error, p.State)+")")
			continue
		}
		read++
		if *p.Paused {
			paused++
		}
	}
	tail := ""
	if len(unread) > 0 {
		tail = fmt.Sprintf(" · %d not read: %s", len(unread), strings.Join(unread, "; "))
	}
	if read == 0 {
		return unknown("Not observable" + tail)
	}
	if paused == 0 {
		return fact{Text: fmt.Sprintf("Observed: Serving (not paused) on %d of %d PgBouncers%s", read, len(pods), tail), Tone: ToneHealthy, Unknown: len(unread) > 0, Source: pgHAPauseSource}, true
	}
	return fact{Text: fmt.Sprintf("Observed: Paused on %d of %d PgBouncers%s", paused, len(pods), tail), Tone: cond(paused == read, ToneDegraded, ToneAlert), Source: pgHAPauseSource}, true
}

// The values PgBouncer uses for what the Pooler leaves unset, as PgBouncer
// 1.24 reports them in SHOW CONFIG.
var pgHAPoolerLimits = []struct{ key, label, def string }{
	{"default_pool_size", "Pool size (per database/user)", "20"},
	{"max_client_conn", "Max client connections", "100"},
	{"max_db_connections", "Max connections per database", "0 (unlimited)"},
	{"max_user_connections", "Max connections per user", "0 (unlimited)"},
	{"reserve_pool_size", "Reserve pool", "0"},
	{"min_pool_size", "Min pool size", "0"},
}

func pgHAPoolerLimitRows(obj map[string]any) []pgHARow {
	mode := pgPoolMode(obj)
	meaning := "A client uses a server connection for each statement."
	switch mode {
	case "transaction":
		meaning = "A client uses a server connection only for each transaction."
	case "session":
		meaning = "A client keeps one server connection for its whole session."
	}
	rows := []pgHARow{pgRow("Pool mode", pgLine(pgTxt(meaning)), pgNote(mode+cond(str(obj, "spec", "pgbouncer", "poolMode") == "", " (default)", "")))}
	for _, l := range pgHAPoolerLimits {
		value := pgLine(pgDim("default"), pgFaint(" · PgBouncer uses "+l.def))
		if v := val(obj, "spec", "pgbouncer", "parameters", l.key); v != "" {
			value = pgLine(pgMono(v))
		}
		key := pgNote(l.key)
		key.Runs[0].Mono = true
		rows = append(rows, pgRow(l.label, value, key))
	}
	return rows
}

func pgHAPoolerRouting(obj map[string]any, w *cnpgWorkspace, svc *cnpgsvc.CNPGPoolerServiceFact) []pgHARow {
	ns, kind, cluster := str(obj, "metadata", "namespace"), str(obj, "spec", "type"), str(obj, "spec", "cluster", "name")
	labels := map[string]string{"rw": "rw · routes to the primary", "ro": "ro · routes to replicas", "r": "r · routes to any instance"}
	rows := []pgHARow{pgHAClusterRow(obj, w), pgRow("Type", pgOr(orDefault(labels[kind], kind), "Not set"))}
	if svc == nil {
		return rows
	}
	service := pgLine(pgTxt("Service "), pgTo("Service", "", ns, svc.Name, ""))
	switch svc.State {
	case "ok":
		rest := ""
		if svc.Port != nil && *svc.Port != 0 {
			rest = fmt.Sprintf(" :%d", *svc.Port)
		}
		service.Runs = append(service.Runs, pgDim(rest+cond(svc.Type != "", " · "+svc.Type, "")))
	case "missing":
		service.Runs = append(service.Runs, pgFaint(" · does not exist"))
	case "unreadable":
		service.Runs = append(service.Runs, pgFaint(" · no access"))
	case "foreign":
		service.Runs = append(service.Runs, pgFaint(" · not controlled by this Pooler"))
	}
	backend := pgDim("the cluster")
	if cluster != "" && labels[kind] != "" {
		backend = pgTo("Service", "", ns, cluster+"-"+kind, "")
	}
	return append(rows, pgRow("Path", service, pgLine(pgDim("→ PgBouncer ("+str(obj, "metadata", "name")+")")),
		pgLine(pgDim("→ "), backend, pgDim(" of Cluster "+orDefault(cluster, "—")))))
}

func (a *App) pgHAPoolerBlocks(d *detailState, w *cnpgWorkspace) []pgHABlock {
	obj, ov := d.read.Resource, &d.pg().overview
	ns := str(obj, "metadata", "namespace")
	var deployed *cnpgsvc.CNPGPoolerDeploymentFact
	var svc *cnpgsvc.CNPGPoolerServiceFact
	if ov.poolerCaps.ok {
		deployed, svc = &ov.poolerCaps.data.Facts.Deployment, &ov.poolerCaps.data.Facts.Service
	}
	paused := pgPaused(obj)
	ready := pgScreenPoolerReadiness(deployed)
	status := pgRow("Status", pgHABadgeLine(ready.Text, ready.Tone))
	if paused {
		status.Lines[0].Also = "Pause requested"
	}
	if ready.Detail != "" {
		status.Lines = append(status.Lines, pgNote(ready.Detail))
	}
	status.Draw = func(c *ui.Context) {
		a.pgScreenPoolerScheduling(c, a.pal(), ns, d.name, ov.poolerRuntime.data.Pods)
	}
	count := pgFaint("Pooler instance count not reported")
	if n, ok := num(obj, "status", "instances"); ok {
		count = pgTxt(fmt.Sprintf("Pooler status reports %d %s", n, cond(n == 1, "instance", "instances")))
	}
	requested := " · requested count not set"
	if n, ok := num(obj, "spec", "instances"); ok {
		requested = fmt.Sprintf(" · %d requested", n)
	}
	pause := pgRow("Pause state", pgLine(pgTxt(cond(paused, "Pause requested", "Serving requested (not paused)"))),
		pgNote("spec.pgbouncer.paused is what was asked for; each PgBouncer applies it with PAUSE / RESUME."))
	if paused {
		pause.Lines = append(pause.Lines, pgNote("When PgBouncer applies the pause, it holds client connections instead of serving them."))
	}
	if f, ok := pgHAObservedPause(ov); ok {
		pause.Lines = append(pause.Lines, pgFactLine(f))
	}
	return []pgHABlock{
		{Title: "State", Rows: []pgHARow{status,
			pgRow("Instances", pgLine(count, pgDim(requested)), pgNote("status.instances is the operator’s count; observed readiness is on its Deployment and Pods.")),
			pgRow("Deployment", pgLine(pgTo("Deployment", "apps", ns, pgHAPoolerDeployment(obj), ""))), pause}},
		{Title: "Connections", Hint: "live from each PgBouncer", Draw: func(c *ui.Context) { a.pgHAPoolerPressure(c, a.pal(), d.name, ov.poolerRuntime) }},
		{Title: "Limits", Rows: pgHAPoolerLimitRows(obj)},
		{Title: "Routing", Rows: pgHAPoolerRouting(obj, w, svc)},
	}
}

// pgHAPoolerDeployment: the operator names the Deployment after its Pooler.
func pgHAPoolerDeployment(obj map[string]any) string { return str(obj, "metadata", "name") }

var pgHAPoolerColumns = []pgScreenPoolerMetric{
	{label: "Active clients", of: func(p cnpgsvc.CNPGPoolerPool) *float64 { return p.ClActive }},
	pgScreenPoolerWaiting, pgScreenPoolerBusy,
	{label: "Idle servers", of: func(p cnpgsvc.CNPGPoolerPool) *float64 { return p.SvIdle }},
	{label: "Used servers", of: func(p cnpgsvc.CNPGPoolerPool) *float64 { return p.SvUsed }},
	pgScreenPoolerMaxWait,
}

// pgHAPoolOf is the reading narrowed to one database/user pool; the gaps in
// what was read stay.
func pgHAPoolOf(k pgScreenPoolerCover, database, user string) pgScreenPoolerCover {
	out := k
	out.reporting = nil
	for _, p := range k.reporting {
		if p.CNPGPoolerPodFacts == nil {
			continue
		}
		facts := *p.CNPGPoolerPodFacts
		facts.Pools = slices.DeleteFunc(slices.Clone(facts.Pools), func(x cnpgsvc.CNPGPoolerPool) bool { return x.Database != database || x.User != user })
		p.CNPGPoolerPodFacts = &facts
		out.reporting = append(out.reporting, p)
	}
	return out
}

func (a *App) pgHAPoolerPressure(c *ui.Context, p *palette, name string, l loaded[cnpgsvc.CNPGPoolerRuntimeResponse]) {
	say := func(key, text string) {
		ui.Text(c.Key(key), text).FontSize(13).TextColor(p.Text3).Wrap().MinWidth(0).Selectable()
	}
	if !l.ok {
		say("none", cond(l.err == nil, "Reading PgBouncer metrics…", "Not measured — "+pgHAErr(l.err)))
		return
	}
	if l.data.Permission.Proxy == "denied" {
		say("none", "Not measured — needs "+orDefault(grantText(l.data.Permission.Grant), "get pods/proxy"))
		return
	}
	pods := l.data.Pods
	k := pgScreenPoolerCoverage(pods)
	if len(k.reporting) == 0 {
		if len(pods) == 0 {
			say("none", "Not measured: no PgBouncer answered")
		}
		for _, pod := range pods {
			ui.Column(c.Key(pod.Pod)).Gap(2).MinWidth(0).AlignItems(ui.Start).Children(func() {
				ui.Text(c, "Not measured: "+cond(pod.State == "denied", "needs get pods/proxy", orDefault(pod.Reason, "PgBouncer did not answer"))).FontSize(13).TextColor(p.Text3).Wrap().MinWidth(0)
				pgScreenSub(c, p, pod.Pod)
				if pod.Error != "" {
					pgScreenFold(a.pgScreens(), c, p, "overview-measure:"+name+"/"+pod.Pod, "Measurement details", func() {
						ui.Text(c, pod.Error).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
					})
				}
			})
		}
		return
	}
	number := func(k pgScreenPoolerCover, m ...pgScreenPoolerMetric) func() {
		return func() {
			ui.Row(c).Gap(6).Wrap().MinWidth(0).Children(func() {
				for i, x := range m {
					if i > 0 {
						mono(c.Key("sep"+x.label), "/", p.Text3)
					}
					f := pgScreenPoolerPressure(k, x)
					if x.max && f.Text != "0.0 s" && !f.Unknown {
						f.Tone = ToneDegraded
					}
					t := mono(c.Key(x.label), f.Text, cnpgInk(p, f))
					if f.Source != "" {
						t.Tooltip(f.Source)
					}
				}
			})
		}
	}
	m := pgHAPoolerColumns
	type id struct{ database, user string }
	modes := map[id][]string{}
	var ids []id
	for _, x := range k.pools() {
		i := id{x.Database, x.User}
		if _, seen := modes[i]; !seen {
			ids, modes[i] = append(ids, i), nil
		}
		if x.PoolMode != "" && !slices.Contains(modes[i], x.PoolMode) {
			modes[i] = append(modes[i], x.PoolMode)
		}
	}
	slices.SortFunc(ids, func(a, b id) int {
		if n := strings.Compare(a.database, b.database); n != 0 {
			return n
		}
		return strings.Compare(a.user, b.user)
	})
	if len(ids) == 0 {
		say("none", k.empty)
	} else {
		var rows []pgScreenRow
		for _, i := range ids {
			one := pgHAPoolOf(k, i.database, i.user)
			rows = append(rows, pgScreenRow{key: i.database + "/" + i.user, cells: []func(){
				func() { pgHACode(c, i.database+"/"+i.user, p.Text) },
				func() { small(c, orDefault(strings.Join(modes[i], ", "), "—"), p.Text) },
				number(one, m[0]), number(one, m[1]), number(one, m[2], m[3], m[4]), number(one, m[5]),
			}})
		}
		pgScreenTable(c.Key("pools"), p, 480, []pgScreenCol{{title: "Pool", share: 22}, {title: "Mode", share: 16}, {title: "Clients active", share: 14}, {title: "Waiting", share: 13},
			{title: "Servers active / idle / used", share: 21}, {title: "Max wait", share: 14}}, rows)
	}
	pgHASmall(c.Key("coverage"), fmt.Sprintf("Summed over %d of %d PgBouncer Pods%s. PgBouncer’s admin and authentication pools are excluded.", len(k.reporting), len(pods),
		cond(k.limitation != "", " · "+k.limitation, "")), p.Text3)
	if len(pods) < 2 {
		return
	}
	// Pods take their client connections independently, so one can queue while
	// the sum still looks calm.
	sorted := slices.SortedFunc(slices.Values(pods), func(a, b cnpgsvc.CNPGPoolerPodRuntime) int { return strings.Compare(a.Pod, b.Pod) })
	var rows []pgScreenRow
	for _, pod := range sorted {
		own := pgScreenPoolerCoverage([]cnpgsvc.CNPGPoolerPodRuntime{pod})
		r := pgScreenRow{key: pod.Pod, cells: []func(){func() {
			pgHACode(c, pod.Pod, p.Text)
			if pod.State == "partial" {
				small(c, "partial", p.Text3)
			}
		}}}
		if len(own.reporting) == 0 {
			r.cells = append(r.cells, func() { pgHASmall(c, "Not read: "+orDefault(pod.Error, pod.State), p.Text3) }, func() {}, func() {}, func() {})
		} else {
			r.cells = append(r.cells, number(own, m[0]), number(own, m[1]), number(own, m[2]), number(own, m[5]))
		}
		rows = append(rows, r)
	}
	pgScreenTable(c.Key("pods"), p, 480, []pgScreenCol{{title: "PgBouncer Pod", share: 32}, {title: "Clients active", share: 18}, {title: "Waiting", share: 16}, {title: "Servers active", share: 18}, {title: "Max wait", share: 16}}, rows)
}

func pgHAErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
