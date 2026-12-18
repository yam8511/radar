package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// kqNeutralBadge is the web's "neutral" status (sky), which the native tone
// set has no tone for: ToneNeutral draws the web's grey "unknown".
var kqNeutralBadge = tailwindBadge(0xe0f2fe, 0x0369a1, 0x7dd3fc, 0x0c4a6e, 0x7dd3fc, 0x0c4a6e)

// kqLocalHeader is a LocalQueue's header badge: its own report, toned by the
// ClusterQueue it names as its detail is. A LocalQueue inactive only because
// its ClusterQueue was stopped on purpose reads neutral; while that read is
// in flight, an inactive-parent alert reads unknown rather than flashing.
func kqLocalHeader(local map[string]any, queue kqRead) (string, Tone, bool) {
	text, tone := kqLocalStatus(local)
	if kqParentStopped(local, queue.obj) {
		return text, ToneNeutral, true
	}
	if queue.loading && tone == ToneAlert && str(conditionOf(local, "Active"), "reason") == "ClusterQueueIsInactive" {
		return text, ToneNeutral, false
	}
	return text, tone, false
}

func (a *App) kqLocalBadge(c *ui.Context, d *detailState) bool {
	if d.item.Group != kqGroup || d.item.Resource != "localqueues" || d.read.Resource == nil {
		return false
	}
	var queue kqRead
	if name := str(d.read.Resource, "spec", "clusterQueue"); name != "" {
		queue = kqReadOf(kqState(d).get(a, "clusterqueues", kqGroup, "", name))
	}
	text, tone, neutral := kqLocalHeader(d.read.Resource, queue)
	ui.Row(c.Key("status")).Shrink(0).Children(func() {
		if !neutral {
			statusTag(c, text, tone)
			return
		}
		colors := kqNeutralBadge[0]
		if theme.TokensOf(c).Dark {
			colors = kqNeutralBadge[1]
		}
		ui.Text(c, text).FontSize(12).FontWeight(500).LineHeight(20.0/12).Padding(2, 8).Radius(6).
			Background(colors.bg).TextColor(colors.fg).Border(0.5, colors.border).SingleLine().Shrink(0)
	})
	return true
}
