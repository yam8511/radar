package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/connections"
	"github.com/skyhook-io/radar/internal/usagedata"
)

const (
	settingsAccessDocs = "https://radarhq.io/docs/cloud/rbac"
	settingsUsageDocs  = "https://radarhq.io/docs/configuration/usage-stats"
)

// settingsRow is one thing Radar is connected to. tone is ok, warn, off or
// unknown.
type settingsRow struct {
	section       string
	icon          *ui.SVG
	label, tone   string
	value, detail string
	copy          string
}

func metricsConnectionLabel(s metricsStatus) string {
	switch {
	case s.Source != nil && s.Source.Unavailable:
		return "OpenObserve unavailable"
	case s.Connected:
		return "Connected"
	case s.GKESystemMetrics:
		return "GKE system metrics"
	case s.Discovering:
		return "Discovering…"
	}
	return "Not connected"
}

func costMissing(reason string) bool {
	return slices.Contains([]string{"no_prometheus", "no_cost_source", "no_metrics"}, reason)
}

// costSettingsAction is where an unavailable cost source is fixed, and what
// the button that goes there says.
func costSettingsAction(reason string) (section, label string) {
	switch reason {
	case "metrics_settings_error":
		return settingsMetrics, "Review metrics settings"
	case "cost_settings_error":
		return settingsCost, "Review cost settings"
	case "no_prometheus", "metrics_port_forward_disabled":
		return settingsMetrics, "Configure metrics"
	}
	return settingsCost, "Configure cost source"
}

func (a *App) settingsRows(d *settingsDialog) []settingsRow {
	cluster := settingsRow{section: settingsConnection, icon: lucide.Boxes(), label: "Cluster", tone: "unknown", value: "Connecting…"}
	if d.cluster.ok {
		ci := d.cluster.data
		cluster.tone, cluster.value = "ok", ci.Context
		cluster.detail = fmt.Sprintf("Kubernetes %s · %d %s", ci.KubernetesVersion, ci.NodeCount, cond(ci.NodeCount == 1, "node", "nodes"))
	}

	metrics := settingsRow{section: settingsMetrics, icon: lucide.Activity(), label: "Metrics", tone: "unknown", value: "Checking…"}
	switch s := d.prom.data; {
	case !d.prom.ok && d.prom.err != nil:
		metrics.tone, metrics.value = "warn", "Status unavailable"
	case d.prom.ok && !(d.relayAsked && d.prom.loading):
		metrics.value = metricsConnectionLabel(s)
		unavailable := s.Source != nil && s.Source.Unavailable
		switch {
		case !unavailable && (s.Connected || s.GKESystemMetrics):
			metrics.tone = "ok"
			if s.Connected {
				metrics.detail = s.Address
			}
		case unavailable || (!s.Discovering && s.Error != ""):
			metrics.tone, metrics.detail = "warn", "Open Metrics for connection details."
		case !s.Discovering:
			metrics.tone = "off"
		}
	}

	cost := settingsRow{section: settingsCost, icon: lucide.Coins(), label: "Cost", tone: "unknown", value: "Checking…"}
	switch s := d.cost.data; {
	case !d.cost.ok && d.cost.err != nil:
		cost.tone, cost.value = "warn", "Unavailable"
	case d.cost.ok && s.Available:
		cost.tone, cost.value, cost.detail = "ok", costSourceLabel(string(s.Source)), costFreshness(string(s.Source), s.Window, s.DataThrough)
	case d.cost.ok:
		reason := string(s.Reason)
		cost.tone, cost.value = "warn", "Unavailable"
		if costMissing(reason) {
			cost.tone, cost.value = "off", "No cost data"
		}
		cost.section, _ = costSettingsAction(reason)
		switch reason {
		case "no_prometheus":
			cost.detail = "Connect OpenCost metrics in Metrics."
		case "no_metrics":
			cost.detail = "The active cost source returned no allocation data."
		case "access_denied":
			cost.detail = "Your current permissions do not allow cost data."
		default:
			cost.detail = costUnavailableMessage(s.Reason, false)
		}
	}

	mcp := settingsRow{section: settingsAdvanced, icon: lucide.Zap(), label: "MCP", tone: "unknown", value: "Checking…"}
	if d.caps.ok {
		mcp.tone, mcp.value = "off", "Off"
		if d.caps.data.MCPEnabled {
			mcp.tone, mcp.value = "ok", cond(d.caps.data.MCPReadOnly, "Read-only", "On")
			mcp.detail = a.settingsMCPURL(d)
			mcp.copy = mcp.detail
		}
	}

	ai := settingsRow{section: settingsAI, icon: lucide.Sparkles(), label: "AI investigations"}
	v := a.ai
	switch {
	case !v.agentsLoaded:
		ai.tone, ai.value = "unknown", "Checking…"
	case v.agentsErr != nil:
		ai.tone, ai.value = "warn", "Couldn't check"
	case !v.agents.Eligible:
		ai.tone, ai.value = "off", "Not available in this deployment"
	case v.agents.Enabled && len(v.usableAgents()) > 0:
		ag, _, _ := v.chosen()
		ai.tone, ai.value, ai.detail = "ok", "Ready", orDefault(ag.Label, ag.Name)
	case v.agents.CLIOverride:
		ai.tone, ai.value = "warn", "RADAR_AI_CLI_BIN can't be run"
	case len(v.usableAgents()) > 0:
		ai.tone, ai.value = "warn", "Not available right now"
	default:
		ai.tone, ai.value = "off", "No agent CLI"
	}
	return []settingsRow{cluster, metrics, cost, mcp, ai}
}

