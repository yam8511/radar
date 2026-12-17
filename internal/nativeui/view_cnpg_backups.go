package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

// The Backups screen (web/src/components/cnpg/CNPGProtection.tsx). The tables
// also stand on a Cluster's Backups tab, narrowed to that Cluster.

// pgRecRunsShown is enough to see the pattern of recent runs without pushing
// schedules and destinations off the page.
const pgRecRunsShown = 10

type pgRecRunsState struct {
	// show is 0 for failed runs and 1 for all, once chosen.
	show   int
	chosen bool
	all    bool
}

func (a *App) cnpgBackups(c *ui.Context, _ *theme.Tokens) {
	a.cnpgBackupsScreen(c, a.pal(), &a.cnpg.cnpgSource, nil)
}

// cnpgBackupsScreen shows every cluster's recovery evidence, runs,
// destinations and schedules, or one cluster's.
func (a *App) cnpgBackupsScreen(c *ui.Context, p *palette, s *cnpgSource, cluster *veleroRef) {
	ui.Scroll(c.Key("backups")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(0, 0, 8, 0).Gap(18).MinWidth(0).Children(func() {
			a.pgRecTables(c, p, s, cluster, &a.cnpgRestore.runs)
		})
	})
}

func pgRecKey(obj map[string]any) string {
	ns, name := pgRecMeta(obj)
	return ns + "/" + name
}

func pgRecClusterKey(obj map[string]any) string {
	return str(obj, "metadata", "namespace") + "/" + str(obj, "spec", "cluster", "name")
}

func (a *App) pgRecTables(c *ui.Context, p *palette, s *cnpgSource, scope *veleroRef, runs *pgRecRunsState) {
	filter, ns := "", ""
	kinds := []string{"clusters", "backups", "scheduledBackups", "objectStores"}
	if scope != nil {
		filter, ns = scope.Namespace+"/"+scope.Name, scope.Namespace
		a.pgScreenCoverage(c, p, s, kinds, ns, false)
	} else {
		screens := a.pgScreens()
		filter = screens.cluster
		ns, _, _ = strings.Cut(filter, "/")
		a.pgScreenCoverage(c, p, s, kinds, "", false)
		a.pgClusterChip(c, p, screens)
	}
	var rows []cnpgFleetRow
	for _, r := range s.fleet.Rows {
		if filter == "" || r.key() == filter {
			rows = append(rows, r)
		}
	}
	var stores []map[string]any
	users := map[string][]map[string]any{}
	for _, st := range s.data.Objects["objectStores"] {
		u := pgRecStoreUsers(st, s.data.Objects["clusters"])
		keep := filter == ""
		for _, cl := range u {
			keep = keep || pgRecKey(cl) == filter
		}
		if keep {
			stores = append(stores, st)
			users[pgRecKey(st)] = u
		}
	}
	if scope == nil {
		a.pgRecEvidenceTable(c.Key("evidence"), p, s, rows, len(stores) > 0)
	} else if len(rows) > 0 {
		ui.Column(c.Key("evidence")).Children(func() {
			cnpgCard(c, p, "Recovery evidence", nil, func() {
				a.pgRecFacts(c, p, s, &rows[0], a.pgRecOpen)
				if len(stores) > 0 {
					pgRecNoteText(c, p, "Recovery windows come from ObjectStore status.")
				}
			})
		})
	}
	a.pgRecRunsTable(c.Key("runs"), p, s, filter, ns, scope != nil, runs)
	a.pgRecStoresTable(c.Key("stores"), p, s, stores, users)
	a.pgRecSchedulesTable(c.Key("schedules"), p, s, filter, ns, scope != nil)
}

func (a *App) pgRecOpen(r veleroRef) { a.openRef(r.Kind, r.Group, r.Namespace, r.Name) }

