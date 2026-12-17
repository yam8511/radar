package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/helm"
)

type chartSourceView int

const (
	sourcesAdded chartSourceView = iota
	sourcesPublic
	sourcesManual
)

// chartSourceDialog is the web UI's TrackChartSourceDialog: where a release's
// chart comes from, and the repositories and OCI registries Radar knows.
type chartSourceDialog struct {
	r     *helmRelease
	chart string
	issue string
	// problem is what stopped an upgrade from the source chosen before, and
	// keep is the values edited for it.
	problem string
	keep    *string

	view   chartSourceView
	oci    bool // the manual form adds an OCI prefix
	sel    string
	filter string
	scroll ui.ScrollState

	status    *helm.ChartSourceStatus
	statusErr error
	loading   bool
	repos     []helm.HelmRepository
	prefixes  []string
	listErr   error

	name, address, prefix string
	busy                  bool

	started   bool
	offset    int
	hubGen    int
	searching bool
	found     []helm.ArtifactHubChart
	foundErr  error
	foundOK   bool
}

func (a *App) openChartSource(r *helmRelease, issue string) *chartSourceDialog {
	d := &chartSourceDialog{r: r, chart: firstNonEmpty(r.data.Chart, r.row.Chart), issue: issue}
	r.source = d
	a.loadChartSource(d)
	return d
}

func (a *App) loadChartSource(d *chartSourceDialog) {
	d.loading = true
	go func() {
		ctx := context.Background()
		st, err := a.client.HelmSourceStatus(ctx, d.r.row.Storage, d.r.row.Name)
		repos, rerr := a.client.HelmRepositories(ctx)
		prefixes, perr := a.client.HelmOCISources(ctx)
		a.post(func() {
			d.loading, d.statusErr = false, err
			if err == nil {
				d.status = &st
			}
			d.repos, d.prefixes, d.listErr = repos, prefixes, cmp.Or(rerr, perr)
		})
	}()
}

// sourceKey identifies a source whatever name it is configured under.
func sourceKey(s helm.ChartSourceCandidate) string {
	ref := firstNonEmpty(s.URL, s.Reference)
	return s.Type + ":" + firstNonEmpty(publicSourceURL(ref), ref)
}

// publicSourceURL is raw written one way, or "" when it is not an address a
// public chart source has.
func publicSourceURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "oci" {
		return ""
	}
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/")
}

// choices are the sources the release can be upgraded from: the recorded one
// first, then those configured here.
func (d *chartSourceDialog) choices() []helm.ChartSourceCandidate {
	if d.status == nil {
		return nil
	}
	var all []helm.ChartSourceCandidate
	if d.status.Recorded != nil {
		all = append(all, *d.status.Recorded)
	}
	for _, s := range d.status.Suggestions {
		all = append(all, s.Source)
	}
	all = append(all, d.status.Candidates...)
	seen := map[string]bool{}
	return slices.DeleteFunc(all, func(s helm.ChartSourceCandidate) bool {
		k := sourceKey(s)
		if seen[k] {
			return true
		}
		seen[k] = true
		return false
	})
}

func (d *chartSourceDialog) selected() *helm.ChartSourceCandidate {
	for _, s := range d.choices() {
		if sourceKey(s) == d.sel {
			return &s
		}
	}
	return nil
}

// missing is the recorded repository when this machine does not have it.
func (d *chartSourceDialog) missing() *helm.ChartSourceCandidate {
	st := d.status
	if st == nil || st.Configured || st.Recorded == nil || st.Recorded.Type != "repository" || st.Recorded.URL == "" {
		return nil
	}
	return st.Recorded
}

// canRecord reports whether Radar can check sel against the installed chart
// and record it.
func (d *chartSourceDialog) canRecord(sel *helm.ChartSourceCandidate) bool {
	if sel == nil || d.status.Confirmed || d.status.SourceChangeRequired {
		return false
	}
	return sel.Type == "oci" || slices.ContainsFunc(d.status.Candidates, func(s helm.ChartSourceCandidate) bool { return sourceKey(s) == d.sel })
}

