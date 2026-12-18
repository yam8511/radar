package nativeui

import "strings"

// listColumn is one column of the Resources list. A width of 0 shares the
// room the others leave. Columns with a drop order leave the table while it is
// too narrow, the lowest first.
type listColumn struct {
	key, label, tip string
	width, min      float32
	hidden          bool // until the column picker turns it on
	drop            int
	printer         int // index into the list's printer columns, from 1
	custom          bool
}

func col(key, label string, width float32, tip ...string) listColumn {
	c := listColumn{key: key, label: label, width: width}
	if len(tip) > 0 {
		c.tip = tip[0]
	}
	return c
}

// growCol takes a share of the room left over.
func growCol(key, label string, min float32) listColumn {
	return listColumn{key: key, label: label, min: min}
}

func (c listColumn) dropAt(n int) listColumn { c.drop = n; return c }
func (c listColumn) off() listColumn         { c.hidden = true; return c }

const (
	colName      = "name"
	colNamespace = "namespace"
	colStatus    = "status"
	colAge       = "age"
)

var (
	nsCol  = col(colNamespace, "Namespace", 168)
	ageCol = col(colAge, "Age", 84)
)

const accessTip = "RWO=ReadWriteOnce (one node, possibly several pods), ROX=ReadOnlyMany (read-only on many nodes), RWX=ReadWriteMany (read-write on many nodes), RWOP=ReadWriteOncePod (one pod only)"

