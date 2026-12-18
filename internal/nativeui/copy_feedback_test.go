package nativeui

import (
	"net/http"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestBriefCopyGoesBackAfterTheWebDelay(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/services", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"etcd timeout"}`))
	})
	h.app.setKind("services")
	h.settle()
	h.wantTexts("the failure", "Could not list services")
	h.click("Copy")
	if got := h.tt.Clipboard(); got != "etcd timeout" {
		t.Errorf("copied %q", got)
	}
	button := func(label string) bool { _, ok := h.tt.AccessByRole(ui.RoleButton, label); return ok }
	if !button("Copied") {
		t.Fatal("no Copied after the click")
	}
	h.tt.Advance(copiedBrief - 200*time.Millisecond)
	h.tt.Frame()
	if !button("Copied") {
		t.Error("Copied went before 1.5 s")
	}
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	if button("Copied") || !button("Copy") {
		t.Error("Copied stayed past 1.5 s")
	}
}
