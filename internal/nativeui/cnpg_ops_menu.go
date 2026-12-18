package nativeui

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// The operations a CloudNativePG object's header offers, each saying what it
// does and, when it cannot be done, why
// (web/src/components/cnpg/actions/CNPGClusterActions.tsx,
// CNPGInstanceActions.tsx, CNPGScheduleActions.tsx, CNPGPoolerActions.tsx).

// pgOpItem is one operation. reason, when set, is why it cannot be chosen; a
// described item shows it in place of its description.
type pgOpItem struct {
	key, label, desc, reason string
	danger, divider          bool
}

// pgOpCapReason is why a capability does not allow its action; a missing one
// says nothing.
func pgOpCapReason(c *integration.ActionCapability) string {
	if c == nil {
		return ""
	}
	return pgOpReason(*c)
}

// pgOpUnavailable is what stands for every reason while the capabilities are
// not known.
func pgOpUnavailable(ok bool, err error) string {
	switch {
	case ok:
		return ""
	case err != nil:
		return "Actions unavailable: what you may do could not be checked (" + err.Error() + ")"
	}
	return "Checking what you may do…"
}

// pgOpClusterMenu is the Cluster's menu. In a drawer it also holds Back up now
// and Switch primary, which a page shows as buttons. restoreBlocked is why
// nothing can be restored from this Cluster, as far as the workspace tells.
func pgOpClusterMenu(caps *cnpgsvc.CNPGClusterCapabilitiesResponse, unavailable, restoreBlocked string, compact bool) []pgOpItem {
	var acts *cnpgsvc.CNPGClusterActions
	var facts cnpgsvc.CNPGClusterFacts
	if caps != nil {
		acts, facts = &caps.Actions, caps.Facts
	}
	capOf := func(pick func(*cnpgsvc.CNPGClusterActions) *integration.ActionCapability) *integration.ActionCapability {
		if acts == nil {
			return nil
		}
		return pick(acts)
	}
	action := func(key, label, desc string, pick func(*cnpgsvc.CNPGClusterActions) *integration.ActionCapability) pgOpItem {
		c := capOf(pick)
		it := pgOpItem{key: key, label: label, desc: desc}
		if c == nil || !c.Allowed {
			it.reason = orDefault(unavailable, orDefault(pgOpCapReason(c), "Not available"))
		}
		return it
	}
	var out []pgOpItem
	if compact {
		out = append(out,
			action("backup", "Back up now", "Create an on-demand Backup", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Backup }),
			action("switchover", "Switch primary (switchover)…", "Promote a standby; the primary becomes a standby", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Switchover }))
	}
	out = append(out,
		action("restart", "Restart instances…", "Restart every instance, one at a time", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Restart }),
		action("reload", "Reload configuration…", "Apply PostgreSQL settings without a restart", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Reload }),
		action("fence", "Fence instances…", "Stop PostgreSQL on chosen instances; Pods and data stay", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Fence }),
		action("unfence", "Lift fencing…", "Start PostgreSQL again on fenced instances", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Unfence }))
	if facts.Hibernated {
		out = append(out, action("rehydrate", "Resume from hibernation…", "Start the instances again on their volumes", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Rehydrate }))
	} else {
		h := action("hibernate", "Hibernate…", "Shut every instance down; storage is kept", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Hibernate })
		h.danger = true
		out = append(out, h)
	}
	psql := action("psql", "Open SQL shell (psql)", "psql on the primary, as the postgres superuser", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Psql })
	if psql.reason == "" && facts.CurrentPrimary == "" {
		psql.reason = "No primary instance is reported"
	}
	psql.divider = true
	out = append(out, psql)
	if facts.Maintenance.InProgress {
		out = append(out, action("unsetMaintenance", "End node maintenance…", "Protect instances from node drains again", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.UnsetMaintenance }))
	} else {
		out = append(out, action("setMaintenance", "Allow node maintenance…", "Let a node drain take an instance down", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.SetMaintenance }))
	}
	restore := action("restore", "Restore to a new cluster…", "A new cluster from this cluster's backups; this one is not changed", func(a *cnpgsvc.CNPGClusterActions) *integration.ActionCapability { return &a.Restore })
	if restore.reason == "" {
		restore.reason = restoreBlocked
	}
	restore.divider = true
	return append(out, restore, pgOpItem{key: "report", label: "Download diagnostic report…", desc: "Cluster, instance and operator state in one file"})
}

