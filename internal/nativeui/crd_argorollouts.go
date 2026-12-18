package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sjson "k8s.io/apimachinery/pkg/util/json"

	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/rollouts"
)

var argoRolloutKinds = map[string]kindView{
	"argoproj.io/rollouts":                 {status: argoRolloutStatus, cells: argoRolloutCells, sections: argoRolloutSections, ownConditions: true, live: argoRolloutLoaded},
	"argoproj.io/analysisruns":             {status: argoAnalysisStatus, cells: argoAnalysisRunCells, sections: argoAnalysisRunSections},
	"argoproj.io/analysistemplates":        {cells: argoAnalysisTemplateCells, sections: argoAnalysisTemplateSections},
	"argoproj.io/clusteranalysistemplates": {cells: argoAnalysisTemplateCells, sections: argoAnalysisTemplateSections},
	"argoproj.io/experiments":              {status: argoAnalysisStatus, cells: argoExperimentCells, sections: argoExperimentSections},
}

// argoRolloutActivity reads the numbers as integers first: the shared rule does
// not see the floats encoding/json makes of them.
func argoRolloutActivity(obj map[string]any) health.WorkloadRolloutActivity {
	whole := map[string]any{}
	b, err := json.Marshal(obj)
	if err != nil || k8sjson.Unmarshal(b, &whole) != nil {
		return health.WorkloadRolloutActivity{Phase: health.RolloutIdle}
	}
	return health.WorkloadRollout(&unstructured.Unstructured{Object: whole})
}

// argoRolloutBadge is the update under way, with the Rollout's health in front
// when that is the worse of the two; label is empty when nothing is under way.
func argoRolloutBadge(obj map[string]any) (label, count string, tone Tone, act health.WorkloadRolloutActivity) {
	count, tone = workloadHealth("rollouts", obj, countsOf("rollouts", obj))
	act = argoRolloutActivity(obj)
	if !act.Active && act.Phase != health.RolloutStalled {
		return "", count, tone, act
	}
	at := activityTone(act)
	if tone > at && tone != ToneHealthy {
		return healthWord(count, tone) + " · " + act.Label, count, tone, act
	}
	return act.Label, count, at, act
}

func argoRolloutStatus(obj map[string]any) (string, Tone) {
	label, count, tone, _ := argoRolloutBadge(obj)
	return firstNonEmpty(label, count), tone
}

// argoRolloutStep is which canary step runs, counted from 1.
func argoRolloutStep(obj map[string]any) string {
	n := bkLen(obj, "spec", "strategy", "canary", "steps")
	at, ok := num(obj, "status", "currentStepIndex")
	if n == 0 || !ok {
		return ""
	}
	return fmt.Sprintf("%d/%d", min(max(at+1, 1), int64(n)), n)
}

func argoRolloutCells(obj map[string]any, r *Row, _ time.Time) {
	label, count, tone, act := argoRolloutBadge(obj)
	if label == "" {
		r.cells[colStatus] = badgeCell(healthWord(count, tone), tone).tipped(count)
	} else {
		r.cells[colStatus] = badgeCell(label, tone).tipped(strings.TrimPrefix(act.Detail+" · "+act.Label, " · "))
	}
	ready, desired := n64(obj, "status", "availableReplicas"), n64(obj, "spec", "replicas")
	r.cells["ready"] = inked(fmt.Sprintf("%d/%d", ready, desired), cond(ready == desired && ready != 0, inkGood, inkWarn)).strong().sortNum(ratioOf(ready, desired))
	strategy := "Unknown"
	if bkSet(obj, "spec", "strategy", "canary") {
		strategy = "Canary"
	} else if bkSet(obj, "spec", "strategy", "blueGreen") {
		strategy = "BlueGreen"
	}
	r.cells["strategy"] = plainCell(strategy)
	r.cells["step"] = plainCell(argoRolloutStep(obj))
	images := shortImages(obj)
	r.cells["images"] = plainCell(strings.Join(images, ", ")).tipped(strings.Join(images, "\n"))
}

