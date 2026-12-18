package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// capacityPage is the web UI's CapacityView: one screen at a time, no tab
// chrome; the screen a link opened is the page.
func (a *App) capacityPage(c *ui.Context, tk *theme.Tokens) {
	v := a.capacity
	p := a.pal()
	ui.Column(c.Key("capacity:" + v.screen + ":" + v.pool)).Fill().MinHeight(0).MinWidth(0).Background(p.Base).Children(func() {
		switch {
		case v.pool != "":
			a.capacityPoolPage(c, tk)
		case v.screen == capTabDemand:
			a.capacityDemand(c, tk)
		case v.screen == capTabActivity:
			a.capActivityScreen(c, tk)
		default:
			a.capOverviewScreen(c, tk)
		}
	})
}

// capScrollable is the web UI's ScrollableContent: the screen's scroller,
// its body padded and at most 1760 wide.
func capScrollable(c *ui.Context, s *ui.ScrollState, body func()) ui.Element {
	w, _ := c.Size()
	padX := cond(w >= 1280, float32(28), 20)
	return ui.Scroll(c.Key("cap-scroll")).TrackScroll(s).Grow(1).Basis(0).MinHeight(0).MarginTop(8).Children(func() {
		ui.Column(c).Padding(12, padX, 20, padX).Gap(20).MaxWidth(1760).FillWidth().AlignSelf(ui.Center).MinWidth(0).Children(body)
	})
}

// capCrumb is a spoke's "← Capacity" link back to the Overview.
func (a *App) capCrumb(c *ui.Context, p *palette) {
	if capLink(c.Key("crumb"), p, "← Capacity", "") {
		a.capacityGo(capTabOverview)
	}
}
