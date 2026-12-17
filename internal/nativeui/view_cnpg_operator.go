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
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	"sigs.k8s.io/yaml"
)

// The Operator screen (web/src/components/cnpg/CNPGOperator.tsx,
// CNPGOperatorDiagnosis.tsx).

func (a *App) cnpgOperatorScreen(c *ui.Context, _ *theme.Tokens) {
	v := a.cnpg
	p := a.pal()
	op := a.pgScreens().operator
	if !a.switching() && v.due != nil {
		pgScreenPoll(a, v.due, "operator-detail", op, time.Minute, func(ctx context.Context) (cnpgsvc.CNPGOperatorResponse, error) {
			var out cnpgsvc.CNPGOperatorResponse
			err := a.client.do(ctx, http.MethodGet, "/cnpg/operator", nil, &out)
			return out, err
		})
	}
	pgScreenBody(c, func() {
		a.pgScreenCoverage(c, p, &v.cnpgSource, []string{"clusters", "imageCatalogs", "clusterImageCatalogs"}, "", false)
		pgScreenStale(c, p, op.err, op.ok, op.at)
		switch {
		case op.ok:
			pgScreenOperatorCurrent(c.Key("state"), p, pgScreenOperatorSummary(&op.data, v.fleet.Rows, time.Now()))
			a.pgScreenOperatorComponents(c.Key("components"), p, op.data.Components)
			for i := range op.data.Diagnosis {
				d := &op.data.Diagnosis[i]
				a.pgScreenOperatorDiagnosis(c.Key("diagnosis:"+d.Namespace+"/"+d.Deployment), p, d)
			}
		case op.err != nil:
			pgScreenNotice(c.Key("failed"), p, func() {
				ui.Text(c, "Operator details could not be loaded: "+op.err.Error()).FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			})
		default:
			ui.Column(c.Key("loading")).Height(128).Shrink(0).Children(func() { pgScreenLoading(c, p, "Loading operator…") })
		}
		a.pgScreenOperatorCatalogs(c.Key("catalogs"), p)
		if op.ok && len(op.data.Config) > 0 {
			ui.Column(c.Key("config")).Gap(10).Shrink(0).MinWidth(0).Children(func() {
				ui.Text(c, "Operator configuration").FontSize(14).FontWeight(600).TextColor(p.Text)
				for i := range op.data.Config {
					k := &op.data.Config[i]
					a.pgScreenOperatorConfig(c.Key(k.Kind+"/"+k.Namespace+"/"+k.Name), p, k)
				}
			})
		}
	})
}

func pgScreenOperatorCurrent(c *ui.Context, p *palette, s pgScreenOperatorState) {
	ui.Column(c).Gap(6).Padding(12, 16).Radius(12).Border(1, p.Border).Background(p.Surface).Shrink(0).MinWidth(0).Children(func() {
		ui.Text(c, "Current state").FontSize(14).FontWeight(600).TextColor(p.Text)
		for i, f := range s.concerns {
			ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
				ui.Box(c).PaddingTop(6).Shrink(0).Children(func() { cnpgDot(c, p, f) })
				ui.Text(c, f.Text).FontSize(14).TextColor(cond(f.Tone == ToneNeutral, p.Text2, cnpgInk(p, f))).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
			})
		}
		if len(s.confirmed) > 0 {
			ui.Text(c.Key("ok"), cond(len(s.concerns) == 0, "No concerns in what Radar read: ", "Otherwise: ")+strings.Join(s.confirmed, ", ")+".").
				FontSize(14).TextColor(p.Text2).Wrap().MinWidth(0)
		}
		for _, u := range s.unread {
			pgScreenSub(c.Key(u), p, u)
		}
	})
}

