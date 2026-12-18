package nativeui

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

const barmanGroup = "barmancloud.cnpg.io"

var cnpgKinds = map[string]kindView{
	"postgresql.cnpg.io/clusters":             {status: pgClusterStatus, cells: pgClusterCells, sections: pgClusterSections, live: pgClusterLive},
	"postgresql.cnpg.io/backups":              {status: pgBackupStatus, cells: pgBackupCells, sections: pgBackupSections},
	"postgresql.cnpg.io/scheduledbackups":     {status: pgScheduleStatus, cells: pgScheduleCells, sections: pgScheduleSections},
	"postgresql.cnpg.io/poolers":              {status: pgPoolerStatus, cells: pgPoolerCells, sections: pgPoolerSections},
	"postgresql.cnpg.io/databases":            {status: pgAppliedStatus, cells: pgAppliedCells, sections: pgDatabaseSections, live: pgDatabaseLive},
	"postgresql.cnpg.io/publications":         {status: pgAppliedStatus, cells: pgAppliedCells, sections: pgPublicationSections, live: pgDeclaredLive},
	"postgresql.cnpg.io/subscriptions":        {status: pgAppliedStatus, cells: pgAppliedCells, sections: pgSubscriptionSections, live: pgDeclaredLive},
	"postgresql.cnpg.io/databaseroles":        {status: pgAppliedStatus, sections: pgRoleSections},
	"postgresql.cnpg.io/imagecatalogs":        {cells: pgCatalogCells, sections: pgCatalogSections, live: pgCatalogLive},
	"postgresql.cnpg.io/clusterimagecatalogs": {cells: pgCatalogCells, sections: pgCatalogSections, live: pgCatalogLive},
	"barmancloud.cnpg.io/objectstores":        {status: pgStoreStatus, cells: pgStoreCells, sections: pgStoreSections, live: pgStoreLive},
}

func pgCluster(obj map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: obj}
}

func pgClusterRef(obj map[string]any) Field {
	name := str(obj, "spec", "cluster", "name")
	if name == "" {
		return kv("Cluster", "-")
	}
	return refFact("Cluster", "Cluster", cnpgGroup, str(obj, "metadata", "namespace"), name)
}

// pgRecovery states a recovery point as a date first: "1d ago" twice can be
// events far apart, on the screen that is read before a restore.
func pgRecovery(label, at string, now time.Time) Field {
	t := parseTime(at)
	if t.IsZero() {
		return kv(label, at)
	}
	return kv(label, t.UTC().Format("2006-01-02 15:04:05 UTC")+" ("+Age(t, now)+" ago)")
}

func pgReported(n any) string {
	if v, ok := num(map[string]any{"n": n}, "n"); ok {
		return fmt.Sprint(v)
	}
	return "-"
}

// --- Clusters ---

func pgClusterStatus(obj map[string]any) (string, Tone) {
	s := cnpgClusterStatus(pgCluster(obj), time.Now())
	return s.Text, s.Tone
}

// pgInstances is ready out of wanted. CNPG leaves readyInstances out when it
// is 0, which is a real zero only once the cluster has had a primary.
func pgInstances(obj map[string]any) string {
	ready := pgReported(dig(obj, "status", "readyInstances"))
	if ready == "-" && str(obj, "status", "currentPrimary") != "" {
		ready = "0"
	}
	return ready + "/" + pgReported(dig(obj, "spec", "instances"))
}

// pgImage is the image in use; a cluster on an image catalog names none of
// its own and the operator records what it resolved.
func pgImage(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "imageName"), str(obj, "status", "image"))
}

func pgImageTag(image string) string {
	image, _, _ = strings.Cut(image, "@")
	name := image[strings.LastIndex(image, "/")+1:]
	if _, tag, ok := strings.Cut(name, ":"); ok {
		return tag
	}
	return name
}

func pgClusterCells(obj map[string]any, r *Row, now time.Time) {
	s := cnpgClusterStatus(pgCluster(obj), now)
	phase := str(obj, "status", "phase")
	r.cells[colStatus] = badgeCell(s.Text, s.Tone).tipped(phase)
	instances, primary := plainCell(pgInstances(obj)), plainCell(firstNonEmpty(str(obj, "status", "currentPrimary"), str(obj, "status", "targetPrimary")))
	ready, known := num(obj, "status", "readyInstances")
	switch {
	case cnpgPhaseTerminal[phase] != "":
		instances = inked(instances.text, inkDim).tipped("Reconciliation has stopped — this count reflects the pods still running, not a working cluster.")
		primary = inked(primary.text, inkDim).tipped("Last known primary — this cluster cannot currently elect one.")
	case cnpgAvailability(pgCluster(obj), now) == "down":
		instances = inked(instances.text, inkBad)
	case known && ready < n64(obj, "spec", "instances"):
		instances = inked(instances.text, inkWarn)
	}
	r.cells["instances"], r.cells["primary"] = instances, primary
	image := pgImage(obj)
	r.cells["image"] = plainCell(pgImageTag(image)).tipped(image).inMono()
}

// pgBlocked is what a phase the operator cannot get past means.
func pgBlocked(obj map[string]any) Section {
	phase := str(obj, "status", "phase")
	if cnpgPhaseTerminal[phase] == "" {
		return Section{}
	}
	title, text := "Reconciliation is blocked", "The operator keeps retrying, but this does not clear until its cause is fixed."
	switch cnpgPhaseTerminal[phase] {
	case "Unrecoverable":
		title, text = "Cluster is unrecoverable", "The operator cannot bring it back by itself."
	case "Unknown Plugin", "Plugin Error":
		title = "Reconciliation is blocked by a plugin"
		text = "The operator retries every few seconds and continues once the plugin is loaded and answering, so a plugin Pod that is restarting clears on its own; check the operator and plugin logs if it does not."
	}
	if said := strings.TrimSpace(str(obj, "status", "phaseReason")); said != "" {
		text += " The operator reports: " + said
		if !strings.ContainsAny(said[len(said)-1:], ".!?") {
			text += "."
		}
	}
	return alertSection(ToneUnhealthy, title, phase+". "+text)
}

type pgCertificate struct {
	secret, expires string
	days            int
}

// pgCertificates are the cluster's certificates and the days each has left.
// CNPG writes Go's own time format; one that cannot be read counts as expired.
func pgCertificates(obj map[string]any, now time.Time) []pgCertificate {
	var out []pgCertificate
	for _, kvp := range pairs(strMap(obj, "status", "certificates", "expirations")) {
		secret, at, _ := strings.Cut(kvp, "=")
		t, err := time.Parse("2006-01-02 15:04:05.999999999 -0700 MST", at)
		if err != nil {
			t = parseTime(at)
		}
		days := -1
		if !t.IsZero() {
			days = int(math.Floor(t.Sub(now).Hours() / 24))
		}
		out = append(out, pgCertificate{secret, at, days})
	}
	return out
}

