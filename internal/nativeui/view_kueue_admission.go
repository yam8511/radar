package nativeui

import (
	"fmt"
	"net/http"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/resourcecontext"
)

func (a *App) kueueSection(c *ui.Context, d *detailState) {
	v := d.kueue
	if v == nil {
		return
	}
	p := a.pal()
	obj := d.read.Resource
	hinted, external, _ := kueueHint(d.item, obj)
	works := v.workloads()
	l := &v.admission
	if len(works) == 0 && !hinted && (d.item.Kind != "JobSet" || l.err == nil) {
		return
	}
	appPanel(c, p, "Kueue admission", func() {
		switch {
		case l.err != nil && !l.ok:
			title := "Admission evidence unavailable"
			denied := errorStatus(l.err) == http.StatusForbidden
			if denied {
				title = "Admission lookup requires permission"
			}
			overviewAlert(c, p, &Alert{Tone: cond(denied, ToneNeutral, ToneDegraded), Title: title, Text: l.err.Error()})
			if !denied {
				ui.Row(c).Children(func() {
					if inlineLink(c.Key("retry"), p, "Retry admission lookup") {
						a.loadKueue(d)
					}
				})
			}
		case !l.ok:
			setHint(c, p, "Looking for controller-owned Workloads…")
		case l.data.UID != v.uid:
			setHint(c, p, "Admission evidence belongs to a different workload instance; waiting for a fresh observation.")
		case !l.data.Installed:
			setHint(c, p, "Kueue Workloads are not served by this cluster.")
		case len(works) == 0:
			owned := false
			for _, o := range list(obj, "metadata", "ownerReferences") {
				by, _ := o["controller"].(bool)
				owned = owned || by && str(o, "kind") != "CronJob"
			}
			why := "Queue metadata alone does not establish an admission decision."
			switch {
			case d.item.Kind == "Job" && owned:
				why = "Admission may be tracked on the owning resource; use the existing owner link to inspect it."
			case external:
				why = "This workload uses an external controller; local absence does not establish remote admission or execution state."
			}
			setHint(c, p, "No controller-owned Kueue Workload observed in this namespace. "+why)
		default:
			if l.data.Total > 1 {
				n := fmt.Sprint(l.data.Total)
				if l.data.Truncated {
					n = fmt.Sprintf("%d of %s", len(works), n)
				}
				setHint(c, p, n+" Workloads shown, newest first. Each is a separate controller-owned record; order does not identify a current attempt.")
			}
			for i := range works {
				a.kueueWorkload(c.Key(works[i].UID), p, d, v, &works[i], l.data.Total > 1)
			}
		}
	})
}

// contextLink is a name that opens its object where the caller may read it.
func (a *App) contextLink(c *ui.Context, p *palette, label string, ref *resourcecontext.ContextRef, size float32) {
	if ref == nil || ref.State != "" {
		ui.Text(c, label).FontSize(size).TextColor(p.Text).Selectable().Wrap().MinWidth(0)
		return
	}
	a.factLink(c, p, label, Ref{Kind: ref.Kind, Group: ref.Group, Namespace: ref.Namespace, Name: ref.Name}, size)
}

func (a *App) kueueWorkload(c *ui.Context, p *palette, d *detailState, v *kueueView, w *server.KueueAdmissionWorkload, many bool) {
	now := time.Now()
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		if many && !w.CreatedAt.IsZero() {
			setHint(c, p, "Created "+agoText(w.CreatedAt.Format(time.RFC3339), now))
		}
		if w.Projection != "available" {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				a.contextLink(c, p, w.Name, w.Ref, 13)
				if w.Deleting {
					webBadge(c, "Deleting", ToneDegraded)
				}
			})
			if w.Projection == "forbidden" {
				setSmall(c, p, "Associated Workload found, but permission to get this Workload is required for its scheduling detail.")
			} else {
				setSmall(c, p, "Associated Workload found. Scheduling projection is unavailable for "+w.APIVersion+"; inspect the resource for native evidence.")
			}
		} else if w.Scheduling != nil {
			for i := range w.Scheduling.Observations {
				a.kueueObservation(c.Key(i), p, d, w, &w.Scheduling.Observations[i], now)
			}
		}
		if l := v.positions[w.UID]; l != nil {
			a.kueuePosition(c.Key("position"), p, v, w, l, now)
		}
		if w.LinksLimited {
			setHint(c, p, "Some resource links are unavailable. Names already reported by the Workload remain visible.")
		}
	})
}

