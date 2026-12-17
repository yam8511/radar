package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var coreClusterKinds = map[string]kindView{
	"/namespaces":     {sections: coreNamespaceSections, live: coreNamespaceLive},
	"/limitranges":    {sections: coreLimitRangeSections},
	"/resourcequotas": {sections: func(obj map[string]any, _ time.Time) []Section { return []Section{coreQuota(obj, "Quota")} }},

	"coordination.k8s.io/leases":        {sections: coreLeaseSections},
	"scheduling.k8s.io/priorityclasses": {sections: corePriorityClassSections},
	"node.k8s.io/runtimeclasses":        {sections: coreRuntimeClassSections},
}

func coreNamespaceSections(obj map[string]any, now time.Time) []Section {
	phase, labels := str(obj, "status", "phase"), strMap(obj, "metadata", "labels")
	going, finalizers := "", ""
	if at := stamp(obj, "metadata", "deletionTimestamp"); !at.IsZero() {
		going, finalizers = Age(at, now), strings.Join(texts(obj, "spec", "finalizers"), ", ")
	}
	return []Section{factSection("Status",
		inkFact("Phase", phase, map[string]Tone{"Active": ToneHealthy, "Terminating": ToneDegraded}[phase]),
		kv("Terminating for", going), kv("Namespace finalizers", finalizers), kv("Istio injection", labels["istio-injection"]),
		kv("Linkerd injection", strMap(obj, "metadata", "annotations")["linkerd.io/inject"]), kv("Managed by", labels["app.kubernetes.io/managed-by"]))}
}

type coreNamespaceState struct {
	quotas, limits loaded[ResourceList]
	clock          coreClock
}

// coreNamespaceLive draws what limits the Pods of a namespace, which is in
// other objects.
func coreNamespaceLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	v, _ := coreLive[coreNamespaceState](d)
	if v.clock.due(time.Now()) {
		ns := []string{d.name}
		load(a, &v.quotas, func(ctx context.Context) (ResourceList, error) {
			return a.client.ListResources(ctx, "resourcequotas", "", ns)
		})
		load(a, &v.limits, func(ctx context.Context) (ResourceList, error) {
			return a.client.ListResources(ctx, "limitranges", "", ns)
		})
	}
	a.coreDraw(c.Key("quotas"), d, coreNamespaceQuotas(v.quotas)...)
	a.coreDraw(c.Key("limits"), d, coreNamespaceLimits(v.limits))
}

func coreNamespaceQuotas(l loaded[ResourceList]) []Section {
	if l.err != nil && !coreForbidden(l.err) {
		return []Section{{Title: "Resource Quotas", Note: "Couldn’t load resource quotas — retry shortly. A quota at its limit blocks new pods in this namespace."}}
	}
	if l.err != nil || !l.ok {
		return nil
	}
	var out []Section
	for _, q := range l.data.Items {
		out = append(out, coreQuota(q, "Resource Quota: "+str(q, "metadata", "name")))
	}
	return out
}

// coreQuota is how much of a quota is used. What its status enforces can lag
// behind the spec, and the status is what blocks a Pod.
func coreQuota(q map[string]any, title string) Section {
	hard := strMap(q, "status", "hard")
	if len(hard) == 0 {
		hard = strMap(q, "spec", "hard")
	}
	used := strMap(q, "status", "used")
	s := Section{Title: title, Grid: &Grid{Columns: []string{"Resource", "Used", "Hard", "Share"}, ToneCol: 3}}
	for _, k := range sortedStrings(hard) {
		share, tone := "-", ToneNeutral
		have, ok := quantityValue(hard[k])
		spent, reported := quantityValue(used[k])
		if ok && reported && have > 0 {
			share = fmt.Sprintf("%.0f%%", spent/have*100)
			tone = cond(spent >= have, ToneUnhealthy, cond(spent >= .9*have, ToneDegraded, ToneNeutral))
		} else if ok && reported {
			// A limit of zero forbids the resource altogether.
			tone = ToneUnhealthy
			share = "none allowed"
		}
		s.Grid.Rows = append(s.Grid.Rows, []string{k, firstNonEmpty(used[k], "-"), hard[k], share})
		s.Grid.Tones = append(s.Grid.Tones, tone)
	}
	if len(hard) == 0 {
		s.Note = "No hard limits set."
	}
	if scopes := texts(q, "spec", "scopes"); len(scopes) > 0 {
		s.Fields = append(s.Fields, kv("Scopes", strings.Join(scopes, ", ")))
	}
	return s
}

var coreFacets = [][2]string{{"min", "Min"}, {"max", "Max"}, {"defaultRequest", "Default request"}, {"default", "Default limit"}, {"maxLimitRequestRatio", "Max limit/request"}}

func coreDeclared(entry map[string]any) [][2]string {
	return slices.DeleteFunc(slices.Clone(coreFacets), func(f [2]string) bool { return len(coreMapAt(entry, f[0])) == 0 })
}

