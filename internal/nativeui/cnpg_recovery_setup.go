package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

// Setting up a Cluster's backups: the guide, and the dialogs it leads to —
// attaching an archive, creating a schedule, repairing a schedule's method.

// pgRecGuide walks through protecting the Cluster whose page is open.
type pgRecGuide struct {
	ns, name, context string
	operator          loaded[cnpgsvc.CNPGOperatorResponse]
	asked             bool
}

func (a *App) openPGRecGuide(ns, name string) {
	a.cnpgRestore.guide = &pgRecGuide{ns: ns, name: name, context: a.context}
}

// pgRecSetup is what the guide makes of the Cluster's declarations.
type pgRecSetup struct {
	plugin   cnpgrules.BackupPlugin
	attached bool
	// foreign: the Cluster backs up another way, which the guide leaves alone.
	foreign            bool
	stores             []string
	matching, repairs  []map[string]any
	schedulesRead      bool
	pluginKnownMissing bool
}

func pgRecSetupOf(w cnpgWorkspace, cluster map[string]any, op *cnpgsvc.CNPGOperatorResponse) pgRecSetup {
	ns, name := pgRecMeta(cluster)
	obj := pgCluster(cluster)
	d := cnpgrules.ParseBackupDeclaration(obj)
	s := pgRecSetup{foreign: d.InTreeConfigured || d.SnapshotsConfigured, schedulesRead: readable(w.coverage("scheduledBackups"), ns)}
	s.plugin, _ = d.BarmanPlugin()
	s.attached = s.plugin.ObjectStore != "" && s.plugin.WALArchiver
	for _, p := range d.Plugins {
		s.foreign = s.foreign || p.Enabled && p.WALArchiver && p.Name != cnpgrules.BarmanPluginName
	}
	for _, st := range w.Objects["objectStores"] {
		if sns, sname := pgRecMeta(st); sns == ns {
			s.stores = append(s.stores, sname)
		}
	}
	for _, sb := range w.Objects["scheduledBackups"] {
		if str(sb, "metadata", "namespace") != ns || str(sb, "spec", "cluster", "name") != name {
			continue
		}
		method := orDefault(str(sb, "spec", "method"), "barmanObjectStore")
		blocked := d.DestinationBlocker(str(sb, "spec", "method"), str(sb, "spec", "pluginConfiguration", "name")) != nil
		switch {
		case blocked && method != "volumeSnapshot":
			s.repairs = append(s.repairs, sb)
		case !blocked && method == "plugin" && str(sb, "spec", "pluginConfiguration", "name") == cnpgrules.BarmanPluginName:
			s.matching = append(s.matching, sb)
		}
	}
	if op != nil {
		found := false
		for _, comp := range op.Components {
			found = found || comp.PluginName == cnpgrules.BarmanPluginName
		}
		s.pluginKnownMissing = !found && op.Coverage["services"].State == "full"
	}
	return s
}

func (a *App) pgRecGuideView(c *ui.Context) {
	g := a.cnpgRestore.guide
	if g == nil {
		return
	}
	d := a.detail
	if a.pgRecForeign(g.context) || d == nil || !isCNPGCluster(d.item) || d.namespace != g.ns || d.name != g.name {
		a.cnpgRestore.guide = nil
		return
	}
	if !g.asked {
		g.asked = true
		g.operator.loading = true
		go func() {
			v, err := a.client.pgRecOperator(context.Background())
			a.post(func() {
				g.operator.loading, g.operator.err = false, err
				if err == nil {
					g.operator.data, g.operator.ok = v, true
				}
			})
		}()
	}
	p := a.pal()
	o := d.pg()
	open := overlayDialog(c.Key("cnpg-guide"), p, "Set up backups for "+g.name, 860, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Set up backups for "+g.name, "Cluster "+g.ns+"/"+g.name+" · context "+g.context, close)
		ui.Scroll(c.Key("body")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(14).MinWidth(0).Children(func() {
				ui.Text(c, "Connect existing storage, establish a matching schedule, then verify the results. Each change has its own review; saving configuration alone does not prove protection.").
					FontSize(13).TextColor(p.Text).Wrap().MinWidth(0)
				if o.row == nil {
					text := "This Cluster is not readable in the workspace. Check its identity and access before setup."
					switch {
					case o.err != nil:
						text = o.err.Error()
					case !o.loaded:
						text = "Reading Cluster backup configuration…"
					}
					pgRecValue(c.Key("unread"), text, p.Text2)
					if setLink(c, p, "retry", "Retry", o.loading) {
						a.refreshCNPG()
					}
					return
				}
				a.pgRecGuideSteps(c, p, g, d, close)
			})
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c, "Close guide", setSecondary, false) {
				close()
			}
		})
	})
	if !open {
		a.cnpgRestore.guide = nil
	}
}

