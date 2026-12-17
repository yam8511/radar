package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
	"github.com/skyhook-io/radar/pkg/topology"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The CloudNativePG workspace: the fleet of Clusters with each one's health,
// backups and problems, as the web Clusters view reads them. Every value is
// something the cluster reports; what it does not report reads unknown,
// never zero or healthy (docs/cnpg.md, "The certainty contract").

const (
	pageCNPG       = "page:cnpg"
	cnpgGroup      = "postgresql.cnpg.io"
	cnpgStoreGroup = "barmancloud.cnpg.io"
)

const (
	cnpgTabClusters     = "Clusters"
	cnpgTabBackups      = "Backups"
	cnpgTabDeclarations = "Declarations"
	cnpgTabPooling      = "Pooling"
	cnpgTabOperator     = "Operator"
)

// cnpgWorkspace is GET /api/cnpg/workspace with its objects decoded.
type cnpgWorkspace struct {
	Coverage         map[string]integration.KindCoverage `json:"coverage"`
	Objects          map[string][]map[string]any         `json:"objects"`
	Issues           []cnpgsvc.CNPGWorkspaceIssue        `json:"issues"`
	Audit            []cnpgsvc.CNPGWorkspaceAuditFinding `json:"audit"`
	BackupsOmitted   int                                 `json:"backupsOmitted"`
	ScheduleReadings map[string]string                   `json:"scheduleReadings"`
	JobPods          []map[string]any                    `json:"jobPods"`
	JobCoverage      *integration.KindCoverage           `json:"jobCoverage"`
	Installed        bool                                `json:"installed"`
	// ManagedBy is keyed "Kind/namespace/name".
	ManagedBy map[string]topology.ResourceRef `json:"managedBy"`
}

func (c *Client) CNPGWorkspace(ctx context.Context, namespaces []string) (cnpgWorkspace, error) {
	var out cnpgWorkspace
	err := c.do(ctx, http.MethodGet, "/cnpg/workspace", nsQuery(namespaces), &out)
	return out, err
}

func (w cnpgWorkspace) list(key string) []*unstructured.Unstructured {
	raw := w.Objects[key]
	out := make([]*unstructured.Unstructured, 0, len(raw))
	for _, o := range raw {
		out = append(out, &unstructured.Unstructured{Object: o})
	}
	return out
}

func (w cnpgWorkspace) coverage(key string) integration.KindCoverage {
	if c, ok := w.Coverage[key]; ok {
		return c
	}
	return integration.KindCoverage{State: integration.KindCoverageUncached}
}

// readable says a kind's objects were read in namespace.
func readable(cov integration.KindCoverage, namespace string) bool {
	switch cov.State {
	case integration.KindCoverageFull:
		return true
	case integration.KindCoveragePartial:
		if namespace == "" {
			return false
		}
		if cov.AllowedNamespaces != nil {
			return slices.Contains(cov.AllowedNamespaces, namespace)
		}
		if cov.DeniedNamespaces != nil || cov.UncachedNamespaces != nil {
			return !slices.Contains(cov.DeniedNamespaces, namespace) && !slices.Contains(cov.UncachedNamespaces, namespace)
		}
	}
	return false
}

// coverageGap says why a kind was not read, never calling a namespace Radar
// does not cache "no access".
func coverageGap(cov integration.KindCoverage, what, namespace string) string {
	if namespace != "" && slices.Contains(cov.DeniedNamespaces, namespace) {
		return "No access to " + what
	}
	if namespace != "" && slices.Contains(cov.UncachedNamespaces, namespace) {
		return "Radar does not cache " + what + " in " + namespace
	}
	switch cov.State {
	case integration.KindCoverageDenied:
		return "No access to " + what
	case integration.KindCoveragePartial:
		if namespace != "" {
			return what + " not read in " + namespace
		}
		return what + " not read"
	case integration.KindCoverageUncached:
		return "Radar does not cache " + what
	case integration.KindCoverageSyncing:
		return "Loading…"
	case integration.KindCoverageError:
		return "Could not read " + what
	}
	return "Not installed"
}

type cnpgView struct {
	cnpgSource

	tab       string
	attention bool
	posture   string
	query     string
	screens   cnpgScreenState
}

func newCNPGView() *cnpgView {
	return &cnpgView{tab: cnpgTabClusters}
}

func (a *App) cnpgInstalled() bool {
	_, ok := a.catalog.ForRef("Cluster", cnpgGroup)
	return ok
}

// fact is one reading with where it came from; Tone says how it reads.
type fact struct {
	Text   string
	Tone   Tone
	At     time.Time
	Source string
	Detail string
	// Unknown: the value could not be established; it is never shown as fine.
	Unknown bool
}

type cnpgSeverity int

const (
	cnpgCritical cnpgSeverity = iota
	cnpgWarning
	cnpgPosture
)

type cnpgProblem struct {
	ID       string
	Severity cnpgSeverity
	Category string
	Title    string
	Detail   string
	Subject  veleroRef
	Also     []string
	Reason   string
	Job      string
	Rollup   bool

	// Short is the title where room is scarce.
	Short string
	// Source is one of the cnpgFrom values.
	Source string
	// Instance is the instance a Cluster-level problem is about, and Slot its
	// replication slot.
	Instance, Slot string
	// MeasuredBy and SourceDetail say how a measurement was made; Unverified
	// when it matched by name rather than by UID.
	MeasuredBy, SourceDetail string
	Unverified               bool
	// Origin is where an issue's evidence comes from, OriginDetail the exact
	// field or condition.
	Origin, OriginDetail string
}

const (
	cnpgFromIssue       = "issue"
	cnpgFromAudit       = "audit"
	cnpgFromMeasurement = "measurement"
)

type cnpgInstance struct {
	Name  string
	Role  string
	Ready *bool
	Node  string
}

type cnpgFleetRow struct {
	Namespace, Name string
	Cluster         *unstructured.Unstructured
	Status          fact
	Ready, Desired  *int64
	PodReady        *[2]int
	Contradicted    bool
	PrimaryConflict string
	Pods            []cnpgInstance
	Hibernated      bool
	ReplicaSource   string
	Replica         bool // it follows an external cluster
	ManagedBy       *topology.ResourceRef
	PGVersion       string
	Replication     fact
	Schedule        fact
	Destination     fact
	LastBackup      fact
	WAL             fact
	Window          fact
	Validation      fact
	Protection      fact
	Declarations    fact
	Poolers         []string
	PoolersKnown    bool
	Problems        []cnpgProblem
	Checks          map[string]bool
	Attention       bool
	Categories      map[string]bool // of the problems that need attention
	Disk, Growth    *fact           // nil when not read
}

