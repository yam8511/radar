package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/connections"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
)

const (
	backendPrometheus  = "prometheus"
	backendOpenObserve = "openobserve"

	openObserveAccountDocs = "https://openobserve.ai/docs/user-guide/account-administration/identity-and-access-management/service-accounts/"
	substrateAccessDocs    = "https://github.com/agent-substrate/substrate/blob/main/docs/guides/authorization.md#managing-access"
)

// Metrics.

func (a *App) settingsMetricsView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	matched := d.ooState.data.Cluster.Match != nil
	if d.backend == "" {
		switch {
		case d.ooState.ok:
			d.backend = cond(matched, backendOpenObserve, backendPrometheus)
		case d.ooState.err != nil:
			d.backend = backendPrometheus
		}
	}
	if d.oo == nil && d.ooState.ok {
		d.oo = newOpenObserveForm(d.ooState.data)
	}
	ui.Column(c).Gap(16).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Stretch).Children(func() {
			for _, o := range [][3]string{
				{backendPrometheus, "Prometheus-compatible", "Prometheus, VictoriaMetrics, Thanos or Grafana Mimir."},
				{backendOpenObserve, "OpenObserve", "Read this cluster’s metrics from OpenObserve, filtered to this cluster."},
			} {
				on := d.backend == o[0]
				b := ui.ButtonBase(c.Key("backend:"+o[0])).Label(o[1]).Row().Padding(8, 12).Radius(8).AlignItems(ui.Start).Grow(1).Basis(0).MinWidth(0).
					Border(1, cond(on, p.Accent, p.Border)).Disabled(d.busy() || d.backend == "").Cursor(ui.CursorPointer)
				switch {
				case on:
					b.Background(p.AccentMuted)
				case b.Hovered():
					b.Background(p.Hover)
				}
				b.Children(func() {
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
						setLabel(c, p, o[1])
						ui.Text(c, o[2]).FontSize(12).TextColor(p.Text3).Wrap()
					})
				})
				if b.Clicked() {
					d.backend = o[0]
				}
			}
		})
		switch d.backend {
		case "":
			setHint(c, p, "Checking the metrics backend…")
		case backendPrometheus:
			if matched {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "This cluster still reads from OpenObserve.").FontSize(12).TextColor(p.Warning)
					if setLink(c, p, "release", cond(d.releasing, "Switching…", "Use Prometheus for this cluster"), d.busy()) {
						a.releaseCluster(d)
					}
				})
				if d.releaseErr != "" {
					ui.Text(c, d.releaseErr).FontSize(12).TextColor(p.Error).Wrap().Selectable()
				}
			}
			a.settingsConn(c, d, config.IntegrationMetrics, !matched)
		case backendOpenObserve:
			switch {
			case d.oo != nil:
				a.settingsOpenObserve(c, d, d.oo, matched)
			case d.ooState.err != nil:
				setWarn(c, p, "Couldn’t load OpenObserve settings: "+d.ooState.err.Error())
				if setLink(c, p, "retry-oo", "Retry", d.ooState.loading) {
					load(a, &d.ooState, a.client.OpenObserve)
				}
			}
		}
	})
}

var metricFamilies = map[string]string{
	"cpu": "CPU", "memory": "Memory", "throttling": "CPU throttling", "network": "Network", "filesystem": "Disk I/O",
	"restarts": "Restarts", "volumes": "Volumes", "nodes": "Nodes", "hpa": "HPA",
}

func missingFamilies(list []string) string {
	if len(list) == 0 {
		return ""
	}
	names := make([]string, len(list))
	for i, f := range list {
		names[i] = orDefault(metricFamilies[f], f)
	}
	return "No data in OpenObserve for: " + strings.Join(names, ", ") + "."
}

// openObserveLine is how a cluster reads from OpenObserve: the state, what to
// know about it, and whether that needs attention.
func openObserveLine(s *metricsSource) (label, detail string, warn bool) {
	if s.Unavailable {
		return "OpenObserve unavailable", strings.TrimPrefix(s.Error, "OpenObserve unavailable: "), true
	}
	label = "OpenObserve"
	if s.Via == "connection" {
		label += " · shared connection"
	}
	if s.MatchedBy != "" {
		label += " · matched by " + cond(s.MatchedBy == "uid", "cluster ID", "confirmed name")
	}
	var parts []string
	switch {
	case s.Warning != "":
		parts, warn = append(parts, s.Warning), true
	case s.MatchedBy != "" && s.MatchedBy != "uid":
		parts = append(parts, "Add the cluster ID label so this match can't break.")
	}
	if s.VersionWarning != "" {
		parts, warn = append(parts, s.VersionWarning), true
	}
	if m := missingFamilies(s.MissingFamilies); m != "" {
		parts = append(parts, m)
	}
	return label, strings.Join(parts, " "), warn
}

