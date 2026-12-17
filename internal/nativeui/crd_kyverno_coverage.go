package nativeui

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/pkg/policyreports"
)

type policyCounts struct {
	Pass  int `json:"pass"`
	Fail  int `json:"fail"`
	Warn  int `json:"warn"`
	Error int `json:"error"`
	Skip  int `json:"skip"`
}

func (n policyCounts) notable() int { return n.Fail + n.Warn + n.Error + n.Skip }

type policySubject struct {
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Result    string `json:"result"`
	Message   string `json:"message"`
	Autogen   bool   `json:"autogen"`
}

type policyRuleCoverage struct {
	Rule           string          `json:"rule"`
	Counts         policyCounts    `json:"counts"`
	Subjects       []policySubject `json:"subjects"`
	HiddenByFilter int             `json:"hiddenByFilter"`
	HiddenNotable  int             `json:"hiddenNotable"`
}

// policyVerdicts is GET /api/policy/policies/{policy}: what a policy decided
// about the cluster, as far as the caller may read it.
type policyVerdicts struct {
	Evaluated             bool                 `json:"evaluated"`
	Status                string               `json:"status"`
	ReasonCode            string               `json:"reasonCode"`
	DeniedGroups          []string             `json:"deniedGroups"`
	LiveUpdates           bool                 `json:"liveUpdates"`
	Counts                policyCounts         `json:"counts"`
	ScopeNamespaces       int                  `json:"scopeNamespaces"`
	WithheldNamespaces    int                  `json:"withheldNamespaces"`
	ClusterScoped         bool                 `json:"clusterScoped"`
	WithheldClusterScoped bool                 `json:"withheldClusterScoped"`
	UnreadableFamilies    []string             `json:"unreadableFamilies"`
	Examined              int                  `json:"examined"`
	WithheldByFamily      int                  `json:"withheldByFamily"`
	Engines               []string             `json:"engines"`
	Subjects              *int                 `json:"subjects"`
	SubjectsFailing       *int                 `json:"subjectsFailing"`
	Rules                 []policyRuleCoverage `json:"rules"`
}

// withheld is whether results did not reach the caller, so that none here is
// not none at all.
func (v policyVerdicts) withheld() bool {
	return v.WithheldByFamily > 0 || v.WithheldNamespaces > 0 || v.WithheldClusterScoped || len(v.DeniedGroups) > 0
}

// policyQueued is GET /api/policy/policies/{policy}/queued.
type policyQueued struct {
	Requests      int            `json:"requests"`
	ByState       map[string]int `json:"byState"`
	OldestPending string         `json:"oldestPending"`
	Messages      []string       `json:"messages"`
}

const policyMaxSubjects = 5000

type kyvernoLive struct {
	gen      int
	scope    string
	all      bool // every subject was asked for, not the first of them
	coverage loaded[policyVerdicts]
	queued   loaded[policyQueued]
}

// kyvernoLiveOf reads what the policy decided, again whenever the object is.
func (a *App) kyvernoLiveOf(d *detailState, queues bool) *kyvernoLive {
	v, ok := d.live.(*kyvernoLive)
	if !ok {
		v = &kyvernoLive{gen: -1}
		d.live = v
	}
	// A policy of a namespace is its own filter.
	scope := ""
	if d.namespace == "" {
		scope = strings.Join(a.ns.picks, ",")
	}
	if v.gen == d.gen && v.scope == scope {
		return v
	}
	v.gen, v.scope = d.gen, scope
	a.loadPolicyCoverage(d, v)
	if queues {
		q := url.Values{}
		if d.namespace != "" {
			q.Set("namespace", d.namespace)
		}
		path := objectPath("/policy/policies", d.name) + "/queued"
		load(a, &v.queued, func(ctx context.Context) (policyQueued, error) {
			var out policyQueued
			err := a.client.do(ctx, http.MethodGet, path, q, &out)
			return out, err
		})
	}
	return v
}

func (a *App) loadPolicyCoverage(d *detailState, v *kyvernoLive) {
	q := url.Values{}
	if d.namespace != "" {
		q.Set("namespace", d.namespace)
	}
	if v.scope != "" {
		q.Set("namespaces", v.scope)
	}
	if v.all {
		q.Set("limit", strconv.Itoa(policyMaxSubjects))
	}
	path := objectPath("/policy/policies", d.name)
	load(a, &v.coverage, func(ctx context.Context) (policyVerdicts, error) {
		var out policyVerdicts
		err := a.client.do(ctx, http.MethodGet, path, q, &out)
		return out, err
	})
}

