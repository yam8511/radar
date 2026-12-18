package nativeui

import (
	"strings"
	"testing"
)

var crdRawItem = KindItem{Kind: "CustomResourceDefinition", Resource: "customresourcedefinitions", Group: "apiextensions.k8s.io"}

func crdRawOpen(h *harness) {
	h.route("/api/resources/customresourcedefinitions/_/widgets.example.com", map[string]any{"resource": coreObj(h.t, `{
		"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"widgets.example.com","uid":"u1"},
		"spec":{"group":"example.com","scope":"Namespaced","names":{"kind":"Widget","plural":"widgets"},"versions":[
			{"name":"v1","served":true,"storage":true,"schema":{"openAPIV3Schema":{"type":"object","properties":{"spec":{"type":"object","properties":{"size":{"type":"integer","minimum":1}}}}}}},
			{"name":"v1alpha1","served":true,"storage":false}]}}`)})
	h.app.openDetail(crdRawItem, "", "widgets.example.com")
	h.settle()
	h.tt.Frame()
	h.settle()
}

func TestCRDSchemaRawShowsTheDeclaredSchema(t *testing.T) {
	h := newHarness(t)
	crdRawOpen(h)
	h.wantTexts("fields", "Fields", "Raw", "spec")
	h.wantNoTexts("fields", "The v1 schema exactly as the CRD declares it")
	h.click("Raw")
	h.settle()
	h.wantTexts("raw", "The v1 schema exactly as the CRD declares it")
	v, _ := coreLive[coreSchemaState](h.app.detail)
	if !strings.Contains(v.raw.text, "minimum: 1") || !strings.Contains(v.raw.text, "type: integer") {
		t.Errorf("raw schema %q", v.raw.text)
	}
	h.click("Fields")
	h.settle()
	h.wantNoTexts("back to fields", "The v1 schema exactly as the CRD declares it")
}

func TestCRDSchemaYAMLKeepsEveryKey(t *testing.T) {
	got := coreSchemaYAML(map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true})
	if got != "type: object\nx-kubernetes-preserve-unknown-fields: true\n" {
		t.Errorf("%q", got)
	}
}
