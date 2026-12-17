package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"sigs.k8s.io/yaml"

	"github.com/skyhook-io/radar/pkg/topology"
)

var otelKinds = map[string]kindView{
	"opentelemetry.io/opentelemetrycollectors": {status: otelCollectorStatus, cells: otelCollectorCells, sections: otelCollectorSections, ownConditions: true, live: otelWorkloads},
	"opentelemetry.io/instrumentations":        {status: otelInstrumentationStatus, cells: otelInstrumentationCells, sections: otelInstrumentationSections},
}

// otelCollectorStatus is about the operator's work only: Ready=True goes
// together with no ready Pod at all.
func otelCollectorStatus(obj map[string]any) (string, Tone) {
	ready := conditionOf(obj, "Ready")
	observed := n64(obj, "status", "observedGeneration")
	switch {
	case str(obj, "spec", "managementState") == "unmanaged":
		return "Unmanaged", ToneNeutral
	case ready == nil:
		return "Not reported", ToneNeutral
	case observed > 0 && observed < n64(obj, "metadata", "generation"):
		return "Status stale", ToneNeutral
	case str(ready, "status") == "False" && str(ready, "reason") == "StatusUpdateFailed":
		return "Status unavailable", ToneNeutral
	case str(ready, "status") == "False":
		return "Reconcile failed", ToneUnhealthy
	case str(ready, "status") == "True":
		return "Reconciled", ToneNeutral
	}
	return "Reconciliation unknown", ToneNeutral
}

func otelCollectorCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(otelCollectorStatus(obj))
	r.cells["mode"] = plainCell(str(obj, "spec", "mode"))
	r.cells["reportedPods"] = plainCell(str(obj, "status", "scale", "statusReplicas"))
	r.cells["version"] = plainCell(str(obj, "status", "version"))
	r.cells["image"] = plainCell(str(obj, "status", "image")).tipped(str(obj, "status", "image"))
	r.cells["management"] = plainCell(str(obj, "spec", "managementState"))
}

// otelConfig is the collector's configuration: an object in v1beta1, a text of
// YAML in v1alpha1.
func otelConfig(obj map[string]any) (config map[string]any, problem string) {
	const unread = "Pipeline configuration could not be read. Inspect YAML."
	raw := dig(obj, "spec", "config")
	if text, ok := raw.(string); ok && str(obj, "apiVersion") == "opentelemetry.io/v1alpha1" {
		if len(text) > 1_000_000 {
			return nil, "Configuration is too large for a pipeline preview. Inspect YAML."
		}
		raw = nil
		if yaml.Unmarshal([]byte(text), &raw) != nil {
			return nil, unread
		}
	}
	config, ok := raw.(map[string]any)
	if !ok {
		return nil, "No structured pipeline configuration is available. Inspect YAML."
	}
	if config["service"] == nil {
		return config, ""
	}
	service, ok := config["service"].(map[string]any)
	if !ok {
		return nil, unread
	}
	if service["pipelines"] == nil {
		return config, ""
	}
	pipelines, ok := service["pipelines"].(map[string]any)
	if !ok {
		return nil, unread
	}
	for _, p := range pipelines {
		if _, ok := p.(map[string]any); !ok {
			return nil, unread
		}
	}
	return config, ""
}

func otelPipelines(obj map[string]any) Section {
	config, problem := otelConfig(obj)
	if problem != "" {
		return Section{Title: "Configured Pipelines", Note: problem}
	}
	pipelines, connectors := bkMap(config, "service", "pipelines"), bkMap(config, "connectors")
	s := Section{Title: fmt.Sprintf("Configured Pipelines (%d)", len(pipelines))}
	if len(pipelines) == 0 {
		s.Note = "No pipelines are declared in this configuration."
		return s
	}
	s.Note = "Declared component names, not observed data flow. Connectors pass data between pipelines within the collector."
	for _, name := range slices.Sorted(maps.Keys(pipelines)) {
		names := func(key, sep string) Field {
			parts := texts(pipelines, name, key)
			more := strimziMore(len(parts), 10, "; %d more in YAML")
			parts = slices.Clone(parts[:min(10, len(parts))])
			for i, part := range parts {
				if _, ok := connectors[part]; ok {
					parts[i] += " (connector)"
				}
			}
			return kv(strings.ToUpper(key[:1])+key[1:], firstNonEmpty(strings.Join(parts, sep)+more, "None"))
		}
		s.Cards = append(s.Cards, Card{Title: name, Fields: []Field{names("receivers", ", "), names("processors", " → "), names("exporters", ", ")}})
	}
	return s
}