func (a *App) pgRecEvidenceTable(c *ui.Context, p *palette, s *cnpgSource, clusters []cnpgFleetRow, stores bool) {
	footer := ""
	var rows []pgScreenRow
	for _, r := range clusters {
		if r.WAL.Text == cnpgNoWALDestination && str(conditionOf(r.Cluster.Object, "ContinuousArchiving"), "status") == "True" {
			footer = "With no backup destination, CloudNativePG reports archiving as working because it accepts each WAL file without keeping it. "
		}
		from, _, _, _ := recoveryWindowFor(r.Cluster, cnpgrules.ParseBackupDeclaration(r.Cluster), s.data.list("objectStores"))
		rows = append(rows, pgScreenRow{key: r.key(), label: r.Name, active: a.pgScreenInspected("Cluster", cnpgGroup, r.Namespace, r.Name),
			open: func() { a.openRef("Cluster", cnpgGroup, r.Namespace, r.Name) },
			cells: []func(){
				func() {
					pgScreenText(c, r.Name, p.Text).FontWeight(500)
					pgScreenSub(c, p, r.Namespace)
				},
				func() {
					pgScreenFact(c, p, r.WAL)
					f := r.Schedule
					pgScreenSub(c, p, f.Text).TextColor(cnpgInk(p, f))
				},
				func() { pgScreenFact(c, p, r.LastBackup) },
				func() {
					if from.IsZero() {
						pgScreenFact(c, p, r.Window)
						return
					}
					behind := r.Window.Tone == ToneDegraded
					pgScreenText(c, "from "+ago(from), cnpgInk(p, r.Window)).Tooltip(pgRecUTC(from) + " · " + r.Window.Source)
					pgScreenSub(c, p, cond(behind, "not advancing", "to newest archived WAL"))
				},
				func() {
					if pgHALink(c.Key("details"), p, "Details…") {
						a.cnpgRestore.evidence = &pgRecShown{ns: r.Namespace, name: r.Name, context: a.context}
					}
				},
			}})
	}
	footer += "Kubernetes records no restore tests, so restore validation is never shown as passed."
	if stores {
		footer += " Recovery windows come from ObjectStore status."
	}
	pgScreenSection(c, p, "Recovery evidence by cluster", pgCoverageEmpty(covOf(s.data.Coverage, "clusters"), "PostgreSQL clusters"), footer, 800,
		[]pgScreenCol{{title: "Cluster", share: 20}, {title: "Archive & schedule", share: 27}, {title: "Successful backup", share: 19},
			{title: "Recovery boundary", share: 21}, {title: "Evidence", share: 13}}, rows)
}

func (a *App) pgRecRunsTable(c *ui.Context, p *palette, s *cnpgSource, filter, ns string, scoped bool, st *pgRecRunsState) {
	now := time.Now()
	var runs, failed []map[string]any
	for _, b := range pgRecRuns(s.data.Objects["backups"], now) {
		if filter != "" && pgRecClusterKey(b) != filter {
			continue
		}
		runs = append(runs, b)
		if pgRecRunFailed(b) {
			failed = append(failed, b)
		}
	}
	cov := s.data.coverage("backups")
	read := readable(cov, ns)
	if !st.chosen {
		st.show = cond(scoped || len(failed) == 0, 1, 0)
	}
	shown := runs
	if st.show == 0 {
		shown = failed
	}
	total := len(shown)
	if !st.all && total > pgRecRunsShown {
		shown = shown[:pgRecRunsShown]
	}
	cols := []pgScreenCol{{title: "Backup", share: cond[float32](scoped, 32, 26)}}
	if !scoped {
		cols = append(cols, pgScreenCol{title: "Cluster", share: 14})
	}
	cols = append(cols, pgScreenCol{title: "Started", share: 13}, pgScreenCol{title: "Outcome", share: 13}, pgScreenCol{title: "Detail", share: cond[float32](scoped, 42, 34)})
	var rows []pgScreenRow
	for _, b := range shown {
		bns, name := pgRecMeta(b)
		cells := []func(){func() { monoLines(c, name, p.Text) }}
		if !scoped {
			cells = append(cells, func() {
				pgScreenText(c, orDefault(str(b, "spec", "cluster", "name"), "—"), p.Text)
				pgScreenSub(c, p, bns)
			})
		}
		cells = append(cells, func() {
			start := pgRecRunStart(b)
			pgScreenText(c, orDefault(ago(start), "—"), p.Text).Tooltip(cond(start.IsZero(), "", pgRecUTC(start)))
			if pgRecInFlight(b) && !start.IsZero() && now.Sub(start) > pgRecRunWindow {
				pgScreenSub(c, p, "started more than a week ago")
			}
		}, func() { webBadge(pgRecOutcome(c, b)) }, func() {
			if !pgRecRunFailed(b) {
				pgScreenText(c, pgRecRunDetail(b), p.Text2)
				return
			}
			pgScreenText(c, orDefault(str(b, "status", "error"), pgRecPhase(b)), p.Error)
		})
		rows = append(rows, pgScreenRow{key: bns + "/" + name, label: name, active: a.pgScreenInspected("Backup", cnpgGroup, bns, name),
			open: func() { a.openRef("Backup", cnpgGroup, bns, name) }, cells: cells})
	}
	empty := pgCoverageEmpty(&cov, "backups")
	if read {
		empty = cond(st.show == 0, "No failed backups in the last 7 days.", "No backups in the last 7 days.")
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Row(c.Key("title")).Gap(10).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, "Backup runs").FontSize(14).FontWeight(600).TextColor(p.Text)
			small(c, "last 7 days · all in-flight runs", p.Text3)
			count := func(n int) string { return pgLowerCount(n, !read, "?") }
			if a.segments(c.Key("show"), []string{"Failed", "All"}, []string{count(len(failed)), count(len(runs))}, &st.show) {
				st.chosen = true
			}
			if !read {
				small(c, coverageGap(cov, "Backups", ns), p.Text3)
			}
		})
		pgScreenSection(c.Key("table"), p, "", empty, "", 800, cols, rows)
		if total > pgRecRunsShown && pgHALink(c.Key("more"), p, cond(st.all, fmt.Sprintf("Show the newest %d", pgRecRunsShown), fmt.Sprintf("Show all %d runs", total))) {
			st.all = !st.all
		}
	})
}

