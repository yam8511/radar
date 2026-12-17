package nativeui

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// cnpgConditionOrigins are the failures the operator itself wrote; everything
// else is a threshold or comparison Radar applies.
var cnpgConditionOrigins = map[string]string{
	"CNPGLastBackupFailed":      "Cluster LastBackupSucceeded condition",
	"CNPGClusterTerminal":       "Cluster status.phase",
	"CNPGClusterUnrecoverable":  "Cluster status.phase",
	"CNPGClusterPluginFailure":  "Cluster status.phase",
	"CNPGClusterFailingOver":    "Cluster status.phase",
	"CNPGClusterWaitingForUser": "Cluster status.phase",
	"CNPGDeclarativeNotApplied": "status.applied and status.message",
	"CNPGWALArchivingFailing":   "Cluster ContinuousArchiving condition",
}

var cnpgCheckOrigins = map[string][2]string{
	"CNPGBackupFailed":               {"Backup status", "Backup status.phase and status.error"},
	"CNPGClusterDegraded":            {"Radar check of ready instances", "spec.instances against status.readyInstances, unless the phase, hibernation or fencing explains it"},
	"CNPGScheduleDestinationMissing": {"Radar check of the backup destination", "ScheduledBackup method against its target Cluster spec"},
	"CNPGInstanceReadinessMismatch":  {"Radar check of instance readiness", "Instance Pod Ready conditions against Cluster status.readyInstances"},
	"CNPGPrimaryLabelMismatch":       {"Radar check of the primary", "Instance Pod role labels against Cluster status.currentPrimary"},
	"CNPGScheduledRunNoBackup":       {"Radar check of the backup schedule", "The schedule, read as the operator does, against the cluster's newest successful backup"},
	"CNPGScheduledBackupMissed":      {"Radar check of the backup schedule", "ScheduledBackup status.nextScheduleTime passed more than 10 minutes ago"},
	"CNPGCertificateExpiring":        {"Certificate expiry (from Cluster status)", "Cluster status.certificates.expirations, compared with now"},
	"CNPGCertificateExpired":         {"Certificate expiry (from Cluster status)", "Cluster status.certificates.expirations, compared with now"},
}

var cnpgPodOrigins = map[string][2]string{
	"ReadinessProbeFailed":  {"Pod readiness probe", "Kubelet probe-failure events and the Pod's Ready condition"},
	"LivenessProbeFailed":   {"Pod liveness probe", "Kubelet probe-failure events and container restarts"},
	"ReadinessProbeInvalid": {"Radar check of the probe", "The readiness probe names a port the container does not declare"},
	"LivenessProbeInvalid":  {"Radar check of the probe", "The liveness probe names a port the container does not declare"},
	"HighRestartCount":      {"Radar check of restarts", "More than 3 restarts on a container that is still unhealthy"},
	"InitContainerStalled":  {"Radar check of init containers", "An init container has not finished"},
	"Unschedulable":         {"Kubernetes scheduler", "The Pod's PodScheduled condition (reason Unschedulable) and the scheduler's message"},
}

// cnpgIssueOrigin is where an issue's evidence comes from. An unknown reason
// reads "Detected by Radar" rather than a guessed source.
func cnpgIssueOrigin(kind, reason string) (label, detail string) {
	if reason == "CNPGWALArchivingFailing" && kind == "Backup" {
		return "Backup status", "Backup status.phase walArchivingFailing and status.error"
	}
	if d, ok := cnpgConditionOrigins[reason]; ok {
		return "Reported by CNPG", d
	}
	if o, ok := cnpgCheckOrigins[reason]; ok {
		return o[0], o[1]
	}
	if kind == "Pod" {
		if o, ok := cnpgPodOrigins[reason]; ok {
			return o[0], o[1]
		}
		return "Pod status", ""
	}
	return "Detected by Radar", ""
}

// ---- What the instance managers report

// pgHALive is one instance's own report.
type pgHALive struct {
	pod, state, reason, roleDetail, version string
	pendingRestart, forDecrease, incomplete bool
	timeline                                *int
}

// read says the report finished; a pending restart is not established
// otherwise.
func (l pgHALive) read() bool { return (l.state == "ok" || l.state == "partial") && !l.incomplete }

