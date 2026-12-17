package nativeui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/skyhook-io/radar/internal/server"
)

const (
	actStopWorkflow   = "stop-workflow"
	actSubmitTemplate = "submit-template"
)

func shutdownOf(wf map[string]any) string { return str(wf, "spec", "shutdown") }

// runEnded is whether a Workflow's own phase says it is over.
func runEnded(wf map[string]any) bool {
	phase := str(wf, "status", "phase")
	return phase == "Succeeded" || failedPhase(phase)
}

// stopState is what stopping can still do for a Workflow: "" for one that
// ended or already ends at once, else "running" or "stopping".
func stopState(wf map[string]any) string {
	group, _, _ := strings.Cut(str(wf, "apiVersion"), "/")
	if str(wf, "kind") != "Workflow" || group != "argoproj.io" || dig(wf, "metadata", "deletionTimestamp") != nil || runEnded(wf) {
		return ""
	}
	switch shutdownOf(wf) {
	case "Terminate":
		return ""
	case "Stop":
		return "stopping"
	}
	return "running"
}

// workflowStop is the open confirmation to end one run. It keeps the mode it
// opened in, so a refresh cannot turn a reviewed Stop into Terminate.
type workflowStop struct {
	uid, namespace, name, started string
	stopping, suspended, busy     bool
	how                           string
	err                           error
}

func (a *App) openStop(wf map[string]any) {
	state := stopState(wf)
	if state == "" {
		return
	}
	suspended, _ := dig(wf, "spec", "suspend").(bool)
	a.stopping = &workflowStop{uid: str(wf, "metadata", "uid"), namespace: str(wf, "metadata", "namespace"), name: str(wf, "metadata", "name"),
		started: str(wf, "status", "startedAt"), stopping: state == "stopping", suspended: suspended, how: cond(state == "stopping", "Terminate", "Stop")}
}

// workflowNow is the Workflow as the open page last read it.
func (a *App) workflowNow(ns, name string) map[string]any {
	d := a.detail
	if d == nil {
		return nil
	}
	objs := []map[string]any{d.read.Resource}
	if d.batch != nil {
		objs = append(objs, d.batch.run.data)
	}
	for _, o := range objs {
		if str(o, "kind") == "Workflow" && str(o, "metadata", "namespace") == ns && str(o, "metadata", "name") == name {
			return o
		}
	}
	return nil
}

// outlived is whether the reviewed run ended, or started over: `argo retry`
// keeps the object, so a new start time is what marks another attempt.
func (a *App) outlived(dl *workflowStop) bool {
	wf := a.workflowNow(dl.namespace, dl.name)
	if wf == nil {
		return true
	}
	at := str(wf, "status", "startedAt")
	if dl.started == "" {
		dl.started = at
	}
	return stopState(wf) == "" || str(wf, "metadata", "uid") != dl.uid || at != dl.started
}

func (a *App) sendStop(dl *workflowStop) {
	if dl.busy {
		return
	}
	dl.busy, dl.err = true, nil
	how := dl.how
	go func() {
		var out server.WorkflowStopResponse
		err := a.client.send(context.Background(), http.MethodPost, objectPath("/workflows", dl.namespace, dl.name)+"/stop", nil,
			server.WorkflowStopRequest{UID: dl.uid, Strategy: how}, &out)
		a.post(func() {
			dl.busy = false
			switch {
			case err == nil:
				a.sayStopped(how, out)
			case errorCode(err) == "workflow_finished":
				a.notice = "Workflow already finished. Nothing was stopped."
			default:
				log.Printf("[nativeui] Failed to stop Workflow %s/%s: %v", dl.namespace, dl.name, err)
				if errorCode(err) == "workflow_replaced" {
					err = errors.New("A different Workflow now has this name, so nothing was stopped. Open it again to review the current run.")
				}
				dl.err = err
				a.rereadRuns()
				return
			}
			if a.stopping == dl {
				a.stopping = nil
			}
			a.rereadRuns()
		})
	}()
}