func pgRecMilestone(c *ui.Context, p *palette, title, state string, body func()) {
	ui.Column(c).Padding(12).Gap(8).Radius(8).Border(1, p.Border).Background(p.Surface).MinWidth(0).AlignItems(ui.Start).Children(func() {
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text)
			webBadge(c, state, ToneNeutral)
		})
		body()
	})
}

func (a *App) pgRecGuideSteps(c *ui.Context, p *palette, g *pgRecGuide, d *detailState, close func()) {
	o := d.pg()
	r := o.row
	var op *cnpgsvc.CNPGOperatorResponse
	if g.operator.ok {
		op = &g.operator.data
	}
	s := pgRecSetupOf(o.data, r.Cluster.Object, op)
	failing := r.WAL.Tone == ToneUnhealthy
	text := func(t string) { ui.Text(c, t).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0) }
	if failing {
		ui.Column(c.Key("repair")).Gap(6).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			overviewAlert(c, p, &Alert{Tone: ToneUnhealthy, Title: "Repair WAL archiving first",
				Text: "Uploads are failing. Repair the archive connection before relying on a schedule or taking a new base backup."})
			if setLink(c, p, "go", "Open archiving repair →", false) {
				close()
				a.openFull(tabPGBackups)
				o.backups.toRepair = true
			}
		})
	}
	pgRecMilestone(c.Key("storage"), p, "1. Archive storage", cond(failing, "Uploads failing", cond(s.attached, "Declared", "Not attached")), func() {
		if s.attached {
			text("ObjectStore " + s.plugin.ObjectStore + " · archive server " + s.plugin.ServerName + ". Uploads still need verification.")
		} else {
			text("Attach an existing ObjectStore in " + g.ns + " and reserve a distinct archive identity for this Cluster.")
			if a.settingsButton(c.Key("attach"), "Choose existing ObjectStore…", setSecondary, s.foreign || s.pluginKnownMissing) {
				a.openPGRecAttach(r.Cluster.Object, s)
			}
		}
		if s.foreign {
			setSmall(c, p, "This configuration needs a backup-method migration. Review it in Cluster YAML; the guide preserves existing in-tree, snapshot and other-plugin arrangements.")
		}
		if s.pluginKnownMissing {
			setSmall(c, p, "No Barman plugin Service was found in the readable operator scope. Install it before attaching storage.")
		}
		if !g.operator.ok {
			setHint(c, p, "Plugin installation could not yet be established. Server review checks the declaration; it cannot verify upload readiness.")
		}
		ui.Row(c.Key("links")).Gap(16).Wrap().Children(func() {
			if setLink(c, p, "operator", "Operator & plugin prerequisites →", false) {
				close()
				a.cnpgScreen(cnpgTabOperator)
			}
			if setLink(c, p, "yaml", "Cluster YAML →", false) {
				close()
				a.openFull(tabYAML)
			}
		})
	})
	state := "Needs setup"
	switch {
	case !s.schedulesRead:
		state = "Inventory incomplete"
	case len(s.matching) > 0:
		state = "Matching declaration"
	}
	pgRecMilestone(c.Key("schedule"), p, "2. Backup schedule", state, func() {
		for _, sb := range s.matching {
			name := str(sb, "metadata", "name")
			ui.Row(c.Key("m:" + name)).Gap(6).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				if setLink(c, p, "open", name+" →", false) {
					close()
					a.openRef("ScheduledBackup", cnpgGroup, g.ns, name)
				}
				suspended := dig(sb, "spec", "suspend") == true
				text("· " + str(sb, "spec", "schedule") + cond(suspended, " · suspended: open the schedule to resume it", ""))
			})
		}
		for _, sb := range s.repairs {
			name := str(sb, "metadata", "name")
			ui.Row(c.Key("r:" + name)).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				text(name + " cannot use the declared destination.")
				if a.settingsButton(c.Key("repair"), "Review method repair…", setSecondary, !s.attached) {
					a.openCNPGScheduleRepair(g.ns, name)
				}
			})
		}
		if len(s.matching) == 0 && a.settingsButton(c.Key("create"), "Create matching schedule…", setSecondary, !s.attached) {
			a.openPGRecPlan(g.ns, g.name)
		}
		if !s.attached {
			setHint(c, p, "Attach the Barman archive destination first. Existing schedules are left unchanged.")
		}
		if !s.schedulesRead {
			setHint(c, p, "Schedules may exist outside the readable inventory. Check before creating another; strict creation will not replace an existing object.")
		}
	})
	pgRecMilestone(c.Key("verify"), p, "3. Verify protection", "Observed evidence", func() {
		ui.Column(c.Key("facts")).Gap(6).MinWidth(0).AlignSelf(ui.Stretch).Children(func() {
			for _, f := range []struct {
				label string
				fact
			}{{"WAL archiving", r.WAL}, {"Last successful backup", r.LastBackup}} {
				pgRecRow(c, p, f.label, func() {
					pgRecValue(c, f.Text, cnpgInk(p, f.fact))
					if f.Source != "" {
						pgRecNoteText(c, p, f.Source)
					}
				})
			}
		})
		setSmall(c, p, "Confirm uploads resumed, then complete a new base backup for this configuration. Older successful backups do not prove a new attachment works. Restore validation is a separate task.")
		allowed := o.caps.ok && o.caps.data.Actions.Backup.Allowed
		ui.Row(c.Key("do")).Gap(14).Wrap().AlignItems(ui.Center).Children(func() {
			if a.settingsButton(c.Key("backup"), "Back up now…", setSecondary, !allowed) {
				a.openCNPGAction(cnpgTarget{Kind: "Cluster", Namespace: g.ns, Name: g.name}, "backup", nil)
			}
			if setLink(c, p, "refresh", "Refresh evidence", o.loading) {
				a.refreshCNPG()
			}
		})
		if !allowed {
			why := "Checking backup permission and Cluster state…"
			switch {
			case o.caps.ok:
				why = pgOpReason(o.caps.data.Actions.Backup)
			case o.caps.err != nil:
				why = o.caps.err.Error()
			}
			setHint(c, p, why)
		}
	})
}

