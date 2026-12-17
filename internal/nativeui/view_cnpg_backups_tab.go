package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

// A Cluster's Backups tab: recovery evidence, runs, schedules and destination,
// the repair of failing WAL archiving, and the validation of a restore.

type cnpgBackupsState struct {
	runs       pgRecRunsState
	capability loaded[integration.ActionCapability]
	recovery   loaded[cnpgsvc.CNPGRecoveryResponse]
	checks     loaded[cnpgsvc.CNPGRestoreChecksResponse]
	// checked keeps the reads inside the restored databases to one per visit
	// and one per request: they run SQL over pods/exec.
	checked  bool
	toRepair bool
}

func (a *App) pollPGRecovery(d *detailState) {
	o := d.pg()
	b := &o.backups
	interval := 5 * time.Second
	if b.recovery.ok && b.recovery.data.Cluster.Phase == cnpgPhaseHealthy {
		interval = 30 * time.Second
	}
	pollRead(a, o.due, "recovery", &b.recovery, interval, func(ctx context.Context) (cnpgsvc.CNPGRecoveryResponse, error) {
		return a.client.CNPGRecovery(ctx, d.namespace, d.name)
	}, nil)
}

func pgRecIsRestored(d *detailState) bool {
	rec, _ := dig(d.read.Resource, "spec", "bootstrap", "recovery").(map[string]any)
	return rec != nil
}

func (a *App) cnpgBackupsTab(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	b := &o.backups
	pollRead(a, o.due, "restore-capability", &b.capability, time.Minute, func(ctx context.Context) (integration.ActionCapability, error) {
		return a.client.CNPGRestoreCapability(ctx, d.namespace)
	}, nil)
	restored := pgRecIsRestored(d)
	if restored {
		a.pollPGRecovery(d)
	}
	cnpgScroll(c.Key("pg-backups"), func() {
		ui.Column(c.Key("verdict")).MinWidth(0).Children(func() { a.cnpgVerdict(c, p, d, cnpgProtecting) })
		if !o.loaded {
			if o.err != nil {
				setWarn(c, p, "Could not read the CloudNativePG workspace: "+o.err.Error())
			} else {
				setHint(c, p, "Reading backups, schedules and destinations…")
			}
			return
		}
		var cluster map[string]any
		if o.row != nil {
			cluster = o.row.Cluster.Object
		}
		assessed := pgRecAssess(o.data, o.loaded, d.namespace, cluster)
		blocked := assessed.disabled
		switch l := b.capability; {
		case l.ok && !l.data.Allowed:
			blocked = orDefault(l.data.Reason, "Not allowed")
		case !l.ok && l.err == nil:
			blocked = "Checking whether you can create a Cluster here…"
		}
		ui.Row(c.Key("actions")).Gap(8).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if a.settingsButton(c.Key("setup"), "Set up backups…", setBrand, false) {
				a.openPGRecGuide(d.namespace, d.name)
			}
			if a.settingsButton(c.Key("restore"), "Restore to a new cluster", setSecondary, blocked != "") {
				a.openCNPGRestore("Cluster", d.namespace, d.name)
			}
			smallLines(c, orDefault(blocked, "Restores into a new Cluster beside this one; this cluster is not changed."), p.Text3)
		})
		if o.row != nil {
			a.pgRecArchiving(c, p, d)
		}
		if restored {
			a.pgRecValidationPanel(c, p, d)
		}
		a.pgRecTables(c, p, &o.cnpgSource, &veleroRef{Kind: "Cluster", Group: cnpgGroup, Namespace: d.namespace, Name: d.name}, &b.runs)
	})
}

// ---- WAL archiving, as a repair

// pgRecResumedWindow is how long a resumed archive keeps its panel, so the fix
// can be confirmed there.
const pgRecResumedWindow = 24 * time.Hour

// pgRecArchiveState is whether WAL archiving fails now, or resumed lately.
type pgRecArchiveState struct {
	failing, resumed bool
	boundary         time.Time
	arch             *cnpgsvc.CNPGArchivingStatus
	primary          *cnpgsvc.CNPGInstanceRuntime
}

func pgRecArchiveStateOf(r *cnpgFleetRow, rt *cnpgsvc.CNPGClusterRuntimeResponse, now time.Time) pgRecArchiveState {
	s := pgRecArchiveState{primary: pgRecPrimary(rt)}
	var failed, archived time.Time
	if i := s.primary; i != nil && (i.Status.State == "ok" || i.Status.State == "partial") && i.Status.CNPGInstanceStatusFacts != nil && i.Status.Archiving != nil {
		s.arch = i.Status.Archiving
		failed, archived = parseTime(s.arch.LastFailedAt), parseTime(s.arch.LastArchivedAt)
	}
	s.failing = r.WAL.Tone == ToneUnhealthy || !failed.IsZero() && (archived.IsZero() || failed.After(archived))
	// Only the instance manager records that archiving failed: the condition
	// also turns True when archiving is first set up.
	if !s.failing && r.WAL.Tone == ToneHealthy && !failed.IsZero() && archived.After(failed) {
		s.boundary = pgRecResumed(r.Cluster.Object, failed)
		s.resumed = now.Sub(s.boundary) < pgRecResumedWindow
	}
	return s
}

