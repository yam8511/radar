package nativeui

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

type cnpgConfigState struct {
	from   int // 0 this computer, 1 inside the cluster
	params loaded[cnpgsvc.CNPGParametersResponse]
	seen   time.Time // when the parameters were last drawn
	// folds is what each fold's attention was when last drawn: one opens
	// itself as it starts to need a look, then stays as the reader leaves it.
	folds map[string]bool
}

func (c *Client) CNPGParameters(ctx context.Context, namespace, name string) (cnpgsvc.CNPGParametersResponse, error) {
	var out cnpgsvc.CNPGParametersResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/parameters", nil, &out)
	return out, err
}

// ---- Parts the Storage, Performance, Configuration, Logs and Activity tabs share

// pgConfPanel is a card without a title line: its sections head themselves.
func pgConfPanel(c *ui.Context, p *palette, body func()) {
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Padding(12, 16).Gap(8).MinWidth(0).Children(body)
}

func pgConfHeading(c *ui.Context, p *palette, title, hint string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Wrap().Children(func() {
		ui.Text(c, strings.ToUpper(title)).FontSize(12).FontWeight(600).LetterSpacing(0.3).TextColor(p.Text3).SingleLine()
		if hint != "" {
			ui.Text(c, hint).FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		}
	})
}

// pgConfFold is a section folded to one summary line.
func pgConfFold(c *ui.Context, p *palette, d *detailState, title, hint, summary string, attention bool, body func()) {
	key, st := "fold/"+title, &d.pg().config
	if st.folds == nil {
		st.folds = map[string]bool{}
	}
	if attention && !st.folds[key] && !d.open[key] {
		d.flip(key)
	}
	st.folds[key] = attention
	open := d.open[key]
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c).Label(title).Row().Gap(8).Justify(ui.Start).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
		b.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3).Shrink(0)
			ui.Text(c, strings.ToUpper(title)).FontSize(12).FontWeight(600).LetterSpacing(0.3).TextColor(p.Text3).SingleLine().Shrink(0)
			if hint != "" {
				ui.Text(c, hint).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
			}
			if !open {
				ui.Text(c, summary).FontSize(13).TextColor(cond(attention, toneInk(p, ToneDegraded), p.Text2)).Wrap().Grow(1).Basis(0).MinWidth(0)
			}
		})
		if b.Clicked() {
			d.flip(key)
		}
		if open {
			ui.Column(c.Key("body")).Gap(10).MinWidth(0).PaddingLeft(22).Children(body)
		}
	})
}

// pgConfFact is a label beside whatever states the fact.
func pgConfFact(c *ui.Context, p *palette, label string, body func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Text(c, label).FontSize(13).Width(170).Shrink(0).TextColor(p.Text3).Wrap()
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(body)
	})
}

// pgConfLink is the web UI's accent link; it can sit inside a RichText.
func pgConfLink(c *ui.Context, p *palette, label string) bool {
	l := ui.Text(c, label).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label)
	if l.Hovered() {
		l.Underline()
	}
	return l.Clicked()
}

// pgConfRef names an object in monospace and opens it.
func (a *App) pgConfRef(c *ui.Context, p *palette, r Ref, label string) {
	label = orDefault(label, r.Name)
	l := ui.Text(c, label).Font(fontMono).FontSize(12).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label("Open " + r.Kind + " " + r.Name)
	if l.Hovered() {
		l.Underline()
	}
	if l.Clicked() {
		a.openRef(r.Kind, r.Group, r.Namespace, r.Name)
	}
}

func pgConfNote(c *ui.Context, p *palette, text string) {
	ui.Text(c, text).FontSize(13).TextColor(p.Text3).Wrap().MinWidth(0).Selectable()
}

// pgConfRich is a wrapping line made of plain text, names and links.
func pgConfRich(c *ui.Context, color ui.Color, body func()) {
	ui.RichText(c).FontSize(12).LineHeight(1.5).TextColor(color).Wrap().MinWidth(0).Children(body)
}

// pgConfStale says that the last read failed while an earlier answer shows.
func pgConfStale(c *ui.Context, p *palette, errs ...error) {
	for _, err := range errs {
		if err != nil {
			ui.Row(c).Gap(6).AlignItems(ui.Start).MinWidth(0).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(toneInk(p, ToneDegraded)).Shrink(0)
				ui.Text(c, "Last refresh failed: "+clipText(err.Error(), 160)+" · showing the last answer").FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
			})
			return
		}
	}
}