func (a *App) settingsMCPURL(d *settingsDialog) string {
	if d.caps.data.MCPReadOnly {
		return a.mcpURL() + "-readonly"
	}
	return a.mcpURL()
}

func (a *App) settingsOverviewView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	ui.Column(c).Radius(6).Border(1, p.Border).Clip().Children(func() {
		for i, r := range a.settingsRows(d) {
			row := ui.ButtonBase(c.Key("overview:"+r.label)).Label("Open "+settingsSectionLabels[r.section]+" for "+r.label).Row().
				Gap(12).Padding(8, 12).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			if i > 0 {
				row.BorderWidth(1, 0, 0, 0).BorderColor(p.BorderSubtle)
			}
			if row.Hovered() {
				row.Background(p.Hover)
			}
			copied := false
			row.Children(func() {
				ui.Icon(c, r.icon).FontSize(16).TextColor(p.Text3)
				ui.Text(c, r.label).Width(128).Shrink(0).FontSize(14).TextColor(p.Text)
				dot := map[string]ui.Color{"ok": p.Success, "warn": p.Warning, "unknown": p.Text3, "off": p.TextDisabled}
				ui.Box(c).Width(8).Height(8).Radius(4).Shrink(0).Background(dot[r.tone])
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, r.value).FontSize(14).TextColor(p.Text2).SingleLine()
					if r.detail != "" {
						ui.Text(c, r.detail).FontSize(12).TextColor(p.Text3).Wrap()
					}
				})
				if r.copy != "" {
					copied = setCopy(c.Key("copy"), r.copy, "Copy MCP URL")
				}
				ui.Icon(c, lucide.ChevronRight()).FontSize(16).TextColor(p.TextDisabled)
			})
			if row.Clicked() && !copied {
				d.show(a, r.section)
			}
		}
	})
	a.settingsPreviousNotice(c, d)
	setDivider(c, p)
	setFold(c, p, "config-files", "Configuration files", &d.filesOpen, func() {
		ui.Column(c).Gap(12).PaddingTop(8).Children(func() {
			setSmall(c, p, "CLI and Desktop share these files in ~/.radar/ on this machine.")
			for _, f := range [][2]string{
				{"config.json", "Startup defaults, such as browser, port and timeline storage. Flags take precedence."},
				{"settings.json", "Local preferences, audit settings and OCI registry sources."},
				{"clusters.json", "Metrics, Argo CD and Cost connections and credentials, saved per kubeconfig entry."},
			} {
				ui.Row(c.Key(f[0])).Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Text(c, f[0]).Width(96).Shrink(0).Font(fontMono).FontSize(12).TextColor(p.Text)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
						setSmall(c, p, f[1])
						if f[0] == "clusters.json" && setLink(c, p, "by-cluster", "Review integration settings by cluster", false) {
							d.show(a, settingsConnection)
						}
					})
				})
			}
			setHint(c, p, "Credentials are permission-protected plaintext, not encrypted. Connection edits from another process apply on the next integration operation.")
		})
	})
}

