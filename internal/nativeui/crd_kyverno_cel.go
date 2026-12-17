package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// kyvernoFamily is what a policy of policies.kyverno.io does. The spec of the
// Namespaced kinds is the same.
type kyvernoFamily int

const (
	kyvernoNoFamily kyvernoFamily = iota
	kyvernoValidating
	kyvernoImages
	kyvernoMutating
	kyvernoGenerating
	kyvernoDeleting
)

func (f kyvernoFamily) validates() bool { return f == kyvernoValidating || f == kyvernoImages }

var kyvernoCELKinds = func() map[string]kindView {
	out := map[string]kindView{}
	for plural, f := range map[string]kyvernoFamily{"validatingpolicies": kyvernoValidating, "imagevalidatingpolicies": kyvernoImages,
		"mutatingpolicies": kyvernoMutating, "generatingpolicies": kyvernoGenerating, "deletingpolicies": kyvernoDeleting} {
		v := kindView{
			status: func(obj map[string]any) (string, Tone) {
				text, _, tone := kyvernoCELStatus(obj, f)
				return text, tone
			},
			cells:     func(obj map[string]any, r *Row, now time.Time) { kyvernoCELCells(obj, f, r, now) },
			sections:  func(obj map[string]any, _ time.Time) []Section { return kyvernoCELSections(obj, f) },
			live:      (*App).kyvernoCoverageLive,
			liveFirst: true,
		}
		out[kyvernoCELGroup+"/"+plural] = v
		out[kyvernoCELGroup+"/namespaced"+plural] = v
	}
	return out
}()

// kyvernoPosture is what a policy does in effect, which can be less than its
// fields declare.
type kyvernoPosture struct {
	label string
	tone  Tone
	// gap: it declares more than it does, or it deletes.
	gap           bool
	blocks        bool
	summary, note string
}

// kyvernoActions are the validation actions. Without any, Kyverno denies: the
// opposite of the kyverno.io kinds' default.
func kyvernoActions(obj map[string]any) []string {
	if raw, _ := dig(obj, "spec", "validationActions").([]any); len(raw) > 0 {
		return texts(obj, "spec", "validationActions")
	}
	return []string{"Deny"}
}

func kyvernoAdmits(obj map[string]any) bool {
	return !kyvernoOff(obj, "spec", "evaluation", "admission", "enabled")
}
func kyvernoScans(obj map[string]any) bool {
	return !kyvernoOff(obj, "spec", "evaluation", "background", "enabled")
}
func kyvernoMutatesExisting(obj map[string]any) bool {
	return kyvernoOn(obj, "spec", "evaluation", "mutateExisting", "enabled")
}

func kyvernoPostureOf(obj map[string]any, f kyvernoFamily) kyvernoPosture {
	admission, background := kyvernoAdmits(obj), kyvernoScans(obj)
	actions := kyvernoActions(obj)
	denies := f.validates() && slices.Contains(actions, "Deny")
	alert := func(p kyvernoPosture) kyvernoPosture { p.tone, p.gap = ToneDegraded, true; return p }

	if f == kyvernoDeleting {
		schedule := str(obj, "spec", "schedule")
		return alert(kyvernoPosture{
			label:   "Deletes on schedule" + cond(schedule != "", " ("+schedule+")", ""),
			summary: "Matched resources are deleted when the schedule fires.",
			note:    cond(schedule == "", "No schedule set — this policy will not run.", ""),
		})
	}
	if str(obj, "spec", "evaluation", "mode") == "JSON" {
		p := kyvernoPosture{label: "JSON mode", summary: "Evaluated outside the cluster; it does not take part in admission.",
			note: "Evaluated against JSON payloads outside the cluster; it does not take part in admission."}
		return cond(denies, alert(p), p)
	}
	switch f {
	case kyvernoGenerating:
		return kyvernoPosture{label: cond(admission, "Generates resources", "Generates resources (background only)"),
			summary: "Matched resources trigger generation of the resources below."}
	case kyvernoMutating:
		existing := kyvernoMutatesExisting(obj)
		switch {
		case admission:
			return kyvernoPosture{label: "Mutates on admission", tone: ToneDegraded, summary: cond(existing,
				"Matched resources are modified as they are admitted, and existing ones are rewritten too.",
				"Matched resources are modified as they are admitted.")}
		case existing:
			// With admission off it still rewrites what exists, so it is not inactive.
			return kyvernoPosture{label: "Mutates existing", tone: ToneDegraded, summary: "Existing matched resources are rewritten by background scans.",
				note: "Admission evaluation is disabled, so nothing is modified as it is admitted — but mutateExisting is on."}
		}
		return alert(kyvernoPosture{label: "Inactive", summary: "This policy modifies nothing.",
			note: "Admission evaluation is disabled and mutateExisting is off, so this policy mutates nothing."})
	}
	denies = slices.Contains(actions, "Deny")
	if !admission {
		p := kyvernoPosture{label: cond(background, "Background only", "Inactive"),
			summary: cond(background, "Violations are recorded by background scans, not blocked.", "This policy evaluates nothing.")}
		switch {
		case denies && background:
			p.note = "Declares Deny, but admission evaluation is disabled — violations are reported, never blocked."
		case denies:
			p.note = "Declares Deny, but both admission and background evaluation are disabled — this policy does nothing."
		case background:
			p.note = "Admission evaluation is disabled — violations are reported by background scans only."
		default:
			p.note = "Both admission and background evaluation are disabled — this policy does nothing."
		}
		return cond(!background || denies, alert(p), p)
	}
	label := strings.Join(actions, " + ")
	switch {
	case denies:
		return kyvernoPosture{label: label, tone: ToneUnhealthy, blocks: true, summary: "Violating requests are rejected at admission."}
	case slices.Contains(actions, "Warn"):
		return kyvernoPosture{label: label, tone: ToneDegraded, summary: "Violations are surfaced as admission warnings, not blocked."}
	}
	return kyvernoPosture{label: firstNonEmpty(label, "Audit"), summary: "Violations are recorded in policy reports, not blocked."}
}

