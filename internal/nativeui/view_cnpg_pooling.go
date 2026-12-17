package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// The Pooling screen (web/src/components/cnpg/CNPGPooling.tsx).

type pgScreenPooler struct {
	caps    pgScreenRead[cnpgsvc.CNPGPoolerCapabilitiesResponse]
	runtime pgScreenRead[cnpgsvc.CNPGPoolerRuntimeResponse]
}

// pgScreenPoolerReads keeps one Pooler's Deployment and PgBouncer reads
// current while its row is drawn.
func (a *App) pgScreenPoolerReads(namespace, name string) *pgScreenPooler {
	s := a.pgScreens()
	key := namespace + "/" + name
	r := s.poolers[key]
	if r == nil {
		r = &pgScreenPooler{}
		s.poolers[key] = r
	}
	if a.switching() || a.cnpg.due == nil {
		return r
	}
	path := cnpgPath("poolers", namespace, name)
	pgScreenPoll(a, a.cnpg.due, "pooler-caps:"+key, &r.caps, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGPoolerCapabilitiesResponse, error) {
		var out cnpgsvc.CNPGPoolerCapabilitiesResponse
		err := a.client.do(ctx, http.MethodGet, path+"/capabilities", nil, &out)
		return out, err
	})
	pgScreenPoll(a, a.cnpg.due, "pooler-runtime:"+key, &r.runtime, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGPoolerRuntimeResponse, error) {
		var out cnpgsvc.CNPGPoolerRuntimeResponse
		err := a.client.do(ctx, http.MethodGet, path+"/runtime", nil, &out)
		return out, err
	})
	return r
}

func pgScreenPoolerType(t string) string {
	switch t {
	case "ro":
		return "Standbys (read-only)"
	case "rw":
		return "Primary (read-write)"
	case "r":
		return "Any instance"
	case "":
		return "Not reported"
	}
	return t
}

func (a *App) cnpgPoolers(c *ui.Context, _ *theme.Tokens) {
	v := a.cnpg
	p := a.pal()
	s := a.pgScreens()
	pgScreenBody(c, func() {
		a.pgScreenCoverage(c, p, &v.cnpgSource, []string{"clusters", "poolers"}, "", false)
		a.pgClusterChip(c, p, s)
		var rows []pgScreenRow
		for _, o := range v.data.list("poolers") {
			ns, name, cluster := o.GetNamespace(), o.GetName(), specCluster(o)
			if s.cluster != "" && ns+"/"+cluster != s.cluster {
				continue
			}
			_, visible := v.row(ns, cluster)
			obj := o.Object
			rows = append(rows, pgScreenRow{key: ns + "/" + name, label: name, active: a.pgScreenInspected("Pooler", cnpgGroup, ns, name),
				open: func() { a.openRef("Pooler", cnpgGroup, ns, name) },
				cells: []func(){
					func() {
						pgScreenText(c, name, p.Text)
						pgScreenSub(c, p, ns)
					},
					func() {
						pgScreenText(c, orDefault(cluster, "—"), p.Text)
						if cluster != "" && !visible {
							pgScreenSub(c, p, "not visible in this scope")
						}
					},
					func() { pgScreenText(c, pgScreenPoolerType(str(obj, "spec", "type")), p.Text) },
					func() { pgScreenText(c, pgPoolMode(obj), p.Text) },
					func() { a.pgScreenPoolerReadinessCell(c, p, ns, name, pgPaused(obj)) },
					func() { a.pgScreenPoolerPressureCell(c, p, ns, name) },
				}})
		}
		pgScreenSection(c.Key("poolers"), p, "Poolers", pgCoverageEmpty(covOf(v.data.Coverage, "poolers"), "Poolers"),
			"Readiness is the Pooler’s Deployment (the Pooler status reports an operator count). Pressure is read live from each PgBouncer's metrics through the Kubernetes API proxy.",
			820, []pgScreenCol{{title: "Pooler", share: 16}, {title: "Target cluster", share: 15}, {title: "Type", share: 13}, {title: "Mode", share: 12},
				{title: "Readiness", share: 24}, {title: "Connection pressure", share: 20}}, rows)
	})
}

// pgClusterChip shows the cluster a screen is narrowed to, and the namespace
// filter.
func (a *App) pgClusterChip(c *ui.Context, p *palette, s *cnpgScreenState) {
	var chips []pgScreenChip
	if s.cluster != "" {
		chips = append(chips, pgScreenChip{"Cluster: " + s.cluster, func() { s.cluster = "" }})
	}
	a.pgScreenChips(c, p, chips)
}

func (a *App) pgScreenPoolerReadinessCell(c *ui.Context, p *palette, namespace, name string, paused bool) {
	r := a.pgScreenPoolerReads(namespace, name)
	f := pgScreenPoolerReadiness(nil)
	if r.caps.ok {
		f = pgScreenPoolerReadiness(&r.caps.data.Facts.Deployment)
	} else {
		f.Detail = cond(r.caps.err == nil, "reading Deployment…", "Deployment was not read")
	}
	ui.Row(c.Key("badges")).Gap(4).Wrap().Children(func() {
		webBadge(c, f.Text, f.Tone)
		if paused {
			webBadge(c, "Pause requested", ToneDegraded)
		}
	})
	pgScreenSub(c.Key("detail"), p, f.Detail)
	if !r.caps.ok {
		return
	}
	if r.runtime.ok {
		a.pgScreenPoolerScheduling(c, p, namespace, name, r.runtime.data.Pods)
	}
	pgScreenStale(c, p, r.caps.err, r.caps.ok, r.caps.at)
}