// settingsPreviousNotice says where the settings saved before they were kept
// per cluster went.
func (a *App) settingsPreviousNotice(c *ui.Context, d *settingsDialog) {
	var kinds []config.Integration
	for _, k := range []config.Integration{config.IntegrationMetrics, config.IntegrationCost} {
		if p, ok := d.conns.data.Profiles[k]; ok && p.State == "auto" && p.Legacy != nil && p.Legacy.Error == "" && !p.Legacy.NoticeDismissed {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		return
	}
	p := a.pal()
	setPanel(c.Key("previous"), p.AccentMuted, p.Border).MarginTop(12).Children(func() {
		setLabel(c, p, "Integration settings are now saved per cluster")
		setSmall(c, p, "Your previous global settings no longer apply automatically. To use them for this cluster, choose Copy settings from… → Previous global settings in its tab.")
		ui.Row(c).Gap(16).Children(func() {
			for _, k := range kinds {
				if setLink(c, p, "review:"+string(k), "Review "+integrationNames[k], false) {
					d.show(a, cond(k == config.IntegrationMetrics, settingsMetrics, settingsCost))
				}
			}
			if setLink(c, p, "dismiss", "Don’t show again", d.noticeBusy) {
				a.dismissSettingsNotice(d)
			}
		})
		if d.noticeErr != "" {
			setWarn(c, p, d.noticeErr)
		}
	})
}

func verbSeverity(v string) string {
	switch v {
	case "*", "escalate", "bind", "impersonate", "delete", "deletecollection":
		return "error"
	case "create", "update", "patch":
		return "warning"
	case "get", "list", "watch":
		return "success"
	}
	return "info"
}

func (a *App) settingsPermsView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	ui.Column(c).Gap(16).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.End).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
				setHint(c, p, "Identity")
				ui.Text(c, orDefault(d.me.data.Username, "(current kubeconfig user)")).FontSize(14).TextColor(p.Text).Padding(6, 8).
					Radius(6).Background(p.Elevated).Border(1, p.Border).SingleLine().Selectable()
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
				setHint(c, p, "Namespace")
				names := a.namespaces
				if !slices.Contains(names, d.whoNS) {
					names = append(slices.Clone(names), d.whoNS)
				}
				opts := make([]field.SelectOption, len(names))
				for i, n := range names {
					opts[i] = field.SelectOption{Value: n, Label: n}
				}
				if field.Select(c.Key("who-ns"), &d.whoNS, field.SelectProps{Options: opts}).Changed() {
					d.whoPicked, d.who.ok = true, false
					d.loadWhoami(a)
				}
			})
		})
		setHint(c, p, "Computed by the Kubernetes API via SelfSubjectRulesReview. Shows what you can do in "+d.whoNS+", plus any cluster-scoped rules that apply everywhere.")
		switch {
		case d.who.err != nil:
			ui.Text(c, "Failed to load: "+d.who.err.Error()).FontSize(14).TextColor(p.Error).Wrap().Selectable()
		case !d.who.ok:
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				ui.Text(c, "Querying apiserver…").FontSize(14).TextColor(p.Text3)
			})
		default:
			a.settingsRules(c, d.who.data)
		}
		if denied := d.restricted.data.denied(); len(denied) > 0 {
			ui.Column(c).Gap(8).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Lock()).FontSize(14).TextColor(p.Warning)
					setSubHeading(c, p, fmt.Sprintf("Restricted resources (%d)", len(denied)))
				})
				setHint(c, p, "These kinds are hidden by your permissions.")
				ui.Row(c).Wrap().Gap(6).Children(func() {
					for _, k := range denied {
						severityBadge(c, k, "neutral")
					}
				})
				a.settingsURL(c, "access-docs", "How to get access", settingsAccessDocs)
			})
		}
	})
}

func (a *App) settingsRules(c *ui.Context, w whoami) {
	p := a.pal()
	if w.Incomplete {
		msg := "The apiserver returned an incomplete rule set"
		if w.EvaluationError != "" {
			msg += " (" + w.EvaluationError + ")"
		}
		setPanel(c, p.Warning.Alpha(0.1), p.Warning.Alpha(0.2)).Children(func() {
			setSmall(c, p, msg+". The list below may understate your actual permissions.")
		})
	}
	badges := func(list []string, sev func(string) string) {
		for _, s := range list {
			severityBadge(c, s, sev(s))
		}
	}
	always := func(sev string) func(string) string { return func(string) string { return sev } }
	word := func(s string) { ui.Text(c, s).FontSize(12).TextColor(p.Text2) }
	row := func() ui.Element {
		return ui.Row(c).Wrap().Gap(4).AlignItems(ui.Center).Padding(8, 10).Radius(6).Background(p.Elevated.Alpha(0.5)).Border(1, p.BorderSubtle)
	}
	ui.Column(c).Gap(8).Children(func() {
		setSubHeading(c, p, fmt.Sprintf("Resource permissions (%d)", len(w.ResourceRules)))
		if len(w.ResourceRules) == 0 {
			ui.Text(c, "No resource permissions in this namespace.").FontSize(14).TextColor(p.Text3)
		}
		for _, r := range w.ResourceRules {
			row().Children(func() {
				badges(r.Verbs, verbSeverity)
				word("on")
				if len(r.Resources) == 0 {
					word("(no resources)")
				}
				badges(r.Resources, always("info"))
				if slices.ContainsFunc(r.APIGroups, func(g string) bool { return g != "" }) {
					word("in")
					for _, g := range r.APIGroups {
						severityBadge(c, orDefault(g, "core"), "neutral")
					}
				}
				if len(r.ResourceNames) > 0 {
					word("named")
					badges(r.ResourceNames, always("neutral"))
				}
			})
		}
	})
	if len(w.NonResourceRules) == 0 {
		return
	}
	ui.Column(c).Gap(8).Children(func() {
		setSubHeading(c, p, fmt.Sprintf("Non-resource permissions (%d)", len(w.NonResourceRules)))
		for _, r := range w.NonResourceRules {
			row().Children(func() {
				badges(r.Verbs, verbSeverity)
				word("on")
				badges(r.NonResourceURLs, always("neutral"))
			})
		}
	})
}

