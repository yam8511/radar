package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// capiCloudKinds are the AWS, GCP and Azure infrastructure providers.
var capiCloudKinds = capiViews(map[string]kindView{
	"controlplane.cluster.x-k8s.io/awsmanagedcontrolplanes": {status: capiReady, cells: eksPlaneCells, sections: eksPlaneSections},
	capiInfraGroup + "/awsmanagedmachinepools":              {status: capiReady, cells: eksPoolCells, sections: eksPoolSections},
	capiInfraGroup + "/awsmachines":                         {status: awsMachineStatus, cells: awsMachineCells, sections: awsMachineSections},
	capiInfraGroup + "/awsmachinetemplates":                 {cells: awsTemplateCells, sections: awsTemplateSections},
	capiInfraGroup + "/awsmanagedclusters":                  {status: capiReady, cells: awsClusterCells, sections: awsClusterSections},

	capiInfraGroup + "/gcpmanagedcontrolplanes": {status: capiReady, cells: gkePlaneCells, sections: gkePlaneSections},
	capiInfraGroup + "/gcpmanagedmachinepools":  {status: capiReady, cells: gkePoolCells, sections: gkePoolSections},
	capiInfraGroup + "/gcpmachines":             {status: capiReady, cells: gcpMachineCells, sections: gcpMachineSections},
	capiInfraGroup + "/gcpmachinetemplates":     {cells: gcpTemplateCells},
	capiInfraGroup + "/gcpmanagedclusters":      {status: capiReady, cells: gcpClusterCells},

	capiInfraGroup + "/azuremanagedcontrolplanes": {status: capiReady, cells: aksPlaneCells, sections: aksPlaneSections},
	capiInfraGroup + "/azuremanagedmachinepools":  {status: capiReady, cells: aksPoolCells, sections: aksPoolSections},
	capiInfraGroup + "/azuremachines":             {status: capiReady, cells: azureMachineCells, sections: azureMachineSections},
	capiInfraGroup + "/azuremachinetemplates":     {cells: azureTemplateCells},
	capiInfraGroup + "/azuremanagedclusters":      {status: capiReady, cells: capiStatusCell},
})

// infraOnOff is a switch, nothing when it is not set.
func infraOnOff(label string, v any) Field {
	on, ok := v.(bool)
	if !ok {
		return Field{Label: label}
	}
	return kv(label, cond(on, "Enabled", "Disabled"))
}

// capiDomains are the failure domains, a map in v1beta1 and a list in v1beta2.
func capiDomains(obj map[string]any) []string {
	if m, ok := dig(obj, "status", "failureDomains").(map[string]any); ok {
		return slices.Sorted(maps.Keys(m))
	}
	var out []string
	for _, d := range list(obj, "status", "failureDomains") {
		out = append(out, str(d, "name"))
	}
	return out
}

func infraTaints(obj map[string]any, path ...string) Section {
	var rows [][]string
	for _, t := range list(obj, path...) {
		rows = append(rows, []string{str(t, "key"), str(t, "value"), str(t, "effect")})
	}
	return infraGrid("Taints", []string{"Key", "Value", "Effect"}, rows)
}

// --- AWS ---

func eksPlaneCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["eksCluster"] = plainCell(str(obj, "spec", "eksClusterName"))
	r.cells["region"] = plainCell(str(obj, "spec", "region"))
	r.cells["version"] = plainCell(str(obj, "spec", "version"))
}

func eksEndpointAccess(obj map[string]any) string {
	public, private := dig(obj, "spec", "endpointAccess", "public") == true, dig(obj, "spec", "endpointAccess", "private") == true
	switch {
	case public && private:
		return "Public & Private"
	case public:
		return "Public"
	case private:
		return "Private"
	}
	return "-"
}

