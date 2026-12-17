package nativeui

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

const pageIssues = "page:issues"

// issuesView is the Issues page: the live queue of what is broken, critical
// first, with one issue open at a time.
type issuesView struct {
	scroll   ui.ScrollState
	data     issuesapi.Response
	err      error
	loaded   bool
	loading  bool
	gen      int
	at       time.Time
	severity map[issuesapi.Severity]bool // only these, when any
	open     string                      // issueKey of the open issue
	corr     *issueCorrelation
	focusID  string // an issue another page opened, by id, until the list has it
}

// issueSubjectKey can stand for an id in focusID: the first issue about the object.
func issueSubjectKey(kind, group, namespace, name string) string {
	return "subject:" + kind + "." + group + "/" + namespace + "/" + name
}

func newIssuesView() *issuesView {
	return &issuesView{severity: map[issuesapi.Severity]bool{}}
}

// issueCorrelation is the open issue as the per-resource read returns it:
// the same issue with the changes that preceded it and its timing corrected.
type issueCorrelation struct {
	key     string
	issue   *issuesapi.Issue
	status  string // empty when found; not_found, user_forbidden or read_error
	loading bool
	err     error
	gen     int
}

// issueKey names one occurrence of an issue: an id survives recurrence, and
// an answer for an earlier occurrence describes another window.
func issueKey(is issuesapi.Issue) string {
	return is.ID + "@" + is.FirstSeen.UTC().Format(time.RFC3339)
}

func (c *Client) Issues(ctx context.Context, namespaces []string) (issuesapi.Response, error) {
	var out issuesapi.Response
	err := c.do(ctx, http.MethodGet, "/issues", nsQuery(namespaces), &out)
	return out, err
}

type correlatedIssues struct {
	Issues            []issuesapi.Issue `json:"issues"`
	CorrelationStatus string            `json:"correlation_status"`
}

// IssueCorrelation reads one issue's subject with ?correlate=, which returns
// that issue with its recent changes.
func (c *Client) IssueCorrelation(ctx context.Context, is issuesapi.Issue) (correlatedIssues, error) {
	var out correlatedIssues
	ns := is.Namespace
	if ns == "" {
		ns = "_"
	}
	q := url.Values{"coverage": {"1"}, "correlate": {is.ID}}
	if is.Group != "" {
		q.Set("group", is.Group)
	}
	path := "/issues/resource/" + url.PathEscape(is.Kind) + "/" + url.PathEscape(ns) + "/" + url.PathEscape(is.Name)
	err := c.do(ctx, http.MethodGet, path, q, &out)
	return out, err
}

