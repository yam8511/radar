package nativeui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func runAt(ago time.Duration) string { return time.Now().UTC().Add(-ago).Format(time.RFC3339) }

func cronHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	box := []any{map[string]any{"name": "dump", "image": "busybox:1.36", "command": []any{"sh", "-c", "pg_dump"}}}
	pod := map[string]any{"spec": map[string]any{"containers": box}}
	h.route("/api/resources/cronjobs/default/nightly", map[string]any{"resource": map[string]any{
		"apiVersion": "batch/v1", "kind": "CronJob", "metadata": map[string]any{"name": "nightly", "namespace": "default", "uid": "c1"},
		"spec": map[string]any{"schedule": "0 2 * * *", "concurrencyPolicy": "Forbid", "jobTemplate": map[string]any{"spec": map[string]any{"template": pod}}},
	}})
	for _, name := range []string{"nightly-2", "nightly-1"} {
		h.route("/api/resources/jobs/default/"+name, map[string]any{"resource": map[string]any{
			"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": name, "namespace": "default", "uid": name},
			"spec": map[string]any{"template": pod}, "status": map[string]any{"startTime": runAt(time.Hour)},
		}})
		h.route("/api/workloads/jobs/default/"+name+"/pods", map[string]any{"pods": []any{}, "total": 0})
	}
	run := func(name, phase, message string, ago time.Duration) map[string]any {
		return map[string]any{"kind": "jobs", "group": "batch", "namespace": "default", "name": name, "phase": phase, "message": message,
			"startedAt": runAt(ago), "finishedAt": runAt(ago - time.Minute), "active": false}
	}
	h.route("/api/workloads/cronjobs/default/nightly/runs", map[string]any{"collection": "runs", "total": 2, "runs": []any{
		run("nightly-2", "Failed", "Job has reached the specified backoff limit", time.Hour), run("nightly-1", "Succeeded", "", 25*time.Hour)}})
	h.app.openDetail(KindItem{Kind: "CronJob", Group: "batch", Resource: "cronjobs"}, "default", "nightly")
	h.settle()
	h.app.openFull(tabOverview)
	h.settle()
	return h
}

func TestACronJobsPageShowsItsRuns(t *testing.T) {
	h := cronHarness(t)
	h.wantTexts("cron job page", "2 retained runs", "1 failed · 1 succeeded", "nightly-2", "nightly-1", "Job has reached the specified backoff limit",
		"0 2 * * *", "busybox:1.36", "View timeline", "Execution captured for this run")
	h.click("Run nightly-1")
	h.settle()
	if got := h.app.detail.batch.selected; !strings.HasSuffix(got, "default/nightly-1") {
		t.Fatalf("selected %q", got)
	}
	h.wantNoTexts("a run that succeeded", "Job has reached the specified backoff limit")
}

func TestACronJobHasLogsOfItsRuns(t *testing.T) {
	h := cronHarness(t)
	h.app.setTab(tabLogs)
	h.settle()
	lv := h.app.detail.batch.logs
	if lv == nil || lv.name != "nightly-2" {
		t.Fatalf("logs %+v", lv)
	}
	h.app.selectRun(h.app.detail, h.app.detail.batch.runs.data.Runs[1].Kind+"/default/nightly-1")
	h.settle()
	if got := h.app.detail.batch.logs; got == nil || got.name != "nightly-1" {
		t.Fatalf("logs stayed on the earlier run: %+v", got)
	}
}

func workflowHarness(t *testing.T, spec map[string]any) (*harness, map[string]any) {
	t.Helper()
	h := newHarness(t)
	nodes := map[string]any{
		"w":   map[string]any{"id": "w", "name": "etl", "displayName": "etl", "type": "Steps", "phase": "Running", "startedAt": runAt(time.Minute), "children": []any{"w-1"}},
		"w-1": map[string]any{"id": "w-1", "name": "etl[0].load", "displayName": "load", "type": "Pod", "phase": "Running", "templateName": "load-data", "startedAt": runAt(time.Minute)},
	}
	wf := map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Workflow",
		"metadata": map[string]any{"name": "etl", "namespace": "default", "uid": "w1"}, "spec": spec,
		"status": map[string]any{"phase": "Running", "startedAt": runAt(time.Minute), "nodes": nodes}}
	h.route("/api/resources/workflows/default/etl", map[string]any{"resource": wf})
	h.route("/api/workloads/workflows/default/etl/runs", map[string]any{"collection": "runs", "total": 1, "runs": []any{
		map[string]any{"kind": "workflows", "group": "argoproj.io", "namespace": "default", "name": "etl", "phase": "Running", "active": true, "startedAt": runAt(time.Minute)}}})
	h.app.openDetail(KindItem{Kind: "Workflow", Group: "argoproj.io", Resource: "workflows"}, "default", "etl")
	h.settle()
	return h, wf
}

