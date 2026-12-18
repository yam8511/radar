package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var policyReportKinds = map[string]kindView{
	"wgpolicyk8s.io/policyreports":        policyReportView,
	"wgpolicyk8s.io/clusterpolicyreports": policyReportView,
}

var policyOutcomes = []string{"pass", "fail", "warn", "error", "skip"}

func policyReportCount(obj map[string]any, outcome string, at ...string) int64 {
	return n64(obj, append(slices.Clone(at), "summary", outcome)...)
}

var policyReportView = kindView{
	status: policyReportStatus,
	cells: func(obj map[string]any, r *Row, _ time.Time) {
		text, tone := policyReportStatus(obj)
		r.cells[colStatus] = badgeCell(text, tone)
		scope := policyReportScope(obj)
		r.cells["scope"] = plainCell(scope).tipped(scope)
		inks := map[string]cellInk{"pass": inkGood, "fail": inkBad, "warn": inkWarn, "error": inkBad, "skip": inkPlain}
		for _, k := range policyOutcomes {
			n := policyReportCount(obj, k)
			cell := numCell(n)
			cell.ink = cond(n > 0, inks[k], inkDim)
			if n > 0 && inks[k] == inkBad {
				cell = cell.strong()
			}
			r.cells[k] = cell
		}
	},
	sections: policyReportSections,
	live: func(a *App, c *ui.Context, p *palette, d *detailState) {
		results := list(d.read.Resource, "results")
		if len(results) == 0 {
			return
		}
		s := Section{Title: fmt.Sprintf("Results (%d)", len(results))}
		for _, r := range results {
			s.Cards = append(s.Cards, policyReportCard(r))
		}
		a.policyFolded(c, p, d, s, 50, "results")
	},
}

func policyReportStatus(obj map[string]any) (string, Tone) {
	for _, x := range []struct {
		key, word string
		tone      Tone
	}{{"error", "Error", ToneUnhealthy}, {"fail", "Fail", ToneUnhealthy}, {"warn", "Warn", ToneDegraded}} {
		if n := policyReportCount(obj, x.key); n > 0 {
			return fmt.Sprintf("%d %s", n, x.word), x.tone
		}
	}
	switch {
	case policyReportCount(obj, "pass") > 0:
		return "Pass", ToneHealthy
	case policyReportCount(obj, "skip") > 0:
		return "Skip", ToneNeutral
	}
	return "Empty", ToneNeutral
}

func policyReportScope(obj map[string]any) string {
	parts := []string{str(obj, "scope", "kind"), str(obj, "scope", "namespace"), str(obj, "scope", "name")}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "/")
}

func policyReportSections(obj map[string]any, _ time.Time) []Section {
	var failed, errored []map[string]any
	for _, r := range list(obj, "results") {
		switch str(r, "result") {
		case "fail":
			failed = append(failed, r)
		case "error":
			errored = append(errored, r)
		}
	}
	say := func(rs []map[string]any, none string, withRule bool) string {
		var out []string
		for _, r := range rs {
			name := str(r, "policy")
			if rule := str(r, "rule"); withRule && rule != "" {
				name += "/" + rule
			}
			out = append(out, name+": "+firstNonEmpty(str(r, "message"), none))
		}
		return strings.Join(out, "; ")
	}
	var out []Section
	fail, errs, warn := int(policyReportCount(obj, "fail")), int(policyReportCount(obj, "error")), int(policyReportCount(obj, "warn"))
	switch {
	case fail > 0:
		text := ""
		if len(failed) <= 3 {
			text = say(failed, "failed", true)
		} else {
			text = fmt.Sprintf("%s, %s and %d more", str(failed[0], "policy"), str(failed[1], "policy"), len(failed)-2)
		}
		out = append(out, alertSection(ToneUnhealthy, plural(fail, "policy check", "policy checks")+" failed", text))
	case errs > 0:
		out = append(out, alertSection(ToneUnhealthy, plural(errs, "policy check", "policy checks")+" errored", cond(len(errored) <= 3, say(errored, "error", false), "")))
	case warn > 0:
		out = append(out, alertSection(ToneDegraded, plural(warn, "policy warning", "policy warnings"), ""))
	}

	s := Section{Title: "Summary"}
	if scope := policyReportScope(obj); scope != "" {
		f := kv("Scope", scope)
		if ref, ok := dig(obj, "scope").(map[string]any); ok && str(ref, "kind") != "" && str(ref, "name") != "" {
			r := Ref{Kind: str(ref, "kind"), Group: policyAPIGroup(str(ref, "apiVersion")), Namespace: str(ref, "namespace"), Name: str(ref, "name")}
			f.Ref = &r
		}
		s.Fields = append(s.Fields, f)
	}
	source := str(obj, "source")
	if rs := list(obj, "results"); source == "" && len(rs) > 0 {
		source = str(rs[0], "source")
	}
	if source != "" {
		s.Fields = append(s.Fields, kv("Source", source))
	}
	for _, k := range policyOutcomes {
		if n := policyReportCount(obj, k); n > 0 {
			s.Fields = append(s.Fields, inkFact(titleCase(k), fmt.Sprint(n), policyReportTone(k)))
		}
	}
	return append(out, s)
}

