package nativeui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	bp "github.com/skyhook-io/radar/pkg/audit"
	"github.com/skyhook-io/radar/pkg/checks"
	ur "github.com/skyhook-io/radar/pkg/upgradereadiness"
)

func chkFinding(ns, name, message string) checks.EffectiveFinding {
	return checks.EffectiveFinding{Source: "radar_builtin", Resource: checks.ResourceRef{Kind: "Secret", Namespace: ns, Name: name},
		CheckID: "tlsCertificateExpiry", Category: "Reliability", Message: message}
}

func chkRow(id, title, category, severity string, resources int) checks.Check {
	return checks.Check{ID: id, CheckID: id, Title: title, Category: category, EffectiveSeverity: checks.Severity(severity),
		AffectedResources: resources, AffectedFindings: resources}
}

func TestChecksQueueSortsWorstFirstAndFilters(t *testing.T) {
	rows := []checks.Check{
		chkRow("probes", "Readiness probe", "Reliability", "medium", 9),
		chkRow("priv", "Privileged containers", "Security", "high", 1),
		chkRow("root", "Runs as root", "Security", "high", 4),
		chkRow("odd", "Odd severity", "Efficiency", "bogus", 2),
	}
	rows[1].Subject = checks.ResourceRef{Namespace: "shop", Name: "api"}
	catalog := map[string]bp.CheckMeta{"priv": {ID: "priv", Frameworks: []string{"CIS"}}, "root": {ID: "root", Frameworks: []string{"NSA/CISA"}}}
	f := newAuditView().filter
	var got []string
	for _, fc := range chkQueue(rows, catalog, f) {
		got = append(got, fc.checkID+":"+fc.severity)
	}
	if strings.Join(got, ",") != "root:high,priv:high,probes:medium,odd:low" {
		t.Errorf("order %v", got)
	}
	f.framework["CIS"] = true
	if q := chkQueue(rows, catalog, f); len(q) != 1 || q[0].checkID != "priv" {
		t.Errorf("framework filter %+v", q)
	}
	f = newAuditView().filter
	f.query = "SHOP"
	if q := chkQueue(rows, catalog, f); len(q) == 0 {
		t.Error("search is case-sensitive")
	}
	f.query = "shop"
	if q := chkQueue(rows, catalog, f); len(q) != 1 || q[0].checkID != "priv" {
		t.Errorf("search by subject namespace %+v", q)
	}
	f = newAuditView().filter
	f.severity["medium"] = true
	f.category["Reliability"] = true
	if q := chkQueue(rows, catalog, f); len(q) != 1 || q[0].checkID != "probes" {
		t.Errorf("severity and category %+v", q)
	}
	totals, findings := chkTotals(chkQueue(rows, catalog, newAuditView().filter))
	if totals["high"] != 2 || totals["medium"] != 1 || totals["low"] != 1 || findings != 16 {
		t.Errorf("totals %v findings %d", totals, findings)
	}
	if got := strings.Join(chkFrameworks(catalog), ","); got != "CIS,NSA/CISA" {
		t.Errorf("frameworks %s", got)
	}
}

// The cases of ChecksView.test.tsx "finding evidence".
func TestChecksSharedEvidence(t *testing.T) {
	deadline := "TLS certificate expires in 2d (2026-09-22T12:00:00Z)"
	for _, tc := range []struct {
		messages []string
		want     string
	}{
		{[]string{deadline}, deadline},
		{[]string{deadline, deadline}, deadline},
		{[]string{"cert-0 expires tomorrow", "cert-1 expires tomorrow"}, ""},
		{[]string{"", deadline}, ""},
		{[]string{"", ""}, ""},
		{append(slices.Repeat([]string{deadline}, 8), "A different deadline"), ""},
	} {
		var fs []checks.EffectiveFinding
		for i, m := range tc.messages {
			fs = append(fs, chkFinding("test", "cert-"+string(rune('0'+i)), m))
		}
		if got := chkSharedMessage(fs); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.messages, got, tc.want)
		}
	}
}

func TestChecksNamespaceHint(t *testing.T) {
	fc := chkFleetCheck{clusters: []checks.Check{{Findings: []checks.EffectiveFinding{chkFinding("test", "a", "")}}}}
	if chkNamespaceHint(fc, false) {
		t.Error("hint without the Radar honoring Namespace annotations")
	}
	if !chkNamespaceHint(fc, true) {
		t.Error("no hint for a namespaced check")
	}
	fc.clusters[0].Findings[0].Resource = checks.ResourceRef{Kind: "PersistentVolume", Name: "pv"}
	if chkNamespaceHint(fc, true) {
		t.Error("hint for a cluster-scoped check")
	}
}

