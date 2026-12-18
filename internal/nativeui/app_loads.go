package nativeui

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// What the open application reads besides the list, as the web host
// (web/src/components/applications/ApplicationsView.tsx) does.

const appHistoryEventLimit = 10_000

// AppTopology reads the resources graph with ReplicaSets kept, which the
// application's graph folds itself.
func (c *Client) AppTopology(ctx context.Context, namespaces []string) (Topology, error) {
	q := nsQuery(namespaces)
	q.Set("view", topoResources)
	q.Set("includeReplicaSets", "true")
	var out Topology
	err := c.do(ctx, http.MethodGet, "/topology", q, &out)
	return out, err
}

// appWorkloadNamespaces are the namespaces the app's workloads run in.
func appWorkloadNamespaces(r *appRow) []string {
	var out []string
	for _, w := range r.Workloads {
		if w.Namespace != "" && !slices.Contains(out, w.Namespace) {
			out = append(out, w.Namespace)
		}
	}
	slices.Sort(out)
	return out
}

// appHistoryNamespaces adds the deployment source's namespace.
func appHistoryNamespaces(r *appRow) []string {
	out := appWorkloadNamespaces(r)
	if r.SourceRef != nil && r.SourceRef.Namespace != "" && !slices.Contains(out, r.SourceRef.Namespace) {
		out = append(out, r.SourceRef.Namespace)
		slices.Sort(out)
	}
	return out
}

// appCompleteInventory says the list covers every application: no namespace
// is picked and the caller's access hides none.
func (a *App) appCompleteInventory() bool {
	v := a.apps
	return len(a.selectedNamespaces()) == 0 && v.data.Access != nil && !v.data.Access.Restricted
}

// appIssueNamespaces are the namespaces the app's issues are read in: with
// the full inventory, also those of the objects it uses.
func (a *App) appIssueNamespaces(r *appRow) []string {
	out := appWorkloadNamespaces(r)
	if !a.appCompleteInventory() || r.Relationships == nil {
		return out
	}
	for _, refs := range appRelRefLists(r.Relationships) {
		for _, ref := range refs {
			if ref.Namespace != "" && !slices.Contains(out, ref.Namespace) {
				out = append(out, ref.Namespace)
			}
		}
	}
	slices.Sort(out)
	return out
}

func appRelRefLists(rel *appRelationships) [][]appResourceRef {
	return [][]appResourceRef{rel.ServiceRefs, rel.IngressRefs, rel.RouteRefs, rel.ConfigRefs, rel.ScalerRefs, rel.StorageRefs, rel.PDBRefs, rel.NetworkPolicyRefs}
}

// refreshOpenApplication reads again what the open application shows.
func (a *App) refreshOpenApplication() {
	v := a.apps
	r := v.openRow()
	if r == nil {
		return
	}
	a.loadAppHistory()
	a.loadAppIssues(r)
	switch v.tab {
	case "topology":
		a.loadAppTopology(r)
		a.loadAppInventory(r)
	case "timeline", "deploys":
		a.loadAppTopology(r)
		a.loadAppEvents(r)
	}
}

func (a *App) selectAppTab(r *appRow, tab string) {
	v := a.apps
	v.tab = tab
	switch tab {
	case "topology":
		a.loadAppTopology(r)
		a.loadAppInventory(r)
	case "timeline", "deploys":
		a.loadAppHistory()
		a.loadAppTopology(r)
		a.loadAppEvents(r)
	case "cost":
		a.loadAppCost(r)
	}
}

func (a *App) loadAppHistory() {
	v := a.apps
	r := v.openRow()
	if r == nil {
		return
	}
	v.histGen++
	gen, key, nss := v.histGen, r.Key, appHistoryNamespaces(r)
	go func() {
		h, err := a.client.ApplicationHistory(context.Background(), key, nss)
		a.post(func() {
			if gen != v.histGen {
				return
			}
			if err != nil {
				log.Printf("[nativeui] Failed to read the history of application %s: %v", key, err)
				v.historyErr = err
				return
			}
			v.history, v.historyErr, v.historyFor = &h, nil, key
		})
	}()
}

