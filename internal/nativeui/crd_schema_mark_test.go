package nativeui

import (
	"testing"
	"time"
)

func TestCRDPathPiecesMarkTheQuery(t *testing.T) {
	index := crdIndex(crdBrowserRoot(t))
	node := func(path string) *crdNode {
		for _, n := range index {
			if n.path == path {
				return n
			}
		}
		t.Fatalf("no %s", path)
		return nil
	}
	mark := func(p crdPiece) string { return p.text[p.from:p.to] }
	cases := []struct {
		path, query, parent, leaf string
	}{
		{"status.phase", "PHASE", "", "phase"},
		{"status.phase", "us.ph", "us.", "ph"},
		{"status.phase", "status", "status", ""},
		{"spec.ports[].name", "ports[].na", "ports[].", "na"},
		{"spec.ports[].name", "spec.ports[0].name", "", ""},
		{"spec", "pe", "", "pe"},
		{`spec["a.b"]`, "a.b", "", "a.b"},
		{"status.phase", "", "", ""},
	}
	for _, c := range cases {
		parent, leaf := crdPathPieces(node(c.path), c.query)
		if mark(parent) != c.parent || mark(leaf) != c.leaf {
			t.Errorf("%s / %q: parent %q leaf %q", c.path, c.query, mark(parent), mark(leaf))
		}
	}
}

func TestCRDCopiedGoesBack(t *testing.T) {
	h := newHarness(t)
	obj := coreObj(t, `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"widgets.example.com","uid":"u1"},
		"spec":{"group":"example.com","scope":"Namespaced","names":{"kind":"Widget","plural":"widgets"},"versions":[
			{"name":"v1","served":true,"storage":true,"schema":{"openAPIV3Schema":`+crdBrowserSchema+`}}]}}`)
	h.route("/api/resources/customresourcedefinitions/_/widgets.example.com", map[string]any{"resource": obj})
	h.app.openDetail(crdRawItem, "", "widgets.example.com")
	h.settle()
	h.page(tabCRDSchema)
	h.click("status")
	h.click("Copy field path")
	h.wantTexts("copied", "Copied")
	h.tt.Advance(copiedBrief - 200*time.Millisecond)
	h.tt.Frame()
	h.wantTexts("still, before 1.5 s", "Copied")
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	h.wantNoTexts("1.5 s later", "Copied")
}
