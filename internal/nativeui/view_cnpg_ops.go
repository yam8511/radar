package nativeui

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/integration"
)

// The write side of the CloudNativePG workspace: every operation dialog, and
// the operations being followed.

// cnpgTarget names the object an operation acts on.
type cnpgTarget struct{ Kind, Namespace, Name string }

type cnpgOpsState struct {
	dl *pgOpDialog
	// outcomes are the writes whose result is open, by object and context.
	outcomes map[string]*pgOpOutcome

	ops    []*pgOp
	nextID int
	watch  map[string]*pgOpWatch
	// listed is the Cluster whose operations the list shows.
	listed *cnpgTarget

	report  *pgOpReport
	connect *cnpgTarget
	create  *pgOpCreate
	// headerMenu is the header menu that is open, by object.
	headerMenu string
	// blocked is the instance operation chosen while it cannot be done, by
	// instance: its reason shows under the card's operations.
	blocked map[string]string
}

// cnpgActionDialogs draws the open operation dialog.
func (a *App) cnpgActionDialogs(c *ui.Context) {
	a.pgOpView(c)
	a.pgOpListView(c)
	a.pgOpReportView(c)
	a.pgOpConnectView(c)
	a.pgOpCreateView(c)
}

// openCNPGAction opens the confirmation of one operation, or what stands in
// for one. Params not listed as optional are required.
//
//	Cluster:
//	  backup               target (optional: "primary" or "prefer-standby")
//	  switchover           instance (optional: the standby to promote)
//	  restart, reload, hibernate, rehydrate, setMaintenance, unsetMaintenance
//	  fence, unfence       instance (optional: without it the dialog asks which)
//	  restartInstance      instance
//	  destroy              instance
//	  cancelBackend        pod, podUID, pid, backendStart (as the sessions read
//	                       gives it), user, state, database, query (optional, shown only)
//	  terminateBackend     the same, and xactAge (optional: how long its
//	                       transaction has been open, as text)
//	  resize               claim (a claim's name), or role and tablespace:
//	                       role is "data", "wal" or "tablespace"
//	  report, connect
//	  psql                 instance (optional: without it, the primary)
//	  restore              opens openCNPGRestore for the Cluster
//	ScheduledBackup:
//	  run, suspend, resume, setSchedule
//	Pooler:
//	  pause, resume
func (a *App) openCNPGAction(t cnpgTarget, verb string, params map[string]string) {
	switch {
	case t.Kind != "Cluster":
	case verb == "report":
		a.cnpgOps.report = &pgOpReport{t: t, context: a.context, tail: "1000"}
		return
	case verb == "connect":
		a.cnpgOps.connect = &t
		return
	case verb == "psql":
		a.openPSQL(t, params["instance"])
		return
	case verb == "restore":
		a.openCNPGRestore("Cluster", t.Namespace, t.Name)
		return
	case verb == "destroy":
		verb = "destroyInstance"
	}
	a.openPGOp(t, verb, params)
}

func (d *detailState) pgTarget() cnpgTarget { return cnpgTarget{d.item.Kind, d.namespace, d.name} }

// cnpgActionStrip is the row of operations under an object's title, where the
// tracker has room beside them.
func (a *App) cnpgActionStrip(c *ui.Context, p *palette, d *detailState) {
	if !isCNPG(d.item) || !d.loaded || d.err != nil ||
		!slices.Contains([]string{"Cluster", "ScheduledBackup", "Pooler", "Backup", "ObjectStore"}, d.item.Kind) {
		return
	}
	ui.Row(c.Key("cnpg-strip")).Shrink(0).Padding(cond[float32](d.full, 0, 8), 16, cond[float32](d.full, 8, 0), 16).Background(cond(d.full, p.Surface, ui.Transparent)).Children(func() {
		a.cnpgHeaderActions(c, p, d)
	})
}