type cnpgFleet struct {
	Rows       []cnpgFleetRow
	Attention  int
	Incomplete []string
	Posture    map[string]int
	Counts     map[string]int // clusters with a problem, by category
}

var cnpgWorkspaceKeys = []string{"clusters", "pods", "backups", "scheduledBackups", "poolers", "databases", "publications", "subscriptions", "databaseRoles", "imageCatalogs", "clusterImageCatalogs", "objectStores"}

var cnpgPostureChecks = []struct{ Filter, Check, Label string }{
	{"none", "cnpgNoBackupDestination", "No backup destination"},
	{"nowal", "cnpgNoWALArchiving", "No WAL archiving"},
	{"single", "cnpgSingleInstance", "Single instance"},
	{"intree", "cnpgInTreeBackupDeprecated", "In-tree backup"},
}

var cnpgAuditTitles = map[string][2]string{
	"cnpgNoDeclarativeBackup":    {"No declarative backup schedule", "protection"},
	"cnpgNoBackupDestination":    {"No backup destination", "protection"},
	"cnpgNoWALArchiving":         {"No WAL archiving", "protection"},
	"cnpgSingleInstance":         {"Single instance", "availability"},
	"cnpgInTreeBackupDeprecated": {"Deprecated in-tree Barman backup", "declarations"},
}

// Cluster phases, as CloudNativePG writes them (api/v1/cluster_types.go);
// matched on equality, so a phase a newer CNPG adds passes through verbatim.
var (
	cnpgPhaseHealthy  = "Cluster in healthy state"
	cnpgPhaseFailing  = "Failing over"
	cnpgPhaseTerminal = map[string]string{
		"Cluster is unrecoverable and needs manual intervention":                                  "Unrecoverable",
		"Invalid cluster definition":                                                              "Invalid Spec",
		"Unable to create required cluster objects":                                               "Setup Failed",
		"Cluster has incomplete or invalid image catalog":                                         "Image Catalog Error",
		"Cluster cannot proceed to reconciliation due to an unknown plugin being required":        "Unknown Plugin",
		"Cluster cannot proceed to reconciliation due to an error while interacting with plugins": "Plugin Error",
		"Cluster cannot execute instance online upgrade due to missing architecture binary":       "Arch Binary Missing",
	}
	cnpgPhaseTransient = map[string]string{
		"Setting up primary":                                       "Setting Up Primary",
		"Creating a new replica":                                   "Creating Replica",
		"Switchover in progress":                                   "Switchover",
		"Upgrading cluster":                                        "Upgrading",
		"Upgrading Postgres major version":                         "Major Upgrade",
		"Online upgrade in progress":                               "Online Upgrade",
		"Applying configuration":                                   "Configuring",
		"Primary instance is being restarted in-place":             "Restarting Primary",
		"Primary instance is being restarted without a switchover": "Restarting Primary",
		"Promoting to primary cluster":                             "Promoting",
		"Waiting for the instances to become active":               "Starting Instances",
		"Cluster upgrade delayed":                                  "Upgrade Delayed",
		"Waiting for user action":                                  "Needs Action",
	}
)

// cnpgDownGrace matches the Issues engine: a was-up cluster whose Ready only
// just went False is likely one instance bouncing.
const cnpgDownGrace = 5 * time.Minute

func cnpgCondition(cluster *unstructured.Unstructured, typ string) map[string]any {
	conds, _, _ := unstructured.NestedSlice(cluster.Object, "status", "conditions")
	for _, raw := range conds {
		if c, ok := raw.(map[string]any); ok && c["type"] == typ {
			return c
		}
	}
	return nil
}

func cnpgFencedAll(cluster *unstructured.Unstructured) bool {
	raw := cluster.GetAnnotations()["cnpg.io/fencedInstances"]
	var names []string
	return raw != "" && json.Unmarshal([]byte(raw), &names) == nil && slices.Contains(names, "*")
}

// cnpgAvailability is "hibernated", "fenced" or "down" for a zero-ready
// cluster, and "" otherwise. CNPG omits readyInstances when it is 0, so any
// other status the operator wrote is what makes the absence a real zero.
func cnpgAvailability(cluster *unstructured.Unstructured, now time.Time) string {
	obj := cluster.Object
	desired, _ := num(obj, "spec", "instances")
	ready, _ := num(obj, "status", "readyInstances")
	conds, _, _ := unstructured.NestedSlice(obj, "status", "conditions")
	reported := str(obj, "status", "phase") != "" || str(obj, "status", "currentPrimary") != "" || len(conds) > 0
	if desired <= 0 || ready > 0 || !reported {
		return ""
	}
	if cluster.GetAnnotations()["cnpg.io/hibernation"] == "on" {
		return "hibernated"
	}
	if cnpgFencedAll(cluster) {
		return "fenced"
	}
	if str(obj, "status", "currentPrimary") == "" {
		return ""
	}
	if c := cnpgCondition(cluster, "Ready"); c != nil && c["status"] == "False" {
		if at := parseTime(fmt.Sprint(c["lastTransitionTime"])); !at.IsZero() && now.Sub(at) < cnpgDownGrace {
			return ""
		}
	}
	return "down"
}

