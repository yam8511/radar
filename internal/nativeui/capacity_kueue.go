package nativeui

import (
	"strconv"
	"strings"

	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/resourcecontext"
)

// Kueue admission on Capacity (web/src/components/capacity/KueueAdmissionSection.tsx):
// four populations kept apart so declared demand, reserved quota and current
// Pod requests are never counted twice.

const capKueueVisibleReasons = 6

// capKueueUI is what the card's disclosures hold open.
type capKueueUI struct {
	allReasons, workloads, notWaiting, admitted bool
}

// capKueueCoverageCertainty is the web UI's kueueCoverageCertainty: Capacity
// is cluster-wide, so any narrowing or a partial read makes totals a lower
// bound.
func capKueueCoverageCertainty(cov *resourceapi.Coverage) capacityapi.Certainty {
	if cov == nil {
		return capacityapi.CertaintyUnknown
	}
	if cov.Status == resourceapi.CoverageComplete && cov.Scope.Type == resourceapi.ScopeAllNamespaces && len(cov.NarrowedBy) == 0 {
		return capacityapi.CertaintyExact
	}
	return capacityapi.CertaintyLowerBound
}

func capNarrowedBy(cov *resourceapi.Coverage, n resourceapi.Narrowing) bool {
	if cov == nil {
		return false
	}
	for _, x := range cov.NarrowedBy {
		if x == n {
			return true
		}
	}
	return false
}

// capKueueCoverageSummary is the web UI's kueueCoverageSummary.
func capKueueCoverageSummary(cov *resourceapi.Coverage, readErr *resourceapi.ReadError) string {
	if readErr != nil {
		return readErr.Error
	}
	if cov == nil {
		return "Kueue Workloads were not observed"
	}
	if capKueueCoverageCertainty(cov) == capacityapi.CertaintyExact {
		return "All cluster namespaces observed for Kueue Workloads"
	}
	var parts []string
	for _, s := range []string{coverageNotice(*cov, "Workloads"), coverageNarrowed(*cov)} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if capNarrowedBy(cov, resourceapi.NarrowedByUserAccess) {
		parts = append(parts, "Scoped to namespaces your identity can list Workloads in.")
	}
	if capNarrowedBy(cov, resourceapi.NarrowedByNamespacePin) {
		parts = append(parts, "Radar is pinned to one namespace (--namespace-scope).")
	}
	if len(parts) == 0 {
		return "Lower-bound count across observed namespaces."
	}
	return strings.Join(parts, " ")
}

// capKueueNotices are the warnings above the card's tables.
func capKueueNotices(k *capacityapi.KueueAdmissionOverview) []string {
	var out []string
	cov := k.WorkloadsCoverage
	if cov != nil {
		for _, s := range []string{coverageNotice(*cov, "Workloads"), coverageNarrowed(*cov)} {
			if s != "" {
				out = append(out, s)
			}
		}
		if cov.Status == resourceapi.CoverageComplete && capNarrowedBy(cov, resourceapi.NarrowedByUserAccess) {
			out = append(out, "Kueue counts cover only the namespaces your identity can list Workloads in; totals are lower bounds.")
		}
		if cov.Status == resourceapi.CoverageComplete && capNarrowedBy(cov, resourceapi.NarrowedByNamespacePin) {
			out = append(out, "Radar is pinned to one namespace (--namespace-scope); Kueue Workloads elsewhere are not read.")
		}
	}
	if s := capKueueUnresolvedQueues(k); s != "" {
		out = append(out, s)
	}
	return out
}

func capKueueUnresolvedQueues(k *capacityapi.KueueAdmissionOverview) string {
	if k.LocalQueuesError != nil {
		return "LocalQueues could not be read (" + k.LocalQueuesError.Error + "); ClusterQueue links are shown only where a Workload already reports a reservation."
	}
	set := k.SubmissionUnresolved
	if set == nil {
		return ""
	}
	where := "some namespaces"
	switch {
	case set.Extent == resourceapi.ExtentAll:
		where = "any namespace where Workloads were read"
	case len(set.Names) > 0 && len(set.Names) <= 3 && len(set.Names) == set.Count:
		where = strings.Join(set.Names, ", ")
	}
	return "LocalQueues were not read in " + where + ", so unreserved Workloads there cannot be mapped to a ClusterQueue."
}