func pgClusterAlerts(obj map[string]any, now time.Time) []Section {
	phase := str(obj, "status", "phase")
	current, target := str(obj, "status", "currentPrimary"), str(obj, "status", "targetPrimary")
	wanted := n64(obj, "spec", "instances")
	ready, known := num(obj, "status", "readyInstances")
	_, transient := cnpgPhaseTransient[phase]
	explained := transient || phase == cnpgPhaseFailing || cnpgPhaseTerminal[phase] != ""
	var out []Section
	say := func(tone Tone, title, text string, items ...string) {
		out = append(out, alertSection(tone, title, text, items...))
	}
	if s := pgBlocked(obj); s.Alert != nil {
		out = append(out, s)
	}
	var primaries []string
	for _, i := range pgReplication(obj) {
		if i.primary {
			primaries = append(primaries, i.pod)
		}
	}
	if len(primaries) > 1 {
		say(ToneUnhealthy, "Potential Split-Brain Detected",
			"Multiple instances report as primary: "+strings.Join(primaries, ", ")+". Immediate investigation required.")
	}
	if cnpgAvailability(pgCluster(obj), now) == "down" {
		say(ToneUnhealthy, "Cluster Down", fmt.Sprintf("All %d instances are not ready.", wanted))
	}
	if known && ready > 0 && ready < wanted && !explained {
		say(ToneDegraded, "Degraded Cluster", fmt.Sprintf("Only %v of %d instances are ready.", ready, wanted))
	}
	switch phase {
	case cnpgPhaseFailing:
		say(ToneDegraded, "Failover in Progress", "Cluster is performing a failover. Current phase: "+phase)
	case "Switchover in progress":
		say(ToneDegraded, "Switchover in Progress", "Cluster is performing a switchover. Current phase: "+phase)
	}
	if target != "" && current != "" && target != current {
		say(ToneDegraded, "Switchover Pending", "Target primary is "+target+" but current primary is "+current+".")
	}
	if c := conditionOf(obj, "ContinuousArchiving"); str(c, "status") == "False" {
		text := "CNPG reports that the last WAL archival did not complete"
		if at := parseTime(str(c, "lastTransitionTime")); !at.IsZero() {
			text += ", and archiving has been in this state for " + Age(at, now)
		}
		text += ". Recovery-point advancement is uncertain — check the backup destination before relying on point-in-time recovery."
		// Only with nothing above this is the rest of the page a healthy one.
		if len(out) == 0 && !explained {
			text += " The cluster is otherwise serving normally, so nothing else here will look wrong."
		}
		if m := str(c, "message"); m != "" {
			text += " Operator reported: " + m
		}
		say(ToneUnhealthy, "WAL archiving is failing", text)
	}
	if c := conditionOf(obj, "LastBackupSucceeded"); str(c, "status") == "False" && str(c, "reason") != "BackupStarted" {
		text := "The most recent backup attempt failed"
		if at := parseTime(str(c, "lastTransitionTime")); !at.IsZero() {
			text += " " + Age(at, now) + " ago"
		}
		text += "."
		if m := str(c, "message"); m != "" {
			text += " Operator reported: " + m
		}
		say(ToneDegraded, "Last backup failed", text)
	}
	var expired, soon, later []string
	for _, cert := range pgCertificates(obj, now) {
		switch left := plural(max(cert.days, -cert.days), "day", "days"); {
		case cert.days < 0:
			expired = append(expired, fmt.Sprintf("%s expired %s ago (%s)", cert.secret, left, cert.expires))
		case cert.days <= 7:
			soon = append(soon, fmt.Sprintf("%s expires in %s (%s)", cert.secret, left, cert.expires))
		case cert.days <= 30:
			later = append(later, fmt.Sprintf("%s expires in %s (%s)", cert.secret, left, cert.expires))
		}
	}
	if len(expired) > 0 {
		say(ToneUnhealthy, "Certificate Expired", "", expired...)
	}
	if len(soon) > 0 {
		say(ToneUnhealthy, "Certificate Expiring Soon", "", soon...)
	}
	if len(later) > 0 {
		say(ToneDegraded, "Certificate Expiry Warning", "", later...)
	}
	if broken := texts(obj, "status", "unusablePVC"); len(broken) > 0 {
		say(ToneUnhealthy, "Unusable storage volume", strings.Join(broken, ", ")+
			" cannot be used because a paired volume is missing. An instance backed by it will not start, and the cluster cannot return to full size until the volume is restored or removed.")
	}
	return out
}

type pgInstance struct {
	pod      string
	primary  bool
	timeline string
}

func pgReplication(obj map[string]any) []pgInstance {
	reported, _ := dig(obj, "status", "instancesReportedState").(map[string]any)
	var out []pgInstance
	for pod, raw := range reported {
		state, _ := raw.(map[string]any)
		out = append(out, pgInstance{pod, state["isPrimary"] == true, val(state, "timeLineID")})
	}
	slices.SortFunc(out, func(a, b pgInstance) int { return strings.Compare(a.pod, b.pod) })
	return out
}

