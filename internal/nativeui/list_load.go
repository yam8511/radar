package nativeui

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	"github.com/skyhook-io/radar/pkg/k8score"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// ListRows reads what the table of a kind needs: the kind's own columns where
// Radar has none for it, and the short form of the kinds there are many of.
func (c *Client) ListRows(ctx context.Context, item KindItem, namespaces []string) (ResourceList, error) {
	q := url.Values{}
	switch key := listKey(item); {
	case key == "/pods" || key == "apps/replicasets":
		q.Set("include", "summary")
	case curatedColumns[key] == nil && !crossLikelyMRGroup(item.Kind, item.Group):
		q.Set("table", "1")
	}
	if g := item.groupParam(); g != "" {
		q.Set("group", g)
	}
	if len(namespaces) > 0 {
		q.Set("namespaces", strings.Join(namespaces, ","))
	}
	var out ResourceList
	err := c.do(ctx, http.MethodGet, "/resources/"+url.PathEscape(item.Resource), q, &out)
	return out, err
}

func (c *Client) TopPods(ctx context.Context, namespaces []string) ([]k8score.TopPodMetrics, error) {
	var out []k8score.TopPodMetrics
	err := c.do(ctx, http.MethodGet, "/metrics/top/pods", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) TopNodes(ctx context.Context) ([]k8score.TopNodeMetrics, error) {
	var out []k8score.TopNodeMetrics
	err := c.do(ctx, http.MethodGet, "/metrics/top/nodes", nil, &out)
	return out, err
}

func (c *Client) CertificateExpiry(ctx context.Context, namespaces []string) (map[string]certExpiry, error) {
	var out map[string]certExpiry
	err := c.do(ctx, http.MethodGet, "/secrets/certificate-expiry", nsQuery(namespaces), &out)
	return out, err
}

// clearList empties the table, as for another kind, scope or cluster.
func (a *App) clearList() {
	a.list, a.listErr = ResourceList{}, nil
	l := &a.lst
	l.all, l.printer = nil, nil
	l.gen++
	l.extras, l.extraKey, l.elsewhere = listExtras{}, "", nil
	l.fitted = ""
	l.picked = nil
}

// setRows takes an answer's rows. What was picked stays picked while it
// exists.
func (a *App) setRows(item KindItem, list ResourceList, rows []Row) {
	l := &a.lst
	l.all, l.printer = rows, list.Columns
	l.gen++
	l.extras.join(item, rows)
	// The rows hold all the table needs; the objects are read again when one
	// opens.
	list.Items, list.Cells = []map[string]any{}, nil
	a.list = list
	if len(l.picked) > 0 {
		here := map[string]bool{}
		for _, r := range rows {
			if l.picked[r.UID] {
				here[r.UID] = true
			}
		}
		l.picked = here
	}
}

const listExtrasEvery = 30 * time.Second

// followListExtras reads what the columns join to the objects, again when it
// is old.
func (a *App) followListExtras(c *ui.Context) {
	item, l := a.item, &a.lst
	if a.conn.State != "connected" || a.list.Items == nil {
		return
	}
	nss := a.selectedNamespaces()
	if item.Cluster {
		a.loadAuditBadges(nil)
	} else {
		a.loadAuditBadges(nss)
	}
	key := item.ID() + "|" + strings.Join(nss, ",")
	if l.extraKey == key && c.Now().Sub(l.extraAt) < listExtrasEvery {
		return
	}
	l.extraKey, l.extraAt = key, c.Now()
	type change = func(*listExtras)
	var reads []func(context.Context) (string, change, error)
	nodes := func(ctx context.Context) (string, change, error) {
		list, err := a.client.TopNodes(ctx)
		m := map[string]k8score.TopNodeMetrics{}
		for _, n := range list {
			m[n.Name] = n
		}
		return "node metrics", func(x *listExtras) { x.nodes = m }, err
	}
	switch listKey(item) {
	case "/pods":
		reads = append(reads, nodes, func(ctx context.Context) (string, change, error) {
			list, err := a.client.TopPods(ctx, nss)
			m := map[string]k8score.TopPodMetrics{}
			for _, p := range list {
				m[p.Namespace+"/"+p.Name] = p
			}
			return "pod metrics", func(x *listExtras) { x.pods = m }, err
		})
	case "/nodes":
		reads = append(reads, nodes)
	case "/secrets":
		reads = append(reads, func(ctx context.Context) (string, change, error) {
			m, err := a.client.CertificateExpiry(ctx, nss)
			if err != nil {
				log.Printf("[nativeui] Failed to read certificate expiry: %v", err)
				return "", func(x *listExtras) { x.certsFailed = x.certs == nil }, nil
			}
			return "", func(x *listExtras) { x.certs, x.certsFailed = m, false }, nil
		})
	case "batch/cronjobs":
		reads = append(reads, func(ctx context.Context) (string, change, error) {
			r, err := a.client.Issues(ctx, nss)
			m := map[string]issuesapi.Issue{}
			for _, is := range r.Issues {
				key := is.Namespace + "/" + is.Name
				if _, have := m[key]; is.Kind == "CronJob" && !have {
					m[key] = is
				}
			}
			part := err != nil || max(r.TotalMatched, r.Total) > len(r.Issues)
			if err != nil {
				log.Printf("[nativeui] Failed to read the issues of CronJobs: %v", err)
			}
			return "", func(x *listExtras) { x.cronIssues, x.cronUnproven = m, part }, nil
		})
	}
	for _, read := range reads {
		go func() {
			what, apply, err := read(context.Background())
			a.post(func() {
				if l.extraKey != key {
					return
				}
				if err != nil {
					// A cluster without a metrics server answers the same
					// every time: say it once.
					if msg := what + ": " + err.Error(); !l.told[msg] {
						if l.told == nil {
							l.told = map[string]bool{}
						}
						l.told[msg] = true
						log.Printf("[nativeui] Failed to read %s", msg)
					}
					return
				}
				apply(&l.extras)
				l.extras.join(item, l.all)
				l.gen++
			})
		}()
	}
}

// elsewhereCount is how many objects of the kind all the namespaces hold,
// asked when the ones picked hold none.
type elsewhereCount struct {
	known   bool
	n       int
	atLeast bool
}

// emptyHere says whether the kind is empty only in the namespaces picked.
func (a *App) emptyHere(item KindItem) string {
	l := &a.lst
	if item.Cluster || len(a.selectedNamespaces()) == 0 || len(l.all) > 0 || a.loading || (a.ns.scope != nil && a.ns.scope.CacheScoped) {
		return ""
	}
	if l.elsewhere == nil {
		e := &elsewhereCount{}
		l.elsewhere = e
		go func() {
			rc, err := a.client.ResourceCounts(context.Background(), nil)
			if err != nil {
				log.Printf("[nativeui] Failed to count %s in every namespace: %v", item.Plural(), err)
				return
			}
			a.post(func() {
				key := countKey(item.Kind, item.Group)
				cov := rc.Coverage[key]
				e.n, e.known = rc.Counts[key]
				e.atLeast = cov.Status != resourceapi.CoverageComplete || len(cov.NarrowedBy) > 0
			})
		}()
	}
	e := l.elsewhere
	switch {
	case !e.known || (e.n == 0 && e.atLeast):
		return ""
	case e.n == 0:
		return "None in other namespaces either."
	}
	return fmt.Sprintf("%s%d in other namespaces.", cond(e.atLeast, "At least ", ""), e.n)
}

// listFacets is what the filters offer, counted once for each set of rows.
type listFacets struct {
	gen      int
	problems []optionCount
	labels   []optionCount
	inactive int
	longest  float32 // the width of the longest name, roughly
	values   map[string][]optionCount
	keyed    [2][]optionCount // label keys, annotation keys
}

const nameCharWidth = 7.3

func (l *resourceRows) facets(item KindItem) *listFacets {
	if l.counted != nil && l.counted.gen == l.gen {
		return l.counted
	}
	f := &listFacets{gen: l.gen, problems: problemCounts(l.all, problemMenu(item)), labels: labelCounts(l.all), values: map[string][]optionCount{}}
	n := 0
	for _, r := range l.all {
		n = max(n, utf8.RuneCountInString(r.Name))
		if r.inactive {
			f.inactive++
		}
	}
	if listKey(item) != "apps/replicasets" {
		f.inactive = 0
	}
	f.longest = float32(n) * nameCharWidth
	l.counted = f
	return f
}

func (f *listFacets) columns(rows []Row, key string) []optionCount {
	if unfilterable[key] {
		return nil
	}
	v, ok := f.values[key]
	if !ok {
		v = columnValues(rows, key)
		f.values[key] = v
	}
	return v
}

func (f *listFacets) keys(rows []Row, annotations bool) []optionCount {
	i := cond(annotations, 1, 0)
	if f.keyed[i] == nil {
		counts := map[string]int{}
		for _, r := range rows {
			for k := range cond(annotations, r.annotations, r.labels) {
				counts[k]++
			}
		}
		f.keyed[i] = byCount(counts)
	}
	return f.keyed[i]
}

// visibleRows are the rows the search and the filters leave, in order.
func (a *App) visibleRows() []Row {
	l := &a.lst
	f := l.filter(a.item)
	key := rowsKey(a.item, l.gen, a.query, l.regex, f, a.sort)
	if key == l.shownKey {
		return l.shown
	}
	var open string
	if a.selected >= 0 && a.selected < len(l.shown) {
		open = l.shown[a.selected].UID
	}
	l.shown = filterRows(l.all, a.item, strings.TrimSpace(a.query), l.regex, f)
	sortRows(l.shown, a.sort.Column, a.sort.Descending)
	l.shownKey = key
	// The mark follows its object, wherever the new order put it.
	if open != "" {
		a.selected = slices.IndexFunc(l.shown, func(r Row) bool { return r.UID == open })
	}
	return l.shown
}

func (a *App) listPrefs(item KindItem) ListPrefs { return a.lst.prefs[item.ID()] }

// savePrefs changes how a kind's table is arranged and keeps it for the next
// start.
func (a *App) savePrefs(item KindItem, change func(*ListPrefs)) {
	p := a.listPrefs(item).clone()
	change(&p)
	if a.lst.prefs == nil {
		a.lst.prefs = map[string]ListPrefs{}
	}
	a.lst.prefs[item.ID()] = p
	if a.SaveListPrefs == nil {
		return
	}
	if err := a.SaveListPrefs(maps.Clone(a.lst.prefs)); err != nil {
		log.Printf("[nativeui] Failed to save the columns of %s: %v", item.Label, err)
	}
}

// SetListPrefs restores the arrangements kept from the last run.
func (a *App) SetListPrefs(p map[string]ListPrefs) {
	a.lst.prefs = maps.Clone(p)
	a.layColumns(a.item)
}

// layColumns hands the kind's saved arrangement to the table. The columns are
// given in the user's order, so the table needs none of its own.
func (a *App) layColumns(item KindItem) {
	p := a.listPrefs(item)
	a.table.Columns = ui.TableLayout{Widths: maps.Clone(p.Widths)}
	a.sort = ui.SortOrder{Column: p.Sort, Descending: p.Desc}
	a.lst.lastSort = a.sort
	a.lst.fitted = ""
}
