package nativeui

import "testing"

func TestPrometheusKinds(t *testing.T) {
	binding := func(status, reason, seen string) string {
		return `{"conditions":[{"type":"Accepted","status":"` + status + `","reason":"` + reason + `","observedGeneration":` + seen + `}]}`
	}
	obj := func(bindings string) string {
		return `{"metadata":{"generation":3},"spec":{"endpoints":[{"port":"web"}]},"status":{"bindings":[` + bindings + `]}}`
	}
	const key = "monitoring.coreos.com/servicemonitors"
	bkRun(t, []bkCase{
		{name: "nobody answered", key: key, obj: obj(""), status: "Not assessed", cells: map[string]string{"endpoints": "1"}},
		{name: "an earlier generation is no answer", key: key, obj: obj(binding("True", "", "2")), status: "Not assessed"},
		{name: "accepted", key: key, obj: obj(binding("True", "", "3")), status: "Accepted", tone: ToneHealthy},
		{name: "rejected by one of two", key: key, obj: obj(binding("True", "", "3") + "," + binding("False", "Bad", "3")), status: "Accepted by 1/2", tone: ToneDegraded},
		{name: "unknown to one of two", key: key, obj: obj(binding("True", "", "3") + "," + binding("Unknown", "", "3")), status: "Accepted by 1/2"},
		{name: "rejected by all", key: key, obj: obj(binding("False", "InvalidConfiguration", "3")), status: "InvalidConfiguration", tone: ToneUnhealthy},
	})
}
