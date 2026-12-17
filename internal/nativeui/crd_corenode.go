package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	corev1 "k8s.io/api/core/v1"

	"github.com/skyhook-io/radar/pkg/accelerators"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

var coreNodeKinds = map[string]kindView{
	"/nodes": {status: coreNodeStatus, sections: coreNodeSections, live: coreNodeLive, ownConditions: true},
}

func coreNodeStatus(obj map[string]any) (string, Tone) {
	nd := typed[corev1.Node](obj)
	if nd == nil {
		return statusOf(obj, "Node")
	}
	lc := health.NodeLifecycle(nd, time.Now())
	return lc.Label, levelTone(lc.Level)
}

func coreNodeSections(obj map[string]any, now time.Time) []Section {
	nd := typed[corev1.Node](obj)
	if nd == nil {
		nd = &corev1.Node{}
	}
	lc := health.NodeLifecycle(nd, now)
	out := coreNodeAlerts(obj, nd, lc, now)
	capacity, alloc := strMap(obj, "status", "capacity"), strMap(obj, "status", "allocatable")
	g := &Grid{Columns: []string{"Resource", "Capacity", "Allocatable"}}
	row := func(label, key string) {
		if capacity[key] != "" || alloc[key] != "" {
			g.Rows = append(g.Rows, []string{label, coreQuantity(key, capacity[key]), coreQuantity(key, alloc[key])})
		}
	}
	row("CPU", "cpu")
	row("Memory", "memory")
	row("Pods", "pods")
	row("Storage", "ephemeral-storage")
	acc := Section{Title: "Accelerators"}
	for _, key := range coreExtended(capacity, alloc) {
		if !coreIsAccelerator(key) {
			row(key, key)
			continue
		}
		a := firstNonEmpty(alloc[key], "-")
		if have, ok := coreWhole(capacity[key]); ok && accelerators.IsAcceleratorCountKey(key) {
			if can, ok := coreWhole(alloc[key]); ok && have > can {
				a += fmt.Sprintf(" · %d of %d not allocatable", have-can, have)
			}
		}
		acc.Cards = append(acc.Cards, Card{Title: key, Sub: coreAcceleratorKind(key),
			Tags:   nonEmptyTexts(coreSharing(key, nd.Labels, nd.Annotations)),
			Fields: []Field{kv("Capacity", firstNonEmpty(capacity[key], "-")), kv("Allocatable", a)}})
	}
	out = append(out, Section{Title: "Capacity", Grid: g}, acc)

	info := func(key string) string { return str(obj, "status", "nodeInfo", key) }
	out = append(out, factSection("Node & Platform",
		kv("Instance", nd.Labels["node.kubernetes.io/instance-type"]),
		kv("Zone", nd.Labels["topology.kubernetes.io/zone"]),
		kv("Region", nd.Labels["topology.kubernetes.io/region"]),
		kv("Node Pool", firstNonEmpty(nd.Labels["cloud.google.com/gke-nodepool"], nd.Labels["eks.amazonaws.com/nodegroup"])),
		kv("Family", nd.Labels["cloud.google.com/machine-family"]),
		kv("OS", info("osImage")),
		kv("Arch", info("architecture")),
		kv("Kubelet", info("kubeletVersion")),
		kv("Runtime", info("containerRuntimeVersion")),
		kv("Kernel", info("kernelVersion")),
		kv("Kube-Proxy", info("kubeProxyVersion")),
		kv("Pod CIDR", str(obj, "spec", "podCIDR")),
	))
	addrs := Section{Title: "Addresses"}
	for _, x := range list(obj, "status", "addresses") {
		addrs.Fields = append(addrs.Fields, kv(str(x, "type"), str(x, "address")))
	}
	taints := list(obj, "spec", "taints")
	ts := Section{Title: coreCount("Taints", len(taints))}
	for _, t := range taints {
		v := str(t, "key")
		if x := str(t, "value"); x != "" {
			v += "=" + x
		}
		ts.Tags = append(ts.Tags, v+":"+str(t, "effect"))
	}
	return append(out, addrs, ts, coreConditions(obj, func(cd map[string]any) Tone {
		if str(cd, "type") == "Ready" && lc.Removing && !lc.ReadinessFailed {
			return ToneNeutral
		}
		return corePolarity(cd)
	}))
}

func nonEmptyTexts(vals ...string) []string {
	return slices.DeleteFunc(vals, func(s string) bool { return s == "" })
}

