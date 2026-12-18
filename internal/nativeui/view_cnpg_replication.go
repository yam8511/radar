package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The Replication tab (web/src/components/cnpg/CNPGReplicationTab.tsx,
// CNPGReplicationView.tsx): every instance with what Kubernetes says of its
// Pod and what PostgreSQL reports of its role, then the slots no instance
// accounts for, then what a switchover or failover would meet.

type cnpgReplicationState struct {
	// focus is the standby to scroll to, chosen in the relationship strip.
	focus string
}

// ---- Rules (runtimeModel.ts, lsn.ts)

const (
	// One WAL segment: a standby a segment behind is visibly catching up, not
	// just between acknowledgements.
	pgHABacklogDegraded  = 16 << 20
	pgHABacklogUnhealthy = 1 << 30
)

// pgHAOwnBacklog is a standby's distance by the position it reports itself.
// Positions on different timelines cannot be compared: after a failover a
// diverged standby can read as caught up.
func pgHAOwnBacklog(primary, standby *cnpgsvc.CNPGInstanceStatusFacts) *float64 {
	if primary == nil || standby == nil || primary.Timeline == nil || standby.Timeline == nil || *primary.Timeline != *standby.Timeline {
		return nil
	}
	return pgOpLSNDistance(primary.CurrentLsn, standby.ReplayLsn)
}

// pgHABacklogTone is the worse of the byte backlog and the replay delay.
func pgHABacklogTone(bytes, replayLag *float64) fact {
	f := fact{Unknown: bytes == nil}
	if bytes != nil {
		f.Tone = ToneHealthy
		if *bytes >= pgHABacklogUnhealthy {
			f.Tone = ToneUnhealthy
		} else if *bytes >= pgHABacklogDegraded {
			f.Tone = ToneDegraded
		}
	}
	if replayLag != nil {
		f = f.worstOf(fact{Tone: cnpgLagTone(*replayLag)})
	}
	return f
}

// pgHAHeadline is what a standby's card leads with, and the streaming state
// when something more pressing leads. A paused replay leads: the standby keeps
// receiving WAL, so "streaming" alone reads as healthy while nothing is applied.
func pgHAHeadline(inst *cnpgsvc.CNPGInstanceRuntime, rep *cnpgsvc.CNPGReplicationStatus, backlog fact, fenced, primaryRead bool) (head fact, secondary string) {
	streaming := ""
	if rep != nil {
		streaming = strings.Join(slices.DeleteFunc([]string{rep.State, rep.SyncState}, func(s string) bool { return s == "" }), " · ")
	}
	s := inst.Status.CNPGInstanceStatusFacts
	if s != nil && (s.RoleDetail == "replayPaused" || s.ReplayPaused) {
		head = fact{Tone: ToneDegraded}.worstOf(backlog)
		head.Text, head.Unknown = "replay paused", false
		if rep == nil && primaryRead && !fenced {
			streaming = "not connected to the primary"
		}
		return head, streaming
	}
	if rep != nil {
		backlog.Text = streaming
		return backlog, ""
	}
	if fenced {
		// The fence asks the operator to stop PostgreSQL; only the instance
		// manager reporting it down confirms that it did.
		text := "fenced · shutdown unverified"
		if inst.Status.State == "ok" {
			text = "fenced · PostgreSQL still answering"
		} else if strings.Contains(inst.Status.Error, "PostgreSQL is not running") {
			text = "fenced · PostgreSQL not running"
		}
		return fact{Text: text, Unknown: true}, ""
	}
	switch {
	case inst.Role == "unknown":
		return fact{Text: "role unknown", Unknown: true}, ""
	case primaryRead:
		// The primary has no row for it, so it receives nothing: a concern,
		// not an unknown.
		return fact{Text: "not connected to the primary", Tone: ToneDegraded}, ""
	}
	return fact{Text: "unknown", Unknown: true}, ""
}

func pgHANoStandby(cluster *unstructured.Unstructured) string {
	n, ok := num(cluster.Object, "spec", "instances")
	switch {
	case !ok:
		return "No standby is running."
	case n <= 1:
		return "Single instance: no replica to fail over to."
	}
	return fmt.Sprintf("No standby is running: spec.instances is %d, so %s expected. Nothing to fail over to until one joins.", n, cond(n == 2, "one standby is", fmt.Sprintf("%d standbys are", n-1)))
}

// pgHAMeasured says an instance manager reported anything at all.
func pgHAMeasured(rt *cnpgsvc.CNPGClusterRuntimeResponse) bool {
	return slices.ContainsFunc(rt.Instances, func(i cnpgsvc.CNPGInstanceRuntime) bool {
		s := i.Status.CNPGInstanceStatusFacts
		return answered(&i) && (s.CurrentLsn != "" || s.ReplayLsn != "" || s.Timeline != nil || s.Slots != nil)
	})
}

func pgHABytes(n *float64) string {
	if n == nil {
		return "—"
	}
	return cnpgBytes(*n)
}

// pgHASourceState words a source that did not answer in full, or is "".
func pgHASourceState(label, state, detail string) string {
	more := cond(detail != "", " · "+detail, "")
	switch state {
	case "ok":
		return ""
	case "denied":
		return label + ": no access (needs get pods/proxy)"
	case "partial":
		return label + ": partial" + more
	}
	return label + ": " + state + more
}

// ---- The slots

type pgHASlotRow struct {
	slot     cnpgsvc.CNPGSlotStatus
	instance string // waiting slots: the instance they are for
}

// pgHAOtherSlots are the slots no running standby accounts for: those kept
// for an expected instance, and the rest.
func pgHAOtherSlots(cluster *unstructured.Unstructured, primary *cnpgsvc.CNPGInstanceRuntime, running, expected []string) (waiting, others []pgHASlotRow) {
	not := func(names []string) []string {
		return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == primary.Pod })
	}
	running, expected = not(running), not(expected)
	for _, s := range primary.Status.Slots {
		who, waits := "", ""
		if s.Type == "physical" {
			who, waits = cnpgSlotInstance(cluster, s.Name, running), cnpgSlotInstance(cluster, s.Name, expected)
		}
		if who == "" && waits != "" {
			waiting = append(waiting, pgHASlotRow{s, waits})
		} else if who == "" {
			others = append(others, pgHASlotRow{slot: s})
		}
	}
	return waiting, others
}