func (a *App) settingsConnectionView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	run := d.cfg.data.Effective
	ui.Column(c).Gap(16).Disabled(d.saving).Children(func() {
		setSubHeading(c, p, "Cluster")
		setField(c, p, "Primary Kubeconfig", "File path loaded before additional directories", &d.draft.kubeconfig,
			cond(len(run.KubeconfigDirs) > 0, "No primary file configured", "~/.kube/config"))
		setEffective(c, p, d.draft.kubeconfig, run.Kubeconfig)
		setField(c, p, "Kubeconfig Directories", "Additional kubeconfig directories. Without a primary file, they replace KUBECONFIG", &d.draft.dirs, "/path/to/dir1, /path/to/dir2")
		setEffective(c, p, strings.Join(d.draft.dirList(), ", "), strings.Join(run.KubeconfigDirs, ", "))
		setField(c, p, "Default Namespace", "Startup default only — change the active namespace live anytime from the header switcher", &d.draft.namespace, "All namespaces")
		setEffective(c, p, d.draft.namespace, run.Namespace)
		setToggle(c, p, "Reopen on the last used cluster", "Come back to the cluster you were working in. Turn off to use your kubeconfig's current context on the next Desktop start.", &d.draft.reopen, false)
		setSubHeading(c, p, "Server")
		setField(c, p, "Port", "Fixed server port (leave empty for random). Set this to keep a stable MCP endpoint.", &d.draft.port, "Random")
		if port := a.mcpPort(); port != 0 && strings.TrimSpace(d.draft.port) != "" {
			setEffective(c, p, d.draft.port, strconv.Itoa(port))
		}
		// The connection to Gitea has a page of its own in this window.
		setSubHeading(c, p, "Gitea Actions")
		setHint(c, p, "The Gitea servers that build your images, to show the run behind each workload’s commit.")
		if setLink(c, p, "gitea", "Open Gitea Actions settings", false) {
			d.requestClose()
			if !d.open {
				a.setKind(pageGitea)
			}
		}
	})
	setDivider(c, p)
	a.settingsSavedClusters(c, d)
}

// settingsSavedClusters lists what is saved for every kubeconfig entry, and
// removes what belongs to entries that are gone.
func (a *App) settingsSavedClusters(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	ui.Column(c).Gap(12).Children(func() {
		ui.Text(c, "Integration settings by cluster").FontSize(14).FontWeight(600).TextColor(p.Text)
		setSmall(c, p, "Metrics, Argo CD and Cost settings saved for each kubeconfig entry. Edit the current cluster’s in its own tab. Removing an entry applies immediately and changes nothing in Kubernetes or the backend.")
		switch {
		case d.conns.err != nil:
			setWarn(c, p, d.conns.err.Error())
			if setLink(c, p, "reload-conns", "Reload integration settings", d.conns.loading) {
				d.loadConnections(a)
			}
			return
		case !d.conns.ok:
			setHint(c, p, "Loading integration settings…")
			return
		case len(d.conns.data.Connections) == 0:
			setHint(c, p, "No integration settings saved yet.")
		}
		var order []string
		byBinding := map[string][]connections.StoredSettingsView{}
		for _, s := range d.conns.data.Connections {
			if _, ok := byBinding[s.Binding]; !ok {
				order = append(order, s.Binding)
			}
			byBinding[s.Binding] = append(byBinding[s.Binding], s)
		}
		for _, b := range order {
			a.settingsSavedCluster(c.Key("saved:"+b), d, byBinding[b])
		}
		if d.connMsg != "" {
			setSmall(c, p, d.connMsg)
		}
	})
}

