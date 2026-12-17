package nativeui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/images"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
	"github.com/skyhook-io/radar/internal/vulnintel"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/resourceid"
)

func trivyResources(served bool) []map[string]any {
	res := []map[string]any{{"group": "apps", "version": "v1", "kind": "Deployment", "name": "deployments", "namespaced": true, "verbs": []string{"get", "list", "watch"}}}
	if served {
		res = append(res, map[string]any{"group": "aquasecurity.github.io", "version": "v1alpha1", "kind": "VulnerabilityReport", "name": "vulnerabilityreports", "namespaced": true, "isCrd": true, "verbs": []string{"get", "list", "watch"}})
	}
	return res
}

// serveTrivy sets whether the cluster has Trivy Operator's report kind.
func serveTrivy(h *harness, served bool) {
	h.route("/api/api-resources", trivyResources(served))
	h.settle()
	h.app.refreshCluster()
	h.until("the API resources", func() bool {
		got, known := h.app.vulnReportsServed()
		return known && got == served && len(h.app.catalog.all) < 3
	})
}

func vulnFixture(view vulnBy) vulnResponse {
	now := time.Now()
	scanned, oldest := now.Add(-2*time.Hour), now.Add(-30*time.Hour)
	score := 9.8
	web := vulnWorkload{Kind: "Deployment", Group: "apps", Namespace: "shop", Name: "web"}
	worker := vulnWorkload{Kind: "StatefulSet", Group: "apps", Namespace: "jobs", Name: "worker"}
	webApp, workerApp := web, worker
	webApp.Container, workerApp.Container = "app", "main"
	route := []vulnerabilities.Route{{Via: "Ingress", Namespace: "shop", Name: "web"}}
	exposed := []vulnerabilities.ExposedWorkload{{WorkloadRef: web, Routes: route, RoutesTotal: 1}}
	root := []vulnRisk{vulnerabilities.RiskPrivileged, vulnerabilities.RiskMayRunAsRoot}
	kev := &vulnintel.KEV{DateAdded: "2026-01-02", DueDate: "2026-02-03", RansomwareUse: "known"}
	published := now.Add(-100 * 24 * time.Hour)
	r := vulnResponse{Source: "trivy-operator", View: view,
		Summary: vulnerabilities.Summary{ImagesScanned: 5, ImagesClean: 1, ImagesUnscanned: 1, ImagesWithCritical: 2, ImagesOSEndOfLife: 1,
			FixableCriticalHighCVEs: 4, WorkloadsWithCriticalOrHigh: 2, KEVCVEs: 1, Workloads: 6, NewestScan: &scanned, OldestScan: &oldest,
			Counts: vulnCounts{Critical: 3, High: 8, Medium: 20, Low: 11, Unknown: 1}},
		Coverage: vulnerabilities.Coverage{InactiveReports: 2, Gaps: []resourceapi.Gap{}},
		Exposure: &vulnerabilities.Exposure{},
		PodRisk: &vulnerabilities.PodRisk{Counts: map[vulnRisk]int{vulnerabilities.RiskPrivileged: 1, vulnerabilities.RiskMayRunAsRoot: 3},
			Workloads: []vulnerabilities.RiskyWorkload{{WorkloadRef: web, Factors: root}}},
		Intel: &vulnerabilities.Intel{KEV: vulnintel.FeedStatus{State: "ready", Version: "2026.12.01"}, EPSS: vulnintel.FeedStatus{State: "ready"}},
		Owners: []vulnerabilities.WorkloadOwner{{WorkloadRef: web, Manager: &vulnerabilities.OwnerManager{Tool: "argocd", Kind: "Application", Namespace: "argocd", Name: "shop",
			Sources: []vulnerabilities.OwnerSource{{Repo: "https://git.example.com/acme/shop.git", Path: "deploy"}}}, Team: "payments", TeamFrom: "workload"}},
		Ownership: &vulnerabilities.Ownership{TeamLabel: "team"},
		Unscanned: []vulnerabilities.Unscanned{{Image: "registry.example.com/new:1", OtherBuildScanned: true, Workloads: []vulnWorkload{workerApp}, WorkloadsTotal: 1}},
	}
	counts := vulnCounts{Critical: 2, High: 5, Medium: 9}
	switch view {
	case vulnerabilities.ViewFix:
		r.Fixes = []vulnerabilities.Fix{
			{Package: "openssl", PackageType: "deb", To: "3.0.15", From: []string{"3.0.11"}, Severity: "critical", Counts: vulnCounts{Critical: 1, High: 2}, CVEs: []string{"CVE-2026-0001"}, CVEsTotal: 3, KEVCVEs: 1,
				Images: 2, Workloads: 2, Exposed: exposed, ExposedTotal: 1, RiskFactors: root,
				Affected: []vulnerabilities.FixImage{{Image: "registry.example.com/shop/web:2.1", InstalledVersions: []string{"3.0.11"}, Workloads: []vulnWorkload{web, worker}, WorkloadsTotal: 2}}},
			{Package: "log4j", PackageType: "jar", From: []string{"2.14", "2.15", "2.16"}, FixedVersions: []string{"2.17.1"}, Severity: "high", Counts: vulnCounts{High: 1}, CVEs: []string{"CVE-2026-0002"}, CVEsTotal: 1, Images: 1, Workloads: 1},
		}
	case vulnerabilities.ViewImage:
		r.Images = []vulnerabilities.Image{{ID: "sha256:aa", Image: "registry.example.com/shop/web:2.1", Digest: "sha256:aa", OS: "debian 12", OSEndOfLife: true, Scanner: &vulnerabilities.Scanner{Name: "Trivy", Version: "0.57"},
			ScannedAt: scanned, Counts: counts, Fixable: vulnCounts{Critical: 1, High: 4}, Matching: 16, FindingsTotal: 16, KEVCVEs: 1, Workloads: []vulnWorkload{webApp, workerApp}, WorkloadsTotal: 2,
			Findings: []vulnerabilities.Finding{{ID: "CVE-2026-0001", Severity: "critical", Score: &score, Package: "openssl", InstalledVersion: "3.0.11", FixedVersion: "3.0.15", FixTarget: "3.0.15", KEV: kev, PackageURL: "pkg:deb/openssl@3.0.11"}},
			Report:   resourceapi.ObjectRef{Kind: "VulnerabilityReport", Group: "aquasecurity.github.io", Namespace: "shop", Name: "web-report"}}}
		r.Clean = []vulnerabilities.CleanImage{{ID: "sha256:bb", Image: "registry.example.com/static:9", ScannedAt: scanned, Workloads: []vulnWorkload{workerApp}, WorkloadsTotal: 1}}
	case vulnerabilities.ViewCVE:
		r.CVEs = []vulnerabilities.CVE{{ID: "CVE-2026-0001", Title: "openssl: overflow", Severity: "critical", Score: &score, Packages: []string{"openssl"}, Fixable: true, FixableImages: 1, Images: 2, Workloads: 2, KEV: kev,
			EPSS: &vulnintel.EPSS{Score: 0.123, Percentile: 0.951}, PublishedAt: &published, Exposed: exposed, ExposedTotal: 1,
			Affected: []vulnerabilities.CVEImage{{Image: "registry.example.com/shop/web:2.1", Packages: []vulnerabilities.AffectedPackage{{Package: "openssl", InstalledVersion: "3.0.11", FixedVersion: "3.0.15", FixTarget: "3.0.15"}}, Workloads: []vulnWorkload{web}, WorkloadsTotal: 1}}}}
	case vulnerabilities.ViewWorkload:
		r.Workloads = []vulnerabilities.Workload{
			{Kind: "Deployment", Group: "apps", Namespace: "shop", Name: "web", Counts: counts, Fixable: vulnCounts{Critical: 1, High: 4}, KEVCVEs: 1, Routes: route, RoutesTotal: 1,
				Containers: []vulnerabilities.WorkloadContainer{{Name: "app", Image: "registry.example.com/shop/web:2.1", Scanned: true, Counts: &counts}}},
			{Kind: "StatefulSet", Group: "apps", Namespace: "jobs", Name: "worker", Containers: []vulnerabilities.WorkloadContainer{{Name: "main", Image: "registry.example.com/new:1"}}}}
		r.CleanWorkloads = []vulnWorkload{{Kind: "Deployment", Group: "apps", Namespace: "jobs", Name: "idle"}}
	}
	return r
}

type vulnHarness struct {
	*harness
	asked []url.Values
}

func newVulnHarness(t *testing.T) *vulnHarness {
	h := &vulnHarness{harness: newHarness(t)}
	serveTrivy(h.harness, true)
	h.route("/api/vulnerabilities", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		h.asked = append(h.asked, q)
		writeJSON(w, vulnFixture(vulnBy(firstNonEmpty(q.Get("view"), "image"))))
	})
	h.tt.SetSize(1500, 1400)
	h.settle()
	h.app.setKind(pageVulns)
	h.until("the vulnerabilities", func() bool { return h.app.vulns.data != nil })
	return h
}

func (h *vulnHarness) last() url.Values {
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	return h.asked[len(h.asked)-1]
}

func (h *vulnHarness) answered(what string, do func()) {
	h.t.Helper()
	before := h.app.vulns.answers
	do()
	h.until(what, func() bool { return h.app.vulns.answers > before && !h.app.vulns.loading })
}

func TestVulnerabilitiesByFix(t *testing.T) {
	h := newVulnHarness(t)
	h.wantTexts("the summary", "≥ 2", "images with Critical CVEs", "· of 5 scanned, 1 not scanned yet",
		"≥ 4 Critical and High CVEs with a fix · ≥ 2 of 6 workloads with Critical or High",
		"openssl", "OS package (deb)", "3.0.15", "1 KEV", "1 exposed", "Privileged +1", "3 versions", "fixed in 2.17.1",
		"1 running image has no report yet: unknown, not clean")

	// The badge is a button inside the row: it opens its own panel only.
	h.click("Risky settings: Privileged +1")
	h.wantTexts("the risk panel", "Full access to the node if compromised", "runAsNonRoot not set in")
	if len(h.app.vulns.open) != 0 {
		t.Fatalf("the badge opened the row: %v", h.app.vulns.open)
	}
	h.app.vulns.riskOpen = ""

	h.click("Upgrade openssl")
	h.wantTexts("the open row", "3 CVEs cleared", "CVE-2026-0001", "and 2 more", "web:2.1", "Deployment · shop")
	h.answered("the CVE", func() { h.click("Show CVE-2026-0001") })
	if q := h.last(); q.Get("view") != "cve" || q.Get("q") != "CVE-2026-0001" {
		t.Fatalf("asked %v", q)
	}
	h.wantTexts("the CVE row", "openssl: overflow", "9.8", "1 of 2", "KEV · ransomware", "1 CVE matches")
}

