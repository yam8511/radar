package nativeui

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// The shapes /api/rbac/* returns: who a subject is bound to and what that
// grants, which bindings use a role, and the bindings in a namespace.

type RBACSubject struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type RBACRoleRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type RBACBindingRef struct {
	Kind      string      `json:"kind"`
	Namespace string      `json:"namespace"`
	Name      string      `json:"name"`
	RoleRef   RBACRoleRef `json:"roleRef"`
}

type PolicyRule struct {
	Verbs           []string `json:"verbs"`
	APIGroups       []string `json:"apiGroups"`
	Resources       []string `json:"resources"`
	ResourceNames   []string `json:"resourceNames"`
	NonResourceURLs []string `json:"nonResourceURLs"`
}

type BindingRules struct {
	Binding        RBACBindingRef `json:"binding"`
	Role           RBACRoleRef    `json:"role"`
	Rules          []PolicyRule   `json:"rules"`
	ScopeNamespace string         `json:"scopeNamespace"`
}

type SubjectAccess struct {
	Subject             RBACSubject    `json:"subject"`
	Direct              []BindingRules `json:"direct"`
	InheritedFromGroups []struct {
		GroupName string         `json:"groupName"`
		Bindings  []BindingRules `json:"bindings"`
	} `json:"inheritedFromGroups"`
	Flat       []PolicyRule `json:"flat"`
	Truncated  bool         `json:"truncated"`
	UsedByPods []struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
	} `json:"usedByPods"`
}

type BindingWithSubjects struct {
	Binding  RBACBindingRef `json:"binding"`
	Subjects []RBACSubject  `json:"subjects"`
}

type RoleUsage struct {
	Role     RBACRoleRef           `json:"role"`
	Bindings []BindingWithSubjects `json:"bindings"`
}

type NamespaceAccess struct {
	Namespace                           string                `json:"namespace"`
	RoleBindings                        []BindingWithSubjects `json:"roleBindings"`
	ClusterRoleBindingsWithLocalSubject []BindingWithSubjects `json:"clusterRoleBindingsWithLocalSubject"`
	ServiceAccountCount                 int                   `json:"serviceAccountCount"`
}

func (c *Client) SubjectAccess(ctx context.Context, kind, namespace, name string) (SubjectAccess, error) {
	var out SubjectAccess
	err := c.do(ctx, http.MethodGet, "/rbac/subject/"+url.PathEscape(kind)+"/"+url.PathEscape(namespace)+"/"+url.PathEscape(name), nil, &out)
	return out, err
}

// RoleUsage lists the bindings that reference a Role or, with namespace "",
// a ClusterRole.
func (c *Client) RoleUsage(ctx context.Context, kind, namespace, name string) (RoleUsage, error) {
	if namespace == "" {
		namespace = "_"
	}
	var out RoleUsage
	err := c.do(ctx, http.MethodGet, "/rbac/role/"+url.PathEscape(kind)+"/"+url.PathEscape(namespace)+"/"+url.PathEscape(name), nil, &out)
	return out, err
}

func (c *Client) NamespaceAccess(ctx context.Context, namespace string) (NamespaceAccess, error) {
	var out NamespaceAccess
	err := c.do(ctx, http.MethodGet, "/rbac/namespace/"+url.PathEscape(namespace), nil, &out)
	return out, err
}

const tabAccess = "access"

const rbacGroup = "rbac.authorization.k8s.io"

// hasAccess says whether an object of this kind has an Access tab: who it
// can act as, who uses it, or what is bound in it.
func hasAccess(item KindItem) bool {
	switch item.Kind {
	case "ServiceAccount", "Pod", "Namespace":
		return item.Group == ""
	case "Role", "ClusterRole":
		return item.Group == rbacGroup
	}
	return false
}

// accessView is what the Access tab read.
type accessView struct {
	subject   *SubjectAccess
	role      *RoleUsage
	namespace *NamespaceAccess
	account   string // the ServiceAccount a Pod runs as
	err       error
	loaded    bool
	gen       int
}