func (a *App) settingsSavedCluster(c *ui.Context, d *settingsDialog, entries []connections.StoredSettingsView) {
	p := a.pal()
	e := entries[0]
	current, available := false, true
	for _, pr := range d.conns.data.Profiles {
		current = current || pr.Target.Binding == e.Binding
	}
	var parts []string
	for _, s := range entries {
		available = available && s.Availability == "available"
		state := cond(s.Integration == config.IntegrationCost, "Automatic", "auto-discovery")
		if s.Error != "" || (s.Mode != "" && s.Mode != "auto") || s.URL != "" || s.SecretSet || s.ClusterID != "" {
			state = "saved"
		}
		parts = append(parts, integrationNames[s.Integration]+": "+state)
	}
	setPanel(c, p.Elevated.Alpha(0.5), p.BorderSubtle).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, e.Context).FontSize(12).FontWeight(500).TextColor(p.Text)
			switch {
			case current:
				severityBadge(c, "Current cluster", "neutral")
			case e.Availability == "removed":
				severityBadge(c, "Not in kubeconfig", "neutral")
			case e.Availability == "unavailable":
				severityBadge(c, "Kubeconfig not loaded", "neutral")
			}
		})
		setHint(c, p, e.Source+" · "+e.InFileName)
		if !current && e.Availability == "removed" {
			setSmall(c, p, "This kubeconfig entry is gone, but its integration settings are still saved. To reuse one, select the new context and choose “Copy settings from…” in that integration’s settings.")
		}
		if current || available {
			setSmall(c, p, strings.Join(parts, " · "))
			return
		}
		ui.Row(c).Gap(12).Children(func() {
			for _, s := range entries {
				if s.Availability != "available" && setLink(c, p, "forget:"+string(s.Integration), "Remove "+integrationNames[s.Integration], false) {
					a.forgetConn(d, s)
				}
			}
		})
	})
}

type aiOption struct{ value, label string }

var (
	claudeModels = []aiOption{
		{"", "Default — Use Claude Code's configured model"},
		{"opus", "Opus — Most capable, best for complex problems"},
		{"sonnet", "Sonnet — Balanced, efficient for routine work"},
		{"haiku", "Haiku — Fastest, quick checks"},
	}
	codexEfforts = []aiOption{
		{"", "Default — Radar's default (medium)"},
		{"low", "Low — Fastest, least reasoning"},
		{"medium", "Medium — Balanced depth"},
		{"high", "High — Most thorough, slowest"},
	}
)

// aiProfileNote is what the execution profile does and does not hold back.
// only: the agent has no other profile.
func aiProfileNote(agent, profile string, only bool) string {
	if profile == "safeguarded" {
		lead := cond(only, "Radar always runs this agent with safeguards. ", "")
		switch agent {
		case "claude":
			return lead + "Claude’s built-in tools are disabled, and MCP access is limited to Radar’s read-only investigation tools. Your Claude settings, hooks, and CLAUDE.md instructions still apply and are outside Radar’s control."
		case "codex":
			return lead + "Radar excludes your Codex configuration and other MCP servers. Codex’s sandboxed shell can still read files on this machine; it cannot write or reach the network."
		}
		return lead + "Radar uses this agent’s safeguarded execution profile. Review the agent’s documented restrictions before continuing."
	}
	own := "Radar still enables the agent CLI’s own sandbox, but that sandbox does not constrain external MCP servers."
	switch agent {
	case "cursor-agent":
		own = "Radar passes Cursor --force, which auto-approves its built-in tools and every MCP server it loads, including your global servers. Cursor’s sandbox does not reliably confine those tools to Radar’s temporary working directory."
	case "claude":
		own = "Claude uses the permissions from your setup; Radar does not override them."
	case "opencode":
		own = "Radar runs OpenCode with --auto, which automatically approves actions that your configuration would normally ask about, including built-in tools and configured MCP servers. Explicit denials still apply. Radar does not enforce a CLI sandbox."
	}
	if only {
		return "Radar must use this agent's normal setup. Radar cannot constrain its external tools or MCP servers; they may access local files or the network and may be able to change your cluster. " + own
	}
	return "Uses your agent's normal configuration and other configured tools and MCP servers. Radar cannot constrain that external tooling; it may access local files or the network and may be able to change your cluster. " + own + " Choose this only when you need that setup."
}

func aiModelHint(agent, profile string) (placeholder, hint string) {
	switch agent {
	case "cursor-agent":
		return "Default (e.g. auto, gpt-5.2, composer-2.5)", "Leave empty for your Cursor default, or enter a model slug Cursor supports."
	case "codex":
		if profile == "full-local" {
			return "Default (e.g. gpt-5-codex, o3)", "Your Codex setup uses its configured model; set a slug here to override it."
		}
		return "Default (e.g. gpt-5-codex, o3)", "Leave empty for Codex's default, or enter a model your Codex version supports."
	case "opencode":
		return "Default (provider/model)", "Leave empty for OpenCode's default, or enter a provider/model from opencode models."
	}
	return "Default", "Leave empty for the agent's default, or enter a model identifier it supports."
}

