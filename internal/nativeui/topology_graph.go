package nativeui

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The objects of the Topology page before they are placed: what each kind is
// called, what its card says, and which nodes and edges the filters, the pod
// groups and the grouping leave. It follows the web UI's topology components
// (packages/k8s-ui/src/components/topology).

const (
	topoResources = "resources"
	topoTraffic   = "traffic"
	topoFleet     = "fleet"

	groupNone      = "none"
	groupNamespace = "namespace"
	groupApp       = "app"
)

type topoKindInfo struct {
	kind, label, category string
}

var topoFilterCategories = []struct{ id, label string }{
	{"gitops", "GitOps"}, {"networking", "Networking"}, {"workloads", "Workloads"},
	{"config", "Configuration"}, {"scaling", "Scaling"}, {"custom", "Custom Resources"},
}

// topoKinds are the kinds the Filters sidebar names, in its order. A kind that
// is not here is a custom resource under its own name.
var topoKinds = []topoKindInfo{
	{"Application", "Application", "gitops"}, {"Kustomization", "Kustomization", "gitops"},
	{"HelmRelease", "HelmRelease", "gitops"}, {"GitRepository", "GitRepository", "gitops"},
	{"Ingress", "Ingress", "networking"}, {"Gateway", "Gateway", "networking"},
	{"HTTPRoute", "HTTPRoute", "networking"}, {"GRPCRoute", "GRPCRoute", "networking"},
	{"TCPRoute", "TCPRoute", "networking"}, {"TLSRoute", "TLSRoute", "networking"},
	{"UDPRoute", "UDPRoute", "networking"}, {"Service", "Service", "networking"},
	{"CalicoNetworkPolicy", "Calico NetworkPolicy", "custom"},
	{"CalicoGlobalNetworkPolicy", "Calico GlobalNetworkPolicy", "custom"},
	{"CalicoStagedNetworkPolicy", "Calico StagedNetworkPolicy", "custom"},
	{"CalicoStagedGlobalNetworkPolicy", "Calico StagedGlobalNetworkPolicy", "custom"},
	{"CalicoStagedKubernetesNetworkPolicy", "Calico StagedKubernetesNetworkPolicy", "custom"},
	{"Deployment", "Deployment", "workloads"}, {"Rollout", "Rollout", "workloads"},
	{"DaemonSet", "DaemonSet", "workloads"}, {"StatefulSet", "StatefulSet", "workloads"},
	{"ReplicaSet", "ReplicaSet", "workloads"}, {"Pod", "Pod", "workloads"},
	{"PodGroup", "Pod Group", "workloads"}, {"Job", "Job", "workloads"},
	{"CronJob", "CronJob", "workloads"}, {"JobSet", "JobSet", "workloads"},
	{"Workflow", "Workflow", "workloads"}, {"CronWorkflow", "CronWorkflow", "workloads"},
	{"ConfigMap", "ConfigMap", "config"}, {"Secret", "Secret", "config"},
	{"ServiceAccount", "Service Account", "config"}, {"SealedSecret", "Sealed Secret", "config"},
	{"ServiceMonitor", "Service Monitor", "config"}, {"PodMonitor", "Pod Monitor", "config"},
	{"WorkflowTemplate", "WorkflowTemplate", "config"}, {"ClusterWorkflowTemplate", "ClusterWorkflowTemplate", "config"},
	{"HorizontalPodAutoscaler", "HPA", "scaling"}, {"ScaledJob", "ScaledJob", "scaling"},
	{"KnativeService", "Knative Service", "custom"}, {"KnativeConfiguration", "Knative Config", "custom"},
	{"KnativeRevision", "Revision", "custom"}, {"KnativeRoute", "Route", "custom"},
	{"Broker", "Broker", "custom"}, {"Channel", "Channel", "custom"}, {"Trigger", "Trigger", "custom"},
	{"PingSource", "PingSource", "custom"}, {"ApiServerSource", "ApiServerSource", "custom"},
	{"ContainerSource", "ContainerSource", "custom"}, {"SinkBinding", "SinkBinding", "custom"},
	{"IngressRoute", "IngressRoute", "networking"}, {"IngressRouteTCP", "TCP Route", "networking"},
	{"IngressRouteUDP", "UDP Route", "networking"}, {"Middleware", "Middleware", "custom"},
	{"MiddlewareTCP", "MW TCP", "custom"}, {"TraefikService", "Traefik Svc", "custom"},
	{"ServersTransport", "Transport", "custom"}, {"ServersTransportTCP", "Transport TCP", "custom"},
	{"TLSOption", "TLS Option", "custom"}, {"TLSStore", "TLS Store", "custom"},
	{"HTTPProxy", "HTTPProxy", "networking"},
	{"CAPICluster", "CAPI Cluster", "custom"}, {"MachineDeployment", "Machine Deploy", "custom"},
	{"MachineSet", "MachineSet", "custom"}, {"Machine", "Machine", "custom"}, {"MachinePool", "MachinePool", "custom"},
	{"KubeadmControlPlane", "Control Plane", "custom"}, {"ClusterClass", "ClusterClass", "custom"},
	{"MachineHealthCheck", "Health Check", "custom"},
	{"AWSManagedControlPlane", "AWS Control Plane", "custom"}, {"AWSManagedMachinePool", "AWS Machine Pool", "custom"},
	{"AWSMachine", "AWS Machine", "custom"}, {"EKSConfig", "EKS Config", "custom"},
}

