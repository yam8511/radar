package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	knativeServing    = "serving.knative.dev"
	knativeEventing   = "eventing.knative.dev"
	knativeMessaging  = "messaging.knative.dev"
	knativeFlows      = "flows.knative.dev"
	knativeSources    = "sources.knative.dev"
	knativeNetworking = "networking.internal.knative.dev"
)

var knativeKinds = map[string]kindView{
	knativeServing + "/services":       {status: knativeStatus, cells: knativeServiceCells, sections: knativeServiceSections},
	knativeServing + "/revisions":      {status: knativeRevisionStatus, cells: knativeRevisionCells, sections: knativeRevisionSections},
	knativeServing + "/routes":         {status: knativeStatus, cells: knativeRouteCells, sections: knativeRouteSections},
	knativeServing + "/configurations": {status: knativeStatus, cells: knativeConfigurationCells, sections: knativeConfigurationSections},
	knativeServing + "/domainmappings": {status: knativeStatus, cells: knativeURLCells, sections: knativeDomainSections},

	knativeEventing + "/brokers":    {status: knativeStatus, cells: knativeAddressCells, sections: knativeBrokerSections},
	knativeEventing + "/triggers":   {status: knativeStatus, cells: knativeTriggerCells, sections: knativeTriggerSections},
	knativeEventing + "/eventtypes": {cells: knativeEventTypeCells, sections: knativeEventTypeSections},

	knativeMessaging + "/channels":         {status: knativeStatus, cells: knativeAddressCells, sections: knativeChannelSections("Channel")},
	knativeMessaging + "/inmemorychannels": {status: knativeStatus, cells: knativeAddressCells, sections: knativeChannelSections("InMemoryChannel")},
	knativeMessaging + "/subscriptions":    {status: knativeStatus, cells: knativeSubscriptionCells, sections: knativeSubscriptionSections},

	knativeFlows + "/sequences": {status: knativeStatus, cells: knativeFlowCells, sections: knativeSequenceSections},
	knativeFlows + "/parallels": {status: knativeStatus, cells: knativeFlowCells, sections: knativeParallelSections},

	knativeSources + "/pingsources":      {status: knativeStatus, cells: knativeSourceCells, sections: knativePingSections},
	knativeSources + "/apiserversources": {status: knativeStatus, cells: knativeSourceCells, sections: knativeAPIServerSections},
	knativeSources + "/containersources": {status: knativeStatus, cells: knativeSourceCells, sections: knativeContainerSections},
	knativeSources + "/sinkbindings":     {status: knativeStatus, cells: knativeSourceCells, sections: knativeSinkBindingSections},

	knativeNetworking + "/ingresses":          {status: knativeStatus, cells: knativeIngressCells, sections: knativeIngressSections},
	knativeNetworking + "/certificates":       {status: knativeStatus, cells: knativeCertificateCells, sections: knativeCertificateSections},
	knativeNetworking + "/serverlessservices": {status: knativeStatus, cells: knativeServerlessCells, sections: knativeServerlessSections},
}

func knativeStatus(obj map[string]any) (string, Tone) {
	ready := conditionOf(obj, "Ready")
	switch str(ready, "status") {
	case "True":
		return "Ready", ToneHealthy
	case "False":
		return firstNonEmpty(str(ready, "reason"), "Not Ready"), ToneUnhealthy
	case "Unknown":
		return firstNonEmpty(str(ready, "reason"), "Reconciling"), ToneDegraded
	}
	return "Unknown", ToneNeutral
}

// knativeRevisionStatus tells a revision scaled to zero, which is how Knative
// saves resources, from one that stopped for another reason.
func knativeRevisionStatus(obj map[string]any) (string, Tone) {
	active := conditionOf(obj, "Active")
	if condition(obj, "Ready") == "True" {
		switch str(active, "status") {
		case "False":
			reason := str(active, "reason")
			if reason == "NoTraffic" {
				return "Scaled to Zero", ToneHealthy
			}
			return firstNonEmpty(reason, "Inactive"), ToneDegraded
		case "Unknown":
			return "Activating", ToneHealthy
		}
	}
	return knativeStatus(obj)
}