func (a *App) pgScreenOperatorComponents(c *ui.Context, p *palette, comps []cnpgsvc.CNPGOperatorComponent) {
	now := time.Now()
	rows := make([]pgScreenRow, len(comps))
	for i := range comps {
		k := &comps[i]
		name := "CloudNativePG operator"
		if k.Role != "operator" {
			name = orDefault(k.PluginName, "Plugin")
		}
		var open func()
		if k.Deployment != "" {
			open = func() { a.openRef("Deployment", "apps", k.Namespace, k.Deployment) }
		}
		rows[i] = pgScreenRow{key: k.Namespace + "/" + k.Deployment + "/" + orDefault(k.PluginName, k.Role), label: name, open: open,
			active: k.Deployment != "" && a.pgScreenInspected("Deployment", "apps", k.Namespace, k.Deployment),
			cells: []func(){
				func() {
					pgScreenText(c, name, p.Text).FontWeight(500)
					pgScreenSub(c, p, cond(k.Role == "operator", "controller manager", "CNPG-I plugin"))
				},
				func() {
					tip := orDefault(k.Image, "No image recorded")
					if k.Version == "" {
						pgScreenText(c, "Unknown", p.Text3).Tooltip(tip)
						return
					}
					pgScreenMono(c, p, k.Version).Tooltip(tip)
				},
				func() { pgScreenComponentReady(c, p, k, now) },
				func() {
					if k.Deployment == "" {
						pgScreenText(c, "No Deployment matches its Service", p.Text3)
					} else {
						ui.Row(c).Gap(5).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
							ui.Text(c, "Deployment").FontSize(14).TextColor(p.Text)
							pgScreenMono(c, p, k.Deployment)
						})
					}
					pgScreenSub(c, p, k.Namespace)
				},
			}}
	}
	pgScreenSection(c, p, "Operator and plugins", "No operator or plugin Deployments found in the namespaces you can read.", "", 760,
		[]pgScreenCol{{title: "Component", share: 30}, {title: "Version", share: 14}, {title: "Ready", share: 24}, {title: "Workload", share: 32}}, rows)
}

func pgScreenComponentReady(c *ui.Context, p *palette, k *cnpgsvc.CNPGOperatorComponent, now time.Time) {
	if k.ReadyReplicas == nil || k.Replicas == nil {
		pgScreenText(c, "Unknown", p.Text3)
		return
	}
	if *k.Replicas == 0 {
		webBadge(c, "Scaled to 0", ToneDegraded)
		return
	}
	tone := ToneHealthy
	if *k.ReadyReplicas < *k.Replicas {
		tone = cond(*k.ReadyReplicas == 0, ToneUnhealthy, ToneDegraded)
	}
	webBadge(c, fmt.Sprintf("%d/%d ready", *k.ReadyReplicas, *k.Replicas), tone)
	history, recent := pgScreenRestartHistory(k, now)
	switch {
	case history != "":
		pgScreenSub(c, p, history).TextColor(cond(recent, p.Warning, p.Text3))
	case k.Pods != nil:
		pgScreenSub(c, p, "no restarts")
	case k.PodCoverage != nil && k.PodCoverage.State != "ok":
		pgScreenSub(c, p, "restarts not read"+pgScreenReason(": ", k.PodCoverage.Reason, ""))
	}
}

// pgScreenUnread says why one part of the diagnosis is missing.
func pgScreenUnread(c *ui.Context, p *palette, cov integration.ReadSource, what string) {
	text := what + " could not be read" + pgScreenReason(": ", cov.Reason, "")
	switch {
	case cov.State == "denied" && cov.Grant != nil:
		text = "No access to " + what + " · needs " + grantText(cov.Grant)
	case cov.State == "denied":
		text = "No access to " + what + " (needs a grant you do not have)"
	case cov.State == "notFound":
		text = what + " not found"
	}
	pgScreenText(c, text, p.Text3).Selectable()
}

func pgScreenMono(c *ui.Context, p *palette, text string) ui.Element {
	return ui.Text(c, text).Font(fontMono).FontSize(12.5).TextColor(p.Text).Wrap().MinWidth(0)
}

