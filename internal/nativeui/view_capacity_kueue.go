package nativeui

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/resourcecontext"
)

// capKueueAdmissionCard is the web UI's KueueAdmissionCard.
func (a *App) capKueueAdmissionCard(c *ui.Context, tk *theme.Tokens, k *capacityapi.KueueAdmissionOverview) {
	p := a.pal()
	st := &a.capacity.kueue
	aw := k.Awaiting
	if k.WorkloadsError != nil || aw == nil {
		reason := "Workloads could not be observed for this cluster."
		if k.WorkloadsError != nil {
			reason = k.WorkloadsError.Error
		}
		capSection(c.Key("kueue"), p, "Kueue admission", "Workloads awaiting admission · separate from Pending pods", nil, true, func() {
			capNotice(c, p, "Kueue Workloads unavailable — "+reason+" Absence of data is not zero.")
		})
		return
	}
	cert := aw.Certainty
	if cert == "" {
		cert = capKueueCoverageCertainty(k.WorkloadsCoverage)
	}
	lower := cert != capacityapi.CertaintyExact
	count := func(n int) string { return capCount(n, lower) }
	notWaiting := 0
	if k.Rejected != nil {
		notWaiting += k.Rejected.Count
	}
	if k.Deactivated != nil {
		notWaiting += k.Deactivated.Count
	}
	ap := k.AdmittedWithPendingPods
	admittedLower := ap == nil || ap.Certainty != capacityapi.CertaintyExact
	allZero := aw.Count == 0 && notWaiting == 0 && ap != nil && ap.Certainty == capacityapi.CertaintyExact && ap.WorkloadCount == 0
	notices := capKueueNotices(k)

	actions := func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, cond(aw.Count == 0 && lower, "None observed awaiting", count(aw.Count)+" awaiting")).FontSize(12).TextColor(p.Text2)
			if lower {
				capCertaintyGlyph(c, tk, cert, capKueueCoverageSummary(k.WorkloadsCoverage, k.WorkloadsError))
			}
		})
		capKueueHeaderTotal(c, tk, p, "Declared", "Total declared across awaiting Workloads: ", aw.DeclaredDemand)
		capKueueHeaderTotal(c, tk, p, "Reserved", "Total reserved across awaiting Workloads: ", aw.ReservedQuota)
	}
	capSection(c.Key("kueue"), p, "Kueue admission", "Workloads awaiting admission · grouped by Kueue reason · separate from Pending pods", actions, false, func() {
		if len(notices) > 0 {
			ui.Column(c.Key("notices")).Gap(4).Padding(10, 16).BorderWidth(0, 0, 1, 0).BorderColor(p.BorderSubtle).Children(func() {
				for i, n := range notices {
					ui.Text(c.Key(i), n).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
				}
			})
		}
		if allZero {
			if lower {
				capInlineEmpty(c, p, "No Workloads awaiting admission in observed namespaces", "Additional Workloads may exist in namespaces Radar could not read.")
			} else {
				capInlineEmpty(c, p, "No Workloads awaiting Kueue admission", "No Workloads are actively awaiting admission, rejected, deactivated, or admitted with Pending Pods.")
			}
			return
		}
		if aw.Count == 0 {
			ui.Text(c.Key("none-awaiting"), cond(lower, "No Workloads are actively awaiting admission in observed namespaces.", "No Workloads are actively awaiting admission.")).
				FontSize(12).TextColor(p.Text3).Padding(10, 16)
		} else {
			a.capKueueAwaiting(c, tk, p, k, lower)
		}
		if notWaiting > 0 {
			ui.Column(c.Key("not-waiting")).Padding(10, 16).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
				ui.Row(c).GapX(12).GapY(4).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
						capDisclosure(c.Key("toggle"), p, &st.notWaiting, "Not waiting (doesn't add demand)", false)
						if k.Rejected != nil && k.Rejected.Count > 0 {
							capBadge(c, count(k.Rejected.Count)+" AdmissionCheck rejected", "alert")
						}
						if k.Deactivated != nil && k.Deactivated.Count > 0 {
							capBadge(c, count(k.Deactivated.Count)+" deactivated / on hold", "neutral")
						}
					})
					ui.Text(c, "Separated from actively waiting Workloads").FontSize(12).TextColor(p.Text3)
				})
				if !st.notWaiting {
					return
				}
				if r := k.Rejected; r != nil && r.Count > 0 {
					ui.Column(c.Key("rejected")).Gap(6).MinWidth(0).Children(func() {
						ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Baseline).Children(func() {
							ui.Text(c, "AdmissionCheck rejected ("+count(r.Count)+")").FontSize(12).FontWeight(600).TextColor(p.Text)
							ui.Text(c, "Rejection evidence only — not by itself proof of spec.active=false or controller-acknowledged deactivation").FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
						})
						a.capKueueSeparated(c, tk, p, k, r, "AdmissionCheck-rejected")
					})
				}
				if dz := k.Deactivated; dz != nil && dz.Count > 0 {
					ui.Column(c.Key("deactivated")).Gap(6).MinWidth(0).Children(func() {
						ui.Row(c).GapX(8).GapY(4).Wrap().AlignItems(ui.Center).Children(func() {
							ui.Text(c, "Deactivated & on hold ("+count(dz.Count)+")").FontSize(12).FontWeight(600).TextColor(p.Text)
							for i, b := range dz.ByReason {
								capKueueReasonBadge(c.Key(i), b.State, b.Attention, b.Stale, "")
							}
						})
						ui.Text(c, "Withdrawn from admission (spec.active=false, Kueue deactivation, or OnHold)").FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
						a.capKueueSeparated(c, tk, p, k, dz, "deactivated or on-hold")
					})
				}
			})
		}
		if ap == nil || ap.WorkloadCount > 0 || admittedLower {
			a.capKueueAdmitted(c, tk, p, k, admittedLower)
		}
	})
}

