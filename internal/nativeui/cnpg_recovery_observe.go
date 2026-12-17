package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

// What follows a restore: where it stands, and what is left once it is done.

type pgRecRestoreState int

const (
	pgRecProgressing pgRecRestoreState = iota
	pgRecCompleted
	pgRecFailed
	pgRecUnobservable
)

type pgRecObservation struct {
	state         pgRecRestoreState
	title, detail string
	tone          Tone
	// pod and container are whose logs explain the current step.
	pod, container string
	pods           []cnpgsvc.CNPGRecoveryPod
}

var (
	pgRecFailingPhase = regexp.MustCompile(`(?i)unrecoverable|unable to|cannot|error|failed`)
	pgRecCrashReasons = []string{"CrashLoopBackOff", "Error", "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError", "CreateContainerError"}
	pgRecJobRoles     = []string{"full-recovery", "snapshot-recovery"}
)

func pgRecExited(c cnpgsvc.CNPGContainerState) bool {
	return c.State == "terminated" && c.ExitCode != nil && *c.ExitCode != 0
}

func pgRecFailingContainer(p cnpgsvc.CNPGRecoveryPod) *cnpgsvc.CNPGContainerState {
	for _, c := range slices.Concat(p.InitContainers, p.Containers) {
		if (c.State == "waiting" && slices.Contains(pgRecCrashReasons, c.Reason)) || pgRecExited(c) {
			return &c
		}
	}
	return nil
}

// pgRecActiveContainer leaves out a running init container, which is a
// restartable sidecar (the plugin's) and not the step in progress.
func pgRecActiveContainer(p cnpgsvc.CNPGRecoveryPod) *cnpgsvc.CNPGContainerState {
	for _, c := range p.InitContainers {
		if c.State == "waiting" || c.State == "unknown" || pgRecExited(c) {
			return &c
		}
	}
	for _, c := range p.Containers {
		if c.State == "running" {
			return &c
		}
	}
	if len(p.Containers) > 0 {
		return &p.Containers[0]
	}
	return nil
}

// pgRecIsRecoveryJob says a Cluster's Job restores data: by its role, or, read
// without one, by the <instance>-<role> name CloudNativePG gives it. A
// replica's join, initdb or a major upgrade say nothing about a restore.
func pgRecIsRecoveryJob(name, role string) bool {
	if role != "" {
		return slices.Contains(pgRecJobRoles, role)
	}
	return slices.ContainsFunc(pgRecJobRoles, func(r string) bool { return strings.HasSuffix(name, "-"+r) })
}

func pgRecPodsRead(r cnpgsvc.CNPGRecoveryResponse) bool { return r.Coverage["pods"].State == "ok" }

// pgRecPrimaryUp says the restored primary is up. CloudNativePG starts the
// first instance only after the recovery Job succeeded, so a ready instance
// Pod is enough, and it stays true when the cluster later loses a replica.
func pgRecPrimaryUp(r cnpgsvc.CNPGRecoveryResponse) bool {
	return pgRecPodsRead(r) && slices.ContainsFunc(r.Pods, func(p cnpgsvc.CNPGRecoveryPod) bool { return p.Kind == "instance" && p.Ready })
}

