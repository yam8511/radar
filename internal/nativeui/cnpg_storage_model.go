package nativeui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

func pgStoreRoleTitle(role, tablespace string) string {
	switch role {
	case "PG_DATA":
		return "Data"
	case "PG_WAL":
		return "WAL"
	case "PG_TABLESPACE":
		return strings.TrimSpace("Tablespace " + tablespace)
	}
	return "Volume"
}

var pgStoreUnmeasured = map[string]string{
	"noSeries":      "Prometheus has no kubelet volume stats for this claim",
	"invalid":       "kubelet reported values that are not a measurement",
	"noPrometheus":  "used space needs Prometheus with kubelet volume stats",
	"denied":        "no access to its usage metrics",
	"error":         "the Prometheus query failed",
	"notRead":       "not read",
	"ambiguous":     "these claim names report under more than one cluster in this Prometheus",
	"scopeMismatch": "this cluster's proven identity labels are not on its volume stats",
}

func pgReadable(state string) bool { return state == "ok" || state == "partial" }

// pgWALFloor is a lower bound on a volume's used space when kubelet did not
// measure it: the WAL the instance reports lives on this claim, so at least
// that much is used. ratio is nil when the claim's capacity is unknown.
func pgWALFloor(v cnpgsvc.CNPGStorageVolume, wal *cnpgsvc.CNPGStorageWAL) (bytes float64, ratio *float64, ok bool) {
	if v.Usage.State == "ok" || wal == nil || wal.Metrics.State != "ok" || wal.SizeBytes == nil || wal.Volume != v.Claim {
		return 0, nil, false
	}
	if v.CapacityBytes != nil && *v.CapacityBytes > 0 {
		r := *wal.SizeBytes / float64(*v.CapacityBytes)
		ratio = &r
	}
	return *wal.SizeBytes, ratio, true
}

// pgFloorFact: a lower bound can prove a volume is filling, never that it is
// fine.
func pgFloorFact(ratio *float64) fact {
	if ratio != nil {
		if t := cnpgDiskTone(*ratio); t != ToneHealthy {
			return fact{Tone: t}
		}
	}
	return fact{Unknown: true}
}

// pgInstanceDisk is the worst reading of an instance's volumes that crosses a
// line, and healthy only when every volume was measured below it.
func pgInstanceDisk(volumes []cnpgsvc.CNPGStorageVolume, wal *cnpgsvc.CNPGStorageWAL) fact {
	if len(volumes) == 0 {
		return fact{Unknown: true}
	}
	out := fact{Tone: ToneHealthy}
	for _, v := range volumes {
		var reading fact
		if v.Usage.Ratio != nil {
			reading = fact{Tone: cnpgDiskTone(*v.Usage.Ratio)}
		} else {
			_, ratio, _ := pgWALFloor(v, wal)
			reading = pgFloorFact(ratio)
		}
		out = out.worstOf(reading)
	}
	return out
}

// pgSlotRetention is the WAL one instance's slots hold. Slots overlap, so the
// figure is the largest slot, never a sum.
func pgSlotRetention(wal *cnpgsvc.CNPGStorageWAL) string {
	slots, complete := wal.SlotInventory, !wal.SlotInventoryTruncated
	if slots == nil {
		most := 0.0
		for _, s := range wal.Slots {
			most = max(most, s.Bytes)
		}
		return cond(len(wal.Slots) > 0, "≥"+cnpgBytes(most)+" retained WAL reported; slot inventory not read", "Slot inventory not read")
	}
	if len(slots) == 0 {
		return cond(complete, "No slots", "Slot inventory partly read")
	}
	measured, inactive, most := 0, 0, 0.0
	for _, s := range slots {
		if !s.Active {
			inactive++
		}
		if s.RetainedBytes != nil {
			measured++
			most = max(most, *s.RetainedBytes)
		}
	}
	if measured < len(slots) {
		count := cond(complete, "", "≥") + plural(len(slots), "slot", "slots")
		if inactive == len(slots) {
			count = cond(complete, "", "≥") + plural(inactive, "inactive slot", "inactive slots")
		}
		if measured == 0 {
			return count
		}
		return count + "; retained WAL ≥" + cnpgBytes(most) + " reported; some slots unmeasured"
	}
	switch {
	case !complete:
		return cnpgBytes(most) + " (largest reported slot)"
	case most == 0 || len(slots) == 1:
		return cnpgBytes(most)
	}
	return cnpgBytes(most) + " (largest slot)"
}

// pgSlotDetail names what each slot holds and the instance it is kept for.
func pgSlotDetail(wal *cnpgsvc.CNPGStorageWAL, cluster *unstructured.Unstructured, instances []string) []string {
	var parts, out []string
	unmeasured := false
	for _, s := range wal.SlotInventory {
		t := s.Name
		if s.RetainedBytes == nil {
			unmeasured = true
		} else {
			t += " " + cnpgBytes(*s.RetainedBytes)
		}
		if i := cnpgSlotInstance(cluster, s.Name, instances); i != "" {
			t += " (expected instance " + i + ")"
		}
		parts = append(parts, t)
	}
	if len(wal.SlotInventory) == 0 {
		for _, s := range wal.Slots {
			parts = append(parts, s.Slot+" "+cnpgBytes(s.Bytes)+" retained WAL")
		}
	}
	if unmeasured {
		out = append(out, "retained WAL not reported")
	}
	if len(parts) > 0 {
		out = append(out, strings.Join(parts, " · "))
	}
	return out
}

