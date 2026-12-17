package nativeui

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

const k3sHelmGroup = "helm.cattle.io"

// cattleKinds are the k3s and RKE2 Helm controller's, and the
// system-upgrade-controller's.
var cattleKinds = map[string]kindView{
	"helm.cattle.io/helmcharts":       {status: k3sChartStatus, cells: k3sChartCells, sections: k3sChartSections, live: k3sReleaseLink},
	"helm.cattle.io/helmchartconfigs": {status: func(map[string]any) (string, Tone) { return "Configured", ToneNeutral }, sections: k3sConfigSections},
	"upgrade.cattle.io/plans":         {status: upgradePlanStatus, cells: upgradePlanCells, sections: upgradePlanSections, ownConditions: true, live: upgradePlanLive},
}

// --- HelmCharts ---

// k3sChartStatus says only what the controller does: it made the install Job,
// or the Job failed. Whether the release is healthy is the Helm page's answer.
func k3sChartStatus(obj map[string]any) (string, Tone) {
	switch {
	case str(conditionOf(obj, "Failed"), "status") == "True":
		return "Failed", ToneUnhealthy
	case str(conditionOf(obj, "JobCreated"), "status") == "True":
		return "Job created", ToneNeutral
	}
	return "Not reported", ToneNeutral
}

// k3sChartSource names the chart. A URL with the API server's placeholder is
// one k3s serves itself, and RKE2 packs its charts into the object.
func k3sChartSource(obj map[string]any) (chart string, bundled bool) {
	chart = str(obj, "spec", "chart")
	if strings.Contains(chart, "%{KUBERNETES_API}%") {
		return firstNonEmpty(chart[strings.LastIndex(chart, "/")+1:], chart), true
	}
	if chart == "" && str(obj, "spec", "chartContent") != "" {
		chart = "Inline chart archive"
	}
	return chart, false
}

func k3sTarget(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "targetNamespace"), str(obj, "metadata", "namespace"))
}

func k3sChartCells(obj map[string]any, r *Row, _ time.Time) {
	chart, bundled := k3sChartSource(obj)
	r.cells["chart"] = plainCell(chart).tipped(chart)
	r.cells["version"] = plainCell(firstNonEmpty(str(obj, "spec", "version"), cond(bundled, "bundled", "")))
	r.cells["targetNamespace"] = plainCell(k3sTarget(obj))
	r.cells[colStatus] = badgeCell(k3sChartStatus(obj))
}

// k3sValues sizes the values without showing one: they can hold credentials.
func k3sValues(obj map[string]any) Section {
	content := strings.TrimRight(str(obj, "spec", "valuesContent"), " \t\r\n")
	lines := 0
	if content != "" {
		lines = strings.Count(content, "\n") + 1
	}
	set, _ := dig(obj, "spec", "set").(map[string]any)
	values, _ := dig(obj, "spec", "values").(map[string]any)
	s := factSection("Values", kv("valuesContent", cond(lines > 0, fmt.Sprintf("%d lines", lines), "none")),
		kv("values", cond(len(values) > 0, fmt.Sprintf("%d top-level keys", len(values)), "")),
		kv("set", strings.Join(slices.Sorted(maps.Keys(set)), ", ")))
	if lines > 0 || len(values) > 0 || len(set) > 0 {
		s.Note = "Values can hold credentials, so they are not shown here; see the YAML tab."
	}
	return s
}

func k3sChartSections(obj map[string]any, _ time.Time) []Section {
	alert := Section{}
	if c := conditionOf(obj, "Failed"); str(c, "status") == "True" {
		alert = issueAlert(ToneUnhealthy, "HelmChart install failed", firstNonEmpty(str(c, "message"), "The helm-install Job failed; see its logs."))
	}
	status, tone := k3sChartStatus(obj)
	chart, bundled := k3sChartSource(obj)
	return []Section{alert,
		factSection("Status", toned("State", status, tone), kv("Failure policy", str(obj, "spec", "failurePolicy"))),
		factSection("Chart", kv("Chart", orDefault(chart, "-")), kv("Source", cond(bundled, "Bundled with k3s", "")),
			kv("Version", str(obj, "spec", "version")), kv("Repository", str(obj, "spec", "repo"))),
		factSection("Target", kv("Namespace", k3sTarget(obj)), kv("Release", str(obj, "metadata", "name"))),
		factSection("Install job", refFact("Job", "Job", "batch", str(obj, "metadata", "namespace"), str(obj, "status", "jobName"))),
		k3sValues(obj),
		factSection("Managed by", kv("Controller", strMap(obj, "metadata", "annotations")["helmcharts.cattle.io/managed-by"]))}
}

func k3sReleaseLink(a *App, c *ui.Context, p *palette, d *detailState) {
	ns := k3sTarget(d.read.Resource)
	if ns == "" || !inlineLink(c, p, "Open Helm release") {
		return
	}
	name := d.name
	a.setKind(pageHelm)
	a.openHelmRelease(helmRow{Name: name, Namespace: ns, Storage: ns})
}