func otelCollectorSections(obj map[string]any, _ time.Time) []Section {
	text, tone := otelCollectorStatus(obj)
	mode := str(obj, "spec", "mode")
	s := factSection("Collector", toned("Reconciliation", text, tone), kv("Mode", mode), kv("Management", str(obj, "spec", "managementState")),
		kv(cond(mode == "daemonset", "Reported ready / scheduled Pods", "Reported ready / observed Pods"), str(obj, "status", "scale", "statusReplicas")),
		kv("Version", str(obj, "status", "version")), kv("Image", str(obj, "status", "image")))
	s.Lines = []string{"Reconciled means the operator applied its configuration. Pod counts are its last reported snapshot. Inspect owned workloads for current readiness; neither proves telemetry delivery."}
	if text == "Status stale" {
		s.Lines = append(s.Lines, "The reported reconciliation describes an earlier configuration generation.")
	}
	if message := str(conditionOf(obj, "Ready"), "message"); message != "" {
		s.Lines = append(s.Lines, message)
	}
	return append([]Section{s, otelPipelines(obj)}, bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		bad := text != "Status stale" && text != "Unmanaged" && str(c, "type") == "Ready" && str(c, "status") == "False" && str(c, "reason") != "StatusUpdateFailed"
		return cond(bad, ToneUnhealthy, ToneNeutral), true
	})...)
}

func otelInstrumentationStatus(obj map[string]any) (string, Tone) {
	return cond(len(bkMap(obj, "status", "upgradeBlockedVersions")) > 0, "Upgrade block recorded", "Configured"), ToneNeutral
}

func otelInstrumentationCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(otelInstrumentationStatus(obj))
	r.cells["endpoint"] = plainCell(str(obj, "spec", "exporter", "endpoint"))
	r.cells["sampler"] = plainCell(str(obj, "spec", "sampler", "type"))
	r.cells["samplerArgument"] = plainCell(val(obj, "spec", "sampler", "argument"))
}

func otelInstrumentationSections(obj map[string]any, _ time.Time) []Section {
	text, tone := otelInstrumentationStatus(obj)
	s := factSection("Auto-instrumentation Configuration", toned("Configuration", text, tone), kv("OTLP endpoint", str(obj, "spec", "exporter", "endpoint")),
		kv("Propagators", strings.Join(texts(obj, "spec", "propagators"), ", ")), kv("Sampler", str(obj, "spec", "sampler", "type")), kv("Sampler argument", val(obj, "spec", "sampler", "argument")))
	s.Lines = []string{"These settings configure injection into annotated workloads. This resource does not report which Pods were injected or whether telemetry reaches the endpoint."}
	out := []Section{s}
	if blocked := bkStrings(bkMap(obj, "status", "upgradeBlockedVersions")); len(blocked) > 0 {
		out[0].Lines = append(out[0].Lines, "The operator recorded these blocks during a startup upgrade check. This record can remain after image changes. Inspect the current auto-instrumentation images, status in YAML and operator logs before choosing a supported image.")
		bs := Section{Title: "Recorded Image Upgrade Blocks"}
		languages := slices.Sorted(maps.Keys(blocked))
		for _, l := range languages[:min(10, len(languages))] {
			why, name := []rune(blocked[l]), []rune(l)
			if len(why) > 1000 {
				why = append(why[:1000], []rune("… Inspect YAML for the full explanation.")...)
			}
			if len(name) > 160 {
				name = append(name[:160], '…')
			}
			bs.Fields = append(bs.Fields, kv(string(name), string(why)))
		}
		if more := strimziMore(len(languages), 10, "%d more recorded languages in YAML."); more != "" {
			bs.Lines = []string{more}
		}
		out = append(out, bs)
	}
	images := Section{Title: "Runtime Images"}
	for _, l := range []string{"java", "nodejs", "python", "dotnet", "go", "apacheHttpd", "nginx", "php", "ruby"} {
		images.Fields = append(images.Fields, nonEmpty(kv(l, str(obj, "spec", l, "image")))...)
	}
	return append(out, images)
}

