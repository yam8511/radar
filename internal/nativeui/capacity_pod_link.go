package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// capPodDemandLink is the Pod overview's bridge into Capacity Demand, offered
// only for a pod the scheduler has not placed: Demand lists nothing else.
func (a *App) capPodDemandLink(c *ui.Context, d *detailState) {
	if d.item.Kind != "Pod" || d.item.CRD || d.read.Resource == nil || !a.home.caps.ok ||
		a.home.caps.data.Karpenter.State != capacityapi.IntegrationAvailable {
		return
	}
	obj := d.read.Resource
	if !capPodAwaitsScheduling(str(obj, "status", "phase"), str(obj, "spec", "nodeName")) {
		return
	}
	p := a.pal()
	label := "Evaluate against Karpenter NodePools →"
	l := ui.Text(c, label).FontSize(12).FontWeight(500).Cursor(ui.CursorPointer).Role(ui.RoleButton).Focusable().Label(label)
	l.TextColor(p.AccentText)
	if l.Hovered() {
		l.Underline().UnderlineOffset(2)
	}
	if l.Clicked() {
		a.capDemandOpen("", "", "", d.namespace+"/"+d.name)
	}
}