func TestStoppingAWorkflowSendsTheReviewedRun(t *testing.T) {
	h, _ := workflowHarness(t, map[string]any{})
	h.app.openFull(tabOverview)
	h.settle()
	h.wantTexts("workflow page", "Run execution", "2 nodes", "load", "load-data")
	const path = "/api/workflows/default/etl/stop"
	h.answer("POST "+path, func(string) (int, any) { return http.StatusOK, map[string]any{"shutdown": "Stop", "changed": true} })
	h.app.chooseAction(actStopWorkflow)
	h.settle()
	h.wantTexts("stop dialog", "Stop Workflow", "Terminate", "Ends this run. Choose whether its exit handlers still run.")
	h.app.sendStop(h.app.stopping)
	h.settle()
	if got := h.written(path); got["uid"] != "w1" || got["strategy"] != "Stop" {
		t.Fatalf("sent %v", got)
	}
	h.wantTexts("after stopping", "Stop requested. Argo ends the running steps, then runs the exit handlers.")
	if h.app.stopping != nil {
		t.Error("the dialog stayed open")
	}
}

func TestAStopClosesWhenTheRunStartsOver(t *testing.T) {
	h, wf := workflowHarness(t, map[string]any{})
	h.app.chooseAction(actStopWorkflow)
	h.settle()
	if h.app.stopping == nil {
		t.Fatal("no dialog")
	}
	wf["status"].(map[string]any)["startedAt"] = runAt(0)
	h.app.detail.read.Resource = wf
	h.app.stopping.started = runAt(time.Hour)
	h.tt.Frame()
	if h.app.stopping != nil {
		t.Error("the dialog still reviews the earlier attempt")
	}
}

func TestStopState(t *testing.T) {
	wf := func(phase, shutdown string) map[string]any {
		return map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Workflow", "spec": map[string]any{"shutdown": shutdown}, "status": map[string]any{"phase": phase}}
	}
	for _, c := range []struct{ phase, shutdown, want string }{
		{"", "", "running"}, {"Running", "", "running"}, {"Running", "Stop", "stopping"}, {"Running", "Terminate", ""}, {"Succeeded", "", ""}, {"Error", "", ""},
	} {
		if got := stopState(wf(c.phase, c.shutdown)); got != c.want {
			t.Errorf("%q/%q: %q, want %q", c.phase, c.shutdown, got, c.want)
		}
	}
}

func etlTemplate() map[string]any {
	return map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "WorkflowTemplate", "metadata": map[string]any{"name": "etl", "namespace": "default", "uid": "t1"},
		"spec": map[string]any{"entrypoint": "main", "arguments": map[string]any{"parameters": []any{
			map[string]any{"name": "table"}, map[string]any{"name": "mode", "value": "full"},
			map[string]any{"name": "bucket", "valueFrom": map[string]any{"configMapKeyRef": map[string]any{"name": "cfg", "key": "bucket"}}},
		}}, "templates": []any{map[string]any{"name": "main", "inputs": map[string]any{"parameters": []any{
			map[string]any{"name": "mode", "enum": []any{"full", "delta"}}, map[string]any{"name": "retries", "default": "3"},
		}}}}}}
}

func TestWhatATemplateAsksFor(t *testing.T) {
	ps := templateParams(etlTemplate())
	var got []string
	for _, p := range ps {
		got = append(got, p.name+"="+p.value+"|"+p.problem()+"|"+p.from)
	}
	want := []string{"table=|Required.|", "mode=full||", "bucket=||ConfigMap cfg, key bucket", "retries=3||"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	ps[1].value = "partial"
	if p := ps[1].problem(); p != "One of full, delta." {
		t.Errorf("problem %q", p)
	}
}

func TestSubmittingATemplateNeverRepeatsAnUnsureRun(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/workflowtemplates/default/etl", map[string]any{"resource": etlTemplate()})
	h.route("/api/workloads/workflowtemplates/default/etl/runs", map[string]any{"collection": "runs", "total": 0, "runs": []any{}})
	h.app.openDetail(KindItem{Kind: "WorkflowTemplate", Group: "argoproj.io", Resource: "workflowtemplates"}, "default", "etl")
	h.settle()
	const path = "/api/workflowtemplates/default/etl/submit"
	status := http.StatusBadGateway
	h.answer("POST "+path, func(string) (int, any) {
		return status, map[string]any{"error": "upstream gone", "namespace": "default", "name": "etl-x1", "uid": "u"}
	})
	h.app.chooseAction(actSubmitTemplate)
	h.settle()
	s := h.app.submitting
	h.wantTexts("submit form", "Submit workflow template", "table", "Fill in the required parameter", "bucket")
	h.app.sendSubmit(s)
	s.params[0].value = "orders"
	h.app.sendSubmit(s)
	h.settle()
	h.wantTexts("unsure outcome", "The run may have started")
	status = http.StatusCreated
	h.app.sendSubmit(s)
	h.settle()
	posts := h.postsOf(path)
	if len(posts) != 1 {
		t.Fatalf("%d submissions, want the one whose outcome is unknown", len(posts))
	}
	body, _ := json.Marshal(h.written(path)["parameters"])
	if string(body) != `{"mode":"full","retries":"3","table":"orders"}` {
		t.Errorf("parameters %s", body)
	}
}

func heldJobHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.route("/api/resources/jobs/default/train", map[string]any{"resource": map[string]any{"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{"name": "train", "namespace": "default", "uid": "j1", "labels": map[string]any{"kueue.x-k8s.io/queue-name": "gpu"}},
		"spec":     map[string]any{"suspend": true}}})
	h.route("/api/workloads/jobs/default/train/runs", map[string]any{"collection": "runs", "total": 1, "runs": []any{
		map[string]any{"kind": "jobs", "group": "batch", "namespace": "default", "name": "train", "phase": "Suspended"}}})
	h.route("/api/kueue/admission/jobs/default/train", map[string]any{"uid": "j1", "installed": true, "total": 1, "workloads": []any{map[string]any{
		"uid": "wl", "namespace": "default", "name": "job-train-1", "projection": "available",
		"scheduling": map[string]any{"observations": []any{map[string]any{"decision": "held",
			"primaryCondition": map[string]any{"type": "QuotaReserved", "status": "False", "reason": "Pending", "message": "insufficient unused quota for nvidia.com/gpu"},
			"kueue":            map[string]any{"phase": "pending", "admission": map[string]any{"state": "insufficient_quota", "attention": "waiting"}}}}}}}})
	h.route("/api/kueue/position/default/job-train-1", map[string]any{"uid": "wl", "eligible": true,
		"position": map[string]any{"status": "listed", "localQueue": "gpu", "aheadInLocalQueue": 0, "aheadInClusterQueue": 2, "readAt": runAt(time.Second)}})
	h.app.openDetail(KindItem{Kind: "Job", Group: "batch", Resource: "jobs"}, "default", "train")
	h.settle()
	h.app.openFull(tabOverview)
	h.settle()
	return h
}

