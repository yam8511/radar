package nativeui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Dashboard is the part of GET /api/dashboard the Home page shows.
type Dashboard struct {
	Cluster struct {
		Name     string `json:"name"`
		Platform string `json:"platform"`
		Version  string `json:"version"`
	} `json:"cluster"`
	Health struct {
		Healthy       int `json:"healthy"`
		Warning       int `json:"warning"`
		Error         int `json:"error"`
		WarningEvents int `json:"warningEvents"`
	} `json:"health"`
	Problems       []DashboardProblem `json:"problems"`
	ResourceCounts struct {
		Pods         CountSet `json:"pods"`
		Deployments  CountSet `json:"deployments"`
		StatefulSets CountSet `json:"statefulSets"`
		DaemonSets   CountSet `json:"daemonSets"`
		Jobs         CountSet `json:"jobs"`
		CronJobs     CountSet `json:"cronJobs"`
		PVCs         CountSet `json:"pvcs"`
		Nodes        CountSet `json:"nodes"`
		Services     int      `json:"services"`
		Ingresses    int      `json:"ingresses"`
		Namespaces   int      `json:"namespaces"`
		ConfigMaps   int      `json:"configMaps"`
		Secrets      int      `json:"secrets"`
		Restricted   []string `json:"restricted"`
	} `json:"resourceCounts"`
	RecentChanges []DashboardChange `json:"recentChanges"`
	Metrics       *struct {
		CPU                 *MetricSummary `json:"cpu"`
		Memory              *MetricSummary `json:"memory"`
		UsageAvailable      bool           `json:"usageAvailable"`
		RequestsUnavailable bool           `json:"requestsUnavailable"`
		RequestsLoading     bool           `json:"requestsLoading"`
	} `json:"metrics"`
	NodePools        *DashboardNodePools `json:"nodePools"`
	DeferredLoading  bool                `json:"deferredLoading"`
	PartialData      []string            `json:"partialData"`
	AccessRestricted bool                `json:"accessRestricted"`
	NodesFailed      bool                `json:"nodesFailed"`
	NodesUncollected bool                `json:"nodesUncollected"`
}

// CountSet holds the counters of every resource family; each family fills
// the ones that apply to it.
type CountSet struct {
	Total       int `json:"total"`
	Running     int `json:"running"`
	Pending     int `json:"pending"`
	Failed      int `json:"failed"`
	Succeeded   int `json:"succeeded"`
	Available   int `json:"available"`
	Unavailable int `json:"unavailable"`
	Ready       int `json:"ready"`
	Unready     int `json:"unready"`
	NotReady    int `json:"notReady"`
	Cordoned    int `json:"cordoned"`
	Active      int `json:"active"`
	Suspended   int `json:"suspended"`
	Bound       int `json:"bound"`
}

// MetricSummary is CPU in millicores, or memory in MiB.
type MetricSummary struct {
	UsageMillis    int64 `json:"usageMillis"`
	RequestsMillis int64 `json:"requestsMillis"`
	CapacityMillis int64 `json:"capacityMillis"`
	UsagePercent   int   `json:"usagePercent"`
	RequestPercent int   `json:"requestPercent"`
}

