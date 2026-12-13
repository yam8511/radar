package nativeui

import (
	"slices"
	"sort"
	"strings"
)

// KindItem is one resource type the window can list.
type KindItem struct {
	// Resource is the plural the list route takes ("deployments").
	Resource string
	// Kind is what its objects call themselves ("Deployment"), and what
	// change events and references name.
	Kind  string
	Group string
	Label string
	// Cluster-scoped kinds ignore the namespace filter.
	Cluster bool
	// CRD items send their group with every read: a CRD may share its plural
	// with a built-in kind.
	CRD bool
}

// ID names the item in the sidebar and in navigation.
func (k KindItem) ID() string {
	if k.Group == "" {
		return k.Resource
	}
	return k.Resource + "." + k.Group
}

func (k KindItem) groupParam() string {
	if k.CRD {
		return k.Group
	}
	return ""
}

type KindSection struct {
	Title string
	Items []KindItem
	// CRD sections start closed: a cluster can serve dozens of groups.
	CRD bool
}

var builtinCatalog = []KindSection{
	{Title: "Workloads", Items: []KindItem{
		{Resource: "pods", Kind: "Pod", Label: "Pods"},
		{Resource: "deployments", Kind: "Deployment", Group: "apps", Label: "Deployments"},
		{Resource: "statefulsets", Kind: "StatefulSet", Group: "apps", Label: "StatefulSets"},
		{Resource: "daemonsets", Kind: "DaemonSet", Group: "apps", Label: "DaemonSets"},
		{Resource: "replicasets", Kind: "ReplicaSet", Group: "apps", Label: "ReplicaSets"},
		{Resource: "jobs", Kind: "Job", Group: "batch", Label: "Jobs"},
		{Resource: "cronjobs", Kind: "CronJob", Group: "batch", Label: "CronJobs"},
	}},
	{Title: "Networking", Items: []KindItem{
		{Resource: "services", Kind: "Service", Label: "Services"},
		{Resource: "ingresses", Kind: "Ingress", Group: "networking.k8s.io", Label: "Ingresses"},
		{Resource: "networkpolicies", Kind: "NetworkPolicy", Group: "networking.k8s.io", Label: "NetworkPolicies"},
	}},
	{Title: "Configuration", Items: []KindItem{
		{Resource: "configmaps", Kind: "ConfigMap", Label: "ConfigMaps"},
		{Resource: "secrets", Kind: "Secret", Label: "Secrets"},
		{Resource: "horizontalpodautoscalers", Kind: "HorizontalPodAutoscaler", Group: "autoscaling", Label: "HPAs"},
		{Resource: "serviceaccounts", Kind: "ServiceAccount", Label: "ServiceAccounts"},
	}},
	{Title: "Storage", Items: []KindItem{
		{Resource: "persistentvolumeclaims", Kind: "PersistentVolumeClaim", Label: "PersistentVolumeClaims"},
		{Resource: "persistentvolumes", Kind: "PersistentVolume", Label: "PersistentVolumes", Cluster: true},
		{Resource: "storageclasses", Kind: "StorageClass", Group: "storage.k8s.io", Label: "StorageClasses", Cluster: true},
	}},
	{Title: "Cluster", Items: []KindItem{
		{Resource: "nodes", Kind: "Node", Label: "Nodes", Cluster: true},
		{Resource: "namespaces", Kind: "Namespace", Label: "Namespaces", Cluster: true},
		{Resource: "events", Kind: "Event", Label: "Events"},
	}},
}

// CRDSections groups the custom resources the caller can list by API group.
func CRDSections(resources []APIResource) []KindSection {
	byGroup := map[string][]KindItem{}
	seen := map[string]bool{}
	for _, r := range resources {
		if !r.IsCRD || !slices.Contains(r.Verbs, "list") {
			continue
		}
		key := r.Group + "/" + r.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		byGroup[r.Group] = append(byGroup[r.Group], KindItem{
			Resource: r.Name, Kind: r.Kind, Group: r.Group, Label: pluralLabel(r.Kind), Cluster: !r.Namespaced, CRD: true,
		})
	}
	groups := make([]string, 0, len(byGroup))
	for g := range byGroup {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	out := make([]KindSection, 0, len(groups))
	for _, g := range groups {
		items := byGroup[g]
		sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
		out = append(out, KindSection{Title: g, Items: items, CRD: true})
	}
	return out
}

// Catalog is what the sidebar lists: the built-in kinds, then the CRDs.
type Catalog struct {
	sections []KindSection
	// all is every kind the API serves, for references to kinds the sidebar
	// leaves out (Endpoints, Leases, …).
	all []APIResource
}

func NewCatalog(resources []APIResource) Catalog {
	return Catalog{
		sections: append(slices.Clone(builtinCatalog), CRDSections(resources)...),
		all:      resources,
	}
}

func (c Catalog) Sections() []KindSection {
	if c.sections == nil {
		return builtinCatalog
	}
	return c.sections
}

// ByID finds a sidebar item.
func (c Catalog) ByID(id string) (KindItem, bool) {
	for _, s := range c.Sections() {
		for _, it := range s.Items {
			if it.ID() == id {
				return it, true
			}
		}
	}
	return KindItem{}, false
}

// ForRef finds the kind a reference names. References from the server leave
// the group empty for core kinds and sometimes for well-known built-ins, so
// an empty group matches a built-in of that kind first.
func (c Catalog) ForRef(kind, group string) (KindItem, bool) {
	for _, s := range c.Sections() {
		for _, it := range s.Items {
			if it.Kind != kind {
				continue
			}
			if it.Group == group || (group == "" && !it.CRD) {
				return it, true
			}
		}
	}
	for _, r := range c.all {
		if r.Kind == kind && (r.Group == group || (group == "" && !r.IsCRD)) {
			return KindItem{
				Resource: r.Name, Kind: r.Kind, Group: r.Group, Label: r.Kind,
				Cluster: !r.Namespaced, CRD: r.IsCRD,
			}, true
		}
	}
	return KindItem{}, false
}

func pluralLabel(kind string) string {
	switch {
	case strings.HasSuffix(kind, "s"):
		return kind + "es"
	case strings.HasSuffix(kind, "y"):
		return strings.TrimSuffix(kind, "y") + "ies"
	}
	return kind + "s"
}
