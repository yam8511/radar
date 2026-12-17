package nativeui

import (
	"fmt"
	"strings"
	"time"
)

const coreSnapshotGroup = "snapshot.storage.k8s.io"

var coreSnapshotKinds = map[string]kindView{
	coreSnapshotGroup + "/volumesnapshots":        {sections: coreSnapshotSections, status: coreSnapshotStatus, cells: coreSnapshotCells},
	coreSnapshotGroup + "/volumesnapshotcontents": {sections: coreContentSections, status: coreSnapshotStatus, cells: coreContentCells},
	coreSnapshotGroup + "/volumesnapshotclasses":  {sections: coreSnapshotClassSections, status: coreFixed("", ToneNeutral), cells: coreSnapshotClassCells},
}

func coreSnapshotStatus(obj map[string]any) (string, Tone) {
	ready, known := dig(obj, "status", "readyToUse").(bool)
	status := coreMapAt(obj, "status")
	_, failed := status["error"].(map[string]any)
	unbound := str(status, "boundVolumeSnapshotContentName") == ""
	if str(obj, "kind") == "VolumeSnapshotContent" || dig(obj, "spec", "volumeSnapshotRef") != nil {
		unbound = status == nil
	}
	switch {
	case str(obj, "metadata", "deletionTimestamp") != "":
		return "Terminating", ToneNeutral
	case ready:
		return "Ready", ToneHealthy
	case failed:
		return "Error", ToneDegraded
	case known:
		return "Not ready", ToneNeutral
	case unbound:
		return "Pending", ToneNeutral
	}
	return "Readiness unknown", ToneNeutral
}

// coreSnapshotError is left out once the snapshot is ready: the controller
// clears the error late.
func coreSnapshotError(obj map[string]any, now time.Time) []Section {
	e, failed := dig(obj, "status", "error").(map[string]any)
	if !failed || dig(obj, "status", "readyToUse") == true {
		return nil
	}
	title := "Snapshot error"
	if at := str(e, "time"); at != "" {
		title += ", " + coreAgo(at, now, "")
	}
	return []Section{alertSection(ToneDegraded, title, firstNonEmpty(str(e, "message"), "The controller recorded an error without a message.")+
		"\nThe controller keeps retrying and clears the error once the snapshot is ready.")}
}

func coreReadyToUse(obj map[string]any) string {
	ready, known := dig(obj, "status", "readyToUse").(bool)
	return cond(known, coreYesNo(ready), "Not reported")
}

// coreRestoreSize reads a snapshot's quantity or a content's number of bytes.
// Without a size, bytes is -1, which sorts before every size.
func coreRestoreSize(obj map[string]any) (text string, bytes float64) {
	raw := dig(obj, "status", "restoreSize")
	text = jsonText(raw)
	v, ok := quantityValue(text)
	if !ok {
		return text, -1
	}
	if _, quantity := raw.(string); !quantity {
		text = coreExactBytes(int64(v))
	}
	return text, v
}

func coreExactBytes(n int64) string {
	for i, u := range []string{"Ti", "Gi", "Mi", "Ki"} {
		if size := int64(1) << (10 * (4 - i)); n >= size && n%size == 0 {
			return fmt.Sprintf("%d%s", n/size, u)
		}
	}
	return formatBytes(float64(n))
}

// coreSnapshotTaken is when the snapshot was cut: a timestamp on a
// VolumeSnapshot, nanoseconds on a VolumeSnapshotContent.
func coreSnapshotTaken(obj map[string]any) time.Time {
	if ns, ok := num(obj, "status", "creationTime"); ok && ns > 0 {
		return time.Unix(0, ns)
	}
	return stamp(obj, "status", "creationTime")
}

func coreTakenText(obj map[string]any, now time.Time) string {
	at := coreSnapshotTaken(obj)
	if at.IsZero() {
		return "Not reported"
	}
	return whenText(at.Format(time.RFC3339), now)
}

func coreRefOr(f Field, fallback string) Field {
	f.Value = firstNonEmpty(f.Value, fallback)
	return f
}

func coreSnapshotClassFact(obj map[string]any) Field {
	return coreRefOr(refFact("Snapshot class", "VolumeSnapshotClass", coreSnapshotGroup, "", str(obj, "spec", "volumeSnapshotClassName")), "Not specified")
}

const coreReadyNote = "Ready to use is what the CSI driver reports: a volume can be restored from the snapshot. It does not establish application consistency or that a restore was tested."

func coreSnapshotSections(obj map[string]any, now time.Time) []Section {
	text, tone := coreSnapshotStatus(obj)
	out := coreSnapshotError(obj, now)
	for _, s := range out {
		s.Alert.UnlessIssues = true
	}
	if text == "Not ready" {
		out = append(out, alertSection(ToneNeutral, "Not ready to use yet", "The driver reports the snapshot as not ready, for example while it is still being uploaded. A volume restored from it waits until it is ready."))
	}
	source := coreRefOr(refFact("Source PVC", "PersistentVolumeClaim", "", coreNS(obj), str(obj, "spec", "source", "persistentVolumeClaimName")), "Not specified")
	if name := str(obj, "spec", "source", "volumeSnapshotContentName"); source.Ref == nil && name != "" {
		source = refFact("Source (pre-provisioned)", "VolumeSnapshotContent", coreSnapshotGroup, "", name)
	}
	size, _ := coreRestoreSize(obj)
	s := factSection("Volume Snapshot", toned("Status", text, tone), kv("Ready to use", coreReadyToUse(obj)), source, coreSnapshotClassFact(obj),
		coreRefOr(refFact("Bound content", "VolumeSnapshotContent", coreSnapshotGroup, "", str(obj, "status", "boundVolumeSnapshotContentName")), "Not bound yet"),
		kv("Restore size", firstNonEmpty(size, "Not reported")), kv("Snapshot taken", coreTakenText(obj, now)),
		kv("Group snapshot", str(obj, "status", "volumeGroupSnapshotName")))
	s.Note = coreReadyNote
	return append(out, s)
}

