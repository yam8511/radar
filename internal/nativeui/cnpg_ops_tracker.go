package nativeui

import (
	"context"
	"log"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// Follows the operations requested on a Cluster in this window while its page
// is drawn (web/src/components/cnpg/operations/CNPGOperationTracker.tsx).

const (
	pgOpPoll = 5 * time.Second
	// pgOpMost and pgOpKeep bound the list: finished operations leave it.
	pgOpMost = 50
	pgOpKeep = 30 * time.Minute
)

// pgOpSource is one read an operation is judged by. at is when the last good
// read was asked for: an answer asked for before the write says nothing of it.
type pgOpSource[T any] struct {
	data   T
	at     time.Time
	tried  bool
	busy   bool
	failed bool
	due    time.Time
}

func (s *pgOpSource[T]) read() pgOpRead { return pgOpRead{at: s.at, failed: s.failed} }

// pgOpWatch is the reads of one Cluster.
type pgOpWatch struct {
	facts     pgOpSource[cnpgsvc.CNPGClusterCapabilitiesResponse]
	ha        pgOpSource[cnpgsvc.CNPGClusterHAResponse]
	runtime   pgOpSource[cnpgsvc.CNPGClusterRuntimeResponse]
	workspace pgOpSource[cnpgWorkspace]
}

func pgOpAsk[T any](a *App, s *pgOpSource[T], read func(context.Context) (T, error), done func()) {
	now := time.Now()
	if s.busy || now.Before(s.due) {
		return
	}
	s.busy, s.due = true, now.Add(pgOpPoll)
	go func() {
		v, err := read(context.Background())
		a.post(func() {
			s.busy, s.tried, s.failed = false, true, err != nil
			if err == nil {
				s.data, s.at = v, now
			} else {
				log.Printf("[nativeui] Failed to read what a followed operation did: %v", err)
			}
			done()
		})
	}()
}

func (a *App) trackPGOp(op *pgOp) {
	s := &a.cnpgOps
	s.nextID++
	op.id, op.started, op.state = s.nextID, time.Now(), pgOpRequested
	op.progressed = op.started
	pgOpSupersede(s.ops, op)
	s.ops = append(s.ops, op)
	s.prune(op.started)
	if w := s.watch[s.clusterKey(op)]; w != nil {
		w.facts.due, w.ha.due, w.runtime.due, w.workspace.due = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	}
}

func (s *cnpgOpsState) clusterKey(op *pgOp) string {
	return s.key(cnpgTarget{"Cluster", op.namespace, op.cluster}, op.context)
}

func (s *cnpgOpsState) prune(now time.Time) {
	s.ops = slices.DeleteFunc(s.ops, func(o *pgOp) bool { return !o.finished.IsZero() && now.Sub(o.finished) > pgOpKeep })
	for len(s.ops) > pgOpMost {
		// The oldest finished one goes first, then simply the oldest.
		i := max(0, slices.IndexFunc(s.ops, func(o *pgOp) bool { return !o.finished.IsZero() }))
		s.ops = slices.Delete(s.ops, i, i+1)
	}
}

// opsOf are the operations requested on one Cluster. With uid, those on
// another Cluster of that name are left out.
func (s *cnpgOpsState) opsOf(cluster, namespace, name, uid string) []*pgOp {
	var out []*pgOp
	for _, o := range s.ops {
		if o.context == cluster && o.namespace == namespace && o.cluster == name && (uid == "" || o.clusterUID == "" || o.clusterUID == uid) {
			out = append(out, o)
		}
	}
	return out
}

func (w *pgOpWatch) seen(now time.Time, ns, name string, needsRuntime bool) pgOpSeen {
	s := pgOpSeen{now: now, factsRead: w.facts.read(), haRead: w.ha.read(), clusterRead: w.workspace.read(), backupsRead: w.workspace.read()}
	idents := []pgOpRead{}
	if !w.facts.at.IsZero() {
		s.facts, s.factsRead.uid = &w.facts.data.Facts, w.facts.data.UID
		idents = append(idents, s.factsRead)
	}
	if !w.ha.at.IsZero() {
		s.ha, s.haRead.uid = &w.ha.data, string(w.ha.data.Cluster.UID)
		idents = append(idents, s.haRead)
	}
	if !w.workspace.at.IsZero() {
		for _, c := range w.workspace.data.Objects["clusters"] {
			if str(c, "metadata", "namespace") == ns && str(c, "metadata", "name") == name {
				s.cluster, s.clusterRead.uid = c, str(c, "metadata", "uid")
			}
		}
		idents = append(idents, s.clusterRead)
		cov := w.workspace.data.coverage("backups")
		s.backups, s.backupsOK = w.workspace.data.Objects["backups"], pgOpCovers(cov, ns)
	}
	s.identityFailed = w.facts.failed || w.ha.failed || w.workspace.failed
	s.identityPending = !w.facts.tried || !w.ha.tried || !w.workspace.tried
	if needsRuntime {
		s.runtimeRead = w.runtime.read()
		if !w.runtime.at.IsZero() {
			s.runtime, s.runtimeRead.uid = &w.runtime.data, string(w.runtime.data.Cluster.UID)
			idents = append(idents, s.runtimeRead)
		}
		s.identityFailed = s.identityFailed || w.runtime.failed
		s.identityPending = s.identityPending || !w.runtime.tried
	}
	for _, r := range idents {
		if r.uid != "" && !r.failed && r.at.After(s.identity.at) {
			s.identity = r
		}
	}
	return s
}

// pgOpCovers is whether a kind was read in ns.
func pgOpCovers(cov integration.KindCoverage, ns string) bool {
	switch {
	case cov.State != "partial":
		return cov.State == "full"
	case cov.AllowedNamespaces != nil:
		return slices.Contains(cov.AllowedNamespaces, ns)
	case cov.DeniedNamespaces != nil || cov.UncachedNamespaces != nil:
		return !slices.Contains(cov.DeniedNamespaces, ns) && !slices.Contains(cov.UncachedNamespaces, ns)
	}
	return false
}

// followPGOps reads what the Cluster's unfinished operations are judged by,
// and judges them.
func (a *App) followPGOps(c *ui.Context, ns, name string) {
	s := &a.cnpgOps
	followed := slices.DeleteFunc(s.opsOf(a.context, ns, name, ""), func(o *pgOp) bool { return !o.followed() })
	if len(followed) == 0 || a.switching() {
		return
	}
	needsRuntime := slices.ContainsFunc(followed, func(o *pgOp) bool {
		return slices.Contains([]string{"switchover", "unfence", "restart", "restartInstance", "destroyInstance"}, o.kind)
	})
	c.After(pgOpPoll)
	key := s.key(cnpgTarget{"Cluster", ns, name}, a.context)
	w := s.watch[key]
	if w == nil {
		w = &pgOpWatch{}
		if s.watch == nil {
			s.watch = map[string]*pgOpWatch{}
		}
		s.watch[key] = w
	}
	judge := func() {
		seen := w.seen(time.Now(), ns, name, needsRuntime)
		done := false
		for _, o := range followed {
			o.advance(seen)
			done = done || !o.followed()
		}
		if done {
			// The page beside the tracker may show an older read.
			a.refreshCNPG()
		}
	}
	pgOpAsk(a, &w.facts, func(ctx context.Context) (cnpgsvc.CNPGClusterCapabilitiesResponse, error) {
		return a.client.CNPGClusterCapabilities(ctx, ns, name)
	}, judge)
	pgOpAsk(a, &w.ha, func(ctx context.Context) (cnpgsvc.CNPGClusterHAResponse, error) {
		return a.client.CNPGClusterHA(ctx, ns, name)
	}, judge)
	pgOpAsk(a, &w.workspace, func(ctx context.Context) (cnpgWorkspace, error) {
		return a.client.CNPGWorkspace(ctx, []string{ns})
	}, judge)
	if needsRuntime {
		pgOpAsk(a, &w.runtime, func(ctx context.Context) (cnpgsvc.CNPGClusterRuntimeResponse, error) {
			return a.client.CNPGClusterRuntime(ctx, ns, name)
		}, judge)
	}
}

func pgOpDot(c *ui.Context, p *palette, st pgOpState) {
	ink := p.Text3
	if t := pgOpStateTone[st]; t != ToneNeutral {
		ink = toneInk(p, t)
	}
	ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(ink)
}

// cnpgOperations shows the operations being followed on one Cluster.
func (a *App) cnpgOperations(c *ui.Context, p *palette, namespace, name string) {
	uid := ""
	if d := a.detail; d != nil && isCNPGCluster(d.item) && d.namespace == namespace && d.name == name {
		uid = str(d.read.Resource, "metadata", "uid")
	}
	a.followPGOps(c, namespace, name)
	ops := a.cnpgOps.opsOf(a.context, namespace, name, uid)
	if len(ops) == 0 {
		return
	}
	lead := ops[len(ops)-1]
	for _, o := range ops {
		if o.followed() {
			lead = o
		}
	}
	b := ui.ButtonBase(c).Label("Operations on this cluster").Row().Gap(6).Padding(6, 10).Radius(6).AlignItems(ui.Center).MinWidth(0).MaxWidth(300).Cursor(ui.CursorPointer)
	b.Background(cond(b.Hovered(), p.Hover, p.Surface)).Border(1, p.Border)
	b.Children(func() {
		pgOpDot(c, p, lead.state)
		ui.Text(c, lead.label).FontSize(12).TextColor(p.Text).SingleLine().MinWidth(0)
		ui.Text(c, "· "+pgOpStateText[lead.state]).FontSize(12).TextColor(p.Text3).SingleLine().Shrink(0)
		if len(ops) > 1 {
			ui.Text(c, "+"+strconv.Itoa(len(ops)-1)).FontSize(12).TextColor(p.Text3).Shrink(0)
		}
	})
	if b.Clicked() {
		a.cnpgOps.listed = &cnpgTarget{"Cluster", namespace, name}
	}
}

// pgOpListView is the operations of one Cluster with their steps.
func (a *App) pgOpListView(c *ui.Context) {
	s := &a.cnpgOps
	t := s.listed
	if t == nil {
		return
	}
	ops := s.opsOf(a.context, t.Namespace, t.Name, "")
	if len(ops) == 0 {
		s.listed = nil
		return
	}
	p := a.pal()
	if !overlayDialog(c.Key("cnpg-op-list"), p, "Operations on this cluster", 576, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Operations in this window", "Cluster "+t.Namespace+"/"+t.Name, close)
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(10).MinWidth(0).Children(func() {
				for i := len(ops) - 1; i >= 0; i-- {
					o := ops[i]
					ui.Column(c.Key(o.id)).Gap(4).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0).Children(func() { a.pgOpRow(c, p, o) })
				}
			})
		})
	}) {
		s.listed = nil
	}
}

