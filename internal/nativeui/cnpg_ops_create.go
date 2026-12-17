package nativeui

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"sigs.k8s.io/yaml"
)

// Creating a Cluster (web/src/components/cnpg/CNPGCreateClusterDialog.tsx) and
// the report bundle (actions/CNPGReportDialog.tsx).

// cnpgKindItem is a CloudNativePG kind as the catalog has it.
func (a *App) cnpgKindItem(kind string) KindItem {
	if item, ok := a.catalog.ForRef(kind, cnpgGroup); ok {
		return item
	}
	return KindItem{Resource: "clusters", Kind: kind, Group: cnpgGroup, Version: "v1", Label: kind, CRD: true}
}

type pgOpCreate struct {
	context string
	base    map[string]any
	fields  pgRecFields
	// manifest is the YAML as last edited, "" before the first review.
	manifest string
	// unfit: the fields cannot be written into that YAML; building it again
	// waits for the user's word.
	unfit bool

	spaces, classes       []string
	spacesErr, classesErr error
}

// openCNPGCreate opens the dialog that creates a Cluster.
func (a *App) openCNPGCreate() {
	cr := &pgOpCreate{context: a.context}
	if err := yaml.Unmarshal([]byte(skeletonYAML(a.cnpgKindItem("Cluster"))), &cr.base); err != nil || cr.base == nil {
		log.Printf("[nativeui] Failed to read the Cluster template: %v", err)
		cr.base = map[string]any{"apiVersion": cnpgGroup + "/v1", "kind": "Cluster"}
	}
	if _, ok := cr.base["spec"].(map[string]any); !ok {
		cr.base["spec"] = map[string]any{}
	}
	cr.fields = pgRecFieldsOf(cr.base)
	cr.fields.name, cr.fields.namespace, cr.fields.size = "", "", ""
	if len(a.ns.picks) == 1 {
		cr.fields.namespace = a.ns.picks[0]
	}
	a.cnpgOps.create = cr
	go func() {
		ctx := context.Background()
		spaces, serr := a.client.Namespaces(ctx)
		classes, cerr := a.client.ListResources(ctx, "storageclasses", "storage.k8s.io", nil)
		a.post(func() {
			cr.spacesErr, cr.classesErr = serr, cerr
			for _, n := range spaces {
				cr.spaces = append(cr.spaces, n.Name)
			}
			for _, o := range classes.Items {
				cr.classes = append(cr.classes, str(o, "metadata", "name"))
			}
		})
	}()
}

func (cr *pgOpCreate) generated() string {
	out, err := yaml.Marshal(pgRecWithFields(cr.base, cr.fields))
	if err != nil {
		log.Printf("[nativeui] Failed to write the Cluster manifest: %v", err)
	}
	return string(out)
}

// review hands the manifest to the YAML dialog, which creates and never
// updates.
func (a *App) pgOpCreateReview(cr *pgOpCreate) {
	a.cnpgOps.create = nil
	a.startCreateWith(a.cnpgKindItem("Cluster"), cr.manifest)
	d := a.creating
	d.title, d.locked, d.opts.create = "Create Cluster", true, true
	d.backLabel = "Back to cluster setup"
	d.back = func(text string) {
		cr.manifest, cr.unfit = text, false
		if m := pgRecDraft(text); m != nil {
			cr.fields = pgRecFieldsOf(m)
		}
		a.cnpgOps.create = cr
	}
	d.created = func(res []ApplyResult, _ string) {
		a.refreshCNPG()
		for _, r := range res {
			if r.Kind == "Cluster" && apiGroup(r.APIVersion) == cnpgGroup {
				a.openRef("Cluster", cnpgGroup, r.Namespace, r.Name)
				return
			}
		}
	}
}

func (a *App) pgOpCreateView(c *ui.Context) {
	cr := a.cnpgOps.create
	if cr == nil {
		return
	}
	p := a.pal()
	if cr.context != a.context || a.switching() {
		a.cnpgOps.create = nil
		a.toast = "Create Cluster was closed: the Kubernetes context changed"
		return
	}
	issue := cr.fields.issue(false)
	open := overlayDialog(c.Key("cnpg-create"), p, "Create Cluster", 640, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Create Cluster", "context "+cr.context, close)
		if cr.unfit {
			ui.Column(c.Key("unfit")).Padding(16, 20).Gap(10).Children(func() {
				ui.Text(c, "Replace the current manifest?").FontSize(14).FontWeight(600).TextColor(p.Text)
				setText(c, p, "This YAML cannot be represented by the Cluster setup. Rebuilding uses your setup choices and discards the current YAML.")
			})
			dialogFoot(c, p, func() {
				ui.Box(c).Grow(1)
				if a.settingsButton(c.Key("keep"), "Keep editing setup", setSecondary, false) {
					cr.unfit = false
				}
				if a.settingsButton(c.Key("replace"), "Replace manifest", setDanger, false) {
					cr.manifest = cr.generated()
					a.pgOpCreateReview(cr)
				}
			})
			return
		}
		ui.Scroll(c.Key("form")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(14).MinWidth(0).Children(func() { a.pgOpCreateForm(c, p, cr) })
		})
		dialogFoot(c, p, func() {
			ui.Row(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				if issue != "" {
					setHint(c, p, issue)
				}
			})
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
				close()
			}
			if a.settingsButton(c.Key("review"), "Review manifest", setBrand, issue != "") {
				text := cr.generated()
				if cr.manifest != "" {
					updated, ok := pgRecUpdateYAML(cr.manifest, cr.fields)
					if !ok {
						cr.unfit = true
						return
					}
					text = updated
				}
				cr.manifest = text
				a.pgOpCreateReview(cr)
			}
		})
	})
	if !open && a.cnpgOps.create == cr {
		a.cnpgOps.create = nil
	}
}