// --- What a collector's overview loads ---

type otelLive struct {
	at        time.Time
	uid       string
	children  []topology.ResourceRef
	workloads []*loaded[ResourceRead]
}

// otelWorkloads shows how the workloads a collector runs are doing, which its
// own status does not say.
func otelWorkloads(a *App, c *ui.Context, _ *palette, d *detailState) {
	var coverage *topology.OwnershipCoverage
	var children []topology.ResourceRef
	readable := len(d.read.Relationships["ownership"]) > 0 && json.Unmarshal(d.read.Relationships["ownership"], &coverage) == nil && coverage != nil
	if raw := d.read.Relationships["children"]; len(raw) > 0 && json.Unmarshal(raw, &children) != nil {
		readable = false
	}
	runtime := func(group, kind string) bool {
		return group == "apps" && slices.Contains([]string{"Deployment", "StatefulSet", "DaemonSet"}, kind)
	}
	children = slices.DeleteFunc(children, func(r topology.ResourceRef) bool { return !runtime(r.Group, r.Kind) })

	root := d.read.Resource
	st, ok := d.live.(*otelLive)
	if !ok || st.uid != str(root, "metadata", "uid") || !slices.Equal(st.children, children) || time.Since(st.at) > 30*time.Second {
		next := &otelLive{at: time.Now(), uid: str(root, "metadata", "uid"), children: children}
		for i, ref := range children[:min(3, len(children))] {
			l := &loaded[ResourceRead]{}
			if ok && st.uid == next.uid && slices.Equal(st.children, children) {
				*l = *st.workloads[i]
			}
			next.workloads = append(next.workloads, l)
			load(a, l, func(ctx context.Context) (ResourceRead, error) {
				return a.client.GetResource(ctx, strings.ToLower(ref.Kind)+"s", ref.Group, ref.Namespace, ref.Name)
			})
		}
		st = next
		d.live = st
	}

	s := Section{Title: "Current Workloads", Note: "Workloads this Collector runs. Ready Pods do not confirm that telemetry is delivered."}
	if !readable {
		s.Lines = []string{"Owned-workload evidence is unavailable. Related Resources may provide more detail."}
		a.overviewSection(c.Key("workloads"), d, s)
		return
	}
	partial := coverage.Children.Truncated || coverage.UnavailableReason != ""
	for _, gap := range coverage.Children.NotChecked {
		partial = partial || gap.Kind == "" || runtime(gap.Group, gap.Kind)
	}
	for i, l := range st.workloads {
		ref := st.children[i]
		f := refFact(ref.Kind, ref.Kind, ref.Group, ref.Namespace, ref.Name)
		f.Value = ref.Name + " — "
		switch {
		case l.err != nil:
			f.Value += "Could not read workload; open it for details."
		case !l.ok:
			f.Value += "Reading current status…"
		case !bkControlledBy(l.data.Resource, root, "opentelemetry.io", "OpenTelemetryCollector"):
			f.Value += "Not currently controlled by this Collector; status not attributed."
		default:
			resource := strings.ToLower(ref.Kind) + "s"
			text, tone := workloadHealth(resource, l.data.Resource, countsOf(resource, l.data.Resource))
			f.Value, f.Tone, f.Ink = f.Value+text, tone, true
		}
		s.Fields = append(s.Fields, f)
	}
	if len(st.children) == 0 {
		s.Lines = append(s.Lines, "No standalone workloads observed"+cond(partial, " in the available evidence", "")+". "+
			cond(str(root, "spec", "mode") == "sidecar", "Sidecar mode runs inside annotated application Pods.", "Inspect reconciliation and management state if you expected a runtime."))
	}
	if partial || len(st.children) > 3 {
		s.Lines = append(s.Lines, "This workload preview is incomplete. Inspect Related Resources for coverage and additional owned objects.")
	}
	if coverage.Children.Narrowed {
		s.Lines = append(s.Lines, "Only resources you can read are shown.")
	}
	a.overviewSection(c.Key("workloads"), d, s)
}
