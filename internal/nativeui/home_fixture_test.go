package nativeui

import "time"

// busyHome is a cluster with something to say on most cards.
func busyHome() map[string]any {
	node := func(name, bucket string, cpu float64) map[string]any {
		return map[string]any{"name": name, "bucket": bucket, "cpuPercent": cpu, "memoryPercent": cpu + 10}
	}
	return map[string]any{
		"cluster": map[string]any{"name": "gke_acme-prod_us-east1_prod-east", "platform": "gke", "version": "v1.31.4-gke.1", "upgradeReviewedThrough": "1.34", "connected": true},
		"health":  map[string]any{"healthy": 212, "warning": 3, "error": 1, "warningEvents": 14},
		"resourceCounts": map[string]any{
			"pods":         map[string]any{"total": 216, "running": 212},
			"deployments":  map[string]any{"total": 60, "available": 55, "unavailable": 2, "scaledToZero": 3},
			"statefulSets": map[string]any{"total": 9, "ready": 9}, "daemonSets": map[string]any{"total": 7, "ready": 6, "unready": 1},
			"services": 84, "ingresses": 3, "gateways": 1, "routes": 12, "namespaces": 21,
			"nodes": map[string]any{"total": 9, "ready": 8, "cordoned": 1}, "pvcs": map[string]any{"total": 14, "bound": 13, "pending": 1},
		},
		"trafficSummary": map[string]any{"source": "hubble"},
		"metrics": map[string]any{"usageAvailable": true,
			"cpu":    map[string]any{"usageMillis": 21000, "requestsMillis": 46000, "capacityMillis": 72000},
			"memory": map[string]any{"usageMillis": 120000, "requestsMillis": 180000, "capacityMillis": 295000}},
		"nodePools": map[string]any{"poolCount": 2, "podsAllocatable": 990, "unhealthy": 1, "pools": []any{
			map[string]any{"id": "gke-nodepool/default", "name": "default", "source": "label", "instanceTypes": []string{"e2-standard-8"}, "instanceTypeCount": 1, "versions": []string{"1.31"}, "pressure": 1, "unhealthy": 1,
				"counts": map[string]any{"total": 4, "ready": 3, "cordoned": 1}, "cpuAllocatableMillis": 32000, "memoryAllocatableMiB": 131000, "cpuUsageMillis": 9000, "memoryUsageMiB": 60000,
				"nodes": []any{node("n1", "ready", 20), node("n2", "ready", 34), node("n3", "cordoned", 3), map[string]any{"name": "n4", "bucket": "ready", "pressure": true}}},
			map[string]any{"id": "gke-nodepool/batch", "name": "batch", "source": "label", "instanceTypes": []string{"n2-standard-8"}, "instanceTypeCount": 1, "versions": []string{"1.30"},
				"counts": map[string]any{"total": 5, "ready": 5}, "cpuAllocatableMillis": 40000, "memoryAllocatableMiB": 164000, "cpuUsageMillis": 12000, "memoryUsageMiB": 60000},
		}},
		"certificateHealth":     map[string]any{"total": 18, "healthy": 15, "warning": 2, "critical": 1, "certManager": 18, "soonest": []any{map[string]any{"namespace": "web", "name": "shop-tls", "daysLeft": 4}}},
		"networkPolicyCoverage": map[string]any{"totalPolicies": 4, "coveredWorkloads": 22, "coveredWorkloadsIfStaged": 22, "totalWorkloads": 76},
		"audit": map[string]any{"passing": 1840, "warning": 211, "danger": 38, "categories": map[string]any{
			"Security": map[string]any{"danger": 30, "warning": 90, "passing": 800}, "Reliability": map[string]any{"danger": 8, "warning": 121, "passing": 900}}},
	}
}

func busyChanges() []TimelineEvent {
	now := time.Now()
	ev := func(id, kind, name, typ string, age time.Duration) TimelineEvent {
		return TimelineEvent{ID: id, Kind: kind, Name: name, Namespace: "web", EventType: typ, Timestamp: now.Add(-age), Source: "informer"}
	}
	return []TimelineEvent{ev("1", "Deployment", "checkout-service-spoke-a", "update", time.Minute), ev("2", "ConfigMap", "flags", "add", 6*time.Minute),
		ev("3", "Deployment", "checkout-service-spoke-a", "add", 9*time.Minute), ev("4", "Service", "old-api", "delete", 11*time.Minute), ev("5", "Deployment", "web", "update", 14*time.Minute), ev("6", "CronJob", "nightly", "update", 3*time.Hour)}
}

func showBusyHome(h *harness) {
	h.route("/api/dashboard", busyHome())
	h.route("/api/prometheus/status", map[string]any{"connected": true})
	h.app.setKind(pageHome)
	h.settle()
	h.until("the cards", func() bool {
		v := h.app.home
		return v.dash.ok && v.issueList.ok && v.helm.ok && v.apps.ok && v.cost.ok && v.prom.ok && v.changes.ok
	})
	h.app.home.changes.events = busyChanges()
	h.settle()
	h.settle()
}
