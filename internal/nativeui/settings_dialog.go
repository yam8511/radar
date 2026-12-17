package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/usagedata"
	"github.com/skyhook-io/radar/pkg/opencost"
)

// The Settings dialog's sections. Argo CD's connection only serves the GitOps
// pages, which this window does not have, so it has no section here.
const (
	settingsOverview   = "overview"
	settingsPerms      = "perms"
	settingsConnection = "connection"
	settingsMetrics    = "prometheus"
	settingsCost       = "cost"
	settingsSubstrate  = "substrate"
	settingsAI         = "ai"
	settingsPrivacy    = "privacy"
	settingsAdvanced   = "advanced"
)

var settingsSectionLabels = map[string]string{
	settingsOverview: "Overview", settingsPerms: "My permissions", settingsConnection: "Connection",
	settingsMetrics: "Metrics", settingsCost: "Cost", settingsSubstrate: "Agent Substrate",
	settingsAI: "AI investigations", settingsPrivacy: "Privacy", settingsAdvanced: "Advanced",
}

// settingsDialog is one opening of Settings. Reopening, or loading another
// cluster's settings, makes a new one, so answers to an older one land nowhere.
type settingsDialog struct {
	open    bool
	section string
	context string
	// moved: the window changed cluster while a connection draft was open. The
	// draft stays on screen but must not be saved to the new cluster.
	moved bool

	cfg        loaded[savedConfig]
	conns      loaded[connectionsAnswer]
	caps       loaded[settingsCaps]
	cluster    loaded[clusterInfo]
	prom       loaded[metricsStatus]
	cost       loaded[opencost.CostSummary]
	me         loaded[authMe]
	who        loaded[whoami]
	whoNS      string
	whoPicked  bool
	restricted loaded[restrictedKinds]
	usage      loaded[usagedata.Status]
	usageBusy  bool
	usageErr   string
	usageOpen  bool
	filesOpen  bool

	// The startup settings: what the file holds, and the edits.
	saved, draft startupDraft
	carried      bool
	saving       bool
	saveMsg      string
	saveErr      string

	currencyBusy bool
	currencyOK   bool
	currencyErr  string

	confirmClose bool
	confirm      *settingsConfirm

	forms       map[config.Integration]*connForm
	connMsg     string
	noticeErr   string
	noticeBusy  bool
	relayAsked  bool
	polling     bool
	backend     string // the metrics backend the user looks at
	oo          *openObserveForm
	ooState     loaded[ooState]
	releasing   bool
	releaseErr  string
	sub         *substrateForm
	subStatus   loaded[substrateStatus]
	subConn     loaded[substrateConnection]
	ai, aiSaved AIChoice
	aiOK        bool
	aiErr       string
	aiClear     bool
	aiCleared   string
	aiChecked   bool
}

// settingsConfirm asks before a settings change that removes or redirects
// something. It stays open, with the reason, when run fails.
type settingsConfirm struct {
	open                  bool
	title, message, label string
	danger                bool
	busy                  bool
	err                   string
	run                   func()
}

// startupDraft is the part of config.json the dialog edits, as text.
type startupDraft struct {
	kubeconfig, dirs, namespace, port string
	reopen, mcp, mcpReadOnly          bool
	storage, history                  string
}

func startupDraftOf(c config.Config) startupDraft {
	num := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	return startupDraft{
		kubeconfig: c.Kubeconfig, dirs: strings.Join(c.KubeconfigDirs, ", "), namespace: c.Namespace, port: num(c.Port),
		reopen: c.RestoreLastDesktopContext == nil || *c.RestoreLastDesktopContext,
		mcp:    c.MCPEnabledOr(true), mcpReadOnly: c.MCPReadOnly != nil && *c.MCPReadOnly,
		storage: orDefault(c.TimelineStorage, "memory"), history: num(c.HistoryLimit),
	}
}