// curatedColumns are the columns of the kinds Kubernetes ships, by
// "group/plural", without the name, the namespace and the age every list has.
var curatedColumns = map[string][]listColumn{
	"/pods": {
		col("containers", "Containers", 116, "Container readiness; hover each square for name and state"),
		col(colStatus, "Status", 168),
		col("cpu", "CPU", 160, "CPU usage / limit (marker = request)"),
		col("memory", "Memory", 160, "Memory usage / limit (marker = request)"),
		col("restarts", "Restarts", 104),
		col("gpu", "GPU", 104, "Effective GPU request (requests, falling back to limits) summed across containers").off(),
		col("podIP", "Pod IP", 128).off(),
		col("node", "Node", 176).dropAt(1),
	},
	"apps/deployments": {
		col(colStatus, "Status", 160),
		col("ready", "Ready", 96, "Ready pods / Desired replicas"),
		col("upToDate", "Up-to-date", 116, "Number of pods running the current pod template").dropAt(1),
		col("available", "Available", 108, "Number of pods available (ready for minReadySeconds)"),
		growCol("images", "Images", 180),
	},
	"apps/statefulsets": {
		col(colStatus, "Status", 160),
		col("ready", "Ready", 96, "Ready pods / Desired replicas"),
		col("upToDate", "Up-to-date", 116, "Pods running the current pod template; a rolling-update partition or OnDelete strategy can intentionally leave pods on an older template"),
		growCol("images", "Images", 180),
	},
	"apps/daemonsets": {
		col(colStatus, "Status", 160),
		col("desired", "Desired", 96, "Nodes eligible for this daemon after node selectors, required node affinity and taints/tolerations are applied"),
		col("ready", "Ready", 88, "Number of pods that are ready (passing readiness probes)"),
		col("upToDate", "Up-to-date", 116, "Number of pods running the current pod template spec").dropAt(1),
		col("available", "Available", 108, "Number of pods available (ready for minReadySeconds duration)").dropAt(2),
		growCol("images", "Images", 180),
	},
	"apps/replicasets": {
		col("ready", "Ready", 96),
		growCol("owner", "Owner", 180),
		col(colStatus, "Status", 104, "Active means desired replicas are greater than zero; Old means desired replicas are zero, regardless of Deployment revision"),
	},
	"/services": {
		col("type", "Type", 128),
		growCol("selector", "Selector", 160),
		col("endpoints", "Endpoints", 124),
		col("ports", "Ports", 160),
		col("externalIP", "External", 170).dropAt(1),
	},
	"discovery.k8s.io/endpointslices": {
		col("service", "Service", 192),
		col("addressType", "Address Type", 132),
		col("endpoints", "Endpoints", 112),
		col("addresses", "Addresses", 112),
		col("ports", "Ports", 160),
	},
	"networking.k8s.io/ingresses": {
		col("class", "Class", 110),
		growCol("hosts", "Hosts", 180),
		growCol("rules", "Rules", 220),
		col("tls", "TLS", 64),
		col("address", "Address", 140).dropAt(1),
	},
	"/nodes": {
		col(colStatus, "Status", 190),
		col("roles", "Roles", 124, "Node roles from node-role.kubernetes.io/* labels. A node with no role label shows as worker.").dropAt(1),
		col("cpu", "CPU", 160, "Current CPU usage / allocatable"),
		col("memory", "Memory", 160, "Current memory usage / allocatable"),
		col("pods", "Pods", 124, "Pods running / allocatable").dropAt(4),
		col("gpu", "GPUs", 100, "Allocatable GPUs").off(),
		col("conditions", "Conditions", 160),
		col("taints", "Taints", 96).dropAt(2),
		col("version", "Version", 128).dropAt(3),
	},
	"/configmaps": {
		growCol("keys", "Keys", 180),
		col("size", "Size", 96, "Estimated size of data values, including decoded binary data. Kubernetes rejects ConfigMaps whose combined data exceeds 1 MiB."),
	},
	"/secrets": {
		col("type", "Type", 124),
		col("keys", "Keys", 80),
		col("expires", "Expires", 136, "Days until the certificate in a TLS Secret expires. Blank for Secrets carrying no readable TLS certificate; ! means the expiry lookup itself failed."),
	},
	"batch/jobs": {
		col(colStatus, "Status", 144),
		col("completions", "Completions", 124),
		col("duration", "Duration", 100),
	},
	"batch/cronjobs": {
		col("schedule", "Schedule", 190, "Cron schedule; fires in spec.timeZone when set, otherwise the controller's zone"),
		col(colStatus, "Status", 150),
		col("lastRun", "Last Run", 112),
	},
	"autoscaling/horizontalpodautoscalers": {
		growCol("target", "Target", 180),
		col("replicas", "Replicas", 128),
		col("metrics", "Metrics", 160),
		col(colStatus, "Status", 160),
	},
	"/persistentvolumeclaims": {
		col(colStatus, "Status", 104, "With WaitForFirstConsumer, Pending can mean no pod has triggered binding yet. If a pod is waiting, check PVC events."),
		col("capacity", "Capacity", 100),
		col("storageClass", "Storage Class", 160),
		col("accessModes", "Access", 92, accessTip),
		growCol("volume", "Volume", 180).dropAt(1),
	},
	"/persistentvolumes": {
		col(colStatus, "Status", 108, "Released means the claim is gone but the volume still holds the previous claimant's data, so it will not be re-bound — check Reclaim before reusing it."),
		col("capacity", "Capacity", 100),
		col("accessModes", "Access", 92, accessTip),
		col("reclaimPolicy", "Reclaim", 92, "When the claim is deleted, Delete removes the backing storage and its data; Retain leaves it for manual reclamation."),
		col("storageClass", "Storage Class", 160),
		growCol("claim", "Claim", 180),
	},
	"storage.k8s.io/storageclasses": {
		growCol("provisioner", "Provisioner", 190),
		col("reclaimPolicy", "Reclaim", 92, "Default policy for volumes this class provisions — Delete removes the backing storage when the claim goes away; Retain leaves it for manual reclamation."),
		col("bindingMode", "Binding Mode", 150, "When the volume is provisioned — WaitForFirstConsumer waits for a pod so the disk lands in the right zone; Immediate provisions before the pod's placement is known, which can leave the pod unschedulable."),
		col("expansion", "Expansion", 108, "Whether volumes can be expanded after creation"),
	},
	"networking.k8s.io/networkpolicies": {
		col("policyTypes", "Types", 140),
		growCol("selector", "Pod Selector", 190),
		col("rules", "Rules", 96, "Ingress / Egress allow-rule counts. For a direction listed in Types, 0 means this policy allows none; other policies can still allow traffic."),
	},
	"policy/poddisruptionbudgets": {
		col(colStatus, "Status", 108),
		col("budget", "Budget", 144, "min keeps at least this many pods available; max unavail permits at most this many unavailable during voluntary evictions; percentages use the expected pod count"),
		col("healthy", "Healthy", 96),
		col("allowed", "Allowed", 96, "Number of disruptions currently allowed"),
	},
	"/serviceaccounts": {
		col("automount", "Automount", 124, "Default automatic API-token mounting for pods using this ServiceAccount. A pod can override this setting. Disable it for workloads that do not need Kubernetes API credentials."),
		col("secrets", "Secrets", 96),
	},
	"rbac.authorization.k8s.io/roles":        {col("rules", "Rules", 88)},
	"rbac.authorization.k8s.io/clusterroles": {col("rules", "Rules", 88)},
	"rbac.authorization.k8s.io/rolebindings": {
		growCol("role", "Role", 190), growCol("subjects", "Subjects", 190),
	},
	"rbac.authorization.k8s.io/clusterrolebindings": {
		growCol("role", "Role", 190), growCol("subjects", "Subjects", 190),
	},
	"networking.k8s.io/ingressclasses": {
		growCol("controller", "Controller", 220), col("default", "Default", 92),
	},
	"coordination.k8s.io/leases": {
		growCol("holder", "Holder", 190),
		col("renewTime", "Last Renewed", 136, "Time since the recorded renewal; red means it exceeds leaseDurationSeconds. Check holder health and API connectivity"),
	},
	"scheduling.k8s.io/priorityclasses": {
		col("value", "Value", 116, "Higher values receive scheduling preference; Pods can still be preempted by Pods with higher priority"),
		col("globalDefault", "Global Default", 140),
		col("preemptionPolicy", "Preemption", 170),
		growCol("description", "Description", 220),
	},
	"node.k8s.io/runtimeclasses":                                   {growCol("handler", "Handler", 190)},
	"admissionregistration.k8s.io/mutatingwebhookconfigurations":   webhookColumns,
	"admissionregistration.k8s.io/validatingwebhookconfigurations": webhookColumns,
	"/events": {
		col("type", "Type", 100),
		col("reason", "Reason", 150),
		growCol("message", "Message", 240),
		growCol("object", "Object", 180),
		col("count", "Count", 80),
		col("lastSeen", "Last Seen", 108),
	},
	"apiextensions.k8s.io/customresourcedefinitions": {
		col("kind", "Kind", 224),
		col("scope", "Scope", 120),
		col("versions", "Served Versions", 190),
		col(colStatus, "Status", 136),
	},
}