// argoAnalysisTone is for what AnalysisRuns, Experiments and a Rollout's
// analyses all report as their phase.
func argoAnalysisTone(phase string) Tone {
	switch phase {
	case "Successful":
		return ToneHealthy
	case "Running", "Pending", "Progressing":
		return ToneDegraded
	case "Inconclusive":
		return ToneAlert
	case "Failed", "Error":
		return ToneUnhealthy
	}
	return ToneNeutral
}

func argoAnalysisStatus(obj map[string]any) (string, Tone) {
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	return phase, argoAnalysisTone(phase)
}

type argoAnalysisSlot struct{ label, name, phase, message string }

// argoAnalysisSlots are the analyses under way, in the order they run.
func argoAnalysisSlots(obj map[string]any) []argoAnalysisSlot {
	var out []argoAnalysisSlot
	for _, s := range [][3]string{
		{"Step analysis", "canary", "currentStepAnalysisRunStatus"},
		{"Background analysis", "canary", "currentBackgroundAnalysisRunStatus"},
		{"Pre-promotion analysis", "blueGreen", "prePromotionAnalysisRunStatus"},
		{"Post-promotion analysis", "blueGreen", "postPromotionAnalysisRunStatus"},
	} {
		run := bkMap(obj, "status", s[1], s[2])
		if name := str(run, "name"); name != "" {
			out = append(out, argoAnalysisSlot{s[0], name, str(run, "status"), str(run, "message")})
		}
	}
	return out
}

func argoRolloutAlerts(obj map[string]any, now time.Time) []Section {
	var out []Section
	seen := map[string]bool{}
	// An aborted Rollout is Degraded too, with the same message.
	add := func(tone Tone, text string) {
		if !seen[text] {
			seen[text] = true
			out = append(out, alertSection(tone, cond(tone == ToneUnhealthy, "Issue Detected", "Warning"), text))
		}
	}
	phase, message := str(obj, "status", "phase"), str(obj, "status", "message")
	aborted := dig(obj, "status", "abort") == true
	if aborted {
		add(ToneUnhealthy, firstNonEmpty(message, "Rollout was aborted"))
	}
	if phase == "Degraded" {
		add(ToneUnhealthy, firstNonEmpty(message, "Rollout is degraded"))
	}
	for _, c := range list(obj, "status", "conditions") {
		if str(c, "type") == "Progressing" && str(c, "status") == "False" && str(c, "reason") == "ProgressDeadlineExceeded" {
			add(ToneUnhealthy, firstNonEmpty(str(c, "message"), "Progress deadline exceeded"))
		}
	}
	if c := conditionOf(obj, "InvalidSpec"); str(c, "status") == "True" {
		add(ToneUnhealthy, firstNonEmpty(str(c, "message"), "Invalid rollout spec"))
	}
	if phase == "Paused" && !aborted {
		var reasons []string
		for _, pc := range list(obj, "status", "pauseConditions") {
			since := ""
			if at := stamp(pc, "startTime"); !at.IsZero() {
				since = " (for " + Age(at, now) + ")"
			}
			reasons = append(reasons, firstNonEmpty(str(pc, "reason"), "Unknown")+since)
		}
		add(ToneDegraded, "Rollout is paused"+cond(len(reasons) > 0, ": "+strings.Join(reasons, "; "), ""))
	}
	for _, run := range argoAnalysisSlots(obj) {
		if run.phase == "Inconclusive" || argoAnalysisTone(run.phase) == ToneUnhealthy {
			add(argoAnalysisTone(run.phase), fmt.Sprintf("%s %s (%s)%s", run.label, strings.ToLower(run.phase), run.name, cond(run.message != "", ": "+run.message, "")))
		}
	}
	return out
}

