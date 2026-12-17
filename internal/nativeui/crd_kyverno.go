package nativeui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	kyvernoGroup    = "kyverno.io"
	kyvernoCELGroup = "policies.kyverno.io"
)

var kyvernoKinds = map[string]kindView{
	"kyverno.io/policies":                  kyvernoPolicyView,
	"kyverno.io/clusterpolicies":           kyvernoPolicyView,
	"kyverno.io/policyexceptions":          kyvernoExceptionView(false),
	"policies.kyverno.io/policyexceptions": kyvernoExceptionView(true),
	"kyverno.io/cleanuppolicies":           kyvernoCleanupView,
	"kyverno.io/clustercleanuppolicies":    kyvernoCleanupView,
	"kyverno.io/globalcontextentries":      {status: kyvernoContextStatus, sections: kyvernoContextSections},
	"kyverno.io/updaterequests": {
		status: kyvernoRequestState, cells: kyvernoRequestCells, sections: kyvernoRequestSections,
		live: func(a *App, c *ui.Context, p *palette, d *detailState) {
			for i, s := range kyvernoRequestLists(d.read.Resource) {
				a.policyFolded(c.Key(i), p, d, s, 10, "")
			}
		},
	},
	"reports.kyverno.io/ephemeralreports":        kyvernoEphemeralView,
	"reports.kyverno.io/clusterephemeralreports": kyvernoEphemeralView,
}

// --- Policy and ClusterPolicy (kyverno.io) ---

func kyvernoPolicyStatus(obj map[string]any) (string, Tone) {
	switch condition(obj, "Ready") {
	case "True":
		return "Ready", ToneHealthy
	case "False":
		return firstNonEmpty(str(conditionOf(obj, "Ready"), "reason"), "Not Ready"), ToneUnhealthy
	}
	// Declaring rules is not the controller accepting them.
	return "Not assessed", ToneNeutral
}

var kyvernoPolicyView = kindView{
	status: kyvernoPolicyStatus,
	cells: func(obj map[string]any, r *Row, _ time.Time) {
		text, tone := kyvernoPolicyStatus(obj)
		r.cells[colStatus] = badgeCell(text, tone)
		e := kyvernoEnforcementOf(obj)
		switch {
		case e.blocks:
			r.cells["action"] = badgeCell(e.label, ToneUnhealthy)
		case e.discrepancy:
			r.cells["action"] = hueBadge(e.label, "orange")
		default:
			r.cells["action"] = badgeCell(e.label, ToneDegraded)
		}
		var types []string
		rules := list(obj, "spec", "rules")
		for _, rule := range rules {
			for _, t := range kyvernoRuleTypes {
				if rule[t] != nil && !slices.Contains(types, t) {
					types = append(types, t)
				}
			}
		}
		r.cells["ruleTypes"] = plainCell(strings.Join(types, ", "))
		r.cells["rules"] = numCell(int64(len(rules)))
	},
	sections:  kyvernoPolicySections,
	live:      (*App).kyvernoPolicyLive,
	liveFirst: true,
}

var kyvernoRuleTypes = []string{"validate", "mutate", "generate", "verifyImages"}

// kyvernoEnforces matches the deprecated lowercase spelling too, which the
// admission controller blocks on just the same.
func kyvernoEnforces(action string) bool { return strings.EqualFold(action, "enforce") }

// kyvernoAction is whether anything in a policy can reject. A rule's own
// failureAction overrides the policy's, and only validate and verifyImages
// rules reject at all.
func kyvernoAction(obj map[string]any) string {
	spec := str(obj, "spec", "validationFailureAction")
	rules := list(obj, "spec", "rules")
	if len(rules) == 0 {
		return cond(kyvernoEnforces(spec), "Enforce", "Audit")
	}
	for _, rule := range rules {
		if rule["validate"] == nil && rule["verifyImages"] == nil {
			continue
		}
		var own []string
		if s := str(rule, "validate", "failureAction"); s != "" {
			own = append(own, s)
		}
		for _, v := range list(rule, "verifyImages") {
			if s := str(v, "failureAction"); s != "" {
				own = append(own, s)
			}
		}
		if len(own) == 0 {
			own = []string{spec}
		}
		if slices.ContainsFunc(own, kyvernoEnforces) {
			return "Enforce"
		}
	}
	return "Audit"
}

