package nativeui

import (
	"context"
	"log"
)

// capsEntry is one namespace's answer from /api/capabilities.
type capsEntry struct {
	caps   *Capabilities
	failed bool // the read failed; the answer stays unknown
}

// capsFor is what Radar allows in namespace, read once per namespace and
// connection. It is nil until known: the controls stay, and the server still
// refuses what it does not allow. It is asked per namespace because a user
// may exec or write Helm releases in one namespace without being allowed to
// cluster-wide; the server folds --disable-exec and --disable-helm-write into
// every answer.
func (a *App) capsFor(namespace string) *Capabilities {
	if a.conn.State != "connected" {
		return nil
	}
	if e := a.caps[namespace]; e != nil {
		return e.caps
	}
	if a.caps == nil {
		a.caps = map[string]*capsEntry{}
	}
	e := &capsEntry{}
	a.caps[namespace] = e
	go func() {
		c, err := a.client.Capabilities(context.Background(), namespace)
		if err != nil {
			// Left unknown until the next connection or context change; asking
			// on every frame would hammer a failing server.
			log.Printf("[nativeui] Failed to read capabilities for %q: %v", namespace, err)
			a.post(func() { e.failed = true })
			return
		}
		a.post(func() { e.caps = &c })
	}()
	return nil
}

// execAllowed is false when --disable-exec or RBAC rules out pod exec in
// namespace.
func (a *App) execAllowed(namespace string) bool {
	c := a.capsFor(namespace)
	return c == nil || c.Exec
}

// helmWriteAllowed is false when --disable-helm-write or RBAC rules out Helm
// writes in namespace.
func (a *App) helmWriteAllowed(namespace string) bool {
	c := a.capsFor(namespace)
	return c == nil || c.HelmWrite
}
