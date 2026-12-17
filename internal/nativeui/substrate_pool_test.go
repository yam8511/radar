package nativeui

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/skyhook-io/radar/pkg/health"
)

var subTestPoolItem = KindItem{Resource: "workerpools", Kind: "WorkerPool", Group: substrateGroup, CRD: true}

const subTestPoolObject = `{"apiVersion":"ate.dev/v1alpha1","kind":"WorkerPool","metadata":{"name":"general","namespace":"agents","generation":1},"spec":{"replicas":5,"sandboxClasses":[{"name":"gvisor","configRef":{"name":"gvisor-v2"}}]},
 "status":{"replicas":4,"readyReplicas":2,"selector":"ate.dev/worker-pool=general","sandboxClasses":[{"name":"gvisor","configRef":{"name":"gvisor-v1"},"pendingConfigRef":{"name":"gvisor-next"},"conditions":[{"type":"Resolved","status":"False","reason":"NotFound","message":"no gvisor-next"}]}]}}`

const subTestPoolRow = `{"namespace":"agents","name":"general","kubernetes":{"desired":5,"reportedReady":2,"pods":{"created":4,"ready":1,"terminating":1},"health":"degraded"},
 "placement":{"workers":{"total":4,"active":2,"draining":1,"unavailable":1},"slots":{"used":3,"total":5},"complete":true},"actors":5,"capacity":"short"}`

func subTestPool(attention string) string {
	if attention != "" {
		attention = `"attention":` + attention + `,`
	}
	return `{"apiTier":` + subTestTier + `,"coverage":` + subTestFull + `,"podRead":"full",` + attention + `"pool":` + subTestPoolRow + `,"workers":` + subTestWorkers + `,"templates":[{"atespace":"team-a","name":"coder"}]}`
}

const subTestPoolShort = `{"id":"p","rule":"poolShort","severity":"alert","title":"t","reading":"2 of 5 workers are active. One node is down.","nextStep":"Server step.","subject":{"kind":"WorkerPool","namespace":"agents","name":"general"}}`

func (h *harness) subPoolOpenTest(answer string) *detailState {
	h.t.Helper()
	h.route("/api/resources/workerpools/agents/general", map[string]any{"resource": subTestJSON[map[string]any](h.t, subTestPoolObject)})
	if answer != "" {
		h.route("/api/substrate/workerpools/agents/general", subTestJSON[map[string]any](h.t, answer))
	}
	h.app.openDetail(subTestPoolItem, "agents", "general")
	h.settle()
	return h.app.detail
}

func TestSubPoolFacts(t *testing.T) {
	obj := subTestJSON[map[string]any](t, subTestPoolObject)
	data := subTestJSON[subPoolDetail](t, subTestPool(""))
	f := subPoolProvisioning(obj, &data, false, "", "agents")
	if f.text != "5 desired by spec · 2 ready reported by controller" || f.level != health.LevelDegraded ||
		f.source != "Pods observed by Radar: 4 present, 1 ready, 1 terminating · Counts differ from the controller’s status" {
		t.Errorf("provisioning %+v", f)
	}
	if f := subPoolRegistration(&data, ""); f.text != "4 registered · 2 accepting actors" || f.level != health.LevelHealthy {
		t.Errorf("registration %+v", f)
	}
	if f := subPoolPlaceable(&data, ""); f.text != "3 of 5 used" || !strings.HasSuffix(f.source, " · +2 on non-active workers") {
		t.Errorf("capacity %+v", f)
	}

	part := subTestJSON[subPoolDetail](t, strings.Replace(subTestPool(""), `"workers":{"state":"full"}`, `"workers":{"state":"partial","deniedAtespaces":["restricted"]}`, 1))
	part.Pool.Placement.Complete = false
	part.Pool.Placement.Workers.Active, part.Pool.Placement.Slots.Used, part.Pool.Placement.Slots.Total = 0, 0, 0
	if f := subPoolRegistration(&part, ""); f.text != "≥4 registered · accepting actors unknown" || f.source != "Substrate denied atespace restricted" || f.level != health.LevelUnknown {
		t.Errorf("partial registration %+v", f)
	}
	if f := subPoolPlaceable(&part, ""); f.text != "Unknown" {
		t.Errorf("a partial 0 shown as a fact: %+v", f)
	}

	denied := data
	denied.PodRead, denied.Pool.Kubernetes, denied.Templates = "denied", nil, nil
	if f := subPoolProvisioning(obj, &denied, false, "", "agents"); f.source != "Requires list on pods in agents" || f.level != health.LevelUnknown {
		t.Errorf("denied Pods %+v", f)
	}
	if f := subPoolTemplates(&denied, ""); f.text != "Unknown" {
		t.Errorf("unread templates %+v", f)
	}
	for _, f := range []subPoolFact{subPoolRegistration(nil, "why"), subPoolPlaceable(nil, "why"), subPoolTemplates(nil, "why")} {
		if f.text != "Unknown" || f.source != "why" || f.level != health.LevelUnknown {
			t.Errorf("an unread pool %+v", f)
		}
	}
}