// pgHALives is nil when no instance manager could be asked.
func pgHALives(rt *cnpgsvc.CNPGClusterRuntimeResponse) []pgHALive {
	if rt == nil || rt.Permission.Proxy == "denied" {
		return nil
	}
	out := make([]pgHALive, 0, len(rt.Instances))
	for _, i := range rt.Instances {
		l := pgHALive{pod: i.Pod, state: i.Status.State, reason: orDefault(i.Status.Error, i.Status.Reason)}
		if f := i.Status.CNPGInstanceStatusFacts; f != nil {
			l.roleDetail, l.version, l.timeline = f.RoleDetail, f.InstanceManagerVersion, f.Timeline
			l.pendingRestart, l.forDecrease, l.incomplete = f.PendingRestart, f.PendingRestartForDecrease, f.Incomplete
		}
		out = append(out, l)
	}
	return out
}

var pgHARoleDetail = map[string]string{
	"primary": "primary", "pgRewind": "pg_rewind running", "replayPaused": "replay paused",
	"streaming": "streaming standby", "fileBased": "file-based standby (no WAL receiver)",
}

// pgHALiveUnavailable is why there is no instance-manager report at all.
func pgHALiveUnavailable(rt *cnpgsvc.CNPGClusterRuntimeResponse, err error) string {
	switch {
	case rt != nil && rt.Permission.Proxy == "denied":
		return "needs " + orDefault(grantText(rt.Permission.Grant), "get pods/proxy")
	case rt != nil:
		return ""
	case err != nil:
		return "the runtime read failed: " + err.Error()
	}
	return "instance managers not read yet"
}

func pgHAReplicationGap(rt *cnpgsvc.CNPGClusterRuntimeResponse, err error) string {
	if why := pgHALiveUnavailable(rt, err); why != "" {
		return why
	}
	p := cnpgPrimaryOf(rt)
	switch {
	case p == nil:
		return "no instance reports being the primary"
	case p.Status.State != "ok" && p.Status.State != "partial":
		return p.Pod + " did not report (" + orDefault(orDefault(p.Status.Error, p.Status.Reason), p.Status.State) + ")"
	case !answered(p) || p.Status.Replication == nil:
		return p.Pod + " did not report its replication rows"
	}
	return ""
}

// pgHALiveGap is why the pending restarts are not established: the reason
// there is no report at all, or each instance that gave none.
func pgHALiveGap(live []pgHALive, unavailable string) string {
	if live == nil {
		return orDefault(unavailable, "needs each instance manager’s status (get pods/proxy)")
	}
	if len(live) == 0 {
		return "no instance was read"
	}
	var out []string
	for _, l := range live {
		if l.read() {
			continue
		}
		why := orDefault(l.reason, cond(l.state == "denied", "no access", l.state))
		out = append(out, l.pod+cond(l.incomplete, " reported incompletely (", " did not report (")+why+")")
	}
	return strings.Join(out, "; ")
}

func pgHAPendingRestart(live []pgHALive) (known bool, pods []string, forDecrease bool) {
	read := 0
	for _, l := range live {
		if !l.read() {
			continue
		}
		read++
		if l.pendingRestart {
			pods = append(pods, l.pod)
			forDecrease = forDecrease || l.forDecrease
		}
	}
	return read > 0 && read == len(live), pods, forDecrease
}

// ---- Kubernetes' side of high availability

func pgHASourceText(s integration.ReadSource, what string) string {
	switch s.State {
	case "ok":
		return ""
	case "denied":
		if g := grantText(s.Grant); g != "" {
			return "No access to " + what + " (needs " + g + ")"
		}
		return "No access to " + what
	case "notInstalled":
		return orDefault(s.Reason, what+": not available in this CloudNativePG version")
	case "notFound":
		return orDefault(s.Reason, "No "+what)
	case "unavailable":
		return orDefault(s.Reason, what+": unavailable")
	}
	if s.Reason != "" {
		return what + " could not be read: " + s.Reason
	}
	return what + " could not be read"
}

type pgHAGroup struct {
	name string
	pods []string
}

type pgHASpread struct {
	known       bool // false when Nodes or Pods could not be read
	zones       []pgHAGroup
	unlabelled  []string
	primaryZone string
	singleZone  bool
	nodes       []pgHAGroup
	sharedNode  bool
}