func TestAHeldJobSaysWhyKueueWaits(t *testing.T) {
	h := heldJobHarness(t)
	h.wantTexts("held job", "Kueue admission", "Waiting for quota", "insufficient unused quota for nvidia.com/gpu", "#1 in LocalQueue gpu · #3 in its ClusterQueue", heldByKueue)
}

func jobSetHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.route("/api/resources/jobsets/default/llm", map[string]any{"resource": map[string]any{"apiVersion": "jobset.x-k8s.io/v1alpha2", "kind": "JobSet",
		"metadata": map[string]any{"name": "llm", "namespace": "default", "uid": "js"},
		"spec":     map[string]any{"replicatedJobs": []any{map[string]any{"name": "leader", "replicas": 1}, map[string]any{"name": "worker", "replicas": 2}}}}})
	member := func(name, role, index, phase string) map[string]any {
		return map[string]any{"kind": "jobs", "group": "batch", "namespace": "default", "name": name, "phase": phase, "active": phase == "Running", "startedAt": runAt(time.Minute),
			"launcher": map[string]any{"kind": "JobSet", "group": "jobset.x-k8s.io", "namespace": "default", "name": "llm"},
			"jobset":   map[string]any{"replicatedJob": role, "jobIndex": index, "globalIndex": index}}
	}
	h.route("/api/workloads/jobsets/default/llm/runs", map[string]any{"collection": "members", "total": 2, "runs": []any{member("llm-worker-0", "worker", "0", "Running"), member("llm-leader-0", "leader", "0", "Failed")}})
	h.route("/api/jobsets/default/llm/resources", map[string]any{"uid": "js", "total": map[string]any{"runningPods": 2, "reportingPods": 1, "cpu": 1500000000, "memory": 1073741824},
		"members": map[string]any{"llm-worker-0": map[string]any{"runningPods": 2, "reportingPods": 1, "cpu": 1500000000, "memory": 1073741824}}})
	for _, n := range []string{"llm-worker-0", "llm-leader-0"} {
		h.route("/api/resources/jobs/default/"+n, map[string]any{"resource": map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": n, "namespace": "default"}}})
		h.route("/api/workloads/jobs/default/"+n+"/pods", map[string]any{"total": 1, "pods": []any{map[string]any{"name": n + "-abc", "phase": "Running", "ready": true, "nodeName": "gpu-1", "healthLevel": "healthy", "createdAt": runAt(time.Minute)}}})
	}
	h.app.openDetail(KindItem{Kind: "JobSet", Group: "jobset.x-k8s.io", Resource: "jobsets", CRD: true}, "default", "llm")
	h.settle()
	h.app.openFull(tabOverview)
	h.settle()
	return h
}

func TestAJobSetComparesItsMembers(t *testing.T) {
	h := jobSetHarness(t)
	h.wantTexts("members", "Member Jobs", "leader #0", "worker #0", "1/2 running Pods reporting", "Pods for selected Job", "gpu-1")
	h.click("Job llm-leader-0")
	h.settle()
	// A retry makes the Job again under its name: the choice waits for it.
	h.route("/api/workloads/jobsets/default/llm/runs", map[string]any{"collection": "members", "total": 0, "runs": []any{}})
	h.app.loadBatch(h.app.detail)
	h.settle()
	h.wantTexts("a member that went away", "Selected Job is currently unavailable")
	if got := h.app.detail.batch.selected; got != "jobs/default/llm-leader-0" {
		t.Errorf("selected %q", got)
	}
}