func capKueueHeaderTotal(c *ui.Context, tk *theme.Tokens, p *palette, label, tipPrefix string, o *capacityapi.QuantityObservation) {
	text, gpu := capKueueDemand(o)
	if text == "" && (o == nil || o.Certainty == capacityapi.CertaintyExact) {
		return
	}
	row := ui.Row(c.Key(label)).Gap(4).AlignItems(ui.Center)
	if gpu {
		row.Tooltip(tipPrefix + capKueueAllResources(o, 6))
	}
	row.Children(func() {
		ui.Text(c, label+":").FontSize(12).TextColor(p.Text2)
		if text != "" {
			ui.Text(c, text).Font(fontMono).FontSize(12).FontWeight(500).TextColor(p.Text)
		} else {
			ui.Text(c, "Incomplete").FontSize(12).TextColor(p.Text3)
		}
		if o != nil && o.Certainty != capacityapi.CertaintyExact {
			capCertaintyGlyph(c, tk, o.Certainty, "")
		}
	})
}

// capKueueDemandCell is the web UI's DemandCell.
func capKueueDemandCell(c *ui.Context, tk *theme.Tokens, p *palette, o *capacityapi.QuantityObservation, tipPrefix string) {
	text, gpu := capKueueDemand(o)
	if text == "" {
		if o != nil && o.Certainty != capacityapi.CertaintyExact {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				capMuted(c, p, "Incomplete")
				capCertaintyGlyph(c, tk, o.Certainty, "Resource requests were incomplete or could not be parsed; value is a lower bound.")
			})
			return
		}
		capMuted(c, p, "—")
		return
	}
	row := ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0)
	if full := capKueueAllResources(o, 6); full != "" && gpu {
		row.Tooltip(tipPrefix + ": " + full)
	}
	row.Children(func() {
		t := ui.Text(c, text).Font(fontMono).FontSize(12).Wrap().MinWidth(0)
		if gpu {
			t.FontWeight(500).TextColor(p.Text)
		} else {
			t.TextColor(p.Text2)
		}
		if o.Certainty != capacityapi.CertaintyExact {
			capCertaintyGlyph(c, tk, o.Certainty, "")
		}
	})
}

// capKueueReasonBadge is the web UI's ReasonBadge.
func capKueueReasonBadge(c *ui.Context, state resourcecontext.KueueAdmissionCode, attention resourcecontext.KueueAttention, stale bool, tip string) ui.Element {
	label := capKueueStateLabel(string(state))
	if stale {
		label += " (stale)"
	}
	b := capBadge(c, label, capKueueSeverity(attention, stale))
	if tip != "" {
		b.Tooltip(tip)
	}
	return b
}