func (a *App) kueuePosition(c *ui.Context, p *palette, v *kueueView, w *server.KueueAdmissionWorkload, l *loaded[server.KueuePositionResponse], now time.Time) {
	k, _ := kueueOf(w)
	if k == nil || k.Phase != resourcecontext.KueuePhasePending {
		return
	}
	at := ""
	if k.RequeueState != nil {
		at = k.RequeueState.RequeueAt
	}
	text, note, retry := positionText(l, w.UID, at, now)
	ui.Column(c).Gap(2).Children(func() {
		a.factRow(c, p, Field{Label: "Queue position", Value: text}, 13)
		if note != "" {
			setHint(c, p, note)
		}
		if retry {
			ui.Row(c).Children(func() {
				if inlineLink(c.Key("again"), p, "Ask Kueue again") {
					a.loadPosition(v, w.Namespace, w.Name, w.UID)
				}
			})
		}
	})
}

func (a *App) kueueObservation(c *ui.Context, p *palette, d *detailState, w *server.KueueAdmissionWorkload, o *resourcecontext.SchedulingObservation, now time.Time) {
	t := admissionOf(o, now)
	k := o.Kueue
	disruptions, readiness, fine := secondary(o)
	var pending, ready, preemption []resourcecontext.SchedulingGate
	for _, g := range o.Gates {
		switch {
		case g.Kind == "preemption_gate":
			preemption = append(preemption, g)
		case g.NativeState == "Ready":
			ready = append(ready, g)
		default:
			pending = append(pending, g)
		}
	}
	ui.Column(c).Gap(10).Padding(12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			a.contextLink(c, p, w.Name, w.Ref, 13)
			statusTag(c, t.phase, t.phaseTone)
			statusTag(c, t.reason, t.reasonTone)
			if t.aside != "" {
				small(c, t.aside, p.Text2)
			}
			if t.inactive {
				webBadge(c, "Workload inactive", ToneNeutral)
			}
			if w.Deleting {
				webBadge(c, "Deleting", ToneDegraded)
			}
			if t.outcome != "" {
				small(c, "Outcome: "+t.outcome, p.Text)
			}
		})
		if t.staleNote != "" {
			setWarn(c, p, t.staleNote)
		}
		if t.hint != "" {
			setSmall(c, p, t.hint)
		}
		ui.Text(c, t.main).FontSize(13).TextColor(p.Text).Wrap().Selectable()
		if t.since != "" {
			setHint(c, p, t.since)
		}
		for i, q := range o.Queues {
			a.refFactRow(c.Key(fmt.Sprint("queue", i)), p, queueRoles(q), q.Name, q.Ref)
		}
		if k != nil {
			if x := k.ConcurrentAdmission; x != nil {
				a.refFactRow(c.Key("parent"), p, "Parent Workload", x.ParentName, x.ParentRef)
			}
			if r := k.RequeueState; r != nil {
				if r.Count != nil && *r.Count > 0 {
					a.factRow(c.Key("requeues"), p, Field{Label: "Requeues", Value: fmt.Sprint(*r.Count)}, 12)
				}
				if r.RequeueAt != "" {
					a.factRow(c.Key("eligible"), p, Field{Label: "Eligible again", Value: r.RequeueAt}, 12)
				}
			}
			if k.Phase == "admitted" || k.Phase == "quota_reserved" {
				setHint(c, p, "Admission status; execution is shown separately.")
			}
		}
		a.kueueGates(c, p, "pending", fmt.Sprintf("Admission checks · %d not ready", len(pending)), "", pending, now)
		a.kueueConditions(c, p, "disruptions", fmt.Sprintf("Reported disruptions · %d", len(disruptions)), disruptions, o.SubjectGeneration, now)
		a.kueueConditions(c, p, "readiness", fmt.Sprintf("Pod readiness · %d", len(readiness)), readiness, o.SubjectGeneration, now)
		a.kueueGates(c, p, "preemption", fmt.Sprintf("Preemption gates · %d", len(preemption)), "Governs preemption; it alone does not establish an admission blocker.", preemption, now)

		title := "Technical details"
		if len(fine) > 0 {
			title += " · " + plural(len(fine), "additional condition", "additional conditions")
		}
		if len(ready) > 0 {
			title += " · " + plural(len(ready), "ready check", "ready checks")
		}
		a.unfold(c.Key("technical"), p, d, "kueue/"+w.UID, title, func() {
			setSmall(c, p, fmt.Sprintf("Decision: %s · Generation %d", o.Decision, w.Generation))
			all := append(append(append([]resourcecontext.ConditionSummary(nil), disruptions...), readiness...), fine...)
			if o.PrimaryCondition != nil {
				all = append([]resourcecontext.ConditionSummary{*o.PrimaryCondition}, all...)
			}
			for _, x := range all {
				line := x.Type + "=" + x.Status
				if x.Reason != "" {
					line += " · Reason: " + x.Reason
				}
				if x.ObservedGeneration != 0 {
					line += fmt.Sprintf(" · Observed generation %d", x.ObservedGeneration)
				}
				if x.LastTransitionTime != "" {
					line += " · Status since " + agoText(x.LastTransitionTime, now)
				}
				setSmall(c, p, line)
			}
			for _, x := range fine {
				if x.Message != "" {
					setHint(c, p, x.Message)
				}
			}
			if t.fact != nil && o.PrimaryCondition != nil && o.PrimaryCondition.Message != "" {
				setHint(c, p, o.PrimaryCondition.Message)
			}
			a.kueueGates(c, p, "ready", "Ready checks", "", ready, now)
		})
	})
}