// capIsGPUKey is the web UI's isGpuResourceKey.
func capIsGPUKey(key string) bool {
	return strings.HasSuffix(key, "/gpu") || strings.HasSuffix(key, "/gpu.shared") || key == "nvidia.com/vgpu" ||
		strings.HasPrefix(key, "nvidia.com/mig-") || strings.HasPrefix(key, "gpu.intel.com/") ||
		strings.HasPrefix(key, "nvidia.com/gpumem") || strings.HasPrefix(key, "nvidia.com/gpucores") ||
		strings.HasPrefix(key, "volcano.sh/vgpu") || strings.HasPrefix(key, "hami.io/")
}

// capKueueGPUEntry names one GPU key in its own units, so distinct
// accelerators are never added together.
func capKueueGPUEntry(key, raw string) string {
	n, ok := capParseQuantity(raw)
	qty := raw
	if ok && n > 0 {
		qty = capLocaleNumber(n)
	}
	switch {
	case key == "nvidia.com/gpu":
		return qty + " " + cond(ok && n == 1, "GPU", "GPUs")
	case strings.HasPrefix(key, "nvidia.com/mig-"):
		return qty + " MIG " + strings.TrimPrefix(key, "nvidia.com/mig-")
	case capWholeOrMigGPU(key):
		return qty + " " + key
	}
	return capFormatQuantity(key, raw) + " " + key
}

// capLocaleNumber is toLocaleString of a number: grouped, up to three
// decimals.
func capLocaleNumber(n float64) string {
	whole := int64(n)
	s := groupedInt(int(whole))
	if frac := n - float64(whole); frac > 0.0005 {
		f := strconv.FormatFloat(frac, 'f', 3, 64)
		s += strings.TrimRight(strings.TrimPrefix(f, "0"), "0")
	}
	return s
}

func capSortedKeys(r capacityapi.ResourceVector) []string {
	keys := make([]string, 0, len(r))
	for k := range r {
		keys = append(keys, k)
	}
	return sortedResources(keys)
}

// capKueueGPU is the web UI's formatKueueGpuResources, "" without GPU keys.
func capKueueGPU(o *capacityapi.QuantityObservation) string {
	if o == nil {
		return ""
	}
	var parts []string
	for _, k := range capSortedKeys(o.Resources) {
		if capIsGPUKey(k) {
			parts = append(parts, capKueueGPUEntry(k, o.Resources[k]))
		}
	}
	return strings.Join(parts, " · ")
}

// capKueueDemand is the web UI's formatKueueResourceDemand: GPU units first,
// else CPU and memory, so non-GPU queues are not blank.
func capKueueDemand(o *capacityapi.QuantityObservation) (text string, gpu bool) {
	if o == nil {
		return "", false
	}
	if g := capKueueGPU(o); g != "" {
		return g, true
	}
	return capQuantityText(o, 2), false
}

// capKueueAllResources is the web UI's formatKueueAllResources, for tooltips.
func capKueueAllResources(o *capacityapi.QuantityObservation, max int) string {
	if o == nil || len(o.Resources) == 0 {
		return ""
	}
	keys := capSortedKeys(o.Resources)
	var parts []string
	for i, k := range keys {
		if i == max {
			parts = append(parts, "+"+strconv.Itoa(len(keys)-max))
			break
		}
		raw := o.Resources[k]
		switch {
		case capIsGPUKey(k):
			parts = append(parts, capKueueGPUEntry(k, raw))
		case k == "cpu" || k == "memory":
			parts = append(parts, capFormatQuantity(k, raw))
		default:
			parts = append(parts, capFormatQuantity(k, raw)+" "+k)
		}
	}
	return strings.Join(parts, " · ")
}

// capKueueAttentionTone is the web UI's attentionToStatusTone.
func capKueueAttentionTone(attention resourcecontext.KueueAttention, stale bool) string {
	if stale {
		return "unknown"
	}
	switch attention {
	case "action_needed":
		return "alert"
	case "waiting":
		return "degraded"
	case "unknown":
		return "unknown"
	case "none":
		return "healthy"
	}
	return "neutral"
}

// capKueueStateLabel and capKueueSeverity are the web UI's
// kueueAdmissionStatePresentation.
func capKueueStateLabel(code string) string {
	if l, ok := kueueStates[code]; ok {
		return l
	}
	return code
}