func (a *App) capKueueAwaiting(c *ui.Context, tk *theme.Tokens, p *palette, k *capacityapi.KueueAdmissionOverview, lower bool) {
	st := &a.capacity.kueue
	aw := k.Awaiting
	reasons := aw.ByReason
	if !st.allReasons && len(reasons) > capKueueVisibleReasons {
		reasons = reasons[:capKueueVisibleReasons]
	}
	hidden := len(aw.ByReason) - len(reasons)
	cols := []capCol{{title: "Reason", share: 2}, {title: "Workloads", width: 100}, {title: "Declared demand", share: 2}, {title: "Reserved quota", share: 2}, {title: "Queues", share: 3}}
	ui.Column(c.Key("awaiting")).MinWidth(0).Children(func() {
		capTable(c, p, 760, cols, len(reasons), false, func(r, col int) {
			b := reasons[r]
			switch col {
			case 0:
				tip := orDefault(b.SampleMessage, capKueueHint(b.State, b.Attention))
				if b.Stale {
					if tip != "" {
						tip = "Last observed before spec changed — " + tip
					} else {
						tip = "Last observed before spec changed — waiting for Kueue to re-evaluate."
					}
				}
				row := ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0)
				if tip != "" {
					row.Tooltip(tip)
				}
				row.Children(func() {
					capDot(c, p, capKueueAttentionTone(b.Attention, b.Stale))
					ui.Text(c, capKueueStateLabel(string(b.State))).FontSize(14).TextColor(p.Text).Wrap().Shrink(1).MinWidth(0)
					if b.Stale {
						ui.Text(c, "(last observed)").FontSize(11).TextColor(p.Text3)
					}
				})
			case 1:
				ui.Text(c, capCount(b.Count, lower)).Font(fontMono).FontSize(12).TextColor(p.Text)
			case 2:
				capKueueDemandCell(c, tk, p, b.DeclaredDemand, "Total across this reason")
			case 3:
				capKueueDemandCell(c, tk, p, b.ReservedQuota, "Total across this reason")
			case 4:
				a.capKueueQueues(c, p, k, b)
			}
		})
		if hidden > 0 || (st.allReasons && len(aw.ByReason) > capKueueVisibleReasons) {
			ui.Row(c.Key("more-reasons")).Padding(8, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).Children(func() {
				label := cond(st.allReasons, "Show fewer reasons", fmt.Sprintf("+%d more %s", hidden, cond(hidden == 1, "reason", "reasons")))
				capDisclosure(c, p, &st.allReasons, label, true)
			})
		}
		if len(aw.Workloads) == 0 {
			return
		}
		ui.Column(c.Key("awaiting-workloads")).Padding(8, 16).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
			n := capCount(aw.WorkloadsMeta.Total, lower)
			if aw.WorkloadsMeta.Truncated {
				n = strconv.Itoa(aw.WorkloadsMeta.Returned) + " of " + n
			}
			ui.Row(c).GapX(12).GapY(2).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				capDisclosure(c.Key("toggle"), p, &st.workloads, "Inspect awaiting Workloads ("+n+")", false)
				ui.Text(c, "Sorted by namespace and name (not admission order) · open any ClusterQueue to browse all").FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
			})
			if !st.workloads {
				return
			}
			wcols := []capCol{{title: "Workload", share: 3}, {title: "Queue", share: 2}, {title: "Kueue reason", share: 3}, {title: "Declared / Reserved", share: 2}, {title: "Created", width: 90}}
			ui.Column(c.Key("table")).Radius(8).Border(1, p.Border).Clip().MinWidth(0).Children(func() {
				capTable(c, p, 860, wcols, len(aw.Workloads), false, func(r, col int) {
					a.capKueueAwaitingCell(c, tk, p, k, aw.Workloads[r], col)
				})
			})
		})
	})
}

