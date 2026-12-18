package nativeui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/health"
	"k8s.io/apimachinery/pkg/api/resource"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

// cellInk is the color of a cell's text.
type cellInk int

const (
	inkPlain cellInk = iota
	inkStrong
	inkDim
	inkGood
	inkWarn
	inkBad
	inkViolet
	inkAlert
)

// listCell is what one cell of the Resources list shows, sorts by and is
// filtered by.
type listCell struct {
	text   string
	sub    string // after the text, dimmer
	below  bool   // sub goes under the text instead
	ink    cellInk
	bold   bool
	mono   bool
	badge  bool
	tone   Tone
	hue    string // a badge color outside the health tones
	tip    string
	warn   []string // what the warning sign beside it says
	warnIn cellInk
	tls    bool
	prefix string // a small badge before the text
	bar    *usageBar

	num    float64
	byNum  bool
	filter string
}

func plainCell(s string) listCell {
	if s == "" {
		return listCell{text: "-", ink: inkDim}
	}
	return listCell{text: s, filter: s}
}

func inked(s string, ink cellInk) listCell { return listCell{text: s, ink: ink, filter: s} }

func badgeCell(s string, tone Tone) listCell {
	return listCell{text: s, badge: true, tone: tone, filter: s}
}

func hueBadge(s, hue string) listCell { return listCell{text: s, badge: true, hue: hue, filter: s} }

func numCell(n int64) listCell {
	s := strconv.FormatInt(n, 10)
	return listCell{text: s, num: float64(n), byNum: true, filter: s}
}

func (l listCell) tipped(tip string) listCell { l.tip = tip; return l }
func (l listCell) sortNum(n float64) listCell { l.num, l.byNum = n, true; return l }
func (l listCell) strong() listCell           { l.bold = true; return l }
func (l listCell) inMono() listCell           { l.mono = true; return l }
func (l listCell) withSub(s string) listCell  { l.sub = s; return l }

func compareCells(a, b listCell) int {
	if a.byNum && b.byNum {
		return cmp.Compare(a.num, b.num)
	}
	return cmp.Compare(strings.ToLower(a.filter), strings.ToLower(b.filter))
}

// jsonText is a JSON value as text; a large number never reads as 1e+07.
func jsonText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e15 {
			return strconv.FormatInt(int64(t), 10)
		}
	}
	return fmt.Sprint(v)
}

func val(obj map[string]any, path ...string) string { return jsonText(dig(obj, path...)) }

func n64(obj map[string]any, path ...string) int64 { n, _ := num(obj, path...); return n }

func stamp(obj map[string]any, path ...string) time.Time {
	t, _ := time.Parse(time.RFC3339, str(obj, path...))
	return t
}

// typed reads an object into its Go type, for the rules Radar's server and
// this window share; nil when the object does not fit it.
func typed[T any](obj map[string]any) *T {
	out := new(T)
	b, err := json.Marshal(obj)
	if err != nil || json.Unmarshal(b, out) != nil {
		return nil
	}
	return out
}

// shortSpan is a duration in its largest unit.
func shortSpan(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d >= time.Second:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return "<1s"
}

func longSpan(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s >= 86400:
		return fmt.Sprintf("%dd %dh", s/86400, s%86400/3600)
	case s >= 3600:
		return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	return fmt.Sprintf("%ds", s)
}

func levelTone(l health.Level) Tone {
	switch l {
	case health.LevelHealthy:
		return ToneHealthy
	case health.LevelDegraded:
		return ToneDegraded
	case "alert":
		return ToneAlert
	case health.LevelUnhealthy:
		return ToneUnhealthy
	}
	return ToneNeutral
}

// --- Workloads ---

var workloadProblemMenu = []string{"Unavailable", "Rollout Stuck", "Rollout In Progress"}

func workloadActivity(resource string, obj map[string]any) health.WorkloadRolloutActivity {
	switch resource {
	case "deployments":
		if o := typed[appsv1.Deployment](obj); o != nil {
			return health.WorkloadRollout(o)
		}
	case "statefulsets":
		if o := typed[appsv1.StatefulSet](obj); o != nil {
			return health.WorkloadRollout(o)
		}
	case "daemonsets":
		if o := typed[appsv1.DaemonSet](obj); o != nil {
			return health.WorkloadRollout(o)
		}
	}
	return health.WorkloadRolloutActivity{Phase: health.RolloutIdle}
}

type workloadCounts struct{ desired, ready, updated, available int64 }

func countsOf(resource string, obj map[string]any) workloadCounts {
	if resource == "daemonsets" {
		return workloadCounts{n64(obj, "status", "desiredNumberScheduled"), n64(obj, "status", "numberReady"),
			n64(obj, "status", "updatedNumberScheduled"), n64(obj, "status", "numberAvailable")}
	}
	desired := int64(1)
	if dig(obj, "spec", "replicas") != nil {
		desired = n64(obj, "spec", "replicas")
	}
	return workloadCounts{desired, n64(obj, "status", "readyReplicas"), n64(obj, "status", "updatedReplicas"), n64(obj, "status", "availableReplicas")}
}

// workloadHealth is how many replicas are up, and how bad that is.
func workloadHealth(resource string, obj map[string]any, n workloadCounts) (string, Tone) {
	observed, generation := n64(obj, "status", "observedGeneration"), n64(obj, "metadata", "generation")
	converging := observed > 0 && observed < generation
	if resource == "daemonsets" {
		count := fmt.Sprintf("%d/%d", n.ready, n.desired)
		switch {
		case n.desired == 0:
			return "0 nodes", ToneNeutral
		case n.ready >= n.desired && n.updated >= n.desired:
			return fmt.Sprintf("%d/%d", n.desired, n.desired), ToneHealthy
		case converging:
			return count, ToneNeutral
		}
		return count, cond(n.ready > 0, ToneDegraded, ToneUnhealthy)
	}
	count := fmt.Sprintf("%d/%d", min(n.ready, n.desired), n.desired)
	target := n.desired
	if resource == "statefulsets" {
		target = max(0, n.desired-n64(obj, "spec", "updateStrategy", "rollingUpdate", "partition"))
	}
	switch {
	case n.desired == 0:
		return "Scaled to 0", ToneNeutral
	case n.ready >= n.desired && n.available >= n.desired:
		return count, ToneHealthy
	case converging:
		return count, ToneNeutral
	case n.updated > 0 && n.updated < target:
		return fmt.Sprintf("Updating %d/%d", n.updated, target), ToneDegraded
	case n.ready > 0:
		return count, ToneDegraded
	}
	return count, ToneUnhealthy
}

