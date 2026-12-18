package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	ra "github.com/skyhook-io/radar/pkg/resourceactions"
)

type bulkVerb int

const (
	bulkDelete bulkVerb = iota
	bulkRestart
	bulkScale
)

var bulkActionIDs = map[bulkVerb]map[string]ra.ActionID{
	bulkRestart: {
		"apps/deployments":     ra.ActionDeploymentRestart,
		"apps/statefulsets":    ra.ActionStatefulSetRestart,
		"apps/daemonsets":      ra.ActionDaemonSetRestart,
		"argoproj.io/rollouts": ra.ActionRolloutRestart,
	},
	bulkScale: {
		"apps/deployments":  ra.ActionDeploymentScale,
		"apps/statefulsets": ra.ActionStatefulSetScale,
	},
}

// bulkOffers is whether a verb works on many objects of a kind at once. A
// Velero Backup is deleted through Velero, one at a time, or its data stays
// behind.
func bulkOffers(item KindItem, v bulkVerb) bool {
	if v == bulkDelete {
		return !(item.Kind == "Backup" && item.Group == veleroGroup)
	}
	return bulkActionIDs[v][listKey(item)] != ""
}

type bulkTarget struct {
	namespace, name, uid string
	crossplane           *crossDeleteFact

	preview *ra.PreviewResponse
	err     error
	done    bool
	// unsure is a write whose answer never came: it may have happened, so it
	// is not sent again.
	unsure bool
}

func (t *bulkTarget) label() string { return strings.TrimPrefix(t.namespace+"/"+t.name, "/") }

// runs is whether confirming acts on the target. A delete that was refused
// may be tried again; a reviewed action needs a new preview first.
func (t *bulkTarget) runs(v bulkVerb) bool {
	if t.done || t.unsure {
		return false
	}
	return v == bulkDelete || (t.err == nil && t.preview != nil)
}

// bulkAction is one action on the objects picked in the table, as they were
// when the user chose it.
type bulkAction struct {
	verb    bulkVerb
	item    KindItem
	targets []*bulkTarget

	force        bool
	replicasText string
	current      int64 // what every target asks for now, -1 where they differ

	settleAt   time.Time // when the typed number is taken as meant
	previewed  string    // the parameters the previews are of
	previewing bool
	gen        int

	busy  bool
	title string // what went wrong, with note as its detail
	note  string
}

var errTargetReplaced = errors.New("it was replaced by another object of the same name since you selected it: select it again")

const (
	bulkWorkers    = 8
	maxReplicas    = 10000
	replicasSettle = 250 * time.Millisecond
)

// eachTarget runs fn on every target, a few at a time.
func eachTarget(targets []*bulkTarget, fn func(i int, t *bulkTarget)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, bulkWorkers)
	for i, t := range targets {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			fn(i, t)
		}()
	}
	wg.Wait()
}

func (b *bulkAction) replicas() (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(b.replicasText), 10, 64)
	return n, err == nil && n >= 0 && n <= maxReplicas
}

// params are the action's parameters, and false while the number typed is not
// one.
func (b *bulkAction) params() (json.RawMessage, bool) {
	if b.verb != bulkScale {
		return nil, true
	}
	n, ok := b.replicas()
	if !ok {
		return nil, false
	}
	return json.RawMessage(fmt.Sprintf(`{"replicas":%d}`, n)), true
}

func (b *bulkAction) running() []*bulkTarget {
	var out []*bulkTarget
	for _, t := range b.targets {
		if t.runs(b.verb) {
			out = append(out, t)
		}
	}
	return out
}

// previewKey tells one set of parameters from another, and from none asked.
func previewKey(params json.RawMessage) string { return "p" + string(params) }

// ready is whether what would run is what the previews showed.
func (b *bulkAction) ready() bool {
	p, ok := b.params()
	if !ok || b.busy || b.previewing || len(b.running()) == 0 {
		return false
	}
	return b.verb == bulkDelete || b.previewed == previewKey(p)
}

func (a *App) togglePicking() {
	l := &a.lst
	l.picking = !l.picking
	l.picked = nil
}

func (a *App) startBulk(v bulkVerb) {
	l := &a.lst
	b := &bulkAction{verb: v, item: a.item, current: -1}
	for _, r := range l.all {
		if !l.picked[r.UID] {
			continue
		}
		if len(b.targets) == 0 {
			b.current = r.replicas
		} else if b.current != r.replicas {
			b.current = -1
		}
		b.targets = append(b.targets, &bulkTarget{namespace: r.Namespace, name: r.Name, uid: r.UID, crossplane: r.crossplane})
	}
	if len(b.targets) == 0 {
		return
	}
	b.replicasText = strconv.FormatInt(max(b.current, 0), 10)
	a.bulk = b
}

// previewBulk asks the server what the action would do to each target, once
// for each set of parameters.
func (a *App) previewBulk(b *bulkAction) {
	params, ok := b.params()
	key := previewKey(params)
	if b.verb == bulkDelete || !ok || b.previewed == key || b.busy {
		return
	}
	b.gen++
	gen := b.gen
	b.previewed, b.previewing, b.title, b.note = key, true, "", ""
	id := bulkActionIDs[b.verb][listKey(b.item)]
	var ask []*bulkTarget
	for _, t := range b.targets {
		t.preview = nil
		// Another number is another change, to make on those done too.
		t.done = false
		if t.unsure || errors.Is(t.err, errTargetReplaced) {
			continue
		}
		t.err = nil
		ask = append(ask, t)
	}
	go func() {
		got := make([]ra.PreviewResponse, len(ask))
		errs := make([]error, len(ask))
		eachTarget(ask, func(i int, t *bulkTarget) {
			got[i], errs[i] = a.client.PreviewAction(context.Background(), id, ra.TargetRef{Namespace: t.namespace, Name: t.name}, params)
		})
		a.post(func() {
			if gen != b.gen {
				return
			}
			b.previewing = false
			moved := false
			for i, t := range ask {
				switch {
				case errs[i] != nil:
					t.err = errs[i]
					moved = moved || IsContextChanged(errs[i])
				case t.uid != "" && got[i].Target.UID != t.uid:
					t.err = errTargetReplaced
				default:
					t.preview = &got[i]
				}
			}
			if moved {
				a.refreshCluster()
			}
		})
	}()
}