// ---- Attaching an archive

type pgRecAttach struct {
	ns, name, context string
	store, server     string
	fixed             bool // the Cluster names a store already
	stores            []string
	preview           loaded[cnpgsvc.ArchivingPreview] // ok once the attachment is under review
	acked             bool
	guard             pgOpGuard
	err               error
	open              bool
}

func (a *App) openPGRecAttach(cluster map[string]any, s pgRecSetup) {
	ns, name := pgRecMeta(cluster)
	uid := str(cluster, "metadata", "uid")
	at := &pgRecAttach{ns: ns, name: name, context: a.context, stores: s.stores, server: pgRecName(name, 54, "-"+uid[:min(8, len(uid))])}
	if len(s.stores) == 1 {
		at.store = s.stores[0]
	}
	if s.plugin.ObjectStore != "" {
		at.store, at.server, at.fixed = s.plugin.ObjectStore, orDefault(s.plugin.ServerName, name), true
	}
	a.cnpgRestore.attach = at
}

func (a *App) pgRecReviewAttach(at *pgRecAttach) {
	at.err = nil
	l := &at.preview
	l.gen++
	gen := l.gen
	l.loading, l.err = true, nil
	store, server := strings.TrimSpace(at.store), strings.TrimSpace(at.server)
	go func() {
		v, err := a.client.CNPGArchivingPreview(context.Background(), at.ns, at.name, at.context, store, server)
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = v, true
			}
		})
	}()
}

