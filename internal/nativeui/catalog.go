package nativeui

import (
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
	// Version is the version the object is written back in.
	Version string
	Label   string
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

// Plural names several objects of the kind ("Deployments").
func (k KindItem) Plural() string {
	// "Endpoints" names one and many alike.
	if strings.EqualFold(k.Kind, k.Resource) {
		return k.Kind
	}
	return pluralLabel(k.Kind)
}

// APIVersion is the object's apiVersion, as written YAML names it.
func (k KindItem) APIVersion() string {
	v := k.Version
	if v == "" {
		v = "v1"
	}
	if k.Group == "" {
		return v
	}
	return k.Group + "/" + v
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

// Catalog is what the sidebar lists: the built-in kinds, then the CRDs.
type Catalog struct {
	sections []KindSection
	// all is every kind the API serves, for references to kinds the sidebar
	// leaves out (Endpoints, Leases, …).
	all []APIResource
}

func NewCatalog(resources []APIResource) Catalog {
	return Catalog{
		sections: categorize(resources),
		all:      resources,
	}
}

func (c Catalog) Sections() []KindSection {
	if c.sections == nil {
		return categorize(nil)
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
				Resource: r.Name, Kind: r.Kind, Group: r.Group, Version: r.Version, Label: r.Kind,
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