func pgClusterSections(obj map[string]any, now time.Time) []Section {
	ns := str(obj, "metadata", "namespace")
	current, target := str(obj, "status", "currentPrimary"), str(obj, "status", "targetPrimary")
	catalog := Field{Label: "Image Catalog"}
	if name := str(obj, "spec", "imageCatalogRef", "name"); name != "" {
		kind := str(obj, "spec", "imageCatalogRef", "kind")
		catalog = refFact("Image Catalog", cond(kind == "ClusterImageCatalog", kind, "ImageCatalog"), cnpgGroup, cond(kind == "ClusterImageCatalog", "", ns), name)
		if major := val(obj, "spec", "imageCatalogRef", "major"); major != "" {
			catalog.Value += " · PostgreSQL " + major
		}
	}
	service := func(label, key string) Field { return refFact(label, "Service", "", ns, str(obj, "status", key)) }
	sync := Field{Label: "Sync Replicas"}
	if low, high := val(obj, "spec", "minSyncReplicas"), val(obj, "spec", "maxSyncReplicas"); low != "" || high != "" {
		sync.Value = "Min: " + orDefault(low, "-") + " / Max: " + orDefault(high, "-")
	}

	var replication [][]string
	var roles []Tone
	for _, i := range pgReplication(obj) {
		replication = append(replication, []string{i.pod, cond(i.primary, "Primary", "Replica"), i.timeline})
		roles = append(roles, ToneNeutral)
	}
	states := infraGrid("Replication", []string{"Instance", "Role", "Timeline"}, replication)
	if states.Grid != nil {
		states.Grid.ToneCol, states.Grid.Tones = 1, roles
	}

	volumes := Field{Label: "Volumes"}
	if total, ok := num(obj, "status", "pvcCount"); ok {
		volumes.Value = fmt.Sprintf("%d/%v healthy", len(texts(obj, "status", "healthyPVC")), total)
	}
	pvcs := func(label, key string) Field { return kv(label, strings.Join(texts(obj, "status", key), ", ")) }

	bootstrap := Section{}
	for _, m := range []string{"recovery", "pg_basebackup"} {
		if dig(obj, "spec", "bootstrap", "initdb") == nil && dig(obj, "spec", "bootstrap", m) != nil && bootstrap.Title == "" {
			bootstrap = factSection("Bootstrap", kv("Method", m))
		}
	}

	certs := Section{}
	var rows [][]string
	var left []Tone
	for _, cert := range pgCertificates(obj, now) {
		rows = append(rows, []string{cert.secret, cert.expires, fmt.Sprintf("%dd", cert.days)})
		left = append(left, cond(cert.days <= 7, ToneUnhealthy, cond(cert.days <= 30, ToneDegraded, ToneNeutral)))
	}
	if certs = infraGrid("Certificates", []string{"Secret", "Expires", "Left"}, rows); certs.Grid != nil {
		certs.Grid.ToneCol, certs.Grid.Tones = 2, left
	}

	monitoring := Section{}
	queries := list(obj, "spec", "monitoring", "customQueriesConfigMap")
	if on := dig(obj, "spec", "monitoring", "enablePodMonitor") == true; on || len(queries) > 0 {
		monitoring = factSection("Monitoring", kv("Pod Monitor", cond(on, "Enabled", "Disabled")))
		for _, q := range queries {
			monitoring.Fields = append(monitoring.Fields, nonEmpty(refFact("Custom Queries", "ConfigMap", "", ns, str(q, "name")))...)
		}
	}
	replica := Section{}
	if pgIsReplica(obj) {
		replica = factSection("Replica Cluster", kv("Role", "Replica"),
			kv("Source", firstNonEmpty(str(obj, "spec", "replica", "source"), str(obj, "spec", "replica", "primary"), "-")))
	}
	return infraShown(append(pgClusterAlerts(obj, now),
		factSection("Cluster Overview", kv("Phase", infraDash(obj, "status", "phase")), kv("Target Primary", cond(target != current, target, "")),
			infraMono("Image", orDefault(pgImage(obj), "-")), catalog,
			kv("Update Strategy", firstNonEmpty(str(obj, "spec", "primaryUpdateStrategy"), "unsupervised")),
			service("Write Service", "writeService"), service("Read Service", "readService"),
			infraOnOff("Superuser Access", dig(obj, "spec", "enableSuperuserAccess")), sync),
		infraTags("Instance Nodes", texts(obj, "status", "instanceNames")), states,
		factSection("Storage", kv("Requested size", infraDash(obj, "spec", "storage", "size")), kv("Storage Class", infraDash(obj, "spec", "storage", "storageClass")),
			volumes, pvcs("Unusable", "unusablePVC"), pvcs("Resizing", "resizingPVC"), pvcs("Detached", "danglingPVC")),
		factSection("WAL Storage", kv("Requested size", val(obj, "spec", "walStorage", "size")), kv("Storage Class", str(obj, "spec", "walStorage", "storageClass"))),
		bootstrap, pgClusterBackup(obj, now), certs, monitoring, replica,
		infraTags("PostgreSQL Parameters", pairs(strMap(obj, "spec", "postgresql", "parameters"))))...)
}

func pgClusterBackup(obj map[string]any, now time.Time) Section {
	d := cnpgrules.ParseBackupDeclaration(pgCluster(obj))
	plugin, managed := d.BarmanPlugin()
	if !managed && !d.InTreeConfigured {
		return Section{}
	}
	failed := str(obj, "status", "lastFailedBackup")
	s := factSection("Backup", kv("Managed By", cond(managed, "barman-cloud plugin", "")),
		refFact("Object Store", "ObjectStore", barmanGroup, str(obj, "metadata", "namespace"), plugin.ObjectStore),
		kv("WAL Archiver", cond(plugin.WALArchiver, "This plugin", "")),
		kv("Destination", str(obj, "spec", "backup", "barmanObjectStore", "destinationPath")),
		kv("Retention", str(obj, "spec", "backup", "retentionPolicy")),
		pgRecovery("Last Successful", str(obj, "status", "lastSuccessfulBackup"), now),
		pgRecovery("Last Failed", failed, now),
		pgRecovery("First Recoverability", str(obj, "status", "firstRecoverabilityPoint"), now))
	// The operator stops writing these on the Cluster once the plugin takes
	// over; left unsaid that reads as having no backups.
	if managed && str(obj, "status", "lastSuccessfulBackup") == "" {
		s.Note = "Recovery-point fields are not published on the Cluster when backups run through the barman-cloud plugin. The recovery window is tracked on the ObjectStore"
		if plugin.ObjectStore != "" {
			s.Note += fmt.Sprintf(" %q", plugin.ObjectStore)
		}
		if plugin.ServerName != "" {
			s.Note += fmt.Sprintf(", under server %q", plugin.ServerName)
		}
		s.Note += "."
	}
	return s
}

// pgClusterSummary are the facts the CloudNativePG reading above a cluster
// gives once that page has been read.
func pgClusterSummary(obj map[string]any, now time.Time) Section {
	source := Field{Label: "Replica of"}
	if pgIsReplica(obj) {
		source.Value = firstNonEmpty(str(obj, "spec", "replica", "source"), str(obj, "spec", "replica", "primary"), "-")
	}
	return factSection("Cluster State", kv("Instances", pgInstances(obj)), kv("Current Primary", infraDash(obj, "status", "currentPrimary")), source,
		kv("Backup Destination", cnpgrules.ParseBackupDeclaration(pgCluster(obj)).InTreeDestination),
		pgRecovery("Last Successful Backup", str(obj, "status", "lastSuccessfulBackup"), now),
		pgRecovery("First Recoverability", str(obj, "status", "firstRecoverabilityPoint"), now))
}

// pgIsReplica follows the operator's Cluster.IsReplica: promoting a replica
// leaves the stanza in place, so its presence says nothing.
func pgIsReplica(obj map[string]any) bool {
	replica, _ := dig(obj, "spec", "replica").(map[string]any)
	if replica == nil {
		return false
	}
	if on, ok := replica["enabled"].(bool); ok {
		return on
	}
	return firstNonEmpty(str(replica, "self"), str(obj, "metadata", "name")) != str(replica, "primary")
}

// pgLists are reads of several kinds in one namespace, each with its failure.
type pgLists struct {
	items [][]map[string]any
	errs  []error
}

func (a *App) readPGLists(ctx context.Context, ns string, plurals ...string) pgLists {
	out := pgLists{items: make([][]map[string]any, len(plurals)), errs: make([]error, len(plurals))}
	var wg sync.WaitGroup
	for i, p := range plurals {
		wg.Go(func() {
			l, err := a.client.ListResources(ctx, p, cnpgGroup, []string{ns})
			out.items[i], out.errs[i] = l.Items, err
		})
	}
	wg.Wait()
	return out
}

func (l pgLists) where(i int, keep func(map[string]any) bool) []map[string]any {
	if i >= len(l.items) {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(l.items[i]), func(o map[string]any) bool { return !keep(o) })
}

func pgOfCluster(name string) func(map[string]any) bool {
	return func(o map[string]any) bool { return name != "" && str(o, "spec", "cluster", "name") == name }
}

func pgClusterLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	ns := str(obj, "metadata", "namespace")
	st := infraRead(a, d, func(ctx context.Context) (pgLists, error) {
		return a.readPGLists(ctx, ns, "databases", "publications", "subscriptions"), nil
	})
	a.overviewSection(c, d, pgClusterSummary(obj, time.Now()))
	if !st.ok {
		a.overviewSection(c, d, Section{Title: "Declared Objects", Note: "Looking for declared objects…"})
		return
	}
	a.overviewSection(c, d, pgDeclared(str(obj, "metadata", "name"), st.data))
}

func pgDeclared(cluster string, l pgLists) Section {
	s := Section{Title: "Declared Objects"}
	g := &Grid{Columns: []string{"Kind", "Name", "State", "Message"}, ToneCol: 2, Links: map[[2]int]Ref{}}
	broken := 0
	for i, kind := range []string{"Database", "Publication", "Subscription"} {
		for _, o := range l.where(i, pgOfCluster(cluster)) {
			state, tone := pgAppliedStatus(o)
			if tone == ToneUnhealthy {
				broken++
			}
			pgObjectRow(g, kind, o, state, tone)
		}
	}
	const what = "which objects are declared against this cluster"
	failure := infraLookupNote(what, len(g.Rows) > 0, l.errs...)
	switch {
	case broken > 0:
		s.Note = fmt.Sprintf("%d of %d could not be applied to PostgreSQL — the manifest exists, the object does not.", broken, len(g.Rows))
		if failure != "" {
			s.Lines = []string{failure}
		}
	case failure != "":
		s.Note = failure
	case len(g.Rows) == 0:
		s.Note = "No Database, Publication or Subscription is declared against this cluster."
	}
	s.Grid = g
	return s
}

func pgObjectRow(g *Grid, kind string, o map[string]any, state string, tone Tone) {
	g.Links[[2]int{len(g.Rows), 1}] = Ref{Kind: kind, Group: cnpgGroup, Namespace: str(o, "metadata", "namespace"), Name: str(o, "metadata", "name")}
	g.Rows = append(g.Rows, []string{kind, str(o, "metadata", "name"), state, str(o, "status", "message")})
	g.Tones = append(g.Tones, tone)
}

// --- Backups ---

func pgBackupStatus(obj map[string]any) (string, Tone) {
	switch phase := str(obj, "status", "phase"); phase {
	case "":
		return "Unknown", ToneNeutral
	case "walArchivingFailing":
		return "WAL Archiving Failing", ToneUnhealthy
	default:
		return cnpgBackupPhase(phase)
	}
}

func pgBackupDuration(obj map[string]any, now time.Time) string {
	start, end := parseTime(str(obj, "status", "startedAt")), parseTime(str(obj, "status", "stoppedAt"))
	if start.IsZero() {
		return ""
	}
	if end.IsZero() {
		end = now
	}
	return longSpan(max(end.Sub(start), 0))
}

func pgBackupMethod(obj map[string]any) string {
	return firstNonEmpty(str(obj, "status", "method"), str(obj, "spec", "method"))
}

func pgBackupCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(pgBackupStatus(obj)).tipped(str(obj, "status", "error"))
	r.cells["cluster"] = plainCell(str(obj, "spec", "cluster", "name"))
	r.cells["method"] = plainCell(pgBackupMethod(obj))
	r.cells["started"] = plainCell(Age(parseTime(str(obj, "status", "startedAt")), now))
	r.cells["duration"] = plainCell(pgBackupDuration(obj, now))
}

// pgPluginFields are the plugin that takes the backups, and where they go.
func pgPluginFields(obj map[string]any) (fields []Field, plugin bool) {
	name := str(obj, "spec", "pluginConfiguration", "name")
	if str(obj, "spec", "method") != "plugin" || name == "" {
		return nil, false
	}
	barman := name == cnpgrules.BarmanPluginName
	fields = []Field{kv("Plugin", name),
		kv("Destination", cond(barman, "From the Cluster's barman-cloud plugin", "Unknown: Radar does not model this plugin’s destination"))}
	if barman && len(strMap(obj, "spec", "pluginConfiguration", "parameters")) > 0 {
		fields = append(fields, kv("Plugin parameters", "Ignored by the barman-cloud plugin; the destination comes from the Cluster"))
	}
	return fields, true
}

func pgBackupSections(obj map[string]any, now time.Time) []Section {
	alert := Section{}
	if _, tone := pgBackupStatus(obj); tone == ToneUnhealthy && str(obj, "status", "error") != "" {
		alert = alertSection(ToneUnhealthy, "Backup Failed", str(obj, "status", "error"))
	}
	when := func(label, key string) Field {
		s := str(obj, "status", key)
		return kv(label, cond(s != "", whenText(s, now), ""))
	}
	plugin, viaPlugin := pgPluginFields(obj)
	status := append([]Field{kv("Phase", infraDash(obj, "status", "phase")), kv("Method", orDefault(pgBackupMethod(obj), "-"))}, plugin...)
	status = append(status, kv("Duration", orDefault(pgBackupDuration(obj, now), "-")), kv("Backup Name", infraDash(obj, "status", "backupName")),
		kv("Instance", str(obj, "status", "instanceID", "podName")), when("Started", "startedAt"), when("Stopped", "stoppedAt"))
	details := []Field{pgClusterRef(obj)}
	if !viaPlugin {
		details = append(details, kv("Destination", infraDash(obj, "status", "destinationPath")), kv("Server Name", infraDash(obj, "status", "serverName")))
	}
	return infraShown(alert, factSection("Backup Status", status...), factSection("Backup Details", details...),
		factSection("WAL Range", infraMono("Begin WAL", str(obj, "status", "beginWal")), infraMono("End WAL", str(obj, "status", "endWal")),
			infraMono("Begin LSN", str(obj, "status", "beginLSN")), infraMono("End LSN", str(obj, "status", "endLSN"))),
		// Which instance runs the backup, not where a restore goes.
		factSection("Target", kv("Backup Target", str(obj, "spec", "target"))))
}

// --- Scheduled backups ---

// pgScheduleGrace is the time the operator takes to start a backup that is
// due, as in the Issues engine.
const pgScheduleGrace = 10 * time.Minute

func pgSuspended(obj map[string]any) bool { return dig(obj, "spec", "suspend") == true }

// pgOverdue is how far past its own next run a schedule is. The operator
// stops updating that time on a suspended one, where it says nothing.
func pgOverdue(obj map[string]any, now time.Time) time.Duration {
	next := parseTime(str(obj, "status", "nextScheduleTime"))
	if pgSuspended(obj) || next.IsZero() || now.Sub(next) <= pgScheduleGrace {
		return 0
	}
	return now.Sub(next)
}

func pgScheduleStatus(obj map[string]any) (string, Tone) {
	switch {
	case pgSuspended(obj):
		return "Suspended", ToneNeutral
	case pgOverdue(obj, time.Now()) > 0:
		return "Overdue", ToneDegraded
	case str(obj, "status", "lastScheduleTime") != "":
		return "Enabled", ToneNeutral
	case dig(obj, "spec", "immediate") == true:
		return "Immediate run requested", ToneNeutral
	}
	return "Enabled · not run yet", ToneNeutral
}

func pgScheduleCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(pgScheduleStatus(obj))
	r.cells["cluster"] = plainCell(str(obj, "spec", "cluster", "name"))
	cron := str(obj, "spec", "schedule")
	r.cells["schedule"] = plainCell(cron).inMono().tipped(firstNonEmpty(cnpgrules.DescribeSchedule(cron), cron))
	r.cells["lastSchedule"] = plainCell(Age(parseTime(str(obj, "status", "lastScheduleTime")), now))
	r.cells["suspended"] = cond(pgSuspended(obj), inked("Yes", inkWarn), plainCell(""))
}

func pgNextRun(obj map[string]any, now time.Time) string {
	next := parseTime(str(obj, "status", "nextScheduleTime"))
	switch late := pgOverdue(obj, now); {
	case next.IsZero():
		return "-"
	case pgSuspended(obj):
		return "suspended"
	case late > 0:
		return "overdue by " + shortSpan(late)
	case !next.After(now):
		return "due now"
	}
	return "in " + shortSpan(next.Sub(now))
}

func pgScheduleSections(obj map[string]any, now time.Time) []Section {
	alert := Section{}
	if pgSuspended(obj) {
		alert = alertSection(ToneDegraded, "Schedule Suspended", "This scheduled backup is currently suspended. No new backups will be created.")
	}
	cron := infraDash(obj, "spec", "schedule")
	if text := cnpgrules.DescribeSchedule(str(obj, "spec", "schedule")); text != "" && text != cron {
		cron += " (" + text + ")"
	}
	last := str(obj, "status", "lastScheduleTime")
	plugin, _ := pgPluginFields(obj)
	config := append([]Field{pgClusterRef(obj), kv("Method", firstNonEmpty(str(obj, "spec", "method"), "barmanObjectStore"))}, plugin...)
	return infraShown(alert,
		factSection("Schedule", kv("Cron Expression", cron), kv("Last Schedule", cond(last != "", whenText(last, now), "-")), kv("Next Schedule", pgNextRun(obj, now)),
			kv("Suspended", yesNo(pgSuspended(obj))), kv("Immediate", yesNo(dig(obj, "spec", "immediate") == true))),
		factSection("Backup Configuration", append(config, kv("Owner Reference", firstNonEmpty(str(obj, "spec", "backupOwnerReference"), "none")))...))
}

// --- Poolers ---

func pgPaused(obj map[string]any) bool { return dig(obj, "spec", "pgbouncer", "paused") == true }

// pgPoolerStatus never reads healthy: status.instances counts scheduled pods,
// and whether they are ready is on the pooler's Deployment.
func pgPoolerStatus(obj map[string]any) (string, Tone) {
	desired := n64(obj, "spec", "instances")
	n, known := num(obj, "status", "instances")
	scheduled := int64(n)
	switch {
	case !known:
		return "Unknown", ToneNeutral
	case scheduled < desired && scheduled == 0:
		return "Not Scheduled", ToneUnhealthy
	case scheduled < desired:
		return "Degraded", ToneDegraded
	case pgPaused(obj):
		return "Paused", ToneDegraded
	case desired > 0:
		return plural(int(desired), "instance", "instances") + " requested", ToneNeutral
	}
	return "Unknown", ToneNeutral
}

func pgPoolerInstances(obj map[string]any) string {
	return pgReported(dig(obj, "status", "instances")) + "/" + pgReported(dig(obj, "spec", "instances"))
}

func pgPoolMode(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "pgbouncer", "poolMode"), "session")
}

func pgPoolerCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(pgPoolerStatus(obj))
	r.cells["cluster"] = plainCell(str(obj, "spec", "cluster", "name"))
	kind := orDefault(str(obj, "spec", "type"), "-")
	r.cells["type"] = hueBadge(kind, cond(kind == "rw", "blue", "violet"))
	r.cells["poolMode"] = plainCell(pgPoolMode(obj))
	r.cells["instances"] = plainCell(pgPoolerInstances(obj))
}

func pgPoolerSections(obj map[string]any, _ time.Time) []Section {
	desired := n64(obj, "spec", "instances")
	n, known := num(obj, "status", "instances")
	short, paused := Section{}, Section{}
	if known && int64(n) < desired {
		short = alertSection(ToneDegraded, "Pooler Degraded",
			fmt.Sprintf("Only %v of %d pooler instances are scheduled. Readiness is tracked on the %q Deployment, not on the Pooler.", n, desired, str(obj, "metadata", "name")))
	}
	if pgPaused(obj) {
		paused = alertSection(ToneDegraded, "Pooler Paused",
			"PgBouncer is paused, so client connections are held rather than served. The pods stay scheduled and Ready throughout, so nothing else about this Pooler will look wrong.")
	}
	return infraShown(short, paused,
		factSection("Pooler Configuration", kv("Type", infraDash(obj, "spec", "type")), kv("Pool Mode", pgPoolMode(obj)),
			kv("Instances Scheduled", pgPoolerInstances(obj)), kv("PgBouncer", cond(pgPaused(obj), "Paused", ""))),
		factSection("Authentication", infraMono("Auth Query", str(obj, "spec", "pgbouncer", "authQuery")),
			refFact("Auth Query Secret", "Secret", "", str(obj, "metadata", "namespace"), str(obj, "spec", "pgbouncer", "authQuerySecret", "name"))),
		factSection("Cluster", pgClusterRef(obj)),
		infraTags("PgBouncer Parameters", pairs(strMap(obj, "spec", "pgbouncer", "parameters"))))
}

// --- Databases, publications, subscriptions and roles ---

// pgAppliedStatus has three answers: an absent field is an object the
// operator has not looked at yet, not one it failed to apply.
func pgAppliedStatus(obj map[string]any) (string, Tone) {
	switch applied, ok := dig(obj, "status", "applied").(bool); {
	case !ok:
		return "Pending", ToneNeutral
	case applied:
		return "Applied", ToneHealthy
	}
	return "Not Applied", ToneUnhealthy
}

func pgAppliedCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(pgAppliedStatus(obj))
	r.cells["cluster"] = plainCell(str(obj, "spec", "cluster", "name"))
	message := str(obj, "status", "message")
	r.cells["message"] = plainCell(message).tipped(message)
	r.cells["target"] = plainCell(str(obj, "spec", "name"))
	r.cells["dbname"] = plainCell(firstNonEmpty(str(obj, "spec", "dbname"), str(obj, "spec", "owner")))
}

func pgAppliedSections(obj map[string]any, details ...Field) []Section {
	state, tone := pgAppliedStatus(obj)
	message := str(obj, "status", "message")
	alert := Section{}
	if tone == ToneUnhealthy && message != "" {
		alert = alertSection(ToneUnhealthy, "Not applied to PostgreSQL", message)
	}
	policy := firstNonEmpty(str(obj, "spec", "databaseReclaimPolicy"), str(obj, "spec", "publicationReclaimPolicy"),
		str(obj, "spec", "subscriptionReclaimPolicy"), str(obj, "spec", "databaseRoleReclaimPolicy"), "retain")
	onDelete := kv("On delete", policy+" — removing this resource leaves PostgreSQL untouched")
	if strings.EqualFold(policy, "delete") {
		onDelete = inkFact("On delete", policy+" — removing this resource drops it from PostgreSQL", ToneDegraded)
	}
	s := factSection("Status", append(append([]Field{toned("Applied", state, tone), pgClusterRef(obj)}, details...), onDelete)...)
	if tone == ToneNeutral {
		s.Note = "The operator has not reported on this yet. It has not failed — it has not been applied."
	}
	if tone != ToneUnhealthy && message != "" {
		s.Lines = []string{message}
	}
	return infraShown(alert, s)
}