func eksPlaneSections(obj map[string]any, _ time.Time) []Section {
	identity, vpc := Field{Label: "Identity"}, Section{}
	if n := str(obj, "spec", "identityRef", "name"); n != "" {
		identity.Value = str(obj, "spec", "identityRef", "kind") + "/" + n
	}
	if id := str(obj, "spec", "network", "vpc", "id"); id != "" {
		vpc = factSection("VPC", infraMono("VPC ID", id), kv("CIDR", str(obj, "spec", "network", "vpc", "cidrBlock")))
	}
	var subnets, groups, addons [][]string
	for _, s := range list(obj, "spec", "network", "subnets") {
		subnets = append(subnets, []string{firstNonEmpty(str(s, "id"), str(s, "resourceID")), str(s, "availabilityZone"),
			cond(dig(s, "isPublic") == true, "Public", "Private"), str(s, "cidrBlock")})
	}
	sgs, _ := dig(obj, "status", "networkStatus", "securityGroups").(map[string]any)
	for _, role := range slices.Sorted(maps.Keys(sgs)) {
		groups = append(groups, []string{role, str(sgs, role, "id"), str(sgs, role, "name")})
	}
	installed := map[string]map[string]any{}
	for _, s := range list(obj, "status", "addons") {
		installed[str(s, "name")] = s
	}
	var tones []Tone
	for _, s := range list(obj, "spec", "addons") {
		st := installed[str(s, "name")]
		state := firstNonEmpty(str(st, "status"), "Unknown")
		addons = append(addons, []string{str(s, "name"), firstNonEmpty(str(st, "currentVersion"), str(st, "version"), str(s, "version")), state})
		tones = append(tones, cond(state == "ACTIVE", ToneHealthy, cond(state == "DEGRADED", ToneUnhealthy, ToneNeutral)))
	}
	addonGrid := infraGrid("EKS Addons", []string{"Name", "Version", "Status"}, addons)
	if addonGrid.Grid != nil {
		addonGrid.Grid.Tones, addonGrid.Grid.ToneCol = tones, 2
	}
	return []Section{
		capiNotReady(obj, capiReady, "EKS Control Plane Not Ready", "AWSManagedControlPlane is not ready."),
		factSection("Overview", kv("EKS Cluster", infraDash(obj, "spec", "eksClusterName")), kv("Region", infraDash(obj, "spec", "region")),
			kv("Version", infraDash(obj, "spec", "version")), kv("Endpoint Access", eksEndpointAccess(obj)),
			kv("IAM Role", str(obj, "spec", "roleName")), identity),
		vpc,
		infraGrid(fmt.Sprintf("Subnets (%d)", len(subnets)), []string{"ID", "AZ", "Type", "CIDR"}, subnets),
		infraGrid("Security Groups", []string{"Role", "ID", "Name"}, groups),
		infraTags("NAT Gateways", texts(obj, "status", "networkStatus", "natGatewaysIPs")),
		addonGrid,
		infraTags("Failure Domains", capiDomains(obj)),
	}
}

func eksCapacityType(obj map[string]any) (string, bool) {
	t := infraDash(obj, "spec", "capacityType")
	return cond(t == "onDemand", "On-Demand", t), t == "spot"
}

func eksPoolCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["instanceType"] = plainCell(str(obj, "spec", "instanceType"))
	replicas := infraCount(obj, "status", "replicas")
	if most, ok := num(obj, "spec", "scaling", "maxSize"); ok {
		replicas += fmt.Sprintf("/%d", most)
	}
	r.cells["replicas"] = plainCell(replicas)
	typ, spot := eksCapacityType(obj)
	r.cells["capacityType"] = cond(spot, badgeCell(typ, ToneDegraded), hueBadge(typ, "blue"))
}

