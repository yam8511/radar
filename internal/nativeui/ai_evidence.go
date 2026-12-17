package nativeui

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// What Radar's tools returned during an investigation, as cards: one card per
// fact, the newest reading of it on top. The agent's verdict cites results; a
// citation names a card only when exactly one fits it
// (web/src/components/diagnose/investigationEvidence, investigationCase.ts).

type evRelevance int

const (
	onTarget  evRelevance = iota // about the resource investigated
	nearIt                       // the tool tied it to that resource
	elsewhere                    // neither
)

type evTier int

const (
	tierKey evTier = iota
	tierSupporting
	tierContext
	tierChecked
)

const (
	evError   = "error"
	evAlert   = "alert"
	evWarning = "warning"
	evInfo    = "info"
	evNone    = "neutral"
)

var evToneRank = map[string]int{evError: 0, evAlert: 1, evWarning: 2, evInfo: 3, evNone: 4}

// evSource is one finished call of a Radar tool.
type evSource struct {
	turn, order int
	step        *AIStep
	tool        string
	args        map[string]any
	ok          bool // known to have succeeded
}

type evSubject struct {
	kind, group             string
	anyGroup                bool // the tool did not say the group
	ns, name                string
	container, stream, word string
}

type evChip struct{ text, tone string }

type evFact struct{ label, value, tone string }

type evPoint struct {
	at time.Time
	v  float64
}

type evSeries struct {
	name   string
	points []evPoint
}

// evBlock is one piece of a card's body.
type evBlock struct {
	kind   string // chips, text, hint, warn, error, head, log, facts, row, event, change, chart, created
	text   string
	detail string
	right  string
	tone   string
	named  bool // the row the investigation is about
	lines  []string
	chips  []evChip
	facts  []evFact
	count  int
	at     time.Time
	change *issuesapi.RecentChange
	series []evSeries
	unit   string
	ref    *aiPin
}

type evObservation struct {
	group     *evGroup
	src       *evSource
	rev       int
	relevance evRelevance
	tier      evTier
	tone      string
	title     string
	summary   string
	blocks    []evBlock
	subject   evSubject
	// also are other objects its rows name; mentions is text that may name a Pod.
	also     []evSubject
	mentions []string
	checked  string // what an empty read looked for
	past     bool   // a later check did not find it
}

type evGroup struct {
	kind, id string
	all      []*evObservation
	latest   *evObservation
}

func (g *evGroup) key() string { return g.kind + "\x00" + g.id }
func (g *evGroup) past() bool  { return g.latest.past }

type evLimit struct {
	source, text, kind string // kind: error, truncated, history, unknown
}

type aiEvidence struct {
	rev    int
	target aiPin
	groups []*evGroup
	byKey  map[string]*evGroup
	limits []evLimit
	source []*evSource
	pods   map[string]bool // Pods a diagnosis listed as the target's own
	covers map[*evSource]map[string]bool
}

// evidenceOf is the run's evidence, rebuilt when a result arrived.
func (r *aiRunView) evidenceOf() *aiEvidence {
	if r.evidence == nil || r.evidence.rev != r.rev {
		r.evidence = projectEvidence(r.run.pin(), r.turns)
		r.evidence.rev = r.rev
	}
	return r.evidence
}

func projectEvidence(target aiPin, turns []*aiTurn) *aiEvidence {
	ev := &aiEvidence{target: target, byKey: map[string]*evGroup{}, pods: map[string]bool{}, covers: map[*evSource]map[string]bool{}}
	var later []*evSource
	for i, t := range turns {
		for _, it := range t.activity {
			s := it.step
			if s == nil || !s.RadarEvidence || s.Status == "running" {
				continue
			}
			src := &evSource{turn: i, order: len(ev.source), step: s, tool: toolName(s.Tool), args: toolArgs(s.Summary), ok: s.IsError != nil && !*s.IsError && !s.Truncated}
			ev.source = append(ev.source, src)
			// Whose Pods a query is about is known once the diagnoses are read.
			if src.tool == "query_prometheus" || src.tool == "get_prometheus_rules" {
				later = append(later, src)
				continue
			}
			ev.read(src)
		}
	}
	for _, src := range later {
		ev.read(src)
	}
	ev.retire(turns)
	return ev
}