// knativeOverview is the banner and the first section every Knative kind has.
func knativeOverview(obj map[string]any, kind string, fields ...Field) []Section {
	var out []Section
	text, tone := cond(kind == "Revision", knativeRevisionStatus, knativeStatus)(obj)
	if tone == ToneUnhealthy {
		out = append(out, alertSection(ToneUnhealthy, kind+" Not Ready",
			firstNonEmpty(str(conditionOf(obj, "Ready"), "message"), "This "+kind+" is not in a ready state.")))
	}
	return append(out, factSection("Overview", append([]Field{toned("Status", text, tone)}, fields...)...))
}

// knativeRef links to a reference only when it says which API it means: the
// kind alone does not, with Knative's own Service beside the core one.
func knativeRef(label string, ref map[string]any, ns string) Field {
	plain := kv(label, firstNonEmpty(str(ref, "name"), "-"))
	group, _ := ref["group"].(string)
	if version := str(ref, "apiVersion"); version != "" {
		parts := strings.Split(version, "/")
		if len(parts) > 2 || parts[0] == "" || parts[len(parts)-1] == "" {
			return plain
		}
		seen := cond(len(parts) == 2, parts[0], "")
		if group != "" && group != seen {
			return plain
		}
		group = seen
	} else if group == "" {
		return plain
	}
	kind, name := str(ref, "kind"), str(ref, "name")
	if kind == "" || name == "" {
		return plain
	}
	f := refFact(label, kind, group, firstNonEmpty(str(ref, "namespace"), ns), name)
	f.Value = kind + "/" + name
	return f
}

// knativeDestination is a reference or an address, "-" for neither.
func knativeDestination(label string, d map[string]any, ns string) Field {
	if ref := netMap(d, "ref"); ref != nil {
		return knativeRef(label, ref, ns)
	}
	return kv(label, firstNonEmpty(str(d, "uri"), "-"))
}

func knativeRefText(ref map[string]any) string {
	if ref == nil {
		return ""
	}
	return str(ref, "kind") + "/" + str(ref, "name")
}

func knativeDestinationText(obj map[string]any, key string) string {
	if ref := netMap(obj, "spec", key, "ref"); ref != nil {
		return knativeRefText(ref)
	}
	return str(obj, "spec", key, "uri")
}

func knativeText(s string) listCell { return plainCell(s).tipped(s) }

func knativeConcurrency(v any) string {
	if s := jsonText(v); s != "0" {
		return s
	}
	return "Unlimited"
}

func knativeSeconds(v any) string {
	s := jsonText(v)
	return cond(s == "", "", s+"s")
}

func knativeRevisionRef(label, name, ns string) Field {
	if name == "" {
		return kv(label, "-")
	}
	return refFact(label, "Revision", knativeServing, ns, name)
}

func knativeContainers(containers []map[string]any, full bool) []Card {
	var out []Card
	for _, c := range containers {
		card := Card{Title: firstNonEmpty(str(c, "name"), "container")}
		var ports []string
		for _, p := range list(c, "ports") {
			ports = append(ports, netJoin(": ", str(p, "name"), val(p, "containerPort")+"/"+firstNonEmpty(str(p, "protocol"), "TCP")))
		}
		fields := []Field{{Label: "Image", Value: str(c, "image"), Mono: true}, kv("Ports", strings.Join(ports, ", "))}
		if full {
			fields = append(fields, kv("Requests", strings.Join(pairs(strMap(c, "resources", "requests")), ", ")),
				kv("Limits", strings.Join(pairs(strMap(c, "resources", "limits")), ", ")))
			if n := netLen(c, "env"); n > 0 {
				fields = append(fields, kv("Env", plural(n, "variable", "variables")))
			}
		}
		card.Fields = nonEmpty(fields...)
		out = append(out, card)
	}
	return out
}

// --- Serving ---

func knativeTraffic(obj map[string]any, path ...string) string {
	var out []string
	for _, t := range list(obj, path...) {
		share := val(t, "percent")
		out = append(out, netJoin(" → ", cond(share != "", share+"%", ""),
			firstNonEmpty(str(t, "revisionName"), cond(t["latestRevision"] == true, "(latest)", ""))))
	}
	return strings.Join(out, ", ")
}

