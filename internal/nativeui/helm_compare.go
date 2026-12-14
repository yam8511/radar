package nativeui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

type HelmHook struct {
	Name            string   `json:"name"`
	Namespace       string   `json:"namespace"`
	Kind            string   `json:"kind"`
	ManifestChanged bool     `json:"manifestChanged"`
	Events          []string `json:"events"`
	Weight          int      `json:"weight"`
	Status          string   `json:"status"`
}

type HelmHooksDiff struct {
	Added     []HelmHook `json:"added"`
	Removed   []HelmHook `json:"removed"`
	Modified  []HelmHook `json:"modified"`
	Unchanged []HelmHook `json:"unchanged"`
}

type HelmResourceRef struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
}

type HelmFieldChange struct {
	Path     string `json:"path"`
	OldValue any    `json:"oldValue"`
	NewValue any    `json:"newValue"`
}

type HelmResourceChange struct {
	HelmResourceRef
	Summary    string            `json:"summary"`
	FieldCount int               `json:"fieldCount"`
	Fields     []HelmFieldChange `json:"fields"`
}

type HelmResourceDiff struct {
	Added           []HelmResourceRef    `json:"added"`
	Removed         []HelmResourceRef    `json:"removed"`
	Modified        []HelmResourceChange `json:"modified"`
	Unchanged       []HelmResourceRef    `json:"unchanged"`
	ParseErrorCount int                  `json:"parseErrorCount"`
}

func (c *Client) HelmNotesDiff(ctx context.Context, ns, name string, from, to int) (HelmTextDiff, error) {
	var out HelmTextDiff
	err := c.do(ctx, http.MethodGet, helmPath(ns, name)+"/notes/diff", revisionPair(from, to), &out)
	return out, err
}

func (c *Client) HelmHooksDiff(ctx context.Context, ns, name string, from, to int) (HelmHooksDiff, error) {
	var out HelmHooksDiff
	err := c.do(ctx, http.MethodGet, helmPath(ns, name)+"/hooks/diff", revisionPair(from, to), &out)
	return out, err
}

// helmCompare is two revisions of a release compared, as the web UI's
// /helm/compare page: each kind of evidence loads and fails on its own.
type helmCompare struct {
	from, to int
	gen      int

	manifest, effective, overrides, notes helmTextSection

	hooks        *HelmHooksDiff
	hooksErr     error
	hooksLoading bool

	res        *HelmResourceDiff
	resErr     error
	resLoading bool

	jump     string          // the section to bring into view next frame
	expanded map[string]bool // resource lists showing all their rows
}

type helmTextSection struct {
	diff    string
	err     error
	loading bool
	view    *diffText
}

// Sections of the compare page, in the order the page shows them.
var helmCompareSections = [][2]string{
	{"summary", "Summary"},
	{"manifest", "Manifest"},
	{"resources", "Resources"},
	{"effective-values", "Effective Values"},
	{"overrides", "User Overrides"},
	{"hooks", "Hooks"},
	{"notes", "Notes"},
}

// openCompare compares from with to; with no pair given it compares the
// revision before the current one with the current one.
func (a *App) openCompare(r *helmRelease, from, to int) {
	if to == 0 {
		to = r.data.Revision
	}
	if from == 0 {
		from = previousRevision(r.data.History, to)
	}
	if from == 0 || from == to {
		return
	}
	r.compare = &helmCompare{from: from, to: to, expanded: map[string]bool{}}
	a.loadCompare(r)
}

func previousRevision(history []HelmRevision, rev int) int {
	prev := 0
	for _, h := range history {
		if h.Revision < rev && h.Revision > prev {
			prev = h.Revision
		}
	}
	return prev
}

func (a *App) loadCompare(r *helmRelease) {
	cs := r.compare
	if cs == nil || cs.from == cs.to {
		return
	}
	cs.gen++
	gen := cs.gen
	from, to := cs.from, cs.to
	ns, name := r.row.Storage, r.row.Name
	for _, s := range []*helmTextSection{&cs.manifest, &cs.effective, &cs.overrides, &cs.notes} {
		s.loading, s.err = true, nil
	}
	cs.hooksLoading, cs.hooksErr, cs.resLoading, cs.resErr = true, nil, true, nil
	live := func() bool { return r.compare == cs && cs.gen == gen }
	text := func(s *helmTextSection, get func(context.Context) (HelmTextDiff, error)) {
		go func() {
			d, err := get(context.Background())
			a.post(func() {
				if !live() {
					return
				}
				s.loading, s.err = false, err
				if err == nil {
					s.diff, s.view = d.Diff, newDiffText(d.Diff)
				}
			})
		}()
	}
	text(&cs.manifest, func(ctx context.Context) (HelmTextDiff, error) {
		return a.client.HelmManifestDiff(ctx, ns, name, from, to)
	})
	text(&cs.effective, func(ctx context.Context) (HelmTextDiff, error) {
		return a.client.HelmValuesDiff(ctx, ns, name, from, to, true)
	})
	text(&cs.overrides, func(ctx context.Context) (HelmTextDiff, error) {
		return a.client.HelmValuesDiff(ctx, ns, name, from, to, false)
	})
	text(&cs.notes, func(ctx context.Context) (HelmTextDiff, error) {
		return a.client.HelmNotesDiff(ctx, ns, name, from, to)
	})
	go func() {
		d, err := a.client.HelmHooksDiff(context.Background(), ns, name, from, to)
		a.post(func() {
			if live() {
				cs.hooksLoading, cs.hooksErr = false, err
				if err == nil {
					cs.hooks = &d
				}
			}
		})
	}()
	go func() {
		d, err := a.client.HelmResourceDiff(context.Background(), ns, name, from, to)
		a.post(func() {
			if live() {
				cs.resLoading, cs.resErr = false, err
				if err == nil {
					cs.res = &d
				}
			}
		})
	}()
}

