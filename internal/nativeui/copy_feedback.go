package nativeui

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// copiedBrief is how long the web's quick copy buttons (copy name, copy
// error, a command, a ConfigMap value, a schema path) say "Copied"; its
// other copy buttons, as setCopy's, say it for 2 s.
const copiedBrief = 1500 * time.Millisecond

// setCopyBrief is setCopy whose check mark goes back to the copy icon after
// copiedBrief. The feedback is an animation of the button, so it ends with
// the button: a screen closed meanwhile leaves nothing pending.
func setCopyBrief(c *ui.Context, text, tip string) bool {
	b := ui.ButtonBase(c)
	if b.Clicked() {
		c.WriteClipboard(text)
		b.Jump("copied", 1)
	}
	copied := b.AnimateTo("copied", 0, ui.Animation{Duration: copiedBrief}) > 0
	icon, title := lucide.Copy(), "Copy"
	if copied {
		icon, title = lucide.Check(), "Copied"
	}
	return action.StyleActionIcon(c, b, icon, action.ActionIconProps{Size: theme.Small, Title: title, Active: copied}).Tooltip(tip).Clicked()
}

// copiedLeft is how much longer a copy made at `at` says "Copied", asking
// for the frame that ends it.
func copiedLeft(c *ui.Context, at time.Time, d time.Duration) bool {
	if at.IsZero() {
		return false
	}
	left := d - c.Now().Sub(at)
	if left <= 0 {
		return false
	}
	c.After(left)
	return true
}