func pgHAZoneSpread(ha *cnpgsvc.CNPGClusterHAResponse) pgHASpread {
	var s pgHASpread
	if ha == nil || ha.Pods.State != "ok" {
		return s
	}
	group := func(key func(cnpgsvc.CNPGHAInstance) string) []pgHAGroup {
		var out []pgHAGroup
		for _, in := range ha.Instances {
			k := key(in)
			if k == "" {
				continue
			}
			i := slices.IndexFunc(out, func(g pgHAGroup) bool { return g.name == k })
			if i < 0 {
				i = len(out)
				out = append(out, pgHAGroup{name: k})
			}
			out[i].pods = append(out[i].pods, in.Pod)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
		return out
	}
	s.nodes = group(func(i cnpgsvc.CNPGHAInstance) string { return i.Node })
	s.sharedNode = slices.ContainsFunc(s.nodes, func(g pgHAGroup) bool { return len(g.pods) > 1 })
	if ha.Nodes.State != "ok" {
		return s
	}
	s.known = true
	s.zones = group(func(i cnpgsvc.CNPGHAInstance) string { return i.Zone })
	for _, i := range ha.Instances {
		if i.Zone == "" {
			s.unlabelled = append(s.unlabelled, i.Pod)
		} else if i.Role == "primary" {
			s.primaryZone = i.Zone
		}
	}
	s.singleZone = len(s.zones) == 1 && len(ha.Instances) > 1 && len(s.unlabelled) == 0
	return s
}

func pgHAQuorumFact(q cnpgsvc.CNPGHAQuorum) fact {
	if !q.Enabled {
		if q.Number == nil && q.Method == "" {
			return fact{Text: "Off (asynchronous replication)", Source: "Cluster spec"}
		}
		text := "Synchronous"
		if q.Method != "" {
			text += " " + q.Method
		}
		if q.Number != nil {
			text += fmt.Sprintf(" %d", *q.Number)
		}
		return fact{Text: text + " · quorum failover off", Source: "Cluster spec.postgresql.synchronous"}
	}
	if q.Object.State != "ok" {
		return fact{Text: "Quorum failover on · " + pgHASourceText(q.Object, "FailoverQuorum"), Unknown: true}
	}
	if q.N == nil || q.W == nil {
		return fact{Text: "Quorum failover on · no synchronous configuration recorded: a failover would wait", Tone: ToneDegraded,
			Source: "FailoverQuorum status (reset while PostgreSQL configuration changes)"}
	}
	base := fmt.Sprintf("W %d of N %d potentially synchronous", *q.W, *q.N)
	if q.R == nil || q.Holds == nil {
		return fact{Text: base + " · promotable replicas unknown", Unknown: true, Source: "FailoverQuorum status; Pods not readable"}
	}
	return fact{Text: fmt.Sprintf("%s · R %d promotable · R + W %s N", base, *q.R, cond(*q.Holds, ">", "≤")), Tone: cond(*q.Holds, ToneHealthy, ToneDegraded),
		Source: "FailoverQuorum status (the recorded configuration, not the operator’s decision); R from ready standby Pods"}
}

func pgHAPDBFact(b cnpgsvc.CNPGHAPDBs) fact {
	if b.State != "ok" {
		return fact{Text: pgHASourceText(b.ReadSource, "PodDisruptionBudgets"), Unknown: true}
	}
	if len(b.Items) == 0 {
		if b.Enabled {
			return fact{Text: "None found although spec.enablePDB is on", Tone: ToneDegraded, Source: "PodDisruptionBudgets owned by the Cluster"}
		}
		return fact{Text: "Disabled (spec.enablePDB: false): node drains are not held back", Source: "Cluster spec"}
	}
	f := fact{Source: "PodDisruptionBudget status"}
	var parts []string
	for _, i := range b.Items {
		who := i.Name
		switch i.Role {
		case "primary":
			who = "primary"
		case "replicas":
			who = "standbys"
		}
		parts = append(parts, fmt.Sprintf("%s: %s allowed (%d/%d healthy)%s", who, plural(int(i.DisruptionsAllowed), "disruption", "disruptions"),
			i.CurrentHealthy, i.ExpectedPods, pgHAPDBProtection(i)))
		f.Unknown = f.Unknown || !i.Observed
		// A single instance is posture: said in words, without a mark.
		if i.Protection == "blocking" {
			f.Tone = ToneDegraded
		}
	}
	f.Text = strings.Join(parts, " · ")
	if f.Unknown {
		f.Tone, f.Source = ToneNeutral, "PodDisruptionBudget status (not yet updated for the latest spec)"
	}
	return f
}

// pgHAImageDrift are the instances whose Pod runs another image than the
// Cluster asks for.
func pgHAImageDrift(ha *cnpgsvc.CNPGClusterHAResponse) (known bool, drifted []cnpgsvc.CNPGHAInstance) {
	if ha == nil || ha.Pods.State != "ok" || ha.DesiredImage == "" || len(ha.Instances) == 0 {
		return false, nil
	}
	known = true
	for _, i := range ha.Instances {
		if i.ImageMatches == nil {
			known = false
		} else if !*i.ImageMatches {
			drifted = append(drifted, i)
		}
	}
	return known, drifted
}

// pgHASummary is the fold's line: what is wrong when something is, otherwise
// the facts that are known. A fact that could not be read is named, never
// folded into a calm line.
func pgHASummary(ha *cnpgsvc.CNPGClusterHAResponse, live []pgHALive, conflict bool) (text string, attention bool) {
	if ha == nil {
		return "Not read", false
	}
	var issues, calm []string
	if ha.Pods.State == "ok" {
		ready := 0
		for _, i := range ha.Instances {
			if i.Ready {
				ready++
			}
		}
		var missing []string
		for _, n := range ha.ExpectedInstances {
			if !slices.Contains(missing, n) && !slices.ContainsFunc(ha.Instances, func(i cnpgsvc.CNPGHAInstance) bool { return i.Pod == n }) {
				missing = append(missing, n)
			}
		}
		total, want := len(ha.Instances), ha.DeclaredInstances
		switch {
		case want != nil && int64(ready) < *want:
			s := fmt.Sprintf("%d of %d declared instances ready", ready, *want)
			if len(missing) > 0 {
				s += "; no instance Pod observed for " + strings.Join(missing, ", ")
			}
			issues = append(issues, s)
		case want != nil && int64(ready) > *want:
			issues = append(issues, fmt.Sprintf("%d observed instances ready; %d instances declared", ready, *want))
		case total == 0:
			issues = append(issues, "no instance Pods")
		case ready < total:
			issues = append(issues, fmt.Sprintf("%d of %d instances not ready", total-ready, total))
		case want != nil:
			calm = append(calm, fmt.Sprintf("%d of %d declared instances ready", ready, *want))
		default:
			calm = append(calm, fmt.Sprintf("%d/%d observed instances ready", ready, total))
		}
	}
	if conflict {
		issues = append(issues, "primary labels disagree")
	}
	spread := pgHAZoneSpread(ha)
	if spread.singleZone {
		issues = append(issues, "every instance in one zone")
	}
	if spread.sharedNode {
		issues = append(issues, "instances share a Node")
	}
	if spread.known && len(spread.zones) > 1 {
		calm = append(calm, fmt.Sprintf("%d zones", len(spread.zones)))
	}
	pendingKnown, pending, _ := pgHAPendingRestart(live)
	if len(pending) > 0 {
		issues = append(issues, "restart pending on "+strings.Join(pending, ", "))
	}
	switch known, drifted := pgHAImageDrift(ha); {
	case len(drifted) == 1:
		issues = append(issues, "an instance Pod has a different image")
	case len(drifted) > 1:
		issues = append(issues, fmt.Sprintf("%d instance Pods have a different image", len(drifted)))
	case known:
		calm = append(calm, "images match")
	}
	if t := pgHAQuorumFact(ha.Quorum).Tone; t == ToneDegraded || t == ToneUnhealthy {
		issues = append(issues, "failover quorum does not hold")
	}
	protection := ""
	if ha.PDBs.State == "ok" {
		if i := slices.IndexFunc(ha.PDBs.Items, func(p cnpgsvc.CNPGHAPDB) bool { return p.Role == "primary" }); i >= 0 {
			protection = ha.PDBs.Items[i].Protection
		}
	}
	switch {
	case protection == "singleInstance":
		calm = append(calm, "single instance: a drain of its node waits")
	case protection == "blocking":
		issues = append(issues, "a drain of the primary's node may stall")
	case pgHAPDBFact(ha.PDBs).Tone == ToneDegraded:
		issues = append(issues, "disruption budgets missing")
	}
	expired := func(l cnpgsvc.CNPGHALease, what string) {
		if l.State == "ok" && l.Expired != nil && *l.Expired {
			issues = append(issues, what+" expired")
		}
	}
	expired(ha.PrimaryLease, "primary lease")
	expired(ha.OperatorLease, "operator lease")
	if o := ha.PrimaryLease.ControlledByCluster; ha.PrimaryLease.State == "ok" && o != nil && !*o {
		issues = append(issues, "primary lease not owned by this Cluster")
	}
	if ha.Jobs.State == "ok" {
		failed := 0
		for _, j := range ha.Jobs.Items {
			if j.Phase == "failed" {
				failed++
			}
		}
		if failed > 0 {
			issues = append(issues, plural(failed, "failed Job", "failed Jobs"))
		}
	}
	var unread []string
	check := func(s integration.ReadSource, what string) {
		if s.State == "denied" || s.State == "unavailable" || s.State == "error" {
			unread = append(unread, what)
		}
	}
	check(ha.Pods, "Pods")
	check(ha.Nodes, "zones")
	if ha.Quorum.Enabled {
		check(ha.Quorum.Object, "quorum")
	}
	check(ha.PDBs.ReadSource, "disruption budgets")
	check(ha.PrimaryLease.ReadSource, "primary lease")
	check(ha.OperatorLease.ReadSource, "operator lease")
	check(ha.Jobs.ReadSource, "Jobs")
	if !pendingKnown && !(ha.Pods.State == "ok" && len(ha.Instances) == 0) {
		unread = append(unread, "pending restarts")
	}
	parts := cond(len(issues) > 0, issues, calm)
	if len(unread) > 0 {
		parts = append(parts, "not read: "+strings.Join(unread, ", "))
	}
	if len(parts) == 0 {
		return "Nothing reported out of line", false
	}
	text = strings.Join(parts, " · ")
	if len(issues) == 0 && len(calm) == 0 {
		text = strings.ToUpper(text[:1]) + text[1:]
	}
	return text, len(issues) > 0
}

// pgHACertificate is a certificate with how soon it expires.
type pgHACertificate struct {
	cnpgsvc.CNPGHACertificate
	days  int
	dated bool
	fact
}

// pgHACertificates uses the Issues engine's thresholds: a certificate its
// owner renews is flagged from 30 days; the operator renews its own, so those
// only matter once renewal is overdue.
func pgHACertificates(certs []cnpgsvc.CNPGHACertificate, now time.Time) []pgHACertificate {
	const day = 24 * time.Hour
	var out []pgHACertificate
	for _, c := range certs {
		v := pgHACertificate{CNPGHACertificate: c}
		at := parseTime(c.ExpiresAt)
		if at.IsZero() {
			v.Unknown = true
			out = append(out, v)
			continue
		}
		left := at.Sub(now)
		v.dated, v.days, v.Tone = true, int(math.Floor(left.Hours()/24)), ToneHealthy
		switch {
		case left <= 0, c.Renewal == "user" && left < 7*day, c.Renewal == "operator" && left < day:
			v.Tone = ToneUnhealthy
		case c.Renewal == "user" && left < 30*day:
			v.Tone = ToneDegraded
		}
		out = append(out, v)
	}
	return out
}

// pgHACertificatesSummary is the nearest expiry and who renews them.
func pgHACertificatesSummary(certs []cnpgsvc.CNPGHACertificate, now time.Time) (text string, attention bool) {
	views := pgHACertificates(certs, now)
	if len(views) == 0 {
		return "No expiry reported by the operator", false
	}
	var nearest *pgHACertificate
	unreadable, user, operator := 0, false, false
	for i, v := range views {
		if v.Renewal == "user" {
			user = true
		} else {
			operator = true
		}
		// An unreadable expiry could be past already.
		attention = attention || !v.dated || v.Tone == ToneDegraded || v.Tone == ToneUnhealthy
		if !v.dated {
			unreadable++
		} else if nearest == nil || v.days < nearest.days {
			nearest = &views[i]
		}
	}
	parts := []string{plural(len(views), "certificate", "certificates")}
	if nearest != nil {
		if nearest.days < 0 {
			parts = append(parts, nearest.Secret+" expired")
		} else {
			parts = append(parts, fmt.Sprintf("nearest reported expiry in %d d (%s)", nearest.days, nearest.Secret))
		}
	}
	if unreadable > 0 {
		parts = append(parts, fmt.Sprintf("%d expiry unreadable", unreadable))
	}
	return strings.Join(append(parts, cond(user && operator, "some renewed by you", cond(user, "you renew them", "CloudNativePG renews them"))), " · "), attention
}

// pgHALeasePod is the Pod a Lease's holder names: leader election records
// "<pod>_<uuid>", a CNPG primary Lease the Pod alone.
func pgHALeasePod(holder string) string {
	if i := strings.IndexByte(holder, '_'); i > 0 {
		return holder[:i]
	}
	return holder
}

// ---- The four dimensions

// cnpgDimensions reads a cluster's health from each dimension's own source.
func cnpgDimensions(r *cnpgFleetRow, ha *cnpgsvc.CNPGClusterHAResponse, rt *cnpgsvc.CNPGClusterRuntimeResponse, rtErr error) []cnpgDimension {
	gap := pgHAReplicationGap(rt, rtErr)
	return []cnpgDimension{
		{cnpgServing, "Serving", pgHAServing(r, ha)},
		{cnpgReplicating, "Replication", pgHAReplication(r, ha, rt, gap)},
		{cnpgStoring, "Storage", pgHAStorage(r)},
		{cnpgProtecting, "Backups", pgHAProtection(r)},
	}
}

var pgHAHibernated = fact{Text: "hibernated", Source: "cnpg.io/hibernation annotation"}

func pgHAServing(r *cnpgFleetRow, ha *cnpgsvc.CNPGClusterHAResponse) fact {
	if r.Hibernated {
		return pgHAHibernated
	}
	routed := ha != nil && ha.RWEndpoints.State == "ok"
	if routed && len(ha.RWEndpoints.Pods) == 0 {
		return fact{Text: "not serving: no ready read-write endpoint", Tone: ToneUnhealthy, Source: "EndpointSlices of Service " + ha.RWEndpoints.Service}
	}
	name := r.currentPrimary()
	if name == "" {
		return fact{Text: "unassessed", Unknown: true, Source: "No current primary reported"}
	}
	i := slices.IndexFunc(r.Pods, func(p cnpgInstance) bool { return p.Name == name })
	switch {
	case i < 0 || r.Pods[i].Ready == nil:
		return fact{Text: "unassessed", Unknown: true, Source: "Instance Pods are not readable"}
	case !*r.Pods[i].Ready:
		return fact{Text: "primary not ready", Tone: ToneUnhealthy, Source: "Pod " + name + " readiness"}
	case !routed:
		return fact{Text: "primary ready", Tone: ToneHealthy, Source: "Pod " + name + " readiness (Service endpoints not readable)"}
	case !slices.Contains(ha.RWEndpoints.Pods, name):
		return fact{Text: "read-write endpoint not on the primary", Tone: ToneUnhealthy, Source: "EndpointSlices of Service " + ha.RWEndpoints.Service}
	}
	return fact{Text: "primary ready", Tone: ToneHealthy, Source: "Pod " + name + " ready and behind Service " + ha.RWEndpoints.Service}
}

func (r *cnpgFleetRow) problemsOf(reason string) []cnpgProblem {
	var out []cnpgProblem
	for _, p := range r.Problems {
		if p.Reason == reason {
			out = append(out, p)
		}
	}
	return out
}

// pgHAReplication: a standby measured far behind for the whole window
// outranks what the live read shows, so the verdict never reads calmer than
// the finding below it.
func pgHAReplication(r *cnpgFleetRow, ha *cnpgsvc.CNPGClusterHAResponse, rt *cnpgsvc.CNPGClusterRuntimeResponse, gap string) fact {
	gaps := r.problemsOf(cnpgReasonStandby)
	local := pgHALiveReplication(r, rt, gap)
	f := pgHAWithGaps(local, gaps)
	if !r.Hibernated && !r.Replica && r.Desired != nil && *r.Desired > 1 {
		f = pgHAMissingStandbys(r, ha, f, local, gaps, gap)
	}
	if lag := r.problemsOf(cnpgReasonLag); len(lag) > 0 {
		f.Text = cond(f.Unknown, "sustained lag", f.Text+" · sustained lag")
		f = f.worstOf(fact{Tone: cond(lag[0].Severity == cnpgCritical, ToneUnhealthy, ToneDegraded)})
		f.Source = lag[0].Title
	}
	return f
}

func pgHAMissingStandbys(r *cnpgFleetRow, ha *cnpgsvc.CNPGClusterHAResponse, f, local fact, gaps []cnpgProblem, gap string) fact {
	primary := r.currentPrimary()
	ready := map[string]bool{}
	expected := texts(r.Cluster.Object, "status", "instanceNames")
	switch {
	case primary == "":
		return f
	case ha != nil && ha.Pods.State == "ok":
		for _, i := range ha.Instances {
			ready[i.Pod] = i.Ready
		}
		if ha.ExpectedInstances != nil {
			expected = ha.ExpectedInstances
		}
	case r.PodReady != nil:
		for _, p := range r.Pods {
			ready[p.Name] = p.Ready != nil && *p.Ready
		}
	default:
		return f
	}
	var missing []string
	for _, n := range expected {
		if _, there := ready[n]; n != primary && !there {
			missing = append(missing, n)
		}
	}
	if gap != "" && len(missing) > 0 {
		var others []cnpgProblem
		for _, g := range gaps {
			if !slices.Contains(missing, g.Subject.Name) {
				others = append(others, g)
			}
		}
		f = f.worstOf(fact{Tone: ToneDegraded})
		f.Text = fmt.Sprintf("Expected %s %s %s not running", cond(len(missing) == 1, "standby", "standbys"), strings.Join(missing, ", "), cond(len(missing) == 1, "is", "are"))
		f.Source = "Instance Pods; streaming not measured: " + gap
		if len(others) > 0 {
			m := pgHAWithGaps(local, others)
			f.Text += " · " + m.Text
			f.Source = m.Source + "; " + f.Source
		}
	}
	standbyReady := false
	for n, ok := range ready {
		standbyReady = standbyReady || ok && n != primary
	}
	if ready[primary] && !standbyReady {
		f = f.worstOf(fact{Tone: ToneDegraded})
		f.Source += ". No ready standby to fail over to"
	}
	return f
}

// pgHAWithGaps: a standby another source saw receiving nothing keeps the
// verdict from reading calm or unassessed.
func pgHAWithGaps(f fact, gaps []cnpgProblem) fact {
	if len(gaps) == 0 {
		return f
	}
	var pods, titles []string
	tone := ToneDegraded
	for _, g := range gaps {
		pods, titles = append(pods, g.Subject.Name), append(titles, g.Title)
		if g.Severity == cnpgCritical {
			tone = ToneUnhealthy
		}
	}
	text := strings.Join(pods, ", ") + " not receiving WAL"
	f.Text = cond(f.Unknown, text, f.Text+" · "+text)
	f = f.worstOf(fact{Tone: tone})
	f.Source = strings.Join(titles, "; ")
	return f
}

// pgHALiveReplication adds what the primary's list cannot show on a replica
// cluster: the designated primary's own feed, which a calm local reading says
// nothing about.
func pgHALiveReplication(r *cnpgFleetRow, rt *cnpgsvc.CNPGClusterRuntimeResponse, gap string) fact {
	f := pgHALocalReplication(r, rt, gap)
	if !r.Replica || r.Hibernated {
		return f
	}
	if !f.Unknown || f.Text != "unassessed" {
		f.Text += " · upstream feed not assessed"
	}
	if f.Tone == ToneHealthy || f.Tone == ToneNeutral {
		f.Tone, f.Unknown = ToneNeutral, true
	}
	from := "an external cluster"
	if r.ReplicaSource != "" {
		from = "external cluster " + r.ReplicaSource
	}
	f.Source += ". The designated primary replays WAL from " + from + "; Radar does not assess that feed"
	return f
}

func pgHALocalReplication(r *cnpgFleetRow, rt *cnpgsvc.CNPGClusterRuntimeResponse, gap string) fact {
	switch {
	case r.Hibernated:
		return pgHAHibernated
	case r.Desired != nil && *r.Desired == 1:
		return fact{Text: "no standby", Source: "spec.instances is 1: there is no failover target"}
	case gap != "":
		return fact{Text: "unassessed", Unknown: true, Source: "Needs the primary’s pg_stat_replication: " + gap}
	}
	streaming, lag := streamingAndLag(cnpgPrimaryOf(rt).Status.Replication)
	if r.Desired == nil {
		return fact{Text: fmt.Sprintf("%d streaming", streaming), Unknown: true, Source: "spec.instances is not reported, so the expected standbys are unknown"}
	}
	// A standby whose Pod is gone is missing from the runtime read too, so the
	// denominator is what the Cluster asks for, never what is running.
	expected := max(0, int(*r.Desired)-1)
	f := fact{Tone: cnpgReplicationTone(streaming, expected, lag), Source: fmt.Sprintf("Primary’s pg_stat_replication against spec.instances %d", *r.Desired)}
	// replay_lag is the recent replay delay; it can stay high after a standby
	// caught up, so it is not "behind".
	delay := ""
	if lag != nil && cnpgLagTone(*lag) != ToneHealthy {
		delay = " · replay delay " + cnpgLag(*lag)
	}
	switch {
	case streaming < expected:
		f.Text = fmt.Sprintf("%d of %d expected standbys streaming%s", streaming, expected, delay)
	case delay != "":
		f.Text = fmt.Sprintf("%d of %d streaming%s", streaming, expected, delay)
	default:
		f.Text = fmt.Sprintf("%d of %d standbys streaming", streaming, expected)
	}
	return f
}

// pgHAStorage: WAL an inactive slot pins is a storage concern even while
// volume usage is unmeasured.
func pgHAStorage(r *cnpgFleetRow) fact {
	f := fact{Text: "Reading…", Unknown: true, Source: "Reading volume usage"}
	if d := r.Disk; d != nil {
		switch {
		case !d.Unknown:
			f = fact{Text: d.Text, Tone: d.Tone, Source: orDefault(d.Source, "Fullest volume")}
		case d.Source == cnpgNoPrometheus:
			f = fact{Text: d.Text, Unknown: true}
		default:
			f = fact{Text: strings.TrimSuffix(d.Text+": "+d.Source, ": "), Unknown: true, Source: d.Detail}
		}
	}
	slots := r.problemsOf(cnpgReasonSlot)
	if len(slots) == 0 {
		return f
	}
	const held = "WAL held by an inactive slot"
	out := f.worstOf(fact{Tone: ToneDegraded})
	if f.Unknown {
		out.Text = held
		out.Source = slots[0].Title + ". Volume usage: " + strings.TrimSuffix(f.Text+" · "+f.Source, " · ")
	} else {
		out.Text = f.Text + " · " + held
		out.Source = slots[0].Title + ". " + f.Source
	}
	return out
}

func pgHAProtection(r *cnpgFleetRow) fact {
	last, wal := r.LastBackup, r.WAL
	if wal.Tone == ToneUnhealthy {
		return fact{Text: "WAL archiving failing", Tone: ToneUnhealthy, Source: "ContinuousArchiving condition"}
	}
	if b := r.problemsOf("CNPGScheduleDestinationMissing"); len(b) > 0 {
		return fact{Text: b[0].Title, Tone: ToneDegraded, Source: orDefault(b[0].OriginDetail, "ScheduledBackup method against Cluster spec")}
	}
	switch {
	case r.Destination.Text == "No destination configured":
		return fact{Text: "no backup destination", Source: "Cluster spec"}
	case last.Tone == ToneUnhealthy || last.Tone == ToneDegraded:
		text := last.Text
		if last.At.IsZero() && wal.Tone == ToneHealthy {
			text = "CNPG reports archiving · " + strings.ToLower(text)
		}
		return fact{Text: text, Tone: last.Tone, Source: orDefault(last.Source, "Backups")}
	case last.Unknown:
		return fact{Text: "unassessed", Unknown: true, Source: orDefault(last.Source, last.Text)}
	case wal.Unknown:
		return fact{Text: "unassessed", Unknown: true, Source: "WAL archiving not reported"}
	}
	when := ""
	if !last.At.IsZero() {
		when = " · last backup " + ago(last.At)
	}
	if wal.Tone == ToneNeutral {
		return fact{Text: "Backup completed" + when, Tone: ToneHealthy, Source: orDefault(last.Source, "Backups")}
	}
	source := "ContinuousArchiving condition"
	if last.Source != "" {
		source += " · last backup: " + last.Source
	}
	return fact{Text: "CNPG reports archiving" + when, Tone: ToneHealthy, Source: source}
}