func (ev *aiEvidence) limit(source, text, kind string) {
	l := evLimit{source, text, kind}
	if text != "" && !slices.Contains(ev.limits, l) {
		ev.limits = append(ev.limits, l)
	}
}

// observe files a reading of one fact. A reading with a weaker tie to the
// resource never replaces a stronger one.
func (ev *aiEvidence) observe(src *evSource, kind, id string, o evObservation) {
	o.src = src
	if o.relevance == elsewhere {
		o.tier = tierContext
	}
	if o.subject.kind == "" && o.subject.name == "" {
		o.subject = src.subject()
	}
	if kind == "logs" || kind == "startup" || kind == "crash" {
		id += "\x00" + string(rune('0'+o.relevance))
	}
	g := ev.byKey[kind+"\x00"+id]
	if g == nil {
		g = &evGroup{kind: kind, id: id}
		ev.byKey[g.key()] = g
		ev.groups = append(ev.groups, g)
	}
	o.group, o.rev = g, len(g.all)
	g.all = append(g.all, &o)
	if g.latest == nil || o.relevance <= g.latest.relevance {
		g.latest = &o
	}
}

func (s *evSource) arg(k string) string { v, _ := s.args[k].(string); return strings.TrimSpace(v) }

func (s *evSource) subject() evSubject {
	_, known := s.args["group"]
	return evSubject{kind: properKind(s.arg("kind")), group: s.arg("group"), anyGroup: !known, ns: s.arg("namespace"), name: s.arg("name"), container: s.arg("container")}
}

// scope says what the call asked about.
func (s *evSource) scope() string {
	kind, ns, name := properKind(s.arg("kind")), s.arg("namespace"), s.arg("name")
	path := name
	if ns != "" && name != "" {
		path = ns + "/" + name
	}
	switch {
	case kind != "" && name != "":
		return kind + " " + path
	case kind != "" && ns != "":
		return kind + " resources in " + ns
	case kind != "":
		return kind + " resources"
	case name != "":
		return path
	case ns != "":
		return "namespace " + ns
	}
	return "requested scope"
}

func singularKind(k string) string {
	k = strings.ToLower(k)
	switch {
	case strings.HasSuffix(k, "ies"):
		return strings.TrimSuffix(k, "ies") + "y"
	case strings.HasSuffix(k, "sses"), strings.HasSuffix(k, "xes"), strings.HasSuffix(k, "ches"):
		return strings.TrimSuffix(k, "es")
	case strings.HasSuffix(k, "s") && !strings.HasSuffix(k, "ss"):
		return strings.TrimSuffix(k, "s")
	}
	return k
}

func sameKind(a, b string) bool { return singularKind(a) == singularKind(b) }

func (ev *aiEvidence) relevanceOf(s evSubject) evRelevance {
	t := ev.target
	if t.Name != "" && s.name == t.Name && s.ns == t.Namespace && sameKind(s.kind, t.Kind) && (s.anyGroup || strings.EqualFold(s.group, t.Group)) {
		return onTarget
	}
	return elsewhere
}