// ---- The tab

// pgHACluster is an empty object until the fleet lists it: slot names then
// follow the operator's default prefix.
func (o *cnpgObject) pgHACluster() *unstructured.Unstructured {
	if o.row == nil {
		return &unstructured.Unstructured{Object: map[string]any{}}
	}
	return o.row.Cluster
}

func (a *App) cnpgReplicationTab(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	rt := o.rt()
	denied := rt != nil && rt.Permission.Proxy == "denied"
	cnpgScroll(c, func() {
		ui.Row(c.Key("head")).Gap(12).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, "Instances, replication and HA").FontSize(14).FontWeight(600).TextColor(p.Text)
			if rt != nil {
				at := ago(parseTime(rt.SampledAt))
				text := "No instance data yet; checked " + at
				if denied {
					text = "Live instance data needs access you do not have"
				} else if pgHAMeasured(rt) {
					text = "Live instance data · sampled " + at
				}
				small(c.Key("at"), text, p.Text3)
			}
			ui.Box(c.Key("gap")).Grow(1)
			if pgHALink(c.Key("history"), p, "Replication history →") {
				a.openCNPGHistory(d, "replication")
			}
		})
		a.pgHAVerdict(c.Key("serving"), p, d, cnpgServing, true)
		a.cnpgVerdict(c.Key("replication"), p, d, cnpgReplicating)
		pgHARefreshFailed(c.Key("stale-runtime"), p, o.runtime, parseTime(o.runtime.data.SampledAt))
		pgHARefreshFailed(c.Key("stale-ha"), p, o.ha, parseTime(o.ha.data.SampledAt))
		switch {
		case rt == nil && o.runtime.err == nil:
			small(c.Key("reading"), "Reading live state…", p.Text3)
		case rt == nil:
			pgScreenNotice(c.Key("failed"), p, func() {
				ui.Text(c, "Live instance data could not be loaded: "+pgHAErr(o.runtime.err)).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
			})
		case denied:
			a.pgHAPodsOnly(c.Key("pods"), p, d)
			cnpgCard(c.Key("denied"), p, "Live replication", nil, func() {
				pgHADenied(c, p, "Streaming state, WAL positions, backlog and replication slots",
					orDefault(grantText(rt.Permission.Grant), "get pods/proxy in namespace "+d.namespace))
			})
		default:
			a.pgHAInstances(c.Key("instances"), p, d, rt)
			a.pgHASlotsCard(c.Key("slots"), p, d, rt)
		}
		ui.Column(c.Key("ha")).Padding(12, 16).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
			a.pgHAAvailability(c, p, d)
		})
	})
}

// pgHADenied: denied is not zero, so it names what is missing and the grant.
func pgHADenied(c *ui.Context, p *palette, what, grant string) {
	ui.Column(c).Gap(8).Padding(14).Radius(10).Border(1, p.Border).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Lock()).FontSize(15).TextColor(p.Text2)
			ui.Text(c, "No access to live instance data").FontSize(13).FontWeight(500).TextColor(p.Text)
		})
		ui.Text(c, what+" are read from each instance through the Kubernetes API proxy, which your identity may not use. These readings are unavailable.").
			FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0)
		ui.Box(c).Padding(6, 10).Radius(6).Background(p.Elevated).MinWidth(0).Children(func() {
			pgHACode(c, "requires: "+grant, p.Text).Selectable()
		})
	})
}

func (a *App) pgHAPodsOnly(c *ui.Context, p *palette, d *detailState) {
	ha := d.pg().haFacts()
	cnpgCard(c, p, "Instances", nil, func() {
		switch {
		case ha == nil:
			small(c, "Reading instance Pods…", p.Text3)
		case ha.Pods.State != "ok":
			g := grantText(ha.Pods.Grant)
			pgHASmall(c, "Instance Pods are not readable"+cond(g != "", ": needs "+g, "")+".", p.Text3)
		default:
			for _, i := range ha.Instances {
				role, live := "primary", "live PostgreSQL status not read"
				switch i.Role {
				case "replica":
					role, live = "standby", "streaming not read"
				case "unknown":
					role = "role unknown"
				}
				ready := pgDim("Pod ready")
				if !i.Ready {
					ready = pgHARun{Text: "Pod not ready", Shade: shadeBad}
				}
				f := fact{Tone: cond(i.Ready, ToneHealthy, ToneUnhealthy)}
				l := pgLine(pgTo("Pod", "", d.namespace, i.Pod, ""), pgDim("   "+role+"   "), ready, pgFaint(cond(i.Node != "", "   node "+i.Node, "")+"   "+live))
				l.Dot = &f
				a.pgHADrawLine(c.Key(i.Pod), p, l)
			}
		}
		pgHASmall(c.Key("foot"), "Role from the Pod's cnpg.io/instanceRole label and readiness from Kubernetes. Whether each standby is streaming is read from PostgreSQL, which needs the access named below.", p.Text3)
	})
}

