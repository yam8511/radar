package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// The Declarations screen (web/src/components/cnpg/CNPGDeclarations.tsx).

var pgScreenDeclKeys = []string{"clusters", "databases", "publications", "subscriptions", "databaseRoles"}

func (a *App) cnpgDeclarationsScreen(c *ui.Context, _ *theme.Tokens) {
	v := a.cnpg
	p := a.pal()
	s := a.pgScreens()
	scope, _, _ := strings.Cut(s.cluster, "/")
	complete := true
	for _, k := range pgScreenDeclKeys {
		cov := covOf(v.data.Coverage, k)
		complete = complete && cov != nil && (cov.State == "notInstalled" || readable(*cov, scope))
	}
	all := pgScreenDeclGroups(v.data, v.fleet.Rows, s.cluster)
	failed, pending := 0, 0
	for i := range all {
		failed += all[i].count("failed")
		pending += all[i].count("pending")
	}
	groups := pgScreenDeclShown(all, s.show)
	pgScreenBody(c, func() {
		a.pgScreenCoverage(c, p, &v.cnpgSource, []string{"clusters", "databases", "databaseRoles", "publications", "subscriptions", "poolers"}, "", false)
		states := []string{"", "failed", "pending"}
		sel := max(slices.Index(states, s.show), 0)
		ui.ScrollHorizontal(c.Key("show")).Shrink(0).Children(func() {
			if a.segments(c, []string{"All declarations", "Not applied", "Pending"},
				[]string{"", pgLowerCount(failed, !complete, "Unknown"), pgLowerCount(pending, !complete, "Unknown")}, &sel) {
				s.show = states[sel]
			}
		})
		a.pgClusterChip(c, p, s)
		if len(groups) == 0 {
			text := pgCoverageEmpty(pgScreenWorstCoverage(v.data, pgScreenDeclKeys...), "declarations")
			switch s.show {
			case "failed":
				text = "No declaration in this scope is reported as not applied."
			case "pending":
				text = "No declaration in this scope is waiting for the operator."
			}
			if s.show != "" && !complete {
				text += " Some declarations are not readable with your access."
			}
			ui.Box(c.Key("none")).Padding(18, 16).Radius(12).Border(1, p.Border).Background(p.Surface).Shrink(0).Children(func() {
				ui.Text(c, text).FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0)
			})
		}
		for i := range groups {
			a.pgScreenDeclCard(c.Key(groups[i].namespace+"/"+groups[i].cluster), p, &groups[i], s.show)
		}
		if s.show == "" {
			a.pgScreenLogicalCard(c, p, s)
		}
	})
}

func (a *App) pgScreenDeclCard(c *ui.Context, p *palette, g *pgScreenDeclGroup, show string) {
	matched, failed := g.count(show), 0
	if show != "pending" {
		failed = g.count("failed")
	}
	noSources := !slices.ContainsFunc(g.items, func(d pgScreenDecl) bool { return d.source != "" })
	blocks := pgScreenDeclBlocks(g.items, show)
	hasDatabases := slices.ContainsFunc(blocks, func(b pgScreenDeclBlock) bool { return !b.roles })
	ui.Column(c).Radius(12).Border(1, p.Border).Background(p.Surface).Shrink(0).MinWidth(0).Children(func() {
		ui.Row(c.Key("head")).GapX(12).GapY(4).Wrap().Padding(10, 16).AlignItems(ui.Center).MinWidth(0).Children(func() {
			if g.visible {
				a.pgScreenRefLink(c.Key("cluster"), p, g.cluster, "Cluster", g.namespace, g.cluster).FontSize(14).FontWeight(600)
			} else {
				ui.Text(c.Key("cluster"), g.cluster).FontSize(14).FontWeight(600).TextColor(p.Text)
			}
			small(c, g.namespace, p.Text3)
			text := plural(matched, "declaration", "declarations")
			if failed > 0 {
				text += fmt.Sprintf(" · %d not reconciled", failed)
			}
			if !g.visible {
				text += " · target cluster not visible"
			}
			small(c, text, cond(failed > 0, p.Warning, p.Text3))
			if noSources {
				small(c, "no GitOps source recorded on any of them", p.Text3)
			}
		})
		for i := range blocks {
			b := &blocks[i]
			ui.Column(c.Key("block:"+cond(b.roles, "roles", "db/"+b.database))).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
				switch {
				case b.roles:
					if hasDatabases {
						ui.Text(c.Key("roles"), "ROLES").FontSize(11).FontWeight(500).LetterSpacing(0.3).TextColor(p.Text3).Padding(10, 16, 4, 16)
					}
				case b.head != nil:
					a.pgScreenDeclRow(c.Key(b.head.key), p, b.head, noSources, false)
				default:
					ui.Row(c.Key("undeclared")).Gap(8).Wrap().Padding(10, 16, 4, 16).AlignItems(ui.Center).MinWidth(0).Children(func() {
						small(c, "Database", p.Text3)
						ui.Text(c, b.database).Font(fontMono).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0)
						small(c, "no Database declaration", p.Text3)
					})
				}
				for j := range b.children {
					a.pgScreenDeclRow(c.Key(b.children[j].key), p, &b.children[j], noSources, !b.roles)
				}
			})
		}
	})
}

