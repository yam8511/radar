package nativeui

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"sigs.k8s.io/yaml"
)

// pageCompare shows two objects of one kind side by side, as the web UI's
// /compare route.
const pageCompare = "page:compare"

// comparePickCap is how many objects a compare takes: it is two-way only.
const comparePickCap = 2

type compareRef struct {
	Namespace, Name string
}

func (r compareRef) String() string {
	if r.Namespace == "" {
		return r.Name
	}
	return r.Namespace + "/" + r.Name
}

// compareView is the open comparison. Each side loads and fails on its own,
// so a working side stays useful.
type compareView struct {
	item       KindItem
	a, b       compareRef
	aObj, bObj map[string]any
	aErr, bErr error
	aDone      bool
	bDone      bool
	settled    bool
	gen        int

	specOnly, rawMetadata, unified bool
	showUnchanged                  bool

	diff               *editor.DiffState
	aYAML, bYAML       string
	diffForA, diffForB string
}

// comparePicker chooses the other object of a comparison from the objects
// of the same kind the user can read.
type comparePicker struct {
	open   bool
	item   KindItem
	source compareRef
	// side is the side the pick replaces, as the web UI's picker: the
	// source is the object that side shows now. The detail pane's launcher
	// (launch) keeps the source as A and picks B.
	side   byte
	launch bool

	query    string
	hi       int
	loading  bool
	err      error
	coverage resourceapi.Coverage
	list     []compareRef
}

// togglePick adds a row to the picks, removes it when picked already, and
// at the cap drops the oldest, so a click always changes something.
func togglePick(picks []compareRef, r compareRef) []compareRef {
	if r.Name == "" {
		return picks
	}
	if i := slices.Index(picks, r); i >= 0 {
		return slices.Delete(slices.Clone(picks), i, i+1)
	}
	if len(picks) >= comparePickCap {
		return append(slices.Clone(picks[1:]), r)
	}
	return append(slices.Clone(picks), r)
}

// sortCandidates puts the source's namespace first, the likely target, then
// orders by name and namespace; the source itself is left out.
func sortCandidates(cands []compareRef, source compareRef) []compareRef {
	out := make([]compareRef, 0, len(cands))
	for _, c := range cands {
		if c != source {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(x, y compareRef) int {
		xs, ys := x.Namespace != source.Namespace, y.Namespace != source.Namespace
		if xs != ys {
			if xs {
				return 1
			}
			return -1
		}
		if c := strings.Compare(x.Name, y.Name); c != 0 {
			return c
		}
		return strings.Compare(x.Namespace, y.Namespace)
	})
	return out
}

func filterCandidates(cands []compareRef, query string) []compareRef {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return cands
	}
	var out []compareRef
	for _, c := range cands {
		if strings.Contains(strings.ToLower(c.Name), q) || strings.Contains(strings.ToLower(c.Namespace), q) {
			out = append(out, c)
		}
	}
	return out
}

var (
	noisyMetadata    = []string{"managedFields", "resourceVersion", "uid", "generation", "creationTimestamp", "selfLink", "deletionGracePeriodSeconds"}
	noisyAnnotations = []string{
		"kubectl.kubernetes.io/last-applied-configuration",
		"deployment.kubernetes.io/revision",
		"control-plane.alpha.kubernetes.io/leader",
		"autoscaling.alpha.kubernetes.io/conditions",
		"autoscaling.alpha.kubernetes.io/current-metrics",
	}
	noisyLabels = []string{"pod-template-hash", "controller-revision-hash"}
)

// normalizeForCompare drops what the server assigns and always differs
// between two objects, so the diff shows configuration, not noise.
func normalizeForCompare(obj map[string]any, specOnly, rawMetadata bool) map[string]any {
	if obj == nil {
		return nil
	}
	out := deepCopyJSON(obj).(map[string]any)
	if meta, ok := out["metadata"].(map[string]any); ok && !rawMetadata {
		for _, k := range noisyMetadata {
			delete(meta, k)
		}
		for _, field := range []struct {
			name string
			keys []string
		}{{"annotations", noisyAnnotations}, {"labels", noisyLabels}} {
			m, ok := meta[field.name].(map[string]any)
			if !ok {
				continue
			}
			for _, k := range field.keys {
				delete(m, k)
			}
			if len(m) == 0 {
				delete(meta, field.name)
			}
		}
	}
	if specOnly {
		delete(out, "status")
	}
	return out
}

func deepCopyJSON(v any) any {
	switch t := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[k] = deepCopyJSON(x)
		}
		return m
	case []any:
		s := make([]any, len(t))
		for i, x := range t {
			s[i] = deepCopyJSON(x)
		}
		return s
	}
	return v
}

// redactSecretPair hides the values of two Secrets, as the detail pane
// does, while still saying which keys hold different values: what a
// comparison of Secrets is for.
func redactSecretPair(a, b map[string]any) {
	for _, field := range []string{"data", "stringData"} {
		am, _ := dig(a, field).(map[string]any)
		bm, _ := dig(b, field).(map[string]any)
		mark := func(m, other map[string]any) {
			for k, v := range m {
				ov, both := other[k]
				if both && !reflect.DeepEqual(v, ov) {
					m[k] = "<redacted, differs>"
				} else {
					m[k] = "<redacted>"
				}
			}
		}
		ac, bc := maps.Clone(am), maps.Clone(bm)
		mark(am, bc)
		mark(bm, ac)
	}
}

