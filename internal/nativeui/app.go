// Package nativeui is Radar Desktop's native window, drawn by MyGo's ui
// package with lobe-mygo components. It reads the same REST routes as the web
// UI, through the server's handler in this process (Client).
package nativeui

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const allNamespaces = "All namespaces"

// KindItem is one entry of the sidebar: the URL kind segment the list route
// takes, and the label shown.
type KindItem struct {
	Kind  string
	Label string
	// Cluster-scoped kinds ignore the namespace filter.
	Cluster bool
}

type KindSection struct {
	Title string
	Items []KindItem
}

var Catalog = []KindSection{
	{"Workloads", []KindItem{
		{Kind: "pods", Label: "Pods"},
		{Kind: "deployments", Label: "Deployments"},
		{Kind: "statefulsets", Label: "StatefulSets"},
		{Kind: "daemonsets", Label: "DaemonSets"},
		{Kind: "replicasets", Label: "ReplicaSets"},
		{Kind: "jobs", Label: "Jobs"},
		{Kind: "cronjobs", Label: "CronJobs"},
	}},
	{"Networking", []KindItem{
		{Kind: "services", Label: "Services"},
		{Kind: "ingresses", Label: "Ingresses"},
		{Kind: "networkpolicies", Label: "NetworkPolicies"},
	}},
	{"Configuration", []KindItem{
		{Kind: "configmaps", Label: "ConfigMaps"},
		{Kind: "secrets", Label: "Secrets"},
		{Kind: "hpas", Label: "HPAs"},
		{Kind: "serviceaccounts", Label: "ServiceAccounts"},
	}},
	{"Storage", []KindItem{
		{Kind: "persistentvolumeclaims", Label: "PersistentVolumeClaims"},
		{Kind: "persistentvolumes", Label: "PersistentVolumes", Cluster: true},
		{Kind: "storageclasses", Label: "StorageClasses", Cluster: true},
	}},
	{"Cluster", []KindItem{
		{Kind: "nodes", Label: "Nodes", Cluster: true},
		{Kind: "namespaces", Label: "Namespaces", Cluster: true},
		{Kind: "events", Label: "Events"},
	}},
}

func kindItem(kind string) KindItem {
	for _, s := range Catalog {
		for _, it := range s.Items {
			if it.Kind == kind {
				return it
			}
		}
	}
	return KindItem{Kind: kind, Label: kind}
}

// App is the window's state. Everything here is read and written on the UI
// thread; background loads hand their results back through post.
type App struct {
	client  *Client
	post    func(func())
	version string

	// Navigation.
	kind         string
	sectionsOpen map[string]*bool
	sidebarWidth float32
	detailWidth  float32

	// Cluster.
	conn       ConnectionStatus
	connErr    error
	contexts   []ContextInfo
	context    string
	namespaces []string
	namespace  string
	switching  bool

	// Resource list.
	list     ResourceList
	listErr  error
	loading  bool
	listGen  int
	query    string
	table    ui.ListState
	selected int
	sort     ui.SortOrder

	// Detail pane.
	detailKey  string // kind/namespace/name
	detail     map[string]any
	detailErr  error
	detailGen  int
	detailCode *editor.State

	toast string
}

// New builds the state. post must run fn on the UI thread and redraw.
func New(client *Client, version string, post func(func())) *App {
	a := &App{
		client:       client,
		post:         post,
		version:      version,
		kind:         "pods",
		sectionsOpen: map[string]*bool{},
		sidebarWidth: 232,
		detailWidth:  520,
		namespace:    allNamespaces,
		selected:     -1,
		sort:         ui.SortOrder{Column: "Name"},
	}
	for _, s := range Catalog {
		open := true
		a.sectionsOpen[s.Title] = &open
	}
	a.table.Selected = &a.selected
	a.table.Sort = &a.sort
	return a
}

// Start loads the first data and keeps the list fresh until ctx ends. The
// informer cache behind the API is live, so a short poll costs a cache read.
func (a *App) Start(ctx context.Context) {
	a.post(func() {
		a.refreshCluster()
		a.reloadList()
	})
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.post(func() {
					a.refreshConnection()
					if !a.loading {
						a.reloadList()
					}
				})
			}
		}
	}()
}

