package nativeui

import (
	"fmt"
	"strings"
	"time"
)

var prometheusKinds = map[string]kindView{
	"monitoring.coreos.com/servicemonitors": {status: promOpStatus, cells: promOpMonitorCells, sections: promOpMonitorSections},
	"monitoring.coreos.com/podmonitors":     {status: promOpStatus, cells: promOpMonitorCells, sections: promOpMonitorSections},
	"monitoring.coreos.com/prometheusrules": {status: promOpStatus, cells: promOpRuleCells, sections: promOpRuleSections},
}

// promOpStatus is whether the Prometheus objects that select this one accepted
// it. The operator only writes that behind a feature gate, so having nothing is
// the ordinary case; and accepted does not mean that anything is scraped.
func promOpStatus(obj map[string]any) (string, Tone) {
	reporting, accepted, rejected, reason := 0, 0, 0, ""
	generation, versioned := num(obj, "metadata", "generation")
	for _, b := range list(obj, "status", "bindings") {
		for _, c := range list(b, "conditions") {
			if str(c, "type") != "Accepted" {
				continue
			}
			if seen, ok := num(c, "observedGeneration"); ok && versioned && seen != generation {
				continue
			}
			reporting++
			switch str(c, "status") {
			case "True":
				accepted++
			case "False":
				rejected++
				reason = firstNonEmpty(reason, str(c, "reason"))
			}
		}
	}
	switch {
	case reporting == 0:
		return "Not assessed", ToneNeutral
	case rejected == reporting:
		return firstNonEmpty(reason, "Not Accepted"), ToneUnhealthy
	case accepted < reporting:
		return fmt.Sprintf("Accepted by %d/%d", accepted, reporting), cond(rejected > 0, ToneDegraded, ToneNeutral)
	}
	return "Accepted", ToneHealthy
}

// promOpEndpoints are what is scraped. A PodMonitor keeps its own in another
// field.
func promOpEndpoints(obj map[string]any) (title string, endpoints []map[string]any) {
	if bkSet(obj, "spec", "podMetricsEndpoints") || str(obj, "kind") == "PodMonitor" {
		return "Pod Metrics Endpoints", list(obj, "spec", "podMetricsEndpoints")
	}
	return "Scrape Endpoints", list(obj, "spec", "endpoints")
}

func promOpMonitorCells(obj map[string]any, r *Row, _ time.Time) {
	_, endpoints := promOpEndpoints(obj)
	text, tone := promOpStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone).tipped(text)
	r.cells["endpoints"] = numCell(int64(len(endpoints)))
	r.cells["jobLabel"] = plainCell(str(obj, "spec", "jobLabel"))
	r.cells["selector"] = plainCell(strings.Join(pairs(strMap(obj, "spec", "selector", "matchLabels")), ", "))
}

func promOpMonitorSections(obj map[string]any, _ time.Time) []Section {
	title, endpoints := promOpEndpoints(obj)
	scope := firstNonEmpty(strings.Join(texts(obj, "spec", "namespaceSelector", "matchNames"), ", "), "Same namespace")
	if dig(obj, "spec", "namespaceSelector", "any") == true {
		scope = "All namespaces"
	}
	kind := firstNonEmpty(str(obj, "kind"), "ServiceMonitor")
	limit := ""
	if n := n64(obj, "spec", "sampleLimit"); n != 0 {
		limit = fmt.Sprint(n)
	}
	out := []Section{factSection(kind, kv("Job Label", cond(kind == "PodMonitor", "", firstNonEmpty(str(obj, "spec", "jobLabel"), "-"))),
		kv("Endpoints", fmt.Sprint(len(endpoints))), kv("Namespace Scope", scope), kv("Sample Limit", limit))}
	if len(endpoints) > 0 {
		g := &Grid{Columns: []string{"Port", "Path", "Interval", "Scheme"}}
		for _, e := range endpoints {
			g.Rows = append(g.Rows, []string{firstNonEmpty(str(e, "port"), val(e, "targetPort")), firstNonEmpty(str(e, "path"), "/metrics"),
				cond(str(e, "interval") != "", "every "+str(e, "interval"), ""), cond(str(e, "scheme") == "http", "", str(e, "scheme"))})
		}
		out = append(out, Section{Title: fmt.Sprintf("%s (%d)", title, len(endpoints)), Grid: g})
	}
	return append(out, bkSelector("Selector", "No selector", bkMap(obj, "spec", "selector")))
}

func promOpRuleCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := promOpStatus(obj)
	rules := 0
	groups := list(obj, "spec", "groups")
	for _, g := range groups {
		rules += bkLen(g, "rules")
	}
	r.cells[colStatus] = badgeCell(text, tone).tipped(text)
	r.cells["groups"] = numCell(int64(len(groups)))
	r.cells["rules"] = numCell(int64(rules))
}

func promOpRuleSections(obj map[string]any, _ time.Time) []Section {
	groups := list(obj, "spec", "groups")
	total, alerts, records := 0, 0, 0
	var ruleGroups []Section
	for _, g := range groups {
		rules := list(g, "rules")
		total += len(rules)
		interval := str(g, "interval")
		s := Section{Title: "Rule Group " + str(g, "name") + " · " + cond(interval != "", interval+" · ", "") + plural(len(rules), "rule", "rules")}
		for _, r := range rules {
			card := Card{Title: str(r, "record"), Badge: "recording", Code: str(r, "expr")}
			if str(r, "record") != "" {
				records++
			}
			if alert := str(r, "alert"); alert != "" {
				alerts++
				card.Title, card.Badge = alert, str(r, "labels", "severity")
				switch card.Badge {
				case "critical":
					card.Tone = ToneUnhealthy
				case "warning":
					card.Tone = ToneDegraded
				}
				if wait := val(r, "for"); wait != "" {
					card.Tags = []string{"for: " + wait}
				}
				about := []rune(firstNonEmpty(str(r, "annotations", "summary"), str(r, "annotations", "description")))
				if len(about) > 100 {
					about = append(about[:100], []rune("...")...)
				}
				if len(about) > 0 {
					card.Lines = []string{string(about)}
				}
			}
			s.Cards = append(s.Cards, card)
		}
		ruleGroups = append(ruleGroups, s)
	}
	return append([]Section{factSection("PrometheusRule", kv("Groups", fmt.Sprint(len(groups))), kv("Total Rules", fmt.Sprint(total)),
		kv("Alert Rules", fmt.Sprint(alerts)), kv("Recording Rules", fmt.Sprint(records)))}, ruleGroups...)
}
