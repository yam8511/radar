package nativeui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ContextSwitch is the server's one running, or last finished, switch to
// another context (connection.contextSwitch).
type ContextSwitch struct {
	ID                      string    `json:"id"`
	Target                  string    `json:"target"`
	Phase                   string    `json:"phase"`
	StartedAt               time.Time `json:"startedAt"`
	PreflightTimeoutSeconds float64   `json:"preflightTimeoutSeconds"`
	SyncTimeoutSeconds      float64   `json:"syncTimeoutSeconds"`
	Progress                string    `json:"progress"`
	CanStop                 bool      `json:"canStop"`
	Error                   string    `json:"error"`
	ErrorType               string    `json:"errorType"`
}

func (s *ContextSwitch) running() bool {
	return s != nil && (s.Phase == "preflight" || s.Phase == "switching" || s.Phase == "stopping")
}

// SyncStatus is how far the first load of the cluster got, by kind.
type SyncStatus struct {
	Phase          string     `json:"phase"`
	CriticalTotal  int        `json:"criticalTotal"`
	CriticalSynced int        `json:"criticalSynced"`
	DeferredTotal  int        `json:"deferredTotal"`
	DeferredSynced int        `json:"deferredSynced"`
	Kinds          []SyncKind `json:"kinds"`
}

type SyncKind struct {
	Kind   string `json:"kind"`
	Key    string `json:"key"` // the resource's plural name
	Synced bool   `json:"synced"`
	Failed bool   `json:"failed"`
}

func (s *SyncStatus) total() int  { return s.CriticalTotal + s.DeferredTotal }
func (s *SyncStatus) synced() int { return s.CriticalSynced + s.DeferredSynced }

// SessionCounts are the live sessions a switch would end.
type SessionCounts struct {
	PortForwards int `json:"portForwards"`
	ExecSessions int `json:"execSessions"`
}

func (c *Client) Sessions(ctx context.Context) (SessionCounts, error) {
	var out SessionCounts
	err := c.do(ctx, http.MethodGet, "/sessions", nil, &out)
	return out, err
}

// SwitchContext starts a switch the connection status then follows. The
// answer has no ID where the server switched before answering.
func (c *Client) SwitchContext(ctx context.Context, name string) (ContextSwitch, error) {
	var out ContextSwitch
	err := c.sendTimeout(ctx, 5*time.Minute, http.MethodPost, "/contexts/"+url.PathEscape(name), url.Values{"track": {"1"}}, nil, &out)
	return out, err
}

// EndSwitch asks to end a running switch: action is cancelSwitch before the
// old connection is closed, stopSwitch after.
func (c *Client) EndSwitch(ctx context.Context, op ContextSwitch, action string) error {
	return c.do(ctx, http.MethodPost, "/contexts/"+url.PathEscape(op.Target), url.Values{action: {op.ID}}, nil)
}

// automaticKey marks a request Radar makes on its own rather than for
// something the user did; usage statistics must not count it as an action.
type automaticKey struct{}

// RetryConnection reconnects the current context and answers once that
// succeeded or failed.
func (c *Client) RetryConnection(ctx context.Context, automatic bool) error {
	if automatic {
		ctx = context.WithValue(ctx, automaticKey{}, true)
	}
	return c.sendTimeout(ctx, 5*time.Minute, http.MethodPost, "/connection/retry", nil, nil, nil)
}

// contextSwitcher is the window's side of switching clusters and of getting a
// lost connection back.
type contextSwitcher struct {
	checking bool   // counting the sessions a switch would end
	target   string // asked for, until the server's operation shows up
	op       *ContextSwitch
	hidden   bool // "Hide progress"
	ending   bool
	endErr   string

	// confirm is the context waiting for "Switch Anyway".
	confirm  string
	sessions SessionCounts

	refused *refusedSwitch
	// reload is set once the connection came back, until the window read it
	// again: not while a switch still runs.
	reload bool
	// last is the context last connected, for the way back to it.
	last string

	rawError     bool // the raw error is unfolded
	rawErrorSeen string
}

// refusedSwitch is a switch the server refused before leaving the cluster.
type refusedSwitch struct {
	context, err, errType string
	from                  string // the connection it was refused on
}