func k3sConfigSections(obj map[string]any, _ time.Time) []Section {
	target := factSection("Target HelmChart", refFact("HelmChart", "HelmChart", k3sHelmGroup, str(obj, "metadata", "namespace"), str(obj, "metadata", "name")))
	target.Note = "A HelmChartConfig overrides the values of the HelmChart with the same name and namespace."
	return []Section{target, k3sValues(obj), factSection("Failure policy", kv("Policy", str(obj, "spec", "failurePolicy")))}
}

// --- Plans ---

// planFailed is whether Complete=False says the upgrade is stuck rather than
// running.
func planFailed(c map[string]any) bool {
	return str(c, "status") == "False" && slices.Contains([]string{"JobFailed", "SelectNodesFailed", "ValidationFailed"}, str(c, "reason"))
}

func upgradePlanStatus(obj map[string]any) (string, Tone) {
	complete := conditionOf(obj, "Complete")
	running := str(complete, "status") == "False"
	reason := str(complete, "reason")
	switch {
	case str(conditionOf(obj, "Validated"), "status") == "False":
		return "Not valid", ToneUnhealthy
	case planFailed(complete):
		return "Failed", ToneUnhealthy
	case str(conditionOf(obj, "LatestResolved"), "status") == "False":
		return "Version not resolved", ToneDegraded
	case running && reason == "Waiting":
		return "Waiting for window", ToneNeutral
	case running && reason == "NotReady":
		// The controller could not poll the channel before it ever resolved a
		// version, so no Job starts.
		return "Not ready", ToneDegraded
	case running || len(texts(obj, "status", "applying")) > 0:
		return "In progress", ToneNeutral
	case str(complete, "status") == "True":
		return "Complete", ToneHealthy
	}
	return "Not reported", ToneNeutral
}

func upgradePlanTarget(obj map[string]any) string {
	if v := val(obj, "spec", "version"); v != "" {
		return v
	}
	if ch := str(obj, "spec", "channel"); ch != "" {
		return "channel " + ch
	}
	return orDefault(val(obj, "status", "latestVersion"), "-")
}

func upgradePlanCells(obj map[string]any, r *Row, _ time.Time) {
	target := upgradePlanTarget(obj)
	r.cells["version"] = plainCell(target).tipped(target)
	r.cells["concurrency"] = plainCell(val(obj, "spec", "concurrency"))
	r.cells[colStatus] = badgeCell(upgradePlanStatus(obj))
}

func upgradePlanSections(obj map[string]any, _ time.Time) []Section {
	alert := Section{}
	if c := conditionOf(obj, "Validated"); str(c, "status") == "False" {
		alert = issueAlert(ToneUnhealthy, "Plan is not valid",
			firstNonEmpty(str(c, "message"), "The system-upgrade-controller rejected this Plan; no Node is upgraded while it is invalid."))
	}
	status, tone := upgradePlanStatus(obj)
	var secrets []string
	for _, s := range list(obj, "spec", "secrets") {
		if n := str(s, "name"); n != "" {
			secrets = append(secrets, n)
		}
	}
	// Environment values can hold credentials: only how many there are shows.
	var env []string
	if n := len(list(obj, "spec", "upgrade", "envs")) + len(list(obj, "spec", "prepare", "envs")); n > 0 {
		env = append(env, plural(n, "variable", "variables"))
	}
	if n := len(list(obj, "spec", "upgrade", "envFrom")) + len(list(obj, "spec", "prepare", "envFrom")); n > 0 {
		env = append(env, "from "+plural(n, "source", "sources"))
	}
	environment := strings.Join(env, " · ")
	if environment != "" {
		environment += " (values not shown)"
	}
	cordon := Field{Label: "Cordon"}
	if v, ok := dig(obj, "spec", "cordon").(bool); ok {
		cordon.Value = cond(v, "yes", "no")
	}
	return infraShown(alert,
		factSection("Status", toned("State", status, tone), kv("Resolved version", val(obj, "status", "latestVersion"))),
		factSection("Target", kv("Version", upgradePlanTarget(obj)), infraMono("Upgrade image", str(obj, "spec", "upgrade", "image")),
			kv("Concurrency", val(obj, "spec", "concurrency")), kv("Service account", str(obj, "spec", "serviceAccountName")), cordon,
			kv("Drain", cond(dig(obj, "spec", "drain") != nil, "yes", "")), kv("Secrets", strings.Join(secrets, ", ")), kv("Environment", environment)),
		infraConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
			// Complete=False is the normal state of a running upgrade.
			return ToneNeutral, str(c, "type") == "Complete" && str(c, "status") == "False" && !planFailed(c)
		}))
}

type planNode struct {
	name   string
	labels map[string]string
}

type planProgress struct {
	// operator is one of the selector's that Radar does not evaluate.
	operator            string
	rows                [][2]string
	upgraded, upgrading int
}

