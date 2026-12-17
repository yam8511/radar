package nativeui

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var certItem = KindItem{Resource: "certificates", Kind: "Certificate", Group: "cert-manager.io", Version: "v1", CRD: true}

func TestCertificateOverview(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	obj := map[string]any{
		"kind": "Certificate", "metadata": map[string]any{"name": "web", "namespace": "shop"},
		"spec": map[string]any{"secretName": "web-tls", "dnsNames": []any{"a.example", "b.example", "c.example"},
			"issuerRef": map[string]any{"kind": "ClusterIssuer", "name": "letsencrypt"}},
		"status": map[string]any{"notBefore": "2026-09-07T00:00:00Z", "notAfter": "2026-12-06T00:00:00Z",
			"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
	}
	r := Row{cells: map[string]listCell{}}
	fillCells(certItem, obj, &r, now)
	for col, want := range map[string]string{colStatus: "Ready", "domains": "a.example +2", "issuer": "letsencrypt", "expires": "5d"} {
		if got := r.cells[col].text; got != want {
			t.Errorf("%s = %q, want %q", col, got, want)
		}
	}
	titles := map[string]Section{}
	var alerts []string
	for _, s := range sectionsFor(certItem, obj, now) {
		if s.Alert != nil {
			alerts = append(alerts, s.Alert.Title)
		}
		titles[s.Title] = s
	}
	if len(alerts) != 1 || alerts[0] != "Certificate expires in 5 days" {
		t.Errorf("alerts = %v", alerts)
	}
	if p := titles["Validity"].Progress; p == nil || p.Note != "94% elapsed" || p.Tone != ToneUnhealthy {
		t.Errorf("progress = %+v", p)
	}
	if f := titles["Issuer"].Fields[1]; f.Ref == nil || f.Ref.Namespace != "" || f.Ref.Group != "cert-manager.io" {
		t.Errorf("issuer link = %+v", f)
	}
}

// Every column a known kind lists must be filled, or it shows nothing.
func TestKnownKindsFillTheirColumns(t *testing.T) {
	now := time.Now()
	for key, v := range kindViews {
		if v.cells == nil {
			continue
		}
		r := Row{cells: map[string]listCell{}}
		v.cells(map[string]any{"metadata": map[string]any{"name": "x"}}, &r, now)
		if len(crdColumns[key]) == 0 {
			t.Errorf("%s fills cells but has no columns", key)
		}
		for _, col := range crdColumns[key] {
			if c, ok := r.cells[col.key]; !ok || c.text == "" {
				t.Errorf("%s leaves %s empty", key, col.key)
			}
		}
	}
}

// An object with nothing but a name must not break an overview: a controller
// may not have written its status yet.
func TestKnownKindsReadEmptyObjects(t *testing.T) {
	for key, v := range kindViews {
		obj := map[string]any{"metadata": map[string]any{"name": "x"}}
		if v.status != nil {
			v.status(obj)
		}
		if v.sections == nil {
			continue
		}
		for _, s := range v.sections(obj, time.Now()) {
			if s.Grid != nil {
				for _, row := range s.Grid.Rows {
					if len(row) != len(s.Grid.Columns) {
						t.Errorf("%s %s: %d cells for %d columns", key, s.Title, len(row), len(s.Grid.Columns))
					}
				}
			}
		}
	}
}

func TestGenericOverview(t *testing.T) {
	item := KindItem{Resource: "widgets", Kind: "Widget", Group: "example.com", CRD: true}
	obj := map[string]any{"metadata": map[string]any{"name": "x"}, "spec": map[string]any{"podCIDRBlock": "10.0.0.0/8", "on": true, "pool": map[string]any{"size": 3.0}}}
	got := map[string]Section{}
	for _, s := range sectionsFor(item, obj, time.Now()) {
		got[s.Title] = s
	}
	f := got["Specification"].Fields
	if len(f) != 2 || f[0] != (Field{Label: "On", Value: "Yes"}) || f[1].Label != "Pod CIDR Block" {
		t.Errorf("fields = %+v", f)
	}
	if n := got["Specification Details"].Nested; len(n) != 1 || n[0].Name != "Pool" {
		t.Errorf("nested = %+v", n)
	}
}

// Columns no view fills show a list of dashes. The GitOps kinds are left to
// the web UI.
func TestEveryColumnSetIsFilled(t *testing.T) {
	gitops := []string{"argoproj.io/applications", "argoproj.io/applicationsets", "argoproj.io/appprojects"}
	for key, cols := range crdColumns {
		if len(cols) == 0 || slices.Contains(gitops, key) || strings.Contains(key, "fluxcd.") {
			continue
		}
		if kindViews[key].cells == nil {
			t.Errorf("%s has columns and nothing fills them", key)
		}
	}
}
