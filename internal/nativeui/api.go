package nativeui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/skyhook-io/radar/internal/k8s"
	"github.com/skyhook-io/radar/pkg/hpadiag"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// Client reads Radar's REST API by calling the server's handler inside this
// process. The native window is one more client of the same routes the web UI
// uses, so RBAC, coverage and context-switch rules stay in one place and no
// socket is involved.
type Client struct {
	// host is the address the server is bound to. The handler's host guard
	// answers a loopback-only Radar only when the request names a loopback
	// host, as a browser on this machine does.
	host    string
	handler http.Handler
	timeout time.Duration
	// connID is the connection the window last saw serving (connectionId of
	// /api/connection); writes name it.
	connID atomic.Value
}

func NewClient(h http.Handler, host string) *Client {
	return &Client{handler: h, host: host, timeout: 60 * time.Second}
}

// APIError is a non-2xx answer: the server's {"error": "..."} message and its
// status, kept apart so the UI can tell "not connected yet" (503) from denial.
type APIError struct {
	Status  int
	Message string
	Code    string
	// Completed are the writes an operation made before the one that failed.
	Completed []string
	// ErrorType is the server's class of a failed connection.
	ErrorType string
	// Limit and Context come with an investigation refused for want of a slot:
	// how many run at once, and the cluster it was asked in.
	Limit   int
	Context string
	// Applied are the documents written before the one that failed.
	Applied []ApplyResult
	// Body is the answer as sent, for the fields a route adds to its errors.
	Body []byte
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return e.Message
}

func IsUnavailable(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusServiceUnavailable
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, out any) error {
	return c.send(ctx, method, path, query, nil, out)
}

// send is do with a JSON body. Every request that is not a read names the
// connection the window last saw, so a write meant for one cluster is refused
// (409 context_changed) once another is serving, rather than landing there.
func (c *Client) send(ctx context.Context, method, path string, query url.Values, body, out any) error {
	return c.sendTimeout(ctx, c.timeout, method, path, query, body, out)
}

func (c *Client) sendTimeout(ctx context.Context, timeout time.Duration, method, path string, query url.Values, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target := "/api" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	contentType := "application/json"
	switch b := body.(type) {
	case nil:
	case rawBody:
		reader, contentType = bytes.NewReader(b.data), b.contentType
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req := httptest.NewRequestWithContext(ctx, method, target, reader)
	req.Host = c.host
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	// The handler's same-origin guard treats a request the user started
	// inside the app as same-origin.
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if ctx.Value(automaticKey{}) != nil {
		req.Header.Set("X-Radar-Request-Origin", "auto")
	}
	if method != http.MethodGet {
		if id := c.ConnectionID(); id != "" {
			req.Header.Set(connectionHeader, id)
		}
	}
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	res := rec.Result()
	defer res.Body.Close()
	respBody, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var payload struct {
			Error     string `json:"error"`
			ErrorCode string `json:"error_code"`
			// The Helm handlers spell it this way.
			HelmCode  string `json:"errorCode"`
			ErrorType string `json:"errorType"`
			// An investigation refused for want of a slot says why here.
			Code    string `json:"code"`
			Limit   int    `json:"limit"`
			Context string `json:"context"`
			// Apply lists what it wrote here; other routes use the name for
			// something else.
			Results json.RawMessage `json:"results"`
			// What a CloudNativePG operation had written when it failed.
			Completed []string `json:"completed"`
		}
		_ = json.Unmarshal(respBody, &payload)
		msg := payload.Error
		if msg == "" {
			msg = strings.TrimSpace(string(respBody))
		}
		var applied []ApplyResult
		if path == "/resources/apply" && len(payload.Results) > 0 {
			if err := json.Unmarshal(payload.Results, &applied); err != nil {
				log.Printf("[nativeui] Failed to read what was applied: %v", err)
			}
		}
		return &APIError{Body: respBody, Applied: applied, Completed: payload.Completed, Status: res.StatusCode, Message: msg, Code: firstNonEmpty(payload.ErrorCode, payload.HelmCode, payload.Code), ErrorType: payload.ErrorType, Limit: payload.Limit, Context: payload.Context}
	}
	if raw, ok := out.(*rawOut); ok {
		raw.data = respBody
		return nil
	}
	if out == nil || len(respBody) == 0 {
		return nil
	}
	return json.Unmarshal(respBody, out)
}

