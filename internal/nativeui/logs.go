package nativeui

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// maxLogLines bounds what the viewer keeps; older lines leave from the top.
const maxLogLines = 10000

// logWorkloadKinds are the kinds whose logs the server reads through their
// pods (/api/workloads/{kind}/…/logs/stream).
var logWorkloadKinds = map[string]string{
	"Deployment":  "deployments",
	"StatefulSet": "statefulsets",
	"DaemonSet":   "daemonsets",
	"ReplicaSet":  "replicasets",
	"Job":         "jobs",
}

func hasLogs(kind string) bool {
	_, ok := logWorkloadKinds[kind]
	return ok || kind == "Pod"
}

type logEntry struct {
	Pod       string `json:"pod"`
	Container string `json:"container"`
	Timestamp string `json:"timestamp"`
	Content   string `json:"content"`
}

// logView is one object's log stream and what it showed. Its fields belong
// to the UI thread; the stream goroutine hands lines over through inbox.
type logView struct {
	code *editor.State

	container  string // "" = the server's default (pods) or every container
	previous   bool
	timestamps bool
	follow     bool
	query      string

	entries   []logEntry
	notice    string
	err       error
	ended     string
	streaming bool

	cancel context.CancelFunc
	gen    int

	inboxMu sync.Mutex
	inbox   []logEntry
	flushAt bool
}

func newLogView() *logView {
	lv := &logView{
		code:   &editor.State{Buffer: editor.NewBuffer(""), ReadOnly: true, NoScrollPastEnd: true, SoftWrap: true, LineNumbers: editor.LineNumbersOff},
		follow: true,
	}
	return lv
}

func (lv *logView) stop() {
	if lv.cancel != nil {
		lv.cancel()
		lv.cancel = nil
	}
	lv.streaming = false
}

// logContainers names the containers of a pod, init containers first, as the
// container picker lists them.
func logContainers(pod map[string]any) []string {
	var out []string
	for _, key := range []string{"initContainers", "containers", "ephemeralContainers"} {
		for _, c := range list(pod, "spec", key) {
			if n := str(c, "name"); n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}

// startLogs (re)opens the open object's log stream with the view's options.
// Lines already shown are dropped: the new stream sends its own tail.
func (a *App) startLogs() {
	d := a.detail
	if d == nil || d.logs == nil {
		return
	}
	lv := d.logs
	lv.stop()
	lv.gen++
	gen := lv.gen
	lv.entries, lv.notice, lv.err, lv.ended = nil, "", nil, ""
	lv.code.Buffer.Set("")
	lv.streaming = true

	q := url.Values{}
	q.Set("tailLines", "500")
	if lv.container != "" {
		q.Set("container", lv.container)
	}
	var path string
	if d.item.Kind == "Pod" {
		path = "/pods/" + url.PathEscape(d.namespace) + "/" + url.PathEscape(d.name) + "/logs/stream"
		if lv.previous {
			q.Set("previous", "true")
		}
	} else {
		path = "/workloads/" + logWorkloadKinds[d.item.Kind] + "/" + url.PathEscape(d.namespace) + "/" + url.PathEscape(d.name) + "/logs/stream"
	}

	ctx, cancel := context.WithCancel(context.Background())
	lv.cancel = cancel
	stale := func() bool { return a.detail != d || d.logs != lv || lv.gen != gen }
	go func() {
		err := a.client.Stream(ctx, path, q, func(ev StreamEvent) {
			switch ev.Name {
			case "log":
				var e logEntry
				if json.Unmarshal(ev.Data, &e) != nil {
					return
				}
				lv.inboxMu.Lock()
				lv.inbox = append(lv.inbox, e)
				schedule := !lv.flushAt
				lv.flushAt = true
				lv.inboxMu.Unlock()
				if schedule {
					// Lines arrive in bursts (the tail, a busy container): the
					// buffer takes them a batch at a time.
					time.AfterFunc(150*time.Millisecond, func() {
						a.post(func() {
							if !stale() {
								a.flushLogs(lv)
							}
						})
					})
				}
			case "notice":
				var n struct {
					Notice string `json:"notice"`
				}
				_ = json.Unmarshal(ev.Data, &n)
				a.post(func() {
					if !stale() {
						lv.notice = n.Notice
					}
				})
			case "error":
				var e struct {
					Error string `json:"error"`
				}
				_ = json.Unmarshal(ev.Data, &e)
				a.post(func() {
					if !stale() {
						lv.err = &APIError{Message: e.Error}
					}
				})
			case "end":
				var e struct {
					Reason  string `json:"reason"`
					Message string `json:"message"`
				}
				_ = json.Unmarshal(ev.Data, &e)
				a.post(func() {
					if !stale() {
						lv.ended = firstNonEmpty(e.Message, e.Reason, "stream ended")
					}
				})
			}
		})
		if err != nil && ctx.Err() == nil {
			log.Printf("[nativeui] Log stream for %s/%s ended: %v", d.namespace, d.name, err)
		}
		a.post(func() {
			if stale() {
				return
			}
			a.flushLogs(lv)
			lv.streaming = false
			if err != nil && ctx.Err() == nil && lv.err == nil {
				lv.err = err
			}
		})
	}()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// flushLogs moves the lines the stream gathered into the buffer.
func (a *App) flushLogs(lv *logView) {
	lv.inboxMu.Lock()
	batch := lv.inbox
	lv.inbox, lv.flushAt = nil, false
	lv.inboxMu.Unlock()
	if len(batch) == 0 {
		return
	}
	multiPod := a.detail != nil && a.detail.item.Kind != "Pod"
	lv.entries = append(lv.entries, batch...)
	buf := lv.code.Buffer
	if over := len(lv.entries) - maxLogLines; over > 0 {
		lv.entries = lv.entries[over:]
		buf.Set(renderLogs(lv.entries, lv.timestamps, multiPod))
	} else {
		var sb strings.Builder
		if buf.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(renderLogs(batch, lv.timestamps, multiPod))
		end := buf.Len()
		buf.EditRemote(editor.Edit{Start: end, End: end, Text: sb.String()})
	}
	if lv.query != "" {
		lv.code.Find(lv.query)
	}
	if lv.follow {
		lv.code.ScrollTo(buf.LineCount() - 1)
	}
}

// rerenderLogs redraws the kept lines after a display option changed.
func (a *App) rerenderLogs(lv *logView) {
	multiPod := a.detail != nil && a.detail.item.Kind != "Pod"
	lv.code.Buffer.Set(renderLogs(lv.entries, lv.timestamps, multiPod))
	if lv.follow {
		lv.code.ScrollTo(lv.code.Buffer.LineCount() - 1)
	}
}

func renderLogs(entries []logEntry, timestamps, source bool) string {
	var sb strings.Builder
	for i, e := range entries {
		if i > 0 {
			sb.WriteByte('\n')
		}
		if timestamps && e.Timestamp != "" {
			sb.WriteString(e.Timestamp)
			sb.WriteByte(' ')
		}
		if source && e.Pod != "" {
			sb.WriteByte('[')
			sb.WriteString(e.Pod)
			if e.Container != "" {
				sb.WriteByte('/')
				sb.WriteString(e.Container)
			}
			sb.WriteString("] ")
		}
		// A line may hold carriage returns from progress bars: the editor
		// would show them as line breaks the container never wrote.
		sb.WriteString(strings.ReplaceAll(e.Content, "\r", ""))
	}
	return sb.String()
}