// retrier reconnects a lost connection, on request and by itself.
type retrier struct {
	busy, automatic bool
	gen             int
	armed           bool
	delay           time.Duration
	attempts        int
	context         string
	lastAt          time.Time
	inactive        bool // the window is not the one in use
}

const (
	retryFirst      = 10 * time.Second
	retryMax        = time.Minute
	retryUnattended = 5 * time.Minute
	// retryAttended is how many attempts an outage gets at full speed while
	// nobody looks at the window.
	retryAttended = 5
)

func connectionKey(s ConnectionStatus) string { return s.State + "\x00" + s.Context }

// switching is whether a switch is on its way, this window's or another's.
func (a *App) switching() bool { return a.sw.target != "" || a.sw.op.running() }

// switchTarget is the context being switched to.
func (a *App) switchTarget() string {
	if a.sw.op.running() {
		return a.sw.op.Target
	}
	return a.sw.target
}

func (a *App) contextInfo(name string) (ContextInfo, bool) {
	i := slices.IndexFunc(a.contexts, func(x ContextInfo) bool { return x.Name == name })
	if i < 0 {
		return ContextInfo{Name: name}, false
	}
	return a.contexts[i], true
}

// clusterOf reads a context's name as the header shows it.
func (a *App) clusterOf(name string) contextName {
	x, _ := a.contextInfo(name)
	return parseContextName(orDefault(x.OriginalName, x.Name))
}

// switchContext asks to move to another cluster. A switch ends port forwards
// and terminals, so live ones are confirmed first.
func (a *App) switchContext(name string) {
	s := &a.sw
	if name == "" || s.checking || a.switching() {
		return
	}
	// Picking the cluster still in use leaves a refused switch's screen.
	if name == a.context && a.conn.ErrorType != errSwitchStopped {
		s.refused = nil
		return
	}
	s.checking = true
	go func() {
		n, err := a.client.Sessions(context.Background())
		a.post(func() {
			s.checking = false
			if err != nil {
				log.Printf("[nativeui] Failed to count active sessions: %v", err)
				a.toast = "Could not check active sessions. Switching anyway. Any open port-forwards or terminals will be terminated."
			} else if n.PortForwards+n.ExecSessions > 0 {
				s.confirm, s.sessions = name, n
				return
			}
			a.performSwitch(name)
		})
	}()
}

func (a *App) performSwitch(name string) {
	s := &a.sw
	if a.switching() {
		return
	}
	s.target, s.hidden, s.endErr, s.refused = name, false, "", nil
	a.stopRetrying()
	go func() {
		op, err := a.client.SwitchContext(context.Background(), name)
		a.post(func() {
			s.target = ""
			if err != nil {
				log.Printf("[nativeui] Failed to switch context to %s: %v", name, err)
				a.switchFailed(name, err.Error(), errorTypeOf(err))
			} else if op.ID != "" {
				// A read that started before the server took the switch says
				// nothing of it.
				a.connSeq++
				a.connApplied = a.connSeq
				s.op = &op
			}
			a.refreshConnection()
		})
	}()
}

// switchFailed shows why a switch did not happen: the whole screen with its
// fixes when the new cluster did not answer, else a message.
func (a *App) switchFailed(target, message, errType string) {
	if errType != "" {
		a.sw.refused = &refusedSwitch{context: target, err: message, errType: errType, from: connectionKey(a.conn)}
		return
	}
	// The connection screen says this one.
	if strings.Contains(message, "cluster connection failed:") {
		return
	}
	a.toast = "Failed to switch context: " + message
}

func errorTypeOf(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.ErrorType
	}
	return ""
}

func (a *App) endSwitch(action string) {
	s := &a.sw
	if s.op == nil || s.ending {
		return
	}
	op := *s.op
	s.ending, s.endErr = true, ""
	go func() {
		err := a.client.EndSwitch(context.Background(), op, action)
		a.post(func() {
			s.ending = false
			if err != nil && s.op.running() && s.op.ID == op.ID {
				s.endErr = err.Error()
			}
			a.refreshConnection()
		})
	}()
}

