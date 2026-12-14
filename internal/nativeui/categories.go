package nativeui

import (
	"slices"
	"strings"
)

// The Resources sidebar's categories, as the web UI draws them
// (packages/k8s-ui/src/utils/api-resources.ts): the core kinds in six fixed
// categories, the custom resources by the product their group belongs to.

var (
	workloadKinds = []string{"Pod", "Deployment", "Rollout", "DaemonSet", "StatefulSet", "ReplicaSet", "Job", "CronJob"}
	networkKinds  = []string{"Service", "Ingress", "IngressClass", "NetworkPolicy", "Endpoints", "EndpointSlice"}
	configKinds   = []string{"ConfigMap", "Secret", "HorizontalPodAutoscaler", "PodDisruptionBudget", "LimitRange", "ResourceQuota", "PriorityClass", "RuntimeClass", "Lease", "MutatingWebhookConfiguration", "ValidatingWebhookConfiguration", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding"}
	storageKinds  = []string{"PersistentVolumeClaim", "PersistentVolume", "StorageClass", "VolumeAttachment"}
	accessKinds   = []string{"ServiceAccount", "Role", "ClusterRole", "RoleBinding", "ClusterRoleBinding"}
	clusterKinds  = []string{"Node", "Namespace", "Event", "CustomResourceDefinition"}

	coreCategoryNames = []string{"Workloads", "Networking", "Configuration", "Storage", "Access Control", "Cluster"}
	hiddenKinds       = []string{"PodMetrics", "NodeMetrics"}
)

// coreResources are the kinds listed before discovery answers, and whatever
// it answers.
var coreResources = []APIResource{
	{Group: "", Version: "v1", Kind: "Pod", Name: "pods", Namespaced: true},
	{Group: "", Version: "v1", Kind: "Service", Name: "services", Namespaced: true},
	{Group: "", Version: "v1", Kind: "ConfigMap", Name: "configmaps", Namespaced: true},
	{Group: "", Version: "v1", Kind: "Secret", Name: "secrets", Namespaced: true},
	{Group: "", Version: "v1", Kind: "Node", Name: "nodes"},
	{Group: "", Version: "v1", Kind: "Namespace", Name: "namespaces"},
	{Group: "", Version: "v1", Kind: "ServiceAccount", Name: "serviceaccounts", Namespaced: true},
	{Group: "", Version: "v1", Kind: "PersistentVolumeClaim", Name: "persistentvolumeclaims", Namespaced: true},
	{Group: "", Version: "v1", Kind: "PersistentVolume", Name: "persistentvolumes"},
	{Group: "apps", Version: "v1", Kind: "Deployment", Name: "deployments", Namespaced: true},
	{Group: "apps", Version: "v1", Kind: "DaemonSet", Name: "daemonsets", Namespaced: true},
	{Group: "apps", Version: "v1", Kind: "StatefulSet", Name: "statefulsets", Namespaced: true},
	{Group: "apps", Version: "v1", Kind: "ReplicaSet", Name: "replicasets", Namespaced: true},
	{Group: "batch", Version: "v1", Kind: "Job", Name: "jobs", Namespaced: true},
	{Group: "batch", Version: "v1", Kind: "CronJob", Name: "cronjobs", Namespaced: true},
	{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress", Name: "ingresses", Namespaced: true},
	{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy", Name: "networkpolicies", Namespaced: true},
	{Group: "discovery.k8s.io", Version: "v1", Kind: "EndpointSlice", Name: "endpointslices", Namespaced: true},
	{Group: "autoscaling", Version: "v2", Kind: "HorizontalPodAutoscaler", Name: "horizontalpodautoscalers", Namespaced: true},
	{Group: "policy", Version: "v1", Kind: "PodDisruptionBudget", Name: "poddisruptionbudgets", Namespaced: true},
	{Group: "", Version: "v1", Kind: "LimitRange", Name: "limitranges", Namespaced: true},
	{Group: "", Version: "v1", Kind: "ResourceQuota", Name: "resourcequotas", Namespaced: true},
	{Group: "", Version: "v1", Kind: "Event", Name: "events", Namespaced: true},
	{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "Role", Name: "roles", Namespaced: true},
	{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole", Name: "clusterroles"},
	{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "RoleBinding", Name: "rolebindings", Namespaced: true},
	{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRoleBinding", Name: "clusterrolebindings"},
	{Group: "networking.k8s.io", Version: "v1", Kind: "IngressClass", Name: "ingressclasses"},
	{Group: "admissionregistration.k8s.io", Version: "v1", Kind: "MutatingWebhookConfiguration", Name: "mutatingwebhookconfigurations"},
	{Group: "admissionregistration.k8s.io", Version: "v1", Kind: "ValidatingWebhookConfiguration", Name: "validatingwebhookconfigurations"},
	{Group: "admissionregistration.k8s.io", Version: "v1", Kind: "ValidatingAdmissionPolicy", Name: "validatingadmissionpolicies"},
	{Group: "admissionregistration.k8s.io", Version: "v1", Kind: "ValidatingAdmissionPolicyBinding", Name: "validatingadmissionpolicybindings"},
	{Group: "scheduling.k8s.io", Version: "v1", Kind: "PriorityClass", Name: "priorityclasses"},
	{Group: "node.k8s.io", Version: "v1", Kind: "RuntimeClass", Name: "runtimeclasses"},
	{Group: "coordination.k8s.io", Version: "v1", Kind: "Lease", Name: "leases", Namespaced: true},
	{Group: "storage.k8s.io", Version: "v1", Kind: "StorageClass", Name: "storageclasses"},
	{Group: "storage.k8s.io", Version: "v1", Kind: "VolumeAttachment", Name: "volumeattachments"},
}

func kindItemOf(r APIResource) KindItem {
	return KindItem{
		Resource: r.Name, Kind: r.Kind, Group: r.Group, Version: r.Version, Label: r.Kind,
		Cluster: !r.Namespaced, CRD: r.IsCRD,
	}
}

// categorize sorts what discovery answered into the sidebar's categories.
func categorize(resources []APIResource) []KindSection {
	byKey := map[string]APIResource{}
	var order []string
	add := func(r APIResource) {
		key := r.Kind
		if r.IsCRD {
			key = r.Group + "/" + r.Kind
		}
		if _, ok := byKey[key]; !ok {
			order = append(order, key)
		}
		byKey[key] = r
	}
	for _, r := range coreResources {
		add(r)
	}
	for _, r := range resources {
		if !slices.Contains(r.Verbs, "list") || slices.Contains(hiddenKinds, r.Kind) || (r.Kind == "Event" && r.Group == "events.k8s.io") {
			continue
		}
		add(r)
	}

	var sections []KindSection
	index := map[string]int{}
	put := func(title string, r APIResource) {
		i, ok := index[title]
		if !ok {
			i = len(sections)
			index[title] = i
			sections = append(sections, KindSection{Title: title, CRD: r.IsCRD})
		}
		sections[i].Items = append(sections[i].Items, kindItemOf(r))
	}
	core := map[string][]string{
		"Workloads": workloadKinds, "Networking": networkKinds, "Configuration": configKinds,
		"Storage": storageKinds, "Access Control": accessKinds, "Cluster": clusterKinds,
	}
	for _, title := range coreCategoryNames {
		for _, key := range order {
			if r := byKey[key]; !r.IsCRD && slices.Contains(core[title], r.Kind) {
				put(title, r)
			}
		}
	}
	for _, key := range order {
		if r := byKey[key]; r.IsCRD {
			g := r.Group
			if g == "" {
				g = "custom"
			}
			put(formatGroupName(g), r)
		}
	}
	for i := range sections {
		slices.SortStableFunc(sections[i].Items, func(a, b KindItem) int {
			return strings.Compare(strings.ToLower(a.Kind), strings.ToLower(b.Kind))
		})
	}
	return sections
}

func formatGroupName(group string) string {
	if name, ok := knownGroups[group]; ok {
		return name
	}
	switch {
	case strings.HasSuffix(group, ".upbound.io"), strings.HasSuffix(group, ".crossplane.io"):
		return "Crossplane"
	case group == "cluster.x-k8s.io", strings.HasSuffix(group, ".cluster.x-k8s.io"):
		return "Cluster API"
	case strings.HasSuffix(group, ".cnrm.cloud.google.com"):
		return "Config Connector"
	case strings.HasSuffix(group, ".openshift.io"):
		return "OpenShift"
	}
	var labels []string
	for _, l := range strings.Split(group, ".") {
		l = strings.ToLower(strings.TrimSpace(l))
		if l != "" && !groupSuffixLabels[l] {
			labels = append(labels, l)
		}
	}
	if len(labels) == 0 {
		return group
	}
	if len(labels) > 1 {
		labels = append([]string{labels[len(labels)-1]}, labels[:len(labels)-1]...)
	}
	parts := make([]string, len(labels))
	for i, l := range labels {
		parts[i] = formatGroupToken(l)
	}
	name := strings.Join(parts, " ")
	if slices.Contains(coreCategoryNames, name) {
		name += " APIs"
	}
	return name
}

func formatGroupToken(token string) string {
	var out []string
	for _, part := range strings.FieldsFunc(token, func(r rune) bool { return r == '-' || r == '_' }) {
		if a, ok := groupAcronyms[part]; ok {
			out = append(out, a)
			continue
		}
		out = append(out, strings.ToUpper(part[:1])+part[1:])
	}
	return strings.Join(out, " ")
}

var groupSuffixLabels = map[string]bool{
	"io": true, "com": true, "org": true, "dev": true, "sh": true, "net": true, "do": true, "ai": true,
	"cloud": true, "co": true, "app": true, "k8s": true, "x-k8s": true, "k8s-sigs": true, "sigs": true,
}

var groupAcronyms = map[string]string{
	"api":       "API",
	"aws":       "AWS",
	"amazonaws": "AWS",
	"cnrm":      "CNRM",
	"crd":       "CRD",
	"csi":       "CSI",
	"dns":       "DNS",
	"gcp":       "GCP",
	"gke":       "GKE",
	"gpu":       "GPU",
	"hpa":       "HPA",
	"ipam":      "IPAM",
	"k8s":       "K8s",
	"nfd":       "NFD",
	"tcp":       "TCP",
	"tls":       "TLS",
	"udp":       "UDP",
}

var knownGroups = map[string]string{
	"argoproj.io":                     "Argo",
	"apiregistration.k8s.io":          "API Registration",
	"cert-manager.io":                 "Cert Manager",
	"acme.cert-manager.io":            "Cert Manager",
	"istio.io":                        "Istio",
	"networking.istio.io":             "Istio",
	"security.istio.io":               "Istio",
	"telemetry.istio.io":              "Istio",
	"monitoring.coreos.com":           "Prometheus",
	"monitoring.googleapis.com":       "Google Cloud Monitoring",
	"velero.io":                       "Velero",
	"external-secrets.io":             "External Secrets",
	"keda.sh":                         "KEDA",
	"gateway.networking.k8s.io":       "Gateway API",
	"gateway.envoyproxy.io":           "Envoy Gateway",
	"traefik.io":                      "Traefik",
	"traefik.containo.us":             "Traefik",
	"crossplane.io":                   "Crossplane",
	"pkg.crossplane.io":               "Crossplane",
	"apiextensions.crossplane.io":     "Crossplane",
	"helm.crossplane.io":              "Crossplane",
	"kubernetes.crossplane.io":        "Crossplane",
	"source.toolkit.fluxcd.io":        "Flux",
	"source.extensions.fluxcd.io":     "Flux",
	"fluxcd.controlplane.io":          "Flux Operator",
	"helm.toolkit.fluxcd.io":          "Flux",
	"kustomize.toolkit.fluxcd.io":     "Flux",
	"notification.toolkit.fluxcd.io":  "Flux",
	"image.toolkit.fluxcd.io":         "Flux",
	"serving.knative.dev":             "Knative",
	"eventing.knative.dev":            "Knative",
	"messaging.knative.dev":           "Knative",
	"sources.knative.dev":             "Knative",
	"networking.internal.knative.dev": "Knative",
	"flows.knative.dev":               "Knative",
	"kafka.strimzi.io":                "Strimzi",
	"tekton.dev":                      "Tekton",
	"linkerd.io":                      "Linkerd",
	"policy.linkerd.io":               "Linkerd",
	"cilium.io":                       "Cilium",
	"aquasecurity.github.io":          "Trivy",
	"bitnami.com":                     "Bitnami",
	"elasticsearch.k8s.elastic.co":    "Elastic",
	"kibana.k8s.elastic.co":           "Elastic",
	"apm.k8s.elastic.co":              "Elastic",
	"beat.k8s.elastic.co":             "Elastic",
	"agent.k8s.elastic.co":            "Elastic",
	"maps.k8s.elastic.co":             "Elastic",
	"logstash.k8s.elastic.co":         "Elastic",
	"jaegertracing.io":                "Jaeger",
	"opentelemetry.io":                "OpenTelemetry",
	"flagger.app":                     "Flagger",
	"helm.cattle.io":                  "k3s Helm",
	"upgrade.cattle.io":               "System Upgrade",
	"secrets-store.csi.x-k8s.io":      "Secrets Store CSI",
	"projectcalico.org":               "Calico",
	"crd.projectcalico.org":           "Calico",
	"projectcontour.io":               "Contour",
	"cluster.x-k8s.io":                "Cluster API",
	"controlplane.cluster.x-k8s.io":   "Cluster API",
	"bootstrap.cluster.x-k8s.io":      "Cluster API",
	"infrastructure.cluster.x-k8s.io": "Cluster API",
	"ceph.rook.io":                    "Rook",
	"kyverno.io":                      "Kyverno",
	"policies.kyverno.io":             "Kyverno",
	"k8s.nginx.org":                   "NGINX",
	"k8s.cni.cncf.io":                 "Multus",
	"networking.gke.io":               "GKE Networking",
	"warden.gke.io":                   "GKE Warden",
	"cloud.google.com":                "Google Cloud",
	"sparkoperator.k8s.io":            "Spark",
	"kubeflow.org":                    "Kubeflow",
	"snapshot.storage.k8s.io":         "Snapshots",
	"metallb.io":                      "MetalLB",
	"karpenter.sh":                    "Karpenter",
	"karpenter.k8s.aws":               "Karpenter",
	"karpenter.azure.com":             "Karpenter",
	"karpenter.k8s.gcp":               "Karpenter",
	"resource.k8s.io":                 "Dynamic Resource Allocation",
	"kueue.x-k8s.io":                  "Kueue",
	"autoscaling.x-k8s.io":            "Cluster Autoscaler",
	"crd.k8s.amazonaws.com":           "AWS VPC CNI",
	"vpcresources.k8s.aws":            "AWS VPC CNI",
	"elbv2.k8s.aws":                   "AWS Load Balancer",
	"eks.amazonaws.com":               "EKS",
	"networking.k8s.aws":              "AWS Networking",
	"acid.zalan.do":                   "Zalando Postgres",
	"postgresql.cnpg.io":              "CloudNativePG",
	"barmancloud.cnpg.io":             "CloudNativePG",
	"serving.kserve.io":               "KServe",
	"ray.io":                          "KubeRay",
	"leaderworkerset.x-k8s.io":        "LeaderWorkerSet",
	"jobset.x-k8s.io":                 "JobSet",
	"inference.networking.k8s.io":     "Inference Gateway",
	"inference.networking.x-k8s.io":   "Inference Gateway",
	"llm-d.ai":                        "llm-d",
	"nvidia.com":                      "NVIDIA GPU Operator",
	"apps.nvidia.com":                 "NVIDIA NIM",
	"amd.com":                         "AMD GPU Operator",
	"trainer.kubeflow.org":            "Kubeflow",
	"scheduling.run.ai":               "KAI Scheduler",
	"kai.scheduler":                   "KAI Scheduler",
	"kaito.sh":                        "KAITO",
	"ate.dev":                         "Agents",
	"agents.x-k8s.io":                 "Agents",
	"extensions.agents.x-k8s.io":      "Agents",
	"api.kagent.dev":                  "Agents",
	"kagent.dev":                      "Agents",
	"batch.volcano.sh":                "Volcano",
	"scheduling.volcano.sh":           "Volcano",
	"flow.volcano.sh":                 "Volcano",
	"bus.volcano.sh":                  "Volcano",
}