// ---- Connect

func pgSnippet(c *ui.Context, p *palette, text, label string) {
	ui.Row(c).Gap(8).Padding(4, 8).Radius(6).Background(p.Elevated).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
		setCopy(c.Key("copy"), text, "Copy "+label)
	})
}

func pgStep(c *ui.Context, p *palette, n int, title string, body func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Row(c).Size(20, 20).Radius(10).Background(p.Elevated).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, fmt.Sprint(n)).FontSize(12).FontWeight(500).TextColor(p.Text2)
		})
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Text).Wrap()
			body()
		})
	})
}

var pgRoleLabel = map[string]string{"rw": "Read-write", "ro": "Read-only", "r": "Any instance", "pooler": "Pooler", "additional": "Additional"}

// cnpgConnectSection is how applications reach the cluster: the commands to
// connect, then its Services, database and credentials Secret, by name only.
func (a *App) cnpgConnectSection(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	cluster, st := d.read.Resource, &o.config
	info := pgConnectInfoOf(cluster, o.data.Objects["poolers"])
	ns, name := str(cluster, "metadata", "namespace"), str(cluster, "metadata", "name")
	kubeContext, source := a.pgKubeContext()
	primary := info.endpoints[0]
	secret := Ref{Kind: "Secret", Namespace: ns, Name: info.secret.value}
	code := func(text string) { ui.Text(c, text).Font(fontMono) }

	ui.Column(c).Gap(14).MinWidth(0).Children(func() {
		if info.database.value == "" {
			setText(c, p, "The Cluster declares no application database (spec.bootstrap.initdb), so Radar can’t write the commands. The addresses below still apply.")
		} else {
			ui.Row(c.Key("from")).Children(func() {
				a.segments(c, []string{"From this computer", "From inside the cluster"}, nil, &st.from)
			})
			password := func(n int) {
				pgStep(c.Key("password"), p, n, "Get the password", func() {
					pgSnippet(c, p, pgPasswordCommand(info.secret.value, ns, kubeContext), "password command")
					pgConfRich(c, p.Text3, func() {
						ui.Text(c, "From Secret ")
						a.pgConfRef(c, p, secret, "")
						ui.Text(c, ", key ")
						code("password")
						ui.Text(c, ". Needs access to that Secret; Radar never reads it.")
					})
				})
			}
			if st.from == 0 {
				pgStep(c.Key("forward"), p, 1, "Forward the database to this computer", func() {
					pgSnippet(c, p, pgForwardCommand(primary, ns, kubeContext), "port-forward command")
					where := "Uses your current kubectl context."
					if kubeContext != "" {
						where = "Context as named in your kubeconfig" + cond(source != "", " ("+source+")", "") + "; kubectl must read the same kubeconfig file."
					}
					setHint(c, p, fmt.Sprintf("Keep it running; local port %d must be free. %s", cnpgPort, where))
				})
				password(2)
				local := primary
				local.host, local.port = "127.0.0.1", cnpgPort
				pgStep(c.Key("connect"), p, 3, "Connect, in another terminal", func() {
					pgSnippet(c.Key("psql"), p, pgPsqlCommand(local, info), "local psql command")
					pgSnippet(c.Key("uri"), p, pgConnectionURI(local, info), "local connection string")
					pgConfRich(c, p.Text3, func() {
						ui.Text(c, "psql asks for the password. In the connection string, replace ")
						code("<password>")
						ui.Text(c, ".")
					})
				})
			} else {
				password(1)
				pgStep(c.Key("connect"), p, 2, "Connect", func() {
					pgSnippet(c.Key("uri"), p, pgConnectionURI(primary, info), "connection string")
					pgSnippet(c.Key("psql"), p, pgPsqlCommand(primary, info), "psql command")
					pgConfRich(c, p.Text3, func() {
						code(primary.name)
						ui.Text(c, cond(info.replicaCluster, " reaches the designated primary, which only replays and refuses writes until this replica cluster is promoted.",
							" always reaches the primary, for reads and writes."))
						if slices.ContainsFunc(info.endpoints, func(e pgEndpoint) bool { return e.role == "ro" }) {
							ui.Text(c, " Read-only traffic can use ")
							code(name + "-ro")
							ui.Text(c, ".")
						}
						ui.Text(c, " Applications usually read the password from the Secret rather than a command.")
					})
				})
			}
		}

		pgConfHeading(c.Key("addresses"), p, "Addresses and credentials", "from the Cluster spec · availability from HA evidence")
		unread := ""
		switch {
		case o.ha.err != nil:
			unread = "Availability could not be read: " + o.ha.err.Error()
		case !o.ha.ok:
			unread = "Reading availability…"
		}
		pgConfFact(c.Key("services"), p, "Services", func() {
			for _, ep := range info.endpoints {
				a.pgEndpointRow(c.Key(ep.role+"/"+ep.name), p, ns, ep, pgAvailability(ep, o.haFacts(), unread))
			}
			var off []string
			for _, t := range info.disabled {
				off = append(off, name+"-"+t)
			}
			if len(off) > 0 {
				setHint(c, p, "Disabled in spec.managed.services: "+strings.Join(off, ", "))
			}
			if o.row == nil || !o.row.PoolersKnown {
				setHint(c, p, "No access to Poolers: one may also front this cluster.")
			}
			if info.replicaCluster {
				setHint(c, p, "A replica cluster: every Service reaches instances that only replay until it is promoted.")
			}
		})
		sourced := func(label string, v pgSourced) {
			pgConfFact(c.Key(label), p, label, func() {
				if v.value == "" {
					setHint(c, p, "Unknown · "+v.source)
					return
				}
				ui.Row(c).Children(func() { mono(c, v.value, p.Text).Tooltip(v.source) })
			})
		}
		sourced("Database", info.database)
		sourced("Owner", info.owner)
		pgConfFact(c.Key("credentials"), p, "Credentials", func() {
			ui.Row(c).Tooltip(info.secret.source + "; Radar does not read it").Children(func() { a.pgConfRef(c, p, secret, "") })
		})
	})
}

