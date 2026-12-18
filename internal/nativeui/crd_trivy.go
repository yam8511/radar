package nativeui

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
)

var trivyKinds = func() map[string]kindView {
	vulns := kindView{status: trivyStatus("Clean"), cells: trivyCells, sections: trivyVulnSections, live: (*App).trivyVulnLive}
	secrets := kindView{status: trivyStatus("Clean"), cells: trivyCells, sections: trivySecretSections, live: (*App).trivySecretLive}
	audit := kindView{status: trivyStatus("Pass"), cells: trivyCells, sections: trivyAuditSections, live: (*App).trivyAuditLive}
	sbom := kindView{status: trivySbomStatus, cells: trivySbomCells, sections: trivySbomSections, live: (*App).trivySbomLive}
	out := map[string]kindView{}
	for plural, v := range map[string]kindView{
		"vulnerabilityreports": vulns, "exposedsecretreports": secrets,
		"configauditreports": audit, "rbacassessmentreports": audit, "clusterrbacassessmentreports": audit,
		"infraassessmentreports": audit, "clusterinfraassessmentreports": audit,
		"sbomreports": sbom, "clustersbomreports": sbom,
		"clustercompliancereports": {status: trivyComplianceStatus, cells: trivyComplianceCells, sections: trivyComplianceSections, live: (*App).trivyComplianceLive},
	} {
		out["aquasecurity.github.io/"+plural] = v
	}
	return out
}()

// --- What the reports share ---

func trivyCounts(obj map[string]any) vulnCounts {
	n := func(k string) int { return int(n64(obj, "report", "summary", k+"Count")) }
	return vulnCounts{Critical: n("critical"), High: n("high"), Medium: n("medium"), Low: n("low"), Unknown: n("unknown")}
}

func trivyStatus(clean string) func(map[string]any) (string, Tone) {
	return func(obj map[string]any) (string, Tone) {
		n := trivyCounts(obj)
		switch {
		case n.Critical > 0:
			return fmt.Sprintf("%d Critical", n.Critical), ToneUnhealthy
		case n.High > 0:
			return fmt.Sprintf("%d High", n.High), ToneDegraded
		case n.Medium > 0:
			return fmt.Sprintf("%d Medium", n.Medium), ToneDegraded
		case n.Low > 0, n.Unknown > 0 && clean == "Clean":
			return "Low", ToneNeutral
		}
		return clean, ToneHealthy
	}
}

func trivyImage(obj map[string]any) string {
	repo := str(obj, "report", "artifact", "repository")
	if repo == "" {
		return ""
	}
	if reg := str(obj, "report", "registry", "server"); reg != "" {
		repo = reg + "/" + repo
	}
	if tag := str(obj, "report", "artifact", "tag"); tag != "" {
		repo += ":" + tag
	}
	return repo
}

func trivyContainer(obj map[string]any) string {
	return strMap(obj, "metadata", "labels")["trivy-operator.container.name"]
}

// trivyCells fills the columns of every report that counts findings.
func trivyCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := trivyStatus("Pass")(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	r.cells["container"] = plainCell(trivyContainer(obj))
	r.cells["image"] = plainCell(trivyImage(obj)).tipped(trivyImage(obj))
	n := trivyCounts(obj)
	for _, x := range []struct {
		col string
		n   int
		ink cellInk
	}{{"critical", n.Critical, inkBad}, {"high", n.High, inkAlert}, {"medium", n.Medium, inkWarn}, {"low", n.Low, inkPlain}} {
		cell := numCell(int64(x.n)).strong()
		cell.ink = cond(x.n > 0, x.ink, inkDim)
		r.cells[x.col] = cell
	}
}

func trivyAlert(obj map[string]any, one, many string) []Section {
	n := trivyCounts(obj)
	switch {
	case n.Critical > 0:
		return []Section{alertSection(ToneUnhealthy, fmt.Sprintf("%d critical %s", n.Critical, cond(n.Critical == 1, one, many)), "Critical issues should be addressed immediately.")}
	case n.High > 0:
		return []Section{alertSection(ToneDegraded, fmt.Sprintf("%d high-severity %s", n.High, cond(n.High == 1, one, many)), "Consider addressing these issues to improve security posture.")}
	}
	return nil
}