func (a *App) loadIssues() {
	v := a.issues
	v.gen++
	gen, nss := v.gen, a.selectedNamespaces()
	v.loading = true
	go func() {
		d, err := a.client.Issues(context.Background(), nss)
		a.post(func() {
			if gen != v.gen {
				return
			}
			v.loading = false
			if err != nil {
				v.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			v.data, v.err, v.loaded, v.at = d, nil, true, time.Now()
			if v.focusID != "" {
				for _, is := range v.data.Issues {
					if is.ID == v.focusID || issueSubjectKey(is.Kind, is.Group, is.Namespace, is.Name) == v.focusID {
						v.open = issueKey(is)
						break
					}
				}
				v.focusID = ""
			}
			if o := v.openIssue(); o != nil {
				a.correlateIssue(v, *o)
			}
		})
	}()
}

// openIssue is the open issue as the list has it, or nil when it left.
func (v *issuesView) openIssue() *issuesapi.Issue {
	for i := range v.data.Issues {
		if issueKey(v.data.Issues[i]) == v.open {
			return &v.data.Issues[i]
		}
	}
	return nil
}

func (a *App) toggleIssue(v *issuesView, is issuesapi.Issue) {
	k := issueKey(is)
	if v.open == k {
		v.open, v.corr = "", nil
		return
	}
	v.open, v.corr = k, nil
	a.correlateIssue(v, is)
}

func (a *App) correlateIssue(v *issuesView, is issuesapi.Issue) {
	k := issueKey(is)
	if v.corr == nil || v.corr.key != k {
		v.corr = &issueCorrelation{key: k}
	}
	cr := v.corr
	cr.gen++
	gen := cr.gen
	cr.loading = true
	go func() {
		out, err := a.client.IssueCorrelation(context.Background(), is)
		a.post(func() {
			if v.corr != cr || gen != cr.gen {
				return
			}
			cr.loading = false
			if err != nil {
				// The last answer stays; the section says the refresh failed.
				cr.err = err
				return
			}
			cr.err, cr.status = nil, out.CorrelationStatus
			cr.issue = nil
			if i := slices.IndexFunc(out.Issues, func(x issuesapi.Issue) bool { return x.ID == is.ID }); i >= 0 {
				cr.issue = &out.Issues[i]
			}
		})
	}()
}

// shown is the queue the severity chips leave.
func (v *issuesView) shown() []issuesapi.Issue {
	if len(v.severity) == 0 {
		return v.data.Issues
	}
	var out []issuesapi.Issue
	for _, is := range v.data.Issues {
		if v.severity[is.Severity] {
			out = append(out, is)
		}
	}
	return out
}

var issueCategoryLabels = map[string]string{
	"unschedulable": "Can't be scheduled", "quota_exceeded": "Quota exceeded",
	"admission_webhook_blocking": "Admission blocked", "queue_admission_blocked": "Queue admission blocked",
	"image_pull_failed": "Image pull failed", "container_waiting": "Container waiting",
	"init_container_failed": "Init container failed", "crashloop": "Crash loop", "oom_killed": "OOM killed",
	"liveness_probe_failed": "Health check failing", "readiness_failed": "Not ready for traffic",
	"workload_degraded": "Workload degraded", "high_restart": "High restart count", "pod_evicted": "Pod evicted",
	"device_unhealthy": "Device unhealthy", "missing_config_ref": "Missing reference",
	"pdb_blocks_evictions": "Evictions blocked", "secret_sync_failed": "Secret sync failed",
	"agent_configuration": "Agent configuration", "service_no_endpoints": "No endpoints",
	"service_mixed_backends": "Mixed Service backends", "ingress_backend_missing": "Ingress backend missing",
	"ingress_class_missing": "Ingress class missing", "load_balancer_pending": "Load balancer pending",
	"gateway_not_ready": "Gateway not ready", "gateway_route_invalid": "Gateway route invalid",
	"dns_failure": "DNS failure", "network_policy_denied": "Traffic denied by NetworkPolicy",
	"pvc_pending": "PVC pending", "pvc_lost": "PVC lost", "pv_failed": "PV failed",
	"pvc_resize_failed": "PVC resize failed", "volume_mount_failed": "Volume mount failed",
	"volume_access_mode_conflict": "Volume access conflict", "volume_faulted": "Volume faulted",
	"volume_degraded": "Volume degraded", "backup_failed": "Backup failed",
	"backup_target_unavailable": "Backup target unavailable", "backup_stalled": "Backup not progressing",
	"job_failed": "Job failed", "cronjob_failed": "CronJob needs attention", "batch_run_stopped": "Run stopped by Kueue",
	"rollout_stalled": "Rollout stalled", "hpa_limited_or_failed": "Autoscaling limited",
	"rbac_forbidden": "Permission denied", "certificate_not_ready": "Certificate not ready",
	"certificate_renewal_failed": "Certificate renewal failed", "pod_security_violation": "Pod Security blocked",
	"node_not_ready": "Node not ready", "node_fault": "Node fault", "node_provisioning_failed": "Node provisioning failed",
	"apiservice_unavailable": "API extension unavailable", "crossplane_reconcile_failed": "Crossplane reconcile failed",
	"termination_stuck": "Stuck terminating", "operator_condition_failed": "Controller reports a problem",
	"gitops_resource_warning": "GitOps resource warning", "gitops_sync_failed": "GitOps sync failed",
	"gitops_render_failed": "GitOps render failed", "gitops_spec_invalid": "GitOps spec invalid",
	"gitops_operation_failed": "GitOps operation failed", "gitops_out_of_sync": "GitOps out of sync",
	"gitops_health_degraded": "GitOps health degraded", "gitops_stale": "GitOps comparisons stale",
	"helm_release_failed": "Helm release failed", "webhook_backend_down": "Webhook backend down",
	"control_plane_not_ready": "Control plane not ready", "machine_not_ready": "Machine not ready", "unknown": "Unknown",
}

// issueReasonTitles name reasons filed under a category whose label names a
// different operation.
var issueReasonTitles = map[string]string{
	"NodeCertificateExpiry": "Node certificates need attention", "FlaggerCanaryFailed": "Canary rollout failed",
	"UpgradePlanInvalid": "Upgrade Plan is not valid", "InvalidSchedule": "Scheduling error reported",
	"UnparseableSchedule": "Scheduling error reported", "UnParseableCronJobSchedule": "Scheduling error reported",
	"UnknownTimeZone": "Time zone error reported", "MissSchedule": "Missed schedule reported",
	"TooManyMissedTimes": "Missed schedules reported", "CNPGWALArchivingFailing": "WAL archiving failing",
	"CNPGLastBackupFailed": "Latest backup failed", "CNPGScheduleDestinationMissing": "Backup schedule has no destination",
	"CNPGInstanceReadinessMismatch": "Instance Pods contradict Cluster readiness",
	"CNPGPrimaryLabelMismatch":      "Primary Pod label contradicts Cluster status",
	"CNPGScheduledRunNoBackup":      "No successful backup since a scheduled run",
	"BackupPartiallyFailed":         "Backup partially failed", "BackupValidationFailed": "Backup rejected by Velero",
	"RestoreFailed": "Restore failed", "RestorePartiallyFailed": "Restore partially failed",
	"RestoreValidationFailed": "Restore rejected by Velero", "ScheduleValidationFailed": "Schedule rejected by Velero",
	"BackupRepositoryNotReady": "Backup repository not ready", "VeleroRunStalled": "Velero run not progressing",
	"VeleroServerNotRunning": "Velero server not running", "VeleroScheduleLate": "Velero schedule late",
	"VeleroScheduleCannotRun": "Velero schedule cannot run", "VeleroScheduleHeld": "Velero schedule held",
	"VeleroScheduleNotValidated":        "Velero schedule not validated",
	"VeleroLocationValidationOverdue":   "Storage location validation overdue",
	"BackupRepositoryMaintenanceFailed": "Repository maintenance failing",
	"KueueAdmissionCheckRejected":       "Admission check rejected the run", "KueueClusterQueueInactive": "ClusterQueue admits nothing",
	"KueueClusterQueueMissing": "ClusterQueue missing", "KueueLocalQueueMissing": "LocalQueue missing",
	"KueueRequeuingLimitExceeded":       "Kueue stopped retrying the run",
	"KueueMaximumExecutionTimeExceeded": "Run hit its maximum execution time",
	"KueueDeactivatedByKueue":           "Kueue withdrew the run",
	"KueueResourceUnavailable":          "Queue offers no quota for a requested resource",
	"KueueNamespaceNotEligible":         "Queue doesn't admit this namespace", "KueueInvalidWorkload": "Kueue can't admit the run's spec",
	"AgentSandboxTemplateNotFound": "Warm pool template not found", "AgentSandboxNotReported": "Controller has not reported on it",
	"KagentNoPreparedRevision": "No session can start", "KagentChangeBlocked": "Latest change blocked",
	"KagentChangeFailed": "Latest change failed", "KagentPreparationRetrying": "Golden build failing, kagent retrying",
	"KagentPreparationFailed": "Sandbox preparation failed", "KagentWorkerPoolMissing": "WorkerPool not found",
	"KagentNotReady": "kagent reports it not ready", "KagentNotReported": "kagent has not reported on it",
	"KagentEgressNotApplied": "Egress grants not applied", "KagentModelConfigRejected": "ModelConfig not accepted",
	"KagentAPIKeySecretMissing":         "API key Secret or key missing",
	"KagentModelConfigReferenceMissing": "ModelConfig reference missing", "KagentToolDiscoveryFailed": "Tool discovery failed",
}

var issueGroupLabels = map[string]string{
	"scheduling": "Scheduling", "startup": "Startup", "runtime": "Runtime", "configuration": "Configuration",
	"networking": "Networking", "storage": "Storage", "scaling": "Scaling", "security": "Security",
	"control_plane": "Control plane", "unknown": "Unknown",
}

func humanizeEnum(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func issueTitle(is issuesapi.Issue) string {
	if t, ok := issueReasonTitles[is.Reason]; ok {
		return t
	}
	if t, ok := issueCategoryLabels[string(is.Category)]; ok {
		return t
	}
	return humanizeEnum(string(is.Category))
}

func issueGroupLabel(g issuesapi.CategoryGroup) string {
	if t, ok := issueGroupLabels[string(g)]; ok {
		return t
	}
	return humanizeEnum(string(g))
}

func diagnosticRoleLabel(role string) string {
	switch role {
	case "candidate":
		return "Possible cause"
	case "affected":
		return "Affected"
	case "rollup":
		return "Grouped"
	}
	return "Context"
}

var diagnosticFactLabels = map[string]string{
	"explicit_reference": "Missing reference", "node_startup_corroboration": "Same-node failures",
	"evicted_from_node": "Evicted by node", "owner_rollup": "Grouped resources", "selected_backend_issue": "Backend pods",
	"service_config_mismatch": "Service config", "service_env_reference": "Referenced service",
	"probe_target_mismatch": "Probe target", "blocked_init_container": "Init container", "restart_cause": "Restart evidence",
	"pod_template_divergence": "Pod/template differences", "node_blast_radius": "Affected workloads",
	"pvc_blast_radius": "Blocked pods", "apiservice_hpa": "Stalled autoscalers", "secret_not_ready": "Dependent pods",
	"admission_webhook_backend": "Admission dependency", "network_policy_isolates": "Affected resources",
	"tls_certificate_consumers": "Used for TLS by", "device_node": "Node", "node_fault_accelerator_pods": "GPU pods on this node",
	"kueue_admission": "Kueue admission", "kueue_queue": "Queue", "kueue_affected_runs": "Blocked runs",
	"velero_late_schedules": "Missed runs", "velero_rejected_runs": "Rejected runs", "kueue_admission_check": "Admission check",
	"kueue_provisioning_request": "Provisioning request", "karpenter_pool_provisioning": "Karpenter NodePool",
	"karpenter_pinned_pool": "Karpenter NodePool",
}

func diagnosticFactLabel(t string) string {
	if l, ok := diagnosticFactLabels[t]; ok {
		return l
	}
	return strings.ReplaceAll(t, "_", " ")
}

// incidentParentLabel is honest per fact type: a declared edge is a cause, a
// shared node is only related.
func incidentParentLabel(factType, confidence string) string {
	switch factType {
	case "pvc_blast_radius", "secret_not_ready", "admission_webhook_backend", "kueue_queue":
		return "Caused by"
	case "apiservice_hpa":
		return "Likely cause"
	case "node_blast_radius":
		return "Related"
	}
	if confidence == "high" {
		return "Caused by"
	}
	return "Possible cause"
}

func affectedSummary(af issuesapi.Affected) string {
	var parts []string
	add := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, plural(n, one, many))
		}
	}
	add(af.Pods, "pod", "pods")
	add(af.Workloads, "workload", "workloads")
	add(af.Services, "service", "services")
	add(af.PVCs, "PVC", "PVCs")
	add(af.Nodes, "node", "nodes")
	return strings.Join(parts, " · ")
}