func kyvernoOff(obj map[string]any, path ...string) bool {
	on, ok := dig(obj, path...).(bool)
	return ok && !on
}

func kyvernoOn(obj map[string]any, path ...string) bool {
	on, _ := dig(obj, path...).(bool)
	return on
}

type kyvernoEnforcement struct {
	label string
	// blocks: a violating request is rejected. discrepancy: the policy says it
	// rejects, but admission is off.
	blocks, discrepancy bool
}

func kyvernoEnforcementOf(obj map[string]any) kyvernoEnforcement {
	action := kyvernoAction(obj)
	if action != "Enforce" || !kyvernoOff(obj, "spec", "admission") {
		return kyvernoEnforcement{label: action, blocks: action == "Enforce"}
	}
	return kyvernoEnforcement{label: cond(kyvernoOff(obj, "spec", "background"), "Inactive", "Background only"), discrepancy: true}
}

func kyvernoVerifyCount(counts map[string]any) any {
	// Kyverno writes the key in lowercase.
	if v := counts["verifyImages"]; v != nil {
		return v
	}
	return counts["verifyimages"]
}

func kyvernoRuleCounts(obj map[string]any) map[string]int64 {
	out := map[string]int64{}
	if counts, ok := dig(obj, "status", "rulecount").(map[string]any); ok {
		for _, t := range kyvernoRuleTypes {
			out[t] = n64(counts, t)
		}
		out["verifyImages"] = n64(map[string]any{"n": kyvernoVerifyCount(counts)}, "n")
		return out
	}
	for _, rule := range list(obj, "spec", "rules") {
		for _, t := range kyvernoRuleTypes {
			if rule[t] != nil {
				out[t]++
			}
		}
	}
	return out
}

func policyEnabled(on bool) string { return cond(on, "Enabled", "Disabled") }

func kyvernoPolicySections(obj map[string]any, _ time.Time) []Section {
	counts := kyvernoRuleCounts(obj)
	conf := Section{Title: "Configuration"}
	// Audit and Enforce govern only the rules that can reject: on a policy that
	// only writes, they would read as "this one only reports".
	if counts["validate"] > 0 || counts["verifyImages"] > 0 {
		e := kyvernoEnforcementOf(obj)
		conf.Fields = append(conf.Fields, toned("Enforcement", e.label, cond(e.blocks, ToneUnhealthy, ToneDegraded)))
	}
	conf.Fields = append(conf.Fields,
		kv("Admission", policyEnabled(!kyvernoOff(obj, "spec", "admission"))),
		kv("Background", policyEnabled(!kyvernoOff(obj, "spec", "background"))))
	if n := n64(obj, "spec", "webhookTimeoutSeconds"); n != 0 {
		conf.Fields = append(conf.Fields, kv("Webhook Timeout", fmt.Sprintf("%ds", n)))
	}
	if fp := str(obj, "spec", "failurePolicy"); fp != "" {
		conf.Fields = append(conf.Fields, kv("Failure Policy", fp))
	}
	if dig(obj, "spec", "schemaValidation") != nil {
		conf.Fields = append(conf.Fields, kv("Schema Validation", policyEnabled(kyvernoOn(obj, "spec", "schemaValidation"))))
	}
	for _, t := range kyvernoRuleTypes {
		if counts[t] > 0 {
			conf.Tags = append(conf.Tags, fmt.Sprintf("%d %s", counts[t], t))
		}
	}
	out := []Section{conf}

	if rules := list(obj, "spec", "rules"); len(rules) > 0 {
		s := Section{Title: fmt.Sprintf("Rules (%d)", len(rules))}
		for _, rule := range rules {
			typ := "unknown"
			for _, t := range kyvernoRuleTypes {
				if rule[t] != nil {
					typ = t
					break
				}
			}
			s.Cards = append(s.Cards, Card{Title: firstNonEmpty(str(rule, "name"), "-"), Badge: typ,
				Sub: strings.Join(slices.DeleteFunc([]string{cond(rule["match"] != nil, "match", ""), cond(rule["exclude"] != nil, "exclude", "")},
					func(s string) bool { return s == "" }), "  ")})
		}
		out = append(out, s)
	}
	var auto []string
	for _, rule := range list(obj, "status", "autogen", "rules") {
		if n := str(rule, "name"); n != "" {
			auto = append(auto, n)
		}
	}
	if len(auto) > 0 {
		out = append(out, Section{Title: fmt.Sprintf("Autogenerated Rules (%d)", len(auto)), Tags: auto})
	}
	if rc, ok := dig(obj, "status", "rulecount").(map[string]any); ok {
		out = append(out, factSection("Status Rule Count",
			kv("Validate", val(rc, "validate")), kv("Mutate", val(rc, "mutate")), kv("Generate", val(rc, "generate")),
			kv("Verify Images", jsonText(kyvernoVerifyCount(rc)))))
	}
	return out
}