func eksPoolSections(obj map[string]any, _ time.Time) []Section {
	typ, spot := eksCapacityType(obj)
	return []Section{
		capiNotReady(obj, capiReady, "Managed Machine Pool Not Ready", "AWSManagedMachinePool is not ready."),
		factSection("Overview", kv("Node Group", infraDash(obj, "spec", "eksNodegroupName")),
			kv("Instance Type", infraDash(obj, "spec", "instanceType")), kv("AMI Type", infraDash(obj, "spec", "amiType")),
			toned("Capacity Type", typ, cond(spot, ToneDegraded, ToneNeutral)), kv("IAM Role", str(obj, "spec", "roleName"))),
		factSection("Scaling", kv("Min Size", infraCount(obj, "spec", "scaling", "minSize")), kv("Max Size", infraCount(obj, "spec", "scaling", "maxSize")),
			kv("Current Replicas", infraCount(obj, "status", "replicas")), kv("Max Unavailable", val(obj, "spec", "updateConfig", "maxUnavailable"))),
		infraTags("Subnets", texts(obj, "spec", "subnetIDs")),
		infraTags("Node Labels", pairs(strMap(obj, "spec", "labels"))),
	}
}

func awsStateTone(state string) Tone {
	switch state {
	case "running":
		return ToneHealthy
	case "pending", "stopping", "stopped":
		return ToneDegraded
	case "terminated", "shutting-down":
		return ToneUnhealthy
	}
	return ToneNeutral
}

func awsMachineStatus(obj map[string]any) (string, Tone) {
	state := strings.ToLower(str(obj, "status", "instanceState"))
	tone := awsStateTone(state)
	switch {
	case tone == ToneNeutral:
		return capiReady(obj)
	case state == "pending":
		return "Pending", tone
	case state != "running":
		return state, tone
	}
	if ready := infraCondition(capiConditions(obj), "Ready"); str(ready, "status") == "False" {
		return firstNonEmpty(str(ready, "reason"), "NotReady"), ToneUnhealthy
	}
	return "Running", ToneHealthy
}

func awsMachineCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(awsMachineStatus(obj))
	r.cells["instanceType"] = plainCell(str(obj, "spec", "instanceType"))
	state := infraDash(obj, "status", "instanceState")
	r.cells["instanceState"] = badgeCell(state, awsStateTone(state))
	r.cells["instanceID"] = plainCell(str(obj, "spec", "instanceID")).inMono()
}

func awsMachineSections(obj map[string]any, _ time.Time) []Section {
	state := infraDash(obj, "status", "instanceState")
	return []Section{
		capiNotReady(obj, awsMachineStatus, "AWS Machine Not Ready", "AWSMachine is not ready."),
		factSection("Instance", kv("Instance Type", infraDash(obj, "spec", "instanceType")),
			infraMono("Instance ID", infraDash(obj, "spec", "instanceID")), toned("State", state, awsStateTone(state)),
			infraMono("Provider ID", str(obj, "spec", "providerID"))),
		factSection("Configuration", kv("IAM Profile", str(obj, "spec", "iamInstanceProfile")), kv("SSH Key", str(obj, "spec", "sshKeyName")),
			infraMono("Subnet", str(obj, "spec", "subnet", "id")), kv("Secrets Backend", str(obj, "spec", "cloudInit", "secureSecretsBackend"))),
		capiAddresses(obj),
	}
}

func awsTemplateCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["instanceType"] = plainCell(str(obj, "spec", "template", "spec", "instanceType"))
	var parts []string
	if cpu := val(obj, "status", "capacity", "cpu"); cpu != "" {
		parts = append(parts, cpu+" CPU")
	}
	if mem := val(obj, "status", "capacity", "memory"); mem != "" {
		parts = append(parts, mem)
	}
	r.cells["capacity"] = plainCell(strings.Join(parts, ", "))
}

