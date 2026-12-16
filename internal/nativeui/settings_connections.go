package nativeui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/connections"
	"github.com/skyhook-io/radar/pkg/prom"
)

var integrationNames = map[config.Integration]string{
	config.IntegrationMetrics: "Metrics", config.IntegrationArgoCD: "Argo CD", config.IntegrationCost: "Cost",
}

const (
	connTaskReconfirm = "reconfirm"
	connTaskReplace   = "replace"

	copyPrevious = "__previous__"
)

// headerRow is one authentication header of the metrics connection. A saved
// value is never sent to the window, so an untouched row says keep.
type headerRow struct {
	key, value string
	saved, env bool
	removed    bool
}

func (r headerRow) action() string {
	switch {
	case r.removed:
		return "clear"
	case r.saved && r.value == "":
		return "keep"
	}
	return "set"
}

// connForm edits one integration's connection of the current cluster.
type connForm struct {
	kind    config.Integration
	profile connections.ProfileView
	task    string

	url, mode, clusterID string
	insecure             bool
	headers              []headerRow
	secret               string
	secretClear          bool
	overrides            bool // Kubecost's fields show under Automatic

	// discovery: saving drops the saved connection for auto-discovery.
	discovery bool
	legacy    *connections.LegacyOffer
	copied    *connections.StoredSettingsView

	busy        bool
	err         string // shown in the form
	conflict    string // shown with a reload
	msg         string
	warn        bool
	confirmBack bool
	accepted    map[config.Integration]bool
}

func headerRowsOf(keys, env []string) []headerRow {
	rows := make([]headerRow, 0, len(keys))
	for _, k := range keys {
		rows = append(rows, headerRow{key: k, saved: true,
			env: slices.ContainsFunc(env, func(e string) bool { return strings.EqualFold(e, k) })})
	}
	return rows
}

// reset starts the form over from p, the newest saved profile.
func (f *connForm) reset(p connections.ProfileView) {
	if p.Revision != f.profile.Revision {
		f.msg = ""
	}
	f.profile = p
	f.draftFrom(p.URL, p.Mode, p.ClusterID, p.InsecureTLS, p.HeaderKeys, p.EnvHeaderKeys)
	f.overrides = p.URL != "" || p.ClusterID != "" || p.SecretSet
}

func (f *connForm) draftFrom(url, mode, clusterID string, insecure bool, keys, env []string) {
	f.url, f.mode, f.clusterID, f.insecure = url, orDefault(mode, "auto"), clusterID, insecure
	f.headers = headerRowsOf(keys, env)
	f.secret, f.secretClear = "", false
	f.discovery, f.legacy, f.copied = false, nil, nil
	f.err, f.conflict = "", ""
}

func (f *connForm) discard() {
	f.task, f.msg, f.confirmBack = "", "", false
	f.reset(f.profile)
}

func (f *connForm) credentialDirty() bool {
	return f.secret != "" || f.secretClear || slices.ContainsFunc(f.headers, func(r headerRow) bool { return r.action() != "keep" })
}

func (f *connForm) dirty() bool {
	p := f.profile
	return f.legacy != nil || f.copied != nil || f.discovery || f.url != p.URL || f.insecure != p.InsecureTLS ||
		f.mode != orDefault(p.Mode, "auto") || f.clusterID != p.ClusterID || f.credentialDirty()
}

// savedSomething is whether this cluster has settings a replacement removes.
func (f *connForm) savedSomething() bool {
	p := f.profile
	return p.URL != "" || p.SecretSet || len(p.HeaderKeys) > 0 || p.InsecureTLS || p.ClusterID != ""
}

// automatic is a staged return to auto-discovery with nothing typed since.
func (f *connForm) automatic() bool {
	return f.discovery && strings.TrimSpace(f.url) == "" && f.mode == "auto" && !f.credentialDirty() && !f.insecure && f.clusterID == ""
}

// secretSaved is whether the settings the draft starts from hold a secret.
func (f *connForm) secretSaved() bool {
	switch {
	case f.copied != nil:
		return f.copied.SecretSet
	case f.legacy != nil:
		return f.legacy.SecretSet
	case f.task == connTaskReplace || f.discovery:
		return false
	}
	return f.profile.SecretSet
}

// editing is whether the connection's fields show.
func (f *connForm) editing() bool {
	switch f.task {
	case connTaskReplace:
		return true
	case "":
		return f.copied != nil || (f.profile.State != "target_changed" && f.profile.State != "error" && f.profile.State != "launch")
	}
	return false
}

