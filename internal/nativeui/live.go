package nativeui

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"
)

// changeBatch is what the event stream reported since the last flush.
type changeBatch struct {
	kinds   map[string]bool // Kind of every changed object
	objects map[string]bool // Kind/namespace/name
	cluster bool            // connection or context changed
}

func (b *changeBatch) empty() bool {
	return len(b.kinds) == 0 && !b.cluster
}

// coalescer gathers stream events and hands them to the UI thread at most
// once per window: a busy cluster sends hundreds of changes a second, and
// each would otherwise rebuild the window.
type coalescer struct {
	mu      sync.Mutex
	batch   changeBatch
	pending bool
	window  time.Duration
	flush   func(changeBatch)
}

func newCoalescer(window time.Duration, flush func(changeBatch)) *coalescer {
	return &coalescer{window: window, flush: flush}
}

func (c *coalescer) add(ev StreamEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch ev.Name {
	case "k8s_event":
		var ch struct {
			Kind      string `json:"kind"`
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		}
		if json.Unmarshal(ev.Data, &ch) != nil || ch.Kind == "" {
			return
		}
		if c.batch.kinds == nil {
			c.batch.kinds, c.batch.objects = map[string]bool{}, map[string]bool{}
		}
		c.batch.kinds[ch.Kind] = true
		c.batch.objects[ch.Kind+"/"+ch.Namespace+"/"+ch.Name] = true
	case "connection_state", "context_changed", "deferred_ready":
		c.batch.cluster = true
	default:
		return
	}
	if !c.pending {
		c.pending = true
		time.AfterFunc(c.window, c.fire)
	}
}

func (c *coalescer) fire() {
	c.mu.Lock()
	b := c.batch
	c.batch, c.pending = changeBatch{}, false
	c.mu.Unlock()
	if !b.empty() {
		c.flush(b)
	}
}

// watch keeps the event stream open, reopening it after it ends.
func (a *App) watch(ctx context.Context) {
	co := newCoalescer(500*time.Millisecond, func(b changeBatch) {
		a.post(func() { a.applyChanges(b) })
	})
	backoff := time.Second
	for ctx.Err() == nil {
		opened := time.Now()
		err := a.client.Stream(ctx, "/events/stream", nil, func(ev StreamEvent) {
			if ev.Name == "connection_state" {
				a.post(func() { a.live = true })
			}
			co.add(ev)
		})
		a.post(func() { a.live = false })
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("[nativeui] Event stream ended: %v", err)
		}
		if time.Since(opened) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

// applyChanges reloads what a batch of changes touched.
func (a *App) applyChanges(b changeBatch) {
	a.pageChanged()
	if b.cluster {
		// Its progress comes as such changes too; the rest waits for the end.
		if a.switching() || a.conn.State != "connected" {
			a.refreshConnection()
			return
		}
		a.refreshCluster()
		a.reloadList()
		if a.detail != nil {
			a.loadDetail()
		}
		return
	}
	if b.kinds[a.item.Kind] {
		a.reloadList()
	}
	d := a.detail
	if d == nil {
		return
	}
	if b.objects[d.item.Kind+"/"+d.namespace+"/"+d.name] {
		a.loadDetail()
	} else if d.full && d.concerns(b) {
		a.refreshTab()
		if d.facts != nil {
			a.loadFacts(d)
		}
	}
	if b.kinds["Event"] && d.eventsLoaded {
		a.loadEvents()
	}
}

// concerns is whether a batch touched something the object's page draws. A Pod
// or ReplicaSet just created is in none of it yet, but is named after its
// workload.
func (d *detailState) concerns(b changeBatch) bool {
	known := map[string]bool{}
	if d.graph != nil {
		for _, n := range d.graph.data.Nodes {
			known[n.resourceKind()+"/"+n.namespace()+"/"+n.Name] = true
		}
	}
	if d.facts != nil {
		for _, x := range d.facts.pods {
			known["Pod/"+d.namespace+"/"+x.Name] = true
		}
	}
	for o := range b.objects {
		kind, rest, _ := strings.Cut(o, "/")
		if known[o] || (kind == "Pod" || kind == "ReplicaSet") && strings.HasPrefix(rest, d.namespace+"/"+d.name+"-") {
			return true
		}
	}
	return false
}
