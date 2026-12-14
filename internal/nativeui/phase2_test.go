package nativeui

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCategorizeMatchesTheWebSidebar(t *testing.T) {
	secs := categorize([]APIResource{
		{Group: "cert-manager.io", Kind: "Issuer", Name: "issuers", Namespaced: true, IsCRD: true, Verbs: []string{"list"}},
		{Group: "cert-manager.io", Kind: "Certificate", Name: "certificates", Namespaced: true, IsCRD: true, Verbs: []string{"list"}},
		{Group: "cert-manager.io", Kind: "Certificate", Name: "certificates", Namespaced: true, IsCRD: true, Verbs: []string{"list"}},
		{Group: "argoproj.io", Kind: "Application", Name: "applications", Namespaced: true, IsCRD: true, Verbs: []string{"get"}},
		{Group: "", Kind: "Endpoints", Name: "endpoints", Namespaced: true, Verbs: []string{"list"}},
		{Group: "metrics.k8s.io", Kind: "PodMetrics", Name: "pods", Namespaced: true, Verbs: []string{"list"}},
		{Group: "policies.example.io", Kind: "Policy", Name: "policies", IsCRD: true, Verbs: []string{"list"}},
	})
	var titles []string
	byTitle := map[string]KindSection{}
	for _, s := range secs {
		titles = append(titles, s.Title)
		byTitle[s.Title] = s
	}
	want := []string{"Workloads", "Networking", "Configuration", "Storage", "Access Control", "Cluster", "Cert Manager", "Example Policies"}
	if !slices.Equal(titles, want) {
		t.Fatalf("titles %q, want %q", titles, want)
	}
	var kinds []string
	for _, it := range byTitle["Networking"].Items {
		kinds = append(kinds, it.Label)
	}
	if !slices.Equal(kinds, []string{"Endpoints", "EndpointSlice", "Ingress", "IngressClass", "NetworkPolicy", "Service"}) {
		t.Fatalf("networking %q", kinds)
	}
	if got := byTitle["Cert Manager"].Items; len(got) != 2 || got[0].Label != "Certificate" || !got[0].CRD || got[0].groupParam() != "cert-manager.io" {
		t.Fatalf("items %+v", got)
	}
	if p := byTitle["Example Policies"].Items[0]; p.Label != "Policy" || !p.Cluster {
		t.Fatalf("cluster CRD %+v", p)
	}
}

func TestCatalogForRef(t *testing.T) {
	cat := NewCatalog([]APIResource{
		{Group: "", Kind: "Endpoints", Name: "endpoints", Namespaced: true, Verbs: []string{"list"}},
		{Group: "example.io", Kind: "Service", Name: "services", Namespaced: true, IsCRD: true, Verbs: []string{"list"}},
	})
	for _, c := range []struct {
		kind, group, wantID string
	}{
		{"Deployment", "", "deployments.apps"},
		{"Deployment", "apps", "deployments.apps"},
		{"Service", "", "services"},
		{"Service", "example.io", "services.example.io"},
		{"Endpoints", "", "endpoints"},
	} {
		got, ok := cat.ForRef(c.kind, c.group)
		if !ok || got.ID() != c.wantID {
			t.Errorf("ForRef(%s, %q) = %s %v, want %s", c.kind, c.group, got.ID(), ok, c.wantID)
		}
	}
	if _, ok := cat.ForRef("Nope", ""); ok {
		t.Error("unknown kind resolved")
	}
	// Built-in groups never go on list reads: only CRDs disambiguate.
	if it, _ := cat.ByID("deployments.apps"); it.groupParam() != "" {
		t.Error("a built-in kind sent its group")
	}
}

func TestRelatedGroupsOrdersAndSkipsNonReferences(t *testing.T) {
	raw := map[string]json.RawMessage{
		"children":           json.RawMessage(`[{"kind":"Pod","namespace":"d","name":"p1"}]`),
		"owner":              json.RawMessage(`{"kind":"Deployment","namespace":"d","name":"web"}`),
		"owners":             json.RawMessage(`[{"kind":"Deployment","namespace":"d","name":"web"}]`),
		"ownership":          json.RawMessage(`{"complete":true}`),
		"istioServiceDomain": json.RawMessage(`"cluster.local"`),
		"futureFamily":       json.RawMessage(`[{"kind":"Widget","name":"w"}]`),
		"pods":               json.RawMessage(`[]`),
	}
	got := RelatedGroups(raw)
	titles := []string{}
	for _, g := range got {
		titles = append(titles, g.Title)
	}
	if strings.Join(titles, ",") != "Owner,Children,futureFamily" {
		t.Fatalf("titles %v", titles)
	}
	if len(got[0].Refs) != 1 {
		t.Fatalf("owner and owners should fold into one ref: %+v", got[0].Refs)
	}
}