// retire marks what a check after a change looked for again and did not find.
func (ev *aiEvidence) retire(turns []*aiTurn) {
	type check struct {
		turn int
		keys map[string]bool
	}
	var checks []check
	for i, t := range turns {
		if !t.verify || !t.done || t.err != "" {
			continue
		}
		keys := map[string]bool{}
		for _, g := range ev.groups {
			for _, o := range g.all {
				if o.src.turn != i || !o.src.ok || o.relevance == elsewhere {
					continue
				}
				switch {
				case o.checked == "issues":
					keys["issue"] = true
				case o.checked == "events" || o.checked == "changes":
					keys[g.id] = true
				case g.kind == "network":
					keys[g.key()] = true
				case g.kind == "resource":
					for k := range ev.covers[o.src] {
						keys[k] = true
					}
				}
			}
		}
		checks = append(checks, check{i, keys})
	}
	for _, g := range ev.groups {
		var key string
		switch g.kind {
		case "issue", "startup", "crash":
			key = g.kind
		case "events", "changes":
			key = g.id
		case "network":
			key = g.key()
		default:
			continue
		}
		for _, o := range g.all {
			for _, c := range checks {
				o.past = o.past || (o.relevance != elsewhere && c.turn > o.src.turn && c.keys[key])
			}
		}
	}
}

// adverse is a card that says something is wrong, by what Radar read.
func (o *evObservation) adverse() bool {
	if o.tone != evError && o.tone != evAlert && o.tone != evWarning {
		return false
	}
	switch o.group.kind {
	case "issue", "startup", "crash", "resource", "logs", "events", "dns", "network", "alerts", "helm":
		return true
	}
	return false
}

func adverseTone(o *evObservation) int {
	if !o.adverse() {
		return 3
	}
	return evToneRank[o.tone]
}

// --- The agent's citations ---

// evItem is one sentence of the agent's case, with the reading it is about.
type evItem struct {
	AIEvidenceItem
	index int
	obs   *evObservation // nil without exactly one reading that fits
	src   *evSource      // nil where the citation is not Radar's record
	lost  string         // why it names no card: invalid, unlinked, unplaced, nocard
	rules []string       // hypotheses it contradicts
}

var evRoles = []string{"cause", "symptom", "context", "benign", "demoted", "rules_out"}

var evRoleLabel = map[string]string{
	"cause": "Cause", "symptom": "Symptom", "context": "Context", "benign": "Not a live problem", "demoted": "Less relevant", "rules_out": "Rules out",
}

func (i evItem) older() bool { return i.obs != nil && i.obs != i.obs.group.latest }

// resolve reads the verdict's citations against what Radar returned up to the
// turn that gave it.
func (ev *aiEvidence) resolve(d *AIDiagnosis, turn int) []evItem {
	if d == nil {
		return nil
	}
	bySource := map[*evSource][]*evObservation{}
	for _, g := range ev.groups {
		for _, o := range g.all {
			bySource[o.src] = append(bySource[o.src], o)
		}
	}
	out := make([]evItem, len(d.Evidence))
	for i, it := range d.Evidence {
		e := evItem{AIEvidenceItem: it, index: i}
		for _, s := range ev.source {
			if it.Ref != "" && s.step.EvidenceRef == it.Ref && s.turn <= turn {
				if e.src != nil {
					e.src = nil
					break
				}
				e.src = s
			}
		}
		switch {
		case !slices.Contains(evRoles, it.Role):
			e.lost = "invalid"
		case it.Status != "linked" || e.src == nil || !e.src.ok:
			e.src, e.lost = nil, "unlinked"
		default:
			all := bySource[e.src]
			var fit []*evObservation
			for _, o := range all {
				if ev.fits(it.Subject, o, len(all) == 1) {
					fit = append(fit, o)
				}
			}
			switch len(fit) {
			case 1:
				e.obs = fit[0]
			case 0:
				e.lost = "nocard"
			default:
				e.lost = "unplaced"
			}
		}
		out[i] = e
	}
	for _, r := range d.RuledOut {
		if r.EvidenceIndex != nil && *r.EvidenceIndex >= 0 && *r.EvidenceIndex < len(out) && out[*r.EvidenceIndex].obs != nil {
			e := &out[*r.EvidenceIndex]
			e.rules = append(e.rules, r.Hypothesis)
		}
	}
	return out
}

// evWords are the kinds of card an agent's word for an observation covers.
var evWords = map[string][]string{
	"issues":   {"issue"},
	"resource": {"resource", "inventory", "ranking", "posture", "helm", "permissions", "topology", "relationships"},
}

