package nativeui

import "testing"

func TestOpenTelemetryKinds(t *testing.T) {
	const key = "opentelemetry.io/opentelemetrycollectors"
	ready := func(status, reason string) string {
		return `"conditions":[{"type":"Ready","status":"` + status + `","reason":"` + reason + `"}]`
	}
	bkRun(t, []bkCase{
		{name: "unmanaged", key: key, obj: `{"spec":{"managementState":"unmanaged"},"status":{` + ready("False", "x") + `}}`, status: "Unmanaged"},
		{name: "stale", key: key, obj: `{"metadata":{"generation":4},"status":{"observedGeneration":3,` + ready("True", "") + `}}`, status: "Status stale"},
		{name: "reconciled is not running", key: key, obj: `{"status":{` + ready("True", "") + `}}`, status: "Reconciled"},
		{name: "failed", key: key, obj: `{"status":{` + ready("False", "ReconcileFailed") + `}}`, status: "Reconcile failed", tone: ToneUnhealthy},
		{name: "could not update its status", key: key, obj: `{"status":{` + ready("False", "StatusUpdateFailed") + `}}`, status: "Status unavailable"},
	})
}