func topoKindOf(kind string) topoKindInfo {
	if i := slices.IndexFunc(topoKinds, func(k topoKindInfo) bool { return k.kind == kind }); i >= 0 {
		return topoKinds[i]
	}
	return topoKindInfo{kind, kind, "custom"}
}

// topoShortKinds are the names a card gives its kind where they differ from
// the kind itself.
var topoShortKinds = map[string]string{
	"HorizontalPodAutoscaler": "HPA", "PersistentVolumeClaim": "PVC", "PodGroup": "Pod Group",
	"ServiceAccount": "Service Account", "SealedSecret": "Sealed Secret",
	"ServiceMonitor": "Service Monitor", "PodMonitor": "Pod Monitor", "EC2NodeClass": "NodeClass",
	"KnativeService": "Knative Svc", "KnativeConfiguration": "Knative Config", "KnativeRevision": "Revision",
	"KnativeRoute": "Route", "ApiServerSource": "ApiSrc", "ContainerSource": "ContainerSrc",
	"IngressRouteTCP": "TCP Route", "IngressRouteUDP": "UDP Route", "MiddlewareTCP": "MW TCP",
	"TraefikService": "Traefik Svc", "ServersTransport": "Transport", "ServersTransportTCP": "Transport TCP",
	"CAPICluster": "Cluster", "MachineDeployment": "Machine Deploy", "KubeadmControlPlane": "Control Plane",
	"MachineHealthCheck": "Health Check", "CalicoNetworkPolicy": "Calico NetworkPolicy",
	"CalicoGlobalNetworkPolicy": "Calico GlobalNetworkPolicy", "CalicoStagedNetworkPolicy": "Calico StagedNetworkPolicy",
	"CalicoStagedGlobalNetworkPolicy":     "Calico StagedGlobalNetworkPolicy",
	"CalicoStagedKubernetesNetworkPolicy": "Calico StagedKubernetesNetworkPolicy",
}

func topoShortKind(kind string) string { return firstNonEmpty(topoShortKinds[kind], kind) }

// topoFleetKinds are what the Fleet view keeps: Cluster API objects and Nodes.
var topoFleetKinds = map[string]bool{
	"CAPICluster": true, "MachineDeployment": true, "MachineSet": true, "Machine": true, "MachinePool": true,
	"KubeadmControlPlane": true, "ClusterClass": true, "MachineHealthCheck": true, "Node": true,
	"AWSManagedControlPlane": true, "AWSManagedMachinePool": true, "AWSMachine": true, "AWSMachineTemplate": true,
	"AWSManagedCluster": true, "AWSClusterControllerIdentity": true, "EKSConfig": true, "EKSConfigTemplate": true,
	"GCPManagedControlPlane": true, "GCPManagedMachinePool": true, "GCPMachine": true, "GCPMachineTemplate": true,
	"GCPManagedCluster": true, "AzureManagedControlPlane": true, "AzureManagedMachinePool": true,
	"AzureMachine": true, "AzureMachineTemplate": true, "AzureManagedCluster": true,
}

// hasFleet reports whether the Fleet view has something to draw.
func hasFleet(nodes []TopoNode) bool {
	return slices.ContainsFunc(nodes, func(n TopoNode) bool { return topoFleetKinds[n.Kind] })
}

// topoHiddenByDefault are the kinds that start off: stages between two objects
// that a shortcut edge already joins, and classes every object points at.
var topoHiddenByDefault = []string{"ReplicaSet", "GatewayClass", "IngressClass", "NodePool", "NodeClaim", "NodeClass"}