func TestVulnerabilityFilters(t *testing.T) {
	h := newVulnHarness(t)
	h.answered("exposed", func() { h.click("Exposed") })
	h.answered("KEV", func() { h.click("Known exploited") })
	h.answered("risk", func() { h.click("Serious risk") })
	q := h.last()
	if q.Get("exposed") != "1" || q.Get("kev") != "1" || q.Get("risk") == "" {
		t.Fatalf("asked %v", q)
	}
	h.click("Severity")
	h.answered("critical", func() { h.click("Critical (3)") })
	if got := h.last().Get("severity"); got != "critical" {
		t.Fatalf("severity %q", got)
	}
	h.click("Done")
	h.wantTexts("the matches", "· 2 fixes match")
	h.answered("the clear", func() { h.click("Clear filters") })
	if q := h.last(); q.Get("severity")+q.Get("exposed")+q.Get("kev")+q.Get("risk") != "" {
		t.Fatalf("filters left: %v", q)
	}
	h.answered("the search", func() { h.app.vulns.filter.text = "ssl"; h.app.vulnTextChanged() })
	if got := h.last().Get("q"); got != "ssl" {
		t.Fatalf("searched %q", got)
	}
}

func TestVulnerabilitiesWithoutKEV(t *testing.T) {
	h := newVulnHarness(t)
	h.route("/api/vulnerabilities", func(w http.ResponseWriter, r *http.Request) {
		h.asked = append(h.asked, r.URL.Query())
		if r.URL.Query().Get("kev") != "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			writeJSON(w, map[string]any{"error": "no catalog", "error_code": "kev_unavailable"})
			return
		}
		d := vulnFixture("fix")
		d.Intel.KEV = vulnintel.FeedStatus{State: "unavailable"}
		writeJSON(w, d)
	})
	h.answered("the unfiltered rows", func() { h.click("Known exploited") })
	h.wantTexts("the refusal", "Known exploited · no data", "Remove the filter", "openssl")
	h.app.SaveText = func(string, string) (string, error) { t.Error("saved an unfiltered file"); return "", nil }
	h.click("More actions")
	h.click("Download By fix as CSV")
	h.answered("the removal", func() { h.app.vulns.pageMenu = false; h.click("Remove the filter") })
	h.wantNoTexts("the note", "Remove the filter")
}