// cnpgClusterStatus is the Cluster's state, in the web badge's order:
// terminal phases outrank instance counts, availability outranks every other
// phase, and a WAL archiving failure shows even with every instance ready.
func cnpgClusterStatus(cluster *unstructured.Unstructured, now time.Time) fact {
	obj := cluster.Object
	phase := str(obj, "status", "phase")
	if label, ok := cnpgPhaseTerminal[phase]; ok {
		return fact{Text: label, Tone: ToneUnhealthy, Detail: phase}
	}
	switch cnpgAvailability(cluster, now) {
	case "hibernated":
		return fact{Text: "Hibernated"}
	case "fenced":
		return fact{Text: "Fenced"}
	case "down":
		return fact{Text: "Not Ready", Tone: ToneUnhealthy}
	}
	if phase == cnpgPhaseFailing {
		return fact{Text: "Failing Over", Tone: ToneUnhealthy}
	}
	if c := cnpgCondition(cluster, "ContinuousArchiving"); c != nil && c["status"] == "False" {
		return fact{Text: "WAL Archiving Failing", Tone: ToneUnhealthy, Detail: str(c, "message")}
	}
	if label, ok := cnpgPhaseTransient[phase]; ok {
		return fact{Text: label, Tone: ToneDegraded, Detail: phase}
	}
	desired, _ := num(obj, "spec", "instances")
	ready, readyKnown := num(obj, "status", "readyInstances")
	if desired > 0 && readyKnown && ready < desired {
		return fact{Text: "Degraded", Tone: ToneDegraded}
	}
	if c := cnpgCondition(cluster, "LastBackupSucceeded"); c != nil && c["status"] == "False" && c["reason"] != "BackupStarted" {
		return fact{Text: "Backup Failed", Tone: ToneDegraded}
	}
	if phase == cnpgPhaseHealthy {
		return fact{Text: "Healthy", Tone: ToneHealthy}
	}
	readyCond := cnpgCondition(cluster, "Ready")
	if phase != "" {
		if readyCond != nil && readyCond["status"] == "False" {
			return fact{Text: phase, Tone: ToneUnhealthy}
		}
		return fact{Text: phase, Unknown: true}
	}
	if readyCond != nil && readyCond["status"] == "True" {
		return fact{Text: "Ready", Tone: ToneHealthy}
	}
	if readyCond != nil && readyCond["status"] == "False" {
		return fact{Text: orDefault(fmt.Sprint(readyCond["reason"]), "Not Ready"), Tone: ToneUnhealthy}
	}
	return fact{Text: "Unknown", Unknown: true}
}

func specCluster(o *unstructured.Unstructured) string {
	return str(o.Object, "spec", "cluster", "name")
}

func cnpgPodRole(pod *unstructured.Unstructured, cluster *unstructured.Unstructured) string {
	labels := pod.GetLabels()
	role := labels["cnpg.io/instanceRole"]
	if role == "" {
		role = labels["role"]
	}
	switch role {
	case "primary", "replica":
		return role
	}
	if p := str(cluster.Object, "status", "currentPrimary"); p != "" && pod.GetName() == p {
		return "primary"
	}
	return "unknown"
}

func podReadyCondition(pod *unstructured.Unstructured) *bool {
	conds, _, _ := unstructured.NestedSlice(pod.Object, "status", "conditions")
	for _, raw := range conds {
		if c, ok := raw.(map[string]any); ok && c["type"] == "Ready" {
			r := c["status"] == "True"
			return &r
		}
	}
	return nil
}

func backupStarted(b *unstructured.Unstructured) time.Time {
	if t := parseTime(str(b.Object, "status", "startedAt")); !t.IsZero() {
		return t
	}
	return b.GetCreationTimestamp().Time
}

func backupEnded(b *unstructured.Unstructured) time.Time {
	if t := parseTime(str(b.Object, "status", "stoppedAt")); !t.IsZero() {
		return t
	}
	return backupStarted(b)
}

// targetClusterOf is the live Cluster an object names in spec.cluster; a
// Backup must also belong to its current incarnation.
func targetClusterOf(o *unstructured.Unstructured, clusters []*unstructured.Unstructured) *unstructured.Unstructured {
	name := specCluster(o)
	if name == "" {
		return nil
	}
	for _, c := range clusters {
		if c.GetNamespace() == o.GetNamespace() && c.GetName() == name {
			if o.GetKind() == "Backup" && !cnpgrules.BackupMatchesCluster(o, c) {
				return nil
			}
			return c
		}
	}
	return nil
}

// cnpgScheduledBackupOf names the schedule that made a Backup: its owner
// reference when the schedule sets one, else the label the operator always sets.
func cnpgScheduledBackupOf(b *unstructured.Unstructured) string {
	for _, r := range b.GetOwnerReferences() {
		if r.Kind == "ScheduledBackup" && strings.HasPrefix(r.APIVersion, cnpgGroup+"/") {
			return r.Name
		}
	}
	return b.GetLabels()["cnpg.io/scheduled-backup"]
}

func scheduleBlocker(s *unstructured.Unstructured, clusters []*unstructured.Unstructured) string {
	c := targetClusterOf(s, clusters)
	if c == nil {
		return ""
	}
	b := cnpgrules.ParseBackupDeclaration(c).DestinationBlocker(str(s.Object, "spec", "method"), str(s.Object, "spec", "pluginConfiguration", "name"))
	if b == nil {
		return ""
	}
	if b.Code == "no_destination" {
		return "No backup destination"
	}
	return "No " + b.Method + " destination"
}

func scheduleFactFor(cluster *unstructured.Unstructured, w cnpgWorkspace, clusters, backups []*unstructured.Unstructured) fact {
	ns := cluster.GetNamespace()
	cov := w.coverage("scheduledBackups")
	if !readable(cov, ns) {
		return fact{Text: coverageGap(cov, "ScheduledBackups", ns), Unknown: true}
	}
	var mine, active []*unstructured.Unstructured
	for _, s := range w.list("scheduledBackups") {
		if s.GetNamespace() == ns && specCluster(s) == cluster.GetName() {
			mine = append(mine, s)
			if suspended, _ := dig(s.Object, "spec", "suspend").(bool); !suspended {
				active = append(active, s)
			}
		}
	}
	if len(mine) == 0 {
		return fact{Text: "No declarative schedule"}
	}
	if len(active) == 0 {
		return fact{Text: map[bool]string{true: "Schedule suspended", false: "All schedules suspended"}[len(mine) == 1], Tone: ToneDegraded}
	}
	var blockers []string
	ran := false
	for _, s := range active {
		if b := scheduleBlocker(s, clusters); b != "" && !slices.Contains(blockers, b) {
			blockers = append(blockers, b)
		}
		if str(s.Object, "status", "lastScheduleTime") != "" {
			ran = true
		}
		for _, b := range backups {
			if b.GetNamespace() == ns && cnpgScheduledBackupOf(b) == s.GetName() {
				ran = true
			}
		}
	}
	parts := []string{fmt.Sprintf("%d enabled schedules", len(active))}
	cadence := ""
	if len(active) == 1 {
		parts[0] = "Enabled"
		cadence = orDefault(w.ScheduleReadings[ns+"/"+active[0].GetName()], str(active[0].Object, "spec", "schedule"))
	}
	if (len(blockers) > 0 || ran) && cadence != "" {
		parts = append(parts, cadence)
	}
	tone := ToneNeutral
	if len(blockers) > 0 {
		for i, b := range blockers {
			blockers[i] = strings.ToLower(b[:1]) + b[1:]
		}
		parts = append(parts, "blocked: "+strings.Join(blockers, ", "))
		tone = ToneDegraded
	} else if !ran {
		parts = append(parts, "not run yet")
	}
	return fact{Text: strings.Join(parts, " · "), Tone: tone}
}