func (f *connForm) automaticLabel() string {
	if f.kind == config.IntegrationCost {
		return "Reset to Automatic"
	}
	return "Use auto-discovery"
}

func (f *connForm) stageDiscovery() {
	f.draftFrom("", "auto", "", false, nil, nil)
	f.discovery, f.msg = true, ""
}

func (f *connForm) beginReplace() {
	f.draftFrom("", "auto", "", false, nil, nil)
	f.task, f.msg, f.confirmBack = connTaskReplace, "", false
}

func (f *connForm) copyLegacy(l *connections.LegacyOffer) {
	f.draftFrom(l.URL, l.Mode, l.ClusterID, l.InsecureTLS, l.HeaderKeys, l.EnvHeaderKeys)
	f.legacy, f.msg = l, ""
	f.overrides = true
}

func (f *connForm) copyFrom(s connections.StoredSettingsView) {
	mode, cluster := f.mode, f.clusterID
	if f.kind == config.IntegrationCost {
		mode, cluster = "kubecost", f.profile.ClusterID
		if f.profile.State == "target_changed" {
			cluster = ""
		}
	}
	f.draftFrom(s.URL, mode, cluster, s.InsecureTLS, s.HeaderKeys, s.EnvHeaderKeys)
	f.copied, f.msg = &s, ""
	f.overrides = true
}

// describeConnection names saved settings for the copy menu.
func describeConnection(kind config.Integration, l *connections.LegacyOffer) string {
	switch {
	case l.URL != "":
		return l.URL
	case kind == config.IntegrationCost && l.Mode == "prometheus":
		return "OpenCost metrics"
	case l.SecretSet || len(l.HeaderKeys) > 0:
		return "Auto-discovery with " + cond(kind == config.IntegrationCost, "a saved API key", "saved headers")
	case l.ClusterID != "":
		return "Auto-discovery with a Kubecost cluster mapping"
	}
	return "Auto-discovery"
}

