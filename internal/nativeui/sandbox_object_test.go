package nativeui

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
)

var (
	sbObjSandboxItem = KindItem{Resource: "sandboxes", Kind: "Sandbox", Group: sandboxGroup, CRD: true}
	sbObjClaimItem   = KindItem{Resource: "sandboxclaims", Kind: "SandboxClaim", Group: sandboxExtGroup, CRD: true}
	sbObjPoolItem    = KindItem{Resource: "sandboxwarmpools", Kind: "SandboxWarmPool", Group: sandboxExtGroup, CRD: true}
)

func sbObjJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// sbObjFixture is one object of the live namespace as sandboxFixture has it.
func sbObjFixture(now time.Time, item KindItem, name string, spec map[string]any, conds ...map[string]any) map[string]any {
	return sbFixtureObject(now, item.Group, item.Kind, name, 42*time.Hour, spec, conds...).Object
}

func (h *harness) sbObjOpen(item KindItem, name, relationships string, obj map[string]any) *detailState {
	h.t.Helper()
	body := map[string]any{"resource": obj}
	if relationships != "" {
		body["relationships"] = sbObjJSON(h.t, relationships)
	}
	h.route("/api/resources/"+item.Resource+"/"+sbNS+"/"+name, body)
	h.app.openDetail(item, sbNS, name)
	h.settle()
	return h.app.detail
}

func sbObjList(items ...map[string]any) map[string]any {
	return map[string]any{"items": items, "coverage": map[string]any{"status": "complete", "scope": map[string]any{"type": "namespaces", "namespaces": map[string]any{"count": 1, "names": []string{sbNS}}}, "gaps": []any{}}}
}

func sbObjOwnedPod(name string) string {
	return `{"children":[{"kind":"Pod","namespace":"` + sbNS + `","name":"` + name + `"}],"ownership":{"children":{"complete":true}}}`
}

const sbObjDNS = `Back-off pulling image "registry.invalid/agent:1": dial tcp: lookup registry.invalid on 10.0.0.2:53: no such host`

func sbObjBadImage(h *harness) *detailState {
	now := time.Now()
	h.route("/api/capabilities", map[string]any{"logs": true})
	h.route("/api/resources/pods/"+sbNS+"/bad-image", map[string]any{"resource": sbObjJSON(h.t, `{"metadata":{"name":"bad-image","namespace":"`+sbNS+`"},"status":{"phase":"Pending",
		"containerStatuses":[{"name":"agent","state":{"waiting":{"reason":"ImagePullBackOff","message":`+string(must(json.Marshal(sbObjDNS)))+`}}}]}}`)})
	return h.sbObjOpen(sbObjSandboxItem, "bad-image", sbObjOwnedPod("bad-image"), sbObjFixture(now, sbObjSandboxItem, "bad-image",
		map[string]any{"podTemplate": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "agent", "image": "registry.invalid/agent:1"}}}}},
		sbCond(now, "Suspended", "False", "NotSuspended", "Sandbox is not suspended", 42*time.Hour), sbCond(now, "PodScheduled", "True", "PodScheduled", "", 41*time.Hour),
		sbCond(now, "Ready", "False", "DependenciesNotReady", `Pod exists with phase: Pending; container "agent" is waiting: ImagePullBackOff`, 42*time.Hour)))
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestSandboxObjectOverview(t *testing.T) {
	h := sandboxHarness(t, "on")
	d := sbObjBadImage(h)
	if got, want := h.app.objectTabs(d), []string{tabOverview, tabSpec, tabRelated, tabEvents, tabYAML}; !slices.Equal(got, want) {
		t.Errorf("drawer tabs %q, want %q", got, want)
	}
	h.wantTexts("the drawer", "Image can’t be pulled", sbObjRegistryDNSNext, "At a glance", "Ready condition · Sandbox status", "Waiting: ImagePullBackOff", sbObjDNS,
		"registry.invalid/agent:1", "none: no warm pool or claim owns it", "no expiry", "Operating mode", "Running", "Controller conditions", "3 reported · status.conditions",
		"Pod logs", "Open Pod", "See in Issues →")
	// Suspended=False and a True PodScheduled are no problem of their own.
	h.wantNoTexts("the drawer", "Also reported", "Pod logs →")
	h.page(tabOverview)
	h.wantTexts("the page", "Agent Sandbox", "Sandboxes", "Image can’t be pulled")
	h.wantNoTexts("the page", "Open Pod")
	h.page(tabSpec)
	h.wantTexts("Spec & status", "Specification Details", "Conditions (3)")
	// The Overview says how it stands; here the conditions start folded.
	h.wantNoTexts("Spec & status", "(DependenciesNotReady)")
	h.click("Conditions (3)")
	h.settle()
	h.wantTexts("the conditions", "(DependenciesNotReady)")
}

