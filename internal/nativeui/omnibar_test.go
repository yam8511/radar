package nativeui

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

func searchFixture() map[string]any {
	return map[string]any{
		"hits": []any{
			map[string]any{"kind": "Pod", "namespace": "default", "name": "web-1", "matched": []any{map[string]any{"token": "web", "site": "name"}},
				"summaryContext": map[string]any{"health": "unhealthy", "issueCount": 2}},
			map[string]any{"kind": "Service", "namespace": "default", "name": "web", "matched": []any{map[string]any{"token": "web", "site": "content:spec.selector"}}},
			map[string]any{"kind": "Certificate", "group": "cert-manager.io", "namespace": "default", "name": "tls-web"},
		},
		"total": 3, "total_matched": 41,
		"coverage": map[string]any{"status": "complete", "gaps": []any{}},
	}
}

func omniHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.api.routes = map[string]any{"/api/search": searchFixture()}
	return h
}

func (h *harness) ctrlK() {
	h.tt.Key(ui.Cmd, ui.KeyK)
	h.settle()
}

func (h *harness) search(text string) {
	h.t.Helper()
	h.ctrlK()
	h.tt.Type(text)
	h.until("the search to answer "+text, func() bool { return h.app.omni.current() })
	h.settle()
}

func TestOmnibarOpensWithViewsAndActions(t *testing.T) {
	h := omniHarness(t)
	if h.tt.HasText("Go to Issues") {
		t.Fatal("the palette shows before it is opened")
	}
	h.ctrlK()
	h.wantTexts("launcher", "VIEWS", "Go to Home", "Go to Cost", "g c", "ACTIONS", "Toggle Theme", "↑↓ navigate")
	if h.tt.HasText("Go to GPUs") {
		t.Error("GPUs is offered on a cluster without any")
	}
	if h.tt.HasText("RESOURCES") {
		t.Error("the empty box shows a resources section")
	}
	h.tt.Key(0, ui.KeyDown)
	h.tt.Key(0, ui.KeyDown)
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if h.app.page != pageIssues || h.app.omni.open {
		t.Errorf("third row opened page %q, open %v; want Issues, closed", h.app.page, h.app.omni.open)
	}
}

func TestOmnibarFindsResources(t *testing.T) {
	h := omniHarness(t)
	var saved map[string][]RecentResource
	h.app.SaveRecents = func(r map[string][]RecentResource) error { saved = r; return nil }
	h.search("web")
	h.wantTexts("results", "RESOURCES", "showing 3 of 41", "2 issues", "in spec", "web-1")
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if h.app.detail == nil || h.app.detail.name != "web-1" || h.app.item.Kind != "Pod" || h.app.page != "" {
		t.Fatalf("Enter did not open the first hit: detail %+v page %q", h.app.detail, h.app.page)
	}
	if got := saved["kind-demo"]; len(got) != 1 || got[0].Name != "web-1" {
		t.Errorf("saved recents %v", saved)
	}
	if h.app.omni.text != "" {
		t.Errorf("the box kept %q after opening a result", h.app.omni.text)
	}
	h.ctrlK()
	h.wantTexts("launcher", "RECENTLY VIEWED", "web-1")

	h.app.context = "prod"
	h.settle()
	if h.tt.HasText("RECENTLY VIEWED") {
		t.Error("another cluster's recents show")
	}
}

func TestOmnibarSearchNamesOnlyItsOwnNamespaces(t *testing.T) {
	h := omniHarness(t)
	h.app.setNamespaces([]string{"default"})
	h.settle()
	h.ctrlK()
	if got := h.app.omni.query(); got != "ns:default" {
		t.Fatalf("the picked namespace is not a filter: %q", got)
	}
	h.tt.Type("zzz")
	h.settle()
	h.click("Remove ns:default filter")
	h.until("the wider search", func() bool { return h.app.omni.current() })
	if got := h.app.omni.resultOf; got != "zzz" {
		t.Errorf("searched %q after removing the filter, want zzz", got)
	}
	if !h.app.omni.open || !h.app.omni.focused {
		t.Error("removing a filter closed the box or took its focus")
	}
}