func (a *App) kyvernoPolicyLive(c *ui.Context, p *palette, d *detailState) {
	v := a.kyvernoLiveOf(d, true)
	a.policyCoverageView(c.Key("coverage"), p, d, v)
	for i, s := range policyQueueSections(d.read.Resource, &v.queued, time.Now()) {
		a.overviewSection(c.Key(fmt.Sprint("queued", i)), d, s)
	}
}

func (a *App) kyvernoCoverageLive(c *ui.Context, p *palette, d *detailState) {
	a.policyCoverageView(c.Key("coverage"), p, d, a.kyvernoLiveOf(d, false))
}

// policyLookupFailed says what could not be read: a denial calmly, a fault with its
// message.
func policyLookupFailed(err error, what string) string {
	if statusCode(err) == http.StatusForbidden {
		return "You don’t have permission to check " + what + "."
	}
	return "Could not check " + what + ": " + err.Error()
}

// --- The words ---

// policyWords are what the results of a policy mean. Kyverno writes "fail" for
// every family, and the subject of a generating rule is what triggered it.
type policyWords struct{ bad, good, badBadge, goodBadge string }

func policyWordsOf(f kyvernoFamily) policyWords {
	switch f {
	case kyvernoMutating:
		return policyWords{"not mutated", "mutated", "Not mutated", "Mutated"}
	case kyvernoGenerating:
		return policyWords{"failed to generate", "triggered generation", "Generate failed", "Triggered"}
	}
	return policyWords{"failing", "passing", "Fail", "Pass"}
}

func (w policyWords) badge(result string) (string, Tone) {
	switch strings.ToLower(result) {
	case "fail":
		return w.badBadge, ToneUnhealthy
	case "pass":
		return w.goodBadge, ToneHealthy
	case "warn":
		return "Warn", ToneDegraded
	case "error":
		return "Error", ToneDegraded
	case "skip":
		return "Skipped", ToneNeutral
	}
	return result, ToneNeutral
}

func isLegacyKyverno(obj map[string]any) bool {
	return strings.HasPrefix(str(obj, "apiVersion"), kyvernoGroup+"/")
}

func kyvernoRuleFamily(rule map[string]any) kyvernoFamily {
	switch {
	case rule["generate"] != nil:
		return kyvernoGenerating
	case rule["mutate"] != nil:
		return kyvernoMutating
	case rule["verifyImages"] != nil:
		return kyvernoImages
	case rule["validate"] != nil:
		return kyvernoValidating
	}
	return kyvernoNoFamily
}

// kyvernoFamilyOf is the family of a policy, or of one of its rules. A legacy
// policy can mix them, and then has none of its own.
func kyvernoFamilyOf(obj map[string]any, ruleName string) kyvernoFamily {
	if !isLegacyKyverno(obj) {
		switch strings.TrimPrefix(str(obj, "kind"), "Namespaced") {
		case "ValidatingPolicy":
			return kyvernoValidating
		case "ImageValidatingPolicy":
			return kyvernoImages
		case "MutatingPolicy":
			return kyvernoMutating
		case "GeneratingPolicy":
			return kyvernoGenerating
		case "DeletingPolicy":
			return kyvernoDeleting
		}
		return kyvernoNoFamily
	}
	rules := list(obj, "spec", "rules")
	if ruleName != "" {
		base, _ := policyreports.BaseRule(ruleName)
		for _, want := range []string{ruleName, base} {
			for _, r := range rules {
				if str(r, "name") == want {
					return kyvernoRuleFamily(r)
				}
			}
		}
	}
	family := kyvernoNoFamily
	for i, r := range rules {
		f := kyvernoRuleFamily(r)
		if i > 0 && f != family {
			return kyvernoNoFamily
		}
		family = f
	}
	return family
}