func TestSandboxObjectFailed(t *testing.T) {
	h := sandboxHarness(t, "on")
	now := time.Now()
	h.route("/api/capabilities", map[string]any{"logs": true})
	h.route("/api/resources/pods/"+sbNS+"/failed", map[string]any{"resource": sbObjJSON(t, `{"metadata":{"name":"failed","namespace":"`+sbNS+`"},"status":{"phase":"Failed",
		"containerStatuses":[{"name":"agent","state":{"terminated":{"exitCode":3,"reason":"Error"}}}]}}`)})
	h.sbObjOpen(sbObjSandboxItem, "failed", sbObjOwnedPod("failed"), sbObjFixture(now, sbObjSandboxItem, "failed", nil,
		sbCond(now, "Ready", "False", "PodFailed", "Pod failed", time.Hour), sbCond(now, "Finished", "True", "PodFailed", "Pod failed", time.Hour)))
	h.page(tabOverview)
	h.wantTexts("the page", `Container "agent" exited with code 3 (Error).`, "Pod logs →", " · Failed", "Logs →")
	h.click("Pod logs →")
	h.settle()
	if d := h.app.detail; d.item.Kind != "Pod" || d.name != "failed" || !d.full || d.tab != tabLogs {
		t.Errorf("Pod logs opened %s %s on %s", d.item.Kind, d.name, d.tab)
	}
}

func TestSandboxObjectSuspension(t *testing.T) {
	h := sandboxHarness(t, "on")
	now := time.Now()
	suspended := map[string]any{"operatingMode": "Suspended"}
	h.sbObjOpen(sbObjSandboxItem, "foreign", `{"ownership":{"children":{"complete":true}}}`, sbObjFixture(now, sbObjSandboxItem, "foreign", suspended,
		sbCond(now, "Suspended", "False", "PodNotOwned", "Refused to delete pod because it is not owned by this sandbox", time.Hour),
		sbCond(now, "Ready", "False", "SandboxSuspended", "Sandbox is suspending", time.Hour)))
	command := health.PodOwnersCommand(sbNS, "foreign")
	h.wantTexts("the refused one", "Suspension blocked", "Requested: Suspended · Observed: refused (PodNotOwned)", "Conflicting Pod",
		"Not owned by this Sandbox — controller refuses to delete it", command, "Open conflicting Pod")
	if strings.Contains(h.allText(), "("+command+")") {
		t.Error("the next step repeats the command its own row has")
	}
	h.wantNoTexts("the refused one", "Also reported", "Open Pod")

	h.sbObjOpen(sbObjSandboxItem, "suspended", "", sbObjFixture(now, sbObjSandboxItem, "suspended", suspended,
		sbCond(now, "Suspended", "True", "PodTerminated", "Pod has been terminated", time.Hour), sbCond(now, "Ready", "False", "SandboxSuspended", "Sandbox is suspended", time.Hour)))
	h.wantTexts("the suspended one", "Controller confirms suspension", "Terminated (reported by controller)",
		"Pod visibility unknown — Radar couldn’t read every Pod that could belong to it")
}

