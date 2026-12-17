package nativeui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// The panel of running port forwards under the top bar's plug, the web UI's
// PortForwardManager.

const (
	listenLocal   = "127.0.0.1"
	listenNetwork = "0.0.0.0"

	// The panel opens by itself for a new forward and closes after this long,
	// unless the user does something in it.
	forwardsShownFor = 4 * time.Second
	// Shorter once the pointer has been over it and left.
	forwardsLeaveFor = 1500 * time.Millisecond
)

type forwardsPanel struct {
	open  bool
	armed bool // opened by itself, so it closes by itself
	hover bool
	until time.Time // when it does; zero until a frame sets it
	count int
	err   error

	busy map[string]string // what is being done to a forward, by its id

	editing string
	port    string
	input   ui.Handle
	focus   bool
}

// PortForwardRequest starts a forward. LocalPort 0 picks a free one.
type PortForwardRequest struct {
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName,omitempty"`
	ServiceName   string `json:"serviceName,omitempty"`
	PodPort       int    `json:"podPort"`
	LocalPort     int    `json:"localPort,omitempty"`
	ListenAddress string `json:"listenAddress,omitempty"`
}

func (c *Client) StartPortForward(ctx context.Context, req PortForwardRequest) (PortForward, error) {
	var out PortForward
	err := c.send(ctx, http.MethodPost, "/portforwards", nil, req, &out)
	return out, err
}

func (c *Client) StopPortForward(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/portforwards/"+url.PathEscape(id), nil, nil)
}

// again is the request that starts f over. A forward to a service goes
// through the service again: that finds a running pod if the first one is
// gone, and a pod need not declare the port the service routes to.
func (f PortForward) again(localPort int, listen string) PortForwardRequest {
	req := PortForwardRequest{Namespace: f.Namespace, PodName: f.PodName, PodPort: f.PodPort, LocalPort: localPort, ListenAddress: listen}
	if f.ServiceName != "" && f.ServicePort != 0 {
		req.PodName, req.ServiceName, req.PodPort = "", f.ServiceName, f.ServicePort
	}
	return req
}

func (f PortForward) portLabel() string {
	if f.ServicePort != 0 && f.ServicePort != f.PodPort {
		return fmt.Sprintf("%d → %d", f.ServicePort, f.PodPort)
	}
	return strconv.Itoa(f.PodPort)
}

// activeForwards are those running or failed.
func (a *App) activeForwards() (active []PortForward, failed int) {
	for _, f := range a.forwards {
		if f.Status == "stopped" {
			continue
		}
		active = append(active, f)
		if f.Status == "error" {
			failed++
		}
	}
	return active, failed
}

func (a *App) refreshForwards() {
	a.fwdSeq++
	seq := a.fwdSeq
	go func() {
		fwds, err := a.client.PortForwards(context.Background())
		if err != nil && !IsUnavailable(err) {
			log.Printf("[nativeui] Failed to list port forwards: %v", err)
		}
		a.post(func() {
			if seq != a.fwdSeq {
				return
			}
			a.fwd.err = err
			if err == nil {
				a.takeForwards(fwds)
			}
		})
	}()
}

func (a *App) takeForwards(fwds []PortForward) {
	a.forwards = fwds
	f := &a.fwd
	active, _ := a.activeForwards()
	before := f.count
	f.count = len(active)
	switch {
	case f.count == 0:
		a.showForwards(false)
	case f.count > before && !f.open:
		f.open, f.armed, f.until = true, true, time.Time{}
	}
}

// showForwards opens or closes the panel as the user asked: it then stays.
func (a *App) showForwards(open bool) {
	a.fwd.open, a.fwd.armed = open, false
	if !open {
		a.fwd.editing = ""
	}
}

// autoHideForwards closes a panel that opened by itself, but never under the
// pointer.
func (a *App) autoHideForwards(c *ui.Context, hovered bool) {
	f := &a.fwd
	left := f.hover && !hovered
	f.hover = hovered
	if !f.open || !f.armed || hovered {
		return
	}
	now := c.Now()
	if f.until.IsZero() || left {
		f.until = now.Add(cond(left, forwardsLeaveFor, forwardsShownFor))
	}
	if !now.Before(f.until) {
		a.showForwards(false)
		c.Invalidate()
		return
	}
	c.After(f.until.Sub(now))
}

