package nativeui

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode"
)

func toolName(tool string) string { return strings.TrimPrefix(tool, "mcp__radar__") }

func toolArgs(args string) map[string]any {
	var a map[string]any
	_ = json.Unmarshal([]byte(args), &a)
	return a
}

func capital(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// prettyTool is a tool's name as words: "Get Pod Logs".
// properKind is a kind as Kubernetes writes it; agents name kinds in any case.
func properKind(s string) string {
	for _, k := range []string{"StatefulSet", "DaemonSet", "ReplicaSet", "CronJob", "ConfigMap", "ServiceAccount", "HTTPRoute", "NetworkPolicy", "PersistentVolume", "PersistentVolumeClaim", "ClusterRole", "RoleBinding", "ClusterRoleBinding", "StorageClass", "NodePool", "NodeClaim", "HelmRelease"} {
		if strings.EqualFold(s, k) {
			return k
		}
		if strings.EqualFold(s, kindPlural(k)) {
			return kindPlural(k)
		}
	}
	return capital(s)
}

func prettyTool(tool string) string {
	words := strings.FieldsFunc(toolName(tool), func(r rune) bool { return r == '_' || unicode.IsSpace(r) })
	for i, w := range words {
		words[i] = capital(w)
	}
	return orDefault(strings.Join(words, " "), "Tool call")
}

// describeToolCall says what a call looks at, from its arguments; an unknown
// tool shows its name (web/src/components/diagnose/toolCallLabel.ts).
func describeToolCall(tool, args string) string {
	a := toolArgs(args)
	s := func(k string) string { v, _ := a[k].(string); return strings.TrimSpace(v) }
	kind, target := properKind(s("kind")), s("name")
	if target != "" && s("namespace") != "" {
		target = s("namespace") + "/" + target
	}
	in := func(what string) string {
		if ns := s("namespace"); ns != "" {
			return what + " in " + ns
		}
		return what
	}
	on := func(verb, noun, rest, without string) string {
		if target == "" {
			return without
		}
		return strings.TrimSpace(strings.Join(strings.Fields(verb+" "+noun+" "+target+" "+rest), " "))
	}
	resource := orDefault(kind, "resource")
	switch toolName(tool) {
	case "diagnose":
		return on("Diagnosing", resource, "", "Diagnosing")
	case "get_resource":
		return on("Reading", resource, "", "Reading a resource")
	case "list_resources":
		kinds := orDefault(kind, "resources")
		if !strings.HasSuffix(kinds, "s") {
			kinds += "s"
		}
		return in("Listing " + kinds)
	case "get_events":
		return on("Reading events for", "", "", in("Reading events"))
	case "get_pod_logs":
		what := "Reading logs for pod " + target
		if ct := s("container"); ct != "" {
			what += " / " + ct
		}
		if a["previous"] == true {
			what += " (previous instance)"
		}
		return strings.TrimSpace(what)
	case "get_workload_logs":
		return strings.TrimSpace("Reading logs for " + orDefault(kind, "workload") + " " + target)
	case "get_changes":
		return on("Reading recent changes for", "", "", in("Reading recent changes"))
	case "issues":
		return in(strings.Join(strings.Fields("Listing "+kind+" issues"), " "))
	case "search":
		if q := s("query"); q != "" {
			return "Searching for “" + q + "”"
		}
		return "Searching"
	case "query_prometheus":
		return "Querying Prometheus"
	case "discover_metrics":
		return "Discovering metrics"
	case "get_prometheus_rules":
		return "Reading alert rules"
	case "get_helm_release":
		return strings.TrimSpace("Reading Helm release " + target)
	case "list_helm_releases":
		return in("Listing Helm releases")
	case "get_neighborhood":
		return on("Mapping what", resource, "connects to", "Mapping connections")
	case "get_topology":
		return in("Mapping the topology")
	case "get_subject_permissions":
		return on("Checking what", orDefault(kind, "subject"), "may do", "Checking permissions")
	case "list_namespaces":
		return "Listing namespaces"
	case "list_packages":
		if ch := s("chart"); ch != "" {
			return "Looking up packages matching “" + ch + "”"
		}
		return "Looking up packages"
	case "top_resources":
		return "Ranking resources"
	case "get_cluster_overview":
		return "Reading the cluster overview"
	case "get_dashboard":
		return "Reading the cluster dashboard"
	case "get_cluster_audit":
		return "Running the cluster audit"
	case "get_cluster_upgrade_readiness":
		return "Checking upgrade readiness"
	case "get_runtime_versions":
		return in("Reading runtime versions of running images")
	case "apply_resource":
		return "Applying the change"
	case "patch_resource":
		return on("Patching", resource, "", "Patching a resource")
	case "manage_workload", "manage_rollout", "manage_node", "manage_gitops", "manage_cronjob":
		return on("Changing", resource, "", "Changing a resource")
	}
	return prettyTool(tool)
}

// compactArgs is a call's arguments in a line: the object it names, then the
// rest as key=value.
func compactArgs(args string) string {
	a := toolArgs(args)
	if len(a) == 0 {
		return ""
	}
	name, _ := a["name"].(string)
	ns, _ := a["namespace"].(string)
	kind, _ := a["kind"].(string)
	var out []string
	if name != "" {
		if ns != "" {
			name = ns + "/" + name
		}
		out = append(out, strings.TrimSpace(kind+" "+name))
		delete(a, "name")
		delete(a, "namespace")
		delete(a, "kind")
	}
	for _, k := range sortedKeys(a) {
		v := diffValue(a[k])
		if v != "" && k != "group" {
			out = append(out, k+"="+v)
		}
	}
	return strings.Join(out, " ")
}

// callError is why a call failed, short enough for its row.
func callError(result string) string {
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(result), &body) == nil && body.Error != "" {
		result = body.Error
	}
	line, _, _ := strings.Cut(strings.TrimSpace(result), "\n")
	line, _, _ = strings.Cut(line, " — ")
	return line
}

func shortenMiddle(s string, limit, tail int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit-tail-1]) + "…" + string(r[len(r)-tail:])
}

func sortedKeys(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }
