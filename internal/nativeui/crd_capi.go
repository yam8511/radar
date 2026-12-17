package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

const (
	capiGroup      = "cluster.x-k8s.io"
	capiInfraGroup = "infrastructure.cluster.x-k8s.io"
	capiOwnedLabel = "topology.cluster.x-k8s.io/owned"
)

// capiGroups are where a ClusterClass topology owns objects.
var capiGroups = []string{capiGroup, "bootstrap.cluster.x-k8s.io", "controlplane.cluster.x-k8s.io", capiInfraGroup}

var capiKinds = capiViews(map[string]kindView{
	"cluster.x-k8s.io/clusters":            {status: capiPhase, cells: capiClusterCells, sections: capiClusterSections, live: capiKubeconfig},
	"cluster.x-k8s.io/machines":            {status: capiPhase, cells: capiMachineCells, sections: capiMachineSections},
	"cluster.x-k8s.io/machinedeployments":  {status: capiPhase, cells: capiDeploymentCells, sections: capiDeploymentSections},
	"cluster.x-k8s.io/machinesets":         {status: capiPhase, cells: capiSetCells, sections: capiSetSections},
	"cluster.x-k8s.io/machinepools":        {status: capiPhase, cells: capiSetCells, sections: capiPoolSections},
	"cluster.x-k8s.io/clusterclasses":      {status: capiReady, cells: capiStatusCell, sections: capiClassSections},
	"cluster.x-k8s.io/machinehealthchecks": {status: capiReady, cells: capiHealthCheckCells, sections: capiHealthCheckSections},
	"cluster.x-k8s.io/machinedrainrules":   {sections: capiDrainRuleSections},

	"controlplane.cluster.x-k8s.io/kubeadmcontrolplanes": {status: capiReady, cells: capiControlPlaneCells, sections: capiControlPlaneSections},
	"bootstrap.cluster.x-k8s.io/kubeadmconfigs":          {sections: capiKubeadmSections},
	"bootstrap.cluster.x-k8s.io/kubeadmconfigtemplates":  {sections: capiKubeadmSections},
})

func init() {
	shapeViews = append(shapeViews, func(obj map[string]any) (kindView, bool) {
		if !capiTopologyOwned(obj) {
			return kindView{}, false
		}
		return capiTopologyView(kindView{}), true
	})
}

func capiViews(kinds map[string]kindView) map[string]kindView {
	for key, v := range kinds {
		kinds[key] = capiTopologyView(v)
	}
	return kinds
}

// capiTopologyView adds the notice of a ClusterClass topology, and draws the
// conditions itself: the v1beta2 ones live under their own field.
func capiTopologyView(v kindView) kindView {
	inner := v.sections
	v.ownConditions = true
	v.sections = func(obj map[string]any, now time.Time) []Section {
		var out []Section
		if capiTopologyOwned(obj) {
			out = append(out, alertSection(ToneDegraded,
				"Topology-controlled — this resource is managed by ClusterClass. Manual changes will be reconciled back.", ""))
		}
		if inner == nil {
			out = append(out, genericSections(obj)...)
		} else {
			out = append(out, inner(obj, now)...)
		}
		return infraShown(append(out, infraConditions(capiConditions(obj), capiConditionTone))...)
	}
	return v
}

func capiTopologyOwned(obj map[string]any) bool {
	labels, _ := dig(obj, "metadata", "labels").(map[string]any)
	if _, owned := labels[capiOwnedLabel]; !owned {
		return false
	}
	return slices.Contains(capiGroups, infraGroupOf(str(obj, "apiVersion")))
}

// infraGroupOf is the API group of an apiVersion, "" for the core one.
func infraGroupOf(apiVersion string) string {
	group, _, versioned := strings.Cut(apiVersion, "/")
	return cond(versioned, group, "")
}

func infraShown(sections ...Section) []Section {
	return slices.DeleteFunc(sections, func(s Section) bool { return s.empty() })
}

// infraConditions is the conditions table with a kind's own reading of what
// each one means. tone returns false for the usual reading.
func infraConditions(conds []map[string]any, tone func(c map[string]any) (Tone, bool)) Section {
	raw := make([]any, 0, len(conds))
	for _, c := range conds {
		raw = append(raw, c)
	}
	s := conditionsSection(map[string]any{"status": map[string]any{"conditions": raw}})
	if s == nil {
		return Section{}
	}
	for i, c := range conds {
		if t, own := tone(c); own {
			s.Grid.Tones[i] = t
		}
	}
	return *s
}

// infraGrid is a section of rows, nothing without any.
func infraGrid(title string, columns []string, rows [][]string) Section {
	if len(rows) == 0 {
		return Section{}
	}
	for _, r := range rows {
		for i := range r {
			r[i] = orDefault(r[i], "-")
		}
	}
	return Section{Title: title, Grid: &Grid{Columns: columns, Rows: rows, ToneCol: -1}}
}

// infraTags is a section of chips, nothing without any.
func infraTags(title string, tags []string) Section { return Section{Title: title, Tags: tags} }

// infraDash is a value the web UI shows as "-" when the object has none.
func infraDash(obj map[string]any, path ...string) string { return orDefault(val(obj, path...), "-") }

// infraCount is a number that reads 0 when the controller has not set it.
func infraCount(obj map[string]any, path ...string) string { return fmt.Sprint(n64(obj, path...)) }

func infraMono(label, value string) Field { return Field{Label: label, Value: value, Mono: true} }

// infraRef links to what a reference with an apiVersion or an apiGroup names,
// as "Kind/name".
func infraRef(obj map[string]any, label string, path ...string) Field {
	ref, _ := dig(obj, path...).(map[string]any)
	kind := str(ref, "kind")
	if kind == "" {
		return Field{Label: label}
	}
	f := refFact(label, kind, firstNonEmpty(infraGroupOf(str(ref, "apiVersion")), str(ref, "apiGroup")),
		firstNonEmpty(str(ref, "namespace"), str(obj, "metadata", "namespace")), str(ref, "name"))
	f.Value = kind + "/" + str(ref, "name")
	return f
}

func capiConditions(obj map[string]any) []map[string]any {
	if _, ok := dig(obj, "status", "v1beta2", "conditions").([]any); ok {
		return list(obj, "status", "v1beta2", "conditions")
	}
	return list(obj, "status", "conditions")
}

// capiConditionTone reads the conditions that name an activity: False is the
// usual state of those, not a failure.
func capiConditionTone(c map[string]any) (Tone, bool) {
	switch str(c, "type") {
	case "Deleting", "Paused", "ScalingUp", "ScalingDown", "RollingOut", "Remediating":
		return ToneNeutral, str(c, "status") != "Unknown"
	}
	return ToneNeutral, false
}

// infraCondition is the first condition of the first type there is one of.
func infraCondition(conds []map[string]any, types ...string) map[string]any {
	for _, t := range types {
		for _, c := range conds {
			if str(c, "type") == t {
				return c
			}
		}
	}
	return nil
}