func (a *App) pgScreenOperatorDiagnosis(c *ui.Context, p *palette, d *cnpgsvc.CNPGOperatorDiagnosis) {
	first := true
	row := func(label string, body func()) {
		ui.Row(c.Key(label)).GapX(16).GapY(4).Wrap().Padding(10, 16).AlignItems(ui.Start).MinWidth(0).
			BorderWidth(cond[float32](first, 0, 1), 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, label).FontSize(14).TextColor(p.Text3).Width(160).Shrink(0)
			ui.Column(c).Gap(4).Grow(1).Basis(230).MinWidth(0).AlignItems(ui.Start).Children(body)
		})
		first = false
	}
	ui.Column(c).Gap(8).Shrink(0).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, "Operator diagnosis").FontSize(14).FontWeight(600).TextColor(p.Text).Shrink(0)
			small(c, "Deployment "+d.Deployment+" in "+d.Namespace, p.Text3).Grow(1).Basis(0).MinWidth(0)
			if setLink(c, p, "logs", "Operator logs", false) {
				a.pgScreenOpenPage("Deployment", "apps", d.Namespace, d.Deployment, tabLogs)
			}
		})
		ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
			row("Leader", func() { pgScreenOperatorLeader(c, p, d) })
			row("Watched namespaces", func() { a.pgScreenOperatorWatch(c, p, d) })
			row("Admission webhooks", func() { pgScreenOperatorWebhooks(c, p, d) })
			row("Reconcile errors", func() {
				if d.PodCoverage.State != "ok" {
					pgScreenUnread(c, p, d.PodCoverage, "the operator Pods")
					return
				}
				pgScreenOperatorReconcile(c, p, d.Reconcile)
			})
			row("Recent events", func() { pgScreenOperatorEvents(c, p, d) })
		})
	})
}

func pgScreenOperatorLeader(c *ui.Context, p *palette, d *cnpgsvc.CNPGOperatorDiagnosis) {
	l := &d.Leader
	if l.State == "disabled" {
		pgScreenText(c, "Leader election is off ("+l.Reason+"); run a single replica.", p.Text2)
		return
	}
	if l.State != "ok" {
		pgScreenUnread(c, p, l.ReadSource, strings.TrimSpace("Lease "+l.Lease))
		return
	}
	ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		webBadge(c, cond(l.Stale, "Not renewed", "Held"), cond(l.Stale, ToneUnhealthy, ToneHealthy))
		if l.HolderPod == "" {
			pgScreenText(c, "no holder", p.Text3)
			return
		}
		pgScreenMono(c, p, l.HolderPod)
		if !l.HolderIsCurrentPod {
			small(c, "not one of the Deployment’s current Pods", p.Text3)
		}
	})
	text := "Lease " + l.Lease
	if at := parseTime(l.RenewTime); !at.IsZero() {
		text += " · renewed " + ago(at)
	}
	if l.LeaseDurationSeconds != nil {
		text += fmt.Sprintf(" · duration %ds", *l.LeaseDurationSeconds)
	}
	if l.Transitions != nil {
		text += " · " + plural(int(*l.Transitions), "leader change", "leader changes")
	}
	if l.Stale {
		text += " · no operator instance is leading, so nothing reconciles"
	}
	pgScreenSub(c, p, text)
}

func (a *App) pgScreenOperatorWatch(c *ui.Context, p *palette, d *cnpgsvc.CNPGOperatorDiagnosis) {
	w := &d.Watch
	switch {
	case w.All:
		pgScreenText(c, "All namespaces", p.Text)
	case w.Unresolved != "":
		pgScreenText(c, w.Unresolved, p.Text2)
	default:
		pgScreenText(c, strings.Join(w.Namespaces, ", "), p.Text)
	}
	pgScreenSub(c, p, w.Source)
	if w.All || w.Unresolved != "" {
		return
	}
	var outside []string
	for _, r := range a.cnpg.fleet.Rows {
		if !slices.Contains(w.Namespaces, r.Namespace) {
			outside = append(outside, r.Namespace+"/"+r.Name)
		}
	}
	if len(outside) > 0 {
		pgScreenSub(c, p, "Not reconciled by this operator: "+strings.Join(outside, ", ")).TextColor(p.Text2)
	}
}