var webhookColumns = []listColumn{
	col("webhooks", "Webhooks", 108),
	col("failurePolicy", "Failure Policy", 140, "If a matching webhook call errors or times out, Fail rejects the API request; Ignore continues without that webhook. This describes failure handling, not current webhook health."),
	growCol("target", "Target", 190),
}

func listKey(item KindItem) string {
	g := item.Group
	if g == "events.k8s.io" && item.Resource == "events" {
		g = ""
	}
	return g + "/" + strings.ToLower(item.Resource)
}

// listColumns are every column a kind has, hidden ones too: the curated ones,
// or the ones its CRD declares, or a status when it declares none. Curated
// always wins, as the two are never mixed.
func listColumns(item KindItem, printer []PrinterColumn) []listColumn {
	name := listColumn{key: colName, label: "Name"}
	out := []listColumn{name}
	if !item.Cluster {
		out = append(out, nsCol)
	}
	curated, ok := curatedColumns[listKey(item)]
	if crossLikelyMRGroup(item.Kind, item.Group) {
		curated, ok = crossMRColumns, true
	}
	if !ok && kindViews[listKey(item)].cells != nil {
		curated, ok = crdColumns[listKey(item)]
	}
	if ok {
		out = append(out, curated...)
		if listKey(item) != "/events" {
			out = append(out, ageCol)
		}
		return out
	}
	n := 0
	for i, pc := range printer {
		switch strings.ToLower(pc.Name) {
		case "name", "namespace", "age":
			continue
		}
		c := col("printer:"+pc.Name, pc.Name, max(120, float32(len(pc.Name))*8.5+44), pc.Description)
		c.printer, c.hidden = i+1, pc.Priority > 0
		if !c.hidden {
			n++
		}
		out = append(out, c)
	}
	if n == 0 {
		out = append(out, col(colStatus, "Status", 168))
	}
	return append(out, ageCol)
}

// sortableColumns are the columns a click on the heading sorts by, besides
// those a CRD declares and those the user added.
var sortableColumns = map[string]bool{
	colName: true, colNamespace: true, colAge: true, colStatus: true, "ready": true, "restarts": true, "type": true,
	"version": true, "desired": true, "available": true, "upToDate": true, "lastSeen": true, "count": true,
	"reason": true, "object": true, "cpu": true, "memory": true, "containers": true,
}

func (c listColumn) sortable() bool { return c.printer > 0 || c.custom || sortableColumns[c.key] }

// unfilterable are the columns whose values are free text or numbers, where a
// list of values to choose from would not help.
var unfilterable = map[string]bool{
	colName: true, colAge: true, "keys": true, "size": true, "images": true, "hosts": true, "rules": true, "ports": true,
	"message": true, "selector": true, "ready": true, "restarts": true, "completions": true, "duration": true,
	"schedule": true, "lastRun": true, "target": true, "replicas": true, "metrics": true, "capacity": true,
	"accessModes": true, "volume": true, "expires": true, "addresses": true, "controller": true, "description": true,
	"externalIP": true, "address": true, "conditions": true, "taints": true, "desired": true, "upToDate": true,
	"available": true, "owner": true, "tls": true, "endpoints": true, "object": true, "count": true, "lastSeen": true,
	"budget": true, "healthy": true, "allowed": true, "secrets": true, "subjects": true, "role": true,
	"containers": true, "cpu": true, "memory": true, "gpu": true, "pods": true,
}

// filterableBy is whether a column with this many different values offers them
// as a filter. Namespaces and nodes grow with the cluster rather than with the
// kind, so they may have more.
func filterableBy(key string, values int) bool {
	if unfilterable[key] || values < 2 {
		return false
	}
	switch key {
	case colNamespace:
		return true
	case "node":
		return values <= 200
	}
	return values <= 30
}