func capiReady(obj map[string]any) (string, Tone) {
	ready := infraCondition(capiConditions(obj), "Ready", "Available")
	switch str(ready, "status") {
	case "True":
		return "Ready", ToneHealthy
	case "False":
		return firstNonEmpty(str(ready, "reason"), "NotReady"), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func capiPhase(obj map[string]any) (string, Tone) {
	phase := strings.ToLower(str(obj, "status", "phase"))
	switch phase {
	case "provisioned", "running", "scaled":
		return capital(phase), ToneHealthy
	case "provisioning", "pending", "scaling", "upgrading", "deleting":
		return capital(phase), ToneDegraded
	case "failed":
		return "Failed", ToneUnhealthy
	}
	return capiReady(obj)
}

// capiProblem is an alert whose message may fold several findings into one,
// as "* Foo: bar * Baz: qux", which reads as a list.
func capiProblem(tone Tone, title, text string) Section {
	s := issueAlert(tone, title, text)
	if items := capiMessageItems(text); items != nil {
		s.Alert.Text, s.Alert.Items = "", items
	}
	return s
}

func capiMessageItems(text string) []string {
	if !strings.Contains(text, "*") {
		return nil
	}
	var items []string
	for s := range strings.SplitSeq(text, "*") {
		if s = strings.TrimSpace(s); s != "" {
			items = append(items, s)
		}
	}
	return cond(len(items) > 1, items, nil)
}

// capiNotReady says what the Ready condition does, nothing while the object
// is not failing.
func capiNotReady(obj map[string]any, status func(map[string]any) (string, Tone), title, fallback string) Section {
	if _, tone := status(obj); tone != ToneUnhealthy {
		return Section{}
	}
	return issueAlert(ToneUnhealthy, title, firstNonEmpty(str(infraCondition(capiConditions(obj), "Ready"), "message"), fallback))
}

func capiSince(obj map[string]any, now time.Time, types ...string) Field {
	return kv("Since", whenText(str(infraCondition(capiConditions(obj), types...), "lastTransitionTime"), now))
}

func capiClusterOf(obj map[string]any) string {
	return firstNonEmpty(strMap(obj, "metadata", "labels")[capiGroup+"/cluster-name"], str(obj, "spec", "clusterName"), "-")
}

func capiClusterLink(obj map[string]any, name string) Field {
	if name == "-" {
		return kv("Cluster", name)
	}
	return refFact("Cluster", "Cluster", capiGroup, str(obj, "metadata", "namespace"), name)
}

func capiProvider(kind string) string {
	k := strings.ToLower(kind)
	for _, p := range [][2]string{{"aws", "AWS"}, {"ec2", "AWS"}, {"gcp", "GCP"}, {"gce", "GCP"}, {"azure", "Azure"}, {"aks", "Azure"},
		{"vsphere", "vSphere"}, {"docker", "Docker"}, {"metal", "Bare Metal"}, {"byoh", "Bare Metal"}} {
		if strings.HasPrefix(k, p[0]) {
			return p[1]
		}
	}
	return kind
}

type capiInstance struct{ provider, region, id string }

// capiProviderID reads where a machine runs from its spec.providerID.
func capiProviderID(id string) (capiInstance, bool) {
	if id == "" {
		return capiInstance{}, false
	}
	scheme, rest, ok := strings.Cut(id, "://")
	if !ok {
		name, _, _ := strings.Cut(id, ":")
		return capiInstance{provider: firstNonEmpty(name, "Unknown")}, true
	}
	rest = strings.TrimPrefix(rest, "/")
	parts := strings.Split(rest, "/")
	at := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	after := func(name string) string {
		if i := slices.Index(parts, name); i >= 0 {
			return at(i + 1)
		}
		return ""
	}
	switch scheme {
	case "aws":
		return capiInstance{"AWS", at(0), at(1)}, true
	case "gce":
		return capiInstance{"GCP", at(1), at(2)}, true
	case "azure":
		return capiInstance{"Azure", after("resourceGroups"), after("virtualMachines")}, true
	case "vsphere":
		return capiInstance{provider: "vSphere", id: rest}, true
	case "docker":
		return capiInstance{provider: "Docker", id: rest}, true
	}
	return capiInstance{provider: scheme}, true
}

// capiEndpoint is host:port, without the port when it is hidden.
func capiEndpoint(obj map[string]any, hidden int64, path ...string) string {
	at, _ := dig(obj, path...).(map[string]any)
	host, port := str(at, "host"), n64(at, "port")
	if host == "" || port == 0 || port == hidden {
		return host
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// --- Clusters ---

func capiClass(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "topology", "classRef", "name"), str(obj, "spec", "topology", "class"))
}

// capiClusterReplicas is ready over desired, or the older contract's yes or
// no where that is all the object says.
func capiClusterReplicas(obj map[string]any, part, flag string) string {
	if desired, ok := num(obj, "status", part, "desiredReplicas"); ok {
		return fmt.Sprintf("%d/%d", n64(obj, "status", part, "readyReplicas"), desired)
	}
	if ready, isBool := dig(obj, "status", flag).(bool); isBool {
		return cond(ready, "Ready", "NotReady")
	}
	return ""
}

func capiClusterCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["phase"] = badgeCell(capiPhase(obj))
	r.cells["provider"] = plainCell(capiProvider(str(obj, "spec", "infrastructureRef", "kind")))
	r.cells["class"] = plainCell(capiClass(obj))
	r.cells["cpReplicas"] = plainCell(capiClusterReplicas(obj, "controlPlane", "controlPlaneReady"))
	r.cells["workerReplicas"] = plainCell(capiClusterReplicas(obj, "workers", "workersReady"))
	r.cells["version"] = plainCell(str(obj, "spec", "topology", "version"))
}

func capiClusterSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	if dig(obj, "spec", "paused") == true {
		out = append(out, alertSection(ToneDegraded, "Cluster Paused",
			"Reconciliation is paused. Infrastructure and machine changes will not be applied until resumed."))
	}
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	if _, tone := capiPhase(obj); tone == ToneUnhealthy {
		ready := infraCondition(capiConditions(obj), "Ready", "Available")
		out = append(out, capiProblem(ToneUnhealthy, "Cluster Not Ready", firstNonEmpty(str(ready, "message"), "Cluster is in "+phase+" state.")))
	}
	replicas := func(label, part string, fallback ...string) Field {
		desired, ok := num(obj, "status", part, "desiredReplicas")
		if !ok && len(fallback) > 0 {
			desired, ok = num(obj, fallback...)
		}
		if !ok {
			return Field{Label: label}
		}
		ready, set := num(obj, "status", part, "readyReplicas")
		if !set {
			ready = n64(obj, "status", part, "replicas")
		}
		return kv(label, fmt.Sprintf("%d/%d ready", ready, desired))
	}
	class := capiClass(obj)
	classNS := str(obj, "spec", "topology", "classNamespace")
	if str(obj, "spec", "topology", "classRef", "name") != "" {
		classNS = str(obj, "spec", "topology", "classRef", "namespace")
	}
	topology := Section{}
	if class != "" {
		topology = factSection("Topology", refFact("Class", "ClusterClass", capiGroup, firstNonEmpty(classNS, str(obj, "metadata", "namespace")), class),
			kv("Version", str(obj, "spec", "topology", "version")), kv("CP Replicas", val(obj, "spec", "topology", "controlPlane", "replicas")))
	}
	var workers [][]string
	for _, md := range list(obj, "spec", "topology", "workers", "machineDeployments") {
		workers = append(workers, []string{str(md, "class"), str(md, "name"), val(md, "replicas")})
	}
	return append(out,
		factSection("Overview",
			kv("Phase", phase), kv("Version", infraDash(obj, "spec", "topology", "version")),
			kv("Provider", capiProvider(str(obj, "spec", "infrastructureRef", "kind"))), kv("Cluster Class", class),
			kv("Control Plane Endpoint", capiEndpoint(obj, 0, "spec", "controlPlaneEndpoint")), capiSince(obj, now, "Ready", "Available")),
		factSection("Replicas",
			replicas("Control Plane", "controlPlane", "spec", "topology", "controlPlane", "replicas"), replicas("Workers", "workers")),
		factSection("References",
			infraRef(obj, "Control Plane", "spec", "controlPlaneRef"), infraRef(obj, "Infrastructure", "spec", "infrastructureRef")),
		topology,
		infraGrid("Worker MachineDeployments", []string{"Class", "Name", "Replicas"}, workers))
}