func (a *App) capKueueQueues(c *ui.Context, p *palette, k *capacityapi.KueueAdmissionOverview, b capacityapi.KueueReasonBucket) {
	if len(b.Queues) == 0 {
		capMuted(c, p, "—")
		return
	}
	rest := b.QueuesMeta.Total - len(b.Queues)
	ui.Row(c).GapX(6).GapY(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
		for i, q := range b.Queues {
			ui.Row(c.Key(i)).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
				if i > 0 {
					ui.Text(c, "·").FontSize(12).TextColor(p.Text3)
				}
				label := q.Ref.Name
				if q.Ref.Kind == "LocalQueue" {
					capBadge(c, "LQ", "structural")
					if q.Ref.Namespace != "" {
						label = q.Ref.Namespace + "/" + q.Ref.Name
					}
				}
				if capKueueQueueMissing(q, k, string(b.State)) {
					missing := q.Ref.Name
					if q.Ref.Namespace != "" {
						missing = q.Ref.Namespace + "/" + q.Ref.Name
					}
					capMissingQueue(c, p, missing)
				} else if capMonoLink(c.Key("q"), p, label, "") {
					a.capOpenIdentity(q)
				}
			})
		}
		if rest > 0 {
			capBadge(c.Key("rest"), fmt.Sprintf("+%d", rest), "structural").Tooltip(fmt.Sprintf("%d more %s affected by this reason", rest, cond(rest == 1, "queue", "queues")))
		}
	})
}

func capMissingQueue(c *ui.Context, p *palette, name string) {
	ui.Text(c, name).Font(fontMono).FontSize(12).TextColor(p.Text3).Strikethrough().Tooltip("LocalQueue does not exist in this namespace").Wrap().MinWidth(0)
}

// capKueueQueueCell is the Queue column of the Workload tables.
func (a *App) capKueueQueueCell(c *ui.Context, p *palette, k *capacityapi.KueueAdmissionOverview, cq, lq *capacityapi.ResourceIdentity, unresolved bool, state string) {
	ui.Column(c).Gap(2).MinWidth(0).Children(func() {
		switch {
		case cq != nil:
			if capMonoLink(c.Key("cq"), p, cq.Ref.Name, "") {
				a.capOpenIdentity(*cq)
			}
		case unresolved:
			capMuted(c, p, "ClusterQueue unread")
		}
		if lq != nil {
			ui.Row(c).Gap(4).AlignItems(ui.Baseline).MinWidth(0).Children(func() {
				ui.Text(c, "LQ:").FontSize(11).TextColor(p.Text3)
				if capKueueQueueMissing(*lq, k, state) {
					capMissingQueue(c, p, lq.Ref.Name)
				} else if capMonoLink(c.Key("lq"), p, lq.Ref.Name, "") {
					a.capOpenIdentity(*lq)
				}
			})
		}
	})
}

// capKueueWorkloadCell is the Workload column: its name, namespace and owner.
func (a *App) capKueueWorkloadCell(c *ui.Context, p *palette, w capacityapi.ResourceIdentity, owner *capacityapi.ResourceIdentity) {
	ui.Column(c).Gap(2).MinWidth(0).Children(func() {
		if capMonoLink(c.Key("wl"), p, w.Ref.Name, "") {
			a.capOpenIdentity(w)
		}
		ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Baseline).MinWidth(0).Children(func() {
			ui.Text(c, w.Ref.Namespace).FontSize(11).TextColor(p.Text3)
			if owner != nil {
				ui.Row(c).Gap(4).AlignItems(ui.Baseline).MinWidth(0).Children(func() {
					ui.Text(c, "owner:").FontSize(11).TextColor(p.Text3)
					if capMonoLink(c.Key("owner"), p, owner.Ref.Kind+"/"+owner.Ref.Name, "") {
						a.capOpenIdentity(*owner)
					}
				})
			}
		})
	})
}

