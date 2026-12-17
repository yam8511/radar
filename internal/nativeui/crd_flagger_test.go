package nativeui

import "testing"

func TestFlaggerKinds(t *testing.T) {
	const key = "flagger.app/canaries"
	bkRun(t, []bkCase{
		{name: "not reported", key: key, obj: `{}`, status: "Not reported", cells: map[string]string{"suspended": "No"}},
		{name: "suspend before any phase", key: key, obj: `{"spec":{"suspend":true}}`, status: "Suspend requested"},
		{name: "a suspended success is not a current one", key: key, obj: `{"spec":{"suspend":true},"status":{"phase":"Succeeded"}}`, status: "Succeeded"},
		{name: "succeeded", key: key, obj: `{"status":{"phase":"Succeeded"}}`, status: "Succeeded", tone: ToneHealthy},
		{name: "iterations have no weight", key: key, obj: `{"spec":{"analysis":{"iterations":10},"targetRef":{"kind":"Deployment","name":"web"}},"status":{"phase":"Failed"}}`,
			status: "Failed", tone: ToneUnhealthy, cells: map[string]string{"canaryWeight": "Not weighted", "target": "Deployment/web"}},
	})
}
