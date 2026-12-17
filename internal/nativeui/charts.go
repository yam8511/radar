package nativeui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/pmezard/go-difflib/difflib"
	"github.com/skyhook-io/radar/internal/helm"
	"sigs.k8s.io/yaml"
)

const (
	hubSortRelevance = "relevance"
	hubSortStars     = "stars"
	hubSortUpdated   = "last_updated"

	hubPageSize    = 60
	chartDebounce  = 300 * time.Millisecond
	latestVersion  = "latest"
	imagesAtOnce   = 6
	maxReleaseName = 53
	maxLabel       = 63
)

// installShownFor is how long the finished install stays on screen before the
// release opens. Tests shorten it.
var installShownFor = 1500 * time.Millisecond

// chartCatalog is the Helm page's Catalog tab: the charts of the repositories
// configured here, or a search of ArtifactHub.
type chartCatalog struct {
	hub         bool
	query       string
	repo        string // "" for every repository
	allVersions bool
	official    bool
	verified    bool
	sort        string

	repos       []helm.HelmRepository
	reposErr    error
	reposLoaded bool
	repoMenu    bool
	updating    map[string]bool
	updatingAll bool

	gen     int
	loading bool
	// asked is the search the answers below belong to.
	asked  string
	local  []helm.ChartInfo
	found  []helm.ArtifactHubChart
	err    error
	loaded bool
	rows   ui.ListState
}

func newChartCatalog() *chartCatalog {
	return &chartCatalog{sort: hubSortRelevance, updating: map[string]bool{}}
}

// search identifies what the catalog is asked for.
func (v *chartCatalog) search() string {
	if v.hub {
		return fmt.Sprintf("hub|%s|%v|%v|%s", strings.TrimSpace(v.query), v.official, v.verified, v.sort)
	}
	return fmt.Sprintf("local|%s|%v", strings.TrimSpace(v.query), v.allVersions)
}

func (v *chartCatalog) shownLocal() []helm.ChartInfo {
	if v.repo == "" {
		return v.local
	}
	var out []helm.ChartInfo
	for _, c := range v.local {
		if c.Repository == v.repo {
			out = append(out, c)
		}
	}
	return out
}

// catalogRow is one line of the virtual list: a repository's heading, or a
// line of cards.
type catalogRow struct {
	title string
	count int
	from  int
	to    int
}

// catalogRows lays charts out in lines of cols cards, under their repository
// when grouped. The charts come back in the order the rows index them.
func catalogRows(charts []helm.ChartInfo, cols int, grouped bool) ([]catalogRow, []helm.ChartInfo) {
	if !grouped {
		return cardLines(0, len(charts), cols), charts
	}
	var order []string
	byRepo := map[string][]helm.ChartInfo{}
	for _, c := range charts {
		if _, ok := byRepo[c.Repository]; !ok {
			order = append(order, c.Repository)
		}
		byRepo[c.Repository] = append(byRepo[c.Repository], c)
	}
	var rows []catalogRow
	out := make([]helm.ChartInfo, 0, len(charts))
	for _, name := range order {
		group := byRepo[name]
		rows = append(rows, catalogRow{title: name, count: len(group)})
		rows = append(rows, cardLines(len(out), len(out)+len(group), cols)...)
		out = append(out, group...)
	}
	return rows, out
}

func cardLines(from, to, cols int) []catalogRow {
	var rows []catalogRow
	for i := from; i < to; i += cols {
		rows = append(rows, catalogRow{from: i, to: min(i+cols, to)})
	}
	return rows
}

// loadCatalog reads the repositories and the charts the first time, and again
// with force.
func (a *App) loadCatalog(force bool) {
	v := a.helm.catalog
	if !v.reposLoaded || force {
		v.reposLoaded = true
		go func() {
			repos, err := a.client.HelmRepositories(context.Background())
			a.post(func() { v.repos, v.reposErr = repos, err })
		}()
	}
	if force || v.asked != v.search() {
		a.searchCharts(0)
	}
}

