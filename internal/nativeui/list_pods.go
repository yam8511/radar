package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/accelerators"
	"github.com/skyhook-io/radar/pkg/health"

	corev1 "k8s.io/api/core/v1"
)

// podSquare is one container in the Containers column.
type podSquare struct {
	name, state string // ready, running, starting, waiting, completed, terminated, unknown
	init        bool
	restarts    int32
	tip         string
}

func squareState(cs corev1.ContainerStatus) string {
	switch {
	case cs.State.Running != nil:
		return cond(cs.Ready, "ready", "running")
	case cs.State.Terminated != nil:
		return cond(cs.State.Terminated.ExitCode == 0, "completed", "terminated")
	case cs.State.Waiting != nil:
		r := cs.State.Waiting.Reason
		return cond(r == "PodInitializing" || r == "ContainerCreating", "starting", "waiting")
	}
	return "unknown"
}

var squareLabels = map[string]string{
	"ready": "Running", "completed": "Completed", "running": "Running (not ready)", "starting": "Waiting",
	"waiting": "Waiting", "terminated": "Terminated", "unknown": "Unknown",
}

func squareOf(cs corev1.ContainerStatus, init bool, now time.Time) podSquare {
	s := podSquare{name: cs.Name, state: squareState(cs), init: init, restarts: cs.RestartCount}
	label := squareLabels[s.state]
	lines := []string{cond(init, "init · ", "") + cs.Name + " · " + label}
	reason, message := "", ""
	var facts []string
	switch {
	case cs.State.Waiting != nil:
		reason, message = cs.State.Waiting.Reason, cs.State.Waiting.Message
	case cs.State.Terminated != nil:
		t := cs.State.Terminated
		reason, message = t.Reason, t.Message
		facts = append(facts, fmt.Sprintf("exit %d", t.ExitCode))
		if d := t.FinishedAt.Sub(t.StartedAt.Time); !t.StartedAt.IsZero() && d > 0 {
			facts = append(facts, "ran "+longSpan(d))
		}
	case cs.State.Running != nil:
		if at := cs.State.Running.StartedAt; !at.IsZero() {
			facts = append(facts, "up "+shortSpan(now.Sub(at.Time)))
		}
	}
	if reason != "" && reason != label {
		lines = append(lines, reason)
	}
	if message != "" {
		if r := []rune(message); len(r) > 120 {
			message = string(r[:120]) + "..."
		}
		lines = append(lines, message)
	}
	if len(facts) > 0 {
		lines = append(lines, strings.Join(facts, " · "))
	}
	if cs.RestartCount > 0 {
		l := plural(int(cs.RestartCount), "restart", "restarts")
		if t := cs.LastTerminationState.Terminated; t != nil {
			if !t.FinishedAt.IsZero() {
				l += " · last " + shortSpan(now.Sub(t.FinishedAt.Time)) + " ago"
			}
			if t.Reason != "" {
				l += "\n" + t.Reason
				if t.ExitCode != 0 {
					l += fmt.Sprintf(" (exit %d)", t.ExitCode)
				}
			}
		}
		lines = append(lines, l)
	}
	s.tip = strings.Join(lines, "\n")
	return s
}

func podSquares(p *corev1.Pod, now time.Time) []podSquare {
	var out []podSquare
	for _, cs := range p.Status.InitContainerStatuses {
		out = append(out, squareOf(cs, true, now))
	}
	for _, cs := range p.Status.ContainerStatuses {
		out = append(out, squareOf(cs, false, now))
	}
	if len(p.Status.ContainerStatuses) == 0 {
		for _, ct := range p.Spec.Containers {
			out = append(out, podSquare{name: ct.Name, state: "unknown", tip: ct.Name + " · Unknown"})
		}
	}
	return out
}

var fatalWaiting = map[string]bool{
	"CrashLoopBackOff": true, "ImagePullBackOff": true, "ErrImagePull": true, "InvalidImageName": true,
	"ImageInspectError": true, "CreateContainerConfigError": true, "CreateContainerError": true, "RunContainerError": true,
}

func containerSettled(cs corev1.ContainerStatus) bool {
	return cs.Ready || (cs.State.Terminated != nil && cs.State.Terminated.ExitCode == 0)
}

func ownedByJob(p *corev1.Pod) bool {
	for _, r := range p.OwnerReferences {
		if r.Kind == "Job" && strings.HasPrefix(r.APIVersion, "batch/") {
			return true
		}
	}
	return false
}

