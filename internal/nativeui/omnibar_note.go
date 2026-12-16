package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// The search's coverage in words, as the web UI's omnibar puts it
// (web/src/components/ui/searchCoverageNote.ts).

// omniNotePart is one sentence, with what can be done about it.
type omniNotePart struct {
	text   string
	action string
	suffix string
	// What the action does: add a kind: filter, or open a kind's list.
	addKind  string
	openList *resourceapi.KindRef
}

func (p omniNotePart) String() string {
	s := p.text
	if p.action != "" {
		s += " " + p.action + p.suffix
	}
	return s
}

const (
	noteMaxSentences   = 2
	noteMaxNames       = 3
	noteMaxTargetNames = 5
)

// gapEntry is one kind or namespace a search couldn't cover: a named kind, or
// "*" for namespaces, for kinds too many to name (count), or for an unknown
// set of kinds (no count).
type gapEntry struct {
	kind, group, reason string
	namespaces          []string
	count               int
	someKinds           bool
	wholeNamespaceScope bool
}

func gapEntries(cov *resourceapi.SearchCoverage) []gapEntry {
	if cov == nil {
		return nil
	}
	var out []gapEntry
	for _, gap := range cov.Gaps {
		if gap.Objects != nil {
			continue
		}
		reason := string(gap.Code)
		listedKinds := gap.Kinds != nil && gap.Kinds.Extent == ""
		switch {
		case listedKinds && gap.Kinds.Names != nil:
			whole := gap.Namespaces != nil && gap.Namespaces.Extent == resourceapi.ExtentAll
			for _, k := range gap.Kinds.Names {
				out = append(out, gapEntry{kind: k.Kind, group: k.Group, reason: reason, wholeNamespaceScope: whole})
			}
		case listedKinds:
			out = append(out, gapEntry{kind: "*", reason: reason, count: gap.Kinds.Count})
		case gap.Namespaces != nil && gap.Namespaces.Extent == "":
			out = append(out, gapEntry{
				kind: "*", reason: reason, namespaces: gap.Namespaces.Names,
				someKinds: gap.Kinds == nil || gap.Kinds.Extent != resourceapi.ExtentAll,
			})
		default:
			out = append(out, gapEntry{kind: "*", reason: reason})
		}
	}
	return out
}

func englishPlural(noun string) string {
	l := strings.ToLower(noun)
	for _, end := range []string{"s", "x", "ch", "sh"} {
		if strings.HasSuffix(l, end) {
			return noun + "es"
		}
	}
	if n := len(l); n > 1 && l[n-1] == 'y' && !strings.ContainsRune("aeiou", rune(l[n-2])) {
		return noun[:n-1] + "ies"
	}
	return noun + "s"
}

func englishSingular(noun string) string {
	l := strings.ToLower(noun)
	if strings.HasSuffix(l, "ies") {
		return noun[:len(noun)-3] + "y"
	}
	for _, end := range []string{"ses", "xes", "ches", "shes"} {
		if strings.HasSuffix(l, end) {
			return noun[:len(noun)-2]
		}
	}
	if strings.HasSuffix(l, "s") {
		return noun[:len(noun)-1]
	}
	return noun
}

// kindPluralLabel leaves a kind alone whose name is a plural already (Endpoints).
func kindPluralLabel(kind string) string {
	if englishPlural(englishSingular(kind)) == kind {
		return kind
	}
	return englishPlural(kind)
}

func joinNames(names []string, conj string) string {
	switch n := len(names); {
	case n > noteMaxTargetNames:
		return fmt.Sprintf("%s and %d more", strings.Join(names[:noteMaxTargetNames], ", "), n-noteMaxTargetNames)
	case n == 0:
		return ""
	case n == 1:
		return names[0]
	default:
		return strings.Join(names[:n-1], ", ") + " " + conj + " " + names[n-1]
	}
}

type kindLabelFunc func(e gapEntry, plural bool) string

// kindLabeler names a kind by its Kind, adding the API group when another
// kind of the same name is in the entries or the hits.
func kindLabeler(entries []gapEntry, hits []SearchHit) kindLabelFunc {
	groups := map[string]map[string]bool{}
	add := func(kind, group string) {
		if groups[kind] == nil {
			groups[kind] = map[string]bool{}
		}
		groups[kind][group] = true
	}
	for _, e := range entries {
		if e.kind != "*" {
			add(e.kind, e.group)
		}
	}
	for _, h := range hits {
		add(h.Kind, h.Group)
	}
	return func(e gapEntry, plural bool) string {
		name := e.kind
		if plural {
			name = kindPluralLabel(name)
		}
		if e.group != "" && len(groups[e.kind]) > 1 {
			name += " (" + e.group + ")"
		}
		return name
	}
}