// --- PolicyException, in both groups with two shapes of spec ---

type kyvernoExcepted struct {
	name, kind string
	rules      []string
}

func kyvernoExceptedPolicies(obj map[string]any, modern bool) []kyvernoExcepted {
	var out []kyvernoExcepted
	if modern {
		for _, r := range list(obj, "spec", "policyRefs") {
			out = append(out, kyvernoExcepted{name: str(r, "name"), kind: str(r, "kind")})
		}
		return out
	}
	for _, e := range list(obj, "spec", "exceptions") {
		out = append(out, kyvernoExcepted{name: str(e, "policyName"), rules: texts(e, "ruleNames")})
	}
	return out
}

func policyFirstFew(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(items[:n], ", "), len(items)-n)
}

func kyvernoExceptionView(modern bool) kindView {
	status := func(obj map[string]any) (string, Tone) {
		n := len(kyvernoExceptedPolicies(obj, modern))
		if n == 0 {
			return "All policies", ToneDegraded
		}
		return plural(n, "policy", "policies"), ToneNeutral
	}
	return kindView{
		status: status,
		cells: func(obj map[string]any, r *Row, _ time.Time) {
			text, tone := status(obj)
			excepted := kyvernoExceptedPolicies(obj, modern)
			if len(excepted) == 0 {
				r.cells[colStatus], r.cells["policies"] = hueBadge(text, "orange"), plainCell("Every matching policy")
				return
			}
			var names []string
			for _, e := range excepted {
				names = append(names, e.name)
			}
			r.cells[colStatus] = badgeCell(text, tone)
			r.cells["policies"] = plainCell(policyFirstFew(names, 2)).tipped(strings.Join(names, ", "))
		},
		sections: func(obj map[string]any, _ time.Time) []Section { return kyvernoExceptionSections(obj, modern) },
	}
}

