package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/pkg/csr"
)

const (
	coreRBACGroup = "rbac.authorization.k8s.io"
	coreCSRKey    = "certificates.k8s.io/certificatesigningrequests"
)

var coreAccessKinds = map[string]kindView{
	"/serviceaccounts":              {sections: coreServiceAccountSections, live: coreGrantLive, liveFirst: true},
	coreRBACGroup + "/roles":        {sections: coreRoleSections},
	coreRBACGroup + "/clusterroles": {sections: coreRoleSections},
	coreRBACGroup + "/rolebindings": {sections: coreBindingSections, live: coreBindingLive},
	coreRBACGroup + "/clusterrolebindings": {live: coreBindingLive, sections: func(obj map[string]any, now time.Time) []Section {
		return append([]Section{alertSection(ToneNeutral, "Cluster-wide", "ClusterRoleBinding grants permissions across all namespaces.")}, coreBindingSections(obj, now)...)
	}},
}

func coreServiceAccountSections(obj map[string]any, _ time.Time) []Section {
	notes, ns := strMap(obj, "metadata", "annotations"), coreNS(obj)
	automount := dig(obj, "automountServiceAccountToken") != false
	out := []Section{
		factSection("Configuration", inkFact("Automount Token", coreYesNo(automount), cond(automount, ToneDegraded, ToneHealthy))),
		factSection("Workload Identity", kv("GCP Service Account", notes["iam.gke.io/gcp-service-account"]),
			kv("AWS Role ARN", notes["eks.amazonaws.com/role-arn"]), kv("Azure Client ID", notes["azure.workload.identity/client-id"])),
	}
	for _, l := range [][2]string{{"Secrets", "secrets"}, {"Image Pull Secrets", "imagePullSecrets"}} {
		s := Section{}
		for _, ref := range list(obj, l[1]) {
			f := refFact("Secret", "Secret", "", ns, str(ref, "name"))
			// Only a Secret of this namespace can be followed.
			if other := str(ref, "namespace"); other != "" && other != ns || str(ref, "kind") != "" && str(ref, "kind") != "Secret" {
				f.Ref = nil
			}
			s.Fields = append(s.Fields, f)
		}
		s.Fields = nonEmpty(s.Fields...)
		s.Title = coreCount(l[0], len(s.Fields))
		out = append(out, s)
	}
	return out
}

func coreRoleSections(obj map[string]any, _ time.Time) []Section {
	rules := list(obj, "rules")
	var out []Section
	if slices.ContainsFunc(rules, func(r map[string]any) bool {
		return slices.Contains(texts(r, "verbs"), "*") || slices.Contains(texts(r, "apiGroups"), "*") || slices.Contains(texts(r, "resources"), "*")
	}) {
		out = append(out, alertSection(ToneDegraded, "Wildcard Permissions",
			"This role grants wildcard (*) permissions. Review the rules to ensure this level of access is intended."))
	}
	over := factSection("Overview", kv("Rules", fmt.Sprint(len(rules))))
	aggregate := coreMapAt(obj, "aggregationRule")
	if aggregate != nil {
		over.Fields = append(over.Fields, kv("Type", "Aggregated ClusterRole"))
		over.Note = "This ClusterRole is automatically aggregated from other ClusterRoles matching the specified label selectors."
	}
	rs := Section{Title: coreCount("Rules", len(rules)), Note: cond(len(rules) == 0, "No rules defined", "")}
	for _, r := range rules {
		groups := texts(r, "apiGroups")
		for i, g := range groups {
			groups[i] = firstNonEmpty(g, "core")
		}
		join := func(key string) string { return strings.Join(texts(r, key), ", ") }
		rs.Cards = append(rs.Cards, Card{Fields: nonEmpty(kv("API Groups", strings.Join(groups, ", ")), kv("Resources", join("resources")),
			kv("Verbs", join("verbs")), kv("Resource Names", join("resourceNames")), kv("Non-Resource URLs", join("nonResourceURLs")))})
	}
	agg := Section{Title: "Aggregation Rule"}
	for _, sel := range list(aggregate, "clusterRoleSelectors") {
		x := Card{Title: "Match Labels", Tags: coreSelector(sel)}
		if len(x.Tags) == 0 {
			x.Lines = []string{"No labels specified"}
		}
		agg.Cards = append(agg.Cards, x)
	}
	return append(out, over, rs, agg)
}