func trivyScan(obj map[string]any, now time.Time) []Field {
	return []Field{kv("Scanner", firstNonEmpty(strings.TrimSpace(str(obj, "report", "scanner", "name")+" "+str(obj, "report", "scanner", "version")), "-")),
		kv("Scanned", firstNonEmpty(whenText(str(obj, "report", "updateTimestamp"), now), "-"))}
}

// trivySevLabel is Trivy's word for a severity.
func trivySevLabel(s vulnSev) string {
	return cond(s.key == vulnerabilities.SeverityUnknown, "Unknown", s.label)
}

func trivyCountTags(n vulnCounts) []string {
	var out []string
	for _, s := range vulnSeverities {
		if k := countOf(n, s.key); k > 0 {
			out = append(out, fmt.Sprintf("%d %s", k, trivySevLabel(s)))
		}
	}
	return out
}

func trivySeverity(s string) vulnSeverity {
	switch strings.ToUpper(s) {
	case "CRITICAL":
		return vulnerabilities.SeverityCritical
	case "HIGH":
		return vulnerabilities.SeverityHigh
	case "MEDIUM":
		return vulnerabilities.SeverityMedium
	case "LOW":
		return vulnerabilities.SeverityLow
	}
	return vulnerabilities.SeverityUnknown
}

// trivyRank orders severities, worst first; one Trivy does not know is last.
func trivyRank(s string) int {
	if i := slices.Index([]string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}, s); i >= 0 {
		return i
	}
	return 99
}

// trivyLive is how a report's list is narrowed, sorted and unfolded.
type trivyLive struct {
	search  string
	sevs    map[vulnSeverity]bool
	fixable bool
	failed  bool
	sort    string
	asc     bool
	all     bool
}

func trivyLiveOf(d *detailState) *trivyLive {
	v, ok := d.live.(*trivyLive)
	if !ok {
		v = &trivyLive{sevs: map[vulnSeverity]bool{}}
		d.live = v
	}
	return v
}

func (v *trivyLive) filtered() bool {
	return v.search != "" || len(v.sevs) > 0 || v.fixable || v.failed
}

// clear drops the filters and keeps the order.
func (v *trivyLive) clear() { *v = trivyLive{sevs: map[vulnSeverity]bool{}, sort: v.sort, asc: v.asc} }

func (v *trivyLive) finds(texts ...string) bool {
	q := strings.ToLower(strings.TrimSpace(v.search))
	return q == "" || slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(strings.ToLower(s), q) })
}

// byColumn changes the order as a click on a column does: one way, the other,
// then the report's own.
func (v *trivyLive) byColumn(key string) {
	switch {
	case v.sort != key:
		v.sort, v.asc = key, false
	case !v.asc:
		v.asc = true
	default:
		v.sort, v.asc = "", false
	}
}

func trivySearch(c *ui.Context, v *trivyLive, placeholder string) {
	ui.Box(c.Key("search")).Width(280).Shrink(1).MinWidth(160).Children(func() {
		before := v.search
		field.SearchBar(c, &v.search, field.SearchBarProps{Placeholder: placeholder})
		if v.search != before {
			v.all = false
		}
	})
}

func (v *trivyLive) showing(c *ui.Context, p *palette, shown, total int, clear string) {
	if !v.filtered() {
		return
	}
	ui.Row(c.Key("showing")).Gap(8).Children(func() {
		setHint(c, p, fmt.Sprintf("Showing %d of %d", shown, total))
		if inlineLink(c, p, clear) {
			v.clear()
		}
	})
}

func (v *trivyLive) more(c *ui.Context, p *palette, total, limit int, noun string) {
	if v.all || total <= limit {
		return
	}
	ui.Row(c.Key("more")).Children(func() {
		if homeLink(c, fmt.Sprintf("Show all %d %s", total, noun), 12, p.AccentText).Clicked() {
			v.all = true
		}
	})
}

type trivyCol struct {
	label string
	grow  float32
	key   string // what a click sorts by; "" for none
}

