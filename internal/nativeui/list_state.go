package nativeui

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// customColumn is a label or an annotation the user put in the table.
type customColumn struct {
	Annotation bool   `json:"annotation,omitempty"`
	Key        string `json:"key"`
}

func (c customColumn) id() string { return cond(c.Annotation, "annotation:", "label:") + c.Key }

// ListPrefs is how the user arranged one kind's table.
type ListPrefs struct {
	Shown  map[string]bool    `json:"shown,omitempty"` // columns turned on or off against their default
	Order  []string           `json:"order,omitempty"`
	Widths map[string]float32 `json:"widths,omitempty"`
	Pinned []string           `json:"pinned,omitempty"`
	Custom []customColumn     `json:"custom,omitempty"`
	Sort   string             `json:"sort,omitempty"`
	Desc   bool               `json:"desc,omitempty"`
}

func (p ListPrefs) clone() ListPrefs {
	p.Shown, p.Widths = maps.Clone(p.Shown), maps.Clone(p.Widths)
	p.Order, p.Pinned, p.Custom = slices.Clone(p.Order), slices.Clone(p.Pinned), slices.Clone(p.Custom)
	return p
}

type columnFilter struct {
	values  []string
	exclude bool
}

// listFilters narrow the table. Each kind keeps its own while the window is
// open.
type listFilters struct {
	columns  map[string]columnFilter
	problems []string
	labels   []string // k=v; a row needs one of them
	inactive bool     // ReplicaSets with no replicas too
	// owner keeps the objects another one owns, as the links from a workload
	// to its pods ask for.
	ownerKind, ownerName string
}

func (f *listFilters) setColumn(key string, cf columnFilter) {
	if f.columns == nil {
		f.columns = map[string]columnFilter{}
	}
	if len(cf.values) == 0 {
		delete(f.columns, key)
		return
	}
	f.columns[key] = cf
}

// resourceRows is the open list: its rows, what narrows them, and the rows
// left, worked out again only when one of those changes.
type resourceRows struct {
	all       []Row
	gen       int // counts the changes to all
	printer   []PrinterColumn
	extras    listExtras
	extraKey  string
	extraAt   time.Time
	elsewhere *elsewhereCount
	told      map[string]bool      // failures already logged
	prefs     map[string]ListPrefs // by kind ID
	counted   *listFacets

	regex   bool
	filters map[string]*listFilters // by kind ID

	shown    []Row
	shownKey string

	picking bool
	picked  map[string]bool // UIDs

	colsOpen, addOpen, problemsOpen, labelsOpen bool
	filterOpen                                  map[string]*bool
	filterQuery, labelQuery                     string
	addKey                                      string
	addAnnotation, excludeNext                  bool
	gAt                                         time.Time // when g was pressed, the first of "g g"
	lastSort                                    ui.SortOrder

	width   float32
	widths  map[string]float32
	fitted  string
	dropped []string

	access accessHelp // the access-denied screen's disclosure and copy
}

// rowsKey names everything the visible rows depend on.
func rowsKey(item KindItem, gen int, query string, regex bool, f *listFilters, sort ui.SortOrder) string {
	return fmt.Sprintf("%s|%d|%q|%t|%v|%v", item.ID(), gen, query, regex, *f, sort)
}

func (l *resourceRows) pick(uid string, on bool) {
	if l.picked == nil {
		l.picked = map[string]bool{}
	}
	if on {
		l.picked[uid] = true
	} else {
		delete(l.picked, uid)
	}
}

func (l *resourceRows) filter(item KindItem) *listFilters {
	if l.filters == nil {
		l.filters = map[string]*listFilters{}
	}
	f := l.filters[item.ID()]
	if f == nil {
		f = &listFilters{}
		l.filters[item.ID()] = f
	}
	return f
}