func pgDatabaseSections(obj map[string]any, _ time.Time) []Section {
	spec := func(label, key string) Field { return kv(label, val(obj, "spec", key)) }
	return pgAppliedSections(obj, kv("Database", infraDash(obj, "spec", "name")), kv("Owner", infraDash(obj, "spec", "owner")),
		spec("Encoding", "encoding"), spec("Locale", "locale"), spec("Connection Limit", "connectionLimit"),
		kv("Connections", cond(dig(obj, "spec", "allowConnections") == false, "Not allowed", "")),
		kv("Template", cond(dig(obj, "spec", "isTemplate") == true, "Yes", "")))
}

func pgPublicationSections(obj map[string]any, _ time.Time) []Section {
	scope := "-"
	if objects, ok := dig(obj, "spec", "target", "objects").([]any); ok {
		scope = plural(len(objects), "object", "objects")
	}
	if dig(obj, "spec", "target", "allTables") == true {
		scope = "All tables"
	}
	return pgAppliedSections(obj, kv("Publication", infraDash(obj, "spec", "name")), kv("In Database", infraDash(obj, "spec", "dbname")), kv("Publishes", scope))
}

func pgSubscriptionSections(obj map[string]any, _ time.Time) []Section {
	return pgAppliedSections(obj, kv("Subscription", infraDash(obj, "spec", "name")), kv("In Database", infraDash(obj, "spec", "dbname")),
		kv("Subscribes To", infraDash(obj, "spec", "publicationName")), kv("Upstream Cluster", infraDash(obj, "spec", "externalClusterName")))
}

func pgRoleSections(obj map[string]any, _ time.Time) []Section {
	password := refFact("Password Secret", "Secret", "", str(obj, "metadata", "namespace"), str(obj, "spec", "passwordSecret", "name"))
	if dig(obj, "spec", "disablePassword") == true {
		password = kv("Password", "Disabled")
	}
	limit := val(obj, "spec", "connectionLimit")
	certificate := Field{Label: "Client Certificate"}
	if cc, _ := dig(obj, "spec", "clientCertificate").(map[string]any); cc != nil && cc["enabled"] != false {
		certificate.Value = str(obj, "metadata", "name") + "-client-cert · expiry not reported"
		if at := str(obj, "status", "clientCertificate", "expiration"); at != "" {
			certificate.Value = str(obj, "metadata", "name") + "-client-cert · expires " + at
		}
	}
	return pgAppliedSections(obj, kv("Role", infraDash(obj, "spec", "name")), kv("Login", cond(dig(obj, "spec", "login") == true, "Allowed", "Not allowed")),
		kv("Superuser", cond(dig(obj, "spec", "superuser") == true, "Yes", "")), password, kv("Valid Until", str(obj, "spec", "validUntil")),
		kv("Member Of", strings.Join(texts(obj, "spec", "inRoles"), ", ")), kv("Connection Limit", cond(limit != "-1", limit, "")), certificate)
}

// pgDatabaseLive lists what replicates through a database. Publications name
// their database, and the database names nothing.
func pgDatabaseLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	ns := str(obj, "metadata", "namespace")
	st := infraRead(a, d, func(ctx context.Context) (pgLists, error) {
		return a.readPGLists(ctx, ns, "publications", "subscriptions"), nil
	})
	if !st.ok {
		a.overviewSection(c, d, Section{Title: "Replication", Note: "Looking for publications…"})
		return
	}
	a.overviewSection(c, d, pgDatabaseReplication(obj, st.data))
}

func pgDatabaseReplication(obj map[string]any, l pgLists) Section {
	s := Section{Title: "Replication"}
	here := func(o map[string]any) bool {
		return pgOfCluster(str(obj, "spec", "cluster", "name"))(o) && str(obj, "spec", "name") != "" && str(o, "spec", "dbname") == str(obj, "spec", "name")
	}
	g := &Grid{Columns: []string{"Kind", "Name", "State", "Message"}, ToneCol: 2, Links: map[[2]int]Ref{}}
	failed, pending := 0, 0
	for i, kind := range []string{"Publication", "Subscription"} {
		for _, o := range l.where(i, here) {
			state, tone := pgAppliedStatus(o)
			switch tone {
			case ToneHealthy:
				state = []string{"Publishes from here", "Subscribes into here"}[i]
			case ToneUnhealthy:
				failed++
				state = "Declared, but not replicating"
			default:
				pending++
				state = "Not reconciled yet"
			}
			pgObjectRow(g, kind, o, state, tone)
		}
	}
	s.Note = infraLookupNote("what replicates out of this database", len(g.Rows) > 0, l.errs...)
	if s.Note == "" && len(g.Rows) == 0 {
		s.Note = "Nothing publishes from or subscribes to this database."
	}
	switch {
	case failed == 1:
		s.Lines = append(s.Lines, "One exists in Kubernetes and not in PostgreSQL, so no data moves through it. Open it for the operator’s reason.")
	case failed > 1:
		s.Lines = append(s.Lines, fmt.Sprintf("%d exist in Kubernetes and not in PostgreSQL, so no data moves through them. Open one for the operator’s reason.", failed))
	}
	if pending > 0 {
		s.Lines = append(s.Lines, "The operator has not reported on those not reconciled yet. They have not failed.")
	}
	s.Grid = g
	return s
}

// pgDeclaredLive links the PostgreSQL names a publication or a subscription
// gives to the objects that declare them, which are named differently. One
// that resolves to nothing is left as the plain name above.
func pgDeclaredLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	ns := str(obj, "metadata", "namespace")
	st := infraRead(a, d, func(ctx context.Context) (pgLists, error) {
		return a.readPGLists(ctx, ns, "databases", "publications"), nil
	})
	if st.ok {
		a.overviewSection(c, d, pgDeclaredRefs(obj, st.data))
	}
}

func pgDeclaredRefs(obj map[string]any, l pgLists) Section {
	find := func(i int, kind, name string) Field {
		mine := pgOfCluster(str(obj, "spec", "cluster", "name"))
		for _, o := range l.where(i, func(o map[string]any) bool { return name != "" && mine(o) && str(o, "spec", "name") == name }) {
			return refFact(kind, kind, cnpgGroup, str(o, "metadata", "namespace"), str(o, "metadata", "name"))
		}
		return Field{Label: kind}
	}
	return factSection("Declared By", find(0, "Database", str(obj, "spec", "dbname")), find(1, "Publication", str(obj, "spec", "publicationName")))
}

// --- Image catalogs ---

type pgCatalogImage struct {
	major int64
	image string
}