func pgRecBaseText(b pgRecBase) string {
	label := fmt.Sprintf("Backup %s (%s)", str(b.backup, "metadata", "name"), orDefault(pgBackupMethod(b.backup), "barmanObjectStore"))
	begin := str(b.backup, "status", "beginWal")
	switch b.state {
	case pgRecBaseUnread:
		return "Radar cannot read this namespace’s Backups, so it cannot tell."
	case pgRecBaseNone:
		return "No completed Backup of this cluster has started since archiving resumed."
	case pgRecBaseVerified:
		return fmt.Sprintf("Done: %s begins at WAL %s, after %s, and completed %s.", label, begin, b.failedWAL, ago(parseTime(pgRecEnd(b.backup))))
	case pgRecBaseBefore:
		return fmt.Sprintf("%s started after archiving resumed but begins at WAL %s, not after %s — likely from a standby that had not replayed past it. Take another.", label, orDefault(begin, "(not reported)"), b.failedWAL)
	}
	if b.noFailedWAL {
		return label + " started after archiving resumed and completed; Radar cannot compare where it begins with the last failed WAL, which only the primary’s instance manager reports and is not reporting now."
	}
	return label + " started after archiving resumed and completed, but its status does not say which WAL it begins at, so Radar cannot compare it with the last failed one."
}

func pgRecArchiverText(arch *cnpgsvc.CNPGArchivingStatus) string {
	named := func(wal string) string { return cond(wal != "", " ("+wal+")", "") }
	out := "Nothing archived since the instance manager started"
	if t := parseTime(arch.LastArchivedAt); !t.IsZero() {
		out = "Last archived " + ago(t) + named(arch.LastArchivedWal)
	}
	if t := parseTime(arch.LastFailedAt); !t.IsZero() {
		out += " · last failure " + ago(t) + named(arch.LastFailedWal)
	}
	if arch.ReadyWalFiles != nil {
		out += fmt.Sprintf(" · %d files waiting", *arch.ReadyWalFiles)
	}
	return out + " · from the primary’s instance manager"
}

// pgRecWords is a sentence with links in it: the pieces wrap as words do.
func pgRecWords(c *ui.Context, body func()) {
	ui.Row(c).Wrap().Gap(4).AlignItems(ui.Center).MinWidth(0).Children(body)
}

func (a *App) pgRecArchiving(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	r := o.row
	s := pgRecArchiveStateOf(r, o.rt(), time.Now())
	if !s.failing && !s.resumed {
		return
	}
	obj := r.Cluster.Object
	say := func(text string) { ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable() }
	card := ui.Column(c.Key("repair")).Padding(12, 16).Gap(8).Radius(12).Border(1, p.Border).Background(p.Surface).MinWidth(0)
	if o.backups.toRepair {
		o.backups.toRepair = false
		card.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
	}
	card.Children(func() {
		ui.Text(c, cond(s.failing, "WAL archiving is failing", "WAL archiving resumed")).FontSize(13).FontWeight(600).TextColor(cond(s.failing, p.Error, p.Success))
		if s.failing {
			why := "The operator reports ContinuousArchiving False without a message."
			switch {
			case r.WAL.Tone != ToneUnhealthy:
				why = "The primary’s instance manager reports a failed archive after its last archived WAL" +
					cond(r.WAL.Tone == ToneHealthy, "; the operator’s ContinuousArchiving condition still reads True", "") + "."
			case r.WAL.Detail != "":
				why = "The operator reports: " + r.WAL.Detail
			}
			pgRecValue(c.Key("why"), why, p.Text)
		}
		if s.arch != nil {
			say(pgRecArchiverText(s.arch))
		}
		barman, _ := cnpgrules.ParseBackupDeclaration(r.Cluster).BarmanPlugin()
		plugin := barman.WALArchiver
		container := cond(plugin, cnpgBarmanContainer, "postgres")
		if s.failing {
			a.pgRecDestinationFacts(c, p, d, obj, cond(plugin, barman.ObjectStore, ""))
			pod := str(obj, "status", "currentPrimary")
			if s.primary != nil {
				pod = s.primary.Pod
			}
			if pod != "" {
				say("The primary archives from its " + container + " container; the failing command’s output is in its logs.")
				if pgHALink(c.Key("logs"), p, container+" logs of "+pod+" →") {
					a.openCNPGLogs(d, pod, container, time.Time{}, time.Time{})
				}
			}
			a.pgRecPluginPhase(c, p, obj)
		}
		archived := ""
		if s.arch != nil && s.arch.LastArchivedAt != "" {
			archived = ", " + ago(parseTime(s.arch.LastArchivedAt))
		}
		base := pgRecBase{}
		if s.resumed {
			failedWAL := ""
			if s.arch != nil {
				failedWAL = s.arch.LastFailedWal
			}
			base = pgRecBaseAfter(d.namespace, d.name, o.data.Objects["backups"], readable(o.data.coverage("backups"), d.namespace), s.boundary, cond(plugin, barman.Name, ""), failedWAL)
		}
		pgRecCheck(c.Key("resumes"), p, !s.failing, "Archiving resumes: the operator reports ContinuousArchiving True and a WAL file archives after the last failure. "+
			cond(s.failing, "Not yet.", "Done"+archived+"."))
		newest := strings.ToLower(r.LastBackup.Text)
		if !r.LastBackup.At.IsZero() {
			newest = ago(r.LastBackup.At)
		}
		pgRecCheck(c.Key("base"), p, s.resumed && base.state == pgRecBaseVerified,
			"A base backup that begins after the last WAL that failed to archive completes (Back up now, above), so a restore from it needs none of that WAL. "+
				cond(s.failing, "Not yet. Newest successful backup: "+newest+".", pgRecBaseText(base)))
	})
}