type ConnectionStatus struct {
	State        string `json:"state"`
	Context      string `json:"context"`
	ClusterName  string `json:"clusterName"`
	Error        string `json:"error"`
	ErrorType    string `json:"errorType"`
	Progress     string `json:"progressMessage"`
	ConnectionID string `json:"connectionId"`
	// DisconnectedAt is when the outage began.
	DisconnectedAt string `json:"disconnectedAt"`
	// APIUnreachableSince is set while Radar stays connected on what it last
	// received from an API server that stopped answering.
	APIUnreachableSince string `json:"apiUnreachableSince"`
	AutoRetryStopped    bool   `json:"autoRetryStopped"`
	// AuthRecoveryOwed is set while the server itself retries the sign-in.
	AuthRecoveryOwed bool           `json:"authRecoveryOwed"`
	SyncStatus       *SyncStatus    `json:"syncStatus"`
	ContextSwitch    *ContextSwitch `json:"contextSwitch"`
}

func (c *Client) Connection(ctx context.Context) (ConnectionStatus, error) {
	var s ConnectionStatus
	err := c.do(ctx, http.MethodGet, "/connection", url.Values{"contexts": {"0"}}, &s)
	if err == nil {
		c.connID.Store(s.ConnectionID)
	}
	return s, err
}

type ContextInfo struct {
	Name string `json:"name"`
	// OriginalName is the context's name in its own kubeconfig, where Radar
	// renamed it because another file has the same one.
	OriginalName string `json:"originalName"`
	Cluster      string `json:"cluster"`
	Namespace    string `json:"namespace"`
	IsCurrent    bool   `json:"isCurrent"`
	Source       string `json:"source"`
	// AWSProfile is the profile the context's credential command names.
	AWSProfile string `json:"awsProfile"`
}

func (c *Client) Contexts(ctx context.Context) ([]ContextInfo, error) {
	var out []ContextInfo
	err := c.do(ctx, http.MethodGet, "/contexts", nil, &out)
	return out, err
}

type Namespace struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (c *Client) Namespaces(ctx context.Context) ([]Namespace, error) {
	var out []Namespace
	err := c.do(ctx, http.MethodGet, "/namespaces", nil, &out)
	return out, err
}

type PrinterColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Priority int32  `json:"priority"`
	// Description is what the CRD says the column is.
	Description string `json:"description"`
}

// ResourceList is the `?table=1` envelope of GET /api/resources/{kind}.
type ResourceList struct {
	Items    []map[string]any     `json:"items"`
	Coverage resourceapi.Coverage `json:"coverage"`
	Kind     string               `json:"kind"`
	Columns  []PrinterColumn      `json:"columns"`
	Cells    map[string][]any     `json:"cells"`
}

func (c *Client) ListResources(ctx context.Context, kind, group string, namespaces []string) (ResourceList, error) {
	q := url.Values{"table": {"1"}}
	if group != "" {
		q.Set("group", group)
	}
	if len(namespaces) > 0 {
		q.Set("namespaces", strings.Join(namespaces, ","))
	}
	var out ResourceList
	err := c.do(ctx, http.MethodGet, "/resources/"+url.PathEscape(kind), q, &out)
	return out, err
}

// ResourceRead is GET /api/resources/{kind}/{ns}/{name}. Relationships stay
// raw: the server adds families over time, and Related shows every family
// that holds references, by its JSON name.
type ResourceRead struct {
	Resource      map[string]any             `json:"resource"`
	Relationships map[string]json.RawMessage `json:"relationships"`
	HPADiagnosis  *hpadiag.Diagnosis         `json:"hpaDiagnosis"`
	// RelatedFindings are about what the object refers to, not about itself.
	RelatedFindings []issuesapi.RelatedFindingsGroup `json:"relatedFindings"`
	// CertificateInfo is the certificates a Secret holds.
	CertificateInfo *SecretCertificates `json:"certificateInfo"`
}

