package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// capPodDemandLink is the Pod overview's bridge into Capacity Demand, offered
// only for a pod the scheduler has not placed: Demand lists nothing else. A
// workload gets its own wording, offered while one of its pods waits.
func (a *App) capPodDemandLink(c *ui.Context, d *detailState) {
	if d.item.CRD || d.read.Resource == nil || !a.home.caps.ok ||
		a.home.caps.data.Karpenter.State != capacityapi.IntegrationAvailable {
		return
	}
	if d.item.Kind != "Pod" {
		a.capWorkloadDemandLink(c, d)
		return
	}
	obj := d.read.Resource
	if !capPodAwaitsScheduling(str(obj, "status", "phase"), str(obj, "spec", "nodeName")) {
		return
	}
	if capDemandLinkText(c, a.pal(), "Evaluate against Karpenter NodePools →") {
		a.capDemandOpen("", "", "", d.namespace+"/"+d.name)
	}
}

// capWorkloadDemandLink is WorkloadView's link, filtered to the workload as
// its owner.
func (a *App) capWorkloadDemandLink(c *ui.Context, d *detailState) {
	if d.item.CRD || !podWorkloads[d.item.Kind] || d.facts == nil || !a.home.caps.ok ||
		a.home.caps.data.Karpenter.State != capacityapi.IntegrationAvailable || !capWorkloadAwaitsCapacity(d.facts.pods) {
		return
	}
	if capDemandLinkText(c, a.pal(), "Evaluate pending pods against Karpenter NodePools →") {
		a.capDemandOpen("", "", d.namespace+"/"+d.item.Kind+"/"+d.name, "")
	}
}

// capWorkloadAwaitsCapacity is workloadPodAwaitsScheduling over the
// workload's pods.
func capWorkloadAwaitsCapacity(pods []podInfo) bool {
	for _, p := range pods {
		if capPodAwaitsScheduling(p.Phase, p.NodeName) {
			return true
		}
	}
	return false
}

func capDemandLinkText(c *ui.Context, p *palette, label string) bool {
	l := ui.Text(c, label).FontSize(12).FontWeight(500).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label)
	l.TextColor(p.AccentText)
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	return l.Clicked()
}
