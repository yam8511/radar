package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// Restoring into a new Cluster: the recovery point with the evidence for it,
// the new Cluster's own fields, then the manifest in the create dialog (server
// dry-run, strict create). The source Cluster is never changed.

type pgRecRestore struct {
	kind, ns, entry, context string

	src     cnpgSource
	runtime loaded[cnpgsvc.CNPGClusterRuntimeResponse]
	// readOf is the source Cluster the runtime was read for.
	readOf     string
	capability loaded[integration.ActionCapability]
	classes    loaded[ResourceList]

	source    string // the chosen source, "" for the first
	confirmed string // the archive the user confirmed still holds the backup
	target    pgRecTargetKind
	picked    bool // target was chosen
	at        string
	zone      string // "utc" or "local"
	second    bool   // the new Cluster's fields are shown

	name   *string
	fields *pgRecFields

	// draft is the manifest as edited, basis what the setup built it from.
	draft, basis string
	custom       bool // the edits left the setup's recovery behind
	replacement  string
	editor       *createDialog
}

// openCNPGRestore starts a restore from a Cluster's recovery evidence, from
// one Backup, or from an ObjectStore.
func (a *App) openCNPGRestore(kind, namespace, name string) {
	r := &pgRecRestore{kind: kind, ns: namespace, entry: name, context: a.context, zone: "utc"}
	r.src.due = map[string]time.Time{}
	a.cnpgRestore.restore = r
}

func (a *App) pollPGRestore(c *ui.Context, r *pgRecRestore) {
	c.After(homeStep)
	due := r.src.due
	if now := time.Now(); !r.src.loading && now.After(due["workspace"]) {
		due["workspace"] = now.Add(30 * time.Second)
		a.readCNPGWorkspace(&r.src, []string{r.ns}, func() {})
	}
	pollRead(a, due, "capability", &r.capability, time.Minute, func(ctx context.Context) (integration.ActionCapability, error) {
		return a.client.CNPGRestoreCapability(ctx, r.ns)
	}, nil)
	pollRead(a, due, "classes", &r.classes, 10*time.Minute, func(ctx context.Context) (ResourceList, error) {
		return a.client.ListResources(ctx, "storageclasses", "storage.k8s.io", nil)
	}, nil)
}

func (a *App) pollPGRestoreRuntime(r *pgRecRestore, cluster string) {
	if cluster != r.readOf {
		r.readOf = cluster
		r.runtime = loaded[cnpgsvc.CNPGClusterRuntimeResponse]{gen: r.runtime.gen + 1}
		delete(r.src.due, "runtime")
	}
	if cluster == "" || r.runtime.ok && r.runtime.data.Permission.Proxy == "denied" {
		return
	}
	pollRead(a, r.src.due, "runtime", &r.runtime, 10*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterRuntimeResponse, error) {
		return a.client.CNPGClusterRuntime(ctx, r.ns, cluster)
	}, nil)
}

func (s pgRecSource) id() string {
	return fmt.Sprint(int(s.kind), "\x00", s.store, "\x00", s.server, "\x00", s.backup, "\x00", s.backupID)
}

// pgRecRestoreFacts is what one state of the dialog works out to.
type pgRecRestoreFacts struct {
	clusters []map[string]any
	backups  []map[string]any
	stores   []map[string]any
	sources  []pgRecSource
	assessed pgRecAssessment // of a Cluster entry

	source  pgRecSource
	ok      bool           // there is a source
	cluster map[string]any // the source Cluster, nil when not known
	origin  string         // its name
	archive string         // identifies the archive a pinned backup is read from, "" for none

	name     string
	target   pgRecTarget
	targets  []pgRecTargetKind
	valid    bool // the target is complete
	manifest map[string]any
	values   pgRecFields
	image    string // what the manifest restores with, "" when the user must say
	catalog  map[string]any
}