func coreNodeAlerts(obj map[string]any, nd *corev1.Node, lc health.NodeLifecycleState, now time.Time) []Section {
	words := map[string]string{"DiskPressure": "Disk pressure", "MemoryPressure": "Memory pressure", "PIDPressure": "PID pressure", "NetworkUnavailable": "Network unavailable"}
	var items []string
	for _, cd := range list(obj, "status", "conditions") {
		typ, msg := str(cd, "type"), str(cd, "message")
		word := words[typ]
		switch {
		case typ == "Ready" && lc.ReadinessFailed:
			word = "Node is NotReady"
		case word == "" || str(cd, "status") != "True" || !slices.Contains(lc.Problems, typ):
			continue
		}
		items = append(items, cond(msg != "", word+": "+msg, word))
	}
	var out []Section
	if len(items) > 0 {
		out = append(out, alertSection(cond(lc.Level == health.LevelUnhealthy, ToneUnhealthy, ToneDegraded), "Issues Detected", "", items...))
	}
	switch {
	case lc.Removing:
		tone := levelTone(lc.Level)
		if tone == ToneHealthy {
			tone = ToneNeutral
		}
		since := "Removal start time is not reported."
		if !lc.StartedAt.IsZero() {
			since = "Marked for removal " + Age(lc.StartedAt, now) + " ago."
		}
		out = append(out, alertSection(tone, lc.Label+cond(lc.Delayed, " — taking longer than expected", ""), cond(lc.Delayed,
			"Check remaining pods, disruption budgets and controller events. Do not uncordon during removal.",
			"This node is marked for removal. New pods are kept off it while the controller prepares or completes removal.")+" "+since))
	case nd.Spec.Unschedulable && coreNVSentinel(nd.Annotations):
		out = append(out, alertSection(ToneDegraded, "Cordoned by NVSentinel",
			"New pods won't be scheduled here. NVSentinel cordons a node when it finds a fault and normally lifts the cordon once the fault clears; the conditions below show what it found."))
	case nd.Spec.Unschedulable:
		out = append(out, alertSection(ToneDegraded, "Cordoned",
			"New pods won't be scheduled here. The node may be under maintenance; who cordoned it is not recorded. Resume scheduling only after confirming maintenance has finished."))
	}
	return out
}

// coreNVSentinel is whether NVSentinel placed the cordon: one it found already
// there carries quarantineHealthEventCordonPreExisting, and an event of "[]"
// is no quarantine.
func coreNVSentinel(annotations map[string]string) bool {
	event := strings.TrimSpace(annotations["quarantineHealthEvent"])
	_, before := annotations["quarantineHealthEventCordonPreExisting"]
	return event != "" && event != "[]" && annotations["quarantineHealthEventIsCordoned"] == "True" && !before
}

func coreQuantity(key, q string) string {
	if q == "" {
		return "-"
	}
	return formatQuantity(key, q)
}

func coreWhole(q string) (int64, bool) {
	v, ok := quantityValue(q)
	return int64(v), ok && v == math.Trunc(v)
}

// coreExtended are the resources beyond the four every node has that it has
// any of, GPUs first.
func coreExtended(capacity, alloc map[string]string) []string {
	seen := map[string]string{}
	for _, m := range []map[string]string{capacity, alloc} {
		for k := range m {
			seen[k] = ""
		}
	}
	keys := slices.DeleteFunc(sortedStrings(seen), func(k string) bool {
		return slices.Contains([]string{"cpu", "memory", "pods", "ephemeral-storage"}, k) ||
			firstNonEmpty(capacity[k], "0") == "0" && firstNonEmpty(alloc[k], "0") == "0"
	})
	rank := func(k string) int { return cond(coreIsGPU(k), 0, cond(coreIsAccelerator(k), 1, 2)) }
	slices.SortStableFunc(keys, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	return keys
}

func coreHasPrefix(s string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(s, p) })
}

func coreIsVGPU(key string) bool {
	return coreHasPrefix(key, "nvidia.com/gpumem", "nvidia.com/gpucores", "volcano.sh/vgpu", "hami.io/")
}

func coreIsGPU(key string) bool {
	return accelerators.IsGPUCountKey(key) || strings.HasSuffix(key, "/gpu.shared") || strings.HasPrefix(key, "gpu.intel.com/") || coreIsVGPU(key)
}

