package nativeui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func forwardFixture(edit func(map[string]any)) map[string]any {
	f := map[string]any{
		"id": "pf-9", "namespace": "shop", "podName": "web-abc", "podPort": 8080, "serviceName": "web", "servicePort": 80,
		"localPort": 4000, "listenAddress": "127.0.0.1", "status": "running",
	}
	if edit != nil {
		edit(f)
	}
	return f
}

func (h *harness) setForwards(f ...map[string]any) {
	h.api.mu.Lock()
	h.api.forwards = f
	h.api.mu.Unlock()
	h.app.refreshForwards()
	h.settle()
}

func TestForwardsPanelOpensForANewForwardAndClosesItself(t *testing.T) {
	h := newHarness(t)
	h.wantNoTexts("a window without forwards", "Port Forwards")
	h.setForwards(forwardFixture(nil))
	h.wantTexts("the panel", "Port Forwards", "web", "shop · 80 → 8080", "localhost:4000")
	h.tt.Advance(3 * time.Second)
	if !h.app.fwd.open {
		t.Fatal("closed too early")
	}
	h.tt.Advance(2 * time.Second)
	if h.app.fwd.open {
		t.Fatal("a panel that opened by itself stayed open")
	}
	h.click("1 active port forward")
	h.tt.Advance(time.Minute)
	if !h.app.fwd.open {
		t.Fatal("a panel the user opened closed by itself")
	}
	h.setForwards()
	h.wantNoTexts("after the last forward ended", "Port Forwards")
}

func TestForwardsPanelStaysUnderThePointer(t *testing.T) {
	h := newHarness(t)
	h.setForwards(forwardFixture(nil))
	r, ok := h.tt.Find("shop · 80 → 8080")
	if !ok {
		t.Fatal("no panel")
	}
	h.tt.Move(r.X+5, r.Y+5)
	h.tt.Advance(10 * time.Second)
	if !h.app.fwd.open {
		t.Fatal("closed under the pointer")
	}
	h.tt.Move(5, 800)
	h.tt.Advance(time.Second)
	if !h.app.fwd.open {
		t.Fatal("closed at once when the pointer left")
	}
	h.tt.Advance(time.Second)
	if h.app.fwd.open {
		t.Fatal("stayed open after the pointer left")
	}
}

func TestForwardChangesStartItAgainThroughItsService(t *testing.T) {
	h := newHarness(t)
	h.setForwards(forwardFixture(nil))
	h.click("Allow access from other machines")
	h.settle()
	w := h.postsOf("/api/portforwards")
	if len(w) != 1 || h.api.forwards[0]["listenAddress"] != "0.0.0.0" {
		t.Fatalf("posts %+v, forwards %+v", w, h.api.forwards)
	}
	for _, want := range []string{`"serviceName":"web"`, `"podPort":80,`, `"localPort":4000`} {
		if !strings.Contains(string(w[0].body), want) {
			t.Errorf("sent %s, want %s", w[0].body, want)
		}
	}
	if strings.Contains(string(w[0].body), "podName") {
		t.Errorf("a forward to a service named its pod: %s", w[0].body)
	}
	h.wantTexts("the row", "0.0.0.0:4000")
}

func TestForwardLocalPortIsEditedInPlace(t *testing.T) {
	h := newHarness(t)
	h.setForwards(forwardFixture(nil))
	h.click("Change local port 4000")
	h.tt.Frame()
	h.tt.Type("99999")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.wantTexts("a bad port", "Invalid port. It must be a number between 1 and 65535.")
	if len(h.postsOf("/api/portforwards")) != 0 {
		t.Fatal("a bad port was sent")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.fwd.editing != "" || !h.app.fwd.open {
		t.Fatalf("Escape: editing %q, panel open %v", h.app.fwd.editing, h.app.fwd.open)
	}
	h.click("Change local port 4000")
	h.tt.Frame()
	h.tt.Type("4100")
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	h.wantTexts("the new port", "localhost:4100", "Port forward updated. Now listening on localhost:4100")
}

func TestLostForwardIsSaid(t *testing.T) {
	h := newHarness(t)
	h.setForwards(forwardFixture(nil))
	h.api.answers = map[string]func(string) (int, any){
		"POST /api/portforwards": func(string) (int, any) { return 500, map[string]any{"error": "no running pods"} },
	}
	h.click("Allow access from other machines")
	h.settle()
	h.wantTexts("the failure", "Port forward lost. The one on port 4000 (localhost) was stopped, but starting it again as network failed: no running pods")
}

func TestFailedForwardIsRetriedEvenWhenAlreadyGone(t *testing.T) {
	h := newHarness(t)
	h.setForwards(forwardFixture(func(f map[string]any) { f["status"], f["error"] = "error", "lost connection to pod" }))
	h.wantTexts("the row", "Failed", "lost connection to pod", "1 failed")
	h.wantNoTexts("a failed forward", "localhost:4000")
	h.api.answers = map[string]func(string) (int, any){
		"DELETE /api/portforwards/pf-9": func(string) (int, any) { return http.StatusNotFound, map[string]any{"error": "not found"} },
	}
	h.click("Retry")
	h.settle()
	if len(h.postsOf("/api/portforwards")) != 1 {
		t.Fatal("not started again")
	}
	h.wantTexts("the result", "Port forward restarted. Now listening on localhost:4000")
}

func TestPortsTabCanListenOnAllInterfaces(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.click("Ports")
	h.settle()
	h.click("all interfaces")
	h.tt.Frame()
	h.click("Forward 8080")
	h.settle()
	w := h.postsOf("/api/portforwards")
	if len(w) != 1 || !strings.Contains(string(w[0].body), `"listenAddress":"0.0.0.0"`) {
		t.Fatalf("sent %+v", w)
	}
}