func pgCatalogImages(obj map[string]any) []pgCatalogImage {
	var out []pgCatalogImage
	for _, e := range list(obj, "spec", "images") {
		if image := str(e, "image"); image != "" {
			out = append(out, pgCatalogImage{n64(e, "major"), image})
		}
	}
	slices.SortStableFunc(out, func(a, b pgCatalogImage) int { return int(a.major - b.major) })
	return out
}

func pgCatalogCells(obj map[string]any, r *Row, _ time.Time) {
	images := pgCatalogImages(obj)
	var majors []string
	for _, i := range images {
		majors = append(majors, fmt.Sprint(i.major))
	}
	r.cells["majors"] = plainCell(orDefault(strings.Join(majors, ", "), "none"))
	r.cells["images"] = numCell(int64(len(images)))
}

func pgCatalogSections(obj map[string]any, _ time.Time) []Section {
	var rows [][]string
	for _, i := range pgCatalogImages(obj) {
		rows = append(rows, []string{fmt.Sprintf("PostgreSQL %d", i.major), i.image})
	}
	s := infraGrid(fmt.Sprintf("Images (%d)", len(rows)), []string{"Version", "Image"}, rows)
	if len(rows) == 0 {
		s = Section{Title: "Images (0)", Note: "No images are pinned. A cluster pointing at this catalog cannot resolve an image and will not start."}
	}
	return []Section{s}
}

type pgCatalogUsers struct {
	Clusters []struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Major     *int64 `json:"major"`
		Image     string `json:"image"`
	} `json:"clusters"`
}

func pgCatalogLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	st := infraRead(a, d, func(ctx context.Context) (pgCatalogUsers, error) {
		path := "/cnpg/clusterimagecatalogs/"
		if ns := str(obj, "metadata", "namespace"); ns != "" {
			path = "/cnpg/imagecatalogs/" + url.PathEscape(ns) + "/"
		}
		var out pgCatalogUsers
		err := a.client.do(ctx, http.MethodGet, path+url.PathEscape(str(obj, "metadata", "name"))+"/clusters", nil, &out)
		return out, err
	})
	s := Section{Title: "Used By", Note: "Looking for clusters…"}
	if st.ok {
		s = pgCatalogUsedBy(obj, st.data)
	} else if st.err != nil {
		s.Note = infraLookupNote("which clusters use this catalog", false, st.err)
	}
	a.overviewSection(c, d, s)
}

func pgCatalogUsedBy(obj map[string]any, users pgCatalogUsers) Section {
	s := Section{Title: "Used By"}
	if len(users.Clusters) == 0 {
		s.Note = "No cluster in view is pinned to this catalog. Clusters in namespaces you cannot read are not covered by this check."
		if str(obj, "metadata", "namespace") != "" {
			s.Note = "No cluster in this namespace is pinned to this catalog. Changing it affects nothing here today."
		}
		return s
	}
	listed := map[int64]bool{}
	for _, i := range pgCatalogImages(obj) {
		listed[i.major] = true
	}
	g := &Grid{Columns: []string{"Cluster", "Asks for", "Running now"}, ToneCol: 1, Links: map[[2]int]Ref{}}
	unmet := ""
	count := 0
	for i, u := range users.Clusters {
		asks, tone := "No version", ToneNeutral
		if u.Major != nil {
			asks = fmt.Sprintf("PostgreSQL %d", *u.Major)
		}
		if u.Major == nil || !listed[*u.Major] {
			count++
			tone = ToneDegraded
			unmet = "These clusters ask for a major version this catalog does not list. Whatever image they are running now, the next time they have to resolve one they will fail."
			if u.Major != nil && count == 1 {
				unmet = fmt.Sprintf("%s asks for %s, which this catalog does not list. Whatever image it is running now, the next time it has to resolve one it will fail.", u.Name, asks)
			}
		}
		g.Rows = append(g.Rows, []string{u.Name, asks, orDefault(u.Image, "-")})
		g.Tones = append(g.Tones, tone)
		g.Links[[2]int{i, 0}] = Ref{Kind: "Cluster", Group: cnpgGroup, Namespace: u.Namespace, Name: u.Name}
	}
	if unmet != "" {
		s.Lines = []string{unmet}
	}
	s.Grid = g
	return s
}

// --- Object stores ---

type pgWindow struct {
	server, first, success, failure string
	// failing is a failure after the last success, or with none at all.
	failing bool
}

func pgWindows(obj map[string]any) []pgWindow {
	raw, _ := dig(obj, "status", "serverRecoveryWindow").(map[string]any)
	var out []pgWindow
	for server, v := range raw {
		w, _ := v.(map[string]any)
		x := pgWindow{server: server, first: str(w, "firstRecoverabilityPoint"), success: str(w, "lastSuccessfulBackupTime"), failure: str(w, "lastFailedBackupTime")}
		x.failing = x.failure != "" && (x.success == "" || parseTime(x.failure).After(parseTime(x.success)))
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b pgWindow) int { return strings.Compare(a.server, b.server) })
	return out
}

func pgStoreStatus(obj map[string]any) (string, Tone) {
	windows := pgWindows(obj)
	switch {
	case len(windows) == 0:
		return "No backup recorded", ToneNeutral
	case slices.ContainsFunc(windows, func(w pgWindow) bool { return w.failing }):
		return "Backups Failing", ToneUnhealthy
	case !slices.ContainsFunc(windows, func(w pgWindow) bool { return w.first != "" || w.success != "" }):
		return "Recovery point not reported", ToneNeutral
	}
	return "Recoverable", ToneHealthy
}

func pgStoreCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(pgStoreStatus(obj))
	path := str(obj, "spec", "configuration", "destinationPath")
	r.cells["destination"] = plainCell(path).tipped(path)
	r.cells["retention"] = plainCell(str(obj, "spec", "retentionPolicy"))
	windows := pgWindows(obj)
	failing := 0
	for _, w := range windows {
		if w.failing {
			failing++
		}
	}
	switch {
	case len(windows) == 0:
		r.cells["servers"] = inked("none", inkDim)
	case failing > 0:
		r.cells["servers"] = plainCell(fmt.Sprintf("%d (%d failing)", len(windows), failing)).sortNum(float64(len(windows)))
	default:
		r.cells["servers"] = numCell(int64(len(windows)))
	}
}

// pgStoreProvider is the cloud and the Secret the credentials point at; only
// the Secret's name, never what is in it.
func pgStoreProvider(obj map[string]any) (provider, secret string) {
	for _, p := range []struct {
		key, label string
		refs       []string
	}{
		{"s3Credentials", "S3", []string{"accessKeyId"}},
		{"azureCredentials", "Azure Blob Storage", []string{"storageAccount", "connectionString"}},
		{"googleCredentials", "Google Cloud Storage", []string{"applicationCredentials"}},
	} {
		creds, _ := dig(obj, "spec", "configuration", p.key).(map[string]any)
		if creds == nil {
			continue
		}
		for _, ref := range p.refs {
			secret = firstNonEmpty(secret, str(creds, ref, "name"))
		}
		return p.label, secret
	}
	return "", ""
}

