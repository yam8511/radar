package nativeui

import (
	"strings"
	"time"
)

// crossMRColumns are the web UI's crossplanemanagedresources columns.
var crossMRColumns = []listColumn{
	col("kind", "Kind", 128),
	growCol("external", "External Name", 192),
	col("provider", "Provider Config", 160, "Provider configuration selecting the credentials and connection settings used to manage this external resource."),
	col(colStatus, "Status", 128),
}

// crossLikelyMRGroup is whether a kind's group is one a Crossplane provider
// serves managed resources in. Providers ship one CRD per service, so the
// group decides, not the plural; a managed resource often reuses a plural
// another kind is curated under.
func crossLikelyMRGroup(kind, group string) bool {
	if group == "" {
		return false
	}
	if k := strings.ToLower(kind); k == "providerconfig" || k == "providerconfigs" {
		return false
	}
	switch group {
	case "kubernetes.crossplane.io", "helm.crossplane.io":
		return true
	case "crossplane.io", crossPkgGroup, crossAPIGroup, "protection.crossplane.io", "ops.crossplane.io":
		return false
	}
	return strings.HasSuffix(group, ".upbound.io") || strings.HasSuffix(group, ".crossplane.io")
}

// crossMRCells fills the managed resource columns.
func crossMRCells(obj map[string]any, r *Row, now time.Time) {
	crossStatusCells(obj, r, now)
	r.cells["kind"] = plainCell(str(obj, "kind"))
	ext := strMap(obj, "metadata", "annotations")["crossplane.io/external-name"]
	if ext == "" {
		r.cells["external"] = plainCell("")
	} else {
		r.cells["external"] = plainCell(ext).inMono().tipped(ext)
	}
	ref, _ := crossSpec(obj, "providerConfigRef").(map[string]any)
	r.cells["provider"] = plainCell(str(ref, "name"))
}