func awsTemplateSections(obj map[string]any, _ time.Time) []Section {
	spec, _ := dig(obj, "spec", "template", "spec").(map[string]any)
	return []Section{
		factSection("Template Spec", kv("Instance Type", infraDash(spec, "instanceType")), infraMono("Subnet", str(spec, "subnet", "id")),
			kv("IAM Profile", str(spec, "iamInstanceProfile")), kv("SSH Key", str(spec, "sshKeyName"))),
		factSection("Resolved Info", kv("CPU", val(obj, "status", "capacity", "cpu")), kv("Memory", val(obj, "status", "capacity", "memory")),
			kv("Architecture", str(obj, "status", "nodeInfo", "architecture")), kv("OS", str(obj, "status", "nodeInfo", "operatingSystem"))),
	}
}

func awsClusterCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["endpoint"] = plainCell(capiEndpoint(obj, 443, "spec", "controlPlaneEndpoint")).inMono()
}

func awsClusterSections(obj map[string]any, _ time.Time) []Section {
	return []Section{
		capiNotReady(obj, capiReady, "Managed Cluster Not Ready", "AWSManagedCluster is not ready."),
		factSection("Overview", infraMono("Endpoint", capiEndpoint(obj, 443, "spec", "controlPlaneEndpoint"))),
		infraTags("Failure Domains", capiDomains(obj)),
	}
}

// --- GCP ---

func capiGKEName(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "clusterName"), str(obj, "metadata", "name"), "-")
}

func gkeVersion(obj map[string]any) string {
	return firstNonEmpty(str(obj, "status", "version"), str(obj, "spec", "version"))
}

func gkePlaneCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["gkeCluster"] = plainCell(capiGKEName(obj))
	r.cells["project"] = plainCell(str(obj, "spec", "project"))
	r.cells["location"] = plainCell(str(obj, "spec", "location"))
	r.cells["version"] = plainCell(gkeVersion(obj))
}

func gkePlaneSections(obj map[string]any, _ time.Time) []Section {
	var networks []string
	for _, b := range list(obj, "spec", "master_authorized_networks_config", "cidr_blocks") {
		name := str(b, "display_name")
		networks = append(networks, cond(name != "", name+": ", "")+str(b, "cidr_block"))
	}
	return []Section{
		capiNotReady(obj, capiReady, "GKE Control Plane Not Ready", "GCPManagedControlPlane is not ready."),
		factSection("Overview", kv("GKE Cluster", capiGKEName(obj)), kv("Project", infraDash(obj, "spec", "project")),
			kv("Location", infraDash(obj, "spec", "location")), kv("Version", orDefault(gkeVersion(obj), "-")),
			kv("Release Channel", infraDash(obj, "spec", "releaseChannel")), kv("Autopilot", cond(dig(obj, "spec", "enableAutopilot") == true, "Enabled", "")),
			infraMono("Endpoint", firstNonEmpty(capiEndpoint(obj, 443, "spec", "endpoint"), capiEndpoint(obj, 443, "spec", "controlPlaneEndpoint")))),
		factSection("Network", kv("Pod CIDR", str(obj, "spec", "clusterNetwork", "pod", "cidrBlock")),
			kv("Service CIDR", str(obj, "spec", "clusterNetwork", "service", "cidrBlock")), infraOnOff("IP Aliases", dig(obj, "spec", "clusterNetwork", "useIPAliases"))),
		factSection("Services", kv("Logging", str(obj, "spec", "loggingService")), kv("Monitoring", str(obj, "spec", "monitoringService"))),
		infraTags("Authorized Networks", networks),
	}
}

func gkeMachineType(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "machineType"), str(obj, "spec", "instanceType"), "e2-medium")
}

func gkePoolCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["machineType"] = plainCell(gkeMachineType(obj))
	r.cells["replicas"] = numCell(n64(obj, "status", "replicas"))
}