// headerOperations checks the header rows and turns them into edits.
func (f *connForm) headerOperations() ([]prom.HeaderOperation, error) {
	var ops []prom.HeaderOperation
	seen := map[string]bool{}
	for _, r := range f.headers {
		name := strings.TrimSpace(r.key)
		if name == "" && r.value == "" {
			continue
		}
		if name == "" {
			return nil, errors.New("Enter a name for each header with a value.")
		}
		if seen[strings.ToLower(name)] {
			return nil, fmt.Errorf("Header names must be unique: %s.", name)
		}
		seen[strings.ToLower(name)] = true
		op := prom.HeaderOperation{Key: name, Action: r.action()}
		if op.Action == "set" {
			if r.value == "" {
				return nil, fmt.Errorf("Enter a value for %s.", name)
			}
			op.Value = r.value
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// update is the save the draft asks for, and whether it needs the user's
// word first because it removes a saved connection.
func (f *connForm) update() (u connections.Update, confirm bool, err error) {
	ops, err := f.headerOperations()
	if err != nil {
		return u, false, err
	}
	saved := f.savedSomething()
	if f.automatic() {
		// The notice under the form already said what saving removes.
		return connections.Update{Action: "auto", ConfirmRemoval: saved}, false, nil
	}
	cost := f.kind == config.IntegrationCost
	if cost && f.mode == "prometheus" {
		mode := f.mode
		return connections.Update{Action: "auto", Mode: &mode}, saved, nil
	}
	action, srcURL := "save", f.profile.URL
	switch {
	case f.copied != nil:
		action, srcURL = "copy", f.copied.URL
	case f.legacy != nil:
		action, srcURL = "adopt", f.legacy.URL
	case f.task == connTaskReplace || f.discovery:
		action = "replace"
	}
	url := strings.TrimSpace(f.url)
	if action != "replace" && srcURL != "" && url == "" {
		kept := f.secretSaved() && f.secret == "" && !f.secretClear
		for _, r := range f.headers {
			kept = kept || (r.saved && !r.removed)
		}
		if kept {
			return u, false, fmt.Errorf("Remove or replace the saved credentials, or choose %s to clear this connection.", f.automaticLabel())
		}
	}
	u = connections.Update{Action: action, URL: &url}
	if cost {
		mode, cluster := f.mode, strings.TrimSpace(f.clusterID)
		u.Mode, u.ClusterID = &mode, &cluster
		switch {
		case f.secretClear:
			u.Secret = &connections.SecretEdit{Action: "clear"}
		case f.secret != "":
			u.Secret = &connections.SecretEdit{Action: "set", Value: f.secret}
		default:
			u.Secret = &connections.SecretEdit{Action: "keep"}
		}
	} else {
		u.Headers = ops
	}
	if f.legacy != nil {
		u.LegacyRevision = f.legacy.Revision
	}
	if f.copied != nil {
		u.Binding, u.SourceRevision = f.copied.Binding, f.copied.Revision
	}
	confirm = (f.profile.URL != "" && url == "") || (saved && (action == "replace" || action == "copy"))
	return u, confirm, nil
}

// removed names what the saved connection holds, for the copy that says what
// a return to auto-discovery drops.
func (f *connForm) removed() string {
	p, cost := f.profile, f.kind == config.IntegrationCost
	var parts []string
	if p.URL != "" {
		parts = append(parts, cond(cost, "Kubecost endpoint", "endpoint"))
	}
	if p.SecretSet || len(p.HeaderKeys) > 0 {
		parts = append(parts, cond(cost, "API key", "headers"))
	}
	if cost && p.ClusterID != "" {
		parts = append(parts, "Kubecost cluster mapping")
	}
	list := ""
	switch n := len(parts); {
	case n == 1:
		list = parts[0]
	case n > 1:
		list = strings.Join(parts[:n-1], ", ") + " and " + parts[n-1]
	}
	if cost {
		return orDefault(list, "cost settings")
	}
	return integrationNames[f.kind] + " " + orDefault(list, "settings")
}

func (f *connForm) discoveryNotice() string {
	if f.kind == config.IntegrationCost {
		return "Saving resets this cluster’s cost source to Automatic and removes its saved " + f.removed() + ". Other clusters are unchanged."
	}
	return "Saving switches this cluster to auto-discovery and removes its saved " + f.removed() + ". Other clusters are unchanged."
}

// saveConn saves the form's draft, asking first when it replaces something.
func (a *App) saveConn(d *settingsDialog, f *connForm) {
	u, confirm, err := f.update()
	if err != nil {
		f.err = err.Error()
		return
	}
	if confirm {
		a.confirmConn(d, f, u)
		return
	}
	a.putConn(d, f, u, nil)
}

func (a *App) confirmConn(d *settingsDialog, f *connForm, u connections.Update) {
	cluster := orDefault(f.profile.Target.Context, "this cluster")
	cost := f.kind == config.IntegrationCost
	q := &settingsConfirm{open: true, title: "Replace saved connection?", label: "Replace connection",
		message: fmt.Sprintf("Replace the saved %s connection for %s with your changes? Other clusters are unchanged.", integrationNames[f.kind], cluster)}
	switch {
	case u.Action == "auto" && u.Mode != nil && *u.Mode == "prometheus":
		q.title, q.label = "Use metrics for cost data?", "Use metrics connection"
		q.message = fmt.Sprintf("Remove the saved Kubecost connection, credentials and cluster mapping for %s and use its metrics connection for cost data. Other clusters are unchanged.", cluster)
	case u.Action == "auto" && f.profile.State == "target_changed":
		q.title, q.label = cond(cost, "Reset cost source to Automatic?", "Use auto-discovery instead?"), f.automaticLabel()
		q.message = fmt.Sprintf("Remove the saved %s for %s and %s? Other clusters are unchanged.", f.removed(), cluster, cond(cost, "reset its cost source to Automatic", "use auto-discovery"))
	}
	u.ConfirmRemoval = true
	q.run = func() { a.putConn(d, f, u, q) }
	d.confirm = q
}

// putConn sends u for the profile the form shows.
func (a *App) putConn(d *settingsDialog, f *connForm, u connections.Update, q *settingsConfirm) {
	if f.busy {
		return
	}
	u.Target, u.Kind, u.Revision = f.profile.Target, f.kind, f.profile.Revision
	if u.LegacyRevision == "" && f.profile.Legacy != nil {
		u.LegacyRevision = f.profile.Legacy.Revision
	}
	if u.Action == "reconfirm" {
		u.Revisions = map[config.Integration]string{}
		for _, k := range u.Kinds {
			u.Revisions[k] = d.conns.data.Profiles[k].Revision
		}
	}
	f.busy, f.err, f.conflict, f.msg = true, "", "", ""
	if q != nil {
		q.busy, q.err = true, ""
	}
	go func() {
		ans, err := a.client.UpdateIntegrationConnection(context.Background(), u)
		a.post(func() {
			f.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to save the %s connection: %v", f.kind, err)
				var ae *APIError
				switch {
				case q != nil:
					q.busy, q.err = false, err.Error()
				case errors.As(err, &ae) && ae.Status == http.StatusConflict:
					f.conflict = err.Error()
				default:
					f.err = err.Error()
					f.overrides = true
				}
				return
			}
			if q != nil {
				q.open = false
			}
			f.task, f.confirmBack = "", false
			f.reset(ans.Profiles[f.kind])
			d.receive(ans)
			f.warn = ans.Error != ""
			f.msg = orDefault(ans.Error, cond(ans.Checked, "Saved · Connected", "Saved"))
			d.integrationChanged(a)
		})
	}()
}

// reloadConn drops the draft for the newest saved settings.
func (a *App) reloadConn(d *settingsDialog, f *connForm) {
	if f.busy {
		return
	}
	f.busy, f.conflict = true, ""
	go func() {
		ans, err := a.client.IntegrationConnections(context.Background())
		a.post(func() {
			f.busy = false
			if err != nil {
				f.conflict = err.Error()
				return
			}
			f.task, f.confirmBack = "", false
			f.reset(ans.Profiles[f.kind])
			d.receive(ans)
		})
	}()
}

// forgetConn asks, then removes settings saved for a kubeconfig entry that is
// gone or not loaded.
func (a *App) forgetConn(d *settingsDialog, s connections.StoredSettingsView) {
	name := integrationNames[s.Integration]
	q := &settingsConfirm{open: true, title: "Remove saved settings?", label: "Remove settings",
		message: fmt.Sprintf("Remove the saved %s settings and credentials for %s? Other saved settings are unchanged. Nothing is deleted from Kubernetes or the backend.", name, s.Context)}
	if s.Availability == "unavailable" {
		q.message += " This entry may still exist in another kubeconfig; removal also affects any CLI or Desktop using that entry."
	}
	q.run = func() {
		q.busy, q.err = true, ""
		go func() {
			ans, err := a.client.ForgetConnection(context.Background(), s)
			a.post(func() {
				q.busy = false
				if err != nil {
					log.Printf("[nativeui] Failed to remove saved %s settings: %v", s.Integration, err)
					q.err = err.Error() + " Cancel and reload integration settings before trying again."
					return
				}
				q.open = false
				d.connMsg = fmt.Sprintf("Removed the saved %s settings for %s.", name, s.Context)
				d.receive(ans)
			})
		}()
	}
	d.connMsg, d.confirm = "", q
}

// pausedWith are the integrations whose settings were saved for the same
// previous cluster as kind's, and those paused from another one: one review
// compares against one previous cluster, so only the first can be approved.
func pausedWith(profiles integrationProfiles, kind config.Integration) (same, other []config.Integration) {
	for _, k := range []config.Integration{config.IntegrationMetrics, config.IntegrationArgoCD, config.IntegrationCost} {
		p, ok := profiles[k]
		if !ok || p.State != "target_changed" {
			continue
		}
		a, b := p.PreviousIdentity, profiles[kind].PreviousIdentity
		if k == kind || (a != nil && b != nil && *a == *b) {
			same = append(same, k)
		} else {
			other = append(other, k)
		}
	}
	return same, other
}

// trustChanges is what changed in how the cluster is reached and trusted.
func trustChanges(prev *config.TargetIdentity, cur config.TargetIdentity) string {
	if prev == nil {
		return "Not recorded"
	}
	var out []string
	if prev.Trust != cur.Trust {
		out = append(out, "CA trust changed")
	}
	if prev.Proxy != cur.Proxy {
		out = append(out, "Proxy changed")
	}
	if prev.TLSName != cur.TLSName || prev.InsecureTLS != cur.InsecureTLS {
		out = append(out, "TLS settings changed")
	}
	if len(out) == 0 {
		return "Unchanged"
	}
	return strings.Join(out, " · ")
}

// openObserveForm edits the OpenObserve connection every cluster shares.
type openObserveForm struct {
	state                            ooState
	url, org, user, token, ca, label string
	advanced                         bool
	busy                             bool
	err                              string
	saved                            bool
	reloadFailed                     bool
	result                           *ooSetupResult
	asked                            ooSetup // the body a name match needs confirmed
}

func newOpenObserveForm(st ooState) *openObserveForm {
	f := &openObserveForm{state: st}
	f.reset()
	f.advanced = f.ca != "" || f.label != ""
	return f
}

func (f *openObserveForm) conn() ooConnection {
	if f.state.Connection == nil {
		return ooConnection{}
	}
	return *f.state.Connection
}

func (f *openObserveForm) reset() {
	c := f.conn()
	f.url, f.org, f.user, f.token, f.ca, f.label = c.BaseURL, c.Org, c.User, "", c.CACertFile, c.ClusterLabel
}

func (f *openObserveForm) discard() {
	f.reset()
	f.result, f.err, f.saved = nil, "", false
}

func (f *openObserveForm) dirty() bool {
	c := f.conn()
	return f.url != c.BaseURL || f.org != c.Org || f.user != c.User || f.token != "" || f.ca != c.CACertFile || f.label != c.ClusterLabel
}

// sameTarget is whether a kept token still goes where it went before.
func (f *openObserveForm) sameTarget() bool {
	c := f.conn()
	return strings.TrimSpace(f.url) == c.BaseURL && strings.TrimSpace(f.org) == c.Org && strings.TrimSpace(f.user) == c.User
}

func (f *openObserveForm) envToken() bool {
	return f.state.Connection != nil && f.conn().TokenSource == "env" && f.sameTarget()
}

func (f *openObserveForm) confirming() bool {
	return f.result != nil && f.result.Outcome == "confirm" && f.result.Suggestion != nil
}

func (a *App) saveOpenObserve(d *settingsDialog, f *openObserveForm) {
	if f.busy {
		return
	}
	var body ooSetup
	switch {
	case f.confirming():
		body = f.asked
		body.Confirm = f.result.Suggestion
	case f.dirty() || f.state.Connection == nil:
		body = ooSetup{BaseURL: strings.TrimSpace(f.url), Org: strings.TrimSpace(f.org), User: strings.TrimSpace(f.user),
			CACertFile: strings.TrimSpace(f.ca), ClusterLabel: strings.TrimSpace(f.label)}
		if !f.envToken() {
			body.Token = f.token
		}
	default:
		body.UseSaved = true
	}
	body.ClusterUID = f.state.Cluster.UID
	f.busy, f.err, f.result, f.saved, f.reloadFailed = true, "", nil, false, false
	go func() {
		ctx := context.Background()
		res, err := a.client.SetupOpenObserve(ctx, body)
		var next ooState
		var reloadErr error
		if err == nil && res.Outcome == "saved" {
			next, reloadErr = a.client.OpenObserve(ctx)
		}
		a.post(func() {
			f.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to set up OpenObserve: %v", err)
				f.err = err.Error()
				return
			}
			f.result, f.asked = &res, body
			if res.Outcome != "saved" {
				return
			}
			f.saved = true
			d.integrationChanged(a)
			if reloadErr != nil {
				f.reloadFailed = true
				return
			}
			f.state = next
			d.ooState.data = next
			f.reset()
		})
	}()
}

func (a *App) removeOpenObserve(d *settingsDialog, f *openObserveForm) {
	var contexts []string
	for _, c := range f.conn().Clusters {
		if c.Context != "" {
			contexts = append(contexts, c.Context)
		}
	}
	msg := "No cluster reads from it yet."
	if len(contexts) > 0 {
		msg = "These clusters go back to their Prometheus settings: " + strings.Join(contexts, ", ") + "."
	}
	q := &settingsConfirm{open: true, title: "Remove the saved OpenObserve connection?", label: "Remove connection",
		message: msg + " Nothing is deleted in OpenObserve or Kubernetes."}
	q.run = func() {
		q.open = false
		f.busy, f.err, f.result, f.saved = true, "", nil, false
		go func() {
			next, err := a.client.RemoveOpenObserve(context.Background())
			a.post(func() {
				f.busy = false
				if err != nil {
					log.Printf("[nativeui] Failed to remove the OpenObserve connection: %v", err)
					f.err = err.Error()
					return
				}
				f.state, d.ooState.data = next, next
				f.reset()
				d.backend = backendPrometheus
				d.integrationChanged(a)
			})
		}()
	}
	d.confirm = q
}

// releaseCluster puts this cluster's metrics back on its Prometheus settings.
func (a *App) releaseCluster(d *settingsDialog) {
	if d.releasing {
		return
	}
	uid := d.ooState.data.Cluster.UID
	d.releasing, d.releaseErr = true, ""
	go func() {
		next, err := a.client.ReleaseOpenObserveCluster(context.Background(), uid)
		a.post(func() {
			d.releasing = false
			if err != nil {
				log.Printf("[nativeui] Failed to switch metrics back to Prometheus: %v", err)
				d.releaseErr = err.Error()
				return
			}
			d.ooState.data = next
			if d.oo != nil {
				d.oo.state, d.oo.saved = next, false
			}
			d.integrationChanged(a)
		})
	}()
}