type pgHAStandby struct {
	inst      *cnpgsvc.CNPGInstanceRuntime
	rep       *cnpgsvc.CNPGReplicationStatus
	backlog   *float64
	tone      fact
	head      fact
	secondary string
	behind    string
	// diverged is the timeline it is on when that is not the primary's.
	diverged string
}

func pgHAStandbys(rt *cnpgsvc.CNPGClusterRuntimeResponse, fenced func(pod string) bool) (primary *cnpgsvc.CNPGInstanceRuntime, standbys []pgHAStandby) {
	if i := slices.IndexFunc(rt.Instances, func(i cnpgsvc.CNPGInstanceRuntime) bool { return i.Role == "primary" }); i >= 0 {
		primary = &rt.Instances[i]
	}
	var of *cnpgsvc.CNPGInstanceStatusFacts
	if primary != nil {
		of = primary.Status.CNPGInstanceStatusFacts
	}
	for i := range rt.Instances {
		inst := &rt.Instances[i]
		if inst.Role == "primary" {
			continue
		}
		s := pgHAStandby{inst: inst, behind: "backlog unknown"}
		own := inst.Status.CNPGInstanceStatusFacts
		if of != nil {
			if j := slices.IndexFunc(of.Replication, func(r cnpgsvc.CNPGReplicationStatus) bool { return r.ApplicationName == inst.Pod }); j >= 0 {
				s.rep = &of.Replication[j]
			}
		}
		var lag *float64
		if s.rep != nil {
			s.backlog, lag = pgOpLSNDistance(of.CurrentLsn, s.rep.ReplayLsn), s.rep.ReplayLag
		} else {
			s.backlog = pgHAOwnBacklog(of, own)
		}
		if of != nil && own != nil && of.Timeline != nil && own.Timeline != nil && *of.Timeline != *own.Timeline {
			s.diverged = fmt.Sprint(*own.Timeline)
		}
		if s.backlog != nil {
			s.behind = cnpgBytes(*s.backlog) + " behind"
		} else if s.diverged != "" {
			s.behind = "backlog not comparable"
		}
		s.tone = pgHABacklogTone(s.backlog, lag)
		s.head, s.secondary = pgHAHeadline(inst, s.rep, s.tone, fenced(inst.Pod), primary != nil && primary.Status.State == "ok")
		standbys = append(standbys, s)
	}
	return primary, standbys
}

const pgHAReplicationFooter = "Rows come from the primary’s pg_stat_replication through the instance manager. Replay backlog is the primary’s current WAL position minus what the standby has replayed, in bytes: the catch-up measure. A standby that isn't connected has no row, so its backlog uses the position it reports itself — only on the same timeline, since positions on different timelines aren't comparable. Write, flush and replay delay are PostgreSQL’s acknowledgement delay for recent WAL; empty when idle and caught up."