func argoRunRef(obj map[string]any, name string) Ref {
	return Ref{Kind: "AnalysisRun", Group: argoRolloutGroup, Namespace: str(obj, "metadata", "namespace"), Name: name}
}

func argoTemplateRef(obj, t map[string]any) Ref {
	if t["clusterScope"] == true {
		return Ref{Kind: "ClusterAnalysisTemplate", Group: argoRolloutGroup, Name: str(t, "templateName")}
	}
	return Ref{Kind: "AnalysisTemplate", Group: argoRolloutGroup, Namespace: str(obj, "metadata", "namespace"), Name: str(t, "templateName")}
}

func argoRolloutSections(obj map[string]any, now time.Time) []Section {
	phase := firstNonEmpty(str(obj, "status", "phase"), "Unknown")
	tone := ToneNeutral
	switch phase {
	case "Healthy":
		tone = ToneHealthy
	case "Paused", "Progressing":
		tone = ToneDegraded
	case "Degraded":
		tone = ToneUnhealthy
	}
	out := append(argoRolloutAlerts(obj, now),
		factSection("Status", toned("Phase", phase, tone),
			kv("Replicas", fmt.Sprintf("%d/%d", n64(obj, "status", "availableReplicas"), n64(obj, "spec", "replicas"))),
			kv("Updated", val(obj, "status", "updatedReplicas")), kv("Current Pod Hash", str(obj, "status", "currentPodHash")),
			kv("Stable RS", str(obj, "status", "stableRS")), kv("Message", str(obj, "status", "message"))),
		argoStrategySection(obj), argoTrafficSection(obj))

	if slots := argoAnalysisSlots(obj); len(slots) > 0 {
		g := &Grid{Columns: []string{"Analysis", "Phase", "Run"}, ToneCol: 1, Links: map[[2]int]Ref{}}
		for i, run := range slots {
			g.Rows = append(g.Rows, []string{run.label, firstNonEmpty(run.phase, "Unknown"), run.name})
			g.Tones = append(g.Tones, argoAnalysisTone(run.phase))
			g.Links[[2]int{i, 2}] = argoRunRef(obj, run.name)
		}
		out = append(out, Section{Title: "Analysis", Grid: g})
	}
	if bkSet(obj, "spec", "strategy", "canary") {
		out = append(out, argoCanarySteps(obj))
	} else if bkSet(obj, "spec", "strategy", "blueGreen") {
		out = append(out, argoBlueGreenSteps(obj))
	}
	out = append(out, bkPodTemplate("Pod Template", bkMap(obj, "spec", "template")))
	return append(out, bkConditions(list(obj, "status", "conditions"), argoConditionTone)...)
}

// argoConditionTone knows the two types that are good when False.
func argoConditionTone(c map[string]any) (Tone, bool) {
	on := str(c, "status") == "True"
	if !on && str(c, "status") != "False" {
		return ToneNeutral, false
	}
	switch str(c, "type") {
	case "Paused":
		return cond(on, ToneDegraded, ToneHealthy), true
	case "InvalidSpec":
		return cond(on, ToneUnhealthy, ToneHealthy), true
	}
	return ToneNeutral, false
}