// loadAccess reads what the Access tab shows. It needs the object read
// first, because a Pod names its account in its spec. A reload keeps what is
// shown until the new answer comes.
func (a *App) loadAccess() {
	d := a.detail
	if d == nil || !d.loaded || d.err != nil {
		return
	}
	if d.access == nil {
		d.access = &accessView{}
	}
	v := d.access
	v.gen++
	gen := v.gen
	item, ns, name := d.item, d.namespace, d.name
	account := ""
	if item.Kind == "Pod" {
		account = podServiceAccount(d.read.Resource)
	}
	go func() {
		ctx := context.Background()
		next := accessView{account: account, loaded: true, gen: gen}
		switch item.Kind {
		case "ServiceAccount", "Pod":
			sa := name
			if account != "" {
				sa = account
			}
			s, err := a.client.SubjectAccess(ctx, "ServiceAccount", ns, sa)
			next.subject, next.err = &s, err
		case "Role", "ClusterRole":
			r, err := a.client.RoleUsage(ctx, item.Kind, ns, name)
			next.role, next.err = &r, err
		case "Namespace":
			n, err := a.client.NamespaceAccess(ctx, name)
			next.namespace, next.err = &n, err
		}
		a.post(func() {
			if d.access == v && v.gen == gen {
				*v = next
			}
		})
	}()
}

// podServiceAccount is the account a Pod runs as; Kubernetes sets "default"
// when the spec names none.
func podServiceAccount(pod map[string]any) string {
	if sa := str(pod, "spec", "serviceAccountName"); sa != "" {
		return sa
	}
	return "default"
}

// Risk is why a binding makes the subject's compromise a cluster takeover.
type Risk struct {
	Binding BindingRules
	Reason  string
}

var escalationVerbs = []string{"escalate", "bind", "impersonate"}

// blastRadius finds the bindings that make a subject god-mode, with the same
// rules as the web UI's detectBlastRadius: cluster-admin; a verb wildcard or
// cluster-wide create pods granted by a ClusterRoleBinding; or an escalation
// verb. A wildcard over resources alone deliberately does not count: the
// built-in view role covers every CRD that way, so it would fire for nearly
// every account and teach people to ignore it. Nor does a verb wildcard from
// a RoleBinding, which cannot reach outside its namespace.
func blastRadius(s SubjectAccess) []Risk {
	all := slices.Clone(s.Direct)
	for _, g := range s.InheritedFromGroups {
		all = append(all, g.Bindings...)
	}
	var out []Risk
	seen := map[string]bool{}
	add := func(b BindingRules, reason string) {
		key := b.Binding.Kind + "/" + b.Binding.Namespace + "/" + b.Binding.Name
		if !seen[key] {
			seen[key] = true
			out = append(out, Risk{b, reason})
		}
	}
	for _, b := range all {
		if b.Role.Kind == "ClusterRole" && b.Role.Name == "cluster-admin" {
			add(b, "bound to cluster-admin: full access to the cluster")
			continue
		}
		clusterWide := b.Binding.Kind == "ClusterRoleBinding"
		for _, r := range b.Rules {
			if clusterWide && slices.Contains(r.Verbs, "*") {
				add(b, "grants every verb (*) across the cluster")
				break
			}
			var esc []string
			for _, v := range r.Verbs {
				if slices.Contains(escalationVerbs, v) {
					esc = append(esc, v)
				}
			}
			if len(esc) > 0 {
				add(b, "grants privilege-escalation verbs: "+strings.Join(esc, ", "))
				break
			}
			if clusterWide && slices.Contains(r.Verbs, "create") && slices.Contains(r.Resources, "pods") {
				add(b, "grants create pods across the cluster, a known way to move laterally")
				break
			}
		}
	}
	return out
}

// ruleText reads a rule as one line: verbs on what.
func ruleText(r PolicyRule) string {
	verbs := strings.Join(r.Verbs, ", ")
	if len(r.NonResourceURLs) > 0 {
		return verbs + " on " + strings.Join(r.NonResourceURLs, ", ")
	}
	var res []string
	for _, g := range orAll(r.APIGroups) {
		for _, x := range orAll(r.Resources) {
			if g == "" {
				res = append(res, x)
			} else {
				res = append(res, x+"."+g)
			}
		}
	}
	out := verbs + " on " + strings.Join(res, ", ")
	if len(r.ResourceNames) > 0 {
		out += " named " + strings.Join(r.ResourceNames, ", ")
	}
	return out
}

func orAll(s []string) []string {
	if len(s) == 0 {
		return []string{"*"}
	}
	return s
}