func TestChecksNamespaceValidation(t *testing.T) {
	for in, want := range map[string]string{
		"shop":                  "",
		"a":                     "",
		"Shop":                  "must be lowercase (Kubernetes names are case-sensitive and only allow [a-z0-9-])",
		"-shop":                 "must contain only lowercase letters, numbers, and hyphens, and start/end with a letter or number",
		"shop_1":                "must contain only lowercase letters, numbers, and hyphens, and start/end with a letter or number",
		strings.Repeat("a", 64): "must be at most 63 characters (got 64)",
		"":                      "must not be empty",
		"kube.system":           "must contain only lowercase letters, numbers, and hyphens, and start/end with a letter or number",
	} {
		if got := chkValidateNamespace(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if v, bad, dup := chkPendingNamespace("  shop ", []string{"shop"}); v != "shop" || bad != "" || !dup {
		t.Errorf("pending %q %q %v", v, bad, dup)
	}
	if v, bad, dup := chkPendingNamespace("   ", nil); v != "" || bad != "" || dup {
		t.Error("blank input is an error")
	}
	for _, tc := range []struct {
		edit bool
		bad  string
		dup  bool
		want string
	}{
		{false, "x", true, "Audit settings can only be changed by owners"},
		{true, "x", true, "Fix or clear the pending namespace input before saving"},
		{true, "", true, "Clear the duplicate pending input before saving"},
		{true, "", false, ""},
	} {
		if got := chkSaveTip(tc.edit, tc.bad, tc.dup); got != tc.want {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}

func TestChecksHideCategoryAndCheck(t *testing.T) {
	d := bp.ScanResults{
		Checks: map[string]bp.CheckMeta{"b": {ID: "b"}, "a": {ID: "a"}, "c": {ID: "c"}},
		Findings: []bp.Finding{{CheckID: "b", Category: "Security"}, {CheckID: "a", Category: "Security"},
			{CheckID: "c", Category: "Reliability"}},
	}
	got, ok := chkHideCategory(d, []string{"x", "a"}, "Security")
	if !ok || strings.Join(got, ",") != "x,a,b" {
		t.Errorf("category %v %v", got, ok)
	}
	if _, ok := chkHideCategory(d, []string{"a", "b"}, "Security"); ok {
		t.Error("nothing to add still writes")
	}
	if _, ok := chkHideCheck([]string{"a"}, "a"); ok {
		t.Error("an already hidden check is written again")
	}
	if got, _ := chkHideCheck(nil, "a"); strings.Join(got, ",") != "a" {
		t.Errorf("check %v", got)
	}
}

func TestChecksProseAndInputs(t *testing.T) {
	parts := chkProse("Set `runAsNonRoot: true` and `` here")
	var b strings.Builder
	for _, p := range parts {
		if p.code {
			b.WriteString("[" + p.text + "]")
		} else {
			b.WriteString(p.text)
		}
	}
	if b.String() != "Set [runAsNonRoot: true] and `` here" {
		t.Errorf("prose %q", b.String())
	}
	if got := chkInputsText([]string{"poddisruptionbudgets", "replicaset-ownership", "ingresses", "mystery"}); got != "PodDisruptionBudget, ReplicaSet ownership, Ingress, mystery." {
		t.Errorf("inputs %q", got)
	}
}

// chkFixture is an audit with two checks of one cluster.
func chkFixture() map[string]any {
	finding := func(name, check, cat, msg string) map[string]any {
		return map[string]any{"source": "radar_builtin", "resource": map[string]any{"cluster_id": "", "group": "apps", "kind": "Deployment", "namespace": "default", "name": name},
			"checkID": check, "category": cat, "originalSeverity": "danger", "effectiveSeverity": "high", "message": msg}
	}
	priv := []any{finding("web", "privileged", "Security", "Container app runs privileged")}
	probes := []any{finding("web", "probes", "Reliability", "No readiness probe"), finding("api", "probes", "Reliability", "No readiness probe")}
	return map[string]any{
		"summary": map[string]any{"passing": 5, "warning": 2, "danger": 1},
		"findings": []any{
			map[string]any{"kind": "Deployment", "group": "apps", "namespace": "default", "name": "web", "checkID": "privileged", "category": "Security", "severity": "danger"},
			map[string]any{"kind": "Deployment", "group": "apps", "namespace": "default", "name": "web", "checkID": "probes", "category": "Reliability", "severity": "warning"},
		},
		"checks": map[string]any{
			"privileged": map[string]any{"id": "privileged", "title": "Privileged containers", "category": "Security", "description": "Privileged containers can reach the host.",
				"remediation": "Remove `securityContext.privileged`.", "frameworks": []string{"CIS"}, "references": []any{map[string]any{"label": "CIS 5.2.1", "url": "https://example.com/cis"}}},
			"probes": map[string]any{"id": "probes", "title": "Readiness probe", "category": "Reliability", "description": "Without one, traffic reaches pods that are not ready."},
		},
		"missingInputs":                []string{"poddisruptionbudgets"},
		"ignoreChecksAnnotation":       "radarhq.io/ignore-checks",
		"namespaceIgnoreChecks":        true,
		"annotationIgnoredByNamespace": map[string]any{"probes": map[string]any{"default": 2}},
		"groupedChecks": []any{
			map[string]any{"id": "privileged", "source": "radar_builtin", "checkID": "privileged", "category": "Security", "effectiveSeverity": "high",
				"title": "Privileged containers", "message": "Container app runs privileged", "affectedFindings": 1, "affectedResources": 1, "findings": priv,
				"subject": priv[0].(map[string]any)["resource"]},
			map[string]any{"id": "probes", "source": "radar_builtin", "checkID": "probes", "category": "Reliability", "effectiveSeverity": "medium",
				"title": "Readiness probe", "message": "No readiness probe", "affectedFindings": 2, "affectedResources": 2, "findings": probes,
				"subject": probes[0].(map[string]any)["resource"]},
		},
	}
}

func checksHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.route("/api/audit", chkFixture())
	h.route("/api/settings/audit", map[string]any{"ignoredNamespaces": []string{"kube-system"}, "disabledChecks": []string{"old"}})
	h.app.setKind(pageAudit)
	h.tt.Frame()
	h.settle()
	return h
}

func TestBestPracticesShowsTheQueue(t *testing.T) {
	h := checksHarness(t)
	h.wantTexts("the page", "Best practices", auditDescription, "Auto-updating", "1 namespace hidden",
		"2 findings hidden by annotation", "2", "checks", "· 3 findings", "Critical", "High", "Medium", "Low",
		"Security", "Reliability", "Efficiency", "CIS", "Privileged containers", "Readiness probe", "1 resource", "2 resources",
		"Some checks could not run", "Findings cover only available inputs.", "Unavailable inputs (1)")
	h.click("Unavailable inputs (1)")
	h.wantTexts("the inputs", "PodDisruptionBudget.")
	h.click("Readiness probe")
	h.wantTexts("the open check", "WHY IT MATTERS", "Without one, traffic reaches pods that are not ready.",
		"SKIP FOR A RESOURCE OR NAMESPACE", "radarhq.io/ignore-checks: probes", "AFFECTED RESOURCES", "No readiness probe", "default / api")
	h.click("Privileged containers")
	h.wantTexts("the other check", "HOW TO FIX", "securityContext.privileged", "CIS 5.2.1", "Container app runs privileged")
	h.wantNoTexts("one card open", "Without one, traffic reaches pods that are not ready.")
	h.click("Deployment default / web")
	if h.app.detail == nil || h.app.detail.item.Kind != "Deployment" {
		t.Fatalf("the resource did not open: %+v", h.app.detail)
	}
}

func TestBestPracticesFiltersToNothing(t *testing.T) {
	h := checksHarness(t)
	h.click("Efficiency")
	h.wantTexts("filtered", "No checks match the current filters", "Clear a filter to see more of the queue.")
	h.click("Clear all filters")
	h.wantTexts("cleared", "Privileged containers")
}

func TestBestPracticesHidesACheck(t *testing.T) {
	h := checksHarness(t)
	h.answer("PUT /api/settings/audit", func(body string) (int, any) { return http.StatusOK, json.RawMessage(body) })
	h.app.audit.menu = "probes"
	h.settle()
	h.click(`Hide "Readiness probe" check`)
	w := h.written("/api/settings/audit")
	if got := w["disabledChecks"]; strings.Join(toStrings(got), ",") != "old,probes" {
		t.Errorf("sent %v", w)
	}
	if got := toStrings(w["ignoredNamespaces"]); strings.Join(got, ",") != "kube-system" {
		t.Errorf("namespaces sent %v", got)
	}
}

func toStrings(v any) []string {
	xs, _ := v.([]any)
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

func TestChecksSettingsDialogValidatesAndSaves(t *testing.T) {
	h := checksHarness(t)
	h.answer("PUT /api/settings/audit", func(body string) (int, any) { return http.StatusOK, json.RawMessage(body) })
	h.click("Checks settings")
	h.wantTexts("the dialog", "Checks Settings", "IGNORED NAMESPACES", "Findings in these namespaces are hidden from all views.",
		"kube-system", "ENABLED CHECKS", "Uncheck to disable specific checks globally across all views.", "Privileged containers", "Cancel", "Save")
	d := h.app.audit.dialog
	d.newNS = "Shop"
	h.settle()
	h.wantTexts("invalid", "Namespace must be lowercase (Kubernetes names are case-sensitive and only allow [a-z0-9-]).")
	d.newNS = "kube-system"
	h.settle()
	h.wantTexts("duplicate", `"kube-system" is already in the list.`)
	_ = h.tt.Click("Save") // blocked: nothing is sent
	h.settle()
	if _, ok := h.api.lastWrite("/api/settings/audit"); ok {
		t.Fatal("Save sent with a pending duplicate")
	}
	d.newNS = "shop"
	h.settle()
	h.click("Add")
	h.click("Remove kube-system")
	h.click("Readiness probe")
	h.click("Save")
	w := h.written("/api/settings/audit")
	if strings.Join(toStrings(w["ignoredNamespaces"]), ",") != "shop" || strings.Join(toStrings(w["disabledChecks"]), ",") != "old,probes" {
		t.Errorf("sent %v", w)
	}
	if h.app.audit.dialog != nil {
		t.Error("the dialog stayed open after saving")
	}
}

func TestChecksSettingsSaveFailureKeepsTheDialog(t *testing.T) {
	h := checksHarness(t)
	h.answer("PUT /api/settings/audit", func(string) (int, any) {
		return http.StatusInternalServerError, map[string]any{"error": "Failed to save settings: disk full"}
	})
	h.click("Checks settings")
	h.click("Save")
	if h.app.audit.dialog == nil {
		t.Error("a failed save closed the dialog")
	}
}

func TestChecksSettingsOperatorManaged(t *testing.T) {
	h := checksHarness(t)
	h.route("/api/capabilities", map[string]any{"configManagement": "operator"})
	h.app.caps = nil
	h.click("Checks settings")
	h.settle()
	h.wantTexts("operator", "Managed by your operator", "Close", "Checks enabled by the installation’s audit policy.")
	h.wantNoTexts("operator", "Save", "Cancel")
}

// The cases of UpgradeReadinessView.test.ts.
func TestUpgradeImpactRules(t *testing.T) {
	if got := upgEvaluationSummary(18, upgSum(1, 14, 1, 2), 1); got != "18 evaluated · 16 applicable · 1 with incomplete evidence · 2 not applicable" {
		t.Error(got)
	}
	if got := upgEvaluationSummary(10, upgSum(0, 10, 0, 0), 0); got != "10 evaluated · 10 applicable · 0 not applicable" {
		t.Error(got)
	}
	if n := upgIncompleteCount(upgChecksOf("blocked:caveat", "unknown:", "passed:")); n != 2 {
		t.Errorf("incomplete %d", n)
	}
	if m := upgUnavailableKindsMessage([]string{"mutatingwebhookconfigurations"}); !strings.Contains(m, "Affected checks are marked incomplete") || strings.Contains(m, "grant") {
		t.Error(m)
	}
	cov := upgChecksOf("unknown:unavailable", "unknown:one object malformed", "blocked:some nodes", "passed:")
	cov[1].Inspected, cov[2].Inspected, cov[3].Inspected = 1, 1, 1
	var labels []string
	for _, c := range cov {
		labels = append(labels, upgEvidenceCoverageLabel(c))
	}
	if strings.Join(labels, "|") != "No evidence|Partial evidence|Partial evidence|" {
		t.Errorf("coverage labels %q", labels)
	}
	if m := upgSummaryMeta("blocked", "1.36", "1.36", upgSum(1, 0, 2, 0), "partial"); !strings.Contains(m.body, "Evidence coverage is also incomplete") || m.headline != "1 upgrade blocker found" {
		t.Errorf("%+v", m)
	}
	if got := upgTargetOptions("1.33", "1.36", "1.38"); strings.Join(got, ",") != "1.34,1.35,1.36,1.38" {
		t.Errorf("targets %v", got)
	}
	if !upgPlansLowerBound(nil) {
		t.Error("an unknown Plan list is exact")
	}
}

func TestUpgradeImpactGroupsIssueTypes(t *testing.T) {
	base := upgFindingOf("admission-webhook-readiness", "blocker", "default/a")
	b, c := base, base
	b.Evidence.Detail, c.Evidence.Detail, c.Level = "default/b", "default/c", "warning"
	var totals []int
	for _, g := range upgGroupFindings(upgFindings(base, b, c)) {
		totals = append(totals, len(g.findings))
	}
	if !slices.Equal(totals, []int{2, 1}) {
		t.Errorf("groups %v", totals)
	}
	checkRefs := upgRefs("https://example.com/admission")
	findingRefs := upgRefs("https://example.com/admission", "https://example.com/admission#match-policy")
	if got := upgIssueReferences(checkRefs, findingRefs); len(got) != 1 || got[0].URL != "https://example.com/admission#match-policy" {
		t.Errorf("references %v", got)
	}
}

func TestUpgradeImpactListsDistributionPlans(t *testing.T) {
	plan := func(name, image string, conditions ...any) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": name, "namespace": "system-upgrade"},
			"spec": map[string]any{"version": "v1.32.1+k3s1", "upgrade": map[string]any{"image": image}}, "status": map[string]any{"conditions": conditions}}
	}
	got := upgDistributionPlans([]map[string]any{
		plan("k3s-server", "rancher/k3s-upgrade", map[string]any{"type": "Complete", "status": "True"}),
		plan("system-agent-upgrader", "rancher/system-agent:v0.3.13-suc"),
		plan("rke2", "registry:5000/rancher/rke2-upgrade:v1@sha256:abc"),
	})
	if len(got) != 2 || got[0] != (upgPlan{"system-upgrade", "k3s-server", "v1.32.1+k3s1", "Complete"}) || got[1].name != "rke2" {
		t.Errorf("plans %+v", got)
	}
}

func TestUpgradeImpactPage(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageUpgrade)
	h.tt.Frame()
	h.settle()
	h.wantTexts("the page", "Upgrade impact", "1 upgrade blocker found", "Checks for Kubernetes 1.32", "Target",
		"2 evaluated · 2 applicable · 0 not applicable", "Coverage and methodology", "Removed API usage", "Blocked", "1 finding")
	h.click("Removed API usage")
	h.wantTexts("the open check", "ISSUE TYPES", "1 type · 1 finding", "flowcontrol v1beta3 is removed", "Check scope: ")
	h.click("flowcontrol v1beta3 is removed")
	h.wantTexts("the issue type", "IMPACT", "Applying it fails after the upgrade.", "REMEDIATION")
}

func TestUpgradeImpactBadTargetOffersTheNext(t *testing.T) {
	h := newHarness(t)
	h.route("/api/upgrade-readiness", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("target") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"currentVersion": "1.31", "targetVersion": "1.32", "reviewedThrough": "1.32",
				"verdict": "no_known_blockers", "checks": []any{}, "coverage": map[string]any{"state": "complete"}})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "target must be after the current version"})
	})
	h.app.upgrade.target = "1.20"
	h.app.setKind(pageUpgrade)
	h.tt.Frame()
	h.settle()
	h.wantTexts("the error", "Unable to analyze upgrade impact", "target must be after the current version")
	h.click("Use next Kubernetes version")
	h.wantTexts("the next", "No blockers found for Kubernetes 1.32")
}

