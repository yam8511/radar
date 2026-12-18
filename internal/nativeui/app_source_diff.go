package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The application graph's "Source differences" (layerDeploymentInventory in
// packages/k8s-ui/src/utils/application-topology.ts): what the deployment
// source declares that the cluster doesn't run, and what runs beside it that
// the source doesn't declare.

// appMaxSourceOnly is how many source-only resources are listed one by one
// before the legend sums them up by kind.
const appMaxSourceOnly = 12

// appInvNode is one resource a deployment source declares or generated.
type appInvNode struct {
	id, kind, group, namespace, name string
	declared                         bool
}

// appInventory is what the open application's deployment source holds.
type appInventory struct {
	key      string
	nodes    []appInvNode
	complete bool
}

// appSourceDiff is the legend's section: source-only and runtime-only.
type appSourceDiff struct {
	managedOnly []appInvNode
	summary     string
	runtimeOnly int
}

type appGitOpsTree struct {
	Nodes []struct {
		ID  string `json:"id"`
		Ref struct {
			Group     string `json:"group"`
			Kind      string `json:"kind"`
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		} `json:"ref"`
		Role string `json:"role"`
	} `json:"nodes"`
	Warnings []string `json:"warnings"`
}

func (c *Client) GitOpsTree(ctx context.Context, kind, group, namespace, name string, namespaces []string) (appGitOpsTree, error) {
	q := nsQuery(namespaces)
	if group != "" {
		q.Set("group", group)
	}
	var out appGitOpsTree
	err := c.do(ctx, http.MethodGet, objectPath("/gitops/tree", kind, namespace, name), q, &out)
	return out, err
}

// appInventoryFromGitOps is deploymentInventoryFromGitOps: the declared and
// generated resources of the tree; any warning makes it incomplete.
func appInventoryFromGitOps(t appGitOpsTree) appInventory {
	inv := appInventory{complete: len(t.Warnings) == 0}
	for _, n := range t.Nodes {
		if n.Role != "declared" && n.Role != "generated" {
			continue
		}
		inv.nodes = append(inv.nodes, appInvNode{id: n.ID, kind: n.Ref.Kind, group: n.Ref.Group, namespace: n.Ref.Namespace, name: n.Ref.Name, declared: n.Role == "declared"})
	}
	return inv
}

// appInventoryFromHelm is deploymentInventoryFromHelm: a release's manifest
// never says what else runs beside it, so it is never complete.
func appInventoryFromHelm(rs []HelmResource) appInventory {
	inv := appInventory{}
	for _, r := range rs {
		inv.nodes = append(inv.nodes, appInvNode{id: "helm/" + strings.ToLower(r.Kind) + "/" + r.Namespace + "/" + r.Name,
			kind: r.Kind, group: apiGroup(r.APIVersion), namespace: r.Namespace, name: r.Name, declared: true})
	}
	return inv
}

func appInvIdentity(kind, group, namespace, name string) string {
	g := ""
	if group != "" && !isBuiltinAPIGroup(group) {
		g = strings.ToLower(group)
	}
	return g + "/" + strings.ToLower(kind) + "/" + namespace + "/" + name
}

var appGeneratedRuntimeKinds = map[string]bool{"pod": true, "podgroup": true, "replicaset": true}

// appLayerInventory compares the application graph with the source's inventory.
func appLayerInventory(t Topology, inv appInventory) appSourceDiff {
	byID := map[string]appInvNode{}
	for _, n := range inv.nodes {
		byID[appInvIdentity(n.kind, n.group, n.namespace, n.name)] = n
	}
	matched := map[string]bool{}
	var out appSourceDiff
	for _, n := range t.Nodes {
		if n.Kind == "PodGroup" || n.Kind == "Internet" {
			continue
		}
		group := topoNodeGroup(n)
		if group == "" {
			group, _ = n.Data["sourceGroup"].(string)
		}
		if m, ok := byID[appInvIdentity(topoResourceKind(n), group, n.namespace(), n.Name)]; ok {
			matched[m.id] = true
			continue
		}
		if !inv.complete || appGeneratedRuntimeKinds[strings.ToLower(n.Kind)] {
			continue
		}
		out.runtimeOnly++
	}
	for _, n := range inv.nodes {
		if n.declared && !matched[n.id] {
			out.managedOnly = append(out.managedOnly, n)
		}
	}
	if len(out.managedOnly) > appMaxSourceOnly {
		out.summary = appSummarizeInventory(out.managedOnly)
	}
	return out
}

func appCountNoun(n int, noun string) string {
	return fmt.Sprintf("%d %s", n, cond(n == 1, noun, englishPlural(noun)))
}