func (at *pgRecAttach) reset() {
	at.preview = loaded[cnpgsvc.ArchivingPreview]{gen: at.preview.gen + 1}
	at.err, at.acked = nil, false
}

func (a *App) pgRecAttachView(c *ui.Context) {
	at := a.cnpgRestore.attach
	if at == nil {
		return
	}
	if a.pgRecForeign(at.context) {
		a.cnpgRestore.attach = nil
		return
	}
	p := a.pal()
	target := cnpgTarget{Kind: "Cluster", Namespace: at.ns, Name: at.name}
	lock := a.cnpgOps.key(target, at.context)
	f := pgRecForm{key: "cnpg-attach", target: target, context: at.context, lock: lock, open: &at.open,
		effect: "Enable the Barman plugin for WAL archiving and base backups. The ObjectStore itself is unchanged.",
		title:  "Choose existing backup storage", confirm: "Review attachment", busy: at.preview.loading, err: at.preview.err,
		errTitle: "Attachment could not be reviewed", lockedTitle: "An earlier write to this Cluster may have taken effect",
		review: at.reset, closed: func() { a.cnpgRestore.attach = nil }, submit: func() { a.pgRecReviewAttach(at) }}
	if !at.preview.ok {
		if strings.TrimSpace(at.store) == "" || strings.TrimSpace(at.server) == "" {
			f.incomplete = "Choose a store and archive server name"
		}
		f.body = func() {
			disabled := at.fixed || at.preview.loading
			ui.Column(c.Key("store")).Gap(4).MinWidth(0).Children(func() {
				setSmall(c, p, "ObjectStore · namespace "+at.ns)
				options := make([]field.AutoCompleteOption, len(at.stores))
				for i, s := range at.stores {
					options[i] = field.AutoCompleteOption{Value: s}
				}
				e := field.AutoComplete(c.Key("in"), &at.store, field.AutoCompleteProps{Options: options}).Label("ObjectStore name")
				if disabled {
					e.Disabled(true)
				}
			})
			ui.Column(c.Key("server")).Gap(4).MinWidth(0).Children(func() {
				setSmall(c, p, "Archive server name")
				e := field.Input(c.Key("in"), &at.server, field.InputProps{}).Label("Archive server name").FillWidth()
				if disabled {
					e.Disabled(true)
				}
			})
			setSmall(c, p, "This name separates this Cluster’s archive inside the storage destination. A restored Cluster must use a different archive identity from its recovery source. Store names alone do not establish isolation.")
			setHint(c, p, "Enter an existing store directly if suggestions are unavailable. Creating stores, configuring credentials and installing the plugin are separate prerequisites.")
		}
		a.pgRecDialog(c, p, f)
		return
	}
	v := at.preview.data
	scope := pgOpScope{kind: "spec", paths: []string{"spec.plugins"}}
	a.readGuard(&at.guard, target, scope)
	f.title, f.confirm = "Review archive attachment", cond(v.Unchanged, "Keep configuration", "Enable archiving")
	f.err, f.errTitle = at.err, ""
	f.backLabel, f.back = "Back to storage", at.reset
	f.guard, f.scope, f.warnings = &at.guard, scope, v.Warnings
	if !at.acked {
		f.incomplete = "Confirm this archive identity is reserved for this Cluster"
	}
	f.writes = []pgOpWrite{{"patch Cluster " + at.ns + "/" + at.name, fmt.Sprintf(
		"spec.plugins: enable %v with barmanObjectName=%s, serverName=%s; preserve other plugins and parameters", v.Plugin["name"], v.Facts.ObjectStore, v.Facts.ServerName)}}
	f.body = func() {
		row := func(label, value string, code bool) {
			pgRecRow(c, p, label, func() {
				e := pgRecValue(c, value, p.Text)
				if code {
					e.Font(fontMono)
				}
			})
		}
		row("ObjectStore", v.Facts.ObjectStore, false)
		row("Archive identity", v.Facts.ServerName, false)
		row("Destination", v.Destination, true)
		if v.Endpoint != "" {
			row("Endpoint", v.Endpoint, true)
		}
		setSmall(c, p, "Kubernetes accepted the server dry-run. This does not verify uploads or archive isolation. The selected ObjectStore is re-read on confirmation; it is not locked against a concurrent change.")
		pgRecTick(c, p, "ack", &at.acked, "I confirm this archive identity is reserved for "+at.name+".", "")
	}
	f.submit = func() {
		at.err = nil
		params := map[string]any{"objectStore": v.Facts.ObjectStore, "serverName": v.Facts.ServerName, "acknowledgeArchive": at.acked}
		a.pgRecWrite(lock, func(ctx context.Context) error {
			_, err := a.client.CNPGAction(ctx, "clusters", at.ns, at.name, "configureArchiving", v.Context, v.UID, v.Facts, params)
			return err
		}, func() {
			a.notice = "Archive configuration saved. Check WAL uploads and a successful base backup next."
			if a.cnpgRestore.attach == at {
				a.cnpgRestore.attach = nil
			}
		}, func(err error) { at.err = err })
	}
	a.pgRecDialog(c, p, f)
}