var topoKindPriority = map[string]int{
	"Deployment": 1, "Rollout": 1, "StatefulSet": 2, "DaemonSet": 3, "CronJob": 4, "CronWorkflow": 4, "JobSet": 4,
	"Job": 5, "Workflow": 5, "Service": 6, "Gateway": 7, "HTTPRoute": 6, "GRPCRoute": 6, "TCPRoute": 6, "TLSRoute": 6,
	"UDPRoute": 6, "Ingress": 7, "CalicoNetworkPolicy": 10, "CalicoGlobalNetworkPolicy": 10,
	"CalicoStagedNetworkPolicy": 10, "CalicoStagedGlobalNetworkPolicy": 10, "CalicoStagedKubernetesNetworkPolicy": 10,
	"ReplicaSet": 8, "Pod": 9, "PodGroup": 9, "ConfigMap": 10, "Secret": 10, "ServiceAccount": 10, "SealedSecret": 10,
	"ServiceMonitor": 10, "PodMonitor": 10, "WorkflowTemplate": 10, "ClusterWorkflowTemplate": 10,
	"PersistentVolumeClaim": 10, "HorizontalPodAutoscaler": 10,
	"KnativeService": 1, "KnativeConfiguration": 3, "KnativeRevision": 4, "KnativeRoute": 2, "Broker": 2, "Channel": 2,
	"Trigger": 3, "PingSource": 3, "ApiServerSource": 3, "ContainerSource": 3, "SinkBinding": 3, "IngressRoute": 1,
	"IngressRouteTCP": 1, "IngressRouteUDP": 1, "TraefikService": 2, "Middleware": 3, "MiddlewareTCP": 3,
	"ServersTransport": 4, "ServersTransportTCP": 4, "TLSOption": 4, "TLSStore": 4, "HTTPProxy": 1,
	"Application": 1, "Kustomization": 1, "HelmRelease": 1, "GitRepository": 2,
	"CAPICluster": 1, "MachineDeployment": 2, "MachineSet": 3, "Machine": 4, "MachinePool": 2,
	"KubeadmControlPlane": 1, "ClusterClass": 1, "MachineHealthCheck": 5, "AWSManagedControlPlane": 2,
	"AWSManagedMachinePool": 3, "AWSMachine": 5, "AWSMachineTemplate": 5, "AWSManagedCluster": 2, "EKSConfig": 5,
	"GCPManagedControlPlane": 2, "GCPManagedMachinePool": 3, "GCPMachine": 5, "GCPMachineTemplate": 5,
	"GCPManagedCluster": 2, "AzureManagedControlPlane": 2, "AzureManagedMachinePool": 3, "AzureMachine": 5,
	"AzureMachineTemplate": 5, "AzureManagedCluster": 2,
}

func topoPriority(kind string) int {
	if p, ok := topoKindPriority[kind]; ok {
		return p
	}
	return 99
}

// topoStatusRank orders health from worst to most benign.
func topoStatusRank(status string) int {
	switch status {
	case "unhealthy":
		return 0
	case "degraded":
		return 1
	case "unknown":
		return 2
	case "healthy":
		return 3
	}
	return 4
}

func worstStatus(nodes []TopoNode) string {
	worst := ""
	for _, n := range nodes {
		if worst == "" || topoStatusRank(n.Status) < topoStatusRank(worst) {
			worst = n.Status
		}
	}
	return worst
}

func (n TopoNode) text(key string) string {
	s, _ := n.Data[key].(string)
	return s
}

func (n TopoNode) num(key string) int {
	f, _ := n.Data[key].(float64)
	return int(f)
}