// coreWideGroups are the groups that reach past any named subject.
var coreWideGroups = map[string]string{
	"system:authenticated":   "every authenticated entity in the cluster, including external OIDC users",
	"system:unauthenticated": "every unauthenticated (anonymous) request",
	"system:masters":         "the system:masters super-user group, which bypasses authorization",
}

func coreBindingSections(obj map[string]any, _ time.Time) []Section {
	subjects, kind, name := list(obj, "subjects"), str(obj, "roleRef", "kind"), str(obj, "roleRef", "name")
	var out []Section
	if len(subjects) == 0 {
		out = append(out, alertSection(ToneDegraded, "No Subjects", "This binding has no subjects — it has no effect until subjects are added."))
	}
	ss := Section{Title: coreCount("Subjects", len(subjects))}
	warned := false
	for _, s := range subjects {
		who, what := str(s, "name"), str(s, "kind")
		x := Card{Title: who, Sub: what, Fields: []Field{kv("Namespace", "-")}}
		if what == "ServiceAccount" {
			ns := firstNonEmpty(str(s, "namespace"), "default")
			x.Ref = &Ref{Kind: "ServiceAccount", Namespace: ns, Name: who}
			x.Fields = []Field{kv("Namespace", ns)}
		}
		if reach := coreWideGroups[who]; what == "Group" && reach != "" {
			x.Badge, x.Tone = "wide", ToneDegraded
			if !warned {
				warned = true
				out = append(out, alertSection(ToneDegraded, "Wide grant: "+who, "This binding grants "+firstNonEmpty(kind, "a role")+
					cond(name != "", " \""+name+"\"", "")+" to "+reach+"."))
			}
		}
		ss.Cards = append(ss.Cards, x)
	}
	role := refFact("Name", kind, coreRBACGroup, cond(kind == "ClusterRole", "", coreNS(obj)), name)
	return append(out, factSection("Role Reference", kv("Kind", kind), role, kv("API Group", str(obj, "roleRef", "apiGroup"))), ss)
}

type coreRoleState struct {
	role  loaded[ResourceRead]
	asked string
}

// coreBindingLive reads the role a binding names: what it grants is not in
// the binding.
func coreBindingLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	kind, name := str(obj, "roleRef", "kind"), str(obj, "roleRef", "name")
	if name == "" {
		return
	}
	v, _ := coreLive[coreRoleState](d)
	if want := kind + "/" + name; v.asked != want {
		v.asked, v.role = want, loaded[ResourceRead]{gen: v.role.gen}
		plural, ns := "roles", d.namespace
		if kind == "ClusterRole" {
			plural, ns = "clusterroles", ""
		}
		load(a, &v.role, func(ctx context.Context) (ResourceRead, error) {
			return a.client.GetResource(ctx, plural, coreRBACGroup, ns, name)
		})
	}
	a.coreDraw(c, d, coreGranted(v.role, name))
}

func coreGranted(l loaded[ResourceRead], name string) Section {
	s := Section{Title: "Rules Granted"}
	switch {
	case coreForbidden(l.err):
		s.Note = fmt.Sprintf("Access denied reading referenced role %q.", name)
	case l.err != nil:
		s.Note = fmt.Sprintf("Could not resolve referenced role %q — it may not exist (orphan binding) or be unavailable.", name)
	case !l.ok:
		s.Note = "Loading rules…"
	}
	if !l.ok {
		return s
	}
	for _, r := range list(l.data.Resource, "rules") {
		s.Lines = append(s.Lines, ruleText(PolicyRule{Verbs: texts(r, "verbs"), APIGroups: texts(r, "apiGroups"), Resources: texts(r, "resources"),
			ResourceNames: texts(r, "resourceNames"), NonResourceURLs: texts(r, "nonResourceURLs")}))
	}
	if len(s.Lines) == 0 {
		s.Note = "The referenced role has no rules."
	}
	return s
}

// --- CertificateSigningRequest ---

var coreCSRKinds = map[string]kindView{
	coreCSRKey: {status: coreCSRStatus, sections: coreCSRSections, cells: func(obj map[string]any, r *Row, now time.Time) {
		st := csr.StatusOf(obj)
		tip := ""
		if st.Condition != nil {
			tip = firstNonEmpty(st.Condition.Message, st.Condition.Reason)
		}
		r.cells[colStatus] = badgeCell(st.State.Label(), levelTone(st.Level(obj, now))).tipped(tip)
		r.cells["signerName"] = plainCell(str(obj, "spec", "signerName"))
		r.cells["username"] = plainCell(str(obj, "spec", "username"))
	}},
}

