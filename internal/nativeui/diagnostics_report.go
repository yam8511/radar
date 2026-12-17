package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/k8score"
)

// diagMarkdown is the snapshot as text for a GitHub issue, the same the web
// UI copies.
func diagMarkdown(s *server.DiagnosticsSnapshot, rawJSON bool) string {
	var b strings.Builder
	line := func(format string, args ...any) {
		fmt.Fprintf(&b, format, args...)
		b.WriteByte('\n')
	}
	// ifSet writes a line about a value that may be missing.
	ifSet := func(format, value string) {
		if value != "" {
			line(format, value)
		}
	}
	codes := func(v []string) string {
		if len(v) == 0 {
			return ""
		}
		return "`" + strings.Join(v, "`, `") + "`"
	}
	line("## Radar Diagnostics\n")
	line("**Version:** %s | **Go:** %s | **OS:** %s/%s | **Uptime:** %s\n", s.RadarVersion, s.GoVersion, s.GOOS, s.GOARCH, s.Uptime)

	if c := s.Connection; c != nil {
		line("### Connection")
		line("- State: `%s`", c.State)
		line("- Context: `%s`", c.Context)
		ifSet("- Progress: %s", c.ProgressMessage)
		ifSet("- Cluster: `%s`", c.ClusterName)
		ifSet("- Error: %s", c.Error)
		ifSet("- Error Type: `%s`", c.ErrorType)
		line("")
	}
	if k := s.Kubeconfig; k != nil {
		line("### Kubeconfig")
		dirs := ""
		if fromDirectories(k) {
			dirs = fmt.Sprintf(" | Directory Files: %d", k.DirectoryFileCount)
		}
		line("- Mode: `%s` | Files: %d%s | Contexts (after source resolution): %d", orDefault(k.Mode, "(not initialized)"), k.FileCount, dirs, k.ContextCount)
		line("- KUBECONFIG Captured From Shell: %s | Ignored: %s", yesNo(k.EnrichedFromShell), kubeconfigIgnored(k))
		if k.CurrentContextUsesExec != nil {
			line("- Current Context Uses Exec: %s", yesNo(*k.CurrentContextUsesExec))
		}
		ifSet("- Exec Plugins on PATH: %s", codes(k.ExecPluginsPresent))
		ifSet("- **Exec Plugins MISSING from PATH:** %s", codes(k.ExecPluginsMissing))
		line("")
	}
	if c := s.Cluster; c != nil {
		line("### Cluster")
		ifSet("- Last observed: %s", c.ObservedAt)
		line("- Platform: `%s` | K8s: `%s` | Nodes: %d | Namespaces: %d%s\n", c.Platform, c.KubernetesVersion, c.NodeCount, c.NamespaceCount, cond(c.InCluster, " | In-Cluster", ""))
	}
	if c := s.Cache; c != nil {
		line("### Cache")
		line("- Total Resources: %s | Watched Kinds: %d\n", gpuNum(int64(c.TotalResources)), len(c.WatchedKinds))
	}
	if m := s.Metrics; m != nil {
		source := func(label string, h k8score.MetricsSourceHealth) {
			line("- %s: %s (%d tracked, %d points, %d errors)", label, cond(h.Collecting, "collecting", "idle"), h.TrackedCount, h.TotalDataPoints, h.ConsecutiveErrors)
		}
		line("### Metrics Collection")
		source("Pod", m.PodMetrics)
		source("Node", m.NodeMetrics)
		line("- Poll loop: %d collections, every %ds, buffer %d points", m.TotalCollections, m.PollIntervalSec, m.BufferSize)
		ifSet("- Pod Error: %s", m.PodMetrics.LastError)
		ifSet("- Node Error: %s", m.NodeMetrics.LastError)
		line("")
	}
	if e := s.EventPipeline; e != nil {
		line("### Event Pipeline")
		line("- Received: %s | Dropped: %s | Uptime: %s", gpuNum(sumCounts(e.Received)), gpuNum(sumCounts(e.Dropped)), e.Uptime)
		var drops []string
		for _, d := range e.RecentDrops[:min(5, len(e.RecentDrops))] {
			drops = append(drops, fmt.Sprintf("%s/%s (%s)", d.Kind, d.Name, d.Reason))
		}
		ifSet("- Recent drops: %s", strings.Join(drops, ", "))
		line("")
	}
	if t := s.Timeline; t != nil {
		line("### Timeline")
		line("- Storage: `%s` | Events: %s | Errors: %d | Drops: %d", t.StorageType, gpuNum(t.TotalEvents), t.StoreErrors, t.TotalDrops)
		if t.Degraded {
			ifSet("- Unavailable: %s", t.DegradedReason)
		}
		line("")
	}
	if inf := s.Informers; inf != nil {
		line("### Informers")
		line("- Typed: %d | Dynamic: %s", inf.TypedCount, dynamicInformers(inf, "unavailable"))
		if sync := inf.SyncStatus; sync != nil {
			line("- Sync Phase: `%s` (%s)", sync.Phase, diagElapsed(sync.ElapsedSec))
			line("- Critical: %d/%d synced | Deferred: %d/%d synced", sync.CriticalSynced, sync.CriticalTotal, sync.DeferredSynced, sync.DeferredTotal)
			ifSet("- **Promoted to Deferred:** %s", strings.Join(sync.PromotedKinds, ", "))
			flagged := func(i k8score.InformerSyncStatus, flags ...string) string {
				if i.ForbiddenSeen {
					flags = append(flags, "forbidden")
				}
				if i.LastError != "" {
					flags = append(flags, "err: "+i.LastError)
				}
				return i.Kind + "(" + strings.Join(flags, ", ") + ")"
			}
			pending := pendingInformers(sync)
			var waiting, errored []string
			for _, i := range pending {
				waiting = append(waiting, flagged(i, cond(i.Deferred, "deferred", "critical"), gpuNum(int64(i.Items))+" items"))
			}
			// A count of 0 from a synced informer that has since failed is a
			// stale or forbidden lister, not an empty cluster.
			for _, i := range sync.Informers {
				if (i.LastError != "" || i.ForbiddenSeen) && !slices.Contains(pending, i) {
					errored = append(errored, flagged(i))
				}
			}
			ifSet("- **Pending:** %s", strings.Join(waiting, ", "))
			ifSet("- **Informer errors:** %s", strings.Join(errored, ", "))
		}
		ifSet("- CRDs: %s", strings.Join(inf.WatchedCRDs, ", "))
		line("")
	}
	if p := s.Prometheus; p != nil {
		line("### Prometheus")
		service := ""
		if p.ServiceName != "" {
			service = " | Service: " + p.ServiceNamespace + "/" + p.ServiceName
		}
		line("- Connected: %s%s\n", yesNo(p.Connected), service)
	}
	if t := s.Traffic; t != nil {
		line("### Traffic")
		detected := ""
		if len(t.Detected) > 0 {
			detected = " | Detected: " + strings.Join(t.Detected, ", ")
		}
		line("- Active: `%s`%s\n", orDefault(t.ActiveSource, "none"), detected)
	}
	if p := s.Permissions; p != nil {
		line("### Permissions")
		scope := ""
		if p.NamespaceScoped {
			scope = " | Scope: namespace `" + p.Namespace + "`"
		}
		line("- Capabilities: %s%s", diagCapabilities(p), scope)
		ifSet("- Restricted: %s", strings.Join(p.Restricted, ", "))
		line("")
	}
	if d := s.APIDiscovery; d != nil {
		line("### API Discovery")
		line("- Total Resources: %d | CRDs: %d\n", d.TotalResources, d.CRDCount)
	}
	if p := s.Perf; p != nil {
		t := p.Topology
		line("### Performance")
		line("- Topology Builds: %s", gpuNum(t.TotalBuilds))
		if t.DurationUs.Count > 0 {
			line("  - Duration (ms): %s", sampleLine(t.DurationUs, sampleMs, ""))
			line("  - Nodes: last %d · p95 %d · max %d", t.NodeCount.Last, t.NodeCount.P95, t.NodeCount.Max)
			line("  - Edges: last %d · p95 %d · max %d", t.EdgeCount.Last, t.EdgeCount.P95, t.EdgeCount.Max)
			line("  - Payload: last %s · p95 %s · max %s", sampleBytes(t.PayloadBytes.Last), sampleBytes(t.PayloadBytes.P95), sampleBytes(t.PayloadBytes.Max))
			line("  - Estimated Nodes: last %d · p95 %d", t.EstimatedNodes.Last, t.EstimatedNodes.P95)
		}
		line("- SSE: %s broadcasts, %s drops\n", gpuNum(p.SSE.TotalBroadcasts), gpuNum(p.SSE.TotalDrops))
	}
	if d := s.Desktop; d != nil {
		line("### Desktop")
		line("- Display Server: `%s` | Session Type: `%s` | Desktop: `%s`", orDefault(d.DisplayServer, "(none)"), orDefault(d.SessionType, "(unset)"), orDefault(d.DesktopEnvironment, "(unset)"))
		ifSet("- Webview Library: `%s`", d.WebKitLibrary)
		ifSet("- Webview GPU Policy: `%s`", d.GPUPolicy)
		var overrides, sandbox []string
		for _, v := range d.RenderOverrides {
			overrides = append(overrides, "`"+v.Key+"="+envValue(v)+"`")
		}
		for _, v := range d.Sandbox {
			sandbox = append(sandbox, "`"+v.Key+"="+v.Value+"`")
		}
		ifSet("- Render Overrides: %s", strings.Join(overrides, " "))
		ifSet("- Sandbox: %s", strings.Join(sandbox, " "))
		line("")
	}
	if r := s.Runtime; r != nil {
		line("### Runtime")
		line("- Heap: %.1f MB | Objects: %.1fK | Goroutines: %d | CPUs: %d", r.HeapMB, r.HeapObjectsK, r.Goroutines, r.NumCPU)
		if s.SSE != nil {
			line("- SSE Clients: %d", s.SSE.ConnectedClients)
		}
		line("")
	}
	if cfg := s.Config; cfg != nil {
		line("### Config")
		line("- Port: %d | Dev: %t | Pprof: %t | Timeline: `%s` | History: %d | MCP: %t | Prometheus URL: %s\n",
			cfg.Port, cfg.DevMode, cfg.Pprof, cfg.TimelineStorage, cfg.HistoryLimit, cfg.MCPEnabled, cond(cfg.HasPrometheusURL, "manual", "auto"))
	}
	if len(s.Errors) > 0 {
		line("### Collection Errors")
		for _, e := range s.Errors {
			line("- %s", e)
		}
		line("")
	}
	if len(s.RecentErrors) > 0 {
		title, entries := newestErrors(s)
		line("### %s", title)
		for _, e := range entries {
			line("- **[%s]** %s _(%s)_", e.Source, e.Message, clockTime(e.Time))
		}
		line("")
	}
	if rawJSON {
		line("<details><summary>Raw JSON</summary>\n\n```json")
		line("%s", diagJSON(s))
		line("```\n</details>")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func diagBugReport(s *server.DiagnosticsSnapshot) string {
	return `## Describe the bug

<!-- A clear and concise description of what the bug is. -->

## To reproduce

<!-- Steps to reproduce the behavior -->

## Expected behavior

<!-- What you expected to happen -->

## Diagnostics

<details><summary>Diagnostics snapshot</summary>

` + diagMarkdown(s, false) + `

</details>`
}
