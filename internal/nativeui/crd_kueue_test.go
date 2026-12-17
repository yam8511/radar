package nativeui

import (
	"slices"
	"testing"

	"github.com/skyhook-io/radar/internal/kueuequeues"
	"github.com/skyhook-io/radar/internal/server"
)

func TestKueueKinds(t *testing.T) {
	active := func(status, reason, message string) string {
		return `"conditions":[{"type":"Active","status":"` + status + `","reason":"` + reason + `","message":"` + message + `","observedGeneration":2}]`
	}
	v2 := `"apiVersion":"kueue.x-k8s.io/v1beta2","metadata":{"name":"q","generation":2}`
	cluster, work := kqGroup+"/clusterqueues", kqGroup+"/workloads"
	bkRun(t, []bkCase{
		{name: "stopped on purpose", key: cluster, obj: `{` + v2 + `,"spec":{"stopPolicy":"Hold"},"status":{` + active("False", "Stopped", "Can't admit new workloads: is stopped.") + `}}`,
			status: "Stopped", shows: []string{"reservations are cancelled for Workloads not yet admitted", "| Active | False | Stopped | Can't admit new workloads: is stopped. | 0"}},
		{name: "stopped and broken", key: cluster, obj: `{` + v2 + `,"status":{` + active("False", "Stopped", "Can't admit new workloads: is stopped, references missing ResourceFlavor(s): x.") + `}}`, status: "Stopped", tone: ToneDegraded},
		{name: "stale", key: kqGroup + "/localqueues", obj: `{"metadata":{"generation":3},"status":{` + active("True", "Ready", "") + `}}`, status: "Active (stale)", shows: []string{"generation 2; queue: generation 3"}},
		{name: "quota", key: cluster, obj: `{` + v2 + `,"spec":{"cohortName":"pool","namespaceSelector":{},"resourceGroups":[{"flavors":[{"name":"a100","resources":[{"name":"gpu","nominalQuota":8,"borrowingLimit":4}]}]}]},"status":{"pendingWorkloads":0,"flavorsReservation":[{"name":"a100","resources":[{"name":"gpu","total":"10","borrowed":"2"}]},{"name":"old","resources":[{"name":"cpu","total":"1"}]}]}}`,
			status: "Unknown", cells: map[string]string{"cohort": "pool", "pendingWorkloads": "0", "admittedWorkloads": "-", "flavors": "a100"},
			shows: []string{"| a100 | gpu | 8 | 10 | Not reported |", "Borrowing limit: 4 · Borrowed reservation: 2", "cpu (Not in current configuration)", "All namespaces ({})"}},
		{name: "failed workload", key: work, obj: `{"status":{"conditions":[{"type":"Admitted","status":"True"},{"type":"Finished","status":"True","reason":"Failed","message":"exit 1"}]}}`,
			status: "Failed", tone: ToneUnhealthy, shows: []string{"Workload finished unsuccessfully: exit 1"}},
		{name: "evicted after admission", key: work, obj: `{"spec":{"priorityClassRef":{"name":"high"}},"status":{"conditions":[{"type":"Admitted","status":"True"},{"type":"Evicted","status":"True"}]}}`, status: "Evicted", tone: ToneDegraded, cells: map[string]string{"priority": "high"}},
		{name: "accepted request says what it waits for", key: "autoscaling.x-k8s.io/provisioningrequests",
			obj:    `{"status":{"conditions":[{"type":"Accepted","status":"True","message":"taken"},{"type":"Provisioned","status":"False","message":"waiting for nodes"}]}}`,
			status: "Accepted", shows: []string{"waiting for nodes"}},
	})
}

func TestKueueFlavorReasons(t *testing.T) {
	got := kqAttempts("couldn't assign flavors to pod set main: flavor spot doesn't match node affinity, insufficient unused quota for cpu in flavor on-demand, 2 more needed; couldn't assign flavors to pod set driver: resource gpu unavailable in ClusterQueue")
	want := []kqAttempt{
		{"main", "spot", "", "Node affinity mismatch", "flavor spot doesn't match node affinity"},
		{"main", "on-demand", "cpu", "Not enough unused quota", "insufficient unused quota for cpu in flavor on-demand, 2 more needed"},
		{"driver", "", "gpu", "Resource not in ClusterQueue", "resource gpu unavailable in ClusterQueue"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("attempts = %+v", got)
	}
	if got := kqAttempts("couldn't assign flavors to pod set main: something new"); got != nil {
		t.Errorf("a reason nobody knows was read as %+v", got)
	}
}

func TestKueueEligibility(t *testing.T) {
	for _, tc := range []struct {
		sel    string
		labels map[string]string
		tone   Tone
	}{
		{``, nil, ToneUnhealthy},
		{`"namespaceSelector":{}`, nil, ToneHealthy},
		{`"namespaceSelector":{"matchLabels":{"team":"a"}}`, map[string]string{"team": "a"}, ToneHealthy},
		{`"namespaceSelector":{"matchLabels":{"team":"a"}}`, map[string]string{}, ToneUnhealthy},
		{`"namespaceSelector":{"matchLabels":{"team":"a"}}`, nil, ToneNeutral},
		{`"namespaceSelector":{"matchExpressions":[{"key":"x","operator":"NotIn","values":["b"]}]}`, map[string]string{}, ToneHealthy},
		{`"namespaceSelector":{"matchExpressions":[{"key":"x","operator":"Gt","values":["1"]}]}`, map[string]string{}, ToneNeutral},
	} {
		if text, tone := kqEligible(bkParse(`{"spec":{`+tc.sel+`}}`), tc.labels, "unread"); tone != tc.tone {
			t.Errorf("%s with %v: %q %v", tc.sel, tc.labels, text, tone)
		}
	}
}

func TestKueueMembership(t *testing.T) {
	row := server.KueueQueueWorkload{QueueName: "lq", Membership: []kueuequeues.Kind{kueuequeues.Reservation}, Phase: "finished",
		Submission: &server.KueueQueueSubmission{ClusterQueue: "other"}, Reservation: &server.KueueQueueReservation{ClusterQueue: "cq"}}
	if got := kqMembership(row, false, ""); got != "Reservation recorded here · its LocalQueue lq now points to other" {
		t.Errorf("cluster queue: %q", got)
	}
	if got := kqMembership(row, true, "other"); got != "Reservation recorded in cq · this LocalQueue now points to other" {
		t.Errorf("local queue: %q", got)
	}
}
