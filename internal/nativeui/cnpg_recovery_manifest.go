package nativeui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	yamlnode "go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

// The manifest a restore creates, the form over it, and keeping what the user
// edited in the YAML when the form changes.

// pgRecClone copies through JSON, so two manifests compare equal whatever
// number types they were built from.
func pgRecClone[T any](v T) T {
	var out T
	data, err := json.Marshal(v)
	if err != nil || json.Unmarshal(data, &out) != nil {
		return v
	}
	return out
}

func pgRecCopy(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return pgRecClone(m)
}

func pgRecMajor(cluster map[string]any) int64 {
	if v, ok := num(cluster, "status", "pgDataImageInfo", "majorVersion"); ok {
		return v
	}
	return n64(cluster, "spec", "imageCatalogRef", "major")
}

// pgRecImage is the image field of the restored spec. A single Backup needs
// the major it was taken on, which the source may have left since.
func pgRecImage(cluster map[string]any, s pgRecSource) (key string, value any) {
	ref, _ := dig(cluster, "spec", "imageCatalogRef").(map[string]any)
	if s.kind == pgRecFromBackup || s.pins() {
		if s.major == 0 {
			return "", nil
		}
		if ref != nil {
			ref = pgRecCopy(ref)
			ref["major"] = s.major
			return "imageCatalogRef", ref
		}
		if image := str(cluster, "status", "pgDataImageInfo", "image"); image != "" && pgRecMajor(cluster) == s.major {
			return "imageName", image
		}
		return "", nil
	}
	if ref != nil {
		return "imageCatalogRef", ref
	}
	if image := pgImage(cluster); image != "" {
		return "imageName", image
	}
	return "", nil
}

type pgRecTarget struct {
	kind pgRecTargetKind
	at   time.Time
}

// pgRecManifest is a new Cluster that bootstraps from the source. It copies
// what the restored data needs and nothing that would make it write to the
// source's backup location: no plugins, no backup section. A target the source
// cannot deliver is not written.
func pgRecManifest(cluster map[string]any, s pgRecSource, ns, name string, target pgRecTarget) map[string]any {
	recovery := map[string]any{"source": "origin"}
	if s.kind == pgRecFromBackup {
		recovery = map[string]any{"backup": map[string]any{"name": s.backup}}
	}
	to := map[string]any{}
	if s.pins() {
		to["backupID"] = s.backupID
	}
	switch {
	case target.kind == pgRecBackupEnd && s.pins():
		to["targetImmediate"] = true
	case target.kind == pgRecTime && slices.Contains(s.targets(), pgRecTime):
		to["targetTime"] = target.at.UTC().Format(time.RFC3339)
	}
	if len(to) > 0 {
		recovery["recoveryTarget"] = to
	}
	spec := map[string]any{"instances": 1, "storage": map[string]any{}, "bootstrap": map[string]any{"recovery": recovery}}
	for _, key := range []string{"instances", "resources", "storage", "walStorage", "tablespaces"} {
		if v := dig(cluster, "spec", key); v != nil {
			spec[key] = v
		}
	}
	if params := dig(cluster, "spec", "postgresql", "parameters"); params != nil {
		spec["postgresql"] = map[string]any{"parameters": params}
	}
	if key, image := pgRecImage(cluster, s); key != "" {
		spec[key] = image
	}
	switch s.kind {
	case pgRecFromStore:
		spec["externalClusters"] = []any{map[string]any{"name": "origin", "plugin": map[string]any{"name": cnpgrules.BarmanPluginName,
			"parameters": map[string]any{"barmanObjectName": s.store, "serverName": s.server}}}}
	case pgRecFromInTree:
		in := pgRecCopy(s.inTree)
		in["serverName"] = s.server
		spec["externalClusters"] = []any{map[string]any{"name": "origin", "barmanObjectStore": in}}
	}
	return pgRecClone(map[string]any{"apiVersion": cnpgGroup + "/v1", "kind": "Cluster", "metadata": map[string]any{"name": name, "namespace": ns}, "spec": spec})
}