func (a *App) settingsStatus(c *ui.Context, label, detail, sev string) {
	p := a.pal()
	ui.Column(c.Key("conn-status")).Gap(4).Children(func() {
		ui.Row(c).Children(func() { severityBadge(c, label, sev) })
		if detail != "" {
			ui.Text(c, detail).FontSize(12).TextColor(cond(sev == "warning" || sev == "error", p.Warning, p.Text3)).Wrap().Selectable()
		}
	})
}

func (a *App) settingsMetricsStatus(c *ui.Context, d *settingsDialog) {
	s := d.prom.data
	switch {
	case !d.prom.ok && d.prom.err != nil:
		a.settingsStatus(c, "Status unavailable", d.prom.err.Error(), "warning")
	case !d.prom.ok || (d.relayAsked && d.prom.loading):
		a.settingsStatus(c, "Checking…", "", "neutral")
	case s.Source != nil && s.Source.Kind == "openobserve" && (s.Source.MatchedBy != "" || s.Source.Unavailable):
		label, detail, warn := openObserveLine(s.Source)
		a.settingsStatus(c, label, detail, cond(warn, "warning", "success"))
	case s.Connected:
		detail := s.Address
		if pr := d.conns.data.Profiles[config.IntegrationMetrics]; pr.URL == "" && detail != "" {
			detail = "Discovered: " + detail
		}
		a.settingsStatus(c, "Connected", detail, "success")
	case s.GKESystemMetrics:
		a.settingsStatus(c, metricsConnectionLabel(s), "", "success")
	case s.Discovering:
		a.settingsStatus(c, metricsConnectionLabel(s), "", "neutral")
	default:
		a.settingsStatus(c, "Not connected", s.Error, cond(s.Error != "", "warning", "neutral"))
	}
}

func (a *App) settingsCostStatus(c *ui.Context, d *settingsDialog) {
	s := d.cost.data
	switch {
	case !d.cost.ok && d.cost.err != nil:
		a.settingsStatus(c, "Status unavailable", d.cost.err.Error(), "warning")
	case !d.cost.ok:
		a.settingsStatus(c, "Checking…", "", "neutral")
	case s.Available:
		a.settingsStatus(c, "Available · "+costSourceLabel(string(s.Source)), "", "success")
	case costMissing(string(s.Reason)):
		a.settingsStatus(c, "No cost data", costUnavailableMessage(s.Reason, false), "neutral")
	default:
		a.settingsStatus(c, "Unavailable", costUnavailableMessage(s.Reason, false), "warning")
	}
}

// settingsConn edits the connection of one integration. status: this view is
// where the integration's live state belongs.
func (a *App) settingsConn(c *ui.Context, d *settingsDialog, kind config.Integration, status bool) {
	p := a.pal()
	f := d.forms[kind]
	if f == nil {
		if d.conns.err != nil {
			setWarn(c, p, d.conns.err.Error())
			if setLink(c, p, "reload-conns", "Reload latest settings", d.conns.loading) {
				d.loadConnections(a)
			}
			return
		}
		setHint(c, p, "Loading integration settings…")
		return
	}
	cost := kind == config.IntegrationCost
	ui.Column(c.Key("conn:" + string(kind))).Gap(16).Disabled(f.busy).Children(func() {
		if f.task == connTaskReconfirm {
			a.settingsReconfirm(c, d, f)
			return
		}
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			t := f.profile.Target
			ui.Text(c, t.Context).FontSize(14).FontWeight(500).TextColor(p.Text)
			ui.Icon(c, lucide.Info()).FontSize(12).TextColor(p.Text3)
		}).Tooltip("Settings belong to this kubeconfig entry: " + f.profile.Target.Source + " · " + f.profile.Target.InFileName + ". Renaming or moving it creates a separate entry.")
		if f.task == connTaskReplace {
			a.settingsReplaceBack(c, f)
		}
		if f.task == "" && status {
			if cost {
				a.settingsCostStatus(c, d)
			} else {
				a.settingsMetricsStatus(c, d)
			}
		}
		a.settingsConnCopy(c, d, f)
		a.settingsConnCopied(c, f)
		if !f.editing() {
			a.settingsConnState(c, d, f)
			if f.msg != "" {
				if f.warn {
					setWarn(c, p, f.msg)
				} else {
					setSmall(c, p, f.msg)
				}
			}
			a.settingsConnConflict(c, d, f)
			return
		}
		if cost {
			a.settingsCostForm(c, f)
		} else {
			a.settingsMetricsForm(c, f)
		}
		s := settingsSave{dirty: f.dirty(), busy: f.busy, err: f.err,
			save: func() { a.saveConn(d, f) }, discard: f.discard}
		switch {
		case f.automatic() && f.savedSomething():
			s.detail = f.discoveryNotice()
		case f.warn && !f.dirty():
			s.detail, s.warn = f.msg, true
		default:
			s.saved = f.msg
		}
		a.settingsSaveRow(c, s)
		if f.task == "" && !f.discovery && f.legacy == nil && f.copied == nil && f.savedSomething() &&
			setLink(c, p, "auto", f.automaticLabel(), false) {
			f.stageDiscovery()
		}
		a.settingsConnConflict(c, d, f)
	})
}