// cnpgHeaderActions are the operations a title carries; a Cluster's others
// are in its own menu.
func (a *App) cnpgHeaderActions(c *ui.Context, p *palette, d *detailState) {
	if !isCNPG(d.item) || d.read.Resource == nil {
		return
	}
	obj := d.read.Resource
	restore := func(label, blocker string) {
		ui.Box(c.Key("restore")).Shrink(0).Tooltip(orDefault(blocker, "Creates a new Cluster; nothing existing is changed")).Children(func() {
			if a.settingsButton(c, label, setSecondary, blocker != "") {
				a.openCNPGRestore(d.item.Kind, d.namespace, d.name)
			}
		})
	}
	ui.Row(c.Key("cnpg-actions")).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		switch d.item.Kind {
		case "Cluster":
			a.cnpgClusterHeader(c, p, d)
		case "ScheduledBackup":
			a.cnpgScheduleHeader(c.Key("schedule"), p, d)
		case "Pooler":
			a.cnpgPoolerHeader(c, d)
		case "Backup":
			restore("Restore from this backup", pgOpRestoreBlocker(obj))
		case "ObjectStore":
			restore("Restore a cluster from this store", "")
		}
	})
}

// cnpgClusterHeader is the Cluster's header: the operations being followed,
// Connect, then Back up now and Switchover on the page (in a drawer, Logs, and
// the two move into the menu), then the menu of everything else.
func (a *App) cnpgClusterHeader(c *ui.Context, p *palette, d *detailState) {
	t, o := d.pgTarget(), d.pg()
	a.cnpgOperations(c.Key("operations"), p, d.namespace, d.name)
	ui.Box(c.Key("connect")).Shrink(0).Tooltip("Hosts, database, owner and the credentials Secret applications use").Children(func() {
		if a.settingsButton(c, "Connect", setSecondary, false) {
			a.openCNPGAction(t, "connect", nil)
		}
	})
	if !d.full {
		if a.settingsButton(c.Key("logs"), "Logs", setSecondary, false) {
			a.openFull(tabLogs)
		}
	} else {
		unavailable := pgOpUnavailable(o.caps.ok, o.caps.err)
		reason := func(cap integration.ActionCapability) string {
			return orDefault(unavailable, pgOpReason(cap))
		}
		a.pgOpButton(c.Key("backup"), "Back up now", reason(o.caps.data.Actions.Backup), "Create an on-demand Backup", func() { a.openCNPGAction(t, "backup", nil) })
		a.pgOpButton(c.Key("switchover"), "Switchover", reason(o.caps.data.Actions.Switchover), "Promote a standby to primary", func() { a.openCNPGAction(t, "switchover", nil) })
	}
	a.cnpgClusterMenu(c.Key("more"), p, d)
}

// pgOpRestoreBlocker is why a Backup cannot be restored from.
func pgOpRestoreBlocker(b map[string]any) string {
	if str(b, "status", "phase") != "completed" {
		return "Only a completed Backup can be restored"
	}
	if (str(b, "spec", "method") == "plugin" || str(b, "status", "method") == "plugin") && str(b, "status", "backupId") == "" {
		return "The Backup records no backup ID, which a plugin restore needs"
	}
	return ""
}

// cnpgInstanceActions are the operations of one instance, as links that say
// why when they cannot be used; choosing a blocked one writes the reason under
// them (cnpgInstanceBlocked).
func (a *App) cnpgInstanceActions(c *ui.Context, p *palette, d *detailState, pod string) {
	caps := &d.pg().caps
	if !caps.ok {
		return
	}
	id := d.namespace + "/" + d.name + "/" + pod
	for _, it := range pgOpInstanceLinks(&caps.data, pod) {
		blocked := it.reason != ""
		l := ui.ButtonBase(c.Key(it.key)).Label(strings.TrimSuffix(it.label, "…") + " " + pod).Row().Shrink(0)
		if blocked {
			l.Tooltip(it.reason)
		} else {
			l.Cursor(ui.CursorPointer)
		}
		l.Children(func() {
			ui.Text(c, it.label).FontSize(12).SingleLine().TextColor(cond(blocked, p.Text3, cond(l.Hovered(), p.Accent, p.AccentText)))
		})
		if !l.Clicked() {
			continue
		}
		if blocked {
			if a.cnpgOps.blocked == nil {
				a.cnpgOps.blocked = map[string]string{}
			}
			a.cnpgOps.blocked[id] = it.key
			continue
		}
		delete(a.cnpgOps.blocked, id)
		a.openCNPGAction(d.pgTarget(), it.key, map[string]string{"instance": pod})
	}
}

