package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/images"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
)

const pageVulns = "page:vulnerabilities"

var vulnViews = []struct {
	key         vulnBy
	label, name string // name is the view in a file's name
}{
	{vulnerabilities.ViewFix, "By fix", "by-fix"},
	{vulnerabilities.ViewImage, "By image", "by-image"},
	{vulnerabilities.ViewCVE, "By CVE", "by-cve"},
	{vulnerabilities.ViewWorkload, "By workload", "by-workload"},
}

const (
	// vulnPageRows is how many rows are drawn at a time: a view can hold 2,000.
	vulnPageRows = 100
	// Scans change hourly and a view can run to megabytes.
	vulnRefresh = 5 * time.Minute
	// Radar reports a feed as loading for at most 30 seconds.
	vulnIntelRecheck = 45 * time.Second
	vulnKEVRetry     = 5 * time.Minute
	vulnMaxRetries   = 8
)

// vulnFilter is what narrows the page: the web UI keeps it in the address.
type vulnFilter struct {
	severities []vulnSeverity
	fixable    bool
	exposed    bool
	eol        bool
	risks      []vulnRisk
	kev        bool
	text       string
	workload   *vulnWorkload
}

type vulnView struct {
	by     vulnBy
	filter vulnFilter

	// data is the last answer and query what it was asked: the filters and
	// the view may have moved on.
	data    *vulnResponse
	query   vulnQuery
	err     error
	loading bool
	gen     int
	answers int
	// rechecked: this view and its filters were read again for a feed that
	// was loading, which is done once.
	rechecked bool
	at        time.Time
	retries   int
	textGen   int

	// kevRefused: Radar has no KEV catalog to filter by, so the page reads
	// without the filter, which stays on, and says so.
	kevRefused bool
	kevAsked   time.Time

	scroll   ui.ScrollState
	shown    int
	open     map[string]bool
	riskOpen string
	sevMenu  bool
	moreMenu bool
	pageMenu bool

	exporting vulnBy
	upgrades  map[vulnWorkload]*vulnUpgrades
	// traffic is whether Live Traffic has a source, nil until known.
	traffic      *bool
	trafficAsked bool

	java java4Check
}

// vulnUpgrades is an open workload row's own By fix answer.
type vulnUpgrades struct {
	data    *vulnResponse
	err     error
	loading bool
	answers int // the page's answer it was read for
}

// java4Check is the Java4Shell check. Results are kept by the namespaces they
// cover, so a picked namespace never shows another scope's.
type java4Check struct {
	results map[string]*java4Result
	// Radar runs one check at a time.
	running *java4Run
	open    bool // skipped images are listed
	all     bool // those without a Java declaration too
}

type java4Result struct {
	report   *images.Java4ShellReport
	at       time.Time
	err      error
	canceled bool
}

type java4Run struct {
	scope       string
	done, total int
	cancel      context.CancelFunc
}

func newVulnView() *vulnView {
	return &vulnView{by: vulnerabilities.ViewFix, shown: vulnPageRows, open: map[string]bool{}, upgrades: map[vulnWorkload]*vulnUpgrades{},
		java: java4Check{results: map[string]*java4Result{}}}
}

// release stops what the page left running, as when the cluster changes.
func (v *vulnView) release() {
	if v != nil && v.java.running != nil {
		v.java.running.cancel()
	}
}

func (a *App) vulnQuery() vulnQuery {
	v := a.vulns
	f := v.filter
	return vulnQuery{view: v.by, namespaces: a.selectedNamespaces(), severities: f.severities, fixable: f.fixable, exposed: f.exposed,
		eol: f.eol, risks: f.risks, kev: f.kev && !v.kevRefused, text: f.text, workload: f.workload}
}

// sameSubject reports whether two reads are about the same namespaces and
// workload, whatever their view and filters.
func (q vulnQuery) sameSubject(o vulnQuery) bool {
	if (q.workload == nil) != (o.workload == nil) || (q.workload != nil && *q.workload != *o.workload) {
		return false
	}
	return slices.Equal(q.namespaces, o.namespaces)
}

// vulnReportsServed is whether the cluster has Trivy Operator's report kind.
// known is false until Radar has listed what the cluster serves.
func (a *App) vulnReportsServed() (served, known bool) {
	if len(a.catalog.all) == 0 {
		return false, false
	}
	return slices.ContainsFunc(a.catalog.all, func(r APIResource) bool {
		return r.Group == "aquasecurity.github.io" && r.Name == "vulnerabilityreports"
	}), true
}