func destinationFactFor(d cnpgrules.BackupDeclaration) (fact, string) {
	if p, ok := d.BarmanPlugin(); ok && p.ObjectStore != "" {
		return fact{Text: "ObjectStore " + p.ObjectStore}, "plugin"
	}
	if d.InTreeDestination != "" {
		return fact{Text: d.InTreeDestination}, "barmanObjectStore"
	}
	if d.SnapshotsConfigured {
		return fact{Text: "Volume snapshots"}, "volumeSnapshot"
	}
	return fact{Text: "No destination configured"}, "none"
}

const cnpgNoWALDestination = "Not archived: no destination configured"

func walFactFor(cluster *unstructured.Unstructured, d cnpgrules.BackupDeclaration) fact {
	c := cnpgCondition(cluster, "ContinuousArchiving")
	configured := d.InTreeDestination != ""
	for _, p := range d.Plugins {
		configured = configured || p.Enabled
	}
	if c != nil && c["status"] == "False" && configured {
		f := fact{Text: "Failing", Tone: ToneUnhealthy, Source: "ContinuousArchiving condition", At: parseTime(fmt.Sprint(c["lastTransitionTime"]))}
		if m, _ := c["message"].(string); m != "" {
			f.Detail = m
		}
		return f
	}
	barman, _ := d.BarmanPlugin()
	destinationKnown := barman.ObjectStore != "" || d.InTreeDestination != ""
	customArchiver := false
	for _, p := range d.Plugins {
		customArchiver = customArchiver || (p.Enabled && p.WALArchiver && p.Name != cnpgrules.BarmanPluginName)
	}
	if !destinationKnown && d.WALArchiverUnknown() {
		return fact{Text: "Not assessed", Unknown: true, Detail: "A plugin that may archive WAL is enabled but not marked isWALArchiver; whether it keeps WAL is not assessed here."}
	}
	if !destinationKnown && !customArchiver {
		detail := "WAL is not archived to recovery storage, so point-in-time recovery is unavailable."
		if c != nil && c["status"] == "True" {
			detail += " CloudNativePG still reports archiving as working because, with no destination, it accepts each WAL file without keeping it."
		}
		return fact{Text: cnpgNoWALDestination, Detail: detail}
	}
	if c == nil {
		return fact{Text: "Not reported", Unknown: true}
	}
	if c["status"] == "True" {
		return fact{Text: "CNPG reports archiving", Tone: ToneHealthy, At: parseTime(fmt.Sprint(c["lastTransitionTime"]))}
	}
	return fact{Text: "Unknown", Unknown: true}
}

// recoveryWindowFor reads the ObjectStore the Cluster archives to: the
// earliest recoverable point and the newest success it records for the
// Cluster's server name.
func recoveryWindowFor(cluster *unstructured.Unstructured, d cnpgrules.BackupDeclaration, stores []*unstructured.Unstructured) (from, lastSuccess time.Time, store string, found bool) {
	p, ok := d.BarmanPlugin()
	if !ok || p.ObjectStore == "" {
		return
	}
	for _, s := range stores {
		if s.GetNamespace() != cluster.GetNamespace() || s.GetName() != p.ObjectStore {
			continue
		}
		w, _ := dig(s.Object, "status", "serverRecoveryWindow", p.ServerName).(map[string]any)
		return parseTime(str(w, "firstRecoverabilityPoint")), parseTime(str(w, "lastSuccessfulBackupTime")), s.GetName(), true
	}
	return
}

func lastBackupFactFor(cluster *unstructured.Unstructured, w cnpgWorkspace, backups []*unstructured.Unstructured, d cnpgrules.BackupDeclaration, storeSuccess time.Time, store string, storesGap string) fact {
	ns := cluster.GetNamespace()
	type cand struct {
		at     time.Time
		source string
	}
	var cands []cand
	cov := w.coverage("backups")
	if readable(cov, ns) {
		var newest *unstructured.Unstructured
		for _, b := range backups {
			if str(b.Object, "status", "phase") == "completed" && cnpgrules.BackupMatchesCluster(b, cluster) && (newest == nil || backupEnded(b).After(backupEnded(newest))) {
				newest = b
			}
		}
		if newest != nil {
			cands = append(cands, cand{backupEnded(newest), "Backup " + newest.GetName()})
		}
	}
	if !storeSuccess.IsZero() {
		cands = append(cands, cand{storeSuccess, "ObjectStore " + store + " status"})
	}
	if _, plugin := d.BarmanPlugin(); !plugin {
		if t := parseTime(str(cluster.Object, "status", "lastSuccessfulBackup")); !t.IsZero() {
			cands = append(cands, cand{t, "Cluster status"})
		}
	}
	created := cluster.GetCreationTimestamp().Time
	var best *cand
	for i := range cands {
		if !created.IsZero() && cands[i].at.Before(created) {
			continue
		}
		if best == nil || cands[i].at.After(best.at) {
			best = &cands[i]
		}
	}
	if best == nil {
		if !readable(cov, ns) {
			return fact{Text: coverageGap(cov, "Backups", ns), Unknown: true}
		}
		if storesGap != "" {
			return fact{Text: storesGap, Unknown: true}
		}
		return fact{Text: "No successful backup yet", Tone: ToneDegraded, Source: "Backups read in this namespace; none completed"}
	}
	return fact{Text: "Completed", Tone: ToneHealthy, At: best.at, Source: best.source}
}

func protectionSummary(r *cnpgFleetRow, method string) fact {
	if r.WAL.Tone == ToneUnhealthy {
		return fact{Text: "WAL archiving failing", Tone: ToneUnhealthy}
	}
	if method == "none" && r.Schedule.Text == "No declarative schedule" {
		return fact{Text: "No backup destination or schedule"}
	}
	if r.Schedule.Tone == ToneDegraded {
		return fact{Text: r.Schedule.Text, Tone: ToneDegraded}
	}
	if !r.LastBackup.At.IsZero() {
		return fact{Text: "Last backup " + ago(r.LastBackup.At), Tone: ToneHealthy, At: r.LastBackup.At}
	}
	return r.LastBackup
}