func (d *chartSourceDialog) statusLine() string {
	st := d.status
	switch {
	case st == nil && d.statusErr != nil:
		return "Could not read this release's source: " + d.statusErr.Error()
	case st == nil:
		return "Checking the recorded source..."
	case st.Changing:
		return "A Helm operation is in progress"
	case st.SourceChangeRequired:
		return "Source choice required after a failed chart change"
	case !st.Confirmed && st.Recorded != nil:
		return "Last recorded source - confirm before upgrading"
	case st.Recorded == nil:
		return "Not recorded"
	case !st.Configured:
		return "Recorded · not configured here"
	case !st.Available:
		return "Recorded and configured · source unavailable"
	}
	return "Recorded · configured · available"
}

// issueNote explains the issue where the status line does not already.
func (d *chartSourceDialog) issueNote() string {
	switch d.issue {
	case "release_changing":
		return "Wait for the current operation to finish, then refresh the source state."
	case "source_change_required":
		return "The previous chart change failed. Select a source and preview again before retrying."
	case "repo_index_error":
		return "Fix or refresh the repository before associating it."
	case "ambiguous_repository", "ambiguous_source":
		return "Select the original source, or choose a source for the next upgrade."
	}
	return ""
}

// waiting reports whether the release's source cannot be acted on now.
func (d *chartSourceDialog) waiting() bool {
	return d.loading || d.status == nil || d.status.Changing || d.busy
}

const maxRepositoryName = 40

var repositoryNameChars = regexp.MustCompile(`[^a-z0-9._-]+`)

// repositoryName is name in the form the server saves it
// (normalizedRepositoryName in internal/helm/chart_sources.go), so that a
// collision is found before the server refuses it.
func repositoryName(name string) string {
	s := repositoryNameChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	s = strings.Trim(s, "-._")
	if len(s) > maxRepositoryName {
		s = strings.TrimRight(s[:maxRepositoryName], "-._")
	}
	return s
}

// freeRepositoryName is alias, or the first "alias-N" no repository here has.
// It is "" when the server should name the repository after its address.
func freeRepositoryName(alias string, repos []helm.HelmRepository) string {
	base := repositoryName(alias)
	if base == "" {
		return ""
	}
	taken := map[string]bool{}
	for _, r := range repos {
		taken[repositoryName(r.Name)] = true
	}
	name := base
	for n := 2; taken[name]; n++ {
		suffix := fmt.Sprintf("-%d", n)
		name = strings.TrimRight(base[:min(len(base), maxRepositoryName-len(suffix))], "-._") + suffix
	}
	return name
}

// showAdded goes back to the configured sources with s chosen, once Radar has
// read them again.
func (a *App) showAdded(d *chartSourceDialog, s helm.ChartSourceCandidate) {
	d.view, d.filter, d.sel, d.scroll.Y = sourcesAdded, "", sourceKey(s), 0
	a.loadChartSource(d)
}

// addSource runs one change of the configured sources and says how it went.
func (a *App) addSource(d *chartSourceDialog, failed, notice string, do func(context.Context) (string, error), then func(name string)) {
	if d.busy {
		return
	}
	d.busy = true
	go func() {
		name, err := do(context.Background())
		a.post(func() {
			d.busy = false
			// The change can have been made although recording it failed.
			a.helm.catalog.reposLoaded = false
			a.helm.catalog.asked = ""
			a.helm.checkedAt = time.Time{}
			if err != nil {
				a.toast = failed + ": " + err.Error()
				a.loadChartSource(d)
				return
			}
			a.notice = notice
			if d.r.source == d {
				then(name)
			}
		})
	}()
}

func (a *App) addRepository(d *chartSourceDialog, req helm.AddRepositoryRequest, then func(name string)) {
	a.addSource(d, "Failed to add Helm repository", "Helm repository added", func(ctx context.Context) (string, error) {
		return a.client.AddHelmRepository(ctx, req)
	}, then)
}