func (a *App) pgEndpointRow(c *ui.Context, p *palette, ns string, ep pgEndpoint, av pgSourced) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).PaddingBottom(6).MinWidth(0).Children(func() {
		ui.Text(c, pgRoleLabel[ep.role]).FontSize(12).Width(84).Shrink(0).TextColor(p.Text3)
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
			r := Ref{Kind: "Service", Namespace: ns, Name: ep.name}
			if ep.role == "pooler" {
				r.Kind, r.Group = "Pooler", cnpgGroup
			}
			a.pgConfRef(c, p, r, fmt.Sprintf("%s:%d", ep.host, ep.port))
			setSmall(c, p, ep.selects)
			// "Not checked" carries its reason in line; a known answer keeps its
			// source on hover.
			if av.value == pgNotChecked {
				setSmall(c, p, av.value+" · "+av.source)
			} else {
				ui.Text(c, av.value).FontSize(12).TextColor(p.Text2).Tooltip(av.source)
			}
			if ep.portFromTemplate {
				setHint(c, p, "port from serviceTemplate")
			}
		})
		l := ui.Row(c).Shrink(0).Tooltip("Radar's check of this Service's path: endpoints, ready Pods and the NetworkPolicy rules in the way. It does not log in to PostgreSQL.")
		l.Children(func() {
			if pgConfLink(c, p, "Reachability →") {
				a.openRef("Service", "", ns, ep.name)
				a.openFull(tabReach)
			}
		})
	})
}

// ---- The tab