// pgSharedExpansionGap is why StorageClass expansion is unknown, when more
// than one volume has the same reason: the page then says it once.
func pgSharedExpansionGap(volumes []cnpgsvc.CNPGStorageVolume) string {
	n, reason := 0, ""
	for _, v := range volumes {
		if v.StorageClass.Name == "" || v.StorageClass.AllowVolumeExpansion != nil {
			continue
		}
		if n > 0 && v.StorageClass.Reason != reason {
			return ""
		}
		n, reason = n+1, v.StorageClass.Reason
	}
	return cond(n > 1, reason, "")
}

// pgCoverageLine says what a part of the page needs; "" when it was read.
func pgCoverageLine(label string, c cnpgsvc.CNPGStorageCoverage, needs string) string {
	switch c.State {
	case "ok":
		return ""
	case "noPrometheus":
		reason, _, _ := strings.Cut(c.Reason, "Candidate ")
		return label + " " + needs + " Prometheus: " + orDefault(strings.TrimSpace(reason), "Radar is not connected to one")
	case "denied":
		return label + " " + needs + " " + orDefault(grantText(c.Grant), "a grant you do not have") + "."
	}
	return label + ": " + orDefault(c.Reason, c.State)
}

// pgDiscoveryCandidates are the addresses tried, folded away from the reason.
func pgDiscoveryCandidates(c cnpgsvc.CNPGStorageCoverage) string {
	if c.State == "noPrometheus" {
		if _, tried, ok := strings.Cut(c.Reason, "Candidate "); ok {
			return "Candidate " + tried
		}
	}
	return ""
}

func pgTargetVolumes(t cnpgsvc.CNPGStorageTarget, volumes []cnpgsvc.CNPGStorageVolume) []cnpgsvc.CNPGStorageVolume {
	var out []cnpgsvc.CNPGStorageVolume
	for _, v := range volumes {
		if v.Role == t.Role && (t.Role != "PG_TABLESPACE" || v.Tablespace == t.Tablespace) {
			out = append(out, v)
		}
	}
	return out
}

// pgExpansion is whether a declared size can grow the claims it is for.
type pgExpansion struct {
	text       string
	some, none bool // only some, or none, of the claims can grow
}

func pgExpansionOf(vols []cnpgsvc.CNPGStorageVolume, restore string, notStarted bool) pgExpansion {
	if len(vols) == 0 {
		return pgExpansion{text: "No claims read, so whether the class allows expansion is unknown"}
	}
	blocked, known := 0, 0
	for _, v := range vols {
		if v.StorageClass.AllowVolumeExpansion != nil {
			known++
			if !*v.StorageClass.AllowVolumeExpansion {
				blocked++
			}
		}
	}
	switch {
	case blocked == len(vols):
		then := "An expandable class applies to new claims. A restore source has not been verified."
		switch {
		case notStarted:
			then = "The first instance has not started. Edit the declared size for future claims; the existing Pending claims keep their size and class. A fresh Cluster can use the new settings."
		case restore == "available":
			then = "Restore into a new Cluster with a larger size or a class that expands, then move applications to it."
		case restore == "none":
			then = "An expandable class applies to new claims. Set up backups before moving to a new Cluster."
		}
		return pgExpansion{text: "The StorageClass does not allow expansion: a larger size will not resize the existing claims. " + then, none: true}
	case blocked > 0:
		return pgExpansion{text: "Some StorageClasses do not allow expansion: their existing claims will not grow. Editing changes the declared size.", some: true}
	case known < len(vols):
		return pgExpansion{text: "Whether the class allows expansion is unknown for some claims"}
	}
	return pgExpansion{text: "The StorageClass allows expansion: the operator can resize each claim"}
}

func (e pgExpansion) button() string {
	switch {
	case e.none:
		return "Edit declared size — existing volumes unchanged"
	case e.some:
		return "Edit declared size…"
	}
	return "Edit size…"
}

func pgStoreMeasured(u cnpgsvc.CNPGStorageVolumeUsage) bool {
	return u.State == "ok" && u.Ratio != nil && u.UsedBytes != nil && u.CapacityBytes != nil
}

// pgStoreUsageText reads a measured volume, and why its figures may not be
// the claim's own.
func pgStoreUsageText(v cnpgsvc.CNPGStorageVolume) (text, shared string) {
	u := v.Usage
	size := cnpgBytes(float64(*u.CapacityBytes))
	text = fmt.Sprintf("%.0f%% used · %s of %s", math.Round(*u.Ratio*100), cnpgBytes(float64(*u.UsedBytes)), size)
	if v.CapacityBytes != nil && float64(*u.CapacityBytes) > float64(*v.CapacityBytes)*1.5 {
		shared = "kubelet measured a " + size + " filesystem for a " + v.Capacity + " claim: the volume shares a filesystem, so this is that filesystem's use."
	}
	return text, shared
}

// pgStoreRole is what an instance is, or was expected to be when no Pod runs
// for it.
func pgStoreRole(i cnpgsvc.CNPGStorageInstance, notRunning bool) string {
	if i.Role == "noInstance" {
		return "no instance"
	}
	if !notRunning {
		return cond(i.Role == "primary" || i.Role == "replica", i.Role, "role unknown")
	}
	what := "instance"
	switch {
	case i.Role == "replica":
		what = "standby"
	case i.Role == "primary":
		what = "primary"
	case slices.ContainsFunc(i.Volumes, func(v cnpgsvc.CNPGStorageVolume) bool { return v.ClusterState == "initializing" }):
		what = "first instance"
	}
	return "expected " + what + " · not running"
}