func (a *App) settingsConnConflict(c *ui.Context, d *settingsDialog, f *connForm) {
	if f.conflict == "" {
		return
	}
	p := a.pal()
	setWarn(c, p, f.conflict)
	if setLink(c, p, "reload-conn", cond(f.dirty(), "Discard draft & reload", "Reload latest settings"), false) {
		a.reloadConn(d, f)
	}
}

func (a *App) settingsReplaceBack(c *ui.Context, f *connForm) {
	p := a.pal()
	if !f.confirmBack {
		if setLink(c, p, "back", "Back to "+integrationNames[f.kind], false) {
			if f.dirty() {
				f.confirmBack = true
			} else {
				f.discard()
			}
		}
		return
	}
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		setSmall(c, p, "Discard your unapplied connection changes?")
		if setLink(c, p, "keep-editing", "Keep editing", false) {
			f.confirmBack = false
		}
		if setLink(c, p, "discard-draft", "Discard draft", false) {
			f.discard()
		}
	})
}

// settingsConnCopy offers the settings of other clusters, and the ones saved
// before settings were kept per cluster.
func (a *App) settingsConnCopy(c *ui.Context, d *settingsDialog, f *connForm) {
	if f.task != "" || f.profile.State == "launch" {
		return
	}
	var opts []field.SelectOption
	l := f.profile.Legacy
	if f.profile.State == "auto" && l != nil && l.Error == "" {
		opts = append(opts, field.SelectOption{Value: copyPrevious, Label: "Previous global settings — " + describeConnection(f.kind, l)})
	}
	for _, s := range d.conns.data.Connections {
		if s.Integration == f.kind && s.Binding != f.profile.Target.Binding && s.URL != "" && s.Error == "" {
			opts = append(opts, field.SelectOption{Value: s.Binding, Label: s.Context + " — " + s.URL})
		}
	}
	if len(opts) == 0 {
		return
	}
	pick := ""
	if f.copied != nil {
		pick = f.copied.Binding
	} else if f.legacy != nil {
		pick = copyPrevious
	}
	ui.Box(c.Key("copy-from")).Width(320).Children(func() {
		if !field.Select(c, &pick, field.SelectProps{Options: opts, Placeholder: "Copy settings from…", Size: theme.Small}).Changed() {
			return
		}
		if pick == copyPrevious {
			f.copyLegacy(l)
			return
		}
		for _, s := range d.conns.data.Connections {
			if s.Integration == f.kind && s.Binding == pick {
				f.copyFrom(s)
			}
		}
	})
}

func (a *App) settingsConnCopied(c *ui.Context, f *connForm) {
	p := a.pal()
	creds := func(headers []string, secret bool) string {
		return cond(len(headers) > 0 || secret, "Saved credentials will be copied when you save. ", "")
	}
	switch {
	case f.copied != nil:
		s := f.copied
		ui.Column(c).Gap(4).Children(func() {
			setSmall(c, p, "Copied from "+s.Context+" · Unsaved")
			setSmall(c, p, creds(s.HeaderKeys, s.SecretSet)+"Changes stay independent. Check that this backend serves this cluster.")
			if len(s.EnvHeaderKeys) > 0 {
				setSmall(c, p, "Environment-backed headers keep their references; changing those variables affects both clusters.")
			}
		})
	case f.legacy != nil:
		l := f.legacy
		ui.Column(c).Gap(4).Children(func() {
			setSmall(c, p, "Copied from previous global settings · Unsaved")
			setSmall(c, p, creds(l.HeaderKeys, l.SecretSet)+"These settings applied to every cluster before; "+
				cond(l.URL != "", "check that this backend serves ", "check that they belong to ")+f.profile.Target.Context+".")
			if len(l.Omitted) > 0 {
				setSmall(c, p, "Not copied: "+strings.Join(l.Omitted, " and ")+", which belonged to another cluster.")
			}
			if len(l.EnvHeaderKeys) > 0 {
				setSmall(c, p, "Environment-backed headers keep their references.")
			}
		})
	}
}

