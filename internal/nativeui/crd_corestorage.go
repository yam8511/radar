package nativeui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var coreStorageKinds = map[string]kindView{
	"/configmaps":                   {sections: coreConfigMapSections, live: coreReflectorLive},
	"/persistentvolumes":            {sections: corePVSections, status: coreCell(pvCells)},
	"/persistentvolumeclaims":       {sections: corePVCSections, status: corePVCStatus, ownConditions: true},
	"storage.k8s.io/storageclasses": {sections: coreStorageClassSections},
}

// --- ConfigMap ---

func coreConfigMapSections(obj map[string]any, now time.Time) []Section {
	data, binary := strMap(obj, "data"), strMap(obj, "binaryData")
	out := coreReflectorAlerts(obj)
	if dig(obj, "immutable") == true {
		out = append(out, alertSection(ToneDegraded, "Immutable ConfigMap", ""))
	}
	s := Section{Title: fmt.Sprintf("Data (%d keys)", len(data)+len(binary)), Grid: &Grid{Columns: []string{"Key", "Value"}, CopyBrief: true}}
	for _, k := range sortedStrings(data) {
		v := data[k]
		if !strings.Contains(v, "\n") && len([]rune(v)) <= 120 {
			copyCell(s.Grid, len(s.Grid.Rows), 1)
			s.Grid.Rows = append(s.Grid.Rows, []string{k, v})
			continue
		}
		s.Cards = append(s.Cards, Card{Title: fmt.Sprintf("%s (%s)", k, formatBytes(float64(len(v)))), Code: v})
	}
	for _, k := range sortedStrings(binary) {
		s.Cards = append(s.Cards, Card{Title: k, Sub: "(binary)"})
	}
	if len(data)+len(binary) == 0 {
		s.Note = "No data"
	}
	return append(out, s, coreReflectorSection(obj, now))
}

const coreReflectorPrefix = "reflector.v1.k8s.emberstack.com/"

var coreReflectorKeys = []string{"reflects", "auto-reflects", "reflected-version", "reflected-at", "reflection-allowed", "reflection-auto-enabled",
	"reflection-allowed-namespaces", "reflection-allowed-namespaces-selector", "reflection-auto-namespaces", "reflection-auto-namespaces-selector"}

var coreReflectorSource = regexp.MustCompile(`^[^/\s]+/[^/\s]+$`)

// coreReflector are the annotations Reflector keeps on an object it copies to
// or from other namespaces.
type coreReflector struct {
	values map[string]string
	mirror bool
}

func coreReflectorOf(obj map[string]any) (coreReflector, bool) {
	r := coreReflector{values: map[string]string{}}
	annotations := strMap(obj, "metadata", "annotations")
	for _, k := range coreReflectorKeys {
		if v, ok := annotations[coreReflectorPrefix+k]; ok {
			r.values[k] = v
		}
	}
	r.mirror = coreReflectorSource.MatchString(r.values["reflects"])
	return r, len(r.values) > 0
}

// flag reads an annotation that has to be true or false; unset is false.
func (r coreReflector) flag(key string) (on, valid bool) {
	v, set := r.values[key]
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "true", !set || v == "true" || v == "false"
}