type capiKubeconfigState struct{ saving bool }

// capiKubeconfig saves the workload cluster's kubeconfig to a file the user
// picks; it never shows it.
func capiKubeconfig(a *App, c *ui.Context, p *palette, d *detailState) {
	st, _ := d.live.(*capiKubeconfigState)
	if st == nil {
		st = &capiKubeconfigState{}
		d.live = st
	}
	ui.Column(c).Gap(8).Children(func() {
		factsHeading(c, p, lucide.Download(), "Kubeconfig")
		if !inlineLink(c, p, cond(st.saving, "Downloading...", "Download")) || st.saving {
			return
		}
		st.saving = true
		path := "/capi/clusters/" + url.PathEscape(d.namespace) + "/" + url.PathEscape(d.name) + "/kubeconfig"
		a.saveFile(d.name+"-kubeconfig.yaml", "the kubeconfig", func() { st.saving = false }, func() (string, error) {
			var raw rawOut
			err := a.client.do(context.Background(), http.MethodGet, path, nil, &raw)
			return string(raw.data), err
		})
	})
}

// --- Machines ---

func capiIsControlPlane(obj map[string]any) bool {
	labels := strMap(obj, "metadata", "labels")
	_, marked := labels[capiGroup+"/control-plane"]
	return marked || labels[capiGroup+"/control-plane-name"] != ""
}

func capiMachineCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["phase"] = badgeCell(capiPhase(obj))
	r.cells["cluster"] = plainCell(capiClusterOf(obj))
	r.cells["role"] = cond(capiIsControlPlane(obj), hueBadge("Control Plane", "violet"), hueBadge("Worker", "blue"))
	r.cells["node"] = plainCell(str(obj, "status", "nodeRef", "name"))
	r.cells["version"] = plainCell(str(obj, "spec", "version"))
}

func capiMachineSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	conds := capiConditions(obj)
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	var failing map[string]any
	for _, c := range conds {
		if str(c, "status") == "False" && slices.Contains([]string{"BootstrapReady", "InfrastructureReady", "NodeHealthy", "Ready"}, str(c, "type")) {
			failing = c
			break
		}
	}
	if _, tone := capiPhase(obj); tone == ToneUnhealthy {
		out = append(out, capiProblem(ToneUnhealthy, "Machine Not Ready",
			firstNonEmpty(str(failing, "message"), str(infraCondition(conds, "Ready"), "message"), "Machine is in "+phase+" state.")))
	} else if failing != nil {
		typ := str(failing, "type")
		s := capiProblem(ToneDegraded, typ+": "+firstNonEmpty(str(failing, "reason"), "False"),
			firstNonEmpty(str(failing, "message"), "Condition "+typ+" is False."))
		s.Alert.UnlessIssues = false
		out = append(out, s)
	}
	id := str(obj, "spec", "providerID")
	where, parsed := capiProviderID(id)
	provider := where.provider
	if kind := str(obj, "spec", "infrastructureRef", "kind"); kind != "" {
		provider = capiProvider(kind)
	}
	infra, info, node := Section{}, Section{}, Section{}
	if parsed {
		infra = factSection("Infrastructure", kv("Zone / Region", where.region), kv("Instance ID", where.id), infraMono("Provider ID", id))
	}
	if str(obj, "status", "nodeInfo", "kubeletVersion") != "" {
		at := func(label, key string) Field { return kv(label, str(obj, "status", "nodeInfo", key)) }
		info = factSection("Node Info", at("OS Image", "osImage"), at("Architecture", "architecture"), at("Kernel", "kernelVersion"),
			at("Container Runtime", "containerRuntimeVersion"), at("Kubelet", "kubeletVersion"))
	}
	if name := str(obj, "status", "nodeRef", "name"); name != "" {
		node = factSection("Node", refFact("Name", "Node", "", "", name), kv("UID", str(obj, "status", "nodeRef", "uid")))
	}
	return append(out,
		factSection("Overview", kv("Phase", phase), kv("Role", cond(capiIsControlPlane(obj), "Control Plane", "Worker")),
			capiClusterLink(obj, capiClusterOf(obj)), kv("Version", infraDash(obj, "spec", "version")), kv("Provider", provider),
			kv("Failure Domain", str(obj, "spec", "failureDomain")), capiSince(obj, now, "Ready")),
		infra, node,
		factSection("References", infraRef(obj, "Bootstrap", "spec", "bootstrap", "configRef"), infraRef(obj, "Infrastructure", "spec", "infrastructureRef")),
		capiAddresses(obj), info)
}

func capiAddresses(obj map[string]any) Section {
	var rows [][]string
	for _, a := range list(obj, "status", "addresses") {
		rows = append(rows, []string{str(a, "type"), str(a, "address")})
	}
	return infraGrid("Addresses", []string{"Type", "Address"}, rows)
}

// --- MachineDeployments, MachineSets, MachinePools ---

func capiReadyOf(obj map[string]any) string {
	return fmt.Sprintf("%d/%d", n64(obj, "status", "readyReplicas"), n64(obj, "spec", "replicas"))
}

func capiUpToDate(obj map[string]any) int64 {
	if n, ok := num(obj, "status", "upToDateReplicas"); ok {
		return n
	}
	return n64(obj, "status", "updatedReplicas")
}

func capiReplicas(obj map[string]any, available int64) Section {
	return factSection("Replicas", kv("Desired", infraCount(obj, "spec", "replicas")), kv("Ready", infraCount(obj, "status", "readyReplicas")),
		kv("Available", fmt.Sprint(available)), kv("Up-to-date", fmt.Sprint(capiUpToDate(obj))))
}

func capiTemplate(obj map[string]any) Section {
	return factSection("Machine Template",
		infraRef(obj, "Infrastructure", "spec", "template", "spec", "infrastructureRef"),
		infraRef(obj, "Bootstrap", "spec", "template", "spec", "bootstrap", "configRef"))
}

func capiMachinesHint(obj map[string]any, label string) Section {
	return Section{Note: "Machines with label " + capiGroup + "/" + label + "=" + str(obj, "metadata", "name")}
}

func capiSetCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["phase"] = badgeCell(capiPhase(obj))
	r.cells["cluster"] = plainCell(capiClusterOf(obj))
	r.cells["ready"] = plainCell(capiReadyOf(obj))
}

func capiDeploymentCells(obj map[string]any, r *Row, now time.Time) {
	capiSetCells(obj, r, now)
	r.cells["upToDate"] = numCell(capiUpToDate(obj))
	r.cells["version"] = plainCell(str(obj, "spec", "template", "spec", "version"))
}