func (a *App) cnpgConfigTab(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	cluster := d.read.Resource
	info := pgConnectInfoOf(cluster, o.data.Objects["poolers"])
	var services, poolers []string
	for _, e := range info.endpoints {
		if e.role == "pooler" {
			poolers = append(poolers, e.name)
		} else {
			services = append(services, e.name)
		}
	}
	fronts := "not read"
	if o.row != nil && o.row.PoolersKnown {
		fronts = orDefault(strings.Join(poolers, ", "), "none")
	}
	cnpgScroll(c, func() {
		if o.ha.ok {
			pgConfStale(c.Key("stale-ha"), p, o.ha.err)
		}
		if o.loaded {
			pgConfStale(c.Key("stale"), p, o.err)
		}
		pgConfPanel(c.Key("connect"), p, func() {
			summary := "Services " + strings.Join(services, ", ") + " · poolers " + fronts + " · database " + orDefault(info.database.value, "unknown")
			pgConfFold(c, p, d, "Connect", "", summary, false, func() { a.cnpgConnectSection(c, p, d) })
		})
		pgConfPanel(c.Key("parameters"), p, func() { a.pgParameters(c, p, d) })
		for _, card := range pgDeclaredSettings(cluster) {
			pgConfPanel(c.Key("declared/"+card.title), p, func() {
				pgConfHeading(c, p, card.title, "")
				for i, f := range card.facts {
					pgConfFact(c.Key(i), p, f.label, func() { a.pgDeclaredValue(c, p, d, f) })
				}
				if card.tab != "" {
					ui.Row(c.Key("more")).Children(func() {
						if pgConfLink(c, p, card.link) {
							a.setTab(card.tab)
						}
					})
				}
			})
		}
		pgConfPanel(c.Key("certificates"), p, func() { a.pgCertificatesSection(c, p, d) })
		pgConfPanel(c.Key("labels"), p, func() { pgLabelsSection(c, p, d) })
	})
}

func (a *App) pgDeclaredValue(c *ui.Context, p *palette, d *detailState, f pgDeclaredFact) {
	if len(f.refs) > 0 {
		ui.Row(c).Wrap().Gap(12).MinWidth(0).Children(func() {
			for i, r := range f.refs {
				ui.Row(c.Key(i)).MinWidth(0).AlignItems(ui.Center).Children(func() {
					a.pgConfRef(c, p, r.Ref, "")
					if r.after != "" {
						ui.Text(c, r.after).FontSize(13).TextColor(p.Text).SingleLine()
					}
				})
			}
		})
	}
	if f.value != "" {
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			t := ui.Text(c, f.value+cond(f.toScreen != "", " ·", "")).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			if f.toScreen == "" {
				t.Grow(1).Basis(0)
			} else if pgConfLink(c, p, f.toScreen+" →") {
				a.cnpgClusterScreen(f.toScreen, d.namespace, d.name)
			}
		})
	}
	if f.more != "" {
		setSmall(c, p, f.more)
	}
	setHint(c, p, cond(f.raw != "", f.raw+" · "+f.path, f.path))
}

// cnpgClusterScreen opens a workspace screen narrowed to one cluster.
func (a *App) cnpgClusterScreen(tab, namespace, name string) {
	a.cnpg.openTab(tab, namespace+"/"+name)
	a.showPage(pageCNPG)
}