func TestOmnibarFilterSuggestions(t *testing.T) {
	h := omniHarness(t)
	h.ctrlK()
	h.tt.Type("ns:")
	h.settle()
	h.wantTexts("suggestions", "NS", "default", "kube-system")
	h.tt.Key(0, ui.KeyDown)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if got := h.app.omni.query(); got != "ns:kube-system" || h.app.omni.text != "" {
		t.Fatalf("query %q text %q, want the second suggestion as a pill", got, h.app.omni.text)
	}
	h.tt.Type("label:app=web ")
	h.tt.Frame()
	if got := h.app.omni.query(); got != "ns:kube-system label:app=web" || h.app.omni.text != "" {
		t.Fatalf("query %q text %q, want a pill for a whole modifier", got, h.app.omni.text)
	}
	h.tt.Key(0, ui.KeyBackspace)
	h.tt.Frame()
	if h.app.omni.text != "label:app=web" || len(h.app.omni.pills) != 1 {
		t.Fatalf("Backspace left text %q pills %v, want the last pill as text", h.app.omni.text, h.app.omni.pills)
	}
	h.tt.Type("2")
	h.tt.Frame()
	if h.app.omni.text != "label:app=web2" {
		t.Errorf("typing went to %q, want after the pill's text", h.app.omni.text)
	}
}

func TestOmnibarEscapeKeepsTheQueryAndLeavesTheKeyboard(t *testing.T) {
	h := omniHarness(t)
	h.search("web")
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.omni.open || h.app.omni.text != "web" {
		t.Fatalf("open %v text %q after Escape", h.app.omni.open, h.app.omni.text)
	}
	dark := h.app.shell.dark
	h.tt.TypeKey(0, ui.KeyT, "t")
	h.settle()
	if h.app.omni.text != "web" || h.app.shell.dark == dark {
		t.Errorf("t after Escape typed into the box (%q) instead of switching the theme", h.app.omni.text)
	}
	h.ctrlK()
	h.tt.Type("db")
	h.tt.Frame()
	if h.app.omni.text != "db" {
		t.Errorf("Ctrl+K did not select the old query: %q", h.app.omni.text)
	}
}

func TestOmnibarClosesOnAPressOutside(t *testing.T) {
	h := omniHarness(t)
	h.ctrlK()
	h.tt.ClickAt(1200, 850)
	h.settle()
	if h.app.omni.open {
		t.Error("a press on the page left the palette open")
	}
}

func TestOmnibarKindCommandListsTheKind(t *testing.T) {
	h := omniHarness(t)
	h.api.routes["/api/search"] = map[string]any{"hits": []any{}, "coverage": map[string]any{"status": "complete", "gaps": []any{}}}
	h.app.showPage(pageIssues)
	h.settle()
	h.search("certif")
	h.wantTexts("results", "RESOURCE KINDS", "No matches in what Radar searched.", "Search Events")
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if h.app.page != "" || h.app.item.Kind != "Certificate" {
		t.Errorf("opened page %q kind %q, want the Certificate list", h.app.page, h.app.item.Kind)
	}
	h.search("certif")
	h.click("Search Events")
	if got := h.app.omni.query(); got != "kind:Event certif" || !h.app.omni.open {
		t.Errorf("Search Events made the query %q, open %v", got, h.app.omni.open)
	}
}

func TestOmnibarCommands(t *testing.T) {
	h := omniHarness(t)
	h.ctrlK()
	h.tt.Type("prod")
	h.settle()
	h.click("prod")
	if len(h.api.switched) != 1 || h.api.switched[0] != "prod" {
		t.Errorf("switched %v, want prod", h.api.switched)
	}
	h.ctrlK()
	h.tt.Type("kube-sys")
	h.settle()
	h.click("kube-system")
	if got := h.app.ns.picks; len(got) != 1 || got[0] != "kube-system" {
		t.Errorf("namespaces %q", got)
	}
}

func TestOmnibarAsksAnInvestigation(t *testing.T) {
	h := omniHarness(t)
	h.ctrlK()
	h.tt.Type("why slow")
	h.settle()
	if h.tt.HasText("Investigate “why slow”") {
		t.Fatal("offers a question without an agent that takes one")
	}
	h.app.ai.agents.Agents = []AIAgent{{Name: "claude", Present: true, Supported: true, Profiles: []string{"p"}, Questions: true}}
	h.app.setNamespaces([]string{"default"})
	h.settle()
	h.api.writes = nil
	h.wantTexts("results", "Investigate “why slow”", "as a question")
	h.click("Investigate why slow")
	if h.app.page != pageAI || h.app.ai.question != "why slow" {
		t.Fatalf("page %q question %q", h.app.page, h.app.ai.question)
	}
	if got := h.app.askNamespaces(); len(got) != 0 {
		t.Errorf("the question starts in %v though the search named no namespace", got)
	}
	if n := len(h.api.writes); n != 0 {
		t.Errorf("%d writes; a question must wait for the user to start it", n)
	}
}