func (a *App) settingsAIView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	v := a.ai
	if a.settingsOperatorManaged() {
		a.settingsAICloud(c, p, d)
		return
	}
	agents := v.usableAgents()
	if !v.agents.Enabled || len(agents) == 0 {
		a.settingsAIUnavailable(c, d)
		return
	}
	ag := agents[0]
	for _, x := range agents {
		if x.Name == d.ai.Agent {
			ag = x
		}
	}
	profile := ""
	if len(ag.Profiles) > 0 {
		profile = ag.Profiles[0]
	}
	if slices.Contains(ag.Profiles, d.ai.Profile) {
		profile = d.ai.Profile
	}
	model, effort := d.ai.Model, d.ai.Effort
	if ag.Name != d.ai.Agent {
		model, effort = "", ""
	}
	caption := func(s string) {
		ui.Text(c, strings.ToUpper(s)).FontSize(11).FontWeight(500).TextColor(p.Text3)
	}
	edit := func(change func(*AIChoice)) {
		d.ai = AIChoice{Agent: ag.Name, Profile: profile, Model: model, Effort: effort}
		change(&d.ai)
		d.aiOK, d.aiErr = false, ""
	}
	pick := func(label string, opts []aiOption, value string, set func(*AIChoice, string)) {
		caption(label)
		sel := make([]field.SelectOption, len(opts))
		for i, o := range opts {
			sel[i] = field.SelectOption{Value: o.value, Label: o.label}
		}
		if field.Select(c.Key("pick:"+label), &value, field.SelectProps{Options: sel}).Changed() {
			edit(func(x *AIChoice) { set(x, value) })
		}
	}
	ui.Column(c).Gap(14).Children(func() {
		if len(agents) > 1 {
			ui.Column(c).Gap(6).Children(func() {
				caption("Agent")
				idx, labels := 0, make([]string, len(agents))
				for i, x := range agents {
					labels[i] = orDefault(x.Label, x.Name)
					if x.Name == ag.Name {
						idx = i
					}
				}
				if action.Segmented(c.Key("settings-agent"), &idx, labels, action.SegmentedProps{}).Changed() {
					next := AIChoice{Agent: agents[idx].Name}
					if len(agents[idx].Profiles) > 0 {
						next.Profile = agents[idx].Profiles[0]
					}
					edit(func(x *AIChoice) { *x = next })
				}
			})
		}
		ui.Column(c).Gap(6).Children(func() {
			if len(ag.Profiles) > 1 {
				caption("How Radar runs it")
				idx, labels := 0, make([]string, len(ag.Profiles))
				for i, x := range ag.Profiles {
					labels[i] = cond(x == "safeguarded", "Radar safeguards", "Your "+orDefault(ag.Label, ag.Name)+" setup")
					if x == profile {
						idx = i
					}
				}
				if action.Segmented(c.Key("settings-profile"), &idx, labels, action.SegmentedProps{}).Changed() {
					edit(func(x *AIChoice) { x.Profile = ag.Profiles[idx] })
				}
			}
			note := aiProfileNote(ag.Name, profile, len(ag.Profiles) == 1)
			if profile == "safeguarded" {
				setHint(c, p, note)
				return
			}
			ui.Row(c).Gap(6).Padding(8).Radius(6).AlignItems(ui.Start).Background(p.Warning.Alpha(0.1)).Border(1, p.Warning.Alpha(0.4)).Children(func() {
				ui.Icon(c, lucide.TriangleAlert()).FontSize(12).TextColor(p.Warning).MarginTop(3)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { setSmall(c, p, note) })
			})
		})
		ui.Column(c).Gap(6).Children(func() {
			if ag.Name == "claude" {
				pick("Model", claudeModels, model, func(x *AIChoice, m string) { x.Model = m })
				setHint(c, p, "Aliases always resolve to the latest of that tier.")
				return
			}
			placeholder, hint := aiModelHint(ag.Name, profile)
			caption("Model")
			if field.Input(c.Key("model"), &model, field.InputProps{Placeholder: placeholder}).Label("Model").Changed() {
				edit(func(x *AIChoice) { x.Model = model })
			}
			setHint(c, p, hint)
		})
		if ag.Name == "codex" {
			ui.Column(c).Gap(6).Children(func() {
				pick("Reasoning effort", codexEfforts, effort, func(x *AIChoice, e string) { x.Effort = e })
			})
		}
		a.settingsSaveRow(c, settingsSave{
			dirty: d.ai != d.aiSaved, saved: cond(d.aiOK, "Saved", ""), err: d.aiErr,
			save: func() {
				d.ai.Model = strings.TrimSpace(d.ai.Model)
				a.SetAIChoice(d.ai)
				d.aiSaved, d.aiOK = d.ai, true
				if err := a.keepAIChoice(); err != nil {
					d.aiOK, d.aiErr = false, "In use now, but not kept for the next start: "+err.Error()
				}
			},
			discard: func() { d.ai, d.aiErr = d.aiSaved, "" },
		})
		a.settingsAIHistory(c, d)
	})
}

