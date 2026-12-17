package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const karpenterGroup = "karpenter.sh"

var karpenterKinds = map[string]kindView{
	"karpenter.sh/nodepools":  {status: karpenterReady, cells: nodePoolCells, sections: nodePoolSections, ownConditions: true, live: nodePoolCapacityLink},
	"karpenter.sh/nodeclaims": {status: nodeClaimStatus, cells: nodeClaimCells, sections: nodeClaimSections, ownConditions: true},
	"karpenter.k8s.aws/ec2nodeclasses": {status: karpenterReady, cells: ec2NodeClassCells, sections: ec2NodeClassSections,
		ownConditions: true},
}

func karpenterReady(obj map[string]any) (string, Tone) {
	c := conditionOf(obj, "Ready")
	switch str(c, "status") {
	case "True":
		return "Ready", ToneHealthy
	case "False":
		return firstNonEmpty(str(c, "reason"), "NotReady"), ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

// nodeClaimStatus names the last step a claim reached while its node is not
// ready, since Ready=False is what every new one reports.
func nodeClaimStatus(obj map[string]any) (string, Tone) {
	is := func(typ string) bool { return str(conditionOf(obj, typ), "status") == "True" }
	ready := conditionOf(obj, "Ready")
	switch {
	case str(ready, "status") == "True":
		return "Ready", ToneHealthy
	case is("Launched") && is("Registered"):
		return "Registered", ToneDegraded
	case is("Launched"):
		return "Launched", ToneDegraded
	case is("Initialized"):
		return "Initialized", ToneDegraded
	case str(ready, "status") == "False":
		return firstNonEmpty(str(ready, "reason"), "NotReady"), ToneUnhealthy
	}
	return "Pending", ToneNeutral
}

// karpenterConditions colors the conditions whose good value is False.
func karpenterConditions(obj map[string]any) Section {
	return infraConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		off := str(c, "status") == "False"
		switch str(c, "type") {
		case "Drifted":
			return cond(off, ToneHealthy, ToneDegraded), true
		case "Consolidatable":
			return ToneNeutral, off
		}
		return ToneNeutral, false
	})
}

func karpenterAlert(obj map[string]any, status func(map[string]any) (string, Tone), kind string) Section {
	if _, tone := status(obj); tone != ToneUnhealthy {
		return Section{}
	}
	return issueAlert(ToneUnhealthy, kind+" Not Ready",
		firstNonEmpty(str(conditionOf(obj, "Ready"), "message"), "The "+kind+" is not in a ready state."))
}

// karpenterRequirements are the node labels a pool or a claim asks for.
func karpenterRequirements(reqs []map[string]any) Section {
	s := Section{}
	for _, r := range reqs {
		card := Card{Title: str(r, "key"), Sub: str(r, "operator"), Tags: texts(r, "values")}
		if n := val(r, "minValues"); n != "" {
			card.Badge = "min " + n
		}
		s.Cards = append(s.Cards, card)
	}
	s.Title = fmt.Sprintf("Requirements (%d)", len(s.Cards))
	return s
}

// --- NodePools ---

func nodePoolClass(obj map[string]any) string {
	ref, _ := dig(obj, "spec", "template", "spec", "nodeClassRef").(map[string]any)
	if ref == nil {
		return "-"
	}
	return firstNonEmpty(str(ref, "name"), str(ref, "group")+"/"+str(ref, "kind"))
}

func nodePoolConsolidation(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "disruption", "consolidationPolicy"), "WhenEmptyOrUnderutilized")
}

func nodePoolCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(karpenterReady(obj))
	r.cells["nodeClass"] = plainCell(nodePoolClass(obj))
	var limits []string
	if v := val(obj, "spec", "limits", "cpu"); v != "" {
		limits = append(limits, "CPU: "+v)
	}
	if v := val(obj, "spec", "limits", "memory"); v != "" {
		limits = append(limits, "Mem: "+v)
	}
	text := strings.Join(limits, ", ")
	r.cells["limits"] = plainCell(text).tipped(text)
	r.cells["disruption"] = plainCell(nodePoolConsolidation(obj))
}

