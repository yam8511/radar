package nativeui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

var certManagerKinds = map[string]kindView{
	"cert-manager.io/certificates":        {status: certStatus, cells: certCells, sections: certSections},
	"cert-manager.io/certificaterequests": {status: certRequestStatus, cells: certRequestCells, sections: certRequestSections},
	"cert-manager.io/issuers":             {status: issuerStatus, cells: issuerCells, sections: issuerSections},
	"cert-manager.io/clusterissuers":      {status: issuerStatus, cells: issuerCells, sections: issuerSections},
	"acme.cert-manager.io/orders":         {status: acmeState, cells: orderCells, sections: orderSections},
	"acme.cert-manager.io/challenges":     {status: acmeState, cells: challengeCells, sections: challengeSections},
}

func certStatus(obj map[string]any) (string, Tone) {
	switch condition(obj, "Ready") {
	case "True":
		return "Ready", ToneHealthy
	case "False":
		return "Not Ready", ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

// certDays is whole days until the certificate ends, rounded down.
func certDays(obj map[string]any, now time.Time) (int, bool) {
	end := stamp(obj, "status", "notAfter")
	if end.IsZero() {
		return 0, false
	}
	return int(math.Floor(end.Sub(now).Hours() / 24)), true
}

func firstOrMore(names []string) string {
	if len(names) <= 2 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s +%d", names[0], len(names)-1)
}

func certCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(certStatus(obj))
	names := texts(obj, "spec", "dnsNames")
	r.cells["domains"] = plainCell(firstOrMore(names)).tipped(strings.Join(names, ", "))
	r.cells["issuer"] = plainCell(str(obj, "spec", "issuerRef", "name"))
	days, ok := certDays(obj, now)
	switch {
	case !ok:
		r.cells["expires"] = plainCell("")
		return
	case days < 0:
		r.cells["expires"] = inked(fmt.Sprintf("Expired %dd ago", -days), inkBad)
	case days < 7:
		r.cells["expires"] = inked(fmt.Sprintf("%dd", days), inkBad)
	case days < 30:
		r.cells["expires"] = inked(fmt.Sprintf("%dd", days), inkWarn)
	default:
		r.cells["expires"] = inked(fmt.Sprintf("%dd", days), inkGood)
	}
	r.cells["expires"] = r.cells["expires"].sortNum(float64(days))
}

func certSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	ready := conditionOf(obj, "Ready")
	if str(ready, "status") == "False" {
		out = append(out, issueAlert(ToneUnhealthy, "Certificate Not Ready", reasonAnd(ready, "The certificate is not in a ready state.")))
	}
	end := str(obj, "status", "notAfter")
	days, dated := certDays(obj, now)
	left := Field{Label: "Not After", Value: dayText(end), Ink: true}
	if dated {
		switch {
		case days < 0:
			out = append(out, alertSection(ToneUnhealthy, "Certificate has expired", "Expired "+dayText(end)+". Renewal may be pending or failing."))
			left.Value += fmt.Sprintf(" (expired %dd ago)", -days)
		case days <= 7:
			out = append(out, alertSection(ToneUnhealthy, "Certificate expires in "+plural(days, "day", "days"), "Check that cert-manager is renewing this certificate."))
		case days <= 30:
			out = append(out, alertSection(ToneDegraded, "Certificate expires in "+plural(days, "day", "days"), "Renewal should happen automatically before expiry."))
		}
		if days >= 0 {
			left.Value += fmt.Sprintf(" (%dd remaining)", days)
		}
		left.Tone = cond(days <= 7, ToneUnhealthy, cond(days <= 30, ToneDegraded, ToneHealthy))
	}
	failed := n64(obj, "status", "failedIssuanceAttempts")
	lastFailed := str(obj, "status", "lastFailureTime")
	if failed > 0 {
		out = append(out, alertSection(ToneDegraded, plural(int(failed), "failed issuance attempt", "failed issuance attempts"),
			cond(lastFailed != "", "Last failure: "+dayText(lastFailed), "")))
	}

	info := factSection("Certificate Info",
		toned("Status", cond(str(ready, "status") == "True", "Ready", "Not Ready"), cond(str(ready, "status") == "True", ToneHealthy, ToneUnhealthy)),
		kv("CA Certificate", cond(dig(obj, "spec", "isCA") == true, "Yes", "")),
		refFact("Secret Name", "Secret", "", str(obj, "metadata", "namespace"), str(obj, "spec", "secretName")),
		kv("Revision", val(obj, "status", "revision")))
	if failed > 0 {
		info.Fields = append(info.Fields, kv("Failed Issuance Attempts", fmt.Sprint(failed)))
	}
	if lastFailed != "" {
		info.Fields = append(info.Fields, kv("Last Failure Time", dayText(lastFailed)))
	}

	validity := factSection("Validity",
		kv("Duration", str(obj, "spec", "duration")), kv("Renew Before", str(obj, "spec", "renewBefore")),
		kv("Not Before", dayText(str(obj, "status", "notBefore"))), left,
		kv("Renewal Time", dayText(str(obj, "status", "renewalTime"))))
	if from, to := stamp(obj, "status", "notBefore"), stamp(obj, "status", "notAfter"); !from.IsZero() && to.After(from) {
		pct := min(100, max(0, float64(now.Sub(from))/float64(to.Sub(from))*100))
		validity.Progress = &Progress{Pct: pct, Tone: cond(pct >= 90, ToneUnhealthy, cond(pct >= 70, ToneDegraded, ToneHealthy)),
			Left: dayText(str(obj, "status", "notBefore")), Right: dayText(end), Note: fmt.Sprintf("%.0f%% elapsed", pct)}
	}
	return append(out, info, validity,
		factSection("Private Key",
			kv("Algorithm", str(obj, "spec", "privateKey", "algorithm")), kv("Size", val(obj, "spec", "privateKey", "size")),
			kv("Encoding", str(obj, "spec", "privateKey", "encoding")), kv("Rotation Policy", str(obj, "spec", "privateKey", "rotationPolicy"))),
		Section{Title: "Domains", Tags: texts(obj, "spec", "dnsNames")},
		issuerRefSection(obj),
		Section{Title: "Usages", Tags: texts(obj, "spec", "usages")})
}

