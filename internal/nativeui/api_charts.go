package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/skyhook-io/radar/internal/helm"
)

func (c *Client) HelmRepositories(ctx context.Context) ([]helm.HelmRepository, error) {
	var out []helm.HelmRepository
	err := c.do(ctx, http.MethodGet, "/helm/repositories", nil, &out)
	return out, err
}

func (c *Client) UpdateHelmRepository(ctx context.Context, name string) error {
	return c.sendTimeout(ctx, helmPreviewTimeout, http.MethodPost, "/helm/repositories/"+url.PathEscape(name)+"/update", nil, nil, nil)
}

// AddHelmRepository adds a repository and answers the name Radar saved it
// under. With a release named, Radar also records it as that release's source.
func (c *Client) AddHelmRepository(ctx context.Context, req helm.AddRepositoryRequest) (string, error) {
	var out struct {
		Name string `json:"name"`
	}
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodPost, "/helm/repositories", nil, req, &out)
	return out.Name, err
}

func (c *Client) HelmOCISources(ctx context.Context) ([]string, error) {
	var out []string
	err := c.do(ctx, http.MethodGet, "/helm/oci-sources", nil, &out)
	return out, err
}

func (c *Client) ChangeHelmOCISource(ctx context.Context, method, source string) ([]string, error) {
	var out []string
	err := c.sendTimeout(ctx, helmPreviewTimeout, method, "/helm/oci-sources", nil, map[string]any{"source": source}, &out)
	return out, err
}

func (c *Client) SearchCharts(ctx context.Context, query string, allVersions bool) (helm.ChartSearchResult, error) {
	q := url.Values{}
	if query != "" {
		q.Set("query", query)
	}
	if allVersions {
		q.Set("allVersions", "true")
	}
	var out helm.ChartSearchResult
	err := c.do(ctx, http.MethodGet, "/helm/charts", q, &out)
	return out, err
}

func chartPath(base, repo, chart, version string) string {
	p := base + "/" + url.PathEscape(repo) + "/" + url.PathEscape(chart)
	if version != "" {
		p += "/" + url.PathEscape(version)
	}
	return p
}

// ChartDetail reads a chart of a configured repository. Radar downloads the
// package for it.
func (c *Client) ChartDetail(ctx context.Context, repo, chart, version string) (helm.ChartDetail, error) {
	var out helm.ChartDetail
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodGet, chartPath("/helm/charts", repo, chart, version), nil, nil, &out)
	return out, err
}

type hubQuery struct {
	text               string
	offset, limit      int
	official, verified bool
	sort               string
}

func (c *Client) SearchArtifactHub(ctx context.Context, h hubQuery) (helm.ArtifactHubSearchResult, error) {
	q := url.Values{"query": {h.text}, "limit": {strconv.Itoa(h.limit)}}
	if h.offset > 0 {
		q.Set("offset", strconv.Itoa(h.offset))
	}
	if h.official {
		q.Set("official", "true")
	}
	if h.verified {
		q.Set("verified", "true")
	}
	if h.sort != "" && h.sort != hubSortRelevance {
		q.Set("sort", h.sort)
	}
	var out helm.ArtifactHubSearchResult
	err := c.do(ctx, http.MethodGet, "/helm/artifacthub/search", q, &out)
	return out, err
}

func (c *Client) ArtifactHubChart(ctx context.Context, repo, chart, version string) (helm.ArtifactHubChartDetail, error) {
	var out helm.ArtifactHubChartDetail
	err := c.do(ctx, http.MethodGet, chartPath("/helm/artifacthub/charts", repo, chart, version), nil, &out)
	return out, err
}

// InstallChart installs a release and calls progress with each step Helm
// reports, on the request's goroutine.
func (c *Client) InstallChart(ctx context.Context, req helm.InstallRequest, progress func(helm.InstallProgress)) error {
	var failed error
	done := false
	err := c.stream(ctx, http.MethodPost, "/helm/releases/install-stream", nil, req, func(ev StreamEvent) {
		var e struct {
			Type      string `json:"type"`
			ErrorCode string `json:"errorCode"`
			helm.InstallProgress
		}
		if err := json.Unmarshal(ev.Data, &e); err != nil {
			return
		}
		switch e.Type {
		case "progress":
			if e.Message != "" {
				progress(e.InstallProgress)
			}
		case "complete":
			done = true
		case "error":
			done, failed = true, &APIError{Status: http.StatusInternalServerError, Message: firstNonEmpty(e.Message, "Install failed"), Code: e.ErrorCode}
		}
	})
	switch {
	case err != nil:
		return err
	case failed != nil:
		return failed
	case !done:
		return errors.New("Radar stopped reporting before the install finished. Check the release before trying again.")
	}
	return nil
}

func (c *Client) HelmUpgradeChecks(ctx context.Context, namespaces []string) (map[string]*helm.UpgradeInfo, error) {
	var out helm.BatchUpgradeInfo
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodGet, "/helm/upgrade-check", nsQuery(namespaces), nil, &out)
	return out.Releases, err
}

func (c *Client) HelmSourceStatus(ctx context.Context, ns, name string) (helm.ChartSourceStatus, error) {
	var out helm.ChartSourceStatus
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodGet, helmPath(ns, name)+"/source", nil, nil, &out)
	return out, err
}

// HelmRecordSource records src as where the release's chart came from. The
// server first checks the package src serves against the chart Helm stored.
func (c *Client) HelmRecordSource(ctx context.Context, ns, name string, src helm.ChartSourceCandidate) error {
	return c.sendTimeout(ctx, helmPreviewTimeout, http.MethodPut, helmPath(ns, name)+"/source", nil, src, nil)
}

// HelmSourceVersions are the versions src publishes of the release's chart.
func (c *Client) HelmSourceVersions(ctx context.Context, ns, name string, src helm.ChartSourceCandidate) ([]string, error) {
	q := url.Values{"type": {src.Type}, "reference": {src.Reference}}
	if src.URL != "" {
		q.Set("url", src.URL)
	}
	var out []string
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodGet, helmPath(ns, name)+"/source/versions", q, nil, &out)
	return out, err
}

// HelmSourcePreview renders the release from a chosen source. The answer's
// digest binds the upgrade to what was rendered.
func (c *Client) HelmSourcePreview(ctx context.Context, ns, name string, values map[string]any, version string, sel helm.SourceUpgradeSelection) (helm.ValuesPreviewResponse, error) {
	var out helm.ValuesPreviewResponse
	err := c.sendTimeout(ctx, helmPreviewTimeout, http.MethodPost, helmPath(ns, name)+"/source/preview", nil,
		map[string]any{"values": values, "version": version, "sourceUpgrade": sel}, &out)
	return out, err
}

func (c *Client) HelmSourceUpgrade(ctx context.Context, ns, name string, values map[string]any, version string, sel helm.SourceUpgradeSelection) error {
	return c.sendTimeout(ctx, helmWriteTimeout, http.MethodPost, helmPath(ns, name)+"/source/upgrade", url.Values{"version": {version}},
		map[string]any{"values": values, "sourceUpgrade": sel}, nil)
}

// sourceMustBeChosen reports whether Radar refused because the chart's source
// changed or was never settled, so it has to be chosen again.
func sourceMustBeChosen(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && (ae.Code == "chart_source_changed" || ae.Code == "chart_source_required")
}