func pgScreenOperatorWebhooks(c *ui.Context, p *palette, d *cnpgsvc.CNPGOperatorDiagnosis) {
	block := func(key, head string, body func()) {
		ui.Column(c.Key(key)).Gap(2).MinWidth(0).FillWidth().AlignItems(ui.Start).PaddingBottom(4).Children(func() {
			ui.Text(c, head).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
			body()
		})
	}
	for _, cfg := range d.Webhooks {
		block(cfg.Name, cfg.Kind, func() {
			if cfg.State == "notFound" {
				pgScreenText(c, cfg.Name+" is missing: the operator recreates it at startup; until then CloudNativePG objects are not validated or defaulted.", p.Text2)
				return
			}
			if cfg.State != "ok" {
				pgScreenUnread(c, p, cfg.ReadSource, cfg.Name)
				return
			}
			var noCA, policies []string
			for _, w := range cfg.Webhooks {
				if !w.CABundleSet && !w.URL {
					noCA = append(noCA, w.Name)
				}
				if !slices.Contains(policies, w.FailurePolicy) {
					policies = append(policies, w.FailurePolicy)
				}
			}
			ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				pgScreenMono(c, p, cfg.Name)
				pgScreenText(c, "· "+plural(len(cfg.Webhooks), "webhook", "webhooks")+" · failurePolicy "+strings.Join(policies, ", "), p.Text)
			})
			if len(noCA) > 0 {
				pgScreenSub(c, p, "No CA bundle on "+strings.Join(noCA, ", ")+": the apiserver cannot verify the webhook, so calls fail.").TextColor(p.Text2)
			} else {
				pgScreenSub(c, p, "CA bundle set on every webhook")
			}
		})
	}
	for _, svc := range d.Services {
		name := svc.Namespace + "/" + svc.Name
		block("svc:"+name, "Service "+name, func() {
			if svc.State != "ok" || svc.ReadyEndpoints == nil {
				pgScreenUnread(c, p, svc.ReadSource, "its endpoints")
				return
			}
			if n := *svc.ReadyEndpoints; n > 0 {
				text := plural(n, "ready endpoint", "ready endpoints")
				if svc.NotReadyEndpoints != nil && *svc.NotReadyEndpoints > 0 {
					text += fmt.Sprintf(" · %d not ready", *svc.NotReadyEndpoints)
				}
				pgScreenText(c, text, p.Text)
				return
			}
			webBadge(c, "No ready endpoint", ToneUnhealthy)
			pgScreenSub(c, p, cond(pgScreenFailsClosed(d, name),
				"With failurePolicy Fail, every create or update of a CloudNativePG object is rejected until the operator is ready.",
				"Webhook calls are skipped (failurePolicy Ignore).")).TextColor(p.Text2)
		})
	}
}

func pgScreenOperatorReconcile(c *ui.Context, p *palette, pods []cnpgsvc.CNPGOperatorReconcilePod) {
	if len(pods) == 0 {
		pgScreenText(c, "No operator Pods visible", p.Text3)
		return
	}
	for _, pod := range pods {
		read := pod.State == "ok" || pod.State == "partial"
		ui.Column(c.Key(pod.Pod)).Gap(4).MinWidth(0).FillWidth().PaddingBottom(6).Children(func() {
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				pgScreenMono(c, p, pod.Pod)
				if pod.Leader {
					webBadge(c, "leader", ToneNeutral)
				}
				var notes []string
				if read {
					note := "counters since the operator container last started"
					if at := parseTime(pod.StartedAt); !at.IsZero() {
						note = "counters since the operator container started " + ago(at)
					}
					notes = append(notes, note)
				}
				if !pod.Leader {
					notes = append(notes, "only the leader reconciles")
				}
				if len(notes) > 0 {
					pgScreenSub(c, p, strings.Join(notes, " · "))
				}
			})
			if !read {
				pgScreenSub(c, p, orDefault(pod.Error, pod.State))
			} else {
				pgScreenReconcileTable(c, p, pod.Controllers)
			}
			if pod.Reason != "" {
				pgScreenSub(c.Key("reason"), p, pod.Reason)
			}
		})
	}
	pgScreenSub(c.Key("note"), p, "From controller-runtime metrics on the operator’s metrics port, read through pods/proxy. Errors are cumulative; a count that grows between refreshes is the signal.")
}

func pgScreenReconcileTable(c *ui.Context, p *palette, stats []cnpgsvc.CNPGOperatorControllerStats) {
	line := func(key string, top bool, cells ...func()) {
		ui.Row(c.Key(key)).PaddingY(3).BorderWidth(cond[float32](top, 1, 0), 0, 0, 0).BorderColor(p.Border).Children(func() {
			for i, cell := range cells {
				ui.Box(c.Key(i)).Grow(cond[float32](i == 0, 2, 1)).Basis(0).MinWidth(0).Children(cell)
			}
		})
	}
	count := func(n *float64, strong bool) func() {
		return func() {
			text := "—"
			if n != nil {
				text = pgScreenThousands(*n)
			}
			small(c, text, cond(strong, p.Text, p.Text2)).FontWeight(cond(strong, 500, 400))
		}
	}
	head := func(text string) func() { return func() { small(c, text, p.Text3) } }
	ui.Column(c.Key("stats")).MaxWidth(512).MinWidth(0).Children(func() {
		line("head", false, head("Controller"), head("Reconciles"), head("Errors"))
		for _, k := range stats {
			line("c:"+k.Controller, true, func() { mono(c, k.Controller, p.Text) }, count(k.Total, false), count(k.Errors, k.Errors != nil && *k.Errors > 0))
		}
	})
}