func capiDeploymentSections(obj map[string]any, now time.Time) []Section {
	paused, strategy := Section{}, Section{}
	if dig(obj, "spec", "paused") == true {
		paused = alertSection(ToneDegraded, "MachineDeployment Paused", "Reconciliation is paused. Changes will not be applied until resumed.")
	}
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	if typ := str(obj, "spec", "strategy", "type"); typ != "" {
		strategy = factSection("Strategy", kv("Type", typ), kv("Max Surge", val(obj, "spec", "strategy", "rollingUpdate", "maxSurge")),
			kv("Max Unavailable", val(obj, "spec", "strategy", "rollingUpdate", "maxUnavailable")))
	}
	return []Section{
		paused,
		capiNotReady(obj, capiPhase, "MachineDeployment Not Ready", "MachineDeployment is in "+phase+" state."),
		factSection("Overview", kv("Phase", phase), capiClusterLink(obj, capiClusterOf(obj)),
			kv("Version", infraDash(obj, "spec", "template", "spec", "version")), capiSince(obj, now, "Ready")),
		capiReplicas(obj, n64(obj, "status", "availableReplicas")), strategy, capiTemplate(obj), capiMachinesHint(obj, "deployment-name"),
	}
}

func capiSetSections(obj map[string]any, now time.Time) []Section {
	return []Section{
		capiNotReady(obj, capiPhase, "MachineSet Not Ready", "MachineSet is not ready."),
		factSection("Overview", capiClusterLink(obj, capiClusterOf(obj)), kv("Delete Policy", firstNonEmpty(str(obj, "spec", "deletePolicy"), "Random")),
			kv("Min Ready Seconds", val(obj, "spec", "minReadySeconds")), capiSince(obj, now, "Ready")),
		capiReplicas(obj, n64(obj, "status", "availableReplicas")), capiTemplate(obj), capiMachinesHint(obj, "set-name"),
	}
}

// capiNamedCluster prefers the spec, for kinds whose label may be missing.
func capiNamedCluster(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "clusterName"), capiClusterOf(obj))
}

func capiPoolSections(obj map[string]any, now time.Time) []Section {
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	return []Section{
		capiNotReady(obj, capiPhase, "MachinePool Not Ready", "MachinePool is in "+phase+" state."),
		factSection("Overview", kv("Phase", phase), capiClusterLink(obj, capiNamedCluster(obj)),
			kv("Min Ready Seconds", val(obj, "spec", "minReadySeconds")), capiSince(obj, now, "Ready")),
		factSection("Replicas", kv("Desired", infraCount(obj, "spec", "replicas")), kv("Ready", infraCount(obj, "status", "readyReplicas"))),
		capiTemplate(obj),
	}
}

// --- KubeadmControlPlanes and kubeadm configs ---

func capiInitialized(obj map[string]any) bool {
	if v, ok := dig(obj, "status", "initialization", "controlPlaneInitialized").(bool); ok {
		return v
	}
	return dig(obj, "status", "initialized") == true
}

func capiControlPlaneCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["cluster"] = plainCell(capiClusterOf(obj))
	r.cells["ready"] = plainCell(capiReadyOf(obj))
	r.cells["initialized"] = cond(capiInitialized(obj), badgeCell("Yes", ToneHealthy), badgeCell("No", ToneDegraded))
	r.cells["version"] = plainCell(str(obj, "spec", "version"))
}

func capiControlPlaneSections(obj map[string]any, now time.Time) []Section {
	available, ok := num(obj, "status", "availableReplicas")
	if !ok {
		available = n64(obj, "status", "readyReplicas")
	}
	rolling := dig(obj, "spec", "rolloutStrategy") != nil || dig(obj, "spec", "upgradeAfter") != nil
	template, last := Section{}, Section{}
	if str(obj, "spec", "machineTemplate", "infrastructureRef", "kind") != "" {
		at := func(label, key string) Field { return kv(label, val(obj, "spec", "machineTemplate", key)) }
		template = factSection("Machine Template", infraRef(obj, "Infrastructure", "spec", "machineTemplate", "infrastructureRef"),
			at("Node Drain Timeout", "nodeDrainTimeout"), at("Volume Detach Timeout", "nodeVolumeDetachTimeout"), at("Deletion Timeout", "nodeDeletionTimeout"))
	}
	if m, _ := dig(obj, "status", "lastRemediation").(map[string]any); m != nil {
		last = factSection("Last Remediation", kv("Machine", infraDash(m, "machine")), kv("Retry Count", infraCount(m, "retryCount")),
			kv("Time", whenText(str(m, "timestamp"), now)))
	}
	return []Section{
		capiNotReady(obj, capiReady, "Control Plane Not Ready", "KubeadmControlPlane is not ready."),
		factSection("Overview", capiClusterLink(obj, capiClusterOf(obj)), kv("Version", infraDash(obj, "spec", "version")),
			kv("Initialized", yesNo(capiInitialized(obj))), kv("Update Strategy", cond(rolling, "RollingUpdate", "")), capiSince(obj, now, "Ready")),
		capiReplicas(obj, available), template,
		factSection("Kubeadm Config", kv("Cert SANs", strings.Join(texts(obj, "spec", "kubeadmConfigSpec", "clusterConfiguration", "certSANs"), ", "))),
		last, capiMachinesHint(obj, "control-plane-name"),
	}
}