// searchCharts asks for the catalog's current search after wait, dropping any
// search it replaces.
func (a *App) searchCharts(wait time.Duration) {
	v := a.helm.catalog
	v.gen++
	gen := v.gen
	v.asked, v.err = v.search(), nil
	hub := hubQuery{text: strings.TrimSpace(v.query), limit: hubPageSize, official: v.official, verified: v.verified, sort: v.sort}
	if v.hub && hub.text == "" {
		v.loading, v.loaded, v.found = false, false, nil
		return
	}
	v.loading = true
	isHub, all := v.hub, v.allVersions
	run := func() {
		go func() {
			var local helm.ChartSearchResult
			var found helm.ArtifactHubSearchResult
			var err error
			if isHub {
				found, err = a.client.SearchArtifactHub(context.Background(), hub)
			} else {
				local, err = a.client.SearchCharts(context.Background(), hub.text, all)
			}
			a.post(func() {
				if gen != v.gen {
					return
				}
				v.loading, v.loaded, v.err = false, true, err
				v.local, v.found = local.Charts, found.Charts
				v.rows.ScrollTo(0, ui.Start)
			})
		}()
	}
	if wait == 0 {
		run()
		return
	}
	time.AfterFunc(wait, func() {
		a.post(func() {
			if gen == v.gen {
				run()
			}
		})
	})
}

func (a *App) updateRepository(name string) {
	v := a.helm.catalog
	if v.updating[name] || v.updatingAll {
		return
	}
	v.updating[name] = true
	go func() {
		err := a.client.UpdateHelmRepository(context.Background(), name)
		a.post(func() {
			delete(v.updating, name)
			if err != nil {
				a.toast = "Failed to update repository: " + err.Error()
				return
			}
			a.notice = "Repository updated"
			a.helm.checkedAt = time.Time{}
			if a.helm.catalog == v {
				a.loadCatalog(true)
			}
		})
	}()
}

func (a *App) updateAllRepositories() {
	v := a.helm.catalog
	if v.updatingAll || len(v.repos) == 0 {
		return
	}
	v.updatingAll = true
	repos := slices.Clone(v.repos)
	go func() {
		var failed []string
		for _, r := range repos {
			if err := a.client.UpdateHelmRepository(context.Background(), r.Name); err != nil {
				log.Printf("[nativeui] Failed to update Helm repository %q: %v", r.Name, err)
				failed = append(failed, r.Name)
			}
		}
		a.post(func() {
			v.updatingAll = false
			ok := len(repos) - len(failed)
			switch {
			case len(failed) == 0:
				a.notice = "Updated " + plural(ok, "repository", "repositories")
			case ok == 0:
				a.toast = "Failed to update " + plural(len(failed), "repository", "repositories") + ": " + strings.Join(failed, ", ")
			default:
				a.toast = fmt.Sprintf("Updated %d/%d repositories. Failed: %s", ok, len(repos), strings.Join(failed, ", "))
			}
			a.helm.checkedAt = time.Time{}
			if a.helm.catalog == v {
				a.loadCatalog(true)
			}
		})
	}()
}

func hubPublisher(r helm.ArtifactHubRepository) string {
	return firstNonEmpty(r.OrganizationDisplayName, r.OrganizationName, r.UserAlias, r.Name)
}

func hubOfficial(c helm.ArtifactHubChart) bool { return c.Official || c.Repository.Official }