// podBadge is the pod's status: the worst thing to say about it, before its
// phase.
func podBadge(p *corev1.Pod, now time.Time) (string, Tone) {
	phase := p.Status.Phase
	if phase != corev1.PodSucceeded {
		for _, cs := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
			if cs.State.Waiting != nil && fatalWaiting[cs.State.Waiting.Reason] {
				return cs.State.Waiting.Reason, ToneUnhealthy
			}
			if cs.State.Terminated != nil && cs.State.Terminated.Reason == "OOMKilled" {
				return "OOMKilled", ToneUnhealthy
			}
		}
	}
	if phase == corev1.PodFailed {
		return "Failed", ToneUnhealthy
	}
	_, gateBlocked := health.PodReadinessGateFailure(p, now)
	if gateBlocked && health.PodHasActiveOOMKilled(p, now) {
		return "OOMKilled", ToneUnhealthy
	}
	crashed := false
	var restarts int32
	if phase != corev1.PodSucceeded && phase != corev1.PodUnknown {
		for _, cs := range health.ActiveCrashLoopContainerStatuses(p, now) {
			if !health.IsCrashLoopContainerServing(p, cs) {
				return "CrashLoopBackOff", ToneUnhealthy
			}
			crashed = true
			restarts += cs.RestartCount
		}
	}
	if p.DeletionTimestamp != nil {
		return "Terminating", cond(health.IsStuckTerminating(p, now), ToneDegraded, ToneNeutral)
	}
	unsettled, ready := 0, 0
	for _, cs := range p.Status.ContainerStatuses {
		if !containerSettled(cs) {
			unsettled++
		}
		if cs.Ready {
			ready++
		}
	}
	if crashed && unsettled == 0 {
		return fmt.Sprintf("Restarted (%d)", restarts), ToneDegraded
	}
	switch phase {
	case corev1.PodRunning:
		switch {
		case gateBlocked:
			return "Readiness gate blocked", ToneDegraded
		case unsettled > 0:
			return fmt.Sprintf("Running (%d/%d)", ready, len(p.Status.ContainerStatuses)), ToneDegraded
		case ownedByJob(p):
			return "Running", ToneNeutral
		}
		return "Running", ToneHealthy
	case corev1.PodSucceeded:
		return "Completed", ToneNeutral
	case corev1.PodPending:
		switch {
		case health.PodHasSchedulingGates(p):
			return "Scheduling gated", ToneNeutral
		case health.IsPodUnschedulable(p):
			return "Unschedulable", ToneDegraded
		case now.Sub(p.CreationTimestamp.Time) >= 5*time.Minute:
			return "Pending", ToneDegraded
		}
		return "Pending", ToneNeutral
	case "":
		return "Unknown", ToneNeutral
	}
	return string(phase), ToneNeutral
}