// capiKubeadmSections leaves the contents of files out: they carry keys and
// tokens as often as configuration.
func capiKubeadmSections(obj map[string]any, _ time.Time) []Section {
	spec, _ := dig(obj, "spec", "template", "spec").(map[string]any)
	if spec == nil {
		spec, _ = obj["spec"].(map[string]any)
	}
	ready := Field{Label: "Ready"}
	if v, ok := dig(obj, "status", "ready").(bool); ok {
		ready.Value = yesNo(v)
	}
	args := Section{Title: "API Server Extra Args"}
	// A map in v1beta1, a list of names and values in v1beta2.
	extra := strMap(spec, "clusterConfiguration", "apiServer", "extraArgs")
	for _, a := range list(spec, "clusterConfiguration", "apiServer", "extraArgs") {
		extra[str(a, "name")] = val(a, "value")
	}
	for _, p := range pairs(extra) {
		k, v, _ := strings.Cut(p, "=")
		args.Fields = append(args.Fields, kv(k, v))
	}
	var files [][]string
	for _, f := range list(spec, "files") {
		files = append(files, []string{str(f, "path"), str(f, "owner"), str(f, "permissions")})
	}
	return []Section{
		factSection("Overview", ready, refFact("Data Secret", "Secret", "", str(obj, "metadata", "namespace"), str(obj, "status", "dataSecretName"))),
		infraTags("Cert SANs", texts(spec, "clusterConfiguration", "certSANs")), args,
		infraGrid("Files", []string{"Path", "Owner", "Permissions"}, files),
		{Title: "Pre-Kubeadm Commands", Code: strings.Join(texts(spec, "preKubeadmCommands"), "\n")},
		{Title: "Post-Kubeadm Commands", Code: strings.Join(texts(spec, "postKubeadmCommands"), "\n")},
	}
}

// --- ClusterClasses, MachineHealthChecks, MachineDrainRules ---

func capiStatusCell(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(capiReady(obj))
}

func capiClassSections(obj map[string]any, _ time.Time) []Section {
	// v1beta2 names the reference templateRef, and puts it beside the class.
	refOf := func(m map[string]any, path ...string) (kind, name string) {
		at, _ := dig(m, path...).(map[string]any)
		for _, key := range []string{"ref", "templateRef"} {
			if k := str(at, key, "kind"); k != "" {
				return k, str(at, key, "name")
			}
		}
		return "", ""
	}
	named := func(m map[string]any, path ...string) string {
		kind, name := refOf(m, path...)
		return cond(kind != "", kind+"/"+name, "")
	}
	kindOf := func(m map[string]any, part string) string {
		inTemplate, _ := refOf(m, "template", part)
		beside, _ := refOf(m, part)
		return firstNonEmpty(inTemplate, beside)
	}
	workers := func(key string) [][]string {
		var rows [][]string
		for _, w := range list(obj, "spec", "workers", key) {
			rows = append(rows, []string{str(w, "class"), kindOf(w, "infrastructure"), kindOf(w, "bootstrap")})
		}
		return rows
	}
	var vars, patches [][]string
	for _, v := range list(obj, "spec", "variables") {
		vars = append(vars, []string{str(v, "name"), yesNo(dig(v, "required") == true), str(v, "schema", "openAPIV3Schema", "type")})
	}
	for _, p := range list(obj, "spec", "patches") {
		patches = append(patches, []string{str(p, "name"), fmt.Sprint(len(list(p, "definitions"))), str(p, "enabledIf")})
	}
	plane, control := named(obj, "spec", "controlPlane"), Section{}
	if plane != "" {
		checked := dig(obj, "spec", "controlPlane", "machineHealthCheck") != nil || dig(obj, "spec", "controlPlane", "healthCheck") != nil
		control = factSection("Control Plane", kv("Template", plane), kv("Health Check", cond(checked, "Configured", "")))
	}
	columns := []string{"Class", "Infra Template", "Bootstrap Template"}
	return []Section{
		factSection("Overview", kv("Infrastructure Template", named(obj, "spec", "infrastructure")), kv("Control Plane Template", plane),
			kv("CP Machine Infra", named(obj, "spec", "controlPlane", "machineInfrastructure")),
			kv("Variables", fmt.Sprint(len(vars))), kv("Patches", fmt.Sprint(len(patches)))),
		control,
		infraGrid("MachineDeployment Classes", columns, workers("machineDeployments")),
		infraGrid("MachinePool Classes", columns, workers("machinePools")),
		infraGrid("Variables", []string{"Name", "Required", "Schema Type"}, vars),
		infraGrid("Patches", []string{"Name", "Definitions", "Enabled If"}, patches),
	}
}