// trivyTable draws rows whose cells are more than text.
func trivyTable(c *ui.Context, p *palette, v *trivyLive, cols []trivyCol, rows int, cell func(c *ui.Context, row, col int)) {
	ui.Column(c.Key("table")).Radius(6).Border(1, p.Border).ClipX().Children(func() {
		ui.Row(c).Padding(6, 10).Gap(12).Background(p.Elevated).Children(func() {
			for i, col := range cols {
				ui.Row(c.Key(i)).Grow(col.grow).Basis(0).MinWidth(0).Children(func() {
					if col.key == "" {
						ui.Text(c, col.label).FontSize(12).Bold().TextColor(p.Text2).SingleLine()
						return
					}
					b := ui.ButtonBase(c).Row().Gap(2).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Sort by " + col.label)
					b.Children(func() {
						ui.Text(c, col.label).FontSize(12).Bold().TextColor(p.Text2).SingleLine()
						if v.sort == col.key {
							ui.Icon(c, cond(v.asc, lucide.ChevronUp(), lucide.ChevronDown())).FontSize(12).TextColor(p.Text2)
						}
					})
					if b.Clicked() {
						v.byColumn(col.key)
					}
				})
			}
		})
		for i := range rows {
			ui.Row(c.Key(fmt.Sprint("r", i))).Padding(6, 10).Gap(12).AlignItems(ui.Start).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				for j, col := range cols {
					ui.Row(c.Key(j)).Grow(col.grow).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() { cell(c, i, j) })
				}
			})
		}
	})
}

func trivyText(c *ui.Context, s string, color ui.Color) {
	ui.Text(c, firstNonEmpty(s, "-")).FontSize(12).TextColor(color).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
}

func trivyChip(c *ui.Context, p *palette, severity string) {
	smallTag(c, p, firstNonEmpty(severity, "-"), vulnSevColor(p, trivySeverity(severity))).Shrink(0)
}

func policyLiveTitle(c *ui.Context, p *palette, title string) {
	ui.Text(c, title).Bold().TextColor(p.Text2).FontSize(13)
}

// --- VulnerabilityReport ---

func trivyVulnSections(obj map[string]any, now time.Time) []Section {
	s := Section{Title: "Report Overview", Fields: []Field{kv("Container", firstNonEmpty(trivyContainer(obj), "-")), kv("Image", firstNonEmpty(trivyImage(obj), "-"))}}
	if family := str(obj, "report", "os", "family"); family != "" {
		os := strings.TrimSpace(family + " " + str(obj, "report", "os", "name"))
		old, _ := dig(obj, "report", "os", "eosl").(bool)
		s.Fields = append(s.Fields, inkFact("OS", os+cond(old, " · End of Service Life", ""), cond(old, ToneUnhealthy, ToneNeutral)))
	}
	s.Fields = append(s.Fields, trivyScan(obj, now)...)
	return append(trivyAlert(obj, "vulnerability", "vulnerabilities"), s)
}

func trivyVulns(all []map[string]any, v *trivyLive) []map[string]any {
	var out []map[string]any
	for _, x := range all {
		if len(v.sevs) > 0 && !v.sevs[trivySeverity(str(x, "severity"))] || v.fixable && str(x, "fixedVersion") == "" ||
			!v.finds(str(x, "vulnerabilityID"), str(x, "resource")) {
			continue
		}
		out = append(out, x)
	}
	if v.sort == "" {
		return out
	}
	score := func(x map[string]any) float64 { f, _ := x["score"].(float64); return f }
	slices.SortStableFunc(out, func(a, b map[string]any) int {
		var n int
		switch v.sort {
		case "severity": // up is towards the worse
			n = cmp.Compare(trivyRank(str(b, "severity")), trivyRank(str(a, "severity")))
		case "score":
			n = cmp.Compare(score(a), score(b))
		default:
			n = cmp.Compare(strings.ToLower(str(a, v.sort)), strings.ToLower(str(b, v.sort)))
		}
		return cond(v.asc, n, -n)
	})
	return out
}

