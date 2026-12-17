package nativeui

import (
	"fmt"
	"testing"
	"time"
)

func trivyReport(summary map[string]any, more map[string]any) map[string]any {
	report := map[string]any{"summary": summary, "registry": map[string]any{"server": "ghcr.io"},
		"artifact": map[string]any{"repository": "shop/web", "tag": "1.2"}}
	for k, v := range more {
		report[k] = v
	}
	return map[string]any{"kind": "VulnerabilityReport", "report": report,
		"metadata": map[string]any{"name": "web", "namespace": "shop", "labels": map[string]any{"trivy-operator.container.name": "app"}}}
}

func TestTrivyStatus(t *testing.T) {
	for _, x := range []struct {
		kind    string
		summary map[string]any
		want    string
		tone    Tone
	}{
		{"vulnerabilityreports", map[string]any{"criticalCount": 2.0, "highCount": 9.0}, "2 Critical", ToneUnhealthy},
		{"vulnerabilityreports", map[string]any{"highCount": 9.0}, "9 High", ToneDegraded},
		{"vulnerabilityreports", map[string]any{"mediumCount": 3.0, "lowCount": 1.0}, "3 Medium", ToneDegraded},
		{"vulnerabilityreports", map[string]any{"unknownCount": 1.0}, "Low", ToneNeutral},
		{"vulnerabilityreports", nil, "Clean", ToneHealthy},
		{"exposedsecretreports", nil, "Clean", ToneHealthy},
		{"configauditreports", map[string]any{"unknownCount": 1.0}, "Pass", ToneHealthy},
		{"clusterrbacassessmentreports", map[string]any{"lowCount": 1.0}, "Low", ToneNeutral},
	} {
		text, tone := trivyKinds["aquasecurity.github.io/"+x.kind].status(trivyReport(x.summary, nil))
		if text != x.want || tone != x.tone {
			t.Errorf("%s %v = %q %v, want %q %v", x.kind, x.summary, text, tone, x.want, x.tone)
		}
	}
	if got := trivyImage(trivyReport(nil, nil)); got != "ghcr.io/shop/web:1.2" {
		t.Errorf("image = %q", got)
	}
}

func TestTrivyVulnerabilityOrder(t *testing.T) {
	all := []map[string]any{
		{"vulnerabilityID": "CVE-1", "severity": "LOW", "resource": "zlib", "score": 3.1},
		{"vulnerabilityID": "CVE-2", "severity": "CRITICAL", "resource": "openssl", "score": 9.8, "fixedVersion": "3.1"},
		{"vulnerabilityID": "CVE-3", "severity": "UNKNOWN", "resource": "bash"},
	}
	ids := func(v *trivyLive) string {
		out := ""
		for _, x := range trivyVulns(all, v) {
			out += str(x, "vulnerabilityID")[4:]
		}
		return out
	}
	v := &trivyLive{}
	for i, want := range []string{"213", "312", "123"} {
		v.byColumn("severity")
		if got := ids(v); got != want {
			t.Errorf("click %d: order %s, want %s", i+1, got, want)
		}
	}
	for _, x := range []struct {
		v    trivyLive
		want string
	}{{trivyLive{fixable: true}, "2"}, {trivyLive{search: "ZLIB"}, "1"}, {trivyLive{search: "cve-3"}, "3"},
		{trivyLive{sevs: map[vulnSeverity]bool{trivySeverity("CRITICAL"): true, trivySeverity("odd"): true}}, "23"}} {
		if got := ids(&x.v); got != x.want {
			t.Errorf("%+v keeps %s, want %s", x.v, got, x.want)
		}
	}
}

// The same check comes once for each container, and passes only if it does in
// all of them.
func TestTrivyChecksFoldByID(t *testing.T) {
	checks := trivyChecks(map[string]any{"report": map[string]any{"checks": []any{
		map[string]any{"checkID": "A", "success": true, "severity": "CRITICAL"},
		map[string]any{"checkID": "B", "success": false, "severity": "LOW", "messages": []any{"Container 'x' of y"}},
		map[string]any{"checkID": "C", "success": true, "severity": "MEDIUM", "messages": []any{"same"}},
		map[string]any{"checkID": "C", "success": false, "severity": "HIGH", "messages": []any{"same", "other"}},
	}}})
	got := ""
	for _, g := range checks {
		got += fmt.Sprintf("%s %v %s %d %d;", g.id, g.passed, g.severity, g.count, len(g.messages))
	}
	if want := "C false HIGH 2 2;B false LOW 1 1;A true CRITICAL 1 0;"; got != want {
		t.Errorf("checks = %s\nwant     %s", got, want)
	}
}

func TestTrivyCompliance(t *testing.T) {
	obj := map[string]any{"status": map[string]any{"summary": map[string]any{"passCount": 3.0, "failCount": 1.0}}}
	s := trivyComplianceSections(obj, time.Now())
	if a := s[0].Alert; a == nil || a.Title != "1 control failed" {
		t.Errorf("alert = %+v", a)
	}
	if p := s[len(s)-1].Progress; p == nil || p.Right != "75% compliant" {
		t.Errorf("progress = %+v", p)
	}
	if text, _ := trivyComplianceStatus(obj); text != "1 Fail" {
		t.Errorf("status = %q", text)
	}
}

func TestTrivyReportPages(t *testing.T) {
	h := newHarness(t)
	var vulns []any
	for i := range 60 {
		vulns = append(vulns, map[string]any{"vulnerabilityID": fmt.Sprintf("CVE-2026-%04d", i), "severity": "HIGH", "resource": "openssl"})
	}
	h.route("/api/resources/vulnerabilityreports/shop/web", map[string]any{"resource": trivyReport(map[string]any{"highCount": 60.0}, map[string]any{"vulnerabilities": vulns})})
	h.app.openDetail(KindItem{Resource: "vulnerabilityreports", Kind: "VulnerabilityReport", Group: "aquasecurity.github.io", Version: "v1alpha1", CRD: true}, "shop", "web")
	h.settle()
	h.wantTexts("a vulnerability report", "60 high-severity vulnerabilities", "Vulnerabilities (60)", "CVE-2026-0049", "Show all 60 vulnerabilities")
	h.wantNoTexts("the part that is folded", "CVE-2026-0050")
	h.app.detail.live.(*trivyLive).all = true
	h.settle()
	h.wantTexts("the whole list", "CVE-2026-0059")

	secret := trivyReport(map[string]any{"criticalCount": 1.0}, map[string]any{"secrets": []any{
		map[string]any{"ruleID": "aws-key", "severity": "CRITICAL", "title": "AWS key", "target": "/app/.env", "match": "AWS_KEY=AKIAEXAMPLE"}}})
	h.route("/api/resources/exposedsecretreports/shop/web", map[string]any{"resource": secret})
	h.app.openDetail(KindItem{Resource: "exposedsecretreports", Kind: "ExposedSecretReport", Group: "aquasecurity.github.io", Version: "v1alpha1", CRD: true}, "shop", "web")
	h.settle()
	h.wantTexts("an exposed secret report", "1 critical exposed secret", "aws-key", "/app/.env")
	h.wantNoTexts("the matched line", "AWS_KEY=AKIAEXAMPLE")
}