func (a *App) pgHAInstances(c *ui.Context, p *palette, d *detailState, rt *cnpgsvc.CNPGClusterRuntimeResponse) {
	o := d.pg()
	// The instance manager keeps answering on a fenced Pod whose PostgreSQL
	// is stopped, so fencing comes from the Cluster.
	fenced := func(pod string) bool {
		return o.caps.ok && slices.ContainsFunc(o.caps.data.Facts.Instances, func(i cnpgsvc.CNPGInstanceFact) bool { return i.Pod == pod && i.Fenced })
	}
	primary, standbys := pgHAStandbys(rt, fenced)
	measured := false
	for _, s := range standbys {
		own := s.inst.Status.CNPGInstanceStatusFacts
		r := s.rep
		measured = measured || own != nil && (own.ReceivedLsn != "" || own.ReplayLsn != "") ||
			r != nil && (r.SentLsn != "" || r.WriteLsn != "" || r.FlushLsn != "" || r.ReplayLsn != "" || r.WriteLag != nil || r.FlushLag != nil || r.ReplayLag != nil)
	}
	none := pgHANoStandby(o.pgHACluster())
	cnpgCard(c, p, "Instances and replication", nil, func() {
		ui.Row(c.Key("strip")).Gap(8).Wrap().Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Base).AlignItems(ui.Center).MinWidth(0).Children(func() {
			name := "Primary unknown"
			if primary != nil {
				name = primary.Pod
			}
			mono(c.Key("primary"), name, p.Text)
			small(c.Key("role"), "primary", p.Text3)
			ui.Icon(c.Key("to"), lucide.ArrowRight()).FontSize(14).TextColor(p.Text3)
			if len(standbys) == 0 {
				pgHASmall(c.Key("none"), none, p.Text2)
			}
			for _, s := range standbys {
				b := ui.ButtonBase(c.Key(s.inst.Pod)).Row().Gap(6).Padding(5, 8).Radius(6).Border(1, p.Border).Background(p.Surface).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Label("Show " + s.inst.Pod)
				if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() {
					cnpgDot(c, p, s.head)
					mono(c, s.inst.Pod, p.Text)
					small(c, s.head.Text, cnpgInk(p, s.head))
					small(c, "· "+s.behind, p.Text3)
				})
				if b.Clicked() {
					o.replication.focus = s.inst.Pod
				}
			}
		})
		box := func(c *ui.Context) ui.Element {
			return ui.Column(c).Gap(4).Padding(12).Radius(8).Border(1, p.Border).Background(p.Base).MinWidth(0)
		}
		cards := func(c *ui.Context) {
			ui.Column(c).Gap(8).Grow(1).Basis(0).MinWidth(0).Children(func() {
				if len(standbys) == 0 {
					pgHASmall(c.Key("none"), none, p.Text3)
				}
				for _, s := range standbys {
					card := box(c.Key(s.inst.Pod))
					if o.replication.focus == s.inst.Pod {
						o.replication.focus = ""
						card.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
					}
					card.Children(func() { a.pgHAStandbyCard(c, p, d, primary, s) })
				}
			})
		}
		ui.Row(c.Key("cards")).Gap(16).AlignItems(ui.Start).MinWidth(0).Children(func() {
			ui.Column(c.Key("primary")).Width(264).Shrink(0).Children(func() {
				box(c).BorderWidth(1, 1, 1, 4).BorderColor(p.Accent.Alpha(0.6)).Children(func() {
					if primary == nil {
						small(c, "No primary reported", p.Text3)
						return
					}
					ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
						ui.Text(c, primary.Pod).Font(fontMono).FontSize(13).FontWeight(600).TextColor(p.Text).Wrap().MinWidth(0)
						webBadge(c, "primary", ToneNeutral)
					})
					at := ""
					if f := primary.Status.CNPGInstanceStatusFacts; f != nil {
						at = f.CurrentLsn
					}
					pgHACode(c, "WAL position "+orDefault(at, "—"), p.Text2)
					a.pgHAInstanceFoot(c, p, d, primary, "")
				})
			})
			cards(c.Key("standbys"))
		})
		pgHASmall(c.Key("foot"), cond(measured, pgHAReplicationFooter, "Source: instance manager status and the primary’s pg_stat_replication."), p.Text3)
	})
}

func (a *App) pgHAStandbyCard(c *ui.Context, p *palette, d *detailState, primary *cnpgsvc.CNPGInstanceRuntime, s pgHAStandby) {
	ui.Row(c.Key("head")).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		cnpgDot(c, p, s.head)
		ui.Text(c, s.inst.Pod).Font(fontMono).FontSize(13).FontWeight(600).TextColor(p.Text)
		small(c.Key("head"), s.head.Text, cnpgInk(p, s.head))
		if s.secondary != "" {
			small(c.Key("secondary"), s.secondary, p.Text2)
		}
		ui.Box(c.Key("gap")).Grow(1)
		mono(c.Key("behind"), s.behind, p.Text2)
	})
	line := func(key string, l pgHALine) {
		l.Small = true
		a.pgHADrawLine(c.Key(key), p, l)
	}
	if s.diverged != "" && s.rep == nil {
		line("diverged", pgLine(pgWarn(fmt.Sprintf("On timeline %s while the primary is on %d: it has not followed the primary’s last promotion, so how far behind it is can’t be measured from WAL positions.",
			s.diverged, *primary.Status.Timeline))))
	}
	if s.backlog != nil {
		ui.Row(c.Key("bar")).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			part := float32(min(1, *s.backlog/pgHABacklogDegraded))
			ui.Row(c).Height(4).Radius(2).Grow(1).Basis(0).MinWidth(0).Background(p.Elevated).Children(func() {
				if part > 0 {
					ui.Box(c).Height(4).Radius(2).WidthPercent(part * 100).Background(cnpgInk(p, s.tone))
				}
			})
			ui.Text(c, "scale: one 16 MiB WAL segment").FontSize(11).TextColor(p.Text3).Shrink(0)
		})
	}
	if r := s.rep; r != nil {
		now := primary.Status.CurrentLsn
		mono := func(s string) pgHARun { return pgHARun{Text: s, Mono: true} }
		line("backlog", pgLine(pgDim("Replay backlog "), mono(pgHABytes(pgOpLSNDistance(now, r.ReplayLsn))), pgFaint(" · not sent "+pgHABytes(pgOpLSNDistance(now, r.SentLsn))+
			" · not written "+pgHABytes(pgOpLSNDistance(r.SentLsn, r.WriteLsn))+" · not flushed "+pgHABytes(pgOpLSNDistance(r.WriteLsn, r.FlushLsn))+
			" · not replayed "+pgHABytes(pgOpLSNDistance(r.FlushLsn, r.ReplayLsn)))))
		if r.WriteLag == nil && r.FlushLag == nil && r.ReplayLag == nil {
			line("delay", pgLine(pgFaint("Acknowledgement delay: none recorded (idle and caught up, or not yet measured)")))
		} else {
			lag := func(v *float64) pgHARun {
				if v == nil {
					return pgHARun{Text: "—", Mono: true, Shade: shadeFaint}
				}
				return pgHARun{Text: cnpgLag(*v), Mono: true, Shade: shadeFaint}
			}
			line("delay", pgLine(pgFaint("Acknowledgement delay · write "), lag(r.WriteLag), pgFaint(" · flush "), lag(r.FlushLag), pgFaint(" · replay "), lag(r.ReplayLag)))
		}
	}
	received, replayed := "", ""
	if f := s.inst.Status.CNPGInstanceStatusFacts; f != nil {
		received, replayed = f.ReceivedLsn, f.ReplayLsn
	}
	line("lsn", pgLine(pgHARun{Text: "received " + orDefault(received, "—") + " · replayed " + orDefault(replayed, "—"), Mono: true, Shade: shadeFaint}))
	version := ""
	if primary != nil && primary.Status.CNPGInstanceStatusFacts != nil {
		version = primary.Status.InstanceManagerVersion
		if primary.Status.Slots != nil {
			line("slot", pgHASlotLine(primary.Status.Slots, cnpgHASlot(d.pg().pgHACluster(), s.inst.Pod)))
		}
	}
	a.pgHAInstanceFoot(c.Key("foot"), p, d, s.inst, version)
}