func (r *pgRecRestore) facts() pgRecRestoreFacts {
	w := r.src.data
	f := pgRecRestoreFacts{stores: w.Objects["objectStores"]}
	for _, cl := range w.Objects["clusters"] {
		if pgRecIs(cl, cnpgGroup) {
			f.clusters = append(f.clusters, cl)
		}
	}
	for _, b := range w.Objects["backups"] {
		if pgRecIs(b, cnpgGroup) {
			f.backups = append(f.backups, b)
		}
	}
	owner := func(backup string) map[string]any {
		return pgRecFind(f.clusters, r.ns, str(pgRecFind(f.backups, r.ns, backup), "spec", "cluster", "name"))
	}
	if r.src.loaded {
		switch r.kind {
		case "Backup":
			if b := pgRecFind(f.backups, r.ns, r.entry); b != nil {
				if s, ok := pgRecSourceOfBackup(b, owner(r.entry)); ok {
					f.sources = []pgRecSource{s}
				}
			}
		case "ObjectStore":
			if st := pgRecFind(f.stores, r.ns, r.entry); st != nil {
				f.sources = pgRecSourcesOfStore(st)
			}
		default:
			f.assessed = pgRecAssess(w, true, r.ns, pgRecFind(f.clusters, r.ns, r.entry))
			f.sources = f.assessed.sources
		}
	}
	if f.ok = len(f.sources) > 0; f.ok {
		f.source = f.sources[0]
		if i := slices.IndexFunc(f.sources, func(s pgRecSource) bool { return s.id() == r.source }); i >= 0 {
			f.source = f.sources[i]
		}
		switch {
		case r.kind == "Cluster":
			f.cluster = pgRecFind(f.clusters, r.ns, r.entry)
		case f.source.backup != "":
			f.cluster = owner(f.source.backup)
		default:
			for _, cl := range f.clusters {
				if f.cluster == nil && str(cl, "metadata", "namespace") == r.ns && pgRecArchiveMatches(cl, f.source.archive()) {
					f.cluster = cl
				}
			}
		}
		f.origin = str(f.cluster, "metadata", "name")
		if f.source.pins() && f.source.backup != "" {
			f.archive = fmt.Sprint(str(f.cluster, "metadata", "uid"), "/", f.source.store, "/", f.source.server, "/", f.source.backupID, "/", f.source.major)
		}
		f.targets = f.source.targets()
		f.target.kind = f.targets[0]
		if r.picked && slices.Contains(f.targets, r.target) {
			f.target.kind = r.target
		}
	}
	base := r.entry
	if f.ok && f.source.kind == pgRecFromStore {
		base = f.source.server
	}
	f.name = orDefault(f.origin, base) + "-restore"
	if r.name != nil {
		f.name = *r.name
	}
	f.valid = true
	if f.target.kind == pgRecTime {
		f.target.at, f.valid = pgRecParseTarget(r.at, r.zone == "local")
	}
	if !f.ok {
		return f
	}
	target := f.target
	if !f.valid {
		target = pgRecTarget{kind: pgRecLatest}
	}
	f.manifest = pgRecManifest(f.cluster, f.source, r.ns, f.name, target)
	f.values = pgRecFieldsOf(f.manifest)
	if r.fields != nil {
		f.values = *r.fields
	}
	f.values.name, f.values.namespace = f.name, r.ns
	f.image = str(f.manifest, "spec", "imageName")
	if f.catalog, _ = dig(f.manifest, "spec", "imageCatalogRef").(map[string]any); f.catalog != nil {
		f.image = fmt.Sprintf("%s %s, PostgreSQL %v", pgRecCatalogKind(f.catalog), str(f.catalog, "name"), f.catalog["major"])
	}
	return f
}

func pgRecCatalogKind(ref map[string]any) string {
	return orDefault(str(ref, "kind"), "ImageCatalog")
}

// prepared is the manifest the setup stands for, with its header.
func (f *pgRecRestoreFacts) prepared(v pgRecFields) string {
	server := ""
	if f.source.kind != pgRecFromBackup {
		server = f.source.server
	}
	return pgRecHeader(f.source.describe(), server, f.origin) + pgRecYAML(pgRecWithFields(f.manifest, v))
}

