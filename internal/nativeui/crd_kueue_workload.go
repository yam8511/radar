package nativeui

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

const kqFlavorStart = "couldn't assign flavors to pod set "

func kqCheckTone(state string) Tone {
	return map[string]Tone{"Ready": ToneHealthy, "Rejected": ToneUnhealthy, "Retry": ToneDegraded}[state]
}

func kqWorkloadConditionTone(c map[string]any) Tone {
	state := str(c, "status")
	if state != "True" && state != "False" {
		return ToneNeutral
	}
	switch str(c, "type") {
	case "Finished":
		switch reason := str(c, "reason"); {
		case state != "True":
		case kqFailed(reason):
			return ToneUnhealthy
		case reason == "Succeeded":
			return ToneHealthy
		}
	case "Evicted", "Preempted", "DeactivationTarget", "BlockedOnPreemptionGates", "WaitingForReplacementPods":
		return cond(state == "True", ToneDegraded, ToneHealthy)
	case "Admitted", "QuotaReserved", "PodsReady":
		return cond(state == "True", ToneHealthy, ToneNeutral)
	}
	return ToneNeutral
}

func kqWorkloadSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	c := kqWorkloadCondition(obj)
	text, tone := kqWorkloadStatus(obj)
	switch {
	case kqStale(c, obj):
		tone = ToneNeutral
		out = append(out, alertSection(ToneNeutral, kqEarlier, fmt.Sprintf("Workload generation %d. Stale condition: %s (generation %d). Reported state may not reflect the current specification.",
			kqGeneration(obj), str(c, "type"), n64(c, "observedGeneration"))))
	case tone == ToneUnhealthy:
		out = append(out, alertSection(ToneUnhealthy, "Workload finished unsuccessfully", firstNonEmpty(str(c, "message"), str(c, "reason"))))
	}

	checks := list(obj, "status", "admissionChecks")
	states, counts := []string{"Rejected", "Retry", "Pending", "Ready"}, map[string]int{}
	var cards []Card
	for i, check := range checks {
		name, state := str(check, "name"), firstNonEmpty(str(check, "state"), "Unknown")
		if counts[state]++; !slices.Contains(states, state) {
			states = append(states, state)
		}
		card := Card{Title: firstNonEmpty(name, fmt.Sprintf("check-%d", i+1)), Badge: state, Tone: kqCheckTone(state)}
		if name != "" {
			card.Ref = &Ref{Kind: "AdmissionCheck", Group: kqGroup, Name: name}
		}
		if m := str(check, "message"); m != "" {
			card.Lines = []string{m}
		}
		if t := str(check, "lastTransitionTime"); t != "" {
			card.Fields = []Field{kv("Last Transition", agoText(t, now))}
		}
		cards = append(cards, card)
	}
	var summary []string
	for _, s := range states {
		if counts[s] > 0 {
			summary = append(summary, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	out = append(out, factSection("Admission",
		toned("Reported State", text, tone),
		kv("Priority", kqPriority(obj)),
		kv("Reported Checks", strings.Join(summary, " · ")),
		kv("Workload Active", bkYesNo(dig(obj, "spec", "active") != false)),
	))
	out = append(out, kqFlavorReasons(obj)...)
	if len(checks) > 0 {
		out = append(out, Section{Title: fmt.Sprintf("Admission Checks (%d)", len(checks)), Cards: cards})
	}
	out = append(out, bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		return cond(kqStale(c, obj), ToneNeutral, kqWorkloadConditionTone(c)), true
	})...)
	return append(out, kqPodSets(obj))
}

func kqResources(r map[string]any) string {
	if len(r) == 0 {
		return kqNotReported
	}
	told := bkStrings(r)
	for _, k := range []string{"cpu", "memory"} {
		if told[k] != "" {
			told[k] = formatQuantity(k, told[k])
		}
	}
	return bkResources(told)
}

