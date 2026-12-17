package nativeui

import (
	"context"
	"log"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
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
	// menu is the instance whose menu is open.
	menu string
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

// cnpgHeaderActions are the operations a title carries. The rest are in the
// Actions menu.
func (a *App) cnpgHeaderActions(c *ui.Context, p *palette, d *detailState) {
	if !isCNPG(d.item) || d.read.Resource == nil {
		return
	}
	t, obj := d.pgTarget(), d.read.Resource
	button := func(key, label, verb string) {
		if a.settingsButton(c.Key(key), label, setSecondary, false) {
			a.openCNPGAction(t, verb, nil)
		}
	}
	restore := func(blocker string) {
		ui.Box(c.Key("restore")).Shrink(0).Tooltip(blocker).Children(func() {
			if a.settingsButton(c, "Restore to a new cluster", setSecondary, blocker != "") {
				a.openCNPGRestore(d.item.Kind, d.namespace, d.name)
			}
		})
	}
	ui.Row(c.Key("cnpg-actions")).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		switch d.item.Kind {
		case "Cluster":
			button("connect", "Connect", "connect")
			if d.full {
				button("backup", "Back up now", "backup")
				button("switchover", "Switchover", "switchover")
			} else if a.settingsButton(c.Key("logs"), "Logs", setSecondary, false) {
				a.openFull(tabLogs)
			}
			a.cnpgOperations(c.Key("operations"), p, d.namespace, d.name)
		case "ScheduledBackup":
			suspended, _ := dig(obj, "spec", "suspend").(bool)
			button("run", "Run now", "run")
			if suspended {
				button("resume", "Resume", "resume")
			} else {
				button("suspend", "Suspend", "suspend")
			}
			button("schedule", "Edit schedule", "setSchedule")
		case "Pooler":
			if paused, _ := dig(obj, "spec", "pgbouncer", "paused").(bool); paused {
				button("resume", "Resume", "resume")
			} else {
				button("pause", "Pause", "pause")
			}
		case "Backup":
			restore(pgOpRestoreBlocker(obj))
		case "ObjectStore":
			restore("")
		}
	})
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

// cnpgInstanceActions is the menu of one instance.
func (a *App) cnpgInstanceActions(c *ui.Context, p *palette, d *detailState, pod string) {
	caps := &d.pg().caps
	if !caps.ok {
		return
	}
	f := caps.data.Facts
	if !slices.ContainsFunc(f.Instances, func(i cnpgsvc.CNPGInstanceFact) bool { return i.Pod == pod }) {
		return
	}
	primary := pod == f.CurrentPrimary
	items := []overlay.MenuItem{{Key: "psql", Label: "Open psql", Icon: lucide.SquareTerminal()}}
	if !primary {
		items = append(items, overlay.MenuItem{Key: "switchover", Label: "Promote…", Icon: lucide.Repeat()})
	}
	items = append(items, overlay.MenuItem{Key: "restartInstance", Label: "Restart…", Icon: lucide.RotateCw()})
	if f.FencedInstances.All || slices.Contains(f.FencedInstances.Instances, pod) {
		items = append(items, overlay.MenuItem{Key: "unfence", Label: "Lift fence…", Icon: lucide.Play()})
	} else {
		items = append(items, overlay.MenuItem{Key: "fence", Label: "Fence…", Icon: lucide.OctagonPause()})
	}
	if !primary {
		items = append(items, overlay.MenuItem{Divider: true}, overlay.MenuItem{Key: "destroy", Label: "Destroy…", Icon: lucide.Trash2(), Danger: true})
	}
	id := d.namespace + "/" + pod
	open := a.cnpgOps.menu == id
	chosen := overlay.DropdownMenu(c, &open, overlay.DropdownMenuProps{Items: items}, func(b ui.Element) {
		b.Label("Actions for "+pod).Size(28, 28).Radius(6).Center().Shrink(0).Cursor(ui.CursorPointer).Background(cond(b.Hovered() || open, p.Hover, ui.Transparent))
		b.Children(func() { ui.Icon(c, lucide.EllipsisVertical()).FontSize(16).TextColor(p.Text2) })
	})
	if open {
		a.cnpgOps.menu = id
	} else if a.cnpgOps.menu == id {
		a.cnpgOps.menu = ""
	}
	if chosen != "" {
		a.openCNPGAction(d.pgTarget(), chosen, map[string]string{"instance": pod})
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
		dialogHead(c, p, "Connect to "+t.Name, "Cluster "+t.Namespace+"/"+t.Name, close)
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(12).MinWidth(0).Children(func() { a.cnpgConnectSection(c, p, d) })
		})
	}) {
		a.cnpgOps.connect = nil
	}
}