func (f *pgRecRestoreFacts) targetText() string {
	switch f.target.kind {
	case pgRecTime:
		if f.valid {
			return "Recover to " + pgRecUTC(f.target.at)
		}
	case pgRecBackupEnd:
		return "Recover to the end of this " + cond(f.source.snapshot, "snapshot", "backup")
	}
	return "Recover to the latest archived WAL"
}

// warnings are what to know before going on; none of them blocks.
func (f *pgRecRestoreFacts) warnings(r *pgRecRestore, e pgRecEvidence, unchecked string) []string {
	var out []string
	if !f.ok {
		return nil
	}
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	if r.custom {
		add("Advanced YAML changed the recovery source, image or resource shape. The setup shows the original source evidence; review the current YAML for the intended configuration.")
	}
	add(f.assessed.unread)
	physical := f.source.kind == pgRecFromBackup || f.source.pins()
	if f.catalog != nil && physical {
		add(fmt.Sprintf("Verify that %s %s contains a PostgreSQL %v image. Catalog availability has not been checked.", pgRecCatalogKind(f.catalog), str(f.catalog, "name"), f.catalog["major"]))
	}
	switch {
	case f.source.major > 0:
		add(fmt.Sprintf("This backup was taken on PostgreSQL %d. Physical recovery requires that major version.", f.source.major))
	case physical:
		add("This Backup does not record its PostgreSQL major. Choose a matching image; the current source image may have changed since the backup.")
	}
	if r.second {
		add("The new cluster has no WAL archiving or backups until you configure them.")
		if f.source.kind != pgRecFromBackup && f.source.server != "" {
			add(`If you add archiving later, do not reuse server name "` + f.source.server + `": the new cluster would write into the archive it restores from.`)
		}
	}
	if f.target.kind == pgRecTime && f.valid {
		out = append(out, pgRecTargetWarnings(f.target.at, e, time.Now())...)
	}
	add(unchecked)
	return out
}

// blocked is why there is nothing to restore from here.
func (f *pgRecRestoreFacts) blocked(r *pgRecRestore) string {
	if !r.src.loaded || f.ok {
		return ""
	}
	switch r.kind {
	case "Backup":
		return "This Backup cannot be restored: it has not completed, or its object store and backup ID are not recorded."
	case "ObjectStore":
		return "This ObjectStore reports no server with backups yet."
	}
	return firstNonEmpty(f.assessed.unread, f.assessed.disabled)
}

// incomplete is what the step still needs.
func (f *pgRecRestoreFacts) incomplete(r *pgRecRestore, retained bool) string {
	switch {
	case !r.src.loaded:
		return "Loading backups and object stores…"
	case r.second && !retained && f.values.issue(f.image == "") != "":
		return f.values.issue(f.image == "")
	case r.second && pgRecFind(f.clusters, r.ns, f.name) != nil:
		return "A Cluster named " + f.name + " already exists in " + r.ns + "."
	case f.archive != "" && r.confirmed != f.archive:
		return "Confirm that the selected archive still contains this named backup."
	case !f.valid:
		return "Enter the point in time to recover to."
	}
	return ""
}

// proceed moves on from the second step: to the manifest as edited, with the
// changed fields set in it, or to a new one once the edits may go.
func (a *App) pgRecProceed(r *pgRecRestore, f *pgRecRestoreFacts) {
	next := f.prepared(f.values)
	if r.draft != "" && next != r.basis {
		before, after := pgRecDraft(r.basis), pgRecDraft(next)
		if before != nil && after != nil && pgRecOnlyFieldsChanged(before, after, f.values) {
			if updated, ok := pgRecUpdateYAML(r.draft, f.values); ok {
				r.draft, r.basis = updated, next
				a.editPGRestore(r)
				return
			}
		}
		if r.draft != r.basis {
			r.replacement = next
			return
		}
	}
	if next != r.basis {
		r.draft, r.custom = next, false
	}
	r.basis = next
	a.editPGRestore(r)
}

