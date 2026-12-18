package nativeui

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/kagent"
	"github.com/skyhook-io/radar/pkg/substrate"
)

const kaObjNS = "kagent"

// kaObjHarness has kagent's own vectors behind the workspace and behind each
// object's read; sessions as in kagentHarness.
func kaObjHarness(t *testing.T, sessions string) *harness {
	t.Helper()
	h := kagentHarness(t, "on", sessions)
	raw, err := os.ReadFile("../../pkg/kagent/testdata/impact.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Name    string           `json:"name"`
		Objects []map[string]any `json:"objects"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, v := range vectors {
		if !slices.Contains(kagentScenarios, v.Name) {
			continue
		}
		for _, o := range v.Objects {
			path := "/api/resources/" + kaObjPlural[str(o, "kind")] + "/" + str(o, "metadata", "namespace") + "/" + str(o, "metadata", "name")
			if !seen[path] {
				seen[path] = true
				h.route(path, map[string]any{"resource": o})
			}
		}
	}
	return h
}

func (h *harness) kaObjOpen(kind, name string) *detailState {
	h.t.Helper()
	h.app.openDetail(KindItem{Resource: kaObjPlural[kind], Kind: kind, Group: kagent.Group, CRD: true}, kaObjNS, name)
	for range 4 { // each answer asks for the next read
		h.settle()
	}
	return h.app.detail
}

const (
	kaObjRevNow = "84825188790134f61d845b3d14505ed184252476ae5219b07831096d10d00cf3"
	kaObjRevOld = "1111222233334444aaaaaaaa"
)

func kaObjActorRow(name, state string, gen int, newSessions bool, at time.Time) map[string]any {
	revision := cond(newSessions, kaObjRevNow, kaObjRevOld)
	return map[string]any{"atespace": kaObjNS, "name": name, "state": state, "updateTime": at.Format(time.RFC3339),
		"template": map[string]any{"atespace": kaObjNS, "name": "tools-agent-" + revision[:8]}, "node": "node-a.internal",
		"newestSnapshot": map[string]any{"generation": gen, "fidelity": "volumes", "durable": "durable"},
		"kagent": map[string]any{"kind": "agentSession", "sessionId": "0000-" + name, "revision": revision, "newSessions": newSessions, "earlierRevision": !newSessions,
			"agent": map[string]any{"namespace": kaObjNS, "name": "tools-agent"}}}
}

// kaObjSubstrate serves the sessions of tools-agent: 60 of them, one crashed.
func (h *harness) kaObjSubstrate(now time.Time) {
	tier := substrateFixture("on").APITier
	full := map[string]any{"state": "full"}
	crashed := kaObjActorRow("aaaabbbbcccc", "crashed", 3, true, now.Add(-9*time.Minute))
	crashed["cause"], crashed["reason"] = substrate.CauseMemoryLimit, "worker killed"
	h.route("/api/substrate/kagent/agents/kagent/tools-agent/sessions", map[string]any{"agent": map[string]any{"namespace": kaObjNS, "name": "tools-agent"},
		"revisions": []any{
			map[string]any{"revision": kaObjRevNow, "template": map[string]any{"atespace": kaObjNS, "name": "tools-agent-84825188"}, "newSessions": true, "sessions": 40},
			map[string]any{"revision": "9999000011112222", "template": map[string]any{"atespace": kaObjNS, "name": "tools-agent-99990000"}, "ambiguous": true},
		},
		"sessions": map[string]any{"total": 60, "byState": map[string]int{"running": 41, "suspended": 18, "crashed": 1}}, "complete": false, "needAttention": 1,
		"attention": []any{crashed}, "hintedEarlierRevisions": 2, "coverage": map[string]any{"actors": map[string]any{"state": "partial", "code": "capExceeded"}, "templates": map[string]any{"state": "partial"}}})
	h.route("/api/substrate/actors", map[string]any{"apiTier": tier, "coverage": full, "total": 60, "offset": 0, "rows": []any{crashed,
		kaObjActorRow("ddddeeeeffff", "suspended", 12, false, now.Add(-3*time.Hour)), kaObjActorRow("111122223333", "running", 1, true, now.Add(-time.Minute))}})
	template := map[string]any{"atespace": kaObjNS, "name": "tools-agent-84825188", "golden": map[string]any{"state": "ready"}, "actors": map[string]any{"total": 40},
		"kagent": map[string]any{"kind": "agentSession", "revision": kaObjRevNow, "agent": map[string]any{"namespace": kaObjNS, "name": "tools-agent"}}}
	old := map[string]any{"atespace": kaObjNS, "name": "tools-agent-11112222", "golden": map[string]any{"state": "ready"}, "actors": map[string]any{"total": 20},
		"kagent": map[string]any{"kind": "agentSession", "revision": kaObjRevOld, "agent": map[string]any{"namespace": kaObjNS, "name": "tools-agent"}}}
	h.route("/api/substrate/templates", map[string]any{"apiTier": tier, "coverage": map[string]any{"actors": map[string]any{"state": "partial"}, "templates": full}, "templates": []any{template, old}})
	h.route("/api/substrate/templates/kagent/tools-agent-84825188", map[string]any{"apiTier": tier, "template": template, "spec": map[string]any{"createTime": now.Add(-26 * time.Hour).Format(time.RFC3339)}})
	h.route("/api/substrate/templates/kagent/tools-agent-11112222", map[string]any{"apiTier": tier, "template": old})
}

func TestKagentAgentPage(t *testing.T) {
	h := kaObjHarness(t, "")
	d := h.kaObjOpen(kagent.KindAgent, "spike-edit-agent")
	if got, want := h.app.objectTabs(d), []string{tabOverview, tabSpec, tabRelated, tabEvents, tabYAML}; !slices.Equal(got, want) {
		t.Errorf("drawer tabs %q, want %q", got, want)
	}
	h.wantTexts("the drawer", "Latest change blocked", "New sessions revision 7ce964032f70", "At a glance", "Reported by kagent", "7ce964032f70", "Last revision prepared by kagent",
		"Model missing · no-such-model", "Latest change’s declared model", "Placement", "Not read", "Conversation outcomes", "Not visible to Radar",
		"Configuration of the latest change (blocked)", "Agent model", "Absent", "ModelConfig kagent/no-such-model", "About", "kagent conditions")
	h.page(tabOverview)
	if got := h.app.objectTabs(h.app.detail); !slices.Equal(got[:6], kaObjTabOrder) && !slices.Equal(got, []string{tabOverview, tabKagentSessions, tabKagentRevisions, tabSpec, tabHistory, tabYAML, tabTopology}) {
		t.Errorf("page tabs %q", got)
	}
	if !strings.Contains(h.allText(), "New sessions still run revision 7ce964032f70, prepared before this change.") {
		t.Error("the page doesn't say what new sessions still run")
	}
	h.page(tabSpec)
	h.wantTexts("the spec tab", "Spec", "Template", "Harness")
	h.wantNoTexts("the spec tab", "Dependencies", "Conversation outcomes")
	h.page(tabKagentRevisions)
	h.wantTexts("revisions without Substrate", "Not compiled", "Latest change, blocked", "New sessions start here", "Open Substrate settings")
	h.wantNoTexts("revisions without Substrate", "GOLDEN SNAPSHOT", "SESSIONS")
	h.page(tabKagentSessions)
	h.wantTexts("sessions without Substrate", "Open Substrate settings")
}

func TestKagentAgentReferences(t *testing.T) {
	h := kaObjHarness(t, "")
	h.kaObjOpen(kagent.KindAgent, "tools-agent")
	h.page(tabOverview)
	h.wantTexts("the page", "MCP server", "Discovery failed", "Tools offered: unknown.", "Harness", "Worker pool")
	// A model the caller's list names and an object read agree.
	h.wantTexts("the page", "References resolved · default-model-config")
	h.click("MCP servers →")
	h.settle()
	if h.app.kagent.tab != kagentTabServers || h.app.detail != nil {
		t.Errorf("the Tools row led to %q, detail %v", h.app.kagent.tab, h.app.detail)
	}
}

func TestKagentAgentUnlisted(t *testing.T) {
	h := kaObjHarness(t, "")
	h.api.mu.Lock()
	h.api.kagent = "denied"
	h.api.mu.Unlock()
	h.app.kagent.due = nil // ask again
	h.app.kagent.ws = loaded[kagentWorkspace]{}
	h.kaObjOpen(kagent.KindAgent, "tools-agent")
	h.wantTexts("an unlisted Agent", "Radar cannot compose this Agent’s workspace from its list read. The individual object reads below use your get access.",
		"Dependencies", "Sessions")
}

func TestKagentSessionsAndReturn(t *testing.T) {
	h := kaObjHarness(t, "on")
	h.kaObjSubstrate(time.Now())
	h.kaObjOpen(kagent.KindAgent, "tools-agent")
	h.page(tabKagentSessions)
	h.settle()
	h.wantTexts("sessions", "session …bbbbcccc", "session …eeeeffff", "Current", "Earlier", "848251887901", "Snapshot generation 12", "SAVED SESSION STATE", "List its sessions in Agent Substrate →",
		"Conversation outcomes: not visible to Radar.", "1–3 of 60 · needs attention first", "Next",
		"Lower bounds apply. Radar did not read every actor in atespace kagent, which holds more than its read limit. Some templates were unread, so more sessions may belong to this Agent.")
	h.wantNoTexts("sessions", "KAGENT AGENT")
	if !strings.Contains(h.allText(), "at least 60 sessions · at least 40 on the new-sessions revision, at least 20 on other revisions · at least 1 needs attention") ||
		!strings.Contains(h.allText(), "Recover crashed sessions through kagent’s SessionService/RevertSession") {
		t.Errorf("sessions say %s", h.allText())
	}
	h.click("Open actor 111122223333")
	h.settle()
	if r := h.app.substrate.route; r.actor == nil || r.actor.Name != "111122223333" || h.app.page != pageSubstrate {
		t.Fatalf("the row opened %+v on %q", r, h.app.page)
	}
	h.wantTexts("the actor's page", "Agent: tools-agent")
	h.click("Back to Agent: tools-agent")
	h.settle()
	if d := h.app.detail; d == nil || !d.full || d.name != "tools-agent" || d.tab != tabKagentSessions || h.app.page != pageKagent {
		t.Fatalf("the way back led to %+v on %q", h.app.detail, h.app.page)
	}
	h.click("List its sessions in Agent Substrate →")
	h.settle()
	if got := h.app.substrate.route.filter["agent"]; got != "kagent/tools-agent" {
		t.Errorf("the list is of %q", got)
	}
	h.wantNoTexts("another way in", "Agent: tools-agent")
}

func TestKagentRevisionsTab(t *testing.T) {
	h := kaObjHarness(t, "on")
	h.kaObjSubstrate(time.Now())
	h.kaObjOpen(kagent.KindAgent, "tools-agent")
	h.page(tabKagentRevisions)
	for range 3 {
		h.settle()
	}
	h.wantTexts("revisions", "TEMPLATE CREATED", "GOLDEN SNAPSHOT", "Earlier", "≥40", "≥20", "Not counted", "Ambiguous — not counted for this Agent", "Not reported or unread",
		"Revision 999900001111: ambiguous attribution; sessions not counted.", "Inspect unattributed sessions →")
	if !strings.Contains(h.allText(), "At least 2 sessions have unprovable earlier revisions.") {
		t.Error("the hinted sessions are missing")
	}
	h.click("Inspect unattributed sessions →")
	h.settle()
	if f := h.app.substrate.route.filter; f["kagent"] != "unattributed" || f["atespace"] != kaObjNS {
		t.Errorf("filter %v", f)
	}
}

func TestKagentDependencyPages(t *testing.T) {
	h := kaObjHarness(t, "")
	w := kagentFixture(t, false)
	h.kaObjOpen(kagent.KindModelConfig, "spike-missing-secret")
	h.wantTexts("a model", "API key Secret missing", "Credential", "Model configuration; credential values are never read", "Used by", "ROLE / EFFECT", "Agent model", "blocked (first reported cause)")
	h.page(tabOverview)
	if got := h.app.objectTabs(h.app.detail); slices.Contains(got, tabKagentSessions) || got[1] != tabSpec {
		t.Errorf("a model's tabs %q", got)
	}
	h.app.closeDetail()
	for _, s := range w.MCPServers {
		h.kaObjOpen(kagent.KindRemoteMCPServer, s.Ref.Name)
		h.wantTexts("server "+s.Ref.Name, "Tools offered", "Header sources", "URL", kaMCPStatus(s.Reading, &s.Failing))
		h.app.closeDetail()
	}
}

func TestKagentReferenceState(t *testing.T) {
	now := time.Now()
	model := kagent.ObjectRef{Kind: kagent.KindModelConfig, Group: kagent.Group, Namespace: "a", Name: "m"}
	unread := kagent.Reference{Role: "model", Target: model, State: "unread", Unread: "denied"}
	read := &loaded[ResourceRead]{ok: true}
	read.data.Resource = sbObjJSON(t, `{"kind":"ModelConfig","metadata":{"name":"m","namespace":"a"},"spec":{"provider":"OpenAI","model":"gpt","apiKeySecret":"s","apiKeySecretKey":"k"}}`)
	fail := func(status int) *loaded[ResourceRead] {
		return &loaded[ResourceRead]{err: &APIError{Status: status, Message: "no"}}
	}
	for _, x := range []struct {
		what   string
		ref    kagent.Reference
		direct *loaded[ResourceRead]
		state  string
		text   string
		unread string
		grant  bool
	}{
		{"still reading", unread, &loaded[ResourceRead]{}, "unread", "Unread", "Reading this object directly…", false},
		{"no access", unread, fail(http.StatusForbidden), "unread", "Unread", "", true},
		{"gone", unread, fail(http.StatusNotFound), "absent", "Absent", "", false},
		{"failed", unread, &loaded[ResourceRead]{err: errors.New("x")}, "unread", "Unread", "Not read: denied.", false},
		{"outside the pin", kagent.Reference{Target: model, State: "unread", Unread: "outside_namespace_pin"}, read, "unread", "Unread", "Not read: outside_namespace_pin.", false},
		{"not permitted", kagent.Reference{Target: model, State: "notPermitted"}, nil, "notPermitted", "Not permitted by allowedNamespaces", "", false},
		{"declared", kagent.Reference{Target: model, State: "declared"}, nil, "declared", "Declared · not read here", "", false},
	} {
		v := kaObjReference(x.ref, nil, x.direct, now)
		if v.state != x.state || v.text != x.text || v.unread != x.unread || v.grant != x.grant {
			t.Errorf("%s: %+v", x.what, v)
		}
	}
	v := kaObjReference(unread, nil, read, now)
	if v.state != "present" || v.credential == nil || v.provider != "OpenAI" || kagentCredential(*v.credential) != "a/s · key k" {
		t.Errorf("read directly: %+v", v)
	}
	harness := kagent.Reference{Target: kagent.ObjectRef{Kind: kagent.KindHarness, Group: kagent.Group, Name: "h"}, State: "present"}
	if v := kaObjReference(harness, nil, fail(http.StatusForbidden), now); v.text != "kagent reports no status for Harnesses" || v.level != health.LevelNeutral {
		t.Errorf("a harness: %+v", v)
	}
}

func TestKagentToolsFact(t *testing.T) {
	server := kagent.ObjectRef{Kind: kagent.KindRemoteMCPServer, Group: kagent.Group, Namespace: "a", Name: "s"}
	w := &kagentWorkspace{}
	w.MCPServers = []kagent.MCPServerView{{Ref: server, ToolsOfferedKnown: true}}
	x := &kagent.AgentView{MCPServers: kagent.MCPSummary{Declared: 1}, References: []kagent.Reference{{Role: "mcpServer", Target: server}}}
	if f := kaObjToolsFact(x, w); f.text != "1 MCP server · 0 failing · 0 missing tools" || f.level != health.LevelNeutral || f.source != "" {
		t.Errorf("known: %+v", f)
	}
	if f := kaObjToolsFact(x, &kagentWorkspace{}); f.text != "1 MCP server · 0 failing · Missing tools unknown" || f.level != health.LevelUnknown {
		t.Errorf("unread server: %+v", f)
	}
	x.Incomplete, x.MCPServers.Unread, x.ToolsNotOffered = true, 1, []kagent.ToolAsk{{Server: server, Tool: "t"}}
	if f := kaObjToolsFact(x, w); f.text != "≥1 MCP servers · ≥0 failing · ≥1 missing tools" || f.level != health.LevelDegraded || f.source != "1 unread" {
		t.Errorf("incomplete: %+v", f)
	}
}

func TestKagentRevisionRows(t *testing.T) {
	rows, total := kaObjRevisions(kagent.AgentRevisions{LatestSuccessful: "a"}, "blocked", nil, nil)
	if total != 2 || len(rows) != 2 || rows[0].name("blocked") != "Not compiled" || !rows[1].current {
		t.Errorf("blocked: %+v of %d", rows, total)
	}
	if text, sub := (kaObjRevision{revision: "a", current: true, desired: true}).role("prepared"); text != "New sessions start here" || sub != "Latest change" {
		t.Errorf("role %q, %q", text, sub)
	}
	data := &kagentAgentSessions{}
	for i := range 60 {
		data.Revisions = append(data.Revisions, substrate.KagentAgentRevision{Revision: string(rune('A' + i))})
	}
	if rows, total := kaObjRevisions(kagent.AgentRevisions{}, "preparing", data, nil); len(rows) != kaObjRevisionsShown || total != 61 || rows[0].name("preparing") != "Not reported" {
		t.Errorf("%d of %d, first %+v", len(rows), total, rows[0])
	}
	if got := (kaObjRevision{}).sessions(true, true); got != "Not read" {
		t.Errorf("nothing read: %q", got)
	}
}

func TestKagentBadge(t *testing.T) {
	obj := sbObjJSON(t, `{"kind":"Agent","metadata":{"name":"x","generation":3},"status":{"observedGeneration":2,"conditions":[{"type":"Ready","status":"True","observedGeneration":2}]}}`)
	status, sessions := kaObjBadges(kagent.KindAgent, obj, time.Now())
	if status.Label != "Latest change not yet processed" || sessions != "New sessions none prepared" {
		t.Errorf("%q, %q", status.Label, sessions)
	}
}

func TestKagentPoolReference(t *testing.T) {
	ref := kagent.Reference{State: "present", Target: kagent.ObjectRef{Kind: kagent.KindWorkerPool, Namespace: "a", Name: "p"}}
	three := int64(3)
	kube := &substrate.Pool{Namespace: "a", Name: "p", Desired: &three, Pods: &substrate.PoolPods{Ready: 2}, Health: "degraded"}
	read := func(state string, pool *substrate.PoolRow, err error) *kaObject {
		o := &kaObject{pools: map[string]*subWorkerRead[subPoolDetail]{"a/p": {}}}
		o.substrate.ok = true
		o.substrate.data.APITier.State = state
		o.substrate.data.Pools = []substrate.PoolRow{{Namespace: "a", Name: "p", Kubernetes: kube}}
		q := o.pools["a/p"]
		q.err = err
		if pool != nil {
			q.ok, q.data.Pool = true, *pool
		}
		return o
	}
	for _, x := range []struct {
		what  string
		o     *kaObject
		text  string
		level health.Level
	}{
		{"room", read("connected", &substrate.PoolRow{Capacity: substrate.CapacityFree}, nil), "Active workers available", health.LevelUnknown},
		{"not connected", read("notConfigured", &substrate.PoolRow{Capacity: substrate.CapacityFree}, nil), "2 ready of 3 · from Kubernetes", health.LevelDegraded},
		{"gone", read("connected", nil, &APIError{Status: http.StatusNotFound, Code: "notFound"}), "WorkerPool missing", health.LevelUnhealthy},
		{"nothing read", &kaObject{}, "Reading worker pool…", health.LevelUnknown},
	} {
		if text, _, level := x.o.kaObjPool(ref, true); text != x.text || level != x.level {
			t.Errorf("%s: %q %q, want %q %q", x.what, text, level, x.text, x.level)
		}
	}
	if text, _, _ := (&kaObject{}).kaObjPool(ref, false); text != "Substrate's pools aren't readable with this connection." {
		t.Errorf("without Substrate: %q", text)
	}
}
