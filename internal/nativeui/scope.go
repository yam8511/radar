package nativeui

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

// NamespaceScope is GET /api/cluster/namespace-scope: what the user may pick
// from, and the pick the server remembers.
type NamespaceScope struct {
	Actives              []string             `json:"actives"`
	Context              string               `json:"context"`
	AccessChecked        bool                 `json:"accessChecked"`
	KubeconfigNamespace  string               `json:"kubeconfigNamespace"`
	AccessibleNamespaces []string             `json:"accessibleNamespaces"`
	DeniedNamespaces     []string             `json:"deniedNamespaces"`
	Authoritative        bool                 `json:"authoritative"`
	CanClearNamespace    bool                 `json:"canClearNamespace"`
	CacheScoped          bool                 `json:"cacheScoped"`
	CacheScopeNamespace  string               `json:"cacheScopeNamespace"`
	NamespaceRescope     bool                 `json:"namespaceRescope"`
	ListFailed           bool                 `json:"listFailed"`
	Collection           *NamespaceCollection `json:"collection"`
}

// NamespaceCollection says where Radar keeps the kinds it collects in only
// some namespaces.
type NamespaceCollection struct {
	Groups          []NamespaceCollectionGroup `json:"groups"`
	MayBeIncomplete bool                       `json:"mayBeIncomplete"`
}

type NamespaceCollectionGroup struct {
	Kinds []struct {
		Kind string `json:"kind"`
	} `json:"kinds"`
	Namespaces struct {
		Count int      `json:"count"`
		Names []string `json:"names"`
	} `json:"namespaces"`
}

// affects is whether the limit reaches the namespaces picked. With none
// picked the view is every namespace, so any narrowing counts.
func (n *NamespaceCollection) affects(picks []string) bool {
	if n == nil || len(n.Groups) == 0 {
		return false
	}
	if len(picks) == 0 {
		return true
	}
	for _, g := range n.Groups {
		if len(g.Namespaces.Names) < g.Namespaces.Count {
			return true
		}
		for _, p := range picks {
			if !slices.Contains(g.Namespaces.Names, p) {
				return true
			}
		}
	}
	return false
}

func (c *Client) NamespaceScope(ctx context.Context) (NamespaceScope, error) {
	var out NamespaceScope
	err := c.do(ctx, http.MethodGet, "/cluster/namespace-scope", nil, &out)
	return out, err
}

// SetNamespaces saves the pick. Re-pointing the one namespace a scoped cache
// watches reloads the cache, so it may take far longer than saving a filter.
func (c *Client) SetNamespaces(ctx context.Context, namespaces []string, rescope bool) (NamespaceScope, error) {
	var out NamespaceScope
	timeout := 15 * time.Second
	if rescope {
		timeout = 2 * time.Minute
	}
	if namespaces == nil {
		namespaces = []string{}
	}
	err := c.sendTimeout(ctx, timeout, http.MethodPost, "/cluster/namespace", nil, map[string]any{"namespaces": namespaces}, &out)
	return out, err
}

// namespacePick is the window's own choice of namespaces. The server's pick
// only starts it: another client's choice must not move this window.
type namespacePick struct {
	scope *NamespaceScope // nil until the server answered
	picks []string        // sorted; empty for every namespace
	// context is the one picks were made in, empty before the first answer.
	context string
	pending bool // a pick is being saved

	gen        int
	reload     bool // what the window shows waits for the answer
	retryDelay time.Duration
}

// ownsPick is whether the window keeps its own pick: not for a cache that
// watches one namespace, which every client shares.
func (s *NamespaceScope) ownsPick() bool { return !s.CacheScoped && s.Context != "" }

// prune drops namespaces the answer proves to be gone or out of reach. A
// failed or best-effort list proves nothing.
func (s *NamespaceScope) prune(picks []string) []string {
	if !s.AccessChecked && !(s.Authoritative && len(s.AccessibleNamespaces) > 0) {
		return picks
	}
	var kept []string
	for _, p := range picks {
		if slices.Contains(s.AccessibleNamespaces, p) {
			kept = append(kept, p)
		}
	}
	return kept
}

