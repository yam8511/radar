// Package desktopcfg is the command line and settings of Radar's desktop apps:
// the flags both desktops take, with their defaults from ~/.radar/config.json,
// and the server configuration they make. The Wails desktop (cmd/desktop) and
// the native one (cmd/desktop-native) share it, so a setting works the same in
// either.
package desktopcfg

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/skyhook-io/radar/internal/app"
	"github.com/skyhook-io/radar/internal/cloud"
	"github.com/skyhook-io/radar/internal/config"
	versionpkg "github.com/skyhook-io/radar/internal/version"
)

// Flags are the desktop's flags, registered on a FlagSet.
type Flags struct {
	fs   *flag.FlagSet
	file config.Config

	kubeconfig             *string
	kubeconfigDir          *string
	namespace              *string
	namespaces             *string
	historyLimit           *int
	debugEvents            *bool
	fakeInCluster          *bool
	disableHelmWrite       *bool
	disableExec            *bool
	disableAutoPortForward *bool
	podShellDefault        *string
	timelineStorage        *string
	timelineDBPath         *string
	timelineRetention      *time.Duration
	timelineMaxSize        *string
	prometheusURL          *string
	openCostCurrency       *string
	mcp                    config.MCPFlags
	noVersionCheck         *bool
}

// Register adds the desktop's flags to fs, their defaults read from file.
func Register(fs *flag.FlagSet, file config.Config) *Flags {
	return &Flags{
		fs:                     fs,
		file:                   file,
		kubeconfig:             fs.String("kubeconfig", file.Kubeconfig, "Path to primary kubeconfig file (default: ~/.kube/config)"),
		kubeconfigDir:          fs.String("kubeconfig-dir", file.KubeconfigDirsFlag(), "Comma-separated directories containing additional kubeconfig files"),
		namespace:              fs.String("namespace", file.Namespace, "Initial namespace filter (empty = all namespaces)"),
		namespaces:             fs.String("namespaces", file.NamespacesFlag(), "Initial namespace filters as a comma-separated list (e.g. ns1,ns2,ns3). Use this when you can list resources in specific namespaces but cannot list namespaces cluster-wide."),
		historyLimit:           fs.Int("history-limit", file.HistoryLimitOr(10000), "Maximum number of events to retain in timeline"),
		debugEvents:            fs.Bool("debug-events", false, "Enable verbose event debugging"),
		fakeInCluster:          fs.Bool("fake-in-cluster", false, "Simulate in-cluster mode for testing"),
		disableHelmWrite:       fs.Bool("disable-helm-write", false, "Disable Helm release writes, per-release source updates, values previews and manage_helm; also global repository/OCI changes without auth. Signed-in global source management and Cloud install/upgrade continue"),
		disableExec:            fs.Bool("disable-exec", false, "Disable pod exec: terminal, debug shells, pod file browsing, CloudNativePG sessions and MCP exec_pod"),
		disableAutoPortForward: fs.Bool("disable-auto-port-forward", file.DisableAutoPortForward, "Never open port-forwards on Radar's own initiative (metrics, traffic, cost, Argo CD and Agent Substrate); port-forwards you start still work"),
		podShellDefault:        fs.String("pod-shell-default", "", "Override the default pod exec shell command (runs as 'sh -c <value>'; empty = built-in bash -il → ash → sh cascade)"),
		timelineStorage:        fs.String("timeline-storage", file.TimelineStorageOr("memory"), "Timeline storage backend: memory, sqlite, or postgres"),
		timelineDBPath:         fs.String("timeline-db", file.TimelineDBPath, "Path to timeline database file (default: ~/.radar/timeline.db)"),
		timelineRetention:      fs.Duration("timeline-retention", file.TimelineRetentionOr(7*24*time.Hour), "How long to retain timeline events when --timeline-storage=sqlite or postgres (e.g. 168h, 720h). 0 disables age-based cleanup."),
		timelineMaxSize:        fs.String("timeline-max-size", file.TimelineMaxSizeOr("1Gi"), "Maximum SQLite timeline storage size before pruning oldest events (e.g. 800Mi, 8Gi). 0 disables size-based pruning."),
		prometheusURL:          fs.String("prometheus-url", file.PrometheusURL, "Manual Prometheus/VictoriaMetrics URL (skips auto-discovery)"),
		openCostCurrency:       fs.String("opencost-currency", file.OpenCostCurrency, "Override the ISO 4217 currency label for OpenCost values (empty: auto-detect, then USD)"),
		mcp:                    config.RegisterMCPFlags(fs, file),
		noVersionCheck:         fs.Bool("no-version-check", file.NoVersionCheck, "Disable automatic checks for newer Radar versions and releases; manual Desktop checks remain available (also enabled via RADAR_DISABLE_VERSION_CHECK=1)"),
	}
}

// ApplyVersionCheck turns automatic version checks off when the flag or the
// settings say so; call it right after parsing, before anything checks.
func (f *Flags) ApplyVersionCheck() {
	if *f.noVersionCheck {
		versionpkg.SetDisabled(true)
	}
}