func healthWord(text string, tone Tone) string {
	switch {
	case text == "Scaled to 0":
		return text
	case tone == ToneHealthy:
		return "Healthy"
	case tone == ToneDegraded:
		return "Degraded"
	case tone == ToneAlert:
		return "Alert"
	case tone == ToneUnhealthy:
		return "Unhealthy"
	}
	return "Neutral"
}

func activityTone(act health.WorkloadRolloutActivity) Tone {
	switch act.Phase {
	case health.RolloutStalled:
		return ToneUnhealthy
	case health.RolloutPaused:
		return ToneDegraded
	case health.RolloutWaiting:
		return cond(act.Manual, ToneDegraded, ToneNeutral)
	}
	return ToneNeutral
}

// workloadBadge is a workload's status: the rollout under way, with the
// workload's health in front when that is the worse of the two.
func workloadBadge(resource string, obj map[string]any, n workloadCounts) listCell {
	text, tone := workloadHealth(resource, obj, n)
	act := workloadActivity(resource, obj)
	if !act.Active && act.Phase != health.RolloutStalled {
		return badgeCell(healthWord(text, tone), tone).tipped(text)
	}
	label, at := act.Label, activityTone(act)
	if tone > at && tone != ToneHealthy {
		label, at = healthWord(text, tone)+" · "+label, tone
	}
	return badgeCell(label, at).tipped(strings.TrimPrefix(act.Detail+" · "+act.Label, " · "))
}

func workloadProblems(resource string, obj map[string]any, n workloadCounts) []string {
	if n.desired == 0 {
		return nil
	}
	var out []string
	available := n.available
	if resource == "daemonsets" || dig(obj, "status", "availableReplicas") == nil {
		available = n.ready
	}
	if n.ready == 0 {
		out = append(out, "No pods ready")
	} else if available < n.desired {
		out = append(out, fmt.Sprintf("%d pods unavailable", n.desired-available))
	}
	if resource == "daemonsets" {
		return out
	}
	if n.updated > 0 && n.updated < n.desired {
		out = append(out, "Rollout in progress")
	}
	if resource == "deployments" {
		for _, cd := range list(obj, "status", "conditions") {
			if str(cd, "type") == "Progressing" && str(cd, "status") == "False" && str(cd, "reason") == "ProgressDeadlineExceeded" {
				out = append(out, "Rollout stuck")
			}
		}
	}
	return out
}

func workloadCategories(problems []string) []string {
	var out []string
	if slices.ContainsFunc(problems, func(m string) bool { return strings.Contains(m, "unavailable") || m == "No pods ready" }) {
		out = append(out, "Unavailable")
	}
	if slices.Contains(problems, "Rollout stuck") {
		out = append(out, "Rollout Stuck")
	}
	if slices.Contains(problems, "Rollout in progress") {
		out = append(out, "Rollout In Progress")
	}
	return out
}

func readyInk(ready, desired int64) cellInk {
	switch {
	case ready >= desired:
		return cond(desired > 0, inkGood, inkPlain)
	case ready > 0:
		return inkWarn
	}
	return inkBad
}

func ratioOf(ready, desired int64) float64 {
	if desired <= 0 {
		return 0
	}
	return float64(ready) / float64(desired)
}

// shortImages names the images without their registries.
func shortImages(obj map[string]any) []string {
	var out []string
	for _, ct := range list(obj, "spec", "template", "spec", "containers") {
		img := str(ct, "image")
		out = append(out, img[strings.LastIndex(img, "/")+1:])
	}
	return out
}

func workloadCells(resource string, obj map[string]any, r *Row) {
	n := countsOf(resource, obj)
	problems := workloadProblems(resource, obj, n)
	r.problems = workloadCategories(problems)
	r.cells[colStatus] = workloadBadge(resource, obj, n)
	ready := inked(fmt.Sprintf("%d/%d", min(n.ready, n.desired), n.desired), readyInk(n.ready, n.desired)).strong()
	if resource == "daemonsets" {
		ready.text = strconv.FormatInt(min(n.ready, n.desired), 10)
	}
	ready.warn, ready.warnIn = problems, inkBad
	r.cells["ready"] = ready.sortNum(ratioOf(n.ready, n.desired))
	r.cells["desired"] = numCell(n.desired)
	r.cells["upToDate"] = numCell(n.updated)
	r.cells["available"] = numCell(n.available)
	images := shortImages(obj)
	r.cells["images"] = plainCell(strings.Join(images, ", ")).tipped(strings.Join(images, "\n"))
	r.rank = workloadRank(n)
}

// workloadRank orders a list nobody sorted: what is not up comes first, what
// is scaled to nothing last.
func workloadRank(n workloadCounts) int {
	switch {
	case n.desired == 0:
		return 2
	case n.ready >= n.desired:
		return 1
	}
	return 0
}

func replicaSetCells(obj map[string]any, r *Row) {
	n := countsOf("replicasets", obj)
	r.cells["ready"] = inked(fmt.Sprintf("%d/%d", n.ready, n.desired), readyInk(n.ready, n.desired)).strong().sortNum(ratioOf(n.ready, n.desired))
	owner := ""
	if refs := list(obj, "metadata", "ownerReferences"); len(refs) > 0 {
		owner = str(refs[0], "kind") + "/" + str(refs[0], "name")
	}
	r.cells["owner"] = plainCell(owner)
	r.inactive = n64(obj, "spec", "replicas") == 0
	r.cells[colStatus] = cond(r.inactive, badgeCell("Old", ToneNeutral), hueBadge("Active", "blue"))
	r.rank = workloadRank(n)
}

// --- Network ---