func TestSubPoolProblem(t *testing.T) {
	data := subTestJSON[subPoolDetail](t, subTestPool(subTestPoolShort))
	x := subPoolProblemOf(&data)
	if x.title != "Short of workers · 2 of 5 active" || x.detail != "One node is down." || x.more != "" || x.origin != "Kubernetes and Substrate" || x.next != "Compare controller readiness with Substrate registrations below." {
		t.Errorf("shortfall %+v", x)
	}
	data.Pool.Kubernetes.Health, data.Pool.Kubernetes.HealthReason = "unhealthy", "SandboxConfigNotFound"
	x = subPoolProblemOf(&data)
	if x.title != "Sandbox configuration missing" || x.next != "Server step." || x.origin != "WorkerPool controller status" || x.detail != "2 of 5 workers are active." {
		t.Errorf("controller finding %+v", x)
	}
	if s := subPoolNoWorkersLink(&data); s != "See the missing sandbox configuration →" {
		t.Error(s)
	}
}

func TestSubPoolPage(t *testing.T) {
	h := subTestHarness(t, "", "")
	d := h.subPoolOpenTest(subTestPool(subTestPoolShort))
	if got := h.app.objectTabs(d); !slices.Equal(got, []string{tabOverview, tabSpec, tabRelated, tabEvents, tabYAML}) {
		t.Errorf("drawer tabs %q", got)
	}
	h.wantTexts("drawer", "Short of workers · 2 of 5 active", "One node is down.", "At a glance", "Provisioning", "Placement", "team-a/coder")
	h.page(tabPoolWorkers)
	d = h.app.detail
	if got := h.app.objectTabs(d); !slices.Equal(got, []string{tabOverview, tabPoolWorkers, tabSpec, tabTopology, tabHistory, tabMetrics, tabYAML}) {
		t.Errorf("page tabs %q", got)
	}
	h.settle()
	h.wantTexts("workers", "Agent Substrate", "Pools", "general-2", "Show 2 assigned actors")
	h.page(tabOverview)
	h.wantTexts("overview", "4 registered · 2 accepting actors", "3 of 5 used", "1 label-matched", "All templates →", "general-0", "chat-4", "1 of 2 actor slots used · 1 unused · takes no new actors",
		"Its Pod is Ready, so the worker, not Kubernetes, is refusing work.", "sandbox lost: its worker restarted under it", "Snapshots only on this node →", "gvisor-v1", "1 reported · status.sandboxClasses[].conditions")
	h.page(tabSpec)
	h.wantTexts("spec", "Desired by spec", "spec.replicas", "gvisor-v2", "Reported by controller", "status.readyReplicas", "ate.dev/worker-pool=general")
	h.wantNoTexts("spec", "gvisor-v1")
	h.click("Sandbox class conditions")
	h.wantTexts("conditions", "gvisor · Resolved", "no gvisor-next")
}