func (a *App) pgOpCreateForm(c *ui.Context, p *palette, cr *pgOpCreate) {
	f := &cr.fields
	setText(c, p, "Create a PostgreSQL Cluster with the placement and resources below, then review the exact manifest.")
	if cr.manifest != "" {
		ui.Column(c.Key("draft")).Gap(8).MinWidth(0).Children(func() {
			if pgRecDraft(cr.manifest) == nil {
				setSmall(c, p, "The current YAML cannot be represented by these fields. Rebuilding from setup requires confirmation.")
			}
			ui.Row(c).Children(func() {
				if a.settingsButton(c.Key("continue"), "Continue editing current YAML", setSecondary, false) {
					a.pgOpCreateReview(cr)
				}
			})
		})
	}
	pair := func(key string, body func()) {
		ui.Row(c.Key(key)).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(body)
	}
	// What can be picked is offered; a name Radar could not list is typed.
	named := func(label string, v *string, known []string, placeholder string, optional bool) {
		if len(known) == 0 {
			pgRecInput(c, p, label, v, placeholder, false)
			return
		}
		opts := make([]field.SelectOption, 0, len(known)+1)
		if optional {
			opts = append(opts, field.SelectOption{Value: "", Label: placeholder})
		}
		listed := *v == ""
		for _, k := range known {
			opts = append(opts, field.SelectOption{Value: k, Label: k})
			listed = listed || k == *v
		}
		if !listed {
			opts = append(opts, field.SelectOption{Value: *v, Label: *v})
		}
		pgRecLabelled(c, p, label, func() {
			field.Select(c.Key("pick"), v, field.SelectProps{Options: opts, Placeholder: placeholder}).Label(label).FillWidth()
		})
	}
	pair("who", func() {
		pgRecInput(c, p, "Cluster name", &f.name, "orders-db", false)
		named("Namespace", &f.namespace, cr.spaces, "Choose a namespace", false)
	})
	pair("size", func() {
		pgRecInput(c, p, "Instances", &f.instances, "1", false)
		pgRecInput(c, p, "Data volume size · per instance", &f.size, "20Gi", false)
	})
	setHint(c, p, "One instance is the primary; the others are standbys. Choose storage for the data you expect to keep.")
	optedOut := false
	if m := pgRecDraft(cr.manifest); m != nil {
		v, set := dig(m, "spec", "storage", "pvcTemplate", "storageClassName").(string)
		optedOut = set && v == ""
	}
	pair("with", func() {
		named("Storage class · optional", &f.storageClass, cr.classes, cond(optedOut, "No default class", "Cluster default"), true)
		pgRecInput(c, p, "PostgreSQL image · optional", &f.image, "Operator default", false)
	})
	if optedOut && f.storageClass == "" {
		setHint(c, p, "The PVC template opts out of the default class. Keep empty to preserve that choice, or choose a class.")
	}
	setHint(c, p, "Leave the image empty to use the one selected by the operator.")
	if cr.spacesErr != nil || cr.classesErr != nil {
		setHint(c, p, cond(cr.spacesErr != nil, "Namespace suggestions could not be read. ", "")+cond(cr.classesErr != nil, "Storage class suggestions could not be read. ", "")+
			"You can enter names directly; access and configuration are checked at manifest review.")
	}
	pgOpLines(c, p, "note", []string{"An existing Cluster will not be updated. This does not change the namespace filter.",
		"The new Cluster starts without backups or WAL archiving. Its Backups tab guides the next step."}, false)
}

// ---- The report bundle

type pgOpReport struct {
	t       cnpgTarget
	context string

	logs, query bool
	tail        string
	busy        bool
	err         error
}

var pgOpReportHolds = []string{
	"The Cluster, its instance and Job Pods, Jobs and PersistentVolumeClaims",
	"Events about those objects",
	"Backups, ScheduledBackups and Poolers of this cluster, and the ObjectStore it uses",
	"Operator and plugin versions and readiness",
	"The live instance and storage snapshots Radar shows (instance manager status, selected exporter metrics)",
	"report.json: what was read, what was skipped and why, and the Secrets referenced (names only)",
}

