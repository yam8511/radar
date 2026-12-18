package nativeui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sigs.k8s.io/yaml"
)

// coreSchemaRaw is the schema of one version as the CRD declares it, the
// web's Raw side of the schema browser.
type coreSchemaRaw struct {
	mode    int // 0 Fields, 1 Raw
	version string
	text    string
	code    *editor.State
}

func coreSchemaYAML(schema map[string]any) string {
	b, err := yaml.Marshal(schema)
	if err != nil {
		return "# " + err.Error()
	}
	return string(b)
}

// coreSchemaModes is the Fields / Raw switch.
func (a *App) coreSchemaModes(c *ui.Context, r *coreSchemaRaw) {
	a.segmented(c.Key("schema-mode"), []string{"Fields", "Raw"}, &r.mode, func(int) {})
}

// coreSchemaRawView draws the version's schema as YAML. It is built once per
// version: a large CRD's schema runs to thousands of lines.
func (a *App) coreSchemaRawView(c *ui.Context, p *palette, r *coreSchemaRaw, version string, schema map[string]any) {
	if r.code == nil || r.version != version {
		r.version, r.text = version, coreSchemaYAML(schema)
		r.code = &editor.State{Buffer: yamlBuffer(strings.TrimSuffix(r.text, "\n")), ReadOnly: true, NoActiveLine: true}
	}
	ui.Row(c.Key("raw-head")).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1).MinWidth(0).Children(func() {
			setHint(c, p, "The "+version+" schema exactly as the CRD declares it")
		})
		setCopy(c.Key("copy"), r.text, "Copy schema")
	})
	lines := strings.Count(strings.TrimSuffix(r.text, "\n"), "\n") + 1
	ui.Column(c.Key("raw-"+version)).Height(float32(min(lines, 30)*18+16)).Radius(6).Border(1, p.Border).MinWidth(0).Children(func() {
		editor.View(c, r.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
	})
}
