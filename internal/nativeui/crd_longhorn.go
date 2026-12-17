package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/skyhook-io/radar/pkg/longhorn"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

var longhornKinds = map[string]kindView{
	"longhorn.io/volumes": {status: longhornStatus, sections: longhornSections, ownConditions: true, live: longhornLive},
}

// infraLive is what an overview read about an object beside the object
// itself, read again when the object changes.
type infraLive[T any] struct {
	loaded[T]
	key string
}

func infraRead[T any](a *App, d *detailState, read func(context.Context) (T, error)) *loaded[T] {
	st, _ := d.live.(*infraLive[T])
	if st == nil {
		st = &infraLive[T]{}
		d.live = st
	}
	key := str(d.read.Resource, "metadata", "uid") + "/" + str(d.read.Resource, "metadata", "resourceVersion")
	if st.key != key {
		st.key = key
		load(a, &st.loaded, read)
	}
	return &st.loaded
}

// infraLookupNote tells a lookup the user may not do apart from one that
// failed. incomplete is for rows already on screen that the failure shortened.
func infraLookupNote(what string, incomplete bool, errs ...error) string {
	denied := false
	for _, err := range errs {
		switch {
		case err == nil:
		case statusCode(err) == http.StatusForbidden:
			denied = true
		case incomplete:
			return "This may be incomplete — could not check " + what + ": " + err.Error()
		default:
			return "Could not check " + what + ": " + err.Error()
		}
	}
	switch {
	case !denied:
		return ""
	case incomplete:
		return "This may be incomplete: you don’t have permission to check " + what + "."
	}
	return "You don’t have permission to check " + what + "."
}

func longhornHealth(obj map[string]any) longhorn.Health {
	return longhorn.VolumeHealth(&unstructured.Unstructured{Object: obj})
}

// longhornStatus keeps a degraded volume amber: it is routine while replicas
// rebuild after a drain. Faulted, with no usable replica, is the red one.
func longhornStatus(obj map[string]any) (string, Tone) {
	switch longhornHealth(obj) {
	case longhorn.HealthHealthy:
		return "Healthy", ToneHealthy
	case longhorn.HealthDegraded:
		return "Degraded", ToneDegraded
	case longhorn.HealthFaulted:
		return "Faulted", ToneUnhealthy
	case longhorn.HealthDetached:
		return "Detached", ToneNeutral
	}
	return "Unknown", ToneNeutral
}

func longhornBytes(v string) string {
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n <= 0 {
		return ""
	}
	return formatBytes(n)
}

func longhornSince(s string, now time.Time) string {
	at := parseTime(s)
	if at.IsZero() || at.After(now) {
		return ""
	}
	return shortSpan(now.Sub(at))
}

func longhornSections(obj map[string]any, now time.Time) []Section {
	alert := Section{}
	switch longhornHealth(obj) {
	case longhorn.HealthFaulted:
		alert = alertSection(ToneUnhealthy, "Faulted",
			"No replica of this volume is usable. Longhorn can't serve its data until a replica is salvaged or the volume is restored from a backup.")
	case longhorn.HealthDegraded:
		title := "Degraded"
		if d := longhornSince(str(obj, "status", "lastDegradedAt"), now); d != "" {
			title += " for " + d
		}
		text := "Fewer healthy replicas than requested. Longhorn rebuilds them when it can place a replica; routine after a node drain or restart."
		if str(conditionOf(obj, "Scheduled"), "status") == "False" {
			text = "Fewer healthy replicas than requested, and Longhorn can't place a new one (its Scheduled condition is False). Check node disks and scheduling settings."
		}
		alert = alertSection(ToneDegraded, title, text)
	}
	when := func(label, key string) Field {
		s := str(obj, "status", key)
		return kv(label, cond(s != "", whenText(s, now), ""))
	}
	return infraShown(alert,
		factSection("Volume", kv("Size", longhornBytes(val(obj, "spec", "size"))), kv("Actual size", longhornBytes(val(obj, "status", "actualSize"))),
			kv("Data locality", str(obj, "spec", "dataLocality")), kv("Access mode", str(obj, "spec", "accessMode")),
			kv("Frontend", str(obj, "spec", "frontend")), kv("Data engine", str(obj, "spec", "dataEngine"))),
		factSection("Health", kv("State", str(obj, "status", "state")), kv("Robustness", str(obj, "status", "robustness")),
			kv("Node", str(obj, "status", "currentNodeID")), when("Degraded since", "lastDegradedAt"), when("Last auto-salvaged", "lastAutoSalvagedAt")),
		factSection("Backups", kv("Last backup", orDefault(when("", "lastBackupAt").Value, "-"))),
		infraConditions(list(obj, "status", "conditions"), longhornConditionTone))
}

// longhornConditionTone reads the conditions whose normal value is False:
// True means something is going on, not that the volume failed.
func longhornConditionTone(c map[string]any) (Tone, bool) {
	typ, status := str(c, "type"), str(c, "status")
	if !slices.Contains([]string{"Restore", "TooManySnapshots", "WaitForBackingImage", "BackingImageIncompatible", "OfflineRebuilding"}, typ) {
		return ToneNeutral, false
	}
	switch status {
	case "False":
		return ToneHealthy, true
	case "True":
		return cond(typ == "Restore", ToneNeutral, ToneDegraded), true
	}
	return ToneNeutral, false
}

type longhornFacts struct {
	engine map[string]any
	// unknown is set when the volume has several engines and none, or more
	// than one, is the current one; complete only when every engine was read.
	unknown, complete bool
	engineErr         error
	// recorded is whether the user can read the namespace Longhorn last saw
	// the volume used in.
	recorded bool
}