func capiHealthy(obj map[string]any) string {
	return fmt.Sprintf("%d/%d", n64(obj, "status", "currentHealthy"), n64(obj, "status", "expectedMachines"))
}

func capiHealthCheckCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["cluster"] = plainCell(capiNamedCluster(obj))
	r.cells["healthy"] = plainCell(capiHealthy(obj))
}

func capiHealthCheckSections(obj map[string]any, _ time.Time) []Section {
	rules := func(title, key string) Section {
		var rows [][]string
		for _, u := range list(obj, "spec", key) {
			rows = append(rows, []string{str(u, "type"), str(u, "status"), val(u, "timeout")})
		}
		return infraGrid(title, []string{"Type", "Status", "Timeout"}, rows)
	}
	selector, _ := dig(obj, "spec", "selector").(map[string]any)
	template := Section{}
	if ref, _ := dig(obj, "spec", "remediationTemplate").(map[string]any); str(ref, "kind") != "" {
		template = factSection("Remediation Template", kv("Kind", str(ref, "kind")), kv("Name", infraDash(ref, "name")), kv("Namespace", str(ref, "namespace")))
	}
	return []Section{
		capiNotReady(obj, capiReady, "MachineHealthCheck Issue", "MachineHealthCheck has unhealthy machines."),
		factSection("Overview", capiClusterLink(obj, capiNamedCluster(obj)), kv("Expected Machines", infraCount(obj, "status", "expectedMachines")),
			kv("Current Healthy", capiHealthy(obj)), kv("Remediations Allowed", infraCount(obj, "status", "remediationsAllowed")),
			kv("Node Startup Timeout", val(obj, "spec", "nodeStartupTimeout")), kv("Max Unhealthy", val(obj, "spec", "maxUnhealthy")),
			kv("Unhealthy Range", val(obj, "spec", "unhealthyRange"))),
		infraTags("Selector", infraSelector(selector)),
		rules("Unhealthy Conditions", "unhealthyConditions"), rules("Unhealthy Node Conditions", "unhealthyNodeConditions"),
		rules("Unhealthy Machine Conditions", "unhealthyMachineConditions"), template,
	}
}

// infraSelector is a label selector's terms; one without any selects all.
func infraSelector(sel map[string]any) []string {
	if sel == nil {
		return nil
	}
	if s := selectorText(sel); s != "" {
		return strings.Split(s, ", ")
	}
	return []string{"All"}
}

func capiDrainRuleSections(obj map[string]any, _ time.Time) []Section {
	machines := Section{Title: "Machine Selectors"}
	for _, m := range list(obj, "spec", "machines") {
		var parts []string
		for _, f := range [][2]string{{"clusterName", "Cluster: "}, {"namespace", "NS: "}} {
			if n := str(m, f[0]); n != "" {
				parts = append(parts, f[1]+n)
			}
		}
		for _, f := range [][2]string{{"selector", "Machines: "}, {"clusterSelector", "Clusters: "}} {
			if sel, _ := m[f[0]].(map[string]any); sel != nil {
				parts = append(parts, f[1]+strings.Join(infraSelector(sel), ", "))
			}
		}
		if len(parts) > 0 {
			machines.Lines = append(machines.Lines, strings.Join(parts, "  "))
		}
	}
	return []Section{
		factSection("Drain Configuration", kv("Behavior", str(obj, "spec", "drain", "behavior")), kv("Order", val(obj, "spec", "drain", "order"))),
		machines,
	}
}
