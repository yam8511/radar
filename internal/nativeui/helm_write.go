package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"sigs.k8s.io/yaml"
)

// Helm writes render the chart and wait for Helm, which can take minutes on
// a large release; the preview may download the chart first.
const (
	helmWriteTimeout   = 10 * time.Minute
	helmPreviewTimeout = 3 * time.Minute
)

// HelmUpgradeInfo is where Radar would upgrade the release from, or why it
// cannot tell.
type HelmUpgradeInfo struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	RepositoryName  string `json:"repositoryName"`
	SourceType      string `json:"sourceType"`
	ChartRef        string `json:"chartRef"`
	Error           string `json:"error"`
	SourceIssue     string `json:"sourceIssue"`
}

// HelmValuesPreview is a dry run of the release with new values or a new
// chart version: the manifest diff against what is deployed.
type HelmValuesPreview struct {
	CurrentValues    map[string]any `json:"currentValues"`
	NewValues        map[string]any `json:"newValues"`
	ManifestDiff     string         `json:"manifestDiff"`
	BaselineRevision int            `json:"baselineRevision"`
}

type HelmTextDiff struct {
	Diff string `json:"diff"`
}

type HelmResourceRef struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type HelmResourceDiff struct {
	Added    []HelmResourceRef `json:"added"`
	Removed  []HelmResourceRef `json:"removed"`
	Modified []struct {
		HelmResourceRef
		Summary    string `json:"summary"`
		FieldCount int    `json:"fieldCount"`
	} `json:"modified"`
	Unchanged       []HelmResourceRef `json:"unchanged"`
	ParseErrorCount int               `json:"parseErrorCount"`
}

func (c *Client) HelmUpgradeInfo(ctx context.Context, ns, name string) (HelmUpgradeInfo, error) {
	var out HelmUpgradeInfo
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodGet, helmPath(ns, name)+"/upgrade-info", nil, nil, &out)
	return out, err
}

// HelmVersions are the chart versions the release could move to, newest
// first.
func (c *Client) HelmVersions(ctx context.Context, ns, name string) ([]string, error) {
	var out []string
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodGet, helmPath(ns, name)+"/versions", nil, nil, &out)
	return out, err
}

// HelmPreview renders the release with values, at version when one is given
// and otherwise with the chart Helm stored.
func (c *Client) HelmPreview(ctx context.Context, ns, name string, values map[string]any, version, repository string) (HelmValuesPreview, error) {
	body := map[string]any{"values": values}
	if version != "" {
		body["version"] = version
	}
	if repository != "" {
		body["repository"] = repository
	}
	var out HelmValuesPreview
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodPost, helmPath(ns, name)+"/values/preview", nil, body, &out)
	return out, err
}

func (c *Client) HelmApplyValues(ctx context.Context, ns, name string, values map[string]any) error {
	return c.sendTimeout(ctx, helmWriteTimeout, http.MethodPut, helmPath(ns, name)+"/values", nil, map[string]any{"values": values}, nil)
}

func (c *Client) HelmUpgrade(ctx context.Context, ns, name, version, repository string, values map[string]any) error {
	q := url.Values{"version": {version}}
	if repository != "" {
		q.Set("repository", repository)
	}
	return c.sendTimeout(ctx, helmWriteTimeout, http.MethodPost, helmPath(ns, name)+"/upgrade", q, map[string]any{"values": values}, nil)
}

func (c *Client) HelmUninstall(ctx context.Context, ns, name string) error {
	return c.sendTimeout(ctx, helmWriteTimeout, http.MethodDelete, helmPath(ns, name), nil, nil, nil)
}

func revisionPair(from, to int) url.Values {
	return url.Values{"revision1": {strconv.Itoa(from)}, "revision2": {strconv.Itoa(to)}}
}