func vulnKindUnknown(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound && ae.Code == "kind_unknown"
}

func (a *App) loadVulns() {
	v := a.vulns
	if served, known := a.vulnReportsServed(); known && !served {
		v.gen++
		v.err, v.loading, v.at = nil, false, time.Time{}
		return
	}
	v.gen++
	gen, q := v.gen, a.vulnQuery()
	v.loading = true
	go func() {
		d, err := a.client.Vulnerabilities(context.Background(), q)
		a.post(func() {
			if a.vulns != v || gen != v.gen {
				return
			}
			a.vulnAnswered(q, d, err)
		})
	}()
}

func (a *App) vulnAnswered(q vulnQuery, d *vulnResponse, err error) {
	v := a.vulns
	if err != nil {
		if IsContextChanged(err) {
			a.refreshCluster()
		}
		if errorCode(err) == "kev_unavailable" && q.kev {
			v.kevRefused, v.kevAsked = true, time.Now()
			a.loadVulns()
			return
		}
		if vulnReadSettles(err) && v.retries < vulnMaxRetries {
			v.retries++
			gen := v.gen
			time.AfterFunc(vulnRetryDelay(v.retries), func() {
				a.post(func() {
					if a.vulns == v && gen == v.gen {
						a.loadVulns()
					}
				})
			})
			return
		}
		v.err, v.loading, v.at = err, false, time.Now()
		return
	}
	v.data, v.query, v.err, v.loading, v.at, v.retries = d, q, nil, false, time.Now(), 0
	v.answers++
	// The catalog has arrived since it was refused: apply the filter again,
	// but not so soon that a Radar contradicting itself has the two take turns.
	if v.kevRefused && kevReady(d) && time.Since(v.kevAsked) > vulnKEVRetry {
		v.kevRefused = false
		a.loadVulns()
	}
}

var vulnRetryBase = time.Second

func vulnRetryDelay(n int) time.Duration { return min(vulnRetryBase<<(n-1), 30*time.Second) }

// vulnDue is how long until the page reads again.
func (v *vulnView) vulnDue(now time.Time) time.Duration {
	every := vulnRefresh
	if v.data != nil && !v.rechecked && v.data.Intel != nil && (v.data.Intel.KEV.State == "loading" || v.data.Intel.EPSS.State == "loading") {
		every = vulnIntelRecheck
	}
	return every - now.Sub(v.at)
}

// setVulns changes the view or a filter: the table starts again from its
// first rows, closed.
func (a *App) setVulns(change func(*vulnView)) {
	v := a.vulns
	change(v)
	v.shown, v.open, v.riskOpen = vulnPageRows, map[string]bool{}, ""
	v.retries, v.rechecked = 0, false
	a.loadVulns()
}

// vulnTextChanged reads for the search once typing pauses.
func (a *App) vulnTextChanged() {
	v := a.vulns
	v.textGen++
	gen := v.textGen
	time.AfterFunc(chartDebounce, func() {
		a.post(func() {
			if a.vulns == v && gen == v.textGen {
				a.setVulns(func(*vulnView) {})
			}
		})
	})
}

func (a *App) clearVulnFilters() {
	a.setVulns(func(v *vulnView) {
		v.filter, v.kevRefused = vulnFilter{}, false
		v.textGen++
	})
}

// vulnFiltered is whether the filters Radar applied narrow the rows.
func (v *vulnView) vulnFiltered() bool {
	f, d := v.filter, v.data
	return len(f.severities) > 0 || (f.fixable && v.by != vulnerabilities.ViewFix) || (f.exposed && d.Exposure != nil) || f.eol ||
		(len(f.risks) > 0 && d.PodRisk != nil) || (f.kev && !v.kevRefused && d.Intel != nil) || strings.TrimSpace(f.text) != "" || f.workload != nil
}

func (v *vulnView) rowCount() int {
	switch v.by {
	case vulnerabilities.ViewFix:
		return len(v.data.Fixes)
	case vulnerabilities.ViewCVE:
		return len(v.data.CVEs)
	case vulnerabilities.ViewWorkload:
		return len(v.data.Workloads)
	}
	return len(v.data.Images)
}

// cleanCount is how many images or workloads the clean fold stands for, 0 in
// the views without one and where a filter on findings leaves none to match.
func (v *vulnView) cleanCount() int {
	f := v.filter
	if len(f.severities) > 0 || f.fixable || (f.kev && !v.kevRefused && v.data.Intel != nil) {
		return 0
	}
	n := 0
	switch v.by {
	case vulnerabilities.ViewImage:
		n = len(v.data.Clean)
	case vulnerabilities.ViewWorkload:
		n = len(v.data.CleanWorkloads)
	}
	if n == 0 {
		return 0
	}
	return n + v.data.Coverage.CleanOmitted
}