func nodePoolSections(obj map[string]any, _ time.Time) []Section {
	ref, _ := dig(obj, "spec", "template", "spec", "nodeClassRef").(map[string]any)
	class := kv("Reference", nodePoolClass(obj))
	if name := str(ref, "name"); name != "" {
		class = refFact("Reference", firstNonEmpty(str(ref, "kind"), "EC2NodeClass"), str(ref, "group"), "", name)
	}
	cpu, memory := val(obj, "spec", "limits", "cpu"), val(obj, "spec", "limits", "memory")
	limits := factSection("Limits", kv("CPU", cpu), kv("Memory", memory),
		kv("Limits", cond(cpu == "" && memory == "", "No limits configured", "")), kv("Weight", val(obj, "spec", "weight")))

	// Karpenter reports what it provisioned here, not what workloads use.
	provisioned := func(label, resource, limit string) Field {
		v := val(obj, "status", "resources", resource)
		if v == "" {
			return Field{Label: label}
		}
		out := formatQuantity(resource, v) + " provisioned"
		if limit != "" {
			out += " / " + formatQuantity(resource, limit) + " limit"
		}
		return kv(label, out)
	}
	capacity := factSection("Provisioned Capacity", provisioned("CPU", "cpu", cpu), provisioned("Memory", "memory", memory))
	if len(capacity.Fields) > 0 {
		capacity.Note = "Resources provisioned by this NodePool versus its configured ceiling. This is not live workload usage."
	}

	disruption := factSection("Disruption", kv("Consolidation Policy", nodePoolConsolidation(obj)),
		kv("Consolidate After", val(obj, "spec", "disruption", "consolidateAfter")),
		kv("Expire After", firstNonEmpty(val(obj, "spec", "disruption", "expireAfter"), val(obj, "spec", "template", "spec", "expireAfter"))),
		kv("Termination Grace Period", val(obj, "spec", "template", "spec", "terminationGracePeriod")))
	budgets := Section{Title: "Disruption Budgets"}
	for _, b := range list(obj, "spec", "disruption", "budgets") {
		budgets.Cards = append(budgets.Cards, Card{
			Fields: nonEmpty(kv("Nodes", val(b, "nodes")), kv("Schedule", str(b, "schedule")), kv("Duration", val(b, "duration"))),
			Tags:   texts(b, "reasons")})
	}
	taints := func(title string, path ...string) Section {
		s := infraTaints(obj, path...)
		if s.Grid != nil {
			s.Title = fmt.Sprintf("%s (%d)", title, len(s.Grid.Rows))
		}
		return s
	}
	return infraShown(karpenterAlert(obj, karpenterReady, "NodePool"),
		factSection("Node Class", class, kv("API Group", str(ref, "group")), kv("Kind", str(ref, "kind"))),
		limits, capacity, disruption, budgets,
		infraTags("Template Labels", pairs(strMap(obj, "spec", "template", "metadata", "labels"))),
		taints("Template Taints", "spec", "template", "spec", "taints"), taints("Startup Taints", "spec", "template", "spec", "startupTaints"),
		karpenterRequirements(list(obj, "spec", "template", "spec", "requirements")), karpenterConditions(obj))
}

func nodePoolCapacityLink(a *App, c *ui.Context, p *palette, d *detailState) {
	if !inlineLink(c, p, "Open in Capacity — ledger, workloads, demand") {
		return
	}
	name := d.name
	a.setKind(pageCapacity)
	a.capacityOpenPool(name)
}

// --- NodeClaims ---

func nodeClaimInstanceType(obj map[string]any) string {
	const label = "node.kubernetes.io/instance-type"
	if t := firstNonEmpty(str(obj, "status", "instanceType"), strMap(obj, "metadata", "labels")[label]); t != "" {
		return t
	}
	for _, r := range list(obj, "spec", "requirements") {
		if vs := texts(r, "values"); str(r, "key") == label && len(vs) > 0 {
			return vs[0]
		}
	}
	return ""
}

func nodeClaimCapacity(obj map[string]any) string {
	return strMap(obj, "metadata", "labels")["karpenter.sh/capacity-type"]
}

