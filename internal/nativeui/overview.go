package nativeui

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Field is one label and value of an overview section.
type Field struct {
	Label string
	Value string
	Tone  Tone
	Badge bool // a badge even in the neutral tone
	Ink   bool // the tone colors the text, with no badge
	Mono  bool
	Ref   *Ref // the object the value names, to open it
}

// Grid is a small table inside a section: containers, ports, conditions.
type Grid struct {
	Columns []string
	Rows    [][]string
	// Tones colors the cell of column ToneCol in each row; nil for none.
	Tones   []Tone
	ToneCol int
	// Links open the object a cell names, and Badges are more cells with a
	// tone, both by row and column.
	Links  map[[2]int]Ref
	Badges map[[2]int]Tone
	// Copy marks the cells that get a Copy value button.
	Copy map[[2]int]bool
	// CopyBrief says Copied for 1.5 s rather than 2, as the web's ConfigMap
	// values do.
	CopyBrief bool
}

// Card is one entry of a list whose entries have facts of their own.
type Card struct {
	Title  string
	Sub    string
	Badge  string
	Tone   Tone
	Ref    *Ref // the object the title names
	Fields []Field
	Tags   []string
	Lines  []string
	Code   string
	// Marks are more badges after Badge, each with its own color.
	Marks []Mark
}

// Mark is a badge in a status tone, or in a hue when Hue is set.
type Mark struct {
	Text string
	Tone Tone
	Hue  string
}

// Nested is a value the generic overview unfolds.
type Nested struct {
	Name  string
	Value any
}

type Section struct {
	Title  string
	Fields []Field
	Tags   []string // labels, keys: short values shown as chips
	Grid   *Grid
	// Alert stands alone, without the title.
	Alert    *Alert
	Progress *Progress
	Note     string   // muted text under the title
	Lines    []string // values of a line each
	Cards    []Card
	Code     string // shown as written, in the code font
	Nested   []Nested
}

func (s Section) empty() bool {
	return len(s.Fields) == 0 && len(s.Tags) == 0 && (s.Grid == nil || len(s.Grid.Rows) == 0) && s.Alert == nil &&
		s.Progress == nil && s.Note == "" && len(s.Lines) == 0 && len(s.Cards) == 0 && s.Code == "" && len(s.Nested) == 0
}

// Overview is what the detail pane's first tab shows: the facts of the
// object's kind first, then its metadata and conditions.
func Overview(obj map[string]any, kind string, now time.Time) []Section {
	if obj == nil {
		return nil
	}
	if k := str(obj, "kind"); k != "" {
		kind = k
	}
	var out []Section
	switch kind {
	case "Pod":
		out = append(out, podSections(obj, now)...)
	case "Deployment", "StatefulSet", "ReplicaSet", "DaemonSet":
		out = append(out, workloadSections(obj, kind)...)
	case "Service":
		out = append(out, serviceSections(obj)...)
	case "Node":
		out = append(out, nodeSections(obj)...)
	case "ConfigMap":
		out = append(out, keysSection("Data", obj, "data", "binaryData"))
	case "Secret":
		s := keysSection("Secret", obj, "data", "stringData")
		s.Fields = append([]Field{{Label: "Type", Value: firstNonEmpty(str(obj, "type"), "Opaque")}}, s.Fields...)
		if fixed, _ := dig(obj, "immutable").(bool); fixed {
			s.Fields = append(s.Fields, Field{Label: "Immutable", Value: "Yes"})
		}
		s.Tags = nil // listed with their values
		out = append(out, s)
	case "Job":
		out = append(out, jobSection(obj))
	case "CronJob":
		out = append(out, cronJobSection(obj, now))
	case "PersistentVolumeClaim":
		out = append(out, pvcSection(obj))
	case "Ingress":
		out = append(out, ingressSections(obj)...)
	case "Event":
		out = append(out, Section{Title: "Event", Fields: nonEmpty(
			Field{Label: "Type", Value: str(obj, "type")},
			Field{Label: "Reason", Value: str(obj, "reason")},
			Field{Label: "Object", Value: str(obj, "involvedObject", "kind") + "/" + str(obj, "involvedObject", "name")},
			Field{Label: "Message", Value: str(obj, "message")},
			Field{Label: "Count", Value: str(obj, "count")},
		)})
	}
	out = append(out, metadataSection(obj, now))
	if c := conditionsSection(obj); c != nil {
		out = append(out, *c)
	}
	return out
}

func nonEmpty(fields ...Field) []Field {
	out := fields[:0]
	for _, f := range fields {
		if f.Value != "" && f.Value != "/" {
			out = append(out, f)
		}
	}
	return out
}