func argoStrategySection(obj map[string]any) Section {
	if canary := bkMap(obj, "spec", "strategy", "canary"); canary != nil {
		weight := func(side string) string {
			return bkSuffixed(val(obj, "status", "canary", "weights", side, "weight"), "%")
		}
		return factSection("Strategy", kv("Strategy", "Canary"), kv("Current Step", argoRolloutStep(obj)),
			kv("Canary Weight", weight("canary")), kv("Stable Weight", weight("stable")),
			kv("Canary Service", str(canary, "canaryService")), kv("Stable Service", str(canary, "stableService")),
			refFact("Running Experiment", "Experiment", argoRolloutGroup, str(obj, "metadata", "namespace"), str(obj, "status", "canary", "currentExperiment")))
	}
	if bg := bkMap(obj, "spec", "strategy", "blueGreen"); bg != nil {
		checkpoint := dig(obj, "status", "blueGreen", "scaleUpPreviewCheckPoint") == true
		return factSection("Strategy", kv("Strategy", "Blue-Green"),
			kv("Active Service", str(bg, "activeService")), kv("Preview Service", str(bg, "previewService")),
			kv("Active Selector", str(obj, "status", "blueGreen", "activeSelector")), kv("Preview Selector", str(obj, "status", "blueGreen", "previewSelector")),
			kv("Auto Promote", val(bg, "autoPromotionEnabled")), kv("Auto Promote After", bkSuffixed(val(bg, "autoPromotionSeconds"), "s")),
			kv("Preview", cond(checkpoint, "Scaled up, awaiting promotion", "")))
	}
	return factSection("Strategy", kv("Strategy", "Unknown"))
}

func argoTrafficSection(obj map[string]any) Section {
	routing := bkMap(obj, "spec", "strategy", "canary", "trafficRouting")
	for _, p := range []struct{ key, name string }{{"istio", "Istio"}, {"nginx", "Nginx"}, {"alb", "ALB"}, {"smi", "SMI"}, {"traefik", "Traefik"}, {"ambassador", "Ambassador"}} {
		if routing[p.key] == nil {
			continue
		}
		d := bkMap(routing, p.key)
		annotations := ""
		if extra, ok := d["additionalIngressAnnotations"].(map[string]any); ok {
			annotations = fmt.Sprintf("%d annotations", len(extra))
		}
		return factSection("Traffic Routing", toned("Provider", p.name, ToneNeutral),
			kv("VirtualService", str(d, "virtualService", "name")), kv("DestinationRule", str(d, "destinationRule", "name")),
			kv("Ingress", str(d, "ingress")), kv("Service Port", val(d, "servicePort")),
			kv("Stable Ingress", str(d, "stableIngress")), kv("Annotations", annotations),
			kv("Root Service", str(d, "rootService")), kv("TrafficSplit", str(d, "trafficSplitName")),
			kv("Weighted Service", str(d, "weightedTraefikServiceName")), kv("Mappings", strings.Join(texts(d, "mappings"), ", ")))
	}
	return Section{}
}

// argoStepLabel says what a canary step does, in the words of pkg/health,
// which does not export them.
func argoStepLabel(step map[string]any) string {
	names := func(key string, fields ...string) string {
		var out []string
		for _, t := range list(step, key, "templates") {
			for _, f := range fields {
				if name := str(t, f); name != "" {
					out = append(out, name)
					break
				}
			}
		}
		return cond(len(out) > 0, ": "+strings.Join(out, ", "), "")
	}
	has := func(key string) bool { _, ok := step[key]; return ok }
	switch {
	case has("setWeight"):
		return "Set weight: " + val(step, "setWeight") + "%"
	case has("pause"):
		return "Pause: " + firstNonEmpty(val(step, "pause", "duration"), "until promoted")
	case has("analysis"):
		return "Analysis" + names("analysis", "templateName", "clusterTemplateName")
	case has("experiment"):
		d := str(step, "experiment", "duration")
		return "Experiment" + names("experiment", "name") + cond(d != "", " for "+d, "")
	case has("setCanaryScale"):
		scale := bkMap(step, "setCanaryScale")
		switch {
		case scale["matchTrafficWeight"] == true:
			return "Set canary scale: match traffic weight"
		case scale["replicas"] != nil:
			return "Set canary scale: " + val(scale, "replicas") + " replicas"
		case scale["weight"] != nil:
			return "Set canary scale: " + val(scale, "weight") + "%"
		}
		return "Set canary scale"
	case has("setHeaderRoute"), has("setMirrorRoute"):
		key, removing, adding := "setHeaderRoute", "Remove header route", "Header route"
		if has("setMirrorRoute") {
			key, removing, adding = "setMirrorRoute", "Remove mirror route", "Mirror route"
		}
		body := bkMap(step, key)
		name := str(body, "name")
		// An empty match list is how a route is taken down again.
		if bkLen(body, "match") == 0 {
			return removing + cond(name != "", ": "+name, "")
		}
		adding += cond(name != "", " "+name, "")
		if key == "setMirrorRoute" {
			return adding + cond(body["percentage"] != nil, " ("+val(body, "percentage")+"%)", "")
		}
		var headers []string
		for _, m := range list(body, "match") {
			if h := str(m, "headerName"); h != "" {
				headers = append(headers, h)
			}
		}
		return adding + cond(len(headers) > 0, ": "+strings.Join(headers, ", "), "")
	case has("plugin"):
		return "Plugin: " + firstNonEmpty(str(step, "plugin", "name"), "unnamed")
	}
	if keys := slices.Sorted(maps.Keys(step)); len(keys) > 0 {
		return "Unrecognized step: " + keys[0]
	}
	return "Unknown step"
}

