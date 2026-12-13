package nativeui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

// fakeExec speaks the server's exec protocol: it echoes input as output,
// records resizes, and ends with an error frame on "fail".
func fakeExec(t *testing.T, seen chan<- terminalMessage, req chan<- *http.Request) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req <- r
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		send := func(m terminalMessage) { data, _ := json.Marshal(m); _ = ws.WriteMessage(websocket.TextMessage, data) }
		send(terminalMessage{Type: "output", Data: "$ "})
		for {
			_, frame, err := ws.ReadMessage()
			if err != nil {
				return
			}
			var m terminalMessage
			_ = json.Unmarshal(frame, &m)
			seen <- m
			if m.Type == "input" && m.Data == "fail" {
				send(terminalMessage{Type: "error", Data: "command terminated with exit code 137"})
				_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				return
			}
			if m.Type == "input" {
				send(terminalMessage{Type: "output", Data: m.Data})
			}
		}
	}))
}

func TestExecConnSpeaksTheTerminalProtocol(t *testing.T) {
	seen := make(chan terminalMessage, 8)
	reqs := make(chan *http.Request, 1)
	srv := fakeExec(t, seen, reqs)
	defer srv.Close()

	c := NewClient(nil, strings.TrimPrefix(srv.URL, "http://"))
	c.connID.Store("conn-1")
	conn, err := c.DialExec(context.Background(), "default", "web-1", "app", "uid-1")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := <-reqs
	if r.URL.Path != "/api/pods/default/web-1/exec" || r.URL.Query().Get("uid") != "uid-1" ||
		r.URL.Query().Get("container") != "app" || r.URL.Query().Get("connection") != "conn-1" ||
		r.Header.Get("Sec-Fetch-Site") != "same-origin" {
		t.Fatalf("request %s %v", r.URL, r.Header)
	}

	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "$ " {
		t.Fatalf("prompt %q %v", buf[:n], err)
	}
	if err := conn.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	if m := <-seen; m.Type != "resize" || m.Cols != 120 || m.Rows != 40 {
		t.Fatalf("resize %+v", m)
	}
	if _, err := conn.Write([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	<-seen
	if n, _ := conn.Read(buf); string(buf[:n]) != "ls\r" {
		t.Fatalf("echo %q", buf[:n])
	}
	_, _ = conn.Write([]byte("fail"))
	out, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "exit code 137") {
		t.Fatalf("error frame not shown: %q", out)
	}
}

func TestDialExecReportsARefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"exec is disabled on this Radar instance (--disable-exec)"}`)
	}))
	defer srv.Close()
	_, err := NewClient(nil, strings.TrimPrefix(srv.URL, "http://")).DialExec(context.Background(), "d", "p", "", "")
	if err == nil || !strings.Contains(err.Error(), "--disable-exec") {
		t.Fatalf("err %v", err)
	}
}

func TestRenderLogsLabelsSourcesAndStripsCR(t *testing.T) {
	got := renderLogs([]logEntry{{Pod: "web-1", Container: "app", Content: "50%\r100%"}}, false, true)
	if got != "[web-1/app] 50%100%" {
		t.Fatalf("%q", got)
	}
}