func pgRecCheck(c *ui.Context, p *palette, done bool, text string) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Box(c).PaddingTop(5).Shrink(0).Children(func() {
			cnpgDot(c, p, fact{Tone: cond(done, ToneHealthy, ToneNeutral), Unknown: !done})
		})
		ui.Text(c, text).FontSize(12).TextColor(cond(done, p.Text, p.Text2)).Wrap().Grow(1).Basis(0).MinWidth(0).Selectable()
	})
}

const cnpgBarmanContainer = "plugin-barman-cloud"

// pgRecDestinationFacts says where the WAL should go and which Secrets hold
// the credentials. The Secrets are named, never read.
func (a *App) pgRecDestinationFacts(c *ui.Context, p *palette, d *detailState, obj map[string]any, storeName string) {
	var dest pgRecDestination
	store := pgRecFind(d.pg().data.Objects["objectStores"], d.namespace, storeName)
	inTree, _ := dig(obj, "spec", "backup", "barmanObjectStore").(map[string]any)
	switch {
	case store != nil:
		config, _ := dig(store, "spec", "configuration").(map[string]any)
		dest = pgRecDestinationOf(config, "ObjectStore "+storeName)
	case inTree != nil:
		dest = pgRecDestinationOf(inTree, "the Cluster’s spec.backup.barmanObjectStore")
	default:
		return
	}
	say := func(text string) { ui.Text(c, text).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0) }
	pgRecWords(c.Key("destination"), func() {
		say("Destination")
		monoLines(c, orDefault(dest.path, "path not declared"), p.Text).FontSize(12)
		if dest.endpoint != "" {
			say("via")
			monoLines(c, dest.endpoint, p.Text2).FontSize(12)
		}
		say("declared in")
		if store == nil {
			say(dest.declaredIn + ".")
		} else if pgHALink(c.Key("store"), p, dest.declaredIn) {
			a.openRef("ObjectStore", cnpgStoreGroup, d.namespace, storeName)
		}
	})
	pgRecWords(c.Key("credentials"), func() {
		say("Credentials:")
		if dest.identity != "" {
			say(dest.identity)
		} else if len(dest.secrets) == 0 {
			say("none referenced")
		}
		for i, s := range dest.secrets {
			say(cond(i > 0 || dest.identity != "", "· ", "") + s.what + " in Secret")
			if pgHALink(c.Key(fmt.Sprint("secret", i)), p, s.secret+cond(s.key != "", "/"+s.key, "")) {
				a.openRef("Secret", "", d.namespace, s.secret)
			}
		}
		say("Radar names them and does not read them.")
	})
}

// pgRecPluginPhase says when the operator is stuck on a plugin, which is a
// failure of its own.
func (a *App) pgRecPluginPhase(c *ui.Context, p *palette, obj map[string]any) {
	what := ""
	switch str(obj, "status", "phase") {
	case "Cluster cannot proceed to reconciliation due to an unknown plugin being required":
		what = "does not know a plugin this cluster requires"
	case "Cluster cannot proceed to reconciliation due to an error while interacting with plugins":
		what = "hit an error talking to one of this cluster’s plugins"
	default:
		return
	}
	var names []string
	for _, pl := range list(obj, "spec", "plugins") {
		if n := str(pl, "name"); n != "" {
			names = append(names, n)
		}
	}
	ui.Text(c, "Separately, the Cluster’s phase says the operator "+what+" (spec.plugins: "+orDefault(strings.Join(names, ", "), "none listed")+"), so it cannot reconcile this cluster until that clears.").
		FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
	if pgHALink(c.Key("operator"), p, "Operator and plugins →") {
		a.cnpgScreen(cnpgTabOperator)
	}
}