func serviceCells(obj map[string]any, r *Row) {
	typ := firstNonEmpty(str(obj, "spec", "type"), "ClusterIP")
	r.cells["type"] = hueBadge(typ, cond(typ == "LoadBalancer" || typ == "NodePort", "violet", ""))
	kv := pairs(strMap(obj, "spec", "selector"))
	text := "None"
	switch {
	case typ == "ExternalName":
		text = str(obj, "spec", "externalName")
	case len(kv) > 2:
		text = strings.Join(kv[:2], ", ") + fmt.Sprintf(" +%d", len(kv)-2)
	case len(kv) > 0:
		text = strings.Join(kv, ", ")
	}
	r.cells["selector"] = plainCell(text).tipped(strings.Join(kv, "\n"))
	switch {
	case typ == "ExternalName":
		r.cells["endpoints"] = hueBadge("External", "violet")
	case len(kv) == 0:
		r.cells["endpoints"] = badgeCell("None", ToneNeutral)
	default:
		r.cells["endpoints"] = badgeCell("Active", ToneHealthy)
	}
	var ps, nodePorts []string
	for _, p := range list(obj, "spec", "ports") {
		s := val(p, "port")
		if t := val(p, "targetPort"); t != "" && t != s {
			s += ":" + t
		}
		if pr := str(p, "protocol"); pr != "" && pr != "TCP" {
			s += "/" + pr
		}
		ps = append(ps, s)
		if np := val(p, "nodePort"); np != "" && np != "0" {
			nodePorts = append(nodePorts, np)
		}
	}
	pc := plainCell(strings.Join(ps, ", "))
	if len(ps) > 2 {
		pc = plainCell(fmt.Sprintf("%d ports", len(ps))).tipped(strings.Join(ps, "\n"))
	}
	r.cells["ports"] = pc
	r.cells["externalIP"] = externalAddress(obj, typ, nodePorts)
}

func firstAndMore(vals []string) string {
	if len(vals) > 2 {
		return fmt.Sprintf("%s +%d", vals[0], len(vals)-1)
	}
	return strings.Join(vals, ", ")
}

func externalAddress(obj map[string]any, typ string, nodePorts []string) listCell {
	var ips []string
	text := ""
	switch {
	case typ == "LoadBalancer":
		for _, in := range list(obj, "status", "loadBalancer", "ingress") {
			if v := firstNonEmpty(str(in, "ip"), str(in, "hostname")); v != "" {
				ips = append(ips, v)
			}
		}
		text = firstNonEmpty(firstAndMore(ips), "Pending")
	case typ == "NodePort" && len(nodePorts) > 0:
		text = "NodePort: " + strings.Join(nodePorts, ", ")
	default:
		ext, _ := dig(obj, "spec", "externalIPs").([]any)
		for _, e := range ext {
			ips = append(ips, jsonText(e))
		}
		text = firstAndMore(ips)
	}
	if text == "" {
		return plainCell("")
	}
	return inked(text, inkViolet).tipped(firstNonEmpty(strings.Join(ips, "\n"), text))
}

func endpointSliceCells(obj map[string]any, r *Row) {
	r.cells["service"] = plainCell(strMap(obj, "metadata", "labels")["kubernetes.io/service-name"])
	r.cells["addressType"] = plainCell(str(obj, "addressType"))
	eps := list(obj, "endpoints")
	ready, addrs := 0, 0
	for _, e := range eps {
		if dig(e, "conditions", "ready") != false {
			ready++
		}
		a, _ := e["addresses"].([]any)
		addrs += len(a)
	}
	tone := ToneUnhealthy
	switch {
	case len(eps) == 0:
		tone = ToneNeutral
	case ready == len(eps):
		tone = ToneHealthy
	case ready > 0:
		tone = ToneDegraded
	}
	r.cells["endpoints"] = badgeCell(fmt.Sprintf("%d/%d", ready, len(eps)), tone)
	r.cells["addresses"] = numCell(int64(addrs))
	var ps []string
	for _, p := range list(obj, "ports") {
		s := firstNonEmpty(str(p, "name"), "unnamed") + ":" + firstNonEmpty(val(p, "port"), "-")
		if pr := str(p, "protocol"); pr != "" && pr != "TCP" {
			s += "/" + pr
		}
		ps = append(ps, s)
	}
	r.cells["ports"] = plainCell(strings.Join(ps, ", ")).tipped(strings.Join(ps, "\n"))
}

func ingressCells(obj map[string]any, r *Row) {
	r.cells["class"] = plainCell(firstNonEmpty(str(obj, "spec", "ingressClassName"), strMap(obj, "metadata", "annotations")["kubernetes.io/ingress.class"]))
	var hosts, rules []string
	for _, rule := range list(obj, "spec", "rules") {
		host := str(rule, "host")
		if host != "" {
			hosts = append(hosts, host)
		}
		var paths []string
		for _, p := range list(rule, "http", "paths") {
			paths = append(paths, firstNonEmpty(str(p, "path"), "/")+"→"+firstNonEmpty(str(p, "backend", "service", "name"), "unknown"))
		}
		line := firstNonEmpty(host, "*")
		if len(paths) > 0 {
			line += ": " + strings.Join(paths, ", ")
		}
		rules = append(rules, line)
	}
	h := strings.Join(hosts, ", ")
	if len(hosts) > 2 {
		h = fmt.Sprintf("%s +%d more", hosts[0], len(hosts)-1)
	}
	r.cells["hosts"] = plainCell(firstNonEmpty(h, "*")).tipped(strings.Join(hosts, "\n"))
	ru := firstNonEmpty(strings.Join(rules, "; "), "No rules")
	if len(rules) > 2 {
		ru = fmt.Sprintf("%s; +%d more", rules[0], len(rules)-1)
	}
	r.cells["rules"] = plainCell(ru).tipped(strings.Join(rules, "\n"))
	tls := plainCell("")
	if len(list(obj, "spec", "tls")) > 0 {
		tls = listCell{tls: true, tip: "TLS Enabled", filter: "Yes"}
	}
	r.cells["tls"] = tls
	addr := ""
	if in := list(obj, "status", "loadBalancer", "ingress"); len(in) > 0 {
		addr = firstNonEmpty(str(in[0], "ip"), str(in[0], "hostname"))
	}
	r.cells["address"] = plainCell(firstNonEmpty(addr, "Pending"))
}