// appSummarizeInventory names the two commonest kinds and counts the rest.
func appSummarizeInventory(nodes []appInvNode) string {
	counts := map[string]int{}
	for _, n := range nodes {
		counts[n.kind]++
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	slices.SortFunc(kinds, func(x, y string) int { return cmp.Or(counts[y]-counts[x], strings.Compare(x, y)) })
	kinds = kinds[:min(2, len(kinds))]
	var parts []string
	sum := 0
	for _, k := range kinds {
		parts = append(parts, appCountNoun(counts[k], k))
		sum += counts[k]
	}
	if len(nodes) > sum {
		parts = append(parts, fmt.Sprintf("%d more", len(nodes)-sum))
	}
	return strings.Join(parts, " · ")
}

// appSourceInventoryLabel is sourceInventoryLabel.
func appSourceInventoryLabel(s *appSourceRef) string {
	switch {
	case s.Type == "helm":
		return "Helm"
	case s.Tool == "argocd" || strings.ToLower(s.Kind) == "application":
		return "Argo CD"
	case s.Tool == "fluxcd":
		return "Flux"
	}
	return "GitOps"
}

func appInventoryKey(r *appRow) string {
	s := r.SourceRef
	if s == nil {
		return ""
	}
	return r.Key + "\x00" + s.Type + "/" + s.Group + "/" + s.Kind + "/" + s.Namespace + "/" + s.Name
}

// loadAppInventory reads what the application's deployment source holds, as
// the web host does while the application's Topology is open.
func (a *App) loadAppInventory(r *appRow) {
	v := a.apps
	s := r.SourceRef
	if s == nil || (s.Type != "gitops" && s.Type != "helm") {
		return
	}
	key := appInventoryKey(r)
	if v.inventory != nil && v.inventory.key != key {
		v.inventory = nil
	}
	v.invGen++
	gen, src, nss := v.invGen, *s, appHistoryNamespaces(r)
	go func() {
		var inv appInventory
		var err error
		if src.Type == "gitops" {
			var t appGitOpsTree
			t, err = a.client.GitOpsTree(context.Background(), src.Kind, src.Group, src.Namespace, src.Name, nss)
			inv = appInventoryFromGitOps(t)
		} else {
			var d HelmReleaseDetail
			d, err = a.client.HelmRelease(context.Background(), src.Namespace, src.Name)
			inv = appInventoryFromHelm(d.Resources)
		}
		a.post(func() {
			if gen != v.invGen {
				return
			}
			if err != nil {
				// Without the inventory the legend has no differences to show.
				log.Printf("[nativeui] Failed to read the deployment source %s %s/%s: %v", src.Kind, src.Namespace, src.Name, err)
				v.inventory = nil
				return
			}
			inv.key = key
			v.inventory = &inv
		})
	}()
}

// appSourceDiffOf is the open application's source differences, or false
// when there are none to show.
func (a *App) appSourceDiffOf(r *appRow) (appSourceDiff, bool) {
	v := a.apps
	if r.SourceRef == nil || v.inventory == nil || v.inventory.key != appInventoryKey(r) || v.topo == nil || v.topoFor != r.Key || !v.topo.loaded {
		return appSourceDiff{}, false
	}
	d := appLayerInventory(v.topo.data, *v.inventory)
	return d, len(d.managedOnly)+d.runtimeOnly > 0
}

// appSourceDiffSection is the legend's "Source differences".
func (a *App) appSourceDiffSection(c *ui.Context, p *palette, src *appSourceRef, d appSourceDiff) {
	label := appSourceInventoryLabel(src)
	ui.Column(c.Key("source-diff")).Padding(10, 12).Gap(6).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Text(c, "SOURCE DIFFERENCES").FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3)
		ui.Column(c).Gap(4).Children(func() {
			if n := len(d.managedOnly); n > 0 {
				ui.Row(c.Key("managed-only")).Gap(8).Padding(4, 6).AlignItems(ui.Center).Children(func() {
					icon := lucide.Layers()
					if src.Type == "gitops" {
						icon = kindIcon(src.Kind, src.Group)
					}
					ui.Icon(c, icon).FontSize(14).TextColor(p.Text3).Shrink(0)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, fmt.Sprintf("%d only in %s", n, label)).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
						if d.summary != "" {
							ui.Text(c, d.summary).FontSize(10).TextColor(p.Text3).Wrap().MinWidth(0).MarginTop(2)
						}
					})
					if a.iconButton(c.Key("open-source"), lucide.ExternalLink(), "Open "+label+" view", p.Text3) {
						a.appOpenSource(src)
					}
				})
			}
			if d.runtimeOnly > 0 {
				ui.Row(c.Key("runtime-only")).Gap(8).Padding(4, 6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Radio()).FontSize(14).TextColor(p.Text3).Shrink(0)
					ui.Text(c, appCountNoun(d.runtimeOnly, "runtime-only resource")).FontSize(12).TextColor(p.Text2)
				})
			}
		})
	})
}
