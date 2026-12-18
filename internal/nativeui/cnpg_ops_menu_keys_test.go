package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func (h *harness) key(k ui.Key) {
	h.t.Helper()
	h.tt.TypeKey(0, k, "")
	h.settle()
}

func TestCNPGClusterMenuKeys(t *testing.T) {
	h := pgOpsPage(t)
	h.until("the header", func() bool { return h.tt.HasText("Switchover") })

	h.click("More cluster actions")
	h.key(ui.KeyEscape)
	if h.app.cnpgOps.headerMenu != "" || h.tt.HasText("Restart every instance, one at a time") {
		t.Fatal("Escape left the menu open")
	}

	h.click("More cluster actions")
	h.key(ui.KeyEnd)
	h.key(ui.KeyUp)
	h.key(ui.KeyEnter)
	if h.app.cnpgOps.dl != nil || h.app.cnpgOps.headerMenu == "" {
		t.Fatalf("Enter on the blocked Restore chose it: %+v", h.app.cnpgOps.dl)
	}
	h.key(ui.KeyDown)
	h.key(ui.KeyDown)
	h.key(ui.KeyDown)
	h.key(ui.KeyEnter)
	if dl := h.app.cnpgOps.dl; dl == nil || dl.verb != "reload" {
		t.Fatalf("Down past the end wraps to the top and on to Reload; opened %+v", dl)
	}
	if h.app.cnpgOps.headerMenu != "" {
		t.Error("choosing left the menu open")
	}
}