func shortCount(n int) string {
	if n > 999 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

// remoteImages are the pictures charts name by address, read once each. A
// picture that cannot be read or drawn leaves its placeholder.
type remoteImages struct {
	byURL map[string]*remoteImage
	slots chan struct{}
}

type remoteImage struct{ src ui.ImageSource }

// remoteImage is the picture at address, or nil until it has been read.
func (a *App) remoteImage(address string) ui.ImageSource {
	if a.FetchURL == nil || !webAddress(address) {
		return nil
	}
	if a.images.byURL == nil {
		a.images = remoteImages{byURL: map[string]*remoteImage{}, slots: make(chan struct{}, imagesAtOnce)}
	}
	if img := a.images.byURL[address]; img != nil {
		return img.src
	}
	img := &remoteImage{}
	a.images.byURL[address] = img
	slots := a.images.slots
	go func() {
		slots <- struct{}{}
		src, err := a.fetchImage(address)
		<-slots
		if err == nil {
			a.post(func() { img.src = src })
		}
	}()
	return nil
}

// fetchImage reads and decodes a picture. Its bytes come from whoever
// publishes the chart, so a decoder that panics on them is a picture that
// cannot be shown.
func (a *App) fetchImage(address string) (src ui.ImageSource, err error) {
	if a.FetchURL == nil || !webAddress(address) {
		return nil, errors.New("not a picture on the web")
	}
	defer func() {
		if r := recover(); r != nil {
			src, err = nil, fmt.Errorf("the picture could not be decoded: %v", r)
		}
	}()
	data, err := a.FetchURL(context.Background(), address)
	if err != nil {
		return nil, err
	}
	if head := data[:min(len(data), 1024)]; bytes.Contains(head, []byte("<svg")) {
		return ui.ParseSVG(data)
	}
	return ui.DecodeBitmapScaled(data, 1200)
}

func webAddress(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

type installStep int

const (
	installInfo installStep = iota
	installValues
	installReview
	installRunning
)

// chartPick is the chart an install starts from.
type chartPick struct {
	repo, chart, version string
	hub                  bool
	// repoURL is where to install from when the chart was not found by a
	// search, and presets are values set over the chart's own.
	repoURL string
	presets map[string]any
}

type installLogLine struct {
	at             time.Time
	phase, message string
}

// installWizard walks through installing one chart.
type installWizard struct {
	chartPick
	step   installStep
	closed bool

	release, namespace string
	createNS           bool
	// actNS is the namespace the permission check runs in: each new one asks
	// the server, so it follows the typing after a pause.
	actNS string
	nsGen int

	loading bool
	detail  chartFacts
	err     error

	// base is the text the values start as; the review compares with it.
	base      string
	code      *editor.State
	codeSeen  uint64
	yamlErr   error
	editing   bool
	readme    bool
	readmeAt  ui.ScrollState
	diff      *diffText
	changed   bool
	scroll    ui.ScrollState
	logScroll ui.ScrollState

	logs       []installLogLine
	installing bool
	finished   bool
	installErr error

	done func(namespace, release string)
}

// chartFacts are what the wizard shows of a chart, from either catalog.
type chartFacts struct {
	icon, description, home, readme string
	maintainers                     []string
	hub                             *helm.ArtifactHubChartDetail
}

func (a *App) startInstall(pick chartPick, done func(namespace, release string)) {
	w := &installWizard{chartPick: pick, release: pick.chart, namespace: pick.chart, actNS: pick.chart, createNS: true, loading: true, done: done}
	a.install = w
	go func() {
		ctx := context.Background()
		var facts chartFacts
		var base string
		var err error
		if pick.hub {
			version := pick.version
			if version == latestVersion {
				version = ""
			}
			var d helm.ArtifactHubChartDetail
			if d, err = a.client.ArtifactHubChart(ctx, pick.repo, pick.chart, version); err == nil {
				facts = chartFacts{icon: d.LogoURL, description: d.Description, home: d.HomeURL, readme: d.Readme, hub: &d}
				for _, m := range d.Maintainers {
					facts.maintainers = append(facts.maintainers, m.Name)
				}
				base = d.Values
			}
		} else {
			var d helm.ChartDetail
			if d, err = a.client.ChartDetail(ctx, pick.repo, pick.chart, pick.version); err == nil {
				facts = chartFacts{icon: d.Icon, description: d.Description, home: d.Home, readme: d.Readme}
				for _, m := range d.Maintainers {
					facts.maintainers = append(facts.maintainers, m.Name)
				}
				base, err = valuesText(d.Values)
			}
		}
		text, base := withPresets(base, pick.presets)
		a.post(func() {
			w.loading, w.detail, w.err, w.base = false, facts, err, base
			w.setValues(text)
		})
	}()
}

func valuesText(vals map[string]any) (string, error) {
	if len(vals) == 0 {
		return "", nil
	}
	b, err := yaml.Marshal(vals)
	return string(b), err
}

// withPresets is the chart's values with presets set over them, and the same
// values without, written alike so that comparing them shows only the presets.
func withPresets(chart string, presets map[string]any) (text, base string) {
	if len(presets) == 0 {
		return chart, chart
	}
	vals := map[string]any{}
	if err := yaml.Unmarshal([]byte(chart), &vals); err != nil || vals == nil {
		vals = map[string]any{}
	}
	base, _ = valuesText(vals)
	text, _ = valuesText(mergeValues(vals, presets))
	return text, base
}

func mergeValues(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if b, ok := out[k].(map[string]any); ok {
			if o, ok := v.(map[string]any); ok {
				out[k] = mergeValues(b, o)
				continue
			}
		}
		out[k] = v
	}
	return out
}

func (w *installWizard) setValues(text string) {
	if w.code == nil {
		buf := editor.NewBuffer(text)
		buf.SetLanguage(editor.LanguageFor("values.yaml"))
		w.code = &editor.State{Buffer: buf, Label: "Chart values", TabSize: 2}
	} else {
		w.code.Buffer.Set(text)
	}
	w.checkValues()
}

// checkValues parses the values again once they changed.
func (w *installWizard) checkValues() {
	if w.code == nil || w.codeSeen == w.code.Buffer.Version() {
		return
	}
	w.codeSeen = w.code.Buffer.Version()
	_, w.yamlErr = parseValues(w.code.Buffer.String())
}

func (w *installWizard) values() string {
	if w.code == nil {
		return ""
	}
	return w.code.Buffer.String()
}

func (w *installWizard) infoReady() bool {
	return releaseNameError(strings.TrimSpace(w.release)) == "" && labelError(strings.TrimSpace(w.namespace)) == ""
}

func (w *installWizard) goTo(s installStep) {
	if s == installRunning || w.step == installRunning && w.installing {
		return
	}
	if s != installInfo && !w.infoReady() || s == installReview && w.yamlErr != nil {
		return
	}
	if s == installReview {
		w.compareValues()
	}
	w.step, w.scroll.Y = s, 0
}

// compareValues prepares the review's diff of the values with the chart's.
func (w *installWizard) compareValues() {
	text := w.values()
	w.changed = strings.TrimSpace(text) != "" && strings.TrimSpace(text) != strings.TrimSpace(w.base)
	w.diff = nil
	if !w.changed {
		return
	}
	out, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: diffLinesOf(w.base), B: diffLinesOf(text), Context: 2})
	if err != nil {
		log.Printf("[nativeui] Failed to compare the values of %s: %v", w.chart, err)
		return
	}
	w.diff = newDiffText(out)
}