func kqNamed(items []map[string]any, name string) map[string]any {
	for _, x := range items {
		if str(x, "name") == name {
			return x
		}
	}
	return nil
}

func kqPodSets(obj map[string]any) Section {
	sets := list(obj, "spec", "podSets")
	s := Section{Title: fmt.Sprintf("Pod Sets (%d)", len(sets)),
		Note: "Controller-reported requests for each PodSet, not measured usage. Reservation values are recorded when quota is assigned; they do not decrease after quota reclamation or completion."}
	for _, set := range sets {
		name := firstNonEmpty(str(set, "name"), "main")
		card := Card{Title: name, Tags: []string{"desired " + firstNonEmpty(val(set, "count"), kqNotReported)}}
		if n, ok := num(set, "minCount"); ok {
			card.Tags = append(card.Tags, fmt.Sprintf("minimum %d", n))
		}
		given := kqNamed(list(obj, "status", "admission", "podSetAssignments"), name)
		if given != nil {
			card.Fields = append(card.Fields, kv("Pods at Reservation", firstNonEmpty(val(given, "count"), kqNotReported)))
		}
		if n, ok := num(kqNamed(list(obj, "status", "reclaimablePods"), name), "count"); ok {
			card.Fields = append(card.Fields, kv("Reclaimable Pods", fmt.Sprint(n)))
		}
		if bkMap(obj, "status", "admission") != nil {
			card.Fields = append(card.Fields, kv("Resources at Reservation", kqResources(bkMap(given, "resourceUsage"))))
		} else {
			card.Fields = append(card.Fields, kv("Evaluated Requests", kqResources(bkMap(kqNamed(list(obj, "status", "resourceRequests"), name), "resources"))))
		}
		s.Cards = append(s.Cards, card)
	}
	if len(sets) == 0 {
		s.Lines = []string{"No PodSets declared"}
	}
	return s
}

type kqAttempt struct{ podSet, flavor, resource, label, text string }

var kqAttemptForms = []struct {
	label            string
	re               *regexp.Regexp
	flavor, resource int
}{
	{"Not enough unused quota", regexp.MustCompile(`^insufficient unused quota for (\S+) in flavor (\S+), \S+ more needed$`), 2, 1},
	{"Over maximum capacity", regexp.MustCompile(`^insufficient quota for (\S+) in flavor (\S+), (?:previously considered podsets requests \(\S+\) \+ current podset request \(\S+\) > maximum capacity \(\S+\)|request > maximum capacity \(\S+ > \S+\))$`), 2, 1},
	{"Untolerated taint", regexp.MustCompile(`^untolerated taint .+ in flavor (\S+)$`), 1, 0},
	{"Node affinity mismatch", regexp.MustCompile(`^flavor (\S+) doesn't match node affinity$`), 1, 0},
	{"Flavor not found", regexp.MustCompile(`^flavor (\S+) not found$`), 1, 0},
	{"Resource not in ClusterQueue", regexp.MustCompile(`^resource (\S+) unavailable in ClusterQueue$`), 0, 1},
	{"Skipped by annotation", regexp.MustCompile(`^skipping flavor (\S+) due to WorkloadAllowedResourceFlavorAnnotation annotation$`), 1, 0},
	{"Held by original Workload", regexp.MustCompile(`^could not assign (\S+) flavor since the original workload is assigned: \S+$`), 1, 0},
}

// kqReasonStart is where a new reason begins; a comma alone can be inside one.
var kqReasonStart = regexp.MustCompile(`, (?:insufficient (?:unused )?quota for |untolerated taint |flavor \S+ (?:doesn't match node affinity|not found)|resource \S+ unavailable in ClusterQueue|skipping flavor |could not assign )`)

// kqAttempts reads the reasons per flavor out of Kueue's message, or nothing
// when any part of it is not one this knows: it is then shown as written.
func kqAttempts(message string) []kqAttempt {
	rest, ok := strings.CutPrefix(message, kqFlavorStart)
	if !ok {
		return nil
	}
	var out []kqAttempt
	for part := range strings.SplitSeq(rest, "; "+kqFlavorStart) {
		podSet, told, ok := strings.Cut(part, ": ")
		if !ok || podSet == "" {
			return nil
		}
		at := 0
		var reasons []string
		for _, m := range kqReasonStart.FindAllStringIndex(told, -1) {
			reasons = append(reasons, told[at:m[0]])
			at = m[0] + len(", ")
		}
		for _, reason := range append(reasons, told[at:]) {
			x := kqAttempt{podSet: podSet, text: reason}
			for _, f := range kqAttemptForms {
				m := f.re.FindStringSubmatch(reason)
				if m == nil {
					continue
				}
				x.label = f.label
				if f.flavor > 0 {
					x.flavor = m[f.flavor]
				}
				if f.resource > 0 {
					x.resource = m[f.resource]
				}
				break
			}
			if x.label == "" {
				return nil
			}
			out = append(out, x)
		}
	}
	return out
}

func kqFlavorReasons(obj map[string]any) []Section {
	quota := conditionOf(obj, "QuotaReserved")
	message := str(quota, "message")
	if str(quota, "status") != "False" || !strings.HasPrefix(message, kqFlavorStart) {
		return nil
	}
	s := Section{Title: "Reasons Reported per Flavor",
		Note: "From the controller-reported message on QuotaReserved. Kueue lists the reasons alphabetically, not in the order it tried flavors, and may not report every flavor."}
	if kqStale(quota, obj) {
		s.Lines = append(s.Lines, fmt.Sprintf("Reported for generation %d (now %d); the Workload has changed since.", n64(quota, "observedGeneration"), kqGeneration(obj)))
	}
	attempts := kqAttempts(message)
	if attempts == nil {
		s.Lines = append(s.Lines, message)
		return []Section{s}
	}
	at := map[[2]string]int{}
	for _, x := range attempts {
		key := [2]string{x.podSet, x.flavor}
		i, ok := at[key]
		if !ok {
			i = len(s.Cards)
			at[key] = i
			card := Card{Title: firstNonEmpty(x.flavor, "No flavor named"), Sub: "PodSet " + x.podSet}
			if x.flavor != "" {
				card.Ref = &Ref{Kind: "ResourceFlavor", Group: kqGroup, Name: x.flavor}
			}
			s.Cards = append(s.Cards, card)
		}
		s.Cards[i].Lines = append(s.Cards[i].Lines, strings.TrimSpace(x.resource+" "+x.label)+": "+x.text)
	}
	return []Section{s}
}

// --- Admission checks and provisioning requests ---

func kqCheckSections(obj map[string]any, _ time.Time) []Section {
	active := conditionOf(obj, "Active")
	text, tone := kqCheckStatus(obj)
	s := factSection("Check Controller", toned("Reported State", text, tone), kv("Controller", firstNonEmpty(str(obj, "spec", "controllerName"), "Not specified")), kv("Reason", str(active, "reason")))
	if m := str(active, "message"); m != "" {
		s.Lines = append(s.Lines, m)
	}
	s.Lines = append(s.Lines, "Active means the controller is ready to evaluate checks. Each Workload reports its own Pending, Ready, Retry or Rejected result.")
	if active == nil {
		s.Lines = append(s.Lines, "Controller readiness has not been reported.")
	}
	if text == "Stale" {
		s.Lines = append(s.Lines, "Reported readiness describes an earlier generation.")
	}
	out := []Section{s}
	if params := bkMap(obj, "spec", "parameters"); params != nil {
		kind, group, name := str(params, "kind"), str(params, "apiGroup"), str(params, "name")
		target := kv("Name", name)
		if group == kqGroup && kind == "ProvisioningRequestConfig" {
			target = refFact("Name", kind, group, "", name)
		}
		out = append(out, factSection("Check Configuration", kv("Kind", kind), kv("API Group", group), target))
	}
	if n := val(obj, "spec", "retryDelayMinutes"); n != "" && str(obj, "apiVersion") == kqGroup+"/v1beta1" {
		out = append(out, factSection("Retry", kv("Retry Delay (deprecated)", n+" minutes")))
	}
	return append(out, bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		if str(c, "type") == "Active" && !kqStale(c, obj) {
			return map[string]Tone{"True": ToneHealthy, "False": ToneDegraded}[str(c, "status")], true
		}
		return ToneNeutral, true
	})...)
}