func TestVulnerabilityTables(t *testing.T) {
	h := newVulnHarness(t)
	h.app.SetVulnColumns([]string{"image.os", "image.scanner", "image.packageUrl", "cve.epss", "cve.age", "workload.owner"})
	h.answered("images", func() { h.click("By image") })
	h.wantTexts("images", "web:2.1", "registry.example.com/shop", "debian 12", "end of life", "Trivy 0.57", "5 of 16", "1 scanned image has no reported CVEs")
	h.click("Image web:2.1")
	h.wantTexts("the findings", "Findings, worst first", "pkg:deb/openssl@3.0.11", "15 more in the report.", "Open the scan report", "2 containers")
	h.click("1 running image has no report yet: unknown, not clean")
	h.wantTexts("unscanned", "new:1", "Trivy scanned another build of this tag")

	h.answered("CVEs", func() { h.click("By CVE") })
	h.wantTexts("CVEs", "12%", "95th pct", "100 d")

	h.answered("workloads", func() { h.click("By workload") })
	h.wantTexts("workloads", "Argo CD · git.example.com/acme/shop", "team: payments", "Ingress shop/web", "Not scanned yet", "1 workload runs only images with no reported CVEs")
	h.click("Deployment web")
	h.until("its upgrades", func() bool { return strings.Contains(h.allText(), "2 upgrades listed for 5 of its 16 findings") })
	if q := h.last(); q.Get("view") != "fix" || !strings.Contains(q.Get("workloadName"), "web") {
		t.Fatalf("asked %v", q)
	}
	h.wantTexts("the upgrades", "Deployed by Argo CD Application argocd/shop, from git.example.com/acme/shop (deploy). Team payments.", "All its CVEs")
	h.answered("its CVEs", func() { h.click("All its CVEs") })
	if v := h.app.vulns; v.by != vulnerabilities.ViewCVE || v.filter.workload == nil || v.filter.workload.Name != "web" {
		t.Fatalf("by %s, workload %v", v.by, v.filter.workload)
	}
	h.answered("every workload", func() { h.click("Show every workload") })
}

func TestVulnerabilityCSV(t *testing.T) {
	h := newVulnHarness(t)
	var asked url.Values
	h.route("/api/vulnerabilities/export", func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query()
		_, _ = w.Write([]byte("Package,To\nopenssl,3.0.15\n"))
	})
	var name, text string
	h.app.SaveText = func(n, s string) (string, error) { name, text = n, s; return "C:/out/" + n, nil }
	h.click("More actions")
	h.click("Download all findings as CSV")
	h.until("the file", func() bool { return h.app.vulns.exporting == "" })
	if !strings.HasPrefix(name, "vulnerabilities-findings-kind-demo-") || !strings.Contains(text, "openssl") || asked.Get("view") != "findings" {
		t.Fatalf("saved %q %q, asked %v", name, text, asked)
	}
}

