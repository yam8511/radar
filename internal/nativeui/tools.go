package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/skyhook-io/radar/internal/helm"
	"sigs.k8s.io/yaml"
)

// helmView is the Helm page: the releases, and one release opened in their
// place.
type helmView struct {
	inv      HelmInventory
	rows     []helmRow
	err      error
	loaded   bool
	loading  bool
	gen      int
	query    string
	table    ui.ListState
	selected int
	open     *helmRelease
	// want is the namespace/name of a release to open once the list holds it.
	want string

	charts  bool // the Catalog tab
	catalog *chartCatalog

	// upgrades are the newer chart versions found, by storage/name.
	upgrades  map[string]*helm.UpgradeInfo
	checkErr  error
	checking  bool
	checkedAt time.Time
	checkedNS string
}

// helmRow is one release in the list, from Helm's storage or, where that was
// unreadable, observed from the objects it deployed.
type helmRow struct {
	Name, Namespace, Storage string
	Chart, ChartVersion      string
	AppVersion, Status       string
	Revision                 int
	Updated                  time.Time
	Health, HealthNote       string
	Controller               *HelmController
	Operation                *HelmOperation
	Observed                 bool
}

func (r helmRow) key() string { return r.Storage + "/" + r.Name }

// managedBy names the controller that installs the release from its own
// definition, which would undo a change made with Helm.
func (r helmRow) managedBy() string {
	if r.Controller == nil {
		return ""
	}
	return r.Controller.Kind + " " + r.Controller.Namespace + "/" + r.Controller.Name
}

func newHelmView() *helmView {
	h := &helmView{selected: -1, catalog: newChartCatalog()}
	h.table.Selected = &h.selected
	return h
}

func helmRows(inv HelmInventory) []helmRow {
	out := make([]helmRow, 0, len(inv.Releases)+len(inv.Observed))
	for _, r := range inv.Releases {
		out = append(out, helmRow{
			Name: r.Name, Namespace: r.Namespace, Storage: r.storage(),
			Chart: r.Chart, ChartVersion: r.ChartVersion, AppVersion: r.AppVersion,
			Status: r.Status, Revision: r.Revision, Updated: r.Updated,
			Health: r.ResourceHealth, HealthNote: cmp.Or(r.HealthIssue, r.HealthSummary),
			Controller: r.Controller, Operation: r.LastOperation,
		})
	}
	for _, r := range inv.Observed {
		chart := r.Chart
		if chart == "" && len(r.OtherCharts) > 0 {
			chart = "Several charts"
		}
		out = append(out, helmRow{
			Name: r.Name, Namespace: r.Namespace, Storage: r.Namespace,
			Chart: chart, ChartVersion: r.ChartVersion, AppVersion: r.AppVersion,
			Health: r.ResourceHealth, HealthNote: r.HealthSummary,
			Controller: r.Controller, Observed: true,
		})
	}
	slices.SortFunc(out, func(a, b helmRow) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Storage, b.Storage))
	})
	return out
}

// upgradeChecksLast is how long an upgrade check holds: it reads the
// registries charts come from, and the list reloads with every change.
const upgradeChecksLast = 5 * time.Minute

func (a *App) checkHelmUpgrades() {
	h := a.helm
	nss := a.selectedNamespaces()
	key := strings.Join(nss, ",")
	if h.checking || h.checkedNS == key && time.Since(h.checkedAt) < upgradeChecksLast {
		return
	}
	h.checking = true
	go func() {
		found, err := a.client.HelmUpgradeChecks(context.Background(), nss)
		a.post(func() {
			h.checking, h.checkErr, h.checkedAt, h.checkedNS = false, err, time.Now(), key
			if err == nil {
				h.upgrades = found
			}
		})
	}()
}

// newerChart is the version the release can be upgraded to, or "".
func (h *helmView) newerChart(r helmRow) string {
	u := h.upgrades[r.Storage+"/"+r.Name]
	if u == nil || !u.UpdateAvailable || r.managedBy() != "" || r.Observed {
		return ""
	}
	return u.LatestVersion
}

func (a *App) loadHelm() {
	h := a.helm
	if h.charts {
		a.loadCatalog(false)
	}
	a.checkHelmUpgrades()
	h.gen++
	gen, nss := h.gen, a.selectedNamespaces()
	h.loading = true
	go func() {
		inv, err := a.client.HelmInventory(context.Background(), nss)
		a.post(func() {
			if gen != h.gen {
				return
			}
			h.loading, h.loaded = false, true
			if err != nil {
				h.err = err
				return
			}
			h.inv, h.rows, h.err = inv, helmRows(inv), nil
			if h.want != "" {
				for _, r := range h.rows {
					if r.Namespace+"/"+r.Name == h.want {
						h.open = &helmRelease{row: r}
					}
				}
				h.want = ""
			}
			if h.open != nil {
				for _, r := range h.rows {
					if r.key() == h.open.row.key() {
						h.open.row = r
					}
				}
			}
			if h.open != nil && !h.open.row.Observed {
				a.loadHelmRelease(h.open)
			}
		})
	}()
}