func (n TopoNode) list(key string) []string {
	items, _ := n.Data[key].([]any)
	var out []string
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (n TopoNode) maps(key string) []map[string]any {
	items, _ := n.Data[key].([]any)
	var out []map[string]any
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (n TopoNode) namespace() string { return n.text("namespace") }

type servicePort struct {
	name, target, proto string
	port                int
}

func (n TopoNode) servicePorts() []servicePort {
	var out []servicePort
	for _, p := range n.maps("ports") {
		num, _ := p["port"].(float64)
		sp := servicePort{port: int(num)}
		sp.name, _ = p["name"].(string)
		sp.target, _ = p["targetPort"].(string)
		app, _ := p["appProtocol"].(string)
		proto, _ := p["protocol"].(string)
		sp.proto = firstNonEmpty(app, proto)
		out = append(out, sp)
	}
	return out
}

// topoSubtitle is the second line of a node's card.
func topoSubtitle(n TopoNode) string {
	base := topoBaseSubtitle(n)
	ps, _ := n.Data["podSummary"].(map[string]any)
	if ps == nil || !topoPodOwners[n.Kind] {
		return base
	}
	count := func(k string) int { f, _ := ps[k].(float64); return int(f) }
	s := fmt.Sprintf("%d pods", count("total"))
	if u := count("unhealthy"); u > 0 {
		s += fmt.Sprintf(" (%d unhealthy)", u)
	} else if d := count("degraded"); d > 0 {
		s += fmt.Sprintf(" (%d pending)", d)
	}
	if base == "" {
		return s
	}
	return base + " • " + s
}

// topoPodOwners carry a pod count in summary mode, where Pods are not drawn.
var topoPodOwners = map[string]bool{
	"Deployment": true, "StatefulSet": true, "DaemonSet": true, "Rollout": true, "Job": true, "CronJob": true,
	"Workflow": true, "CronWorkflow": true, "Service": true,
}

func topoBaseSubtitle(n TopoNode) string {
	if n.text("earlierJobRun") != "" {
		return "Earlier run" + cond(n.num("terminating") > 0, " • terminating", "")
	}
	withDetail := func(a, b string) string {
		if b == "" {
			return a
		}
		return a + " • " + b
	}
	switch n.Kind {
	case "Deployment", "Rollout", "DaemonSet", "StatefulSet", "ReplicaSet":
		if s := n.text("statusSummary"); s != "" {
			return s
		}
		return fmt.Sprintf("%d/%d ready", n.num("readyReplicas"), n.num("totalReplicas"))
	case "Application":
		return firstNonEmpty(n.text("syncStatus"), "Unknown") + " • " + firstNonEmpty(n.text("healthStatus"), "Unknown")
	case "Kustomization":
		return withDetail(firstNonEmpty(n.text("ready"), "Unknown"), cond(n.num("resourceCount") > 0, fmt.Sprintf("%d resources", n.num("resourceCount")), ""))
	case "HelmRelease":
		return withDetail(firstNonEmpty(n.text("ready"), "Unknown"), cond(n.num("revision") > 0, fmt.Sprintf("rev %d", n.num("revision")), ""))
	case "GitRepository":
		return withDetail(firstNonEmpty(n.text("ready"), "Unknown"), n.text("branch"))
	case "Pod":
		phase := firstNonEmpty(n.text("phase"), "Unknown")
		if n.num("terminating") > 0 {
			// The phase stays Running while a deleted Pod drains; one that already
			// finished keeps its outcome.
			if phase == "Failed" || phase == "Succeeded" {
				return phase + " • terminating"
			}
			return "Terminating"
		}
		return phase
	case "Service":
		typ := firstNonEmpty(n.text("type"), "ClusterIP")
		ports := n.servicePorts()
		if len(ports) == 0 {
			return typ
		}
		s := fmt.Sprintf("%s :%d", typ, ports[0].port)
		if len(ports) > 1 {
			s += fmt.Sprintf(" +%d more", len(ports)-1)
		}
		return s
	case "CalicoNetworkPolicy", "CalicoGlobalNetworkPolicy", "CalicoStagedNetworkPolicy", "CalicoStagedGlobalNetworkPolicy", "CalicoStagedKubernetesNetworkPolicy":
		// A staged deletion has no selector, which would read as "all workloads".
		if strings.EqualFold(n.text("stagedAction"), "delete") {
			return "staged deletion"
		}
		return firstNonEmpty(n.text("selector"), "all workloads")
	case "Ingress":
		return firstNonEmpty(n.text("hostname"), "No host")
	case "Gateway":
		addr := ""
		if a := n.list("addresses"); len(a) > 0 {
			addr = a[0]
		}
		return withDetail(fmt.Sprintf("%d listeners", n.num("listenerCount")), addr)
	case "HTTPRoute", "GRPCRoute", "TCPRoute", "TLSRoute", "UDPRoute":
		rules := fmt.Sprintf("%d rules", n.num("rulesCount"))
		if h := n.list("hostnames"); len(h) > 0 {
			return h[0] + " • " + rules
		}
		return rules
	case "HorizontalPodAutoscaler":
		lo, hi := 1, 10
		if _, ok := n.Data["minReplicas"]; ok {
			lo = n.num("minReplicas")
		}
		if _, ok := n.Data["maxReplicas"]; ok {
			hi = n.num("maxReplicas")
		}
		return fmt.Sprintf("%d (%d-%d)", n.num("current"), lo, hi)
	case "ConfigMap", "Secret":
		return fmt.Sprintf("%d keys", n.num("keys"))
	case "WorkflowTemplate", "ClusterWorkflowTemplate":
		templates := cond(n.num("templateCount") > 0, fmt.Sprintf("%d templates", n.num("templateCount")), "")
		if e := n.text("entrypoint"); e != "" {
			return withDetail(e, templates)
		}
		return templates
	case "ServiceAccount":
		return "Workload identity"
	case "SealedSecret":
		if t := n.text("targetSecret"); t != "" {
			return "Creates " + t
		}
		return "Encrypted secret"
	case "ServiceMonitor", "PodMonitor":
		return plural(n.num("endpointCount"), "scrape endpoint", "scrape endpoints")
	case "PersistentVolumeClaim":
		if s := n.text("storage"); s != "" {
			return s + " (" + n.text("phase") + ")"
		}
		return n.text("phase")
	case "PodGroup":
		return podGroupSubtitle(n)
	case "KnativeService":
		if d := n.list("mappedDomains"); len(d) > 0 {
			return d[0] + cond(len(d) > 1, fmt.Sprintf(" +%d", len(d)-1), "")
		}
		if raw := n.text("url"); raw != "" {
			if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
				return u.Hostname()
			}
			return raw
		}
		return n.text("latestRevision")
	case "Node":
		return n.text("instanceType")
	case "JobSet":
		phase := n.text("phase")
		if phase == "" || !strings.HasPrefix(n.text("apiVersion"), "jobset.x-k8s.io/") {
			return ""
		}
		if _, ok := n.Data["declaredJobs"]; ok {
			return phase + " • " + plural(n.num("declaredJobs"), "Job", "Jobs") + " declared"
		}
		return phase
	case "AnalysisRun":
		phase := firstNonEmpty(n.text("phase"), "Unknown")
		if t := n.text("trigger"); t != "" {
			return t + " • " + phase
		}
		return phase
	}
	return ""
}

func podGroupSubtitle(n TopoNode) string {
	count, unhealthy := n.num("podCount"), n.num("unhealthy")
	terminating := 0
	for _, p := range n.maps("pods") {
		if p["terminating"] == true {
			terminating++
		}
	}
	if terminating > 0 {
		draining := fmt.Sprintf("%d terminating", terminating)
		if terminating == count {
			draining = "all terminating"
		}
		if unhealthy > 0 {
			return fmt.Sprintf("%d pods • %d unhealthy • %s", count, unhealthy, draining)
		}
		return fmt.Sprintf("%d pods • %s", count, draining)
	}
	if unhealthy > 0 {
		return fmt.Sprintf("%d pods (%d unhealthy)", count, unhealthy)
	}
	return fmt.Sprintf("%d pods (%d healthy)", count, n.num("healthy"))
}

type activityKind int

const (
	activityNone       activityKind = iota
	activityWorking                 // a controller is at it
	activityAwaiting                // nothing happens until it is approved
	activityHolding                 // under way, but not moving
	activityBlocked                 // can't proceed
	activityUnanswered              // a request no controller picked up
)

// nodeActivity is what a node's controller is doing now.
type nodeActivity struct {
	kind      activityKind
	label     string
	note      string
	gate      string // the pause a Rollout waits at
	phase     string
	since     time.Time
	requested bool
}

// requestGrace is how long a reconcile request reads as under way before it
// reads as not picked up.
const requestGrace = 2 * time.Minute

func topoActivity(n TopoNode, now time.Time) nodeActivity {
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	at := func(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }
	if m, _ := n.Data["awaiting"].(map[string]any); str(m, "label") != "" {
		return nodeActivity{kind: activityAwaiting, label: str(m, "label"), note: str(m, "detail"), gate: str(m, "gate")}
	}
	if m, _ := n.Data["inFlight"].(map[string]any); m != nil {
		if m["requested"] != true {
			return nodeActivity{kind: activityWorking, since: at(str(m, "since")), note: str(m, "message")}
		}
		asked := at(str(m, "requestedAt"))
		if !asked.IsZero() && now.Sub(asked) < requestGrace {
			return nodeActivity{kind: activityWorking, label: "Reconcile requested", requested: true, note: "Requested; the controller has not picked it up yet"}
		}
		return nodeActivity{kind: activityUnanswered, label: "Not picked up yet", since: asked, note: "Flux hasn't handled this reconcile request; check that its controller is running"}
	}
	m, _ := n.Data["rollout"].(map[string]any)
	label, phase := str(m, "label"), str(m, "phase")
	if label == "" || phase == "" {
		return nodeActivity{}
	}
	out := nodeActivity{label: label, phase: phase, note: str(m, "detail")}
	switch {
	case phase == "stalled":
		out.kind = activityBlocked
	case m["active"] != true:
		return nodeActivity{}
	case phase == "applying" || phase == "progressing":
		out.kind = activityWorking
	case phase == "paused" || phase == "waiting" || phase == "partition-reached":
		out.kind = activityHolding
	default:
		return nodeActivity{}
	}
	return out
}

func topoChanging(n TopoNode) bool {
	act := topoActivity(n, time.Now())
	return act.kind == activityWorking && !act.requested
}

// topoFilter is what the sidebar and the view leave of the graph.
type topoFilter struct {
	view       string
	hidden     map[string]bool
	rsChosen   bool // the user chose for ReplicaSets
	namespaces []string
}

func (f topoFilter) kindShown(kind string) bool {
	if f.view == topoFleet {
		return topoFleetKinds[kind]
	}
	return !f.hidden[kind]
}

func (f topoFilter) keeps(n TopoNode) bool {
	ns := n.namespace()
	if len(f.namespaces) > 0 && ns != "" && !slices.Contains(f.namespaces, ns) {
		return false
	}
	if f.kindShown(n.Kind) {
		return true
	}
	// A ReplicaSet nothing owns is the workload itself, not a stage of one.
	return f.view != topoFleet && n.Kind == "ReplicaSet" && !f.rsChosen && n.Data["standalone"] == true
}

// apply drops what the filter hides, edges without both ends, and shortcut
// edges past a kind that is shown: they would double the path through it.
func (f topoFilter) apply(t Topology) ([]TopoNode, []TopoEdge) {
	var nodes []TopoNode
	in := map[string]bool{}
	for _, n := range t.Nodes {
		if f.keeps(n) && !in[n.ID] {
			in[n.ID] = true
			nodes = append(nodes, n)
		}
	}
	var edges []TopoEdge
	for _, e := range t.Edges {
		if !in[e.Source] || !in[e.Target] || e.Source == e.Target {
			continue
		}
		if e.SkipIfKindVisible != "" && f.kindShown(e.SkipIfKindVisible) {
			continue
		}
		edges = append(edges, e)
	}
	return nodes, edges
}

// expandPodGroup draws the Pods of a group one by one, each from the objects
// that own it.
func expandPodGroup(nodes []TopoNode, edges []TopoEdge, id string) ([]TopoNode, []TopoEdge) {
	i := slices.IndexFunc(nodes, func(n TopoNode) bool { return n.ID == id && n.Kind == "PodGroup" })
	if i < 0 || len(nodes[i].maps("pods")) == 0 {
		return nodes, edges
	}
	group := nodes[i]
	var into []TopoEdge
	var keep []TopoEdge
	for _, e := range edges {
		if e.Target == id {
			into = append(into, e)
		} else if e.Source != id {
			keep = append(keep, e)
		}
	}
	typ := "routes-to"
	if len(into) > 0 {
		typ = into[0].Type
	}
	out := append(slices.Clone(nodes[:i]), nodes[i+1:]...)
	for _, p := range group.maps("pods") {
		str := func(k string) string { s, _ := p[k].(string); return s }
		n := TopoNode{ID: "pod/" + str("namespace") + "/" + str("name"), Kind: "Pod", Name: str("name"), Status: firstNonEmpty(str("status"), phaseHealth(str("phase")))}
		n.Data = maps.Clone(group.Data)
		delete(n.Data, "pods")
		for _, k := range []string{"namespace", "phase", "restarts", "containers", "trafficRole"} {
			if v, ok := p[k]; ok {
				n.Data[k] = v
			} else {
				delete(n.Data, k)
			}
		}
		n.Data["terminating"] = cond(p["terminating"] == true, 1.0, 0.0)
		n.Data["expandedFromGroup"] = id
		out = append(out, n)

		owners, _ := p["ownerIds"].([]any)
		label := ""
		if group.text("earlierJobRun") != "" && len(into) > 0 {
			label = into[0].Label
		} else if typ == "manages" {
			label = titleWord(str("trafficRole"))
		}
		joined := map[string]bool{}
		for _, e := range into {
			if joined[e.Source] || (p["ownerIds"] != nil && !slices.Contains(owners, any(e.Source))) {
				continue
			}
			joined[e.Source] = true
			keep = append(keep, TopoEdge{ID: e.Source + "-to-" + n.ID, Source: e.Source, Target: n.ID, Type: typ, Label: label})
		}
	}
	return out, keep
}

func phaseHealth(phase string) string {
	switch phase {
	case "Running", "Succeeded":
		return "healthy"
	case "Pending":
		return "degraded"
	case "Failed":
		return "unhealthy"
	}
	return "unknown"
}

func titleWord(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// splitInternet gives each group its own Internet node in the Network Flow
// view, so a namespace shows its entry from outside without a line across the
// whole drawing.
func splitInternet(nodes []TopoNode, edges []TopoEdge, keyOf map[string]string, mode string) ([]TopoNode, []TopoEdge, map[string]string) {
	i := slices.IndexFunc(nodes, func(n TopoNode) bool { return n.Kind == "Internet" })
	if i < 0 {
		return nodes, edges, keyOf
	}
	internet := nodes[i].ID
	keys := maps.Clone(keyOf)
	made := map[string]bool{}
	var outNodes []TopoNode
	var outEdges []TopoEdge
	original := false
	for _, e := range edges {
		key := keyOf[e.Target]
		if e.Source != internet || key == "" {
			original = original || e.Source == internet
			outEdges = append(outEdges, e)
			continue
		}
		id := "internet-" + mode + "-" + key
		if !made[id] {
			made[id] = true
			keys[id] = key
			outNodes = append(outNodes, TopoNode{ID: id, Kind: "Internet", Name: "Internet", Status: "healthy", Data: map[string]any{}})
		}
		e.ID, e.Source = id+"-to-"+e.Target, id
		outEdges = append(outEdges, e)
	}
	for _, n := range nodes {
		if n.ID != internet || original || len(made) == 0 {
			outNodes = append(outNodes, n)
		}
	}
	return outNodes, outEdges, keys
}

// topoGroupKeys says which group each node is in; a node without one is drawn
// on its own.
func topoGroupKeys(nodes []TopoNode, edges []TopoEdge, mode string) map[string]string {
	keys := make(map[string]string, len(nodes))
	if mode != groupApp {
		for _, n := range nodes {
			if ns := n.namespace(); ns != "" {
				keys[n.ID] = ns
			}
		}
		return keys
	}
	return appGroupKeys(nodes, edges)
}

// appGroupKeys groups by the app label. An object without one joins the app
// its neighbours in the namespace agree on; what is left joined together is
// named after its main object.
func appGroupKeys(nodes []TopoNode, edges []TopoEdge) map[string]string {
	keys := map[string]string{}
	byID := make(map[string]TopoNode, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
		labels, _ := n.Data["labels"].(map[string]any)
		for _, k := range []string{"app.kubernetes.io/name", "app", "app.kubernetes.io/instance"} {
			if v, _ := labels[k].(string); v != "" {
				keys[n.ID] = v
				break
			}
		}
	}
	near := map[string][]string{}
	for _, e := range edges {
		s, okS := byID[e.Source]
		t, okT := byID[e.Target]
		if okS && okT && s.Kind != "Internet" && s.namespace() == t.namespace() {
			near[e.Source] = append(near[e.Source], e.Target)
			near[e.Target] = append(near[e.Target], e.Source)
		}
	}
	for range 10 {
		found := map[string]string{}
		for _, n := range nodes {
			if keys[n.ID] != "" || n.Kind == "Internet" {
				continue
			}
			label, one := "", true
			for _, id := range near[n.ID] {
				if k := keys[id]; k != "" {
					one = one && (label == "" || label == k)
					label = k
				}
			}
			if label != "" && one {
				found[n.ID] = label
			}
		}
		if len(found) == 0 {
			break
		}
		maps.Copy(keys, found)
	}
	var rest []TopoNode
	for _, n := range nodes {
		if keys[n.ID] == "" && n.Kind != "Internet" {
			rest = append(rest, n)
		}
	}
	for _, group := range topoGroups(rest, near, nil) {
		if len(group) < 2 {
			continue
		}
		main := slices.MinFunc(group, func(a, b string) int {
			return cmp.Or(cmp.Compare(topoPriority(byID[a].Kind), topoPriority(byID[b].Kind)), cmp.Compare(byID[a].Name, byID[b].Name))
		})
		for _, id := range group {
			keys[id] = byID[main].Name
		}
	}
	return keys
}

// workloadCard is one connected set of objects in a group, under its main one.
type workloadCard struct {
	main      TopoNode
	subtitle  string
	status    string
	resources int
}

func workloadCards(nodes []TopoNode, edges []TopoEdge) []workloadCard {
	byID := make(map[string]TopoNode, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
	}
	succ := map[string][]string{}
	pred := map[string][]string{}
	for _, e := range edges {
		succ[e.Source] = append(succ[e.Source], e.Target)
		pred[e.Target] = append(pred[e.Target], e.Source)
	}
	var out []workloadCard
	for _, ids := range topoGroups(nodes, succ, pred) {
		members := make([]TopoNode, len(ids))
		for i, id := range ids {
			members[i] = byID[id]
		}
		main := slices.MinFunc(members, func(a, b TopoNode) int {
			return cmp.Or(cmp.Compare(topoPriority(a.Kind), topoPriority(b.Kind)), cmp.Compare(a.Name, b.Name))
		})
		out = append(out, workloadCard{main: main, subtitle: cardSubtitle(main), status: worstStatus(members), resources: len(members)})
	}
	return out
}

func cardSubtitle(n TopoNode) string {
	switch n.Kind {
	case "Service":
		return firstNonEmpty(n.text("type"), "ClusterIP")
	case "CronJob", "CronWorkflow":
		return n.text("schedule")
	case "JobSet", "Job":
		return n.text("phase")
	case "Workflow":
		return firstNonEmpty(n.text("progress"), n.text("phase"))
	case "Deployment", "StatefulSet", "DaemonSet", "Rollout", "ReplicaSet", "WorkflowTemplate", "ClusterWorkflowTemplate":
		return topoBaseSubtitle(n)
	}
	return ""
}

// matchesTopoQuery is the search overlay's match: name, kind, namespace,
// kind/name or namespace/name.
func matchesTopoQuery(n TopoNode, q string) bool {
	name, kind, ns := strings.ToLower(n.Name), strings.ToLower(n.Kind), strings.ToLower(n.namespace())
	for _, s := range []string{name, kind, ns, kind + "/" + name, ns + "/" + name} {
		if strings.Contains(s, q) {
			return true
		}
	}
	return false
}

type topoIssue struct{ title, text, action string }

var topoIssues = map[string]topoIssue{
	"OOMKilled":                  {"Out of Memory (OOMKilled)", "Container exceeded its memory limit and was killed by the kernel.", "Increase memory limits or optimize memory usage."},
	"CrashLoopBackOff":           {"CrashLoopBackOff", "Container is repeatedly crashing and Kubernetes is backing off restarts.", "Check container logs for crash reason."},
	"ImagePullBackOff":           {"ImagePullBackOff", "Kubernetes cannot pull the container image.", "Verify image name, tag, and registry credentials."},
	"ErrImagePull":               {"Image Pull Error", "Failed to pull the container image.", "Check image name and registry access."},
	"CreateContainerConfigError": {"Container Config Error", "Invalid container configuration (e.g., missing ConfigMap/Secret).", "Verify referenced ConfigMaps and Secrets exist."},
	"Pending":                    {"Pending", "Pod is waiting to be scheduled to a node.", "Open the pod to see the scheduler verdict (taints, resources, affinity)."},
	"FailedScheduling":           {"Scheduling Failed", "No suitable node found for this pod.", "Check node resources, taints, tolerations, and affinity rules."},
	"Unschedulable":              {"Unschedulable", "The scheduler tried every node and none fit.", "Open the pod for the decomposed reason — arch/OS mismatch, untolerated taint, insufficient resources, or affinity."},
	"QuotaExceeded":              {"ResourceQuota Exceeded", "A namespace ResourceQuota is at its hard limit, so new pods are rejected at admission.", "Open the namespace to see quota usage; raise the quota or free usage."},
	"QuotaNearLimit":             {"ResourceQuota Near Limit", "A namespace ResourceQuota is close to its hard limit and will soon block new pods.", "Open the namespace to see quota usage."},
	"IPExhaustion":               {"IP Exhaustion (CNI)", "The pod was scheduled but the CNI could not assign an IP — the node/subnet pool is exhausted.", "Free IPs, scale the subnet/ENI pool, or move the pod to a node with capacity."},
	"SandboxCreationFailed":      {"Sandbox Creation Failed", "The kubelet could not create the pod sandbox.", "Check kubelet/CNI events on the node."},
	"VolumeMount":                {"Volume Mount Failed", "The pod was scheduled but a volume could not be mounted.", "Check the PVC/PV binding and the CSI driver on the node."},
	"VolumeAttach":               {"Volume Attach Failed", "A volume could not be attached to the node.", "Check the CSI driver and cloud-provider attach limits."},
	"VolumeMultiAttach":          {"Volume Multi-Attach", "The volume is still attached to another node — a RWO volume cannot attach in two places.", "Wait for the old pod to terminate, or cordon/drain the stale node."},
	"PodSecurityViolation":       {"Pod Security Violation", "Pod Security Admission rejected the pod template at admission.", "Align the pod securityContext with the namespace PSA level."},
	"WebhookDenied":              {"Admission Webhook Denied", "A validating/mutating admission webhook rejected pod creation.", "Check the webhook policy that denied the request."},
	"WebhookUnavailable":         {"Admission Webhook Call Failed", "Pod creation was blocked because an admission webhook call failed.", "Check the reported error, webhook connectivity, TLS, and backend health."},
	"Evicted":                    {"Pod Evicted", "Pod was evicted from the node (usually due to resource pressure).", "Check node resource usage and set appropriate resource requests."},
}

// topoNodeTip is what resting on a card says: what the card has no room for.
func topoNodeTip(n TopoNode, audit auditBadge, act nodeActivity) string {
	lines := []string{refLabel(n.Kind, n.namespace(), n.Name)}
	if act.note != "" {
		lines = append(lines, act.note)
	}
	if s := n.text("statusIssue"); s != "" {
		if is, ok := topoIssues[s]; ok {
			lines = append(lines, is.title+": "+is.text, is.action)
		} else {
			lines = append(lines, s)
		}
	}
	if ports := n.servicePorts(); n.Kind == "Service" && len(ports) > 1 {
		for _, p := range ports {
			s := fmt.Sprint(p.port)
			if p.name != "" {
				s = p.name + " " + s
			}
			if p.target != "" && p.target != fmt.Sprint(p.port) {
				s += " → " + p.target
			}
			if p.proto != "" {
				s += " (" + p.proto + ")"
			}
			lines = append(lines, s)
		}
	}
	if d := n.list("mappedDomains"); n.Kind == "KnativeService" && len(d) > 0 {
		lines = append(lines, d...)
		if u := n.text("url"); u != "" && u != n.text("internalUrl") {
			lines = append(lines, "Service URL: "+u)
		}
		if u := n.text("internalUrl"); u != "" {
			lines = append(lines, "Internal: "+u)
		}
	}
	if n.Kind == "KnativeService" && n.text("visibility") == "cluster-local" {
		lines = append(lines, "Reachable only inside the cluster, so it has no Internet edge")
	}
	switch n.text("policyStatus") {
	case "protected":
		lines = append(lines, "Protected by NetworkPolicy")
	case "unprotected":
		lines = append(lines, "No NetworkPolicy coverage")
	}
	if run := n.text("earlierJobRun"); run != "" {
		lines = append(lines, "Earlier run of Job "+run)
	}
	lines = append(lines, audit.messages...)
	return strings.Join(lines, "\n")
}

// auditBadge counts the findings that say an object is broken.
type auditBadge struct {
	high, medium int
	messages     []string
}

func auditBadges(r AuditResults) map[string]auditBadge {
	out := map[string]auditBadge{}
	for _, sev := range []string{"danger", "warning"} {
		for _, f := range r.Findings {
			if f.Severity != sev || !r.Checks[f.CheckID].BadgeWorthy {
				continue
			}
			key := f.Group + "|" + f.Kind + "|" + f.Namespace + "|" + f.Name
			b := out[key]
			if sev == "danger" {
				b.high++
			} else {
				b.medium++
			}
			b.messages = append(b.messages, cond(sev == "danger", "High: ", "Medium: ")+f.Message)
			out[key] = b
		}
	}
	return out
}