// knativeTargets are where traffic goes, with each one's share and tag.
func knativeTargets(targets []map[string]any, ns string) []Card {
	var out []Card
	for _, t := range targets {
		card := Card{Badge: firstNonEmpty(val(t, "percent"), "0") + "%"}
		if name := str(t, "revisionName"); name != "" {
			card.Title, card.Ref = name, &Ref{Kind: "Revision", Group: knativeServing, Namespace: ns, Name: name}
		} else {
			card.Title = firstNonEmpty(str(t, "configurationName"), cond(t["latestRevision"] == true, "@latest", "-"))
		}
		if tag := str(t, "tag"); tag != "" {
			card.Sub = "tag: " + tag
		}
		card.Fields = nonEmpty(kv("URL", str(t, "url")))
		out = append(out, card)
	}
	return out
}

func knativeServiceCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["url"] = knativeText(str(obj, "status", "url"))
	r.cells["latestRevision"] = knativeText(str(obj, "status", "latestReadyRevisionName"))
	r.cells["traffic"] = knativeText(knativeTraffic(obj, "status", "traffic"))
}

func knativeServiceSections(obj map[string]any, _ time.Time) []Section {
	ns, tmpl := netNS(obj), netMap(obj, "spec", "template", "spec")
	notes := strMap(obj, "spec", "template", "metadata", "annotations")
	traffic := list(obj, "status", "traffic")
	return append(knativeOverview(obj, "Service", kv("URL", str(obj, "status", "url")),
		knativeRevisionRef("Latest Ready", str(obj, "status", "latestReadyRevisionName"), ns),
		knativeRevisionRef("Latest Created", str(obj, "status", "latestCreatedRevisionName"), ns),
		kv("Generation", val(obj, "metadata", "generation"))),
		factSection("Scaling & Configuration", kv("Min Scale", notes["autoscaling.knative.dev/minScale"]), kv("Max Scale", notes["autoscaling.knative.dev/maxScale"]),
			kv("Concurrency", knativeConcurrency(tmpl["containerConcurrency"])), kv("Timeout", knativeSeconds(tmpl["timeoutSeconds"]))),
		Section{Title: fmt.Sprintf("Traffic (%d targets)", len(traffic)), Cards: knativeTargets(traffic, ns)},
		Section{Title: "Template", Cards: knativeContainers(list(tmpl, "containers"), false)})
}

func knativeRevisionCells(obj map[string]any, r *Row, _ time.Time) {
	containers := list(obj, "spec", "containers")
	if len(containers) == 0 {
		containers = list(obj, "spec", "template", "spec", "containers")
	}
	image := ""
	if len(containers) > 0 {
		image = str(containers[0], "image")
	}
	state := strMap(obj, "metadata", "labels")["serving.knative.dev/routingState"]
	r.cells[colStatus] = badgeCell(knativeRevisionStatus(obj))
	switch state {
	case "active":
		r.cells["routing"] = inked("Active", inkGood)
	case "reserve":
		r.cells["routing"] = inked("Reserve", inkDim)
	default:
		r.cells["routing"] = plainCell(state)
	}
	r.cells["image"] = knativeText(image)
	r.cells["concurrency"] = plainCell(knativeConcurrency(dig(obj, "spec", "containerConcurrency")))
}

func knativeRevisionSections(obj map[string]any, _ time.Time) []Section {
	containers := list(obj, "spec", "containers")
	image, digest, replicas := "", "", ""
	if len(containers) > 0 {
		image = str(containers[0], "image")
	}
	if cs := list(obj, "status", "containerStatuses"); len(cs) > 0 {
		digest = str(cs[0], "imageDigest")
	}
	if dig(obj, "status", "actualReplicas") != nil || dig(obj, "status", "desiredReplicas") != nil {
		replicas = fmt.Sprintf("%d / %d", n64(obj, "status", "actualReplicas"), n64(obj, "status", "desiredReplicas"))
	}
	state := strMap(obj, "metadata", "labels")["serving.knative.dev/routingState"]
	return append(knativeOverview(obj, "Revision", Field{Label: "Image", Value: image, Mono: true}, Field{Label: "Image Digest", Value: digest, Mono: true},
		toned("Routing", state, cond(state == "active", ToneHealthy, ToneNeutral)), kv("Replicas", replicas),
		kv("Concurrency", knativeConcurrency(dig(obj, "spec", "containerConcurrency"))), kv("Timeout", knativeSeconds(dig(obj, "spec", "timeoutSeconds"))),
		kv("Service Account", str(obj, "spec", "serviceAccountName"))),
		Section{Title: fmt.Sprintf("Containers (%d)", len(containers)), Cards: knativeContainers(containers, true)})
}

func knativeURLCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["url"] = knativeText(str(obj, "status", "url"))
}

func knativeRouteCells(obj map[string]any, r *Row, now time.Time) {
	knativeURLCells(obj, r, now)
	r.cells["traffic"] = knativeText(knativeTraffic(obj, "spec", "traffic"))
}

func knativeRouteSections(obj map[string]any, _ time.Time) []Section {
	traffic := list(obj, "status", "traffic")
	if dig(obj, "status", "traffic") == nil {
		traffic = list(obj, "spec", "traffic")
	}
	return append(knativeOverview(obj, "Route", kv("URL", firstNonEmpty(str(obj, "status", "url"), str(obj, "status", "address", "url")))),
		Section{Title: fmt.Sprintf("Traffic Targets (%d)", len(traffic)), Cards: knativeTargets(traffic, netNS(obj))})
}

func knativeConfigurationCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["latestCreated"] = knativeText(str(obj, "status", "latestCreatedRevisionName"))
	r.cells["latestReady"] = knativeText(str(obj, "status", "latestReadyRevisionName"))
}

func knativeConfigurationSections(obj map[string]any, _ time.Time) []Section {
	ns := netNS(obj)
	return append(knativeOverview(obj, "Configuration",
		knativeRevisionRef("Latest Created", str(obj, "status", "latestCreatedRevisionName"), ns),
		knativeRevisionRef("Latest Ready", str(obj, "status", "latestReadyRevisionName"), ns)),
		Section{Title: "Template", Cards: knativeContainers(list(obj, "spec", "template", "spec", "containers"), false)})
}

func knativeDomainSections(obj map[string]any, _ time.Time) []Section {
	target := Field{Label: "Target"}
	if ref := netMap(obj, "spec", "ref"); ref != nil {
		target = knativeRef("Target", ref, netNS(obj))
	}
	return knativeOverview(obj, "DomainMapping", kv("URL", str(obj, "status", "url")), target,
		kv("TLS Secret", str(obj, "spec", "tls", "secretName")))
}

// --- Eventing and messaging ---

func knativeAddressCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["address"] = knativeText(str(obj, "status", "address", "url"))
}

func knativeBrokerSections(obj map[string]any, _ time.Time) []Section {
	delivery := netMap(obj, "spec", "delivery")
	dead := Field{Label: "Dead Letter"}
	if ref := netMap(delivery, "deadLetterSink", "ref"); ref != nil {
		dead = knativeRef("Dead Letter", ref, netNS(obj))
	}
	return append(knativeOverview(obj, "Broker", kv("Address", str(obj, "status", "address", "url")),
		kv("Class", strMap(obj, "metadata", "annotations")["eventing.knative.dev/broker.class"]),
		kv("Config", knativeRefText(netMap(obj, "spec", "config")))),
		factSection("Delivery", dead, kv("Dead Letter URI", str(delivery, "deadLetterSink", "uri")), kv("Retry", val(delivery, "retry")),
			kv("Backoff Policy", str(delivery, "backoffPolicy")), kv("Backoff Delay", str(delivery, "backoffDelay"))))
}

func knativeTriggerCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["broker"] = plainCell(str(obj, "spec", "broker"))
	r.cells["subscriber"] = knativeText(knativeDestinationText(obj, "subscriber"))
	r.cells["filter"] = knativeText(strings.Join(pairs(strMap(obj, "spec", "filter", "attributes")), ", "))
}

func knativeTriggerSections(obj map[string]any, _ time.Time) []Section {
	ns := netNS(obj)
	broker := refFact("Broker", "Broker", knativeEventing, ns, firstNonEmpty(str(obj, "spec", "broker"), "default"))
	if ref := netMap(obj, "spec", "brokerRef"); ref != nil {
		broker = kv("Broker", firstNonEmpty(str(ref, "name"), "-"))
		if at := str(ref, "namespace"); at != "" && str(ref, "name") != "" {
			broker = refFact("Broker", "Broker", knativeEventing, at, str(ref, "name"))
		}
	}
	filters := pairs(strMap(obj, "spec", "filter", "attributes"))
	return append(knativeOverview(obj, "Trigger", broker, knativeDestination("Subscriber", netMap(obj, "spec", "subscriber"), ns)),
		Section{Title: fmt.Sprintf("Filter (%d attributes)", len(filters)), Tags: filters})
}