func coreIsAccelerator(key string) bool {
	return coreIsGPU(key) || coreHasPrefix(key, "aws.amazon.com/neuron", "google.com/tpu", "habana.ai/") || accelerators.IsAcceleratorCountKey(key)
}

func coreAcceleratorKind(key string) string {
	for prefix, name := range map[string]string{"aws.amazon.com/neuron": "Neuron", "google.com/tpu": "TPU", "habana.ai/": "Gaudi"} {
		if strings.HasPrefix(key, prefix) {
			return name + " accelerator · not a GPU"
		}
	}
	return ""
}

func coreSharing(key string, labels, annotations map[string]string) string {
	if coreIsVGPU(key) {
		return "Shared vGPU"
	}
	if _, hami := annotations["hami.io/node-nvidia-register"]; hami && key == "nvidia.com/gpu" {
		return "Shared vGPU (HAMi)"
	}
	base, renamed := strings.CutSuffix(key, ".shared")
	if base != "nvidia.com/gpu" && !strings.HasPrefix(base, "nvidia.com/mig-") {
		return cond(renamed, "Shared", "")
	}
	count := ""
	if n, ok := coreWhole(labels[base+".replicas"]); ok && n > 1 {
		count = fmt.Sprintf(" (%d×)", n)
	}
	switch labels[base+".sharing-strategy"] {
	case "time-slicing":
		return "Time-sliced" + count
	case "mps":
		return "MPS shared" + count
	}
	return cond(renamed || count != "", "Shared"+count, "")
}

// --- What needs a request ---

type coreAllocated struct {
	Node           string                `json:"node"`
	NodeUID        string                `json:"nodeUid"`
	Certainty      capacityapi.Certainty `json:"certainty"`
	Requests       map[string]string     `json:"requests"`
	RequestingPods map[string]int        `json:"requestingPods"`
	PodCoverage    resourceapi.Coverage  `json:"podCoverage"`
}

type coreDrainPod struct {
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Outcome     string `json:"outcome"`
	Reason      string `json:"reason"`
	Terminating *bool  `json:"terminating"`
}

type coreDrainPlan struct {
	GeneratedAt   time.Time      `json:"generatedAt"`
	Pods          []coreDrainPod `json:"pods"`
	PDBsEvaluated bool           `json:"pdbsEvaluated"`
	PDBError      string         `json:"pdbError"`
}

type coreNodeState struct {
	allocated loaded[coreAllocated]
	plan      loaded[coreDrainPlan]
	clock     coreClock
}

func coreNodeLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	v, _ := coreLive[coreNodeState](d)
	nd := typed[corev1.Node](d.read.Resource)
	removing := nd != nil && health.NodeLifecycle(nd, time.Now()).Removing
	base := "/nodes/" + url.PathEscape(d.name)
	if v.clock.due(time.Now()) {
		load(a, &v.allocated, func(ctx context.Context) (coreAllocated, error) {
			var out coreAllocated
			err := a.client.do(ctx, http.MethodGet, base+"/allocated", nil, &out)
			return out, err
		})
		if removing {
			load(a, &v.plan, func(ctx context.Context) (coreDrainPlan, error) {
				var out coreDrainPlan
				err := a.client.send(ctx, http.MethodPost, base+"/drain-plan", nil, DrainOptions{DeleteEmptyDirData: true, Force: true}, &out)
				return out, err
			})
		}
	}
	a.coreDraw(c, d, coreRequested(v.allocated, d.read.Resource))
	if removing {
		a.coreDraw(c.Key("plan"), d, coreRemoval(v.plan, time.Now())...)
	}
}

