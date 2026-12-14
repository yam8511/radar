package desktopcfg

import (
	"flag"
	"io"
	"strings"
	"testing"

	"github.com/skyhook-io/radar/internal/config"
)

func resolve(t *testing.T, file config.Config, args ...string) (Resolved, error) {
	t.Helper()
	for _, k := range []string{"RADAR_MCP_READ_ONLY", "RADAR_PPROF", "RADAR_HUB_URL", "RADAR_HUB_APP_URL", "RADAR_TIMELINE_POSTGRES_DSN"} {
		t.Setenv(k, "")
	}
	fs := flag.NewFlagSet("radar-desktop", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f := Register(fs, file)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return f.Resolve("test", nil)
}

func TestTheSettingsFileGivesTheDefaults(t *testing.T) {
	yes := true
	r, err := resolve(t, config.Config{
		TimelineStorage:        "sqlite",
		HistoryLimit:           500,
		PrometheusURL:          "http://prom:9090",
		DisableAutoPortForward: true,
		MCPReadOnly:            &yes,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Config
	if c.TimelineStorage != "sqlite" || c.HistoryLimit != 500 || c.PrometheusURL != "http://prom:9090" ||
		!c.DisableAutoPortForward || !c.MCPEnabled || !c.MCPReadOnly {
		t.Errorf("config %+v", c)
	}
	if c.PrometheusURLFlag {
		t.Error("a saved Prometheus URL is reported as a flag")
	}
	if c.ListenAddress != "127.0.0.1" || c.Version != "test" {
		t.Errorf("listen %q version %q", c.ListenAddress, c.Version)
	}
}

func TestFlagsOverrideTheSettingsFile(t *testing.T) {
	r, err := resolve(t, config.Config{TimelineStorage: "sqlite", PrometheusURL: "http://saved"},
		"--timeline-storage=memory", "--prometheus-url=http://flag", "--disable-exec", "--disable-helm-write",
		"--namespaces=a,b", "--no-mcp")
	if err != nil {
		t.Fatal(err)
	}
	c := r.Config
	if c.TimelineStorage != "memory" || c.PrometheusURL != "http://flag" || !c.PrometheusURLFlag ||
		!c.DisableExec || !c.DisableHelmWrite || c.MCPEnabled {
		t.Errorf("config %+v", c)
	}
	if strings.Join(c.Namespaces, ",") != "a,b" || !r.NamespacesFromFlag {
		t.Errorf("namespaces %q from flag %v", c.Namespaces, r.NamespacesFromFlag)
	}
}

func TestBadValuesAreRefused(t *testing.T) {
	for _, args := range [][]string{
		{"--timeline-max-size=lots"},
		{"--opencost-currency=dollars"},
	} {
		if _, err := resolve(t, config.Config{}, args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestPathsGoThroughTheResolver(t *testing.T) {
	fs := flag.NewFlagSet("radar-desktop", flag.ContinueOnError)
	f := Register(fs, config.Config{AIHistoryDBPath: "ai.db"})
	if err := fs.Parse([]string{"--kubeconfig=kc", "--timeline-db=tl.db"}); err != nil {
		t.Fatal(err)
	}
	r, err := f.Resolve("test", func(p string) string {
		if p == "" {
			return ""
		}
		return "/launch/" + p
	})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Config
	if c.Kubeconfig != "/launch/kc" || c.TimelineDBPath != "/launch/tl.db" || c.AIHistoryDBPath != "/launch/ai.db" {
		t.Errorf("kubeconfig %q timeline %q ai %q", c.Kubeconfig, c.TimelineDBPath, c.AIHistoryDBPath)
	}
}