// pgOpInstanceLinks are the operations on one instance's card. Destroy opens
// unfenced too: its dialog explains the fence and offers it.
func pgOpInstanceLinks(caps *cnpgsvc.CNPGClusterCapabilitiesResponse, pod string) []pgOpItem {
	if caps == nil || !slices.ContainsFunc(caps.Facts.Instances, func(i cnpgsvc.CNPGInstanceFact) bool { return i.Pod == pod }) {
		return nil
	}
	f := caps.Facts
	primary := pod == f.CurrentPrimary
	allFenced := f.FencedInstances.All
	fenced := allFenced || slices.Contains(f.FencedInstances.Instances, pod)
	per, hasPer := caps.InstanceActions[pod]
	reasonOf := func(c integration.ActionCapability) string {
		if !hasPer {
			return "Not available for this instance"
		}
		return pgOpReason(c)
	}
	// An instance verdict the server did not give falls back to the cluster's.
	capFor := func(own integration.ActionCapability, cluster integration.ActionCapability) string {
		if hasPer {
			return pgOpReason(own)
		}
		return pgOpReason(cluster)
	}
	out := []pgOpItem{{key: "psql", label: "psql", reason: reasonOf(per.Psql)}}
	if !primary {
		out = append(out, pgOpItem{key: "switchover", label: "Promote", reason: capFor(per.SwitchoverTarget, caps.Actions.Switchover)})
	}
	out = append(out, pgOpItem{key: "restartInstance", label: "Restart", reason: capFor(per.Restart, caps.Actions.RestartInstance)})
	if fenced {
		why := capFor(per.Unfence, caps.Actions.Unfence)
		if allFenced {
			why = "The whole cluster is fenced; lift it from the cluster menu"
		}
		out = append(out, pgOpItem{key: "unfence", label: "Lift fence", reason: why})
	} else {
		out = append(out, pgOpItem{key: "fence", label: "Fence", reason: capFor(per.Fence, caps.Actions.Fence)})
	}
	if !primary {
		it := pgOpItem{key: "destroy", label: "Destroy…", danger: true}
		if fenced {
			it.reason = reasonOf(per.Destroy)
		}
		out = append(out, it)
	}
	return out
}

// pgOpMenuOpen is the header menu that is open, by object.
func (a *App) pgOpMenu(c *ui.Context, p *palette, id, label string, alignStart bool, items []pgOpItem, choose func(string)) {
	s := &a.cnpgOps
	open := s.headerMenu == id
	b := ui.ButtonBase(c).Label(label).Padding(6, 8).Radius(6).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).Tooltip(label)
	b.Background(cond(b.Hovered() || open, p.Hover, p.Surface)).Border(1, p.Border)
	b.Children(func() { ui.Icon(c, lucide.Ellipsis()).FontSize(14).TextColor(p.Text2) })
	if b.Clicked() {
		open = !open
	}
	if open {
		chosen := false
		panel := ui.PopoverBase(c.Key("panel"), b, &open, func(panel ui.Element) {
			if alignStart {
				panel.AttachTo(b, ui.AnchorBottomLeft, ui.AnchorTopLeft)
			} else {
				panel.AttachTo(b, ui.AnchorBottomRight, ui.AnchorTopRight)
			}
			// As the web's menu: the arrows move among every item, a blocked
			// one included, so its reason is read; Enter on it does nothing.
			popupPanel(panel, p, 320, label).Padding(4).FocusGroup(ui.Vertical).Children(func() {
				for i, it := range items {
					if it.divider {
						ui.Box(c.Key("div:"+it.key)).Height(1).Margin(4, 0).Background(p.Border)
					}
					blocked := it.reason != ""
					row := ui.ButtonBase(c.Key(it.key)).Label(it.label).Column().Gap(2).Padding(6, 10).Radius(6).AlignItems(ui.Start).MinWidth(0).FocusRing(false)
					if i == 0 {
						row.AutoFocus(ui.FocusOptions{PreventScroll: true})
					}
					if !blocked {
						row.Cursor(ui.CursorPointer)
					}
					if row.Focused() || (!blocked && row.Hovered()) {
						row.Background(p.Hover)
					}
					row.Children(func() {
						ink := cond(it.danger, p.Error, p.Text)
						ui.Text(c, it.label).FontSize(13).TextColor(cond(blocked, p.Text3, ink)).Wrap().MinWidth(0)
						if text := orDefault(it.reason, it.desc); text != "" {
							ui.Text(c, text).FontSize(11).TextColor(p.Text3).Wrap().MinWidth(0)
						}
					})
					if row.Clicked() && !blocked {
						open, chosen = false, true
						choose(it.key)
					}
				}
			})
		})
		// The focus goes back to the trigger, so a dialog the choice opens
		// hands it back there when it closes, as the web's menu does.
		if chosen || panel.Dismissed() && panel.FocusWithin() {
			b.Focus(ui.FocusOptions{PreventScroll: true})
		}
	}
	switch {
	case open:
		s.headerMenu = id
	case s.headerMenu == id:
		s.headerMenu = ""
	}
}