// pgHASlotLine is the slot the primary keeps for a standby.
func pgHASlotLine(slots []cnpgsvc.CNPGSlotStatus, name string) pgHALine {
	i := slices.IndexFunc(slots, func(s cnpgsvc.CNPGSlotStatus) bool { return s.Name == name })
	if i < 0 {
		return pgLine(pgFaint("Slot "), pgHARun{Text: name, Mono: true, Shade: shadeFaint}, pgFaint(": not present on the primary"))
	}
	s := slots[i]
	held := s.RetainedBytes != nil && *s.RetainedBytes >= pgHABacklogUnhealthy && !s.Active
	l := pgLine(pgDim("Slot on the primary "), pgMono(s.Name), pgHARun{Text: cond(s.Active, " · active", " · inactive"), Shade: cond(s.Active, shadeDim, shadeWarn)},
		pgHARun{Text: " · holds " + pgHABytes(s.RetainedBytes) + " of WAL", Shade: cond(held, shadeWarn, shadeDim)})
	if s.WalStatus != "" {
		l.Runs = append(l.Runs, pgFaint(" · WAL status "+s.WalStatus))
	}
	return l
}

// pgHAInstanceFoot is what Kubernetes says of the instance's Pod, kept apart
// from what PostgreSQL reports, and what can be done with it.
func (a *App) pgHAInstanceFoot(c *ui.Context, p *palette, d *detailState, inst *cnpgsvc.CNPGInstanceRuntime, primaryVersion string) {
	ui.Column(c).Gap(4).MinWidth(0).Children(func() {
		if ha := d.pg().haFacts(); ha != nil && ha.Pods.State == "ok" {
			if i := slices.IndexFunc(ha.Instances, func(i cnpgsvc.CNPGHAInstance) bool { return i.Pod == inst.Pod }); i >= 0 {
				pod := ha.Instances[i]
				ui.Row(c.Key("pod")).GapX(12).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					small(c, cond(pod.Ready, "Pod ready", "Pod not ready"), cond(pod.Ready, p.Text2, p.Error))
					if pod.Node != "" {
						small(c.Key("node"), "node "+pod.Node, p.Text2)
					}
					if pod.QOSClass != "" {
						small(c.Key("qos"), "QoS "+pod.QOSClass, p.Text2)
					}
					if pod.RestartCount > 0 {
						small(c.Key("restarts"), plural(int(pod.RestartCount), "container restart", "container restarts"), p.Text2)
					}
					if pod.ImageMatches != nil && !*pod.ImageMatches {
						webBadge(c.Key("image"), "image differs", ToneDegraded)
					}
				})
			}
		}
		if answered(inst) {
			s := inst.Status.CNPGInstanceStatusFacts
			ui.Row(c.Key("facts")).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				if s.RoleDetail != "" && s.RoleDetail != "replayPaused" {
					small(c.Key("role"), orDefault(pgHARoleDetail[s.RoleDetail], s.RoleDetail), p.Text2)
				}
				if s.Timeline != nil {
					mono(c.Key("timeline"), fmt.Sprintf("timeline %d", *s.Timeline), p.Text2)
				}
				if v := s.InstanceManagerVersion; v != "" {
					skew := primaryVersion != "" && v != primaryVersion
					pgHASmall(c.Key("version"), "CNPG instance manager "+v+cond(skew, " (primary runs "+primaryVersion+")", ""), cond(skew, p.Warning, p.Text2))
				}
				if s.PendingRestart {
					ui.Box(c.Key("restart")).Tooltip(cond(s.PendingRestartForDecrease, "A lowered setting is waiting: the primary must restart before its standbys.", "A changed parameter only takes effect after a restart.")).Children(func() {
						webBadge(c, "pending restart", ToneDegraded)
					})
				}
			})
		}
		if t := pgHASourceState("Status", inst.Status.State, orDefault(inst.Status.Error, inst.Status.Reason)); t != "" {
			pgHASmall(c.Key("state"), t, p.Text3).Selectable()
		}
		ui.Row(c.Key("do")).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
			if pgHALink(c.Key("logs"), p, "Logs") {
				a.openCNPGLogs(d, inst.Pod, "", time.Time{}, time.Time{})
			}
			a.cnpgInstanceActions(c, p, d, inst.Pod)
		})
		a.cnpgInstanceBlocked(c.Key("blocked"), p, d, inst.Pod)
	})
}