func TestEventsForMatchesUIDAndSortsNewestFirst(t *testing.T) {
	ev := func(name, uid, reason, ts string) map[string]any {
		return map[string]any{"reason": reason, "lastTimestamp": ts,
			"involvedObject": map[string]any{"kind": "Pod", "namespace": "d", "name": name, "uid": uid}}
	}
	rows := EventsFor([]map[string]any{
		ev("web", "u1", "Old", "2026-12-13T09:00:00Z"),
		ev("web", "u1", "New", "2026-12-13T10:00:00Z"),
		ev("web", "u0", "Predecessor", "2026-12-13T11:00:00Z"),
		ev("api", "u2", "Other", "2026-12-13T11:00:00Z"),
	}, "Pod", "d", "web", "u1")
	if len(rows) != 2 || rows[0].Reason != "New" || rows[1].Reason != "Old" || rows[0].Count != 1 {
		t.Fatalf("rows %+v", rows)
	}
}

func TestOverviewPodContainersAndSecretKeys(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	p := pod("web", "d", "Running", "")
	p["spec"] = map[string]any{"nodeName": "n1", "containers": []any{map[string]any{"name": "app", "image": "nginx:1"}}}
	p["status"].(map[string]any)["containerStatuses"] = []any{map[string]any{
		"name": "app", "ready": true, "restartCount": float64(3),
		"state": map[string]any{"running": map[string]any{"startedAt": "2026-12-13T23:00:00Z"}},
	}}
	secs := Overview(p, "Pod", now)
	var containers *Grid
	for _, s := range secs {
		if s.Title == "Containers" {
			containers = s.Grid
		}
	}
	if containers == nil || len(containers.Rows) != 1 {
		t.Fatalf("containers %+v", containers)
	}
	if row := containers.Rows[0]; row[1] != "Running 1h" || row[2] != "true" || row[3] != "3" || containers.Tones[0] != ToneHealthy {
		t.Fatalf("row %v tones %v", row, containers.Tones)
	}

	secret := map[string]any{"metadata": map[string]any{"name": "s"}, "type": "Opaque",
		"data": map[string]any{"password": "aHVudGVyMg==", "user": "YWRh"}}
	for _, s := range Overview(secret, "Secret", now) {
		for _, f := range s.Fields {
			if strings.Contains(f.Value, "aHVudGVyMg==") {
				t.Fatal("secret value in overview")
			}
		}
		for _, tag := range s.Tags {
			if strings.Contains(tag, "aHVudGVyMg==") {
				t.Fatal("secret value in overview tags")
			}
		}
	}
}

func TestConditionTonePolarity(t *testing.T) {
	if conditionTone("Ready", "True") != ToneHealthy || conditionTone("Ready", "False") != ToneUnhealthy {
		t.Error("Ready polarity")
	}
	if conditionTone("MemoryPressure", "False") != ToneHealthy || conditionTone("MemoryPressure", "True") != ToneUnhealthy {
		t.Error("pressure polarity")
	}
}

func TestReadSSE(t *testing.T) {
	var got []StreamEvent
	in := "event: a\ndata: {\"x\":1}\n\n: comment\nevent: b\ndata: line1\ndata: line2\n\n"
	if err := readSSE(strings.NewReader(in), func(e StreamEvent) { got = append(got, e) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "a" || string(got[0].Data) != `{"x":1}` || string(got[1].Data) != "line1\nline2" {
		t.Fatalf("events %+v", got)
	}
}

func TestCoalescerBatchesBursts(t *testing.T) {
	var mu sync.Mutex
	var batches []changeBatch
	co := newCoalescer(30*time.Millisecond, func(b changeBatch) {
		mu.Lock()
		batches = append(batches, b)
		mu.Unlock()
	})
	for i := 0; i < 100; i++ {
		co.add(StreamEvent{Name: "k8s_event", Data: []byte(`{"kind":"Pod","namespace":"d","name":"p"}`)})
	}
	co.add(StreamEvent{Name: "heartbeat"})
	co.add(StreamEvent{Name: "k8s_event", Data: []byte(`not json`)})
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(batches) != 1 || !batches[0].kinds["Pod"] || !batches[0].objects["Pod/d/p"] || batches[0].cluster {
		t.Fatalf("batches %+v", batches)
	}
}