// buildListRows reads every object of a list into rows.
func buildListRows(item KindItem, list ResourceList, now time.Time) []Row {
	rows := make([]Row, 0, len(list.Items))
	curated := curatedColumns[listKey(item)] != nil
	for _, it := range list.Items {
		r := Row{
			UID:         str(it, "metadata", "uid"),
			Name:        str(it, "metadata", "name"),
			Namespace:   str(it, "metadata", "namespace"),
			version:     str(it, "metadata", "resourceVersion"),
			Created:     stamp(it, "metadata", "creationTimestamp"),
			terminating: str(it, "metadata", "deletionTimestamp") != "",
			labels:      strMap(it, "metadata", "labels"),
			annotations: strMap(it, "metadata", "annotations"),
			owners:      list2refs(it),
			cells:       map[string]listCell{},
			replicas:    replicasOf(it),
			crossplane:  crossDeleteFactOf(it),
		}
		fillCells(item, it, &r, now)
		if !curated {
			for i, pc := range list.Columns {
				var v any
				if cells := list.Cells[r.UID]; i < len(cells) {
					v = cells[i]
				}
				r.cells["printer:"+pc.Name] = printerCell(pc, v)
			}
		}
		rows = append(rows, r)
	}
	if listKey(item) == "/nodes" {
		markVersionSkew(rows)
	}
	return rows
}

// replicasOf is how many replicas a workload asks for; the API server fills
// in 1 where the manifest names none.
func replicasOf(obj map[string]any) int64 {
	if n, ok := dig(obj, "spec", "replicas").(float64); ok {
		return int64(n)
	}
	return 1
}

func list2refs(obj map[string]any) []Ref {
	var out []Ref
	for _, o := range list(obj, "metadata", "ownerReferences") {
		out = append(out, Ref{Kind: str(o, "kind"), Name: str(o, "name")})
	}
	return out
}

// goodWhenTrue and badWhenTrue are the column names that are conditions with a
// meaning everyone shares; a "True" anywhere else gets no color.
var (
	goodWhenTrue = []string{"ready", "available", "healthy", "health", "synced", "readytouse", "established", "installed", "provided"}
	warnWhenTrue = []string{"degraded", "warning", "scalinglimited"}
	badWhenTrue  = []string{"denied", "failed"}
)

func printerCell(pc PrinterColumn, v any) listCell {
	text := ""
	switch t := v.(type) {
	case bool:
		text = cond(t, "True", "False")
	case map[string]any, []any:
	default:
		text = jsonText(v)
	}
	l := plainCell(text)
	name := strings.ToLower(strings.TrimSpace(pc.Name))
	good, warn, bad := slices.Contains(goodWhenTrue, name), slices.Contains(warnWhenTrue, name), slices.Contains(badWhenTrue, name)
	if good || warn || bad {
		switch strings.ToLower(text) {
		case "true":
			l = badgeCell(text, cond(good, ToneHealthy, cond(warn, ToneDegraded, ToneUnhealthy)))
		case "false":
			l = badgeCell(text, cond(good, ToneUnhealthy, ToneHealthy))
		case "unknown":
			l = badgeCell(text, ToneNeutral)
		}
	}
	switch n := v.(type) {
	case float64:
		l = l.sortNum(n)
	case bool:
		l = l.sortNum(cond(n, 1.0, 0))
	case string:
		// Kubernetes sends a date column as an age, so the oldest is the
		// largest number and sorts first.
		if d, ok := spanSeconds(n); ok && pc.Type == "date" {
			l = l.sortNum(-d)
		}
		l.tip = n
	}
	return l
}

var (
	spanWhole = regexp.MustCompile(`^(\d+[smhdy])+$`)
	spanPart  = regexp.MustCompile(`(\d+)([smhdy])`)
)

func spanSeconds(s string) (float64, bool) {
	if !spanWhole.MatchString(s) {
		return 0, false
	}
	total := 0.0
	for _, m := range spanPart.FindAllStringSubmatch(s, -1) {
		var n float64
		_, _ = fmt.Sscan(m[1], &n)
		total += n * map[string]float64{"s": 1, "m": 60, "h": 3600, "d": 86400, "y": 31536000}[m[2]]
	}
	return total, true
}

// cell is what the row shows in a column.
func (r Row) cell(key string, now time.Time) listCell {
	switch key {
	case colName:
		return listCell{text: r.Name, filter: r.Name}
	case colNamespace:
		return plainCell(r.Namespace)
	case colAge:
		return plainCell(Age(r.Created, now)).sortNum(float64(r.Created.Unix()))
	}
	if k, ok := strings.CutPrefix(key, "label:"); ok {
		return plainCell(r.labels[k]).tipped(r.labels[k])
	}
	if k, ok := strings.CutPrefix(key, "annotation:"); ok {
		return plainCell(r.annotations[k]).tipped(r.annotations[k])
	}
	if l, ok := r.cells[key]; ok {
		return l
	}
	return plainCell("")
}