func kyvernoExceptionSections(obj map[string]any, modern bool) []Section {
	var out []Section
	excepted := kyvernoExceptedPolicies(obj, modern)
	blanket := len(excepted) == 0
	if blanket {
		out = append(out, alertSection(ToneDegraded, "Blanket exception",
			"This exception names no specific policy, so every policy matching its scope is bypassed."))
	}
	out = append(out, Section{Title: "Exception", Note: "Exceptions do not expire; this one applies until it is deleted.", Fields: []Field{
		toned("Exempts", cond(blanket, "All matching policies", plural(len(excepted), "policy", "policies")), cond(blanket, ToneDegraded, ToneNeutral)),
		kv("API group", cond(modern, kyvernoCELGroup, kyvernoGroup)),
	}})
	if !blanket {
		s := Section{Title: fmt.Sprintf("Excepted Policies (%d)", len(excepted))}
		for _, e := range excepted {
			card := Card{Title: e.name, Sub: e.kind}
			switch {
			case len(e.rules) > 0:
				card.Lines, card.Tags = []string{"Rules:"}, e.rules
			case !modern:
				card.Lines = []string{"All rules in this policy"}
			}
			s.Cards = append(s.Cards, card)
		}
		out = append(out, s)
	}
	if modern {
		if rr := str(obj, "spec", "reportResult"); rr != "" {
			out = append(out, Section{Title: "Reporting", Fields: []Field{toned("Report Result", rr, ToneNeutral)}, Note: "how excepted resources appear in reports"})
		}
		return append(out, kyvernoExpressions("Match Conditions", list(obj, "spec", "matchConditions")))
	}
	return append(out, kyvernoMatch("Match Scope", dig(obj, "spec", "match")), kyvernoJSON("Conditions", dig(obj, "spec", "conditions")))
}

// kyvernoExpressions lists named CEL expressions.
func kyvernoExpressions(title string, items []map[string]any) Section {
	s := Section{}
	for _, x := range items {
		s.Cards = append(s.Cards, Card{Title: str(x, "name"), Code: str(x, "expression")})
	}
	if len(s.Cards) > 0 {
		s.Title = fmt.Sprintf("%s (%d)", title, len(s.Cards))
	}
	return s
}

func kyvernoJSON(title string, v any) Section {
	if v == nil {
		return Section{}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return Section{}
	}
	return Section{Title: title, Code: string(b)}
}

// kyvernoMatch is the any/all block of the kyverno.io kinds.
func kyvernoMatch(title string, match any) Section {
	m, _ := match.(map[string]any)
	s := Section{Title: title}
	for _, op := range []string{"any", "all"} {
		for _, e := range list(m, op) {
			res, _ := e["resources"].(map[string]any)
			sel, _ := res["selector"].(map[string]any)
			nsSel, _ := res["namespaceSelector"].(map[string]any)
			s.Cards = append(s.Cards, Card{Title: "Match " + op, Fields: nonEmpty(
				kv("Kinds", strings.Join(texts(res, "kinds"), ", ")),
				kv("Names", strings.Join(texts(res, "names"), ", ")),
				kv("Namespaces", strings.Join(texts(res, "namespaces"), ", ")),
				kv("Selector", selectorText(sel)),
				kv("Namespace Selector", selectorText(nsSel)))})
		}
	}
	return s
}

// --- CleanupPolicy ---

var kyvernoCleanupView = kindView{
	status: func(obj map[string]any) (string, Tone) {
		if str(obj, "spec", "schedule") == "" {
			return "No schedule", ToneNeutral
		}
		return "Scheduled", ToneDegraded
	},
	cells: func(obj map[string]any, r *Row, now time.Time) {
		r.cells["schedule"] = kyvernoScheduleCell(obj)
		r.cells["lastRun"] = plainCell("")
		if last := stamp(obj, "status", "lastExecutionTime"); !last.IsZero() {
			r.cells["lastRun"] = plainCell(Age(last, now)).sortNum(float64(last.Unix()))
		}
		kinds := kyvernoCleanupKinds(obj)
		r.cells["appliesTo"] = plainCell(policyFirstFew(kinds, 3)).tipped(strings.Join(kinds, ", "))
	},
	sections: func(obj map[string]any, now time.Time) []Section {
		schedule := str(obj, "spec", "schedule")
		head := Section{Title: "Cleanup", Note: "Deprecated in Kyverno 1.18; DeletingPolicy (policies.kyverno.io) is its replacement.", Fields: []Field{
			kv("Deletes", firstNonEmpty(strings.Join(kyvernoCleanupKinds(obj), ", "), "matched resources")),
			inkFact("When", cond(schedule != "", "on schedule "+schedule, "no schedule set — this policy will not run"), cond(schedule != "", ToneNeutral, ToneDegraded)),
		}}
		when := factSection("Schedule", kv("Cron", kyvernoCron(schedule, "Not set")),
			kv("Deletion Propagation", str(obj, "spec", "deletionPropagationPolicy")))
		if last := str(obj, "status", "lastExecutionTime"); last != "" {
			when.Fields = append(when.Fields, kv("Last Execution", whenText(last, now)))
		}
		out := []Section{head, when}
		if m := dig(obj, "spec", "match"); m != nil {
			out = append(out, kyvernoMatch("Match Scope", m))
		}
		if m := dig(obj, "spec", "exclude"); m != nil {
			out = append(out, kyvernoMatch("Excluded", m))
		}
		if conds := dig(obj, "spec", "conditions"); conds != nil {
			return append(out, kyvernoJSON("Deletion Conditions", conds))
		}
		return append(out, kyvernoDeletesAll())
	},
}