func (c *Client) GetResource(ctx context.Context, kind, group, namespace, name string) (ResourceRead, error) {
	if namespace == "" {
		namespace = "_" // the route's placeholder for cluster-scoped objects
	}
	q := url.Values{}
	if group != "" {
		q.Set("group", group)
	}
	var out ResourceRead
	err := c.do(ctx, http.MethodGet, "/resources/"+url.PathEscape(kind)+"/"+url.PathEscape(namespace)+"/"+url.PathEscape(name), q, &out)
	return out, err
}

// Events lists core Events in the namespaces given, or every namespace the
// caller can read when none are.
func (c *Client) Events(ctx context.Context, namespaces []string) ([]map[string]any, error) {
	q := url.Values{}
	if len(namespaces) > 0 {
		q.Set("namespaces", strings.Join(namespaces, ","))
	}
	var out []map[string]any
	err := c.do(ctx, http.MethodGet, "/events", q, &out)
	return out, err
}

type APIResource struct {
	Group      string   `json:"group"`
	Version    string   `json:"version"`
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	Namespaced bool     `json:"namespaced"`
	IsCRD      bool     `json:"isCrd"`
	Verbs      []string `json:"verbs"`
	ShortNames []string `json:"shortNames"`
}

func (c *Client) APIResources(ctx context.Context) ([]APIResource, error) {
	var out []APIResource
	err := c.do(ctx, http.MethodGet, "/api-resources", nil, &out)
	return out, err
}

// StreamEvent is one server-sent event.
type StreamEvent struct {
	ID   string
	Name string
	Data []byte
}

// Stream opens GET /api{path} as server-sent events through the handler in
// this process and calls fn for each event, on the stream's goroutine, until
// ctx ends or the handler returns. The handler stops when ctx does: it watches
// the request's context, as it does for a browser that went away.
func (c *Client) Stream(ctx context.Context, path string, query url.Values, fn func(StreamEvent)) error {
	return c.stream(ctx, http.MethodGet, path, query, nil, fn)
}

func (c *Client) stream(ctx context.Context, method, path string, query url.Values, body any, fn func(StreamEvent)) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	target := "/api" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, method, target, reader)
	req.Host = c.host
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if id := c.ConnectionID(); id != "" && method != http.MethodGet {
		req.Header.Set(connectionHeader, id)
	}

	pr, pw := io.Pipe()
	w := &streamWriter{header: http.Header{}, pw: pw}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.handler.ServeHTTP(w, req)
		_ = pw.Close()
	}()
	err := readSSE(pr, fn)
	// The handler blocks writing to the pipe once nobody reads it; closing the
	// reader unblocks it so it can see the cancelled context and return.
	cancel()
	_ = pr.Close()
	<-done
	if w.status >= 300 {
		var payload struct {
			Error     string `json:"error"`
			ErrorCode string `json:"error_code"`
		}
		_ = json.Unmarshal(w.refusal.Bytes(), &payload)
		return &APIError{Status: w.status, Message: firstNonEmpty(payload.Error, "event stream refused"), Code: payload.ErrorCode}
	}
	return err
}

// readSSE parses the text/event-stream framing the server writes: "event:"
// and "data:" lines, one event per blank-line-terminated block.
func readSSE(r io.Reader, fn func(StreamEvent)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var ev StreamEvent
	var data bytes.Buffer
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if ev.Name != "" || data.Len() > 0 {
				ev.Data = bytes.Clone(data.Bytes())
				fn(ev)
			}
			ev, data = StreamEvent{}, bytes.Buffer{}
		case strings.HasPrefix(line, "id:"):
			ev.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "event:"):
			ev.Name = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		return err
	}
	return nil
}

// streamWriter is the ResponseWriter of a streamed request: what the handler
// writes goes to a pipe as it writes it, and Flush is a no-op because the
// pipe has no buffer.
type streamWriter struct {
	header http.Header
	status int
	pw     *io.PipeWriter
	// refusal is the body of an answer that is not a stream.
	refusal bytes.Buffer
}

func (w *streamWriter) Header() http.Header { return w.header }

func (w *streamWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *streamWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.status >= 300 {
		return w.refusal.Write(b)
	}
	return w.pw.Write(b)
}

func (w *streamWriter) Flush() {}

// The server's connection-binding header (internal/server/connection_binding.go).
const connectionHeader = "X-Radar-Connection"

func (c *Client) ConnectionID() string {
	id, _ := c.connID.Load().(string)
	return id
}