func diffLinesOf(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return difflib.SplitLines(strings.TrimRight(s, "\n"))
}

func (a *App) installNamespaceChanged() {
	w := a.install
	w.nsGen++
	gen := w.nsGen
	time.AfterFunc(chartDebounce, func() {
		a.post(func() {
			if ns := strings.TrimSpace(w.namespace); gen == w.nsGen && labelError(ns) == "" {
				w.actNS = ns
			}
		})
	})
}

// installRefused says why the install cannot run in the chosen namespace, or
// "" when nothing is known against it.
func (a *App) installRefused() string {
	ns := a.install.actNS
	if ns == "" || a.helmWriteAllowed(ns) {
		return ""
	}
	return helmWriteRefused(ns)
}

func helmWriteRefused(ns string) string {
	where := ""
	if ns != "" {
		where = " in " + ns
	}
	return "Helm changes are not allowed" + where + ": either Radar runs with them turned off, or your Kubernetes permissions do not allow creating Secrets there."
}

// repository is what the install downloads the chart from.
func (w *installWizard) repository() string {
	if w.repoURL != "" {
		return w.repoURL
	}
	if w.hub && w.detail.hub != nil && w.detail.hub.Repository.URL != "" {
		return w.detail.hub.Repository.URL
	}
	return w.repo
}