func TestSandboxObjectClaim(t *testing.T) {
	h := sandboxHarness(t, "on")
	now := time.Now()
	h.sbObjOpen(sbObjClaimItem, "claim-missing-pool", "", sbObjFixture(now, sbObjClaimItem, "claim-missing-pool", map[string]any{"warmPoolRef": map[string]any{"name": "no-such-pool"}},
		sbCond(now, "Ready", "False", "WarmPoolNotFound", `SandboxWarmPool "no-such-pool" not found`, time.Hour)))
	h.wantTexts("the claim", "Warm pool not found", "no-such-pool", "  not found", "not bound", "Browse warm pools in this namespace →", "Browse warm pools")
	h.wantNoTexts("the claim", "Open Sandbox")

	h.sbObjOpen(sbObjClaimItem, "over", "", sbObjFixture(now, sbObjClaimItem, "over", map[string]any{"warmPoolRef": map[string]any{"name": "warm"},
		"lifecycle": map[string]any{"shutdownTime": now.Add(-2 * time.Hour).Format(time.RFC3339), "shutdownPolicy": "Delete"}},
		sbCond(now, "Ready", "False", "ClaimExpired", "Claim expired; cleanup initiated", time.Hour)))
	h.wantTexts("the expired claim", "expired 2h ago", "Controller initiated cleanup. Cleanup outcome unknown.", "not bound (expired)", " · 0/2 ready", "Delete")
	h.click("Browse warm pools")
	h.settle()
	if h.app.page != pageSandbox || h.app.sandbox.tab != sandboxTabWarmPools {
		t.Errorf("Browse warm pools went to %q, screen %d", h.app.page, h.app.sandbox.tab)
	}
	if posts := h.postsOf("/api/cluster/namespace"); len(posts) != 1 || !strings.Contains(posts[0].body, sbNS) {
		t.Errorf("the namespace filter was set by %+v", posts)
	}
}

func sbObjPoolOpen(h *harness) *detailState {
	now := time.Now()
	owned := func(kind, name string) map[string]any {
		return map[string]any{"ownerReferences": []any{map[string]any{"kind": kind, "name": name, "controller": true}}}
	}
	member := func(name, pool string, conds ...map[string]any) map[string]any {
		o := sbObjFixture(now, sbObjSandboxItem, name, nil, conds...)
		for k, v := range owned("SandboxWarmPool", pool) {
			o["metadata"].(map[string]any)[k] = v
		}
		return o
	}
	ready := sbCond(now, "Ready", "True", "Ready", "", time.Hour)
	stuck := []map[string]any{sbCond(now, "PodScheduled", "False", "Unschedulable", "0/4 nodes are available: 4 Too many pods.", time.Hour), sbCond(now, "Ready", "False", "DependenciesNotReady", "Pod exists with phase: Pending", time.Hour)}
	h.route("/api/resources/sandboxes", sbObjList(member("a-ready", "warm", ready), member("warm-4xmkm", "warm", stuck...), member("stranger", "other", ready)))
	claim := func(name, pool, sandbox string, conds ...map[string]any) map[string]any {
		o := sbObjFixture(now, sbObjClaimItem, name, map[string]any{"warmPoolRef": map[string]any{"name": pool}}, conds...)
		if sandbox != "" {
			o["status"].(map[string]any)["sandbox"] = map[string]any{"name": sandbox}
		}
		return o
	}
	h.route("/api/resources/sandboxclaims", sbObjList(claim("c-bound", "warm", "sb-1", ready), claim("c-over", "warm", "sb-2", sbCond(now, "Ready", "False", "ClaimExpired", "", time.Hour)), claim("c-else", "other", "", ready)))
	h.route("/api/changes", []any{map[string]any{"id": "e1", "reason": "Synced", "eventType": "Normal", "timestamp": now}, map[string]any{"id": "e2", "reason": "WarmPoolNotProgressing", "eventType": "Warning",
		"timestamp": now.Add(-time.Hour), "message": "no progress for 10m"}})
	obj := sbObjFixture(now, sbObjPoolItem, "warm", map[string]any{"replicas": 2, "sandboxTemplateRef": map[string]any{"name": "tmpl"}})
	obj["status"] = map[string]any{"observedGeneration": 1, "replicas": 2}
	obj["metadata"].(map[string]any)["generation"] = 3
	return h.sbObjOpen(sbObjPoolItem, "warm", "", obj)
}