func TestVulnerabilitiesWithoutTrivy(t *testing.T) {
	h := newHarness(t)
	serveTrivy(h, false)
	h.settle()
	h.app.setKind(pageVulns)
	h.settle()
	h.wantTexts("the explanation", "Trivy Operator isn't installed in this cluster", "Java4Shell")
	if n := h.api.hits("/api/vulnerabilities"); n != 0 {
		t.Fatalf("%d reads of reports the cluster doesn't have", n)
	}
	h.route("/api/vulnerabilities", vulnFixture("fix"))
	h.app.catalog = NewCatalog([]APIResource{{Group: "aquasecurity.github.io", Kind: "VulnerabilityReport", Name: "vulnerabilityreports", Verbs: []string{"list"}}})
	h.settle()
	h.until("the reports once installed", func() bool { return h.app.vulns.data != nil })
}

func TestVulnerabilityReadsSettle(t *testing.T) {
	defer func(d time.Duration) { vulnRetryBase = d }(vulnRetryBase)
	vulnRetryBase = time.Millisecond
	h := newHarness(t)
	serveTrivy(h, true)
	tries := 0
	h.route("/api/vulnerabilities", func(w http.ResponseWriter, r *http.Request) {
		if tries++; tries < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			writeJSON(w, map[string]any{"error": "still loading", "error_code": "kind_sync_pending"})
			return
		}
		writeJSON(w, vulnFixture("fix"))
	})
	h.settle()
	h.app.setKind(pageVulns)
	h.until("the answer", func() bool { return h.app.vulns.data != nil })
	if h.app.vulns.retries != 0 {
		t.Fatalf("retries %d", h.app.vulns.retries)
	}
}

func java4Fixture() *images.Java4ShellReport {
	w := resourceid.Ref{Group: "apps", Kind: "Deployment", Namespace: "shop", Name: "web"}
	return &images.Java4ShellReport{Java4ShellResult: images.Java4ShellResult{Containers: 10, Matches: 1, FindingGroups: 1,
		Findings:   []images.Java4ShellFinding{{Workload: w, Container: "app", Image: "registry.example.com/shop/web:2.1", Version: "21.0.1", FixedIn: "21.0.9", Pods: 3, VBMIPods: 2}},
		Unassessed: map[string]int{"no_java_declaration": 4, "auth_required": 2}, UnassessedGroups: 2, AuthRequiredRegistries: []string{"registry.example.com"},
		UnassessedRows: []images.Java4ShellUnassessed{{Workload: w, Container: "side", Image: "registry.example.com/side:1", Reason: "auth_required", Pods: 1}, {Workload: w, Container: "nginx", Image: "nginx:1", Reason: "no_java_declaration", Pods: 1}}},
		Coverage: resourceapi.Coverage{Status: resourceapi.CoverageComplete, Scope: resourceapi.Scope{Type: resourceapi.ScopeCluster}}}
}

func TestJava4Shell(t *testing.T) {
	h := newVulnHarness(t)
	h.wantTexts("the panel", "Check scope · All namespaces")
	h.route("/api/vulnerabilities/java4shell/stream", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"type":"progress","progress":{"done":3,"total":7}}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	h.click("Check for Java4Shell")
	h.until("the progress", func() bool { return strings.Contains(h.allText(), "Checking image groups · 3 of 7 processed") })
	h.click("Cancel check")
	h.until("the cancel", func() bool { return h.app.vulns.java.running == nil })
	h.wantTexts("the cancel", "Check canceled.")

	h.route("/api/vulnerabilities/java4shell/stream", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"type": "result", "report": java4Fixture()})
	})
	h.click("Check for Java4Shell")
	h.until("the result", func() bool { return h.app.vulns.java.running == nil })
	h.wantTexts("the result", "1 of 4 assessed containers with an affected Java declaration", "21.0.1", "Advisory fix 21.0.9",
		"Prioritize patching · 2 Pods on nodes reporting AVX-512 VBMI", "1 Pod on non-x86 nodes at check time", "Run check again")
	h.click("Show skipped images")
	h.wantTexts("the skipped", "side")
	h.wantNoTexts("those without Java", "nginx")
	h.click("Include images with no Java version declaration")
	h.wantTexts("all skipped", "nginx")
}