func (a *App) loadAppIssues(r *appRow) {
	v := a.apps
	v.issGen++
	gen, key, nss := v.issGen, r.Key, a.appIssueNamespaces(r)
	if v.issuesFor != key {
		v.issues, v.issuesErr = nil, nil
	}
	go func() {
		d, err := a.client.Issues(context.Background(), nss)
		a.post(func() {
			if gen != v.issGen {
				return
			}
			v.issuesFor = key
			if err != nil {
				log.Printf("[nativeui] Failed to read the issues of application %s: %v", key, err)
				v.issuesErr = err
				return
			}
			v.issues, v.issuesErr = &d, nil
		})
	}()
}

func (a *App) loadAppTopology(r *appRow) {
	v := a.apps
	nss := appWorkloadNamespaces(r)
	if len(nss) == 0 {
		return
	}
	if v.topo == nil || v.topoFor != r.Key {
		tv := newTopoView()
		tv.object, tv.mode = true, groupNamespace
		v.topo, v.topoFor = tv, r.Key
	}
	tv, key := v.topo, r.Key
	seeds := slices.Clone(r.Workloads)
	tv.gen++
	gen := tv.gen
	tv.loading = true
	go func() {
		t, err := a.client.AppTopology(context.Background(), nss)
		a.post(func() {
			if v.topo != tv || gen != tv.gen {
				return
			}
			tv.loading, tv.loaded, tv.err = false, true, err
			if err != nil {
				log.Printf("[nativeui] Failed to read the topology of application %s: %v", key, err)
				return
			}
			tv.data = appScopedTopology(t, seeds)
			v.owners, v.colors = appTagOwnership(tv.data, seeds)
			a.arrangeTopology(tv)
			if v.tab == "timeline" || v.tab == "deploys" {
				// The owner tree decides which runtime events are the app's.
				if row := v.openRow(); row != nil && row.Key == key && v.eventsLoaded {
					v.eventsFor = ""
				}
			}
		})
	}()
}

// appScopedTopology is the union of each workload's surroundings, the
// application graph the web UI draws.
func appScopedTopology(t Topology, seeds []appWorkload) Topology {
	out := t
	out.Nodes, out.Edges, out.Warnings = nil, nil, nil
	nodes, edges := map[string]bool{}, map[string]bool{}
	for _, w := range seeds {
		n := neighborhoodOf(t, w.Kind, w.Group, w.Namespace, w.Name)
		for _, x := range n.Nodes {
			if !nodes[x.ID] {
				nodes[x.ID] = true
				out.Nodes = append(out.Nodes, x)
			}
		}
		for _, e := range n.Edges {
			if k := e.Source + "\x00" + e.Target + "\x00" + e.Type; !edges[k] {
				edges[k] = true
				out.Edges = append(out.Edges, e)
			}
		}
		for _, warn := range n.Warnings {
			if warn != "No topology nodes matched this selection." && !slices.Contains(out.Warnings, warn) {
				out.Warnings = append(out.Warnings, warn)
			}
		}
	}
	for _, w := range t.Warnings {
		if !slices.Contains(out.Warnings, w) {
			out.Warnings = append(out.Warnings, w)
		}
	}
	return out
}

func (a *App) loadAppEvents(r *appRow) {
	v := a.apps
	v.evGen++
	gen, key, nss := v.evGen, r.Key, appHistoryNamespaces(r)
	go func() {
		now := time.Now()
		b, err := a.client.Timeline(context.Background(), time.UnixMilli(0), now.Add(timelineClockSlack), nss, appHistoryEventLimit)
		a.post(func() {
			if gen != v.evGen {
				return
			}
			v.eventsLoaded = true
			if err != nil {
				log.Printf("[nativeui] Failed to read the runtime history of application %s: %v", key, err)
				v.eventsErr = err
				return
			}
			v.eventsErr, v.eventsTrunc = nil, b.Truncated
			v.events = v.events[:0]
			for i := range b.Events {
				v.events = append(v.events, &b.Events[i])
			}
			v.eventsFor = ""
		})
	}()
}