func gkePoolSections(obj map[string]any, _ time.Time) []Section {
	disk := firstNonEmpty(str(obj, "spec", "diskType"), "pd-standard") + " " +
		firstNonEmpty(val(obj, "spec", "diskSizeGb"), val(obj, "spec", "diskSizeGB"), "100") + "GB"
	auto := dig(obj, "spec", "scaling", "enableAutoscaling") != false
	return []Section{
		capiNotReady(obj, capiReady, "GKE Node Pool Not Ready", "GCPManagedMachinePool is not ready."),
		factSection("Overview", kv("Node Pool", firstNonEmpty(str(obj, "spec", "nodePoolName"), str(obj, "metadata", "name"), "-")),
			kv("Machine Type", gkeMachineType(obj)), kv("Disk", disk), kv("Image Type", infraDash(obj, "spec", "imageType")),
			kv("Max Pods/Node", val(obj, "spec", "maxPodsPerNode"))),
		factSection("Scaling", kv("Autoscaling", cond(auto, "Enabled", "Disabled")),
			kv("Min Nodes", cond(auto, infraCount(obj, "spec", "scaling", "minCount"), "")), kv("Max Nodes", cond(auto, infraCount(obj, "spec", "scaling", "maxCount"), "")),
			kv("Current Replicas", infraCount(obj, "status", "replicas"))),
		factSection("Management", infraOnOff("Auto Repair", dig(obj, "spec", "management", "autoRepair")), infraOnOff("Auto Upgrade", dig(obj, "spec", "management", "autoUpgrade"))),
		infraTags("Node Locations", texts(obj, "spec", "nodeLocations")),
		infraTags("Node Labels", pairs(strMap(obj, "spec", "kubernetesLabels"))),
		infraTaints(obj, "spec", "kubernetesTaints"),
	}
}

func capiGCPZone(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "zone"), str(obj, "spec", "failureDomain"))
}

func gcpMachineCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["instanceType"] = plainCell(str(obj, "spec", "instanceType"))
	r.cells["zone"] = plainCell(capiGCPZone(obj))
}

func gcpMachineSections(obj map[string]any, _ time.Time) []Section {
	var disks [][]string
	for _, d := range list(obj, "spec", "additionalDisks") {
		size := val(d, "size")
		disks = append(disks, []string{cond(size != "", size+"GB", ""), str(d, "deviceType")})
	}
	return []Section{
		capiNotReady(obj, capiReady, "GCP Machine Not Ready", "GCPMachine is not ready."),
		factSection("Instance", kv("Instance Type", infraDash(obj, "spec", "instanceType")), kv("Zone", orDefault(capiGCPZone(obj), "-")),
			infraMono("Instance ID", firstNonEmpty(str(obj, "status", "instanceID"), str(obj, "spec", "providerID"), "-")), kv("Image", str(obj, "spec", "image"))),
		infraGrid("Additional Disks", []string{"Size", "Type"}, disks),
	}
}

func gcpTemplateCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["instanceType"] = plainCell(str(obj, "spec", "template", "spec", "instanceType"))
}

func gcpClusterCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["project"] = plainCell(str(obj, "spec", "project"))
}

// --- Azure ---

func aksPlaneCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["location"] = plainCell(str(obj, "spec", "location"))
	r.cells["resourceGroup"] = plainCell(str(obj, "spec", "resourceGroupName"))
	r.cells["version"] = plainCell(str(obj, "spec", "version"))
}

func aksPlaneSections(obj map[string]any, _ time.Time) []Section {
	upgrade := Section{}
	if dig(obj, "spec", "autoUpgradeProfile") != nil {
		upgrade = factSection("Upgrade", kv("Channel", infraDash(obj, "spec", "autoUpgradeProfile", "upgradeChannel")))
	}
	return []Section{
		capiNotReady(obj, capiReady, "AKS Control Plane Not Ready", "AzureManagedControlPlane is not ready."),
		factSection("Overview", kv("Location", infraDash(obj, "spec", "location")), kv("Resource Group", infraDash(obj, "spec", "resourceGroupName")),
			kv("Version", infraDash(obj, "spec", "version")), kv("SKU Tier", infraDash(obj, "spec", "sku", "tier")),
			kv("DNS Prefix", str(obj, "spec", "dnsPrefix")), infraMono("Subscription", str(obj, "spec", "subscriptionID"))),
		factSection("Networking", kv("Network Plugin", infraDash(obj, "spec", "networkPlugin")), kv("Network Policy", infraDash(obj, "spec", "networkPolicy")),
			kv("Private Cluster", yesNo(dig(obj, "spec", "apiServerAccessProfile", "enablePrivateCluster") == true)),
			kv("DNS Service IP", str(obj, "spec", "dnsServiceIP")), kv("Load Balancer SKU", str(obj, "spec", "loadBalancerSKU"))),
		upgrade,
		infraTags("Authorized IP Ranges", texts(obj, "spec", "apiServerAccessProfile", "authorizedIPRanges")),
	}
}