func pgScreenOperatorEvents(c *ui.Context, p *palette, d *cnpgsvc.CNPGOperatorDiagnosis) {
	if d.Events.State != "ok" {
		pgScreenUnread(c, p, d.Events.ReadSource, "events in "+d.Namespace)
		return
	}
	if len(d.Events.Items) == 0 {
		pgScreenText(c, "None retained for the operator’s Deployment, ReplicaSets or Pods", p.Text3)
		return
	}
	var events, rest []cnpgsvc.CNPGRecoveryEvent
	for _, e := range d.Events.Items {
		if e.Type == "Warning" {
			events = append(events, e)
		} else {
			rest = append(rest, e)
		}
	}
	events = append(events, rest...)
	for i, e := range events[:min(len(events), 8)] {
		text := " on " + e.Kind + " " + e.Name
		if at := parseTime(e.LastSeen); !at.IsZero() {
			text += " · " + ago(at)
		}
		if e.Count > 1 {
			text += fmt.Sprintf(" · ×%d", e.Count)
		}
		ui.Row(c.Key(i)).Gap(6).AlignItems(ui.Start).MinWidth(0).FillWidth().Children(func() {
			if e.Type == "Warning" {
				webBadge(c, "Warning", ToneDegraded)
			}
			ui.Text(c, e.Reason+text+": "+e.Message).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable().PaddingTop(3)
		})
	}
}

func (a *App) pgScreenOperatorCatalogs(c *ui.Context, p *palette) {
	v := a.cnpg
	catalogs, direct := pgScreenCatalogRows(v.data, v.fleet.Rows)
	rows := make([]pgScreenRow, len(catalogs))
	for i, k := range catalogs {
		rows[i] = pgScreenRow{key: k.kind + "/" + k.namespace + "/" + k.name, label: k.name, active: a.pgScreenInspected(k.kind, cnpgGroup, k.namespace, k.name),
			open: func() { a.openRef(k.kind, cnpgGroup, k.namespace, k.name) },
			cells: []func(){
				func() {
					pgScreenText(c, k.name, p.Text)
					pgScreenSub(c, p, k.kind)
				},
				func() {
					pgScreenText(c, cond(k.kind == "ClusterImageCatalog", "Cluster-wide", "Namespace "+k.namespace), p.Text)
				},
				func() {
					if len(k.images) == 0 {
						pgScreenText(c, "None", p.Text3)
					}
					for j, im := range k.images {
						ui.Row(c.Key(j)).Gap(8).MinWidth(0).FillWidth().AlignItems(ui.Start).Children(func() {
							ui.Text(c, fmt.Sprint(im.major)).Font(fontMono).FontSize(12.5).TextColor(p.Text3).Width(24).Shrink(0)
							pgScreenMono(c, p, im.image).Grow(1).Basis(0)
						})
					}
				},
				func() {
					if len(k.users) == 0 {
						pgScreenText(c, "No visible cluster", p.Text3)
						return
					}
					pgScreenText(c, strings.Join(k.users, ", "), p.Text)
				},
			}}
	}
	foot := "Used-by lists only clusters you can see; the catalog detail asks the server for every user."
	if len(direct) > 0 {
		foot += " Not using a catalog (direct imageName): " + strings.Join(direct, ", ") + "."
	}
	pgScreenSection(c, p, "Image catalogs", pgCoverageEmpty(pgScreenWorstCoverage(v.data, "imageCatalogs", "clusterImageCatalogs"), "image catalogs"), foot, 760,
		[]pgScreenCol{{title: "Catalog", share: 22}, {title: "Scope", share: 14}, {title: "Images", share: 40}, {title: "Used by", share: 24}}, rows)
}

const (
	pgScreenQueriesPreview = 8000
	pgScreenSettingPreview = 400
)