func knativeEventTypeCells(obj map[string]any, r *Row, _ time.Time) {
	broker := str(obj, "spec", "broker")
	r.cells["type"] = knativeText(str(obj, "spec", "type"))
	r.cells["source"] = knativeText(str(obj, "spec", "source"))
	r.cells["reference"] = knativeText(firstNonEmpty(knativeRefText(netMap(obj, "spec", "reference")), cond(broker != "", "Broker/"+broker, "")))
}

func knativeEventTypeSections(obj map[string]any, _ time.Time) []Section {
	return []Section{factSection("Overview", kv("Type", str(obj, "spec", "type")), kv("Source", str(obj, "spec", "source")),
		kv("Schema", str(obj, "spec", "schema")), kv("Description", str(obj, "spec", "description")),
		kv("Broker", firstNonEmpty(str(obj, "spec", "reference", "name"), str(obj, "spec", "broker"))))}
}

func knativeChannelSections(kind string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		var subs []Card
		for i, s := range list(obj, "status", "subscribers") {
			card := Card{Title: firstNonEmpty(str(s, "subscriberURI"), str(s, "subscriberUri"), str(s, "replyURI"), str(s, "replyUri"), fmt.Sprintf("Subscriber %d", i+1))}
			switch str(s, "ready") {
			case "True":
				card.Badge, card.Tone = "ready", ToneHealthy
			case "False":
				card.Badge, card.Tone = "not ready", ToneUnhealthy
			}
			subs = append(subs, card)
		}
		return append(knativeOverview(obj, kind, kv("Address", str(obj, "status", "address", "url"))),
			Section{Title: fmt.Sprintf("Subscribers (%d)", len(subs)), Cards: subs})
	}
}

func knativeSubscriptionCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["channel"] = knativeText(knativeRefText(netMap(obj, "spec", "channel")))
	r.cells["subscriber"] = knativeText(knativeDestinationText(obj, "subscriber"))
}

func knativeSubscriptionSections(obj map[string]any, _ time.Time) []Section {
	ns, spec := netNS(obj), netMap(obj, "spec")
	channel, reply := Field{Label: "Channel"}, Field{Label: "Reply"}
	if ref := netMap(spec, "channel"); ref != nil {
		channel = knativeRef("Channel", ref, ns)
	}
	if to := netMap(spec, "reply"); netMap(to, "ref") != nil || str(to, "uri") != "" {
		reply = knativeDestination("Reply", to, ns)
	}
	out := knativeOverview(obj, "Subscription", channel, knativeDestination("Subscriber", netMap(spec, "subscriber"), ns), reply)
	if dead := netMap(spec, "delivery", "deadLetterSink"); dead != nil {
		sink := Field{Label: "Sink"}
		if ref := netMap(dead, "ref"); ref != nil {
			sink = knativeRef("Sink", ref, ns)
		}
		out = append(out, factSection("Dead Letter", sink, kv("URI", str(dead, "uri")),
			kv("Retry", val(spec, "delivery", "retry")), kv("Backoff Policy", str(spec, "delivery", "backoffPolicy"))))
	}
	return out
}

// --- Flows ---

func knativeFlowCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["steps"] = numCell(int64(netLen(obj, "spec", "steps")))
	r.cells["branches"] = numCell(int64(netLen(obj, "spec", "branches")))
}

func knativeReply(from map[string]any, ns string) Field {
	if to := netMap(from, "reply"); to != nil {
		return knativeDestination("Reply", to, ns)
	}
	return Field{Label: "Reply"}
}

func knativeSequenceSections(obj map[string]any, _ time.Time) []Section {
	ns, steps := netNS(obj), list(obj, "spec", "steps")
	s := Section{Title: fmt.Sprintf("Steps (%d)", len(steps))}
	for i, step := range steps {
		s.Fields = append(s.Fields, knativeDestination(fmt.Sprintf("#%d", i+1), step, ns))
	}
	return append(knativeOverview(obj, "Sequence", kv("Steps", fmt.Sprint(len(steps))), knativeReply(netMap(obj, "spec"), ns)), s)
}