func list(obj map[string]any, path ...string) []map[string]any {
	raw, _ := dig(obj, path...).([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func strMap(obj map[string]any, path ...string) map[string]string {
	raw, _ := dig(obj, path...).(map[string]any)
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = fmt.Sprint(v)
	}
	return out
}

func pairs(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func metadataSection(obj map[string]any, now time.Time) Section {
	s := Section{Title: "Metadata"}
	created := str(obj, "metadata", "creationTimestamp")
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		created = fmt.Sprintf("%s (%s ago)", t.Local().Format("2006-01-02 15:04:05"), Age(t, now))
	}
	s.Fields = nonEmpty(
		Field{Label: "Name", Value: str(obj, "metadata", "name")},
		Field{Label: "Namespace", Value: str(obj, "metadata", "namespace")},
		Field{Label: "Created", Value: created},
		Field{Label: "UID", Value: str(obj, "metadata", "uid")},
	)
	for _, o := range list(obj, "metadata", "ownerReferences") {
		s.Fields = append(s.Fields, Field{Label: "Owner", Value: str(o, "kind") + "/" + str(o, "name")})
	}
	if n := len(strMap(obj, "metadata", "annotations")); n > 0 {
		s.Fields = append(s.Fields, Field{Label: "Annotations", Value: fmt.Sprint(n)})
	}
	s.Tags = pairs(strMap(obj, "metadata", "labels"))
	return s
}

func conditionsSection(obj map[string]any) *Section {
	conds := list(obj, "status", "conditions")
	if len(conds) == 0 {
		return nil
	}
	g := &Grid{Columns: []string{"Type", "Status", "Reason", "Message"}, ToneCol: 1}
	for _, c := range conds {
		status := str(c, "status")
		g.Rows = append(g.Rows, []string{str(c, "type"), status, str(c, "reason"), str(c, "message")})
		g.Tones = append(g.Tones, conditionTone(str(c, "type"), status))
	}
	return &Section{Title: "Conditions", Grid: g}
}

// conditionTone reads a condition by its polarity: for most types True is
// good, but for pressure and failure types True is the problem.
func conditionTone(typ, status string) Tone {
	negative := strings.HasSuffix(typ, "Pressure") || strings.Contains(typ, "Unavailable") ||
		typ == "Failed" || typ == "ReplicaFailure" || typ == "Stalled"
	switch {
	case status == "Unknown":
		return ToneDegraded
	case (status == "True") != negative:
		return ToneHealthy
	default:
		return ToneUnhealthy
	}
}

func podSections(obj map[string]any, now time.Time) []Section {
	phase, tone := statusOf(obj, "Pod")
	s := Section{Title: "Pod", Fields: nonEmpty(
		Field{Label: "Status", Value: phase, Tone: tone},
		Field{Label: "Node", Value: str(obj, "spec", "nodeName")},
		Field{Label: "Pod IP", Value: str(obj, "status", "podIP")},
		Field{Label: "QoS class", Value: str(obj, "status", "qosClass")},
		Field{Label: "Service account", Value: str(obj, "spec", "serviceAccountName")},
		Field{Label: "Priority class", Value: str(obj, "spec", "priorityClassName")},
	)}
	statuses := map[string]map[string]any{}
	for _, cs := range append(list(obj, "status", "initContainerStatuses"), list(obj, "status", "containerStatuses")...) {
		statuses[str(cs, "name")] = cs
	}
	g := &Grid{Columns: []string{"Container", "State", "Ready", "Restarts", "Image"}, ToneCol: 1}
	add := func(c map[string]any, init bool) {
		name := str(c, "name")
		if init {
			name += " (init)"
		}
		cs := statuses[str(c, "name")]
		state, t := containerState(cs, now)
		ready := "false"
		if b, _ := cs["ready"].(bool); b {
			ready = "true"
		}
		g.Rows = append(g.Rows, []string{name, state, ready, str(cs, "restartCount"), str(c, "image")})
		g.Tones = append(g.Tones, t)
	}
	for _, c := range list(obj, "spec", "initContainers") {
		add(c, true)
	}
	for _, c := range list(obj, "spec", "containers") {
		add(c, false)
	}
	return []Section{s, {Title: "Containers", Grid: g}}
}

func containerState(cs map[string]any, now time.Time) (string, Tone) {
	if cs == nil {
		return "Unknown", ToneNeutral
	}
	if r := str(cs, "state", "waiting", "reason"); r != "" {
		if r == "ContainerCreating" || r == "PodInitializing" {
			return r, ToneDegraded
		}
		return r, ToneUnhealthy
	}
	if started := str(cs, "state", "running", "startedAt"); started != "" || dig(cs, "state", "running") != nil {
		if t, err := time.Parse(time.RFC3339, started); err == nil {
			return "Running " + Age(t, now), ToneHealthy
		}
		return "Running", ToneHealthy
	}
	if r := str(cs, "state", "terminated", "reason"); r != "" {
		if code, _ := num(cs, "state", "terminated", "exitCode"); code == 0 {
			return r, ToneNeutral
		}
		return r, ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

func workloadSections(obj map[string]any, kind string) []Section {
	ready, tone := statusOf(obj, kind)
	s := Section{Title: kind}
	if kind == "DaemonSet" {
		s.Fields = nonEmpty(
			Field{Label: "Ready", Value: ready, Tone: tone},
			Field{Label: "Desired", Value: str(obj, "status", "desiredNumberScheduled")},
			Field{Label: "Up to date", Value: str(obj, "status", "updatedNumberScheduled")},
			Field{Label: "Available", Value: str(obj, "status", "numberAvailable")},
			Field{Label: "Update strategy", Value: str(obj, "spec", "updateStrategy", "type")},
		)
	} else {
		strategy := str(obj, "spec", "strategy", "type")
		if strategy == "" {
			strategy = str(obj, "spec", "updateStrategy", "type")
		}
		s.Fields = nonEmpty(
			Field{Label: "Ready", Value: ready, Tone: tone},
			Field{Label: "Up to date", Value: str(obj, "status", "updatedReplicas")},
			Field{Label: "Available", Value: str(obj, "status", "availableReplicas")},
			Field{Label: "Strategy", Value: strategy},
			Field{Label: "Service name", Value: str(obj, "spec", "serviceName")},
		)
		if b, _ := dig(obj, "spec", "paused").(bool); b {
			s.Fields = append(s.Fields, Field{Label: "Paused", Value: "true", Tone: ToneDegraded})
		}
	}
	sel := Section{Title: "Selector", Tags: pairs(strMap(obj, "spec", "selector", "matchLabels"))}
	g := &Grid{Columns: []string{"Container", "Image"}}
	for _, c := range list(obj, "spec", "template", "spec", "containers") {
		g.Rows = append(g.Rows, []string{str(c, "name"), str(c, "image")})
	}
	return []Section{s, sel, {Title: "Containers", Grid: g}}
}

func serviceSections(obj map[string]any) []Section {
	ips := ""
	if raw, ok := dig(obj, "spec", "clusterIPs").([]any); ok {
		parts := make([]string, 0, len(raw))
		for _, ip := range raw {
			parts = append(parts, fmt.Sprint(ip))
		}
		ips = strings.Join(parts, ", ")
	}
	if ips == "" {
		ips = str(obj, "spec", "clusterIP")
	}
	var external []string
	for _, in := range list(obj, "status", "loadBalancer", "ingress") {
		if v := str(in, "ip"); v != "" {
			external = append(external, v)
		} else if v := str(in, "hostname"); v != "" {
			external = append(external, v)
		}
	}
	s := Section{Title: "Service", Fields: nonEmpty(
		Field{Label: "Type", Value: str(obj, "spec", "type")},
		Field{Label: "Cluster IP", Value: ips},
		Field{Label: "External", Value: strings.Join(external, ", ")},
		Field{Label: "External name", Value: str(obj, "spec", "externalName")},
		Field{Label: "Session affinity", Value: str(obj, "spec", "sessionAffinity")},
	)}
	g := &Grid{Columns: []string{"Name", "Port", "Target", "Protocol", "Node port"}}
	for _, p := range list(obj, "spec", "ports") {
		g.Rows = append(g.Rows, []string{str(p, "name"), str(p, "port"), str(p, "targetPort"), str(p, "protocol"), str(p, "nodePort")})
	}
	return []Section{s, {Title: "Ports", Grid: g}, {Title: "Selector", Tags: pairs(strMap(obj, "spec", "selector"))}}
}

func nodeSections(obj map[string]any) []Section {
	status, tone := statusOf(obj, "Node")
	var internal string
	for _, a := range list(obj, "status", "addresses") {
		if str(a, "type") == "InternalIP" {
			internal = str(a, "address")
		}
	}
	s := Section{Title: "Node", Fields: nonEmpty(
		Field{Label: "Status", Value: status, Tone: tone},
		Field{Label: "Internal IP", Value: internal},
		Field{Label: "Kubelet", Value: str(obj, "status", "nodeInfo", "kubeletVersion")},
		Field{Label: "OS image", Value: str(obj, "status", "nodeInfo", "osImage")},
		Field{Label: "Architecture", Value: str(obj, "status", "nodeInfo", "architecture")},
		Field{Label: "Container runtime", Value: str(obj, "status", "nodeInfo", "containerRuntimeVersion")},
		Field{Label: "Pod CIDR", Value: str(obj, "spec", "podCIDR")},
	)}
	g := &Grid{Columns: []string{"Resource", "Capacity", "Allocatable"}}
	capacity, alloc := strMap(obj, "status", "capacity"), strMap(obj, "status", "allocatable")
	for _, r := range []string{"cpu", "memory", "pods", "ephemeral-storage", "nvidia.com/gpu"} {
		if capacity[r] != "" || alloc[r] != "" {
			g.Rows = append(g.Rows, []string{r, capacity[r], alloc[r]})
		}
	}
	out := []Section{s, {Title: "Resources", Grid: g}}
	if taints := list(obj, "spec", "taints"); len(taints) > 0 {
		t := Section{Title: "Taints"}
		for _, tn := range taints {
			v := str(tn, "key")
			if val := str(tn, "value"); val != "" {
				v += "=" + val
			}
			t.Tags = append(t.Tags, v+":"+str(tn, "effect"))
		}
		out = append(out, t)
	}
	return out
}

// keysSection lists the keys of a ConfigMap or Secret, never their values.
func keysSection(title string, obj map[string]any, fields ...string) Section {
	var keys []string
	for _, f := range fields {
		for k := range strMap(obj, f) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return Section{Title: title, Fields: []Field{{Label: "Keys", Value: fmt.Sprint(len(keys))}}, Tags: keys}
}

func jobSection(obj map[string]any) Section {
	status, tone := statusOf(obj, "Job")
	return Section{Title: "Job", Fields: nonEmpty(
		Field{Label: "Status", Value: status, Tone: tone},
		Field{Label: "Completions", Value: str(obj, "spec", "completions")},
		Field{Label: "Parallelism", Value: str(obj, "spec", "parallelism")},
		Field{Label: "Succeeded", Value: str(obj, "status", "succeeded")},
		Field{Label: "Failed", Value: str(obj, "status", "failed")},
		Field{Label: "Active", Value: str(obj, "status", "active")},
		Field{Label: "Backoff limit", Value: str(obj, "spec", "backoffLimit")},
	)}
}

func cronJobSection(obj map[string]any, now time.Time) Section {
	last := str(obj, "status", "lastScheduleTime")
	if t, err := time.Parse(time.RFC3339, last); err == nil {
		last = Age(t, now) + " ago"
	}
	suspended := "false"
	tone := ToneNeutral
	if b, _ := dig(obj, "spec", "suspend").(bool); b {
		suspended, tone = "true", ToneDegraded
	}
	return Section{Title: "CronJob", Fields: nonEmpty(
		Field{Label: "Schedule", Value: str(obj, "spec", "schedule")},
		Field{Label: "Time zone", Value: str(obj, "spec", "timeZone")},
		Field{Label: "Suspended", Value: suspended, Tone: tone},
		Field{Label: "Last scheduled", Value: last},
		Field{Label: "Active jobs", Value: fmt.Sprint(len(list(obj, "status", "active")))},
		Field{Label: "Concurrency", Value: str(obj, "spec", "concurrencyPolicy")},
	)}
}

func pvcSection(obj map[string]any) Section {
	status, tone := statusOf(obj, "PersistentVolumeClaim")
	modes := []string{}
	if raw, ok := dig(obj, "spec", "accessModes").([]any); ok {
		for _, m := range raw {
			modes = append(modes, fmt.Sprint(m))
		}
	}
	return Section{Title: "Claim", Fields: nonEmpty(
		Field{Label: "Status", Value: status, Tone: tone},
		Field{Label: "Volume", Value: str(obj, "spec", "volumeName")},
		Field{Label: "Capacity", Value: str(obj, "status", "capacity", "storage")},
		Field{Label: "Requested", Value: str(obj, "spec", "resources", "requests", "storage")},
		Field{Label: "Storage class", Value: str(obj, "spec", "storageClassName")},
		Field{Label: "Access modes", Value: strings.Join(modes, ", ")},
	)}
}

func ingressSections(obj map[string]any) []Section {
	s := Section{Title: "Ingress", Fields: nonEmpty(
		Field{Label: "Class", Value: str(obj, "spec", "ingressClassName")},
	)}
	g := &Grid{Columns: []string{"Host", "Path", "Backend"}}
	for _, rule := range list(obj, "spec", "rules") {
		host := str(rule, "host")
		if host == "" {
			host = "*"
		}
		for _, p := range list(rule, "http", "paths") {
			backend := str(p, "backend", "service", "name")
			if port := str(p, "backend", "service", "port", "number"); port != "" {
				backend += ":" + port
			} else if port := str(p, "backend", "service", "port", "name"); port != "" {
				backend += ":" + port
			}
			g.Rows = append(g.Rows, []string{host, str(p, "path"), backend})
		}
	}
	return []Section{s, {Title: "Rules", Grid: g}}
}