func (a *App) trivyVulnLive(c *ui.Context, p *palette, d *detailState) {
	obj, v := d.read.Resource, trivyLiveOf(d)
	counts := trivyCounts(obj)
	ui.Column(c.Key("severity")).Gap(8).Children(func() {
		policyLiveTitle(c, p, "Severity Summary")
		total := totalFindings(counts)
		if total > 0 {
			sevStrip(c.Key("strip"), p, counts)
		}
		ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
			for _, s := range vulnSeverities {
				n := countOf(counts, s.key)
				if a.chip(c.Key(string(s.key)), trivySevLabel(s), fmt.Sprint(n), vulnSevColor(p, s.key), v.sevs[s.key]) && n > 0 {
					if v.sevs[s.key] {
						delete(v.sevs, s.key)
					} else {
						v.sevs[s.key] = true
					}
					v.all = false
				}
			}
			setHint(c, p, fmt.Sprintf("%d total", total))
		})
	})
	all := list(obj, "report", "vulnerabilities")
	if len(all) == 0 {
		return
	}
	ui.Column(c.Key("vulns")).Gap(8).MinWidth(0).Children(func() {
		policyLiveTitle(c, p, policyCounted("Vulnerabilities", len(all)))
		ui.Row(c.Key("tools")).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			trivySearch(c, v, "Filter by CVE or package...")
			if a.chip(c.Key("fixable"), "Fixable", "", ui.Color{}, v.fixable) {
				v.fixable, v.all = !v.fixable, false
			}
		})
		match := trivyVulns(all, v)
		v.showing(c, p, len(match), len(all), "Clear filters")
		shown := match
		if !v.all {
			shown = match[:min(50, len(match))]
		}
		if len(shown) == 0 {
			setHint(c, p, "No vulnerabilities match the current filters.")
			return
		}
		cols := []trivyCol{{"CVE", 1.5, "vulnerabilityID"}, {"Severity", 0.9, "severity"}, {"Score", 0.6, "score"}, {"Package", 1.3, "resource"}, {"Installed", 1.2, "installedVersion"}, {"Fixed", 1.2, "fixedVersion"}}
		trivyTable(c, p, v, cols, len(shown), func(c *ui.Context, i, j int) {
			x := shown[i]
			switch j {
			case 0:
				a.cveLink(c, p, firstNonEmpty(str(x, "vulnerabilityID"), "-"), str(x, "title"), str(x, "primaryLink"))
			case 1:
				trivyChip(c, p, firstNonEmpty(str(x, "severity"), "UNKNOWN"))
			case 2:
				trivyText(c, cond(val(x, "score") == "0", "", val(x, "score")), p.Text2)
			case 3:
				trivyText(c, str(x, "resource"), p.Text)
			case 4:
				trivyText(c, str(x, "installedVersion"), p.Text2)
			case 5:
				fixed := str(x, "fixedVersion")
				trivyText(c, fixed, cond(fixed != "", p.Success, p.Text3))
			}
		})
		v.more(c, p, len(match), 50, "vulnerabilities")
	})
}

// --- ExposedSecretReport ---

func trivySecretSections(obj map[string]any, now time.Time) []Section {
	summary := Section{Title: "Summary", Tags: trivyCountTags(trivyCounts(obj))}
	if len(list(obj, "report", "secrets")) == 0 {
		summary.Fields = []Field{inkFact("Secrets", "No secrets found", ToneHealthy)}
	}
	return append(trivyAlert(obj, "exposed secret", "exposed secrets"),
		Section{Title: "Report Overview", Fields: append([]Field{kv("Container", firstNonEmpty(trivyContainer(obj), "-")), kv("Image", firstNonEmpty(trivyImage(obj), "-"))}, trivyScan(obj, now)...)},
		summary)
}

// trivySecretLive leaves out the matched line: it is the text the secret was
// found in, and how much of it is masked is up to the scanner.
func (a *App) trivySecretLive(c *ui.Context, p *palette, d *detailState) {
	v, all := trivyLiveOf(d), list(d.read.Resource, "report", "secrets")
	if len(all) == 0 {
		return
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		policyLiveTitle(c, p, policyCounted("Exposed Secrets", len(all)))
		setHint(c, p, "The matched line of each finding is not shown here: it can hold part of the secret.")
		shown := all
		if !v.all {
			shown = all[:min(50, len(all))]
		}
		trivyTable(c, p, v, []trivyCol{{"Rule", 1, ""}, {"Severity", 0.7, ""}, {"Category", 1, ""}, {"Target", 1.6, ""}}, len(shown), func(c *ui.Context, i, j int) {
			x := shown[i]
			switch j {
			case 0:
				trivyText(c, str(x, "ruleID"), p.Text)
			case 1:
				trivyChip(c, p, str(x, "severity"))
			case 2:
				trivyText(c, firstNonEmpty(str(x, "category"), str(x, "title")), p.Text2)
			case 3:
				trivyText(c, str(x, "target"), p.Text2)
			}
		})
		v.more(c, p, len(all), 50, "secrets")
	})
}

// --- Config audit, RBAC and infra assessments ---