// cnpgInstanceBlocked is why the instance operation last chosen cannot be
// done, while it still cannot.
func (a *App) cnpgInstanceBlocked(c *ui.Context, p *palette, d *detailState, pod string) {
	caps := &d.pg().caps
	key, ok := a.cnpgOps.blocked[d.namespace+"/"+d.name+"/"+pod]
	if !ok || !caps.ok {
		return
	}
	for _, it := range pgOpInstanceLinks(&caps.data, pod) {
		if it.key == key && it.reason != "" {
			ui.Text(c, it.reason).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Label(it.reason)
		}
	}
}

// cnpgMaintenanceBanner says a maintenance window is open on the Cluster. It
// suspends self-healing, so the way out is on the banner itself.
func (a *App) cnpgMaintenanceBanner(c *ui.Context, p *palette, d *detailState) {
	if on, _ := dig(d.read.Resource, "spec", "nodeMaintenanceWindow", "inProgress").(bool); !on {
		return
	}
	reuse := true
	if v, set := dig(d.read.Resource, "spec", "nodeMaintenanceWindow", "reusePVC").(bool); set {
		reuse = v
	}
	ui.Column(c).Gap(8).Padding(10, 12).Radius(8).Border(1, p.Warning.Alpha(0.4)).Background(p.Warning.Alpha(0.08)).MinWidth(0).Children(func() {
		ui.Text(c, "Node maintenance in progress").FontSize(13).FontWeight(600).TextColor(p.Text)
		setSmall(c, p, "Self-healing, rolling updates and disruption budgets are limited: an instance on a drained node "+
			cond(reuse, "waits for that node and keeps its volume.", "is rebuilt elsewhere on a new volume.")+" Lift this as soon as the node work is done.")
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if a.settingsButton(c.Key("lift"), "Lift maintenance…", setBrand, false) {
				a.openCNPGAction(d.pgTarget(), "unsetMaintenance", nil)
			}
			ui.Text(c, "spec.nodeMaintenanceWindow.inProgress").Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine().MinWidth(0)
		})
	})
}

// openPSQL opens psql in an instance's postgres container, over the user's own
// pods/exec: as the postgres superuser on the local socket, like kubectl cnpg
// psql.
func (a *App) openPSQL(t cnpgTarget, pod string) {
	at := a.context
	go func() {
		caps, err := a.client.CNPGClusterCapabilities(context.Background(), t.Namespace, t.Name)
		a.post(func() {
			if at != a.context {
				return
			}
			if err != nil {
				log.Printf("[nativeui] Failed to read what psql needs on Cluster %s/%s: %v", t.Namespace, t.Name, err)
				a.toast = "psql was not opened: " + err.Error()
				return
			}
			primary := caps.Facts.CurrentPrimary
			capab := caps.Actions.Psql
			if pod == "" {
				pod = primary
			} else if per, ok := caps.InstanceActions[pod]; ok {
				capab = per.Psql
			}
			why := pgOpReason(capab)
			if why == "" && pod == "" {
				why = "no primary instance is reported"
			}
			if why != "" {
				a.toast = "psql was not opened: " + why
				return
			}
			uid := ""
			for _, i := range caps.Facts.Instances {
				if i.Pod == pod {
					uid = i.PodUID
				}
			}
			tab, opened := a.openDockTab(&dockTab{kind: dockTerminal, title: "psql · " + pod, namespace: t.Namespace, pod: pod, uid: uid,
				container: "postgres", containers: []string{"postgres"}, program: "psql"})
			if opened {
				a.startShell(tab)
			}
			a.notice = "psql as postgres (superuser) · currently " + cond(pod == primary, "the primary: read-write", "a standby: read-only while it stays a standby")
		})
	}()
}

// pgOpConnectView is how applications reach the Cluster, from its header.
func (a *App) pgOpConnectView(c *ui.Context) {
	t := a.cnpgOps.connect
	if t == nil {
		return
	}
	d := a.detail
	if d == nil || !isCNPGCluster(d.item) || d.namespace != t.Namespace || d.name != t.Name || a.switching() {
		a.cnpgOps.connect = nil
		return
	}
	p := a.pal()
	if !overlayDialog(c.Key("cnpg-connect"), p, "Connect", 640, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Connect to "+t.Name, "Commands to copy and run yourself. Radar doesn’t open a connection.", close)
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(12).MinWidth(0).Children(func() { a.cnpgConnectSection(c, p, d) })
		})
	}) {
		a.cnpgOps.connect = nil
	}
}
