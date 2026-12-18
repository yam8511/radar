package nativeui

import (
	"testing"

	"github.com/skyhook-io/radar/pkg/capacityapi"
)

func TestCapWorkloadAwaitsCapacity(t *testing.T) {
	for _, tc := range []struct {
		name string
		pods []podInfo
		want bool
	}{
		{"no pods", nil, false},
		{"pending without a node", []podInfo{{Phase: "Running", NodeName: "a"}, {Phase: "Pending"}}, true},
		{"pending with a node", []podInfo{{Phase: "Pending", NodeName: "a"}}, false},
		{"running", []podInfo{{Phase: "Running"}}, false},
	} {
		if got := capWorkloadAwaitsCapacity(tc.pods); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCapWorkloadDemandLink(t *testing.T) {
	const link = "Evaluate pending pods against Karpenter NodePools →"
	h := webDeployment(t)
	h.app.home.caps.ok = true
	h.app.home.caps.data.Karpenter.State = capacityapi.IntegrationAvailable
	h.app.setFull(true)
	h.settle()
	h.wantNoTexts("every pod placed", link)

	h.route("/api/workloads/deployments/default/web/pods", map[string]any{"pods": []any{
		map[string]any{"name": "web-1", "phase": "Running", "nodeName": "a"},
		map[string]any{"name": "web-2", "phase": "Pending"},
	}})
	h.app.loadFacts(h.app.detail)
	h.settle()
	h.wantTexts("a pod waiting", link)
	h.click(link)
	if h.app.page != pageCapacity || h.app.capacity.screen != capTabDemand || h.app.capB().owner != "default/Deployment/web" {
		t.Errorf("page %q, screen %q, owner %q", h.app.page, h.app.capacity.screen, h.app.capB().owner)
	}
}