func TestOmnibarIgnoresEnterUntilResultsMatch(t *testing.T) {
	h := omniHarness(t)
	h.search("web")
	h.tt.Type("x")
	h.tt.Key(0, ui.KeyEnter)
	if h.app.detail != nil {
		t.Error("Enter opened a result of the previous query")
	}
}

func TestOmnibarReportsAFailedSearch(t *testing.T) {
	h := newHarness(t)
	h.search("web")
	h.wantTexts("failed", "Search is unavailable right now.")
	if strings.Contains(h.allText(), "No resources match") {
		t.Error("a failed search reads as no match")
	}
}

func TestShortcutChords(t *testing.T) {
	h := omniHarness(t)
	h.tt.TypeKey(0, ui.KeyG, "g")
	h.tt.TypeKey(0, ui.KeyI, "i")
	h.settle()
	if h.app.page != pageIssues {
		t.Fatalf("g i opened %q", h.app.page)
	}
	h.tt.TypeKey(0, ui.KeyG, "g")
	h.tt.TypeKey(0, ui.KeyT, "t")
	h.settle()
	if h.app.page != pageTopology || len(h.api.themePuts) != 0 {
		t.Fatalf("g t opened %q, theme saved %v", h.app.page, h.api.themePuts)
	}
	h.tt.TypeKey(0, ui.KeyG, "g")
	h.tt.Advance(time.Second)
	h.tt.TypeKey(0, ui.KeyH, "h")
	h.settle()
	if h.app.page != pageTopology {
		t.Errorf("h long after g opened %q", h.app.page)
	}
}

func TestMatchScoreRanks(t *testing.T) {
	order := []string{"pod", "pods", "my-pod", "tripod"}
	for i := 1; i < len(order); i++ {
		if matchScore(order[i-1], "POD") <= matchScore(order[i], "POD") {
			t.Errorf("%q does not rank over %q", order[i-1], order[i])
		}
	}
	if matchScore("pod", "x") != 0 {
		t.Error("no match scores")
	}
}

func TestParseContextName(t *testing.T) {
	for in, want := range map[string]contextName{
		"gke_acme_us-east1-b_prod":                        {"GKE", "acme", "us-east1-b", "prod"},
		"gke_proj_notazone_cluster":                       {cluster: "gke_proj_notazone_cluster"},
		"arn:aws:eks:eu-west-1:123456789012:cluster/shop": {"EKS", "123456789012", "eu-west-1", "shop"},
		"me@shop.eu-west-1.eksctl.io":                     {"EKS", "eksctl", "eu-west-1", "shop"},
		"clusterAdmin_rg_shop":                            {"AKS", "rg", "", "shop"},
		"default/api-prod-example-com:6443/system:admin":  {cluster: "api-prod-example-com"},
		"tracks-prod":                                     {cluster: "tracks-prod"},
	} {
		if got := parseContextName(in); got != want {
			t.Errorf("%s: %+v, want %+v", in, got, want)
		}
	}
}