func (a *App) pgHASlotsCard(c *ui.Context, p *palette, d *detailState, rt *cnpgsvc.CNPGClusterRuntimeResponse) {
	i := slices.IndexFunc(rt.Instances, func(i cnpgsvc.CNPGInstanceRuntime) bool { return i.Role == "primary" })
	if i < 0 {
		return
	}
	primary := &rt.Instances[i]
	if !answered(primary) || primary.Status.Slots == nil {
		cnpgCard(c, p, "Replication slots", nil, func() {
			readable := primary.Status.State == "ok" || primary.Status.State == "partial"
			pgHASmall(c, pgHASourceState("Slots", cond(readable, "partial", primary.Status.State), firstNonEmpty(primary.Status.Error, primary.Status.Reason, "slots were not read")), p.Text3)
		})
		return
	}
	o := d.pg()
	cluster := o.pgHACluster()
	var running, expected, joining []string
	for _, i := range rt.Instances {
		running = append(running, i.Pod)
	}
	expected = texts(cluster.Object, "status", "instanceNames")
	if ha := o.haFacts(); ha != nil {
		expected = append(expected, ha.ExpectedInstances...)
		for _, j := range ha.Jobs.Items {
			if j.Role == "join" && slices.Contains([]string{"pending", "active", "running"}, j.Phase) {
				joining = append(joining, j.Instance)
			}
		}
	}
	waiting, others := pgHAOtherSlots(cluster, primary, running, expected)
	cnpgCard(c, p, "Replication slots", nil, func() {
		for _, w := range waiting {
			held := "retained WAL not reported"
			if w.slot.RetainedBytes != nil {
				held = cnpgBytes(*w.slot.RetainedBytes)
			}
			a.pgHARows(c.Key("waiting:"+w.slot.Name), p, pgHASay(
				pgLine(pgHARun{Text: w.instance, Mono: true, Shade: cond(w.slot.Active, shadeDim, shadeWarn)},
					pgHARun{Text: " — " + cond(slices.Contains(joining, w.instance), "waiting to join", "no instance Pod observed"), Shade: cond(w.slot.Active, shadeDim, shadeWarn)}),
				pgNote("Slot "+w.slot.Name+" · "+cond(w.slot.Active, "active", "inactive")+" · "+held)))
		}
		if len(others) == 0 {
			small(c.Key("none"), cond(primary.Status.SlotsTruncated, "No other slots in the reported inventory; inventory incomplete", "No other slots reported"), p.Text3)
		} else {
			var rows []pgScreenRow
			for _, o := range others {
				s := o.slot
				rows = append(rows, pgScreenRow{key: s.Name, cells: []func(){
					func() {
						pgHACode(c, s.Name, p.Text).Selectable()
						if s.Type == "physical" {
							small(c, "association unverified", p.Text3)
						}
					},
					func() { small(c, orDefault(s.Type, "—"), p.Text) },
					func() { pgHACode(c, orDefault(s.Database, "—"), p.Text) },
					func() { small(c, cond(s.Active, "active", "inactive"), cond(s.Active, p.Text, p.Warning)) },
					func() { small(c, orDefault(s.WalStatus, "—"), p.Text) },
					func() { mono(c, pgHABytes(s.RetainedBytes), p.Text) },
				}})
			}
			pgScreenTable(c.Key("others"), p, 620, []pgScreenCol{{title: "Slot", share: 30}, {title: "Type", share: 14}, {title: "Database", share: 18}, {title: "State", share: 13}, {title: "WAL status", share: 13}, {title: "Holds", share: 12}}, rows)
		}
		pgHASmall(c.Key("foot"), "Slot inventory from the primary’s instance manager. Physical slot associations use CloudNativePG’s naming convention.", p.Text3)
	})
}

// ---- High availability

func pgHALeaseLine(l cnpgsvc.CNPGHALease, what string) pgHALine {
	if l.State != "ok" {
		return pgLine(pgFaint(pgHASourceText(l.ReadSource, what)))
	}
	holder := pgHARun{Text: "(nobody)", Mono: true}
	if l.Holder != "" {
		holder.Text = pgHALeasePod(l.Holder)
		if holder.Text != l.Holder {
			holder.Tip = l.Holder
		}
	}
	out := pgLine(pgTxt("held by "), holder)
	if l.RenewTime != "" {
		out.Runs = append(out.Runs, pgDim(" · renewed "+ago(parseTime(l.RenewTime))))
	}
	if l.Expired != nil && *l.Expired {
		out.Runs = append(out.Runs, pgWarn(" · expired"))
	}
	if l.ControlledByCluster != nil && !*l.ControlledByCluster {
		out.Runs = append(out.Runs, pgWarn(" · not owned by this Cluster"))
	}
	return out
}

// pgHAEndpointProblem says what is wrong with the read-write Service's
// endpoints: short for the fold's title, long for its row.
func pgHAEndpointProblem(ha *cnpgsvc.CNPGClusterHAResponse, primary string, hibernated bool) (short, long string) {
	e := ha.RWEndpoints
	if hibernated || primary == "" || e.State != "ok" || slices.Contains(e.Pods, primary) {
		return "", ""
	}
	if len(e.Pods) == 0 {
		return "no read-write endpoint", ""
	}
	return "read-write endpoint not on the primary", "Read-write endpoint is not on the reported primary " + primary + "."
}

