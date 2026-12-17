package nativeui

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What an Argo Workflow ran, read off its status.nodes as the web UI reads it
// (packages/k8s-ui/src/utils/workflow-execution.ts).

type wfNode struct {
	id, name, display, label, shown string // label and shown are what the row says
	typ, phase, template, boundary  string
	pod, message, started, finished string
	ref                             *wfTemplateRef
	parents, children, hierarchy    []string
}

type wfTemplateRef struct {
	name, namespace string
	cluster, task   bool
}

func (r wfTemplateRef) kind() string {
	return cond(r.cluster, "ClusterWorkflowTemplate", "WorkflowTemplate")
}

func (r wfTemplateRef) link() Ref {
	return Ref{Kind: r.kind(), Group: "argoproj.io", Namespace: r.namespace, Name: r.name}
}

func (r wfTemplateRef) label() string { return r.name + cond(r.cluster, " (cluster)", "") }

type wfCounts struct {
	pods, podsOK, podsFailed, podsRunning, podsPending      int
	nodes, nodesOK, nodesFailed, nodesRunning, nodesSkipped int
}

// runStep is one line of a run's activity.
type runStep struct {
	at, label, detail string
	tone              Tone
	plain             bool // it says when something happened, not how it went
}

type wfRow struct {
	node  *wfNode
	depth int
}

type wfModel struct {
	nodes, roots []*wfNode // as shown: step groups that only wrap one step are gone
	byID         map[string]*wfNode
	counts       wfCounts
	activity     []runStep
	refs         []wfTemplateRef
	resources    map[string]float64
	large        bool
}

const largeWorkflow = 80

var (
	wfIteration = regexp.MustCompile(`^(.+)\((\d+)(?::(.+))?\)$`)
	wfStepIndex = regexp.MustCompile(`\[(\d+)\]$`)
	wfActivity  = map[string]bool{"Pod": true, "HTTP": true, "Plugin": true, "Suspend": true, "Skipped": true}
)

func failedPhase(phase string) bool { return phase == "Failed" || phase == "Error" }

func buildWorkflow(wf map[string]any) *wfModel {
	if wf == nil {
		return nil
	}
	ns, wfName := str(wf, "metadata", "namespace"), str(wf, "metadata", "name")
	raw, _ := dig(wf, "status", "nodes").(map[string]any)
	ids := slices.Sorted(maps.Keys(raw))
	all := map[string]*wfNode{}
	for _, id := range ids {
		n, _ := raw[id].(map[string]any)
		typ := cmp.Or(str(n, "type"), "Unknown")
		display := cmp.Or(str(n, "displayName"), str(n, "name"), id)
		all[id] = &wfNode{
			id: id, name: cmp.Or(str(n, "name"), display), display: display, label: display, shown: wfTypeLabel(typ),
			typ: typ, phase: cmp.Or(str(n, "phase"), cond(typ == "Skipped", "Skipped", "Pending")),
			template: str(n, "templateName"), boundary: str(n, "boundaryID"), pod: str(n, "podName"),
			message: str(n, "message"), started: str(n, "startedAt"), finished: str(n, "finishedAt"),
			ref: templateRefOf(n, "templateRef", ns, true),
		}
	}
	known := func(ids []string) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return all[id] == nil })
	}
	link := func(from, to string) {
		p, c := all[from], all[to]
		if p == nil || c == nil || slices.Contains(p.children, to) {
			return
		}
		p.children, c.parents = append(p.children, to), append(c.parents, from)
	}
	for _, id := range ids {
		n, _ := raw[id].(map[string]any)
		kids, out := texts(n, "children"), texts(n, "outboundNodes")
		all[id].hierarchy = known(cond(len(kids) > 0, kids, out))
		for _, to := range append(slices.Clone(kids), out...) {
			link(id, to)
		}
	}
	for _, id := range ids {
		n := all[id]
		b := all[n.boundary]
		if len(n.parents) > 0 || b == nil || b == n {
			continue
		}
		link(b.id, id)
		if !slices.Contains(b.hierarchy, id) {
			b.hierarchy = append(b.hierarchy, id)
		}
	}

	m := &wfModel{byID: map[string]*wfNode{}, refs: workflowRefs(wf, ns, raw, ids)}
	m.present(all, ids, wfName)
	m.large = len(m.nodes) > largeWorkflow
	m.count()
	m.activity = m.steps(wf)
	if d, _ := dig(wf, "status", "resourcesDuration").(map[string]any); len(d) > 0 {
		m.resources = map[string]float64{}
		for k, v := range d {
			if f, ok := v.(float64); ok {
				m.resources[k] = f
			}
		}
	}
	return m
}