func (d startupDraft) dirList() []string {
	var out []string
	for _, s := range strings.Split(d.dirs, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// normal drops what does not change the file: spaces and empty entries.
func (d startupDraft) normal() startupDraft {
	d.kubeconfig, d.namespace = strings.TrimSpace(d.kubeconfig), strings.TrimSpace(d.namespace)
	d.port, d.history = strings.TrimSpace(d.port), strings.TrimSpace(d.history)
	d.dirs = strings.Join(d.dirList(), ", ")
	return d
}

// apply writes the edits over file, leaving out what is at its default and
// keeping every field the dialog does not show.
func (d startupDraft) apply(file map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	d = d.normal()
	out := maps.Clone(file)
	if out == nil {
		out = map[string]json.RawMessage{}
	}
	put := func(key string, v any, def bool) error {
		if def {
			delete(out, key)
			return nil
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		out[key] = raw
		return nil
	}
	num := func(s, what string, most int) (int, error) {
		if s == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > most {
			return 0, errors.New(what)
		}
		return n, nil
	}
	port, err := num(d.port, "Port must be a number from 1 to 65535.", 65535)
	if err != nil {
		return nil, err
	}
	history, err := num(d.history, "History Limit must be a number above 0.", 1<<31-1)
	if err != nil {
		return nil, err
	}
	dirs := d.dirList()
	return out, errors.Join(
		put("kubeconfig", d.kubeconfig, d.kubeconfig == ""),
		put("kubeconfigDirs", dirs, len(dirs) == 0),
		put("namespace", d.namespace, d.namespace == ""),
		put("port", port, port == 0),
		put("restoreLastDesktopContext", false, d.reopen),
		put("timelineStorage", d.storage, d.storage == "memory"),
		put("historyLimit", history, history == 0),
		put("mcp", false, d.mcp),
		put("mcpReadOnly", true, !d.mcpReadOnly),
	)
}

// openSettings opens the dialog on section, or moves the open one there.
func (a *App) openSettings(section string) {
	if d := a.settings; d != nil && d.open {
		d.show(a, section)
		return
	}
	a.settings = a.newSettings(section)
}

func (a *App) newSettings(section string) *settingsDialog {
	d := &settingsDialog{open: true, context: a.context, whoNS: "default", forms: map[config.Integration]*connForm{}}
	d.ai = a.aiChoice()
	d.aiSaved = d.ai
	a.settings = d
	d.loadConfig(a)
	d.loadConnections(a)
	load(a, &d.caps, a.client.SettingsCaps)
	load(a, &d.cluster, a.client.ClusterInfo)
	load(a, &d.me, a.client.AuthMe)
	load(a, &d.usage, a.client.UsageData)
	load(a, &d.ooState, a.client.OpenObserve)
	d.loadMetrics(a, false)
	d.loadCost(a)
	a.loadAIAgents(false)
	if a.substrateInstalled() {
		d.loadSubstrate(a)
	} else {
		// A connection saved before Substrate went away can still be removed.
		load(a, &d.subConn, a.client.SubstrateConnection)
	}
	d.show(a, section)
	return d
}

func (d *settingsDialog) show(a *App, section string) {
	if d.section == section {
		return
	}
	d.section = section
	d.saveMsg, d.confirmClose = "", false
	switch section {
	case settingsPerms:
		if !d.whoPicked && len(a.namespaces) > 0 && !slices.Contains(a.namespaces, d.whoNS) {
			d.whoNS = a.namespaces[0]
		}
		d.loadWhoami(a)
		load(a, &d.restricted, a.client.RestrictedKinds)
	case settingsPrivacy:
		load(a, &d.usage, a.client.UsageData)
	}
}

func (d *settingsDialog) loadWhoami(a *App) {
	ns := d.whoNS
	load(a, &d.who, func(ctx context.Context) (whoami, error) { return a.client.Whoami(ctx, ns) })
}

func (d *settingsDialog) loadConfig(a *App) {
	a.settingsRead(d, &d.cfg.loading, func(ctx context.Context) func() {
		cfg, err := a.client.Config(ctx)
		return func() {
			d.cfg.err = err
			if err != nil {
				return
			}
			d.cfg.data, d.cfg.ok = cfg, true
			d.saved = startupDraftOf(cfg.fileParsed)
			if !d.carried {
				d.draft = d.saved
			}
			d.carried = false
		}
	})
}

// settingsRead runs read off the UI thread, then what it returns on it.
func (a *App) settingsRead(d *settingsDialog, busy *bool, read func(context.Context) func()) {
	if busy != nil {
		*busy = true
	}
	go func() {
		done := read(context.Background())
		a.post(func() {
			if busy != nil {
				*busy = false
			}
			done()
		})
	}()
}

func (d *settingsDialog) loadConnections(a *App) {
	d.conns.gen++
	gen := d.conns.gen
	a.settingsRead(d, &d.conns.loading, func(ctx context.Context) func() {
		ans, err := a.client.IntegrationConnections(ctx)
		return func() {
			if gen != d.conns.gen {
				return
			}
			d.conns.err = err
			if err == nil {
				d.receive(ans)
			}
		}
	})
}

// receive takes the newest saved connections. A form with edits keeps the
// profile its draft started from, so a save is checked against that one.
func (d *settingsDialog) receive(ans connectionsAnswer) {
	d.conns.gen++
	d.conns.data, d.conns.ok, d.conns.err = ans, true, nil
	for _, kind := range []config.Integration{config.IntegrationMetrics, config.IntegrationCost} {
		p, ok := ans.Profiles[kind]
		if !ok {
			continue
		}
		f := d.forms[kind]
		if f == nil {
			f = &connForm{kind: kind}
			d.forms[kind] = f
			f.reset(p)
		} else if f.task == "" && !f.dirty() && !f.busy {
			f.reset(p)
		}
	}
}

func (d *settingsDialog) loadMetrics(a *App, check bool) {
	load(a, &d.prom, func(ctx context.Context) (metricsStatus, error) { return a.client.MetricsStatus(ctx, check) })
}

func (d *settingsDialog) loadCost(a *App) {
	load(a, &d.cost, func(ctx context.Context) (opencost.CostSummary, error) { return a.client.CostSummary(ctx, nil) })
}

func (d *settingsDialog) loadSubstrate(a *App) {
	load(a, &d.subStatus, a.client.SubstrateStatus)
	load(a, &d.subConn, a.client.SubstrateConnection)
}

// integrationChanged reloads what a saved connection changed, here and on the
// page behind the dialog.
func (d *settingsDialog) integrationChanged(a *App) {
	d.loadMetrics(a, false)
	d.loadCost(a)
	if a.page == pageCost || a.page == pageGPUs || a.page == pageHome {
		a.loadPage()
	}
}

// poll re-reads a status that is still settling: a metrics discovery, or the
// first read of Substrate's API.
func (d *settingsDialog) poll(a *App) {
	discovering := d.prom.ok && d.prom.data.Discovering && !d.prom.loading
	connecting := d.subStatus.ok && d.subStatus.data.APITier.State == "connecting" && !d.subStatus.loading
	if d.polling || (!discovering && !connecting) {
		return
	}
	d.polling = true
	go func() {
		time.Sleep(2 * time.Second)
		a.post(func() {
			d.polling = false
			if a.settings != d || !d.open {
				return
			}
			if discovering {
				d.loadMetrics(a, false)
			}
			if connecting {
				load(a, &d.subStatus, a.client.SubstrateStatus)
			}
		})
	}()
}

// checkRelay asks Radar, once per opening, to query an OpenObserve backend it
// reads metrics from: one that went down meanwhile otherwise reads connected.
func (d *settingsDialog) checkRelay(a *App) {
	if d.relayAsked || !d.prom.ok || d.prom.loading {
		return
	}
	if s := d.prom.data.Source; s != nil && s.Kind == "openobserve" && (s.MatchedBy != "" || s.Unavailable) {
		d.relayAsked = true
		d.loadMetrics(a, true)
	}
}

func (d *settingsDialog) startDirty() bool {
	return d.cfg.ok && d.draft.normal() != d.saved.normal()
}

func (d *settingsDialog) sectionDirty(section string) bool {
	formDirty := func(k config.Integration) bool { f := d.forms[k]; return f != nil && f.dirty() }
	a, b := d.draft.normal(), d.saved.normal()
	switch section {
	case settingsMetrics:
		return formDirty(config.IntegrationMetrics) || (d.oo != nil && d.oo.dirty())
	case settingsCost:
		return formDirty(config.IntegrationCost)
	case settingsSubstrate:
		return d.sub != nil && d.sub.dirty()
	case settingsAI:
		return d.ai != d.aiSaved
	case settingsConnection:
		return d.cfg.ok && (a.kubeconfig != b.kubeconfig || a.dirs != b.dirs || a.namespace != b.namespace || a.port != b.port || a.reopen != b.reopen)
	case settingsAdvanced:
		return d.cfg.ok && (a.mcp != b.mcp || a.mcpReadOnly != b.mcpReadOnly || a.storage != b.storage || a.history != b.history)
	}
	return false
}

// pendingForms are the sections whose drafts save through their own form.
func (d *settingsDialog) pendingForms() []string {
	var out []string
	for _, s := range []string{settingsMetrics, settingsCost, settingsSubstrate, settingsAI} {
		if d.sectionDirty(s) {
			out = append(out, s)
		}
	}
	return out
}

// clusterDraft is whether a draft belongs to the cluster it was opened on.
func (d *settingsDialog) clusterDraft() bool {
	return d.sectionDirty(settingsMetrics) || d.sectionDirty(settingsCost) || d.sectionDirty(settingsSubstrate)
}

func (d *settingsDialog) busy() bool {
	if d.saving || d.currencyBusy || d.releasing {
		return true
	}
	for _, f := range d.forms {
		if f.busy {
			return true
		}
	}
	return (d.oo != nil && d.oo.busy) || (d.sub != nil && d.sub.busy)
}

// followContext moves the dialog to the cluster the window shows now, unless
// a connection draft would be lost with it.
func (d *settingsDialog) followContext(a *App) {
	if a.switching() || d.context == a.context {
		return
	}
	if d.context == "" {
		d.context = a.context
		return
	}
	if d.busy() {
		return
	}
	if d.clusterDraft() {
		d.moved = true
		return
	}
	d.reloadForCluster(a)
}

// reloadForCluster starts over on the window's cluster. Edits that belong to
// no cluster, startup settings and AI preferences, come along.
func (d *settingsDialog) reloadForCluster(a *App) {
	next := a.newSettings(d.section)
	if d.startDirty() {
		next.draft, next.carried = d.draft, true
	}
	next.ai = d.ai
}

func (d *settingsDialog) requestClose() {
	switch {
	case d.busy():
	case d.startDirty() || len(d.pendingForms()) > 0:
		d.confirmClose = true
	default:
		d.open = false
	}
}

func (d *settingsDialog) discardAll() {
	d.draft = d.saved
	d.saveErr, d.saveMsg = "", ""
	for _, f := range d.forms {
		f.discard()
	}
	if d.oo != nil {
		d.oo.discard()
	}
	if d.sub != nil {
		d.sub.discard()
	}
	d.ai, d.aiErr = d.aiSaved, ""
}

// saveStartup saves the startup settings, then closes the dialog when asked.
func (a *App) saveStartup(d *settingsDialog, thenClose bool) {
	if d.saving || d.currencyBusy || !d.cfg.ok {
		return
	}
	d.saveErr, d.saveMsg = "", ""
	file, err := d.draft.apply(d.cfg.data.file)
	if err != nil {
		d.saveErr = err.Error()
		return
	}
	sent := d.draft.normal()
	d.saving = true
	go func() {
		_, err := a.client.PutConfig(context.Background(), file)
		a.post(func() {
			d.saving = false
			if err != nil {
				log.Printf("[nativeui] Failed to save the startup settings: %v", err)
				d.saveErr, d.confirmClose = err.Error(), false
				return
			}
			d.cfg.data.file = file
			d.saved, d.draft = sent, sent
			if n, _ := strconv.Atoi(sent.port); n != a.PinnedPort {
				a.PinnedPort = n
			}
			d.saveMsg = "Saved. Restart Radar to apply."
			if thenClose {
				d.open = false
				a.notice = d.saveMsg
			}
		})
	}()
}

// saveCurrency saves the display currency by itself, over the file as last
// saved, so unsaved startup edits are not saved with it.
func (a *App) saveCurrency(d *settingsDialog, code string) {
	if d.currencyBusy || d.saving || !d.cfg.ok {
		return
	}
	file := maps.Clone(d.cfg.data.file)
	if file == nil {
		file = map[string]json.RawMessage{}
	}
	delete(file, "opencostCurrency")
	if code != "" {
		raw, err := json.Marshal(code)
		if err != nil {
			d.currencyErr = err.Error()
			return
		}
		file["opencostCurrency"] = raw
	}
	d.currencyBusy, d.currencyOK, d.currencyErr = true, false, ""
	go func() {
		_, err := a.client.PutConfig(context.Background(), file)
		a.post(func() {
			d.currencyBusy = false
			if err != nil {
				log.Printf("[nativeui] Failed to save the display currency: %v", err)
				d.currencyErr = err.Error()
				return
			}
			d.currencyOK = true
			d.cfg.data.file, d.cfg.data.fileParsed.OpenCostCurrency = file, code
			d.integrationChanged(a)
		})
	}()
}

func (a *App) setUsageData(d *settingsDialog, on bool) {
	if d.usageBusy {
		return
	}
	d.usageBusy, d.usageErr = true, ""
	go func() {
		st, err := a.client.SetUsageData(context.Background(), on)
		a.post(func() {
			d.usageBusy = false
			if err != nil {
				log.Printf("[nativeui] Failed to change usage stats: %v", err)
				d.usageErr = err.Error()
				return
			}
			d.usage.gen++
			d.usage.data, d.usage.ok, d.usage.loading, d.usage.err = st, true, false, nil
			a.setUsageStatus(st)
		})
	}()
}

func (a *App) dismissSettingsNotice(d *settingsDialog) {
	d.noticeBusy, d.noticeErr = true, ""
	go func() {
		err := a.client.DismissPreviousNotice(context.Background())
		a.post(func() {
			d.noticeBusy = false
			if err != nil {
				d.noticeErr = err.Error()
				return
			}
			for _, p := range d.conns.data.Profiles {
				if p.Legacy != nil {
					p.Legacy.NoticeDismissed = true
				}
			}
		})
	}()
}

// AIChoice is how investigations run: the agent, its execution profile, and
// the model and effort it is asked for, "" for the agent's own.
type AIChoice struct {
	Agent   string `json:"agent"`
	Profile string `json:"profile"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
}

func (a *App) aiChoice() AIChoice {
	return AIChoice{Agent: a.ai.agent, Profile: a.ai.profile, Model: a.ai.model, Effort: a.ai.effort}
}

// SetAIChoice uses c for the investigations started from now on.
func (a *App) SetAIChoice(c AIChoice) {
	a.ai.agent, a.ai.profile, a.ai.model, a.ai.effort = c.Agent, c.Profile, c.Model, c.Effort
}

// keepAIChoice remembers the choice for the next start of the app.
func (a *App) keepAIChoice() error {
	if a.SaveAIChoice == nil {
		return nil
	}
	err := a.SaveAIChoice(a.aiChoice())
	if err != nil {
		log.Printf("[nativeui] Failed to save the AI preferences: %v", err)
	}
	return err
}