// ---- Creating a schedule

type pgRecPlan struct {
	ns, cluster, context string
	name                 string
	input                pgOpDialog // the schedule being typed, as the edit dialog keeps it
	immediate            bool
	preview              loaded[cnpgsvc.CNPGSchedulePreview]
	asked                string // the schedule preview answers for
	typed                string
	typedAt              time.Time
	draft                string // the manifest, once reviewed
	editor               *createDialog
	replace              bool
}

func (a *App) openPGRecPlan(ns, cluster string) {
	pl := &pgRecPlan{ns: ns, cluster: cluster, context: a.context, name: pgRecName(cluster, 56, "-backup")}
	pl.input.draft = "0 0 2 * * *"
	a.cnpgRestore.plan = pl
}

func (pl *pgRecPlan) manifest() string {
	return pgRecYAML(map[string]any{
		"apiVersion": cnpgGroup + "/v1", "kind": "ScheduledBackup",
		"metadata": map[string]any{"name": strings.TrimSpace(pl.name), "namespace": pl.ns},
		"spec": map[string]any{"cluster": map[string]any{"name": pl.cluster}, "method": "plugin",
			"pluginConfiguration": map[string]any{"name": cnpgrules.BarmanPluginName},
			"schedule":            strings.TrimSpace(pl.input.draft), "immediate": pl.immediate},
	})
}

// checkPGRecPlan asks how the operator would read the schedule, once typing
// has paused.
func (a *App) checkPGRecPlan(c *ui.Context, pl *pgRecPlan, again bool) {
	next := strings.TrimSpace(pl.input.draft)
	if next == "" || next == pl.asked && !again {
		return
	}
	if next != pl.typed {
		pl.typed, pl.typedAt = next, time.Now()
	}
	if wait := chartDebounce - time.Since(pl.typedAt); wait > 0 && !again {
		c.After(wait)
		return
	}
	pl.asked = next
	l := &pl.preview
	l.gen++
	gen := l.gen
	l.loading, l.err, l.ok = true, nil, false
	go func() {
		v, err := a.client.CNPGSchedulePreview(context.Background(), pl.ns, pl.cluster, next)
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = v, true
			}
		})
	}()
}

// pgRecCreate hands a manifest to the create dialog, held to creating.
func (a *App) pgRecCreate(kind, title, backLabel, text string, back func(string), created func([]ApplyResult, string)) *createDialog {
	item, ok := a.catalog.ForRef(kind, cnpgGroup)
	if !ok {
		item = KindItem{Kind: kind, Group: cnpgGroup, Version: "v1", Resource: strings.ToLower(kind) + "s", CRD: true}
	}
	a.startCreateWith(item, text)
	ed := a.creating
	ed.title, ed.locked, ed.backLabel, ed.back, ed.created = title, true, backLabel, back, created
	ed.opts.create = true
	return ed
}

func (a *App) editPGRecPlan(pl *pgRecPlan) {
	pl.editor = a.pgRecCreate("ScheduledBackup", "Create backup schedule", "Back to schedule setup", pl.draft, func(text string) {
		pl.draft, pl.editor = text, nil
	}, func(res []ApplyResult, _ string) {
		a.notice = res[0].Kind + " " + res[0].Name + " created. Check its settings and the next backup; creation alone does not prove protection."
		a.refreshCNPG()
	})
}