func (a *App) addOCISource(d *chartSourceDialog, prefix string, then func(string)) {
	a.addSource(d, "Failed to add chart source", "Chart source added", func(ctx context.Context) (string, error) {
		_, err := a.client.ChangeHelmOCISource(ctx, http.MethodPost, prefix)
		return "", err
	}, then)
}

func (a *App) removeOCISource(d *chartSourceDialog, prefix string) {
	a.addSource(d, "Failed to remove chart source", "Chart source removed", func(ctx context.Context) (string, error) {
		_, err := a.client.ChangeHelmOCISource(ctx, http.MethodDelete, prefix)
		return "", err
	}, func(string) { a.loadChartSource(d) })
}

// addMissing adds the recorded repository to this machine. A source already
// confirmed is also recorded again, under the name it got here.
func (a *App) addMissing(d *chartSourceDialog) {
	m := d.missing()
	if m == nil {
		return
	}
	req := helm.AddRepositoryRequest{Name: freeRepositoryName(m.Reference, d.repos), URL: m.URL}
	use := d.status.Confirmed
	if use {
		req.Namespace, req.ReleaseName = d.r.row.Storage, d.r.row.Name
	}
	src := *m
	a.addRepository(d, req, func(string) {
		if use {
			d.r.source = nil
			a.openUpgrade(d.r)
			return
		}
		a.showAdded(d, src)
	})
}

func (d *chartSourceDialog) manualReady() bool {
	if d.oci {
		return strings.HasPrefix(strings.TrimSpace(d.prefix), "oci://") && len(strings.TrimSpace(d.prefix)) > len("oci://")
	}
	return strings.TrimSpace(d.name) != "" && webAddress(d.address)
}

func (a *App) submitManualSource(d *chartSourceDialog) {
	if !d.manualReady() {
		return
	}
	if d.oci {
		prefix := strings.TrimRight(strings.TrimSpace(d.prefix), "/")
		a.addOCISource(d, prefix, func(string) {
			d.prefix = ""
			a.showAdded(d, helm.ChartSourceCandidate{Type: "oci", Reference: prefix + "/" + d.chart})
		})
		return
	}
	req := helm.AddRepositoryRequest{Name: strings.TrimSpace(d.name), URL: strings.TrimSpace(d.address)}
	a.addRepository(d, req, func(name string) {
		d.name, d.address = "", ""
		a.showAdded(d, helm.ChartSourceCandidate{Type: "repository", Reference: name, URL: req.URL})
	})
}

func (a *App) recordSource(d *chartSourceDialog, src helm.ChartSourceCandidate) {
	if d.waiting() {
		return
	}
	d.busy = true
	r := d.r
	go func() {
		err := a.client.HelmRecordSource(context.Background(), r.row.Storage, r.row.Name, src)
		a.post(func() {
			d.busy = false
			if err != nil {
				a.toast = "Failed to associate chart source: " + err.Error()
				return
			}
			a.notice = "Chart source associated"
			a.helm.checkedAt = time.Time{}
			if r.source == d {
				r.source = nil
				a.openUpgrade(r)
			}
		})
	}()
}

// publicListing is one chart source found on ArtifactHub.
type publicListing struct {
	chart helm.ArtifactHubChart
	// address is the source's, and prefix is what Radar registers of an OCI one.
	address, prefix string
}

func (l publicListing) source() helm.ChartSourceCandidate {
	if l.prefix != "" {
		return helm.ChartSourceCandidate{Type: "oci", Reference: l.address}
	}
	return helm.ChartSourceCandidate{Type: "repository", URL: l.address}
}