func TestMarkMatches(t *testing.T) {
	want := []textRun{{"my-", false}, {"Web", true}, {"-1", false}}
	if got := markMatches("my-Web-1", []string{"w", "web"}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

// The sentences are the web UI's; its own cases are in
// web/src/components/ui/searchCoverageNote.test.ts.
func TestSearchNote(t *testing.T) {
	pod := []SearchHit{{Kind: "Pod"}}
	for name, tc := range map[string]struct {
		cov   string
		hits  []SearchHit
		query string
		out   bool
		want  string
	}{
		"complete with hits": {cov: `{"status":"complete","gaps":[]}`, hits: pod, query: "web"},
		"events are left out of a broad search": {cov: `{"status":"complete","gaps":[]}`, query: "web",
			want: "Kubernetes Events aren't included in a broad search. Search Events"},
		"a named kind asks for no events": {cov: `{"status":"complete","gaps":[]}`, query: "kind:Pod web"},
		"namespace collection, with hits": {cov: `{"status":"complete","narrowedBy":["namespace_collection"],"gaps":[]}`, hits: pod, query: "web",
			want: "Radar collects some kinds only in some namespaces; matches for them elsewhere won't show."},
		"kind collection, without": {cov: `{"status":"complete","narrowedBy":["kind_collection"],"gaps":[]}`,
			want: "Radar doesn't watch every kind; search kind:<name> to include one."},
		"denied kind": {cov: `{"status":"partial","gaps":[{"code":"user_forbidden","kinds":{"count":1,"names":[{"kind":"Secret"}]},"namespaces":{"extent":"all"}}]}`, query: "kind:Secret",
			want: "Your access doesn't include all Secrets. Try narrowing with ns:<namespace>."},
		"failed kind": {cov: `{"status":"partial","gaps":[{"code":"read_error","kinds":{"count":1,"names":[{"kind":"Certificate"}]}}]}`, query: "renewal",
			want: "Couldn't read Certificate; matches of that kind may be missing. Search kind:Certificate to re-check."},
		"failed kind, named": {cov: `{"status":"partial","gaps":[{"code":"read_error","kinds":{"count":1,"names":[{"kind":"Certificate"}]}}]}`, query: `K:"certificates" renewal`,
			want: "Couldn't read Certificate; matches of that kind may be missing."},
		"many failed kinds": {cov: `{"status":"partial","gaps":[{"code":"read_error","kinds":{"count":10}}]}`, query: "renewal",
			want: "Couldn't read 10 kinds; matches of those kinds may be missing. Search kind:<name> to re-check one."},
		"some failed kinds": {cov: `{"status":"partial","gaps":[{"code":"read_error","kinds":{"extent":"unknown"}}]}`, query: "renewal",
			want: "Couldn't read some kinds; matches of those kinds may be missing."},
		"loading":           {cov: `{"status":"partial","gaps":[{"code":"kind_sync_pending","kinds":{"count":37}}]}`, want: "Still loading — results may change."},
		"loading, given up": {cov: `{"status":"partial","gaps":[{"code":"kind_sync_pending","kinds":{"count":37}}]}`, out: true, want: "Still loading — try again shortly."},
		"unknown kind": {cov: `{"status":"partial","gaps":[{"code":"kind_unknown","kinds":{"count":1,"names":[{"kind":"Foo"}]}}]}`, query: "kind:Foo",
			want: "No kind named Foo here — not installed, or misspelled?"},
		"unknown kind with unread groups": {cov: `{"status":"partial","gaps":[{"code":"kind_unknown","kinds":{"count":1,"names":[{"kind":"Foo"}]}},{"code":"read_error","kinds":{"extent":"unknown"}}]}`, query: "kind:Foo",
			want: "No kind named Foo found, but some API groups couldn't be read."},
		"a kind read directly": {cov: `{"status":"partial","gaps":[{"code":"kind_not_searchable","kinds":{"count":1,"names":[{"kind":"Lease","group":"coordination.k8s.io"}]}}]}`, query: "kind:Lease",
			want: "Leases can't be searched. Open the Leases list instead."},
		"same kind in two groups": {cov: `{"status":"partial","gaps":[{"code":"kind_sync_timed_out","kinds":{"count":1,"names":[{"kind":"Certificate","group":"networking.internal.knative.dev"}]}}]}`,
			hits: []SearchHit{{Kind: "Certificate", Group: "cert-manager.io"}},
			want: "Couldn't read Certificate (networking.internal.knative.dev); matches of that kind may be missing."},
		"missing namespaces": {cov: `{"status":"partial","gaps":[{"code":"namespace_not_found","kinds":{"extent":"all"},"namespaces":{"count":2,"names":["b","a"]}}]}`,
			want: "Namespaces 'a' and 'b' don't exist on this cluster."},
		"partly collected namespace": {cov: `{"status":"partial","gaps":[{"code":"radar_namespace_not_collected","kinds":{"extent":"unknown"},"namespaces":{"count":1,"names":["alpha"]}}]}`, hits: pod,
			want: "Some kinds weren't searched in namespace 'alpha': Radar here watches only some namespaces."},
		"filter failures are not unsearched kinds": {cov: `{"status":"partial","gaps":[{"code":"filter_eval_failed","objects":{"count":1,"names":[{"kind":"Pod","name":"x"}]}}]}`, query: "x"},
	} {
		var cov resourceapi.SearchCoverage
		if err := json.Unmarshal([]byte(tc.cov), &cov); err != nil {
			t.Fatal(name, err)
		}
		var parts []string
		for _, p := range searchNote(&cov, tc.hits, tc.query, tc.out) {
			parts = append(parts, p.String())
		}
		if got := strings.Join(parts, " "); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
	if searchNote(nil, nil, "web", false) != nil {
		t.Error("says something about a search whose coverage is unknown")
	}
}