// helmRelease is one release opened from the list.
type helmRelease struct {
	row     helmRow
	data    HelmReleaseDetail
	err     error
	loaded  bool
	tab     int
	scroll  ui.ScrollState
	gen     int
	values  *editor.State
	valErr  error
	valAll  bool
	valGen  int
	valDone bool
	man     *editor.State
	manErr  error
	manDone bool

	rollback  *helmRollback
	edit      *helmValuesEdit
	upgrade   *helmUpgrade
	uninstall *helmUninstall
	compare   *helmCompare
	source    *chartSourceDialog
	readme    ui.ScrollState
}

const (
	helmTabOverview = iota
	helmTabHistory
	helmTabResources
	helmTabValues
	helmTabManifest
	helmTabHooks
)

func (a *App) openHelmRelease(row helmRow) {
	r := &helmRelease{row: row}
	a.helm.open = r
	if !row.Observed {
		a.loadHelmRelease(r)
	}
}

func (a *App) loadHelmRelease(r *helmRelease) {
	r.gen++
	gen := r.gen
	go func() {
		d, err := a.client.HelmRelease(context.Background(), r.row.Storage, r.row.Name)
		a.post(func() {
			if gen != r.gen {
				return
			}
			r.loaded, r.data, r.err = true, d, err
			// A release reloaded after a change shows its new values and
			// manifest the next time those tabs are open.
			r.valDone, r.manDone = false, false
		})
	}()
}

// ensureHelmText reads the values or the manifest the first time their tab
// is shown.
func (a *App) ensureHelmText(r *helmRelease) {
	switch r.tab {
	case helmTabValues:
		if r.valDone {
			return
		}
		r.valDone = true
		r.valGen++
		gen, all := r.valGen, r.valAll
		if r.values == nil {
			r.values = readOnlyYAML()
		}
		go func() {
			vals, err := a.client.HelmValues(context.Background(), r.row.Storage, r.row.Name, all)
			text := ""
			if err == nil {
				text, err = valuesYAML(vals)
			}
			a.post(func() {
				if gen != r.valGen {
					return
				}
				r.valErr = err
				r.values.Buffer.Set(text)
			})
		}()
	case helmTabManifest:
		if r.manDone {
			return
		}
		r.manDone = true
		if r.man == nil {
			r.man = readOnlyYAML()
		}
		go func() {
			text, err := a.client.HelmManifest(context.Background(), r.row.Storage, r.row.Name)
			a.post(func() {
				r.manErr = err
				r.man.Buffer.Set(text)
			})
		}()
	}
}

func readOnlyYAML() *editor.State {
	s := &editor.State{Buffer: editor.NewBuffer(""), ReadOnly: true}
	s.Buffer.SetLanguage(editor.LanguageFor("values.yaml"))
	return s
}

// valuesYAML shows values as the user wrote them in YAML; the server returns
// them as JSON.
func valuesYAML(vals map[string]any) (string, error) {
	if uv, ok := vals["userSupplied"]; ok && len(vals) == 1 {
		m, _ := uv.(map[string]any)
		vals = m
	}
	if len(vals) == 0 {
		return "", nil
	}
	b, err := yaml.Marshal(vals)
	return string(b), err
}

// helmRollback is the review of rolling a release back to one revision.
type helmRollback struct {
	revision   int
	open       bool
	busy       bool
	err        error
	steps      []helmStep
	stepScroll ui.ScrollState
	finished   bool
}

func (a *App) runHelmRollback(r *helmRelease) {
	rb := r.rollback
	if rb == nil || rb.busy {
		return
	}
	rb.busy, rb.err, rb.steps, rb.finished = true, nil, nil, false
	step := func(s helmStep) {
		a.post(func() {
			rb.steps = append(rb.steps, s)
			rb.stepScroll.Y = 1e9
		})
	}
	go func() {
		// Not the dialog's: closing it must not cancel a rollback Helm has begun.
		err := a.client.HelmRollbackStream(context.Background(), r.row.Storage, r.row.Name, rb.revision, step)
		a.post(func() {
			rb.busy = false
			if err != nil {
				rb.err = err
				rb.steps = append(rb.steps, helmStep{"error", err.Error()})
				rb.stepScroll.Y = 1e9
				if !rb.open {
					a.toast = fmt.Sprintf("Rolling %s back failed: %v", r.row.Name, err)
				}
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			rb.finished = true
			rb.steps = append(rb.steps, helmStep{"complete", fmt.Sprintf("Successfully rolled back to revision %d", rb.revision)})
			rb.stepScroll.Y = 1e9
			a.notice = fmt.Sprintf("Rolled %s back to revision %d", r.row.Name, rb.revision)
			a.loadHelmRelease(r)
			a.loadHelm()
			time.AfterFunc(installShownFor, func() {
				a.post(func() {
					if r.rollback == rb {
						r.rollback = nil
					}
				})
			})
		})
	}()
}

// findingsShown is how many of a check's findings are listed before a
// "Show more": a check can find hundreds of objects.
const findingsShown = 10

// shownFindings is how many of n findings to list.
func shownFindings(n int, all bool) int {
	if all {
		return n
	}
	return min(n, findingsShown)
}

// openHelmByName opens the Helm page on one release, once the list has read it.
func (a *App) openHelmByName(namespace, name string) {
	a.helm.open, a.helm.want = nil, namespace+"/"+name
	a.setKind(pageHelm)
}