// filterValue is what the column's filter lists for a row.
func (r Row) filterValue(key string) string {
	return firstNonEmpty(r.cell(key, time.Time{}).filter, "(empty)")
}

func (r Row) ownedBy(kind, name string) bool {
	return slices.ContainsFunc(r.owners, func(o Ref) bool {
		// A Deployment owns pods through its ReplicaSets, named after it.
		if kind == "Deployment" {
			return o.Kind == "ReplicaSet" && strings.HasPrefix(o.Name, name+"-")
		}
		return o.Kind == kind && o.Name == name
	})
}

func searchPattern(query string, regex bool) (*regexp.Regexp, error) {
	if !regex || query == "" {
		return nil, nil
	}
	return regexp.Compile("(?i)" + query)
}

// filterRows keeps what the search and the filters let through.
func filterRows(rows []Row, item KindItem, query string, regex bool, f *listFilters) []Row {
	re, err := searchPattern(query, regex)
	term := strings.ToLower(query)
	replicaSets := listKey(item) == "apps/replicasets"
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		switch {
		case query == "" || err != nil:
		case re != nil:
			if !re.MatchString(r.Name) && !re.MatchString(r.Namespace) {
				continue
			}
		case !strings.Contains(strings.ToLower(r.Name), term) && !strings.Contains(strings.ToLower(r.Namespace), term):
			continue
		}
		if replicaSets && r.inactive && !f.inactive {
			continue
		}
		if len(f.problems) > 0 && !slices.ContainsFunc(f.problems, func(p string) bool { return slices.Contains(r.problems, p) }) {
			continue
		}
		if len(f.labels) > 0 && !slices.ContainsFunc(f.labels, func(kv string) bool {
			k, v, _ := strings.Cut(kv, "=")
			got, ok := r.labels[k]
			return ok && got == v
		}) {
			continue
		}
		if f.ownerName != "" && !r.ownedBy(f.ownerKind, f.ownerName) {
			continue
		}
		pass := true
		for key, cf := range f.columns {
			if slices.Contains(cf.values, r.filterValue(key)) == cf.exclude {
				pass = false
				break
			}
		}
		if pass {
			out = append(out, r)
		}
	}
	return out
}

// sortRows orders rows by a column, or as the kind reads best when there is
// none. Names break every tie, so the order holds between refreshes.
func sortRows(rows []Row, column string, desc bool) {
	byName := func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Namespace, b.Namespace))
	}
	slices.SortStableFunc(rows, func(a, b Row) int {
		if column == "" {
			return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.order, b.order), byName(a, b))
		}
		n := compareCells(a.cell(column, time.Time{}), b.cell(column, time.Time{}))
		if column == colAge {
			n = a.Created.Compare(b.Created)
		}
		if desc {
			n = -n
		}
		return cmp.Or(n, byName(a, b))
	})
}

type optionCount struct {
	value string
	n     int
}

func byCount(counts map[string]int) []optionCount {
	out := make([]optionCount, 0, len(counts))
	for v, n := range counts {
		out = append(out, optionCount{v, n})
	}
	slices.SortFunc(out, func(a, b optionCount) int {
		return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.value, b.value))
	})
	return out
}

func columnValues(rows []Row, key string) []optionCount {
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.filterValue(key)]++
	}
	return byCount(counts)
}

func problemCounts(rows []Row, menu []string) []optionCount {
	counts := map[string]int{}
	for _, r := range rows {
		for _, p := range r.problems {
			counts[p]++
		}
	}
	var out []optionCount
	for _, m := range menu {
		if counts[m] > 0 {
			out = append(out, optionCount{m, counts[m]})
		}
	}
	return out
}

// problemMenu are the problems the kind's rows may have.
func problemMenu(item KindItem) []string {
	switch listKey(item) {
	case "/pods":
		return podProblemMenu
	case "apps/deployments", "apps/statefulsets", "apps/daemonsets":
		return workloadProblemMenu
	}
	return nil
}

const maxLabelChoices = 30

func labelCounts(rows []Row) []optionCount {
	counts := map[string]int{}
	for _, r := range rows {
		for k, v := range r.labels {
			if k == "pod-template-hash" || k == "controller-revision-hash" {
				continue
			}
			counts[k+"="+v]++
		}
	}
	out := byCount(counts)
	return out[:min(len(out), maxLabelChoices)]
}