// settingsConnState is what shows instead of the form while the saved
// settings cannot be edited as they are.
func (a *App) settingsConnState(c *ui.Context, d *settingsDialog, f *connForm) {
	p := a.pal()
	pr := f.profile
	cost := f.kind == config.IntegrationCost
	setPanel(c.Key("conn-state"), p.Surface, p.BorderLight).AlignItems(ui.Start).Children(func() {
		switch pr.State {
		case "launch":
			severityBadge(c, "Set for this launch", "info")
			setText(c, p, orDefault(pr.URL, "Auto-discovery"))
			setSmall(c, p, "This override stays with this context. Restart without its startup flags or environment configuration to edit saved settings.")
			if pr.Error != "" {
				setWarn(c, p, pr.Error)
			}
			return
		case "target_changed":
			severityBadge(c, "Cluster changed", "warning")
			setText(c, p, fmt.Sprintf("The server, certificate authority, proxy or user for this context changed, so its saved %s settings are paused. Review them to keep using them here, or %s.",
				integrationNames[f.kind], cond(cost, "reset this cluster to Automatic", "use auto-discovery instead")))
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				if a.settingsButton(c.Key("review"), "Review changes", setBrand, false) {
					f.task, f.accepted = connTaskReconfirm, map[config.Integration]bool{f.kind: true}
				}
				if setLink(c, p, "decline", cond(cost, "Reset to Automatic", "Use auto-discovery instead"), false) {
					u := connections.Update{Action: "auto"}
					if cost {
						mode := "auto"
						u.Mode = &mode
					}
					a.confirmConn(d, f, u)
				}
			})
		default:
			severityBadge(c, "Settings unavailable", "warning")
			setText(c, p, pr.Error)
			if f.conflict == "" && setLink(c, p, "reload", "Reload latest settings", false) {
				a.reloadConn(d, f)
			}
		}
		if f.savedSomething() && setLink(c, p, "replace", "Use a different connection", false) {
			f.beginReplace()
		}
	})
}

// settingsReconfirm compares the cluster the settings were saved for with the
// one the context points at now.
func (a *App) settingsReconfirm(c *ui.Context, d *settingsDialog, f *connForm) {
	p := a.pal()
	same, other := pausedWith(d.conns.data.Profiles, f.kind)
	prev, cur := f.profile.PreviousIdentity, f.profile.Target.Identity
	row := func(label, value string) {
		ui.Row(c.Key("cmp:" + label)).Gap(16).AlignItems(ui.Start).Children(func() {
			ui.Text(c, label).Width(128).Shrink(0).FontSize(12).TextColor(p.Text3)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { setSmall(c, p, value) })
		})
	}
	if setLink(c, p, "back", "Back to "+integrationNames[f.kind], false) {
		f.task, f.err, f.conflict = "", "", ""
		return
	}
	setLabel(c, p, "Do these settings still apply to this cluster?")
	setText(c, p, "The server, certificate authority, proxy or user for this context changed since these settings were saved. Keep an integration only if its backend serves this cluster; otherwise Radar would show another cluster’s data.")
	setPanel(c.Key("identity"), p.Surface, p.BorderLight).Children(func() {
		compare := func(label, before, now string) {
			if prev != nil && before == now {
				row(label, orDefault(now, "Not recorded")+" (unchanged)")
				return
			}
			row("Previous "+strings.ToLower(label), orDefault(before, "Not recorded"))
			row("Current "+strings.ToLower(label), orDefault(now, "Not recorded"))
		}
		var server, user string
		if prev != nil {
			server, user = prev.Server, prev.User
		}
		compare("Server", server, cur.Server)
		compare("User reference", user, cur.User)
		row("Trust / proxy", trustChanges(prev, cur))
	})
	var keep []config.Integration
	for _, k := range same {
		on := f.accepted[k]
		if choice.Checkbox(c.Key("keep:"+string(k)), &on, integrationNames[k]+" · "+orDefault(d.conns.data.Profiles[k].URL, "Auto-discovery"), choice.CheckboxProps{}).Changed() {
			f.accepted[k] = on
		}
		if on {
			keep = append(keep, k)
		}
	}
	if len(other) > 0 {
		names := make([]string, len(other))
		for i, k := range other {
			names[i] = integrationNames[k]
		}
		setHint(c, p, strings.Join(names, " and ")+" settings were saved for a different previous cluster. Review them in their own tab.")
	}
	if f.err != "" {
		setWarn(c, p, f.err)
	}
	a.settingsConnConflict(c, d, f)
	ui.Row(c).Children(func() {
		if a.settingsButton(c.Key("keep-selected"), cond(f.busy, "Saving…", "Keep selected settings for this cluster"), setBrand, f.busy || len(keep) == 0) {
			a.putConn(d, f, connections.Update{Action: "reconfirm", Kinds: keep}, nil)
		}
	})
}

func plainHTTP(url string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(url)), "http://")
}