func aksPriority(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "scaleSetPriority"), "Regular")
}

func aksPoolCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["sku"] = plainCell(str(obj, "spec", "sku"))
	mode := infraDash(obj, "spec", "mode")
	r.cells["mode"] = hueBadge(mode, cond(mode == "System", "violet", "blue"))
	r.cells["replicas"] = numCell(n64(obj, "status", "replicas"))
	priority := aksPriority(obj)
	r.cells["priority"] = badgeCell(priority, cond(priority == "Spot", ToneDegraded, ToneNeutral))
}

func aksPoolSections(obj map[string]any, _ time.Time) []Section {
	disk := firstNonEmpty(str(obj, "spec", "osDiskType"), "Managed")
	if size := val(obj, "spec", "osDiskSizeGB"); size != "" {
		disk += " " + size + "GB"
	}
	priority := aksPriority(obj)
	return []Section{
		capiNotReady(obj, capiReady, "AKS Node Pool Not Ready", "AzureManagedMachinePool is not ready."),
		factSection("Overview", kv("Pool Name", str(obj, "spec", "name")), kv("VM Size", infraDash(obj, "spec", "sku")),
			toned("Mode", infraDash(obj, "spec", "mode"), ToneNeutral), kv("OS", firstNonEmpty(str(obj, "spec", "osType"), "Linux")), kv("OS Disk", disk),
			toned("Priority", priority, cond(priority == "Spot", ToneDegraded, ToneNeutral)), kv("Max Pods", val(obj, "spec", "maxPods"))),
		factSection("Scaling", kv("Min Size", infraCount(obj, "spec", "scaling", "minSize")), kv("Max Size", infraCount(obj, "spec", "scaling", "maxSize")),
			kv("Current Replicas", infraCount(obj, "status", "replicas")), kv("Scale Down Mode", str(obj, "spec", "scaleDownMode"))),
		infraTags("Availability Zones", texts(obj, "spec", "availabilityZones")),
		infraTags("Node Labels", pairs(strMap(obj, "spec", "nodeLabels"))),
		infraTaints(obj, "spec", "taints"),
	}
}

func azureMachineCells(obj map[string]any, r *Row, now time.Time) {
	capiStatusCell(obj, r, now)
	r.cells["vmSize"] = plainCell(str(obj, "spec", "vmSize"))
}

func azureMachineSections(obj map[string]any, _ time.Time) []Section {
	size := val(obj, "spec", "osDisk", "diskSizeGB")
	return []Section{
		capiNotReady(obj, capiReady, "Azure Machine Not Ready", "AzureMachine is not ready."),
		factSection("Instance", kv("VM Size", infraDash(obj, "spec", "vmSize")), kv("Availability Zone", str(obj, "spec", "failureDomain")),
			kv("OS Type", str(obj, "spec", "osDisk", "osType")), kv("OS Disk", cond(size != "", size+"GB", "")),
			infraMono("Provider ID", str(obj, "spec", "providerID")), kv("Subnet", str(obj, "spec", "subnetName"))),
	}
}

func azureTemplateCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["vmSize"] = plainCell(str(obj, "spec", "template", "spec", "vmSize"))
}