func TestSandboxObjectWarmPool(t *testing.T) {
	h := sandboxHarness(t, "on")
	d := sbObjPoolOpen(h)
	h.wantTexts("the pool", "Reserve below target", "0/2 ready", "Can’t schedule · ", "tmpl", "warm-4xmkm", "a-ready", "Show not ready →", "View in Sandboxes →",
		"2 referencing · 1 currently bound · 1 expired  ", "c-bound", "c-over", "WarmPoolNotProgressing", "no progress for 10m", "  (spec is 3)", "View sandboxes", "View claims")
	// Conditions are only said to be missing where the controller writes some.
	h.wantNoTexts("the pool", "stranger", "c-else", "Controller conditions", "Synced")
	if m := h.app.sbObj(d).pool.members; len(m) != 2 || m[0].name != "warm-4xmkm" {
		t.Errorf("members %+v, want the failing one first", m)
	}
	h.click("Show not ready →")
	h.settle()
	f := h.app.sandbox.filters[sandboxTabSandboxes]
	if h.app.page != pageSandbox || h.app.sandbox.tab != sandboxTabSandboxes || f.pool != sbNS+"/warm" || f.state != sbScreenNotReady {
		t.Errorf("Show not ready opened screen %d narrowed to %+v", h.app.sandbox.tab, *f)
	}
}