// kyvernoUpdates is, rule by rule, whether a legacy policy looks at updates. A
// policy that only looks at creation leaves what exists alone.
func kyvernoUpdates(obj map[string]any) []bool {
	rules := list(obj, "spec", "rules")
	if len(rules) == 0 {
		return []bool{true}
	}
	var out []bool
	for _, rule := range rules {
		blocks := append(list(rule, "match", "any"), list(rule, "match", "all")...)
		if m, ok := rule["match"].(map[string]any); ok && m["resources"] != nil {
			blocks = append(blocks, m)
		}
		out = append(out, len(blocks) == 0 || slices.ContainsFunc(blocks, func(b map[string]any) bool {
			ops := texts(b, "resources", "operations")
			return len(ops) == 0 || slices.Contains(ops, "UPDATE")
		}))
	}
	return out
}

func kyvernoMatchesUpdates(obj map[string]any) bool {
	if isLegacyKyverno(obj) {
		return slices.Contains(kyvernoUpdates(obj), true)
	}
	rules := list(obj, "spec", "matchConstraints", "resourceRules")
	return len(rules) == 0 || slices.ContainsFunc(rules, func(r map[string]any) bool {
		ops := texts(r, "operations")
		return len(ops) == 0 || slices.Contains(ops, "UPDATE")
	})
}

func policyAllSame(xs []bool) bool {
	return !slices.ContainsFunc(xs, func(x bool) bool { return x != xs[0] })
}

// kyvernoConsequenceKnown is whether "what enforcing it does" has one answer
// for all that fails the policy.
func kyvernoConsequenceKnown(obj map[string]any, f kyvernoFamily) bool {
	if !isLegacyKyverno(obj) {
		return str(obj, "spec", "evaluation", "mode") != "JSON" && (f.validates() || f == kyvernoNoFamily)
	}
	rules := list(obj, "spec", "rules")
	if len(rules) == 0 {
		return false
	}
	var enforces []bool
	for _, r := range rules {
		if r["validate"] == nil {
			return false
		}
		one := map[string]any{"spec": map[string]any{"validationFailureAction": dig(obj, "spec", "validationFailureAction"), "rules": []any{r}}}
		enforces = append(enforces, kyvernoAction(one) == "Enforce")
	}
	return policyAllSame(enforces) && policyAllSame(kyvernoUpdates(obj))
}

func kyvernoBlocks(obj map[string]any, f kyvernoFamily) (blocks, admissionOff bool) {
	if isLegacyKyverno(obj) {
		e := kyvernoEnforcementOf(obj)
		return e.blocks, e.discrepancy
	}
	return kyvernoPostureOf(obj, f).blocks, f.validates() && slices.Contains(kyvernoActions(obj), "Deny") && !kyvernoAdmits(obj)
}

// kyvernoConsequence is what enforcing a policy does to what already fails it.
// Admission acts on requests: what exists stays until it is changed, and only
// when the policy looks at updates.
func kyvernoConsequence(failing int, blocks, updates, admissionOff bool) string {
	one := failing == 1
	exists := cond(one, "1 resource already exists", fmt.Sprintf("%d resources already exist", failing))
	itIs := cond(one, "it is", "they are")
	if blocks {
		if updates {
			return fmt.Sprintf("%s, so this policy does not affect %s today. The next update to %s will be rejected.", exists, cond(one, "it", "them"), cond(one, "it", "any of them"))
		}
		return fmt.Sprintf("%s and %s as %s — this policy only checks creation, so %s rejected only if recreated.", exists, cond(one, "stays", "stay"), itIs, itIs)
	}
	head := cond(admissionOff, "Nothing is rejected today because admission is disabled for this policy. Enabling admission would ",
		"Nothing is rejected today. Switching this policy to block would ")
	if updates {
		return head + "reject the next update to " + cond(one, "this resource", fmt.Sprintf("any of these %d", failing)) + "."
	}
	return head + "leave " + cond(one, "this resource as it is", fmt.Sprintf("these %d as they are", failing)) + " — only newly created resources would be rejected."
}

// kyvernoFailsClosed is whether an engine error rejects the request, which is
// the default; the legacy kinds keep it in a second place.
func kyvernoFailsClosed(obj map[string]any) bool {
	return firstNonEmpty(str(obj, "spec", "failurePolicy"), str(obj, "spec", "webhookConfiguration", "failurePolicy"), "Fail") == "Fail"
}