func (a *App) capKueueAwaitingCell(c *ui.Context, tk *theme.Tokens, p *palette, k *capacityapi.KueueAdmissionOverview, w capacityapi.KueueAdmissionWorkload, col int) {
	switch col {
	case 0:
		a.capKueueWorkloadCell(c, p, w.Workload, w.Owner)
	case 1:
		a.capKueueQueueCell(c, p, k, w.ClusterQueue, w.LocalQueue, w.ClusterQueueUnresolved, string(w.Admission.State))
	case 2:
		detail := capKueueFactDetail(w, false)
		ui.Column(c).Gap(2).MinWidth(0).Children(func() {
			capKueueReasonBadge(c, w.Admission.State, w.Admission.Attention, w.Admission.Stale, detail).AlignSelf(ui.Start)
			if detail != "" {
				ui.Text(c, detail).FontSize(11).TextColor(p.Text3).MaxLines(2).Wrap().MinWidth(0).Tooltip(detail)
			}
		})
	case 3:
		reserved, _ := capKueueDemand(w.ReservedQuota)
		declared, _ := capKueueDemand(w.DeclaredDemand)
		show := func(label, text string, o *capacityapi.QuantityObservation, tip string) {
			ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, label).FontSize(11).TextColor(p.Text3)
				if text != "" {
					ui.Text(c, text).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0)
				} else {
					capMuted(c, p, "Incomplete")
				}
				if o != nil && o.Certainty != capacityapi.CertaintyExact {
					capCertaintyGlyph(c, tk, o.Certainty, tip)
				}
			})
		}
		switch {
		case reserved != "" || (w.ReservedQuota != nil && w.ReservedQuota.Certainty != capacityapi.CertaintyExact):
			show("Reserved:", reserved, w.ReservedQuota, "Reserved quota was partially parsed or approximated; value is a lower bound.")
		case declared != "" || (w.DeclaredDemand != nil && w.DeclaredDemand.Certainty != capacityapi.CertaintyExact):
			show("Declared:", declared, w.DeclaredDemand, "Declared requests were partially parsed or missing podSets; value is a lower bound.")
		default:
			capMuted(c, p, "—")
		}
	case 4:
		ui.Text(c, capAgeTime(w.CreatedAt)).FontSize(12).TextColor(p.Text2)
	}
}

// capKueueFactDetail is the fact behind a Workload's state, with the check
// it came from when the table shows rejections.
func capKueueFactDetail(w capacityapi.KueueAdmissionWorkload, withCheck bool) string {
	f := capKueuePrimaryFact(w)
	if f == nil {
		return ""
	}
	detail := orDefault(f.Message, f.Reason)
	if withCheck && detail != "" && f.Source == "admission_check" && f.Name != "" {
		return f.Name + ": " + detail
	}
	return detail
}

// capKueueSeparated is the web UI's SeparatedWorkloadsTable.
func (a *App) capKueueSeparated(c *ui.Context, tk *theme.Tokens, p *palette, k *capacityapi.KueueAdmissionOverview, s *capacityapi.KueueSeparatedWorkloadsSummary, label string) {
	cols := []capCol{{title: "Workload", share: 3}, {title: "Queue", share: 2}, {title: "Status & evidence", share: 4}, {title: "Created", width: 90}}
	ui.Column(c.Key("table")).Radius(8).Border(1, p.Border).Clip().MinWidth(0).Children(func() {
		capTable(c, p, 760, cols, len(s.Workloads), false, func(r, col int) {
			w := s.Workloads[r]
			switch col {
			case 0:
				a.capKueueWorkloadCell(c, p, w.Workload, nil)
			case 1:
				a.capKueueQueueCell(c, p, k, w.ClusterQueue, w.LocalQueue, false, string(w.Admission.State))
			case 2:
				detail := capKueueFactDetail(w, false)
				shown := capKueueFactDetail(w, true)
				ui.Column(c).Gap(2).MinWidth(0).Children(func() {
					capKueueReasonBadge(c, w.Admission.State, w.Admission.Attention, w.Admission.Stale, detail).AlignSelf(ui.Start)
					if shown != "" {
						ui.Text(c, shown).FontSize(11).TextColor(p.Text3).MaxLines(2).Wrap().MinWidth(0).Tooltip(shown)
					}
				})
			case 3:
				ui.Text(c, capAgeTime(w.CreatedAt)).FontSize(12).TextColor(p.Text2)
			}
		})
	})
	if s.WorkloadsMeta.Truncated {
		ui.Text(c.Key("more"), fmt.Sprintf("Showing %d of %s %s Workloads.", s.WorkloadsMeta.Returned, capCount(s.WorkloadsMeta.Total, s.Certainty != capacityapi.CertaintyExact), label)).
			FontSize(11).TextColor(p.Text3)
	}
}

const capAdmittedLowerTip = "Lower bound — Workload, Pod, or Pod-owner visibility is partial, an ownership chain was not fully followed, or identity matching was ambiguous."