func (a *App) pgParameters(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	st, cluster := &o.config, d.read.Resource
	// Reading them opens a session on every instance, so it happens once per
	// visit and again only after a write.
	now := time.Now()
	if now.Sub(st.seen) > 30*time.Second {
		delete(o.due, "parameters")
	}
	st.seen = now
	pollRead(a, o.due, "parameters", &st.params, 365*24*time.Hour, func(ctx context.Context) (cnpgsvc.CNPGParametersResponse, error) {
		return a.client.CNPGParameters(ctx, d.namespace, d.name)
	}, nil)
	q := &st.params
	declared := pgDeclaredParams(cluster)
	scope := pgParamsScope{declared: n64(cluster, "spec", "instances"), expected: pgTextList(dig(cluster, "status", "instanceNames"))}
	if ha := o.haFacts(); ha != nil {
		for _, pod := range ha.ExpectedInstances {
			if !slices.Contains(scope.expected, pod) {
				scope.expected = append(scope.expected, pod)
			}
		}
	}
	resp := q.data
	if !q.ok {
		resp = cnpgsvc.CNPGParametersResponse{Declared: declared}
	}
	v := pgParamsViewOf(resp, declared, scope)

	unavailable := ""
	switch {
	case !q.ok && q.err != nil:
		unavailable = "Not read: " + q.err.Error()
	case !q.ok:
		unavailable = "Not read: reading each instance…"
	case resp.State == "denied":
		unavailable = "Reading instance values needs " + orDefault(grantText(resp.Permission.Grant), "create pods/exec in namespace "+d.namespace) + "."
	case resp.Error != "":
		unavailable = "Not read: " + resp.Error
	}

	pgConfHeading(c.Key("head"), p, "PostgreSQL parameters", "spec.postgresql.parameters")
	if q.ok {
		pgConfStale(c.Key("stale"), p, q.err)
	}
	if unavailable != "" {
		pgConfNote(c.Key("unavailable"), p, unavailable)
	} else if len(declared) > 0 {
		ui.Text(c.Key("summary"), v.summary.Text).FontSize(13).TextColor(cnpgInk(p, v.summary)).Wrap().MinWidth(0).Selectable()
	}
	if len(declared) == 0 {
		pgConfNote(c.Key("none"), p, "No parameters declared in spec.postgresql.parameters.")
		return
	}
	cell := func(i int, basis float32, body func()) {
		ui.Column(c.Key(i)).Grow(basis).Basis(0).MinWidth(0).Gap(2).Children(body)
	}
	widths := []float32{3, 2.5, 4, 3}
	ui.Column(c.Key("table")).MinWidth(0).Children(func() {
		ui.Row(c).Gap(16).PaddingY(6).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			for i, h := range []string{"Parameter", "Declared", "Reported by instance", "A change applies on"} {
				cell(i, widths[i], func() { small(c, strings.ToUpper(h), p.Text3).FontWeight(500) })
			}
		})
		for i, r := range v.rows {
			ui.Row(c.Key(r.name)).Gap(16).PaddingY(6).AlignItems(ui.Start).BorderWidth(0, 0, cond[float32](i < len(v.rows)-1, 1, 0), 0).BorderColor(p.Border.Alpha(0.6)).MinWidth(0).Children(func() {
				cell(0, widths[0], func() { mono(c, r.name, p.Text).SingleLine().MinWidth(0).Tooltip(r.name) })
				cell(1, widths[1], func() {
					if r.declared == "" {
						setHint(c, p, "(empty)")
						return
					}
					ui.Text(c, r.declared).Font(fontMono).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
				})
				cell(2, widths[2], func() {
					if len(v.read) > 0 {
						pgReportedValue(c, p, r, len(v.read), pgUnreadText(resp, q.ok, r))
					}
				})
				cell(3, widths[3], func() {
					if len(v.read) > 0 {
						setSmall(c, p, r.takesEffect)
					}
				})
			})
		}
	})
	if q.ok && len(v.read) > 0 {
		when := "just now"
		if t := parseTime(resp.SampledAt); !t.IsZero() {
			when = ago(t)
		}
		setHint(c.Key("how"), p, "Read "+when+" from a new Radar session on each of "+strings.Join(pgSettingsPods(v.read), ", ")+
			". A role, database or client can set its own value for a parameter a session can change. PostgreSQL normalizes units and boolean spellings (such as false to off), so different text alone does not mean a different value.")
	}
	if len(resp.Skipped) > 0 {
		setHint(c.Key("skipped"), p, "Not read (not a parameter name): "+strings.Join(resp.Skipped, ", ")+".")
	}
	if n := resp.Omitted; n > 0 {
		setHint(c.Key("omitted"), p, fmt.Sprintf("%d %s not sampled.", n, cond(n == 1, "declaration was", "declarations were")))
	}
	if len(v.unread) > 0 {
		var why []string
		for _, i := range v.unread {
			why = append(why, i.Pod+" ("+orDefault(i.Error, i.State)+")")
		}
		setHint(c.Key("unread"), p, "Not read on "+strings.Join(why, ", ")+".")
	}
}

// pgUnreadText is why no instance's value is there for a declared parameter,
// once an instance answered.
func pgUnreadText(resp cnpgsvc.CNPGParametersResponse, ok bool, r pgParamRow) string {
	switch {
	case slices.Contains(resp.Skipped, r.name):
		return "Not read: not a parameter name"
	case !ok:
		return "Not read: request failed"
	case !slices.ContainsFunc(resp.Declared, func(v cnpgsvc.CNPGParameterValue) bool { return strings.EqualFold(v.Name, r.name) }):
		return "Not sampled"
	}
	return pgNotReported
}

const pgNotReported = "Not reported"