func pgHAMembers(groups []pgHAGroup) string {
	var out []string
	for _, g := range groups {
		out = append(out, g.name+" ("+strings.Join(g.pods, ", ")+")")
	}
	return strings.Join(out, " · ")
}

func pgHADomainRow(ha *cnpgsvc.CNPGClusterHAResponse) pgHARow {
	s := pgHAZoneSpread(ha)
	r := pgRow("Failure domains")
	switch {
	case !s.known:
		r.Lines = append(r.Lines, pgLine(pgFaint(cond(ha.Pods.State != "ok", pgHASourceText(ha.Pods, "instance Pods"), pgHASourceText(ha.Nodes, "Nodes (zones)")))))
		if len(s.nodes) > 0 {
			r.Lines = append(r.Lines, pgHALine{Small: true, Runs: []pgHARun{pgDim("Nodes: " + pgHAMembers(s.nodes))}})
		}
		return r
	case len(s.zones) == 0 && len(s.unlabelled) == 0:
		r.Lines = append(r.Lines, pgLine(pgFaint("No instance Pods to place")))
		return r
	}
	var l pgHALine
	for i, z := range s.zones {
		l.Runs = append(l.Runs, pgMono(cond(i > 0, "   ", "")+z.name), pgDim(": "+strings.Join(z.pods, ", ")))
	}
	if len(s.unlabelled) > 0 {
		l.Runs = append(l.Runs, pgFaint(cond(len(s.zones) > 0, "   ", "")+"no zone label: "+strings.Join(s.unlabelled, ", ")))
	}
	r.Lines = append(r.Lines, l)
	if s.singleZone || s.sharedNode {
		r.Lines = append(r.Lines, pgHALine{Small: true, Runs: []pgHARun{pgWarn(strings.TrimSpace(cond(s.singleZone, "Every instance is in one zone: losing it loses the cluster. ", "") +
			cond(s.sharedNode, "Two or more instances share a Node.", "")))}})
	}
	r.Lines = append(r.Lines, pgNote("topology.kubernetes.io/zone of each instance’s Node"))
	return r
}

func pgHARestartRow(live []pgHALive, unavailable string) pgHARow {
	known, pods, decrease := pgHAPendingRestart(live)
	switch {
	case !known && len(pods) == 0:
		return pgRow("Pending restart", pgLine(pgFaint("Unknown: "+pgHALiveGap(live, unavailable))))
	case len(pods) == 0:
		return pgRow("Pending restart", pgLine(pgDim("None reported")))
	}
	return pgRow("Pending restart", pgLine(pgWarn(strings.Join(pods, ", ")+cond(len(pods) == 1, " needs", " need")+" a restart to apply changed parameters"+
		cond(decrease, " (a lowered setting: the primary restarts first)", "")+cond(!known, " · "+pgHALiveGap(live, unavailable), ""))))
}

func pgHAImageRow(ha *cnpgsvc.CNPGClusterHAResponse) pgHARow {
	known, drifted := pgHAImageDrift(ha)
	if len(drifted) > 0 {
		var out []string
		for _, i := range drifted {
			out = append(out, i.Pod+" has image "+i.Image)
		}
		return pgRow("Image", pgLine(pgWarn(strings.Join(out, " · ")+" · desired "), pgHARun{Text: ha.DesiredImage, Mono: true, Shade: shadeWarn}))
	}
	if known {
		return pgRow("Image", pgLine(pgMono(ha.DesiredImage), pgDim(" · observed Pod images match")))
	}
	text := "Desired image " + ha.DesiredImage + "; running images unknown"
	if ha.DesiredImage == "" {
		text = "Desired image not reported"
	} else if ha.Pods.State == "ok" && len(ha.Instances) == 0 {
		text = "Desired image " + ha.DesiredImage + "; no instance running"
	}
	return pgRow("Image", pgLine(pgFaint(text)))
}

var pgHAUnschedulable = regexp.MustCompile(`(?i)schedul|Too many pods|Insufficient`)

func (a *App) pgHAJobsRow(d *detailState, ha *cnpgsvc.CNPGClusterHAResponse) pgHARow {
	r := pgRow("Cluster Jobs")
	jobs := slices.Clone(ha.Jobs.Items)
	if ha.Jobs.State != "ok" {
		r.Lines = append(r.Lines, pgLine(pgFaint(pgHASourceText(ha.Jobs.ReadSource, "Jobs"))))
		return r
	}
	if len(jobs) == 0 {
		r.Lines = append(r.Lines, pgLine(pgDim("None present")))
		return r
	}
	slices.SortStableFunc(jobs, func(a, b cnpgsvc.CNPGHAJob) int {
		return cond(a.Phase == "succeeded", 1, 0) - cond(b.Phase == "succeeded", 1, 0)
	})
	r.Draw = func(c *ui.Context) {
		p := a.pal()
		ui.Column(c).Gap(10).MinWidth(0).Children(func() {
			for _, j := range jobs[:min(6, len(jobs))] {
				ui.Column(c.Key(j.Name)).Gap(4).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
					l := pgHALine{Badge: &fact{Text: j.Phase}, Runs: []pgHARun{pgDim(orDefault(j.Role, "job") + "  "), pgTo("Job", "batch", d.namespace, j.Name, "")}}
					switch j.Phase {
					case "succeeded":
						l.Badge.Tone = ToneHealthy
					case "failed":
						l.Badge.Tone = ToneUnhealthy
					}
					a.pgHADrawLine(c.Key("job"), p, l)
					if j.Reason == "" {
						return
					}
					if !pgHAUnschedulable.MatchString(j.Reason) {
						pgHASmall(c.Key("why"), j.Reason, p.Warning).Selectable()
						return
					}
					pgHASmall(c.Key("why"), "Cannot be scheduled: "+pgScreenSchedulerCause(j.Reason), p.Warning)
					key := "cnpg-ha-job/" + j.Name
					open := d.open[key]
					setFold(c, p, "scheduler", "Scheduler message", &open, func() {
						pgHASmall(c, j.Reason, p.Text2).Selectable()
					})
					d.open[key] = open
				})
			}
			if n := len(jobs) - 6; n > 0 {
				small(c.Key("more"), fmt.Sprintf("+%d more", n), p.Text3)
			}
		})
	}
	return r
}