// issueMessageParts splits an image-pull message into a short headline and
// the runtime's own text; other messages are already a headline.
func issueMessageParts(is issuesapi.Issue) (headline, detail string) {
	raw := is.Message
	pull := is.Category == "image_pull_failed" || imagePullReason(is.Reason)
	if !pull || raw == "" {
		return raw, ""
	}
	lower := strings.ToLower(raw)
	cause := ""
	switch {
	case containsAny(lower, "not found", "notfound", "manifest unknown", "no such image", "no such manifest"):
		cause = "Image not found"
	case containsAny(lower, "unauthorized", "forbidden", "denied", "401", "403", "authentication required"):
		cause = "Not authorized to pull image"
	case containsAny(lower, "no such host", "i/o timeout", "timeout", "connection refused", "dial tcp"):
		cause = "Registry unreachable"
	case containsAny(lower, "toomanyrequests", "too many requests", "rate limit"):
		cause = "Registry rate-limited"
	}
	if cause == "" {
		return raw, ""
	}
	if _, rest, ok := strings.Cut(raw, `image "`); ok {
		if ref, _, ok := strings.Cut(rest, `"`); ok {
			cause += ": " + ref
		}
	}
	if cause == raw {
		return raw, ""
	}
	return cause, raw
}

func imagePullReason(r string) bool {
	return containsAny(strings.ToLower(r), "imagepull", "errimage", "invalidimagename", "imageinspect")
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// uncheckedLines says which sources Radar couldn't check, so issues from them
// may be missing.
func uncheckedLines(sources []issuesapi.UncheckedSource) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range sources {
		add(uncheckedLine(s))
	}
	return out
}