func (a *App) sayStopped(how string, r server.WorkflowStopResponse) {
	switch {
	case r.Shutdown != how && (r.Shutdown != "Terminate" || r.Changed):
		a.toast = "Kubernetes accepted the change but stored no shutdown, so the Workflow keeps running. An admission policy may have removed it."
		if r.Shutdown != "" {
			a.toast = fmt.Sprintf("Kubernetes accepted the change but stored shutdown %q. An admission policy may have changed it.", r.Shutdown)
		}
	case !r.Changed:
		a.notice = "Workflow is already " + cond(r.Shutdown == "Terminate", "terminating", "stopping")
	case r.Shutdown == "Stop":
		a.notice = "Stop requested. Argo ends the running steps, then runs the exit handlers."
	default:
		a.notice = "Terminate requested. Argo ends the running steps, including any exit handler, and starts no more."
	}
}

// rereadRuns reads the open page again after a run changed.
func (a *App) rereadRuns() {
	if d := a.detail; d != nil && runsKind(d.item) {
		a.loadDetail()
	}
	a.reloadList()
}

// templateParam is one value a WorkflowTemplate asks for when it is
// submitted, read as Argo reads a Workflow's arguments. Mirrors
// workflowArguments in internal/server/workflow_template_submit.go.
type templateParam struct {
	name, about, from string
	fallback          *string // the template's own value
	required          bool
	enum              []string
	value             string
}

func templateParams(template map[string]any) []*templateParam {
	var out []*templateParam
	add := func(params []map[string]any, argument bool) {
		for _, x := range named(params) {
			name, enum := str(x, "name"), texts(x, "enum")
			if i := slices.IndexFunc(out, func(p *templateParam) bool { return p.name == name }); i >= 0 {
				// An argument feeds the entrypoint input of the same name, so
				// the input's choices bind it too.
				if len(out[i].enum) == 0 {
					out[i].enum = enum
				}
				continue
			}
			out = append(out, templateParamOf(x, argument))
		}
	}
	add(list(template, "spec", "arguments", "parameters"), true)
	if entry := str(template, "spec", "entrypoint"); entry != "" {
		for _, t := range list(template, "spec", "templates") {
			if str(t, "name") == entry {
				add(list(t, "inputs", "parameters"), false)
				break
			}
		}
	}
	return out
}

func templateParamOf(x map[string]any, argument bool) *templateParam {
	p := &templateParam{name: str(x, "name"), about: str(x, "description"), enum: texts(x, "enum")}
	value, config := x["value"] != nil, dig(x, "valueFrom", "configMapKeyRef") != nil
	deflt := !argument && x["default"] != nil
	p.required = !value && !deflt && !config
	if argument && len(p.enum) > 0 {
		// Argo wants a literal for an argument with an enum.
		p.required = !value
	}
	switch {
	case !argument && config:
		// A literal sent here would replace the reference.
	case value:
		s := plainValue(x["value"])
		p.fallback = &s
	case deflt:
		s := plainValue(x["default"])
		p.fallback = &s
	}
	if config && !p.required {
		p.from = "a ConfigMap"
		if cm, key := str(x, "valueFrom", "configMapKeyRef", "name"), str(x, "valueFrom", "configMapKeyRef", "key"); cm != "" && key != "" {
			p.from = "ConfigMap " + cm + ", key " + key
		}
	}
	if p.fallback != nil {
		p.value = *p.fallback
	}
	return p
}

const paramRequired = "Required."

func (p *templateParam) problem() string {
	switch {
	case p.required && p.value == "":
		return paramRequired
	case len(p.enum) > 0 && (p.value != "" || p.fallback != nil) && !slices.Contains(p.enum, p.value):
		return "One of " + strings.Join(p.enum, ", ") + "."
	}
	return ""
}

var dnsSubdomain = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

func workflowNameProblem(name string) string {
	switch {
	case name == "":
		return ""
	case len(name) > 63:
		return "At most 63 characters: Argo copies the name into labels on the run's Pods."
	case !dnsSubdomain.MatchString(name):
		return "Use lowercase letters, digits, '-' and '.', starting and ending with a letter or digit."
	}
	return ""
}