// present drops the step groups that only wrap one step and names the rest.
func (m *wfModel) present(all map[string]*wfNode, ids []string, wfName string) {
	gone := map[string]bool{}
	for _, id := range ids {
		n := all[id]
		gone[id] = n.typ == "StepGroup" && (len(n.children) == 1 || len(n.children) == 0 && !failedPhase(n.phase))
	}
	for _, id := range ids {
		if gone[id] {
			continue
		}
		n := *all[id]
		n.label, n.shown = presentLabel(all[id], wfName), presentType(all[id])
		n.parents, n.children = nil, nil
		m.byID[id] = &n
	}
	var visible func(id string, path map[string]bool) []string
	visible = func(id string, path map[string]bool) []string {
		if path[id] || all[id] == nil {
			return nil
		}
		if !gone[id] {
			return []string{id}
		}
		path = maps.Clone(path)
		if path == nil {
			path = map[string]bool{}
		}
		path[id] = true
		var out []string
		for _, k := range all[id].hierarchy {
			for _, v := range visible(k, path) {
				if !slices.Contains(out, v) {
					out = append(out, v)
				}
			}
		}
		return out
	}
	for _, id := range ids {
		n := m.byID[id]
		if n == nil {
			continue
		}
		for _, k := range all[id].hierarchy {
			for _, v := range visible(k, nil) {
				if v != id && !slices.Contains(n.children, v) {
					n.children = append(n.children, v)
					m.byID[v].parents = append(m.byID[v].parents, id)
				}
			}
		}
	}
	for _, id := range ids {
		step := stepGroupNumber(all[id])
		if !gone[id] || len(all[id].hierarchy) != 1 || step == 0 {
			continue
		}
		for _, v := range visible(all[id].hierarchy[0], nil) {
			m.byID[v].shown = fmt.Sprintf("Step %d · %s", step, m.byID[v].shown)
		}
	}
	for _, id := range ids {
		if n := m.byID[id]; n != nil {
			m.nameChildren(n)
			m.nodes = append(m.nodes, n)
		}
	}
	slices.SortStableFunc(m.nodes, func(a, b *wfNode) int {
		return cmp.Or(compareStarts(a.started, b.started), cmp.Compare(a.display, b.display), cmp.Compare(a.id, b.id))
	})
	for _, n := range m.nodes {
		if len(n.parents) == 0 {
			m.roots = append(m.roots, n)
		}
	}
}

func compareStarts(a, b string) int {
	at := func(s string) int64 {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return math.MaxInt64
		}
		return t.UnixMilli()
	}
	return cmp.Compare(at(a), at(b))
}

func presentLabel(n *wfNode, wfName string) string {
	switch {
	case wfName != "" && (n.name == wfName+".onExit" || n.display == wfName+".onExit"):
		return "Exit handler"
	case len(n.parents) == 0 && n.display == wfName && n.template != "":
		return n.template
	case n.typ != "StepGroup":
		return n.display
	}
	if step := stepGroupNumber(n); step > 0 {
		return fmt.Sprintf("Step %d", step)
	}
	return cond(len(n.children) > 1, "Parallel steps", "Workflow step")
}

func presentType(n *wfNode) string {
	switch {
	case n.typ == "StepGroup" && len(n.children) > 1:
		return fmt.Sprintf("Parallel · %d steps", len(n.children))
	case n.typ == "TaskGroup":
		return fmt.Sprintf("Fan-out · %d runs", len(n.children))
	}
	return wfTypeLabel(n.typ)
}

func wfTypeLabel(typ string) string {
	switch typ {
	case "Steps":
		return "Steps template"
	case "StepGroup":
		return "Step group"
	case "TaskGroup":
		return "Fan-out"
	case "Retry":
		return "Retry strategy"
	case "Skipped":
		return "Skipped step"
	}
	return typ
}

func stepGroupNumber(n *wfNode) int {
	m := wfStepIndex.FindStringSubmatch(n.name)
	if m == nil {
		return 0
	}
	i, _ := strconv.Atoi(m[1])
	return i + 1
}