func (a *App) pgRecStoresTable(c *ui.Context, p *palette, s *cnpgSource, stores []map[string]any, users map[string][]map[string]any) {
	var rows []pgScreenRow
	for _, st := range stores {
		ns, name := pgRecMeta(st)
		mine := users[ns+"/"+name]
		h := pgRecStoreHealth(st, mine)
		rows = append(rows, pgScreenRow{key: ns + "/" + name, label: name, active: a.pgScreenInspected("ObjectStore", cnpgStoreGroup, ns, name),
			open: func() { a.openRef("ObjectStore", cnpgStoreGroup, ns, name) },
			cells: []func(){
				func() {
					pgScreenText(c, name, p.Text)
					pgScreenSub(c, p, ns)
				},
				func() {
					path := str(st, "spec", "configuration", "destinationPath")
					monoLines(c, orDefault(path, "—"), p.Text)
				},
				func() {
					var names []string
					for _, u := range mine {
						names = append(names, str(u, "metadata", "name"))
					}
					pgScreenText(c, orDefault(strings.Join(names, ", "), "None visible"), cond(len(names) > 0, p.Text, p.Text3))
				},
				func() {
					webBadge(c, h.text, h.tone)
					pgScreenSub(c, p, h.evidence)
				},
			}})
	}
	cov := covOf(s.data.Coverage, "objectStores")
	empty := pgCoverageEmpty(cov, "ObjectStores")
	if cov != nil && cov.State == "notInstalled" {
		empty = "The barman-cloud plugin’s ObjectStore kind is not installed."
	}
	footer := ""
	if len(stores) > 0 {
		footer = "ObjectStore has no health status of its own; upload health is inferred from its clusters’ WAL archiving and backup results."
	}
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Row(c.Key("title")).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Destinations").FontSize(14).FontWeight(600).TextColor(p.Text)
			small(c, "ObjectStores (barman-cloud plugin)", p.Text3)
		})
		pgScreenSection(c.Key("table"), p, "", empty, footer, 800,
			[]pgScreenCol{{title: "ObjectStore", share: 18}, {title: "Destination", share: 30}, {title: "Used by", share: 20}, {title: "Upload health (inferred)", share: 32}}, rows)
	})
}