// onlyFolds is the page narrowed to one workload whose images are all clean
// or unscanned: the folds list them, so "nothing matches" would mislead.
func (v *vulnView) onlyFolds() bool {
	f, d := v.filter, v.data
	return f.workload != nil && (v.by == vulnerabilities.ViewImage || v.by == vulnerabilities.ViewWorkload) && len(f.severities) == 0 && !f.fixable &&
		!(f.exposed && d.Exposure != nil) && !f.eol && strings.TrimSpace(f.text) == "" &&
		len(d.Unscanned)+len(d.Clean)+len(d.CleanWorkloads) > 0
}

// vulnEmptyTitle says why the table has no rows.
func (v *vulnView) vulnEmptyTitle() string {
	d, s, clean := v.data, v.data.Summary, v.cleanCount()
	if v.onlyFolds() {
		name := v.filter.workload.Name
		scanned := len(d.Clean)+len(d.CleanWorkloads) > 0
		switch {
		case len(d.Unscanned) > 0 && scanned:
			return "No reported CVEs for " + name + ", and not every image it runs is scanned yet"
		case len(d.Unscanned) > 0:
			return "No report yet for the images " + name + " runs"
		}
		return "No CVEs reported for " + name
	}
	if v.vulnFiltered() {
		switch {
		case clean > 0 && v.by == vulnerabilities.ViewImage:
			return "None of the " + plural(clean, "matching image has", "matching images have") + " a reported CVE"
		case clean > 0:
			return "None of the " + plural(clean, "matching workload runs", "matching workloads run") + " an image with a reported CVE"
		}
		return "Nothing matches these filters"
	}
	total := totalFindings(s.Counts)
	switch {
	case !vulnReadsComplete(d.Coverage) && total == 0 && s.ImagesClean == 0:
		return "No findings could be read in this scope"
	case s.ImagesScanned == 0 && s.ImagesUnscanned > 0:
		return "Trivy hasn't scanned the images in this scope yet"
	case s.ImagesScanned == 0:
		return "No workloads run in this scope"
	case v.by == vulnerabilities.ViewFix && total > 0:
		return "None of the " + plural(total, "reported finding", "reported findings") + " has a fixed release yet"
	}
	return "No CVEs reported for the " + plural(s.ImagesScanned, "scanned image that runs", "scanned images that run")
}

// --- Downloads ---

var unsafeInFile = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func vulnCSVName(as vulnBy, cluster string, now time.Time) string {
	what := "findings"
	for _, w := range vulnViews {
		if w.key == as {
			what = w.name
		}
	}
	name := strings.TrimRight(strings.TrimLeft(unsafeInFile.ReplaceAllString(cluster, "-"), "-."), "-")
	return "vulnerabilities-" + what + "-" + firstNonEmpty(name, "cluster") + "-" + now.Format(time.DateOnly) + ".csv"
}

func (a *App) downloadVulnCSV(as vulnBy) {
	v := a.vulns
	if a.SaveText == nil || v.exporting != "" {
		return
	}
	v.exporting = as
	q, name := a.vulnQuery(), vulnCSVName(as, firstNonEmpty(a.conn.ClusterName, a.context), time.Now())
	a.saveFile(name, "the CSV", func() { v.exporting = "" }, func() (string, error) {
		return a.client.VulnerabilitiesCSV(context.Background(), q, as)
	})
}

// saveFile reads a file's text and has the user pick where it goes. done runs
// on the UI thread when that is over, whatever came of it.
func (a *App) saveFile(name, what string, done func(), read func() (string, error)) {
	go func() {
		text, err := read()
		path := ""
		if err == nil {
			path, err = a.SaveText(name, text)
		}
		a.post(func() {
			done()
			if err != nil {
				log.Printf("[nativeui] Failed to download %s: %v", name, err)
				a.toast = "Could not download " + what + ": " + err.Error()
				return
			}
			if path != "" {
				a.notice = "Saved to " + path
			}
		})
	}()
}

// --- A workload's upgrades ---