func (a *App) refFactRow(c *ui.Context, p *palette, label, value string, ref *resourcecontext.ContextRef) {
	f := Field{Label: label, Value: value}
	if ref != nil && ref.State == "" {
		f.Ref = &Ref{Kind: ref.Kind, Group: ref.Group, Namespace: ref.Namespace, Name: ref.Name}
	}
	a.factRow(c, p, f, 12)
}

func (a *App) kueueConditions(c *ui.Context, p *palette, key, title string, cs []resourcecontext.ConditionSummary, gen int64, now time.Time) {
	if len(cs) == 0 {
		return
	}
	ui.Column(c.Key(key)).Gap(6).Children(func() {
		factLabel(c, p, title)
		for i := range cs {
			x := &cs[i]
			head := conditionLabel(*x)
			if x.LastTransitionTime != "" {
				head += " · Status since " + agoText(x.LastTransitionTime, now)
			}
			ui.Text(c, head).FontSize(12).FontWeight(500).TextColor(p.Text)
			setSmall(c, p, firstNonEmpty(x.Message, x.Reason, x.Type+"="+x.Status))
			if staleCondition(x, gen) {
				setWarn(c, p, fmt.Sprintf("Stale evidence: condition generation %d; Workload generation %d.", x.ObservedGeneration, gen))
			}
		}
	})
}

func (a *App) kueueGates(c *ui.Context, p *palette, key, title, note string, gates []resourcecontext.SchedulingGate, now time.Time) {
	if len(gates) == 0 {
		return
	}
	ui.Column(c.Key(key)).Gap(6).Children(func() {
		factLabel(c, p, title)
		if note != "" {
			setHint(c, p, note)
		}
		for i, g := range gates {
			ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Center).Children(func() {
				a.contextLink(c, p, g.Name, g.Ref, 12)
				tone := map[string]Tone{"Ready": ToneHealthy, "Rejected": ToneUnhealthy, "Retry": ToneDegraded}[g.NativeState]
				webBadge(c, firstNonEmpty(g.NativeState, "Unknown"), cond(g.Kind == "preemption_gate", ToneNeutral, tone))
			})
			if g.LastTransitionTime != "" {
				setHint(c, p, "Status since "+agoText(g.LastTransitionTime, now))
			}
			if g.Message != "" {
				setSmall(c, p, g.Message)
			}
			if g.RetryCount != nil && *g.RetryCount > 0 {
				setHint(c, p, fmt.Sprintf("Retries: %d", *g.RetryCount))
			}
			if g.RequeueAfterSeconds != nil && *g.RequeueAfterSeconds > 0 {
				setHint(c, p, fmt.Sprintf("Requeue delay: %ds", *g.RequeueAfterSeconds))
			}
		}
	})
}