func pgStoreSections(obj map[string]any, _ time.Time) []Section {
	at := func(path ...string) string { return val(obj, append([]string{"spec", "configuration"}, path...)...) }
	provider, secret := pgStoreProvider(obj)
	ca := at("endpointCA", "name")
	if key := at("endpointCA", "key"); key != "" {
		ca = cond(ca != "", ca+" · "+key, key)
	}
	checkpoint := Field{Label: "Immediate Checkpoint"}
	if v, ok := dig(obj, "spec", "configuration", "data", "immediateCheckpoint").(bool); ok {
		checkpoint.Value = yesNo(v)
	}
	return []Section{
		factSection("Destination", infraMono("Path", orDefault(at("destinationPath"), "-")), infraMono("Endpoint", at("endpointURL")), kv("Endpoint CA", ca),
			kv("Provider", provider), refFact("Credentials", "Secret", "", str(obj, "metadata", "namespace"), secret), kv("Server Name", at("serverName")),
			kv("Retention", str(obj, "spec", "retentionPolicy"))),
		factSection("Backup Settings", kv("WAL Compression", at("wal", "compression")), kv("WAL Encryption", at("wal", "encryption")),
			kv("WAL Max Parallel", at("wal", "maxParallel")), kv("Data Compression", at("data", "compression")), kv("Data Encryption", at("data", "encryption")),
			kv("Data Jobs", at("data", "jobs")), checkpoint)}
}

func pgStoreLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	ns := str(obj, "metadata", "namespace")
	st := infraRead(a, d, func(ctx context.Context) ([]map[string]any, error) {
		l, err := a.client.ListResources(ctx, "clusters", cnpgGroup, []string{ns})
		return l.Items, err
	})
	var users []pgStoreUser
	known := st.ok && st.err == nil
	if known {
		users = pgStoreUsers(obj, st.data)
	}
	for _, s := range pgStoreWindows(obj, users, time.Now()) {
		a.overviewSection(c, d, s)
	}
	used := Section{Title: "Used By", Note: "Looking for clusters…"}
	switch {
	case known:
		used = pgStoreUsedBy(obj, users)
	case st.err != nil:
		used.Note = infraLookupNote("which clusters use this store", false, st.err)
	}
	a.overviewSection(c, d, used)
}

type pgStoreUser struct {
	cluster, server string
	// stalled is a cluster that stopped archiving WAL. The store keeps the
	// last good backup and cannot see that its window no longer advances.
	stalled bool
}

// pgStoreUsers are the clusters that archive here through the plugin. The
// archive's name is the cluster's unless the plugin sets another.
func pgStoreUsers(store map[string]any, clusters []map[string]any) []pgStoreUser {
	var out []pgStoreUser
	for _, cl := range clusters {
		plugin, ok := cnpgrules.ParseBackupDeclaration(pgCluster(cl)).BarmanPlugin()
		if !ok || plugin.ObjectStore == "" || plugin.ObjectStore != str(store, "metadata", "name") {
			continue
		}
		out = append(out, pgStoreUser{str(cl, "metadata", "name"), plugin.ServerName, str(conditionOf(cl, "ContinuousArchiving"), "status") == "False"})
	}
	return out
}

func pgStoreWindows(obj map[string]any, users []pgStoreUser, now time.Time) []Section {
	byServer := map[string]pgStoreUser{}
	for _, u := range users {
		byServer[u.server] = u
	}
	ns := str(obj, "metadata", "namespace")
	retention := str(obj, "spec", "retentionPolicy")
	s := Section{Title: "Recovery Window"}
	var failing, never, stopped []string
	for _, w := range pgWindows(obj) {
		user, linked := byServer[w.server]
		card := Card{Title: w.server, Badge: "No backup recorded"}
		if linked {
			card.Ref = &Ref{Kind: "Cluster", Group: cnpgGroup, Namespace: ns, Name: user.cluster}
		}
		switch {
		case w.failing:
			card.Badge, card.Tone = "Backups failing", ToneDegraded
		case user.stalled:
			card.Badge, card.Tone = "Not advancing", ToneDegraded
		case w.success != "":
			card.Badge, card.Tone = "Recoverable", ToneHealthy
		}
		if user.stalled {
			card.Lines = append(card.Lines, "WAL archiving has stopped on the cluster behind this server, so the times here are the last ones recorded rather than a window still advancing.")
		}
		success := kv("Last Successful Backup", "none recorded")
		if w.success != "" {
			success = pgRecovery("Last Successful Backup", w.success, now)
		}
		card.Fields = nonEmpty(pgRecovery("Restorable From", w.first, now), success, pgRecovery("Last Failed Attempt", w.failure, now), kv("Retention", retention))
		if w.failing {
			failing = append(failing, w.server)
			if user.stalled {
				stopped = append(stopped, w.server)
			}
			if w.success == "" {
				never = append(never, w.server)
				card.Lines = append(card.Lines, "No successful backup is recorded for this server, so recoverability is not established.")
			} else {
				card.Lines = append(card.Lines, "A backup failure is recorded after the last recorded success. Restoring from that success replays the WAL archived since, which takes longer the longer this lasts.")
			}
		}
		s.Cards = append(s.Cards, card)
	}
	if len(s.Cards) == 0 {
		s.Note = "No server has recorded a backup in this store's status, so recoverability is not established."
	}
	alert := Section{}
	if len(failing) > 0 {
		text := "A base backup failure is recorded after the last recorded success. While WAL archiving works, recovery from that backup can still replay archived WAL written since."
		switch {
		case len(never) > 0:
			text = "No successful base backup is recorded for " + strings.Join(never, ", ") + ", so recoverability is not established."
		case len(stopped) > 0:
			text = "A base backup failure is recorded after the last recorded success, and WAL archiving has stopped for " + strings.Join(stopped, ", ") +
				": nothing written since the last archived WAL can be recovered."
		}
		alert = alertSection(ToneUnhealthy, "Backups failing for "+cond(len(failing) == 1, failing[0], fmt.Sprintf("%d servers", len(failing))), text)
	}
	return infraShown(alert, s)
}

func pgStoreUsedBy(obj map[string]any, users []pgStoreUser) Section {
	s := Section{Title: "Used By"}
	if len(users) == 0 {
		s.Note = "No cluster in this namespace backs up to this store."
	} else {
		s.Note = "Archiving here through the plugin"
	}
	traced := map[string]bool{}
	for _, u := range users {
		traced[u.server] = true
		s.Fields = append(s.Fields, refFact("Cluster", "Cluster", cnpgGroup, str(obj, "metadata", "namespace"), u.cluster))
	}
	var unlisted []string
	for _, w := range pgWindows(obj) {
		if !traced[w.server] {
			unlisted = append(unlisted, w.server)
		}
	}
	if n := len(unlisted); n > 0 {
		// Two causes end here and cannot be told apart, so both are named.
		s.Lines = []string{fmt.Sprintf("%s %s data here but %s not listed above. This finds clusters through the barman-cloud plugin, so an archive written by a cluster on the older in-tree backup settings — or under a server name it has since changed — is not traced back to one.",
			strings.Join(unlisted, ", "), cond(n == 1, "has", "have"), cond(n == 1, "is", "are"))}
	}
	return s
}
