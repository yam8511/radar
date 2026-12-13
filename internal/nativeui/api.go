package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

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
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	target := "/api" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req := httptest.NewRequestWithContext(ctx, method, target, nil)
	req.Host = c.host
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Accept", "application/json")
	// The handler's same-origin guard treats a request the user started
	// inside the app as same-origin.
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	res := rec.Result()
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var payload struct {
			Error     string `json:"error"`
			ErrorCode string `json:"error_code"`
		}
		_ = json.Unmarshal(body, &payload)
		msg := payload.Error
		if msg == "" {
			msg = strings.TrimSpace(string(body))
		}
		return &APIError{Status: res.StatusCode, Message: msg, Code: payload.ErrorCode}
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, out)
}

type ConnectionStatus struct {
	State       string `json:"state"`
	Context     string `json:"context"`
	ClusterName string `json:"clusterName"`
	Error       string `json:"error"`
	ErrorType   string `json:"errorType"`
	Progress    string `json:"progressMessage"`
}

func (c *Client) Connection(ctx context.Context) (ConnectionStatus, error) {
	var s ConnectionStatus
	err := c.do(ctx, http.MethodGet, "/connection", nil, &s)
	return s, err
}

type ContextInfo struct {
	Name      string `json:"name"`
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	IsCurrent bool   `json:"isCurrent"`
	Source    string `json:"source"`
}

func (c *Client) Contexts(ctx context.Context) ([]ContextInfo, error) {
	var out []ContextInfo
	err := c.do(ctx, http.MethodGet, "/contexts", nil, &out)
	return out, err
}

func (c *Client) SwitchContext(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/contexts/"+url.PathEscape(name), nil, nil)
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

type ResourceRead struct {
	Resource map[string]any `json:"resource"`
}

func (c *Client) GetResource(ctx context.Context, kind, group, namespace, name string) (map[string]any, error) {
	if namespace == "" {
		namespace = "_" // the route's placeholder for cluster-scoped objects
	}
	q := url.Values{}
	if group != "" {
		q.Set("group", group)
	}
	var out ResourceRead
	err := c.do(ctx, http.MethodGet, "/resources/"+url.PathEscape(kind)+"/"+url.PathEscape(namespace)+"/"+url.PathEscape(name), q, &out)
	return out.Resource, err
}
