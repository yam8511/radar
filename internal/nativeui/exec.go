package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// terminalMessage is the exec WebSocket's frame (internal/server/exec.go).
type terminalMessage struct {
	Type      string `json:"type"`
	Data      string `json:"data,omitempty"`
	Rows      uint16 `json:"rows,omitempty"`
	Cols      uint16 `json:"cols,omitempty"`
	ErrorType string `json:"errorType,omitempty"`
	// Executable is the shell that could not start (errorType shell_not_found).
	Executable string `json:"executable,omitempty"`
	// Context and KubeconfigIsolated are a local shell's first frame, "session".
	Context            string `json:"context,omitempty"`
	KubeconfigIsolated bool   `json:"kubeconfigIsolated,omitempty"`
}

// ExecConn is a shell in a container, as the terminal view's Conn: reads are
// the shell's output, writes its input, and Resize tells it the screen size.
type ExecConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	pending bytes.Buffer
	closed  sync.Once
	// notify takes the frames that are not output, on the reading goroutine. An
	// error after output is shown among the output instead.
	notify   func(terminalMessage)
	received bool
	failed   bool
	ended    bool
	// bracketed is whether the program asked for bracketed pastes: without it
	// every line of a paste runs as it lands.
	bracketed atomic.Bool
	tail      string
}

// DialExec opens a shell in a container. Unlike the other routes it needs a
// real connection to the server: a WebSocket takes over its TCP connection,
// which an in-process call has none of. It dials the loopback listener the
// server is bound to.
func (c *Client) DialExec(ctx context.Context, namespace, pod, container, uid string) (*ExecConn, error) {
	return c.DialProgram(ctx, namespace, pod, container, uid, "")
}

// DialProgram is DialExec running program in place of the container's shell.
func (c *Client) DialProgram(ctx context.Context, namespace, pod, container, uid, program string) (*ExecConn, error) {
	q := url.Values{}
	if program != "" {
		q.Set("shell", program)
	}
	if container != "" {
		q.Set("container", container)
	}
	if uid != "" {
		// Refuses a pod recreated under the same name since the window read it.
		q.Set("uid", uid)
	}
	if id := c.ConnectionID(); id != "" {
		q.Set("connection", id)
	}
	return c.dialTerminal(ctx, "/pods/"+url.PathEscape(namespace)+"/"+url.PathEscape(pod)+"/exec", q)
}

// on is the client bound to one connection: what a terminal does later must
// not land on the cluster that took its place.
func (c *Client) on(connection string) *Client {
	p := &Client{handler: c.handler, host: c.host, timeout: c.timeout}
	p.connID.Store(connection)
	return p
}

// NodeDebugPod is the privileged pod a node shell runs in.
type NodeDebugPod struct {
	PodName       string `json:"podName"`
	Namespace     string `json:"namespace"`
	UID           string `json:"uid"`
	ContainerName string `json:"containerName"`
}

// CreateNodeDebugPod answers once the pod runs, or a minute has passed.
func (c *Client) CreateNodeDebugPod(ctx context.Context, node string) (NodeDebugPod, error) {
	var out NodeDebugPod
	err := c.sendTimeout(ctx, 90*time.Second, http.MethodPost, "/nodes/"+url.PathEscape(node)+"/debug", nil, map[string]any{}, &out)
	return out, err
}

func (c *Client) DeleteNodeDebugPod(ctx context.Context, node string, p NodeDebugPod) error {
	q := url.Values{"namespace": {p.Namespace}, "podName": {p.PodName}, "uid": {p.UID}}
	return c.do(ctx, http.MethodDelete, "/nodes/"+url.PathEscape(node)+"/debug", q, nil)
}

// DialLocal opens a shell on this machine whose kubeconfig points at
// expectedContext; the server refuses when Radar shows another one.
func (c *Client) DialLocal(ctx context.Context, expectedContext string) (*ExecConn, error) {
	return c.dialTerminal(ctx, "/local-terminal", url.Values{"expectedContext": {expectedContext}})
}

func (c *Client) dialTerminal(ctx context.Context, path string, q url.Values) (*ExecConn, error) {
	u := url.URL{Scheme: "ws", Host: c.host, Path: "/api" + path, RawQuery: q.Encode()}
	h := http.Header{}
	h.Set("Sec-Fetch-Site", "same-origin")
	ws, res, err := websocket.DefaultDialer.DialContext(ctx, u.String(), h)
	if err != nil {
		if res != nil {
			defer res.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
			var payload struct {
				Error     string `json:"error"`
				ErrorCode string `json:"error_code"`
			}
			_ = json.Unmarshal(body, &payload)
			msg := payload.Error
			if msg == "" {
				msg = strings.TrimSpace(string(body))
			}
			return nil, &APIError{Status: res.StatusCode, Message: msg, Code: payload.ErrorCode}
		}
		return nil, err
	}
	return &ExecConn{ws: ws}, nil
}

func (e *ExecConn) Read(p []byte) (int, error) {
	for e.pending.Len() == 0 {
		if e.ended {
			return 0, io.EOF
		}
		_, frame, err := e.ws.ReadMessage()
		if err != nil {
			e.ended = true
			if !e.failed {
				e.pending.WriteString("\r\n\x1b[31mConnection closed\x1b[0m\r\n")
			}
			continue
		}
		var msg terminalMessage
		if json.Unmarshal(frame, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "output":
			e.received = e.received || msg.Data != ""
			e.watchPasteMode(msg.Data)
			e.pending.WriteString(msg.Data)
		case "exit":
			e.pending.WriteString("\r\n\x1b[2m[Process exited]\x1b[0m\r\n")
		case "error":
			if e.received || e.notify == nil {
				e.pending.WriteString("\r\n" + strings.ReplaceAll(msg.Data, "\n", "\r\n") + "\r\n")
				continue
			}
			e.failed = true
			e.notify(msg)
		default:
			if e.notify != nil {
				e.notify(msg)
			}
		}
	}
	return e.pending.Read(p)
}

const pasteModeOn, pasteModeOff = "\x1b[?2004h", "\x1b[?2004l"

func (e *ExecConn) watchPasteMode(out string) {
	out = e.tail + out
	if on, off := strings.LastIndex(out, pasteModeOn), strings.LastIndex(out, pasteModeOff); on >= 0 || off >= 0 {
		e.bracketed.Store(on > off)
	}
	// A sequence may be split between two frames.
	e.tail = out[max(0, len(out)-len(pasteModeOn)+1):]
}

func (e *ExecConn) Write(p []byte) (int, error) {
	if err := e.send(terminalMessage{Type: "input", Data: string(p)}); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize is how the terminal view tells the shell its size.
func (e *ExecConn) Resize(cols, rows int) error {
	return e.send(terminalMessage{Type: "resize", Cols: uint16(cols), Rows: uint16(rows)})
}

func (e *ExecConn) send(m terminalMessage) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	return e.ws.WriteMessage(websocket.TextMessage, data)
}

func (e *ExecConn) Close() error {
	var err error
	e.closed.Do(func() {
		e.writeMu.Lock()
		_ = e.ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		e.writeMu.Unlock()
		err = e.ws.Close()
	})
	return err
}
