package nativeui

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// cnpgPort is the port CloudNativePG gives PostgreSQL and PgBouncer when a
// Service template sets none.
const cnpgPort = 5432

const cnpgDefaultSource = "CloudNativePG's default"

// pgEndpoint is one Service applications can connect to.
type pgEndpoint struct {
	role             string // rw, ro, r, pooler or additional
	name, host       string
	port             int64
	portFromTemplate bool
	selects          string
}

// pgSourced is a value and the field it was read from, or why it is inferred.
type pgSourced struct{ value, source string }

type pgConnectInfo struct {
	endpoints       []pgEndpoint
	database, owner pgSourced
	secret          pgSourced
	replicaCluster  bool
	disabled        []string // ro, r
}

var pgSelects = map[string]string{
	"rw": "the primary (read-write)",
	"ro": "standbys only (read-only)",
	// -r selects every instance Pod, the primary included.
	"r": "any instance (may reach the primary; not read-only)",
}

func pgEndpointOf(role, name, ns, selects string, template map[string]any) pgEndpoint {
	ep := pgEndpoint{role: role, name: name, host: name + "." + ns + ".svc", port: cnpgPort, selects: selects}
	if ports := list(template, "spec", "ports"); len(ports) > 0 {
		if port, ok := num(ports[0], "port"); ok && port > 0 {
			ep.port, ep.portFromTemplate = port, true
		}
	}
	return ep
}

// pgFromBootstrap mirrors CloudNativePG's GetApplicationDatabaseName, Owner
// and SecretName: recovery, then pg_basebackup, then initdb, first non-empty
// wins.
func pgFromBootstrap(cluster map[string]any, path ...string) pgSourced {
	for _, method := range []string{"recovery", "pg_basebackup", "initdb"} {
		if v := str(cluster, append([]string{"spec", "bootstrap", method}, path...)...); v != "" {
			return pgSourced{v, "spec.bootstrap." + method + "." + strings.Join(path, ".")}
		}
	}
	return pgSourced{}
}