func (a *App) pgHAAvailability(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	ha := o.haFacts()
	if ha == nil {
		ui.Text(c, "High availability").FontSize(13).FontWeight(600).TextColor(p.Text)
		text := "Reading HA facts…"
		if o.ha.err != nil {
			text = "HA facts could not be read: " + o.ha.err.Error()
		}
		pgHASmall(c, text, p.Text3).MarginTop(6)
		return
	}
	primary, hibernated := "", false
	if o.row != nil {
		primary, hibernated = o.row.currentPrimary(), o.row.Hibernated
	}
	live, unavailable := pgHALives(o.rt()), pgHALiveUnavailable(o.rt(), o.runtime.err)
	text, attention := pgHASummary(ha, live, false)
	short, long := pgHAEndpointProblem(ha, primary, hibernated)
	summary := text
	if short != "" {
		summary = short + " · " + text
	}
	a.pgHAFold(c, p, d, "cnpg-ha", "High availability", summary, attention || short != "", func() {
		small(c.Key("checked"), "checked "+ago(parseTime(ha.SampledAt)), p.Text3)
		if ha.Pods.State == "ok" {
			a.pgHARows(c.Key("pods"), p, pgHASay(pgHAPodsLine(ha)))
		}
		ns := ha.Cluster.Namespace
		svc := pgRow("Read-write Service", pgLine(pgTo("Service", "", ns, ha.RWEndpoints.Service, "")))
		switch pods := ha.RWEndpoints.Pods; {
		case ha.RWEndpoints.State != "ok":
			svc.Lines = append(svc.Lines, pgLine(pgFaint(pgHASourceText(ha.RWEndpoints.ReadSource, "read-write endpoints"))))
		case len(pods) == 0:
			svc.Lines = append(svc.Lines, pgLine(cond(hibernated, pgDim("None expected while hibernated"), pgHARun{Text: "No ready endpoints", Shade: shadeBad})))
		default:
			var l pgHALine
			for i, pod := range pods {
				if i > 0 {
					l.Runs = append(l.Runs, pgTxt("  "))
				}
				l.Runs = append(l.Runs, pgTo("Pod", "", ns, pod, ""))
			}
			svc.Lines = append(svc.Lines, l)
		}
		if long != "" {
			svc.Lines = append(svc.Lines, pgHALine{Small: true, Runs: []pgHARun{{Text: long, Shade: shadeBad}}})
		}
		svc.Lines = append(svc.Lines, pgHALine{Small: true, Runs: []pgHARun{pgDo("Reachability →", func() { a.pgScreenOpenPage("Service", "", ns, ha.RWEndpoints.Service, tabReach) })}},
			pgNote("Ready Pods from the Service’s EndpointSlices"))
		a.pgHARows(c.Key("rows"), p, []pgHARow{svc, pgHADomainRow(ha), pgHARestartRow(live, unavailable), pgHAImageRow(ha), pgFactRow("Failover quorum", pgHAQuorumFact(ha.Quorum)),
			pgFactRow("Disruption budgets", pgHAPDBFact(ha.PDBs)), pgRow("Primary lease", pgHALeaseLine(ha.PrimaryLease, "the primary Lease")),
			pgRow("Operator leader", pgHALeaseLine(ha.OperatorLease, "the operator’s Lease")), a.pgHAJobsRow(d, ha)})
	})
}

func pgHAPodsLine(ha *cnpgsvc.CNPGClusterHAResponse) pgHALine {
	l := pgHALine{Small: true}
	var seen []string
	gap := func() string { return cond(len(l.Runs) > 0, "     ", "") }
	for _, i := range ha.Instances {
		seen = append(seen, i.Pod)
		l.Runs = append(l.Runs, pgTxt(gap()), pgTo("Pod", "", ha.Cluster.Namespace, i.Pod, ""), pgTxt(" · Pod "+cond(i.Ready, "ready", "not ready")))
	}
	for _, name := range ha.ExpectedInstances {
		if slices.Contains(seen, name) {
			continue
		}
		seen = append(seen, name)
		l.Runs = append(l.Runs, pgTxt(gap()), pgHARun{Text: name, Mono: true, Shade: shadeFaint}, pgFaint(" · not running"))
	}
	return l
}