// pgScreenPoolerScheduling names the PgBouncer Pods that no node takes, by cause.
func (a *App) pgScreenPoolerScheduling(c *ui.Context, p *palette, namespace, name string, pods []cnpgsvc.CNPGPoolerPodRuntime) {
	var causes []string
	by := map[string][]cnpgsvc.CNPGPoolerPodRuntime{}
	for _, pod := range pods {
		if pod.SchedulingReason == "" {
			continue
		}
		cause := pgScreenSchedulerCause(pod.SchedulingReason)
		if by[cause] == nil {
			causes = append(causes, cause)
		}
		by[cause] = append(by[cause], pod)
	}
	for _, cause := range causes {
		ui.Column(c.Key("cause:" + cause)).Gap(2).MinWidth(0).FillWidth().AlignItems(ui.Start).Children(func() {
			ui.Text(c, "Cannot be scheduled: "+cause+".").FontSize(12).TextColor(p.Warning).Wrap().MinWidth(0)
			for _, pod := range by[cause] {
				ui.Column(c.Key(pod.Pod)).Gap(2).MinWidth(0).FillWidth().AlignItems(ui.Start).Children(func() {
					link := mono(c, pod.Pod, p.AccentText).MinWidth(0).MaxWidthPercent(100).TruncateMiddle().Cursor(ui.CursorPointer).
						Role(ui.RoleButton).Focusable().Label("Pod " + pod.Pod).Tooltip(pod.Pod)
					if link.Clicked() {
						a.openRef("Pod", "", namespace, pod.Pod)
					}
					pgScreenFold(a.pgScreens(), c, p, "sched:"+name+"/"+pod.Pod, "Scheduler message", func() {
						ui.Text(c, pod.SchedulingReason).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
					})
				})
			}
		})
	}
}

func (a *App) pgScreenPoolerPressureCell(c *ui.Context, p *palette, namespace, name string) {
	r := a.pgScreenPoolerReads(namespace, name).runtime
	if !r.ok {
		pgScreenText(c, cond(r.err == nil, "Reading…", "Unavailable"), p.Text3)
		return
	}
	pgScreenStale(c, p, r.err, r.ok, r.at)
	if r.data.Permission.Proxy == "denied" {
		pgScreenText(c.Key("none"), "No access", p.Text3)
		pgScreenSub(c, p, "needs get pods/proxy")
		return
	}
	pods := r.data.Pods
	k := pgScreenPoolerCoverage(pods)
	if len(k.reporting) == 0 {
		if len(pods) == 0 {
			pgScreenText(c, "Not measured: no PgBouncer answered", p.Text3)
		}
		for _, pod := range pods {
			ui.Column(c.Key(pod.Pod)).Gap(2).MinWidth(0).FillWidth().AlignItems(ui.Start).Children(func() {
				why := orDefault(pod.Reason, "PgBouncer did not answer")
				if pod.State == "denied" {
					why = "needs get pods/proxy"
				}
				pgScreenText(c, "Not measured: "+why, p.Text3)
				pgScreenSub(c, p, pod.Pod)
				if pod.Error != "" {
					pgScreenFold(a.pgScreens(), c, p, "measure:"+name+"/"+pod.Pod, "Measurement details", func() {
						ui.Text(c, pod.Error).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
					})
				}
			})
		}
		return
	}
	reporting := fmt.Sprintf("%d/%d pods reporting", len(k.reporting), len(pods))
	if len(k.pools()) == 0 {
		pgScreenText(c, k.empty, p.Text)
		pgScreenSub(c, p, orDefault(k.limitation, reporting))
		return
	}
	waiting := pgScreenPoolerPressure(k, pgScreenPoolerWaiting)
	busy := pgScreenPoolerPressure(k, pgScreenPoolerBusy)
	ui.Row(c.Key("pressure")).Wrap().GapX(4).Children(func() {
		part := func(f fact, what string) {
			t := ui.Text(c.Key(what), f.Text+what).FontSize(14).TextColor(cnpgInk(p, f)).SingleLine()
			if f.Source != "" {
				t.Tooltip(f.Source)
			}
		}
		part(waiting, " waiting ·")
		part(busy, " servers busy")
	})
	wait := pgScreenPoolerPressure(k, pgScreenPoolerMaxWait)
	var sub []string
	if !strings.HasPrefix(wait.Text, "0.0") && wait.Text != "Unknown" {
		sub = append(sub, "longest wait "+wait.Text)
	}
	sub = append(sub, reporting)
	if k.limitation != "" {
		sub = append(sub, k.limitation)
	}
	pgScreenSub(c, p, strings.Join(sub, " · "))
}