// PortForward is one running forward, as GET /api/portforwards lists it.
type PortForward struct {
	ID            string `json:"id"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	PodPort       int    `json:"podPort"`
	LocalPort     int    `json:"localPort"`
	ListenAddress string `json:"listenAddress"`
	ServiceName   string `json:"serviceName"`
	ServicePort   int    `json:"servicePort"`
	Scheme        string `json:"scheme"`
	Status        string `json:"status"`
	Error         string `json:"error"`
}

// URL is the address the forward listens on, as a link when the scheme is
// known.
func (p PortForward) URL() string {
	scheme := p.Scheme
	if scheme == "" {
		scheme = "http"
	}
	return fmt.Sprintf("%s://localhost:%d", scheme, p.LocalPort)
}

type AvailablePort struct {
	Port          int    `json:"port"`
	Protocol      string `json:"protocol"`
	ContainerName string `json:"containerName"`
	Name          string `json:"name"`
	Scheme        string `json:"scheme"`
}

func (c *Client) PortForwards(ctx context.Context) ([]PortForward, error) {
	var out []PortForward
	err := c.do(ctx, http.MethodGet, "/portforwards", nil, &out)
	return out, err
}

// AvailablePorts lists the ports of a pod ("pod") or a service ("service").
func (c *Client) AvailablePorts(ctx context.Context, typ, namespace, name string) ([]AvailablePort, error) {
	var out struct {
		Ports []AvailablePort `json:"ports"`
	}
	err := c.do(ctx, http.MethodGet, "/portforwards/available/"+typ+"/"+url.PathEscape(namespace)+"/"+url.PathEscape(name), nil, &out)
	return out.Ports, err
}

// Capabilities is the part of GET /api/capabilities the window acts on.
type Capabilities struct {
	Exec      bool `json:"exec"`
	HelmWrite bool `json:"helmWrite"`
	Logs      bool `json:"logs"`
	// PodDebugImage is the image debug containers start from, empty where the
	// caller may not add them.
	PodDebugImage string `json:"podDebugImage"`
	LocalTerminal bool   `json:"localTerminal"`
	// LocalShell is the shell commands run in here: "powershell" or "posix".
	LocalShell string `json:"localShell"`
	// Resources is which typed kinds Radar can list, by the server's key.
	Resources map[string]bool `json:"resources"`
	// ConfigManagement is who owns Radar's settings: "local" or "operator".
	ConfigManagement string `json:"configManagement"`
	// SecretCollection is "disabled-by-policy" where Radar keeps no Secrets
	// and reads them for each request as the caller.
	SecretCollection string `json:"secretCollection"`
	// CloudConnect is how this cluster can be connected to Radar Cloud, nil
	// where there is nothing to offer.
	CloudConnect   *k8s.CloudConnectCapability  `json:"cloudConnect"`
	MCPEnabled     bool                         `json:"mcpEnabled"`
	MCPReadOnly    bool                         `json:"mcpReadOnly"`
	Karpenter      k8s.IntegrationCapability    `json:"karpenter"`
	WorkloadWrites k8s.WorkloadWritePermissions `json:"workloadWrites"`
	// GPUAdvisory is whether the operator turned on the GPU efficiency
	// advisory; GPUAdvisoryValidation also asks to say why GPUs did not fire.
	GPUAdvisory           bool `json:"gpuAdvisory"`
	GPUAdvisoryValidation bool `json:"gpuAdvisoryValidation"`
	// Features are the versioned server features; a flag an older Radar
	// predates is absent, which reads as unsupported.
	Features struct {
		KagentWorkspace bool `json:"kagentWorkspace"`
		SecretLiveRead  bool `json:"secretLiveRead"`
	} `json:"features"`
}

// Capabilities reads what Radar's settings and the cluster's RBAC allow in
// namespace ("" for cluster-wide). Before Radar connects the server answers
// with everything off, so ask only once connected.
func (c *Client) Capabilities(ctx context.Context, namespace string) (Capabilities, error) {
	var q url.Values
	if namespace != "" {
		q = url.Values{"namespace": {namespace}}
	}
	var out Capabilities
	err := c.do(ctx, http.MethodGet, "/capabilities", q, &out)
	return out, err
}