func TestSandboxObjectWarmPoolUnread(t *testing.T) {
	h := sandboxHarness(t, "on")
	h.route("/api/resources/sandboxes", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"no","error_code":"user_forbidden"}`))
	})
	h.route("/api/resources/sandboxclaims", map[string]any{"items": []any{}, "coverage": map[string]any{"status": "partial", "scope": map[string]any{"type": "namespaces"}, "gaps": []any{}}})
	obj := sbObjFixture(time.Now(), sbObjPoolItem, "warm", map[string]any{"replicas": 2})
	h.sbObjOpen(sbObjPoolItem, "warm", "", obj)
	h.wantTexts("what is unread", "Unknown — no access (missing list sandboxes."+sandboxGroup+")", "Unknown — claims in this namespace were not read in full", "no template", "not reported")
	h.wantNoTexts("what is unread", "No member sandboxes", "none")
}

func TestSandboxObjectFolded(t *testing.T) {
	h := sandboxHarness(t, "on")
	now := time.Now()
	obj := sbObjFixture(now, sbObjSandboxItem, "warm-4xmkm", nil, sbCond(now, "PodScheduled", "False", "Unschedulable", "0/4 nodes are available: 4 Too many pods.", time.Hour),
		sbCond(now, "Ready", "False", "DependenciesNotReady", "Pod exists with phase: Pending", time.Hour))
	obj["metadata"].(map[string]any)["ownerReferences"] = []any{map[string]any{"kind": "SandboxWarmPool", "name": "warm", "controller": true}}
	h.sbObjOpen(sbObjSandboxItem, "warm-4xmkm", "", obj)
	h.wantTexts("a member", "SandboxWarmPool ", "warm", "Warm pool", "Can’t schedule")
	h.wantNoTexts("a member", "Also reported") // the scheduler is the pool row's source
}

func TestSandboxObjectPods(t *testing.T) {
	for name, c := range map[string]struct {
		in   string
		pods int
		none bool
	}{
		"found":                     {`{"children":[{"kind":"Pod","name":"a"},{"kind":"Lease","name":"b"}]}`, 1, false},
		"another group's Pod":       {`{"children":[{"kind":"Pod","group":"x.io","name":"a"}],"ownership":{"children":{"complete":true}}}`, 0, true},
		"no answer":                 {`{}`, 0, false},
		"unavailable":               {`{"ownership":{"unavailableReason":"x","children":{"complete":true}}}`, 0, false},
		"cut off":                   {`{"ownership":{"children":{"truncated":true,"notChecked":[{"kind":"Lease"}]}}}`, 0, false},
		"only other kinds unread":   {`{"ownership":{"children":{"notChecked":[{"kind":"Lease","group":"coordination.k8s.io"}]}}}`, 0, true},
		"Pods unread":               {`{"ownership":{"children":{"notChecked":[{"kind":"Lease"},{"kind":"Pod"}]}}}`, 0, false},
		"an unnamed gap":            {`{"ownership":{"children":{"notChecked":[{}]}}}`, 0, false},
		"incomplete, reason unsaid": {`{"ownership":{"children":{}}}`, 0, false},
	} {
		var rel map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.in), &rel); err != nil {
			t.Fatal(err)
		}
		if got := sbObjPods(rel); len(got.pods) != c.pods || got.none != c.none {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestSandboxObjectImageNextStep(t *testing.T) {
	raw, err := os.ReadFile("../../pkg/agentsandbox/testdata/image_pull_next_steps.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		RegistryDNSNextStep string
		Cases               []struct {
			Name, Reason, Message string
			DNS                   bool
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil || len(v.Cases) == 0 {
		t.Fatal("no vectors", err)
	}
	if v.RegistryDNSNextStep != sbObjRegistryDNSNext {
		t.Errorf("next step %q, want %q", sbObjRegistryDNSNext, v.RegistryDNSNextStep)
	}
	waiting := func(reason, message string) map[string]any {
		return map[string]any{"name": "c", "state": map[string]any{"waiting": map[string]any{"reason": reason, "message": message}}}
	}
	for _, c := range v.Cases {
		pod := map[string]any{"status": map[string]any{"containerStatuses": []any{waiting(c.Reason, c.Message)}}}
		if got := sbObjImageNextStep(c.Reason, pod) != ""; got != c.DNS {
			t.Errorf("%s: %v", c.Name, got)
		}
	}
	mixed := map[string]any{"status": map[string]any{"initContainerStatuses": []any{waiting("ErrImagePull", sbObjDNS)}, "containerStatuses": []any{waiting("ErrImagePull", "401 Unauthorized")}}}
	if got := sbObjImageNextStep("ErrImagePull", mixed); got != "" {
		t.Errorf("two causes read as %q", got)
	}
}

func TestSandboxObjectClaimPool(t *testing.T) {
	w := sandboxFixture("on")
	if p, row := sbObjClaimPool(&w, nil, sbNS, "warm"); p != agentsandbox.Present || row == nil {
		t.Errorf("a listed pool is %q", p)
	}
	if p, _ := sbObjClaimPool(&w, nil, sbNS, "gone"); p != agentsandbox.Absent {
		t.Errorf("a missing pool is %q", p)
	}
	w.WarmPoolsTotal++
	if p, _ := sbObjClaimPool(&w, nil, sbNS, "gone"); p != agentsandbox.Unread {
		t.Errorf("a pool that may have been cut off is %q", p)
	}
	w.WarmPoolsTotal--
	delete(w.Coverage, "warmPools")
	if p, _ := sbObjClaimPool(&w, nil, sbNS, "gone"); p != agentsandbox.Unread {
		t.Errorf("a pool of an unread kind is %q", p)
	}
}

func TestSandboxObjectOtherConditions(t *testing.T) {
	now := time.Now()
	c := func(typ, status, reason string) map[string]any {
		return sbCond(now, typ, status, reason, "", time.Hour)
	}
	for name, x := range map[string]struct {
		conds []map[string]any
		want  string
	}{
		"the reading explains both": {[]map[string]any{c("Ready", "False", "DependenciesNotReady"), c("PodScheduled", "False", "Unschedulable")}, ""},
		"a problem of its own":      {[]map[string]any{c("Ready", "True", ""), c("Degraded", "True", "X"), c("StorageBound", "False", "Y"), c("Suspended", "False", "NotSuspended")}, "Degraded,StorageBound"},
		"not known is no problem":   {[]map[string]any{c("Ready", "True", ""), c("StorageBound", "Unknown", "")}, ""},
	} {
		obj := sbObjFixture(now, sbObjSandboxItem, "s", nil, x.conds...)
		var got []string
		for _, o := range sbObjOtherConditions(obj, sandboxReadingOf(bkUnstructured(obj)).Text, nil) {
			got = append(got, str(o, "type"))
		}
		if strings.Join(got, ",") != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

// Templates and SandboxConfigs have no view of their own in the web UI either.
func TestSandboxTemplateIsGeneric(t *testing.T) {
	h := sandboxHarness(t, "on")
	item := KindItem{Resource: "sandboxtemplates", Kind: "SandboxTemplate", Group: sandboxExtGroup, CRD: true}
	h.sbObjOpen(item, "tmpl", "", sbObjFixture(time.Now(), item, "tmpl", map[string]any{"networkPolicyManagement": "Managed",
		"podTemplate": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "agent", "image": "busybox"}}}}}))
	h.wantTexts("the template", "Specification", "Network Policy Management", "Managed", "Specification Details", "Pod Template")
	if slices.Contains(h.app.objectTabs(h.app.detail), tabSpec) {
		t.Error("a template has a Spec & status tab but no summary")
	}
}
