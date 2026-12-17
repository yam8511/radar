package nativeui

import "testing"

func TestStrimziKinds(t *testing.T) {
	bkRun(t, []bkCase{
		{name: "kafka ready", key: "kafka.strimzi.io/kafkas",
			obj:    `{"metadata":{"generation":2},"spec":{"kafka":{"version":"4.0.0"}},"status":{"observedGeneration":2,"kafkaVersion":"4.0.0","conditions":[{"type":"Ready","status":"True"}]}}`,
			status: "Ready", tone: ToneHealthy, cells: map[string]string{"kafkaVersion": "4.0.0"}},
		{name: "a failed task shows through a Ready connector", key: "kafka.strimzi.io/kafkaconnectors",
			obj:    `{"metadata":{"generation":1},"spec":{"class":"x.Y","tasksMax":2},"status":{"observedGeneration":1,"conditions":[{"type":"Ready","status":"True"}],"connectorStatus":{"connector":{"state":"RUNNING"},"tasks":[{"id":0,"state":"FAILED","trace":"boom"}]}}}`,
			status: "Tasks failed", tone: ToneDegraded, cells: map[string]string{"connectorTasks": "1 / 2"}},
	})
}
