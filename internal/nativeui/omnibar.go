package nativeui

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// The search box in the top bar, the web UI's omnibar
// (web/src/components/ui/Omnibar.tsx): resources from /api/search with the
// window's commands around them, opened with Ctrl+K.

type SearchMatch struct {
	Token string `json:"token"`
	// Site is "name", "namespace", "kind", "image", "label:k",
	// "annotation:k" or "content:path".
	Site string `json:"site"`
}

type SearchHit struct {
	Kind           string        `json:"kind"`
	Group          string        `json:"group"`
	Namespace      string        `json:"namespace"`
	Name           string        `json:"name"`
	Matched        []SearchMatch `json:"matched"`
	SummaryContext *struct {
		Health     string `json:"health"`
		IssueCount int    `json:"issueCount"`
	} `json:"summaryContext"`
}

type SearchResult struct {
	Hits         []SearchHit                 `json:"hits"`
	Total        int                         `json:"total"`
	TotalMatched int                         `json:"total_matched"`
	Coverage     *resourceapi.SearchCoverage `json:"coverage"`
}

func (r *SearchResult) loading() bool {
	return r != nil && r.Coverage != nil && slices.ContainsFunc(r.Coverage.Gaps, func(g resourceapi.Gap) bool { return g.Code == "kind_sync_pending" })
}

// Search looks for q in the whole cluster: the query's own ns: filters are
// the only namespaces it keeps to.
func (c *Client) Search(ctx context.Context, q string) (SearchResult, error) {
	return c.SearchLimit(ctx, q, 20)
}

func (c *Client) SearchLimit(ctx context.Context, q string, limit int) (SearchResult, error) {
	var out SearchResult
	err := c.do(ctx, http.MethodGet, "/search", url.Values{
		"q": {q}, "limit": {strconv.Itoa(limit)}, "include": {"none"}, "context": {"status"}, "globalNs": {"1"},
	}, &out)
	return out, err
}