func knativeParallelSections(obj map[string]any, _ time.Time) []Section {
	ns, branches := netNS(obj), list(obj, "spec", "branches")
	var cards []Card
	for i, b := range branches {
		filter := Field{Label: "Filter"}
		if f := netMap(b, "filter"); f != nil {
			filter = knativeDestination("Filter", f, ns)
		}
		cards = append(cards, Card{Title: fmt.Sprintf("Branch %d", i+1),
			Fields: nonEmpty(filter, knativeDestination("Subscriber", netMap(b, "subscriber"), ns), knativeReply(b, ns))})
	}
	return append(knativeOverview(obj, "Parallel", kv("Branches", fmt.Sprint(len(branches))), knativeReply(netMap(obj, "spec"), ns)),
		Section{Title: fmt.Sprintf("Branches (%d)", len(cards)), Cards: cards})
}

// --- Sources ---

func knativeCut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}

func knativeSourceCells(obj map[string]any, r *Row, _ time.Time) {
	subject := netMap(obj, "spec", "subject")
	who := str(subject, "kind")
	if name := str(subject, "name"); name != "" {
		who += "/" + name
	} else if labels := pairs(strMap(subject, "selector", "matchLabels")); len(labels) > 0 {
		who += " (" + strings.Join(labels, ", ") + ")"
	}
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["sink"] = knativeText(knativeDestinationText(obj, "sink"))
	r.cells["schedule"] = plainCell(str(obj, "spec", "schedule"))
	r.cells["data"] = plainCell(knativeCut(str(obj, "spec", "data"), 50)).tipped(str(obj, "spec", "data"))
	r.cells["subject"] = knativeText(who)
}

func knativeSink(obj map[string]any) Field {
	sink := netMap(obj, "spec", "sink")
	if netMap(sink, "ref") == nil && str(sink, "uri") != "" {
		return kv("Sink URI", str(sink, "uri"))
	}
	return knativeDestination("Sink", sink, netNS(obj))
}

func knativePingSections(obj map[string]any, _ time.Time) []Section {
	return knativeOverview(obj, "PingSource", kv("Schedule", str(obj, "spec", "schedule")), kv("Timezone", str(obj, "spec", "timezone")),
		kv("Content Type", str(obj, "spec", "contentType")), kv("Data", knativeCut(str(obj, "spec", "data"), 200)), knativeSink(obj))
}

func knativeSelector(sel map[string]any) string {
	if m := netMap(sel, "matchLabels"); m != nil {
		sel = m
	}
	b, err := json.Marshal(sel)
	if err != nil || len(sel) == 0 {
		return ""
	}
	return string(b)
}

func knativeAPIServerSections(obj map[string]any, _ time.Time) []Section {
	resources := list(obj, "spec", "resources")
	s := Section{Title: fmt.Sprintf("Watched Resources (%d)", len(resources))}
	for _, r := range resources {
		sel, _ := r["selector"].(string)
		sel = firstNonEmpty(sel, knativeSelector(netMap(r, "selector")))
		s.Lines = append(s.Lines, netJoin("  ", str(r, "apiVersion")+"/"+str(r, "kind"), cond(sel != "", "selector: "+sel, "")))
	}
	return append(knativeOverview(obj, "ApiServerSource", kv("Mode", firstNonEmpty(str(obj, "spec", "mode"), str(obj, "spec", "eventMode"))),
		kv("Service Account", str(obj, "spec", "serviceAccountName")), knativeSink(obj)), s)
}

func knativeContainerSections(obj map[string]any, _ time.Time) []Section {
	containers := list(obj, "spec", "template", "spec", "containers")
	cards := knativeContainers(containers, false)
	for i, c := range containers {
		cards[i].Fields = nonEmpty(Field{Label: "Image", Value: str(c, "image"), Mono: true})
		if args := texts(c, "args"); len(args) > 0 {
			cards[i].Code = "$ " + strings.Join(args, " ")
		}
	}
	return append(knativeOverview(obj, "ContainerSource", knativeSink(obj)), Section{Title: fmt.Sprintf("Containers (%d)", len(cards)), Cards: cards})
}

func knativeSinkBindingSections(obj map[string]any, _ time.Time) []Section {
	subject := netMap(obj, "spec", "subject")
	named := Field{Label: "Subject"}
	if str(subject, "name") != "" {
		named = knativeRef("Subject", subject, netNS(obj))
	}
	return knativeOverview(obj, "SinkBinding", kv("Subject Kind", str(subject, "kind")), kv("Subject API", str(subject, "apiVersion")), named,
		Field{Label: "Selector", Value: knativeSelector(netMap(subject, "selector")), Mono: true}, knativeSink(obj))
}

