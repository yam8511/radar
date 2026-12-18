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
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/egoist/mygo/plugins/updater"
	updaternative "github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/app"
	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/desktopcfg"
	"github.com/skyhook-io/radar/internal/k8s"
	"github.com/skyhook-io/radar/internal/loginenv"
	"github.com/skyhook-io/radar/internal/nativeui"
	versionpkg "github.com/skyhook-io/radar/internal/version"

	_ "k8s.io/client-go/plugin/pkg/client/auth"
	"k8s.io/klog/v2"
)

var version = "dev"

const (
	aiChoiceKey = "aiInvestigations"
	recentsKey  = "recentResources"
	copyKey     = "terminalCopyOnSelect"
	railKey     = "navRailCollapsed"
	nudgesKey   = "notices"
	pinsKey     = "timelinePinnedRows"
	vulnColsKey = "vulnerabilityColumns"
	listsKey    = "resourceLists"
)

func main() {
	fileCfg, err := config.LoadForStartup()
	if err != nil {
		log.Fatal(err)
	}
	flags := desktopcfg.Register(flag.CommandLine, fileCfg)
	showVersion := flag.Bool("version", false, "Show version and exit")
	flag.Parse()
	flags.ApplyVersionCheck()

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
	mygo.Use(updaternative.New(updater.Options{DisableAutomaticChecks: versionpkg.IsDisabled()}))

	// Before kubeconfig loads: launched from Finder, the Dock or a desktop entry,
	// the app lacks the shell's PATH, so exec auth plugins (gke-gcloud-auth-plugin,
	// aws) and agent CLIs would not be found.
	loginenv.Enrich()

	klog.InitFlags(nil)
	_ = flag.Set("v", "0")
	_ = flag.Set("logtostderr", "false")
	klog.SetOutput(os.Stderr)

	resolved, err := flags.Resolve(version, nil)
	if err != nil {
		log.Fatal(err)
	}
	// A port saved from the MCP dialog keeps the MCP address stable. Taken, it
	// is only a preference: the window reads the server in-process.
	cfg := resolved.Config
	cfg.Port = fileCfg.PortOr(0)
	cfg.PortFallback = true
	if !cfg.RestoreLastDesktopContext {
		app.ForgetLastContext()
	}
	app.SetGlobals(cfg)
	versionpkg.SetDesktop(true)
	k8s.SetAutomaticRetryLimit(3)
	k8s.EnableReachabilityChecks()
	k8s.ConfigureDeadlines(k8s.DeadlineOptions{MaxScopeCandidates: fileCfg.MaxScopeCandidates})
	app.LoadCustomRelations()

	// A failed start still opens the window, which shows the error.
	k8sInitErr := desktopcfg.WithNamespaceCountCheck(app.InitializeK8s(cfg), cfg.Namespaces)
	if k8sInitErr != nil {
		log.Printf("K8s init failed (will show in the window): %v", k8sInitErr)
		status, blockConnect := desktopcfg.InitFailureStatus(k8sInitErr, k8s.GetContextName(), resolved.NamespacesFromFlag, config.Path())
		if blockConnect {
			k8s.BlockClusterAccess(errors.New(status.Error))
		}
		k8s.SetConnectionStatus(status)
	}

	timelineCfg, err := app.BuildTimelineStoreConfig(cfg)
	if err != nil {
		log.Fatalf("Invalid timeline configuration: %v", err)
	}
	cfg = app.RegisterCallbacks(cfg, timelineCfg)
	srv := app.CreateServer(cfg)
	app.WatchCustomRelations(srv)
	srv.SetSaveFileStreamFunc(saveStream)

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
	state.CheckForUpdates = updater.CheckForUpdates
	state.Platform = platformLabel(runtime.GOOS, runtime.GOARCH)
	state.PinnedPort = fileCfg.PortOr(0)
	state.PinPort = func(port int) error {
		_, err := config.Update(func(c *config.Config) { c.Port = port })
		return err
	}
	var choice nativeui.AIChoice
	if preferences.Get(aiChoiceKey, &choice) {
		state.SetAIChoice(choice)
	}
	state.SaveAIChoice = func(c nativeui.AIChoice) error { return preferences.Set(aiChoiceKey, c) }
	var recents map[string][]nativeui.RecentResource
	if preferences.Get(recentsKey, &recents) {
		state.SetRecents(recents)
	}
	state.SaveRecents = func(r map[string][]nativeui.RecentResource) error { return preferences.Set(recentsKey, r) }
	var copyOnSelect bool
	if preferences.Get(copyKey, &copyOnSelect) {
		state.SetCopyOnSelect(copyOnSelect)
	}
	state.SaveCopyOnSelect = func(on bool) error { return preferences.Set(copyKey, on) }
	var railCollapsed bool
	if preferences.Get(railKey, &railCollapsed) {
		state.SetRailCollapsed(railCollapsed)
	}
	state.SaveRailCollapsed = func(on bool) error { return preferences.Set(railKey, on) }
	var notices nativeui.NudgeState
	if preferences.Get(nudgesKey, &notices) {
		state.SetNudgeState(notices)
	}
	state.SaveNudgeState = func(s nativeui.NudgeState) error { return preferences.Set(nudgesKey, s) }
	var pins []nativeui.PinnedLane
	if preferences.Get(pinsKey, &pins) {
		state.SetPinnedLanes(pins)
	}
	state.SavePinnedLanes = func(pins []nativeui.PinnedLane) error { return preferences.Set(pinsKey, pins) }
	var vulnColumns []string
	if preferences.Get(vulnColsKey, &vulnColumns) {
		state.SetVulnColumns(vulnColumns)
	}
	state.SaveVulnColumns = func(keys []string) error { return preferences.Set(vulnColsKey, keys) }
	var listPrefs map[string]nativeui.ListPrefs
	if preferences.Get(listsKey, &listPrefs) {
		state.SetListPrefs(listPrefs)
	}
	state.SaveListPrefs = func(p map[string]nativeui.ListPrefs) error { return preferences.Set(listsKey, p) }
	state.OpenText = openText
	state.SelfUpdateReady = func() bool { return updater.AvailableVersion() != "" }
	state.FetchURL = fetchURL
	state.PickFile = pickFile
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
		about:    func() { post(state.OpenAbout) },
		settings: func() { post(state.OpenSettings) },
		updates:  updater.MenuItem(),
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
		state.Shutdown(5 * time.Second)
		cancel()
		app.Shutdown(srv)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
