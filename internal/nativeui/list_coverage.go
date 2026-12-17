package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// gapPhrases say why a part of the scope was not read, the one to tell about
// first.
var gapPhrases = []struct {
	code  readreason.Code
	plain string // with %s for "namespaces"
	named string // with %s for "pods in a, b"; empty when names would not help
}{
	{"kind_sync_pending", "some %s are still loading", "%s are still loading"},
	{"user_permission_check_failed", "access to some %s could not be verified", "access to %s could not be verified"},
	{"user_forbidden", "your permissions exclude some %s", "your permissions exclude %s"},
	{"user_no_namespace_access", "you have no access to namespaces on this cluster", ""},
	{"user_namespace_not_visible", "some %s aren't visible to you", "%s aren't visible to you"},
	{"outside_namespace_pin", "Radar is pinned to another namespace", ""},
	{"radar_credentials_rejected", "Kubernetes rejected Radar's credentials for some %s", "Kubernetes rejected Radar's credentials for %s"},
	{"radar_forbidden", "Radar's collector could not read some %s", "Radar's collector could not read %s"},
	{"kind_sync_timed_out", "some %s haven't finished loading", "%s haven't finished loading"},
	{"radar_namespace_not_collected", "Radar doesn't collect this kind in some %s", "Radar doesn't collect %s"},
	{"radar_kind_not_collected", "Radar doesn't collect this kind on this cluster", ""},
}

func fill(phrase, with string) string {
	if strings.Contains(phrase, "%s") {
		return fmt.Sprintf(phrase, with)
	}
	return phrase
}

func previewNames(s *resourceapi.NameSet) string {
	if s == nil || len(s.Names) == 0 {
		return ""
	}
	shown := s.Names[:min(len(s.Names), 3)]
	out := strings.Join(shown, ", ")
	if extra := s.Count - len(shown); extra > 0 {
		out += fmt.Sprintf(" and %d more", extra)
	}
	return out
}

// coverageNote says when the list is not the whole answer: a partial read is
// never shown as if it were complete. kind is the plural the note speaks of.
func coverageNote(cov resourceapi.Coverage, kind string) string {
	if cov.Status != resourceapi.CoveragePartial {
		return ""
	}
	if cov.Read == nil || cov.Read.Type != resourceapi.ScopeNamespaces || cov.Read.Namespaces == nil {
		return "Partial results. Radar could not read the whole requested scope."
	}
	scope := firstNonEmpty(previewNames(cov.Read.Namespaces), plural(cov.Read.Namespaces.Count, "namespace", "namespaces"))
	where := "namespaces"
	if cov.Scope.Type == resourceapi.ScopeNamespaces && len(cov.NarrowedBy) == 0 {
		where = "requested namespaces"
	}
	why := "other " + where + " were not read"
	for _, ph := range gapPhrases {
		var names []string
		found, listed := false, true
		for _, g := range cov.Gaps {
			if g.Code != ph.code {
				continue
			}
			found = true
			if g.Namespaces == nil || g.Namespaces.Extent != "" || len(g.Namespaces.Names) != g.Namespaces.Count {
				listed = false
				continue
			}
			names = append(names, g.Namespaces.Names...)
		}
		if !found {
			continue
		}
		slices.Sort(names)
		names = slices.Compact(names)
		why = fill(ph.plain, where)
		if listed && ph.named != "" && len(names) > 0 && len(names) <= 3 {
			about := kind + " in " + strings.Join(names, ", ")
			if ph.code == "user_namespace_not_visible" {
				about = strings.Join(names, ", ")
			}
			why = fill(ph.named, about)
		}
		break
	}
	return "Partial results. Radar read " + scope + "; " + why + "."
}

func collectedInPart(cov resourceapi.Coverage) bool {
	return cov.Status == resourceapi.CoverageComplete && slices.Contains(cov.NarrowedBy, resourceapi.Narrowing("namespace_collection"))
}

// narrowedNote says the list is complete only for the namespaces Radar
// collects the kind in.
func narrowedNote(cov resourceapi.Coverage) string {
	if !collectedInPart(cov) {
		return ""
	}
	ns := cov.Scope.Namespaces
	if ns == nil {
		return "Radar collects this kind only in some namespaces."
	}
	where := plural(ns.Count, "namespace", "namespaces")
	if slices.Contains(cov.NarrowedBy, resourceapi.Narrowing("user_access")) {
		where = fmt.Sprintf("%d of your namespaces", ns.Count)
	}
	if p := previewNames(ns); p != "" {
		where += ": " + p
	}
	return "Radar collects this kind only in " + where + "."
}

func emptyListText(kind string, cov resourceapi.Coverage, hasRows bool) string {
	switch {
	case hasRows:
		return "No " + kind + " match the current filters"
	case collectedInPart(cov):
		return "No " + kind + " found in the namespaces Radar collects"
	case cov.Status == resourceapi.CoverageComplete:
		return "No " + kind + " found in the requested scope"
	case cov.Status == resourceapi.CoveragePartial:
		return "No " + kind + " found in the namespaces Radar could read"
	}
	return "No " + kind + " found"
}
