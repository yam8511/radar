package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
)

// Agent Sandbox and Agent Substrate's WorkerPool. How they stand is read by
// the rules their workspaces and Radar's issues read it by.

var agentRuntimeKinds = map[string]kindView{
	"agents.x-k8s.io/sandboxes":                   {status: sandboxKindStatus, cells: sandboxKindCells, sections: sandboxKindSections, ownConditions: true},
	"extensions.agents.x-k8s.io/sandboxclaims":    {status: sandboxKindStatus, cells: sandboxClaimCells, sections: sandboxKindSections, ownConditions: true},
	"extensions.agents.x-k8s.io/sandboxwarmpools": {status: sandboxPoolStatus, cells: sandboxPoolCells, sections: sandboxPoolSections},
	"ate.dev/workerpools":                         {status: workerPoolKindStatus, cells: workerPoolKindCells, sections: workerPoolKindSections},
}

func sandboxKindStatus(obj map[string]any) (string, Tone) {
	v := health.AgentSandbox(bkUnstructured(obj))
	return v.Reason, levelTone(v.Level)
}

// sandboxExpires is how far off an expiry is, either way.
func sandboxExpires(obj map[string]any, now time.Time) listCell {
	at, ok := agentsandbox.ExpiryTime(bkUnstructured(obj))
	if !ok {
		return plainCell("")
	}
	text := "in " + shortSpan(at.Sub(now))
	if at.Before(now) {
		text = shortSpan(now.Sub(at)) + " ago"
	}
	return plainCell(text).tipped(at.Local().Format("Jan 2, 2006, 3:04:05 PM")).sortNum(float64(at.Unix()))
}

func sandboxKindCells(obj map[string]any, r *Row, now time.Time) {
	r.cells[colStatus] = badgeCell(sandboxKindStatus(obj))
	r.cells["operatingMode"] = plainCell(firstNonEmpty(str(obj, "spec", "operatingMode"), "Running"))
	r.cells["sandboxNode"] = plainCell(str(obj, "status", "nodeName"))
	r.cells["expires"] = sandboxExpires(obj, now)
}

func sandboxClaimCells(obj map[string]any, r *Row, now time.Time) {
	u := bkUnstructured(obj)
	r.cells[colStatus] = badgeCell(sandboxKindStatus(obj))
	r.cells["warmPool"] = plainCell(agentsandbox.ClaimWarmPool(u))
	r.cells["claimedSandbox"] = plainCell(agentsandbox.ClaimSandbox(u))
	r.cells["expires"] = sandboxExpires(obj, now)
}

// sandboxKindSections keeps the generic overview from calling a suspended
// sandbox failed while its badge says Suspended.
func sandboxKindSections(obj map[string]any, _ time.Time) []Section {
	v := health.AgentSandbox(bkUnstructured(obj))
	message := ""
	if v.Level != health.LevelHealthy {
		message = strings.TrimSpace(firstNonEmpty(v.Message, str(conditionOf(obj, "Ready"), "message")))
	}
	sandbox := str(obj, "kind") == "Sandbox"
	return append(bkGeneric(obj, levelTone(v.Level), v.Reason, message), bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		switch typ, state := str(c, "type"), str(c, "status"); {
		case state != "True" && state != "False":
			return ToneNeutral, true
		case sandbox && typ == "Suspended":
			return cond(state == "False" && str(c, "reason") == "PodNotOwned", ToneDegraded, ToneNeutral), true
		case typ == "Ready" && state == "False" && v.Level != health.LevelHealthy:
			return levelTone(v.Level), true
		}
		return ToneNeutral, false
	})...)
}

func sandboxPoolStatus(obj map[string]any) (string, Tone) {
	v := agentsandbox.ReadWarmPool(bkUnstructured(obj))
	return v.Reason, levelTone(v.Level)
}