// arranged is every column in the user's order, the pinned ones first. The
// name leads until the user moves it.
func (p ListPrefs) arranged(cols []listColumn) []listColumn {
	out := slices.Clone(cols)
	for _, cc := range p.Custom {
		c := listColumn{key: cc.id(), label: cc.Key, width: 176, custom: true, tip: cond(cc.Annotation, "Annotation ", "Label ") + cc.Key}
		at := len(out)
		if at > 0 && out[at-1].key == colAge {
			at--
		}
		out = slices.Insert(out, at, c)
	}
	place := map[string]int{}
	for i, c := range out {
		place[c.key] = i
	}
	if len(p.Order) > 0 {
		// A column the order does not know keeps its place after the one
		// it follows by default.
		known := map[string]int{}
		for i, k := range p.Order {
			known[k] = (i + 1) * 1000
		}
		last := 0
		for i, c := range out {
			if at, ok := known[c.key]; ok {
				last = at
			} else {
				last++
			}
			place[out[i].key] = last
		}
	}
	slices.SortStableFunc(out, func(a, b listColumn) int {
		ap, bp := slices.Contains(p.Pinned, a.key), slices.Contains(p.Pinned, b.key)
		if ap != bp {
			return cond(ap, -1, 1)
		}
		return cmp.Compare(place[a.key], place[b.key])
	})
	return out
}

func (p ListPrefs) visible(c listColumn) bool {
	if c.key == colName {
		return true
	}
	if on, ok := p.Shown[c.key]; ok {
		return on
	}
	return !c.hidden
}

const (
	nameMin, nameMax = 190, 460
	// Room in a cell beside its text: the padding, and the copy button and
	// the marks a name may have.
	cellSlack = 28
	nameSlack = 58
)

func growFloor(c listColumn) float32 { return cond(c.min > 0, c.min, 120) }

// fitColumns gives each column its width. While the table is too narrow the
// columns that may go leave, unless the user asked for them or sorts or
// filters by them; what is still too wide scrolls sideways.
func fitColumns(cols []listColumn, room float32, longest float32, user map[string]float32, keep func(string) bool) (map[string]float32, []string) {
	widths := map[string]float32{}
	total := float32(0)
	grows := float32(0)
	for _, c := range cols {
		w := c.width
		switch {
		case user[c.key] > 0:
			w = user[c.key]
		case c.key == colName:
			w = min(max(longest+nameSlack, nameMin), nameMax, max(nameMin, room*0.45))
		case w == 0:
			w = growFloor(c)
			grows++
		}
		widths[c.key] = w
		total += w
	}
	var dropped []string
	if room > 0 && total > room {
		if w := widths[colName]; user[colName] == 0 && w > nameMin+40 {
			cut := min(total-room, w-nameMin-40)
			widths[colName] -= cut
			total -= cut
		}
	}
	leavers := slices.DeleteFunc(slices.Clone(cols), func(c listColumn) bool { return c.drop == 0 || keep(c.key) })
	slices.SortStableFunc(leavers, func(a, b listColumn) int { return cmp.Compare(a.drop, b.drop) })
	for _, c := range leavers {
		if room <= 0 || total <= room {
			break
		}
		total -= widths[c.key]
		if c.width == 0 && user[c.key] == 0 {
			grows--
		}
		delete(widths, c.key)
		dropped = append(dropped, c.key)
	}
	left := room - total
	if left <= 0 {
		return widths, dropped
	}
	var stretch []string
	for _, c := range cols {
		if _, in := widths[c.key]; !in || user[c.key] > 0 {
			continue
		}
		if (grows > 0 && c.width == 0 && c.key != colName) || (grows == 0 && c.key == colName) {
			stretch = append(stretch, c.key)
		}
	}
	if len(stretch) == 0 {
		return widths, dropped
	}
	for _, k := range stretch {
		widths[k] += left / float32(len(stretch))
	}
	return widths, dropped
}

// placeShown puts the columns the table shows in the order the user dragged
// them into, leaving those it does not show where they were.
func placeShown(all []string, shown []string) []string {
	out := slices.Clone(all)
	i := 0
	for j, k := range out {
		if slices.Contains(shown, k) && i < len(shown) {
			out[j] = shown[i]
			i++
		}
	}
	return out
}