func uncheckedLine(s issuesapi.UncheckedSource) string {
	var kinds []string
	for _, k := range s.Kinds {
		if n := k.Kind + "s"; !slices.Contains(kinds, n) {
			kinds = append(kinds, n)
		}
	}
	names := nameList(kinds)
	switch {
	case s.Source == "helm":
		where := ""
		switch len(s.Namespaces) {
		case 0:
		case 1:
			where = "in " + s.Namespaces[0] + " "
		default:
			where = "in " + plural(len(s.Namespaces), "namespace", "namespaces") + " (" + nameList(s.Namespaces) + ") "
		}
		missing := "failed or stuck releases may be missing"
		if where != "" {
			missing = "failed or stuck releases there may be missing"
		}
		switch s.Reason {
		case "collector_access_denied":
			return "Helm releases " + where + "couldn't be checked because Radar's service account isn't allowed to impersonate users, so " + missing + "."
		case "collection_disabled_by_policy":
			return "Helm releases " + where + "weren't checked because Secrets aren't collected on this cluster (rbac.secretAccess: none), so " + missing + "."
		case "caller_access_denied":
			return "Radar can't read Helm's release Secrets " + orDefault(strings.TrimSpace(where), "here") + ", so " + missing + "."
		}
		return "Helm releases " + where + "couldn't be checked, so " + missing + "."
	case names != "":
		switch s.Reason {
		case "caller_access_denied":
			if s.Source == "kueue" {
				return "You can't read " + names + ", so Radar can't tell you whether a queue your runs wait on is stopped on purpose or broken."
			}
			return "You can't read " + names + ", so Radar didn't check the issues that depend on them."
		case "kind_sync_pending":
			return "Still loading " + names + ", so their issues may be missing."
		case "kind_sync_failed":
			return names + " couldn't be loaded, so their issues may be missing."
		}
		return names + " couldn't be checked, so their issues may be missing."
	}
	switch s.Source {
	case "resources":
		return "Some resources couldn't be checked, so their issues may be missing."
	case "custom_resources":
		if s.Reason == "kind_sync_pending" {
			return "Custom resources are still loading, so failing ones may be missing."
		}
		return "Custom resources couldn't be checked, so failing ones may be missing."
	case "karpenter":
		return "Karpenter resources couldn't be checked, so NodePool and NodeClaim issues may be missing."
	case "kueue":
		return "Kueue resources couldn't be checked, so blocked runs and broken queues may be missing."
	}
	return "Some issue checks couldn't run, so issues may be missing."
}

// nameList is "A", "A and B", "A, B and C" or "A, B and 4 more".
func nameList(names []string) string {
	switch n := len(names); {
	case n == 0:
		return ""
	case n == 1:
		return names[0]
	case n <= 3:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	default:
		return strings.Join(names[:2], ", ") + " and " + plural(n-2, "more", "more")
	}
}