func (a *App) settingsMetricsForm(c *ui.Context, f *connForm) {
	p := a.pal()
	setText(c, p, "Connect a Prometheus-compatible backend, such as Prometheus, VictoriaMetrics, Thanos or Grafana Mimir.")
	setField(c, p, "Metrics backend URL", "Leave empty to discover a backend in this cluster.", &f.url, "http://prometheus-server.monitoring:9090")
	setHint(c, p, "Use a base URL reachable from Radar, not your browser. Include the backend path prefix, but not /api/v1/query. Available charts depend on the metrics collected.")
	if plainHTTP(f.url) && slices.ContainsFunc(f.headers, func(r headerRow) bool { return !r.removed && (r.saved || r.value != "") }) {
		setWarn(c, p, "Headers will travel over unencrypted HTTP. Prefer HTTPS outside a trusted private network.")
	}
	ui.Column(c).Gap(8).Children(func() {
		setLabel(c, p, "Authentication headers")
		setHint(c, p, "Optional. Saved values stay unchanged unless you replace or remove them.")
		drop := -1
		for i := range f.headers {
			r := &f.headers[i]
			ui.Row(c.Key(fmt.Sprint("header:", i))).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1).Basis(0).MinWidth(0).Disabled(r.saved).Children(func() {
					field.Input(c.Key("name"), &r.key, field.InputProps{Placeholder: "Header name"}).Label("Header name")
				})
				hint := "Value"
				switch {
				case r.removed:
					hint = "Will be removed"
				case r.env:
					hint = "From environment"
				case r.saved:
					hint = "Saved value"
				}
				ui.Box(c).Grow(1).Basis(0).MinWidth(0).Disabled(r.removed || r.env).Children(func() {
					field.InputPassword(c.Key("value"), &r.value, field.InputProps{Placeholder: hint}).Label("Header value")
				})
				if setLink(c, p, "remove", cond(r.removed, "Undo", "Remove"), false) {
					if r.saved {
						r.removed, r.value = !r.removed, ""
					} else {
						drop = i
					}
				}
			})
			if r.env && !r.removed {
				setHint(c, p, "Environment reference · edit this header in clusters.json.")
			}
		}
		if drop >= 0 {
			f.headers = slices.Delete(f.headers, drop, drop+1)
		}
		if setLink(c, p, "add-header", "Add header", false) {
			f.headers = append(f.headers, headerRow{})
		}
	})
}

// Cost.

func (a *App) settingsCostView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	ui.Column(c).Gap(16).Children(func() {
		setSubHeading(c, p, "This cluster")
		a.settingsConn(c, d, config.IntegrationCost, true)
		setDivider(c, p)
		setSubHeading(c, p, "All clusters")
		a.settingsCurrency(c, d)
	})
}

func (a *App) settingsCostForm(c *ui.Context, f *connForm) {
	p := a.pal()
	setText(c, p, "Use OpenCost metrics from this cluster's metrics connection, or connect to a Kubecost Aggregator.")
	ui.Column(c).Gap(4).Children(func() {
		setLabel(c, p, "Cost source")
		field.Select(c.Key("cost-mode"), &f.mode, field.SelectProps{Options: []field.SelectOption{
			{Value: "auto", Label: "Automatic"}, {Value: "prometheus", Label: "OpenCost metrics"}, {Value: "kubecost", Label: "Kubecost"},
		}})
	})
	fields := func() {
		ui.Column(c.Key("kubecost")).Gap(16).Children(func() { a.settingsKubecost(c, f) })
	}
	switch f.mode {
	case "kubecost":
		fields()
	case "auto":
		configured := f.url != "" || f.clusterID != "" || f.secret != "" || (f.secretSaved() && !f.secretClear)
		setFold(c, p, "overrides", "Kubecost connection overrides "+cond(configured, "· configured", "(optional)"), &f.overrides, fields)
	}
}

func (a *App) settingsKubecost(c *ui.Context, f *connForm) {
	p := a.pal()
	setField(c, p, "Kubecost Aggregator URL", "Leave empty for discovery in this cluster. Use the central Aggregator URL for a federated setup.",
		&f.url, "Auto-discover, or https://kubecost.example.com")
	saved := f.secretSaved()
	help, placeholder := "", "Optional"
	switch {
	case f.secretClear:
		help, placeholder = "Will be removed when you save.", "Will be removed"
	case saved:
		help, placeholder = "Leave unchanged to keep the saved value.", "Saved value"
	}
	ui.Column(c).Gap(4).Children(func() {
		ui.Column(c).Disabled(f.secretClear).Children(func() {
			setSecret(c, p, "API key", help, &f.secret, placeholder)
		})
		if saved && setLink(c, p, "clear-key", cond(f.secretClear, "Undo", "Remove saved API key"), false) {
			f.secretClear, f.secret = !f.secretClear, ""
		}
	})
	if plainHTTP(f.url) && (f.secret != "" || (saved && !f.secretClear)) {
		setWarn(c, p, "The API key will travel over unencrypted HTTP. Prefer HTTPS outside a trusted private network.")
	}
	setField(c, p, "Kubecost cluster ID", "The FinOps Agent's CLUSTER_ID, not the kubeconfig context name. Leave empty to detect it. Applies only to this cluster.",
		&f.clusterID, "Detected automatically")
}