func (o *evObservation) called(word string) bool {
	word, qualifier, _ := strings.Cut(strings.ToLower(word), ":")
	kind := o.group.kind
	if kind == "receipt" {
		kind = orDefault(o.checked, kind)
	}
	if kinds := evWords[word]; kinds != nil {
		return slices.Contains(kinds, kind) || (word == "issues" && kind == "issues")
	}
	return word == kind && (qualifier == "" || strings.HasSuffix(o.group.id, ":"+qualifier))
}

func (ev *aiEvidence) fits(s *AIEvidenceSubject, o *evObservation, sole bool) bool {
	if s == nil {
		return true
	}
	if s.Observation != nil && *s.Observation != "" && !sole && !o.called(*s.Observation) {
		return false
	}
	if o.group.kind == "alerts" && s.Name != nil && strings.HasPrefix(o.title, *s.Name+" ") {
		return true
	}
	want := func(p *string, got string) bool { return p == nil || *p == got }
	names := func(x evSubject) bool {
		if s.Kind != "" && !sameKind(s.Kind, x.kind) {
			return false
		}
		group := s.Group == nil || x.anyGroup || strings.EqualFold(*s.Group, x.group) || (*s.Group == "" && slices.Contains(wellKnownGroups, x.group))
		return group && want(s.Namespace, x.ns) && want(s.Name, x.name)
	}
	if s.Container != nil && o.subject.container != "" && *s.Container != o.subject.container {
		return false
	}
	if s.Stream != nil && o.subject.stream != "" && *s.Stream != o.subject.stream {
		return false
	}
	if names(o.subject) || slices.ContainsFunc(o.also, names) {
		return true
	}
	switch o.group.kind {
	case "logs":
		// A workload's logs are its Pods' logs.
		return names(o.src.subject())
	case "events":
		if sameKind(s.Kind, "Pod") && s.Name != nil && want(s.Namespace, o.subject.ns) {
			if o.relevance != elsewhere && ev.pods[*s.Name] {
				return true
			}
			return slices.ContainsFunc(o.mentions, func(m string) bool { return namesWhole(m, *s.Name) })
		}
	}
	return false
}

// namesWhole is whether text has name as a word of its own, not as the start
// of a longer object name.
func namesWhole(text, name string) bool {
	part := func(b byte) bool {
		return b == '-' || b == '.' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
	}
	for at := 0; name != ""; {
		i := strings.Index(text[at:], name)
		if i < 0 {
			return false
		}
		i += at
		end := i + len(name)
		if (i == 0 || !part(text[i-1])) && (end == len(text) || !part(text[end]) || (text[end] == '.' && end+1 == len(text))) {
			return true
		}
		at = i + 1
	}
	return false
}

// --- What Findings lists ---

func roleRank(roles []evItem) int {
	best := 2
	rank := map[string]int{"cause": 0, "symptom": 1, "rules_out": 2, "context": 3, "benign": 4, "demoted": 5}
	for i, it := range roles {
		if r := rank[it.Role]; i == 0 || r < best {
			best = r
		}
	}
	return best
}

func itemsOn(items []evItem, o *evObservation) []evItem {
	var out []evItem
	for _, it := range items {
		if it.obs == o {
			out = append(out, it)
		}
	}
	return out
}

func citedGroup(items []evItem, g *evGroup) []evItem {
	var out []evItem
	for _, it := range items {
		if it.obs != nil && it.obs.group == g {
			out = append(out, it)
		}
	}
	return out
}