func sandboxPoolCells(obj map[string]any, r *Row, _ time.Time) {
	ready, want := val(obj, "status", "readyReplicas"), val(obj, "spec", "replicas")
	if ready == "" && n64(obj, "status", "observedGeneration") > 0 {
		ready = "0" // the controller leaves a zero out
	}
	r.cells[colStatus] = badgeCell(sandboxPoolStatus(obj))
	r.cells["warmReady"] = plainCell(firstNonEmpty(ready, "?") + "/" + firstNonEmpty(want, "?")).sortNum(float64(n64(obj, "status", "readyReplicas")))
	r.cells["template"] = plainCell(agentsandbox.WarmPoolTemplate(bkUnstructured(obj)))
}

func sandboxPoolSections(obj map[string]any, _ time.Time) []Section {
	text, tone := sandboxPoolStatus(obj)
	return bkGeneric(obj, tone, text, "")
}

// --- Agent Substrate ---

func workerPoolKindStatus(obj map[string]any) (string, Tone) {
	v := health.SubstrateWorkerPool(bkUnstructured(obj), time.Now())
	return v.Reason, levelTone(v.Level)
}

func workerPoolKindCells(obj map[string]any, r *Row, now time.Time) {
	v := health.SubstrateWorkerPool(bkUnstructured(obj), now)
	ready := n64(obj, "status", "readyReplicas")
	workers := fmt.Sprint(ready)
	if want := val(obj, "spec", "replicas"); want != "" {
		workers += "/" + want
	}
	class := ""
	if classes := list(obj, "spec", "sandboxClasses"); len(classes) > 0 {
		class = str(classes[0], "name")
	}
	config := ""
	if reported := list(obj, "status", "sandboxClasses"); len(reported) > 0 {
		at := argoNamed(reported, class)
		if at == nil {
			at = reported[0]
		}
		name, pending := str(at, "configRef", "name"), str(at, "pendingConfigRef", "name")
		config = firstNonEmpty(name, pending)
		if name != "" && pending != "" && pending != name {
			config = name + " → " + pending
		}
	}
	r.cells[colStatus] = badgeCell(v.Reason, levelTone(v.Level))
	r.cells["workers"] = plainCell(workers).sortNum(float64(ready))
	r.cells["sandboxClass"] = plainCell(class)
	r.cells["sandboxConfig"] = plainCell(config)
}

func workerPoolKindSections(obj map[string]any, now time.Time) []Section {
	u := bkUnstructured(obj)
	v := health.SubstrateWorkerPool(u, now)
	return bkGeneric(obj, levelTone(v.Level), v.Reason, workerPoolMessage(obj, v, health.UnresolvedWorkerPoolClass(health.WorkerPoolClasses(u))))
}

func workerPoolMessage(obj map[string]any, v health.Verdict, unresolved *health.WorkerPoolClass) string {
	want, ready := val(obj, "spec", "replicas"), n64(obj, "status", "readyReplicas")
	if c := unresolved; c != nil {
		message := strings.TrimSpace(c.Message)
		if c.Stale {
			message = strings.TrimSpace(fmt.Sprintf("Reported for generation %d; the pool is now at generation %s. %s", c.ObservedGeneration, val(obj, "metadata", "generation"), message))
		}
		return message
	}
	switch v.Reason {
	case "Provisioning stalled":
		return want + " workers wanted, but no worker Deployment has appeared since every sandbox class resolved. Substrate's controller only logs a rejected create, so check its logs for the reason."
	case "Pending":
		return "Substrate's controller hasn't reported on this pool yet."
	case "Resolving":
		return "Substrate's controller hasn't confirmed a SandboxConfig for every sandbox class of the current spec yet."
	case "Scaling":
		return cond(want == "", "", fmt.Sprintf("%d of %s workers ready.", ready, want))
	case "Scaling down":
		return fmt.Sprintf("Scaled to zero; %d worker Pods are still running.", n64(obj, "status", "replicas"))
	}
	return ""
}