func (a *App) settingsAIHistory(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	v := a.ai
	ui.Row(c).Gap(8).PaddingTop(12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
		text := "Investigation transcripts are kept on this machine (~/.radar) so history survives restarts."
		if d.aiCleared != "" {
			text += " " + d.aiCleared
		}
		ui.Text(c, text).FontSize(11).TextColor(p.Text3).Grow(1).Basis(0).MinWidth(0).Wrap()
		if !d.aiClear {
			if a.settingsButton(c.Key("clear-history"), "Clear history…", setSecondary, v.clearing) {
				d.aiClear, d.aiCleared = true, ""
			}
			return
		}
		if a.settingsButton(c.Key("clear-cancel"), "Cancel", setSecondary, v.clearing) {
			d.aiClear = false
		}
		if a.settingsButton(c.Key("clear-all"), "Clear all history", setDanger, v.clearing) {
			a.clearAIFromSettings(d)
		}
	})
}

func (a *App) clearAIFromSettings(d *settingsDialog) {
	v := a.ai
	v.clearing = true
	go func() {
		err := a.client.AIClearHistory(context.Background())
		a.post(func() {
			v.clearing, d.aiClear, d.aiCleared = false, false, "History cleared."
			if err != nil {
				log.Printf("[nativeui] Failed to clear the investigation history: %v", err)
				d.aiCleared = "Couldn't clear history."
				return
			}
			if a.page == pageAI {
				a.loadAIRuns()
			}
		})
	}()
}

// settingsAIUnavailable says which reason applies: no CLI on this machine is
// only one of them.
func (a *App) settingsAIUnavailable(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	v := a.ai
	title, body, still, check := "No supported agent CLI found",
		"Install Claude Code, Codex, Cursor (cursor-agent), or OpenCode, and this tab will show the agent, model, and effort controls.",
		"Still not found.", true
	switch {
	case !v.agentsLoaded:
		title, body, check = "Checking…", "", false
	case v.agentsErr != nil:
		title, body, still = "Couldn't check for agent CLIs", "Try again.", ""
	case !v.agents.Eligible:
		title, body, check = "Not available in this deployment", "They need Radar running on your own computer, with MCP on and sign-in off.", false
	case v.agents.CLIOverride:
		title, body, still = "Radar can't run your RADAR_AI_CLI_BIN", "Fix the path, or remove it and restart Radar.", "Still can't run it."
	case len(v.usableAgents()) > 0:
		title, body, still = "AI investigations aren't available right now", "Try again in a moment.", ""
	}
	if d.aiChecked && !v.agentsLoading && check && still != "" {
		body += " " + still
	}
	setPanel(c, p.Elevated.Alpha(0.5), p.Border).Children(func() {
		setLabel(c, p, title)
		if body != "" {
			setHint(c, p, body)
		}
		if check {
			ui.Row(c).Children(func() {
				if a.settingsButton(c.Key("check-agents"), cond(v.agentsLoading, "Checking…", "Check again"), setBrand, v.agentsLoading) {
					d.aiChecked = true
					a.loadAIAgents(true)
				}
			})
		}
	})
}

