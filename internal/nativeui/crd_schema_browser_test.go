package nativeui

import (
	"slices"
	"testing"
)

const crdBrowserSchema = `{"type":"object","x-kubernetes-validations":[{"rule":"has(self.spec)","message":"spec is required"}],"properties":{
	"spec":{"type":"object","required":["ports"],"oneOf":[{"required":["size"]},{"required":["replicas"]}],
		"x-kubernetes-validations":[{"rule":"self.size > 0"},{"rule":"r2"},{"rule":"r3"},{"rule":"r4"}],
		"properties":{
		"size":{"type":"integer","minimum":1,"description":"How big."},
		"replicas":{"type":"integer"},
		"ports":{"type":"array","items":{"type":"object","x-kubernetes-validations":[{"rule":"self.port < 65536"}],"properties":{"name":{"type":"string"},"port":{"type":"integer"}}}},
		"labels":{"type":"object","additionalProperties":{"type":"string"}},
		"a.b":{"type":"string"}}},
	"status":{"type":"object","properties":{"phase":{"type":"string","enum":["Ready","Failed"]}}}}}`

func crdBrowserRoot(t *testing.T) map[string]any {
	return coreObj(t, crdBrowserSchema)
}

func paths(nodes []*crdNode) (out []string) {
	for _, n := range nodes {
		out = append(out, n.path)
	}
	return out
}

func TestCRDIndexAndFilter(t *testing.T) {
	index := crdIndex(crdBrowserRoot(t))
	want := []string{"spec", `spec["a.b"]`, "spec.labels", "spec.ports", "spec.ports[].name", "spec.ports[].port", "spec.replicas", "spec.size", "status", "status.phase"}
	if got := paths(index); !slices.Equal(got, want) {
		t.Fatalf("index %v", got)
	}
	if n := index[4]; n.name != "name" || n.parentPath != "spec.ports[]" || n.parent == nil || n.parent.path != "spec.ports" {
		t.Errorf("ports[].name: %+v", n)
	}
	for q, want := range map[string][]string{
		"spec.ports[0].name": {"spec.ports[].name"},
		"spec.ports.port":    {"spec.ports[].port"},
		"PHASE":              {"status.phase"},
		"spec.size":          {"spec.size"},
		"zzz":                nil,
	} {
		if got, total := crdFilter(index, q, 200); !slices.Equal(paths(got), want) || total != len(want) {
			t.Errorf("%q: %v (%d)", q, paths(got), total)
		}
	}
	got, total := crdFilter(index, "s", 2)
	if total != 10 || len(got) != 2 {
		t.Errorf("capped: %v of %d", paths(got), total)
	}
	got, _ = crdFilter(index, "status", 1)
	if paths(got)[0] != "status" {
		t.Errorf("the exact match leads: %v", paths(got))
	}
}

func TestCRDEnclosingRulesNearestFirst(t *testing.T) {
	root := crdBrowserRoot(t)
	index := crdIndex(root)
	name := index[4]
	groups := crdEnclosingRules(name, root)
	var at []string
	for _, g := range groups {
		at = append(at, g.path)
	}
	if !slices.Equal(at, []string{"spec.ports[]", "spec", ""}) {
		t.Fatalf("groups %v", at)
	}
	if groups[1].compositions[0] != (crdComposition{"One of", "size · replicas"}) || len(groups[1].rules) != 4 {
		t.Errorf("spec group %+v", groups[1])
	}
	if groups[2].rules[0] != (crdRule{"has(self.spec)", "spec is required"}) {
		t.Errorf("root group %+v", groups[2])
	}
	if got := crdCompositions(map[string]any{"anyOf": []any{map[string]any{"type": "string"}}, "not": "x"}); len(got) != 2 || got[0].label != "anyOf" || got[1].value != "x" {
		t.Errorf("compositions %+v", got)
	}
}

func TestCRDSchemaTabBrowsesFields(t *testing.T) {
	h := newHarness(t)
	obj := coreObj(t, `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"widgets.example.com","uid":"u1"},
		"spec":{"group":"example.com","scope":"Namespaced","names":{"kind":"Widget","plural":"widgets"},"versions":[
			{"name":"v1","served":true,"storage":true,"schema":{"openAPIV3Schema":`+crdBrowserSchema+`}},
			{"name":"v1alpha1","served":true}]}}`)
	h.route("/api/resources/customresourcedefinitions/_/widgets.example.com", map[string]any{"resource": obj})
	h.app.openDetail(crdRawItem, "", "widgets.example.com")
	h.settle()
	h.page(tabCRDSchema)
	if tabs := h.app.objectTabs(h.app.detail); len(tabs) < 2 || tabs[1] != tabCRDSchema {
		t.Errorf("tabs %v", tabs)
	}
	h.wantTexts("the start", "Schema", "Widget · v1", "Select a field to see its rules, or paste a path from an API error into the filter.",
		"Fields", "spec", "status", "Version", "Raw")

	h.click("Expand spec")
	h.click("spec.ports")
	h.wantTexts("the field", "[]object", "REQUIRED", "Rules on parent fields", "1 rule on", "Document root", "name", "port")
	h.click("spec.ports[].name")
	h.wantTexts("nested field", "Rules on parent fields", "spec.ports[]", "self.port < 65536", "5 rules on")
	h.wantNoTexts("farther groups start closed", "self.size > 0")
	h.click("Copy field path")
	if got := h.tt.Clipboard(); got != "spec.ports[].name" {
		t.Errorf("copied %q", got)
	}
	h.wantTexts("copied", "Copied")

	s, _ := detailOwn[crdSchemaBrowser](h.app.detail, "crd-schema-tab")
	s.filter = "status.phase"
	h.tt.Frame()
	h.wantTexts("the search", "1 matching field", "status.", "phase")

	s.version = "v1alpha1"
	h.tt.Frame()
	h.wantTexts("no schema", "Radar didn't receive a schema for this version. The YAML tab shows the object as returned.")
	if s.selected != "spec.ports[].name" {
		t.Logf("selection %q", s.selected)
	}
}