func (c *Client) HelmManifestDiff(ctx context.Context, ns, name string, from, to int) (HelmTextDiff, error) {
	var out HelmTextDiff
	err := c.do(ctx, http.MethodGet, helmPath(ns, name)+"/diff", revisionPair(from, to), &out)
	return out, err
}

func (c *Client) HelmValuesDiff(ctx context.Context, ns, name string, from, to int, all bool) (HelmTextDiff, error) {
	q := revisionPair(from, to)
	if all {
		q.Set("all", "true")
	}
	var out HelmTextDiff
	err := c.do(ctx, http.MethodGet, helmPath(ns, name)+"/values/diff", q, &out)
	return out, err
}

func (c *Client) HelmResourceDiff(ctx context.Context, ns, name string, from, to int) (HelmResourceDiff, error) {
	var out HelmResourceDiff
	err := c.do(ctx, http.MethodGet, helmPath(ns, name)+"/resources/diff", revisionPair(from, to), &out)
	return out, err
}

// helmSourceIssueText says why Radar will not upgrade from the source it
// found, and what would let it.
func helmSourceIssueText(issue string) string {
	switch issue {
	case "release_changing":
		return "A Helm operation is in progress on this release. Wait for it to finish."
	case "source_confirmation_required":
		return "The recorded chart source needs confirming before an upgrade."
	case "source_change_required":
		return "The previous chart change failed, so a source has to be chosen again."
	case "repo_index_error":
		return "A configured Helm repository index could not be read. Fix or refresh that repository."
	case "ambiguous_repository", "ambiguous_source":
		return "More than one configured source matches this chart, so Radar will not guess which one it came from."
	case "source_unavailable":
		return "The recorded source is not configured here, or cannot confirm the installed chart version."
	case "untracked":
		return "Radar cannot tell where this chart was installed from."
	}
	return ""
}