func upgSum(blocked, passed, unknown, na int) ur.Summary {
	return ur.Summary{Blocked: blocked, Passed: passed, Unknown: unknown, NotApplicable: na}
}

// upgChecksOf makes checks from "status:caveat".
func upgChecksOf(specs ...string) []ur.Check {
	var out []ur.Check
	for _, s := range specs {
		status, caveat, _ := strings.Cut(s, ":")
		out = append(out, ur.Check{Status: ur.CheckStatus(status), Caveat: caveat})
	}
	return out
}

func upgFindingOf(rule, level, detail string) ur.Finding {
	return ur.Finding{RuleID: rule, Title: "Backend unavailable", Level: ur.Level(level),
		Resource: &ur.ResourceRef{Kind: "ValidatingWebhookConfiguration", Name: "policy"},
		Evidence: ur.Evidence{Source: "live", Path: "webhooks[0].clientConfig.service", Detail: detail},
		Impact:   "Admission is unavailable.", Remediation: "Restore the backend.", References: []ur.Reference{}}
}

func upgFindings(fs ...ur.Finding) []ur.Finding { return fs }

func upgRefs(urls ...string) []ur.Reference {
	var out []ur.Reference
	for _, u := range urls {
		out = append(out, ur.Reference{Title: u, URL: u})
	}
	return out
}