func kyvernoDeletesAll() Section {
	return alertSection(ToneDegraded, "No deletion conditions", "Every resource matched by this policy is deleted when the schedule fires.")
}

func kyvernoCron(cron, none string) string {
	if cron == "" {
		return none
	}
	if words := cronWords(cron); words != cron {
		return fmt.Sprintf("%s (%s)", cron, words)
	}
	return cron
}

func kyvernoScheduleCell(obj map[string]any) listCell {
	s := str(obj, "spec", "schedule")
	if s == "" {
		return inked("Not set", inkDim)
	}
	return plainCell(s).inMono()
}

func kyvernoCleanupKinds(obj map[string]any) []string {
	var out []string
	for _, op := range []string{"any", "all"} {
		for _, e := range list(obj, "spec", "match", op) {
			for _, k := range texts(e, "resources", "kinds") {
				if !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		}
	}
	return out
}

// --- GlobalContextEntry ---

// kyvernoContextStatus: Kyverno records a refresh that worked and nothing about
// one that failed, so only the entry's age tells silence from too early.
func kyvernoContextStatus(obj map[string]any) (string, Tone) {
	switch created := stamp(obj, "metadata", "creationTimestamp"); {
	case str(obj, "status", "lastRefreshTime") != "":
		return "Refreshed", ToneHealthy
	case !created.IsZero() && time.Since(created) > 2*time.Minute:
		return "Never Refreshed", ToneUnhealthy
	}
	return "Pending", ToneNeutral
}

func kyvernoContextSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	_, tone := kyvernoContextStatus(obj)
	if tone == ToneUnhealthy {
		out = append(out, alertSection(ToneUnhealthy, "This entry has never refreshed",
			"Kyverno records no reason when a refresh fails. Any policy referencing this entry will error while it evaluates. Check the source below is reachable and that Kyverno may read it."))
	}
	state := map[Tone]string{ToneHealthy: "Refreshed", ToneUnhealthy: "Never refreshed", ToneNeutral: "Not refreshed yet"}[tone]
	refresh := Section{Title: "Refresh", Fields: append([]Field{toned("State", state, tone)}, nonEmpty(
		kv("Last Refreshed", whenText(str(obj, "status", "lastRefreshTime"), now)),
		kv("Interval", str(obj, "spec", "apiCall", "refreshInterval")),
		kv("Retry Limit", val(obj, "spec", "apiCall", "retryLimit")))...)}
	if tone == ToneNeutral {
		refresh.Note = "Created moments ago — the first refresh may not have run yet."
	}
	out = append(out, refresh)
	if api, ok := dig(obj, "spec", "apiCall").(map[string]any); ok {
		return append(out, factSection("Source", kv("Kind", "Kubernetes API call"), kv("Method", firstNonEmpty(str(api, "method"), "GET")),
			Field{Label: "Path", Value: firstNonEmpty(str(api, "urlPath"), "-"), Mono: true}, Field{Label: "Filter", Value: str(api, "jmesPath"), Mono: true}))
	}
	if cm, ok := dig(obj, "spec", "configMap").(map[string]any); ok {
		return append(out, factSection("Source", kv("Kind", "ConfigMap"),
			refFact("ConfigMap", "ConfigMap", "", str(cm, "namespace"), str(cm, "name")), kv("Namespace", str(cm, "namespace"))))
	}
	return append(out, Section{Title: "Source", Note: "No API call or ConfigMap source is declared, so this entry can never produce data."})
}