// vulnUpgradesFor is an open workload row's upgrades, read when it opens and
// again after each of the page's own reads.
func (a *App) vulnUpgradesFor(w vulnWorkload) *vulnUpgrades {
	v := a.vulns
	u := v.upgrades[w]
	if u == nil {
		u = &vulnUpgrades{answers: -1}
		v.upgrades[w] = u
	}
	if u.loading || u.answers == v.answers {
		return u
	}
	u.loading, u.answers = true, v.answers
	// The page's own namespaces: the newest report for an image wins across
	// every one read, so a narrower read could pick an older one.
	q := vulnQuery{view: vulnerabilities.ViewFix, namespaces: v.query.namespaces, severities: v.query.severities, text: v.query.text, workload: &w}
	go func() {
		d, err := a.client.Vulnerabilities(context.Background(), q)
		a.post(func() {
			u.loading, u.err = false, err
			if err == nil {
				u.data = d
			}
		})
	}()
	return u
}

// trafficKinds are the kinds Live Traffic draws as one node.
var trafficKinds = setOf("Deployment", "StatefulSet", "DaemonSet", "CronJob", "Rollout")

// vulnTraffic is whether Live Traffic can show the workload, asked once.
func (a *App) vulnTraffic(w vulnWorkload) bool {
	v := a.vulns
	if !trafficKinds[w.Kind] {
		return false
	}
	if a.traffic.sources != nil {
		return trafficAvailable(a.traffic.sources)
	}
	if !v.trafficAsked {
		v.trafficAsked = true
		go func() {
			s, err := a.client.TrafficSources(context.Background())
			a.post(func() {
				if err != nil {
					log.Printf("[nativeui] Failed to read the traffic sources: %v", err)
					return
				}
				on := trafficAvailable(&s)
				v.traffic = &on
			})
		}()
	}
	return v.traffic != nil && *v.traffic
}

func (a *App) showTrafficOf(w vulnWorkload) {
	a.traffic.focus = w.Namespace + "/" + w.Name
	a.setKind(pageTraffic)
}

// openVulns shows the page narrowed to one workload.
func (a *App) openVulns(w vulnWorkload, by vulnBy) {
	w.Container = ""
	a.setVulns(func(v *vulnView) {
		v.by, v.filter, v.kevRefused = by, vulnFilter{workload: &w}, false
	})
	a.setKind(pageVulns)
}

// --- Optional columns ---

type vulnColumn struct {
	key, label, tip string
	has             func(*vulnResponse) bool
}

var vulnColumns = map[vulnBy][]vulnColumn{
	vulnerabilities.ViewImage: {
		{"image.os", "OS", "The image's OS release, as Trivy reports it.", func(d *vulnResponse) bool {
			return slices.ContainsFunc(d.Images, func(i vulnerabilities.Image) bool { return i.OS != "" })
		}},
		{"image.scanner", "Scanner", "The scanner and version that wrote the image's newest report.", func(d *vulnResponse) bool {
			return slices.ContainsFunc(d.Images, func(i vulnerabilities.Image) bool { return i.Scanner != nil })
		}},
		{"image.packageUrl", "Package URL", "The package URL (purl) Trivy reports for each finding, in an expanded image's findings.", func(d *vulnResponse) bool {
			return slices.ContainsFunc(d.Images, func(i vulnerabilities.Image) bool {
				return slices.ContainsFunc(i.Findings, func(f vulnerabilities.Finding) bool { return f.PackageURL != "" })
			})
		}},
	},
	vulnerabilities.ViewCVE: {
		{"cve.epss", "EPSS", "EPSS by FIRST: the chance of exploitation activity in the next 30 days, and its percentile among scored CVEs.", func(d *vulnResponse) bool {
			return d.Intel != nil && feedReady(d.Intel.EPSS) && slices.ContainsFunc(d.CVEs, func(c vulnerabilities.CVE) bool { return c.EPSS != nil })
		}},
		{"cve.published", "Published", "When the CVE was published, from Trivy's database. Not when it was found in this cluster.", cveDated},
		{"cve.age", "Age", "Days since the CVE was published, not since it was found in this cluster.", cveDated},
	},
	vulnerabilities.ViewWorkload: {
		{"workload.owner", "Owner", "The Helm release, or the Argo CD or Flux app and its repository, that deploys the workload, and its team from the team label on the workload or its namespace. Blank when Radar found none of these, and Not checked when your access kept Radar from looking everywhere. It names the app, not the file that sets the image tag.",
			func(d *vulnResponse) bool { return d.Ownership != nil }},
	},
}

func cveDated(d *vulnResponse) bool {
	return slices.ContainsFunc(d.CVEs, func(c vulnerabilities.CVE) bool { return c.PublishedAt != nil })
}