func (a *App) pgRecPlanView(c *ui.Context) {
	pl := a.cnpgRestore.plan
	if pl == nil {
		return
	}
	if a.pgRecForeign(pl.context) || pl.editor != nil && a.creating != pl.editor {
		a.cnpgRestore.plan = nil
		return
	}
	if pl.editor != nil {
		return
	}
	p := a.pal()
	if pl.replace {
		a.pgRecAsk(c.Key("cnpg-plan-replace"), p, "Replace the current schedule YAML?", "This uses the setup choices below and discards the YAML you edited.", "Cancel", "Replace YAML",
			func() { pl.replace = false }, func() {
				pl.replace, pl.draft = false, pl.manifest()
				a.editPGRecPlan(pl)
			})
		return
	}
	a.checkPGRecPlan(c, pl, false)
	schedule := strings.TrimSpace(pl.input.draft)
	l := &pl.preview
	current := l.ok && pl.asked == schedule && l.data.Schedule == schedule
	f := pgRecForm{key: "cnpg-plan", width: 720, target: cnpgTarget{Kind: "Cluster", Namespace: pl.ns, Name: pl.cluster}, context: pl.context,
		title: "Create matching backup schedule", confirm: "Review manifest",
		effect: "Create a separate ScheduledBackup using this Cluster’s Barman plugin, then review its exact manifest.",
		notes:  []string{"Each scheduled run creates a Backup. This does not change the Cluster or validate credentials."},
		closed: func() { a.cnpgRestore.plan = nil },
	}
	switch {
	case l.err != nil:
		f.disabled = "Timing could not be checked: " + l.err.Error()
	case strings.TrimSpace(pl.name) == "":
		f.incomplete = "Enter a schedule name"
	case pgRecLabelIssue(strings.TrimSpace(pl.name)) != "":
		f.incomplete = "Use a valid schedule name"
	case pl.input.badTime || schedule == "":
		f.incomplete = "Choose a schedule the operator can run"
	case !current:
		f.incomplete = "Checking the schedule…"
	case !l.data.Valid:
		f.incomplete = "Choose a schedule the operator can run"
	}
	f.submit = func() {
		next := pl.manifest()
		if pl.draft != "" && pl.draft != next {
			pl.replace = true
			return
		}
		pl.draft = next
		a.editPGRecPlan(pl)
	}
	f.body = func() {
		if pl.draft != "" {
			ui.Column(c.Key("retained")).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
				setSmall(c, p, "The current YAML is retained. Returning to review keeps it; rebuilding from these fields requires confirmation.")
				if a.settingsButton(c.Key("continue"), "Continue editing current YAML", setSecondary, false) {
					a.editPGRecPlan(pl)
				}
			})
		}
		ui.Column(c.Key("name")).Gap(4).MinWidth(0).Children(func() {
			setSmall(c, p, "Schedule name · namespace "+pl.ns)
			field.Input(c.Key("in"), &pl.name, field.InputProps{}).Label("Schedule name").FillWidth()
		})
		ui.Column(c.Key("when")).Gap(8).MinWidth(0).Children(func() { a.pgOpScheduleInput(c, p, &pl.input) })
		pgRecTick(c, p, "immediate", &pl.immediate, "Also request a backup when the schedule is created.", "Off by default. Otherwise the first backup waits for its scheduled run.")
		if current && !pl.input.badTime {
			ui.Column(c.Key("preview")).Gap(6).MinWidth(0).Children(func() { pgOpPreviewFacts(c, p, l.data) })
		}
		if l.err != nil && setLink(c, p, "retry", "Retry timing check", l.loading) {
			a.checkPGRecPlan(c, pl, true)
		}
	}
	a.pgRecDialog(c, p, f)
}

// pgRecAsk confirms discarding what was edited.
func (a *App) pgRecAsk(c *ui.Context, p *palette, title, text, keep, replace string, kept, replaced func()) {
	open := overlayDialog(c, p, title, 460, func(_ ui.Element, close func()) {
		dialogHead(c, p, title, "", close)
		ui.Column(c.Key("body")).Padding(16, 20).MinWidth(0).Children(func() {
			ui.Text(c, text).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0)
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("keep"), keep, setSecondary, false) {
				close()
			}
			if a.settingsButton(c.Key("replace"), replace, setBrand, false) {
				replaced()
			}
		})
	})
	if !open {
		kept()
	}
}