// selectorText is a label selector as kubectl writes one.
func selectorText(sel map[string]any) string {
	out := pairs(strMap(sel, "matchLabels"))
	for _, e := range list(sel, "matchExpressions") {
		s := firstNonEmpty(str(e, "key"), "?") + " " + firstNonEmpty(str(e, "operator"), "?")
		if vals, _ := e["values"].([]any); len(vals) > 0 {
			var vs []string
			for _, v := range vals {
				vs = append(vs, jsonText(v))
			}
			s += " (" + strings.Join(vs, ",") + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func networkPolicyCells(obj map[string]any, r *Row) {
	in, _ := dig(obj, "spec", "ingress").([]any)
	eg, _ := dig(obj, "spec", "egress").([]any)
	var types []string
	if ts, _ := dig(obj, "spec", "policyTypes").([]any); len(ts) > 0 {
		for _, want := range []string{"Ingress", "Egress"} {
			if slices.Contains(ts, any(want)) {
				types = append(types, want)
			}
		}
	} else {
		types = []string{"Ingress"}
		if len(eg) > 0 {
			types = append(types, "Egress")
		}
	}
	r.cells["policyTypes"] = plainCell(strings.Join(types, ", "))
	sel, _ := dig(obj, "spec", "podSelector").(map[string]any)
	s := firstNonEmpty(selectorText(sel), "All pods")
	r.cells["selector"] = plainCell(s).tipped(s)
	r.cells["rules"] = plainCell(fmt.Sprintf("%di / %de", len(in), len(eg)))
}

// --- Nodes ---

var camelBreak = regexp.MustCompile(`([a-z])([A-Z])`)

func nodeCells(obj map[string]any, r *Row, now time.Time) {
	nd := typed[corev1.Node](obj)
	if nd == nil {
		return
	}
	lc := health.NodeLifecycle(nd, now)
	var problems []string
	ready := corev1.ConditionStatus("")
	for _, cd := range nd.Status.Conditions {
		if cd.Type == corev1.NodeReady {
			ready = cd.Status
			if lc.ReadinessFailed {
				problems = append(problems, "NotReady")
			}
		} else if cd.Status == corev1.ConditionTrue && slices.Contains([]corev1.NodeConditionType{
			corev1.NodeMemoryPressure, corev1.NodeDiskPressure, corev1.NodePIDPressure, corev1.NodeNetworkUnavailable}, cd.Type) {
			problems = append(problems, camelBreak.ReplaceAllString(string(cd.Type), "$1 $2"))
		}
	}
	if lc.Delayed {
		problems = append(problems, "Removal delayed")
	}
	tone := levelTone(lc.Level)
	st := badgeCell(lc.Label, tone)
	st.warn, st.warnIn = problems, cond(tone == ToneUnhealthy, inkBad, inkWarn)
	r.cells[colStatus] = st
	var roles []string
	for k, v := range nd.Labels {
		if role, ok := strings.CutPrefix(k, "node-role.kubernetes.io/"); ok && role != "" && v != "false" {
			roles = append(roles, cond(role == "master", "control-plane", role))
		}
	}
	slices.Sort(roles)
	r.cells["roles"] = plainCell(firstNonEmpty(strings.Join(slices.Compact(roles), ", "), "worker"))
	switch {
	case len(problems) > 0:
		r.cells["conditions"] = inked(strings.Join(problems, ", "), inkWarn).tipped(strings.Join(problems, "\n"))
	case ready == corev1.ConditionTrue:
		r.cells["conditions"] = inked("Healthy", inkGood)
	case lc.Removing && ready == corev1.ConditionFalse:
		r.cells["conditions"] = plainCell("Not ready (expected during removal)")
	case lc.Removing && ready == corev1.ConditionUnknown:
		r.cells["conditions"] = plainCell("Readiness unknown during removal")
	default:
		r.cells["conditions"] = plainCell("Readiness unknown")
	}
	r.cells["taints"] = plainCell("None")
	if n := len(nd.Spec.Taints); n > 0 {
		var ts []string
		for _, t := range nd.Spec.Taints {
			ts = append(ts, t.ToString())
		}
		r.cells["taints"] = inked(plural(n, "taint", "taints"), inkWarn).tipped(strings.Join(ts, "\n"))
	}
	r.cells["version"] = plainCell(nd.Status.NodeInfo.KubeletVersion)
	whole, shared := gpuAmounts(nd.Status.Allocatable)
	r.cells["gpu"] = gpuCountCell(whole, sharedGPULabel(shared))
	if q, ok := nd.Status.Allocatable[corev1.ResourcePods]; ok {
		r.podCapacity = q.Value()
	}
}

func kubeMinor(version string) string {
	parts := strings.SplitN(strings.TrimPrefix(version, "v"), ".", 3)
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "." + parts[1]
}

// markVersionSkew colors the nodes whose Kubernetes minor version is not the
// one most nodes run.
func markVersionSkew(rows []Row) {
	counts := map[string]int{}
	for _, r := range rows {
		if m := kubeMinor(r.cells["version"].text); m != "" {
			counts[m]++
		}
	}
	most := ""
	for _, m := range slices.Sorted(maps.Keys(counts)) {
		if counts[m] > counts[most] {
			most = m
		}
	}
	for _, r := range rows {
		v := r.cells["version"]
		if m := kubeMinor(v.text); m != "" && m != most {
			v.ink, v.bold, v.tip = inkWarn, true, "Most nodes run "+most
			r.cells["version"] = v
		}
	}
}

// --- Configuration and storage ---

func configMapCells(obj map[string]any, r *Row) {
	data, _ := obj["data"].(map[string]any)
	binary, _ := obj["binaryData"].(map[string]any)
	keys := append(sortedKeys(data), sortedKeys(binary)...)
	size := 0.0
	for _, v := range data {
		size += float64(len(jsonText(v)))
	}
	for _, v := range binary {
		size += math.Floor(float64(len(jsonText(v))) * 0.75)
	}
	k := numCell(int64(len(keys)))
	switch {
	case len(keys) > 3:
		k.sub = fmt.Sprintf("(%s +%d)", strings.Join(keys[:2], ", "), len(keys)-2)
	case len(keys) > 0:
		k.sub = "(" + strings.Join(keys, ", ") + ")"
	}
	r.cells["keys"] = k.tipped(strings.Join(keys, "\n"))
	r.cells["size"] = plainCell(formatBytes(size)).sortNum(size)
}

var secretTypes = map[string][2]string{
	"Opaque": {"Opaque", ""}, "kubernetes.io/tls": {"TLS", "blue"}, "kubernetes.io/dockercfg": {"Docker", "violet"},
	"kubernetes.io/dockerconfigjson": {"Docker", "violet"}, "kubernetes.io/basic-auth": {"Basic Auth", "orange"},
	"kubernetes.io/ssh-auth": {"SSH", "cyan"}, "kubernetes.io/service-account-token": {"SA Token", "green"},
	"bootstrap.kubernetes.io/token": {"Bootstrap", "green"},
}

func secretCells(obj map[string]any, r *Row) {
	typ := firstNonEmpty(str(obj, "type"), "Opaque")
	t, ok := secretTypes[typ]
	if !ok {
		t = [2]string{typ[strings.LastIndex(typ, "/")+1:], ""}
	}
	r.cells["type"] = hueBadge(t[0], t[1]).tipped(typ)
	data, _ := obj["data"].(map[string]any)
	r.cells["keys"] = numCell(int64(len(data)))
}

var shortAccess = map[string]string{"ReadWriteOnce": "RWO", "ReadOnlyMany": "ROX", "ReadWriteMany": "RWX", "ReadWriteOncePod": "RWOP"}

func accessModes(raw any) string {
	modes, _ := raw.([]any)
	var out []string
	for _, m := range modes {
		s := jsonText(m)
		out = append(out, firstNonEmpty(shortAccess[s], s))
	}
	return strings.Join(out, ", ")
}

func sizeCell(s string) listCell {
	l := plainCell(s)
	if q, err := resource.ParseQuantity(s); err == nil {
		l = l.sortNum(q.AsApproximateFloat64())
	}
	return l
}

func reclaimCell(policy string) listCell {
	switch policy {
	case "Delete":
		return inked(policy, inkBad)
	case "Retain":
		return inked(policy, inkGood)
	}
	return plainCell(policy)
}

func pvcCells(obj map[string]any, r *Row) {
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	r.cells[colStatus] = badgeCell(phase, map[string]Tone{"Bound": ToneHealthy, "Pending": ToneDegraded, "Lost": ToneUnhealthy}[phase])
	r.cells["capacity"] = sizeCell(firstNonEmpty(str(obj, "status", "capacity", "storage"), str(obj, "spec", "resources", "requests", "storage")))
	r.cells["storageClass"] = plainCell(str(obj, "spec", "storageClassName"))
	modes := accessModes(dig(obj, "status", "accessModes"))
	r.cells["accessModes"] = plainCell(firstNonEmpty(modes, accessModes(dig(obj, "spec", "accessModes"))))
	r.cells["volume"] = plainCell(str(obj, "spec", "volumeName"))
}

func pvCells(obj map[string]any, r *Row) {
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	r.cells[colStatus] = badgeCell(phase, map[string]Tone{"Bound": ToneHealthy, "Available": ToneHealthy, "Released": ToneDegraded, "Failed": ToneUnhealthy}[phase])
	r.cells["capacity"] = sizeCell(str(obj, "spec", "capacity", "storage"))
	r.cells["accessModes"] = plainCell(accessModes(dig(obj, "spec", "accessModes")))
	r.cells["reclaimPolicy"] = reclaimCell(str(obj, "spec", "persistentVolumeReclaimPolicy"))
	r.cells["storageClass"] = plainCell(str(obj, "spec", "storageClassName"))
	claim := ""
	if name := str(obj, "spec", "claimRef", "name"); name != "" {
		claim = str(obj, "spec", "claimRef", "namespace") + "/" + name
	}
	r.cells["claim"] = plainCell(claim)
}

func storageClassCells(obj map[string]any, r *Row) {
	r.cells["provisioner"] = plainCell(str(obj, "provisioner"))
	r.cells["reclaimPolicy"] = reclaimCell(str(obj, "reclaimPolicy"))
	mode := str(obj, "volumeBindingMode")
	r.cells["bindingMode"] = plainCell(cond(mode == "WaitForFirstConsumer", "WaitForConsumer", mode)).tipped(mode)
	r.cells["expansion"] = yesNoCell(obj["allowVolumeExpansion"] == true, inkGood, inkPlain)
}

func yesNoCell(yes bool, on, off cellInk) listCell {
	if yes {
		return inked("Yes", on)
	}
	return inked("No", off)
}

// --- Batch and scaling ---

func jobCells(obj map[string]any, r *Row, now time.Time) {
	is := func(typ string) bool {
		return slices.ContainsFunc(list(obj, "status", "conditions"), func(cd map[string]any) bool {
			return str(cd, "type") == typ && str(cd, "status") == "True"
		})
	}
	text, tone := "Pending", ToneDegraded
	switch {
	case is("Failed"):
		text, tone = "Failed", ToneUnhealthy
	case is("Complete"):
		text, tone = "Complete", ToneNeutral
	case dig(obj, "spec", "suspend") == true:
		queued := strMap(obj, "metadata", "labels")["kueue.x-k8s.io/queue-name"] != ""
		text, tone = cond(queued, "Held by Kueue", "Suspended"), ToneNeutral
	case n64(obj, "status", "active") > 0:
		text, tone = "Running", ToneNeutral
	}
	r.cells[colStatus] = badgeCell(text, tone)
	total, done := max(n64(obj, "spec", "completions"), 1), n64(obj, "status", "succeeded")
	ink := inkPlain
	if done == total {
		ink = inkGood
	} else if done > 0 {
		ink = inkWarn
	}
	r.cells["completions"] = inked(fmt.Sprintf("%d/%d", done, total), ink).strong()
	d := ""
	if start := stamp(obj, "status", "startTime"); !start.IsZero() {
		end := stamp(obj, "status", "completionTime")
		if end.IsZero() {
			end = now
		}
		d = shortSpan(end.Sub(start))
	}
	r.cells["duration"] = plainCell(d)
}

var cronDays = map[string]string{"0": "Sunday", "1": "Monday", "2": "Tuesday", "3": "Wednesday", "4": "Thursday", "5": "Friday", "6": "Saturday",
	"SUN": "Sunday", "MON": "Monday", "TUE": "Tuesday", "WED": "Wednesday", "THU": "Thursday", "FRI": "Friday", "SAT": "Saturday"}

func cronNumber(s string, limit int) bool {
	n, err := strconv.Atoi(s)
	return err == nil && len(s) <= 2 && n >= 0 && n <= limit
}

func pad2(s string) string {
	if len(s) < 2 {
		return "0" + s
	}
	return s
}

// cronWords says the common schedules in words, and any other as written.
func cronWords(cron string) string {
	f := strings.Split(cron, " ")
	if len(f) != 5 {
		return cron
	}
	minute, hour, dow := f[0], f[1], f[4]
	weekly := f[2] == "*" && f[3] == "*"
	daily := weekly && dow == "*"
	step, stepped := strings.CutPrefix(minute, "*/")
	hstep, hstepped := strings.CutPrefix(hour, "*/")
	switch {
	case daily && minute == "*" && hour == "*":
		return "Every minute"
	case daily && stepped && hour == "*":
		return cond(step == "1", "Every minute", "Every "+step+" minutes")
	case daily && hour == "*" && cronNumber(minute, 59):
		return "Every hour at :" + pad2(minute)
	case daily && minute == "0" && hstepped:
		return cond(hstep == "1", "Every hour", "Every "+hstep+" hours")
	case daily && minute == "0" && hour == "0":
		return "Daily at midnight"
	case !weekly || !cronNumber(minute, 59) || !cronNumber(hour, 23):
		return cron
	}
	at := hour + ":" + pad2(minute)
	day := cronDays[strings.ToUpper(dow)]
	switch {
	case dow == "*":
		return "Daily at " + at
	case dow == "1-5" || dow == "MON-FRI":
		return "Weekdays at " + at
	case day != "":
		return "Weekly on " + day + " at " + at
	}
	return cron
}

func cronJobCells(obj map[string]any, r *Row, now time.Time) {
	cron := str(obj, "spec", "schedule")
	l := plainCell(cron).inMono()
	if w := cronWords(cron); w != cron {
		l.sub, l.below = w, true
	}
	if tz := str(obj, "spec", "timeZone"); tz != "" {
		l.tip = "Time zone " + tz
	}
	r.cells["schedule"] = l
	active, _ := dig(obj, "status", "active").([]any)
	switch {
	case dig(obj, "spec", "suspend") == true:
		r.cells[colStatus] = badgeCell("Suspended", ToneNeutral)
	case len(active) > 0:
		r.cells[colStatus] = badgeCell(fmt.Sprintf("Active (%d)", len(active)), ToneNeutral)
	default:
		r.cells[colStatus] = badgeCell("Enabled", ToneNeutral)
	}
	last := stamp(obj, "status", "lastScheduleTime")
	r.cells["lastRun"] = plainCell("Never")
	if !last.IsZero() {
		r.cells["lastRun"] = plainCell(Age(last, now))
	}
}

// hpaBadge is how an HPA is doing, from its own conditions.
func hpaBadge(obj map[string]any) (string, Tone) {
	conds := map[string]map[string]any{}
	for _, cd := range list(obj, "status", "conditions") {
		conds[str(cd, "type")] = cd
	}
	says := func(typ, word string) bool {
		return strings.Contains(strings.ToLower(str(conds[typ], "reason")+" "+str(conds[typ], "message")), word)
	}
	current, desired := n64(obj, "status", "currentReplicas"), n64(obj, "status", "desiredReplicas")
	lo, hi := int64(1), n64(obj, "spec", "maxReplicas")
	if dig(obj, "spec", "minReplicas") != nil {
		lo = n64(obj, "spec", "minReplicas")
	}
	inactive := str(conds["ScalingActive"], "status") == "False"
	off := inactive && (says("ScalingActive", "scalingdisabled") || says("ScalingActive", "scaling is disabled"))
	switch {
	case str(conds["AbleToScale"], "status") == "False":
		return "Unable to scale", ToneUnhealthy
	case inactive && !off:
		return "Metrics unavailable", ToneUnhealthy
	case str(conds["ScaledToZero"], "status") == "True" && lo == 0 && desired == 0:
		return "Scaled to zero", ToneNeutral
	case off:
		return "Disabled", ToneNeutral
	case hi > 0 && lo == hi && current == desired && desired == hi:
		return "Pinned", ToneNeutral
	case str(conds["ScalingLimited"], "status") == "True" && (says("ScalingLimited", "toomany") || says("ScalingLimited", "maximum")):
		return "Maxed", ToneDegraded
	case current < desired:
		return "Scaling Up", ToneDegraded
	case current > desired:
		return "Scaling Down", ToneDegraded
	}
	return "Stable", ToneHealthy
}

func hpaCells(obj map[string]any, r *Row) {
	target := ""
	if ref := str(obj, "spec", "scaleTargetRef", "name"); ref != "" {
		target = str(obj, "spec", "scaleTargetRef", "kind") + "/" + ref
	}
	r.cells["target"] = plainCell(target)
	lo := firstNonEmpty(val(obj, "spec", "minReplicas"), "1")
	rep := numCell(n64(obj, "status", "currentReplicas")).withSub("(" + lo + "-" + firstNonEmpty(val(obj, "spec", "maxReplicas"), "0") + ")").strong()
	rep.ink = inkStrong
	r.cells["replicas"] = rep
	custom := 0
	util := map[string]string{}
	for _, m := range list(obj, "status", "currentMetrics") {
		if str(m, "type") != "Resource" {
			custom++
		} else if v := val(m, "resource", "current", "averageUtilization"); v != "" {
			util[str(m, "resource", "name")] = v
		}
	}
	var parts []string
	if v := util["cpu"]; v != "" {
		parts = append(parts, "CPU: "+v+"%")
	}
	if v := util["memory"]; v != "" {
		parts = append(parts, "Mem: "+v+"%")
	}
	if custom > 0 {
		parts = append(parts, fmt.Sprintf("+%d custom", custom))
	}
	r.cells["metrics"] = plainCell(strings.Join(parts, ", "))
	text, tone := hpaBadge(obj)
	r.cells[colStatus] = badgeCell(text, tone)
}

func pdbCells(obj map[string]any, r *Row) {
	known := dig(obj, "status", "disruptionsAllowed") != nil
	allowed := n64(obj, "status", "disruptionsAllowed")
	current, desired, expected := n64(obj, "status", "currentHealthy"), n64(obj, "status", "desiredHealthy"), n64(obj, "status", "expectedPods")
	st := badgeCell("Unknown", ToneNeutral)
	switch {
	case current < desired:
		st = badgeCell("Unhealthy", ToneUnhealthy)
	case known && allowed == 0 && expected > 0:
		st = badgeCell("Blocked", ToneDegraded)
	case allowed > 0:
		st = badgeCell("OK", ToneHealthy)
	}
	r.cells[colStatus] = st
	budget := ""
	if v := val(obj, "spec", "minAvailable"); v != "" {
		budget = "min: " + v
	} else if v := val(obj, "spec", "maxUnavailable"); v != "" {
		budget = "max unavail: " + v
	}
	r.cells["budget"] = plainCell(budget)
	r.cells["healthy"] = plainCell(fmt.Sprintf("%d/%d", current, expected))
	al := numCell(allowed).strong()
	al.ink = cond(allowed > 0, inkGood, inkBad)
	r.cells["allowed"] = al
}

// --- Access ---

func bindingCells(obj map[string]any, r *Row) {
	role := plainCell(str(obj, "roleRef", "name"))
	if role.filter != "" {
		role.prefix = cond(str(obj, "roleRef", "kind") == "ClusterRole", "CR", "R")
	}
	r.cells["role"] = role
	var short, full []string
	for _, s := range list(obj, "subjects") {
		kind, name := str(s, "kind"), str(s, "name")
		short = append(short, map[string]string{"ServiceAccount": "sa:", "Group": "grp:"}[kind]+name)
		full = append(full, kind+":"+name)
	}
	text := strings.Join(short[:min(len(short), 2)], ", ")
	if len(short) > 2 {
		text += fmt.Sprintf(" +%d", len(short)-2)
	}
	r.cells["subjects"] = plainCell(firstNonEmpty(text, "0")).tipped(strings.Join(full, "\n"))
}

func webhookCells(obj map[string]any, r *Row) {
	hooks := list(obj, "webhooks")
	r.cells["webhooks"] = numCell(int64(len(hooks)))
	r.cells["failurePolicy"] = plainCell("Ignore")
	if slices.ContainsFunc(hooks, func(w map[string]any) bool { return str(w, "failurePolicy") == "Fail" }) {
		r.cells["failurePolicy"] = badgeCell("Fail", ToneUnhealthy)
	}
	target := ""
	if len(hooks) > 0 {
		if svc := str(hooks[0], "clientConfig", "service", "name"); svc != "" {
			target = str(hooks[0], "clientConfig", "service", "namespace") + "/" + svc
		} else {
			target = str(hooks[0], "clientConfig", "url")
		}
	}
	tc := plainCell(target).tipped(target)
	if len(hooks) > 1 {
		tc.sub = fmt.Sprintf("+%d", len(hooks)-1)
	}
	r.cells["target"] = tc
}

// --- Events and the rest ---

func eventCells(obj map[string]any, r *Row, now time.Time) {
	typ := firstNonEmpty(str(obj, "type"), "Normal")
	warning := typ == "Warning"
	r.cells["type"] = cond(warning, badgeCell(typ, ToneDegraded), hueBadge(typ, "blue"))
	reason := plainCell(str(obj, "reason")).strong()
	if warning {
		reason.ink = inkWarn
	}
	r.cells["reason"] = reason
	msg := firstNonEmpty(str(obj, "message"), str(obj, "note"))
	r.cells["message"] = plainCell(msg).tipped(msg)
	about, _ := obj["involvedObject"].(map[string]any)
	if about == nil {
		about, _ = obj["regarding"].(map[string]any)
	}
	ob := plainCell("")
	if name := str(about, "name"); name != "" {
		ob = plainCell(str(about, "kind") + "/" + name).tipped(str(about, "kind") + ": " + strings.TrimPrefix(str(about, "namespace")+"/"+name, "/"))
	}
	r.cells["object"] = ob
	n := numCell(max(n64(obj, "count"), n64(obj, "series", "count"), 1))
	if n.num > 1 {
		n.ink, n.bold = inkWarn, true
	}
	r.cells["count"] = n
	last := r.Created
	for _, path := range [][]string{{"eventTime"}, {"lastTimestamp"}, {"series", "lastObservedTime"}} {
		if t := stamp(obj, path...); !t.IsZero() {
			last = t
		}
	}
	r.cells["lastSeen"] = plainCell(Age(last, now)).sortNum(float64(last.Unix()))
	r.order = -float64(last.Unix())
}

func crdCells(obj map[string]any, r *Row) {
	r.cells["kind"] = plainCell(str(obj, "spec", "names", "kind"))
	r.cells["scope"] = plainCell(str(obj, "spec", "scope"))
	var served []string
	for _, v := range list(obj, "spec", "versions") {
		if v["served"] == true {
			served = append(served, str(v, "name"))
		}
	}
	r.cells["versions"] = plainCell(strings.Join(served, ", "))
	conds := map[string]map[string]any{}
	for _, cd := range list(obj, "status", "conditions") {
		conds[str(cd, "type")] = cd
	}
	failed := func(typ, word string) (listCell, bool) {
		cd := conds[typ]
		return badgeCell(firstNonEmpty(str(cd, "reason"), word), ToneUnhealthy).tipped(str(cd, "message")), str(cd, "status") == "False"
	}
	st := badgeCell("Unknown", ToneNeutral)
	if str(conds["Established"], "status") == "True" {
		st = badgeCell("Established", ToneHealthy)
	}
	if bad, ok := failed("Established", "Not established"); ok {
		st = bad
	}
	if bad, ok := failed("NamesAccepted", "Names not accepted"); ok {
		st = bad
	}
	if str(obj, "metadata", "deletionTimestamp") != "" || str(conds["Terminating"], "status") == "True" {
		st = badgeCell("Terminating", ToneDegraded).tipped(str(conds["Terminating"], "message"))
	}
	r.cells[colStatus] = st
}

var phaseTones = map[string]Tone{
	"Running": ToneHealthy, "Active": ToneHealthy, "Succeeded": ToneHealthy, "Ready": ToneHealthy, "Healthy": ToneHealthy,
	"Available": ToneHealthy, "Bound": ToneHealthy, "Complete": ToneHealthy, "Completed": ToneHealthy,
	"Pending": ToneDegraded, "Progressing": ToneDegraded, "Unknown": ToneDegraded, "Terminating": ToneDegraded,
	"Waiting": ToneDegraded, "Provisioning": ToneDegraded, "Reconciling": ToneDegraded,
	"Failed": ToneUnhealthy, "Error": ToneUnhealthy, "CrashLoopBackOff": ToneUnhealthy, "ImagePullBackOff": ToneUnhealthy,
	"ErrImagePull": ToneUnhealthy, "Lost": ToneUnhealthy, "Rejected": ToneUnhealthy,
}

// genericStatus reads a status from an object Radar knows nothing about. It
// claims good or bad only for phases and conditions whose meaning is a
// convention; anything else is text without a color.
func genericStatus(obj map[string]any) listCell {
	phase := strings.TrimSpace(str(obj, "status", "phase"))
	if tone, ok := phaseTones[phase]; ok {
		tip := ""
		if tone != ToneHealthy {
			tip = firstNonEmpty(str(obj, "status", "message"), str(obj, "status", "reason"))
		}
		return badgeCell(phase, tone).tipped(tip)
	}
	conds := list(obj, "status", "conditions")
	read := func(cd map[string]any, known bool) listCell {
		typ := str(cd, "type")
		switch str(cd, "status") {
		case "True":
			return badgeCell(typ, cond(known, ToneHealthy, ToneNeutral))
		case "False":
			return badgeCell(firstNonEmpty(str(cd, "reason"), "Not "+typ), cond(known, ToneUnhealthy, ToneNeutral)).tipped(str(cd, "message"))
		}
		return badgeCell(firstNonEmpty(str(cd, "reason"), typ), ToneNeutral).tipped(str(cd, "message"))
	}
	for _, typ := range []string{"Ready", "Available", "Healthy", "Health", "Synced"} {
		for _, cd := range conds {
			if str(cd, "type") == typ {
				return read(cd, true)
			}
		}
	}
	for _, typ := range []string{"Degraded", "Warning", "ScalingLimited"} {
		for _, cd := range conds {
			if str(cd, "type") == typ && str(cd, "status") == "True" {
				return badgeCell(typ, ToneDegraded).tipped(firstNonEmpty(str(cd, "message"), str(cd, "reason")))
			}
		}
	}
	if want := n64(obj, "status", "replicas"); want > 0 {
		ready := n64(obj, "status", "readyReplicas")
		if dig(obj, "status", "readyReplicas") == nil {
			ready = n64(obj, "status", "availableReplicas")
		}
		return badgeCell(fmt.Sprintf("%d/%d Ready", ready, want), cond(ready >= want, ToneHealthy, cond(ready > 0, ToneDegraded, ToneUnhealthy)))
	}
	for _, cd := range conds {
		if str(cd, "type") != "" {
			return read(cd, false)
		}
	}
	for _, k := range []string{"state", "status"} {
		if s, _ := dig(obj, "status", k).(string); strings.TrimSpace(s) != "" {
			return badgeCell(strings.TrimSpace(s), ToneNeutral)
		}
	}
	if phase != "" {
		return badgeCell(phase, ToneNeutral)
	}
	return plainCell("")
}

func leaseCells(obj map[string]any, r *Row, now time.Time) {
	r.cells["holder"] = plainCell(str(obj, "spec", "holderIdentity"))
	at := stamp(obj, "spec", "renewTime")
	if at.IsZero() {
		r.cells["renewTime"] = plainCell("")
		return
	}
	limit := time.Duration(n64(obj, "spec", "leaseDurationSeconds")) * time.Second
	stale := limit > 0 && now.Sub(at) > limit
	r.cells["renewTime"] = inked(shortSpan(now.Sub(at))+" ago", cond(stale, inkBad, inkGood)).tipped(at.Local().Format("2006-01-02 15:04:05"))
}

// fillCells reads everything the list shows about one object.
func fillCells(item KindItem, obj map[string]any, r *Row, now time.Time) {
	key := listKey(item)
	switch key {
	case "/pods":
		podCells(obj, r, now)
	case "apps/deployments", "apps/statefulsets", "apps/daemonsets":
		workloadCells(strings.TrimPrefix(key, "apps/"), obj, r)
	case "apps/replicasets":
		replicaSetCells(obj, r)
	case "/services":
		serviceCells(obj, r)
	case "discovery.k8s.io/endpointslices":
		endpointSliceCells(obj, r)
	case "networking.k8s.io/ingresses":
		ingressCells(obj, r)
	case "networking.k8s.io/networkpolicies":
		networkPolicyCells(obj, r)
	case "/nodes":
		nodeCells(obj, r, now)
	case "/configmaps":
		configMapCells(obj, r)
	case "/secrets":
		secretCells(obj, r)
	case "/persistentvolumeclaims":
		pvcCells(obj, r)
	case "/persistentvolumes":
		pvCells(obj, r)
	case "storage.k8s.io/storageclasses":
		storageClassCells(obj, r)
	case "batch/jobs":
		jobCells(obj, r, now)
	case "batch/cronjobs":
		cronJobCells(obj, r, now)
	case "autoscaling/horizontalpodautoscalers":
		hpaCells(obj, r)
	case "policy/poddisruptionbudgets":
		pdbCells(obj, r)
	case "/serviceaccounts":
		r.cells["automount"] = yesNoCell(obj["automountServiceAccountToken"] != false, inkWarn, inkGood)
		secrets, _ := obj["secrets"].([]any)
		r.cells["secrets"] = numCell(int64(len(secrets)))
	case "rbac.authorization.k8s.io/roles", "rbac.authorization.k8s.io/clusterroles":
		rules, _ := obj["rules"].([]any)
		r.cells["rules"] = numCell(int64(len(rules)))
	case "rbac.authorization.k8s.io/rolebindings", "rbac.authorization.k8s.io/clusterrolebindings":
		bindingCells(obj, r)
	case "networking.k8s.io/ingressclasses":
		r.cells["controller"] = plainCell(str(obj, "spec", "controller"))
		r.cells["default"] = yesNoCell(strMap(obj, "metadata", "annotations")["ingressclass.kubernetes.io/is-default-class"] == "true", inkGood, inkDim)
	case "coordination.k8s.io/leases":
		leaseCells(obj, r, now)
	case "scheduling.k8s.io/priorityclasses":
		r.cells["value"] = numCell(n64(obj, "value"))
		r.cells["globalDefault"] = yesNoCell(obj["globalDefault"] == true, inkGood, inkDim)
		r.cells["preemptionPolicy"] = plainCell(firstNonEmpty(str(obj, "preemptionPolicy"), "PreemptLowerPriority"))
		r.cells["description"] = plainCell(str(obj, "description")).tipped(str(obj, "description"))
	case "node.k8s.io/runtimeclasses":
		r.cells["handler"] = plainCell(str(obj, "handler"))
	case "admissionregistration.k8s.io/mutatingwebhookconfigurations", "admissionregistration.k8s.io/validatingwebhookconfigurations":
		webhookCells(obj, r)
	case "/events":
		eventCells(obj, r, now)
	case "apiextensions.k8s.io/customresourcedefinitions":
		crdCells(obj, r)
	default:
		if v, _ := viewOf(item, obj); v.cells != nil {
			v.cells(obj, r, now)
			return
		}
		r.cells[colStatus] = genericStatus(obj)
	}
}
