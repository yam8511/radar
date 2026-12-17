package nativeui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/desktopenv"
	"github.com/skyhook-io/radar/internal/errorlog"
	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/k8score"
	"github.com/skyhook-io/radar/pkg/perfstats"
)

// The Diagnostics dialog, the web UI's DiagnosticsOverlay: what Radar knows
// about itself, and a bug report made of it.

const (
	diagnosticsTimeout = 15 * time.Second
	newIssueURL        = "https://github.com/skyhook-io/radar/issues/new?labels=bug"
	// GitHub refuses a longer address.
	maxIssueURL = 8000
	// A topology payload above this makes the graph slow to draw.
	slowPayloadBytes = 5 << 20
)

type diagnosticsDialog struct {
	open bool
	snap loaded[*server.DiagnosticsSnapshot]

	copied   string // the button that says it just worked
	copiedAt time.Time
}

func (c *Client) Diagnostics(ctx context.Context) (*server.DiagnosticsSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, diagnosticsTimeout)
	defer cancel()
	var out server.DiagnosticsSnapshot
	err := c.do(ctx, http.MethodGet, "/diagnostics", nil, &out)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, errors.New("Radar did not return diagnostics within 15 seconds.")
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) openDiagnostics() {
	a.diag.open, a.diag.copied = true, ""
	a.loadDiagnostics()
}

func (a *App) loadDiagnostics() { load(a, &a.diag.snap, a.client.Diagnostics) }

// bugReportURL is a new GitHub issue with the report in it. A report too long
// for an address is returned to copy, and the issue opens blank.
func bugReportURL(s *server.DiagnosticsSnapshot) (link, toCopy string) {
	body := diagBugReport(s)
	link = newIssueURL + "&body=" + strings.ReplaceAll(url.QueryEscape(body), "+", "%20")
	if len(link) > maxIssueURL {
		return newIssueURL + "&template=bug_report.md", body
	}
	return link, ""
}

func diagJSON(s *server.DiagnosticsSnapshot) string {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(b)
}

type diagRow struct {
	label, value string
	warn         bool
}

type diagSection struct {
	title string
	warn  bool
	rows  []diagRow
	// The rows under a small heading of their own at the section's end.
	subtitle string
	sub      []diagRow
}

func (s *diagSection) row(label, value string, warn bool) {
	s.rows = append(s.rows, diagRow{label, value, warn})
}

func (s *diagSection) add(label, value string) { s.row(label, value, false) }

// addIf and flagIf leave out what is not known.
func (s *diagSection) addIf(label, value string) {
	if value != "" {
		s.row(label, value, false)
	}
}

func (s *diagSection) flagIf(label, value string) {
	if value != "" {
		s.row(label, value, true)
	}
}

func yesNo(v bool) string { return cond(v, "Yes", "No") }

func clockTime(t time.Time) string { return t.Local().Format("15:04:05") }

func clock(rfc3339 string) string {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return rfc3339
	}
	return clockTime(t)
}

func sumCounts(m map[string]int64) (n int64) {
	for _, v := range m {
		n += v
	}
	return n
}

// newestErrors are the last ten recorded, the newest first, with the heading
// they go under.
func newestErrors(s *server.DiagnosticsSnapshot) (title string, out []errorlog.ErrorEntry) {
	n := len(s.RecentErrors)
	title = fmt.Sprintf("Recent Errors (%d", n)
	if s.TotalErrorsRecorded > int64(n) {
		title += fmt.Sprintf(" of %d total", s.TotalErrorsRecorded)
	}
	out = slices.Clone(s.RecentErrors[max(0, n-10):])
	slices.Reverse(out)
	return title + ")", out
}