func (a *App) pgRecSchedulesTable(c *ui.Context, p *palette, s *cnpgSource, filter, ns string, scoped bool) {
	now := time.Now()
	backups := s.data.Objects["backups"]
	read := readable(s.data.coverage("backups"), ns)
	clusters := s.data.list("clusters")
	cols := []pgScreenCol{{title: "ScheduledBackup", share: cond[float32](scoped, 22, 20)}}
	if !scoped {
		cols = append(cols, pgScreenCol{title: "Cluster", share: 12})
	}
	cols = append(cols, pgScreenCol{title: "Schedule", share: cond[float32](scoped, 24, 20)}, pgScreenCol{title: "State", share: cond[float32](scoped, 25, 24)},
		pgScreenCol{title: "Last run", share: 12}, pgScreenCol{title: "Next run reported by the operator", share: cond[float32](scoped, 16, 13)})
	var rows []pgScreenRow
	for _, sb := range s.data.Objects["scheduledBackups"] {
		if filter != "" && pgRecClusterKey(sb) != filter {
			continue
		}
		sns, name := pgRecMeta(sb)
		cells := []func(){func() {
			pgScreenText(c, name, p.Text)
			pgScreenSub(c, p, sns)
		}}
		if !scoped {
			cells = append(cells, func() { pgScreenText(c, orDefault(str(sb, "spec", "cluster", "name"), "—"), p.Text) })
		}
		cells = append(cells, func() {
			cron := str(sb, "spec", "schedule")
			if reading := s.data.ScheduleReadings[sns+"/"+name]; reading != "" {
				pgScreenText(c, reading, p.Text)
				monoLines(c, cron, p.Text3)
				return
			}
			monoLines(c, orDefault(cron, "—"), p.Text)
			pgScreenSub(c, p, "CNPG cron, seconds first")
		}, func() {
			text, tone, blocker := pgRecScheduleState(sb, clusters, backups, now)
			ui.Row(c).Gap(4).Wrap().MinWidth(0).Children(func() {
				webBadge(c, text, tone)
				if blocker != "" {
					webBadge(c.Key("blocker"), blocker, ToneDegraded).Shrink(1).MinWidth(0).Tooltip(blocker)
				}
			})
		}, func() {
			l := pgRecLastRun(sb, backups, read)
			if l.at.IsZero() && l.text == "" {
				pgScreenText(c, "Not yet", p.Text3)
				return
			}
			pgScreenText(c, orDefault(ago(l.at), "—"), p.Text).Tooltip(cond(l.at.IsZero(), "", pgRecUTC(l.at)))
			if l.tone == ToneHealthy {
				webBadge(c, l.text, l.tone)
				return
			}
			pgScreenSub(c, p, l.text).TextColor(cond(l.tone == ToneNeutral, p.Text3, toneInk(p, l.tone)))
		}, func() {
			next := pgNextRun(sb, now)
			pgScreenText(c, cond(next == "-", "Not reported", next), p.Text)
		})
		rows = append(rows, pgScreenRow{key: sns + "/" + name, label: name, active: a.pgScreenInspected("ScheduledBackup", cnpgGroup, sns, name),
			open: func() { a.openRef("ScheduledBackup", cnpgGroup, sns, name) }, cells: cells})
	}
	footer := ""
	if s.data.BackupsOmitted > 0 {
		footer = fmt.Sprintf("%d settled backups older than 7 days are not listed.", s.data.BackupsOmitted)
	}
	pgScreenSection(c, p, "Schedules", pgCoverageEmpty(covOf(s.data.Coverage, "scheduledBackups"), "ScheduledBackups"), footer, 820, cols, rows)
}

// ---- One cluster's recovery evidence