type trivyCheck struct {
	id, title, severity      string
	description, remediation string
	passed                   bool
	messages                 []string
	count                    int
}

// trivyChecks folds a report's checks by ID: one is repeated for each
// container. It failed if any of them did. The failed ones come first, the
// worst at the top.
func trivyChecks(obj map[string]any) []*trivyCheck {
	byID := map[string]*trivyCheck{}
	var out []*trivyCheck
	for _, x := range list(obj, "report", "checks") {
		id := firstNonEmpty(str(x, "checkID"), "unknown")
		passed, _ := x["success"].(bool)
		g := byID[id]
		if g == nil {
			g = &trivyCheck{id: id, title: firstNonEmpty(str(x, "title"), "-"), severity: firstNonEmpty(str(x, "severity"), "LOW"), passed: true,
				description: str(x, "description"), remediation: str(x, "remediation")}
			byID[id] = g
			out = append(out, g)
		}
		g.count++
		g.passed = g.passed && passed
		if s := str(x, "severity"); trivyRank(s) < trivyRank(g.severity) {
			g.severity = s
		}
		for _, m := range texts(x, "messages") {
			if m != "" && !slices.Contains(g.messages, m) {
				g.messages = append(g.messages, m)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *trivyCheck) int {
		return cmp.Or(cmp.Compare(cond(a.passed, 1, 0), cond(b.passed, 1, 0)), cmp.Compare(trivyRank(a.severity), trivyRank(b.severity)))
	})
	return out
}

func trivyPassed(checks []*trivyCheck) int {
	n := 0
	for _, g := range checks {
		n += cond(g.passed, 1, 0)
	}
	return n
}

func trivyAuditSections(obj map[string]any, now time.Time) []Section {
	checks := trivyChecks(obj)
	passed := trivyPassed(checks)
	failed := len(checks) - passed
	summary := Section{Title: "Summary", Fields: []Field{inkFact("Passed", fmt.Sprint(passed), ToneHealthy), inkFact("Failed", fmt.Sprint(failed), cond(failed > 0, ToneUnhealthy, ToneNeutral))}}
	n := trivyCounts(obj)
	n.Unknown = 0
	summary.Tags = trivyCountTags(n)
	if failed == 0 {
		summary.Tags = append(summary.Tags, "All checks passed")
	}
	return append(trivyAlert(obj, "finding", "findings"), Section{Title: "Report Overview", Fields: trivyScan(obj, now)}, summary)
}

var trivyContainerName = regexp.MustCompile(`Container '([^']+)'`)

func (a *App) trivyAuditLive(c *ui.Context, p *palette, d *detailState) {
	checks, v := trivyChecks(d.read.Resource), trivyLiveOf(d)
	if len(checks) == 0 {
		return
	}
	containers := map[string]bool{}
	for _, g := range checks {
		for _, m := range g.messages {
			if hit := trivyContainerName.FindStringSubmatch(m); hit != nil {
				containers[hit[1]] = true
			}
		}
	}
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		policyLiveTitle(c, p, "Checks")
		setHint(c, p, fmt.Sprintf("%d unique checks", len(checks))+cond(len(containers) > 0, fmt.Sprintf(" (%d containers scanned)", len(containers)), ""))
		shown := checks
		if !v.all {
			shown = checks[:min(100, len(checks))]
		}
		for _, g := range shown {
			a.trivyEntry(c.Key(g.id), p, d, g.id, g.passed, g.severity, g.title, cond(g.count > 1, fmt.Sprintf("%d containers", g.count), ""), func() {
				setHint(c, p, g.id)
				trivyPart(c, p, "Description", g.description)
				trivyPart(c, p, "Affected", strings.Join(g.messages, "\n"))
				trivyPart(c, p, "Remediation", g.remediation)
			})
		}
		v.more(c, p, len(checks), 100, "checks")
	})
}

func trivyPart(c *ui.Context, p *palette, title, text string) {
	if text != "" {
		ui.Text(c, title).FontSize(11).FontWeight(600).TextColor(p.Text3)
		setSmall(c, p, text)
	}
}

