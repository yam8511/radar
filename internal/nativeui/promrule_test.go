package nativeui

import (
	"fmt"
	"strings"
	"testing"
)

func TestPromRuleMatches(t *testing.T) {
	alert := promRule{alert: "KubePodCrashLooping", expr: "rate(x[5m]) > 0", severity: "warning", summary: "Pod is crash looping.", description: "Restarting often"}
	record := promRule{record: "job:up:sum", expr: "sum(up) by (job)", severity: "critical"}
	for _, c := range []struct {
		rule promRule
		term string
		want bool
	}{
		{alert, "crashloop", true},
		{alert, "rate(", true},
		{alert, "warn", true},
		{alert, "looping.", true},
		{alert, "often", true},
		{alert, "job", false},
		{record, "job:up", true},
		{record, "sum(up)", true},
		// A recording rule has no severity to match.
		{record, "critical", false},
	} {
		if got := promRuleMatches(c.rule, c.term); got != c.want {
			t.Errorf("%q in %+v: %v", c.term, c.rule, got)
		}
	}
}

func TestPromRuleGroupsCounts(t *testing.T) {
	g := promRuleGroups(coreObj(t, `{"spec":{"groups":[{"name":"a","interval":"30s","rules":[{"alert":"A","expr":5,"for":"5m","labels":{"severity":"critical"}},{"record":"r","expr":"up"},{"expr":"orphan"}]}]}}`))
	if len(g) != 1 || g[0].alerts != 1 || g[0].records != 1 || len(g[0].rules) != 3 || g[0].rules[0].expr != "5" || g[0].rules[0].wait != "5m" {
		t.Errorf("%+v", g)
	}
}

func promRuleFixture(t *testing.T, rules int) map[string]any {
	var list []string
	for i := range rules {
		list = append(list, fmt.Sprintf(`{"alert":"Alert%d","expr":"up == %d","labels":{"severity":"warning"},"annotations":{"summary":"Summary %d"}}`, i, i, i))
	}
	list = append(list, `{"record":"job:up:sum","expr":"`+strings.Repeat("x", 250)+`"}`)
	return coreObj(t, `{"apiVersion":"monitoring.coreos.com/v1","kind":"PrometheusRule","metadata":{"name":"rules","namespace":"monitoring"},
		"spec":{"groups":[{"name":"big","interval":"1m","rules":[`+strings.Join(list, ",")+`]},{"name":"small","rules":[{"alert":"Lonely","expr":"vector(1)","for":"10m","labels":{"severity":"critical"}}]}]}}`)
}

func promRuleOpen(h *harness, obj map[string]any) {
	h.route("/api/resources/prometheusrules/monitoring/rules", map[string]any{"resource": obj})
	h.app.openDetail(KindItem{Kind: "PrometheusRule", Resource: "prometheusrules", Group: "monitoring.coreos.com", CRD: true}, "monitoring", "rules")
	h.settle()
	h.tt.Frame()
	h.settle()
}

func TestPromRuleFilterAndFold(t *testing.T) {
	h := newHarness(t)
	promRuleOpen(h, promRuleFixture(t, 11))
	// A group of more than ten rules starts folded with its counts.
	h.wantTexts("folded", "Rule Groups (2)", "12 rules", "11 alerts", "1 recording", "Lonely", "for: 10m", "1 rule")
	h.wantNoTexts("folded", "Alert3")
	h.click("Rule group big")
	h.settle()
	h.wantTexts("unfolded", "Alert3", "Summary 3", "Show more")
	v, _ := coreLive[promRuleState](h.app.detail)
	v.query = "JOB:UP"
	h.settle()
	h.wantTexts("filtered", "1/12 rules", "job:up:sum")
	h.wantNoTexts("filtered", "Alert3", "Lonely")
	v.query = "nothing-here"
	h.settle()
	h.wantTexts("no match", `No rules match "nothing-here".`)
}

func TestPromRuleFewRulesHaveNoFilter(t *testing.T) {
	h := newHarness(t)
	promRuleOpen(h, promRuleFixture(t, 2))
	h.wantTexts("open", "Alert0", "Alert1", "Lonely")
	h.wantNoTexts("no filter", "Filter rules by name or expression...")
}
