package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const esoGroup = "external-secrets.io"

var esoKinds = map[string]kindView{
	esoGroup + "/externalsecrets":        {status: esoSecretStatus, cells: esoSecretCells, sections: esoSecretSections},
	esoGroup + "/clusterexternalsecrets": {status: esoClusterStatus, cells: esoClusterCells, sections: esoClusterSections},
	esoGroup + "/secretstores":           {status: esoStoreStatus, cells: esoStoreCells, sections: esoStoreSections},
	esoGroup + "/clustersecretstores":    {status: esoStoreStatus, cells: esoStoreCells, sections: esoStoreSections},
}

// esoReady reads the Ready condition; yes and no are the words for it.
func esoReady(obj map[string]any, yes, no string) (string, Tone) {
	switch condition(obj, "Ready") {
	case "True":
		return yes, ToneHealthy
	case "False":
		return firstNonEmpty(str(conditionOf(obj, "Ready"), "reason"), no), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func esoNotReady(obj map[string]any, title, text string) []Section {
	if condition(obj, "Ready") != "False" {
		return nil
	}
	return []Section{issueAlert(ToneUnhealthy, title, firstNonEmpty(str(conditionOf(obj, "Ready"), "message"), text))}
}

// --- ExternalSecret ---

func esoSecretStatus(obj map[string]any) (string, Tone) { return esoReady(obj, "Synced", "Not Synced") }

func esoStoreOf(spec map[string]any) (name, kind string) {
	return str(spec, "secretStoreRef", "name"), firstNonEmpty(str(spec, "secretStoreRef", "kind"), "SecretStore")
}

func esoSecretCells(obj map[string]any, r *Row, now time.Time) {
	text, tone := esoSecretStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	spec, _ := obj["spec"].(map[string]any)
	store, kind := esoStoreOf(spec)
	r.cells["store"] = plainCell(store).tipped(cond(store != "", kind+"/"+store, ""))
	// The provider is a field of the store, and a row holds only its own object.
	r.cells["provider"] = plainCell("").tipped("The provider is set on the store: open " + kind + " " + firstNonEmpty(store, "-"))
	r.cells["refreshInterval"] = plainCell(str(spec, "refreshInterval"))
	r.cells["lastSync"] = plainCell("")
	if at := stamp(obj, "status", "refreshTime"); !at.IsZero() {
		r.cells["lastSync"] = plainCell(Age(at, now)).sortNum(float64(at.Unix()))
	}
}

func esoSecretSections(obj map[string]any, now time.Time) []Section {
	ns := str(obj, "metadata", "namespace")
	spec, _ := obj["spec"].(map[string]any)
	text, tone := esoSecretStatus(obj)
	target := firstNonEmpty(str(spec, "target", "name"), str(obj, "metadata", "name"))
	out := append(esoNotReady(obj, "ExternalSecret Not Synced", "The ExternalSecret is not in a synced state."),
		factSection("Sync Status", toned("Status", text, tone), kv("Last Sync", firstNonEmpty(whenText(str(obj, "status", "refreshTime"), now), "-")),
			kv("Refresh Interval", firstNonEmpty(str(spec, "refreshInterval"), "-")), refFact("Target Secret", "Secret", "", ns, target),
			kv("Synced Version", str(obj, "status", "syncedResourceVersion")), kv("Binding", str(obj, "status", "binding", "name"))))

	store, kind := esoStoreOf(spec)
	name := refFact("Store Name", kind, esoGroup, cond(kind == "ClusterSecretStore", "", ns), store)
	name.Value = firstNonEmpty(name.Value, "-")
	out = append(out, Section{Title: "Store Reference", Fields: []Field{name, kv("Store Kind", kind)}})

	if data := list(spec, "data"); len(data) > 0 {
		g := &Grid{Columns: []string{"Secret Key", "Remote Key", "Property"}}
		for _, x := range data {
			prop := firstNonEmpty(str(x, "remoteRef", "property"), "-")
			if v := str(x, "remoteRef", "version"); v != "" {
				prop += "  v" + v
			}
			g.Rows = append(g.Rows, []string{firstNonEmpty(str(x, "secretKey"), "-"), firstNonEmpty(str(x, "remoteRef", "key"), "-"), prop})
		}
		out = append(out, Section{Title: fmt.Sprintf("Secret Mappings (%d)", len(data)), Grid: g})
	}
	if from := list(spec, "dataFrom"); len(from) > 0 {
		s := Section{Title: fmt.Sprintf("Data Sources (%d)", len(from))}
		for _, x := range from {
			typ, details := esoSource(x)
			s.Cards = append(s.Cards, Card{Title: details, Badge: typ})
		}
		out = append(out, s)
	}
	template := func(field string) string {
		return strings.Join(pairs(strMap(spec, "target", "template", "metadata", field)), ", ")
	}
	return append(out, factSection("Target Configuration", kv("Target Name", firstNonEmpty(target, "-")),
		kv("Creation Policy", firstNonEmpty(str(spec, "target", "creationPolicy"), "Owner")),
		kv("Deletion Policy", firstNonEmpty(str(spec, "target", "deletionPolicy"), "Retain")),
		kv("Template Type", str(spec, "target", "template", "type")), kv("Engine Version", val(spec, "target", "template", "engineVersion")),
		kv("Template Labels", template("labels")), kv("Template Annotations", template("annotations"))))
}

func esoSource(x map[string]any) (typ, details string) {
	switch {
	case x["extract"] != nil:
		return "extract", str(x, "extract", "key")
	case x["find"] != nil:
		return "find", cond(dig(x, "find", "tags") != nil, "by tags", "by name")
	case x["sourceRef"] != nil:
		ref, _ := x["sourceRef"].(map[string]any)
		for _, k := range []string{"generatorRef", "storeRef"} {
			if inner, ok := ref[k].(map[string]any); ok {
				ref = inner
				break
			}
		}
		return "sourceRef", str(ref, "kind") + "/" + str(ref, "name")
	}
	return "unknown", ""
}

// --- ClusterExternalSecret ---

type esoFailed struct{ namespace, reason string }

func esoFailures(obj map[string]any) []esoFailed {
	raw, _ := dig(obj, "status", "failedNamespaces").([]any)
	var out []esoFailed
	for _, v := range raw {
		switch t := v.(type) {
		case string:
			out = append(out, esoFailed{namespace: t})
		case map[string]any:
			out = append(out, esoFailed{firstNonEmpty(str(t, "namespace"), str(t, "name")), firstNonEmpty(str(t, "reason"), str(t, "message"))})
		}
	}
	return out
}

func esoClusterStatus(obj map[string]any) (string, Tone) {
	if len(esoFailures(obj)) > 0 {
		return "Partial Failure", ToneUnhealthy
	}
	text, tone := esoReady(obj, "Ready", "Not Ready")
	if tone == ToneNeutral && condition(obj, "PartiallyReady") == "True" {
		return "Partial", ToneDegraded
	}
	return text, tone
}

func esoClusterCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := esoClusterStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	r.cells["namespaces"] = plainCell("").sortNum(0)
	if n := len(texts(obj, "status", "provisionedNamespaces")); n > 0 {
		r.cells["namespaces"] = numCell(int64(n))
	}
	failed := numCell(int64(len(esoFailures(obj))))
	failed.ink = cond(failed.num > 0, inkBad, inkDim)
	r.cells["failed"] = failed
}

func esoClusterSections(obj map[string]any, _ time.Time) []Section {
	provisioned, failed := texts(obj, "status", "provisionedNamespaces"), esoFailures(obj)
	text, tone := esoClusterStatus(obj)
	var out []Section
	overview := Section{Title: "Overview", Fields: []Field{toned("Status", text, tone), kv("Provisioned", plural(len(provisioned), "namespace", "namespaces"))}}
	if len(failed) > 0 {
		var items []string
		for _, f := range failed {
			items = append(items, f.namespace+cond(f.reason != "", ": "+f.reason, ""))
		}
		count := plural(len(failed), "namespace", "namespaces")
		out = append(out, alertSection(ToneUnhealthy, "Failed in "+count, "ExternalSecret provisioning failed in one or more namespaces.", items...))
		overview.Fields = append(overview.Fields, inkFact("Failed", count, ToneUnhealthy))
	}
	where := Section{Title: "Namespace Selection"}
	selector, _ := dig(obj, "spec", "namespaceSelector").(map[string]any)
	switch explicit := texts(obj, "spec", "namespaces"); {
	case len(explicit) > 0:
		where.Note, where.Tags = "Explicit Namespaces", explicit
	case selectorText(selector) != "":
		where.Note, where.Tags = "Label Selector", strings.Split(selectorText(selector), ", ")
	default:
		where.Note = "All namespaces (no selector)"
	}
	out = append(out, overview, where)
	if len(provisioned) > 0 {
		out = append(out, Section{Title: fmt.Sprintf("Provisioned Namespaces (%d)", len(provisioned)), Tags: provisioned})
	}
	if len(failed) > 0 {
		g := &Grid{Columns: []string{"Namespace", "Reason"}}
		for _, f := range failed {
			g.Rows = append(g.Rows, []string{f.namespace, firstNonEmpty(f.reason, "-")})
		}
		out = append(out, Section{Title: fmt.Sprintf("Failed Namespaces (%d)", len(failed)), Grid: g})
	}

	es, _ := dig(obj, "spec", "externalSecretSpec").(map[string]any)
	s := Section{Title: "ExternalSecret Spec", Fields: []Field{kv("Refresh Interval", firstNonEmpty(str(es, "refreshInterval"), "-"))}}
	if es["secretStoreRef"] != nil {
		store, kind := esoStoreOf(es)
		name := kv("Store Name", firstNonEmpty(store, "-"))
		// A SecretStore is another object in every namespace, so only the
		// cluster's has one to open.
		if kind == "ClusterSecretStore" && store != "" {
			name.Ref = &Ref{Kind: kind, Group: esoGroup, Name: store}
		}
		s.Fields = append(s.Fields, name, kv("Store Kind", kind))
	}
	count := func(key string) string {
		n := len(list(es, key))
		return cond(n > 0, fmt.Sprint(n), "-")
	}
	s.Fields = append(s.Fields, nonEmpty(kv("Data Mappings", count("data")), kv("Data Sources", count("dataFrom")),
		kv("Creation Policy", str(es, "target", "creationPolicy")), kv("Deletion Policy", str(es, "target", "deletionPolicy")))...)
	return append(out, s)
}

// --- SecretStore and ClusterSecretStore ---

// esoProviders are the names of spec.provider's fields, in the order they are
// looked for. Some left the API after v1beta1 and stay for clusters that still
// serve it.
var esoProviders = [][2]string{
	{"aws", "AWS"}, {"azurekv", "Azure Key Vault"}, {"gcpsm", "GCP Secret Manager"}, {"vault", "HashiCorp Vault"}, {"openBao", "OpenBao"},
	{"kubernetes", "Kubernetes"}, {"crd", "Kubernetes Resource"}, {"oracle", "Oracle Vault"}, {"ibm", "IBM Secrets Manager"},
	{"alibaba", "Alibaba Cloud KMS"}, {"ovh", "OVHcloud Secret Manager"}, {"volcengine", "Volcengine"}, {"cloudrusm", "Cloud.ru Secret Manager"},
	{"nebiusmysterybox", "Nebius Mysterybox"}, {"barbican", "OpenStack Barbican"}, {"yandexlockbox", "Yandex Lockbox"},
	{"yandexcertificatemanager", "Yandex Certificate Manager"}, {"doppler", "Doppler"}, {"onepassword", "1Password"}, {"onepasswordSDK", "1Password"},
	{"bitwardensecretsmanager", "Bitwarden Secrets Manager"}, {"senhasegura", "senhasegura"}, {"github", "GitHub"}, {"gitlab", "GitLab"},
	{"webhook", "Webhook"}, {"fake", "Fake"}, {"keepersecurity", "Keeper Security"}, {"scaleway", "Scaleway"}, {"conjur", "CyberArk Conjur"},
	{"delinea", "Delinea DevOps Secrets Vault"}, {"secretserver", "Delinea Secret Server"}, {"beyondtrust", "BeyondTrust"},
	{"beyondtrustworkloadcredentials", "BeyondTrust Workload Credentials"}, {"chef", "Chef"}, {"pulumi", "Pulumi ESC"}, {"fortanix", "Fortanix"},
	{"passworddepot", "Password Depot"}, {"passbolt", "Passbolt"}, {"previder", "Previder"}, {"onboardbase", "Onboardbase"}, {"dvls", "Devolutions Server"},
	{"device42", "Device42"}, {"akeyless", "Akeyless"}, {"infisical", "Infisical"}, {"ngrok", "ngrok"},
}

func esoProvider(obj map[string]any) string {
	p, _ := dig(obj, "spec", "provider").(map[string]any)
	if p["aws"] != nil {
		// One field stands for three products; the service says which.
		return firstNonEmpty(map[string]string{"SecretsManager": "AWS Secrets Manager", "ParameterStore": "AWS Parameter Store",
			"CertificateManager": "AWS Certificate Manager"}[str(p, "aws", "service")], "AWS")
	}
	for _, x := range esoProviders {
		if p[x[0]] != nil {
			return x[1]
		}
	}
	for _, k := range slices.Sorted(maps.Keys(p)) {
		if k != "retrySettings" && k != "controller" {
			return k
		}
	}
	return "Unknown"
}

// esoProviderFacts are where a store reads from, never what it signs in with.
func esoProviderFacts(obj map[string]any) []Field {
	p, _ := dig(obj, "spec", "provider").(map[string]any)
	var out []Field
	add := func(provider string, facts ...[2]string) {
		for _, f := range facts {
			out = append(out, kv(f[0], str(p, append([]string{provider}, strings.Split(f[1], ".")...)...)))
		}
	}
	add("aws", [2]string{"Region", "region"}, [2]string{"Service", "service"}, [2]string{"Role ARN", "role"}, [2]string{"Service Account", "auth.jwt.serviceAccountRef.name"})
	add("azurekv", [2]string{"Vault URL", "vaultUrl"}, [2]string{"Tenant ID", "tenantId"}, [2]string{"Auth Type", "authType"}, [2]string{"Environment", "environmentType"})
	add("gcpsm", [2]string{"Project ID", "projectID"}, [2]string{"Location", "location"})
	add("vault", [2]string{"Server", "server"}, [2]string{"Path", "path"}, [2]string{"Version", "version"}, [2]string{"Namespace", "namespace"})
	for _, m := range [][2]string{{"kubernetes", "Kubernetes"}, {"appRole", "AppRole"}, {"tokenSecretRef", "Token"}, {"jwt", "JWT"}, {"ldap", "LDAP"},
		{"userPass", "UserPass"}, {"cert", "Certificate"}, {"iam", "IAM"}} {
		if dig(p, "vault", "auth", m[0]) != nil {
			out = append(out, kv("Auth Method", m[1]))
			break
		}
	}
	if p["kubernetes"] != nil {
		out = append(out, kv("Server", firstNonEmpty(str(p, "kubernetes", "server", "url"), "In-cluster")))
	}
	add("kubernetes", [2]string{"Remote Namespace", "remoteNamespace"})
	add("oracle", [2]string{"Vault OCID", "vault"}, [2]string{"Region", "region"})
	add("ibm", [2]string{"Service URL", "serviceUrl"})
	add("doppler", [2]string{"Project", "project"}, [2]string{"Config", "config"})
	add("onepassword", [2]string{"Connect Host", "connectHost"})
	out = append(out, kv("Vaults", strings.Join(slices.Sorted(maps.Keys(strMap(p, "onepassword", "vaults"))), ", ")))
	add("akeyless", [2]string{"Gateway URL", "akeylessGWApiURL"})
	return nonEmpty(out...)
}

func esoStoreStatus(obj map[string]any) (string, Tone) { return esoReady(obj, "Ready", "Not Ready") }

func esoStoreCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := esoStoreStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	r.cells["provider"] = plainCell(esoProvider(obj))
}

func esoStoreSections(obj map[string]any, _ time.Time) []Section {
	text, tone := esoStoreStatus(obj)
	ready := conditionOf(obj, "Ready")
	provider := Section{Title: "Provider", Fields: []Field{toned("Provider", esoProvider(obj), ToneNeutral)}}
	provider.Fields = append(provider.Fields, esoProviderFacts(obj)...)
	provider.Fields = append(provider.Fields, nonEmpty(kv("Controller", str(obj, "spec", "controller")))...)
	conn := Section{Title: "Connection", Fields: []Field{toned("Status", text, tone)}}
	if reason := str(ready, "reason"); reason != "" && reason != text {
		conn.Fields = append(conn.Fields, kv("Reason", reason))
	}
	if at := stamp(ready, "lastTransitionTime"); !at.IsZero() {
		conn.Fields = append(conn.Fields, kv("Last Transition", at.Local().Format("2006-01-02 15:04:05")))
	}
	return append(esoNotReady(obj, "Store Not Ready", "The SecretStore connection is not ready."), provider, conn,
		factSection("Retry Settings", kv("Max Retries", val(obj, "spec", "retrySettings", "maxRetries")),
			kv("Retry Interval", str(obj, "spec", "retrySettings", "retryInterval"))))
}