// parseValues reads values as the user edited them. Empty text is no
// values, so the release falls back to the chart's defaults.
func parseValues(text string) (map[string]any, error) {
	out := map[string]any{}
	if strings.TrimSpace(text) == "" {
		return out, nil
	}
	if err := yaml.Unmarshal([]byte(text), &out); err != nil {
		return nil, fmt.Errorf("the values are not valid YAML: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// diffText is a unified diff shown with its added and removed lines tinted.
type diffText struct {
	st    *editor.State
	kinds []byte
	empty bool
}

func newDiffText(text string) *diffText {
	text = strings.TrimRight(text, "\n")
	buf := editor.NewBuffer(text)
	d := &diffText{st: &editor.State{Buffer: buf, ReadOnly: true, NoActiveLine: true}, empty: strings.TrimSpace(text) == ""}
	for _, l := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
			d.kinds = append(d.kinds, 0)
		case strings.HasPrefix(l, "+"):
			d.kinds = append(d.kinds, '+')
		case strings.HasPrefix(l, "-"):
			d.kinds = append(d.kinds, '-')
		case strings.HasPrefix(l, "@@"):
			d.kinds = append(d.kinds, '@')
		default:
			d.kinds = append(d.kinds, 0)
		}
	}
	return d
}

// helmValuesEdit is the Values tab while the user edits the release's values.
type helmValuesEdit struct {
	code   *editor.State
	err    error
	busy   bool
	review *helmReview
}

// helmReview is a rendered change waiting for the user to apply it: exactly
// the values and version that were previewed are what gets applied.
type helmReview struct {
	open       bool
	busy       bool
	err        error
	diff       *diffText
	values     map[string]any
	version    string
	repository string
	upgrade    bool
}

// helmUpgrade is the upgrade dialog: pick a version, optionally edit the
// values, preview, then apply.
type helmUpgrade struct {
	open       bool
	loading    bool
	info       HelmUpgradeInfo
	infoErr    error
	versions   []string
	version    string
	editValues bool
	code       *editor.State
	userValues map[string]any
	busy       bool
	err        error
	review     *helmReview

	source    *HelmSourceStatus
	sourceErr error
	pick      string
	recording bool
	recordErr error
}

type helmUninstall struct {
	open  bool
	typed string
	busy  bool
	err   error
}

// helmCompare is two revisions side by side.
type helmCompare struct {
	from, to int
	view     int
	all      bool
	gen      int
	loading  bool
	err      error
	manifest *diffText
	values   *diffText
	res      *HelmResourceDiff
}

const (
	compareManifest = iota
	compareValues
	compareResources
)

func (a *App) startValuesEdit(r *helmRelease) {
	ed := &helmValuesEdit{busy: true}
	r.edit = ed
	go func() {
		vals, err := a.client.HelmValues(context.Background(), r.row.Storage, r.row.Name, false)
		text := ""
		if err == nil {
			text, err = valuesYAML(vals)
		}
		a.post(func() {
			if r.edit != ed {
				return
			}
			ed.busy = false
			if err != nil {
				ed.err = err
				return
			}
			buf := editor.NewBuffer(text)
			buf.SetLanguage(editor.LanguageFor("values.yaml"))
			ed.code = &editor.State{Buffer: buf, DiffBase: editor.NewBuffer(text)}
		})
	}()
}

func (a *App) previewValuesEdit(r *helmRelease) {
	ed := r.edit
	if ed == nil || ed.busy || ed.code == nil {
		return
	}
	vals, err := parseValues(ed.code.Buffer.String())
	if err != nil {
		ed.err = err
		return
	}
	ed.busy, ed.err = true, nil
	go func() {
		p, err := a.client.HelmPreview(context.Background(), r.row.Storage, r.row.Name, vals, "", "")
		a.post(func() {
			if r.edit != ed {
				return
			}
			ed.busy = false
			if err != nil {
				ed.err = err
				return
			}
			ed.review = &helmReview{open: true, diff: newDiffText(p.ManifestDiff), values: vals}
		})
	}()
}

func (a *App) openUpgrade(r *helmRelease) {
	u := &helmUpgrade{open: true, loading: true}
	r.upgrade = u
	go func() {
		ctx := context.Background()
		info, err := a.client.HelmUpgradeInfo(ctx, r.row.Storage, r.row.Name)
		var versions []string
		if err == nil && info.Error == "" && info.SourceIssue == "" {
			versions, err = a.client.HelmVersions(ctx, r.row.Storage, r.row.Name)
		}
		var source *HelmSourceStatus
		var sourceErr error
		if err == nil && sourceCanBeRecorded(info.SourceIssue) {
			st, serr := a.client.HelmSourceStatus(ctx, r.row.Storage, r.row.Name)
			source, sourceErr = &st, serr
			if serr != nil {
				source = nil
			}
		}
		a.post(func() {
			if r.upgrade != u {
				return
			}
			u.loading, u.info, u.infoErr, u.versions = false, info, err, versions
			u.source, u.sourceErr, u.pick = source, sourceErr, "0"
			u.version = info.LatestVersion
			if u.version == "" && len(versions) > 0 {
				u.version = versions[0]
			}
		})
	}()
}

// upgradeBlocked says why the dialog offers no upgrade.
func (u *helmUpgrade) blocked() string {
	switch {
	case u.infoErr != nil:
		return u.infoErr.Error()
	case u.info.SourceIssue == "repo_index_error", u.info.SourceIssue == "source_unavailable":
		return strings.TrimSpace(helmSourceIssueText(u.info.SourceIssue) + " " + sentence(u.info.Error))
	case u.info.SourceIssue != "":
		return helmSourceIssueText(u.info.SourceIssue)
	case u.info.Error != "":
		return u.info.Error
	case len(u.versions) == 0:
		return "No chart version was found in the release's source."
	}
	return ""
}

func (a *App) setUpgradeEditValues(r *helmRelease, on bool) {
	u := r.upgrade
	if u == nil {
		return
	}
	u.editValues = on
	if !on || u.code != nil {
		return
	}
	u.busy = true
	go func() {
		vals, err := a.client.HelmValues(context.Background(), r.row.Storage, r.row.Name, false)
		text := ""
		if err == nil {
			text, err = valuesYAML(vals)
		}
		a.post(func() {
			if r.upgrade != u {
				return
			}
			u.busy = false
			if err != nil {
				u.err = err
				return
			}
			buf := editor.NewBuffer(text)
			buf.SetLanguage(editor.LanguageFor("values.yaml"))
			u.code = &editor.State{Buffer: buf, DiffBase: editor.NewBuffer(text)}
		})
	}()
}

// previewUpgrade renders the release at the chosen version. Without edited
// values it renders the values the release has now, and those are what the
// upgrade then applies.
func (a *App) previewUpgrade(r *helmRelease) {
	u := r.upgrade
	if u == nil || u.busy || u.version == "" {
		return
	}
	var edited map[string]any
	if u.editValues {
		if u.code == nil {
			return
		}
		vals, err := parseValues(u.code.Buffer.String())
		if err != nil {
			u.err = err
			return
		}
		edited = vals
	}
	u.busy, u.err = true, nil
	version, repo := u.version, u.info.RepositoryName
	go func() {
		ctx := context.Background()
		vals := edited
		var err error
		if vals == nil {
			var cur map[string]any
			cur, err = a.client.HelmValues(ctx, r.row.Storage, r.row.Name, false)
			if err == nil {
				vals = userSupplied(cur)
			}
		}
		var p HelmValuesPreview
		if err == nil {
			p, err = a.client.HelmPreview(ctx, r.row.Storage, r.row.Name, vals, version, repo)
		}
		a.post(func() {
			if r.upgrade != u {
				return
			}
			u.busy = false
			if err != nil {
				u.err = err
				return
			}
			u.review = &helmReview{open: true, diff: newDiffText(p.ManifestDiff), values: vals, version: version, repository: repo, upgrade: true}
		})
	}()
}

// userSupplied takes the user's values out of the values response, which
// wraps them when the chart's defaults are not included.
func userSupplied(vals map[string]any) map[string]any {
	if uv, ok := vals["userSupplied"]; ok && len(vals) == 1 {
		m, _ := uv.(map[string]any)
		vals = m
	}
	if vals == nil {
		vals = map[string]any{}
	}
	return vals
}

func (a *App) applyReview(r *helmRelease, rv *helmReview) {
	if rv == nil || rv.busy {
		return
	}
	rv.busy, rv.err = true, nil
	go func() {
		ctx := context.Background()
		var err error
		if rv.upgrade {
			err = a.client.HelmUpgrade(ctx, r.row.Storage, r.row.Name, rv.version, rv.repository, rv.values)
		} else {
			err = a.client.HelmApplyValues(ctx, r.row.Storage, r.row.Name, rv.values)
		}
		a.post(func() {
			rv.busy = false
			if err != nil {
				rv.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			if rv.upgrade {
				a.notice = fmt.Sprintf("Upgraded %s to %s", r.row.Name, rv.version)
				r.upgrade = nil
			} else {
				a.notice = "Applied the new values to " + r.row.Name
				r.edit = nil
			}
			a.loadHelmRelease(r)
			a.loadHelm()
		})
	}()
}

func (a *App) runUninstall(r *helmRelease) {
	un := r.uninstall
	if un == nil || un.busy || un.typed != r.row.Name {
		return
	}
	un.busy, un.err = true, nil
	go func() {
		err := a.client.HelmUninstall(context.Background(), r.row.Storage, r.row.Name)
		a.post(func() {
			un.busy = false
			if err != nil {
				un.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			a.notice = "Uninstalled " + r.row.Name
			if a.helm.open == r {
				a.helm.open = nil
			}
			a.loadHelm()
		})
	}()
}

// openCompare compares from with to; with no pair given it compares the
// revision before the current one with the current one.
func (a *App) openCompare(r *helmRelease, from, to int) {
	if to == 0 {
		to = r.data.Revision
	}
	if from == 0 {
		for _, h := range r.data.History {
			if h.Revision < to && h.Revision > from {
				from = h.Revision
			}
		}
	}
	if from == 0 || from == to {
		return
	}
	cmpState := &helmCompare{from: from, to: to}
	if r.compare != nil {
		cmpState.view, cmpState.all = r.compare.view, r.compare.all
	}
	r.compare = cmpState
	a.loadCompare(r)
}

func (a *App) loadCompare(r *helmRelease) {
	cs := r.compare
	if cs == nil {
		return
	}
	cs.gen++
	gen := cs.gen
	cs.loading, cs.err = true, nil
	from, to, all := cs.from, cs.to, cs.all
	go func() {
		ctx := context.Background()
		man, err := a.client.HelmManifestDiff(ctx, r.row.Storage, r.row.Name, from, to)
		var vals HelmTextDiff
		var res HelmResourceDiff
		if err == nil {
			vals, err = a.client.HelmValuesDiff(ctx, r.row.Storage, r.row.Name, from, to, all)
		}
		if err == nil {
			res, err = a.client.HelmResourceDiff(ctx, r.row.Storage, r.row.Name, from, to)
		}
		a.post(func() {
			if r.compare != cs || gen != cs.gen {
				return
			}
			cs.loading, cs.err = false, err
			if err != nil {
				return
			}
			cs.manifest, cs.values, cs.res = newDiffText(man.Diff), newDiffText(vals.Diff), &res
		})
	}()
}

type HelmSourceCandidate struct {
	Type      string `json:"type"`
	Reference string `json:"reference"`
	URL       string `json:"url,omitempty"`
}

// HelmSourceStatus is what Radar knows of where a release's chart came from.
// Candidates are configured sources that publish the exact chart version.
type HelmSourceStatus struct {
	Changing             bool                  `json:"changing"`
	Confirmed            bool                  `json:"confirmed"`
	SourceChangeRequired bool                  `json:"sourceChangeRequired"`
	Recorded             *HelmSourceCandidate  `json:"recorded"`
	Candidates           []HelmSourceCandidate `json:"candidates"`
}

func (c *Client) HelmSourceStatus(ctx context.Context, ns, name string) (HelmSourceStatus, error) {
	var out HelmSourceStatus
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodGet, helmPath(ns, name)+"/source", nil, nil, &out)
	return out, err
}

// HelmRecordSource records src as where the release's chart came from. The
// server first checks the package src serves against the chart Helm stored.
func (c *Client) HelmRecordSource(ctx context.Context, ns, name string, src HelmSourceCandidate) error {
	return c.sendTimeout(ctx, helmPreviewTimeout, http.MethodPut, helmPath(ns, name)+"/source", nil, src, nil)
}

// sourceCanBeRecorded reports whether recording one of the configured
// sources would let the upgrade go ahead. A failed chart change needs a
// source chosen with a preview, which only the web UI offers.
func sourceCanBeRecorded(issue string) bool {
	switch issue {
	case "untracked", "source_confirmation_required", "ambiguous_repository", "ambiguous_source":
		return true
	}
	return false
}

func (a *App) recordSource(r *helmRelease) {
	u := r.upgrade
	if u == nil || u.source == nil || u.recording {
		return
	}
	i, err := strconv.Atoi(u.pick)
	if err != nil || i < 0 || i >= len(u.source.Candidates) {
		return
	}
	src := u.source.Candidates[i]
	u.recording, u.recordErr = true, nil
	go func() {
		err := a.client.HelmRecordSource(context.Background(), r.row.Storage, r.row.Name, src)
		a.post(func() {
			if r.upgrade != u {
				return
			}
			u.recording = false
			if err != nil {
				u.recordErr = err
				return
			}
			a.notice = "Recorded " + src.Reference + " as the chart's source"
			a.openUpgrade(r)
		})
	}()
}
