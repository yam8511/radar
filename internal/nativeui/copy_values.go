package nativeui

import (
	"github.com/egoist/mygo/ui"
)

func copyCell(g *Grid, row, col int) {
	if g.Copy == nil {
		g.Copy = map[[2]int]bool{}
	}
	g.Copy[[2]int{row, col}] = true
}

func copyValue(c *ui.Context, text string, brief bool) {
	if text == "" {
		return
	}
	ui.Box(c.Key("copy")).Shrink(0).Children(func() {
		if brief {
			setCopyBrief(c, text, "Copy value")
		} else {
			setCopy(c, text, "Copy value")
		}
	})
}

// copyHeader is the strip above a read-only text view that holds its Copy
// button, as the web's code viewer has one in its corner.
func copyHeader(c *ui.Context, text, tip string) {
	if text == "" {
		return
	}
	ui.Row(c.Key("copy-strip")).Shrink(0).Justify(ui.End).Children(func() {
		setCopy(c, text, tip)
	})
}