func pgReportedValue(c *ui.Context, p *palette, r pgParamRow, read int, unread string) {
	shown := func(v string) string { return orDefault(v, "(empty)") }
	var pods, each []string
	for _, v := range r.values {
		pods, each = append(pods, v.pod), append(each, v.pod+": "+shown(v.value))
	}
	warn := toneInk(p, ToneDegraded)
	switch {
	case r.differs:
		ui.Text(c, strings.Join(each, " · ")).FontSize(12).TextColor(warn).Wrap().MinWidth(0).Selectable()
	case len(r.values) > 0:
		ui.Text(c, shown(r.values[0].value)).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
		if len(r.pendingRestart) > 0 || len(r.unreported) > 0 || len(r.values) != read {
			setHint(c, p, "on "+strings.Join(pods, ", "))
		}
	case r.setByClient:
		setHint(c, p, "Set by each connection, so not readable here")
	default:
		setHint(c, p, unread)
	}
	if r.sameBoolean() {
		setHint(c, p, "same as declared")
	}
	if r.source != "" && r.source != "configuration file" && !r.setByClient {
		setHint(c, p, "source: "+r.source)
	}
	if len(r.pendingRestart) > 0 {
		ui.Text(c, "Restart pending on "+strings.Join(r.pendingRestart, ", ")).FontSize(12).TextColor(warn).Wrap().MinWidth(0)
	}
	if len(r.unreported) > 0 && unread == pgNotReported {
		setHint(c, p, "Not reported by "+strings.Join(r.unreported, ", "))
	}
}

func (a *App) pgCertificatesSection(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	ha := o.haFacts()
	if ha == nil {
		pgConfHeading(c, p, "Certificates", "")
		pgConfNote(c, p, cond(o.ha.err != nil, "Certificates could not be read: "+fmt.Sprint(o.ha.err), "Reading certificates…"))
		return
	}
	views := pgCertViews(ha.Certificates, time.Now())
	summary, attention := pgCertSummary(views)
	pgConfFold(c, p, d, "Certificates", "", summary, attention, func() {
		pgConfFact(c, p, "Expiry", func() {
			if len(views) == 0 {
				setHint(c, p, "No expiry reported by the operator")
				return
			}
			for _, v := range views {
				tone := fact{Tone: v.tone, Unknown: !v.dated}
				pgConfRichRow(c.Key(v.Secret), func() {
					a.pgConfRef(c, p, Ref{Kind: "Secret", Namespace: d.namespace, Name: v.Secret}, "")
					ui.Text(c, v.text()).FontSize(12).TextColor(cnpgInk(p, tone))
					user := v.Renewal != "operator"
					ui.Text(c, cond(user, "· you renew it (spec.certificates)", "· CloudNativePG renews it")).FontSize(12).TextColor(p.Text2)
					switch {
					case v.Renewal != "user":
					case v.CertManager != nil:
						ui.Text(c, "· cert-manager").FontSize(12).TextColor(p.Text2)
						a.pgConfRef(c, p, Ref{Kind: "Certificate", Group: "cert-manager.io", Namespace: d.namespace, Name: v.CertManager.Certificate}, "")
					case v.Metadata != nil && v.Metadata.State == "ok":
						small(c, "· not issued by cert-manager", p.Text3)
					default:
						small(c, "· issuer unknown ("+pgReadText(v.Metadata, "Secret metadata")+")", p.Text3)
					}
				})
			}
			setHint(c, p, "status.certificates.expirations")
		})
	})
}

// pgConfRichRow lays short texts and links in a line that wraps between them.
func pgConfRichRow(c *ui.Context, body func()) {
	ui.Row(c).Wrap().Gap(4).AlignItems(ui.Center).MinWidth(0).Children(body)
}

func pgLabelsSection(c *ui.Context, p *palette, d *detailState) {
	labels, notes := strMap(d.read.Resource, "metadata", "labels"), strMap(d.read.Resource, "metadata", "annotations")
	summary := fmt.Sprintf("%d labels · %d annotations", len(labels), len(notes))
	pgConfFold(c, p, d, "Labels and annotations", "", summary, false, func() {
		pgConfHeading(c.Key("labels"), p, "Labels", "")
		if len(labels) == 0 {
			pgConfNote(c.Key("no-labels"), p, "No labels")
		}
		chips(c, pairs(labels))
		pgConfHeading(c.Key("annotations"), p, "Annotations", "")
		if len(notes) == 0 {
			pgConfNote(c.Key("no-annotations"), p, "No annotations")
		}
		for _, k := range slices.Sorted(maps.Keys(notes)) {
			ui.Column(c.Key("a/" + k)).Gap(2).MinWidth(0).Children(func() {
				setHint(c, p, k)
				ui.Text(c, notes[k]).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			})
		}
	})
}