func (a *App) settingsCurrency(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	if !a.settingsConfigReady(c, d) {
		return
	}
	ui.Column(c).Gap(6).Children(func() {
		setLabel(c, p, "Display currency")
		setHint(c, p, "Saved automatically.")
		code := d.cfg.data.fileParsed.OpenCostCurrency
		var opts []field.SelectOption
		for _, o := range currencyOptionsFor(code) {
			opts = append(opts, field.SelectOption{Value: o.code, Label: o.label})
		}
		ui.Box(c).Width(360).Disabled(d.currencyBusy || d.saving).Children(func() {
			if field.Select(c.Key("currency"), &code, field.SelectProps{Options: opts}).Changed() {
				a.saveCurrency(d, code)
			}
		})
		setHint(c, p, "Automatic uses the currency reported by the active cost source, or USD when unavailable. Overrides relabel amounts; Radar does not convert them.")
		managed := d.cfg.data.OpenCostManaged
		if managed {
			setHint(c, p, fmt.Sprintf("CLI or Helm currently sets %s; that override stays active until it is removed.", d.cfg.data.Effective.OpenCostCurrency))
		}
		switch {
		case d.currencyBusy:
			setHint(c, p, "Saving…")
		case d.currencyErr != "":
			ui.Text(c, "Could not save: "+d.currencyErr).FontSize(12).TextColor(p.Error).Wrap().Selectable()
		case d.currencyOK:
			ui.Text(c, cond(managed, "Saved for when the CLI or Helm override is removed", "Saved")).FontSize(12).TextColor(p.Success)
		}
	})
}

// OpenObserve.

func (a *App) settingsOpenObserve(c *ui.Context, d *settingsDialog, f *openObserveForm, matched bool) {
	p := a.pal()
	conn := f.state.Connection
	match := f.state.Cluster.Match
	if matched {
		a.settingsMetricsStatus(c, d)
		setSmall(c, p, fmt.Sprintf("Matched by %s (%s=%s)", cond(match.By == "uid", "cluster ID", "confirmed name"), match.Label, match.Value))
	}
	if conn != nil && len(conn.Clusters) > 1 {
		setSmall(c, p, fmt.Sprintf("Shared by %d clusters. Changes apply to all of them.", len(conn.Clusters)))
	}
	if f.state.Cluster.Error != "" {
		setWarn(c, p, f.state.Cluster.Error)
	}
	ui.Column(c.Key("oo-form")).Gap(16).Disabled(f.busy).Children(func() {
		edited := setField(c, p, "Address", "", &f.url, "https://openobserve.example.com")
		edited = setField(c, p, "Organization", "The organization ID from OpenObserve. Leave empty for default.", &f.org, "default") || edited
		edited = setField(c, p, "User or service account email", "", &f.user, "") || edited
		a.settingsURL(c, "oo-account", "Create a service account in OpenObserve", openObserveAccountDocs)
		if f.envToken() {
			setLabel(c, p, "Token")
			setSmall(c, p, "Token from $"+conn.TokenEnv)
		} else {
			help, placeholder := "Saved in ~/.radar/config.json, readable only by you.", ""
			if conn != nil && f.sameTarget() {
				placeholder = "Saved — leave empty to keep"
			} else if conn != nil {
				help = "A new address, organization or user needs its own token. " + help
			}
			edited = setSecret(c, p, "Token", help, &f.token, placeholder) || edited
		}
		setFold(c, p, "oo-advanced", "Advanced", &f.advanced, func() {
			edited = setField(c, p, "CA certificate file", "", &f.ca, "/path/to/ca.pem") || edited
			edited = setField(c, p, "Cluster label", "Only when OpenObserve names clusters with a label Radar doesn’t know.", &f.label, "") || edited
		})
		if edited {
			// An answer about the old values must not confirm the new ones.
			f.result, f.err, f.saved = nil, "", false
		}
		a.settingsOpenObserveOutcome(c, f)
		label := "Save changes"
		switch {
		case f.confirming():
			label = "Confirm '" + f.result.Suggestion.Value + "' and save"
		case !f.dirty() && conn != nil && !matched:
			label = "Use for this cluster"
		}
		a.settingsSaveRow(c, settingsSave{
			label: label, dirty: f.dirty(), busy: f.busy, ready: f.confirming() || (conn != nil && !matched), err: f.err,
			blocked: strings.TrimSpace(f.url) == "" || strings.TrimSpace(f.user) == "",
			saved:   cond(f.saved, "Saved", ""),
			save:    func() { a.saveOpenObserve(d, f) }, discard: f.discard,
		})
		if f.reloadFailed {
			setWarn(c, p, "Saved, but Radar couldn’t reload the settings. Reopen Settings to see them.")
		}
	})
	if conn != nil && setLink(c, p, "oo-remove", "Remove OpenObserve connection", d.busy()) {
		a.removeOpenObserve(d, f)
	}
}