// trivyEntry is a check or a control that opens on what it is about.
func (a *App) trivyEntry(c *ui.Context, p *palette, d *detailState, id string, passed bool, severity, title, side string, body func()) {
	key := "trivy/" + id
	open := d.open[key]
	ui.Column(c).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
		b := ui.ButtonBase(c.Key("head")).Row().Padding(8, 12).Gap(8).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(title)
		b.Children(func() {
			ui.Icon(c, cond(passed, lucide.CircleCheck(), lucide.CircleX())).FontSize(14).TextColor(cond(passed, p.Success, p.Error)).Shrink(0)
			trivyChip(c, p, severity)
			ui.Text(c, title).FontSize(13).TextColor(p.Text).Grow(1).Basis(0).MinWidth(0).Wrap()
			if side != "" {
				ui.Text(c, side).FontSize(12).TextColor(p.Text3).Shrink(0).SingleLine()
			}
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3).Shrink(0)
		})
		if b.Clicked() {
			if d.open == nil {
				d.open = map[string]bool{}
			}
			d.open[key] = !open
		}
		if open {
			ui.Column(c.Key("body")).Padding(0, 12, 10, 34).Gap(4).MinWidth(0).Children(body)
		}
	})
}

// --- ClusterComplianceReport ---

func trivyComplianceStatus(obj map[string]any) (string, Tone) {
	switch fail := n64(obj, "status", "summary", "failCount"); {
	case fail > 0:
		return fmt.Sprintf("%d Fail", fail), ToneUnhealthy
	case n64(obj, "status", "summary", "passCount") > 0:
		return "Pass", ToneHealthy
	}
	return "Pending", ToneNeutral
}

func trivyComplianceCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := trivyComplianceStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	r.cells["title"] = plainCell(str(obj, "spec", "compliance", "title")).tipped(str(obj, "spec", "compliance", "title"))
	for _, x := range []struct {
		col string
		ink cellInk
	}{{"pass", inkGood}, {"fail", inkBad}} {
		n, ok := num(obj, "status", "summary", x.col+"Count")
		cell := plainCell("")
		if ok {
			cell = numCell(n).strong()
			cell.ink = cond(n > 0, x.ink, inkDim)
		}
		r.cells[x.col] = cell
	}
}

func trivyComplianceSections(obj map[string]any, now time.Time) []Section {
	pass, fail := n64(obj, "status", "summary", "passCount"), n64(obj, "status", "summary", "failCount")
	var out []Section
	if fail > 0 {
		out = append(out, alertSection(ToneUnhealthy, plural(int(fail), "control", "controls")+" failed", "Review failed controls to improve cluster compliance."))
	}
	spec := func(k string) string { return val(obj, "spec", "compliance", k) }
	out = append(out, factSection("Compliance Framework", kv("Framework", firstNonEmpty(spec("title"), spec("id"), "-")), kv("Description", spec("description")),
		kv("Version", spec("version")), kv("Platform", spec("platform")), kv("Last Updated", firstNonEmpty(whenText(str(obj, "status", "updateTimestamp"), now), "-"))))
	s := Section{Title: "Summary", Fields: []Field{inkFact("Passed", fmt.Sprint(pass), ToneHealthy), inkFact("Failed", fmt.Sprint(fail), cond(fail > 0, ToneUnhealthy, ToneNeutral))}}
	if total := pass + fail; total > 0 {
		pct := float64(pass) / float64(total) * 100
		s.Progress = &Progress{Pct: pct, Tone: ToneHealthy, Right: fmt.Sprintf("%d%% compliant", int(math.Round(pct)))}
	}
	return append(out, s)
}

func trivyControls(obj map[string]any) []map[string]any {
	out := list(obj, "status", "summaryReport", "controlCheck")
	slices.SortStableFunc(out, func(a, b map[string]any) int {
		return cmp.Or(cmp.Compare(cond(n64(a, "totalFail") > 0, 0, 1), cond(n64(b, "totalFail") > 0, 0, 1)),
			cmp.Compare(trivyRank(str(a, "severity")), trivyRank(str(b, "severity"))))
	})
	return out
}