// captured are the cards the story did not show, most telling first; what
// belongs to another object stays out unless the agent cited it.
func (ev *aiEvidence) captured(items []evItem, placed map[*evGroup]bool) (now, past []*evGroup) {
	for _, g := range ev.groups {
		if placed[g] || (g.latest.relevance == elsewhere && ev.target.Name != "" && len(citedGroup(items, g)) == 0) {
			continue
		}
		if g.past() {
			past = append(past, g)
		} else {
			now = append(now, g)
		}
	}
	slices.SortStableFunc(now, func(a, b *evGroup) int {
		return cmp.Or(
			cmp.Compare(roleRank(citedGroup(items, a)), roleRank(citedGroup(items, b))),
			cmp.Compare(a.latest.tier, b.latest.tier),
			cmp.Compare(adverseTone(a.latest), adverseTone(b.latest)),
			cmp.Compare(a.all[0].src.order, b.all[0].src.order),
		)
	})
	return now, past
}

// signal is something wrong Radar read, beside a verdict that says healthy.
type evSignal struct {
	group *evGroup
	// says is what the agent did with it: contradiction, explained, related or "".
	says string
}

func (ev *aiEvidence) signals(items []evItem) []evSignal {
	var out []evSignal
	for _, g := range ev.groups {
		o := g.latest
		if o.past || o.relevance == elsewhere || o.tier > tierSupporting || !o.adverse() {
			continue
		}
		s := evSignal{group: g}
		for _, it := range citedGroup(items, g) {
			switch it.Role {
			case "cause", "symptom":
				s.says = "contradiction"
			case "benign":
				s.says = cond(s.says == "", "explained", s.says)
			case "demoted":
				s.says = cond(s.says == "", "related", s.says)
			}
		}
		out = append(out, s)
	}
	return out
}

// limitLines folds the gaps per source: open ones are reads Radar could not
// complete, routine ones are caps that hold on most runs.
func (ev *aiEvidence) limitLines() (open, routine []string) {
	type group struct {
		texts          []string
		failed, capped bool
		routine        bool
	}
	by := map[string]*group{}
	var order []string
	for _, l := range ev.limits {
		g := by[l.source]
		if g == nil {
			g = &group{routine: true}
			by[l.source] = g
			order = append(order, l.source)
		}
		if l.kind == "error" && !g.failed {
			g.failed, g.texts = true, nil
		}
		if !g.failed || l.kind == "error" {
			g.texts = append(g.texts, l.text)
		}
		g.capped = g.capped || l.kind == "truncated"
		g.routine = g.routine && (l.kind == "truncated" || l.kind == "history")
	}
	for _, name := range order {
		g := by[name]
		text := strings.Join(uniqueStrings(g.texts), " · ")
		if g.routine {
			switch name {
			case "Recent changes":
				text = "Some changes may be missing; change history is incomplete."
			case "Container logs":
				text = "Only part of the logs was checked."
			}
			routine = append(routine, name+": "+text)
		} else {
			open = append(open, name+": "+text)
		}
	}
	return open, routine
}

// focus are the resources a question came to rest on, causes first.
func (ev *aiEvidence) focus(items []evItem) []aiPin {
	var out []aiPin
	for _, role := range []string{"cause", "symptom"} {
		for _, it := range items {
			if it.Role != role || it.obs == nil {
				continue
			}
			s := it.obs.subject
			if it.Subject != nil && it.Subject.Name != nil && s.name != *it.Subject.Name {
				if i := slices.IndexFunc(it.obs.also, func(x evSubject) bool { return x.name == *it.Subject.Name }); i >= 0 {
					s = it.obs.also[i]
				}
			}
			if s.kind == "" || s.name == "" {
				continue
			}
			pin := aiPin{s.kind, s.group, s.ns, s.name}
			same := func(p aiPin) bool {
				return sameKind(p.Kind, pin.Kind) && p.Namespace == pin.Namespace && p.Name == pin.Name
			}
			if i := slices.IndexFunc(out, same); i >= 0 {
				out[i].Group = orDefault(out[i].Group, pin.Group)
			} else if len(out) < 3 {
				out = append(out, pin)
			}
		}
	}
	return out
}

// into reads part of a payload as T; a part of another shape is no T.
func into[T any](v any) (out T, ok bool) {
	b, err := json.Marshal(v)
	if v == nil || err != nil {
		return out, false
	}
	return out, json.Unmarshal(b, &out) == nil
}