// changeForward runs one change to a forward off the UI thread. A forward
// takes one at a time. msg says what was done, or what failed.
func (a *App) changeForward(id, what string, change func(context.Context) (msg string, err error)) {
	f := &a.fwd
	f.armed = false
	if f.busy[id] != "" {
		return
	}
	if f.busy == nil {
		f.busy = map[string]string{}
	}
	f.busy[id] = what
	go func() {
		msg, err := change(context.Background())
		a.post(func() {
			delete(f.busy, id)
			if err != nil {
				log.Printf("[nativeui] Port forward %s: %v", what, err)
				a.toast = msg + ": " + err.Error()
			} else if msg != "" {
				a.notice = msg
			}
			a.refreshForwards()
		})
	}()
}

func isNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

func (a *App) stopForward(id string) {
	a.changeForward(id, "stop", func(ctx context.Context) (string, error) {
		if err := a.client.StopPortForward(ctx, id); err != nil && !isNotFound(err) {
			return "Failed to stop port forward", err
		}
		return "", nil
	})
}

// retryForward starts a failed forward over. The failed one goes first: a
// start that fails stays listed too, and the two would both show.
func (a *App) retryForward(f PortForward) {
	a.changeForward(f.ID, "retry", func(ctx context.Context) (string, error) {
		err := a.client.StopPortForward(ctx, f.ID)
		if err == nil || isNotFound(err) {
			_, err = a.client.StartPortForward(ctx, f.again(f.LocalPort, f.ListenAddress))
		}
		if err != nil {
			return "Failed to retry port forward", err
		}
		return fmt.Sprintf("Port forward restarted. Now listening on localhost:%d", f.LocalPort), nil
	})
}

func (a *App) toggleForwardListen(f PortForward) {
	label := func(addr string) string { return cond(addr == listenNetwork, "network", "localhost") }
	next := cond(f.ListenAddress == listenNetwork, listenLocal, listenNetwork)
	a.changeForward(f.ID, "listen", func(ctx context.Context) (string, error) {
		if err := a.client.StopPortForward(ctx, f.ID); err != nil {
			return "Failed to change network access", err
		}
		if _, err := a.client.StartPortForward(ctx, f.again(f.LocalPort, next)); err != nil {
			return fmt.Sprintf("Port forward lost. The one on port %d (%s) was stopped, but starting it again as %s failed", f.LocalPort, label(f.ListenAddress), label(next)), err
		}
		return "", nil
	})
}

func (a *App) editForwardPort(f PortForward) {
	if a.fwd.busy[f.ID] != "" {
		return
	}
	a.fwd.armed = false
	a.fwd.editing, a.fwd.port, a.fwd.focus = f.ID, strconv.Itoa(f.LocalPort), true
}

func (a *App) setForwardPort(f PortForward, text string) {
	port, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || port < 1 || port > 65535 {
		a.toast = "Invalid port. It must be a number between 1 and 65535."
		return
	}
	a.fwd.editing = ""
	if port == f.LocalPort {
		return
	}
	a.changeForward(f.ID, "port", func(ctx context.Context) (string, error) {
		if err := a.client.StopPortForward(ctx, f.ID); err != nil {
			return "Failed to change local port", err
		}
		if _, err := a.client.StartPortForward(ctx, f.again(port, f.ListenAddress)); err != nil {
			return fmt.Sprintf("Port forward lost. The one on port %d was stopped, but starting it on port %d failed", f.LocalPort, port), err
		}
		return fmt.Sprintf("Port forward updated. Now listening on localhost:%d", port), nil
	})
}

func (a *App) openForward(f PortForward) {
	a.fwd.armed = false
	if err := a.OpenURL(f.URL()); err != nil {
		a.toast = "Could not open " + f.URL() + ": " + err.Error()
	}
}