// pgScreenDeclRow is one declaration; sourceStated leaves out the GitOps
// column the card's title already answered for.
func (a *App) pgScreenDeclRow(c *ui.Context, p *palette, d *pgScreenDecl, sourceStated, nested bool) {
	b := ui.ButtonBase(c).Label(d.kind+" "+d.pgName).Row().GapX(16).GapY(6).Padding(10, 16).AlignItems(ui.Start).Justify(ui.Start).MinWidth(0).Cursor(ui.CursorPointer)
	if !sourceStated {
		b.Wrap()
	}
	switch {
	case !d.field && a.pgScreenInspected(d.opens, cnpgGroup, d.ns, d.name):
		b.Background(p.Selection)
	case b.Hovered():
		b.Background(p.Hover.Alpha(0.5))
	}
	badge, tone := "Pending", ToneNeutral
	switch d.state {
	case "applied":
		badge, tone = "Applied", ToneHealthy
	case "failed":
		badge, tone = "Not applied", ToneDegraded
	}
	b.Children(func() {
		what := func() {
			ui.Row(c).GapX(8).GapY(2).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, d.pgName).Font(fontMono).FontSize(13.5).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
				pgScreenSub(c, p, "· "+d.kind+cond(d.field, "", " "+d.name))
				if d.meta != "" {
					pgScreenSub(c, p, d.meta)
				}
			})
			if d.err != "" {
				ui.Row(c.Key("err")).Gap(6).AlignItems(ui.Start).MinWidth(0).FillWidth().Children(func() {
					ui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(p.Warning).Shrink(0).MarginTop(1)
					ui.Text(c, "Controller error: "+d.err).FontSize(12).TextColor(p.Warning).Wrap().Grow(1).Basis(0).MinWidth(0)
				})
			}
		}
		ui.Row(c.Key("what")).Grow(1.6).Basis(cond[float32](sourceStated, 0, 190)).MinWidth(0).AlignItems(ui.Start).Children(func() {
			col := ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start)
			if nested {
				col.MarginLeft(8).PaddingLeft(16).BorderWidth(0, 0, 0, 1).BorderColor(p.Border)
			}
			col.Children(what)
		})
		state := ui.Column(c.Key("state")).Gap(4).MinWidth(92)
		if sourceStated {
			state.MaxWidthPercent(45).Shrink(0).AlignItems(ui.End)
		} else {
			state.Grow(0.8).Basis(95).AlignItems(ui.Start)
		}
		state.Children(func() {
			webBadge(c, badge, tone)
			small(c, "Inspect →", p.AccentText)
			if d.state == "pending" {
				pgScreenSub(c, p, "awaiting the operator for the current spec")
			}
			if d.field {
				pgScreenSub(c, p, "field of the Cluster")
			}
		})
		if !sourceStated {
			ui.Text(c.Key("source"), orDefault(d.source, "GitOps source not recorded")).FontSize(12).
				TextColor(cond(d.source == "", p.Text3, p.Text2)).Wrap().Grow(1).Basis(100).MinWidth(0)
		}
	})
	if b.Clicked() {
		a.openRef(d.opens, cnpgGroup, d.ns, d.name)
	}
}

// pgScreenRefLink is a link to a CloudNativePG object.
func (a *App) pgScreenRefLink(c *ui.Context, p *palette, label, kind, ns, name string) ui.Element {
	t := ui.Text(c, label).FontSize(13).TextColor(p.AccentText).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().
		Label(kind + " " + label).Wrap().MinWidth(0)
	if t.Hovered() {
		t.Underline().UnderlineOffset(2)
	}
	if t.Clicked() {
		a.openRef(kind, cnpgGroup, ns, name)
	}
	return t
}

// pgScreenSlots reads the publisher's runtime every few seconds while its row
// is drawn. A denial stays one until the caller's access changes.
func (a *App) pgScreenSlots(pub pgHAPublisher) *pgScreenRead[cnpgsvc.CNPGClusterRuntimeResponse] {
	if pub.cluster == nil {
		return nil
	}
	s := a.pgScreens()
	key := pub.namespace + "/" + pub.name
	r := s.slots[key]
	if r == nil {
		r = &pgScreenRead[cnpgsvc.CNPGClusterRuntimeResponse]{}
		s.slots[key] = r
	}
	if a.switching() || a.cnpg.due == nil || r.ok && r.data.Permission.Proxy == "denied" {
		return r
	}
	pgScreenPoll(a, a.cnpg.due, "slots:"+key, r, 5*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterRuntimeResponse, error) {
		return a.client.CNPGClusterRuntime(ctx, pub.namespace, pub.name)
	})
	return r
}