// kyvernoCELStatus puts readiness before the posture: a policy that does not
// compile enforces nothing, whatever it declares.
func kyvernoCELStatus(obj map[string]any, f kyvernoFamily) (text string, gap bool, tone Tone) {
	if kyvernoOff(obj, "status", "conditionStatus", "ready") {
		return "Not Ready", false, ToneUnhealthy
	}
	p := kyvernoPostureOf(obj, f)
	return p.label, p.gap, p.tone
}

func kyvernoCELCells(obj map[string]any, f kyvernoFamily, r *Row, now time.Time) {
	text, gap, tone := kyvernoCELStatus(obj, f)
	r.cells[colStatus] = cond(gap, hueBadge(text, "orange"), badgeCell(text, tone))

	var resources []string
	for _, rule := range list(obj, "spec", "matchConstraints", "resourceRules") {
		for _, x := range texts(rule, "resources") {
			if !slices.Contains(resources, x) {
				resources = append(resources, x)
			}
		}
	}
	r.cells["appliesTo"] = plainCell(policyFirstFew(resources, 3)).tipped(strings.Join(resources, ", "))

	rules := map[kyvernoFamily]int{
		kyvernoMutating:   len(list(obj, "spec", "mutations")),
		kyvernoGenerating: len(kyvernoGenerations(obj)),
		kyvernoDeleting:   len(list(obj, "spec", "conditions")),
	}
	n, ok := rules[f]
	if !ok {
		n = len(list(obj, "spec", "validations"))
	}
	r.cells["rules"] = numCell(int64(n))
	if f == kyvernoDeleting && n == 0 {
		// Without a condition it deletes all it matches, which "0" would hide.
		r.cells["rules"] = plainCell("All matched").sortNum(0)
	}

	r.cells["lastRun"] = badgeCell("Never run", ToneDegraded).tipped("This policy has not run since it was created").sortNum(0)
	if last := stamp(obj, "status", "lastExecutionTime"); !last.IsZero() {
		r.cells["lastRun"] = plainCell(Age(last, now)).sortNum(float64(last.Unix()))
	}
	r.cells["schedule"] = kyvernoScheduleCell(obj)

	r.cells["images"] = inked("All", inkDim)
	if refs := kyvernoImageRefs(obj); len(refs) > 0 {
		r.cells["images"] = plainCell(policyFirstFew(refs, 1)).inMono().tipped(strings.Join(refs, "\n"))
	}
	r.cells["attestors"] = badgeCell("None", ToneDegraded).sortNum(0)
	if n := len(list(obj, "spec", "attestors")); n > 0 {
		r.cells["attestors"] = numCell(int64(n))
	}
}