// --- UpdateRequest ---

func kyvernoRequestState(obj map[string]any) (string, Tone) {
	switch s := str(obj, "status", "state"); s {
	case "Completed":
		return s, ToneHealthy
	case "Failed":
		return s, ToneUnhealthy
	case "Pending":
		return s, ToneDegraded
	case "Skip":
		return "Skipped", ToneNeutral
	default:
		return firstNonEmpty(s, "Unknown"), ToneNeutral
	}
}

type kyvernoTrigger struct {
	ref     Ref
	rule    string
	deletes bool
}

func policyAPIGroup(apiVersion string) string {
	if g, _, ok := strings.Cut(apiVersion, "/"); ok {
		return g
	}
	return ""
}

func kyvernoRef(m map[string]any) Ref {
	return Ref{Kind: str(m, "kind"), Group: policyAPIGroup(str(m, "apiVersion")), Namespace: str(m, "namespace"), Name: str(m, "name")}
}

// kyvernoTriggers are the objects a request is about. A generate request
// leaves spec.resource empty and lists them per rule.
func kyvernoTriggers(obj map[string]any) []kyvernoTrigger {
	var out []kyvernoTrigger
	if ctx := list(obj, "spec", "ruleContext"); len(ctx) > 0 {
		for _, x := range ctx {
			tr, _ := x["trigger"].(map[string]any)
			if str(tr, "name") != "" {
				out = append(out, kyvernoTrigger{ref: kyvernoRef(tr), rule: str(x, "rule"), deletes: kyvernoOn(x, "deleteDownstream")})
			}
		}
		return out
	}
	if res, ok := dig(obj, "spec", "resource").(map[string]any); ok && str(res, "name") != "" {
		out = append(out, kyvernoTrigger{ref: kyvernoRef(res), rule: str(obj, "spec", "rule"), deletes: kyvernoOn(obj, "spec", "deleteDownstream")})
	}
	return out
}

func kyvernoRequestType(obj map[string]any) string {
	if t := str(obj, "spec", "requestType"); t == "generate" || t == "mutate" {
		return t
	}
	return ""
}

func kyvernoRequestCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := kyvernoRequestState(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	r.cells["type"] = plainCell(kyvernoRequestType(obj))
	r.cells["policy"] = plainCell(str(obj, "spec", "policy"))
	r.cells["triggers"] = plainCell("")
	if t := kyvernoTriggers(obj); len(t) > 0 {
		label := t[0].ref.Kind + "/" + t[0].ref.Name
		r.cells["triggers"] = plainCell(label + cond(len(t) > 1, fmt.Sprintf(" +%d", len(t)-1), "")).tipped(label)
	}
}

func kyvernoRequestSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	state, tone := kyvernoRequestState(obj)
	message := str(obj, "status", "message")
	switch tone {
	case ToneUnhealthy:
		out = append(out, alertSection(tone, "This request failed",
			firstNonEmpty(message, "Kyverno could not complete this request. The resources below were not updated.")))
	case ToneDegraded:
		out = append(out, alertSection(tone, "Still queued",
			"Kyverno has not processed this request yet. If it stays here, the background controller is not running or cannot reach what it needs."))
	}
	rule, deletes := str(obj, "spec", "rule"), kyvernoOn(obj, "spec", "deleteDownstream")
	for _, t := range kyvernoTriggers(obj) {
		rule, deletes = firstNonEmpty(rule, t.rule), deletes || t.deletes
	}
	s := Section{Title: "Request", Fields: []Field{toned("State", state, tone), kv("Type", firstNonEmpty(kyvernoRequestType(obj), "-"))}}
	if policy := str(obj, "spec", "policy"); policy != "" {
		f := kv("Policy", policy)
		// A bare name may be a Policy or a ClusterPolicy; only "namespace/name"
		// says which.
		if ns, name, ok := strings.Cut(policy, "/"); ok {
			f.Ref = &Ref{Kind: "Policy", Group: kyvernoGroup, Namespace: ns, Name: name}
		}
		s.Fields = append(s.Fields, f)
	}
	if rule != "" {
		s.Fields = append(s.Fields, kv("Rule", rule))
	}
	s.Fields = append(s.Fields, inkFact("On trigger delete",
		cond(deletes, "Removes what this rule created for it", "Leaves what this rule created in place"), cond(deletes, ToneDegraded, ToneNeutral)))
	if at := str(obj, "metadata", "creationTimestamp"); at != "" {
		s.Fields = append(s.Fields, kv("Queued", whenText(at, now)))
	}
	if tone != ToneUnhealthy {
		s.Note = message
	}
	return append(out, s)
}

func kyvernoRefGrid(refs []Ref) *Grid {
	g := &Grid{Columns: []string{"Name", "Kind", "Namespace"}, Links: map[[2]int]Ref{}}
	for i, r := range refs {
		g.Rows = append(g.Rows, []string{r.Name, r.Kind, firstNonEmpty(r.Namespace, "-")})
		if r.Kind != "" {
			g.Links[[2]int{i, 0}] = r
		}
	}
	return g
}

// kyvernoRequestLists are what a request is for and what it made, which can be
// hundreds of objects.
func kyvernoRequestLists(obj map[string]any) []Section {
	_, tone := kyvernoRequestState(obj)
	var refs []Ref
	for _, t := range kyvernoTriggers(obj) {
		refs = append(refs, t.ref)
	}
	by := Section{Title: fmt.Sprintf("Triggered By (%d)", len(refs)), Grid: kyvernoRefGrid(refs)}
	if len(refs) == 0 {
		// The triggers of a queued request are not written down yet.
		by.Note = cond(tone == ToneDegraded, "Kyverno has not recorded what this request is for yet.",
			"This request names no trigger, so there is nothing for it to act on.")
	}
	out := []Section{by}
	if kyvernoRequestType(obj) == "generate" {
		var made []Ref
		for _, g := range list(obj, "status", "generatedResources") {
			if str(g, "name") != "" {
				made = append(made, kyvernoRef(g))
			}
		}
		s := Section{Title: fmt.Sprintf("Created (%d)", len(made)), Grid: kyvernoRefGrid(made)}
		if len(made) == 0 {
			s.Note = cond(tone == ToneHealthy, "Kyverno records nothing created for this request.", "Nothing has been created yet.")
		}
		out = append(out, s)
	}
	return out
}

// --- EphemeralReport ---