func (a *App) pgScreenLogicalCard(c *ui.Context, p *palette, s *cnpgScreenState) {
	w := &a.cnpg.data
	var paths []pgHALogicalPath
	for _, sub := range w.list("subscriptions") {
		paths = append(paths, pgHALogicalPathOf(sub, w.list("clusters"), w.list("publications"), w.list("poolers"), nil))
	}
	if s.cluster != "" {
		paths = slices.DeleteFunc(paths, func(l pgHALogicalPath) bool {
			return l.sub.GetNamespace()+"/"+specCluster(l.sub) != s.cluster && (l.publisher.cluster == nil || l.publisher.namespace+"/"+l.publisher.name != s.cluster)
		})
	}
	if len(paths) == 0 {
		return
	}
	ui.Column(c.Key("logical")).Radius(12).Border(1, p.Border).Background(p.Surface).Shrink(0).MinWidth(0).Children(func() {
		ui.Row(c.Key("head")).GapX(12).GapY(2).Wrap().Padding(10, 16).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, "Logical replication").FontSize(14).FontWeight(600).TextColor(p.Text)
			pgScreenSub(c, p, "Each Subscription to its publication and the slot the publisher keeps for it · Subscriptions created in SQL are not listed")
		})
		for i := range paths {
			l := &paths[i]
			ui.Column(c.Key(l.sub.GetNamespace()+"/"+l.sub.GetName())).Gap(6).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).MinWidth(0).Children(func() {
				a.pgScreenLogicalRow(c, p, l)
			})
		}
	})
}

// pgScreenLogicalRow is the chain Subscription → Publication → slot.
func (a *App) pgScreenLogicalRow(c *ui.Context, p *palette, l *pgHALogicalPath) {
	ns, cluster, dbname := l.sub.GetNamespace(), specCluster(l.sub), str(l.sub.Object, "spec", "dbname")
	var seen loaded[cnpgsvc.CNPGClusterRuntimeResponse]
	if slots := a.pgScreenSlots(l.publisher); slots != nil {
		seen = slots.loaded
		pgScreenStale(c, p, slots.err, slots.ok, slots.at)
	}
	hop := func(label string, from bool, body func()) {
		ui.Row(c.Key(label)).Gap(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
			if from {
				ui.Icon(c, lucide.ArrowRight()).FontSize(14).TextColor(p.Text3).Shrink(0).MarginTop(16)
			}
			ui.Column(c).Gap(2).MinWidth(0).AlignItems(ui.Start).Children(func() {
				ui.Text(c, strings.ToUpper(label)).FontSize(11).LetterSpacing(0.3).TextColor(p.Text3)
				ui.Row(c).Gap(5).Wrap().AlignItems(ui.Center).MinWidth(0).Children(body)
			})
		})
	}
	ui.Row(c.Key("chain")).GapX(8).GapY(6).Wrap().AlignItems(ui.Start).MinWidth(0).Children(func() {
		hop("Subscription", false, func() {
			a.pgScreenRefLink(c.Key("sub"), p, orDefault(str(l.sub.Object, "spec", "name"), l.sub.GetName()), "Subscription", ns, l.sub.GetName()).Font(fontMono)
			pgScreenSub(c, p, "on "+orDefault(cluster, "an unknown cluster")+cond(dbname == "", " · database unknown", "/"+dbname))
		})
		hop("Publication", true, func() {
			switch {
			case l.pub != nil:
				a.pgScreenRefLink(c.Key("pub"), p, l.pubName, "Publication", l.publisher.namespace, l.pub.GetName()).Font(fontMono)
			case l.pubName != "":
				ui.Text(c, l.pubName).Font(fontMono).FontSize(13).TextColor(p.Text).Wrap().MinWidth(0)
			default:
				ui.Text(c, "name unknown").FontSize(13).TextColor(p.Text3)
			}
			database := cond(l.pubDB == "", " · database unknown", "/"+l.pubDB)
			if l.publisher.cluster != nil {
				pgScreenSub(c, p, "on")
				where := l.publisher.namespace + "/" + l.publisher.name
				if l.publisher.namespace == ns && l.publisher.name == cluster {
					where = "the same cluster"
				}
				ui.Row(c.Key("where")).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					a.pgScreenRefLink(c.Key("cluster"), p, where, "Cluster", l.publisher.namespace, l.publisher.name)
					pgScreenSub(c, p, database)
				})
				return
			}
			where := "an unnamed external cluster"
			if l.external != "" {
				where = "external cluster " + l.external
			}
			pgScreenSub(c, p, "on "+orDefault(l.host, where)+database)
		})
		hop("Slot on the publisher", true, func() { pgScreenFact(c, p, pgHASlotFact(*l, pgHASlotsOf(seen))) })
	})
	ui.Text(c.Key("failover"), "Failover: "+l.failover.Text).FontSize(12).TextColor(cnpgInk(p, l.failover)).Wrap().MinWidth(0).Tooltip(l.failover.Source)
}