func nodeClaimCells(obj map[string]any, r *Row, _ time.Time) {
	labels := strMap(obj, "metadata", "labels")
	r.cells[colStatus] = badgeCell(nodeClaimStatus(obj))
	r.cells["instanceType"] = plainCell(nodeClaimInstanceType(obj))
	capacity := nodeClaimCapacity(obj)
	switch capacity {
	case "":
		r.cells["capacityType"] = plainCell("")
	case "spot":
		r.cells["capacityType"] = hueBadge(capacity, "orange")
	default:
		r.cells["capacityType"] = hueBadge(capacity, "blue")
	}
	r.cells["zone"] = plainCell(labels["topology.kubernetes.io/zone"])
	r.cells["nodePool"] = plainCell(labels["karpenter.sh/nodepool"])
	r.cells["nodeName"] = plainCell(str(obj, "status", "nodeName"))
}

func nodeClaimSections(obj map[string]any, now time.Time) []Section {
	labels := strMap(obj, "metadata", "labels")
	capacity := Field{Label: "Capacity Type"}
	if t := nodeClaimCapacity(obj); t != "" {
		capacity = toned("Capacity Type", t, cond(t == "spot", ToneDegraded, ToneNeutral))
	}
	node := kv("Node Name", "-")
	if n := str(obj, "status", "nodeName"); n != "" {
		node = refFact("Node Name", "Node", "", "", n)
	}
	class := Field{Label: "NodeClass"}
	if ref, _ := dig(obj, "spec", "nodeClassRef").(map[string]any); str(ref, "name") != "" {
		kind := firstNonEmpty(str(ref, "kind"), "EC2NodeClass")
		class = refFact("NodeClass", kind, str(ref, "group"), "", str(ref, "name"))
		class.Value = kind + "/" + class.Value
	}
	pool := kv("NodePool", "-")
	if n := labels["karpenter.sh/nodepool"]; n != "" {
		pool = refFact("NodePool", "NodePool", karpenterGroup, "", n)
	}

	steps := [][]string{}
	tones := []Tone{}
	current := true
	for _, typ := range []string{"Initialized", "Launched", "Registered", "Ready"} {
		c := conditionOf(obj, typ)
		state, tone := "Pending", ToneNeutral
		switch {
		case str(c, "status") == "True":
			state, tone = "Done", ToneHealthy
		case str(c, "status") == "False":
			state, tone = "Not done", ToneUnhealthy
		case current:
			state = "In progress"
		}
		if str(c, "status") != "True" {
			current = false
		}
		steps = append(steps, []string{typ, state, Age(parseTime(str(c, "lastTransitionTime")), now)})
		tones = append(tones, tone)
	}
	provisioning := infraGrid("Provisioning", []string{"Step", "State", "Since"}, steps)
	provisioning.Grid.ToneCol, provisioning.Grid.Tones = 1, tones

	return infraShown(karpenterAlert(obj, nodeClaimStatus, "NodeClaim"),
		factSection("Instance", kv("Instance Type", orDefault(nodeClaimInstanceType(obj), "-")), capacity, node,
			kv("Zone", labels["topology.kubernetes.io/zone"]), kv("Architecture", labels["kubernetes.io/arch"]), pool, class,
			infraMono("Image ID", str(obj, "status", "imageID")), kv("Expire After", val(obj, "spec", "expireAfter"))),
		factSection("Capacity", kv("CPU", val(obj, "status", "capacity", "cpu")), kv("Memory", val(obj, "status", "capacity", "memory")),
			kv("Pods", val(obj, "status", "capacity", "pods")), kv("Ephemeral Storage", val(obj, "status", "capacity", "ephemeral-storage"))),
		karpenterRequirements(list(obj, "spec", "requirements")), provisioning, karpenterConditions(obj))
}

// --- EC2NodeClasses ---

func ec2TermText(t map[string]any) string {
	return firstNonEmpty(str(t, "alias"), str(t, "id"), str(t, "name"))
}

