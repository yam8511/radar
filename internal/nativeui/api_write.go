package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// rawBody is a request body sent as it is, as apply takes YAML text.
type rawBody struct {
	data        []byte
	contentType string
}

// IsContextChanged reports a write the server refused because another
// cluster is serving than the one the window last saw.
func IsContextChanged(err error) bool {
	return errorCode(err) == "context_changed"
}

func errorCode(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// PreviewDocument is one document of a server dry-run review
// (internal/server/yaml_preview.go).
type PreviewDocument struct {
	Index                   int      `json:"index"`
	Status                  string   `json:"status"` // accepted, rejected, unavailable
	APIVersion              string   `json:"apiVersion"`
	Kind                    string   `json:"kind"`
	Namespace               string   `json:"namespace"`
	Name                    string   `json:"name"`
	Action                  string   `json:"action"` // create, update, unknown
	BaselineYAML            string   `json:"baselineYaml"`
	PredictedYAML           string   `json:"predictedYaml"`
	Warnings                []string `json:"warnings"`
	Error                   string   `json:"error"`
	ReviewedResourceVersion string   `json:"reviewedResourceVersion"`
	Redacted                bool     `json:"redacted"`
}

type Preview struct {
	Documents []PreviewDocument `json:"documents"`
	NonAtomic bool              `json:"nonAtomic"`
	Context   string            `json:"context"`
}

// PreviewApply asks the server what applying yaml would do, by server-side
// dry run, without changing anything.
func (c *Client) PreviewApply(ctx context.Context, yaml string) (Preview, error) {
	return c.PreviewYAML(ctx, yaml, applyOptions{})
}

func (c *Client) PreviewYAML(ctx context.Context, yaml string, opts applyOptions) (Preview, error) {
	var out Preview
	err := c.send(ctx, http.MethodPost, "/resources/preview", nil, map[string]any{"yaml": yaml, "mode": opts.mode(), "force": opts.force}, &out)
	return out, err
}

type ApplyResult struct {
	Name       string   `json:"name"`
	Namespace  string   `json:"namespace"`
	Kind       string   `json:"kind"`
	APIVersion string   `json:"apiVersion"`
	Created    bool     `json:"created"`
	Action     string   `json:"action"`
	Warnings   []string `json:"warnings"`
}

// Apply server-side applies yaml as reviewed: the server refuses it when the
// context or any reviewed object changed since the review.
func (c *Client) Apply(ctx context.Context, yaml string, p Preview) ([]ApplyResult, error) {
	return c.ApplyYAML(ctx, yaml, p, applyOptions{})
}

func (c *Client) ApplyYAML(ctx context.Context, yaml string, p Preview, opts applyOptions) ([]ApplyResult, error) {
	q := url.Values{}
	q.Set("mode", opts.mode())
	if opts.force {
		q.Set("force", "true")
	}
	if p.Context != "" {
		q.Set("reviewedContext", p.Context)
	}
	versions := map[string]string{}
	for _, d := range p.Documents {
		if d.Action == "create" || d.ReviewedResourceVersion != "" {
			versions[strconv.Itoa(d.Index)] = d.ReviewedResourceVersion
		}
	}
	if len(versions) > 0 {
		data, err := json.Marshal(versions)
		if err != nil {
			return nil, err
		}
		q.Set("reviewedVersions", string(data))
	}
	var out []ApplyResult
	err := c.send(ctx, http.MethodPost, "/resources/apply", q, rawBody{data: []byte(yaml), contentType: "text/plain"}, &out)
	return out, err
}

// appliedResults are the documents a refused apply had already written.
func appliedResults(err error) []ApplyResult {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Applied
	}
	return nil
}

type DeleteResult struct {
	DeletionTimestamp string   `json:"deletionTimestamp"`
	PendingFinalizers []string `json:"pendingFinalizers"`
	ObservationError  string   `json:"observationError"`
}

// Delete deletes the object the user reviewed: with its uid and
// resourceVersion as preconditions, an object changed or recreated since
// is left alone (409).
func (c *Client) Delete(ctx context.Context, item KindItem, namespace, name, uid, resourceVersion string) (DeleteResult, error) {
	q := url.Values{}
	if g := item.groupParam(); g != "" {
		q.Set("group", g)
	}
	if uid != "" {
		q.Set("uid", uid)
	}
	if resourceVersion != "" {
		q.Set("resourceVersion", resourceVersion)
	}
	ns := namespace
	if ns == "" {
		ns = "_"
	}
	var out DeleteResult
	err := c.send(ctx, http.MethodDelete, "/resources/"+item.Resource+"/"+url.PathEscape(ns)+"/"+url.PathEscape(name), q, nil, &out)
	return out, err
}