// templateSubmit is the open form that runs a template, with the template as
// it was when the form opened.
type templateSubmit struct {
	namespace, name, entry string
	account, instance      string
	params                 []*templateParam
	runName                string
	busy, unsure           bool
	err                    error
}

func (a *App) openSubmit(template map[string]any) {
	a.submitting = &templateSubmit{namespace: str(template, "metadata", "namespace"), name: str(template, "metadata", "name"),
		entry: str(template, "spec", "entrypoint"), account: str(template, "spec", "serviceAccountName"),
		instance: strMap(template, "metadata", "labels")["workflows.argoproj.io/controller-instanceid"], params: templateParams(template)}
}

// request is what is sent: every field with a value, and every field whose
// template has one, so what was reviewed is what runs.
func (s *templateSubmit) request() server.WorkflowTemplateSubmitRequest {
	out := server.WorkflowTemplateSubmitRequest{Name: strings.TrimSpace(s.runName), Parameters: map[string]*string{}}
	for _, p := range s.params {
		if v := p.value; v != "" || p.fallback != nil {
			out.Parameters[p.name] = &v
		}
	}
	return out
}

// unready is why the form cannot be sent yet.
func (s *templateSubmit) unready() string {
	missing, wrong := 0, 0
	for _, p := range s.params {
		switch p.problem() {
		case "":
		case paramRequired:
			missing++
		default:
			wrong++
		}
	}
	switch {
	case s.entry == "":
		return "This template has no entrypoint, so a Workflow that references it cannot start. It is meant to be called from other workflows."
	case workflowNameProblem(strings.TrimSpace(s.runName)) != "":
		return "Use a valid run name"
	case missing == 1:
		return "Fill in the required parameter"
	case missing > 1:
		return fmt.Sprintf("Fill in %d required parameters", missing)
	case wrong > 0:
		return "Choose an allowed value"
	}
	return ""
}

// unsureOutcome is a failure that does not say whether the Workflow was made.
func unsureOutcome(err error) bool {
	s := errorStatus(err)
	return s == 0 || s == http.StatusRequestTimeout || s >= 500
}

func (a *App) sendSubmit(s *templateSubmit) {
	if s.busy || s.unsure || s.unready() != "" {
		return
	}
	s.busy, s.err = true, nil
	body := s.request()
	go func() {
		var out server.WorkflowTemplateSubmitResponse
		err := a.client.send(context.Background(), http.MethodPost, objectPath("/workflowtemplates", s.namespace, s.name)+"/submit", nil, body, &out)
		a.post(func() {
			s.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to submit WorkflowTemplate %s/%s: %v", s.namespace, s.name, err)
				s.err, s.unsure = err, unsureOutcome(err)
				if s.unsure {
					a.rereadRuns()
				}
				return
			}
			a.notice = "Workflow submitted " + out.Namespace + "/" + out.Name
			if a.submitting == s {
				a.submitting = nil
			}
			a.rereadRuns()
		})
	}()
}

func (a *App) mayStopWorkflows(ns string) bool {
	caps := a.capsFor(ns)
	return caps == nil || caps.WorkloadWrites.Workflows
}

// workflowActions are what the Actions menu offers for Argo's kinds.
func (a *App) workflowActions(d *detailState) []actionItem {
	obj := d.read.Resource
	if d.item.Group != "argoproj.io" {
		return nil
	}
	if state := stopState(obj); state != "" && a.mayStopWorkflows(d.namespace) {
		return []actionItem{{Verb: actStopWorkflow, Label: cond(state == "stopping", "Terminate…", "Stop…"), Danger: true}}
	}
	if d.item.Kind != "WorkflowTemplate" || dig(obj, "metadata", "deletionTimestamp") != nil {
		return nil
	}
	if caps := a.capsFor(d.namespace); caps != nil && !caps.WorkloadWrites.CreateWorkflows {
		return nil
	}
	return []actionItem{{Verb: actSubmitTemplate, Label: "Submit…"}}
}