// setCompareRevisions changes the pair; a pair of the same revision waits
// for the user to pick another.
func (a *App) setCompareRevisions(r *helmRelease, from, to int) {
	cs := r.compare
	if cs.from == from && cs.to == to {
		return
	}
	cs.from, cs.to = from, to
	cs.manifest, cs.effective, cs.overrides, cs.notes = helmTextSection{}, helmTextSection{}, helmTextSection{}, helmTextSection{}
	cs.hooks, cs.res = nil, nil
	a.loadCompare(r)
}

type diffStats struct {
	changed                    bool
	additions, removals, hunks int
}

// helmDiffStats counts a unified diff's lines; a diff with only headers is
// no change.
func helmDiffStats(diff string) diffStats {
	var s diffStats
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			s.hunks++
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
			s.additions++
		case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---"):
			s.removals++
		}
	}
	s.changed = s.additions+s.removals > 0
	return s
}

func (s diffStats) summary() string {
	if !s.changed {
		return "same"
	}
	return fmt.Sprintf("%d add / %d remove", s.additions, s.removals)
}

func summarizeResourceKinds(refs []HelmResourceRef) string {
	if len(refs) == 0 {
		return "none"
	}
	counts := map[string]int{}
	for _, r := range refs {
		counts[r.Kind]++
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf("%d %s", counts[k], k)
	}
	return strings.Join(parts, ", ")
}

func formatPathLabel(path string) string {
	return strings.ReplaceAll(strings.ReplaceAll(path, "[*]", ""), ".", " / ")
}

func truncateValue(s string) string {
	if len([]rune(s)) > 96 {
		return string([]rune(s)[:93]) + "..."
	}
	return s
}

// formatDiffValue is a field's value as one short line; formatFullDiffValue
// is all of it, for the tooltip.
func formatDiffValue(v any, path string) string {
	switch t := v.(type) {
	case nil:
		return "none"
	case string:
		return truncateValue(t)
	case float64, bool, int, int64:
		return fmt.Sprint(t)
	}
	if s := formatStructuredValue(v, path); s != "" {
		return truncateValue(s)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return truncateValue(fmt.Sprint(v))
	}
	return truncateValue(string(b))
}

func formatFullDiffValue(v any, path string) string {
	switch t := v.(type) {
	case nil:
		return "none"
	case string:
		return t
	case float64, bool, int, int64:
		return fmt.Sprint(t)
	}
	if s := formatStructuredValue(v, path); s != "" {
		return s
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func formatStructuredValue(v any, path string) string {
	m, ok := v.(map[string]any)
	if !ok || !strings.Contains(path, "Probe") {
		return ""
	}
	handler := probeHandler(m)
	if handler == "" {
		return ""
	}
	var details []string
	for _, f := range [][2]string{{"periodSeconds", "period %gs"}, {"timeoutSeconds", "timeout %gs"}, {"failureThreshold", "failure threshold %g"}} {
		if n, ok := m[f[0]].(float64); ok && n > 0 {
			details = append(details, fmt.Sprintf(f[1], n))
		}
	}
	if len(details) == 0 {
		return handler
	}
	return handler + " (" + strings.Join(details, ", ") + ")"
}

func probeHandler(m map[string]any) string {
	if h, ok := m["handler"].(string); ok && h != "" {
		return normalizedProbeHandler(h)
	}
	on := func(sub map[string]any) string {
		if p, ok := sub["port"]; ok && p != nil {
			return " on " + fmt.Sprint(p)
		}
		return ""
	}
	if g, ok := m["httpGet"].(map[string]any); ok {
		scheme, _ := g["scheme"].(string)
		path, _ := g["path"].(string)
		return cmp.Or(scheme, "HTTP") + " GET " + cmp.Or(path, "/") + on(g)
	}
	if t, ok := m["tcpSocket"].(map[string]any); ok {
		return "TCP socket" + on(t)
	}
	if g, ok := m["grpc"].(map[string]any); ok {
		svc, _ := g["service"].(string)
		return "gRPC" + cond(svc != "", " "+svc, "") + on(g)
	}
	if e, ok := m["exec"].(map[string]any); ok {
		if cmdl, ok := e["command"].([]any); ok {
			parts := make([]string, len(cmdl))
			for i, x := range cmdl {
				parts[i] = fmt.Sprint(x)
			}
			return "exec " + strings.Join(parts, " ")
		}
	}
	return ""
}

func normalizedProbeHandler(h string) string {
	switch {
	case strings.HasPrefix(h, "httpGet:"):
		rest := strings.TrimPrefix(h, "httpGet:")
		scheme, target, found := strings.Cut(rest, ":")
		if !found {
			scheme, target = "", rest
		}
		port, path := target, "/"
		if i := strings.Index(target, "/"); i >= 0 {
			port, path = target[:i], target[i:]
		}
		return cmp.Or(scheme, "HTTP") + " GET " + path + cond(port != "", " on "+port, "")
	case strings.HasPrefix(h, "tcpSocket:"):
		port := strings.TrimPrefix(h, "tcpSocket:")
		return "TCP socket" + cond(port != "", " on "+port, "")
	case strings.HasPrefix(h, "grpc:"):
		port, svc, _ := strings.Cut(strings.TrimPrefix(h, "grpc:"), "/")
		return "gRPC" + cond(svc != "", " "+svc, "") + cond(port != "", " on "+port, "")
	}
	return h
}