func coreDeletionNote(policy string) string {
	switch policy {
	case "Delete":
		return "Deleting the VolumeSnapshot also deletes this content and the snapshot on the storage system."
	case "Retain":
		return "The snapshot on the storage system and this content remain after the VolumeSnapshot is deleted."
	}
	return ""
}

func coreContentSections(obj map[string]any, now time.Time) []Section {
	text, tone := coreSnapshotStatus(obj)
	snap := coreRefOr(refFact("Volume snapshot", "VolumeSnapshot", coreSnapshotGroup, str(obj, "spec", "volumeSnapshotRef", "namespace"),
		str(obj, "spec", "volumeSnapshotRef", "name")), "Not specified")
	if snap.Ref != nil {
		snap.Value = snap.Ref.Namespace + "/" + snap.Ref.Name + cond(str(obj, "spec", "volumeSnapshotRef", "uid") == "", " (not bound yet)", "")
	}
	handle := kv("Pre-provisioned handle", str(obj, "spec", "source", "snapshotHandle"))
	if v := str(obj, "spec", "source", "volumeHandle"); v != "" {
		handle = kv("Source volume handle", v)
	}
	policy := str(obj, "spec", "deletionPolicy")
	size, _ := coreRestoreSize(obj)
	s := factSection("Volume Snapshot Content", toned("Status", text, tone), kv("Ready to use", coreReadyToUse(obj)), snap,
		kv("Driver", firstNonEmpty(str(obj, "spec", "driver"), "Not specified")), kv("Deletion policy", firstNonEmpty(policy, "Not specified")),
		coreSnapshotClassFact(obj), handle, kv("Snapshot handle", firstNonEmpty(str(obj, "status", "snapshotHandle"), "Not reported")),
		kv("Source volume mode", str(obj, "spec", "sourceVolumeMode")), kv("Restore size", firstNonEmpty(size, "Not reported")),
		kv("Snapshot taken", coreTakenText(obj, now)))
	s.Note = strings.TrimSpace(coreDeletionNote(policy) + " " + coreReadyNote)
	return append(coreSnapshotError(obj, now), s)
}

func coreDefaultSnapshotClass(obj map[string]any) bool {
	return strMap(obj, "metadata", "annotations")["snapshot.storage.kubernetes.io/is-default-class"] == "true"
}

func coreSnapshotClassSections(obj map[string]any, _ time.Time) []Section {
	policy := str(obj, "deletionPolicy")
	s := factSection("Volume Snapshot Class", kv("Driver", firstNonEmpty(str(obj, "driver"), "Not specified")),
		kv("Deletion policy", firstNonEmpty(policy, "Not specified")),
		kv("Default class", cond(coreDefaultSnapshotClass(obj), "Yes, for snapshots of this driver that name no class", "No")))
	if note := coreDeletionNote(policy); note != "" {
		s.Note = "Applies to contents created from this class. " + note
	}
	params := Section{Fields: coreKeyed(strMap(obj, "parameters"))}
	n := len(params.Fields)
	params.Title = coreCount("Parameters", n)
	if n > 20 {
		params.Fields, params.Note = params.Fields[:20], fmt.Sprintf("Showing 20 of %d parameters.", n)
	}
	return []Section{s, params}
}

func coreSnapshotRow(obj map[string]any, r *Row) {
	text, tone := coreSnapshotStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone).tipped(cond(text == "Error", str(obj, "status", "error", "message"), ""))
	size, bytes := coreRestoreSize(obj)
	r.cells["restoreSize"] = plainCell(size).sortNum(bytes)
	r.cells["snapshotClass"] = plainCell(str(obj, "spec", "volumeSnapshotClassName"))
}

func coreSnapshotCells(obj map[string]any, r *Row, now time.Time) {
	coreSnapshotRow(obj, r)
	source := str(obj, "spec", "source", "persistentVolumeClaimName")
	if name := str(obj, "spec", "source", "volumeSnapshotContentName"); source == "" && name != "" {
		source = name + " (pre-provisioned)"
	}
	r.cells["snapshotSource"] = plainCell(source)
	r.cells["snapshotContent"] = plainCell(str(obj, "status", "boundVolumeSnapshotContentName"))
	at := coreSnapshotTaken(obj)
	r.cells["snapshotTaken"] = plainCell(Age(at, now)).sortNum(float64(at.Unix()))
}

func coreContentCells(obj map[string]any, r *Row, _ time.Time) {
	coreSnapshotRow(obj, r)
	ref := ""
	if name := str(obj, "spec", "volumeSnapshotRef", "name"); name != "" {
		ref = str(obj, "spec", "volumeSnapshotRef", "namespace") + "/" + name
	}
	r.cells["snapshotRef"] = plainCell(ref)
	r.cells["snapshotDriver"] = plainCell(str(obj, "spec", "driver"))
	r.cells["deletionPolicy"] = plainCell(str(obj, "spec", "deletionPolicy"))
}

func coreSnapshotClassCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["snapshotDriver"] = plainCell(str(obj, "driver"))
	r.cells["deletionPolicy"] = plainCell(str(obj, "deletionPolicy"))
	r.cells["defaultClass"] = yesNoCell(coreDefaultSnapshotClass(obj), inkGood, inkDim)
}