func policyHeadline(v policyVerdicts, w policyWords) string {
	var parts []string
	for _, x := range []struct {
		n    int
		word string
	}{{v.Counts.Fail, w.bad}, {v.Counts.Warn, "warned"}, {v.Counts.Pass, w.good}, {v.Counts.Error, "could not be evaluated"}, {v.Counts.Skip, "skipped"}} {
		if x.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", x.n, x.word))
		}
	}
	scope := "Across the resources you can read"
	switch {
	case v.ScopeNamespaces > 0:
		scope = "Across " + plural(v.ScopeNamespaces, "namespace", "namespaces") + cond(v.ClusterScoped, " and cluster-scoped resources", "")
	case v.ClusterScoped:
		scope = "Across cluster-scoped resources"
	}
	subjects := v.Examined
	if v.Subjects != nil {
		subjects = *v.Subjects
	}
	// One resource two rules looked at is two checks.
	examined := plural(subjects, "resource", "resources") + " examined"
	if subjects != v.Examined {
		examined = plural(v.Examined, "check", "checks") + " on " + plural(subjects, "resource", "resources")
	}
	return fmt.Sprintf("%s, %s — %s.", scope, examined, strings.Join(parts, ", "))
}

// policyRemarks are the sentences under the headline.
func policyRemarks(obj map[string]any, v policyVerdicts) []string {
	var out []string
	engines := slices.DeleteFunc(slices.Clone(v.Engines), func(e string) bool { return e == "kyverno" || e == "unknown" })
	if len(engines) > 0 {
		out = append(out, "Some of these results were written by "+strings.Join(engines, ", ")+", not by Kyverno — the reports key them under the same name.")
	}
	family := kyvernoFamilyOf(obj, "")
	failing := v.Counts.Fail
	if v.SubjectsFailing != nil {
		failing = *v.SubjectsFailing
	}
	if failing > 0 && kyvernoConsequenceKnown(obj, family) {
		blocks, off := kyvernoBlocks(obj, family)
		out = append(out, kyvernoConsequence(failing, blocks, kyvernoMatchesUpdates(obj), !blocks && off))
	}
	if n := v.Counts.Error; n > 0 {
		out = append(out, cond(kyvernoFailsClosed(obj),
			fmt.Sprintf("%d could not be evaluated. This policy fails closed, so %s rejected for an engine error rather than a violation.", n, cond(n == 1, "that admission is", "those admissions are")),
			fmt.Sprintf("%d could not be evaluated and %s being allowed through unchecked.", n, cond(n == 1, "is", "are"))))
	}
	return out
}

// policyScopeNotes say what the answer leaves out.
func policyScopeNotes(v policyVerdicts) []string {
	var out []string
	if n := v.WithheldNamespaces; n > 0 {
		out = append(out, fmt.Sprintf("%d %s not shown because you can’t read policy results there.", n, cond(n == 1, "namespace is", "namespaces are")))
	}
	if v.WithheldClusterScoped {
		out = append(out, "Cluster-scoped results are not shown because you can’t read policy reports at cluster scope.")
	}
	if len(v.UnreadableFamilies) > 0 {
		out = append(out, fmt.Sprintf("You can’t read %s, so %s left out of this list.", strings.Join(v.UnreadableFamilies, ", "),
			cond(v.WithheldByFamily == 1, "1 result was", fmt.Sprintf("%d results were", v.WithheldByFamily))))
	}
	if len(v.DeniedGroups) > 0 {
		out = append(out, "Some policy results could not be read ("+strings.Join(v.DeniedGroups, ", ")+"), so this list may be incomplete.")
	}
	if !v.LiveUpdates {
		out = append(out, "These results are not updating live.")
	}
	return out
}

// policyRuleHeading is a rule's name when the policy declares it. Kyverno
// files engine errors under a name of its own.
func policyRuleHeading(obj map[string]any, r policyRuleCoverage) string {
	if r.Rule == "" || slices.ContainsFunc(list(obj, "spec", "rules"), func(x map[string]any) bool { return str(x, "name") == r.Rule }) {
		return r.Rule
	}
	if n := r.Counts; n.Error > 0 && n.Error == n.notable() && n.Pass == 0 {
		return "Engine errors"
	}
	return r.Rule
}

// --- The section ---