// crdColumns is generated from the CRDs the web UI has columns for, and leaves
// this built-in kind out.
func init() {
	crdColumns[coreCSRKey] = []listColumn{
		col(colStatus, "Status", 176, "Approval alone is not issuance: a request is Issued only once it is Approved and the signer has returned a certificate. Denied and Failed are final."),
		col("signerName", "Signer", 288),
		col("username", "Requester", 256, "The account that created the request, as the API server recorded it. Not the identity requested in the certificate."),
	}
}

func coreCSRStatus(obj map[string]any) (string, Tone) {
	st := csr.StatusOf(obj)
	return st.State.Label(), levelTone(st.Level(obj, time.Now()))
}

func coreCSRSections(obj map[string]any, now time.Time) []Section {
	// The badge keeps only one condition; a request can be Approved and Failed.
	find := func(typ string) map[string]any {
		cd := conditionOf(obj, typ)
		return cond(str(cd, "status") == "True" || cd != nil && str(cd, "status") == "", cd, nil)
	}
	approved, denied, failed := find("Approved"), find("Denied"), find("Failed")
	d := csr.Describe(obj, now)
	returned := d.Certificate.Status != csr.DecodeAbsent
	signer := str(obj, "spec", "signerName")
	since := func(cd map[string]any) string {
		return coreAgo(firstNonEmpty(str(cd, "lastUpdateTime"), str(cd, "lastTransitionTime")), now, "")
	}
	var out []Section
	switch {
	case denied != nil:
		out = append(out, alertSection(ToneUnhealthy, "Denied", reasonAnd(denied, "An approver denied this request, so no certificate will be issued.")))
	case failed != nil:
		out = append(out, alertSection(ToneUnhealthy, "Signing failed", reasonAnd(failed, "The signer reported that it could not issue a certificate.")))
	case approved != nil && !returned:
		when := since(approved)
		out = append(out, alertSection(ToneDegraded, "Approved, not issued", "Approved"+cond(when != "", " "+when, "")+
			", but no certificate has been returned yet. Approval alone does not issue one; the signer "+cond(signer != "", signer+" ", "")+"has to sign it."))
	case approved == nil && returned:
		out = append(out, alertSection(ToneDegraded, "Certificate without approval", "status.certificate is set, but the request has no Approved condition, so it does not count as issued."))
	case approved == nil:
		out = append(out, alertSection(ToneNeutral, "Pending approval", "No approver has approved or denied this request yet. Nothing is issued before it is approved."))
	}
	duration := "Signer default"
	if n, ok := num(obj, "spec", "expirationSeconds"); ok {
		duration = longSpan(time.Duration(n) * time.Second)
	}
	decision := func(label string, cd map[string]any) Field {
		if cd == nil {
			return Field{Label: label}
		}
		return kv(label, strings.Join(nonEmptyTexts(str(cd, "reason"), firstNonEmpty(since(cd), "time not recorded")), " · "))
	}
	out = append(out, factSection("Request", kv("Signer", firstNonEmpty(signer, "Not set")),
		kv("Usages", firstNonEmpty(strings.Join(texts(obj, "spec", "usages"), ", "), "None requested")), kv("Requested duration", duration),
		decision("Denied", denied), decision("Approved", approved), decision("Failed", failed)))

	var extra []string
	extras := coreMapAt(obj, "spec", "extra")
	for _, k := range sortedKeys(extras) {
		extra = append(extra, k+": "+strings.Join(texts(extras, k), ", "))
	}
	who := factSection("Requester", kv("Username", firstNonEmpty(str(obj, "spec", "username"), "Not recorded")), kv("UID", str(obj, "spec", "uid")),
		kv("Groups", strings.Join(texts(obj, "spec", "groups"), ", ")), kv("Extra", strings.Join(extra, "\n")))
	who.Note = "The account that created this request, as the API server recorded it."
	out = append(out, who)
	out = append(out, coreRequested509(d.Request)...)
	return append(out, coreReturned(d.Certificate, approved != nil && denied == nil && failed == nil)...)
}