func capKueueSeverity(attention resourcecontext.KueueAttention, stale bool) string {
	if stale {
		return "neutral"
	}
	switch attention {
	case "action_needed":
		return "alert"
	case "unknown":
		return "info"
	}
	return "neutral"
}

// capKueueHint is the web UI's kueueAdmissionStateHint.
func capKueueHint(state resourcecontext.KueueAdmissionCode, attention resourcecontext.KueueAttention) string {
	if state == "deactivated" && attention == "unknown" {
		return "The Workload doesn't say whether Kueue or a person deactivated it. The earlier eviction it still reports may or may not be why."
	}
	return kueueHints[string(state)]
}

// capKueuePrimaryFact is the fact that explains the Workload's state.
func capKueuePrimaryFact(w capacityapi.KueueAdmissionWorkload) *resourcecontext.KueueAdmissionFact {
	adm := w.Admission
	for _, f := range []*resourcecontext.KueueAdmissionFact{adm.Inactive, adm.Blocker, adm.Disruption} {
		if f != nil && f.Code == adm.State {
			return f
		}
	}
	for _, f := range []*resourcecontext.KueueAdmissionFact{adm.Blocker, adm.Inactive, adm.Disruption} {
		if f != nil {
			return f
		}
	}
	return nil
}

// capKueueQueueMissing is the web UI's isLocalQueueConfirmedMissing: true
// only when the LocalQueue was disproved, never while it could be unread.
func capKueueQueueMissing(q capacityapi.ResourceIdentity, k *capacityapi.KueueAdmissionOverview, state string) bool {
	if q.Ref.Kind != "LocalQueue" || q.UID != "" || q.APIVersion != "" {
		return false
	}
	if state == "local_queue_missing" {
		return true
	}
	if k.LocalQueuesError != nil {
		return false
	}
	if u := k.SubmissionUnresolved; u != nil {
		if u.Extent == resourceapi.ExtentAll {
			return false
		}
		ns := q.Ref.Namespace
		if ns == "" {
			return false
		}
		for _, n := range u.Names {
			if n == ns {
				return false
			}
		}
		// A count the server left out reads as unknown, so the set may hold
		// namespaces it did not name.
		if u.Extent == resourceapi.ExtentUnknown || len(u.Names) < u.Count {
			return false
		}
	}
	return true
}

// capKueueTile is the Overview's "Awaiting admission" tile.
func capKueueTile(k *capacityapi.KueueAdmissionOverview) capKpi {
	aw := k.Awaiting
	cert := capKueueCoverageCertainty(k.WorkloadsCoverage)
	if k.WorkloadsError != nil {
		cert = capacityapi.CertaintyUnknown
	} else if aw != nil && aw.Certainty != "" {
		cert = aw.Certainty
	}
	lower := cert != capacityapi.CertaintyExact
	rejected := 0
	if k.Rejected != nil {
		rejected = k.Rejected.Count
	}
	value := "Unavailable"
	if k.WorkloadsError == nil && aw != nil {
		value = strconv.Itoa(aw.Count)
	}
	var sub string
	switch {
	case k.WorkloadsError != nil:
		sub = "Workloads unavailable — not zero"
	case aw != nil && aw.Count > 0:
		declared, reserved := capKueueGPU(aw.DeclaredDemand), capKueueGPU(aw.ReservedQuota)
		switch {
		case declared != "":
			sub = "Kueue · " + cond(aw.DeclaredDemand.Certainty != capacityapi.CertaintyExact, "≥", "") + declared + " declared"
		case reserved != "":
			sub = "Kueue · " + cond(aw.ReservedQuota.Certainty != capacityapi.CertaintyExact, "≥", "") + reserved + " reserved"
		default:
			sub = "Kueue · awaiting admission"
		}
	case rejected > 0:
		sub = "Kueue · " + cond(lower, "≥", "") + strconv.Itoa(rejected) + " " + cond(rejected == 1, "check", "checks") + " rejected"
	case lower:
		sub = "Kueue · none observed"
	default:
		sub = "Kueue · none awaiting"
	}
	return capKpi{
		label: "Awaiting admission", value: value, sub: sub, certainty: cert,
		certaintyTitle: capKueueCoverageSummary(k.WorkloadsCoverage, k.WorkloadsError),
		attention:      (aw != nil && aw.Count > 0) || rejected > 0,
		link:           "Inspect queues ↓",
	}
}