func (a *App) runInstall() {
	w := a.install
	if w == nil || w.installing || !w.infoReady() || a.installRefused() != "" {
		return
	}
	req := helm.InstallRequest{ReleaseName: strings.TrimSpace(w.release), Namespace: strings.TrimSpace(w.namespace),
		ChartName: w.chart, Version: w.version, Repository: w.repository(), CreateNamespace: w.createNS}
	// Values left as the chart has them are not sent: recorded as the user's,
	// they would hold every later upgrade to this version's defaults.
	if text := w.values(); strings.TrimSpace(text) != "" && strings.TrimSpace(text) != strings.TrimSpace(w.base) {
		vals, err := parseValues(text)
		if err != nil {
			w.yamlErr = err
			w.step = installValues
			w.editing = true
			return
		}
		req.Values = vals
	}
	w.step, w.installing, w.finished, w.installErr, w.logs = installRunning, true, false, nil, nil
	w.scroll.Y = 0
	logLine := func(phase, message string) {
		w.logs = append(w.logs, installLogLine{at: time.Now(), phase: phase, message: message})
		w.logScroll.Y = 1e9
	}
	go func() {
		err := a.client.InstallChart(context.Background(), req, func(p helm.InstallProgress) {
			a.post(func() { logLine(firstNonEmpty(p.Phase, "progress"), p.Message) })
		})
		a.post(func() {
			w.installing = false
			if err != nil {
				w.installErr = err
				logLine("error", err.Error())
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				if w.closed {
					a.toast = fmt.Sprintf("Installing %s failed: %v", req.ReleaseName, err)
				}
				return
			}
			w.finished = true
			logLine("complete", "Successfully installed "+req.ReleaseName)
			if w.closed {
				a.notice = "Installed " + req.ReleaseName + " in " + req.Namespace
				a.loadHelm()
				return
			}
			time.AfterFunc(installShownFor, func() {
				a.post(func() {
					if a.install != w {
						return
					}
					a.install = nil
					if w.done != nil {
						w.done(req.Namespace, req.ReleaseName)
					}
				})
			})
		})
	}()
}

// closeInstall leaves the wizard. An install already running goes on, and
// says how it ended in a toast.
func (a *App) closeInstall() {
	if w := a.install; w != nil {
		w.closed = true
		if w.finished {
			a.loadHelm()
		}
	}
	a.install = nil
}

var labelPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// labelError says why s is not a Kubernetes label name, as the end of a
// sentence that names the field. It is "" for a name that is.
func labelError(s string) string {
	switch {
	case s == "":
		return "must not be empty"
	case len(s) > maxLabel:
		return fmt.Sprintf("must be at most %d characters (got %d)", maxLabel, len(s))
	case s != strings.ToLower(s):
		return "must be lowercase (Kubernetes names are case-sensitive and only allow [a-z0-9-])"
	case !labelPattern.MatchString(s):
		return "must contain only lowercase letters, numbers, and hyphens, and start/end with a letter or number"
	}
	return ""
}

func releaseNameError(s string) string {
	if len(s) > maxReleaseName {
		return fmt.Sprintf("must be at most %d characters (got %d); Helm caps release names so derived resource names fit under K8s' %d-char limit", maxReleaseName, len(s), maxLabel)
	}
	return labelError(s)
}