// followSwitch takes what a connection status says about the switch.
func (a *App) followSwitch(st ConnectionStatus) {
	s, op := &a.sw, st.ContextSwitch
	switch {
	case op.running():
		if s.op == nil || s.op.ID != op.ID {
			s.hidden, s.endErr = false, ""
			a.stopRetrying()
		}
		s.op = op
		// The server's account of it replaces this window's.
		s.target = ""
	case s.op == nil:
	case op == nil || op.ID != s.op.ID:
		// Another client's later switch came and went meanwhile.
		if op != nil && op.StartedAt.After(s.op.StartedAt) {
			s.op = nil
		}
	case op.Phase == "failed" && st.State == "connecting":
		// The connection is still settling; what to show depends on how.
		s.op = op
	default:
		s.op, s.hidden, s.endErr = nil, false, ""
		if op.Phase == "failed" && (st.State == "connected" || st.Context != op.Target) {
			a.switchFailed(op.Target, orDefault(op.Error, "Cluster switch failed"), op.ErrorType)
		}
	}
	if s.refused != nil && s.refused.from != connectionKey(st) {
		s.refused = nil
	}
}

// refreshConnection asks for the connection's status. Answers are taken in
// the order they were asked for.
func (a *App) refreshConnection() {
	a.connSeq++
	seq := a.connSeq
	go func() {
		st, err := a.client.Connection(context.Background())
		a.post(func() {
			if seq > a.connApplied {
				a.connApplied = seq
				a.connectionAnswered(st, err)
			}
		})
	}()
}

const errSwitchStopped = "switch-stopped"

func (a *App) connectionAnswered(st ConnectionStatus, err error) {
	defer a.pollConnection()
	a.connErr = err
	if err != nil {
		return
	}
	// A retry answers for itself; what is read meanwhile would show the error
	// it may be about to clear. Other than that its progress is worth showing.
	if a.retry.busy && st.State != "connected" && (a.retry.automatic || st.State != "connecting") && !st.ContextSwitch.running() {
		return
	}
	prev := a.conn
	a.conn = st
	a.followSwitch(st)
	moved := false
	if !a.switching() && st.Context != "" && st.Context != a.context {
		moved = a.context != ""
		a.context = st.Context
		if moved {
			a.leaveCluster()
		}
	}
	if st.State == "connected" {
		if !a.switching() {
			a.sw.last = st.Context
		}
		a.stopRetrying()
		a.retry.attempts, a.retry.delay = 0, 0
		a.sw.reload = a.sw.reload || moved || prev.State != "" && prev.State != "connected" ||
			prev.ConnectionID != "" && prev.ConnectionID != st.ConnectionID ||
			prev.APIUnreachableSince != "" && st.APIUnreachableSince == ""
		if a.sw.reload && !a.switching() {
			a.sw.reload = false
			a.refreshCluster()
			a.loadScope(true)
			return
		}
	} else if moved {
		a.refreshCluster()
	}
	a.showSyncedKind()
	if st.State == "disconnected" {
		a.armRetry()
	}
}

// showSyncedKind lists the kind on screen once the first load reached it.
func (a *App) showSyncedKind() {
	if !a.firstSync() || a.page != "" || a.loading || a.list.Items != nil {
		return
	}
	for _, k := range a.conn.SyncStatus.Kinds {
		if k.Key == a.item.Resource && k.Synced {
			a.reloadList()
			return
		}
	}
}

// firstSync is whether kinds can be listed as they arrive, before the whole
// cluster is loaded.
func (a *App) firstSync() bool {
	return !a.switching() && a.conn.State == "connecting" && a.conn.SyncStatus != nil && len(a.conn.SyncStatus.Kinds) > 0
}

// pollConnection asks again soon while something is under way; otherwise the
// event stream and the slow poll are enough.
func (a *App) pollConnection() {
	a.pollGen++
	gen := a.pollGen
	var after time.Duration
	switch {
	case a.connErr != nil:
		return
	case a.sw.op.running():
		after = time.Second
	case a.conn.State == "connecting":
		after = 500 * time.Millisecond
	default:
		return
	}
	time.AfterFunc(after, func() {
		a.post(func() {
			if gen == a.pollGen {
				a.refreshConnection()
			}
		})
	})
}

