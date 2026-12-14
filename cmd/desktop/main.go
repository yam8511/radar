package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	goruntime "runtime"
	"strconv"

	"github.com/skyhook-io/radar/internal/app"
	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/desktopcfg"
	"github.com/skyhook-io/radar/internal/desktopenv"
	"github.com/skyhook-io/radar/internal/k8s"
	"github.com/skyhook-io/radar/internal/loginenv"
	"github.com/skyhook-io/radar/internal/updater"
	versionpkg "github.com/skyhook-io/radar/internal/version"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	_ "k8s.io/client-go/plugin/pkg/client/auth"
	"k8s.io/klog/v2"
)

var (
	version = "dev"
)

// linuxGPUPolicy is declared once so the value the webview is configured with
// and the value diagnostics reports can never drift apart.
const linuxGPUPolicy = linux.WebviewGpuPolicyOnDemand

func gpuPolicyName(p linux.WebviewGpuPolicy) string {
	switch p {
	case linux.WebviewGpuPolicyAlways:
		return "always"
	case linux.WebviewGpuPolicyOnDemand:
		return "on-demand"
	case linux.WebviewGpuPolicyNever:
		return "never"
	default:
		return "unknown"
	}
}

func main() {
	// Load persistent config (~/.radar/config.json) for flag defaults.
	fileCfg, err := config.LoadForStartup()
	if err != nil {
		log.Fatal(err)
	}

	// Flag defaults come from the config file, falling back to built-in values.
	flags := desktopcfg.Register(flag.CommandLine, fileCfg)
	showVersion := flag.Bool("version", false, "Show version and exit")
	flag.Parse()
	flags.ApplyVersionCheck()

	if *showVersion {
		fmt.Printf("radar-desktop %s\n", version)
		os.Exit(0)
	}

	if handOffToRunningInstance() {
		return
	}

	// Suppress verbose client-go logs
	klog.InitFlags(nil)
	_ = flag.Set("v", "0")
	_ = flag.Set("logtostderr", "false")
	_ = flag.Set("alsologtostderr", "false")
	klog.SetOutput(os.Stderr)

	log.Printf("Radar Desktop %s starting...", version)

	// Log Linux desktop environment (session type, render overrides) so bug
	// reports for startup failures include the diagnostic context by default.
	// No-op on macOS/Windows.
	logBootEnv()

	// Default WebKit on Linux to shared-memory buffers — DMABUF buffers
	// produce blank windows on Wayland+KDE/NVIDIA. Must run before Wails
	// initializes WebKit.
	applyWebKitDefaults()

	// GUI apps (macOS .app, Linux .desktop) get a minimal PATH that
	// doesn't include user-installed tools like gke-gcloud-auth-plugin,
	// gcloud, aws CLI, etc. Enrich PATH from the user's login shell.
	loginenv.Enrich()

	// On Linux, detect system dark mode via xdg-desktop-portal D-Bus and
	// set GTK_THEME so WebKitGTK's prefers-color-scheme media query works.
	applySystemTheme()

	// Inside the AppImage the process runs in the image's library directory
	// (see scripts/build-appimage.sh). Relative paths in the environment are
	// resolved against the folder it was launched from, then processes Radar
	// starts get the environment it was launched with.
	desktopenv.ResolveLaunchEnv()
	separateChildEnv()

	resolved, err := flags.Resolve(version, desktopenv.ResolveLaunchPath)
	if err != nil {
		log.Printf("ERROR: %v", err)
		os.Exit(1)
	}

	// A configured port is honored as-is. Otherwise reuse the last launch's
	// port, so the webview keeps its origin and storage.
	desktopPort := fileCfg.PortOr(0)
	desktopPortRemembered := desktopPort == 0
	if desktopPortRemembered {
		desktopPort = lastDesktopPort(desktopPortPath())
	}

	cfg := resolved.Config
	cfg.Port = desktopPort
	cfg.PortFallback = desktopPortRemembered

	if !cfg.RestoreLastDesktopContext {
		app.ForgetLastContext()
	}

	app.SetGlobals(cfg)
	versionpkg.SetDesktop(true)
	// Someone is at the window to click Retry, so stop re-running a failing
	// sign-in plugin (which may open a browser tab each time) after a few tries.
	k8s.SetAutomaticRetryLimit(3)
	// Installs the in-app updater can't replace (AppImage, .deb/.rpm, a folder
	// Radar can't write to) get no updater (below) and no cleanup of an .old
	// file Radar didn't make; the UI says how to update instead.
	updateMode := updater.DetectMode()
	versionpkg.SetManualUpdate(string(updateMode))
	desktopenv.SetGPUPolicy(gpuPolicyName(linuxGPUPolicy))

	if updateMode == updater.ModeInPlace {
		updater.CleanupOldUpdate()
	}

	// The CLI's --max-scope-candidates, applied the same way the CLI applies it.
	k8s.EnableReachabilityChecks()
	k8s.ConfigureDeadlines(k8s.DeadlineOptions{MaxScopeCandidates: fileCfg.MaxScopeCandidates})

	// Initialize K8s client — if this fails (e.g., no kubeconfig found, or more
	// namespaces than Radar checks), still start the UI so the user sees the
	// error instead of a silent exit.
	app.LoadCustomRelations()

	k8sInitErr := app.InitializeK8s(cfg)
	k8sInitErr = desktopcfg.WithNamespaceCountCheck(k8sInitErr, cfg.Namespaces)
	if k8sInitErr != nil {
		log.Printf("K8s init failed (will show in UI): %v", k8sInitErr)
		status, blockConnect := desktopcfg.InitFailureStatus(k8sInitErr, k8s.GetContextName(), resolved.NamespacesFromFlag, config.Path())
		if blockConnect {
			k8s.BlockClusterAccess(errors.New(status.Error))
		}
		k8s.SetConnectionStatus(status)
	}

	timelineStoreCfg, err := app.BuildTimelineStoreConfig(cfg)
	if err != nil {
		log.Fatalf("Invalid timeline configuration: %v", err)
	}
	cfg = app.RegisterCallbacks(cfg, timelineStoreCfg)

	// Create server and attach desktop updater
	srv := app.CreateServer(cfg)
	app.WatchCustomRelations(srv)
	if updateMode == updater.ModeInPlace {
		srv.SetUpdater(updater.New())
	}

	// Start server and wait until it's accepting connections
	ready := make(chan struct{})
	go func() {
		if err := srv.StartWithReady(ready); err != nil {
			log.Printf("Server error: %v", err)
			os.Exit(1)
		}
	}()
	<-ready

	// Write port file so MCP clients can discover the running server
	app.WriteMCPPortFile(srv.ActualAddr(), srv.BasePath())

	// Initialize cluster in background (browser will see progress via SSE)
	if k8sInitErr == nil {
		go app.InitializeCluster()
	}

	// Track opens and maybe prompt to star (non-blocking)
	app.MaybePromptGitHubStar()

	windowTitle := formatWindowTitle(k8s.GetContextName())

	desktopApp := NewDesktopApp(srv, timelineStoreCfg)
	if desktopPortRemembered {
		desktopApp.onWindowReady = func() {
			go rememberDesktopPort(desktopPortPath(), desktopPort, srv.ActualPort(), portOwner, loopbackPortBindable)
		}
	}
	// macOS only. Wails maps this to `[NSApp hide:]`, which leaves the dock icon
	// in place, so a dock click or Cmd+Tab brings the window back. The other
	// platforms have no such affordance: GTK hides the window on delete-event and
	// Windows drops the taskbar entry, and Wails v2 ships no tray icon, so a
	// hidden window there is only recoverable by killing the process.
	hideOnClose := goruntime.GOOS == "darwin"

	desktopApp.setMenu(createMenu(desktopApp, version, goruntime.GOOS))
	// The page drives the frameless window's title bar through the Wails
	// runtime, so it must be allowed to talk to it (titlebar.go).
	bindingsOrigins := ""
	if customTitleBar {
		bindingsOrigins = "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(srv.ActualPort()))
	}

	// Run Wails application
	err = wails.Run(&options.App{
		Title:            windowTitle,
		Width:            1440,
		Height:           900,
		MinWidth:         800,
		MinHeight:        600,
		MaxWidth:         7680,
		MaxHeight:        4320,
		WindowStartState: options.Maximised,

		// Closing the window leaves the server running. Quit is explicit
		// (Cmd+Q / File → Quit).
		HideWindowOnClose: hideOnClose,

		AssetServer: &assetserver.Options{
			// The address actually bound, not "localhost", which may resolve to
			// [::1] where another service can hold the same port.
			Handler: NewRedirectHandler(net.JoinHostPort("127.0.0.1", strconv.Itoa(srv.ActualPort())), cfg.Namespace, cfg.Namespaces),
		},

		Menu:                   desktopApp.menu,
		Frameless:              customTitleBar,
		BindingsAllowedOrigins: bindingsOrigins,

		BackgroundColour: options.NewRGBA(10, 10, 15, 255),

		OnStartup:     desktopApp.startup,
		OnDomReady:    desktopApp.domReady,
		OnBeforeClose: desktopApp.beforeClose,
		OnShutdown:    desktopApp.shutdown,

		Bind: []any{
			desktopApp,
		},

		Mac: &mac.Options{
			TitleBar: mac.TitleBarDefault(),
			About: &mac.AboutInfo{
				Title:   "Radar",
				Message: aboutText(version),
			},
		},

		Linux: &linux.Options{
			ProgramName:      "radar",
			WebviewGpuPolicy: linuxGPUPolicy,
		},
	})

	if err != nil {
		log.Fatalf("Wails error: %v", err)
	}
}
