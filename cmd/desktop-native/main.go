// Command desktop-native is Radar Desktop with a native window drawn by MyGo
// instead of a webview. It starts the same in-process server as the Wails
// desktop (cmd/desktop), so MCP clients and the API behave the same, and the
// window reads that server's routes through its handler.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"runtime"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	updaternative "github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/app"
	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/k8s"
	"github.com/skyhook-io/radar/internal/loginenv"
	"github.com/skyhook-io/radar/internal/nativeui"
	versionpkg "github.com/skyhook-io/radar/internal/version"

	_ "k8s.io/client-go/plugin/pkg/client/auth"
	"k8s.io/klog/v2"
)

var version = "dev"

func main() {
	fileCfg, err := config.LoadForStartup()
	if err != nil {
		log.Fatal(err)
	}
	kubeconfig := flag.String("kubeconfig", fileCfg.Kubeconfig, "Path to primary kubeconfig file (default: ~/.kube/config)")
	kubeconfigDir := flag.String("kubeconfig-dir", fileCfg.KubeconfigDirsFlag(), "Comma-separated directories containing additional kubeconfig files")
	namespace := flag.String("namespace", fileCfg.Namespace, "Initial namespace filter (empty = all namespaces)")
	showVersion := flag.Bool("version", false, "Show version and exit")
	flag.Parse()

	// `make desktop-native` stamps version with -ldflags; `mygo build -version`
	// sets the app's version instead.
	if version == "dev" {
		if v := mygo.App.Version(); v != "" && v != "0.0.0" && v != "(devel)" {
			version = v
		}
	}

	if *showVersion {
		fmt.Printf("radar-desktop-native %s\n", version)
		return
	}

	// Before anything starts: a second Radar would load kubeconfig, serve on
	// another port and point MCP clients at itself.
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	// The same switch as the Wails desktop: no checks on its own, while Check
	// for Updates… still works. A build without update keys never checks, and
	// the update window says why.
	versionpkg.SetDisabled(fileCfg.NoVersionCheck)
	mygo.Use(updaternative.New(updater.Options{DisableAutomaticChecks: versionpkg.IsDisabled()}))

	// Before kubeconfig loads: launched from Finder, the Dock or a desktop entry,
	// the app lacks the shell's PATH, so exec auth plugins (gke-gcloud-auth-plugin,
	// aws) and agent CLIs would not be found.
	loginenv.Enrich()

	klog.InitFlags(nil)
	_ = flag.Set("v", "0")
	_ = flag.Set("logtostderr", "false")
	klog.SetOutput(os.Stderr)

	kubeconfigSet, kubeconfigDirSet, namespaceSet := false, false, false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "kubeconfig":
			kubeconfigSet = true
		case "kubeconfig-dir":
			kubeconfigDirSet = true
		case "namespace":
			namespaceSet = true
		}
	})
	resolvedKubeconfig, resolvedDirs := app.ResolveKubeconfigSelection(*kubeconfig, *kubeconfigDir, kubeconfigSet, kubeconfigDirSet)
	resolvedNamespace, resolvedNamespaces, err := app.ResolveNamespaceSelection(*namespace, "", namespaceSet, false)
	if err != nil {
		log.Fatal(err)
	}

	// A port saved from the MCP dialog keeps the MCP address stable. Taken, it
	// is only a preference: the window reads the server in-process.
	cfg := app.AppConfig{
		Kubeconfig:                resolvedKubeconfig,
		KubeconfigDirs:            resolvedDirs,
		RestoreLastDesktopContext: fileCfg.RestoreLastDesktopContextOr(true),
		Namespace:                 resolvedNamespace,
		Namespaces:                resolvedNamespaces,
		Port:                      fileCfg.PortOr(0),
		PortFallback:              true,
		ListenAddress:             "127.0.0.1",
		HistoryLimit:              fileCfg.HistoryLimitOr(10000),
		TimelineStorage:           "memory",
		Version:                   version,
		MCPEnabled:                true,
		AIHistory:                 fileCfg.AIHistoryOr(true),
		AIHistoryDBPath:           fileCfg.AIHistoryDBPath,
	}
	app.SetGlobals(cfg)
	versionpkg.SetDesktop(true)
	k8s.SetAutomaticRetryLimit(3)
	k8s.EnableReachabilityChecks()
	k8s.ConfigureDeadlines(k8s.DeadlineOptions{MaxScopeCandidates: fileCfg.MaxScopeCandidates})
	app.LoadCustomRelations()

	// A failed start still opens the window, which shows the error.
	k8sInitErr := app.InitializeK8s(cfg)
	if k8sInitErr != nil {
		log.Printf("K8s init failed (will show in the window): %v", k8sInitErr)
		k8s.SetConnectionStatus(k8s.ConnectionStatus{
			State:   k8s.StateDisconnected,
			Context: k8s.GetContextName(),
			Error:   k8sInitErr.Error(),
		})
	}

	timelineCfg, err := app.BuildTimelineStoreConfig(cfg)
	if err != nil {
		log.Fatalf("Invalid timeline configuration: %v", err)
	}
	cfg = app.RegisterCallbacks(cfg, timelineCfg)
	srv := app.CreateServer(cfg)

	ready := make(chan struct{})
	go func() {
		// Shutdown closes the listener, so a quit ends Serve with net.ErrClosed;
		// exiting on it would cut the rest of the shutdown short.
		if err := srv.StartWithReady(ready); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("Server error: %v", err)
			os.Exit(1)
		}
	}()
	<-ready
	app.WriteMCPPortFile(srv.ActualAddr(), srv.BasePath())
	if k8sInitErr == nil {
		go app.InitializeCluster()
	}

	ctx, cancel := context.WithCancel(context.Background())
	client := nativeui.NewClient(srv.Handler(), srv.ActualAddr())

	var win atomic.Pointer[mygo.Window]
	post := func(fn func()) {
		if w := win.Load(); w != nil {
			w.Update(fn)
		}
	}
	state := nativeui.New(client, version, post)
	state.OpenURL = mygo.Shell.OpenExternal
	state.PinnedPort = fileCfg.PortOr(0)
	state.PinPort = func(port int) error {
		_, err := config.Update(func(c *config.Config) { c.Port = port })
		return err
	}
	state.SaveText = func(name, text string) (string, error) {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{DefaultPath: name})
		if err != nil || path == "" {
			return "", err
		}
		return path, os.WriteFile(path, []byte(text), 0o600)
	}

	mygo.App.SetMenu(mygo.NewMenu(menuTemplate(runtime.GOOS, menuActions{
		refresh:  func() { post(state.Refresh) },
		showPage: func(id string) { post(func() { state.ShowPage(id) }) },
		open: func(url string) {
			if err := mygo.Shell.OpenExternal(url); err != nil {
				log.Printf("Failed to open %s: %v", url, err)
			}
		},
		about:   func() { mygo.App.ShowAboutPanel(aboutOptions(version)) },
		updates: updater.MenuItem(),
	})))
	mygo.App.OnSecondInstance(func([]string, string) {
		if w := win.Load(); w != nil {
			w.Restore()
			w.Focus()
		}
	})
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:     "Radar",
			Width:     1440,
			Height:    900,
			MinWidth:  960,
			MinHeight: 600,
			Content:   ui.View(state.View),
		})
		win.Store(w)
		w.OnClosed(func() { mygo.App.Quit() })
		state.Start(ctx)
	})
	mygo.App.OnQuit(func() {
		cancel()
		app.Shutdown(srv)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