// RecentResource is an object opened from the search box.
type RecentResource struct {
	Kind      string `json:"kind"`
	Group     string `json:"group,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

const (
	omniDebounce   = 120 * time.Millisecond
	omniFreshFor   = 2 * time.Second
	omniMaxRecents = 7
	// While a search says kinds are still loading it is read again, for long
	// enough that a kind's watch either finishes or is reported as failed.
	omniRetryEvery = 5 * time.Second
	omniRetryFor   = 60 * time.Second
	chordTimeout   = 500 * time.Millisecond
)

// searchFilter is one key:value modifier of the query, shown as a pill.
type searchFilter struct{ key, value string }

type omnibar struct {
	text    string
	pills   []searchFilter
	allPill bool // every pill shows, over several lines
	open    bool

	input   ui.Handle
	mount   int // a new one drops the input's focus
	focused bool
	toEnd   bool   // the caret goes after the text put back by Backspace
	context string // the context the pills and results belong to

	// The modifier being typed, its values and the one highlighted.
	dismissed bool
	suggestAt int

	rows     []omniRow
	selected string
	moved    bool // the user chose the row; else the top one is
	reveal   bool
	pointer  [2]float32
	pointed  bool
	visible  int // rows that fit the list, as a page key moves

	wanted    string // the query asked for last
	gen       int
	cancel    context.CancelFunc
	fetching  bool
	result    *SearchResult
	resultOf  string // the query result answers
	resultAt  time.Time
	err       error
	waitSince time.Time
	exhausted bool

	recents map[string][]RecentResource
}

const (
	rowResource = iota
	rowCommand
	rowInvestigate
)

type omniRow struct {
	id         string
	kind       int
	hit        SearchHit
	cmd        omniCommand
	text       string
	namespaces []string
	section    string
}

const (
	sectionRecent    = "Recently viewed"
	sectionLeading   = "leading"
	sectionResources = "Resources"
)

type omniCommand struct {
	id, label, sublabel string
	category            string
	icon                *ui.SVG
	shortcut            string
	terms               []string
	bonus               float64
	run                 func()
}

const (
	catViews      = "Views"
	catKinds      = "Resource Kinds"
	catNamespaces = "Namespaces"
	catClusters   = "Clusters"
	catActions    = "Actions"
)

var omniCategories = []string{catViews, catKinds, catNamespaces, catClusters, catActions}

// viewCommands are the views in the web UI's palette order, with the keys
// that open them (web/src/utils/viewShortcuts.ts).
var viewCommands = []struct {
	view  string
	key   ui.Key
	keys  string
	terms []string
}{
	{viewHome, ui.KeyH, "g h", nil},
	{viewResources, ui.KeyR, "g r", nil},
	{viewIssues, ui.KeyI, "g i", nil},
	{viewTopology, ui.KeyT, "g t", nil},
	{viewApps, ui.KeyA, "g a", nil},
	{viewTimeline, ui.KeyL, "g l", nil},
	{viewHelm, ui.KeyM, "g m", nil},
	{viewTraffic, ui.KeyF, "g f", nil},
	{viewChecks, ui.KeyU, "g u", nil},
	{viewCapacity, ui.KeyP, "g p", nil},
	{viewGPUs, 0, "", []string{"gpu", "accelerators", "nvidia", "mig", "dra"}},
	{viewCost, ui.KeyC, "g c", nil},
}

func railItemFor(view string) railItem {
	for _, it := range railItems {
		if it.view == view {
			return it
		}
	}
	return railItem{view: view, label: view, icon: lucide.List}
}

// globalShortcuts are the web UI's keys that work on every page. The letters
// step aside while a field takes text.
func (a *App) globalShortcuts(c *ui.Context) {
	// A shell owns its keys: Ctrl+K there cuts the line.
	inShell := a.dock.shellFocused(c)
	if !inShell && c.Shortcut(ui.Cmd, ui.KeyK) {
		a.omni.show(a, c.Now())
		a.omni.input.SelectAll(c)
	}
	if !inShell && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyD) {
		a.openDiagnostics()
	}
	if c.FocusTakesText() || inShell {
		a.chordAt = time.Time{}
		return
	}
	a.dockShortcuts(c)
	if !a.chordAt.IsZero() {
		if c.Now().Sub(a.chordAt) > chordTimeout {
			a.chordAt = time.Time{}
		} else {
			if c.Shortcut(0, ui.KeyS) {
				a.chordAt = time.Time{}
				a.openSettings(settingsOverview)
				return
			}
			for _, v := range viewCommands {
				if v.key != 0 && c.Shortcut(0, v.key) {
					a.chordAt = time.Time{}
					a.openView(v.view)
					return
				}
			}
		}
	}
	if c.Shortcut(0, ui.KeyG) {
		a.chordAt = c.Now()
	}
	if c.Shortcut(0, ui.KeyN) {
		a.openNamespaceMenu()
	}
	if c.Shortcut(0, ui.KeyC) {
		a.openContextMenu()
	}
	if c.Shortcut(0, ui.KeyT) {
		a.setDark(!a.shell.dark)
	}
	if c.Shortcut(ui.Shift, ui.KeySlash) {
		a.helpOpen = true
	}
}

var wellKnownGroups = []string{
	"apps", "batch", "autoscaling", "policy", "networking.k8s.io", "rbac.authorization.k8s.io", "storage.k8s.io",
	"scheduling.k8s.io", "coordination.k8s.io", "apiextensions.k8s.io", "admissionregistration.k8s.io",
	"apiregistration.k8s.io", "certificates.k8s.io", "events.k8s.io", "discovery.k8s.io", "flowcontrol.apiserver.k8s.io",
	"node.k8s.io", "authentication.k8s.io", "authorization.k8s.io",
}

// omniCommands are what the box offers beside the cluster's objects.
func (a *App) omniCommands() []omniCommand {
	var out []omniCommand
	for _, v := range viewCommands {
		if v.view == viewGPUs && !a.gpuDiscovered {
			continue
		}
		it := railItemFor(v.view)
		out = append(out, omniCommand{
			id: "view-" + v.view, label: "Go to " + it.label, category: catViews, icon: it.icon(), shortcut: v.keys, terms: v.terms,
			run: func() { a.openView(v.view) },
		})
	}
	for _, k := range a.searchableKinds() {
		bonus := 0.0
		if k.Group == "" {
			bonus = 10
		} else if slices.Contains(wellKnownGroups, k.Group) {
			bonus = 5
		}
		terms := []string{k.Name, k.Kind}
		if k.Group == "apiextensions.k8s.io" && k.Kind == "CustomResourceDefinition" {
			terms = append(terms, "crd", "crds")
		}
		out = append(out, omniCommand{
			id: "kind-" + k.Name + "-" + k.Group, label: k.Kind, sublabel: k.Group, category: catKinds, icon: kindIcon(k.Kind, k.Group),
			terms: append(terms, k.ShortNames...), bonus: bonus,
			run: func() { a.openKindNamed(k.Kind, k.Group) },
		})
	}
	out = append(out, a.contextCommands()...)
	for _, ns := range a.namespaces {
		out = append(out, omniCommand{id: "ns-" + ns, label: ns, category: catNamespaces, run: func() { a.setNamespaces([]string{ns}) }})
	}
	out = append(out,
		omniCommand{id: "ns-all", label: "All Namespaces", category: catNamespaces, run: func() { a.setNamespaces(nil) }},
		omniCommand{id: "action-theme", label: "Toggle Theme", category: catActions, icon: lucide.Sun(), shortcut: "t", run: func() { a.setDark(!a.shell.dark) }},
	)
	if a.notesAvailable() {
		out = append(out, omniCommand{
			id: "action-whats-new", label: "What's new", category: catActions, icon: lucide.Megaphone(),
			terms: []string{"release notes", "changelog", "updates", "new features"}, run: a.openWhatsNew,
		})
	}
	if a.OpenURL != nil {
		out = append(out, omniCommand{
			id: "action-community", label: "Radar community on Slack", category: catActions, icon: slackIcon,
			terms: []string{"slack", "community", "help", "support", "chat", "question"},
			run: func() {
				if err := a.OpenURL(communityURL); err != nil {
					log.Printf("[nativeui] Failed to open %s: %v", communityURL, err)
				}
			},
		})
	}
	return append(out, omniCommand{
		id: "action-diagnostics", label: "Diagnostics", category: catActions, icon: lucide.Stethoscope(),
		terms: []string{"debug", "health", "status", "snapshot"}, run: a.openDiagnostics,
	})
}

// searchableKinds are the kinds the API lists, each once; the sidebar's own
// before discovery answers.
func (a *App) searchableKinds() []APIResource {
	all := a.catalog.all
	if len(all) == 0 {
		for _, s := range a.catalog.Sections() {
			for _, it := range s.Items {
				all = append(all, APIResource{Name: it.Resource, Kind: it.Kind, Group: it.Group, Verbs: []string{"list"}})
			}
		}
	}
	seen := map[string]bool{}
	var out []APIResource
	for _, r := range all {
		key := r.Name + "/" + r.Group
		if seen[key] || !slices.Contains(r.Verbs, "list") {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func (a *App) contextCommands() []omniCommand {
	type shown struct{ name, base string }
	var labels []shown
	count := map[shown]int{}
	for _, x := range a.contexts {
		n, of := parseContextName(orDefault(x.OriginalName, x.Name)), parseContextName(x.Cluster)
		meta := orDefault(n.provider, of.provider)
		if region := orDefault(n.region, of.region); region != "" {
			meta = strings.TrimPrefix(meta+" · "+region, " · ")
		}
		l := shown{n.cluster, cond(x.IsCurrent, "current", meta)}
		labels = append(labels, l)
		count[l]++
	}
	var out []omniCommand
	for i, x := range a.contexts {
		l := labels[i]
		sub := l.base
		// Two contexts that would read the same are told apart by their names.
		if count[l] > 1 {
			sub = strings.TrimPrefix(sub+" · "+x.Name, " · ")
		}
		out = append(out, omniCommand{
			id: "context-" + x.Name, label: l.name, sublabel: sub, category: catClusters, icon: lucide.Server(),
			terms: []string{x.Name, parseContextName(orDefault(x.OriginalName, x.Name)).account},
			run: func() {
				a.switchContext(x.Name)
			},
		})
	}
	return out
}

// matchScore ranks exact over prefix over word start over substring; a
// shorter text wins a tie.
func matchScore(text, query string) float64 {
	text, query = strings.ToLower(text), strings.ToLower(query)
	i := strings.Index(text, query)
	if query == "" || i < 0 {
		return 0
	}
	base := 50.0
	switch {
	case text == query:
		base = 150
	case i == 0:
		base = 100
	case strings.ContainsRune(" /-.", rune(text[i-1])):
		base = 75
	}
	return base + float64(len(query))/float64(len(text))*20
}

func (it omniCommand) score(query string) float64 {
	best := max(matchScore(it.label, query), float64(int(max(matchScore(it.sublabel, query), matchScore(it.category, query))*0.6)))
	for _, t := range it.terms {
		best = max(best, matchScore(t, query))
	}
	if best > 0 {
		best += it.bonus
	}
	return best
}

// strongKind is a kind whose name is, or starts with, what was typed: those
// come before the objects.
const strongKind = 100

func (o *omnibar) free() string { return strings.TrimSpace(o.text) }

func (o *omnibar) query() string {
	var parts []string
	for _, f := range o.pills {
		parts = append(parts, f.key+":"+f.value)
	}
	if t := o.free(); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, " ")
}

func (o *omnibar) searching() bool { return len([]rune(o.query())) >= 2 }

// current is whether the results shown answer what is typed now.
func (o *omnibar) current() bool { return o.result != nil && o.resultOf == o.query() }

func (o *omnibar) stale() bool { return o.searching() && !o.current() }

func (o *omnibar) pillValues(key string) []string {
	var out []string
	for _, f := range o.pills {
		if f.key == key {
			out = append(out, f.value)
		}
	}
	return out
}

func (o *omnibar) addFilter(f searchFilter) {
	if !slices.Contains(o.pills, f) {
		o.pills = append(slices.Clone(o.pills), f)
	}
}

// show opens the box. Empty, it starts with the namespaces picked as filters,
// so a search narrowed to them says so and can be widened.
func (o *omnibar) show(a *App, now time.Time) {
	if o.open {
		return
	}
	o.open, o.moved, o.exhausted, o.pointed = true, false, false, false
	o.waitSince = time.Time{}
	if len(o.pills) == 0 && o.text == "" {
		for _, ns := range a.ns.picks {
			o.pills = append(o.pills, searchFilter{"ns", ns})
		}
	}
	if o.result != nil && now.Sub(o.resultAt) > omniFreshFor {
		o.wanted = ""
	}
}

// hide closes the box and lets go of the keyboard. clear empties it too, as
// choosing a row does; Escape keeps what was typed.
func (o *omnibar) hide(clear bool) {
	if o.cancel != nil {
		o.cancel()
		o.cancel = nil
	}
	o.gen++
	o.open, o.focused, o.fetching, o.wanted = false, false, false, ""
	o.mount++
	if clear {
		o.text, o.pills, o.allPill = "", nil, false
	}
}

// sync forgets another cluster's results and asks for what is typed.
func (o *omnibar) sync(a *App) {
	if o.context != a.context {
		if o.context != "" {
			o.result, o.resultOf, o.err, o.pills, o.wanted = nil, "", nil, nil, ""
		}
		o.context = a.context
	}
	if !o.open {
		return
	}
	q := o.query()
	if q == o.wanted {
		return
	}
	o.wanted, o.moved, o.exhausted, o.waitSince = q, false, false, time.Time{}
	o.gen++
	if o.cancel != nil {
		o.cancel()
		o.cancel = nil
	}
	o.fetching = false
	if !o.searching() {
		return
	}
	o.after(a, omniDebounce, func() { o.load(a, q) })
}

// after runs fn on the UI thread, unless another query came meanwhile.
func (o *omnibar) after(a *App, d time.Duration, fn func()) {
	gen := o.gen
	time.AfterFunc(d, func() {
		a.post(func() {
			if gen == o.gen && o.open {
				fn()
			}
		})
	})
}

func (o *omnibar) load(a *App, q string) {
	o.gen++
	gen := o.gen
	ctx, cancel := context.WithCancel(context.Background())
	o.cancel, o.fetching = cancel, true
	go func() {
		defer cancel()
		res, err := a.client.Search(ctx, q)
		a.post(func() {
			if gen != o.gen {
				return
			}
			o.fetching, o.cancel = false, nil
			o.err, o.resultOf, o.resultAt = err, q, time.Now()
			if err != nil {
				if !IsUnavailable(err) {
					log.Printf("[nativeui] Search failed: %v", err)
				}
				o.result = &SearchResult{}
				return
			}
			o.result = &res
			if !res.loading() {
				o.waitSince = time.Time{}
				return
			}
			if o.waitSince.IsZero() {
				o.waitSince = time.Now()
			}
			if time.Since(o.waitSince) >= omniRetryFor {
				o.exhausted = true
				return
			}
			o.after(a, omniRetryEvery, func() { o.load(a, q) })
		})
	}()
}

// note is what the shown results did not cover.
func (o *omnibar) note() []omniNotePart {
	if !o.searching() || o.err != nil || !o.current() {
		return nil
	}
	return searchNote(o.result.Coverage, o.result.Hits, o.resultOf, o.exhausted)
}

// build lists the rows in the order they show, which is the arrows' order.
func (o *omnibar) build(a *App) {
	free := o.free()
	launcher := free == "" && len(o.pills) == 0
	type scored struct {
		omniCommand
		score float64
	}
	var cmds []scored
	if free != "" || launcher {
		for _, it := range a.omniCommands() {
			switch {
			case launcher && (it.category == catViews || it.category == catActions):
				cmds = append(cmds, scored{it, 1})
			case !launcher:
				if s := it.score(free); s > 0 {
					cmds = append(cmds, scored{it, s})
				}
			}
		}
		slices.SortStableFunc(cmds, func(x, y scored) int { return cmp.Compare(y.score, x.score) })
	}
	o.rows = o.rows[:0]
	command := func(it omniCommand, section string) {
		o.rows = append(o.rows, omniRow{id: "cmd:" + it.id, kind: rowCommand, cmd: it, section: section})
	}
	resource := func(h SearchHit, prefix, section string) {
		o.rows = append(o.rows, omniRow{
			id: strings.Join([]string{prefix, h.Kind, h.Group, h.Namespace, h.Name}, ":"), kind: rowResource, hit: h, section: section,
		})
	}

	if launcher {
		for _, r := range o.recents[a.context] {
			resource(SearchHit{Kind: r.Kind, Group: r.Group, Namespace: r.Namespace, Name: r.Name}, "recent", sectionRecent)
		}
	}
	leading := map[string]bool{}
	if len([]rune(free)) >= 2 {
		for _, x := range cmds {
			if x.category == catKinds && x.score >= strongKind && len(leading) < 5 {
				leading[x.id] = true
				command(x.omniCommand, sectionLeading)
			}
		}
	}
	if o.searching() && o.result != nil && o.err == nil {
		for _, h := range o.result.Hits {
			resource(h, "res", sectionResources)
		}
	}
	// Searching, only the best commands stay, so the objects keep their room.
	cmds = slices.DeleteFunc(cmds, func(x scored) bool { return leading[x.id] })
	if !launcher {
		cmds = cmds[:min(len(cmds), 8)]
	}
	for _, cat := range omniCategories {
		for _, x := range cmds {
			if x.category == cat {
				command(x.omniCommand, cat)
			}
		}
	}
	if free != "" {
		if ag, _, ok := a.ai.chosen(); ok && ag.Questions {
			o.rows = append(o.rows, omniRow{id: "investigate", kind: rowInvestigate, text: free, namespaces: o.pillValues("ns")})
		}
	}

	if !o.moved || o.index() < 0 {
		o.selected = ""
		if len(o.rows) > 0 {
			o.selected = o.rows[0].id
		}
	}
}

func (o *omnibar) index() int {
	return slices.IndexFunc(o.rows, func(r omniRow) bool { return r.id == o.selected })
}

func (o *omnibar) move(by int) {
	if len(o.rows) == 0 {
		return
	}
	o.selected = o.rows[min(max(o.index()+by, 0), len(o.rows)-1)].id
	o.moved, o.reveal = true, true
}

// enter runs the chosen row, unless it answers an older query: then the row
// under Enter may not be the one the user is about to see.
func (o *omnibar) enter(a *App) {
	i := o.index()
	if i < 0 {
		return
	}
	r := o.rows[i]
	// Investigate is first only until results land; an Enter before then is
	// someone looking for a resource.
	if r.kind == rowInvestigate && o.stale() && !o.moved {
		return
	}
	o.run(a, r)
}

func (o *omnibar) run(a *App, r omniRow) {
	if r.kind == rowResource && r.section == sectionResources && o.stale() {
		return
	}
	o.hide(true)
	switch r.kind {
	case rowCommand:
		r.cmd.run()
	case rowInvestigate:
		nss := slices.Clone(r.namespaces)
		a.askAbout(r.text, nil, &nss)
		a.ai.startErr, a.ai.capacity = nil, nil
		a.closeAIRun()
		a.showPage(pageAI)
	default:
		if a.openHit(r.hit) {
			a.recordRecent(RecentResource{Kind: r.hit.Kind, Group: r.hit.Group, Namespace: r.hit.Namespace, Name: r.hit.Name})
		}
	}
}

// openHit lists the object's kind with the object open beside it.
func (a *App) openHit(h SearchHit) bool {
	item, ok := a.openKindNamed(h.Kind, h.Group)
	if ok {
		a.openDetail(item, h.Namespace, h.Name)
	}
	return ok
}

func (a *App) openKindNamed(kind, group string) (KindItem, bool) {
	item, ok := a.catalog.ForRef(kind, group)
	if !ok {
		a.toast = "Radar can't open " + kind + " objects here"
		return item, false
	}
	a.openKind(item)
	return item, true
}

// SetRecents gives the box what SaveRecents kept.
func (a *App) SetRecents(r map[string][]RecentResource) { a.omni.recents = r }

// recordRecent keeps r first in its cluster's list: a name means nothing in
// another one.
func (a *App) recordRecent(r RecentResource) {
	if a.context == "" {
		return
	}
	o := &a.omni
	if o.recents == nil {
		o.recents = map[string][]RecentResource{}
	}
	next := []RecentResource{r}
	for _, x := range o.recents[a.context] {
		if x != r && len(next) < omniMaxRecents {
			next = append(next, x)
		}
	}
	o.recents[a.context] = next
	if a.SaveRecents != nil {
		if err := a.SaveRecents(o.recents); err != nil {
			log.Printf("[nativeui] Failed to save the recently viewed resources: %v", err)
		}
	}
}

// Modifiers being typed.

// filterAliases are the ones internal/search/parse.go reads.
var filterAliases = map[string]string{
	"ns": "ns", "n": "ns", "namespace": "ns", "kind": "kind", "k": "kind", "label": "label", "l": "label",
	"image": "image", "img": "image", "cluster": "cluster", "c": "cluster",
}

var typedFilterRE = regexp.MustCompile(`^([a-zA-Z]+):(\S*)$`)

// typedFilter is the modifier at the end of text, its value so far, and the
// text before it.
func typedFilter(text string) (key, partial, before string, ok bool) {
	i := strings.LastIndexByte(text, ' ') + 1
	m := typedFilterRE.FindStringSubmatch(text[i:])
	if m == nil {
		return "", "", "", false
	}
	key, ok = filterAliases[strings.ToLower(m[1])]
	return key, m[2], text[:i], ok
}

const maxSuggestions = 50

// suggestions are the values the modifier being typed can take: the ones
// that start with what is typed, then those that contain it.
func (o *omnibar) suggestions(a *App) (key, partial string, values []string) {
	key, partial, _, ok := typedFilter(o.text)
	if !ok || o.dismissed || !o.open {
		return "", "", nil
	}
	var all []string
	switch key {
	case "ns":
		all = a.namespaces
	case "kind":
		for _, k := range a.searchableKinds() {
			all = append(all, k.Kind)
		}
		slices.Sort(all)
		all = slices.Compact(all)
	}
	p := strings.ToLower(partial)
	var contains []string
	for _, v := range all {
		if l := strings.ToLower(v); strings.HasPrefix(l, p) {
			values = append(values, v)
		} else if strings.Contains(l, p) {
			contains = append(contains, v)
		}
	}
	values = append(values, contains...)
	return key, partial, values[:min(len(values), maxSuggestions)]
}

// accept turns the modifier being typed into a pill with value.
func (o *omnibar) accept(value string) {
	key, _, before, ok := typedFilter(o.text)
	if !ok {
		return
	}
	o.addFilter(searchFilter{key, value})
	o.text, o.dismissed, o.suggestAt = before, false, 0
}

// typed follows a change of the text: a space after a whole modifier makes
// it a pill.
func (o *omnibar) typed(a *App, now time.Time) {
	o.dismissed, o.suggestAt = false, 0
	if whole, ok := strings.CutSuffix(o.text, " "); ok {
		if _, partial, _, ok := typedFilter(whole); ok && partial != "" {
			o.text = whole
			o.accept(partial)
		}
	}
	o.show(a, now)
}

// key takes the keys that move through the rows before the input does.
func (o *omnibar) key(a *App, k ui.TextKey) bool {
	if k.Mods != 0 {
		return false
	}
	if _, _, values := o.suggestions(a); len(values) > 0 {
		switch k.Key {
		case ui.KeyDown:
			o.suggestAt = min(o.suggestAt+1, len(values)-1)
			o.reveal = true
			return true
		case ui.KeyUp:
			o.suggestAt = max(o.suggestAt-1, 0)
			o.reveal = true
			return true
		case ui.KeyEnter, ui.KeyTab:
			o.accept(values[min(o.suggestAt, len(values)-1)])
			k.SetText(o.text)
			return true
		case ui.KeyEscape:
			o.dismissed = true
			return true
		}
	}
	switch k.Key {
	case ui.KeyEscape:
		o.hide(false)
	case ui.KeyDown:
		o.move(1)
	case ui.KeyUp:
		o.move(-1)
	case ui.KeyPageDown:
		o.move(max(1, o.visible-1))
	case ui.KeyPageUp:
		o.move(-max(1, o.visible-1))
	case ui.KeyEnter:
		if o.open {
			o.enter(a)
			k.SetText(o.text)
		}
	case ui.KeyBackspace:
		if k.Text() != "" || len(o.pills) == 0 {
			return false
		}
		last := o.pills[len(o.pills)-1]
		o.pills = slices.Clone(o.pills[:len(o.pills)-1])
		o.text, o.dismissed = last.key+":"+last.value, false
		k.SetText(o.text)
		o.toEnd = true
	default:
		return false
	}
	return true
}

// contentMatch says where a hit matched when its name, kind and namespace
// have nothing of what was typed.
func contentMatch(matched []SearchMatch) string {
	if len(matched) == 0 {
		return ""
	}
	event, findings := true, true
	for _, m := range matched {
		path, ok := strings.CutPrefix(m.Site, "content:")
		if !ok {
			return ""
		}
		root, _, _ := strings.Cut(path, ".")
		event = event && slices.Contains([]string{"reason", "message", "type", "involvedObject", "related"}, root)
		findings = findings && strings.HasPrefix(path, "report.")
	}
	return cond(event, "in event", cond(findings, "in findings", "in spec"))
}

// textRun is a piece of a label, marked where it is what was searched for.
type textRun struct {
	text string
	hit  bool
}

// markMatches splits text at every token, the longest first at each place.
func markMatches(text string, tokens []string) []textRun {
	lower := strings.ToLower(text)
	if len(lower) != len(text) { // offsets would not line up
		return []textRun{{text: text}}
	}
	toks := slices.DeleteFunc(slices.Clone(tokens), func(t string) bool { return t == "" })
	slices.SortStableFunc(toks, func(x, y string) int { return len(y) - len(x) })
	var out []textRun
	last := 0
	for i := 0; i < len(lower); {
		n := 0
		for _, t := range toks {
			if strings.HasPrefix(lower[i:], strings.ToLower(t)) {
				n = len(t)
				break
			}
		}
		if n == 0 {
			i++
			continue
		}
		if i > last {
			out = append(out, textRun{text: text[last:i]})
		}
		out = append(out, textRun{text[i : i+n], true})
		i += n
		last = i
	}
	if last < len(text) {
		out = append(out, textRun{text: text[last:]})
	}
	return out
}

func tokensAt(matched []SearchMatch, site string) []string {
	var out []string
	for _, m := range matched {
		if m.Site == site {
			out = append(out, m.Token)
		}
	}
	return out
}
