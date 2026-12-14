package nativeui

import (
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/opencost"
)

func ptr[T any](v T) *T { return &v }

func costSummaryFixture() opencost.CostSummary {
	return opencost.CostSummary{
		Available: true, Source: "prometheus", Currency: "USD", Window: "1h",
		TotalHourlyCost: 0.42, TotalStorageCost: ptr(0.02),
		Namespaces: []opencost.NamespaceCost{
			{Name: "shop", HourlyCost: 0.25, CPUCost: 0.15, MemoryCost: 0.08, StorageCost: ptr(0.02)},
			{Name: "kube-system", HourlyCost: 0.12, CPUCost: 0.07, MemoryCost: 0.05, StorageCost: ptr(0.0)},
			{Name: "db", HourlyCost: 0.05, CPUCost: 0.02, MemoryCost: 0.03, StorageCost: nil},
		},
	}
}

func costTrendFixture() opencost.CostTrendResponse {
	now := time.Now().Unix()
	var shop, sys []opencost.CostDataPoint
	for i := int64(0); i < 24; i++ {
		ts := now - (23-i)*3600
		shop = append(shop, opencost.CostDataPoint{Timestamp: ts, Value: 0.2 + float64(i%5)*0.01})
		sys = append(sys, opencost.CostDataPoint{Timestamp: ts, Value: 0.12})
	}
	return opencost.CostTrendResponse{Available: true, Source: "prometheus", Currency: "USD", Range: "24h",
		Series: []opencost.CostTrendSeries{{Namespace: "shop", DataPoints: shop}, {Namespace: "kube-system", DataPoints: sys}}}
}

func costNodesFixture() opencost.NodeCostResponse {
	return opencost.NodeCostResponse{Available: true, Currency: "USD", Nodes: []opencost.NodeCost{
		{Name: "node-a", ProviderID: "gce://proj/us-central1-a/node-a", InstanceType: "e2-standard-4", Region: "us-central1", HourlyCost: 0.134, CPUCost: 0.1, MemoryCost: 0.034},
	}}
}

func costWorkloadsFixture(ns string) opencost.WorkloadCostResponse {
	return opencost.WorkloadCostResponse{Available: true, Currency: "USD", Namespace: ns, Workloads: []opencost.WorkloadCost{
		{Name: "shop-web", Kind: "Deployment", HourlyCost: 0.2, CPUCost: 0.12, MemoryCost: 0.08, Replicas: 3},
		{Name: "shop-debug", Kind: "standalone", HourlyCost: 0.05, CPUCost: 0.03, MemoryCost: 0.02, Replicas: 1},
	}}
}

func TestCostOverview(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1440, 1400)
	if err := h.tt.Click("Cost"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.settle()
	h.wantTexts("the overview", "Cost Insights", "How this works", "ALLOCATED WORKLOAD COST", "~$306.60", "~$10.08/day", "$0.420/hr",
		"projected from last 1h average", "Overview", "Rightsizing", "Allocated workload cost", "CPU ~$175.20/mo", "Memory ~$116.80/mo",
		"Storage ~$14.60/mo", "Cost rate trend", "Namespace Breakdown", "3 namespaces", "shop", "system", "kube-system",
		"~$14.60 / ~$21.90 / storage unknown", "Cluster-wide node capacity cost", "node-a", "e2-standard-4", "(us-central1)",
		"OpenCost metrics")
	h.app.cost.open["shop"] = true
	h.app.loadCostWorkloads("shop")
	h.settle()
	h.wantTexts("the workloads", "shop-web", "3x", "Deployment", "pod", "shop-debug")
}

func TestCostUnavailable(t *testing.T) {
	h := newHarness(t)
	h.api.costSummary = &opencost.CostSummary{Available: false, Reason: opencost.ReasonAccessDenied, Currency: "USD"}
	h.app.showPage(pageCost)
	h.settle()
	h.wantTexts("the unavailable state", "Cost", costDescription, "You do not have access to view cluster cost data", "Back to Dashboard")
}

func TestCostFormat(t *testing.T) {
	for _, c := range []struct {
		v    float64
		cur  string
		want string
	}{{0.42 * 730, "USD", "$306.60"}, {1234.5, "USD", "$1.2k"}, {0.005, "USD", "$0.0050"}, {0.05, "USD", "$0.050"},
		{12, "JPY", "¥12"}, {3.5, "CHF", "CHF 3.50"}, {0, "EUR", "€0.00"}} {
		if got := formatCost(c.v, c.cur); got != c.want {
			t.Errorf("formatCost(%v, %s) = %q, want %q", c.v, c.cur, got, c.want)
		}
	}
	if l := clusterConsoleLink("gke_proj_us-central1_prod"); l == nil || l.url != "https://console.cloud.google.com/kubernetes/clusters/details/us-central1/prod/details?project=proj" {
		t.Errorf("clusterConsoleLink = %+v", l)
	}
	if l := nodeConsoleLink("aws:///us-east-1a/i-0abc"); l == nil || l.url != "https://us-east-1.console.aws.amazon.com/ec2/home?region=us-east-1#InstanceDetails:instanceId=i-0abc" {
		t.Errorf("nodeConsoleLink = %+v", l)
	}
}

func appCostFixture() opencost.ApplicationCostResponse {
	ref := opencost.ApplicationWorkloadRef{Kind: "Deployment", Namespace: "shop", Name: "shop-web"}
	return opencost.ApplicationCostResponse{
		Available: true, Source: "prometheus", Window: "1h", Currency: "USD",
		Totals: opencost.ApplicationCostTotals{HourlyCost: 0.1, CPUCost: 0.06, MemoryCost: 0.04, Replicas: 3,
			CPUUsageAvailable: true, CPUAllocationUse: 42, MemoryUsageAvailable: false},
		Coverage:  opencost.ApplicationCostCoverage{Total: 1, Included: 1},
		Workloads: []opencost.ApplicationWorkloadCost{{ApplicationWorkloadRef: ref, Available: true, Current: &opencost.WorkloadCost{Name: "shop-web", Kind: "deployment", HourlyCost: 0.1, CPUCost: 0.06, MemoryCost: 0.04}}},
	}
}

func appCostTrendFixture() opencost.ApplicationCostTrendResponse {
	t := costTrendFixture()
	ref := opencost.ApplicationWorkloadRef{Kind: "Deployment", Namespace: "shop", Name: "shop-web"}
	return opencost.ApplicationCostTrendResponse{Available: true, Source: "prometheus", Currency: "USD", Range: "24h", WindowTotalCost: 2.4,
		DataPoints: t.Series[0].DataPoints, Series: []opencost.ApplicationCostTrendSeries{{ApplicationWorkloadRef: ref, DataPoints: t.Series[0].DataPoints}},
		Coverage: opencost.ApplicationCostCoverage{Total: 1, Included: 1}}
}

func TestApplicationCostTab(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1600, 1200)
	h.app.showPage(pageApplications)
	h.settle()
	h.app.openApplication("shop/app/shop")
	h.settle()
	h.app.apps.tab = "cost"
	h.settle()
	h.settle()
	h.wantTexts("Application compute cost", "Showing tracked steady-state compute for 1 of 2 workloads. 1 batch or unsupported workload is excluded from this compute view.",
		"SPEND OVER 24H", "~$2.40", "PROJECTED MONTHLY", "~$73.00", "1/2", "1 unsupported", "Workload contributors", "1 tracked", "shop-web",
		"shop-web (Deployment)", "42% allocated use", "Usage unavailable")
}