func (a *App) editPGRestore(r *pgRecRestore) {
	f := r.facts()
	r.editor = a.pgRecCreate("Cluster", "Restore into a new cluster "+f.name, "Back to restore setup", r.draft, func(text string) {
		r.editor = nil
		r.takeEdits(text)
	}, func(res []ApplyResult, yaml string) { a.pgRecRestored(r, res, yaml) })
}

// takeEdits reads the new Cluster's fields back from the edited manifest, so
// the setup shows what it says.
func (r *pgRecRestore) takeEdits(text string) {
	r.draft = text
	parsed := pgRecDraft(text)
	if parsed == nil || str(parsed, "metadata", "namespace") != r.ns {
		r.custom = true
		return
	}
	values := pgRecFieldsOf(parsed)
	r.name, r.fields = &values.name, &values
	f := r.facts()
	if !f.ok {
		r.custom = true
		return
	}
	r.basis = f.prepared(values)
	r.custom = !pgRecSameRecovery(parsed, f.manifest)
}

// pgRecRestored opens the new Cluster's page, which follows the restore.
func (a *App) pgRecRestored(r *pgRecRestore, res []ApplyResult, yaml string) {
	i := slices.IndexFunc(res, func(x ApplyResult) bool { return x.Kind == "Cluster" && apiGroup(x.APIVersion) == cnpgGroup })
	if i < 0 {
		return
	}
	made := res[i]
	ns := orDefault(made.Namespace, r.ns)
	sent := pgRecDraft(yaml)
	recovery, _ := dig(sent, "spec", "bootstrap", "recovery").(map[string]any)
	restoring := recovery != nil && str(sent, "metadata", "name") == made.Name && orDefault(str(sent, "metadata", "namespace"), ns) == ns
	a.notice = "Cluster " + made.Name + " created. " + cond(restoring, "The operator is restoring it from backup.", "Review its current state on the Cluster page.")
	a.cnpgRestore.restore = nil
	a.refreshCNPG()
	a.pgScreenOpenPage("Cluster", cnpgGroup, ns, made.Name, tabOverview)
}

