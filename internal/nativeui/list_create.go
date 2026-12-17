package nativeui

import (
	"context"
	"fmt"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
)

// applyOptions is how YAML is written: created or applied over what is there,
// taking over the fields other managers own when forced.
type applyOptions struct {
	create bool
	force  bool
}

func (o applyOptions) mode() string { return cond(o.create, "create", "apply") }

// createDialog writes new objects from YAML, after a dry run the user reads.
type createDialog struct {
	item KindItem
	code *editor.State
	base string // what the editor started with
	file string
	opts applyOptions
	// copyOf is the object this starts as a copy of.
	copyOf string
	assist *yamlAssist

	// A guide that hands over the manifest it built names the dialog, keeps it
	// to creating, takes edits back and follows what was created.
	title     string
	locked    bool
	backLabel string
	back      func(yaml string)
	created   func(res []ApplyResult, yaml string)

	busy bool
	err  error

	review       *Preview
	reviewed     string
	reviewedOpts applyOptions
	docs         []*editor.State // each document as the server would store it
	at           int

	// What a refused write had already created.
	partial []ApplyResult
	// A file waiting for the user to let it replace what they typed.
	pending *pickedFile
}

type pickedFile struct{ name, text string }

func yamlBuffer(text string) *editor.Buffer {
	buf := editor.NewBuffer(text)
	buf.SetLanguage(editor.LanguageFor("resource.yaml"))
	return buf
}

func (a *App) startCreate(item KindItem) { a.startCreateWith(item, skeletonYAML(item)) }

func (a *App) startCreateWith(item KindItem, text string) {
	d := &createDialog{item: item, base: text, code: &editor.State{Buffer: yamlBuffer(text)}}
	d.assist = a.assistYAML(d.code)
	a.creating = d
}

const maxYAMLFile = 6 << 20 // what the server takes

func checkYAMLFile(name, text string) error {
	lower := strings.ToLower(name)
	switch {
	case !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml"):
		return fmt.Errorf("%s is not a YAML file. Choose a .yaml or .yml file", name)
	case len(text) > maxYAMLFile:
		return fmt.Errorf("%s is larger than the 6 MiB limit", name)
	case strings.TrimSpace(text) == "":
		return fmt.Errorf("%s is empty", name)
	case !utf8.ValidString(text):
		return fmt.Errorf("%s is not a text file", name)
	}
	return nil
}

func (a *App) importYAML(d *createDialog) {
	if a.OpenText == nil || d.busy {
		return
	}
	go func() {
		name, text, err := a.OpenText()
		a.post(func() {
			if a.creating != d || (name == "" && err == nil) {
				return
			}
			if err == nil {
				err = checkYAMLFile(name, text)
			}
			if d.err = err; err != nil {
				return
			}
			f := &pickedFile{name, text}
			if now := d.code.Buffer.String(); now != d.base && strings.TrimSpace(now) != "" {
				d.pending = f
				return
			}
			a.takeFile(d, f)
		})
	}()
}

func (a *App) takeFile(d *createDialog, f *pickedFile) {
	d.code = &editor.State{Buffer: yamlBuffer(f.text)}
	d.assist = a.assistYAML(d.code)
	d.base, d.file, d.pending = f.text, f.name, nil
}

func (a *App) reviewCreate(d *createDialog) {
	if d.busy {
		return
	}
	text := d.code.Buffer.String()
	if strings.TrimSpace(text) == "" {
		d.err = fmt.Errorf("YAML content is required")
		return
	}
	opts := d.opts
	opts.force = opts.force && !opts.create
	a.askCreateReview(d, text, opts, nil)
}

// askCreateReview dry-runs the YAML. after is the error that made the last
// review out of date, kept beside the new one.
func (a *App) askCreateReview(d *createDialog, text string, opts applyOptions, after error) {
	d.busy, d.err = true, after
	go func() {
		p, err := a.client.PreviewYAML(context.Background(), text, opts)
		a.post(func() {
			if a.creating != d {
				return
			}
			d.busy = false
			if err != nil {
				// The review on screen is out of date, so it can't stay.
				d.review = nil
				if after == nil {
					d.err = err
				}
				return
			}
			d.review, d.reviewed, d.reviewedOpts, d.at = &p, text, opts, 0
			d.docs = make([]*editor.State, len(p.Documents))
			for i, doc := range p.Documents {
				d.docs[i] = &editor.State{Buffer: yamlBuffer(doc.PredictedYAML), ReadOnly: true, DiffBase: yamlBuffer(doc.BaselineYAML)}
			}
		})
	}()
}

func (a *App) applyCreate(d *createDialog) {
	if d.busy || !reviewAccepted(d.review) {
		return
	}
	d.busy, d.err = true, nil
	text, opts, review := d.reviewed, d.reviewedOpts, *d.review
	go func() {
		res, err := a.client.ApplyYAML(context.Background(), text, review, opts)
		a.post(func() {
			if a.creating != d {
				return
			}
			d.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to %s YAML: %v", opts.mode(), err)
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				if made := madeBefore(err, opts); len(made) > 0 {
					// Those exist now, so creating them again would fail.
					d.partial = append(d.partial, made...)
					d.opts.create = false
					d.review, d.err = nil, err
					a.reloadList()
					return
				}
				a.askCreateReview(d, text, opts, err)
				return
			}
			a.creating = nil
			a.notice = createdNotice(res, opts)
			a.reloadList()
			a.loadCounts()
			if len(res) == 0 {
				return
			}
			if d.created != nil {
				d.created(res, text)
				return
			}
			if item, ok := a.catalog.ForRef(res[0].Kind, apiGroup(res[0].APIVersion)); ok {
				if item.ID() != a.item.ID() {
					a.openKind(item)
				}
				a.openDetail(item, res[0].Namespace, res[0].Name)
			}
		})
	}()
}

// madeBefore is what a write of several documents created before the one
// that failed.
func madeBefore(err error, opts applyOptions) []ApplyResult {
	var out []ApplyResult
	for _, r := range appliedResults(err) {
		if opts.create || r.Created {
			out = append(out, r)
		}
	}
	return out
}

func createdNotice(res []ApplyResult, opts applyOptions) string {
	word := cond(opts.create, "Created", "Applied")
	msg := fmt.Sprintf("%s %d resources", word, len(res))
	if len(res) == 1 {
		msg = word + " " + res[0].Kind + " " + strings.TrimPrefix(res[0].Namespace+"/"+res[0].Name, "/")
	}
	var warns []string
	for _, r := range res {
		warns = append(warns, r.Warnings...)
	}
	if len(warns) > 0 {
		msg += " (warnings: " + strings.Join(warns, "; ") + ")"
	}
	return msg
}