func (a *App) settingsOpenObserveOutcome(c *ui.Context, f *openObserveForm) {
	r := f.result
	if r == nil {
		return
	}
	p := a.pal()
	var lines []string
	switch r.Outcome {
	case "confirm":
		if r.Suggestion != nil {
			lines = append(lines, orDefault(r.Reason, "OpenObserve has metrics for "+r.Suggestion.String()+", matched only by name."))
		}
	case "not_found":
		if r.Reason != "" {
			lines = append(lines, r.Reason)
		}
		names := make([]string, len(r.ClusterNames))
		for i, n := range r.ClusterNames {
			names[i] = n.String()
		}
		lines = append(lines, cond(len(names) > 0, "OpenObserve has metrics for: "+strings.Join(names, ", ")+".", "OpenObserve has no cluster metrics yet."),
			"If OpenObserve names clusters with another label, set it under Advanced.")
		if r.ClusterUID != "" {
			lines = append(lines, "To match by ID, add the label radar_cluster_uid="+r.ClusterUID+" to this cluster’s metrics.")
		}
	case "saved":
		if n := r.Notes; n != nil {
			for _, s := range []string{cond(n.Collector, "Data comes from the OpenObserve collector.", ""), n.Warning, n.VersionWarning, missingFamilies(n.Missing)} {
				if s != "" {
					lines = append(lines, s)
				}
			}
		}
	}
	if len(lines) == 0 {
		return
	}
	saved := r.Outcome == "saved"
	setPanel(c.Key("oo-outcome"), cond(saved, p.Surface, p.Warning.Alpha(0.1)), cond(saved, p.Border, p.Warning.Alpha(0.4))).Children(func() {
		for _, s := range lines {
			setSmall(c, p, s)
		}
	})
}

// Agent Substrate.

func (a *App) settingsSubstrateView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	f := d.sub
	ui.Column(c).Gap(16).Children(func() {
		setText(c, p, "Substrate keeps actors, templates and workers in its own API, not Kubernetes, and checks its own roles there. Radar reads them, read-only, as the identity below. Pools, worker Pods and Prometheus readings show either way.")
		if f == nil {
			if d.subConn.err != nil {
				setWarn(c, p, d.subConn.err.Error())
				if setLink(c, p, "retry-sub", "Retry", d.subConn.loading) {
					d.loadSubstrate(a)
				}
				return
			}
			setHint(c, p, "Loading the connection…")
			return
		}
		if !a.substrateInstalled() && f.view.Saved {
			setText(c, p, "Agent Substrate isn’t installed on this cluster, but a connection to it is still saved here. Disconnect it to remove it.")
		}
		tier := f.view.Access
		if d.subStatus.ok {
			tier = d.subStatus.data.APITier
		}
		a.settingsSubstrateTier(c, tier)
		ui.Column(c.Key("sub-form")).Gap(16).Disabled(f.busy).Children(func() { a.settingsSubstrateForm(c, d, f) })
	})
}

func (a *App) settingsSubstrateTier(c *ui.Context, t substrateapi.APITier) {
	p := a.pal()
	r := readSubstrateTier(t)
	setPanel(c.Key("sub-tier"), p.Elevated.Alpha(0.4), p.Border).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			setHint(c, p, "Status")
			fg := p.Text
			if t.State == "connected" {
				fg = p.Success
			} else if r.bad {
				fg = p.Error
			}
			ui.Text(c, r.title).FontSize(14).FontWeight(500).TextColor(fg)
			if t.State == "connected" && t.Endpoint != "" {
				ui.Text(c, t.Endpoint).Font(fontMono).FontSize(12).TextColor(p.Text2).Selectable()
			}
		})
		if r.detail != "" {
			setSmall(c, p, r.detail)
		}
		if r.next != "" {
			setSmall(c, p, "Next step: "+r.next)
		}
		if r.command != "" {
			a.settingsCommand(c, r.command)
		}
	})
}

func (a *App) settingsCommand(c *ui.Context, cmd string) {
	p := a.pal()
	ui.Row(c.Key("cmd:"+cmd)).Gap(8).Padding(4, 8).Radius(6).AlignItems(ui.Center).Background(p.Elevated).Border(1, p.Border).Children(func() {
		ui.Text(c, cmd).Font(fontMono).FontSize(12).TextColor(p.Text).Grow(1).Basis(0).MinWidth(0).Wrap().Selectable()
		setCopy(c.Key("copy"), cmd, "Copy command")
	})
}

