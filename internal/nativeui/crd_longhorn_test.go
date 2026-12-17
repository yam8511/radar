package nativeui

import (
	"errors"
	"testing"
)

func TestLonghorn(t *testing.T) {
	runInfraCases(t, []infraCase{
		{name: "degraded and stuck", kind: "longhorn.io/volumes", status: "Degraded", tone: ToneDegraded, alerts: "Degraded for 2h", shows: []string{"can't place a new one", "10 GiB"},
			obj: `{"kind":"Volume","spec":{"size":"10737418240"},"status":{"robustness":"degraded","lastDegradedAt":"2026-11-30T22:00:00Z","conditions":[{"type":"Scheduled","status":"False"}]}}`},
		{name: "detached", kind: "longhorn.io/volumes", status: "Detached", obj: `{"kind":"Volume","status":{"state":"detached","robustness":"unknown"}}`},
		{name: "faulted", kind: "longhorn.io/volumes", status: "Faulted", tone: ToneUnhealthy, alerts: "Faulted", obj: `{"kind":"Volume","status":{"robustness":"faulted"}}`},
	})
}

func TestLonghornReplicas(t *testing.T) {
	vol := infraJSON(t, `{"metadata":{"name":"v"},"spec":{"numberOfReplicas":3},"status":{"robustness":"degraded","kubernetesStatus":{"namespace":"shop","pvcName":"data"}}}`)
	engine := infraJSON(t, `{"spec":{"volumeName":"v"},"status":{"replicaModeMap":{"a":"RW","b":"WO"},"currentReplicaAddressMap":{"b":"10.0.0.2:1"},
		"rebuildStatus":{"tcp://10.0.0.2:1":{"isRebuilding":true,"progress":40}}}}`)
	for name, c := range map[string]struct {
		facts        longhornFacts
		shows, hides []string
	}{
		"rebuilding":  {longhornFacts{engine: engine, recorded: true}, []string{"1 of 3", "b: rebuilding, 40%", "shop/data"}, nil},
		"hidden name": {longhornFacts{engine: engine}, nil, []string{"shop/data"}},
		"no engine":   {longhornFacts{complete: true}, []string{"? of 3 (Engine not running)"}, nil},
		"unread":      {longhornFacts{engineErr: errors.New("boom")}, []string{"? of 3", "Could not check"}, []string{"not running"}},
	} {
		_, text := infraText(t, longhornLiveSections(vol, c.facts, infraNow))
		t.Run(name, func(t *testing.T) { infraContains(t, text, c.shows, c.hides) })
	}

	other := infraJSON(t, `{"spec":{"volumeName":"v","active":true}}`)
	if e, unknown := longhornEngine([]map[string]any{engine, other}, "v"); unknown || str(e, "status", "replicaModeMap") != "" || dig(e, "spec", "active") != true {
		t.Error("a migrating volume must use its active engine")
	}
	if _, unknown := longhornEngine([]map[string]any{engine, engine}, "v"); !unknown {
		t.Error("two engines without a current one must be unknown")
	}
}
