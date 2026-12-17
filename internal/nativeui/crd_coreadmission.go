package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

const coreAdmissionGroup = "admissionregistration.k8s.io"

var coreAdmissionKinds = map[string]kindView{
	coreAdmissionGroup + "/mutatingwebhookconfigurations":   {sections: coreWebhookSections},
	coreAdmissionGroup + "/validatingwebhookconfigurations": {sections: coreWebhookSections},
	coreAdmissionGroup + "/validatingadmissionpolicies":     {sections: coreValidatingSections, live: corePolicyLive("ValidatingAdmissionPolicyBinding", "validatingadmissionpolicybindings")},
	coreAdmissionGroup + "/validatingadmissionpolicybindings": {sections: corePolicyBindingSections("ValidatingAdmissionPolicy"),
		live: coreAvailabilityLive("validatingadmissionpolicies")},
	coreAdmissionGroup + "/mutatingadmissionpolicies": {sections: coreMutatingSections, status: coreFixed("", ToneNeutral),
		live: corePolicyLive("MutatingAdmissionPolicyBinding", "mutatingadmissionpolicybindings"),
		cells: func(obj map[string]any, r *Row, _ time.Time) {
			r.cells["mutationCount"] = numCell(int64(len(list(obj, "spec", "mutations"))))
			r.cells["reinvocationPolicy"] = plainCell(str(obj, "spec", "reinvocationPolicy"))
		}},
	coreAdmissionGroup + "/mutatingadmissionpolicybindings": {sections: corePolicyBindingSections("MutatingAdmissionPolicy"), status: coreFixed("", ToneNeutral),
		live: coreAvailabilityLive("mutatingadmissionpolicies"),
		cells: func(obj map[string]any, r *Row, _ time.Time) {
			r.cells["policyName"] = plainCell(str(obj, "spec", "policyName"))
		}},
}

func coreWebhookSections(obj map[string]any, _ time.Time) []Section {
	hooks := list(obj, "webhooks")
	fails, ignores := 0, 0
	ws := Section{Title: coreCount("Webhooks", len(hooks)), Note: cond(len(hooks) == 0, "No webhooks defined", "")}
	for _, h := range hooks {
		switch str(h, "failurePolicy") {
		case "Fail":
			fails++
		case "Ignore":
			ignores++
		}
		x := Card{Title: str(h, "name")}
		svc := coreMapAt(h, "clientConfig", "service")
		switch target := refFact("Service", "Service", "", str(svc, "namespace"), str(svc, "name")); {
		case target.Ref != nil:
			target.Value = target.Ref.Namespace + "/" + target.Ref.Name
			if port := val(svc, "port"); port != "" {
				target.Value += ":" + port
			}
			target.Value += str(svc, "path")
			x.Fields = append(x.Fields, target)
		case str(h, "clientConfig", "url") != "":
			x.Fields = append(x.Fields, kv("URL", str(h, "clientConfig", "url")))
		default:
			x.Fields = append(x.Fields, kv("Target", "No target"))
		}
		x.Tags = nonEmptyTexts(firstNonEmpty(str(h, "failurePolicy"), "Fail"), str(h, "sideEffects"),
			fmt.Sprintf("%ds", coreOr(h, 10, "timeoutSeconds")), str(h, "matchPolicy"), str(h, "reinvocationPolicy"))
		for _, r := range list(h, "rules") {
			groups := texts(r, "apiGroups")
			for i, g := range groups {
				groups[i] = firstNonEmpty(g, "core")
			}
			x.Lines = append(x.Lines, strings.Join(texts(r, "operations"), ", ")+" on "+strings.Join(texts(r, "resources"), ", ")+" ("+strings.Join(groups, ", ")+")")
		}
		for _, sel := range [][2]string{{"Namespace Selector", "namespaceSelector"}, {"Object Selector", "objectSelector"}} {
			if h[sel[1]] != nil {
				x.Fields = append(x.Fields, coreSelectorFact(sel[0], coreSelectorAt(h, sel[1])))
			}
		}
		ws.Cards = append(ws.Cards, x)
	}
	policy := inkFact("Failure Policy", "Mixed", ToneNeutral)
	var out []Section
	if fails > 0 {
		policy.Value, policy.Tone = "Fail", ToneUnhealthy
		out = append(out, alertSection(ToneDegraded, "Blocking Webhook", "One or more webhooks use failurePolicy: Fail. API requests will be rejected if the webhook is unavailable."))
	} else if ignores > 0 && ignores == len(hooks) {
		policy.Value = "Ignore"
	}
	return append(out, factSection("Overview", kv("Webhooks", fmt.Sprint(len(hooks))), policy), ws)
}

