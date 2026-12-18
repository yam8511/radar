package nativeui

import (
	"testing"

	"github.com/skyhook-io/radar/pkg/capacityapi"
)

func TestCapPodDemandLink(t *testing.T) {
	pod := func(name, phase, node string) map[string]any {
		return map[string]any{"resource": map[string]any{"kind": "Pod", "apiVersion": "v1",
			"metadata": map[string]any{"name": name, "namespace": "web"},
			"spec":     map[string]any{"nodeName": node},
			"status":   map[string]any{"phase": phase}}}
	}
	const link = "Evaluate against Karpenter NodePools →"
	h := newHarness(t)
	h.route("/api/resources/pods/web/waiting", pod("waiting", "Pending", ""))
	h.route("/api/resources/pods/web/placed", pod("placed", "Pending", "node-a"))
	h.app.home.caps.ok = true
	h.app.home.caps.data.Karpenter.State = capacityapi.IntegrationAvailable

	h.app.openDetail(KindItem{Resource: "pods", Kind: "Pod"}, "web", "placed")
	h.settle()
	h.wantTexts("a scheduled pod", "placed")
	h.wantNoTexts("a scheduled pod", link)

	h.app.openDetail(KindItem{Resource: "pods", Kind: "Pod"}, "web", "waiting")
	h.settle()
	h.wantTexts("an unscheduled pod", link)
	h.click(link)
	if h.app.page != pageCapacity || h.app.capacity.screen != capTabDemand || h.app.capB().pod != "web/waiting" {
		t.Errorf("page %q, screen %q, pod %q", h.app.page, h.app.capacity.screen, h.app.capB().pod)
	}
}