const (
	argoStepDone    = "Completed"
	argoStepCurrent = "Current"
	argoStepPending = "Pending"
)

// argoStepTone leaves a step whose analysis passed or still runs uncolored:
// the step itself may still wait.
func argoStepTone(state, analysis string) Tone {
	switch {
	case state == argoStepDone:
		return ToneHealthy
	case state == argoStepCurrent && analysis == "Inconclusive":
		return ToneAlert
	case state == argoStepCurrent && argoAnalysisTone(analysis) == ToneUnhealthy:
		return ToneUnhealthy
	}
	return ToneNeutral
}

func argoCanarySteps(obj map[string]any) Section {
	steps := list(obj, "spec", "strategy", "canary", "steps")
	if len(steps) == 0 {
		return Section{}
	}
	at, known := num(obj, "status", "currentStepIndex")
	run := bkMap(obj, "status", "canary", "currentStepAnalysisRunStatus")
	g := &Grid{Columns: []string{"#", "Step", "State", "Analysis"}, Links: map[[2]int]Ref{}, Badges: map[[2]int]Tone{}}
	for i, step := range steps {
		state, phase := argoStepPending, ""
		switch {
		case known && int64(i) < at:
			state = argoStepDone
		case known && int64(i) == at:
			state = argoStepCurrent
		}
		if state == argoStepCurrent && step["analysis"] != nil {
			phase = str(run, "status")
		}
		g.Rows = append(g.Rows, []string{fmt.Sprint(i), argoStepLabel(step), state, phase})
		g.Badges[[2]int{i, 2}] = argoStepTone(state, phase)
		if phase != "" && str(run, "name") != "" {
			g.Links[[2]int{i, 3}] = argoRunRef(obj, str(run, "name"))
		}
		for _, t := range list(step, "analysis", "templates") {
			if str(t, "templateName") != "" {
				g.Links[[2]int{i, 1}] = argoTemplateRef(obj, t)
				break
			}
		}
	}
	return Section{Title: fmt.Sprintf("Canary Steps (%d)", len(steps)), Grid: g}
}

type argoBlueGreenPhase struct{ label, state, run, phase string }