type DashboardProblem struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Group     string `json:"group"`
	Severity  string `json:"severity"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
	Duration  string `json:"duration"`
}

type DashboardChange struct {
	Kind       string    `json:"kind"`
	Namespace  string    `json:"namespace"`
	Name       string    `json:"name"`
	ChangeType string    `json:"changeType"`
	Summary    string    `json:"summary"`
	Timestamp  time.Time `json:"timestamp"`
}

func (c *Client) Dashboard(ctx context.Context, namespaces []string) (Dashboard, error) {
	var out Dashboard
	err := c.do(ctx, http.MethodGet, "/dashboard", nsQuery(namespaces), &out)
	return out, err
}

func nsQuery(namespaces []string) url.Values {
	q := url.Values{}
	if len(namespaces) > 0 {
		q.Set("namespaces", strings.Join(namespaces, ","))
	}
	return q
}

// Topology is the graph of GET /api/topology.
type Topology struct {
	Nodes                   []TopoNode `json:"nodes"`
	Edges                   []TopoEdge `json:"edges"`
	Warnings                []string   `json:"warnings"`
	LargeCluster            bool       `json:"largeCluster"`
	HiddenKinds             []string   `json:"hiddenKinds"`
	RequiresNamespaceFilter bool       `json:"requiresNamespaceFilter"`
	SummaryMode             bool       `json:"summaryMode"`
}

type TopoNode struct {
	ID     string         `json:"id"`
	Kind   string         `json:"kind"`
	Name   string         `json:"name"`
	Status string         `json:"status"`
	Data   map[string]any `json:"data"`
}

type TopoEdge struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Type   string `json:"type"`
	Label  string `json:"label"`
	// Partial marks a staged policy, which protects nothing yet.
	Partial bool `json:"partial"`
	// SkipIfKindVisible marks a shortcut edge, drawn only while the kind it
	// skips over is hidden.
	SkipIfKindVisible string `json:"skipIfKindVisible"`
}

func (c *Client) Topology(ctx context.Context, view string, namespaces []string, policies bool) (Topology, error) {
	q := nsQuery(namespaces)
	q.Set("view", view)
	if policies {
		q.Set("policyEffect", "true")
	}
	var out Topology
	err := c.do(ctx, http.MethodGet, "/topology", q, &out)
	return out, err
}

// TimelineEvent is one row of the timeline: a change Radar saw, or a
// Kubernetes Event.
type TimelineEvent struct {
	ID          string    `json:"id"`
	Seq         int64     `json:"seq"`
	Timestamp   time.Time `json:"timestamp"`
	Source      string    `json:"source"`
	Kind        string    `json:"kind"`
	APIVersion  string    `json:"apiVersion"`
	Namespace   string    `json:"namespace"`
	Name        string    `json:"name"`
	EventType   string    `json:"eventType"`
	Reason      string    `json:"reason"`
	Message     string    `json:"message"`
	HealthState string    `json:"healthState"`
	Owner       *struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"owner"`
	// CreatedAt is the object's own creation time, from its metadata.
	CreatedAt *time.Time        `json:"createdAt"`
	Labels    map[string]string `json:"labels"`
	Count     int32             `json:"count"`
	Diff      *eventDiff        `json:"diff"`
}

// eventDiff is what an update changed, field by field.
type eventDiff struct {
	Fields []struct {
		Path     string `json:"path"`
		OldValue any    `json:"oldValue"`
		NewValue any    `json:"newValue"`
	} `json:"fields"`
	Summary string `json:"summary"`
}

// timelineBatch is one answer of the timeline: its events, newest first, and
// where to read on from.
type timelineBatch struct {
	Events    []TimelineEvent
	Truncated bool
	Cursor    string
	More      bool
}

// rawOut receives a response body unparsed.
type rawOut struct{ data []byte }

// Timeline reads the events between from and to, newest first, up to limit.
// The server answers NDJSON closed by an end record that says whether the
// range held more than the limit.
func (c *Client) Timeline(ctx context.Context, from, to time.Time, namespaces []string, limit int) (timelineBatch, error) {
	q := nsQuery(namespaces)
	q.Set("from", strconv.FormatInt(from.UnixMilli(), 10))
	q.Set("to", strconv.FormatInt(to.UnixMilli(), 10))
	q.Set("limit", strconv.Itoa(limit))
	return c.timelineEvents(ctx, q)
}

// TimelineSince reads what was recorded after a cursor. A cursor the server no
// longer knows answers 400: read the timeline again in full.
func (c *Client) TimelineSince(ctx context.Context, cursor string, namespaces []string) (timelineBatch, error) {
	q := nsQuery(namespaces)
	q.Set("since", cursor)
	return c.timelineEvents(ctx, q)
}

func (c *Client) timelineEvents(ctx context.Context, q url.Values) (timelineBatch, error) {
	var raw rawOut
	if err := c.do(ctx, http.MethodGet, "/timeline/events", q, &raw); err != nil {
		return timelineBatch{}, err
	}
	return parseTimeline(raw.data)
}