func replicationFactFor(cluster *unstructured.Unstructured, pods []cnpgInstance, hibernated bool, cov integration.KindCoverage) fact {
	if hibernated {
		return fact{Text: "Hibernated"}
	}
	desired, _ := num(cluster.Object, "spec", "instances")
	if desired == 1 {
		if pgIsReplica(cluster.Object) {
			return fact{Text: "Single instance · upstream feed not assessed", Unknown: true,
				Source: "The designated primary replays WAL from an external cluster; Radar does not assess that feed"}
		}
		return fact{Text: "Single instance"}
	}
	if !readable(cov, cluster.GetNamespace()) {
		return fact{Text: coverageGap(cov, "Pods", cluster.GetNamespace()), Unknown: true}
	}
	replicas, ready := 0, 0
	for _, p := range pods {
		if p.Role == "replica" {
			replicas++
			if p.Ready != nil && *p.Ready {
				ready++
			}
		}
	}
	if replicas == 0 {
		return fact{Text: "No replica pods observed", Unknown: true}
	}
	return fact{Text: fmt.Sprintf("%d/%d Pods ready · lag unknown", ready, replicas), Unknown: true,
		Source: cnpgLagUnmeasured}
}

var cnpgDeclarationKinds = []struct{ Key, Label string }{
	{"databases", "Databases"}, {"publications", "Publications"}, {"subscriptions", "Subscriptions"}, {"databaseRoles", "DatabaseRoles"},
}

func declarationsFor(cluster *unstructured.Unstructured, w cnpgWorkspace) fact {
	ns, name := cluster.GetNamespace(), cluster.GetName()
	total, failed, pending := 0, 0, 0
	var unread []string
	for _, k := range cnpgDeclarationKinds {
		cov := w.coverage(k.Key)
		if !readable(cov, ns) {
			if cov.State != integration.KindCoverageNotInstalled {
				unread = append(unread, k.Label+" not read")
			}
			continue
		}
		for _, o := range w.list(k.Key) {
			if o.GetNamespace() != ns || specCluster(o) != name {
				continue
			}
			total++
			switch applied := dig(o.Object, "status", "applied").(type) {
			case bool:
				if !applied {
					failed++
				}
			default:
				_ = applied
				pending++
			}
		}
	}
	failedRoles, _ := dig(cluster.Object, "status", "managedRolesStatus", "cannotReconcile").(map[string]any)
	reconciled := map[string]bool{}
	if list, ok := dig(cluster.Object, "status", "managedRolesStatus", "byStatus", "reconciled").([]any); ok {
		for _, n := range list {
			reconciled[fmt.Sprint(n)] = true
		}
	}
	if roles, ok := dig(cluster.Object, "spec", "managed", "roles").([]any); ok {
		for _, raw := range roles {
			r, _ := raw.(map[string]any)
			rn := str(r, "name")
			if rn == "" {
				continue
			}
			total++
			if _, bad := failedRoles[rn]; bad {
				failed++
			} else if !reconciled[rn] {
				pending++
			}
		}
	}
	var f fact
	switch {
	case total == 0:
		f = fact{Text: "None declared"}
	case failed > 0:
		f = fact{Text: fmt.Sprintf("%d of %d not reconciled", failed, total), Tone: ToneDegraded}
	case pending > 0:
		f = fact{Text: fmt.Sprintf("%d of %d pending", pending, total), Unknown: true}
	default:
		f = fact{Text: fmt.Sprintf("%d reconciled", total), Tone: ToneHealthy}
	}
	if len(unread) > 0 {
		count := "Reconciliation unknown"
		switch {
		case failed > 0:
			count = fmt.Sprintf("≥%d not reconciled", failed)
		case pending > 0:
			count = fmt.Sprintf("≥%d pending", pending)
		case total > 0:
			count = fmt.Sprintf("≥%d reconciled", total)
		}
		f = fact{Text: count + "; " + strings.Join(unread, "; "), Tone: f.Tone, Unknown: failed == 0}
	}
	return f
}

var cnpgImageVersion = regexp.MustCompile(`^(\d+(?:\.\d+)?)`)

func pgVersionOf(cluster *unstructured.Unstructured) string {
	image := orDefault(str(cluster.Object, "spec", "imageName"), str(cluster.Object, "status", "image"))
	if i := strings.LastIndex(image, ":"); i >= 0 && !strings.Contains(image[i:], "/") {
		if m := cnpgImageVersion.FindString(image[i+1:]); m != "" {
			return m
		}
	}
	if major, ok := num(cluster.Object, "spec", "imageCatalogRef", "major"); ok {
		return fmt.Sprint(major)
	}
	return ""
}