func (a *App) trivyComplianceLive(c *ui.Context, p *palette, d *detailState) {
	obj, v := d.read.Resource, trivyLiveOf(d)
	all := trivyControls(obj)
	if len(all) == 0 {
		return
	}
	defs := map[string]map[string]any{}
	for _, x := range list(obj, "spec", "compliance", "controls") {
		defs[str(x, "id")] = x
	}
	ui.Column(c).Gap(6).MinWidth(0).Children(func() {
		policyLiveTitle(c, p, policyCounted("Controls", len(all)))
		ui.Row(c.Key("tools")).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			trivySearch(c, v, "Filter by control name or ID...")
			if a.chip(c.Key("failed"), "Failed", "", ui.Color{}, v.failed) {
				v.failed = !v.failed
			}
		})
		match := slices.DeleteFunc(slices.Clone(all), func(x map[string]any) bool {
			return v.failed && n64(x, "totalFail") == 0 || !v.finds(str(x, "name"), str(x, "id"), str(defs[str(x, "id")], "description"))
		})
		v.showing(c, p, len(match), len(all), "Clear")
		for i, x := range match {
			id, fail := str(x, "id"), n64(x, "totalFail")
			a.trivyEntry(c.Key(fmt.Sprint(id, i)), p, d, id, fail == 0, str(x, "severity"), firstNonEmpty(str(x, "name"), id),
				fmt.Sprintf("%dF / %dP", fail, n64(x, "totalPass")), func() {
					setHint(c, p, id)
					trivyPart(c, p, "Description", str(defs[id], "description"))
					var ids []string
					for _, ch := range list(defs[id], "checks") {
						ids = append(ids, str(ch, "id"))
					}
					trivyPart(c, p, "Check IDs", strings.Join(ids, ", "))
				})
		}
		if len(match) == 0 {
			setHint(c, p, "No controls match the current filter.")
		}
	})
}

// --- SbomReport ---

func trivySbomStatus(obj map[string]any) (string, Tone) {
	if dig(obj, "report", "summary") == nil {
		return "Pending", ToneNeutral
	}
	return fmt.Sprintf("%d components", n64(obj, "report", "summary", "componentsCount")), ToneNeutral
}

func trivySbomCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := trivySbomStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	r.cells["image"] = plainCell(trivyImage(obj)).tipped(trivyImage(obj))
	r.cells["container"] = plainCell(trivyContainer(obj))
	r.cells["components"] = plainCell("")
	if n, ok := num(obj, "report", "summary", "componentsCount"); ok {
		r.cells["components"] = numCell(n)
	}
}

func trivySbomSections(obj map[string]any, now time.Time) []Section {
	of := func(k string) string { return firstNonEmpty(str(obj, "report", "components", k), "-") }
	n := cmp.Or(n64(obj, "report", "summary", "componentsCount"), int64(len(list(obj, "report", "components", "components"))))
	s := factSection("Report Overview", kv("Container", trivyContainer(obj)), kv("Image", firstNonEmpty(trivyImage(obj), "-")),
		kv("Format", of("bomFormat")+" "+of("specVersion")), kv("Components", fmt.Sprint(n)))
	if deps := n64(obj, "report", "summary", "dependenciesCount"); deps > 0 {
		s.Fields = append(s.Fields, kv("Dependencies", fmt.Sprint(deps)))
	}
	s.Fields = append(s.Fields, trivyScan(obj, now)...)
	return []Section{s}
}

func trivyLicense(x map[string]any) string {
	ls := list(x, "licenses")
	if len(ls) == 0 {
		return ""
	}
	return firstNonEmpty(str(ls[0], "license", "id"), str(ls[0], "license", "name"))
}

func (a *App) trivySbomLive(c *ui.Context, p *palette, d *detailState) {
	v, all := trivyLiveOf(d), list(d.read.Resource, "report", "components", "components")
	if len(all) == 0 {
		return
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		policyLiveTitle(c, p, policyCounted("Components", len(all)))
		trivySearch(c, v, "Filter by name, type, or purl...")
		match := slices.DeleteFunc(slices.Clone(all), func(x map[string]any) bool { return !v.finds(str(x, "name"), str(x, "purl"), str(x, "type")) })
		v.showing(c, p, len(match), len(all), "Clear")
		shown := match
		if !v.all {
			shown = match[:min(100, len(match))]
		}
		if len(shown) == 0 {
			setHint(c, p, "No components match the current filter.")
			return
		}
		trivyTable(c, p, v, []trivyCol{{"Name", 2, ""}, {"Version", 1.2, ""}, {"Type", 0.8, ""}, {"License", 1, ""}}, len(shown), func(c *ui.Context, i, j int) {
			x := shown[i]
			trivyText(c, []string{str(x, "name"), str(x, "version"), str(x, "type"), trivyLicense(x)}[j], cond(j == 0, p.Text, p.Text2))
		})
		v.more(c, p, len(match), 100, "components")
	})
}