func parseTimeline(data []byte) (timelineBatch, error) {
	var out timelineBatch
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var probe struct {
			Type      string `json:"type"`
			Truncated bool   `json:"truncated"`
			Cursor    string `json:"cursor"`
			More      bool   `json:"more"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal(line, &probe); err != nil {
			return out, err
		}
		switch probe.Type {
		case "end":
			out.Truncated, out.Cursor, out.More = probe.Truncated, probe.Cursor, probe.More
			continue
		case "error":
			return out, &APIError{Status: http.StatusInternalServerError, Message: probe.Error}
		}
		var ev TimelineEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return out, err
		}
		out.Events = append(out.Events, ev)
	}
	return out, sc.Err()
}

// MetricPoint is one sample: CPU in nanocores, memory in bytes.
type MetricPoint struct {
	Timestamp time.Time `json:"timestamp"`
	CPU       int64     `json:"cpu"`
	Memory    int64     `json:"memory"`
}

// MetricsHistory is the samples Radar collected from metrics-server since it
// started watching, per container for a Pod, or for the whole Node.
type MetricsHistory struct {
	Containers []struct {
		Name       string        `json:"name"`
		DataPoints []MetricPoint `json:"dataPoints"`
	} `json:"containers"`
	DataPoints   []MetricPoint `json:"dataPoints"`
	APIReachable *bool         `json:"metricsAPIReachable"`
}

// Series sums the containers of a Pod into one series per sample time.
func (h MetricsHistory) Series() []MetricPoint {
	if len(h.Containers) == 0 {
		return h.DataPoints
	}
	byTime := map[time.Time]*MetricPoint{}
	var order []time.Time
	for _, ct := range h.Containers {
		for _, p := range ct.DataPoints {
			if m, ok := byTime[p.Timestamp]; ok {
				m.CPU += p.CPU
				m.Memory += p.Memory
				continue
			}
			cp := p
			byTime[p.Timestamp] = &cp
			order = append(order, p.Timestamp)
		}
	}
	sortTimes(order)
	out := make([]MetricPoint, 0, len(order))
	for _, t := range order {
		out = append(out, *byTime[t])
	}
	return out
}

func (c *Client) PodMetricsHistory(ctx context.Context, namespace, name string) (MetricsHistory, error) {
	var out MetricsHistory
	err := c.do(ctx, http.MethodGet, "/metrics/pods/"+url.PathEscape(namespace)+"/"+url.PathEscape(name)+"/history", nil, &out)
	return out, err
}

func (c *Client) NodeMetricsHistory(ctx context.Context, name string) (MetricsHistory, error) {
	var out MetricsHistory
	err := c.do(ctx, http.MethodGet, "/metrics/nodes/"+url.PathEscape(name)+"/history", nil, &out)
	return out, err
}

func sortTimes(ts []time.Time) {
	slices.SortFunc(ts, func(a, b time.Time) int { return a.Compare(b) })
}

// DashboardNodePools is the Home's Capacity table: the nodes grouped by
// pool, as the server groups them.
type DashboardNodePools struct {
	Pools     []DashboardNodePool `json:"pools"`
	PoolCount int                 `json:"poolCount"`
	Unhealthy int                 `json:"unhealthy"`
}

type DashboardNodePool struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Source        string   `json:"source"`
	InstanceTypes []string `json:"instanceTypes"`
	Versions      []string `json:"versions"`
	Karpenter     bool     `json:"karpenter"`
	Counts        struct {
		Total    int `json:"total"`
		Ready    int `json:"ready"`
		NotReady int `json:"notReady"`
		Cordoned int `json:"cordoned"`
		Removing int `json:"removing"`
	} `json:"counts"`
	CPUUsagePercent      *float64 `json:"cpuUsagePercent"`
	MemoryUsagePercent   *float64 `json:"memoryUsagePercent"`
	CPUAllocatableMillis int64    `json:"cpuAllocatableMillis"`
	MemoryAllocatableMiB int64    `json:"memoryAllocatableMiB"`
	Nodes                []struct {
		Name   string `json:"name"`
		Bucket string `json:"bucket"`
	} `json:"nodes"`
}