// diagSections are what the dialog lists, in the web UI's order.
func diagSections(s *server.DiagnosticsSnapshot) []diagSection {
	var out []diagSection
	section := func(title string, warn bool, fill func(*diagSection)) {
		sec := diagSection{title: title, warn: warn}
		fill(&sec)
		out = append(out, sec)
	}
	if len(s.RecentErrors) > 0 {
		title, entries := newestErrors(s)
		section(title, true, func(sec *diagSection) {
			for _, e := range entries {
				sec.row("["+e.Source+"] "+clockTime(e.Time), e.Message, e.Level == "error")
			}
		})
	}
	if c := s.Connection; c != nil {
		off := c.State != "connected"
		section("Connection", off, func(sec *diagSection) {
			sec.row("State", c.State, off)
			sec.add("Context", c.Context)
			sec.addIf("Cluster", c.ClusterName)
			sec.addIf("Progress", c.ProgressMessage)
			sec.flagIf("Error", c.Error)
			sec.flagIf("Error Type", c.ErrorType)
		})
	}
	if k := s.Kubeconfig; k != nil {
		section("Kubeconfig", len(k.ExecPluginsMissing) > 0 || k.KubeconfigEnvIgnored, func(sec *diagSection) {
			sec.add("Mode", orDefault(k.Mode, "(not initialized)"))
			sec.add("Files Loaded", strconv.Itoa(k.FileCount))
			if fromDirectories(k) {
				sec.add("Directory Files Loaded", strconv.Itoa(k.DirectoryFileCount))
			}
			sec.add("Contexts (after source resolution)", strconv.Itoa(k.ContextCount))
			sec.add("KUBECONFIG Captured From Shell", yesNo(k.EnrichedFromShell))
			sec.row("KUBECONFIG Ignored", kubeconfigIgnored(k), k.KubeconfigEnvIgnored)
			if k.CurrentContextUsesExec != nil {
				sec.add("Current Context Uses Exec", yesNo(*k.CurrentContextUsesExec))
			}
			sec.addIf("Exec Plugins on PATH", strings.Join(k.ExecPluginsPresent, ", "))
			sec.flagIf("Exec Plugins MISSING from PATH", strings.Join(k.ExecPluginsMissing, ", "))
		})
	}
	if c := s.Cluster; c != nil {
		section("Cluster", false, func(sec *diagSection) {
			if t, err := time.Parse(time.RFC3339, c.ObservedAt); err == nil {
				sec.add("Last observed", t.Local().Format("2006-01-02 15:04:05"))
			}
			sec.add("Platform", c.Platform)
			sec.add("Kubernetes", c.KubernetesVersion)
			sec.add("Nodes", strconv.Itoa(c.NodeCount))
			sec.add("Namespaces", strconv.Itoa(c.NamespaceCount))
			if c.InCluster {
				sec.add("In-Cluster", "Yes")
			}
		})
	}
	if c := s.Cache; c != nil {
		section("Cache", false, func(sec *diagSection) {
			sec.add("Total Resources", gpuNum(int64(c.TotalResources)))
			sec.add("Watched Kinds", strconv.Itoa(len(c.WatchedKinds)))
		})
	}
	if m := s.Metrics; m != nil {
		section("Metrics Collection", m.PodMetrics.ConsecutiveErrors > 0 || m.NodeMetrics.ConsecutiveErrors > 0, func(sec *diagSection) {
			source := func(label string, h k8score.MetricsSourceHealth) {
				status := "idle"
				if h.Collecting {
					status = "collecting"
				} else if h.ConsecutiveErrors > 0 {
					status = fmt.Sprintf("%d errors", h.ConsecutiveErrors)
				}
				sec.row(label, fmt.Sprintf("%s (%d tracked, %d points)", status, h.TrackedCount, h.TotalDataPoints), h.ConsecutiveErrors > 0)
				sec.flagIf("  Last Error", h.LastError)
			}
			source("Pod Metrics", m.PodMetrics)
			source("Node Metrics", m.NodeMetrics)
			sec.add("Poll Loop", fmt.Sprintf("%d collections, every %ds, buffer %d points", m.TotalCollections, m.PollIntervalSec, m.BufferSize))
			sec.addIf("Last Attempt", clock(m.LastAttempt))
		})
	}
	if e := s.EventPipeline; e != nil {
		dropped := sumCounts(e.Dropped)
		section("Event Pipeline", dropped > 0, func(sec *diagSection) {
			sec.add("Total Received", gpuNum(sumCounts(e.Received)))
			sec.row("Total Dropped", gpuNum(dropped), dropped > 0)
			sec.add("Uptime", e.Uptime)
			sec.subtitle = fmt.Sprintf("Recent Drops (%d)", len(e.RecentDrops))
			for _, d := range e.RecentDrops[:min(5, len(e.RecentDrops))] {
				sec.sub = append(sec.sub, diagRow{d.Kind + "/" + d.Name, d.Reason, true})
			}
		})
	}
	if t := s.Timeline; t != nil {
		section("Timeline", t.Degraded, func(sec *diagSection) {
			sec.row("Storage", t.StorageType, t.Degraded)
			if t.Degraded {
				sec.flagIf("Unavailable", t.DegradedReason)
			}
			// An unreachable database has no count to report; 0 would read as empty.
			if !t.Degraded || t.StorageType == "memory" {
				sec.add("Events", gpuNum(t.TotalEvents))
			}
			sec.row("Dropped", gpuNum(t.TotalDrops), t.TotalDrops > 0)
		})
	}
	if inf := s.Informers; inf != nil {
		sync := inf.SyncStatus
		warn := sync != nil && (sync.Phase != k8score.SyncPhaseComplete || sync.CriticalSynced < sync.CriticalTotal || len(sync.PromotedKinds) > 0)
		section("Informers", warn, func(sec *diagSection) {
			sec.add("Typed", strconv.Itoa(inf.TypedCount))
			sec.add("Dynamic (CRDs)", dynamicInformers(inf, "Unavailable"))
			if sync != nil {
				sec.row("Sync Phase", fmt.Sprintf("%s (%s)", strings.ReplaceAll(string(sync.Phase), "_", " "), diagElapsed(sync.ElapsedSec)), sync.Phase != k8score.SyncPhaseComplete)
				sec.row("Critical Synced", fmt.Sprintf("%d / %d", sync.CriticalSynced, sync.CriticalTotal), sync.CriticalSynced < sync.CriticalTotal)
				sec.add("Deferred Synced", fmt.Sprintf("%d / %d", sync.DeferredSynced, sync.DeferredTotal))
				sec.flagIf("Promoted to Deferred", strings.Join(sync.PromotedKinds, ", "))
				pending := pendingInformers(sync)
				sec.subtitle = fmt.Sprintf("Pending Informers (%d)", len(pending))
				for _, i := range pending {
					sec.sub = append(sec.sub, diagRow{
						fmt.Sprintf("%s (%s)", i.Kind, cond(i.Deferred, "deferred", "critical")),
						gpuNum(int64(i.Items)) + " items so far", !i.Deferred,
					})
				}
			}
			sec.addIf("Watched CRDs", strings.Join(inf.WatchedCRDs, ", "))
		})
	}
	if p := s.Prometheus; p != nil {
		section("Prometheus", !p.Connected, func(sec *diagSection) {
			sec.row("Connected", yesNo(p.Connected), !p.Connected)
			sec.addIf("Address", p.Address)
			if p.ServiceName != "" {
				sec.add("Service", p.ServiceNamespace+"/"+p.ServiceName)
			}
		})
	}
	if t := s.Traffic; t != nil {
		section("Traffic", false, func(sec *diagSection) {
			sec.add("Active Source", orDefault(t.ActiveSource, "none"))
			sec.addIf("Detected", strings.Join(t.Detected, ", "))
			sec.addIf("Not Detected", strings.Join(t.NotDetected, ", "))
		})
	}
	if p := s.Permissions; p != nil {
		section("Permissions", len(p.Restricted) > 0, func(sec *diagSection) {
			sec.add("Capabilities", diagCapabilities(p))
			if p.NamespaceScoped {
				sec.row("Scope", "namespace: "+p.Namespace, true)
			}
			sec.flagIf("Restricted", strings.Join(p.Restricted, ", "))
		})
	}
	if d := s.APIDiscovery; d != nil {
		section("API Discovery", false, func(sec *diagSection) {
			sec.add("Total Resources", strconv.Itoa(d.TotalResources))
			sec.add("CRDs", strconv.Itoa(d.CRDCount))
			sec.addIf("Last Refresh", clock(d.LastRefresh))
		})
	}
	if p := s.Perf; p != nil {
		t := p.Topology
		heavy := t.PayloadBytes.P95 > slowPayloadBytes
		section("Performance", p.SSE.TotalDrops > 0 || heavy, func(sec *diagSection) {
			sec.add("Topology Builds", gpuNum(t.TotalBuilds))
			duration := sampleLine(t.DurationUs, sampleMs, "ms")
			if t.DurationUs.Count > 0 {
				duration += fmt.Sprintf(" (n=%d)", t.DurationUs.Count)
			}
			sec.add("  Duration", duration)
			sec.add("  Node Count", sampleLine(t.NodeCount, gpuNum, ""))
			sec.add("  Edge Count", sampleLine(t.EdgeCount, gpuNum, ""))
			sec.row("  Payload", sampleLine(t.PayloadBytes, sampleBytes, ""), heavy)
			sec.add("  Estimated Nodes", sampleLine(t.EstimatedNodes, gpuNum, ""))
			sec.add("SSE Broadcasts", gpuNum(p.SSE.TotalBroadcasts))
			sec.row("SSE Drops", gpuNum(p.SSE.TotalDrops), p.SSE.TotalDrops > 0)
		})
	}
	if d := s.Desktop; d != nil {
		section("Desktop", false, func(sec *diagSection) {
			sec.addIf("Display Server", d.DisplayServer)
			sec.add("Session Type", orDefault(d.SessionType, "(unset)"))
			sec.add("Desktop Environment", orDefault(d.DesktopEnvironment, "(unset)"))
			sec.addIf("Webview Library", d.WebKitLibrary)
			sec.addIf("Webview GPU Policy", d.GPUPolicy)
			for _, v := range d.RenderOverrides {
				sec.add(v.Key, envValue(v))
			}
			for _, v := range d.Sandbox {
				sec.add("Sandbox: "+v.Key, v.Value)
			}
		})
	}
	if r := s.Runtime; r != nil {
		section("Runtime", false, func(sec *diagSection) {
			sec.add("Heap", fmt.Sprintf("%.1f MB (%.1fK objects)", r.HeapMB, r.HeapObjectsK))
			sec.add("Goroutines", strconv.Itoa(r.Goroutines))
			sec.add("CPUs", strconv.Itoa(r.NumCPU))
			if s.SSE != nil {
				sec.add("SSE Clients", strconv.Itoa(s.SSE.ConnectedClients))
			}
		})
	}
	if cfg := s.Config; cfg != nil {
		section("Config", false, func(sec *diagSection) {
			sec.add("Port", strconv.Itoa(cfg.Port))
			sec.add("Dev Mode", yesNo(cfg.DevMode))
			sec.add("Profiling (pprof)", yesNo(cfg.Pprof))
			sec.addIf("Namespace Filter", cfg.Namespace)
			sec.add("Timeline Storage", cfg.TimelineStorage)
			sec.add("History Limit", gpuNum(int64(cfg.HistoryLimit)))
			sec.add("MCP Enabled", yesNo(cfg.MCPEnabled))
			sec.add("Prometheus URL", cond(cfg.HasPrometheusURL, "Set", "Auto-discover"))
			sec.add("Prometheus Headers", cond(cfg.HasPrometheusHeaders, "Set", "None"))
		})
	}
	if len(s.Errors) > 0 {
		section("Collection Errors", true, func(sec *diagSection) {
			for i, e := range s.Errors {
				sec.add(fmt.Sprintf("Error %d", i+1), e)
			}
		})
	}
	return out
}

