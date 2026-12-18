package nativeui

import (
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/health"
)

func TestAlertToneSitsBetweenDegradedAndUnhealthy(t *testing.T) {
	if !(ToneDegraded < ToneAlert && ToneAlert < ToneUnhealthy) {
		t.Fatal("alert must rank between degraded and unhealthy")
	}
	if _, ok := statusBadges[ToneAlert]; !ok {
		t.Error("no badge colors for alert")
	}
	if levelTone(health.Level("alert")) != ToneAlert {
		t.Error("the alert health level reads as another tone")
	}
	if got := healthWord("", ToneAlert); got != "Alert" {
		t.Errorf("health word %q", got)
	}
}

func TestKueueLocalQueueHeaderFollowsAStoppedParent(t *testing.T) {
	cond := func(status, reason, message string, gen int) map[string]any {
		return map[string]any{"type": "Active", "status": status, "reason": reason, "message": message, "observedGeneration": float64(gen)}
	}
	local := map[string]any{"metadata": map[string]any{"name": "team", "generation": float64(2)}, "spec": map[string]any{"clusterQueue": "gpu"},
		"status": map[string]any{"conditions": []any{cond("False", "ClusterQueueIsInactive", "Can't submit new workloads to clusterQueue", 2)}}}
	stopped := map[string]any{"metadata": map[string]any{"name": "gpu", "generation": float64(4)},
		"status": map[string]any{"conditions": []any{cond("False", "Stopped", "Can't admit new workloads: is stopped.", 4)}}}
	broken := map[string]any{"metadata": map[string]any{"name": "gpu", "generation": float64(4)},
		"status": map[string]any{"conditions": []any{cond("False", "FlavorNotFound", "flavor missing", 4)}}}

	own, ownTone := kqLocalStatus(local)
	if ownTone != ToneAlert {
		t.Fatalf("own tone %v", ownTone)
	}
	for _, tc := range []struct {
		name    string
		queue   kqRead
		tone    Tone
		neutral bool
	}{
		{"parent stopped", kqRead{obj: stopped}, ToneNeutral, true},
		{"parent broken", kqRead{obj: broken}, ToneAlert, false},
		{"parent loading", kqRead{loading: true}, ToneNeutral, false},
		{"parent denied", kqRead{denied: true}, ToneAlert, false},
	} {
		text, tone, neutral := kqLocalHeader(local, tc.queue)
		if text != own || tone != tc.tone || neutral != tc.neutral {
			t.Errorf("%s: %q %v %v", tc.name, text, tone, neutral)
		}
	}
	stale := map[string]any{"metadata": map[string]any{"name": "gpu", "generation": float64(5)}, "status": stopped["status"]}
	if _, _, neutral := kqLocalHeader(local, kqRead{obj: stale}); neutral {
		t.Error("a stale parent report softened the alert")
	}
}

func TestAlertToneOnSeverityAndTermination(t *testing.T) {
	for sev, want := range map[string]Mark{
		"critical": {Text: "critical", Tone: ToneUnhealthy}, "High": {Text: "High", Tone: ToneAlert},
		"medium": {Text: "medium", Tone: ToneDegraded}, "low": {Text: "low", Hue: "blue"}, "info": {Text: "info"},
	} {
		if got := policySeverityMark(sev); got != want {
			t.Errorf("%s: %+v", sev, got)
		}
	}
	card := policyReportCard(map[string]any{"policy": "p", "result": "fail", "severity": "high"})
	if card.Sub != "" || len(card.Marks) != 1 || card.Marks[0].Tone != ToneAlert {
		t.Errorf("policy result card %+v", card)
	}
	r := &Row{cells: map[string]listCell{}}
	trivyCells(map[string]any{"report": map[string]any{"summary": map[string]any{"highCount": float64(2), "mediumCount": float64(1)}}}, r, time.Time{})
	if r.cells["high"].ink != inkAlert || r.cells["medium"].ink != inkWarn {
		t.Errorf("trivy inks high %v medium %v", r.cells["high"].ink, r.cells["medium"].ink)
	}
}