func coreReflectorAlerts(obj map[string]any) []Section {
	r, ok := coreReflectorOf(obj)
	if !ok {
		return nil
	}
	var items []string
	for _, k := range []string{"reflection-allowed", "reflection-auto-enabled", "auto-reflects"} {
		if _, valid := r.flag(k); !valid {
			items = append(items, fmt.Sprintf("%s must be true or false (currently %q).", k, r.values[k]))
		}
	}
	source, declared := r.values["reflects"]
	if declared && !r.mirror {
		items = append(items, "The reflects annotation must name a source as namespace/name.")
	}
	if declared && source == coreNS(obj)+"/"+str(obj, "metadata", "name") {
		items = append(items, "The reflects annotation points to this object itself. Choose a different source.")
	}
	allowed, valid := r.flag("reflection-allowed")
	auto, _ := r.flag("reflection-auto-enabled")
	if !r.mirror && auto && valid && !allowed {
		items = append(items, "Automatic mirror creation requires reflection-allowed to be true.")
	}
	if r.mirror && (allowed || auto) {
		items = append(items, "This object is itself a mirror. Reflector does not propagate its updates as source updates to other mirrors.")
	}
	var out []Section
	if r.mirror {
		out = append(out, alertSection(ToneNeutral, "Reflector mirror", "Source: "+source+
			". Edit the source for lasting changes. Local edits may persist until the source changes, then be overwritten."))
	}
	if len(items) > 0 {
		out = append(out, alertSection(ToneDegraded, "Check reflection configuration", "", items...))
	}
	return out
}

func coreReflectorSection(obj map[string]any, now time.Time) Section {
	r, ok := coreReflectorOf(obj)
	if !ok {
		return Section{}
	}
	_, declared := r.values["reflects"]
	role := "Source"
	if automatic, valid := r.flag("auto-reflects"); r.mirror {
		role = cond(!valid, "Mirror", cond(automatic, "Automatic mirror", "Manual mirror"))
	} else if declared {
		role = "Invalid source reference"
	}
	s := Section{Title: "Reflector", Fields: []Field{kv("Role", role)}}
	settings := !r.mirror
	for k := range r.values {
		settings = settings || strings.HasPrefix(k, "reflection-")
	}
	says := func(key, on, off string) string {
		v, valid := r.flag(key)
		return cond(!valid, "Invalid annotation", cond(v, on, off))
	}
	rule := func(key string) string {
		var parts []string
		if v := r.values[key]; v != "" {
			parts = append(parts, "Name patterns: "+v)
		}
		if v := r.values[key+"-selector"]; v != "" {
			parts = append(parts, "Label selector: "+v)
		}
		return firstNonEmpty(strings.Join(parts, " or "), "No namespace restriction configured")
	}
	if settings {
		s.Fields = append(s.Fields, kv("Reflection allowed", says("reflection-allowed", "Yes", "No")),
			kv("Allowed namespaces", rule("reflection-allowed-namespaces")),
			kv("Automatic creation", says("reflection-auto-enabled", "Enabled", "Disabled")))
		if auto, _ := r.flag("reflection-auto-enabled"); auto || r.values["reflection-auto-namespaces"] != "" || r.values["reflection-auto-namespaces-selector"] != "" {
			s.Fields = append(s.Fields, kv("Automatic namespaces", rule("reflection-auto-namespaces")))
		}
		s.Note = "Automatic destinations must also satisfy the allowed rule. Controller version and settings may further limit destinations."
	}
	if r.mirror {
		s.Fields = append(s.Fields, kv("Copied source version", firstNonEmpty(r.values["reflected-version"], "No version recorded")))
		if at := r.values["reflected-at"]; at != "" {
			s.Fields = append(s.Fields, kv("Recorded copy time", coreAgo(at, now, "")))
		}
	}
	return s
}

type coreReflection struct {
	Source        *Ref   `json:"source"`
	Mirrors       []Ref  `json:"mirrors"`
	SourceVersion string `json:"sourceResourceVersion"`
}

// coreReflectorLive draws the other ends of a reflection, which come with the
// object's related resources and not with the object.
func coreReflectorLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	var rel coreReflection
	if raw := d.read.Relationships["reflection"]; len(raw) > 0 && json.Unmarshal(raw, &rel) != nil {
		rel = coreReflection{}
	}
	a.coreDraw(c, d, coreReflectionSections(d.read.Resource, rel)...)
}