// planNodes is how far each selected Node is. Like the controller it skips
// Nodes without a hostname label and those whose plan label is "disabled",
// takes a missing selector for none and an empty one for all, and matches
// status.applying by the hostname label.
func planNodes(plan map[string]any, nodes []planNode) planProgress {
	const hostname = "kubernetes.io/hostname"
	var out planProgress
	selector, _ := dig(plan, "spec", "nodeSelector").(map[string]any)
	terms := list(selector, "matchExpressions")
	for _, t := range terms {
		if op := str(t, "operator"); !slices.Contains([]string{"In", "NotIn", "Exists", "DoesNotExist"}, op) {
			out.operator = orDefault(op, "an empty operator")
			return out
		}
	}
	if selector == nil {
		return out
	}
	label := "plan.upgrade.cattle.io/" + str(plan, "metadata", "name")
	hash := str(plan, "status", "latestHash")
	applying := texts(plan, "status", "applying")
	for _, n := range nodes {
		host, named := n.labels[hostname]
		if !named || n.labels[label] == "disabled" || !planSelects(selector, terms, n.labels) {
			continue
		}
		state := "Pending"
		switch {
		case slices.Contains(applying, host):
			state = "Upgrading"
			out.upgrading++
		case hash != "" && n.labels[label] == hash:
			state = "Upgraded"
			out.upgraded++
		}
		out.rows = append(out.rows, [2]string{n.name, state})
	}
	order := map[string]int{"Upgrading": 0, "Pending": 1, "Upgraded": 2}
	slices.SortFunc(out.rows, func(a, b [2]string) int {
		if d := order[a[1]] - order[b[1]]; d != 0 {
			return d
		}
		return strings.Compare(a[0], b[0])
	})
	return out
}

func planSelects(selector map[string]any, terms []map[string]any, labels map[string]string) bool {
	for k, v := range strMap(selector, "matchLabels") {
		if got, ok := labels[k]; !ok || got != v {
			return false
		}
	}
	for _, t := range terms {
		got, has := labels[str(t, "key")]
		in := has && slices.Contains(texts(t, "values"), got)
		switch str(t, "operator") {
		case "In":
			has = in
		case "NotIn":
			has = !in
		case "DoesNotExist":
			has = !has
		}
		if !has {
			return false
		}
	}
	return true
}

type planRead struct {
	nodes []planNode
	// whole is false for a list that covers part of the cluster: progress is
	// then unknown, never "0 of 0".
	whole bool
}

func upgradePlanLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	plan := d.read.Resource
	st := infraRead(a, d, func(ctx context.Context) (planRead, error) {
		l, err := a.client.ListResources(ctx, "nodes", "", nil)
		out := planRead{whole: l.Coverage.Status == resourceapi.CoverageComplete || l.Coverage.Status == ""}
		for _, n := range l.Items {
			out.nodes = append(out.nodes, planNode{str(n, "metadata", "name"), strMap(n, "metadata", "labels")})
		}
		return out, err
	})
	s := Section{Title: "Progress"}
	switch {
	case str(conditionOf(plan, "Validated"), "status") == "False":
		s.Note = "No Node is upgraded while this Plan is not valid."
	case st.err != nil || st.ok && !st.data.whole:
		s.Note = "Nodes could not be read, so progress is unknown."
	case !st.ok:
		s.Note = "Reading Nodes…"
	default:
		s = planProgressSection(planNodes(plan, st.data.nodes))
	}
	a.overviewSection(c, d, s)
}

const planRowCap = 50

func planProgressSection(p planProgress) Section {
	s := Section{Title: "Progress"}
	switch {
	case p.operator != "":
		s.Note = "The node selector uses " + p.operator + ", which Radar does not evaluate."
		return s
	case len(p.rows) == 0:
		s.Note = "The node selector matches no Node."
		return s
	}
	left := fmt.Sprintf("%d of %d nodes upgraded", p.upgraded, len(p.rows))
	if p.upgrading > 0 {
		left += fmt.Sprintf(" · %d upgrading", p.upgrading)
	}
	s.Progress = &Progress{Pct: math.Round(float64(p.upgraded) / float64(len(p.rows)) * 100), Tone: ToneHealthy, Left: left}
	g := &Grid{Columns: []string{"Node", "State"}, ToneCol: 1, Links: map[[2]int]Ref{}}
	for i, r := range p.rows {
		if i == planRowCap {
			s.Progress.Note = fmt.Sprintf("+%d more", len(p.rows)-planRowCap)
			break
		}
		g.Rows = append(g.Rows, []string{r[0], r[1]})
		g.Tones = append(g.Tones, cond(r[1] == "Upgraded", ToneHealthy, ToneNeutral))
		g.Links[[2]int{i, 0}] = Ref{Kind: "Node", Name: r[0]}
	}
	s.Grid = g
	return s
}