// vulnColumn is the optional column when it is turned on and the answer has
// values for it, else nil.
func (a *App) vulnColumn(key string) *vulnColumn {
	v := a.vulns
	cols := vulnColumns[v.by]
	i := slices.IndexFunc(cols, func(c vulnColumn) bool { return c.key == key })
	if i < 0 || !slices.Contains(a.vulnCols, key) || !cols[i].has(v.data) {
		return nil
	}
	if key == "workload.owner" {
		if _, _, blank := ownerColumnNote(v.data); blank {
			return nil
		}
	}
	return &cols[i]
}

// SetVulnColumns restores the optional columns turned on in an earlier run.
func (a *App) SetVulnColumns(keys []string) { a.vulnCols = keys }

func (a *App) toggleVulnColumn(key string) {
	cols := slices.Clone(a.vulnCols)
	if i := slices.Index(cols, key); i >= 0 {
		cols = slices.Delete(cols, i, i+1)
	} else {
		cols = append(cols, key)
	}
	a.vulnCols = cols
	if a.SaveVulnColumns == nil {
		return
	}
	if err := a.SaveVulnColumns(cols); err != nil {
		log.Printf("[nativeui] Failed to save the vulnerability columns: %v", err)
	}
}

// --- Java4Shell ---

const java4ShellCVE = "CVE-2026-114938"

func (a *App) java4Scope() string { return strings.Join(a.selectedNamespaces(), ",") }

func (a *App) runJava4Shell() {
	v := a.vulns
	if v.java.running != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &java4Run{scope: a.java4Scope(), cancel: cancel}
	nss := slices.Clone(a.selectedNamespaces())
	v.java.running = run
	go func() {
		report, err := a.client.Java4Shell(ctx, nss, func(done, total int) {
			a.post(func() { run.done, run.total = done, total })
		})
		cancel()
		a.post(func() {
			v.java.running = nil
			r := v.java.results[run.scope]
			if r == nil {
				r = &java4Result{}
				v.java.results[run.scope] = r
			}
			r.canceled, r.err = errors.Is(err, context.Canceled), nil
			switch {
			case err == nil:
				r.report, r.at = report, time.Now()
			case !r.canceled:
				r.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
			}
		})
	}()
}

func (a *App) downloadJava4Shell(r *java4Result) {
	if a.SaveText == nil {
		return
	}
	at := r.at.UTC().Format("2006-01-02T15:04:05.000Z")
	out := struct {
		CVE       string `json:"cve"`
		CheckedAt string `json:"checkedAt"`
		Context   string `json:"context"`
		*images.Java4ShellReport
	}{java4ShellCVE, at, a.context, r.report}
	name := "java4shell-" + strings.NewReplacer(":", "-", ".", "-").Replace(at) + ".json"
	a.saveFile(name, "the result", func() {}, func() (string, error) {
		data, err := json.MarshalIndent(out, "", "  ")
		return string(data), err
	})
}

// --- The workload detail's section ---

// vulnSection is what the open workload's images are known to contain.
type vulnSection struct {
	images *vulnResponse
	fixes  *vulnResponse
}

var vulnDetailKinds = setOf("Deployment", "StatefulSet", "DaemonSet")

// loadVulnSection reads the open workload's findings. A read that fails
// leaves the section out, as the web UI does: it is a hint, and the page
// itself says what went wrong.
func (a *App) loadVulnSection(d *detailState) {
	served, _ := a.vulnReportsServed()
	if !served || !vulnDetailKinds[d.item.Kind] || d.item.Group != "apps" || time.Since(d.vulnsAt) < time.Minute {
		return
	}
	d.vulnsAt = time.Now()
	w := &vulnWorkload{Kind: d.item.Kind, Namespace: d.namespace, Name: d.name}
	go func() {
		imgs, err := a.client.Vulnerabilities(context.Background(), vulnQuery{view: vulnerabilities.ViewImage, workload: w})
		if err != nil {
			log.Printf("[nativeui] Failed to read the vulnerabilities of %s %s/%s: %v", w.Kind, w.Namespace, w.Name, err)
			return
		}
		a.post(func() { d.vulns = &vulnSection{images: imgs} })
		if len(imgs.Images) == 0 {
			return
		}
		fixes, err := a.client.Vulnerabilities(context.Background(), vulnQuery{view: vulnerabilities.ViewFix, workload: w})
		if err != nil {
			log.Printf("[nativeui] Failed to read the upgrades of %s %s/%s: %v", w.Kind, w.Namespace, w.Name, err)
			return
		}
		a.post(func() { d.vulns = &vulnSection{images: imgs, fixes: fixes} })
	}()
}