func policyReportTone(result string) Tone {
	switch result {
	case "pass":
		return ToneHealthy
	case "fail", "error":
		return ToneUnhealthy
	case "warn":
		return ToneDegraded
	}
	return ToneNeutral
}

// policyReportCard is one result of a policy report.
func policyReportCard(r map[string]any) Card {
	result := str(r, "result")
	card := Card{Title: firstNonEmpty(str(r, "policy"), "-"), Badge: firstNonEmpty(result, "-"), Tone: policyReportTone(result)}
	if sev := str(r, "severity"); sev != "" {
		card.Marks = []Mark{policySeverityMark(sev)}
	}
	if rule := str(r, "rule"); rule != "" {
		card.Title += " / " + rule
	}
	if m := str(r, "message"); m != "" {
		card.Lines = append(card.Lines, m)
	}
	var about []string
	for _, x := range list(r, "resources") {
		about = append(about, str(x, "kind")+"/"+cond(str(x, "namespace") != "", str(x, "namespace")+"/", "")+str(x, "name"))
	}
	card.Fields = nonEmpty(kv("Category", str(r, "category")), kv("Source", str(r, "source")), kv("Resources", strings.Join(about, ", ")))
	return card
}

// policyFolded shows the first of a long list, and the rest when asked.
func (a *App) policyFolded(c *ui.Context, p *palette, d *detailState, s Section, limit int, noun string) {
	total := len(s.Cards)
	if s.Grid != nil {
		total = max(total, len(s.Grid.Rows))
	}
	key := "all/" + s.Title
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		if total > limit && !d.open[key] {
			s.Cards = s.Cards[:min(limit, len(s.Cards))]
			if s.Grid != nil {
				g := *s.Grid
				g.Rows = g.Rows[:min(limit, len(g.Rows))]
				s.Grid = &g
			}
		}
		a.overviewSection(c.Key("list"), d, s)
		if total > limit {
			a.policyFoldLink(c, p, d, key, strings.TrimSpace(fmt.Sprintf("Show all %d %s", total, noun)))
		}
	})
}

// policyFoldLink opens and closes what d.open keeps under a key.
func (a *App) policyFoldLink(c *ui.Context, p *palette, d *detailState, key, more string) {
	ui.Row(c.Key("more/" + key)).Children(func() {
		if homeLink(c, cond(d.open[key], "Show fewer", more), 12, p.AccentText).Clicked() {
			if d.open == nil {
				d.open = map[string]bool{}
			}
			d.open[key] = !d.open[key]
		}
	})
}

// policySeverityMark is a result severity on the web UI's gradient: critical,
// high and medium are its three tiers; low and info sit below it.
func policySeverityMark(sev string) Mark {
	m := Mark{Text: sev}
	switch strings.ToLower(sev) {
	case "critical":
		m.Tone = ToneUnhealthy
	case "high":
		m.Tone = ToneAlert
	case "medium":
		m.Tone = ToneDegraded
	case "low":
		m.Hue = "blue"
	}
	return m
}