// coreRequested is what the Pods on a node ask for. A sum over the Pods Radar
// can see is a lower bound, so it gets no share of the node.
func coreRequested(l loaded[coreAllocated], obj map[string]any) Section {
	s := Section{Title: "Pod Requests"}
	got := l.data
	alloc := strMap(obj, "status", "allocatable")
	switch {
	case l.err != nil:
		s.Note = "Pod requests unavailable: " + l.err.Error()
		return s
	case !l.ok:
		s.Note = "Loading Pod requests…"
		return s
	case got.Node != str(obj, "metadata", "name") || got.NodeUID != str(obj, "metadata", "uid"):
		// A node of the same name has replaced the one shown.
		s.Note = "Pod requests unavailable — failed to load scheduled requests."
		return s
	case got.Certainty != capacityapi.CertaintyExact && got.Certainty != capacityapi.CertaintyLowerBound:
		s.Note = "? Unavailable. " + corePodCoverage(got.Certainty, got.PodCoverage, 0)
		return s
	}
	exact := got.Certainty == capacityapi.CertaintyExact
	s.Grid = &Grid{Columns: []string{"Resource", "Requested", "Allocatable", "Pods"}}
	var spare int64
	keys := append([]string{"cpu", "memory", "pods", "ephemeral-storage"}, slices.DeleteFunc(coreExtended(strMap(obj, "status", "capacity"), alloc),
		func(k string) bool { return !coreIsAccelerator(k) })...)
	for _, key := range keys {
		raw := firstNonEmpty(got.Requests[key], "0")
		want, _ := quantityValue(raw)
		have, known := quantityValue(alloc[key])
		text := ""
		switch {
		case exact:
			text = coreQuantity(key, raw)
			if pct := corePercent(want, have); known && pct != "" {
				text += " (" + pct + ")"
			}
		case want <= 0:
			text = "≥ None in scope"
		default:
			text = "≥ " + coreFloor(key, raw, want)
		}
		if coreIsAccelerator(key) {
			if w, ok := coreWhole(raw); ok {
				if n, ok := coreWhole(alloc[key]); ok && n > w {
					if exact {
						text += fmt.Sprintf(" · %d uncommitted", n-w)
					} else {
						spare = n - w
					}
				}
			}
		}
		pods := ""
		if n, ok := got.RequestingPods[key]; ok {
			pods = cond(exact, "", "≥") + fmt.Sprint(n)
		}
		s.Grid.Rows = append(s.Grid.Rows, []string{cond(key == "pods", "Pods scheduled", resourceLabel(key)), text, coreQuantity(key, alloc[key]), pods})
	}
	s.Note = cond(exact, "Scheduled non-terminal Pod requests.", corePodCoverage(got.Certainty, got.PodCoverage, spare))
	return s
}

// corePercent never rounds onto 0% or 100%: those two say something a near
// miss does not.
func corePercent(want, have float64) string {
	if have <= 0 || want < 0 {
		return ""
	}
	pct := want / have * 100
	rounded := math.Round(pct)
	switch {
	case want == 0:
		return "0%"
	case pct < 1:
		return "<1%"
	case want < have && rounded >= 100:
		return "<100%"
	case want > have && rounded <= 100:
		return ">100%"
	}
	return fmt.Sprintf("%.0f%%", rounded)
}

// coreFloor rounds down, so that what follows "≥" is never more than the sum.
func coreFloor(key, raw string, v float64) string {
	switch key {
	case "cpu":
		milli := int64(math.Round(v * 1000))
		switch {
		case milli >= 1000:
			return trimFloat(float64(milli/100)/10) + " cores"
		case milli >= 10:
			return fmt.Sprintf("0.%02d cores", milli/10)
		}
	case "memory", "ephemeral-storage":
		n := int64(v)
		for _, u := range []struct {
			size int64
			name string
		}{{1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
			if n < u.size {
				continue
			}
			if u.name != "GiB" {
				return fmt.Sprintf("%d %s", n/u.size, u.name)
			}
			hundredths := n/u.size*100 + n%u.size*100/u.size
			if n >= 10*u.size {
				return fmt.Sprintf("%d.%d GiB", hundredths/100, hundredths%100/10)
			}
			return fmt.Sprintf("%d.%02d GiB", hundredths/100, hundredths%100)
		}
		return fmt.Sprintf("%d B", n)
	}
	return raw
}

func corePodCoverage(certainty capacityapi.Certainty, cov resourceapi.Coverage, spare int64) string {
	codes := make([]readreason.Code, 0, len(cov.Gaps))
	for _, g := range cov.Gaps {
		codes = append(codes, g.Code)
	}
	code := readreason.Primary(codes)
	if certainty != capacityapi.CertaintyLowerBound {
		switch code {
		case readreason.UserForbidden, readreason.UserNoNamespaceAccess:
			return "Pods could not be read — your permissions exclude listing pods on this cluster."
		case readreason.UserNamespaceNotVisible:
			return "Pods could not be read — no namespaces are visible to you on this cluster."
		case readreason.OutsideNamespacePin:
			return "Pods could not be read — Radar is pinned to another namespace with --namespace-scope."
		case readreason.UserPermissionCheckFailed:
			return "Pods could not be read — pod permissions could not be verified."
		case readreason.RadarForbidden, readreason.RadarKindNotCollected, readreason.RadarNamespaceNotCollected:
			return "Pods could not be read — Radar's collector cannot list pods on this cluster."
		case readreason.RadarCredentialsRejected:
			return "Pods could not be read — Kubernetes rejected Radar's credentials for pods."
		case readreason.KindSyncPending, readreason.KindSyncTimedOut:
			return "Pods are still loading on this cluster."
		}
		return "Pods could not be read on this cluster."
	}
	tail := cond(spare > 0, fmt.Sprintf("; up to %d more within allocatable", spare), "") + "."
	missing := 0
	for _, g := range cov.Gaps {
		if g.Code == code && g.Namespaces != nil && g.Namespaces.Extent == "" {
			missing += g.Namespaces.Count
		}
	}
	hidden := code == readreason.UserForbidden || code == readreason.UserNamespaceNotVisible
	switch {
	case slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByNamespacePin):
		return "Radar is pinned with --namespace-scope; pods in other namespaces are excluded" + tail
	case missing > 0:
		what := " could not be read"
		switch {
		case hidden:
			what = " aren't visible to you"
		case code == readreason.KindSyncPending || code == readreason.KindSyncTimedOut:
			what = " are still loading"
		}
		return "Pods in " + plural(missing, "namespace", "namespaces") + what + tail
	case hidden || slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByUserAccess):
		return "Pods in other namespaces aren't visible to you" + tail
	case code == readreason.RadarNamespaceNotCollected || slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByNamespaceCollection):
		return "Radar collects pods only in a subset of namespaces" + tail
	}
	return "Pods in some namespaces could not be read" + tail
}