func coreReflectionSections(obj map[string]any, rel coreReflection) []Section {
	r, ok := coreReflectorOf(obj)
	if !ok && rel.Source == nil && len(rel.Mirrors) == 0 {
		return nil
	}
	var out []Section
	if r.mirror {
		s := Section{Title: "Reflection Source"}
		if src := rel.Source; src == nil || src.Namespace+"/"+src.Name != r.values["reflects"] {
			s.Fields = []Field{kv("Source", r.values["reflects"])}
			s.Note = "Source is not available in this view; its existence and version are unverified."
		} else {
			s.Fields = nonEmpty(Field{Label: "Source", Value: src.Namespace + "/" + src.Name, Ref: src}, kv("Source version (snapshot)", rel.SourceVersion))
			if copied := r.values["reflected-version"]; copied != "" && rel.SourceVersion != "" {
				s.Note = cond(copied == rel.SourceVersion, "The recorded version matches the source snapshot.", "The recorded version differs from the source snapshot.") +
					" Cached versions can lag reconciliation; matching versions do not prove matching contents."
			}
		}
		out = append(out, s)
	}
	if len(rel.Mirrors) == 0 {
		if r.mirror {
			return out
		}
		return append(out, Section{Title: "Visible Mirrors", Note: "No mirrors visible in this view."})
	}
	if allowed, valid := r.flag("reflection-allowed"); !r.mirror && valid && !allowed {
		out = append(out, alertSection(ToneDegraded, "Check reflection configuration", "Reflection is not enabled on this source, but visible mirrors still reference it."))
	}
	s := Section{Title: coreCount("Visible Mirrors", len(rel.Mirrors)), Note: "Visible relationships only; other mirrors may exist."}
	for _, m := range rel.Mirrors {
		s.Fields = append(s.Fields, Field{Label: "Mirror", Value: m.Namespace + "/" + m.Name, Ref: &m})
	}
	return append(out, s)
}

// --- Volumes ---

func corePVSections(obj map[string]any, _ time.Time) []Section {
	phase, policy := str(obj, "status", "phase"), str(obj, "spec", "persistentVolumeReclaimPolicy")
	var out []Section
	switch phase {
	case "Failed":
		out = append(out, alertSection(ToneUnhealthy, "Issues Detected", "PV has failed"))
	case "Released":
		out = append(out, alertSection(ToneDegraded, "Issues Detected", "PV is released but not yet available or reclaimed"))
	}
	out = append(out,
		factSection("Status",
			inkFact("Phase", phase, map[string]Tone{"Bound": ToneHealthy, "Available": ToneHealthy, "Released": ToneDegraded, "Failed": ToneUnhealthy}[phase]),
			kv("Capacity", val(obj, "spec", "capacity", "storage")), kv("Access Modes", accessModes(dig(obj, "spec", "accessModes"))),
			kv("Volume Mode", str(obj, "spec", "volumeMode")),
			inkFact("Reclaim Policy", policy, map[string]Tone{"Delete": ToneUnhealthy, "Retain": ToneHealthy}[policy]),
			refFact("Storage Class", "StorageClass", "storage.k8s.io", "", str(obj, "spec", "storageClassName"))),
		factSection("Claim", kv("Namespace", str(obj, "spec", "claimRef", "namespace")),
			refFact("Name", "PersistentVolumeClaim", "", str(obj, "spec", "claimRef", "namespace"), str(obj, "spec", "claimRef", "name")),
			kv("UID", str(obj, "spec", "claimRef", "uid"))),
		factSection("CSI", kv("Driver", str(obj, "spec", "csi", "driver")), kv("Volume Handle", str(obj, "spec", "csi", "volumeHandle")),
			kv("FS Type", str(obj, "spec", "csi", "fsType"))))
	affinity := Section{Title: "Node Affinity"}
	for _, term := range list(obj, "spec", "nodeAffinity", "required", "nodeSelectorTerms") {
		var tags []string
		for _, e := range list(term, "matchExpressions") {
			tags = append(tags, strings.TrimSpace(str(e, "key")+" "+str(e, "operator")+" "+strings.Join(texts(e, "values"), ", ")))
		}
		if len(tags) > 0 {
			affinity.Cards = append(affinity.Cards, Card{Tags: tags})
		}
	}
	return append(out, affinity)
}