// capKueueAdmitted is the footer for admitted Workloads whose Pods are still
// Pending: already counted in Pending pods, never added to Kueue demand.
func (a *App) capKueueAdmitted(c *ui.Context, tk *theme.Tokens, p *palette, k *capacityapi.KueueAdmissionOverview, lower bool) {
	st := &a.capacity.kueue
	ap := k.AdmittedWithPendingPods
	ui.Column(c.Key("admitted")).Padding(10, 16).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle).MinWidth(0).Children(func() {
		switch {
		case ap == nil:
			ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, "Admitted, Pods pending").FontSize(12).FontWeight(500).TextColor(p.Text2)
				ui.Text(c, "Unavailable (Pod visibility required — not zero)").FontSize(12).TextColor(p.Text3)
			})
		case ap.WorkloadCount == 0:
			ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Admitted, Pods pending: none observed").FontSize(12).FontWeight(500).TextColor(p.Text2)
					capCertaintyGlyph(c, tk, ap.Certainty, capAdmittedLowerTip)
				})
				ui.Text(c, "Partial Pod or owner-chain visibility — not a definitive zero").FontSize(12).TextColor(p.Text3)
			})
		default:
			cnt := func(n int) string { return capCount(n, lower) }
			label := fmt.Sprintf("Admitted, Pods pending: %s %s · %s Pending %s", cnt(ap.WorkloadCount), cond(ap.WorkloadCount == 1, "Workload", "Workloads"),
				cnt(ap.PendingPodCount), cond(ap.PendingPodCount == 1, "Pod", "Pods"))
			ui.Row(c).GapX(12).GapY(2).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					capDisclosure(c.Key("toggle"), p, &st.admitted, label, false)
					if lower {
						capCertaintyGlyph(c, tk, ap.Certainty, capAdmittedLowerTip)
					}
				})
				ui.Text(c, "Already counted in Pending pods above — not added to Kueue awaiting demand").FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
			})
			if !st.admitted {
				return
			}
			ui.Row(c).GapX(16).GapY(4).Wrap().AlignItems(ui.Center).Children(func() {
				if ap.PendingPodRequests != nil {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Pending Pod requests (subset of Pending pods):").FontSize(12).TextColor(p.Text3)
						capKueueDemandCell(c, tk, p, ap.PendingPodRequests, "Total Pending Pod requests")
					})
				}
				if ap.ReservedQuota != nil {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Reserved Kueue quota:").FontSize(12).TextColor(p.Text3)
						capKueueDemandCell(c, tk, p, ap.ReservedQuota, "Total reserved Kueue quota")
					})
				}
			})
			cols := []capCol{{title: "Workload", share: 3}, {title: "Queue", share: 2}, {title: "Pending Pods", width: 110}, {title: "Pending Pod requests", share: 2}, {title: "Reserved quota", share: 2}}
			ui.Column(c.Key("table")).Radius(8).Border(1, p.Border).Clip().MinWidth(0).Children(func() {
				capTable(c, p, 800, cols, len(ap.Workloads), false, func(r, col int) {
					w := ap.Workloads[r]
					switch col {
					case 0:
						a.capKueueWorkloadCell(c, p, w.Workload, w.Owner)
					case 1:
						a.capKueueQueueCell(c, p, k, w.ClusterQueue, w.LocalQueue, false, "")
					case 2:
						ui.Text(c, capCount(w.PendingPodCount, lower)).Font(fontMono).FontSize(12).TextColor(p.Text)
						if w.PodsReadyStatus == "False" {
							ui.Text(c, "PodsReady=False").FontSize(11).TextColor(p.Text3)
						}
					case 3:
						capKueueDemandCell(c, tk, p, w.PendingPodRequests, "Pending Pod requests")
					case 4:
						capKueueDemandCell(c, tk, p, w.ReservedQuota, "Reserved Kueue quota")
					}
				})
			})
			if ap.WorkloadsMeta.Truncated {
				ui.Text(c.Key("more"), fmt.Sprintf("Showing %d of %s admitted Workloads with Pending Pods.", ap.WorkloadsMeta.Returned, cnt(ap.WorkloadsMeta.Total))).
					FontSize(11).TextColor(p.Text3)
			}
		}
	})
}