func coreNamespaceLimits(l loaded[ResourceList]) Section {
	s := Section{Title: "Limit Ranges"}
	switch {
	case l.err != nil:
		s.Note = coreLookup(l.err, "this namespace’s LimitRanges")
		return s
	case !l.ok:
		s.Note = "Loading limit ranges…"
		return s
	case len(l.data.Items) == 0:
		return Section{Title: "Limit Ranges (0)", Note: "No LimitRanges found in this namespace. Other admission policies may still apply."}
	}
	for _, lr := range l.data.Items {
		name := str(lr, "metadata", "name")
		x := Card{Title: name, Ref: &Ref{Kind: "LimitRange", Namespace: coreNS(lr), Name: name}}
		for _, e := range list(lr, "spec", "limits") {
			var names []string
			for _, f := range coreDeclared(e) {
				names = append(names, strings.ToLower(f[1]))
			}
			line := firstNonEmpty(str(e, "type"), "Unknown")
			if len(names) > 0 {
				line += " · " + strings.Join(names, ", ")
			}
			x.Lines = append(x.Lines, line)
		}
		if len(x.Lines) == 0 {
			x.Lines = []string{"No entries."}
		}
		s.Cards = append(s.Cards, x)
	}
	return s
}

func coreLimitRangeSections(obj map[string]any, _ time.Time) []Section {
	entries := list(obj, "spec", "limits")
	if len(entries) == 0 {
		return []Section{{Title: "Defaults & Constraints", Note: "This LimitRange declares no entries, so it constrains nothing."}}
	}
	scope := map[string]string{"Container": "each container, individually", "Pod": "the pod’s resource requests and limits", "PersistentVolumeClaim": "each PersistentVolumeClaim"}
	var out []Section
	for _, e := range entries {
		typ := firstNonEmpty(str(e, "type"), "Unknown")
		facets := coreDeclared(e)
		names := map[string]string{}
		g := &Grid{Columns: []string{"Resource"}}
		for _, f := range facets {
			g.Columns = append(g.Columns, f[1])
			for k := range coreMapAt(e, f[0]) {
				names[k] = ""
			}
		}
		for _, k := range sortedStrings(names) {
			row := []string{k}
			for _, f := range facets {
				row = append(row, firstNonEmpty(val(e, f[0], k), "—"))
			}
			g.Rows = append(g.Rows, row)
		}
		s := Section{Title: "Defaults & Constraints: " + typ, Grid: g}
		switch {
		case len(names) == 0:
			s.Note = "No resources constrained by this entry."
		case scope[typ] != "":
			s.Note = "applies to " + scope[typ]
		}
		out = append(out, s)
	}
	return out
}

func coreLeaseSections(obj map[string]any, now time.Time) []Section {
	seconds, timed := num(obj, "spec", "leaseDurationSeconds")
	renewed := stamp(obj, "spec", "renewTime")
	tone := ToneNeutral
	var out []Section
	if !renewed.IsZero() {
		tone = ToneHealthy
		age, span := now.Sub(renewed), time.Duration(seconds)*time.Second
		switch {
		case span <= 0:
		case age > span:
			tone = ToneUnhealthy
			out = append(out, alertSection(ToneDegraded, "Lease May Be Expired", "The lease has not been renewed within its duration period. The holder may be unhealthy."))
		case age > span*3/4:
			tone = ToneDegraded
		}
	}
	return append(out, factSection("Lease", kv("Holder", firstNonEmpty(str(obj, "spec", "holderIdentity"), "-")),
		kv("Duration", cond(timed, fmt.Sprintf("%ds", seconds), "-")), kv("Transitions", fmt.Sprint(n64(obj, "spec", "leaseTransitions"))),
		kv("Acquired", coreAgo(str(obj, "spec", "acquireTime"), now, "")), inkFact("Last Renewed", coreAgo(str(obj, "spec", "renewTime"), now, ""), tone)))
}

func corePriorityClassSections(obj map[string]any, _ time.Time) []Section {
	def := dig(obj, "globalDefault") == true
	policy := firstNonEmpty(str(obj, "preemptionPolicy"), "PreemptLowerPriority")
	never := policy == "Never"
	s := factSection("Priority Class", kv("Value", val(obj, "value")), inkFact("Global Default", coreYesNo(def), cond(def, ToneHealthy, ToneNeutral)),
		inkFact("Preemption Policy", policy, cond(never, ToneHealthy, ToneDegraded)), kv("Description", str(obj, "description")))
	s.Note = cond(never, "Will wait in queue instead of preempting", "Will preempt running pods with lower priority")
	return []Section{s}
}

func coreRuntimeClassSections(obj map[string]any, _ time.Time) []Section {
	tolerations := Section{Title: "Tolerations"}
	for _, t := range list(obj, "scheduling", "tolerations") {
		line := strings.Join(nonEmptyTexts(str(t, "key"), str(t, "operator"), str(t, "value")), " ")
		if e := str(t, "effect"); e != "" {
			line += ": " + e
		}
		if n, ok := num(t, "tolerationSeconds"); ok {
			line += fmt.Sprintf(" (%ds)", n)
		}
		tolerations.Lines = append(tolerations.Lines, line)
	}
	return []Section{factSection("Runtime", kv("Handler", str(obj, "handler"))), {Title: "Overhead", Fields: coreKeyed(strMap(obj, "overhead", "podFixed"))},
		{Title: "Node Selector", Tags: pairs(strMap(obj, "scheduling", "nodeSelector"))}, tolerations}
}