func distinctKinds(entries []gapEntry) []gapEntry {
	var out []gapEntry
	for _, e := range entries {
		if e.kind != "*" && !slices.ContainsFunc(out, func(o gapEntry) bool { return o.kind == e.kind && o.group == e.group }) {
			out = append(out, e)
		}
	}
	return out
}

// failedKinds names up to noteMaxNames kinds, then counts the rest; one says
// whether it names exactly one kind.
func failedKinds(entries []gapEntry, label kindLabelFunc, plurals bool) (text string, one bool) {
	var names []string
	for _, e := range distinctKinds(entries) {
		names = append(names, label(e, plurals))
	}
	shown := names[:min(len(names), noteMaxNames)]
	more := len(names) - len(shown)
	for _, e := range entries {
		if e.kind != "*" {
			continue
		}
		if e.count == 0 {
			if len(names) == 0 {
				return "some kinds", false
			}
			return strings.Join(shown, ", ") + " and other kinds", false
		}
		more += e.count
	}
	switch {
	case more == 0:
		return joinNames(shown, "or"), len(shown) == 1
	case len(shown) == 0:
		return plural(more, "kind", "kinds"), more == 1
	}
	return fmt.Sprintf("%s and %d more %s", strings.Join(shown, ", "), more, cond(more == 1, "kind", "kinds")), false
}

var (
	queryTokenRE = regexp.MustCompile(`(?:[^\s"]|"[^"]*(?:"|$))+`)
	queryKindRE  = regexp.MustCompile(`(?i)^(?:kind|k):(.+)$`)
)

// queryKinds are the kinds a query names, in lower case.
func queryKinds(query string) []string {
	var out []string
	for _, tok := range queryTokenRE.FindAllString(query, -1) {
		if m := queryKindRE.FindStringSubmatch(strings.ReplaceAll(tok, `"`, "")); m != nil {
			out = append(out, strings.ToLower(m[1]))
		}
	}
	return out
}

func anyEntry(entries []gapEntry, fn func(gapEntry) bool) bool {
	return slices.ContainsFunc(entries, fn)
}

func filterEntries(entries []gapEntry, fn func(gapEntry) bool) []gapEntry {
	var out []gapEntry
	for _, e := range entries {
		if fn(e) {
			out = append(out, e)
		}
	}
	return out
}

