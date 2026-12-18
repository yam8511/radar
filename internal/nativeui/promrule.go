package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// promRule is one rule of a PrometheusRule group, as the web reads it: a rule
// with an alert name is an alert, any other a recording rule.
type promRule struct {
	alert, record, expr, wait, severity, summary, description string
	at                                                        int
}

func (r promRule) isAlert() bool { return r.alert != "" }

type promRuleGroup struct {
	name, interval  string
	alerts, records int
	rules           []promRule
}

func promRuleGroups(obj map[string]any) []promRuleGroup {
	var out []promRuleGroup
	for _, g := range list(obj, "spec", "groups") {
		group := promRuleGroup{name: str(g, "name"), interval: val(g, "interval")}
		for _, r := range list(g, "rules") {
			rule := promRule{at: len(group.rules), alert: str(r, "alert"), record: str(r, "record"), expr: val(r, "expr")}
			if rule.alert != "" {
				group.alerts++
				rule.wait, rule.severity = val(r, "for"), str(r, "labels", "severity")
				rule.summary, rule.description = str(r, "annotations", "summary"), str(r, "annotations", "description")
			}
			if rule.record != "" {
				group.records++
			}
			group.rules = append(group.rules, rule)
		}
		out = append(out, group)
	}
	return out
}

// promRuleMatches is the web's filter: an alert by its name, expression,
// severity, summary or description; a recording rule by its name or
// expression. term is lower case.
func promRuleMatches(r promRule, term string) bool {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), term) }
	if r.isAlert() {
		return has(r.alert) || has(r.expr) || has(r.severity) || has(r.summary) || has(r.description)
	}
	return has(r.record) || has(r.expr)
}

func promRuleFilter(rules []promRule, query string) []promRule {
	if query == "" {
		return rules
	}
	term := strings.ToLower(query)
	var out []promRule
	for _, r := range rules {
		if promRuleMatches(r, term) {
			out = append(out, r)
		}
	}
	return out
}

func promRuleCut(s string, n int) (string, bool) {
	if len([]rune(s)) <= n {
		return s, false
	}
	return string([]rune(s)[:n]) + "...", true
}

const (
	promRuleSearchFrom = 5 // the web offers the filter above this many rules
	promRuleOpenUpTo   = 10
	promRuleExprCut    = 200
	promRuleAboutCut   = 100
)

type promRuleState struct {
	query string
	// toggled holds the groups whose disclosure was flipped from its default.
	toggled map[int]bool
	full    map[string]bool
}

// promRuleLive is the Rule Groups section: groups that fold, and a filter
// once there are more than a handful of rules.
func promRuleLive(a *App, c *ui.Context, p *palette, d *detailState) {
	groups := promRuleGroups(d.read.Resource)
	if len(groups) == 0 {
		return
	}
	v, fresh := coreLive[promRuleState](d)
	if fresh {
		v.toggled, v.full = map[int]bool{}, map[string]bool{}
	}
	total := 0
	for _, g := range groups {
		total += len(g.rules)
	}
	if total <= promRuleSearchFrom {
		v.query = ""
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Text(c, fmt.Sprintf("Rule Groups (%d)", len(groups))).Bold().TextColor(p.Text2).FontSize(13)
		if total > promRuleSearchFrom {
			field.SearchBar(c.Key("rule-filter"), &v.query, field.SearchBarProps{Placeholder: "Filter rules by name or expression..."})
		}
		query := v.query
		shown := false
		for i, g := range groups {
			rules := promRuleFilter(g.rules, query)
			if query != "" && len(rules) == 0 {
				continue
			}
			shown = true
			promRuleGroupCard(c.Key(fmt.Sprint("group", i)), p, v, i, g, rules, query)
		}
		if query != "" && !shown {
			ui.Row(c.Key("none")).Justify(ui.Center).Padding(12, 0).Children(func() {
				setHint(c, p, fmt.Sprintf("No rules match %q.", query))
			})
		}
	})
}

func promRuleGroupCard(c *ui.Context, p *palette, v *promRuleState, i int, g promRuleGroup, rules []promRule, query string) {
	open := (len(g.rules) <= promRuleOpenUpTo) != v.toggled[i]
	if query != "" {
		open = len(rules) > 0
	}
	ui.Column(c).Gap(6).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Row().Gap(8).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Rule group " + g.name)
		head.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3).Shrink(0)
			ui.Text(c, g.name).FontSize(13).FontWeight(500).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
			if g.interval != "" {
				severityBadge(c, g.interval, "")
			}
			count := fmt.Sprint(len(g.rules))
			if query != "" {
				count = fmt.Sprintf("%d/%d", len(rules), len(g.rules))
			}
			ui.Text(c, count+" "+cond(len(g.rules) == 1, "rule", "rules")).FontSize(12).TextColor(p.Text3).Shrink(0)
		})
		// While filtering the groups open themselves, as the web's do.
		if head.Clicked() && query == "" {
			v.toggled[i] = !v.toggled[i]
		}
		if !open {
			var parts []string
			if g.alerts > 0 {
				parts = append(parts, plural(g.alerts, "alert", "alerts"))
			}
			if g.records > 0 {
				parts = append(parts, fmt.Sprintf("%d recording", g.records))
			}
			if len(parts) > 0 {
				ui.Row(c.Key("counts")).Gap(12).MarginLeft(22).Children(func() {
					for _, s := range parts {
						ui.Text(c, s).FontSize(12).TextColor(p.Text2)
					}
				})
			}
			return
		}
		for _, r := range rules {
			key := fmt.Sprint(i, "/", r.at)
			promRuleCard(c.Key(key), p, v, key, r)
		}
	})
}

func promRuleCard(c *ui.Context, p *palette, v *promRuleState, key string, r promRule) {
	ui.Column(c).Gap(4).Padding(8, 10).Radius(6).Border(1, p.Border).Background(p.Surface).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Text(c, cond(r.isAlert(), r.alert, r.record)).FontSize(13).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0).Selectable()
			switch {
			case !r.isAlert():
				severityBadge(c, "recording", "")
			default:
				if r.severity != "" {
					severityBadge(c, r.severity, map[string]string{"critical": "error", "warning": "warning", "info": "info"}[r.severity])
				}
				if r.wait != "" {
					severityBadge(c, "for: "+r.wait, "")
				}
			}
		})
		if about, _ := promRuleCut(firstNonEmpty(r.summary, r.description), promRuleAboutCut); r.isAlert() && about != "" {
			setHint(c, p, about)
		}
		expr, cut := promRuleCut(r.expr, promRuleExprCut)
		if v.full[key] {
			expr = r.expr
		}
		ui.Column(c).Padding(6, 8).Radius(4).Background(p.Elevated).MinWidth(0).Children(func() {
			ui.Text(c, expr).FontSize(12).Font(fontMono).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
		})
		if cut {
			ui.Row(c.Key("more")).Children(func() {
				if inlineLink(c, p, cond(v.full[key], "Show less", "Show more")) {
					v.full[key] = !v.full[key]
				}
			})
		}
	})
}
