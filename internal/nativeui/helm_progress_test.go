package nativeui

import (
	"net/http"
	"testing"
)

// sseEvents is an answer the fake API sends as an event stream, one JSON
// object per event.
type sseEvents []string

func TestHelmUpgradeShowsWhatHelmReports(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	h.answer("POST /api/helm/releases/default/web/upgrade-stream", func(string) (int, any) {
		return http.StatusOK, sseEvents{
			`{"type":"progress","phase":"downloading","message":"Fetching web 1.3.0"}`,
			`{"type":"progress","phase":"upgrading","message":"Waiting for resources"}`,
			`{"type":"error","message":"timed out waiting for the condition"}`,
		}
	})
	h.app.openUpgrade(r)
	h.until("the versions", func() bool { return r.upgrade != nil && !r.upgrade.loading })
	h.app.previewUpgrade(r)
	h.until("the review", func() bool { return r.upgrade.review != nil })
	rv := r.upgrade.review
	h.app.applyReview(r, rv)
	h.until("the upgrade", func() bool { return !rv.busy })
	h.settle()
	h.wantTexts("the failed upgrade", "downloading", "Fetching web 1.3.0", "upgrading", "Waiting for resources", "error", "timed out waiting for the condition")
	h.wantNoTexts("the failed upgrade", "Successfully upgraded to 1.3.0", "Nothing was applied")
	if r.upgrade == nil {
		t.Fatal("a failed upgrade closed its dialog")
	}

	h.answer("POST /api/helm/releases/default/web/upgrade-stream", func(string) (int, any) {
		return http.StatusOK, sseEvents{`{"type":"progress","phase":"upgrading","message":"Applying"}`, `{"type":"complete"}`}
	})
	h.app.applyReview(r, rv)
	h.until("the second upgrade", func() bool { return rv.finished })
	h.settle()
	h.wantTexts("the upgrade", "Applying", "complete", "Successfully upgraded to 1.3.0")
	h.wantNoTexts("the upgrade", "timed out waiting for the condition")
	h.until("the dialog closing", func() bool { return r.upgrade == nil })
}

func TestHelmStreamCutShortIsAFailure(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	h.answer("POST /api/helm/releases/default/web/rollback-stream", func(string) (int, any) {
		return http.StatusOK, sseEvents{`{"type":"progress","phase":"rollback","message":"Rolling back"}`}
	})
	r.rollback = &helmRollback{revision: 2, open: true}
	h.settle()
	h.wantTexts("the review", "Roll back web to revision 2?", "Helm re-applies revision 2's manifest as a new revision. Objects the current revision added are removed.")
	h.click("Roll back to 2")
	h.until("the rollback", func() bool { return r.rollback != nil && !r.rollback.busy && len(r.rollback.steps) == 2 })
	h.settle()
	h.wantTexts("the cut-short rollback", "Rolling back", "Rollback failed: stream ended before completion. Radar stopped reporting before the rollback finished; check the release before trying again.")
	h.wantNoTexts("the progress", "Helm re-applies revision 2's manifest as a new revision. Objects the current revision added are removed.")
}

func TestHelmRollbackRefusedBeforeTheStream(t *testing.T) {
	h := openWebRelease(t)
	r := h.app.helm.open
	h.answer("POST /api/helm/releases/default/web/rollback-stream", func(string) (int, any) {
		return http.StatusForbidden, map[string]any{"error": "helm write is not allowed"}
	})
	r.rollback = &helmRollback{revision: 2, open: true}
	h.settle()
	h.click("Roll back to 2")
	h.until("the refusal", func() bool { return r.rollback != nil && r.rollback.err != nil })
	h.settle()
	h.wantTexts("the refusal", "error", "helm write is not allowed")
}
