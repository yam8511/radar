package nativeui

import "testing"

func TestKServeKinds(t *testing.T) {
	stop := `"metadata":{"annotations":{"serving.kserve.io/stop":"true"}}`
	const key = "serving.kserve.io/inferenceservices"
	bkRun(t, []bkCase{
		{name: "stopped on purpose", key: key, obj: `{` + stop + `,"status":{"conditions":[{"type":"Stopped","status":"True"},{"type":"Ready","status":"False","reason":"Stopped"}]}}`,
			status: "Stopped", shows: []string{"Stopped: This model is stopped", "| Ready | False | Stopped |  | 0"}},
		{name: "stopped but failing", key: key, obj: `{` + stop + `,"status":{"conditions":[{"type":"Stopped","status":"True"},{"type":"PredictorReady","status":"False","reason":"Crash"}]}}`, status: "Crash", tone: ToneUnhealthy},
		{name: "load failed", key: key, obj: `{"status":{"modelStatus":{"transitionStatus":"BlockedByFailedLoad"},"conditions":[{"type":"Ready","status":"True"}]}}`, status: "Load failed", tone: ToneUnhealthy},
		{name: "llm without a Ready condition", key: "serving.kserve.io/llminferenceservices", obj: `{"spec":{"model":{"uri":"hf://organisation-with-a-long-name/and-a-model-with-a-longer-one"}},"status":{"conditions":[{"type":"RouterReady","status":"False"}]}}`,
			status: "RouterReady", tone: ToneDegraded, cells: map[string]string{"model": "hf://organisation-wit…del-with-a-longer-one"}},
		{name: "runtime formats", key: "serving.kserve.io/servingruntimes", obj: `{"spec":{"disabled":true,"supportedModelFormats":[{"name":"a"},{"name":"a"},{"name":"b"},{"name":"c"},{"name":"d"}]}}`, status: "Disabled", cells: map[string]string{"modelFormats": "a, b, c +1"}},
	})
}