// searchNote is what one search did not cover, in up to two sentences: the
// kinds and namespaces the query named, whether results are still loading,
// and which kinds failed to read. Broad searches keep access limits quiet;
// collection limits are always said where they can hide a match. exhausted
// says the repeated reads of a loading search ran out of time.
func searchNote(cov *resourceapi.SearchCoverage, hits []SearchHit, query string, exhausted bool) []omniNotePart {
	if cov == nil {
		return nil
	}
	entries := gapEntries(cov)
	namesKind := len(queryKinds(query)) > 0
	if len(entries) == 0 {
		if len(cov.Gaps) > 0 {
			return nil // objects a filter could not judge, not something unsearched
		}
		var out []omniNotePart
		switch {
		case slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByNamespaceCollection):
			out = append(out, omniNotePart{text: "Radar collects some kinds only in some namespaces; matches for them elsewhere won't show."})
		case slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByKindCollection) && len(hits) == 0:
			out = append(out, omniNotePart{text: "Radar doesn't watch every kind; search kind:<name> to include one."})
		}
		if strings.TrimSpace(query) != "" && len(hits) == 0 && !namesKind {
			out = append(out, omniNotePart{text: "Kubernetes Events aren't included in a broad search.", action: "Search Events", addKind: "Event"})
		}
		return out
	}

	label := kindLabeler(entries, hits)
	with := func(reasons ...string) []gapEntry {
		return filterEntries(entries, func(e gapEntry) bool { return slices.Contains(reasons, e.reason) })
	}
	names := func(es []gapEntry, conj string, plurals bool) string {
		var out []string
		for _, e := range es {
			if n := label(e, plurals); !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		return joinNames(out, conj)
	}
	var notes []omniNotePart
	say := func(format string, args ...any) {
		notes = append(notes, omniNotePart{text: fmt.Sprintf(format, args...)})
	}

	if len(with("kind_sync_pending")) > 0 {
		say("%s", cond(exhausted, "Still loading — try again shortly.", "Still loading — results may change."))
	}
	unknown := distinctKinds(with("kind_unknown"))
	// A read_error without names or a count beside an unknown kind: some API
	// groups failed discovery, so the kind may exist there.
	unnamed := func(e gapEntry) bool { return e.kind == "*" && e.count == 0 }
	groupsUnread := len(unknown) > 0 && anyEntry(with("read_error"), unnamed)
	// Loading and failures lead: they are what a retry or a fix can change.
	failed := filterEntries(with("kind_sync_timed_out", "read_error", "radar_credentials_rejected"),
		func(e gapEntry) bool { return !groupsUnread || !unnamed(e) })
	if len(failed) > 0 {
		text, one := failedKinds(failed, label, false)
		warning := fmt.Sprintf("Couldn't read %s; matches of %s may be missing.", text, cond(one, "that kind", "those kinds"))
		readErr := func(named bool) func(gapEntry) bool {
			return func(e gapEntry) bool {
				return e.reason == "read_error" && (e.kind != "*") == named && (named || e.count > 0)
			}
		}
		retry := slices.IndexFunc(failed, readErr(true))
		switch {
		case !namesKind && retry >= 0:
			kind := failed[retry].kind
			notes = append(notes, omniNotePart{text: warning + " Search", action: "kind:" + kind, suffix: " to re-check.", addKind: kind})
		case !namesKind && anyEntry(failed, readErr(false)):
			say("%s Search kind:<name> to re-check one.", warning)
		default:
			say("%s", warning)
		}
	}
	if unchecked := with("user_permission_check_failed"); len(unchecked) > 0 {
		text, _ := failedKinds(unchecked, label, true)
		say("Couldn't check your access to %s.", text)
	}
	if len(unknown) > 0 {
		noun := fmt.Sprintf("No %s named %s", cond(len(unknown) == 1, "kind", "kinds"), names(unknown, "or", false))
		if groupsUnread {
			say("%s found, but some API groups couldn't be read.", noun)
		} else {
			say("%s here — not installed, or misspelled?", noun)
		}
	}
	// Kinds Radar reads directly instead of watching: their list works.
	if direct := filterEntries(with("kind_not_searchable"), func(e gapEntry) bool { return e.kind != "*" }); len(direct) > 0 {
		first := direct[0]
		notes = append(notes, omniNotePart{
			text: names(direct, "and", true) + " can't be searched.", action: "Open the " + label(first, true) + " list instead.",
			openList: &resourceapi.KindRef{Kind: first.kind, Group: first.group},
		})
	}
	if es := distinctKinds(with("kind_not_watchable")); len(es) > 0 {
		say("Radar can't collect %s: the API doesn't support list and watch.", names(es, "or", true))
	}

	namespacesOf := func(reason string) []string {
		var out []string
		for _, e := range with(reason) {
			out = append(out, e.namespaces...)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	quoted := func(nss []string) string {
		out := make([]string, len(nss))
		for i, ns := range nss {
			out[i] = "'" + ns + "'"
		}
		return joinNames(out, "and")
	}
	sayNamespaces := func(nss []string, one, many string) {
		if len(nss) == 1 {
			say("Namespace %s %s.", quoted(nss), one)
		} else if len(nss) > 1 {
			say("Namespaces %s %s.", quoted(nss), many)
		}
	}
	sayNamespaces(namespacesOf("namespace_not_found"), "doesn't exist on this cluster", "don't exist on this cluster")
	sayNamespaces(namespacesOf("user_namespace_not_visible"), "wasn't found in what you can see", "weren't found in what you can see")
	sayNamespaces(namespacesOf("outside_namespace_pin"), "wasn't searched: Radar is pinned to another namespace", "weren't searched: Radar is pinned to another namespace")
	uncollected := namespacesOf("radar_namespace_not_collected")
	if len(uncollected) > 0 && anyEntry(with("radar_namespace_not_collected"), func(e gapEntry) bool { return e.someKinds }) {
		say("Some kinds weren't searched in %s %s: Radar here watches only some namespaces.",
			cond(len(uncollected) == 1, "namespace", "namespaces"), quoted(uncollected))
	} else {
		sayNamespaces(uncollected, "wasn't searched: Radar here watches only some namespaces", "weren't searched: Radar here watches only some namespaces")
	}
	if es := distinctKinds(with("findings_scan_incomplete")); len(es) > 0 {
		say("Radar ran out of time searching the findings of %s, so a CVE or package missing here may be in a report it left out.", names(es, "and", true))
	}
	if es := distinctKinds(with("user_forbidden")); len(es) > 0 {
		tip := ""
		if anyEntry(es, func(e gapEntry) bool { return e.wholeNamespaceScope }) {
			tip = " Try narrowing with ns:<namespace>."
		}
		say("Your access doesn't include all %s.%s", names(es, "or", true), tip)
	}
	if es := distinctKinds(with("radar_forbidden")); len(es) > 0 {
		say("Radar isn't allowed to read %s on this cluster.", names(es, "or", true))
	}
	if es := distinctKinds(with("radar_kind_not_collected")); len(es) > 0 {
		say("Radar doesn't watch %s on this cluster, so they weren't searched.", names(es, "or", true))
	}
	return notes[:min(len(notes), noteMaxSentences)]
}