// CNPGReport is the zip of what the Cluster looks like now.
func (c *Client) CNPGReport(ctx context.Context, namespace, name string, logs, queryText bool, tail string) ([]byte, error) {
	q := url.Values{}
	if logs {
		q.Set("logs", "true")
		q.Set("tailLines", tail)
		if queryText {
			q.Set("queryText", "true")
		}
	}
	var raw rawOut
	err := c.sendTimeout(ctx, 3*time.Minute, http.MethodGet, cnpgPath("clusters", namespace, name)+"/report", q, nil, &raw)
	return raw.data, err
}

func (a *App) downloadPGReport(r *pgOpReport) {
	if a.SaveText == nil || r.busy {
		return
	}
	r.busy, r.err = true, nil
	logs, query, tail := r.logs, r.logs && r.query, r.tail
	go func() {
		data, err := a.client.CNPGReport(context.Background(), r.t.Namespace, r.t.Name, logs, query, tail)
		path := ""
		if err == nil {
			path, err = a.SaveText(fmt.Sprintf("cnpg-report-%s-%s-%s.zip", r.t.Namespace, r.t.Name, time.Now().UTC().Format("20060102-150405")), string(data))
		}
		a.post(func() {
			r.busy, r.err = false, err
			if err != nil {
				log.Printf("[nativeui] Failed to download the report of Cluster %s/%s: %v", r.t.Namespace, r.t.Name, err)
				return
			}
			if path == "" {
				return // the user cancelled where to save it
			}
			a.notice = "Report saved to " + path
			if a.cnpgOps.report == r {
				a.cnpgOps.report = nil
			}
		})
	}()
}

func (a *App) pgOpReportView(c *ui.Context) {
	r := a.cnpgOps.report
	if r == nil {
		return
	}
	if r.context != a.context || a.switching() {
		a.cnpgOps.report = nil
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("cnpg-report"), p, "Download a report bundle", 600, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Download a report bundle", "Cluster "+r.t.Namespace+"/"+r.t.Name+" · context "+r.context, close)
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(12).MinWidth(0).Children(func() {
				setText(c, p, "Read-only: a zip of what this cluster looks like now, for a support ticket or a colleague. Everything is read with your permissions; what you cannot read is listed in report.json instead.")
				for i, s := range pgOpReportHolds {
					ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
						ui.Text(c, "•").FontSize(12).TextColor(p.Text3)
						ui.Text(c, s).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
					})
				}
				ui.Column(c.Key("options")).Gap(8).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0).Children(func() {
					choice.Checkbox(c.Key("logs"), &r.logs, "Include Pod logs", choice.CheckboxProps{}).Disabled(r.busy)
					pgOpUnder(c, p, "Every container of the instance and Job Pods, plus the previous run of restarted containers. Needs get pods/log.")
					if !r.logs {
						return
					}
					ui.Row(c.Key("tail")).Gap(8).PaddingLeft(24).AlignItems(ui.Center).Children(func() {
						setSmall(c, p, "Last")
						opts := []field.SelectOption{{Value: "200", Label: "200"}, {Value: "1000", Label: "1,000"}, {Value: "5000", Label: "5,000"}, {Value: "10000", Label: "10,000"}}
						ui.Box(c).Width(96).Children(func() {
							field.Select(c, &r.tail, field.SelectProps{Options: opts, Size: theme.Small}).Label("Lines per container").FillWidth()
						})
						setSmall(c, p, "lines per container (at most 2 MiB each)")
					})
					ui.Column(c.Key("query")).Gap(4).PaddingLeft(24).MinWidth(0).Children(func() {
						choice.Checkbox(c, &r.query, "Keep query text", choice.CheckboxProps{}).Disabled(r.busy)
						pgOpUnder(c, p, "Without this, statements and bind parameters in PostgreSQL log records are replaced. Query text can contain personal or secret data.")
					})
				})
				pgOpLines(c, p, "note", []string{
					"Secret objects are never read. Inline connection passwords and initialization and import SQL are withheld. Included logs are redacted for recognisable secrets on a best-effort basis; review them before sharing.",
					"The bundle is capped at 32 MiB; anything past that is listed as skipped.",
				}, false)
				if r.err != nil {
					overviewAlert(c, p, &Alert{Tone: ToneUnhealthy, Title: "The report could not be downloaded", Text: r.err.Error()})
				}
			})
		})
		dialogFoot(c, p, func() {
			ui.Row(c).Grow(1).Children(func() {
				if r.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
			})
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, r.busy) {
				close()
			}
			if a.settingsButton(c.Key("download"), cond(r.busy, "Building…", "Download"), setBrand, r.busy || a.SaveText == nil) {
				a.downloadPGReport(r)
			}
		})
	})
	if !open && !r.busy && a.cnpgOps.report == r {
		a.cnpgOps.report = nil
	}
}