// nameChildren calls the children of a fan-out or a retry by what sets them
// apart: their item, or their attempt.
func (m *wfModel) nameChildren(n *wfNode) {
	if n.typ == "Retry" {
		for _, id := range n.children {
			if it := wfIteration.FindStringSubmatch(m.byID[id].display); it != nil && it[1] == n.display && it[3] == "" {
				i, _ := strconv.Atoi(it[2])
				m.byID[id].label = fmt.Sprintf("Attempt %d", i+1)
			}
		}
		return
	}
	if n.typ != "TaskGroup" && n.typ != "StepGroup" || len(n.children) < 2 {
		return
	}
	var its [][]string
	for _, id := range n.children {
		it := wfIteration.FindStringSubmatch(m.byID[id].display)
		if it == nil || len(its) > 0 && its[0][1] != it[1] {
			return
		}
		its = append(its, it)
	}
	n.label = its[0][1]
	step := ""
	if s := stepGroupNumber(n); n.typ == "StepGroup" && s > 0 {
		step = fmt.Sprintf("Step %d · ", s)
	}
	n.shown = fmt.Sprintf("%sFan-out · %d runs", step, len(n.children))
	for i, id := range n.children {
		run, _ := strconv.Atoi(its[i][2])
		k := m.byID[id]
		k.label = cmp.Or(its[i][3], fmt.Sprintf("Run %d", run+1))
		k.shown = fmt.Sprintf("Run %d · %s", run+1, wfTypeLabel(k.typ))
	}
}

func (m *wfModel) count() {
	c := &m.counts
	for _, n := range m.nodes {
		c.nodes++
		pod := n.typ == "Pod"
		if pod {
			c.pods++
		}
		switch {
		case n.phase == "Succeeded":
			c.nodesOK++
			c.podsOK += cond(pod, 1, 0)
		case failedPhase(n.phase):
			c.nodesFailed++
			c.podsFailed += cond(pod, 1, 0)
		case n.phase == "Running":
			c.nodesRunning++
			c.podsRunning += cond(pod, 1, 0)
		case n.phase == "Pending":
			c.podsPending += cond(pod, 1, 0)
		case n.phase == "Skipped" || n.phase == "Omitted":
			c.nodesSkipped++
		}
	}
}

// rows lists the nodes as a tree, each under the first parent that names it.
func (m *wfModel) rows() []wfRow {
	seen := map[string]bool{}
	var out []wfRow
	var visit func(n *wfNode, depth int)
	visit = func(n *wfNode, depth int) {
		if n == nil || seen[n.id] {
			return
		}
		seen[n.id] = true
		out = append(out, wfRow{n, depth})
		for _, id := range n.children {
			visit(m.byID[id], depth+1)
		}
	}
	for _, n := range m.roots {
		visit(n, 0)
	}
	for _, n := range m.nodes {
		visit(n, 0)
	}
	return out
}

// preview is the start of a large workflow plus the way to what failed, or
// to what runs now.
func (m *wfModel) preview(rows []wfRow) []wfRow {
	if len(rows) <= 40 {
		return rows
	}
	out := slices.Clone(rows[:40])
	in, at := map[string]bool{}, map[string]wfRow{}
	for _, r := range out {
		in[r.node.id] = true
	}
	for _, r := range rows {
		at[r.node.id] = r
	}
	var focus []*wfNode
	for _, n := range m.nodes {
		if failedPhase(n.phase) && (n.typ == "Pod" || n.typ == "Suspend" || n.typ == "Skipped" || n.typ == "Container" || n.message != "") {
			focus = append(focus, n)
		}
	}
	if len(focus) == 0 {
		for _, n := range m.nodes {
			if n.phase == "Running" || n.phase == "Pending" {
				focus = append(focus, n)
			}
		}
	}
	for _, n := range focus[:min(12, len(focus))] {
		var path []*wfNode
		seen := map[string]bool{}
		for cur := n; cur != nil && !seen[cur.id]; {
			seen[cur.id] = true
			path = append(path, cur)
			var parent *wfNode
			for _, id := range cur.parents {
				if x := m.byID[id]; parent == nil || compareStarts(x.started, parent.started) < 0 {
					parent = x
				}
			}
			cur = parent
		}
		slices.Reverse(path)
		for _, x := range path {
			if r, ok := at[x.id]; ok && !in[x.id] {
				in[x.id] = true
				out = append(out, r)
			}
		}
	}
	return out
}

func wfPhaseTone(phase string) Tone {
	switch phase {
	case "Succeeded":
		return ToneHealthy
	case "Failed", "Error":
		return ToneUnhealthy
	case "Running", "Pending":
		return ToneDegraded
	}
	return ToneNeutral
}

func wfVerb(phase string) string {
	switch phase {
	case "Succeeded":
		return "succeeded"
	case "Failed":
		return "failed"
	case "Error":
		return "errored"
	case "Skipped", "Omitted":
		return "skipped"
	}
	return "finished"
}