// longhornLive adds what only the volume's Engine knows: how many replicas
// are healthy, and how far a rebuild is.
func longhornLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	st := infraRead(a, d, func(ctx context.Context) (longhornFacts, error) { return a.readLonghorn(ctx, obj), nil })
	if !st.ok {
		a.overviewSection(c, d, Section{Title: "Replicas", Note: "Reading the volume's engine…"})
		return
	}
	for _, s := range longhornLiveSections(obj, st.data, time.Now()) {
		a.overviewSection(c, d, s)
	}
}

func (a *App) readLonghorn(ctx context.Context, obj map[string]any) longhornFacts {
	var out longhornFacts
	engines, err := a.client.ListResources(ctx, "engines", "longhorn.io", []string{str(obj, "metadata", "namespace")})
	out.engineErr, out.complete = err, engines.Coverage.Status == resourceapi.CoverageComplete
	if err == nil {
		out.engine, out.unknown = longhornEngine(engines.Items, str(obj, "metadata", "name"))
	}
	ns := str(obj, "status", "kubernetesStatus", "namespace")
	if ns == "" {
		return out
	}
	// With sign-in off every namespace is readable, a deleted one included.
	var me struct {
		AuthEnabled *bool `json:"authEnabled"`
	}
	if err := a.client.do(ctx, http.MethodGet, "/auth/me", nil, &me); err == nil && me.AuthEnabled != nil && !*me.AuthEnabled {
		out.recorded = true
		return out
	}
	if all, err := a.client.Namespaces(ctx); err == nil {
		out.recorded = slices.ContainsFunc(all, func(n Namespace) bool { return n.Name == ns })
	}
	return out
}

// longhornEngine picks the current engine: a migrating volume has two.
func longhornEngine(engines []map[string]any, volume string) (engine map[string]any, unknown bool) {
	var mine, active []map[string]any
	for _, e := range engines {
		if str(e, "spec", "volumeName") != volume {
			continue
		}
		mine = append(mine, e)
		if dig(e, "spec", "active") == true {
			active = append(active, e)
		}
	}
	switch {
	case len(mine) == 1:
		return mine[0], false
	case len(active) == 1:
		return active[0], false
	}
	return nil, len(mine) > 1
}

func longhornLiveSections(obj map[string]any, facts longhornFacts, now time.Time) []Section {
	healthy := "?"
	modes, known := dig(facts.engine, "status", "replicaModeMap").(map[string]any)
	if known {
		n := 0
		for _, m := range modes {
			if m == "RW" {
				n++
			}
		}
		healthy = strconv.Itoa(n)
	}
	count := healthy + " of " + cond(n64(obj, "spec", "numberOfReplicas") > 0, val(obj, "spec", "numberOfReplicas"), "?")
	unread := facts.engineErr != nil || facts.unknown
	if !known && !unread && (str(obj, "status", "state") == "detached" || facts.complete && facts.engine == nil) {
		count += " (Engine not running)"
	}
	s := factSection("Replicas", kv("Healthy replicas", count))
	s.Note = infraLookupNote("this volume's engine (healthy replicas, rebuilds)", false, facts.engineErr)

	names := map[string]string{}
	for name, addr := range strMap(facts.engine, "status", "currentReplicaAddressMap") {
		names[addr] = name
	}
	rebuilding := false
	statuses, _ := dig(facts.engine, "status", "rebuildStatus").(map[string]any)
	for addr, raw := range statuses {
		r, _ := raw.(map[string]any)
		name := firstNonEmpty(names[strings.TrimPrefix(addr, "tcp://")], addr)
		switch {
		case str(r, "error") != "":
			s.Lines = append(s.Lines, name+": "+str(r, "error"))
		case r["isRebuilding"] == true:
			rebuilding = true
			progress := "progress unknown"
			if v, ok := num(r, "progress"); ok {
				progress = fmt.Sprintf("%v%%", v)
			}
			s.Lines = append(s.Lines, name+": rebuilding, "+progress)
		}
	}
	slices.Sort(s.Lines)
	if rebuilding && longhornHealth(obj) == longhorn.HealthDegraded {
		s.Note = "Fewer healthy replicas than requested; Longhorn is rebuilding them, which is routine after a node drain or restart."
	}
	return infraShown(s, longhornLastSeen(obj, facts.recorded, now))
}

// longhornLastSeen names what Longhorn last recorded using the volume. It is
// history, not proof of current use, so it never links.
func longhornLastSeen(obj map[string]any, readable bool, now time.Time) Section {
	k, _ := dig(obj, "status", "kubernetesStatus").(map[string]any)
	if !readable || str(k, "namespace") == "" {
		return Section{}
	}
	seen := func(key string) string {
		at := str(k, key)
		if at == "" {
			return "no end recorded"
		}
		if ago := longhornSince(at, now); ago != "" {
			return "last seen " + ago + " ago"
		}
		return "last seen " + at
	}
	s := Section{Title: "Last seen by Longhorn"}
	if pvc := str(k, "pvcName"); pvc != "" {
		s.Fields = append(s.Fields, kv("PVC", str(k, "namespace")+"/"+pvc+" · "+seen("lastPVCRefAt")))
	}
	for _, w := range list(k, "workloadsStatus") {
		pod := str(w, "podName")
		if pod == "" {
			continue
		}
		if t, n := str(w, "workloadType"), str(w, "workloadName"); t != "" && n != "" {
			pod += " (" + t + " " + n + ")"
		}
		s.Fields = append(s.Fields, kv("Pod", pod+" · "+seen("lastPodRefAt")))
	}
	return s
}
