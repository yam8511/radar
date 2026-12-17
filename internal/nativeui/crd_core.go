package nativeui

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	corev1 "k8s.io/api/core/v1"

	"github.com/skyhook-io/radar/pkg/health"
)

// coreWithConditions gives kinds that draw no conditions of their own the ones
// read by corePolarity. The framework's reading takes every unlisted type for
// good when True, and a Namespace being deleted has only bad ones.
func coreWithConditions(kinds map[string]kindView) map[string]kindView {
	for key, v := range kinds {
		if v.sections == nil || v.ownConditions {
			continue
		}
		sections := v.sections
		v.sections = func(obj map[string]any, now time.Time) []Section {
			return append(sections(obj, now), coreConditions(obj, corePolarity))
		}
		v.ownConditions = true
		kinds[key] = v
	}
	return kinds
}

// coreBad are the condition types that are a problem when True.
var coreBad = map[string]bool{
	"MemoryPressure": true, "DiskPressure": true, "PIDPressure": true, "NetworkUnavailable": true, "DisruptionTarget": true,
	"NamespaceDeletionDiscoveryFailure": true, "NamespaceDeletionGroupVersionParsingFailure": true,
	"NamespaceDeletionContentFailure": true, "NamespaceContentRemaining": true, "NamespaceFinalizersRemaining": true,
	"ReplicaFailure": true, "KernelDeadlock": true, "CperHardwareErrorFatal": true, "XfsShutdown": true,
	"CorruptDockerOverlay2": true, "ReadonlyFilesystem": true, "ContainerRuntimeUnhealthy": true, "KubeletUnhealthy": true,
	"ReadOnlyRootFileSystem": true, "ResourceExhausted": true, "Swap": true, "StoragePressureRootFileSystem": true,
	"DPv2MigrationUnsupportedCNI": true, "UnsupportedEBPFPrograms": true, "FilesystemCorruptionProblem": true,
	"KubeletProblem": true, "ContainerRuntimeProblem": true, "VMEventScheduled": true, "GPUMissing": true,
	"NVLinkStatusInactive": true, "XIDErrors": true, "IBLinkFlapping": true, "GPUClockThrottling": true,
	"UnhealthyNvidiaDevicePlugin": true, "Denied": true, "ConfigUnsupported": true, "LowConfidence": true, "Failed": true,
}

func corePolarity(cd map[string]any) Tone {
	typ, status := str(cd, "type"), str(cd, "status")
	if status != "True" && status != "False" {
		return ToneNeutral
	}
	if known, ok := health.KnownNodeFaultCondition(corev1.NodeConditionType(typ)); ok {
		return cond(status == string(known.FaultStatus), levelTone(known.Level), ToneHealthy)
	}
	bad := coreBad[typ] || strings.HasPrefix(typ, "Deprecated") || strings.HasPrefix(typ, "Frequent")
	return cond((status == "True") != bad, ToneHealthy, ToneUnhealthy)
}

// coreConditions lists the conditions, the latest to change first.
func coreConditions(obj map[string]any, tone func(cd map[string]any) Tone) Section {
	conds := list(obj, "status", "conditions")
	slices.SortStableFunc(conds, func(a, b map[string]any) int {
		return cmp.Or(stamp(b, "lastTransitionTime").Compare(stamp(a, "lastTransitionTime")), strings.Compare(str(a, "type"), str(b, "type")))
	})
	g := &Grid{Columns: []string{"Type", "Status", "Reason", "Message"}, ToneCol: 1}
	failing := 0
	for _, cd := range conds {
		t := tone(cd)
		if t == ToneUnhealthy {
			failing++
		}
		g.Rows = append(g.Rows, []string{str(cd, "type"), str(cd, "status"), str(cd, "reason"), str(cd, "message")})
		g.Tones = append(g.Tones, t)
	}
	return Section{Title: coreCount("Conditions", len(conds)) + cond(failing > 0, fmt.Sprintf(" · %d failing", failing), ""), Grid: g}
}

func coreCount(title string, n int) string { return fmt.Sprintf("%s (%d)", title, n) }

// coreCell is a status the list has computed already.
func coreCell(fill func(obj map[string]any, r *Row)) func(obj map[string]any) (string, Tone) {
	return func(obj map[string]any) (string, Tone) {
		r := Row{cells: map[string]listCell{}}
		fill(obj, &r)
		l := r.cells[colStatus]
		return l.text, l.tone
	}
}

func coreFixed(text string, tone Tone) func(map[string]any) (string, Tone) {
	return func(map[string]any) (string, Tone) { return text, tone }
}