func pgRecHeader(source, server, copiedFrom string) string {
	from := "# - no source cluster was found: set the image and storage for the source before creating."
	if copiedFrom != "" {
		from = "# - instances, image, storage, WAL storage, tablespaces, PostgreSQL parameters and resources are copied from " + copiedFrom + "; edit them here."
	}
	later := "#   When you do, use a new destination: never the location this restores from."
	if server != "" {
		later = `#   When you do, use a new serverName: archiving under "` + server + `" would write into the archive this restores from.`
	}
	return strings.Join([]string{
		"# Restores " + source + " into a new cluster. Review before creating:", from,
		"# - the new cluster has no WAL archiving or backups until you configure them.", later,
		"# - the dry-run checks the manifest, not whether the backups are readable.", "",
	}, "\n")
}

// pgRecYAML writes a manifest as the API server reads it: YAML 1.1, where an
// unquoted on, off or yes is a boolean.
func pgRecYAML(manifest map[string]any) string {
	out, err := yaml.Marshal(manifest)
	if err != nil {
		return ""
	}
	return string(out)
}

type pgRecSetting struct{ label, value, path string }

func pgRecStorageText(s map[string]any) string {
	out := firstNonEmpty(str(s, "size"), str(s, "pvcTemplate", "resources", "requests", "storage"), "size from pvcTemplate")
	if class := str(s, "storageClass"); class != "" {
		out += ", class " + class
	}
	return out
}

// pgRecSettings are what the manifest copies from the source cluster besides
// the fields of the form.
func pgRecSettings(cluster map[string]any) []pgRecSetting {
	var out []pgRecSetting
	if wal, _ := dig(cluster, "spec", "walStorage").(map[string]any); wal != nil {
		out = append(out, pgRecSetting{"WAL storage", pgRecStorageText(wal), "spec.walStorage"})
	}
	if spaces := list(cluster, "spec", "tablespaces"); len(spaces) > 0 {
		var names []string
		for _, t := range spaces {
			storage, _ := t["storage"].(map[string]any)
			names = append(names, str(t, "name")+" ("+pgRecStorageText(storage)+")")
		}
		out = append(out, pgRecSetting{"Tablespaces", strings.Join(names, ", "), "spec.tablespaces"})
	}
	if params, _ := dig(cluster, "spec", "postgresql", "parameters").(map[string]any); len(params) > 0 {
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		shown := strings.Join(keys[:min(6, len(keys))], ", ") + cond(len(keys) > 6, ", …", "")
		out = append(out, pgRecSetting{"PostgreSQL parameters", fmt.Sprintf("%d: %s", len(keys), shown), "spec.postgresql.parameters"})
	}
	if res, _ := dig(cluster, "spec", "resources").(map[string]any); len(res) > 0 {
		var parts []string
		for _, part := range []string{"requests", "limits"} {
			var items []string
			for _, kvp := range pairs(strMap(res, part)) {
				items = append(items, strings.Replace(kvp, "=", " ", 1))
			}
			if len(items) > 0 {
				parts = append(parts, part+": "+strings.Join(items, ", "))
			}
		}
		out = append(out, pgRecSetting{"Resources", orDefault(strings.Join(parts, " · "), "set"), "spec.resources"})
	}
	return out
}

// --- The new Cluster's own fields ---

type pgRecFields struct{ name, namespace, instances, size, storageClass, image string }

func pgRecFieldsOf(manifest map[string]any) pgRecFields {
	at := func(path ...string) string { return str(manifest, append([]string{"spec"}, path...)...) }
	f := pgRecFields{
		name: str(manifest, "metadata", "name"), namespace: str(manifest, "metadata", "namespace"), instances: "1",
		size:         firstNonEmpty(at("storage", "size"), at("storage", "pvcTemplate", "resources", "requests", "storage")),
		storageClass: firstNonEmpty(at("storage", "storageClass"), at("storage", "pvcTemplate", "storageClassName")),
		image:        at("imageName"),
	}
	if n, ok := num(manifest, "spec", "instances"); ok {
		f.instances = strconv.FormatInt(n, 10)
	}
	return f
}

var (
	pgRecLabel  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	pgRecDigits = regexp.MustCompile(`^\d{1,15}$`)
)