func (a *App) pgRecRestoreView(c *ui.Context) {
	r := a.cnpgRestore.restore
	if r == nil {
		return
	}
	if a.pgRecForeign(r.context) || r.editor != nil && a.creating != r.editor {
		a.cnpgRestore.restore = nil
		return
	}
	if r.editor != nil {
		return
	}
	p := a.pal()
	if r.replacement != "" {
		a.pgRecAsk(c.Key("cnpg-restore-replace"), p, "Replace edited restore manifest?", "The setup changed. Rebuilding the manifest uses these setup choices and discards your YAML edits.",
			"Keep editing setup", "Replace manifest", func() { r.replacement = "" }, func() {
				r.draft, r.basis, r.replacement, r.custom = r.replacement, r.replacement, "", false
				a.editPGRestore(r)
			})
		return
	}
	a.pollPGRestore(c, r)
	f := r.facts()
	a.pollPGRestoreRuntime(r, f.origin)
	var rt *cnpgsvc.CNPGClusterRuntimeResponse
	if r.runtime.ok {
		rt = &r.runtime.data
	}
	var evidence pgRecEvidence
	if f.ok {
		evidence = pgRecEvidenceOf(f.source, f.cluster, f.stores, f.backups, rt, r.ns)
	}
	denied, pending, unchecked := pgRecPermission(r.ns, r.capability)
	retained := f.ok && r.draft != "" && f.prepared(f.values) == r.basis
	form := pgRecForm{key: "cnpg-restore", width: 820, title: "Restore to a new cluster", target: cnpgTarget{Kind: r.kind, Namespace: r.ns, Name: r.entry}, context: r.context,
		effect:     "Restore backups into a separate Cluster. The source Cluster is left unchanged.",
		confirm:    "Continue to new Cluster",
		warnings:   f.warnings(r, evidence, unchecked),
		disabled:   firstNonEmpty(denied, f.blocked(r)),
		incomplete: firstNonEmpty(pending, f.incomplete(r, retained)),
		closed:     func() { a.cnpgRestore.restore = nil },
		submit:     func() { r.second = true },
	}
	if !r.src.loaded && r.src.err != nil {
		form.disabled = "Backups and object stores could not be read: " + r.src.err.Error()
	}
	if r.second {
		form.confirm = cond(r.custom && retained, "Review current YAML", "Review manifest")
		form.backLabel, form.back = "Back to recovery point", func() { r.second = false }
		form.submit = func() { a.pgRecProceed(r, &f) }
	}
	if r.draft != "" && r.draft != r.basis {
		form.notes = []string{"Your YAML edits are retained. Name, instance and storage changes preserve them; changing the recovery source or time asks before replacing them."}
	}
	form.body = func() {
		if !f.ok {
			if r.src.loaded {
				pgRecValue(c, orDefault(f.assessed.unread, "A restore needs a completed Backup, or WAL archived to a backup destination. The Backups tab shows what this cluster has and where to set it up."), p.Text2)
			}
			return
		}
		ui.Row(c.Key("steps")).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			step := func(text string, on bool) {
				small(c, text, cond(on, p.AccentText, p.Text3)).FontWeight(cond[int](on, 600, 400))
			}
			step("1. Recovery point", !r.second)
			step("→", false)
			step("2. New Cluster", r.second)
			step("→", false)
			step("3. Review & create", false)
		})
		if r.draft != "" {
			ui.Row(c.Key("continue")).Children(func() {
				if a.settingsButton(c, "Continue editing current YAML", setSecondary, false) {
					a.editPGRestore(r)
				}
			})
		}
		if f.archive != "" {
			ok := r.confirmed == f.archive
			if pgRecTick(c, p, "archive", &ok, "I confirm ObjectStore "+f.source.store+", archive server "+f.source.server+", still contains backup "+f.source.backupID+
				". The plugin does not record its archive destination in the Backup; this is the Cluster’s current destination.", "") {
				r.confirmed = cond(ok, f.archive, "")
			}
		}
		if r.second {
			a.pgRecNewCluster(c, p, r, &f)
		} else {
			a.pgRecRecoveryPoint(c, p, r, &f, evidence)
		}
	}
	a.pgRecDialog(c, p, form)
}

// ---- The recovery point

func (a *App) pgRecRecoveryPoint(c *ui.Context, p *palette, r *pgRecRestore, f *pgRecRestoreFacts, e pgRecEvidence) {
	options := make([]field.SelectOption, len(f.sources))
	for i, s := range f.sources {
		options[i] = field.SelectOption{Value: s.id(), Label: s.describe()}
	}
	ui.Column(c.Key("source")).Gap(4).MinWidth(0).Children(func() {
		setSmall(c, p, "Restore from")
		id := f.source.id()
		if field.Select(c.Key("pick"), &id, field.SelectProps{Options: options}).Label("Restore from").FillWidth().Changed() {
			r.source, r.picked, r.fields, r.confirmed = id, false, nil, ""
		}
	})
	ui.Row(c.Key("columns")).Gap(20).AlignItems(ui.Start).MinWidth(0).Children(func() {
		ui.Column(c.Key("target")).Gap(8).Grow(1).Basis(0).MinWidth(0).Children(func() {
			setSmall(c, p, "Recover to")
			a.pgRecTargetChoice(c, p, r, f)
			setHint(c, p, "A restore creates a separate Cluster. Choose its name, instance count and storage next.")
		})
		ui.Column(c.Key("evidence")).Gap(10).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Well).Grow(1).Basis(0).MinWidth(0).Children(func() {
			setSubHeading(c, p, "What the source holds")
			pgRecEvidenceView(c, p, f, e)
		})
	})
}