func (a *App) settingsSubstrateForm(c *ui.Context, d *settingsDialog, f *substrateForm) {
	p := a.pal()
	latest := d.subConn.data
	if f.dirty() && (latest.Revision != f.view.Revision || latest.Target != f.view.Target) {
		setSmall(c, p, "This connection changed since you started editing (another Radar, the Desktop app, or the cluster). Saving is refused until you discard your edits and review it again.")
	}
	if f.view.TargetChanged {
		setPanel(c.Key("sub-changed"), p.Warning.Alpha(0.1), p.Warning.Alpha(0.4)).Children(func() {
			setLabel(c, p, "Saved for another cluster")
			setSmall(c, p, "This connection was saved while context "+f.view.Target.Context+" pointed at another cluster, so Radar doesn’t use it here. Use it for this cluster only if the same identity and API server belong here.")
			ui.Row(c).Gap(8).Children(func() {
				if a.settingsButton(c.Key("sub-reconfirm"), "Use it for this cluster", setSecondary, f.busy) {
					a.putSubstrate(d, f, substrateUpdate{Action: "reconfirm", Settings: f.savedSettings()}, "Saved for this cluster.")
				}
				if a.settingsButton(c.Key("sub-decline"), "Disconnect API instead", setSecondary, f.busy) {
					a.disconnectSubstrate(d, f)
				}
			})
		})
	}
	ui.Column(c.Key("sub-identity")).Gap(8).Disabled(f.view.TargetChanged).Children(func() {
		ui.Text(c, "Who Radar reads Substrate as").FontSize(14).FontWeight(600).TextColor(p.Text)
		inset := func(body func()) { ui.Column(c).PaddingLeft(24).Gap(8).Children(body) }
		choice.Radio(c.Key("id-token"), &f.identity, substrateIdentityToken, "A token file (recommended)", choice.RadioProps{})
		inset(func() {
			setSmall(c, p, "A viewer grant from a Substrate owner, in a file on the machine running Radar. Radar saves only the path, and never sends the token to this window.")
			if f.identity == substrateIdentityToken {
				setField(c, p, "Token file path", "", &f.token, "~/ate.token")
				setFold(c, p, "token-help", "How to get a viewer token", &f.tokenHelp, func() { a.settingsTokenHelp(c) })
			}
		})
		choice.Radio(c.Key("id-shared"), &f.identity, substrateIdentityShared, "Substrate’s shared client", choice.RadioProps{})
		inset(func() {
			setSmall(c, p, "The identity kubectl ate uses without --token-file. Radar creates its token with your Kubernetes access, and Substrate records the reads as it, not you: "+
				orDefault(f.view.SharedPrincipal, substrateSharedFallback))
			if f.identity == substrateIdentityShared {
				setPanel(c.Key("shared-owner"), p.Warning.Alpha(0.1), p.Warning.Alpha(0.4)).Children(func() {
					setLabel(c, p, "This identity may be a global owner")
					setSmall(c, p, "Substrate’s installer makes it an owner of every atespace unless the operators chose other owners. Radar only reads, but anyone who can create its token has every right it has.")
				})
			}
		})
	})
	if d.subStatus.ok {
		line, found := substrateServiceLine(d.subStatus.data, strings.TrimSpace(f.endpoint))
		if found != nil && !*found {
			setWarn(c, p, line)
		} else {
			setSmall(c, p, line)
		}
	}
	setFold(c, p, "sub-advanced", "Advanced: API server address, TLS and atespaces", &f.advanced, func() {
		ui.Column(c.Key("sub-advanced-fields")).Gap(12).Disabled(f.view.TargetChanged).Children(func() {
			setField(c, p, "Endpoint", "host:port. Radar dials it directly instead of port-forwarding.", &f.endpoint, "api.example.com:443")
			setField(c, p, "TLS server name", "Defaults to api.ate-system.svc.", &f.name, "api.ate-system.svc")
			setField(c, p, "CA file", "PEM. Defaults to the cluster’s trust bundle for Substrate.", &f.ca, "/path/to/ca.pem")
			setField(c, p, "Atespaces to read if listing is denied", "Only used when the identity can’t list atespaces; the rest stay unknown. These names don’t limit what it can read.", &f.atespaces, "research, support-bots")
		})
	})
	if f.missingToken() && f.dirty() {
		setHint(c, p, "Enter the token file’s path to save.")
	}
	a.settingsSaveRow(c, settingsSave{
		dirty: f.dirty(), blocked: f.missingToken(), busy: f.busy, saved: f.msg, err: f.err,
		save: func() { a.saveSubstrate(d, f) }, discard: f.discard,
	})
	if f.view.Saved && !f.view.TargetChanged && setLink(c, p, "sub-disconnect", "Disconnect API", f.busy) {
		a.disconnectSubstrate(d, f)
	}
}

func (a *App) settingsTokenHelp(c *ui.Context) {
	p := a.pal()
	setSmall(c, p, "1. Mint a token for your own ServiceAccount, for example in a namespace set aside for Substrate users:")
	a.settingsCommand(c, "kubectl create token -n ate-users <you> --audience api.ate-system.svc > ~/ate.token")
	setSmall(c, p, "The token expires; Radar rereads the file when it reconnects, so write a fresh one there when it does.")
	setSmall(c, p, "2. Ask a Substrate owner to add user:system:serviceaccount:ate-users:<you> as a viewer: in the global access policy, to see workers and every atespace; or in one atespace’s policy, to see its actors and templates only. Workers then stay unread: only a global viewer may list them.")
	setSmall(c, p, "Have the owner use their credentials to read and update the access policy on the Substrate instance you’re configuring, through the configured endpoint and trust settings, or the ate-system/api Service on this cluster.")
	a.settingsURL(c, "substrate-docs", "Managing access", substrateAccessDocs)
}