// pgScreenQueryCount counts the monitoring queries a ConfigMap defines, and is
// negative when the text does not parse.
func pgScreenQueryCount(text string) int {
	var m map[string]any
	if err := yaml.Unmarshal([]byte(text), &m); err != nil || m == nil {
		return -1
	}
	return len(m)
}

func (a *App) pgScreenOperatorConfig(c *ui.Context, p *palette, k *cnpgsvc.CNPGOperatorConfigRef) {
	st := k.CNPGOperatorConfigMapState
	missing := st != nil && st.Exists != nil && !*st.Exists
	open := func() { a.openRef(k.Kind, "", k.Namespace, k.Name) }
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c.Key("title")).Gap(8).Wrap().Padding(10, 16).AlignItems(ui.Center).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			small(c, k.Kind, p.Text3)
			name := ui.Text(c, k.Name).Font(fontMono).FontSize(13).TextColor(cond(missing, p.Text, p.AccentText)).Wrap().MinWidth(0)
			if !missing {
				name.Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(k.Kind + " " + k.Name)
				if name.Hovered() {
					name.Underline().UnderlineOffset(2)
				}
				if name.Clicked() {
					open()
				}
			}
			small(c, k.Namespace+" · "+cond(k.Purpose == "monitoring", "monitoring queries", "operator settings"), p.Text3)
		})
		ui.Column(c.Key("body")).Gap(6).Padding(10, 16).MinWidth(0).AlignItems(ui.Start).Children(func() {
			switch {
			case k.Kind == "Secret":
				pgScreenText(c, "Referenced by the operator. Secret contents are not shown here.", p.Text2)
			case missing:
				pgScreenText(c, "This referenced ConfigMap does not exist; settings from other sources are not shown here.", p.Text2)
			case st == nil || !st.Readable:
				reason := ""
				if st != nil {
					reason = st.Reason
				}
				pgScreenText(c, orDefault(reason, "Not readable with your access."), p.Text3)
			case k.Purpose == "monitoring":
				a.pgScreenOperatorQueries(c, p, k, st.Data["queries"], open)
			case len(st.Data) == 0:
				pgScreenText(c, "No keys set.", p.Text3)
			default:
				for _, key := range slices.Sorted(maps.Keys(st.Data)) {
					value := []rune(st.Data[key])
					if len(value) > pgScreenSettingPreview {
						value = append(value[:pgScreenSettingPreview:pgScreenSettingPreview], '…')
					}
					ui.Row(c.Key(key)).GapX(16).GapY(2).Wrap().AlignItems(ui.Start).MinWidth(0).FillWidth().Children(func() {
						ui.Text(c, key).Font(fontMono).FontSize(13).TextColor(p.Text2).Width(224).Shrink(0).SingleLine().Tooltip(key)
						ui.Text(c, string(value)).Font(fontMono).FontSize(13).TextColor(p.Text).Wrap().Grow(1).Basis(180).MinWidth(0).Selectable()
					})
				}
			}
		})
	})
}

func (a *App) pgScreenOperatorQueries(c *ui.Context, p *palette, k *cnpgsvc.CNPGOperatorConfigRef, queries string, open func()) {
	count := "Query count unavailable"
	if n := pgScreenQueryCount(queries); n >= 0 {
		count = plural(n, "query", "queries")
	}
	pgScreenText(c.Key("count"), count+" · ConfigMap "+k.Name, p.Text2)
	pgScreenFold(a.pgScreens(), c, p, "queries:"+k.Namespace+"/"+k.Name, "Query definitions", func() {
		text := []rune(queries)
		total := len(text)
		text = text[:min(total, pgScreenQueriesPreview)]
		ui.Scroll(c.Key("sql")).MaxHeight(320).FillWidth().Radius(6).Background(p.Base).Children(func() {
			ui.Text(c, string(text)).Font(fontMono).FontSize(12).TextColor(p.Text2).Padding(8, 10).Wrap().MinWidth(0).Selectable()
		})
		if total > pgScreenQueriesPreview {
			pgScreenSub(c.Key("cut"), p, "Preview truncated to 8,000 of "+pgScreenThousands(float64(total))+" characters.")
		}
		if setLink(c, p, "inspect", "Inspect ConfigMap "+k.Name+" →", false) {
			open()
		}
	})
}