// pgRecLabelIssue is why a name is not one Kubernetes takes, "" when it is.
func pgRecLabelIssue(s string) string {
	switch {
	case s == "":
		return "must not be empty"
	case len(s) > 63:
		return fmt.Sprintf("must be at most 63 characters (got %d)", len(s))
	case s != strings.ToLower(s):
		return "must be lowercase (Kubernetes names are case-sensitive and only allow [a-z0-9-])"
	case !pgRecLabel.MatchString(s):
		return "must contain only lowercase letters, numbers, and hyphens, and start/end with a letter or number"
	}
	return ""
}

func (f pgRecFields) issue(requireImage bool) string {
	if m := pgRecLabelIssue(strings.TrimSpace(f.name)); m != "" {
		return "Cluster name " + m + "."
	}
	if m := pgRecLabelIssue(strings.TrimSpace(f.namespace)); m != "" {
		return "Namespace " + m + "."
	}
	if n, _ := strconv.ParseInt(f.instances, 10, 64); !pgRecDigits.MatchString(f.instances) || n < 1 {
		return "Choose a positive whole number of instances."
	}
	if q, err := resource.ParseQuantity(strings.TrimSpace(f.size)); err != nil || q.Sign() <= 0 {
		return "Enter a positive data volume size, such as 20Gi."
	}
	if requireImage && strings.TrimSpace(f.image) == "" {
		return "Enter the image matching the source PostgreSQL major version."
	}
	return ""
}

func pgRecWithFields(manifest map[string]any, f pgRecFields) map[string]any {
	out := pgRecCopy(manifest)
	sub := func(m map[string]any, key string) map[string]any {
		v, ok := m[key].(map[string]any)
		if !ok {
			v = map[string]any{}
			m[key] = v
		}
		return v
	}
	meta, spec := sub(out, "metadata"), sub(out, "spec")
	meta["name"], meta["namespace"] = strings.TrimSpace(f.name), strings.TrimSpace(f.namespace)
	if n, err := strconv.ParseInt(f.instances, 10, 64); err == nil {
		spec["instances"] = float64(n)
	}
	storage := sub(spec, "storage")
	template, _ := storage["pvcTemplate"].(map[string]any)
	requests, _ := dig(template, "resources", "requests").(map[string]any)
	if _, sized := storage["size"]; sized || str(requests, "storage") == "" {
		storage["size"] = strings.TrimSpace(f.size)
	} else {
		requests["storage"] = strings.TrimSpace(f.size)
	}
	if class := strings.TrimSpace(f.storageClass); class != pgRecFieldsOf(manifest).storageClass {
		if class != "" {
			storage["storageClass"] = class
		} else {
			delete(storage, "storageClass")
			// An empty class in the template opts out of the default one.
			if template != nil && template["storageClassName"] != "" {
				delete(template, "storageClassName")
			}
		}
	}
	if spec["imageCatalogRef"] == nil {
		if image := strings.TrimSpace(f.image); image != "" {
			spec["imageName"] = image
		} else {
			delete(spec, "imageName")
		}
	}
	return out
}

// pgRecFieldPaths are the manifest fields the form writes.
var pgRecFieldPaths = [][]string{
	{"metadata", "name"}, {"metadata", "namespace"}, {"spec", "instances"}, {"spec", "storage", "size"}, {"spec", "storage", "storageClass"},
	{"spec", "storage", "pvcTemplate", "resources", "requests", "storage"}, {"spec", "storage", "pvcTemplate", "storageClassName"}, {"spec", "imageName"},
}