func (a *App) pgOpRow(c *ui.Context, p *palette, o *pgOp) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, o.label).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine().Grow(1).Basis(0).MinWidth(0)
		webBadge(c, pgOpStateText[o.state], pgOpStateTone[o.state])
		if o.ended() || o.state == pgOpUnobservable {
			if a.iconButton(c.Key("dismiss"), lucide.X(), "Dismiss "+o.label, p.Text3) {
				a.cnpgOps.ops = slices.DeleteFunc(a.cnpgOps.ops, func(x *pgOp) bool { return x == o })
			}
		}
	})
	setHint(c, p, "requested "+ago(o.started)+" · "+cond(o.checked.IsZero(), "not yet checked in this window", "last checked "+ago(o.checked)))
	if o.detail != "" {
		setSmall(c, p, o.detail)
	}
	for i, s := range o.steps {
		ui.Row(c.Key(i)).Gap(6).AlignItems(ui.Start).MinWidth(0).Children(func() {
			icon, ink, label := lucide.Circle(), p.Text3, "not yet"
			switch s.done {
			case pgOpYes:
				icon, ink, label = lucide.Check(), p.AccentText, "done"
			case pgOpDark:
				icon, label = lucide.CircleQuestionMark(), "not observable"
			}
			ui.Icon(c, icon).FontSize(12).TextColor(ink).Shrink(0).MarginTop(2).Label(label)
			ui.Text(c, s.label).FontSize(12).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0)
		})
	}
	ui.Row(c.Key("more")).Gap(14).Children(func() {
		if (o.kind == "backup" || o.kind == "run") && o.target != "" {
			if setLink(c, p, "open", "Open Backup", false) {
				a.cnpgOps.listed = nil
				a.openRef("Backup", cnpgGroup, o.namespace, o.target)
			}
		}
		if setLink(c, p, "handoff", "Copy handoff", false) {
			c.WriteClipboard(o.handoff())
			a.notice = "Handoff copied"
		}
	})
}