func ec2NodeClassCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(karpenterReady(obj))
	ami, size := "", ""
	if terms := list(obj, "spec", "amiSelectorTerms"); len(terms) > 0 {
		ami = ec2TermText(terms[0])
	}
	if disks := list(obj, "spec", "blockDeviceMappings"); len(disks) > 0 {
		size = val(disks[0], "ebs", "volumeSize")
	}
	role := str(obj, "spec", "role")
	r.cells["ami"] = plainCell(ami)
	r.cells["role"] = plainCell(role).tipped(role)
	r.cells["volumeSize"] = plainCell(size)
}

func ec2NodeClassSections(obj map[string]any, _ time.Time) []Section {
	var amis []string
	for _, t := range list(obj, "spec", "amiSelectorTerms") {
		amis = append(amis, firstNonEmpty(ec2TermText(t), jsonText(t)))
	}
	disks := Section{}
	for _, d := range list(obj, "spec", "blockDeviceMappings") {
		onDelete := Field{Label: "Delete on Termination"}
		if v, ok := dig(d, "ebs", "deleteOnTermination").(bool); ok {
			onDelete.Value = yesNo(v)
		}
		disks.Cards = append(disks.Cards, Card{Title: firstNonEmpty(str(d, "deviceName"), "/dev/xvda"), Fields: nonEmpty(
			kv("Type", str(d, "ebs", "volumeType")), kv("Size", val(d, "ebs", "volumeSize")), kv("IOPS", val(d, "ebs", "iops")),
			kv("Throughput", val(d, "ebs", "throughput")), kv("Encrypted", yesNo(dig(d, "ebs", "encrypted") == true)), onDelete)})
	}
	disks.Title = fmt.Sprintf("Block Devices (%d)", len(disks.Cards))

	// Every term is one way to match; the facts inside a term hold together.
	selector := func(title, key string) Section {
		s := Section{Title: title}
		for _, t := range list(obj, "spec", key) {
			parts := pairs(strMap(t, "tags"))
			for _, f := range []string{"id", "name"} {
				if v := str(t, f); v != "" {
					parts = append(parts, v)
				}
			}
			s.Lines = append(s.Lines, strings.Join(parts, ", "))
		}
		return s
	}
	images := Section{}
	for _, ami := range list(obj, "status", "amis") {
		card := Card{Title: firstNonEmpty(str(ami, "id"), "(unknown AMI)"), Sub: str(ami, "name")}
		for _, r := range list(ami, "requirements") {
			card.Tags = append(card.Tags, str(r, "key")+": "+firstNonEmpty(strings.Join(texts(r, "values"), ", "), str(r, "operator")))
		}
		images.Cards = append(images.Cards, card)
	}
	images.Title = fmt.Sprintf("Resolved AMIs (%d)", len(images.Cards))
	resolved := func(title, key, extra string) Section {
		var tags []string
		for _, x := range list(obj, "status", key) {
			t := str(x, "id")
			if e := str(x, extra); e != "" {
				t += " (" + e + ")"
			}
			tags = append(tags, t)
		}
		return infraTags(fmt.Sprintf("%s (%d)", title, len(tags)), tags)
	}
	ec2Tags := pairs(strMap(obj, "spec", "tags"))
	return infraShown(karpenterAlert(obj, karpenterReady, "EC2NodeClass"),
		factSection("Instance Configuration", kv("IAM Role", str(obj, "spec", "role")), kv("AMI Selector", strings.Join(amis, ", ")),
			kv("AMI Family", str(obj, "spec", "amiFamily")), kv("Instance Profile", str(obj, "status", "instanceProfile"))),
		disks, selector("Subnet Selector", "subnetSelectorTerms"), selector("Security Group Selector", "securityGroupSelectorTerms"),
		factSection("Metadata Options", kv("HTTP Tokens (IMDSv2)", str(obj, "spec", "metadataOptions", "httpTokens")),
			kv("Hop Limit", val(obj, "spec", "metadataOptions", "httpPutResponseHopLimit")),
			kv("HTTP Endpoint", str(obj, "spec", "metadataOptions", "httpEndpoint"))),
		images, resolved("Resolved Subnets", "subnets", "zone"), resolved("Resolved Security Groups", "securityGroups", "name"),
		infraTags(fmt.Sprintf("EC2 Tags (%d)", len(ec2Tags)), ec2Tags), karpenterConditions(obj))
}
