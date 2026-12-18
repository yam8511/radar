package nativeui

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestSavingChecksSettingsRefreshesTheHomeCard(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHome)
	h.settle()
	h.until("the summary", func() bool { return h.app.home.dash.ok })
	before := h.api.hits("/api/dashboard")
	h.answer("PUT /api/settings/audit", func(body string) (int, any) { return http.StatusOK, json.RawMessage(body) })
	h.app.saveAuditSettings(chkSettings{DisabledChecks: []string{"probes"}}, nil)
	h.until("the save", func() bool { return !h.app.audit.saving })
	h.settle()
	h.until("the summary read again", func() bool { return h.api.hits("/api/dashboard") > before })
}
