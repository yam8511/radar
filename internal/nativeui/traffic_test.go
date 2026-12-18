package nativeui

import (
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/traffic"
)

func trafficSourcesFixture() traffic.SourcesResponse {
	return traffic.SourcesResponse{
		Cluster:  traffic.ClusterInfo{Platform: "generic", CNI: "calico"},
		Active:   "istio",
		Detected: []traffic.SourceStatus{{Name: "istio", Status: "available", Native: false}},
	}
}

func trafficFlowsFixture() trafficFlows {
	now := time.Now().UTC()
	web := traffic.Endpoint{Name: "shop-web", Namespace: "shop", Kind: "Pod", Workload: "shop-web", WorkloadKind: "Deployment"}
	db := traffic.Endpoint{Name: "db", Namespace: "db", Kind: "Pod", Workload: "db", WorkloadKind: "StatefulSet"}
	dns := traffic.Endpoint{Name: "coredns", Namespace: "kube-system", Kind: "Pod", Workload: "coredns"}
	ext := traffic.Endpoint{Name: "203.0.113.9", Kind: "External", Network: traffic.EndpointNetworkPublic}
	return trafficFlows{
		Source:    "istio",
		Timestamp: now,
		Flows: []traffic.Flow{
			{Source: web, Destination: db, Protocol: "tcp", Port: 5432, L7Protocol: "HTTP", HTTPMethod: "GET", HTTPPath: "/orders", HTTPStatus: 200, LatencyNs: 12_000_000, Verdict: "forwarded", LastSeen: now},
			{Source: ext, Destination: web, Protocol: "tcp", Port: 443, Verdict: "forwarded", LastSeen: now.Add(-time.Minute)},
		},
		FlowsTotal: 2,
		Aggregated: []traffic.AggregatedFlow{
			{Source: web, Destination: db, Protocol: "tcp", Port: 5432, L7Protocol: "HTTP", RequestCount: 120, RequestRate: 2.5, ErrorCount: 3, ErrorRate: 0.1, LatencyP50Ms: 12, LastSeen: now},
			{Source: ext, Destination: web, Protocol: "tcp", Port: 443, BytesSent: 4096, BytesRecv: 8192, LastSeen: now},
			{Source: web, Destination: dns, Protocol: "udp", Port: 53, L7Protocol: "DNS", RequestCount: 40, RequestRate: 0.5, LastSeen: now},
		},
	}
}

func TestTrafficPage(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1440, 1000)
	if err := h.tt.Click("Live Traffic"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.settle()
	h.wantTexts("the traffic page", "Traffic Filters", "Hide System", "Hide External", "Cluster Addons", "Namespace Colors",
		"Collapse Internet", "Group by Workload", "Aggregate External", "Identify by Port", "L7 FILTERS", "NAMESPACES",
		"istio", "Flows", "2/3", "shop-web", "db", "Internet", "Traffic Flows", "Legend", "Hot path (top 10%)", "GET", "/orders", "2 flows")
	if h.tt.HasText("coredns") {
		t.Error("traffic to a system namespace should be hidden while Hide System is on")
	}
	if err := h.tt.Click("Hide System"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("coredns") {
		t.Error("turning Hide System off should draw the system traffic")
	}
}

func TestTrafficNoSource(t *testing.T) {
	h := newHarness(t)
	h.api.trafficSources = &traffic.SourcesResponse{Cluster: traffic.ClusterInfo{Platform: "gke", CNI: "unknown"},
		NotDetected: []string{"hubble", "caretta"}}
	h.app.showPage(pageTraffic)
	h.settle()
	h.wantTexts("the wizard", "Traffic Visibility", "Cluster Detection", "Platform: gke", "CNI: unknown",
		"No traffic source detected. Install Cilium with Hubble for traffic visibility.")
}

func TestTrafficFilters(t *testing.T) {
	v := newTrafficView()
	v.data = trafficFlowsFixture()
	if n := len(v.shownFlows()); n != 2 {
		t.Fatalf("shown flows = %d, want 2 (the system edge hidden)", n)
	}
	v.hideExternal = true
	if n := len(v.shownFlows()); n != 1 {
		t.Fatalf("hiding external: %d, want 1", n)
	}
	v.hideExternal, v.l7 = false, 1
	if n := len(v.shownFlows()); n != 1 {
		t.Fatalf("HTTP only: %d, want 1", n)
	}
	v.l7 = 0
	g := v.graphFlows(v.shownFlows(), false)
	if g[1].Source.Name != "Internet" {
		t.Errorf("inbound public traffic should collapse into Internet, got %q", g[1].Source.Name)
	}
	if got, _ := externalServiceName("cluster0.abc.mongodb.net", 27017); got != "MongoDB (MongoDB Atlas)" {
		t.Errorf("externalServiceName = %q", got)
	}
	if got := edgeLabel(v.data.Aggregated[0], true, 5*time.Minute); got != "HTTP · 2.5/s · 12ms · 0.10 err/s" {
		t.Errorf("edgeLabel = %q", got)
	}
}

func TestTrafficHotThresholdMatchesTheWeb(t *testing.T) {
	for _, tc := range []struct {
		vols []float64
		want float64
	}{
		{nil, 0},
		{[]float64{3}, 3},
		{[]float64{1, 9, 4}, 9},
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 10},
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, 19},
	} {
		if got := trafficHotThreshold(tc.vols); got != tc.want {
			t.Errorf("%v: got %v, want %v", tc.vols, got, tc.want)
		}
	}
}