func (a *App) selectedNamespaces() []string {
	if a.namespace == "" || a.namespace == allNamespaces || kindItem(a.kind).Cluster {
		return nil
	}
	return []string{a.namespace}
}

func (a *App) refreshConnection() {
	go func() {
		st, err := a.client.Connection(context.Background())
		a.post(func() {
			wasConnected := a.conn.State == "connected"
			a.conn, a.connErr = st, err
			if !wasConnected && st.State == "connected" {
				a.refreshCluster()
				a.reloadList()
			}
		})
	}()
}

// refreshCluster reloads the connection, contexts and namespaces.
func (a *App) refreshCluster() {
	go func() {
		ctx := context.Background()
		st, connErr := a.client.Connection(ctx)
		ctxs, ctxErr := a.client.Contexts(ctx)
		if ctxErr != nil {
			log.Printf("[nativeui] Failed to list contexts: %v", ctxErr)
		}
		nss, nsErr := a.client.Namespaces(ctx)
		if nsErr != nil && !IsUnavailable(nsErr) {
			log.Printf("[nativeui] Failed to list namespaces: %v", nsErr)
		}
		a.post(func() {
			a.conn, a.connErr = st, connErr
			a.contexts = ctxs
			for _, c := range ctxs {
				if c.IsCurrent {
					a.context = c.Name
				}
			}
			a.namespaces = a.namespaces[:0]
			for _, n := range nss {
				a.namespaces = append(a.namespaces, n.Name)
			}
			if a.namespace != allNamespaces && !slices.Contains(a.namespaces, a.namespace) && nsErr == nil {
				a.namespace = allNamespaces
			}
		})
	}()
}

// reloadList fetches the current kind. A newer request supersedes an older
// one still in flight, so a slow answer never overwrites a later choice.
func (a *App) reloadList() {
	a.listGen++
	gen, kind, nss := a.listGen, a.kind, a.selectedNamespaces()
	a.loading = true
	go func() {
		list, err := a.client.ListResources(context.Background(), kind, "", nss)
		a.post(func() {
			if gen != a.listGen {
				return
			}
			a.loading = false
			a.list, a.listErr = list, err
		})
	}()
}

func (a *App) setKind(kind string) {
	if kind == a.kind {
		return
	}
	a.kind = kind
	a.list = ResourceList{}
	a.listErr = nil
	a.selected = -1
	a.query = ""
	a.closeDetail()
	a.reloadList()
}

func (a *App) setNamespace(ns string) {
	a.namespace = ns
	a.selected = -1
	a.reloadList()
}

func (a *App) switchContext(name string) {
	if name == "" || a.switching {
		return
	}
	a.switching = true
	a.closeDetail()
	go func() {
		err := a.client.SwitchContext(context.Background(), name)
		a.post(func() {
			a.switching = false
			if err != nil {
				a.toast = "Could not switch context: " + err.Error()
				log.Printf("[nativeui] Failed to switch context to %s: %v", name, err)
			}
			a.namespace = allNamespaces
			a.refreshCluster()
			a.reloadList()
		})
	}()
}

func (a *App) openDetail(r Row) {
	key := a.kind + "/" + r.Namespace + "/" + r.Name
	if key == a.detailKey {
		return
	}
	a.detailKey = key
	a.detail, a.detailErr = nil, nil
	a.detailGen++
	gen, kind := a.detailGen, a.kind
	a.detailCode = &editor.State{Buffer: editor.NewBuffer(""), ReadOnly: true}
	a.detailCode.Buffer.SetLanguage(editor.LanguageFor("resource.yaml"))
	go func() {
		obj, err := a.client.GetResource(context.Background(), kind, "", r.Namespace, r.Name)
		a.post(func() {
			if gen != a.detailGen {
				return
			}
			a.detail, a.detailErr = obj, err
			if err == nil {
				a.detailCode.Buffer.Set(ToYAML(obj, kindForList(kind)))
			}
		})
	}()
}

func (a *App) closeDetail() {
	a.detailKey = ""
	a.detail, a.detailErr = nil, nil
	a.detailCode = nil
	a.detailGen++
}