func (a *App) pgRecTargetChoice(c *ui.Context, p *palette, r *pgRecRestore, f *pgRecRestoreFacts) {
	kind := f.target.kind
	indented := func(key, text string) {
		ui.Box(c.Key(key)).PaddingLeft(24).MinWidth(0).Children(func() { setHint(c, p, text) })
	}
	choice.RadioGroup(c.Key("kinds"), choice.RadioGroupProps{Vertical: true, Gap: 8}, func() {
		for _, k := range f.targets {
			label := "The latest archived WAL"
			switch k {
			case pgRecTime:
				label = "A point in time"
			case pgRecBackupEnd:
				label = cond(f.source.snapshot, "The end of this snapshot", "The end of this backup")
				if f.source.backupEnd != "" {
					label += " (" + pgRecFormatUTC(f.source.backupEnd) + ")"
				}
			}
			if choice.Radio(c.Key(int(k)), &kind, k, label, choice.RadioProps{}).Clicked() || kind != f.target.kind {
				r.target, r.picked = kind, true
			}
			switch {
			case k == pgRecBackupEnd && f.source.snapshot:
				indented("snapshot", "No later point is offered: replaying WAL past a snapshot needs a WAL archive source, which this restore does not configure.")
			case k == pgRecLatest:
				indented("latest", "Replay the archived transaction logs to the newest available point.")
			}
		}
	})
	if f.target.kind == pgRecTime {
		ui.Column(c.Key("time")).PaddingLeft(24).Gap(6).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).Wrap().MinWidth(0).Children(func() {
				field.Input(c.Key("at"), &r.at, field.InputProps{Placeholder: "YYYY-MM-DD HH:MM:SS"}).Label("Target time").Width(170)
				field.Select(c.Key("zone"), &r.zone, field.SelectProps{Options: []field.SelectOption{{Value: "utc", Label: "UTC"}, {Value: "local", Label: "Your time"}}}).
					Label("Time zone of the target").Width(120)
			})
			text := "The target is written to the manifest in UTC."
			if f.valid {
				text = "Target: " + f.target.at.UTC().Format(time.RFC3339) + " · " + pgRecLocal(f.target.at)
			}
			setHint(c, p, text)
		})
	}
	if f.source.pins() && f.target.kind != pgRecBackupEnd {
		indented("pinned", "Starts from this backup and replays archived WAL after it.")
	}
}

func pgRecEvidenceView(c *ui.Context, p *palette, f *pgRecRestoreFacts, e pgRecEvidence) {
	row := func(label string, body func()) {
		ui.Row(c.Key(label)).Gap(10).AlignItems(ui.Start).MinWidth(0).Children(func() {
			ui.Text(c, label).FontSize(12).Width(120).Shrink(0).TextColor(p.Text2).Wrap()
			ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(body)
		})
	}
	when := func(label string, pt *pgRecPoint, empty string) {
		row(label, func() {
			if pt == nil {
				ui.Text(c, empty).FontSize(13).TextColor(p.Text3).Wrap().MinWidth(0)
				return
			}
			monoLines(c, pgRecUTC(pt.at), p.Text)
			pgRecNoteText(c, p, pgRecLocal(pt.at)+cond(pt.wal != "", " · "+pt.wal, ""))
			pgRecNoteText(c, p, pt.source)
		})
	}
	first := "Not reported"
	if f.source.snapshot {
		first = "This snapshot"
	} else if f.source.kind == pgRecFromBackup {
		first = "This backup"
	}
	when("First recoverability point", e.firstPoint, first)
	when("Last successful backup", e.lastBackup, "None observed")
	row("WAL archiving", func() {
		pgRecValue(c, e.archiving.Text, cnpgInk(p, e.archiving)).Tooltip(e.archiving.Detail)
		if e.archiving.Source != "" {
			pgRecNoteText(c, p, e.archiving.Source)
		}
	})
	if !f.source.snapshot {
		when("Last archived WAL", e.lastArchived, cond(f.origin != "", "Not reported", "Unknown"))
	}
	if e.lastFailure != nil {
		when("Last archive failure", e.lastFailure, "")
	}
	for i, g := range e.gaps {
		pgRecNoteText(c.Key(i), p, "• "+g)
	}
}

