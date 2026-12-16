package nativeui

import (
	"regexp"
	"strconv"
	"strings"
)

// contextName is what a kubeconfig context's name says about its cluster, as
// the web UI reads it (packages/k8s-ui/src/utils/context-name.ts).
type contextName struct {
	provider, account, region, cluster string
}

var (
	gkeName       = regexp.MustCompile(`^gke_([a-z][a-z0-9-]+)_([a-z][a-z0-9-]*)_(.+)$`)
	eksARNName    = regexp.MustCompile(`^arn:aws:eks:([^:]+):(\d+):cluster/(.+)$`)
	eksctlName    = regexp.MustCompile(`^(.+)@([^.]+)\.([^.]+)\.eksctl\.io$`)
	aksName       = regexp.MustCompile(`^cluster(?:User|Admin)_([^_]+)_(.+)$`)
	openshiftName = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*)/([a-z0-9][a-z0-9-]*|\[[0-9a-fA-F:.]+\]):(\d{1,5})/(.+)$`)
)

func parseContextName(name string) contextName {
	// A GCP location always has a digit; without one the name only looks like GKE's.
	if m := gkeName.FindStringSubmatch(name); m != nil && strings.ContainsAny(m[2], "0123456789") {
		return contextName{"GKE", m[1], m[2], m[3]}
	}
	if m := eksARNName.FindStringSubmatch(name); m != nil {
		return contextName{"EKS", m[2], m[1], m[3]}
	}
	if m := eksctlName.FindStringSubmatch(name); m != nil {
		return contextName{"EKS", "eksctl", m[3], m[2]}
	}
	if m := aksName.FindStringSubmatch(name); m != nil {
		return contextName{"AKS", m[1], "", m[2]}
	}
	// `oc login` writes <project>/<host>:<port>/<user>; only the host names
	// the cluster.
	if m := openshiftName.FindStringSubmatch(name); m != nil {
		port, err := strconv.Atoi(m[3])
		if err == nil && port >= 1 && port <= 65535 && !strings.HasSuffix(m[1], "-") && !strings.HasSuffix(m[2], "-") {
			return contextName{cluster: m[2]}
		}
	}
	return contextName{cluster: name}
}