// podProblems are the things wrong with a pod, as the list's warning sign and
// its Problems menu read them.
func podProblems(p *corev1.Pod, now time.Time) []string {
	var out []string
	add := func(s string) { out = append(out, s) }
	evicted := p.Status.Reason == "Evicted"
	switch {
	case p.Status.Phase == corev1.PodFailed && !evicted:
		add("Failed")
	case p.Status.Phase == corev1.PodUnknown:
		add("Unknown")
	}
	for _, cs := range p.Status.InitContainerStatuses {
		if w := cs.State.Waiting; w != nil && w.Reason != "" && w.Reason != "PodInitializing" {
			add("Init: " + w.Reason)
		}
		if t := cs.State.Terminated; t != nil && t.ExitCode != 0 {
			add(fmt.Sprintf("Init: Exit Code %d", t.ExitCode))
		}
	}
	creating := false
	for _, cs := range p.Status.ContainerStatuses {
		if w := cs.State.Waiting; w != nil {
			switch w.Reason {
			case "", "PodInitializing":
			case "ContainerCreating":
				creating = true
			case "CreateContainerConfigError":
				add("Config Error")
			case "ContainerCannotRun":
				add("Cannot Run")
			default:
				add(w.Reason)
			}
		}
		if t := cs.State.Terminated; t != nil {
			if t.Reason == "OOMKilled" {
				add("OOMKilled")
			} else if t.ExitCode != 0 {
				add(fmt.Sprintf("Exit Code %d", t.ExitCode))
			}
		}
		if cs.RestartCount > 5 {
			add(fmt.Sprintf("%d restarts", cs.RestartCount))
		}
		if t := cs.LastTerminationState.Terminated; t != nil {
			if m := strings.ToLower(t.Message); strings.Contains(m, "failed to mount") || strings.Contains(m, "failedattachvolume") {
				add("Volume Mount Failed")
			}
		}
	}
	if _, blocked := health.PodReadinessGateFailure(p, now); blocked {
		add("Readiness Gate Blocked")
	}
	unscheduled, sandbox := false, false
	for _, cd := range p.Status.Conditions {
		if cd.Status != corev1.ConditionFalse {
			continue
		}
		m := strings.ToLower(cd.Message)
		switch cd.Type {
		case corev1.PodScheduled:
			unscheduled = true
			if cd.Reason == "Unschedulable" {
				add("Unschedulable")
			}
		case corev1.ContainersReady:
			if strings.Contains(m, "readiness") {
				add("Readiness Probe Failing")
			} else if strings.Contains(m, "liveness") {
				add("Liveness Probe Failing")
			}
		case corev1.PodReadyToStartContainers:
			// The sandbox of a finished pod is gone, which is no fault.
			if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
				continue
			}
			if strings.Contains(m, "failed to assign an ip") {
				add("IP Allocation Failed")
			} else if strings.Contains(m, "pod sandbox") {
				add("Sandbox Startup Stalled")
				sandbox = true
			}
		}
	}
	if !sandbox && p.Status.Phase == corev1.PodPending && p.Spec.NodeName != "" && !unscheduled && creating &&
		p.Status.PodIP == "" && !p.CreationTimestamp.IsZero() && now.Sub(p.CreationTimestamp.Time) > 10*time.Minute {
		add("Sandbox Startup Stalled")
	}
	if p.Status.Phase == corev1.PodFailed && evicted {
		add("Evicted")
	}
	if health.IsStuckTerminating(p, now) {
		add("Stuck Terminating")
	}
	unsettled := slices.ContainsFunc(p.Status.ContainerStatuses, func(cs corev1.ContainerStatus) bool { return !containerSettled(cs) })
	explained := slices.ContainsFunc(out, func(m string) bool {
		return strings.Contains(m, "Probe") || strings.Contains(m, "CrashLoop") || strings.Contains(m, "OOM")
	})
	if p.Status.Phase == corev1.PodRunning && unsettled && !explained {
		add("Not Ready")
	}
	return out
}

var podProblemMenu = []string{"Failing", "Degraded", "CrashLoopBackOff", "ImagePullBackOff", "OOMKilled", "Unschedulable",
	"Not Ready", "High Restarts", "Init Failed", "Exit Code Error", "Failed", "Other"}

// podCategories are the entries of the Problems menu a pod belongs under.
// Failing and Degraded read the pod's health as the Home page counts it.
func podCategories(p *corev1.Pod, problems []string, restarts int64, now time.Time) []string {
	some := func(f func(string) bool) bool { return slices.ContainsFunc(problems, f) }
	has := func(sub string) bool { return some(func(m string) bool { return strings.Contains(m, sub) }) }
	begins := func(pre string) bool { return some(func(m string) bool { return strings.HasPrefix(m, pre) }) }
	is := func(m string) bool { return slices.Contains(problems, m) }
	level := health.Pod(p, now).Level
	named := []string{"CrashLoopBackOff", "ImagePull", "OOMKilled", "Unschedulable", "Not Ready", "Probe", "Readiness Gate",
		"Init:", "Exit Code", "Failed", "Unknown"}
	tests := map[string]bool{
		"Failing":          level == health.LevelUnhealthy,
		"Degraded":         level == health.LevelDegraded || level == health.LevelUnknown,
		"CrashLoopBackOff": is("CrashLoopBackOff"),
		"ImagePullBackOff": some(func(m string) bool { return strings.Contains(m, "ImagePull") && !strings.HasPrefix(m, "Init:") }),
		"OOMKilled":        is("OOMKilled"),
		"Unschedulable":    is("Unschedulable"),
		"Not Ready":        is("Not Ready") || has("Probe") || has("Readiness Gate"),
		"High Restarts":    restarts > 5,
		"Init Failed":      begins("Init:"),
		"Exit Code Error":  begins("Exit Code"),
		"Failed":           is("Failed") || is("Unknown"),
		"Other": some(func(m string) bool {
			return !strings.HasSuffix(m, " restarts") && !slices.ContainsFunc(named, func(k string) bool { return strings.Contains(m, k) })
		}),
	}
	var out []string
	for _, c := range podProblemMenu {
		if tests[c] {
			out = append(out, c)
		}
	}
	return out
}