// appEvents are the runtime events of the application: those of every owner
// tree whose root belongs to it (eventsForApplication), newest first.
func (a *App) appEvents(r *appRow) []*TimelineEvent {
	v := a.apps
	var topo *Topology
	if v.topo != nil && v.topoFor == r.Key && v.topo.loaded && v.topo.err == nil {
		topo = &v.topo.data
	}
	idx := buildAppIndex([]appRow{*r})
	seen := map[string]bool{}
	var out []*TimelineEvent
	for _, l := range buildLanes(v.events, topo, nil, groupByOwner) {
		if _, _, _, ok := idx.member(l); !ok {
			continue
		}
		for _, e := range l.all {
			if !seen[e.ID] {
				seen[e.ID] = true
				out = append(out, e)
			}
		}
	}
	slices.SortStableFunc(out, func(x, y *TimelineEvent) int {
		return cmp.Or(y.Timestamp.Compare(x.Timestamp), cmp.Compare(y.Seq, x.Seq), strings.Compare(x.ID, y.ID))
	})
	return out
}

// appIssuesFor is appIssuesForApplication: the issues the inventory gives to
// this application, and those whose evidence names one of its workloads.
func (a *App) appIssuesFor(r *appRow, issues []issuesapi.Issue) []issuesapi.Issue {
	if len(issues) == 0 {
		return nil
	}
	owner := appIssueOwner(a.apps.data.Applications, a.appCompleteInventory())
	key := func(group, kind, ns, name string) string {
		return strings.ToLower(group) + "|" + strings.ToLower(kind) + "|" + ns + "|" + name
	}
	workloads := map[string]bool{}
	for _, w := range r.Workloads {
		workloads[key(appCanonicalGroup(w.Kind, w.Group), w.Kind, w.Namespace, w.Name)] = true
	}
	var out []issuesapi.Issue
	seen := map[string]bool{}
	for _, is := range issues {
		match := owner(is) == r.Key
		if !match {
			for _, ref := range appIssueRefs(is) {
				if workloads[key(appCanonicalGroup(ref.Kind, ref.Group), ref.Kind, ref.Namespace, ref.Name)] {
					match = true
					break
				}
			}
		}
		if !match || seen[is.ID] {
			continue
		}
		seen[is.ID] = true
		out = append(out, is)
	}
	return out
}

func appIssueRefs(is issuesapi.Issue) []issuesapi.Ref {
	refs := []issuesapi.Ref{{Group: is.Group, Kind: is.Kind, Namespace: is.Namespace, Name: is.Name}}
	if is.Owner.Kind != "" {
		refs = append(refs, is.Owner)
	}
	if is.IncidentParent != nil {
		refs = append(refs, is.IncidentParent.Ref)
	}
	refs = append(refs, is.Members...)
	if is.DiagnosticContext != nil {
		for _, f := range is.DiagnosticContext.Facts {
			refs = append(refs, f.Refs...)
			for _, rel := range f.RelatedIssues {
				refs = append(refs, rel.Ref)
			}
		}
	}
	return refs
}

// appCanonicalGroup names the API group of the built-in kinds the
// applications carry, so a ref without one still matches.
func appCanonicalGroup(kind, group string) string {
	if group != "" {
		return group
	}
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet":
		return "apps"
	case "Job", "CronJob":
		return "batch"
	case "HorizontalPodAutoscaler":
		return "autoscaling"
	case "PodDisruptionBudget":
		return "policy"
	case "Ingress", "NetworkPolicy":
		return "networking.k8s.io"
	}
	return ""
}