// publicListings are the sources that publish a chart called name, one for
// each address. Of several listings of one, the most trusted speaks for it.
func publicListings(charts []helm.ArtifactHubChart, name string) []publicListing {
	trust := func(c helm.ArtifactHubChart) int {
		n := 0
		if hubOfficial(c) {
			n += 2
		}
		if c.Repository.VerifiedPublisher {
			n++
		}
		return n
	}
	var out []publicListing
	at := map[string]int{}
	for _, c := range charts {
		address := publicSourceURL(c.Repository.URL)
		if c.Name != name || address == "" {
			continue
		}
		l := publicListing{chart: c, address: address}
		if strings.HasPrefix(address, "oci://") {
			prefix, ok := strings.CutSuffix(address, "/"+name)
			if !ok {
				continue
			}
			l.prefix = prefix
		}
		i, ok := at[address]
		if !ok {
			at[address] = len(out)
			out = append(out, l)
			continue
		}
		if t, u := trust(c), trust(out[i].chart); t > u || t == u && c.PackageID < out[i].chart.PackageID {
			out[i] = l
		}
	}
	return out
}

func (d *chartSourceDialog) configured(l publicListing) bool {
	if l.prefix != "" {
		return slices.ContainsFunc(d.prefixes, func(p string) bool { return publicSourceURL(p) == l.prefix })
	}
	return slices.ContainsFunc(d.repos, func(r helm.HelmRepository) bool { return publicSourceURL(r.URL) == l.address })
}

func (a *App) searchPublicSources(d *chartSourceDialog, offset int) {
	d.started, d.offset, d.sel, d.filter = true, max(offset, 0), "", ""
	d.searching, d.foundErr, d.foundOK = true, nil, false
	d.hubGen++
	gen := d.hubGen
	q := hubQuery{text: d.chart, offset: d.offset, limit: hubPageSize}
	go func() {
		res, err := a.client.SearchArtifactHub(context.Background(), q)
		a.post(func() {
			if gen != d.hubGen {
				return
			}
			d.searching, d.found, d.foundErr, d.foundOK = false, res.Charts, err, err == nil
			if err != nil {
				log.Printf("[nativeui] Failed to search ArtifactHub for %q: %v", q.text, err)
			}
		})
	}()
}

func (a *App) addPublicSource(d *chartSourceDialog, l publicListing) {
	src := l.source()
	if d.configured(l) {
		a.showAdded(d, src)
		return
	}
	if l.prefix != "" {
		a.addOCISource(d, l.prefix, func(string) { a.showAdded(d, src) })
		return
	}
	req := helm.AddRepositoryRequest{Name: freeRepositoryName(l.chart.Repository.Name, d.repos), URL: l.address}
	a.addRepository(d, req, func(name string) {
		src.Reference = name
		a.showAdded(d, src)
	})
}

// upgradeFrom opens the upgrade from src, which the server binds to the
// revision and source the user saw.
func (a *App) upgradeFrom(d *chartSourceDialog, src helm.ChartSourceCandidate) {
	if d.waiting() || d.status.Revision == 0 {
		return
	}
	r := d.r
	r.source = nil
	u := &helmUpgrade{open: true, loading: true, from: &helm.SourceUpgradeSelection{Source: src, ExpectedRevision: d.status.Revision, ExpectedSource: d.status.Recorded}}
	u.info.CurrentVersion = firstNonEmpty(r.data.ChartVersion, r.row.ChartVersion)
	r.upgrade = u
	if d.keep != nil {
		u.code = valuesEditor(*d.keep, "")
	}
	go func() {
		versions, err := a.client.HelmSourceVersions(context.Background(), r.row.Storage, r.row.Name, src)
		a.post(func() {
			if r.upgrade != u {
				return
			}
			u.loading, u.versions, u.infoErr = false, versions, err
			if len(versions) > 0 {
				u.version = versions[0]
				a.setUpgradeEditValues(r, true)
			}
		})
	}()
}

// reopenChartSource returns to choosing a source after one was refused,
// keeping the values edited for it.
func (a *App) reopenChartSource(r *helmRelease, problem string) {
	var keep *string
	if u := r.upgrade; u != nil && u.editValues && u.code != nil {
		text := u.code.Buffer.String()
		keep = &text
	}
	r.upgrade = nil
	d := a.openChartSource(r, "")
	d.problem, d.keep = problem, keep
}