// reasonAnd reads a condition as "Reason: message", or as fallback without one.
func reasonAnd(c map[string]any, fallback string) string {
	text := firstNonEmpty(str(c, "message"), fallback)
	if r := str(c, "reason"); r != "" {
		return r + ": " + text
	}
	return text
}

func issuerRefSection(obj map[string]any) Section {
	kind := str(obj, "spec", "issuerRef", "kind")
	group := firstNonEmpty(str(obj, "spec", "issuerRef", "group"), "cert-manager.io")
	ns := cond(kind == "ClusterIssuer", "", str(obj, "metadata", "namespace"))
	return factSection("Issuer", kv("Kind", kind),
		refFact("Name", firstNonEmpty(kind, "Issuer"), group, ns, str(obj, "spec", "issuerRef", "name")),
		kv("Group", str(obj, "spec", "issuerRef", "group")))
}

func certRequestStatus(obj map[string]any) (string, Tone) {
	ready := conditionOf(obj, "Ready")
	switch {
	case condition(obj, "Denied") == "True":
		return "Denied", ToneUnhealthy
	case str(ready, "status") == "True":
		return "Issued", ToneHealthy
	case str(ready, "status") == "False":
		return firstNonEmpty(str(ready, "reason"), "Failed"), ToneUnhealthy
	case condition(obj, "Approved") == "True":
		return "Approved", ToneDegraded
	}
	return "Pending", ToneDegraded
}

func certRequestCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(certRequestStatus(obj))
	r.cells["issuer"] = plainCell(str(obj, "spec", "issuerRef", "name"))
	approved := condition(obj, "Approved")
	r.cells["approved"] = plainCell(cond(approved == "", "Pending", cond(approved == "True", "Yes", "No")))
}