func pgTextList(v any) []string {
	items, _ := v.([]any)
	var out []string
	for _, i := range items {
		if s, ok := i.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// pgConnectInfoOf is how applications reach a Cluster, from its spec and the
// Poolers in front of it. It never reads a Secret: the credentials Secret is
// named from the spec or CloudNativePG's <cluster>-app convention.
func pgConnectInfoOf(cluster map[string]any, poolers []map[string]any) pgConnectInfo {
	name, ns := str(cluster, "metadata", "name"), str(cluster, "metadata", "namespace")
	info := pgConnectInfo{replicaCluster: pgIsReplica(cluster)}
	off := pgTextList(dig(cluster, "spec", "managed", "services", "disabledDefaultServices"))
	info.endpoints = []pgEndpoint{pgEndpointOf("rw", name+"-rw", ns, pgSelects["rw"], nil)}
	for _, t := range []string{"ro", "r"} {
		if slices.Contains(off, t) {
			info.disabled = append(info.disabled, t)
			continue
		}
		info.endpoints = append(info.endpoints, pgEndpointOf(t, name+"-"+t, ns, pgSelects[t], nil))
	}
	for _, svc := range list(cluster, "spec", "managed", "services", "additional") {
		template, _ := svc["serviceTemplate"].(map[string]any)
		svcName := str(template, "metadata", "name")
		if svcName == "" {
			continue
		}
		sel := str(svc, "selectorType")
		info.endpoints = append(info.endpoints, pgEndpointOf("additional", svcName, ns,
			orDefault(pgSelects[sel], "selector "+orDefault(sel, "unknown")), template))
	}
	for _, p := range poolers {
		pooler := str(p, "metadata", "name")
		if pooler == "" || str(p, "metadata", "namespace") != ns || str(p, "spec", "cluster", "name") != name {
			continue
		}
		front := map[string]string{"rw": "the primary", "ro": "the standbys", "r": pgSelects["r"]}
		kind := orDefault(str(p, "spec", "type"), "rw")
		template, _ := dig(p, "spec", "serviceTemplate").(map[string]any)
		info.endpoints = append(info.endpoints, pgEndpointOf("pooler", pooler, ns, "PgBouncer in front of "+orDefault(front[kind], "selector "+kind), template))
	}

	info.database = pgFromBootstrap(cluster, "database")
	if info.database.value == "" {
		info.database = pgSourced{"app", cnpgDefaultSource}
		if str(cluster, "spec", "bootstrap", "initdb", "import", "type") == "monolith" {
			info.database = pgSourced{"", "not set: a monolithic import creates no application database"}
		}
	}
	info.owner = pgFromBootstrap(cluster, "owner")
	if info.owner.value == "" {
		info.owner = pgSourced{"", "not set"}
		if db := info.database.value; db != "" {
			info.owner = pgSourced{db, cnpgDefaultSource + ": the database's name"}
		}
	}
	info.secret = pgFromBootstrap(cluster, "secret", "name")
	if info.secret.value == "" {
		info.secret = pgSourced{name + "-app", "name by convention (<cluster>-app)"}
	}
	return info
}

var pgPlainWord = regexp.MustCompile(`^[A-Za-z0-9_.@%+:,/-][A-Za-z0-9_.@%+=:,/-]*$`)

// pgShellWord quotes what a shell would read as more than one plain word.
func pgShellWord(v string) string {
	if pgPlainWord.MatchString(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func pgURIPart(v string) string { return strings.ReplaceAll(url.QueryEscape(v), "+", "%20") }

// pgConnectionURI leaves the password as a placeholder.
func pgConnectionURI(ep pgEndpoint, info pgConnectInfo) string {
	return fmt.Sprintf("postgresql://%s:<password>@%s:%d/%s", pgURIPart(orDefault(info.owner.value, "<user>")), ep.host, ep.port,
		pgURIPart(orDefault(info.database.value, "<database>")))
}

func pgPsqlCommand(ep pgEndpoint, info pgConnectInfo) string {
	return fmt.Sprintf("psql -h %s -p %d -U %s -d %s", ep.host, ep.port, pgShellWord(orDefault(info.owner.value, "<user>")),
		pgShellWord(orDefault(info.database.value, "<database>")))
}

func pgKubectl(kubeContext, ns string) string {
	out := "kubectl"
	if kubeContext != "" {
		out += " --context " + pgShellWord(kubeContext)
	}
	return out + " -n " + pgShellWord(ns)
}

func pgForwardCommand(ep pgEndpoint, ns, kubeContext string) string {
	return fmt.Sprintf("%s port-forward %s %d:%d", pgKubectl(kubeContext, ns), pgShellWord("service/"+ep.name), cnpgPort, ep.port)
}

// pgPasswordCommand prints the application password; the user runs it, never
// Radar.
func pgPasswordCommand(secret, ns, kubeContext string) string {
	return pgKubectl(kubeContext, ns) + " get secret " + pgShellWord(secret) + " -o jsonpath='{.data.password}' | base64 -d"
}

// pgReadText says why a High availability source has no answer; "" when it has.
func pgReadText(src *integration.ReadSource, what string) string {
	if src == nil {
		return what + ": unknown"
	}
	switch src.State {
	case "ok":
		return ""
	case "denied":
		out := "No access to " + what
		if g := grantText(src.Grant); g != "" {
			out += " (needs " + g + ")"
		}
		return out
	case "notInstalled":
		return orDefault(src.Reason, what+": not available in this CloudNativePG version")
	case "notFound":
		return orDefault(src.Reason, "No "+what)
	case "unavailable":
		return orDefault(src.Reason, what+": unavailable")
	}
	if src.Reason != "" {
		return what + " could not be read: " + src.Reason
	}
	return what + " could not be read"
}

const pgNotChecked = "Not checked"

// pgAvailability says whether something ready answers behind an endpoint, and
// what that was read from. unread is why there are no HA facts at all.
func pgAvailability(ep pgEndpoint, ha *cnpgsvc.CNPGClusterHAResponse, unread string) pgSourced {
	if ep.role == "pooler" || ep.role == "additional" {
		return pgSourced{pgNotChecked, "This Service’s availability has not been read"}
	}
	if ha == nil {
		return pgSourced{pgNotChecked, orDefault(unread, "HA evidence has not been read")}
	}
	if ep.role == "rw" {
		if ha.RWEndpoints.State != "ok" {
			return pgSourced{pgNotChecked, pgReadText(&ha.RWEndpoints.ReadSource, "Service EndpointSlices")}
		}
		return pgSourced{cond(len(ha.RWEndpoints.Pods) > 0, "Ready endpoints", "Unavailable: no ready endpoint"), "Service EndpointSlices"}
	}
	if ha.Pods.State != "ok" {
		return pgSourced{pgNotChecked, pgReadText(&ha.Pods, "instance Pods")}
	}
	ready, unknown := false, false
	for _, i := range ha.Instances {
		if !i.Ready {
			continue
		}
		ready = ready || ep.role == "r" || i.Role == "replica"
		unknown = unknown || i.Role == "unknown"
	}
	switch {
	case ready:
		return pgSourced{"Ready instance observed", "Instance Pod readiness"}
	case ep.role == "ro" && unknown:
		return pgSourced{pgNotChecked, "Ready instance roles were not reported"}
	}
	return pgSourced{cond(ep.role == "ro", "Unavailable: no ready standby", "Unavailable: no ready instance"), "Instance Pod readiness"}
}

// pgKubeContext is the context kubectl would use for the cluster shown, as its
// kubeconfig names it, and the file that names it.
func (a *App) pgKubeContext() (name, source string) {
	for _, x := range a.contexts {
		if x.Name == a.conn.Context {
			return orDefault(x.OriginalName, x.Name), x.Source
		}
	}
	return "", ""
}
