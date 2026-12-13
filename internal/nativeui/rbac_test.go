package nativeui

import (
	"strings"
	"testing"
)

func TestPodAccessShowsItsAccountAndHighRisk(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.settle()
	h.app.setTab(tabAccess)
	h.settle()
	for _, want := range []string{"ServiceAccount default/default", "High-risk access: bound to cluster-admin: full access to the cluster", "* on *.*"} {
		if !h.tt.HasText(want) {
			t.Errorf("Access lacks %q; texts %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("Pod runs as this account") {
		t.Error("a Pod's own Access tab lists the Pods sharing its account")
	}
}

func rule(verbs, resources string) PolicyRule {
	return PolicyRule{Verbs: strings.Split(verbs, ","), APIGroups: []string{"*"}, Resources: strings.Split(resources, ",")}
}

func binding(kind, role string, rules ...PolicyRule) BindingRules {
	return BindingRules{Binding: RBACBindingRef{Kind: kind, Name: "b-" + role}, Role: RBACRoleRef{Kind: "ClusterRole", Name: role}, Rules: rules}
}

func TestBlastRadius(t *testing.T) {
	cases := []struct {
		name string
		b    BindingRules
		want string
	}{
		{"cluster-admin", binding("ClusterRoleBinding", "cluster-admin"), "bound to cluster-admin"},
		{"verb wildcard, cluster-wide", binding("ClusterRoleBinding", "x", rule("*", "deployments")), "every verb"},
		{"escalation", binding("RoleBinding", "x", rule("get,bind", "roles")), "escalation verbs: bind"},
		{"create pods, cluster-wide", binding("ClusterRoleBinding", "x", rule("create", "pods")), "create pods"},
		// view covers every CRD with a resource wildcard: it must not alarm.
		{"resource wildcard only", binding("ClusterRoleBinding", "view", rule("get,list,watch", "*")), ""},
		// A RoleBinding cannot reach outside its namespace.
		{"verb wildcard in a namespace", binding("RoleBinding", "admin", rule("*", "*")), ""},
		{"create pods in a namespace", binding("RoleBinding", "edit", rule("create", "pods")), ""},
	}
	for _, c := range cases {
		got := blastRadius(SubjectAccess{Direct: []BindingRules{c.b}})
		switch {
		case c.want == "" && len(got) > 0:
			t.Errorf("%s: flagged %q", c.name, got[0].Reason)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0].Reason, c.want)):
			t.Errorf("%s: got %+v, want %q", c.name, got, c.want)
		}
	}
}

func TestRuleText(t *testing.T) {
	r := PolicyRule{Verbs: []string{"get", "list"}, APIGroups: []string{"", "apps"}, Resources: []string{"pods"}, ResourceNames: []string{"a"}}
	if got := ruleText(r); got != "get, list on pods, pods.apps named a" {
		t.Errorf("got %q", got)
	}
	if got := ruleText(PolicyRule{Verbs: []string{"get"}, NonResourceURLs: []string{"/healthz"}}); got != "get on /healthz" {
		t.Errorf("got %q", got)
	}
}

func TestAccessTabFollowsTheGroup(t *testing.T) {
	if !hasAccess(KindItem{Kind: "Role", Group: rbacGroup}) || hasAccess(KindItem{Kind: "Role", Group: "example.com"}) {
		t.Error("the Access tab is decided by kind alone")
	}
}