// coreSelector reads a label selector, or a plain map of labels, one
// requirement each.
func coreSelector(sel map[string]any) []string {
	_, labels := sel["matchLabels"]
	_, exprs := sel["matchExpressions"]
	if !labels && !exprs {
		return pairs(strMap(sel))
	}
	out := pairs(strMap(sel, "matchLabels"))
	for _, e := range list(sel, "matchExpressions") {
		out = append(out, strings.TrimSpace(str(e, "key")+" "+str(e, "operator")+" "+strings.Join(texts(e, "values"), ", ")))
	}
	return out
}

func coreSelectorAt(obj map[string]any, path ...string) []string {
	sel, _ := dig(obj, path...).(map[string]any)
	return coreSelector(sel)
}

// coreSelectorSection says empty in words: an empty selector picks everything,
// which no chips at all would hide.
func coreSelectorSection(title, empty string, sel []string) Section {
	return Section{Title: title, Tags: sel, Note: cond(len(sel) == 0, empty, "")}
}

func coreSelectorFact(label string, sel []string) Field {
	return kv(label, firstNonEmpty(strings.Join(sel, ", "), "All"))
}

func coreAgo(s string, now time.Time, fallback string) string {
	t, err := time.Parse(time.RFC3339, s)
	switch {
	case s == "":
		return fallback
	case err != nil:
		return s
	case now.Sub(t) < time.Second && t.Sub(now) < time.Minute:
		return "just now"
	case t.After(now):
		return t.Local().Format("2006-01-02 15:04:05")
	}
	return Age(t, now) + " ago"
}

func coreYesNo(yes bool) string { return cond(yes, "Yes", "No") }

// coreKeyed are a map's entries as fields, by key.
func coreKeyed(m map[string]string) []Field {
	var out []Field
	for _, p := range sortedStrings(m) {
		out = append(out, kv(p, firstNonEmpty(m[p], "-")))
	}
	return out
}

func sortedStrings(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func coreNS(obj map[string]any) string { return str(obj, "metadata", "namespace") }

// coreNamed is a link to an object of the Kind and name a reference has.
func coreNamed(label, kind, group, ns, name string) Field {
	f := refFact(label, kind, group, ns, name)
	if f.Ref != nil {
		f.Value = kind + "/" + name
	}
	return f
}

func coreGroup(apiVersion string) string {
	group, _, ok := strings.Cut(apiVersion, "/")
	return cond(ok, group, "")
}

// coreTarget links to what an autoscaler scales. An apiVersion left out of a
// reference is one of the built-in kinds.
func coreTarget(obj map[string]any, path ...string) Field {
	ref, _ := dig(obj, path...).(map[string]any)
	name, kind, version := str(ref, "name"), str(ref, "kind"), str(ref, "apiVersion")
	if name == "" {
		return Field{Label: "Target"}
	}
	builtin := map[string]string{"Deployment": "apps/v1", "StatefulSet": "apps/v1", "DaemonSet": "apps/v1", "ReplicaSet": "apps/v1",
		"Job": "batch/v1", "CronJob": "batch/v1", "ReplicationController": "v1", "Pod": "v1"}
	version = firstNonEmpty(version, builtin[kind])
	if kind == "" || version == "" {
		return kv("Target", firstNonEmpty(kind, "Unknown kind")+"/"+name)
	}
	return coreNamed("Target", kind, coreGroup(version), coreNS(obj), name)
}

// coreEvery is how often a live section asks again, as the web UI does.
const coreEvery = 30 * time.Second

// coreLive is the state a live section keeps in the detail pane, and whether
// it is time to ask for it.
func coreLive[T any](d *detailState) (v *T, fresh bool) {
	v, ok := d.live.(*T)
	if !ok {
		v = new(T)
		d.live = v
	}
	return v, !ok
}

type coreClock struct{ at time.Time }

func (c *coreClock) due(now time.Time) bool {
	if now.Sub(c.at) < coreEvery {
		return false
	}
	c.at = now
	return true
}

func (a *App) coreDraw(c *ui.Context, d *detailState, sections ...Section) {
	for i, s := range sections {
		a.overviewSection(c.Key(fmt.Sprint("live", i)), d, s)
	}
}

func coreForbidden(err error) bool { return statusCode(err) == http.StatusForbidden }

// coreLookup says why a search came back with nothing, apart from one that
// found nothing.
func coreLookup(err error, what string) string {
	if coreForbidden(err) {
		return "You don’t have permission to check " + what + "."
	}
	return "Could not check " + what + ": " + err.Error()
}