func pgRecJoin(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// pgRecObserve is where a restore stands, from the recovery snapshot alone.
// Only recovery Jobs and their Pods count, as the panel stays for the Cluster's
// whole life. A completed recovery Job or a ready instance completes it, so a
// later switchover or failed join never reopens it; a missing Pod permission
// never reads as progress or failure.
func pgRecObserve(r cnpgsvc.CNPGRecoveryResponse) pgRecObservation {
	var jobs []cnpgsvc.CNPGRecoveryJob
	role := map[string]string{}
	for _, j := range r.Jobs {
		role[j.Name] = j.Role
		if pgRecIsRecoveryJob(j.Name, j.Role) {
			jobs = append(jobs, j)
		}
	}
	var o pgRecObservation
	starting := ""
	for _, p := range r.Pods {
		switch {
		case p.Kind == "job" && p.Job != "" && pgRecIsRecoveryJob(p.Job, role[p.Job]):
			o.pods = append(o.pods, p)
		case p.Kind == "instance" && !p.Ready && starting == "":
			starting = p.Name
		}
	}
	c := r.Cluster
	podsRead, podsGrant := pgRecPodsRead(r), grantText(r.Coverage["pods"].Grant)
	count := func(suffix string) string {
		if c.ReadyInstances == nil || c.Instances == nil {
			return ""
		}
		return fmt.Sprintf("%d/%d %s", *c.ReadyInstances, *c.Instances, suffix)
	}
	set := func(state pgRecRestoreState, tone Tone, title, detail string) pgRecObservation {
		o.state, o.tone, o.title, o.detail = state, tone, title, detail
		return o
	}
	for _, j := range jobs {
		if j.FailedWith == "" {
			continue
		}
		for _, p := range o.pods {
			if p.Job == j.Name {
				o.pod = p.Name
				if f := pgRecFailingContainer(p); f != nil {
					o.container = f.Name
				}
				break
			}
		}
		return set(pgRecFailed, ToneUnhealthy, "Recovery Job "+j.Name+" failed", j.FailedWith)
	}
	finished := ""
	for _, j := range jobs {
		// A full recovery Job runs PostgreSQL until recovery ends. A snapshot
		// recovery Job without a WAL source only puts the files in place, so it
		// proves nothing.
		full := j.Role == "full-recovery" || (j.Role == "" && strings.HasSuffix(j.Name, "-full-recovery"))
		if (j.Complete || j.Succeeded > 0) && (full || (r.Recovery != nil && r.Recovery.Source != "")) {
			finished = j.Name
			break
		}
	}
	up := pgRecPrimaryUp(r) || (c.ReadyInstances != nil && *c.ReadyInstances >= 1)
	if finished != "" || up {
		return set(pgRecCompleted, ToneHealthy, "Restore completed", pgRecJoin(cond(!up, "Recovery Job "+finished+" completed", ""), count("instances ready"), c.Phase))
	}
	if c.Phase != "" && c.Phase != cnpgPhaseHealthy && pgRecFailingPhase.MatchString(c.Phase) {
		detail := c.PhaseReason
		if detail == "" && c.Ready != nil {
			detail = c.Ready.Message
		}
		return set(pgRecFailed, ToneUnhealthy, c.Phase, detail)
	}
	for _, p := range o.pods {
		if f := pgRecFailingContainer(p); f != nil {
			o.pod, o.container = p.Name, f.Name
			return set(pgRecProgressing, ToneDegraded, "Recovery attempt failing in "+p.Name,
				f.Name+": "+orDefault(pgRecJoin(f.Reason, f.Message), "exited with an error")+". The Job retries; its logs say why.")
		}
	}
	for _, p := range o.pods {
		if p.Phase != "Running" && p.Phase != "Pending" {
			continue
		}
		o.pod = p.Name
		step := ""
		if active := pgRecActiveContainer(p); active != nil {
			o.container, step = active.Name, active.Name+" "+active.State
		}
		return set(pgRecProgressing, ToneNeutral, "Restoring the base backup and replaying WAL", pgRecJoin(p.Name, step, c.Phase))
	}
	if !podsRead && c.Phase == "" {
		detail := "The Cluster has not reported a phase yet"
		if podsGrant != "" {
			detail = "Following the restore needs " + podsGrant
		}
		return set(pgRecUnobservable, ToneNeutral, "Progress not visible", detail)
	}
	if starting != "" {
		o.pod, o.container = starting, "postgres"
	}
	unseen := ""
	if !podsRead {
		unseen = "Pods not visible"
		if podsGrant != "" {
			unseen += " (needs " + podsGrant + ")"
		}
	}
	title := "Waiting for the recovery to start"
	if slices.ContainsFunc(o.pods, func(p cnpgsvc.CNPGRecoveryPod) bool { return p.Phase == "Succeeded" }) {
		title = "Recovery finished; starting the restored instances"
	}
	return set(pgRecProgressing, ToneNeutral, title, pgRecJoin(c.Phase, count("ready"), unseen))
}

// pgRecPermission is what the restore capability means for the dialog. A
// failed check blocks nothing: the server dry-run at review has the final say.
func pgRecPermission(ns string, l loaded[integration.ActionCapability]) (blocked, pending, unchecked string) {
	switch {
	case l.ok && l.data.Allowed:
		return "", "", ""
	case l.ok && l.data.Permission == "denied":
		return "Restoring creates a Cluster in " + ns + ", which needs " + orDefault(grantText(l.data.Grant), "create clusters (postgresql.cnpg.io)") + ".", "", ""
	case l.ok:
		return orDefault(l.data.Reason, "Restoring is not available right now."), "", ""
	case l.err != nil:
		return "", "", "Whether you may create a Cluster in " + ns + " could not be checked (" + l.err.Error() + "); the review step will tell."
	}
	return "", "Checking whether you may create a Cluster in " + ns + "…", ""
}

type pgRecStep struct {
	id, label, state, note string // state is done, partial, todo or unknown
}

// pgRecBackupStep is what a Cluster spec declares for protection. Snapshots or
// base backups alone are partial: they give no point-in-time recovery.
func pgRecBackupStep(cluster map[string]any) pgRecStep {
	s := pgRecStep{id: "backup", label: "Set up and verify backups and WAL archiving", state: "partial"}
	if cluster == nil {
		s.state, s.note = "unknown", "Its backup configuration was not read"
		return s
	}
	d := cnpgrules.ParseBackupDeclaration(pgCluster(cluster))
	p, _ := d.BarmanPlugin()
	switch {
	case (p.WALArchiver && p.ObjectStore != "") || d.InTreeDestination != "":
		s.note = "WAL archiving is configured. Verify uploads and complete a new base backup; configuration alone does not prove protection."
	case p.WALArchiver:
		s.note = "The Barman plugin is set as WAL archiver but names no ObjectStore (parameters.barmanObjectName), so WAL has nowhere to go"
	case p.ObjectStore != "":
		s.note = "An ObjectStore is declared, but not as the WAL archiver, so no point-in-time recovery"
	case d.SnapshotsConfigured:
		s.note = "Volume snapshots declared, but no WAL archiving, so no point-in-time recovery"
	default:
		s.state, s.note = "todo", "It has no backup destination or WAL archiving yet"
	}
	return s
}

// pgRecNextSteps is what is left once a restored cluster is healthy. Radar
// cannot tell whether applications moved.
func pgRecNextSteps(validated bool, cluster map[string]any) []pgRecStep {
	validate := pgRecStep{id: "validate", label: "Record what you checked", state: "todo"}
	if validated {
		validate.state, validate.note = "done", "A validation note is recorded"
	}
	return []pgRecStep{{id: "connect", label: "Point applications at it", state: "unknown", note: "Radar cannot tell which applications use it"}, validate, pgRecBackupStep(cluster)}
}