func coreRequested509(r csr.Request) []Section {
	switch r.Status {
	case csr.DecodeAbsent:
		return []Section{alertSection(ToneDegraded, "No request data", "spec.request is empty, so there is no requested identity to show.")}
	case csr.DecodeInvalid:
		return []Section{alertSection(ToneUnhealthy, "The request could not be decoded", r.Error)}
	}
	var out []Section
	if r.SignatureError != "" {
		out = append(out, alertSection(ToneDegraded, "Signature does not verify", "The request is not signed by the key it contains: "+r.SignatureError))
	}
	sans := ""
	if len(r.DNSNames)+len(r.IPAddresses)+len(r.EmailAddresses)+len(r.URIs) == 0 || r.UnreadableSANs {
		sans = cond(r.UnreadableSANs, "Present, but of a type Radar can't read", "None requested")
	}
	s := factSection("Requested Identity", kv("Common name", firstNonEmpty(r.CommonName, "Empty")), kv("Organizations", strings.Join(r.Organizations, ", ")),
		Field{Label: "Subject", Value: firstNonEmpty(r.Subject, "Empty"), Mono: true}, kv("DNS names", strings.Join(r.DNSNames, ", ")),
		kv("IP addresses", strings.Join(r.IPAddresses, ", ")), kv("Email addresses", strings.Join(r.EmailAddresses, ", ")),
		kv("URIs", strings.Join(r.URIs, ", ")), kv("SANs", sans), kv("Public key", r.PublicKey), kv("Signature algorithm", r.SignatureAlgorithm))
	s.Note = "Decoded from the PKCS#10 request: what the requester asked for. It is not proof of what an approver authorized or what the signer issued."
	return append(out, s)
}

func coreReturned(cert csr.Certificate, issued bool) []Section {
	var out []Section
	switch cert.Status {
	case csr.DecodeInvalid:
		return []Section{alertSection(ToneUnhealthy, "The returned certificate could not be read",
			"status.certificate holds data, but none of it is a readable certificate.", cert.Problems...)}
	case csr.DecodePartial:
		out = append(out, alertSection(ToneDegraded, "Part of the returned certificate data could not be read", "", cert.Problems...))
	}
	for i, x := range cert.Certificates {
		title := cond(issued, "Issued Certificate", "Returned Certificate")
		if n := len(cert.Certificates); n > 1 {
			title += fmt.Sprintf(" %d of %d", i+1, n)
		}
		left, tone := fmt.Sprintf("%dd remaining", x.DaysLeft), ToneHealthy
		switch {
		case x.Expired:
			left, tone = fmt.Sprintf("expired %dd ago", max(x.DaysLeft, -x.DaysLeft)), ToneUnhealthy
		case x.DaysLeft <= 7:
			tone = ToneUnhealthy
		case x.DaysLeft <= 30:
			tone = ToneDegraded
		}
		out = append(out, factSection(title, kv("Subject (CN)", x.CertificateInfo.Subject), Field{Label: "Subject (DN)", Value: x.SubjectDN, Mono: true},
			kv("Email SANs", strings.Join(x.EmailAddresses, ", ")), kv("URI SANs", strings.Join(x.URIs, ", ")), kv("SANs", strings.Join(x.SANs, ", ")),
			kv("Issuer", x.Issuer+cond(x.SelfSigned, " (self-signed)", "")), kv("Key Type", x.KeyType), Field{Label: "Serial", Value: x.SerialNumber, Mono: true},
			kv("Not Before", dayText(x.NotBefore)), inkFact("Expires", dayText(x.NotAfter)+" ("+left+")", tone)))
	}
	return out
}

// grantIsDangerous is a binding a compromised account could act on: every
// verb, a verb that raises privileges, or cluster-admin. Read-only wildcards
// such as view's are not.
func grantIsDangerous(b BindingRules) bool {
	return b.Role.Kind == "ClusterRole" && b.Role.Name == "cluster-admin" || slices.ContainsFunc(b.Rules, func(r PolicyRule) bool {
		return slices.ContainsFunc(r.Verbs, func(v string) bool { return v == "*" || slices.Contains(escalationVerbs, v) })
	})
}

// coreGrantLive warns about the account's own bindings. Those it inherits
// from groups every account is in would raise it everywhere.
func coreGrantLive(a *App, c *ui.Context, p *palette, d *detailState) {
	if d.access == nil {
		a.loadAccess()
	}
	if d.access == nil || d.access.subject == nil || d.access.err != nil {
		return
	}
	if i := slices.IndexFunc(d.access.subject.Direct, grantIsDangerous); i >= 0 {
		role := d.access.subject.Direct[i].Role
		overviewAlert(c, p, &Alert{Tone: ToneDegraded, Title: "Permissive grant detected", Text: fmt.Sprintf("This ServiceAccount is bound to %s %q, which grants verb wildcards or privilege-escalation verbs. A compromise of this SA — leaked token, compromised Pod — would give an attacker broad cluster access.", role.Kind, role.Name)})
	}
}
