package nativeui

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	bp "github.com/skyhook-io/radar/pkg/audit"
)

// auditRefresh is how often the web UI's Best practices refetches the scan.
const auditRefresh = 60 * time.Second

// auditSettingsStale is how long the web UI keeps the audit settings before
// it reads them again.
const auditSettingsStale = 60 * time.Second

// chkSettings is GET/PUT /api/settings/audit, Radar's local audit policy.
type chkSettings struct {
	IgnoredNamespaces []string `json:"ignoredNamespaces"`
	DisabledChecks    []string `json:"disabledChecks"`
}

// ChecksAudit is the scan with its remediation queue, as the Best practices
// page reads it.
func (c *Client) ChecksAudit(ctx context.Context, namespaces []string) (bp.ScanResults, error) {
	var out bp.ScanResults
	err := c.do(ctx, http.MethodGet, "/audit", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) AuditSettings(ctx context.Context) (chkSettings, error) {
	var out chkSettings
	err := c.do(ctx, http.MethodGet, "/settings/audit", nil, &out)
	return out, err
}

func (c *Client) PutAuditSettings(ctx context.Context, s chkSettings) (chkSettings, error) {
	// The web sends arrays, never null.
	s.IgnoredNamespaces = append([]string{}, s.IgnoredNamespaces...)
	s.DisabledChecks = append([]string{}, s.DisabledChecks...)
	var out chkSettings
	err := c.send(ctx, http.MethodPut, "/settings/audit", nil, s, &out)
	return out, err
}

// auditView is the Best practices page.
type auditView struct {
	data    bp.ScanResults
	err     error
	loaded  bool
	loading bool
	gen     int
	at      time.Time // of the last good read
	scroll  ui.ScrollState

	filter  chkFilter
	open    string          // the check whose card is open
	showAll map[string]bool // checks whose resources are all listed
	menu    string          // the check whose row menu is open
	inputs  bool            // the unavailable inputs are listed

	settings   loaded[chkSettings]
	settingsAt time.Time
	saving     bool
	dialog     *chkDialog
	// toast is a saved or failed write, shown by the next frame of the page.
	toast *chkToast
}

type chkToast struct {
	title, detail string
	failed        bool
}

func newAuditView() *auditView {
	return &auditView{
		filter:  chkFilter{severity: map[string]bool{}, category: map[string]bool{}, framework: map[string]bool{}},
		showAll: map[string]bool{},
	}
}

func (a *App) loadAudit() {
	v := a.audit
	v.gen++
	gen, nss := v.gen, a.selectedNamespaces()
	v.loading = true
	if time.Since(v.settingsAt) >= auditSettingsStale || !v.settings.ok {
		a.loadAuditSettings()
	}
	go func() {
		d, err := a.client.ChecksAudit(context.Background(), nss)
		a.post(func() {
			if gen != v.gen {
				return
			}
			v.loading, v.loaded = false, true
			v.at = time.Now()
			if err != nil {
				v.err = err
				return
			}
			v.data, v.err = d, nil
		})
	}()
}

func (a *App) loadAuditSettings() {
	v := a.audit
	l := &v.settings
	l.gen++
	gen := l.gen
	l.loading = true
	go func() {
		s, err := a.client.AuditSettings(context.Background())
		a.post(func() {
			if gen != l.gen {
				return
			}
			l.loading, l.err = false, err
			if err == nil {
				l.data, l.ok = s, true
				v.settingsAt = time.Now()
			}
		})
	}()
}

// saveAuditSettings is the web's useUpdateAuditSettings: it toasts what
// happened and reads the settings and the scan again once saved.
func (a *App) saveAuditSettings(s chkSettings, done func()) {
	v := a.audit
	v.saving = true
	go func() {
		_, err := a.client.PutAuditSettings(context.Background(), s)
		a.post(func() {
			v.saving = false
			if err != nil {
				v.toast = &chkToast{title: "Failed to save audit settings", detail: err.Error(), failed: true}
				return
			}
			v.toast = &chkToast{title: "Audit settings saved"}
			v.settings.gen++ // an older read in flight is not what was saved
			v.settings.loading = false
			a.loadAuditSettings()
			a.loadAudit()
			a.staleHomeDashboard()
			if done != nil {
				done()
			}
		})
	}()
}

// staleHomeDashboard makes the Home page read its summary again, as the web
// invalidates ["dashboard"]: its Best practices card counts what the scan
// finds, and an answer already on its way was counted before the save.
func (a *App) staleHomeDashboard() {
	h := a.home
	if h == nil {
		return
	}
	h.dash.gen++
	h.dash.loading = false
	delete(h.due, "dashboard")
}

// hideCheck and hideCategory are the queue's row menu: they add to the
// disabled checks at once.
func (a *App) hideCheck(id string) {
	v := a.audit
	if !v.settings.ok {
		return
	}
	if next, ok := chkHideCheck(v.settings.data.DisabledChecks, id); ok {
		s := v.settings.data
		s.DisabledChecks = next
		a.saveAuditSettings(s, nil)
	}
}

func (a *App) hideCategory(category string) {
	v := a.audit
	if !v.settings.ok || !v.loaded {
		return
	}
	if next, ok := chkHideCategory(v.data, v.settings.data.DisabledChecks, category); ok {
		s := v.settings.data
		s.DisabledChecks = next
		a.saveAuditSettings(s, nil)
	}
}

// chkDialog is the Checks settings dialog's edits.
type chkDialog struct {
	synced   bool
	ignored  []string
	disabled []string
	newNS    string
}

func (d *chkDialog) sync(s chkSettings) {
	d.ignored = slices.Clone(s.IgnoredNamespaces)
	d.disabled = slices.Clone(s.DisabledChecks)
	d.synced = true
}