// leaveCluster drops what belongs to the cluster the window showed. Dialogs
// go too: a write confirmed in one would land on the new cluster.
func (a *App) leaveCluster() {
	a.closeDetail()
	a.dlg, a.rerun, a.cmpPicker, a.rcmp = nil, nil, nil, nil
	a.cmpMode, a.cmpPicks = false, nil
	if a.page == pageCompare {
		a.page = ""
	}
	a.ns = namespacePick{gen: a.ns.gen + 1}
	a.ai.scope = nil
	a.list, a.listErr = ResourceList{}, nil
	a.listGen++
	a.loading = false
	a.shell.counts, a.shell.countsUnavailable = nil, nil
	a.shell.countsForbidden, a.shell.countsCoverage = nil, nil
	a.caps = nil
	a.gpuDiscovered = false
	a.namespaces = nil
	if a.item.CRD {
		a.item, _ = a.catalog.ByID("pods")
	}
	a.catalog = NewCatalog(nil)
	a.newPageViews()
}

func shouldAutoRetry(errType string) bool {
	switch errType {
	case errSwitchStopped, "config", "settings", "rbac":
		return false
	}
	// The server runs its own recovery for credentials; each attempt from here
	// would start the credential plugin once more.
	return !strings.HasPrefix(errType, "auth")
}

func (a *App) stopRetrying() { a.retry.gen++; a.retry.armed = false }

// armRetry plans the next attempt to reconnect. Attempts slow down, and more
// so once nobody is looking at the window.
func (a *App) armRetry() {
	r := &a.retry
	if r.context != a.conn.Context {
		r.context, r.attempts, r.delay = a.conn.Context, 0, 0
	}
	if r.armed || r.busy || a.switching() || !shouldAutoRetry(a.conn.ErrorType) {
		return
	}
	r.delay = max(r.delay, retryFirst)
	after := r.delay
	if r.inactive && r.attempts >= retryAttended {
		after = retryUnattended
	}
	r.gen++
	r.armed = true
	gen := r.gen
	time.AfterFunc(after, func() {
		a.post(func() {
			if gen == r.gen {
				r.armed = false
				a.autoRetry()
			}
		})
	})
}

func (a *App) autoRetry() {
	if a.conn.State != "disconnected" || a.retry.busy || a.switching() || !shouldAutoRetry(a.conn.ErrorType) {
		return
	}
	if a.conn.AuthRecoveryOwed {
		a.armRetry()
		return
	}
	a.retryConnection(true)
}

// windowActive retries at once when the user comes back to the window.
func (a *App) windowActive(active bool) {
	r := &a.retry
	was := !r.inactive
	r.inactive = !active
	if active && !was {
		a.countPollDay()
		a.checkUpdate()
	}
	if active && !was && r.armed && time.Since(r.lastAt) > retryFirst {
		a.stopRetrying()
		r.delay = 0
		a.autoRetry()
	}
}

func (a *App) retryConnection(automatic bool) {
	r := &a.retry
	if r.busy || a.switching() {
		return
	}
	a.stopRetrying()
	r.busy, r.automatic = true, automatic
	prev := a.conn
	if automatic {
		r.attempts++
		r.lastAt = time.Now()
	} else {
		a.conn.State, a.conn.Error, a.conn.Progress, a.conn.SyncStatus = "connecting", "", "Connecting to cluster...", nil
		a.pollConnection()
	}
	go func() {
		err := a.client.RetryConnection(context.Background(), automatic)
		a.post(func() {
			r.busy = false
			var ae *APIError
			switch {
			case err == nil:
				r.delay = 0
			case errors.As(err, &ae) && ae.Status == http.StatusConflict:
				if !automatic {
					a.conn = prev
					if ae.Code != "reconnect_superseded" && ae.Code != "switch_stopped" {
						a.toast = "Cluster retry unavailable: " + ae.Error()
					}
				}
			case a.conn.State != "connected":
				r.delay = min(max(r.delay, retryFirst)*2, retryMax)
				a.conn = prev
				a.conn.State, a.conn.Error = "disconnected", orDefault(err.Error(), prev.Error)
				a.conn.ErrorType = orDefault(errorTypeOf(err), prev.ErrorType)
				a.conn.Progress, a.conn.SyncStatus = "", nil
			}
			a.refreshConnection()
		})
	}()
}