func TestSubPoolUnread(t *testing.T) {
	h := subTestHarness(t, "", "")
	h.subTestFail("/api/substrate/workerpools/agents/general", http.StatusForbidden, "forbidden", "denied")
	h.subPoolOpenTest("")
	h.wantTexts("denied, in the drawer", "This pool wasn’t read", "Reading this WorkerPool requires get on workerpools.ate.dev in namespace agents.", "5 desired by spec · 2 ready reported by controller", "Unknown")
	if n := strings.Count(h.allText(), "requires get on workerpools"); n != 1 {
		t.Errorf("said %d times", n)
	}
	h.page(tabPoolWorkers)
	h.wantTexts("denied, on Workers", "Reading this WorkerPool requires get on workerpools.ate.dev in namespace agents.")
}

func TestSubPoolManyWorkersAreRows(t *testing.T) {
	h := subTestHarness(t, "", "")
	var ws []string
	for i := range subPoolCardLimit + 1 {
		ws = append(ws, fmt.Sprintf(`{"namespace":"agents","pool":"general","pod":"w-%02d","name":"w-%02d","state":"active","hasFreeSlot":true,"capacity":{"actors":4},"allocated":{"actors":1},"actors":[{"atespace":"a","name":"chat-%02d","state":"running","template":{"name":"t"}}]}`, i, i, i))
	}
	h.subPoolOpenTest(strings.Replace(subTestPool(""), subTestWorkers, "["+strings.Join(ws, ",")+"]", 1))
	h.page(tabOverview)
	h.wantTexts("rows", "w-12", "1 of 4 actor slots used · 3 free")
	h.wantNoTexts("rows", "chat-00")
}

func TestSubPoolMetrics(t *testing.T) {
	if got := subPoolMetric(0.0042, "seconds"); got != "4.20ms" {
		t.Error(got)
	}
	if got := subPoolMetric(1.5, "workers"); got != "1.5" {
		t.Errorf("an average rounded: %q", got)
	}
	charts := subTestJSON[[]subPoolChart](t, `[{"id":"a","title":"A","state":"noSeries","reason":"r"},{"id":"b","title":"B","state":"ok"},{"id":"c","title":"C","state":"noSeries","reason":"r"}]`)
	if g := subPoolChartGroups(charts); len(g) != 2 || len(g[0]) != 2 || g[0][1].ID != "c" {
		t.Errorf("groups %+v", g)
	}

	h := subTestHarness(t, "", "")
	h.route("/api/prometheus/status", map[string]any{"connected": true, "available": true})
	h.route("/api/prometheus/substrate/workerpools/agents/general", subTestJSON[map[string]any](t, `{"status":"available","start":0,"end":3600,"stepSeconds":60,
	 "verdict":{"state":"ok","facts":[{"id":"resumeP95","label":"Resume p95","state":"ok","value":1.234,"unit":"seconds"},{"id":"crashes","label":"Crashes","state":"empty"},{"id":"other","label":"Other","state":"ok","value":1}]},
	 "charts":[{"id":"workers","title":"Workers","unit":"workers","state":"ok","series":[{"labels":{"state":"active"},"dataPoints":[{"timestamp":60,"value":1.5},{"timestamp":120,"value":null},{"timestamp":3600,"value":2}]}]},{"id":"crash","title":"Crashes","state":"empty","reason":"none recorded in range"}]}`))
	h.subPoolOpenTest(subTestPool(""))
	h.page(tabOverview)
	h.wantTexts("delivery", "Resume p95 1.23s · Crashes none recorded")
	h.page(tabMetrics)
	h.wantTexts("metrics", "Agent Substrate · last 1h", "Aggregates: Substrate keeps actor names out of its metrics.", "No data: none recorded in range.")
}