func fromDirectories(k *server.DiagKubeconfig) bool {
	return k.Mode == "multi-dir" || k.Mode == "multi-source"
}

func kubeconfigIgnored(k *server.DiagKubeconfig) string {
	if k.KubeconfigEnvIgnored {
		return "Yes — " + k.KubeconfigEnvIgnoredReason
	}
	return "No"
}

func dynamicInformers(inf *server.DiagInformers, unknown string) string {
	if inf.DynamicCount == nil {
		return unknown
	}
	return strconv.Itoa(*inf.DynamicCount)
}

func diagCapabilities(p *server.DiagPermissions) string {
	var out []string
	for _, c := range []struct {
		on   bool
		name string
	}{{p.Exec, "exec"}, {p.Logs, "logs"}, {p.PortForward, "port-forward"}, {p.Secrets, "secrets"}, {p.HelmWrite, "helm-write"}} {
		if c.on {
			out = append(out, c.name)
		}
	}
	return orDefault(strings.Join(out, ", "), "none")
}

// pendingInformers are those still reading, the critical ones first.
func pendingInformers(s *k8score.CacheSyncStatus) []k8score.InformerSyncStatus {
	var out []k8score.InformerSyncStatus
	for _, i := range s.Informers {
		if slices.Contains(s.PendingCritical, i.Kind) || slices.Contains(s.PendingDeferred, i.Kind) {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(x, y k8score.InformerSyncStatus) int {
		if x.Deferred != y.Deferred {
			return cond(x.Deferred, 1, -1)
		}
		return cmp.Compare(x.Kind, y.Kind)
	})
	return out
}

func diagElapsed(sec float64) string {
	sec = max(0, sec)
	switch {
	case sec < 1:
		return fmt.Sprintf("%.0fms", sec*1000)
	case sec < 60:
		return fmt.Sprintf("%.1fs", sec)
	}
	total := int(math.Round(sec))
	return fmt.Sprintf("%dm %ds", total/60, total%60)
}

func sampleMs(us int64) string {
	return strconv.FormatFloat(float64(us)/1000, 'f', cond(us < 1000, 2, 1), 64)
}

func sampleBytes(b int64) string {
	if b < 1<<20 {
		return fmt.Sprintf("%.1fKB", float64(b)/1024)
	}
	return fmt.Sprintf("%.2fMB", float64(b)/(1<<20))
}

func sampleLine(w perfstats.SampleWindow, format func(int64) string, unit string) string {
	if w.Count == 0 {
		return "no samples"
	}
	return fmt.Sprintf("last %s%s · p50 %s · p95 %s · max %s%s", format(w.Last), unit, format(w.P50), format(w.P95), format(w.Max), unit)
}

// envValue tells an override that is present but empty from one never set:
// merely existing is enough to suppress the desktop app's WebKit defaults.
func envValue(v desktopenv.EnvVar) string {
	if !v.Set {
		return "(unset)"
	}
	return orDefault(v.Value, "(empty)")
}
