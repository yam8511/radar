package nativeui

import (
	"fmt"
	"testing"
)

func TestCattle(t *testing.T) {
	plan := func(status string) string {
		return `{"kind":"Plan","metadata":{"name":"p"},"spec":{"channel":"stable","concurrency":1,"upgrade":{"image":"rancher/k3s-upgrade","envs":[{"name":"TOKEN","value":"hunter2"}]}},"status":{` + status + `}}`
	}
	const kind = "upgrade.cattle.io/plans"
	runInfraCases(t, []infraCase{
		{name: "chart values stay hidden", kind: "helm.cattle.io/helmcharts", status: "Job created",
			obj: `{"kind":"HelmChart","metadata":{"name":"traefik","namespace":"kube-system"},"spec":{"chart":"https://%{KUBERNETES_API}%/static/charts/traefik-1.tgz","valuesContent":"a: 1\npw: hunter2\n","set":{"pass":"hunter3"}},
				"status":{"conditions":[{"type":"JobCreated","status":"True"}]}}`,
			cells: map[string]string{"chart": "traefik-1.tgz", "version": "bundled", "targetNamespace": "kube-system"},
			shows: []string{"2 lines", "pass", "Bundled with k3s"}, hides: []string{"hunter2", "hunter3"}},
		{name: "running is not failing", kind: kind, obj: plan(`"conditions":[{"type":"Complete","status":"False"}]`), status: "In progress",
			cells: map[string]string{"version": "channel stable", "concurrency": "1"}, shows: []string{"1 variable (values not shown)"}, hides: []string{"hunter2"}},
		{name: "stuck", kind: kind, obj: plan(`"conditions":[{"type":"Complete","status":"False","reason":"JobFailed"}]`), status: "Failed", tone: ToneUnhealthy},
		{name: "unresolved", kind: kind, obj: plan(`"conditions":[{"type":"LatestResolved","status":"False"},{"type":"Complete","status":"False","reason":"NotReady"}]`), status: "Version not resolved", tone: ToneDegraded},
		{name: "invalid", kind: kind, obj: plan(`"conditions":[{"type":"Validated","status":"False"}]`), status: "Not valid", tone: ToneUnhealthy, alerts: "Plan is not valid"},
		{name: "done", kind: kind, obj: plan(`"conditions":[{"type":"Complete","status":"True"}]`), status: "Complete", tone: ToneHealthy},
	})
}

func TestPlanNodes(t *testing.T) {
	node := func(name, role, plan string) planNode {
		return planNode{name, map[string]string{"kubernetes.io/hostname": name + "-host", "role": role, "plan.upgrade.cattle.io/p": plan}}
	}
	nodes := []planNode{node("a", "w", "h1"), node("b", "w", "old"), node("c", "w", ""), node("d", "w", "disabled"), node("e", "cp", "h1"),
		{"nohost", map[string]string{"role": "w"}}}
	for selector, want := range map[string]string{
		`{"matchLabels":{"role":"w"}}`: "[[b Upgrading] [c Pending] [a Upgraded]]",
		`{}`:                           "[[b Upgrading] [c Pending] [a Upgraded] [e Upgraded]]",
		`null`:                         "[]",
		`{"matchExpressions":[{"key":"role","operator":"NotIn","values":["w"]}]}`: "[[e Upgraded]]",
	} {
		got := planNodes(infraJSON(t, `{"metadata":{"name":"p"},"spec":{"nodeSelector":`+selector+`},"status":{"latestHash":"h1","applying":["b-host"]}}`), nodes)
		if fmt.Sprint(got.rows) != want {
			t.Errorf("%s = %v, want %s", selector, got.rows, want)
		}
	}
	if got := planNodes(infraJSON(t, `{"spec":{"nodeSelector":{"matchExpressions":[{"key":"v","operator":"Gt"}]}}}`), nodes); got.operator != "Gt" {
		t.Errorf("unsupported operator = %+v", got)
	}
}
