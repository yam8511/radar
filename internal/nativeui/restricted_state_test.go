package nativeui

import (
	"net/http"
	"strings"
	"testing"
)

func TestRestrictionRule(t *testing.T) {
	cases := []struct {
		name   string
		in     listAccess
		reason string
		shown  bool
	}{
		{"a 403 on the list", listAccess{status: 403, failed: true}, "", true},
		{"a 403 asking for sign-in is not RBAC", listAccess{status: 403, tokenAsk: true, failed: true}, "", false},
		{"counts deny a cluster-scoped kind answered with []", listAccess{answered: true, forbidden: true, reason: restrictRBAC}, restrictRBAC, true},
		{"Radar itself cannot read it", listAccess{answered: true, forbidden: true, reason: restrictUnavailable}, restrictUnavailable, true},
		{"rows beat a stale counts entry", listAccess{answered: true, hasRows: true, forbidden: true}, "", false},
		{"a failed read beats the counts entry", listAccess{failed: true, status: 504, forbidden: true}, "", false},
		{"Secrets off by policy, no live read", listAccess{coreSecret: true, collection: "disabled-by-policy", answered: true}, restrictSecretsPolicy, true},
		{"Secrets off by policy with rows read before", listAccess{coreSecret: true, collection: "disabled-by-policy", hasRows: true, answered: true}, "", false},
		{"Secrets read live: an empty answer is the caller's", listAccess{coreSecret: true, collection: "disabled-by-policy", liveRead: true, answered: true, forbidden: true}, "", false},
		{"Secrets read live, refused", listAccess{coreSecret: true, collection: "disabled-by-policy", liveRead: true, status: 403, failed: true}, restrictRBAC, true},
		{"Secrets read live, not collected for this caller", listAccess{coreSecret: true, collection: "disabled-by-policy", liveRead: true, code: "radar_kind_not_collected", failed: true}, restrictSecretsPolicy, true},
		{"Secrets under manual access, none granted", listAccess{coreSecret: true, collection: "manual", answered: true, forbidden: true, reason: restrictUnavailable}, restrictSecretsManual, true},
		{"the coverage says Secrets are not collected", listAccess{coreSecret: true, answered: true, notTaken: true}, restrictSecretsPolicy, true},
	}
	for _, c := range cases {
		reason, shown := c.in.restriction()
		if reason != c.reason || shown != c.shown {
			t.Errorf("%s: got %q %v, want %q %v", c.name, reason, shown, c.reason, c.shown)
		}
	}
}

func TestRBACRequestNamesThePlural(t *testing.T) {
	got := rbacRequest("rbac.authorization.k8s.io", "clusterroles")
	for _, want := range []string{"  name: radar-read-clusterroles", `  - apiGroups: ["rbac.authorization.k8s.io"]`, `    resources: ["clusterroles"]`, `    verbs: ["get", "list", "watch"]`, "kind: ClusterRoleBinding", "    name: <your-identity>"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	got = rbacRequest("gateway.networking.k8s.io", "HTTPRoute")
	if !strings.Contains(got, `resources: ["<resource>"]`) || !strings.Contains(got, "name: radar-read-access") {
		t.Errorf("a Kind in place of the plural:\n%s", got)
	}
	if !strings.Contains(rbacRequest("", "pods"), `apiGroups: [""]`) {
		t.Error("the core group")
	}
}

func TestListShowsTheAccessScreen(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resource-counts", map[string]any{"counts": map[string]int{}, "forbidden": []string{"Pod", "rbac.authorization.k8s.io/ClusterRole"},
		"reasons": map[string]string{"Pod": restrictRBAC, "rbac.authorization.k8s.io/ClusterRole": restrictUnavailable}})
	h.app.loadCounts()
	h.settle()

	h.route("/api/resources/configmaps", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"configmaps is forbidden"}`))
	})
	h.app.setKind("configmaps")
	h.settle()
	h.wantTexts("the access screen", "You don't have access to ConfigMap", "Your Kubernetes RBAC doesn't allow listing ConfigMap resources in this cluster. This isn't an empty cluster — Radar is hiding what your identity can't read.", "How to get access")
	h.wantNoTexts("before unfolding", "ClusterRole + ClusterRoleBinding", "Could not list configmaps")
	h.click("How to get access")
	h.wantTexts("the grant", "Apply this, or send it to whoever administers your cluster, to grant your identity read access.", "ClusterRole + ClusterRoleBinding", "Copy")
	if !strings.Contains(h.allText(), `resources: ["configmaps"]`) {
		t.Errorf("the snippet:\n%s", h.allText())
	}
	h.click("Copy")
	h.wantTexts("after copying", "Copied")

	h.list("clusterroles.rbac.authorization.k8s.io")
	h.wantTexts("Radar cannot read it", "ClusterRole isn't available here")
	h.wantNoTexts("no grant for an unavailable kind", "How to get access")

	h.app.setKind("pods")
	h.settle()
	h.route("/api/resources/pods", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"pods is forbidden"}`))
	})
	h.app.reloadList()
	h.settle()
	h.wantTexts("a refusal over rows read before", "You don't have access to Pod")
	h.wantNoTexts("the stale rows", "api-1", "Could not refresh pods: pods is forbidden")
}