func kqProvisioningConditionTone(c map[string]any) Tone {
	state := str(c, "status")
	if state != "True" && state != "False" {
		return ToneNeutral
	}
	switch str(c, "type") {
	case "Failed", "CapacityRevoked":
		return cond(state == "True", ToneUnhealthy, ToneHealthy)
	case "Accepted", "Provisioned":
		return cond(state == "True", ToneHealthy, ToneNeutral)
	}
	return ToneNeutral
}

func kqProvisioningSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	c, ns := kqProvisioningCondition(obj), str(obj, "metadata", "namespace")
	if kqStale(c, obj) {
		out = append(out, alertSection(ToneNeutral, kqEarlier, "Inspect the conditions before treating this outcome as current."))
	}
	text, tone := kqProvisioningStatus(obj)
	s := factSection("Provisioning", toned("Reported State", text, tone), kv("Provisioning Class", firstNonEmpty(str(obj, "spec", "provisioningClassName"), "Not specified")), kv("Reason", str(c, "reason")))
	for _, o := range list(obj, "metadata", "ownerReferences") {
		if v := str(o, "apiVersion"); o["controller"] == true && str(o, "kind") == "Workload" && (v == kqGroup+"/v1beta1" || v == kqGroup+"/v1beta2") {
			s.Fields = append(s.Fields, refFact("Owner Workload", "Workload", kqGroup, ns, str(o, "name")))
			break
		}
	}
	if m := kqProvisioningMessage(obj); m != "" {
		s.Lines = append(s.Lines, m)
	}
	if c == nil {
		s.Lines = append(s.Lines, "No provisioning outcome has been reported. Inspect any conditions below.")
	}
	s.Lines = append(s.Lines, "Controller-reported provisioning outcome, not a live check of Nodes or running Pods. Accepted means the request was picked up; Provisioned does not mean the Workload is running.")
	if str(c, "type") == "BookingExpired" {
		s.Lines = append(s.Lines, "The capacity booking expired. This alone does not establish a Workload failure; inspect its admission and execution state.")
	}
	out = append(out, s)
	out = append(out, bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		return cond(kqStale(c, obj), ToneNeutral, kqProvisioningConditionTone(c)), true
	})...)

	sets := list(obj, "spec", "podSets")
	pods := Section{Title: fmt.Sprintf("Requested Pod Sets (%d)", len(sets)), Note: "Requested Pod counts and templates, not observed Pods or allocated devices."}
	for _, set := range sets {
		tmpl := refFact("Pod Template", "PodTemplate", "", ns, str(set, "podTemplateRef", "name"))
		if tmpl.Value == "" {
			tmpl.Value = "Not specified"
		}
		pods.Cards = append(pods.Cards, Card{Fields: []Field{tmpl, kv("Requested Pods", firstNonEmpty(val(set, "count"), "Not specified"))}})
	}
	if len(sets) == 0 {
		pods.Lines = []string{"No PodSets declared."}
	}
	out = append(out, pods)
	for _, m := range []struct {
		title string
		of    map[string]any
	}{{"Provider Parameters", bkMap(obj, "spec", "parameters")}, {"Provider Details", bkMap(obj, "status", "provisioningClassDetails")}} {
		x := Section{Title: m.title}
		for _, k := range slices.Sorted(maps.Keys(m.of)) {
			x.Fields = append(x.Fields, kv(k, val(m.of, k)))
		}
		if len(x.Fields) > 0 {
			out = append(out, x)
		}
	}
	return out
}