var kyvernoEphemeralView = kindView{
	status: kyvernoReportStatus,
	cells: func(obj map[string]any, r *Row, _ time.Time) {
		text, tone := kyvernoReportStatus(obj)
		r.cells[colStatus] = cond(policyReportCount(obj, "error", "spec") > 0, hueBadge(text, "orange"), badgeCell(text, tone))
		ref := kyvernoReportSubject(obj)
		subject := ""
		if ref.Kind != "" {
			subject = cond(ref.Name != "", ref.Kind+"/"+ref.Name, ref.Kind+" (deleted)")
		}
		r.cells["subject"] = plainCell(subject)
		r.cells["source"] = plainCell(kyvernoReportSource(obj))
		r.cells["results"] = numCell(kyvernoReportTotal(obj))
	},
	sections: func(obj map[string]any, _ time.Time) []Section {
		s := Section{Title: "Scan"}
		switch ref := kyvernoReportSubject(obj); {
		case ref.Name != "" && ref.Kind != "":
			s.Fields = append(s.Fields, Field{Label: "About", Value: ref.Kind + " " + ref.Name, Ref: &ref})
		case ref.Kind != "":
			s.Fields = append(s.Fields, kv("About", ref.Kind+" (deleted)"))
		default:
			s.Fields = append(s.Fields, kv("About", firstNonEmpty(ref.Name, "-")))
		}
		if src := kyvernoReportSource(obj); src != "" {
			s.Fields = append(s.Fields, kv("Produced by", src))
		}
		var words []string
		for _, x := range [][2]string{{"fail", "fail"}, {"error", "error"}, {"warn", "warn"}, {"pass", "pass"}, {"skip", "skipped"}} {
			if n := policyReportCount(obj, x[0], "spec"); n > 0 {
				words = append(words, fmt.Sprintf("%d %s", n, x[1]))
			}
		}
		s.Fields = append(s.Fields, kv("Outcome", firstNonEmpty(strings.Join(words, " · "), "Nothing was checked")))
		return []Section{s}
	},
	live: func(a *App, c *ui.Context, p *palette, d *detailState) {
		results := list(d.read.Resource, "spec", "results")
		s := Section{Title: fmt.Sprintf("Results (%d)", len(results))}
		if len(results) == 0 {
			s.Note = "This report carries no results. Kyverno deletes these once the scan is folded into a PolicyReport, so an empty one is finished work rather than a problem."
		}
		for _, r := range results {
			card := policyReportCard(r)
			if at := kyvernoReportTime(r["timestamp"]); !at.IsZero() {
				card.Sub = strings.TrimSpace(card.Sub + "  " + Age(at, time.Now()) + " ago")
			}
			s.Cards = append(s.Cards, card)
		}
		a.policyFolded(c, p, d, s, 50, "results")
	},
}

func kyvernoReportStatus(obj map[string]any) (string, Tone) {
	if kyvernoReportTotal(obj) == 0 {
		return "No results", ToneNeutral
	}
	for _, x := range []struct {
		key  string
		tone Tone
	}{{"error", ToneDegraded}, {"fail", ToneUnhealthy}, {"warn", ToneDegraded}} {
		if n := policyReportCount(obj, x.key, "spec"); n > 0 {
			return fmt.Sprintf("%d %s", n, x.key), x.tone
		}
	}
	return fmt.Sprintf("%d pass", policyReportCount(obj, "pass", "spec")), ToneHealthy
}

func kyvernoReportTotal(obj map[string]any) int64 {
	var n int64
	for _, k := range policyOutcomes {
		n += policyReportCount(obj, k, "spec")
	}
	return n
}

// kyvernoReportSubject is what a report is about. spec.owner is there and
// blank, so the owner reference names it, and the labels do once the owner is
// gone.
func kyvernoReportSubject(obj map[string]any) Ref {
	if owner, ok := dig(obj, "spec", "owner").(map[string]any); ok && str(owner, "name") != "" {
		return kyvernoRef(owner)
	}
	if refs := list(obj, "metadata", "ownerReferences"); len(refs) > 0 && str(refs[0], "name") != "" {
		r := kyvernoRef(refs[0])
		r.Namespace = str(obj, "metadata", "namespace")
		return r
	}
	labels := strMap(obj, "metadata", "labels")
	return Ref{Kind: labels["audit.kyverno.io/resource.kind"], Group: labels["audit.kyverno.io/resource.group"], Namespace: str(obj, "metadata", "namespace")}
}

func kyvernoReportSource(obj map[string]any) string {
	return strings.ReplaceAll(strMap(obj, "metadata", "labels")["audit.kyverno.io/source"], "-", " ")
}

// kyvernoReportTime reads a report's timestamps, which are seconds and nanos
// rather than text.
func kyvernoReportTime(v any) time.Time {
	switch t := v.(type) {
	case string:
		at, _ := time.Parse(time.RFC3339, t)
		return at
	case map[string]any:
		if s := n64(t, "seconds"); s > 0 {
			return time.Unix(s, 0)
		}
	}
	return time.Time{}
}
