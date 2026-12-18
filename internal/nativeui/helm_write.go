package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/skyhook-io/radar/internal/helm"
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
	from       *helm.SourceUpgradeSelection
	note       string
	// steps is what Helm reported while the upgrade ran; finished holds the
	// dialog open on them for a moment once it succeeded.
	steps      []helmStep
	stepScroll ui.ScrollState
	finished   bool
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
	busy       bool
	err        error
	review     *helmReview
	// from is the source chosen for this upgrade, when it is not the one
	// Radar follows on its own.
	from *helm.SourceUpgradeSelection
}

type helmUninstall struct {
	open  bool
	typed string
	busy  bool
	err   error
}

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
			ed.code = valuesEditor(text, text)
		})
	}()
}

// valuesEditor edits text as YAML, marking what differs from base.
func valuesEditor(text, base string) *editor.State {
	buf := editor.NewBuffer(text)
	buf.SetLanguage(editor.LanguageFor("values.yaml"))
	return &editor.State{Buffer: buf, DiffBase: editor.NewBuffer(base)}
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
		a.post(func() {
			if r.upgrade != u {
				return
			}
			u.loading, u.info, u.infoErr, u.versions = false, info, err, versions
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
			u.code = valuesEditor(text, text)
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
	version, repo, from := u.version, u.info.RepositoryName, u.from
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
		var bound *helm.SourceUpgradeSelection
		note := ""
		switch {
		case err != nil:
		case from != nil:
			var sp helm.ValuesPreviewResponse
			sp, err = a.client.HelmSourcePreview(ctx, r.row.Storage, r.row.Name, vals, version, *from)
			sel := *from
			sel.PreviewDigest = sp.PreviewDigest
			bound, p.ManifestDiff, note = &sel, sp.ManifestDiff, sourcePreviewNote(*from, sp)
		default:
			p, err = a.client.HelmPreview(ctx, r.row.Storage, r.row.Name, vals, version, repo)
		}
		a.post(func() {
			if r.upgrade != u {
				return
			}
			u.busy = false
			if sourceMustBeChosen(err) {
				a.reopenChartSource(r, err.Error())
				return
			}
			if err != nil {
				u.err = err
				return
			}
			u.review = &helmReview{open: true, diff: newDiffText(p.ManifestDiff), values: vals, version: version, repository: repo, upgrade: true,
				from: bound, note: note}
		})
	}()
}

func sourcePreviewNote(sel helm.SourceUpgradeSelection, p helm.ValuesPreviewResponse) string {
	recorded := "not recorded"
	if p.BaselineSource != nil {
		recorded = firstNonEmpty(p.BaselineSource.URL, p.BaselineSource.Reference)
	}
	baseline := "unknown"
	if p.BaselineRevision > 0 {
		baseline = fmt.Sprint(p.BaselineRevision)
	}
	return fmt.Sprintf("Selected source: %s. Baseline revision: %s, recorded source: %s.", firstNonEmpty(sel.Source.URL, sel.Source.Reference), baseline, recorded)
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
	rv.busy, rv.err, rv.steps, rv.finished = true, nil, nil, false
	u := r.upgrade
	step := func(s helmStep) {
		a.post(func() {
			rv.steps = append(rv.steps, s)
			rv.stepScroll.Y = 1e9
		})
	}
	go func() {
		// Not the dialog's: closing it must not cancel an upgrade Helm has begun.
		ctx := context.Background()
		var err error
		if rv.from != nil {
			err = a.client.HelmSourceUpgradeStream(ctx, r.row.Storage, r.row.Name, rv.values, rv.version, *rv.from, step)
		} else if rv.upgrade {
			err = a.client.HelmUpgradeStream(ctx, r.row.Storage, r.row.Name, rv.version, rv.repository, rv.values, step)
		} else {
			err = a.client.HelmApplyValues(ctx, r.row.Storage, r.row.Name, rv.values)
		}
		a.post(func() {
			rv.busy = false
			if err != nil && (rv.from != nil || sourceMustBeChosen(err)) && !IsContextChanged(err) {
				a.reopenChartSource(r, err.Error())
				return
			}
			if err != nil {
				rv.err = err
				if rv.upgrade {
					rv.steps = append(rv.steps, helmStep{"error", err.Error()})
					rv.stepScroll.Y = 1e9
					if u != nil && !u.open {
						a.toast = fmt.Sprintf("Upgrading %s failed: %v", r.row.Name, err)
					}
				}
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			a.helm.checkedAt = time.Time{}
			if rv.upgrade {
				rv.finished = true
				rv.steps = append(rv.steps, helmStep{"complete", "Successfully upgraded to " + rv.version})
				rv.stepScroll.Y = 1e9
				a.notice = fmt.Sprintf("Upgraded %s to %s", r.row.Name, rv.version)
				time.AfterFunc(installShownFor, func() {
					a.post(func() {
						if r.upgrade == u {
							r.upgrade = nil
						}
					})
				})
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