func (a *App) settingsPrivacyView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	if !d.usage.ok {
		setText(c, p, cond(d.usage.err != nil, "Couldn't load privacy settings.", "Loading…"))
		return
	}
	st := d.usage.data
	on := st.State == usagedata.StateOn
	ui.Column(c).Gap(12).Children(func() {
		setText(c, p, "Radar reads your cluster from this machine and keeps what it reads here.")
		ui.Box(c).Height(8)
		setSubHeading(c, p, "Usage stats")
		next := on
		if setToggle(c, p, "Send anonymous usage stats", "Shows us which features get used, so we know what to build next. Sent straight to us, with no third-party trackers.", &next, !st.CanChange || d.usageBusy) {
			a.setUsageData(d, next)
		}
		if d.usageErr != "" {
			setWarn(c, p, "Not changed: "+d.usageErr)
		}
		for _, r := range [][2]string{
			{"What's sent", "The views you open, the actions and MCP tools you use, and each cluster's version, platform, size range and known integrations."},
			{"What isn't", "Names, contents, logs, identifiers, timestamps, or the resources in your clusters."},
		} {
			ui.Row(c.Key(r[0])).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, r[0]).Width(72).Shrink(0).FontSize(12).TextColor(p.Text3)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { setSmall(c, p, r[1]) })
			})
		}
		switch {
		case st.Source == usagedata.SourceEnv:
			setHint(c, p, fmt.Sprintf("Set by RADAR_USAGE_REPORTING=%s.", st.State))
		case st.DevelopmentBuild && on:
			setHint(c, p, "Development build: reports go to the log, never sent.")
		}
		label := cond(on, "See the next report", "See an example report")
		if on && st.NextReportAt != nil {
			label += " · " + cond(st.DevelopmentBuild, "logs", "sends") + " " + st.NextReportAt.Local().Format("Jan 2")
		}
		setFold(c, p, "usage-preview", label, &d.usageOpen, func() {
			raw, err := json.MarshalIndent(st.Preview, "", "  ")
			if err != nil {
				raw = []byte(err.Error())
			}
			ui.Box(c).Radius(6).Border(1, p.Border).Background(p.Elevated).Padding(8, 12).Children(func() {
				ui.Text(c, string(raw)).Font(fontMono).FontSize(11).TextColor(p.Text).Wrap().Selectable()
			})
		})
		a.settingsURL(c, "usage-docs", "How it works", settingsUsageDocs)
		if on && st.CanChange {
			setHint(c, p, "Waiting in ~/.radar/usage-report.json. Turning this off deletes it.")
		}
	})
}

func (a *App) settingsAdvancedView(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	run := d.cfg.data.Effective
	ui.Column(c).Gap(12).Disabled(d.saving).Children(func() {
		setSubHeading(c, p, "MCP")
		setHint(c, p, "Lets AI tools query this cluster through Radar over the Model Context Protocol. Full mode also allows changes. Settings take effect after restarting Radar.")
		if setToggle(c, p, "MCP Server", "", &d.draft.mcp, false) && !d.draft.mcp {
			d.draft.mcpReadOnly = false
		}
		if d.draft.mcp {
			setToggle(c, p, "Read-only MCP", "", &d.draft.mcpReadOnly, false)
		}
		if d.draft.mcp && d.caps.data.MCPEnabled {
			a.settingsMCPEndpoint(c, d)
		}
		setDivider(c, p)
		setSubHeading(c, p, "Timeline")
		ui.Column(c).Gap(4).Children(func() {
			setLabel(c, p, "Storage Backend")
			field.Select(c.Key("storage"), &d.draft.storage, field.SelectProps{Options: []field.SelectOption{
				{Value: "memory", Label: "Memory (default)"}, {Value: "sqlite", Label: "SQLite (persistent)"},
			}})
			setEffective(c, p, d.draft.storage, run.TimelineStorage)
		})
		setField(c, p, "History Limit", "Maximum events to retain", &d.draft.history, "10000")
		if run.HistoryLimit != 0 {
			setEffective(c, p, orDefault(strings.TrimSpace(d.draft.history), "10000"), strconv.Itoa(run.HistoryLimit))
		}
	})
}

func (a *App) settingsMCPEndpoint(c *ui.Context, d *settingsDialog) {
	p := a.pal()
	url, port := a.settingsMCPURL(d), a.mcpPort()
	setSmall(c, p, "Running MCP Endpoint")
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, url).Font(fontMono).FontSize(12).TextColor(p.Text).Padding(6, 10).Radius(6).Background(p.Elevated).
			Border(1, p.Border).Grow(1).Basis(0).MinWidth(0).SingleLine().Selectable()
		setCopy(c.Key("copy-mcp"), url, "Copy MCP URL")
	})
	switch {
	case strings.TrimSpace(d.draft.port) != "":
		ui.Text(c, "Port is pinned. MCP endpoint will remain stable across restarts.").FontSize(12).TextColor(p.Success).Wrap()
	case port != 0:
		ui.Row(c).Gap(8).Padding(8, 10).Radius(6).AlignItems(ui.Center).Background(p.Warning.Alpha(0.1)).Border(1, p.Warning.Alpha(0.2)).Children(func() {
			ui.Text(c, "Port changes on every restart. Pin it to keep a stable MCP endpoint.").FontSize(12).TextColor(p.Warning).Grow(1).Basis(0).MinWidth(0).Wrap()
			if a.settingsButton(c.Key("pin-port"), fmt.Sprintf("Pin port %d", port), setSecondary, false) {
				d.draft.port = strconv.Itoa(port)
			}
		})
	}
}
