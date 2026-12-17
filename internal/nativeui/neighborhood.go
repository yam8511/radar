package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/resourceid"
)

// One object's surroundings in the cluster's graph, the rules of
// packages/k8s-ui/src/utils/topology-neighborhood.ts: what it owns is walked,
// the way in through a Service is walked up, and everything it shares with
// other workloads is shown without going through it.

const (
	batchRunLimit     = 8
	jobSetMemberLimit = 24
)

func (n TopoNode) group() string {
	g, _, ok := strings.Cut(n.text("apiVersion"), "/")
	return cond(ok, g, "")
}

func (n TopoNode) resourceKind() string { return firstNonEmpty(n.text("resourceKind"), n.Kind) }

func templateKind(k string) bool { return k == "WorkflowTemplate" || k == "ClusterWorkflowTemplate" }

type fanout struct {
	allowed             map[string]bool
	total               int
	kind                string
	active, activeShown int
	members             bool
}

func runOf(n TopoNode) string {
	phase := n.text("phase")
	switch {
	case phase == "Running" || phase == "Pending" || n.num("active") > 0:
		return "active"
	case phase == "Failed" || phase == "Error" || n.Status == "unhealthy":
		return "failed"
	case phase == "Succeeded" || n.Status == "healthy" || n.num("succeeded") > 0:
		return "succeeded"
	case n.Kind == "Job" && n.text("completionTime") == "":
		return "active"
	}
	return "other"
}

func nodeRunTime(n TopoNode) time.Time {
	for _, k := range []string{"startedAt", "finishedAt", "startTime", "completionTime", "creationTimestamp"} {
		if t, err := time.Parse(time.RFC3339, n.text(k)); err == nil {
			return t
		}
	}
	return time.Time{}
}

func newestRunFirst(a, b TopoNode) int {
	return cmp.Or(nodeRunTime(b).Compare(nodeRunTime(a)), cmp.Compare(b.Name, a.Name))
}

// representativeRuns are the runs under way, and the last that failed and the
// last that did not.
func representativeRuns(sorted []TopoNode) []TopoNode {
	var out []TopoNode
	for _, n := range sorted {
		if runOf(n) == "active" {
			out = append(out, n)
		}
	}
	if len(out) > batchRunLimit {
		out = append(slices.Clone(out[:batchRunLimit-1]), out[len(out)-1])
	}
	for _, want := range []string{"failed", "succeeded"} {
		if i := slices.IndexFunc(sorted, func(n TopoNode) bool { return runOf(n) == want }); i >= 0 {
			out = append(out, sorted[i])
		}
	}
	if len(out) == 0 && len(sorted) > 0 {
		out = sorted[:1]
	}
	return out
}

type neighborhood struct {
	byID map[string]TopoNode
	adj  map[string][]TopoEdge
}

func (h *neighborhood) templateRun(e TopoEdge) bool {
	to := h.byID[e.Target].Kind
	return e.Type == "configures" && templateKind(h.byID[e.Source].Kind) && (to == "Workflow" || to == "CronWorkflow")
}

func (h *neighborhood) batchRun(e TopoEdge) bool {
	from, to := h.byID[e.Source].Kind, h.byID[e.Target].Kind
	if e.Type == "manages" {
		return (from == "CronJob" || from == "ScaledJob") && to == "Job" || from == "CronWorkflow" && to == "Workflow"
	}
	return h.templateRun(e)
}

func (h *neighborhood) jobSetMember(e TopoEdge) bool {
	from, to := h.byID[e.Source], h.byID[e.Target]
	return e.Type == "manages" && e.SkipIfKindVisible == "" &&
		from.Kind == "JobSet" && from.group() == "jobset.x-k8s.io" && to.Kind == "Job" && to.group() == "batch"
}

func (h *neighborhood) targets(id string, keep func(TopoEdge) bool) []TopoNode {
	var out []TopoNode
	for _, e := range h.adj[id] {
		if e.Source == id && keep(e) {
			if n, ok := h.byID[e.Target]; ok {
				out = append(out, n)
			}
		}
	}
	return out
}

func (h *neighborhood) limits() map[string]fanout {
	out := map[string]fanout{}
	for id := range h.adj {
		if members := h.targets(id, h.jobSetMember); len(members) > jobSetMemberLimit {
			rank := func(n TopoNode) int {
				if n.Status == "unhealthy" {
					return 0
				}
				return cond(runOf(n) == "active", 1, 2)
			}
			slices.SortFunc(members, func(a, b TopoNode) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Name, b.Name)) })
			out[id] = fanout{allowed: nodeIDs(members[:jobSetMemberLimit]), total: len(members), kind: "Job", members: true}
			continue
		}
		runs := h.targets(id, h.batchRun)
		if len(runs) <= batchRunLimit {
			continue
		}
		slices.SortFunc(runs, newestRunFirst)
		shown := representativeRuns(runs)
		active := func(ns []TopoNode) (n int) {
			for _, r := range ns {
				if runOf(r) == "active" {
					n++
				}
			}
			return n
		}
		out[id] = fanout{allowed: nodeIDs(shown), total: len(runs), kind: cond(runs[0].Kind == "Job", "Job", "Workflow"), active: active(runs), activeShown: active(shown)}
	}
	return out
}

