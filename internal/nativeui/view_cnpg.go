package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

var cnpgTabs = []string{cnpgTabClusters, cnpgTabBackups, cnpgTabDeclarations, cnpgTabPooling, cnpgTabOperator}

func (a *App) cnpgPage(c *ui.Context, tk *theme.Tokens) {
	a.pollCNPG(c)
	v := a.cnpg
	p := a.pal()
	sub := cnpgSubtitles[v.tab]
	ready := v.loaded && v.data.Installed
	if v.tab == cnpgTabClusters {
		sub = ""
		if ready && len(v.fleet.Rows) > 0 {
			sub = pgScreenClustersSub(&v.fleet, a.context)
		}
	}
	var create func()
	if v.tab == cnpgTabClusters && ready {
		create = func() {
			if a.settingsButton(c.Key("create"), "Create", setSecondary, false) {
				a.openCNPGCreate()
			}
		}
	}
	ui.Column(c).Fill().Children(func() {
		ui.Box(c.Key("head")).Padding(16, 16, 10, 16).Shrink(0).Children(func() {
			a.workspaceHeader(c, lucide.Database(), "CloudNativePG", v.tab, sub, v.loading, create)
		})
		switch {
		case !v.loaded && v.err == nil:
			pgScreenLoading(c, p, "Loading CloudNativePG…")
			return
		case !v.loaded:
			pgScreenEmpty(c, p, "CloudNativePG data unavailable", v.err.Error(), func() {
				if a.settingsButton(c, cond(v.loading, "Retrying…", "Retry"), setSecondary, v.loading) {
					a.loadCNPG()
				}
			})
			return
		case !v.data.Installed:
			pgScreenEmpty(c, p, "CloudNativePG is not installed",
				"No postgresql.cnpg.io resources are served in "+orDefault(a.context, "this cluster")+".", nil)
			return
		}
		if v.err != nil {
			ui.Box(c.Key("stale-box")).Padding(0, 16, 10, 16).Shrink(0).Children(func() { pgScreenStale(c, p, v.err, true, v.at) })
		}
		ui.Column(c.Key(v.tab)).Grow(1).Basis(0).MinHeight(0).Children(func() {
			switch v.tab {
			case cnpgTabClusters:
				a.pgScreenClustersScreen(c, p)
			case cnpgTabBackups:
				ui.Column(c).Padding(0, 16, 16, 16).Gap(12).Grow(1).Basis(0).MinHeight(0).Children(func() { a.cnpgBackups(c, tk) })
			case cnpgTabDeclarations:
				a.cnpgDeclarationsScreen(c, tk)
			case cnpgTabPooling:
				a.cnpgPoolers(c, tk)
			case cnpgTabOperator:
				a.cnpgOperatorScreen(c, tk)
			}
		})
	})
}

// cnpgKindNames are the kinds behind the workspace's keys.
var cnpgKindNames = map[string]string{
	"clusters": "Cluster", "pods": "Pod", "backups": "Backup", "scheduledBackups": "ScheduledBackup", "poolers": "Pooler",
	"databases": "Database", "publications": "Publication", "subscriptions": "Subscription", "databaseRoles": "DatabaseRole",
	"imageCatalogs": "ImageCatalog", "clusterImageCatalogs": "ClusterImageCatalog", "objectStores": "ObjectStore",
}

func toneText(tk *theme.Tokens, tone Tone) ui.Color {
	switch tone {
	case ToneHealthy:
		return tk.Success
	case ToneDegraded:
		return tk.Warning
	case ToneAlert:
		return paletteFor(tk.Dark).Alert
	case ToneUnhealthy:
		return tk.Error
	}
	return tk.Text
}

var cnpgSubtitles = map[string]string{
	cnpgTabBackups:      "Recovery evidence, backup runs, schedules and destinations for every cluster. Configured, backed up and restore-tested are separate facts.",
	cnpgTabDeclarations: "Databases, roles, publications and subscriptions, by PostgreSQL cluster. Declared is not the same as reconciled.",
	cnpgTabPooling:      "PgBouncer Poolers, the clusters they front, and their readiness.",
	cnpgTabOperator:     "Operator and plugin workloads, whether the operator is leading, watching and reachable, image catalogs and operator configuration.",
}