func (m *wfModel) steps(wf map[string]any) []runStep {
	var out []runStep
	add := func(at, label, detail string, tone Tone, plain bool) {
		if at != "" {
			out = append(out, runStep{at, label, detail, tone, plain})
		}
	}
	add(str(wf, "metadata", "annotations", "workflows.argoproj.io/scheduled-time"), "Scheduled", "", ToneNeutral, true)
	add(str(wf, "status", "startedAt"), "Workflow started", "", ToneNeutral, true)
	said := map[string]bool{}
	for _, n := range m.nodes {
		if wfActivity[n.typ] && failedPhase(n.phase) && n.message != "" {
			said[n.message] = true
		}
	}
	for _, n := range m.nodes {
		if !wfActivity[n.typ] {
			if !failedPhase(n.phase) || n.message == "" {
				continue
			}
			if n.typ == "Container" && said[n.message] || n.typ != "Container" && m.failedBelow(n) {
				continue
			}
		}
		tone := wfPhaseTone(n.phase)
		add(n.started, n.label+" started", n.shown, tone, false)
		add(n.finished, n.label+" "+wfVerb(n.phase), cmp.Or(n.message, n.shown), tone, false)
	}
	phase := str(wf, "status", "phase")
	add(str(wf, "status", "finishedAt"), "Workflow "+wfVerb(phase), "", wfPhaseTone(phase), false)
	slices.SortStableFunc(out, func(a, b runStep) int { return compareStarts(a.at, b.at) })
	return out
}

func (m *wfModel) failedBelow(n *wfNode) bool {
	queue, seen := slices.Clone(n.children), map[string]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		k := m.byID[id]
		if seen[id] || k == nil {
			continue
		}
		seen[id] = true
		if wfActivity[k.typ] && failedPhase(k.phase) {
			return true
		}
		queue = append(queue, k.children...)
	}
	return false
}

func templateRefOf(obj map[string]any, key, ns string, task bool) *wfTemplateRef {
	name := str(obj, key, "name")
	if name == "" {
		return nil
	}
	cluster, _ := dig(obj, key, "clusterScope").(bool)
	return &wfTemplateRef{name: name, namespace: cond(cluster, "", ns), cluster: cluster, task: task}
}

// workflowRefs are the templates a Workflow takes its definition or its tasks
// from, each once.
func workflowRefs(wf map[string]any, ns string, nodes map[string]any, ids []string) []wfTemplateRef {
	var out []wfTemplateRef
	add := func(r *wfTemplateRef) {
		if r != nil && !slices.Contains(out, *r) {
			out = append(out, *r)
		}
	}
	spec, _ := wf["spec"].(map[string]any)
	add(templateRefOf(spec, "workflowTemplateRef", ns, false))
	if stored, _ := dig(wf, "status", "storedWorkflowTemplateSpec").(map[string]any); len(stored) > 0 {
		spec = stored
	}
	for _, t := range list(spec, "templates") {
		for _, task := range templateTasks(t) {
			add(templateRefOf(task, "templateRef", ns, true))
		}
	}
	for _, id := range ids {
		n, _ := nodes[id].(map[string]any)
		add(templateRefOf(n, "templateRef", ns, true))
	}
	return out
}

// templateTasks are the DAG tasks and the steps of a template.
func templateTasks(t map[string]any) []map[string]any {
	out := list(t, "dag", "tasks")
	groups, _ := t["steps"].([]any)
	for _, g := range groups {
		steps, _ := g.([]any)
		for _, s := range steps {
			if m, ok := s.(map[string]any); ok {
				out = append(out, m)
			}
		}
	}
	return out
}

func (m *wfModel) podText(run *batchRun) string {
	total, running, ok, failed, pending := run.PodTotal, run.PodRunning, run.PodSucceeded, run.PodFailed, run.PodPending
	if m != nil {
		c := m.counts
		total, running, ok, failed, pending = c.pods, c.podsRunning, c.podsOK, c.podsFailed, c.podsPending
	}
	if total == 0 {
		return ""
	}
	return cmp.Or(countWords([]int{running, ok, failed, pending},
		[]string{cond(run.Kind == "jobs", "active", "running"), "succeeded", "failed", "pending"}), fmt.Sprintf("%d total", total))
}

func (m *wfModel) nodeText() string {
	if m == nil || m.counts.nodes == 0 {
		return ""
	}
	c := m.counts
	return cmp.Or(countWords([]int{c.nodesRunning, c.nodesOK, c.nodesFailed, c.nodesSkipped},
		[]string{"running", "succeeded", "failed", "skipped"}), fmt.Sprintf("%d total", c.nodes))
}

func countWords(ns []int, words []string) string {
	var parts []string
	for i, n := range ns {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, words[i]))
		}
	}
	return strings.Join(parts, " · ")
}

func (m *wfModel) resourceText() string {
	if m == nil || len(m.resources) == 0 {
		return ""
	}
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(m.resources)) {
		parts = append(parts, k+": "+runSpan(time.Duration(m.resources[k]*float64(time.Second))))
	}
	return strings.Join(parts, " · ")
}