func nodeIDs(ns []TopoNode) map[string]bool {
	out := make(map[string]bool, len(ns))
	for _, n := range ns {
		out[n.ID] = true
	}
	return out
}

func nodeKindGroup(kind, group string) string {
	if group == "" {
		for _, b := range resourceid.Builtins {
			if b.Kind == kind {
				return b.Group
			}
		}
	}
	return group
}

// neighborhoodOf leaves what matters to one object. It is empty, with a
// warning, when the graph does not have the object.
func neighborhoodOf(t Topology, kind, group, namespace, name string) Topology {
	h := &neighborhood{byID: make(map[string]TopoNode, len(t.Nodes)), adj: map[string][]TopoEdge{}}
	keep := map[string]bool{}
	var queue []string
	for _, n := range t.Nodes {
		h.byID[n.ID] = n
		if n.resourceKind() == kind && n.Name == name && n.namespace() == namespace && nodeKindGroup(kind, n.group()) == nodeKindGroup(kind, group) {
			keep[n.ID] = true
			queue = append(queue, n.ID)
		}
	}
	out := t
	out.Warnings = slices.Clone(t.Warnings)
	if len(queue) == 0 {
		out.Nodes, out.Edges = nil, nil
		out.Warnings = append(out.Warnings, "No topology nodes matched this selection.")
		return out
	}
	for _, e := range t.Edges {
		h.adj[e.Source] = append(h.adj[e.Source], e)
		h.adj[e.Target] = append(h.adj[e.Target], e)
	}
	limits := h.limits()
	leaf := map[string]bool{}
	var capped []string
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if leaf[id] {
			continue
		}
		for _, e := range h.adj[id] {
			next := cond(e.Source == id, e.Target, e.Source)
			node, ok := h.byID[next]
			if !ok {
				continue
			}
			if f, limited := limits[id]; limited && e.Source == id {
				if f.members && e.SkipIfKindVisible != "" {
					continue
				}
				if (!f.members || h.jobSetMember(e)) && !f.allowed[next] {
					if !slices.Contains(capped, id) {
						capped = append(capped, id)
					}
					continue
				}
			}
			asLeaf := true
			switch {
			case e.Type == "manages":
				asLeaf = next == e.Source
			case e.Type == "exposes" && id == e.Source:
				// The Service's other targets are other workloads.
				continue
			case e.Type == "exposes":
				asLeaf = node.Kind != "Service"
			case e.Type == "routes-to":
			case h.templateRun(e) && e.Source == id:
				asLeaf = false
			}
			if !keep[next] {
				keep[next] = true
				leaf[next] = asLeaf
				queue = append(queue, next)
			}
			if asLeaf && node.Kind == "Secret" {
				for _, pe := range h.adj[next] {
					if from := h.byID[pe.Source]; pe.Type == "manages" && pe.Target == next && (from.Kind == "SealedSecret" || from.Kind == "Certificate") {
						if !keep[from.ID] {
							keep[from.ID], leaf[from.ID] = true, true
						}
					}
				}
			}
		}
	}
	out.Nodes, out.Edges = nil, nil
	present := map[string]bool{}
	for _, n := range t.Nodes {
		if keep[n.ID] {
			out.Nodes = append(out.Nodes, n)
			present[n.Kind] = true
		}
	}
	for _, e := range t.Edges {
		if keep[e.Source] && keep[e.Target] && (e.SkipIfKindVisible == "" || !present[e.SkipIfKindVisible]) {
			out.Edges = append(out.Edges, e)
		}
	}
	for _, id := range capped {
		f, n := limits[id], h.byID[id]
		if f.members {
			out.Warnings = append(out.Warnings, fmt.Sprintf("Topology view: showing %d of %d member Jobs of %s/%s, failed and active first. Find any member in the Overview's member list.", jobSetMemberLimit, f.total, n.Kind, n.Name))
			continue
		}
		note := "showing active and representative completed runs"
		if f.active > f.activeShown {
			note = fmt.Sprintf("showing the %d newest and oldest of %d active runs plus representative completed runs", f.activeShown-1, f.active)
		}
		out.Warnings = append(out.Warnings, fmt.Sprintf("Topology view: %s from %d retained %s runs for %s/%s. Use Run history for the full retained set.", note, f.total, f.kind, n.Kind, n.Name))
	}
	return out
}