func comparableYAML(obj map[string]any) string {
	if obj == nil {
		return ""
	}
	b, err := yaml.Marshal(obj)
	if err != nil {
		return "# " + err.Error()
	}
	return string(b)
}

// sides renders both objects as the toggles ask.
func (v *compareView) sides() (string, string) {
	a := normalizeForCompare(v.aObj, v.specOnly, v.rawMetadata)
	b := normalizeForCompare(v.bObj, v.specOnly, v.rawMetadata)
	if v.item.Kind == "Secret" && v.item.Group == "" {
		redactSecretPair(a, b)
	}
	return comparableYAML(a), comparableYAML(b)
}

// refresh renders the sides again and keeps the diff's own state, as its
// scroll, unless the texts changed.
func (v *compareView) refresh() {
	v.aYAML, v.bYAML = v.sides()
	if v.diff == nil {
		v.diff = &editor.DiffState{Inline: editor.DiffInlineWord}
	}
	if v.diffForA != v.aYAML || v.diffForB != v.bYAML {
		lang := editor.LanguageFor("resource.yaml")
		v.diff.Old, v.diff.New = editor.NewBuffer(v.aYAML), editor.NewBuffer(v.bYAML)
		v.diff.Old.SetLanguage(lang)
		v.diff.New.SetLanguage(lang)
		v.diffForA, v.diffForB = v.aYAML, v.bYAML
	}
	v.diff.Layout = editor.DiffSplit
	if v.unified {
		v.diff.Layout = editor.DiffUnified
	}
	v.diff.ExpandUnchanged = v.showUnchanged || v.identical()
}

func (v *compareView) identical() bool {
	return v.aYAML != "" && v.aYAML == v.bYAML
}

// openCompare shows two objects of item side by side.
func (a *App) openResourceCompare(item KindItem, x, y compareRef) {
	v := &compareView{item: item, a: x, b: y}
	if old := a.rcmp; old != nil {
		v.specOnly, v.rawMetadata, v.unified, v.showUnchanged = old.specOnly, old.rawMetadata, old.unified, old.showUnchanged
	}
	a.rcmp = v
	a.cmpMode, a.cmpPicks = false, nil
	if a.page == pageCompare {
		a.loadResourceCompare()
		return
	}
	a.showPage(pageCompare)
}

func (a *App) loadResourceCompare() {
	v := a.rcmp
	if v == nil {
		return
	}
	v.gen++
	gen := v.gen
	for _, side := range []byte{'a', 'b'} {
		ref := v.a
		if side == 'b' {
			ref = v.b
		}
		go func() {
			read, err := a.client.GetResource(context.Background(), v.item.Resource, v.item.groupParam(), ref.Namespace, ref.Name)
			a.post(func() {
				if a.rcmp != v || v.gen != gen {
					return
				}
				// A failed reload keeps what the side showed: the stale
				// object says more than a banner that it failed.
				if side == 'a' {
					v.aDone = true
					if err == nil {
						v.aObj, v.aErr = read.Resource, nil
					} else if v.aObj == nil {
						v.aErr = err
					}
				} else {
					v.bDone = true
					if err == nil {
						v.bObj, v.bErr = read.Resource, nil
					} else if v.bObj == nil {
						v.bErr = err
					}
				}
				if v.aDone && v.bDone {
					v.settled = true
				}
				v.refresh()
			})
		}()
	}
}

// closeCompare goes back to the list the comparison was started from.
func (a *App) closeCompare() {
	item := a.rcmp.item
	a.page = ""
	if item.ID() != a.item.ID() {
		a.showKind(item)
	} else {
		a.reloadList()
	}
}

func (a *App) swapCompare() {
	v := a.rcmp
	v.a, v.b = v.b, v.a
	v.aObj, v.bObj = v.bObj, v.aObj
	v.aErr, v.bErr = v.bErr, v.aErr
	v.refresh()
}

// openComparePicker asks for another object of item to put on side.
func (a *App) openComparePicker(item KindItem, source compareRef, side byte, launch bool) {
	p := &comparePicker{open: true, item: item, source: source, side: side, launch: launch, loading: true}
	a.cmpPicker = p
	go func() {
		list, err := a.client.ListResources(context.Background(), item.Resource, item.groupParam(), nil)
		a.post(func() {
			if a.cmpPicker != p {
				return
			}
			p.loading, p.err, p.coverage = false, err, list.Coverage
			for _, it := range list.Items {
				if name := str(it, "metadata", "name"); name != "" {
					p.list = append(p.list, compareRef{Namespace: str(it, "metadata", "namespace"), Name: name})
				}
			}
		})
	}()
}

func (a *App) pickCompare(p *comparePicker, r compareRef) {
	p.open = false
	if p.launch {
		a.openResourceCompare(p.item, p.source, r)
		return
	}
	v := a.rcmp
	if v == nil {
		return
	}
	if p.side == 'a' {
		v.a, v.aObj, v.aErr, v.aDone = r, nil, nil, false
	} else {
		v.b, v.bObj, v.bErr, v.bDone = r, nil, nil, false
	}
	v.settled = false
	a.loadResourceCompare()
}

// toggleCompareMode turns the list's compare mode on or off; leaving it
// drops the picks.
func (a *App) toggleCompareMode() {
	a.cmpMode = !a.cmpMode
	a.cmpPicks = nil
	if a.cmpMode {
		a.closeDetail()
	}
}

func (a *App) submitComparePicks() {
	if len(a.cmpPicks) != comparePickCap {
		return
	}
	a.openResourceCompare(a.item, a.cmpPicks[0], a.cmpPicks[1])
}