// pgRecDraft reads edited YAML as one Cluster manifest whose own fields the
// form can show; nil when it is anything else.
func pgRecDraft(text string) map[string]any {
	doc := pgRecDocument(text)
	if doc == nil {
		return nil
	}
	for _, path := range [][]string{{"spec"}, {"spec", "storage"}, {"spec", "storage", "pvcTemplate"}, {"spec", "storage", "pvcTemplate", "resources"}, {"spec", "storage", "pvcTemplate", "resources", "requests"}} {
		if n := pgRecNodeAt(doc, path); n != nil && n.Kind != yamlnode.MappingNode {
			return nil
		}
	}
	var m map[string]any
	if yaml.Unmarshal([]byte(text), &m) != nil || str(m, "kind") != "Cluster" || !pgRecIs(m, cnpgGroup) {
		return nil
	}
	if _, ok := m["spec"].(map[string]any); !ok {
		return nil
	}
	for i, path := range pgRecFieldPaths {
		v := dig(m, path...)
		if _, text := v.(string); !text && (i < 2 || (v != nil && path[1] != "instances")) {
			return nil
		}
	}
	return m
}

// pgRecDocument is the root of a text that is exactly one YAML document.
func pgRecDocument(text string) *yamlnode.Node {
	dec := yamlnode.NewDecoder(strings.NewReader(text))
	var doc, more yamlnode.Node
	if dec.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yamlnode.MappingNode {
		return nil
	}
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil
	}
	return &doc
}

func pgRecNodeAt(doc *yamlnode.Node, path []string) *yamlnode.Node {
	n := doc.Content[0]
	for _, key := range path {
		i := pgRecKeyAt(n, key)
		if i < 0 {
			return nil
		}
		n = n.Content[i+1]
	}
	return n
}

func pgRecKeyAt(m *yamlnode.Node, key string) int {
	if m.Kind == yamlnode.MappingNode {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				return i
			}
		}
	}
	return -1
}

func pgRecAddKey(m *yamlnode.Node, key string, value *yamlnode.Node) {
	m.Style = 0
	m.Content = append(m.Content, &yamlnode.Node{Kind: yamlnode.ScalarNode, Tag: "!!str", Value: key}, value)
}

// pgRecUpdateYAML writes the form's fields into edited YAML, keeping every
// other edit and the comments; ok is false when the text is not a manifest the
// form can write to.
func pgRecUpdateYAML(text string, f pgRecFields) (string, bool) {
	current := pgRecDraft(text)
	if current == nil {
		return "", false
	}
	next := pgRecWithFields(current, f)
	doc := pgRecDocument(text)
	for _, path := range pgRecFieldPaths {
		want := dig(next, path...)
		if reflect.DeepEqual(dig(current, path...), want) {
			continue
		}
		parent, key := doc.Content[0], path[len(path)-1]
		for _, k := range path[:len(path)-1] {
			i := pgRecKeyAt(parent, k)
			if i < 0 {
				pgRecAddKey(parent, k, &yamlnode.Node{Kind: yamlnode.MappingNode, Tag: "!!map"})
				i = len(parent.Content) - 2
			}
			parent = parent.Content[i+1]
		}
		i := pgRecKeyAt(parent, key)
		if want == nil {
			if i >= 0 {
				parent.Content = slices.Delete(parent.Content, i, i+2)
			}
			continue
		}
		if n, ok := want.(float64); ok {
			want = int64(n)
		}
		// Encode quotes what YAML 1.1 would read as a boolean.
		var v yamlnode.Node
		if v.Encode(want) != nil {
			return "", false
		}
		if i < 0 {
			pgRecAddKey(parent, key, &v)
			continue
		}
		old := parent.Content[i+1]
		v.LineComment, v.HeadComment, v.FootComment = old.LineComment, old.HeadComment, old.FootComment
		parent.Content[i+1] = &v
	}
	var out bytes.Buffer
	enc := yamlnode.NewEncoder(&out)
	enc.SetIndent(2)
	if enc.Encode(doc) != nil || enc.Close() != nil {
		return "", false
	}
	return out.String(), true
}

// pgRecSameRecovery says two manifests recover the same thing onto the same image.
func pgRecSameRecovery(a, b map[string]any) bool {
	for _, key := range []string{"bootstrap", "externalClusters", "imageName", "imageCatalogRef"} {
		if !reflect.DeepEqual(dig(a, "spec", key), dig(b, "spec", key)) {
			return false
		}
	}
	return true
}

func pgRecOnlyFieldsChanged(before, after map[string]any, f pgRecFields) bool {
	return reflect.DeepEqual(pgRecWithFields(before, f), after)
}