func issuerStatus(obj map[string]any) (string, Tone) {
	ready := conditionOf(obj, "Ready")
	switch str(ready, "status") {
	case "True":
		return "Ready", ToneHealthy
	case "False":
		return firstNonEmpty(str(ready, "reason"), "Not Ready"), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func issuerType(obj map[string]any) string {
	for _, t := range [][2]string{{"acme", "ACME"}, {"ca", "CA"}, {"selfSigned", "SelfSigned"}, {"vault", "Vault"}, {"venafi", "Venafi"}} {
		if dig(obj, "spec", t[0]) != nil {
			return t[1]
		}
	}
	return "Unknown"
}

func issuerCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(issuerStatus(obj))
	r.cells["issuerType"] = plainCell(issuerType(obj))
}

func acmeState(obj map[string]any) (string, Tone) {
	state := str(obj, "status", "state")
	switch strings.ToLower(state) {
	case "valid":
		return "Valid", ToneHealthy
	case "ready":
		return "Ready", ToneHealthy
	case "pending":
		return "Pending", ToneDegraded
	case "processing":
		return "Processing", ToneDegraded
	case "invalid":
		return "Invalid", ToneUnhealthy
	case "expired":
		return "Expired", ToneUnhealthy
	case "errored":
		return "Errored", ToneUnhealthy
	}
	return firstNonEmpty(state, "Unknown"), ToneNeutral
}

func orderCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["state"] = badgeCell(acmeState(obj))
	names := texts(obj, "spec", "dnsNames")
	r.cells["domains"] = plainCell(firstOrMore(names)).tipped(strings.Join(names, ", "))
	r.cells["issuer"] = plainCell(str(obj, "spec", "issuerRef", "name"))
}

func challengeType(obj map[string]any) string {
	switch {
	case str(obj, "spec", "type") != "":
		return str(obj, "spec", "type")
	case dig(obj, "spec", "solver", "http01") != nil:
		return "HTTP-01"
	case dig(obj, "spec", "solver", "dns01") != nil:
		return "DNS-01"
	}
	return "Unknown"
}

func challengeCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["state"] = badgeCell(acmeState(obj))
	r.cells["challengeType"] = plainCell(challengeType(obj))
	r.cells["domain"] = plainCell(str(obj, "spec", "dnsName"))
	presented, known := dig(obj, "status", "presented").(bool)
	r.cells["presented"] = plainCell(cond(!known, "", cond(presented, "Yes", "No")))
}

func certRequestSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	ready, denied := conditionOf(obj, "Ready"), conditionOf(obj, "Denied")
	if str(ready, "status") == "False" {
		out = append(out, issueAlert(ToneUnhealthy, "Certificate Request Not Ready", reasonAnd(ready, "The certificate request is not in a ready state.")))
	}
	isDenied := str(denied, "status") == "True"
	if isDenied {
		out = append(out, alertSection(ToneUnhealthy, "Certificate request was denied", reasonAnd(denied, "The certificate request has been denied by the approver.")))
	}
	isReady := str(ready, "status") == "True"
	approved, tone := "Pending", ToneDegraded
	if condition(obj, "Approved") == "True" {
		approved, tone = "Yes", ToneHealthy
	} else if isDenied {
		approved, tone = "No", ToneUnhealthy
	}
	owner := ""
	for _, o := range list(obj, "metadata", "ownerReferences") {
		if str(o, "kind") == "Certificate" {
			owner = str(o, "name")
		}
	}
	return append(out,
		factSection("Status",
			toned("Ready", cond(isReady, "Ready", "Not Ready"), cond(isReady, ToneHealthy, ToneUnhealthy)),
			toned("Approved", approved, tone), kv("Reason", str(ready, "reason")),
			refFact("Owner Certificate", "Certificate", "cert-manager.io", str(obj, "metadata", "namespace"), owner)),
		issuerRefSection(obj),
		factSection("Request Details", kv("Duration", str(obj, "spec", "duration")),
			kv("Usages", strings.Join(texts(obj, "spec", "usages"), ", ")),
			kv("Has Certificate", cond(str(obj, "status", "certificate") != "", "Yes", "No"))))
}

func issuerSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	ready := conditionOf(obj, "Ready")
	if str(ready, "status") == "False" {
		out = append(out, alertSection(ToneUnhealthy, firstNonEmpty(str(obj, "kind"), "Issuer")+" Not Ready", reasonAnd(ready, "The issuer is not in a ready state.")))
	}
	isReady := str(ready, "status") == "True"
	// A ClusterIssuer's Secrets are in cert-manager's own namespace, which the
	// object does not name.
	ns := str(obj, "metadata", "namespace")
	secret := func(label string, path ...string) Field {
		if name := str(obj, path...); ns != "" {
			return refFact(label, "Secret", "", ns, name)
		} else {
			return kv(label, name)
		}
	}
	out = append(out, factSection("Status",
		toned("Ready", cond(isReady, "Ready", "Not Ready"), cond(isReady, ToneHealthy, ToneUnhealthy)), kv("Issuer Type", issuerType(obj))))
	if dig(obj, "spec", "acme") != nil {
		out = append(out, factSection("ACME", kv("Server", str(obj, "spec", "acme", "server")), kv("Email", str(obj, "spec", "acme", "email")),
			secret("Private Key Secret", "spec", "acme", "privateKeySecretRef", "name"),
			kv("Registered Email", str(obj, "status", "acme", "lastRegisteredEmail")), kv("Account URI", str(obj, "status", "acme", "uri"))))
	}
	if solvers := list(obj, "spec", "acme", "solvers"); len(solvers) > 0 {
		s := Section{Title: fmt.Sprintf("Solvers (%d)", len(solvers))}
		for _, v := range solvers {
			kind, detail := solverType(v)
			card := Card{Title: kind, Sub: detail}
			if names := texts(v, "selector", "dnsNames"); len(names) > 0 {
				card.Fields = append(card.Fields, kv("DNS Names", strings.Join(names, ", ")))
			}
			if zones := texts(v, "selector", "dnsZones"); len(zones) > 0 {
				card.Fields = append(card.Fields, kv("DNS Zones", strings.Join(zones, ", ")))
			}
			s.Cards = append(s.Cards, card)
		}
		out = append(out, s)
	}
	if dig(obj, "spec", "ca") != nil {
		out = append(out, factSection("CA", secret("Secret Name", "spec", "ca", "secretName")))
	}
	if dig(obj, "spec", "vault") != nil {
		auth, _ := dig(obj, "spec", "vault", "auth").(map[string]any)
		method := "Unknown"
		for _, m := range [][2]string{{"tokenSecretRef", "Token"}, {"appRole", "AppRole"}, {"kubernetes", "Kubernetes"}} {
			if auth[m[0]] != nil {
				method = m[1]
				break
			}
		}
		out = append(out, factSection("Vault Configuration",
			kv("Server", str(obj, "spec", "vault", "server")), kv("Path", str(obj, "spec", "vault", "path")), kv("Auth Method", method),
			kv("AppRole Role ID", str(auth, "appRole", "roleId")), secret("AppRole Secret Ref", "spec", "vault", "auth", "appRole", "secretRef", "name"),
			secret("Token Secret Ref", "spec", "vault", "auth", "tokenSecretRef", "name"), kv("K8s Auth Role", str(auth, "kubernetes", "role")),
			secret("K8s Secret Ref", "spec", "vault", "auth", "kubernetes", "secretRef", "name"),
			kv("Custom CA", cond(str(obj, "spec", "vault", "caBundle") != "", "Yes", "No")), kv("Vault Namespace", str(obj, "spec", "vault", "namespace"))))
	}
	if dig(obj, "spec", "venafi") != nil {
		platform := "-"
		if dig(obj, "spec", "venafi", "cloud") != nil {
			platform = "Cloud"
		} else if dig(obj, "spec", "venafi", "tpp") != nil {
			platform = "TPP"
		}
		out = append(out, factSection("Venafi Configuration", kv("Zone", str(obj, "spec", "venafi", "zone")), kv("Platform", platform),
			kv("Cloud URL", str(obj, "spec", "venafi", "cloud", "url")), kv("TPP URL", str(obj, "spec", "venafi", "tpp", "url"))))
	}
	return out
}