func cleanPicks(picks []string) []string {
	var out []string
	for _, p := range picks {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// loadScope reads what may be picked, then reloads what the window shows when
// the pick turns out different, or when reload asks for it: the first load
// waits here, so a window starting with a saved pick never reads every
// namespace first.
func (a *App) loadScope(reload bool) {
	n := &a.ns
	n.gen++
	n.reload = n.reload || reload
	gen := n.gen
	go func() {
		s, err := a.client.NamespaceScope(context.Background())
		a.post(func() {
			if gen != n.gen {
				return
			}
			reload := n.reload
			n.reload = false
			if err != nil {
				if !IsUnavailable(err) {
					log.Printf("[nativeui] Failed to read the namespace scope: %v", err)
				}
			} else if a.applyScope(s) {
				a.picksChanged()
				return
			}
			if reload {
				a.reloadView()
			}
		})
	}()
}

// applyScope takes an answer and reports whether it changed the pick.
func (a *App) applyScope(s NamespaceScope) bool {
	n := &a.ns
	if s.Context != "" && a.context != "" && s.Context != a.context {
		return false // the cluster the window left, or is not on yet
	}
	n.scope = &s
	picks := cleanPicks(s.Actives)
	if s.ownsPick() {
		if n.context == s.Context {
			picks = n.picks
		}
		picks = s.prune(picks)
		n.context = s.Context
	}
	a.retryScope(s.ListFailed)
	if slices.Equal(picks, n.picks) {
		return false
	}
	n.picks = picks
	return true
}

const (
	scopeRetryFirst = 3 * time.Second
	scopeRetryMax   = 30 * time.Second
)

// retryScope asks again while the namespace list could not be read.
func (a *App) retryScope(failed bool) {
	n := &a.ns
	if !failed {
		n.retryDelay = 0
		return
	}
	n.retryDelay = min(max(n.retryDelay*2, scopeRetryFirst), scopeRetryMax)
	gen := n.gen
	time.AfterFunc(n.retryDelay, func() {
		a.post(func() {
			if gen == n.gen {
				a.loadScope(false)
			}
		})
	})
}

// setNamespaces saves a pick and moves the window to it once the server
// accepted it; none is every namespace.
func (a *App) setNamespaces(picks []string) {
	n := &a.ns
	picks = cleanPicks(picks)
	if n.pending {
		return
	}
	rescope := n.scope != nil && n.scope.CacheScoped
	if rescope && (len(picks) != 1 || !n.scope.NamespaceRescope) {
		return
	}
	if slices.Equal(picks, n.picks) {
		return
	}
	n.pending = true
	// A read already on its way shows the pick from before this one.
	n.gen++
	from := a.context
	go func() {
		s, err := a.client.SetNamespaces(context.Background(), picks, rescope)
		a.post(func() {
			n.pending = false
			if err != nil {
				log.Printf("[nativeui] Failed to pick namespaces: %v", err)
				a.toast = "Failed to update namespace selection: " + err.Error()
				a.loadScope(false)
				return
			}
			if a.context != from {
				a.loadScope(false)
				return
			}
			if s.ownsPick() {
				// The answer shows the stored pick, which another client may
				// have changed since; the window takes what it asked for.
				n.context, n.picks = s.Context, picks
			}
			a.applyScope(s)
			if s.CacheScoped {
				a.clearList()
				a.newPageViews()
				a.refreshCluster()
			}
			a.picksChanged()
		})
	}()
}

// picksChanged reloads the window for another pick.
func (a *App) picksChanged() {
	a.selected = -1
	a.lastSelKey = ""
	a.gpu.wlNS, a.gpu.wlScopeAll = "", false
	a.issues.open, a.issues.focusID = "", ""
	a.reloadView()
}

// reloadView reads again everything the window shows.
func (a *App) reloadView() {
	a.reloadList()
	a.loadCounts()
	a.loadPage()
	if a.detail != nil {
		a.loadDetail()
	}
}

// namespaceFilterOff says why the open view ignores the picked namespaces, or
// is empty where they apply.
func (a *App) namespaceFilterOff() string {
	page := a.page
	if d := a.detail; d != nil && d.full {
		if _, ok := vlScreenTabOf(d.item); ok {
			page = pageVelero
		}
	}
	switch page {
	case "":
		if a.item.Cluster {
			return a.item.Kind + " is a cluster-scoped resource — namespaces don’t apply."
		}
	case pageCost:
		if a.costTab == 0 {
			return "Cost is reported per namespace across the whole cluster — the namespace filter doesn’t apply here."
		}
	case pageUpgrade:
		return "Upgrade impact scans every namespace you can access — the namespace filter doesn’t apply."
	case pageCapacity:
		return "Capacity is reported across the cluster — the namespace filter doesn’t apply here."
	case pageVelero:
		return "Velero is shown for every installation you can read — the namespace filter doesn’t apply here."
	case pageSubstrate:
		return "Agent Substrate keeps actors in atespaces, not namespaces — the namespace filter doesn’t apply here. Use the Atespace filter instead."
	}
	return ""
}

// pickLabel is the namespace cell's text.
func pickLabel(picks []string) string {
	switch len(picks) {
	case 0:
		return "All namespaces"
	case 1:
		return picks[0]
	}
	return plural(len(picks), "namespace", "namespaces")
}
