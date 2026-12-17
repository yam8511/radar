package nativeui

import (
	"strings"
	"testing"
)

func sealedObject(status, message string) map[string]any {
	return map[string]any{"kind": "SealedSecret", "metadata": map[string]any{"name": "db", "namespace": "shop"},
		"spec":   map[string]any{"encryptedData": map[string]any{"password": "AgBcipher", "user": "AgBother"}},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Synced", "status": status, "message": message}}}}
}

// A command that reaches another controller would seal for the wrong key, so
// it is given only when the one that serves the namespace is known.
func TestSealedSecretReseal(t *testing.T) {
	known := &sealedController{ControllerState: "ok"}
	known.Controller = &struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Ready     bool   `json:"ready"`
	}{"kube-system", "sealed", true}
	for _, x := range []struct {
		name          string
		obj           map[string]any
		ctl           *sealedController
		hint, command string
	}{
		{"synced", sealedObject("True", ""), known, "", ""},
		{"a Secret in the way", sealedObject("False", `Resource "db" already exists and is not managed by SealedSecret`), known, "", ""},
		{"known controller", sealedObject("False", "no key could decrypt secret"), known, "this controller no longer holds", "kubeseal --controller-namespace kube-system --controller-name sealed --fetch-cert"},
		{"denied, at kubeseal's default", sealedObject("False", "x"), &sealedController{ControllerState: "denied", AtKubesealDefault: true}, "this controller", "kubeseal --fetch-cert"},
		{"denied elsewhere", sealedObject("False", "x"), &sealedController{ControllerState: "denied"}, "serves this namespace", ""},
		{"not read", sealedObject("False", "x"), nil, "serves this namespace", ""},
	} {
		lines, command := sealedReseal(x.obj, x.ctl)
		if command != x.command || (x.hint == "") != (len(lines) == 0) || !strings.Contains(strings.Join(lines, ""), x.hint) {
			t.Errorf("%s: %q %q", x.name, lines, command)
		}
	}
}

func TestSealedSecretPage(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/sealedsecrets/shop/db", map[string]any{"resource": sealedObject("True", "")})
	h.route("/api/sealedsecrets/controller", map[string]any{
		"controllerState": "ok", "controller": map[string]any{"namespace": "kube-system", "name": "sealed", "ready": true},
		"keysState": "ok", "keyOrder": "newest", "counts": map[string]any{"total": 5, "synced": 3, "notSynced": 1, "partial": true},
		"keys": []any{map[string]any{"name": "key-b", "notBefore": "2026-11-01T00:00:00Z", "notAfter": "2036-11-01T00:00:00Z", "active": true},
			map[string]any{"name": "key-a", "notUsed": true}},
	})
	h.app.openDetail(KindItem{Resource: "sealedsecrets", Kind: "SealedSecret", Group: "bitnami.com", Version: "v1alpha1", CRD: true}, "shop", "db")
	h.settle()
	h.wantTexts("a sealed secret", "Encrypted Keys (2)", "password", "Controller and sealing keys", "key-b", "2036-11-01", "Seals new secrets", "Not used",
		"3 synced · 1 not synced · 1 without a Synced condition in namespaces you can list")
	h.wantNoTexts("the encrypted values", "AgBcipher")
}