func buildCNPGFleet(w cnpgWorkspace, now time.Time) cnpgFleet {
	var clusters []*unstructured.Unstructured
	for _, c := range w.list("clusters") {
		if strings.HasPrefix(c.GetAPIVersion(), cnpgGroup+"/") {
			clusters = append(clusters, c)
		}
	}
	pods, backups, stores := w.list("pods"), w.list("backups"), w.list("objectStores")
	children := cnpgChildIndex(w, clusters)
	jobs := map[string][2]string{}
	for _, raw := range w.JobPods {
		p := &unstructured.Unstructured{Object: raw}
		jobs[p.GetNamespace()+"/"+p.GetName()] = [2]string{p.GetLabels()["cnpg.io/jobRole"], p.GetLabels()["cnpg.io/instanceName"]}
	}
	checks := map[string]map[string]bool{}
	for _, f := range w.Audit {
		if f.Kind == "Cluster" {
			k := f.Namespace + "/" + f.Name
			if checks[k] == nil {
				checks[k] = map[string]bool{}
			}
			checks[k][f.CheckID] = true
		}
	}
	podsCov := w.coverage("pods")
	var fleet cnpgFleet
	for _, cluster := range clusters {
		ns, name := cluster.GetNamespace(), cluster.GetName()
		r := cnpgFleetRow{Namespace: ns, Name: name, Cluster: cluster, Status: cnpgClusterStatus(cluster, now),
			Hibernated: cluster.GetAnnotations()["cnpg.io/hibernation"] == "on", PGVersion: pgVersionOf(cluster),
			ReplicaSource: str(cluster.Object, "spec", "replica", "source"), Checks: checks[ns+"/"+name],
			Replica: pgIsReplica(cluster.Object)}
		if v, ok := num(cluster.Object, "status", "readyInstances"); ok {
			r.Ready = &v
		}
		if v, ok := num(cluster.Object, "spec", "instances"); ok {
			r.Desired = &v
		}
		var labelledPrimary []string
		for _, p := range pods {
			if p.GetNamespace() != ns || p.GetLabels()["cnpg.io/cluster"] != name {
				continue
			}
			inst := cnpgInstance{Name: p.GetName(), Role: cnpgPodRole(p, cluster), Ready: podReadyCondition(p), Node: str(p.Object, "spec", "nodeName")}
			r.Pods = append(r.Pods, inst)
			if l := p.GetLabels(); l["cnpg.io/instanceRole"] == "primary" || (l["cnpg.io/instanceRole"] == "" && l["role"] == "primary") {
				labelledPrimary = append(labelledPrimary, p.GetName())
			}
		}
		sort.SliceStable(r.Pods, func(i, j int) bool {
			if (r.Pods[i].Role == "primary") != (r.Pods[j].Role == "primary") {
				return r.Pods[i].Role == "primary"
			}
			return r.Pods[i].Name < r.Pods[j].Name
		})
		podsReadable := readable(podsCov, ns)
		if podsReadable {
			known, ready := true, 0
			for _, p := range r.Pods {
				if p.Ready == nil {
					known = false
				} else if *p.Ready {
					ready++
				}
			}
			if known {
				r.PodReady = &[2]int{ready, len(r.Pods)}
				r.Contradicted = !r.Hibernated && r.Ready != nil && int64(ready) < *r.Ready
			}
			if primary := str(cluster.Object, "status", "currentPrimary"); primary != "" && len(labelledPrimary) > 0 && !slices.Contains(labelledPrimary, primary) {
				sort.Strings(labelledPrimary)
				r.PrimaryConflict = labelledPrimary[0]
			}
		}

		decl := cnpgrules.ParseBackupDeclaration(cluster)
		var method string
		r.Destination, method = destinationFactFor(decl)
		r.WAL = walFactFor(cluster, decl)
		from, storeSuccess, store, _ := recoveryWindowFor(cluster, decl, stores)
		storesGap := ""
		if p, ok := decl.BarmanPlugin(); ok && p.ObjectStore != "" && !readable(w.coverage("objectStores"), ns) {
			storesGap = coverageGap(w.coverage("objectStores"), "ObjectStores", ns)
		}
		r.Schedule = scheduleFactFor(cluster, w, clusters, backups)
		r.LastBackup = lastBackupFactFor(cluster, w, backups, decl, storeSuccess, store, storesGap)
		switch {
		case !from.IsZero():
			tone := ToneNeutral
			if r.WAL.Tone == ToneUnhealthy {
				tone = ToneDegraded
			}
			r.Window = fact{Text: "From " + localTime(from), Tone: tone, Source: "ObjectStore " + store + " status (earliest point)"}
		case storesGap != "":
			r.Window = fact{Text: storesGap, Unknown: true}
		case method == "none":
			r.Window = fact{Text: "None: no backup destination"}
		default:
			r.Window = fact{Text: "Not reported", Unknown: true}
		}
		r.Validation, _ = pgRecValidation(cluster.Object, w.Objects["clusters"], w.Objects["backups"], readable(w.coverage("backups"), ns))
		r.Protection = protectionSummary(&r, method)
		r.Replication = replicationFactFor(cluster, r.Pods, r.Hibernated, podsCov)
		r.Declarations = declarationsFor(cluster, w)
		r.PoolersKnown = readable(w.coverage("poolers"), ns)
		for _, p := range w.list("poolers") {
			if p.GetNamespace() == ns && specCluster(p) == name {
				r.Poolers = append(r.Poolers, p.GetName())
			}
		}
		if m, ok := w.ManagedBy["Cluster/"+r.key()]; ok {
			r.ManagedBy = &m
		}
		r.withProblems(cnpgProblemsFor(cluster, w, children, backups, jobs), nil)
		fleet.Rows = append(fleet.Rows, r)
	}
	fleet.settle()
	for _, k := range cnpgWorkspaceKeys {
		switch w.coverage(k).State {
		case integration.KindCoveragePartial, integration.KindCoverageDenied, integration.KindCoverageSyncing, integration.KindCoverageError, integration.KindCoverageUncached:
			fleet.Incomplete = append(fleet.Incomplete, k)
		}
	}
	return fleet
}

func cnpgUrgency(r cnpgFleetRow) (worst, urgent, total int) {
	worst = 3
	for _, p := range r.Problems {
		worst = min(worst, int(p.Severity))
		if p.Severity != cnpgPosture {
			urgent++
		}
	}
	return worst, urgent, len(r.Problems)
}

// cnpgMoreUrgent orders the fleet: worst problem, then problems needing
// attention, then all problems, then namespace and name, so a row never jumps
// when a filter changes.
func cnpgMoreUrgent(a, b cnpgFleetRow) bool {
	wa, ua, ta := cnpgUrgency(a)
	wb, ub, tb := cnpgUrgency(b)
	switch {
	case wa != wb:
		return wa < wb
	case ua != ub:
		return ua > ub
	case ta != tb:
		return ta > tb
	case a.Namespace != b.Namespace:
		return a.Namespace < b.Namespace
	}
	return a.Name < b.Name
}

// cnpgChildIndex maps "Kind/ns/name" to the Cluster it belongs to, by
// spec.cluster.name, or the cnpg.io/cluster label for Pods.
func cnpgChildIndex(w cnpgWorkspace, clusters []*unstructured.Unstructured) map[string]string {
	idx := map[string]string{}
	add := func(kind, key string) {
		for _, o := range w.list(key) {
			if kind == "Backup" && targetClusterOf(o, clusters) == nil {
				continue
			}
			if c := specCluster(o); c != "" {
				idx[kind+"/"+o.GetNamespace()+"/"+o.GetName()] = c
			}
		}
	}
	add("Backup", "backups")
	add("ScheduledBackup", "scheduledBackups")
	add("Pooler", "poolers")
	add("Database", "databases")
	add("Publication", "publications")
	add("Subscription", "subscriptions")
	add("DatabaseRole", "databaseRoles")
	pods := w.list("pods")
	for _, raw := range w.JobPods {
		pods = append(pods, &unstructured.Unstructured{Object: raw})
	}
	for _, p := range pods {
		if c := p.GetLabels()["cnpg.io/cluster"]; c != "" {
			idx["Pod/"+p.GetNamespace()+"/"+p.GetName()] = c
		}
	}
	return idx
}