func kyvernoImageRefs(obj map[string]any) []string {
	var out []string
	for _, x := range list(obj, "spec", "matchImageReferences") {
		if s := firstNonEmpty(str(x, "glob"), str(x, "expression")); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func kyvernoGenerations(obj map[string]any) []string {
	var out []string
	for _, x := range list(obj, "spec", "generate") {
		if s := firstNonEmpty(str(x, "expression"), str(x, "template", "value")); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// kyvernoRuleText is a resource rule as "CREATE, UPDATE  apps/v1  deployments".
func kyvernoRuleText(rule map[string]any) string {
	all := func(key, sep string) string {
		return firstNonEmpty(strings.Join(texts(rule, key), sep), "*")
	}
	versions := all("apiVersions", ",")
	groups := texts(rule, "apiGroups")
	if len(groups) == 0 {
		groups = []string{""}
	}
	for i, g := range groups {
		groups[i] = cond(g == "" || g == "*", versions, g+"/"+versions)
	}
	return all("operations", ", ") + "  " + strings.Join(groups, ", ") + "  " + all("resources", ", ")
}

func kyvernoRuleTexts(obj map[string]any, field string) []string {
	var out []string
	for _, r := range list(obj, "spec", "matchConstraints", field) {
		out = append(out, kyvernoRuleText(r))
	}
	return out
}

func policyCounted(title string, n int) string { return fmt.Sprintf("%s (%d)", title, n) }

func kyvernoCELSections(obj map[string]any, f kyvernoFamily) []Section {
	var out []Section
	if kyvernoOff(obj, "status", "conditionStatus", "ready") {
		out = append(out, alertSection(ToneUnhealthy, "Policy not ready", firstNonEmpty(str(obj, "status", "conditionStatus", "message"),
			"The controller has not accepted this policy. It is not being enforced — check the CEL expressions for compile errors.")))
	}
	posture := kyvernoPostureOf(obj, f)
	out = append(out, Section{Title: "Enforcement", Note: strings.TrimSpace(posture.summary + "\n" + posture.note),
		Fields: []Field{toned("Enforcement", posture.label, posture.tone)}})
	if rules := kyvernoRuleTexts(obj, "resourceRules"); len(rules) > 0 {
		out = append(out, Section{Title: "Applies to", Lines: rules})
	}

	switch f {
	case kyvernoValidating:
		out = append(out, kyvernoValidations(obj))
	case kyvernoImages:
		out = append(out, kyvernoImageSections(obj)...)
	case kyvernoMutating:
		if muts := list(obj, "spec", "mutations"); len(muts) > 0 {
			s := Section{Title: policyCounted("Mutations", len(muts))}
			for _, m := range muts {
				s.Cards = append(s.Cards, Card{Badge: str(m, "patchType"),
					Code: firstNonEmpty(str(m, "applyConfiguration", "expression"), str(m, "jsonPatch", "expression"))})
			}
			out = append(out, s)
		}
		if rp := str(obj, "spec", "reinvocationPolicy"); rp != "" {
			out = append(out, Section{Title: "Reinvocation", Fields: []Field{toned("Policy", rp, ToneNeutral)},
				Note: cond(rp == "IfNeeded", "re-runs when another webhook changes the object", "runs once per admission request")})
		}
	case kyvernoGenerating:
		if gens := kyvernoGenerations(obj); len(gens) > 0 {
			s := Section{Title: policyCounted("Generates", len(gens))}
			for _, g := range gens {
				s.Cards = append(s.Cards, Card{Code: g})
			}
			out = append(out, s)
		}
		on := func(key string) bool { return kyvernoOn(obj, "spec", "evaluation", key, "enabled") }
		out = append(out, Section{Title: "Generation Behavior", Fields: []Field{
			kv("Generate Existing", cond(on("generateExisting"), "Yes — applies to resources that already exist", "No — new resources only")),
			kv("Synchronize", cond(on("synchronize"), "Yes — manual edits to generated resources are reverted", "No — generated resources are left alone after creation")),
			kv("Orphan On Delete", cond(on("orphanDownstreamOnPolicyDelete"), "Yes — generated resources survive deleting this policy", "No — generated resources are removed with this policy")),
		}})
	case kyvernoDeleting:
		out = append(out, factSection("Schedule", kv("Cron", kyvernoCron(str(obj, "spec", "schedule"), "Not set — this policy will not run")),
			kv("Deletion Propagation", str(obj, "spec", "deletionPropagationPolicy"))))
		if conds := list(obj, "spec", "conditions"); len(conds) > 0 {
			out = append(out, kyvernoExpressions("Deletion Conditions", conds))
		} else {
			out = append(out, kyvernoDeletesAll())
		}
	}

	sel := func(key string) string {
		m, _ := dig(obj, "spec", "matchConstraints", key).(map[string]any)
		return selectorText(m)
	}
	scope := factSection("Match Scope", kv("Namespace Selector", sel("namespaceSelector")), kv("Object Selector", sel("objectSelector")))
	out = append(out, scope)
	if ex := kyvernoRuleTexts(obj, "excludeResourceRules"); len(ex) > 0 {
		out = append(out, Section{Title: "Excluded", Lines: ex})
	}
	out = append(out, kyvernoExpressions("Match Conditions", list(obj, "spec", "matchConditions")),
		kyvernoExpressions("Variables", list(obj, "spec", "variables")))

	if f != kyvernoDeleting && f != kyvernoGenerating {
		s := Section{Title: "Evaluation", Fields: []Field{kv("Admission", policyEnabled(kyvernoAdmits(obj))), kv("Background Scans", policyEnabled(kyvernoScans(obj)))}}
		if fp := str(obj, "spec", "failurePolicy"); fp != "" {
			ignores := fp == "Ignore"
			s.Fields = append(s.Fields, toned("Failure Policy", fp, cond(ignores, ToneDegraded, ToneNeutral)))
			s.Note = cond(ignores, "requests are admitted when the engine itself errors", "requests are rejected when the engine itself errors")
		}
		out = append(out, s)
	}
	// These kinds keep their conditions a level deeper than others do.
	if c := conditionsSection(map[string]any{"status": dig(obj, "status", "conditionStatus")}); c != nil {
		out = append(out, *c)
	}
	return out
}

func kyvernoValidations(obj map[string]any) Section {
	vals := list(obj, "spec", "validations")
	if len(vals) == 0 {
		return Section{}
	}
	s := Section{Title: policyCounted("Validations", len(vals))}
	for _, v := range vals {
		card := Card{Badge: str(v, "reason"), Code: str(v, "expression")}
		if m := firstNonEmpty(str(v, "message"), str(v, "messageExpression")); m != "" {
			card.Lines = []string{m}
		}
		s.Cards = append(s.Cards, card)
	}
	return s
}

func kyvernoImageSections(obj map[string]any) []Section {
	var out []Section
	if refs := kyvernoImageRefs(obj); len(refs) > 0 {
		out = append(out, Section{Title: policyCounted("Image References", len(refs)), Lines: refs})
	}
	if who := list(obj, "spec", "attestors"); len(who) > 0 {
		s := Section{Title: policyCounted("Attestors", len(who))}
		for _, x := range who {
			kind, identity := kyvernoAttestor(x)
			s.Cards = append(s.Cards, Card{Title: str(x, "name"), Badge: kind, Code: identity})
		}
		out = append(out, s)
	} else {
		out = append(out, alertSection(ToneDegraded, "No attestors configured", "This image policy has no trusted authority to verify signatures against."))
	}
	if ats := list(obj, "spec", "attestations"); len(ats) > 0 {
		s := Section{Title: policyCounted("Attestations", len(ats))}
		for _, x := range ats {
			card := Card{Title: str(x, "name")}
			for _, kind := range []string{"intoto", "referrer"} {
				if x[kind] != nil && card.Badge == "" {
					card.Badge, card.Code = kind, str(x, kind, "type")
				}
			}
			s.Cards = append(s.Cards, card)
		}
		out = append(out, s)
	}
	return append(out, kyvernoValidations(obj), kyvernoExpressions("Image Extractors", list(obj, "spec", "images")))
}

// kyvernoAttestor is how an attestor verifies and whom it trusts, never the
// key itself.
func kyvernoAttestor(x map[string]any) (kind, identity string) {
	switch {
	case x["cosign"] != nil:
		if ids := list(x, "cosign", "keyless", "identities"); len(ids) > 0 {
			var out []string
			for _, id := range ids {
				out = append(out, firstNonEmpty(str(id, "subject"), str(id, "subjectRegExp"), "*")+" via "+
					firstNonEmpty(str(id, "issuer"), str(id, "issuerRegExp"), "*"))
			}
			return "cosign", "keyless: " + strings.Join(out, "; ")
		}
		return "cosign", cond(dig(x, "cosign", "key") != nil, "public key", cond(dig(x, "cosign", "certificate") != nil, "certificate", ""))
	case x["notary"] != nil:
		return "notary", cond(dig(x, "notary", "certs") != nil, "certificate chain", "")
	}
	return "", ""
}