// cnpgClusterMenu is the Cluster's "More cluster actions" menu. A failed
// capabilities read has its way out here.
func (a *App) cnpgClusterMenu(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	t := d.pgTarget()
	var caps *cnpgsvc.CNPGClusterCapabilitiesResponse
	if o.caps.ok {
		caps = &o.caps.data
	}
	unavailable := pgOpUnavailable(o.caps.ok, o.caps.err)
	restoreBlocked := ""
	if o.loaded {
		restoreBlocked = pgRecAssess(o.data, o.loaded, d.namespace, d.read.Resource).disabled
	}
	items := pgOpClusterMenu(caps, unavailable, restoreBlocked, !d.full)
	if !o.caps.ok && o.caps.err != nil {
		again := pgOpItem{key: "recheck", label: "Check again", desc: unavailable}
		if o.caps.loading {
			again.reason = unavailable
		}
		items = append([]pgOpItem{again}, items...)
	}
	a.pgOpMenu(c, p, "cluster:"+d.namespace+"/"+d.name, "More cluster actions", !d.full, items, func(key string) {
		if key == "recheck" {
			delete(o.due, "caps")
			return
		}
		a.openCNPGAction(t, key, nil)
	})
}

// pgOpButton is a header button that names why it cannot be used.
func (a *App) pgOpButton(c *ui.Context, label, reason, hint string, run func()) {
	ui.Box(c).Shrink(0).Tooltip(orDefault(reason, hint)).Children(func() {
		if a.settingsButton(c, label, setSecondary, reason != "") {
			run()
		}
	})
}

// cnpgScheduleHeader is a ScheduledBackup's operations; nothing shows until
// what the caller may do is known.
func (a *App) cnpgScheduleHeader(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	l := &o.overview.schedule
	pollRead(a, o.due, "schedule", l, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGScheduleCapabilitiesResponse, error) {
		return a.client.CNPGScheduleCapabilities(ctx, d.namespace, d.name)
	}, nil)
	if !l.ok {
		return
	}
	data, t := &l.data, d.pgTarget()
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		ui.Row(c.Key("buttons")).Gap(6).AlignItems(ui.Center).Children(func() {
			btn := func(key, label string, cap integration.ActionCapability) {
				a.pgOpButton(c.Key(key), label, pgOpReason(cap), "", func() { a.openCNPGAction(t, key, nil) })
			}
			btn("run", "Run now", data.Actions.Run)
			if data.Facts.Suspended {
				btn("resume", "Resume", data.Actions.Resume)
			} else {
				btn("suspend", "Suspend", data.Actions.Suspend)
			}
			btn("setSchedule", "Edit schedule", data.Actions.SetSchedule)
		})
		if !d.full || data.Actions.Run.Allowed {
			return
		}
		destination := data.Actions.Run.ReasonCode == "backup_destination"
		ui.Row(c.Key("blocker")).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, pgOpReason(data.Actions.Run)).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
			if cluster := data.Facts.Cluster; cluster != "" && destination && pgConfLink(c.Key("cluster"), p, "Cluster "+cluster+" Backups →") {
				a.pgScreenOpenPage("Cluster", cnpgGroup, d.namespace, cluster, tabPGBackups)
			}
		})
		if destination {
			ui.Row(c.Key("repair")).Children(func() {
				if a.settingsButton(c, "Match "+d.name+" to the Barman plugin…", setSecondary, false) {
					a.openCNPGScheduleRepair(d.namespace, d.name)
				}
			})
		}
	})
}

// cnpgPoolerHeader pauses or resumes a Pooler once what the caller may do is
// known.
func (a *App) cnpgPoolerHeader(c *ui.Context, d *detailState) {
	o := d.pg()
	l := &o.overview.poolerCaps
	pollRead(a, o.due, "pooler-caps", l, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGPoolerCapabilitiesResponse, error) {
		return a.client.CNPGPoolerCapabilities(ctx, d.namespace, d.name)
	}, nil)
	if !l.ok {
		return
	}
	verb, label, capab := "pause", "Pause", l.data.Actions.Pause
	if l.data.Facts.Paused {
		verb, label, capab = "resume", "Resume", l.data.Actions.Resume
	}
	t := d.pgTarget()
	a.pgOpButton(c.Key(verb), label, pgOpReason(capab), "", func() { a.openCNPGAction(t, verb, nil) })
}