// ---- Repairing a schedule's method

type pgRecRepair struct {
	ns, name, context string
	preview           loaded[cnpgsvc.ScheduleMethodPreview]
	guard             pgOpGuard
	err               error
	open              bool
}

// openCNPGScheduleRepair reviews moving a ScheduledBackup to its Cluster's
// Barman plugin.
func (a *App) openCNPGScheduleRepair(ns, name string) {
	r := &pgRecRepair{ns: ns, name: name, context: a.context}
	a.cnpgRestore.repair = r
	a.readPGRecRepair(r)
}

func (a *App) readPGRecRepair(r *pgRecRepair) {
	l := &r.preview
	l.gen++
	gen := l.gen
	l.loading, l.err, l.ok = true, nil, false
	go func() {
		v, err := a.client.CNPGMethodPreview(context.Background(), r.ns, r.name)
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = v, true
			}
		})
	}()
}

func (a *App) pgRecRepairView(c *ui.Context) {
	r := a.cnpgRestore.repair
	if r == nil {
		return
	}
	if a.pgRecForeign(r.context) {
		a.cnpgRestore.repair = nil
		return
	}
	p := a.pal()
	target := cnpgTarget{Kind: "ScheduledBackup", Namespace: r.ns, Name: r.name}
	lock := a.cnpgOps.key(target, r.context)
	scope := pgOpScope{kind: "spec", paths: []string{"spec.method", "spec.pluginConfiguration.name"}}
	a.readGuard(&r.guard, target, scope)
	v, l := r.preview.data, &r.preview
	f := pgRecForm{key: "cnpg-repair", title: "Repair backup schedule method", confirm: "Repair method", target: target, context: r.context, lock: lock, open: &r.open,
		effect:      "Use the Cluster’s existing Barman plugin for this schedule. Cluster target, timing, immediate/online choices and other settings are preserved.",
		lockedTitle: "An earlier write to this ScheduledBackup may have taken effect", err: r.err, scope: scope,
		review: func() { r.err = nil; a.readPGRecRepair(r) },
		closed: func() { a.cnpgRestore.repair = nil },
	}
	switch {
	case l.err != nil:
		f.disabled = l.err.Error()
	case !l.ok:
		f.incomplete = "Checking the method and server dry-run…"
	case v.Context != r.context:
		f.disabled = "The context changed. Close and review this repair again."
	case v.Unchanged:
		f.disabled = "The schedule already matches the Barman plugin."
	}
	if l.ok {
		f.guard = &r.guard
		f.writes = []pgOpWrite{{"patch ScheduledBackup " + r.ns + "/" + r.name, "spec.method = plugin; spec.pluginConfiguration.name = " + cnpgrules.BarmanPluginName}}
	}
	f.body = func() {
		if l.err != nil {
			if setLink(c, p, "retry", "Retry review", l.loading) {
				a.readPGRecRepair(r)
			}
			return
		}
		if l.ok {
			for _, x := range [][2]string{{"Cluster", v.Cluster}, {"Current method", v.PreviousMethod}, {"After repair", "plugin · " + cnpgrules.BarmanPluginName}} {
				pgRecRow(c, p, x[0], func() { pgRecValue(c, x[1], p.Text) })
			}
		}
	}
	f.submit = func() {
		r.err = nil
		a.pgRecWrite(lock, func(ctx context.Context) error {
			_, err := a.client.CNPGAction(ctx, "scheduledbackups", r.ns, r.name, "repairMethod", v.Context, v.UID, v.Facts, nil)
			return err
		}, func() {
			a.notice = r.name + " now uses the Cluster’s Barman plugin. Verify its next backup."
			if a.cnpgRestore.repair == r {
				a.cnpgRestore.repair = nil
			}
		}, func(err error) {
			r.err = err
			a.readPGRecRepair(r)
		})
	}
	a.pgRecDialog(c, p, f)
}