func workloadPath(item KindItem, namespace, name, verb string) string {
	return "/workloads/" + item.Resource + "/" + url.PathEscape(namespace) + "/" + url.PathEscape(name) + "/" + verb
}

func (c *Client) Scale(ctx context.Context, item KindItem, namespace, name string, replicas int) error {
	return c.send(ctx, http.MethodPost, workloadPath(item, namespace, name, "scale"), nil, map[string]int{"replicas": replicas}, nil)
}

type RestartResult struct {
	RestartedAt string `json:"restartedAt"`
	Changed     bool   `json:"changed"`
}

// Restart restarts the workload the user reviewed, by its uid.
func (c *Client) Restart(ctx context.Context, item KindItem, namespace, name, uid string) (RestartResult, error) {
	var out RestartResult
	err := c.send(ctx, http.MethodPost, workloadPath(item, namespace, name, "restart"), nil, map[string]string{"uid": uid}, &out)
	return out, err
}

type Revision struct {
	Number      int64  `json:"number"`
	CreatedAt   string `json:"createdAt"`
	Image       string `json:"image"`
	IsCurrent   bool   `json:"isCurrent"`
	Replicas    int    `json:"replicas"`
	ChangeCause string `json:"changeCause"`
}

func (c *Client) Revisions(ctx context.Context, item KindItem, namespace, name string) ([]Revision, error) {
	var out []Revision
	err := c.do(ctx, http.MethodGet, workloadPath(item, namespace, name, "revisions"), nil, &out)
	return out, err
}

func (c *Client) Rollback(ctx context.Context, item KindItem, namespace, name string, revision int64) error {
	return c.send(ctx, http.MethodPost, workloadPath(item, namespace, name, "rollback"), nil, map[string]int64{"revision": revision}, nil)
}

// SetPaused pauses or resumes a Deployment's rollout.
func (c *Client) SetPaused(ctx context.Context, item KindItem, namespace, name string, paused bool) error {
	verb := "resume"
	if paused {
		verb = "pause"
	}
	return c.send(ctx, http.MethodPost, workloadPath(item, namespace, name, verb), nil, nil, nil)
}

// SetCordoned cordons or uncordons a node.
func (c *Client) SetCordoned(ctx context.Context, node string, cordoned bool) error {
	verb := "uncordon"
	if cordoned {
		verb = "cordon"
	}
	return c.send(ctx, http.MethodPost, "/nodes/"+url.PathEscape(node)+"/"+verb, nil, nil, nil)
}

type DrainOptions struct {
	DeleteEmptyDirData bool `json:"deleteEmptyDirData"`
	Force              bool `json:"force"`
}

type DrainPod struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Outcome   string `json:"outcome"` // evict, skip, may-block
	Reason    string `json:"reason"`
	EmptyDir  bool   `json:"emptyDir"`
}

type DrainPlan struct {
	Summary struct {
		Evict    int `json:"evict"`
		Skip     int `json:"skip"`
		MayBlock int `json:"mayBlock"`
	} `json:"summary"`
	Pods     []DrainPod `json:"pods"`
	PDBError string     `json:"pdbError"`
}

// DrainPlan estimates what draining would do, changing nothing.
func (c *Client) DrainPlan(ctx context.Context, node string, opts DrainOptions) (DrainPlan, error) {
	var out DrainPlan
	err := c.send(ctx, http.MethodPost, "/nodes/"+url.PathEscape(node)+"/drain-plan", nil, opts, &out)
	return out, err
}

type DrainResult struct {
	EvictedPods     []string `json:"evictedPods"`
	Errors          []string `json:"errors"`
	Outcome         string   `json:"outcome"` // complete, incomplete, unconfirmed, started
	PendingPods     []string `json:"pendingPods"`
	UnconfirmedPods []string `json:"unconfirmedPods"`
}

// Drain cordons the node and evicts its pods, waiting until they are gone.
// The server waits up to two minutes, longer than reads are given.
func (c *Client) Drain(ctx context.Context, node string, opts DrainOptions) (DrainResult, error) {
	var out DrainResult
	err := c.sendTimeout(ctx, 5*time.Minute, http.MethodPost, "/nodes/"+url.PathEscape(node)+"/drain", nil, opts, &out)
	return out, err
}
