package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
)

// terminalMessage is the exec WebSocket's frame (internal/server/exec.go).
type terminalMessage struct {
	Type      string `json:"type"`
	Data      string `json:"data,omitempty"`
	Rows      uint16 `json:"rows,omitempty"`
	Cols      uint16 `json:"cols,omitempty"`
	ErrorType string `json:"errorType,omitempty"`
}

// ExecConn is a shell in a container, as the terminal view's Conn: reads are
// the shell's output, writes its input, and Resize tells it the screen size.
type ExecConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	pending bytes.Buffer
	closed  sync.Once
	// failure is the server's error frame, shown once output ends.
	failure string
}

// DialExec opens a shell in a container. Unlike the other routes it needs a
// real connection to the server: a WebSocket takes over its TCP connection,
// which an in-process call has none of. It dials the loopback listener the
// server is bound to.
func (c *Client) DialExec(ctx context.Context, namespace, pod, container, uid string) (*ExecConn, error) {
	q := url.Values{}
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
	u := url.URL{Scheme: "ws", Host: c.host, Path: "/api/pods/" + url.PathEscape(namespace) + "/" + url.PathEscape(pod) + "/exec", RawQuery: q.Encode()}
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
		_, frame, err := e.ws.ReadMessage()
		if err != nil {
			if e.failure != "" {
				msg := "\r\n\x1b[31m" + strings.ReplaceAll(e.failure, "\n", "\r\n") + "\x1b[0m\r\n"
				e.failure = ""
				e.pending.WriteString(msg)
				break
			}
			if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived) || errors.Is(err, io.EOF) {
				return 0, io.EOF
			}
			return 0, err
		}
		var msg terminalMessage
		if json.Unmarshal(frame, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "output":
			e.pending.WriteString(msg.Data)
		case "error":
			e.failure = msg.Data
		}
	}
	return e.pending.Read(p)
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