// appIssueOwner is buildIssueAppIndex: the one application an issue belongs
// to, or "" when it is shared or can't be told.
func appIssueOwner(apps []appRow, complete bool) func(issuesapi.Issue) string {
	refKey := func(kind, group, ns, name string) string {
		return appCanonicalGroup(kind, group) + "/" + kind + "/" + ns + "/" + name
	}
	const shared = "\x00"
	owners := map[string]string{}
	workloads := map[string]bool{}
	add := func(k, app string) {
		if prev, ok := owners[k]; !ok {
			owners[k] = app
		} else if prev != app {
			owners[k] = shared
		}
	}
	for _, r := range apps {
		for _, w := range r.Workloads {
			k := refKey(w.Kind, w.Group, w.Namespace, w.Name)
			add(k, r.Key)
			workloads[k] = true
		}
	}
	incompleteAny := false
	fields := []struct {
		refs  func(*appRelationships) []appResourceRef
		total func(*appRelationships) (int, bool)
	}{
		{func(r *appRelationships) []appResourceRef { return r.ServiceRefs }, func(r *appRelationships) (int, bool) { return len(r.Services), false }},
		{func(r *appRelationships) []appResourceRef { return r.IngressRefs }, func(r *appRelationships) (int, bool) { return len(r.Ingresses), false }},
		{func(r *appRelationships) []appResourceRef { return r.RouteRefs }, func(r *appRelationships) (int, bool) { return len(r.Routes), false }},
		{func(r *appRelationships) []appResourceRef { return r.ConfigRefs }, func(r *appRelationships) (int, bool) { return r.Configs, true }},
		{func(r *appRelationships) []appResourceRef { return r.ScalerRefs }, func(r *appRelationships) (int, bool) { return r.Scalers, true }},
		{func(r *appRelationships) []appResourceRef { return r.StorageRefs }, func(r *appRelationships) (int, bool) { return r.Storage, true }},
		{func(r *appRelationships) []appResourceRef { return r.PDBRefs }, func(r *appRelationships) (int, bool) { return r.PDBs, true }},
		{func(r *appRelationships) []appResourceRef { return r.NetworkPolicyRefs }, func(r *appRelationships) (int, bool) { return r.NetworkPolicies, true }},
	}
	for _, f := range fields {
		incomplete := map[string]bool{}
		for _, r := range apps {
			if r.Relationships == nil {
				continue
			}
			n := len(f.refs(r.Relationships))
			count, total := f.total(r.Relationships)
			// The server caps each ref list at 20; a name list as long as the
			// cap cannot prove it is whole.
			if count > n || (!total && n >= 20) {
				incomplete[r.Key] = true
			}
		}
		if len(incomplete) > 0 {
			incompleteAny = true
		}
		for _, r := range apps {
			if r.Relationships == nil {
				continue
			}
			other := len(incomplete) > 1 || (len(incomplete) == 1 && !incomplete[r.Key])
			for _, ref := range f.refs(r.Relationships) {
				k := refKey(ref.Kind, ref.Group, ref.Namespace, ref.Name)
				add(k, r.Key)
				if other && !workloads[k] {
					owners[k] = shared
				}
			}
		}
	}
	return func(is issuesapi.Issue) string {
		if is.GroupingScope == "node" || (is.Kind == "Node" && is.Group == "") {
			return ""
		}
		subject := refKey(is.Kind, is.Group, is.Namespace, is.Name)
		app, ok := owners[subject]
		if app == shared || (!ok && incompleteAny) {
			return ""
		}
		workloadSubject := is.GroupingScope == "workload" && workloads[subject]
		if !workloadSubject && (!complete || is.MembersTruncated) {
			return ""
		}
		for _, m := range is.Members {
			ma, mok := owners[refKey(m.Kind, m.Group, m.Namespace, m.Name)]
			if !mok && workloadSubject {
				continue
			}
			if !mok || ma == shared || (app != "" && app != ma) {
				return ""
			}
			app = ma
		}
		return app
	}
}