func (a *App) policyCoverageView(c *ui.Context, p *palette, d *detailState, v *kyvernoLive) {
	l := &v.coverage
	obj := d.read.Resource
	note := func(text string) { a.overviewSection(c, d, Section{Title: "Resources", Note: text}) }
	switch {
	case !l.ok && l.err != nil:
		note(policyLookupFailed(l.err, "policy results"))
		return
	case !l.ok:
		note("Loading policy results…")
		return
	case l.data.Status == "not_installed":
		return
	case !l.data.Evaluated:
		note(cond(l.data.Status == "warmup", "Policy results are still loading from the cluster.",
			"Policy results are unavailable, so nothing has been checked against this policy.") +
			cond(l.data.ReasonCode != "", " ("+l.data.ReasonCode+")", ""))
		return
	}
	data := l.data
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Text(c, "Resources").Bold().TextColor(p.Text2).FontSize(13)
		if data.Counts.Pass+data.Counts.notable() == 0 {
			setSmall(c, p, cond(data.withheld(), "No results to show here.", "Nothing has been checked against this policy yet."))
		} else {
			setSmall(c, p, policyHeadline(data, policyWordsOf(kyvernoFamilyOf(obj, ""))))
			for _, s := range policyRemarks(obj, data) {
				setSmall(c, p, s)
			}
			for i, r := range data.Rules {
				a.policyRuleView(c.Key(fmt.Sprint("rule", i)), p, d, v, r, fmt.Sprintf("policy/%d/", i))
			}
		}
		for _, s := range policyScopeNotes(data) {
			setHint(c, p, s)
		}
		if l.err != nil {
			setWarn(c, p, policyLookupFailed(l.err, "policy results"))
		}
	})
}

const policyFold = 10

func (a *App) policyRuleView(c *ui.Context, p *palette, d *detailState, v *kyvernoLive, r policyRuleCoverage, key string) {
	obj := d.read.Resource
	w := policyWordsOf(kyvernoFamilyOf(obj, r.Rule))
	var notable, passed []policySubject
	for _, s := range r.Subjects {
		if strings.EqualFold(s.Result, "pass") {
			passed = append(passed, s)
		} else {
			notable = append(notable, s)
		}
	}
	// The counts are of the cluster and the list is of the view: all the filter
	// hides beyond what was notable had passed.
	passing := max(0, r.Counts.Pass-max(0, r.HiddenByFilter-r.HiddenNotable))
	capped := len(notable)+r.HiddenNotable < r.Counts.notable()
	rest := func() {
		if !v.all {
			if inlineLink(c, p, cond(v.coverage.loading, "Loading…", "Load the rest")) && !v.coverage.loading {
				v.all = true
				a.loadPolicyCoverage(d, v)
			}
		}
	}
	subjects := func(key string, all []policySubject, total int) {
		shown := all
		if len(all) > policyFold && !d.open[key] {
			shown = all[:policyFold]
		}
		for i, s := range shown {
			a.policySubjectRow(c.Key(fmt.Sprint(key, i)), p, s, w)
		}
		if len(all) > policyFold {
			a.policyFoldLink(c, p, d, key, cond(len(all) < total, fmt.Sprintf("Show %d of %d", len(all), total), fmt.Sprintf("Show all %d", len(all))))
		}
	}
	ui.Column(c).Gap(6).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
		if h := policyRuleHeading(obj, r); h != "" {
			ui.Text(c, h).FontSize(13).FontWeight(500).TextColor(p.Text).Selectable()
		}
		subjects(key+"notable", notable, cond(capped, r.Counts.notable(), len(notable)))
		if passing > 0 {
			noun := cond(passing == 1, "resource", "resources")
			label := fmt.Sprintf("%d %s %s", passing, noun, w.good)
			switch {
			case len(notable) > 0:
				label = fmt.Sprintf("%d other %s %s", passing, noun, w.good)
			case r.HiddenByFilter > 0:
				label += " in view"
			case !v.coverage.data.withheld():
				label = "All " + label
			}
			if len(passed) == 0 {
				setHint(c, p, label)
			} else if a.policyDisclosure(c.Key("passing"), p, d, key+"passing", label) {
				subjects(key+"passed", passed, passing)
				if len(passed) < passing {
					ui.Row(c.Key("passed-rest")).Gap(8).Wrap().Children(func() {
						setHint(c, p, fmt.Sprintf("only the first %d are available here", len(passed)))
						rest()
					})
				}
			}
		}
		var parts []string
		if capped {
			parts = append(parts, fmt.Sprintf("only the first %d are available here", len(r.Subjects)))
		}
		if n := r.HiddenByFilter; n > 0 {
			s := fmt.Sprintf("%d hidden by your namespace filter", n)
			if r.HiddenNotable > 0 {
				all := r.Counts.notable()
				s += fmt.Sprintf(", %d of them %s", r.HiddenNotable, cond(all > 0 && r.Counts.Error == all, "could not be evaluated", w.bad))
			}
			parts = append(parts, s)
		}
		if len(parts) > 0 {
			ui.Row(c.Key("rest")).Gap(8).Wrap().Children(func() {
				setHint(c, p, strings.Join(parts, ", "))
				if capped {
					rest()
				}
			})
		}
	})
}