func solverType(solver map[string]any) (kind, detail string) {
	if dig(solver, "http01") != nil {
		if class := firstNonEmpty(str(solver, "http01", "ingress", "class"), str(solver, "http01", "ingress", "ingressClassName")); class != "" {
			return "HTTP-01", "Ingress class: " + class
		}
		return "HTTP-01", "Ingress solver"
	}
	dns, ok := dig(solver, "dns01").(map[string]any)
	if !ok {
		return "Unknown", ""
	}
	switch {
	case dns["cloudDNS"] != nil:
		return "DNS-01", "Cloud DNS (project: " + str(dns, "cloudDNS", "project") + ")"
	case dns["route53"] != nil:
		return "DNS-01", "Route 53 (region: " + firstNonEmpty(str(dns, "route53", "region"), "default") + ")"
	case dns["webhook"] != nil:
		return "DNS-01", "Webhook (" + firstNonEmpty(str(dns, "webhook", "groupName"), "custom") + ")"
	}
	for _, p := range [][2]string{{"cloudflare", "Cloudflare"}, {"digitalocean", "DigitalOcean"}, {"azureDNS", "Azure DNS"}, {"akamai", "Akamai"}, {"rfc2136", "RFC2136"}} {
		if dns[p[0]] != nil {
			return "DNS-01", p[1]
		}
	}
	return "DNS-01", "Provider: " + strings.Join(slices.Sorted(maps.Keys(dns)), ", ")
}

// acmeAlert is the problem of an Order or a Challenge that ended badly.
func acmeAlert(obj map[string]any, kind string) []Section {
	if text, tone := acmeState(obj); tone == ToneUnhealthy {
		return []Section{alertSection(tone, kind+" "+text, str(obj, "status", "reason"))}
	}
	return nil
}

func orderSections(obj map[string]any, _ time.Time) []Section {
	text, tone := acmeState(obj)
	out := append(acmeAlert(obj, "Order"),
		factSection("Status", toned("State", text, tone), kv("ACME URL", str(obj, "status", "url"))),
		Section{Title: "Domains", Tags: texts(obj, "spec", "dnsNames")})
	if str(obj, "spec", "issuerRef", "name") != "" {
		out = append(out, issuerRefSection(obj))
	}
	if auths := list(obj, "status", "authorizations"); len(auths) > 0 {
		s := Section{Title: fmt.Sprintf("Authorizations (%d)", len(auths))}
		for i, v := range auths {
			s.Lines = append(s.Lines, firstNonEmpty(str(v, "url"), fmt.Sprintf("Authorization %d", i+1)))
		}
		out = append(out, s)
	}
	return out
}

func challengeSections(obj map[string]any, _ time.Time) []Section {
	text, tone := acmeState(obj)
	presented, known := dig(obj, "status", "presented").(bool)
	out := append(acmeAlert(obj, "Challenge"), factSection("Status",
		toned("State", text, tone), kv("Reason", cond(tone == ToneUnhealthy, "", str(obj, "status", "reason"))),
		kv("Type", challengeType(obj)+cond(dig(obj, "spec", "wildcard") == true, " (Wildcard)", "")),
		kv("Presented", cond(!known, "-", cond(presented, "Yes", "No"))), kv("Domain", str(obj, "spec", "dnsName"))))
	if dig(obj, "spec", "issuerRef") != nil {
		out = append(out, issuerRefSection(obj))
	}
	token := str(obj, "spec", "token")
	if len(token) > 32 {
		token = token[:32] + "..."
	}
	out = append(out, factSection("ACME", kv("Challenge URL", str(obj, "spec", "url")), kv("Token", token)))
	if solver, _ := dig(obj, "spec", "solver").(map[string]any); solver != nil {
		if kind, detail := solverType(solver); kind != "Unknown" {
			out = append(out, factSection("Solver", kv("Type", kind), kv("Detail", detail)))
		}
	}
	return out
}
