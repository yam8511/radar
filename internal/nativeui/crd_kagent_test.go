package nativeui

import "testing"

func TestKagentKinds(t *testing.T) {
	api := `"apiVersion":"api.kagent.dev/v1alpha3"`
	bkRun(t, []bkCase{
		{name: "agent", key: "api.kagent.dev/agents",
			obj:    `{` + api + `,"kind":"Agent","metadata":{"name":"a","namespace":"x","generation":1},"spec":{"harnessRef":{"name":"h"},"template":{"inline":{"modelConfig":{"name":"m"}}}},"status":{"observedGeneration":1,"desiredRevision":"0123456789abcdef","latestSuccessfulRevision":"0123456789abcdef","conditions":[{"type":"Ready","status":"True","observedGeneration":1}]}}`,
			status: "Ready", tone: ToneHealthy, cells: map[string]string{"kagentTemplate": "Inline", "kagentModel": "m", "kagentHarness": "h"}, shows: []string{"(the same)", "Not visible to Radar"}},
		{name: "literal header and URL credentials", key: "api.kagent.dev/remotemcpservers",
			obj:    `{` + api + `,"kind":"RemoteMCPServer","metadata":{"name":"s","namespace":"x","generation":1},"spec":{"url":"https://user:hunter2@mcp.example/sse","headersFrom":[{"name":"Authorization","value":"Bearer hunter3"}]}}`,
			status: "Not reported", cells: map[string]string{"kagentURL": "https://[REDACTED]@mcp.example/sse", "kagentDiscoveredTools": "-"}, shows: []string{"!hunter2", "!hunter3"}},
		{name: "harness environment value", key: "api.kagent.dev/harnesses",
			obj: `{` + api + `,"kind":"Harness","metadata":{"name":"h"},"spec":{"env":[{"name":"TOKEN","value":"hunter4"}],"workload":{"args":["--api-key","hunter5"]}}}`, shows: []string{"TOKEN", "!hunter4", "!hunter5"}},
	})
}