// policyDisclosure is a line that opens what is under it.
func (a *App) policyDisclosure(c *ui.Context, p *palette, d *detailState, key, label string) bool {
	open := d.open[key]
	b := ui.ButtonBase(c).Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
	b.Children(func() {
		ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
		ui.Text(c, label).FontSize(12).TextColor(p.Text2)
	})
	if b.Clicked() {
		if d.open == nil {
			d.open = map[string]bool{}
		}
		d.open[key] = !open
	}
	return open
}

func (a *App) policySubjectRow(c *ui.Context, p *palette, s policySubject, w policyWords) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		label, tone := w.badge(s.Result)
		webBadge(c, label, tone).Tooltip("Report result: " + s.Result)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			name := s.Kind + " " + cond(s.Namespace != "", s.Namespace+"/", "") + s.Name
			ui.Row(c).MinWidth(0).Children(func() {
				a.factLink(c, p, name+cond(s.Autogen, " · via controller", ""), Ref{Kind: s.Kind, Group: s.Group, Namespace: s.Namespace, Name: s.Name}, 12)
			})
			if s.Message != "" {
				setHint(c, p, s.Message)
			}
		})
	})
}

// --- Queued work ---

// kyvernoQueues is whether a policy can queue work at all. One that only
// validates never does, so a denied look at the queue says nothing there.
func kyvernoQueues(obj map[string]any) bool {
	return kyvernoMutatesExisting(obj) || slices.ContainsFunc(list(obj, "spec", "rules"), func(r map[string]any) bool {
		_, targets := dig(r, "mutate", "targets").([]any)
		return r["generate"] != nil || targets
	})
}

const (
	kyvernoStalled = 5 * time.Minute
	kyvernoBacklog = 25
)

func policyQueueSections(obj map[string]any, l *loaded[policyQueued], now time.Time) []Section {
	q := l.data
	if q.Requests == 0 {
		if l.err == nil || statusCode(l.err) == http.StatusForbidden && !kyvernoQueues(obj) {
			return nil
		}
		return []Section{{Title: "Queued Work", Note: policyLookupFailed(l.err, "what this policy has queued")}}
	}
	var out []Section
	oldest, _ := time.Parse(time.RFC3339, q.OldestPending)
	switch pending := q.ByState["Pending"]; {
	case !oldest.IsZero() && now.Sub(oldest) >= kyvernoStalled:
		out = append(out, alertSection(ToneDegraded, "Queued work has not moved for "+Age(oldest, now),
			"Requests build up when the background controller cannot keep up or cannot reach what it needs. They are retried on every reconcile, so a backlog grows rather than drains."))
	case pending >= kyvernoBacklog:
		out = append(out, alertSection(ToneDegraded, fmt.Sprintf("%d requests are queued", pending),
			"Nothing here has been waiting longer than 5 minutes, so this may be a burst still draining. Worth watching: if the count holds or the oldest keeps ageing, the controller is not keeping up."))
	}
	s := Section{Title: "Queued Work", Lines: q.Messages, Fields: []Field{kv("Requests", strconv.Itoa(q.Requests))},
		Note: "These are deleted seconds after they complete, so this counts what is in flight right now rather than everything this policy has ever done."}
	tones := map[string]Tone{"Failed": ToneUnhealthy, "Pending": ToneDegraded, "Completed": ToneHealthy}
	for _, state := range slices.Sorted(maps.Keys(q.ByState)) {
		s.Fields = append(s.Fields, toned(state, strconv.Itoa(q.ByState[state]), tones[state]))
	}
	if !oldest.IsZero() {
		s.Fields = append(s.Fields, kv("Oldest Pending", whenText(q.OldestPending, now)))
	}
	return append(out, s)
}