// runBulk acts on every target that can be, and leaves the dialog open with
// those that failed.
func (a *App) runBulk(b *bulkAction) {
	if !b.ready() {
		return
	}
	params, _ := b.params()
	id := bulkActionIDs[b.verb][listKey(b.item)]
	run := b.running()
	b.busy, b.title, b.note = true, "", ""
	verb, force := b.verb, b.force
	go func() {
		errs := make([]error, len(run))
		deleted := make([]DeleteResult, len(run))
		noop := make([]bool, len(run))
		eachTarget(run, func(i int, t *bulkTarget) {
			ctx := context.Background()
			switch {
			case verb != bulkDelete:
				res, err := a.client.ExecuteAction(ctx, id, ra.TargetRef{Namespace: t.namespace, Name: t.name}, params, t.preview.FromPreview)
				errs[i], noop[i] = err, res.Outcome == ra.OutcomeNoop
			case force:
				deleted[i], errs[i] = a.client.ForceDelete(ctx, b.item, t.namespace, t.name)
			default:
				deleted[i], errs[i] = a.client.Delete(ctx, b.item, t.namespace, t.name, t.uid, "")
			}
		})
		a.post(func() {
			b.busy = false
			a.finishBulk(b, run, errs, deleted, noop)
		})
	}()
}

func (a *App) finishBulk(b *bulkAction, run []*bulkTarget, errs []error, deleted []DeleteResult, noop []bool) {
	var failed []string
	var gone []DeleteResult
	unsure, unchanged, moved := 0, 0, false
	for i, t := range run {
		err := errs[i]
		if err == nil {
			t.done, t.err = true, nil
			a.lst.pick(t.uid, false)
			gone = append(gone, deleted[i])
			if noop[i] {
				unchanged++
			}
			continue
		}
		log.Printf("[nativeui] Bulk action on %s %s failed: %v", b.item.Kind, t.label(), err)
		t.err, t.preview = err, nil
		// A refusal has a status; without one the answer was lost, not given.
		if errorStatus(err) == 0 {
			t.unsure = true
			unsure++
		}
		moved = moved || IsContextChanged(err)
		failed = append(failed, t.label()+": "+err.Error())
	}
	if moved {
		a.refreshCluster()
	}
	a.reloadList()
	if d := a.detail; d != nil && d.item.ID() == b.item.ID() {
		a.loadDetail()
	}
	done := len(run) - len(failed)
	if done > 0 {
		a.notice = bulkDone(b, done, unchanged, gone)
	}
	if len(failed) == 0 {
		for _, t := range b.targets {
			if t.err != nil {
				return // it was blocked before the run, and stays to be read
			}
		}
		if a.bulk == b {
			a.bulk = nil
		}
		return
	}
	b.title = fmt.Sprintf("Failed for %d of %d workloads", len(failed), len(run))
	if b.verb == bulkDelete {
		b.title = fmt.Sprintf("Failed to delete %d of %d resources", len(failed), len(run))
	}
	if unsure > 0 {
		b.title = "Radar could not tell whether every change took effect"
	}
	b.note = strings.Join(failed, "\n")
}

func bulkDone(b *bulkAction, n, unchanged int, gone []DeleteResult) string {
	if b.verb != bulkDelete {
		if unchanged == n {
			return "Nothing changed: the workloads were already like that"
		}
		return cond(b.verb == bulkRestart, "Workloads restarting", "Workloads scaled") + fmt.Sprintf(" (%d)", n)
	}
	waiting, deleting, unread := 0, 0, 0
	for _, r := range gone {
		switch {
		case len(r.PendingFinalizers) > 0:
			waiting++
		case r.ObservationError != "":
			unread++
		case r.DeletionTimestamp != "":
			deleting++
		}
	}
	switch {
	case waiting > 0:
		return "Deleting — " + plural(waiting, "resource", "resources") + " waiting on finalizers"
	case unread > 0:
		return fmt.Sprintf("Deletion accepted for %s; completion unconfirmed for %d", plural(n, "resource", "resources"), unread)
	case deleting > 0:
		return "Deleting " + plural(deleting, "resource", "resources") + "…"
	}
	return plural(n, "resource", "resources") + " deleted"
}

// ForceDelete deletes an object without waiting for its finalizers or its
// grace period. The server takes no preconditions with it.
func (c *Client) ForceDelete(ctx context.Context, item KindItem, namespace, name string) (DeleteResult, error) {
	q := url.Values{"force": {"true"}}
	if g := item.groupParam(); g != "" {
		q.Set("group", g)
	}
	var out DeleteResult
	err := c.send(ctx, http.MethodDelete, "/resources/"+item.Resource+"/"+url.PathEscape(firstNonEmpty(namespace, "_"))+"/"+url.PathEscape(name), q, nil, &out)
	return out, err
}