// argoBlueGreenPhases is how far a blue-green update is. It has no list of
// steps, so they come from what the strategy asks for and the status shows.
func argoBlueGreenPhases(obj map[string]any) []argoBlueGreenPhase {
	spec, bg := bkMap(obj, "spec", "strategy", "blueGreen"), bkMap(obj, "status", "blueGreen")
	active := str(bg, "activeSelector")
	// The preview selector is cleared once nothing is previewed, so the newest
	// Pod hash being active says the same for longer.
	promoted := active != "" && (active == str(obj, "status", "currentPodHash") || active == str(bg, "previewSelector"))
	// The checkpoint is rarely written; an analysis or a pause is proof as well,
	// since neither comes before the preview is up.
	previewed := bg["scaleUpPreviewCheckPoint"] == true || bg["prePromotionAnalysisRunStatus"] != nil || str(obj, "status", "phase") == "Paused" || promoted

	var out []argoBlueGreenPhase
	current := false
	add := func(label string, done bool, run map[string]any) {
		state := argoStepDone
		if !done {
			state = cond(current, argoStepPending, argoStepCurrent)
			current = true
		}
		out = append(out, argoBlueGreenPhase{label, state, str(run, "name"), str(run, "status")})
	}
	add("Preview scaled up", previewed, nil)
	if spec["prePromotionAnalysis"] != nil {
		run := bkMap(bg, "prePromotionAnalysisRunStatus")
		add("Pre-promotion analysis", str(run, "status") == "Successful" || promoted, run)
	}
	wait := "Awaiting promotion"
	if spec["autoPromotionEnabled"] == false {
		wait = "Awaiting manual promotion"
	} else if spec["autoPromotionSeconds"] != nil {
		wait = "Auto-promote after " + val(spec, "autoPromotionSeconds") + "s"
	}
	add(wait, promoted, nil)
	add("Active cutover", promoted, nil)
	if spec["postPromotionAnalysis"] != nil {
		run := bkMap(bg, "postPromotionAnalysisRunStatus")
		add("Post-promotion analysis", str(run, "status") == "Successful", run)
	}
	return out
}

func argoBlueGreenSteps(obj map[string]any) Section {
	g := &Grid{Columns: []string{"Phase", "State", "Analysis"}, Links: map[[2]int]Ref{}, Badges: map[[2]int]Tone{}}
	for i, ph := range argoBlueGreenPhases(obj) {
		g.Rows = append(g.Rows, []string{ph.label, ph.state, ph.phase})
		g.Badges[[2]int{i, 1}] = argoStepTone(ph.state, ph.phase)
		g.Badges[[2]int{i, 2}] = argoAnalysisTone(ph.phase)
		if ph.phase != "" && ph.run != "" {
			g.Links[[2]int{i, 2}] = argoRunRef(obj, ph.run)
		}
	}
	return Section{Title: "Progression", Grid: g}
}

// --- What a Rollout's overview loads ---

type argoRolloutPod struct {
	Name         string `json:"name"`
	Phase        string `json:"phase"`
	Ready        bool   `json:"ready"`
	HealthLevel  string `json:"healthLevel"`
	RestartCount int    `json:"restartCount"`
	Revision     string `json:"revisionIdentity"`
}

type argoRolloutLive struct {
	version   string
	revisions loaded[[]rollouts.Revision]
	pods      loaded[[]argoRolloutPod]
	runs      loaded[[]rollouts.AnalysisRunSummary]
}

func argoRolloutLoaded(a *App, c *ui.Context, _ *palette, d *detailState) {
	st, ok := d.live.(*argoRolloutLive)
	if !ok {
		st = &argoRolloutLive{}
		d.live = st
	}
	if v := str(d.read.Resource, "metadata", "resourceVersion"); !ok || v != st.version {
		st.version = v
		workload := objectPath("/workloads", "rollouts", d.namespace, d.name)
		load(a, &st.revisions, func(ctx context.Context) (out []rollouts.Revision, err error) {
			err = a.client.do(ctx, http.MethodGet, workload+"/revisions", nil, &out)
			return out, err
		})
		load(a, &st.pods, func(ctx context.Context) ([]argoRolloutPod, error) {
			var out struct {
				Pods []argoRolloutPod `json:"pods"`
			}
			err := a.client.do(ctx, http.MethodGet, workload+"/pods", url.Values{"limit": {"200"}}, &out)
			return out.Pods, err
		})
		runs := rolloutPath(d.namespace, d.name, "analysisruns")
		load(a, &st.runs, func(ctx context.Context) ([]rollouts.AnalysisRunSummary, error) {
			var out struct {
				Items []rollouts.AnalysisRunSummary `json:"items"`
			}
			err := a.client.do(ctx, http.MethodGet, runs, nil, &out)
			return out.Items, err
		})
	}
	now := time.Now()
	for i, s := range argoReplicaSets(d.namespace, st.revisions.data, st.pods.data, now) {
		a.overviewSection(c.Key(fmt.Sprint("replicasets", i)), d, s)
	}
	a.overviewSection(c.Key("runs"), d, argoRunHistory(d.read.Resource, st.runs.data, st.runs.err, now))
}