// Resolved is the server configuration the flags and settings make, and
// what a startup failure needs to explain itself.
type Resolved struct {
	Config app.AppConfig
	// NamespacesFromFlag is whether --namespaces, not the settings file,
	// named the namespaces.
	NamespacesFromFlag bool
}

// Resolve makes the server configuration. resolvePath turns a path given
// on the command line or in the environment into the one to use (the
// AppImage resolves relative paths against the folder it was launched
// from); nil keeps paths as given. Port and PortFallback are left to the
// caller: each desktop chooses its port its own way.
func (f *Flags) Resolve(version string, resolvePath func(string) string) (Resolved, error) {
	if resolvePath == nil {
		resolvePath = func(p string) string { return p }
	}
	set := map[string]bool{}
	f.fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })

	mcpMode, err := f.mcp.Resolve()
	if err != nil {
		return Resolved{}, err
	}
	maxSize, err := config.ParseByteSize(*f.timelineMaxSize)
	if err != nil {
		return Resolved{}, fmt.Errorf("invalid --timeline-max-size %q: %w", *f.timelineMaxSize, err)
	}
	currency, err := config.NormalizeOpenCostCurrency(*f.openCostCurrency)
	if err != nil {
		return Resolved{}, fmt.Errorf("invalid --opencost-currency %q: %w", *f.openCostCurrency, err)
	}
	pprof, err := config.PprofOverrideFromEnv()
	if err != nil {
		return Resolved{}, err
	}
	namespace, namespaces, err := app.ResolveNamespaceSelection(*f.namespace, *f.namespaces, set["namespace"], set["namespaces"])
	if err != nil {
		return Resolved{}, err
	}
	kubeconfig, kubeconfigDirs := app.ResolveKubeconfigSelection(*f.kubeconfig, *f.kubeconfigDir, set["kubeconfig"], set["kubeconfig-dir"])
	kubeconfig = resolvePath(kubeconfig)
	for i, dir := range kubeconfigDirs {
		kubeconfigDirs[i] = resolvePath(dir)
	}
	// The device flow and consent page must identify this build and target
	// the same control plane the CLI would: Desktop starts the same server.
	cloud.Version = version
	hubAPIURL, hubAppURL, err := cloud.ResolveHubOriginsFromEnv()
	if err != nil {
		return Resolved{}, err
	}

	file := f.file
	return Resolved{
		NamespacesFromFlag: set["namespaces"],
		Config: app.AppConfig{
			Kubeconfig:                kubeconfig,
			KubeconfigDirs:            kubeconfigDirs,
			RestoreLastDesktopContext: file.RestoreLastDesktopContextOr(true),
			Namespace:                 namespace,
			Namespaces:                namespaces,
			ListenAddress:             "127.0.0.1",
			EnablePprof:               pprof,
			HistoryLimit:              *f.historyLimit,
			DebugEvents:               *f.debugEvents,
			FakeInCluster:             *f.fakeInCluster,
			DisableHelmWrite:          *f.disableHelmWrite,
			DisableExec:               *f.disableExec,
			DisableAutoPortForward:    *f.disableAutoPortForward,
			PodShellDefault:           *f.podShellDefault,
			TimelineStorage:           *f.timelineStorage,
			TimelineDBPath:            resolvePath(*f.timelineDBPath),
			TimelinePostgresDSN:       os.Getenv("RADAR_TIMELINE_POSTGRES_DSN"),
			TimelineRetention:         *f.timelineRetention,
			TimelineMaxSizeBytes:      maxSize,
			PrometheusURL:             *f.prometheusURL,
			PrometheusURLFlag:         set["prometheus-url"],
			OpenCostCurrency:          currency,
			CostSource:                file.CostSource,
			KubecostURL:               file.KubecostURL,
			KubecostAPIKey:            file.KubecostAPIKey,
			KubecostAPIKeyContext:     file.KubecostAPIKeyContext,
			KubecostClusterID:         file.KubecostClusterID,
			KubecostClusterIDContext:  file.KubecostClusterIDContext,
			OpenCostFlagSet:           set["opencost-currency"],
			PrometheusHeaders:         file.PrometheusHeaders,
			PrometheusSavedURL:        file.PrometheusURL,
			PrometheusHeadersFromEnv:  file.PrometheusHeadersFromEnv,
			Version:                   version,
			HubAPIURL:                 hubAPIURL,
			HubAppURL:                 hubAppURL,
			MCPEnabled:                mcpMode.Enabled,
			MCPReadOnly:               mcpMode.ReadOnly,
			MCPExecTools:              f.mcp.ExecToolsEnabled(),
			MCPHTTPTools:              f.mcp.HTTPToolsEnabled(),
			AIHistory:                 file.AIHistoryOr(true),
			AIHistoryDBPath:           resolvePath(file.AIHistoryDBPath),
		},
	}, nil
}