// coreRemoval is what still runs on a node that is being removed.
func coreRemoval(l loaded[coreDrainPlan], now time.Time) []Section {
	s := Section{Title: "Remaining Pods"}
	if l.err != nil {
		s.Note = "Drain details unavailable: " + l.err.Error()
		return []Section{s}
	}
	if !l.ok {
		s.Note = "Checking remaining pods and disruption budgets…"
		return []Section{s}
	}
	plan := l.data
	terminating, skipped := 0, 0
	reported := true
	var blocked []string
	s.Grid = &Grid{Columns: []string{"Pod", "Status"}, ToneCol: 1, Links: map[[2]int]Ref{}}
	for i, pod := range plan.Pods {
		going := pod.Terminating != nil && *pod.Terminating
		reported = reported && pod.Terminating != nil
		id, word, tone := pod.Namespace+"/"+pod.Name, "Remaining", ToneNeutral
		switch {
		case going:
			terminating++
			word = "Terminating"
		case pod.Outcome == "may-block":
			word, tone = "Budget may block", ToneDegraded
			blocked = append(blocked, id+": "+pod.Reason)
		case pod.Outcome == "skip":
			word = "Skipped by drain estimate"
		}
		if pod.Outcome == "skip" {
			skipped++
		}
		s.Grid.Rows = append(s.Grid.Rows, []string{id, word})
		s.Grid.Tones = append(s.Grid.Tones, tone)
		s.Grid.Links[[2]int{i, 0}] = Ref{Kind: "Pod", Namespace: pod.Namespace, Name: pod.Name}
	}
	s.Note = fmt.Sprintf("%s in the current snapshot · %s · %d skipped by drain estimate (DaemonSet, static or completed).",
		plural(len(plan.Pods), "pod", "pods"), cond(reported, fmt.Sprintf("%d terminating", terminating), "termination state unavailable from this Radar"), skipped)
	notes := []string{}
	if !plan.GeneratedAt.IsZero() {
		notes = append(notes, "Checked "+Age(plan.GeneratedAt, now)+" ago. This is a snapshot, not an eviction history. Disruption-budget checks estimate what the Eviction API would allow now.")
	}
	s.Lines = append(notes, "Removal controllers can also hold pods marked karpenter.sh/do-not-disrupt or cluster-autoscaler.kubernetes.io/safe-to-evict=false. Those policies are not evaluated by this drain estimate.")
	var out []Section
	if !plan.PDBsEvaluated {
		out = append(out, alertSection(ToneDegraded, "Disruption-budget checks are incomplete", plan.PDBError))
	}
	if len(blocked) > 0 {
		out = append(out, alertSection(ToneDegraded, "Disruption budgets may block removal", "", blocked...))
	}
	return append(out, s)
}