// --- Networking ---

func knativeIngressClass(obj map[string]any) string {
	return strMap(obj, "metadata", "annotations")["networking.knative.dev/ingress.class"]
}

func knativeIngressCells(obj map[string]any, r *Row, _ time.Time) {
	class, _, _ := strings.Cut(knativeIngressClass(obj), ".")
	rules := list(obj, "spec", "rules")
	var hosts []string
	visibility := ""
	for i, rule := range rules {
		hosts = append(hosts, texts(rule, "hosts")...)
		if i == 0 {
			visibility = str(rule, "visibility")
		}
	}
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["ingressClass"] = plainCell(class).tipped(knativeIngressClass(obj))
	r.cells["hosts"] = knativeText(strings.Join(netUnique(hosts), ", "))
	r.cells["visibility"] = plainCell(visibility)
}

func knativeIngressSections(obj map[string]any, _ time.Time) []Section {
	var cards []Card
	for _, rule := range list(obj, "spec", "rules") {
		card := Card{Title: strings.Join(texts(rule, "hosts"), ", "), Badge: str(rule, "visibility")}
		for _, p := range list(rule, "http", "paths") {
			var to []string
			for _, s := range list(p, "splits") {
				share := val(s, "percent")
				to = append(to, str(s, "serviceName")+":"+val(s, "servicePort")+cond(share != "", " ("+share+"%)", ""))
			}
			card.Fields = append(card.Fields, kv(firstNonEmpty(str(p, "path"), "/"), firstNonEmpty(strings.Join(to, ", "), "-")))
		}
		cards = append(cards, card)
	}
	return append(knativeOverview(obj, "Ingress", kv("Ingress Class", knativeIngressClass(obj)), kv("HTTP", str(obj, "spec", "httpOption"))),
		Section{Title: fmt.Sprintf("Rules (%d)", len(cards)), Cards: cards})
}

func knativeCertificateCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["dnsNames"] = knativeText(strings.Join(texts(obj, "spec", "dnsNames"), ", "))
	r.cells["secretName"] = knativeText(str(obj, "spec", "secretName"))
	days, ok := certDays(obj, now)
	if !ok {
		r.cells["expires"] = plainCell("")
		return
	}
	tone := cond(days < 7, ToneUnhealthy, cond(days < 30, ToneDegraded, ToneHealthy))
	r.cells["expires"] = badgeCell(cond(days < 0, fmt.Sprintf("Expired %dd ago", -days), fmt.Sprintf("%dd", days)), tone).sortNum(float64(days))
}

func knativeCertificateSections(obj map[string]any, _ time.Time) []Section {
	secret := str(obj, "spec", "secretName")
	if ch := list(obj, "status", "http01Challenges"); secret == "" && len(ch) > 0 {
		secret = str(ch[0], "secretName")
	}
	names := texts(obj, "spec", "dnsNames")
	return append(knativeOverview(obj, "Certificate", kv("Secret Name", secret), kv("Domain", str(obj, "spec", "domain"))),
		Section{Title: fmt.Sprintf("DNS Names (%d)", len(names)), Tags: names})
}

func knativeServerlessCells(obj map[string]any, r *Row, _ time.Time) {
	mode := str(obj, "spec", "mode")
	r.cells[colStatus] = badgeCell(knativeStatus(obj))
	r.cells["mode"] = cond(mode == "", plainCell(""), badgeCell(mode, cond(mode == "Proxy", ToneDegraded, ToneHealthy)))
}

func knativeServerlessSections(obj map[string]any, _ time.Time) []Section {
	target := Field{Label: "Target"}
	if ref := netMap(obj, "spec", "objectRef"); ref != nil {
		target = knativeRef("Target", ref, netNS(obj))
	}
	return knativeOverview(obj, "ServerlessService", toned("Mode", str(obj, "spec", "mode"), ToneNeutral), kv("Activators", val(obj, "spec", "numActivators")),
		kv("Protocol", str(obj, "spec", "protocolType")), target, kv("Public Service", str(obj, "status", "serviceName")),
		kv("Private Service", str(obj, "status", "privateServiceName")))
}