var cnpgProtectionReasons = map[string]bool{
	"CNPGWALArchivingFailing": true, "CNPGLastBackupFailed": true, "CNPGBackupFailed": true,
	"CNPGScheduledBackupMissed": true, "CNPGScheduledRunNoBackup": true, "CNPGScheduleDestinationMissing": true,
}

func cnpgIssueCategory(kind, reason string) string {
	if cnpgProtectionReasons[reason] {
		return "protection"
	}
	switch kind {
	case "Backup", "ScheduledBackup", "ObjectStore":
		return "protection"
	case "Database", "Publication", "Subscription", "DatabaseRole":
		return "declarations"
	case "Pooler":
		return "pooling"
	}
	return "availability"
}

// Titles the Issues page gives these reasons, then the workspace's own.
var cnpgReasonTitles = map[string]string{
	"CNPGWALArchivingFailing":   "WAL archiving failing",
	"CNPGLastBackupFailed":      "Latest backup failed",
	"CNPGScheduledRunNoBackup":  "No successful backup since a scheduled run",
	"CNPGBackupFailed":          "Backup failed",
	"CNPGScheduledBackupMissed": "A scheduled backup did not run",
	"CNPGCertificateExpiring":   "A certificate expires soon",
	"CNPGCertificateExpired":    "A certificate has expired",
}

var cnpgPodReasonSentences = map[string]string{
	"ReadinessProbeFailed": "not ready (readiness probe failing)",
	"LivenessProbeFailed":  "restarted recently (liveness probe failing)",
	"CrashLoopBackOff":     "restarted recently (CrashLoopBackOff)",
	"HighRestartCount":     "restarted repeatedly",
	"OOMKilled":            "killed for running out of memory (OOMKilled)",
	"ImagePullBackOff":     "cannot pull its image (ImagePullBackOff)",
	"ErrImagePull":         "cannot pull its image (ErrImagePull)",
}

var cnpgJobPurposes = map[string]string{
	"initdb": "First instance", "join": "New standby", "full-recovery": "Restore into", "snapshot-recovery": "Restore into",
	"pgbasebackup": "Clone into", "import": "Import into", "major-upgrade": "Major upgrade of",
}

var camelWords = regexp.MustCompile(`([a-z])([A-Z])`)

// cnpgIssueText is a problem's headline and detail: a known reason gets a
// plain title with the operator's message beneath; otherwise the message is
// the title, unless it is only the reason token.
func cnpgIssueText(is cnpgsvc.CNPGWorkspaceIssue, now time.Time) (string, string) {
	message := strings.TrimSpace(is.Message)
	cause := strings.TrimSpace(is.Cause)
	if is.Reason == "CNPGScheduledRunNoBackup" && !is.FirstSeen.IsZero() && message != "" {
		message += " " + strings.TrimSuffix(Age(is.FirstSeen, now), " ago") + " ago"
	}
	switch is.Reason {
	case "CNPGScheduleDestinationMissing", "CNPGInstanceReadinessMismatch", "CNPGPrimaryLabelMismatch":
		return message, cause
	}
	// "Database is declared in Kubernetes but was not applied to PostgreSQL: <error>"
	// leads with the fact; the operator’s error, often a long SQL message, goes beneath.
	if is.Reason == "CNPGDeclarativeNotApplied" {
		if head, rest, ok := strings.Cut(message, ": "); ok && rest != "" {
			return head, strings.TrimSpace(rest + " " + cause)
		}
	}
	if title, ok := cnpgReasonTitles[is.Reason]; ok {
		detail := message
		if strings.HasPrefix(strings.ToLower(detail), strings.ToLower(title)) {
			detail = strings.TrimLeft(detail[len(title):], " :;,.-–—")
			if detail != "" {
				detail = strings.ToUpper(detail[:1]) + detail[1:]
			}
		}
		return title, strings.TrimSpace(strings.Join([]string{detail, cause}, " "))
	}
	if message != "" && message != is.Reason && strings.ContainsAny(message, " \t") {
		return message, cause
	}
	token := orDefault(message, is.Reason)
	if s, ok := cnpgPodReasonSentences[token]; ok {
		return is.Name + " " + s, cause
	}
	return is.Kind + " " + is.Name + ": " + strings.ToLower(camelWords.ReplaceAllString(token, "$1 $2")), cause
}

func cnpgProblemsFor(cluster *unstructured.Unstructured, w cnpgWorkspace, children map[string]string, backups []*unstructured.Unstructured, jobs map[string][2]string) []cnpgProblem {
	ns, name := cluster.GetNamespace(), cluster.GetName()
	now := time.Now()
	var issues []cnpgProblem
	for _, is := range w.Issues {
		if is.Namespace != ns {
			continue
		}
		self := is.Kind == "Cluster" && is.Name == name
		if !self && children[is.Kind+"/"+ns+"/"+is.Name] != name {
			continue
		}
		title, detail := cnpgIssueText(is, now)
		p := cnpgProblem{ID: is.ID + ":" + is.Kind + "/" + is.Name, Severity: cnpgWarning, Category: cnpgIssueCategory(is.Kind, is.Reason),
			Title: title, Detail: detail, Reason: is.Reason, Subject: veleroRef{Kind: is.Kind, Group: is.Group, Namespace: ns, Name: is.Name},
			Source: cnpgFromIssue, Rollup: self && strings.HasPrefix(is.Reason, "Ready:")}
		p.Origin, p.OriginDetail = cnpgIssueOrigin(is.Kind, is.Reason)
		if is.Severity == "critical" {
			p.Severity = cnpgCritical
		}
		if job, ok := jobs[ns+"/"+is.Name]; ok && is.Kind == "Pod" {
			purpose := job[0] + " Job Pod " + is.Name
			if pp, ok := cnpgJobPurposes[job[0]]; ok && job[1] != "" {
				purpose = pp + " " + job[1]
			}
			p.Title = purpose + ": " + title
			p.Job, p.Instance = orDefault(job[0], "job"), job[1]
			if job[0] == "join" {
				p.Severity = cnpgWarning
			}
		}
		issues = append(issues, p)
	}
	issues = cnpgCollapseBackupFailures(issues, backups)
	// "Latest backup failed" restates a failed-Backup problem about the newest Backup.
	newest := ""
	var newestAt time.Time
	for _, b := range backups {
		if cnpgrules.BackupMatchesCluster(b, cluster) && (newest == "" || backupStarted(b).After(newestAt)) {
			newest, newestAt = b.GetName(), backupStarted(b)
		}
	}
	covered := false
	for _, p := range issues {
		if p.Reason == "CNPGBackupFailed" && p.Subject.Kind == "Backup" && (p.Subject.Name == newest || slices.Contains(p.Also, newest)) {
			covered = newest != ""
		}
	}
	var out []cnpgProblem
	scheduleBlocked := false
	for _, p := range issues {
		if covered && p.Reason == "CNPGLastBackupFailed" {
			continue
		}
		scheduleBlocked = scheduleBlocked || p.Reason == "CNPGScheduleDestinationMissing"
		out = append(out, p)
	}
	for _, f := range w.Audit {
		if f.Kind != "Cluster" || f.Name != name || f.Namespace != ns {
			continue
		}
		if f.CheckID == "cnpgNoBackupDestination" && scheduleBlocked {
			continue
		}
		t, ok := cnpgAuditTitles[f.CheckID]
		if !ok {
			t = [2]string{f.Message, "protection"}
		}
		out = append(out, cnpgProblem{ID: "audit:" + f.CheckID + ":" + ns + "/" + name, Severity: cnpgPosture, Category: t[1], Title: t[0], Detail: f.Message, Source: cnpgFromAudit,
			Subject: veleroRef{Kind: "Cluster", Group: cnpgGroup, Namespace: ns, Name: name}})
	}
	sort.SliceStable(out, func(i, j int) bool { return cnpgProblemBefore(out[i], out[j]) })
	return out
}