func coreExpressions(title string, items []map[string]any) Section {
	s := Section{Title: coreCount(title, len(items))}
	for _, x := range items {
		s.Cards = append(s.Cards, Card{Title: firstNonEmpty(str(x, "name"), str(x, "key")), Code: firstNonEmpty(str(x, "expression"), str(x, "valueExpression"))})
	}
	return s
}

func coreMatchRules(label string, rules []map[string]any) []Card {
	var out []Card
	for _, r := range rules {
		x := Card{Title: label}
		for _, k := range [][2]string{{"Operation", "operations"}, {"API Group", "apiGroups"}, {"API Version", "apiVersions"}, {"Resource", "resources"}} {
			for _, v := range texts(r, k[1]) {
				x.Tags = append(x.Tags, k[0]+": "+firstNonEmpty(v, "core"))
			}
		}
		x.Fields = nonEmpty(kv("Scope", str(r, "scope")), kv("Resource Names", strings.Join(texts(r, "resourceNames"), ", ")))
		out = append(out, x)
	}
	return out
}

func coreMatchConstraints(title string, m map[string]any) Section {
	return Section{Title: title, Fields: []Field{kv("Match Policy", firstNonEmpty(str(m, "matchPolicy"), "Equivalent (default)")),
		coreSelectorFact("Namespace Selector", coreSelectorAt(m, "namespaceSelector")), coreSelectorFact("Object Selector", coreSelectorAt(m, "objectSelector"))},
		Cards: append(coreMatchRules("Included resource rules", list(m, "resourceRules")), coreMatchRules("Excluded resource rules", list(m, "excludeResourceRules"))...)}
}

func coreParamKind(obj map[string]any) Field {
	kind := coreMapAt(obj, "spec", "paramKind")
	if kind == nil {
		return kv("Parameter Kind", "No parameter kind declared")
	}
	return Field{Label: "Parameter Kind", Value: str(kind, "apiVersion") + "/" + str(kind, "kind"), Mono: true}
}

func coreValidatingSections(obj map[string]any, _ time.Time) []Section {
	conf := factSection("Policy Configuration", kv("Failure Policy", firstNonEmpty(str(obj, "spec", "failurePolicy"), "Fail (default)")), coreParamKind(obj))
	conf.Note = "A policy declaration has no effect until at least one binding selects it."
	checks := coreExpressions("Validations", list(obj, "spec", "validations"))
	for i, v := range list(obj, "spec", "validations") {
		x := &checks.Cards[i]
		x.Title = firstNonEmpty(x.Title, fmt.Sprintf("Validation %d", i+1))
		x.Fields = nonEmpty(kv("Message", str(v, "message")), Field{Label: "Message Expression", Value: str(v, "messageExpression"), Mono: true}, kv("Reason", str(v, "reason")))
	}
	return []Section{conf, checks, coreMatchConstraints("Match Constraints", coreMapAt(obj, "spec", "matchConstraints")),
		coreExpressions("Variables", list(obj, "spec", "variables")), coreExpressions("Audit Annotations", list(obj, "spec", "auditAnnotations")),
		coreExpressions("Match Conditions", list(obj, "spec", "matchConditions")), coreTypeChecks(obj)}
}