func TestVulnerabilityDetailSection(t *testing.T) {
	h := newVulnHarness(t)
	h.route("/api/resources/deployments/shop/web", map[string]any{"resource": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "web", "namespace": "shop"}}})
	h.app.openRef("Deployment", "apps", "shop", "web")
	h.until("the section", func() bool {
		return h.app.detail != nil && h.app.detail.vulns != nil && h.app.detail.vulns.fixes != nil
	})
	h.wantTexts("the section", "Vulnerabilities · 2 critical", "5 with a fix · scanned 2h ago", "Also runs in jobs/worker", "Upgrade first", "→ 3.0.15")
	h.click("Open app in Vulnerabilities")
	h.settle()
	if h.app.page != pageVulns || h.app.vulns.by != vulnerabilities.ViewImage || h.app.vulns.filter.workload == nil {
		t.Fatalf("page %s by %s", h.app.page, h.app.vulns.by)
	}
}

func TestVulnerabilityTexts(t *testing.T) {
	gap := func(code readreason.Code, kind string, names ...string) resourceapi.Gap {
		g := resourceapi.Gap{Code: code, Namespaces: &resourceapi.NameSet{Count: len(names), Names: names}}
		if kind != "" {
			g.Kinds = &resourceapi.KindSet{Count: 1, Names: []resourceapi.KindRef{{Kind: kind}}}
		}
		return g
	}
	for _, c := range []struct{ got, want string }{
		{vulnGapSentence([]resourceapi.Gap{gap(readreason.UserForbidden, "", "a", "b")}), "Your access doesn't include the reports in 2 namespaces (a, b). Counts cover the rest."},
		{vulnGapSentence([]resourceapi.Gap{gap(readreason.RadarKindNotCollected, "ReplicaSet", "a")}), "Radar doesn't collect ReplicaSets in 1 namespace (a), so Deployments there are named and counted by their ReplicaSets."},
		{listWords([]string{"a", "b", "c"}), "a, b and c"},
		{riskBadgeLabel([]vulnRisk{vulnerabilities.RiskMayRunAsRoot}, nil), ""},
		{riskBadgeLabel([]vulnRisk{vulnerabilities.RiskMayRunAsRoot}, []vulnRisk{vulnerabilities.RiskMayRunAsRoot}), "May run as root"},
		{shortRepo("git@git.example.com:acme/shop.git"), "git.example.com/acme/shop"},
		{vulnCSVName(vulnerabilities.ViewFix, "a/b:c", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)), "vulnerabilities-by-fix-a-b-c-2026-12-01.csv"},
		{coverageNotice(resourceapi.Coverage{Status: resourceapi.CoveragePartial, Scope: resourceapi.Scope{Type: resourceapi.ScopeNamespaces}, Read: &resourceapi.Scope{Namespaces: &resourceapi.NameSet{Count: 1, Names: []string{"a"}}},
			Gaps: []resourceapi.Gap{gap(readreason.UserForbidden, "", "b")}}, "Pods"), "Partial results. Radar read a; your permissions exclude Pods in b."},
		{sharedWith([]string{"a/x", "b/y", "c/z"}, true), "Also runs in a/x, b/y and 1+ more"},
	} {
		if c.got != c.want {
			t.Errorf("got  %q\nwant %q", c.got, c.want)
		}
	}
	none := vulnResponse{Summary: vulnerabilities.Summary{ImagesUnscanned: 3}}
	if findingsCertainty(&none) != vulnUnknown {
		t.Error("nothing scanned must be unknown, not zero")
	}
	if !slices.Equal(seriousRisks(), []vulnRisk{vulnerabilities.RiskPrivileged, vulnerabilities.RiskHostAccess, vulnerabilities.RiskRunsAsRoot}) {
		t.Errorf("serious risks %v", seriousRisks())
	}
}

func writeJSON(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