func podCells(obj map[string]any, r *Row, now time.Time) {
	p := typed[corev1.Pod](obj)
	if p == nil {
		return
	}
	r.squares = podSquares(p, now)
	ready, restarts := 0, int64(0)
	for _, cs := range p.Status.ContainerStatuses {
		restarts += int64(cs.RestartCount)
		if cs.Ready {
			ready++
		}
	}
	r.cells["containers"] = listCell{}.sortNum(float64(ready) / float64(max(len(p.Status.ContainerStatuses), 1)))
	text, tone := podBadge(p, now)
	problems := podProblems(p, now)
	st := badgeCell(text, tone)
	if len(problems) > 1 {
		st.warn, st.warnIn = problems, inkBad
	}
	r.cells[colStatus] = st
	rc := numCell(restarts)
	switch {
	case restarts > 5:
		rc.ink, rc.bold = inkBad, true
	case restarts > 0:
		rc.ink = inkWarn
	}
	r.cells["restarts"] = rc
	r.cells["podIP"] = plainCell(p.Status.PodIP).inMono()
	r.cells["node"] = plainCell(p.Spec.NodeName)
	r.cells["gpu"] = podGPU(p)
	r.problems = podCategories(p, problems, restarts, now)
	if rs := p.Spec.Resources; rs != nil {
		_, r.podBudget[0] = rs.Requests[corev1.ResourceCPU]
		_, r.podBudget[1] = rs.Limits[corev1.ResourceCPU]
		_, r.podBudget[2] = rs.Requests[corev1.ResourceMemory]
		_, r.podBudget[3] = rs.Limits[corev1.ResourceMemory]
	}
	if p.Status.Phase == corev1.PodSucceeded {
		r.rank = 1
	}
}

func gpuCountCell(count int64, shared string) listCell {
	switch {
	case count > 0 && shared != "":
		return numCell(count).withSub("+ " + shared).inMono()
	case count > 0:
		return numCell(count).inMono()
	case shared != "":
		return plainCell(shared).sortNum(0.5)
	}
	return listCell{text: "-", ink: inkDim, byNum: true}
}

// gpuAmounts splits what a resource list holds of GPUs into whole devices and
// MIG slices, which add up, and shared ones, which do not.
func gpuAmounts(rl corev1.ResourceList) (whole int64, shared []string) {
	for k, q := range rl {
		key := string(k)
		n := q.Value()
		sliced := strings.HasSuffix(key, ".shared")
		if n <= 0 || !(sliced && strings.HasPrefix(key, "nvidia.com/") || accelerators.IsGPUCountKey(key)) {
			continue
		}
		switch {
		case !sliced && key != "nvidia.com/vgpu":
			whole += n
		case strings.HasPrefix(key, "nvidia.com/mig-"):
			shared = append(shared, "Shared MIG")
		case key == "nvidia.com/vgpu":
			shared = append(shared, "vGPU")
		default:
			shared = append(shared, "Shared")
		}
	}
	return whole, shared
}

func sharedGPULabel(kinds []string) string {
	slices.Sort(kinds)
	kinds = slices.Compact(kinds)
	switch len(kinds) {
	case 0:
		return ""
	case 1:
		return kinds[0]
	}
	return "Shared"
}

func podGPU(p *corev1.Pod) listCell {
	var regular, init int64
	var shared []string
	ask := func(ct corev1.Container) int64 {
		rl := corev1.ResourceList{}
		for k, q := range ct.Resources.Limits {
			rl[k] = q
		}
		for k, q := range ct.Resources.Requests {
			rl[k] = q
		}
		n, sh := gpuAmounts(rl)
		shared = append(shared, sh...)
		return n
	}
	for _, ct := range p.Spec.Containers {
		regular += ask(ct)
	}
	for _, ct := range p.Spec.InitContainers {
		init = max(init, ask(ct))
	}
	return gpuCountCell(max(regular, init), sharedGPULabel(shared))
}