// coreTypeChecks says which generation the warnings are about: none for an
// older one proves nothing about the policy as it is.
func coreTypeChecks(obj map[string]any) Section {
	s := Section{Title: "Type-check Warnings"}
	checks := coreMapAt(obj, "status", "typeChecking")
	raw := checks["expressionWarnings"]
	_, isList := raw.([]any)
	generation, hasGeneration := num(obj, "metadata", "generation")
	observed, hasObserved := num(obj, "status", "observedGeneration")
	if checks == nil || raw != nil && !isList ||
		!hasGeneration && dig(obj, "metadata", "generation") != nil || !hasObserved && dig(obj, "status", "observedGeneration") != nil {
		s.Note = "Type-checking has not been reported for this policy."
		return s
	}
	known := hasGeneration && hasObserved
	switch {
	case !known:
		s.Note = "Type-check warning freshness could not be determined."
	case observed != generation:
		s.Note = fmt.Sprintf("Stale result from observed generation %d; the policy is generation %d.", observed, generation)
	}
	for _, w := range list(checks, "expressionWarnings") {
		s.Cards = append(s.Cards, Card{Title: str(w, "fieldRef"), Code: firstNonEmpty(str(w, "warning"), "Unspecified type-check warning")})
	}
	if len(s.Cards) == 0 {
		s.Lines = []string{"The API server reported zero type-check warnings" + cond(known, fmt.Sprintf(" for observed generation %d", observed), "") + "."}
	}
	return s
}

func coreMutatingSections(obj map[string]any, _ time.Time) []Section {
	mutations := list(obj, "spec", "mutations")
	ms := Section{Title: coreCount("Mutations", len(mutations)), Note: "When the request matches a binding and the policy, Kubernetes evaluates these CEL patches in order."}
	for i, m := range mutations {
		code := ""
		switch str(m, "patchType") {
		case "ApplyConfiguration":
			code = str(m, "applyConfiguration", "expression")
		case "JSONPatch":
			code = str(m, "jsonPatch", "expression")
		}
		ms.Cards = append(ms.Cards, Card{Title: fmt.Sprintf("%d. %s", i+1, str(m, "patchType")), Code: code})
	}
	if len(mutations) == 0 {
		ms.Lines = []string{"No mutations declared."}
	}
	again := firstNonEmpty(str(obj, "spec", "reinvocationPolicy"), "Not specified")
	if again == "IfNeeded" {
		again = "IfNeeded · may run again if another mutation changes the object"
	}
	return []Section{ms, coreMatchConstraints("Policy Match Constraints", coreMapAt(obj, "spec", "matchConstraints")),
		coreExpressions("Match Conditions", list(obj, "spec", "matchConditions")), coreExpressions("Variables", list(obj, "spec", "variables")),
		factSection("Policy Configuration", kv("Reinvocation", again), kv("Failure Policy", firstNonEmpty(str(obj, "spec", "failurePolicy"), "Fail (default)")), coreParamKind(obj))}
}

func corePolicyBindingSections(policyKind string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		b := factSection("Binding", coreRefOr(refFact("Policy", policyKind, coreAdmissionGroup, "", str(obj, "spec", "policyName")), "Not specified"))
		if policyKind == "ValidatingAdmissionPolicy" {
			b.Fields = append(b.Fields, kv("Validation Actions", firstNonEmpty(strings.Join(texts(obj, "spec", "validationActions"), ", "), "None declared")))
			b.Note = "Deny, Warn, and Audit are configured actions, not observed admission outcomes."
		}
		out := []Section{b, coreParamRef(obj)}
		match := coreMapAt(obj, "spec", "matchResources")
		if match == nil {
			return append(out, Section{Title: "Binding Match Constraints", Note: "This binding adds no filters to the policy’s match constraints."})
		}
		m := coreMatchConstraints("Binding Match Constraints", match)
		m.Note = "The effective scope is the intersection of this binding’s match constraints and the policy’s match constraints."
		return append(out, m)
	}
}