// corePVCStatus leaves Pending without a tone: a claim waits for its first
// consumer by design.
func corePVCStatus(obj map[string]any) (string, Tone) {
	phase := str(obj, "status", "phase")
	return firstNonEmpty(phase, "Unknown"), map[string]Tone{"Bound": ToneHealthy, "Lost": ToneUnhealthy}[phase]
}

func corePVCSections(obj map[string]any, now time.Time) []Section {
	phase := str(obj, "status", "phase")
	var out []Section
	switch phase {
	case "Lost":
		out = append(out, issueAlert(ToneUnhealthy, "Issues Detected", "PVC has lost its bound volume"))
	case "Pending":
		out = append(out, alertSection(ToneNeutral, "Pending — not yet bound", "A PVC stays Pending while its volume is provisioned, or for a WaitForFirstConsumer StorageClass until a Pod that mounts it is scheduled. If it stays Pending, check the StorageClass, its provisioner, and storage quota."))
	}
	if unused := conditionOf(obj, "Unused"); str(unused, "status") == "True" {
		title := "Unused"
		if since := stamp(unused, "lastTransitionTime"); !since.IsZero() {
			title = "Unused for about " + Age(since, now)
		}
		out = append(out, alertSection(ToneNeutral, title, "No non-terminal Pod currently references this claim. Verify its retention policy and data ownership before deleting it."))
	}
	notes := strMap(obj, "metadata", "annotations")
	return append(out,
		factSection("Status",
			inkFact("Phase", phase, map[string]Tone{"Bound": ToneHealthy, "Pending": ToneDegraded, "Lost": ToneUnhealthy}[phase]),
			kv("Capacity", val(obj, "status", "capacity", "storage")), kv("Requested", val(obj, "spec", "resources", "requests", "storage")),
			refFact("Storage Class", "StorageClass", "storage.k8s.io", "", str(obj, "spec", "storageClassName")),
			kv("Access Modes", accessModes(dig(obj, "spec", "accessModes"))), kv("Volume Mode", str(obj, "spec", "volumeMode")),
			refFact("Volume Name", "PersistentVolume", "", "", str(obj, "spec", "volumeName"))),
		factSection("Provisioner Info", kv("Provisioner", notes["volume.kubernetes.io/storage-provisioner"]),
			refFact("Selected Node", "Node", "", "", notes["volume.kubernetes.io/selected-node"]), kv("Bind Completed", notes["pv.kubernetes.io/bind-completed"])),
		coreConditions(obj, func(cd map[string]any) Tone {
			if str(cd, "type") == "Unused" {
				return cond(str(cd, "status") == "False", ToneHealthy, ToneNeutral)
			}
			return corePolarity(cd)
		}))
}

func coreStorageClassSections(obj map[string]any, _ time.Time) []Section {
	mode, policy := str(obj, "volumeBindingMode"), str(obj, "reclaimPolicy")
	expand := ""
	if v, ok := obj["allowVolumeExpansion"].(bool); ok {
		expand = coreYesNo(v)
	}
	conf := factSection("Configuration", kv("Provisioner", str(obj, "provisioner")),
		inkFact("Reclaim Policy", policy, cond(policy == "Delete", ToneUnhealthy, ToneHealthy)),
		kv("Volume Binding Mode", mode), inkFact("Allow Volume Expansion", expand, cond(expand == "Yes", ToneHealthy, ToneNeutral)))
	if mode == "WaitForFirstConsumer" {
		conf.Note = "Volume binding is delayed until a Pod using this PVC is created"
	}
	return []Section{conf, {Title: "Parameters", Fields: coreKeyed(strMap(obj, "parameters"))}, {Title: "Mount Options", Tags: texts(obj, "mountOptions")}}
}