func argoReplicaSets(namespace string, revs []rollouts.Revision, pods []argoRolloutPod, now time.Time) []Section {
	if len(revs) == 0 {
		return nil
	}
	sets := &Grid{Columns: []string{"Revision", "Image", "Role", "Replicas", "Created"}, Badges: map[[2]int]Tone{}}
	of := &Grid{Columns: []string{"Revision", "Pod", "Phase", "Restarts"}, Links: map[[2]int]Ref{}, Badges: map[[2]int]Tone{}}
	for i, r := range revs {
		tag, number := r.Image, fmt.Sprintf("#%d", r.Number)
		if colon := strings.LastIndex(tag, ":"); colon > strings.LastIndex(tag, "/") {
			tag = tag[colon+1:]
		}
		role, tone := "", ToneNeutral
		switch {
		case r.IsCurrent && r.IsStable:
			role, tone = "Current", ToneHealthy
		case r.IsCurrent:
			role, tone = "Rolling out", ToneDegraded
		case r.IsStable:
			role, tone = "Stable", ToneHealthy
		}
		sets.Rows = append(sets.Rows, []string{number, tag, role, fmt.Sprint(r.Replicas), Age(r.CreatedAt, now) + " ago"})
		sets.Badges[[2]int{i, 2}] = tone
		for _, p := range pods {
			if p.Revision == "" || p.Revision != r.PodHash {
				continue
			}
			row := len(of.Rows)
			of.Rows = append(of.Rows, []string{number, p.Name, firstNonEmpty(p.Phase, cond(p.Ready, "Ready", "Not Ready")), fmt.Sprint(p.RestartCount)})
			of.Links[[2]int{row, 1}] = Ref{Kind: "Pod", Namespace: namespace, Name: p.Name}
			of.Badges[[2]int{row, 2}] = levelTone(health.Level(p.HealthLevel))
		}
	}
	return []Section{{Title: fmt.Sprintf("ReplicaSets (%d)", len(revs)), Grid: sets}, {Title: "Pods by Revision", Grid: of}}
}

func argoRunHistory(obj map[string]any, runs []rollouts.AnalysisRunSummary, err error, now time.Time) Section {
	s := Section{Title: "AnalysisRun History", Note: bkLookupFailure(err, "this Rollout’s analysis history", len(runs) > 0)}
	if len(runs) == 0 {
		return s
	}
	s.Title = fmt.Sprintf("AnalysisRun History (%d)", len(runs))
	g := &Grid{Columns: []string{"Run", "Phase", "Trigger", "Metrics", "Created"}, Links: map[[2]int]Ref{}, Badges: map[[2]int]Tone{}}
	for i, r := range runs {
		metrics := ""
		if r.MetricsTotal > 0 {
			metrics = fmt.Sprintf("%d/%d passing", r.MetricsPassing, r.MetricsTotal)
		}
		g.Rows = append(g.Rows, []string{r.Name, firstNonEmpty(r.Phase, "Unknown"), r.Trigger, metrics, Age(r.CreatedAt, now) + " ago"})
		g.Links[[2]int{i, 0}] = argoRunRef(obj, r.Name)
		g.Badges[[2]int{i, 1}] = argoAnalysisTone(r.Phase)
		if r.MetricsNotPassing > 0 {
			g.Badges[[2]int{i, 3}] = ToneDegraded
		}
	}
	s.Grid = g
	return s
}