func coreParamRef(obj map[string]any) Section {
	s := Section{Title: "Parameter Reference"}
	ref := coreMapAt(obj, "spec", "paramRef")
	switch {
	case str(ref, "name") != "":
		s.Fields = []Field{kv("Name", str(ref, "name"))}
	case coreMapAt(ref, "selector") != nil:
		s.Fields = []Field{coreSelectorFact("Selector", coreSelectorAt(ref, "selector"))}
	default:
		s.Note = "No parameter reference declared."
		return s
	}
	missing := "Not specified"
	if str(obj, "apiVersion") == coreAdmissionGroup+"/v1alpha1" {
		missing = "Deny (default)"
	}
	s.Fields = append(s.Fields,
		kv("Namespace", firstNonEmpty(str(ref, "namespace"), "Not set: a namespaced parameter is read from the evaluated object’s namespace")),
		kv("Parameter Not Found", firstNonEmpty(str(ref, "parameterNotFoundAction"), missing)))
	s.Note = "Parameter availability is not checked; Radar does not discover or enumerate arbitrary parameter resources."
	return s
}

type corePolicyState struct {
	bindings loaded[ResourceList]
	clock    coreClock
}

// corePolicyLive lists the bindings of a policy: it names none itself, and
// without one it does nothing.
func corePolicyLive(kind, plural string) func(*App, *ui.Context, *palette, *detailState) {
	return func(a *App, c *ui.Context, _ *palette, d *detailState) {
		v, _ := coreLive[corePolicyState](d)
		if v.clock.due(time.Now()) {
			load(a, &v.bindings, func(ctx context.Context) (ResourceList, error) {
				return a.client.ListResources(ctx, plural, coreAdmissionGroup, nil)
			})
		}
		a.coreDraw(c, d, corePolicyBindings(v.bindings, kind, d.name))
	}
}

func corePolicyBindings(l loaded[ResourceList], kind, policy string) Section {
	s := Section{Title: "Bindings"}
	if !l.ok {
		s.Note = "Looking for readable bindings…"
		if l.err != nil {
			s.Note = coreLookup(l.err, "which bindings select this policy")
		}
		return s
	}
	for _, b := range l.data.Items {
		if name := str(b, "metadata", "name"); str(b, "spec", "policyName") == policy {
			s.Fields = append(s.Fields, refFact("Selects this policy", kind, coreAdmissionGroup, "", name))
		}
	}
	slices.SortFunc(s.Fields, func(a, b Field) int { return strings.Compare(a.Value, b.Value) })
	whole := l.err == nil && l.data.Coverage.Status == resourceapi.CoverageComplete
	s.Title = fmt.Sprintf("Bindings (%d%s)", len(s.Fields), cond(whole, "", "+"))
	switch {
	case l.err != nil:
		s.Note = coreLookup(l.err, "which bindings select this policy")
	case whole && len(s.Fields) == 0:
		s.Note = "No readable bindings select this policy; this policy has no effect."
	case len(s.Fields) == 0:
		s.Note = "Binding availability could not be established; this policy may still have readable bindings."
	case !whole:
		s.Note = "This list may be incomplete; binding coverage could not be confirmed."
	}
	return s
}

type coreAvailabilityState struct {
	policy loaded[ResourceRead]
	asked  string
}

// coreAvailabilityLive says when the policy a binding names is not there: the
// API server accepts such a binding without a word.
func coreAvailabilityLive(plural string) func(*App, *ui.Context, *palette, *detailState) {
	return func(a *App, c *ui.Context, _ *palette, d *detailState) {
		name := str(d.read.Resource, "spec", "policyName")
		if name == "" {
			return
		}
		v, _ := coreLive[coreAvailabilityState](d)
		if v.asked != name {
			v.asked, v.policy = name, loaded[ResourceRead]{gen: v.policy.gen}
			load(a, &v.policy, func(ctx context.Context) (ResourceRead, error) {
				return a.client.GetResource(ctx, plural, coreAdmissionGroup, "", name)
			})
		}
		a.coreDraw(c, d, coreAvailability(v.policy))
	}
}

func coreAvailability(l loaded[ResourceRead]) Section {
	s := Section{Title: "Policy Availability"}
	switch code := statusCode(l.err); {
	case code == 404:
		return alertSection(ToneDegraded, "Policy Availability", "Referenced policy was not found.")
	case code == 403:
		s.Note = "Not permitted to check policy availability."
	case l.err != nil:
		s.Note = "Could not check policy availability."
	case !l.ok:
		s.Note = "Checking policy availability…"
	default:
		return Section{}
	}
	return s
}