// pgRecFacts is the cluster's schedule, destination, newest backup, WAL
// archiving, recovery window and restore validation, each with its source.
func (a *App) pgRecFacts(c *ui.Context, p *palette, s *cnpgSource, r *cnpgFleetRow, open func(veleroRef)) {
	ns := r.Namespace
	decl := cnpgrules.ParseBackupDeclaration(r.Cluster)
	link := func(key, label string, ref veleroRef) {
		if pgHALink(c.Key(key), p, label) {
			open(ref)
		}
	}
	value := func(f fact) {
		text := f.Text
		if !f.At.IsZero() && !strings.HasSuffix(text, "ago") {
			text += " · " + ago(f.At)
		}
		pgRecValue(c.Key("value"), text, cnpgInk(p, f)).Tooltip(cond(f.At.IsZero(), "", pgRecUTC(f.At)))
	}
	pgRecRow(c, p, "Schedule", func() {
		value(r.Schedule)
		ui.Row(c.Key("names")).Gap(12).Wrap().Children(func() {
			for _, sb := range s.data.Objects["scheduledBackups"] {
				if pgRecClusterKey(sb) == r.key() {
					name := str(sb, "metadata", "name")
					link(name, name, veleroRef{Kind: "ScheduledBackup", Group: cnpgGroup, Namespace: ns, Name: name})
				}
			}
		})
	})
	pgRecRow(c, p, "Destination", func() {
		if b, ok := decl.BarmanPlugin(); ok && b.ObjectStore != "" {
			link("store", "ObjectStore "+b.ObjectStore, veleroRef{Kind: "ObjectStore", Group: cnpgStoreGroup, Namespace: ns, Name: b.ObjectStore})
			return
		}
		value(r.Destination)
	})
	pgRecRow(c, p, "Last successful backup", func() {
		value(r.LastBackup)
		if r.LastBackup.Source != "" {
			pgRecNoteText(c, p, r.LastBackup.Source)
		}
	})
	pgRecRow(c, p, "WAL archiving", func() {
		value(r.WAL)
		if r.WAL.Source != "" {
			pgRecNoteText(c, p, r.WAL.Source)
		}
		if r.WAL.Detail != "" {
			pgRecValue(c, r.WAL.Detail, p.Text2).FontSize(12)
		}
		if cd := conditionOf(r.Cluster.Object, "ContinuousArchiving"); cd != nil {
			a.cnpgRestore.foldsOf().fold(c, p, "operator:"+r.key(), "Operator report", func() {
				setSmall(c, p, "ContinuousArchiving: "+orDefault(str(cd, "status"), "Unknown"))
				setSmall(c, p, orDefault(str(cd, "message"), "No message reported"))
				since := parseTime(str(cd, "lastTransitionTime"))
				pgRecNoteText(c, p, "Last transition: "+orDefault(ago(since), "Not reported")).Tooltip(str(cd, "lastTransitionTime"))
			})
		}
	})
	pgRecRow(c, p, "Recovery window", func() {
		from, _, _, _ := recoveryWindowFor(r.Cluster, decl, s.data.list("objectStores"))
		if from.IsZero() {
			value(r.Window)
			return
		}
		behind := r.Window.Tone == ToneDegraded
		pgRecValue(c, "from "+from.UTC().Format("Mon, 02 Jan 2006 15:04:05")+" UTC "+cond(behind, "· not advancing", "to the newest archived WAL"), cnpgInk(p, r.Window))
		pgRecNoteText(c, p, r.Window.Source)
		if behind {
			pgRecNoteText(c, p, "WAL archiving is failing, so nothing written since the last archived WAL can be recovered.")
		}
	})
	pgRecRow(c, p, "Restore validation", func() {
		f := r.Validation
		_, into := pgRecValidation(r.Cluster.Object, s.data.Objects["clusters"], s.data.Objects["backups"], readable(s.data.coverage("backups"), ns))
		if into != nil {
			link("into", f.Text, *into)
		} else {
			value(f)
		}
		src := f.Source
		if into != nil && !f.At.IsZero() {
			src += " · " + ago(f.At)
		}
		if src != "" {
			pgRecNoteText(c, p, src)
		}
	})
}

// pgRecShown names the cluster whose evidence a dialog explains.
type pgRecShown struct{ ns, name, context string }

func (a *App) pgRecEvidenceView(c *ui.Context) {
	e := a.cnpgRestore.evidence
	if e == nil {
		return
	}
	var row *cnpgFleetRow
	s := &a.cnpg.cnpgSource
	for i := range s.fleet.Rows {
		if r := &s.fleet.Rows[i]; r.Namespace == e.ns && r.Name == e.name {
			row = r
		}
	}
	if row == nil || a.pgRecForeign(e.context) {
		a.cnpgRestore.evidence = nil
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("cnpg-evidence"), p, "Recovery evidence", 760, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Recovery evidence", e.ns+"/"+e.name, close)
		ui.Scroll(c.Key("body")).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(10).MinWidth(0).Children(func() {
				a.pgRecFacts(c, p, s, row, func(r veleroRef) {
					close()
					a.pgRecOpen(r)
				})
			})
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c, "Open Cluster Backups →", setSecondary, false) {
				close()
				a.pgScreenOpenPage("Cluster", cnpgGroup, e.ns, e.name, tabPGBackups)
			}
		})
	})
	if !open {
		a.cnpgRestore.evidence = nil
	}
}

func pgRecOutcome(c *ui.Context, b map[string]any) (*ui.Context, string, Tone) {
	text, tone := pgBackupStatus(b)
	return c, text, tone
}

func pgRecPhase(b map[string]any) string {
	text, _ := pgBackupStatus(b)
	return text
}