// cnpgProblemBefore: most severe first, then a cause before its symptoms: an
// instance Pod's state usually follows from a Cluster-level problem, and the
// Cluster's own Ready condition sums them all up.
func cnpgProblemBefore(a, b cnpgProblem) bool {
	symptom := func(p cnpgProblem) int {
		switch {
		case p.Rollup:
			return 2
		case p.Subject.Kind == "Pod" && p.Subject.Group == "" && p.Job == "":
			return 1
		}
		return 0
	}
	if a.Severity != b.Severity {
		return a.Severity < b.Severity
	}
	if symptom(a) != symptom(b) {
		return symptom(a) < symptom(b)
	}
	return a.Title < b.Title
}

// cnpgCollapseBackupFailures folds one cluster's Backups that failed for the
// same reason into one problem about the latest, naming the others.
func cnpgCollapseBackupFailures(problems []cnpgProblem, backups []*unstructured.Unstructured) []cnpgProblem {
	at := map[string]time.Time{}
	for _, b := range backups {
		at[b.GetName()] = backupStarted(b)
	}
	groups := map[string][]cnpgProblem{}
	var order []string
	var out []cnpgProblem
	for _, p := range problems {
		if p.Reason != "CNPGBackupFailed" || p.Subject.Kind != "Backup" {
			out = append(out, p)
			continue
		}
		k := fmt.Sprintf("%d\x00%s", p.Severity, p.Detail)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], p)
	}
	for _, k := range order {
		list := groups[k]
		if len(list) == 1 {
			out = append(out, list[0])
			continue
		}
		sort.SliceStable(list, func(i, j int) bool {
			ai, aj := at[list[i].Subject.Name], at[list[j].Subject.Name]
			if !ai.Equal(aj) {
				return ai.After(aj)
			}
			return list[i].Subject.Name > list[j].Subject.Name
		})
		latest := list[0]
		latest.ID = "backups-failed:" + latest.Subject.Namespace + ":" + latest.Detail
		latest.Title = fmt.Sprintf("%d backups failed", len(list))
		if latest.Detail != "" {
			latest.Title += ": " + strings.ToLower(latest.Detail[:1]) + latest.Detail[1:]
		}
		latest.Detail = ""
		for _, p := range list[1:] {
			latest.Also = append(latest.Also, p.Subject.Name)
		}
		out = append(out, latest)
	}
	return out
}

func (r cnpgFleetRow) readyText() (string, Tone, string) {
	desired := "–"
	if r.Desired != nil {
		desired = fmt.Sprint(*r.Desired)
	}
	if r.Ready == nil {
		if r.PodReady != nil {
			return fmt.Sprintf("%d/%s Pods", r.PodReady[0], desired), ToneNeutral, "Not reported by the operator; counted from the instance Pods"
		}
		return "Not reported", ToneNeutral, "Not reported by the operator"
	}
	if r.Contradicted && r.PodReady != nil {
		tone := ToneDegraded
		if r.PodReady[0] == 0 {
			tone = ToneUnhealthy
		}
		return fmt.Sprintf("%d/%s", r.PodReady[0], desired), tone,
			fmt.Sprintf("Counted from the instance Pods' Ready condition. CNPG status reports %d ready, so the status may be stale.", *r.Ready)
	}
	return fmt.Sprintf("%d/%s", *r.Ready, desired), ToneNeutral, ""
}

func (v *cnpgView) shownRows() []cnpgFleetRow {
	var out []cnpgFleetRow
	q := strings.ToLower(strings.TrimSpace(v.query))
	for _, r := range v.fleet.Rows {
		if v.attention && !r.Attention {
			continue
		}
		if v.posture != "" {
			check := ""
			for _, pc := range cnpgPostureChecks {
				if pc.Filter == v.posture {
					check = pc.Check
				}
			}
			if !r.Checks[check] {
				continue
			}
		}
		if q != "" && !strings.Contains(strings.ToLower(r.Namespace+"/"+r.Name), q) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func (v *cnpgView) row(namespace, name string) (cnpgFleetRow, bool) {
	for _, r := range v.fleet.Rows {
		if r.Namespace == namespace && r.Name == name {
			return r, true
		}
	}
	return cnpgFleetRow{}, false
}

// cnpgBackupPhase words a Backup's phase; a phase this does not know passes
// through verbatim and is never read as healthy.
func cnpgBackupPhase(phase string) (string, Tone) {
	switch phase {
	case "completed":
		return "Completed", ToneHealthy
	case "failed":
		return "Failed", ToneUnhealthy
	case "walArchivingFailing":
		return "WAL archiving failing", ToneUnhealthy
	case "pending", "started", "running", "finalizing":
		return strings.ToUpper(phase[:1]) + phase[1:], ToneDegraded
	case "":
		return "New", ToneNeutral
	}
	return phase, ToneNeutral
}