// ---- The new Cluster

func (a *App) pgRecNewCluster(c *ui.Context, p *palette, r *pgRecRestore, f *pgRecRestoreFacts) {
	ui.Column(c.Key("point")).Gap(4).Padding(12).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0).Children(func() {
		ui.Text(c, f.source.describe()).FontSize(13).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
		ui.Text(c, f.targetText()).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0)
	})
	v := f.values
	changed := false
	input := func(label, placeholder string, at *string) {
		changed = pgRecInput(c, p, label, at, placeholder, false) || changed
	}
	pair := func(key string, body func()) {
		ui.Row(c.Key(key)).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(body)
	}
	pair("identity", func() {
		input("Cluster name", "orders-db", &v.name)
		pgRecLabelled(c, p, "Namespace", func() {
			monoLines(c, r.ns, p.Text).FontSize(13).PaddingTop(6)
		})
	})
	pair("size", func() {
		input("Instances", "1", &v.instances)
		input("Data volume size · per instance", "20Gi", &v.size)
	})
	setHint(c, p, "One instance is the primary; the others are standbys. Choose storage for the data you expect to keep.")
	// A volume claim template that names no class opts out of the default one,
	// which is not the same as leaving the class out.
	shape := f.manifest
	if d := pgRecDraft(r.draft); r.draft != "" && d != nil {
		shape = d
	}
	class, declared := dig(shape, "spec", "storage", "pvcTemplate", "storageClassName").(string)
	optsOut := declared && class == ""
	pair("storage", func() {
		pgRecLabelled(c, p, "Storage class · optional", func() {
			var options []field.AutoCompleteOption
			for _, sc := range r.classes.data.Items {
				options = append(options, field.AutoCompleteOption{Value: str(sc, "metadata", "name")})
			}
			changed = field.AutoComplete(c.Key("class"), &v.storageClass, field.AutoCompleteProps{Options: options, Placeholder: cond(optsOut, "No default class", "Cluster default")}).
				Label("Storage class").Changed() || changed || v.storageClass != f.values.storageClass
			if optsOut && v.storageClass == "" {
				setHint(c, p, "The PVC template opts out of the default class. Keep empty to preserve that choice, or choose a class.")
			}
			if r.classes.err != nil {
				setHint(c, p, "Storage class suggestions could not be read. You can enter a name directly.")
			}
		})
		if f.image != "" {
			pgRecLabelled(c, p, "Recovery image", func() {
				monoLines(c, f.image, p.Text)
				setHint(c, p, "Physical recovery requires the PostgreSQL major used by the backup. Advanced YAML exposes the full configuration.")
			})
			return
		}
		pgRecLabelled(c, p, "PostgreSQL image · required for recovery", func() {
			changed = field.Input(c.Key("image"), &v.image, field.InputProps{Placeholder: "Image matching the source PostgreSQL major"}).Label("PostgreSQL image").FillWidth().Changed() || changed
			setHint(c, p, "Choose an image for the PostgreSQL major used by the backup before restoring.")
		})
	})
	if changed {
		r.name, r.fields = &v.name, &v
	}
	settings := pgRecSettings(f.cluster)
	title := "Other source settings · source settings are unavailable"
	if f.origin != "" {
		title = fmt.Sprintf("Other source settings · %s · %d settings seed the manifest", f.origin, len(settings))
	}
	a.cnpgRestore.foldsOf().fold(c, p, "restore-settings", title, func() {
		setHint(c, p, cond(f.origin != "", "These settings seed the manifest. Review Advanced YAML for the final configuration and any edits.",
			"Review Advanced YAML for PostgreSQL settings, resource requests and placement."))
		for _, s := range settings {
			pgRecRow(c, p, s.label, func() {
				pgRecValue(c, s.value, p.Text)
				monoLines(c, strings.TrimSpace(s.path), p.Text3)
			})
		}
	})
}
